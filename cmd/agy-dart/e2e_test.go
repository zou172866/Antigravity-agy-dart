package main

import (
	"agy-dart/internal/buildinfo"
	"agy-dart/internal/identity"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/store"
	"agy-dart/internal/utf8cap"
	"bufio"
	"bytes"
	"crypto/sha256"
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
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func binaryName() string {
	if runtime.GOOS == "windows" {
		return "agy-dart.exe"
	}
	return "agy-dart"
}

func isolatedEnv(homeDir, dbPath, cfgPath string, extra ...string) []string {
	var out []string
	skip := map[string]bool{
		"HOME":                               true,
		"USERPROFILE":                        true,
		"HOMEDRIVE":                          true,
		"HOMEPATH":                           true,
		"AGY_DART_DB_PATH":                   true,
		"AGY_DART_CONFIG_PATH":               true,
		"AGY_DART_SANDBOX_TMP":               true,
		"ANTIGRAVITY_LS_ADDRESS":             true,
		"ANTIGRAVITY_CSRF_TOKEN":             true,
		"ANTIGRAVITY_SIDECAR_WEB_PORT":       true,
		"ANTIGRAVITY_SIDECAR_UI_TOKEN":       true,
		"ANTIGRAVITY_CONVERSATION_ID":        true,
		"ANTIGRAVITY_ROOT_CONVERSATION_ID":   true,
		"ANTIGRAVITY_PARENT_CONVERSATION_ID": true,
		"PORT":                               true,
	}
	for _, kv := range os.Environ() {
		k, _, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		if skip[strings.ToUpper(k)] || skip[k] {
			continue
		}
		out = append(out, kv)
	}
	out = append(out,
		"HOME="+homeDir,
		"USERPROFILE="+homeDir,
		"AGY_DART_DB_PATH="+dbPath,
		"AGY_DART_CONFIG_PATH="+cfgPath,
	)
	out = append(out, extra...)
	return out
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.Write(p)
}

func (s *syncBuffer) Len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.Len()
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.String()
}

type lineMatchWriter struct {
	mu      sync.Mutex
	buf     bytes.Buffer
	re      *regexp.Regexp
	subIdx  int
	prefix  string
	matched bool
	ch      chan string
}

func newLineMatchWriter(re *regexp.Regexp, subIdx int, prefix string) *lineMatchWriter {
	return &lineMatchWriter{
		re:     re,
		subIdx: subIdx,
		prefix: prefix,
		ch:     make(chan string, 1),
	}
}

func (w *lineMatchWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.matched {
		return len(p), nil
	}
	_, _ = w.buf.Write(p)
	for {
		data := w.buf.Bytes()
		nl := bytes.IndexByte(data, '\n')
		if nl < 0 {
			break
		}
		line := string(data[:nl])
		w.buf.Next(nl + 1)
		if w.checkLineLocked(line) {
			break
		}
	}
	return len(p), nil
}

func (w *lineMatchWriter) checkLineLocked(line string) bool {
	if w.subIdx == 0 {
		if m := w.re.FindString(line); m != "" {
			w.matched = true
			w.ch <- w.prefix + m
			return true
		}
		return false
	}
	if m := w.re.FindStringSubmatch(line); len(m) > w.subIdx && m[w.subIdx] != "" {
		w.matched = true
		w.ch <- w.prefix + m[w.subIdx]
		return true
	}
	return false
}

func (w *lineMatchWriter) Flush() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.matched && w.buf.Len() > 0 {
		w.checkLineLocked(w.buf.String())
		w.buf.Reset()
	}
	if !w.matched {
		w.matched = true
		close(w.ch)
	}
}

type mcpProcClient struct {
	t      *testing.T
	cmd    *exec.Cmd
	inW    io.WriteCloser
	outR   *bufio.Reader
	errBuf *syncBuffer
	nextID int
	useCL  bool
}

func startMCPBinary(t *testing.T, bin string, env []string, dir string, useContentLength bool, args ...string) *mcpProcClient {
	t.Helper()
	cmd := exec.Command(bin, args...)
	cmd.Dir = dir
	cmd.Env = env
	inW, err := cmd.StdinPipe()
	if err != nil {
		t.Fatalf("stdin pipe: %v", err)
	}
	outR, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("stdout pipe: %v", err)
	}
	var errBuf syncBuffer
	cmd.Stderr = &errBuf
	if err := cmd.Start(); err != nil {
		t.Fatalf("start %v: %v", args, err)
	}
	c := &mcpProcClient{
		t:      t,
		cmd:    cmd,
		inW:    inW,
		outR:   bufio.NewReader(outR),
		errBuf: &errBuf,
		useCL:  useContentLength,
	}
	t.Cleanup(func() {
		_ = inW.Close()
		waitCh := make(chan error, 1)
		go func() { waitCh <- cmd.Wait() }()
		select {
		case <-waitCh:
		case <-time.After(5 * time.Second):
			_ = cmd.Process.Kill()
			<-waitCh
		}
	})
	return c
}

func (c *mcpProcClient) writeFrame(payload []byte) {
	c.t.Helper()
	if c.useCL {
		hdr := fmt.Sprintf("Content-Length: %d\r\n\r\n", len(payload))
		if _, err := io.WriteString(c.inW, hdr); err != nil {
			c.t.Fatalf("write CL header: %v", err)
		}
		if _, err := c.inW.Write(payload); err != nil {
			c.t.Fatalf("write CL payload: %v", err)
		}
		return
	}
	if _, err := c.inW.Write(append(payload, '\n')); err != nil {
		c.t.Fatalf("write NDJSON: %v", err)
	}
}

func (c *mcpProcClient) readFrame() ([]byte, int) {
	c.t.Helper()
	if c.useCL {
		var contentLen int
		for {
			line, err := c.outR.ReadString('\n')
			if err != nil {
				c.t.Fatalf("read CL header: %v", err)
			}
			trimmed := strings.TrimSpace(line)
			if trimmed == "" {
				break
			}
			if k, v, ok := strings.Cut(trimmed, ":"); ok && strings.EqualFold(strings.TrimSpace(k), "Content-Length") {
				n, err := strconv.Atoi(strings.TrimSpace(v))
				if err != nil {
					c.t.Fatalf("invalid Content-Length %q: %v", v, err)
				}
				contentLen = n
			}
		}
		buf := make([]byte, contentLen)
		if _, err := io.ReadFull(c.outR, buf); err != nil {
			c.t.Fatalf("read CL body: %v", err)
		}
		return buf, len(buf)
	}
	line, err := c.outR.ReadBytes('\n')
	if err != nil {
		c.t.Fatalf("read NDJSON: %v", err)
	}
	trimmed := bytes.TrimSpace(line)
	return trimmed, len(trimmed)
}

func (c *mcpProcClient) call(method string, params any) (json.RawMessage, int) {
	c.t.Helper()
	c.nextID++
	req := map[string]any{
		"jsonrpc": "2.0",
		"id":      c.nextID,
		"method":  method,
		"params":  params,
	}
	b, err := json.Marshal(req)
	if err != nil {
		c.t.Fatalf("marshal %s: %v", method, err)
	}
	c.writeFrame(b)
	for {
		raw, wireLen := c.readFrame()
		var peek struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		if json.Unmarshal(raw, &peek) == nil && peek.Method == "roots/list" {
			reply, _ := json.Marshal(map[string]any{
				"jsonrpc": "2.0",
				"id":      peek.ID,
				"result":  map[string]any{"roots": []any{}},
			})
			c.writeFrame(reply)
			continue
		}
		return raw, wireLen
	}
}

