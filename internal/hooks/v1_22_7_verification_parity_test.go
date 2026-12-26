package hooks

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"agy-dart/internal/checkid"
	"agy-dart/internal/config"
	"agy-dart/internal/handoff"
	"agy-dart/internal/identity"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/sqlite"
	"agy-dart/internal/store"
)

func v1227ISO(base time.Time, sec float64) string {
	return base.Add(time.Duration(sec * float64(time.Second))).UTC().Format("2006-01-02T15:04:05.000Z")
}

func v1227WriteConvTranscript(t *testing.T, brainRoot, convID string, rows []map[string]any) string {
	t.Helper()
	logsDir := filepath.Join(brainRoot, convID, ".system_generated", "logs")
	if err := os.MkdirAll(logsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	txPath := filepath.Join(logsDir, "transcript.jsonl")
	var b strings.Builder
	for _, r := range rows {
		raw, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		b.Write(raw)
		b.WriteByte('\n')
	}
	if err := os.WriteFile(txPath, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	return txPath
}

func v1227SeedRawLastTest(t *testing.T, dbPath, convID, ws string, slot map[string]any) {
	t.Helper()
	db, err := store.Open(pathutil.Abs(dbPath), store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.RecordModifiedFile(identity.SessionID(convID), []string{filepath.Join(ws, "a.js")}, ws, "edit_file"); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	raw, err := json.Marshal(slot)
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := sqlite.Open(dbPath, sqlite.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	if _, err := sqlDB.Exec("UPDATE session_checkpoints SET last_test_json = ? WHERE session_id = ?", string(raw), convID); err != nil {
		t.Fatal(err)
	}
}

func v1227ReadCheckpoint(t *testing.T, dbPath, convID string) store.SessionCheckpoint {
	t.Helper()
	db, err := store.Open(pathutil.Abs(dbPath), store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	cp, err := db.Checkpoint(identity.SessionID(convID))
	if err != nil {
		t.Fatal(err)
	}
	return cp
}

func TestV1227LongSelectorsUnicodePreviewAndFileScope(t *testing.T) {
	ws := t.TempDir()
	dbPath := filepath.Join(ws, "ctx.db")
	convID := "conv-v1227-long-selectors"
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

	prefix := strings.Repeat("支付🚀", 35)
	cases := []string{"checkout_alpha", "checkout_bravo"}
	cmds := make([]string, 2)
	for i, id := range cases {
		cmds[i] = fmt.Sprintf(`node --test --test-name-pattern="common|%s|%s" tests/pay.js`, prefix, id)
		code, out, errStr := runHookJSON(t, PostToolUse, map[string]any{
			"conversationId": convID,
			"cwd":            ws,
			"tool_name":      "run_checks",
			"tool_input": map[string]any{
				"cwd":      ws,
				"commands": []map[string]any{{"name": "payment", "command": cmds[i]}},
			},
			"tool_response": map[string]any{
				"output": "Checks: 0/1 passed, 1 failed\n\n## [FAIL (exit 1)] payment\n$ " + cmds[i] + "\nError: " + id,
			},
		}, env)
		_ = assertSingleJSONLineZeroStderr(t, code, out, errStr)
	}

	cp := v1227ReadCheckpoint(t, dbPath, convID)
	if cp.LastTest == nil || cp.LastTest.UnresolvedCount != 2 {
		t.Fatalf("expected 2 unresolved failures, got %+v", cp.LastTest)
	}
	rawJSON, _ := json.Marshal(cp.LastTest)
	if strings.Contains(string(rawJSON), "_fileScope") || strings.Contains(string(rawJSON), "_scopedBatch") {
		t.Fatalf("public checkpoint JSON must hide internal _ markers: %s", string(rawJSON))
	}
	if cp.LastTest.UnresolvedFailures[0].Command == cp.LastTest.UnresolvedFailures[1].Command {
		t.Fatalf("expected distinct abbreviated commands, got %q", cp.LastTest.UnresolvedFailures[0].Command)
	}
	for _, uf := range cp.LastTest.UnresolvedFailures {
		if !utf8.ValidString(uf.Command) || strings.ContainsRune(uf.Command, utf8.RuneError) {
			t.Fatalf("abbreviated command contains invalid UTF-8 / U+FFFD: %q", uf.Command)
		}
		if len(uf.Command) > 140 {
			t.Fatalf("UnresolvedFailure.Command exceeded 140B budget (%d): %q", len(uf.Command), uf.Command)
		}
		if !strings.Contains(uf.Command, "…") {
			t.Fatalf("expected hash-abbreviated ellipsis in %q", uf.Command)
		}
		if strings.Contains(uf.CheckKey, "checkout_") {
			t.Fatalf("exact selection checkKey must not expose raw selector: %q", uf.CheckKey)
		}
	}

	// Pre-invocation anchor flattens name: command and caps via CheckCommandPreview at 80B.
	brainRoot := filepath.Join(ws, "brain")
	txPath := v1227WriteConvTranscript(t, brainRoot, convID, []map[string]any{
		{"type": "USER_INPUT", "step_index": 0, "created_at": "2026-12-10T10:00:00Z", "content": "keep going"},
		{"type": "CHECKPOINT", "step_index": 1, "compacted": true, "created_at": "2026-12-10T10:00:01Z"},
	})
	code, out, errStr := runHookJSON(t, PreInvocation, map[string]any{
		"conversationId": convID,
		"cwd":            ws,
		"transcriptPath": txPath,
		"invocationNum":  0,
	}, env)
	m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
	steps, _ := m["injectSteps"].([]any)
	if len(steps) != 1 {
		t.Fatalf("expected anchor injectStep, got %v", m)
	}
	txt := steps[0].(map[string]any)["systemMessage"].(map[string]any)["systemMessage"].(string)
	if !strings.Contains(txt, "Failing checks: 2 unresolved.") || !strings.Contains(txt, "payment:") || !strings.Contains(txt, "…") {
		t.Fatalf("expected flattened name: command with ellipsis preview in anchor:\n%s", txt)
	}

	// File-wide retry on another file must NOT clear either; exact file-wide retry clears both.
	runHookJSON(t, PostToolUse, map[string]any{
		"conversationId": convID,
		"cwd":            ws,
		"tool_name":      "run_checks",
		"tool_input": map[string]any{
			"cwd":      ws,
			"commands": []map[string]any{{"name": "payment", "command": "node --test tests/other.js"}},
		},
		"tool_response": map[string]any{"output": "Checks: 1/1 passed\n\n## [PASS] payment\n$ node --test tests/other.js\nOK"},
	}, env)
	if got := v1227ReadCheckpoint(t, dbPath, convID).LastTest.UnresolvedCount; got != 2 {
		t.Fatalf("unrelated file pass must leave 2 unresolved, got %d", got)
	}

	runHookJSON(t, PostToolUse, map[string]any{
		"conversationId": convID,
		"cwd":            ws,
		"tool_name":      "run_checks",
		"tool_input": map[string]any{
			"cwd":      ws,
			"commands": []map[string]any{{"name": "payment", "command": "node --test tests/pay.js"}},
		},
		"tool_response": map[string]any{"output": "Checks: 1/1 passed\n\n## [PASS] payment\n$ node --test tests/pay.js\nOK"},
	}, env)
	if got := v1227ReadCheckpoint(t, dbPath, convID).LastTest.UnresolvedCount; got != 0 {
		t.Fatalf("file-wide retry on tests/pay.js must resolve both via _fileScope, got %d", got)
	}
}

func TestV1227SamePrefixSuffixMiddleDifference(t *testing.T) {
	ws := t.TempDir()
	dbPath := filepath.Join(ws, "ctx.db")
	convID := "conv-v1227-middle-diff"
	env := config.MapEnv{
		Vars: map[string]string{
			"AGY_DART_DB_PATH":                dbPath,
			"AGY_DART_DISABLE_STALL_WATCHDOG": "1",
		},
		HomeDir: ws,
		CwdDir:  ws,
	}
	cmdA := fmt.Sprintf(`node --test --test-name-pattern="common|%sADMIN%s" tests/pay.js`, strings.Repeat("a", 220), strings.Repeat("b", 220))
	cmdB := fmt.Sprintf(`node --test --test-name-pattern="common|%sadmin%s" tests/pay.js`, strings.Repeat("a", 220), strings.Repeat("b", 220))
	runHookJSON(t, PostToolUse, map[string]any{
		"conversationId": convID,
		"cwd":            ws,
		"tool_name":      "run_checks",
		"tool_input": map[string]any{
			"cwd":      ws,
			"commands": []map[string]any{{"name": "p1", "command": cmdA}, {"name": "p2", "command": cmdB}},
		},
		"tool_response": map[string]any{
			"output": "Checks: 0/2 passed, 2 failed\n\n## [FAIL (exit 1)] p1\n$ " + cmdA + "\nError: A\n\n## [FAIL (exit 1)] p2\n$ " + cmdB + "\nError: B",
		},
	}, env)
	cp := v1227ReadCheckpoint(t, dbPath, convID)
	if cp.LastTest == nil || cp.LastTest.UnresolvedCount != 2 {
		t.Fatalf("expected 2 unresolved failures, got %+v", cp.LastTest)
	}
	if cp.LastTest.UnresolvedFailures[0].Command == cp.LastTest.UnresolvedFailures[1].Command {
		t.Fatalf("commands differing only in middle must have distinct hash previews")
	}
	runHookJSON(t, PostToolUse, map[string]any{
		"conversationId": convID,
		"cwd":            ws,
		"tool_name":      "run_checks",
		"tool_input":     map[string]any{"cwd": ws, "commands": []map[string]any{{"name": "p1", "command": cmdA}}},
		"tool_response":  map[string]any{"output": "Checks: 1/1 passed\n\n## [PASS] p1\n$ " + cmdA + "\nOK"},
	}, env)
	if got := v1227ReadCheckpoint(t, dbPath, convID).LastTest.UnresolvedCount; got != 1 {
		t.Fatalf("passing cmdA must leave cmdB unresolved, got %d", got)
	}
	runHookJSON(t, PostToolUse, map[string]any{
		"conversationId": convID,
		"cwd":            ws,
		"tool_name":      "run_checks",
		"tool_input":     map[string]any{"cwd": ws, "commands": []map[string]any{{"name": "p2", "command": cmdB}}},
		"tool_response":  map[string]any{"output": "Checks: 1/1 passed\n\n## [PASS] p2\n$ " + cmdB + "\nOK"},
	}, env)
	if got := v1227ReadCheckpoint(t, dbPath, convID).LastTest.UnresolvedCount; got != 0 {
		t.Fatalf("passing cmdB must resolve remaining failure, got %d", got)
	}
}

func TestV1227RepeatedMissingBatchDedupAndScopedBatchIsolation(t *testing.T) {
	ws := t.TempDir()
	dbPath := filepath.Join(ws, "ctx.db")
	convID := "conv-v1227-batch-dedup"
	db, err := store.Open(pathutil.Abs(dbPath), store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	passedFalse := false
	passedTrue := true
	names := []string{"alpha", "bravo"}
	staging := make([]store.BatchCheckItem, 2)
	defaults := make([]store.BatchCheckItem, 2)
	for i, n := range names {
		staging[i] = store.BatchCheckItem{Name: n, Command: fmt.Sprintf("pytest -c staging.ini tests/%s.py", n), Cwd: ws}
		defaults[i] = store.BatchCheckItem{Name: n, Command: fmt.Sprintf("pytest tests/%s.py", n), Cwd: ws}
	}

	// Repeat identical missing-details batch twice -> deduplicated (count stays 2, not 4).
	for i := 0; i < 2; i++ {
		if _, err := db.RecordVerification(identity.SessionID(convID), store.Verification{
			Kind:                "test",
			RuleID:              "run_checks",
			Command:             "alpha, bravo",
			Passed:              &passedFalse,
			Outcome:             "fail",
			Summary:             "Checks: 0/2 passed, 2 failed",
			BatchCommands:       staging,
			BatchTotalCount:     2,
			MissingDetails:      true,
			MissingFailureCount: 2,
			Worktree:            ws,
		}); err != nil {
			t.Fatal(err)
		}
	}
	cp, _ := db.Checkpoint(identity.SessionID(convID))
	if cp.LastTest == nil || cp.LastTest.UnresolvedCount != 2 {
		t.Fatalf("repeated identical missing batch must dedup to count=2, got %+v", cp.LastTest)
	}
	rawCP, _ := json.Marshal(cp.LastTest)
	if strings.Contains(string(rawCP), "_scopedBatch") {
		t.Fatalf("public checkpoint must hide _scopedBatch: %s", string(rawCP))
	}

	// Default config failure must NOT overwrite staging scoped batch -> total 4.
	if _, err := db.RecordVerification(identity.SessionID(convID), store.Verification{
		Kind:                "test",
		RuleID:              "run_checks",
		Command:             "alpha, bravo",
		Passed:              &passedFalse,
		Outcome:             "fail",
		Summary:             "Checks: 0/2 passed, 2 failed",
		BatchCommands:       defaults,
		BatchTotalCount:     2,
		MissingDetails:      true,
		MissingFailureCount: 2,
		Worktree:            ws,
	}); err != nil {
		t.Fatal(err)
	}
	cp, _ = db.Checkpoint(identity.SessionID(convID))
	if cp.LastTest == nil || cp.LastTest.UnresolvedCount != 4 {
		t.Fatalf("default failure must not overwrite staging scoped batch (want 4), got %+v", cp.LastTest)
	}

	// Passing defaults resolves only defaults (count -> 2); passing staging resolves all (count -> 0).
	if _, err := db.RecordVerification(identity.SessionID(convID), store.Verification{
		Kind:            "test",
		RuleID:          "run_checks",
		Passed:          &passedTrue,
		Outcome:         "pass",
		BatchCommands:   defaults,
		PassedCommands:  defaults,
		BatchTotalCount: 2,
		Worktree:        ws,
	}); err != nil {
		t.Fatal(err)
	}
	cp, _ = db.Checkpoint(identity.SessionID(convID))
	if cp.LastTest == nil || cp.LastTest.UnresolvedCount != 2 {
		t.Fatalf("passing defaults must leave staging unresolved (want 2), got %+v", cp.LastTest)
	}
	if _, err := db.RecordVerification(identity.SessionID(convID), store.Verification{
		Kind:            "test",
		RuleID:          "run_checks",
		Passed:          &passedTrue,
		Outcome:         "pass",
		BatchCommands:   staging,
		PassedCommands:  staging,
		BatchTotalCount: 2,
		Worktree:        ws,
	}); err != nil {
		t.Fatal(err)
	}
	cp, _ = db.Checkpoint(identity.SessionID(convID))
	if cp.LastTest == nil || cp.LastTest.UnresolvedCount != 0 {
		t.Fatalf("passing staging must resolve all (want 0), got %+v", cp.LastTest)
	}
}

func TestV1227MixedDirectoryUpgrade568a186(t *testing.T) {
	selected := "pytest -c a.ini x.py"
	plain := "pytest x.py"
	suffix := "test:pytest:x.py"

	makeFixture := func(t *testing.T, name string) (ws, brainRoot, dbPath, convID string, env config.MapEnv, base time.Time, commands, defaults []map[string]any) {
		t.Helper()
		ws = t.TempDir()
		brainRoot = filepath.Join(ws, "brain")
		dbPath = filepath.Join(ws, "ctx.db")
		convID = "conv-568a186-" + name
		base = time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
		env = config.MapEnv{
			Vars: map[string]string{
				"AGY_DART_DB_PATH":                          dbPath,
				"AGY_DART_DISABLE_STALL_WATCHDOG":           "1",
				"AGY_DART_TEST_BRAIN_ROOTS":                 brainRoot,
				"AGY_DART_TEST_DISABLE_DEFAULT_BRAIN_ROOTS": "1",
			},
			HomeDir: ws,
			CwdDir:  ws,
		}
		commands = []map[string]any{
			{"name": "alpha", "command": selected, "cwd": "foo"},
			{"name": "bravo", "command": plain, "cwd": "bar"},
		}
		defaults = []map[string]any{
			{"name": "alpha", "command": plain, "cwd": "foo"},
			{"name": "bravo", "command": plain, "cwd": "bar"},
		}
		keyFoo := checkid.CheckDirectoryKey("foo", ws) + suffix
		keyBar := checkid.CheckDirectoryKey("bar", ws) + suffix
		batchKeys := []string{keyFoo, keyBar}
		if keyBar < keyFoo {
			batchKeys = []string{keyBar, keyFoo}
		}
		failItem := map[string]any{
			"kind":                "test",
			"name":                "",
			"command":             "alpha, bravo",
			"checkKey":            "run_checks:missing:" + strings.Join(batchKeys, ","),
			"missingDetails":      true,
			"missingFailureCount": 2,
			"batchTotalCount":     2,
			"_scopedBatch":        true,
			"batchKeys":           batchKeys,
			"batchCommands": []map[string]any{
				{"name": "alpha", "command": selected},
				{"name": "bravo", "command": plain},
			},
			"at": v1227ISO(base, 20),
		}
		v1227SeedRawLastTest(t, dbPath, convID, ws, map[string]any{
			"ruleId":             "run_checks",
			"ok":                 false,
			"outcome":            "fail",
			"command":            "alpha, bravo",
			"checkKey":           failItem["checkKey"],
			"missingDetails":     true,
			"batchTotalCount":    2,
			"batchKeys":          batchKeys,
			"unresolvedFailures": []any{failItem},
			"at":                 v1227ISO(base, 20),
		})
		return
	}

	retry := func(t *testing.T, env config.MapEnv, convID, ws, callID string, cmds []map[string]any, content string) {
		t.Helper()
		code, out, errStr := runHookJSON(t, PostToolUse, map[string]any{
			"conversationId": convID,
			"cwd":            ws,
			"tool_name":      "run_checks",
			"tool_use_id":    callID,
			"tool_input":     map[string]any{"cwd": ws, "commands": cmds},
			"tool_response":  map[string]any{"output": content},
		}, env)
		_ = assertSingleJSONLineZeroStderr(t, code, out, errStr)
	}

	t.Run("exact_retry_without_timestamps", func(t *testing.T) {
		ws, brainRoot, dbPath, convID, env, base, commands, _ := makeFixture(t, "notime")
		v1227WriteConvTranscript(t, brainRoot, convID, []map[string]any{
			{"type": "PLANNER_RESPONSE", "step_index": 1, "tool_calls": []any{map[string]any{"id": "1", "name": "run_checks", "args": map[string]any{"cwd": ws, "commands": commands}}}},
			{"type": "TOOL_RESULT", "step_index": 2, "tool_call_id": "1", "content": "Checks: 0/2 passed, 2 failed"},
			{"type": "CHECKPOINT", "step_index": 3, "compacted": true},
			{"type": "PLANNER_RESPONSE", "step_index": 4, "created_at": v1227ISO(base, 21), "tool_calls": []any{map[string]any{"id": "4", "name": "run_checks", "args": map[string]any{"cwd": ws, "commands": commands}}}},
			{"type": "TOOL_RESULT", "step_index": 5, "tool_call_id": "4", "content": "Checks: 2/2 passed"},
		})
		retry(t, env, convID, ws, "4", commands, "Checks: 2/2 passed")
		if got := v1227ReadCheckpoint(t, dbPath, convID).LastTest.UnresolvedCount; got != 0 {
			t.Fatalf("expected exact retry without timestamps to resolve batch, got %d", got)
		}
	})

	t.Run("ignores_settled_older_attempt_and_current_retry_self", func(t *testing.T) {
		ws, brainRoot, dbPath, convID, env, _, _, _ := makeFixture(t, "self")
		swapped := []map[string]any{
			{"name": "alpha", "command": selected, "cwd": "bar"},
			{"name": "bravo", "command": plain, "cwd": "foo"},
		}
		v1227WriteConvTranscript(t, brainRoot, convID, []map[string]any{
			{"type": "PLANNER_RESPONSE", "step_index": 1, "tool_calls": []any{map[string]any{"id": "1", "name": "run_checks", "args": map[string]any{"cwd": ws, "commands": swapped}}}},
			{"type": "TOOL_RESULT", "step_index": 2, "tool_call_id": "1", "content": "Checks: 0/2 passed, 2 failed"},
			{"type": "PLANNER_RESPONSE", "step_index": 3, "tool_calls": []any{map[string]any{"id": "3", "name": "run_checks", "args": map[string]any{"cwd": ws, "commands": swapped}}}},
			{"type": "TOOL_RESULT", "step_index": 4, "tool_call_id": "3", "content": "Checks: 2/2 passed"},
			{"type": "PLANNER_RESPONSE", "step_index": 5, "tool_calls": []any{map[string]any{"id": "5", "name": "run_checks", "args": map[string]any{"cwd": ws, "commands": swapped}}}},
			{"type": "TOOL_RESULT", "step_index": 6, "tool_call_id": "5", "content": "Checks: 2/2 passed"},
		})
		retry(t, env, convID, ws, "5", swapped, "Checks: 2/2 passed")
		if got := v1227ReadCheckpoint(t, dbPath, convID).LastTest.UnresolvedCount; got != 2 {
			t.Fatalf("settled older attempt + current retry must NOT resolve batch, got %d", got)
		}
	})

	t.Run("incoming_failure_cannot_identify_missing_receipt", func(t *testing.T) {
		ws, brainRoot, dbPath, convID, env, _, _, _ := makeFixture(t, "incoming")
		swapped := []map[string]any{
			{"name": "alpha", "command": selected, "cwd": "bar"},
			{"name": "bravo", "command": plain, "cwd": "foo"},
		}
		v1227WriteConvTranscript(t, brainRoot, convID, []map[string]any{
			{"type": "PLANNER_RESPONSE", "step_index": 1, "tool_calls": []any{map[string]any{"id": "1", "name": "run_checks", "args": map[string]any{"cwd": ws, "commands": swapped}}}},
			{"type": "TOOL_RESULT", "step_index": 2, "tool_call_id": "1", "content": "Checks: 0/2 passed, 2 failed"},
		})
		retry(t, env, convID, ws, "1", swapped, "Checks: 0/2 passed, 2 failed")
		if got := v1227ReadCheckpoint(t, dbPath, convID).LastTest.UnresolvedCount; got != 4 {
			t.Fatalf("incoming failure must not identify missing receipt (want 4), got %d", got)
		}
	})

	t.Run("does_not_borrow_other_folder_without_unique_receipt", func(t *testing.T) {
		ws, brainRoot, dbPath, convID, env, _, commands, defaults := makeFixture(t, "ambig")
		retry(t, env, convID, ws, "r1", defaults, "Checks: 2/2 passed")
		if got := v1227ReadCheckpoint(t, dbPath, convID).LastTest.UnresolvedCount; got != 2 {
			t.Fatalf("defaults must not clear scoped mixed batch, got %d", got)
		}
		swapped := []map[string]any{
			{"name": "alpha", "command": selected, "cwd": "bar"},
			{"name": "bravo", "command": plain, "cwd": "foo"},
		}
		v1227WriteConvTranscript(t, brainRoot, convID, []map[string]any{
			{"type": "PLANNER_RESPONSE", "step_index": 1, "tool_calls": []any{map[string]any{"id": "1", "name": "run_checks", "args": map[string]any{"cwd": ws, "commands": commands}}}},
			{"type": "TOOL_RESULT", "step_index": 2, "tool_call_id": "1", "content": "Checks: 0/2 passed, 2 failed"},
			{"type": "PLANNER_RESPONSE", "step_index": 3, "tool_calls": []any{map[string]any{"id": "3", "name": "run_checks", "args": map[string]any{"cwd": ws, "commands": swapped}}}},
			{"type": "TOOL_RESULT", "step_index": 4, "tool_call_id": "3", "content": "Checks: 0/2 passed, 2 failed"},
		})
		retry(t, env, convID, ws, "r2", commands, "Checks: 2/2 passed")
		if got := v1227ReadCheckpoint(t, dbPath, convID).LastTest.UnresolvedCount; got != 2 {
			t.Fatalf("contradictory directory receipts must leave batch unresolved (want 2), got %d", got)
		}
	})
}

func TestV1227ClippedInlineLegacyRetryAndSourceIDAndSummaryRules(t *testing.T) {
	ws := t.TempDir()
	brainRoot := filepath.Join(ws, "brain")
	dbPath := filepath.Join(ws, "ctx.db")
	convID := "conv-v1227-inline-legacy"
	base := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	env := config.MapEnv{
		Vars: map[string]string{
			"AGY_DART_DB_PATH":                          dbPath,
			"AGY_DART_DISABLE_STALL_WATCHDOG":           "1",
			"AGY_DART_TEST_BRAIN_ROOTS":                 brainRoot,
			"AGY_DART_TEST_DISABLE_DEFAULT_BRAIN_ROOTS": "1",
		},
		HomeDir: ws,
		CwdDir:  ws,
	}

	prefix := strings.Repeat("suite", 105)
	verifyCmd := fmt.Sprintf(`node --test --test-name-pattern="common|%s|checkout_alpha" tests/pay.js`, prefix)
	v1227SeedRawLastTest(t, dbPath, convID, ws, map[string]any{
		"ruleId":   "apply_edits_verify",
		"ok":       false,
		"outcome":  "fail",
		"name":     verifyCmd[:80],
		"command":  verifyCmd[:512],
		"checkKey": fmt.Sprintf("test:node-test:filter:common|%s|checkout_alpha|tests/pay.js", prefix),
		"exitCode": 1,
		"at":       v1227ISO(base, 20),
		"unresolvedFailures": []any{map[string]any{
			"kind":     "test",
			"name":     verifyCmd[:80],
			"command":  verifyCmd[:512],
			"checkKey": fmt.Sprintf("test:node-test:filter:common|%s|checkout_alpha|tests/pay.js", prefix),
			"exitCode": 1,
			"at":       v1227ISO(base, 20),
		}},
	})
	v1227WriteConvTranscript(t, brainRoot, convID, []map[string]any{
		{"type": "PLANNER_RESPONSE", "step_index": 1, "created_at": v1227ISO(base, 19), "tool_calls": []any{map[string]any{"id": "edit", "name": "apply_edits", "args": map[string]any{"cwd": ws, "verify": verifyCmd}}}},
		{"type": "TOOL_RESULT", "step_index": 2, "tool_call_id": "edit", "created_at": v1227ISO(base, 20.1), "content": "Verify [FAIL]: Error: payment"},
		{"type": "CHECKPOINT", "step_index": 3, "compacted": true, "created_at": v1227ISO(base, 21)},
	})

	// Read-only RestoreLegacyCheckpoint enriches command without mutating SQLite.
	db, err := store.Open(pathutil.Abs(dbPath), store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	rawCP, _ := db.CheckpointRaw(identity.SessionID(convID))
	_ = db.Close()
	restored := handoff.RestoreLegacyCheckpoint(identity.ConvID(convID), rawCP, handoff.LegacyCheckEvidenceOptions{
		CheckpointSessionID: convID,
		BrainRoots:          []pathutil.Abs{pathutil.Abs(brainRoot)},
	})
	if restored.LastTest == nil || !strings.Contains(restored.LastTest.UnresolvedFailures[0].Command, "checkout_alpha") {
		t.Fatalf("expected RestoreLegacyCheckpoint to restore checkout_alpha, got %+v", restored.LastTest)
	}
	if strings.Contains(v1227ReadCheckpoint(t, dbPath, convID).LastTest.UnresolvedFailures[0].Command, "checkout_alpha") {
		t.Fatalf("RestoreLegacyCheckpoint must stay read-only and never mutate SQLite")
	}

	// Wrong case inline retry must fail to clear; exact retry clears.
	wrong := strings.Replace(verifyCmd, "alpha", "ALPHA", 1)
	runHookJSON(t, PostToolUse, map[string]any{
		"conversationId": convID,
		"cwd":            ws,
		"tool_name":      "apply_edits",
		"tool_input":     map[string]any{"cwd": ws, "verify": wrong},
		"tool_response":  map[string]any{"output": "Verify [PASS]: OK"},
	}, env)
	if got := v1227ReadCheckpoint(t, dbPath, convID).LastTest.UnresolvedCount; got != 1 {
		t.Fatalf("wrong-case inline retry must not clear legacy failure, got %d", got)
	}
	runHookJSON(t, PostToolUse, map[string]any{
		"conversationId": convID,
		"cwd":            ws,
		"tool_name":      "apply_edits",
		"tool_input":     map[string]any{"cwd": ws, "verify": verifyCmd},
		"tool_response":  map[string]any{"output": "Verify [PASS]: OK"},
	}, env)
	if got := v1227ReadCheckpoint(t, dbPath, convID).LastTest.UnresolvedCount; got != 0 {
		t.Fatalf("exact inline retry must clear legacy failure, got %d", got)
	}

	// G1-11 & G1-12: SourceID propagated, batch Summary cleared when per-check excerpt exists, nil ExitCode preserved.
	db, err = store.Open(pathutil.Abs(dbPath), store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	passedFalse := false
	cpMeta, err := db.RecordVerification(identity.SessionID("conv-g111-g112"), store.Verification{
		Kind:     "test",
		RuleID:   "run_checks",
		Passed:   &passedFalse,
		Outcome:  "fail",
		Summary:  "Checks: 0/2 passed, 2 failed",
		SourceID: "src-abc-123",
		Worktree: ws,
		FailedCommands: []store.BatchCheckItem{
			{Name: "errA", Command: "node a.cjs", ExitCode: nil, FailureExcerpt: "spawn error: ENOENT"},
			{Name: "failB", Command: "node b.cjs", ExitCode: intPtrLocal(3), FailureExcerpt: ""},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if cpMeta.LastTest == nil || len(cpMeta.LastTest.UnresolvedFailures) != 2 {
		t.Fatalf("expected 2 unresolved failures, got %+v", cpMeta.LastTest)
	}
	u0, u1 := cpMeta.LastTest.UnresolvedFailures[0], cpMeta.LastTest.UnresolvedFailures[1]
	if u0.SourceID != "src-abc-123" || u1.SourceID != "src-abc-123" {
		t.Fatalf("G1-11: expected SourceID propagated onto FailedCommands entries, got %q / %q", u0.SourceID, u1.SourceID)
	}
	if u0.Summary != "" {
		t.Fatalf("G1-12: expected batch Summary cleared when FailureExcerpt present, got %q", u0.Summary)
	}
	if u0.ExitCode != nil {
		t.Fatalf("G1-12: expected explicit nil ExitCode preserved on ERROR entry, got %d", *u0.ExitCode)
	}
	if u1.Summary == "" {
		t.Fatalf("expected batch Summary retained when per-check FailureExcerpt is empty")
	}
}

func intPtrLocal(v int) *int { return &v }

func TestV1227CommitsPreserveFailuresAndTimedOutBuildAcrossRestart(t *testing.T) {
	ws := t.TempDir()
	dbPath := filepath.Join(ws, "ctx.db")
	convID := "conv-v1227-commit-preserve"
	env := config.MapEnv{
		Vars: map[string]string{
			"AGY_DART_DB_PATH":                dbPath,
			"AGY_DART_DISABLE_STALL_WATCHDOG": "1",
		},
		HomeDir: ws,
		CwdDir:  ws,
	}
	db, err := store.Open(pathutil.Abs(dbPath), store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	passedFalse := false
	_, err = db.RecordVerification(identity.SessionID(convID), store.Verification{
		Kind:           "test",
		Command:        "npx vitest run tests/payment.test.ts",
		Passed:         &passedFalse,
		ExitCode:       intPtrLocal(1),
		Summary:        "payment failed",
		FailureExcerpt: "PAYMENT_FAILED",
		Worktree:       ws,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.RecordVerification(identity.SessionID(convID), store.Verification{
		Kind:           "build",
		Command:        "npm run build",
		Passed:         &passedFalse,
		ExitCode:       intPtrLocal(2),
		FailureExcerpt: "BUILD_FAILED",
		Worktree:       ws,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.RecordVerification(identity.SessionID(convID), store.Verification{
		Kind:     "build",
		Command:  "npm run build",
		TimedOut: true,
		Outcome:  "timeout",
		Worktree: ws,
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	before := v1227ReadCheckpoint(t, dbPath, convID)
	if before.LastTest == nil || before.LastTest.OK || before.LastBuild == nil || !before.LastBuild.TimedOut || before.LastBuild.PreviousFailure == nil || before.LastBuild.PreviousFailure.ExitCode == nil || *before.LastBuild.PreviousFailure.ExitCode != 2 {
		t.Fatalf("unexpected seeded state: test=%+v build=%+v", before.LastTest, before.LastBuild)
	}

	for _, tc := range [][2]string{
		{`git commit --dry-run -m "dry"`, "Command exited with code 0.\nChanges to be committed:"},
		{`git commit -m "failed"`, "Command exited with code 1.\nnothing to commit"},
		{`git commit -m "docs" -- README.md`, "Command exited with code 0.\n[main deadbee] docs\n 1 file changed"},
	} {
		code, out, errStr := runHookJSON(t, PostToolUse, map[string]any{
			"conversationId": convID,
			"cwd":            ws,
			"tool_name":      "run_command",
			"tool_input":     map[string]any{"CommandLine": tc[0]},
			"tool_response":  map[string]any{"output": tc[1]},
		}, env)
		_ = assertSingleJSONLineZeroStderr(t, code, out, errStr)
		after := v1227ReadCheckpoint(t, dbPath, convID)
		if after.LastTest == nil || after.LastTest.OK || after.LastTest.UnresolvedCount != 1 {
			t.Fatalf("commit %q must preserve failing test: %+v", tc[0], after.LastTest)
		}
		if after.LastBuild == nil || !after.LastBuild.TimedOut || after.LastBuild.PreviousFailure == nil || *after.LastBuild.PreviousFailure.ExitCode != 2 {
			t.Fatalf("commit %q must preserve timed-out build previousFailure: %+v", tc[0], after.LastBuild)
		}
	}
}

func TestV1227Byte120TrimmedPreviewAndDelayedHiddenFlagAndEarlierReceipt(t *testing.T) {
	t.Run("byte_120_trimmed_batch_resolves_on_proven_retry", func(t *testing.T) {
		ws := t.TempDir()
		brainRoot := filepath.Join(ws, "brain")
		dbPath := filepath.Join(ws, "ctx.db")
		convID := "conv-v1227-trim120"
		base := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
		env := config.MapEnv{
			Vars: map[string]string{
				"AGY_DART_DB_PATH":                          dbPath,
				"AGY_DART_DISABLE_STALL_WATCHDOG":           "1",
				"AGY_DART_TEST_BRAIN_ROOTS":                 brainRoot,
				"AGY_DART_TEST_DISABLE_DEFAULT_BRAIN_ROOTS": "1",
			},
			HomeDir: ws,
			CwdDir:  ws,
		}
		start := "npx vitest run --config packages/" + strings.Repeat("x", 109-len("npx vitest run --config packages/")) + "/config.ts"
		if len(start) != 119 {
			t.Fatalf("expected 119-byte prefix, got %d", len(start))
		}
		cmds := []map[string]any{
			{"name": "alpha", "command": start + " tests/alpha.js"},
			{"name": "bravo", "command": start + " tests/bravo.js"},
		}
		batchKeys := []string{"test:vitest:tests/alpha.js", "test:vitest:tests/bravo.js"}
		v1227SeedRawLastTest(t, dbPath, convID, ws, map[string]any{
			"ruleId":   "run_checks",
			"ok":       false,
			"outcome":  "fail",
			"command":  "alpha, bravo",
			"checkKey": "run_checks:missing:" + strings.Join(batchKeys, ","),
			"at":       v1227ISO(base, 20),
			"unresolvedFailures": []any{map[string]any{
				"kind":                "test",
				"command":             "alpha, bravo",
				"checkKey":            "run_checks:missing:" + strings.Join(batchKeys, ","),
				"missingDetails":      true,
				"missingFailureCount": 2,
				"batchTotalCount":     2,
				"batchKeys":           batchKeys,
				"batchCommands": []map[string]any{
					{"name": "alpha", "command": cmds[0]["command"].(string)[:120]},
					{"name": "bravo", "command": cmds[1]["command"].(string)[:120]},
				},
				"at": v1227ISO(base, 20),
			}},
		})
		v1227WriteConvTranscript(t, brainRoot, convID, []map[string]any{
			{"type": "PLANNER_RESPONSE", "step_index": 1, "created_at": v1227ISO(base, 19), "tool_calls": []any{map[string]any{"id": "first", "name": "run_checks", "args": map[string]any{"cwd": ws, "commands": cmds}}}},
			{"type": "TOOL_RESULT", "step_index": 2, "tool_call_id": "first", "created_at": v1227ISO(base, 19.95), "content": "Checks: 0/2 passed, 2 failed"},
			{"type": "CHECKPOINT", "step_index": 3, "compacted": true, "created_at": v1227ISO(base, 21)},
		})
		runHookJSON(t, PostToolUse, map[string]any{
			"conversationId": convID,
			"cwd":            ws,
			"tool_name":      "run_checks",
			"tool_input":     map[string]any{"cwd": ws, "commands": cmds},
			"tool_response":  map[string]any{"output": "Checks: 2/2 passed"},
		}, env)
		if got := v1227ReadCheckpoint(t, dbPath, convID).LastTest.UnresolvedCount; got != 0 {
			t.Fatalf("proven byte-120 trimmed batch must resolve on exact retry, got %d", got)
		}
	})

	t.Run("delayed_batch_cannot_borrow_hidden_dir_flag", func(t *testing.T) {
		ws := t.TempDir()
		brainRoot := filepath.Join(ws, "brain")
		dbPath := filepath.Join(ws, "ctx.db")
		convID := "conv-v1227-hidden-dir"
		base := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
		env := config.MapEnv{
			Vars: map[string]string{
				"AGY_DART_DB_PATH":                          dbPath,
				"AGY_DART_DISABLE_STALL_WATCHDOG":           "1",
				"AGY_DART_TEST_BRAIN_ROOTS":                 brainRoot,
				"AGY_DART_TEST_DISABLE_DEFAULT_BRAIN_ROOTS": "1",
			},
			HomeDir: ws,
			CwdDir:  ws,
		}
		start := "npx vitest run --config packages/" + strings.Repeat("x", 109-len("npx vitest run --config packages/")) + "/config.ts"
		cmds := []map[string]any{
			{"name": "alpha", "command": start + " --dir a tests/alpha.js"},
			{"name": "bravo", "command": start + " --dir a tests/bravo.js"},
		}
		batchKeys := []string{"test:vitest:tests/alpha.js", "test:vitest:tests/bravo.js"}
		v1227SeedRawLastTest(t, dbPath, convID, ws, map[string]any{
			"ruleId":   "run_checks",
			"ok":       false,
			"outcome":  "fail",
			"command":  "alpha, bravo",
			"checkKey": "run_checks:missing:" + strings.Join(batchKeys, ","),
			"at":       v1227ISO(base, 20),
			"unresolvedFailures": []any{map[string]any{
				"kind":                "test",
				"command":             "alpha, bravo",
				"checkKey":            "run_checks:missing:" + strings.Join(batchKeys, ","),
				"missingDetails":      true,
				"missingFailureCount": 2,
				"batchTotalCount":     2,
				"batchKeys":           batchKeys,
				"batchCommands": []map[string]any{
					{"name": "alpha", "command": cmds[0]["command"].(string)[:120]},
					{"name": "bravo", "command": cmds[1]["command"].(string)[:120]},
				},
				"at": v1227ISO(base, 20),
			}},
		})
		v1227WriteConvTranscript(t, brainRoot, convID, []map[string]any{
			{"type": "PLANNER_RESPONSE", "step_index": 1, "created_at": v1227ISO(base, 19), "tool_calls": []any{map[string]any{"id": "first", "name": "run_checks", "args": map[string]any{"cwd": ws, "commands": cmds}}}},
			{"type": "TOOL_RESULT", "step_index": 2, "tool_call_id": "first", "created_at": v1227ISO(base, 19.95), "content": "Checks: 0/2 passed, 2 failed"},
			{"type": "CHECKPOINT", "step_index": 3, "compacted": true, "created_at": v1227ISO(base, 21)},
		})
		runHookJSON(t, PostToolUse, map[string]any{
			"conversationId": convID,
			"cwd":            ws,
			"tool_name":      "run_checks",
			"tool_input":     map[string]any{"cwd": ws, "commands": cmds},
			"tool_response":  map[string]any{"output": "Checks: 2/2 passed"},
		}, env)
		if got := v1227ReadCheckpoint(t, dbPath, convID).LastTest.UnresolvedCount; got != 2 {
			t.Fatalf("delayed batch must NOT borrow hidden --dir flag from prior result (want 2), got %d", got)
		}
	})

	t.Run("earlier_receipt_cannot_supply_missing_selector_after_compaction", func(t *testing.T) {
		ws := t.TempDir()
		brainRoot := filepath.Join(ws, "brain")
		dbPath := filepath.Join(ws, "ctx.db")
		convID := "conv-v1227-earlier-receipt"
		base := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
		env := config.MapEnv{
			Vars: map[string]string{
				"AGY_DART_DB_PATH":                          dbPath,
				"AGY_DART_DISABLE_STALL_WATCHDOG":           "1",
				"AGY_DART_TEST_BRAIN_ROOTS":                 brainRoot,
				"AGY_DART_TEST_DISABLE_DEFAULT_BRAIN_ROOTS": "1",
			},
			HomeDir: ws,
			CwdDir:  ws,
		}
		prefix := strings.Repeat("suite", 105)
		earlier := fmt.Sprintf(`node --test --test-name-pattern="common|%s|checkout_alpha" tests/pay.js`, prefix)
		v1227SeedRawLastTest(t, dbPath, convID, ws, map[string]any{
			"ruleId":   "run_checks",
			"ok":       false,
			"outcome":  "fail",
			"name":     "payment",
			"command":  earlier[:512],
			"checkKey": fmt.Sprintf("test:node-test:filter:common|%s|checkout_alpha|tests/pay.js", prefix),
			"exitCode": 1,
			"at":       v1227ISO(base, 20),
			"unresolvedFailures": []any{map[string]any{
				"kind":           "test",
				"name":           "payment",
				"command":        earlier[:512],
				"checkKey":       fmt.Sprintf("test:node-test:filter:common|%s|checkout_alpha|tests/pay.js", prefix),
				"exitCode":       1,
				"failureExcerpt": "Error: checkout_ALPHA",
				"at":             v1227ISO(base, 20),
			}},
		})
		v1227WriteConvTranscript(t, brainRoot, convID, []map[string]any{
			{"type": "PLANNER_RESPONSE", "step_index": 1, "created_at": v1227ISO(base, 1), "tool_calls": []any{map[string]any{"id": "old", "name": "run_checks", "args": map[string]any{"cwd": ws, "commands": []map[string]any{{"name": "payment", "command": earlier}}}}}},
			{"type": "TOOL_RESULT", "step_index": 2, "tool_call_id": "old", "created_at": v1227ISO(base, 2), "content": "Checks: 0/1 passed, 1 failed\n\n## [FAIL (exit 1)] payment\n$ " + earlier + "\nError: checkout_alpha"},
			{"type": "PLANNER_RESPONSE", "step_index": 3, "created_at": v1227ISO(base, 4), "tool_calls": []any{map[string]any{"id": "fixed", "name": "run_checks", "args": map[string]any{"cwd": ws, "commands": []map[string]any{{"name": "payment", "command": earlier}}}}}},
			{"type": "TOOL_RESULT", "step_index": 4, "tool_call_id": "fixed", "created_at": v1227ISO(base, 5), "content": "Checks: 1/1 passed"},
			{"type": "CHECKPOINT", "step_index": 5, "compacted": true, "created_at": v1227ISO(base, 21)},
		})
		runHookJSON(t, PostToolUse, map[string]any{
			"conversationId": convID,
			"cwd":            ws,
			"tool_name":      "run_checks",
			"tool_input":     map[string]any{"cwd": ws, "commands": []map[string]any{{"name": "payment", "command": earlier}}},
			"tool_response":  map[string]any{"output": "Checks: 1/1 passed"},
		}, env)
		if got := v1227ReadCheckpoint(t, dbPath, convID).LastTest.UnresolvedCount; got != 1 {
			t.Fatalf("earlier settled receipt must not supply missing selector after compaction (want 1), got %d", got)
		}
	})
}

func TestStopHookAutoDistillsCaseSensitivePitfallsAndPreservesSessionLog(t *testing.T) {
	ws := t.TempDir()
	dbPath := filepath.Join(ws, "ctx.db")
	dbInit, err := store.Open(pathutil.Abs(dbPath), store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	_ = dbInit.Close()
	convID := "conv-stop-distill-1227"
	env := config.MapEnv{
		Vars: map[string]string{
			"AGY_DART_DB_PATH":                          dbPath,
			"AGY_DART_DISABLE_STALL_WATCHDOG":           "1",
			"AGY_DART_MEMORY_BANK":                      "1",
			"AGY_DART_MEMORY_AUTO_DISTILL":              "1",
			"AGY_DART_TEST_DISABLE_DEFAULT_BRAIN_ROOTS": "1",
		},
		HomeDir: ws,
		CwdDir:  ws,
	}

	// Record two case-sensitive test failures with identical error excerpt via PostToolUse run_checks.
	cmdUpper := `npx vitest run -t "ADMIN" tests/auth.test.ts`
	cmdLower := `npx vitest run -t "admin" tests/auth.test.ts`
	for i, cmd := range []string{cmdUpper, cmdLower} {
		name := fmt.Sprintf("auth-%d", i+1)
		code, out, errStr := runHookJSON(t, PostToolUse, map[string]any{
			"conversationId": convID,
			"cwd":            ws,
			"tool_name":      "run_checks",
			"tool_input": map[string]any{
				"cwd": ws,
				"commands": []map[string]any{
					{"name": name, "command": cmd},
				},
			},
			"tool_response": map[string]any{
				"output": fmt.Sprintf("Checks: 0/1 passed, 1 failed\n\n## [FAIL (exit 1)] %s\n$ %s\nAssertionError: expected 200 to equal 403", name, cmd),
			},
		}, env)
		_ = assertSingleJSONLineZeroStderr(t, code, out, errStr)
	}

	cpBefore := v1227ReadCheckpoint(t, dbPath, convID)
	if cpBefore.LastTest == nil || len(cpBefore.LastTest.UnresolvedFailures) < 2 {
		t.Fatalf("expected 2 unresolved failures recorded before Stop, got %+v", cpBefore.LastTest)
	}

	code, out, errStr := runHookJSON(t, Stop, map[string]any{
		"conversationId": convID,
		"cwd":            ws,
	}, env)
	m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
	if m["decision"] != "allow" {
		t.Fatalf("stop expected allow, got %v", m)
	}

	pitfallsBytes, err := os.ReadFile(filepath.Join(ws, ".agy-dart", "memory", "topics", "pitfalls.md"))
	if err != nil {
		entries, _ := os.ReadDir(filepath.Join(ws, ".agy-dart", "memory", "topics"))
		t.Fatalf("expected pitfalls.md after Stop auto-distill (topics=%v): %v", entries, err)
	}
	pitfalls := string(pitfallsBytes)
	if !strings.Contains(pitfalls, `"ADMIN"`) || !strings.Contains(pitfalls, `"admin"`) {
		t.Fatalf("expected both case-sensitive selections in pitfalls.md, got:\n%s", pitfalls)
	}
	if strings.Count(pitfalls, "slot:pitfall:") < 2 {
		t.Fatalf("expected >=2 distinct pitfall slots in pitfalls.md, got:\n%s", pitfalls)
	}

	sessionLogBytes, err := os.ReadFile(filepath.Join(ws, ".agy-dart", "memory", "topics", "session-log.md"))
	if err != nil || !strings.Contains(string(sessionLogBytes), "vitest") {
		t.Fatalf("expected session-log.md preserved alongside pitfalls.md, err=%v content=%q", err, string(sessionLogBytes))
	}

	// Verify memory_distill_fp meta key was stored via store.KeyMemoryDistillFP.
	db, err := store.Open(pathutil.Abs(dbPath), store.MustExist, store.HookProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	fp, ok, err := store.GetMeta(db.Q, store.KeyMemoryDistillFP(identity.ConvID(convID)))
	if err != nil || !ok || fp.V == "" {
		t.Fatalf("expected stored memory_distill_fp meta key, ok=%v fp=%+v err=%v", ok, fp, err)
	}
}

func TestPostToolUseSummaryRedactsBeforeUTF8Truncation(t *testing.T) {
	ws := t.TempDir()
	dbPath := filepath.Join(ws, "ctx.db")
	dbInit, err := store.Open(pathutil.Abs(dbPath), store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	_ = dbInit.Close()

	convID := "conv-post-summary-boundary"
	env := config.MapEnv{
		Vars: map[string]string{
			"AGY_DART_DB_PATH":                          dbPath,
			"AGY_DART_DISABLE_STALL_WATCHDOG":           "1",
			"AGY_DART_TEST_DISABLE_DEFAULT_BRAIN_ROOTS": "1",
		},
		HomeDir: ws,
		CwdDir:  ws,
	}
	// CJK prefix places sk-ant-api03-... right across byte 200.
	secret := "sk-ant-api03-POSTTOOLSUMMARYBOUNDARY1234567890"
	header := "Checks: 0/1 passed, 1 failed " + strings.Repeat("测", 55) + " " + secret
	code, out, errStr := runHookJSON(t, PostToolUse, map[string]any{
		"conversationId": convID,
		"cwd":            ws,
		"tool_name":      "run_checks",
		"tool_input": map[string]any{
			"cwd":      ws,
			"commands": []map[string]any{{"name": "unit", "command": "TOKEN=" + secret + " node --test tests/a.test.js"}},
		},
		"tool_response": map[string]any{
			"output": header + "\n\n## [FAIL (exit 1)] unit\nAssertionError: failed with " + secret,
		},
	}, env)
	_ = assertSingleJSONLineZeroStderr(t, code, out, errStr)

	cp := v1227ReadCheckpoint(t, dbPath, convID)
	raw, err := json.Marshal(cp)
	if err != nil {
		t.Fatal(err)
	}
	if !utf8.Valid(raw) || strings.Contains(string(raw), "\uFFFD") {
		t.Fatalf("checkpoint summary corrupted UTF-8: %s", string(raw))
	}
	if strings.Contains(string(raw), "sk-an") {
		t.Fatalf("checkpoint leaked raw secret or prefix: %s", string(raw))
	}
}
