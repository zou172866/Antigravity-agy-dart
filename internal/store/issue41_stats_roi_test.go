package store

import (
	"database/sql"
	"fmt"
	"strings"
	"testing"
	"time"

	"agy-dart/internal/identity"
)

type eventQueryCounter struct {
	queryExecer
	reads int
}

func (c *eventQueryCounter) Query(query string, args ...any) (*sql.Rows, error) {
	if strings.Contains(query, "FROM events") {
		c.reads++
	}
	return c.queryExecer.Query(query, args...)
}

func TestIssue41StatsAndROICapHistoricalReadEventsOnly(t *testing.T) {
	db := openTestDB(t)
	sess := identity.SessionID("sess-i41-hist")

	events := []Event{
		{SessionID: sess, Kind: "interception", Tool: "read_file", Key: "read_size_guard", Bytes: 200000, SandboxBytes: 200000, ReturnedBytes: 500},
		{SessionID: sess, Kind: "dedup", Tool: "view_file", Key: "read_dedup", Bytes: 120000, SandboxBytes: 120000, ReturnedBytes: 120},
		{SessionID: sess, Kind: "dedup", Tool: "read_file", Key: "diff_read", Bytes: 80000, SandboxBytes: 80000, ReturnedBytes: 300},
		{SessionID: sess, Kind: "dedup", Tool: "read_file", Key: "modified_diff", Bytes: 10000, SandboxBytes: 10000, ReturnedBytes: 200},
		{SessionID: sess, Kind: "dedup", Tool: "read_file", Key: "dedup_bypass", Bytes: 99999, SandboxBytes: 99999, ReturnedBytes: 0},
		{SessionID: sess, Kind: "cli_filter", Tool: "run_command", Key: "go_test", Bytes: 200000, SandboxBytes: 200000, ReturnedBytes: 500},
	}
	for _, ev := range events {
		if _, err := db.RecordEvent(ev); err != nil {
			t.Fatalf("RecordEvent(%s/%s): %v", ev.Kind, ev.Key, err)
		}
	}

	// Upstream 0f41520: guard/dedup rows record requested volume + hint bytes separately;
	// only comparable output streams (cli_filter) supply a baseline.
	const (
		wantCalls    = 5
		wantRawBytes = 200000
		wantRetBytes = 500
		wantKept     = wantRawBytes - wantRetBytes
		wantReqBytes = 200000 + 120000 + 80000 + 10000
		wantHint     = 500 + 120 + 300 + 200
	)

	for _, target := range []identity.SessionID{sess, "all", "lifetime"} {
		counter := &eventQueryCounter{queryExecer: db.qe}
		q := db.Q
		q.qe = counter
		st, roi, err := q.StatsAndFeatureROI(target, 0)
		if err != nil {
			t.Fatalf("StatsAndFeatureROI(%q): %v", target, err)
		}
		if counter.reads != 1 {
			t.Fatalf("summary and feature totals must share one event scan for %q, got %d", target, counter.reads)
		}
		if st.Calls != wantCalls || st.TotalRawBytes != wantRawBytes || st.TotalReturnedBytes != wantRetBytes || st.KeptOutBytes != wantKept {
			t.Fatalf("Stats(%q) got calls=%d raw=%d ret=%d kept=%d, want %d %d %d %d",
				target, st.Calls, st.TotalRawBytes, st.TotalReturnedBytes, st.KeptOutBytes,
				wantCalls, wantRawBytes, wantRetBytes, wantKept)
		}
		if st.Breakdown.RequestedBytes != wantReqBytes || st.Breakdown.HintBytes != wantHint {
			t.Fatalf("Stats(%q) requested=%d hint=%d, want %d %d", target, st.Breakdown.RequestedBytes, st.Breakdown.HintBytes, wantReqBytes, wantHint)
		}
		if st.Breakdown.CLIFilterSavedBytes != 200000-500 {
			t.Fatalf("Stats(%q) CLIFilterSavedBytes=%d, want %d", target, st.Breakdown.CLIFilterSavedBytes, 200000-500)
		}

		if got := roi.Features["large_file_guard"]; got.Calls != 1 || got.SavedBytes != 0 {
			t.Fatalf("ROI(%q) large_file_guard=%+v", target, got)
		}
		if got := roi.Features["read_dedup"]; got.Calls != 1 || got.SavedBytes != 0 || got.Bypasses != 1 || got.BypassRate != 1.0 {
			t.Fatalf("ROI(%q) read_dedup=%+v", target, got)
		}
		if got := roi.Features["diff_read"]; got.Calls != 2 || got.SavedBytes != 0 {
			t.Fatalf("ROI(%q) diff_read=%+v", target, got)
		}
		if got := roi.Features["cli_filter"]; got.Calls != 1 || got.SavedBytes != 200000-500 {
			t.Fatalf("ROI(%q) cli_filter=%+v", target, got)
		}
	}
}

