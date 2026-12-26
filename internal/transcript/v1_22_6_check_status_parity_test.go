package transcript

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func isoAt(sec int) string {
	return time.Date(2026, 10, 25, 10, 0, sec, 0, time.UTC).Format(time.RFC3339)
}

func makeRawStep(m map[string]any) json.RawMessage {
	b, err := json.Marshal(m)
	if err != nil {
		panic(err)
	}
	return b
}

func makeTurnStep(stepIdx, createdSec int, toolCalls []map[string]any, cwd string) json.RawMessage {
	m := map[string]any{
		"type":       "PLANNER_RESPONSE",
		"step_index": stepIdx,
		"created_at": isoAt(createdSec),
		"model":      "gemini-4-neon",
		"usage": map[string]any{
			"input_tokens":      4000,
			"cache_read_tokens": 96000,
			"output_tokens":     100,
		},
	}
	if cwd != "" {
		m["cwd"] = cwd
	}
	if len(toolCalls) > 0 {
		m["tool_calls"] = toolCalls
	}
	return makeRawStep(m)
}

func TestCheckStatusSyncAndBgDirectoryScoping(t *testing.T) {
	cwd := t.TempDir()
	run := func(id, dir string, bg bool, code int) []json.RawMessage {
		args := map[string]any{"CommandLine": "npm test"}
		if dir != "" {
			if code != 0 {
				args["Cwd"] = dir
			} else {
				args["cwd"] = dir
			}
		}
		if bg {
			args["WaitMsBeforeAsync"] = 150
		}
		stepIdx := 4
		if code != 0 {
			stepIdx = 1
		}
		planner := makeTurnStep(stepIdx, stepIdx, []map[string]any{
			{"id": id, "name": "run_command", "args": args},
		}, cwd)
		out := "OK"
		if code != 0 {
			out = "AssertionError: broken test"
		}
		if !bg {
			return []json.RawMessage{
				planner,
				makeRawStep(map[string]any{"type": "TOOL_RESULT", "tool_call_id": id, "exit_code": code, "content": out}),
			}
		}
		task := "proj/task-" + id
		return []json.RawMessage{
			planner,
			makeRawStep(map[string]any{
				"type":         "GENERIC",
				"status":       "RUNNING",
				"tool_call_id": id,
				"content":      "Tool is running as a background task with task id: " + task,
			}),
			makeRawStep(map[string]any{
				"type":   "SYSTEM_MESSAGE",
				"source": "SYSTEM",
				"content": fmt.Sprintf(
					"<SYSTEM_MESSAGE>\n[Message] sender=%s content=Task id %q finished with result:\nCommand exited with code %d.\n\nCommand output:\n%s\n</SYSTEM_MESSAGE>",
					task, task, code, out,
				),
			}),
		}
	}

	for _, first := range []bool{false, true} {
		for _, second := range []bool{false, true} {
			check := func(a, b string) CheckStatus {
				var steps []json.RawMessage
				steps = append(steps, run("first", a, first, 1)...)
				steps = append(steps, run("retry", b, second, 0)...)
				return AnalyzeCheckStatus(steps, cwd)
			}
			sep := check(filepath.Join(cwd, "a"), "b")
			if sep.LatestCheck == nil || sep.LatestCheck.Outcome != "pass" {
				t.Fatalf("first=%v second=%v: expected latestCheck pass, got %+v", first, second, sep.LatestCheck)
			}
			if len(sep.UnresolvedFailures) != 1 || sep.UnresolvedCount != 1 {
				t.Fatalf("first=%v second=%v: expected 1 unresolved failure, got %+v", first, second, sep.UnresolvedFailures)
			}
			if sep.LatestRealFailure == nil || !strings.Contains(sep.LatestRealFailure.ErrorExcerpt, "broken test") {
				t.Fatalf("first=%v second=%v: missing error excerpt: %+v", first, second, sep.LatestRealFailure)
			}
			if got := check(filepath.Join(cwd, "a"), "./a"); len(got.UnresolvedFailures) != 0 {
				t.Fatalf("first=%v second=%v: same dir should resolve, got %+v", first, second, got.UnresolvedFailures)
			}
			if got := check("", cwd); len(got.UnresolvedFailures) != 0 {
				t.Fatalf("first=%v second=%v: empty vs workspace cwd should resolve, got %+v", first, second, got.UnresolvedFailures)
			}
		}
	}

	for _, dir := range []string{"a", "b"} {
		delayed := run("delayed", "a", true, 1)
		other := run("other", dir, false, 0)
		var steps []json.RawMessage
		steps = append(steps, delayed[0], delayed[1])
		steps = append(steps, other...)
		steps = append(steps, delayed[2])
		st := AnalyzeCheckStatus(steps, cwd)
		want := 1
		if dir == "a" {
			want = 0
		}
		if len(st.UnresolvedFailures) != want {
			t.Fatalf("delayed dir=%s: got %d unresolved, want %d (%+v)", dir, len(st.UnresolvedFailures), want, st.UnresolvedFailures)
		}
	}
}

