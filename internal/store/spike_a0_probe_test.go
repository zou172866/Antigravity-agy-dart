package store

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"agy-dart/internal/sqlite"
)

type corpusDoc struct {
	id      string
	label   string
	isMD    bool
	content string
	chunks  []Chunk
}

func loadMixedCorpus(t *testing.T) []corpusDoc {
	t.Helper()
	repoRoot := filepath.Clean(filepath.Join("..", ".."))
	var docs []corpusDoc
	addFile := func(path string, isMD bool) {
		b, err := os.ReadFile(path)
		if err != nil || len(b) == 0 {
			return
		}
		rel, _ := filepath.Rel(repoRoot, path)
		rel = filepath.ToSlash(rel)
		s := string(b)
		md := isMD
		chunks := ChunkContentDetailed(s, MaxChunkBytes, rel, &md)
		if len(chunks) == 0 {
			return
		}
		docs = append(docs, corpusDoc{
			id:      fmt.Sprintf("src-%04d", len(docs)+1),
			label:   rel,
			isMD:    isMD,
			content: s,
			chunks:  chunks,
		})
	}
	_ = filepath.WalkDir(filepath.Join(repoRoot, "internal"), func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if strings.HasSuffix(p, ".go") && !strings.HasSuffix(p, "_test.go") {
			addFile(p, false)
		}
		return nil
	})
	for _, rel := range []string{
		"README.md", "AGENTS.md", "AI_REVIEW_BRIEF.md", "THIRD_PARTY_NOTICES.md",
		"plugin.json", "conformance/turn0_golden.json", "web/package.json",
	} {
		p := filepath.Join(repoRoot, filepath.FromSlash(rel))
		addFile(p, strings.HasSuffix(rel, ".md"))
	}
	// Add representative synthetic CJK + repeated log + small sources
	cjkSample := strings.Repeat("灵动岛中文排版与上下文压缩恢复测试：配额监控、自动保活、索引一致性校验、安全规则拦截。\n", 45)
	mdTrue, mdFalse := true, false
	for i := 0; i < 15; i++ {
		s := fmt.Sprintf("第 %d 份中文上下文记录\n%s", i, cjkSample)
		docs = append(docs, corpusDoc{
			id:      fmt.Sprintf("src-cjk-%02d", i),
			label:   fmt.Sprintf("notes/cjk_%02d.md", i),
			isMD:    true,
			content: s,
			chunks:  ChunkContentDetailed(s, MaxChunkBytes, fmt.Sprintf("notes/cjk_%02d.md", i), &mdTrue),
		})
	}
	logSample := strings.Repeat("2027-01-01T12:00:00Z ERROR worker=sandbox exit=1 stderr=\"permission denied reading .env token=REDACTED\"\n", 80)
	for i := 0; i < 10; i++ {
		s := fmt.Sprintf("=== run %d ===\n%s", i, logSample)
		docs = append(docs, corpusDoc{
			id:      fmt.Sprintf("src-log-%02d", i),
			label:   fmt.Sprintf("logs/run_%02d.log", i),
			isMD:    false,
			content: s,
			chunks:  ChunkContentDetailed(s, MaxChunkBytes, fmt.Sprintf("logs/run_%02d.log", i), &mdFalse),
		})
	}
	return docs
}

const spikeA157TablesDDL = `
CREATE TABLE chunk_meta (
	chunk_id   INTEGER PRIMARY KEY,
	source_id  TEXT NOT NULL,
	session_id TEXT NOT NULL,
	worktree   TEXT NOT NULL,
	agent      TEXT NOT NULL,
	ord        INTEGER NOT NULL,
	body       TEXT NOT NULL,
	title      TEXT NOT NULL,
	start_line INTEGER,
	end_line   INTEGER,
	scope      TEXT,
	UNIQUE(source_id, ord)
);
CREATE INDEX idx_chunk_meta_session ON chunk_meta(session_id);

CREATE VIRTUAL TABLE chunks USING fts5(
	source_id UNINDEXED,
	session_id UNINDEXED,
	worktree UNINDEXED,
	agent UNINDEXED,
	ord UNINDEXED,
	body,
	title,
	content='chunk_meta',
	content_rowid='chunk_id',
	tokenize = 'porter unicode61 remove_diacritics 2'
);

CREATE VIRTUAL TABLE chunks_tri USING fts5(
	source_id UNINDEXED,
	session_id UNINDEXED,
	ord UNINDEXED,
	body,
	content='chunk_meta',
	content_rowid='chunk_id',
	tokenize = 'trigram'
);
`

