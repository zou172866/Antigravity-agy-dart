package quota

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type memoryCacheStore struct {
	mu     sync.Mutex
	data   *PersistedCache
	saves  int
	clears int
}

func (m *memoryCacheStore) Load(context.Context) (*PersistedCache, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.data == nil {
		return nil, nil
	}
	cp := *m.data
	return &cp, nil
}

func (m *memoryCacheStore) Save(_ context.Context, c PersistedCache) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.saves++
	cp := c
	m.data = &cp
	return nil
}

func (m *memoryCacheStore) Clear(context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.clears++
	m.data = nil
	return nil
}

const sampleUsageJSON = `
warning: telemetry disabled
{
  "status": "SUCCESS",
  "command": {
    "data": {
      "groups": [
        {
          "name": "Gemini",
          "buckets": [
            {"id": "gemini-5h", "window": "5h", "remaining_fraction": 0.725, "reset_time": "2026-12-09T12:00:00Z"},
            {"id": "gemini-weekly", "window": "weekly", "remaining_fraction": 0.91, "reset_time": "2026-12-14T00:00:00Z"}
          ]
        },
        {
          "name": "Third-Party Partner",
          "buckets": [
            {"id": "3p-5h", "window": "5h", "remaining_fraction": 0.15, "reset_time": "2026-12-09T12:00:00Z"}
          ]
        }
      ]
    }
  }
}`

func TestParseUsageOutputAndBuildEnv(t *testing.T) {
	env := BuildQuotaEnv([]string{"PATH=/usr/bin", "agy_cli_disable_auto_update=false"})
	var count int
	for _, kv := range env {
		if strings.HasPrefix(strings.ToUpper(kv), "AGY_CLI_DISABLE_AUTO_UPDATE=") {
			count++
			if kv != "AGY_CLI_DISABLE_AUTO_UPDATE=true" {
				t.Fatalf("expected AGY_CLI_DISABLE_AUTO_UPDATE=true, got %q", kv)
			}
		}
	}
	if count != 1 {
		t.Fatalf("expected 1 AGY_CLI_DISABLE_AUTO_UPDATE entry, got %d", count)
	}

	now := time.Date(2026, 12, 9, 8, 0, 0, 0, time.UTC)
	res := ParseUsageOutput(sampleUsageJSON, now)
	if !res.OK || res.Gemini == nil || res.Gemini.FiveHour == nil || res.ThirdParty == nil || res.ThirdParty.FiveHour == nil {
		t.Fatalf("unexpected ParseUsageOutput: %+v", res)
	}
	if res.Gemini.FiveHour.RemainingPct != 73 || res.Gemini.FiveHour.Level != "ok" {
		t.Fatalf("unexpected gemini 5h bucket: %+v", res.Gemini.FiveHour)
	}
	if res.ThirdParty.FiveHour.RemainingPct != 15 || res.ThirdParty.FiveHour.Level != "warn" {
		t.Fatalf("unexpected 3p 5h bucket: %+v", res.ThirdParty.FiveHour)
	}
}

func TestFetcherThrottleAndResetBoundary(t *testing.T) {
	now := time.Date(2026, 12, 9, 11, 58, 0, 0, time.UTC)
	var runs atomic.Int32
	cs := &memoryCacheStore{}

	fetcher := NewFetcher(
		WithBinaryPath("/fake/agy"),
		WithCacheStore(cs),
		WithClock(func() time.Time { return now }),
		WithRunner(func(ctx context.Context, bin string, args []string, env []string) (string, string, int, error) {
			runs.Add(1)
			return sampleUsageJSON, "", 0, nil
		}),
	)

	snap1, err := fetcher.Fetch(context.Background(), false)
	if err != nil || !snap1.Available || runs.Load() != 1 || cs.saves != 1 {
		t.Fatalf("first fetch failed: snap=%+v err=%v runs=%d saves=%d", snap1, err, runs.Load(), cs.saves)
	}

	now = now.Add(1 * time.Minute)
	snap2, err := fetcher.Fetch(context.Background(), false)
	if err != nil || !snap2.Available || runs.Load() != 1 {
		t.Fatalf("expected throttled fetch, got runs=%d", runs.Load())
	}

	now = time.Date(2026, 12, 9, 12, 0, 1, 0, time.UTC)
	snap3, err := fetcher.Fetch(context.Background(), false)
	if err != nil || !snap3.Available || runs.Load() != 2 {
		t.Fatalf("expected reset-boundary fetch, got runs=%d", runs.Load())
	}
}

func TestFetcherSingleFlightDeduplication(t *testing.T) {
	var runs atomic.Int32
	gate := make(chan struct{})

	fetcher := NewFetcher(
		WithBinaryPath("/fake/agy"),
		WithRunner(func(ctx context.Context, bin string, args []string, env []string) (string, string, int, error) {
			runs.Add(1)
			<-gate
			return sampleUsageJSON, "", 0, nil
		}),
	)

	var wg sync.WaitGroup
	snaps := make([]Snapshot, 5)
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			snaps[idx], _ = fetcher.Fetch(context.Background(), true)
		}(i)
	}
	time.Sleep(20 * time.Millisecond)
	close(gate)
	wg.Wait()

	if runs.Load() != 1 {
		t.Fatalf("expected single-flight to invoke runner once, got %d", runs.Load())
	}
	for i, s := range snaps {
		if !s.Available || s.Status != "ok" {
			t.Fatalf("goroutine %d got unexpected snapshot %+v", i, s)
		}
	}
}

func TestFetcherIneligibleAccountClearsStaleCache(t *testing.T) {
	now := time.Date(2026, 12, 9, 8, 0, 0, 0, time.UTC)
	cs := &memoryCacheStore{
		data: &PersistedCache{
			FetchedAt: now.Add(-10 * time.Minute).UnixMilli(),
			Gemini: &Pool{
				FiveHour: &Bucket{ID: "gemini-5h", Window: "5h", RemainingPct: 80},
			},
		},
	}

	fetcher := NewFetcher(
		WithBinaryPath("/fake/agy"),
		WithCacheStore(cs),
		WithClock(func() time.Time { return now }),
		WithRunner(func(ctx context.Context, bin string, args []string, env []string) (string, string, int, error) {
			return `{"status":"ERROR","error":"Account ineligible for quota"}`, "", 0, nil
		}),
	)

	initial := fetcher.Snapshot(context.Background())
	if !initial.Available {
		t.Fatalf("expected hydrated snapshot to be available")
	}

	after, err := fetcher.Fetch(context.Background(), true)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if after.Available || after.Status != "unavailable" || after.Gemini != nil {
		t.Fatalf("expected cleared unavailable snapshot, got %+v", after)
	}
	if cs.clears != 1 || cs.data != nil {
		t.Fatalf("expected persisted cache to be cleared, clears=%d data=%+v", cs.clears, cs.data)
	}
}
