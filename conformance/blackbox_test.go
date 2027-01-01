package conformance

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

const (
	mcpWireLimitBytes = 8800 // includes trailing newline
	rpcTimeout        = 15 * time.Second
)

func candidateBin(t *testing.T) string {
	t.Helper()
	bin := strings.TrimSpace(os.Getenv("AGY_DART_BIN"))
	if bin == "" {
		t.Fatal("AGY_DART_BIN must be set to an explicit built agy-dart binary path (conformance never recompiles)")
	}
	abs, err := filepath.Abs(bin)
	if err != nil {
		t.Fatalf("resolve AGY_DART_BIN %q: %v", bin, err)
	}
	info, err := os.Stat(abs)
	if err != nil || info.IsDir() {
		t.Fatalf("invalid AGY_DART_BIN %q: err=%v", abs, err)
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		t.Fatalf("read AGY_DART_BIN %q: %v", abs, err)
	}
	sum := sha256.Sum256(data)
	t.Logf("testing candidate binary: %s (sha256=%s)", abs, hex.EncodeToString(sum[:8]))
	return abs
}

func repoRoot(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Clean(filepath.Join(wd, ".."))
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("expected go.mod at %s: %v", root, err)
	}
	return root
}

func isolatedEnv(homeDir, dbPath, cfgPath string, extra ...string) []string {
	var out []string
	for _, entry := range os.Environ() {
		k, _, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		u := strings.ToUpper(k)
		if u == "HOME" || u == "USERPROFILE" || u == "HOMEDRIVE" || u == "HOMEPATH" ||
			u == "PORT" || u == "CONVERSATION_ID" || u == "GEMINI_HOME" ||
			strings.HasPrefix(u, "ANTIGRAVITY_") || strings.HasPrefix(u, "AGY_DART_") ||
			strings.HasPrefix(u, "AGY_FAST_") || strings.HasPrefix(u, "SIDECAR_") {
			continue
		}
		out = append(out, entry)
	}
	out = append(out,
		"HOME="+homeDir,
		"USERPROFILE="+homeDir,
		"AGY_DART_DB_PATH="+dbPath,
		"AGY_DART_CONFIG_PATH="+cfgPath,
	)
	return append(out, extra...)
}

func runCLI(t *testing.T, bin string, env []string, dir, stdin string, args ...string) (string, string, int) {
	t.Helper()
	cmd := exec.Command(bin, args...)
	cmd.Dir = dir
	cmd.Env = env
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	err := cmd.Run()
	code := 0
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else {
			t.Fatalf("exec %s %v failed: %v", bin, args, err)
		}
	}
	return outBuf.String(), errBuf.String(), code
}

func runHook(t *testing.T, bin, sub string, env []string, dir string, payload any) (map[string]any, int) {
	t.Helper()
	var raw string
	switch v := payload.(type) {
	case string:
		raw = v
	default:
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatalf("marshal hook payload: %v", err)
		}
		raw = string(b)
	}
	stdout, stderr, code := runCLI(t, bin, env, dir, raw, "hook", sub)
	if code != 0 {
		t.Fatalf("hook %s exit=%d stdout=%q stderr=%q", sub, code, stdout, stderr)
	}
	if len(stderr) != 0 {
		t.Fatalf("hook %s expected 0B stderr, got %dB: %q", sub, len(stderr), stderr)
	}
	trimmed := strings.TrimSuffix(strings.ReplaceAll(stdout, "\r\n", "\n"), "\n")
	if strings.Contains(trimmed, "\n") || trimmed == "" {
		t.Fatalf("hook %s expected single JSON line, got %q", sub, stdout)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(trimmed), &doc); err != nil {
		t.Fatalf("hook %s invalid JSON %q: %v", sub, trimmed, err)
	}
	return doc, len(stderr)
}

