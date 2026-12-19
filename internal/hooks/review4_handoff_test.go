package hooks

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agy-dart/internal/config"
)

func TestPreInvocation_WhitespacePlaceholderAndTokenDropAnchor(t *testing.T) {
	cases := []struct {
		name string
		rows []string
	}{
		{
			name: "outer_whitespace_content_checkpoint",
			rows: []string{
				`{"step_index":1,"type":"USER_INPUT","content":"You may edit a.ts","created_at":"2026-12-10T01:00:00Z"}`,
				`{"step_index":2,"type":"CORTEX_STEP_TYPE_USER_INPUT","content":"  ","userInput":{"items":[{"text":"Do not edit a.ts"}]},"created_at":"2026-12-10T01:00:01Z"}`,
				`{"step_index":3,"type":"CHECKPOINT","compacted":true,"created_at":"2026-12-10T01:00:02Z"}`,
			},
		},
		{
			name: "userInput_whitespace_text_checkpoint",
			rows: []string{
				`{"step_index":1,"type":"USER_INPUT","content":"You may edit a.ts","created_at":"2026-12-10T01:00:00Z"}`,
				`{"step_index":2,"type":"CORTEX_STEP_TYPE_USER_INPUT","userInput":{"text":"  ","items":[{"text":"Do not edit a.ts"},{"type":"attachment","text":"You may edit a.ts"}]},"created_at":"2026-12-10T01:00:01Z"}`,
				`{"step_index":3,"type":"CHECKPOINT","compacted":true,"created_at":"2026-12-10T01:00:02Z"}`,
			},
		},
		{
			name: "userInput_whitespace_text_tokendrop",
			rows: []string{
				`{"step_index":1,"type":"USER_INPUT","content":"You may edit a.ts","created_at":"2026-12-10T01:00:00Z"}`,
				`{"step_index":2,"type":"CORTEX_STEP_TYPE_USER_INPUT","userInput":{"text":"  ","items":[{"text":"Do not edit a.ts"},{"type":"attachment","text":"You may edit a.ts"}]},"created_at":"2026-12-10T01:00:01Z"}`,
				`{"step_index":3,"type":"PLANNER_RESPONSE","model":"gemini-4-neon","input_tokens":155000,"cache_read_tokens":70000,"output_tokens":90,"created_at":"2026-12-10T01:00:02Z"}`,
				`{"step_index":4,"type":"PLANNER_RESPONSE","model":"gemini-4-neon","input_tokens":4500,"cache_read_tokens":80,"output_tokens":90,"created_at":"2026-12-10T01:00:03Z"}`,
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			ws := filepath.Join(home, "ws")
			convID := "conv-" + tc.name
			logDir := filepath.Join(home, ".gemini", "antigravity", "brain", convID, ".system_generated", "logs")
			if err := os.MkdirAll(ws, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(logDir, 0o755); err != nil {
				t.Fatal(err)
			}
			txPath := filepath.Join(logDir, "transcript.jsonl")
			if err := os.WriteFile(txPath, []byte(strings.Join(tc.rows, "\n")+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			t.Setenv("ANTIGRAVITY_GEMINI_DIR", filepath.Join(home, ".gemini"))
			t.Setenv("AGY_DART_TEST_DISABLE_DEFAULT_BRAIN_ROOTS", "0")

			env := config.MapEnv{
				Vars: map[string]string{
					"HOME":                              home,
					"USERPROFILE":                       home,
					"AGY_DART_DB_PATH":                  filepath.Join(home, ".agy-dart", "context.db"),
					"AGY_DART_POST_COMPACT_INJECT":      "1",
					"AGY_DART_POST_COMPACT_AUTO_INJECT": "1",
					"AGY_DART_IDLE_WAKEUP_GUARD":        "off",
					"AGY_DART_DISABLE_STALL_WATCHDOG":   "1",
					"ANTIGRAVITY_CONVERSATION_ID":       convID,
				},
				HomeDir: home,
				CwdDir:  ws,
			}

			code, out, errStr := runHookJSON(t, PreInvocation, map[string]any{
				"conversation_id": convID,
				"cwd":             ws,
				"invocationNum":   0,
			}, env)
			assertSingleJSONLineZeroStderr(t, code, out, errStr)
			if !strings.Contains(out, "Do not edit a.ts") || strings.Contains(out, "You may edit a.ts") {
				t.Fatalf("unexpected pre-invocation anchor: %s", out)
			}
		})
	}
}
