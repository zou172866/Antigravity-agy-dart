package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestE2ESidecarAppMode(t *testing.T) {
	bin, _ := buildE2EBinary(t)
	tmp := t.TempDir()
	env := isolatedEnv(tmp, filepath.Join(tmp, "context.db"), filepath.Join(tmp, "config.json"),
		"ANTIGRAVITY_LS_ADDRESS=127.0.0.1:19999",
		"ANTIGRAVITY_CSRF_TOKEN=test-csrf",
		"ANTIGRAVITY_SIDECAR_WEB_PORT=0",
		"ANTIGRAVITY_SIDECAR_UI_TOKEN=test-ui-tok",
		"AGY_DART_DISABLE_POPOUT_SPAWN=1",
		"AGY_DART_DISABLE_LIVENESS_GUARD=1",
	)
	cmd := exec.Command(bin, "sidecar")
	cmd.Dir = tmp
	cmd.Env = env
	listenRE := regexp.MustCompile(`\[sidecar\] listening on (127\.0\.0\.1:\d+)`)
	outW := newLineMatchWriter(listenRE, 1, "http://")
	cmd.Stdout = outW
	var errBuf syncBuffer
	cmd.Stderr = &errBuf
	if err := cmd.Start(); err != nil {
		t.Fatalf("start sidecar app mode: %v", err)
	}
	waitDone := make(chan error, 1)
	go func() {
		err := cmd.Wait()
		outW.Flush()
		waitDone <- err
	}()
	t.Cleanup(func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		<-waitDone
	})

	var baseURL string
	select {
	case baseURL = <-outW.ch:
	case <-time.After(10 * time.Second):
		t.Fatalf("timed out waiting for [sidecar] listening on 127.0.0.1:<port> (stderr=%q)", errBuf.String())
	}
	if baseURL == "" {
		t.Fatalf("sidecar exited without printing listen line (stderr=%q)", errBuf.String())
	}

	client := &http.Client{Timeout: 5 * time.Second}
	defer client.CloseIdleConnections()

	respRoot, err := client.Get(baseURL + "/")
	if err != nil {
		t.Fatalf("GET /: %v", err)
	}
	rootBody, _ := io.ReadAll(respRoot.Body)
	_ = respRoot.Body.Close()
	if respRoot.StatusCode != 200 || !strings.Contains(strings.ToLower(string(rootBody)), "<html") {
		t.Fatalf("GET / expected 200 HTML, got %d body=%q", respRoot.StatusCode, string(rootBody[:min(len(rootBody), 200)]))
	}

	respPreload, err := client.Get(baseURL + "/preload.js")
	if err != nil {
		t.Fatalf("GET /preload.js: %v", err)
	}
	preloadBody, _ := io.ReadAll(respPreload.Body)
	_ = respPreload.Body.Close()
	if respPreload.StatusCode != 200 || len(preloadBody) == 0 {
		t.Fatalf("GET /preload.js expected 200 JS, got %d len=%d", respPreload.StatusCode, len(preloadBody))
	}

	reqNoTok, _ := http.NewRequest("POST", baseURL+"/api/stats", strings.NewReader("{}"))
	if r, err := client.Do(reqNoTok); err != nil || r.StatusCode != 401 {
		t.Fatalf("POST /api/stats without token expected 401, err=%v status=%v", err, r)
	} else {
		_ = r.Body.Close()
	}

	reqBadTok, _ := http.NewRequest("POST", baseURL+"/api/stats", strings.NewReader("{}"))
	reqBadTok.Header.Set("X-Sidecar-Token", "wrong-token")
	if r, err := client.Do(reqBadTok); err != nil || r.StatusCode != 401 {
		t.Fatalf("POST /api/stats with wrong token expected 401, err=%v status=%v", err, r)
	} else {
		_ = r.Body.Close()
	}

	reqOK, _ := http.NewRequest("POST", baseURL+"/api/stats", strings.NewReader("{}"))
	reqOK.Header.Set("X-Sidecar-Token", "test-ui-tok")
	reqOK.Header.Set("Content-Type", "application/json")
	rOK, err := client.Do(reqOK)
	if err != nil {
		t.Fatalf("POST /api/stats with valid token: %v", err)
	}
	statsBody, _ := io.ReadAll(rOK.Body)
	_ = rOK.Body.Close()
	if rOK.StatusCode != 200 {
		t.Fatalf("POST /api/stats expected 200, got %d (%s)", rOK.StatusCode, string(statsBody))
	}
	var statsJSON map[string]any
	if err := json.Unmarshal(statsBody, &statsJSON); err != nil {
		t.Fatalf("POST /api/stats invalid JSON: %v (%s)", err, string(statsBody))
	}

	reqGetStats, _ := http.NewRequest("GET", baseURL+"/api/stats", nil)
	reqGetStats.Header.Set("X-Sidecar-Token", "test-ui-tok")
	if r, err := client.Do(reqGetStats); err != nil || r.StatusCode != 405 {
		t.Fatalf("GET /api/stats expected 405, err=%v status=%v", err, r)
	} else {
		_ = r.Body.Close()
	}

	if errBuf.Len() != 0 {
		t.Fatalf("expected 0-byte stderr in SidecarApp mode, got %q", errBuf.String())
	}
}

