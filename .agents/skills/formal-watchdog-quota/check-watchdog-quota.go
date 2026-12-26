// Run from the module root. Only temporary Go test overlays are written.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"go/format"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const quotaTest = `
package quota

import (
	"context"
	"testing"
	"time"
)

func TestFormalCompleted(t *testing.T) {
	ctx := context.Background()
	f := NewFetcher(WithBinaryPath("/fake/agy"), WithRunner(func(context.Context, string, []string, []string) (string, string, int, error) {
		return sampleUsageJSON, "", 0, nil
	}))
	got, err := f.Fetch(ctx, false)
	if err != nil || !got.Available {
		t.Fatal("success control", got, err)
	}
	after := f.Snapshot(ctx)
	if got.Refreshing || after.Refreshing {
		t.Errorf("D3 CompletedSnapshotIsNotRefreshing returned=%v Snapshot=%v", got.Refreshing, after.Refreshing)
	}
}
func TestFormalBackoff(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 9, 11, 58, 0, 0, time.UTC)
	calls := 0
	f := NewFetcher(WithBinaryPath("/fake/agy"), WithClock(func() time.Time { return now }), WithRunner(func(context.Context, string, []string, []string) (string, string, int, error) {
		calls++
		if calls == 1 {
			return sampleUsageJSON, "", 0, nil
		}
		return "", "", -1, context.DeadlineExceeded
	}))
	first, err := f.Fetch(ctx, false)
	if err != nil || !first.Available {
		t.Fatal("seed", first, err)
	}
	now = now.Add(121 * time.Second)
	stale, err := f.Fetch(ctx, false)
	if err != nil || calls != 2 || !stale.Stale || stale.Status != "stale" || stale.Error != "timeout" {
		t.Fatal("boundary control", calls, stale, err)
	}
	for i := 0; i < 2; i++ {
		if _, err = f.Fetch(ctx, false); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 2 {
		t.Errorf("D2 ResetBoundaryDoesNotBypassFailureBackoffRepeatedly calls=%d want 2 after two immediate polls", calls)
	}
}
`

const integrationTest = `
package sidecar

