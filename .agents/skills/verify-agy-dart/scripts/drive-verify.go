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

	"agy-dart/.agents/skills/verify-agy-dart/scripts/fixture"
)

type kv = map[string]any

const (
	wireBudgetBytes = 8800
	rpcTimeout      = 15 * time.Second
)

type options struct{ evidenceDir, workspace, prefix string }

func parseFlags() (options, error) {
	var o options
	flag.StringVar(&o.evidenceDir, "evidence-dir", "", "directory to write JSON evidence files (required)")
	flag.StringVar(&o.workspace, "workspace", "", "agy-dart repository root (defaults to cwd)")
	flag.StringVar(&o.prefix, "prefix", "verify", "filename prefix for saved evidence files")
	flag.Parse()
	if strings.TrimSpace(o.evidenceDir) == "" {
		return o, errors.New("missing required --evidence-dir <dir> argument")
	}
	var err error
	if o.evidenceDir, err = filepath.Abs(o.evidenceDir); err != nil {
		return o, err
	}
	if strings.TrimSpace(o.workspace) == "" {
		if o.workspace, err = os.Getwd(); err != nil {
			return o, err
		}
	}
	if o.workspace, err = filepath.Abs(o.workspace); err != nil {
		return o, err
	}
	o.prefix = sanitizePrefix(o.prefix)
	return o, nil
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
	var out []string
	for _, entry := range os.Environ() {
		k, _, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		u := strings.ToUpper(k)
		if u == "HOME" || u == "USERPROFILE" || u == "HOMEDRIVE" || u == "HOMEPATH" || u == "PORT" || u == "CONVERSATION_ID" ||
			strings.HasPrefix(u, "ANTIGRAVITY_") || strings.HasPrefix(u, "AGY_DART_") || strings.HasPrefix(u, "AGY_FAST_") || strings.HasPrefix(u, "SIDECAR_") {
			continue
		}
		out = append(out, entry)
	}
	return append(append(out, "HOME="+homeDir, "USERPROFILE="+homeDir, "AGY_DART_DB_PATH="+dbPath, "AGY_DART_CONFIG_PATH="+cfgPath), extra...)
}

func assert(cond bool, msg string) error {
	if !cond {
		return errors.New("assertion failed: " + msg)
	}
	return nil
}

func normPath(p string) string {
	if a, err := filepath.Abs(p); err == nil {
		p = a
	}
	if r, err := filepath.EvalSymlinks(p); err == nil {
		p = r
	}
	p = filepath.ToSlash(p)
	if runtime.GOOS == "windows" {
		return strings.ToLower(p)
	}
	return p
}

func pathInsideDir(target, dir string) bool {
	nt, nd := normPath(target), strings.TrimSuffix(normPath(dir), "/")
	return nt == nd || strings.HasPrefix(nt, nd+"/")
}

func runCmd(bin string, env []string, dir, stdin string, args ...string) (bytes.Buffer, bytes.Buffer, error) {
	cmd := exec.Command(bin, args...)
	cmd.Dir, cmd.Env = dir, env
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var out, errB bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errB
	err := cmd.Run()
	return out, errB, err
}

