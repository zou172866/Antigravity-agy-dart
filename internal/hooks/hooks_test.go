package hooks

import (
	"agy-dart/internal/config"
	"agy-dart/internal/diag"
	"agy-dart/internal/edit"
	"agy-dart/internal/identity"
	"agy-dart/internal/lease"
	"agy-dart/internal/notify"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/proc"
	"agy-dart/internal/store"
	"bytes"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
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

	// Next non-blocked invocation must clear stale KeyIdleBlockedTurn for that conversation.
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

func TestSavingsReceiptToolNames(t *testing.T) {
	for _, tc := range []struct {
		dialect Dialect
		name    string
		server  string
		want    string
	}{
		{Antigravity, "call_mcp_tool", "agy-dart_agy-dart", "batch_search"},
		{Antigravity, "call_mcp_tool", `"agy-dart_fast"`, "batch_search"},
		{Antigravity, "call_mcp_tool", "other", ""},
		{Antigravity, "mcp__agy-dart_unified__batch_search", "", "batch_search"},
		{Antigravity, "mcp__other_agy-dart_fast__batch_search", "", ""},
		{ClaudeCode, "mcp__agy-dart_fast__batch_search", "", "batch_search"},
		{ClaudeCode, "batch_search", "", ""},
	} {
		c := Call{Dialect: tc.dialect, Tool: &ToolCall{Name: tc.name, Args: map[string]any{"ServerName": tc.server, "ToolName": "batch_search"}}, Result: &ToolResult{Output: "result"}}
		c.ID.Direct = "owner"
		if tool, _, _ := savingsTool(c); tool != tc.want {
			t.Errorf("dialect=%v %s %s: got %q, want %q", tc.dialect, tc.name, tc.server, tool, tc.want)
		}
	}
}

func TestClaimTranscriptSavingsReplayIsolationAndStepGuards(t *testing.T) {
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	realWs, err := pathutil.Real(pathutil.Abs(ws))
	if err != nil {
		t.Fatal(err)
	}
	dbAbs, _ := pathutil.Resolve("", filepath.Join(tmp, "context.db"))
	db, err := store.Open(dbAbs, store.CreateIfMissing, store.HookProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	anon := identity.AnonymousSession(string(realWs))
	addAnon := func(body string) {
		t.Helper()
		ev := store.Event{
			SessionID: anon, Worktree: string(realWs), Kind: "fast_search",
			Tool: "batch_search", Bytes: 12000, SandboxBytes: 12000, ReturnedBytes: len(body), OK: true,
		}
		ev.BindReply(body)
		if _, err := db.RecordEvent(ev); err != nil {
			t.Fatal(err)
		}
	}

	nowISO := time.Now().UTC().Format(time.RFC3339Nano)
	mkSteps := func(stepConv, body string) []json.RawMessage {
		planner := map[string]any{
			"step_index": 1,
			"type":       "CORTEX_STEP_TYPE_PLANNER_RESPONSE",
			"created_at": nowISO,
			"tool_calls": []map[string]any{
				{"id": "tc-1", "name": "mcp__agy-dart_fast__batch_search", "args": map[string]any{"cwd": string(realWs)}},
			},
		}
		result := map[string]any{
			"step_index":   2,
			"type":         "CORTEX_STEP_TYPE_GENERIC",
			"tool_call_id": "tc-1",
			"created_at":   nowISO,
			"content":      "Created At: " + nowISO + "\nCompleted At: " + nowISO + "\n" + body,
		}
		if stepConv != "" {
			planner["conversationId"] = stepConv
			result["conversationId"] = stepConv
		}
		b1, _ := json.Marshal(planner)
		b2, _ := json.Marshal(result)
		return []json.RawMessage{b1, b2}
	}

	callFor := func(owner identity.ConvID) Call {
		c := Call{Cwd: realWs}
		c.ID.Direct = owner
		return c
	}

	// 1. Session A claims its own CORTEX_STEP_TYPE_-prefixed step.
	addAnon("shared-search-hit")
	stepsA := mkSteps("", "shared-search-hit")
	claimTranscriptSavings(db.Q, callFor("conv-a"), stepsA, "")

	// 2. Session B creates an identical event in the same workspace and second; A replays its transcript.
	addAnon("shared-search-hit")
	claimTranscriptSavings(db.Q, callFor("conv-a"), stepsA, "")

	// 3. Session B claims its own step (must not be stolen by A).
	stepsB := mkSteps("", "shared-search-hit")
	claimTranscriptSavings(db.Q, callFor("conv-b"), stepsB, "")

	// 4. Regular step tagged with a foreign conversationId must be skipped even without worker flags.
	addAnon("foreign-step-hit")
	foreignSteps := mkSteps("conv-other", "foreign-step-hit")
	claimTranscriptSavings(db.Q, callFor("conv-a"), foreignSteps, "")

	if stA, err := db.Stats("conv-a", 0); err != nil || stA.Calls != 1 {
		t.Fatalf("conv-a calls = %d (want 1), err=%v", stA.Calls, err)
	}
	if stB, err := db.Stats("conv-b", 0); err != nil || stB.Calls != 1 {
		t.Fatalf("conv-b calls = %d (want 1), err=%v", stB.Calls, err)
	}

	// 5. Cross-directory replay isolation: conv-x call #1 had candidate roots [ws, ws2] and
	//    landed in ws2; call #2 specified cwd=ws; sibling conv-y also ran in ws. Replaying
	//    conv-x's 2-step transcript must keep conv-x=2 and conv-y=1 (never 3/0).
	ws2 := filepath.Join(tmp, "ws2")
	if err := os.MkdirAll(ws2, 0o755); err != nil {
		t.Fatal(err)
	}
	realWs2, err := pathutil.Real(pathutil.Abs(ws2))
	if err != nil {
		t.Fatal(err)
	}
	anon2 := identity.AnonymousSession(string(realWs2))
	addAnonIn := func(sid identity.SessionID, wt, body string) {
		t.Helper()
		ev := store.Event{
			SessionID: sid, Worktree: wt, Kind: "fast_search",
			Tool: "batch_search", Bytes: 12000, SandboxBytes: 12000, ReturnedBytes: len(body), OK: true,
		}
		ev.BindReply(body)
		if _, err := db.RecordEvent(ev); err != nil {
			t.Fatal(err)
		}
	}
	pMulti, _ := json.Marshal(map[string]any{
		"step_index": 1, "type": "PLANNER_RESPONSE", "created_at": nowISO,
		"tool_calls": []map[string]any{
			{"id": "tc-m1", "name": "mcp__agy-dart_fast__batch_search", "args": map[string]any{}},
			{"id": "tc-m2", "name": "mcp__agy-dart_fast__batch_search", "args": map[string]any{"cwd": string(realWs)}},
		},
	})
	rMulti1, _ := json.Marshal(map[string]any{
		"step_index": 2, "type": "GENERIC", "tool_call_id": "tc-m1", "created_at": nowISO,
		"content": "Completed At: " + nowISO + "\ncross-root-hit",
	})
	rMulti2, _ := json.Marshal(map[string]any{
		"step_index": 3, "type": "GENERIC", "tool_call_id": "tc-m2", "created_at": nowISO,
		"content": "Completed At: " + nowISO + "\ncross-root-hit",
	})
	multiSteps := []json.RawMessage{pMulti, rMulti1, rMulti2}
	callX := Call{Cwd: realWs, Workspaces: []pathutil.Abs{realWs, realWs2}}
	callX.ID.Direct = "conv-x"

	addAnonIn(anon2, string(realWs2), "cross-root-hit")
	claimTranscriptSavings(db.Q, callX, multiSteps[:2], "")
	addAnonIn(anon, string(realWs), "cross-root-hit")
	claimTranscriptSavings(db.Q, callX, multiSteps, "")
	// Sibling conv-y creates an identical anonymous event in ws; conv-x replays its transcript.
	addAnonIn(anon, string(realWs), "cross-root-hit")
	claimTranscriptSavings(db.Q, callX, multiSteps, "")
	claimTranscriptSavings(db.Q, callFor("conv-y"), mkSteps("", "cross-root-hit"), "")

	if stX, err := db.Stats("conv-x", 0); err != nil || stX.Calls != 2 {
		t.Fatalf("conv-x cross-dir calls = %d (want 2), err=%v", stX.Calls, err)
	}
	if stY, err := db.Stats("conv-y", 0); err != nil || stY.Calls != 1 {
		t.Fatalf("conv-y cross-dir calls = %d (want 1), err=%v", stY.Calls, err)
	}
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
	targetFile := filepath.Join(tmp, "src", "app.go")
	if err := os.Mkdir(filepath.Dir(targetFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(targetFile, []byte("package app\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	absTarget, _ := pathutil.Resolve("", targetFile)
	if err := db.RecordRead(store.FileRead{
		SessionID: "sess-post",
		FilePath:  string(absTarget),
		StartLine: 1,
		EndLine:   -1,
		ReadTs:    time.Now().UnixMilli(),
	}); err != nil {
		t.Fatal(err)
	}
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
				"cwd":    "src",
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
	key := store.ReadKey{SessionID: "sess-post", FilePath: absTarget, StartLine: 1, EndLine: -1}
	if fr, err := db.FindDuplicateRead(key, store.DedupWindow{}); err != nil || fr != nil {
		t.Fatalf("edit left a stale read in its working directory: %v, %v", fr, err)
	}
	if cp.LastTest == nil || !cp.LastTest.OK {
		t.Fatalf("expected passing LastTest verification, got %+v", cp.LastTest)
	}
}

func TestApplyEditsInvalidatesOnlyWrittenFiles(t *testing.T) {
	root := t.TempDir()
	call := &ToolCall{Name: "call_mcp_tool", Args: map[string]any{
		"ToolName": "fast_apply_edits", "Arguments": `{"cwd":"src","edits":[{"path":"a.go"},{"path":"b.go"}]}`,
	}}
	const row = "\n- a.go: updated (1 match), lines +0"
	files := []pathutil.Abs{pathutil.Abs(filepath.Join(root, "src", "a.go")), pathutil.Abs(filepath.Join(root, "src", "b.go"))}
	for _, tc := range []struct {
		output string
		want   int
	}{
		{"Atomic edit aborted (0 files modified):", 0},
		{"Partial edit applied (1/2 file(s) written):\nApplied:" + row, 1},
		{"Applied edits to 2 file(s):" + row + "\n... (truncated)", 2},
	} {
		paths, _ := extractInvalidationTargets(call, root, &ToolResult{Output: tc.output})
		if !slices.Equal(paths, files[:tc.want]) {
			t.Fatalf("unexpected paths %v for %q", paths, tc.output)
		}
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
	_ = os.WriteFile(bigLog, bytes.Repeat([]byte("line of log output\n"), 1200), 0o644) // >16KB

	agentsMD := filepath.Join(tmp, "AGENTS.md")
	_ = os.WriteFile(agentsMD, bytes.Repeat([]byte("# rule line\n"), 2000), 0o644) // >16KB, exempt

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

	// Verify Slow path also enforces shell dump deny when DB exists and StallWatchdog is enabled.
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

	// Seed checkpoint for primary session.
	if _, err := db.Q.RecordModifiedFile("conv-prim", []string{"main.go"}, tmp, "write_file"); err != nil {
		t.Fatalf("RecordModifiedFile: %v", err)
	}
	_ = db.Close()

	// Create a subagent transcript and a high-watermark primary transcript.
	subTx := filepath.Join(tmp, "subagent.jsonl")
	_ = os.WriteFile(subTx, []byte(
		`{"type":"USER_INPUT","content":"Audit module X. When you are done, call the finish tool with your result."}`+"\n"+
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

	// 1. Subagent stop: must mark IsSubagent=true, must NOT notify or distill.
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

	// 2. Primary stop: must trigger watermark notification once (deduped on repeat) and distill memory.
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

	// Repeat stop: watermark notification must be deduped.
	_ = runStop(map[string]any{
		"conversationId": "conv-prim",
		"sessionId":      "sess-primary",
		"cwd":            tmp,
		"transcriptPath": primTx,
	}, nil)
	if len(desk.msgs) != 1 {
		t.Fatalf("expected watermark notification deduped on repeat Stop, got %d", len(desk.msgs))
	}

	// 3. Fail-open when MemoryDir is invalid (points to a regular file).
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
	_ = os.WriteFile(bigLog, bytes.Repeat([]byte("line of log output\n"), 1200), 0o644) // >16KB

	subDir := filepath.Join(tmp, "sub")
	_ = os.MkdirAll(subDir, 0o755)
	_ = os.WriteFile(filepath.Join(subDir, "big.log"), bytes.Repeat([]byte("sub log output\n"), 1400), 0o644) // >16KB

	agentsMD := filepath.Join(tmp, "AGENTS.md")
	_ = os.WriteFile(agentsMD, bytes.Repeat([]byte("# rule line\n"), 2000), 0o644) // >16KB, exempt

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

	bigBytes := bytes.Repeat([]byte("line of big output\n"), 1200) // >16KB
	medBytes := bytes.Repeat([]byte("medium line\n"), 900)         // ~10.8KB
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

func TestParseCallTurnInfoCommonFallbackAndExplicitZero(t *testing.T) {
	rawZero := []byte(`{
		"invocationNum": 0,
		"stepIdx": 0,
		"contextTokens": 0,
		"lastUserInput": "top-input",
		"model": "top-model",
		"common": {
			"invocationNum": 7,
			"stepIdx": 9,
			"contextTokens": 12345,
			"lastUserInput": "common-input",
			"model": "common-model"
		}
	}`)
	c, ok := parseCall(PreInvocation, rawZero, config.MapEnv{})
	if !ok {
		t.Fatalf("parseCall failed")
	}
	if !c.Turn.HasInvocationNum || c.Turn.InvocationNum != 0 ||
		!c.Turn.HasStepIdx || c.Turn.StepIdx != 0 ||
		!c.Turn.HasContextTokens || c.Turn.ContextTokens != 0 ||
		c.Turn.LastUserInput != "top-input" || c.Turn.Model != "top-model" {
		t.Fatalf("explicit top-level zero/values overwritten by common: %+v", c.Turn)
	}

	rawFallback := []byte(`{
		"common": {
			"invocation_num": 3,
			"step_index": 4,
			"context_tokens": 55000,
			"last_user_input": "from-common",
			"model_name": "claude-sonnet-4"
		}
	}`)
	c, ok = parseCall(PreInvocation, rawFallback, config.MapEnv{})
	if !ok {
		t.Fatalf("parseCall fallback failed")
	}
	if !c.Turn.HasInvocationNum || c.Turn.InvocationNum != 3 ||
		!c.Turn.HasStepIdx || c.Turn.StepIdx != 4 ||
		!c.Turn.HasContextTokens || c.Turn.ContextTokens != 55000 ||
		c.Turn.LastUserInput != "from-common" || c.Turn.Model != "claude-sonnet-4" {
		t.Fatalf("common fallback failed: %+v", c.Turn)
	}
}