func TestE2EHookContract(t *testing.T) {
	bin, _ := buildE2EBinary(t)

	tmp := t.TempDir()
	ws := filepath.Join(tmp, "ws")
	subDir := filepath.Join(ws, "sub")
	_ = os.MkdirAll(subDir, 0o755)
	agentsFile := filepath.Join(ws, "AGENTS.md")
	_ = os.WriteFile(agentsFile, []byte("# rules\n"), 0o644)
	envFile := filepath.Join(ws, ".env")
	_ = os.WriteFile(envFile, []byte("SECRET=1\n"), 0o644)
	bigPayload := bytes.Repeat([]byte("log entry line 1234567890\n"), 1400)
	_ = os.WriteFile(filepath.Join(ws, "big.log"), bigPayload, 0o644)
	_ = os.WriteFile(filepath.Join(subDir, "big.log"), bigPayload, 0o644)

	runHookRaw := func(label, hookSub string, raw []byte) (map[string]any, string) {
		t.Helper()
		dbPath := filepath.Join(tmp, label+".db")
		cfgPath := filepath.Join(tmp, label+"-cfg.json")
		env := isolatedEnv(tmp, dbPath, cfgPath,
			"AGY_DART_DISABLE_STALL_WATCHDOG=1",
			"AGY_DART_DISABLE_CLI_FILTER=1",
			"AGY_DART_DISABLE_TTL_DESKTOP_NOTIFY=1",
			"AGY_DART_SENSITIVE_FILE_GUARD=deny",
		)
		cmd := exec.Command(bin, "hook", hookSub)
		cmd.Dir = ws
		cmd.Env = env
		cmd.Stdin = bytes.NewReader(raw)
		var out, errBuf bytes.Buffer
		cmd.Stdout = &out
		cmd.Stderr = &errBuf
		if err := cmd.Run(); err != nil {
			t.Fatalf("%s hook %s failed: %v (stderr=%q)", label, hookSub, err, errBuf.String())
		}
		if errBuf.Len() != 0 {
			t.Fatalf("%s hook %s non-empty stderr: %q", label, hookSub, errBuf.String())
		}
		var res map[string]any
		if err := json.Unmarshal(bytes.TrimSpace(out.Bytes()), &res); err != nil {
			t.Fatalf("%s hook %s invalid JSON %q: %v", label, hookSub, out.String(), err)
		}
		return res, dbPath
	}

	preCases := []struct {
		name     string
		wantDec  string
		toolName string
		args     map[string]any
		wantNoDB bool
	}{
		{
			name:     "n1_semicolon_cat",
			wantDec:  "deny",
			toolName: "run_command",
			args:     map[string]any{"CommandLine": "echo hi; cat big.log"},
		},
		{
			name:     "n1_and_cat",
			wantDec:  "deny",
			toolName: "run_command",
			args:     map[string]any{"CommandLine": "echo hi && cat big.log"},
		},
		{
			name:     "n1_cd_sub_cat",
			wantDec:  "deny",
			toolName: "run_command",
			args:     map[string]any{"CommandLine": "cd sub && cat big.log"},
		},
		{
			name:     "n1_bash_c_cat",
			wantDec:  "deny",
			toolName: "run_command",
			args:     map[string]any{"CommandLine": `bash -c "cat big.log"`},
		},
		{
			name:     "n1_powershell_get_content",
			wantDec:  "deny",
			toolName: "run_command",
			args:     map[string]any{"CommandLine": `powershell -Command "Get-Content big.log"`},
		},
		{
			name:     "n1_subshell_cat",
			wantDec:  "deny",
			toolName: "run_command",
			args:     map[string]any{"CommandLine": "echo $(cat big.log)"},
		},
		{
			name:     "cat_32kb_file",
			wantDec:  "deny",
			toolName: "run_command",
			args:     map[string]any{"CommandLine": "cat big.log"},
		},
		{
			name:     "cat_wildcard_log",
			wantDec:  "deny",
			toolName: "run_command",
			args:     map[string]any{"CommandLine": "cat *.log"},
		},
		{
			name:     "and_cat_head_allow",
			wantDec:  "allow",
			toolName: "run_command",
			args:     map[string]any{"CommandLine": "echo hi && cat big.log | head -n 50"},
		},
		{
			name:     "cat_head_allow",
			wantDec:  "allow",
			toolName: "run_command",
			args:     map[string]any{"CommandLine": "cat big.log | head -n 50"},
		},
		{
			name:     "read_AGENTS_md_allow",
			wantDec:  "allow",
			toolName: "read_file",
			args:     map[string]any{"Path": agentsFile},
		},
		{
			name:     "read_sensitive_env_deny",
			wantDec:  "deny",
			toolName: "read_file",
			args:     map[string]any{"Path": envFile},
		},
	}

	for _, tc := range preCases {
		t.Run(tc.name, func(t *testing.T) {
			raw, _ := json.Marshal(map[string]any{
				"conversationId": "contract-" + tc.name,
				"cwd":            ws,
				"toolCall": map[string]any{
					"name": tc.toolName,
					"args": tc.args,
				},
			})
			res, dbPath := runHookRaw(tc.name, "pre-tool-use", raw)
			if res["decision"] != tc.wantDec {
				t.Fatalf("%s decision=%v, want %q (full=%v)", tc.name, res["decision"], tc.wantDec, res)
			}
			if tc.wantNoDB {
				if _, err := os.Stat(dbPath); !os.IsNotExist(err) {
					t.Fatalf("%s created SQLite DB unexpectedly at %s", tc.name, dbPath)
				}
			}
		})
	}

	t.Run("post_tool_use_AGENTS_md_zero_sqlite", func(t *testing.T) {
		raw, _ := json.Marshal(map[string]any{
			"conversationId": "contract-post-agents",
			"cwd":            ws,
			"toolCall": map[string]any{
				"name": "read_file",
				"args": map[string]any{"Path": agentsFile},
			},
		})
		res, dbPath := runHookRaw("post_agents_no_db", "post-tool-use", raw)
		if dec, ok := res["decision"]; ok && dec != "allow" {
			t.Fatalf("post-tool-use AGENTS.md decision=%v, want allow or {}", res)
		}
		if _, err := os.Stat(dbPath); !os.IsNotExist(err) {
			t.Fatalf("post-tool-use AGENTS.md created SQLite DB unexpectedly at %s", dbPath)
		}
	})

	t.Run("stop_no_db", func(t *testing.T) {
		raw, _ := json.Marshal(map[string]any{
			"conversationId": "contract-stop",
		})
		res, dbPath := runHookRaw("stop_no_db", "stop", raw)
		if res["decision"] != "allow" {
			t.Fatalf("stop decision=%v, want allow", res)
		}
		if _, err := os.Stat(dbPath); !os.IsNotExist(err) {
			t.Fatalf("stop created SQLite DB unexpectedly at %s", dbPath)
		}
	})

	t.Run("corrupted_stdin_fail_open", func(t *testing.T) {
		res, _ := runHookRaw("corrupt_stdin", "pre-tool-use", []byte("{not-valid-json"))
		if dec, ok := res["decision"]; ok && dec != "allow" {
			t.Fatalf("corrupted stdin decision=%v, want fail-open ({} or allow)", res)
		}
	})
}

