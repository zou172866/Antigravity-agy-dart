package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"agy-dart/internal/pathutil"
	"agy-dart/internal/sqlite"
)

// migrateStageHook is an optional test-only callback invoked at key migration
// stages ("after_shadow_copy", "after_backup", "after_chunk_meta",
// "after_fts_rebuild", "before_commit", "after_commit"). It is always nil in production.
var migrateStageHook func(stage string)

func callMigrateStageHook(stage string) {
	if migrateStageHook != nil {
		migrateStageHook(stage)
	}
}

// Migrate156To157 atomically migrates a schema 156 database at src156 into a
// brand-new schema 157 database at dst157 via a single point-in-time snapshot
// and an isolated shadow copy. It never mutates src156 in place and refuses to
// overwrite any pre-existing dst157, backup156, or their SQLite sidecars.
func Migrate156To157(src156, dst157, backup156 pathutil.Abs) error {
	const op = "migrate156->157"
	if src156 == "" {
		return errors.New("store: migrate156->157: empty source path")
	}
	if dst157 == "" {
		return errors.New("store: migrate156->157: empty destination path")
	}
	if sameMigrationPath(src156, dst157) {
		return fmt.Errorf("store: %s: refusing in-place migration (src == dst == %q)", op, src156)
	}
	if backup156 != "" {
		if sameMigrationPath(backup156, src156) {
			return fmt.Errorf("store: %s: backup path must differ from source %q", op, src156)
		}
		if sameMigrationPath(backup156, dst157) {
			return fmt.Errorf("store: %s: backup path must differ from destination %q", op, dst157)
		}
	}

	srcRaw := string(src156)
	if info, err := os.Stat(srcRaw); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("store: %s: %w", op, ErrNoDB)
		}
		return fmt.Errorf("store: %s: stat source %q: %w", op, srcRaw, err)
	} else if info.IsDir() {
		return fmt.Errorf("store: %s: source %q is a directory", op, srcRaw)
	}

	dstRaw := string(dst157)
	if err := ensureNoExistingDBTarget(dstRaw, "destination", op); err != nil {
		return err
	}
	if backup156 != "" {
		if err := ensureNoExistingDBTarget(string(backup156), "backup", op); err != nil {
			return err
		}
	}

	busyTimeout := ServerProfile.busyTimeout()

	// Pre-validate source schema and legacy consistency read-only before creating any files.
	if err := precheckReadOnly(srcRaw, busyTimeout, func(qe queryExecer) error {
		if err := validateMigrationSource156(qe); err != nil {
			return err
		}
		return validateLegacy156Consistency(qe)
	}); err != nil {
		return err
	}

	dstDir := filepath.Dir(dstRaw)
	if dstDir != "" && dstDir != "." {
		if err := os.MkdirAll(dstDir, 0o755); err != nil {
			return fmt.Errorf("store: %s: mkdir %q: %w", op, dstDir, err)
		}
	}

	shadowPath, err := reserveUniqueTempPath(dstDir, ".migrate157-*.tmp")
	if err != nil {
		return fmt.Errorf("store: %s: allocate shadow path in %q: %w", op, dstDir, err)
	}

	cleanupShadow := true
	defer func() {
		if cleanupShadow {
			_ = removeSQLiteArtifacts(shadowPath)
		}
	}()

	// Take ONE consistent, WAL-free point-in-time snapshot of src156.
	if err := sqlite.BackupTo(srcRaw, shadowPath, busyTimeout); err != nil {
		return fmt.Errorf("store: %s: create snapshot %q: %w", op, shadowPath, err)
	}
	callMigrateStageHook("after_shadow_copy")

	// Publish backup156 by atomically copying the exact same static snapshot before
	// opening shadowPath for mutation so backup156 and pre-migration shadow are byte-identical.
	if backup156 != "" {
		if err := copyFileAtomicNoOverwrite(shadowPath, string(backup156), op); err != nil {
			return err
		}
	}
	callMigrateStageHook("after_backup")

	shadowDB, err := sqlite.Open(shadowPath, sqlite.Options{BusyTimeout: busyTimeout})
	if err != nil {
		return fmt.Errorf("store: %s: open shadow %q: %w", op, shadowPath, err)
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
		if err := validateLegacy156Consistency(qe); err != nil {
			return err
		}
		if err := ensureCoreColumnsAndIndexes(qe); err != nil {
			return fmt.Errorf("store: %s: ensure core columns: %w", op, err)
		}

		if _, err := qe.Exec("ALTER TABLE chunk_meta RENAME TO chunk_meta_v156_old;"); err != nil {
			return fmt.Errorf("store: %s: rename legacy chunk_meta: %w", op, err)
		}
		if _, err := qe.Exec(chunkMeta157DDL); err != nil {
			return fmt.Errorf("store: %s: create v157 chunk_meta: %w", op, err)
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
			return fmt.Errorf("store: %s: copy chunks into chunk_meta: %w", op, err)
		}
		callMigrateStageHook("after_chunk_meta")

		if _, err := qe.Exec(`
			DROP TABLE chunk_meta_v156_old;
			DROP TABLE chunks;
			DROP TABLE chunks_tri;
		`); err != nil {
			return fmt.Errorf("store: %s: drop legacy chunk tables: %w", op, err)
		}
		if _, err := qe.Exec(ftsTables157DDL); err != nil {
			return fmt.Errorf("store: %s: create v157 fts tables: %w", op, err)
		}
		if _, err := qe.Exec("INSERT INTO chunks(chunks) VALUES('rebuild');"); err != nil {
			return fmt.Errorf("store: %s: rebuild chunks fts: %w", op, err)
		}
		if _, err := qe.Exec("INSERT INTO chunks_tri(chunks_tri) VALUES('rebuild');"); err != nil {
			return fmt.Errorf("store: %s: rebuild chunks_tri fts: %w", op, err)
		}
		callMigrateStageHook("after_fts_rebuild")

		if _, err := qe.Exec(`
			INSERT INTO meta(key, value) VALUES ('schema_version', '3')
			ON CONFLICT(key) DO UPDATE SET value = excluded.value;
		`); err != nil {
			return fmt.Errorf("store: %s: set schema_version: %w", op, err)
		}
		if _, err := qe.Exec(triggers157DDL); err != nil {
			return fmt.Errorf("store: %s: install v157 triggers: %w", op, err)
		}
		if _, err := qe.Exec(v157GuardTriggerDDL); err != nil {
			return fmt.Errorf("store: %s: install v157_guard: %w", op, err)
		}
		if err := verifySQLiteAndFTSIntegrity(qe, op); err != nil {
			return err
		}
		if _, err := qe.Exec("PRAGMA user_version = 157;"); err != nil {
			return fmt.Errorf("store: %s: set user_version=157: %w", op, err)
		}
		callMigrateStageHook("before_commit")
		return nil
	}); err != nil {
		return err
	}

	if err := finalizeShadowPublish(&shadowDB, shadowPath, dstRaw, op, func() {
		callMigrateStageHook("after_commit")
	}); err != nil {
		return err
	}
	cleanupShadow = false
	return nil
}

