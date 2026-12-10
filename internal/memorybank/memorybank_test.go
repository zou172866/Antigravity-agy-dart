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