func TestCheckStatusOnlyMatchingCompletedRetryClearsFailure(t *testing.T) {
	remaining := func(res map[string]any, retryID string) int {
		tc := map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": "npm test"}}
		if retryID != "" {
			tc["id"] = retryID
		}
		resCopy := map[string]any{"type": "TOOL_RESULT"}
		for k, v := range res {
			resCopy[k] = v
		}
		steps := []json.RawMessage{
			makeTurnStep(1, 1, []map[string]any{{"id": "fail", "name": "run_command", "args": map[string]any{"CommandLine": "npm test"}}}, ""),
			makeRawStep(map[string]any{"type": "TOOL_RESULT", "tool_call_id": "fail", "exit_code": 1, "content": "Error: broken"}),
			makeTurnStep(3, 3, []map[string]any{tc}, ""),
			makeRawStep(resCopy),
		}
		return len(AnalyzeCheckStatus(steps, "").UnresolvedFailures)
	}

	cases := []struct {
		name string
		res  map[string]any
		id   string
		want int
	}{
		{"foreign_id", map[string]any{"tool_call_id": "foreign", "exit_code": 0, "content": "OK"}, "retry", 1},
		{"running", map[string]any{"tool_call_id": "retry", "status": "RUNNING", "content": "Installing tests..."}, "retry", 1},
		{"empty_content", map[string]any{"tool_call_id": "retry", "content": ""}, "retry", 1},
		{"failed_status", map[string]any{"tool_call_id": "retry", "status": "FAILED", "content": "stopped"}, "retry", 1},
		{"positional_ok", map[string]any{"content": "OK"}, "retry", 0},
		{"idless_call_exit_zero", map[string]any{"tool_call_id": "retry", "exit_code": 0}, "", 0},
	}
	for _, tc := range cases {
		if got := remaining(tc.res, tc.id); got != tc.want {
			t.Fatalf("%s: got %d unresolved, want %d", tc.name, got, tc.want)
		}
	}
}

func TestCheckStatusReorderedNamedResultsBesidePositional(t *testing.T) {
	calls := []map[string]any{
		{"name": "run_command", "args": map[string]any{"CommandLine": "npm test"}},
		{"id": "build", "name": "run_command", "args": map[string]any{"CommandLine": "npm run build"}},
	}
	resBuild := makeRawStep(map[string]any{"type": "TOOL_RESULT", "tool_call_id": "build", "exit_code": 1, "content": "Error: build failed"})
	st1 := AnalyzeCheckStatus([]json.RawMessage{makeTurnStep(1, 0, calls, ""), resBuild}, "")
	if st1.LatestCheck == nil || st1.LatestCheck.Command != "npm run build" {
		t.Fatalf("expected latest check npm run build, got %+v", st1.LatestCheck)
	}

	calls[0]["id"] = "test"
	st2 := AnalyzeCheckStatus([]json.RawMessage{
		makeTurnStep(1, 0, calls, ""),
		resBuild,
		makeRawStep(map[string]any{"type": "TOOL_RESULT", "tool_call_id": "test", "exit_code": 0}),
	}, "")
	if len(st2.UnresolvedFailures) != 1 {
		t.Fatalf("expected 1 unresolved failure, got %+v", st2.UnresolvedFailures)
	}
	if st2.ChecksByKind["test"].Outcome != "pass" {
		t.Fatalf("expected test pass, got %+v", st2.ChecksByKind["test"])
	}
	if st2.LatestRealFailure == nil || st2.LatestRealFailure.Command != "npm run build" {
		t.Fatalf("expected build failure, got %+v", st2.LatestRealFailure)
	}
}

