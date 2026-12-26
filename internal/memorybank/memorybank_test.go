package memorybank

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agy-dart/internal/identity"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/store"
)

func TestUpdateWithCASAndConflictDetection(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "mem")
	bank, err := New(dir, WithWorkspace("demo-repo", "0123456789ab"))
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	res, err := bank.WriteTopic("decisions", nil, func(st FileState) (string, bool, error) {
		if st.Exists {
			t.Fatal("expected file not to exist initially")
		}
		return "# Decisions\n\n- Use Go 1.26.\n", true, nil
	})
	if err != nil {
		t.Fatalf("first WriteTopic: %v", err)
	}
	if !res.Changed || res.Rev != 1 {
		t.Fatalf("expected Changed=true Rev=1, got %+v", res)
	}

	staleRev := 0
	_, err = bank.WriteTopic("decisions", &staleRev, func(st FileState) (string, bool, error) {
		return "overwrite", true, nil
	})
	if !errors.Is(err, ErrCASConflict) {
		t.Fatalf("expected ErrCASConflict, got %v", err)
	}
	var casErr *CASConflictError
	if !errors.As(err, &casErr) || casErr.ExpectedRev != 0 || casErr.ActualRev != 1 {
		t.Fatalf("unexpected CASConflictError details: %+v", casErr)
	}

	rev1 := 1
	res2, err := bank.WriteTopic("decisions", &rev1, func(st FileState) (string, bool, error) {
		return st.Body + "- Confirmed SQLite FTS5.\n", true, nil
	})
	if err != nil {
		t.Fatalf("second WriteTopic: %v", err)
	}
	if res2.Rev != 2 {
		t.Fatalf("expected Rev=2, got %d", res2.Rev)
	}
}

func TestSecretRedactionOnPersist(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "mem")
	bank, err := New(dir)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	fakeKey := "sk-ant-api03-abcdefghijklmnopqrstuvwxyz0123456789"
	res, err := bank.WriteIndex(nil, func(FileState) (string, bool, error) {
		return "# Index\n\ntoken=" + fakeKey + "\n", true, nil
	})
	if err != nil {
		t.Fatalf("WriteIndex: %v", err)
	}
	if res.Redactions == 0 {
		t.Fatalf("expected Redactions > 0, got %d", res.Redactions)
	}

	raw, err := os.ReadFile(filepath.Join(dir, IndexFilename))
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if strings.Contains(string(raw), fakeKey) {
		t.Fatalf("secret leaked to disk: %s", string(raw))
	}
	if !strings.Contains(string(raw), "[REDACTED:ANTHROPIC_KEY]") {
		t.Fatalf("expected redaction marker in file: %s", string(raw))
	}
}

func TestStaleLockReclaimDeadPID(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "mem")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}

	now := time.Unix(1_700_000_000, 0)
	lockPath := filepath.Join(dir, LockFilename)
	stalePayload, _ := json.Marshal(lockPayload{
		PID:        999999,
		Token:      "deadtoken123",
		AcquiredAt: now.Add(-5 * time.Second).UnixMilli(),
	})
	if err := os.WriteFile(lockPath, stalePayload, 0o600); err != nil {
		t.Fatal(err)
	}

	bank, err := New(
		dir,
		WithClock(func() time.Time { return now }),
		WithAliveFunc(func(pid int) bool { return false }),
		WithStalePIDGrace(1*time.Second),
		WithLockTimeout(500*time.Millisecond),
	)
	if err != nil {
		t.Fatal(err)
	}

	res, err := bank.WriteIndex(nil, func(FileState) (string, bool, error) {
		return "# Reclaimed\n", true, nil
	})
	if err != nil {
		t.Fatalf("expected stale lock reclaim to succeed, got %v", err)
	}
	if !res.Changed || res.Rev != 1 {
		t.Fatalf("unexpected WriteIndex result: %+v", res)
	}
	if _, err := os.Stat(lockPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected lock file to be cleaned up after release, stat err=%v", err)
	}
}

