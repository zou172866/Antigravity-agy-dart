package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"agy-dart/internal/pathutil"
	"agy-dart/internal/sqlite"
)

// migrateStageHook is an optional test-only callback invoked at key migration
// stages ("after_backup", "after_shadow_copy", "after_chunk_meta",
// "after_fts_rebuild", "before_commit"). It is always nil in production.
var migrateStageHook func(stage string)

func callMigrateStageHook(stage string) {
	if migrateStageHook != nil {
		migrateStageHook(stage)
	}
}

// Migrate156To157 atomically migrates a schema 156 database at src156 into a
// schema 157 database at dst157 via an isolated shadow copy. It never mutates
// src156 in place; on any error, temporary shadow files are cleaned up and
// src156 and dst157 remain untouched.
func Migrate156To157(src156, dst157, backup156 pathutil.Abs) error {
	if src156 == "" {
		return errors.New("store: migrate156->157: empty source path")
	}
	if dst157 == "" {
		return errors.New("store: migrate156->157: empty destination path")
	}
	if sameMigrationPath(src156, dst157) {
		return fmt.Errorf("store: migrate156->157: refusing in-place migration (src == dst == %q)", src156)
	}
	if backup156 != "" {
		if sameMigrationPath(backup156, src156) {
			return fmt.Errorf("store: migrate156->157: backup path must differ from source %q", src156)
		}
		if sameMigrationPath(backup156, dst157) {
			return fmt.Errorf("store: migrate156->157: backup path must differ from destination %q", dst157)
		}
	}

	srcRaw := string(src156)
	if info, err := os.Stat(srcRaw); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("store: migrate156->157: %w", ErrNoDB)
		}
		return fmt.Errorf("store: migrate156->157: stat source %q: %w", srcRaw, err)
	} else if info.IsDir() {
		return fmt.Errorf("store: migrate156->157: source %q is a directory", srcRaw)
	}

	shadowPath := string(dst157) + ".tmp"
	if sameMigrationPath(pathutil.Abs(shadowPath), src156) {
		return fmt.Errorf("store: migrate156->157: shadow path collides with source %q", src156)
	}
	if backup156 != "" && sameMigrationPath(pathutil.Abs(shadowPath), backup156) {
		return fmt.Errorf("store: migrate156->157: shadow path collides with backup %q", backup156)
	}

	busyTimeout := ServerProfile.busyTimeout()

	// Pre-validate source read-only before writing backup156 or shadow files.
	if err := precheckReadOnly(srcRaw, busyTimeout, validateMigrationSource156); err != nil {
		return err
	}

	if backup156 != "" {
		if err := sqlite.BackupTo(srcRaw, string(backup156), busyTimeout); err != nil {
			return fmt.Errorf("store: migrate156->157: create backup %q: %w", backup156, err)
		}
	}
	callMigrateStageHook("after_backup")

	cleanupShadow := true
	defer func() {
		if cleanupShadow {
			_ = removeSQLiteArtifacts(shadowPath)
		}
	}()

	if err := sqlite.BackupTo(srcRaw, shadowPath, busyTimeout); err != nil {
		return fmt.Errorf("store: migrate156->157: create shadow %q: %w", shadowPath, err)
	}
	callMigrateStageHook("after_shadow_copy")

	shadowDB, err := sqlite.Open(shadowPath, sqlite.Options{BusyTimeout: busyTimeout})
	if err != nil {
		return fmt.Errorf("store: migrate156->157: open shadow %q: %w", shadowPath, err)
	}
	defer func() {
		if shadowDB != nil {
			_ = shadowDB.Close()
		}
	}()

	if err := runImmediateConnTx(context.Background(), shadowDB, func(qe queryExecer) error {
		if err := validateMigrationSource156(qe); err != nil {
			return err
		}
		if err := ensureCoreColumnsAndIndexes(qe); err != nil {
			return fmt.Errorf("store: migrate156->157: ensure core columns: %w", err)
		}

		if _, err := qe.Exec("ALTER TABLE chunk_meta RENAME TO chunk_meta_v156_old;"); err != nil {
			return fmt.Errorf("store: migrate156->157: rename legacy chunk_meta: %w", err)
		}
		if _, err := qe.Exec(chunkMeta157DDL); err != nil {
			return fmt.Errorf("store: migrate156->157: create v157 chunk_meta: %w", err)
		}
		if _, err := qe.Exec(`
			INSERT INTO chunk_meta (
				source_id, session_id, worktree, agent, ord, body, title, start_line, end_line, scope
			)
			SELECT
				COALESCE(c.source_id, ''),
				COALESCE(c.session_id, ''),
				COALESCE(c.worktree, ''),
				COALESCE(c.agent, ''),
				CAST(COALESCE(c.ord, 0) AS INTEGER),
				COALESCE(c.body, ''),
				COALESCE(c.title, ''),
				cm.start_line,
				cm.end_line,
				cm.scope
			FROM chunks c
			LEFT JOIN chunk_meta_v156_old cm
			  ON cm.source_id = c.source_id AND cm.ord = CAST(COALESCE(c.ord, 0) AS INTEGER)
			ORDER BY c.source_id, CAST(COALESCE(c.ord, 0) AS INTEGER);
		`); err != nil {
			return fmt.Errorf("store: migrate156->157: copy chunks into chunk_meta: %w", err)
		}
		callMigrateStageHook("after_chunk_meta")

		if _, err := qe.Exec(`
			DROP TABLE chunk_meta_v156_old;
			DROP TABLE chunks;
			DROP TABLE chunks_tri;
		`); err != nil {
			return fmt.Errorf("store: migrate156->157: drop legacy chunk tables: %w", err)
		}
		if _, err := qe.Exec(ftsTables157DDL); err != nil {
			return fmt.Errorf("store: migrate156->157: create v157 fts tables: %w", err)
		}
		if _, err := qe.Exec("INSERT INTO chunks(chunks) VALUES('rebuild');"); err != nil {
			return fmt.Errorf("store: migrate156->157: rebuild chunks fts: %w", err)
		}
		if _, err := qe.Exec("INSERT INTO chunks_tri(chunks_tri) VALUES('rebuild');"); err != nil {
			return fmt.Errorf("store: migrate156->157: rebuild chunks_tri fts: %w", err)
		}
		callMigrateStageHook("after_fts_rebuild")

		if _, err := qe.Exec(`
			INSERT INTO meta(key, value) VALUES ('schema_version', '3')
			ON CONFLICT(key) DO UPDATE SET value = excluded.value;
		`); err != nil {
			return fmt.Errorf("store: migrate156->157: set schema_version: %w", err)
		}
		if _, err := qe.Exec(triggers157DDL); err != nil {
			return fmt.Errorf("store: migrate156->157: install v157 triggers: %w", err)
		}
		if _, err := qe.Exec(v157GuardTriggerDDL); err != nil {
			return fmt.Errorf("store: migrate156->157: install v157_guard: %w", err)
		}
		if err := verifySQLiteAndFTSIntegrity(qe, "migrate156->157"); err != nil {
			return err
		}
		if _, err := qe.Exec("PRAGMA user_version = 157;"); err != nil {
			return fmt.Errorf("store: migrate156->157: set user_version=157: %w", err)
		}
		callMigrateStageHook("before_commit")
		return nil
	}); err != nil {
		return err
	}

	if err := finalizeShadowPublish(&shadowDB, shadowPath, string(dst157), "migrate156->157"); err != nil {
		return err
	}
	cleanupShadow = false
	return nil
}

