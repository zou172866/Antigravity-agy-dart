package store

import (
	"testing"

	"agy-dart/internal/identity"
)

func TestReview5BatchPassWithoutPassedCommandsDoesNotClearFailures(t *testing.T) {
	db := openTestDB(t)
	sess := identity.SessionID("conv-r5-store")
	wt := t.TempDir()

	_, err := db.RecordVerification(sess, Verification{
		Kind:           "test",
		Name:           "ALPHA",
		Command:        "node alpha.cjs",
		RuleID:         "run_checks",
		ExitCode:       intPtr(7),
		Passed:         boolPtr(false),
		Outcome:        "fail",
		FailureExcerpt: "Error: APRICOT_731",
		Worktree:       wt,
		Cwd:            wt,
		BatchCommands:  []BatchCheckItem{{Name: "ALPHA", Command: "node alpha.cjs", Cwd: wt}},
		FailedCommands: []BatchCheckItem{{Name: "ALPHA", Command: "node alpha.cjs", Cwd: wt, ExitCode: intPtr(7), FailureExcerpt: "Error: APRICOT_731"}},
	})
	if err != nil {
		t.Fatal(err)
	}

	cp, err := db.RecordVerification(sess, Verification{
		Kind:          "test",
		Command:       "run_checks",
		RuleID:        "run_checks",
		Passed:        boolPtr(true),
		Outcome:       "pass",
		Summary:       "Output saved to output.txt",
		Worktree:      wt,
		Cwd:           wt,
		BatchCommands: []BatchCheckItem{{Name: "ALPHA", Command: "node alpha.cjs", Cwd: wt}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if cp.LastTest == nil || cp.LastTest.UnresolvedCount != 1 || len(cp.LastTest.UnresolvedFailures) != 1 {
		t.Fatalf("expected ALPHA failure retained when PassedCommands is empty, got %+v", cp.LastTest)
	}
	if cp.LastTest.UnresolvedFailures[0].FailureExcerpt != "Error: APRICOT_731" {
		t.Fatalf("expected APRICOT_731 retained, got %+v", cp.LastTest.UnresolvedFailures[0])
	}
}
