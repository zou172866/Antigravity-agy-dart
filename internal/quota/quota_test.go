package quota

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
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
	env := BuildQuotaEnv([]string{"PATH=/usr/bin", "ci=false", "CI=0", "agy_cli_disable_auto_update=false", "AGY_CLI_DISABLE_AUTO_UPDATE=0"})
	var updCount, ciCount int
	for _, kv := range env {
		if strings.HasPrefix(strings.ToUpper(kv), "AGY_CLI_DISABLE_AUTO_UPDATE=") {
			updCount++
			if kv != "AGY_CLI_DISABLE_AUTO_UPDATE=true" {
				t.Fatalf("expected AGY_CLI_DISABLE_AUTO_UPDATE=true, got %q", kv)
			}
		}
		if strings.HasPrefix(strings.ToUpper(kv), "CI=") {
			ciCount++
			if kv != "CI=true" {
				t.Fatalf("expected CI=true, got %q", kv)
			}
		}
	}
	if updCount != 1 || ciCount != 1 {
		t.Fatalf("expected 1 AGY_CLI_DISABLE_AUTO_UPDATE and 1 CI entry, got upd=%d ci=%d", updCount, ciCount)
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

func TestQuotaErrorUTF8(t *testing.T) {
	msg := "E:" + strings.Repeat("错", 40)
	raw := fmt.Sprintf("{\"status\":\"ERROR\",\"error\":%q}", msg)
	if got := ParseUsageOutput(raw, time.Time{}).Error; got != "E:"+strings.Repeat("错", 39) {
		t.Errorf("120-byte diagnostic: %q", got)
	}
	f := NewFetcher(WithBinaryPath("/fake/agy"), WithRunner(func(context.Context, string, []string, []string) (string, string, int, error) {
		return raw, "", 1, nil
	}))
	snap, err := f.Fetch(context.Background(), true)
	if err != nil || snap.Error != "E:"+strings.Repeat("错", 32) {
		t.Errorf("100-byte diagnostic: %q, err %v", snap.Error, err)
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

func TestVersionParsingAndAuthPreflight(t *testing.T) {
	if v, ok := ParseAgyVersion("1.5.30\n"); !ok || v != [3]int{1, 5, 30} {
		t.Fatalf("ParseAgyVersion(1.5.30) = (%v, %v)", v, ok)
	}
	if v, ok := ParseAgyVersion("agy version v1.5.28-beta"); !ok || v != [3]int{1, 5, 28} {
		t.Fatalf("ParseAgyVersion(v1.5.28-beta) = (%v, %v)", v, ok)
	}
	if _, ok := ParseAgyVersion("unknown"); ok {
		t.Fatal("expected ParseAgyVersion(unknown) = false")
	}
	if SupportsAgyLoginStatus([3]int{1, 5, 27}, true) {
		t.Fatal("1.5.27 should not support login --status")
	}
	if !SupportsAgyLoginStatus([3]int{1, 5, 28}, true) || !SupportsAgyLoginStatus([3]int{2, 0, 0}, true) {
		t.Fatal("1.5.28+ should support login --status")
	}

	// Older CLI (< 1.5.28) probes --version once (cached) and skips login --status.
	var oldCalls [][]string
	oldPreflight := NewAuthPreflight(func(_ context.Context, _ string, args []string, _ []string) (string, string, int, error) {
		oldCalls = append(oldCalls, args)
		return "1.5.27\n", "", 0, nil
	})
	r1, _ := oldPreflight.Check(context.Background(), "/bin/agy", []string{"CI=true"})
	r2, _ := oldPreflight.Check(context.Background(), "/bin/agy", []string{"CI=true"})
	if !r1.OK || r1.Checked || r1.SupportsLoginStatus || r1.LegacyPrint || !r2.OK || len(oldCalls) != 1 {
		t.Fatalf("unexpected old CLI preflight: r1=%+v r2=%+v calls=%v", r1, r2, oldCalls)
	}

	// Modern CLI (>= 1.5.28): signed-in "(Google OAuth)" passes; logged-out and timeout fail closed.
	var verCalls, loginCalls int
	signedIn := true
	simTimeout := false
	modern := NewAuthPreflight(func(_ context.Context, _ string, args []string, _ []string) (string, string, int, error) {
		if len(args) > 0 && args[0] == "--version" {
			verCalls++
			return "1.5.30\n", "", 0, nil
		}
		if len(args) >= 2 && args[0] == "login" && args[1] == "--status" {
			loginCalls++
			if simTimeout {
				return "", "", -1, context.DeadlineExceeded
			}
			if signedIn {
				return "Signed in as user@gmail.com (Google OAuth).\n", "", 0, nil
			}
			return "", "Not logged in. Run `agy login` to sign in.\n", 1, &exec.ExitError{}
		}
		t.Fatalf("unexpected args: %v", args)
		return "", "", 1, nil
	})

	okRes, _ := modern.Check(context.Background(), `C:\agy.exe`, []string{"CI=true"})
	if !okRes.OK || !okRes.Checked || !okRes.SupportsLoginStatus {
		t.Fatalf("expected signed-in Google OAuth output to pass, got %+v", okRes)
	}

	signedIn = false
	outRes, _ := modern.Check(context.Background(), `C:\agy.exe`, []string{"CI=true"})
	if outRes.OK || outRes.Status != "auth_required" || !outRes.SupportsLoginStatus {
		t.Fatalf("expected auth_required, got %+v", outRes)
	}

	simTimeout = true
	toRes, _ := modern.Check(context.Background(), `C:\agy.exe`, []string{"CI=true"})
	if toRes.OK || toRes.Status != "error" || !toRes.IsTimeout {
		t.Fatalf("expected timeout error, got %+v", toRes)
	}
	if verCalls != 1 || loginCalls != 3 {
		t.Fatalf("expected verCalls=1 loginCalls=3, got %d, %d", verCalls, loginCalls)
	}

	modern.Reset()
	simTimeout = false
	signedIn = true
	_, _ = modern.Check(context.Background(), `C:\agy.exe`, []string{"CI=true"})
	if verCalls != 2 {
		t.Fatalf("expected Reset() to re-probe --version, verCalls=%d", verCalls)
	}

	missing := NewAuthPreflight(func(_ context.Context, _ string, _ []string, _ []string) (string, string, int, error) {
		return "", "", -1, os.ErrNotExist
	})
	missRes, _ := missing.Check(context.Background(), `C:\missing\agy.exe`, nil)
	if missRes.OK || missRes.Status != "not_installed" {
		t.Fatalf("expected not_installed, got %+v", missRes)
	}
}

func TestLoggedOutModernCLISkipsUsageAndAutoRecovers(t *testing.T) {
	now := time.Date(2026, 12, 15, 16, 0, 0, 0, time.UTC)
	signedIn := false
	var usageCalls, loginCalls int
	cs := &memoryCacheStore{
		data: &PersistedCache{
			FetchedAt: now.Add(-5 * time.Second).UnixMilli(),
			Gemini:    &Pool{FiveHour: &Bucket{ID: "gemini-5h", Window: "5h", RemainingPct: 70}},
		},
	}

	shared := func(_ context.Context, _ string, args []string, env []string) (string, string, int, error) {
		hasCI := false
		for _, kv := range env {
			if kv == "CI=true" {
				hasCI = true
			}
		}
		if !hasCI {
			t.Fatalf("expected CI=true in quota env: %v", env)
		}
		if len(args) > 0 && args[0] == "--version" {
			return "1.5.30\n", "", 0, nil
		}
		if len(args) >= 2 && args[0] == "login" && args[1] == "--status" {
			loginCalls++
			if signedIn {
				return "Signed in as user@gmail.com (Google OAuth).\n", "", 0, nil
			}
			return "Not signed in.\n", "", 1, errors.New("exit 1")
		}
		if len(args) >= 2 && args[0] == "usage" && args[1] == "--json" {
			usageCalls++
			return sampleUsageJSON, "", 0, nil
		}
		t.Fatalf("unexpected args: %v", args)
		return "", "", 1, nil
	}
	pf := NewAuthPreflight(shared)
	f := NewFetcher(
		WithBinaryPath(`C:\fake\agy.exe`),
		WithCacheStore(cs),
		WithClock(func() time.Time { return now }),
		WithUnavailableBackoff(300*time.Second),
		WithAuthCheck(pf.Check),
		WithRunner(shared),
	)

	s1, err := f.Fetch(context.Background(), true)
	if err != nil || s1.Available || s1.Status != "unavailable" {
		t.Fatalf("expected unavailable on logged-out preflight, got %+v err=%v", s1, err)
	}
	if usageCalls != 0 || cs.clears != 1 || cs.data != nil {
		t.Fatalf("must never invoke /usage and must clear stale cache: usage=%d clears=%d", usageCalls, cs.clears)
	}

	// Within 5m backoff -> silent.
	now = now.Add(60 * time.Second)
	_, _ = f.Fetch(context.Background(), false)
	if loginCalls != 1 {
		t.Fatalf("expected no re-probe during unavailable backoff, loginCalls=%d", loginCalls)
	}

	// Past 5m backoff while still logged out -> re-checks login --status only, never /usage.
	now = now.Add(250 * time.Second)
	_, _ = f.Fetch(context.Background(), false)
	if loginCalls != 2 || usageCalls != 0 {
		t.Fatalf("expected safe recheck via login --status only, loginCalls=%d usageCalls=%d", loginCalls, usageCalls)
	}

	// User signs in -> next check after backoff auto-recovers.
	signedIn = true
	now = now.Add(305 * time.Second)
	sRec, err := f.Fetch(context.Background(), false)
	if err != nil || !sRec.Available || sRec.Status != "ok" || usageCalls != 1 {
		t.Fatalf("expected auto-recovery after login, got %+v err=%v usageCalls=%d", sRec, err, usageCalls)
	}
}

func TestOAuthErrorsLatchAutoRetriesOffUntilManualRecovery(t *testing.T) {
	oauthPrompt := "Open this URL in your browser: https://accounts.google.com/o/oauth2/v2/auth?client_id=abc\nPaste the authorization code here:"
	parsed := ParseUsageOutput(oauthPrompt, time.Now())
	if parsed.OK || parsed.Status != "unavailable" || !parsed.AuthRequired {
		t.Fatalf("expected plain-text OAuth prompt classified auth_required+unavailable, got %+v", parsed)
	}
	if !IsAuthRequiredQuotaError("invalid_grant: refresh token expired") {
		t.Fatal("expected invalid_grant detected as auth required")
	}
	if IsAuthRequiredQuotaError("Signed in as test@gmail.com (Google OAuth).") {
		t.Fatal("signed-in Google OAuth banner must not false-positive")
	}

	now := time.Date(2026, 12, 15, 16, 10, 0, 0, time.UTC)
	mode := "oauth_timeout"
	var usageCalls int
	f := NewFetcher(
		WithBinaryPath(`C:\fake\agy.exe`),
		WithClock(func() time.Time { return now }),
		WithErrorBackoff(60*time.Second),
		WithUnavailableBackoff(300*time.Second),
		WithManualCooldown(8*time.Second),
		WithRunner(func(_ context.Context, _ string, _ []string, env []string) (string, string, int, error) {
			usageCalls++
			if mode == "oauth_timeout" {
				return "", oauthPrompt, -1, context.DeadlineExceeded
			}
			return sampleUsageJSON, "", 0, nil
		}),
	)

	s1, _ := f.Fetch(context.Background(), true)
	if s1.Available || s1.Status != "unavailable" || usageCalls != 1 {
		t.Fatalf("expected unavailable latched state, got %+v calls=%d", s1, usageCalls)
	}

	// Even 24h later, auto probes must remain latched OFF.
	now = now.Add(24 * time.Hour)
	_, _ = f.Fetch(context.Background(), false)
	if usageCalls != 1 {
		t.Fatalf("auth-latched fetcher must never auto-retry /usage, usageCalls=%d", usageCalls)
	}

	// Explicit manual refresh recovers and unlatches.
	mode = "ok"
	s2, _ := f.Fetch(context.Background(), true)
	if !s2.Available || s2.Status != "ok" || usageCalls != 2 {
		t.Fatalf("expected manual recovery, got %+v calls=%d", s2, usageCalls)
	}

	now = now.Add(4 * time.Minute)
	_, _ = f.Fetch(context.Background(), false)
	if usageCalls != 3 {
		t.Fatalf("expected auto refresh to resume after recovery, usageCalls=%d", usageCalls)
	}
}

func TestConsecutiveTimeoutsBackoffAndManualCooldownOnError(t *testing.T) {
	now := time.Date(2026, 12, 15, 16, 20, 0, 0, time.UTC)
	var calls int
	f := NewFetcher(
		WithBinaryPath(`C:\fake\agy.exe`),
		WithClock(func() time.Time { return now }),
		WithErrorBackoff(60*time.Second),
		WithUnavailableBackoff(300*time.Second),
		WithManualCooldown(8*time.Second),
		WithRunner(func(_ context.Context, _ string, _ []string, _ []string) (string, string, int, error) {
			calls++
			return "", "", -1, context.DeadlineExceeded
		}),
	)

	r1, _ := f.Fetch(context.Background(), true)
	if r1.Status != "error" || r1.Error != "timeout" || calls != 1 {
		t.Fatalf("expected first timeout error, got %+v calls=%d", r1, calls)
	}

	// Manual call within 8s must honor manualCooldown even on error state.
	now = now.Add(2 * time.Second)
	_, _ = f.Fetch(context.Background(), true)
	if calls != 1 {
		t.Fatalf("error state must honor manualCooldown, calls=%d", calls)
	}

	// First error backoff is 60s -> triggers 2nd timeout at +65s.
	now = now.Add(65 * time.Second)
	_, _ = f.Fetch(context.Background(), false)
	if calls != 2 {
		t.Fatalf("expected 2nd probe after 60s error backoff, calls=%d", calls)
	}

	// After 2 consecutive timeouts, backoff jumps to >= 480s -> silent at +180s and +400s.
	now = now.Add(180 * time.Second)
	_, _ = f.Fetch(context.Background(), false)
	now = now.Add(220 * time.Second)
	_, _ = f.Fetch(context.Background(), false)
	if calls != 2 {
		t.Fatalf("repeated timeouts must back off exponentially, got calls=%d", calls)
	}
}

func TestDefaultCommandRunnerClosesStdinPassesCIAndTimesOut(t *testing.T) {
	if os.Getenv("AGY_DART_TEST_QUOTA_HELPER") == "eof" {
		buf := make([]byte, 16)
		n, _ := os.Stdin.Read(buf)
		out, _ := json.Marshal(map[string]any{
			"ci":       os.Getenv("CI"),
			"upd":      os.Getenv("AGY_CLI_DISABLE_AUTO_UPDATE"),
			"stdinLen": n,
		})
		_, _ = os.Stdout.Write(out)
		os.Exit(0)
	}
	if os.Getenv("AGY_DART_TEST_QUOTA_HELPER") == "hang" {
		_, _ = os.Stderr.WriteString("Paste authorization code:")
		time.Sleep(10 * time.Second)
		os.Exit(0)
	}

	eofEnv := BuildQuotaEnv(append(os.Environ(), "AGY_DART_TEST_QUOTA_HELPER=eof"))
	stdout, stderr, code, err := defaultCommandRunner(context.Background(), os.Args[0], []string{"-test.run=^TestDefaultCommandRunnerClosesStdinPassesCIAndTimesOut$"}, eofEnv)
	if err != nil || code != 0 {
		t.Fatalf("eof helper failed: code=%d err=%v stderr=%q", code, err, stderr)
	}
	var payload struct {
		CI       string `json:"ci"`
		Upd      string `json:"upd"`
		StdinLen int    `json:"stdinLen"`
	}
	if uErr := json.Unmarshal([]byte(stdout), &payload); uErr != nil {
		t.Fatalf("unmarshal eof output %q: %v", stdout, uErr)
	}
	if payload.CI != "true" || payload.Upd != "true" || payload.StdinLen != 0 {
		t.Fatalf("unexpected helper env/stdin payload: %+v", payload)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 800*time.Millisecond)
	defer cancel()
	hangEnv := BuildQuotaEnv(append(os.Environ(), "AGY_DART_TEST_QUOTA_HELPER=hang"))
	t0 := time.Now()
	_, hangErrOut, _, hangErr := defaultCommandRunner(ctx, os.Args[0], []string{"-test.run=^TestDefaultCommandRunnerClosesStdinPassesCIAndTimesOut$"}, hangEnv)
	if !errors.Is(hangErr, context.DeadlineExceeded) {
		t.Fatalf("expected DeadlineExceeded, got %v", hangErr)
	}
	if !strings.Contains(hangErrOut, "Paste authorization code:") {
		t.Fatalf("expected partial stderr preserved on timeout, got %q", hangErrOut)
	}
	if elapsed := time.Since(t0); elapsed > 3*time.Second {
		t.Fatalf("timeout settlement took too long: %v", elapsed)
	}
	_ = fmt.Sprintf("ok")
}

func TestVersionProbeFailureNeverStartsPromptAndRecovers(t *testing.T) {
	cases := []struct {
		name   string
		stdout string
		stderr string
		code   int
		err    error
	}{
		{"unknown", "unknown", "", 0, nil},
		{"timeout", "1.6.1", "", -1, context.DeadlineExceeded},
		{"nonzero_exit", "", "failed to detect 1.5.21", 1, errors.New("exit 1")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var calls []string
			recovered := false
			runner := func(_ context.Context, _ string, args []string, _ []string) (string, string, int, error) {
				calls = append(calls, strings.Join(args, " "))
				if args[0] == "--version" {
					if !recovered {
						return tc.stdout, tc.stderr, tc.code, tc.err
					}
					return "1.6.1\n", "", 0, nil
				}
				if args[0] == "login" {
					return "Signed in", "", 0, nil
				}
				return sampleUsageJSON, "", 0, nil
			}
			pf := NewAuthPreflight(runner)
			f := NewFetcher(WithBinaryPath("/bin/agy"), WithAuthCheck(pf.Check), WithRunner(runner), WithManualCooldown(0))
			_, _ = f.Fetch(context.Background(), false)
			_, _ = f.Fetch(context.Background(), true)
			if strings.Join(calls, "|") != "--version|--version" {
				t.Fatalf("expected only version probes before recovery, got %v", calls)
			}
			recovered = true
			snap, err := f.Fetch(context.Background(), true)
			if err != nil || !snap.Available || strings.Join(calls[2:], "|") != "--version|login --status|usage --json" {
				t.Fatalf("expected recovery after valid version, snap=%+v err=%v calls=%v", snap, err, calls)
			}
		})
	}
}

func TestLegacyCLIManualOnlyAndNeverFallbackToPrintMode(t *testing.T) {
	cases := []struct {
		ver  string
		want string
	}{
		{"1.1.10", ""},
		{"1.1.11", "-p /usage --output-format json"},
		{"1.5.21", "-p /usage --output-format json"},
		{"1.5.22", "usage --json"},
		{"1.5.27", "usage --json"},
	}
	for _, tc := range cases {
		t.Run(tc.ver, func(t *testing.T) {
			var calls []string
			runner := func(_ context.Context, _ string, args []string, _ []string) (string, string, int, error) {
				if args[0] == "--version" {
					return tc.ver + "\n", "", 0, nil
				}
				calls = append(calls, strings.Join(args, " "))
				return sampleUsageJSON, "", 0, nil
			}
			pf := NewAuthPreflight(runner)
			f := NewFetcher(WithBinaryPath("/bin/agy"), WithAuthCheck(pf.Check), WithRunner(runner))
			start, _ := f.Fetch(context.Background(), false)
			if len(calls) != 0 {
				t.Fatalf("background fetch must not invoke usage on %s, got %v", tc.ver, calls)
			}
			if start.ManualOnly != (tc.want != "") {
				t.Fatalf("manualOnly=%v want=%v for %s", start.ManualOnly, tc.want != "", tc.ver)
			}
			man, _ := f.Fetch(context.Background(), true)
			if tc.want == "" {
				if len(calls) != 0 || man.Available {
					t.Fatalf("CLI %s must remain unavailable, got calls=%v man=%+v", tc.ver, calls, man)
				}
				return
			}
			if !man.Available || !man.ManualOnly || strings.Join(calls, "|") != tc.want {
				t.Fatalf("CLI %s manual fetch mismatch: man=%+v calls=%v want=%q", tc.ver, man, calls, tc.want)
			}
		})
	}
}

func TestManualOnlyLatchPreservedAcrossTransientErrors(t *testing.T) {
	now := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	mode := "auth_fail"
	var calls []string
	runner := func(_ context.Context, _ string, args []string, _ []string) (string, string, int, error) {
		calls = append(calls, strings.Join(args, " "))
		if args[0] == "--version" {
			return "1.6.1\n", "", 0, nil
		}
		if args[0] == "login" && args[1] == "--status" {
			if mode == "preflight_timeout" {
				return "", "", -1, context.DeadlineExceeded
			}
			return "Signed in as user@gmail.com (Google OAuth).\n", "", 0, nil
		}
		switch mode {
		case "auth_fail":
			return "", "authentication required", 1, errors.New("exit 1")
		case "usage_timeout":
			return "", "", -1, context.DeadlineExceeded
		default:
			return sampleUsageJSON, "", 0, nil
		}
	}
	pf := NewAuthPreflight(runner)
	f := NewFetcher(
		WithBinaryPath("/bin/agy"),
		WithClock(func() time.Time { return now }),
		WithAuthCheck(pf.Check),
		WithRunner(runner),
		WithErrorBackoff(60*time.Second),
		WithManualCooldown(8*time.Second),
	)

	s1, _ := f.Fetch(context.Background(), false)
	if s1.Available || !s1.ManualOnly {
		t.Fatalf("expected auth failure during usage to latch manualOnly, got %+v", s1)
	}
	if len(calls) != 3 || calls[2] != "usage --json" {
		t.Fatalf("never fall back to print mode, got calls=%v", calls)
	}

	mode = "usage_timeout"
	now = now.Add(10 * time.Second)
	s2, _ := f.Fetch(context.Background(), true)
	if s2.Status != "error" || s2.Error != "timeout" || !s2.ManualOnly {
		t.Fatalf("usage timeout must preserve manualOnly latch, got %+v", s2)
	}
	beforeBg := len(calls)
	now = now.Add(2 * time.Minute)
	_, _ = f.Fetch(context.Background(), false)
	if len(calls) != beforeBg {
		t.Fatalf("background fetch must stay suppressed while manualOnly latched, got %v", calls[beforeBg:])
	}

	mode = "preflight_timeout"
	s3, _ := f.Fetch(context.Background(), true)
	if s3.Status != "error" || s3.Error != "timeout" || !s3.ManualOnly {
		t.Fatalf("preflight timeout must preserve manualOnly latch, got %+v", s3)
	}
	beforeBg = len(calls)
	now = now.Add(2 * time.Minute)
	_, _ = f.Fetch(context.Background(), false)
	if len(calls) != beforeBg {
		t.Fatalf("background fetch must stay suppressed after preflight timeout, got %v", calls[beforeBg:])
	}

	mode = "ok"
	s4, _ := f.Fetch(context.Background(), true)
	if !s4.Available || s4.Status != "ok" || s4.ManualOnly {
		t.Fatalf("expected manual recovery to clear manualOnly, got %+v", s4)
	}
}

func TestCompletedFetchReportsNotRefreshing(t *testing.T) {
	ctx := context.Background()
	started := make(chan struct{})
	release := make(chan struct{})
	f := NewFetcher(WithBinaryPath("/fake/agy"), WithRunner(func(context.Context, string, []string, []string) (string, string, int, error) {
		close(started)
		<-release
		return sampleUsageJSON, "", 0, nil
	}))
	resCh := make(chan Snapshot, 2)
	go func() {
		s, err := f.Fetch(ctx, false)
		if err != nil {
			t.Errorf("initiator err: %v", err)
		}
		resCh <- s
	}()
	<-started
	go func() {
		s, err := f.Fetch(ctx, false)
		if err != nil {
			t.Errorf("waiter err: %v", err)
		}
		resCh <- s
	}()
	if !f.Snapshot(ctx).Refreshing {
		t.Fatal("expected Snapshot().Refreshing=true while fetch in flight")
	}
	close(release)
	for i := 0; i < 2; i++ {
		got := <-resCh
		if !got.Available || got.Refreshing {
			t.Fatalf("completed Fetch snapshot must have Available=true Refreshing=false, got %+v", got)
		}
	}
	if after := f.Snapshot(ctx); after.Refreshing {
		t.Fatalf("Snapshot() after completion must have Refreshing=false, got %+v", after)
	}
}

func TestResetBoundaryRespectsErrorBackoffAfterFailure(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 9, 11, 58, 0, 0, time.UTC)
	calls := 0
	f := NewFetcher(
		WithBinaryPath("/fake/agy"),
		WithClock(func() time.Time { return now }),
		WithErrorBackoff(60*time.Second),
		WithRunner(func(context.Context, string, []string, []string) (string, string, int, error) {
			calls++
			if calls == 1 {
				return sampleUsageJSON, "", 0, nil
			}
			return "", "", -1, context.DeadlineExceeded
		}),
	)
	first, err := f.Fetch(ctx, false)
	if err != nil || !first.Available {
		t.Fatalf("seed failed: %+v %v", first, err)
	}
	now = now.Add(121 * time.Second)
	stale, err := f.Fetch(ctx, false)
	if err != nil || calls != 2 || !stale.Stale || stale.Status != "stale" || stale.Error != "timeout" {
		t.Fatalf("boundary attempt mismatch: calls=%d stale=%+v err=%v", calls, stale, err)
	}
	for i := 0; i < 2; i++ {
		if _, err := f.Fetch(ctx, false); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 2 {
		t.Fatalf("immediate post-failure polls bypassed backoff: calls=%d want 2", calls)
	}
	now = now.Add(60 * time.Second)
	if _, err := f.Fetch(ctx, false); err != nil {
		t.Fatal(err)
	}
	if calls != 3 {
		t.Fatalf("expected retry after errorBackoff elapsed: calls=%d want 3", calls)
	}
}

type memCacheStore struct {
	saves int
	clear int
}

func (m *memCacheStore) Load(context.Context) (*PersistedCache, error) { return nil, nil }
func (m *memCacheStore) Save(context.Context, PersistedCache) error    { m.saves++; return nil }
func (m *memCacheStore) Clear(context.Context) error                   { m.clear++; return nil }

func TestResetDuringInFlightDoesNotRepopulateState(t *testing.T) {
	ctx := context.Background()
	started := make(chan struct{})
	release := make(chan struct{})
	cs := &memCacheStore{}
	f := NewFetcher(
		WithBinaryPath("/fake/agy"),
		WithCacheStore(cs),
		WithRunner(func(context.Context, string, []string, []string) (string, string, int, error) {
			close(started)
			<-release
			return sampleUsageJSON, "", 0, nil
		}),
	)
	done := make(chan Snapshot, 1)
	go func() {
		s, err := f.Fetch(ctx, false)
		if err != nil {
			t.Errorf("fetch err: %v", err)
		}
		done <- s
	}()
	<-started
	f.Reset()
	close(release)
	got := <-done
	after := f.Snapshot(ctx)
	if got.Available || got.Refreshing || got.Status != "idle" {
		t.Fatalf("post-reset completed fetch leaked state: %+v", got)
	}
	if after.Available || after.Refreshing || after.Status != "idle" || after.FetchedAt != 0 {
		t.Fatalf("Reset() state repopulated by late completion: %+v", after)
	}
	if cs.saves != 0 || cs.clear != 0 {
		t.Fatalf("late completion mutated cacheStore after Reset(): saves=%d clear=%d", cs.saves, cs.clear)
	}
}
