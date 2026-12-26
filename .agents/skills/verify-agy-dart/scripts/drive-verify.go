package main

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"
)

const (
	wireBudgetBytes = 8800
	rpcTimeout      = 15 * time.Second
)

type options struct {
	evidenceDir string
	workspace   string
	prefix      string
}

func parseFlags() (options, error) {
	var opts options
	flag.StringVar(&opts.evidenceDir, "evidence-dir", "", "directory to write JSON evidence files (required)")
	flag.StringVar(&opts.workspace, "workspace", "", "agy-dart repository root (defaults to repo containing this script)")
	flag.StringVar(&opts.prefix, "prefix", "verify", "filename prefix for saved evidence files")
	flag.Parse()

	if strings.TrimSpace(opts.evidenceDir) == "" {
		return opts, errors.New("missing required --evidence-dir <dir> argument")
	}
	absEvidence, err := filepath.Abs(opts.evidenceDir)
	if err != nil {
		return opts, fmt.Errorf("resolve --evidence-dir: %w", err)
	}
	opts.evidenceDir = absEvidence

	if strings.TrimSpace(opts.workspace) == "" {
		wd, err := os.Getwd()
		if err != nil {
			return opts, fmt.Errorf("getwd: %w", err)
		}
		opts.workspace = wd
	}
	absWS, err := filepath.Abs(opts.workspace)
	if err != nil {
		return opts, fmt.Errorf("resolve --workspace: %w", err)
	}
	opts.workspace = absWS

	opts.prefix = sanitizePrefix(opts.prefix)
	return opts, nil
}

func sanitizePrefix(s string) string {
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '_' || r == '-' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return "verify"
	}
	return b.String()
}

func binaryName() string {
	if runtime.GOOS == "windows" {
		return "agy-dart.exe"
	}
	return "agy-dart"
}

func isolatedEnv(homeDir, dbPath, cfgPath string, extra ...string) []string {
	exactSkip := map[string]bool{
		"HOME":        true,
		"USERPROFILE": true,
		"HOMEDRIVE":   true,
		"HOMEPATH":    true,
		"PORT":        true,
	}
	prefixSkip := []string{
		"ANTIGRAVITY_",
		"AGY_DART_",
		"SIDECAR_",
	}
	var out []string
	for _, kv := range os.Environ() {
		k, _, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		upper := strings.ToUpper(k)
		if exactSkip[upper] {
			continue
		}
		skip := false
		for _, p := range prefixSkip {
			if strings.HasPrefix(upper, p) {
				skip = true
				break
			}
		}
		if skip {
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

func assert(cond bool, msg string) error {
	if !cond {
		return fmt.Errorf("assertion failed: %s", msg)
	}
	return nil
}

func normalizePathForCompare(p string) string {
	abs, err := filepath.Abs(p)
	if err == nil {
		p = abs
	}
	if real, err := filepath.EvalSymlinks(p); err == nil {
		p = real
	}
	p = filepath.ToSlash(p)
	if runtime.GOOS == "windows" {
		return strings.ToLower(p)
	}
	return p
}

func pathInsideDir(target, dir string) bool {
	nt := normalizePathForCompare(target)
	nd := strings.TrimSuffix(normalizePathForCompare(dir), "/")
	return nt == nd || strings.HasPrefix(nt, nd+"/")
}

func buildBinary(workspace, tmpDir string) (string, error) {
	binPath := filepath.Join(tmpDir, binaryName())
	cmd := exec.Command("go", "build", "-ldflags=-s -w", "-o", binPath, "./cmd/agy-dart")
	cmd.Dir = workspace
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("go build ./cmd/agy-dart failed: %w\n%s", err, string(out))
	}
	return binPath, nil
}

type wireRecord struct {
	ID        any     `json:"id"`
	Method    string  `json:"method,omitempty"`
	WireBytes int     `json:"wireBytes"`
	ElapsedMs float64 `json:"elapsedMs,omitempty"`
}

type mcpClient struct {
	name        string
	cmd         *exec.Cmd
	inW         io.WriteCloser
	outScanner  *bufio.Scanner
	stderrBuf   bytes.Buffer
	nextID      int
	wireRecords []wireRecord
}

func startMCP(name, binPath string, env []string, dir string, args ...string) (*mcpClient, error) {
	cmd := exec.Command(binPath, args...)
	cmd.Dir = dir
	cmd.Env = env
	inW, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("%s stdin pipe: %w", name, err)
	}
	outR, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("%s stdout pipe: %w", name, err)
	}
	c := &mcpClient{
		name: name,
		cmd:  cmd,
		inW:  inW,
	}
	cmd.Stderr = &c.stderrBuf
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("%s start: %w", name, err)
	}
	sc := bufio.NewScanner(outR)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	c.outScanner = sc
	return c, nil
}

func (c *mcpClient) notify(method string, params any) error {
	payload := map[string]any{
		"jsonrpc": "2.0",
		"method":  method,
		"params":  params,
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	_, err = c.inW.Write(append(b, '\n'))
	return err
}

func (c *mcpClient) request(method string, params any) (json.RawMessage, int, float64, error) {
	c.nextID++
	id := c.nextID
	payload := map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  method,
		"params":  params,
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return nil, 0, 0, err
	}
	t0 := time.Now()
	if _, err := c.inW.Write(append(b, '\n')); err != nil {
		return nil, 0, 0, err
	}

	type readRes struct {
		line []byte
		err  error
	}
	for {
		ch := make(chan readRes, 1)
		go func() {
			if c.outScanner.Scan() {
				cp := append([]byte(nil), c.outScanner.Bytes()...)
				ch <- readRes{line: cp}
			} else {
				err := c.outScanner.Err()
				if err == nil {
					err = io.EOF
				}
				ch <- readRes{err: err}
			}
		}()

		var res readRes
		select {
		case res = <-ch:
		case <-time.After(rpcTimeout):
			return nil, 0, 0, fmt.Errorf("%s: timeout waiting for %s (id=%d)", c.name, method, id)
		}
		if res.err != nil {
			return nil, 0, 0, fmt.Errorf("%s: read response for %s: %w", c.name, method, res.err)
		}
		trimmed := bytes.TrimSpace(res.line)
		if len(trimmed) == 0 {
			continue
		}
		wireBytes := len(trimmed)
		if method != "resources/read" {
			if err := assert(wireBytes <= wireBudgetBytes, fmt.Sprintf("%s %s wireBytes %d exceeded %d", c.name, method, wireBytes, wireBudgetBytes)); err != nil {
				return nil, wireBytes, 0, err
			}
		}

		var peek struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		if json.Unmarshal(trimmed, &peek) == nil && peek.Method == "roots/list" {
			reply, _ := json.Marshal(map[string]any{
				"jsonrpc": "2.0",
				"id":      peek.ID,
				"result":  map[string]any{"roots": []any{}},
			})
			if _, err := c.inW.Write(append(reply, '\n')); err != nil {
				return nil, wireBytes, 0, err
			}
			continue
		}

		elapsedMs := float64(time.Since(t0).Microseconds()) / 1000.0
		c.wireRecords = append(c.wireRecords, wireRecord{
			ID:        id,
			Method:    method,
			WireBytes: wireBytes,
			ElapsedMs: elapsedMs,
		})
		return trimmed, wireBytes, elapsedMs, nil
	}
}

