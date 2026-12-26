package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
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

type BrowserRunResult struct {
	DriverUsed     string         `json:"driver_used"`
	BrowserPath    string         `json:"browser_path,omitempty"`
	PlaywrightCLI  string         `json:"playwright_cli,omitempty"`
	WindowPos      [2]int         `json:"window_pos"`
	WindowSize     [2]int         `json:"window_size"`
	ConsoleErrors  []string       `json:"console_errors"`
	NetworkErrors  []string       `json:"network_errors"`
	Screenshots    []string       `json:"screenshots"`
	ARIASnapshots  []string       `json:"aria_snapshots"`
	PopoutStatus   map[string]any `json:"popout_status,omitempty"`
	UnreachableMsg string         `json:"unreachable_reason,omitempty"`
}

func resolvePlaywrightCLI(explicit, mode string) string {
	if mode == "builtin" {
		return ""
	}
	if strings.TrimSpace(explicit) != "" {
		if st, err := os.Stat(explicit); err == nil && !st.IsDir() {
			return explicit
		}
		return ""
	}
	for _, name := range []string{"playwright-cli", "playwright-cli.cmd"} {
		if p, err := exec.LookPath(name); err == nil {
			return p
		}
	}
	return ""
}

func findSystemBrowser(explicit string) (string, error) {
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
	seen := map[string]bool{}
	for _, c := range candidates {
		if c == "" || seen[c] {
			continue
		}
		seen[c] = true
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c, nil
		}
	}
	return "", fmt.Errorf("no Chromium/Chrome/Edge browser found; pass --browser <path> or set AGY_VERIFY_BROWSER")
}

func playwrightBrowserChannel(browserPath string) string {
	low := strings.ToLower(filepath.Base(browserPath))
	if strings.Contains(low, "msedge") || strings.Contains(low, "edge") {
		return "msedge"
	}
	return "chrome"
}

func runBrowserDashboard(ctx context.Context, opts options, baseURL, token, tmpDir string, targetMonitor MonitorRect, cua *cuaClient) (*BrowserRunResult, []StepResult) {
	res := &BrowserRunResult{
		ConsoleErrors: []string{},
		NetworkErrors: []string{},
		WindowSize:    [2]int{1280, 800},
	}
	var steps []StepResult

	if !hasInteractiveDisplay() {
		msg := "no interactive display/desktop session available for visible browser verification"
		res.DriverUsed = "none"
		res.UnreachableMsg = msg
		steps = append(steps, StepResult{Name: "browser_dashboard", Status: "verified-unreachable", Detail: msg})
		return res, steps
	}

	browserBin, err := findSystemBrowser(opts.browser)
	if err != nil {
		res.DriverUsed = "none"
		res.UnreachableMsg = err.Error()
		steps = append(steps, StepResult{Name: "browser_dashboard", Status: "verified-unreachable", Detail: err.Error()})
		return res, steps
	}
	res.BrowserPath = browserBin

	winX, winY := computeWindowOrigin(targetMonitor, opts.windowPos, res.WindowSize[0], res.WindowSize[1])
	res.WindowPos = [2]int{winX, winY}

	pwCLI := resolvePlaywrightCLI(opts.playwrightCLI, opts.browserDriver)
	if opts.browserDriver == "playwright-cli" && pwCLI == "" {
		steps = append(steps, StepResult{Name: "browser_driver_select", Status: "fail", Error: "requested --browser-driver playwright-cli but executable not found"})
		return res, steps
	}

	if pwCLI != "" {
		res.DriverUsed = "playwright-cli"
		res.PlaywrightCLI = pwCLI
		pwSteps := driveWithPlaywrightCLI(ctx, pwCLI, browserBin, opts, baseURL, tmpDir, winX, winY, res, cua)
		steps = append(steps, pwSteps...)
		return res, steps
	}

	res.DriverUsed = "builtin-cdp"
	cdpSteps := driveWithBuiltinVisibleCDP(ctx, browserBin, opts, baseURL, tmpDir, winX, winY, res)
	steps = append(steps, cdpSteps...)
	return res, steps
}

func parseWindowPos(raw string) (int, int, bool) {
	parts := strings.Split(strings.TrimSpace(raw), ",")
	if len(parts) != 2 {
		return 0, 0, false
	}
	x, errX := strconv.Atoi(strings.TrimSpace(parts[0]))
	y, errY := strconv.Atoi(strings.TrimSpace(parts[1]))
	if errX != nil || errY != nil {
		return 0, 0, false
	}
	return x, y, true
}

func computeWindowOrigin(mon MonitorRect, override string, winW, winH int) (int, int) {
	if strings.TrimSpace(override) != "" {
		if x, y, ok := parseWindowPos(override); ok {
			return x, y
		}
	}
	x := mon.WorkLeft + 24
	y := mon.WorkTop + 24
	if mon.WorkRight-mon.WorkLeft > winW+48 {
		x = mon.WorkLeft + 32
	}
	if mon.WorkBottom-mon.WorkTop > winH+48 {
		y = mon.WorkTop + 40
	}
	return x, y
}

