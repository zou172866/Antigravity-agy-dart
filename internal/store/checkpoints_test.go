package store

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agy-dart/internal/checkid"
	"agy-dart/internal/identity"
	"agy-dart/internal/pathutil"
)

func TestCheckIdentityDartSuiteNoPipeAndBatchResolution(t *testing.T) {
	db := openTestDB(t)
	sess := identity.SessionID("sess-checkid-v1222")

	// 1. No-pipe fast path preserves quoted pipes and long args
	longArg := strings.Repeat("路径", 400)
	plain := `echo "` + longArg + `"`
	quotedPipe := `echo "` + longArg + `|npm test"`
	if got := firstPipeStageFast("  " + plain + "  "); got != plain {
		t.Fatalf("no-pipe fast path altered plain command")
	}
	if got := firstPipeStageFast(quotedPipe); got != quotedPipe {
		t.Fatalf("quoted pipe should not split: got %q", got)
	}
	if got := firstPipeStageFast(quotedPipe + " | rg ok"); got != quotedPipe {
		t.Fatalf("unquoted pipe split mismatch: got %q", got)
	}

	// 2. Dart/Flutter suite targets & cross-package isolation
	dartTestA := ExtractCheckIdentity("test", "dart", "dart test test/a_test.dart")
	dartTestAll := ExtractCheckIdentity("test", "dart", "dart test")
	dartFiltered := ExtractCheckIdentity("test", "dart", "dart test --name foo")
	if !strings.Contains(dartTestA.CheckKey, ":dart:suite:test/a_test.dart") {
		t.Fatalf("unexpected dart target key: %s", dartTestA.CheckKey)
	}
	if !strings.Contains(dartTestAll.CheckKey, ":dart:suite:test") {
		t.Fatalf("unexpected dart default suite key: %s", dartTestAll.CheckKey)
	}
	if !checkid.DoesPassResolveFailure(dartTestAll, dartTestA) {
		t.Fatalf("broad `dart test` should resolve `dart test test/a_test.dart`")
	}
	if checkid.DoesPassResolveFailure(dartFiltered, dartTestA) {
		t.Fatalf("filtered `dart test --name foo` must NOT resolve `dart test test/a_test.dart`")
	}

	// 3. Unfamiliar check (`company-ci run`) survives unrelated `npm test` pass
	failCode := 1
	passedFalse := false
	passedTrue := true
	zero := 0
	if _, err := db.RecordVerification(sess, Verification{
		Kind:           "test",
		Name:           "unit-test",
		Command:        "company-ci run",
		ExitCode:       &failCode,
		Passed:         &passedFalse,
		Summary:        "1 failed",
		FailureExcerpt: "failed",
	}); err != nil {
		t.Fatal(err)
	}
	cp, err := db.RecordVerification(sess, Verification{
		Kind:     "test",
		RuleID:   "test-runner",
		Command:  "npm test",
		ExitCode: &zero,
		Passed:   &passedTrue,
		Summary:  "OK",
	})
	if err != nil {
		t.Fatal(err)
	}
	if cp.LastTest == nil || len(cp.LastTest.UnresolvedFailures) != 1 || cp.LastTest.UnresolvedFailures[0].Command != "company-ci run" {
		t.Fatalf("unfamiliar check must survive unrelated npm test pass, got %+v", cp.LastTest)
	}

	// 4. Ad-hoc probe cleared by broad suite pass
	sessProbe := identity.SessionID("sess-probe")
	if _, err := db.RecordVerification(sessProbe, Verification{
		Kind:           "test",
		RuleID:         "run_checks",
		Command:        "cli-validate-name test-a",
		Name:           "neg-probe",
		ExitCode:       &failCode,
		Passed:         &passedFalse,
		Summary:        "Checks: 0/1 passed, 1 failed",
		FailedCommands: []BatchCheckItem{{Name: "neg-probe", Command: "cli-validate-name test-a"}},
	}); err != nil {
		t.Fatal(err)
	}
	cpProbe, err := db.RecordVerification(sessProbe, Verification{
		Kind:     "test",
		Command:  "npm test",
		ExitCode: &zero,
		Passed:   &passedTrue,
		Summary:  "OK",
	})
	if err != nil {
		t.Fatal(err)
	}
	if cpProbe.LastTest != nil && len(cpProbe.LastTest.UnresolvedFailures) > 0 {
		t.Fatalf("ad-hoc neg-probe should be cleared by broad npm test pass, got %+v", cpProbe.LastTest.UnresolvedFailures)
	}

	// 5. Clipped long command (>140B) must NOT be resolved by clipped prefix command
	sessLong := identity.SessionID("sess-long-cmd")
	fullCmd := "node --test tests/" + strings.Repeat("p", 160) + "/payment.test.mjs"
	clippedCmd := fullCmd[:140]
	if _, err := db.RecordVerification(sessLong, Verification{
		Kind:           "test",
		RuleID:         "run_checks",
		Command:        fullCmd,
		ExitCode:       &failCode,
		Passed:         &passedFalse,
		Summary:        "Checks: 0/1 passed, 1 failed",
		BatchCommands:  []BatchCheckItem{{Name: "unit", Command: fullCmd}},
		FailedCommands: []BatchCheckItem{{Name: "unit", Command: fullCmd}},
	}); err != nil {
		t.Fatal(err)
	}
	cpClip, err := db.RecordVerification(sessLong, Verification{
		Kind:           "test",
		RuleID:         "run_checks",
		Command:        clippedCmd,
		ExitCode:       &zero,
		Passed:         &passedTrue,
		Summary:        "Checks: 1/1 passed",
		BatchCommands:  []BatchCheckItem{{Name: "unit", Command: clippedCmd}},
		PassedCommands: []BatchCheckItem{{Name: "unit", Command: clippedCmd}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if cpClip.LastTest == nil || len(cpClip.LastTest.UnresolvedFailures) != 1 {
		t.Fatalf("clipped prefix command must NOT resolve full target failure: %+v", cpClip.LastTest)
	}
	cpFull, err := db.RecordVerification(sessLong, Verification{
		Kind:           "test",
		RuleID:         "run_checks",
		Command:        fullCmd,
		ExitCode:       &zero,
		Passed:         &passedTrue,
		Summary:        "Checks: 1/1 passed",
		BatchCommands:  []BatchCheckItem{{Name: "unit", Command: fullCmd}},
		PassedCommands: []BatchCheckItem{{Name: "unit", Command: fullCmd}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if cpFull.LastTest == nil || len(cpFull.LastTest.UnresolvedFailures) != 0 {
		t.Fatalf("exact full target command must resolve failure: %+v", cpFull.LastTest.UnresolvedFailures)
	}

	// 6. Missing-details batch failure cannot be resolved by an equal-size batch with different target
	sessMiss := identity.SessionID("sess-missing")
	known := []BatchCheckItem{{Name: "payments", Command: "node --test tests/payment.test.mjs"}}
	different := []BatchCheckItem{
		{Name: "payments", Command: "node --test tests/payment.test.mjs"},
		{Name: "orders", Command: "node --test tests/orders.test.mjs"},
	}
	if _, err := db.RecordVerification(sessMiss, Verification{
		Kind:                "test",
		RuleID:              "run_checks",
		Command:             "Checks: 0/2 passed, 2 failed",
		ExitCode:            &failCode,
		Passed:              &passedFalse,
		Summary:             "Checks: 0/2 passed, 2 failed",
		MissingDetails:      true,
		MissingFailureCount: 2,
		BatchTotalCount:     2,
		BatchCommands:       known,
	}); err != nil {
		t.Fatal(err)
	}
	cpMiss, err := db.RecordVerification(sessMiss, Verification{
		Kind:            "test",
		RuleID:          "run_checks",
		Command:         "Checks: 2/2 passed",
		ExitCode:        &zero,
		Passed:          &passedTrue,
		Summary:         "Checks: 2/2 passed",
		BatchTotalCount: 2,
		BatchCommands:   different,
		PassedCommands:  different,
	})
	if err != nil {
		t.Fatal(err)
	}
	if cpMiss.LastTest == nil || len(cpMiss.LastTest.UnresolvedFailures) != 1 || !cpMiss.LastTest.UnresolvedFailures[0].MissingDetails {
		t.Fatalf("equal-size batch with unknown target must NOT resolve missingDetails failure: %+v", cpMiss.LastTest)
	}
	_ = filepath.Base(t.TempDir())
	_ = pathutil.Abs("")
}

func TestUnresolvedFailuresNinePlusPartialRetryAcrossRestart(t *testing.T) {
	dbPath := pathutil.Abs(filepath.Join(t.TempDir(), "state.sqlite"))
	db, err := Open(dbPath, CreateIfMissing, ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	sess := identity.SessionID("sess-nine-failures")
	ws := t.TempDir()
	failCode := 1
	zero := 0
	passedFalse := false
	passedTrue := true

	var batch []BatchCheckItem
	for i := 1; i <= 9; i++ {
		batch = append(batch, BatchCheckItem{
			Name:    fmt.Sprintf("check-%d", i),
			Command: fmt.Sprintf("node --test tests/c%d.test.js", i),
		})
	}
	cpFail, err := db.RecordVerification(sess, Verification{
		Kind:            "test",
		RuleID:          "run_checks",
		Command:         "Checks: 0/9 passed, 9 failed",
		ExitCode:        &failCode,
		Passed:          &passedFalse,
		Summary:         "Checks: 0/9 passed, 9 failed",
		FailureExcerpt:  "AssertionError",
		Worktree:        ws,
		BatchTotalCount: 9,
		BatchCommands:   batch,
		FailedCommands:  batch,
	})
	if err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	if cpFail.LastTest == nil || cpFail.LastTest.UnresolvedCount != 9 || len(cpFail.LastTest.UnresolvedFailures) != 9 {
		_ = db.Close()
		t.Fatalf("expected all 9 unresolved failures preserved, got count=%d len=%d", cpFail.LastTest.UnresolvedCount, len(cpFail.LastTest.UnresolvedFailures))
	}

	// Rerun first 8 checks successfully.
	if _, err := db.RecordVerification(sess, Verification{
		Kind:            "test",
		RuleID:          "run_checks",
		Command:         "Checks: 8/8 passed",
		ExitCode:        &zero,
		Passed:          &passedTrue,
		Summary:         "Checks: 8/8 passed",
		Worktree:        ws,
		BatchTotalCount: 8,
		BatchCommands:   batch[:8],
		PassedCommands:  batch[:8],
	}); err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	// Reopen SQLite store (simulating restart) and verify the 9th failure remains visible.
	db2, err := Open(dbPath, MustExist, ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db2.Close() }()

	cpRestart, err := db2.Checkpoint(sess)
	if err != nil {
		t.Fatal(err)
	}
	if cpRestart.LastTest == nil || cpRestart.LastTest.UnresolvedCount != 1 || len(cpRestart.LastTest.UnresolvedFailures) != 1 {
		t.Fatalf("expected 9th failure to remain visible after restart, got %+v", cpRestart.LastTest)
	}
	if got := cpRestart.LastTest.UnresolvedFailures[0].Command; got != batch[8].Command {
		t.Fatalf("expected remaining failure %q, got %q", batch[8].Command, got)
	}
}

func TestVerificationDirectoryScopedResolution(t *testing.T) {
	db := openTestDB(t)
	sess := identity.SessionID("sess-dir-scope")
	ws := t.TempDir()
	cmd := "node --test tests/payments.test.js"
	failCode := 1
	zero := 0
	passedFalse := false
	passedTrue := true

	itemA := BatchCheckItem{Name: "same", Command: cmd, Cwd: "packages/a"}
	itemB := BatchCheckItem{Name: "same", Command: cmd, Cwd: "packages/b"}

	cpFail, err := db.RecordVerification(sess, Verification{
		Kind:            "test",
		RuleID:          "run_checks",
		Command:         cmd,
		ExitCode:        &failCode,
		Passed:          &passedFalse,
		Summary:         "Checks: 0/1 passed, 1 failed",
		FailureExcerpt:  "AssertionError",
		Worktree:        ws,
		BatchTotalCount: 1,
		BatchCommands:   []BatchCheckItem{itemA},
		FailedCommands:  []BatchCheckItem{itemA},
	})
	if err != nil {
		t.Fatal(err)
	}
	if cpFail.LastTest == nil || cpFail.LastTest.UnresolvedCount != 1 {
		t.Fatalf("expected 1 unresolved failure in packages/a, got %+v", cpFail.LastTest)
	}
	rawJSON, _ := json.Marshal(cpFail.LastTest)
	if strings.Contains(string(rawJSON), "packages/a") || strings.Contains(string(rawJSON), "packages/b") {
		t.Fatalf("persisted checkpoint JSON must not leak raw directory names: %s", string(rawJSON))
	}

	// Passing exact same command in packages/b MUST NOT clear failure in packages/a.
	cpPassB, err := db.RecordVerification(sess, Verification{
		Kind:            "test",
		RuleID:          "run_checks",
		Command:         cmd,
		ExitCode:        &zero,
		Passed:          &passedTrue,
		Summary:         "Checks: 1/1 passed",
		Worktree:        ws,
		BatchTotalCount: 1,
		BatchCommands:   []BatchCheckItem{itemB},
		PassedCommands:  []BatchCheckItem{itemB},
	})
	if err != nil {
		t.Fatal(err)
	}
	if cpPassB.LastTest == nil || cpPassB.LastTest.UnresolvedCount != 1 || len(cpPassB.LastTest.UnresolvedFailures) != 1 {
		t.Fatalf("pass in packages/b must NOT clear failure in packages/a, got %+v", cpPassB.LastTest)
	}

	// Passing exact same command in packages/a MUST resolve it cleanly.
	cpPassA, err := db.RecordVerification(sess, Verification{
		Kind:            "test",
		RuleID:          "run_checks",
		Command:         cmd,
		ExitCode:        &zero,
		Passed:          &passedTrue,
		Summary:         "Checks: 1/1 passed",
		Worktree:        ws,
		BatchTotalCount: 1,
		BatchCommands:   []BatchCheckItem{itemA},
		PassedCommands:  []BatchCheckItem{itemA},
	})
	if err != nil {
		t.Fatal(err)
	}
	if cpPassA.LastTest == nil || cpPassA.LastTest.UnresolvedCount != 0 || len(cpPassA.LastTest.UnresolvedFailures) != 0 {
		t.Fatalf("pass in packages/a must resolve failure, got %+v", cpPassA.LastTest)
	}
}

func TestCrossSlotBuildClearingAndCommitUnresolvedCount(t *testing.T) {
	dbPath := pathutil.Abs(filepath.Join(t.TempDir(), "test.db"))
	db, err := Open(dbPath, CreateIfMissing, HookProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	sess := identity.SessionID("sess-cross")
	ws := t.TempDir()
	one := 1
	zero := 0
	passedFalse := false
	passedTrue := true

	// 1. Failing apply_edits build verification lands in last_build_json.
	cpFail, err := db.RecordVerification(sess, Verification{
		Kind:           "build",
		Command:        "npx tsc --noEmit",
		RuleID:         "apply_edits_verify",
		ExitCode:       &one,
		Passed:         &passedFalse,
		Outcome:        "fail",
		FailureExcerpt: "error TS2322",
		Worktree:       ws,
	})
	if err != nil {
		t.Fatal(err)
	}
	if cpFail.LastBuild == nil || cpFail.LastBuild.OK || cpFail.LastBuild.UnresolvedCount != 1 {
		t.Fatalf("expected failing LastBuild with UnresolvedCount=1, got %+v", cpFail.LastBuild)
	}

	// 2. Passing run_checks with the same tsc command (recorded with Kind: "test")
	// MUST cross-clear the open failure from last_build_json.
	item := BatchCheckItem{Name: "typecheck", Command: "npx tsc --noEmit", Cwd: ws}
	cpCleared, err := db.RecordVerification(sess, Verification{
		Kind:            "test",
		RuleID:          "run_checks",
		Command:         "npx tsc --noEmit",
		ExitCode:        &zero,
		Passed:          &passedTrue,
		Outcome:         "pass",
		Summary:         "Checks: 1/1 passed",
		Worktree:        ws,
		BatchTotalCount: 1,
		BatchCommands:   []BatchCheckItem{item},
		PassedCommands:  []BatchCheckItem{item},
	})
	if err != nil {
		t.Fatal(err)
	}
	if cpCleared.LastBuild == nil || !cpCleared.LastBuild.OK || cpCleared.LastBuild.UnresolvedCount != 0 || len(cpCleared.LastBuild.UnresolvedFailures) != 0 {
		t.Fatalf("expected run_checks pass to cross-clear LastBuild, got %+v", cpCleared.LastBuild)
	}

	// 3. Record a test failure and confirm it remains unresolved until a passing check resolves it.
	cpTestFail, err := db.RecordVerification(sess, Verification{
		Kind:           "test",
		Command:        "go test ./...",
		ExitCode:       &one,
		Passed:         &passedFalse,
		Outcome:        "fail",
		FailureExcerpt: "FAIL",
		Worktree:       ws,
	})
	if err != nil {
		t.Fatal(err)
	}
	if cpTestFail.LastTest == nil || cpTestFail.LastTest.UnresolvedCount != 1 {
		t.Fatalf("expected LastTest UnresolvedCount=1, got %+v", cpTestFail.LastTest)
	}
}

func TestNodeCheckKeyBidirectionalInterop(t *testing.T) {
	db := openTestDB(t)
	ws := t.TempDir()
	sess := identity.SessionID("sess-node-checkkey-interop")

	idNode := ExtractCheckIdentityWithCwd("test", "", "node --test tests/a.test.js", checkidDirKey(ws))
	wantSuffix := ":test:node-test:tests/a.test.js"
	if !strings.HasSuffix(idNode.CheckKey, wantSuffix) {
		t.Fatalf("expected Go checkKey to end with %q, got %q", wantSuffix, idNode.CheckKey)
	}

	// Simulate Node be62a66 recording a failure with canonical checkKey, then Go passing.
	one := 1
	zero := 0
	passedFalse := false
	passedTrue := true
	if _, err := db.RecordVerification(sess, Verification{
		Kind:           "test",
		Command:        "node --test tests/a.test.js",
		ExitCode:       &one,
		Passed:         &passedFalse,
		Outcome:        "fail",
		FailureExcerpt: "not ok 1",
		Worktree:       ws,
	}); err != nil {
		t.Fatal(err)
	}
	cpCleared, err := db.RecordVerification(sess, Verification{
		Kind:     "test",
		Command:  "node --test tests/a.test.js",
		ExitCode: &zero,
		Passed:   &passedTrue,
		Outcome:  "pass",
		Worktree: ws,
	})
	if err != nil {
		t.Fatal(err)
	}
	if cpCleared.LastTest == nil || !cpCleared.LastTest.OK || cpCleared.LastTest.UnresolvedCount != 0 {
		t.Fatalf("expected Go pass to clear Node-compatible failure, got %+v", cpCleared.LastTest)
	}

	// Verify Go failure stores Node-compatible checkKey.
	cpFail, err := db.RecordVerification(sess, Verification{
		Kind:           "test",
		Command:        "node --test tests/b.test.js",
		ExitCode:       &one,
		Passed:         &passedFalse,
		Outcome:        "fail",
		FailureExcerpt: "not ok 2",
		Worktree:       ws,
	})
	if err != nil {
		t.Fatal(err)
	}
	if cpFail.LastTest == nil || len(cpFail.LastTest.UnresolvedFailures) != 1 ||
		!strings.HasSuffix(cpFail.LastTest.UnresolvedFailures[0].CheckKey, ":test:node-test:tests/b.test.js") {
		t.Fatalf("expected stored failure CheckKey to match Node format, got %+v", cpFail.LastTest)
	}
}

func checkidDirKey(ws string) string {
	return checkid.CheckDirectoryKey(ws, "")
}

func TestNineNodeScriptsFailurePersistenceAcrossRestart(t *testing.T) {
	dbPath := pathutil.Abs(filepath.Join(t.TempDir(), "nine-scripts.db"))
	db, err := Open(dbPath, CreateIfMissing, ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	sess := identity.SessionID("sess-nine-node-scripts")
	ws := t.TempDir()
	failCode := 1
	zero := 0
	passedFalse := false
	passedTrue := true

	batch := make([]BatchCheckItem, 0, 9)
	for i := 1; i <= 9; i++ {
		batch = append(batch, BatchCheckItem{
			Name:    fmt.Sprintf("check%d", i),
			Command: fmt.Sprintf("node scripts/check%d.mjs", i),
			Cwd:     ws,
		})
	}
	if _, err := db.RecordVerification(sess, Verification{
		Kind:            "test",
		RuleID:          "run_checks",
		Command:         batch[0].Command,
		ExitCode:        &failCode,
		Passed:          &passedFalse,
		Summary:         "Checks: 0/9 passed, 9 failed",
		FailureExcerpt:  "AssertionError",
		Worktree:        ws,
		BatchTotalCount: 9,
		BatchCommands:   batch,
		FailedCommands:  batch,
	}); err != nil {
		t.Fatal(err)
	}

	// Pass ONLY the first eight scripts (1..8).
	for i := 0; i < 8; i++ {
		if _, err := db.RecordVerification(sess, Verification{
			Kind:            "test",
			RuleID:          "run_checks",
			Command:         batch[i].Command,
			ExitCode:        &zero,
			Passed:          &passedTrue,
			Summary:         "Checks: 1/1 passed",
			Worktree:        ws,
			BatchTotalCount: 1,
			BatchCommands:   []BatchCheckItem{batch[i]},
			PassedCommands:  []BatchCheckItem{batch[i]},
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	// Reopen DB from disk and assert ONLY #9 remains unresolved.
	db2, err := Open(dbPath, MustExist, ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db2.Close() }()

	cp, err := db2.Checkpoint(sess)
	if err != nil {
		t.Fatal(err)
	}
	if cp.LastTest == nil || cp.LastTest.UnresolvedCount != 1 || len(cp.LastTest.UnresolvedFailures) != 1 {
		t.Fatalf("expected ONLY #9 unresolved after passing 1..8, got %+v", cp.LastTest)
	}
	if got := cp.LastTest.UnresolvedFailures[0].Command; got != "node scripts/check9.mjs" {
		t.Fatalf("expected remaining failure node scripts/check9.mjs, got %q", got)
	}
}

func TestChainedCdFailureDoesNotResolveFromFirstDir(t *testing.T) {
	dbPath := pathutil.Abs(filepath.Join(t.TempDir(), "chained-cd.db"))
	db, err := Open(dbPath, CreateIfMissing, ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	sess := identity.SessionID("sess-chained-cd")
	ws := t.TempDir()
	failCode := 1
	zero := 0
	passedFalse := false
	passedTrue := true

	if _, err := db.RecordVerification(sess, Verification{
		Kind:           "test",
		Command:        "cd a && npm test && cd ../b && npm test",
		ExitCode:       &failCode,
		Passed:         &passedFalse,
		Outcome:        "fail",
		FailureExcerpt: "FAIL in b",
		Worktree:       ws,
	}); err != nil {
		t.Fatal(err)
	}

	// Rerun only A via both `cd a && npm test` and `npm test` with cwd `a`.
	if _, err := db.RecordVerification(sess, Verification{
		Kind:     "test",
		Command:  "cd a && npm test",
		ExitCode: &zero,
		Passed:   &passedTrue,
		Outcome:  "pass",
		Worktree: ws,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.RecordVerification(sess, Verification{
		Kind:     "test",
		Command:  "npm test",
		ExitCode: &zero,
		Passed:   &passedTrue,
		Outcome:  "pass",
		Worktree: ws,
		Cwd:      filepath.Join(ws, "a"),
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	// Reopen DB and assert B remains unresolved.
	db2, err := Open(dbPath, MustExist, ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db2.Close() }()

	cp, err := db2.Checkpoint(sess)
	if err != nil {
		t.Fatal(err)
	}
	if cp.LastTest == nil || cp.LastTest.UnresolvedCount != 1 || len(cp.LastTest.UnresolvedFailures) != 1 {
		t.Fatalf("expected B to remain unresolved after passing only A, got %+v", cp.LastTest)
	}

	// Now rerun B successfully and assert B resolves.
	cpB, err := db2.RecordVerification(sess, Verification{
		Kind:     "test",
		Command:  "npm test",
		ExitCode: &zero,
		Passed:   &passedTrue,
		Outcome:  "pass",
		Worktree: ws,
		Cwd:      filepath.Join(ws, "b"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if cpB.LastTest == nil || cpB.LastTest.UnresolvedCount != 0 || len(cpB.LastTest.UnresolvedFailures) != 0 {
		t.Fatalf("expected B to resolve after passing in b, got %+v", cpB.LastTest)
	}
}

func TestPassFailDirectoryParityCdDashPushdPopdSubshell(t *testing.T) {
	failCode := 1
	zero := 0
	passedFalse := false
	passedTrue := true

	t.Run("cd-dash", func(t *testing.T) {
		dbPath := pathutil.Abs(filepath.Join(t.TempDir(), "cd-dash.db"))
		db, err := Open(dbPath, CreateIfMissing, ServerProfile)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = db.Close() }()
		sess := identity.SessionID("sess-cd-dash")
		ws := t.TempDir()

		if _, err := db.RecordVerification(sess, Verification{
			Kind:           "test",
			Command:        "cd a && cd ../b && cd - && npm test",
			ExitCode:       &failCode,
			Passed:         &passedFalse,
			Outcome:        "fail",
			FailureExcerpt: "FAIL_A",
			Worktree:       ws,
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := db.RecordVerification(sess, Verification{
			Kind:           "test",
			Command:        "npm test",
			Cwd:            filepath.Join(ws, "b"),
			ExitCode:       &failCode,
			Passed:         &passedFalse,
			Outcome:        "fail",
			FailureExcerpt: "FAIL_B",
			Worktree:       ws,
		}); err != nil {
			t.Fatal(err)
		}

		cp, err := db.RecordVerification(sess, Verification{
			Kind:     "test",
			Command:  "cd a && cd ../b && cd - && npm test",
			ExitCode: &zero,
			Passed:   &passedTrue,
			Outcome:  "pass",
			Worktree: ws,
		})
		if err != nil {
			t.Fatal(err)
		}
		if cp.LastTest == nil || cp.LastTest.UnresolvedCount != 1 || len(cp.LastTest.UnresolvedFailures) != 1 {
			t.Fatalf("expected only FAIL_B to remain unresolved, got %+v", cp.LastTest)
		}
		if cp.LastTest.UnresolvedFailures[0].FailureExcerpt != "FAIL_B" {
			t.Fatalf("expected remaining failure FAIL_B, got %q", cp.LastTest.UnresolvedFailures[0].FailureExcerpt)
		}
	})

	t.Run("pushd-popd", func(t *testing.T) {
		dbPath := pathutil.Abs(filepath.Join(t.TempDir(), "pushd-popd.db"))
		db, err := Open(dbPath, CreateIfMissing, ServerProfile)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = db.Close() }()
		sess := identity.SessionID("sess-pushd-popd")
		ws := t.TempDir()

		if _, err := db.RecordVerification(sess, Verification{
			Kind:           "test",
			Command:        "npm test",
			ExitCode:       &failCode,
			Passed:         &passedFalse,
			Outcome:        "fail",
			FailureExcerpt: "FAIL_ROOT",
			Worktree:       ws,
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := db.RecordVerification(sess, Verification{
			Kind:           "test",
			Command:        "npm test",
			Cwd:            filepath.Join(ws, "a"),
			ExitCode:       &failCode,
			Passed:         &passedFalse,
			Outcome:        "fail",
			FailureExcerpt: "FAIL_A",
			Worktree:       ws,
		}); err != nil {
			t.Fatal(err)
		}

		cp, err := db.RecordVerification(sess, Verification{
			Kind:     "test",
			Command:  "pushd a && echo ok && popd && npm test",
			ExitCode: &zero,
			Passed:   &passedTrue,
			Outcome:  "pass",
			Worktree: ws,
		})
		if err != nil {
			t.Fatal(err)
		}
		if cp.LastTest == nil || cp.LastTest.UnresolvedCount != 1 || len(cp.LastTest.UnresolvedFailures) != 1 {
			t.Fatalf("expected only FAIL_A to remain unresolved, got %+v", cp.LastTest)
		}
		if cp.LastTest.UnresolvedFailures[0].FailureExcerpt != "FAIL_A" {
			t.Fatalf("expected remaining failure FAIL_A, got %q", cp.LastTest.UnresolvedFailures[0].FailureExcerpt)
		}
	})

	t.Run("subshell", func(t *testing.T) {
		dbPath := pathutil.Abs(filepath.Join(t.TempDir(), "subshell.db"))
		db, err := Open(dbPath, CreateIfMissing, ServerProfile)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = db.Close() }()
		sess := identity.SessionID("sess-subshell")
		ws := t.TempDir()

		if _, err := db.RecordVerification(sess, Verification{
			Kind:           "test",
			Command:        "npm test",
			ExitCode:       &failCode,
			Passed:         &passedFalse,
			Outcome:        "fail",
			FailureExcerpt: "FAIL_ROOT",
			Worktree:       ws,
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := db.RecordVerification(sess, Verification{
			Kind:           "test",
			Command:        "(cd a && npm test)",
			ExitCode:       &failCode,
			Passed:         &passedFalse,
			Outcome:        "fail",
			FailureExcerpt: "FAIL_A",
			Worktree:       ws,
		}); err != nil {
			t.Fatal(err)
		}

		cp, err := db.RecordVerification(sess, Verification{
			Kind:     "test",
			Command:  "(cd a && npm test)",
			ExitCode: &zero,
			Passed:   &passedTrue,
			Outcome:  "pass",
			Worktree: ws,
		})
		if err != nil {
			t.Fatal(err)
		}
		if cp.LastTest == nil || cp.LastTest.UnresolvedCount != 1 || len(cp.LastTest.UnresolvedFailures) != 1 {
			t.Fatalf("expected only FAIL_ROOT to remain unresolved, got %+v", cp.LastTest)
		}
		if cp.LastTest.UnresolvedFailures[0].FailureExcerpt != "FAIL_ROOT" {
			t.Fatalf("expected remaining failure FAIL_ROOT, got %q", cp.LastTest.UnresolvedFailures[0].FailureExcerpt)
		}
	})
}

func TestChainedCdAFailsPassBOnlyLeavesAUnresolved(t *testing.T) {
	t.Run("pass_b_only_leaves_a_unresolved", func(t *testing.T) {
		dbPath := pathutil.Abs(filepath.Join(t.TempDir(), "chained-ab.db"))
		db, err := Open(dbPath, CreateIfMissing, ServerProfile)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = db.Close() }()

		sess := identity.SessionID("sess-chained-pass-b")
		ws := t.TempDir()
		failCode := 1
		zero := 0
		passedFalse := false
		passedTrue := true

		if _, err := db.RecordVerification(sess, Verification{
			Kind:           "test",
			Command:        "cd a && npm test && cd ../b && npm test",
			ExitCode:       &failCode,
			Passed:         &passedFalse,
			Outcome:        "fail",
			FailureExcerpt: "FAIL in a",
			Worktree:       ws,
		}); err != nil {
			t.Fatal(err)
		}

		// Passing only B must leave A unresolved.
		cpAfterB, err := db.RecordVerification(sess, Verification{
			Kind:     "test",
			Command:  "cd b && npm test",
			ExitCode: &zero,
			Passed:   &passedTrue,
			Outcome:  "pass",
			Worktree: ws,
		})
		if err != nil {
			t.Fatal(err)
		}
		if cpAfterB.LastTest == nil || cpAfterB.LastTest.UnresolvedCount != 1 || len(cpAfterB.LastTest.UnresolvedFailures) != 1 {
			t.Fatalf("expected A to remain unresolved after passing only B, got %+v", cpAfterB.LastTest)
		}
		wantDirA := checkid.CheckDirectoryKey(filepath.Join(ws, "a"), ws)
		if !strings.HasPrefix(cpAfterB.LastTest.UnresolvedFailures[0].CheckKey, wantDirA) {
			t.Fatalf("expected remaining unresolved failure in dir a (%q), got %+v", wantDirA, cpAfterB.LastTest.UnresolvedFailures[0])
		}

		// Now passing A resolves everything.
		cpAfterA, err := db.RecordVerification(sess, Verification{
			Kind:     "test",
			Command:  "cd a && npm test",
			ExitCode: &zero,
			Passed:   &passedTrue,
			Outcome:  "pass",
			Worktree: ws,
		})
		if err != nil {
			t.Fatal(err)
		}
		if cpAfterA.LastTest == nil || cpAfterA.LastTest.UnresolvedCount != 0 || len(cpAfterA.LastTest.UnresolvedFailures) != 0 {
			t.Fatalf("expected all failures resolved after passing A, got %+v", cpAfterA.LastTest)
		}
	})

	t.Run("pass_a_only_leaves_b_unresolved", func(t *testing.T) {
		dbPath := pathutil.Abs(filepath.Join(t.TempDir(), "chained-ba.db"))
		db, err := Open(dbPath, CreateIfMissing, ServerProfile)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = db.Close() }()

		sess := identity.SessionID("sess-chained-pass-a")
		ws := t.TempDir()
		failCode := 1
		zero := 0
		passedFalse := false
		passedTrue := true

		if _, err := db.RecordVerification(sess, Verification{
			Kind:           "test",
			Command:        "cd a && npm test && cd ../b && npm test",
			ExitCode:       &failCode,
			Passed:         &passedFalse,
			Outcome:        "fail",
			FailureExcerpt: "FAIL in b",
			Worktree:       ws,
		}); err != nil {
			t.Fatal(err)
		}

		cpAfterA, err := db.RecordVerification(sess, Verification{
			Kind:     "test",
			Command:  "cd a && npm test",
			ExitCode: &zero,
			Passed:   &passedTrue,
			Outcome:  "pass",
			Worktree: ws,
		})
		if err != nil {
			t.Fatal(err)
		}
		if cpAfterA.LastTest == nil || cpAfterA.LastTest.UnresolvedCount != 1 || len(cpAfterA.LastTest.UnresolvedFailures) != 1 {
			t.Fatalf("expected B to remain unresolved after passing only A, got %+v", cpAfterA.LastTest)
		}
		wantDirB := checkid.CheckDirectoryKey(filepath.Join(ws, "b"), ws)
		if !strings.HasPrefix(cpAfterA.LastTest.UnresolvedFailures[0].CheckKey, wantDirB) {
			t.Fatalf("expected remaining unresolved failure in dir b (%q), got %+v", wantDirB, cpAfterA.LastTest.UnresolvedFailures[0])
		}

		cpAfterB, err := db.RecordVerification(sess, Verification{
			Kind:     "test",
			Command:  "cd b && npm test",
			ExitCode: &zero,
			Passed:   &passedTrue,
			Outcome:  "pass",
			Worktree: ws,
		})
		if err != nil {
			t.Fatal(err)
		}
		if cpAfterB.LastTest == nil || cpAfterB.LastTest.UnresolvedCount != 0 || len(cpAfterB.LastTest.UnresolvedFailures) != 0 {
			t.Fatalf("expected all failures resolved after passing B, got %+v", cpAfterB.LastTest)
		}
	})

	t.Run("failed_commands_pass_b_only_leaves_a_unresolved", func(t *testing.T) {
		dbPath := pathutil.Abs(filepath.Join(t.TempDir(), "chained-fc-ab.db"))
		db, err := Open(dbPath, CreateIfMissing, ServerProfile)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = db.Close() }()

		sess := identity.SessionID("sess-chained-fc-pass-b")
		ws := t.TempDir()
		failCode := 1
		zero := 0
		passedFalse := false
		passedTrue := true

		if _, err := db.RecordVerification(sess, Verification{
			Kind:     "test",
			ExitCode: &failCode,
			Passed:   &passedFalse,
			Outcome:  "fail",
			FailedCommands: []BatchCheckItem{
				{
					Name:           "ab",
					Command:        "cd a && npm test && cd ../b && npm test",
					ExitCode:       &failCode,
					FailureExcerpt: "FAIL in a",
				},
			},
			Worktree: ws,
		}); err != nil {
			t.Fatal(err)
		}

		// Passing only B must leave A unresolved.
		cpAfterB, err := db.RecordVerification(sess, Verification{
			Kind:     "test",
			ExitCode: &zero,
			Passed:   &passedTrue,
			Outcome:  "pass",
			PassedCommands: []BatchCheckItem{
				{Name: "b", Command: "cd b && npm test"},
			},
			Worktree: ws,
		})
		if err != nil {
			t.Fatal(err)
		}
		if cpAfterB.LastTest == nil || cpAfterB.LastTest.UnresolvedCount != 1 || len(cpAfterB.LastTest.UnresolvedFailures) != 1 {
			t.Fatalf("expected A to remain unresolved after passing only B, got %+v", cpAfterB.LastTest)
		}
		wantDirA := checkid.CheckDirectoryKey(filepath.Join(ws, "a"), ws)
		if !strings.HasPrefix(cpAfterB.LastTest.UnresolvedFailures[0].CheckKey, wantDirA) {
			t.Fatalf("expected remaining unresolved failure in dir a (%q), got %+v", wantDirA, cpAfterB.LastTest.UnresolvedFailures[0])
		}

		// Now passing A resolves everything.
		cpAfterA, err := db.RecordVerification(sess, Verification{
			Kind:     "test",
			ExitCode: &zero,
			Passed:   &passedTrue,
			Outcome:  "pass",
			PassedCommands: []BatchCheckItem{
				{Name: "a", Command: "cd a && npm test"},
			},
			Worktree: ws,
		})
		if err != nil {
			t.Fatal(err)
		}
		if cpAfterA.LastTest == nil || cpAfterA.LastTest.UnresolvedCount != 0 || len(cpAfterA.LastTest.UnresolvedFailures) != 0 {
			t.Fatalf("expected all failures resolved after passing A, got %+v", cpAfterA.LastTest)
		}
	})

	t.Run("failed_commands_pass_a_only_leaves_b_unresolved", func(t *testing.T) {
		dbPath := pathutil.Abs(filepath.Join(t.TempDir(), "chained-fc-ba.db"))
		db, err := Open(dbPath, CreateIfMissing, ServerProfile)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = db.Close() }()

		sess := identity.SessionID("sess-chained-fc-pass-a")
		ws := t.TempDir()
		failCode := 1
		zero := 0
		passedFalse := false
		passedTrue := true

		if _, err := db.RecordVerification(sess, Verification{
			Kind:     "test",
			ExitCode: &failCode,
			Passed:   &passedFalse,
			Outcome:  "fail",
			FailedCommands: []BatchCheckItem{
				{
					Name:           "ab",
					Command:        "cd a && npm test && cd ../b && npm test",
					ExitCode:       &failCode,
					FailureExcerpt: "FAIL in b",
				},
			},
			Worktree: ws,
		}); err != nil {
			t.Fatal(err)
		}

		cpAfterA, err := db.RecordVerification(sess, Verification{
			Kind:     "test",
			ExitCode: &zero,
			Passed:   &passedTrue,
			Outcome:  "pass",
			PassedCommands: []BatchCheckItem{
				{Name: "a", Command: "cd a && npm test"},
			},
			Worktree: ws,
		})
		if err != nil {
			t.Fatal(err)
		}
		if cpAfterA.LastTest == nil || cpAfterA.LastTest.UnresolvedCount != 1 || len(cpAfterA.LastTest.UnresolvedFailures) != 1 {
			t.Fatalf("expected B to remain unresolved after passing only A, got %+v", cpAfterA.LastTest)
		}
		wantDirB := checkid.CheckDirectoryKey(filepath.Join(ws, "b"), ws)
		if !strings.HasPrefix(cpAfterA.LastTest.UnresolvedFailures[0].CheckKey, wantDirB) {
			t.Fatalf("expected remaining unresolved failure in dir b (%q), got %+v", wantDirB, cpAfterA.LastTest.UnresolvedFailures[0])
		}

		cpAfterB, err := db.RecordVerification(sess, Verification{
			Kind:     "test",
			ExitCode: &zero,
			Passed:   &passedTrue,
			Outcome:  "pass",
			PassedCommands: []BatchCheckItem{
				{Name: "b", Command: "cd b && npm test"},
			},
			Worktree: ws,
		})
		if err != nil {
			t.Fatal(err)
		}
		if cpAfterB.LastTest == nil || cpAfterB.LastTest.UnresolvedCount != 0 || len(cpAfterB.LastTest.UnresolvedFailures) != 0 {
			t.Fatalf("expected all failures resolved after passing B, got %+v", cpAfterB.LastTest)
		}
	})
}

func TestSingleLineCompoundRunChecksAndPartialMissingDetails(t *testing.T) {
	t.Run("single_line_compound_run_checks", func(t *testing.T) {
		tmp := t.TempDir()
		ws := filepath.Join(tmp, "ws")
		if err := os.MkdirAll(filepath.Join(ws, "a"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(ws, "b"), 0o755); err != nil {
			t.Fatal(err)
		}
		db, err := Open(pathutil.Abs(filepath.Join(tmp, "s.db")), CreateIfMissing, ServerProfile)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()

		sess := identity.SessionID("s-compound-rc")
		one := 1
		zero := 0
		passedFalse := false
		passedTrue := true

		cpFail, err := db.RecordVerification(sess, Verification{
			Kind:     "test",
			RuleID:   "run_checks",
			ExitCode: &one,
			Passed:   &passedFalse,
			Outcome:  "fail",
			FailedCommands: []BatchCheckItem{
				{Name: "ab", Command: "cd a && npm test && cd ../b && npm test", ExitCode: &one, FailureExcerpt: "ERR_A"},
			},
			Worktree: ws,
		})
		if err != nil {
			t.Fatal(err)
		}
		if cpFail.LastTest == nil || cpFail.LastTest.UnresolvedCount != 2 {
			t.Fatalf("expected single-line compound run_checks to expand to 2 unresolved items, got %+v", cpFail.LastTest)
		}

		cpAfterB, err := db.RecordVerification(sess, Verification{
			Kind:     "test",
			RuleID:   "run_checks",
			ExitCode: &zero,
			Passed:   &passedTrue,
			Outcome:  "pass",
			PassedCommands: []BatchCheckItem{
				{Name: "only-b", Command: "cd b && npm test"},
			},
			Worktree: ws,
		})
		if err != nil {
			t.Fatal(err)
		}
		if cpAfterB.LastTest == nil || cpAfterB.LastTest.UnresolvedCount != 1 {
			t.Fatalf("passing only B must leave A unresolved, got %+v", cpAfterB.LastTest)
		}
	})

	t.Run("partial_missing_details_3_to_2", func(t *testing.T) {
		tmp := t.TempDir()
		ws := filepath.Join(tmp, "ws")
		if err := os.MkdirAll(ws, 0o755); err != nil {
			t.Fatal(err)
		}
		db, err := Open(pathutil.Abs(filepath.Join(tmp, "s.db")), CreateIfMissing, ServerProfile)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()

		sess := identity.SessionID("s-partial-3-2")
		one := 1
		zero := 0
		passedFalse := false
		passedTrue := true

		cpFail, err := db.RecordVerification(sess, Verification{
			Kind:     "test",
			RuleID:   "run_checks",
			ExitCode: &one,
			Passed:   &passedFalse,
			Outcome:  "fail",
			BatchCommands: []BatchCheckItem{
				{Name: "A", Command: "node --test a.test.js"},
				{Name: "B", Command: "node --test b.test.js"},
				{Name: "C", Command: "node --test c.test.js"},
			},
			FailedCommands: []BatchCheckItem{
				{Name: "A", Command: "node --test a.test.js", ExitCode: &one, FailureExcerpt: "ERR_PARTIAL_A"},
			},
			BatchTotalCount:     3,
			MissingDetails:      true,
			MissingFailureCount: 2,
			Worktree:            ws,
		})
		if err != nil {
			t.Fatal(err)
		}
		if cpFail.LastTest == nil || cpFail.LastTest.UnresolvedCount != 3 || len(cpFail.LastTest.UnresolvedFailures) != 3 {
			t.Fatalf("expected unresolvedCount=3 (A + 2 missing-detail items), got %+v", cpFail.LastTest)
		}

		cpRetryA, err := db.RecordVerification(sess, Verification{
			Kind:     "test",
			RuleID:   "run_checks",
			ExitCode: &zero,
			Passed:   &passedTrue,
			Outcome:  "pass",
			BatchCommands: []BatchCheckItem{
				{Name: "A", Command: "node --test a.test.js"},
			},
			PassedCommands: []BatchCheckItem{
				{Name: "A", Command: "node --test a.test.js"},
			},
			BatchTotalCount: 1,
			Worktree:        ws,
		})
		if err != nil {
			t.Fatal(err)
		}
		if cpRetryA.LastTest == nil || cpRetryA.LastTest.UnresolvedCount != 2 || len(cpRetryA.LastTest.UnresolvedFailures) != 2 {
			t.Fatalf("expected unresolvedCount=2 after A passes, got %+v", cpRetryA.LastTest)
		}

		cpRetryB, err := db.RecordVerification(sess, Verification{
			Kind:     "test",
			RuleID:   "run_checks",
			ExitCode: &zero,
			Passed:   &passedTrue,
			Outcome:  "pass",
			BatchCommands: []BatchCheckItem{
				{Name: "B", Command: "node --test b.test.js"},
			},
			PassedCommands: []BatchCheckItem{
				{Name: "B", Command: "node --test b.test.js"},
			},
			BatchTotalCount: 1,
			Worktree:        ws,
		})
		if err != nil {
			t.Fatal(err)
		}
		if cpRetryB.LastTest == nil || cpRetryB.LastTest.UnresolvedCount != 1 || len(cpRetryB.LastTest.UnresolvedFailures) != 1 {
			t.Fatalf("expected unresolvedCount=1 after B passes, got %+v", cpRetryB.LastTest)
		}

		cpRetryC, err := db.RecordVerification(sess, Verification{
			Kind:     "test",
			RuleID:   "run_checks",
			ExitCode: &zero,
			Passed:   &passedTrue,
			Outcome:  "pass",
			BatchCommands: []BatchCheckItem{
				{Name: "C", Command: "node --test c.test.js"},
			},
			PassedCommands: []BatchCheckItem{
				{Name: "C", Command: "node --test c.test.js"},
			},
			BatchTotalCount: 1,
			Worktree:        ws,
		})
		if err != nil {
			t.Fatal(err)
		}
		if cpRetryC.LastTest == nil || cpRetryC.LastTest.UnresolvedCount != 0 || len(cpRetryC.LastTest.UnresolvedFailures) != 0 || !cpRetryC.LastTest.OK {
			t.Fatalf("expected unresolvedCount=0 and OK=true after C passes, got %+v", cpRetryC.LastTest)
		}
	})
}

func TestCrossSlotClearingHeadGuard(t *testing.T) {
	ws := t.TempDir()
	failCode := 1
	zero := 0
	passedFalse := false
	passedTrue := true
	buildCmd := "go build ./cmd/app"
	testFailCmd := "go test ./pkg/alpha"
	testKeepCmd := "go test ./pkg/beta"

	buildID := ExtractCheckIdentityWithCwd("build", "", buildCmd, checkid.CheckDirectoryKey(ws, ws))
	testFailID := ExtractCheckIdentityWithCwd("test", "", testFailCmd, checkid.CheckDirectoryKey(ws, ws))
	testKeepID := ExtractCheckIdentityWithCwd("test", "", testKeepCmd, checkid.CheckDirectoryKey(ws, ws))

	seedSlot := func(t *testing.T, db *DB, sess identity.SessionID, slot VerificationSlot) {
		t.Helper()
		raw, err := json.Marshal(slot)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.qe.Exec(`
			INSERT INTO session_checkpoints (session_id, worktree, modified_files_json, last_test_json, last_build_json, updated_ts, updated_at)
			VALUES (?, ?, '[]', ?, NULL, 1000, '2026-12-17T00:00:00Z')
		`, normSessionID(sess), ws, string(raw)); err != nil {
			t.Fatal(err)
		}
	}

	makeFailures := func() []UnresolvedFailure {
		return []UnresolvedFailure{
			{
				Kind:           "test",
				Name:           "alpha",
				Command:        testFailCmd,
				CheckKey:       testFailID.CheckKey,
				ExitCode:       &failCode,
				FailureExcerpt: "FAIL alpha",
				Summary:        "alpha summary",
				SourceID:       "src-alpha",
				At:             "2026-12-17T00:00:01Z",
			},
			{
				Kind:           "test",
				Name:           "beta",
				Command:        testKeepCmd,
				CheckKey:       testKeepID.CheckKey,
				ExitCode:       &failCode,
				FailureExcerpt: "FAIL beta",
				Summary:        "beta summary",
				SourceID:       "src-beta",
				At:             "2026-12-17T00:00:02Z",
			},
		}
	}

	t.Run("ok_true_preserves_head", func(t *testing.T) {
		db, err := Open(pathutil.Abs(filepath.Join(t.TempDir(), "s.db")), CreateIfMissing, ServerProfile)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		sess := identity.SessionID("cross-ok")
		headCmd := "go test ./pkg/head"
		seedSlot(t, db, sess, VerificationSlot{
			Command:            headCmd,
			Name:               "head-ok",
			CheckKey:           "head:ok",
			OK:                 true,
			Outcome:            "pass",
			ExitCode:           &zero,
			Summary:            "head summary",
			UnresolvedCount:    2,
			UnresolvedFailures: makeFailures(),
			At:                 "2026-12-17T00:00:10Z",
		})
		cp, err := db.RecordVerification(sess, Verification{
			Kind:           "build",
			RuleID:         "run_checks",
			Command:        buildCmd,
			CheckKey:       buildID.CheckKey,
			ExitCode:       &zero,
			Passed:         &passedTrue,
			Outcome:        "pass",
			PassedCommands: []BatchCheckItem{{Name: "alpha", Command: testFailCmd}},
			Worktree:       ws,
		})
		if err != nil {
			t.Fatal(err)
		}
		if cp.LastTest == nil || len(cp.LastTest.UnresolvedFailures) != 1 || cp.LastTest.UnresolvedFailures[0].CheckKey != testKeepID.CheckKey {
			t.Fatalf("expected unresolved failures to shrink to beta, got %+v", cp.LastTest)
		}
		if cp.LastTest.Command != headCmd || cp.LastTest.CheckKey != "head:ok" || !cp.LastTest.OK {
			t.Fatalf("expected OK slot head to stay intact, got %+v", cp.LastTest)
		}
	})

	t.Run("timed_out_preserves_head", func(t *testing.T) {
		db, err := Open(pathutil.Abs(filepath.Join(t.TempDir(), "s.db")), CreateIfMissing, ServerProfile)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		sess := identity.SessionID("cross-timeout")
		headCmd := "go test ./pkg/timeout"
		prev := makeFailures()[0]
		seedSlot(t, db, sess, VerificationSlot{
			Command:            headCmd,
			Name:               "head-timeout",
			CheckKey:           "head:timeout",
			OK:                 false,
			Outcome:            "timeout",
			TimedOut:           true,
			ExitCode:           &failCode,
			Summary:            "timeout summary",
			PreviousFailure:    &prev,
			UnresolvedCount:    2,
			UnresolvedFailures: makeFailures(),
			At:                 "2026-12-17T00:00:10Z",
		})
		cp, err := db.RecordVerification(sess, Verification{
			Kind:           "build",
			RuleID:         "run_checks",
			Command:        buildCmd,
			CheckKey:       buildID.CheckKey,
			ExitCode:       &zero,
			Passed:         &passedTrue,
			Outcome:        "pass",
			PassedCommands: []BatchCheckItem{{Name: "alpha", Command: testFailCmd}},
			Worktree:       ws,
		})
		if err != nil {
			t.Fatal(err)
		}
		if cp.LastTest == nil || len(cp.LastTest.UnresolvedFailures) != 1 {
			t.Fatalf("expected unresolved failures to shrink to 1, got %+v", cp.LastTest)
		}
		if cp.LastTest.Command != headCmd || cp.LastTest.CheckKey != "head:timeout" || !cp.LastTest.TimedOut {
			t.Fatalf("expected TimedOut slot head to stay intact, got %+v", cp.LastTest)
		}
		if cp.LastTest.PreviousFailure == nil || cp.LastTest.PreviousFailure.CheckKey != testKeepID.CheckKey {
			t.Fatalf("expected PreviousFailure to update to remaining top failure beta, got %+v", cp.LastTest.PreviousFailure)
		}
	})

	t.Run("missing_details_preserves_head", func(t *testing.T) {
		db, err := Open(pathutil.Abs(filepath.Join(t.TempDir(), "s.db")), CreateIfMissing, ServerProfile)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		sess := identity.SessionID("cross-missing")
		headCmd := "run_checks"
		seedSlot(t, db, sess, VerificationSlot{
			Command:            headCmd,
			Name:               "head-missing",
			CheckKey:           "head:missing",
			OK:                 false,
			Outcome:            "fail",
			MissingDetails:     true,
			ExitCode:           &failCode,
			Summary:            "missing summary",
			UnresolvedCount:    2,
			UnresolvedFailures: makeFailures(),
			At:                 "2026-12-17T00:00:10Z",
		})
		cp, err := db.RecordVerification(sess, Verification{
			Kind:           "build",
			RuleID:         "run_checks",
			Command:        buildCmd,
			CheckKey:       buildID.CheckKey,
			ExitCode:       &zero,
			Passed:         &passedTrue,
			Outcome:        "pass",
			PassedCommands: []BatchCheckItem{{Name: "alpha", Command: testFailCmd}},
			Worktree:       ws,
		})
		if err != nil {
			t.Fatal(err)
		}
		if cp.LastTest == nil || len(cp.LastTest.UnresolvedFailures) != 1 {
			t.Fatalf("expected unresolved failures to shrink to 1, got %+v", cp.LastTest)
		}
		if cp.LastTest.Command != headCmd || cp.LastTest.CheckKey != "head:missing" || !cp.LastTest.MissingDetails {
			t.Fatalf("expected MissingDetails slot head to stay intact, got %+v", cp.LastTest)
		}
	})

	t.Run("same_check_key_preserves_head", func(t *testing.T) {
		db, err := Open(pathutil.Abs(filepath.Join(t.TempDir(), "s.db")), CreateIfMissing, ServerProfile)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		sess := identity.SessionID("cross-same-key")
		seedSlot(t, db, sess, VerificationSlot{
			Command:            "original beta head",
			Name:               "original-beta",
			CheckKey:           testKeepID.CheckKey,
			OK:                 false,
			Outcome:            "fail",
			ExitCode:           &failCode,
			Summary:            "original beta summary",
			FailureExcerpt:     "original excerpt",
			UnresolvedCount:    2,
			UnresolvedFailures: makeFailures(),
			At:                 "2026-12-17T00:00:10Z",
		})
		cp, err := db.RecordVerification(sess, Verification{
			Kind:           "build",
			RuleID:         "run_checks",
			Command:        buildCmd,
			CheckKey:       buildID.CheckKey,
			ExitCode:       &zero,
			Passed:         &passedTrue,
			Outcome:        "pass",
			PassedCommands: []BatchCheckItem{{Name: "alpha", Command: testFailCmd}},
			Worktree:       ws,
		})
		if err != nil {
			t.Fatal(err)
		}
		if cp.LastTest == nil || len(cp.LastTest.UnresolvedFailures) != 1 {
			t.Fatalf("expected unresolved failures to shrink to 1, got %+v", cp.LastTest)
		}
		if cp.LastTest.Command != "original beta head" || cp.LastTest.Summary != "original beta summary" {
			t.Fatalf("expected head with matching CheckKey to stay intact, got %+v", cp.LastTest)
		}
	})

	t.Run("advances_head_when_eligible", func(t *testing.T) {
		db, err := Open(pathutil.Abs(filepath.Join(t.TempDir(), "s.db")), CreateIfMissing, ServerProfile)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		sess := identity.SessionID("cross-advance")
		seedSlot(t, db, sess, VerificationSlot{
			Command:            testFailCmd,
			Name:               "alpha",
			CheckKey:           testFailID.CheckKey,
			OK:                 false,
			Outcome:            "fail",
			ExitCode:           &failCode,
			Summary:            "alpha summary",
			FailureExcerpt:     "FAIL alpha",
			SourceID:           "src-alpha",
			UnresolvedCount:    2,
			UnresolvedFailures: makeFailures(),
			At:                 "2026-12-17T00:00:01Z",
		})
		cp, err := db.RecordVerification(sess, Verification{
			Kind:           "build",
			RuleID:         "run_checks",
			Command:        buildCmd,
			CheckKey:       buildID.CheckKey,
			ExitCode:       &zero,
			Passed:         &passedTrue,
			Outcome:        "pass",
			PassedCommands: []BatchCheckItem{{Name: "alpha", Command: testFailCmd}},
			Worktree:       ws,
		})
		if err != nil {
			t.Fatal(err)
		}
		if cp.LastTest == nil || len(cp.LastTest.UnresolvedFailures) != 1 {
			t.Fatalf("expected unresolved failures to shrink to 1, got %+v", cp.LastTest)
		}
		if cp.LastTest.Command != testKeepCmd || cp.LastTest.CheckKey != testKeepID.CheckKey || cp.LastTest.Name != "beta" || cp.LastTest.FailureExcerpt != "FAIL beta" || cp.LastTest.Summary != "beta summary" || cp.LastTest.SourceID != "src-beta" || cp.LastTest.At != "2026-12-17T00:00:02Z" {
			t.Fatalf("expected head to advance to remaining beta failure, got %+v", cp.LastTest)
		}
	})

	t.Run("outcome_timeout_blocks_full_clear", func(t *testing.T) {
		db, err := Open(pathutil.Abs(filepath.Join(t.TempDir(), "s.db")), CreateIfMissing, ServerProfile)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		sess := identity.SessionID("cross-full-clear-timeout")
		headCmd := "go test ./pkg/timeout-only"
		seedSlot(t, db, sess, VerificationSlot{
			Command:            headCmd,
			Name:               "head-timeout-outcome",
			CheckKey:           "head:timeout-outcome",
			OK:                 false,
			Outcome:            "timeout",
			TimedOut:           false,
			ExitCode:           &failCode,
			Summary:            "timeout outcome summary",
			UnresolvedCount:    1,
			UnresolvedFailures: makeFailures()[:1],
			At:                 "2026-12-17T00:00:10Z",
		})
		cp, err := db.RecordVerification(sess, Verification{
			Kind:           "build",
			RuleID:         "run_checks",
			Command:        buildCmd,
			CheckKey:       buildID.CheckKey,
			ExitCode:       &zero,
			Passed:         &passedTrue,
			Outcome:        "pass",
			PassedCommands: []BatchCheckItem{{Name: "alpha", Command: testFailCmd}},
			Worktree:       ws,
		})
		if err != nil {
			t.Fatal(err)
		}
		if cp.LastTest == nil || len(cp.LastTest.UnresolvedFailures) != 0 || cp.LastTest.UnresolvedCount != 0 {
			t.Fatalf("expected unresolved failures to clear to 0, got %+v", cp.LastTest)
		}
		if cp.LastTest.OK || cp.LastTest.Outcome != "timeout" || cp.LastTest.Command != headCmd || cp.LastTest.CheckKey != "head:timeout-outcome" {
			t.Fatalf("expected outcome=timeout slot to block full clear to pass, got %+v", cp.LastTest)
		}
		if cp.LastTest.PreviousFailure != nil {
			t.Fatalf("expected timeout full clear to clear PreviousFailure, got %+v", cp.LastTest.PreviousFailure)
		}
	})

	t.Run("missing_details_blocks_full_clear", func(t *testing.T) {
		db, err := Open(pathutil.Abs(filepath.Join(t.TempDir(), "s.db")), CreateIfMissing, ServerProfile)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		sess := identity.SessionID("cross-full-clear-missing")
		seedSlot(t, db, sess, VerificationSlot{
			Command:            "run_checks",
			Name:               "head-missing",
			CheckKey:           "head:missing",
			OK:                 false,
			Outcome:            "fail",
			MissingDetails:     true,
			ExitCode:           &failCode,
			Summary:            "missing summary",
			UnresolvedCount:    1,
			UnresolvedFailures: makeFailures()[:1],
			At:                 "2026-12-17T00:00:10Z",
		})
		cp, err := db.RecordVerification(sess, Verification{
			Kind:           "build",
			RuleID:         "run_checks",
			Command:        buildCmd,
			CheckKey:       buildID.CheckKey,
			ExitCode:       &zero,
			Passed:         &passedTrue,
			Outcome:        "pass",
			PassedCommands: []BatchCheckItem{{Name: "alpha", Command: testFailCmd}},
			Worktree:       ws,
		})
		if err != nil {
			t.Fatal(err)
		}
		if cp.LastTest.OK || cp.LastTest.Outcome == "pass" {
			t.Fatalf("MissingDetails slot must not flip to pass on cross-slot full clear: %+v", cp.LastTest)
		}
	})

	t.Run("head_advance_clears_stale_batch_metadata", func(t *testing.T) {
		db, err := Open(pathutil.Abs(filepath.Join(t.TempDir(), "s.db")), CreateIfMissing, ServerProfile)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		sess := identity.SessionID("cross-head-batch-meta")
		if _, err := db.RecordVerification(sess, Verification{
			Kind:            "test",
			RuleID:          "run_checks",
			Command:         testFailCmd,
			ExitCode:        &failCode,
			Passed:          &passedFalse,
			Outcome:         "fail",
			BatchTotalCount: 2,
			BatchCommands:   []BatchCheckItem{{Name: "alpha", Command: testFailCmd}, {Name: "beta", Command: testKeepCmd}},
			FailedCommands: []BatchCheckItem{
				{Name: "alpha", Command: testFailCmd, ExitCode: &failCode, FailureExcerpt: "FAIL alpha"},
				{Name: "beta", Command: testKeepCmd, ExitCode: &failCode, FailureExcerpt: "FAIL beta"},
			},
			Worktree: ws,
		}); err != nil {
			t.Fatal(err)
		}
		cp, err := db.RecordVerification(sess, Verification{
			Kind:           "build",
			RuleID:         "run_checks",
			Command:        buildCmd,
			ExitCode:       &zero,
			Passed:         &passedTrue,
			Outcome:        "pass",
			PassedCommands: []BatchCheckItem{{Name: "b", Command: buildCmd}, {Name: "alpha", Command: testFailCmd}},
			Worktree:       ws,
		})
		if err != nil {
			t.Fatal(err)
		}
		if cp.LastTest.BatchTotalCount != 0 || len(cp.LastTest.BatchKeys) > 0 || len(cp.LastTest.BatchCommands) > 0 {
			t.Fatalf("head advance left stale batch metadata: total=%d keys=%v cmds=%v",
				cp.LastTest.BatchTotalCount, cp.LastTest.BatchKeys, cp.LastTest.BatchCommands)
		}
	})

	t.Run("long_command_over_140_bytes_resolved_by_broad_pass", func(t *testing.T) {
		db, err := Open(pathutil.Abs(filepath.Join(t.TempDir(), "s.db")), CreateIfMissing, ServerProfile)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		sess := identity.SessionID("long-cmd-140")
		longCmd := "go test ./pkg/" + strings.Repeat("a", 160)
		if _, err := db.RecordVerification(sess, Verification{
			Kind:           "test",
			RuleID:         "run_checks",
			Command:        longCmd,
			ExitCode:       &failCode,
			Passed:         &passedFalse,
			Outcome:        "fail",
			FailureExcerpt: "FAIL long",
			Worktree:       ws,
		}); err != nil {
			t.Fatal(err)
		}
		cp, err := db.RecordVerification(sess, Verification{
			Kind:     "test",
			RuleID:   "test-runner",
			Command:  "go test ./...",
			ExitCode: &zero,
			Passed:   &passedTrue,
			Outcome:  "pass",
			Worktree: ws,
		})
		if err != nil {
			t.Fatal(err)
		}
		if cp.LastTest.UnresolvedCount != 0 {
			t.Fatalf("broad pass failed to resolve >140B failed command: unresolved=%d slot=%+v", cp.LastTest.UnresolvedCount, cp.LastTest)
		}
	})

	_ = passedFalse
}