func (c *mcpClient) callTool(name string, args any) (string, map[string]any, bool, int, float64, error) {
	raw, wireBytes, elapsedMs, err := c.request("tools/call", map[string]any{
		"name":      name,
		"arguments": args,
	})
	if err != nil {
		return "", nil, false, wireBytes, elapsedMs, err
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
		return "", nil, false, wireBytes, elapsedMs, fmt.Errorf("%s %s unmarshal: %w", c.name, name, err)
	}
	if resp.Error != nil {
		return "", nil, false, wireBytes, elapsedMs, fmt.Errorf("%s %s JSON-RPC error %d: %s", c.name, name, resp.Error.Code, resp.Error.Message)
	}
	var text string
	if len(resp.Result.Content) > 0 {
		text = resp.Result.Content[0].Text
	}
	return text, resp.Result.StructuredContent, resp.Result.IsError, wireBytes, elapsedMs, nil
}

func (c *mcpClient) closeAndCheck() (int, string, int, error) {
	_ = c.inW.Close()
	waitCh := make(chan error, 1)
	go func() { waitCh <- c.cmd.Wait() }()
	select {
	case err := <-waitCh:
		if err != nil {
			return c.stderrBuf.Len(), c.stderrBuf.String(), 0, fmt.Errorf("%s exited with error: %w", c.name, err)
		}
	case <-time.After(3 * time.Second):
		if c.cmd.Process != nil {
			_ = c.cmd.Process.Kill()
		}
		<-waitCh
	}
	maxWire := 0
	for _, r := range c.wireRecords {
		if r.WireBytes > maxWire {
			maxWire = r.WireBytes
		}
	}
	stderrLen := c.stderrBuf.Len()
	stderrStr := c.stderrBuf.String()
	if err := assert(stderrLen == 0, fmt.Sprintf("%s stderr non-zero (%d B): %s", c.name, stderrLen, stderrStr)); err != nil {
		return stderrLen, stderrStr, maxWire, err
	}
	return stderrLen, stderrStr, maxWire, nil
}

func verifyVersion(binPath string, env []string, dir string) (map[string]any, error) {
	cmd := exec.Command(binPath, "version")
	cmd.Dir = dir
	cmd.Env = env
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("version failed: %w (stderr=%q)", err, errBuf.String())
	}
	if err := assert(errBuf.Len() == 0, fmt.Sprintf("version stderr non-zero (%d B): %q", errBuf.Len(), errBuf.String())); err != nil {
		return nil, err
	}
	ver := strings.TrimSpace(outBuf.String())
	if err := assert(ver != "", "version output is empty"); err != nil {
		return nil, err
	}
	return map[string]any{
		"status":           "PASS",
		"version":          ver,
		"exitCode":         0,
		"stderrByteLength": errBuf.Len(),
	}, nil
}

func previewStr(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen]
}

func driveFastServer(binPath string, env []string, fixtureDir string) (map[string]any, error) {
	client, err := startMCP("agy-dart_fast", binPath, env, fixtureDir, "mcp", "fast")
	if err != nil {
		return nil, err
	}
	defer func() {
		if client.cmd.Process != nil && client.cmd.ProcessState == nil {
			_ = client.cmd.Process.Kill()
		}
	}()

	initRaw, initWire, initMs, err := client.request("initialize", map[string]any{
		"protocolVersion": "2024-11-05",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "verify-agy-dart", "version": "1.0.0"},
	})
	if err != nil {
		return nil, err
	}
	var initResp struct {
		Result struct {
			ServerInfo map[string]any `json:"serverInfo"`
		} `json:"result"`
	}
	if err := json.Unmarshal(initRaw, &initResp); err != nil {
		return nil, err
	}
	if err := assert(initResp.Result.ServerInfo["name"] != nil, "fast initialize missing serverInfo.name"); err != nil {
		return nil, err
	}
	if err := client.notify("notifications/initialized", map[string]any{}); err != nil {
		return nil, err
	}

	listRaw, listWire, listMs, err := client.request("tools/list", map[string]any{})
	if err != nil {
		return nil, err
	}
	var listResp struct {
		Result struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(listRaw, &listResp); err != nil {
		return nil, err
	}
	var toolNames []string
	for _, tl := range listResp.Result.Tools {
		toolNames = append(toolNames, tl.Name)
	}
	if err := assert(len(toolNames) == 4, fmt.Sprintf("fast tools/list expected 4 tools, got %d (%v)", len(toolNames), toolNames)); err != nil {
		return nil, err
	}
	if err := assert(sort.StringsAreSorted(toolNames), fmt.Sprintf("fast tools/list not sorted: %v", toolNames)); err != nil {
		return nil, err
	}
	for _, req := range []string{"apply_edits", "batch_search", "read_slices", "run_checks"} {
		found := false
		for _, n := range toolNames {
			if n == req {
				found = true
				break
			}
		}
		if err := assert(found, fmt.Sprintf("fast tools/list missing %s", req)); err != nil {
			return nil, err
		}
	}

	searchText, _, isErr, searchWire, searchMs, err := client.callTool("batch_search", map[string]any{
		"cwd": fixtureDir,
		"queries": []map[string]any{
			{"type": "text", "pattern": "verifyTargetSymbol", "outputMode": "content"},
			{"type": "glob", "pattern": "*.js"},
		},
	})
	if err != nil {
		return nil, err
	}
	if err := assert(!isErr, "batch_search returned isError: "+searchText); err != nil {
		return nil, err
	}
	if err := assert(strings.Contains(searchText, "verifyTargetSymbol") && strings.Contains(searchText, "sample.js"), "batch_search missing expected hits"); err != nil {
		return nil, err
	}

	sliceText, _, isErr, sliceWire, sliceMs, err := client.callTool("read_slices", map[string]any{
		"cwd":        fixtureDir,
		"outlines":   []string{"sample.js"},
		"lineRanges": []string{"sample.js:1-5"},
	})
	if err != nil {
		return nil, err
	}
	if err := assert(!isErr, "read_slices returned isError: "+sliceText); err != nil {
		return nil, err
	}
	if err := assert(strings.Contains(sliceText, "verifyTargetSymbol"), "read_slices missing verifyTargetSymbol"); err != nil {
		return nil, err
	}

	editText, _, isErr, editWire, editMs, err := client.callTool("apply_edits", map[string]any{
		"cwd": fixtureDir,
		"edits": []map[string]any{
			{
				"path": "sample.js",
				"hunks": []map[string]any{
					{
						"target":      "verifyTargetSymbol",
						"replacement": "verifyUpdatedSymbol",
					},
				},
			},
		},
	})
	if err != nil {
		return nil, err
	}
	if err := assert(!isErr, "apply_edits returned isError: "+editText); err != nil {
		return nil, err
	}

	checkText, _, isErr, checkWire, checkMs, err := client.callTool("run_checks", map[string]any{
		"cwd": fixtureDir,
		"commands": []map[string]any{
			{"name": "echo", "command": "echo verify-check-ok"},
			{"name": "html", "command": `echo "a<b&c>d"`},
		},
	})
	if err != nil {
		return nil, err
	}
	if err := assert(!isErr && strings.Contains(checkText, "verify-check-ok") && strings.Contains(checkText, "a<b&c>d"), "run_checks failed or HTML-escaped: "+checkText); err != nil {
		return nil, err
	}

	stderrLen, _, maxWire, err := client.closeAndCheck()
	if err != nil {
		return nil, err
	}

	return map[string]any{
		"status":           "PASS",
		"stderrByteLength": stderrLen,
		"maxWireBytes":     maxWire,
		"wireBudgetBytes":  wireBudgetBytes,
		"toolNames":        toolNames,
		"calls": map[string]any{
			"initialize":   map[string]any{"elapsedMs": initMs, "wireBytes": initWire, "serverInfo": initResp.Result.ServerInfo},
			"toolsList":    map[string]any{"elapsedMs": listMs, "wireBytes": listWire, "count": len(toolNames)},
			"batch_search": map[string]any{"elapsedMs": searchMs, "wireBytes": searchWire, "preview": previewStr(searchText, 400)},
			"read_slices":  map[string]any{"elapsedMs": sliceMs, "wireBytes": sliceWire, "preview": previewStr(sliceText, 400)},
			"apply_edits":  map[string]any{"elapsedMs": editMs, "wireBytes": editWire, "preview": previewStr(editText, 400)},
			"run_checks":   map[string]any{"elapsedMs": checkMs, "wireBytes": checkWire, "preview": previewStr(checkText, 400)},
		},
	}, nil
}