// pwInvoke executes playwright-cli cleanly without shell-escaping surprises on
// Windows .cmd wrappers by preferring the underlying node entrypoint when found.
func pwInvoke(ctx context.Context, pwCLI, workDir string, args ...string) (string, string, int, error) {
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	var cmd *exec.Cmd
	if runtime.GOOS == "windows" && strings.HasSuffix(strings.ToLower(pwCLI), ".cmd") {
		if nodeBin, err := exec.LookPath("node"); err == nil {
			binDir := filepath.Dir(pwCLI)
			candidates := []string{
				filepath.Join(binDir, "..", "@playwright", "cli", "playwright-cli.js"),
				filepath.Join(binDir, "..", "@playwright", "cli", "cli.js"),
				filepath.Join(binDir, "..", "@playwright", "cli", "dist", "cli.js"),
			}
			for _, js := range candidates {
				if st, err := os.Stat(js); err == nil && !st.IsDir() {
					full := append([]string{js}, args...)
					cmd = exec.CommandContext(cctx, nodeBin, full...)
					break
				}
			}
		}
	}
	if cmd == nil {
		cmd = exec.CommandContext(cctx, pwCLI, args...)
	}
	cmd.Dir = workDir
	cmd.Env = append(os.Environ(), "PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD=1")
	configureHiddenCmd(cmd)
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	err := cmd.Run()
	code := 0
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else {
			code = -1
		}
	}
	return strings.TrimSpace(outBuf.String()), strings.TrimSpace(errBuf.String()), code, err
}