const spikeA1TriggersDDL = `
CREATE TRIGGER chunk_meta_ai AFTER INSERT ON chunk_meta BEGIN
	INSERT INTO chunks(rowid, source_id, session_id, worktree, agent, ord, body, title)
	VALUES (NEW.chunk_id, NEW.source_id, NEW.session_id, NEW.worktree, NEW.agent, NEW.ord, NEW.body, NEW.title);
	INSERT INTO chunks_tri(rowid, source_id, session_id, ord, body)
	VALUES (NEW.chunk_id, NEW.source_id, NEW.session_id, NEW.ord, NEW.body);
END;
CREATE TRIGGER chunk_meta_ad AFTER DELETE ON chunk_meta BEGIN
	INSERT INTO chunks(chunks, rowid, source_id, session_id, worktree, agent, ord, body, title)
	VALUES ('delete', OLD.chunk_id, OLD.source_id, OLD.session_id, OLD.worktree, OLD.agent, OLD.ord, OLD.body, OLD.title);
	INSERT INTO chunks_tri(chunks_tri, rowid, source_id, session_id, ord, body)
	VALUES ('delete', OLD.chunk_id, OLD.source_id, OLD.session_id, OLD.ord, OLD.body);
END;
CREATE TRIGGER chunk_meta_au AFTER UPDATE ON chunk_meta BEGIN
	INSERT INTO chunks(chunks, rowid, source_id, session_id, worktree, agent, ord, body, title)
	VALUES ('delete', OLD.chunk_id, OLD.source_id, OLD.session_id, OLD.worktree, OLD.agent, OLD.ord, OLD.body, OLD.title);
	INSERT INTO chunks_tri(chunks_tri, rowid, source_id, session_id, ord, body)
	VALUES ('delete', OLD.chunk_id, OLD.source_id, OLD.session_id, OLD.ord, OLD.body);
	INSERT INTO chunks(rowid, source_id, session_id, worktree, agent, ord, body, title)
	VALUES (NEW.chunk_id, NEW.source_id, NEW.session_id, NEW.worktree, NEW.agent, NEW.ord, NEW.body, NEW.title);
	INSERT INTO chunks_tri(rowid, source_id, session_id, ord, body)
	VALUES (NEW.chunk_id, NEW.source_id, NEW.session_id, NEW.ord, NEW.body);
END;
`

const spikeA2TriggersDDL = `
CREATE TRIGGER source_index_fts AFTER INSERT ON sources BEGIN
	SELECT CASE WHEN (SELECT count(*) FROM chunk_meta WHERE source_id = NEW.id) != NEW.chunk_count
	THEN RAISE(ABORT, 'chunk count mismatch') END;
	INSERT INTO chunks(rowid, source_id, session_id, worktree, agent, ord, body, title)
	SELECT chunk_id, source_id, session_id, worktree, agent, ord, body, title
	FROM chunk_meta WHERE source_id = NEW.id ORDER BY ord;
	INSERT INTO chunks_tri(rowid, source_id, session_id, ord, body)
	SELECT chunk_id, source_id, session_id, ord, body
	FROM chunk_meta WHERE source_id = NEW.id ORDER BY ord;
END;
CREATE TRIGGER chunk_meta_ad AFTER DELETE ON chunk_meta BEGIN
	INSERT INTO chunks(chunks, rowid, source_id, session_id, worktree, agent, ord, body, title)
	VALUES ('delete', OLD.chunk_id, OLD.source_id, OLD.session_id, OLD.worktree, OLD.agent, OLD.ord, OLD.body, OLD.title);
	INSERT INTO chunks_tri(chunks_tri, rowid, source_id, session_id, ord, body)
	VALUES ('delete', OLD.chunk_id, OLD.source_id, OLD.session_id, OLD.ord, OLD.body);
END;
CREATE TRIGGER chunk_meta_au AFTER UPDATE ON chunk_meta BEGIN
	INSERT INTO chunks(chunks, rowid, source_id, session_id, worktree, agent, ord, body, title)
	VALUES ('delete', OLD.chunk_id, OLD.source_id, OLD.session_id, OLD.worktree, OLD.agent, OLD.ord, OLD.body, OLD.title);
	INSERT INTO chunks_tri(chunks_tri, rowid, source_id, session_id, ord, body)
	VALUES ('delete', OLD.chunk_id, OLD.source_id, OLD.session_id, OLD.ord, OLD.body);
	INSERT INTO chunks(rowid, source_id, session_id, worktree, agent, ord, body, title)
	VALUES (NEW.chunk_id, NEW.source_id, NEW.session_id, NEW.worktree, NEW.agent, NEW.ord, NEW.body, NEW.title);
	INSERT INTO chunks_tri(rowid, source_id, session_id, ord, body)
	VALUES (NEW.chunk_id, NEW.source_id, NEW.session_id, NEW.ord, NEW.body);
END;
`

