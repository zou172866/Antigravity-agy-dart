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

func TestReview5PostToolUseRequiresPositivePassEvidence(t *testing.T) {
	cases := []struct {
		name      string
		toolName  string
		toolInput func(cwd string) map[string]any
		toolResp  map[string]any
		wantPass  bool
		wantCount int
	}{
		{
			name:     "run_checks_placeholder_is_error_false",
			toolName: "run_checks",
			toolInput: func(cwd string) map[string]any {
				return map[string]any{
					"commands":   []any{map[string]any{"name": "ALPHA", "command": "node alpha.cjs"}},
					"outputMode": "compact",
					"failFast":   false,
					"cwd":        cwd,
				}
			},
			toolResp: map[string]any{
				"output":   "Output saved to output.txt",
				"is_error": false,
			},
			wantPass:  false,
			wantCount: 1,
		},
		{
			name:     "run_checks_placeholder_outer_exit_zero_no_receipt",
			toolName: "run_checks",
			toolInput: func(cwd string) map[string]any {
				return map[string]any{
					"commands": []any{map[string]any{"name": "ALPHA", "command": "node alpha.cjs"}},
					"cwd":      cwd,
				}
			},
			toolResp: map[string]any{
				"output":   "Output saved to output.txt",
				"is_error": false,
				"exitCode": 0,
			},
			wantPass:  false,
			wantCount: 1,
		},
		{
			name:     "run_checks_header_omits_failed_suffix",
			toolName: "run_checks",
			toolInput: func(cwd string) map[string]any {
				return map[string]any{
					"commands": []any{
						map[string]any{"name": "ALPHA", "command": "node alpha.cjs"},
						map[string]any{"name": "BETA", "command": "node beta.cjs"},
					},
					"cwd": cwd,
				}
			},
			toolResp: map[string]any{
				"output":   "Checks: 1/2 passed (wall: 10ms)",
				"is_error": false,
			},
			wantPass:  false,
			wantCount: 2,
		},
		{
			name:     "run_checks_zero_total_header",
			toolName: "run_checks",
			toolInput: func(cwd string) map[string]any {
				return map[string]any{
					"commands": []any{map[string]any{"name": "ALPHA", "command": "node alpha.cjs"}},
					"cwd":      cwd,
				}
			},
			toolResp: map[string]any{
				"output":   "Checks: 0/0 passed (wall: 1ms)",
				"is_error": false,
			},
			wantPass:  false,
			wantCount: 1,
		},
		{
			name:     "run_checks_skipped_block_not_pass",
			toolName: "run_checks",
			toolInput: func(cwd string) map[string]any {
				return map[string]any{
					"commands": []any{map[string]any{"name": "ALPHA", "command": "node alpha.cjs"}},
					"cwd":      cwd,
				}
			},
			toolResp: map[string]any{
				"output":   "Checks: 1/1 passed (wall: 5ms)\n\n## [SKIPPED] ALPHA\n$ node alpha.cjs\n[NOT RUN]",
				"is_error": false,
			},
			wantPass:  false,
			wantCount: 1,
		},
		{
			name:     "run_checks_buried_header_after_placeholder",
			toolName: "run_checks",
			toolInput: func(cwd string) map[string]any {
				return map[string]any{
					"commands": []any{map[string]any{"name": "ALPHA", "command": "node alpha.cjs"}},
					"cwd":      cwd,
				}
			},
			toolResp: map[string]any{
				"output":   "Output saved to output.txt\nLog excerpt:\nChecks: 1/1 passed (wall: 10ms)",
				"is_error": false,
			},
			wantPass:  false,
			wantCount: 1,
		},
		{
			name:     "run_checks_header_only_count_mismatch",
			toolName: "run_checks",
			toolInput: func(cwd string) map[string]any {
				return map[string]any{
					"commands": []any{
						map[string]any{"name": "ALPHA", "command": "node alpha.cjs"},
						map[string]any{"name": "BETA", "command": "node beta.cjs"},
					},
					"cwd": cwd,
				}
			},
			toolResp: map[string]any{
				"output":   "Checks: 1/1 passed (wall: 10ms)",
				"is_error": false,
			},
			wantPass:  false,
			wantCount: 1,
		},
		{
			name:     "run_checks_verified_pass_clears_failure",
			toolName: "run_checks",
			toolInput: func(cwd string) map[string]any {
				return map[string]any{
					"commands": []any{map[string]any{"name": "ALPHA", "command": "node alpha.cjs"}},
					"cwd":      cwd,
				}
			},
			toolResp: map[string]any{
				"output":   "Checks: 1/1 passed (wall: 12ms)\n\n- [PASS 12ms] ALPHA (`node alpha.cjs`): ok",
				"is_error": false,
			},
			wantPass:  true,
			wantCount: 0,
		},
		{
			name:     "run_checks_header_only_full_pass_clears_failure",
			toolName: "run_checks",
			toolInput: func(cwd string) map[string]any {
				return map[string]any{
					"commands": []any{map[string]any{"name": "ALPHA", "command": "node alpha.cjs"}},
					"cwd":      cwd,
				}
			},
			toolResp: map[string]any{
				"output":   "Checks: 1/1 passed (wall: 12ms)",
				"is_error": false,
			},
			wantPass:  true,
			wantCount: 0,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tmp := t.TempDir()
			dbPath := filepath.Join(tmp, "context.db")
			env := config.MapEnv{
				Vars: map[string]string{
					"AGY_DART_DB_PATH":                dbPath,
					"AGY_DART_DISABLE_STALL_WATCHDOG": "1",
				},
				HomeDir: tmp,
				CwdDir:  tmp,
			}
			cid := "conv-r5-" + tc.name
			failReceipt := "Checks: 0/1 passed, 1 failed (wall: 10ms)\n\n## [FAIL (exit 7) 10ms] ALPHA\n$ node alpha.cjs\nError: APRICOT_731"
			code, _, errStr := runHookJSON(t, PostToolUse, map[string]any{
				"conversation_id": cid,
				"cwd":             tmp,
				"tool_name":       "run_checks",
				"tool_input": map[string]any{
					"commands": []any{map[string]any{"name": "ALPHA", "command": "node alpha.cjs"}},
					"cwd":      tmp,
				},
				"tool_response": map[string]any{"output": failReceipt, "is_error": false},
			}, env)
			if code != 0 || errStr != "" {
				t.Fatalf("seed fail hook rc=%d err=%q", code, errStr)
			}

			code, _, errStr = runHookJSON(t, PostToolUse, map[string]any{
				"conversation_id": cid,
				"cwd":             tmp,
				"tool_name":       tc.toolName,
				"tool_input":      tc.toolInput(tmp),
				"tool_response":   tc.toolResp,
			}, env)
			if code != 0 || errStr != "" {
				t.Fatalf("followup hook rc=%d err=%q", code, errStr)
			}

			db, err := store.Open(pathutil.Abs(dbPath), store.MustExist, store.ServerProfile)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			cp, err := db.Checkpoint(identity.SessionID(cid))
			if err != nil {
				t.Fatal(err)
			}
			lt := cp.LastTest
			if lt == nil {
				t.Fatalf("expected LastTest present")
			}
			if lt.OK != tc.wantPass {
				t.Fatalf("LastTest.OK=%v want %v: %+v", lt.OK, tc.wantPass, lt)
			}
			if lt.UnresolvedCount != tc.wantCount {
				t.Fatalf("UnresolvedCount=%d want %d: %+v", lt.UnresolvedCount, tc.wantCount, lt)
			}
			if !tc.wantPass {
				foundAlpha := false
				for _, f := range lt.UnresolvedFailures {
					if f.ExitCode != nil && *f.ExitCode == 7 && strings.Contains(f.FailureExcerpt, "APRICOT_731") {
						foundAlpha = true
						break
					}
				}
				if !foundAlpha {
					t.Fatalf("lost ALPHA exit=7 / APRICOT_731 failure details: %+v", lt)
				}
			}
		})
	}
}

