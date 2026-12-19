package hooks

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"agy-dart/internal/config"
	"agy-dart/internal/diag"
	"agy-dart/internal/edit"
	"agy-dart/internal/identity"
	"agy-dart/internal/lease"
	"agy-dart/internal/notify"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/proc"
	"agy-dart/internal/store"
)

func runHookJSON(t *testing.T, ev Event, payload any, env config.MapEnv) (int, string, string) {
	t.Helper()
	var raw []byte
	switch v := payload.(type) {
	case string:
		raw = []byte(v)
	case []byte:
		raw = v
	default:
		var err error
		raw, err = json.Marshal(v)
		if err != nil {
			t.Fatalf("marshal payload: %v", err)
		}
	}
	var out, errBuf bytes.Buffer
	code := Run(ev, proc.Stdio{
		In:  bytes.NewReader(raw),
		Out: &out,
		Err: &errBuf,
	}, env)
	return code, out.String(), errBuf.String()
}

func assertSingleJSONLineZeroStderr(t *testing.T, code int, out, errStr string) map[string]any {
	t.Helper()
	if code != 0 {
		t.Fatalf("expected exit 0, got %d", code)
	}
	if errStr != "" {
		t.Fatalf("expected 0-byte stderr, got %q", errStr)
	}
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if len(lines) != 1 || lines[0] == "" {
		t.Fatalf("expected exact 1 JSON line on stdout, got %q", out)
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &m); err != nil {
		t.Fatalf("stdout is not valid JSON (%q): %v", lines[0], err)
	}
	return m
}

func TestZeroSQLiteFastPaths(t *testing.T) {
	tmp := t.TempDir()
	dbPath := filepath.Join(tmp, "context.db")
	env := config.MapEnv{
		Vars: map[string]string{
			"AGY_DART_DB_PATH":                          dbPath,
			"AGY_DART_SENSITIVE_FILE_GUARD":             "off",
			"AGY_DART_IDLE_WAKEUP_GUARD":                "off",
			"AGY_DART_DISABLE_CACHE_WATCH":              "1",
			"AGY_DART_DISABLE_STALL_WATCHDOG":           "1",
			"AGY_DART_DISABLE_TTL_DESKTOP_NOTIFY":       "1",
			"AGY_DART_DISABLE_TTL_KEEPALIVE":            "1",
			"AGY_DART_DISABLE_QUOTA_WATCH":              "1",
			"AGY_DART_DISABLE_POST_COMPACT_AUTO_INJECT": "1",
		},
		HomeDir: tmp,
		CwdDir:  tmp,
	}

	code, out, errStr := runHookJSON(t, Stop, map[string]any{"conversationId": "c1"}, env)
	m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
	if m["decision"] != "allow" {
		t.Fatalf("Stop expected allow, got %v", m)
	}
	if _, err := os.Stat(dbPath); !os.IsNotExist(err) {
		t.Fatalf("Stop created DB unexpectedly")
	}

	agentsFile := filepath.Join(tmp, "AGENTS.md")
	_ = os.WriteFile(agentsFile, []byte("# rules\n"), 0o644)
	code, out, errStr = runHookJSON(t, PreToolUse, map[string]any{
		"conversationId": "c1",
		"cwd":            tmp,
		"toolCall": map[string]any{
			"name": "read_file",
			"args": map[string]any{"Path": agentsFile},
		},
	}, env)
	m = assertSingleJSONLineZeroStderr(t, code, out, errStr)
	if m["decision"] != "allow" {
		t.Fatalf("PreToolUse AGENTS.md expected allow, got %v", m)
	}
	if _, err := os.Stat(dbPath); !os.IsNotExist(err) {
		t.Fatalf("PreToolUse AGENTS.md created DB unexpectedly")
	}

	binFile := filepath.Join(tmp, "data.bin")
	_ = os.WriteFile(binFile, []byte{0x00, 0x01, 0x02, 0x03}, 0o644)
	code, out, errStr = runHookJSON(t, PreToolUse, map[string]any{
		"conversationId": "c1",
		"cwd":            tmp,
		"toolCall": map[string]any{
			"name": "read_file",
			"args": map[string]any{"Path": binFile},
		},
	}, env)
	assertSingleJSONLineZeroStderr(t, code, out, errStr)
	if _, err := os.Stat(dbPath); !os.IsNotExist(err) {
		t.Fatalf("PreToolUse binary created DB unexpectedly")
	}

	code, out, errStr = runHookJSON(t, PreToolUse, map[string]any{
		"conversationId": "c1",
		"toolCall":       map[string]any{"name": "list_dir", "args": map[string]any{"Path": tmp}},
	}, env)
	assertSingleJSONLineZeroStderr(t, code, out, errStr)
	if _, err := os.Stat(dbPath); !os.IsNotExist(err) {
		t.Fatalf("PreToolUse unmanaged tool created DB unexpectedly")
	}

	code, out, errStr = runHookJSON(t, PostToolUse, map[string]any{
		"conversationId": "c1",
		"toolCall":       map[string]any{"name": "read_file", "args": map[string]any{"Path": agentsFile}},
	}, env)
	assertSingleJSONLineZeroStderr(t, code, out, errStr)
	if _, err := os.Stat(dbPath); !os.IsNotExist(err) {
		t.Fatalf("PostToolUse benign read created DB unexpectedly")
	}

	code, out, errStr = runHookJSON(t, PreInvocation, map[string]any{
		"conversationId": "c1",
	}, env)
	assertSingleJSONLineZeroStderr(t, code, out, errStr)
	if _, err := os.Stat(dbPath); !os.IsNotExist(err) {
		t.Fatalf("PreInvocation guardOnly created DB unexpectedly")
	}
}