func TestE2EAuditAndBenchmark(t *testing.T) {
	bin, _ := buildE2EBinary(t)
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "ws")
	_ = os.MkdirAll(filepath.Join(ws, "rules"), 0o755)
	_ = os.MkdirAll(filepath.Join(ws, "skills", "agy-dart"), 0o755)
	_ = os.WriteFile(filepath.Join(ws, "rules", "AGENTS.md"), []byte("# rules\n"), 0o644)
	_ = os.WriteFile(filepath.Join(ws, "skills", "agy-dart", "SKILL.md"), []byte("# skill\n"), 0o644)

	env := isolatedEnv(tmp, filepath.Join(tmp, "db.sqlite"), filepath.Join(tmp, "cfg.json"))

	runCLI := func(args ...string) []byte {
		t.Helper()
		cmd := exec.Command(bin, args...)
		cmd.Dir = ws
		cmd.Env = env
		var out, errBuf bytes.Buffer
		cmd.Stdout = &out
		cmd.Stderr = &errBuf
		if err := cmd.Run(); err != nil {
			t.Fatalf("agy-dart %v failed: %v\nstderr: %s\nstdout: %s", args, err, errBuf.String(), out.String())
		}
		return bytes.TrimSpace(out.Bytes())
	}

	t.Run("audit_prefix_budget_json", func(t *testing.T) {
		raw := runCLI("audit", "prefix-budget", "--json")
		var rep struct {
			ToolsFingerprint   string `json:"toolsFingerprint"`
			FastFingerprint    string `json:"fastFingerprint"`
			ContextFingerprint string `json:"contextFingerprint"`
			FastToolCount      int    `json:"fastToolCount"`
			ContextToolCount   int    `json:"contextToolCount"`
			TotalTokens        int    `json:"totalTokens"`
		}
		if err := json.Unmarshal(raw, &rep); err != nil {
			t.Fatalf("invalid JSON from audit prefix-budget: %v\n%s", err, string(raw))
		}
		if len(rep.ToolsFingerprint) != 64 {
			t.Fatalf("expected 64-char SHA-256 toolsFingerprint, got %q", rep.ToolsFingerprint)
		}
		if rep.FastToolCount == 0 || rep.ContextToolCount == 0 || rep.TotalTokens == 0 {
			t.Fatalf("unexpected zero counts in prefix-budget report: %+v", rep)
		}
	})

	t.Run("audit_cache_no_live_json", func(t *testing.T) {
		raw := runCLI("audit", "cache", "--workspace", ws, "--no-live", "--json")
		var rep struct {
			WorkspaceDir     string `json:"workspaceDir"`
			EmbeddedBundleOK bool   `json:"embeddedBundleOk"`
			NoLive           bool   `json:"noLive"`
		}
		if err := json.Unmarshal(raw, &rep); err != nil {
			t.Fatalf("invalid JSON from audit cache: %v\n%s", err, string(raw))
		}
		if !rep.EmbeddedBundleOK || !rep.NoLive || rep.WorkspaceDir == "" {
			t.Fatalf("unexpected audit cache report: %+v", rep)
		}
	})

	t.Run("benchmark_cache_local_json", func(t *testing.T) {
		raw := runCLI("benchmark", "cache", "--local", "--recent", "5", "--json")
		var rep struct {
			Target      string `json:"target"`
			Local       bool   `json:"local"`
			RecentLimit int    `json:"recentLimit"`
		}
		if err := json.Unmarshal(raw, &rep); err != nil {
			t.Fatalf("invalid JSON from benchmark cache: %v\n%s", err, string(raw))
		}
		if rep.Target != "cache" || !rep.Local || rep.RecentLimit != 5 {
			t.Fatalf("unexpected benchmark report: %+v", rep)
		}
	})
}