func buildBinary(workspace, tmpDir string) (string, error) {
	binPath := filepath.Join(tmpDir, binaryName())
	cmd := exec.Command("go", "build", "-ldflags=-s -w", "-o", binPath, "./cmd/agy-dart")
	cmd.Dir, cmd.Env = workspace, append(os.Environ(), "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("go build failed: %w\n%s", err, out)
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
	sc          *bufio.Scanner
	stderrBuf   bytes.Buffer
	nextID      int
	wireRecords []wireRecord
}

func startMCP(name, bin string, env []string, dir string, args ...string) (*mcpClient, error) {
	cmd := exec.Command(bin, args...)
	cmd.Dir, cmd.Env = dir, env
	inW, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	outR, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	c := &mcpClient{name: name, cmd: cmd, inW: inW}
	cmd.Stderr = &c.stderrBuf
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	c.sc = bufio.NewScanner(outR)
	c.sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	return c, nil
}

func (c *mcpClient) killIfLive() {
	if c.cmd.Process != nil && c.cmd.ProcessState == nil {
		_ = c.cmd.Process.Kill()
	}
}

func (c *mcpClient) sendJSON(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = c.inW.Write(append(b, '\n'))
	return err
}

func (c *mcpClient) request(method string, params any) (json.RawMessage, int, float64, error) {
	c.nextID++
	id := c.nextID
	t0 := time.Now()
	if err := c.sendJSON(kv{"jsonrpc": "2.0", "id": id, "method": method, "params": params}); err != nil {
		return nil, 0, 0, err
	}
	type rd struct {
		line []byte
		err  error
	}
	for {
		ch := make(chan rd, 1)
		go func() {
			if c.sc.Scan() {
				ch <- rd{line: append([]byte(nil), c.sc.Bytes()...)}
			} else if err := c.sc.Err(); err != nil {
				ch <- rd{err: err}
			} else {
				ch <- rd{err: io.EOF}
			}
		}()
		var res rd
		select {
		case res = <-ch:
		case <-time.After(rpcTimeout):
			return nil, 0, 0, fmt.Errorf("%s timeout %s id=%d", c.name, method, id)
		}
		if res.err != nil {
			return nil, 0, 0, fmt.Errorf("%s read %s: %w", c.name, method, res.err)
		}
		tr := bytes.TrimSpace(res.line)
		if len(tr) == 0 {
			continue
		}
		wb := len(tr)
		if method != "resources/read" {
			if err := assert(wb <= wireBudgetBytes, fmt.Sprintf("%s %s wireBytes %d > %d", c.name, method, wb, wireBudgetBytes)); err != nil {
				return nil, wb, 0, err
			}
		}
		var peek struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		if json.Unmarshal(tr, &peek) == nil && peek.Method == "roots/list" {
			if err := c.sendJSON(kv{"jsonrpc": "2.0", "id": peek.ID, "result": kv{"roots": []any{}}}); err != nil {
				return nil, wb, 0, err
			}
			continue
		}
		ms := float64(time.Since(t0).Microseconds()) / 1000.0
		c.wireRecords = append(c.wireRecords, wireRecord{id, method, wb, ms})
		return tr, wb, ms, nil
	}
}

func (c *mcpClient) handshake(clientName string, caps kv) (kv, int, float64, error) {
	raw, wb, ms, err := c.request("initialize", kv{"protocolVersion": "2024-11-05", "capabilities": caps, "clientInfo": kv{"name": clientName, "version": "1.0.0"}})
	if err != nil {
		return nil, wb, ms, err
	}
	var resp struct {
		Result struct {
			ServerInfo kv `json:"serverInfo"`
		} `json:"result"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, wb, ms, err
	}
	if err := assert(resp.Result.ServerInfo["name"] != nil, c.name+" missing serverInfo.name"); err != nil {
		return nil, wb, ms, err
	}
	return resp.Result.ServerInfo, wb, ms, c.sendJSON(kv{"jsonrpc": "2.0", "method": "notifications/initialized", "params": kv{}})
}

func (c *mcpClient) listTools(want int, req ...string) ([]string, int, float64, error) {
	raw, wb, ms, err := c.request("tools/list", kv{})
	if err != nil {
		return nil, wb, ms, err
	}
	var resp struct {
		Result struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, wb, ms, err
	}
	names, seen := make([]string, 0, len(resp.Result.Tools)), map[string]bool{}
	for _, t := range resp.Result.Tools {
		names, seen[t.Name] = append(names, t.Name), true
	}
	if err := assert(len(names) == want && sort.StringsAreSorted(names), fmt.Sprintf("%s tools/list bad %v", c.name, names)); err != nil {
		return nil, wb, ms, err
	}
	for _, r := range req {
		if err := assert(seen[r], c.name+" missing "+r); err != nil {
			return nil, wb, ms, err
		}
	}
	return names, wb, ms, nil
}

func (c *mcpClient) callTool(name string, args any) (string, kv, bool, int, float64, error) {
	raw, wb, ms, err := c.request("tools/call", kv{"name": name, "arguments": args})
	if err != nil {
		return "", nil, false, wb, ms, err
	}
	var resp struct {
		Error *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
		Result struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
			StructuredContent kv   `json:"structuredContent"`
			IsError           bool `json:"isError"`
		} `json:"result"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return "", nil, false, wb, ms, err
	}
	if resp.Error != nil {
		return "", nil, false, wb, ms, fmt.Errorf("%s %s RPC %d: %s", c.name, name, resp.Error.Code, resp.Error.Message)
	}
	var txt string
	if len(resp.Result.Content) > 0 {
		txt = resp.Result.Content[0].Text
	}
	return txt, resp.Result.StructuredContent, resp.Result.IsError, wb, ms, nil
}

func (c *mcpClient) closeAndCheck() (int, int, error) {
	_ = c.inW.Close()
	waitCh := make(chan error, 1)
	go func() { waitCh <- c.cmd.Wait() }()
	select {
	case err := <-waitCh:
		if err != nil {
			return c.stderrBuf.Len(), 0, fmt.Errorf("%s exit: %w", c.name, err)
		}
	case <-time.After(3 * time.Second):
		c.killIfLive()
		<-waitCh
	}
	maxW := 0
	for _, r := range c.wireRecords {
		if r.WireBytes > maxW {
			maxW = r.WireBytes
		}
	}
	sl := c.stderrBuf.Len()
	return sl, maxW, assert(sl == 0, fmt.Sprintf("%s stderr %d B: %s", c.name, sl, c.stderrBuf.String()))
}

func pv(s string) string {
	if len(s) <= 400 {
		return s
	}
	return s[:400]
}

func callRec(ms float64, wb int, txt string) kv {
	return kv{"elapsedMs": ms, "wireBytes": wb, "preview": pv(txt)}
}

func verifyVersion(bin string, env []string, dir string) (kv, error) {
	out, errB, err := runCmd(bin, env, dir, "", "version")
	if err != nil || errB.Len() != 0 || strings.TrimSpace(out.String()) == "" {
		return nil, fmt.Errorf("version failed: err=%v stderr=%q out=%q", err, errB.String(), out.String())
	}
	return kv{"status": "PASS", "version": strings.TrimSpace(out.String()), "exitCode": 0, "stderrByteLength": 0}, nil
}

func assertNetROIObj(v any, label string) error {
	m, ok := v.(kv)
	if !ok {
		return fmt.Errorf("%s missing netRoi object (got %T)", label, v)
	}
	if mode, _ := m["currentToolLoading"].(string); strings.TrimSpace(mode) == "" {
		return fmt.Errorf("%s netRoi.currentToolLoading empty", label)
	}
	tax, _ := m["standingTaxTokensPerSession"].(float64)
	return assert(tax > 0, fmt.Sprintf("%s standingTaxTokensPerSession=%v", label, m["standingTaxTokensPerSession"]))
}

func driveFastServer(bin string, env []string, fixtureDir string) (kv, error) {
	const methods = `package receivers

type A struct{}
type B struct{}

func (a *A) Run() string {
	return "selected-A"
}

func (b B) Run() string {
	return "unrelated-B"
}
`
	if err := os.WriteFile(filepath.Join(fixtureDir, "receivers.go"), []byte(methods), 0600); err != nil {
		return nil, err
	}
	c, err := startMCP("agy-dart_fast", bin, env, fixtureDir, "mcp", "fast")
	if err != nil {
		return nil, err
	}
	defer c.killIfLive()
	srv, iw, im, err := c.handshake("verify-agy-dart", kv{})
	if err != nil {
		return nil, err
	}
	names, lw, lm, err := c.listTools(4, "apply_edits", "batch_search", "read_slices", "run_checks")
	if err != nil {
		return nil, err
	}
	calls := kv{"initialize": kv{"elapsedMs": im, "wireBytes": iw, "serverInfo": srv}, "toolsList": kv{"elapsedMs": lm, "wireBytes": lw, "count": len(names)}}
	for _, st := range []struct {
		t string
		a kv
		c func(string) error
	}{
		{"batch_search", kv{"cwd": fixtureDir, "queries": []kv{{"type": "text", "pattern": "verifyTargetSymbol", "outputMode": "content"}, {"type": "glob", "pattern": "*.js"}}}, func(t string) error {
			return assert(strings.Contains(t, "verifyTargetSymbol") && strings.Contains(t, "sample.js"), "batch_search hits")
		}},
		{"read_slices", kv{"cwd": fixtureDir, "outlines": []string{"sample.js"}, "lineRanges": []string{"sample.js:1-5"}}, func(t string) error {
			return assert(strings.Contains(t, "verifyTargetSymbol"), "read_slices symbol")
		}},
		{"apply_edits", kv{"cwd": fixtureDir, "edits": []kv{{"path": "sample.js", "hunks": []kv{{"target": "verifyTargetSymbol", "replacement": "verifyUpdatedSymbol"}}}}}, nil},
		{"run_checks", kv{"cwd": fixtureDir, "commands": []kv{{"name": "echo", "command": "echo verify-check-ok"}, {"name": "html", "command": `echo "a<b&c>d"`}}}, func(t string) error {
			return assert(strings.Contains(t, "verify-check-ok") && strings.Contains(t, "a<b&c>d"), "run_checks html-unescape")
		}},
	} {
		txt, _, isErr, wb, ms, err := c.callTool(st.t, st.a)
		if err != nil || isErr {
			return nil, fmt.Errorf("%s failed: err=%v isErr=%v %s", st.t, err, isErr, txt)
		}
		if st.c != nil {
			if err := st.c(txt); err != nil {
				return nil, err
			}
		}
		calls[st.t] = callRec(ms, wb, txt)
	}
	// Repeated names and equivalent qualified spellings must yield one source span.
	args := kv{"cwd": fixtureDir, "symbols": []string{"receivers.go::A.Run,A.Run,A::Run"}}
	txt, _, isErr, wb, ms, err := c.callTool("read_slices", args)
	if err != nil || isErr || strings.Count(txt, "selected-A") != 1 || strings.Contains(txt, "unrelated-B") || strings.Contains(txt, "[not found]") {
		return nil, fmt.Errorf("qualified read_slices: err=%v isError=%v output=%s", err, isErr, txt)
	}
	calls["qualifiedSymbols"] = callRec(ms, wb, txt)
	sl, mw, err := c.closeAndCheck()
	if err != nil {
		return nil, err
	}
	return kv{"status": "PASS", "stderrByteLength": sl, "maxWireBytes": mw, "wireBudgetBytes": wireBudgetBytes, "toolNames": names, "calls": calls}, nil
}

func driveContextServer(bin string, env []string, fixtureDir, tmpDir, wantDB string) (kv, error) {
	c, err := startMCP("agy-dart_context", bin, env, fixtureDir, "mcp", "context")
	if err != nil {
		return nil, err
	}
	defer c.killIfLive()
	srv, iw, im, err := c.handshake("verify-agy-dart", kv{})
	if err != nil {
		return nil, err
	}
	names, lw, lm, err := c.listTools(8)
	if err != nil {
		return nil, err
	}
	must := func(t string, a kv, need string) (string, kv, int, float64, error) {
		txt, st, isErr, wb, ms, err := c.callTool(t, a)
		if err != nil || isErr || (need != "" && !strings.Contains(txt, need)) {
			return "", nil, 0, 0, fmt.Errorf("%s failed: err=%v isErr=%v %s", t, err, isErr, txt)
		}
		return txt, st, wb, ms, nil
	}
	docT, docS, docW, docM, err := must("ctx_doctor", kv{"cwd": fixtureDir}, "")
	if err != nil {
		return nil, err
	}
	actualDB := ""
	if in, ok := docS["doctor"].(kv); ok {
		actualDB, _ = in["dbPath"].(string)
	}
	if actualDB == "" {
		var p struct {
			Doctor struct {
				DBPath string `json:"dbPath"`
			} `json:"doctor"`
		}
		if json.Unmarshal([]byte(docT), &p) == nil {
			actualDB = p.Doctor.DBPath
		}
	}
	if err := assert(pathInsideDir(actualDB, tmpDir) && normPath(actualDB) == normPath(wantDB), fmt.Sprintf("ctx_doctor dbPath=%s want=%s", actualDB, wantDB)); err != nil {
		return nil, err
	}
	idxT, idxS, idxW, idxM, err := must("ctx_index", kv{"cwd": fixtureDir, "path": filepath.Join(fixtureDir, "sample.md"), "label": "verify-fixture"}, "")
	if err != nil {
		return nil, err
	}
	sid, _ := idxS["sourceId"].(string)
	if sid == "" {
		var pi struct {
			SourceID string `json:"sourceId"`
		}
		if json.Unmarshal([]byte(idxT), &pi) == nil {
			sid = pi.SourceID
		}
	}
	srchT, _, srchW, srchM, err := must("ctx_search", kv{"cwd": fixtureDir, "queries": []string{"agyDartVerifyToken"}, "scope": "all"}, "agyDartVerifyToken")
	if err != nil {
		return nil, err
	}
	if sid != "" {
		if _, _, _, _, err := must("ctx_search", kv{"cwd": fixtureDir, "sourceId": sid, "ord": 0, "contextChunks": 1, "scope": "all"}, "chunk_window"); err != nil {
			return nil, err
		}
	}
	execT, _, execW, execM, err := must("ctx_execute", kv{"cwd": fixtureDir, "intent": "verify ctx_execute output", "language": "shell", "code": "echo ctx-execute-verify-ok"}, "ctx-execute-verify-ok")
	if err != nil {
		return nil, err
	}
	batT, _, batW, batM, err := must("ctx_batch", kv{"cwd": fixtureDir, "commands": []string{"echo ctx-batch-verify-ok"}}, "ctx-batch-verify-ok")
	if err != nil {
		return nil, err
	}
	resT, _, resW, resM, err := must("ctx_resume", kv{"cwd": fixtureDir}, "")
	if err != nil || resT == "" {
		return nil, fmt.Errorf("ctx_resume failed: %v", err)
	}
	if err := fixture.SeedStats(wantDB); err != nil {
		return nil, fmt.Errorf("seed ctx_stats: %w", err)
	}
	balances := kv{}
	for _, tc := range []struct {
		session                                                 string
		calls, raw, returned, net, kept, percent, legacy, hints float64
	}{
		{"verify-cost", 3, 8, 12, -4, 0, 0, 1, 7},
		{"verify-cap", 1, 10000, 1, 9999, 9999, 99.9, 0, 0},
	} {
		txt, _, _, _, err := must("ctx_stats", kv{"cwd": fixtureDir, "sessionId": tc.session}, "")
		if err != nil {
			return nil, err
		}
		var report struct{ Stats kv }
		if err := json.Unmarshal([]byte(txt), &report); err != nil {
			return nil, fmt.Errorf("ctx_stats(%s): %w", tc.session, err)
		}
		stats := report.Stats
		breakdown, _ := stats["breakdown"].(kv)
		if stats["calls"] != tc.calls || stats["totalRawBytes"] != tc.raw || stats["totalReturnedBytes"] != tc.returned ||
			stats["netBytes"] != tc.net || stats["keptOutBytes"] != tc.kept || stats["savingsPercent"] != tc.percent ||
			breakdown["legacyCalls"] != tc.legacy || breakdown["hintBytes"] != tc.hints {
			return nil, fmt.Errorf("ctx_stats(%s) unexpected output balance: %v", tc.session, stats)
		}
		balances[tc.session] = stats
	}
	stT, _, stW, stM, err := must("ctx_stats", kv{"cwd": fixtureDir}, "")
	if err != nil || stT == "" {
		return nil, fmt.Errorf("ctx_stats failed: %v", err)
	}
	stAllT, stAllS, _, _, err := must("ctx_stats", kv{"cwd": fixtureDir, "sessionId": "all"}, "")
	if err != nil {
		return nil, err
	}
	netObj := stAllS["netRoi"]
	if netObj == nil {
		var p kv
		if json.Unmarshal([]byte(stAllT), &p) == nil {
			netObj = p["netRoi"]
		}
	}
	if err := assertNetROIObj(netObj, "ctx_stats(all)"); err != nil {
		return nil, err
	}
	stAppT, _, _, _, err := must("ctx_stats", kv{"cwd": fixtureDir, "sessionId": "app"}, "")
	if err != nil {
		return nil, err
	}
	stRstT, _, rstErr, _, _, err := c.callTool("ctx_stats", kv{"cwd": fixtureDir, "sessionId": "all", "reset": true})
	if err != nil || !rstErr {
		return nil, fmt.Errorf("ctx_stats(all, reset:true) expected isError=true, got err=%v isErr=%v %s", err, rstErr, stRstT)
	}
	prgT, _, prgW, prgM, err := must("ctx_purge", kv{"cwd": fixtureDir, "scope": "session"}, "")
	if err != nil || prgT == "" {
		return nil, fmt.Errorf("ctx_purge failed: %v", err)
	}

	ui, err := startMCP("agy-dart_context_ui", bin, env, fixtureDir, "mcp", "context")
	if err != nil {
		return nil, err
	}
	defer ui.killIfLive()
	if _, _, _, err := ui.handshake("verify-agy-dart-ui-res", kv{"extensions": kv{"io.modelcontextprotocol/ui": kv{"mimeTypes": []string{"text/html;profile=mcp-app"}}}}); err != nil {
		return nil, err
	}
	rl, _, _, err := ui.request("resources/list", kv{})
	if err != nil || !strings.Contains(string(rl), "ui://agy-dart/diagnostics.html") {
		return nil, fmt.Errorf("resources/list missing ui://agy-dart/diagnostics.html: %v", err)
	}
	rrRaw, _, _, err := ui.request("resources/read", kv{"uri": "ui://agy-dart/diagnostics.html"})
	if err != nil {
		return nil, err
	}
	var rr struct {
		Result struct {
			Contents []struct {
				Text string `json:"text"`
			} `json:"contents"`
		} `json:"result"`
	}
	if err := json.Unmarshal(rrRaw, &rr); err != nil {
		return nil, err
	}
	html := ""
	if len(rr.Result.Contents) > 0 {
		html = rr.Result.Contents[0].Text
	}
	if err := assert(strings.Contains(html, "agy-dart-diagnostics") && !strings.Contains(html, "__AGY_DART_VERSION__"), "resources/read HTML or __AGY_DART_VERSION__ check"); err != nil {
		return nil, err
	}
	if sv, _ := srv["version"].(string); sv != "" {
		if err := assert(strings.Contains(html, fmt.Sprintf(`"version":%q`, sv)) || strings.Contains(html, sv), "resources/read missing server version "+sv); err != nil {
			return nil, err
		}
	}
	uiSL, _, err := ui.closeAndCheck()
	if err != nil {
		return nil, err
	}
	sl, mw, err := c.closeAndCheck()
	if err != nil {
		return nil, err
	}
	return kv{
		"status": "PASS", "stderrByteLength": sl + uiSL, "maxWireBytes": mw, "wireBudgetBytes": wireBudgetBytes,
		"isolatedDbPath": actualDB, "toolNames": names, "diagnosticsResource": "ui://agy-dart/diagnostics.html",
		"calls": kv{
			"initialize": kv{"elapsedMs": im, "wireBytes": iw, "serverInfo": srv}, "toolsList": kv{"elapsedMs": lm, "wireBytes": lw, "count": len(names)},
			"ctx_doctor": callRec(docM, docW, docT), "ctx_index": callRec(idxM, idxW, idxT), "ctx_search": callRec(srchM, srchW, srchT),
			"ctx_execute": callRec(execM, execW, execT), "ctx_batch": callRec(batM, batW, batT), "ctx_resume": callRec(resM, resW, resT),
			"outputBalances": balances, "ctx_stats": callRec(stM, stW, stT), "ctx_stats_all": kv{"preview": pv(stAllT)}, "ctx_stats_app": kv{"preview": pv(stAppT)},
			"ctx_stats_all_reset_er": kv{"isError": rstErr, "preview": pv(stRstT)}, "ctx_purge": callRec(prgM, prgW, prgT),
		},
	}, nil
}

func runHook(bin, sub string, env []string, dir string, payload any) (kv, int, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, 0, err
	}
	outB, errB, err := runCmd(bin, env, dir, string(raw), "hook", sub)
	if err != nil || errB.Len() != 0 {
		return nil, errB.Len(), fmt.Errorf("hook %s failed: err=%v stderr=%dB %q", sub, err, errB.Len(), errB.String())
	}
	var out kv
	if err := json.Unmarshal(bytes.TrimSpace(outB.Bytes()), &out); err != nil {
		return nil, 0, fmt.Errorf("hook %s invalid JSON %q: %w", sub, outB.String(), err)
	}
	return out, 0, nil
}

