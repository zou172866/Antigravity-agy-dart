package sqlite

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/ncruces/go-sqlite3/driver"
	"github.com/ncruces/go-sqlite3/ext/fts5"
)

// BackupTo creates a clean, consistent, WAL-free snapshot of srcPath at dstPath
// using SQLite's VACUUM INTO without mutating srcPath. It refuses to overwrite
// an existing dstPath or any of its SQLite sidecars (-wal, -shm, -journal).
func BackupTo(srcPath, dstPath string, busyTimeout time.Duration) error {
	if strings.TrimSpace(srcPath) == "" {
		return errors.New("sqlite: backup: empty source path")
	}
	if strings.TrimSpace(dstPath) == "" {
		return errors.New("sqlite: backup: empty destination path")
	}
	if isMemoryOrURIPath(srcPath) {
		return fmt.Errorf("sqlite: backup: unsupported source path %q", srcPath)
	}
	if isMemoryOrURIPath(dstPath) {
		return fmt.Errorf("sqlite: backup: unsupported destination path %q", dstPath)
	}

	srcAbs, err := filepath.Abs(srcPath)
	if err != nil {
		return fmt.Errorf("sqlite: backup: abs source %q: %w", srcPath, err)
	}
	dstAbs, err := filepath.Abs(dstPath)
	if err != nil {
		return fmt.Errorf("sqlite: backup: abs destination %q: %w", dstPath, err)
	}
	srcAbs = filepath.Clean(srcAbs)
	dstAbs = filepath.Clean(dstAbs)

	srcInfo, err := os.Stat(srcAbs)
	if err != nil {
		return fmt.Errorf("sqlite: backup: stat source %q: %w", srcAbs, err)
	}
	if srcInfo.IsDir() {
		return fmt.Errorf("sqlite: backup: source %q is a directory", srcAbs)
	}

	if same, err := sameBackupTarget(srcAbs, dstAbs, srcInfo); err != nil {
		return err
	} else if same {
		return fmt.Errorf("sqlite: backup: source and destination refer to the same file %q", srcAbs)
	}

	if err := ensureNoExistingBackupTarget(dstAbs); err != nil {
		return err
	}

	dstDir := filepath.Dir(dstAbs)
	if dstDir != "" && dstDir != "." {
		if err := os.MkdirAll(dstDir, 0o755); err != nil {
			return fmt.Errorf("sqlite: backup: mkdir %q: %w", dstDir, err)
		}
	}

	tmpFile, err := os.CreateTemp(dstDir, ".backup-*.tmp")
	if err != nil {
		return fmt.Errorf("sqlite: backup: create temp file in %q: %w", dstDir, err)
	}
	tmpPath := tmpFile.Name()
	if err := tmpFile.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("sqlite: backup: close temp file %q: %w", tmpPath, err)
	}
	cleanupTemp := true
	defer func() {
		if cleanupTemp {
			_ = removeBackupTempFiles(tmpPath)
		}
	}()

	// Open source with ?mode=ro (no PRAGMA query_only=ON) so VACUUM INTO can write
	// to the unique temp file while the source database file remains strictly read-only.
	srcURI := "file:" + escapeSQLiteURIPath(srcAbs) + "?mode=ro"
	srcDB, err := driver.Open(srcURI, fts5.Register)
	if err != nil {
		return fmt.Errorf("sqlite: backup: open source %q: %w", srcAbs, err)
	}
	srcDB.SetMaxOpenConns(1)
	srcDB.SetMaxIdleConns(1)
	timeout := busyTimeout
	if timeout <= 0 {
		timeout = defaultBusyTimeout
	}
	_, _ = srcDB.Exec(fmt.Sprintf("PRAGMA busy_timeout = %d; PRAGMA temp_store = MEMORY;", max(timeout.Milliseconds(), 1)))
	defer func() {
		if srcDB != nil {
			_ = srcDB.Close()
		}
	}()

	// VACUUM INTO requires its target file not to exist; remove our reserved placeholder
	// immediately before executing VACUUM INTO.
	if err := os.Remove(tmpPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("sqlite: backup: prepare temp path %q: %w", tmpPath, err)
	}

	if _, err := srcDB.Exec("VACUUM INTO ?", tmpPath); err != nil {
		_ = srcDB.Close()
		srcDB = nil
		return fmt.Errorf("sqlite: backup: VACUUM INTO %q: %w", tmpPath, err)
	}

	if err := srcDB.Close(); err != nil {
		srcDB = nil
		return fmt.Errorf("sqlite: backup: close source %q: %w", srcAbs, err)
	}
	srcDB = nil

	if _, err := os.Stat(tmpPath); err != nil {
		return fmt.Errorf("sqlite: backup: verify temp snapshot %q: %w", tmpPath, err)
	}
	for _, sidecar := range []string{tmpPath + "-wal", tmpPath + "-shm", tmpPath + "-journal"} {
		if err := os.Remove(sidecar); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("sqlite: backup: remove temp sidecar %q: %w", sidecar, err)
		}
	}
	if err := syncBackupFile(tmpPath); err != nil {
		return fmt.Errorf("sqlite: backup: sync temp snapshot %q: %w", tmpPath, err)
	}

	if err := ensureNoExistingBackupTarget(dstAbs); err != nil {
		return err
	}
	if err := os.Link(tmpPath, dstAbs); err != nil {
		return fmt.Errorf("sqlite: backup: publish %q -> %q: %w", tmpPath, dstAbs, err)
	}
	_ = os.Remove(tmpPath)
	cleanupTemp = false

	if _, err := os.Stat(dstAbs); err != nil {
		return fmt.Errorf("sqlite: backup: verify snapshot %q: %w", dstAbs, err)
	}
	return nil
}

func isMemoryOrURIPath(p string) bool {
	return p == ":memory:" || strings.HasPrefix(p, "file:")
}

func ensureNoExistingBackupTarget(base string) error {
	for _, p := range []string{base, base + "-wal", base + "-shm", base + "-journal"} {
		if _, err := os.Lstat(p); err == nil {
			return fmt.Errorf("sqlite: backup: refusing to overwrite existing path %q: %w", p, os.ErrExist)
		} else if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("sqlite: backup: stat destination %q: %w", p, err)
		}
	}
	return nil
}

func sameBackupTarget(srcAbs, dstAbs string, srcInfo os.FileInfo) (bool, error) {
	if equalCleanPath(srcAbs, dstAbs) {
		return true, nil
	}
	if dstInfo, err := os.Stat(dstAbs); err == nil {
		if dstInfo.IsDir() {
			return false, fmt.Errorf("sqlite: backup: destination %q is a directory", dstAbs)
		}
		if os.SameFile(srcInfo, dstInfo) {
			return true, nil
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return false, fmt.Errorf("sqlite: backup: stat destination %q: %w", dstAbs, err)
	}

	srcReal, srcErr := filepath.EvalSymlinks(srcAbs)
	dstReal, dstErr := evalPathAllowMissing(dstAbs)
	if srcErr == nil && dstErr == nil && equalCleanPath(srcReal, dstReal) {
		return true, nil
	}
	return false, nil
}

func evalPathAllowMissing(p string) (string, error) {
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

func equalCleanPath(a, b string) bool {
	a = filepath.Clean(a)
	b = filepath.Clean(b)
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func syncBackupFile(path string) error {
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

func removeBackupTempFiles(base string) error {
	var firstErr error
	for _, p := range []string{base, base + "-wal", base + "-shm", base + "-journal"} {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}