func TestIssue41FastReadAndFastEditCountedInFastTools(t *testing.T) {
	db := openTestDB(t)
	sess := identity.SessionID("sess-i41-fast")

	events := []Event{
		{SessionID: sess, Kind: "fast_slice", Tool: "read_slices", Bytes: 10000, SandboxBytes: 10000, ReturnedBytes: 1000},
		{SessionID: sess, Kind: "fast_read", Tool: "read_slices", Bytes: 20000, SandboxBytes: 20000, ReturnedBytes: 2000},
		{SessionID: sess, Kind: "fast_check", Tool: "run_checks", Bytes: 15000, SandboxBytes: 15000, ReturnedBytes: 500},
		{SessionID: sess, Kind: "fast_search", Tool: "batch_search", Bytes: 12000, SandboxBytes: 12000, ReturnedBytes: 1200},
		{SessionID: sess, Kind: "fast_edit", Tool: "apply_edits", Bytes: 8000, SandboxBytes: 8000, ReturnedBytes: 800},
	}
	for _, ev := range events {
		if _, err := db.RecordEvent(ev); err != nil {
			t.Fatalf("RecordEvent(%s): %v", ev.Kind, err)
		}
	}

	// Upstream 0f41520: fast_check/fast_search supply baseline (27000); all 5 delivered replies are deducted (5500).
	const wantSaved = (15000 + 12000) - (1000 + 2000 + 500 + 1200 + 800)
	st, err := db.Stats(sess, 0)
	if err != nil {
		t.Fatalf("Stats: %v", err)
	}
	if st.Breakdown.FastTools != 5 || st.Breakdown.FastToolSavedBytes != wantSaved {
		t.Fatalf("Breakdown fastTools=%d saved=%d, want 5 %d", st.Breakdown.FastTools, st.Breakdown.FastToolSavedBytes, wantSaved)
	}

	roi, err := db.FeatureROI(sess, 0)
	if err != nil {
		t.Fatalf("FeatureROI: %v", err)
	}
	ft := roi.Features["fast_tools"]
	if ft.Calls != 5 || ft.SavedBytes != wantSaved {
		t.Fatalf("ROI fast_tools=%+v, want calls=5 saved=%d", ft, wantSaved)
	}
	net, err := db.NetROI(sess, 0, 0)
	if err != nil || net.HonestTokensSaved != wantSaved/4 {
		t.Fatalf("NetROI saved=%d, want %d tokens after all five replies, err=%v", net.HonestTokensSaved, wantSaved/4, err)
	}
}

func TestIssue41NetROIEmptyDatabaseZeroSafe(t *testing.T) {
	db := openTestDB(t)
	for _, target := range []identity.SessionID{"all", "lifetime", "sess-missing"} {
		rep, err := db.NetROI(target, 0, 0)
		if err != nil {
			t.Fatalf("NetROI(%q): %v", target, err)
		}
		if rep.TrackedSessions != 0 || rep.ActiveSessions != 0 || rep.ZeroTriggerSessions != 0 {
			t.Fatalf("NetROI(%q) unexpected counts: %+v", target, rep)
		}
		if rep.ZeroTriggerPct != 0 || rep.BreakEvenSessions != 0 {
			t.Fatalf("NetROI(%q) unexpected pct/breakeven: %+v", target, rep)
		}
		if rep.StandingTaxTokensPerSession != DefaultStandingTaxTokens || rep.LazyStandingTaxTokensPerSession != DefaultLazyStandingTaxTokens {
			t.Fatalf("NetROI(%q) unexpected defaults: %+v", target, rep)
		}
		if rep.TotalStandingTaxTokens != 0 || rep.HonestTokensSaved != 0 || rep.NetTokensSingleTurn != 0 {
			t.Fatalf("NetROI(%q) unexpected totals: %+v", target, rep)
		}
		if rep.RecommendedToolLoading != "fast-eager" || rep.Recommendation != "" {
			t.Fatalf("NetROI(%q) unexpected rec: %+v", target, rep)
		}
	}
}

