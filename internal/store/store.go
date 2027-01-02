package store

import (
	"context"
	"database/sql"
	"errors"
	"math/rand"
	"strings"
	"time"

	"agy-dart/internal/diag"
	"agy-dart/internal/pathutil"
)

type queryExecer interface {
	Exec(query string, args ...any) (sql.Result, error)
	Query(query string, args ...any) (*sql.Rows, error)
	QueryRow(query string, args ...any) *sql.Row
	Prepare(query string) (*sql.Stmt, error)
}

type connQE struct {
	ctx  context.Context
	conn *sql.Conn
}

func (c connQE) Exec(query string, args ...any) (sql.Result, error) {
	return c.conn.ExecContext(c.ctx, query, args...)
}

func (c connQE) Query(query string, args ...any) (*sql.Rows, error) {
	return c.conn.QueryContext(c.ctx, query, args...)
}

func (c connQE) QueryRow(query string, args ...any) *sql.Row {
	return c.conn.QueryRowContext(c.ctx, query, args...)
}

func (c connQE) Prepare(query string) (*sql.Stmt, error) {
	return c.conn.PrepareContext(c.ctx, query)
}

type Q struct {
	qe                      queryExecer
	path                    string
	diag                    *diag.Log
	readWorkspace, readReal string
	isV157                  bool
}

// IsSchema157 reports whether this query handle targets a schema v157 database
// (external-content FTS5 backed by chunk_meta).
func (q Q) IsSchema157() bool {
	return q.isV157
}

// ForSessionReads scopes recovery (including the brief's independent reads)
// and indexed material to the requested workspace without changing the DB handle.
func (q Q) ForSessionReads(root pathutil.ConfirmedRoot) Q {
	q.readWorkspace = normalizeWorktreeForMatch(string(root.Logical()))
	q.readReal = normalizeWorktreeForMatch(string(root.Real()))
	return q
}

// The host can open a workspace via a junction while the Hook records the real path.
// Match only these two names, never resolve an arbitrary stored row as a new root.
func (q Q) matchesWorktree(raw, normalized string) bool {
	row := normalizeWorktreeForMatch(raw)
	return row == normalized || (normalized == q.readWorkspace && q.readReal != "" && row == q.readReal)
}

type DB struct {
	Q
	raw  *sql.DB
	prof Profile
}

type Tx struct {
	Q
}

func (db *DB) Close() error {
	if db == nil || db.raw == nil {
		return nil
	}
	return db.raw.Close()
}

func (db *DB) DBPath() string {
	if db == nil {
		return ""
	}
	return db.path
}

// IsSchema157 reports whether the database uses schema v157
// (external-content FTS5 backed by chunk_meta).
func (db *DB) IsSchema157() bool {
	if db == nil {
		return false
	}
	return db.isV157
}

func (db *DB) SetDiag(l *diag.Log) {
	if db != nil {
		db.diag = l
	}
}

func (db *DB) IntegrityCheck() (string, error) {
	if db == nil || db.raw == nil {
		return "", errors.New("store: db is closed")
	}
	var res string
	if err := db.raw.QueryRow("PRAGMA integrity_check").Scan(&res); err != nil {
		return "", err
	}
	return res, nil
}

// Update executes fn inside a BEGIN IMMEDIATE transaction, retrying SQLITE_BUSY with 15*(n+1)ms + jitter.
func (db *DB) Update(ctx context.Context, fn func(*Tx) error) error {
	if db == nil || db.raw == nil {
		return errors.New("store: db is closed")
	}
	maxAttempts := 5
	if db.prof == HookProfile {
		maxAttempts = 2
	}
	var lastErr error
	for attempt := 0; attempt < maxAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := db.runImmediateOnce(ctx, fn)
		if err == nil {
			return nil
		}
		lastErr = err
		if !isBusyError(err) || attempt == maxAttempts-1 {
			return err
		}
		wait := time.Duration(15*(attempt+1)+rand.Intn(15)) * time.Millisecond
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
	return lastErr
}

func (db *DB) UpdateOnce(ctx context.Context, fn func(*Tx) error) error {
	if db == nil || db.raw == nil {
		return errors.New("store: db is closed")
	}
	return db.runImmediateOnce(ctx, fn)
}

func (db *DB) runImmediateOnce(ctx context.Context, fn func(*Tx) error) error {
	conn, err := db.raw.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()

	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return err
	}

	tx := &Tx{
		Q: Q{
			qe:     connQE{ctx: ctx, conn: conn},
			path:   db.path,
			diag:   db.diag,
			isV157: db.isV157,
		},
	}

	if err := fn(tx); err != nil {
		_, _ = conn.ExecContext(context.Background(), "ROLLBACK")
		return err
	}

	if _, err := conn.ExecContext(ctx, "COMMIT"); err != nil {
		_, _ = conn.ExecContext(context.Background(), "ROLLBACK")
		return err
	}
	return nil
}

func (db *DB) retryBusy(fn func() error) error {
	maxAttempts := 5
	if db.prof == HookProfile {
		maxAttempts = 2
	}
	var lastErr error
	for attempt := 0; attempt < maxAttempts; attempt++ {
		err := fn()
		if err == nil {
			return nil
		}
		lastErr = err
		if !isBusyError(err) || attempt == maxAttempts-1 {
			return err
		}
		time.Sleep(time.Duration(15*(attempt+1)+rand.Intn(15)) * time.Millisecond)
	}
	return lastErr
}

func isBusyError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "sqlite_busy") ||
		strings.Contains(msg, "sqlite_locked") ||
		strings.Contains(msg, "database is locked") ||
		strings.Contains(msg, "database table is locked")
}
