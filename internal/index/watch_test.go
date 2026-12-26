package index

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"agy-dart/internal/pathutil"
)

func waitUntil(t *testing.T, timeout time.Duration, check func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if check() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !check() {
		t.Fatalf("condition not satisfied within %v", timeout)
	}
}

func TestWorkspaceWatcherO1SyncAndExternalEvents(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "watched-repo")
	if err := os.MkdirAll(filepath.Join(dir, "pkg"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, ".agents", "skills"), 0o755); err != nil {
		t.Fatal(err)
	}
	aPath := filepath.Join(dir, "pkg", "a.go")
	if err := os.WriteFile(aPath, []byte("package pkg\nconst InitToken = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	ws, err := buildWorkspaceInternal(pathutil.Abs(dir), DefaultFullBudgetBytes, true)
	if err != nil {
		t.Fatal(err)
	}
	closed := false
	defer func() {
		if !closed {
			ws.Close()
		}
	}()

	if runtime.GOOS == "windows" && ws.watcher == nil {
		t.Fatalf("expected active dirWatcher on Windows")
	}

	// No-op Sync should not bump generation or read files.
	if err := ws.Sync(); err != nil {
		t.Fatal(err)
	}
	if ws.Generation() != 1 || ws.syncFileReads.Load() != 0 {
		t.Fatalf("expected no-op Sync gen=1 reads=0, got gen=%d reads=%d", ws.Generation(), ws.syncFileReads.Load())
	}

	// Noise inside .git/ must not bump generation or trigger reads.
	if err := os.WriteFile(filepath.Join(dir, ".git", "index.lock"), []byte("lock"), 0o644); err != nil {
		t.Fatal(err)
	}
	time.Sleep(40 * time.Millisecond)
	if err := ws.Sync(); err != nil {
		t.Fatal(err)
	}
	if ws.Generation() != 1 {
		t.Fatalf("expected .git noise to keep gen=1, got %d", ws.Generation())
	}

	// External file modification.
	if err := os.WriteFile(aPath, []byte("package pkg\nconst UpdatedTokenXYZ = 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		_ = ws.Sync()
		cands, ok := ws.LookupCandidates("UpdatedTokenXYZ", true)
		return ok && len(cands) == 1
	})

	// External file creation inside .agents/.
	skillPath := filepath.Join(dir, ".agents", "skills", "new_skill.md")
	if err := os.WriteFile(skillPath, []byte("# Skill\nAgentSkillMarker99\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		_ = ws.Sync()
		_, ok := ws.LookupByRel(".agents/skills/new_skill.md")
		return ok
	})

	// External file deletion.
	if err := os.Remove(skillPath); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		_ = ws.Sync()
		fid, ok := ws.LookupByRel(".agents/skills/new_skill.md")
		if !ok {
			return true
		}
		snaps := ws.FilesSnapshot()
		return snaps[fid].Size < 0
	})

	// Directory rename falls back cleanly to full walk.
	renamedDir := filepath.Join(dir, "pkg_renamed")
	if err := os.Rename(filepath.Join(dir, "pkg"), renamedDir); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		_ = ws.Sync()
		_, okNew := ws.LookupByRel("pkg_renamed/a.go")
		if !okNew {
			return false
		}
		fidOld, okOld := ws.LookupByRel("pkg/a.go")
		return !okOld || ws.FilesSnapshot()[fidOld].Size < 0
	})

	// Forced overflow falls back cleanly to full walk and discovers changes.
	overflowFile := filepath.Join(renamedDir, "after_overflow.go")
	if err := os.WriteFile(overflowFile, []byte("package pkg\nconst OverflowMarker42 = 42\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if ws.watcher != nil {
		ws.watcher.markOverflow()
	}
	if err := ws.Sync(); err != nil {
		t.Fatal(err)
	}
	if _, ok := ws.LookupByRel("pkg_renamed/after_overflow.go"); !ok {
		t.Fatalf("expected full walk fallback after overflow to index after_overflow.go")
	}

	// Close must immediately release the Windows directory handle so RemoveAll succeeds.
	ws.Close()
	closed = true
	if err := os.RemoveAll(dir); err != nil {
		t.Fatalf("expected RemoveAll to succeed immediately after ws.Close(): %v", err)
	}
}

func TestPoolEnableWatchAndCloseReleasesHandles(t *testing.T) {
	dir1 := filepath.Join(t.TempDir(), "ws1")
	dir2 := filepath.Join(t.TempDir(), "ws2")
	for _, d := range []string{dir1, dir2} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "main.go"), []byte("package main\nfunc Main() {}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	pool := NewPool(1, DefaultFullBudgetBytes)
	pool.EnableWatch()

	ws1, err := pool.GetOrBuild(pathutil.Abs(dir1))
	if err != nil || ws1 == nil {
		t.Fatalf("GetOrBuild dir1 failed: %v", err)
	}
	// Evict ws1 by loading dir2 (maxCount=1); dir1 handle must be released immediately.
	ws2, err := pool.GetOrBuild(pathutil.Abs(dir2))
	if err != nil || ws2 == nil {
		t.Fatalf("GetOrBuild dir2 failed: %v", err)
	}
	if err := os.RemoveAll(dir1); err != nil {
		t.Fatalf("expected evicted ws1 dir to be removable immediately: %v", err)
	}

	pool.Close()
	if err := os.RemoveAll(dir2); err != nil {
		t.Fatalf("expected closed pool ws2 dir to be removable immediately: %v", err)
	}
}