// Rollback157To156 atomically converts a schema 157 database at src157 back to
// schema 156 at dst156 via an isolated shadow copy, preserving exact legacy
// NULL-omission semantics for chunk_meta rows without line/scope metadata.
func Rollback157To156(src157, dst156 pathutil.Abs) error {
	if src157 == "" {
		return errors.New("store: rollback157->156: empty source path")
	}
	if dst156 == "" {
		return errors.New("store: rollback157->156: empty destination path")
	}
	if sameMigrationPath(src157, dst156) {
		return fmt.Errorf("store: rollback157->156: refusing in-place rollback (src == dst == %q)", src157)
	}

	srcRaw := string(src157)
	if info, err := os.Stat(srcRaw); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("store: rollback157->156: %w", ErrNoDB)
		}
		return fmt.Errorf("store: rollback157->156: stat source %q: %w", srcRaw, err)
	} else if info.IsDir() {
		return fmt.Errorf("store: rollback157->156: source %q is a directory", srcRaw)
	}

	shadowPath := string(dst156) + ".tmp"
	if sameMigrationPath(pathutil.Abs(shadowPath), src157) {
		return fmt.Errorf("store: rollback157->156: shadow path collides with source %q", src157)
	}

	busyTimeout := ServerProfile.busyTimeout()

	if err := precheckReadOnly(srcRaw, busyTimeout, validateRollbackSource157); err != nil {
		return err
	}

	cleanupShadow := true
	defer func() {
		if cleanupShadow {
			_ = removeSQLiteArtifacts(shadowPath)
		}
	}()

	if err := sqlite.BackupTo(srcRaw, shadowPath, busyTimeout); err != nil {
		return fmt.Errorf("store: rollback157->156: create shadow %q: %w", shadowPath, err)
	}

	shadowDB, err := sqlite.Open(shadowPath, sqlite.Options{BusyTimeout: busyTimeout})
	if err != nil {
		return fmt.Errorf("store: rollback157->156: open shadow %q: %w", shadowPath, err)
	}
	defer func() {
		if shadowDB != nil {
			_ = shadowDB.Close()
		}
	}()

	if err := runImmediateConnTx(context.Background(), shadowDB, func(qe queryExecer) error {
		if err := validateRollbackSource157(qe); err != nil {
			return err
		}

		if _, err := qe.Exec(`
			DROP TRIGGER IF EXISTS v157_guard;
			DROP TRIGGER IF EXISTS source_index_fts;
			DROP TRIGGER IF EXISTS chunk_meta_ad;
			DROP TRIGGER IF EXISTS chunk_meta_au;
		`); err != nil {
			return fmt.Errorf("store: rollback157->156: drop v157 triggers: %w", err)
		}

		if _, err := qe.Exec(`
			DROP TABLE chunks;
			DROP TABLE chunks_tri;
			DROP INDEX IF EXISTS idx_chunk_meta_session;
			ALTER TABLE chunk_meta RENAME TO chunk_meta_v157_old;
		`); err != nil {
			return fmt.Errorf("store: rollback157->156: prepare legacy schema swap: %w", err)
		}

		if _, err := qe.Exec(chunkMeta156DDL); err != nil {
			return fmt.Errorf("store: rollback157->156: create v156 chunk_meta: %w", err)
		}
		if _, err := qe.Exec(ftsTablesDDL); err != nil {
			return fmt.Errorf("store: rollback157->156: create v156 fts tables: %w", err)
		}

		if _, err := qe.Exec(`
			INSERT INTO chunks (source_id, session_id, worktree, agent, ord, body, title)
			SELECT source_id, session_id, worktree, agent, ord, body, title
			FROM chunk_meta_v157_old
			ORDER BY chunk_id;
		`); err != nil {
			return fmt.Errorf("store: rollback157->156: populate v156 chunks: %w", err)
		}
		if _, err := qe.Exec(`
			INSERT INTO chunks_tri (source_id, session_id, ord, body)
			SELECT source_id, session_id, ord, body
			FROM chunk_meta_v157_old
			ORDER BY chunk_id;
		`); err != nil {
			return fmt.Errorf("store: rollback157->156: populate v156 chunks_tri: %w", err)
		}
		if _, err := qe.Exec(`
			INSERT INTO chunk_meta (source_id, ord, start_line, end_line, scope)
			SELECT source_id, ord, start_line, COALESCE(end_line, start_line), COALESCE(scope, '')
			FROM chunk_meta_v157_old
			WHERE start_line IS NOT NULL
			ORDER BY source_id, ord;
		`); err != nil {
			return fmt.Errorf("store: rollback157->156: populate v156 chunk_meta: %w", err)
		}

		if _, err := qe.Exec("DROP TABLE chunk_meta_v157_old;"); err != nil {
			return fmt.Errorf("store: rollback157->156: drop chunk_meta_v157_old: %w", err)
		}
		if _, err := qe.Exec(`
			INSERT INTO meta(key, value) VALUES ('schema_version', '3')
			ON CONFLICT(key) DO UPDATE SET value = excluded.value;
		`); err != nil {
			return fmt.Errorf("store: rollback157->156: set schema_version: %w", err)
		}
		if err := verifySQLiteAndFTSIntegrity(qe, "rollback157->156"); err != nil {
			return err
		}
		if _, err := qe.Exec("PRAGMA user_version = 156;"); err != nil {
			return fmt.Errorf("store: rollback157->156: set user_version=156: %w", err)
		}
		return nil
	}); err != nil {
		return err
	}

	if err := finalizeShadowPublish(&shadowDB, shadowPath, string(dst156), "rollback157->156"); err != nil {
		return err
	}
	cleanupShadow = false
	return nil
}