func TestPreToolUseSensitiveGuardDedupDiffSizeDaemonCLIAndClaude(t *testing.T) {
	tmp := t.TempDir()
	dbPath := filepath.Join(tmp, "context.db")
	env := config.MapEnv{
		Vars: map[string]string{
			"AGY_DART_DB_PATH":                             dbPath,
			"AGY_DART_SENSITIVE_FILE_GUARD":                "deny",
			"AGY_DART_READ_DEDUP":                          "1",
			"AGY_DART_READ_DEDUP_MIN_BYTES":                "10",
			"AGY_DART_ENABLE_DIFF_READ":                    "1",
			"AGY_DART_MAX_READ_BYTES":                      "500",
			"AGY_DART_CLI_FILTER":                          "1",
			"AGY_DART_DISABLE_STALL_WATCHDOG":              "1",
			"AGY_DART_DAEMON_AUTO_PROMOTE_MIN_TIMEOUT_SEC": "30",
		},
		HomeDir: tmp,
		CwdDir:  tmp,
	}

	envFile := filepath.Join(tmp, ".env")
	_ = os.WriteFile(envFile, []byte("SECRET=123\n"), 0o600)
	code, out, errStr := runHookJSON(t, PreToolUse, map[string]any{
		"conversationId": "c-sens",
		"cwd":            tmp,
		"toolCall": map[string]any{
			"name": "read_file",
			"args": map[string]any{"Path": envFile},
		},
	}, env)
	m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
	if m["decision"] != "deny" {
		t.Fatalf("expected deny on .env, got %v", m)
	}

	srcFile := filepath.Join(tmp, "main.go")
	baseSrc := "package main\n\nfunc f1() int { return 1 }\nfunc f2() int { return 2 }\nfunc f3() int { return 3 }\nfunc f4() int { return 4 }\nfunc f5() int { return 5 }\nfunc f6() int { return 6 }\nfunc f7() int { return 7 }\nfunc f8() int { return 8 }\nfunc f9() int { return 9 }\nfunc f10() int { return 10 }\nfunc f11() int { return 11 }\nfunc f12() int { return 12 }\nfunc main() { println(\"hello world\") }\n"
	_ = os.WriteFile(srcFile, []byte(baseSrc), 0o644)
	readPayload := map[string]any{
		"conversationId": "c-dedup",
		"cwd":            tmp,
		"toolCall": map[string]any{
			"name": "read_file",
			"args": map[string]any{"Path": srcFile},
		},
	}
	code, out, errStr = runHookJSON(t, PreToolUse, readPayload, env)
	if m := assertSingleJSONLineZeroStderr(t, code, out, errStr); m["decision"] != "allow" {
		t.Fatalf("1st read expected allow, got %v", m)
	}
	code, out, errStr = runHookJSON(t, PreToolUse, readPayload, env)
	if m := assertSingleJSONLineZeroStderr(t, code, out, errStr); m["decision"] != "deny" {
		t.Fatalf("2nd read expected deny, got %v", m)
	}
	code, out, errStr = runHookJSON(t, PreToolUse, readPayload, env)
	if m := assertSingleJSONLineZeroStderr(t, code, out, errStr); m["decision"] != "allow" {
		t.Fatalf("3rd read expected bypass allow, got %v", m)
	}

	updatedSrc := strings.Replace(baseSrc, "hello world", "hello updated", 1)
	_ = os.WriteFile(srcFile, []byte(updatedSrc), 0o644)
	future := time.Now().Add(2 * time.Second)
	_ = os.Chtimes(srcFile, future, future)
	code, out, errStr = runHookJSON(t, PreToolUse, readPayload, env)
	m = assertSingleJSONLineZeroStderr(t, code, out, errStr)
	if m["decision"] != "deny" || !strings.Contains(m["reason"].(string), "compact unified diff") {
		t.Fatalf("expected unified diff deny, got %v", m)
	}

	bigGo := filepath.Join(tmp, "big.go")
	var bigContent strings.Builder
	bigContent.WriteString("package main\n")
	for i := 0; i < 40; i++ {
		bigContent.WriteString("func HelperFuncName() int { return 42 }\n")
	}
	_ = os.WriteFile(bigGo, []byte(bigContent.String()), 0o644)
	code, out, errStr = runHookJSON(t, PreToolUse, map[string]any{
		"conversationId": "c-size",
		"cwd":            tmp,
		"toolCall": map[string]any{
			"name": "read_file",
			"args": map[string]any{"Path": bigGo},
		},
	}, env)
	m = assertSingleJSONLineZeroStderr(t, code, out, errStr)
	if m["decision"] != "deny" || !strings.Contains(m["reason"].(string), "Read size guard") || !strings.Contains(m["reason"].(string), "HelperFuncName") {
		t.Fatalf("expected size guard with inline outline, got %v", m)
	}

	code, out, errStr = runHookJSON(t, PreToolUse, map[string]any{
		"conversationId": "c-daemon",
		"cwd":            tmp,
		"toolCall": map[string]any{
			"name": "run_command",
			"args": map[string]any{"CommandLine": "npm run dev", "WaitMsBeforeAsync": 45000},
		},
	}, env)
	m = assertSingleJSONLineZeroStderr(t, code, out, errStr)
	ow, _ := m["overwrite"].(map[string]any)
	if ow == nil || ow["WaitMsBeforeAsync"] != float64(500) {
		t.Fatalf("expected WaitMsBeforeAsync=500 overwrite, got %v", m)
	}

	code, out, errStr = runHookJSON(t, PreToolUse, map[string]any{
		"conversationId": "c-cli",
		"cwd":            tmp,
		"toolCall": map[string]any{
			"name": "run_command",
			"args": map[string]any{"CommandLine": "git status"},
		},
	}, env)
	m = assertSingleJSONLineZeroStderr(t, code, out, errStr)
	ow, _ = m["overwrite"].(map[string]any)
	if ow == nil || !strings.Contains(ow["CommandLine"].(string), "cli-filter") {
		t.Fatalf("expected cli-filter rewrite, got %v", m)
	}

	for _, alreadyWrapped := range []string{
		`node "hooks/cli-filter.mjs" --rule git-status --b64 Z2l0IHN0YXR1cw==`,
		`"C:\bin\agy-dart.exe" cli-filter --rule git-status --b64 b:Z2l0IHN0YXR1cw`,
	} {
		code, out, errStr = runHookJSON(t, PreToolUse, map[string]any{
			"conversationId": "c-cli",
			"cwd":            tmp,
			"toolCall": map[string]any{
				"name": "run_command",
				"args": map[string]any{"CommandLine": alreadyWrapped},
			},
		}, env)
		m = assertSingleJSONLineZeroStderr(t, code, out, errStr)
		if m["overwrite"] != nil {
			t.Fatalf("double-wrap guard failed for %q: %v", alreadyWrapped, m)
		}
	}

	code, out, errStr = runHookJSON(t, PreToolUse, map[string]any{
		"hook_event_name": "PreToolUse",
		"session_id":      "claude-1",
		"cwd":             tmp,
		"tool_name":       "Bash",
		"tool_input":      map[string]any{"command": "git status"},
	}, env)
	m = assertSingleJSONLineZeroStderr(t, code, out, errStr)
	hso, _ := m["hookSpecificOutput"].(map[string]any)
	if hso == nil || hso["hookEventName"] != "PreToolUse" {
		t.Fatalf("expected Claude hookSpecificOutput, got %v", m)
	}
	if upd, _ := hso["updatedInput"].(map[string]any); upd == nil || !strings.Contains(upd["command"].(string), "cli-filter") {
		t.Fatalf("expected Claude updatedInput.command rewrite, got %v", hso)
	}

	code, out, errStr = runHookJSON(t, PreToolUse, map[string]any{
		"hook_event_name": "PreToolUse",
		"session_id":      "claude-1",
		"cwd":             tmp,
		"tool_name":       "Read",
		"tool_input":      map[string]any{"file_path": envFile},
	}, env)
	m = assertSingleJSONLineZeroStderr(t, code, out, errStr)
	hso, _ = m["hookSpecificOutput"].(map[string]any)
	if hso == nil || hso["permissionDecision"] != "deny" {
		t.Fatalf("expected Claude permissionDecision=deny, got %v", m)
	}
}

type failCommitAnchorHandler struct{}

func (failCommitAnchorHandler) Gate(_ *Runtime) Step[PreInvocationVerdict] {
	return Continue[PreInvocationVerdict]()
}
func (failCommitAnchorHandler) Fast(_ *Runtime, _ Call) Step[PreInvocationVerdict] {
	return Continue[PreInvocationVerdict]()
}
func (failCommitAnchorHandler) Slow(_ *Runtime, _ Call, _ *store.DB) Outcome[PreInvocationVerdict] {
	return Outcome[PreInvocationVerdict]{
		Verdict: Anchor("[agy-dart post-compact anchor]\n- Redlines: keep tests\nCall ctx_resume({}) if full checkpoint/FTS5 handles are needed."),
		Sealed: func(_ *store.Tx) error {
			panic("simulated panic after Sealed write")
		},
	}
}