func (c *mcpProcClient) callToolFull(name string, args any) (text string, structured map[string]any, isError bool, wireLen int) {
	c.t.Helper()
	raw, wireLen := c.call("tools/call", map[string]any{
		"name":      name,
		"arguments": args,
	})
	if wireLen > utf8cap.MaxWireBytes {
		c.t.Fatalf("wire frame for %s exceeded %d bytes: got %d", name, utf8cap.MaxWireBytes, wireLen)
	}
	var resp struct {
		Error *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
		Result struct {
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
			StructuredContent map[string]any `json:"structuredContent"`
			IsError           bool           `json:"isError"`
		} `json:"result"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		c.t.Fatalf("unmarshal %s response: %v\nraw: %s", name, err, string(raw))
	}
	if resp.Error != nil {
		c.t.Fatalf("%s JSON-RPC error %d: %s", name, resp.Error.Code, resp.Error.Message)
	}
	if len(resp.Result.Content) > 0 {
		text = resp.Result.Content[0].Text
	}
	return text, resp.Result.StructuredContent, resp.Result.IsError, wireLen
}

func (c *mcpProcClient) callTool(name string, args any) (string, bool, int) {
	text, _, isErr, wireLen := c.callToolFull(name, args)
	return text, isErr, wireLen
}

func (c *mcpProcClient) closeAndAssertZeroStderr() {
	c.t.Helper()
	_ = c.inW.Close()
	if err := c.cmd.Wait(); err != nil {
		c.t.Fatalf("mcp process exited with error: %v (stderr=%q)", err, c.errBuf.String())
	}
	if c.errBuf.Len() != 0 {
		c.t.Fatalf("expected 0-byte stderr, got %q", c.errBuf.String())
	}
}

func TestE2EBinary(t *testing.T) {
	binDir := t.TempDir()
	bin := filepath.Join(binDir, binaryName())
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("abs repo root: %v", err)
	}

	buildCmd := exec.Command("go", "build", "-ldflags=-s -w", "-o", bin, "./cmd/agy-dart")
	buildCmd.Dir = repoRoot
	buildCmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("go build failed: %v\n%s", err, string(out))
	}
	st, err := os.Stat(bin)
	if err != nil {
		t.Fatalf("stat built binary: %v", err)
	}
	t.Logf("cold CGO_ENABLED=0 binary size: %d bytes (%.2f MiB)", st.Size(), float64(st.Size())/(1024*1024))

	t.Run("HostAdapters", func(t *testing.T) {
		node, err := exec.LookPath("node")
		if err != nil {
			t.Skip("host adapter tests require Node")
		}
		tmp := t.TempDir()
		cmd := exec.Command(node, "--test", filepath.Join(repoRoot, "scripts", "host-adapters.test.mjs"),
			filepath.Join(repoRoot, "opencode", "agy-dart.test.mjs"))
		cmd.Dir = tmp
		cmd.Env = isolatedEnv(tmp, filepath.Join(tmp, "context.db"), filepath.Join(tmp, "config.json"), "AGY_DART_BIN="+bin)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("host adapters: %v\n%s", err, out)
		}
	})

	t.Run("MCPFast_NDJSON_And_ContentLength", func(t *testing.T) {
		for _, useCL := range []bool{false, true} {
			modeName := "ndjson"
			if useCL {
				modeName = "content-length"
			}
			t.Run(modeName, func(t *testing.T) {
				tmp := t.TempDir()
				ws := filepath.Join(tmp, "ws")
				_ = os.MkdirAll(ws, 0o755)
				targetFile := filepath.Join(ws, "hello.go")
				_ = os.WriteFile(targetFile, []byte("package main\n\nfunc Hello() string {\n\treturn \"world\"\n}\n"), 0o644)

				env := isolatedEnv(tmp, filepath.Join(tmp, "context.db"), filepath.Join(tmp, "config.json"))
				pc := startMCPBinary(t, bin, env, ws, useCL, "mcp", "fast")

				initRaw, _ := pc.call("initialize", map[string]any{
					"protocolVersion": "2025-03-26",
					"capabilities":    map[string]any{},
					"clientInfo":      map[string]any{"name": "e2e", "version": "1.0"},
				})
				if !strings.Contains(string(initRaw), "agy-dart_fast") {
					t.Fatalf("initialize missing server name: %s", string(initRaw))
				}

				list1, _ := pc.call("tools/list", map[string]any{})
				list2, _ := pc.call("tools/list", map[string]any{})
				var e1, e2 struct {
					Result json.RawMessage `json:"result"`
				}
				_ = json.Unmarshal(list1, &e1)
				_ = json.Unmarshal(list2, &e2)
				if sha256.Sum256(e1.Result) != sha256.Sum256(e2.Result) {
					t.Fatalf("tools/list not deterministic")
				}

				var parsed struct {
					Result struct {
						Tools []struct {
							Name        string `json:"name"`
							InputSchema struct {
								Required []string `json:"required"`
							} `json:"inputSchema"`
						} `json:"tools"`
					} `json:"result"`
				}
				if err := json.Unmarshal(list1, &parsed); err != nil {
					t.Fatalf("unmarshal tools/list: %v", err)
				}
				if len(parsed.Result.Tools) != 4 {
					t.Fatalf("expected 4 tools, got %d", len(parsed.Result.Tools))
				}
				for _, tl := range parsed.Result.Tools {
					for _, req := range tl.InputSchema.Required {
						if req == "toolSummary" {
							t.Fatalf("%s must not declare toolSummary in required", tl.Name)
						}
					}
				}

				searchTxt, isErr, _ := pc.callTool("batch_search", map[string]any{
					"cwd":     ws,
					"queries": []map[string]any{{"type": "text", "pattern": "Hello"}},
				})
				if isErr || !strings.Contains(searchTxt, "hello.go") {
					t.Fatalf("batch_search failed (isErr=%v): %s", isErr, searchTxt)
				}

				sliceTxt, isErr, _ := pc.callTool("read_slices", map[string]any{
					"cwd":        ws,
					"lineRanges": []string{"hello.go:1-5"},
				})
				if isErr || !strings.Contains(sliceTxt, "func Hello") {
					t.Fatalf("read_slices failed (isErr=%v): %s", isErr, sliceTxt)
				}

				verifyCmd := "echo verify-ok"
				editTxt, isErr, _ := pc.callTool("apply_edits", map[string]any{
					"cwd": ws,
					"edits": []map[string]any{{
						"path": "hello.go",
						"hunks": []map[string]any{{
							"target":      `"world"`,
							"replacement": `"go-e2e"`,
						}},
					}},
					"verify": verifyCmd,
				})
				if isErr || !strings.Contains(editTxt, "verify-ok") {
					t.Fatalf("apply_edits failed (isErr=%v): %s", isErr, editTxt)
				}

				checkTxt, isErr, _ := pc.callTool("run_checks", map[string]any{
					"cwd": ws,
					"commands": []map[string]any{{
						"name":    "echo",
						"command": "echo check-pass",
					}},
				})
				if isErr || !strings.Contains(checkTxt, "check-pass") {
					t.Fatalf("run_checks failed (isErr=%v): %s", isErr, checkTxt)
				}

				pc.closeAndAssertZeroStderr()
			})
		}
	})

	t.Run("MCPContext_AllToolsAndUI", func(t *testing.T) {
		tmp := t.TempDir()
		ws := filepath.Join(tmp, "ws")
		_ = os.MkdirAll(ws, 0o755)
		dbPath := filepath.Join(tmp, "context.db")
		env := isolatedEnv(tmp, dbPath, filepath.Join(tmp, "config.json"))
		pc := startMCPBinary(t, bin, env, ws, false, "mcp", "context")

		initRaw, _ := pc.call("initialize", map[string]any{
			"protocolVersion": "2025-03-26",
			"capabilities": map[string]any{
				"extensions": map[string]any{
					"io.modelcontextprotocol/ui": map[string]any{
						"mimeTypes": []string{"text/html;profile=mcp-app"},
					},
				},
			},
			"clientInfo": map[string]any{"name": "e2e", "version": "1.0"},
		})
		if !strings.Contains(string(initRaw), "io.modelcontextprotocol/ui") {
			t.Fatalf("initialize missing SEP-1865 UI extension: %s", string(initRaw))
		}

		listRaw, _ := pc.call("tools/list", map[string]any{})
		if !strings.Contains(string(listRaw), "ctx_execute") || !strings.Contains(string(listRaw), "ctx_doctor") {
			t.Fatalf("tools/list missing context tools: %s", string(listRaw))
		}

		resRaw, _ := pc.call("resources/read", map[string]any{"uri": "ui://agy-dart/diagnostics.html"})
		if !strings.Contains(string(resRaw), buildinfo.Version) {
			t.Fatalf("diagnostics.html missing version %q: %.200s", buildinfo.Version, string(resRaw))
		}

		docTxt, docStruct, isErr, _ := pc.callToolFull("ctx_doctor", map[string]any{})
		if isErr {
			t.Fatalf("ctx_doctor error: %s", docTxt)
		}
		docInner, _ := docStruct["doctor"].(map[string]any)
		gotDB, _ := docInner["dbPath"].(string)
		if !strings.Contains(strings.ToLower(filepath.ToSlash(gotDB)), strings.ToLower(filepath.ToSlash(tmp))) {
			t.Fatalf("ctx_doctor dbPath %q not inside temp dir %q (struct=%v)", gotDB, tmp, docStruct)
		}

		idxTxt, isErr, _ := pc.callTool("ctx_index", map[string]any{
			"source":  "inline-doc",
			"content": "# Architecture\n\nSection one explains the context_pipeline_token_xyz.\n\n# Operations\n\nSection two explains recovery.\n",
		})
		if isErr || !strings.Contains(idxTxt, "Indexed") {
			t.Fatalf("ctx_index failed (isErr=%v): %s", isErr, idxTxt)
		}

		srchTxt, isErr, _ := pc.callTool("ctx_search", map[string]any{
			"queries": []string{"context_pipeline_token_xyz"},
		})
		if isErr || !strings.Contains(srchTxt, "context_pipeline_token_xyz") {
			t.Fatalf("ctx_search failed (isErr=%v): %s", isErr, srchTxt)
		}

		var rows []map[string]any
		for i := 0; i < 120; i++ {
			rows = append(rows, map[string]any{"id": i, "status": 200, "msg": strings.Repeat("a", 120)})
		}
		bigJSON, _ := json.Marshal(rows)
		jsonFile := filepath.Join(ws, "big.json")
		_ = os.WriteFile(jsonFile, bigJSON, 0o644)
		catCmd := fmt.Sprintf("cat %q", jsonFile)
		if runtime.GOOS == "windows" {
			catCmd = fmt.Sprintf(`node -e "process.stdout.write(require('fs').readFileSync(process.argv[1],'utf8'))" %q`, jsonFile)
		}
		execTxt, isErr, _ := pc.callTool("ctx_execute", map[string]any{
			"cwd":      ws,
			"intent":   "crush large json",
			"language": "shell",
			"code":     catCmd,
		})
		if isErr || !strings.HasPrefix(execTxt, `{"executionReceipt":"`) {
			t.Fatalf("ctx_execute expected executionReceipt first (isErr=%v): %.120s", isErr, execTxt)
		}
		var execMap map[string]any
		if err := json.Unmarshal([]byte(execTxt), &execMap); err != nil || execMap["crushedJson"] != true {
			t.Fatalf("ctx_execute expected crushedJson=true: %s", execTxt)
		}

		batchTxt, isErr, _ := pc.callTool("ctx_batch", map[string]any{
			"cwd":      ws,
			"commands": []string{"echo batch-e2e-ok"},
		})
		if isErr || !strings.Contains(batchTxt, "batch-e2e-ok") {
			t.Fatalf("ctx_batch failed (isErr=%v): %s", isErr, batchTxt)
		}

		resmTxt, isErr, _ := pc.callTool("ctx_resume", map[string]any{"sessionId": "e2e-sess"})
		if isErr || resmTxt == "" {
			t.Fatalf("ctx_resume failed (isErr=%v): %s", isErr, resmTxt)
		}

		statsTxt, isErr, _ := pc.callTool("ctx_stats", map[string]any{})
		if isErr || !strings.Contains(statsTxt, "session") {
			t.Fatalf("ctx_stats failed (isErr=%v): %s", isErr, statsTxt)
		}

		purgeTxt, isErr, _ := pc.callTool("ctx_purge", map[string]any{"scope": "session", "sessionId": "e2e-sess"})
		if isErr || purgeTxt == "" {
			t.Fatalf("ctx_purge failed (isErr=%v): %s", isErr, purgeTxt)
		}

		pc.closeAndAssertZeroStderr()
	})

	t.Run("MCPFastAndContext_OverflowSourceIDWithoutConvID", func(t *testing.T) {
		tmp := t.TempDir()
		ws := filepath.Join(tmp, "ws")
		_ = os.MkdirAll(ws, 0o755)
		dbPath := filepath.Join(tmp, "context.db")
		cfgPath := filepath.Join(tmp, "config.json")
		env := isolatedEnv(tmp, dbPath, cfgPath)

		// 1. Run agy-dart mcp fast with NO conversationId/sessionId metadata.
		fastPC := startMCPBinary(t, bin, env, ws, false, "mcp", "fast")
		_, _ = fastPC.call("initialize", map[string]any{
			"protocolVersion": "2025-03-26",
			"capabilities":    map[string]any{},
			"clientInfo":      map[string]any{"name": "e2e", "version": "1.0"},
		})

		var bigCmd string
		if runtime.GOOS == "windows" {
			bigCmd = `1..180 | ForEach-Object { Write-Output "$_ E2E_OVERFLOW_NEEDLE_XYZ" }`
		} else {
			bigCmd = `i=1; while [ "$i" -le 180 ]; do echo "$i E2E_OVERFLOW_NEEDLE_XYZ"; i=$((i+1)); done`
		}
		chkTxt, isErr, wire := fastPC.callTool("run_checks", map[string]any{
			"cwd":      ws,
			"maxChars": 1200,
			"commands": []map[string]any{{"name": "overflow", "command": bigCmd}},
		})
		if isErr || wire > utf8cap.MaxWireBytes {
			t.Fatalf("run_checks overflow failed err=%v wire=%d:\n%s", isErr, wire, chkTxt)
		}
		re := regexp.MustCompile(`ctx_search\(sourceId:\s*"([^"]+)"\)`)
		m := re.FindStringSubmatch(chkTxt)
		if m == nil {
			t.Fatalf("expected archive sourceId footer in run_checks output:\n%s", chkTxt)
		}
		sourceID := m[1]
		fastPC.closeAndAssertZeroStderr()

		// 2. Query agy-dart mcp context with NO conversationId metadata (only cwd).
		ctxPC := startMCPBinary(t, bin, env, ws, false, "mcp", "context")
		_, _ = ctxPC.call("initialize", map[string]any{
			"protocolVersion": "2025-03-26",
			"capabilities":    map[string]any{},
			"clientInfo":      map[string]any{"name": "e2e", "version": "1.0"},
		})

		srchTxt, isErr, _ := ctxPC.callTool("ctx_search", map[string]any{
			"cwd":      ws,
			"sourceId": sourceID,
			"queries":  []string{"E2E_OVERFLOW_NEEDLE_XYZ"},
		})
		if isErr || !strings.Contains(srchTxt, "E2E_OVERFLOW_NEEDLE_XYZ") {
			t.Fatalf("ctx_search(sourceId, queries) without convId failed err=%v:\n%s", isErr, srchTxt)
		}

		ordTxt, isErr, _ := ctxPC.callTool("ctx_search", map[string]any{
			"cwd":      ws,
			"sourceId": sourceID,
			"ord":      0,
		})
		if isErr || !strings.Contains(ordTxt, `"found":true`) || !strings.Contains(ordTxt, "E2E_OVERFLOW_NEEDLE_XYZ") {
			t.Fatalf("ctx_search(sourceId, ord=0) without convId failed err=%v:\n%s", isErr, ordTxt)
		}
		ctxPC.closeAndAssertZeroStderr()
	})

	t.Run("MCPUnified_SandboxTmp_12ToolsFullProfile", func(t *testing.T) {
		tmp := t.TempDir()
		env := isolatedEnv(tmp, filepath.Join(tmp, "unused.db"), filepath.Join(tmp, "config.json"))
		pc := startMCPBinary(t, bin, env, tmp, false, "mcp", "unified", "--sandbox-tmp")

		_, _ = pc.call("initialize", map[string]any{
			"protocolVersion": "2025-03-26",
			"capabilities":    map[string]any{},
			"clientInfo":      map[string]any{"name": "e2e", "version": "1.0"},
		})
		listRaw, _ := pc.call("tools/list", map[string]any{})
		var parsed struct {
			Result struct {
				Tools []struct {
					Name        string          `json:"name"`
					Annotations json.RawMessage `json:"annotations"`
				} `json:"tools"`
			} `json:"result"`
		}
		if err := json.Unmarshal(listRaw, &parsed); err != nil {
			t.Fatalf("unmarshal tools/list: %v", err)
		}
		if len(parsed.Result.Tools) != 12 {
			t.Fatalf("expected 12 tools, got %d", len(parsed.Result.Tools))
		}
		names := make([]string, len(parsed.Result.Tools))
		for i, tl := range parsed.Result.Tools {
			names[i] = tl.Name
			if len(tl.Annotations) == 0 {
				t.Fatalf("unified tool %s missing full-profile annotations", tl.Name)
			}
		}
		if !sort.StringsAreSorted(names) {
			t.Fatalf("unified tools not sorted lexicographically: %v", names)
		}
		pc.closeAndAssertZeroStderr()
	})

	t.Run("MCPFastAndContext_OverflowSourceIDWithoutConvID", func(t *testing.T) {
		tmp := t.TempDir()
		ws := filepath.Join(tmp, "ws")
		_ = os.MkdirAll(ws, 0o755)
		dbPath := filepath.Join(tmp, "context.db")
		cfgPath := filepath.Join(tmp, "config.json")
		env := isolatedEnv(tmp, dbPath, cfgPath)

		// 1. Run agy-dart mcp fast with NO conversationId/sessionId metadata.
		fastPC := startMCPBinary(t, bin, env, ws, false, "mcp", "fast")
		_, _ = fastPC.call("initialize", map[string]any{
			"protocolVersion": "2025-03-26",
			"capabilities":    map[string]any{},
			"clientInfo":      map[string]any{"name": "e2e", "version": "1.0"},
		})

		var bigCmd string
		if runtime.GOOS == "windows" {
			bigCmd = `1..180 | ForEach-Object { Write-Output "$_ E2E_OVERFLOW_NEEDLE_XYZ" }`
		} else {
			bigCmd = `i=1; while [ "$i" -le 180 ]; do echo "$i E2E_OVERFLOW_NEEDLE_XYZ"; i=$((i+1)); done`
		}
		chkTxt, isErr, wire := fastPC.callTool("run_checks", map[string]any{
			"cwd":      ws,
			"maxChars": 1200,
			"commands": []map[string]any{{"name": "overflow", "command": bigCmd}},
		})
		if isErr || wire > utf8cap.MaxWireBytes {
			t.Fatalf("run_checks overflow failed err=%v wire=%d:\n%s", isErr, wire, chkTxt)
		}
		re := regexp.MustCompile(`ctx_search\(sourceId:\s*"([^"]+)"\)`)
		m := re.FindStringSubmatch(chkTxt)
		if m == nil {
			t.Fatalf("expected archive sourceId footer in run_checks output:\n%s", chkTxt)
		}
		sourceID := m[1]
		fastPC.closeAndAssertZeroStderr()

		// 2. Query agy-dart mcp context with NO conversationId metadata (only cwd).
		ctxPC := startMCPBinary(t, bin, env, ws, false, "mcp", "context")
		_, _ = ctxPC.call("initialize", map[string]any{
			"protocolVersion": "2025-03-26",
			"capabilities":    map[string]any{},
			"clientInfo":      map[string]any{"name": "e2e", "version": "1.0"},
		})

		srchTxt, isErr, _ := ctxPC.callTool("ctx_search", map[string]any{
			"cwd":      ws,
			"sourceId": sourceID,
			"queries":  []string{"E2E_OVERFLOW_NEEDLE_XYZ"},
		})
		if isErr || !strings.Contains(srchTxt, "E2E_OVERFLOW_NEEDLE_XYZ") {
			t.Fatalf("ctx_search(sourceId, queries) without convId failed err=%v:\n%s", isErr, srchTxt)
		}

		ordTxt, isErr, _ := ctxPC.callTool("ctx_search", map[string]any{
			"cwd":      ws,
			"sourceId": sourceID,
			"ord":      0,
		})
		if isErr || !strings.Contains(ordTxt, `"found":true`) || !strings.Contains(ordTxt, "E2E_OVERFLOW_NEEDLE_XYZ") {
			t.Fatalf("ctx_search(sourceId, ord=0) without convId failed err=%v:\n%s", isErr, ordTxt)
		}
		ctxPC.closeAndAssertZeroStderr()
	})

	t.Run("AnonymousSearchSavingsFollowHostReceipt", func(t *testing.T) {
		tmp, ws, otherWS := t.TempDir(), t.TempDir(), t.TempDir()
		dbPath := filepath.Join(tmp, "context.db")
		env := isolatedEnv(tmp, dbPath, filepath.Join(tmp, "config.json"), "AGY_DART_DISABLE_STALL_WATCHDOG=1")
		if err := os.WriteFile(filepath.Join(ws, "result.txt"), []byte(strings.Repeat("needle "+strings.Repeat("x", 120)+"\n", 120)), 0600); err != nil {
			t.Fatal(err)
		}
		pc := startMCPBinary(t, bin, env, ws, false, "mcp", "fast")
		args := map[string]any{"cwd": ws, "maxChars": 1200, "queries": []any{map[string]any{"type": "text", "pattern": "needle", "maxResults": 100}}}
		result, failed, _ := pc.callTool("batch_search", args)
		if failed || !strings.Contains(result, "needle") {
			pc.closeAndAssertZeroStderr()
			t.Fatal(result)
		}
		postPayload := func(dir string, payload map[string]any) {
			t.Helper()
			raw, err := json.Marshal(payload)
			if err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(bin, "hook", "post-tool-use")
			cmd.Env, cmd.Dir, cmd.Stdin = env, dir, bytes.NewReader(raw)
			if out, err := cmd.CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != "{}" {
				t.Fatalf("post-tool-use: %s %v", out, err)
			}
		}
		post := func(conv, dir, body string) {
			postPayload(dir, map[string]any{
				"conversationId": conv, "cwd": dir, "result": body,
				"toolCall": map[string]any{"name": "call_mcp_tool", "args": map[string]any{
					"ServerName": "agy-dart_fast", "ToolName": "batch_search", "Arguments": args,
				}},
			})
		}
		// Run PostToolUse BEFORE closing persistent mcp fast (verifies B1 flush synchronization).
		post("unrelated", tmp, result)
		post("unrelated", ws, result+" changed")
		post("owner", ws, result)
		post("unrelated", ws, result)

		// Second call claimed via toolOutput + multi-root workspacePaths while MCP stays alive.
		args2 := map[string]any{"cwd": ws, "maxChars": 1100, "queries": []any{map[string]any{"type": "text", "pattern": "needle", "maxResults": 100}}}
		result2, failed2, _ := pc.callTool("batch_search", args2)
		if failed2 || !strings.Contains(result2, "needle") {
			pc.closeAndAssertZeroStderr()
			t.Fatal(result2)
		}
		postPayload(otherWS, map[string]any{
			"conversationId": "owner-multi", "cwd": otherWS, "workspacePaths": []string{otherWS, ws},
			"toolOutput": result2,
			"toolCall": map[string]any{"name": "call_mcp_tool", "args": map[string]any{
				"ServerName": "agy-dart_fast", "ToolName": "batch_search", "Arguments": args2,
			}},
		})

		// Third call where PostToolUse omits tool output -> claimed via PreInvocation transcript fallback.
		args3 := map[string]any{"cwd": ws, "maxChars": 1000, "queries": []any{map[string]any{"type": "text", "pattern": "needle", "maxResults": 100}}}
		result3, failed3, _ := pc.callTool("batch_search", args3)
		pc.closeAndAssertZeroStderr()
		if failed3 || !strings.Contains(result3, "needle") {
			t.Fatal(result3)
		}
		// Also run anonymous ctx_execute to verify executionReceipt claiming from transcript.
		ctxPC := startMCPBinary(t, bin, env, ws, false, "mcp", "context")
		execRes, execFailed, _ := ctxPC.callTool("ctx_execute", map[string]any{
			"cwd":      ws,
			"language": "node",
			"code":     `console.log("receipt-test " + "y".repeat(4000))`,
		})
		ctxPC.closeAndAssertZeroStderr()
		if execFailed || !strings.Contains(execRes, `"executionReceipt":"`) {
			t.Fatalf("expected anonymous ctx_execute with executionReceipt, got err=%v: %s", execFailed, execRes)
		}

		txPath := filepath.Join(tmp, "tx-claim.jsonl")
		nowISO := time.Now().UTC().Format(time.RFC3339Nano)
		args3JSON, _ := json.Marshal(args3)
		txRows := []map[string]any{
			{
				"step_index": 1, "type": "PLANNER_RESPONSE", "created_at": nowISO,
				"tool_calls": []map[string]any{
					{"id": "tc-fast3", "name": "call_mcp_tool", "args": map[string]any{"ServerName": "agy-dart_fast", "ToolName": "batch_search", "Arguments": string(args3JSON)}},
					{"id": "tc-ctx1", "name": "call_mcp_tool", "args": map[string]any{"ServerName": "agy-dart_context", "ToolName": "ctx_execute", "Arguments": `{"cwd":` + strconv.Quote(ws) + `}`}},
				},
			},
			{"step_index": 2, "type": "GENERIC", "tool_call_id": "tc-fast3", "created_at": nowISO, "content": "Created At: " + nowISO + "\nCompleted At: " + nowISO + "\n" + result3},
			{"step_index": 3, "type": "GENERIC", "tool_call_id": "tc-ctx1", "content": "Created At: " + nowISO + "\n" + execRes},
		}
		var txBuf strings.Builder
		for _, r := range txRows {
			b, _ := json.Marshal(r)
			txBuf.Write(b)
			txBuf.WriteByte('\n')
		}
		if err := os.WriteFile(txPath, []byte(txBuf.String()), 0600); err != nil {
			t.Fatal(err)
		}
		preRaw, _ := json.Marshal(map[string]any{
			"conversationId": "owner-tx", "cwd": ws, "transcriptPath": txPath,
		})
		preCmd := exec.Command(bin, "hook", "pre-invocation")
		preCmd.Env, preCmd.Dir, preCmd.Stdin = env, ws, bytes.NewReader(preRaw)
		if out, err := preCmd.CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != "{}" {
			t.Fatalf("pre-invocation: %s %v", out, err)
		}

		db, err := store.Open(pathutil.Abs(dbPath), store.MustExist, store.ServerProfile)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		for _, tc := range []struct {
			id       identity.SessionID
			calls    int64
			returned int64
		}{
			{"unrelated", 0, 0},
			{"owner", 1, int64(len(result))},
			{"owner-multi", 1, int64(len(result2))},
			{"owner-tx", 2, -1},
			{"all", 4, -1},
		} {
			s, err := db.Stats(tc.id, 0)
			if err != nil {
				t.Fatal(err)
			}
			if s.Calls != tc.calls {
				t.Fatalf("stats calls for %s = %d, want %d (full=%+v)", tc.id, s.Calls, tc.calls, s)
			}
			if tc.returned >= 0 && s.TotalReturnedBytes != tc.returned {
				t.Fatalf("stats returned bytes for %s = %d, want %d (full=%+v)", tc.id, s.TotalReturnedBytes, tc.returned, s)
			}
			if tc.calls > 0 && s.SavingsPercent <= 0 {
				t.Fatalf("expected positive savings for %s: %+v", tc.id, s)
			}
		}
	})

	t.Run("LifecycleHooks_All5_FastPath_Guards", func(t *testing.T) {
		tmp := t.TempDir()
		dbPath := filepath.Join(tmp, "context.db")
		fastPathEnv := isolatedEnv(tmp, dbPath, filepath.Join(tmp, "config.json"),
			"AGY_DART_SENSITIVE_FILE_GUARD=off",
			"AGY_DART_IDLE_WAKEUP_GUARD=off",
			"AGY_DART_DISABLE_CACHE_WATCH=1",
			"AGY_DART_DISABLE_STALL_WATCHDOG=1",
			"AGY_DART_DISABLE_TTL_DESKTOP_NOTIFY=1",
			"AGY_DART_DISABLE_TTL_KEEPALIVE=1",
			"AGY_DART_DISABLE_QUOTA_WATCH=1",
			"AGY_DART_DISABLE_POST_COMPACT_AUTO_INJECT=1",
		)
		env := isolatedEnv(tmp, dbPath, filepath.Join(tmp, "config.json"),
			"AGY_DART_SENSITIVE_FILE_GUARD=deny",
			"AGY_DART_READ_DEDUP=1",
			"AGY_DART_READ_DEDUP_MIN_BYTES=10",
			"AGY_DART_CLI_FILTER=1",
			"AGY_DART_DISABLE_STALL_WATCHDOG=1",
		)

		runHookWithEnv := func(runEnv []string, ev string, payload any) map[string]any {
			t.Helper()
			b, _ := json.Marshal(payload)
			cmd := exec.Command(bin, "hook", ev)
			cmd.Dir = tmp
			cmd.Env = runEnv
			cmd.Stdin = bytes.NewReader(b)
			var out, errBuf bytes.Buffer
			cmd.Stdout = &out
			cmd.Stderr = &errBuf
			if err := cmd.Run(); err != nil {
				t.Fatalf("hook %s failed: %v (stderr=%q)", ev, err, errBuf.String())
			}
			if errBuf.Len() != 0 {
				t.Fatalf("hook %s non-empty stderr: %q", ev, errBuf.String())
			}
			var m map[string]any
			if err := json.Unmarshal(bytes.TrimSpace(out.Bytes()), &m); err != nil {
				t.Fatalf("hook %s invalid JSON %q: %v", ev, out.String(), err)
			}
			return m
		}
		runHook := func(ev string, payload any) map[string]any {
			return runHookWithEnv(env, ev, payload)
		}

		agentsFile := filepath.Join(tmp, "AGENTS.md")
		_ = os.WriteFile(agentsFile, []byte("# Agents\n"), 0o644)
		stopM := runHookWithEnv(fastPathEnv, "stop", map[string]any{"conversationId": "c-fast"})
		if stopM["decision"] != "allow" {
			t.Fatalf("stop expected allow, got %v", stopM)
		}
		benignM := runHookWithEnv(fastPathEnv, "pre-tool-use", map[string]any{
			"conversationId": "c-fast",
			"cwd":            tmp,
			"toolCall":       map[string]any{"name": "read_file", "args": map[string]any{"Path": agentsFile}},
		})
		if benignM["decision"] != "allow" {
			t.Fatalf("benign pre-tool-use expected allow, got %v", benignM)
		}
		if _, err := os.Stat(dbPath); !os.IsNotExist(err) {
			t.Fatalf("0-SQLite fast path violated: %s was created", dbPath)
		}

		envFile := filepath.Join(tmp, ".env")
		_ = os.WriteFile(envFile, []byte("SECRET=1\n"), 0o600)
		sensM := runHook("pre-tool-use", map[string]any{
			"conversationId": "c-sens",
			"cwd":            tmp,
			"toolCall":       map[string]any{"name": "read_file", "args": map[string]any{"Path": envFile}},
		})
		if sensM["decision"] != "deny" {
			t.Fatalf("expected deny on .env, got %v", sensM)
		}

		srcFile := filepath.Join(tmp, "main.go")
		_ = os.WriteFile(srcFile, []byte("package main\n\nfunc main() {\n\tprintln(\"hello world\")\n}\n"), 0o644)
		readPayload := map[string]any{
			"conversationId": "c-dedup",
			"cwd":            tmp,
			"toolCall":       map[string]any{"name": "read_file", "args": map[string]any{"Path": srcFile}},
		}
		if m := runHook("pre-tool-use", readPayload); m["decision"] != "allow" {
			t.Fatalf("1st read expected allow, got %v", m)
		}
		if m := runHook("pre-tool-use", readPayload); m["decision"] != "deny" {
			t.Fatalf("2nd read expected deny (dedup), got %v", m)
		}

		cliM := runHook("pre-tool-use", map[string]any{
			"conversationId": "c-cli",
			"cwd":            tmp,
			"toolCall": map[string]any{
				"name": "run_command",
				"args": map[string]any{"CommandLine": "git status"},
			},
		})
		overwrite, _ := cliM["overwrite"].(map[string]any)
		if cliM["decision"] != "allow" || !strings.Contains(fmt.Sprint(overwrite["CommandLine"]), "cli-filter") {
			t.Fatalf("expected cli-filter rewrite overwrite, got %v", cliM)
		}

		_ = runHook("session-start", map[string]any{"conversationId": "c-life", "cwd": tmp})
		_ = runHook("post-tool-use", map[string]any{
			"conversationId": "c-life",
			"cwd":            tmp,
			"toolCall":       map[string]any{"name": "read_file", "args": map[string]any{"Path": srcFile}},
		})
		_ = runHook("pre-invocation", map[string]any{"conversationId": "c-life", "cwd": tmp})
	})

	t.Run("CLIFilter_MissingB64_And_Exec", func(t *testing.T) {
		tmp := t.TempDir()
		env := isolatedEnv(tmp, filepath.Join(tmp, "context.db"), filepath.Join(tmp, "config.json"))

		missing := exec.Command(bin, "cli-filter")
		missing.Dir = tmp
		missing.Env = env
		var out, errBuf bytes.Buffer
		missing.Stdout = &out
		missing.Stderr = &errBuf
		err := missing.Run()
		if err == nil || missing.ProcessState.ExitCode() != 2 || errBuf.Len() == 0 {
			t.Fatalf("expected exit 2 + non-empty stderr on missing --b64, got err=%v code=%d stderr=%q", err, missing.ProcessState.ExitCode(), errBuf.String())
		}

		payload := "b:" + base64.RawURLEncoding.EncodeToString([]byte("echo e2e-cli-ok"))
		okCmd := exec.Command(bin, "cli-filter", "--rule", "generic", "--b64", payload)
		okCmd.Dir = tmp
		okCmd.Env = env
		out.Reset()
		errBuf.Reset()
		okCmd.Stdout = &out
		okCmd.Stderr = &errBuf
		if err := okCmd.Run(); err != nil {
			t.Fatalf("cli-filter echo failed: %v (stderr=%q)", err, errBuf.String())
		}
		if !strings.Contains(out.String(), "e2e-cli-ok") {
			t.Fatalf("expected e2e-cli-ok in stdout, got %q", out.String())
		}
		if len(out.Bytes()) > utf8cap.MaxWireBytes {
			t.Fatalf("cli-filter stdout exceeded %d bytes", utf8cap.MaxWireBytes)
		}
	})

	t.Run("Sidecar_StandaloneHTTP", func(t *testing.T) {
		tmp := t.TempDir()
		env := isolatedEnv(tmp, filepath.Join(tmp, "context.db"), filepath.Join(tmp, "config.json"),
			"PORT=0",
			"AGY_DART_DISABLE_LIVENESS_GUARD=1",
		)
		cmd := exec.Command(bin, "sidecar")
		cmd.Dir = tmp
		cmd.Env = env
		urlRe := regexp.MustCompile(`http://127\.0\.0\.1:\d+`)
		outW := newLineMatchWriter(urlRe, 0, "")
		cmd.Stdout = outW
		var errBuf syncBuffer
		cmd.Stderr = &errBuf
		if err := cmd.Start(); err != nil {
			t.Fatalf("start sidecar: %v", err)
		}
		waitDone := make(chan error, 1)
		go func() {
			err := cmd.Wait()
			outW.Flush()
			waitDone <- err
		}()
		waited := false
		t.Cleanup(func() {
			if waited {
				return
			}
			if cmd.Process != nil {
				_ = cmd.Process.Kill()
			}
			<-waitDone
		})

		var baseURL string
		select {
		case baseURL = <-outW.ch:
		case <-time.After(10 * time.Second):
			t.Fatalf("timed out waiting for sidecar listen URL (stderr=%q)", errBuf.String())
		}
		if baseURL == "" {
			t.Fatalf("sidecar exited without printing listen URL (stderr=%q)", errBuf.String())
		}

		client := &http.Client{Timeout: 5 * time.Second}
		defer client.CloseIdleConnections()
		resp, err := client.Get(baseURL + "/")
		if err != nil {
			t.Fatalf("GET /: %v", err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Fatalf("GET / status = %d", resp.StatusCode)
		}
		htmlStr := string(body)
		wantVerMeta := `<meta name="agy-dart-version" content="v` + strings.TrimPrefix(buildinfo.Version, "v") + `">`
		if !strings.Contains(htmlStr, wantVerMeta) {
			t.Fatalf("GET / missing version meta %q", wantVerMeta)
		}
		inlineAttrRe := regexp.MustCompile(`(?i)\bon[a-z]+\s*=`)
		if inlineAttrRe.MatchString(htmlStr) {
			t.Fatalf("GET / contains prohibited inline on*= attribute")
		}
		csp := resp.Header.Get("Content-Security-Policy")
		if csp == "" || !strings.Contains(csp, "script-src 'self'") || strings.Contains(csp, "'unsafe-inline'") {
			t.Fatalf("GET / CSP must enforce strict script-src/style-src without 'unsafe-inline', got %q", csp)
		}
		tokRe := regexp.MustCompile(`<meta[^>]+name=["']agy-dart-token["'][^>]+content=["']([^"']+)["']`)
		m := tokRe.FindStringSubmatch(htmlStr)
		if len(m) < 2 {
			t.Fatalf("GET / missing CSRF <meta name=\"agy-dart-token\">")
		}
		csrfToken := m[1]

		reqNoTok, _ := http.NewRequest("POST", baseURL+"/api/stats", strings.NewReader("{}"))
		if r, err := client.Do(reqNoTok); err != nil || r.StatusCode != 403 {
			t.Fatalf("missing token POST /api/stats: err=%v status=%v", err, r)
		} else {
			_, _ = io.Copy(io.Discard, r.Body)
			_ = r.Body.Close()
		}

		reqGetPurge, _ := http.NewRequest("GET", baseURL+"/api/purge", nil)
		reqGetPurge.Header.Set("X-Agy-Dart-Token", csrfToken)
		if r, err := client.Do(reqGetPurge); err != nil || r.StatusCode != 405 {
			t.Fatalf("GET /api/purge: err=%v status=%v", err, r)
		} else {
			_, _ = io.Copy(io.Discard, r.Body)
			_ = r.Body.Close()
		}

		reqOK, _ := http.NewRequest("POST", baseURL+"/api/stats", strings.NewReader("{}"))
		reqOK.Header.Set("X-Agy-Dart-Token", csrfToken)
		reqOK.Header.Set("Content-Type", "application/json")
		if r, err := client.Do(reqOK); err != nil || r.StatusCode != 200 {
			t.Fatalf("authenticated POST /api/stats: err=%v status=%v", err, r)
		} else {
			_, _ = io.Copy(io.Discard, r.Body)
			_ = r.Body.Close()
		}
		client.CloseIdleConnections()

		if runtime.GOOS == "windows" {
			_ = cmd.Process.Kill()
			<-waitDone
			waited = true
		} else {
			_ = cmd.Process.Signal(os.Interrupt)
			select {
			case err := <-waitDone:
				waited = true
				if err != nil {
					t.Fatalf("sidecar clean shutdown error: %v (stderr=%q)", err, errBuf.String())
				}
			case <-time.After(15 * time.Second):
				t.Fatalf("sidecar did not shut down cleanly within 15s (stderr=%q)", errBuf.String())
			}
		}
	})

	t.Run("Installer_AgyLifecycle_Doctor_Mode_ToolLoading_Uninstall", func(t *testing.T) {
		tmp := t.TempDir()
		env := isolatedEnv(tmp, filepath.Join(tmp, "context.db"), filepath.Join(tmp, "config.json"))

		runInst := func(args ...string) string {
			t.Helper()
			c := exec.Command(bin, args...)
			c.Dir = tmp
			c.Env = env
			out, err := c.CombinedOutput()
			if err != nil {
				t.Fatalf("agy-dart %v failed: %v\n%s", args, err, string(out))
			}
			return string(out)
		}

		runInst("install", "--target", "agy", "--json")

		pluginRoot := filepath.Join(tmp, ".gemini", "config", "plugins", "agy-dart")
		hooksPath := filepath.Join(pluginRoot, "hooks.json")
		hooksBytes, err := os.ReadFile(hooksPath)
		if err != nil {
			t.Fatalf("read hooks.json: %v", err)
		}
		if !strings.Contains(string(hooksBytes), "agy-dart-lifecycle") {
			t.Fatalf("hooks.json missing agy-dart-lifecycle: %s", string(hooksBytes))
		}

		mcpPath := filepath.Join(pluginRoot, "mcp_config.json")
		mcpBytes, err := os.ReadFile(mcpPath)
		if err != nil {
			t.Fatalf("read mcp_config.json: %v", err)
		}
		if !strings.Contains(string(mcpBytes), `"fast"`) || !strings.Contains(string(mcpBytes), `"context"`) {
			t.Fatalf("mcp_config.json missing fast/context servers: %s", string(mcpBytes))
		}

		sidecarPath := filepath.Join(pluginRoot, "sidecars", "dashboard", "sidecar.json")
		sidecarBytes, err := os.ReadFile(sidecarPath)
		if err != nil {
			t.Fatalf("read sidecar.json: %v", err)
		}
		if !strings.Contains(string(sidecarBytes), "AUX_PANE") {
			t.Fatalf("sidecar.json missing AUX_PANE: %s", string(sidecarBytes))
		}

		docOut := runInst("doctor", "--json")
		if !strings.Contains(docOut, `"ok": true`) {
			t.Fatalf("doctor not ok: %s", docOut)
		}

		runInst("mode", "strict-8k", "--json")
		runInst("tool-loading", "lazy", "--json")
		runInst("uninstall", "--target", "agy", "--json")
	})

	t.Run("Outline_FileAndMapJSON", func(t *testing.T) {
		tmp := t.TempDir()
		env := isolatedEnv(tmp, filepath.Join(tmp, "context.db"), filepath.Join(tmp, "config.json"))
		goFile := filepath.Join(tmp, "sample.go")
		_ = os.WriteFile(goFile, []byte("package sample\n\nfunc Alpha() int { return 1 }\n"), 0o644)

		c1 := exec.Command(bin, "outline", goFile)
		c1.Dir = tmp
		c1.Env = env
		out1, err := c1.CombinedOutput()
		if err != nil || !strings.Contains(string(out1), "Alpha") {
			t.Fatalf("outline file failed: err=%v out=%s", err, string(out1))
		}

		c2 := exec.Command(bin, "outline", "--map", "--json", tmp)
		c2.Dir = tmp
		c2.Env = env
		out2, err := c2.CombinedOutput()
		if err != nil {
			t.Fatalf("outline --map --json failed: %v\n%s", err, string(out2))
		}
		var tree map[string]any
		if err := json.Unmarshal(out2, &tree); err != nil {
			t.Fatalf("outline --map --json invalid JSON: %v\n%s", err, string(out2))
		}
	})

	t.Run("Benchmark_ColdStart_10RunMedian", func(t *testing.T) {
		measure10 := func(label string, dbExists bool) {
			tmp := t.TempDir()
			dbPath := filepath.Join(tmp, "context.db")
			if dbExists {
				env := isolatedEnv(tmp, dbPath, filepath.Join(tmp, "config.json"), "AGY_DART_SENSITIVE_FILE_GUARD=deny")
				c := exec.Command(bin, "hook", "pre-tool-use")
				c.Dir = tmp
				c.Env = env
				c.Stdin = strings.NewReader(`{"conversationId":"bench","cwd":` + strconv.Quote(tmp) + `,"toolCall":{"name":"read_file","args":{"Path":` + strconv.Quote(filepath.Join(tmp, ".env")) + `}}}`)
				_ = c.Run()
			}
			env := isolatedEnv(tmp, dbPath, filepath.Join(tmp, "config.json"))
			durs := make([]time.Duration, 10)
			for i := 0; i < 10; i++ {
				start := time.Now()
				c := exec.Command(bin, "hook", "stop")
				c.Dir = tmp
				c.Env = env
				c.Stdin = strings.NewReader(`{"conversationId":"bench"}`)
				if err := c.Run(); err != nil {
					t.Fatalf("%s run %d failed: %v", label, i, err)
				}
				durs[i] = time.Since(start)
			}
			sort.Slice(durs, func(i, j int) bool { return durs[i] < durs[j] })
			median := (durs[4] + durs[5]) / 2
			t.Logf("%s 10-run median cold startup: %v (min=%v max=%v)", label, median, durs[0], durs[9])
		}
		measure10("hook stop (0-SQLite fast path)", false)
		measure10("hook stop (with existing DB)", true)
	})
}

