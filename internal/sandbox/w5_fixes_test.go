package sandbox

import (
	"runtime"
	"sync"
	"testing"
	"time"
)

type gatedSnapshotSink struct {
	mu          sync.Mutex
	saved       map[string]string
	inSave      chan struct{}
	releaseSave chan struct{}
	discarded   []string
	once        sync.Once
}

func (g *gatedSnapshotSink) SaveSnapshot(id, label, content string) error {
	g.once.Do(func() { close(g.inSave) })
	<-g.releaseSave
	g.mu.Lock()
	g.saved[id] = content
	g.mu.Unlock()
	return nil
}

func (g *gatedSnapshotSink) DiscardSnapshot(id string) error {
	g.mu.Lock()
	delete(g.saved, id)
	g.discarded = append(g.discarded, id)
	g.mu.Unlock()
	return nil
}

func TestExecutionSnapshotFlushDiscardRace(t *testing.T) {
	sink := &gatedSnapshotSink{
		saved:       make(map[string]string),
		inSave:      make(chan struct{}),
		releaseSave: make(chan struct{}),
	}
	snap := NewExecutionSnapshot(sink)
	snap.Push("stdout", []byte("partial output line\n"))

	flushDone := make(chan struct{})
	go func() {
		defer close(flushDone)
		snap.Flush()
	}()
	<-sink.inSave

	discardDone := make(chan struct{})
	go func() {
		defer close(discardDone)
		snap.Discard()
	}()

	time.Sleep(25 * time.Millisecond)
	close(sink.releaseSave)
	<-flushDone
	<-discardDone

	sink.mu.Lock()
	remaining := len(sink.saved)
	sink.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("orphaned snapshot left after Flush/Discard race: remaining=%d", remaining)
	}
}

func TestBuildSpecFallsBackFromNonPOSIXShell(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell selection test")
	}
	dir := t.TempDir()
	for _, tc := range []struct {
		shell string
		want  string
	}{
		{"/usr/bin/fish", "/bin/sh"},
		{"/bin/csh", "/bin/sh"},
		{"/usr/bin/tcsh", "/bin/sh"},
		{"/usr/bin/nu", "/bin/sh"},
		{"/usr/bin/pwsh", "/bin/sh"},
		{"/bin/bash", "/bin/bash"},
		{"/bin/sh", "/bin/sh"},
	} {
		spec, cleanup, err := buildSpec(Job{Code: "echo ok"}, dir, []string{"SHELL=" + tc.shell}, 0, 1024, 1024)
		if cleanup != nil {
			defer cleanup()
		}
		if err != nil {
			t.Fatalf("buildSpec(SHELL=%s): %v", tc.shell, err)
		}
		if spec.Path != tc.want {
			t.Errorf("buildSpec(SHELL=%s).Path = %q, want %q", tc.shell, spec.Path, tc.want)
		}
	}
}
