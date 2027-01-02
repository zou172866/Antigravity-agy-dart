package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"agy-dart/internal/diag"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/sqlite"
)

const (
	Schema156UserVersion     = 156
	Schema157UserVersion     = 157
	CurrentSchemaUserVersion = Schema157UserVersion
	SchemaVersion            = "3"

	// defaultFreshSchema157 controls whether brand-new empty databases opened via
	// Open() initialize on schema 157. Kept false for safe staged rollout (Stage 3);
	// callers can opt in explicitly via Open157(), while Open() and OpenReadOnly()
	// auto-detect and seamlessly serve existing schema 157 databases.
	defaultFreshSchema157 = false

	MaxChunkBytes          = 4096
	SnippetMaxBytes        = 2048
	RRFK                   = 60
	MaxSnapshotBytes       = 256 * 1024
	MaxSnapshotsPerSession = 64
	MaxOutlineCacheEntries = 512
	MaxOutlineJSONBytes    = 128 * 1024
	DefaultFileReadMaxAge  = 24 * 60 * 60 * 1000
	DefaultCutoffBytes     = 46080
	GhostRecallWindowMs    = 10 * 60 * 1000
)

type Presence uint8

const (
	MustExist Presence = iota
	CreateIfMissing
)

type Profile uint8

const (
	HookProfile Profile = iota
	ServerProfile
)

func (p Profile) busyTimeout() time.Duration {
	if p == HookProfile {
		return 200 * time.Millisecond
	}
	return 5000 * time.Millisecond
}

var ErrNoDB = errors.New("context.db does not exist")

// Open opens context.db with the requested Presence and Profile.
// MustExist checks os.Stat before touching SQLite so hook fast-paths preserve the 0-SQLite invariant.
// Existing schema 157 databases are auto-detected and opened with isV157=true.
func Open(path pathutil.Abs, p Presence, prof Profile) (*DB, error) {
	return openWithFreshSchema(path, p, prof, defaultFreshSchema157)
}

// Open157 opens context.db and initializes a brand-new empty database on schema 157
// (external-content FTS5 backed by chunk_meta and A2 batch triggers). Existing
// schema 156 databases are never implicitly mutated to 157 in place.
func Open157(path pathutil.Abs, p Presence, prof Profile) (*DB, error) {
	return openWithFreshSchema(path, p, prof, true)
}

func openWithFreshSchema(path pathutil.Abs, p Presence, prof Profile, fresh157 bool) (*DB, error) {
	if path == "" {
		return nil, errors.New("store: empty db path")
	}
	rawPath := string(path)
	if p == MustExist {
		if _, err := os.Stat(rawPath); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil, ErrNoDB
			}
			return nil, fmt.Errorf("store: stat %q: %w", rawPath, err)
		}
	}

	sqlDB, err := sqlite.Open(rawPath, sqlite.Options{
		BusyTimeout: prof.busyTimeout(),
	})
	if err != nil {
		return nil, fmt.Errorf("store: open %q: %w", rawPath, err)
	}

	d := &DB{
		Q: Q{
			qe:   sqlDB,
			path: rawPath,
			diag: diag.FromEnv(),
		},
		raw:  sqlDB,
		prof: prof,
	}

	if err := d.ensureSchemaWithFresh(fresh157); err != nil {
		_ = sqlDB.Close()
		return nil, err
	}
	return d, nil
}

// OpenReadOnly opens an existing context.db strictly read-only (?mode=ro and
// PRAGMA query_only = ON) without running ensureSchema() or mutating journal
// mode, schema version, or cache rows. Returns ErrNoDB if the file does not exist.
func OpenReadOnly(path pathutil.Abs, prof Profile) (*DB, error) {
	if path == "" {
		return nil, errors.New("store: empty db path")
	}
	rawPath := string(path)
	if _, err := os.Stat(rawPath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, ErrNoDB
		}
		return nil, fmt.Errorf("store: stat %q: %w", rawPath, err)
	}

	sqlDB, err := sqlite.Open(rawPath, sqlite.Options{
		ReadOnly:    true,
		BusyTimeout: prof.busyTimeout(),
	})
	if err != nil {
		return nil, fmt.Errorf("store: open readonly %q: %w", rawPath, err)
	}

	is157, _, err := detectSchema157(sqlDB)
	if err != nil {
		_ = sqlDB.Close()
		return nil, err
	}

	return &DB{
		Q: Q{
			qe:     sqlDB,
			path:   rawPath,
			diag:   diag.FromEnv(),
			isV157: is157,
		},
		raw:  sqlDB,
		prof: prof,
	}, nil
}

