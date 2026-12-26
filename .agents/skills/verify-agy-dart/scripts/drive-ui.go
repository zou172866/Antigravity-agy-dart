// Pure-Go stdlib real-browser CDP verification driver for agy-dart web frontends.
//
// Usage:
//
//	go run .agents/skills/verify-agy-dart/scripts/drive-ui.go --evidence-dir <dir> [--workspace <repo>] [--prefix <label>] [--browser <path>] [--bin <path>]
package main

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	cdpCallTimeout  = 15 * time.Second
	uiWaitTimeout   = 10 * time.Second
	browserBootWait = 12 * time.Second
)

type uiOptions struct {
	evidenceDir string
	workspace   string
	prefix      string
	browser     string
	bin         string
}

func parseUIFlags() (uiOptions, error) {
	var opts uiOptions
	flag.StringVar(&opts.evidenceDir, "evidence-dir", "", "directory to write UI screenshots, ARIA snapshots, and runtime JSON (required)")
	flag.StringVar(&opts.workspace, "workspace", "", "agy-dart repository root (defaults to current working directory)")
	flag.StringVar(&opts.prefix, "prefix", "verify", "filename prefix for saved evidence files")
	flag.StringVar(&opts.browser, "browser", "", "path to Chromium/Chrome/Edge executable (overrides AGY_VERIFY_BROWSER)")
	flag.StringVar(&opts.bin, "bin", "", "optional path to prebuilt agy-dart binary")
	flag.Parse()

	if strings.TrimSpace(opts.evidenceDir) == "" {
		return opts, errors.New("missing required --evidence-dir <dir> argument")
	}
	absEv, err := filepath.Abs(opts.evidenceDir)
	if err != nil {
		return opts, fmt.Errorf("resolve --evidence-dir: %w", err)
	}
	opts.evidenceDir = absEv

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
	opts.prefix = sanitizeUIPrefix(opts.prefix)
	return opts, nil
}

func sanitizeUIPrefix(s string) string {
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

func uiBinaryName() string {
	if runtime.GOOS == "windows" {
		return "agy-dart.exe"
	}
	return "agy-dart"
}

func isolatedUIEnv(homeDir, dbPath, cfgPath string, extra ...string) []string {
	exactSkip := map[string]bool{
		"HOME":        true,
		"USERPROFILE": true,
		"HOMEDRIVE":   true,
		"HOMEPATH":    true,
		"PORT":        true,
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
		if !skip {
			out = append(out, kv)
		}
	}
	out = append(out,
		"HOME="+homeDir,
		"USERPROFILE="+homeDir,
		"AGY_DART_DB_PATH="+dbPath,
		"AGY_DART_CONFIG_PATH="+cfgPath,
	)
	return append(out, extra...)
}

func buildOrResolveBinary(opts uiOptions, tmpDir string) (string, error) {
	if strings.TrimSpace(opts.bin) != "" {
		absBin, err := filepath.Abs(opts.bin)
		if err != nil {
			return "", err
		}
		if _, err := os.Stat(absBin); err != nil {
			return "", fmt.Errorf("--bin not found: %w", err)
		}
		return absBin, nil
	}
	binPath := filepath.Join(tmpDir, uiBinaryName())
	cmd := exec.Command("go", "build", "-ldflags=-s -w", "-o", binPath, "./cmd/agy-dart")
	cmd.Dir = opts.workspace
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("go build ./cmd/agy-dart failed: %w\n%s", err, string(out))
	}
	return binPath, nil
}

func findBrowser(explicit string) (string, error) {
	var candidates []string
	if strings.TrimSpace(explicit) != "" {
		candidates = append(candidates, explicit)
	}
	if envBin := strings.TrimSpace(os.Getenv("AGY_VERIFY_BROWSER")); envBin != "" {
		candidates = append(candidates, envBin)
	}
	switch runtime.GOOS {
	case "windows":
		for _, root := range []string{os.Getenv("PROGRAMFILES"), os.Getenv("PROGRAMFILES(X86)"), os.Getenv("LOCALAPPDATA")} {
			if root == "" {
				continue
			}
			candidates = append(candidates,
				filepath.Join(root, "Google", "Chrome", "Application", "chrome.exe"),
				filepath.Join(root, "Microsoft", "Edge", "Application", "msedge.exe"),
				filepath.Join(root, "Chromium", "Application", "chrome.exe"),
			)
		}
		for _, name := range []string{"chrome.exe", "msedge.exe", "chromium.exe"} {
			if p, err := exec.LookPath(name); err == nil {
				candidates = append(candidates, p)
			}
		}
	case "darwin":
		candidates = append(candidates,
			"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
			"/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge",
			"/Applications/Chromium.app/Contents/MacOS/Chromium",
		)
	default:
		for _, name := range []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser", "microsoft-edge"} {
			if p, err := exec.LookPath(name); err == nil {
				candidates = append(candidates, p)
			}
		}
	}

	seen := make(map[string]bool)
	for _, c := range candidates {
		if c == "" || seen[c] {
			continue
		}
		seen[c] = true
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c, nil
		}
	}
	return "", errors.New("no Chromium/Chrome/Edge browser found; pass --browser <path> or set AGY_VERIFY_BROWSER")
}

// seedSearchFixture seeds a document into the isolated FTS5 DB via stdio MCP so Search Inspector has real data.
func seedSearchFixture(binPath string, env []string, fixtureDir string) error {
	sampleMd := filepath.Join(fixtureDir, "sample.md")
	if err := os.WriteFile(sampleMd, []byte(
		"# Sidecar UI Verify Fixture\n\n## FTS5 Search Section\n\nUnique token for dashboard search: agyDartVerifyToken.\n",
	), 0o644); err != nil {
		return err
	}

	cmd := exec.Command(binPath, "mcp", "context")
	cmd.Dir = fixtureDir
	cmd.Env = env
	inW, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	outR, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	var errBuf bytes.Buffer
	cmd.Stderr = &errBuf
	if err := cmd.Start(); err != nil {
		return err
	}
	defer func() {
		_ = inW.Close()
		if cmd.Process != nil && cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
	}()

	reqs := []string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05","capabilities":{},"clientInfo":{"name":"verify-ui-seed","version":"1.0.0"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized","params":{}}`,
		fmt.Sprintf(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"ctx_index","arguments":{"cwd":%q,"path":%q,"label":"ui-verify-seed"}}}`, fixtureDir, sampleMd),
	}
	for _, r := range reqs {
		if _, err := inW.Write([]byte(r + "\n")); err != nil {
			return err
		}
	}
	_ = inW.Close()

	sc := bufio.NewScanner(outR)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	gotIndex := false
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var envResp struct {
			ID     json.RawMessage `json:"id"`
			Result struct {
				IsError bool `json:"isError"`
			} `json:"result"`
		}
		if json.Unmarshal(line, &envResp) == nil && string(envResp.ID) == "2" {
			if envResp.Result.IsError {
				return fmt.Errorf("ctx_index seed failed: %s", string(line))
			}
			gotIndex = true
			break
		}
	}
	if err := cmd.Wait(); err != nil {
		return fmt.Errorf("seed mcp context exit: %w (stderr=%q)", err, errBuf.String())
	}
	if !gotIndex {
		return fmt.Errorf("seed ctx_index produced no id=2 response (stderr=%q)", errBuf.String())
	}
	if errBuf.Len() != 0 {
		return fmt.Errorf("seed mcp context stderr non-zero (%d B): %q", errBuf.Len(), errBuf.String())
	}
	return nil
}

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func (b *lockedBuffer) Len() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Len()
}

type sidecarProc struct {
	cmd     *exec.Cmd
	baseURL string
	stderr  *lockedBuffer
	mu      sync.Mutex
	stopped bool
}