func TestE2ECtxStatsAppMatchesSidecarPreSpawnEvents(t *testing.T) {
	bin, _ := buildE2EBinary(t)
	tmp := t.TempDir()
	dbPath := filepath.Join(tmp, "context.db")
	cfgPath := filepath.Join(tmp, "config.json")
	if err := os.WriteFile(cfgPath, []byte(`{}`), 0o644); err != nil {
		t.Fatal(err)
	}
	env := isolatedEnv(tmp, dbPath, cfgPath,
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
		t.Fatalf("start sidecar: %v", err)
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
		t.Fatalf("timed out waiting for sidecar (stderr=%q)", errBuf.String())
	}

	db, err := store.Open(pathutil.Abs(dbPath), store.MustExist, store.ServerProfile)
	if err != nil {
		t.Fatalf("open sidecar db: %v", err)
	}
	time.Sleep(50 * time.Millisecond)
	if _, err := db.RecordEvent(store.Event{
		SessionID:     identity.SessionID("pre-spawn-sess"),
		Kind:          "cli_filter",
		Tool:          "run_command",
		OK:            true,
		Bytes:         4000,
		SandboxBytes:  4000,
		ReturnedBytes: 500,
	}); err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	_ = db.Close()
	time.Sleep(50 * time.Millisecond)

	req, err := http.NewRequest(http.MethodPost, baseURL+"/api/stats", bytes.NewReader([]byte(`{"scope":"app"}`)))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Sidecar-Token", "test-ui-tok")
	client := &http.Client{Timeout: 5 * time.Second}
	defer client.CloseIdleConnections()
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("POST /api/stats: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("POST /api/stats status %d: %s", resp.StatusCode, string(body))
	}
	var scResp struct {
		Stats struct {
			Calls        int64 `json:"calls"`
			KeptOutBytes int64 `json:"keptOutBytes"`
		} `json:"stats"`
	}
	if err := json.Unmarshal(body, &scResp); err != nil {
		t.Fatalf("decode sidecar stats: %v", err)
	}
	if scResp.Stats.Calls != 1 || scResp.Stats.KeptOutBytes != 3500 {
		t.Fatalf("sidecar /api/stats(app) = %+v, want calls=1 keptOutBytes=3500", scResp.Stats)
	}

	mcpProc := startMCPBinary(t, bin, env, tmp, false, "mcp", "context")
	defer mcpProc.closeAndAssertZeroStderr()
	mcpProc.call("initialize", map[string]any{
		"protocolVersion": "2025-03-26",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "e2e", "version": "1.0"},
	})
	txt, _, isErr, _ := mcpProc.callToolFull("ctx_stats", map[string]any{"cwd": tmp, "sessionId": "app"})
	if isErr {
		t.Fatalf("ctx_stats(app) error: %s", txt)
	}
	var mcpResp struct {
		Stats struct {
			Calls        int64 `json:"calls"`
			KeptOutBytes int64 `json:"keptOutBytes"`
		} `json:"stats"`
	}
	if err := json.Unmarshal([]byte(txt), &mcpResp); err != nil {
		t.Fatalf("decode ctx_stats: %v (txt=%s)", err, txt)
	}
	if mcpResp.Stats.Calls != scResp.Stats.Calls || mcpResp.Stats.KeptOutBytes != scResp.Stats.KeptOutBytes {
		t.Fatalf("ctx_stats(app)=%+v does not match sidecar /api/stats(app)=%+v", mcpResp.Stats, scResp.Stats)
	}
}

func buildE2EBinary(t *testing.T) (bin string, repoRoot string) {
	t.Helper()
	binDir := t.TempDir()
	bin = filepath.Join(binDir, binaryName())
	var err error
	repoRoot, err = filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("abs repo root: %v", err)
	}
	buildCmd := exec.Command("go", "build", "-ldflags=-s -w", "-o", bin, "./cmd/agy-dart")
	buildCmd.Dir = repoRoot
	buildCmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("go build failed: %v\n%s", err, string(out))
	}
	return bin, repoRoot
}