func driveContextServer(binPath string, env []string, fixtureDir, tmpDir, expectedDBPath string) (map[string]any, error) {
	client, err := startMCP("agy-dart_context", binPath, env, fixtureDir, "mcp", "context")
	if err != nil {
		return nil, err
	}
	defer func() {
		if client.cmd.Process != nil && client.cmd.ProcessState == nil {
			_ = client.cmd.Process.Kill()
		}
	}()

	initRaw, initWire, initMs, err := client.request("initialize", map[string]any{
		"protocolVersion": "2024-11-05",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "verify-agy-dart", "version": "1.0.0"},
	})
	if err != nil {
		return nil, err
	}
	var initResp struct {
		Result struct {
			ServerInfo map[string]any `json:"serverInfo"`
		} `json:"result"`
	}
	if err := json.Unmarshal(initRaw, &initResp); err != nil {
		return nil, err
	}
	if err := assert(initResp.Result.ServerInfo["name"] != nil, "context initialize missing serverInfo.name"); err != nil {
		return nil, err
	}
	if err := client.notify("notifications/initialized", map[string]any{}); err != nil {
		return nil, err
	}

	listRaw, listWire, listMs, err := client.request("tools/list", map[string]any{})
	if err != nil {
		return nil, err
	}
	var listResp struct {
		Result struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(listRaw, &listResp); err != nil {
		return nil, err
	}
	var toolNames []string
	for _, tl := range listResp.Result.Tools {
		toolNames = append(toolNames, tl.Name)
	}
	if err := assert(len(toolNames) == 8, fmt.Sprintf("context tools/list expected 8 tools, got %d (%v)", len(toolNames), toolNames)); err != nil {
		return nil, err
	}
	if err := assert(sort.StringsAreSorted(toolNames), fmt.Sprintf("context tools/list not sorted: %v", toolNames)); err != nil {
		return nil, err
	}

	docText, docStruct, isErr, docWire, docMs, err := client.callTool("ctx_doctor", map[string]any{"cwd": fixtureDir})
	if err != nil {
		return nil, err
	}
	if err := assert(!isErr, "ctx_doctor returned isError: "+docText); err != nil {
		return nil, err
	}
	var actualDB string
	if docInner, ok := docStruct["doctor"].(map[string]any); ok {
		actualDB, _ = docInner["dbPath"].(string)
	}
	if actualDB == "" {
		var parsed struct {
			Doctor struct {
				DBPath string `json:"dbPath"`
			} `json:"doctor"`
		}
		if json.Unmarshal([]byte(docText), &parsed) == nil {
			actualDB = parsed.Doctor.DBPath
		}
	}
	if err := assert(pathInsideDir(actualDB, tmpDir) && normalizePathForCompare(actualDB) == normalizePathForCompare(expectedDBPath),
		fmt.Sprintf("ctx_doctor dbPath not isolated to tmp dir (expected=%s actual=%s)", expectedDBPath, actualDB)); err != nil {
		return nil, err
	}

	sampleMd := filepath.Join(fixtureDir, "sample.md")
	idxText, idxStruct, isErr, idxWire, idxMs, err := client.callTool("ctx_index", map[string]any{
		"cwd":   fixtureDir,
		"path":  sampleMd,
		"label": "verify-fixture",
	})
	if err != nil {
		return nil, err
	}
	if err := assert(!isErr, "ctx_index returned isError: "+idxText); err != nil {
		return nil, err
	}
	sourceID, _ := idxStruct["sourceId"].(string)
	if sourceID == "" {
		var parsedIdx struct {
			SourceID string `json:"sourceId"`
		}
		if json.Unmarshal([]byte(idxText), &parsedIdx) == nil {
			sourceID = parsedIdx.SourceID
		}
	}

	srchText, _, isErr, srchWire, srchMs, err := client.callTool("ctx_search", map[string]any{
		"cwd":     fixtureDir,
		"queries": []string{"agyDartVerifyToken"},
		"scope":   "all",
	})
	if err != nil {
		return nil, err
	}
	if err := assert(!isErr && strings.Contains(srchText, "agyDartVerifyToken"), "ctx_search missing agyDartVerifyToken: "+srchText); err != nil {
		return nil, err
	}

	if sourceID != "" {
		winText, _, isErr, _, _, err := client.callTool("ctx_search", map[string]any{
			"cwd":           fixtureDir,
			"sourceId":      sourceID,
			"ord":           0,
			"contextChunks": 1,
			"scope":         "all",
		})
		if err != nil {
			return nil, err
		}
		if err := assert(!isErr && strings.Contains(winText, "chunk_window"), "ctx_search chunk_window failed: "+winText); err != nil {
			return nil, err
		}
	}

	execText, _, isErr, execWire, execMs, err := client.callTool("ctx_execute", map[string]any{
		"cwd":      fixtureDir,
		"intent":   "verify ctx_execute output",
		"language": "shell",
		"code":     "echo ctx-execute-verify-ok",
	})
	if err != nil {
		return nil, err
	}
	if err := assert(!isErr && strings.Contains(execText, "ctx-execute-verify-ok"), "ctx_execute failed: "+execText); err != nil {
		return nil, err
	}

	batchText, _, isErr, batchWire, batchMs, err := client.callTool("ctx_batch", map[string]any{
		"cwd":      fixtureDir,
		"commands": []string{"echo ctx-batch-verify-ok"},
	})
	if err != nil {
		return nil, err
	}
	if err := assert(!isErr && strings.Contains(batchText, "ctx-batch-verify-ok"), "ctx_batch failed: "+batchText); err != nil {
		return nil, err
	}

	resumeText, _, isErr, resumeWire, resumeMs, err := client.callTool("ctx_resume", map[string]any{"cwd": fixtureDir})
	if err != nil {
		return nil, err
	}
	if err := assert(!isErr && resumeText != "", "ctx_resume failed: "+resumeText); err != nil {
		return nil, err
	}

	statsText, _, isErr, statsWire, statsMs, err := client.callTool("ctx_stats", map[string]any{"cwd": fixtureDir})
	if err != nil {
		return nil, err
	}
	if err := assert(!isErr && statsText != "", "ctx_stats failed: "+statsText); err != nil {
		return nil, err
	}

	purgeText, _, isErr, purgeWire, purgeMs, err := client.callTool("ctx_purge", map[string]any{
		"cwd":   fixtureDir,
		"scope": "session",
	})
	if err != nil {
		return nil, err
	}
	if err := assert(!isErr && purgeText != "", "ctx_purge failed: "+purgeText); err != nil {
		return nil, err
	}

	uiClient, err := startMCP("agy-dart_context_ui", binPath, env, fixtureDir, "mcp", "context")
	if err != nil {
		return nil, err
	}
	defer func() {
		if uiClient.cmd.Process != nil && uiClient.cmd.ProcessState == nil {
			_ = uiClient.cmd.Process.Kill()
		}
	}()
	if _, _, _, err := uiClient.request("initialize", map[string]any{
		"protocolVersion": "2024-11-05",
		"capabilities": map[string]any{
			"extensions": map[string]any{
				"io.modelcontextprotocol/ui": map[string]any{
					"mimeTypes": []string{"text/html;profile=mcp-app"},
				},
			},
		},
		"clientInfo": map[string]any{"name": "verify-agy-dart-ui-res", "version": "1.0.0"},
	}); err != nil {
		return nil, err
	}
	if err := uiClient.notify("notifications/initialized", map[string]any{}); err != nil {
		return nil, err
	}
	resListRaw, _, _, err := uiClient.request("resources/list", map[string]any{})
	if err != nil {
		return nil, err
	}
	if err := assert(strings.Contains(string(resListRaw), "ui://agy-dart/diagnostics.html"), "resources/list missing ui://agy-dart/diagnostics.html"); err != nil {
		return nil, err
	}
	resReadRaw, _, _, err := uiClient.request("resources/read", map[string]any{"uri": "ui://agy-dart/diagnostics.html"})
	if err != nil {
		return nil, err
	}
	var resRead struct {
		Result struct {
			Contents []struct {
				Text string `json:"text"`
			} `json:"contents"`
		} `json:"result"`
	}
	if err := json.Unmarshal(resReadRaw, &resRead); err != nil {
		return nil, err
	}
	diagHTML := ""
	if len(resRead.Result.Contents) > 0 {
		diagHTML = resRead.Result.Contents[0].Text
	}
	if err := assert(strings.Contains(diagHTML, "agy-dart-diagnostics"), "resources/read missing diagnostics HTML payload"); err != nil {
		return nil, err
	}
	if err := assert(!strings.Contains(diagHTML, "__AGY_DART_VERSION__"), "resources/read still contains unreplaced __AGY_DART_VERSION__"); err != nil {
		return nil, err
	}
	if srvVer, _ := initResp.Result.ServerInfo["version"].(string); srvVer != "" {
		if err := assert(strings.Contains(diagHTML, fmt.Sprintf(`"version":%q`, srvVer)) || strings.Contains(diagHTML, srvVer), "resources/read missing injected server version "+srvVer); err != nil {
			return nil, err
		}
	}
	uiStderrLen, _, _, err := uiClient.closeAndCheck()
	if err != nil {
		return nil, err
	}

	stderrLen, _, maxWire, err := client.closeAndCheck()
	if err != nil {
		return nil, err
	}

	return map[string]any{
		"status":              "PASS",
		"stderrByteLength":    stderrLen + uiStderrLen,
		"maxWireBytes":        maxWire,
		"wireBudgetBytes":     wireBudgetBytes,
		"isolatedDbPath":      actualDB,
		"toolNames":           toolNames,
		"diagnosticsResource": "ui://agy-dart/diagnostics.html",
		"calls": map[string]any{
			"initialize":  map[string]any{"elapsedMs": initMs, "wireBytes": initWire, "serverInfo": initResp.Result.ServerInfo},
			"toolsList":   map[string]any{"elapsedMs": listMs, "wireBytes": listWire, "count": len(toolNames)},
			"ctx_doctor":  map[string]any{"elapsedMs": docMs, "wireBytes": docWire, "preview": previewStr(docText, 400)},
			"ctx_index":   map[string]any{"elapsedMs": idxMs, "wireBytes": idxWire, "preview": previewStr(idxText, 400)},
			"ctx_search":  map[string]any{"elapsedMs": srchMs, "wireBytes": srchWire, "preview": previewStr(srchText, 400)},
			"ctx_execute": map[string]any{"elapsedMs": execMs, "wireBytes": execWire, "preview": previewStr(execText, 400)},
			"ctx_batch":   map[string]any{"elapsedMs": batchMs, "wireBytes": batchWire, "preview": previewStr(batchText, 400)},
			"ctx_resume":  map[string]any{"elapsedMs": resumeMs, "wireBytes": resumeWire, "preview": previewStr(resumeText, 400)},
			"ctx_stats":   map[string]any{"elapsedMs": statsMs, "wireBytes": statsWire, "preview": previewStr(statsText, 400)},
			"ctx_purge":   map[string]any{"elapsedMs": purgeMs, "wireBytes": purgeWire, "preview": previewStr(purgeText, 400)},
		},
	}, nil
}