func precheckReadOnly(srcPath string, busyTimeout time.Duration, validate func(queryExecer) error) error {
	roDB, err := sqlite.Open(srcPath, sqlite.Options{
		ReadOnly:    true,
		BusyTimeout: busyTimeout,
	})
	if err != nil {
		return fmt.Errorf("store: open source readonly %q: %w", srcPath, err)
	}
	defer roDB.Close()
	return validate(roDB)
}

func validateMigrationSource156(qe queryExecer) error {
	is157, uv, err := detectSchema157(qe)
	if err != nil {
		return fmt.Errorf("store: migrate156->157: %w", err)
	}
	if is157 {
		return fmt.Errorf("store: migrate156->157: source database is already schema %d", Schema157UserVersion)
	}
	if uv != Schema156UserVersion {
		return fmt.Errorf("store: migrate156->157: source user_version=%d, want %d", uv, Schema156UserVersion)
	}

	info, err := inspectSchemaMaster(qe)
	if err != nil {
		return fmt.Errorf("store: migrate156->157: %w", err)
	}
	for _, req := range []string{"meta", "sources", "chunk_meta", "chunks", "chunks_tri"} {
		if _, ok := info.tables[req]; !ok {
			return fmt.Errorf("store: migrate156->157: source missing required v156 table %q", req)
		}
	}
	return nil
}