var errNotEmptyFor157 = errors.New("store: cannot initialize schema 157 on non-empty database")

type schemaMasterInfo struct {
	tables   map[string]string
	triggers map[string]string
}

func inspectSchemaMaster(qe queryExecer) (schemaMasterInfo, error) {
	rows, err := qe.Query(`
		SELECT type, name, COALESCE(sql, '')
		FROM sqlite_master
		WHERE type IN ('table', 'trigger')
	`)
	if err != nil {
		return schemaMasterInfo{}, fmt.Errorf("store: inspect sqlite_master: %w", err)
	}
	defer rows.Close()

	info := schemaMasterInfo{
		tables:   make(map[string]string),
		triggers: make(map[string]string),
	}
	for rows.Next() {
		var typ, name, ddl string
		if err := rows.Scan(&typ, &name, &ddl); err != nil {
			return schemaMasterInfo{}, fmt.Errorf("store: scan sqlite_master: %w", err)
		}
		switch typ {
		case "table":
			info.tables[name] = ddl
		case "trigger":
			info.triggers[name] = ddl
		}
	}
	if err := rows.Err(); err != nil {
		return schemaMasterInfo{}, fmt.Errorf("store: iterate sqlite_master: %w", err)
	}
	return info, nil
}

func compactLowerSQL(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' {
			continue
		}
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		b.WriteByte(c)
	}
	return b.String()
}

func hasExternalChunkMetaContent(tableSQL string) bool {
	if tableSQL == "" {
		return false
	}
	compact := compactLowerSQL(tableSQL)
	return strings.Contains(compact, "content='chunk_meta'") ||
		strings.Contains(compact, `content="chunk_meta"`) ||
		strings.Contains(compact, "content=chunk_meta,") ||
		strings.Contains(compact, "content=chunk_meta)")
}

func hasExternalChunkMetaRowID(tableSQL string) bool {
	if tableSQL == "" {
		return false
	}
	compact := compactLowerSQL(tableSQL)
	return strings.Contains(compact, "content_rowid='chunk_id'") ||
		strings.Contains(compact, `content_rowid="chunk_id"`) ||
		strings.Contains(compact, "content_rowid=chunk_id,") ||
		strings.Contains(compact, "content_rowid=chunk_id)")
}

func hasChunkMeta157Columns(tableSQL string) bool {
	return containsAllLower(tableSQL, "chunk_id", "body")
}

func containsAllLower(s string, subs ...string) bool {
	if s == "" {
		return false
	}
	low := strings.ToLower(s)
	for _, sub := range subs {
		if !strings.Contains(low, sub) {
			return false
		}
	}
	return true
}

func hasCoreNonFTSTables(tables map[string]string) bool {
	for _, name := range []string{"meta", "repo_cache", "session_checkpoints", "outline_cache"} {
		if _, ok := tables[name]; !ok {
			return false
		}
	}
	if !containsAllLower(tables["events"], "execution_receipt", "source_id", "claim_fingerprint", "claimed_conv", "output_bytes") {
		return false
	}
	if !containsAllLower(tables["sources"], "content_hash", "origin_session_id") {
		return false
	}
	if !containsAllLower(tables["file_reads"], "ctime_ms", "ino", "read_step", "read_turn_seq", "read_context_tokens") {
		return false
	}
	if !containsAllLower(tables["file_snapshots"], "full_read_ts", "full_read_seq", "ino", "read_step") {
		return false
	}
	if !containsAllLower(tables["ghost_interceptions"], "recall_closed") {
		return false
	}
	return true
}