// islandE2EBinary builds agy-dart.exe and returns a starter for
// "agy-dart island" runs with isolated settings and their crash log path.
func islandE2EBinary(t *testing.T) func(t *testing.T, mutexSuffix string, extra ...string) (cmd *exec.Cmd, stderr *syncBuffer, crashLog string) {
	t.Helper()
	if runtime.GOOS != "windows" || (runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64") {
		t.Skip("the Go island supports only windows/amd64 and windows/arm64")
	}
	bin, _ := buildE2EBinary(t)
	return func(t *testing.T, mutexSuffix string, extra ...string) (*exec.Cmd, *syncBuffer, string) {
		t.Helper()
		tmp := t.TempDir()
		crashLog := filepath.Join(tmp, "island-crash.log")
		var env []string
		for _, kv := range isolatedEnv(tmp, filepath.Join(tmp, "context.db"), filepath.Join(tmp, "config.json")) {
			if !strings.HasPrefix(strings.ToUpper(kv), "AGY_DART_ISLAND_") {
				env = append(env, kv)
			}
		}
		cmd := exec.Command(bin, "island", "--dock=top-right")
		cmd.Dir = tmp
		cmd.Env = append(env,
			"AGY_DART_ISLAND_LOG_PATH="+crashLog,
			fmt.Sprintf("AGY_DART_ISLAND_MUTEX_SUFFIX=e2e-%d-%s", os.Getpid(), mutexSuffix))
		cmd.Env = append(cmd.Env, extra...)
		stderr := &syncBuffer{}
		cmd.Stderr = stderr
		if err := cmd.Start(); err != nil {
			t.Fatalf("start island: %v", err)
		}
		timeout := time.AfterFunc(30*time.Second, func() { _ = cmd.Process.Kill() })
		t.Cleanup(func() {
			timeout.Stop()
			if cmd.ProcessState == nil {
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
			}
		})
		return cmd, stderr, crashLog
	}
}