func driveWithPlaywrightCLI(ctx context.Context, pwCLI, browserBin string, opts options, baseURL, tmpDir string, winX, winY int, res *BrowserRunResult, cua *cuaClient) []StepResult {
	var steps []StepResult
	session := "agy-" + opts.prefix
	pwDir := filepath.Join(tmpDir, "pwcli-cwd")
	profileDir := filepath.Join(tmpDir, "pwcli-profile")
	_ = os.MkdirAll(pwDir, 0o755)
	_ = os.MkdirAll(profileDir, 0o755)

	channel := playwrightBrowserChannel(browserBin)
	cfgPath := filepath.Join(tmpDir, "pwcli.config.json")
	cfg := map[string]any{
		"browser": map[string]any{
			"launchOptions": map[string]any{
				"headless": false,
				"args": []string{
					fmt.Sprintf("--window-position=%d,%d", winX, winY),
					"--window-size=1280,800",
					"--no-first-run",
					"--no-default-browser-check",
				},
			},
		},
	}
	cfgBytes, _ := json.MarshalIndent(cfg, "", "  ")
	_ = os.WriteFile(cfgPath, cfgBytes, 0o644)

	runPW := func(args ...string) (string, string, int, error) {
		full := append([]string{"-s=" + session}, args...)
		return pwInvoke(ctx, pwCLI, pwDir, full...)
	}

	defer func() {
		_, _, _, _ = runPW("close")
	}()

	var existingWinIDs map[int64]bool
	if cua != nil && cua.available && (cua.startedByUs || cua.wasRunning) {
		if wins, err := cua.listWindows(ctx); err == nil {
			existingWinIDs = make(map[int64]bool, len(wins))
			for _, w := range wins {
				wid := int64FromAny(w["window_id"])
				if wid == 0 {
					wid = int64FromAny(w["id"])
				}
				if wid != 0 {
					existingWinIDs[wid] = true
				}
			}
		}
	}

	targetURL := baseURL + "/"
	out, stderr, code, err := runPW("open", targetURL, "--headed", "--browser="+channel, "--config="+cfgPath, "--profile="+profileDir)
	if err != nil || code != 0 {
		steps = append(steps, StepResult{Name: "pw_open", Status: "fail", Error: fmt.Sprintf("exit=%d err=%v stderr=%s out=%s", code, err, truncateStr(stderr, 400), truncateStr(out, 400))})
		return steps
	}
	steps = append(steps, StepResult{Name: "pw_open", Status: "pass", Detail: fmt.Sprintf("session=%s browser=%s pos=%d,%d", session, channel, winX, winY)})

	_, _, _, _ = runPW("resize", "1280", "800")

	if existingWinIDs != nil {
		if wins, err := cua.listWindows(ctx); err == nil {
			for _, w := range wins {
				wid := int64FromAny(w["window_id"])
				if wid == 0 {
					wid = int64FromAny(w["id"])
				}
				if wid == 0 || existingWinIDs[wid] {
					continue
				}
				title := strings.ToLower(fmt.Sprint(w["title"]))
				if strings.Contains(title, "agy-dart") {
					if wpid := intFromAny(w["pid"]); wpid > 0 {
						_ = cua.setWindowFrame(ctx, wpid, wid, winX, winY, 1280, 800)
						break
					}
				}
			}
		}
	}

	if err := waitPWEval(ctx, runPW, `() => Boolean(document.querySelector('.shell') && document.documentElement.getAttribute('data-theme') && (document.getElementById('dashboard-version')?.textContent||'').startsWith('v') && (document.getElementById('doctor-status')?.textContent||'').trim() !== '' && (document.getElementById('doctor-status')?.textContent||'').trim() !== '--')`, 15*time.Second); err != nil {
		steps = append(steps, StepResult{Name: "pw_readiness", Status: "fail", Error: err.Error()})
		return steps
	}
	steps = append(steps, StepResult{Name: "pw_readiness", Status: "pass", Detail: "dashboard hydrated"})

	beforeARIA := filepath.Join(opts.evidenceDir, opts.prefix+"--browser-before-aria.txt")
	if out, stderr, code, err := runPW("snapshot", "--filename="+beforeARIA); err != nil || code != 0 {
		steps = append(steps, StepResult{Name: "pw_before_snapshot", Status: "fail", Error: fmt.Sprintf("exit=%d err=%v %s %s", code, err, stderr, out)})
		return steps
	}
	res.ARIASnapshots = append(res.ARIASnapshots, beforeARIA)

	beforePNG := filepath.Join(opts.evidenceDir, opts.prefix+"--browser-before.png")
	if out, stderr, code, err := runPW("screenshot", "--filename="+beforePNG); err != nil || code != 0 {
		steps = append(steps, StepResult{Name: "pw_before_screenshot", Status: "fail", Error: fmt.Sprintf("exit=%d err=%v %s %s", code, err, stderr, out)})
		return steps
	}
	res.Screenshots = append(res.Screenshots, beforePNG)
	steps = append(steps, StepResult{Name: "pw_before_capture", Status: "pass", Detail: filepath.Base(beforePNG)})

	evalMust := func(name, fn string) bool {
		out, stderr, code, err := runPW("eval", fn, "--format=json", "--raw")
		if err != nil || code != 0 {
			steps = append(steps, StepResult{Name: name, Status: "fail", Error: fmt.Sprintf("exit=%d err=%v stderr=%s out=%s", code, err, truncateStr(stderr, 200), truncateStr(out, 200))})
			return false
		}
		if strings.TrimSpace(out) == "false" {
			steps = append(steps, StepResult{Name: name, Status: "fail", Error: "eval returned false"})
			return false
		}
		steps = append(steps, StepResult{Name: name, Status: "pass", Detail: truncateStr(out, 120)})
		return true
	}

	evalMust("pw_lang_toggle", `() => { const zh = document.getElementById('lang-zh-btn'); const en = document.getElementById('lang-en-btn'); if (!zh || !en) return false; const wasZh = zh.classList.contains('is-active'); (wasZh ? en : zh).click(); return true; }`)
	_ = waitPWEval(ctx, runPW, `() => Boolean(localStorage.getItem('agy-dart-ui-lang'))`, 5*time.Second)

	evalMust("pw_appearance_open", `() => { const b = document.getElementById('appearance-menu-btn'); if (!b) return false; b.click(); return true; }`)
	if err := waitPWEval(ctx, runPW, `() => Boolean(document.getElementById('appearance-palette-sakura'))`, 5*time.Second); err != nil {
		steps = append(steps, StepResult{Name: "pw_appearance_palette_wait", Status: "fail", Error: err.Error()})
	} else {
		appearancePNG := filepath.Join(opts.evidenceDir, opts.prefix+"--browser-appearance.png")
		if _, _, code, err := runPW("screenshot", "--filename="+appearancePNG); err == nil && code == 0 {
			res.Screenshots = append(res.Screenshots, appearancePNG)
		}
		evalMust("pw_appearance_sakura", `() => { document.getElementById('appearance-palette-sakura').click(); return true; }`)
		_ = waitPWEval(ctx, runPW, `() => document.documentElement.getAttribute('data-palette') === 'sakura'`, 5*time.Second)
		evalMust("pw_appearance_reopen", `() => { if (!document.getElementById('appearance-theme-mocha')) document.getElementById('appearance-menu-btn').click(); return true; }`)
		_ = waitPWEval(ctx, runPW, `() => Boolean(document.getElementById('appearance-theme-mocha'))`, 5*time.Second)
		evalMust("pw_appearance_mocha", `() => { document.getElementById('appearance-theme-mocha').click(); return true; }`)
		if err := waitPWEval(ctx, runPW, `() => document.documentElement.getAttribute('data-palette') === 'sakura' && document.documentElement.getAttribute('data-theme') === 'mocha'`, 5*time.Second); err != nil {
			steps = append(steps, StepResult{Name: "pw_appearance_verify", Status: "fail", Error: err.Error()})
		}
	}

	evalMust("pw_cli_filter_toggle", `() => { const b = document.getElementById('toggle-cli-filter-btn'); if (!b) return false; b.click(); return true; }`)
	time.Sleep(300 * time.Millisecond)
	evalMust("pw_cli_filter_restore", `() => { const b = document.getElementById('toggle-cli-filter-btn'); if (!b) return false; b.click(); return true; }`)

	evalMust("pw_handoff_open", `() => { const b = document.getElementById('kv-handoff-btn'); if (!b) return false; b.click(); return true; }`)
	if err := waitPWEval(ctx, runPW, `() => !document.getElementById('kv-handoff-drawer')?.classList.contains('hidden') && (document.getElementById('kv-handoff-preview')?.textContent?.trim()?.length || 0) > 0`, 8*time.Second); err != nil {
		steps = append(steps, StepResult{Name: "pw_handoff_wait", Status: "fail", Error: err.Error()})
	} else {
		evalMust("pw_handoff_close", `() => { document.getElementById('kv-handoff-close-btn').click(); return true; }`)
	}

	evalMust("pw_search_submit", `() => { const i = document.getElementById('search-input'); const b = document.getElementById('search-submit-btn'); if (!i || !b) return false; i.value = 'agyDartDesktopToken'; i.dispatchEvent(new Event('input', { bubbles: true })); b.click(); return true; }`)
	if err := waitPWEval(ctx, runPW, `() => document.querySelectorAll('#search-results .result-item').length > 0`, 8*time.Second); err != nil {
		steps = append(steps, StepResult{Name: "pw_search_results", Status: "fail", Error: err.Error()})
	} else {
		steps = append(steps, StepResult{Name: "pw_search_results", Status: "pass", Detail: "found FTS5 .result-item hits"})
	}

	afterARIA := filepath.Join(opts.evidenceDir, opts.prefix+"--browser-after-aria.txt")
	if _, _, code, err := runPW("snapshot", "--filename="+afterARIA); err == nil && code == 0 {
		res.ARIASnapshots = append(res.ARIASnapshots, afterARIA)
	}
	afterPNG := filepath.Join(opts.evidenceDir, opts.prefix+"--browser-after.png")
	if out, stderr, code, err := runPW("screenshot", "--filename="+afterPNG); err != nil || code != 0 {
		steps = append(steps, StepResult{Name: "pw_after_screenshot", Status: "fail", Error: fmt.Sprintf("exit=%d err=%v %s %s", code, err, stderr, out)})
	} else {
		res.Screenshots = append(res.Screenshots, afterPNG)
		steps = append(steps, StepResult{Name: "pw_after_capture", Status: "pass", Detail: filepath.Base(afterPNG)})
	}

	if conOut, _, code, err := runPW("console", "error", "--all", "--raw"); err == nil && code == 0 {
		for _, line := range strings.Split(strings.TrimSpace(conOut), "\n") {
			l := strings.TrimSpace(line)
			low := strings.ToLower(l)
			if l == "" ||
				strings.HasPrefix(low, "no console") ||
				strings.HasPrefix(low, "returning 0 messages") ||
				(strings.HasPrefix(low, "total messages:") && strings.Contains(low, "errors: 0")) {
				continue
			}
			res.ConsoleErrors = append(res.ConsoleErrors, l)
		}
	}
	if reqOut, _, code, err := runPW("requests", "--raw"); err == nil && code == 0 {
		reHTTP := regexp.MustCompile(`\b([45]\d{2})\b`)
		for _, line := range strings.Split(reqOut, "\n") {
			l := strings.TrimSpace(line)
			if strings.Contains(strings.ToLower(l), "failed") || (strings.Contains(l, "127.0.0.1") && reHTTP.MatchString(l)) {
				res.NetworkErrors = append(res.NetworkErrors, l)
			}
		}
	}
	if len(res.ConsoleErrors) > 0 || len(res.NetworkErrors) > 0 {
		steps = append(steps, StepResult{Name: "pw_telemetry", Status: "fail", Error: fmt.Sprintf("console=%d network=%d", len(res.ConsoleErrors), len(res.NetworkErrors))})
	} else {
		steps = append(steps, StepResult{Name: "pw_telemetry", Status: "pass", Detail: "0 console errors, 0 failed/4xx+ requests"})
	}
	return steps
}

