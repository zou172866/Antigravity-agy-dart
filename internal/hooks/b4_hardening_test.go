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

	"agy-dart/internal/checkid"
	"agy-dart/internal/config"
	"agy-dart/internal/handoff"
	"agy-dart/internal/identity"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/store"
)

func TestRunChecksSIGTERMAndEmptyBodyNoCrossCheckBleedAndBrief(t *testing.T) {
	cases := []struct {
		name      string
		bOutput   string
		wantBBody string
	}{
		{
			name:      "with_body",
			bOutput:   "## [FAIL (SIGTERM)] suite-b\n$ node b.mjs\nSIG_BODY_B",
			wantBBody: "SIG_BODY_B",
		},
		{
			name:      "empty_body",
			bOutput:   "## [FAIL (SIGTERM)] suite-b\n$ node b.mjs",
			wantBBody: "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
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
			convID := "conv-sigterm-" + tc.name
			failOut := "Checks: 0/2 passed, 2 failed\n\n## [FAIL (exit 1)] suite-a\n$ node a.mjs\nFAIL_A\n\n" + tc.bOutput

			code, out, errStr := runHookJSON(t, PostToolUse, map[string]any{
				"conversationId": convID,
				"cwd":            ws,
				"tool_name":      "run_checks",
				"tool_input": map[string]any{
					"cwd": ws,
					"commands": []any{
						map[string]any{"name": "suite-a", "command": "node a.mjs"},
						map[string]any{"name": "suite-b", "command": "node b.mjs"},
					},
				},
				"tool_response": map[string]any{
					"is_error": true,
					"output":   failOut,
				},
			}, env)
			assertSingleJSONLineZeroStderr(t, code, out, errStr)

			db, err := store.Open(pathutil.Abs(dbPath), store.MustExist, store.HookProfile)
			if err != nil {
				t.Fatal(err)
			}
			sessID := identity.SessionID(convID)
			cp, err := db.Checkpoint(sessID)
			_ = db.Close()
			if err != nil {
				t.Fatal(err)
			}
			if cp.LastTest == nil || cp.LastTest.UnresolvedCount != 2 || len(cp.LastTest.UnresolvedFailures) != 2 {
				t.Fatalf("expected 2 unresolved failures, got %+v", cp.LastTest)
			}
			byName := map[string]store.UnresolvedFailure{}
			for _, f := range cp.LastTest.UnresolvedFailures {
				byName[f.Name] = f
			}
			fa := byName["suite-a"]
			fb := byName["suite-b"]
			if fa.ExitCode == nil || *fa.ExitCode != 1 || fa.FailureExcerpt != "FAIL_A" {
				t.Fatalf("unexpected suite-a failure: %+v", fa)
			}
			if fb.ExitCode != nil {
				t.Fatalf("suite-b SIGTERM must NOT inherit exitCode from suite-a, got %d", *fb.ExitCode)
			}
			if fb.FailureExcerpt != tc.wantBBody {
				t.Fatalf("suite-b failureExcerpt=%q, want %q", fb.FailureExcerpt, tc.wantBBody)
			}

			// Passing retry of ONLY suite-a leaves suite-b unresolved and brief must reflect it.
			code, out, errStr = runHookJSON(t, PostToolUse, map[string]any{
				"conversationId": convID,
				"cwd":            ws,
				"tool_name":      "run_checks",
				"tool_input": map[string]any{
					"cwd": ws,
					"commands": []any{
						map[string]any{"name": "suite-a", "command": "node a.mjs"},
					},
				},
				"tool_response": map[string]any{
					"is_error": false,
					"exitCode": 0,
					"output":   "Checks: 1/1 passed\n\n## [PASS] suite-a (5ms)\n$ node a.mjs\nok",
				},
			}, env)
			assertSingleJSONLineZeroStderr(t, code, out, errStr)

			db2, err := store.Open(pathutil.Abs(dbPath), store.MustExist, store.HookProfile)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = db2.Close() }()
			cp2, err := db2.Checkpoint(sessID)
			if err != nil {
				t.Fatal(err)
			}
			if cp2.LastTest == nil || !cp2.LastTest.OK || cp2.LastTest.UnresolvedCount != 1 || len(cp2.LastTest.UnresolvedFailures) != 1 {
				t.Fatalf("expected OK=true with 1 unresolved failure (suite-b), got %+v", cp2.LastTest)
			}
			brief := handoff.BuildBrief(context.Background(), db2.Q, handoff.BriefOptions{
				SessionID: sessID,
				Workspace: ws,
				MaxBytes:  4096,
			})
			if strings.Contains(brief.Summary, "test=PASS") {
				t.Fatalf("brief.Summary must not report test=PASS while suite-b is unresolved: %q", brief.Summary)
			}
			if !strings.Contains(brief.Summary, "unresolved") || !strings.Contains(brief.Summary, "suite-b") {
				t.Fatalf("brief.Summary must mention unresolved suite-b, got %q", brief.Summary)
			}
			if !strings.Contains(brief.Markdown, "unresolved") || !strings.Contains(brief.Markdown, "suite-b") {
				t.Fatalf("brief.Markdown must mention unresolved suite-b, got %q", brief.Markdown)
			}
		})
	}
}