func driveLifecycleHooks(bin, tmpDir, fixtureDir string) (kv, error) {
	agents := filepath.Join(fixtureDir, "AGENTS.md")
	_ = os.WriteFile(agents, []byte("# verify rules\n"), 0o644)
	_ = os.WriteFile(filepath.Join(fixtureDir, "big.log"), bytes.Repeat([]byte("log entry line 1234567890\n"), 1400), 0o644)
	lines := make([]string, 1000)
	for i := range lines {
		lines[i] = fmt.Sprintf("line %04d: dedup check", i+1)
	}
	longFile := filepath.Join(fixtureDir, "long1000.txt")
	if err := os.WriteFile(longFile, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		return nil, err
	}
	docsDir := filepath.Join(tmpDir, "docs-only")
	_ = os.MkdirAll(docsDir, 0o755)
	_ = os.WriteFile(filepath.Join(docsDir, "notes.txt"), []byte("plain notes\n"), 0o644)

	hookEnv := func(lbl string) ([]string, string) {
		db := filepath.Join(tmpDir, "hook-"+lbl+".db")
		return isolatedEnv(filepath.Join(tmpDir, "home"), db, filepath.Join(tmpDir, "hook-"+lbl+"-cfg.json"),
			"AGY_DART_DISABLE_STALL_WATCHDOG=1", "AGY_DART_DISABLE_CLI_FILTER=1", "AGY_DART_DISABLE_TTL_DESKTOP_NOTIFY=1"), db
	}
	missing := filepath.Join(fixtureDir, "missing.log")
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		return nil, fmt.Errorf("expected missing fixture %s: %v", missing, err)
	}
	results := kv{}
	for _, tc := range []struct {
		n, tool, want string
		args          kv
		noDB          bool
	}{
		{"compound_and_cat_deny", "run_command", "deny", kv{"CommandLine": "echo hi && cat big.log"}, false},
		{"nested_bash_c_cat_deny", "run_command", "deny", kv{"CommandLine": `bash -c "cat big.log"`}, false},
		{"braced_block_cat_deny", "run_command", "deny", kv{"CommandLine": "{ cat big.log; }"}, false},
		{"comma_list_cat_deny", "run_command", "deny", kv{"CommandLine": "Get-Content med.txt,med2.txt"}, false},
		{"var_target_cat_deny", "run_command", "deny", kv{"CommandLine": "cat $f"}, false},
		{"backtick_target_cat_deny", "run_command", "deny", kv{"CommandLine": "cat my` file.txt"}, false},
		{"nested_summary_allow", "run_command", "allow", kv{"CommandLine": `Get-ChildItem | ForEach-Object { Get-Content $_.FullName } | Measure-Object`}, false},
		{"sibling_summary_deny", "run_command", "deny", kv{"CommandLine": `Get-ChildItem | ForEach-Object { Get-Content $_.FullName }; Write-Output ok | Measure-Object`}, false},
		{"unset_env_sensitive_deny", "run_command", "deny", kv{"CommandLine": `Get-Content "$env:APPDATA\.env"`}, false},
		{"unset_env_missing_deny", "run_command", "deny", kv{"CommandLine": `Get-Content "%APPDATA%\missing.log"`}, false},
		{"missing_absolute_allow", "run_command", "allow", kv{"CommandLine": `Get-Content "` + missing + `"`}, false},
		{"paged_head_allow", "run_command", "allow", kv{"CommandLine": "echo hi && cat big.log | head -n 50"}, false},
		{"agents_md_allow_zero_sqlite", "read_file", "allow", kv{"Path": agents}, true},
		{"read_byte_offset_bypass_allow", "read_file", "allow", kv{"Path": longFile, "ByteOffset": 100}, false},
		{"read_inverted_range_bypass_allow", "read_file", "allow", kv{"Path": longFile, "StartLine": 5, "EndLine": 2}, false},
	} {
		env, db := hookEnv(tc.n)
		if strings.HasPrefix(tc.n, "unset_env_") {
			clean := env[:0]
			for _, entry := range env {
				key, _, _ := strings.Cut(entry, "=")
				if !strings.EqualFold(key, "APPDATA") {
					clean = append(clean, entry)
				}
			}
			env = clean
		}
		out, sl, err := runHook(bin, "pre-tool-use", env, fixtureDir, kv{"conversationId": "verify-" + tc.n, "cwd": fixtureDir, "toolCall": kv{"name": tc.tool, "args": tc.args}})
		if err != nil || out["decision"] != tc.want {
			return nil, fmt.Errorf("%s: err=%v got=%v want=%q", tc.n, err, out["decision"], tc.want)
		}
		if tc.noDB {
			if _, e := os.Stat(db); !os.IsNotExist(e) {
				return nil, fmt.Errorf("%s created DB %s", tc.n, db)
			}
		}
		results[tc.n] = kv{"exitCode": 0, "stderrByteLength": sl, "stdout": out, "args": tc.args}
	}

	ddEnv, _ := hookEnv("read_dedup_800")
	dd := func(args kv) (kv, error) {
		o, _, e := runHook(bin, "pre-tool-use", ddEnv, fixtureDir, kv{"conversationId": "verify-read-dedup-800", "cwd": fixtureDir, "toolCall": kv{"name": "read_file", "args": args}})
		return o, e
	}
	d1, err := dd(kv{"Path": longFile})
	if err != nil || d1["decision"] != "allow" {
		return nil, fmt.Errorf("dedup800 #1: %v %v", err, d1)
	}
	d2, err := dd(kv{"Path": longFile})
	if r, _ := d2["reason"].(string); err != nil || d2["decision"] != "deny" || !strings.Contains(r, "lines 1..800") {
		return nil, fmt.Errorf("dedup800 #2 want deny lines 1..800: %v %v", err, d2)
	}
	d3, err := dd(kv{"Path": longFile, "StartLine": 801})
	if err != nil || d3["decision"] != "allow" {
		return nil, fmt.Errorf("dedup800 StartLine=801: %v %v", err, d3)
	}
	results["read_dedup_800_cap"] = kv{"exitCode": 0, "stderrByteLength": 0, "first": d1, "second": d2, "page801": d3}

	for _, s := range []struct {
		lbl, sub, dir string
		pay           kv
		noDB          bool
		chk           func(kv) error
	}{
		{"stop_no_db", "stop", fixtureDir, kv{"conversationId": "verify-stop", "terminationReason": "COMPLETED"}, true, func(o kv) error {
			_, hr := o["reason"]
			return assert(o["decision"] == "allow" && !hr, fmt.Sprintf("stop bad %v", o))
		}},
		{"session_start", "session-start", fixtureDir, kv{"conversationId": "verify-ss", "cwd": fixtureDir}, false, func(o kv) error {
			st, ok := o["injectSteps"].([]any)
			return assert(ok && len(st) > 0, fmt.Sprintf("session-start no injectSteps %v", o))
		}},
		{"session_start_docs_only", "session-start", docsDir, kv{"conversationId": "verify-ss-docs", "cwd": docsDir}, false, func(o kv) error {
			return assert(len(o) == 0, fmt.Sprintf("session-start docs-only want {}, got %v", o))
		}},
		{"post_tool_use", "post-tool-use", fixtureDir, kv{"conversationId": "verify-ptu", "cwd": fixtureDir, "toolCall": kv{"name": "read_file", "args": kv{"Path": agents}}}, false, func(o kv) error {
			return assert(len(o) == 0, fmt.Sprintf("post-tool-use want {}, got %v", o))
		}},
		{"pre_invocation", "pre-invocation", fixtureDir, kv{"conversationId": "verify-pi", "cwd": fixtureDir}, false, func(o kv) error {
			return assert(len(o) == 0, fmt.Sprintf("pre-invocation want {}, got %v", o))
		}},
	} {
		env, db := hookEnv(s.lbl)
		out, sl, err := runHook(bin, s.sub, env, s.dir, s.pay)
		if err != nil {
			return nil, err
		}
		if err := s.chk(out); err != nil {
			return nil, err
		}
		if s.noDB {
			if _, e := os.Stat(db); !os.IsNotExist(e) {
				return nil, fmt.Errorf("%s created DB %s", s.lbl, db)
			}
		}
		results[s.lbl] = kv{"exitCode": 0, "stderrByteLength": sl, "stdout": out}
	}

	foEnv, _ := hookEnv("fail_open")
	foOut, foErr, err := runCmd(bin, foEnv, fixtureDir, "{bad-json", "hook", "pre-tool-use")
	if err != nil || foErr.Len() != 0 || strings.TrimSpace(foOut.String()) != "{}" {
		return nil, fmt.Errorf("fail_open bad: err=%v out=%q err=%q", err, foOut.String(), foErr.String())
	}
	results["fail_open"] = kv{"exitCode": 0, "stderrByteLength": 0, "stdout": "{}"}

	cfEnv, _ := hookEnv("cli_filter")
	cfOut, cfErr, err := runCmd(bin, cfEnv, fixtureDir, "", "cli-filter", "--rule", "generic", "--b64", "b:"+base64.RawURLEncoding.EncodeToString([]byte("echo cli-filter-verify-ok")))
	if err != nil || !strings.Contains(cfOut.String(), "cli-filter-verify-ok") || cfOut.Len() > wireBudgetBytes {
		return nil, fmt.Errorf("cli-filter bad: err=%v out=%q stderr=%q", err, cfOut.String(), cfErr.String())
	}
	results["cli_filter"] = kv{"exitCode": 0, "stdout": strings.TrimSpace(cfOut.String())}

	exitScript := "sh -c 'exit 7'"
	if runtime.GOOS == "windows" {
		exitScript = "cmd /c exit 7"
	}
	ceEnv, _ := hookEnv("cli_filter_exit")
	_, _, ceErr := runCmd(bin, ceEnv, fixtureDir, "", "cli-filter", "--rule", "generic", "--b64", "b:"+base64.RawURLEncoding.EncodeToString([]byte(exitScript)))
	var ee *exec.ExitError
	if err := assert(errors.As(ceErr, &ee) && ee.ExitCode() == 7, fmt.Sprintf("cli-filter exit got %v want 7", ceErr)); err != nil {
		return nil, err
	}
	results["cli_filter_exit_code"] = kv{"exitCode": ee.ExitCode()}
	return kv{"status": "PASS", "cases": results}, nil
}