func runHook(binPath, sub string, env []string, dir string, payload any) (map[string]any, int, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, 0, err
	}
	cmd := exec.Command(binPath, "hook", sub)
	cmd.Dir = dir
	cmd.Env = env
	cmd.Stdin = bytes.NewReader(raw)
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		return nil, errBuf.Len(), fmt.Errorf("hook %s failed: %w (stderr=%q)", sub, err, errBuf.String())
	}
	if err := assert(errBuf.Len() == 0, fmt.Sprintf("hook %s stderr non-zero (%d B): %q", sub, errBuf.Len(), errBuf.String())); err != nil {
		return nil, errBuf.Len(), err
	}
	var out map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(outBuf.Bytes()), &out); err != nil {
		return nil, errBuf.Len(), fmt.Errorf("hook %s invalid JSON %q: %w", sub, outBuf.String(), err)
	}
	return out, errBuf.Len(), nil
}

func driveLifecycleHooks(binPath, tmpDir, fixtureDir string) (map[string]any, error) {
	agentsPath := filepath.Join(fixtureDir, "AGENTS.md")
	if err := os.WriteFile(agentsPath, []byte("# verify rules\n"), 0o644); err != nil {
		return nil, err
	}
	bigPayload := bytes.Repeat([]byte("log entry line 1234567890\n"), 1400)
	if err := os.WriteFile(filepath.Join(fixtureDir, "big.log"), bigPayload, 0o644); err != nil {
		return nil, err
	}

	hookEnv := func(label string) ([]string, string) {
		dbPath := filepath.Join(tmpDir, "hook-"+label+".db")
		cfgPath := filepath.Join(tmpDir, "hook-"+label+"-cfg.json")
		env := isolatedEnv(filepath.Join(tmpDir, "home"), dbPath, cfgPath,
			"AGY_DART_DISABLE_STALL_WATCHDOG=1",
			"AGY_DART_DISABLE_CLI_FILTER=1",
			"AGY_DART_DISABLE_TTL_DESKTOP_NOTIFY=1",
		)
		return env, dbPath
	}

	cases := []struct {
		name     string
		sub      string
		toolName string
		args     map[string]any
		wantDec  string
		wantNoDB bool
	}{
		{
			name:     "compound_and_cat_deny",
			sub:      "pre-tool-use",
			toolName: "run_command",
			args:     map[string]any{"CommandLine": "echo hi && cat big.log"},
			wantDec:  "deny",
		},
		{
			name:     "nested_bash_c_cat_deny",
			sub:      "pre-tool-use",
			toolName: "run_command",
			args:     map[string]any{"CommandLine": `bash -c "cat big.log"`},
			wantDec:  "deny",
		},
		{
			name:     "braced_block_cat_deny",
			sub:      "pre-tool-use",
			toolName: "run_command",
			args:     map[string]any{"CommandLine": "{ cat big.log; }"},
			wantDec:  "deny",
		},
		{
			name:     "comma_list_cat_deny",
			sub:      "pre-tool-use",
			toolName: "run_command",
			args:     map[string]any{"CommandLine": "Get-Content med.txt,med2.txt"},
			wantDec:  "deny",
		},
		{
			name:     "var_target_cat_deny",
			sub:      "pre-tool-use",
			toolName: "run_command",
			args:     map[string]any{"CommandLine": "cat $f"},
			wantDec:  "deny",
		},
		{
			name:     "backtick_target_cat_deny",
			sub:      "pre-tool-use",
			toolName: "run_command",
			args:     map[string]any{"CommandLine": "cat my` file.txt"},
			wantDec:  "deny",
		},
		{
			name:     "paged_head_allow",
			sub:      "pre-tool-use",
			toolName: "run_command",
			args:     map[string]any{"CommandLine": "echo hi && cat big.log | head -n 50"},
			wantDec:  "allow",
		},
		{
			name:     "agents_md_allow_zero_sqlite",
			sub:      "pre-tool-use",
			toolName: "read_file",
			args:     map[string]any{"Path": agentsPath},
			wantDec:  "allow",
			wantNoDB: true,
		},
	}

	results := make(map[string]any)
	for _, tc := range cases {
		env, dbPath := hookEnv(tc.name)
		payload := map[string]any{
			"conversationId": "verify-" + tc.name,
			"cwd":            fixtureDir,
			"toolCall": map[string]any{
				"name": tc.toolName,
				"args": tc.args,
			},
		}
		out, stderrLen, err := runHook(binPath, tc.sub, env, fixtureDir, payload)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", tc.name, err)
		}
		if err := assert(out["decision"] == tc.wantDec, fmt.Sprintf("%s decision=%v, want %q", tc.name, out["decision"], tc.wantDec)); err != nil {
			return nil, err
		}
		if tc.wantNoDB {
			if _, statErr := os.Stat(dbPath); !os.IsNotExist(statErr) {
				return nil, fmt.Errorf("%s created SQLite DB unexpectedly at %s", tc.name, dbPath)
			}
		}
		results[tc.name] = map[string]any{
			"exitCode":         0,
			"stderrByteLength": stderrLen,
			"stdout":           out,
		}
	}

	stopEnv, stopDB := hookEnv("stop_no_db")
	stopOut, stopStderr, err := runHook(binPath, "stop", stopEnv, fixtureDir, map[string]any{
		"conversationId":    "verify-stop",
		"terminationReason": "COMPLETED",
	})
	if err != nil {
		return nil, err
	}
	if err := assert(stopOut["decision"] == "allow", fmt.Sprintf("stop decision=%v, want allow", stopOut["decision"])); err != nil {
		return nil, err
	}
	if _, hasReason := stopOut["reason"]; hasReason {
		return nil, fmt.Errorf("stop must not emit reason field: %v", stopOut)
	}
	if _, statErr := os.Stat(stopDB); !os.IsNotExist(statErr) {
		return nil, fmt.Errorf("stop created SQLite DB unexpectedly at %s", stopDB)
	}
	results["stop_no_db"] = map[string]any{
		"exitCode":         0,
		"stderrByteLength": stopStderr,
		"stdout":           stopOut,
	}

	ssEnv, _ := hookEnv("session_start")
	ssOut, ssStderr, err := runHook(binPath, "session-start", ssEnv, fixtureDir, map[string]any{
		"conversationId": "verify-session-start",
		"cwd":            fixtureDir,
	})
	if err != nil {
		return nil, err
	}
	ssSteps, hasSteps := ssOut["injectSteps"].([]any)
	if err := assert(hasSteps && len(ssSteps) > 0, fmt.Sprintf("session-start expected non-empty injectSteps, got %v", ssOut)); err != nil {
		return nil, err
	}
	results["session_start"] = map[string]any{"exitCode": 0, "stderrByteLength": ssStderr, "stdout": ssOut}

	ptuEnv, _ := hookEnv("post_tool_use")
	ptuOut, ptuStderr, err := runHook(binPath, "post-tool-use", ptuEnv, fixtureDir, map[string]any{
		"conversationId": "verify-post-tool-use",
		"cwd":            fixtureDir,
		"toolCall":       map[string]any{"name": "read_file", "args": map[string]any{"Path": agentsPath}},
	})
	if err != nil {
		return nil, err
	}
	if err := assert(len(ptuOut) == 0, fmt.Sprintf("post-tool-use expected {}, got %v", ptuOut)); err != nil {
		return nil, err
	}
	results["post_tool_use"] = map[string]any{"exitCode": 0, "stderrByteLength": ptuStderr, "stdout": ptuOut}

	piEnv, _ := hookEnv("pre_invocation")
	piOut, piStderr, err := runHook(binPath, "pre-invocation", piEnv, fixtureDir, map[string]any{
		"conversationId": "verify-pre-invocation",
		"cwd":            fixtureDir,
	})
	if err != nil {
		return nil, err
	}
	if err := assert(len(piOut) == 0, fmt.Sprintf("pre-invocation expected {}, got %v", piOut)); err != nil {
		return nil, err
	}
	results["pre_invocation"] = map[string]any{"exitCode": 0, "stderrByteLength": piStderr, "stdout": piOut}

	foEnv, _ := hookEnv("fail_open")
	foCmd := exec.Command(binPath, "hook", "pre-tool-use")
	foCmd.Dir = fixtureDir
	foCmd.Env = foEnv
	foCmd.Stdin = strings.NewReader("{bad-json")
	var foOutBuf, foErrBuf bytes.Buffer
	foCmd.Stdout = &foOutBuf
	foCmd.Stderr = &foErrBuf
	if err := foCmd.Run(); err != nil {
		return nil, fmt.Errorf("fail_open hook failed: %w", err)
	}
	if err := assert(foErrBuf.Len() == 0 && strings.TrimSpace(foOutBuf.String()) == "{}", fmt.Sprintf("fail_open unexpected output stdout=%q stderr=%q", foOutBuf.String(), foErrBuf.String())); err != nil {
		return nil, err
	}
	results["fail_open"] = map[string]any{"exitCode": 0, "stderrByteLength": foErrBuf.Len(), "stdout": strings.TrimSpace(foOutBuf.String())}

	cfEnv, _ := hookEnv("cli_filter")
	b64Cmd := base64.RawURLEncoding.EncodeToString([]byte("echo cli-filter-verify-ok"))
	cfCmd := exec.Command(binPath, "cli-filter", "--rule", "generic", "--b64", b64Cmd)
	cfCmd.Dir = fixtureDir
	cfCmd.Env = cfEnv
	var cfOutBuf, cfErrBuf bytes.Buffer
	cfCmd.Stdout = &cfOutBuf
	cfCmd.Stderr = &cfErrBuf
	if err := cfCmd.Run(); err != nil {
		return nil, fmt.Errorf("cli-filter failed: %w (stderr=%q)", err, cfErrBuf.String())
	}
	if err := assert(strings.Contains(cfOutBuf.String(), "cli-filter-verify-ok") && cfOutBuf.Len() <= wireBudgetBytes, fmt.Sprintf("cli-filter unexpected stdout=%q", cfOutBuf.String())); err != nil {
		return nil, err
	}
	results["cli_filter"] = map[string]any{"exitCode": 0, "stdout": strings.TrimSpace(cfOutBuf.String())}

	exitScript := "sh -c 'exit 7'"
	if runtime.GOOS == "windows" {
		exitScript = "cmd /c exit 7"
	}
	cfExitEnv, _ := hookEnv("cli_filter_exit")
	b64Exit := base64.RawURLEncoding.EncodeToString([]byte(exitScript))
	cfExitCmd := exec.Command(binPath, "cli-filter", "--rule", "generic", "--b64", "b:"+b64Exit)
	cfExitCmd.Dir = fixtureDir
	cfExitCmd.Env = cfExitEnv
	cfExitErr := cfExitCmd.Run()
	var exitErr *exec.ExitError
	if err := assert(errors.As(cfExitErr, &exitErr) && exitErr.ExitCode() == 7, fmt.Sprintf("cli-filter exit code got err=%v, want exit 7", cfExitErr)); err != nil {
		return nil, err
	}
	results["cli_filter_exit_code"] = map[string]any{"exitCode": exitErr.ExitCode()}

	return map[string]any{
		"status": "PASS",
		"cases":  results,
	}, nil
}