func startSidecarServer(binPath string, env []string, dir string) (*sidecarProc, error) {
	cmd := exec.Command(binPath, "sidecar")
	cmd.Dir = dir
	cmd.Env = env
	outR, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	errBuf := &lockedBuffer{}
	cmd.Stderr = errBuf
	if err := cmd.Start(); err != nil {
		return nil, err
	}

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
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return nil, fmt.Errorf("sidecar timed out waiting for listen URL (stderr=%q)", errBuf.String())
	}
	if baseURL == "" {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return nil, fmt.Errorf("sidecar exited without listen URL (stderr=%q)", errBuf.String())
	}
	return &sidecarProc{cmd: cmd, baseURL: baseURL, stderr: errBuf}, nil
}

func (s *sidecarProc) stop() int {
	if s == nil || s.cmd == nil {
		return 0
	}
	s.mu.Lock()
	alreadyStopped := s.stopped
	s.stopped = true
	s.mu.Unlock()
	if !alreadyStopped {
		if s.cmd.Process != nil {
			_ = s.cmd.Process.Kill()
		}
		_ = s.cmd.Wait()
	}
	if s.stderr != nil {
		return s.stderr.Len()
	}
	return 0
}

type browserProc struct {
	cmd     *exec.Cmd
	cdpPort int
	stderr  lockedBuffer
	mu      sync.Mutex
	stopped bool
}

