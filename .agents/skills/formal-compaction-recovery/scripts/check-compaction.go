// Real-binary compaction recovery checker for agy-dart.
//
// Drives the compiled agy-dart binary (hook pre-invocation, hook pre-tool-use,
// hook post-tool-use, hook stop, and mcp context ctx_resume) inside an isolated
// temp directory (redirecting HOME, USERPROFILE, AGY_DART_DB_PATH, and
// AGY_DART_CONFIG_PATH) across deterministic edge scenarios and a seeded
// randomized trace.
//
// Usage:
//
//	go run .agents/skills/formal-compaction-recovery/scripts/check-compaction.go [--seed N] [--steps N] [--bin <agy-dart>] [--workspace <repo>] [--keep]
//
// Exit codes: 0 all checks passed, 1 one or more safety invariants violated, 2 setup/parse error.
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

const maxMCPWireBytes = 8800

type mulberry32 struct {
	state uint32
}

func (m *mulberry32) nextInt(n int) int {
	if n <= 1 {
		return 0
	}
	m.state += 0x6d2b79f5
	t := m.state
	t = (t ^ (t >> 15)) * (t | 1)
	t ^= t + (t^(t>>7))*(t|61)
	f := float64(t^(t>>14)) / 4294967296.0
	idx := int(f * float64(n))
	if idx >= n {
		idx = n - 1
	}
	return idx
}

func binaryName() string {
	if runtime.GOOS == "windows" {
		return "agy-dart.exe"
	}
	return "agy-dart"
}

func isolatedEnv(homeDir, dbPath, cfgPath string, extra map[string]string) []string {
	exactSkip := map[string]bool{
		"HOME": true, "USERPROFILE": true, "HOMEDRIVE": true, "HOMEPATH": true, "PORT": true,
	}
	prefixSkip := []string{"ANTIGRAVITY_", "AGY_DART_", "SIDECAR_"}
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
	for k, v := range extra {
		out = append(out, k+"="+v)
	}
	return out
}

type hookResult struct {
	exitCode int
	stdout   string
	stderr   string
	parsed   map[string]any
}

func runHook(bin, event string, payload map[string]any, env []string, dir string) (hookResult, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return hookResult{}, fmt.Errorf("marshal %s payload: %w", event, err)
	}
	cmd := exec.Command(bin, "hook", event)
	cmd.Dir = dir
	cmd.Env = env
	cmd.Stdin = bytes.NewReader(raw)
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	runErr := cmd.Run()
	code := 0
	if runErr != nil {
		if ee, ok := runErr.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else {
			return hookResult{}, fmt.Errorf("exec hook %s: %w", event, runErr)
		}
	}
	res := hookResult{
		exitCode: code,
		stdout:   outBuf.String(),
		stderr:   errBuf.String(),
	}
	trimmed := strings.TrimRight(res.stdout, "\r\n")
	if strings.Contains(trimmed, "\n") {
		return res, fmt.Errorf("hook %s emitted multiple stdout lines: %q", event, res.stdout)
	}
	if trimmed != "" {
		if err := json.Unmarshal([]byte(trimmed), &res.parsed); err != nil {
			return res, fmt.Errorf("hook %s stdout is not valid JSON (%q): %w", event, trimmed, err)
		}
	}
	return res, nil
}

func assertHookWire(event string, r hookResult) error {
	if r.exitCode != 0 {
		return fmt.Errorf("hook %s exited %d (expected 0)", event, r.exitCode)
	}
	if len(r.stderr) != 0 {
		return fmt.Errorf("hook %s wrote %d bytes to stderr (expected 0): %q", event, len(r.stderr), r.stderr)
	}
	if r.parsed == nil {
		return fmt.Errorf("hook %s emitted empty JSON object", event)
	}
	return nil
}

type anchorInspection struct {
	isAnchor bool
	isAlert  bool
	text     string
	hasMeta  bool
	userMD   string
}

func inspectPreInvocation(m map[string]any) (anchorInspection, error) {
	rawSteps, ok := m["injectSteps"]
	if !ok || rawSteps == nil {
		return anchorInspection{}, nil
	}
	steps, ok := rawSteps.([]any)
	if !ok || len(steps) == 0 {
		return anchorInspection{}, fmt.Errorf("injectSteps is not a non-empty array: %v", rawSteps)
	}
	if len(steps) != 1 {
		return anchorInspection{}, fmt.Errorf("expected 1 injectStep, got %d", len(steps))
	}
	stepObj, ok := steps[0].(map[string]any)
	if !ok {
		return anchorInspection{}, fmt.Errorf("injectSteps[0] is not object: %v", steps[0])
	}
	sm, ok := stepObj["systemMessage"].(map[string]any)
	if !ok {
		return anchorInspection{}, fmt.Errorf("injectSteps[0].systemMessage missing: %v", stepObj)
	}
	text, _ := sm["systemMessage"].(string)
	metaRaw, hasMeta := sm["metadata"]
	var userMD string
	if hasMeta {
		if mm, ok := metaRaw.(map[string]any); ok {
			userMD, _ = mm["user_markdown"].(string)
		}
	}
	ins := anchorInspection{
		text:    text,
		hasMeta: hasMeta,
		userMD:  userMD,
	}
	if text != "" {
		ins.isAnchor = true
	} else if hasMeta && userMD != "" {
		ins.isAlert = true
	}
	return ins, nil
}

type mcpClient struct {
	cmd    *exec.Cmd
	inW    io.WriteCloser
	outR   *bufio.Scanner
	errBuf bytes.Buffer
	nextID int
}

func startContextMCP(bin string, env []string, dir string) (*mcpClient, error) {
	cmd := exec.Command(bin, "mcp", "context")
	cmd.Dir = dir
	cmd.Env = append(env, "ANTIGRAVITY_WORKSPACE_ROOT="+dir)
	inW, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	outR, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	c := &mcpClient{cmd: cmd, inW: inW}
	cmd.Stderr = &c.errBuf
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	sc := bufio.NewScanner(outR)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	c.outR = sc

	if _, _, err := c.request("initialize", map[string]any{
		"protocolVersion": "2024-11-05",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "check-compaction", "version": "1.0.0"},
	}); err != nil {
		_ = c.close()
		return nil, err
	}
	if err := c.notify("notifications/initialized", map[string]any{}); err != nil {
		_ = c.close()
		return nil, err
	}
	return c, nil
}