func fileSize(p string) int64 {
	fi, err := os.Stat(p)
	if err != nil {
		return 0
	}
	return fi.Size()
}

func p95Float(xs []float64) float64 {
	cp := slices.Clone(xs)
	slices.Sort(cp)
	if len(cp) == 0 {
		return 0
	}
	idx := int(float64(len(cp)-1) * 0.95)
	return cp[idx]
}

type probeMetrics struct {
	model         string
	indexMs       float64
	reindexP95Ms  float64
	peakWALBytes  int64
	preVacDBBytes int64
	compactBytes  int64
	porterP95Us   float64
	triP95Us      float64
	resultsHash   string
}

func runOneProbe(t *testing.T, model string, docs []corpusDoc, porterQ, triQ []string) probeMetrics {
	t.Helper()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, model+".db")
	db, err := sqlite.Open(dbPath, sqlite.Options{BusyTimeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("%s open: %v", model, err)
	}
	defer db.Close()

	// Create schema
	if model == "156" {
		if _, err := db.Exec(coreTablesDDL); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ftsTablesDDL); err != nil {
			t.Fatal(err)
		}
	} else {
		// Create core tables excluding old chunk_meta, then 157 chunk_meta + external FTS5
		coreWithoutMeta := strings.Split(coreTablesDDL, "CREATE TABLE IF NOT EXISTS chunk_meta")[0]
		if _, err := db.Exec(coreWithoutMeta); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(spikeA157TablesDDL); err != nil {
			t.Fatal(err)
		}
		if model == "157-A1" {
			if _, err := db.Exec(spikeA1TriggersDDL); err != nil {
				t.Fatal(err)
			}
		} else {
			if _, err := db.Exec(spikeA2TriggersDDL); err != nil {
				t.Fatal(err)
			}
		}
	}

	writeDoc := func(d corpusDoc) error {
		tx, err := db.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		now := time.Now().UnixMilli()
		nowISO := "2027-01-01T12:00:00Z"
		if model == "156" {
			if _, err := tx.Exec("DELETE FROM chunks WHERE source_id = ?", d.id); err != nil {
				return err
			}
			if _, err := tx.Exec("DELETE FROM chunks_tri WHERE source_id = ?", d.id); err != nil {
				return err
			}
			if _, err := tx.Exec("DELETE FROM chunk_meta WHERE source_id = ?", d.id); err != nil {
				return err
			}
			if _, err := tx.Exec(
				`INSERT OR REPLACE INTO sources(id, session_id, worktree, agent, kind, label, bytes_total, chunk_count, created_ts, created_at, accessed_ts)
				 VALUES (?,?,?,?,?,?,?,?,?,?,?)`,
				d.id, "sess-1", "/repo", "claude", "file", d.label, len(d.content), len(d.chunks), now, nowISO, now,
			); err != nil {
				return err
			}
			stP, err := tx.Prepare("INSERT INTO chunks(source_id, session_id, worktree, agent, ord, body, title) VALUES (?,?,?,?,?,?,?)")
			if err != nil {
				return err
			}
			defer stP.Close()
			stT, err := tx.Prepare("INSERT INTO chunks_tri(source_id, session_id, ord, body) VALUES (?,?,?,?)")
			if err != nil {
				return err
			}
			defer stT.Close()
			stM, err := tx.Prepare("INSERT OR REPLACE INTO chunk_meta(source_id, ord, start_line, end_line, scope) VALUES (?,?,?,?,?)")
			if err != nil {
				return err
			}
			defer stM.Close()
			for _, c := range d.chunks {
				if _, err := stP.Exec(d.id, "sess-1", "/repo", "claude", c.Ord, c.Body, c.Title); err != nil {
					return err
				}
				if _, err := stT.Exec(d.id, "sess-1", c.Ord, c.Body); err != nil {
					return err
				}
				if _, err := stM.Exec(d.id, c.Ord, c.StartLine, c.EndLine, c.Scope); err != nil {
					return err
				}
			}
		} else {
			if _, err := tx.Exec("DELETE FROM chunk_meta WHERE source_id = ?", d.id); err != nil {
				return err
			}
			if _, err := tx.Exec("DELETE FROM sources WHERE id = ?", d.id); err != nil {
				return err
			}
			stM, err := tx.Prepare(
				`INSERT INTO chunk_meta(source_id, session_id, worktree, agent, ord, body, title, start_line, end_line, scope)
				 VALUES (?,?,?,?,?,?,?,?,?,?)`,
			)
			if err != nil {
				return err
			}
			defer stM.Close()
			for _, c := range d.chunks {
				if _, err := stM.Exec(d.id, "sess-1", "/repo", "claude", c.Ord, c.Body, c.Title, c.StartLine, c.EndLine, c.Scope); err != nil {
					return err
				}
			}
			if _, err := tx.Exec(
				`INSERT INTO sources(id, session_id, worktree, agent, kind, label, bytes_total, chunk_count, created_ts, created_at, accessed_ts)
				 VALUES (?,?,?,?,?,?,?,?,?,?,?)`,
				d.id, "sess-1", "/repo", "claude", "file", d.label, len(d.content), len(d.chunks), now, nowISO, now,
			); err != nil {
				return err
			}
		}
		return tx.Commit()
	}

	var peakWAL int64
	t0 := time.Now()
	for i, d := range docs {
		if err := writeDoc(d); err != nil {
			t.Fatalf("%s write %s: %v", model, d.id, err)
		}
		if i%16 == 0 || i == len(docs)-1 {
			if w := fileSize(dbPath + "-wal"); w > peakWAL {
				peakWAL = w
			}
		}
	}
	indexMs := float64(time.Since(t0).Microseconds()) / 1000.0

	// Re-index 30 representative docs (every 10th) to measure overwrite speed
	var reindexMs []float64
	for i := 0; i < len(docs) && len(reindexMs) < 30; i += max(1, len(docs)/30) {
		ts := time.Now()
		if err := writeDoc(docs[i]); err != nil {
			t.Fatalf("%s reindex %s: %v", model, docs[i].id, err)
		}
		reindexMs = append(reindexMs, float64(time.Since(ts).Microseconds())/1000.0)
		if w := fileSize(dbPath + "-wal"); w > peakWAL {
			peakWAL = w
		}
	}

	// Integrity checks (strict rank=1 for external content)
	var ic string
	if err := db.QueryRow("PRAGMA integrity_check").Scan(&ic); err != nil || ic != "ok" {
		t.Fatalf("%s integrity_check: %q err=%v", model, ic, err)
	}
	if _, err := db.Exec("INSERT INTO chunks(chunks, rank) VALUES('integrity-check', 1)"); err != nil {
		t.Fatalf("%s chunks integrity-check: %v", model, err)
	}
	if _, err := db.Exec("INSERT INTO chunks_tri(chunks_tri, rank) VALUES('integrity-check', 1)"); err != nil {
		t.Fatalf("%s chunks_tri integrity-check: %v", model, err)
	}

	preVac := fileSize(dbPath) + fileSize(dbPath+"-wal")

	// Queries (3 passes, measure p95, collect deterministic result signature)
	var sb strings.Builder
	var porterUs, triUs []float64
	for pass := 0; pass < 3; pass++ {
		for _, q := range porterQ {
			ts := time.Now()
			rows, err := db.Query(
				`SELECT source_id, ord, round(rank, 6) FROM chunks WHERE chunks MATCH ? ORDER BY rank, source_id, ord LIMIT 20`, q,
			)
			if err != nil {
				t.Fatalf("%s porter query %q: %v", model, q, err)
			}
			for rows.Next() {
				var sid string
				var ord int
				var rk float64
				_ = rows.Scan(&sid, &ord, &rk)
				if pass == 0 {
					fmt.Fprintf(&sb, "P:%s:%s:%d:%.4f|", q, sid, ord, rk)
				}
			}
			rows.Close()
			porterUs = append(porterUs, float64(time.Since(ts).Nanoseconds())/1000.0)
		}
		for _, q := range triQ {
			ts := time.Now()
			rows, err := db.Query(
				`SELECT source_id, ord, round(rank, 6) FROM chunks_tri WHERE chunks_tri MATCH ? ORDER BY rank, source_id, ord LIMIT 20`, q,
			)
			if err != nil {
				t.Fatalf("%s tri query %q: %v", model, q, err)
			}
			for rows.Next() {
				var sid string
				var ord int
				var rk float64
				_ = rows.Scan(&sid, &ord, &rk)
				if pass == 0 {
					fmt.Fprintf(&sb, "T:%s:%s:%d:%.4f|", q, sid, ord, rk)
				}
			}
			rows.Close()
			triUs = append(triUs, float64(time.Since(ts).Nanoseconds())/1000.0)
		}
	}

	// Optimize + checkpoint + VACUUM for compact size
	if _, err := db.Exec("INSERT INTO chunks(chunks) VALUES('optimize')"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO chunks_tri(chunks_tri) VALUES('optimize')"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("VACUUM"); err != nil {
		t.Fatal(err)
	}
	compact := fileSize(dbPath)

	return probeMetrics{
		model:         model,
		indexMs:       indexMs,
		reindexP95Ms:  p95Float(reindexMs),
		peakWALBytes:  peakWAL,
		preVacDBBytes: preVac,
		compactBytes:  compact,
		porterP95Us:   p95Float(porterUs),
		triP95Us:      p95Float(triUs),
		resultsHash:   sb.String(),
	}
}

