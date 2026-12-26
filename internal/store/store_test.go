package store

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agy-dart/internal/identity"
	"agy-dart/internal/lease"
	"agy-dart/internal/pathutil"
)

func openTestDB(t *testing.T) *DB {
	t.Helper()
	p := pathutil.Abs(filepath.Join(t.TempDir(), "context.db"))
	db, err := Open(p, CreateIfMissing, ServerProfile)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestMustExistReturnsErrNoDBWithoutCreatingFile(t *testing.T) {
	p := pathutil.Abs(filepath.Join(t.TempDir(), "nonexistent", "context.db"))
	db, err := Open(p, MustExist, HookProfile)
	if err != ErrNoDB {
		t.Fatalf("expected ErrNoDB, got db=%v err=%v", db, err)
	}
	if _, statErr := os.Stat(string(p)); !os.IsNotExist(statErr) {
		t.Fatalf("MustExist created file or dir: statErr=%v", statErr)
	}
}

func TestSchemaFastPathAndIntegrityCheck(t *testing.T) {
	p := pathutil.Abs(filepath.Join(t.TempDir(), "context.db"))
	db1, err := Open(p, CreateIfMissing, ServerProfile)
	if err != nil {
		t.Fatalf("first Open: %v", err)
	}
	sv, ok, err := GetMeta(db1.Q, KeySchemaVersion())
	if err != nil || !ok || sv != "3" {
		t.Fatalf("schema_version=%q ok=%v err=%v", sv, ok, err)
	}
	res, err := db1.IntegrityCheck()
	if err != nil || res != "ok" {
		t.Fatalf("IntegrityCheck=%q err=%v", res, err)
	}
	_ = db1.Close()

	db2, err := Open(p, MustExist, HookProfile)
	if err != nil {
		t.Fatalf("reopen MustExist: %v", err)
	}
	defer db2.Close()
	if !db2.probeFastPath() {
		t.Fatalf("expected probeFastPath to return true on schema v156")
	}
}

func TestMetaKeyThreeEnvelopesAndCAS(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	cid := identity.ConvID("conv-123")

	if err := SetMeta(db.Q, KeyIdleBlockedTurn(cid), "1"); err != nil {
		t.Fatalf("SetMeta raw: %v", err)
	}
	gotRaw, ok, err := GetMeta(db.Q, KeyIdleBlockedTurn(cid))
	if err != nil || !ok || gotRaw != "1" {
		t.Fatalf("GetMeta raw=%q ok=%v err=%v", gotRaw, ok, err)
	}

	if err := SetMeta(db.Q, KeyTurnSeq(cid), Timed[int64]{V: 7, Ts: 1700000000123}); err != nil {
		t.Fatalf("SetMeta timed: %v", err)
	}
	gotTimed, ok, err := GetMeta(db.Q, KeyTurnSeq(cid))
	if err != nil || !ok || gotTimed.V != 7 || gotTimed.Ts != 1700000000123 {
		t.Fatalf("GetMeta timed=%+v ok=%v err=%v", gotTimed, ok, err)
	}

	var diskVal string
	if err := db.raw.QueryRow("SELECT value FROM meta WHERE key = ?", KeyTurnSeq(cid).Name()).Scan(&diskVal); err != nil {
		t.Fatalf("raw query timed: %v", err)
	}
	if diskVal != `{"v":"7","ts":1700000000123}` {
		t.Fatalf("unexpected timed disk format: %s", diskVal)
	}

	if err := SetMeta(db.Q, KeyUIAppearance(), UIAppearance{Theme: "mocha", Palette: "macaron"}); err != nil {
		t.Fatalf("SetMeta json: %v", err)
	}
	err = db.Update(ctx, func(tx *Tx) error {
		swapped, err := CompareAndSwapMeta(tx, KeyUIAppearance(), true,
			UIAppearance{Theme: "light", Palette: "macaron"},
			UIAppearance{Theme: "auto", Palette: "sakura"},
		)
		if err != nil {
			return err
		}
		if swapped {
			t.Fatalf("expected CAS mismatch to return false")
		}
		swapped, err = CompareAndSwapMeta(tx, KeyUIAppearance(), true,
			UIAppearance{Theme: "mocha", Palette: "macaron"},
			UIAppearance{Theme: "auto", Palette: "sakura"},
		)
		if err != nil {
			return err
		}
		if !swapped {
			t.Fatalf("expected CAS match to return true")
		}
		return nil
	})
	if err != nil {
		t.Fatalf("Update CAS: %v", err)
	}
	ui, ok, err := GetMeta(db.Q, KeyUIAppearance())
	if err != nil || !ok || ui.Theme != "auto" || ui.Palette != "sakura" {
		t.Fatalf("after CAS ui=%+v ok=%v err=%v", ui, ok, err)
	}
}

func TestUpdateLeaseAndActiveLeases(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	c1 := identity.ConvID("conv-active")
	c2 := identity.ConvID("conv-idle")

	err := db.Update(ctx, func(tx *Tx) error {
		if err := UpdateLease(tx, c1, func(old lease.Lease) (lease.Lease, bool) {
			old.Phase = lease.LLMInflight
			old.UpdatedTs = 1000
			return old, true
		}); err != nil {
			return err
		}
		if err := UpdateLease(tx, c2, func(old lease.Lease) (lease.Lease, bool) {
			old.Phase = lease.Idle
			old.UpdatedTs = 1000
			return old, true
		}); err != nil {
			return err
		}
		return UpdateLease(tx, c1, func(old lease.Lease) (lease.Lease, bool) {
			return old, false
		})
	})
	if err != nil {
		t.Fatalf("UpdateLease: %v", err)
	}

	all, err := AllLeases(db.Q)
	if err != nil || len(all) != 2 {
		t.Fatalf("AllLeases=%d err=%v", len(all), err)
	}
	active, err := ActiveLeases(db.Q)
	if err != nil || len(active) != 1 || active[0].ConvID != c1 {
		t.Fatalf("ActiveLeases=%+v err=%v", active, err)
	}
}

func TestFTSChunkingIndexHybridSearchAndWindow(t *testing.T) {
	db := openTestDB(t)
	intro := strings.Repeat("Architecture overview detail. ", 25)
	md := "# Architecture\n\n" + intro + "\n\n## Storage Layer\n\nSQLite FTS5 Porter and Trigram hybrid search.\n\n```go\n// # not a heading\nfunc Open() {}\n```\n\n## Maintenance\n\nVACUUM and optimize.\n"
	ref1, err := db.IndexContent(IndexInput{
		SessionID: "sess-1",
		Worktree:  "/repo",
		Kind:      "doc",
		Label:     "design.md",
		Content:   md,
		Dedup:     true,
	})
	if err != nil {
		t.Fatalf("IndexContent: %v", err)
	}
	if ref1.Deduplicated || ref1.ChunkCount != 3 {
		t.Fatalf("unexpected ref1: %+v", ref1)
	}

	ref2, err := db.IndexContent(IndexInput{
		SessionID: "sess-1",
		Worktree:  "/repo",
		Kind:      "doc",
		Label:     "design.md",
		Content:   md,
		Dedup:     true,
	})
	if err != nil || !ref2.Deduplicated || ref2.SourceID != ref1.SourceID {
		t.Fatalf("expected dedup hit, got %+v err=%v", ref2, err)
	}

	res, err := db.Search(SearchQuery{
		Queries:   []string{"trigram hybrid"},
		SessionID: "sess-1",
		Scope:     "session",
		Limit:     5,
	})
	if err != nil || len(res.Hits) == 0 {
		t.Fatalf("Search hits=%d err=%v", len(res.Hits), err)
	}
	if !strings.Contains(res.Hits[0].Title, "Storage Layer") {
		t.Fatalf("expected heading breadcrumb in title, got %q", res.Hits[0].Title)
	}

	win, err := db.ChunkWindow(ChunkWindowQuery{
		SourceID:  ref1.SourceID,
		Ord:       res.Hits[0].Ord,
		Around:    1,
		SessionID: "sess-1",
		Scope:     "session",
	})
	if err != nil || win == nil || len(win.Chunks) < 2 {
		t.Fatalf("ChunkWindow=%+v err=%v", win, err)
	}
}

func TestReadsDedupDecayBypassSnapshotsAndGhost(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	sess := identity.SessionID("sess-r")
	fp := pathutil.Abs(filepath.Join(t.TempDir(), "app.go"))

	step1 := 1
	turn1 := int64(1)
	tok1 := int64(1000)
	if err := db.RecordRead(FileRead{
		SessionID:         sess,
		FilePath:          string(fp),
		StartLine:         1,
		EndLine:           100,
		MtimeMs:           5000,
		FileSize:          2048,
		ByteEst:           2048,
		ReadStep:          &step1,
		ReadTurnSeq:       &turn1,
		ReadContextTokens: &tok1,
	}); err != nil {
		t.Fatalf("RecordRead: %v", err)
	}

	hit, err := db.FindDuplicateRead(ReadKey{
		SessionID: sess, FilePath: fp, StartLine: 10, EndLine: 50, MtimeMs: 5000, FileSize: 2048,
	}, DedupWindow{
		MaxAgeMs: DefaultFileReadMaxAge, CurrentStepIdx: &step1, MaxStepGap: 5,
	})
	if err != nil || hit == nil {
		t.Fatalf("expected duplicate hit, got %+v err=%v", hit, err)
	}

	tokHigh := int64(100000)
	miss, err := db.FindDuplicateRead(ReadKey{
		SessionID: sess, FilePath: fp, StartLine: 10, EndLine: 50, MtimeMs: 5000, FileSize: 2048,
	}, DedupWindow{
		CurrentContextTokens: &tokHigh, MaxDeltaTokens: 20000,
	})
	if err != nil || miss != nil {
		t.Fatalf("expected delta-token decay miss, got %+v err=%v", miss, err)
	}

	if err := db.ArmReadBypass(ReadKey{SessionID: sess, FilePath: fp, StartLine: 1, EndLine: 100}); err != nil {
		t.Fatalf("ArmReadBypass: %v", err)
	}
	armedHit, err := db.FindDuplicateRead(ReadKey{
		SessionID: sess, FilePath: fp, StartLine: 10, EndLine: 50, MtimeMs: 5000, FileSize: 2048,
	}, DedupWindow{
		CurrentContextTokens: &tokHigh, MaxDeltaTokens: 20000,
	})
	if err != nil || armedHit == nil || !armedHit.BypassArmed {
		t.Fatalf("expected armed hit, got %+v err=%v", armedHit, err)
	}

	tooBig := strings.Repeat("x", MaxSnapshotBytes+1)
	resBig, err := db.PutSnapshot(FileSnapshot{SessionID: sess, FilePath: fp, Content: tooBig})
	if err != nil || resBig.Saved || resBig.Reason != "too_large" {
		t.Fatalf("expected too_large rejection, got %+v err=%v", resBig, err)
	}

	for i := 0; i < 5; i++ {
		p := pathutil.Abs(filepath.Join(t.TempDir(), "f", string(rune('a'+i))+".go"))
		res, err := db.PutSnapshot(FileSnapshot{
			SessionID:  sess,
			FilePath:   p,
			Content:    "package main\n",
			UpdatedTs:  int64(1000 + i),
			MaxPerSess: 3,
		})
		if err != nil || !res.Saved {
			t.Fatalf("PutSnapshot %d: %+v err=%v", i, res, err)
		}
	}
	var snapCnt int
	_ = db.raw.QueryRow("SELECT COUNT(*) FROM file_snapshots WHERE session_id = ?", string(sess)).Scan(&snapCnt)
	if snapCnt != 3 {
		t.Fatalf("expected LRU cap 3, got %d", snapCnt)
	}

	err = db.Update(ctx, func(tx *Tx) error {
		seq, err := BumpTurnSeq(tx, identity.ConvID(sess))
		if err != nil || seq != 1 {
			t.Fatalf("BumpTurnSeq=%d err=%v", seq, err)
		}
		minTurn := int64(0)
		return SetCtxTokens(tx, identity.ConvID(sess), 4096, &minTurn)
	})
	if err != nil {
		t.Fatalf("Update turn/ctx: %v", err)
	}

	nowMs := time.Now().UnixMilli()
	if err := db.RecordGhostInterception(GhostInterception{
		SessionID: sess, FilePath: fp, FileSize: 100000, CutoffBytes: 46080, NowMs: nowMs,
	}); err != nil {
		t.Fatalf("RecordGhostInterception: %v", err)
	}
	if _, err := db.UpdateGhostRecall(sess, fp, 40000, nowMs+1000); err != nil {
		t.Fatalf("UpdateGhostRecall 1: %v", err)
	}
	if _, err := db.UpdateGhostRecall(sess, fp, 40000, nowMs+2000); err != nil {
		t.Fatalf("UpdateGhostRecall 2: %v", err)
	}
	gs, err := db.GhostStats(sess, 0)
	if err != nil || gs.TotalBlocked != 1 || gs.GhostRecalls != 1 || gs.EvictionEfficiency != 0 {
		t.Fatalf("GhostStats=%+v err=%v", gs, err)
	}
}

func TestCheckpointsOutlinesRepoCacheAndPurgePreservesUI(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	sess := identity.SessionID("sess-cp")

	cp, err := db.RecordModifiedFile(sess, []string{"/repo/a.go", "/repo/b.go"}, "/repo", "apply_edits")
	if err != nil || cp.ModifiedFileCount != 2 || cp.ModifiedFiles[0] != "b.go" {
		t.Fatalf("RecordModifiedFile=%+v err=%v", cp, err)
	}
	code := 0
	cp, err = db.RecordVerification(sess, Verification{Kind: "test", Command: "go test ./...", ExitCode: &code})
	if err != nil || cp.LastTest == nil || !cp.LastTest.OK {
		t.Fatalf("RecordVerification=%+v err=%v", cp, err)
	}

	op := pathutil.Abs("/repo/a.go")
	st := FileStat{MtimeMs: 12345, FileSize: 500}
	ok, err := db.PutOutline(op, st, 25, []byte(`[{"name":"Main"}]`), 512)
	if err != nil || !ok {
		t.Fatalf("PutOutline ok=%v err=%v", ok, err)
	}
	cached, lc, hit := db.GetOutline(op, st, "")
	if !hit || lc != 25 || string(cached) != `[{"name":"Main"}]` {
		t.Fatalf("GetOutline hit=%v lc=%d cached=%s", hit, lc, string(cached))
	}

	ws := pathutil.Abs("/repo")
	if err := db.PutRepoCache(ws, "sha1", "hotspots", `{"ok":true}`); err != nil {
		t.Fatalf("PutRepoCache: %v", err)
	}
	if payload, ok, err := db.GetRepoCache(ws, "sha1", "hotspots", 60_000); err != nil || !ok || payload == "" {
		t.Fatalf("GetRepoCache ok=%v payload=%q err=%v", ok, payload, err)
	}

	if _, err := db.RecordEvent(Event{
		SessionID: sess, Worktree: "/repo", Kind: "cli_filter", Tool: "run_command",
		OK: true, Bytes: 10000, SandboxBytes: 10000, ReturnedBytes: 500,
	}); err != nil {
		t.Fatalf("RecordEvent: %v", err)
	}
	stats, err := db.Stats(sess, 0)
	if err != nil || stats.Calls != 1 || stats.KeptOutBytes != 9500 {
		t.Fatalf("Stats=%+v err=%v", stats, err)
	}
	roi, err := db.FeatureROI(sess, 0)
	if err != nil || roi.Features["cli_filter"].Calls != 1 {
		t.Fatalf("FeatureROI=%+v err=%v", roi, err)
	}

	if err := SetMeta(db.Q, KeyUIAppearance(), UIAppearance{Theme: "mocha", Palette: "unit00"}); err != nil {
		t.Fatalf("SetMeta ui:appearance: %v", err)
	}
	if err := SetMeta(db.Q, KeyWatchdogLease(identity.ConvID(sess)), lease.Lease{V: 1, Phase: lease.LLMInflight}); err != nil {
		t.Fatalf("SetMeta lease: %v", err)
	}
	if _, err := db.Purge(PurgeSpec{Scope: PurgeSession, SessionID: sess}); err != nil {
		t.Fatalf("Purge session: %v", err)
	}
	if _, ok, _ := GetMeta(db.Q, KeyWatchdogLease(identity.ConvID(sess))); ok {
		t.Fatalf("expected watchdog_lease to be purged")
	}
	if ui, ok, _ := GetMeta(db.Q, KeyUIAppearance()); !ok || ui.Theme != "mocha" {
		t.Fatalf("expected ui:appearance to be preserved after session purge, got %+v ok=%v", ui, ok)
	}
	if _, err := db.Purge(PurgeSpec{Scope: PurgeAll}); err != nil {
		t.Fatalf("Purge all: %v", err)
	}
	if ui, ok, _ := GetMeta(db.Q, KeyUIAppearance()); !ok || ui.Palette != "unit00" {
		t.Fatalf("expected ui:appearance to be preserved after PurgeAll, got %+v ok=%v", ui, ok)
	}

	mres, err := db.Maintain(ctx, Maintenance{OptimizeFTS: true, FullOptimize: true, Vacuum: true, WALCheckpoint: true})
	if err != nil || !mres.OK || !mres.Vacuumed || !mres.FTSOptimized {
		t.Fatalf("Maintain=%+v err=%v", mres, err)
	}
}

func TestUpdateOnceFailsFastWhenLocked(t *testing.T) {
	p := pathutil.Abs(filepath.Join(t.TempDir(), "lock.db"))
	db1, err := Open(p, CreateIfMissing, HookProfile)
	if err != nil {
		t.Fatalf("Open db1: %v", err)
	}
	defer db1.Close()

	db2, err := Open(p, MustExist, HookProfile)
	if err != nil {
		t.Fatalf("Open db2: %v", err)
	}
	defer db2.Close()

	conn1, err := db1.raw.Conn(context.Background())
	if err != nil {
		t.Fatalf("db1.raw.Conn: %v", err)
	}
	defer conn1.Close()
	if _, err := conn1.ExecContext(context.Background(), "BEGIN IMMEDIATE"); err != nil {
		t.Fatalf("BEGIN IMMEDIATE: %v", err)
	}
	defer func() { _, _ = conn1.ExecContext(context.Background(), "ROLLBACK") }()

	err = db2.UpdateOnce(context.Background(), func(tx *Tx) error {
		return SetMeta(tx.Q, KeyIdleBlockedTurn("c1"), "1")
	})
	if err == nil || !isBusyError(err) {
		t.Fatalf("expected SQLITE_BUSY error from UpdateOnce, got %v", err)
	}
}

func makeBoundaryMarkdown(n int, tokenPrefix string) string {
	if n == 0 {
		return ""
	}
	var b strings.Builder
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "# Section %03d\n\nContent line for %s_%03d with shared_anchor_phrase.\n\n", i, tokenPrefix, i)
	}
	return b.String()
}