func driveSidecarMode(binPath string, env []string, dir, mode string, tokenHeader, tokenValue string, wantNoTokenCode int) (map[string]any, error) {
	cmd := exec.Command(binPath, "sidecar")
	cmd.Dir = dir
	cmd.Env = env
	outR, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	var errBuf bytes.Buffer
	cmd.Stderr = &errBuf
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start sidecar (%s): %w", mode, err)
	}
	defer func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
	}()

	urlRe := regexp.MustCompile(`http://127\.0\.0\.1:\d+`)
	listenRe := regexp.MustCompile(`\[sidecar\] listening on (127\.0\.0\.1:\d+)`)
	ch := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(outR)
		for sc.Scan() {
			line := sc.Text()
			if m := urlRe.FindString(line); m != "" {
				ch <- m
				return
			}
			if m := listenRe.FindStringSubmatch(line); len(m) >= 2 {
				ch <- "http://" + m[1]
				return
			}
		}
		close(ch)
	}()

	var baseURL string
	select {
	case baseURL = <-ch:
	case <-time.After(10 * time.Second):
		return nil, fmt.Errorf("sidecar (%s) timed out waiting for listen URL (stderr=%q)", mode, errBuf.String())
	}
	if baseURL == "" {
		return nil, fmt.Errorf("sidecar (%s) exited before printing listen URL (stderr=%q)", mode, errBuf.String())
	}

	client := &http.Client{Timeout: 5 * time.Second}
	respRoot, err := client.Get(baseURL + "/")
	if err != nil {
		return nil, fmt.Errorf("sidecar (%s) GET /: %w", mode, err)
	}
	rootBody, _ := io.ReadAll(respRoot.Body)
	_ = respRoot.Body.Close()
	if err := assert(respRoot.StatusCode == 200, fmt.Sprintf("sidecar (%s) GET / status=%d, want 200", mode, respRoot.StatusCode)); err != nil {
		return nil, err
	}

	if tokenValue == "" {
		tokRe := regexp.MustCompile(`<meta[^>]+name=["']agy-dart-token["'][^>]+content=["']([^"']+)["']`)
		m := tokRe.FindStringSubmatch(string(rootBody))
		if len(m) < 2 {
			return nil, fmt.Errorf("sidecar (%s) GET / missing CSRF meta agy-dart-token", mode)
		}
		tokenValue = m[1]
	}

	reqNoTok, _ := http.NewRequest("POST", baseURL+"/api/stats", strings.NewReader("{}"))
	rNoTok, err := client.Do(reqNoTok)
	if err != nil {
		return nil, fmt.Errorf("sidecar (%s) POST /api/stats (no token): %w", mode, err)
	}
	_ = rNoTok.Body.Close()
	if err := assert(rNoTok.StatusCode == wantNoTokenCode, fmt.Sprintf("sidecar (%s) unauth POST /api/stats status=%d, want %d", mode, rNoTok.StatusCode, wantNoTokenCode)); err != nil {
		return nil, err
	}

	reqOK, _ := http.NewRequest("POST", baseURL+"/api/stats", strings.NewReader("{}"))
	reqOK.Header.Set(tokenHeader, tokenValue)
	reqOK.Header.Set("Content-Type", "application/json")
	rOK, err := client.Do(reqOK)
	if err != nil {
		return nil, fmt.Errorf("sidecar (%s) POST /api/stats (with token): %w", mode, err)
	}
	statsBody, _ := io.ReadAll(rOK.Body)
	_ = rOK.Body.Close()
	if err := assert(rOK.StatusCode == 200, fmt.Sprintf("sidecar (%s) auth POST /api/stats status=%d (%s)", mode, rOK.StatusCode, string(statsBody))); err != nil {
		return nil, err
	}

	reqBadHost, _ := http.NewRequest("GET", baseURL+"/", nil)
	reqBadHost.Host = "evil.example.com"
	rBadHost, err := client.Do(reqBadHost)
	if err != nil {
		return nil, fmt.Errorf("sidecar (%s) bad Host check: %w", mode, err)
	}
	_ = rBadHost.Body.Close()
	if err := assert(rBadHost.StatusCode == 403, fmt.Sprintf("sidecar (%s) bad Host status=%d, want 403", mode, rBadHost.StatusCode)); err != nil {
		return nil, err
	}

	reqBadOrigin, _ := http.NewRequest("POST", baseURL+"/api/stats", strings.NewReader("{}"))
	reqBadOrigin.Header.Set("Origin", "http://evil.example.com")
	reqBadOrigin.Header.Set(tokenHeader, tokenValue)
	reqBadOrigin.Header.Set("Content-Type", "application/json")
	rBadOrigin, err := client.Do(reqBadOrigin)
	if err != nil {
		return nil, fmt.Errorf("sidecar (%s) bad Origin check: %w", mode, err)
	}
	_ = rBadOrigin.Body.Close()
	if err := assert(rBadOrigin.StatusCode == 403, fmt.Sprintf("sidecar (%s) bad Origin status=%d, want 403", mode, rBadOrigin.StatusCode)); err != nil {
		return nil, err
	}

	reqBadRef, _ := http.NewRequest("POST", baseURL+"/api/stats", strings.NewReader("{}"))
	reqBadRef.Header.Set("Referer", "http://evil.example.com/page")
	reqBadRef.Header.Set(tokenHeader, tokenValue)
	reqBadRef.Header.Set("Content-Type", "application/json")
	rBadRef, err := client.Do(reqBadRef)
	if err != nil {
		return nil, fmt.Errorf("sidecar (%s) bad Referer check: %w", mode, err)
	}
	_ = rBadRef.Body.Close()
	if err := assert(rBadRef.StatusCode == 403, fmt.Sprintf("sidecar (%s) bad Referer status=%d, want 403", mode, rBadRef.StatusCode)); err != nil {
		return nil, err
	}

	reqCrossSite, _ := http.NewRequest("POST", baseURL+"/api/stats", strings.NewReader("{}"))
	reqCrossSite.Header.Set("Sec-Fetch-Site", "cross-site")
	reqCrossSite.Header.Set(tokenHeader, tokenValue)
	reqCrossSite.Header.Set("Content-Type", "application/json")
	rCrossSite, err := client.Do(reqCrossSite)
	if err != nil {
		return nil, fmt.Errorf("sidecar (%s) cross-site Sec-Fetch-Site check: %w", mode, err)
	}
	_ = rCrossSite.Body.Close()
	if err := assert(rCrossSite.StatusCode == 403, fmt.Sprintf("sidecar (%s) Sec-Fetch-Site status=%d, want 403", mode, rCrossSite.StatusCode)); err != nil {
		return nil, err
	}

	queryTokStatus := 0
	if mode == "sidecar-app" {
		reqQTok, _ := http.NewRequest("POST", baseURL+"/api/stats?token="+tokenValue, strings.NewReader("{}"))
		reqQTok.Header.Set("Content-Type", "application/json")
		rQTok, err := client.Do(reqQTok)
		if err != nil {
			return nil, fmt.Errorf("sidecar (%s) ?token= check: %w", mode, err)
		}
		_ = rQTok.Body.Close()
		queryTokStatus = rQTok.StatusCode
		if err := assert(rQTok.StatusCode == 200, fmt.Sprintf("sidecar (%s) ?token= POST /api/stats status=%d, want 200", mode, rQTok.StatusCode)); err != nil {
			return nil, err
		}
	}

	if err := assert(errBuf.Len() == 0, fmt.Sprintf("sidecar (%s) stderr non-zero (%d B): %q", mode, errBuf.Len(), errBuf.String())); err != nil {
		return nil, err
	}

	return map[string]any{
		"status":           "PASS",
		"mode":             mode,
		"baseUrl":          baseURL,
		"rootStatus":       respRoot.StatusCode,
		"noTokenStatus":    rNoTok.StatusCode,
		"authedStatus":     rOK.StatusCode,
		"queryTokenStatus": queryTokStatus,
		"badHostStatus":    rBadHost.StatusCode,
		"badOriginStatus":  rBadOrigin.StatusCode,
		"badRefererStatus": rBadRef.StatusCode,
		"crossSiteStatus":  rCrossSite.StatusCode,
		"stderrByteLength": errBuf.Len(),
	}, nil
}