import (
	"agy-dart/internal/islandwin"
	"agy-dart/internal/quota"
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

func TestFormalIsland(t *testing.T) {
	// Verify the Windows-only transport seam before replaying its payload.
	source, err := os.ReadFile("../islandwin/host_windows.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, fragment := range []string{"if st.CheckQuotaResetCrossed(nowMs) {\n\t\th.requestQuotaRefresh(\"reset_crossed\")", "h.postAPI(\"/api/quota\", map[string]any{\"refresh\": true, \"reason\": reason}"} {
		if !strings.Contains(strings.ReplaceAll(string(source), "\r", ""), fragment) {
			t.Fatal("recheck Windows host mapping", fragment)
		}
	}
	now := time.Date(2026, 12, 9, 11, 55, 0, 0, time.UTC)
	calls := 0
	runner := func(_ context.Context, _ string, args, _ []string) (string, string, int, error) {
		if args[0] == "--version" {
			return "1.5.22\n", "", 0, nil
		}
		calls++
		return "{\"status\":\"SUCCESS\",\"command\":{\"data\":{\"groups\":[{\"name\":\"Gemini\",\"buckets\":[{\"id\":\"gemini-5h\",\"window\":\"5h\",\"remaining_fraction\":0.5,\"reset_time\":\"2026-12-09T12:00:00Z\"}]}]}}}", "", 0, nil
	}
	f := quota.NewFetcher(quota.WithClock(func() time.Time { return now }), quota.WithBinaryPath("/fake/agy"), quota.WithAuthCheck(quota.NewAuthPreflight(runner).Check), quota.WithRunner(runner))
	ctx := context.Background()
	snap, err := f.Fetch(ctx, true)
	if err != nil || !snap.Available || !snap.ManualOnly || calls != 1 {
		t.Fatal("legacy seed", calls, snap, err)
	}
	// The periodic snapshot is taken after the flight, independently of D3.
	data, err := json.Marshal(f.Snapshot(ctx))
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]any
	if err = json.Unmarshal(data, &body); err != nil {
		t.Fatal(err)
	}
	st := islandwin.IslandState{ShowQuota: true}
	st.ApplyQuotaJSON(body)
	if !st.ShouldShowQuotaRow() || st.CheckQuotaResetCrossed(now.UnixMilli()) {
		t.Fatal("bad row before boundary", body)
	}
	now = now.Add(301 * time.Second)
	if _, err = f.Fetch(ctx, false); err != nil || calls != 1 {
		t.Fatal("automatic gate failed", err, calls)
	}
	if !st.QuotaManualOnly || st.CheckQuotaResetCrossed(now.UnixMilli()) {
		t.Error("D1 latched island must suppress automatic reset")
	}
	// Replay a stale caller independently, even when the island suppressed it.
	service := Service{deps: ServiceDeps{Quota: f}}
	if _, err = service.handleQuota(ctx, nil, map[string]any{"refresh": true, "reason": "reset_crossed"}); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Errorf("D1 NoBackgroundOriginBypassesLatch legacy manualOnly=true direct auto calls=1 after island reset calls=%d", calls)
	}
}
`

const watchdogTest = `
package watchdog

import (
	"agy-dart/internal/hostapi"
	"agy-dart/internal/identity"
	"agy-dart/internal/keepalive"
	"agy-dart/internal/lease"
	"agy-dart/internal/store"
	"context"
	"path/filepath"
	"testing"
	"time"
)

// Metadata is a host round trip between the initial lease check and Send.
type formalHost struct {
	*fakeHost
	onMetadata func()
}

func (h *formalHost) Metadata(ctx context.Context, cid identity.ConvID) (hostapi.ConversationMeta, error) {
	if h.onMetadata != nil {
		h.onMetadata()
	}
	return h.fakeHost.Metadata(ctx, cid)
}

func TestFormalWatchdog(t *testing.T) {
	for _, scenario := range []string{"stable", "changed", "changedDuringMetadata", "exhausted"} {
		t.Run(scenario, func(t *testing.T) {
			ctx := context.Background()
			db := openTestDB(t)
			cid := identity.ConvID("formal-" + scenario)
			txPath := filepath.Join(t.TempDir(), "transcript.jsonl")
			writeJSONLSteps(t, txPath, []string{"{\"type\":\"PLANNER_RESPONSE\",\"step_index\":1,\"input_tokens\":150000}"})
			now := int64(1797779000000)
			anchor := now - 240000
			l := lease.Lease{V: 1, ConversationID: cid, Phase: lease.Idle, Subphase: "stopped", StopReason: "end_turn", CacheTtlSec: 300, ContextTokens: 150000, IdleAnchorTs: anchor, CacheOriginTs: anchor, UpdatedTs: anchor, TranscriptPath: txPath}
			save := func() {
				if err := db.Update(ctx, func(tx *store.Tx) error { return store.SetMeta(tx.Q, store.KeyWatchdogLease(cid), l) }); err != nil {
					t.Fatal(err)
				}
			}
			save()
			cfg := newTestConfigProvider(t, map[string]string{"AGY_DART_TTL_KEEPALIVE": "1", "AGY_DART_TTL_KEEPALIVE_MAX_COUNT": "2", "AGY_DART_TTL_KEEPALIVE_INTERVAL_SEC": "240", "AGY_DART_REMOTE_NOTIFY": "1"})
			host, remote := &formalHost{fakeHost: &fakeHost{}}, &fakeRemote{}
			m := New(Deps{DB: db, Host: host, Config: cfg, Notifiers: Notifiers{Remote: remote}, NowWallMs: func() int64 { return now }, NowMono: func() time.Duration { return time.Duration(now) * time.Millisecond }})
			in := planInput{Config: cfg.Current(), NowMs: now}
			a, ok := planKeepalive(cid, l, convObservation{}, nil, in)
			if !ok || a.Anchor != anchor || !in.Config.RemoteNotifyEnabled || in.Config.TTLKeepaliveMaxCount != 2 {
				t.Fatal("ineligible control", a, ok, in.Config.RemoteNotifyEnabled, in.Config.TTLKeepaliveMaxCount)
			}
			if scenario == "exhausted" {
				enabled := false
				for _, event := range in.Config.RemoteNotifyEvents {
					if event == "keepalive_exhausted" {
						enabled = true
					}
				}
				if !enabled {
					t.Fatal("missing exhaustion event")
				}
				m.mu.Lock()
				mem := m.getOrCreateMemLocked(cid)
				mem.Keepalive.UsedCount = 2
				m.mu.Unlock()
				dec := keepalive.Decide(mem.Keepalive, keepalive.Inputs{Lease: l, Policy: keepalive.Policy{Enabled: true, MaxCount: 2}, EffectiveTTLSec: 300, IntervalSec: 240}, now)
				if dec.Kind != keepalive.Exhausted {
					t.Fatal("decision control", dec)
				}
				_, fire := planKeepalive(cid, l, convObservation{}, mem, in)
				if fire {
					t.Fatal("unexpected fire on exhaustion")
				}
				for i := 0; i < 3; i++ {
					m.Tick(ctx)
					now += 5000
				}
				remote.mu.Lock()
				defer remote.mu.Unlock()
				if len(host.sends) != 0 {
					t.Fatal("unexpected ping", host.sends)
				}
				for _, msg := range remote.msgs {
					if msg.Event == "keepalive_exhausted" {
						return
					}
				}
				t.Error("D6 ExhaustedEligibleSessionEventuallyAlerts decision=Exhausted ticks=3 remote alerts=0")
				return
			}
			changeLease := func() {
				l.Phase = lease.LLMInflight
				l.UpdatedTs = now
				save()
			}
			switch scenario {
			case "changed":
				changeLease()
			case "changedDuringMetadata":
				host.onMetadata = changeLease
			}
			err := m.applyKeepalive(ctx, a, now)
			if scenario == "stable" && (err != nil || len(host.sends) != 1) {
				t.Fatal("stable lease control", err, host.sends)
			}
			if scenario != "stable" && len(host.sends) != 0 {
				t.Errorf("D4 NoAutomaticSendOnChangedLease Idle -> LLMInflight sends=%d", len(host.sends))
			}
		})
	}
}
`

func run() int {
	breakLatch := flag.Bool("break-latch", false, "temporarily bypass the automatic quota latch in a test overlay")
	flag.Parse()
	root, err := os.Getwd()
	if err != nil {
		panic(err)
	}
	dir, err := os.MkdirTemp("", "watchdog-quota-*")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(dir)
	replace := map[string]string{}
	for pkg, src := range map[string]string{"quota": quotaTest, "watchdog": watchdogTest, "sidecar": integrationTest} {
		b, err := format.Source([]byte(src))
		if err != nil {
			panic(err)
		}
		path := filepath.Join(dir, pkg+"_test.go")
		if err = os.WriteFile(path, b, 0600); err != nil {
			panic(err)
		}
		replace[filepath.Join(root, "internal", pkg, "formal_contract_test.go")] = path
	}
	if *breakLatch {
		path := filepath.Join(root, "internal", "quota", "quota.go")
		src, err := os.ReadFile(path)
		if err != nil {
			panic(err)
		}
		const needle = "return f.manualOnly"
		if strings.Count(string(src), needle) != 1 {
			fmt.Println("recheck isAutoProbeLatchedLocked")
			return 2
		}
		dst := filepath.Join(dir, "quota.go")
		if err = os.WriteFile(dst, []byte(strings.Replace(string(src), needle, "return false", 1)), 0600); err != nil {
			panic(err)
		}
		replace[path] = dst
	}
	data, err := json.Marshal(map[string]any{"Replace": replace})
	if err != nil {
		panic(err)
	}
	overlay := filepath.Join(dir, "overlay.json")
	if err = os.WriteFile(overlay, data, 0600); err != nil {
		panic(err)
	}
	names := []string{
		"TestResetDuringInFlightDoesNotRepopulateState",
		"TestShortCliffOrderSliceRemainsBounded",
		"TestApplyKeepaliveAbortsOnChangedOrMissingLease",
		"TestApplyKeepaliveAbortsWhenLeaseChangesDuringMetadata",
		"TestKeepaliveExhaustedDispatchesOnceAndSkipsCompacted",
		"TestQuotaManualOnlySuppressesResetCrossed",
		"TestFormalCompleted",
		"TestFormalBackoff",
		"TestFormalIsland",
		"TestFormalWatchdog",
		"TestCASSidecarHealSuccessAndConflictAbort",
		"TestStaleAndTurn0OrphanAutoRetire",
		"TestKeepaliveSingleFlightSleepJumpColdMissAndRollback",
		"TestAlertDedupSnoozeAndSubagentSuppression",
		"TestFetcherSingleFlightDeduplication",
		"TestManualOnlyLatchPreservedAcrossTransientErrors",
		"TestLegacyCLIManualOnlyAndNeverFallbackToPrintMode",
		"TestAutoKeepaliveSkipsPostCompactStaleLease",
		"TestKeepaliveRetryAndManualRollbackSeeCompaction",
		"TestShortCliffCacheAlertOnlyAndNegativeSameTick",
	}
	if *breakLatch {
		names = []string{"TestManualOnlyLatchPreservedAcrossTransientErrors"}
	}
	cmd := exec.Command("go", "test", "-overlay", overlay, "-count=1", "-v", "-run", "^("+strings.Join(names, "|")+")$", "./internal/quota", "./internal/islandwin", "./internal/sidecar", "./internal/watchdog")
	out, err := cmd.CombinedOutput()
	fmt.Print(string(out))
	for _, name := range names {
		if !strings.Contains(string(out), "=== RUN   "+name+"\n") {
			fmt.Println("missing test", name)
			return 2
		}
	}
	if err != nil {
		return 1
	}
	return 0
}
func main() { os.Exit(run()) }