func TestReview5PostToolUseApplyEditsPlaceholderPreservesFailure(t *testing.T) {
	tmp := t.TempDir()
	dbPath := filepath.Join(tmp, "context.db")
	env := config.MapEnv{
		Vars: map[string]string{
			"AGY_DART_DB_PATH":                dbPath,
			"AGY_DART_DISABLE_STALL_WATCHDOG": "1",
		},
		HomeDir: tmp,
		CwdDir:  tmp,
	}
	cid := "conv-r5-apply-edits"
	code, _, errStr := runHookJSON(t, PostToolUse, map[string]any{
		"conversation_id": cid,
		"cwd":             tmp,
		"tool_name":       "apply_edits",
		"tool_input": map[string]any{
			"edits":  []any{map[string]any{"path": "app.go"}},
			"verify": "go test ./...",
		},
		"tool_response": map[string]any{
			"output":   "Verify [FAIL in 12ms] `go test ./...`:\nError: PLUM_BUILD_FAIL",
			"is_error": false,
		},
	}, env)
	if code != 0 || errStr != "" {
		t.Fatalf("seed fail rc=%d err=%q", code, errStr)
	}

	for _, resp := range []map[string]any{
		{"output": "Output saved to output.txt", "is_error": false},
		{"output": "Output saved to output.txt", "is_error": false, "exitCode": 0},
	} {
		code, _, errStr = runHookJSON(t, PostToolUse, map[string]any{
			"conversation_id": cid,
			"cwd":             tmp,
			"tool_name":       "apply_edits",
			"tool_input": map[string]any{
				"edits":  []any{map[string]any{"path": "app.go"}},
				"verify": "go test ./...",
			},
			"tool_response": resp,
		}, env)
		if code != 0 || errStr != "" {
			t.Fatalf("placeholder rc=%d err=%q", code, errStr)
		}
	}

	db, err := store.Open(pathutil.Abs(dbPath), store.MustExist, store.ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	cp, err := db.Checkpoint(identity.SessionID(cid))
	if err != nil {
		t.Fatal(err)
	}
	if cp.LastTest == nil || cp.LastTest.OK || !strings.Contains(cp.LastTest.FailureExcerpt, "PLUM_BUILD_FAIL") {
		t.Fatalf("expected failed LastTest preserved, got %+v", cp.LastTest)
	}
}
