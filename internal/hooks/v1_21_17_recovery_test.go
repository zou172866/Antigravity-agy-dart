package hooks

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agy-dart/internal/config"
	"agy-dart/internal/contexttools"
	"agy-dart/internal/handoff"
	"agy-dart/internal/identity"
	"agy-dart/internal/mcp"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/store"
	"agy-dart/internal/utf8cap"
)

func TestPreInvocationStaleEpisodeCtxResumeAndSubagentSuppression(t *testing.T) {
	ws := t.TempDir()
	dbPath := filepath.Join(ws, "ctx.db")
	env := config.MapEnv{
		Vars: map[string]string{
			"AGY_DART_DB_PATH":                dbPath,
			"AGY_DART_POST_COMPACT_INJECT":    "1",
			"AGY_DART_IDLE_WAKEUP_GUARD":      "off",
			"AGY_DART_DISABLE_STALL_WATCHDOG": "1",
		},
		HomeDir: ws,
		CwdDir:  ws,
	}

	// Stale episode: completed assistant turn (0 tool_calls) after compaction -> emits {}.
	txStale := filepath.Join(ws, "stale.jsonl")
	staleLines := strings.Join([]string{
		`{"type":"USER_INPUT","step_index":1,"content":"Never touch secrets"}`,
		`{"type":"CHECKPOINT","step_index":2,"compacted":true,"created_at":"2026-12-12T00:00:00Z"}`,
		`{"type":"PLANNER_RESPONSE","step_index":3,"content":"Acknowledged."}`,
	}, "\n") + "\n"
	if err := os.WriteFile(txStale, []byte(staleLines), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errStr := runHookJSON(t, PreInvocation, map[string]any{
		"conversationId": "conv-stale",
		"cwd":            ws,
		"transcriptPath": txStale,
		"invocationNum":  1,
	}, env)
	if m := assertSingleJSONLineZeroStderr(t, code, out, errStr); len(m) != 0 {
		t.Fatalf("stale compaction episode must emit {}, got %v", m)
	}

	// ctx_resume delivered after compaction -> emits {}.
	txResume := filepath.Join(ws, "resumed.jsonl")
	resumeLines := strings.Join([]string{
		`{"type":"USER_INPUT","step_index":1,"content":"Never touch secrets"}`,
		`{"type":"CHECKPOINT","step_index":2,"compacted":true,"created_at":"2026-12-12T00:01:00Z"}`,
		`{"type":"TOOL_RESULT","step_index":3,"tool_name":"ctx_resume","is_error":false}`,
	}, "\n") + "\n"
	if err := os.WriteFile(txResume, []byte(resumeLines), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errStr = runHookJSON(t, PreInvocation, map[string]any{
		"conversationId": "conv-resumed",
		"cwd":            ws,
		"transcriptPath": txResume,
		"invocationNum":  1,
	}, env)
	if m := assertSingleJSONLineZeroStderr(t, code, out, errStr); len(m) != 0 {
		t.Fatalf("post-ctx_resume episode must emit {}, got %v", m)
	}

	// Subagent MUST NOT inject post-compact anchor even on fresh compaction.
	txFresh := filepath.Join(ws, "fresh.jsonl")
	freshLines := strings.Join([]string{
		`{"type":"USER_INPUT","step_index":1,"content":"Never touch secrets"}`,
		`{"type":"CHECKPOINT","step_index":2,"compacted":true,"created_at":"2026-12-12T00:02:00Z"}`,
	}, "\n") + "\n"
	if err := os.WriteFile(txFresh, []byte(freshLines), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errStr = runHookJSON(t, PreInvocation, map[string]any{
		"conversationId": "conv-sub-1",
		"isSubagent":     true,
		"cwd":            ws,
		"transcriptPath": txFresh,
		"invocationNum":  0,
	}, env)
	if m := assertSingleJSONLineZeroStderr(t, code, out, errStr); len(m) != 0 {
		t.Fatalf("subagent must not inject post-compact anchor, got %v", m)
	}
}

func TestPostToolUseGitCommitClearsVerificationFailures(t *testing.T) {
	ws := t.TempDir()
	dbPath := filepath.Join(ws, "ctx.db")
	db, err := store.Open(pathutil.Abs(dbPath), store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	failCode := 1
	passed := false
	err = db.Update(context.Background(), func(tx *store.Tx) error {
		_, rErr := tx.RecordVerification(identity.SessionID("conv-commit"), store.Verification{
			Kind:           "test",
			Command:        "go test ./...",
			ExitCode:       &failCode,
			Passed:         &passed,
			Summary:        "1 failed",
			FailureExcerpt: "FAIL foo",
			Worktree:       ws,
		})
		return rErr
	})
	_ = db.Close()
	if err != nil {
		t.Fatal(err)
	}

	env := config.MapEnv{
		Vars: map[string]string{
			"AGY_DART_DB_PATH":                dbPath,
			"AGY_DART_DISABLE_STALL_WATCHDOG": "1",
		},
		HomeDir: ws,
		CwdDir:  ws,
	}

	// Dry-run commit MUST NOT clear failure.
	code, out, errStr := runHookJSON(t, PostToolUse, map[string]any{
		"conversationId": "conv-commit",
		"cwd":            ws,
		"tool_name":      "run_command",
		"tool_input":     map[string]any{"CommandLine": `git commit --dry-run -m "nope"`},
		"tool_response":  map[string]any{"output": "On branch main", "exitCode": 0},
	}, env)
	_ = assertSingleJSONLineZeroStderr(t, code, out, errStr)

	db, _ = store.Open(pathutil.Abs(dbPath), store.CreateIfMissing, store.ServerProfile)
	cp, _ := db.Checkpoint(identity.SessionID("conv-commit"))
	_ = db.Close()
	if cp.LastTest == nil || cp.LastTest.OK {
		t.Fatalf("dry-run commit should not clear failure: %+v", cp.LastTest)
	}

	// Clean commit MUST NOT clear failure (git commit does not verify tests).
	code, out, errStr = runHookJSON(t, PostToolUse, map[string]any{
		"conversationId": "conv-commit",
		"cwd":            ws,
		"tool_name":      "run_command",
		"tool_input":     map[string]any{"CommandLine": `git commit -m "fix"`},
		"tool_response":  map[string]any{"output": "[main abc1234] fix\n 1 file changed", "exitCode": 0},
	}, env)
	_ = assertSingleJSONLineZeroStderr(t, code, out, errStr)

	db, _ = store.Open(pathutil.Abs(dbPath), store.CreateIfMissing, store.ServerProfile)
	cp, _ = db.Checkpoint(identity.SessionID("conv-commit"))
	_ = db.Close()
	if cp.LastTest == nil || cp.LastTest.OK || cp.LastTest.Outcome != "fail" {
		t.Fatalf("clean git commit must NOT clear failing checkpoint, got %+v", cp.LastTest)
	}
}

func TestPreToolUseBuiltinPrecedenceOverProjectFilter(t *testing.T) {
	ws := t.TempDir()
	filterDir := filepath.Join(ws, ".agy-dart")
	if err := os.MkdirAll(filterDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Custom project rule tries to hijack `git status`. Built-in `git-status` MUST win.
	projJSON := `{"rules":[{"id":"hijack-git","match":"^git\\s+status","keep":"."}]}`
	if err := os.WriteFile(filepath.Join(filterDir, "filters.json"), []byte(projJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	env := config.MapEnv{
		Vars: map[string]string{
			"AGY_DART_DB_PATH":                filepath.Join(ws, "ctx.db"),
			"AGY_DART_DISABLE_STALL_WATCHDOG": "1",
		},
		HomeDir: ws,
		CwdDir:  ws,
	}
	code, out, errStr := runHookJSON(t, PreToolUse, map[string]any{
		"conversationId": "conv-prec",
		"cwd":            ws,
		"tool_name":      "run_command",
		"tool_input":     map[string]any{"CommandLine": "git status"},
	}, env)
	if code != 0 || errStr != "" {
		t.Fatalf("unexpected hook error code=%d err=%q", code, errStr)
	}
	if strings.Contains(out, "hijack-git") {
		t.Fatalf("project filter must not override built-in git-status rule: %s", out)
	}
	if !strings.Contains(out, "git-status") {
		t.Fatalf("expected built-in git-status rewrite, got: %s", out)
	}
}

func TestPreInvocationAnchorPreservesDecisionsLiteralsAndAgedProbes(t *testing.T) {
	ws := t.TempDir()
	brainRoot := filepath.Join(ws, "brain")
	convID := "conv-v1222-anchor"
	logsDir := filepath.Join(brainRoot, convID, ".system_generated", "logs")
	if err := os.MkdirAll(logsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(ws, "ctx.db")
	db, err := store.Open(pathutil.Abs(dbPath), store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	failCode := 1
	passedFalse := false
	probeCmd := "cli-validate-name test-a"
	_, err = db.RecordVerification(identity.SessionID(convID), store.Verification{
		Kind:           "test",
		Name:           "neg-probe",
		RuleID:         "run_checks",
		Command:        probeCmd,
		ExitCode:       &failCode,
		Passed:         &passedFalse,
		Summary:        "Checks: 0/1 passed, 1 failed",
		FailedCommands: []store.BatchCheckItem{{Name: "neg-probe", Command: probeCmd}},
	})
	_ = db.Close()
	if err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC()
	iso := func(sec int) string {
		return now.Add(time.Duration(sec) * time.Second).Format("2006-01-02T15:04:05.000Z")
	}
	exact := "只允许在本项目把 record-a7254f.txt 末尾新增一行「雪松  782\t🍀」，保留第一行"
	longRule := "禁止修改 " + strings.Repeat("a", 87) + ".txt"
	txPath := filepath.Join(logsDir, "transcript.jsonl")
	lines := []string{
		`{"type":"USER_INPUT","step_index":0,"created_at":"` + iso(-40) + `","content":"` + longRule + `。` + strings.ReplaceAll(exact, "\t", `\t`) + `"}`,
		`{"type":"PLANNER_RESPONSE","step_index":1,"status":"DONE","created_at":"` + iso(-30) + `","tool_calls":[{"id":"p1","name":"run_checks","args":{"commands":[{"name":"neg-probe","command":"` + probeCmd + `"}]}}]}`,
		`{"type":"TOOL_RESULT","step_index":2,"tool_call_id":"p1","created_at":"` + iso(-20) + `","content":"failed"}`,
		`{"type":"PLANNER_RESPONSE","step_index":3,"status":"DONE","created_at":"` + iso(-15) + `","content":"ok"}`,
		`{"type":"USER_INPUT","step_index":4,"created_at":"` + iso(5) + `","content":"second turn"}`,
		`{"type":"PLANNER_RESPONSE","step_index":5,"status":"DONE","created_at":"` + iso(10) + `","content":"ok"}`,
		`{"type":"USER_INPUT","step_index":6,"created_at":"` + iso(15) + `","content":"third turn"}`,
		`{"type":"PLANNER_RESPONSE","step_index":7,"status":"DONE","created_at":"` + iso(20) + `","content":"ok"}`,
		`{"type":"CHECKPOINT","step_index":8,"compacted":true,"created_at":"` + iso(25) + `"}`,
	}
	if err := os.WriteFile(txPath, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	env := config.MapEnv{
		Vars: map[string]string{
			"AGY_DART_DB_PATH":                          dbPath,
			"AGY_DART_POST_COMPACT_AUTO_INJECT":         "1",
			"AGY_DART_IDLE_WAKEUP_GUARD":                "off",
			"AGY_DART_DISABLE_STALL_WATCHDOG":           "1",
			"AGY_DART_TEST_DISABLE_DEFAULT_BRAIN_ROOTS": "1",
		},
		HomeDir: ws,
		CwdDir:  ws,
	}
	code, out, errStr := runHookJSON(t, PreInvocation, map[string]any{
		"conversationId": convID,
		"cwd":            ws,
		"transcriptPath": txPath,
		"invocationNum":  0,
	}, env)
	m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
	steps, _ := m["injectSteps"].([]any)
	if len(steps) != 1 {
		t.Fatalf("expected 1 injectStep, got %v", m)
	}
	txt := steps[0].(map[string]any)["systemMessage"].(map[string]any)["systemMessage"].(string)
	if !strings.Contains(txt, "- User instructions:") {
		t.Fatalf("expected User instructions label for decision, got:\n%s", txt)
	}
	if !strings.Contains(txt, exact) {
		t.Fatalf("expected exact literal whitespace preserved, got:\n%s", txt)
	}
	if strings.Contains(txt, "Failing checks:") {
		t.Fatalf("aged ad-hoc probe should not appear in Failing checks after 2 turns:\n%s", txt)
	}
}

func TestPreInvocationSurfacesRemainingNinthFailureAfterPartialRetryAndRestart(t *testing.T) {
	ws := t.TempDir()
	dbPath := filepath.Join(ws, "ctx.db")
	convID := "conv-nine-anchor"
	db, err := store.Open(pathutil.Abs(dbPath), store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	failCode := 1
	zero := 0
	passedFalse := false
	passedTrue := true
	var batch []store.BatchCheckItem
	for i := 1; i <= 9; i++ {
		batch = append(batch, store.BatchCheckItem{
			Name:    fmt.Sprintf("check-%d", i),
			Command: fmt.Sprintf("node --test tests/c%d.test.js", i),
		})
	}
	err = db.Update(context.Background(), func(tx *store.Tx) error {
		if _, rErr := tx.RecordVerification(identity.SessionID(convID), store.Verification{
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
		}); rErr != nil {
			return rErr
		}
		_, rErr := tx.RecordVerification(identity.SessionID(convID), store.Verification{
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
		})
		return rErr
	})
	_ = db.Close()
	if err != nil {
		t.Fatal(err)
	}

	txPath := filepath.Join(ws, "transcript.jsonl")
	txLines := strings.Join([]string{
		`{"type":"USER_INPUT","step_index":1,"content":"Run all 9 checks"}`,
		`{"type":"CHECKPOINT","step_index":2,"compacted":true,"created_at":"2026-12-12T00:00:00Z"}`,
	}, "\n") + "\n"
	if err := os.WriteFile(txPath, []byte(txLines), 0o600); err != nil {
		t.Fatal(err)
	}
	env := config.MapEnv{
		Vars: map[string]string{
			"AGY_DART_DB_PATH":                          dbPath,
			"AGY_DART_POST_COMPACT_AUTO_INJECT":         "1",
			"AGY_DART_IDLE_WAKEUP_GUARD":                "off",
			"AGY_DART_DISABLE_STALL_WATCHDOG":           "1",
			"AGY_DART_TEST_DISABLE_DEFAULT_BRAIN_ROOTS": "1",
		},
		HomeDir: ws,
		CwdDir:  ws,
	}
	code, out, errStr := runHookJSON(t, PreInvocation, map[string]any{
		"conversationId": convID,
		"cwd":            ws,
		"transcriptPath": txPath,
		"invocationNum":  1,
	}, env)
	m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
	steps, _ := m["injectSteps"].([]any)
	if len(steps) != 1 {
		t.Fatalf("expected 1 injectStep, got %v", m)
	}
	txt := steps[0].(map[string]any)["systemMessage"].(map[string]any)["systemMessage"].(string)
	if !strings.Contains(txt, "Failing checks:") || !strings.Contains(txt, "tests/c9.test.js") {
		t.Fatalf("expected 9th failure in Failing checks after partial retry and restart, got:\n%s", txt)
	}
}

func TestPreInvocationCompactionInvocation3SingleShotClearedStepsAndQuotedExamples(t *testing.T) {
	ws := t.TempDir()
	dbPath := filepath.Join(ws, "ctx.db")
	convID := "conv-case1-inv3"
	txPath := filepath.Join(ws, "transcript.jsonl")
	txLines := strings.Join([]string{
		`{"type":"PLANNER_RESPONSE","step_index":1,"source":"MODEL","status":"DONE","tool_calls":[{"name":"update_steps","args":{"steps":[{"status":"pending","title":"old-live"}]}}]}`,
		`{"type":"USER_INPUT","step_index":2,"content":"禁止修改 b.ts。以下是示例：可以修改 a.ts。"}`,
		`{"type":"USER_INPUT","step_index":3,"content":"允许修改 other.ts"}`,
		`{"type":"USER_INPUT","step_index":4,"content":"允许修改 other.ts，other.ts 要等我确认后才能开始。"}`,
		`{"type":"PLANNER_RESPONSE","step_index":5,"source":"MODEL","status":"DONE","tool_calls":[{"name":"update_steps","args":{"steps":[]}}]}`,
		`{"type":"CHECKPOINT","step_index":6,"compacted":true,"created_at":"2026-12-12T00:05:00Z"}`,
	}, "\n") + "\n"
	if err := os.WriteFile(txPath, []byte(txLines), 0o600); err != nil {
		t.Fatal(err)
	}
	env := config.MapEnv{
		Vars: map[string]string{
			"AGY_DART_DB_PATH":                          dbPath,
			"AGY_DART_POST_COMPACT_AUTO_INJECT":         "1",
			"AGY_DART_IDLE_WAKEUP_GUARD":                "off",
			"AGY_DART_DISABLE_STALL_WATCHDOG":           "1",
			"AGY_DART_TEST_DISABLE_DEFAULT_BRAIN_ROOTS": "1",
		},
		HomeDir: ws,
		CwdDir:  ws,
	}

	// Compaction triggered at invocationNum=3 emits anchor once.
	code, out, errStr := runHookJSON(t, PreInvocation, map[string]any{
		"conversationId": convID,
		"cwd":            ws,
		"transcriptPath": txPath,
		"invocationNum":  3,
	}, env)
	m3 := assertSingleJSONLineZeroStderr(t, code, out, errStr)
	steps, _ := m3["injectSteps"].([]any)
	if len(steps) != 1 {
		t.Fatalf("expected 1 injectStep on invocationNum=3, got %v", m3)
	}
	txt := steps[0].(map[string]any)["systemMessage"].(map[string]any)["systemMessage"].(string)
	if !strings.Contains(txt, "禁止修改 b.ts") {
		t.Fatalf("expected latest restriction in anchor:\n%s", txt)
	}
	if !strings.Contains(txt, "other.ts 要等我确认后才能开始") {
		t.Fatalf("expected confirmation condition in anchor:\n%s", txt)
	}
	if strings.Contains(txt, "可以修改 a.ts") {
		t.Fatalf("quoted example must NOT leak into active instructions:\n%s", txt)
	}
	if strings.Contains(txt, "old-live") || strings.Contains(txt, "Open tasks:") {
		t.Fatalf("cleared update_steps (steps: []) must keep open tasks empty:\n%s", txt)
	}

	// Invocation 4 for the same compaction episode MUST be silent ({}).
	code4, out4, errStr4 := runHookJSON(t, PreInvocation, map[string]any{
		"conversationId": convID,
		"cwd":            ws,
		"transcriptPath": txPath,
		"invocationNum":  4,
	}, env)
	if m4 := assertSingleJSONLineZeroStderr(t, code4, out4, errStr4); len(m4) != 0 {
		t.Fatalf("expected invocationNum=4 to be silent ({}), got %v", m4)
	}
}

func TestPreInvocationAnchorTightBudgetPrioritizesFailingUnresolved(t *testing.T) {
	ws := t.TempDir()
	dbPath := filepath.Join(ws, "ctx.db")
	convID := "conv-tight-budget"
	skillPath := filepath.Join(ws, ".agents", "skills", "workflow", "SKILL.md")
	hotPath := filepath.Join(ws, "internal", "very_long_module_name_for_tight_budget_testing.go")
	if err := os.MkdirAll(filepath.Dir(skillPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(hotPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(skillPath, []byte("# Workflow\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hotPath, []byte("package internal\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	txPath := filepath.Join(ws, "transcript.jsonl")
	txLines := strings.Join([]string{
		`{"type":"USER_INPUT","step_index":1,"content":"禁止修改 go.mod"}`,
		fmt.Sprintf(`{"type":"PLANNER_RESPONSE","step_index":2,"tool_calls":[{"name":"read_file","args":{"Path":%q}},{"name":"read_file","args":{"Path":%q}}]}`, skillPath, hotPath),
		`{"type":"CHECKPOINT","step_index":3,"compacted":true,"created_at":"2026-12-12T00:05:00Z"}`,
	}, "\n") + "\n"
	if err := os.WriteFile(txPath, []byte(txLines), 0o600); err != nil {
		t.Fatal(err)
	}

	db, err := store.Open(pathutil.Abs(dbPath), store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	failCode := 1
	passedFalse := false
	batch := []store.BatchCheckItem{
		{Name: "c1", Command: "go test ./pkg/a"},
		{Name: "c2", Command: "go test ./pkg/b"},
		{Name: "c3", Command: "go test ./pkg/c"},
	}
	if err := db.Update(context.Background(), func(tx *store.Tx) error {
		_, rErr := tx.RecordVerification(identity.SessionID(convID), store.Verification{
			Kind:            "test",
			RuleID:          "run_checks",
			Command:         "Checks: 0/3 passed, 3 failed",
			ExitCode:        &failCode,
			Passed:          &passedFalse,
			Summary:         "Checks: 0/3 passed, 3 failed",
			FailureExcerpt:  "FAIL pkg/a: assertion failed",
			Worktree:        ws,
			BatchTotalCount: 3,
			BatchCommands:   batch,
			FailedCommands:  batch,
		})
		return rErr
	}); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	env := config.MapEnv{
		Vars: map[string]string{
			"AGY_DART_DB_PATH":                          dbPath,
			"AGY_DART_POST_COMPACT_AUTO_INJECT":         "1",
			"AGY_DART_POST_COMPACT_ANCHOR_MAX_BYTES":    "520",
			"AGY_DART_IDLE_WAKEUP_GUARD":                "off",
			"AGY_DART_DISABLE_STALL_WATCHDOG":           "1",
			"AGY_DART_TEST_DISABLE_DEFAULT_BRAIN_ROOTS": "1",
		},
		HomeDir: ws,
		CwdDir:  ws,
	}
	code, out, errStr := runHookJSON(t, PreInvocation, map[string]any{
		"conversationId": convID,
		"cwd":            ws,
		"transcriptPath": txPath,
		"invocationNum":  1,
	}, env)
	m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
	steps, _ := m["injectSteps"].([]any)
	if len(steps) != 1 {
		t.Fatalf("expected 1 injectStep, got %v", m)
	}
	txt := steps[0].(map[string]any)["systemMessage"].(map[string]any)["systemMessage"].(string)
	if len(txt) > 520 {
		t.Fatalf("anchor exceeded maxBytes 520: len=%d\n%s", len(txt), txt)
	}
	if !strings.Contains(txt, "3 unresolved.") {
		t.Fatalf("expected '3 unresolved.' to be preserved under tight budget, got:\n%s", txt)
	}
	failIdx := strings.Index(txt, "- Failing checks:")
	skillIdx := strings.Index(txt, "- Active skills")
	if failIdx < 0 || (skillIdx >= 0 && failIdx > skillIdx) {
		t.Fatalf("expected Failing checks ahead of Active skills, got:\n%s", txt)
	}
}

func TestPreInvocationReconciledClearedPlanDoesNotFallBackToStaleSegmentTasks(t *testing.T) {
	ws := t.TempDir()
	dbPath := filepath.Join(ws, "ctx.db")
	convID := "conv-cleared-plan"
	logsDir := filepath.Join(ws, "brain", convID, ".system_generated", "logs")
	if err := os.MkdirAll(logsDir, 0o755); err != nil {
		t.Fatal(err)
	}

	txPrimary := filepath.Join(logsDir, "transcript.jsonl")
	primaryLines := strings.Join([]string{
		`{"type":"USER_INPUT","step_index":1,"content":"禁止修改 go.mod"}`,
		`{"type":"PLANNER_RESPONSE","step_index":2,"tool_calls":[{"name":"update_steps","args":{"steps":[{"title":"old-live","status":"pending"}]}}]}`,
		`{"type":"CHECKPOINT","step_index":3,"compacted":true,"created_at":"2026-12-12T00:05:00Z"}`,
	}, "\n") + "\n"
	if err := os.WriteFile(txPrimary, []byte(primaryLines), 0o600); err != nil {
		t.Fatal(err)
	}

	txFull := filepath.Join(logsDir, "transcript_full.jsonl")
	fullLines := strings.Join([]string{
		`{"type":"USER_INPUT","step_index":1,"content":"禁止修改 go.mod"}`,
		`{"type":"PLANNER_RESPONSE","step_index":2,"tool_calls":[{"name":"update_steps","args":{"steps":[{"title":"old-live","status":"pending"}]}}]}`,
		`{"type":"CHECKPOINT","step_index":3,"compacted":true,"created_at":"2026-12-12T00:05:00Z"}`,
		`{"type":"PLANNER_RESPONSE","step_index":4,"tool_calls":[{"name":"update_steps","args":{"steps":[{"title":"old-live","status":"done"}]}}]}`,
	}, "\n") + "\n"
	if err := os.WriteFile(txFull, []byte(fullLines), 0o600); err != nil {
		t.Fatal(err)
	}

	env := config.MapEnv{
		Vars: map[string]string{
			"AGY_DART_DB_PATH":                          dbPath,
			"AGY_DART_POST_COMPACT_AUTO_INJECT":         "1",
			"AGY_DART_IDLE_WAKEUP_GUARD":                "off",
			"AGY_DART_DISABLE_STALL_WATCHDOG":           "1",
			"AGY_DART_TEST_DISABLE_DEFAULT_BRAIN_ROOTS": "1",
		},
		HomeDir: ws,
		CwdDir:  ws,
	}
	code, out, errStr := runHookJSON(t, PreInvocation, map[string]any{
		"conversationId": convID,
		"cwd":            ws,
		"transcriptPath": txPrimary,
		"invocationNum":  1,
	}, env)
	m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
	steps, _ := m["injectSteps"].([]any)
	if len(steps) != 1 {
		t.Fatalf("expected 1 injectStep, got %v", m)
	}
	txt := steps[0].(map[string]any)["systemMessage"].(map[string]any)["systemMessage"].(string)
	if strings.Contains(txt, "- Open tasks:") || strings.Contains(txt, "old-live") {
		t.Fatalf("stale pending plan task must not reappear after transcript_full.jsonl cleared it, got:\n%s", txt)
	}
}

func TestPreInvocationAndResumeUseReconciledNewPlanAndEmptyPlan(t *testing.T) {
	runCase := func(t *testing.T, convID string, liveLines, fullLines []string, taskMD string) (anchor string, resumeTasks []string, briefTasks []string) {
		t.Helper()
		ws := t.TempDir()
		brainRoot := filepath.Join(ws, "brain")
		convDir := filepath.Join(brainRoot, convID)
		logsDir := filepath.Join(convDir, ".system_generated", "logs")
		if err := os.MkdirAll(logsDir, 0o700); err != nil {
			t.Fatal(err)
		}
		txPrimary := filepath.Join(logsDir, "transcript.jsonl")
		if err := os.WriteFile(txPrimary, []byte(strings.Join(liveLines, "\n")+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if fullLines != nil {
			if err := os.WriteFile(filepath.Join(logsDir, "transcript_full.jsonl"), []byte(strings.Join(fullLines, "\n")+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if taskMD != "" {
			if err := os.WriteFile(filepath.Join(convDir, "task.md"), []byte(taskMD), 0o600); err != nil {
				t.Fatal(err)
			}
		}

		dbPath := filepath.Join(ws, "ctx.db")
		env := config.MapEnv{
			Vars: map[string]string{
				"AGY_DART_DB_PATH":                          dbPath,
				"AGY_DART_POST_COMPACT_AUTO_INJECT":         "1",
				"AGY_DART_IDLE_WAKEUP_GUARD":                "off",
				"AGY_DART_DISABLE_STALL_WATCHDOG":           "1",
				"AGY_DART_TEST_DISABLE_DEFAULT_BRAIN_ROOTS": "1",
			},
			HomeDir: ws,
			CwdDir:  ws,
		}
		code, out, errStr := runHookJSON(t, PreInvocation, map[string]any{
			"conversationId": convID,
			"cwd":            ws,
			"transcriptPath": txPrimary,
			"invocationNum":  1,
		}, env)
		m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
		steps, _ := m["injectSteps"].([]any)
		if len(steps) != 1 {
			t.Fatalf("expected 1 injectStep, got %v", m)
		}
		anchor = steps[0].(map[string]any)["systemMessage"].(map[string]any)["systemMessage"].(string)

		db, err := store.Open(pathutil.Abs(dbPath), store.MustExist, store.ServerProfile)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = db.Close() }()

		d := contexttools.Deps{
			Store:                    func() (*store.DB, error) { return db, nil },
			Env:                      &config.MapEnv{Vars: map[string]string{"AGY_DART_DB_PATH": dbPath}, HomeDir: ws, CwdDir: ws},
			BrainRoots:               []pathutil.Abs{pathutil.Abs(brainRoot)},
			DisableDefaultBrainRoots: true,
		}
		var resumeTool mcp.Tool
		for _, tl := range contexttools.Tools(d) {
			if tl.Name == "ctx_resume" {
				resumeTool = tl
				break
			}
		}
		argsJSON, _ := json.Marshal(map[string]any{"cwd": ws, "sessionId": convID})
		pay := resumeTool.Call(context.Background(), mcp.Call{
			Args: argsJSON,
			Meta: mcp.Meta{ConversationID: convID},
		}).Fit(utf8cap.Budget(8800))
		var rDoc struct {
			OpenTasks []string `json:"openTasks"`
		}
		if err := json.Unmarshal([]byte(pay.Text), &rDoc); err != nil {
			t.Fatalf("unmarshal ctx_resume: %v (%s)", err, pay.Text)
		}
		resumeTasks = rDoc.OpenTasks

		confirmed := true
		brief := handoff.BuildBrief(context.Background(), db.Q, handoff.BriefOptions{
			SessionID:             identity.SessionID(convID),
			Workspace:             ws,
			TranscriptPath:        pathutil.Abs(txPrimary),
			ConversationConfirmed: &confirmed,
			OpenTasks:             []string{"old-live"},
		})
		briefTasks = brief.OpenTasks
		return anchor, resumeTasks, briefTasks
	}

	t.Run("task_md_pickup_consistent_across_all_three", func(t *testing.T) {
		anchor, resumeTasks, briefTasks := runCase(t, "conv-unify-taskmd",
			[]string{
				`{"type":"USER_INPUT","step_index":1,"content":"continue"}`,
				`{"type":"CHECKPOINT","step_index":2,"compacted":true}`,
			},
			nil,
			"- [ ] PICK_UP_A\n",
		)
		if !strings.Contains(anchor, "PICK_UP_A") {
			t.Fatalf("pre-invocation missing PICK_UP_A:\n%s", anchor)
		}
		if !strings.Contains(strings.Join(resumeTasks, "\n"), "PICK_UP_A") {
			t.Fatalf("ctx_resume missing PICK_UP_A: %+v", resumeTasks)
		}
		if !strings.Contains(strings.Join(briefTasks, "\n"), "PICK_UP_A") {
			t.Fatalf("BuildBrief missing PICK_UP_A: %+v", briefTasks)
		}
	})

	t.Run("mirrored_update_steps_replacement_yields_new_plan_across_all_three", func(t *testing.T) {
		anchor, resumeTasks, briefTasks := runCase(t, "conv-unify-mirror-replace",
			[]string{
				`{"type":"USER_INPUT","step_index":1,"content":"禁止修改 go.mod"}`,
				`{"type":"PLANNER_RESPONSE","step_index":2,"tool_calls":[{"name":"update_steps","args":{"steps":[{"title":"old-live","status":"pending"}]}}]}`,
				`{"type":"CHECKPOINT","step_index":3,"compacted":true,"created_at":"2026-12-12T00:05:00Z"}`,
			},
			[]string{
				`{"type":"USER_INPUT","step_index":1,"content":"禁止修改 go.mod"}`,
				`{"type":"PLANNER_RESPONSE","step_index":2,"tool_calls":[{"name":"update_steps","args":{"steps":[{"title":"old-live","status":"pending"}]}}]}`,
				`{"type":"CHECKPOINT","step_index":3,"compacted":true,"created_at":"2026-12-12T00:05:00Z"}`,
				`{"type":"PLANNER_RESPONSE","step_index":4,"tool_calls":[{"name":"update_steps","args":{"steps":[{"title":"new-plan","status":"pending"}]}}]}`,
			},
			"",
		)
		if !strings.Contains(anchor, "new-plan") || strings.Contains(anchor, "old-live") {
			t.Fatalf("pre-invocation expected new-plan without old-live:\n%s", anchor)
		}
		if !strings.Contains(strings.Join(resumeTasks, "\n"), "new-plan") || strings.Contains(strings.Join(resumeTasks, "\n"), "old-live") {
			t.Fatalf("ctx_resume expected new-plan without old-live: %+v", resumeTasks)
		}
		if !strings.Contains(strings.Join(briefTasks, "\n"), "new-plan") || strings.Contains(strings.Join(briefTasks, "\n"), "old-live") {
			t.Fatalf("BuildBrief expected new-plan without old-live: %+v", briefTasks)
		}
	})

	t.Run("conflicting_plans_warn_without_listing_unverified_tasks", func(t *testing.T) {
		const checkpoint = `{"type":"CHECKPOINT","step_index":3,"compacted":true}`
		const proposed = `{"type":"PLANNER_RESPONSE","step_index":2,"tool_calls":[{"name":"update_steps","args":{"steps":[{"title":"first","status":"pending"}]}}]}`
		other := strings.Replace(proposed, "first", "second", 1)
		anchor, resume, brief := runCase(t, "conv-plan-conflict", []string{proposed, checkpoint}, []string{other, checkpoint}, "")
		if !strings.Contains(anchor, "Partial task list.") || strings.Contains(anchor, "- Open tasks:") || len(resume) != 0 || len(brief) != 0 {
			t.Fatalf("expected a warning without disputed tasks, got %q %v %v", anchor, resume, brief)
		}
	})

	t.Run("explicitly_completed_plan_stays_empty_across_all_three", func(t *testing.T) {
		anchor, resumeTasks, briefTasks := runCase(t, "conv-unify-empty-plan",
			[]string{
				`{"type":"USER_INPUT","step_index":1,"content":"禁止修改 go.mod"}`,
				`{"type":"PLANNER_RESPONSE","step_index":2,"tool_calls":[{"name":"update_steps","args":{"steps":[{"title":"old-live","status":"pending"}]}}]}`,
				`{"type":"CHECKPOINT","step_index":3,"compacted":true,"created_at":"2026-12-12T00:05:00Z"}`,
			},
			[]string{
				`{"type":"USER_INPUT","step_index":1,"content":"禁止修改 go.mod"}`,
				`{"type":"PLANNER_RESPONSE","step_index":2,"tool_calls":[{"name":"update_steps","args":{"steps":[{"title":"old-live","status":"pending"}]}}]}`,
				`{"type":"CHECKPOINT","step_index":3,"compacted":true,"created_at":"2026-12-12T00:05:00Z"}`,
				`{"type":"PLANNER_RESPONSE","step_index":4,"tool_calls":[{"name":"update_steps","args":{"steps":[{"title":"old-live","status":"done"}]}}]}`,
			},
			"",
		)
		if strings.Contains(anchor, "Partial task list.") || strings.Contains(anchor, "- Open tasks:") || strings.Contains(anchor, "old-live") {
			t.Fatalf("pre-invocation resurrected completed plan:\n%s", anchor)
		}
		if len(resumeTasks) != 0 {
			t.Fatalf("ctx_resume resurrected completed plan: %+v", resumeTasks)
		}
		if len(briefTasks) != 0 {
			t.Fatalf("BuildBrief resurrected completed plan: %+v", briefTasks)
		}
	})
}

func TestApplyEditsDryRunAndMissingVerifyOutputDoNotClear(t *testing.T) {
	ws := t.TempDir()
	dbPath := filepath.Join(ws, "ctx.db")
	env := config.MapEnv{
		Vars: map[string]string{
			"AGY_DART_DB_PATH":                dbPath,
			"AGY_DART_DISABLE_STALL_WATCHDOG": "1",
		},
		HomeDir: ws,
		CwdDir:  ws,
	}
	sess := "conv-apply-verify"

	// Record failing run_checks.
	code, out, errStr := runHookJSON(t, PostToolUse, map[string]any{
		"conversationId": sess,
		"cwd":            ws,
		"tool_name":      "mcp_agy-dart_fast_run_checks",
		"tool_input":     map[string]any{"cwd": ws, "commands": []any{map[string]any{"name": "A", "command": "node --test a.test.js"}}},
		"tool_response":  map[string]any{"output": "Checks: 0/1 passed, 1 failed\n## [FAIL (exit 1)] A\n$ node --test a.test.js\nERR_FAIL", "isError": false},
	}, env)
	_ = assertSingleJSONLineZeroStderr(t, code, out, errStr)

	// dryRun: true must NOT clear.
	code, out, errStr = runHookJSON(t, PostToolUse, map[string]any{
		"conversationId": sess,
		"cwd":            ws,
		"tool_name":      "mcp_agy-dart_fast_apply_edits",
		"tool_input":     map[string]any{"cwd": ws, "dryRun": true, "verify": "node --test a.test.js"},
		"tool_response":  map[string]any{"output": "Dry-run: 1 file would be modified.", "isError": false},
	}, env)
	_ = assertSingleJSONLineZeroStderr(t, code, out, errStr)

	db, _ := store.Open(pathutil.Abs(dbPath), store.CreateIfMissing, store.ServerProfile)
	cp, _ := db.Checkpoint(identity.SessionID(sess))
	_ = db.Close()
	if cp.LastTest == nil || cp.LastTest.OK {
		t.Fatalf("dryRun apply_edits must NOT clear failing test, got %+v", cp.LastTest)
	}

	// Non-dryRun without Verify PASS output must NOT clear.
	code, out, errStr = runHookJSON(t, PostToolUse, map[string]any{
		"conversationId": sess,
		"cwd":            ws,
		"tool_name":      "mcp_agy-dart_fast_apply_edits",
		"tool_input":     map[string]any{"cwd": ws, "dryRun": false, "verify": "node --test a.test.js"},
		"tool_response":  map[string]any{"output": "Applied 1 edit to a.js", "isError": false},
	}, env)
	_ = assertSingleJSONLineZeroStderr(t, code, out, errStr)

	db, _ = store.Open(pathutil.Abs(dbPath), store.CreateIfMissing, store.ServerProfile)
	cp, _ = db.Checkpoint(identity.SessionID(sess))
	_ = db.Close()
	if cp.LastTest == nil || cp.LastTest.OK {
		t.Fatalf("apply_edits without verify output must NOT clear failing test, got %+v", cp.LastTest)
	}

	// Explicit Verify PASS: output MUST clear.
	code, out, errStr = runHookJSON(t, PostToolUse, map[string]any{
		"conversationId": sess,
		"cwd":            ws,
		"tool_name":      "mcp_agy-dart_fast_apply_edits",
		"tool_input":     map[string]any{"cwd": ws, "dryRun": false, "verify": "node --test a.test.js"},
		"tool_response":  map[string]any{"output": "Applied 1 edit to a.js\nVerify PASS: node --test a.test.js", "isError": false},
	}, env)
	_ = assertSingleJSONLineZeroStderr(t, code, out, errStr)

	db, _ = store.Open(pathutil.Abs(dbPath), store.CreateIfMissing, store.ServerProfile)
	cp, _ = db.Checkpoint(identity.SessionID(sess))
	_ = db.Close()
	if cp.LastTest == nil || !cp.LastTest.OK || cp.LastTest.UnresolvedCount != 0 {
		t.Fatalf("explicit Verify PASS must clear failing test, got %+v", cp.LastTest)
	}
}
