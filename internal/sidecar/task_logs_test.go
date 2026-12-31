package sidecar

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"agy-dart/internal/config"
)

func TestDashboardTaskLogActivity(t *testing.T) {
	home := t.TempDir()
	env := config.MapEnv{HomeDir: home, CwdDir: home, Vars: map[string]string{
		"AGY_DART_WATCHDOG_TASK_LOG_WARN_BYTES": "50", "AGY_DART_WATCHDOG_TASK_LOG_CRITICAL_BYTES": "100",
	}}
	cfg := config.Load(env)
	dir := filepath.Join(home, ".gemini", "antigravity-ide", "brain", "one", ".system_generated", "tasks")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "task-42.log")
	if err := os.WriteFile(file, make([]byte, 110), 0600); err != nil {
		t.Fatal(err)
	}
	var monitor taskLogMonitor
	start := time.Now()
	check := func(second int, id, severity, state string) {
		t.Helper()
		got := monitor.check(env, id, cfg, start.Add(time.Duration(second)*time.Second))
		if severity == "" {
			if got != nil {
				t.Fatalf("unexpected alert %d: %+v", second, got)
			}
		} else if got == nil || got.FileName != "task-42.log" || got.ConversationID != id || got.Severity != severity || got.State != state {
			t.Fatalf("at %ds wanted %s %s, got %+v", second, severity, state, got)
		}
	}
	check(0, "one", "", "") // A large but static file is normal.
	if err := os.Truncate(file, 111); err != nil {
		t.Fatal(err)
	}
	check(5, "one", "", "")
	check(10, "one", "warn", "growing")
	check(11, "other", "", "")
	if err := os.Truncate(file, 112); err != nil {
		t.Fatal(err)
	}
	check(20, "one", "critical", "growing")
	check(30, "one", "", "")
	next := start.Add(time.Minute)
	if err := os.Chtimes(file, next, next); err != nil {
		t.Fatal(err)
	}
	check(40, "one", "warn", "suspected_rewrite")
	cfg.WatchdogTaskLogWarnBytes, cfg.WatchdogTaskLogCriticalBytes = 0, 0
	check(41, "one", "", "")
}

func TestTaskLogRotationKeepsAnOlderActiveTaskVisible(t *testing.T) {
	dir := t.TempDir()
	for i := 1; i <= 161; i++ {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("task-%d.log", i)), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	var session taskLogSession
	sweep := func() {
		session.sample(root, "one", 10, 0)
		session.sample(root, "one", 10, 0)
	}
	sweep()
	if err := os.Truncate(filepath.Join(dir, "task-1.log"), 10); err != nil {
		t.Fatal(err)
	}
	sweep()
	for i := 0; i < 2; i++ {
		if got := session.alert; got == nil || got.FileName != "task-1.log" || got.Severity != "warn" {
			t.Fatalf("older task missed on poll %d: %+v", i, got)
		}
		session.sample(root, "one", 10, 0)
	}
	if session.alert != nil {
		t.Fatal("inactive log still visible after resampling")
	}
}
