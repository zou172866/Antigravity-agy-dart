package diag

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const EnvDebugLog = "AGY_DART_DEBUG_LOG"

// Log is an opt-in, thread-safe, file-only diagnostic logger.
// When disabled (empty path or nil receiver), all methods are no-ops.
// It never writes to stderr or stdout.
type Log struct {
	mu   sync.Mutex
	path string
}

func New(path string) *Log {
	return &Log{path: path}
}

func FromEnv() *Log {
	return New(os.Getenv(EnvDebugLog))
}

func (l *Log) Enabled() bool {
	return l != nil && l.path != ""
}

func (l *Log) Err(where string, err error) {
	if err == nil || !l.Enabled() {
		return
	}
	l.writeLine(fmt.Sprintf("%s: %v", where, err))
}

func (l *Log) Printf(format string, args ...any) {
	if !l.Enabled() {
		return
	}
	l.writeLine(fmt.Sprintf(format, args...))
}

func (l *Log) writeLine(msg string) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if dir := filepath.Dir(l.path); dir != "" && dir != "." {
		_ = os.MkdirAll(dir, 0o755)
	}
	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	defer f.Close()

	ts := time.Now().UTC().Format(time.RFC3339Nano)
	_, _ = fmt.Fprintf(f, "%s %s\n", ts, msg)
}