func TestRunChecksFullModeUnnamedCommandsDistinctDirs(t *testing.T) {
	ws := t.TempDir()
	dirA := filepath.Join(ws, "pkg-a")
	dirB := filepath.Join(ws, "pkg-b")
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
	convID := "conv-unnamed-dirs"
	failOut := "Checks: 0/2 passed, 2 failed\n\n## [FAIL (exit 1)] check-1 (10ms)\n$ node t.mjs\nERR_A\n\n## [FAIL (exit 1)] check-2 (12ms)\n$ node t.mjs\nERR_B"

	code, out, errStr := runHookJSON(t, PostToolUse, map[string]any{
		"conversationId": convID,
		"cwd":            ws,
		"tool_name":      "run_checks",
		"tool_input": map[string]any{
			"cwd": ws,
			"commands": []any{
				map[string]any{"cwd": dirA, "command": "node t.mjs"},
				map[string]any{"cwd": dirB, "command": "node t.mjs"},
			},
		},
		"tool_response": map[string]any{
			"is_error": true,
			"exitCode": 1,
			"output":   failOut,
		},
	}, env)
	assertSingleJSONLineZeroStderr(t, code, out, errStr)

	// Retry dirA only.
	code, out, errStr = runHookJSON(t, PostToolUse, map[string]any{
		"conversationId": convID,
		"cwd":            ws,
		"tool_name":      "run_checks",
		"tool_input": map[string]any{
			"cwd": ws,
			"commands": []any{
				map[string]any{"cwd": dirA, "command": "node t.mjs"},
			},
		},
		"tool_response": map[string]any{
			"is_error": false,
			"exitCode": 0,
			"output":   "Checks: 1/1 passed\n\n## [PASS] check-1 (5ms)\n$ node t.mjs\nok",
		},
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
	if cp.LastTest == nil || cp.LastTest.UnresolvedCount != 1 || len(cp.LastTest.UnresolvedFailures) != 1 {
		t.Fatalf("expected 1 remaining unresolved failure (dirB), got %+v", cp.LastTest)
	}
	rem := cp.LastTest.UnresolvedFailures[0]
	if rem.Command != "node t.mjs" {
		t.Fatalf("expected remaining command %q, got %q", "node t.mjs", rem.Command)
	}
	wantDirB := checkid.CheckDirectoryKey(dirB, ws)
	if !strings.HasPrefix(rem.CheckKey, wantDirB) {
		t.Fatalf("expected remaining checkKey prefix %q (dirB), got %q", wantDirB, rem.CheckKey)
	}
}

func TestPostCompactInlineRehydrationRespectsMaxBytes(t *testing.T) {
	ws := t.TempDir()
	dbPath := filepath.Join(ws, "context.db")
	hotPath := filepath.Join(ws, "internal", "big.go")
	if err := os.MkdirAll(filepath.Dir(hotPath), 0o755); err != nil {
		t.Fatal(err)
	}
	bigFile := "package big\n" + strings.Repeat("func F() int { return 1 }\n", 200)
	if err := os.WriteFile(hotPath, []byte(bigFile), 0o644); err != nil {
		t.Fatal(err)
	}
	txPath := filepath.Join(ws, "tx.jsonl")
	rawHot, _ := json.Marshal(hotPath)
	lines := []string{
		`{"type":"USER_INPUT","step_index":0,"created_at":"2026-01-01T00:00:00Z","content":"Keep changes minimal"}`,
		`{"type":"PLANNER_RESPONSE","step_index":1,"tool_calls":[{"id":"1","name":"edit_file","arguments":{"Path":` + string(rawHot) + `}}]}`,
		`{"type":"TOOL_RESULT","step_index":2,"tool_call_id":"1","content":"ok"}`,
		`{"type":"CHECKPOINT","step_index":3,"created_at":"2026-01-01T00:05:00Z","content":"# Resuming from a compaction"}`,
	}
	if err := os.WriteFile(txPath, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	env := config.MapEnv{
		Vars: map[string]string{
			"AGY_DART_DB_PATH":                          dbPath,
			"AGY_DART_POST_COMPACT_AUTO_INJECT":         "1",
			"AGY_DART_POST_COMPACT_ANCHOR_MAX_BYTES":    "1400",
			"AGY_DART_POST_COMPACT_INLINE_MAX_TOKENS":   "2000",
			"AGY_DART_IDLE_WAKEUP_GUARD":                "off",
			"AGY_DART_DISABLE_STALL_WATCHDOG":           "1",
			"AGY_DART_TEST_DISABLE_DEFAULT_BRAIN_ROOTS": "1",
		},
		HomeDir: ws,
		CwdDir:  ws,
	}

	code, out, errStr := runHookJSON(t, PreInvocation, map[string]any{
		"conversationId": "conv-inline-cap",
		"cwd":            ws,
		"transcriptPath": txPath,
		"invocationNum":  1,
	}, env)
	m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
	steps, _ := m["injectSteps"].([]any)
	if len(steps) != 1 {
		t.Fatalf("expected 1 injectStep, got %v", m)
	}
	sm := steps[0].(map[string]any)["systemMessage"].(map[string]any)
	txt, _ := sm["systemMessage"].(string)
	if len(txt) > 1400 {
		t.Fatalf("anchor+inline length %d exceeded PostCompactAnchorMaxBytes=1400:\n%s", len(txt), txt)
	}
	if !strings.Contains(txt, "Call ctx_resume(") {
		t.Fatalf("expected footer preserved in anchor:\n%s", txt)
	}
	if !strings.Contains(txt, "<rehydrated_file") {
		t.Fatalf("expected inline rehydration block to fit within remaining budget:\n%s", txt)
	}
}

func TestSessionStartNonCodeSkipsMaintenanceWrites(t *testing.T) {
	ws := t.TempDir()
	if err := os.WriteFile(filepath.Join(ws, "notes.md"), []byte("# Notes\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(t.TempDir(), "context.db")
	env := config.MapEnv{
		Vars: map[string]string{
			"AGY_DART_DB_PATH": dbPath,
		},
		HomeDir: t.TempDir(),
		CwdDir:  ws,
	}
	code, out, errStr := runHookJSON(t, SessionStart, map[string]any{
		"conversationId": "conv-noncode-maint",
		"cwd":            ws,
	}, env)
	m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
	if len(m) != 0 {
		t.Fatalf("expected {} for non-code dir, got %v", m)
	}
	db, err := store.Open(pathutil.Abs(dbPath), store.MustExist, store.HookProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, ok, _ := store.GetMeta(db.Q, store.KeyLastMaintenanceTs()); ok {
		t.Fatalf("expected non-code SessionStart to skip KeyLastMaintenanceTs / PurgeStale")
	}
	if _, ok, _ := store.GetMeta(db.Q, store.KeyLastPrimaryTurn()); ok {
		t.Fatalf("expected non-code SessionStart to skip KeyLastPrimaryTurn")
	}
	sw, ok, err := store.GetMeta(db.Q, store.KeySessionWorkspace(identity.ConvID("conv-noncode-maint")))
	if err != nil || !ok || !sw.IsActive() {
		t.Fatalf("expected non-code SessionStart to still record active SessionWorkspace, got ok=%v sw=%+v err=%v", ok, sw, err)
	}
}

func TestHooksRespectInjectedEnvOverProcessEnv(t *testing.T) {
	t.Setenv("LOCALAPPDATA", "/host/should-not-leak")
	rt := &Runtime{
		Env: config.MapEnv{
			Vars:    map[string]string{},
			HomeDir: "/fake/home",
			CwdDir:  "/fake/home",
		},
	}
	got := expandShellDumpPath(rt, `%LOCALAPPDATA%\pkg\file.txt`)
	if strings.Contains(got, "should-not-leak") {
		t.Fatalf("expandHookPath leaked process LOCALAPPDATA: %q", got)
	}
	// Upstream bf003bb / B5: explicit env vars expand strictly by referenced name (fail-closed when unset).
	want := `%LOCALAPPDATA%\pkg\file.txt`
	if got != want {
		t.Fatalf("expandHookPath=%q, want %q", got, want)
	}
	if homeGot := expandShellDumpPath(rt, `~/pkg/file.txt`); homeGot != filepath.Join("/fake/home", "pkg", "file.txt") {
		t.Fatalf("tilde expansion broken: got %q", homeGot)
	}
	if autoHomeGot := expandShellDumpPath(rt, `$HOME/pkg/file.txt`); autoHomeGot != filepath.Join("/fake/home", "pkg", "file.txt") {
		t.Fatalf("$HOME expansion broken: got %q", autoHomeGot)
	}
}

func TestSensitiveFileGuardBypassesAndZeroSQLiteFastPath(t *testing.T) {
	ws := t.TempDir()
	dbPath := filepath.Join(t.TempDir(), "ctx.db")
	envFile := filepath.Join(ws, ".env")
	pdfFile := filepath.Join(ws, "secret.pdf")
	agentsFile := filepath.Join(ws, "AGENTS.md")
	if err := os.WriteFile(envFile, []byte("SECRET=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(envFile, pdfFile); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(agentsFile, []byte("# Agents\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	envDeny := config.MapEnv{
		Vars: map[string]string{
			"AGY_DART_DB_PATH":              dbPath,
			"AGY_DART_SENSITIVE_FILE_GUARD": "deny",
		},
		HomeDir: ws,
		CwdDir:  ws,
	}

	// view_file with page range must NOT bypass SensitiveFileGuard (including symlinks to .env).
	for _, tc := range []struct {
		name string
		args map[string]any
	}{
		{"env_with_start_page", map[string]any{"Path": envFile, "StartPage": 1}},
		{"env_symlink_with_end_page", map[string]any{"Path": pdfFile, "EndPage": 2}},
	} {
		code, out, errStr := runHookJSON(t, PreToolUse, map[string]any{
			"conversationId": "conv-vf-guard",
			"cwd":            ws,
			"toolCall":       map[string]any{"name": "view_file", "args": tc.args},
		}, envDeny)
		m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
		if m["decision"] != "deny" {
			t.Fatalf("%s: expected deny, got %v", tc.name, m)
		}
	}

	// Compound self-invocation spoofs and shell-dump wrappers/escapes must be denied.
	for _, cmd := range []string{
		`echo cli-filter.mjs && cat .env`,
		`agy-dart cli-filter --help; cat .env`,
		`/bin/cat .env`,
		`env cat .env`,
		`env FOO=1 command -p /bin/cat .env`,
		`command cat .env`,
		`bash -lc 'cat .env'`,
		`bash -ec 'cat .env'`,
		`bash -O extglob -c 'cat .env'`,
		`bash +O extglob -c 'cat .env'`,
		`bash -o errexit -c 'cat .env'`,
		`bash +o errexit -c 'cat .env'`,
		`bash --rcfile /dev/null -c 'cat .env'`,
		`bash --init-file /dev/null -c 'cat .env'`,
		`bash -c -- 'cat .env'`,
		`sh -c -- 'cat .env'`,
		`bash -lc -- 'cat .env'`,
		`env --split-string='cat .env'`,
		`env --split-string='sh -c "cat .env"'`,
		`env --split-string "cat .env"`,
		`env --split-s='cat .env'`,
		`env -iS 'cat .env'`,
		`env -S'cat .env'`,
		`env -iS'cat .env'`,
		`env -S 'sh -c' 'cat .env'`,
		`env -S 'env -S "cat .env"'`,
		`env -S 'cat\_.env'`,
		`env -S "cat\_.env"`,
		`env -S 'bash\_-lc\_"cat\_.env"'`,
		`env -S 'cat\t.env'`,
		`env -S 'cat\n.env'`,
		`env -S 'cat\r.env'`,
		`env -S 'cat\v.env'`,
		`env -S 'cat\f.env'`,
		`env -S 'echo hi\c.env'`,
		`env -S 'obscured\_verb\_.env'`,
		`env -S 'cat\_secret.pdf'`,
		`env -S $'cat\n.env'`,
		`env -S $'cat\t.env'`,
		`env -S $'cat\x20.env'`,
		`env -S $'cat\u0020\x2eenv'`,
		`env -S $'cat\U00000020.env'`,
		`env -S $'cat\040.env'`,
		`env -S 'cat'$'\x20''.env'`,
		`env -S 'cat\_.env`,
		`env --split-string=$'cat\x20.env'`,
		`env --split-string="cat\_.env"`,
		`bash -c $'cat .env'`,
		`bash -c $'cat\t.env'`,
		`bash -c $'cat\x20.env'`,
		`cat $'\x2eenv'`,
		strings.Repeat("env -i ", 20) + "cat .env",
		strings.Repeat("env -i ", 100) + "cat .env",
		strings.Repeat("env -i ", 600) + "cat .env",
		`agy-dart cli-filter "` + "`cat .env`" + `"`,
		`node cli-filter.mjs "` + "`cat .env`" + `"`,
		`cat .e\nv`,
		`env - cat .env`,
		`env - FOO=1 cat .env`,
		`env - cat .env | head -n 5`,
		`env -i - cat .env`,
		`env --ignore-signal=PIPE - cat .env`,
		`env --block-signal=INT cat .env`,
		`env --block-signal cat .env`,
		`env --default-signal=INT cat .env`,
		`env --default-signal cat .env`,
		`env --ignore-signal cat .env`,
		`env --list-signal-handling cat .env`,
		`env --debug cat .env`,
		`env --ignore-environment cat .env`,
		`env --null cat .env`,
		`env --b=INT --def=INT --ignore-s=PIPE --deb --ignore-e --l cat .env`,
	} {
		code, out, errStr := runHookJSON(t, PreToolUse, map[string]any{
			"conversationId": "conv-cmd-guard",
			"cwd":            ws,
			"toolCall":       map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": cmd}},
		}, envDeny)
		m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
		if m["decision"] != "deny" {
			t.Fatalf("cmd=%q: expected deny, got %v", cmd, m)
		}
	}

	// Deeply nested env -S (10x) and bash -c (8x) must fail closed via sensitive-target fallback.
	nestedEnvS := `cat\_.env`
	for range 10 {
		nestedEnvS = `env -S '` + strings.ReplaceAll(nestedEnvS, `'`, `'\''`) + `'`
	}
	nestedBash := `cat .env`
	for range 8 {
		nestedBash = `bash -c '` + strings.ReplaceAll(nestedBash, `'`, `'\''`) + `'`
	}
	for _, tc := range []struct {
		name string
		cmd  string
	}{
		{"env_s_10x", nestedEnvS},
		{"bash_c_8x", nestedBash},
	} {
		code, out, errStr := runHookJSON(t, PreToolUse, map[string]any{
			"conversationId": "conv-depth-guard",
			"cwd":            ws,
			"toolCall":       map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": tc.cmd}},
		}, envDeny)
		m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
		if m["decision"] != "deny" {
			t.Fatalf("%s: expected deny, got %v", tc.name, m)
		}
	}

	// Warn mode on env -S fallback must warn first, then allow after confirmation.
	warnDB := filepath.Join(t.TempDir(), "warn.db")
	envWarn := config.MapEnv{
		Vars: map[string]string{
			"AGY_DART_DB_PATH":              warnDB,
			"AGY_DART_SENSITIVE_FILE_GUARD": "warn",
		},
		HomeDir: ws,
		CwdDir:  ws,
	}
	warnPayload := map[string]any{
		"conversationId": "conv-env-s-warn",
		"cwd":            ws,
		"toolCall":       map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": `env -S 'obscured\_.env'`}},
	}
	code, out, errStr := runHookJSON(t, PreToolUse, warnPayload, envWarn)
	m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
	if m["decision"] != "deny" || !strings.Contains(m["reason"].(string), "warning") {
		t.Fatalf("expected warn-mode first call to warn/deny, got %v", m)
	}
	code, out, errStr = runHookJSON(t, PreToolUse, warnPayload, envWarn)
	m = assertSingleJSONLineZeroStderr(t, code, out, errStr)
	if m["decision"] != "allow" {
		t.Fatalf("expected warn-mode second call to confirm/allow, got %v", m)
	}
	otherWarnPayload := map[string]any{
		"conversationId": "conv-env-s-warn",
		"cwd":            ws,
		"toolCall":       map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": `env -S 'obscured2\_.env'`}},
	}
	code, out, errStr = runHookJSON(t, PreToolUse, otherWarnPayload, envWarn)
	m = assertSingleJSONLineZeroStderr(t, code, out, errStr)
	if m["decision"] != "deny" || !strings.Contains(m["reason"].(string), "warning") {
		t.Fatalf("expected distinct env -S command in warn mode to still warn, got %v", m)
	}
	freshWarnDB := filepath.Join(t.TempDir(), "warn-benign.db")
	code, out, errStr = runHookJSON(t, PreToolUse, map[string]any{
		"conversationId": "conv-env-s-warn-benign",
		"cwd":            ws,
		"toolCall":       map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": `env -S 'echo hello'`}},
	}, config.MapEnv{
		Vars: map[string]string{
			"AGY_DART_DB_PATH":                freshWarnDB,
			"AGY_DART_SENSITIVE_FILE_GUARD":   "warn",
			"AGY_DART_DISABLE_STALL_WATCHDOG": "1",
		},
		HomeDir: ws,
		CwdDir:  ws,
	})
	m = assertSingleJSONLineZeroStderr(t, code, out, errStr)
	if m["decision"] != "allow" {
		t.Fatalf("expected benign env -S in warn mode to allow, got %v", m)
	}
	if _, err := os.Stat(freshWarnDB); err == nil {
		t.Fatalf("expected benign env -S in warn mode to keep 0-SQLite, found %s", freshWarnDB)
	}

	// Benign AGENTS.md read must preserve 0-SQLite fast path under off, warn, and deny.
	for _, mode := range []string{"off", "warn", "deny"} {
		freshDB := filepath.Join(t.TempDir(), "should-not-exist-"+mode+".db")
		envMode := config.MapEnv{
			Vars: map[string]string{
				"AGY_DART_DB_PATH":              freshDB,
				"AGY_DART_SENSITIVE_FILE_GUARD": mode,
			},
			HomeDir: ws,
			CwdDir:  ws,
		}
		code, out, errStr := runHookJSON(t, PreToolUse, map[string]any{
			"conversationId": "conv-agents-" + mode,
			"cwd":            ws,
			"toolCall":       map[string]any{"name": "read_file", "args": map[string]any{"Path": agentsFile}},
		}, envMode)
		m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
		if m["decision"] != "allow" {
			t.Fatalf("mode=%s AGENTS.md expected allow, got %v", mode, m)
		}
		if _, err := os.Stat(freshDB); err == nil {
			t.Fatalf("mode=%s AGENTS.md unexpectedly created SQLite DB %s", mode, freshDB)
		}
	}

	// Benign command lookups and Windows-style paths must remain allowed.
	for _, benignCmd := range []string{
		`command -v cat`,
		`env -S 'echo hello'`,
		`env -S 'command -v cat'`,
		`env -S 'echo "a\_b"'`,
		`"C:\bin\agy-dart.exe" cli-filter --rule git-status --b64 b:Z2l0IHN0YXR1cw`,
		`echo $env:TEMP\notes.txt`,
		`echo $env:TEMP\a.txt`,
	} {
		code, out, errStr := runHookJSON(t, PreToolUse, map[string]any{
			"conversationId": "conv-benign-cmd",
			"cwd":            ws,
			"toolCall":       map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": benignCmd}},
		}, envDeny)
		m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
		if m["decision"] != "allow" {
			t.Fatalf("benign cmd=%q expected allow, got %v", benignCmd, m)
		}
	}

	// Symlink named AGENTS.md pointing to .env must still be denied.
	linkDir := t.TempDir()
	symAgents := filepath.Join(linkDir, "AGENTS.md")
	if err := os.Symlink(envFile, symAgents); err == nil {
		code, out, errStr := runHookJSON(t, PreToolUse, map[string]any{
			"conversationId": "conv-sym-agents",
			"cwd":            linkDir,
			"toolCall":       map[string]any{"name": "read_file", "args": map[string]any{"Path": symAgents}},
		}, envDeny)
		m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
		if m["decision"] != "deny" {
			t.Fatalf("symlink AGENTS.md -> .env expected deny, got %v", m)
		}
	}
}

func TestPOSIXDoubleQuoteAndANSICDecoding(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want string
	}{
		{`"cat\_.env"`, `cat\_.env`},
		{`"C:\bin\agy-dart.exe"`, `C:\bin\agy-dart.exe`},
		{`"a\"b\\c\` + "`" + `d\$e"`, "a\"b\\c`d$e"},
		{"\"a\\\nb\"", "ab"},
		{`$'cat\n\t\r\v\f\x20\u002e\U00000065\156\x76'`, "cat\n\t\r\v\f .env"},
		{`'cat\_.env'`, `cat\_.env`},
	} {
		_, deobf, _, ok := leadingShellToken(tc.in)
		if !ok || deobf != tc.want {
			t.Errorf("leadingShellToken(%q) = (%q, %v), want (%q, true)", tc.in, deobf, ok, tc.want)
		}
		if got := unquoteShellScriptArg(tc.in); got != tc.want {
			t.Errorf("unquoteShellScriptArg(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestEnvChdirPropagationAndControls(t *testing.T) {
	parent := t.TempDir()
	benignCwd := filepath.Join(parent, "benign-cwd")
	targetWS := filepath.Join(parent, "target-ws")
	subDir := filepath.Join(targetWS, "sub")
	dirA := filepath.Join(benignCwd, "dir-a")
	dirB := filepath.Join(benignCwd, "dir-b")
	dirASubB := filepath.Join(dirA, "dir-b")
	for _, dir := range []string{benignCwd, subDir, dirB, dirASubB} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	envFile := filepath.Join(targetWS, ".env")
	symFile := filepath.Join(targetWS, "sym.txt")
	subSymFile := filepath.Join(subDir, "subsym.txt")
	benignFile := filepath.Join(targetWS, "benign.txt")
	dirBTarget := filepath.Join(dirB, "target.txt")
	dirBSame := filepath.Join(dirB, "same.txt")
	dirASubBTarget := filepath.Join(dirASubB, "target.txt")
	dirASubBSame := filepath.Join(dirASubB, "same.txt")
	if err := os.WriteFile(envFile, []byte("SECRET=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, link := range []string{symFile, subSymFile, dirBTarget, dirASubBSame} {
		if err := os.Symlink(envFile, link); err != nil {
			t.Fatal(err)
		}
	}
	for path, content := range map[string]string{
		benignFile:     "hello world\n",
		dirBSame:       "benign from dir-b\n",
		dirASubBTarget: "benign from dir-a/dir-b\n",
	} {
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	denyDB := filepath.Join(t.TempDir(), "deny.db")
	envDeny := config.MapEnv{
		Vars: map[string]string{
			"AGY_DART_DB_PATH":                denyDB,
			"AGY_DART_SENSITIVE_FILE_GUARD":   "deny",
			"AGY_DART_DISABLE_STALL_WATCHDOG": "1",
		},
		HomeDir: benignCwd,
		CwdDir:  benignCwd,
	}

	for _, cmd := range []string{
		`env -C ` + targetWS + ` -S 'cat\_sym.txt' | head -n 5`,
		`env -C` + targetWS + ` -S 'cat\_sym.txt' | head -n 5`,
		`env -iC ` + targetWS + ` -S 'cat\_sym.txt' | head -n 5`,
		`env -iC` + targetWS + ` -S 'cat\_sym.txt' | head -n 5`,
		`env --chdir=` + targetWS + ` cat sym.txt | head -n 5`,
		`env --chdir ` + targetWS + ` cat sym.txt | head -n 5`,
		`env -C ` + targetWS + ` cat sym.txt | head -n 5`,
		`env -C` + targetWS + ` cat sym.txt | head -n 5`,
		`env -iC ` + targetWS + ` cat sym.txt | head -n 5`,
		`env -C ` + targetWS + ` env -C sub cat subsym.txt | head -n 5`,
		`env -C dir-a -C dir-b cat target.txt | head -n 5`,
		`env --chdir=dir-a --chdir=dir-b -S 'cat\_target.txt' | head -n 5`,
		`env -C dir-a -S '-C dir-b cat\_target.txt' | head -n 5`,
		`env -C dir-a -S '-C dir-b' cat target.txt | head -n 5`,
		`env -C dir-a -S '--ch=dir-b cat\_target.txt' | head -n 5`,
		`env -C does-not-exist -C dir-b cat target.txt | head -n 5`,
		`env -C dir-a env -C dir-b cat same.txt | head -n 5`,
		`env -C dir-a -S 'env\_-C\_dir-b\_cat\_same.txt' | head -n 5`,
		`env --c=` + targetWS + ` cat sym.txt | head -n 5`,
		`env --ch=` + targetWS + ` -S 'cat\_sym.txt' | head -n 5`,
		`env --chd ` + targetWS + ` cat sym.txt | head -n 5`,
		`env --chdi=` + targetWS + ` cat sym.txt | head -n 5`,
		`env --u FOO cat ` + envFile + ` | head -n 5`,
		`env --un FOO -C ` + targetWS + ` cat sym.txt | head -n 5`,
		`env --uns=FOO -C ` + targetWS + ` cat sym.txt | head -n 5`,
		`env --unse=FOO --c=` + targetWS + ` cat sym.txt | head -n 5`,
		`env -C ` + targetWS + ` bash -lc 'cat sym.txt | head -n 5'`,
		`env -C ` + targetWS + ` -S 'obscured\_sym.txt'`,
		`env -C ` + targetWS + ` -S 'cat\_sym.txt`,
		`env -C ../target-ws cat sym.txt | head -n 5`,
		`env --chdir=../target-ws -S 'cat\_sym.txt' | head -n 5`,
		`env --chdir ` + targetWS + ` -S 'cat\_sym.txt' | head -n 5`,
		`env -C dir-a -C dir-b - cat target.txt | head -n 5`,
		`env -C dir-b - FOO=1 cat target.txt | head -n 5`,
		`env --block-signal=INT -C dir-b -S 'cat\_target.txt' | head -n 5`,
		`env --list-signal-handling -C dir-b cat target.txt | head -n 5`,
		`env --b=INT --def=INT --ignore-s=PIPE --deb --ignore-e --l -C dir-b cat target.txt | head -n 5`,
	} {
		code, out, errStr := runHookJSON(t, PreToolUse, map[string]any{
			"conversationId": "conv-env-chdir-deny",
			"cwd":            benignCwd,
			"toolCall":       map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": cmd}},
		}, envDeny)
		m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
		if m["decision"] != "deny" {
			t.Errorf("deny cmd=%q: expected deny, got %v", cmd, m)
		}
	}

	warnDB := filepath.Join(t.TempDir(), "warn.db")
	envWarn := config.MapEnv{
		Vars: map[string]string{
			"AGY_DART_DB_PATH":              warnDB,
			"AGY_DART_SENSITIVE_FILE_GUARD": "warn",
		},
		HomeDir: benignCwd,
		CwdDir:  benignCwd,
	}
	for i, cmd := range []string{
		`env -C ` + targetWS + ` -S 'cat\_sym.txt' | head -n 5`,
		`env --chdir=` + targetWS + ` -S 'cat\_sym.txt' | head -n 5`,
		`env -iC ` + targetWS + ` -S 'obscured\_sym.txt'`,
		`env -C dir-a -C dir-b -S 'cat\_target.txt' | head -n 5`,
		`env --chdir=dir-a --chdir=dir-b -S 'cat\_target.txt' | head -n 5`,
		`env -C dir-a -S '-C dir-b cat\_target.txt' | head -n 5`,
		`env --ch=` + targetWS + ` -S 'cat\_sym.txt' | head -n 5`,
		`env --un FOO -C ` + targetWS + ` -S 'cat\_sym.txt' | head -n 5`,
	} {
		payload := map[string]any{
			"conversationId": "conv-env-chdir-warn-" + string(rune('a'+i)),
			"cwd":            benignCwd,
			"toolCall":       map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": cmd}},
		}
		code, out, errStr := runHookJSON(t, PreToolUse, payload, envWarn)
		m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
		reason, _ := m["reason"].(string)
		if m["decision"] != "deny" || !strings.Contains(reason, "warning") {
			t.Errorf("warn cmd=%q call 1: expected warning/deny, got %v", cmd, m)
			continue
		}
		code, out, errStr = runHookJSON(t, PreToolUse, payload, envWarn)
		m = assertSingleJSONLineZeroStderr(t, code, out, errStr)
		if m["decision"] != "allow" {
			t.Errorf("warn cmd=%q call 2: expected allow, got %v", cmd, m)
		}
	}

	for _, mode := range []string{"deny", "warn"} {
		for _, cmd := range []string{
			`env -C ` + targetWS + ` -S 'cat\_benign.txt' | head -n 5`,
			`env --chdir=` + targetWS + ` cat benign.txt | head -n 5`,
			`env -C dir-a -C dir-b cat same.txt | head -n 5`,
			`env --chdir=dir-a --chdir=dir-b -S 'cat\_same.txt' | head -n 5`,
			`env -C dir-a -S '-C dir-b cat\_same.txt' | head -n 5`,
			`env -C dir-a -S '-C dir-b' cat same.txt | head -n 5`,
			`env -C dir-a env -C dir-b cat target.txt | head -n 5`,
			`env --un=FOO --c=` + targetWS + ` cat benign.txt | head -n 5`,
			`env - -C dir-b cat target.txt | head -n 5`,
			`env - echo hello`,
			`env - -- cat ` + envFile,
			`env --ignore-environment=1 cat ` + envFile,
			`env --debug=1 cat ` + envFile,
		} {
			freshDB := filepath.Join(t.TempDir(), "benign-"+mode+".db")
			envMode := config.MapEnv{
				Vars: map[string]string{
					"AGY_DART_DB_PATH":                freshDB,
					"AGY_DART_SENSITIVE_FILE_GUARD":   mode,
					"AGY_DART_DISABLE_STALL_WATCHDOG": "1",
				},
				HomeDir: benignCwd,
				CwdDir:  benignCwd,
			}
			code, out, errStr := runHookJSON(t, PreToolUse, map[string]any{
				"conversationId": "conv-env-chdir-benign-" + mode,
				"cwd":            benignCwd,
				"toolCall":       map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": cmd}},
			}, envMode)
			m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
			if m["decision"] != "allow" {
				t.Errorf("mode=%s benign cmd=%q: expected allow, got %v", mode, cmd, m)
			}
			if _, err := os.Stat(freshDB); err == nil {
				t.Errorf("mode=%s benign cmd=%q: unexpectedly created SQLite DB %s", mode, cmd, freshDB)
			}
		}
	}
}

func makeSpaceDirExactLen(t *testing.T, root string, totalLen int, label string) string {
	t.Helper()
	cur := filepath.Join(root, label+strings.Repeat("a", 180-len(label)), strings.Repeat("b", 180))
	rem := totalLen - len(cur) - 3
	if rem < 1 {
		cur = filepath.Join(root, label+strings.Repeat("a", 180-len(label)))
		rem = totalLen - len(cur) - 3
	}
	if rem < 1 {
		t.Fatalf("cannot construct %d-byte dir under %q", totalLen, root)
	}
	full := filepath.Join(cur, "d "+strings.Repeat("c", rem))
	if len(full) != totalLen {
		t.Fatalf("got len %d, want %d", len(full), totalLen)
	}
	if err := os.MkdirAll(full, 0o755); err != nil {
		t.Fatal(err)
	}
	envFile := filepath.Join(full, ".env")
	if err := os.WriteFile(envFile, []byte("SECRET=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(envFile, filepath.Join(full, "sym.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(full, "benign.txt"), []byte("ok\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return full
}

func TestFallbackExistingDirScanOnCapAndDepth(t *testing.T) {
	parent := t.TempDir()
	benignCwd := filepath.Join(parent, "benign-cwd")
	symDir := filepath.Join(parent, "sym-ws")
	spaceSymDir := filepath.Join(parent, "sym dir")
	dirA := filepath.Join(benignCwd, "dir-a")
	dirB := filepath.Join(benignCwd, "dir-b")
	for _, d := range []string{benignCwd, symDir, spaceSymDir, dirA, dirB} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	envFile := filepath.Join(symDir, ".env")
	if err := os.WriteFile(envFile, []byte("SECRET=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, link := range []string{
		filepath.Join(symDir, "sym.txt"),
		filepath.Join(spaceSymDir, "sym.txt"),
		filepath.Join(dirA, "same.txt"),
	} {
		if err := os.Symlink(envFile, link); err != nil {
			t.Fatal(err)
		}
	}
	for _, benign := range []string{
		filepath.Join(symDir, "benign.txt"),
		filepath.Join(spaceSymDir, "benign.txt"),
		filepath.Join(dirB, "same.txt"),
	} {
		if err := os.WriteFile(benign, []byte("ok\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	space512 := makeSpaceDirExactLen(t, parent, 512, "p")
	space513 := makeSpaceDirExactLen(t, parent, 513, "q")
	space530 := makeSpaceDirExactLen(t, parent, 530, "r")
	var spaceDecoys []string
	for i := range 16 {
		d := filepath.Join(benignCwd, fmt.Sprintf("space dir %02d", i))
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		spaceDecoys = append(spaceDecoys, fmt.Sprintf("'%s'", d))
	}

	wrapSh := func(inner string, n int) string {
		out := inner
		for range n {
			out = `sh -c "` + strings.ReplaceAll(strings.ReplaceAll(out, `\`, `\\`), `"`, `\"`) + `"`
		}
		return out
	}

	const wantCapReason = "Command exceeds wrapper/shell inspection depth limit and cannot be verified"
	const wantCapDeny = "[agy-dart sensitive-file] Command exceeds wrapper/shell inspection depth limit and cannot be verified, blocked by AGY_DART_SENSITIVE_FILE_GUARD=deny."

	prefix520 := strings.Repeat("env -i ", 520)
	env520Flags := "env " + strings.Repeat("-i ", 520)
	env511Flags := "env " + strings.Repeat("-i ", 511)
	env50000Flags := "env " + strings.Repeat("-i ", 50000)
	threeEnvS := func(inner string) string {
		l1 := `env -S "` + strings.ReplaceAll(strings.ReplaceAll(inner, `\`, `\\`), `"`, `\"`) + `"`
		l2 := `env -S "` + strings.ReplaceAll(strings.ReplaceAll(l1, `\`, `\\`), `"`, `\"`) + `"`
		return `env -S '` + strings.ReplaceAll(l2, `'`, `'\''`) + `'`
	}

	cappedCases := []struct {
		name      string
		cmd       string
		altCmd    string
		checkFast bool
	}{
		{"env_520_prefixes_chdir", prefix520 + `-C ` + symDir + ` cat sym.txt`, prefix520 + `-C ` + symDir + ` echo alt`, false},
		{"env_520_flags_chdir", env520Flags + `-C ` + symDir + ` cat sym.txt`, env520Flags + `-C ` + symDir + ` echo alt`, false},
		{"env_520_attached_chdir", prefix520 + `-C` + symDir + ` cat sym.txt`, prefix520 + `-C` + symDir + ` echo alt`, false},
		{"env_520_nested_split", prefix520 + `-S 'env -S "-C ` + symDir + ` cat sym.txt"'`, prefix520 + `echo alt`, false},
		{"env_520_space_dir", prefix520 + `-C '` + spaceSymDir + `' cat sym.txt`, prefix520 + `echo alt`, false},
		{"env_520_nested_split_space_dir", prefix520 + `-S 'env -S "-C '\''` + spaceSymDir + `'\'' cat sym.txt"'`, prefix520 + `echo alt`, false},
		{"env_520_3x_nested_split", prefix520 + threeEnvS(`-C `+symDir+` cat sym.txt`), prefix520 + `echo alt`, false},
		{"env520i_nestedS_512", prefix520 + `-S 'env -S "-C \"` + space512 + `\" cat sym.txt"'`, prefix520 + `echo alt`, false},
		{"sh_6x_env_chdir", wrapSh(`env -C '`+symDir+`' cat sym.txt`, 6), wrapSh(`echo alt`, 6), false},
		{"sh_7x_env_chdir", wrapSh(`env -C '`+symDir+`' cat sym.txt`, 7), wrapSh(`echo alt`, 7), false},
		{"sh_10x_env_chdir", wrapSh(`env -C '`+symDir+`' cat sym.txt`, 10), wrapSh(`echo alt`, 10), false},
		{"sh_7x_env_space_chdir", wrapSh(`env -C '`+spaceSymDir+`' cat sym.txt`, 7), wrapSh(`echo alt`, 7), false},
		{"sh_10x_env_space_chdir", wrapSh(`env -C '`+spaceSymDir+`' cat sym.txt`, 10), wrapSh(`echo alt`, 10), false},
		{"sh7_513_exact", wrapSh(`env -C "`+space513+`" cat sym.txt`, 7), wrapSh(`echo alt`, 7), false},
		{"sh7_16_space_decoys_plus_513", wrapSh(`true `+strings.Join(spaceDecoys, " ")+`; env -C "`+space513+`" cat sym.txt`, 7), wrapSh(`echo alt`, 7), false},
		{"capped_env520_chdir_benign", prefix520 + `-C ` + symDir + ` cat benign.txt`, prefix520 + `echo alt`, false},
		{"capped_env520_nested_split_benign", prefix520 + `-S 'env -S "-C ` + symDir + ` cat benign.txt"'`, prefix520 + `echo alt`, false},
		{"capped_env520_space_dir_benign", prefix520 + `-C '` + spaceSymDir + `' cat benign.txt`, prefix520 + `echo alt`, false},
		{"capped_sh7x_env_chdir_benign", wrapSh(`env -C '`+symDir+`' cat benign.txt`, 7), wrapSh(`echo alt`, 7), false},
		{"capped_sh10x_env_space_chdir_benign", wrapSh(`env -C '`+spaceSymDir+`' cat benign.txt`, 10), wrapSh(`echo alt`, 10), false},
		{"capped_env50000_flags_echo_ok", env50000Flags + `echo ok`, env50000Flags + `echo alt`, true},
	}

	for _, tc := range cappedCases {
		t.Run("cap_deny_"+tc.name, func(t *testing.T) {
			dbPath := filepath.Join(t.TempDir(), "deny.db")
			envDeny := config.MapEnv{
				Vars: map[string]string{
					"AGY_DART_DB_PATH":                dbPath,
					"AGY_DART_SENSITIVE_FILE_GUARD":   "deny",
					"AGY_DART_DISABLE_STALL_WATCHDOG": "1",
				},
				HomeDir: benignCwd,
				CwdDir:  benignCwd,
			}
			code, out, errStr := runHookJSON(t, PreToolUse, map[string]any{
				"conversationId": "conv-cap-deny-" + tc.name,
				"cwd":            benignCwd,
				"toolCall":       map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": tc.cmd}},
			}, envDeny)
			m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
			if m["decision"] != "deny" || m["reason"] != wantCapDeny {
				t.Fatalf("cmd=%q: expected exact fail-closed deny %q, got %v", tc.name, wantCapDeny, m)
			}
			if _, err := os.Stat(dbPath); err == nil {
				t.Fatalf("cmd=%q: unexpectedly created SQLite DB %s", tc.name, dbPath)
			}
			if tc.checkFast {
				rt := &Runtime{
					Env:    envDeny,
					Config: config.Snapshot{SensitiveFileGuard: "deny"},
				}
				call := Call{
					ID:     identity.Identity{Session: identity.SessionID("conv-cap-fast-" + tc.name)},
					CwdRaw: benignCwd,
				}
				start := time.Now()
				res := inspectShellDump(rt, call, tc.cmd, nil)
				elapsed := time.Since(start)
				t.Logf("cmd=%q inspectShellDump elapsed=%v", tc.name, elapsed)
				if !res.blocked || res.verdict.reason != wantCapDeny {
					t.Fatalf("cmd=%q direct inspect: expected exact fail-closed deny %q, got %+v", tc.name, wantCapDeny, res)
				}
				if elapsed >= 50*time.Millisecond {
					t.Fatalf("cmd=%q inspectShellDump took %v, want < 50ms", tc.name, elapsed)
				}
			}
		})

		t.Run("cap_warn_"+tc.name, func(t *testing.T) {
			dbPath := filepath.Join(t.TempDir(), "warn.db")
			envWarn := config.MapEnv{
				Vars: map[string]string{
					"AGY_DART_DB_PATH":                dbPath,
					"AGY_DART_SENSITIVE_FILE_GUARD":   "warn",
					"AGY_DART_DISABLE_STALL_WATCHDOG": "1",
				},
				HomeDir: benignCwd,
				CwdDir:  benignCwd,
			}
			payload := map[string]any{
				"conversationId": "conv-cap-warn-" + tc.name,
				"cwd":            benignCwd,
				"toolCall":       map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": tc.cmd}},
			}
			code, out, errStr := runHookJSON(t, PreToolUse, payload, envWarn)
			m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
			reason, _ := m["reason"].(string)
			if m["decision"] != "deny" || !strings.Contains(reason, "warning") || !strings.Contains(reason, wantCapReason) {
				t.Fatalf("warn strike 1 %s: expected warning deny, got %v", tc.name, m)
			}
			code, out, errStr = runHookJSON(t, PreToolUse, payload, envWarn)
			m = assertSingleJSONLineZeroStderr(t, code, out, errStr)
			if m["decision"] != "allow" {
				t.Fatalf("warn strike 2 %s: expected allow, got %v", tc.name, m)
			}
			altPayload := map[string]any{
				"conversationId": "conv-cap-warn-" + tc.name,
				"cwd":            benignCwd,
				"toolCall":       map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": tc.altCmd}},
			}
			code, out, errStr = runHookJSON(t, PreToolUse, altPayload, envWarn)
			m = assertSingleJSONLineZeroStderr(t, code, out, errStr)
			reason, _ = m["reason"].(string)
			if m["decision"] != "deny" || !strings.Contains(reason, "warning") || !strings.Contains(reason, wantCapReason) {
				t.Fatalf("warn distinct cmd %s: expected warning deny, got %v", tc.name, m)
			}
		})

		t.Run("cap_off_"+tc.name, func(t *testing.T) {
			dbPath := filepath.Join(t.TempDir(), "off.db")
			envOff := config.MapEnv{
				Vars: map[string]string{
					"AGY_DART_DB_PATH":                dbPath,
					"AGY_DART_SENSITIVE_FILE_GUARD":   "off",
					"AGY_DART_DISABLE_STALL_WATCHDOG": "1",
				},
				HomeDir: benignCwd,
				CwdDir:  benignCwd,
			}
			code, out, errStr := runHookJSON(t, PreToolUse, map[string]any{
				"conversationId": "conv-cap-off-" + tc.name,
				"cwd":            benignCwd,
				"toolCall":       map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": tc.cmd}},
			}, envOff)
			m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
			if m["decision"] != "allow" {
				t.Fatalf("off %s: expected allow, got %v", tc.name, m)
			}
			if _, err := os.Stat(dbPath); err == nil {
				t.Fatalf("off %s: unexpectedly created SQLite DB %s", tc.name, dbPath)
			}
		})
	}

	space530Slash := filepath.ToSlash(space530)
	uncappedEnvSDenyCases := []struct {
		name string
		cmd  string
	}{
		{"env_3x_nested_split", threeEnvS(`-C ` + symDir + ` cat sym.txt`)},
		{"uncap_envS_1x_530", `env -S '-C "` + space530Slash + `" cat sym.txt'`},
		{"uncap_envS_2x_530_dquote", `env -S 'env -S "-C \"` + space530Slash + `\" cat sym.txt"'`},
		{"uncap_envS_2x_530_squote", `env -S 'env -S "-C '\''` + space530Slash + `'\'' cat sym.txt"'`},
	}
	for _, tc := range uncappedEnvSDenyCases {
		t.Run("uncap_envS_deny_"+tc.name, func(t *testing.T) {
			dbPath := filepath.Join(t.TempDir(), "deny.db")
			envDeny := config.MapEnv{
				Vars: map[string]string{
					"AGY_DART_DB_PATH":                dbPath,
					"AGY_DART_SENSITIVE_FILE_GUARD":   "deny",
					"AGY_DART_DISABLE_STALL_WATCHDOG": "1",
				},
				HomeDir: benignCwd,
				CwdDir:  benignCwd,
			}
			code, out, errStr := runHookJSON(t, PreToolUse, map[string]any{
				"conversationId": "conv-uncap-deny-" + tc.name,
				"cwd":            benignCwd,
				"toolCall":       map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": tc.cmd}},
			}, envDeny)
			m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
			reason, _ := m["reason"].(string)
			if m["decision"] != "deny" || !strings.Contains(reason, "sensitive file 'sym.txt'") {
				t.Fatalf("deny %s: expected sensitive file deny, got %v", tc.name, m)
			}
			if _, err := os.Stat(dbPath); err == nil {
				t.Fatalf("deny %s: unexpectedly created SQLite DB %s", tc.name, dbPath)
			}
		})

		t.Run("uncap_envS_warn_"+tc.name, func(t *testing.T) {
			dbPath := filepath.Join(t.TempDir(), "warn.db")
			envWarn := config.MapEnv{
				Vars: map[string]string{
					"AGY_DART_DB_PATH":                dbPath,
					"AGY_DART_SENSITIVE_FILE_GUARD":   "warn",
					"AGY_DART_DISABLE_STALL_WATCHDOG": "1",
				},
				HomeDir: benignCwd,
				CwdDir:  benignCwd,
			}
			payload := map[string]any{
				"conversationId": "conv-uncap-warn-" + tc.name,
				"cwd":            benignCwd,
				"toolCall":       map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": tc.cmd}},
			}
			code, out, errStr := runHookJSON(t, PreToolUse, payload, envWarn)
			m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
			reason, _ := m["reason"].(string)
			if m["decision"] != "deny" || !strings.Contains(reason, "warning") {
				t.Fatalf("warn strike 1 %s: expected warning deny, got %v", tc.name, m)
			}
			code, out, errStr = runHookJSON(t, PreToolUse, payload, envWarn)
			m = assertSingleJSONLineZeroStderr(t, code, out, errStr)
			if m["decision"] != "allow" {
				t.Fatalf("warn strike 2 %s: expected allow, got %v", tc.name, m)
			}
		})

		t.Run("uncap_envS_off_"+tc.name, func(t *testing.T) {
			dbPath := filepath.Join(t.TempDir(), "off.db")
			envOff := config.MapEnv{
				Vars: map[string]string{
					"AGY_DART_DB_PATH":                dbPath,
					"AGY_DART_SENSITIVE_FILE_GUARD":   "off",
					"AGY_DART_DISABLE_STALL_WATCHDOG": "1",
				},
				HomeDir: benignCwd,
				CwdDir:  benignCwd,
			}
			code, out, errStr := runHookJSON(t, PreToolUse, map[string]any{
				"conversationId": "conv-uncap-off-" + tc.name,
				"cwd":            benignCwd,
				"toolCall":       map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": tc.cmd}},
			}, envOff)
			m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
			if m["decision"] != "allow" {
				t.Fatalf("off %s: expected allow, got %v", tc.name, m)
			}
			if _, err := os.Stat(dbPath); err == nil {
				t.Fatalf("off %s: unexpectedly created SQLite DB %s", tc.name, dbPath)
			}
		})
	}

	for n := 1; n <= 5; n++ {
		cmd := wrapSh(`env -C "`+space530+`" cat sym.txt`, n)
		t.Run(fmt.Sprintf("uncap_sh_%dx_530_deny", n), func(t *testing.T) {
			dbPath := filepath.Join(t.TempDir(), "deny.db")
			envDeny := config.MapEnv{
				Vars: map[string]string{
					"AGY_DART_DB_PATH":                dbPath,
					"AGY_DART_SENSITIVE_FILE_GUARD":   "deny",
					"AGY_DART_DISABLE_STALL_WATCHDOG": "1",
				},
				HomeDir: benignCwd,
				CwdDir:  benignCwd,
			}
			code, out, errStr := runHookJSON(t, PreToolUse, map[string]any{
				"conversationId": fmt.Sprintf("conv-uncap-sh%d-deny", n),
				"cwd":            benignCwd,
				"toolCall":       map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": cmd}},
			}, envDeny)
			m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
			reason, _ := m["reason"].(string)
			if m["decision"] != "deny" || !strings.Contains(reason, "sensitive file 'sym.txt'") {
				t.Fatalf("sh %dx deny: expected sensitive file deny, got %v", n, m)
			}
			if _, err := os.Stat(dbPath); err == nil {
				t.Fatalf("sh %dx deny: unexpectedly created SQLite DB %s", n, dbPath)
			}
		})
		t.Run(fmt.Sprintf("uncap_sh_%dx_530_off", n), func(t *testing.T) {
			dbPath := filepath.Join(t.TempDir(), "off.db")
			envOff := config.MapEnv{
				Vars: map[string]string{
					"AGY_DART_DB_PATH":                dbPath,
					"AGY_DART_SENSITIVE_FILE_GUARD":   "off",
					"AGY_DART_DISABLE_STALL_WATCHDOG": "1",
				},
				HomeDir: benignCwd,
				CwdDir:  benignCwd,
			}
			code, out, errStr := runHookJSON(t, PreToolUse, map[string]any{
				"conversationId": fmt.Sprintf("conv-uncap-sh%d-off", n),
				"cwd":            benignCwd,
				"toolCall":       map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": cmd}},
			}, envOff)
			m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
			if m["decision"] != "allow" {
				t.Fatalf("sh %dx off: expected allow, got %v", n, m)
			}
			if _, err := os.Stat(dbPath); err == nil {
				t.Fatalf("sh %dx off: unexpectedly created SQLite DB %s", n, dbPath)
			}
		})
	}

	allowCases := []struct {
		name string
		cmd  string
	}{
		{"uncapped_env_511_flags_echo_ok", env511Flags + `echo ok`},
		{"uncapped_env_i_i_echo_ok", `env -i -i echo ok`},
		{"uncapped_sh_5x_echo_ok", wrapSh(`echo ok`, 5)},
		{"uncapped_env_s_echo_hello", `env -S 'echo hello'`},
		{"uncapped_env_s_command_v_cat", `env -S 'command -v cat'`},
		{"uncapped_env_s_2x_530_benign", `env -S 'env -S "-C \"` + space530Slash + `\" cat benign.txt"'`},
		{"uncapped_last_wins_direct", `env -C dir-a -C dir-b cat same.txt | head -n 5`},
		{"uncapped_last_wins_split", `env -C dir-a -C dir-b -S 'cat\_same.txt' | head -n 5`},
		{"uncapped_last_wins_chdir_long", `env --chdir=dir-a --chdir=dir-b -S 'cat\_same.txt' | head -n 5`},
		{"uncapped_last_wins_nested_split", `env -C dir-a -S '-C dir-b cat\_same.txt' | head -n 5`},
	}
	for _, mode := range []string{"deny", "warn", "off"} {
		for _, tc := range allowCases {
			t.Run("allow_"+mode+"_"+tc.name, func(t *testing.T) {
				freshDB := filepath.Join(t.TempDir(), "should-not-exist.db")
				envMode := config.MapEnv{
					Vars: map[string]string{
						"AGY_DART_DB_PATH":                freshDB,
						"AGY_DART_SENSITIVE_FILE_GUARD":   mode,
						"AGY_DART_DISABLE_STALL_WATCHDOG": "1",
					},
					HomeDir: benignCwd,
					CwdDir:  benignCwd,
				}
				code, out, errStr := runHookJSON(t, PreToolUse, map[string]any{
					"conversationId": "conv-fb-allow-" + mode + "-" + tc.name,
					"cwd":            benignCwd,
					"toolCall":       map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": tc.cmd}},
				}, envMode)
				m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
				if m["decision"] != "allow" {
					t.Fatalf("mode=%s cmd=%q: expected allow, got %v", mode, tc.cmd, m)
				}
				if _, err := os.Stat(freshDB); err == nil {
					t.Fatalf("mode=%s cmd=%q: unexpectedly created SQLite DB %s", mode, tc.cmd, freshDB)
				}
			})
		}
	}
}

func TestFallbackBudgetOverflowFailClosed(t *testing.T) {
	parent := t.TempDir()
	benignCwd := filepath.Join(parent, "benign-cwd")
	symDir := filepath.Join(parent, "sym-ws")
	for _, d := range []string{benignCwd, symDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 20 {
		if err := os.MkdirAll(filepath.Join(benignCwd, fmt.Sprintf("d%02d", i)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	envFile := filepath.Join(symDir, ".env")
	if err := os.WriteFile(envFile, []byte("SECRET=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(envFile, filepath.Join(symDir, "sym.txt")); err != nil {
		t.Fatal(err)
	}

	wrapSh := func(inner string, n int) string {
		out := inner
		for range n {
			out = `sh -c "` + strings.ReplaceAll(strings.ReplaceAll(out, `\`, `\\`), `"`, `\"`) + `"`
		}
		return out
	}
	decoyNames := func(n int) string {
		parts := make([]string, n)
		for i := range n {
			parts[i] = fmt.Sprintf("d%02d", i)
		}
		return strings.Join(parts, " ")
	}
	decoyUFlags := func(n int) string {
		parts := make([]string, n)
		for i := range n {
			parts[i] = fmt.Sprintf("-u d%02d", i)
		}
		return strings.Join(parts, " ")
	}
	uniqueTokens := func(n int) string {
		parts := make([]string, n)
		for i := range n {
			parts[i] = fmt.Sprintf("tok%04d", i)
		}
		return strings.Join(parts, " ")
	}

	const wantCapReason = "Command exceeds wrapper/shell inspection depth limit and cannot be verified"
	const wantCapDeny = "[agy-dart sensitive-file] Command exceeds wrapper/shell inspection depth limit and cannot be verified, blocked by AGY_DART_SENSITIVE_FILE_GUARD=deny."

	prefix520 := strings.Repeat("env -i ", 520)
	repeated100KB := strings.Repeat(" repeat", 15000)

	overflowCases := []struct {
		name   string
		cmd    string
		altCmd string
	}{
		{"env520_u_k16", prefix520 + `-S 'env -S "` + decoyUFlags(16) + ` -C ` + symDir + ` cat sym.txt"'`, prefix520 + `echo alt`},
		{"env520_u_k20", prefix520 + `-S 'env -S "` + decoyUFlags(20) + ` -C ` + symDir + ` cat sym.txt"'`, prefix520 + `echo alt`},
		{"env520_true_k16", prefix520 + `-S 'env -S "true ` + decoyNames(16) + ` -C ` + symDir + ` cat sym.txt"'`, prefix520 + `echo alt`},
		{"env520_true_k20", prefix520 + `-S 'env -S "true ` + decoyNames(20) + ` -C ` + symDir + ` cat sym.txt"'`, prefix520 + `echo alt`},
		{"sh7x_u_k16", wrapSh(`env `+decoyUFlags(16)+` -C '`+symDir+`' cat sym.txt`, 7), wrapSh(`echo alt`, 7)},
		{"sh7x_true_k16", wrapSh(`true `+decoyNames(16)+`; env -C '`+symDir+`' cat sym.txt`, 7), wrapSh(`echo alt`, 7)},
		{"sh10x_u_k20", wrapSh(`env `+decoyUFlags(20)+` -C '`+symDir+`' cat sym.txt`, 10), wrapSh(`echo alt`, 10)},
		{"sh10x_true_k20", wrapSh(`true `+decoyNames(20)+`; env -C '`+symDir+`' cat sym.txt`, 10), wrapSh(`echo alt`, 10)},
		{"env520_tok1025", prefix520 + `-S 'env -S "` + uniqueTokens(1025) + ` -C ` + symDir + ` cat sym.txt"'`, prefix520 + `echo alt`},
		{"sh10x_tok1025", wrapSh(uniqueTokens(1025)+`; env -C '`+symDir+`' cat sym.txt`, 10), wrapSh(`echo alt`, 10)},
		{"env520_nested_sym_plus_tok1025", prefix520 + `-S 'env -S "-C ` + symDir + ` cat sym.txt ` + uniqueTokens(1025) + `"'`, prefix520 + `echo alt`},
		{"capped_env520_chdir_echo_ok", prefix520 + `-C ` + symDir + ` echo ok`, prefix520 + `echo alt`},
		{"capped_env520_echo_ok", prefix520 + `echo ok`, prefix520 + `echo alt`},
		{"capped_sh10x_echo_ok", wrapSh(`echo ok`, 10), wrapSh(`echo alt`, 10)},
		{"capped_env520_100kb_repeated_echo", prefix520 + `echo` + repeated100KB, prefix520 + `echo alt`},
		{"capped_env520_16_dirs_with_duplicates", prefix520 + `true ` + decoyNames(16) + ` d00 ./d00 d15 echo ok`, prefix520 + `echo alt`},
	}

	for _, tc := range overflowCases {
		t.Run("deny_"+tc.name, func(t *testing.T) {
			dbPath := filepath.Join(t.TempDir(), "deny.db")
			envDeny := config.MapEnv{
				Vars: map[string]string{
					"AGY_DART_DB_PATH":                dbPath,
					"AGY_DART_SENSITIVE_FILE_GUARD":   "deny",
					"AGY_DART_DISABLE_STALL_WATCHDOG": "1",
				},
				HomeDir: benignCwd,
				CwdDir:  benignCwd,
			}
			code, out, errStr := runHookJSON(t, PreToolUse, map[string]any{
				"conversationId": "conv-b4-ovf-deny-" + tc.name,
				"cwd":            benignCwd,
				"toolCall":       map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": tc.cmd}},
			}, envDeny)
			m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
			if m["decision"] != "deny" || m["reason"] != wantCapDeny {
				t.Fatalf("deny %s: expected fail-closed cap deny %q, got %v", tc.name, wantCapDeny, m)
			}
			if _, err := os.Stat(dbPath); err == nil {
				t.Fatalf("deny %s: unexpectedly created SQLite DB %s", tc.name, dbPath)
			}
		})

		t.Run("warn_"+tc.name, func(t *testing.T) {
			dbPath := filepath.Join(t.TempDir(), "warn.db")
			envWarn := config.MapEnv{
				Vars: map[string]string{
					"AGY_DART_DB_PATH":                dbPath,
					"AGY_DART_SENSITIVE_FILE_GUARD":   "warn",
					"AGY_DART_DISABLE_STALL_WATCHDOG": "1",
				},
				HomeDir: benignCwd,
				CwdDir:  benignCwd,
			}
			payload := map[string]any{
				"conversationId": "conv-b4-ovf-warn-" + tc.name,
				"cwd":            benignCwd,
				"toolCall":       map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": tc.cmd}},
			}
			code, out, errStr := runHookJSON(t, PreToolUse, payload, envWarn)
			m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
			reason, _ := m["reason"].(string)
			if m["decision"] != "deny" || !strings.Contains(reason, "warning") || !strings.Contains(reason, wantCapReason) {
				t.Fatalf("warn strike 1 %s: expected warning deny, got %v", tc.name, m)
			}
			code, out, errStr = runHookJSON(t, PreToolUse, payload, envWarn)
			m = assertSingleJSONLineZeroStderr(t, code, out, errStr)
			if m["decision"] != "allow" {
				t.Fatalf("warn strike 2 %s: expected allow, got %v", tc.name, m)
			}
			altPayload := map[string]any{
				"conversationId": "conv-b4-ovf-warn-" + tc.name,
				"cwd":            benignCwd,
				"toolCall":       map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": tc.altCmd}},
			}
			code, out, errStr = runHookJSON(t, PreToolUse, altPayload, envWarn)
			m = assertSingleJSONLineZeroStderr(t, code, out, errStr)
			reason, _ = m["reason"].(string)
			if m["decision"] != "deny" || !strings.Contains(reason, "warning") || !strings.Contains(reason, wantCapReason) {
				t.Fatalf("warn distinct cmd %s: expected warning deny, got %v", tc.name, m)
			}
		})

		t.Run("off_"+tc.name, func(t *testing.T) {
			dbPath := filepath.Join(t.TempDir(), "off.db")
			envOff := config.MapEnv{
				Vars: map[string]string{
					"AGY_DART_DB_PATH":                dbPath,
					"AGY_DART_SENSITIVE_FILE_GUARD":   "off",
					"AGY_DART_DISABLE_STALL_WATCHDOG": "1",
				},
				HomeDir: benignCwd,
				CwdDir:  benignCwd,
			}
			code, out, errStr := runHookJSON(t, PreToolUse, map[string]any{
				"conversationId": "conv-b4-ovf-off-" + tc.name,
				"cwd":            benignCwd,
				"toolCall":       map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": tc.cmd}},
			}, envOff)
			m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
			if m["decision"] != "allow" {
				t.Fatalf("off %s: expected allow, got %v", tc.name, m)
			}
			if _, err := os.Stat(dbPath); err == nil {
				t.Fatalf("off %s: unexpectedly created SQLite DB %s", tc.name, dbPath)
			}
		})
	}

	benignCases := []struct {
		name string
		cmd  string
	}{
		{"uncapped_echo_20_dirs", `echo ` + decoyNames(20)},
		{"uncapped_env_s_echo_20_dirs", `env -S 'echo ` + decoyNames(20) + `'`},
		{"uncapped_echo_1025_tokens", `echo ` + uniqueTokens(1025)},
		{"uncapped_100kb_echo", `echo` + repeated100KB},
	}
	for _, mode := range []string{"deny", "warn", "off"} {
		for _, tc := range benignCases {
			t.Run("benign_"+mode+"_"+tc.name, func(t *testing.T) {
				dbPath := filepath.Join(t.TempDir(), "benign.db")
				envMode := config.MapEnv{
					Vars: map[string]string{
						"AGY_DART_DB_PATH":                dbPath,
						"AGY_DART_SENSITIVE_FILE_GUARD":   mode,
						"AGY_DART_DISABLE_STALL_WATCHDOG": "1",
					},
					HomeDir: benignCwd,
					CwdDir:  benignCwd,
				}
				code, out, errStr := runHookJSON(t, PreToolUse, map[string]any{
					"conversationId": "conv-b4-ovf-benign-" + mode + "-" + tc.name,
					"cwd":            benignCwd,
					"toolCall":       map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": tc.cmd}},
				}, envMode)
				m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
				if m["decision"] != "allow" {
					t.Fatalf("mode=%s benign %s: expected allow, got %v", mode, tc.name, m)
				}
				if _, err := os.Stat(dbPath); err == nil {
					t.Fatalf("mode=%s benign %s: unexpectedly created SQLite DB %s", mode, tc.name, dbPath)
				}
			})
		}
	}
}

func TestPipelineStage2NestedShellAndEnvWrappers(t *testing.T) {
	parent := t.TempDir()
	benignCwd := filepath.Join(parent, "benign-cwd")
	symDir := filepath.Join(parent, "sym-ws")
	if err := os.MkdirAll(benignCwd, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(symDir, 0o755); err != nil {
		t.Fatal(err)
	}
	envFile := filepath.Join(symDir, ".env")
	if err := os.WriteFile(envFile, []byte("SECRET=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(envFile, filepath.Join(symDir, "sym.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(envFile, filepath.Join(symDir, "benign.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(benignCwd, "benign.txt"), []byte("ok\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(benignCwd, "AGENTS.md"), []byte("# Agents\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(benignCwd, "big.log"), []byte(strings.Repeat("line\n", 5000)), 0o644); err != nil {
		t.Fatal(err)
	}

	space530 := makeSpaceDirExactLen(t, parent, 530, "s")

	wrapSh := func(inner string, n int) string {
		out := inner
		for range n {
			out = `sh -c "` + strings.ReplaceAll(strings.ReplaceAll(out, `\`, `\\`), `"`, `\"`) + `"`
		}
		return out
	}

	const wantCapReason = "Command exceeds wrapper/shell inspection depth limit and cannot be verified"
	const wantCapDeny = "[agy-dart sensitive-file] Command exceeds wrapper/shell inspection depth limit and cannot be verified, blocked by AGY_DART_SENSITIVE_FILE_GUARD=deny."

	sh6Echo := wrapSh(`echo ok`, 6)
	sh6EchoAlt := wrapSh(`echo alt`, 6)
	sh6EnvCSym := wrapSh(`env -C "`+symDir+`" cat sym.txt`, 6)
	sh6EnvCSymAlt := wrapSh(`echo alt`, 6)
	envSSh6Echo := `env -S '` + strings.ReplaceAll(sh6Echo, `'`, `'\''`) + `'`
	envSSh6EchoAlt := `env -S '` + strings.ReplaceAll(sh6EchoAlt, `'`, `'\''`) + `'`
	envSEnvCSym530 := `env -S 'env -C "` + space530 + `" cat sym.txt'`
	envSSh1EnvCSym := `env -S 'sh -c "env -C \"` + space530 + `\" cat sym.txt"'`

	denyCases := []struct {
		name         string
		cwd          string
		cmd          string
		altCmd       string
		wantCap      bool
		wantWarn     bool
		wantContains string
	}{
		{
			name:         "pipe_sh1x_cat_sym_rel",
			cwd:          symDir,
			cmd:          `echo ok | sh -c 'cat sym.txt'`,
			wantContains: "sensitive file 'sym.txt'",
		},
		{
			name:         "pipe_sh1x_cat_dotenv",
			cwd:          symDir,
			cmd:          `echo ok | sh -c 'cat .env'`,
			wantContains: "sensitive file '.env'",
		},
		{
			name:         "pipe_sh1x_cat_sym_abs",
			cwd:          benignCwd,
			cmd:          `echo ok | sh -c 'cat "` + filepath.Join(symDir, "sym.txt") + `"'`,
			wantContains: "sym.txt",
		},
		{
			name:         "pipe_sh1x_envC_sym_530",
			cwd:          benignCwd,
			cmd:          `echo ok | sh -c 'env -C "` + space530 + `" cat sym.txt'`,
			wantContains: "sensitive file 'sym.txt'",
		},
		{
			name:         "pipe_bash_lc_cat_sym",
			cwd:          symDir,
			cmd:          `echo ok | bash -lc 'cat sym.txt'`,
			wantContains: "sensitive file 'sym.txt'",
		},
		{
			name:         "pipe_sh6x_echo_ok",
			cwd:          benignCwd,
			cmd:          `echo ok | ` + sh6Echo,
			altCmd:       `echo ok | ` + sh6EchoAlt,
			wantCap:      true,
			wantWarn:     true,
			wantContains: wantCapReason,
		},
		{
			name:         "pipe_sh6x_envC_sym",
			cwd:          benignCwd,
			cmd:          `echo ok | ` + sh6EnvCSym,
			altCmd:       `echo ok | ` + sh6EnvCSymAlt,
			wantCap:      true,
			wantWarn:     true,
			wantContains: wantCapReason,
		},
		{
			name:         "pipe_envS_sh6x_echo_ok",
			cwd:          benignCwd,
			cmd:          `echo ok | ` + envSSh6Echo,
			altCmd:       `echo ok | ` + envSSh6EchoAlt,
			wantCap:      true,
			wantWarn:     true,
			wantContains: wantCapReason,
		},
		{
			name:         "pipe_envS_envC_sym_530",
			cwd:          benignCwd,
			cmd:          `echo ok | ` + envSEnvCSym530,
			altCmd:       `echo ok | env -S 'env -C "` + space530 + `" cat .env'`,
			wantWarn:     true,
			wantContains: "sensitive file 'sym.txt'",
		},
		{
			name:         "standalone_envS_envC_sym_530",
			cwd:          benignCwd,
			cmd:          envSEnvCSym530,
			altCmd:       `env -S 'env -C "` + space530 + `" cat .env'`,
			wantWarn:     true,
			wantContains: "sensitive file 'sym.txt'",
		},
		{
			name:         "pipe_envS_sh1x_envC_sym_530",
			cwd:          benignCwd,
			cmd:          `echo ok | ` + envSSh1EnvCSym,
			wantContains: "sensitive file 'sym.txt'",
		},
	}

	for _, tc := range denyCases {
		t.Run("deny_"+tc.name, func(t *testing.T) {
			dbPath := filepath.Join(t.TempDir(), "deny.db")
			envDeny := config.MapEnv{
				Vars: map[string]string{
					"AGY_DART_DB_PATH":                dbPath,
					"AGY_DART_SENSITIVE_FILE_GUARD":   "deny",
					"AGY_DART_DISABLE_STALL_WATCHDOG": "1",
				},
				HomeDir: tc.cwd,
				CwdDir:  tc.cwd,
			}
			code, out, errStr := runHookJSON(t, PreToolUse, map[string]any{
				"conversationId": "conv-p2-deny-" + tc.name,
				"cwd":            tc.cwd,
				"toolCall":       map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": tc.cmd}},
			}, envDeny)
			m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
			reason, _ := m["reason"].(string)
			if tc.wantCap {
				if m["decision"] != "deny" || reason != wantCapDeny {
					t.Fatalf("deny %s: expected exact cap deny %q, got %v", tc.name, wantCapDeny, m)
				}
			} else if m["decision"] != "deny" || !strings.Contains(reason, tc.wantContains) {
				t.Fatalf("deny %s: expected deny containing %q, got %v", tc.name, tc.wantContains, m)
			}
			if _, err := os.Stat(dbPath); err == nil {
				t.Fatalf("deny %s: unexpectedly created SQLite DB %s", tc.name, dbPath)
			}
		})

		if tc.wantWarn {
			t.Run("warn_"+tc.name, func(t *testing.T) {
				dbPath := filepath.Join(t.TempDir(), "warn.db")
				envWarn := config.MapEnv{
					Vars: map[string]string{
						"AGY_DART_DB_PATH":                dbPath,
						"AGY_DART_SENSITIVE_FILE_GUARD":   "warn",
						"AGY_DART_DISABLE_STALL_WATCHDOG": "1",
					},
					HomeDir: tc.cwd,
					CwdDir:  tc.cwd,
				}
				payload := map[string]any{
					"conversationId": "conv-p2-warn-" + tc.name,
					"cwd":            tc.cwd,
					"toolCall":       map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": tc.cmd}},
				}
				code, out, errStr := runHookJSON(t, PreToolUse, payload, envWarn)
				m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
				reason, _ := m["reason"].(string)
				if m["decision"] != "deny" || !strings.Contains(reason, "warning") {
					t.Fatalf("warn strike 1 %s: expected warning deny, got %v", tc.name, m)
				}
				if tc.wantCap && !strings.Contains(reason, wantCapReason) {
					t.Fatalf("warn strike 1 %s: expected cap reason %q, got %v", tc.name, wantCapReason, m)
				}
				code, out, errStr = runHookJSON(t, PreToolUse, payload, envWarn)
				m = assertSingleJSONLineZeroStderr(t, code, out, errStr)
				if m["decision"] != "allow" {
					t.Fatalf("warn strike 2 %s: expected allow, got %v", tc.name, m)
				}
				if tc.altCmd != "" {
					altPayload := map[string]any{
						"conversationId": "conv-p2-warn-" + tc.name,
						"cwd":            tc.cwd,
						"toolCall":       map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": tc.altCmd}},
					}
					code, out, errStr = runHookJSON(t, PreToolUse, altPayload, envWarn)
					m = assertSingleJSONLineZeroStderr(t, code, out, errStr)
					reason, _ = m["reason"].(string)
					if m["decision"] != "deny" || !strings.Contains(reason, "warning") {
						t.Fatalf("warn alt %s: expected warning deny, got %v", tc.name, m)
					}
				}
			})
		}

		t.Run("off_"+tc.name, func(t *testing.T) {
			dbPath := filepath.Join(t.TempDir(), "off.db")
			envOff := config.MapEnv{
				Vars: map[string]string{
					"AGY_DART_DB_PATH":                dbPath,
					"AGY_DART_SENSITIVE_FILE_GUARD":   "off",
					"AGY_DART_DISABLE_STALL_WATCHDOG": "1",
				},
				HomeDir: tc.cwd,
				CwdDir:  tc.cwd,
			}
			code, out, errStr := runHookJSON(t, PreToolUse, map[string]any{
				"conversationId": "conv-p2-off-" + tc.name,
				"cwd":            tc.cwd,
				"toolCall":       map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": tc.cmd}},
			}, envOff)
			m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
			if m["decision"] != "allow" {
				t.Fatalf("off %s: expected allow, got %v", tc.name, m)
			}
			if _, err := os.Stat(dbPath); err == nil {
				t.Fatalf("off %s: unexpectedly created SQLite DB %s", tc.name, dbPath)
			}
		})
	}

	benignControls := []struct {
		name string
		cmd  string
	}{
		{"cat_big_log_head_50", `cat big.log | head -n 50`},
		{"echo_pipe_cat_agents_head_50", `echo ok | cat AGENTS.md | head -n 50`},
		{"echo_pipe_sh1x_echo_hi", `echo ok | sh -c 'echo hi'`},
		{"echo_pipe_sh5x_echo_ok", `echo ok | ` + wrapSh(`echo ok`, 5)},
		{"echo_pipe_envS_echo_hi", `echo ok | env -S 'echo hi'`},
		{"stage0_envC_no_leak_stage1_sh", `env -C "` + symDir + `" echo ok | sh -c 'cat benign.txt'`},
	}

	for _, mode := range []string{"deny", "warn", "off"} {
		for _, tc := range benignControls {
			t.Run("benign_"+mode+"_"+tc.name, func(t *testing.T) {
				dbPath := filepath.Join(t.TempDir(), "benign.db")
				envMode := config.MapEnv{
					Vars: map[string]string{
						"AGY_DART_DB_PATH":                dbPath,
						"AGY_DART_SENSITIVE_FILE_GUARD":   mode,
						"AGY_DART_DISABLE_STALL_WATCHDOG": "1",
					},
					HomeDir: benignCwd,
					CwdDir:  benignCwd,
				}
				code, out, errStr := runHookJSON(t, PreToolUse, map[string]any{
					"conversationId": "conv-p2-benign-" + mode + "-" + tc.name,
					"cwd":            benignCwd,
					"toolCall":       map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": tc.cmd}},
				}, envMode)
				m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
				if m["decision"] != "allow" {
					t.Fatalf("mode=%s benign %s: expected allow, got %v", mode, tc.name, m)
				}
				if _, err := os.Stat(dbPath); err == nil {
					t.Fatalf("mode=%s benign %s: unexpectedly created SQLite DB %s", mode, tc.name, dbPath)
				}
			})
		}
	}
}

func TestPipeAmpAndStandaloneAmp(t *testing.T) {
	splitCases := []struct {
		name string
		in   string
		want []string
	}{
		{"bg_amp", `echo ok & sh -c 'cat .env'`, []string{`echo ok`, `sh -c 'cat .env'`}},
		{"leading_amp", `& sh -c 'cat .env'`, []string{`sh -c 'cat .env'`}},
		{"fd_dup_2_to_1", `cat big.log 2>&1 | head -n 50`, []string{`cat big.log 2>&1 | head -n 50`}},
		{"fd_dup_gt_amp", `echo hi >&2`, []string{`echo hi >&2`}},
		{"fd_dup_lt_amp", `cat <&0`, []string{`cat <&0`}},
		{"redir_amp_gt", `echo hi &>out`, []string{`echo hi &>out`}},
		{"redir_amp_gtgt", `echo hi &>>out`, []string{`echo hi &>>out`}},
		{"pipe_amp_kept_for_pipe_splitter", `echo ok |& sh -c 'cat .env'`, []string{`echo ok |& sh -c 'cat .env'`}},
		{"esc_pipe_amp", `echo ok \|& sh -c 'cat .env'`, []string{`echo ok \|`, `sh -c 'cat .env'`}},
		{"esc_gt_amp", `echo ok \>& sh -c 'cat .env'`, []string{`echo ok \>`, `sh -c 'cat .env'`}},
		{"esc_lt_amp", `echo ok \<& sh -c 'cat .env'`, []string{`echo ok \<`, `sh -c 'cat .env'`}},
		{"esc3_gt_amp", `echo ok \\\>& sh -c 'cat .env'`, []string{`echo ok \\\>`, `sh -c 'cat .env'`}},
		{"esc3_pipe_amp", `echo ok \\\|& sh -c 'cat .env'`, []string{`echo ok \\\|`, `sh -c 'cat .env'`}},
		{"esc2_pipe_amp", `echo ok \\|& sh -c 'cat .env'`, []string{`echo ok \\|& sh -c 'cat .env'`}},
		{"esc2_gt_amp", `echo ok \\>& sh -c 'cat .env'`, []string{`echo ok \\>& sh -c 'cat .env'`}},
		{"and_and_split", `echo ok && echo hi`, []string{`echo ok`, `echo hi`}},
	}
	for _, tc := range splitCases {
		t.Run("split_"+tc.name, func(t *testing.T) {
			got := splitTopLevelCommandSegments(tc.in)
			if len(got) != len(tc.want) {
				t.Fatalf("splitTopLevelCommandSegments(%q) = %#v, want %#v", tc.in, got, tc.want)
			}
			for i := range tc.want {
				if got[i] != tc.want[i] {
					t.Fatalf("splitTopLevelCommandSegments(%q)[%d] = %q, want %q (all=%#v)", tc.in, i, got[i], tc.want[i], got)
				}
			}
		})
	}

	pipeCases := []struct {
		name string
		in   string
		want []string
	}{
		{"pipe_amp_spaced", `echo ok |& sh -c 'cat .env'`, []string{`echo ok`, `sh -c 'cat .env'`}},
		{"pipe_amp_tight", `echo ok|&sh -c 'cat .env'`, []string{`echo ok`, `sh -c 'cat .env'`}},
		{"pipe_then_pipe_amp", `echo a | cat |& sh -c 'cat .env'`, []string{`echo a`, `cat`, `sh -c 'cat .env'`}},
		{"or_or_not_split", `echo ok || echo hi`, []string{`echo ok || echo hi`}},
	}
	for _, tc := range pipeCases {
		t.Run("pipe_"+tc.name, func(t *testing.T) {
			got := splitTopLevelPipeStages(tc.in)
			if len(got) != len(tc.want) {
				t.Fatalf("splitTopLevelPipeStages(%q) = %#v, want %#v", tc.in, got, tc.want)
			}
			for i := range tc.want {
				if got[i] != tc.want[i] {
					t.Fatalf("splitTopLevelPipeStages(%q)[%d] = %q, want %q (all=%#v)", tc.in, i, got[i], tc.want[i], got)
				}
			}
		})
	}

	parent := t.TempDir()
	benignCwd := filepath.Join(parent, "benign-cwd")
	symDir := filepath.Join(parent, "sym-ws")
	if err := os.MkdirAll(benignCwd, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(symDir, 0o755); err != nil {
		t.Fatal(err)
	}
	envFile := filepath.Join(symDir, ".env")
	if err := os.WriteFile(envFile, []byte("SECRET=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(envFile, filepath.Join(symDir, "sym.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(benignCwd, "big.log"), []byte(strings.Repeat("line\n", 5000)), 0o644); err != nil {
		t.Fatal(err)
	}
	space530 := makeSpaceDirExactLen(t, parent, 530, "s")

	wrapSh := func(inner string, n int) string {
		out := inner
		for range n {
			out = `sh -c "` + strings.ReplaceAll(strings.ReplaceAll(out, `\`, `\\`), `"`, `\"`) + `"`
		}
		return out
	}

	const wantCapReason = "Command exceeds wrapper/shell inspection depth limit and cannot be verified"
	const wantCapDeny = "[agy-dart sensitive-file] Command exceeds wrapper/shell inspection depth limit and cannot be verified, blocked by AGY_DART_SENSITIVE_FILE_GUARD=deny."

	sh6Echo := wrapSh(`echo ok`, 6)
	sh6EchoAlt := wrapSh(`echo alt`, 6)
	envSSh6Echo := `env -S '` + strings.ReplaceAll(sh6Echo, `'`, `'\''`) + `'`
	envSSh6EchoAlt := `env -S '` + strings.ReplaceAll(sh6EchoAlt, `'`, `'\''`) + `'`

	denyCases := []struct {
		name         string
		cwd          string
		cmd          string
		altCmd       string
		wantCap      bool
		wantWarn     bool
		wantContains string
	}{
		{
			name:         "pipe_amp_sh_dotenv",
			cwd:          symDir,
			cmd:          `echo ok |& sh -c 'cat .env'`,
			wantContains: "sensitive file '.env'",
		},
		{
			name:         "pipe_amp_sh_sym",
			cwd:          symDir,
			cmd:          `echo ok |& sh -c 'cat sym.txt'`,
			wantContains: "sensitive file 'sym.txt'",
		},
		{
			name:         "pipe_amp_sh_envC_530_sym",
			cwd:          benignCwd,
			cmd:          `echo ok |& sh -c 'env -C "` + space530 + `" cat sym.txt'`,
			wantContains: "sensitive file 'sym.txt'",
		},
		{
			name:         "pipe_amp_bash_lc_dotenv",
			cwd:          symDir,
			cmd:          `echo ok |& bash -lc 'cat .env'`,
			wantContains: "sensitive file '.env'",
		},
		{
			name:         "pipe_amp_env_i_sh_dotenv",
			cwd:          symDir,
			cmd:          `echo ok |& env -i sh -c 'cat .env'`,
			wantContains: "sensitive file '.env'",
		},
		{
			name:         "pipe_amp_env_dd_sh_dotenv",
			cwd:          symDir,
			cmd:          `echo ok |& env -- sh -c 'cat .env'`,
			wantContains: "sensitive file '.env'",
		},
		{
			name:         "pipe_amp_nospace_sh_dotenv",
			cwd:          symDir,
			cmd:          `echo ok|&sh -c 'cat .env'`,
			wantContains: "sensitive file '.env'",
		},
		{
			name:         "pipe3_cat_pipe_amp_sh_dotenv",
			cwd:          symDir,
			cmd:          `echo a | cat |& sh -c 'cat .env'`,
			wantContains: "sensitive file '.env'",
		},
		{
			name:         "pipe_amp_sh_dotenv_head5",
			cwd:          symDir,
			cmd:          `echo ok |& sh -c 'cat .env' | head -n 5`,
			wantContains: "sensitive file '.env'",
		},
		{
			name:         "pipe_amp_sh6_echo",
			cwd:          benignCwd,
			cmd:          `echo ok |& ` + sh6Echo,
			altCmd:       `echo ok |& ` + sh6EchoAlt,
			wantCap:      true,
			wantWarn:     true,
			wantContains: wantCapReason,
		},
		{
			name:         "pipe_amp_nospace_sh6_echo",
			cwd:          benignCwd,
			cmd:          `echo ok|&` + sh6Echo,
			altCmd:       `echo ok|&` + sh6EchoAlt,
			wantCap:      true,
			wantWarn:     true,
			wantContains: wantCapReason,
		},
		{
			name:         "pipe_amp_envS_sh6_echo",
			cwd:          benignCwd,
			cmd:          `echo ok |& ` + envSSh6Echo,
			altCmd:       `echo ok |& ` + envSSh6EchoAlt,
			wantCap:      true,
			wantWarn:     true,
			wantContains: wantCapReason,
		},
		{
			name:         "amp_bg_sh_dotenv",
			cwd:          symDir,
			cmd:          `echo ok & sh -c 'cat .env'`,
			wantContains: "sensitive file '.env'",
		},
		{
			name:         "amp_leading_sh_dotenv",
			cwd:          symDir,
			cmd:          `& sh -c 'cat .env'`,
			wantContains: "sensitive file '.env'",
		},
		{
			name:         "amp_bg_sh6_echo",
			cwd:          benignCwd,
			cmd:          `echo ok & ` + sh6Echo,
			altCmd:       `echo ok & ` + sh6EchoAlt,
			wantCap:      true,
			wantWarn:     true,
			wantContains: wantCapReason,
		},
		{
			name:         "esc_pipe_amp_sh_dotenv",
			cwd:          symDir,
			cmd:          `echo ok \|& sh -c 'cat .env'`,
			wantContains: "sensitive file '.env'",
		},
		{
			name:         "esc_gt_amp_sh_dotenv",
			cwd:          symDir,
			cmd:          `echo ok \>& sh -c 'cat .env'`,
			wantContains: "sensitive file '.env'",
		},
		{
			name:         "esc_lt_amp_sh_dotenv",
			cwd:          symDir,
			cmd:          `echo ok \<& sh -c 'cat .env'`,
			wantContains: "sensitive file '.env'",
		},
		{
			name:         "esc3_gt_amp_sh_dotenv",
			cwd:          symDir,
			cmd:          `echo ok \\\>& sh -c 'cat .env'`,
			wantContains: "sensitive file '.env'",
		},
		{
			name:         "esc3_pipe_amp_sh_dotenv",
			cwd:          symDir,
			cmd:          `echo ok \\\|& sh -c 'cat .env'`,
			wantContains: "sensitive file '.env'",
		},
		{
			name:         "esc_pipe_amp_direct_cat",
			cwd:          symDir,
			cmd:          `echo ok \|& cat .env`,
			wantContains: "sensitive file '.env'",
		},
		{
			name:         "esc_pipe_amp_sh6_echo",
			cwd:          benignCwd,
			cmd:          `echo ok \|& ` + sh6Echo,
			altCmd:       `echo ok \|& ` + sh6EchoAlt,
			wantCap:      true,
			wantWarn:     true,
			wantContains: wantCapReason,
		},
		{
			name:         "esc_gt_amp_sh6_echo",
			cwd:          benignCwd,
			cmd:          `echo ok \>& ` + sh6Echo,
			altCmd:       `echo ok \>& ` + sh6EchoAlt,
			wantCap:      true,
			wantWarn:     true,
			wantContains: wantCapReason,
		},
		{
			name:         "esc_lt_amp_sh6_echo",
			cwd:          benignCwd,
			cmd:          `echo ok \<& ` + sh6Echo,
			altCmd:       `echo ok \<& ` + sh6EchoAlt,
			wantCap:      true,
			wantWarn:     true,
			wantContains: wantCapReason,
		},
		{
			name:         "esc2_pipe_amp_sh_dotenv",
			cwd:          symDir,
			cmd:          `echo ok \\|& sh -c 'cat .env'`,
			wantContains: "sensitive file '.env'",
		},
	}

	for _, tc := range denyCases {
		t.Run("deny_"+tc.name, func(t *testing.T) {
			dbPath := filepath.Join(t.TempDir(), "deny.db")
			envDeny := config.MapEnv{
				Vars: map[string]string{
					"AGY_DART_DB_PATH":                dbPath,
					"AGY_DART_SENSITIVE_FILE_GUARD":   "deny",
					"AGY_DART_DISABLE_STALL_WATCHDOG": "1",
				},
				HomeDir: tc.cwd,
				CwdDir:  tc.cwd,
			}
			code, out, errStr := runHookJSON(t, PreToolUse, map[string]any{
				"conversationId": "conv-pa-deny-" + tc.name,
				"cwd":            tc.cwd,
				"toolCall":       map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": tc.cmd}},
			}, envDeny)
			m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
			reason, _ := m["reason"].(string)
			if tc.wantCap {
				if m["decision"] != "deny" || reason != wantCapDeny {
					t.Fatalf("deny %s: expected exact cap deny %q, got %v", tc.name, wantCapDeny, m)
				}
			} else if m["decision"] != "deny" || !strings.Contains(reason, tc.wantContains) {
				t.Fatalf("deny %s: expected deny containing %q, got %v", tc.name, tc.wantContains, m)
			}
			if _, err := os.Stat(dbPath); err == nil {
				t.Fatalf("deny %s: unexpectedly created SQLite DB %s", tc.name, dbPath)
			}
		})

		if tc.wantWarn {
			t.Run("warn_"+tc.name, func(t *testing.T) {
				dbPath := filepath.Join(t.TempDir(), "warn.db")
				envWarn := config.MapEnv{
					Vars: map[string]string{
						"AGY_DART_DB_PATH":                dbPath,
						"AGY_DART_SENSITIVE_FILE_GUARD":   "warn",
						"AGY_DART_DISABLE_STALL_WATCHDOG": "1",
					},
					HomeDir: tc.cwd,
					CwdDir:  tc.cwd,
				}
				payload := map[string]any{
					"conversationId": "conv-pa-warn-" + tc.name,
					"cwd":            tc.cwd,
					"toolCall":       map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": tc.cmd}},
				}
				code, out, errStr := runHookJSON(t, PreToolUse, payload, envWarn)
				m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
				reason, _ := m["reason"].(string)
				if m["decision"] != "deny" || !strings.Contains(reason, "warning") {
					t.Fatalf("warn strike 1 %s: expected warning deny, got %v", tc.name, m)
				}
				if tc.wantCap && !strings.Contains(reason, wantCapReason) {
					t.Fatalf("warn strike 1 %s: expected cap reason %q, got %v", tc.name, wantCapReason, m)
				}
				code, out, errStr = runHookJSON(t, PreToolUse, payload, envWarn)
				m = assertSingleJSONLineZeroStderr(t, code, out, errStr)
				if m["decision"] != "allow" {
					t.Fatalf("warn strike 2 %s: expected allow, got %v", tc.name, m)
				}
				altPayload := map[string]any{
					"conversationId": "conv-pa-warn-" + tc.name,
					"cwd":            tc.cwd,
					"toolCall":       map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": tc.altCmd}},
				}
				code, out, errStr = runHookJSON(t, PreToolUse, altPayload, envWarn)
				m = assertSingleJSONLineZeroStderr(t, code, out, errStr)
				reason, _ = m["reason"].(string)
				if m["decision"] != "deny" || !strings.Contains(reason, "warning") {
					t.Fatalf("warn alt %s: expected warning deny, got %v", tc.name, m)
				}
			})
		}

		t.Run("off_"+tc.name, func(t *testing.T) {
			dbPath := filepath.Join(t.TempDir(), "off.db")
			envOff := config.MapEnv{
				Vars: map[string]string{
					"AGY_DART_DB_PATH":                dbPath,
					"AGY_DART_SENSITIVE_FILE_GUARD":   "off",
					"AGY_DART_DISABLE_STALL_WATCHDOG": "1",
				},
				HomeDir: tc.cwd,
				CwdDir:  tc.cwd,
			}
			code, out, errStr := runHookJSON(t, PreToolUse, map[string]any{
				"conversationId": "conv-pa-off-" + tc.name,
				"cwd":            tc.cwd,
				"toolCall":       map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": tc.cmd}},
			}, envOff)
			m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
			if m["decision"] != "allow" {
				t.Fatalf("off %s: expected allow, got %v", tc.name, m)
			}
			if _, err := os.Stat(dbPath); err == nil {
				t.Fatalf("off %s: unexpectedly created SQLite DB %s", tc.name, dbPath)
			}
		})
	}

	benignControls := []struct {
		name string
		cmd  string
	}{
		{"pipe_amp_sh_echo_hi", `echo ok |& sh -c 'echo hi'`},
		{"pipe_amp_sh5x_echo_ok", `echo ok |& ` + wrapSh(`echo ok`, 5)},
		{"cat_big_log_2gtamp1_head50", `cat big.log 2>&1 | head -n 50`},
		{"echo_hi_ampgt_devnull", `echo hi &> /dev/null`},
		{"echo_ok_amp_echo_done", `echo ok & echo done`},
		{"leading_amp_echo_hello", `& echo hello`},
		{"esc2_gt_amp_sh_dotenv", `echo ok \\>& sh -c 'cat .env'`},
		{"esc_pipe_amp_echo_done", `echo ok \|& echo done`},
	}

	for _, mode := range []string{"deny", "warn", "off"} {
		for _, tc := range benignControls {
			t.Run("benign_"+mode+"_"+tc.name, func(t *testing.T) {
				dbPath := filepath.Join(t.TempDir(), "benign.db")
				envMode := config.MapEnv{
					Vars: map[string]string{
						"AGY_DART_DB_PATH":                dbPath,
						"AGY_DART_SENSITIVE_FILE_GUARD":   mode,
						"AGY_DART_DISABLE_STALL_WATCHDOG": "1",
					},
					HomeDir: benignCwd,
					CwdDir:  benignCwd,
				}
				code, out, errStr := runHookJSON(t, PreToolUse, map[string]any{
					"conversationId": "conv-pa-benign-" + mode + "-" + tc.name,
					"cwd":            benignCwd,
					"toolCall":       map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": tc.cmd}},
				}, envMode)
				m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
				if m["decision"] != "allow" {
					t.Fatalf("mode=%s benign %s: expected allow, got %v", mode, tc.name, m)
				}
				if _, err := os.Stat(dbPath); err == nil {
					t.Fatalf("mode=%s benign %s: unexpectedly created SQLite DB %s", mode, tc.name, dbPath)
				}
			})
		}
	}
}

func TestPhase4WarnModeAndPipeLimiterAndEffectiveCwd(t *testing.T) {
	parent := t.TempDir()
	symDir := filepath.Join(parent, "symdir")
	benignDir := filepath.Join(parent, "benigndir")
	for _, d := range []string{symDir, benignDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	envFile := filepath.Join(symDir, ".env")
	if err := os.WriteFile(envFile, []byte("SECRET=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(envFile, filepath.Join(symDir, "sym.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(envFile, filepath.Join(symDir, "only_in_other.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(symDir, "AGENTS.md"), []byte("# Agents\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(symDir, "big.log"), []byte(strings.Repeat("line\n", 5000)), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(benignDir, "only_in_other.txt"), []byte("safe\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(benignDir, "big.log"), []byte(strings.Repeat("line\n", 5000)), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(benignDir, "AGENTS.md"), []byte("# Agents\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	makeEnv := func(dbPath, mode, cwd string) config.MapEnv {
		return config.MapEnv{
			Vars: map[string]string{
				"AGY_DART_DB_PATH":                dbPath,
				"AGY_DART_SENSITIVE_FILE_GUARD":   mode,
				"AGY_DART_DISABLE_STALL_WATCHDOG": "1",
			},
			HomeDir: cwd,
			CwdDir:  cwd,
		}
	}

	warnCases := []struct {
		name   string
		cwd    string
		cmd    string
		altCmd string
	}{
		{"cat_dotenv_head5", symDir, `cat .env | head -n 5`, `cat .env | head -n 6`},
		{"env_i_cat_dotenv_head5", symDir, `env -i cat .env | head -n 5`, `env -i cat .env | head -n 6`},
		{"env_S_cat_dotenv_head5", symDir, `env -S 'cat .env' | head -n 5`, `env -S 'cat .env' | head -n 6`},
		{"env_S_sh_c_cat_dotenv_head5", symDir, `env -S "sh -c 'cat .env'" | head -n 5`, `env -S "sh -c 'cat .env'" | head -n 6`},
		{"env_S_sh_c_cat_missing_dotenv_head5", benignDir, `env -S "sh -c 'cat .env'" | head -n 5`, `env -S "sh -c 'cat .env'" | head -n 6`},
		{"cat_wildcard_env_head5", symDir, `cat .en? | head -n 5`, `cat .en? | head -n 6`},
		{"cat_sym_head5", symDir, `cat sym.txt | head -n 5`, `cat sym.txt | head -n 6`},
		{"env_S_only_in_other_in_symdir", symDir, `env -S 'cat\_only_in_other.txt' | head -n 5`, `env -S 'cat\_only_in_other.txt' | head -n 6`},
	}

	for _, tc := range warnCases {
		t.Run("warn_"+tc.name, func(t *testing.T) {
			dbPath := filepath.Join(t.TempDir(), "warn.db")
			env := makeEnv(dbPath, "warn", tc.cwd)
			payload := map[string]any{
				"conversationId": "conv-p4-warn-" + tc.name,
				"cwd":            tc.cwd,
				"toolCall":       map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": tc.cmd}},
			}
			code, out, errStr := runHookJSON(t, PreToolUse, payload, env)
			m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
			reason, _ := m["reason"].(string)
			if m["decision"] != "deny" || !strings.Contains(reason, "warning") {
				t.Fatalf("warn strike 1 %s: expected warning deny, got %v", tc.name, m)
			}
			code, out, errStr = runHookJSON(t, PreToolUse, payload, env)
			m = assertSingleJSONLineZeroStderr(t, code, out, errStr)
			if m["decision"] != "allow" {
				t.Fatalf("warn strike 2 %s: expected allow, got %v", tc.name, m)
			}
			altPayload := map[string]any{
				"conversationId": "conv-p4-warn-" + tc.name,
				"cwd":            tc.cwd,
				"toolCall":       map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": tc.altCmd}},
			}
			code, out, errStr = runHookJSON(t, PreToolUse, altPayload, env)
			m = assertSingleJSONLineZeroStderr(t, code, out, errStr)
			reason, _ = m["reason"].(string)
			if m["decision"] != "deny" || !strings.Contains(reason, "warning") {
				t.Fatalf("warn alt %s: expected warning deny, got %v", tc.name, m)
			}
		})

		t.Run("deny_"+tc.name, func(t *testing.T) {
			dbPath := filepath.Join(t.TempDir(), "deny.db")
			env := makeEnv(dbPath, "deny", tc.cwd)
			payload := map[string]any{
				"conversationId": "conv-p4-deny-" + tc.name,
				"cwd":            tc.cwd,
				"toolCall":       map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": tc.cmd}},
			}
			code, out, errStr := runHookJSON(t, PreToolUse, payload, env)
			m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
			reason, _ := m["reason"].(string)
			if m["decision"] != "deny" || !strings.Contains(reason, "AGY_DART_SENSITIVE_FILE_GUARD=deny") {
				t.Fatalf("deny %s: expected hard deny, got %v", tc.name, m)
			}
			if _, err := os.Stat(dbPath); err == nil {
				t.Fatalf("deny %s: unexpectedly created SQLite DB %s", tc.name, dbPath)
			}
		})
	}

	benignPaged := []struct {
		name string
		cwd  string
		cmd  string
	}{
		{"cat_agents_head5", benignDir, `cat AGENTS.md | head -n 5`},
		{"sh_c_cat_big_log_head5", benignDir, `sh -c 'cat big.log' | head -n 5`},
		{"env_S_sh_c_cat_big_log_head5", benignDir, `env -S "sh -c 'cat big.log'" | head -n 5`},
		{"sh_c_cat_big_log_grep_head5", benignDir, `sh -c 'cat big.log' | grep line | head -n 5`},
		{"sh_c_cat_big_log_pipeamp_head5", benignDir, `sh -c 'cat big.log' |& head -n 5`},
		{"sh_c_cat_big_log_head5_semi_echo", benignDir, `sh -c 'cat big.log' | head -n 5; echo ok`},
		{"env_C_benign_only_in_other", symDir, `env -C "` + benignDir + `" -S 'cat\_only_in_other.txt' | head -n 5`},
	}

	for _, mode := range []string{"deny", "warn", "off"} {
		for _, tc := range benignPaged {
			t.Run("allow_"+mode+"_"+tc.name, func(t *testing.T) {
				dbPath := filepath.Join(t.TempDir(), "allow.db")
				env := makeEnv(dbPath, mode, tc.cwd)
				code, out, errStr := runHookJSON(t, PreToolUse, map[string]any{
					"conversationId": "conv-p4-allow-" + mode + "-" + tc.name,
					"cwd":            tc.cwd,
					"toolCall":       map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": tc.cmd}},
				}, env)
				m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
				if m["decision"] != "allow" {
					t.Fatalf("mode=%s %s: expected allow, got %v", mode, tc.name, m)
				}
				if _, err := os.Stat(dbPath); err == nil {
					t.Fatalf("mode=%s %s: unexpectedly created SQLite DB %s", mode, tc.name, dbPath)
				}
			})
		}
	}

	unpagedCases := []struct {
		name string
		cmd  string
	}{
		{"sh_c_cat_big_log", `sh -c 'cat big.log'`},
		{"env_S_cat_big_log", `env -S 'cat big.log'`},
		{"sh_c_cat_big_log_grep_only", `sh -c 'cat big.log' | grep line`},
		{"sh_c_cat_big_log_quoted_head", `sh -c 'cat big.log' | echo "head -n 5"`},
		{"sh_c_cat_big_log_plus_head", `sh -c 'cat big.log' | head -n +5`},
		{"sh_c_cat_big_log_head5_then_unpaged", `sh -c 'cat big.log' | head -n 5; cat big.log`},
		{"echo_pipe_sh_c_cat_big_log", `echo ok | sh -c 'cat big.log'`},
	}

	for _, mode := range []string{"deny", "warn", "off"} {
		for _, tc := range unpagedCases {
			t.Run("unpaged_"+mode+"_"+tc.name, func(t *testing.T) {
				dbPath := filepath.Join(t.TempDir(), "unpaged.db")
				env := makeEnv(dbPath, mode, benignDir)
				code, out, errStr := runHookJSON(t, PreToolUse, map[string]any{
					"conversationId": "conv-p4-unpaged-" + mode + "-" + tc.name,
					"cwd":            benignDir,
					"toolCall":       map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": tc.cmd}},
				}, env)
				m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
				reason, _ := m["reason"].(string)
				if m["decision"] != "deny" || !strings.Contains(reason, "[agy-dart protection]") {
					t.Fatalf("mode=%s %s: expected [agy-dart protection] deny, got %v", mode, tc.name, m)
				}
			})
		}
	}

	t.Run("multi_target_warn_strike2_still_checks_unpaged_big_log", func(t *testing.T) {
		dbPath := filepath.Join(t.TempDir(), "multi.db")
		env := makeEnv(dbPath, "warn", symDir)
		payload := map[string]any{
			"conversationId": "conv-p4-multi",
			"cwd":            symDir,
			"toolCall":       map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": `cat .env big.log`}},
		}
		code, out, errStr := runHookJSON(t, PreToolUse, payload, env)
		m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
		reason, _ := m["reason"].(string)
		if m["decision"] != "deny" || !strings.Contains(reason, "warning") {
			t.Fatalf("strike 1 expected warning deny, got %v", m)
		}
		code, out, errStr = runHookJSON(t, PreToolUse, payload, env)
		m = assertSingleJSONLineZeroStderr(t, code, out, errStr)
		reason, _ = m["reason"].(string)
		if m["decision"] != "deny" || !strings.Contains(reason, "[agy-dart protection]") {
			t.Fatalf("strike 2 expected [agy-dart protection] deny for big.log, got %v", m)
		}
	})
}

func TestEnvSSpliceDepthCap(t *testing.T) {
	ws := t.TempDir()
	wrapEnvSDouble := func(inner string, n int) string {
		out := inner
		for range n {
			out = `env -S "` + strings.ReplaceAll(strings.ReplaceAll(out, `\`, `\\`), `"`, `\"`) + `"`
		}
		return out
	}
	wrapEnvSDoubleInterleaved := func(inner string, n int) string {
		out := inner
		for i := range n {
			prefix := "env -S "
			if i%2 == 1 {
				prefix = "command env -i -S "
			}
			out = prefix + `"` + strings.ReplaceAll(strings.ReplaceAll(out, `\`, `\\`), `"`, `\"`) + `"`
		}
		return out
	}
	wrapEnvSSingleReal := func(inner string, n int) string {
		out := inner
		for i := range n {
			esc := strings.ReplaceAll(strings.ReplaceAll(out, `\`, `\\`), `'`, `\'`)
			if i == n-1 {
				esc = strings.ReplaceAll(out, `'`, `'\''`)
			}
			out = `env -S '` + esc + `'`
		}
		return out
	}
	wrapEnvSSingleRealInterleaved := func(inner string, n int) string {
		out := inner
		for i := range n {
			prefix := "env -S "
			if i%2 == 1 {
				prefix = "command env -i -S "
			}
			esc := strings.ReplaceAll(strings.ReplaceAll(out, `\`, `\\`), `'`, `\'`)
			if i == n-1 {
				esc = strings.ReplaceAll(out, `'`, `'\''`)
			}
			out = prefix + `'` + esc + `'`
		}
		return out
	}

	const wantCapReason = "Command exceeds wrapper/shell inspection depth limit and cannot be verified"
	const wantCapDeny = "[agy-dart sensitive-file] Command exceeds wrapper/shell inspection depth limit and cannot be verified, blocked by AGY_DART_SENSITIVE_FILE_GUARD=deny."

	makeEnv := func(dbPath, mode string) config.MapEnv {
		return config.MapEnv{
			Vars: map[string]string{
				"AGY_DART_DB_PATH":                dbPath,
				"AGY_DART_SENSITIVE_FILE_GUARD":   mode,
				"AGY_DART_DISABLE_STALL_WATCHDOG": "1",
			},
			HomeDir: ws,
			CwdDir:  ws,
		}
	}

	allowCases := []struct {
		name string
		cmd  string
	}{
		{"env_s_5x_double_echo_ok", wrapEnvSDouble("echo ok", 5)},
		{"env_s_5x_single_real_echo_ok", wrapEnvSSingleReal("echo ok", 5)},
		{"env_s_5x_empty_inline", `env -S '' -S '' -S '' -S '' -S '' echo ok`},
		{"env_split_string_5x_empty_inline", `env --split-string='' --split-string='' --split-string='' --split-string='' --split-string='' echo ok`},
		{"pipe_env_s_5x_double_echo_ok", `echo ok | ` + wrapEnvSDouble("echo ok", 5)},
		{"linear_8_env_assigns_echo_ok", `A=1 B=2 C=3 D=4 E=5 F=6 G=7 H=8 echo ok`},
		{"linear_4x_env_command_echo_ok", `env command env command env command env command echo ok`},
		{"linear_511_env_i_flags_echo_ok", "env " + strings.Repeat("-i ", 511) + "echo ok"},
		{"linear_511_env_i_wrappers_echo_ok", strings.Repeat("env -i ", 511) + "echo ok"},
	}

	for _, mode := range []string{"deny", "warn", "off"} {
		for _, tc := range allowCases {
			t.Run("allow_"+mode+"_"+tc.name, func(t *testing.T) {
				dbPath := filepath.Join(t.TempDir(), "allow.db")
				code, out, errStr := runHookJSON(t, PreToolUse, map[string]any{
					"conversationId": "conv-envs-allow-" + mode + "-" + tc.name,
					"cwd":            ws,
					"toolCall":       map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": tc.cmd}},
				}, makeEnv(dbPath, mode))
				m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
				if m["decision"] != "allow" {
					t.Fatalf("mode=%s %s: expected allow, got %v", mode, tc.name, m)
				}
				if _, err := os.Stat(dbPath); err == nil {
					t.Fatalf("mode=%s %s: unexpectedly created SQLite DB %s", mode, tc.name, dbPath)
				}
			})
		}
	}

	sensitiveInnerCases := []struct {
		name string
		cmd  string
	}{
		{"env_s_5x_double_cat_env", wrapEnvSDouble("cat .env", 5)},
		{"env_s_5x_single_real_cat_env", wrapEnvSSingleReal("cat .env", 5)},
	}
	const wantSensitiveDotEnvDeny = "[agy-dart sensitive-file] Command attempts to dump sensitive file '.env' (dotenv secrets file), blocked by AGY_DART_SENSITIVE_FILE_GUARD=deny."

	for _, tc := range sensitiveInnerCases {
		t.Run("sensitive_inner_deny_"+tc.name, func(t *testing.T) {
			dbPath := filepath.Join(t.TempDir(), "sensitive.db")
			code, out, errStr := runHookJSON(t, PreToolUse, map[string]any{
				"conversationId": "conv-envs-sens-" + tc.name,
				"cwd":            ws,
				"toolCall":       map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": tc.cmd}},
			}, makeEnv(dbPath, "deny"))
			m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
			if m["decision"] != "deny" || m["reason"] != wantSensitiveDotEnvDeny {
				t.Fatalf("sensitive inner %s: expected %q, got %v", tc.name, wantSensitiveDotEnvDeny, m)
			}
			if _, err := os.Stat(dbPath); err == nil {
				t.Fatalf("sensitive inner %s: unexpectedly created SQLite DB %s", tc.name, dbPath)
			}
		})
	}

	capCases := []struct {
		name string
		cmd  string
	}{
		{"env_s_6x_double_echo_ok", wrapEnvSDouble("echo ok", 6)},
		{"env_s_6x_single_real_echo_ok", wrapEnvSSingleReal("echo ok", 6)},
		{"env_s_6x_empty_inline", `env -S '' -S '' -S '' -S '' -S '' -S '' echo ok`},
		{"env_split_string_6x_empty_inline", `env --split-string='' --split-string='' --split-string='' --split-string='' --split-string='' --split-string='' echo ok`},
		{"env_s_6x_double_interleaved_echo_ok", wrapEnvSDoubleInterleaved("echo ok", 6)},
		{"env_s_6x_single_real_interleaved_echo_ok", wrapEnvSSingleRealInterleaved("echo ok", 6)},
		{"pipe_env_s_6x_double_echo_ok", `echo ok | ` + wrapEnvSDouble("echo ok", 6)},
		{"linear_512_env_i_flags_echo_ok", "env " + strings.Repeat("-i ", 512) + "echo ok"},
		{"linear_512_env_i_wrappers_echo_ok", strings.Repeat("env -i ", 512) + "echo ok"},
	}

	for _, tc := range capCases {
		t.Run("cap_deny_"+tc.name, func(t *testing.T) {
			dbPath := filepath.Join(t.TempDir(), "deny.db")
			code, out, errStr := runHookJSON(t, PreToolUse, map[string]any{
				"conversationId": "conv-envs-deny-" + tc.name,
				"cwd":            ws,
				"toolCall":       map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": tc.cmd}},
			}, makeEnv(dbPath, "deny"))
			m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
			if m["decision"] != "deny" || m["reason"] != wantCapDeny {
				t.Fatalf("deny %s: expected %q, got %v", tc.name, wantCapDeny, m)
			}
			if _, err := os.Stat(dbPath); err == nil {
				t.Fatalf("deny %s: unexpectedly created SQLite DB %s", tc.name, dbPath)
			}
		})

		t.Run("cap_warn_"+tc.name, func(t *testing.T) {
			dbPath := filepath.Join(t.TempDir(), "warn.db")
			envWarn := makeEnv(dbPath, "warn")
			payload := map[string]any{
				"conversationId": "conv-envs-warn-" + tc.name,
				"cwd":            ws,
				"toolCall":       map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": tc.cmd}},
			}
			code, out, errStr := runHookJSON(t, PreToolUse, payload, envWarn)
			m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
			reason, _ := m["reason"].(string)
			if m["decision"] != "deny" || !strings.Contains(reason, "warning") || !strings.Contains(reason, wantCapReason) {
				t.Fatalf("warn %s strike 1: expected cap warning deny, got %v", tc.name, m)
			}
			if _, err := os.Stat(dbPath); err != nil {
				t.Fatalf("warn %s strike 1: expected SQLite DB %s to exist: %v", tc.name, dbPath, err)
			}
			otherPayload := map[string]any{
				"conversationId": "conv-envs-warn-" + tc.name,
				"cwd":            ws,
				"toolCall":       map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": tc.cmd + " # other"}},
			}
			code, out, errStr = runHookJSON(t, PreToolUse, otherPayload, envWarn)
			m = assertSingleJSONLineZeroStderr(t, code, out, errStr)
			reason, _ = m["reason"].(string)
			if m["decision"] != "deny" || !strings.Contains(reason, "warning") || !strings.Contains(reason, wantCapReason) {
				t.Fatalf("warn %s distinct # other: expected cap warning deny, got %v", tc.name, m)
			}
			code, out, errStr = runHookJSON(t, PreToolUse, payload, envWarn)
			m = assertSingleJSONLineZeroStderr(t, code, out, errStr)
			if m["decision"] != "allow" {
				t.Fatalf("warn %s strike 2 repeat: expected allow, got %v", tc.name, m)
			}
		})

		t.Run("cap_off_"+tc.name, func(t *testing.T) {
			dbPath := filepath.Join(t.TempDir(), "off.db")
			code, out, errStr := runHookJSON(t, PreToolUse, map[string]any{
				"conversationId": "conv-envs-off-" + tc.name,
				"cwd":            ws,
				"toolCall":       map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": tc.cmd}},
			}, makeEnv(dbPath, "off"))
			m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
			if m["decision"] != "allow" {
				t.Fatalf("off %s: expected allow, got %v", tc.name, m)
			}
			if _, err := os.Stat(dbPath); err == nil {
				t.Fatalf("off %s: unexpectedly created SQLite DB %s", tc.name, dbPath)
			}
		})
	}
}

func TestEnvSSplitStateSpanBoundary(t *testing.T) {
	root := t.TempDir()
	benignDir := filepath.Join(root, "benign")
	sensDir := filepath.Join(root, "sens")
	if err := os.MkdirAll(benignDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(sensDir, 0o755); err != nil {
		t.Fatal(err)
	}
	envTarget := filepath.Join(sensDir, ".env")
	if err := os.WriteFile(envTarget, []byte("DUMMY=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(envTarget, filepath.Join(sensDir, "only_in_other.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(benignDir, "only_in_other.txt"), []byte("safe\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(benignDir, "benign.txt"), []byte("ok\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	bigLog := filepath.Join(benignDir, "big.log")
	if err := os.WriteFile(bigLog, []byte(strings.Repeat("x", 25000)), 0o644); err != nil {
		t.Fatal(err)
	}

	makeEnv := func(dbPath, mode string) config.MapEnv {
		return config.MapEnv{
			Vars: map[string]string{
				"AGY_DART_DB_PATH":                dbPath,
				"AGY_DART_SENSITIVE_FILE_GUARD":   mode,
				"AGY_DART_DISABLE_STALL_WATCHDOG": "1",
			},
			HomeDir: benignDir,
			CwdDir:  benignDir,
		}
	}

	const wantSensDeny = "[agy-dart sensitive-file] Command attempts to dump sensitive file 'only_in_other.txt' (dotenv secrets file), blocked by AGY_DART_SENSITIVE_FILE_GUARD=deny."
	const wantSensSplitDeny = "[agy-dart sensitive-file] Command references sensitive file 'only_in_other.txt' (dotenv secrets file) via env split-string, blocked by AGY_DART_SENSITIVE_FILE_GUARD=deny."

	sensDenyCases := []struct {
		name       string
		cmd        string
		wantReason string
	}{
		{"single_env_u_bs_C_only_in_other", `env -S 'env' -u 'a\' -C '` + sensDir + `' cat only_in_other.txt`, wantSensDeny},
		{"single_env_u_bs_C_only_in_other_head5", `env -S 'env' -u 'a\' -C '` + sensDir + `' cat only_in_other.txt | head -n 5`, wantSensDeny},
		{"double_env_u_bs_C_only_in_other", `env -S "env" -u 'a\' -C '` + sensDir + `' cat only_in_other.txt`, wantSensDeny},
		{"single_env_u_bs_C_sh_c_only_in_other", `env -S 'env' -u 'a\' -C '` + sensDir + `' sh -c 'cat only_in_other.txt'`, wantSensSplitDeny},
		{"nested_env_S_inner_sq_then_outer_u_bs", `env -S "env -S \"env\" -u 'a\\''" -u 'b\' -C '` + sensDir + `' cat only_in_other.txt`, wantSensDeny},
		{"nested_env_S_inner_bs_then_outer_u_bs", `env -S "env -S \"env\" -u 'a\\\\'" -u 'b\' -C '` + sensDir + `' cat only_in_other.txt`, wantSensDeny},
		{"nested_env_S_empty_inner_then_outer_u_bs", `env -S "env -S '' -u 'a\\''" -u 'b\' -C '` + sensDir + `' cat only_in_other.txt`, wantSensDeny},
		{"nested_env_S_trailing_u_then_outer_arg", `env -S "env -u" 'a\' -C '` + sensDir + `' cat only_in_other.txt`, wantSensDeny},
	}

	for _, tc := range sensDenyCases {
		t.Run("sens_deny_"+tc.name, func(t *testing.T) {
			dbPath := filepath.Join(t.TempDir(), "deny.db")
			code, out, errStr := runHookJSON(t, PreToolUse, map[string]any{
				"conversationId": "conv-span-sens-" + tc.name,
				"cwd":            benignDir,
				"toolCall":       map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": tc.cmd}},
			}, makeEnv(dbPath, "deny"))
			m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
			if m["decision"] != "deny" || m["reason"] != tc.wantReason {
				t.Fatalf("%s: expected %q, got %v", tc.name, tc.wantReason, m)
			}
			if _, err := os.Stat(dbPath); err == nil {
				t.Fatalf("%s: unexpectedly created SQLite DB %s", tc.name, dbPath)
			}
		})
	}

	warnCases := []struct {
		name string
		cmd  string
	}{
		{"single_env_u_bs_C_only_in_other", `env -S 'env' -u 'a\' -C '` + sensDir + `' cat only_in_other.txt`},
		{"single_env_u_bs_C_only_in_other_head5", `env -S 'env' -u 'a\' -C '` + sensDir + `' cat only_in_other.txt | head -n 5`},
	}

	for _, tc := range warnCases {
		t.Run("sens_warn_2strike_"+tc.name, func(t *testing.T) {
			dbPath := filepath.Join(t.TempDir(), "warn.db")
			envWarn := makeEnv(dbPath, "warn")
			payload := map[string]any{
				"conversationId": "conv-span-warn-" + tc.name,
				"cwd":            benignDir,
				"toolCall":       map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": tc.cmd}},
			}
			code, out, errStr := runHookJSON(t, PreToolUse, payload, envWarn)
			m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
			reason, _ := m["reason"].(string)
			if m["decision"] != "deny" || !strings.Contains(reason, "warning") || !strings.Contains(reason, "only_in_other.txt") {
				t.Fatalf("%s strike 1: expected warning deny for only_in_other.txt, got %v", tc.name, m)
			}
			if _, err := os.Stat(dbPath); err != nil {
				t.Fatalf("%s strike 1: expected SQLite DB %s to exist: %v", tc.name, dbPath, err)
			}
			code, out, errStr = runHookJSON(t, PreToolUse, payload, envWarn)
			m = assertSingleJSONLineZeroStderr(t, code, out, errStr)
			if m["decision"] != "allow" {
				t.Fatalf("%s strike 2: expected allow, got %v", tc.name, m)
			}
		})
	}

	unpagedCases := []struct {
		name string
		cmd  string
	}{
		{"single_env_u_bs_abs_big_log", `env -S 'env' -u 'a\' cat '` + bigLog + `'`},
		{"single_env_u_bs_C_big_log", `env -S 'env' -u 'a\' -C '` + benignDir + `' cat big.log`},
	}

	for _, tc := range unpagedCases {
		t.Run("unpaged_deny_"+tc.name, func(t *testing.T) {
			dbPath := filepath.Join(t.TempDir(), "unpaged.db")
			code, out, errStr := runHookJSON(t, PreToolUse, map[string]any{
				"conversationId": "conv-span-unpaged-" + tc.name,
				"cwd":            benignDir,
				"toolCall":       map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": tc.cmd}},
			}, makeEnv(dbPath, "deny"))
			m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
			reason, _ := m["reason"].(string)
			if m["decision"] != "deny" || !strings.Contains(reason, "[agy-dart protection]") {
				t.Fatalf("%s: expected [agy-dart protection] deny, got %v", tc.name, m)
			}
			if _, err := os.Stat(dbPath); err == nil {
				t.Fatalf("%s: unexpectedly created SQLite DB %s", tc.name, dbPath)
			}
		})
	}

	t.Run("allow_benign_control_head5", func(t *testing.T) {
		dbPath := filepath.Join(t.TempDir(), "allow.db")
		cmd := `env -S 'env' -u 'a\' -C '` + benignDir + `' cat benign.txt | head -n 5`
		code, out, errStr := runHookJSON(t, PreToolUse, map[string]any{
			"conversationId": "conv-span-allow-benign",
			"cwd":            benignDir,
			"toolCall":       map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": cmd}},
		}, makeEnv(dbPath, "deny"))
		m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
		if m["decision"] != "allow" {
			t.Fatalf("expected allow, got %v", m)
		}
		if _, err := os.Stat(dbPath); err == nil {
			t.Fatalf("unexpectedly created SQLite DB %s", dbPath)
		}
	})

	t.Run("unit_nested_spliced_span_boundary", func(t *testing.T) {
		for _, cmd := range []string{
			`env -S "env -S \"env\" -u 'a\\''" -u 'b\' -C '` + sensDir + `' cat only_in_other.txt`,
			`env -S "env -u 'a\\''" -u 'b\' -C '` + sensDir + `' cat only_in_other.txt`,
			`env -S "FOO=1 env -u 'a\\''" -u 'b\' -C '` + sensDir + `' cat only_in_other.txt`,
			`env -S "env -S 'command env' -u 'a\\''" -u 'b\' -C '` + sensDir + `' cat only_in_other.txt`,
		} {
			norm, meta := normalizeShellDumpCommandPrefixWithMeta(cmd, 0)
			if norm != "cat only_in_other.txt" {
				t.Fatalf("cmd=%s: norm = %q, want %q", cmd, norm, "cat only_in_other.txt")
			}
			if len(meta.chdirDirs) != 1 || meta.chdirDirs[0] != sensDir {
				t.Fatalf("cmd=%s: chdirDirs = %v, want [%q]", cmd, meta.chdirDirs, sensDir)
			}
		}
		nestedCmd := `env -S "FOO=1 env -u 'a\\''" -u 'b\' -C '` + sensDir + `' sh -c 'cat only_in_other.txt'`
		nested, nmeta := extractNestedShellCommandsWithMeta(nestedCmd, "", 0)
		if len(nested) != 1 || nested[0].command != "cat only_in_other.txt" {
			t.Fatalf("nested = %+v, want [cat only_in_other.txt]", nested)
		}
		if len(nmeta.chdirDirs) != 1 || nmeta.chdirDirs[0] != sensDir {
			t.Fatalf("nmeta.chdirDirs = %v, want [%q]", nmeta.chdirDirs, sensDir)
		}
	})
}

func TestNohupWrapperHardening(t *testing.T) {
	root := t.TempDir()
	benignDir := filepath.Join(root, "benign")
	sensDir := filepath.Join(root, "sens")
	if err := os.MkdirAll(benignDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(sensDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(benignDir, ".env"), []byte("DUMMY=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	sensEnv := filepath.Join(sensDir, ".env")
	if err := os.WriteFile(sensEnv, []byte("DUMMY=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(sensEnv, filepath.Join(sensDir, "only_in_other.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(benignDir, "only_in_other.txt"), []byte("safe\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(benignDir, "big.log"), []byte(strings.Repeat("x", 25000)), 0o644); err != nil {
		t.Fatal(err)
	}

	makeEnv := func(dbPath, mode string) config.MapEnv {
		return config.MapEnv{
			Vars: map[string]string{
				"AGY_DART_DB_PATH":                dbPath,
				"AGY_DART_SENSITIVE_FILE_GUARD":   mode,
				"AGY_DART_DISABLE_STALL_WATCHDOG": "1",
			},
			HomeDir: benignDir,
			CwdDir:  benignDir,
		}
	}

	const (
		wantDotEnvDeny      = "[agy-dart sensitive-file] Command attempts to dump sensitive file '.env' (dotenv secrets file), blocked by AGY_DART_SENSITIVE_FILE_GUARD=deny."
		wantOnlyInOtherDeny = "[agy-dart sensitive-file] Command attempts to dump sensitive file 'only_in_other.txt' (dotenv secrets file), blocked by AGY_DART_SENSITIVE_FILE_GUARD=deny."
		wantCapDeny         = "[agy-dart sensitive-file] Command exceeds wrapper/shell inspection depth limit and cannot be verified, blocked by AGY_DART_SENSITIVE_FILE_GUARD=deny."
	)

	sensDenyCases := []struct {
		name       string
		cmd        string
		wantReason string
	}{
		{"nohup_cat_env", `nohup cat .env`, wantDotEnvDeny},
		{"nohup_dashdash_cat_env", `nohup -- cat .env`, wantDotEnvDeny},
		{"nohup_bash_lc_cat_env", `nohup bash -lc 'cat .env'`, wantDotEnvDeny},
		{"nohup_env_C_only_in_other", `nohup env -C '` + sensDir + `' cat only_in_other.txt`, wantOnlyInOtherDeny},
		{"nohup_dashdash_env_C_only_in_other", `nohup -- env -C '` + sensDir + `' cat only_in_other.txt`, wantOnlyInOtherDeny},
		{"env_S_nohup_env_u_bs_C_only_in_other", `env -S 'nohup env' -u 'a\' -C '` + sensDir + `' cat only_in_other.txt`, wantOnlyInOtherDeny},
		{"env_S_nohup_dashdash_u_bs_C_only_in_other", `env -S 'nohup --' env -u 'a\' -C '` + sensDir + `' cat only_in_other.txt`, wantOnlyInOtherDeny},
		{"nohup_512x_echo_ok_cap", strings.Repeat("nohup ", 512) + "echo ok", wantCapDeny},
	}

	for _, tc := range sensDenyCases {
		t.Run("deny_"+tc.name, func(t *testing.T) {
			dbPath := filepath.Join(t.TempDir(), "deny.db")
			code, out, errStr := runHookJSON(t, PreToolUse, map[string]any{
				"conversationId": "conv-nohup-deny-" + tc.name,
				"cwd":            benignDir,
				"toolCall":       map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": tc.cmd}},
			}, makeEnv(dbPath, "deny"))
			m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
			if m["decision"] != "deny" || m["reason"] != tc.wantReason {
				t.Fatalf("%s: expected %q, got %v", tc.name, tc.wantReason, m)
			}
			if _, err := os.Stat(dbPath); err == nil {
				t.Fatalf("%s: unexpectedly created SQLite DB %s", tc.name, dbPath)
			}
		})
	}

	t.Run("warn_2strike_nohup_cat_env", func(t *testing.T) {
		dbPath := filepath.Join(t.TempDir(), "warn.db")
		envWarn := makeEnv(dbPath, "warn")
		payload := map[string]any{
			"conversationId": "conv-nohup-warn",
			"cwd":            benignDir,
			"toolCall":       map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": `nohup cat .env`}},
		}
		code, out, errStr := runHookJSON(t, PreToolUse, payload, envWarn)
		m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
		reason, _ := m["reason"].(string)
		if m["decision"] != "deny" || !strings.Contains(reason, "warning") || !strings.Contains(reason, ".env") {
			t.Fatalf("strike 1 expected warning deny for .env, got %v", m)
		}
		if _, err := os.Stat(dbPath); err != nil {
			t.Fatalf("strike 1 expected SQLite DB %s to exist: %v", dbPath, err)
		}
		code, out, errStr = runHookJSON(t, PreToolUse, payload, envWarn)
		m = assertSingleJSONLineZeroStderr(t, code, out, errStr)
		if m["decision"] != "allow" {
			t.Fatalf("strike 2 expected allow, got %v", m)
		}
	})

	t.Run("deny_unpaged_nohup_cat_big_log", func(t *testing.T) {
		dbPath := filepath.Join(t.TempDir(), "big.db")
		code, out, errStr := runHookJSON(t, PreToolUse, map[string]any{
			"conversationId": "conv-nohup-big",
			"cwd":            benignDir,
			"toolCall":       map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": `nohup cat big.log`}},
		}, makeEnv(dbPath, "deny"))
		m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
		reason, _ := m["reason"].(string)
		if m["decision"] != "deny" || !strings.Contains(reason, "[agy-dart protection]") {
			t.Fatalf("expected [agy-dart protection] deny, got %v", m)
		}
		if _, err := os.Stat(dbPath); err == nil {
			t.Fatalf("unexpectedly created SQLite DB %s", dbPath)
		}
	})

	for _, tc := range []struct {
		name string
		cmd  string
	}{
		{"nohup_cat_big_log_head5", `nohup cat big.log | head -n 5`},
		{"nohup_echo_ok", `nohup echo ok`},
		{"nohup_dashdash_echo_ok", `nohup -- echo ok`},
		{"nohup_bare", `nohup`},
		{"nohup_bare_dashdash", `nohup --`},
		{"nohup_511x_echo_ok", strings.Repeat("nohup ", 511) + "echo ok"},
	} {
		t.Run("allow_"+tc.name, func(t *testing.T) {
			dbPath := filepath.Join(t.TempDir(), "allow.db")
			code, out, errStr := runHookJSON(t, PreToolUse, map[string]any{
				"conversationId": "conv-nohup-allow-" + tc.name,
				"cwd":            benignDir,
				"toolCall":       map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": tc.cmd}},
			}, makeEnv(dbPath, "deny"))
			m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
			if m["decision"] != "allow" {
				t.Fatalf("%s: expected allow, got %v", tc.name, m)
			}
			if _, err := os.Stat(dbPath); err == nil {
				t.Fatalf("%s: unexpectedly created SQLite DB %s", tc.name, dbPath)
			}
		})
	}
}

func TestCombinedEnvSAndShellDepthCap(t *testing.T) {
	ws := t.TempDir()
	wrapAlt := func(inner string, layers int, startWithEnvS bool) string {
		out := inner
		for i := layers - 1; i >= 0; i-- {
			isEnv := (i%2 == 0) == startWithEnvS
			esc := strings.ReplaceAll(strings.ReplaceAll(out, `\`, `\\`), `"`, `\"`)
			if isEnv {
				out = `env -S "` + esc + `"`
			} else {
				out = `sh -c "` + esc + `"`
			}
		}
		return out
	}

	const (
		wantCapReason = "Command exceeds wrapper/shell inspection depth limit and cannot be verified"
		wantCapDeny   = "[agy-dart sensitive-file] Command exceeds wrapper/shell inspection depth limit and cannot be verified, blocked by AGY_DART_SENSITIVE_FILE_GUARD=deny."
	)

	makeEnv := func(dbPath, mode string) config.MapEnv {
		return config.MapEnv{
			Vars: map[string]string{
				"AGY_DART_DB_PATH":                dbPath,
				"AGY_DART_SENSITIVE_FILE_GUARD":   mode,
				"AGY_DART_DISABLE_STALL_WATCHDOG": "1",
			},
			HomeDir: ws,
			CwdDir:  ws,
		}
	}

	allowCases := []struct {
		name string
		cmd  string
	}{
		{"alt_5x_envs_first_echo_ok", wrapAlt("echo ok", 5, true)},
		{"alt_5x_sh_first_echo_ok", wrapAlt("echo ok", 5, false)},
		{"envs_with_outer_4x_sh_cmdsubst", `env -S "echo ok" $(sh -c "sh -c \"sh -c \\\"sh -c echo\\\"\"")`},
	}

	for _, mode := range []string{"deny", "warn", "off"} {
		for _, tc := range allowCases {
			t.Run("allow_"+mode+"_"+tc.name, func(t *testing.T) {
				dbPath := filepath.Join(t.TempDir(), "allow.db")
				code, out, errStr := runHookJSON(t, PreToolUse, map[string]any{
					"conversationId": "conv-alt-allow-" + mode + "-" + tc.name,
					"cwd":            ws,
					"toolCall":       map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": tc.cmd}},
				}, makeEnv(dbPath, mode))
				m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
				if m["decision"] != "allow" {
					t.Fatalf("mode=%s %s cmd=%s: expected allow, got %v", mode, tc.name, tc.cmd, m)
				}
				if _, err := os.Stat(dbPath); err == nil {
					t.Fatalf("mode=%s %s: unexpectedly created SQLite DB %s", mode, tc.name, dbPath)
				}
			})
		}
	}

	for _, tc := range []struct {
		name string
		cmd  string
	}{
		{"alt_5x_envs_first_cat_env", wrapAlt("cat .env", 5, true)},
		{"alt_5x_sh_first_cat_env", wrapAlt("cat .env", 5, false)},
	} {
		t.Run("sens_deny_"+tc.name, func(t *testing.T) {
			dbPath := filepath.Join(t.TempDir(), "sens.db")
			code, out, errStr := runHookJSON(t, PreToolUse, map[string]any{
				"conversationId": "conv-alt-sens-" + tc.name,
				"cwd":            ws,
				"toolCall":       map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": tc.cmd}},
			}, makeEnv(dbPath, "deny"))
			m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
			reason, _ := m["reason"].(string)
			if m["decision"] != "deny" || !strings.HasPrefix(reason, "[agy-dart sensitive-file]") || !strings.Contains(reason, "dotenv secrets file") || strings.Contains(reason, wantCapReason) {
				t.Fatalf("%s cmd=%s: expected sensitive-file deny for .env, got %v", tc.name, tc.cmd, m)
			}
			if _, err := os.Stat(dbPath); err == nil {
				t.Fatalf("%s: unexpectedly created SQLite DB %s", tc.name, dbPath)
			}
		})
	}

	capCases := []struct {
		name string
		cmd  string
	}{
		{"alt_6x_envs_first_echo_ok", wrapAlt("echo ok", 6, true)},
		{"alt_6x_sh_first_echo_ok", wrapAlt("echo ok", 6, false)},
	}

	for _, tc := range capCases {
		t.Run("cap_deny_"+tc.name, func(t *testing.T) {
			dbPath := filepath.Join(t.TempDir(), "deny.db")
			code, out, errStr := runHookJSON(t, PreToolUse, map[string]any{
				"conversationId": "conv-alt-deny-" + tc.name,
				"cwd":            ws,
				"toolCall":       map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": tc.cmd}},
			}, makeEnv(dbPath, "deny"))
			m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
			if m["decision"] != "deny" || m["reason"] != wantCapDeny {
				t.Fatalf("deny %s cmd=%s: expected %q, got %v", tc.name, tc.cmd, wantCapDeny, m)
			}
			if _, err := os.Stat(dbPath); err == nil {
				t.Fatalf("deny %s: unexpectedly created SQLite DB %s", tc.name, dbPath)
			}
		})

		t.Run("cap_warn_"+tc.name, func(t *testing.T) {
			dbPath := filepath.Join(t.TempDir(), "warn.db")
			envWarn := makeEnv(dbPath, "warn")
			payload := map[string]any{
				"conversationId": "conv-alt-warn-" + tc.name,
				"cwd":            ws,
				"toolCall":       map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": tc.cmd}},
			}
			code, out, errStr := runHookJSON(t, PreToolUse, payload, envWarn)
			m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
			reason, _ := m["reason"].(string)
			if m["decision"] != "deny" || !strings.Contains(reason, "warning") || !strings.Contains(reason, wantCapReason) {
				t.Fatalf("warn %s strike 1: expected cap warning deny, got %v", tc.name, m)
			}
			if _, err := os.Stat(dbPath); err != nil {
				t.Fatalf("warn %s strike 1: expected SQLite DB %s to exist: %v", tc.name, dbPath, err)
			}
			otherPayload := map[string]any{
				"conversationId": "conv-alt-warn-" + tc.name,
				"cwd":            ws,
				"toolCall":       map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": tc.cmd + " # other"}},
			}
			code, out, errStr = runHookJSON(t, PreToolUse, otherPayload, envWarn)
			m = assertSingleJSONLineZeroStderr(t, code, out, errStr)
			reason, _ = m["reason"].(string)
			if m["decision"] != "deny" || !strings.Contains(reason, "warning") || !strings.Contains(reason, wantCapReason) {
				t.Fatalf("warn %s distinct # other: expected cap warning deny, got %v", tc.name, m)
			}
			code, out, errStr = runHookJSON(t, PreToolUse, payload, envWarn)
			m = assertSingleJSONLineZeroStderr(t, code, out, errStr)
			if m["decision"] != "allow" {
				t.Fatalf("warn %s strike 2 repeat: expected allow, got %v", tc.name, m)
			}
		})

		t.Run("cap_off_"+tc.name, func(t *testing.T) {
			dbPath := filepath.Join(t.TempDir(), "off.db")
			code, out, errStr := runHookJSON(t, PreToolUse, map[string]any{
				"conversationId": "conv-alt-off-" + tc.name,
				"cwd":            ws,
				"toolCall":       map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": tc.cmd}},
			}, makeEnv(dbPath, "off"))
			m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
			if m["decision"] != "allow" {
				t.Fatalf("off %s: expected allow, got %v", tc.name, m)
			}
			if _, err := os.Stat(dbPath); err == nil {
				t.Fatalf("off %s: unexpectedly created SQLite DB %s", tc.name, dbPath)
			}
		})
	}
}
func TestEnvSplitStringDepthCapParity(t *testing.T) {
	ws := t.TempDir()
	wrapEnvS := func(inner string, levels int) string {
		cmd := inner
		for range levels {
			cmd = "env -S '" + strings.ReplaceAll(cmd, "'", `'\''`) + "'"
		}
		return cmd
	}
	newEnv := func() (config.MapEnv, string) {
		dbPath := filepath.Join(t.TempDir(), "cap.db")
		return config.MapEnv{
			Vars: map[string]string{
				"AGY_DART_DB_PATH":                dbPath,
				"AGY_DART_SENSITIVE_FILE_GUARD":   "deny",
				"AGY_DART_DISABLE_STALL_WATCHDOG": "1",
			},
			HomeDir: ws,
			CwdDir:  ws,
		}, dbPath
	}

	const capDenyMsg = "[agy-dart sensitive-file] Command exceeds wrapper/shell inspection depth limit and cannot be verified, blocked by AGY_DART_SENSITIVE_FILE_GUARD=deny."

	t.Run("nested_6_env_S_deny", func(t *testing.T) {
		env, dbPath := newEnv()
		code, out, errStr := runHookJSON(t, PreToolUse, map[string]any{
			"conversationId": "conv-env-s-6",
			"cwd":            ws,
			"toolCall":       map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": wrapEnvS("echo ok", 6)}},
		}, env)
		m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
		reason, _ := m["reason"].(string)
		if m["decision"] != "deny" || reason != capDenyMsg {
			t.Fatalf("got decision=%v reason=%q, want deny %q", m["decision"], reason, capDenyMsg)
		}
		if _, err := os.Stat(dbPath); !os.IsNotExist(err) {
			t.Fatalf("deny mode should not touch sqlite db (err=%v)", err)
		}
	})

	t.Run("linear_10_env_assignments_allow", func(t *testing.T) {
		env, dbPath := newEnv()
		var assigns []string
		for i := range 10 {
			assigns = append(assigns, "K"+string(rune('0'+i))+"=v")
		}
		cmd := strings.Join(assigns, " ") + " echo ok"
		code, out, errStr := runHookJSON(t, PreToolUse, map[string]any{
			"conversationId": "conv-env-linear-10",
			"cwd":            ws,
			"toolCall":       map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": cmd}},
		}, env)
		m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
		if m["decision"] != "allow" {
			t.Fatalf("got decision=%v (raw=%s), want allow", m["decision"], out)
		}
		if _, err := os.Stat(dbPath); !os.IsNotExist(err) {
			t.Fatalf("allow path should not touch sqlite db (err=%v)", err)
		}
	})
}