func TestPreInvocationTerminateAnchorUIAlertAndSealedSingleEmit(t *testing.T) {
	tmp := t.TempDir()
	dbPath := filepath.Join(tmp, "context.db")
	env := config.MapEnv{
		Vars: map[string]string{
			"AGY_DART_DB_PATH":                   dbPath,
			"AGY_DART_IDLE_WAKEUP_GUARD":         "block",
			"AGY_DART_POST_COMPACT_AUTO_INJECT":  "1",
			"AGY_DART_CACHE_WATCH":               "1",
			"AGY_DART_CACHE_WATCH_INLINE_ALERTS": "1",
		},
		HomeDir: tmp,
		CwdDir:  tmp,
	}

	idleTx := filepath.Join(tmp, "idle.jsonl")
	idleSteps := strings.Join([]string{
		`{"type":"USER_INPUT","content":"hello"}`,
		`{"type":"PLANNER_RESPONSE","content":"done"}`,
		`{"type":"SYSTEM_MESSAGE","source":"SYSTEM","content":"[Notice] The conversation has been idle for 14m with background tasks or subagents still running."}`,
	}, "\n") + "\n"
	_ = os.WriteFile(idleTx, []byte(idleSteps), 0o644)

	code, out, errStr := runHookJSON(t, PreInvocation, map[string]any{
		"conversationId": "c-idle",
		"transcriptPath": idleTx,
		"stepIdx":        2,
	}, env)
	m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
	if m["terminationBehavior"] != "terminate" {
		t.Fatalf("expected terminate on idle wakeup, got %v", m)
	}

	nonIdleTx := filepath.Join(tmp, "non-idle.jsonl")
	_ = os.WriteFile(nonIdleTx, []byte(`{"type":"USER_INPUT","content":"real follow-up"}`+"\n"), 0o644)
	code2, out2, errStr2 := runHookJSON(t, PreInvocation, map[string]any{
		"conversationId": "c-idle",
		"transcriptPath": nonIdleTx,
		"stepIdx":        0,
	}, env)
	assertSingleJSONLineZeroStderr(t, code2, out2, errStr2)
	dbCheckAbs, _ := pathutil.Resolve("", dbPath)
	dbCheck, err := store.Open(dbCheckAbs, store.CreateIfMissing, store.HookProfile)
	if err != nil {
		t.Fatalf("open dbCheck: %v", err)
	}
	if blocked, ok, _ := store.GetMeta(dbCheck.Q, store.KeyIdleBlockedTurn("c-idle")); ok && blocked == "1" {
		_ = dbCheck.Close()
		t.Fatalf("expected subsequent non-blocked PreInvocation to clear KeyIdleBlockedTurn")
	}
	_ = dbCheck.Close()

	dbAbs, _ := pathutil.Resolve("", dbPath)
	db, err := store.Open(dbAbs, store.CreateIfMissing, store.HookProfile)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	_, _ = db.RecordModifiedFile("c-compact", []string{"foo.go"}, tmp, "edit_file")
	_ = db.Close()

	compactTx := filepath.Join(tmp, "compact.jsonl")
	compactSteps := strings.Join([]string{
		`{"type":"CORTEX_STEP_TYPE_USER_INPUT","metadata":{"createdAt":"2026-01-01T00:00:00Z"},"userInput":{"items":[{"text":"never skip tests"}]}}`,
		`{"type":"CORTEX_STEP_TYPE_CHECKPOINT","metadata":{"createdAt":"2026-01-01T00:05:00Z"},"checkpoint":{"compaction":true,"prevContextTokens":150000,"currContextTokens":20000}}`,
	}, "\n") + "\n"
	_ = os.WriteFile(compactTx, []byte(compactSteps), 0o644)

	code, out, errStr = runHookJSON(t, PreInvocation, map[string]any{
		"conversationId": "c-compact",
		"transcriptPath": compactTx,
		"invocationNum":  0,
	}, env)
	m = assertSingleJSONLineZeroStderr(t, code, out, errStr)
	steps, _ := m["injectSteps"].([]any)
	if len(steps) != 1 {
		t.Fatalf("expected 1 injectStep for Anchor, got %v", m)
	}
	sm := steps[0].(map[string]any)["systemMessage"].(map[string]any)
	if _, hasMeta := sm["metadata"]; hasMeta {
		t.Fatalf("Anchor must NOT contain metadata key, got %v", sm)
	}
	if !strings.Contains(sm["systemMessage"].(string), "[agy-dart post-compact anchor]") {
		t.Fatalf("unexpected Anchor text: %v", sm)
	}

	code, out, errStr = runHookJSON(t, PreInvocation, map[string]any{
		"conversationId": "c-compact",
		"transcriptPath": compactTx,
		"invocationNum":  0,
	}, env)
	m = assertSingleJSONLineZeroStderr(t, code, out, errStr)
	if len(m) != 0 {
		t.Fatalf("expected deduplicated {}, got %v", m)
	}

	code, out, errStr = runHookJSON(t, PreInvocation, map[string]any{
		"conversationId": "c-alert",
		"contextTokens":  170000,
	}, env)
	m = assertSingleJSONLineZeroStderr(t, code, out, errStr)
	steps, _ = m["injectSteps"].([]any)
	if len(steps) != 1 {
		t.Fatalf("expected 1 injectStep for UIAlert, got %v", m)
	}
	sm = steps[0].(map[string]any)["systemMessage"].(map[string]any)
	if sm["systemMessage"] != "" {
		t.Fatalf("UIAlert must have empty systemMessage, got %v", sm)
	}
	meta, _ := sm["metadata"].(map[string]any)
	if meta == nil || meta["user_markdown"] == "" {
		t.Fatalf("UIAlert must have metadata.user_markdown, got %v", sm)
	}

	var outBuf, errBuf bytes.Buffer
	code = runHandler(PreInvocation, failCommitAnchorHandler{}, proc.Stdio{
		In:  strings.NewReader(`{"conversationId":"c-panic"}`),
		Out: &outBuf,
		Err: &errBuf,
	}, env, nil)
	assertSingleJSONLineZeroStderr(t, code, outBuf.String(), errBuf.String())
}