func doReq(client *http.Client, method, url, host, body string, hdrs map[string]string) (int, http.Header, []byte, error) {
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req, _ := http.NewRequest(method, url, r)
	req.Host = host
	for k, v := range hdrs {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, nil, err
	}
	b, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	return resp.StatusCode, resp.Header, b, nil
}

func driveSidecarMode(bin string, env []string, dir, mode, tokHdr, tokVal string, wantNoTok int) (kv, error) {
	cmd := exec.Command(bin, "sidecar")
	cmd.Dir, cmd.Env = dir, env
	outR, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	var errBuf bytes.Buffer
	cmd.Stderr = &errBuf
	if err := cmd.Start(); err != nil {
		return nil, err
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
			ln := sc.Text()
			if m := urlRe.FindString(ln); m != "" {
				ch <- m
				return
			}
			if m := listenRe.FindStringSubmatch(ln); len(m) >= 2 {
				ch <- "http://" + m[1]
				return
			}
		}
		close(ch)
	}()
	var base string
	select {
	case base = <-ch:
	case <-time.After(10 * time.Second):
		return nil, fmt.Errorf("sidecar (%s) timeout stderr=%q", mode, errBuf.String())
	}
	if base == "" {
		return nil, fmt.Errorf("sidecar (%s) exited early stderr=%q", mode, errBuf.String())
	}
	cl := &http.Client{Timeout: 5 * time.Second}
	rc, _, rb, err := doReq(cl, "GET", base+"/", "", "", nil)
	if err != nil || rc != 200 {
		return nil, fmt.Errorf("sidecar (%s) GET / status=%d err=%v", mode, rc, err)
	}
	if tokVal == "" {
		m := regexp.MustCompile(`<meta[^>]+name=["']agy-dart-token["'][^>]+content=["']([^"']+)["']`).FindStringSubmatch(string(rb))
		if len(m) < 2 {
			return nil, fmt.Errorf("sidecar (%s) missing agy-dart-token", mode)
		}
		tokVal = m[1]
	}
	auth := map[string]string{tokHdr: tokVal, "Content-Type": "application/json"}
	nt, _, _, err := doReq(cl, "POST", base+"/api/stats", "", "{}", nil)
	if err != nil || nt != wantNoTok {
		return nil, fmt.Errorf("sidecar (%s) unauth status=%d want=%d err=%v", mode, nt, wantNoTok, err)
	}
	okC, _, sb, err := doReq(cl, "POST", base+"/api/stats", "", "{}", auth)
	if err != nil || okC != 200 {
		return nil, fmt.Errorf("sidecar (%s) auth status=%d err=%v %s", mode, okC, err, sb)
	}
	for _, sc := range []string{"app", "lifetime"} {
		c, _, b, err := doReq(cl, "POST", base+"/api/stats", "", fmt.Sprintf(`{"scope":%q}`, sc), auth)
		var p kv
		if err != nil || c != 200 || json.Unmarshal(b, &p) != nil {
			return nil, fmt.Errorf("sidecar (%s) scope=%s status=%d err=%v", mode, sc, c, err)
		}
		if err := assertNetROIObj(p["netRoi"], fmt.Sprintf("sidecar(%s) scope=%s", mode, sc)); err != nil {
			return nil, err
		}
	}
	gRes := kv{}
	for _, g := range []struct {
		k, m, p, h string
		hdr        map[string]string
	}{
		{"badHostStatus", "GET", "/", "evil.example.com", nil},
		{"badOriginStatus", "POST", "/api/stats", "", map[string]string{"Origin": "http://evil.example.com", tokHdr: tokVal, "Content-Type": "application/json"}},
		{"badRefererStatus", "POST", "/api/stats", "", map[string]string{"Referer": "http://evil.example.com/page", tokHdr: tokVal, "Content-Type": "application/json"}},
		{"crossSiteStatus", "POST", "/api/stats", "", map[string]string{"Sec-Fetch-Site": "cross-site", tokHdr: tokVal, "Content-Type": "application/json"}},
	} {
		c, _, _, err := doReq(cl, g.m, base+g.p, g.h, "{}", g.hdr)
		if err != nil || c != 403 {
			return nil, fmt.Errorf("sidecar (%s) %s=%d want=403 err=%v", mode, g.k, c, err)
		}
		gRes[g.k] = c
	}
	fc, fh, _, err := doReq(cl, "GET", base+"/ui/favicon.svg", "", "", nil)
	wantInst := "standalone/"
	if mode == "sidecar-app" {
		wantInst = "hosted/"
	}
	inst := fh.Get("X-Agy-Dart-Instance")
	if err != nil || fc != 200 || !strings.HasPrefix(inst, wantInst) {
		return nil, fmt.Errorf("sidecar (%s) favicon=%d inst=%q want=%q", mode, fc, inst, wantInst)
	}
	qt := 0
	if mode == "sidecar-app" {
		c, _, _, err := doReq(cl, "POST", base+"/api/stats?token="+tokVal, "", "{}", map[string]string{"Content-Type": "application/json"})
		if err != nil || c != 200 {
			return nil, fmt.Errorf("sidecar (%s) ?token= status=%d err=%v", mode, c, err)
		}
		qt = c
	}
	if err := assert(errBuf.Len() == 0, fmt.Sprintf("sidecar (%s) stderr %d B: %q", mode, errBuf.Len(), errBuf.String())); err != nil {
		return nil, err
	}
	return kv{
		"status": "PASS", "mode": mode, "baseUrl": base, "rootStatus": rc, "noTokenStatus": nt, "authedStatus": okC, "queryTokenStatus": qt,
		"badHostStatus": gRes["badHostStatus"], "badOriginStatus": gRes["badOriginStatus"], "badRefererStatus": gRes["badRefererStatus"],
		"crossSiteStatus": gRes["crossSiteStatus"], "faviconStatus": fc, "faviconInstanceHeader": inst, "stderrByteLength": 0,
	}, nil
}

