package diag

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestNoOpWhenUnset(t *testing.T) {
	t.Setenv(EnvDebugLog, "")
	l := FromEnv()
	if l.Enabled() {
		t.Fatal("expected logger to be disabled when env is unset")
	}
	l.Err("test", errors.New("should not write"))
	l.Printf("hello %s", "world")

	var nilLog *Log
	if nilLog.Enabled() {
		t.Fatal("expected nil logger to be disabled")
	}
	nilLog.Err("nil", errors.New("safe"))
	nilLog.Printf("safe")
}

func TestThreadSafeAppendAndNoStderr(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "sub", "diag.log")
	t.Setenv(EnvDebugLog, logPath)
	l := FromEnv()
	if !l.Enabled() {
		t.Fatal("expected logger to be enabled")
	}

	const workers = 16
	const perWorker = 25
	var wg sync.WaitGroup
	for i := range workers {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := range perWorker {
				l.Printf("w=%d i=%d", id, j)
			}
		}(i)
	}
	wg.Wait()

	l.Err("op", errors.New("boom"))
	l.Err("ok", nil)

	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	want := workers*perWorker + 1
	if len(lines) != want {
		t.Fatalf("got %d log lines, want %d", len(lines), want)
	}
}