func driveSidecars(binPath, tmpDir string) (map[string]any, error) {
	appHome := filepath.Join(tmpDir, "sidecar-app-home")
	_ = os.MkdirAll(appHome, 0o755)
	appEnv := isolatedEnv(appHome, filepath.Join(tmpDir, "sidecar-app.db"), filepath.Join(tmpDir, "sidecar-app-cfg.json"),
		"ANTIGRAVITY_LS_ADDRESS=127.0.0.1:19999",
		"ANTIGRAVITY_CSRF_TOKEN=verify-csrf",
		"ANTIGRAVITY_SIDECAR_WEB_PORT=0",
		"ANTIGRAVITY_SIDECAR_UI_TOKEN=verify-ui-tok",
		"AGY_DART_DISABLE_POPOUT_SPAWN=1",
		"AGY_DART_DISABLE_LIVENESS_GUARD=1",
	)
	appRes, err := driveSidecarMode(binPath, appEnv, appHome, "sidecar-app", "X-Sidecar-Token", "verify-ui-tok", 401)
	if err != nil {
		return nil, err
	}

	stdHome := filepath.Join(tmpDir, "sidecar-std-home")
	_ = os.MkdirAll(stdHome, 0o755)
	stdEnv := isolatedEnv(stdHome, filepath.Join(tmpDir, "sidecar-std.db"), filepath.Join(tmpDir, "sidecar-std-cfg.json"),
		"PORT=0",
		"AGY_DART_DISABLE_LIVENESS_GUARD=1",
	)
	stdRes, err := driveSidecarMode(binPath, stdEnv, stdHome, "standalone", "X-Agy-Dart-Token", "", 403)
	if err != nil {
		return nil, err
	}

	return map[string]any{
		"status":     "PASS",
		"sidecarApp": appRes,
		"standalone": stdRes,
	}, nil
}