func startHeadlessBrowser(browserBin, profileDir string) (*browserProc, error) {
	if err := os.MkdirAll(profileDir, 0o755); err != nil {
		return nil, err
	}
	args := []string{
		"--headless=new",
		"--disable-gpu",
		"--no-first-run",
		"--no-default-browser-check",
		"--disable-background-networking",
		"--disable-extensions",
		"--remote-debugging-port=0",
		"--user-data-dir=" + profileDir,
		"--window-size=1280,800",
		"about:blank",
	}
	cmd := exec.Command(browserBin, args...)
	bp := &browserProc{cmd: cmd}
	cmd.Stderr = &bp.stderr
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start browser %s: %w", browserBin, err)
	}

	activePortFile := filepath.Join(profileDir, "DevToolsActivePort")
	deadline := time.Now().Add(browserBootWait)
	for time.Now().Before(deadline) {
		if raw, err := os.ReadFile(activePortFile); err == nil {
			lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
			if len(lines) >= 1 {
				if p, err := strconv.Atoi(strings.TrimSpace(lines[0])); err == nil && p > 0 {
					bp.cdpPort = p
					return bp, nil
				}
			}
		}
		if m := regexp.MustCompile(`DevTools listening on ws://127\.0\.0\.1:(\d+)/`).FindStringSubmatch(bp.stderr.String()); len(m) >= 2 {
			if p, err := strconv.Atoi(m[1]); err == nil && p > 0 {
				bp.cdpPort = p
				return bp, nil
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	bp.stop()
	return nil, fmt.Errorf("timed out waiting for DevToolsActivePort (stderr=%q)", bp.stderr.String())
}

func (b *browserProc) stop() {
	if b == nil || b.cmd == nil {
		return
	}
	b.mu.Lock()
	alreadyStopped := b.stopped
	b.stopped = true
	b.mu.Unlock()
	if alreadyStopped {
		return
	}
	if b.cmd.Process != nil {
		_ = b.cmd.Process.Kill()
	}
	_ = b.cmd.Wait()
}

type cdpTarget struct {
	ID                   string `json:"id"`
	Type                 string `json:"type"`
	Title                string `json:"title"`
	URL                  string `json:"url"`
	WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
}

func listCDPTargets(port int) ([]cdpTarget, error) {
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get(fmt.Sprintf("http://127.0.0.1:%d/json/list", port))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("/json/list HTTP %d", resp.StatusCode)
	}
	var targets []cdpTarget
	if err := json.NewDecoder(resp.Body).Decode(&targets); err != nil {
		return nil, err
	}
	return targets, nil
}

func selectCDPTarget(targets []cdpTarget, positiveURLPrefix string) (*cdpTarget, error) {
	skipPrefixes := []string{"devtools://", "chrome-extension://", "edge://", "chrome://"}
	var fallback *cdpTarget
	for i := range targets {
		t := &targets[i]
		if t.Type != "page" || t.WebSocketDebuggerURL == "" {
			continue
		}
		skip := false
		for _, pre := range skipPrefixes {
			if strings.HasPrefix(t.URL, pre) {
				skip = true
				break
			}
		}
		if skip {
			continue
		}
		if positiveURLPrefix != "" && strings.HasPrefix(t.URL, positiveURLPrefix) {
			return t, nil
		}
		if fallback == nil && t.URL == "about:blank" {
			fallback = t
		}
	}
	if fallback != nil && positiveURLPrefix == "" {
		return fallback, nil
	}
	return nil, fmt.Errorf("no matching page target for prefix %q; candidates=%+v", positiveURLPrefix, targets)
}

// Pure Go RFC6455 WebSocket client for CDP.
type wsConn struct {
	conn net.Conn
	br   *bufio.Reader
	wmu  sync.Mutex
}

func dialWS(rawURL string) (*wsConn, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, err
	}
	host := u.Host
	if !strings.Contains(host, ":") {
		host += ":80"
	}
	conn, err := net.DialTimeout("tcp", host, 5*time.Second)
	if err != nil {
		return nil, err
	}
	keyBytes := make([]byte, 16)
	if _, err := rand.Read(keyBytes); err != nil {
		_ = conn.Close()
		return nil, err
	}
	wsKey := base64.StdEncoding.EncodeToString(keyBytes)
	reqPath := u.RequestURI()
	req := fmt.Sprintf("GET %s HTTP/1.1\r\nHost: %s\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: %s\r\nSec-WebSocket-Version: 13\r\n\r\n",
		reqPath, u.Host, wsKey)
	if _, err := conn.Write([]byte(req)); err != nil {
		_ = conn.Close()
		return nil, err
	}

	br := bufio.NewReaderSize(conn, 64*1024)
	statusLine, err := br.ReadString('\n')
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	if !strings.Contains(statusLine, "101") {
		_ = conn.Close()
		return nil, fmt.Errorf("websocket upgrade failed: %q", strings.TrimSpace(statusLine))
	}
	var acceptHdr string
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			_ = conn.Close()
			return nil, err
		}
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			break
		}
		if k, v, ok := strings.Cut(trimmed, ":"); ok && strings.EqualFold(strings.TrimSpace(k), "Sec-WebSocket-Accept") {
			acceptHdr = strings.TrimSpace(v)
		}
	}
	sum := sha1.Sum([]byte(wsKey + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	expectedAccept := base64.StdEncoding.EncodeToString(sum[:])
	if acceptHdr != expectedAccept {
		_ = conn.Close()
		return nil, fmt.Errorf("invalid Sec-WebSocket-Accept %q != %q", acceptHdr, expectedAccept)
	}
	return &wsConn{conn: conn, br: br}, nil
}

func (w *wsConn) close() {
	if w != nil && w.conn != nil {
		_ = w.conn.Close()
	}
}

func (w *wsConn) writeFrame(opcode byte, payload []byte) error {
	w.wmu.Lock()
	defer w.wmu.Unlock()

	var hdr [14]byte
	hdr[0] = 0x80 | (opcode & 0x0f)
	n := len(payload)
	idx := 2
	switch {
	case n <= 125:
		hdr[1] = 0x80 | byte(n)
	case n <= 65535:
		hdr[1] = 0x80 | 126
		binary.BigEndian.PutUint16(hdr[2:4], uint16(n))
		idx = 4
	default:
		hdr[1] = 0x80 | 127
		binary.BigEndian.PutUint64(hdr[2:10], uint64(n))
		idx = 10
	}
	var mask [4]byte
	if _, err := rand.Read(mask[:]); err != nil {
		return err
	}
	copy(hdr[idx:idx+4], mask[:])
	idx += 4

	masked := make([]byte, n)
	for i := 0; i < n; i++ {
		masked[i] = payload[i] ^ mask[i%4]
	}
	buf := make([]byte, idx+n)
	copy(buf[:idx], hdr[:idx])
	copy(buf[idx:], masked)
	_, err := w.conn.Write(buf)
	return err
}

func (w *wsConn) readMessage() (byte, []byte, error) {
	var msgBuf bytes.Buffer
	var msgOpcode byte
	for {
		var head [2]byte
		if _, err := io.ReadFull(w.br, head[:]); err != nil {
			return 0, nil, err
		}
		fin := (head[0] & 0x80) != 0
		opcode := head[0] & 0x0f
		masked := (head[1] & 0x80) != 0
		plen := uint64(head[1] & 0x7f)
		switch plen {
		case 126:
			var ext [2]byte
			if _, err := io.ReadFull(w.br, ext[:]); err != nil {
				return 0, nil, err
			}
			plen = uint64(binary.BigEndian.Uint16(ext[:]))
		case 127:
			var ext [8]byte
			if _, err := io.ReadFull(w.br, ext[:]); err != nil {
				return 0, nil, err
			}
			plen = binary.BigEndian.Uint64(ext[:])
		}
		var mask [4]byte
		if masked {
			if _, err := io.ReadFull(w.br, mask[:]); err != nil {
				return 0, nil, err
			}
		}
		payload := make([]byte, plen)
		if plen > 0 {
			if _, err := io.ReadFull(w.br, payload); err != nil {
				return 0, nil, err
			}
			if masked {
				for i := range payload {
					payload[i] ^= mask[i%4]
				}
			}
		}

		if opcode == 0x8 {
			return opcode, payload, io.EOF
		}
		if opcode == 0x9 {
			_ = w.writeFrame(0xA, payload)
			continue
		}
		if opcode == 0xA {
			continue
		}
		if opcode != 0x0 {
			msgOpcode = opcode
		}
		msgBuf.Write(payload)
		if fin {
			return msgOpcode, msgBuf.Bytes(), nil
		}
	}
}

type cdpError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type cdpReply struct {
	Result json.RawMessage `json:"result"`
	Err    *cdpError       `json:"error"`
}

type cdpClient struct {
	ws      *wsConn
	mu      sync.Mutex
	nextID  int
	pending map[int]chan cdpReply
	done    chan struct{}

	telMu          sync.Mutex
	consoleErrors  []string
	logErrors      []string
	exceptions     []string
	failedRequests []string
	httpErrors     []map[string]any
	requests       map[string]map[string]any
	loadEvents     int
}

func newCDPClient(wsURL string) (*cdpClient, error) {
	ws, err := dialWS(wsURL)
	if err != nil {
		return nil, err
	}
	c := &cdpClient{
		ws:       ws,
		pending:  make(map[int]chan cdpReply),
		done:     make(chan struct{}),
		requests: make(map[string]map[string]any),
	}
	go c.readLoop()
	return c, nil
}

func (c *cdpClient) close() {
	c.ws.close()
	<-c.done
}

func (c *cdpClient) readLoop() {
	defer close(c.done)
	for {
		_, data, err := c.ws.readMessage()
		if err != nil {
			c.mu.Lock()
			for id, ch := range c.pending {
				ch <- cdpReply{Err: &cdpError{Code: -1, Message: err.Error()}}
				delete(c.pending, id)
			}
			c.mu.Unlock()
			return
		}
		var frame struct {
			ID     int             `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
			Result json.RawMessage `json:"result"`
			Error  *cdpError       `json:"error"`
		}
		if json.Unmarshal(data, &frame) != nil {
			continue
		}
		if frame.ID != 0 {
			c.mu.Lock()
			ch := c.pending[frame.ID]
			delete(c.pending, frame.ID)
			c.mu.Unlock()
			if ch != nil {
				ch <- cdpReply{Result: frame.Result, Err: frame.Error}
			}
			continue
		}
		if frame.Method != "" {
			c.handleEvent(frame.Method, frame.Params)
		}
	}
}

func (c *cdpClient) handleEvent(method string, params json.RawMessage) {
	c.telMu.Lock()
	defer c.telMu.Unlock()

	switch method {
	case "Page.loadEventFired":
		c.loadEvents++
	case "Runtime.consoleAPICalled":
		var p struct {
			Type string `json:"type"`
			Args []struct {
				Type        string `json:"type"`
				Value       any    `json:"value"`
				Description string `json:"description"`
			} `json:"args"`
		}
		if json.Unmarshal(params, &p) == nil && p.Type == "error" {
			var parts []string
			for _, a := range p.Args {
				if a.Description != "" {
					parts = append(parts, a.Description)
				} else if a.Value != nil {
					parts = append(parts, fmt.Sprint(a.Value))
				}
			}
			c.consoleErrors = append(c.consoleErrors, strings.Join(parts, " "))
		}
	case "Log.entryAdded":
		var p struct {
			Entry struct {
				Source string `json:"source"`
				Level  string `json:"level"`
				Text   string `json:"text"`
				URL    string `json:"url"`
			} `json:"entry"`
		}
		if json.Unmarshal(params, &p) == nil {
			txt := strings.TrimSpace(p.Entry.Text)
			lower := strings.ToLower(txt)
			isCSP := strings.Contains(lower, "content security policy") || strings.Contains(lower, "refused to execute") || strings.Contains(lower, "refused to apply")
			if p.Entry.Level == "error" || p.Entry.Source == "security" || isCSP {
				msg := fmt.Sprintf("[%s/%s] %s", p.Entry.Source, p.Entry.Level, txt)
				if p.Entry.URL != "" {
					msg += " (" + p.Entry.URL + ")"
				}
				c.logErrors = append(c.logErrors, msg)
			}
		}
	case "Runtime.exceptionThrown":
		var p struct {
			ExceptionDetails struct {
				Text      string `json:"text"`
				Exception struct {
					Description string `json:"description"`
				} `json:"exception"`
			} `json:"exceptionDetails"`
		}
		if json.Unmarshal(params, &p) == nil {
			msg := p.ExceptionDetails.Text
			if p.ExceptionDetails.Exception.Description != "" {
				msg += ": " + p.ExceptionDetails.Exception.Description
			}
			c.exceptions = append(c.exceptions, msg)
		}
	case "Network.requestWillBeSent":
		var p struct {
			RequestID string `json:"requestId"`
			Request   struct {
				URL    string `json:"url"`
				Method string `json:"method"`
			} `json:"request"`
			Type string `json:"type"`
		}
		if json.Unmarshal(params, &p) == nil {
			c.requests[p.RequestID] = map[string]any{
				"url":    p.Request.URL,
				"method": p.Request.Method,
				"type":   p.Type,
			}
		}
	case "Network.responseReceived":
		var p struct {
			RequestID string `json:"requestId"`
			Response  struct {
				URL    string `json:"url"`
				Status int    `json:"status"`
			} `json:"response"`
		}
		if json.Unmarshal(params, &p) == nil {
			if rec := c.requests[p.RequestID]; rec != nil {
				rec["status"] = p.Response.Status
			}
			if p.Response.Status >= 400 {
				c.httpErrors = append(c.httpErrors, map[string]any{
					"url":    p.Response.URL,
					"status": p.Response.Status,
				})
			}
		}
	case "Network.loadingFailed":
		var p struct {
			RequestID string `json:"requestId"`
			ErrorText string `json:"errorText"`
			Canceled  bool   `json:"canceled"`
		}
		if json.Unmarshal(params, &p) == nil && !p.Canceled {
			urlStr := p.RequestID
			if rec := c.requests[p.RequestID]; rec != nil {
				if u, _ := rec["url"].(string); u != "" {
					urlStr = u
				}
			}
			c.failedRequests = append(c.failedRequests, fmt.Sprintf("%s: %s", urlStr, p.ErrorText))
		}
	}
}

func (c *cdpClient) call(method string, params any) (json.RawMessage, error) {
	c.mu.Lock()
	c.nextID++
	id := c.nextID
	ch := make(chan cdpReply, 1)
	c.pending[id] = ch
	c.mu.Unlock()

	payload, err := json.Marshal(map[string]any{
		"id":     id,
		"method": method,
		"params": params,
	})
	if err != nil {
		return nil, err
	}
	if err := c.ws.writeFrame(0x1, payload); err != nil {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return nil, err
	}
	select {
	case rep := <-ch:
		if rep.Err != nil {
			return nil, fmt.Errorf("CDP %s error %d: %s", method, rep.Err.Code, rep.Err.Message)
		}
		return rep.Result, nil
	case <-time.After(cdpCallTimeout):
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return nil, fmt.Errorf("CDP %s timed out", method)
	}
}

func (c *cdpClient) eval(expr string) (any, error) {
	raw, err := c.call("Runtime.evaluate", map[string]any{
		"expression":    expr,
		"returnByValue": true,
		"awaitPromise":  true,
	})
	if err != nil {
		return nil, err
	}
	var resp struct {
		Result struct {
			Type        string `json:"type"`
			Value       any    `json:"value"`
			Description string `json:"description"`
		} `json:"result"`
		ExceptionDetails *struct {
			Text      string `json:"text"`
			Exception struct {
				Description string `json:"description"`
			} `json:"exception"`
		} `json:"exceptionDetails"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, err
	}
	if resp.ExceptionDetails != nil {
		return nil, fmt.Errorf("JS eval exception: %s %s", resp.ExceptionDetails.Text, resp.ExceptionDetails.Exception.Description)
	}
	return resp.Result.Value, nil
}

func (c *cdpClient) waitUntil(desc string, expr string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	var lastVal any
	for time.Now().Before(deadline) {
		val, err := c.eval(expr)
		if err == nil {
			lastVal = val
			if b, ok := val.(bool); ok && b {
				return nil
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	return fmt.Errorf("timed out waiting for %s (last=%v)", desc, lastVal)
}

func (c *cdpClient) captureScreenshot(outPath string) error {
	raw, err := c.call("Page.captureScreenshot", map[string]any{
		"format":                "png",
		"captureBeyondViewport": false,
	})
	if err != nil {
		return err
	}
	var resp struct {
		Data string `json:"data"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return err
	}
	pngBytes, err := base64.StdEncoding.DecodeString(resp.Data)
	if err != nil {
		return err
	}
	return os.WriteFile(outPath, pngBytes, 0o644)
}

type axNode struct {
	NodeID  string `json:"nodeId"`
	Ignored bool   `json:"ignored"`
	Role    struct {
		Value any `json:"value"`
	} `json:"role"`
	Name struct {
		Value any `json:"value"`
	} `json:"name"`
	ChildIDs []string `json:"childIds"`
}

func (c *cdpClient) captureARIASnapshot(outPath string) error {
	raw, err := c.call("Accessibility.getFullAXTree", map[string]any{})
	if err != nil {
		return err
	}
	var resp struct {
		Nodes []axNode `json:"nodes"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return err
	}
	byID := make(map[string]axNode, len(resp.Nodes))
	for _, n := range resp.Nodes {
		byID[n.NodeID] = n
	}
	var buf strings.Builder
	visited := make(map[string]bool)
	var walk func(id string, depth int)
	walk = func(id string, depth int) {
		if visited[id] {
			return
		}
		visited[id] = true
		n, ok := byID[id]
		if !ok {
			return
		}
		role := fmt.Sprint(n.Role.Value)
		if n.Role.Value == nil {
			role = ""
		}
		name := ""
		if n.Name.Value != nil {
			name = strings.TrimSpace(fmt.Sprint(n.Name.Value))
		}
		nextDepth := depth
		if !n.Ignored && role != "" && role != "none" && role != "generic" {
			buf.WriteString(strings.Repeat("  ", depth))
			buf.WriteString("- ")
			buf.WriteString(role)
			if name != "" {
				buf.WriteString(" ")
				buf.WriteString(strconv.Quote(name))
			}
			buf.WriteByte('\n')
			nextDepth++
		}
		for _, cid := range n.ChildIDs {
			walk(cid, nextDepth)
		}
	}
	if len(resp.Nodes) > 0 {
		walk(resp.Nodes[0].NodeID, 0)
	}
	return os.WriteFile(outPath, []byte(buf.String()), 0o644)
}

func (c *cdpClient) telemetrySnapshot() (consoleErrs, logErrs, exceptions, failedReqs []string, httpErrs []map[string]any, reqCount int) {
	c.telMu.Lock()
	defer c.telMu.Unlock()
	consoleErrs = append([]string(nil), c.consoleErrors...)
	logErrs = append([]string(nil), c.logErrors...)
	exceptions = append([]string(nil), c.exceptions...)
	failedReqs = append([]string(nil), c.failedRequests...)
	httpErrs = append([]map[string]any(nil), c.httpErrors...)
	reqCount = len(c.requests)
	return
}

func driveBrowserSidecarApp(browserBin, tmpDir, baseURL, token string) (map[string]any, error) {
	profileDir := filepath.Join(tmpDir, "browser-profile-app")
	bp, err := startHeadlessBrowser(browserBin, profileDir)
	if err != nil {
		return nil, err
	}
	defer bp.stop()

	targets, err := listCDPTargets(bp.cdpPort)
	if err != nil {
		return nil, err
	}
	target, err := selectCDPTarget(targets, "")
	if err != nil {
		return nil, err
	}
	cdp, err := newCDPClient(target.WebSocketDebuggerURL)
	if err != nil {
		return nil, err
	}
	defer cdp.close()

	for _, dom := range []string{"Page.enable", "Runtime.enable", "Network.enable", "Log.enable"} {
		if _, err := cdp.call(dom, map[string]any{}); err != nil {
			return nil, err
		}
	}
	appURL := baseURL + "/?token=" + url.QueryEscape(token)
	if _, err := cdp.call("Page.navigate", map[string]any{"url": appURL}); err != nil {
		return nil, err
	}
	if err := cdp.waitUntil("SidecarApp DOM readiness", `(() => {
		const ver = document.getElementById('dashboard-version')?.textContent?.trim() || '';
		const last = document.getElementById('last-updated-text')?.textContent?.trim() || '';
		const doc = document.getElementById('doctor-status')?.textContent?.trim() || '';
		return document.readyState === 'complete' &&
			Boolean(document.querySelector('.shell')) &&
			ver.startsWith('v') &&
			typeof window.apiFetch === 'function' &&
			last !== '' && last !== 'Updating...' &&
			doc !== '';
	})()`, uiWaitTimeout); err != nil {
		return nil, err
	}

	statsStatus, err := cdp.eval(`(async () => {
		const r = await window.apiFetch('/api/stats', { method: 'POST', body: '{}' });
		return r.status;
	})()`)
	if err != nil {
		return nil, err
	}
	unauthRes, err := (&http.Client{Timeout: 5 * time.Second}).Post(baseURL+"/api/stats", "application/json", strings.NewReader("{}"))
	if err != nil {
		return nil, fmt.Errorf("SidecarApp unauth POST /api/stats: %w", err)
	}
	_ = unauthRes.Body.Close()
	if unauthRes.StatusCode != 401 {
		return nil, fmt.Errorf("SidecarApp unauth POST /api/stats status=%d, want 401", unauthRes.StatusCode)
	}
	streamRes, err := (&http.Client{Timeout: 5 * time.Second}).Get(baseURL + "/api/island-stream")
	if err != nil {
		return nil, fmt.Errorf("SidecarApp GET /api/island-stream: %w", err)
	}
	_ = streamRes.Body.Close()
	if streamRes.StatusCode != 404 {
		return nil, fmt.Errorf("SidecarApp GET /api/island-stream status=%d, want 404", streamRes.StatusCode)
	}
	consoleErrs, logErrs, exceptions, failedReqs, httpErrs, reqCount := cdp.telemetrySnapshot()
	return map[string]any{
		"url":                  baseURL + "/?token=***",
		"apiStatsStatus":       statsStatus,
		"unauthApiStatsStatus": unauthRes.StatusCode,
		"islandStreamStatus":   streamRes.StatusCode,
		"requestCount":         reqCount,
		"consoleErrors":        consoleErrs,
		"logErrors":            logErrs,
		"exceptions":           exceptions,
		"failedRequests":       failedReqs,
		"httpErrors":           httpErrs,
	}, nil
}

func runUI() (retErr error) {
	opts, err := parseUIFlags()
	if err != nil {
		return err
	}
	browserBin, err := findBrowser(opts.browser)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(opts.evidenceDir, 0o755); err != nil {
		return fmt.Errorf("create evidence dir: %w", err)
	}

	runtimePath := filepath.Join(opts.evidenceDir, opts.prefix+"--ui-runtime.json")
	artifacts := map[string]string{}
	interactions := []map[string]any{}
	assertionFailures := []string{}
	runtimeReport := map[string]any{
		"status":            "FAIL",
		"browser":           browserBin,
		"consoleErrors":     []string{},
		"logErrors":         []string{},
		"exceptions":        []string{},
		"failedRequests":    []string{},
		"httpErrors":        []map[string]any{},
		"assertionFailures": assertionFailures,
		"interactions":      interactions,
		"artifacts":         artifacts,
	}
	var activeCDP *cdpClient
	var stdStderr, appStderr int
	wroteRuntime := false
	writeRuntime := func(status string) error {
		runtimeReport["status"] = status
		if activeCDP != nil {
			cErrs, lErrs, ex, fReqs, hErrs, rCount := activeCDP.telemetrySnapshot()
			runtimeReport["requestCount"] = rCount
			runtimeReport["consoleErrors"] = cErrs
			runtimeReport["logErrors"] = lErrs
			runtimeReport["exceptions"] = ex
			runtimeReport["failedRequests"] = fReqs
			runtimeReport["httpErrors"] = hErrs
		}
		runtimeReport["interactions"] = interactions
		runtimeReport["assertionFailures"] = assertionFailures
		runtimeReport["artifacts"] = artifacts
		runtimeReport["stderrBytesTotal"] = stdStderr + appStderr
		b, _ := json.MarshalIndent(runtimeReport, "", "  ")
		wroteRuntime = true
		return os.WriteFile(runtimePath, append(b, '\n'), 0o644)
	}
	defer func() {
		if !wroteRuntime {
			if retErr != nil {
				runtimeReport["error"] = retErr.Error()
			}
			_ = writeRuntime("FAIL")
		}
	}()

	tmpDir, err := os.MkdirTemp("", "agy-ui-verify-*")
	if err != nil {
		return fmt.Errorf("create temp dir: %w", err)
	}
	defer func() {
		_ = os.RemoveAll(tmpDir)
	}()

	homeDir := filepath.Join(tmpDir, "home")
	fixtureDir := filepath.Join(tmpDir, "fixture")
	_ = os.MkdirAll(homeDir, 0o755)
	_ = os.MkdirAll(fixtureDir, 0o755)
	dbPath := filepath.Join(tmpDir, "context.db")
	cfgPath := filepath.Join(tmpDir, "config.json")
	cfgBytes, _ := json.MarshalIndent(map[string]string{"dbPath": dbPath}, "", "  ")
	if err := os.WriteFile(cfgPath, append(cfgBytes, '\n'), 0o644); err != nil {
		return err
	}

	binPath, err := buildOrResolveBinary(opts, tmpDir)
	if err != nil {
		return err
	}

	baseEnv := isolatedUIEnv(homeDir, dbPath, cfgPath)
	if err := seedSearchFixture(binPath, baseEnv, fixtureDir); err != nil {
		return err
	}

	stdEnv := isolatedUIEnv(homeDir, dbPath, cfgPath,
		"PORT=0",
		"AGY_DART_DISABLE_LIVENESS_GUARD=1",
		"AGY_DART_DISABLE_POPOUT_SPAWN=1",
	)
	sidecar, err := startSidecarServer(binPath, stdEnv, homeDir)
	if err != nil {
		return err
	}
	runtimeReport["standaloneURL"] = sidecar.baseURL + "/"
	defer func() {
		stdStderr = sidecar.stop()
	}()

	profileDir := filepath.Join(tmpDir, "browser-profile")
	bp, err := startHeadlessBrowser(browserBin, profileDir)
	if err != nil {
		return err
	}
	defer bp.stop()

	targets, err := listCDPTargets(bp.cdpPort)
	if err != nil {
		return err
	}
	target, err := selectCDPTarget(targets, "")
	if err != nil {
		return err
	}
	cdp, err := newCDPClient(target.WebSocketDebuggerURL)
	if err != nil {
		return err
	}
	activeCDP = cdp
	defer cdp.close()

	for _, dom := range []string{"Page.enable", "Runtime.enable", "Network.enable", "Log.enable", "DOM.enable", "Accessibility.enable"} {
		if _, err := cdp.call(dom, map[string]any{}); err != nil {
			return err
		}
	}
	if _, err := cdp.call("Emulation.setDeviceMetricsOverride", map[string]any{
		"width":             1280,
		"height":            800,
		"deviceScaleFactor": 1,
		"mobile":            false,
	}); err != nil {
		return err
	}

	// 0a. Verify GET / HTML has zero inline on*= handlers and strict CSP (script-src 'self' without 'unsafe-inline')
	rootResp, err := (&http.Client{Timeout: 5 * time.Second}).Get(sidecar.baseURL + "/")
	if err != nil {
		return fmt.Errorf("GET / preflight failed: %w", err)
	}
	rootHTMLBytes, _ := io.ReadAll(rootResp.Body)
	_ = rootResp.Body.Close()
	rootCSP := rootResp.Header.Get("Content-Security-Policy")
	inlineHandlerRe := regexp.MustCompile(`(?i)\bon[a-z]+\s*=`)
	hasInlineHandler := inlineHandlerRe.Match(rootHTMLBytes)
	cspHasScriptSelf := strings.Contains(rootCSP, "script-src 'self'")
	cspHasUnsafeInline := strings.Contains(rootCSP, "'unsafe-inline'")
	cspPassed := rootResp.StatusCode == http.StatusOK && !hasInlineHandler && cspHasScriptSelf && !cspHasUnsafeInline
	if !cspPassed {
		assertionFailures = append(assertionFailures, fmt.Sprintf("csp_and_no_inline_handlers: status=%d hasInlineHandler=%v csp=%q", rootResp.StatusCode, hasInlineHandler, rootCSP))
	}
	interactions = append(interactions, map[string]any{
		"step":               "csp_and_no_inline_handlers",
		"csp":                rootCSP,
		"hasInlineHandlers":  hasInlineHandler,
		"cspHasScriptSelf":   cspHasScriptSelf,
		"cspHasUnsafeInline": cspHasUnsafeInline,
		"passed":             cspPassed,
	})

	if _, err := cdp.call("Page.navigate", map[string]any{"url": sidecar.baseURL + "/"}); err != nil {
		return err
	}

	if err := cdp.waitUntil("dashboard root readiness", `(() => {
		const html = document.documentElement;
		const metaTok = document.querySelector('meta[name="agy-dart-token"]')?.getAttribute('content') || '';
		const ver = document.getElementById('dashboard-version')?.textContent?.trim() || '';
		const last = document.getElementById('last-updated-text')?.textContent?.trim() || '';
		const doc = document.getElementById('doctor-status')?.textContent?.trim() || '';
		return document.readyState === 'complete' &&
			Boolean(document.querySelector('.shell')) &&
			Boolean(html.getAttribute('data-theme')) &&
			Boolean(html.getAttribute('data-palette')) &&
			metaTok.length >= 16 &&
			ver.startsWith('v') &&
			typeof window.apiFetch === 'function' &&
			document.styleSheets.length >= 1 &&
			last !== '' && last !== 'Updating...' &&
			doc !== '';
	})()`, uiWaitTimeout); err != nil {
		return err
	}

	// Verify .shell computed fontFamily stays 'Source Han Sans CN' even when preload.js sets body.style.fontFamily
	shellFontVal, err := cdp.eval(`(() => {
		const prev = document.body.style.fontFamily;
		document.body.style.fontFamily = 'Arial, sans-serif';
		const shell = document.querySelector('.shell');
		const ff = shell ? getComputedStyle(shell).fontFamily : '';
		document.body.style.fontFamily = prev;
		return ff;
	})()`)
	if err != nil {
		return err
	}
	shellFontStr := strings.TrimSpace(fmt.Sprint(shellFontVal))
	shellFontNorm := strings.TrimLeft(strings.ReplaceAll(shellFontStr, `"`, ""), "' ")
	shellFontPassed := strings.HasPrefix(shellFontNorm, "Source Han Sans CN")
	if !shellFontPassed {
		assertionFailures = append(assertionFailures, fmt.Sprintf("shell_font_override_guard: computed .shell fontFamily=%q, want prefix 'Source Han Sans CN'", shellFontStr))
	}
	interactions = append(interactions, map[string]any{
		"step":               "shell_font_override_guard",
		"computedFontFamily": shellFontStr,
		"passed":             shellFontPassed,
	})

	// Verify positive/negative markers on /json/list after navigation.
	navTargets, err := listCDPTargets(bp.cdpPort)
	if err != nil {
		return err
	}
	if _, err := selectCDPTarget(navTargets, sidecar.baseURL+"/"); err != nil {
		return fmt.Errorf("post-navigate target verification failed: %w", err)
	}

	beforePNG := filepath.Join(opts.evidenceDir, opts.prefix+"--ui-before-action.png")
	beforeARIA := filepath.Join(opts.evidenceDir, opts.prefix+"--ui-before-aria.txt")
	if err := cdp.captureScreenshot(beforePNG); err != nil {
		return fmt.Errorf("before-action screenshot: %w", err)
	}
	artifacts["beforeScreenshot"] = beforePNG
	if err := cdp.captureARIASnapshot(beforeARIA); err != nil {
		return fmt.Errorf("before-action ARIA snapshot: %w", err)
	}
	artifacts["beforeAria"] = beforeARIA

	// 1. Language Toggle (handles either initial 'zh' or 'en' OS locale)
	initZh, _ := cdp.eval(`document.getElementById('lang-zh-btn')?.classList.contains('is-active') === true`)
	firstBtn, firstLang := "lang-zh-btn", "zh"
	secondBtn, secondLang := "lang-en-btn", "en"
	if b, ok := initZh.(bool); ok && b {
		firstBtn, firstLang = "lang-en-btn", "en"
		secondBtn, secondLang = "lang-zh-btn", "zh"
	}
	beforeTitle, _ := cdp.eval(`document.querySelector('[data-i18n="appTitle"]')?.textContent?.trim()`)
	if _, err := cdp.eval(fmt.Sprintf(`document.getElementById(%q).click()`, firstBtn)); err != nil {
		return err
	}
	if err := cdp.waitUntil("language switched to "+firstLang, fmt.Sprintf(`localStorage.getItem('agy-dart-ui-lang') === %q && document.getElementById(%q)?.classList.contains('is-active')`, firstLang, firstBtn), uiWaitTimeout); err != nil {
		return err
	}
	switchedTitle, _ := cdp.eval(`document.querySelector('[data-i18n="appTitle"]')?.textContent?.trim()`)
	if _, err := cdp.eval(fmt.Sprintf(`document.getElementById(%q).click()`, secondBtn)); err != nil {
		return err
	}
	if err := cdp.waitUntil("language restored to "+secondLang, fmt.Sprintf(`localStorage.getItem('agy-dart-ui-lang') === %q && document.getElementById(%q)?.classList.contains('is-active')`, secondLang, secondBtn), uiWaitTimeout); err != nil {
		return err
	}
	langPassed := switchedTitle != beforeTitle && switchedTitle != nil && beforeTitle != nil
	if !langPassed {
		assertionFailures = append(assertionFailures, fmt.Sprintf("language_toggle: title did not change (%v -> %v)", beforeTitle, switchedTitle))
	}
	interactions = append(interactions, map[string]any{
		"step":          "language_toggle",
		"initialLang":   secondLang,
		"toggledTo":     firstLang,
		"beforeTitle":   beforeTitle,
		"switchedTitle": switchedTitle,
		"passed":        langPassed,
	})

	// 2. Appearance Menu (Open popover, capture screenshot, sweep all 8 palettes x 2 themes for opaque surfaces, then set sakura + mocha)
	if _, err := cdp.eval(`document.getElementById('appearance-menu-btn').click()`); err != nil {
		return err
	}
	if err := cdp.waitUntil("appearance menu opened for palette", `Boolean(document.getElementById('appearance-palette-sakura'))`, uiWaitTimeout); err != nil {
		return err
	}
	appearancePNG := filepath.Join(opts.evidenceDir, opts.prefix+"--ui-appearance-menu.png")
	if err := cdp.captureScreenshot(appearancePNG); err != nil {
		return fmt.Errorf("appearance menu screenshot: %w", err)
	}
	artifacts["appearanceMenuScreenshot"] = appearancePNG

	surfaceSweepRaw, err := cdp.eval(`(() => {
		const isOpaque = (color) => {
			if (!color || color === 'transparent') return false;
			const m = color.match(/^rgba?\(\s*([\d.]+)\s*,\s*([\d.]+)\s*,\s*([\d.]+)(?:\s*,\s*([\d.]+))?\s*\)$/);
			if (!m) return false;
			return m[4] === undefined ? true : parseFloat(m[4]) >= 0.99;
		};
		const palettes = ['macaron', 'sakura', 'unit00', 'kairos', 'pandora', 'echo3', 'candy', 'classic'];
		const themes = ['light', 'mocha'];
		const html = document.documentElement;
		const origPalette = html.getAttribute('data-palette');
		const origTheme = html.getAttribute('data-theme');
		const failures = [];
		const sample = {};
		for (const p of palettes) {
			for (const t of themes) {
				html.setAttribute('data-palette', p);
				html.setAttribute('data-theme', t);
				const key = p + '/' + t;
				const htmlBg = getComputedStyle(html).backgroundColor;
				const bodyBg = getComputedStyle(document.body).backgroundColor;
				if (!isOpaque(htmlBg)) failures.push(key + ': html bg=' + htmlBg);
				if (!isOpaque(bodyBg)) failures.push(key + ': body bg=' + bodyBg);
				const foldMenu = document.querySelector('#appearance-menu-fold .fold-menu');
				if (!foldMenu) {
					failures.push(key + ': missing .fold-menu');
				} else {
					const fmBg = getComputedStyle(foldMenu).backgroundColor;
					if (!isOpaque(fmBg)) failures.push(key + ': .fold-menu bg=' + fmBg);
					if (key === 'macaron/light' || key === 'sakura/mocha') {
						sample[key] = { htmlBg, bodyBg, foldMenuBg: fmBg };
					}
				}
				const cards = Array.from(document.querySelectorAll('.card[data-band]'));
				if (cards.length < 7) failures.push(key + ': expected >=7 .card[data-band], got ' + cards.length);
				for (const c of cards) {
					const band = c.getAttribute('data-band') || 'unknown';
					const cs = getComputedStyle(c);
					if (band === 'ctx') {
						const hasGrad = cs.backgroundImage && cs.backgroundImage.includes('gradient(');
						if (!isOpaque(cs.backgroundColor) && !hasGrad) {
							failures.push(key + ': card[ctx] unpainted bg=' + cs.backgroundColor + ' img=' + cs.backgroundImage);
						}
					} else {
						if (!isOpaque(cs.backgroundColor)) {
							failures.push(key + ': card[' + band + '] non-opaque bg=' + cs.backgroundColor);
						}
					}
				}
			}
		}
		if (origPalette) html.setAttribute('data-palette', origPalette);
		if (origTheme) html.setAttribute('data-theme', origTheme);
		return { checkedPairs: palettes.length * themes.length, failureCount: failures.length, failures: failures.slice(0, 20), sample };
	})()`)
	if err != nil {
		return err
	}
	surfacePassed := false
	if sm, ok := surfaceSweepRaw.(map[string]any); ok {
		fc, _ := sm["failureCount"].(float64)
		surfacePassed = fc == 0
		if !surfacePassed {
			assertionFailures = append(assertionFailures, fmt.Sprintf("surface_opacity_and_palettes: %v failures: %v", fc, sm["failures"]))
		}
		interactions = append(interactions, map[string]any{
			"step":         "surface_opacity_and_palettes",
			"checkedPairs": sm["checkedPairs"],
			"failureCount": sm["failureCount"],
			"sample":       sm["sample"],
			"screenshot":   appearancePNG,
			"passed":       surfacePassed,
		})
	} else {
		assertionFailures = append(assertionFailures, fmt.Sprintf("surface_opacity_and_palettes: unexpected eval result %T", surfaceSweepRaw))
	}

	if _, err := cdp.eval(`document.getElementById('appearance-palette-sakura').click()`); err != nil {
		return err
	}
	if err := cdp.waitUntil("palette=sakura", `document.documentElement.getAttribute('data-palette') === 'sakura'`, uiWaitTimeout); err != nil {
		return err
	}
	if _, err := cdp.eval(`if (!document.getElementById('appearance-theme-mocha')) document.getElementById('appearance-menu-btn').click()`); err != nil {
		return err
	}
	if err := cdp.waitUntil("appearance menu opened for theme", `Boolean(document.getElementById('appearance-theme-mocha'))`, uiWaitTimeout); err != nil {
		return err
	}
	if _, err := cdp.eval(`document.getElementById('appearance-theme-mocha').click()`); err != nil {
		return err
	}
	if err := cdp.waitUntil("palette=sakura and theme=mocha", `document.documentElement.getAttribute('data-palette') === 'sakura' && document.documentElement.getAttribute('data-theme') === 'mocha'`, uiWaitTimeout); err != nil {
		return err
	}
	interactions = append(interactions, map[string]any{
		"step":    "appearance_menu",
		"palette": "sakura",
		"theme":   "mocha",
		"passed":  true,
	})

	// 3. Section Jump Navigation -> #gates-health-accordion
	if _, err := cdp.eval(`document.querySelector('[data-nav-target="gates-health-accordion"]').click()`); err != nil {
		return err
	}
	if err := cdp.waitUntil("section jump nav active", `document.querySelector('[data-nav-target="gates-health-accordion"]')?.getAttribute('aria-current') === 'true' && document.getElementById('gates-health-accordion')?.open === true`, uiWaitTimeout); err != nil {
		return err
	}
	interactions = append(interactions, map[string]any{
		"step":   "section_jump_nav",
		"target": "gates-health-accordion",
		"passed": true,
	})

	// 4. Lifecycle Gate Toggle (#toggle-cli-filter-btn)
	beforeCli, _ := cdp.eval(`document.getElementById('toggle-cli-filter-btn')?.getAttribute('data-enabled')`)
	if _, err := cdp.eval(`document.getElementById('toggle-cli-filter-btn').click()`); err != nil {
		return err
	}
	wantFlip := "0"
	if beforeCli == "0" {
		wantFlip = "1"
	}
	if err := cdp.waitUntil("cli-filter gate toggled", fmt.Sprintf(`document.getElementById('toggle-cli-filter-btn')?.getAttribute('data-enabled') === %q`, wantFlip), uiWaitTimeout); err != nil {
		return err
	}
	if _, err := cdp.eval(`document.getElementById('toggle-cli-filter-btn').click()`); err != nil {
		return err
	}
	if err := cdp.waitUntil("cli-filter gate restored", fmt.Sprintf(`document.getElementById('toggle-cli-filter-btn')?.getAttribute('data-enabled') === %q`, beforeCli), uiWaitTimeout); err != nil {
		return err
	}
	interactions = append(interactions, map[string]any{
		"step":        "cli_filter_toggle",
		"beforeState": beforeCli,
		"toggledTo":   wantFlip,
		"passed":      true,
	})

	// 5. Handoff Brief Drawer (#kv-handoff-btn -> #kv-handoff-drawer -> #kv-handoff-close-btn)
	if _, err := cdp.eval(`document.getElementById('kv-handoff-btn').click()`); err != nil {
		return err
	}
	if err := cdp.waitUntil("handoff drawer populated", `!document.getElementById('kv-handoff-drawer')?.classList.contains('hidden') && (document.getElementById('kv-handoff-preview')?.textContent?.trim()?.length || 0) > 0`, uiWaitTimeout); err != nil {
		return err
	}
	handoffLen, _ := cdp.eval(`document.getElementById('kv-handoff-preview')?.textContent?.trim()?.length || 0`)
	if _, err := cdp.eval(`document.getElementById('kv-handoff-close-btn').click()`); err != nil {
		return err
	}
	if err := cdp.waitUntil("handoff drawer closed", `document.getElementById('kv-handoff-drawer')?.classList.contains('hidden')`, uiWaitTimeout); err != nil {
		return err
	}
	interactions = append(interactions, map[string]any{
		"step":          "handoff_drawer",
		"previewLength": handoffLen,
		"passed":        true,
	})

	// 6. Local FTS5 Search (#search-input + #search-submit-btn [data-testid="search-submit"])
	if _, err := cdp.eval(`(() => {
		const inp = document.getElementById('search-input');
		inp.value = 'agyDartVerifyToken';
		inp.dispatchEvent(new Event('input', { bubbles: true }));
		const btn = document.querySelector('#search-submit-btn[data-testid="search-submit"]');
		if (!btn) throw new Error('missing #search-submit-btn[data-testid="search-submit"]');
		btn.click();
	})()`); err != nil {
		return err
	}
	if err := cdp.waitUntil("search completed", `(() => {
		const el = document.getElementById('search-results');
		const txt = el?.textContent?.trim() || '';
		return txt !== '' && !txt.startsWith('Searching') && !txt.startsWith('正在检索');
	})()`, uiWaitTimeout); err != nil {
		return err
	}
	searchText, _ := cdp.eval(`document.getElementById('search-results')?.textContent?.trim()`)
	searchHitCountRaw, _ := cdp.eval(`document.querySelectorAll('#search-results .result-item').length`)
	searchHitCount := 0
	if n, ok := searchHitCountRaw.(float64); ok {
		searchHitCount = int(n)
	}
	searchPassed := searchHitCount > 0
	if !searchPassed {
		assertionFailures = append(assertionFailures, fmt.Sprintf("local_search: expected .result-item hits for seeded agyDartVerifyToken, got 0 (text=%q)", searchText))
	}
	interactions = append(interactions, map[string]any{
		"step":          "local_search",
		"query":         "agyDartVerifyToken",
		"resultText":    searchText,
		"resultItemDOM": searchHitCount,
		"passed":        searchPassed,
	})

	// 7. Source Chunks Inspect (/api/source-chunks via #sources-list in lifetime scope)
	if _, err := cdp.eval(`document.getElementById('scope-lifetime-btn').click()`); err != nil {
		return err
	}
	if err := cdp.waitUntil("recent seeded source visible in #sources-list", `Boolean(document.querySelector('#sources-list button.source-row.is-clickable[data-source-id]'))`, uiWaitTimeout); err != nil {
		return err
	}
	clickedSourceLabel, _ := cdp.eval(`(() => {
		const btn = document.querySelector('#sources-list button.source-row.is-clickable[data-source-id]');
		const label = btn?.getAttribute('data-source-label') || '';
		btn.click();
		return label;
	})()`)
	if err := cdp.waitUntil("source chunks rendered", `(() => {
		const el = document.getElementById('search-results');
		const txt = el?.textContent?.trim() || '';
		return txt !== '' && !txt.startsWith('Loading') && !txt.startsWith('正在加载') && txt.includes('agyDartVerifyToken');
	})()`, uiWaitTimeout); err != nil {
		return err
	}
	chunkCountRaw, _ := cdp.eval(`document.querySelectorAll('#search-results .result-item').length`)
	chunkCount := 0
	if n, ok := chunkCountRaw.(float64); ok {
		chunkCount = int(n)
	}
	chunksPassed := chunkCount > 0
	if !chunksPassed {
		assertionFailures = append(assertionFailures, fmt.Sprintf("source_chunks: expected .result-item chunks for %v, got 0", clickedSourceLabel))
	}
	interactions = append(interactions, map[string]any{
		"step":        "source_chunks",
		"sourceLabel": clickedSourceLabel,
		"chunkDOM":    chunkCount,
		"passed":      chunksPassed,
	})

	afterPNG := filepath.Join(opts.evidenceDir, opts.prefix+"--ui-after-action.png")
	afterARIA := filepath.Join(opts.evidenceDir, opts.prefix+"--ui-after-aria.txt")
	if err := cdp.captureScreenshot(afterPNG); err != nil {
		return fmt.Errorf("after-action screenshot: %w", err)
	}
	artifacts["afterScreenshot"] = afterPNG
	if err := cdp.captureARIASnapshot(afterARIA); err != nil {
		return fmt.Errorf("after-action ARIA snapshot: %w", err)
	}
	artifacts["afterAria"] = afterARIA

	// 8. Frameless Dynamic Island Mode (?popout=1&frameless=1)
	if _, err := cdp.call("Page.navigate", map[string]any{"url": sidecar.baseURL + "/?popout=1&frameless=1"}); err != nil {
		return err
	}
	if err := cdp.waitUntil("frameless island mounted", `(() => {
		const html = document.documentElement;
		return document.readyState === 'complete' &&
			html.getAttribute('data-popout') === '1' &&
			html.getAttribute('data-frameless') === '1' &&
			Boolean(document.getElementById('island-capsule-bar')) &&
			Boolean(document.getElementById('island-frameless-strip'));
	})()`, uiWaitTimeout); err != nil {
		return err
	}
	if _, err := cdp.eval(`document.getElementById('island-capsule-bar').click()`); err != nil {
		return err
	}
	if err := cdp.waitUntil("frameless island expanded", `(() => {
		const html = document.documentElement;
		const strip = document.getElementById('island-frameless-strip');
		const r = strip ? strip.getBoundingClientRect() : null;
		return html.getAttribute('data-island-state') === 'expanded' && Boolean(r && r.width > 0 && r.height > 0);
	})()`, uiWaitTimeout); err != nil {
		return err
	}
	popoutPNG := filepath.Join(opts.evidenceDir, opts.prefix+"--ui-popout.png")
	if err := cdp.captureScreenshot(popoutPNG); err != nil {
		return fmt.Errorf("popout screenshot: %w", err)
	}
	artifacts["popoutScreenshot"] = popoutPNG
	interactions = append(interactions, map[string]any{
		"step":       "frameless_popout",
		"screenshot": popoutPNG,
		"passed":     true,
	})

	consoleErrs, logErrs, exceptions, failedReqs, httpErrs, reqCount := cdp.telemetrySnapshot()
	runtimeReport["requestCount"] = reqCount
	runtimeReport["consoleErrors"] = consoleErrs
	runtimeReport["logErrors"] = logErrs
	runtimeReport["exceptions"] = exceptions
	runtimeReport["failedRequests"] = failedReqs
	runtimeReport["httpErrors"] = httpErrs
	activeCDP = nil
	cdp.close()
	bp.stop()
	stdStderr = sidecar.stop()

	// SidecarApp mode real-browser verification
	appHome := filepath.Join(tmpDir, "sidecar-app-home")
	_ = os.MkdirAll(appHome, 0o755)
	appEnv := isolatedUIEnv(appHome, dbPath, cfgPath,
		"ANTIGRAVITY_LS_ADDRESS=127.0.0.1:19999",
		"ANTIGRAVITY_CSRF_TOKEN=verify-csrf",
		"ANTIGRAVITY_SIDECAR_WEB_PORT=0",
		"ANTIGRAVITY_SIDECAR_UI_TOKEN=verify-ui-tok",
		"AGY_DART_DISABLE_POPOUT_SPAWN=1",
		"AGY_DART_DISABLE_LIVENESS_GUARD=1",
	)
	appSidecar, err := startSidecarServer(binPath, appEnv, appHome)
	if err != nil {
		return err
	}
	defer func() {
		appStderr = appSidecar.stop()
	}()
	appRes, err := driveBrowserSidecarApp(browserBin, tmpDir, appSidecar.baseURL, "verify-ui-tok")
	appStderr = appSidecar.stop()
	if appRes != nil {
		runtimeReport["sidecarAppCheck"] = appRes
	}
	if err != nil {
		return err
	}

	if stdStderr+appStderr != 0 {
		_ = writeRuntime("FAIL")
		return fmt.Errorf("sidecar stderr non-zero (%d B)", stdStderr+appStderr)
	}
	if len(consoleErrs) > 0 || len(logErrs) > 0 || len(exceptions) > 0 || len(failedReqs) > 0 || len(httpErrs) > 0 || len(assertionFailures) > 0 {
		_ = writeRuntime("FAIL")
		return fmt.Errorf("browser runtime or assertion errors detected (console=%v log=%v exceptions=%v failed=%v httpErrors=%v assertions=%v); see %s",
			consoleErrs, logErrs, exceptions, failedReqs, httpErrs, assertionFailures, runtimePath)
	}
	if code, ok := appRes["apiStatsStatus"].(float64); !ok || int(code) != 200 {
		_ = writeRuntime("FAIL")
		return fmt.Errorf("sidecarApp /api/stats returned %v, want 200; see %s", appRes["apiStatsStatus"], runtimePath)
	}
	if appErrs, _ := appRes["httpErrors"].([]map[string]any); len(appErrs) > 0 {
		_ = writeRuntime("FAIL")
		return fmt.Errorf("sidecarApp browser httpErrors detected (%v); see %s", appErrs, runtimePath)
	}
	if appConsole, _ := appRes["consoleErrors"].([]string); len(appConsole) > 0 {
		_ = writeRuntime("FAIL")
		return fmt.Errorf("sidecarApp browser consoleErrors detected (%v); see %s", appConsole, runtimePath)
	}
	if appLogErrs, _ := appRes["logErrors"].([]string); len(appLogErrs) > 0 {
		_ = writeRuntime("FAIL")
		return fmt.Errorf("sidecarApp browser logErrors detected (%v); see %s", appLogErrs, runtimePath)
	}
	if appEx, _ := appRes["exceptions"].([]string); len(appEx) > 0 {
		_ = writeRuntime("FAIL")
		return fmt.Errorf("sidecarApp browser exceptions detected (%v); see %s", appEx, runtimePath)
	}
	if appFailed, _ := appRes["failedRequests"].([]string); len(appFailed) > 0 {
		_ = writeRuntime("FAIL")
		return fmt.Errorf("sidecarApp browser failedRequests detected (%v); see %s", appFailed, runtimePath)
	}
	if err := writeRuntime("PASS"); err != nil {
		return err
	}

	summary, _ := json.MarshalIndent(map[string]any{
		"status":                   "PASS",
		"runtimeFile":              runtimePath,
		"beforeScreenshot":         beforePNG,
		"beforeAria":               beforeARIA,
		"appearanceMenuScreenshot": appearancePNG,
		"afterScreenshot":          afterPNG,
		"afterAria":                afterARIA,
		"popoutScreenshot":         popoutPNG,
		"consoleErrors":            len(consoleErrs),
		"logErrors":                len(logErrs),
		"exceptions":               len(exceptions),
		"failedRequests":           len(failedReqs),
		"httpErrors":               len(httpErrs),
		"stderrBytesTotal":         stdStderr + appStderr,
	}, "", "  ")
	fmt.Println(string(summary))
	return nil
}

func main() {
	if err := runUI(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