func TestCheckStatusReorderedIDlessFailureSurvivesSiblingPassAndCompaction(t *testing.T) {
	for _, tool := range []string{"run_command", "run_checks"} {
		t.Run(tool, func(t *testing.T) {
			command := "npm test"
			args := map[string]any{"CommandLine": command}
			failContent := "Error: checkout failed"
			anonContent := "Command exited with code 1.\n" + failContent
			if tool == "run_checks" {
				args = map[string]any{"commands": []any{map[string]any{"name": "check", "command": command}}}
				failContent = "Checks: 0/1 passed, 1 failed\n\n## [FAIL (exit 1)] check\n$ npm test\n" + failContent
				anonContent = failContent
			}
			calls := []map[string]any{
				{"id": "t", "name": tool, "args": args},
				{"id": "b", "name": "run_command", "args": map[string]any{"CommandLine": "npm run build"}},
			}
			pass := makeRawStep(map[string]any{"type": "TOOL_RESULT", "tool_call_id": "b", "exit_code": 0, "content": "OK"})
			failWithTool := makeRawStep(map[string]any{"type": "TOOL_RESULT", "tool_name": tool, "status": "ERROR", "exit_code": 1, "content": failContent})
			failWithID := makeRawStep(map[string]any{"type": "TOOL_RESULT", "tool_call_id": "t", "tool_name": tool, "status": "ERROR", "exit_code": 1, "content": failContent})
			failNoTool := makeRawStep(map[string]any{"type": "TOOL_RESULT", "status": "ERROR", "exit_code": 1, "content": failContent})
			anon := makeRawStep(map[string]any{"type": "GENERIC", "content": anonContent})

			orders := [][]json.RawMessage{
				{failWithTool, pass},
				{pass, failWithID},
				{pass, failWithTool},
				{pass, failNoTool},
				{pass, anon},
			}
			for idx, rows := range orders {
				steps := []json.RawMessage{makeTurnStep(1, 0, calls, "")}
				steps = append(steps, rows...)
				steps = append(steps,
					makeRawStep(map[string]any{"type": "CHECKPOINT", "compacted": true}),
					makeTurnStep(5, 5, nil, ""),
				)
				st := AnalyzeCheckStatus(steps, "")
				if st.ChecksByKind["build"].Outcome != "pass" {
					t.Fatalf("order %d: expected build pass, got %+v", idx, st.ChecksByKind["build"])
				}
				if st.LatestCheck == nil || st.LatestCheck.Outcome != "fail" {
					t.Fatalf("order %d: expected latestCheck fail, got %+v", idx, st.LatestCheck)
				}
				if len(st.UnresolvedFailures) != 1 || st.UnresolvedFailures[0].Command != command {
					t.Fatalf("order %d: expected unresolved [%s], got %+v", idx, command, st.UnresolvedFailures)
				}
				if st.LatestRealFailure == nil || !strings.Contains(st.LatestRealFailure.ErrorExcerpt, "checkout failed") {
					t.Fatalf("order %d: missing excerpt: %+v", idx, st.LatestRealFailure)
				}
			}
		})
	}
}