func TestPostToolUseReceiptInvalidationAndVerification(t *testing.T) {
	tmp := t.TempDir()
	dbPath := filepath.Join(tmp, "context.db")
	env := config.MapEnv{
		Vars: map[string]string{
			"AGY_DART_DB_PATH": dbPath,
		},
		HomeDir: tmp,
		CwdDir:  tmp,
	}

	dbAbs, _ := pathutil.Resolve("", dbPath)
	db, err := store.Open(dbAbs, store.CreateIfMissing, store.HookProfile)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	targetFile := filepath.Join(tmp, "app.go")
	_ = os.WriteFile(targetFile, []byte("package app\n"), 0o644)
	absTarget, _ := pathutil.Resolve("", targetFile)
	_ = db.RecordRead(store.FileRead{
		SessionID: "sess-post",
		FilePath:  string(absTarget),
		StartLine: 1,
		EndLine:   -1,
		ReadTs:    time.Now().UnixMilli(),
	})
	_ = db.Close()

	rec := edit.Receipt{
		Applied: []edit.AppliedFile{{Path: "app.go"}},
	}
	code, out, errStr := runHookJSON(t, PostToolUse, map[string]any{
		"conversationId": "sess-post",
		"cwd":            tmp,
		"toolCall": map[string]any{
			"name": "apply_edits",
			"args": map[string]any{
				"cwd":    tmp,
				"edits":  []any{map[string]any{"path": "app.go"}},
				"verify": "go test ./...",
			},
		},
		"toolResult": map[string]any{
			"output":   rec.Markdown() + "\nVerify [PASS] go test ./...: ok",
			"exitCode": 0,
		},
	}, env)
	assertSingleJSONLineZeroStderr(t, code, out, errStr)

	db, _ = store.Open(dbAbs, store.MustExist, store.HookProfile)
	defer func() { _ = db.Close() }()
	cp, err := db.Checkpoint("sess-post")
	if err != nil {
		t.Fatalf("Checkpoint failed: %v", err)
	}
	if cp.ModifiedFileCount == 0 {
		t.Fatalf("expected modified file recorded in checkpoint, got %+v", cp)
	}
	if cp.LastBuild == nil || !cp.LastBuild.OK {
		t.Fatalf("expected passing LastBuild verification, got %+v", cp.LastBuild)
	}
}

func TestSessionStartStablePrefixAndSubagentGitOmission(t *testing.T) {
	tmp := t.TempDir()
	_ = os.WriteFile(filepath.Join(tmp, "go.mod"), []byte("module example.com/demo\n"), 0o644)

	envStable := config.MapEnv{
		Vars: map[string]string{
			"AGY_DART_DB_PATH":            filepath.Join(tmp, "context.db"),
			"AGY_DART_STABLE_PREFIX_ONLY": "1",
		},
		HomeDir: tmp,
		CwdDir:  tmp,
	}

	code, out, errStr := runHookJSON(t, SessionStart, map[string]any{
		"conversationId": "c-ss",
		"cwd":            tmp,
	}, envStable)
	m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
	steps, _ := m["injectSteps"].([]any)
	if len(steps) != 1 {
		t.Fatalf("expected 1 injectStep, got %v", m)
	}
	msg := steps[0].(map[string]any)["systemMessage"].(map[string]any)["systemMessage"].(string)
	if strings.Contains(msg, "Git: branch") || strings.Contains(msg, "Working tree:") {
		t.Fatalf("stablePrefixOnly should omit git lines, got %q", msg)
	}

	envSub := config.MapEnv{
		Vars: map[string]string{
			"AGY_DART_DB_PATH": filepath.Join(tmp, "context.db"),
		},
		HomeDir: tmp,
		CwdDir:  tmp,
	}
	code, out, errStr = runHookJSON(t, SessionStart, map[string]any{
		"hook_event_name": "SessionStart",
		"conversationId":  "c-sub",
		"subagent":        true,
		"cwd":             tmp,
	}, envSub)
	m = assertSingleJSONLineZeroStderr(t, code, out, errStr)
	hso, _ := m["hookSpecificOutput"].(map[string]any)
	if hso == nil || hso["hookEventName"] != "SessionStart" {
		t.Fatalf("expected Claude SessionStart hookSpecificOutput, got %v", m)
	}
	if strings.Contains(hso["additionalContext"].(string), "Git: branch") {
		t.Fatalf("subagent should omit git lines, got %q", hso["additionalContext"])
	}
}

func TestPreToolUseShellDumpGuard(t *testing.T) {
	tmp := t.TempDir()
	dbPath := filepath.Join(tmp, "context.db")

	bigLog := filepath.Join(tmp, "big.log")
	_ = os.WriteFile(bigLog, bytes.Repeat([]byte("line of log output\n"), 1200), 0o644)

	agentsMD := filepath.Join(tmp, "AGENTS.md")
	_ = os.WriteFile(agentsMD, bytes.Repeat([]byte("# rule line\n"), 2000), 0o644)

	envFile := filepath.Join(tmp, ".env")
	_ = os.WriteFile(envFile, []byte("API_KEY=secret\n"), 0o644)

	env := config.MapEnv{
		Vars: map[string]string{
			"AGY_DART_DB_PATH":                    dbPath,
			"AGY_DART_SENSITIVE_FILE_GUARD":       "deny",
			"AGY_DART_DISABLE_STALL_WATCHDOG":     "1",
			"AGY_DART_DISABLE_CLI_FILTER":         "1",
			"AGY_DART_DISABLE_TTL_DESKTOP_NOTIFY": "1",
		},
		HomeDir: tmp,
		CwdDir:  tmp,
	}

	runCmd := func(cmdLine string) map[string]any {
		t.Helper()
		code, out, errStr := runHookJSON(t, PreToolUse, map[string]any{
			"conversationId": "c-dump",
			"cwd":            tmp,
			"toolCall": map[string]any{
				"name": "run_command",
				"args": map[string]any{"CommandLine": cmdLine},
			},
		}, env)
		return assertSingleJSONLineZeroStderr(t, code, out, errStr)
	}

	if m := runCmd("cat big.log"); m["decision"] != "deny" || !strings.Contains(m["reason"].(string), "[agy-dart protection]") {
		t.Fatalf("cat big.log expected protection deny, got %v", m)
	}
	if m := runCmd("Get-Content big.log"); m["decision"] != "deny" || !strings.Contains(m["reason"].(string), "[agy-dart protection]") {
		t.Fatalf("Get-Content big.log expected protection deny, got %v", m)
	}
	if m := runCmd("cat *.log"); m["decision"] != "deny" || !strings.Contains(m["reason"].(string), "Wildcard file dump") {
		t.Fatalf("cat *.log expected wildcard deny, got %v", m)
	}
	if m := runCmd("cat .env"); m["decision"] != "deny" || !strings.Contains(m["reason"].(string), "[agy-dart sensitive-file]") {
		t.Fatalf("cat .env expected sensitive-file deny, got %v", m)
	}
	if m := runCmd("cat big.log | head -n 50"); m["decision"] != "allow" {
		t.Fatalf("cat big.log | head -n 50 expected allow, got %v", m)
	}
	if m := runCmd("Get-Content big.log -Head 20"); m["decision"] != "allow" {
		t.Fatalf("Get-Content big.log -Head 20 expected allow, got %v", m)
	}
	if m := runCmd("cat AGENTS.md"); m["decision"] != "allow" {
		t.Fatalf("cat AGENTS.md expected allow, got %v", m)
	}
	if _, err := os.Stat(dbPath); !os.IsNotExist(err) {
		t.Fatalf("0-SQLite fast path should not create DB during shell dump checks")
	}

	dbAbs, _ := pathutil.Resolve("", dbPath)
	db, err := store.Open(dbAbs, store.CreateIfMissing, store.HookProfile)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	_ = db.Close()

	envSlow := config.MapEnv{
		Vars: map[string]string{
			"AGY_DART_DB_PATH":              dbPath,
			"AGY_DART_SENSITIVE_FILE_GUARD": "deny",
			"AGY_DART_STALL_WATCHDOG":       "1",
		},
		HomeDir: tmp,
		CwdDir:  tmp,
	}
	code, out, errStr := runHookJSON(t, PreToolUse, map[string]any{
		"conversationId": "c-dump-slow",
		"cwd":            tmp,
		"toolCall": map[string]any{
			"name": "run_command",
			"args": map[string]any{"CommandLine": "cat big.log"},
		},
	}, envSlow)
	if m := assertSingleJSONLineZeroStderr(t, code, out, errStr); m["decision"] != "deny" {
		t.Fatalf("Slow path cat big.log expected deny, got %v", m)
	}
}

