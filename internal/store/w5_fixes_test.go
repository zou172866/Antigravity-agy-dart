package store

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agy-dart/internal/identity"
	"agy-dart/internal/pathutil"
)

func TestCheckpointVerificationSummaryRedactsBeforeTruncate(t *testing.T) {
	db := openTestDB(t)
	sess := identity.SessionID("conv-t053")
	secret := "sk-ant-api03-abcdefghijklmnopqrstuvwxyz1234567890"
	prefix := strings.Repeat("x", 205)
	passed := false
	exitCode := 1
	if _, err := db.RecordVerification(sess, Verification{
		Kind:     "test",
		Name:     "unit",
		Command:  "go test ./...",
		Passed:   &passed,
		ExitCode: &exitCode,
		Summary:  prefix + " " + secret,
	}); err != nil {
		t.Fatalf("RecordVerification: %v", err)
	}

	var raw string
	if err := db.Q.qe.QueryRow("SELECT last_test_json FROM session_checkpoints WHERE session_id = ?", string(sess)).Scan(&raw); err != nil {
		t.Fatalf("query session_checkpoints: %v", err)
	}
	if strings.Contains(raw, "sk-ant-api03-") {
		t.Fatalf("unredacted secret prefix persisted in session_checkpoints: %s", raw)
	}
	if !strings.Contains(raw, "[REDACTED:") {
		t.Fatalf("expected redaction marker in summary, got: %s", raw)
	}
	var slot VerificationSlot
	if err := json.Unmarshal([]byte(raw), &slot); err != nil {
		t.Fatalf("unmarshal slot: %v", err)
	}
	if strings.Contains(slot.Summary, "sk-ant-api03-") {
		t.Fatalf("slot.Summary leaked secret prefix: %q", slot.Summary)
	}
	if len(slot.UnresolvedFailures) == 0 || strings.Contains(slot.UnresolvedFailures[0].Summary, "sk-ant-api03-") {
		t.Fatalf("unresolved failure leaked or omitted summary: %+v", slot.UnresolvedFailures)
	}
}