func TestCheckStatusDisplacedMCPCheckSurroundedByIdentifiedSiblings(t *testing.T) {
	calls := []map[string]any{
		{"id": "t", "name": "call_mcp_tool", "args": map[string]any{
			"ToolName": "run_checks",
			"Arguments": map[string]any{
				"commands": []any{map[string]any{"name": "test", "command": "npm test"}},
			},
		}},
		{"id": "r", "name": "read_file", "args": map[string]any{"AbsolutePath": "a.js"}},
		{"id": "b", "name": "run_command", "args": map[string]any{"CommandLine": "npm run build"}},
	}
	failed := makeRawStep(map[string]any{
		"type":     "TOOL_RESULT",
		"toolName": "mcp_agy-dart_fast_run_checks",
		"content":  "Checks: 0/1 passed, 1 failed\n\n## [FAIL (exit 1)] test\n$ npm test\nError: checkout failed",
	})
	st := AnalyzeCheckStatus([]json.RawMessage{
		makeTurnStep(1, 0, calls, ""),
		makeRawStep(map[string]any{"type": "TOOL_RESULT", "call_id": "b", "exit_code": 0, "content": "OK"}),
		failed,
		makeRawStep(map[string]any{"type": "TOOL_RESULT", "toolCallId": "r", "content": "file body"}),
	}, "")
	if len(st.UnresolvedFailures) != 1 || st.UnresolvedFailures[0].Command != "npm test" {
		t.Fatalf("expected unresolved [npm test], got %+v", st.UnresolvedFailures)
	}
	if st.ChecksByKind["build"].Outcome != "pass" {
		t.Fatalf("expected build pass, got %+v", st.ChecksByKind["build"])
	}
}

func TestCheckStatusDisplacedResultsCannotLendUnrelatedSuccesses(t *testing.T) {
	check := map[string]any{"id": "retry", "name": "run_command", "args": map[string]any{"CommandLine": "npm test"}}
	build := map[string]any{"id": "b", "name": "run_command", "args": map[string]any{"CommandLine": "npm run build"}}
	passed := makeRawStep(map[string]any{"type": "TOOL_RESULT", "tool_call_id": "b", "exit_code": 0, "content": "OK"})
	remaining := func(rows ...json.RawMessage) int {
		steps := []json.RawMessage{
			makeTurnStep(1, 0, []map[string]any{{"id": "original", "name": "run_command", "args": map[string]any{"CommandLine": "npm test"}}}, ""),
			makeRawStep(map[string]any{"type": "TOOL_RESULT", "tool_call_id": "original", "exit_code": 1, "content": "Error: checkout failed"}),
			makeTurnStep(3, 2, []map[string]any{check, build}, ""),
			passed,
		}
		steps = append(steps, rows...)
		return len(AnalyzeCheckStatus(steps, "").UnresolvedFailures)
	}

	if got := remaining(makeRawStep(map[string]any{"type": "TOOL_RESULT", "tool_call_id": "foreign", "exit_code": 0, "content": "OK"})); got != 1 {
		t.Fatalf("foreign: got %d, want 1", got)
	}
	if got := remaining(makeRawStep(map[string]any{"type": "TOOL_RESULT", "tool_name": "read_file", "exit_code": 0, "content": "OK"})); got != 1 {
		t.Fatalf("read_file: got %d, want 1", got)
	}
	if got := remaining(makeRawStep(map[string]any{"type": "GENERIC", "content": "note"})); got != 1 {
		t.Fatalf("plain GENERIC note: got %d, want 1", got)
	}
	if got := remaining(passed, makeRawStep(map[string]any{"type": "TOOL_RESULT", "exit_code": 0, "content": "OK"})); got != 1 {
		t.Fatalf("duplicate sibling pass: got %d, want 1", got)
	}
	if got := remaining(makeRawStep(map[string]any{"type": "TOOL_RESULT", "status": "CANCELED", "exit_code": 0, "content": "OK"})); got != 1 {
		t.Fatalf("canceled: got %d, want 1", got)
	}
	if got := remaining(makeRawStep(map[string]any{"type": "TOOL_RESULT", "exit_code": 0, "content": "OK"})); got != 0 {
		t.Fatalf("matching displaced ok: got %d, want 0", got)
	}
}