func TestIssue41NetROIHighZeroTriggerRecommendsLazy(t *testing.T) {
	db := openTestDB(t)
	insertMeta := func(k, v string) {
		t.Helper()
		if _, err := db.Q.qe.Exec(`INSERT OR REPLACE INTO meta (key, value) VALUES (?, ?)`, k, v); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 6; i++ {
		id := string(rune('a' + i))
		insertMeta("conv_turn_seq:z-turn-"+id, `{"v":1,"ts":1000}`)
		insertMeta("watchdog_lease:z-lease-"+id, `{"conversationId":"z-lease-`+id+`","phase":"IDLE"}`)
		insertMeta("session_workspace:z-ws-"+id, `{"cwd":"/tmp/ws","active":true}`)
	}
	insertMeta("session_workspace:z-turn-a", `{"cwd":"/tmp/ws"}`)
	insertMeta("conv_turn_seq:default", `{"v":1,"ts":1000}`)
	insertMeta("watchdog_lease:", `{"phase":"IDLE"}`)
	if _, err := db.RecordEvent(Event{
		SessionID: "act-1", Kind: "cli_filter", Tool: "run_command",
		Bytes: 1200, SandboxBytes: 1200, ReturnedBytes: 200,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.RecordEvent(Event{
		SessionID: "act-2", Kind: "interception", Tool: "read_file",
		Bytes: 200000, SandboxBytes: 200000, ReturnedBytes: 500,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.RecordEvent(Event{
		SessionID: "z-turn-a", Kind: "dedup", Tool: "read_file", Key: "dedup_bypass",
		Bytes: 50000, SandboxBytes: 50000, ReturnedBytes: 0,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.RecordEvent(Event{
		SessionID: "default", Kind: "cli_filter", Tool: "run_command",
		Bytes: 90000, SandboxBytes: 90000, ReturnedBytes: 0,
	}); err != nil {
		t.Fatal(err)
	}

	rep, err := db.NetROI("all", 0, 0)
	if err != nil {
		t.Fatalf("NetROI(all): %v", err)
	}
	const (
		wantSavedBytes = 1000 + (DefaultCutoffBytes - 500)
		wantSavedTok   = 11645
		wantTax        = 20 * DefaultStandingTaxTokens
		wantNet        = wantSavedTok - wantTax
	)
	if rep.TrackedSessions != 20 || rep.ActiveSessions != 2 || rep.ZeroTriggerSessions != 18 {
		t.Fatalf("unexpected counts: %+v", rep)
	}
	if rep.ZeroTriggerPct != 90.0 {
		t.Fatalf("ZeroTriggerPct=%v, want 90.0", rep.ZeroTriggerPct)
	}
	if rep.BreakEvenSessions != 1 {
		t.Fatalf("BreakEvenSessions=%d, want 1", rep.BreakEvenSessions)
	}
	if rep.HonestTokensSaved != wantSavedTok || rep.TotalStandingTaxTokens != wantTax || rep.NetTokensSingleTurn != wantNet {
		t.Fatalf("unexpected tokens: got saved=%d tax=%d net=%d, want %d %d %d",
			rep.HonestTokensSaved, rep.TotalStandingTaxTokens, rep.NetTokensSingleTurn,
			wantSavedTok, wantTax, wantNet)
	}
	if rep.RecommendedToolLoading != "lazy" {
		t.Fatalf("RecommendedToolLoading=%q, want lazy", rep.RecommendedToolLoading)
	}
	savings := fmt.Sprintf("~%d tokens/window", DefaultStandingTaxTokens-DefaultLazyStandingTaxTokens)
	if !strings.Contains(rep.Recommendation, "90.0%") || !strings.Contains(rep.Recommendation, "tool-loading lazy") || !strings.Contains(rep.Recommendation, savings) {
		t.Fatalf("unexpected recommendation: %q", rep.Recommendation)
	}

	single, err := db.NetROI("z-ws-a", 0, 300)
	if err != nil {
		t.Fatalf("NetROI(z-ws-a): %v", err)
	}
	if single.TrackedSessions != 1 || single.ActiveSessions != 0 || single.ZeroTriggerSessions != 1 || single.ZeroTriggerPct != 100.0 {
		t.Fatalf("unexpected single-session counts: %+v", single)
	}
	if single.LazyStandingTaxTokensPerSession != 300 || single.TotalStandingTaxTokens != 300 || single.NetTokensSingleTurn != -300 {
		t.Fatalf("expected custom lazyTax clamp to 300, got %+v", single)
	}
	if single.RecommendedToolLoading != "fast-eager" {
		t.Fatalf("single session (<5) should recommend fast-eager, got %+v", single)
	}
}

func TestIssue41NetROIHighActiveRecommendsFastEager(t *testing.T) {
	db := openTestDB(t)
	for i := 0; i < 6; i++ {
		sid := identity.SessionID("hot-" + string(rune('a'+i)))
		if _, err := db.RecordEvent(Event{
			SessionID: sid, Kind: "cli_filter", Tool: "run_command",
			Bytes: 20000, SandboxBytes: 20000, ReturnedBytes: 400,
		}); err != nil {
			t.Fatal(err)
		}
	}
	rep, err := db.NetROI("lifetime", 0, 0)
	if err != nil {
		t.Fatalf("NetROI(lifetime): %v", err)
	}
	if rep.TrackedSessions != 6 || rep.ActiveSessions != 6 || rep.ZeroTriggerSessions != 0 || rep.ZeroTriggerPct != 0 {
		t.Fatalf("unexpected counts: %+v", rep)
	}
	if rep.BreakEvenSessions != 6 || rep.NetTokensSingleTurn <= 0 {
		t.Fatalf("expected all 6 break-even and net positive, got %+v", rep)
	}
	if rep.RecommendedToolLoading != "fast-eager" || rep.Recommendation == "" {
		t.Fatalf("expected fast-eager recommendation, got %+v", rep)
	}

	// Later reads can outweigh a filter's savings without undoing its trigger.
	for _, sid := range []identity.SessionID{"hot-a", "hot-b", "hot-c"} {
		if _, err := db.RecordEvent(Event{SessionID: sid, Kind: "fast_slice", Tool: "read_slices", ReturnedBytes: 20000}); err != nil {
			t.Fatal(err)
		}
	}
	const netTokens = (6*(20000-400) - 3*20000) / 4
	for _, tc := range []struct {
		target           identity.SessionID
		saved, breakEven int64
	}{{"hot-a", 0, 0}, {"all", netTokens, 3}, {"app", netTokens, 3}} {
		rep, err := db.NetROI(tc.target, 1, 0)
		if err != nil || rep.ZeroTriggerSessions != 0 || rep.HonestTokensSaved != tc.saved || rep.BreakEvenSessions != tc.breakEven || rep.RecommendedToolLoading != "fast-eager" {
			t.Errorf("NetROI(%q) should retain all triggers and charge reads, got %+v, err=%v", tc.target, rep, err)
		}
	}
}

func TestIssue41NetROIWithOptionsToolLoadingRates(t *testing.T) {
	db := openTestDB(t)
	insertMeta := func(k, v string) {
		t.Helper()
		if _, err := db.Q.qe.Exec(`INSERT OR REPLACE INTO meta (key, value) VALUES (?, ?)`, k, v); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 6; i++ {
		insertMeta("conv_turn_seq:idle-"+string(rune('a'+i)), `{"v":1,"ts":1000}`)
	}
	if _, err := db.RecordEvent(Event{
		SessionID: "act-1", Kind: "cli_filter", Tool: "run_command",
		Bytes: 2000, SandboxBytes: 2000, ReturnedBytes: 400,
	}); err != nil {
		t.Fatal(err)
	}

	lazyRep, err := db.NetROIWithOptions("all", 0, NetROIOptions{CurrentToolLoading: "lazy"})
	if err != nil {
		t.Fatalf("NetROIWithOptions(lazy): %v", err)
	}
	if lazyRep.CurrentToolLoading != "lazy" || lazyRep.StandingTaxTokensPerSession != DefaultLazyStandingTaxTokens {
		t.Fatalf("unexpected lazy standing tax: %+v", lazyRep)
	}
	if lazyRep.RecommendedToolLoading != "lazy" {
		t.Fatalf("expected RecommendedToolLoading=lazy, got %+v", lazyRep)
	}
	if !strings.Contains(lazyRep.Recommendation, "Already running lazy tool-loading") || strings.Contains(lazyRep.Recommendation, "run agy-dart tool-loading lazy") {
		t.Fatalf("lazy mode must not tell user to re-run tool-loading lazy, got %q", lazyRep.Recommendation)
	}

	eagerRep, err := db.NetROIWithOptions("all", 0, NetROIOptions{CurrentToolLoading: "eager"})
	if err != nil {
		t.Fatalf("NetROIWithOptions(eager): %v", err)
	}
	if eagerRep.CurrentToolLoading != "eager" || eagerRep.StandingTaxTokensPerSession != DefaultEagerStandingTaxTokens {
		t.Fatalf("unexpected eager standing tax: %+v", eagerRep)
	}
	if eagerRep.RecommendedToolLoading != "lazy" {
		t.Fatalf("expected eager high zero-trigger to recommend lazy, got %+v", eagerRep)
	}
	hint := fmt.Sprintf("~%d tokens/window (%d -> %d)", DefaultEagerStandingTaxTokens-DefaultLazyStandingTaxTokens, DefaultEagerStandingTaxTokens, DefaultLazyStandingTaxTokens)
	if !strings.Contains(eagerRep.Recommendation, hint) {
		t.Fatalf("expected eager recommendation to reflect %s, got %q", hint, eagerRep.Recommendation)
	}

	hotDB := openTestDB(t)
	for i := 0; i < 6; i++ {
		if _, err := hotDB.RecordEvent(Event{
			SessionID: identity.SessionID("ehot-" + string(rune('a'+i))),
			Kind:      "cli_filter", Tool: "run_command",
			Bytes: 30000, SandboxBytes: 30000, ReturnedBytes: 400,
		}); err != nil {
			t.Fatal(err)
		}
	}
	eagerHot, err := hotDB.NetROIWithOptions("all", 0, NetROIOptions{CurrentToolLoading: "eager"})
	if err != nil {
		t.Fatalf("NetROIWithOptions(eager hot): %v", err)
	}
	if eagerHot.RecommendedToolLoading != "eager" || !strings.Contains(eagerHot.Recommendation, "supports eager loading") {
		t.Fatalf("expected active eager workload to support eager, got %+v", eagerHot)
	}
}

func TestIssue41NetROIAppWindowIncludesZeroTriggerMeta(t *testing.T) {
	db := openTestDB(t)
	insertMeta := func(k, v string) {
		t.Helper()
		if _, err := db.Q.qe.Exec(`INSERT OR REPLACE INTO meta (key, value) VALUES (?, ?)`, k, v); err != nil {
			t.Fatal(err)
		}
	}

	const sinceTs int64 = 1700000000000
	insertMeta("conv_turn_seq:old-turn", `{"v":1,"ts":1699999999999}`)
	insertMeta("watchdog_lease:old-lease", `{"updatedTs":1699999999000}`)
	insertMeta("session_workspace:old-ws", `{"updatedTs":1699999998000}`)
	insertMeta("conv_turn_seq:new-turn", `{"v":2,"ts":1700000000000}`)
	insertMeta("watchdog_lease:new-lease", `{"updatedTs":1700000005000}`)
	insertMeta("session_workspace:new-ws", `{"updatedTs":1700000010000}`)
	insertMeta("session_workspace:new-turn", `{"updatedTs":1700000010000}`)
	insertMeta("conv_turn_seq:default", `{"v":1,"ts":1700000010000}`)
	insertMeta("watchdog_lease:", `{"updatedTs":1700000010000}`)
	insertMeta("session_workspace:bad-json", `{oops`)

	if _, err := db.RecordEvent(Event{
		SessionID: "in-window-act", Kind: "cli_filter", Tool: "run_command",
		Bytes: 4000, SandboxBytes: 4000, ReturnedBytes: 400,
	}); err != nil {
		t.Fatal(err)
	}

	counter := &eventQueryCounter{queryExecer: db.qe}
	q := db.Q
	q.qe = counter
	rep, err := q.NetROIWithOptions("app", sinceTs, NetROIOptions{CurrentToolLoading: "fast-eager"})
	if err != nil {
		t.Fatalf("NetROIWithOptions(app): %v", err)
	}
	if counter.reads != 1 {
		t.Fatalf("tracked and active sessions must share one event scan, got %d", counter.reads)
	}
	if rep.TrackedSessions != 4 || rep.ActiveSessions != 1 || rep.ZeroTriggerSessions != 3 {
		t.Fatalf("expected 4 tracked (3 meta + 1 event), 1 active, 3 zero-trigger; got %+v", rep)
	}
	if rep.ZeroTriggerPct != 75.0 {
		t.Fatalf("ZeroTriggerPct=%v, want 75.0", rep.ZeroTriggerPct)
	}
}

func TestIssue41AppScopeRFC3339NanoLexicographicBug(t *testing.T) {
	runCase := func(t *testing.T, name string, since time.Time, eventAt time.Time, wantCount int64) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			db := openTestDB(t)
			seq, err := db.RecordEvent(Event{
				SessionID: "sess-rfc", Kind: "cli_filter", Tool: "run_command",
				Bytes: 4000, SandboxBytes: 4000, ReturnedBytes: 400,
			})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := db.Q.qe.Exec(`UPDATE events SET created_at = ? WHERE seq = ?`, eventAt.UTC().Format(time.RFC3339Nano), seq); err != nil {
				t.Fatal(err)
			}
			if _, err := db.Q.qe.Exec(
				`INSERT INTO sources (id, session_id, worktree, agent, kind, label, bytes_total, chunk_count, created_ts, created_at, accessed_ts) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				"src-rfc", "sess-rfc", ".", "antigravity", "document", "lbl", 1200, 2, 0, eventAt.UTC().Format(time.RFC3339Nano), eventAt.UnixMilli(),
			); err != nil {
				t.Fatal(err)
			}

			sinceMs := since.UnixMilli()
			st, err := db.Stats("app", sinceMs)
			if err != nil {
				t.Fatalf("Stats(app): %v", err)
			}
			if st.Calls != wantCount {
				t.Fatalf("Stats.Calls=%d, want %d (since=%s event=%s)", st.Calls, wantCount, since.UTC().Format(time.RFC3339Nano), eventAt.UTC().Format(time.RFC3339Nano))
			}
			if st.SourcesCount != wantCount {
				t.Fatalf("Stats.SourcesCount=%d, want %d", st.SourcesCount, wantCount)
			}

			roi, err := db.FeatureROI("app", sinceMs)
			if err != nil {
				t.Fatalf("FeatureROI(app): %v", err)
			}
			if roi.Features["cli_filter"].Calls != wantCount {
				t.Fatalf("FeatureROI cli_filter.Calls=%d, want %d", roi.Features["cli_filter"].Calls, wantCount)
			}

			net, err := db.NetROIWithOptions("app", sinceMs, NetROIOptions{CurrentToolLoading: "fast-eager"})
			if err != nil {
				t.Fatalf("NetROIWithOptions(app): %v", err)
			}
			if net.TrackedSessions != wantCount || net.ActiveSessions != wantCount {
				t.Fatalf("NetROI tracked=%d active=%d, want %d", net.TrackedSessions, net.ActiveSessions, wantCount)
			}
		})
	}

	base := time.Date(2026, 5, 1, 12, 0, 20, 0, time.UTC)
	runCase(t, "caseA_post_start_550ms_vs_exact_second", base, base.Add(550*time.Millisecond), 1)
	runCase(t, "caseB_pre_start_exact_second_vs_800ms", base.Add(800*time.Millisecond), base, 0)
}