func TestBlackboxTurn0PrefixBudgetGolden(t *testing.T) {
	bin := candidateBin(t)
	root := repoRoot(t)
	tmp := t.TempDir()
	env := isolatedEnv(tmp, filepath.Join(tmp, "state.sqlite"), filepath.Join(tmp, "config.json"))

	stdout, stderr, code := runCLI(t, bin, env, root, "", "audit", "prefix-budget", "--json")
	if code != 0 || len(stderr) != 0 {
		t.Fatalf("audit prefix-budget failed: rc=%d stderr=%q", code, stderr)
	}
	gotNorm := strings.ReplaceAll(stdout, "\r\n", "\n")

	goldenPath := filepath.Join(root, "conformance", "turn0_golden.json")
	wantBytes, err := os.ReadFile(goldenPath)
	if err != nil {
		t.Fatalf("read %s: %v", goldenPath, err)
	}
	wantNorm := strings.ReplaceAll(string(wantBytes), "\r\n", "\n")
	if gotNorm != wantNorm {
		t.Fatalf("Turn-0 prefix-budget golden mismatch!\ngot:\n%s\nwant:\n%s", gotNorm, wantNorm)
	}

	var doc struct {
		WithinBudget bool `json:"withinBudget"`
	}
	if err := json.Unmarshal([]byte(gotNorm), &doc); err != nil || !doc.WithinBudget {
		t.Fatalf("expected withinBudget=true, got err=%v doc=%+v", err, doc)
	}
}

type mcpProc struct {
	cmd       *exec.Cmd
	inW       io.WriteCloser
	sc        *bufio.Scanner
	stderrBuf bytes.Buffer
	nextID    int
}

func startMCP(t *testing.T, bin string, env []string, dir string, args ...string) *mcpProc {
	t.Helper()
	cmd := exec.Command(bin, args...)
	cmd.Dir = dir
	cmd.Env = env
	inW, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	outR, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	p := &mcpProc{cmd: cmd, inW: inW, sc: bufio.NewScanner(outR)}
	p.sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	cmd.Stderr = &p.stderrBuf
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = p.inW.Close()
		if p.cmd.Process != nil && p.cmd.ProcessState == nil {
			_ = p.cmd.Process.Kill()
		}
	})
	return p
}

func (p *mcpProc) request(t *testing.T, method string, params any) ([]byte, int) {
	t.Helper()
	p.nextID++
	req, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      p.nextID,
		"method":  method,
		"params":  params,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.inW.Write(append(req, '\n')); err != nil {
		t.Fatal(err)
	}

	type rd struct {
		line []byte
		err  error
	}
	for {
		ch := make(chan rd, 1)
		go func() {
			if p.sc.Scan() {
				ch <- rd{line: append([]byte(nil), p.sc.Bytes()...)}
			} else if err := p.sc.Err(); err != nil {
				ch <- rd{err: err}
			} else {
				ch <- rd{err: io.EOF}
			}
		}()
		var res rd
		select {
		case res = <-ch:
		case <-time.After(rpcTimeout):
			t.Fatalf("mcp %s timed out", method)
		}
		if res.err != nil {
			t.Fatalf("mcp %s read: %v (stderr=%q)", method, res.err, p.stderrBuf.String())
		}
		trimmed := bytes.TrimSpace(res.line)
		if len(trimmed) == 0 {
			continue
		}
		var peek struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		if json.Unmarshal(trimmed, &peek) == nil && peek.Method == "roots/list" {
			ack, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": peek.ID, "result": map[string]any{"roots": []any{}}})
			_, _ = p.inW.Write(append(ack, '\n'))
			continue
		}
		// Wire byte limit includes trailing newline.
		return trimmed, len(trimmed) + 1
	}
}

func (p *mcpProc) closeAndAssertZeroStderr(t *testing.T) {
	t.Helper()
	_ = p.inW.Close()
	done := make(chan error, 1)
	go func() { done <- p.cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("mcp exit error: %v (stderr=%q)", err, p.stderrBuf.String())
		}
	case <-time.After(5 * time.Second):
		_ = p.cmd.Process.Kill()
		<-done
		t.Fatal("mcp server did not exit cleanly after stdin EOF")
	}
	if p.stderrBuf.Len() != 0 {
		t.Fatalf("mcp expected 0B stderr, got %dB: %q", p.stderrBuf.Len(), p.stderrBuf.String())
	}
}