func TestWorkspaceSyncImmediateStatSweepAfterDelete(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "stat-sweep")
	if err := os.MkdirAll(filepath.Join(dir, "lib"), 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "lib", "g.txt")
	if err := os.WriteFile(target, []byte("zqbravo zqdelta\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ws, err := buildWorkspaceInternal(pathutil.Abs(dir), DefaultFullBudgetBytes, true)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()

	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}
	if err := ws.Sync(); err != nil {
		t.Fatal(err)
	}
	if fid, ok := ws.LookupByRel("lib/g.txt"); ok && ws.FilesSnapshot()[fid].Size >= 0 {
		t.Fatalf("expected immediate Sync after delete to drop lib/g.txt without waiting for watcher")
	}
}

func TestWorkspaceWatcherExternalIgnoreAndIdenticalStatWrite(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "watched-ignore")
	if err := os.MkdirAll(filepath.Join(dir, ".git", "info"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, ".agents"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Hidden dot-dir ignore file must not trigger rebuild loops.
	if err := os.WriteFile(filepath.Join(dir, ".agents", ".gitignore"), []byte("ignored_in_agents.txt\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	aPath := filepath.Join(dir, "alpha.txt")
	bPath := filepath.Join(dir, "bravo.txt")
	if err := os.WriteFile(aPath, []byte("firstword"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bPath, []byte("bravoword"), 0o644); err != nil {
		t.Fatal(err)
	}
	origInfo, err := os.Stat(aPath)
	if err != nil {
		t.Fatal(err)
	}

	ws, err := buildWorkspaceInternal(pathutil.Abs(dir), DefaultFullBudgetBytes, true)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()

	// Clean Sync with .agents/.gitignore present must not rebuild.
	gen0 := ws.Generation()
	if err := ws.Sync(); err != nil {
		t.Fatal(err)
	}
	if ws.Generation() != gen0 {
		t.Fatalf("expected .agents/.gitignore not to cause rebuild loop: gen=%d want=%d", ws.Generation(), gen0)
	}

	// Identical-stat overwrite while watcher is active.
	time.Sleep(25 * time.Millisecond)
	if err := os.WriteFile(aPath, []byte("otherword"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(aPath, origInfo.ModTime(), origInfo.ModTime()); err != nil {
		t.Fatal(err)
	}
	if err := ws.Sync(); err != nil {
		t.Fatal(err)
	}
	if cands, ok := ws.LookupCandidates("otherword", true); !ok || len(cands) != 1 {
		t.Fatalf("watcher Sync missed identical-stat overwrite: ok=%v cands=%v", ok, cands)
	}

	// External .git/info/exclude creation and deletion while watcher is active.
	excludePath := filepath.Join(dir, ".git", "info", "exclude")
	if err := os.WriteFile(excludePath, []byte("bravo.txt\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ws.Sync(); err != nil {
		t.Fatal(err)
	}
	if _, ok := ws.LookupByRel("bravo.txt"); ok {
		t.Fatal("expected bravo.txt excluded after .git/info/exclude creation under active watcher")
	}
	if err := os.Remove(excludePath); err != nil {
		t.Fatal(err)
	}
	if err := ws.Sync(); err != nil {
		t.Fatal(err)
	}
	if _, ok := ws.LookupByRel("bravo.txt"); !ok {
		t.Fatal("expected bravo.txt restored after .git/info/exclude deletion under active watcher")
	}

	// External .gitignore creation and preserved-mtime edit while watcher is active.
	giPath := filepath.Join(dir, ".gitignore")
	if err := os.WriteFile(giPath, []byte("bravo.txt\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	giOrig, err := os.Stat(giPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := ws.Sync(); err != nil {
		t.Fatal(err)
	}
	if _, ok := ws.LookupByRel("bravo.txt"); ok {
		t.Fatal("expected bravo.txt excluded after .gitignore creation under active watcher")
	}
	time.Sleep(25 * time.Millisecond)
	if err := os.WriteFile(giPath, []byte("alpha.txt\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(giPath, giOrig.ModTime(), giOrig.ModTime()); err != nil {
		t.Fatal(err)
	}
	if err := ws.Sync(); err != nil {
		t.Fatal(err)
	}
	if _, ok := ws.LookupByRel("alpha.txt"); ok {
		t.Fatal("expected alpha.txt excluded after preserved-mtime .gitignore edit under active watcher")
	}
	if _, ok := ws.LookupByRel("bravo.txt"); !ok {
		t.Fatal("expected bravo.txt restored after preserved-mtime .gitignore edit under active watcher")
	}
}
