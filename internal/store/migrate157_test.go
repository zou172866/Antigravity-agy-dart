package store

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"agy-dart/internal/identity"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/sqlite"
)

func sha256File(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("read %s: %v", p, err)
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func openFresh156TestDB(t *testing.T, dbPath pathutil.Abs, prof Profile) *DB {
	t.Helper()
	db, err := Open(dbPath, CreateIfMissing, prof)
	if err != nil {
		t.Fatalf("Open fresh 156 %s: %v", dbPath, err)
	}
	if db.IsSchema157() {
		_ = db.Close()
		t.Fatalf("expected default fresh DB to be schema 156 (Stage 3 safe rollout), got 157")
	}
	return db
}

func assertDBIntegrity(t *testing.T, db *DB) {
	t.Helper()
	var ic string
	if err := db.raw.QueryRow("PRAGMA integrity_check").Scan(&ic); err != nil || !strings.EqualFold(ic, "ok") {
		t.Fatalf("PRAGMA integrity_check=%q err=%v", ic, err)
	}
	if _, err := db.raw.Exec("INSERT INTO chunks(chunks, rank) VALUES('integrity-check', 1)"); err != nil {
		t.Fatalf("chunks integrity-check(1): %v", err)
	}
	if _, err := db.raw.Exec("INSERT INTO chunks_tri(chunks_tri, rank) VALUES('integrity-check', 1)"); err != nil {
		t.Fatalf("chunks_tri integrity-check(1): %v", err)
	}
}

func TestSpikeAStagedRolloutAndStrictTrigger(t *testing.T) {
	tmp := t.TempDir()
	p156 := pathutil.Abs(filepath.Join(tmp, "default156.db"))
	p157 := pathutil.Abs(filepath.Join(tmp, "explicit157.db"))

	// Stage 3 safe rollout: default Open() creates schema 156.
	db156 := openFresh156TestDB(t, p156, ServerProfile)
	var uv156 int
	if err := db156.raw.QueryRow("PRAGMA user_version").Scan(&uv156); err != nil || uv156 != Schema156UserVersion {
		t.Fatalf("fresh default Open user_version=%d err=%v, want %d", uv156, err, Schema156UserVersion)
	}
	_ = db156.Close()

	// Opening an existing 156 DB with Open157 must NOT implicitly mutate it in place.
	re156, err := Open157(p156, MustExist, ServerProfile)
	if err != nil {
		t.Fatalf("Open157(existing 156): %v", err)
	}
	if re156.IsSchema157() {
		t.Fatal("Open157 must not implicitly mutate an existing 156 DB")
	}
	_ = re156.Close()

	// Explicit Open157() creates a fresh schema 157 DB.
	db157, err := Open157(p157, CreateIfMissing, ServerProfile)
	if err != nil {
		t.Fatalf("Open157(fresh): %v", err)
	}
	if !db157.IsSchema157() {
		t.Fatal("Open157(fresh) must report IsSchema157=true")
	}
	var uv157 int
	if err := db157.raw.QueryRow("PRAGMA user_version").Scan(&uv157); err != nil || uv157 != Schema157UserVersion {
		t.Fatalf("Open157 user_version=%d err=%v, want %d", uv157, err, Schema157UserVersion)
	}

	// Strict source_index_fts trigger: inserting a source with chunk_count > 0
	// and 0 rows in chunk_meta MUST be rejected (no WHEN > 0 bypass!).
	now := time.Now().UnixMilli()
	_, err = db157.raw.Exec(
		`INSERT INTO sources(id, session_id, worktree, agent, kind, label, bytes_total, chunk_count, created_ts, created_at, accessed_ts)
		 VALUES ('bad-zero-meta', 's1', '/repo', 'claude', 'file', 'bad.go', 32, 1, ?, '2027-01-01T00:00:00Z', ?)`,
		now, now,
	)
	if err == nil || !strings.Contains(err.Error(), "chunk count mismatch") {
		t.Fatalf("expected strict source_index_fts trigger to reject chunk_count=1 with 0 chunk_meta rows, got err=%v", err)
	}

	// Inserting a genuinely empty source (chunk_count = 0 with 0 chunk_meta rows) MUST succeed.
	if _, err := db157.raw.Exec(
		`INSERT INTO sources(id, session_id, worktree, agent, kind, label, bytes_total, chunk_count, created_ts, created_at, accessed_ts)
		 VALUES ('empty-ok', 's1', '/repo', 'claude', 'file', 'empty.txt', 0, 0, ?, '2027-01-01T00:00:00Z', ?)`,
		now, now,
	); err != nil {
		t.Fatalf("expected chunk_count=0 with 0 chunk_meta rows to succeed, got err=%v", err)
	}
	assertDBIntegrity(t, db157)
	_ = db157.Close()

	// Regular Open() must auto-detect an existing schema 157 DB seamlessly.
	for _, pres := range []Presence{MustExist, CreateIfMissing} {
		auto, err := Open(p157, pres, ServerProfile)
		if err != nil {
			t.Fatalf("Open(existing 157, presence=%v): %v", pres, err)
		}
		if !auto.IsSchema157() {
			t.Fatalf("Open(existing 157, presence=%v) failed to auto-detect schema 157", pres)
		}
		_ = auto.Close()
	}
}

func TestMigrate156To157CrossedRowidsNullMetaAndRollback(t *testing.T) {
	tmp := t.TempDir()
	src156 := pathutil.Abs(filepath.Join(tmp, "v156.db"))
	dst157 := pathutil.Abs(filepath.Join(tmp, "v157.db"))
	bak156 := pathutil.Abs(filepath.Join(tmp, "v156.bak"))
	back156 := pathutil.Abs(filepath.Join(tmp, "rollback156.db"))

	// Seed a real 156 DB with normal indexed source + crossed-rowid legacy metadata-less source + 0-chunk empty source.
	db156 := openFresh156TestDB(t, src156, ServerProfile)
	if _, err := db156.IndexContent(IndexInput{
		SessionID: "sess-a", Worktree: "/repo", Agent: "claude", Kind: "file",
		Label: "alpha.go", Content: "package alpha\nfunc MigrateAlphaNeedle() string { return \"alpha_val\" }\n",
	}); err != nil {
		t.Fatal(err)
	}

	now := time.Now().UnixMilli()
	if _, err := db156.raw.Exec(
		`INSERT INTO sources(id, session_id, worktree, agent, kind, label, bytes_total, chunk_count, created_ts, created_at, accessed_ts)
		 VALUES ('leg-a','sess-leg','/repo','node','doc','leg_a.md',64,1,?,'2026-12-10T00:00:00Z',?),
		        ('leg-b','sess-leg','/repo','node','doc','leg_b.md',64,1,?,'2026-12-10T00:00:00Z',?),
		        ('leg-empty','sess-leg','/repo','node','doc','empty.md',0,0,?,'2026-12-10T00:00:00Z',?)`,
		now, now, now, now, now, now,
	); err != nil {
		t.Fatal(err)
	}
	// Deliberately crossed Porter/Trigram rowids, leg-a has NO chunk_meta (NULL preservation test!)
	if _, err := db156.raw.Exec(
		`INSERT INTO chunks(rowid, source_id, session_id, worktree, agent, ord, body, title) VALUES
		 (501, 'leg-a', 'sess-leg', '/repo', 'node', 0, 'legacy_crossed_alpha_marker', 'Legacy Alpha'),
		 (502, 'leg-b', 'sess-leg', '/repo', 'node', 0, 'legacy_crossed_beta_marker', 'Legacy Beta')`,
	); err != nil {
		t.Fatal(err)
	}
	if _, err := db156.raw.Exec(
		`INSERT INTO chunks_tri(rowid, source_id, session_id, ord, body) VALUES
		 (502, 'leg-a', 'sess-leg', 0, 'legacy_crossed_alpha_marker'),
		 (501, 'leg-b', 'sess-leg', 0, 'legacy_crossed_beta_marker')`,
	); err != nil {
		t.Fatal(err)
	}
	if _, err := db156.raw.Exec(
		`INSERT INTO chunk_meta(source_id, ord, start_line, end_line, scope) VALUES ('leg-b', 0, 10, 20, 'beta_scope')`,
	); err != nil {
		t.Fatal(err)
	}
	_ = db156.Close()

	origHash := sha256File(t, string(src156))

	if err := Migrate156To157(src156, dst157, bak156); err != nil {
		t.Fatalf("Migrate156To157: %v", err)
	}
	if got := sha256File(t, string(src156)); got != origHash {
		t.Fatalf("Migrate156To157 mutated src156! before=%s after=%s", origHash, got)
	}
	if _, err := os.Stat(string(bak156)); err != nil {
		t.Fatalf("backup156 missing: %v", err)
	}
	if _, err := os.Stat(string(bak156) + "-wal"); !os.IsNotExist(err) {
		t.Fatalf("backup156 must be WAL-free, found -wal sidecar")
	}
	// Verify backup156 is a clean readable schema 156 snapshot.
	bakRO, err := OpenReadOnly(bak156, ServerProfile)
	if err != nil {
		t.Fatalf("OpenReadOnly(backup156): %v", err)
	}
	if bakRO.IsSchema157() {
		t.Fatal("backup156 must remain schema 156")
	}
	if r, err := bakRO.Search(SearchQuery{SessionID: "sess-a", Queries: []string{"MigrateAlphaNeedle"}}); err != nil || len(r.Hits) != 1 {
		t.Fatalf("backup156 search=%+v err=%v", r, err)
	}
	_ = bakRO.Close()

	db157, err := Open(dst157, MustExist, ServerProfile)
	if err != nil {
		t.Fatalf("Open migrated 157: %v", err)
	}
	if !db157.IsSchema157() {
		t.Fatal("migrated DB must report IsSchema157=true")
	}
	// Verify legacy metadata-less row omits startLine/endLine/context
	legRes, err := db157.Search(SearchQuery{SessionID: "sess-leg", Queries: []string{"legacy_crossed_alpha_marker"}})
	if err != nil || len(legRes.Hits) != 1 || legRes.Hits[0].Title != "Legacy Alpha" {
		t.Fatalf("migrated leg-a search=%+v err=%v", legRes, err)
	}
	rawJSON, _ := json.Marshal(legRes.Hits[0])
	if strings.Contains(string(rawJSON), "startLine") || strings.Contains(string(rawJSON), "endLine") || strings.Contains(string(rawJSON), "context") {
		t.Fatalf("migrated leg-a leaked metadata fields: %s", string(rawJSON))
	}
	// Verify trigram hit on crossed rowid returns correct title & scope
	triRes, err := db157.Search(SearchQuery{SessionID: "sess-leg", Queries: []string{"crossed_beta_mar"}})
	if err != nil || len(triRes.Hits) != 1 || triRes.Hits[0].Title != "Legacy Beta" || triRes.Hits[0].StartLine != 10 || triRes.Hits[0].Context != "beta_scope" {
		t.Fatalf("migrated leg-b trigram=%+v err=%v", triRes, err)
	}

	// Perform live post-migration writes, updates, and deletes on 157
	addedRef, err := db157.IndexContent(IndexInput{
		SessionID: "sess-post", Worktree: "/repo", Agent: "claude", Kind: "file",
		Label: "post157.go", Content: "package post\nfunc AddedOnV157Needle() {}\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db157.IndexContent(IndexInput{
		SourceID: addedRef.SourceID, SessionID: "sess-post", Worktree: "/repo", Agent: "claude", Kind: "file",
		Label: "post157.go", Content: "package post\nfunc UpdatedOnV157Needle() {}\n",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := db157.Purge(PurgeSpec{Scope: PurgeSession, SessionID: "sess-a"}); err != nil {
		t.Fatal(err)
	}
	assertDBIntegrity(t, db157)
	_ = db157.Close()

	// Lossless rollback 157 -> 156 preserving live mutations + legacy NULL metadata
	if err := Rollback157To156(dst157, back156); err != nil {
		t.Fatalf("Rollback157To156: %v", err)
	}
	dbBack, err := Open(back156, MustExist, ServerProfile)
	if err != nil {
		t.Fatalf("Open rolled-back 156: %v", err)
	}
	defer dbBack.Close()
	if dbBack.IsSchema157() {
		t.Fatal("rolled-back DB must be schema 156")
	}
	if r, err := dbBack.Search(SearchQuery{SessionID: "sess-a", Queries: []string{"MigrateAlphaNeedle"}}); err != nil || len(r.Hits) != 0 {
		t.Fatalf("purged sess-a reappeared after rollback: %+v err=%v", r, err)
	}
	if r, err := dbBack.Search(SearchQuery{SessionID: "sess-post", Queries: []string{"UpdatedOnV157Needle"}}); err != nil || len(r.Hits) != 1 {
		t.Fatalf("post-migration update lost after rollback: %+v err=%v", r, err)
	}
	if r, err := dbBack.Search(SearchQuery{SessionID: "sess-post", Queries: []string{"AddedOnV157Needle"}}); err != nil || len(r.Hits) != 0 {
		t.Fatalf("overwritten chunk leaked after rollback: %+v err=%v", r, err)
	}
	rLeg, err := dbBack.Search(SearchQuery{SessionID: "sess-leg", Queries: []string{"legacy_crossed_alpha_marker"}})
	if err != nil || len(rLeg.Hits) != 1 {
		t.Fatalf("leg-a after rollback: %+v err=%v", rLeg, err)
	}
	rawBack, _ := json.Marshal(rLeg.Hits[0])
	if strings.Contains(string(rawBack), "startLine") || strings.Contains(string(rawBack), "endLine") {
		t.Fatalf("leg-a lost NULL metadata omission after rollback: %s", string(rawBack))
	}
}

func TestMigrate156RefusesExistingTargetsAndBackupOverwrite(t *testing.T) {
	tmp := t.TempDir()
	src156 := pathutil.Abs(filepath.Join(tmp, "src156.db"))
	src157 := pathutil.Abs(filepath.Join(tmp, "src157.db"))

	db156 := openFresh156TestDB(t, src156, ServerProfile)
	if _, err := db156.IndexContent(IndexInput{
		SessionID: "s1", Worktree: "/repo", Agent: "claude", Kind: "file",
		Label: "a.go", Content: "package a\nfunc SafeOverwriteGuard() {}\n",
	}); err != nil {
		t.Fatal(err)
	}
	_ = db156.Close()

	db157, err := Open157(src157, CreateIfMissing, ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db157.IndexContent(IndexInput{
		SessionID: "s1", Worktree: "/repo", Agent: "claude", Kind: "file",
		Label: "b.go", Content: "package b\nfunc SafeRollbackGuard() {}\n",
	}); err != nil {
		t.Fatal(err)
	}
	_ = db157.Close()

	sentinel := []byte("DO-NOT-DELETE-OR-OVERWRITE-SENTINEL")

	t.Run("refuse_existing_dst157", func(t *testing.T) {
		dst := pathutil.Abs(filepath.Join(tmp, "exist_dst157.db"))
		bak := pathutil.Abs(filepath.Join(tmp, "exist_dst157.bak"))
		if err := os.WriteFile(string(dst), sentinel, 0o600); err != nil {
			t.Fatal(err)
		}
		err := Migrate156To157(src156, dst, bak)
		if !errors.Is(err, os.ErrExist) {
			t.Fatalf("expected os.ErrExist refusing existing dst157, got %v", err)
		}
		got, _ := os.ReadFile(string(dst))
		if string(got) != string(sentinel) {
			t.Fatalf("existing dst157 was modified!")
		}
		if _, err := os.Stat(string(bak)); !os.IsNotExist(err) {
			t.Fatalf("backup should not be created when dst157 already exists")
		}
	})

	t.Run("refuse_existing_dst157_wal_sidecar", func(t *testing.T) {
		dst := pathutil.Abs(filepath.Join(tmp, "exist_dst157_wal.db"))
		wal := string(dst) + "-wal"
		if err := os.WriteFile(wal, sentinel, 0o600); err != nil {
			t.Fatal(err)
		}
		err := Migrate156To157(src156, dst, "")
		if !errors.Is(err, os.ErrExist) {
			t.Fatalf("expected os.ErrExist refusing existing dst157 -wal sidecar, got %v", err)
		}
		got, _ := os.ReadFile(wal)
		if string(got) != string(sentinel) {
			t.Fatalf("existing dst157-wal was modified!")
		}
		if _, err := os.Stat(string(dst)); !os.IsNotExist(err) {
			t.Fatalf("dst157 must not be created when sidecar exists")
		}
	})

	t.Run("refuse_existing_backup156", func(t *testing.T) {
		dst := pathutil.Abs(filepath.Join(tmp, "fresh_dst_for_exist_bak.db"))
		bak := pathutil.Abs(filepath.Join(tmp, "exist_bak156.db"))
		if err := os.WriteFile(string(bak), sentinel, 0o600); err != nil {
			t.Fatal(err)
		}
		err := Migrate156To157(src156, dst, bak)
		if !errors.Is(err, os.ErrExist) {
			t.Fatalf("expected os.ErrExist refusing existing backup156, got %v", err)
		}
		got, _ := os.ReadFile(string(bak))
		if string(got) != string(sentinel) {
			t.Fatalf("existing backup156 was modified!")
		}
		if _, err := os.Stat(string(dst)); !os.IsNotExist(err) {
			t.Fatalf("dst157 must not be created when backup156 already exists")
		}
	})

	t.Run("refuse_existing_backup156_wal_sidecar", func(t *testing.T) {
		dst := pathutil.Abs(filepath.Join(tmp, "fresh_dst_for_exist_bak_wal.db"))
		bak := pathutil.Abs(filepath.Join(tmp, "exist_bak156_wal.db"))
		wal := string(bak) + "-wal"
		if err := os.WriteFile(wal, sentinel, 0o600); err != nil {
			t.Fatal(err)
		}
		err := Migrate156To157(src156, dst, bak)
		if !errors.Is(err, os.ErrExist) {
			t.Fatalf("expected os.ErrExist refusing existing backup156 -wal, got %v", err)
		}
		got, _ := os.ReadFile(wal)
		if string(got) != string(sentinel) {
			t.Fatalf("existing backup156-wal was modified!")
		}
	})

	t.Run("refuse_existing_rollback_dst156_and_sidecar", func(t *testing.T) {
		dst := pathutil.Abs(filepath.Join(tmp, "exist_rollback156.db"))
		if err := os.WriteFile(string(dst), sentinel, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := Rollback157To156(src157, dst); !errors.Is(err, os.ErrExist) {
			t.Fatalf("expected os.ErrExist refusing existing rollback dst156, got %v", err)
		}
		got, _ := os.ReadFile(string(dst))
		if string(got) != string(sentinel) {
			t.Fatalf("existing rollback dst156 was modified!")
		}

		dstWalBase := pathutil.Abs(filepath.Join(tmp, "exist_rollback156_wal.db"))
		wal := string(dstWalBase) + "-wal"
		if err := os.WriteFile(wal, sentinel, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := Rollback157To156(src157, dstWalBase); !errors.Is(err, os.ErrExist) {
			t.Fatalf("expected os.ErrExist refusing existing rollback -wal, got %v", err)
		}
		gotWal, _ := os.ReadFile(wal)
		if string(gotWal) != string(sentinel) {
			t.Fatalf("existing rollback-wal was modified!")
		}
	})

	t.Run("sqlite_backup_to_refuses_existing_and_sidecar", func(t *testing.T) {
		bak := filepath.Join(tmp, "direct_backup_exists.db")
		if err := os.WriteFile(bak, sentinel, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := sqlite.BackupTo(string(src156), bak, 5*time.Second); !errors.Is(err, os.ErrExist) {
			t.Fatalf("expected os.ErrExist from BackupTo on existing file, got %v", err)
		}
		got, _ := os.ReadFile(bak)
		if string(got) != string(sentinel) {
			t.Fatalf("BackupTo mutated existing destination!")
		}

		bakWalBase := filepath.Join(tmp, "direct_backup_exists_wal.db")
		wal := bakWalBase + "-wal"
		if err := os.WriteFile(wal, sentinel, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := sqlite.BackupTo(string(src156), bakWalBase, 5*time.Second); !errors.Is(err, os.ErrExist) {
			t.Fatalf("expected os.ErrExist from BackupTo on existing -wal, got %v", err)
		}
		gotWal, _ := os.ReadFile(wal)
		if string(gotWal) != string(sentinel) {
			t.Fatalf("BackupTo mutated existing -wal!")
		}
	})
}

func TestMigrate156RejectsCorruptedLegacyConsistency(t *testing.T) {
	seedBase156 := func(t *testing.T, name string) (pathutil.Abs, *DB) {
		t.Helper()
		p := pathutil.Abs(filepath.Join(t.TempDir(), name+".db"))
		db := openFresh156TestDB(t, p, ServerProfile)
		if _, err := db.IndexContent(IndexInput{
			SourceID: "src-good", SessionID: "s1", Worktree: "/repo", Agent: "claude", Kind: "file",
			Label: "good.go", Content: "package good\nfunc HealthyChunkBody() {}\n",
		}); err != nil {
			t.Fatal(err)
		}
		return p, db
	}

	cases := []struct {
		name    string
		corrupt func(t *testing.T, db *DB)
		wantErr string
	}{
		{
			name: "orphan_trigram_row",
			corrupt: func(t *testing.T, db *DB) {
				if _, err := db.raw.Exec(
					`INSERT INTO chunks_tri(source_id, session_id, ord, body) VALUES ('src-good', 's1', 99, 'orphan_trigram_only_payload')`,
				); err != nil {
					t.Fatal(err)
				}
			},
			wantErr: "legacy consistency mismatch",
		},
		{
			name: "mismatched_body_same_count",
			corrupt: func(t *testing.T, db *DB) {
				if _, err := db.raw.Exec(`DELETE FROM chunks_tri WHERE source_id = 'src-good' AND ord = 0`); err != nil {
					t.Fatal(err)
				}
				if _, err := db.raw.Exec(
					`INSERT INTO chunks_tri(source_id, session_id, ord, body) VALUES ('src-good', 's1', 0, 'TAMPERED_DIFFERENT_TRIGRAM_BODY')`,
				); err != nil {
					t.Fatal(err)
				}
			},
			wantErr: "legacy consistency mismatch",
		},
		{
			name: "sources_chunk_count_mismatch",
			corrupt: func(t *testing.T, db *DB) {
				if _, err := db.raw.Exec(`UPDATE sources SET chunk_count = 3 WHERE id = 'src-good'`); err != nil {
					t.Fatal(err)
				}
			},
			wantErr: "legacy consistency mismatch",
		},
		{
			name: "orphan_chunk_missing_parent_source",
			corrupt: func(t *testing.T, db *DB) {
				if _, err := db.raw.Exec(
					`INSERT INTO chunks(source_id, session_id, worktree, agent, ord, body, title) VALUES ('ghost-src', 's1', '/repo', 'claude', 0, 'orphan_body', 'ghost')`,
				); err != nil {
					t.Fatal(err)
				}
				if _, err := db.raw.Exec(
					`INSERT INTO chunks_tri(source_id, session_id, ord, body) VALUES ('ghost-src', 's1', 0, 'orphan_body')`,
				); err != nil {
					t.Fatal(err)
				}
			},
			wantErr: "legacy consistency mismatch",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src, db := seedBase156(t, tc.name)
			tc.corrupt(t, db)
			_ = db.Close()

			origHash := sha256File(t, string(src))
			dst := pathutil.Abs(filepath.Join(filepath.Dir(string(src)), "out157.db"))
			bak := pathutil.Abs(filepath.Join(filepath.Dir(string(src)), "out156.bak"))

			err := Migrate156To157(src, dst, bak)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("expected error containing %q, got %v", tc.wantErr, err)
			}
			if got := sha256File(t, string(src)); got != origHash {
				t.Fatalf("corrupted src156 was mutated during aborted migration")
			}
			if _, stErr := os.Stat(string(dst)); !os.IsNotExist(stErr) {
				t.Fatalf("aborted migration left dst157 behind: %v", stErr)
			}
			if _, stErr := os.Stat(string(bak)); !os.IsNotExist(stErr) {
				t.Fatalf("aborted migration left backup156 behind: %v", stErr)
			}
		})
	}
}

func TestSpikeAPurge5ScopeDeletedRowsParity(t *testing.T) {
	nowMs := time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC).UnixMilli()
	oldMs := nowMs - 30*24*60*60*1000
	appSinceMs := nowMs - 60*60*1000
	oldISO := time.UnixMilli(oldMs).UTC().Format(time.RFC3339Nano)
	nowISO := time.UnixMilli(nowMs).UTC().Format(time.RFC3339Nano)
	multiChunkContent := strings.Repeat("func ParityPurgeCheckLine() string { return \"multi_chunk_payload_marker\" }\n", 140)

	seedFullDataset := func(t *testing.T, db *DB, includeLegacyNoMeta bool) {
		t.Helper()
		// 1. Fresh source in sess-1 / wt-alpha (multi-chunk, normal metadata)
		ref1, err := db.IndexContent(IndexInput{
			SourceID: "src-s1-alpha", SessionID: "sess-1", Worktree: "/wt-alpha", Agent: "claude",
			Kind: "file", Label: "s1_alpha.go", Content: multiChunkContent,
		})
		if err != nil {
			t.Fatal(err)
		}
		if ref1.ChunkCount < 2 {
			t.Fatalf("expected multi-chunk source, got %d chunks", ref1.ChunkCount)
		}
		// 2. Fresh source in sess-2 / wt-beta (normal metadata)
		if _, err := db.IndexContent(IndexInput{
			SourceID: "src-s2-beta", SessionID: "sess-2", Worktree: "/wt-beta", Agent: "claude",
			Kind: "file", Label: "s2_beta.go", Content: "package beta\nfunc BetaWorktreeMarker() {}\n",
		}); err != nil {
			t.Fatal(err)
		}
		// 3. Stale source in sess-old / wt-alpha (normal metadata, old timestamps)
		if _, err := db.IndexContent(IndexInput{
			SourceID: "src-stale", SessionID: "sess-old", Worktree: "/wt-alpha", Agent: "claude",
			Kind: "file", Label: "old.go", Content: multiChunkContent,
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := db.raw.Exec(
			`UPDATE sources SET created_ts = ?, created_at = ?, accessed_ts = ? WHERE id = 'src-stale'`,
			oldMs, oldISO, oldMs,
		); err != nil {
			t.Fatal(err)
		}
		if _, err := db.raw.Exec(
			`UPDATE sources SET created_ts = ?, created_at = ?, accessed_ts = ? WHERE id IN ('src-s1-alpha', 'src-s2-beta')`,
			nowMs, nowISO, nowMs,
		); err != nil {
			t.Fatal(err)
		}

		// Optional legacy 156 source WITHOUT chunk_meta row (tests 2*n vs 3*n parity!)
		if includeLegacyNoMeta && !db.IsSchema157() {
			if _, err := db.raw.Exec(
				`INSERT INTO sources(id, session_id, worktree, agent, kind, label, bytes_total, chunk_count, created_ts, created_at, accessed_ts)
				 VALUES ('src-leg-nometa', 'sess-1', '/wt-alpha', 'node', 'doc', 'legacy.md', 48, 1, ?, ?, ?)`,
				nowMs, nowISO, nowMs,
			); err != nil {
				t.Fatal(err)
			}
			if _, err := db.raw.Exec(
				`INSERT INTO chunks(source_id, session_id, worktree, agent, ord, body, title)
				 VALUES ('src-leg-nometa', 'sess-1', '/wt-alpha', 'node', 0, 'legacy_nometa_purge_body', 'Legacy NoMeta')`,
			); err != nil {
				t.Fatal(err)
			}
			if _, err := db.raw.Exec(
				`INSERT INTO chunks_tri(source_id, session_id, ord, body)
				 VALUES ('src-leg-nometa', 'sess-1', 0, 'legacy_nometa_purge_body')`,
			); err != nil {
				t.Fatal(err)
			}
		}

		// Companion rows across events, file_reads, repo_cache, session_checkpoints, meta.
		for _, stmt := range []struct {
			q    string
			args []any
		}{
			{`INSERT INTO events(session_id, worktree, agent, kind, ok, bytes, created_at) VALUES ('sess-1', '/wt-alpha', 'claude', 'index', 1, 100, ?)`, []any{nowISO}},
			{`INSERT INTO events(session_id, worktree, agent, kind, ok, bytes, created_at) VALUES ('sess-old', '/wt-alpha', 'claude', 'index', 1, 100, ?)`, []any{oldISO}},
			{`INSERT INTO events(session_id, worktree, agent, kind, ok, bytes, created_at) VALUES ('sess-2', '/wt-beta', 'claude', 'index', 1, 100, ?)`, []any{nowISO}},
			{`INSERT INTO file_reads(session_id, file_path, start_line, end_line, mtime_ms, file_size, read_ts) VALUES ('sess-1', '/wt-alpha/a.go', 1, 50, 1, 500, ?)`, []any{nowMs}},
			{`INSERT INTO file_reads(session_id, file_path, start_line, end_line, mtime_ms, file_size, read_ts) VALUES ('sess-old', '/wt-alpha/old.go', 1, 50, 1, 500, ?)`, []any{oldMs}},
			{`INSERT INTO repo_cache(workspace_dir, head_sha, kind, payload, updated_ts) VALUES ('/wt-alpha', 'abc', 'status', '{}', ?)`, []any{oldMs}},
			{`INSERT INTO repo_cache(workspace_dir, head_sha, kind, payload, updated_ts) VALUES ('/wt-beta', 'def', 'status', '{}', ?)`, []any{nowMs}},
			{`INSERT INTO session_checkpoints(session_id, worktree, modified_files_json, updated_ts, updated_at) VALUES ('sess-1', '/wt-alpha', '[]', ?, ?)`, []any{nowMs, nowISO}},
			{`INSERT INTO session_checkpoints(session_id, worktree, modified_files_json, updated_ts, updated_at) VALUES ('sess-old', '/wt-alpha', '[]', ?, ?)`, []any{oldMs, oldISO}},
		} {
			if _, err := db.raw.Exec(stmt.q, stmt.args...); err != nil {
				t.Fatalf("seed companion row %s: %v", stmt.q, err)
			}
		}
	}

	scopes := []struct {
		name string
		spec PurgeSpec
	}{
		{"PurgeAll", PurgeSpec{Scope: PurgeAll}},
		{"PurgeApp", PurgeSpec{Scope: PurgeApp, SinceTs: appSinceMs}},
		{"PurgeWorktree", PurgeSpec{Scope: PurgeWorktree, Worktree: "/wt-alpha"}},
		{"PurgeSession", PurgeSpec{Scope: PurgeSession, SessionID: "sess-1"}},
		{"PurgeStale", PurgeSpec{Scope: PurgeStale, OlderThanDays: 14, NowMs: nowMs}},
	}

	for _, sc := range scopes {
		t.Run(sc.name, func(t *testing.T) {
			tmp := t.TempDir()

			// 1) Migrated 157 (includes normal + legacy NULL-start_line source!) vs 156
			p156Mig := pathutil.Abs(filepath.Join(tmp, "v156_mig.db"))
			pMig157 := pathutil.Abs(filepath.Join(tmp, "mig157.db"))
			db156 := openFresh156TestDB(t, p156Mig, ServerProfile)
			seedFullDataset(t, db156, true)
			_ = db156.Close()

			if err := Migrate156To157(p156Mig, pMig157, ""); err != nil {
				t.Fatalf("Migrate156To157: %v", err)
			}
			db156, err := Open(p156Mig, MustExist, ServerProfile)
			if err != nil {
				t.Fatal(err)
			}
			defer db156.Close()
			dbMig, err := Open(pMig157, MustExist, ServerProfile)
			if err != nil {
				t.Fatal(err)
			}
			defer dbMig.Close()
			if !dbMig.IsSchema157() {
				t.Fatal("expected migrated DB to be 157")
			}

			r156, err := db156.Purge(sc.spec)
			if err != nil {
				t.Fatalf("156 Purge(%s): %v", sc.name, err)
			}
			rMig, err := dbMig.Purge(sc.spec)
			if err != nil {
				t.Fatalf("migrated-157 Purge(%s): %v", sc.name, err)
			}
			if r156.DeletedRows <= 0 {
				t.Fatalf("expected DeletedRows > 0 for %s, got %d", sc.name, r156.DeletedRows)
			}
			if rMig.DeletedRows != r156.DeletedRows {
				t.Fatalf("%s DeletedRows mismatch (with legacy NULL-meta): 156=%d migrated157=%d", sc.name, r156.DeletedRows, rMig.DeletedRows)
			}
			assertDBIntegrity(t, dbMig)

			// 2) Native 157 vs 156 (normal sources)
			p156Nat := pathutil.Abs(filepath.Join(tmp, "v156_nat.db"))
			pNat157 := pathutil.Abs(filepath.Join(tmp, "nat157.db"))
			d0 := openFresh156TestDB(t, p156Nat, ServerProfile)
			defer d0.Close()
			d1, err := Open157(pNat157, CreateIfMissing, ServerProfile)
			if err != nil {
				t.Fatal(err)
			}
			defer d1.Close()
			seedFullDataset(t, d0, false)
			seedFullDataset(t, d1, false)

			rn0, err := d0.Purge(sc.spec)
			if err != nil {
				t.Fatal(err)
			}
			rn1, err := d1.Purge(sc.spec)
			if err != nil {
				t.Fatal(err)
			}
			if rn1.DeletedRows != rn0.DeletedRows {
				t.Fatalf("%s DeletedRows mismatch (native): 156=%d native157=%d", sc.name, rn0.DeletedRows, rn1.DeletedRows)
			}
			assertDBIntegrity(t, d1)
		})
	}
}

func TestSpikeAOld156MisOpenProtection(t *testing.T) {
	tmp := t.TempDir()
	dbPath := pathutil.Abs(filepath.Join(tmp, "v157.db"))
	db, err := Open157(dbPath, CreateIfMissing, ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	if !db.IsSchema157() {
		t.Fatal("Open157 fresh DB must be 157")
	}
	if _, err := db.IndexContent(IndexInput{
		SessionID: "s1", Worktree: "/repo", Agent: "claude", Kind: "file",
		Label: "guard.go", Content: "package g\nfunc V157GuardProtectionNeedle() {}\n",
	}); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	// Replay exact legacy 156 ensureSchema() finalization SQL directly via raw sqlite.Open
	raw, err := sqlite.Open(string(dbPath), sqlite.Options{BusyTimeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	_, err = raw.Exec(`
		INSERT INTO meta(key, value) VALUES ('schema_version', '3')
		ON CONFLICT(key) DO UPDATE SET value = excluded.value;
		PRAGMA user_version = 156;
	`)
	if err == nil || !strings.Contains(err.Error(), "v157 writer required") {
		t.Fatalf("expected v157_guard to block legacy 156 finalization, got err=%v", err)
	}
	var uv int
	if err := raw.QueryRow("PRAGMA user_version").Scan(&uv); err != nil || uv != 157 {
		t.Fatalf("user_version after blocked legacy open = %d (want 157), err=%v", uv, err)
	}
	if _, err := raw.Exec("INSERT INTO chunks(chunks, rank) VALUES('integrity-check', 1)"); err != nil {
		t.Fatalf("chunks integrity-check(1) failed: %v", err)
	}
	if _, err := raw.Exec("INSERT INTO chunks_tri(chunks_tri, rank) VALUES('integrity-check', 1)"); err != nil {
		t.Fatalf("chunks_tri integrity-check(1) failed: %v", err)
	}
}

const crashStageEnv = "SPIKE_A_CRASH_STAGE"

func TestSpikeACrashKillChild(t *testing.T) {
	stage := os.Getenv(crashStageEnv)
	if stage == "" {
		t.Skip("subprocess helper for TestSpikeACrashKillConsistency")
	}
	src := pathutil.Abs(os.Getenv("SPIKE_A_SRC"))
	dst := pathutil.Abs(os.Getenv("SPIKE_A_DST"))
	bak := pathutil.Abs(os.Getenv("SPIKE_A_BAK"))
	migrateStageHook = func(s string) {
		if s == stage {
			os.Exit(137)
		}
	}
	defer func() { migrateStageHook = nil }()
	_ = Migrate156To157(src, dst, bak)
}

func TestSpikeACrashKillConsistency(t *testing.T) {
	if os.Getenv(crashStageEnv) != "" {
		t.Skip("running as crash child")
	}
	tmp := t.TempDir()
	src156 := pathutil.Abs(filepath.Join(tmp, "live156.db"))
	db := openFresh156TestDB(t, src156, ServerProfile)
	for i := 0; i < 12; i++ {
		if _, err := db.IndexContent(IndexInput{
			SessionID: "sess-crash", Worktree: "/repo", Agent: "claude", Kind: "file",
			Label: fmt.Sprintf("f_%02d.go", i), Content: fmt.Sprintf("package p\nfunc CrashCheck_%02d() {}\n", i),
		}); err != nil {
			t.Fatal(err)
		}
	}
	_ = db.Close()
	origHash := sha256File(t, string(src156))

	stages := []string{
		"after_shadow_copy",
		"after_backup",
		"after_chunk_meta",
		"after_fts_rebuild",
		"before_commit",
		"after_commit",
	}
	reps := 1
	if os.Getenv("SPIKE_A_BENCH") == "1" {
		reps = 3
	}
	kills := 0
	for _, stage := range stages {
		for rep := 0; rep < reps; rep++ {
			dst := pathutil.Abs(filepath.Join(tmp, fmt.Sprintf("dst_%s_%d.db", stage, rep)))
			bak := pathutil.Abs(filepath.Join(tmp, fmt.Sprintf("bak_%s_%d.db", stage, rep)))
			cmd := exec.Command(os.Args[0], "-test.run=^TestSpikeACrashKillChild$", "-test.count=1")
			cmd.Env = append(os.Environ(),
				crashStageEnv+"="+stage,
				"SPIKE_A_SRC="+string(src156),
				"SPIKE_A_DST="+string(dst),
				"SPIKE_A_BAK="+string(bak),
			)
			err := cmd.Run()
			var exitErr *exec.ExitError
			if !errors.As(err, &exitErr) || exitErr.ExitCode() != 137 {
				t.Fatalf("stage %s rep %d expected exact exit code 137, got err=%v", stage, rep, err)
			}
			kills++
			if got := sha256File(t, string(src156)); got != origHash {
				t.Fatalf("stage %s rep %d corrupted src156", stage, rep)
			}
			if _, stErr := os.Stat(string(dst)); !os.IsNotExist(stErr) {
				t.Fatalf("stage %s rep %d left partial dst157 behind: %v", stage, rep, stErr)
			}

			// If backup156 was already published before the kill, verify retrying with that same
			// backup path refuses to overwrite it; then re-run clean Migrate156To157 into the
			// EXACT SAME target path dst used in the killed run!
			retryBak := bak
			if _, bakErr := os.Stat(string(bak)); bakErr == nil {
				if err := Migrate156To157(src156, dst, bak); !errors.Is(err, os.ErrExist) {
					t.Fatalf("stage %s rep %d retry with existing bak expected os.ErrExist, got %v", stage, rep, err)
				}
				retryBak = pathutil.Abs(filepath.Join(tmp, fmt.Sprintf("bak_retry_%s_%d.db", stage, rep)))
			}
			if err := Migrate156To157(src156, dst, retryBak); err != nil {
				t.Fatalf("stage %s rep %d clean retry into exact same dst %q failed: %v", stage, rep, dst, err)
			}
			v157, err := Open(dst, MustExist, ServerProfile)
			if err != nil {
				t.Fatalf("stage %s rep %d open retried dst: %v", stage, rep, err)
			}
			if !v157.IsSchema157() {
				_ = v157.Close()
				t.Fatalf("stage %s rep %d retried dst must be schema 157", stage, rep)
			}
			assertDBIntegrity(t, v157)
			if res, err := v157.Search(SearchQuery{SessionID: "sess-crash", Queries: []string{"CrashCheck_11"}}); err != nil || len(res.Hits) != 1 {
				_ = v157.Close()
				t.Fatalf("stage %s rep %d post-retry search failed: %+v err=%v", stage, rep, res, err)
			}
			_ = v157.Close()
		}
	}

	fmt.Printf("CRASH_KILL_CONSISTENCY=PASS (stages=%d kills=%d exact_exit_137=true same_target_retry=true src156_sha256_unchanged=true)\n", len(stages), kills)
}

func TestSpikeAOpenReadOnlyZeroWrite(t *testing.T) {
	tmp := t.TempDir()
	for _, tc := range []struct {
		name  string
		is157 bool
	}{
		{"v156_wal", false},
		{"v157_wal", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dbPath := pathutil.Abs(filepath.Join(tmp, tc.name+".db"))
			var wdb *DB
			var err error
			if tc.is157 {
				wdb, err = Open157(dbPath, CreateIfMissing, ServerProfile)
				if err != nil {
					t.Fatal(err)
				}
			} else {
				wdb = openFresh156TestDB(t, dbPath, ServerProfile)
			}
			// Keep writer open with uncommitted checkpoint WAL data!
			if _, err := wdb.IndexContent(IndexInput{
				SessionID: "ro-sess", Worktree: "/repo", Agent: "claude", Kind: "file",
				Label: "wal.go", Content: "package w\nfunc ReadOnlyUncheckpointedWALNeedle() {}\n",
			}); err != nil {
				t.Fatal(err)
			}
			beforeHash := sha256File(t, string(dbPath))
			beforeInfo, _ := os.Stat(string(dbPath))

			roDB, err := OpenReadOnly(dbPath, HookProfile)
			if err != nil {
				t.Fatalf("OpenReadOnly: %v", err)
			}
			if roDB.IsSchema157() != tc.is157 {
				t.Fatalf("OpenReadOnly IsSchema157=%v, want %v", roDB.IsSchema157(), tc.is157)
			}
			res, err := roDB.Search(SearchQuery{SessionID: "ro-sess", Queries: []string{"ReadOnlyUncheckpointedWALNeedle"}})
			if err != nil || len(res.Hits) != 1 {
				t.Fatalf("OpenReadOnly WAL search failed: %+v err=%v", res, err)
			}
			_ = roDB.Close()

			afterHash := sha256File(t, string(dbPath))
			afterInfo, _ := os.Stat(string(dbPath))
			if afterHash != beforeHash || afterInfo.Size() != beforeInfo.Size() || !afterInfo.ModTime().Equal(beforeInfo.ModTime()) {
				t.Fatalf("OpenReadOnly mutated main DB file!")
			}
			_ = wdb.Close()
		})
	}
}

func selectBalancedCorpus(all []corpusDoc, maxGoDocs, maxOtherDocs int) []corpusDoc {
	var goDocs, otherDocs []corpusDoc
	for _, d := range all {
		if strings.HasSuffix(d.label, ".go") {
			goDocs = append(goDocs, d)
		} else {
			otherDocs = append(otherDocs, d)
		}
	}
	pickEven := func(docs []corpusDoc, limit int) []corpusDoc {
		if limit <= 0 || len(docs) <= limit {
			return docs
		}
		picked := make([]corpusDoc, 0, limit)
		for i := 0; i < limit; i++ {
			idx := (i * len(docs)) / limit
			picked = append(picked, docs[idx])
		}
		return picked
	}
	return append(pickEven(goDocs, maxGoDocs), pickEven(otherDocs, maxOtherDocs)...)
}

func TestSpikeAFullGoLayerEquivalenceAndHookP99(t *testing.T) {
	benchMode := os.Getenv("SPIKE_A_BENCH") == "1"
	maxGoDocs, maxOtherDocs := 8, 9
	minNonEmpty, cwCount, steadyRuns, freshRuns := 30, 6, 15, 5
	if benchMode {
		maxGoDocs, maxOtherDocs = 90, 0
		minNonEmpty, cwCount, steadyRuns, freshRuns = 150, 20, 400, 100
	}
	docs := selectBalancedCorpus(loadMixedCorpus(t), maxGoDocs, maxOtherDocs)
	tmp := t.TempDir()
	p156 := pathutil.Abs(filepath.Join(tmp, "eq156.db"))
	p157 := pathutil.Abs(filepath.Join(tmp, "eq157.db"))
	pMig := pathutil.Abs(filepath.Join(tmp, "eqMig157.db"))

	db156 := openFresh156TestDB(t, p156, ServerProfile)
	db157, err := Open157(p157, CreateIfMissing, ServerProfile)
	if err != nil {
		t.Fatal(err)
	}

	var srcIDs []string
	t156 := time.Now()
	for i, d := range docs {
		sid := identity.SessionID(fmt.Sprintf("sess-%d", i%3))
		md := d.isMD
		ref, err := db156.IndexContent(IndexInput{
			SourceID: d.id, SessionID: sid, Worktree: "/repo", Agent: "claude",
			Kind: "file", Label: d.label, Content: d.content, IsMarkdown: &md,
		})
		if err != nil {
			t.Fatal(err)
		}
		srcIDs = append(srcIDs, ref.SourceID)
	}
	idx156Ms := float64(time.Since(t156).Microseconds()) / 1000.0

	t157 := time.Now()
	for i, d := range docs {
		sid := identity.SessionID(fmt.Sprintf("sess-%d", i%3))
		md := d.isMD
		if _, err := db157.IndexContent(IndexInput{
			SourceID: d.id, SessionID: sid, Worktree: "/repo", Agent: "claude",
			Kind: "file", Label: d.label, Content: d.content, IsMarkdown: &md,
		}); err != nil {
			t.Fatal(err)
		}
	}
	idx157Ms := float64(time.Since(t157).Microseconds()) / 1000.0

	_ = db156.Close()
	if err := Migrate156To157(p156, pMig, ""); err != nil {
		t.Fatalf("Migrate156To157(corpus): %v", err)
	}
	db156, err = Open(p156, MustExist, ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer db156.Close()
	defer db157.Close()
	dbMig, err := Open(pMig, MustExist, ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer dbMig.Close()
	if !dbMig.IsSchema157() {
		t.Fatal("migrated corpus DB must auto-detect IsSchema157=true")
	}

	// Build 200+ diverse Go-layer Search() queries with explicit Scope ("worktree", "session", "all"),
	// covering Porter, Trigram substrings, 2-char & 3-char CJK, multi-term, pagination, and Reverse.
	baseTerms := []string{
		"context", "search", "error", "return", "struct",
		"灵动岛", "上下文", "配额", "permission denied", "worker=sandbox",
	}
	if benchMode {
		baseTerms = []string{
			"context", "search", "snapshot", "security", "sqlite", "timeout",
			"budget", "sandbox", "permission", "session", "worktree", "source",
			"chunk_meta", "source_id", "session_id", "filepath", "strings", "errors",
			"return", "struct", "error", "config", "cache", "store",
			"hook", "event", "index", "query", "limit", "bytes",
			"灵动岛", "上下文", "配额", "安全", "测试", "保活", "校验", "索引",
			"permission denied", "worker=sandbox",
		}
	}
	var queries []SearchQuery
	for i, term := range baseTerms {
		queries = append(queries,
			SearchQuery{Queries: []string{term}, Scope: "session", SessionID: "sess-0", Limit: 10},
			SearchQuery{Queries: []string{term}, Scope: "worktree", Worktree: "/repo", Limit: 10},
			SearchQuery{Queries: []string{term}, Scope: "worktree", Worktree: "/repo", Limit: 5, Offset: 1},
			SearchQuery{Queries: []string{term}, Scope: "worktree", Worktree: "/repo", Limit: 10, Reverse: true},
		)
		if i+1 < len(baseTerms) {
			queries = append(queries,
				SearchQuery{Queries: []string{term, baseTerms[i+1]}, Scope: "worktree", Worktree: "/repo", Limit: 10},
				SearchQuery{Queries: []string{term, baseTerms[i+1]}, Scope: "session", SessionID: "sess-1", Limit: 10},
			)
		}
	}

	var lat156, lat157 []float64
	nonEmptyQueries := 0
	for qi, sq := range queries {
		ts0 := time.Now()
		r156, err := db156.Search(sq)
		if err != nil {
			t.Fatalf("q[%d] 156 err: %v", qi, err)
		}
		lat156 = append(lat156, float64(time.Since(ts0).Nanoseconds())/1000.0)

		ts1 := time.Now()
		r157, err := db157.Search(sq)
		if err != nil {
			t.Fatalf("q[%d] 157 err: %v", qi, err)
		}
		lat157 = append(lat157, float64(time.Since(ts1).Nanoseconds())/1000.0)

		rMig, err := dbMig.Search(sq)
		if err != nil {
			t.Fatalf("q[%d] mig err: %v", qi, err)
		}

		if r156.TotalMatches > 0 {
			nonEmptyQueries++
		}

		b156, _ := json.Marshal(r156)
		b157, _ := json.Marshal(r157)
		bMig, _ := json.Marshal(rMig)
		if string(b156) != string(b157) {
			t.Fatalf("q[%d] (%+v) 156 vs native-157 mismatch!\n156: %s\n157: %s", qi, sq, b156, b157)
		}
		if string(b156) != string(bMig) {
			t.Fatalf("q[%d] (%+v) 156 vs migrated-157 mismatch!\n156: %s\nmig: %s", qi, sq, b156, bMig)
		}
	}
	if nonEmptyQueries < minNonEmpty {
		t.Fatalf("expected at least %d non-empty queries, got %d/%d", minNonEmpty, nonEmptyQueries, len(queries))
	}

	// ChunkWindow parity with explicit Scope: "worktree" across ALL THREE DBs.
	var cw156, cw157 []float64
	if len(srcIDs) < cwCount {
		t.Fatalf("expected at least %d corpus sources, got %d", cwCount, len(srcIDs))
	}
	for i := 0; i < cwCount; i++ {
		cwQ := ChunkWindowQuery{SourceID: srcIDs[i], Ord: 0, Around: 2, Scope: "worktree", Worktree: "/repo"}
		t0 := time.Now()
		w156, err := db156.ChunkWindow(cwQ)
		if err != nil {
			t.Fatal(err)
		}
		cw156 = append(cw156, float64(time.Since(t0).Nanoseconds())/1000.0)
		t1 := time.Now()
		w157, err := db157.ChunkWindow(cwQ)
		if err != nil {
			t.Fatal(err)
		}
		cw157 = append(cw157, float64(time.Since(t1).Nanoseconds())/1000.0)
		wMig, err := dbMig.ChunkWindow(cwQ)
		if err != nil {
			t.Fatal(err)
		}
		if w156 == nil || len(w156.Chunks) == 0 {
			t.Fatalf("ChunkWindow[%d] (%s) returned empty result on 156!", i, srcIDs[i])
		}
		if w157 == nil || len(w157.Chunks) == 0 {
			t.Fatalf("ChunkWindow[%d] (%s) returned empty result on native-157!", i, srcIDs[i])
		}
		if wMig == nil || len(wMig.Chunks) == 0 {
			t.Fatalf("ChunkWindow[%d] (%s) returned empty result on migrated-157!", i, srcIDs[i])
		}
		b0, _ := json.Marshal(w156)
		b1, _ := json.Marshal(w157)
		b2, _ := json.Marshal(wMig)
		if string(b0) != string(b1) {
			t.Fatalf("ChunkWindow[%s] 156 vs native-157 mismatch:\n156=%s\n157=%s", srcIDs[i], b0, b1)
		}
		if string(b0) != string(b2) {
			t.Fatalf("ChunkWindow[%s] 156 vs migrated-157 mismatch:\n156=%s\nmig=%s", srcIDs[i], b0, b2)
		}
	}

	// Compact DB size comparison
	for _, d := range []*DB{db156, db157} {
		_, _ = d.raw.Exec("INSERT INTO chunks(chunks) VALUES('optimize'); INSERT INTO chunks_tri(chunks_tri) VALUES('optimize'); PRAGMA wal_checkpoint(TRUNCATE); VACUUM;")
	}
	sz156 := fileSize(string(p156))
	sz157 := fileSize(string(p157))

	// Realistic Hook benchmarks with IDENTICAL HookProfile (200ms) for BOTH 156 and 157:
	// 1) Steady-handle writes (n=400)
	// 2) Fresh Open(MustExist, HookProfile) + write + Close (n=100)
	hookPayload := strings.Repeat("INFO [build] compiled package internal/hooks/runner.go in 142ms status=OK\n", 90)
	openHookDB := func(p pathutil.Abs, is157 bool) *DB {
		if is157 {
			hdb, err := Open157(p, CreateIfMissing, HookProfile)
			if err != nil {
				t.Fatal(err)
			}
			if !hdb.IsSchema157() {
				t.Fatal("expected 157 HookProfile DB")
			}
			return hdb
		}
		return openFresh156TestDB(t, p, HookProfile)
	}

	runSteadyHookBench := func(is157 bool) ([]float64, pathutil.Abs) {
		hp := pathutil.Abs(filepath.Join(tmp, fmt.Sprintf("hook_%v.db", is157)))
		hdb := openHookDB(hp, is157)
		defer hdb.Close()
		var durs []float64
		for i := 0; i < steadyRuns; i++ {
			ts := time.Now()
			ref, err := hdb.IndexContent(IndexInput{
				SessionID: "hook-sess", Worktree: "/repo", Agent: "claude", Kind: "execution",
				Label: fmt.Sprintf("cmd-%04d", i), Content: fmt.Sprintf("run #%d\n%s", i, hookPayload),
			})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := hdb.RecordEvent(Event{
				SessionID: "hook-sess", Worktree: "/repo", Kind: "repeated_output", Tool: "run_command",
				SourceID: ref.SourceID, Bytes: len(hookPayload), SandboxBytes: len(hookPayload), ReturnedBytes: 320, OK: true,
			}); err != nil {
				t.Fatal(err)
			}
			durs = append(durs, float64(time.Since(ts).Microseconds())/1000.0)
		}
		return durs, hp
	}

	runFreshOpenHookBench := func(hp pathutil.Abs, is157 bool) []float64 {
		var durs []float64
		for i := 0; i < freshRuns; i++ {
			ts := time.Now()
			hdb, err := Open(hp, MustExist, HookProfile)
			if err != nil {
				t.Fatal(err)
			}
			if hdb.IsSchema157() != is157 {
				_ = hdb.Close()
				t.Fatalf("fresh Open(MustExist, HookProfile) IsSchema157=%v, want %v", hdb.IsSchema157(), is157)
			}
			ref, err := hdb.IndexContent(IndexInput{
				SessionID: "hook-fresh", Worktree: "/repo", Agent: "claude", Kind: "execution",
				Label: fmt.Sprintf("fresh-%04d", i), Content: fmt.Sprintf("fresh #%d\n%s", i, hookPayload),
			})
			if err != nil {
				_ = hdb.Close()
				t.Fatal(err)
			}
			if _, err := hdb.RecordEvent(Event{
				SessionID: "hook-fresh", Worktree: "/repo", Kind: "repeated_output", Tool: "run_command",
				SourceID: ref.SourceID, Bytes: len(hookPayload), SandboxBytes: len(hookPayload), ReturnedBytes: 320, OK: true,
			}); err != nil {
				_ = hdb.Close()
				t.Fatal(err)
			}
			if err := hdb.Close(); err != nil {
				t.Fatal(err)
			}
			durs = append(durs, float64(time.Since(ts).Microseconds())/1000.0)
		}
		return durs
	}

	h156, hp156 := runSteadyHookBench(false)
	h157, hp157 := runSteadyHookBench(true)
	f156 := runFreshOpenHookBench(hp156, false)
	f157 := runFreshOpenHookBench(hp157, true)
	slices.Sort(h156)
	slices.Sort(h157)
	slices.Sort(f156)
	slices.Sort(f157)

	fmt.Printf("GO_LAYER_EQUIVALENCE=100%% (queries=%d non_empty=%d chunk_windows=%d docs=%d: 156==native157==migrated157)\n", len(queries), nonEmptyQueries, cwCount, len(docs))
	fmt.Printf("INDEX_CORPUS: 156=%.1fms 157=%.1fms (%+.1f%%)\n", idx156Ms, idx157Ms, (idx157Ms-idx156Ms)/idx156Ms*100)
	fmt.Printf("COMPACT_DB:   156=%.2fMiB 157=%.2fMiB (%+.1f%%)\n", float64(sz156)/(1<<20), float64(sz157)/(1<<20), float64(sz157-sz156)/float64(sz156)*100)
	fmt.Printf("SEARCH_P95:   156=%.1fus 157=%.1fus (%+.1f%%)\n", p95Float(lat156), p95Float(lat157), (p95Float(lat157)-p95Float(lat156))/p95Float(lat156)*100)
	fmt.Printf("WINDOW_P95:   156=%.1fus 157=%.1fus (%+.1f%%)\n", p95Float(cw156), p95Float(cw157), (p95Float(cw157)-p95Float(cw156))/p95Float(cw156)*100)
	fmt.Printf("HOOK_STEADY(n=%d,HookProfile): 156 med=%.2fms p99=%.2fms | 157 med=%.2fms (%+.1f%%) p99=%.2fms (%+.1f%%)\n",
		steadyRuns,
		h156[len(h156)/2], h156[int(float64(len(h156)-1)*0.99)],
		h157[len(h157)/2], (h157[len(h157)/2]-h156[len(h156)/2])/h156[len(h156)/2]*100,
		h157[int(float64(len(h157)-1)*0.99)], (h157[int(float64(len(h157)-1)*0.99)]-h156[int(float64(len(h156)-1)*0.99)])/h156[int(float64(len(h156)-1)*0.99)]*100,
	)
	fmt.Printf("HOOK_FRESH_OPEN_WRITE_CLOSE(n=%d,HookProfile): 156 med=%.2fms p99=%.2fms | 157 med=%.2fms (%+.1f%%) p99=%.2fms (%+.1f%%)\n",
		freshRuns,
		f156[len(f156)/2], f156[int(float64(len(f156)-1)*0.99)],
		f157[len(f157)/2], (f157[len(f157)/2]-f156[len(f156)/2])/f156[len(f156)/2]*100,
		f157[int(float64(len(f157)-1)*0.99)], (f157[int(float64(len(f157)-1)*0.99)]-f156[int(float64(len(f156)-1)*0.99)])/f156[int(float64(len(f156)-1)*0.99)]*100,
	)
}

func TestMigrate156CodexRound2EdgeCases(t *testing.T) {
	now := time.Now().UnixMilli()

	// 1. Bidirectional EXCEPT must catch session_id mismatch between chunks and chunks_tri.
	t.Run("session_id_mismatch", func(t *testing.T) {
		tmp := t.TempDir()
		src := pathutil.Abs(filepath.Join(tmp, "s156.db"))
		dst := pathutil.Abs(filepath.Join(tmp, "d157.db"))
		db := openFresh156TestDB(t, src, ServerProfile)
		_, err := db.raw.Exec(
			`INSERT INTO sources(id, session_id, worktree, agent, kind, label, bytes_total, chunk_count, created_ts, created_at, accessed_ts)
			 VALUES ('s1', 'sess-1', '/repo', 'claude', 'file', 'a.go', 16, 1, ?, '2026-12-10T00:00:00Z', ?)`, now, now)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.raw.Exec(`INSERT INTO chunks(source_id, session_id, worktree, agent, ord, body, title) VALUES ('s1', 'sess-1', '/repo', 'claude', 0, 'same body', 'a.go')`); err != nil {
			t.Fatal(err)
		}
		if _, err := db.raw.Exec(`INSERT INTO chunks_tri(source_id, session_id, ord, body) VALUES ('s1', 'sess-2', 0, 'same body')`); err != nil {
			t.Fatal(err)
		}
		_ = db.Close()
		if err := Migrate156To157(src, dst, ""); err == nil || !strings.Contains(err.Error(), "session_id") {
			t.Fatalf("expected session_id mismatch error, got %v", err)
		}
	})

	// 2. Orphan chunk_meta rows with no matching chunk in legacy 156 must be rejected.
	t.Run("orphan_chunk_meta", func(t *testing.T) {
		tmp := t.TempDir()
		src := pathutil.Abs(filepath.Join(tmp, "s156.db"))
		dst := pathutil.Abs(filepath.Join(tmp, "d157.db"))
		db := openFresh156TestDB(t, src, ServerProfile)
		if _, err := db.IndexContent(IndexInput{
			SessionID: "s1", Worktree: "/repo", Agent: "claude", Kind: "file",
			Label: "a.go", Content: "package a\nfunc Alpha() {}\n",
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := db.raw.Exec(`INSERT INTO chunk_meta(source_id, ord, start_line, end_line, scope) VALUES ('ghost-src', 9, 1, 2, 'ghost')`); err != nil {
			t.Fatal(err)
		}
		_ = db.Close()
		if err := Migrate156To157(src, dst, ""); err == nil || !strings.Contains(err.Error(), "orphan chunk_meta") {
			t.Fatalf("expected orphan chunk_meta error, got %v", err)
		}
	})

	// 3. Duplicate ord differing only by SQLite storage class (integer 0 vs text '0') must be caught in precheck.
	t.Run("int_vs_text_ord_duplicate", func(t *testing.T) {
		tmp := t.TempDir()
		src := pathutil.Abs(filepath.Join(tmp, "s156.db"))
		dst := pathutil.Abs(filepath.Join(tmp, "d157.db"))
		db := openFresh156TestDB(t, src, ServerProfile)
		_, err := db.raw.Exec(
			`INSERT INTO sources(id, session_id, worktree, agent, kind, label, bytes_total, chunk_count, created_ts, created_at, accessed_ts)
			 VALUES ('sdup', 'sess-1', '/repo', 'claude', 'file', 'dup.go', 32, 2, ?, '2026-12-10T00:00:00Z', ?)`, now, now)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.raw.Exec(`INSERT INTO chunks(source_id, session_id, worktree, agent, ord, body, title) VALUES ('sdup', 'sess-1', '/repo', 'claude', 0, 'b0', 'dup'), ('sdup', 'sess-1', '/repo', 'claude', '0', 'b1', 'dup')`); err != nil {
			t.Fatal(err)
		}
		if _, err := db.raw.Exec(`INSERT INTO chunks_tri(source_id, session_id, ord, body) VALUES ('sdup', 'sess-1', 0, 'b0'), ('sdup', 'sess-1', '0', 'b1')`); err != nil {
			t.Fatal(err)
		}
		_ = db.Close()
		if err := Migrate156To157(src, dst, ""); err == nil || !strings.Contains(err.Error(), "duplicate (source_id, ord)") {
			t.Fatalf("expected duplicate (source_id, ord) precheck error, got %v", err)
		}
	})

	// 4. Existing 157 DB with stale weak WHEN(...) source_index_fts trigger must be rejected.
	t.Run("reject_stale_weak_when_trigger", func(t *testing.T) {
		tmp := t.TempDir()
		p := pathutil.Abs(filepath.Join(tmp, "weak157.db"))
		db, err := Open157(p, CreateIfMissing, ServerProfile)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.raw.Exec(`
			DROP TRIGGER source_index_fts;
			CREATE TRIGGER source_index_fts AFTER INSERT ON sources
			WHEN (SELECT count(*) FROM chunk_meta WHERE source_id = NEW.id) > 0
			BEGIN
				SELECT CASE WHEN (SELECT count(*) FROM chunk_meta WHERE source_id = NEW.id) != NEW.chunk_count
				THEN RAISE(ABORT, 'chunk count mismatch') END;
			END;
		`); err != nil {
			t.Fatal(err)
		}
		_ = db.Close()
		if _, err := Open(p, MustExist, ServerProfile); err == nil || !strings.Contains(err.Error(), "source_index_fts(strict)") {
			t.Fatalf("expected stale weak WHEN trigger rejection, got %v", err)
		}
	})

	// 5. Rollback157To156 must reject corrupted 157 DB whose sources.chunk_count disagrees with chunk_meta.
	t.Run("rollback_rejects_bad_chunk_count", func(t *testing.T) {
		tmp := t.TempDir()
		p157 := pathutil.Abs(filepath.Join(tmp, "bad157.db"))
		p156 := pathutil.Abs(filepath.Join(tmp, "out156.db"))
		db, err := Open157(p157, CreateIfMissing, ServerProfile)
		if err != nil {
			t.Fatal(err)
		}
		ref, err := db.IndexContent(IndexInput{
			SessionID: "s1", Worktree: "/repo", Agent: "claude", Kind: "file",
			Label: "a.go", Content: "package a\nfunc Beta() {}\n",
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.raw.Exec("UPDATE sources SET chunk_count = 99 WHERE id = ?", ref.SourceID); err != nil {
			t.Fatal(err)
		}
		_ = db.Close()
		if err := Rollback157To156(p157, p156); err == nil || !strings.Contains(err.Error(), "disagree with chunk_meta count") {
			t.Fatalf("expected rollback chunk_count consistency error, got %v", err)
		}
	})
}