func waitPWEval(ctx context.Context, runPW func(args ...string) (string, string, int, error), fn string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	last := ""
	for time.Now().Before(deadline) {
		out, _, code, err := runPW("eval", fn, "--format=json", "--raw")
		if err == nil && code == 0 && strings.TrimSpace(out) == "true" {
			return nil
		}
		last = strings.TrimSpace(out)
		time.Sleep(250 * time.Millisecond)
	}
	return fmt.Errorf("timed out waiting for predicate (last=%q)", last)
}

func driveWithBuiltinVisibleCDP(ctx context.Context, browserBin string, opts options, baseURL, tmpDir string, winX, winY int, res *BrowserRunResult) []StepResult {
	var steps []StepResult
	profileDir := filepath.Join(tmpDir, "browser-profile-visible")
	if err := os.MkdirAll(profileDir, 0o755); err != nil {
		steps = append(steps, StepResult{Name: "cdp_profile", Status: "fail", Error: err.Error()})
		return steps
	}

	args := []string{
		"--no-first-run",
		"--no-default-browser-check",
		"--disable-background-networking",
		"--disable-extensions",
		"--remote-debugging-port=0",
		"--user-data-dir=" + profileDir,
		fmt.Sprintf("--window-position=%d,%d", winX, winY),
		"--window-size=1280,800",
		"about:blank",
	}
	cmd := exec.Command(browserBin, args...)
	var stderr lockedBuf
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		steps = append(steps, StepResult{Name: "cdp_launch", Status: "fail", Error: err.Error()})
		return steps
	}
	defer func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
	}()

	cdpPort, err := waitDevToolsPort(profileDir, &stderr, 12*time.Second)
	if err != nil {
		steps = append(steps, StepResult{Name: "cdp_port", Status: "fail", Error: err.Error()})
		return steps
	}
	wsURL, err := selectPageWS(cdpPort)
	if err != nil {
		steps = append(steps, StepResult{Name: "cdp_target", Status: "fail", Error: err.Error()})
		return steps
	}
	cdp, err := dialCDP(wsURL)
	if err != nil {
		steps = append(steps, StepResult{Name: "cdp_ws", Status: "fail", Error: err.Error()})
		return steps
	}
	defer cdp.close()

	for _, dom := range []string{"Page.enable", "Runtime.enable", "Network.enable", "Log.enable", "Accessibility.enable"} {
		_, _ = cdp.call(dom, map[string]any{})
	}
	if _, err := cdp.call("Page.navigate", map[string]any{"url": baseURL + "/"}); err != nil {
		steps = append(steps, StepResult{Name: "cdp_navigate", Status: "fail", Error: err.Error()})
		return steps
	}
	if err := cdp.waitUntil(`(() => document.readyState === 'complete' && Boolean(document.querySelector('.shell')) && Boolean(document.documentElement.getAttribute('data-theme')) && (document.getElementById('dashboard-version')?.textContent||'').startsWith('v') && (document.getElementById('doctor-status')?.textContent||'').trim() !== '' && (document.getElementById('doctor-status')?.textContent||'').trim() !== '--')()`, 12*time.Second); err != nil {
		steps = append(steps, StepResult{Name: "cdp_readiness", Status: "fail", Error: err.Error()})
		return steps
	}
	steps = append(steps, StepResult{Name: "cdp_readiness", Status: "pass", Detail: fmt.Sprintf("visible window at %d,%d", winX, winY)})

	beforePNG := filepath.Join(opts.evidenceDir, opts.prefix+"--browser-before.png")
	beforeARIA := filepath.Join(opts.evidenceDir, opts.prefix+"--browser-before-aria.txt")
	if err := cdp.screenshot(beforePNG); err != nil {
		steps = append(steps, StepResult{Name: "cdp_before_screenshot", Status: "fail", Error: err.Error()})
		return steps
	}
	res.Screenshots = append(res.Screenshots, beforePNG)
	if err := cdp.ariaSnapshot(beforeARIA); err == nil {
		res.ARIASnapshots = append(res.ARIASnapshots, beforeARIA)
	}

	_, _ = cdp.eval(`(() => { const zh = document.getElementById('lang-zh-btn'); const en = document.getElementById('lang-en-btn'); if (zh && en) (zh.classList.contains('is-active') ? en : zh).click(); })()`)
	_ = cdp.waitUntil(`Boolean(localStorage.getItem('agy-dart-ui-lang'))`, 5*time.Second)

	_, _ = cdp.eval(`document.getElementById('appearance-menu-btn')?.click()`)
	if err := cdp.waitUntil(`Boolean(document.getElementById('appearance-palette-sakura'))`, 5*time.Second); err == nil {
		appPNG := filepath.Join(opts.evidenceDir, opts.prefix+"--browser-appearance.png")
		if cdp.screenshot(appPNG) == nil {
			res.Screenshots = append(res.Screenshots, appPNG)
		}
		_, _ = cdp.eval(`document.getElementById('appearance-palette-sakura').click()`)
		_ = cdp.waitUntil(`document.documentElement.getAttribute('data-palette') === 'sakura'`, 5*time.Second)
		_, _ = cdp.eval(`if (!document.getElementById('appearance-theme-mocha')) document.getElementById('appearance-menu-btn')?.click()`)
		_ = cdp.waitUntil(`Boolean(document.getElementById('appearance-theme-mocha'))`, 5*time.Second)
		_, _ = cdp.eval(`document.getElementById('appearance-theme-mocha')?.click()`)
		if err := cdp.waitUntil(`document.documentElement.getAttribute('data-palette') === 'sakura' && document.documentElement.getAttribute('data-theme') === 'mocha'`, 5*time.Second); err != nil {
			steps = append(steps, StepResult{Name: "cdp_appearance", Status: "fail", Error: err.Error()})
		} else {
			steps = append(steps, StepResult{Name: "cdp_appearance", Status: "pass", Detail: "sakura + mocha"})
		}
	} else {
		steps = append(steps, StepResult{Name: "cdp_appearance", Status: "fail", Error: err.Error()})
	}

	beforeGate, _ := cdp.eval(`document.getElementById('toggle-cli-filter-btn')?.getAttribute('data-enabled') || ''`)
	_, _ = cdp.eval(`document.getElementById('toggle-cli-filter-btn')?.click()`)
	flipExpr := fmt.Sprintf(`(document.getElementById('toggle-cli-filter-btn')?.getAttribute('data-enabled') || '') !== %q`, fmt.Sprint(beforeGate))
	if err := cdp.waitUntil(flipExpr, 5*time.Second); err != nil {
		steps = append(steps, StepResult{Name: "cdp_cli_filter_toggle", Status: "fail", Error: err.Error()})
	} else {
		_, _ = cdp.eval(`document.getElementById('toggle-cli-filter-btn')?.click()`)
		restoreExpr := fmt.Sprintf(`(document.getElementById('toggle-cli-filter-btn')?.getAttribute('data-enabled') || '') === %q`, fmt.Sprint(beforeGate))
		if err := cdp.waitUntil(restoreExpr, 5*time.Second); err != nil {
			steps = append(steps, StepResult{Name: "cdp_cli_filter_toggle", Status: "fail", Error: err.Error()})
		} else {
			steps = append(steps, StepResult{Name: "cdp_cli_filter_toggle", Status: "pass", Detail: "toggled and restored"})
		}
	}

	_, _ = cdp.eval(`document.getElementById('kv-handoff-btn')?.click()`)
	if err := cdp.waitUntil(`!document.getElementById('kv-handoff-drawer')?.classList.contains('hidden') && (document.getElementById('kv-handoff-preview')?.textContent?.trim()?.length || 0) > 0`, 8*time.Second); err != nil {
		steps = append(steps, StepResult{Name: "cdp_handoff", Status: "fail", Error: err.Error()})
	} else {
		_, _ = cdp.eval(`document.getElementById('kv-handoff-close-btn')?.click()`)
		steps = append(steps, StepResult{Name: "cdp_handoff", Status: "pass", Detail: "drawer populated and closed"})
	}

	_, _ = cdp.eval(`(() => { const i = document.getElementById('search-input'); const b = document.getElementById('search-submit-btn'); if (i && b) { i.value = 'agyDartDesktopToken'; i.dispatchEvent(new Event('input', { bubbles: true })); b.click(); } })()`)
	if err := cdp.waitUntil(`document.querySelectorAll('#search-results .result-item').length > 0`, 8*time.Second); err != nil {
		steps = append(steps, StepResult{Name: "cdp_search", Status: "fail", Error: err.Error()})
	} else {
		steps = append(steps, StepResult{Name: "cdp_search", Status: "pass", Detail: "found FTS5 .result-item hits"})
	}

	afterPNG := filepath.Join(opts.evidenceDir, opts.prefix+"--browser-after.png")
	afterARIA := filepath.Join(opts.evidenceDir, opts.prefix+"--browser-after-aria.txt")
	if err := cdp.screenshot(afterPNG); err == nil {
		res.Screenshots = append(res.Screenshots, afterPNG)
	}
	if err := cdp.ariaSnapshot(afterARIA); err == nil {
		res.ARIASnapshots = append(res.ARIASnapshots, afterARIA)
	}

	cErrs, nErrs := cdp.errors()
	res.ConsoleErrors = append(res.ConsoleErrors, cErrs...)
	res.NetworkErrors = append(res.NetworkErrors, nErrs...)
	if len(res.ConsoleErrors) > 0 || len(res.NetworkErrors) > 0 {
		steps = append(steps, StepResult{Name: "cdp_telemetry", Status: "fail", Error: fmt.Sprintf("console=%d network=%d", len(res.ConsoleErrors), len(res.NetworkErrors))})
	} else {
		steps = append(steps, StepResult{Name: "cdp_telemetry", Status: "pass", Detail: "0 console errors, 0 failed/4xx+ requests"})
	}
	return steps
}

