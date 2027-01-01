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

	// Multi-dir ambiguity, timestamp-header/CRLF normalization, and receipt claiming + post-purge guard.
	dirA, dirB := t.TempDir(), t.TempDir()
	anonA, anonB := identity.AnonymousSession(dirA), identity.AnonymousSession(dirB)
	addIn := func(sid identity.SessionID, wt, tool, text, receipt string) int64 {
		t.Helper()
		e := Event{SessionID: sid, Worktree: wt, Kind: "execution", Tool: tool,
			SandboxBytes: 10000, ReturnedBytes: len(text), ExecutionReceipt: receipt, Body: "secret-body", OK: true}
		e.BindReply(text)
		s, err := db.RecordEvent(e)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	addIn(anonA, dirA, "batch_search", "dup-across-roots", "")
	addIn(anonB, dirB, "batch_search", "dup-across-roots", "")
	if err := db.ClaimReplyStatsInDirs("owner-multi", []string{dirA, dirB}, "batch_search", "dup-across-roots", time.Now().UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if st, err := db.Stats("owner-multi", 0); err != nil || st.Calls != 0 {
		t.Fatalf("ambiguous cross-root reply should stay unclaimed: %+v %v", st, err)
	}

	addIn(anonB, dirB, "batch_search", "line1\nline2", "")
	withHeaders := "Created At: 2026-12-31T00:00:00Z\r\nCompleted At: 2026-12-31T00:00:01Z\r\nline1\r\nline2\r\n"
	if err := db.ClaimReplyStatsInDirs("owner-multi", []string{dirA, dirB}, "batch_search", withHeaders, time.Now().UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if st, err := db.Stats("owner-multi", 0); err != nil || st.Calls != 1 {
		t.Fatalf("normalized header+CRLF reply in second root should be claimed: %+v %v", st, err)
	}

	const receiptHex = "0123456789abcdef0123456789abcdef"
	recSeq := addIn(anonA, dirA, "ctx_execute", `{"executionReceipt":"`+receiptHex+`","ok":true}`, receiptHex)
	// Foreign directory cannot claim receipt.
	if err := db.ClaimExecutionReceiptStats("owner-foreign", []string{dirB}, receiptHex); err != nil {
		t.Fatal(err)
	}
	if st, err := db.Stats("owner-foreign", 0); err != nil || st.Calls != 0 {
		t.Fatalf("foreign workspace claimed receipt: %+v %v", st, err)
	}
	if err := db.ClaimExecutionReceiptStats("owner-rec", []string{dirA, dirB}, receiptHex); err != nil {
		t.Fatal(err)
	}
	if st, err := db.Stats("owner-rec", 0); err != nil || st.Calls != 1 {
		t.Fatalf("receipt owner stats missing: %+v %v", st, err)
	}
	if row, err := db.GetEventBySeq(recSeq, "owner-rec"); err != nil || row != nil {
		t.Fatalf("receipt claim leaked private workspace event: %+v %v", row, err)
	}
	// After PurgeSession clears claim_fingerprint, old transcript receipt must NOT reclaim the purged row.
	if _, err := db.Purge(PurgeSpec{Scope: PurgeSession, SessionID: "owner-rec"}); err != nil {
		t.Fatal(err)
	}
	if err := db.ClaimExecutionReceiptStats("owner-rec", []string{dirA}, receiptHex); err != nil {
		t.Fatal(err)
	}
	if st, err := db.Stats("owner-rec", 0); err != nil || st.Calls != 0 {
		t.Fatalf("purged receipt was reclaimed: %+v %v", st, err)
	}

	// Replay safety: once session-A claims an event, replaying session-A's single historical
	// transcript step must NOT steal an identical anonymous event created by session-B in the
	// same workspace and minute; session-B must still be able to claim its own event.
	dirReplay := t.TempDir()
	anonReplay := identity.AnonymousSession(dirReplay)
	nowMs := time.Now().UnixMilli()
	replayFP := ReplyFingerprint("identical-replay-body")
	addIn(anonReplay, dirReplay, "batch_search", "identical-replay-body", "")
	if err := db.ClaimReplayFingerprintStatsInDirs("sess-a", []string{dirReplay}, "batch_search", replayFP, nowMs, 1); err != nil {
		t.Fatal(err)
	}
	// Session B executes the exact same search within the same second.
	addIn(anonReplay, dirReplay, "batch_search", "identical-replay-body", "")
	// Session A replays its old single step -> already owns 1 == maxOwned(1), must NOT steal B's event.
	if err := db.ClaimReplayFingerprintStatsInDirs("sess-a", []string{dirReplay}, "batch_search", replayFP, nowMs, 1); err != nil {
		t.Fatal(err)
	}
	// Session B claims its own event -> should succeed cleanly.
	if err := db.ClaimReplayFingerprintStatsInDirs("sess-b", []string{dirReplay}, "batch_search", replayFP, nowMs, 1); err != nil {
		t.Fatal(err)
	}
	if stA, err := db.Stats("sess-a", 0); err != nil || stA.Calls != 1 {
		t.Fatalf("sess-a replay stole sibling event: %+v %v", stA, err)
	}
	if stB, err := db.Stats("sess-b", 0); err != nil || stB.Calls != 1 {
		t.Fatalf("sess-b could not claim its own event: %+v %v", stB, err)
	}
	// Multi-call replay: if sess-a legitimately ran a 2nd identical search, maxOwned=2 allows
	// claiming only that 2nd event while still refusing to steal a subsequent 3rd event from sess-b.
	addIn(anonReplay, dirReplay, "batch_search", "identical-replay-body", "")
	if err := db.ClaimReplayFingerprintStatsInDirs("sess-a", []string{dirReplay}, "batch_search", replayFP, nowMs, 2); err != nil {
		t.Fatal(err)
	}
	addIn(anonReplay, dirReplay, "batch_search", "identical-replay-body", "")
	if err := db.ClaimReplayFingerprintStatsInDirs("sess-a", []string{dirReplay}, "batch_search", replayFP, nowMs, 2); err != nil {
		t.Fatal(err)
	}
	if err := db.ClaimReplayFingerprintStatsInDirs("sess-b", []string{dirReplay}, "batch_search", replayFP, nowMs, 2); err != nil {
		t.Fatal(err)
	}
	if stA, err := db.Stats("sess-a", 0); err != nil || stA.Calls != 2 {
		t.Fatalf("sess-a multi-call replay mismatch: %+v %v", stA, err)
	}
	if stB, err := db.Stats("sess-b", 0); err != nil || stB.Calls != 2 {
		t.Fatalf("sess-b multi-call replay mismatch: %+v %v", stB, err)
	}

	// Cross-directory replay safety: A's call #1 used candidate dirs [X, Y] and landed in Y,
	// A's call #2 targeted [X], and B also ran in [X]. Replaying A's call #2 with expectedCount=2
	// must see A already owns 2 rows across all dirs (Y + X) and must NOT steal B's row in X.
	dirX, dirY := t.TempDir(), t.TempDir()
	anonX, anonY := identity.AnonymousSession(dirX), identity.AnonymousSession(dirY)
	crossFP := ReplyFingerprint("cross-root-replay-body")
	addIn(anonY, dirY, "batch_search", "cross-root-replay-body", "")
	if err := db.ClaimReplayFingerprintStatsInDirs("cross-a", []string{dirX, dirY}, "batch_search", crossFP, nowMs, 1); err != nil {
		t.Fatal(err)
	}
	addIn(anonX, dirX, "batch_search", "cross-root-replay-body", "")
	if err := db.ClaimReplayFingerprintStatsInDirs("cross-a", []string{dirX}, "batch_search", crossFP, nowMs, 2); err != nil {
		t.Fatal(err)
	}
	addIn(anonX, dirX, "batch_search", "cross-root-replay-body", "")
	if err := db.ClaimReplayFingerprintStatsInDirs("cross-a", []string{dirX}, "batch_search", crossFP, nowMs, 2); err != nil {
		t.Fatal(err)
	}
	if err := db.ClaimReplayFingerprintStatsInDirs("cross-b", []string{dirX}, "batch_search", crossFP, nowMs, 1); err != nil {
		t.Fatal(err)
	}
	if stA, err := db.Stats("cross-a", 0); err != nil || stA.Calls != 2 {
		t.Fatalf("cross-a stole sibling row across roots: %+v %v", stA, err)
	}
	if stB, err := db.Stats("cross-b", 0); err != nil || stB.Calls != 1 {
		t.Fatalf("cross-b missed its own row: %+v %v", stB, err)
	}

	// 60-second lower boundary replay safety: A's call #1 DB created_at is 0.5s before its
	// completion time (at t0 - 0.5s), call #2 is at t0 + 60s, and B also runs at t0 + 60s.
	// Replaying A's call #2 (expectedCount=2) must still count call #1 in [-2m, +2s] and not steal B.
	dirEdge := t.TempDir()
	anonEdge := identity.AnonymousSession(dirEdge)
	edgeFP := ReplyFingerprint("edge-60s-replay-body")
	t0 := time.Now().UTC().Truncate(time.Second)
	t1 := t0.Add(60 * time.Second)
	seqEdge1 := addIn(anonEdge, dirEdge, "batch_search", "edge-60s-replay-body", "")
	if _, err := db.Q.qe.Exec(`UPDATE events SET created_at = ?, claimed_conv = ? WHERE seq = ?`,
		t0.Add(-500*time.Millisecond).Format("2006-01-02T15:04:05.000000000Z"), "edge-a", seqEdge1); err != nil {
		t.Fatal(err)
	}
	seqEdge2 := addIn(anonEdge, dirEdge, "batch_search", "edge-60s-replay-body", "")
	if _, err := db.Q.qe.Exec(`UPDATE events SET created_at = ?, claimed_conv = ? WHERE seq = ?`,
		t1.Format("2006-01-02T15:04:05.000000000Z"), "edge-a", seqEdge2); err != nil {
		t.Fatal(err)
	}
	seqEdgeB := addIn(anonEdge, dirEdge, "batch_search", "edge-60s-replay-body", "")
	if _, err := db.Q.qe.Exec(`UPDATE events SET created_at = ? WHERE seq = ?`,
		t1.Format("2006-01-02T15:04:05.000000000Z"), seqEdgeB); err != nil {
		t.Fatal(err)
	}
	if err := db.ClaimReplayFingerprintStatsInDirs("edge-a", []string{dirEdge}, "batch_search", edgeFP, t1.UnixMilli(), 2); err != nil {
		t.Fatal(err)
	}
	if err := db.ClaimReplayFingerprintStatsInDirs("edge-b", []string{dirEdge}, "batch_search", edgeFP, t1.UnixMilli(), 1); err != nil {
		t.Fatal(err)
	}
	if stA, err := db.Stats("edge-a", 0); err != nil || stA.Calls != 2 {
		t.Fatalf("edge-a stole sibling row at 60s boundary: %+v %v", stA, err)
	}
	if stB, err := db.Stats("edge-b", 0); err != nil || stB.Calls != 1 {
		t.Fatalf("edge-b missed its own row at 60s boundary: %+v %v", stB, err)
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