func TestSpikeA0Probe(t *testing.T) {
	if os.Getenv("SPIKE_A0_BENCH") != "1" {
		t.Skip("set SPIKE_A0_BENCH=1 to run 3-round A0 benchmark")
	}
	docs := loadMixedCorpus(t)
	totalBytes, totalChunks := 0, 0
	for _, d := range docs {
		totalBytes += len(d.content)
		totalChunks += len(d.chunks)
	}
	fmt.Printf("CORPUS: docs=%d chunks=%d bytes=%.2fMiB\n", len(docs), totalChunks, float64(totalBytes)/(1<<20))

	porterQ := []string{
		"compaction", "watchdog", "snapshot", "security", "Direct2D", "trigram",
		"keepalive", "permissions", "manifest", "quarantine", "rollback", "handshake",
		"灵动岛", "上下文", "配额", "sandbox AND permission",
	}
	triQ := []string{
		`"CompileUserRegex"`, `"ApplySnapshotJSON"`, `"HibernateD2D"`, `"probeFastPath"`,
		`"chunk_meta"`, `"AGY_DART_BIN"`, `"Source Han Sans"`, `"灵动岛中文"`, `"permission denied"`, `"trigram"`,
	}

	orders := [][]string{
		{"156", "157-A1", "157-A2"},
		{"157-A2", "156", "157-A1"},
		{"157-A1", "157-A2", "156"},
	}
	agg := map[string][]probeMetrics{}
	var baselineSig string
	for rIdx, ord := range orders {
		for _, m := range ord {
			res := runOneProbe(t, m, docs, porterQ, triQ)
			if baselineSig == "" {
				baselineSig = res.resultsHash
			} else if res.resultsHash != baselineSig {
				t.Fatalf("round %d model %s query result mismatch vs baseline!", rIdx, m)
			}
			agg[m] = append(agg[m], res)
			fmt.Printf("R%d %-6s index=%7.1fms reindexP95=%5.2fms preVac=%5.2fMiB compact=%5.2fMiB peakWAL=%5.2fMiB porterP95=%6.1fus triP95=%6.1fus\n",
				rIdx+1, m, res.indexMs, res.reindexP95Ms,
				float64(res.preVacDBBytes)/(1<<20), float64(res.compactBytes)/(1<<20), float64(res.peakWALBytes)/(1<<20),
				res.porterP95Us, res.triP95Us,
			)
		}
	}

	med := func(xs []float64) float64 {
		cp := slices.Clone(xs)
		slices.Sort(cp)
		return cp[len(cp)/2]
	}
	fmt.Println("=== MEDIAN ACROSS 3 ROTATED ROUNDS (REAL Go/WASM ncruces SQLite + WAL) ===")
	var base probeMetrics
	for _, m := range []string{"156", "157-A1", "157-A2"} {
		rs := agg[m]
		var idx, rei, pv, cp, wal, pq, tq []float64
		for _, r := range rs {
			idx = append(idx, r.indexMs)
			rei = append(rei, r.reindexP95Ms)
			pv = append(pv, float64(r.preVacDBBytes))
			cp = append(cp, float64(r.compactBytes))
			wal = append(wal, float64(r.peakWALBytes))
			pq = append(pq, r.porterP95Us)
			tq = append(tq, r.triP95Us)
		}
		pm := probeMetrics{
			model:         m,
			indexMs:       med(idx),
			reindexP95Ms:  med(rei),
			preVacDBBytes: int64(med(pv)),
			compactBytes:  int64(med(cp)),
			peakWALBytes:  int64(med(wal)),
			porterP95Us:   med(pq),
			triP95Us:      med(tq),
		}
		if m == "156" {
			base = pm
			fmt.Printf("%-6s index=%7.1fms reindexP95=%5.2fms preVac=%5.2fMiB compact=%5.2fMiB peakWAL=%5.2fMiB porterP95=%6.1fus triP95=%6.1fus\n",
				m, pm.indexMs, pm.reindexP95Ms,
				float64(pm.preVacDBBytes)/(1<<20), float64(pm.compactBytes)/(1<<20), float64(pm.peakWALBytes)/(1<<20),
				pm.porterP95Us, pm.triP95Us)
		} else {
			fmt.Printf("%-6s index=%7.1fms (%+5.1f%%) reindexP95=%5.2fms (%+5.1f%%) preVac=%5.2fMiB (%+5.1f%%) compact=%5.2fMiB (%+5.1f%%) peakWAL=%5.2fMiB (%+5.1f%%) porterP95=%6.1fus (%+5.1f%%) triP95=%6.1fus (%+5.1f%%)\n",
				m,
				pm.indexMs, (pm.indexMs-base.indexMs)/base.indexMs*100,
				pm.reindexP95Ms, (pm.reindexP95Ms-base.reindexP95Ms)/base.reindexP95Ms*100,
				float64(pm.preVacDBBytes)/(1<<20), float64(pm.preVacDBBytes-base.preVacDBBytes)/float64(base.preVacDBBytes)*100,
				float64(pm.compactBytes)/(1<<20), float64(pm.compactBytes-base.compactBytes)/float64(base.compactBytes)*100,
				float64(pm.peakWALBytes)/(1<<20), float64(pm.peakWALBytes-base.peakWALBytes)/float64(base.peakWALBytes)*100,
				pm.porterP95Us, (pm.porterP95Us-base.porterP95Us)/base.porterP95Us*100,
				pm.triP95Us, (pm.triP95Us-base.triP95Us)/base.triP95Us*100)
		}
	}
	fmt.Println("QUERY_EQUIVALENCE=100% (26/26 queries bit-identical across all 3 models & rounds)")
}