func missingSchema157Parts(info schemaMasterInfo) []string {
	var missing []string
	chunksSQL := info.tables["chunks"]
	if !hasExternalChunkMetaContent(chunksSQL) || !hasExternalChunkMetaRowID(chunksSQL) {
		missing = append(missing, "chunks(content='chunk_meta',content_rowid='chunk_id')")
	}
	chunksTriSQL := info.tables["chunks_tri"]
	if !hasExternalChunkMetaContent(chunksTriSQL) || !hasExternalChunkMetaRowID(chunksTriSQL) {
		missing = append(missing, "chunks_tri(content='chunk_meta',content_rowid='chunk_id')")
	}
	if !hasChunkMeta157Columns(info.tables["chunk_meta"]) {
		missing = append(missing, "chunk_meta(chunk_id,body)")
	}
	for _, trig := range []string{"source_index_fts", "chunk_meta_ad", "chunk_meta_au", "v157_guard"} {
		trigSQL, ok := info.triggers[trig]
		if !ok {
			missing = append(missing, "trigger:"+trig)
			continue
		}
		if trig == "source_index_fts" {
			compact := compactLowerSQL(trigSQL)
			header, body, hasBegin := strings.Cut(compact, "begin")
			if !hasBegin || strings.Contains(header, "when") || !strings.Contains(body, "raise(abort") {
				missing = append(missing, "trigger:source_index_fts(strict)")
			}
		}
	}
	return missing
}

func unexpectedSchema157Parts(info schemaMasterInfo) []string {
	var found []string
	if hasExternalChunkMetaContent(info.tables["chunks"]) {
		found = append(found, "chunks(content='chunk_meta')")
	}
	if hasExternalChunkMetaContent(info.tables["chunks_tri"]) {
		found = append(found, "chunks_tri(content='chunk_meta')")
	}
	if hasChunkMeta157Columns(info.tables["chunk_meta"]) {
		found = append(found, "chunk_meta(chunk_id,body)")
	}
	if _, ok := info.triggers["v157_guard"]; ok {
		found = append(found, "trigger:v157_guard")
	}
	return found
}

// detectSchema157 inspects PRAGMA user_version and sqlite_master without writing.
// It validates future versions and structural contradictions for both v157 and pre-v157 DBs.
func detectSchema157(qe queryExecer) (is157 bool, uv int, err error) {
	if err := qe.QueryRow("PRAGMA user_version").Scan(&uv); err != nil {
		return false, 0, fmt.Errorf("store: read user_version: %w", err)
	}
	if uv > Schema157UserVersion {
		return false, uv, fmt.Errorf("store: unsupported future schema user_version %d > %d", uv, Schema157UserVersion)
	}

	info, err := inspectSchemaMaster(qe)
	if err != nil {
		return false, uv, err
	}

	if uv == Schema157UserVersion {
		if missing := missingSchema157Parts(info); len(missing) > 0 {
			return false, uv, fmt.Errorf("store: schema contradiction: user_version=%d missing v157 structure: %s", uv, strings.Join(missing, ", "))
		}
		return true, uv, nil
	}

	if found := unexpectedSchema157Parts(info); len(found) > 0 {
		return false, uv, fmt.Errorf("store: schema contradiction: user_version=%d < %d has v157 structure: %s", uv, Schema157UserVersion, strings.Join(found, ", "))
	}
	return false, uv, nil
}

func isBrandNewEmptyDB(qe queryExecer, uv int) (bool, error) {
	if uv != 0 {
		return false, nil
	}
	var cnt int
	if err := qe.QueryRow(`
		SELECT COUNT(*) FROM sqlite_master
		WHERE type = 'table' AND name NOT LIKE 'sqlite_%'
	`).Scan(&cnt); err != nil {
		return false, fmt.Errorf("store: inspect empty schema: %w", err)
	}
	return cnt == 0, nil
}

func (db *DB) ensureSchema() error {
	return db.ensureSchemaWithFresh(defaultFreshSchema157)
}

func (db *DB) ensureSchemaWithFresh(fresh157 bool) error {
	var uv int
	if err := db.raw.QueryRow("PRAGMA user_version").Scan(&uv); err == nil {
		if uv == Schema157UserVersion && db.probeFastPath157WithUV(uv) {
			db.isV157 = true
			return nil
		}
		if uv == Schema156UserVersion && db.probeFastPath156WithUV(uv) {
			db.isV157 = false
			return nil
		}
	}

	is157, uv, err := detectSchema157(db.raw)
	if err != nil {
		return err
	}
	if is157 {
		if err := db.ensureCoreNonFTSSchema(); err != nil {
			return err
		}
		db.isV157 = true
		return nil
	}

	empty, err := isBrandNewEmptyDB(db.raw, uv)
	if err != nil {
		return err
	}
	if empty && fresh157 {
		err := db.ensureSchema157()
		if err == nil {
			return nil
		}
		if !errors.Is(err, errNotEmptyFor157) {
			return err
		}
		// Another opener initialized a legacy schema concurrently; re-validate
		// and continue on the 156 path without mutating it to 157.
		is157, _, err = detectSchema157(db.raw)
		if err != nil {
			return err
		}
		if is157 {
			db.isV157 = true
			return nil
		}
	}

	if err := db.ensureSchema156(); err != nil {
		return err
	}
	db.isV157 = false
	return nil
}

