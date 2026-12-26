package store

import (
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
	CurrentSchemaUserVersion = 156
	SchemaVersion            = "3"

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
func Open(path pathutil.Abs, p Presence, prof Profile) (*DB, error) {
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

	if err := d.ensureSchema(); err != nil {
		_ = sqlDB.Close()
		return nil, err
	}
	return d, nil
}

func (db *DB) ensureSchema() error {
	if db.probeFastPath() {
		return nil
	}

	return db.retryBusy(func() error {
		if _, err := db.raw.Exec(coreTablesDDL); err != nil {
			return fmt.Errorf("store: create core tables: %w", err)
		}

		if err := ensureColumns(db.raw, "sources", []colUpgrade{
			{name: "content_hash", sql: "ALTER TABLE sources ADD COLUMN content_hash TEXT;"},
			{name: "origin_session_id", sql: "ALTER TABLE sources ADD COLUMN origin_session_id TEXT;"},
		}); err != nil {
			return err
		}
		if _, err := db.raw.Exec(`
			CREATE INDEX IF NOT EXISTS idx_sources_session_hash ON sources(session_id, content_hash);
			CREATE INDEX IF NOT EXISTS idx_sources_origin_session ON sources(origin_session_id) WHERE origin_session_id IS NOT NULL;
		`); err != nil {
			return fmt.Errorf("store: sources indexes: %w", err)
		}

		if err := ensureColumns(db.raw, "events", []colUpgrade{
			{name: "output_bytes", sql: "ALTER TABLE events ADD COLUMN output_bytes INTEGER;"},
			{name: "execution_receipt", sql: "ALTER TABLE events ADD COLUMN execution_receipt TEXT;"},
			{name: "source_id", sql: "ALTER TABLE events ADD COLUMN source_id TEXT;"},
			{name: "claim_fingerprint", sql: "ALTER TABLE events ADD COLUMN claim_fingerprint TEXT;"},
			{name: "claimed_conv", sql: "ALTER TABLE events ADD COLUMN claimed_conv TEXT;"},
		}); err != nil {
			return err
		}
		if _, err := db.raw.Exec(`
			CREATE UNIQUE INDEX IF NOT EXISTS idx_events_receipt ON events(execution_receipt) WHERE execution_receipt IS NOT NULL;
			CREATE INDEX IF NOT EXISTS idx_events_claim_fp ON events(claim_fingerprint) WHERE claim_fingerprint IS NOT NULL;
		`); err != nil {
			return fmt.Errorf("store: events indexes: %w", err)
		}

		if err := ensureColumns(db.raw, "file_reads", []colUpgrade{
			{name: "ctime_ms", sql: "ALTER TABLE file_reads ADD COLUMN ctime_ms REAL;"},
			{name: "ino", sql: "ALTER TABLE file_reads ADD COLUMN ino TEXT;"},
			{name: "read_step", sql: "ALTER TABLE file_reads ADD COLUMN read_step INTEGER;"},
			{name: "read_turn_seq", sql: "ALTER TABLE file_reads ADD COLUMN read_turn_seq INTEGER;"},
			{name: "read_context_tokens", sql: "ALTER TABLE file_reads ADD COLUMN read_context_tokens INTEGER;"},
		}); err != nil {
			return err
		}

		if err := ensureColumns(db.raw, "file_snapshots", []colUpgrade{
			{name: "full_read_ts", sql: "ALTER TABLE file_snapshots ADD COLUMN full_read_ts INTEGER NOT NULL DEFAULT 0;"},
			{name: "full_read_seq", sql: "ALTER TABLE file_snapshots ADD COLUMN full_read_seq INTEGER NOT NULL DEFAULT 0;"},
			{name: "ino", sql: "ALTER TABLE file_snapshots ADD COLUMN ino TEXT;"},
			{name: "read_step", sql: "ALTER TABLE file_snapshots ADD COLUMN read_step INTEGER;"},
		}); err != nil {
			return err
		}

		if err := ensureColumns(db.raw, "ghost_interceptions", []colUpgrade{
			{name: "recall_closed", sql: "ALTER TABLE ghost_interceptions ADD COLUMN recall_closed INTEGER NOT NULL DEFAULT 0;"},
		}); err != nil {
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

func (db *DB) probeFastPath() bool {
	var uv int
	if err := db.raw.QueryRow("PRAGMA user_version").Scan(&uv); err != nil || uv != CurrentSchemaUserVersion {
		return false
	}
	var cnt int
	err := db.raw.QueryRow(`
		SELECT COUNT(*) FROM sqlite_master
		WHERE type = 'table'
		  AND (
			name IN ('meta', 'repo_cache', 'session_checkpoints', 'outline_cache', 'chunk_meta', 'chunks', 'chunks_tri')
			OR (name = 'events' AND sql LIKE '%execution_receipt%' AND sql LIKE '%source_id%' AND sql LIKE '%claim_fingerprint%' AND sql LIKE '%claimed_conv%' AND sql LIKE '%output_bytes%')
			OR (name = 'sources' AND sql LIKE '%content_hash%' AND sql LIKE '%origin_session_id%')
			OR (name = 'file_reads' AND sql LIKE '%ctime_ms%' AND sql LIKE '%ino%' AND sql LIKE '%read_step%' AND sql LIKE '%read_turn_seq%' AND sql LIKE '%read_context_tokens%')
			OR (name = 'file_snapshots' AND sql LIKE '%full_read_ts%' AND sql LIKE '%full_read_seq%' AND sql LIKE '%ino%' AND sql LIKE '%read_step%')
			OR (name = 'ghost_interceptions' AND sql LIKE '%recall_closed%')
		  )
	`).Scan(&cnt)
	return err == nil && cnt == 12
}

type colUpgrade struct {
	name string
	sql  string
}

func ensureColumns(db *sql.DB, table string, cols []colUpgrade) error {
	rows, err := db.Query(fmt.Sprintf("PRAGMA table_info(%s)", table))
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
		if _, err := db.Exec(c.sql); err != nil {
			if !strings.Contains(strings.ToLower(err.Error()), "duplicate column name") {
				return fmt.Errorf("store: alter %s add %s: %w", table, c.name, err)
			}
		}
	}
	return nil
}

const coreTablesDDL = `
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

CREATE TABLE IF NOT EXISTS chunk_meta (
	source_id TEXT NOT NULL,
	ord INTEGER NOT NULL,
	start_line INTEGER NOT NULL DEFAULT 1,
	end_line INTEGER NOT NULL DEFAULT 1,
	scope TEXT NOT NULL DEFAULT '',
	PRIMARY KEY (source_id, ord)
);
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
