package store

import (
	"testing"
	"time"

	"agy-dart/internal/identity"
)

func TestReplyStatsAreScopedWithoutGrantingContentAccess(t *testing.T) {
	db := openTestDB(t)
	dir := t.TempDir()
	anon := identity.AnonymousSession(dir)
	add := func(sid identity.SessionID, text string) int64 {
		t.Helper()
		e := Event{SessionID: sid, Worktree: dir, Kind: "execution",
			Tool: "ctx_execute", SandboxBytes: 12000, ReturnedBytes: len(text), Body: "private", OK: true}
		e.BindReply(text)
		seq, err := db.RecordEvent(e)
		if err != nil {
			t.Fatal(err)
		}
		return seq
	}
	add(anon, "ambiguous")
	add(anon, "ambiguous")
	add(anon, "old")
	seq := add(anon, "current")
	add(anon, "same result")
	add("named", "same result")
	if err := db.ClaimReplyStats("named", dir, "ctx_execute", "same result", time.Now().UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if st, err := db.Stats("named", 0); err != nil || st.Calls != 1 {
		t.Fatalf("host callback double-counted a direct reply: %d %v", st.Calls, err)
	}
	for _, text := range []string{"ambiguous", "old", "current"} {
		now := time.Now()
		if text == "old" {
			now = now.Add(time.Hour)
		}
		if err := db.ClaimReplyStats("owner", dir, "ctx_execute", text, now.UnixMilli()); err != nil {
			t.Fatal(err)
		}
	}
	st, err := db.Stats("owner", 0)
	if err != nil || st.Calls != 1 || st.TotalReturnedBytes != 7 {
		t.Fatalf("only the fresh, unambiguous reply belongs here: %+v %v", st, err)
	}
	if net, err := db.NetROI("owner", 0, 0); err != nil || net.HonestTokensSaved != st.TokensKeptOut {
		t.Fatalf("net ROI disagrees with stats: %+v %v", net, err)
	}
	if row, err := db.GetEventBySeq(seq, "owner"); err != nil || row != nil {
		t.Fatalf("stats exposed a workspace event: %+v %v", row, err)
	}
	if _, err := db.Purge(PurgeSpec{Scope: PurgeSession, SessionID: "owner"}); err != nil {
		t.Fatal(err)
	}
	if st, err := db.Stats("owner", 0); err != nil || st.Calls != 0 {
		t.Fatalf("stale attribution after reset: %+v %v", st, err)
	}
	if row, err := db.GetEventBySeq(seq, identity.AnonymousSession(dir)); err != nil || row == nil {
		t.Fatalf("reset removed a workspace event: %v", err)
	}
}

func TestSavingsAccountingComparableOutputAndLegacyIsolation(t *testing.T) {
	db := openTestDB(t)
	sess := identity.SessionID("sess-acct")

	// Legacy row omitting output_bytes stays NULL and is excluded from avoided output.
	if _, err := db.Q.qe.Exec(
		`INSERT INTO events(session_id, worktree, agent, kind, tool, bytes, sandbox_bytes, returned_bytes, created_at, accessed_at)
		 VALUES (?, 'test', 'antigravity', 'interception', 'run_command', 32768, 32768, 0, '2020-01-01T00:00:00Z', '2020-01-01T00:00:00Z')`,
		string(sess),
	); err != nil {
		t.Fatal(err)
	}

	// Paired execution: 1,000,000 -> 4 B must cap savingsPercent at 99.9% (never round up to 100%).
	if _, err := db.RecordEvent(Event{
		SessionID: sess, Kind: "execution", Tool: "ctx_execute",
		Bytes: 1_000_000, SandboxBytes: 1_000_000, ReturnedBytes: 2, OutputBytes: new(4),
	}); err != nil {
		t.Fatal(err)
	}
	// Incomplete direct output (bytes > 0, sandbox_bytes == 0) increments incompleteCalls.
	if _, err := db.RecordEvent(Event{
		SessionID: sess, Kind: "cli_filter", Tool: "run_command",
		Bytes: 50000, SandboxBytes: 0, ReturnedBytes: 100,
	}); err != nil {
		t.Fatal(err)
	}
	// Guard hint with unknown requested size.
	if _, err := db.RecordEvent(Event{
		SessionID: sess, Kind: "interception", Tool: "run_command", Key: "command_guard",
		Bytes: 0, SandboxBytes: 0, ReturnedBytes: 250,
	}); err != nil {
		t.Fatal(err)
	}
	// Indexing volume stays in indexedBytes and deducts only the delivered reply.
	if _, err := db.RecordEvent(Event{
		SessionID: sess, Kind: "index", Tool: "ctx_index",
		Bytes: 40000, SandboxBytes: 40000, ReturnedBytes: 200,
	}); err != nil {
		t.Fatal(err)
	}
	// Retrieval reply deducts delivered bytes and is excluded from RecentEvents resume window.
	if _, err := db.RecordEvent(Event{
		SessionID: sess, Kind: "execution", Tool: "ctx_execute", OK: false,
		Bytes: 500, SandboxBytes: 500, ReturnedBytes: 100,
	}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		if _, err := db.RecordEvent(Event{
			SessionID: sess, Kind: "retrieval", Tool: "ctx_search", OK: true,
			ReturnedBytes: 300,
		}); err != nil {
			t.Fatal(err)
		}
	}

	for _, target := range []identity.SessionID{sess, "all", "lifetime"} {
		st, err := db.Stats(target, 0)
		if err != nil {
			t.Fatalf("Stats(%q): %v", target, err)
		}
		wantRaw := int64(1_000_500)
		wantRet := int64(4 + 100 + 200 + 100 + 1500)
		if st.TotalRawBytes != wantRaw || st.TotalReturnedBytes != wantRet {
			t.Fatalf("Stats(%q) raw=%d ret=%d, want %d %d", target, st.TotalRawBytes, st.TotalReturnedBytes, wantRaw, wantRet)
		}
		if st.NetBytes != wantRaw-wantRet || st.KeptOutBytes != wantRaw-wantRet {
			t.Fatalf("Stats(%q) net=%d kept=%d, want %d", target, st.NetBytes, st.KeptOutBytes, wantRaw-wantRet)
		}
		if st.SavingsPercent != 99.8 && st.SavingsPercent != 99.9 {
			t.Fatalf("Stats(%q) unexpected savingsPercent=%v", target, st.SavingsPercent)
		}
		if st.Breakdown.LegacyCalls != 1 || st.Breakdown.IncompleteCalls != 1 ||
			st.Breakdown.UnknownRequests != 1 || st.Breakdown.HintBytes != 250 ||
			st.Breakdown.IndexedBytes != 40000 || st.Breakdown.RetrievedBytes != 1500 {
			t.Fatalf("Stats(%q) unexpected breakdown: %+v", target, st.Breakdown)
		}
		if st.TokenEstimate == "" {
			t.Fatalf("expected tokenEstimate explanation label")
		}
		net, err := db.NetROI(target, 0, 0)
		if err != nil || net.HonestTokensSaved != st.TokensKeptOut {
			t.Fatalf("NetROI(%q) saved=%d, want %d comparable tokens, err=%v", target, net.HonestTokensSaved, st.TokensKeptOut, err)
		}
	}

	// Verify 99.9% cap on a clean 1,000,000 -> 4 B session.
	capSess := identity.SessionID("sess-cap999")
	if _, err := db.RecordEvent(Event{
		SessionID: capSess, Kind: "execution", Tool: "ctx_execute",
		Bytes: 1_000_000, SandboxBytes: 1_000_000, ReturnedBytes: 4,
	}); err != nil {
		t.Fatal(err)
	}
	capStats, err := db.Stats(capSess, 0)
	if err != nil {
		t.Fatal(err)
	}
	if capStats.SavingsPercent != 99.9 || capStats.TokensKeptOut != 249999 {
		t.Fatalf("expected 99.9%% cap and 249999 tokens, got %+v", capStats)
	}

	// App scope excludes 2020 legacy row.
	appStats, err := db.Stats("app", time.Now().Add(-time.Minute).UnixMilli())
	if err != nil {
		t.Fatal(err)
	}
	if appStats.Breakdown.LegacyCalls != 0 {
		t.Fatalf("expected 0 legacyCalls in recent app scope, got %d", appStats.Breakdown.LegacyCalls)
	}

	// RecentEvents must retain the failed ctx_execute despite 5 subsequent retrieval calls.
	recent, err := db.RecentEvents(sess, 5)
	if err != nil {
		t.Fatal(err)
	}
	foundFail := false
	for _, ev := range recent {
		if ev.Tool == "ctx_execute" && !ev.OK {
			foundFail = true
		}
		if ev.Kind == "retrieval" {
			t.Fatalf("retrieval event leaked into RecentEvents: %+v", ev)
		}
	}
	if !foundFail {
		t.Fatalf("expected failed ctx_execute retained in RecentEvents, got %+v", recent)
	}
}