// ensureSchema157 atomically initializes a brand-new empty database with schema 157
// (A2 external-content FTS5 backed by chunk_meta, per-source batch trigger, and v157_guard).
// It refuses to mutate non-empty pre-157 databases.
func (db *DB) ensureSchema157() error {
	err := db.Update(context.Background(), func(tx *Tx) error {
		is157, uv, err := detectSchema157(tx.qe)
		if err != nil {
			return err
		}
		if is157 {
			return nil
		}
		empty, err := isBrandNewEmptyDB(tx.qe, uv)
		if err != nil {
			return err
		}
		if !empty {
			return fmt.Errorf("%w (user_version=%d)", errNotEmptyFor157, uv)
		}

		if _, err := tx.qe.Exec(baseCoreTablesDDL); err != nil {
			return fmt.Errorf("store: create v157 core tables: %w", err)
		}
		if _, err := tx.qe.Exec(coreExtraIndexesDDL); err != nil {
			return fmt.Errorf("store: create v157 core indexes: %w", err)
		}
		if _, err := tx.qe.Exec(chunkMeta157DDL); err != nil {
			return fmt.Errorf("store: create v157 chunk_meta: %w", err)
		}
		if _, err := tx.qe.Exec(ftsTables157DDL); err != nil {
			return fmt.Errorf("store: create v157 fts tables: %w", err)
		}
		if _, err := tx.qe.Exec(triggers157DDL); err != nil {
			return fmt.Errorf("store: create v157 triggers: %w", err)
		}
		if _, err := tx.qe.Exec(`
			INSERT INTO meta(key, value) VALUES ('schema_version', '3')
			ON CONFLICT(key) DO UPDATE SET value = excluded.value;
		`); err != nil {
			return fmt.Errorf("store: set v157 schema_version: %w", err)
		}
		if _, err := tx.qe.Exec(v157GuardTriggerDDL); err != nil {
			return fmt.Errorf("store: install v157_guard: %w", err)
		}
		if _, err := tx.qe.Exec("PRAGMA user_version = 157;"); err != nil {
			return fmt.Errorf("store: set v157 user_version: %w", err)
		}
		return nil
	})
	if err != nil {
		return err
	}
	db.isV157 = true
	return nil
}

func (db *DB) ensureCoreNonFTSSchema() error {
	return db.retryBusy(func() error {
		if _, err := db.raw.Exec(baseCoreTablesDDL); err != nil {
			return fmt.Errorf("store: create core tables: %w", err)
		}
		if err := ensureCoreColumnsAndIndexes(db.raw); err != nil {
			return err
		}
		if _, err := db.raw.Exec("CREATE INDEX IF NOT EXISTS idx_chunk_meta_session ON chunk_meta(session_id);"); err != nil {
			return fmt.Errorf("store: chunk_meta session index: %w", err)
		}
		return nil
	})
}

func (db *DB) ensureSchema156() error {
	return db.retryBusy(func() error {
		if _, err := db.raw.Exec(coreTablesDDL); err != nil {
			return fmt.Errorf("store: create core tables: %w", err)
		}

		if err := ensureCoreColumnsAndIndexes(db.raw); err != nil {
			return err
		}

		if _, err := db.raw.Exec(ftsTablesDDL); err != nil {
			return fmt.Errorf("store: create fts tables: %w", err)
		}

		if _, err := db.raw.Exec(`
			INSERT INTO meta(key, value) VALUES ('schema_version', '3')
			ON CONFLICT(key) DO UPDATE SET value = excluded.value;
			DELETE FROM outline_cache WHERE symbols_json = '[]';
			PRAGMA user_version = 156;
		`); err != nil {
			return fmt.Errorf("store: finalize schema_version: %w", err)
		}
		return nil
	})
}