func driveSidecars(bin, tmpDir string) (kv, error) {
	appHome, stdHome := filepath.Join(tmpDir, "sidecar-app-home"), filepath.Join(tmpDir, "sidecar-std-home")
	_ = os.MkdirAll(appHome, 0o755)
	_ = os.MkdirAll(stdHome, 0o755)
	appEnv := isolatedEnv(appHome, filepath.Join(tmpDir, "sidecar-app.db"), filepath.Join(tmpDir, "sidecar-app-cfg.json"),
		"ANTIGRAVITY_LS_ADDRESS=127.0.0.1:19999", "ANTIGRAVITY_CSRF_TOKEN=verify-csrf",
		"ANTIGRAVITY_SIDECAR_WEB_PORT=0", "ANTIGRAVITY_SIDECAR_UI_TOKEN=verify-ui-tok",
		"AGY_DART_DISABLE_POPOUT_SPAWN=1", "AGY_DART_DISABLE_LIVENESS_GUARD=1")
	appRes, err := driveSidecarMode(bin, appEnv, appHome, "sidecar-app", "X-Sidecar-Token", "verify-ui-tok", 401)
	if err != nil {
		return nil, err
	}
	stdEnv := isolatedEnv(stdHome, filepath.Join(tmpDir, "sidecar-std.db"), filepath.Join(tmpDir, "sidecar-std-cfg.json"),
		"PORT=0", "AGY_DART_DISABLE_LIVENESS_GUARD=1", "AGY_DART_DISABLE_POPOUT_SPAWN=1")
	stdRes, err := driveSidecarMode(bin, stdEnv, stdHome, "standalone", "X-Agy-Dart-Token", "", 403)
	if err != nil {
		return nil, err
	}
	return kv{"status": "PASS", "sidecarApp": appRes, "standalone": stdRes}, nil
}

