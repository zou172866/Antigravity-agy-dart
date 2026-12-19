package store

import (
	"encoding/json"
	"testing"

	"agy-dart/internal/identity"
)

func intPtr(v int) *int    { return &v }
func boolPtr(v bool) *bool { return &v }

func TestReview4TwoFailedCommandsReconcileAndAntiDegrade(t *testing.T) {
	db := openTestDB(t)
	sess := identity.SessionID("conv-r4-store")
	wt := t.TempDir()

	cp, err := db.RecordVerification(sess, Verification{
		Kind:           "test",
		Name:           "A",
		Command:        "node alpha.cjs",
		RuleID:         "run_checks",
		ExitCode:       intPtr(7),
		Passed:         boolPtr(false),
		Outcome:        "fail",
		Summary:        "Checks: 0/2 passed, 2 failed",
		FailureExcerpt: "Error: APRICOT_731",
		Worktree:       wt,
		Cwd:            wt,
		BatchCommands: []BatchCheckItem{
			{Name: "A", Command: "node alpha.cjs", Cwd: wt},
			{Name: "B", Command: "node beta.cjs", Cwd: wt},
		},
		FailedCommands: []BatchCheckItem{
			{Name: "A", Command: "node alpha.cjs", Cwd: wt, ExitCode: intPtr(7), FailureExcerpt: "Error: APRICOT_731"},
			{Name: "B", Command: "node beta.cjs", Cwd: wt, ExitCode: intPtr(9), FailureExcerpt: "Error: BERRY_842"},
		},
		BatchTotalCount: 2,
	})
	if err != nil {
		t.Fatalf("RecordVerification initial: %v", err)
	}
	if cp.LastTest == nil || cp.LastTest.UnresolvedCount != 2 || len(cp.LastTest.UnresolvedFailures) != 2 {
		t.Fatalf("expected 2 unresolved failures, got %+v", cp.LastTest)
	}
	f0, f1 := cp.LastTest.UnresolvedFailures[0], cp.LastTest.UnresolvedFailures[1]
	if f0.Name != "A" || f0.Command != "node alpha.cjs" || f0.ExitCode == nil || *f0.ExitCode != 7 || f0.FailureExcerpt != "Error: APRICOT_731" || f0.At == "" {
		t.Fatalf("unexpected failure[0]: %+v", f0)
	}
	if f1.Name != "B" || f1.Command != "node beta.cjs" || f1.ExitCode == nil || *f1.ExitCode != 9 || f1.FailureExcerpt != "Error: BERRY_842" || f1.At == "" {
		t.Fatalf("unexpected failure[1]: %+v", f1)
	}

	raw, err := json.Marshal(cp.LastTest)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	if int(m["unresolvedCount"].(float64)) != 2 {
		t.Fatalf("expected JSON unresolvedCount=2, got %s", string(raw))
	}
	if arr, ok := m["unresolvedFailures"].([]any); !ok || len(arr) != 2 {
		t.Fatalf("expected JSON unresolvedFailures length 2, got %s", string(raw))
	}

	cpDegradedEmpty, err := db.RecordVerification(sess, Verification{
		Kind:     "test",
		Command:  "run_checks",
		RuleID:   "run_checks",
		Passed:   boolPtr(false),
		Outcome:  "fail",
		Summary:  "Checks: 0/2 passed, 2 failed",
		Worktree: wt,
		Cwd:      wt,
	})
	if err != nil {
		t.Fatalf("RecordVerification degraded empty: %v", err)
	}
	if cpDegradedEmpty.LastTest.UnresolvedCount != 2 || cpDegradedEmpty.LastTest.ExitCode == nil || *cpDegradedEmpty.LastTest.ExitCode != 7 || cpDegradedEmpty.LastTest.FailureExcerpt != "Error: APRICOT_731" {
		t.Fatalf("degraded empty replay overwrote richer failure: %+v", cpDegradedEmpty.LastTest)
	}

	cpDegradedItems, err := db.RecordVerification(sess, Verification{
		Kind:     "test",
		Command:  "node alpha.cjs",
		RuleID:   "run_checks",
		Passed:   boolPtr(false),
		Outcome:  "fail",
		Summary:  "Checks: 0/2 passed, 2 failed",
		Worktree: wt,
		Cwd:      wt,
		FailedCommands: []BatchCheckItem{
			{Name: "A", Command: "node alpha.cjs", Cwd: wt},
		},
	})
	if err != nil {
		t.Fatalf("RecordVerification degraded item: %v", err)
	}
	if cpDegradedItems.LastTest.UnresolvedCount != 2 {
		t.Fatalf("expected 2 failures retained after partial degraded replay, got %+v", cpDegradedItems.LastTest)
	}
	gotA := cpDegradedItems.LastTest.UnresolvedFailures[0]
	gotB := cpDegradedItems.LastTest.UnresolvedFailures[1]
	if gotA.ExitCode == nil || *gotA.ExitCode != 7 || gotA.FailureExcerpt != "Error: APRICOT_731" {
		t.Fatalf("degraded replay wiped A details: %+v", gotA)
	}
	if gotB.ExitCode == nil || *gotB.ExitCode != 9 || gotB.FailureExcerpt != "Error: BERRY_842" {
		t.Fatalf("degraded replay wiped B details: %+v", gotB)
	}

	cpTimeout, err := db.RecordVerification(sess, Verification{
		Kind:     "test",
		Command:  "node beta.cjs",
		RuleID:   "run_checks",
		Outcome:  "timeout",
		TimedOut: true,
		Worktree: wt,
		Cwd:      wt,
	})
	if err != nil {
		t.Fatalf("RecordVerification timeout: %v", err)
	}
	if cpTimeout.LastTest.UnresolvedCount != 2 {
		t.Fatalf("expected timeout to carry forward 2 unresolved failures, got %+v", cpTimeout.LastTest)
	}

	cpPartialPass, err := db.RecordVerification(sess, Verification{
		Kind:     "test",
		Command:  "node alpha.cjs",
		RuleID:   "run_checks",
		Passed:   boolPtr(false),
		Outcome:  "fail",
		Worktree: wt,
		Cwd:      wt,
		PassedCommands: []BatchCheckItem{
			{Name: "A", Command: "node alpha.cjs", Cwd: wt},
		},
		FailedCommands: []BatchCheckItem{
			{Name: "B", Command: "node beta.cjs", Cwd: wt, ExitCode: intPtr(11), FailureExcerpt: "Error: BERRY_RETRY_11"},
		},
	})
	if err != nil {
		t.Fatalf("RecordVerification retry: %v", err)
	}
	if cpPartialPass.LastTest.UnresolvedCount != 1 || len(cpPartialPass.LastTest.UnresolvedFailures) != 1 {
		t.Fatalf("expected only B remaining after A passed, got %+v", cpPartialPass.LastTest)
	}
	rem := cpPartialPass.LastTest.UnresolvedFailures[0]
	if rem.Command != "node beta.cjs" || rem.ExitCode == nil || *rem.ExitCode != 11 || rem.FailureExcerpt != "Error: BERRY_RETRY_11" {
		t.Fatalf("expected updated genuine retry failure for B, got %+v", rem)
	}
}