func TestIndexContentBoundaryChunkCountsAndReindex(t *testing.T) {
	ctx := context.Background()
	counts := []int{0, 1, 31, 32, 33, 100}

	for _, wantCount := range counts {
		t.Run(fmt.Sprintf("chunks_%d", wantCount), func(t *testing.T) {
			db := openTestDB(t)
			content := makeBoundaryMarkdown(wantCount, "bndrytok")
			label := fmt.Sprintf("doc-%d.md", wantCount)
			sess := identity.SessionID(fmt.Sprintf("sess-boundary-%d", wantCount))
			expectedChunks := ChunkContentDetailed(content, MaxChunkBytes, label, nil)
			if len(expectedChunks) != wantCount {
				t.Fatalf("test fixture produced %d chunks, want %d", len(expectedChunks), wantCount)
			}

			var ref SourceRef
			err := db.Update(ctx, func(tx *Tx) error {
				var iErr error
				ref, iErr = tx.IndexContent(IndexInput{
					SessionID: sess,
					Worktree:  "/repo",
					Kind:      "file",
					Label:     label,
					Content:   content,
				})
				return iErr
			})
			if err != nil {
				t.Fatalf("IndexContent(%d): %v", wantCount, err)
			}
			if ref.ChunkCount != wantCount || ref.BytesTotal != len(content) {
				t.Fatalf("ref=%+v want ChunkCount=%d BytesTotal=%d", ref, wantCount, len(content))
			}

			var srcChunks, srcBytes int
			if err := db.raw.QueryRow("SELECT chunk_count, bytes_total FROM sources WHERE id = ?", ref.SourceID).Scan(&srcChunks, &srcBytes); err != nil {
				t.Fatalf("select sources: %v", err)
			}
			if srcChunks != wantCount || srcBytes != len(content) {
				t.Fatalf("sources row=(%d,%d), want (%d,%d)", srcChunks, srcBytes, wantCount, len(content))
			}

			cRows, err := db.raw.Query("SELECT ord, body, title FROM chunks WHERE source_id = ? ORDER BY ord ASC", ref.SourceID)
			if err != nil {
				t.Fatalf("query chunks: %v", err)
			}
			gotChunks := 0
			for cRows.Next() {
				var ord int
				var body, title string
				if err := cRows.Scan(&ord, &body, &title); err != nil {
					t.Fatalf("scan chunks: %v", err)
				}
				exp := expectedChunks[gotChunks]
				if ord != gotChunks || body != exp.Body || title != exp.Title {
					t.Fatalf("chunks[%d]=(%d,%q,%q), want (%d,%q,%q)", gotChunks, ord, body, title, gotChunks, exp.Body, exp.Title)
				}
				gotChunks++
			}
			_ = cRows.Close()
			if gotChunks != wantCount {
				t.Fatalf("chunks count=%d, want %d", gotChunks, wantCount)
			}

			tRows, err := db.raw.Query("SELECT ord, body FROM chunks_tri WHERE source_id = ? ORDER BY ord ASC", ref.SourceID)
			if err != nil {
				t.Fatalf("query chunks_tri: %v", err)
			}
			gotTri := 0
			for tRows.Next() {
				var ord int
				var body string
				if err := tRows.Scan(&ord, &body); err != nil {
					t.Fatalf("scan chunks_tri: %v", err)
				}
				if ord != gotTri || body != expectedChunks[gotTri].Body {
					t.Fatalf("chunks_tri[%d]=(%d,len=%d), want (%d,len=%d)", gotTri, ord, len(body), gotTri, len(expectedChunks[gotTri].Body))
				}
				gotTri++
			}
			_ = tRows.Close()
			if gotTri != wantCount {
				t.Fatalf("chunks_tri count=%d, want %d", gotTri, wantCount)
			}

			mRows, err := db.raw.Query("SELECT ord, start_line, end_line, scope FROM chunk_meta WHERE source_id = ? ORDER BY ord ASC", ref.SourceID)
			if err != nil {
				t.Fatalf("query chunk_meta: %v", err)
			}
			gotMeta := 0
			for mRows.Next() {
				var ord, sl, el int
				var scope string
				if err := mRows.Scan(&ord, &sl, &el, &scope); err != nil {
					t.Fatalf("scan chunk_meta: %v", err)
				}
				exp := expectedChunks[gotMeta]
				if ord != gotMeta || sl != exp.StartLine || el != exp.EndLine || scope != exp.Scope {
					t.Fatalf("chunk_meta[%d]=(%d,%d,%d,%q), want (%d,%d,%d,%q)", gotMeta, ord, sl, el, scope, gotMeta, exp.StartLine, exp.EndLine, exp.Scope)
				}
				gotMeta++
			}
			_ = mRows.Close()
			if gotMeta != wantCount {
				t.Fatalf("chunk_meta count=%d, want %d", gotMeta, wantCount)
			}

			if wantCount > 0 {
				probeOrds := []int{0, wantCount / 2, wantCount - 1}
				for _, ord := range probeOrds {
					q := fmt.Sprintf("bndrytok_%03d", ord)
					res, sErr := db.Search(SearchQuery{
						Queries:   []string{q},
						SessionID: sess,
						Worktree:  "/repo",
						Scope:     "session",
						Limit:     5,
					})
					if sErr != nil || len(res.Hits) != 1 {
						t.Fatalf("Search(%q) hits=%d err=%v", q, len(res.Hits), sErr)
					}
					hit := res.Hits[0]
					exp := expectedChunks[ord]
					if hit.SourceID != ref.SourceID || hit.Ord != ord || hit.Title != exp.Title ||
						hit.StartLine != exp.StartLine || hit.EndLine != exp.EndLine || hit.Context != exp.Scope ||
						hit.Matches != 2 || hit.RRFScore <= 0 {
						t.Fatalf("Search(%q) hit=%+v, want ord=%d title=%q lines=%d-%d scope=%q matches=2",
							q, hit, ord, exp.Title, exp.StartLine, exp.EndLine, exp.Scope)
					}
				}

				// Trigram-only substring query (Porter does not match mid-token substring) must still return title and chunk_meta.
				triQuery := fmt.Sprintf("drytok_%03d", wantCount-1)
				triRes, sErr := db.Search(SearchQuery{
					Queries:   []string{triQuery},
					SessionID: sess,
					Worktree:  "/repo",
					Scope:     "session",
					Limit:     5,
				})
				if sErr != nil || len(triRes.Hits) != 1 {
					t.Fatalf("trigram Search(%q) hits=%d err=%v", triQuery, len(triRes.Hits), sErr)
				}
				lastExp := expectedChunks[wantCount-1]
				if triRes.Hits[0].Ord != wantCount-1 || triRes.Hits[0].Title != lastExp.Title ||
					triRes.Hits[0].StartLine != lastExp.StartLine || triRes.Hits[0].Context != lastExp.Scope {
					t.Fatalf("trigram hit=%+v, want ord=%d title=%q lines=%d scope=%q",
						triRes.Hits[0], wantCount-1, lastExp.Title, lastExp.StartLine, lastExp.Scope)
				}
			}
		})
	}

	t.Run("reindex_existing_source_replaces_all_rows", func(t *testing.T) {
		db := openTestDB(t)
		sess := identity.SessionID("sess-reindex")
		const fixedID = "src-fixed-reindex"

		initial := makeBoundaryMarkdown(35, "oldtok")
		ref1, err := db.IndexContent(IndexInput{
			SessionID: sess,
			Worktree:  "/repo",
			Kind:      "file",
			Label:     "reindex.md",
			Content:   initial,
			SourceID:  fixedID,
		})
		if err != nil || ref1.SourceID != fixedID || ref1.ChunkCount != 35 {
			t.Fatalf("initial IndexContent=%+v err=%v", ref1, err)
		}

		updated := makeBoundaryMarkdown(5, "newtok")
		ref2, err := db.IndexContent(IndexInput{
			SessionID: sess,
			Worktree:  "/repo",
			Kind:      "file",
			Label:     "reindex.md",
			Content:   updated,
			SourceID:  fixedID,
		})
		if err != nil || ref2.SourceID != fixedID || ref2.ChunkCount != 5 {
			t.Fatalf("updated IndexContent=%+v err=%v", ref2, err)
		}

		for _, tbl := range []string{"chunks", "chunks_tri", "chunk_meta"} {
			var cnt int
			if err := db.raw.QueryRow("SELECT COUNT(*) FROM "+tbl+" WHERE source_id = ?", fixedID).Scan(&cnt); err != nil {
				t.Fatalf("count %s: %v", tbl, err)
			}
			if cnt != 5 {
				t.Fatalf("%s count=%d after re-index, want 5", tbl, cnt)
			}
		}

		oldRes, err := db.Search(SearchQuery{Queries: []string{"oldtok_034"}, SessionID: sess, Limit: 5})
		if err != nil || len(oldRes.Hits) != 0 {
			t.Fatalf("expected 0 hits for replaced content, got %+v err=%v", oldRes, err)
		}
		newRes, err := db.Search(SearchQuery{Queries: []string{"newtok_004"}, SessionID: sess, Limit: 5})
		if err != nil || len(newRes.Hits) != 1 || newRes.Hits[0].Ord != 4 {
			t.Fatalf("expected 1 hit for new content at ord 4, got %+v err=%v", newRes, err)
		}

		// Re-indexing to empty content clears all child rows cleanly.
		ref3, err := db.IndexContent(IndexInput{
			SessionID: sess,
			Worktree:  "/repo",
			Kind:      "file",
			Label:     "reindex.md",
			Content:   "",
			SourceID:  fixedID,
		})
		if err != nil || ref3.ChunkCount != 0 {
			t.Fatalf("empty reindex=%+v err=%v", ref3, err)
		}
		for _, tbl := range []string{"chunks", "chunks_tri", "chunk_meta"} {
			var cnt int
			if err := db.raw.QueryRow("SELECT COUNT(*) FROM "+tbl+" WHERE source_id = ?", fixedID).Scan(&cnt); err != nil {
				t.Fatalf("count %s after empty reindex: %v", tbl, err)
			}
			if cnt != 0 {
				t.Fatalf("%s count=%d after empty re-index, want 0", tbl, cnt)
			}
		}
	})
}

