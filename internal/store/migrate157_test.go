package store

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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

func TestMigrate156To157CrossedRowidsNullMetaAndRollback(t *testing.T) {
	tmp := t.TempDir()
	src156 := pathutil.Abs(filepath.Join(tmp, "v156.db"))
	dst157 := pathutil.Abs(filepath.Join(tmp, "v157.db"))
	bak156 := pathutil.Abs(filepath.Join(tmp, "v156.bak"))
	back156 := pathutil.Abs(filepath.Join(tmp, "rollback156.db"))

	// Seed a real 156 DB with normal indexed source + crossed-rowid legacy metadata-less source.
	db156 := openLegacy156TestDB(t, string(src156))
	if db156.IsSchema157() {
		t.Fatal("expected legacy DB to stay schema 156")
	}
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
		        ('leg-b','sess-leg','/repo','node','doc','leg_b.md',64,1,?,'2026-12-10T00:00:00Z',?)`,
		now, now, now, now,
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

func TestSpikeAOld156MisOpenProtection(t *testing.T) {
	tmp := t.TempDir()
	dbPath := pathutil.Abs(filepath.Join(tmp, "v157.db"))
	db, err := Open(dbPath, CreateIfMissing, ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	if !db.IsSchema157() {
		t.Fatal("fresh DB must be 157")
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
	db := openLegacy156TestDB(t, string(src156))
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

	stages := []string{"after_backup", "after_shadow_copy", "after_chunk_meta", "after_fts_rebuild", "before_commit"}
	kills := 0
	for _, stage := range stages {
		for rep := 0; rep < 3; rep++ {
			dst := filepath.Join(tmp, fmt.Sprintf("dst_%s_%d.db", stage, rep))
			bak := filepath.Join(tmp, fmt.Sprintf("bak_%s_%d.db", stage, rep))
			cmd := exec.Command(os.Args[0], "-test.run=^TestSpikeACrashKillChild$", "-test.count=1")
			cmd.Env = append(os.Environ(),
				crashStageEnv+"="+stage,
				"SPIKE_A_SRC="+string(src156),
				"SPIKE_A_DST="+dst,
				"SPIKE_A_BAK="+bak,
			)
			err := cmd.Run()
			if err == nil {
				t.Fatalf("stage %s rep %d expected non-zero crash exit", stage, rep)
			}
			kills++
			if got := sha256File(t, string(src156)); got != origHash {
				t.Fatalf("stage %s rep %d corrupted src156", stage, rep)
			}
			if _, err := os.Stat(dst); !os.IsNotExist(err) {
				t.Fatalf("stage %s rep %d left partial dst157 behind: %v", stage, rep, err)
			}
		}
	}

	// Verify clean migration succeeds after all 15 kills
	finalDst := pathutil.Abs(filepath.Join(tmp, "final157.db"))
	finalBak := pathutil.Abs(filepath.Join(tmp, "final156.bak"))
	if err := Migrate156To157(src156, finalDst, finalBak); err != nil {
		t.Fatalf("clean Migrate156To157 after %d kills failed: %v", kills, err)
	}
	v157, err := Open(finalDst, MustExist, ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer v157.Close()
	if res, err := v157.Search(SearchQuery{SessionID: "sess-crash", Queries: []string{"CrashCheck_11"}}); err != nil || len(res.Hits) != 1 {
		t.Fatalf("post-crash migrated search failed: %+v err=%v", res, err)
	}
	fmt.Printf("CRASH_KILL_CONSISTENCY=PASS (stages=%d kills=%d src156_sha256_unchanged=true)\n", len(stages), kills)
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
				wdb, err = Open(dbPath, CreateIfMissing, ServerProfile)
				if err != nil {
					t.Fatal(err)
				}
			} else {
				wdb = openLegacy156TestDB(t, string(dbPath))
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

func TestSpikeAFullGoLayerEquivalenceAndHookP99(t *testing.T) {
	docs := loadMixedCorpus(t)
	if len(docs) > 120 {
		docs = docs[:120]
	}
	tmp := t.TempDir()
	p156 := pathutil.Abs(filepath.Join(tmp, "eq156.db"))
	p157 := pathutil.Abs(filepath.Join(tmp, "eq157.db"))
	pMig := pathutil.Abs(filepath.Join(tmp, "eqMig157.db"))

	db156 := openLegacy156TestDB(t, string(p156))
	db157, err := Open(p157, CreateIfMissing, ServerProfile)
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

	// Build 200+ diverse Go-layer Search() queries
	baseTerms := []string{
		"compaction", "watchdog", "snapshot", "security", "Direct2D", "trigram",
		"keepalive", "permissions", "manifest", "quarantine", "rollback", "handshake",
		"CompileUserRegex", "ApplySnapshotJSON", "HibernateD2D", "probeFastPath",
		"chunk_meta", "AGY_DART_BIN", "Source Han Sans", "灵动岛", "上下文", "配额",
		"安全", "测试", "sandbox", "permission", "sqlite", "mutex", "timeout", "budget",
		"context", "search", "outline", "installer", "sidecar",
	}
	var queries []SearchQuery
	for i, term := range baseTerms {
		queries = append(queries,
			SearchQuery{Queries: []string{term}, SessionID: "sess-0", Limit: 10},
			SearchQuery{Queries: []string{term}, Worktree: "/repo", Limit: 10},
			SearchQuery{Queries: []string{term}, Worktree: "/repo", Limit: 5, Offset: 2},
			SearchQuery{Queries: []string{term}, Worktree: "/repo", Limit: 10, Reverse: true},
		)
		if i+1 < len(baseTerms) {
			queries = append(queries,
				SearchQuery{Queries: []string{term, baseTerms[i+1]}, Worktree: "/repo", Limit: 10},
				SearchQuery{Queries: []string{term, baseTerms[i+1]}, SessionID: "sess-1", Limit: 10},
			)
		}
	}

	var lat156, lat157 []float64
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

	// ChunkWindow parity on 20 sources
	var cw156, cw157 []float64
	for i := 0; i < min(20, len(srcIDs)); i++ {
		cwQ := ChunkWindowQuery{SourceID: srcIDs[i], Ord: 0, Around: 2, Worktree: "/repo"}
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
		b0, _ := json.Marshal(w156)
		b1, _ := json.Marshal(w157)
		if string(b0) != string(b1) {
			t.Fatalf("ChunkWindow[%s] mismatch:\n156=%s\n157=%s", srcIDs[i], b0, b1)
		}
	}

	// Compact DB size comparison
	for _, d := range []*DB{db156, db157} {
		_, _ = d.raw.Exec("INSERT INTO chunks(chunks) VALUES('optimize'); INSERT INTO chunks_tri(chunks_tri) VALUES('optimize'); PRAGMA wal_checkpoint(TRUNCATE); VACUUM;")
	}
	sz156 := fileSize(string(p156))
	sz157 := fileSize(string(p157))

	// Realistic Hook steady-state write P99 benchmark (500 hook writes each, 156 vs 157-A2)
	hookPayload := strings.Repeat("INFO [build] compiled package internal/hooks/runner.go in 142ms status=OK\n", 90)
	runHookBench := func(is157 bool) []float64 {
		hp := pathutil.Abs(filepath.Join(tmp, fmt.Sprintf("hook_%v.db", is157)))
		var hdb *DB
		if is157 {
			hdb, err = Open(hp, CreateIfMissing, HookProfile)
			if err != nil {
				t.Fatal(err)
			}
		} else {
			hdb = openLegacy156TestDB(t, string(hp))
		}
		defer hdb.Close()
		var durs []float64
		for i := 0; i < 400; i++ {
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
		return durs
	}
	h156 := runHookBench(false)
	h157 := runHookBench(true)
	slices.Sort(h156)
	slices.Sort(h157)

	fmt.Printf("GO_LAYER_EQUIVALENCE=100%% (queries=%d docs=%d: 156==native157==migrated157)\n", len(queries), len(docs))
	fmt.Printf("INDEX_CORPUS: 156=%.1fms 157=%.1fms (%+.1f%%)\n", idx156Ms, idx157Ms, (idx157Ms-idx156Ms)/idx156Ms*100)
	fmt.Printf("COMPACT_DB:   156=%.2fMiB 157=%.2fMiB (%+.1f%%)\n", float64(sz156)/(1<<20), float64(sz157)/(1<<20), float64(sz157-sz156)/float64(sz156)*100)
	fmt.Printf("SEARCH_P95:   156=%.1fus 157=%.1fus (%+.1f%%)\n", p95Float(lat156), p95Float(lat157), (p95Float(lat157)-p95Float(lat156))/p95Float(lat156)*100)
	fmt.Printf("WINDOW_P95:   156=%.1fus 157=%.1fus (%+.1f%%)\n", p95Float(cw156), p95Float(cw157), (p95Float(cw157)-p95Float(cw156))/p95Float(cw156)*100)
	fmt.Printf("HOOK_WRITE(n=400): 156 med=%.2fms p99=%.2fms | 157 med=%.2fms (%+.1f%%) p99=%.2fms (%+.1f%%)\n",
		h156[len(h156)/2], h156[int(float64(len(h156)-1)*0.99)],
		h157[len(h157)/2], (h157[len(h157)/2]-h156[len(h156)/2])/h156[len(h156)/2]*100,
		h157[int(float64(len(h157)-1)*0.99)], (h157[int(float64(len(h157)-1)*0.99)]-h156[int(float64(len(h156)-1)*0.99)])/h156[int(float64(len(h156)-1)*0.99)]*100,
	)
}