type fakeStopDesktop struct {
	msgs []notify.Message
}

func (f *fakeStopDesktop) Show(_ context.Context, m notify.Message) (bool, error) {
	f.msgs = append(f.msgs, m)
	return false, nil
}

func TestStopSubagentDetectionWatermarkAndMemoryDistill(t *testing.T) {
	tmp := t.TempDir()
	dbPath := filepath.Join(tmp, "context.db")
	dbAbs, _ := pathutil.Resolve("", dbPath)
	db, err := store.Open(dbAbs, store.CreateIfMissing, store.HookProfile)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}

	if _, err := db.Q.RecordModifiedFile("conv-prim", []string{"main.go"}, tmp, "write_file"); err != nil {
		t.Fatalf("RecordModifiedFile: %v", err)
	}
	_ = db.Close()

	subTx := filepath.Join(tmp, "subagent.jsonl")
	_ = os.WriteFile(subTx, []byte(
		`{"type":"USER_INPUT","content":"Act as a subagent and invoke_subagent to finish"}`+"\n"+
			`{"type":"PLANNER_RESPONSE","usage":{"input_tokens":180000,"output_tokens":200}}`+"\n",
	), 0o644)

	primTx := filepath.Join(tmp, "primary.jsonl")
	_ = os.WriteFile(primTx, []byte(
		`{"type":"USER_INPUT","content":"Implement feature X"}`+"\n"+
			`{"type":"PLANNER_RESPONSE","model":"claude-sonnet-4","usage":{"input_tokens":175000,"output_tokens":300}}`+"\n",
	), 0o644)

	desk := &fakeStopDesktop{}
	h := stopHandler{desktop: desk}

	runStop := func(payload map[string]any, extraVars map[string]string) map[string]any {
		t.Helper()
		vars := map[string]string{
			"AGY_DART_DB_PATH":                  dbPath,
			"AGY_DART_MEMORY_BANK":              "1",
			"AGY_DART_MEMORY_AUTO_DISTILL":      "1",
			"AGY_DART_WATERMARK_DESKTOP_NOTIFY": "1",
			"AGY_DART_STALL_WATCHDOG":           "1",
		}
		for k, v := range extraVars {
			vars[k] = v
		}
		env := config.MapEnv{Vars: vars, HomeDir: tmp, CwdDir: tmp}
		raw, _ := json.Marshal(payload)
		var out, errBuf bytes.Buffer
		code := runHandler(Stop, h, proc.Stdio{
			In:  bytes.NewReader(raw),
			Out: &out,
			Err: &errBuf,
		}, env, func() int64 { return time.Now().UnixMilli() })
		return assertSingleJSONLineZeroStderr(t, code, out.String(), errBuf.String())
	}

	mSub := runStop(map[string]any{
		"conversationId": "conv-sub",
		"cwd":            tmp,
		"transcriptPath": subTx,
	}, nil)
	if mSub["decision"] != "allow" {
		t.Fatalf("subagent stop expected allow, got %v", mSub)
	}
	if len(desk.msgs) != 0 {
		t.Fatalf("subagent stop must not trigger watermark notification, got %d", len(desk.msgs))
	}
	if _, err := os.Stat(filepath.Join(tmp, ".agy-dart", "memory", "topics", "session-log.md")); !os.IsNotExist(err) {
		t.Fatalf("subagent stop must not trigger memory auto-distill")
	}

	db, _ = store.Open(dbAbs, store.MustExist, store.HookProfile)
	subLease, ok, _ := store.GetMeta(db.Q, store.KeyWatchdogLease("conv-sub"))
	_ = db.Close()
	if !ok || !subLease.IsSubagent {
		t.Fatalf("expected conv-sub lease marked IsSubagent=true, got ok=%v lease=%+v", ok, subLease)
	}

	mPrim := runStop(map[string]any{
		"conversationId": "conv-prim",
		"sessionId":      "sess-primary",
		"cwd":            tmp,
		"transcriptPath": primTx,
	}, nil)
	if mPrim["decision"] != "allow" {
		t.Fatalf("primary stop expected allow, got %v", mPrim)
	}
	if len(desk.msgs) != 1 || desk.msgs[0].Event != notify.EventWatermarkCritical {
		t.Fatalf("expected 1 watermark notification, got %+v", desk.msgs)
	}
	topicBytes, err := os.ReadFile(filepath.Join(tmp, ".agy-dart", "memory", "topics", "session-log.md"))
	if err != nil || !strings.Contains(string(topicBytes), "main.go") {
		t.Fatalf("expected distilled session-log.md containing main.go, err=%v content=%q", err, string(topicBytes))
	}

	_ = runStop(map[string]any{
		"conversationId": "conv-prim",
		"sessionId":      "sess-primary",
		"cwd":            tmp,
		"transcriptPath": primTx,
	}, nil)
	if len(desk.msgs) != 1 {
		t.Fatalf("expected watermark notification deduped on repeat Stop, got %d", len(desk.msgs))
	}

	badMem := filepath.Join(tmp, "not-a-dir")
	_ = os.WriteFile(badMem, []byte("x"), 0o644)
	_ = diag.FromEnv()
	mBad := runStop(map[string]any{
		"conversationId": "conv-prim",
		"cwd":            tmp,
	}, map[string]string{
		"AGY_DART_MEMORY_DIR": badMem,
	})
	if mBad["decision"] != "allow" {
		t.Fatalf("fail-open stop expected allow on bad memory dir, got %v", mBad)
	}
	var _ lease.Lease
}

func TestPreToolUseShellDumpGuardRecursive(t *testing.T) {
	tmp := t.TempDir()
	dbPath := filepath.Join(tmp, "context.db")

	bigLog := filepath.Join(tmp, "big.log")
	_ = os.WriteFile(bigLog, bytes.Repeat([]byte("line of log output\n"), 1200), 0o644)

	subDir := filepath.Join(tmp, "sub")
	_ = os.MkdirAll(subDir, 0o755)
	_ = os.WriteFile(filepath.Join(subDir, "big.log"), bytes.Repeat([]byte("sub log output\n"), 1400), 0o644)

	agentsMD := filepath.Join(tmp, "AGENTS.md")
	_ = os.WriteFile(agentsMD, bytes.Repeat([]byte("# rule line\n"), 2000), 0o644)

	env := config.MapEnv{
		Vars: map[string]string{
			"AGY_DART_DB_PATH":                    dbPath,
			"AGY_DART_SENSITIVE_FILE_GUARD":       "deny",
			"AGY_DART_DISABLE_STALL_WATCHDOG":     "1",
			"AGY_DART_DISABLE_CLI_FILTER":         "1",
			"AGY_DART_DISABLE_TTL_DESKTOP_NOTIFY": "1",
		},
		HomeDir: tmp,
		CwdDir:  tmp,
	}

	runCmd := func(cmdLine string) map[string]any {
		t.Helper()
		code, out, errStr := runHookJSON(t, PreToolUse, map[string]any{
			"conversationId": "c-dump-rec",
			"cwd":            tmp,
			"toolCall": map[string]any{
				"name": "run_command",
				"args": map[string]any{"CommandLine": cmdLine},
			},
		}, env)
		return assertSingleJSONLineZeroStderr(t, code, out, errStr)
	}

	denyCases := []string{
		`echo hi; cat big.log`,
		`echo hi && cat big.log`,
		`cd sub && cat big.log`,
		`bash -c "cat big.log"`,
		`powershell -Command "Get-Content big.log"`,
		`echo $(cat big.log)`,
		`& { Get-Content big.log }`,
		`. { Get-Content big.log }`,
		`&{Get-Content big.log}`,
	}
	for _, cmd := range denyCases {
		m := runCmd(cmd)
		if m["decision"] != "deny" || !strings.Contains(m["reason"].(string), "[agy-dart protection]") {
			t.Fatalf("%q expected protection deny, got %v", cmd, m)
		}
	}

	allowCases := []string{
		`echo hi && cat big.log | head -n 50`,
		`bash -c "cat AGENTS.md"`,
		`& { Get-Content big.log -Head 20 }`,
		`. { Get-Content big.log -Head 20 }`,
	}
	for _, cmd := range allowCases {
		m := runCmd(cmd)
		if m["decision"] != "allow" {
			t.Fatalf("%q expected allow, got %v", cmd, m)
		}
	}

	if _, err := os.Stat(dbPath); !os.IsNotExist(err) {
		t.Fatalf("0-SQLite fast path should not create DB during recursive shell dump checks")
	}
}