func runCLIJSON(binPath string, env []string, dir string, args ...string) (map[string]any, error) {
	cmd := exec.Command(binPath, args...)
	cmd.Dir = dir
	cmd.Env = env
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("agy-dart %v failed: %w (stderr=%q stdout=%q)", args, err, errBuf.String(), outBuf.String())
	}
	var parsed map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(outBuf.Bytes()), &parsed); err != nil {
		return nil, fmt.Errorf("agy-dart %v invalid JSON: %w (%s)", args, err, outBuf.String())
	}
	return parsed, nil
}

func driveAuditAndInstaller(binPath, workspace, tmpDir string) (map[string]any, error) {
	instHome := filepath.Join(tmpDir, "inst-home")
	_ = os.MkdirAll(instHome, 0o755)
	env := isolatedEnv(instHome, filepath.Join(tmpDir, "inst.db"), filepath.Join(tmpDir, "inst-cfg.json"))

	prefixBudget, err := runCLIJSON(binPath, env, workspace, "audit", "prefix-budget", "--json")
	if err != nil {
		return nil, err
	}
	cacheAudit, err := runCLIJSON(binPath, env, workspace, "audit", "cache", "--workspace", workspace, "--no-live", "--json")
	if err != nil {
		return nil, err
	}
	installRes, err := runCLIJSON(binPath, env, instHome, "install", "--target", "agy", "--json")
	if err != nil {
		return nil, err
	}
	doctorRes, err := runCLIJSON(binPath, env, instHome, "doctor", "--target", "agy", "--json")
	if err != nil {
		return nil, err
	}
	if okVal, _ := doctorRes["ok"].(bool); !okVal {
		return nil, fmt.Errorf("doctor --target agy --json not ok: %v", doctorRes)
	}
	uninstallRes, err := runCLIJSON(binPath, env, instHome, "uninstall", "--target", "agy", "--json")
	if err != nil {
		return nil, err
	}

	return map[string]any{
		"status":       "PASS",
		"prefixBudget": prefixBudget,
		"cacheAudit":   cacheAudit,
		"install":      installRes,
		"doctor":       doctorRes,
		"uninstall":    uninstallRes,
	}, nil
}