func ensureCoreColumnsAndIndexes(qe queryExecer) error {
	if err := ensureColumns(qe, "sources", []colUpgrade{
		{name: "content_hash", sql: "ALTER TABLE sources ADD COLUMN content_hash TEXT;"},
		{name: "origin_session_id", sql: "ALTER TABLE sources ADD COLUMN origin_session_id TEXT;"},
	}); err != nil {
		return err
	}
	if _, err := qe.Exec(`
		CREATE INDEX IF NOT EXISTS idx_sources_session_hash ON sources(session_id, content_hash);
		CREATE INDEX IF NOT EXISTS idx_sources_origin_session ON sources(origin_session_id) WHERE origin_session_id IS NOT NULL;
	`); err != nil {
		return fmt.Errorf("store: sources indexes: %w", err)
	}

	if err := ensureColumns(qe, "events", []colUpgrade{
		{name: "output_bytes", sql: "ALTER TABLE events ADD COLUMN output_bytes INTEGER;"},
		{name: "execution_receipt", sql: "ALTER TABLE events ADD COLUMN execution_receipt TEXT;"},
		{name: "source_id", sql: "ALTER TABLE events ADD COLUMN source_id TEXT;"},
		{name: "claim_fingerprint", sql: "ALTER TABLE events ADD COLUMN claim_fingerprint TEXT;"},
		{name: "claimed_conv", sql: "ALTER TABLE events ADD COLUMN claimed_conv TEXT;"},
	}); err != nil {
		return err
	}
	if _, err := qe.Exec(`
		CREATE UNIQUE INDEX IF NOT EXISTS idx_events_receipt ON events(execution_receipt) WHERE execution_receipt IS NOT NULL;
		CREATE INDEX IF NOT EXISTS idx_events_claim_fp ON events(claim_fingerprint) WHERE claim_fingerprint IS NOT NULL;
	`); err != nil {
		return fmt.Errorf("store: events indexes: %w", err)
	}

	if err := ensureColumns(qe, "file_reads", []colUpgrade{
		{name: "ctime_ms", sql: "ALTER TABLE file_reads ADD COLUMN ctime_ms REAL;"},
		{name: "ino", sql: "ALTER TABLE file_reads ADD COLUMN ino TEXT;"},
		{name: "read_step", sql: "ALTER TABLE file_reads ADD COLUMN read_step INTEGER;"},
		{name: "read_turn_seq", sql: "ALTER TABLE file_reads ADD COLUMN read_turn_seq INTEGER;"},
		{name: "read_context_tokens", sql: "ALTER TABLE file_reads ADD COLUMN read_context_tokens INTEGER;"},
	}); err != nil {
		return err
	}

	if err := ensureColumns(qe, "file_snapshots", []colUpgrade{
		{name: "full_read_ts", sql: "ALTER TABLE file_snapshots ADD COLUMN full_read_ts INTEGER NOT NULL DEFAULT 0;"},
		{name: "full_read_seq", sql: "ALTER TABLE file_snapshots ADD COLUMN full_read_seq INTEGER NOT NULL DEFAULT 0;"},
		{name: "ino", sql: "ALTER TABLE file_snapshots ADD COLUMN ino TEXT;"},
		{name: "read_step", sql: "ALTER TABLE file_snapshots ADD COLUMN read_step INTEGER;"},
	}); err != nil {
		return err
	}

	if err := ensureColumns(qe, "ghost_interceptions", []colUpgrade{
		{name: "recall_closed", sql: "ALTER TABLE ghost_interceptions ADD COLUMN recall_closed INTEGER NOT NULL DEFAULT 0;"},
	}); err != nil {
		return err
	}
	return nil
}

func (db *DB) probeFastPath() bool {
	var uv int
	if err := db.raw.QueryRow("PRAGMA user_version").Scan(&uv); err != nil {
		return false
	}
	if uv == Schema157UserVersion {
		return db.probeFastPath157WithUV(uv)
	}
	if uv == Schema156UserVersion {
		return db.probeFastPath156WithUV(uv)
	}
	return false
}