func TestE2EIsland(t *testing.T) {
	start := islandE2EBinary(t)
	exitCode := func(cmd *exec.Cmd) int {
		_ = cmd.Wait()
		return cmd.ProcessState.ExitCode()
	}
	wantCleanRun := func(t *testing.T, code int, stderr *syncBuffer, crashLog string) {
		t.Helper()
		if code != 0 || stderr.Len() != 0 {
			t.Errorf("exit code %d, stderr %q; want 0 and no output", code, stderr.String())
		}
		if b, err := os.ReadFile(crashLog); err != nil || len(b) != 0 {
			t.Errorf("crash log: err=%v content=%q, want an empty file", err, b)
		}
	}

	t.Run("rejects a non-loopback API base", func(t *testing.T) {
		const base = "http://example.com:9999"
		cmd, stderr, _ := start(t, "guard", "AGY_DART_ISLAND_API_BASE="+base, "AGY_DART_ISLAND_TOKEN=secret-token")
		if code := exitCode(cmd); code != 2 {
			t.Errorf("exit code %d, want 2", code)
		}
		msg := stderr.String()
		if !strings.Contains(msg, "AGY_DART_ISLAND_API_BASE") || strings.Contains(msg, base) || strings.Contains(msg, "secret-token") {
			t.Errorf("stderr %q must name the variable but not its value or the token", msg)
		}
	})

	t.Run("demo run exits cleanly", func(t *testing.T) {
		cmd, stderr, crashLog := start(t, "demo", "AGY_DART_ISLAND_DEMO=1", "AGY_DART_ISLAND_SMOKE_EXIT_MS=1200")
		began := time.Now()
		code := exitCode(cmd)
		wantCleanRun(t, code, stderr, crashLog)
		if ran := time.Since(began); ran < time.Second {
			t.Errorf("exited after %v, before AGY_DART_ISLAND_SMOKE_EXIT_MS", ran)
		}
	})

	t.Run("second instance reports already running", func(t *testing.T) {
		first, firstErr, crashLog := start(t, "shared", "AGY_DART_ISLAND_DEMO=1", "AGY_DART_ISLAND_SMOKE_EXIT_MS=8000")
		// The crash log is created right after the mutex is taken.
		for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
			if _, err := os.Stat(crashLog); err == nil {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("first instance never started: %q", firstErr.String())
			}
		}
		second, secondErr, _ := start(t, "shared", "AGY_DART_ISLAND_DEMO=1", "AGY_DART_ISLAND_SMOKE_EXIT_MS=100")
		if code := exitCode(second); code != 11 {
			t.Errorf("second instance: exit code %d, want 11 (stderr %q)", code, secondErr.String())
		}
		wantCleanRun(t, exitCode(first), firstErr, crashLog)
	})
}