func validateRollbackSource157(qe queryExecer) error {
	is157, uv, err := detectSchema157(qe)
	if err != nil {
		return fmt.Errorf("store: rollback157->156: %w", err)
	}
	if !is157 {
		return fmt.Errorf("store: rollback157->156: source user_version=%d, want %d", uv, Schema157UserVersion)
	}
	return nil
}

func runImmediateConnTx(ctx context.Context, db *sql.DB, fn func(queryExecer) error) error {
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()

	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return err
	}

	qe := connQE{ctx: ctx, conn: conn}
	if err := fn(qe); err != nil {
		_, _ = conn.ExecContext(context.Background(), "ROLLBACK")
		return err
	}

	if _, err := conn.ExecContext(ctx, "COMMIT"); err != nil {
		_, _ = conn.ExecContext(context.Background(), "ROLLBACK")
		return err
	}
	return nil
}

func verifySQLiteAndFTSIntegrity(qe queryExecer, op string) error {
	rows, err := qe.Query("PRAGMA integrity_check")
	if err != nil {
		return fmt.Errorf("store: %s: PRAGMA integrity_check: %w", op, err)
	}
	var msgs []string
	for rows.Next() {
		var msg string
		if err := rows.Scan(&msg); err != nil {
			_ = rows.Close()
			return fmt.Errorf("store: %s: scan PRAGMA integrity_check: %w", op, err)
		}
		msgs = append(msgs, msg)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return fmt.Errorf("store: %s: iterate PRAGMA integrity_check: %w", op, err)
	}
	if err := rows.Close(); err != nil {
		return fmt.Errorf("store: %s: close PRAGMA integrity_check: %w", op, err)
	}
	if len(msgs) != 1 || !strings.EqualFold(msgs[0], "ok") {
		return fmt.Errorf("store: %s: PRAGMA integrity_check failed: %s", op, strings.Join(msgs, "; "))
	}

	if _, err := qe.Exec("INSERT INTO chunks(chunks, rank) VALUES('integrity-check', 1);"); err != nil {
		return fmt.Errorf("store: %s: chunks integrity-check: %w", op, err)
	}
	if _, err := qe.Exec("INSERT INTO chunks_tri(chunks_tri, rank) VALUES('integrity-check', 1);"); err != nil {
		return fmt.Errorf("store: %s: chunks_tri integrity-check: %w", op, err)
	}
	return nil
}

