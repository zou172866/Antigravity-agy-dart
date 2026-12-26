package hooks

import (
	"path/filepath"
	"strings"
	"testing"

	"agy-dart/internal/config"
	"agy-dart/internal/identity"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/store"
)

func TestReview4MultiFailureTopLevelFieldsAndCamelCaseToolResponse(t *testing.T) {
	t.Run("two_failed_commands_populate_top_level_exit_and_excerpt", func(t *testing.T) {
		ws := t.TempDir()
		dbPath := filepath.Join(ws, "ctx.db")
		env := config.MapEnv{
			Vars: map[string]string{
				"AGY_DART_DB_PATH":                dbPath,
				"AGY_DART_IDLE_WAKEUP_GUARD":      "off",
				"AGY_DART_DISABLE_STALL_WATCHDOG": "1",
			},
			HomeDir: ws,
			CwdDir:  ws,
		}
		convID := "r4-p2-multi"
		receipt := "Checks: 0/2 passed, 2 failed\n\n## [FAIL (exit 7) 3ms] A\n$ node alpha.cjs\nError: APRICOT_731\n\n## [FAIL (exit 9) 4ms] B\n$ node beta.cjs\nError: BERRY_842"
		code, out, errStr := runHookJSON(t, PostToolUse, map[string]any{
			"conversation_id": convID,
			"cwd":             ws,
			"tool_name":       "run_checks",
			"tool_input": map[string]any{
				"cwd": ws,
				"commands": []any{
					map[string]any{"name": "A", "command": "node alpha.cjs"},
					map[string]any{"name": "B", "command": "node beta.cjs"},
				},
			},
			"tool_response": map[string]any{"output": receipt},
		}, env)
		assertSingleJSONLineZeroStderr(t, code, out, errStr)

		db, err := store.Open(pathutil.Abs(dbPath), store.MustExist, store.HookProfile)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = db.Close() }()
		cp, err := db.Checkpoint(identity.SessionID(convID))
		if err != nil {
			t.Fatal(err)
		}
		if cp.LastTest == nil {
			t.Fatal("expected LastTest recorded")
		}
		if cp.LastTest.ExitCode == nil || *cp.LastTest.ExitCode != 7 {
			t.Fatalf("expected top-level exitCode=7 from first failure, got %+v", cp.LastTest.ExitCode)
		}
		if !strings.Contains(cp.LastTest.FailureExcerpt, "APRICOT_731") {
			t.Fatalf("expected top-level failureExcerpt containing APRICOT_731, got %q", cp.LastTest.FailureExcerpt)
		}
		if len(cp.LastTest.UnresolvedFailures) != 2 {
			t.Fatalf("expected 2 unresolved failures, got %+v", cp.LastTest.UnresolvedFailures)
		}
	})

	t.Run("camelCase_toolCall_and_toolResponse_content", func(t *testing.T) {
		ws := t.TempDir()
		dbPath := filepath.Join(ws, "ctx.db")
		env := config.MapEnv{
			Vars: map[string]string{
				"AGY_DART_DB_PATH":                dbPath,
				"AGY_DART_IDLE_WAKEUP_GUARD":      "off",
				"AGY_DART_DISABLE_STALL_WATCHDOG": "1",
			},
			HomeDir: ws,
			CwdDir:  ws,
		}
		convID := "r4-p2c"
		receipt := "Checks: 0/1 passed, 1 failed\n\n## [FAIL (exit 7) 3ms] A\n$ node alpha.cjs\nError: APRICOT_731"
		code, out, errStr := runHookJSON(t, PostToolUse, map[string]any{
			"conversationId": convID,
			"cwd":            ws,
			"toolCall": map[string]any{
				"name": "run_checks",
				"args": map[string]any{"commands": []any{map[string]any{"name": "A", "command": "node alpha.cjs"}}},
			},
			"toolResponse": map[string]any{"content": receipt},
		}, env)
		assertSingleJSONLineZeroStderr(t, code, out, errStr)

		db, err := store.Open(pathutil.Abs(dbPath), store.MustExist, store.HookProfile)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = db.Close() }()
		cp, err := db.Checkpoint(identity.SessionID(convID))
		if err != nil {
			t.Fatal(err)
		}
		if cp.LastTest == nil || cp.LastTest.ExitCode == nil || *cp.LastTest.ExitCode != 7 || !strings.Contains(cp.LastTest.FailureExcerpt, "APRICOT_731") {
			t.Fatalf("unexpected LastTest for camelCase payload: %+v", cp.LastTest)
		}
	})
}