func TestQuerySanitizerASCIIFastPathParity(t *testing.T) {
	samples := []string{
		"",
		"   \t\n ",
		"a bb ccc dddd_123",
		"SQLite FTS5: WAL-checkpoint (v3.45) \"quoted\"",
		"ctrl\x00\x07\x1fchars foo_bar",
		"中文 測試 abcd",
		"café naïve résumé",
	}
	for _, s := range samples {
		// Compare sanitizeFtsQuery against regex reference.
		var cleaned strings.Builder
		for _, r := range strings.TrimSpace(s) {
			if r < 0x20 {
				cleaned.WriteByte(' ')
			} else {
				cleaned.WriteRune(r)
			}
		}
		refPorterToks := porterQueryTokRE.FindAllString(cleaned.String(), -1)
		wantPorter := ""
		if len(refPorterToks) > 0 {
			q := make([]string, len(refPorterToks))
			for i, tok := range refPorterToks {
				q[i] = `"` + strings.ReplaceAll(tok, `"`, `""`) + `"`
			}
			wantPorter = strings.Join(q, " ")
		}
		if got := sanitizeFtsQuery(s); got != wantPorter {
			t.Fatalf("sanitizeFtsQuery(%q) = %q, want %q", s, got, wantPorter)
		}

		refTriToks := triQueryTokRE.FindAllString(s, -1)
		wantTri := ""
		if len(refTriToks) > 0 {
			q := make([]string, len(refTriToks))
			for i, tok := range refTriToks {
				q[i] = `"` + strings.ReplaceAll(tok, `"`, `""`) + `"`
			}
			wantTri = strings.Join(q, " ")
		}
		if got := sanitizeTrigramQuery(s); got != wantTri {
			t.Fatalf("sanitizeTrigramQuery(%q) = %q, want %q", s, got, wantTri)
		}
	}
}