func (c *mcpClient) notify(method string, params any) error {
	b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
	_, err := c.inW.Write(append(b, '\n'))
	return err
}

func (c *mcpClient) request(method string, params any) (json.RawMessage, int, error) {
	c.nextID++
	b, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      c.nextID,
		"method":  method,
		"params":  params,
	})
	if _, err := c.inW.Write(append(b, '\n')); err != nil {
		return nil, 0, err
	}
	for {
		if !c.outR.Scan() {
			err := c.outR.Err()
			if err == nil {
				err = io.EOF
			}
			return nil, 0, fmt.Errorf("read %s: %w", method, err)
		}
		trimmed := bytes.TrimSpace(c.outR.Bytes())
		if len(trimmed) == 0 {
			continue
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
				return nil, 0, err
			}
			continue
		}
		return append([]byte(nil), trimmed...), len(trimmed), nil
	}
}

func (c *mcpClient) callResume(cwd, sessionID string) (map[string]any, int, error) {
	raw, wireLen, err := c.request("tools/call", map[string]any{
		"name":  "ctx_resume",
		"_meta": map[string]any{"conversationId": sessionID},
		"arguments": map[string]any{
			"cwd":       cwd,
			"sessionId": sessionID,
		},
	})
	if err != nil {
		return nil, wireLen, err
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
			IsError bool `json:"isError"`
		} `json:"result"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, wireLen, fmt.Errorf("unmarshal ctx_resume response: %w", err)
	}
	if resp.Error != nil {
		return nil, wireLen, fmt.Errorf("ctx_resume JSON-RPC error %d: %s", resp.Error.Code, resp.Error.Message)
	}
	if resp.Result.IsError {
		txt := ""
		if len(resp.Result.Content) > 0 {
			txt = resp.Result.Content[0].Text
		}
		return nil, wireLen, fmt.Errorf("ctx_resume tool error: %s", txt)
	}
	if len(resp.Result.Content) == 0 {
		return nil, wireLen, fmt.Errorf("ctx_resume returned empty content")
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(resp.Result.Content[0].Text), &parsed); err != nil {
		return nil, wireLen, fmt.Errorf("ctx_resume text is not valid JSON: %w", err)
	}
	if parsed["readOnly"] == true {
		return nil, wireLen, fmt.Errorf("ctx_resume returned a read-only result for the current session")
	}
	return parsed, wireLen, nil
}

func (c *mcpClient) close() error {
	_ = c.inW.Close()
	waitCh := make(chan error, 1)
	go func() { waitCh <- c.cmd.Wait() }()
	select {
	case err := <-waitCh:
		return err
	case <-time.After(3 * time.Second):
		if c.cmd.Process != nil {
			_ = c.cmd.Process.Kill()
		}
		<-waitCh
		return nil
	}
}

type scenarioEnv struct {
	bin     string
	root    string
	ws      string
	dbPath  string
	cfgPath string
	srcFile string
	env     []string
}

func newScenarioEnv(bin, parentDir, name string, extra map[string]string) (*scenarioEnv, error) {
	root := filepath.Join(parentDir, name)
	ws := filepath.Join(root, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		return nil, err
	}
	srcFile := filepath.Join(ws, "app.go")
	var sb strings.Builder
	sb.WriteString("package app\n\n")
	for i := 0; i < 160; i++ {
		fmt.Fprintf(&sb, "func Fn%03d() int { return %d }\n", i, i)
	}
	if err := os.WriteFile(srcFile, []byte(sb.String()), 0o644); err != nil {
		return nil, err
	}
	dbPath := filepath.Join(root, "context.db")
	cfgPath := filepath.Join(root, "config.json")
	vars := map[string]string{
		"AGY_DART_POST_COMPACT_AUTO_INJECT":   "1",
		"AGY_DART_READ_DEDUP":                 "1",
		"AGY_DART_READ_DEDUP_MIN_BYTES":       "100",
		"AGY_DART_IDLE_WAKEUP_GUARD":          "off",
		"AGY_DART_DISABLE_TTL_DESKTOP_NOTIFY": "1",
		"AGY_DART_DISABLE_STALL_WATCHDOG":     "1",
	}
	for k, v := range extra {
		vars[k] = v
	}
	return &scenarioEnv{
		bin:     bin,
		root:    root,
		ws:      ws,
		dbPath:  dbPath,
		cfgPath: cfgPath,
		srcFile: srcFile,
		env:     isolatedEnv(root, dbPath, cfgPath, vars),
	}, nil
}

func (s *scenarioEnv) seedModifiedFile(convID string) error {
	r, err := runHook(s.bin, "post-tool-use", map[string]any{
		"conversationId": convID,
		"cwd":            s.ws,
		"toolCall": map[string]any{
			"name": "edit_file",
			"args": map[string]any{"Path": s.srcFile},
		},
	}, s.env, s.ws)
	if err != nil {
		return err
	}
	return assertHookWire("post-tool-use", r)
}

func (s *scenarioEnv) preReadFile(convID, filePath string, stepIdx int) (string, string, error) {
	payload := map[string]any{
		"conversationId": convID,
		"cwd":            s.ws,
		"toolCall": map[string]any{
			"name": "read_file",
			"args": map[string]any{"Path": filePath},
		},
	}
	if stepIdx >= 0 {
		payload["stepIdx"] = stepIdx
	}
	r, err := runHook(s.bin, "pre-tool-use", payload, s.env, s.ws)
	if err != nil {
		return "", "", err
	}
	if err := assertHookWire("pre-tool-use", r); err != nil {
		return "", "", err
	}
	dec, _ := r.parsed["decision"].(string)
	reason, _ := r.parsed["reason"].(string)
	return dec, reason, nil
}

func (s *scenarioEnv) preRead(convID string, stepIdx int) (string, string, error) {
	return s.preReadFile(convID, s.srcFile, stepIdx)
}

// verifyDedupActive proves ReadDedup is enabled on a separate probe file so
// s.srcFile keeps bypass_armed=0 in file_reads.
func (s *scenarioEnv) verifyDedupActive(convID string) error {
	probe := filepath.Join(s.ws, "dedup_probe.go")
	if err := os.WriteFile(probe, []byte(strings.Repeat("package probe\n// line padding\n", 15)), 0o644); err != nil {
		return err
	}
	dec1, _, err := s.preReadFile(convID, probe, 0)
	if err != nil || dec1 != "allow" {
		return fmt.Errorf("dedup probe 1st read expected allow, got %q (err=%v)", dec1, err)
	}
	dec2, _, err := s.preReadFile(convID, probe, 0)
	if err != nil || dec2 != "deny" {
		return fmt.Errorf("dedup probe 2nd read expected deny, got %q (err=%v)", dec2, err)
	}
	return nil
}

func (s *scenarioEnv) preInv(convID, txPath string, invNum int, extra map[string]any) (anchorInspection, map[string]any, error) {
	payload := map[string]any{
		"conversationId": convID,
		"cwd":            s.ws,
		"invocationNum":  invNum,
	}
	if txPath != "" {
		payload["transcriptPath"] = txPath
	}
	for k, v := range extra {
		payload[k] = v
	}
	r, err := runHook(s.bin, "pre-invocation", payload, s.env, s.ws)
	if err != nil {
		return anchorInspection{}, nil, err
	}
	if err := assertHookWire("pre-invocation", r); err != nil {
		return anchorInspection{}, nil, err
	}
	ins, err := inspectPreInvocation(r.parsed)
	return ins, r.parsed, err
}

func checkColdBoundarySingleShot(bin, tmp string) error {
	s, err := newScenarioEnv(bin, tmp, "s1-cold-boundary", nil)
	if err != nil {
		return err
	}
	conv := "conv-s1"
	if err := s.seedModifiedFile(conv); err != nil {
		return err
	}
	if err := s.verifyDedupActive(conv); err != nil {
		return err
	}
	dec, _, err := s.preRead(conv, 1)
	if err != nil || dec != "allow" {
		return fmt.Errorf("initial read_file expected allow, got %q (err=%v)", dec, err)
	}

	tx := filepath.Join(s.root, "tx.jsonl")
	lines := strings.Join([]string{
		`{"type":"USER_INPUT","step_index":0,"created_at":"2026-01-01T00:00:00Z","content":"Never skip tests"}`,
		`{"type":"PLANNER_RESPONSE","step_index":1,"created_at":"2026-01-01T00:01:00Z","usage":{"input_tokens":140000,"output_tokens":200}}`,
		`{"type":"CHECKPOINT","step_index":2,"created_at":"2026-01-01T00:02:00Z","content":"# Resuming from a compaction\nSummary"}`,
	}, "\n") + "\n"
	if err := os.WriteFile(tx, []byte(lines), 0o644); err != nil {
		return err
	}

	// Mid-turn cold-boundary invocationNum=1 (v1.21.17 #30/#31) injects Anchor exactly once with 0 metadata.
	insMid, rawMid, err := s.preInv(conv, tx, 1, nil)
	if err != nil {
		return err
	}
	if !insMid.isAnchor || !strings.Contains(insMid.text, "[agy-dart post-compact anchor]") {
		return fmt.Errorf("mid-turn cold-boundary pre-invocation expected Anchor, got %v", rawMid)
	}
	if insMid.hasMeta {
		return fmt.Errorf("Anchor must have 0 metadata key, got %v", rawMid)
	}

	// Subsequent Turn-0 and mid-turn invocations for same episode must be deduplicated to {}.
	for _, invNum := range []int{0, 2} {
		insDup, rawDup, err := s.preInv(conv, tx, invNum, nil)
		if err != nil {
			return err
		}
		if insDup.isAnchor || len(rawDup) != 0 {
			return fmt.Errorf("duplicate invocationNum=%d pre-invocation emitted non-empty verdict (violates SingleShotAnchorPerEpisode): %v", invNum, rawDup)
		}
	}

	// Post-compact read_file must be ALLOWED (pre-compact file_reads must have been cleared).
	dec, reason, err := s.preRead(conv, 3)
	if err != nil {
		return err
	}
	if dec != "allow" {
		return fmt.Errorf("post-compact read_file falsely denied (violates NoStaleReadDedupAfterCompact): decision=%q reason=%q", dec, reason)
	}
	return nil
}

func checkConcurrentPreInvocationRace(bin, tmp string) error {
	s, err := newScenarioEnv(bin, tmp, "s2-concurrent-race", nil)
	if err != nil {
		return err
	}
	conv := "conv-s2"
	if err := s.seedModifiedFile(conv); err != nil {
		return err
	}
	tx := filepath.Join(s.root, "tx.jsonl")
	lines := strings.Join([]string{
		`{"type":"USER_INPUT","step_index":0,"created_at":"2026-01-01T00:00:00Z","content":"Never break single-shot"}`,
		`{"type":"CHECKPOINT","step_index":1,"created_at":"2026-01-01T00:01:00Z","content":"# Resuming from a compaction"}`,
	}, "\n") + "\n"
	if err := os.WriteFile(tx, []byte(lines), 0o644); err != nil {
		return err
	}

	const workers = 6
	startCh := make(chan struct{})
	var wg sync.WaitGroup
	anchors := make([]bool, workers)
	errs := make([]error, workers)

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-startCh
			ins, raw, err := s.preInv(conv, tx, 0, nil)
			if err != nil {
				errs[idx] = err
				return
			}
			if ins.isAnchor && ins.hasMeta {
				errs[idx] = fmt.Errorf("worker %d anchor had metadata: %v", idx, raw)
				return
			}
			anchors[idx] = ins.isAnchor
		}(i)
	}
	close(startCh)
	wg.Wait()

	count := 0
	for i := 0; i < workers; i++ {
		if errs[i] != nil {
			return errs[i]
		}
		if anchors[i] {
			count++
		}
	}
	if count != 1 {
		return fmt.Errorf("concurrent Turn-0 pre-invocation emitted %d anchors across %d workers (expected exact 1)", count, workers)
	}
	return nil
}

func checkStopHookWireInvariant(bin, tmp string) error {
	s, err := newScenarioEnv(bin, tmp, "s3-stop-wire", map[string]string{
		"AGY_DART_STALL_WATCHDOG": "1",
	})
	if err != nil {
		return err
	}
	tx := filepath.Join(s.root, "tx.jsonl")
	_ = os.WriteFile(tx, []byte(
		`{"type":"USER_INPUT","step_index":0,"content":"ship it"}`+"\n"+
			`{"type":"PLANNER_RESPONSE","step_index":1,"usage":{"input_tokens":180000,"output_tokens":100}}`+"\n",
	), 0o644)

	cases := []map[string]any{
		{"conversationId": "conv-stop-1", "cwd": s.ws},
		{"conversationId": "conv-stop-1", "cwd": s.ws, "transcriptPath": tx, "stopReason": "end_turn"},
		{"conversationId": "conv-stop-sub", "cwd": s.ws, "subagent": true, "transcriptPath": tx},
	}
	for i, payload := range cases {
		r, err := runHook(s.bin, "stop", payload, s.env, s.ws)
		if err != nil {
			return err
		}
		if err := assertHookWire("stop", r); err != nil {
			return err
		}
		trimmed := strings.TrimSpace(r.stdout)
		if trimmed != `{"decision":"allow"}` {
			return fmt.Errorf("stop case %d violated strict wire invariant: got %q", i, trimmed)
		}
	}
	return nil
}

func checkUIAlertVsAnchorSeparation(bin, tmp string) error {
	s, err := newScenarioEnv(bin, tmp, "s4-uialert", map[string]string{
		"AGY_DART_CACHE_WATCH":               "1",
		"AGY_DART_CACHE_WATCH_INLINE_ALERTS": "1",
	})
	if err != nil {
		return err
	}
	ins, raw, err := s.preInv("conv-s4", "", 0, map[string]any{"contextTokens": 175000})
	if err != nil {
		return err
	}
	if !ins.isAlert || ins.isAnchor || ins.text != "" || ins.userMD == "" {
		return fmt.Errorf("UIAlert violated empty-systemMessage / metadata.user_markdown contract: %v", raw)
	}
	return nil
}

func checkCtxResumeCacheInvalidationAndWireCap(bin, tmp string) error {
	s, err := newScenarioEnv(bin, tmp, "s5-ctx-resume", nil)
	if err != nil {
		return err
	}
	conv := "conv-s5"
	if err := s.seedModifiedFile(conv); err != nil {
		return err
	}
	if err := s.verifyDedupActive(conv); err != nil {
		return err
	}
	dec, _, err := s.preRead(conv, 1)
	if err != nil || dec != "allow" {
		return fmt.Errorf("initial read expected allow, got %q (%v)", dec, err)
	}

	mc, err := startContextMCP(s.bin, s.env, s.ws)
	if err != nil {
		return err
	}
	res1, wire1, err1 := mc.callResume(s.ws, conv)
	res2, wire2, err2 := mc.callResume(s.ws, conv)
	closeErr := mc.close()
	if err1 != nil {
		return err1
	}
	if err2 != nil {
		return err2
	}
	if closeErr != nil {
		return fmt.Errorf("mcp context exit: %w", closeErr)
	}
	if mc.errBuf.Len() != 0 {
		return fmt.Errorf("mcp context wrote %d stderr bytes: %q", mc.errBuf.Len(), mc.errBuf.String())
	}
	if wire1 > maxMCPWireBytes || wire2 > maxMCPWireBytes {
		return fmt.Errorf("ctx_resume wire frame exceeded %d B: call1=%d call2=%d", maxMCPWireBytes, wire1, wire2)
	}
	if res1["sessionId"] != conv || res2["sessionId"] != conv {
		return fmt.Errorf("ctx_resume idempotency mismatch: %v vs %v", res1["sessionId"], res2["sessionId"])
	}

	// After ctx_resume without PostToolUse, read_file must NOT be falsely blocked by pre-resume file_reads.
	dec, reason, err := s.preRead(conv, 3)
	if err != nil {
		return err
	}
	if dec != "allow" {
		return fmt.Errorf("read_file after ctx_resume falsely denied (violates NoStaleReadDedupAfterResume; callResume must call ClearSessionReads, not InvalidateReads(nil)): decision=%q reason=%q", dec, reason)
	}
	return nil
}

func checkLargeTranscriptTailSeek(bin, tmp string) error {
	s, err := newScenarioEnv(bin, tmp, "s6-tail-seek", nil)
	if err != nil {
		return err
	}
	conv := "conv-s6"
	if err := s.seedModifiedFile(conv); err != nil {
		return err
	}
	if err := s.verifyDedupActive(conv); err != nil {
		return err
	}
	dec, _, err := s.preRead(conv, 1)
	if err != nil || dec != "allow" {
		return fmt.Errorf("initial read expected allow, got %q (%v)", dec, err)
	}

	// Build a >280 KiB transcript: early normal turns (with usage) at head, compaction at tail.
	tx := filepath.Join(s.root, "large-tx.jsonl")
	var sb strings.Builder
	sb.WriteString(`{"type":"USER_INPUT","step_index":0,"created_at":"2026-01-01T00:00:00Z","content":"Never drop constraints"}` + "\n")
	pad := strings.Repeat("x", 1800)
	step := 1
	for sb.Len() < 285*1024 {
		fmt.Fprintf(&sb, `{"type":"PLANNER_RESPONSE","step_index":%d,"created_at":"2026-01-01T00:01:00Z","usage":{"input_tokens":50000,"output_tokens":100},"content":"%s"}`+"\n", step, pad)
		step++
	}
	fmt.Fprintf(&sb, `{"type":"CHECKPOINT","step_index":%d,"created_at":"2026-01-01T00:10:00Z","content":"# Resuming from a compaction\nAfter 285 KiB"}`+"\n", step)
	if err := os.WriteFile(tx, []byte(sb.String()), 0o644); err != nil {
		return err
	}

	ins, raw, err := s.preInv(conv, tx, 0, nil)
	if err != nil {
		return err
	}
	if !ins.isAnchor {
		return fmt.Errorf("compaction past 256 KiB was missed by PreInvocation (violates TailSeekGuard; ReadTail must seek to tail offset before reading): got %v", raw)
	}
	dec, reason, err := s.preRead(conv, step+1)
	if err != nil {
		return err
	}
	if dec != "allow" {
		return fmt.Errorf("post-compact read_file after >256 KiB compaction falsely denied: %q (%s)", dec, reason)
	}
	return nil
}

func checkRewindNoStaleReplay(bin, tmp string) error {
	s, err := newScenarioEnv(bin, tmp, "s7-rewind-replay", nil)
	if err != nil {
		return err
	}
	conv := "conv-s7"
	if err := s.seedModifiedFile(conv); err != nil {
		return err
	}
	tx := filepath.Join(s.root, "rewind-tx.jsonl")
	ep1Lines := strings.Join([]string{
		`{"type":"USER_INPUT","step_index":0,"created_at":"2026-01-01T00:00:00Z","content":"Never break invariants"}`,
		`{"type":"CHECKPOINT","step_index":2,"created_at":"2026-01-01T00:02:00Z","content":"# Resuming from a compaction\nep1"}`,
	}, "\n") + "\n"
	if err := os.WriteFile(tx, []byte(ep1Lines), 0o644); err != nil {
		return err
	}
	ins1, raw1, err := s.preInv(conv, tx, 0, nil)
	if err != nil || !ins1.isAnchor {
		return fmt.Errorf("ep1 expected Anchor, got %v (err=%v)", raw1, err)
	}

	ep2Lines := ep1Lines +
		`{"type":"USER_INPUT","step_index":5,"created_at":"2026-01-01T00:05:00Z","content":"continue"}` + "\n" +
		`{"type":"CHECKPOINT","step_index":8,"created_at":"2026-01-01T00:08:00Z","content":"# Resuming from a compaction\nep2"}` + "\n"
	if err := os.WriteFile(tx, []byte(ep2Lines), 0o644); err != nil {
		return err
	}
	ins2, raw2, err := s.preInv(conv, tx, 0, nil)
	if err != nil || !ins2.isAnchor {
		return fmt.Errorf("ep2 expected Anchor, got %v (err=%v)", raw2, err)
	}

	// Rewind back to after ep1 (removing ep2). Already-anchored ep1 must NOT be re-injected.
	if err := os.WriteFile(tx, []byte(ep1Lines), 0o644); err != nil {
		return err
	}
	insRew, rawRew, err := s.preInv(conv, tx, 0, nil)
	if err != nil {
		return err
	}
	if insRew.isAnchor {
		return fmt.Errorf("rewinding from ep2 to ep1 re-injected already-anchored ep1 (violates NoStaleEpisodeReplay; KeyCompactAnchorInjected must track seen episodes, not a single scalar): %v", rawRew)
	}
	return nil
}

func checkRewindSameStepInvalidation(bin, tmp string) error {
	s, err := newScenarioEnv(bin, tmp, "s8-rewind-collision", nil)
	if err != nil {
		return err
	}
	conv := "conv-s8"
	if err := s.seedModifiedFile(conv); err != nil {
		return err
	}
	tx := filepath.Join(s.root, "branch-tx.jsonl")
	branch1 := strings.Join([]string{
		`{"type":"USER_INPUT","step_index":0,"content":"Branch A constraint"}`,
		`{"type":"CORTEX_STEP_TYPE_CHECKPOINT","step_index":5,"metadata":{"createdAt":"2026-01-01T00:05:00Z"},"checkpoint":{"compaction":true}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(tx, []byte(branch1), 0o644); err != nil {
		return err
	}
	ins1, raw1, err := s.preInv(conv, tx, 0, nil)
	if err != nil || !ins1.isAnchor {
		return fmt.Errorf("branch1 expected Anchor, got %v (err=%v)", raw1, err)
	}

	// Agent reads app.go on Branch A at step 6 -> recorded in file_reads.
	dec, _, err := s.preRead(conv, 6)
	if err != nil || dec != "allow" {
		return fmt.Errorf("branch1 read expected allow, got %q (%v)", dec, err)
	}

	// User rewinds to step 4 and compacts on Branch B at step_index 5 with a NEW metadata.createdAt.
	branch2 := strings.Join([]string{
		`{"type":"USER_INPUT","step_index":0,"content":"Branch B constraint"}`,
		`{"type":"CORTEX_STEP_TYPE_CHECKPOINT","step_index":5,"metadata":{"createdAt":"2026-01-01T01:05:00Z"},"checkpoint":{"compaction":true}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(tx, []byte(branch2), 0o644); err != nil {
		return err
	}
	_, _, err = s.preInv(conv, tx, 0, nil)
	if err != nil {
		return err
	}
	dec, reason, err := s.preRead(conv, 6)
	if err != nil {
		return err
	}
	if dec != "allow" {
		return fmt.Errorf("post-rewind branch2 read_file falsely denied as duplicate from branch1 (episodeKey collided across metadata.createdAt and ReadStep rollback did not fire): decision=%q reason=%q", dec, reason)
	}
	return nil
}

func checkGuardOnlyConfigClearsReads(bin, tmp string) error {
	s, err := newScenarioEnv(bin, tmp, "s9-guard-only", map[string]string{
		"AGY_DART_DISABLE_POST_COMPACT_AUTO_INJECT": "1",
		"AGY_DART_DISABLE_CACHE_WATCH":              "1",
		"AGY_DART_DISABLE_STALL_WATCHDOG":           "1",
		"AGY_DART_DISABLE_TTL_DESKTOP_NOTIFY":       "1",
		"AGY_DART_DISABLE_TTL_KEEPALIVE":            "1",
		"AGY_DART_DISABLE_QUOTA_WATCH":              "1",
		"AGY_DART_IDLE_WAKEUP_GUARD":                "off",
		"AGY_DART_READ_DEDUP":                       "1",
		"AGY_DART_READ_DEDUP_MIN_BYTES":             "100",
	})
	if err != nil {
		return err
	}
	conv := "conv-s9"
	if err := s.verifyDedupActive(conv); err != nil {
		return err
	}
	dec, _, err := s.preRead(conv, 1)
	if err != nil || dec != "allow" {
		return fmt.Errorf("initial read expected allow, got %q (%v)", dec, err)
	}

	tx := filepath.Join(s.root, "guard-tx.jsonl")
	_ = os.WriteFile(tx, []byte(
		`{"type":"USER_INPUT","step_index":0,"created_at":"2026-01-01T00:00:00Z","content":"hello"}`+"\n"+
			`{"type":"CHECKPOINT","step_index":1,"created_at":"2026-01-01T00:02:00Z","content":"# Resuming from a compaction"}`+"\n",
	), 0o644)
	if _, _, err := s.preInv(conv, tx, 0, nil); err != nil {
		return err
	}
	dec, reason, err := s.preRead(conv, 3)
	if err != nil {
		return err
	}
	if dec != "allow" {
		return fmt.Errorf("post-compact read_file falsely denied in guard-only config with ReadDedup=true (violates GateRespectsReadDedup; PreInvocation Gate short-circuited before ClearSessionReads): decision=%q reason=%q", dec, reason)
	}
	return nil
}

func checkStaleEpisodeAndCtxResumeSuppression(bin, tmp string) error {
	// Subcase A: CompactionEpisodeStale=true (non-aborted primary step after compaction) -> NoOp.
	sA, err := newScenarioEnv(bin, tmp, "s11a-stale-ep", nil)
	if err != nil {
		return err
	}
	if err := sA.seedModifiedFile("conv-s11a"); err != nil {
		return err
	}
	txA := filepath.Join(sA.root, "stale-tx.jsonl")
	staleLines := strings.Join([]string{
		`{"type":"USER_INPUT","step_index":0,"created_at":"2026-01-01T00:00:00Z","content":"Keep invariants intact"}`,
		`{"type":"CHECKPOINT","step_index":2,"created_at":"2026-01-01T00:02:00Z","content":"# Resuming from a compaction"}`,
		`{"type":"PLANNER_RESPONSE","step_index":3,"created_at":"2026-01-01T00:03:00Z","content":"Already continued past compaction"}`,
	}, "\n") + "\n"
	if err := os.WriteFile(txA, []byte(staleLines), 0o644); err != nil {
		return err
	}
	insA, rawA, err := sA.preInv("conv-s11a", txA, 1, nil)
	if err != nil {
		return err
	}
	if insA.isAnchor {
		return fmt.Errorf("stale compaction episode emitted Anchor (violates StaleEpisodeGate / NoStaleCompactionAnchor): %v", rawA)
	}

	// Subcase B: CtxResumeDeliveredAfterCompact=true (successful TOOL_RESULT for ctx_resume) -> NoOp.
	sB, err := newScenarioEnv(bin, tmp, "s11b-resume-sup", nil)
	if err != nil {
		return err
	}
	if err := sB.seedModifiedFile("conv-s11b"); err != nil {
		return err
	}
	txB := filepath.Join(sB.root, "resume-tx.jsonl")
	resumeLines := strings.Join([]string{
		`{"type":"USER_INPUT","step_index":0,"created_at":"2026-01-01T00:00:00Z","content":"Keep invariants intact"}`,
		`{"type":"CHECKPOINT","step_index":2,"created_at":"2026-01-01T00:02:00Z","content":"# Resuming from a compaction"}`,
		`{"type":"TOOL_RESULT","step_index":3,"tool_name":"ctx_resume","created_at":"2026-01-01T00:03:00Z","content":"{\"ok\":true}"}`,
	}, "\n") + "\n"
	if err := os.WriteFile(txB, []byte(resumeLines), 0o644); err != nil {
		return err
	}
	insB, rawB, err := sB.preInv("conv-s11b", txB, 1, nil)
	if err != nil {
		return err
	}
	if insB.isAnchor {
		return fmt.Errorf("post-ctx_resume compaction emitted duplicate Anchor (violates ResumeSuppressesAnchor / NoAnchorAfterCtxResume): %v", rawB)
	}

	// Subcase C: Turn-0 /compact command (isPendingSlashCompact) -> NoOp.
	sC, err := newScenarioEnv(bin, tmp, "s11c-slash-compact", nil)
	if err != nil {
		return err
	}
	if err := sC.seedModifiedFile("conv-s11c"); err != nil {
		return err
	}
	txC := filepath.Join(sC.root, "slash-tx.jsonl")
	slashLines := strings.Join([]string{
		`{"type":"USER_INPUT","step_index":0,"created_at":"2026-01-01T00:00:00Z","content":"Keep invariants intact"}`,
		`{"type":"CHECKPOINT","step_index":2,"created_at":"2026-01-01T00:02:00Z","content":"# Resuming from a compaction"}`,
	}, "\n") + "\n"
	if err := os.WriteFile(txC, []byte(slashLines), 0o644); err != nil {
		return err
	}
	insC, rawC, err := sC.preInv("conv-s11c", txC, 0, map[string]any{"lastUserInput": "/compact"})
	if err != nil {
		return err
	}
	if insC.isAnchor {
		return fmt.Errorf("pending Turn-0 /compact emitted Anchor (violates SlashCompactDeferGate / NoAnchorOnPendingSlashCompact): %v", rawC)
	}
	return nil
}

func checkRandomizedLifecycle(bin, tmp string, seed uint32, steps int) error {
	s, err := newScenarioEnv(bin, tmp, "s10-random", nil)
	if err != nil {
		return err
	}
	conv := "conv-rand"
	if err := s.seedModifiedFile(conv); err != nil {
		return err
	}
	tx := filepath.Join(s.root, "rand-tx.jsonl")
	var txBuf strings.Builder
	txBuf.WriteString(`{"type":"USER_INPUT","step_index":0,"created_at":"2026-01-01T00:00:00Z","content":"Never violate safety invariants"}` + "\n")
	if err := os.WriteFile(tx, []byte(txBuf.String()), 0o644); err != nil {
		return err
	}

	mc, err := startContextMCP(s.bin, s.env, s.ws)
	if err != nil {
		return err
	}
	defer func() { _ = mc.close() }()

	rng := &mulberry32{state: seed}
	stepIdx := 1
	episode := 0
	anchoredEp := 0
	invalidatedEp := 0
	readCached := false
	bypassArmed := false
	baseTime := time.Date(2026, 1, 1, 0, 1, 0, 0, time.UTC)

	for i := 0; i < steps; i++ {
		op := rng.nextInt(6)
		switch op {
		case 0: // PreToolUse read_file
			dec, reason, err := s.preRead(conv, stepIdx)
			if err != nil {
				return fmt.Errorf("step %d read_file: %w", i, err)
			}
			if !readCached {
				if dec != "allow" {
					return fmt.Errorf("step %d read_file expected allow (cache clear), got %q (%s)", i, dec, reason)
				}
				readCached = true
				bypassArmed = false
			} else if bypassArmed {
				if dec != "allow" {
					return fmt.Errorf("step %d read_file expected bypass allow, got %q (%s)", i, dec, reason)
				}
				bypassArmed = false
			} else {
				if dec != "deny" {
					return fmt.Errorf("step %d repeat read_file expected deny, got %q", i, dec)
				}
				bypassArmed = true
			}
			stepIdx++

		case 1: // New compaction episode appended (explicit checkpoint)
			episode++
			ts := baseTime.Add(time.Duration(stepIdx) * time.Minute).Format(time.RFC3339)
			fmt.Fprintf(&txBuf, `{"type":"CHECKPOINT","step_index":%d,"created_at":"%s","content":"# Resuming from a compaction ep %d"}`+"\n", stepIdx, ts, episode)
			if err := os.WriteFile(tx, []byte(txBuf.String()), 0o644); err != nil {
				return err
			}
			stepIdx++

		case 2: // PreInvocation Turn 0
			ins, raw, err := s.preInv(conv, tx, 0, nil)
			if err != nil {
				return fmt.Errorf("step %d pre-invocation(0): %w", i, err)
			}
			if ins.isAnchor && ins.hasMeta {
				return fmt.Errorf("step %d Anchor had metadata: %v", i, raw)
			}
			if episode > 0 {
				if invalidatedEp < episode {
					invalidatedEp = episode
					readCached = false
					bypassArmed = false
				}
				if anchoredEp < episode {
					if !ins.isAnchor {
						return fmt.Errorf("step %d Turn-0 expected Anchor for ep %d, got %v", i, episode, raw)
					}
					anchoredEp = episode
				} else if ins.isAnchor {
					return fmt.Errorf("step %d Turn-0 emitted duplicate Anchor for ep %d: %v", i, episode, raw)
				}
			} else if ins.isAnchor {
				return fmt.Errorf("step %d Turn-0 emitted Anchor before any compaction: %v", i, raw)
			}

		case 3: // PreInvocation mid-turn (invocationNum > 0; v1.21.17 allows single-shot cold-boundary injection)
			invNum := 1 + rng.nextInt(3)
			ins, raw, err := s.preInv(conv, tx, invNum, nil)
			if err != nil {
				return fmt.Errorf("step %d pre-invocation(%d): %w", i, invNum, err)
			}
			if episode > 0 {
				if invalidatedEp < episode {
					invalidatedEp = episode
					readCached = false
					bypassArmed = false
				}
				if anchoredEp < episode {
					if !ins.isAnchor {
						return fmt.Errorf("step %d mid-turn cold-boundary pre-invocation(%d) expected Anchor for ep %d, got %v", i, invNum, episode, raw)
					}
					anchoredEp = episode
				} else if ins.isAnchor {
					return fmt.Errorf("step %d mid-turn pre-invocation(%d) emitted duplicate Anchor for ep %d: %v", i, invNum, episode, raw)
				}
			} else if ins.isAnchor {
				return fmt.Errorf("step %d mid-turn pre-invocation(%d) emitted Anchor before any compaction: %v", i, invNum, raw)
			}

		case 4: // ctx_resume + PostToolUse(ctx_resume)
			res, wireLen, err := mc.callResume(s.ws, conv)
			if err != nil {
				return fmt.Errorf("step %d ctx_resume: %w", i, err)
			}
			if wireLen > maxMCPWireBytes {
				return fmt.Errorf("step %d ctx_resume exceeded %d B: %d", i, maxMCPWireBytes, wireLen)
			}
			if res["sessionId"] != conv {
				return fmt.Errorf("step %d ctx_resume sessionId=%v, want %s", i, res["sessionId"], conv)
			}
			receipt, err := json.Marshal(res)
			if err != nil {
				return fmt.Errorf("step %d marshal ctx_resume receipt: %w", i, err)
			}
			r, err := runHook(s.bin, "post-tool-use", map[string]any{
				"conversationId": conv,
				"cwd":            s.ws,
				"tool_response":  string(receipt),
				"toolCall": map[string]any{
					"name": "ctx_resume",
					"args": map[string]any{"cwd": s.ws, "sessionId": conv},
				},
			}, s.env, s.ws)
			if err != nil || assertHookWire("post-tool-use", r) != nil {
				return fmt.Errorf("step %d post-tool-use(ctx_resume): %v", i, err)
			}
			readCached = false
			bypassArmed = false

		case 5: // Stop hook
			r, err := runHook(s.bin, "stop", map[string]any{
				"conversationId": conv,
				"cwd":            s.ws,
				"transcriptPath": tx,
			}, s.env, s.ws)
			if err != nil {
				return fmt.Errorf("step %d stop: %w", i, err)
			}
			if err := assertHookWire("stop", r); err != nil {
				return fmt.Errorf("step %d stop: %w", i, err)
			}
			if strings.TrimSpace(r.stdout) != `{"decision":"allow"}` {
				return fmt.Errorf("step %d stop returned %q", i, strings.TrimSpace(r.stdout))
			}
		}
	}
	if mc.errBuf.Len() != 0 {
		return fmt.Errorf("mcp context stderr non-empty during random trace: %q", mc.errBuf.String())
	}
	return nil
}

func buildBinary(repoRoot, outDir string) (string, error) {
	bin := filepath.Join(outDir, binaryName())
	cmd := exec.Command("go", "build", "-ldflags=-s -w", "-o", bin, "./cmd/agy-dart")
	cmd.Dir = repoRoot
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("go build ./cmd/agy-dart failed: %w\n%s", err, string(out))
	}
	return bin, nil
}

// Exercise the scanner and signal extractor independently, with a known
// primary checkpoint before a lower-index worker step.
func checkWorker(root, tmp string) error {
	const src = `
package transcript

import (
	"agy-dart/internal/pathutil"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestFormalWorker(t *testing.T) {
	p := filepath.Join(t.TempDir(), "steps.jsonl")
	scan := func(extra string) SegmentReport {
		data := "{\"type\":\"USER_INPUT\",\"content\":\"/compact\",\"step_index\":10}\n{\"type\":\"PLANNER_RESPONSE\",\"step_index\":11}\n" + extra + "\n"
		if err := os.WriteFile(p, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		r, err := ScanActiveSegment(pathutil.Abs(p), SegmentScanOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	if base := scan(""); !base.HasCompaction || base.LatestCompactionStep != 10 {
		t.Fatalf("bad primary control %+v", base)
	}
	for _, marker := range []string{"\"isSwarmWorker\":true", "\"metadata\":{\"isSwarmWorker\":true}", "\"common\":{\"isSwarmWorker\":true}"} {
		worker := func(body string) string { return fmt.Sprintf("{\"step_index\":1,%s,%s}", marker, body) }
		line := worker("\"type\":\"PLANNER_RESPONSE\"")
		var step map[string]any
		if err := json.Unmarshal([]byte(line), &step); err != nil || !IsContextWorker(step) {
			t.Fatal("invalid worker control", line)
		}
		if r := scan(line); !r.HasCompaction || r.LatestCompactionStep != 10 {
			t.Errorf("D5 WorkerCannotRewindPrimary %s checkpoint 10 became present=%v index=%d", marker, r.HasCompaction, r.LatestCompactionStep)
		}
		for _, body := range []string{"\"type\":\"USER_INPUT\",\"content\":\"/compact\"", "\"type\":\"CHECKPOINT\""} {
			if _, ok := ExtractCompactionSignal([]json.RawMessage{json.RawMessage("{" + body + "}")}); !ok {
				t.Fatal("invalid signal control", body)
			}
			if _, ok := ExtractCompactionSignal([]json.RawMessage{json.RawMessage(worker(body))}); ok {
				t.Errorf("D5 WorkerCannotTriggerPrimaryCompaction %s %s", marker, body)
			}
		}
	}
}
`
	file := filepath.Join(tmp, "worker_test.go")
	if err := os.WriteFile(file, []byte(src), 0600); err != nil {
		return err
	}
	overlay := filepath.Join(tmp, "worker.json")
	data, err := json.Marshal(map[string]any{"Replace": map[string]string{filepath.Join(root, "internal", "transcript", "formal_worker_test.go"): file}})
	if err != nil {
		return err
	}
	if err = os.WriteFile(overlay, data, 0600); err != nil {
		return err
	}
	return runProductTests(root, overlay, "transcript", "TestFormalWorker")
}
func runProductTests(root, overlay, pkg, name string) error {
	args := []string{"test", "-count=1", "-v", "-run", "^" + name + "$"}
	if overlay != "" {
		args = append(args, "-overlay", overlay)
	}
	cmd := exec.Command("go", append(args, "./internal/"+pkg)...)
	cmd.Dir = root
	out, err := cmd.CombinedOutput()
	fmt.Print(string(out))
	if err != nil {
		return err
	}
	if !bytes.Contains(out, []byte("--- PASS: "+name+" (")) {
		return fmt.Errorf("missing %s", name)
	}
	return nil
}

func main() { os.Exit(run()) }
func run() int {
	var (
		seedFlag  int64
		stepsFlag int
		binFlag   string
		wsFlag    string
		keepFlag  bool
	)
	flag.Int64Var(&seedFlag, "seed", 0, "PRNG seed for randomized lifecycle trace (0 = time-based)")
	flag.IntVar(&stepsFlag, "steps", 24, "number of steps in randomized lifecycle trace")
	flag.StringVar(&binFlag, "bin", "", "path to prebuilt agy-dart binary (optional)")
	flag.StringVar(&wsFlag, "workspace", ".", "agy-dart repository root")
	flag.BoolVar(&keepFlag, "keep", false, "preserve temporary sandbox directory")
	flag.Parse()

	if seedFlag == 0 {
		seedFlag = time.Now().UnixNano() & 0xffffffff
	}
	seed := uint32(seedFlag)
	if seed == 0 {
		seed = 1
	}

	repoRoot, err := filepath.Abs(wsFlag)
	if err != nil {
		fmt.Printf("check-compaction setup error: %v\n", err)
		return 2
	}
	tmp, err := os.MkdirTemp("", "agy-dart-check-compaction-*")
	if err != nil {
		fmt.Printf("check-compaction setup error: %v\n", err)
		return 2
	}
	if keepFlag {
		fmt.Printf("sandbox: %s\n", tmp)
	} else {
		defer func() { _ = os.RemoveAll(tmp) }()
	}

	bin := binFlag
	if bin == "" {
		bin, err = buildBinary(repoRoot, tmp)
		if err != nil {
			fmt.Printf("check-compaction setup error: %v\n", err)
			return 2
		}
	} else {
		bin, err = filepath.Abs(bin)
		if err != nil {
			fmt.Printf("check-compaction setup error: %v\n", err)
			return 2
		}
	}

	fmt.Printf("check-compaction seed=%d steps=%d bin=%s\n", seed, stepsFlag, filepath.Base(bin))

	type checkCase struct {
		name string
		fn   func() error
	}
	cases := []checkCase{
		{"cross-slot-clear", func() error { return runProductTests(repoRoot, "", "store", "TestCrossSlotClearingHeadGuard") }},
		{"worker-isolation", func() error { return checkWorker(repoRoot, tmp) }},
		{"cold-boundary-single-shot", func() error { return checkColdBoundarySingleShot(bin, tmp) }},
		{"concurrent-pre-invocation-race", func() error { return checkConcurrentPreInvocationRace(bin, tmp) }},
		{"stop-hook-wire-invariant", func() error { return checkStopHookWireInvariant(bin, tmp) }},
		{"uialert-vs-anchor-separation", func() error { return checkUIAlertVsAnchorSeparation(bin, tmp) }},
		{"ctx-resume-cache-invalidation-and-wirecap", func() error { return checkCtxResumeCacheInvalidationAndWireCap(bin, tmp) }},
		{"large-transcript-tail-seek", func() error { return checkLargeTranscriptTailSeek(bin, tmp) }},
		{"rewind-no-stale-replay", func() error { return checkRewindNoStaleReplay(bin, tmp) }},
		{"rewind-same-step-invalidation", func() error { return checkRewindSameStepInvalidation(bin, tmp) }},
		{"guard-only-config-clears-reads", func() error { return checkGuardOnlyConfigClearsReads(bin, tmp) }},
		{"stale-episode-and-ctx-resume-suppression", func() error { return checkStaleEpisodeAndCtxResumeSuppression(bin, tmp) }},
		{"randomized-lifecycle-trace", func() error { return checkRandomizedLifecycle(bin, tmp, seed, stepsFlag) }},
	}

	passed := 0
	failed := 0
	for _, tc := range cases {
		if err := tc.fn(); err != nil {
			failed++
			fmt.Printf("FAIL  %-42s  %v\n", tc.name, err)
		} else {
			passed++
			fmt.Printf("PASS  %-42s\n", tc.name)
		}
	}

	if failed == 0 {
		fmt.Printf("\nPASS: %d/%d compaction recovery checks passed (seed=%d)\n", passed, len(cases), seed)
		return 0
	}
	fmt.Printf("\nFAIL: %d/%d checks failed (%d passed; reproduce with --seed %d)\n", failed, len(cases), passed, seed)
	return 1
}
