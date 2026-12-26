package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"agy-dart/internal/buildinfo"
	"agy-dart/internal/config"
	"agy-dart/internal/proc"
)

func TestRunVersion(t *testing.T) {
	var out, errBuf bytes.Buffer
	code := run([]string{"version"}, proc.Stdio{
		In:  strings.NewReader(""),
		Out: &out,
		Err: &errBuf,
	})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	if strings.TrimSpace(out.String()) != buildinfo.Version {
		t.Fatalf("stdout = %q, want %q", out.String(), buildinfo.Version)
	}
	if errBuf.Len() != 0 {
		t.Fatalf("stderr = %q, want empty", errBuf.String())
	}
}

func TestRunUnknownCommand(t *testing.T) {
	var out, errBuf bytes.Buffer
	code := run([]string{"unknown-cmd"}, proc.Stdio{
		In:  strings.NewReader(""),
		Out: &out,
		Err: &errBuf,
	})
	if code != 2 {
		t.Fatalf("exit code = %d, want 2", code)
	}
	if errBuf.Len() == 0 {
		t.Fatal("expected error message on stderr")
	}
}

func TestRunHookFailOpen(t *testing.T) {
	var out, errBuf bytes.Buffer
	code := run([]string{"hook", "stop"}, proc.Stdio{
		In:  strings.NewReader("{}"),
		Out: &out,
		Err: &errBuf,
	})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	if strings.TrimSpace(out.String()) != `{"decision":"allow"}` {
		t.Fatalf("stdout = %q, want %q", out.String(), `{"decision":"allow"}`)
	}
	if errBuf.Len() != 0 {
		t.Fatalf("stderr = %q, want empty", errBuf.String())
	}
}

func TestSwarmBriefUnder1KB(t *testing.T) {
	var out, errBuf bytes.Buffer
	code := run([]string{"swarm-brief"}, proc.Stdio{
		In:  strings.NewReader(""),
		Out: &out,
		Err: &errBuf,
	})
	if code != 0 || errBuf.Len() != 0 {
		t.Fatalf("swarm-brief failed code=%d stderr=%q", code, errBuf.String())
	}
	text := out.String()
	if len(text) >= 1024 {
		t.Fatalf("swarm-brief must be < 1024 bytes, got %d bytes:\n%s", len(text), text)
	}
	for _, want := range []string{"search", "slice", "edit", "check", "outline", "--json-b64", "--from-file", "--stdin", "--path", "--old", "--new"} {
		if !strings.Contains(text, want) {
			t.Fatalf("swarm-brief missing %q:\n%s", want, text)
		}
	}
}

