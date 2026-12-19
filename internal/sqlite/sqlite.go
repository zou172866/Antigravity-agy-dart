package sqlite

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ncruces/go-sqlite3/driver"
	"github.com/ncruces/go-sqlite3/ext/fts5"
)

const defaultBusyTimeout = 5 * time.Second

type Options struct {
	ReadOnly    bool
	BusyTimeout time.Duration
}

// Open returns a *sql.DB backed by ncruces/go-sqlite3 with FTS5 registered.
// Writer pools (ReadOnly: false) are pinned to MaxOpenConns(1) so concurrent
// goroutines serialize cleanly without SQLITE_BUSY write-lock contention.
func Open(path string, o Options) (*sql.DB, error) {
	isMemory := path == ":memory:" || strings.HasPrefix(path, "file::memory:")
	isURI := strings.HasPrefix(path, "file:")

	if o.ReadOnly {
		if !isMemory && !isURI {
			if _, err := os.Stat(path); err != nil {
				return nil, fmt.Errorf("sqlite: open readonly %q: %w", path, err)
			}
			abs, err := filepath.Abs(path)
			if err != nil {
				return nil, fmt.Errorf("sqlite: abs %q: %w", path, err)
			}
			path = "file:" + escapeSQLiteURIPath(abs) + "?mode=ro"
		} else if isURI && !isMemory && !strings.Contains(path, "mode=") {
			sep := "?"
			if strings.Contains(path, "?") {
				sep = "&"
			}
			path = path + sep + "mode=ro"
		}
	} else if !isMemory && !isURI {
		if dir := filepath.Dir(path); dir != "" && dir != "." {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return nil, fmt.Errorf("sqlite: mkdir %q: %w", dir, err)
			}
		}
	}

	db, err := driver.Open(path, fts5.Register)
	if err != nil {
		return nil, fmt.Errorf("sqlite: open %q: %w", path, err)
	}

	timeout := o.BusyTimeout
	if timeout <= 0 {
		timeout = defaultBusyTimeout
	}
	timeoutMs := timeout.Milliseconds()
	if timeoutMs <= 0 {
		timeoutMs = 1
	}

	if o.ReadOnly {
		db.SetMaxOpenConns(1)
		db.SetMaxIdleConns(1)
		if _, err := db.Exec(fmt.Sprintf("PRAGMA busy_timeout = %d", timeoutMs)); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("sqlite: busy_timeout: %w", err)
		}
		if _, err := db.Exec("PRAGMA query_only = ON"); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("sqlite: query_only: %w", err)
		}
		return db, nil
	}

	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)

	if _, err := db.Exec(fmt.Sprintf("PRAGMA busy_timeout = %d", timeoutMs)); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("sqlite: busy_timeout: %w", err)
	}

	if !isMemory {
		var mode string
		if err := db.QueryRow("PRAGMA journal_mode").Scan(&mode); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("sqlite: query journal_mode: %w", err)
		}
		if !strings.EqualFold(mode, "wal") {
			if _, err := db.Exec("PRAGMA journal_mode = WAL"); err != nil {
				_ = db.Close()
				return nil, fmt.Errorf("sqlite: set journal_mode=WAL: %w", err)
			}
		}
	}

	if _, err := db.Exec("PRAGMA synchronous = NORMAL"); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("sqlite: synchronous=NORMAL: %w", err)
	}
	if _, err := db.Exec("PRAGMA wal_autocheckpoint = 250"); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("sqlite: wal_autocheckpoint: %w", err)
	}

	return db, nil
}

func escapeSQLiteURIPath(p string) string {
	s := filepath.ToSlash(p)
	s = strings.ReplaceAll(s, "%", "%25")
	s = strings.ReplaceAll(s, "?", "%3F")
	s = strings.ReplaceAll(s, "#", "%23")
	return s
}
