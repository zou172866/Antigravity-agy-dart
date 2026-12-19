package store

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"agy-dart/internal/identity"
)

func TestReview5NodeCompatibleCheckKeysAndResolution(t *testing.T) {
	ws := filepath.Join(t.TempDir(), "ws")
	otherWS := filepath.Join(t.TempDir(), "other_ws")

	normDir := filepath.Clean(ws)
	if runtime.GOOS == "windows" {
		normDir = strings.ToLower(normDir)
	}
	sum := sha256.Sum256([]byte(normDir))
	wantPrefix := "cwd:" + hex.EncodeToString(sum[:])[:32] + ":"

	alphaKey := buildCheckKey("test", "ALPHA", "node alpha.cjs", ws, ws)
	if alphaKey != wantPrefix+"check:node:alpha.cjs" {
		t.Fatalf("alpha key mismatch: got %q, want %q", alphaKey, wantPrefix+"check:node:alpha.cjs")
	}
	if got := buildCheckKey("test", "", "node --test tests/a.test.js", ws, ws); got != wantPrefix+"test:node-test:tests/a.test.js" {
		t.Fatalf("node-test key mismatch: got %q", got)
	}
	if got := buildCheckKey("test", "", "go vet ./...", ws, ws); got != wantPrefix+"build:go-vet:*" {
		t.Fatalf("go vet key mismatch: got %q", got)
	}

	db := openTestDB(t)
	sess := identity.SessionID("conv-r5-f3")
	nodeBetaKey := wantPrefix + "check:node:beta.cjs"
	exit7, exit9 := 7, 9
	nodeSlot := VerificationSlot{
		Command: "run_checks",
		RuleID:  "run_checks",
		OK:      false,
		Outcome: "fail",
		At:      "2026-12-19T00:00:00Z",
		UnresolvedFailures: []UnresolvedFailure{
			{Kind: "check", Name: "ALPHA", Command: "node alpha.cjs", CheckKey: alphaKey, ExitCode: &exit7, FailureExcerpt: "APRICOT_731"},
			{Kind: "check", Name: "BETA", Command: "node beta.cjs", CheckKey: nodeBetaKey, ExitCode: &exit9, FailureExcerpt: "BERRY_842"},
		},
	}
	raw, err := json.Marshal(nodeSlot)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.qe.Exec(`INSERT INTO session_checkpoints(session_id, worktree, modified_files_json, last_test_json, updated_ts, updated_at) VALUES (?, ?, '[]', ?, 1, '2026-12-19T00:00:00Z')`, string(sess), ws, string(raw)); err != nil {
		t.Fatal(err)
	}

	cp, err := db.Checkpoint(sess)
	if err != nil {
		t.Fatal(err)
	}
	if cp.LastTest == nil || cp.LastTest.UnresolvedCount != 2 {
		t.Fatalf("expected backfilled unresolvedCount=2, got %+v", cp.LastTest)
	}

	passTrue := true
	exit0 := 0
	cp, err = db.RecordVerification(sess, Verification{
		Kind:           "test",
		RuleID:         "run_checks",
		Command:        "run_checks",
		Passed:         &passTrue,
		ExitCode:       &exit0,
		Cwd:            otherWS,
		Worktree:       otherWS,
		PassedCommands: []BatchCheckItem{{Name: "ALPHA", Command: "node alpha.cjs", Cwd: otherWS}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if cp.LastTest == nil || cp.LastTest.UnresolvedCount != 2 {
		t.Fatalf("other workspace pass cleared ws failure: %+v", cp.LastTest)
	}

	cp, err = db.RecordVerification(sess, Verification{
		Kind:           "test",
		RuleID:         "run_checks",
		Command:        "run_checks",
		Passed:         &passTrue,
		ExitCode:       &exit0,
		Cwd:            ws,
		Worktree:       ws,
		PassedCommands: []BatchCheckItem{{Name: "ALPHA", Command: "node alpha.cjs", Cwd: ws}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if cp.LastTest == nil || cp.LastTest.UnresolvedCount != 1 || cp.LastTest.UnresolvedFailures[0].CheckKey != nodeBetaKey {
		t.Fatalf("expected only BETA unresolved, got %+v", cp.LastTest)
	}

	legacySess := identity.SessionID("conv-r5-f3-legacy")
	legacySlot := VerificationSlot{
		Command: "run_checks",
		RuleID:  "run_checks",
		OK:      false,
		Outcome: "fail",
		At:      "2026-12-19T00:00:00Z",
		UnresolvedFailures: []UnresolvedFailure{
			{Kind: "test", Name: "ALPHA", Command: "node alpha.cjs", CheckKey: "test|" + normDir + "|node alpha.cjs", ExitCode: &exit7},
		},
	}
	rawLegacy, _ := json.Marshal(legacySlot)
	if _, err := db.qe.Exec(`INSERT INTO session_checkpoints(session_id, worktree, modified_files_json, last_test_json, updated_ts, updated_at) VALUES (?, ?, '[]', ?, 1, '2026-12-19T00:00:00Z')`, string(legacySess), ws, string(rawLegacy)); err != nil {
		t.Fatal(err)
	}
	cpLegacy, err := db.RecordVerification(legacySess, Verification{
		Kind:           "test",
		RuleID:         "run_checks",
		Command:        "run_checks",
		Passed:         &passTrue,
		ExitCode:       &exit0,
		Cwd:            ws,
		Worktree:       ws,
		PassedCommands: []BatchCheckItem{{Name: "ALPHA", Command: "node alpha.cjs", Cwd: ws}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if cpLegacy.LastTest == nil || len(cpLegacy.LastTest.UnresolvedFailures) != 0 {
		t.Fatalf("expected legacy Go key resolved by retry, got %+v", cpLegacy.LastTest)
	}
}
