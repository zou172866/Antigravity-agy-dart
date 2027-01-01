package hooks

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agy-dart/internal/checkid"
	"agy-dart/internal/config"
	"agy-dart/internal/handoff"
	"agy-dart/internal/identity"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/security"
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
	// Benign env -S in warn mode still fails closed (warns on strike 1, allows on strike 2);
	// normal benign commands keep 0-SQLite fast path.
	freshWarnDB := filepath.Join(t.TempDir(), "warn-benign.db")
	code, out, errStr = runHookJSON(t, PreToolUse, map[string]any{
		"conversationId": "conv-env-s-warn-benign",
		"cwd":            ws,
		"toolCall":       map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": `echo hello`}},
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
		t.Fatalf("expected benign command in warn mode to allow, got %v", m)
	}
	if _, err := os.Stat(freshWarnDB); err == nil {
		t.Fatalf("expected benign command in warn mode to keep 0-SQLite, found %s", freshWarnDB)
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
		`env -i echo hello`,
		`env FOO=1 command -v cat`,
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

func TestPOSIXDoubleQuoteDecoding(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want string
	}{
		{`"cat\_.env"`, `cat\_.env`},
		{`"C:\bin\agy-dart.exe"`, `C:\bin\agy-dart.exe`},
		{`"a\"b\\c\` + "`" + `d\$e"`, "a\"b\\c`d$e"},
		{"\"a\\\nb\"", "ab"},
		{`'cat\_.env'`, `cat\_.env`},
	} {
		res := security.AnalyzeShell(tc.in, security.ShellPosix)
		if res.ParseError != "" || len(res.Stages) != 1 || len(res.Stages[0].Args) != 1 || res.Stages[0].Args[0].Value != tc.want {
			t.Errorf("AnalyzeShell(%q, ShellPosix) = %+v, want single arg %q", tc.in, res, tc.want)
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
			`env --chdir=` + targetWS + ` cat benign.txt | head -n 5`,
			`env -C dir-a -C dir-b cat same.txt | head -n 5`,
			`env -C dir-a env -C dir-b cat target.txt | head -n 5`,
			`env --unset=FOO --chdir=` + targetWS + ` cat benign.txt | head -n 5`,
			`env - -C dir-b cat target.txt | head -n 5`,
			`env - echo hello`,
			`env - -- cat ` + envFile,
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
	stageCases := []struct {
		name      string
		in        string
		wantVerbs []string
	}{
		{"bg_amp", `echo ok & sh -c 'cat .env'`, []string{"echo", "sh"}},
		{"leading_amp", `& sh -c 'cat .env'`, []string{"sh"}},
		{"fd_dup_2_to_1", `cat big.log 2>&1 | head -n 50`, []string{"cat", "head"}},
		{"fd_dup_gt_amp", `echo hi >&2`, []string{"echo"}},
		{"fd_dup_lt_amp", `cat <&0`, []string{"cat"}},
		{"redir_amp_gt", `echo hi &>out`, []string{"echo"}},
		{"redir_amp_gtgt", `echo hi &>>out`, []string{"echo"}},
		{"pipe_amp_kept_for_pipe_splitter", `echo ok |& sh -c 'cat .env'`, []string{"echo", "sh"}},
		{"esc_pipe_amp", `echo ok \|& sh -c 'cat .env'`, []string{"echo", "sh"}},
		{"esc_gt_amp", `echo ok \>& sh -c 'cat .env'`, []string{"echo", "sh"}},
		{"esc_lt_amp", `echo ok \<& sh -c 'cat .env'`, []string{"echo", "sh"}},
		{"esc3_gt_amp", `echo ok \\\>& sh -c 'cat .env'`, []string{"echo", "sh"}},
		{"esc3_pipe_amp", `echo ok \\\|& sh -c 'cat .env'`, []string{"echo", "sh"}},
		{"esc2_pipe_amp", `echo ok \\|& sh -c 'cat .env'`, []string{"echo", "sh"}},
		{"esc2_gt_amp", `echo ok \\>& sh -c 'cat .env'`, []string{"echo"}},
		{"and_and_split", `echo ok && echo hi`, []string{"echo", "echo"}},
		{"pipe_amp_spaced", `echo ok |& sh -c 'cat .env'`, []string{"echo", "sh"}},
		{"pipe_amp_tight", `echo ok|&sh -c 'cat .env'`, []string{"echo", "sh"}},
		{"pipe_then_pipe_amp", `echo a | cat |& sh -c 'cat .env'`, []string{"echo", "cat", "sh"}},
		{"or_or_split", `echo ok || echo hi`, []string{"echo", "echo"}},
	}
	for _, tc := range stageCases {
		t.Run("parse_"+tc.name, func(t *testing.T) {
			res := security.AnalyzeShell(tc.in, security.ShellAuto)
			if len(res.Stages) != len(tc.wantVerbs) {
				t.Fatalf("AnalyzeShell(%q) stage count = %d (%+v), want %v", tc.in, len(res.Stages), res.Stages, tc.wantVerbs)
			}
			for i, wantVerb := range tc.wantVerbs {
				if len(res.Stages[i].Args) == 0 || res.Stages[i].Args[0].Value != wantVerb {
					t.Fatalf("AnalyzeShell(%q) stage[%d] = %+v, want verb %q", tc.in, i, res.Stages[i].Args, wantVerb)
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
		{"sh_c_cat_big_log_grep_head5", benignDir, `sh -c 'cat big.log' | grep line | head -n 5`},
		{"sh_c_cat_big_log_pipeamp_head5", benignDir, `sh -c 'cat big.log' |& head -n 5`},
		{"sh_c_cat_big_log_head5_semi_echo", benignDir, `sh -c 'cat big.log' | head -n 5; echo ok`},
		{"env_C_benign_only_in_other", symDir, `env -C "` + benignDir + `" cat only_in_other.txt | head -n 5`},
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
		{"nohup_16x_echo_ok_cap", strings.Repeat("nohup ", 16) + "echo ok", wantCapDeny},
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
		{"nohup_15x_echo_ok", strings.Repeat("nohup ", 15) + "echo ok"},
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

func TestUninspectableWrappersFailClosed(t *testing.T) {
	ws := t.TempDir()
	const capDenyMsg = "[agy-dart sensitive-file] Command exceeds wrapper/shell inspection depth limit and cannot be verified, blocked by AGY_DART_SENSITIVE_FILE_GUARD=deny."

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

	for _, tc := range []struct {
		name string
		cmd  string
	}{
		{"env_S_simple", `env -S 'echo hello'`},
		{"env_split_string_long", `env --split-string='cat .env' | head -n 50`},
		{"env_unknown_flag", `env --block-signal=INT cat .env | head -n 50`},
		{"ansic_quote_direct", `cat $'\x2eenv' | head -n 50`},
		{"ansic_quote_nested_bash", `bash -c "cat $'\x2eenv'" | head -n 50`},
		{"wrapper_step_cap_16x", strings.Repeat("env -i ", 16) + "echo ok"},
	} {
		t.Run("deny_"+tc.name, func(t *testing.T) {
			dbPath := filepath.Join(t.TempDir(), "deny.db")
			code, out, errStr := runHookJSON(t, PreToolUse, map[string]any{
				"conversationId": "conv-fc-deny-" + tc.name,
				"cwd":            ws,
				"toolCall":       map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": tc.cmd}},
			}, makeEnv(dbPath, "deny"))
			m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
			if m["decision"] != "deny" || m["reason"] != capDenyMsg {
				t.Fatalf("deny %s: got %v, want %q", tc.name, m, capDenyMsg)
			}
			if _, err := os.Stat(dbPath); !os.IsNotExist(err) {
				t.Fatalf("deny %s: unexpectedly touched sqlite db", tc.name)
			}
		})

		t.Run("off_"+tc.name, func(t *testing.T) {
			dbPath := filepath.Join(t.TempDir(), "off.db")
			code, out, errStr := runHookJSON(t, PreToolUse, map[string]any{
				"conversationId": "conv-fc-off-" + tc.name,
				"cwd":            ws,
				"toolCall":       map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": tc.cmd}},
			}, makeEnv(dbPath, "off"))
			m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
			if m["decision"] != "allow" {
				t.Fatalf("off %s: expected allow, got %v", tc.name, m)
			}
			if _, err := os.Stat(dbPath); !os.IsNotExist(err) {
				t.Fatalf("off %s: unexpectedly touched sqlite db", tc.name)
			}
		})
	}

	t.Run("linear_10_env_assignments_and_quoted_ansic_allow", func(t *testing.T) {
		var assigns []string
		for i := range 10 {
			assigns = append(assigns, "K"+string(rune('0'+i))+"=v")
		}
		for _, cmd := range []string{
			strings.Join(assigns, " ") + " echo ok",
			`echo "literal $'not ansi'"`,
		} {
			dbPath := filepath.Join(t.TempDir(), "allow.db")
			code, out, errStr := runHookJSON(t, PreToolUse, map[string]any{
				"conversationId": "conv-fc-allow",
				"cwd":            ws,
				"toolCall":       map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": cmd}},
			}, makeEnv(dbPath, "deny"))
			m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
			if m["decision"] != "allow" {
				t.Fatalf("cmd=%q: expected allow, got %v", cmd, m)
			}
			if _, err := os.Stat(dbPath); !os.IsNotExist(err) {
				t.Fatalf("cmd=%q: unexpectedly touched sqlite db", cmd)
			}
		}
	})
}