func TestE2ESwarmCLIAndMCPFiltering(t *testing.T) {
	bin, _ := buildE2EBinary(t)
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	srcFile := filepath.Join(ws, "app.go")
	if err := os.WriteFile(srcFile, []byte("package app\n\nfunc Value() string { return \"needle_v1\" }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "error.log"), []byte("line 1\nERROR: fake log line\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	env := isolatedEnv(tmp, filepath.Join(tmp, "context.db"), filepath.Join(tmp, "config.json"))

	runBin := func(stdin string, args ...string) (int, string, string) {
		t.Helper()
		c := exec.Command(bin, args...)
		c.Dir = ws
		c.Env = env
		if stdin != "" {
			c.Stdin = strings.NewReader(stdin)
		}
		var out, errBuf bytes.Buffer
		c.Stdout = &out
		c.Stderr = &errBuf
		err := c.Run()
		code := 0
		if err != nil {
			if ee, ok := err.(*exec.ExitError); ok {
				code = ee.ExitCode()
			} else {
				t.Fatalf("exec %v failed: %v", args, err)
			}
		}
		return code, out.String(), errBuf.String()
	}

	// 1. swarm-brief < 1KB
	code, out, errStr := runBin("", "swarm-brief")
	if code != 0 || errStr != "" || len(out) >= 1024 {
		t.Fatalf("swarm-brief failed code=%d len=%d stderr=%q", code, len(out), errStr)
	}

	// 2. Direct search, slice, edit, check
	code, out, errStr = runBin("", "search", "needle_v1")
	if code != 0 || errStr != "" || !strings.Contains(out, "needle_v1") {
		t.Fatalf("search failed code=%d err=%q out=%q", code, errStr, out)
	}
	code, out, errStr = runBin("", "slice", "app.go:1-3")
	if code != 0 || errStr != "" || !strings.Contains(out, "Value") {
		t.Fatalf("slice failed code=%d err=%q out=%q", code, errStr, out)
	}
	b64 := base64.StdEncoding.EncodeToString([]byte(`{"edits":[{"path":"app.go","hunks":[{"target":"needle_v1","replacement":"needle_v2"}]}]}`))
	code, out, errStr = runBin("", "edit", "--json-b64", b64)
	if code != 0 || errStr != "" {
		t.Fatalf("edit failed code=%d err=%q out=%q", code, errStr, out)
	}
	code, out, errStr = runBin("", "check", "go version")
	if code != 0 || errStr != "" || !strings.Contains(out, "Checks:") {
		t.Fatalf("check failed code=%d err=%q out=%q", code, errStr, out)
	}
	if code, out, errStr = runBin("", "check", "exit 1"); code != 1 || errStr != "" || !strings.Contains(out, "Checks: 0/1 passed, 1 failed") {
		t.Fatalf("expected exit 1 for failing check, got code=%d err=%q out=%q", code, errStr, out)
	}
	if code, out, errStr = runBin("", "slice", "missing.go:1-2"); code != 1 || errStr != "" || !strings.Contains(out, "ERROR:") {
		t.Fatalf("expected exit 1 for missing slice, got code=%d err=%q out=%q", code, errStr, out)
	}
	if code, out, errStr = runBin("", "slice", "error.log:1-2"); code != 0 || errStr != "" || !strings.Contains(out, "ERROR: fake log line") {
		t.Fatalf("expected exit 0 for slice containing ERROR text, got code=%d err=%q out=%q", code, errStr, out)
	}
	if code, _, _ = runBin("", "edit", "--path", "app.go", "--old", "missing", "--new", "x"); code != 1 {
		t.Fatalf("expected exit 1 for failed edit, got %d", code)
	}
	if code, _, _ = runBin("", "search", "--json", "{bad"); code != 2 {
		t.Fatalf("expected exit 2 for bad JSON, got %d", code)
	}

	// 3. mcp-config valid JSON
	code, out, errStr = runBin("", "mcp-config", "--host", "generic", "--profile", "readonly", "--schema-compat", "minimal")
	if code != 0 || errStr != "" {
		t.Fatalf("mcp-config failed code=%d stderr=%q", code, errStr)
	}
	var cfgDoc map[string]any
	if err := json.Unmarshal([]byte(out), &cfgDoc); err != nil {
		t.Fatalf("mcp-config invalid JSON: %v\n%s", err, out)
	}

	// 4. mcp unified --profile readonly --schema-compat minimal (0B stderr + tools/call enforcement)
	mcpIn := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"apply_edits","arguments":{}}}`,
	}, "\n") + "\n"
	code, out, errStr = runBin(mcpIn, "mcp", "unified", "--profile", "readonly", "--schema-compat", "minimal")
	if code != 0 || errStr != "" {
		t.Fatalf("mcp readonly failed code=%d stderr=%q", code, errStr)
	}
	if !strings.Contains(out, `"Unknown tool: apply_edits"`) || strings.Contains(out, `"minItems"`) {
		t.Fatalf("unexpected mcp readonly output: %s", out)
	}

	// 5. Opt-in bin-shim install & uninstall
	shimDir := filepath.Join(tmp, "shims")
	code, _, errStr = runBin("", "install", "--bin-shim", "--bin-shim-dir", shimDir)
	if code != 0 {
		t.Fatalf("install --bin-shim failed code=%d stderr=%q", code, errStr)
	}
	shimFile := filepath.Join(shimDir, "agy-dart")
	if runtime.GOOS == "windows" {
		shimFile = filepath.Join(shimDir, "agy-dart.cmd")
	}
	if _, err := os.Stat(shimFile); err != nil {
		t.Fatalf("expected shim %s to exist: %v", shimFile, err)
	}
	code, _, errStr = runBin("", "uninstall", "--bin-shim", "--bin-shim-dir", shimDir)
	if code != 0 {
		t.Fatalf("uninstall --bin-shim failed code=%d stderr=%q", code, errStr)
	}
	if _, err := os.Stat(shimFile); !os.IsNotExist(err) {
		t.Fatalf("expected shim %s removed on uninstall", shimFile)
	}
}