func runCLIJSON(bin string, env []string, dir string, args ...string) (kv, error) {
	out, errB, err := runCmd(bin, env, dir, "", args...)
	if err != nil {
		return nil, fmt.Errorf("agy-dart %v failed: %w stderr=%q out=%q", args, err, errB.String(), out.String())
	}
	var parsed kv
	if err := json.Unmarshal(bytes.TrimSpace(out.Bytes()), &parsed); err != nil {
		return nil, fmt.Errorf("agy-dart %v invalid JSON: %w", args, err)
	}
	return parsed, nil
}

func hasCoexistKind(rep kv, want string) bool {
	items, _ := rep["coexistenceWarnings"].([]any)
	for _, it := range items {
		if m, ok := it.(kv); ok && m["kind"] == want {
			return true
		}
	}
	return false
}

func driveAuditAndInstaller(bin, workspace, tmpDir string) (kv, error) {
	instHome := filepath.Join(tmpDir, "inst-home")
	_ = os.MkdirAll(instHome, 0o755)
	env := isolatedEnv(instHome, filepath.Join(tmpDir, "inst.db"), filepath.Join(tmpDir, "inst-cfg.json"))

	prefixBudget, err := runCLIJSON(bin, env, workspace, "audit", "prefix-budget", "--json")
	if err != nil {
		return nil, err
	}
	cs, ok := prefixBudget["configuredStartup"].(kv)
	if err := assert(ok, "prefix-budget missing configuredStartup"); err != nil {
		return nil, err
	}
	for _, k := range []string{"lazyBytes", "lazyTokens", "fastEagerBytes", "fastEagerTokens", "eagerBytes", "eagerTokens"} {
		if _, exists := cs[k]; !exists {
			return nil, fmt.Errorf("configuredStartup missing %s", k)
		}
	}

	fakeFast := filepath.Join(instHome, ".gemini", "config", "plugins", "agy-fast")
	_ = os.MkdirAll(fakeFast, 0o755)
	_ = os.WriteFile(filepath.Join(fakeFast, "plugin.json"), []byte(`{"name":"agy-fast","version":"1.0.0"}`), 0o644)
	cacheAudit, err := runCLIJSON(bin, env, workspace, "audit", "cache", "--workspace", workspace, "--no-live", "--json")
	if err != nil {
		return nil, err
	}
	const wantKind = "duplicate_fast_mcp_and_session_start"
	if err := assert(hasCoexistKind(cacheAudit, wantKind), "audit cache missing "+wantKind); err != nil {
		return nil, err
	}
	installRes, err := runCLIJSON(bin, env, instHome, "install", "--target", "agy", "--json")
	if err != nil {
		return nil, err
	}
	coexistDoc, err := runCLIJSON(bin, env, instHome, "doctor", "--target", "agy", "--json")
	if err != nil {
		return nil, err
	}
	if err := assert(hasCoexistKind(coexistDoc, wantKind), "doctor missing "+wantKind); err != nil {
		return nil, err
	}
	if err := os.RemoveAll(fakeFast); err != nil {
		return nil, err
	}

	harnessAudit, err := runCLIJSON(bin, env, workspace, "audit", "harness", "--workspace", workspace, "--workspace-only", "--json")
	if err != nil {
		return nil, err
	}
	brainDir := filepath.Join(tmpDir, "brain")
	_ = os.MkdirAll(brainDir, 0o755)
	retroAudit, err := runCLIJSON(bin, env, workspace, "audit", "retro", "--days", "14", "--brain-root", brainDir, "--format", "json")
	if err != nil {
		return nil, err
	}
	mcpCfg, err := runCLIJSON(bin, env, instHome, "mcp-config", "--host", "generic", "--profile", "readonly", "--schema-compat", "minimal")
	if err != nil {
		return nil, err
	}
	swOut, swErr, err := runCmd(bin, env, instHome, "", "swarm-brief")
	if err != nil || swErr.Len() != 0 || len(strings.TrimSpace(swOut.String())) == 0 {
		return nil, fmt.Errorf("swarm-brief failed: %v stderr=%q", err, swErr.String())
	}
	doctorRes, err := runCLIJSON(bin, env, instHome, "doctor", "--target", "agy", "--json")
	if err != nil {
		return nil, err
	}
	if okVal, _ := doctorRes["ok"].(bool); !okVal {
		return nil, fmt.Errorf("doctor not ok: %v", doctorRes)
	}
	uninstallRes, err := runCLIJSON(bin, env, instHome, "uninstall", "--target", "agy", "--json")
	if err != nil {
		return nil, err
	}
	return kv{
		"status": "PASS", "prefixBudget": prefixBudget, "cacheAudit": cacheAudit, "coexistDoctor": coexistDoc,
		"harnessAudit": harnessAudit, "retroAudit": retroAudit, "mcpConfig": mcpCfg, "swarmBriefSize": swOut.Len(),
		"install": installRes, "doctor": doctorRes, "uninstall": uninstallRes,
	}, nil
}