func TestPurgeStaleParsesEventTimestamps(t *testing.T) {
	insertEv := func(db *DB, key, createdAt string) {
		t.Helper()
		if _, err := db.Q.qe.Exec(
			`INSERT INTO events(session_id, worktree, agent, kind, key, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
			"conv-t054", "/repo", "antigravity", "execution", key, createdAt,
		); err != nil {
			t.Fatalf("insert event %s: %v", key, err)
		}
	}
	remainingKeys := func(db *DB) map[string]bool {
		t.Helper()
		rows, err := db.Q.qe.Query("SELECT key FROM events WHERE session_id = 'conv-t054'")
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		out := map[string]bool{}
		for rows.Next() {
			var k string
			if err := rows.Scan(&k); err != nil {
				t.Fatal(err)
			}
			out[k] = true
		}
		return out
	}

	// Case A: whole-second cutoff vs 9-digit fractional event after cutoff.
	dbA := openTestDB(t)
	cutoffA := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	nowA := cutoffA.Add(24 * time.Hour)
	insertEv(dbA, "after_frac_9", "2026-12-01T12:00:00.500000000Z")
	insertEv(dbA, "before_frac_9", "2026-12-01T11:59:59.500000000Z")
	insertEv(dbA, "exact_cutoff", "2026-12-01T12:00:00Z")
	if _, err := dbA.Purge(PurgeSpec{Scope: PurgeStale, OlderThanDays: 1, NowMs: nowA.UnixMilli()}); err != nil {
		t.Fatalf("PurgeStale A: %v", err)
	}
	gotA := remainingKeys(dbA)
	if !gotA["after_frac_9"] || !gotA["exact_cutoff"] || gotA["before_frac_9"] {
		t.Fatalf("Case A mismatch: got=%v, want after_frac_9=true exact_cutoff=true before_frac_9=false", gotA)
	}

	// Case B: fractional cutoff vs whole-second event before cutoff and positive UTC offset before cutoff.
	dbB := openTestDB(t)
	cutoffB := time.Date(2026, 12, 1, 12, 0, 0, 500_000_000, time.UTC)
	nowB := cutoffB.Add(24 * time.Hour)
	insertEv(dbB, "before_whole", "2026-12-01T12:00:00Z")
	insertEv(dbB, "equal_short_frac", "2026-12-01T12:00:00.5Z")
	insertEv(dbB, "before_pos_offset", "2026-12-01T14:00:00+03:00") // 11:00:00Z
	insertEv(dbB, "after_neg_offset", "2026-12-01T05:00:00-08:00")  // 13:00:00Z
	if _, err := dbB.Purge(PurgeSpec{Scope: PurgeStale, OlderThanDays: 1, NowMs: nowB.UnixMilli()}); err != nil {
		t.Fatalf("PurgeStale B: %v", err)
	}
	gotB := remainingKeys(dbB)
	if gotB["before_whole"] || gotB["before_pos_offset"] || !gotB["equal_short_frac"] || !gotB["after_neg_offset"] {
		t.Fatalf("Case B mismatch: got=%v, want before_whole=false before_pos_offset=false equal_short_frac=true after_neg_offset=true", gotB)
	}

	// Case C: fast-path UTC Z and RFC3339Nano Z bulk delete vs malformed strings and extreme offsets near cutoff.
	dbC := openTestDB(t)
	cutoffC := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	nowC := cutoffC.Add(24 * time.Hour)
	insertEv(dbC, "old_utc_z", "2026-11-08T12:00:00Z")
	insertEv(dbC, "old_utc_nano_z", "2026-11-08T12:00:00.123456Z")
	insertEv(dbC, "old_utc_nano9_z", "2026-11-08T12:00:00.123456789Z")
	insertEv(dbC, "malformed_bogus", "bogus")
	insertEv(dbC, "malformed_empty_frac", "2026-11-08T12:00:00.Z")
	insertEv(dbC, "malformed_alpha_frac", "2026-11-08T12:00:00.12a3Z")
	insertEv(dbC, "malformed_bad_date", "2026-02-30T12:00:00Z")
	insertEv(dbC, "after_neg_2359", "2026-12-09T12:02:00-23:59")  // 2026-12-10T12:01:00Z
	insertEv(dbC, "before_pos_2359", "2026-12-11T11:58:00+23:59") // 2026-12-10T11:59:00Z
	resC, err := dbC.Purge(PurgeSpec{Scope: PurgeStale, OlderThanDays: 1, NowMs: nowC.UnixMilli()})
	if err != nil {
		t.Fatalf("PurgeStale C: %v", err)
	}
	if resC.DeletedRows != 4 {
		t.Fatalf("Case C DeletedRows=%d, want 4", resC.DeletedRows)
	}
	gotC := remainingKeys(dbC)
	for _, wantDeleted := range []string{"old_utc_z", "old_utc_nano_z", "old_utc_nano9_z", "before_pos_2359"} {
		if gotC[wantDeleted] {
			t.Fatalf("Case C expected %s deleted, remaining=%v", wantDeleted, gotC)
		}
	}
	for _, wantKept := range []string{"malformed_bogus", "malformed_empty_frac", "malformed_alpha_frac", "malformed_bad_date", "after_neg_2359"} {
		if !gotC[wantKept] {
			t.Fatalf("Case C expected %s preserved, remaining=%v", wantKept, gotC)
		}
	}
}

func TestPruneStaleMetaAbortsOnQueryError(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "t055.db")
	db, err := Open(pathutil.Abs(dbPath), CreateIfMissing, ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	nowMs := time.Now().UnixMilli()
	if _, err := db.Q.qe.Exec(
		`INSERT INTO sources(id, session_id, worktree, agent, kind, label, bytes_total, chunk_count, created_ts, created_at, accessed_ts)
		 VALUES ('src-live', 'conv-live', '/repo', 'antigravity', 'execution', 'live', 10, 1, ?, '2026-12-01T00:00:00Z', ?)`,
		nowMs, nowMs,
	); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Q.qe.Exec(`INSERT INTO meta(key, value) VALUES ('jit_idx:live', '{"sourceId":"src-live"}')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Q.qe.Exec(`INSERT INTO meta(key, value) VALUES ('read_history:conv-live', '{}')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Q.qe.Exec(`DROP TABLE ghost_interceptions`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Q.pruneStaleMeta(nowMs - 1000); err == nil {
		t.Fatal("expected pruneStaleMeta to fail when activeConvs query errors")
	}
	var cnt int
	if err := db.Q.qe.QueryRow(`SELECT COUNT(*) FROM meta WHERE key IN ('jit_idx:live', 'read_history:conv-live')`).Scan(&cnt); err != nil {
		t.Fatal(err)
	}
	if cnt != 2 {
		t.Fatalf("expected live meta entries preserved on error, remaining=%d want 2", cnt)
	}

	// Also verify failing sources query preserves jit_idx:*.
	db2Path := filepath.Join(t.TempDir(), "t055b.db")
	db2, err := Open(pathutil.Abs(db2Path), CreateIfMissing, ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer db2.Close()
	if _, err := db2.Q.qe.Exec(`INSERT INTO meta(key, value) VALUES ('jit_idx:live', '{"sourceId":"src-live"}')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db2.Q.qe.Exec(`DROP TABLE sources`); err != nil {
		t.Fatal(err)
	}
	if _, err := db2.Q.pruneStaleMeta(nowMs - 1000); err == nil {
		t.Fatal("expected pruneStaleMeta to fail when liveSources query errors")
	}
	if err := db2.Q.qe.QueryRow(`SELECT COUNT(*) FROM meta WHERE key = 'jit_idx:live'`).Scan(&cnt); err != nil {
		t.Fatal(err)
	}
	if cnt != 1 {
		t.Fatalf("expected jit_idx:live preserved when sources query fails, remaining=%d", cnt)
	}
}

func TestMetaFloatTimestampsAndNegativeUTCOffset(t *testing.T) {
	ts, ok := parseMetaTimestampMs(`{"ts":1797000000123.75}`)
	if !ok || ts != 1797000000123 {
		t.Fatalf("parseMetaTimestampMs float ts = (%d, %v), want (1797000000123, true)", ts, ok)
	}
	hb, ok := parseMetaTimestampMs(`{"lastHeartbeatTs":1797000000999.5}`)
	if !ok || hb != 1797000000999 {
		t.Fatalf("parseMetaTimestampMs lastHeartbeatTs = (%d, %v), want (1797000000999, true)", hb, ok)
	}
	if got := extractMetaJSONTimestamp(`{"updatedTs":1797000000500.25}`); got != 1797000000500 {
		t.Fatalf("extractMetaJSONTimestamp float updatedTs = %d, want 1797000000500", got)
	}
	if got := extractMetaJSONTimestamp(`{"ts":1797000000100.9}`); got != 1797000000100 {
		t.Fatalf("extractMetaJSONTimestamp float ts = %d, want 1797000000100", got)
	}
	if got := extractMetaJSONTimestamp(`{"updated_ts":1797000000200.5}`); got != 1797000000200 {
		t.Fatalf("extractMetaJSONTimestamp float updated_ts = %d, want 1797000000200", got)
	}
	if got := extractMetaJSONTimestamp(`{"lastHeartbeatTs":1797000000300.5}`); got != 1797000000300 {
		t.Fatalf("extractMetaJSONTimestamp float lastHeartbeatTs = %d, want 1797000000300", got)
	}

	db := openTestDB(t)
	since := time.Date(2026, 12, 20, 5, 0, 0, 0, time.UTC)
	negOffset := "2026-12-20T00:00:00-08:00" // 2026-12-20T08:00:00Z >= 05:00:00Z
	if _, err := db.Q.qe.Exec(
		`INSERT INTO events(session_id, worktree, agent, kind, key, bytes, sandbox_bytes, returned_bytes, created_at)
		 VALUES ('conv-neg', '/repo', 'antigravity', 'cli_filter', 'go_test', 8000, 8000, 400, ?)`,
		negOffset,
	); err != nil {
		t.Fatal(err)
	}
	st, err := db.Stats("app", since.UnixMilli())
	if err != nil {
		t.Fatalf("Stats(app): %v", err)
	}
	if st.Calls != 1 {
		t.Fatalf("Stats(app) dropped negative-offset event: calls=%d want 1", st.Calls)
	}
	roi, err := db.Q.NetROIWithOptions("app", since.UnixMilli(), NetROIOptions{})
	if err != nil {
		t.Fatalf("NetROIWithOptions(app): %v", err)
	}
	if roi.TrackedSessions != 1 || roi.ActiveSessions != 1 {
		t.Fatalf("NetROIWithOptions(app) dropped negative-offset event: tracked=%d active=%d", roi.TrackedSessions, roi.ActiveSessions)
	}
}

func TestSQLLikeWildcardsEscaped(t *testing.T) {
	db := openTestDB(t)
	lookalikes := []struct {
		k, v string
	}{
		{"watchdogXlease:child-x", `{"rootSessionId":"root-1"}`},
		{"sessionXworkspace:conv-1", `{"dir":"/tmp/fake"}`},
		{"readXhistory:fake", `{"v":"{\"ws\":\"/repo\"}"}`},
		{"jitXidx:fake", `{"sourceId":"missing"}`},
		{"watchdog_lease:child-real", `{"rootSessionId":"root-1"}`},
		{"session_workspace:conv-1", `{"dir":"/repo"}`},
		{"WATCHDOG_LEASE:upper-case", `{"rootSessionId":"root-1"}`},
	}
	for _, row := range lookalikes {
		if _, err := db.Q.qe.Exec(`INSERT INTO meta(key, value) VALUES (?, ?)`, row.k, row.v); err != nil {
			t.Fatal(err)
		}
	}

	fam := SessionFamilyIDs(db.Q, identity.ConvID("root-1"))
	famSet := map[string]bool{}
	for _, id := range fam {
		famSet[string(id)] = true
	}
	if !famSet["child-real"] || famSet["child-x"] || len(fam) != 1 {
		t.Fatalf("SessionFamilyIDs unexpected match: %v", fam)
	}

	metaRows := db.Q.QueryMetaWorkspaceRows("all")
	gotKeys := map[string]bool{}
	for _, r := range metaRows {
		gotKeys[r.Key] = true
	}
	if gotKeys["watchdogXlease:child-x"] || gotKeys["sessionXworkspace:conv-1"] {
		t.Fatalf("QueryMetaWorkspaceRows matched LIKE wildcard lookalike: %v", metaRows)
	}
	if !gotKeys["watchdog_lease:child-real"] || !gotKeys["session_workspace:conv-1"] {
		t.Fatalf("QueryMetaWorkspaceRows missed valid keys: %v", metaRows)
	}

	if _, err := db.Q.pruneStaleMeta(time.Now().UnixMilli()); err != nil {
		t.Fatalf("pruneStaleMeta: %v", err)
	}
	var jitX int
	if err := db.Q.qe.QueryRow(`SELECT COUNT(*) FROM meta WHERE key = 'jitXidx:fake'`).Scan(&jitX); err != nil || jitX != 1 {
		t.Fatalf("pruneStaleMeta deleted jitXidx:fake lookalike: count=%d err=%v", jitX, err)
	}

	if err := purgeWorktreeReadHistoryMeta(db.Q, "/repo", "/repo"); err != nil {
		t.Fatalf("purgeWorktreeReadHistoryMeta: %v", err)
	}
	var readX int
	if err := db.Q.qe.QueryRow(`SELECT COUNT(*) FROM meta WHERE key = 'readXhistory:fake'`).Scan(&readX); err != nil || readX != 1 {
		t.Fatalf("purgeWorktreeReadHistoryMeta deleted readXhistory:fake lookalike: count=%d err=%v", readX, err)
	}

	if _, err := db.Purge(PurgeSpec{Scope: PurgeAll}); err != nil {
		t.Fatalf("PurgeAll: %v", err)
	}
	var remaining int
	if err := db.Q.qe.QueryRow(`SELECT COUNT(*) FROM meta WHERE key IN ('watchdogXlease:child-x', 'sessionXworkspace:conv-1', 'readXhistory:fake', 'jitXidx:fake')`).Scan(&remaining); err != nil {
		t.Fatal(err)
	}
	if remaining != 4 {
		t.Fatalf("PurgeAll deleted wildcard lookalike keys: remaining=%d want 4", remaining)
	}
}

func TestSplitWordHitsPropagatesQueryError(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "t065.db")
	db, err := Open(pathutil.Abs(dbPath), CreateIfMissing, ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Q.qe.Exec(`DROP TABLE chunks_tri`); err != nil {
		t.Fatal(err)
	}
	_, err = db.Q.splitWordHits("SEAMWORDXYZ", &trigramScopeInfo{}, 0, 5)
	if err == nil {
		t.Fatal("expected splitWordHits to propagate chunks_tri query error")
	}
}

func TestStatsSourceCollisionAndErrors(t *testing.T) {
	db := openTestDB(t)
	now := time.Now().UTC()
	nowIso := now.Format("2006-01-02T15:04:05.000000000Z")
	nowMs := now.UnixMilli()

	// Insert a source of size 1000 and an unrelated ctx_index event pointing at a DIFFERENT source_id with sandbox_bytes = 1000.
	if _, err := db.Q.qe.Exec(
		`INSERT INTO sources(id, session_id, worktree, agent, kind, label, bytes_total, chunk_count, created_ts, created_at, accessed_ts)
		 VALUES ('src-unrecorded', 'conv-t067', '/repo', 'antigravity', 'file', 'a.txt', 1000, 1, ?, ?, ?)`,
		nowMs, nowIso, nowMs,
	); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Q.qe.Exec(
		`INSERT INTO events(session_id, worktree, agent, kind, tool, source_id, bytes, sandbox_bytes, returned_bytes, output_bytes, created_at)
		 VALUES ('conv-t067', '/repo', 'antigravity', 'index', 'ctx_index', 'src-other', 1000, 1000, 100, 100, ?)`,
		nowIso,
	); err != nil {
		t.Fatal(err)
	}

	// Upstream 0f41520: indexing volume is reported in breakdown.IndexedBytes, never TotalRawBytes.
	st, err := db.Stats("conv-t067", 0)
	if err != nil {
		t.Fatalf("Stats: %v", err)
	}
	if st.TotalRawBytes != 0 || st.Breakdown.IndexedBytes != 1000 || st.SourcesCount != 1 {
		t.Fatalf("Stats indexing volume mismatch: totalRaw=%d indexed=%d sources=%d", st.TotalRawBytes, st.Breakdown.IndexedBytes, st.SourcesCount)
	}

	stApp, err := db.Stats("app", nowMs-1000)
	if err != nil {
		t.Fatalf("Stats(app): %v", err)
	}
	if stApp.TotalRawBytes != 0 || stApp.Breakdown.IndexedBytes != 1000 || stApp.SourcesCount != 1 {
		t.Fatalf("Stats(app) indexing volume mismatch: totalRaw=%d indexed=%d sources=%d", stApp.TotalRawBytes, stApp.Breakdown.IndexedBytes, stApp.SourcesCount)
	}

	// Verify Stats returns SQL error when sources table is dropped.
	dbErr := openTestDB(t)
	if _, err := dbErr.Q.qe.Exec(`DROP TABLE sources`); err != nil {
		t.Fatal(err)
	}
	if _, err := dbErr.Stats("conv-t067", 0); err == nil {
		t.Fatal("expected Stats to return error when sources table is missing")
	}
	if _, err := dbErr.Stats("app", nowMs-1000); err == nil {
		t.Fatal("expected Stats(app) to return error when sources table is missing")
	}
	if _, err := dbErr.PruneExecutionSnapshots(context.Background(), 1); err == nil {
		t.Fatal("expected PruneExecutionSnapshots to return error when sources table is missing")
	}
}

func TestNormalizeSafeSessionWorkspaceDirRejectsUnsafeFileURIs(t *testing.T) {
	parent := t.TempDir()
	wsDir := filepath.Join(parent, "ws")
	if err := os.MkdirAll(wsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(parent, "fakehome")
	otherTmp := filepath.Join(parent, "othertmp")
	opts := SessionWorkspaceOptions{Home: home, TmpDir: otherTmp}
	slash := filepath.ToSlash(wsDir)
	if !strings.HasPrefix(slash, "/") {
		slash = "/" + slash
	}

	if _, ok := normalizeSafeSessionWorkspaceDir("file://"+slash, opts); !ok {
		t.Fatalf("expected plain local file:// URI to pass")
	}
	if _, ok := normalizeSafeSessionWorkspaceDir("file://localhost"+slash, opts); !ok {
		t.Fatalf("expected file://localhost URI to pass")
	}
	for _, bad := range []string{
		"file://attacker.com" + slash,
		"file://user:pass@localhost" + slash,
		"file://localhost:9000" + slash,
		"file://" + slash + "?x=1",
		"file://" + slash + "?",
		"file://" + slash + "#frag",
		"file://" + slash + "#",
	} {
		if cr, ok := normalizeSafeSessionWorkspaceDir(bad, opts); ok {
			t.Errorf("normalizeSafeSessionWorkspaceDir(%q) unexpectedly accepted %q", bad, cr.Real())
		}
	}
}