func TestPreToolUseShellDumpParityRegressions(t *testing.T) {
	tmp := t.TempDir()
	dbPath := filepath.Join(tmp, "context.db")
	homeDir := filepath.Join(tmp, "home")
	wsSub := filepath.Join(tmp, "adv2-ws")
	_ = os.MkdirAll(homeDir, 0o755)
	_ = os.MkdirAll(wsSub, 0o755)

	bigBytes := bytes.Repeat([]byte("line of big output\n"), 1200)
	medBytes := bytes.Repeat([]byte("medium line\n"), 900)
	smallBytes := []byte("small\n")

	_ = os.WriteFile(filepath.Join(tmp, "big.txt"), bigBytes, 0o644)
	_ = os.WriteFile(filepath.Join(tmp, "small.txt"), smallBytes, 0o644)
	_ = os.WriteFile(filepath.Join(tmp, "med.txt"), medBytes, 0o644)
	_ = os.WriteFile(filepath.Join(tmp, "med2.txt"), medBytes, 0o644)
	_ = os.WriteFile(filepath.Join(tmp, "my file.txt"), bigBytes, 0o644)
	_ = os.WriteFile(filepath.Join(wsSub, "big.txt"), bigBytes, 0o644)
	_ = os.WriteFile(filepath.Join(wsSub, "small.txt"), smallBytes, 0o644)
	_ = os.WriteFile(filepath.Join(homeDir, "big_home.txt"), bigBytes, 0o644)
	_ = os.WriteFile(filepath.Join(homeDir, "small_home.txt"), smallBytes, 0o644)

	env := config.MapEnv{
		Vars: map[string]string{
			"AGY_DART_DB_PATH":                    dbPath,
			"AGY_DART_SENSITIVE_FILE_GUARD":       "deny",
			"AGY_DART_DISABLE_STALL_WATCHDOG":     "1",
			"AGY_DART_DISABLE_CLI_FILTER":         "1",
			"AGY_DART_DISABLE_TTL_DESKTOP_NOTIFY": "1",
			"TEMP":                                tmp,
		},
		HomeDir: homeDir,
		CwdDir:  tmp,
	}

	runDialect := func(dialect, cmdLine string) (map[string]any, string) {
		t.Helper()
		var payload map[string]any
		if dialect == "agy" {
			payload = map[string]any{
				"conversationId": "c-parity",
				"cwd":            tmp,
				"toolCall": map[string]any{
					"name": "run_command",
					"args": map[string]any{"CommandLine": cmdLine},
				},
			}
		} else {
			payload = map[string]any{
				"hook_event_name": "PreToolUse",
				"session_id":      "s-parity",
				"cwd":             tmp,
				"tool_name":       "Bash",
				"tool_input":      map[string]any{"command": cmdLine},
			}
		}
		code, out, errStr := runHookJSON(t, PreToolUse, payload, env)
		m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
		if dialect == "agy" {
			dec, _ := m["decision"].(string)
			return m, dec
		}
		if hso, ok := m["hookSpecificOutput"].(map[string]any); ok {
			dec, _ := hso["permissionDecision"].(string)
			return m, dec
		}
		return m, "allow"
	}

	denyCases := []string{
		`if ($true) { cat big.txt }`,
		`foreach ($f in 'big.txt') { cat $f }`,
		`@{ a = (cat big.txt) }`,
		`cat $env:TEMP\adv2-ws\big.txt`,
		`cat ~/big.txt`,
		`cat ~/big_home.txt`,
		`cat $f`,
		`Get-Content med.txt,med2.txt`,
		`Get-Content med.txt, med2.txt`,
		`cat med.txt,med2.txt`,
		"cat my` file.txt",
		"echo `cat big.txt`",
	}

	allowCases := []string{
		`cat small.txt`,
		`cat $env:TEMP\adv2-ws\small.txt`,
		`cat ~/small_home.txt`,
		`cat big.txt | head -n 5`,
		`cat big.txt | Select-Object -First 5`,
		`Get-Content big.txt -TotalCount 10`,
		`cat big.txt > out.txt`,
		`cat big.txt 2>/dev/null | head -n 5`,
		`(cat big.txt).Count`,
		`if ($true) { cat big.txt | head -n 5 }`,
		`foreach ($f in 'big.txt') { cat $f | Select-String foo }`,
	}

	for _, dialect := range []string{"agy", "cc"} {
		for _, cmd := range denyCases {
			m, dec := runDialect(dialect, cmd)
			if dec != "deny" {
				t.Fatalf("[%s] %q expected deny, got dec=%q full=%v", dialect, cmd, dec, m)
			}
		}
		for _, cmd := range allowCases {
			m, dec := runDialect(dialect, cmd)
			if dec != "allow" {
				t.Fatalf("[%s] %q expected allow, got dec=%q full=%v", dialect, cmd, dec, m)
			}
		}
	}
}