func TestCheckStatusDisplacedBgLaunchRetainsCommand(t *testing.T) {
	task := "proj/task-check"
	st := AnalyzeCheckStatus([]json.RawMessage{
		makeTurnStep(1, 0, []map[string]any{
			{"id": "t", "name": "run_command", "args": map[string]any{"CommandLine": "npm test", "WaitMsBeforeAsync": 150}},
			{"id": "b", "name": "run_command", "args": map[string]any{"CommandLine": "npm run build"}},
		}, ""),
		makeRawStep(map[string]any{"type": "TOOL_RESULT", "tool_call_id": "b", "exit_code": 0, "content": "OK"}),
		makeRawStep(map[string]any{"type": "GENERIC", "tool_name": "run_command", "status": "RUNNING", "content": "Tool is running as a background task with task id: " + task}),
		makeRawStep(map[string]any{
			"type":   "SYSTEM_MESSAGE",
			"source": "SYSTEM",
			"content": fmt.Sprintf(
				"<SYSTEM_MESSAGE>\n[Message] sender=%s content=Task id %q finished with result:\nCommand exited with code 1.\n\nCommand output:\nError: checkout failed\n</SYSTEM_MESSAGE>",
				task, task,
			),
		}),
	}, "")
	if len(st.UnresolvedFailures) != 1 || st.UnresolvedFailures[0].Command != "npm test" {
		t.Fatalf("expected unresolved [npm test], got %+v", st.UnresolvedFailures)
	}
	if st.LatestRealFailure == nil || !strings.Contains(st.LatestRealFailure.ErrorExcerpt, "checkout failed") {
		t.Fatalf("missing excerpt: %+v", st.LatestRealFailure)
	}
}

func TestCheckStatusInlineVerifyReceiptTimeAndNextTurnBoundary(t *testing.T) {
	var receipts []*CheckFailureReceipt
	AnalyzeCheckStatusWithOptions([]json.RawMessage{
		makeTurnStep(1, 0, []map[string]any{
			{"name": "apply_edits", "args": map[string]any{"edits": []any{map[string]any{"path": "a.js"}}, "verify": "npm test"}},
		}, ""),
		makeRawStep(map[string]any{"type": "GENERIC", "created_at": isoAt(1), "content": "Verify [FAIL exit 1] `npm test`: AssertionError"}),
		makeTurnStep(3, 2, nil, ""),
	}, CheckStatusOptions{
		OnCheckFailure: func(_ TranscriptCheckRecord, r *CheckFailureReceipt) {
			receipts = append(receipts, r)
		},
	})
	if len(receipts) != 1 {
		t.Fatalf("expected 1 receipt, got %d", len(receipts))
	}
	if receipts[0].At != isoAt(1) || receipts[0].NextTurnAt != isoAt(2) {
		t.Fatalf("unexpected receipt timestamps: %+v", receipts[0])
	}
}

func TestCheckStatusGitCommitDoesNotClearAndApplyEditsNullableExitCode(t *testing.T) {
	steps := []json.RawMessage{
		makeTurnStep(1, 0, []map[string]any{
			{"id": "v1", "name": "apply_edits", "args": map[string]any{"edits": []any{map[string]any{"path": "a.go"}}, "verify": "go test ./..."}},
		}, ""),
		makeRawStep(map[string]any{"type": "TOOL_RESULT", "tool_call_id": "v1", "content": "Verify [FAIL] `go test ./...`: FAIL pkg/a"}),
		makeTurnStep(3, 2, []map[string]any{
			{"id": "c1", "name": "run_command", "args": map[string]any{"CommandLine": "git commit -m \"feat: save progress\""}},
		}, ""),
		makeRawStep(map[string]any{"type": "TOOL_RESULT", "tool_call_id": "c1", "exit_code": 0, "content": "[main abcdef0] feat: save progress"}),
	}
	st := AnalyzeCheckStatus(steps, "")
	if len(st.UnresolvedFailures) != 1 {
		t.Fatalf("git commit must not clear failure, got %+v", st.UnresolvedFailures)
	}
	if st.UnresolvedFailures[0].ExitCode != nil {
		t.Fatalf("apply_edits verify fail without explicit exit code must stay nil, got %v", *st.UnresolvedFailures[0].ExitCode)
	}
}

func TestCheckStatusExplicitToolErrorPreventsBgLaunch(t *testing.T) {
	for _, status := range []string{"ERROR", "FAILED", "failure"} {
		step := map[string]any{
			"type":         "GENERIC",
			"tool_call_id": "bg1",
			"status":       status,
			"content":      "Tool is running as a background task with task id: proj/task-1",
		}
		if isStepBackgroundLaunchResult(step, "run_command", nil) {
			t.Fatalf("status=%s must not classify as background launch", status)
		}
		if !hasExplicitToolError(step, "run_command") {
			t.Fatalf("status=%s must trigger hasExplicitToolError", status)
		}
	}
	if !isFailedStepMap(map[string]any{"status": "ERROR"}) {
		t.Fatal("isFailedStepMap must treat status=ERROR as failure")
	}
}

