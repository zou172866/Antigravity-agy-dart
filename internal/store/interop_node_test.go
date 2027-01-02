package store

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agy-dart/internal/lease"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/sqlite"
)

func openLegacy156TestDB(t *testing.T, dbPath string) *DB {
	t.Helper()
	raw, err := sqlite.Open(dbPath, sqlite.Options{BusyTimeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("seed 156 sqlite.Open: %v", err)
	}
	if _, err := raw.Exec(coreTablesDDL + ftsTablesDDL + "PRAGMA user_version = 155;"); err != nil {
		_ = raw.Close()
		t.Fatalf("seed 156 schema: %v", err)
	}
	_ = raw.Close()
	db, err := Open(pathutil.Abs(dbPath), MustExist, ServerProfile)
	if err != nil {
		t.Fatalf("Go Open legacy 156: %v", err)
	}
	return db
}

func TestSQLiteSchemaV3AndNodeSqliteInterop(t *testing.T) {
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "context.db")
	sampleFile := filepath.Join(tmpDir, "hello.txt")
	if err := os.WriteFile(sampleFile, []byte("alpha\nbeta\ngamma\n"), 0o644); err != nil {
		t.Fatalf("write sampleFile: %v", err)
	}

	db := openLegacy156TestDB(t, dbPath)

	var userVersion int
	if err := db.raw.QueryRow("PRAGMA user_version").Scan(&userVersion); err != nil {
		t.Fatalf("PRAGMA user_version: %v", err)
	}
	if userVersion != 156 {
		t.Fatalf("user_version = %d, want 156", userVersion)
	}

	var journalMode string
	if err := db.raw.QueryRow("PRAGMA journal_mode").Scan(&journalMode); err != nil {
		t.Fatalf("PRAGMA journal_mode: %v", err)
	}
	if !strings.EqualFold(journalMode, "wal") {
		t.Fatalf("journal_mode = %q, want wal", journalMode)
	}

	var schemaVer string
	if err := db.raw.QueryRow("SELECT value FROM meta WHERE key = 'schema_version'").Scan(&schemaVer); err != nil {
		t.Fatalf("select schema_version: %v", err)
	}
	if schemaVer != "3" {
		t.Fatalf("meta.schema_version = %q, want 3", schemaVer)
	}

	if err := SetMeta(db.Q, KeyUIAppearance(), UIAppearance{Theme: "mocha", Palette: "macaron"}); err != nil {
		t.Fatalf("Go SetMeta ui:appearance: %v", err)
	}
	if err := SetMeta(db.Q, KeyTurnSeq("conv-go"), Timed[int64]{V: 9, Ts: time.Now().UnixMilli()}); err != nil {
		t.Fatalf("Go SetMeta conv_turn_seq:conv-go: %v", err)
	}
	if err := SetMeta(db.Q, KeyWatchdogLease("conv-go"), lease.Lease{
		V:              1,
		ConversationID: "conv-go",
		Phase:          lease.ToolRunning,
		Subphase:       "bash",
		UpdatedTs:      1700000001000,
	}); err != nil {
		t.Fatalf("Go SetMeta watchdog_lease:conv-go: %v", err)
	}
	if err := db.RecordRead(FileRead{
		SessionID: "conv-go",
		FilePath:  sampleFile,
		StartLine: 1,
		EndLine:   2,
		MtimeMs:   123456,
		FileSize:  17,
		ByteEst:   11,
	}); err != nil {
		t.Fatalf("Go RecordRead: %v", err)
	}
	if _, err := db.PutSnapshot(FileSnapshot{
		SessionID: "conv-go",
		FilePath:  pathutil.Abs(sampleFile),
		StartLine: 1,
		EndLine:   2,
		MtimeMs:   123456,
		FileSize:  17,
		Content:   "alpha\nbeta\n",
	}); err != nil {
		t.Fatalf("Go PutSnapshot: %v", err)
	}
	goIdx, err := db.IndexContent(IndexInput{
		SessionID: "conv-go",
		Worktree:  tmpDir,
		Kind:      "doc",
		Label:     "go-doc.md",
		Content:   "# Go Section\n\nGolang indexed chunk for SQLite v3 FTS5 verification.\n",
	})
	if err != nil {
		t.Fatalf("Go IndexContent: %v", err)
	}

	ui, ok, err := GetMeta(db.Q, KeyUIAppearance())
	if err != nil || !ok || ui.Theme != "mocha" || ui.Palette != "macaron" {
		t.Fatalf("Go GetMeta ui:appearance=%+v ok=%v err=%v", ui, ok, err)
	}
	// Legacy Node v1.22.x format: ui:appearance uses "themeMode", greeting lives in ui:handoff_greeting.
	if _, err := db.raw.Exec(`INSERT OR REPLACE INTO meta (key, value) VALUES ('ui:appearance', '{"themeMode":"light","palette":"classic"}')`); err != nil {
		t.Fatalf("seed legacy ui:appearance: %v", err)
	}
	if _, err := db.raw.Exec(`INSERT OR REPLACE INTO meta (key, value) VALUES ('ui:handoff_greeting', '{"mode":"custom","custom":"雅儿贝德"}')`); err != nil {
		t.Fatalf("seed legacy ui:handoff_greeting: %v", err)
	}
	loadedLegacy, okLegacy := LoadUIAppearance(db.Q)
	if !okLegacy || loadedLegacy.Theme != "light" || loadedLegacy.Palette != "classic" || !strings.Contains(loadedLegacy.HandoffGreeting, "雅儿贝德") {
		t.Fatalf("LoadUIAppearance legacy interop mismatch: %+v ok=%v", loadedLegacy, okLegacy)
	}
	if err := SetMeta(db.Q, KeyUIAppearance(), UIAppearance{Theme: "mocha", Palette: "macaron"}); err != nil {
		t.Fatalf("restore ui:appearance: %v", err)
	}
	if err := DelMeta(db.Q, KeyHandoffGreeting()); err != nil {
		t.Fatalf("cleanup ui:handoff_greeting: %v", err)
	}
	dup, err := db.FindDuplicateRead(ReadKey{
		SessionID: "conv-go", FilePath: pathutil.Abs(sampleFile), StartLine: 1, EndLine: 2, MtimeMs: 123456, FileSize: 17,
	}, DedupWindow{})
	if err != nil || dup == nil {
		t.Fatalf("Go FindDuplicateRead=%+v err=%v", dup, err)
	}
	snap, err := db.GetSnapshot(ReadKey{
		SessionID: "conv-go", FilePath: pathutil.Abs(sampleFile), StartLine: 1, EndLine: 2,
	}, 0)
	if err != nil || snap == nil || snap.Content != "alpha\nbeta\n" {
		t.Fatalf("Go GetSnapshot=%+v err=%v", snap, err)
	}
	sRes, err := db.Search(SearchQuery{
		Queries:   []string{"Golang verification"},
		SessionID: "conv-go",
		Scope:     "session",
		Limit:     5,
	})
	if err != nil || len(sRes.Hits) == 0 {
		t.Fatalf("Go Search=%+v err=%v", sRes, err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("Go Close: %v", err)
	}

	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Logf("node binary not found in PATH; skipping optional node:sqlite cross-process check")
		return
	}
	probe := exec.Command(nodeBin, "--input-type=module", "-e", "import { DatabaseSync } from 'node:sqlite'; if (!DatabaseSync) process.exit(1);")
	if err := probe.Run(); err != nil {
		t.Logf("node:sqlite unavailable (%v); skipping optional node:sqlite cross-process check", err)
		return
	}

	nodeScript := `
import assert from "node:assert/strict";
import { DatabaseSync } from "node:sqlite";

const db = new DatabaseSync(process.env.DB_PATH);
db.exec("PRAGMA busy_timeout = 5000");

const uv = db.prepare("PRAGMA user_version").get();
assert.equal(uv.user_version, 156);

const sv = db.prepare("SELECT value FROM meta WHERE key = 'schema_version'").get();
assert.equal(sv.value, "3");

const turnRow = db.prepare("SELECT value FROM meta WHERE key = 'conv_turn_seq:conv-go'").get();
assert.equal(String(JSON.parse(turnRow.value).v), "9");

const leaseRow = db.prepare("SELECT value FROM meta WHERE key = 'watchdog_lease:conv-go'").get();
assert.equal(JSON.parse(leaseRow.value).phase, "TOOL_RUNNING");

const ftsHit = db.prepare("SELECT source_id FROM chunks WHERE session_id = 'conv-go' AND chunks MATCH 'Golang'").get();
assert.equal(ftsHit.source_id, process.env.GO_SOURCE_ID);

const triHit = db.prepare("SELECT source_id FROM chunks_tri WHERE session_id = 'conv-go' AND chunks_tri MATCH 'verification'").get();
assert.equal(triHit.source_id, process.env.GO_SOURCE_ID);

const now = Date.now();
const nowIso = new Date(now).toISOString();
db.prepare("INSERT OR REPLACE INTO meta(key, value) VALUES (?, ?)").run(
  "conv_turn_seq:conv-node",
  JSON.stringify({ v: "4", ts: now })
);
db.prepare(
  "INSERT OR REPLACE INTO file_reads(session_id, file_path, start_line, end_line, mtime_ms, file_size, byte_est, read_ts) VALUES (?, ?, ?, ?, ?, ?, ?, ?)"
).run("conv-node", process.env.SAMPLE_FILE, 1, 3, 123456, 17, 17, now);

const nodeSourceId = "src-node-sqlite-interop";
db.prepare(
  "INSERT OR REPLACE INTO sources(id, session_id, worktree, agent, kind, label, bytes_total, chunk_count, created_ts, created_at, accessed_ts) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)"
).run(nodeSourceId, "conv-node", process.env.TMP_DIR, "node-sqlite", "doc", "node-doc.md", 64, 1, now, nowIso, now);

db.prepare(
  "INSERT INTO chunks(source_id, session_id, worktree, agent, ord, body, title) VALUES (?, ?, ?, ?, ?, ?, ?)"
).run(nodeSourceId, "conv-node", process.env.TMP_DIR, "node-sqlite", 0, "Bidirectional node:sqlite FTS5 interop payload.", "Node Section");

db.prepare(
  "INSERT INTO chunks_tri(source_id, session_id, ord, body) VALUES (?, ?, ?, ?)"
).run(nodeSourceId, "conv-node", 0, "Bidirectional node:sqlite FTS5 interop payload.");

const ic = db.prepare("PRAGMA integrity_check").get();
assert.equal(ic.integrity_check, "ok");
db.close();
console.log(JSON.stringify({ ok: true, sourceId: nodeSourceId, integrity: ic.integrity_check }));
`
	normSample := normalizeTrackPath(sampleFile)
	var nOut, nErr bytes.Buffer
	cmd := exec.Command(nodeBin, "--input-type=module", "-e", nodeScript)
	cmd.Env = append(os.Environ(),
		"DB_PATH="+dbPath,
		"SAMPLE_FILE="+normSample,
		"TMP_DIR="+tmpDir,
		"GO_SOURCE_ID="+goIdx.SourceID,
	)
	cmd.Stdout = &nOut
	cmd.Stderr = &nErr
	if err := cmd.Run(); err != nil {
		t.Fatalf("node:sqlite interop failed: %v\nstderr: %s\nstdout: %s", err, nErr.String(), nOut.String())
	}

	var parsed struct {
		OK        bool   `json:"ok"`
		SourceID  string `json:"sourceId"`
		Integrity string `json:"integrity"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(nOut.Bytes()), &parsed); err != nil || !parsed.OK || parsed.Integrity != "ok" {
		t.Fatalf("unexpected node:sqlite output: %s err=%v", nOut.String(), err)
	}

	db2, err := Open(pathutil.Abs(dbPath), MustExist, ServerProfile)
	if err != nil {
		t.Fatalf("Go Reopen MustExist: %v", err)
	}
	defer func() { _ = db2.Close() }()

	turnNode, ok, err := GetMeta(db2.Q, KeyTurnSeq("conv-node"))
	if err != nil || !ok || turnNode.V != 4 {
		t.Fatalf("Go read Node conv_turn_seq=%+v ok=%v err=%v", turnNode, ok, err)
	}
	dupNode, err := db2.FindDuplicateRead(ReadKey{
		SessionID: "conv-node", FilePath: pathutil.Abs(sampleFile), StartLine: 1, EndLine: 3, MtimeMs: 123456, FileSize: 17,
	}, DedupWindow{})
	if err != nil || dupNode == nil {
		t.Fatalf("Go FindDuplicateRead on Node row=%+v err=%v", dupNode, err)
	}
	nodeSearch, err := db2.Search(SearchQuery{
		Queries:   []string{"Bidirectional interop"},
		SessionID: "conv-node",
		Scope:     "session",
		Limit:     5,
	})
	if err != nil || len(nodeSearch.Hits) == 0 {
		t.Fatalf("Go Search on Node chunks=%+v err=%v", nodeSearch, err)
	}
}
