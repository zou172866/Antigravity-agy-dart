package main

import (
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

	"agy-dart/internal/buildinfo"
	"agy-dart/internal/utf8cap"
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
		outR, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatalf("stdout pipe: %v", err)
		}
		var errBuf syncBuffer
		cmd.Stderr = &errBuf
		if err := cmd.Start(); err != nil {
			t.Fatalf("start sidecar: %v", err)
		}
		t.Cleanup(func() {
			if cmd.Process != nil {
				_ = cmd.Process.Kill()
			}
			_ = cmd.Wait()
		})

		sc := bufio.NewScanner(outR)
		urlRe := regexp.MustCompile(`http://127\.0\.0\.1:\d+`)
		var baseURL string
		doneScan := make(chan string, 1)
		go func() {
			for sc.Scan() {
				if m := urlRe.FindString(sc.Text()); m != "" {
					doneScan <- m
					return
				}
			}
			close(doneScan)
		}()
		select {
		case baseURL = <-doneScan:
		case <-time.After(10 * time.Second):
			t.Fatalf("timed out waiting for sidecar listen URL (stderr=%q)", errBuf.String())
		}
		if baseURL == "" {
			t.Fatalf("sidecar exited without printing listen URL (stderr=%q)", errBuf.String())
		}

		client := &http.Client{Timeout: 5 * time.Second}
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
			_ = r.Body.Close()
		}

		reqGetPurge, _ := http.NewRequest("GET", baseURL+"/api/purge", nil)
		reqGetPurge.Header.Set("X-Agy-Dart-Token", csrfToken)
		if r, err := client.Do(reqGetPurge); err != nil || r.StatusCode != 405 {
			t.Fatalf("GET /api/purge: err=%v status=%v", err, r)
		} else {
			_ = r.Body.Close()
		}

		reqOK, _ := http.NewRequest("POST", baseURL+"/api/stats", strings.NewReader("{}"))
		reqOK.Header.Set("X-Agy-Dart-Token", csrfToken)
		reqOK.Header.Set("Content-Type", "application/json")
		if r, err := client.Do(reqOK); err != nil || r.StatusCode != 200 {
			t.Fatalf("authenticated POST /api/stats: err=%v status=%v", err, r)
		} else {
			_ = r.Body.Close()
		}

		if runtime.GOOS == "windows" {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		} else {
			_ = cmd.Process.Signal(os.Interrupt)
			waitCh := make(chan error, 1)
			go func() { waitCh <- cmd.Wait() }()
			select {
			case err := <-waitCh:
				if err != nil {
					t.Fatalf("sidecar clean shutdown error: %v", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatalf("sidecar did not shut down cleanly")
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
	outR, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("stdout pipe: %v", err)
	}
	var errBuf syncBuffer
	cmd.Stderr = &errBuf
	if err := cmd.Start(); err != nil {
		t.Fatalf("start sidecar app mode: %v", err)
	}
	t.Cleanup(func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
	})

	sc := bufio.NewScanner(outR)
	listenRE := regexp.MustCompile(`\[sidecar\] listening on (127\.0\.0\.1:\d+)`)
	doneScan := make(chan string, 1)
	go func() {
		for sc.Scan() {
			if m := listenRE.FindStringSubmatch(sc.Text()); len(m) >= 2 {
				doneScan <- "http://" + m[1]
				return
			}
		}
		close(doneScan)
	}()

	var baseURL string
	select {
	case baseURL = <-doneScan:
	case <-time.After(10 * time.Second):
		t.Fatalf("timed out waiting for [sidecar] listening on 127.0.0.1:<port> (stderr=%q)", errBuf.String())
	}
	if baseURL == "" {
		t.Fatalf("sidecar exited without printing listen line (stderr=%q)", errBuf.String())
	}

	client := &http.Client{Timeout: 5 * time.Second}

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
	bigPayload := bytes.Repeat([]byte("log entry line 1234567890\n"), 1400) // >32KB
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
		// Judge v2 N1: 6 compound/nested shell dump deny cases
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
		// Direct dump & wildcard deny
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
		// Bounded head allow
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
		// AGENTS.md allow
		{
			name:     "read_AGENTS_md_allow",
			wantDec:  "allow",
			toolName: "read_file",
			args:     map[string]any{"Path": agentsFile},
		},
		// Sensitive .env deny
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