func writeJSON(dir, prefix, suffix string, data any) (string, error) {
	target := filepath.Join(dir, fmt.Sprintf("%s--%s.json", prefix, suffix))
	b, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(target, append(b, '\n'), 0o644); err != nil {
		return "", err
	}
	return target, nil
}

func run() error {
	opts, err := parseFlags()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(opts.evidenceDir, 0o755); err != nil {
		return fmt.Errorf("create evidence dir: %w", err)
	}

	tmpDir, err := os.MkdirTemp("", "agy-verify-*")
	if err != nil {
		return fmt.Errorf("create temp dir: %w", err)
	}
	defer func() {
		_ = os.RemoveAll(tmpDir)
	}()

	homeDir := filepath.Join(tmpDir, "home")
	fixtureDir := filepath.Join(tmpDir, "fixture")
	if err := os.MkdirAll(homeDir, 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(fixtureDir, 0o755); err != nil {
		return err
	}
	dbPath := filepath.Join(tmpDir, "context.db")
	cfgPath := filepath.Join(tmpDir, "config.json")
	cfgBytes, _ := json.MarshalIndent(map[string]string{"dbPath": dbPath}, "", "  ")
	if err := os.WriteFile(cfgPath, append(cfgBytes, '\n'), 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(fixtureDir, "sample.js"), []byte(
		"export function verifyTargetSymbol(input) {\n"+
			"  const normalized = String(input || '').trim();\n"+
			"  return { ok: normalized.length > 0, value: normalized };\n"+
			"}\n",
	), 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(fixtureDir, "sample.md"), []byte(
		"# Verify Fixture Document\n\n## Isolated FTS5 Section\n\nUnique verification token: agyDartVerifyToken.\n",
	), 0o644); err != nil {
		return err
	}

	binPath, err := buildBinary(opts.workspace, tmpDir)
	if err != nil {
		return err
	}
	baseEnv := isolatedEnv(homeDir, dbPath, cfgPath)

	versionRep, err := verifyVersion(binPath, baseEnv, fixtureDir)
	if err != nil {
		return err
	}
	fastRep, err := driveFastServer(binPath, baseEnv, fixtureDir)
	if err != nil {
		return err
	}
	ctxRep, err := driveContextServer(binPath, baseEnv, fixtureDir, tmpDir, dbPath)
	if err != nil {
		return err
	}
	hooksRep, err := driveLifecycleHooks(binPath, tmpDir, fixtureDir)
	if err != nil {
		return err
	}
	sidecarRep, err := driveSidecars(binPath, tmpDir)
	if err != nil {
		return err
	}
	cliRep, err := driveAuditAndInstaller(binPath, opts.workspace, tmpDir)
	if err != nil {
		return err
	}

	var files []string
	for _, item := range []struct {
		suffix string
		data   any
	}{
		{"version", versionRep},
		{"mcp-fast", fastRep},
		{"mcp-context", ctxRep},
		{"lifecycle-hooks", hooksRep},
		{"sidecar", sidecarRep},
		{"cli-audit-installer", cliRep},
	} {
		f, err := writeJSON(opts.evidenceDir, opts.prefix, item.suffix, item.data)
		if err != nil {
			return err
		}
		files = append(files, f)
	}

	headSha := ""
	if out, err := exec.Command("git", "-C", opts.workspace, "rev-parse", "HEAD").Output(); err == nil {
		headSha = strings.TrimSpace(string(out))
	}
	summaryFile, err := writeJSON(opts.evidenceDir, opts.prefix, "summary", map[string]any{
		"status":         "PASS",
		"timestamp":      time.Now().UTC().Format(time.RFC3339),
		"headSha":        headSha,
		"goVersion":      runtime.Version(),
		"workspace":      opts.workspace,
		"isolatedTmpDir": tmpDir,
		"evidenceFiles":  files,
	})
	if err != nil {
		return err
	}
	files = append(files, summaryFile)

	out, _ := json.MarshalIndent(map[string]any{
		"status":              "PASS",
		"evidenceDir":         opts.evidenceDir,
		"files":               files,
		"fastMaxWireBytes":    fastRep["maxWireBytes"],
		"contextMaxWireBytes": ctxRep["maxWireBytes"],
		"stderrBytesTotal":    0,
	}, "", "  ")
	fmt.Println(string(out))
	return nil
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
