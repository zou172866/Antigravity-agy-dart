// Pure-Go real-browser CDP verification driver for agy-dart web frontends.
//
// Usage:
//
//	go run .agents/skills/verify-agy-dart/scripts/drive-ui.go --evidence-dir <dir> [--workspace <repo>] [--prefix <label>] [--browser <path>] [--bin <path>]
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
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

	"agy-dart/.agents/skills/verify-agy-dart/scripts/browser"
	"agy-dart/.agents/skills/verify-agy-dart/scripts/fixture"
)

const (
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
		"HOME":            true,
		"USERPROFILE":     true,
		"HOMEDRIVE":       true,
		"HOMEPATH":        true,
		"PORT":            true,
		"CONVERSATION_ID": true,
	}
	prefixSkip := []string{"ANTIGRAVITY_", "AGY_DART_", "AGY_FAST_", "SIDECAR_"}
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

func driveBrowserSidecarApp(browserBin, tmpDir, baseURL, token string) (map[string]any, error) {
	profileDir := filepath.Join(tmpDir, "browser-profile-app")
	bp, err := startHeadlessBrowser(browserBin, profileDir)
	if err != nil {
		return nil, err
	}
	defer bp.stop()

	targets, err := browser.ListTargets(bp.cdpPort)
	if err != nil {
		return nil, err
	}
	target, err := browser.SelectTarget(targets, "")
	if err != nil {
		return nil, err
	}
	cdp, err := browser.NewClient(target.WebSocketDebuggerURL)
	if err != nil {
		return nil, err
	}
	defer cdp.Close()

	for _, dom := range []string{"Page.enable", "Runtime.enable", "Network.enable", "Log.enable"} {
		if _, err := cdp.Call(dom, map[string]any{}); err != nil {
			return nil, err
		}
	}
	appURL := baseURL + "/?token=" + url.QueryEscape(token)
	if _, err := cdp.Call("Page.navigate", map[string]any{"url": appURL}); err != nil {
		return nil, err
	}
	if err := cdp.WaitUntil("SidecarApp DOM readiness", `(() => {
		const ver = document.getElementById('dashboard-version')?.textContent?.trim() || '';
		const last = document.getElementById('last-updated-text')?.textContent?.trim() || '';
		const doc = document.getElementById('doctor-status')?.textContent?.trim() || '';
		return document.readyState === 'complete' &&
			Boolean(document.querySelector('.shell')) &&
			ver.startsWith('v') &&
			typeof window.apiFetch === 'function' &&
			last !== '' && last !== 'Updating...' && last !== '更新中...' &&
			doc !== '' && doc !== '--';
	})()`, uiWaitTimeout); err != nil {
		return nil, err
	}

	statsStatus, err := cdp.Eval(`(async () => {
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
	consoleErrs, logErrs, exceptions, failedReqs, httpErrs, reqCount := cdp.TelemetrySnapshot()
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
	var activeCDP *browser.Client
	var stdStderr, appStderr int
	wroteRuntime := false
	writeRuntime := func(status string) error {
		runtimeReport["status"] = status
		if activeCDP != nil {
			cErrs, lErrs, ex, fReqs, hErrs, rCount := activeCDP.TelemetrySnapshot()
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
	fixtureDir := filepath.Join(tmpDir, "VerifyPrivateWorkspace")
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

	if err := fixture.SeedHandoff(homeDir, dbPath, fixtureDir); err != nil {
		return fmt.Errorf("seed handoff: %w", err)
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

	targets, err := browser.ListTargets(bp.cdpPort)
	if err != nil {
		return err
	}
	target, err := browser.SelectTarget(targets, "")
	if err != nil {
		return err
	}
	cdp, err := browser.NewClient(target.WebSocketDebuggerURL)
	if err != nil {
		return err
	}
	activeCDP = cdp
	defer cdp.Close()

	for _, dom := range []string{"Page.enable", "Runtime.enable", "Network.enable", "Log.enable", "DOM.enable", "Accessibility.enable"} {
		if _, err := cdp.Call(dom, map[string]any{}); err != nil {
			return err
		}
	}
	if _, err := cdp.Call("Emulation.setDeviceMetricsOverride", map[string]any{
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

	if _, err := cdp.Call("Page.navigate", map[string]any{"url": sidecar.baseURL + "/"}); err != nil {
		return err
	}

	if err := cdp.WaitUntil("dashboard root readiness", `(() => {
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
			last !== '' && last !== 'Updating...' && last !== '更新中...' &&
			doc !== '' && doc !== '--';
	})()`, uiWaitTimeout); err != nil {
		return err
	}

	// Verify .shell computed fontFamily stays 'Source Han Sans CN' even when preload.js sets body.style.fontFamily
	shellFontVal, err := cdp.Eval(`(() => {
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
	navTargets, err := browser.ListTargets(bp.cdpPort)
	if err != nil {
		return err
	}
	if _, err := browser.SelectTarget(navTargets, sidecar.baseURL+"/"); err != nil {
		return fmt.Errorf("post-navigate target verification failed: %w", err)
	}

	beforePNG := filepath.Join(opts.evidenceDir, opts.prefix+"--ui-before-action.png")
	beforeARIA := filepath.Join(opts.evidenceDir, opts.prefix+"--ui-before-aria.txt")
	if err := cdp.CaptureScreenshot(beforePNG); err != nil {
		return fmt.Errorf("before-action screenshot: %w", err)
	}
	artifacts["beforeScreenshot"] = beforePNG
	if err := cdp.CaptureARIASnapshot(beforeARIA); err != nil {
		return fmt.Errorf("before-action ARIA snapshot: %w", err)
	}
	artifacts["beforeAria"] = beforeARIA

	// 1. Language Toggle (handles either initial 'zh' or 'en' OS locale)
	initZh, _ := cdp.Eval(`document.getElementById('lang-zh-btn')?.classList.contains('is-active') === true`)
	firstBtn, firstLang := "lang-zh-btn", "zh"
	secondBtn, secondLang := "lang-en-btn", "en"
	if b, ok := initZh.(bool); ok && b {
		firstBtn, firstLang = "lang-en-btn", "en"
		secondBtn, secondLang = "lang-zh-btn", "zh"
	}
	beforeTitle, _ := cdp.Eval(`document.querySelector('[data-i18n="appTitle"]')?.textContent?.trim()`)
	if _, err := cdp.Eval(fmt.Sprintf(`document.getElementById(%q).click()`, firstBtn)); err != nil {
		return err
	}
	if err := cdp.WaitUntil("language switched to "+firstLang, fmt.Sprintf(`localStorage.getItem('agy-dart-ui-lang') === %q && document.getElementById(%q)?.classList.contains('is-active')`, firstLang, firstBtn), uiWaitTimeout); err != nil {
		return err
	}
	switchedTitle, _ := cdp.Eval(`document.querySelector('[data-i18n="appTitle"]')?.textContent?.trim()`)
	if _, err := cdp.Eval(fmt.Sprintf(`document.getElementById(%q).click()`, secondBtn)); err != nil {
		return err
	}
	if err := cdp.WaitUntil("language restored to "+secondLang, fmt.Sprintf(`localStorage.getItem('agy-dart-ui-lang') === %q && document.getElementById(%q)?.classList.contains('is-active')`, secondLang, secondBtn), uiWaitTimeout); err != nil {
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
	if _, err := cdp.Eval(`document.getElementById('appearance-menu-btn').click()`); err != nil {
		return err
	}
	if err := cdp.WaitUntil("appearance menu opened for palette", `Boolean(document.getElementById('appearance-palette-sakura'))`, uiWaitTimeout); err != nil {
		return err
	}
	appearancePNG := filepath.Join(opts.evidenceDir, opts.prefix+"--ui-appearance-menu.png")
	if err := cdp.CaptureScreenshot(appearancePNG); err != nil {
		return fmt.Errorf("appearance menu screenshot: %w", err)
	}
	artifacts["appearanceMenuScreenshot"] = appearancePNG

	surfaceSweepRaw, err := cdp.Eval(`(() => {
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

	if _, err := cdp.Eval(`document.getElementById('appearance-palette-sakura').click()`); err != nil {
		return err
	}
	if err := cdp.WaitUntil("palette=sakura", `document.documentElement.getAttribute('data-palette') === 'sakura'`, uiWaitTimeout); err != nil {
		return err
	}
	if _, err := cdp.Eval(`if (!document.getElementById('appearance-theme-mocha')) document.getElementById('appearance-menu-btn').click()`); err != nil {
		return err
	}
	if err := cdp.WaitUntil("appearance menu opened for theme", `Boolean(document.getElementById('appearance-theme-mocha'))`, uiWaitTimeout); err != nil {
		return err
	}
	if _, err := cdp.Eval(`document.getElementById('appearance-theme-mocha').click()`); err != nil {
		return err
	}
	if err := cdp.WaitUntil("palette=sakura and theme=mocha", `document.documentElement.getAttribute('data-palette') === 'sakura' && document.documentElement.getAttribute('data-theme') === 'mocha'`, uiWaitTimeout); err != nil {
		return err
	}
	interactions = append(interactions, map[string]any{
		"step":    "appearance_menu",
		"palette": "sakura",
		"theme":   "mocha",
		"passed":  true,
	})

	// 3. Section Jump Navigation -> #gates-health-accordion
	if _, err := cdp.Eval(`document.querySelector('[data-nav-target="gates-health-accordion"]').click()`); err != nil {
		return err
	}
	if err := cdp.WaitUntil("section jump nav active", `document.querySelector('[data-nav-target="gates-health-accordion"]')?.getAttribute('aria-current') === 'true' && document.getElementById('gates-health-accordion')?.open === true`, uiWaitTimeout); err != nil {
		return err
	}
	interactions = append(interactions, map[string]any{
		"step":   "section_jump_nav",
		"target": "gates-health-accordion",
		"passed": true,
	})

	// 4. Lifecycle Gate Toggle (#toggle-cli-filter-btn)
	beforeCli, _ := cdp.Eval(`document.getElementById('toggle-cli-filter-btn')?.getAttribute('data-enabled')`)
	if _, err := cdp.Eval(`document.getElementById('toggle-cli-filter-btn').click()`); err != nil {
		return err
	}
	wantFlip := "0"
	if beforeCli == "0" {
		wantFlip = "1"
	}
	if err := cdp.WaitUntil("cli-filter gate toggled", fmt.Sprintf(`document.getElementById('toggle-cli-filter-btn')?.getAttribute('data-enabled') === %q`, wantFlip), uiWaitTimeout); err != nil {
		return err
	}
	if _, err := cdp.Eval(`document.getElementById('toggle-cli-filter-btn').click()`); err != nil {
		return err
	}
	if err := cdp.WaitUntil("cli-filter gate restored", fmt.Sprintf(`document.getElementById('toggle-cli-filter-btn')?.getAttribute('data-enabled') === %q`, beforeCli), uiWaitTimeout); err != nil {
		return err
	}
	interactions = append(interactions, map[string]any{
		"step":        "cli_filter_toggle",
		"beforeState": beforeCli,
		"toggledTo":   wantFlip,
		"passed":      true,
	})

	handoff, err := cdp.Eval(`(async () => {
   const post = async (scope, conversationConfirmed) => {
     const r = await window.apiFetch('/api/handoff', {method:'POST', body: JSON.stringify({
       scope, conversationId:'verify-handoff', conversationConfirmed, mode:'agent', includeHandoffPrompt:true
     })});
     const body = await r.json();
     if (r.status !== 200 || !body.ok || body.scope !== scope || !body.markdown ||
         body.confirmedConversation !== conversationConfirmed || body.anchors?.confirmed !== conversationConfirmed)
       throw new Error('invalid handoff response for ' + scope);
     if (!conversationConfirmed && (body.handoffPrompt?.en !== '' || body.handoffPrompt?.zh !== ''))
       throw new Error('unexpected unconfirmed prompt');
     return JSON.stringify(body);
   };
   const positive = await post('conversation', true);
   const isolated = await post('conversation', false);
   const aggregate = await post('app', false);
   for (const marker of ['VerifyPrivateWorkspace', 'VerifyCheckpoint', 'VerifyTranscript']) {
     if (!positive.includes(marker)) throw new Error('missing handoff control: ' + marker);
     if (isolated.includes(marker)) throw new Error('unconfirmed conversation leaked ' + marker);
   }
   if (!aggregate.includes('VerifyPrivateWorkspace')) throw new Error('missing app workspace control');
   return true;
 })()`)
	if err != nil {
		return fmt.Errorf("handoff isolation: %w", err)
	}
	if handoff != true {
		return fmt.Errorf("handoff isolation result: %v", handoff)
	}
	interactions = append(interactions, map[string]any{"step": "handoff_isolation", "confirmedMarkers": 3, "conversationLeaks": 0, "appWorkspace": true, "passed": true})

	// 5. Handoff Brief Drawer (#kv-handoff-btn -> #kv-handoff-drawer -> #kv-handoff-close-btn)
	if _, err := cdp.Eval(`document.getElementById('kv-handoff-btn').click()`); err != nil {
		return err
	}
	if err := cdp.WaitUntil("handoff drawer populated", `!document.getElementById('kv-handoff-drawer')?.classList.contains('hidden') && (document.getElementById('kv-handoff-preview')?.textContent?.trim()?.length || 0) > 0`, uiWaitTimeout); err != nil {
		return err
	}
	handoffLen, _ := cdp.Eval(`document.getElementById('kv-handoff-preview')?.textContent?.trim()?.length || 0`)
	if _, err := cdp.Eval(`document.getElementById('kv-handoff-close-btn').click()`); err != nil {
		return err
	}
	if err := cdp.WaitUntil("handoff drawer closed", `document.getElementById('kv-handoff-drawer')?.classList.contains('hidden')`, uiWaitTimeout); err != nil {
		return err
	}
	interactions = append(interactions, map[string]any{
		"step":          "handoff_drawer",
		"previewLength": handoffLen,
		"passed":        true,
	})

	// 6. Local FTS5 Search (#search-input + #search-submit-btn [data-testid="search-submit"])
	if _, err := cdp.Eval(`(() => {
		const inp = document.getElementById('search-input');
		inp.value = 'agyDartVerifyToken';
		inp.dispatchEvent(new Event('input', { bubbles: true }));
		const btn = document.querySelector('#search-submit-btn[data-testid="search-submit"]');
		if (!btn) throw new Error('missing #search-submit-btn[data-testid="search-submit"]');
		btn.click();
	})()`); err != nil {
		return err
	}
	if err := cdp.WaitUntil("search completed", `(() => {
		const el = document.getElementById('search-results');
		const txt = el?.textContent?.trim() || '';
		return txt !== '' && !txt.startsWith('Searching') && !txt.startsWith('正在检索');
	})()`, uiWaitTimeout); err != nil {
		return err
	}
	searchText, _ := cdp.Eval(`document.getElementById('search-results')?.textContent?.trim()`)
	searchHitCountRaw, _ := cdp.Eval(`document.querySelectorAll('#search-results .result-item').length`)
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
	if _, err := cdp.Eval(`document.getElementById('scope-lifetime-btn').click()`); err != nil {
		return err
	}
	if err := cdp.WaitUntil("recent seeded source visible in #sources-list", `Boolean(document.querySelector('#sources-list button.source-row.is-clickable[data-source-id]'))`, uiWaitTimeout); err != nil {
		return err
	}
	clickedSourceLabel, _ := cdp.Eval(`(() => {
		const btn = document.querySelector('#sources-list button.source-row.is-clickable[data-source-id]');
		const label = btn?.getAttribute('data-source-label') || '';
		btn.click();
		return label;
	})()`)
	if err := cdp.WaitUntil("source chunks rendered", `(() => {
		const el = document.getElementById('search-results');
		const txt = el?.textContent?.trim() || '';
		return txt !== '' && !txt.startsWith('Loading') && !txt.startsWith('正在加载') && txt.includes('agyDartVerifyToken');
	})()`, uiWaitTimeout); err != nil {
		return err
	}
	chunkCountRaw, _ := cdp.Eval(`document.querySelectorAll('#search-results .result-item').length`)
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
	if err := cdp.CaptureScreenshot(afterPNG); err != nil {
		return fmt.Errorf("after-action screenshot: %w", err)
	}
	artifacts["afterScreenshot"] = afterPNG
	if err := cdp.CaptureARIASnapshot(afterARIA); err != nil {
		return fmt.Errorf("after-action ARIA snapshot: %w", err)
	}
	artifacts["afterAria"] = afterARIA

	// 8. Frameless Dynamic Island Mode (?popout=1&frameless=1)
	if _, err := cdp.Call("Page.navigate", map[string]any{"url": sidecar.baseURL + "/?popout=1&frameless=1"}); err != nil {
		return err
	}
	if err := cdp.WaitUntil("frameless island mounted", `(() => {
		const html = document.documentElement;
		return document.readyState === 'complete' &&
			html.getAttribute('data-popout') === '1' &&
			html.getAttribute('data-frameless') === '1' &&
			Boolean(document.getElementById('island-capsule-bar')) &&
			Boolean(document.getElementById('island-frameless-strip'));
	})()`, uiWaitTimeout); err != nil {
		return err
	}
	if _, err := cdp.Eval(`document.getElementById('island-capsule-bar').click()`); err != nil {
		return err
	}
	if err := cdp.WaitUntil("frameless island expanded", `(() => {
		const html = document.documentElement;
		const strip = document.getElementById('island-frameless-strip');
		const r = strip ? strip.getBoundingClientRect() : null;
		return html.getAttribute('data-island-state') === 'expanded' && Boolean(r && r.width > 0 && r.height > 0);
	})()`, uiWaitTimeout); err != nil {
		return err
	}
	popoutPNG := filepath.Join(opts.evidenceDir, opts.prefix+"--ui-popout.png")
	if err := cdp.CaptureScreenshot(popoutPNG); err != nil {
		return fmt.Errorf("popout screenshot: %w", err)
	}
	artifacts["popoutScreenshot"] = popoutPNG
	interactions = append(interactions, map[string]any{
		"step":       "frameless_popout",
		"screenshot": popoutPNG,
		"passed":     true,
	})

	consoleErrs, logErrs, exceptions, failedReqs, httpErrs, reqCount := cdp.TelemetrySnapshot()
	runtimeReport["requestCount"] = reqCount
	runtimeReport["consoleErrors"] = consoleErrs
	runtimeReport["logErrors"] = logErrs
	runtimeReport["exceptions"] = exceptions
	runtimeReport["failedRequests"] = failedReqs
	runtimeReport["httpErrors"] = httpErrs
	activeCDP = nil
	cdp.Close()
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