func (db *DB) probeFastPath157() bool {
	var uv int
	if err := db.raw.QueryRow("PRAGMA user_version").Scan(&uv); err != nil || uv != Schema157UserVersion {
		return false
	}
	return db.probeFastPath157WithUV(uv)
}

func (db *DB) probeFastPath157WithUV(uv int) bool {
	if uv != Schema157UserVersion {
		return false
	}
	info, err := inspectSchemaMaster(db.raw)
	if err != nil {
		return false
	}
	return hasCoreNonFTSTables(info.tables) && len(missingSchema157Parts(info)) == 0
}

func (db *DB) probeFastPath156() bool {
	var uv int
	if err := db.raw.QueryRow("PRAGMA user_version").Scan(&uv); err != nil || uv != Schema156UserVersion {
		return false
	}
	return db.probeFastPath156WithUV(uv)
}

func (db *DB) probeFastPath156WithUV(uv int) bool {
	if uv != Schema156UserVersion {
		return false
	}
	info, err := inspectSchemaMaster(db.raw)
	if err != nil {
		return false
	}
	if !hasCoreNonFTSTables(info.tables) {
		return false
	}
	_, hasCM := info.tables["chunk_meta"]
	_, hasChunks := info.tables["chunks"]
	_, hasTri := info.tables["chunks_tri"]
	return hasCM && hasChunks && hasTri && len(unexpectedSchema157Parts(info)) == 0
}

type colUpgrade struct {
	name string
	sql  string
}