func TestStopRemoteNotifyAllowPrivateURLs(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()

	var hits atomic.Int32
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			conn, aErr := ln.Accept()
			if aErr != nil {
				return
			}
			hits.Add(1)
			_ = conn.Close()
		}
	}()

	hookURL := "https://" + ln.Addr().String() + "/hook"

	runStopCase := func(convID, allowPrivate string) map[string]any {
		t.Helper()
		tmp := t.TempDir()
		dbPath := filepath.Join(tmp, "context.db")
		dbAbs, _ := pathutil.Resolve("", dbPath)
		db, err := store.Open(dbAbs, store.CreateIfMissing, store.HookProfile)
		if err != nil {
			t.Fatalf("open db: %v", err)
		}
		_ = db.Close()

		txPath := filepath.Join(tmp, "primary.jsonl")
		_ = os.WriteFile(txPath, []byte(
			`{"type":"USER_INPUT","content":"Implement feature X"}`+"\n"+
				`{"type":"PLANNER_RESPONSE","model":"claude-sonnet-4","usage":{"input_tokens":195000,"output_tokens":300}}`+"\n",
		), 0o644)

		env := config.MapEnv{
			Vars: map[string]string{
				"AGY_DART_DB_PATH":              dbPath,
				"AGY_DART_STALL_WATCHDOG":       "1",
				"AGY_DART_REMOTE_NOTIFY":        "1",
				"AGY_DART_REMOTE_NOTIFY_URL":    hookURL,
				"AGY_DART_REMOTE_NOTIFY_EVENTS": "watermark_critical",
				"AGY_DART_ALLOW_PRIVATE_URLS":   allowPrivate,
			},
			HomeDir: tmp,
			CwdDir:  tmp,
		}
		raw, _ := json.Marshal(map[string]any{
			"conversationId": convID,
			"sessionId":      "sess-" + convID,
			"cwd":            tmp,
			"transcriptPath": txPath,
		})
		var out, errBuf bytes.Buffer
		h := stopHandler{desktop: &fakeStopDesktop{}}
		code := runHandler(Stop, h, proc.Stdio{
			In:  bytes.NewReader(raw),
			Out: &out,
			Err: &errBuf,
		}, env, func() int64 { return time.Now().UnixMilli() })
		return assertSingleJSONLineZeroStderr(t, code, out.String(), errBuf.String())
	}

	if m := runStopCase("conv-private-deny", "0"); m["decision"] != "allow" {
		t.Fatalf("expected fail-open allow when AllowPrivateURLs=0, got %v", m)
	}
	if hits.Load() != 0 {
		t.Fatalf("expected 0 dial hits when AllowPrivateURLs=0, got %d", hits.Load())
	}

	if m := runStopCase("conv-private-allow", "1"); m["decision"] != "allow" {
		t.Fatalf("expected allow when AllowPrivateURLs=1, got %v", m)
	}
	if hits.Load() != 1 {
		t.Fatalf("expected 1 dial hit when AllowPrivateURLs=1, got %d", hits.Load())
	}
	_ = ln.Close()
	<-done
}