// Rollback157To156 atomically converts a schema 157 database at src157 back to
// a brand-new schema 156 database at dst156 via an isolated shadow copy,
// preserving exact legacy NULL-omission semantics for chunk_meta rows without
// line/scope metadata. It refuses to overwrite any existing dst156 or sidecars.
func Rollback157To156(src157, dst156 pathutil.Abs) error {
	const op = "rollback157->156"
	if src157 == "" {
		return errors.New("store: rollback157->156: empty source path")
	}
	if dst156 == "" {
		return errors.New("store: rollback157->156: empty destination path")
	}
	if sameMigrationPath(src157, dst156) {
		return fmt.Errorf("store: %s: refusing in-place rollback (src == dst == %q)", op, src157)
	}

	srcRaw := string(src157)
	if info, err := os.Stat(srcRaw); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("store: %s: %w", op, ErrNoDB)
		}
		return fmt.Errorf("store: %s: stat source %q: %w", op, srcRaw, err)
	} else if info.IsDir() {
		return fmt.Errorf("store: %s: source %q is a directory", op, srcRaw)
	}

	dstRaw := string(dst156)
	if err := ensureNoExistingDBTarget(dstRaw, "destination", op); err != nil {
		return err
	}

	busyTimeout := ServerProfile.busyTimeout()

	if err := precheckReadOnly(srcRaw, busyTimeout, validateRollbackSource157); err != nil {
		return err
	}

	dstDir := filepath.Dir(dstRaw)
	if dstDir != "" && dstDir != "." {
		if err := os.MkdirAll(dstDir, 0o755); err != nil {
			return fmt.Errorf("store: %s: mkdir %q: %w", op, dstDir, err)
		}
	}

	shadowPath, err := reserveUniqueTempPath(dstDir, ".rollback156-*.tmp")
	if err != nil {
		return fmt.Errorf("store: %s: allocate shadow path in %q: %w", op, dstDir, err)
	}

	cleanupShadow := true
	defer func() {
		if cleanupShadow {
			_ = removeSQLiteArtifacts(shadowPath)
		}
	}()

	if err := sqlite.BackupTo(srcRaw, shadowPath, busyTimeout); err != nil {
		return fmt.Errorf("store: %s: create shadow %q: %w", op, shadowPath, err)
	}

	shadowDB, err := sqlite.Open(shadowPath, sqlite.Options{BusyTimeout: busyTimeout})
	if err != nil {
		return fmt.Errorf("store: %s: open shadow %q: %w", op, shadowPath, err)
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
			return fmt.Errorf("store: %s: drop v157 triggers: %w", op, err)
		}

		if _, err := qe.Exec(`
			DROP TABLE chunks;
			DROP TABLE chunks_tri;
			DROP INDEX IF EXISTS idx_chunk_meta_session;
			ALTER TABLE chunk_meta RENAME TO chunk_meta_v157_old;
		`); err != nil {
			return fmt.Errorf("store: %s: prepare legacy schema swap: %w", op, err)
		}

		if _, err := qe.Exec(chunkMeta156DDL); err != nil {
			return fmt.Errorf("store: %s: create v156 chunk_meta: %w", op, err)
		}
		if _, err := qe.Exec(ftsTablesDDL); err != nil {
			return fmt.Errorf("store: %s: create v156 fts tables: %w", op, err)
		}

		if _, err := qe.Exec(`
			INSERT INTO chunks (source_id, session_id, worktree, agent, ord, body, title)
			SELECT source_id, session_id, worktree, agent, ord, body, title
			FROM chunk_meta_v157_old
			ORDER BY chunk_id;
		`); err != nil {
			return fmt.Errorf("store: %s: populate v156 chunks: %w", op, err)
		}
		if _, err := qe.Exec(`
			INSERT INTO chunks_tri (source_id, session_id, ord, body)
			SELECT source_id, session_id, ord, body
			FROM chunk_meta_v157_old
			ORDER BY chunk_id;
		`); err != nil {
			return fmt.Errorf("store: %s: populate v156 chunks_tri: %w", op, err)
		}
		if _, err := qe.Exec(`
			INSERT INTO chunk_meta (source_id, ord, start_line, end_line, scope)
			SELECT source_id, ord, start_line, COALESCE(end_line, start_line), COALESCE(scope, '')
			FROM chunk_meta_v157_old
			WHERE start_line IS NOT NULL
			ORDER BY source_id, ord;
		`); err != nil {
			return fmt.Errorf("store: %s: populate v156 chunk_meta: %w", op, err)
		}

		if _, err := qe.Exec("DROP TABLE chunk_meta_v157_old;"); err != nil {
			return fmt.Errorf("store: %s: drop chunk_meta_v157_old: %w", op, err)
		}
		if _, err := qe.Exec(`
			INSERT INTO meta(key, value) VALUES ('schema_version', '3')
			ON CONFLICT(key) DO UPDATE SET value = excluded.value;
		`); err != nil {
			return fmt.Errorf("store: %s: set schema_version: %w", op, err)
		}
		if err := verifySQLiteAndFTSIntegrity(qe, op); err != nil {
			return err
		}
		if _, err := qe.Exec("PRAGMA user_version = 156;"); err != nil {
			return fmt.Errorf("store: %s: set user_version=156: %w", op, err)
		}
		return nil
	}); err != nil {
		return err
	}

	if err := finalizeShadowPublish(&shadowDB, shadowPath, dstRaw, op, nil); err != nil {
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

// validateLegacy156Consistency verifies that legacy chunks, chunks_tri, and sources
// agree before dropping the legacy FTS tables. Any orphan trigram row, body mismatch,
// duplicate (source_id, ord) key, or source chunk_count contradiction aborts cleanly.
func validateLegacy156Consistency(qe queryExecer) error {
	var chunksCount, triCount int64
	if err := qe.QueryRow("SELECT COUNT(*) FROM chunks").Scan(&chunksCount); err != nil {
		return fmt.Errorf("store: migrate156->157: count legacy chunks: %w", err)
	}
	if err := qe.QueryRow("SELECT COUNT(*) FROM chunks_tri").Scan(&triCount); err != nil {
		return fmt.Errorf("store: migrate156->157: count legacy chunks_tri: %w", err)
	}
	if chunksCount != triCount {
		return fmt.Errorf("store: migrate156->157: legacy consistency mismatch: chunks=%d != chunks_tri=%d", chunksCount, triCount)
	}

	var dupChunks, dupTri int64
	if err := qe.QueryRow(`
		SELECT COUNT(*) FROM (
			SELECT COALESCE(source_id, '') AS sid, CAST(COALESCE(ord, 0) AS INTEGER) AS ord_int
			FROM chunks
			GROUP BY COALESCE(source_id, ''), CAST(COALESCE(ord, 0) AS INTEGER)
			HAVING COUNT(*) > 1
		)
	`).Scan(&dupChunks); err != nil {
		return fmt.Errorf("store: migrate156->157: check duplicate legacy chunks: %w", err)
	}
	if dupChunks > 0 {
		return fmt.Errorf("store: migrate156->157: legacy consistency mismatch: %d duplicate (source_id, ord) keys in chunks", dupChunks)
	}

	if err := qe.QueryRow(`
		SELECT COUNT(*) FROM (
			SELECT COALESCE(source_id, '') AS sid, CAST(COALESCE(ord, 0) AS INTEGER) AS ord_int
			FROM chunks_tri
			GROUP BY COALESCE(source_id, ''), CAST(COALESCE(ord, 0) AS INTEGER)
			HAVING COUNT(*) > 1
		)
	`).Scan(&dupTri); err != nil {
		return fmt.Errorf("store: migrate156->157: check duplicate legacy chunks_tri: %w", err)
	}
	if dupTri > 0 {
		return fmt.Errorf("store: migrate156->157: legacy consistency mismatch: %d duplicate (source_id, ord) keys in chunks_tri", dupTri)
	}

	var chunksOnly, triOnly int64
	if err := qe.QueryRow(`
		SELECT COUNT(*) FROM (
			SELECT COALESCE(source_id, '') AS source_id,
			       COALESCE(session_id, '') AS session_id,
			       CAST(COALESCE(ord, 0) AS INTEGER) AS ord_int,
			       COALESCE(body, '') AS body
			FROM chunks
			EXCEPT
			SELECT COALESCE(source_id, '') AS source_id,
			       COALESCE(session_id, '') AS session_id,
			       CAST(COALESCE(ord, 0) AS INTEGER) AS ord_int,
			       COALESCE(body, '') AS body
			FROM chunks_tri
		)
	`).Scan(&chunksOnly); err != nil {
		return fmt.Errorf("store: migrate156->157: diff legacy chunks vs chunks_tri: %w", err)
	}
	if err := qe.QueryRow(`
		SELECT COUNT(*) FROM (
			SELECT COALESCE(source_id, '') AS source_id,
			       COALESCE(session_id, '') AS session_id,
			       CAST(COALESCE(ord, 0) AS INTEGER) AS ord_int,
			       COALESCE(body, '') AS body
			FROM chunks_tri
			EXCEPT
			SELECT COALESCE(source_id, '') AS source_id,
			       COALESCE(session_id, '') AS session_id,
			       CAST(COALESCE(ord, 0) AS INTEGER) AS ord_int,
			       COALESCE(body, '') AS body
			FROM chunks
		)
	`).Scan(&triOnly); err != nil {
		return fmt.Errorf("store: migrate156->157: diff legacy chunks_tri vs chunks: %w", err)
	}
	if chunksOnly > 0 || triOnly > 0 {
		return fmt.Errorf("store: migrate156->157: legacy consistency mismatch: chunks_only=%d tri_only=%d on (source_id, session_id, ord, body)", chunksOnly, triOnly)
	}

	var orphanMeta int64
	if err := qe.QueryRow(`
		SELECT COUNT(*)
		FROM chunk_meta cm
		LEFT JOIN chunks c
		  ON COALESCE(c.source_id, '') = cm.source_id
		 AND CAST(COALESCE(c.ord, 0) AS INTEGER) = cm.ord
		WHERE c.rowid IS NULL
	`).Scan(&orphanMeta); err != nil {
		return fmt.Errorf("store: migrate156->157: check orphan legacy chunk_meta: %w", err)
	}
	if orphanMeta > 0 {
		return fmt.Errorf("store: migrate156->157: legacy consistency mismatch: %d orphan chunk_meta rows missing parent chunk", orphanMeta)
	}

	var orphanChunks int64
	if err := qe.QueryRow(`
		SELECT COUNT(*)
		FROM chunks c
		LEFT JOIN sources s ON s.id = COALESCE(c.source_id, '')
		WHERE s.id IS NULL
	`).Scan(&orphanChunks); err != nil {
		return fmt.Errorf("store: migrate156->157: check orphan legacy chunks: %w", err)
	}
	if orphanChunks > 0 {
		return fmt.Errorf("store: migrate156->157: legacy consistency mismatch: %d orphan chunk rows missing parent source", orphanChunks)
	}

	var sourceCountMismatches int64
	if err := qe.QueryRow(`
		SELECT COUNT(*)
		FROM sources s
		LEFT JOIN (
			SELECT COALESCE(source_id, '') AS source_id, COUNT(*) AS cnt
			FROM chunks
			GROUP BY COALESCE(source_id, '')
		) c ON c.source_id = s.id
		WHERE COALESCE(c.cnt, 0) != s.chunk_count
	`).Scan(&sourceCountMismatches); err != nil {
		return fmt.Errorf("store: migrate156->157: check sources.chunk_count consistency: %w", err)
	}
	if sourceCountMismatches > 0 {
		return fmt.Errorf("store: migrate156->157: legacy consistency mismatch: %d sources rows disagree with actual chunk count", sourceCountMismatches)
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
	var orphanMeta int64
	if err := qe.QueryRow(`
		SELECT COUNT(*)
		FROM chunk_meta cm
		LEFT JOIN sources s ON s.id = cm.source_id
		WHERE s.id IS NULL
	`).Scan(&orphanMeta); err != nil {
		return fmt.Errorf("store: rollback157->156: check orphan chunk_meta: %w", err)
	}
	if orphanMeta > 0 {
		return fmt.Errorf("store: rollback157->156: source consistency mismatch: %d orphan chunk_meta rows missing parent source", orphanMeta)
	}
	var countMismatches int64
	if err := qe.QueryRow(`
		SELECT COUNT(*)
		FROM sources s
		LEFT JOIN (
			SELECT source_id, COUNT(*) AS cnt
			FROM chunk_meta
			GROUP BY source_id
		) cm ON cm.source_id = s.id
		WHERE COALESCE(cm.cnt, 0) != s.chunk_count
	`).Scan(&countMismatches); err != nil {
		return fmt.Errorf("store: rollback157->156: check sources.chunk_count consistency: %w", err)
	}
	if countMismatches > 0 {
		return fmt.Errorf("store: rollback157->156: source consistency mismatch: %d sources rows disagree with chunk_meta count", countMismatches)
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

func ensureNoExistingDBTarget(targetPath, label, op string) error {
	for _, p := range []string{targetPath, targetPath + "-wal", targetPath + "-shm", targetPath + "-journal"} {
		if _, err := os.Lstat(p); err == nil {
			return fmt.Errorf("store: %s: refusing to overwrite existing %s path %q: %w", op, label, p, os.ErrExist)
		} else if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("store: %s: stat %s %q: %w", op, label, p, err)
		}
	}
	return nil
}

func reserveUniqueTempPath(dir, pattern string) (string, error) {
	f, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return "", err
	}
	p := f.Name()
	closeErr := f.Close()
	removeErr := os.Remove(p)
	if closeErr != nil {
		return "", closeErr
	}
	if removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
		return "", removeErr
	}
	return p, nil
}

func copyFileAtomicNoOverwrite(srcPath, dstPath, op string) error {
	if err := ensureNoExistingDBTarget(dstPath, "backup", op); err != nil {
		return err
	}
	dstDir := filepath.Dir(dstPath)
	if dstDir != "" && dstDir != "." {
		if err := os.MkdirAll(dstDir, 0o755); err != nil {
			return fmt.Errorf("store: %s: mkdir backup dir %q: %w", op, dstDir, err)
		}
	}

	in, err := os.Open(srcPath)
	if err != nil {
		return fmt.Errorf("store: %s: open snapshot %q: %w", op, srcPath, err)
	}
	defer func() {
		if in != nil {
			_ = in.Close()
		}
	}()

	tmpFile, err := os.CreateTemp(dstDir, ".backup156-*.tmp")
	if err != nil {
		return fmt.Errorf("store: %s: create temp backup in %q: %w", op, dstDir, err)
	}
	tmpPath := tmpFile.Name()
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := io.Copy(tmpFile, in); err != nil {
		_ = tmpFile.Close()
		return fmt.Errorf("store: %s: copy snapshot to backup temp %q: %w", op, tmpPath, err)
	}
	if err := tmpFile.Sync(); err != nil {
		_ = tmpFile.Close()
		return fmt.Errorf("store: %s: sync backup temp %q: %w", op, tmpPath, err)
	}
	if err := tmpFile.Close(); err != nil {
		return fmt.Errorf("store: %s: close backup temp %q: %w", op, tmpPath, err)
	}
	closeInErr := in.Close()
	in = nil
	if closeInErr != nil {
		return fmt.Errorf("store: %s: close snapshot %q: %w", op, srcPath, closeInErr)
	}

	if err := ensureNoExistingDBTarget(dstPath, "backup", op); err != nil {
		return err
	}
	if err := os.Link(tmpPath, dstPath); err != nil {
		return fmt.Errorf("store: %s: publish backup %q -> %q: %w", op, tmpPath, dstPath, err)
	}
	_ = os.Remove(tmpPath)
	cleanupTmp = false
	return nil
}

func finalizeShadowPublish(shadowDBPtr **sql.DB, shadowPath, dstPath, op string, onAfterCommit func()) error {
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

	if onAfterCommit != nil {
		onAfterCommit()
	}

	if err := ensureNoExistingDBTarget(dstPath, "destination", op); err != nil {
		return err
	}

	if err := os.Link(shadowPath, dstPath); err != nil {
		return fmt.Errorf("store: %s: publish %q -> %q: %w", op, shadowPath, dstPath, err)
	}
	_ = os.Remove(shadowPath)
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