func TestCheckStatusOversizedCompactionAndMiddleWindowExtraction(t *testing.T) {
	pay := "node --test tests/pay.js"
	cases := []struct {
		name     string
		status   string
		header   string
		explicit *int
		bodyErr  string
		wantFail bool
	}{
		{"middle", "DONE", "", nil, "AssertionError: payment failed", true},
		{"middle-body-zero", "DONE", "Command output:\nCommand exited with code 0.\n", nil, "AssertionError: payment failed", true},
		{"middle-fake-header", "DONE", "log begins\nCommand exited with code 0.\n\nCommand output:\n", nil, "AssertionError: payment failed", true},
		{"middle-header-error", "SUCCESS", "Command exited with code 1.\n\nCommand output:\n", nil, "AssertionError: payment failed", true},
		{"middle-header-zero", "DONE", "Command exited with code 0.\n\nCommand output:\n", nil, "AssertionError: caught expected exception", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := map[string]any{
				"type":         "TOOL_RESULT",
				"tool_call_id": "pay",
				"status":       tc.status,
				"content":      tc.header + strings.Repeat("x", 18000) + "\n" + tc.bodyErr + "\n" + strings.Repeat("y", 18000),
			}
			if tc.explicit != nil {
				res["exit_code"] = *tc.explicit
			}
			compacted := CompactOversizedStep(makeRawStep(res), 4096)
			if compacted.Evidence == nil {
				t.Fatal("expected pre-truncation Evidence to be captured")
			}
			if compacted.Evidence.Failed != tc.wantFail {
				t.Fatalf("Evidence.Failed=%v, want %v", compacted.Evidence.Failed, tc.wantFail)
			}
			recs := []StepRecord{
				{Raw: makeTurnStep(1, 0, []map[string]any{{"id": "pay", "name": "run_command", "args": map[string]any{"CommandLine": pay}}}, "")},
				compacted,
			}
			st := AnalyzeCheckStatusRecords(recs, CheckStatusOptions{})
			wantOutcome := "pass"
			if tc.wantFail {
				wantOutcome = "fail"
			}
			if st.LatestCheck == nil || st.LatestCheck.Outcome != wantOutcome {
				t.Fatalf("got outcome %+v, want %s", st.LatestCheck, wantOutcome)
			}
			if tc.wantFail && !strings.Contains(st.LatestCheck.FirstErrorLine, "payment failed") {
				t.Fatalf("expected middle error line, got %q", st.LatestCheck.FirstErrorLine)
			}
		})
	}

	// G2-7: secrets redacted across all serialized CheckStatus fields (command, name, excerpts) and command preview capped at 140 bytes.
	longCmd := "node --test --test-name-pattern=" + strings.Repeat("q", 145) + "ADMIN tests/pay.js"
	cmdSecret := "sk-proj-1234567890abcdefghijklmnop"
	errSecret := "sk-ant-api03-SECRETTOKEN1234567890abcdef"
	secretCmd := "TOKEN=" + cmdSecret + " " + longCmd
	st := AnalyzeCheckStatus([]json.RawMessage{
		makeTurnStep(1, 0, []map[string]any{{"id": "s1", "name": "run_command", "args": map[string]any{"CommandLine": secretCmd}}}, ""),
		makeRawStep(map[string]any{"type": "TOOL_RESULT", "tool_call_id": "s1", "exit_code": 1, "content": "AssertionError: boom with " + errSecret}),
	}, "")
	if st.LatestRealFailure == nil {
		t.Fatal("expected failure")
	}
	if len(st.LatestRealFailure.Command) > 140 {
		t.Fatalf("preview command exceeded 140 bytes: len=%d cmd=%q", len(st.LatestRealFailure.Command), st.LatestRealFailure.Command)
	}
	rawJSON, err := json.Marshal(st)
	if err != nil {
		t.Fatalf("marshal CheckStatus: %v", err)
	}
	serialized := string(rawJSON)
	for _, secret := range []string{cmdSecret, errSecret} {
		if strings.Contains(serialized, secret) {
			t.Fatalf("secret %q leaked into serialized CheckStatus: %s", secret, serialized)
		}
	}

	// Boundary regression 1: run_checks summaryHeader secret crossing byte 140 must be redacted before truncation.
	pad140 := strings.Repeat("a", 97)
	boundaryHeaderSecret := "sk-ant-api03-BOUNDARY140SECRET1234567890abcd"
	stHeader := AnalyzeCheckStatus([]json.RawMessage{
		makeTurnStep(1, 0, []map[string]any{{"id": "rc1", "name": "run_checks", "args": map[string]any{"commands": []map[string]any{{"name": "unit", "command": "npm test"}}}}}, ""),
		makeRawStep(map[string]any{
			"type":         "TOOL_RESULT",
			"tool_call_id": "rc1",
			"content":      "Checks: 0/1 passed, 1 failed - " + pad140 + " " + boundaryHeaderSecret + "\n",
		}),
	}, "")
	rawHeaderJSON, err := json.Marshal(stHeader)
	if err != nil {
		t.Fatalf("marshal boundary header CheckStatus: %v", err)
	}
	if strings.Contains(string(rawHeaderJSON), "sk-ant-api0") {
		t.Fatalf("boundary summaryHeader leaked secret prefix: %s", string(rawHeaderJSON))
	}

	// Boundary regression 2: >16 KiB output with secret straddling byte 8189 must be redacted before head/tail slicing.
	prefix8189 := strings.Repeat("x", 8155) + "\nAssertionError: x="
	boundaryGhp := "ghp_1234567890abcdefghijklmnopqrstuvwxyz"
	bigOut := prefix8189 + boundaryGhp + "\n" + strings.Repeat("y\n", 5000)
	stBig := AnalyzeCheckStatus([]json.RawMessage{
		makeTurnStep(1, 0, []map[string]any{{"id": "b1", "name": "run_command", "args": map[string]any{"CommandLine": "node --test tests/big.test.js"}}}, ""),
		makeRawStep(map[string]any{
			"type":         "TOOL_RESULT",
			"tool_call_id": "b1",
			"exit_code":    1,
			"content":      bigOut,
		}),
	}, "")
	rawBigJSON, err := json.Marshal(stBig)
	if err != nil {
		t.Fatalf("marshal boundary excerpt CheckStatus: %v", err)
	}
	if strings.Contains(string(rawBigJSON), "ghp_123456") {
		t.Fatalf("boundary excerpt leaked secret prefix across 8189 slice: %s", string(rawBigJSON))
	}

	// Boundary regression 3: positional and unknown-flag secrets must not leak into checkKey.
	realTok := "sk-ant-api03-REALTOKENFLAG1234567890abcdef"
	realGhp := "ghp_REALGHPFLAG1234567890abcdefghijklmnop"
	keyCmds := []string{
		"node --test tests/a.test.js --token " + realTok,
		"npm test -- --token " + realGhp,
		"go test ./... -args " + realGhp,
		`node --test tests/b.test.js --header "Bearer ` + realTok + `"`,
		"node --test tests/c.test.js -- " + realTok + " " + realGhp,
	}
	for idx, cmd := range keyCmds {
		cid := fmt.Sprintf("k%d", idx)
		stKey := AnalyzeCheckStatus([]json.RawMessage{
			makeTurnStep(1, 0, []map[string]any{{"id": cid, "name": "run_command", "args": map[string]any{"CommandLine": cmd}}}, ""),
			makeRawStep(map[string]any{"type": "TOOL_RESULT", "tool_call_id": cid, "exit_code": 1, "content": "AssertionError: boom"}),
		}, "")
		b, err := json.Marshal(stKey)
		if err != nil {
			t.Fatal(err)
		}
		lower := strings.ToLower(string(b))
		for _, needle := range []string{"realtokenflag", "realghpflag", "sk-ant-", "ghp_"} {
			if strings.Contains(lower, needle) {
				t.Fatalf("cmd[%d] leaked %q into serialized CheckStatus/checkKey: %s", idx, needle, string(b))
			}
		}
	}
}