func TestPostCompactAnchorDropsRevokedPermission(t *testing.T) {
	tmp := t.TempDir()
	dbPath := filepath.Join(tmp, "state.db")
	env := config.MapEnv{
		Vars: map[string]string{
			"AGY_DART_DB_PATH":                  dbPath,
			"AGY_DART_CONFIG_DIR":               filepath.Join(tmp, "cfg"),
			"AGY_DART_LOG_DIR":                  filepath.Join(tmp, "logs"),
			"AGY_DART_POST_COMPACT_AUTO_INJECT": "1",
		},
		HomeDir: tmp,
		CwdDir:  tmp,
	}

	txPath := filepath.Join(tmp, "revoked.jsonl")
	steps := strings.Join([]string{
		`{"type":"CORTEX_STEP_TYPE_USER_INPUT","metadata":{"createdAt":"2026-01-01T00:00:00Z"},"userInput":{"items":[{"text":"You may edit a.ts"}]}}`,
		`{"type":"CORTEX_STEP_TYPE_USER_INPUT","metadata":{"createdAt":"2026-01-01T00:01:00Z"},"userInput":{"items":[{"text":"Inspect tests"}]}}`,
		`{"type":"CORTEX_STEP_TYPE_USER_INPUT","metadata":{"createdAt":"2026-01-01T00:02:00Z"},"userInput":{"items":[{"text":"Summarize"}]}}`,
		`{"type":"CORTEX_STEP_TYPE_USER_INPUT","metadata":{"createdAt":"2026-01-01T00:03:00Z"},"userInput":{"items":[{"text":"Do not edit a.ts"}]}}`,
		`{"type":"CORTEX_STEP_TYPE_CHECKPOINT","metadata":{"createdAt":"2026-01-01T00:04:00Z"},"checkpoint":{"compaction":true,"prevContextTokens":150000,"currContextTokens":20000}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(txPath, []byte(steps), 0o644); err != nil {
		t.Fatal(err)
	}

	code, out, errStr := runHookJSON(t, PreInvocation, map[string]any{
		"conversationId": "c-revoke",
		"transcriptPath": txPath,
		"invocationNum":  0,
	}, env)
	m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
	injectSteps, _ := m["injectSteps"].([]any)
	if len(injectSteps) != 1 {
		t.Fatalf("expected 1 injectStep for Anchor, got %v", m)
	}
	sm := injectSteps[0].(map[string]any)["systemMessage"].(map[string]any)
	msg, _ := sm["systemMessage"].(string)
	if !strings.Contains(msg, "[agy-dart post-compact anchor]") {
		t.Fatalf("expected post-compact anchor, got %q", msg)
	}
	if strings.Contains(msg, "You may edit a.ts") {
		t.Fatalf("revoked permission must NOT appear in post-compact anchor: %q", msg)
	}
	if !strings.Contains(msg, "Do not edit a.ts") {
		t.Fatalf("expected current restriction Do not edit a.ts in post-compact anchor: %q", msg)
	}
}

func TestPreInvocation_4MiBRowMixedShapesAndForeignConvFilter(t *testing.T) {
	tmp := t.TempDir()
	dbPath := filepath.Join(tmp, "context.db")
	db, err := store.Open(pathutil.Abs(dbPath), store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	env := config.MapEnv{
		Vars: map[string]string{
			"AGY_DART_DB_PATH":                  dbPath,
			"AGY_DART_CONFIG_DIR":               filepath.Join(tmp, "cfg"),
			"AGY_DART_LOG_DIR":                  filepath.Join(tmp, "logs"),
			"AGY_DART_POST_COMPACT_INJECT":      "1",
			"AGY_DART_POST_COMPACT_AUTO_INJECT": "1",
			"AGY_DART_DISABLE_STALL_WATCHDOG":   "1",
		},
		HomeDir: tmp,
		CwdDir:  tmp,
	}

	big4M := strings.Repeat("x", 4*1024*1024)
	tx1 := filepath.Join(tmp, "long-mixed.jsonl")
	body1 := strings.Join([]string{
		`{"step_index":0,"type":"USER_INPUT","content":"You may edit a.ts","created_at":"2026-12-17T00:00:00Z"}`,
		`{"step_index":1,"type":"TOOL_RESULT","tool_call_id":"t1","status":"DONE","content":"` + big4M + `","created_at":"2026-12-17T00:01:00Z"}`,
		`{"step_index":2,"type":"CORTEX_STEP_TYPE_USER_INPUT","userInput":{"items":[{"text":"Do not edit a.ts"}]},"metadata":{"createdAt":"2026-12-17T00:02:00Z"}}`,
		`{"step_index":3,"type":"PLANNER_RESPONSE","model":"gemini-4-neon","usage":{"input_tokens":155000,"cache_read_tokens":70000},"created_at":"2026-12-17T00:03:00Z"}`,
		`{"step_index":4,"type":"PLANNER_RESPONSE","model":"gemini-4-neon","usage":{"input_tokens":4500,"cache_read_tokens":80},"created_at":"2026-12-17T00:04:00Z"}`,
	}, "\n") + "\n"
	if err := os.WriteFile(tx1, []byte(body1), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, errStr := runHookJSON(t, PreInvocation, map[string]any{
		"conversationId": "c-4m-mixed",
		"transcriptPath": tx1,
		"invocationNum":  0,
	}, env)
	m := assertSingleJSONLineZeroStderr(t, code, out, errStr)
	injectSteps, _ := m["injectSteps"].([]any)
	if len(injectSteps) != 1 {
		t.Fatalf("expected 1 injectStep for 4MiB usage-drop anchor, got %v", m)
	}
	msg, _ := injectSteps[0].(map[string]any)["systemMessage"].(map[string]any)["systemMessage"].(string)
	if strings.Contains(msg, "You may edit a.ts") || !strings.Contains(msg, "Do not edit a.ts") {
		t.Fatalf("expected Do not edit a.ts without stale grant, got %q", msg)
	}

	tx2 := filepath.Join(tmp, "foreign-b.jsonl")
	body2 := strings.Join([]string{
		`{"step_index":0,"type":"USER_INPUT","conversation_id":"conv-B","content":"FOREIGN_B_SECRET: You may delete prod.","created_at":"2026-12-17T00:00:00Z"}`,
		`{"step_index":1,"type":"CHECKPOINT","compacted":true,"conversation_id":"conv-A","created_at":"2026-12-17T00:01:00Z"}`,
	}, "\n") + "\n"
	if err := os.WriteFile(tx2, []byte(body2), 0o644); err != nil {
		t.Fatal(err)
	}
	code2, out2, errStr2 := runHookJSON(t, PreInvocation, map[string]any{
		"conversationId": "conv-A",
		"transcriptPath": tx2,
		"invocationNum":  0,
	}, env)
	if code2 != 0 || errStr2 != "" {
		t.Fatalf("unexpected pre-invocation error rc=%d err=%q", code2, errStr2)
	}
	if strings.Contains(out2, "FOREIGN_B_SECRET") {
		t.Fatalf("foreign conversation_id B leaked into A anchor: %q", out2)
	}
}

func TestPostToolUse_RunChecksFailurePreserved(t *testing.T) {
	tmp := t.TempDir()
	dbPath := filepath.Join(tmp, "context.db")
	db, err := store.Open(pathutil.Abs(dbPath), store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	env := config.MapEnv{
		Vars: map[string]string{
			"AGY_DART_DB_PATH":                dbPath,
			"AGY_DART_DISABLE_STALL_WATCHDOG": "1",
		},
		HomeDir: tmp,
		CwdDir:  tmp,
	}

	cid := "conv-run-checks-fail"
	rcOut := "Checks: 0/1 passed, 1 failed (wall: 250ms)\n\n## [FAIL (exit 1)] check-1 (200ms)\n$ node --test fail.test.js\nTESTFAILK21\nexit status 1\n"
	code, _, errStr := runHookJSON(t, PostToolUse, map[string]any{
		"conversationId": cid,
		"cwd":            tmp,
		"tool_name":      "run_checks",
		"tool_input": map[string]any{
			"commands": []any{map[string]any{"command": "node --test fail.test.js"}},
			"cwd":      tmp,
		},
		"tool_response": map[string]any{
			"output": rcOut,
		},
	}, env)
	if code != 0 || errStr != "" {
		t.Fatalf("post-tool-use failed rc=%d err=%q", code, errStr)
	}

	db2, err := store.Open(pathutil.Abs(dbPath), store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer db2.Close()

	cp, err := db2.Checkpoint(identity.SessionID(cid))
	if err != nil {
		t.Fatal(err)
	}
	if cp.LastTest == nil {
		t.Fatalf("expected LastTest recorded in checkpoint")
	}
	if cp.LastTest.OK || cp.LastTest.Outcome != "fail" {
		t.Fatalf("expected failed LastTest, got %+v", cp.LastTest)
	}
	if cp.LastTest.Command != "node --test fail.test.js" {
		t.Fatalf("expected command 'node --test fail.test.js', got %q", cp.LastTest.Command)
	}
	if cp.LastTest.ExitCode == nil || *cp.LastTest.ExitCode != 1 {
		t.Fatalf("expected exitCode 1, got %v", cp.LastTest.ExitCode)
	}
	if !strings.Contains(cp.LastTest.FailureExcerpt, "TESTFAILK21") {
		t.Fatalf("expected TESTFAILK21 in failureExcerpt, got %q", cp.LastTest.FailureExcerpt)
	}
}

func TestPostToolUseRunChecksErrorBlocks(t *testing.T) {
	tmp := t.TempDir()
	dbPath := filepath.Join(tmp, "state.sqlite")
	env := config.MapEnv{
		Vars: map[string]string{
			"AGY_DART_DB_PATH":                dbPath,
			"AGY_DART_DISABLE_STALL_WATCHDOG": "1",
		},
		HomeDir: tmp,
		CwdDir:  tmp,
	}

	cases := []struct {
		name        string
		cid         string
		commands    []any
		output      string
		wantCmd     string
		wantExcerpt string
	}{
		{
			name: "single_error",
			cid:  "conv-run-checks-single-error",
			commands: []any{
				map[string]any{"name": "err-check", "command": "nonexistent-tool --check"},
			},
			output:      "Checks: 0/1 passed, 1 failed (wall: 12ms)\n\n## [ERROR] err-check (10ms)\n$ nonexistent-tool --check\nspawn nonexistent-tool ENOENT\n",
			wantCmd:     "nonexistent-tool --check",
			wantExcerpt: "spawn nonexistent-tool ENOENT",
		},
		{
			name: "mixed_pass_and_error",
			cid:  "conv-run-checks-mixed-error",
			commands: []any{
				map[string]any{"name": "ok-check", "command": "echo ok"},
				map[string]any{"name": "err-check", "command": "broken-runner --flag"},
			},
			output:      "Checks: 1/2 passed, 1 failed (wall: 45ms)\n\n## [PASS] ok-check (15ms)\n$ echo ok\nok\n\n## [ERROR] err-check (20ms)\n$ broken-runner --flag\nfatal error: permission denied\n",
			wantCmd:     "broken-runner --flag",
			wantExcerpt: "fatal error: permission denied",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, _, errStr := runHookJSON(t, PostToolUse, map[string]any{
				"conversationId": tc.cid,
				"cwd":            tmp,
				"tool_name":      "run_checks",
				"tool_input": map[string]any{
					"commands": tc.commands,
					"cwd":      tmp,
				},
				"tool_response": map[string]any{
					"output": tc.output,
				},
			}, env)
			if code != 0 || errStr != "" {
				t.Fatalf("post-tool-use failed rc=%d err=%q", code, errStr)
			}

			db2, err := store.Open(pathutil.Abs(dbPath), store.CreateIfMissing, store.ServerProfile)
			if err != nil {
				t.Fatal(err)
			}
			defer db2.Close()

			cp, err := db2.Checkpoint(identity.SessionID(tc.cid))
			if err != nil {
				t.Fatal(err)
			}
			if cp.LastTest == nil {
				t.Fatalf("expected LastTest recorded in checkpoint")
			}
			if cp.LastTest.OK || cp.LastTest.Outcome != "fail" {
				t.Fatalf("expected failed LastTest, got %+v", cp.LastTest)
			}
			if cp.LastTest.Command != tc.wantCmd {
				t.Fatalf("expected command %q, got %q", tc.wantCmd, cp.LastTest.Command)
			}
			if !strings.Contains(cp.LastTest.FailureExcerpt, tc.wantExcerpt) {
				t.Fatalf("expected %q in failureExcerpt, got %q", tc.wantExcerpt, cp.LastTest.FailureExcerpt)
			}
		})
	}
}