type lockedBuf struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuf) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuf) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func (b *lockedBuf) Len() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Len()
}

func waitDevToolsPort(profileDir string, stderr *lockedBuf, timeout time.Duration) (int, error) {
	file := filepath.Join(profileDir, "DevToolsActivePort")
	re := regexp.MustCompile(`DevTools listening on ws://127\.0\.0\.1:(\d+)/`)
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if raw, err := os.ReadFile(file); err == nil {
			lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
			if len(lines) > 0 {
				if p, err := strconv.Atoi(strings.TrimSpace(lines[0])); err == nil && p > 0 {
					return p, nil
				}
			}
		}
		if m := re.FindStringSubmatch(stderr.String()); len(m) >= 2 {
			if p, err := strconv.Atoi(m[1]); err == nil && p > 0 {
				return p, nil
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	return 0, fmt.Errorf("timed out waiting for DevToolsActivePort (stderr=%q)", truncateStr(stderr.String(), 300))
}

func selectPageWS(port int) (string, error) {
	c := &http.Client{Timeout: 5 * time.Second}
	resp, err := c.Get(fmt.Sprintf("http://127.0.0.1:%d/json/list", port))
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var targets []struct {
		Type                 string `json:"type"`
		URL                  string `json:"url"`
		WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&targets); err != nil {
		return "", err
	}
	for _, t := range targets {
		if t.Type == "page" && t.WebSocketDebuggerURL != "" && !strings.HasPrefix(t.URL, "chrome://") && !strings.HasPrefix(t.URL, "edge://") && !strings.HasPrefix(t.URL, "devtools://") && !strings.HasPrefix(t.URL, "chrome-extension://") {
			return t.WebSocketDebuggerURL, nil
		}
	}
	return "", fmt.Errorf("no usable page target on CDP port %d", port)
}

type miniCDP struct {
	conn       net.Conn
	br         *bufio.Reader
	wmu        sync.Mutex
	mu         sync.Mutex
	nextID     int
	pending    map[int]chan json.RawMessage
	done       chan struct{}
	errMu      sync.Mutex
	consoleErr []string
	netErr     []string
}

func dialCDP(rawURL string) (*miniCDP, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, err
	}
	conn, err := net.DialTimeout("tcp", u.Host, 5*time.Second)
	if err != nil {
		return nil, err
	}
	kb := make([]byte, 16)
	_, _ = rand.Read(kb)
	wsKey := base64.StdEncoding.EncodeToString(kb)
	req := fmt.Sprintf("GET %s HTTP/1.1\r\nHost: %s\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: %s\r\nSec-WebSocket-Version: 13\r\n\r\n", u.RequestURI(), u.Host, wsKey)
	if _, err := conn.Write([]byte(req)); err != nil {
		_ = conn.Close()
		return nil, err
	}
	br := bufio.NewReaderSize(conn, 64*1024)
	status, err := br.ReadString('\n')
	if err != nil || !strings.Contains(status, "101") {
		_ = conn.Close()
		return nil, fmt.Errorf("ws upgrade failed: %q err=%v", strings.TrimSpace(status), err)
	}
	accept := ""
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			_ = conn.Close()
			return nil, err
		}
		t := strings.TrimSpace(line)
		if t == "" {
			break
		}
		if k, v, ok := strings.Cut(t, ":"); ok && strings.EqualFold(strings.TrimSpace(k), "Sec-WebSocket-Accept") {
			accept = strings.TrimSpace(v)
		}
	}
	sum := sha1.Sum([]byte(wsKey + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	if accept != base64.StdEncoding.EncodeToString(sum[:]) {
		_ = conn.Close()
		return nil, fmt.Errorf("bad Sec-WebSocket-Accept")
	}
	c := &miniCDP{conn: conn, br: br, pending: map[int]chan json.RawMessage{}, done: make(chan struct{})}
	go c.readLoop()
	return c, nil
}

func (c *miniCDP) close() {
	_ = c.conn.Close()
	<-c.done
}

func (c *miniCDP) readLoop() {
	defer close(c.done)
	for {
		var msgBuf bytes.Buffer
		for {
			var h [2]byte
			if _, err := io.ReadFull(c.br, h[:]); err != nil {
				return
			}
			fin := (h[0] & 0x80) != 0
			op := h[0] & 0x0f
			masked := (h[1] & 0x80) != 0
			plen := uint64(h[1] & 0x7f)
			if plen == 126 {
				var ext [2]byte
				if _, err := io.ReadFull(c.br, ext[:]); err != nil {
					return
				}
				plen = uint64(binary.BigEndian.Uint16(ext[:]))
			} else if plen == 127 {
				var ext [8]byte
				if _, err := io.ReadFull(c.br, ext[:]); err != nil {
					return
				}
				plen = binary.BigEndian.Uint64(ext[:])
			}
			var mask [4]byte
			if masked {
				if _, err := io.ReadFull(c.br, mask[:]); err != nil {
					return
				}
			}
			payload := make([]byte, plen)
			if plen > 0 {
				if _, err := io.ReadFull(c.br, payload); err != nil {
					return
				}
				if masked {
					for i := range payload {
						payload[i] ^= mask[i%4]
					}
				}
			}
			if op == 0x8 {
				return
			}
			if op == 0x9 {
				_ = c.writeFrame(0xA, payload)
				continue
			}
			if op == 0xA {
				continue
			}
			msgBuf.Write(payload)
			if fin {
				break
			}
		}
		var frame struct {
			ID     int             `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
			Result json.RawMessage `json:"result"`
		}
		if json.Unmarshal(msgBuf.Bytes(), &frame) != nil {
			continue
		}
		if frame.ID != 0 {
			c.mu.Lock()
			ch := c.pending[frame.ID]
			delete(c.pending, frame.ID)
			c.mu.Unlock()
			if ch != nil {
				ch <- frame.Result
			}
		} else {
			c.onEvent(frame.Method, frame.Params)
		}
	}
}

func (c *miniCDP) onEvent(method string, params json.RawMessage) {
	c.errMu.Lock()
	defer c.errMu.Unlock()
	switch method {
	case "Runtime.consoleAPICalled":
		var p struct {
			Type string `json:"type"`
			Args []struct {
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
			c.consoleErr = append(c.consoleErr, strings.Join(parts, " "))
		}
	case "Runtime.exceptionThrown":
		var p struct {
			ExceptionDetails struct {
				Text string `json:"text"`
			} `json:"exceptionDetails"`
		}
		if json.Unmarshal(params, &p) == nil {
			c.consoleErr = append(c.consoleErr, p.ExceptionDetails.Text)
		}
	case "Log.entryAdded":
		var p struct {
			Entry struct {
				Level  string `json:"level"`
				Source string `json:"source"`
				Text   string `json:"text"`
			} `json:"entry"`
		}
		if json.Unmarshal(params, &p) == nil && (p.Entry.Level == "error" || p.Entry.Source == "security") {
			c.consoleErr = append(c.consoleErr, p.Entry.Text)
		}
	case "Network.responseReceived":
		var p struct {
			Response struct {
				URL    string `json:"url"`
				Status int    `json:"status"`
			} `json:"response"`
		}
		if json.Unmarshal(params, &p) == nil && p.Response.Status >= 400 {
			c.netErr = append(c.netErr, fmt.Sprintf("HTTP %d %s", p.Response.Status, p.Response.URL))
		}
	case "Network.loadingFailed":
		var p struct {
			ErrorText string `json:"errorText"`
			Canceled  bool   `json:"canceled"`
		}
		if json.Unmarshal(params, &p) == nil && !p.Canceled {
			c.netErr = append(c.netErr, p.ErrorText)
		}
	}
}

func (c *miniCDP) writeFrame(opcode byte, payload []byte) error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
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
	_, _ = rand.Read(mask[:])
	copy(hdr[idx:idx+4], mask[:])
	idx += 4
	buf := make([]byte, idx+n)
	copy(buf[:idx], hdr[:idx])
	for i := 0; i < n; i++ {
		buf[idx+i] = payload[i] ^ mask[i%4]
	}
	_, err := c.conn.Write(buf)
	return err
}

func (c *miniCDP) call(method string, params any) (json.RawMessage, error) {
	c.mu.Lock()
	c.nextID++
	id := c.nextID
	ch := make(chan json.RawMessage, 1)
	c.pending[id] = ch
	c.mu.Unlock()
	b, _ := json.Marshal(map[string]any{"id": id, "method": method, "params": params})
	if err := c.writeFrame(0x1, b); err != nil {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return nil, err
	}
	select {
	case r := <-ch:
		return r, nil
	case <-time.After(15 * time.Second):
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return nil, fmt.Errorf("CDP %s timeout", method)
	}
}

func (c *miniCDP) eval(expr string) (any, error) {
	raw, err := c.call("Runtime.evaluate", map[string]any{"expression": expr, "returnByValue": true, "awaitPromise": true})
	if err != nil {
		return nil, err
	}
	var resp struct {
		Result struct {
			Value any `json:"value"`
		} `json:"result"`
	}
	_ = json.Unmarshal(raw, &resp)
	return resp.Result.Value, nil
}

func (c *miniCDP) waitUntil(expr string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		v, err := c.eval(expr)
		if err == nil {
			if b, ok := v.(bool); ok && b {
				return nil
			}
		}
		time.Sleep(150 * time.Millisecond)
	}
	return fmt.Errorf("timed out waiting for %s", truncateStr(expr, 120))
}

func (c *miniCDP) screenshot(outPath string) error {
	raw, err := c.call("Page.captureScreenshot", map[string]any{"format": "png", "captureBeyondViewport": false})
	if err != nil {
		return err
	}
	var resp struct {
		Data string `json:"data"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return err
	}
	b, err := base64.StdEncoding.DecodeString(resp.Data)
	if err != nil {
		return err
	}
	return os.WriteFile(outPath, b, 0o644)
}

func (c *miniCDP) ariaSnapshot(outPath string) error {
	raw, err := c.call("Accessibility.getFullAXTree", map[string]any{})
	if err != nil {
		return err
	}
	var resp struct {
		Nodes []struct {
			NodeID  string `json:"nodeId"`
			Ignored bool   `json:"ignored"`
			Role    struct {
				Value any `json:"value"`
			} `json:"role"`
			Name struct {
				Value any `json:"value"`
			} `json:"name"`
			ChildIDs []string `json:"childIds"`
		} `json:"nodes"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return err
	}
	idx := make(map[string]int, len(resp.Nodes))
	for i, n := range resp.Nodes {
		idx[n.NodeID] = i
	}
	var b strings.Builder
	seen := map[string]bool{}
	var walk func(id string, depth int)
	walk = func(id string, depth int) {
		if seen[id] {
			return
		}
		seen[id] = true
		i, ok := idx[id]
		if !ok {
			return
		}
		n := resp.Nodes[i]
		role := fmt.Sprint(n.Role.Value)
		if n.Role.Value == nil {
			role = ""
		}
		name := ""
		if n.Name.Value != nil {
			name = strings.TrimSpace(fmt.Sprint(n.Name.Value))
		}
		nd := depth
		if !n.Ignored && role != "" && role != "none" && role != "generic" {
			b.WriteString(strings.Repeat("  ", depth))
			b.WriteString("- " + role)
			if name != "" {
				b.WriteString(" " + strconv.Quote(name))
			}
			b.WriteByte('\n')
			nd++
		}
		for _, ch := range n.ChildIDs {
			walk(ch, nd)
		}
	}
	if len(resp.Nodes) > 0 {
		walk(resp.Nodes[0].NodeID, 0)
	}
	return os.WriteFile(outPath, []byte(b.String()), 0o644)
}

func (c *miniCDP) errors() ([]string, []string) {
	c.errMu.Lock()
	defer c.errMu.Unlock()
	return append([]string(nil), c.consoleErr...), append([]string(nil), c.netErr...)
}