func finalizeShadowPublish(shadowDBPtr **sql.DB, shadowPath, dstPath, op string) error {
	shadowDB := *shadowDBPtr
	var busy, logPages, checkpointed int
	if err := shadowDB.QueryRow("PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &logPages, &checkpointed); err != nil {
		return fmt.Errorf("store: %s: wal_checkpoint(TRUNCATE): %w", op, err)
	}
	if busy != 0 {
		return fmt.Errorf("store: %s: wal_checkpoint(TRUNCATE) incomplete (busy=%d, log=%d, checkpointed=%d)", op, busy, logPages, checkpointed)
	}

	closeErr := shadowDB.Close()
	*shadowDBPtr = nil
	if closeErr != nil {
		return fmt.Errorf("store: %s: close shadow: %w", op, closeErr)
	}

	for _, sidecar := range []string{shadowPath + "-wal", shadowPath + "-shm", shadowPath + "-journal"} {
		if err := os.Remove(sidecar); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("store: %s: remove shadow sidecar %q: %w", op, sidecar, err)
		}
	}

	if err := syncFile(shadowPath); err != nil {
		return fmt.Errorf("store: %s: sync shadow %q: %w", op, shadowPath, err)
	}

	if dir := filepath.Dir(dstPath); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("store: %s: mkdir %q: %w", op, dir, err)
		}
	}

	if err := os.Rename(shadowPath, dstPath); err != nil {
		return fmt.Errorf("store: %s: rename %q -> %q: %w", op, shadowPath, dstPath, err)
	}

	for _, sidecar := range []string{dstPath + "-wal", dstPath + "-shm", dstPath + "-journal"} {
		_ = os.Remove(sidecar)
	}
	return nil
}

func syncFile(path string) error {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	syncErr := f.Sync()
	closeErr := f.Close()
	if syncErr != nil {
		return syncErr
	}
	return closeErr
}

func removeSQLiteArtifacts(base string) error {
	var firstErr error
	for _, p := range []string{base, base + "-wal", base + "-shm", base + "-journal"} {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func sameMigrationPath(a, b pathutil.Abs) bool {
	if a == "" || b == "" {
		return false
	}
	if a == b {
		return true
	}
	ka := pathutil.Key(a)
	kb := pathutil.Key(b)
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		if strings.EqualFold(ka, kb) {
			return true
		}
	} else if ka == kb {
		return true
	}

	absA, errA := filepath.Abs(string(a))
	absB, errB := filepath.Abs(string(b))
	if errA != nil || errB != nil {
		return false
	}
	cleanA := filepath.Clean(absA)
	cleanB := filepath.Clean(absB)
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		if strings.EqualFold(cleanA, cleanB) {
			return true
		}
	} else if cleanA == cleanB {
		return true
	}

	if infoA, err1 := os.Stat(cleanA); err1 == nil {
		if infoB, err2 := os.Stat(cleanB); err2 == nil && os.SameFile(infoA, infoB) {
			return true
		}
	}

	realA, err1 := evalPathAllowMissingLocal(cleanA)
	realB, err2 := evalPathAllowMissingLocal(cleanB)
	if err1 == nil && err2 == nil {
		if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
			return strings.EqualFold(realA, realB)
		}
		return realA == realB
	}
	return false
}

func evalPathAllowMissingLocal(p string) (string, error) {
	if realPath, err := filepath.EvalSymlinks(p); err == nil {
		return filepath.Clean(realPath), nil
	}
	parent := filepath.Dir(p)
	if parent == p {
		return filepath.Clean(p), nil
	}
	realParent, err := filepath.EvalSymlinks(parent)
	if err != nil {
		return "", err
	}
	return filepath.Clean(filepath.Join(realParent, filepath.Base(p))), nil
}