func ensureColumns(qe queryExecer, table string, cols []colUpgrade) error {
	rows, err := qe.Query(fmt.Sprintf("PRAGMA table_info(%s)", table))
	if err != nil {
		return fmt.Errorf("store: table_info(%s): %w", table, err)
	}
	existing := make(map[string]bool)
	for rows.Next() {
		var cid int
		var name, colType string
		var notnull int
		var dflt sql.NullString
		var pk int
		if err := rows.Scan(&cid, &name, &colType, &notnull, &dflt, &pk); err != nil {
			_ = rows.Close()
			return fmt.Errorf("store: scan table_info(%s): %w", table, err)
		}
		existing[name] = true
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	_ = rows.Close()

	for _, c := range cols {
		if existing[c.name] {
			continue
		}
		if _, err := qe.Exec(c.sql); err != nil {
			if !strings.Contains(strings.ToLower(err.Error()), "duplicate column name") {
				return fmt.Errorf("store: alter %s add %s: %w", table, c.name, err)
			}
		}
	}
	return nil
}

const baseCoreTablesDDL = `
CREATE TABLE IF NOT EXISTS meta (
	key TEXT PRIMARY KEY,
	value TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS sources (
	id TEXT PRIMARY KEY,
	session_id TEXT NOT NULL,
	worktree TEXT NOT NULL,
	agent TEXT NOT NULL,
	kind TEXT NOT NULL,
	label TEXT NOT NULL,
	bytes_total INTEGER NOT NULL DEFAULT 0,
	chunk_count INTEGER NOT NULL DEFAULT 0,
	created_ts INTEGER NOT NULL,
	created_at TEXT NOT NULL,
	accessed_ts INTEGER NOT NULL,
	content_hash TEXT,
	origin_session_id TEXT
);

CREATE INDEX IF NOT EXISTS idx_sources_session ON sources(session_id);
CREATE INDEX IF NOT EXISTS idx_sources_worktree ON sources(worktree);

CREATE TABLE IF NOT EXISTS events (
	seq INTEGER PRIMARY KEY AUTOINCREMENT,
	session_id TEXT NOT NULL,
	worktree TEXT NOT NULL,
	agent TEXT NOT NULL,
	kind TEXT NOT NULL,
	tool TEXT,
	key TEXT,
	path TEXT,
	ok INTEGER NOT NULL DEFAULT 1,
	exit_code INTEGER,
	bytes INTEGER NOT NULL DEFAULT 0,
	body TEXT,
	turn INTEGER NOT NULL DEFAULT 0,
	sandbox_bytes INTEGER NOT NULL DEFAULT 0,
	returned_bytes INTEGER NOT NULL DEFAULT 0,
	output_bytes INTEGER,
	execution_receipt TEXT,
	source_id TEXT,
	claim_fingerprint TEXT,
	claimed_conv TEXT,
	created_at TEXT NOT NULL,
	accessed_at TEXT
);

CREATE INDEX IF NOT EXISTS idx_events_session ON events(session_id);
CREATE INDEX IF NOT EXISTS idx_events_turn ON events(session_id, turn);
CREATE INDEX IF NOT EXISTS idx_events_tool_sandbox ON events(tool, sandbox_bytes);

CREATE TABLE IF NOT EXISTS file_reads (
	session_id TEXT NOT NULL,
	file_path TEXT NOT NULL,
	start_line INTEGER NOT NULL,
	end_line INTEGER NOT NULL,
	mtime_ms REAL NOT NULL,
	file_size INTEGER NOT NULL,
	ctime_ms REAL,
	ino TEXT,
	byte_est INTEGER NOT NULL DEFAULT 0,
	read_ts INTEGER NOT NULL,
	bypass_armed INTEGER NOT NULL DEFAULT 0,
	read_step INTEGER,
	read_turn_seq INTEGER,
	read_context_tokens INTEGER,
	PRIMARY KEY (session_id, file_path, start_line, end_line)
);

CREATE INDEX IF NOT EXISTS idx_file_reads_session_path ON file_reads(session_id, file_path);

CREATE TABLE IF NOT EXISTS file_snapshots (
	session_id TEXT NOT NULL,
	file_path TEXT NOT NULL,
	start_line INTEGER NOT NULL,
	end_line INTEGER NOT NULL,
	sha256 TEXT NOT NULL,
	mtime_ms REAL NOT NULL,
	file_size INTEGER NOT NULL,
	ino TEXT,
	raw_bytes INTEGER NOT NULL DEFAULT 0,
	content_gz BLOB NOT NULL,
	updated_ts INTEGER NOT NULL,
	bypass_armed INTEGER NOT NULL DEFAULT 0,
	full_read_ts INTEGER NOT NULL DEFAULT 0,
	full_read_seq INTEGER NOT NULL DEFAULT 0,
	read_step INTEGER,
	PRIMARY KEY (session_id, file_path, start_line, end_line)
);

CREATE INDEX IF NOT EXISTS idx_file_snapshots_session_path ON file_snapshots(session_id, file_path);

CREATE TABLE IF NOT EXISTS repo_cache (
	workspace_dir TEXT NOT NULL,
	head_sha TEXT NOT NULL,
	kind TEXT NOT NULL,
	payload TEXT NOT NULL,
	updated_ts INTEGER NOT NULL,
	PRIMARY KEY (workspace_dir, head_sha, kind)
);

CREATE TABLE IF NOT EXISTS ghost_interceptions (
	session_id TEXT NOT NULL,
	file_path TEXT NOT NULL,
	file_size INTEGER NOT NULL DEFAULT 0,
	cutoff_bytes INTEGER NOT NULL DEFAULT 46080,
	blocked_ts INTEGER NOT NULL,
	recall_reads INTEGER NOT NULL DEFAULT 0,
	recall_bytes INTEGER NOT NULL DEFAULT 0,
	recall_closed INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (session_id, file_path)
);

CREATE INDEX IF NOT EXISTS idx_ghost_session ON ghost_interceptions(session_id);

CREATE TABLE IF NOT EXISTS session_checkpoints (
	session_id TEXT PRIMARY KEY,
	worktree TEXT NOT NULL DEFAULT '',
	modified_files_json TEXT NOT NULL DEFAULT '[]',
	last_test_json TEXT,
	last_build_json TEXT,
	updated_ts INTEGER NOT NULL,
	updated_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_checkpoints_updated ON session_checkpoints(updated_ts);

CREATE TABLE IF NOT EXISTS outline_cache (
	file_path TEXT PRIMARY KEY,
	mtime_ms REAL NOT NULL,
	file_size INTEGER NOT NULL,
	line_count INTEGER NOT NULL,
	symbols_json TEXT NOT NULL,
	updated_ts INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_outline_cache_updated ON outline_cache(updated_ts);
`

const coreExtraIndexesDDL = `
CREATE INDEX IF NOT EXISTS idx_sources_session_hash ON sources(session_id, content_hash);
CREATE INDEX IF NOT EXISTS idx_sources_origin_session ON sources(origin_session_id) WHERE origin_session_id IS NOT NULL;
CREATE UNIQUE INDEX IF NOT EXISTS idx_events_receipt ON events(execution_receipt) WHERE execution_receipt IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_events_claim_fp ON events(claim_fingerprint) WHERE claim_fingerprint IS NOT NULL;
`

const chunkMeta156DDL = `
CREATE TABLE IF NOT EXISTS chunk_meta (
	source_id TEXT NOT NULL,
	ord INTEGER NOT NULL,
	start_line INTEGER NOT NULL DEFAULT 1,
	end_line INTEGER NOT NULL DEFAULT 1,
	scope TEXT NOT NULL DEFAULT '',
	PRIMARY KEY (source_id, ord)
);
`

const coreTablesDDL = baseCoreTablesDDL + chunkMeta156DDL

const chunkMeta157DDL = `
CREATE TABLE IF NOT EXISTS chunk_meta (
	chunk_id INTEGER PRIMARY KEY,
	source_id TEXT NOT NULL,
	session_id TEXT NOT NULL,
	worktree TEXT NOT NULL,
	agent TEXT NOT NULL,
	ord INTEGER NOT NULL,
	body TEXT NOT NULL,
	title TEXT NOT NULL,
	start_line INTEGER,
	end_line INTEGER,
	scope TEXT,
	UNIQUE(source_id, ord)
);

CREATE INDEX IF NOT EXISTS idx_chunk_meta_session ON chunk_meta(session_id);
`

const ftsTablesDDL = `
CREATE VIRTUAL TABLE IF NOT EXISTS chunks USING fts5(
	source_id UNINDEXED,
	session_id UNINDEXED,
	worktree UNINDEXED,
	agent UNINDEXED,
	ord UNINDEXED,
	body,
	title,
	tokenize = 'porter unicode61 remove_diacritics 2'
);

CREATE VIRTUAL TABLE IF NOT EXISTS chunks_tri USING fts5(
	source_id UNINDEXED,
	session_id UNINDEXED,
	ord UNINDEXED,
	body,
	tokenize = 'trigram'
);
`

const ftsTables157DDL = `
CREATE VIRTUAL TABLE IF NOT EXISTS chunks USING fts5(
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

CREATE VIRTUAL TABLE IF NOT EXISTS chunks_tri USING fts5(
	source_id UNINDEXED,
	session_id UNINDEXED,
	ord UNINDEXED,
	body,
	content='chunk_meta',
	content_rowid='chunk_id',
	tokenize = 'trigram'
);
`

const triggers157DDL = `
CREATE TRIGGER IF NOT EXISTS source_index_fts AFTER INSERT ON sources BEGIN
	SELECT CASE WHEN (SELECT count(*) FROM chunk_meta WHERE source_id = NEW.id) != NEW.chunk_count
	THEN RAISE(ABORT, 'chunk count mismatch') END;
	INSERT INTO chunks(rowid, source_id, session_id, worktree, agent, ord, body, title)
	SELECT chunk_id, source_id, session_id, worktree, agent, ord, body, title
	FROM chunk_meta WHERE source_id = NEW.id ORDER BY ord;
	INSERT INTO chunks_tri(rowid, source_id, session_id, ord, body)
	SELECT chunk_id, source_id, session_id, ord, body
	FROM chunk_meta WHERE source_id = NEW.id ORDER BY ord;
END;

CREATE TRIGGER IF NOT EXISTS chunk_meta_ad AFTER DELETE ON chunk_meta BEGIN
	INSERT INTO chunks(chunks, rowid, source_id, session_id, worktree, agent, ord, body, title)
	VALUES ('delete', OLD.chunk_id, OLD.source_id, OLD.session_id, OLD.worktree, OLD.agent, OLD.ord, OLD.body, OLD.title);
	INSERT INTO chunks_tri(chunks_tri, rowid, source_id, session_id, ord, body)
	VALUES ('delete', OLD.chunk_id, OLD.source_id, OLD.session_id, OLD.ord, OLD.body);
END;

CREATE TRIGGER IF NOT EXISTS chunk_meta_au AFTER UPDATE ON chunk_meta BEGIN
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

const v157GuardTriggerDDL = `
CREATE TRIGGER IF NOT EXISTS v157_guard BEFORE INSERT ON meta WHEN NEW.key = 'schema_version' BEGIN
	SELECT RAISE(ABORT, 'v157 writer required');
END;
`