func writeJSON(dir, prefix, suffix string, data any) (string, error) {
	target := filepath.Join(dir, prefix+"--"+suffix+".json")
	b, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		return "", err
	}
	return target, os.WriteFile(target, append(b, '\n'), 0o644)
}

func run() error {
	opts, err := parseFlags()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(opts.evidenceDir, 0o755); err != nil {
		return err
	}
	tmpDir, err := os.MkdirTemp("", "agy-verify-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()
	homeDir, fixtureDir := filepath.Join(tmpDir, "home"), filepath.Join(tmpDir, "fixture")
	_ = os.MkdirAll(homeDir, 0o755)
	_ = os.MkdirAll(fixtureDir, 0o755)
	dbPath, cfgPath := filepath.Join(tmpDir, "context.db"), filepath.Join(tmpDir, "config.json")
	cfgB, _ := json.MarshalIndent(map[string]string{"dbPath": dbPath}, "", "  ")
	if err := os.WriteFile(cfgPath, append(cfgB, '\n'), 0o644); err != nil {
		return err
	}
	_ = os.WriteFile(filepath.Join(fixtureDir, "sample.js"), []byte("export function verifyTargetSymbol(input) {\n  const normalized = String(input || '').trim();\n  return { ok: normalized.length > 0, value: normalized };\n}\n"), 0o644)
	_ = os.WriteFile(filepath.Join(fixtureDir, "sample.md"), []byte("# Verify Fixture Document\n\n## Isolated FTS5 Section\n\nUnique verification token: agyDartVerifyToken.\n"), 0o644)
	bin, err := buildBinary(opts.workspace, tmpDir)
	if err != nil {
		return err
	}
	env := isolatedEnv(homeDir, dbPath, cfgPath)
	verR, err := verifyVersion(bin, env, fixtureDir)
	if err != nil {
		return err
	}
	fastR, err := driveFastServer(bin, env, fixtureDir)
	if err != nil {
		return err
	}
	ctxR, err := driveContextServer(bin, env, fixtureDir, tmpDir, dbPath)
	if err != nil {
		return err
	}
	hookR, err := driveLifecycleHooks(bin, tmpDir, fixtureDir)
	if err != nil {
		return err
	}
	scR, err := driveSidecars(bin, tmpDir)
	if err != nil {
		return err
	}
	cliR, err := driveAuditAndInstaller(bin, opts.workspace, tmpDir)
	if err != nil {
		return err
	}
	var files []string
	for _, it := range []struct {
		s string
		d any
	}{
		{"version", verR}, {"mcp-fast", fastR}, {"mcp-context", ctxR},
		{"lifecycle-hooks", hookR}, {"sidecar", scR}, {"cli-audit-installer", cliR},
	} {
		f, err := writeJSON(opts.evidenceDir, opts.prefix, it.s, it.d)
		if err != nil {
			return err
		}
		files = append(files, f)
	}
	head := ""
	if out, err := exec.Command("git", "-C", opts.workspace, "rev-parse", "HEAD").Output(); err == nil {
		head = strings.TrimSpace(string(out))
	}
	sf, err := writeJSON(opts.evidenceDir, opts.prefix, "summary", kv{
		"status": "PASS", "timestamp": time.Now().UTC().Format(time.RFC3339), "headSha": head,
		"goVersion": runtime.Version(), "workspace": opts.workspace, "isolatedTmpDir": tmpDir, "evidenceFiles": files,
	})
	if err != nil {
		return err
	}
	files = append(files, sf)
	out, _ := json.MarshalIndent(kv{
		"status": "PASS", "evidenceDir": opts.evidenceDir, "files": files,
		"fastMaxWireBytes": fastR["maxWireBytes"], "contextMaxWireBytes": ctxR["maxWireBytes"], "stderrBytesTotal": 0,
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