func TestDirectFastCLISubcommandsAndExitCodes(t *testing.T) {
	ws := t.TempDir()
	targetFile := filepath.Join(ws, "hello.go")
	if err := os.WriteFile(targetFile, []byte("package demo\n\nfunc Greet() string {\n\treturn \"old_token\"\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(ws, ".agy-dart"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, ".agy-dart", "config.json"), []byte(`{"sensitiveFileGuard":"deny"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, ".env"), []byte("API_KEY=sk-ant-api03-1234567890abcdefghijklmnop\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	env := config.MapEnv{
		HomeDir: ws,
		CwdDir:  ws,
		Vars: map[string]string{
			"AGY_DART_DB_PATH": filepath.Join(ws, "test.db"),
		},
	}

	runCmd := func(stdin string, args ...string) (int, string, string) {
		var out, errBuf bytes.Buffer
		code := runWithEnv(args, proc.Stdio{
			In:  strings.NewReader(stdin),
			Out: &out,
			Err: &errBuf,
		}, env)
		return code, out.String(), errBuf.String()
	}

	// 1. search positional + --type
	code, out, errStr := runCmd("", "search", "old_token", "--type", "text", "--cwd", ws)
	if code != 0 || errStr != "" || !strings.Contains(out, "old_token") {
		t.Fatalf("search positional failed code=%d err=%q out=%q", code, errStr, out)
	}

	// 2. slice positional + --outline
	code, out, errStr = runCmd("", "slice", "hello.go:1-4", "--outline", "hello.go")
	if code != 0 || errStr != "" || !strings.Contains(out, "Greet") {
		t.Fatalf("slice failed code=%d err=%q out=%q", code, errStr, out)
	}

	// 3. slice sensitive-file guard preserved from workspace config -> exit 1
	code, out, _ = runCmd("", "slice", ".env:1-2")
	if code != 1 || (!strings.Contains(strings.ToLower(out), "sensitive") && !strings.Contains(strings.ToLower(out), "blocked") && !strings.Contains(strings.ToLower(out), "denied")) {
		t.Fatalf("expected sensitive-file guard to block .env with exit 1 in CLI slice, got code=%d out=%q", code, out)
	}

	// 4. edit inline --dry-run --diff
	code, out, errStr = runCmd("", "edit", "--path", "hello.go", "--old", "old_token", "--new", "new_token", "--dry-run", "--diff")
	if code != 0 || errStr != "" || !strings.Contains(out, "-	return \"old_token\"") {
		t.Fatalf("edit dry-run diff failed code=%d err=%q out=%q", code, errStr, out)
	}
	rawHello, _ := os.ReadFile(targetFile)
	if !strings.Contains(string(rawHello), "old_token") {
		t.Fatalf("dry-run modified file unexpectedly")
	}

	// 5. edit via URL-unpadded --json-b64
	editJSON := `{"edits":[{"path":"hello.go","hunks":[{"target":"old_token","replacement":"new_token"}]}]}`
	b64URL := base64.RawURLEncoding.EncodeToString([]byte(editJSON))
	code, out, errStr = runCmd("", "edit", "--json-b64", b64URL)
	if code != 0 || errStr != "" {
		t.Fatalf("edit --json-b64 failed code=%d err=%q out=%q", code, errStr, out)
	}
	rawHello, _ = os.ReadFile(targetFile)
	if !strings.Contains(string(rawHello), "new_token") {
		t.Fatalf("edit --json-b64 did not update file: %q", string(rawHello))
	}

	// 6. edit via --from-file and --stdin
	editsPath := filepath.Join(ws, "edits.json")
	if err := os.WriteFile(editsPath, []byte(`{"edits":[{"path":"hello.go","hunks":[{"target":"new_token","replacement":"file_token"}]}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	code, _, errStr = runCmd("", "edit", "--from-file", editsPath)
	if code != 0 || errStr != "" {
		t.Fatalf("edit --from-file failed code=%d err=%q", code, errStr)
	}
	code, out, errStr = runCmd(`{"queries":[{"type":"text","pattern":"file_token"}]}`, "search", "--stdin", "--sandbox-tmp")
	if code != 0 || errStr != "" || !strings.Contains(out, "file_token") {
		t.Fatalf("search --stdin --sandbox-tmp failed code=%d err=%q out=%q", code, errStr, out)
	}

	// 7. check positional
	code, out, errStr = runCmd("", "check", "go version")
	if code != 0 || errStr != "" || !strings.Contains(out, "Checks:") {
		t.Fatalf("check failed code=%d err=%q out=%q", code, errStr, out)
	}

	// 8. Exit code 1 when tool returns isError: true
	code, out, _ = runCmd("", "edit", "--path", "hello.go", "--old", "DOES_NOT_EXIST", "--new", "x")
	if code != 1 {
		t.Fatalf("expected exit 1 on failed edit tool, got %d (out=%q)", code, out)
	}

	// 9. Exit code 2 on CLI arg / JSON parse error
	for _, badArgs := range [][]string{
		{"search"},
		{"search", "--json", "{bad"},
		{"edit", "--from-file", filepath.Join(ws, "missing.json")},
		{"edit", "--json", `{"edits":[]}`, "--path", "hello.go", "--old", "a", "--new", "b"},
		{"search", "--stdin"},
	} {
		c, _, e := runCmd("", badArgs...)
		if c != 2 || e == "" {
			t.Fatalf("args %v expected exit 2 + stderr, got code=%d stderr=%q", badArgs, c, e)
		}
	}
}

func TestMCPFilteringAndSchemaCompatEnforcement(t *testing.T) {
	ws := t.TempDir()
	env := config.MapEnv{
		HomeDir: ws,
		CwdDir:  ws,
		Vars:    map[string]string{"AGY_DART_DB_PATH": filepath.Join(ws, "mcp.db")},
	}

	// 1. Readonly profile rejects mutating tools in tools/list AND tools/call.
	in := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"apply_edits","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"run_checks","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"ctx_execute","arguments":{}}}`,
	}, "\n") + "\n"
	var out, errBuf bytes.Buffer
	code := runWithEnv([]string{"mcp", "unified", "--profile", "readonly", "--schema-compat", "minimal"}, proc.Stdio{
		In:  strings.NewReader(in),
		Out: &out,
		Err: &errBuf,
	}, env)
	if code != 0 || errBuf.Len() != 0 {
		t.Fatalf("mcp unified readonly failed code=%d stderr=%q", code, errBuf.String())
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 5 {
		t.Fatalf("expected 5 JSON-RPC responses, got %d:\n%s", len(lines), out.String())
	}

	byID := make(map[int]string, len(lines))
	for _, line := range lines {
		var hdr struct {
			ID int `json:"id"`
		}
		if err := json.Unmarshal([]byte(line), &hdr); err != nil {
			t.Fatalf("unmarshal response id: %v (%s)", err, line)
		}
		byID[hdr.ID] = line
	}

	var listResp struct {
		Result struct {
			Tools []struct {
				Name        string         `json:"name"`
				InputSchema map[string]any `json:"inputSchema"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(byID[2]), &listResp); err != nil {
		t.Fatalf("unmarshal tools/list: %v (%s)", err, byID[2])
	}
	gotNames := make([]string, 0, len(listResp.Result.Tools))
	for _, tl := range listResp.Result.Tools {
		gotNames = append(gotNames, tl.Name)
	}
	wantReadonly := []string{"batch_search", "ctx_doctor", "ctx_search", "ctx_stats", "read_slices"}
	if strings.Join(gotNames, ",") != strings.Join(wantReadonly, ",") {
		t.Fatalf("readonly tools = %v, want %v", gotNames, wantReadonly)
	}
	if strings.Contains(byID[2], `"minItems"`) || strings.Contains(byID[2], `"minimum"`) || strings.Contains(byID[2], `"maximum"`) {
		t.Fatalf("schema-compat minimal leaked constraint keywords: %s", byID[2])
	}

	for idx, toolName := range []string{"apply_edits", "run_checks", "ctx_execute"} {
		respLine := byID[3+idx]
		if !strings.Contains(respLine, "Unknown tool: "+toolName) {
			t.Fatalf("expected tools/call %s to be rejected under readonly, got: %s", toolName, respLine)
		}
	}

	// 2. Combining --profile readonly with mutating --tools must fail with exit 2.
	var badOut, badErr bytes.Buffer
	code = runWithEnv([]string{"mcp", "unified", "--profile", "readonly", "--tools", "apply_edits"}, proc.Stdio{
		In:  strings.NewReader(""),
		Out: &badOut,
		Err: &badErr,
	}, env)
	if code != 2 || !strings.Contains(badErr.String(), "disallowed") {
		t.Fatalf("expected exit 2 for disallowed tool under readonly, got code=%d stderr=%q", code, badErr.String())
	}

	// 3. Env fallbacks AGY_DART_TOOLS + AGY_DART_SCHEMA_COMPAT
	envFallback := config.MapEnv{
		HomeDir: ws,
		CwdDir:  ws,
		Vars: map[string]string{
			"AGY_DART_TOOLS":         "batch_search",
			"AGY_DART_SCHEMA_COMPAT": "minimal",
		},
	}
	var envOut, envErr bytes.Buffer
	code = runWithEnv([]string{"mcp", "fast"}, proc.Stdio{
		In:  strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}` + "\n"),
		Out: &envOut,
		Err: &envErr,
	}, envFallback)
	if code != 0 || !strings.Contains(envOut.String(), `"batch_search"`) || strings.Contains(envOut.String(), `"apply_edits"`) || strings.Contains(envOut.String(), `"minItems"`) {
		t.Fatalf("env fallback filtering failed code=%d out=%s", code, envOut.String())
	}
}

func TestMCPConfigOutput(t *testing.T) {
	for _, host := range []string{"generic", "claude", "codex", "cursor", "agy"} {
		var out, errBuf bytes.Buffer
		code := run([]string{"mcp-config", "--host", host, "--server", "fast", "--profile", "minimal", "--schema-compat", "minimal"}, proc.Stdio{
			In:  strings.NewReader(""),
			Out: &out,
			Err: &errBuf,
		})
		if code != 0 || errBuf.Len() != 0 {
			t.Fatalf("mcp-config host=%s failed code=%d stderr=%q", host, code, errBuf.String())
		}
		var doc map[string]any
		if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
			t.Fatalf("mcp-config host=%s invalid JSON: %v\n%s", host, err, out.String())
		}
		if host == "codex" {
			if _, ok := doc["mcp_servers"]; !ok {
				t.Fatalf("codex host missing mcp_servers: %s", out.String())
			}
		} else {
			if _, ok := doc["mcpServers"]; !ok {
				t.Fatalf("host %s missing mcpServers: %s", host, out.String())
			}
		}
		if !strings.Contains(out.String(), `"--profile"`) || !strings.Contains(out.String(), `"--schema-compat"`) {
			t.Fatalf("expected non-default flags in args for host=%s: %s", host, out.String())
		}
	}

	var rulesOut, rulesErr bytes.Buffer
	code := run([]string{"mcp-config", "--rules-only", "--profile", "readonly"}, proc.Stdio{
		In:  strings.NewReader(""),
		Out: &rulesOut,
		Err: &rulesErr,
	})
	if code != 0 || rulesErr.Len() != 0 || !strings.Contains(rulesOut.String(), "batch_search") || strings.Contains(rulesOut.String(), "apply_edits") {
		t.Fatalf("mcp-config --rules-only --profile readonly unexpected: code=%d err=%q out=%s", code, rulesErr.String(), rulesOut.String())
	}
}

func TestDirectFastCLISliceAndCheckExitCodes(t *testing.T) {
	ws := t.TempDir()
	if err := os.MkdirAll(filepath.Join(ws, ".agy-dart"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, ".agy-dart", "config.json"), []byte(`{"sensitiveFileGuard":"deny"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, ".env"), []byte("SECRET=sk-ant-api03-1234567890abcdefghijklmnop\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "valid.go"), []byte("package demo\n\nfunc Greet() string {\n\treturn \"ok\"\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "app.log"), []byte("INFO: boot\nERROR: fake log line\nINFO: done\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	env := config.MapEnv{
		HomeDir: ws,
		CwdDir:  ws,
		Vars: map[string]string{
			"AGY_DART_DB_PATH": filepath.Join(ws, "test.db"),
		},
	}

	runCmd := func(args ...string) (int, string, string) {
		var out, errBuf bytes.Buffer
		code := runWithEnv(args, proc.Stdio{
			In:  strings.NewReader(""),
			Out: &out,
			Err: &errBuf,
		}, env)
		return code, out.String(), errBuf.String()
	}

	// slice: denied .env -> exit 1
	if code, out, errStr := runCmd("slice", ".env:1-2"); code != 1 || errStr != "" || !strings.Contains(out, "ERROR:") {
		t.Fatalf("slice denied .env: got code=%d err=%q out=%q, want exit 1", code, errStr, out)
	}

	// slice: nonexistent file -> exit 1
	if code, out, errStr := runCmd("slice", "missing.go:1-2"); code != 1 || errStr != "" || !strings.Contains(out, "ERROR:") {
		t.Fatalf("slice missing file: got code=%d err=%q out=%q, want exit 1", code, errStr, out)
	}

	// slice: --outline nonexistent file -> exit 1
	if code, out, errStr := runCmd("slice", "--outline", "missing.go"); code != 1 || errStr != "" || !strings.Contains(out, "ERROR:") {
		t.Fatalf("slice --outline missing file: got code=%d err=%q out=%q, want exit 1", code, errStr, out)
	}

	// slice: all requested symbols [not found] -> exit 1
	if code, out, errStr := runCmd("slice", "valid.go::MissingSym"); code != 1 || errStr != "" || !strings.Contains(out, "--- [not found]") {
		t.Fatalf("slice missing symbol: got code=%d err=%q out=%q, want exit 1", code, errStr, out)
	}

	// slice: valid file whose content contains "ERROR: fake log line" -> exit 0
	if code, out, errStr := runCmd("slice", "app.log:1-3"); code != 0 || errStr != "" || !strings.Contains(out, "ERROR: fake log line") {
		t.Fatalf("slice file containing ERROR line: got code=%d err=%q out=%q, want exit 0", code, errStr, out)
	}

	// slice: mixed [valid.go:1-2, missing.go:1-2] -> exit 0
	if code, out, errStr := runCmd("slice", "valid.go:1-2", "missing.go:1-2"); code != 0 || errStr != "" || !strings.Contains(out, "package demo") || !strings.Contains(out, "ERROR:") {
		t.Fatalf("slice mixed valid+missing: got code=%d err=%q out=%q, want exit 0", code, errStr, out)
	}

	// slice: mixed symbol match + not found -> exit 0
	if code, out, errStr := runCmd("slice", "valid.go::Greet,MissingSym"); code != 0 || errStr != "" || !strings.Contains(out, "func Greet") || !strings.Contains(out, "--- [not found]") {
		t.Fatalf("slice mixed symbol: got code=%d err=%q out=%q, want exit 0", code, errStr, out)
	}

	// slice: --outline valid file -> exit 0
	if code, out, errStr := runCmd("slice", "--outline", "valid.go"); code != 0 || errStr != "" || !strings.Contains(out, "Greet") {
		t.Fatalf("slice --outline valid: got code=%d err=%q out=%q, want exit 0", code, errStr, out)
	}

	// check: failing command -> exit 1 with structured summary printed to stdout
	if code, out, errStr := runCmd("check", "exit 1"); code != 1 || errStr != "" || !strings.Contains(out, "Checks: 0/1 passed, 1 failed") {
		t.Fatalf("check failing command: got code=%d err=%q out=%q, want exit 1 with Checks: 0/1 passed, 1 failed", code, errStr, out)
	}

	// check: mixed passing and failing commands -> exit 1
	if code, out, errStr := runCmd("check", "go version", "exit 1"); code != 1 || errStr != "" || !strings.Contains(out, "Checks: 1/2 passed, 1 failed") {
		t.Fatalf("check mixed commands: got code=%d err=%q out=%q, want exit 1 with Checks: 1/2 passed, 1 failed", code, errStr, out)
	}

	// check: passing command -> exit 0
	if code, out, errStr := runCmd("check", "go version"); code != 0 || errStr != "" || !strings.Contains(out, "Checks: 1/1 passed") {
		t.Fatalf("check passing command: got code=%d err=%q out=%q, want exit 0", code, errStr, out)
	}
}

func TestAuditHarnessPromptRetroAndCacheCLI(t *testing.T) {
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "ws")
	cfgDir := filepath.Join(tmp, ".gemini", "config")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "AGENTS.md"), []byte("# Minimal\nRun `go test ./...` before delivery.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(tmp, ".agents", "skills", "s1"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, ".agents", "skills", "s1", "SKILL.md"), []byte("---\nname: s1\ndescription: Short skill.\n---\n# Body\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(tmp, ".gemini", "antigravity", "builtin", "skills", "b1"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, ".gemini", "antigravity", "builtin", "skills", "b1", "SKILL.md"), []byte("---\nname: b1\ndescription: Builtin skill.\n---\n# Body\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	env := config.MapEnv{
		HomeDir: tmp,
		CwdDir:  ws,
		Vars:    map[string]string{"AGY_DART_CONFIG_PATH": filepath.Join(tmp, "missing-config.json")},
	}
	runCmd := func(args ...string) (int, string, string) {
		var out, errBuf bytes.Buffer
		code := runWithEnv(args, proc.Stdio{
			In:  strings.NewReader(""),
			Out: &out,
			Err: &errBuf,
		}, env)
		return code, out.String(), errBuf.String()
	}

	// 1. audit harness and audit prompt alias end-to-end
	for _, sub := range []string{"harness", "prompt"} {
		code, out, errStr := runCmd("audit", sub, "--workspace", ws, "--config-dir", cfgDir, "--workspace-only", "--json")
		if code != 0 || errStr != "" {
			t.Fatalf("audit %s failed code=%d stderr=%q", sub, code, errStr)
		}
		var doc map[string]any
		if err := json.Unmarshal([]byte(out), &doc); err != nil {
			t.Fatalf("audit %s invalid JSON: %v\n%s", sub, err, out)
		}
		if doc["ok"] != true || doc["score"] != float64(100) {
			t.Fatalf("audit %s unexpected doc: %+v", sub, doc)
		}
	}

	// 2. audit harness --help
	if code, out, errStr := runCmd("audit", "harness", "--help"); code != 0 || errStr != "" || !strings.Contains(out, "Usage: agy-dart audit harness") {
		t.Fatalf("audit harness --help unexpected: code=%d err=%q out=%q", code, errStr, out)
	}

	// 3. audit retro --json --html
	htmlOut := filepath.Join(tmp, "retro-card.html")
	code, out, errStr := runCmd("audit", "retro", "--workspace", ws, "--brain-root", filepath.Join(tmp, "brain"), "--json", "--html", htmlOut)
	if code != 0 || errStr != "" {
		t.Fatalf("audit retro failed code=%d stderr=%q", code, errStr)
	}
	if len(out) > 6144 {
		t.Fatalf("audit retro --json exceeded 6144 B: %d", len(out))
	}
	var retroDoc map[string]any
	if err := json.Unmarshal([]byte(out), &retroDoc); err != nil {
		t.Fatalf("audit retro invalid JSON: %v\n%s", err, out)
	}
	if retroDoc["ok"] != true {
		t.Fatalf("audit retro expected ok=true, got %+v", retroDoc)
	}
	if _, err := os.Stat(htmlOut); err != nil {
		t.Fatalf("audit retro did not write HTML report: %v", err)
	}

	// 4. audit cache --config-dir --skills-only --json (0-byte stderr)
	code, out, errStr = runCmd("audit", "cache", "--workspace", ws, "--config-dir", cfgDir, "--skills-only", "--json")
	if code != 0 || errStr != "" {
		t.Fatalf("audit cache --skills-only failed code=%d stderr=%q", code, errStr)
	}
	var cacheDoc map[string]any
	if err := json.Unmarshal([]byte(out), &cacheDoc); err != nil {
		t.Fatalf("audit cache invalid JSON: %v\n%s", err, out)
	}
	hb, ok := cacheDoc["hostBaseline"].(map[string]any)
	if !ok || hb["skillCount"] != float64(1) || hb["readOnly"] != true {
		t.Fatalf("unexpected hostBaseline in audit cache JSON: %+v", cacheDoc["hostBaseline"])
	}
}

func TestMCPSilentStderrOnParseError(t *testing.T) {
	if os.Getenv("AGY_DART_TEST_MCP_STDERR_CHILD") == "1" {
		os.Args = []string{"agy-dart", "mcp", "fast", "--nonexistent-flag"}
		main()
		return
	}

	cmd := exec.Command(os.Args[0], "-test.run=^TestMCPSilentStderrOnParseError$")
	cmd.Env = append(os.Environ(), "AGY_DART_TEST_MCP_STDERR_CHILD=1")
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	err := cmd.Run()
	if err == nil {
		t.Fatalf("expected non-zero exit code for invalid mcp flag, got 0")
	}
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() == 0 {
		t.Fatalf("expected non-zero ExitError, got %v", err)
	}
	if errBuf.Len() != 0 {
		t.Fatalf("expected 0 bytes on stderr for mcp parse error, got %d bytes: %q", errBuf.Len(), errBuf.String())
	}
}