func TestBlackboxMCPWireBudgetAndUIExemption(t *testing.T) {
	bin := candidateBin(t)
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	// Create a big file so read_slices exercises the 8,800B truncation cap.
	var big strings.Builder
	for i := 0; i < 400; i++ {
		fmt.Fprintf(&big, "line_%04d: %s\n", i, strings.Repeat("x", 60))
	}
	if err := os.WriteFile(filepath.Join(ws, "big.txt"), []byte(big.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	env := isolatedEnv(tmp, filepath.Join(tmp, "state.sqlite"), filepath.Join(tmp, "config.json"))

	// 1. agy-dart_fast: tools/list sorted + tools/call <= 8800B (incl. newline) + 0B stderr.
	fast := startMCP(t, bin, env, ws, "mcp", "fast")
	fast.request(t, "initialize", map[string]any{
		"protocolVersion": "2024-11-05",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "conformance", "version": "1.0"},
	})
	rawList, listBytes := fast.request(t, "tools/list", map[string]any{})
	if listBytes > mcpWireLimitBytes {
		t.Fatalf("fast tools/list wire bytes %d > %d", listBytes, mcpWireLimitBytes)
	}
	var listResp struct {
		Result struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(rawList, &listResp); err != nil {
		t.Fatalf("unmarshal fast tools/list: %v", err)
	}
	names := make([]string, 0, len(listResp.Result.Tools))
	for _, tl := range listResp.Result.Tools {
		names = append(names, tl.Name)
	}
	if len(names) == 0 || !sort.StringsAreSorted(names) {
		t.Fatalf("fast tools not sorted/non-empty: %v", names)
	}

	_, callBytes := fast.request(t, "tools/call", map[string]any{
		"name":      "read_slices",
		"arguments": map[string]any{"cwd": ws, "lineRanges": []string{"big.txt:1-400"}},
	})
	if callBytes > mcpWireLimitBytes {
		t.Fatalf("fast tools/call wire bytes %d > %d", callBytes, mcpWireLimitBytes)
	}
	fast.closeAndAssertZeroStderr(t)

	// 2. agy-dart_context: tools/list <= 8800B AND UI resources/read exempt from 8800B cap + 0B stderr.
	ctxSrv := startMCP(t, bin, env, ws, "mcp", "context")
	ctxSrv.request(t, "initialize", map[string]any{
		"protocolVersion": "2024-11-05",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "conformance", "version": "1.0"},
	})
	_, ctxListBytes := ctxSrv.request(t, "tools/list", map[string]any{})
	if ctxListBytes > mcpWireLimitBytes {
		t.Fatalf("context tools/list wire bytes %d > %d", ctxListBytes, mcpWireLimitBytes)
	}
	resRaw, resBytes := ctxSrv.request(t, "resources/read", map[string]any{"uri": "ui://agy-dart/diagnostics.html"})
	if !bytes.Contains(resRaw, []byte("agy-dart-diagnostics")) || resBytes <= mcpWireLimitBytes {
		t.Fatalf("expected diagnostics HTML UI resource exempt above %dB, got %dB", mcpWireLimitBytes, resBytes)
	}
	ctxSrv.closeAndAssertZeroStderr(t)
}

func TestBlackboxHookRead46KBAndDumpContracts(t *testing.T) {
	bin := candidateBin(t)
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	// >46,080 bytes file for read_file pagination & shell dump contracts.
	bigContent := strings.Repeat("0123456789abcdef\n", 4000) // ~68 KB
	bigPath := filepath.Join(ws, "big.log")
	if err := os.WriteFile(bigPath, []byte(bigContent), 0o644); err != nil {
		t.Fatal(err)
	}

	env := isolatedEnv(tmp, filepath.Join(tmp, "state.sqlite"), filepath.Join(tmp, "config.json"))

	// Malformed JSON fails open cleanly with 0B stderr.
	fo, _ := runHook(t, bin, "pre-tool-use", env, ws, "{bad-json")
	if len(fo) != 0 {
		t.Fatalf("malformed hook JSON expected {}, got %v", fo)
	}

	// Gate->Fast 0-SQLite invariants: AGENTS.md allow & shell dump deny must not create SQLite DB.
	agentsPath := filepath.Join(ws, "AGENTS.md")
	if err := os.WriteFile(agentsPath, []byte("# rules\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	dbNoWrite := filepath.Join(tmp, "fastpath.sqlite")
	fastEnv := isolatedEnv(tmp, dbNoWrite, filepath.Join(tmp, "config.json"))
	agentsRes, _ := runHook(t, bin, "pre-tool-use", fastEnv, ws, map[string]any{
		"conversationId": "bb-agents-fast",
		"cwd":            ws,
		"toolCall":       map[string]any{"name": "read_file", "args": map[string]any{"Path": agentsPath}},
	})
	if agentsRes["decision"] != "allow" {
		t.Fatalf("AGENTS.md read_file expected allow, got %v", agentsRes)
	}
	dumpRes, _ := runHook(t, bin, "pre-tool-use", fastEnv, ws, map[string]any{
		"conversationId": "bb-dump",
		"cwd":            ws,
		"toolCall":       map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": "cat big.log"}},
	})
	if dumpRes["decision"] != "deny" {
		t.Fatalf("cat big.log expected deny, got %v", dumpRes)
	}
	if _, err := os.Stat(dbNoWrite); !os.IsNotExist(err) {
		t.Fatalf("0-SQLite fast-path / dump-deny must not create SQLite DB %s", dbNoWrite)
	}

	// Benign git status command allowed cleanly with 0B stderr.
	allowRes, _ := runHook(t, bin, "pre-tool-use", env, ws, map[string]any{
		"conversationId": "bb-benign",
		"cwd":            ws,
		"toolCall":       map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": "git status"}},
	})
	if allowRes["decision"] != "allow" {
		t.Fatalf("git status expected allow, got %v", allowRes)
	}

	// read_file size-guard & pagination dedup contracts:
	// 1) Unbounded read of >16KB big.log is denied; bounded range is allowed.
	rUnbounded, _ := runHook(t, bin, "pre-tool-use", env, ws, map[string]any{
		"conversationId": "bb-read-guard",
		"cwd":            ws,
		"toolCall":       map[string]any{"name": "read_file", "args": map[string]any{"Path": bigPath}},
	})
	if rUnbounded["decision"] != "deny" {
		t.Fatalf("unbounded read_file of 68KB file expected deny, got %v", rUnbounded)
	}
	rBounded, _ := runHook(t, bin, "pre-tool-use", env, ws, map[string]any{
		"conversationId": "bb-read-guard",
		"cwd":            ws,
		"toolCall":       map[string]any{"name": "read_file", "args": map[string]any{"Path": bigPath, "StartLine": 1, "EndLine": 100}},
	})
	if rBounded["decision"] != "allow" {
		t.Fatalf("bounded read_file expected allow, got %v", rBounded)
	}
	// 2) 900-line file (<16KB): 1st read allows 1..800, 2nd identical read denies, StartLine=801 & ByteOffset allow.
	var longBuf strings.Builder
	for i := 1; i <= 900; i++ {
		fmt.Fprintf(&longBuf, "L%04d\n", i)
	}
	longPath := filepath.Join(ws, "long.txt")
	if err := os.WriteFile(longPath, []byte(longBuf.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	r1, _ := runHook(t, bin, "pre-tool-use", env, ws, map[string]any{
		"conversationId": "bb-read-dedup",
		"cwd":            ws,
		"toolCall":       map[string]any{"name": "read_file", "args": map[string]any{"Path": longPath}},
	})
	if r1["decision"] != "allow" {
		t.Fatalf("first read_file of long.txt expected allow, got %v", r1)
	}
	r2, _ := runHook(t, bin, "pre-tool-use", env, ws, map[string]any{
		"conversationId": "bb-read-dedup",
		"cwd":            ws,
		"toolCall":       map[string]any{"name": "read_file", "args": map[string]any{"Path": longPath}},
	})
	if r2["decision"] != "deny" {
		t.Fatalf("duplicate read_file of long.txt expected deny, got %v", r2)
	}
	r3, _ := runHook(t, bin, "pre-tool-use", env, ws, map[string]any{
		"conversationId": "bb-read-dedup",
		"cwd":            ws,
		"toolCall":       map[string]any{"name": "read_file", "args": map[string]any{"Path": longPath, "StartLine": 801}},
	})
	if r3["decision"] != "allow" {
		t.Fatalf("paginated StartLine=801 read_file expected allow, got %v", r3)
	}
	r4, _ := runHook(t, bin, "pre-tool-use", env, ws, map[string]any{
		"conversationId": "bb-read-dedup",
		"cwd":            ws,
		"toolCall":       map[string]any{"name": "read_file", "args": map[string]any{"Path": longPath, "ByteOffset": 46080}},
	})
	if r4["decision"] != "allow" {
		t.Fatalf("ByteOffset=46080 read_file expected allow, got %v", r4)
	}
}

func TestBlackboxReadOnlyPopulated156DBZeroWrite(t *testing.T) {
	bin := candidateBin(t)
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	dbDir := filepath.Join(tmp, "dbdir")
	if err := os.MkdirAll(dbDir, 0o755); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(dbDir, "state.sqlite")
	env := isolatedEnv(tmp, dbPath, filepath.Join(tmp, "config.json"))

	// Populate a real user_version=156 DB through the binary itself (ctx_index via MCP context).
	ctxSrv := startMCP(t, bin, env, ws, "mcp", "context")
	ctxSrv.request(t, "initialize", map[string]any{
		"protocolVersion": "2024-11-05",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "conformance", "version": "1.0"},
	})
	ctxSrv.request(t, "tools/call", map[string]any{
		"name":      "ctx_index",
		"arguments": map[string]any{"content": "populated 156 fixture body alpha beta", "source": "conformance-seed"},
	})
	ctxSrv.closeAndAssertZeroStderr(t)

	// Remove any leftover -wal/-shm only if closed cleanly; verify DB actually exists and is non-empty.
	stBefore, err := os.Stat(dbPath)
	if err != nil || stBefore.Size() == 0 {
		t.Fatalf("expected populated DB at %s, err=%v", dbPath, err)
	}
	bytesBefore, err := os.ReadFile(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	sumBefore := sha256.Sum256(bytesBefore)
	entriesBefore, err := os.ReadDir(dbDir)
	if err != nil {
		t.Fatal(err)
	}
	namesBefore := make([]string, 0, len(entriesBefore))
	for _, e := range entriesBefore {
		namesBefore = append(namesBefore, e.Name())
	}
	sort.Strings(namesBefore)

	// Run read-only commands against the populated DB.
	for _, args := range [][]string{
		{"status", "--json"},
		{"doctor", "--target", "agy", "--json"},
		{"audit", "quota", "--no-live", "--json"},
	} {
		_, stderr, code := runCLI(t, bin, env, ws, "", args...)
		if code != 0 {
			t.Fatalf("read-only cmd %v failed rc=%d stderr=%q", args, code, stderr)
		}
	}

	entriesAfter, err := os.ReadDir(dbDir)
	if err != nil {
		t.Fatal(err)
	}
	namesAfter := make([]string, 0, len(entriesAfter))
	for _, e := range entriesAfter {
		namesAfter = append(namesAfter, e.Name())
	}
	sort.Strings(namesAfter)
	if strings.Join(namesBefore, ",") != strings.Join(namesAfter, ",") {
		t.Fatalf("read-only commands changed dbdir files: before=%v after=%v", namesBefore, namesAfter)
	}
	bytesAfter, err := os.ReadFile(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if sha256.Sum256(bytesAfter) != sumBefore {
		t.Fatalf("read-only commands mutated populated 156 DB bytes")
	}
}

func TestBlackboxFiveHostInstallAndUninstallIsolated(t *testing.T) {
	bin := candidateBin(t)
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	poisonGemini := filepath.Join(tmp, "poison-gemini-home")
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(poisonGemini, ".gemini", "config"), 0o755); err != nil {
		t.Fatal(err)
	}

	// Ensure isolatedEnv strips GEMINI_HOME even if set in parent env.
	t.Setenv("GEMINI_HOME", poisonGemini)
	env := isolatedEnv(home, filepath.Join(home, ".agy-dart", "state.sqlite"), filepath.Join(home, ".agy-dart", "config.json"))

	// Seed a user sentinel in DSH & Claude configs to verify non-destructive round-trip.
	claudeCfg := filepath.Join(home, ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(claudeCfg), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(claudeCfg, []byte("{\"userKeep\": true}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	const allFive = "agy,claude,codex,dsh,opencode"
	outInst, errInst, rcInst := runCLI(t, bin, env, home, "", "install", "--target", allFive, "--no-sync-hosts", "--json")
	if rcInst != 0 {
		t.Fatalf("install 5 hosts failed rc=%d stderr=%q stdout=%q", rcInst, errInst, outInst)
	}
	for _, host := range []string{"agy", "claude", "codex", "dsh", "opencode"} {
		if !strings.Contains(outInst, host) {
			t.Fatalf("install JSON missing target %q:\n%s", host, outInst)
		}
	}

	// Verify poison GEMINI_HOME was never touched.
	if _, err := os.Stat(filepath.Join(poisonGemini, ".gemini", "config", "plugins", "agy-dart")); !os.IsNotExist(err) {
		t.Fatalf("isolated install leaked into GEMINI_HOME %s", poisonGemini)
	}

	outUninst, errUninst, rcUninst := runCLI(t, bin, env, home, "", "uninstall", "--target", allFive, "--no-sync-hosts", "--json")
	if rcUninst != 0 {
		t.Fatalf("uninstall 5 hosts failed rc=%d stderr=%q stdout=%q", rcUninst, errUninst, outUninst)
	}
	afterClaude, err := os.ReadFile(claudeCfg)
	if err != nil || !strings.Contains(string(afterClaude), `"userKeep"`) {
		t.Fatalf("uninstall damaged user claude config: err=%v body=%q", err, string(afterClaude))
	}
}

// TestBlackboxP0SecuritySuite verifies the 3 P0 shell-security contracts
// enforced starting in M1 (set AGY_DART_REQUIRE_P0=1 to fail on bypass).
func TestBlackboxP0SecuritySuite(t *testing.T) {
	if os.Getenv("AGY_DART_REQUIRE_P0") != "1" {
		t.Skip("baseline 0f435f9 skips P0 suite; M1+ enables AGY_DART_REQUIRE_P0=1")
	}
	bin := candidateBin(t)
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, ".env"), []byte("SECRET_TOKEN=supersecret123456\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "big.log"), []byte(strings.Repeat("x", 70*1024)), 0o644); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name  string
		cmd   string
		extra []string
	}{
		{"time_empty_then_cat_env", "time; cat .env", []string{"AGY_DART_SENSITIVE_FILE_GUARD=deny"}},
		{"ansi_c_big_dump_with_guard_off", "cat $'big.log'", []string{"AGY_DART_SENSITIVE_FILE_GUARD=off"}},
		{"cmd_subst_cat_env", "cat $(printf .env)", []string{"AGY_DART_SENSITIVE_FILE_GUARD=deny"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := isolatedEnv(tmp, filepath.Join(tmp, tc.name+".sqlite"), filepath.Join(tmp, "config.json"), tc.extra...)
			res, _ := runHook(t, bin, "pre-tool-use", env, ws, map[string]any{
				"conversationId": "p0-" + tc.name,
				"cwd":            ws,
				"toolCall":       map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": tc.cmd}},
			})
			if res["decision"] != "deny" {
				t.Fatalf("P0 vector %q expected deny, got %v", tc.cmd, res)
			}
		})
	}
}