func TestPurgeStalePrunesCachesCheckpointsAndOrphanedMeta(t *testing.T) {
	db := openTestDB(t)
	nowMs := int64(1_800_000_000_000)
	staleMs := nowMs - 20*24*60*60*1000
	freshMs := nowMs - 1*24*60*60*1000
	staleIso := time.UnixMilli(staleMs).UTC().Format(time.RFC3339Nano)
	freshIso := time.UnixMilli(freshMs).UTC().Format(time.RFC3339Nano)

	// Seed stale & fresh session_checkpoints, outline_cache, repo_cache.
	if _, err := db.raw.Exec(
		"INSERT INTO session_checkpoints(session_id, worktree, updated_ts, updated_at) VALUES (?, '/wt', ?, ?), (?, '/wt', ?, ?)",
		"sess-old", staleMs, staleIso, "sess-new", freshMs, freshIso,
	); err != nil {
		t.Fatalf("seed checkpoints: %v", err)
	}
	if _, err := db.raw.Exec(
		"INSERT INTO outline_cache(file_path, mtime_ms, file_size, line_count, symbols_json, updated_ts) VALUES ('/old.go', 1, 10, 5, '[]', ?), ('/new.go', 1, 10, 5, '[]', ?)",
		staleMs, freshMs,
	); err != nil {
		t.Fatalf("seed outline_cache: %v", err)
	}
	if _, err := db.raw.Exec(
		"INSERT INTO repo_cache(workspace_dir, head_sha, kind, payload, updated_ts) VALUES ('/old', 'a', 'hubs', 'x', ?), ('/new', 'b', 'hubs', 'y', ?)",
		staleMs, freshMs,
	); err != nil {
		t.Fatalf("seed repo_cache: %v", err)
	}

	// Seed live source + live & orphaned jit_idx pointers.
	ref, err := db.IndexContent(IndexInput{
		SessionID: "sess-new",
		Worktree:  "/wt",
		Kind:      "doc",
		Label:     "live.md",
		Content:   "fresh indexed content",
	})
	if err != nil {
		t.Fatalf("IndexContent: %v", err)
	}
	_, _ = db.raw.Exec("UPDATE sources SET accessed_ts = ? WHERE id = ?", freshMs, ref.SourceID)

	oldConv := identity.ConvID("conv-orphan-old")
	freshConv := identity.ConvID("conv-live-meta")
	if err := SetMeta(db.Q, KeyTurnSeq(oldConv), Timed[int64]{V: 5, Ts: staleMs}); err != nil {
		t.Fatal(err)
	}
	if err := SetMeta(db.Q, KeyCompactInvalidated(oldConv), "1"); err != nil {
		t.Fatal(err)
	}
	if err := SetMeta(db.Q, KeyCompactAnchorInjected(oldConv), "1"); err != nil {
		t.Fatal(err)
	}
	if err := SetMeta(db.Q, KeyTurnSeq(freshConv), Timed[int64]{V: 2, Ts: freshMs}); err != nil {
		t.Fatal(err)
	}
	if err := SetMeta(db.Q, KeyCompactInvalidated(freshConv), "1"); err != nil {
		t.Fatal(err)
	}
	if err := SetMeta(db.Q, KeyJITSource("dead-hash"), JITSourceMeta{SourceID: "nonexistent-source"}); err != nil {
		t.Fatal(err)
	}
	if err := SetMeta(db.Q, KeyJITSource("live-hash"), JITSourceMeta{SourceID: ref.SourceID}); err != nil {
		t.Fatal(err)
	}
	if err := SetMeta(db.Q, KeyUIAppearance(), UIAppearance{Theme: "mocha", Palette: "macaron"}); err != nil {
		t.Fatal(err)
	}

	res, err := db.Purge(PurgeSpec{Scope: PurgeStale, OlderThanDays: 14, NowMs: nowMs})
	if err != nil || !res.OK {
		t.Fatalf("Purge(stale): res=%+v err=%v", res, err)
	}

	count := func(q string) int {
		var n int
		if err := db.raw.QueryRow(q).Scan(&n); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		return n
	}
	if got := count("SELECT COUNT(*) FROM session_checkpoints"); got != 1 {
		t.Fatalf("session_checkpoints count=%d want 1", got)
	}
	if got := count("SELECT COUNT(*) FROM outline_cache"); got != 1 {
		t.Fatalf("outline_cache count=%d want 1", got)
	}
	if got := count("SELECT COUNT(*) FROM repo_cache"); got != 1 {
		t.Fatalf("repo_cache count=%d want 1", got)
	}
	if _, ok, _ := GetMeta(db.Q, KeyTurnSeq(oldConv)); ok {
		t.Fatal("expected stale conv_turn_seq to be pruned")
	}
	if _, ok, _ := GetMeta(db.Q, KeyCompactInvalidated(oldConv)); ok {
		t.Fatal("expected orphaned compact_invalidated to be pruned")
	}
	if _, ok, _ := GetMeta(db.Q, KeyCompactAnchorInjected(oldConv)); ok {
		t.Fatal("expected orphaned compact_anchor_injected to be pruned")
	}
	if _, ok, _ := GetMeta(db.Q, KeyJITSource("dead-hash")); ok {
		t.Fatal("expected orphaned jit_idx to be pruned")
	}
	if _, ok, _ := GetMeta(db.Q, KeyTurnSeq(freshConv)); !ok {
		t.Fatal("expected fresh conv_turn_seq to survive")
	}
	if _, ok, _ := GetMeta(db.Q, KeyCompactInvalidated(freshConv)); !ok {
		t.Fatal("expected compact_invalidated of fresh conversation to survive")
	}
	if _, ok, _ := GetMeta(db.Q, KeyJITSource("live-hash")); !ok {
		t.Fatal("expected live jit_idx to survive")
	}
	if ui, ok, _ := GetMeta(db.Q, KeyUIAppearance()); !ok || ui.Theme != "mocha" {
		t.Fatalf("expected global ui:appearance to survive, got ok=%v ui=%+v", ok, ui)
	}
}