func TestSyncToFTSIncrementalAndSearchable(t *testing.T) {
	tmp := t.TempDir()
	memDir := filepath.Join(tmp, "mem")
	dbPath := pathutil.Abs(filepath.Join(tmp, "context.db"))

	db, err := store.Open(dbPath, store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer db.Close()

	bank, err := New(memDir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bank.WriteIndex(nil, func(FileState) (string, bool, error) {
		return "# Memory Index\n\n- Topic: [pitfalls](topics/pitfalls.md)\n", true, nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := bank.WriteTopic("pitfalls", nil, func(FileState) (string, bool, error) {
		return "## Pitfalls\n\nAvoid calling os.Exit inside MCP stdio handlers.\n", true, nil
	}); err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	sess := identity.SessionID("memory:testws")

	sync1, err := bank.SyncToFTS(ctx, db, sess)
	if err != nil {
		t.Fatalf("SyncToFTS #1: %v", err)
	}
	if sync1.Indexed != 2 || sync1.Unchanged != 0 {
		t.Fatalf("expected Indexed=2 Unchanged=0, got %+v", sync1)
	}

	sync2, err := bank.SyncToFTS(ctx, db, sess)
	if err != nil {
		t.Fatalf("SyncToFTS #2: %v", err)
	}
	if sync2.Indexed != 0 || sync2.Unchanged != 2 {
		t.Fatalf("expected Indexed=0 Unchanged=2, got %+v", sync2)
	}

	sr, err := db.Q.Search(store.SearchQuery{
		Queries:   []string{"os.Exit"},
		SessionID: sess,
		Scope:     "session",
	})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(sr.Hits) == 0 {
		t.Fatalf("expected FTS5 hit for memory bank note, got 0 hits")
	}
}

func TestAuditAndConsolidate(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "mem")
	bank, err := New(dir, WithMaxTopicBytes(4096))
	if err != nil {
		t.Fatal(err)
	}

	dupBody := "## Auto-Distilled Entries\n\n" +
		"<!-- entry:abcdef012345 slot:one -->\n- First note\n\n" +
		"<!-- entry:abcdef012345 slot:one -->\n- First note\n"

	if _, err := bank.WriteTopic("sessions", nil, func(FileState) (string, bool, error) {
		return dupBody, true, nil
	}); err != nil {
		t.Fatal(err)
	}

	audit, err := bank.Audit()
	if err != nil {
		t.Fatalf("Audit: %v", err)
	}
	if !audit.NeedsConsolidation || len(audit.Topics) != 1 || audit.Topics[0].DuplicateEntries != 1 {
		t.Fatalf("unexpected audit report: %+v", audit)
	}

	dry, err := bank.Consolidate(true)
	if err != nil {
		t.Fatalf("Consolidate(dryRun): %v", err)
	}
	if !dry.Changed || dry.RemovedCount != 1 {
		t.Fatalf("unexpected dry-run consolidate: %+v", dry)
	}

	applied, err := bank.Consolidate(false)
	if err != nil {
		t.Fatalf("Consolidate(apply): %v", err)
	}
	if !applied.Changed || applied.RemovedCount != 1 {
		t.Fatalf("unexpected applied consolidate: %+v", applied)
	}

	auditAfter, err := bank.Audit()
	if err != nil {
		t.Fatalf("Audit after: %v", err)
	}
	if auditAfter.Topics[0].DuplicateEntries != 0 {
		t.Fatalf("expected 0 duplicate entries after consolidation, got %+v", auditAfter.Topics[0])
	}
}

func TestConsolidatePreservesHeadingsAndSkipsFences(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "mem")
	bank, err := New(dir, WithMaxTopicBytes(4096))
	if err != nil {
		t.Fatal(err)
	}

	body := strings.Join([]string{
		"## Auto-Distilled Entries",
		"",
		"### 2026-12-01 · first entry",
		"<!-- entry:111111111111 slot:a -->",
		"- First body",
		"",
		"### 2026-12-02 · duplicate entry",
		"<!-- entry:111111111111 slot:a -->",
		"- Duplicate body",
		"",
		"### 2026-12-03 · third entry",
		"<!-- entry:222222222222 slot:b -->",
		"- Third body",
		"```md",
		"### literal heading in fence",
		"<!-- entry:111111111111 slot:a -->",
		"```",
		"",
		"## Trailing Section",
		"Keep me.",
		"",
	}, "\n")

	if _, err := bank.WriteTopic("pitfalls", nil, func(FileState) (string, bool, error) {
		return body, true, nil
	}); err != nil {
		t.Fatal(err)
	}

	res, err := bank.Consolidate(false)
	if err != nil {
		t.Fatalf("Consolidate: %v", err)
	}
	if res.RemovedCount != 1 {
		t.Fatalf("expected RemovedCount=1, got %+v", res)
	}
	raw, err := os.ReadFile(filepath.Join(dir, TopicsDirname, "pitfalls.md"))
	if err != nil {
		t.Fatal(err)
	}
	got := string(raw)
	for _, want := range []string{
		"### 2026-12-01 · first entry",
		"- First body",
		"### 2026-12-03 · third entry",
		"- Third body",
		"### literal heading in fence",
		"## Trailing Section",
		"Keep me.",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("consolidated file missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "### 2026-12-02 · duplicate entry") || strings.Contains(got, "- Duplicate body") {
		t.Fatalf("duplicate heading or body leaked after consolidation:\n%s", got)
	}
}

func TestTryAcquireReclaimGuardRespectsFreshPayloadTimestamp(t *testing.T) {
	guardPath := filepath.Join(t.TempDir(), reclaimLockFile)
	now := time.Unix(1_700_000_000, 0)
	freshPayload, _ := json.Marshal(lockPayload{
		PID:        os.Getpid(),
		Token:      "fresh-token",
		AcquiredAt: now.Add(-1 * time.Second).UnixMilli(),
	})
	if err := os.WriteFile(guardPath, freshPayload, 0o600); err != nil {
		t.Fatal(err)
	}
	oldMod := now.Add(-2 * DefaultReclaimLockAge)
	if err := os.Chtimes(guardPath, oldMod, oldMod); err != nil {
		t.Fatal(err)
	}
	if tryAcquireReclaimGuard(guardPath, now, "challenger") {
		t.Fatalf("expected fresh JSON payload timestamp to prevent reclaim despite old mtime")
	}

	stalePayload, _ := json.Marshal(lockPayload{
		PID:        os.Getpid(),
		Token:      "stale-token",
		AcquiredAt: now.Add(-2 * DefaultReclaimLockAge).UnixMilli(),
	})
	if err := os.WriteFile(guardPath, stalePayload, 0o600); err != nil {
		t.Fatal(err)
	}
	if !tryAcquireReclaimGuard(guardPath, now, "winner") {
		t.Fatalf("expected stale JSON payload to be atomically reclaimed")
	}
	raw, err := os.ReadFile(guardPath)
	if err != nil {
		t.Fatal(err)
	}
	var p lockPayload
	if err := json.Unmarshal(raw, &p); err != nil || p.Token != "winner" {
		t.Fatalf("expected winner token in guard file, got %q err=%v", string(raw), err)
	}
}

func TestB1LockTOCTOUAndSymlinkEscapeSafety(t *testing.T) {
	tmp := t.TempDir()
	memDir := filepath.Join(tmp, "mem")
	outsideDir := filepath.Join(tmp, "outside")
	if err := os.MkdirAll(filepath.Join(memDir, TopicsDirname), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outsideDir, 0o755); err != nil {
		t.Fatal(err)
	}

	bank, err := New(memDir, WithLockTimeout(500*time.Millisecond))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	lockPath := filepath.Join(memDir, LockFilename)
	normLock := strings.ToLower(filepath.Clean(lockPath))

	// Simulate .memory.lock disappearing with ENOENT right during EvalSymlinks.
	injected := false
	bank.evalSymlinksFn = func(p string) (string, error) {
		if !injected && strings.ToLower(filepath.Clean(p)) == normLock {
			injected = true
			_ = os.Remove(lockPath)
			return "", os.ErrNotExist
		}
		return filepath.EvalSymlinks(p)
	}
	if err := os.WriteFile(lockPath, []byte(`{"pid":99999999,"token":"vanishing","acquiredAt":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	rel, err := bank.acquireLock()
	if !injected {
		t.Fatal("expected TOCTOU fault to fire")
	}
	if err != nil {
		t.Fatalf("acquireLock must survive ENOENT TOCTOU, got %v", err)
	}
	rel()

	// Real symlink escape inside memoryRoot MUST be rejected.
	escapedSub := filepath.Join(memDir, TopicsDirname, "escaped")
	if err := os.Symlink(outsideDir, escapedSub); err != nil {
		t.Skipf("symlink creation unavailable: %v", err)
	}
	bank.evalSymlinksFn = nil
	if _, err := bank.UpdateWithCAS(TopicsDirname+"/escaped/pwn.md", nil, func(FileState) (string, bool, error) {
		return "# pwn\n", true, nil
	}); !errors.Is(err, ErrUnsafePath) {
		t.Fatalf("expected ErrUnsafePath for symlink escape inside memoryRoot, got %v", err)
	}

	// Direct symlink at memoryRoot itself MUST be rejected.
	directLink := filepath.Join(tmp, "direct-mem-link")
	if err := os.Symlink(memDir, directLink); err == nil {
		if _, err := New(directLink); !errors.Is(err, ErrInvalidRoot) {
			t.Fatalf("expected ErrInvalidRoot for direct symlink root, got %v", err)
		}
	}
}

func TestTryReclaimStaleLockChecksOwnershipAndGuard(t *testing.T) {
	dir := t.TempDir()
	now := time.Unix(1_700_000_000, 0)
	bank, err := New(dir, WithClock(func() time.Time { return now }), WithStaleLockAge(5*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	lockPath := filepath.Join(dir, LockFilename)
	guardPath := filepath.Join(dir, reclaimLockFile)

	// Guard replaced by another owner must not be deleted by guardOwned check.
	info, ok := tryAcquireReclaimGuardWithInfo(guardPath, now, "owner-a")
	if !ok {
		t.Fatal("failed to acquire guard")
	}
	if !guardOwned(guardPath, info, "owner-a") {
		t.Fatal("expected guardOwned=true for own guard")
	}
	if err := os.Remove(guardPath); err != nil {
		t.Fatal(err)
	}
	otherGuard, _ := json.Marshal(lockPayload{PID: os.Getpid(), Token: "owner-b", AcquiredAt: now.UnixMilli()})
	if err := os.WriteFile(guardPath, otherGuard, 0o600); err != nil {
		t.Fatal(err)
	}
	if guardOwned(guardPath, info, "owner-a") {
		t.Fatal("replaced guard must not be reported owned by owner-a")
	}

	// Lock replaced by newer owner before reclaim must not be reclaimed, and owner-b's guard must remain.
	staleSnap := lockSnapshot{payload: lockPayload{PID: os.Getpid(), Token: "stale-0", AcquiredAt: now.Add(-10 * time.Second).UnixMilli()}}
	newLock, _ := json.Marshal(lockPayload{PID: os.Getpid(), Token: "fresh-1", AcquiredAt: now.UnixMilli()})
	if err := os.WriteFile(lockPath, newLock, 0o600); err != nil {
		t.Fatal(err)
	}
	if bank.tryReclaimStaleLock(lockPath, guardPath, staleSnap, "owner-a") {
		t.Fatal("expected reclaim failure when guard is held by owner-b")
	}
	if _, err := os.Stat(guardPath); err != nil {
		t.Fatalf("owner-b guard must remain intact: %v", err)
	}
	_ = os.Remove(guardPath)
	if bank.tryReclaimStaleLock(lockPath, guardPath, staleSnap, "owner-a") {
		t.Fatal("expected reclaim failure when lock identity changed")
	}
	gotSnap, err := readLockSnapshot(lockPath)
	if err != nil || gotSnap.payload.Token != "fresh-1" {
		t.Fatalf("newer lock must survive failed reclaim: %+v err=%v", gotSnap, err)
	}

	// Matching stale lock is reclaimed and its own guard is removed.
	staleRaw, _ := json.Marshal(staleSnap.payload)
	if err := os.WriteFile(lockPath, staleRaw, 0o600); err != nil {
		t.Fatal(err)
	}
	if !bank.tryReclaimStaleLock(lockPath, guardPath, staleSnap, "owner-a") {
		t.Fatal("expected matching stale lock to be reclaimed")
	}
	if _, err := os.Stat(lockPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected reclaimed lock removed, got err=%v", err)
	}
	if _, err := os.Stat(guardPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected own guard removed after reclaim, got err=%v", err)
	}

	// Post-rename identity mismatch helper check.
	if sameLockIdentity(staleSnap, gotSnap, nil) {
		t.Fatal("sameLockIdentity must reject mismatched tokens")
	}
}
