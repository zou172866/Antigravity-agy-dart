package main

import (
	"bufio"
	"bytes"
	"context"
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
	"strings"
	"sync"
	"time"
)

type options struct {
	evidenceDir     string
	workspace       string
	prefix          string
	bin             string
	hookFastBin     string
	browser         string
	browserDriver   string
	playwrightCLI   string
	desktopDriver   string
	cuaDriver       string
	monitor         string
	windowPos       string
	noForeground    bool
	noClipboard     bool
	checkFeatures   bool
	inspectPNGArg   string
	inspectExtra    []string
	comparePNGArg   string
	compareSpec     string
	roiCropArg      string
	roiSpec         string
	gridSpec        string
	backdropCapture bool
	outPath         string
	title           string
	beforeLabel     string
	afterLabel      string
	cols            int
	width           int
	scale           int
	noBrowser       bool
	caption         string
	badge           string
	tone            string
	minStd          float64
	minP99          float64
	targetPID       int
	windowClass     string
	pad             int
	bgHex           string
}

type MonitorRect struct {
	Name       string `json:"name"`
	Primary    bool   `json:"primary"`
	Left       int    `json:"left"`
	Top        int    `json:"top"`
	Right      int    `json:"right"`
	Bottom     int    `json:"bottom"`
	WorkLeft   int    `json:"work_left"`
	WorkTop    int    `json:"work_top"`
	WorkRight  int    `json:"work_right"`
	WorkBottom int    `json:"work_bottom"`
}

type StepResult struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Detail string `json:"detail,omitempty"`
	Error  string `json:"error,omitempty"`
}

type ClipboardGuardReport struct {
	Status          string `json:"status"`
	OriginalSeq     uint32 `json:"original_seq,omitempty"`
	AfterSeq        uint32 `json:"after_seq,omitempty"`
	HadOriginalText bool   `json:"had_original_text,omitempty"`
	Changed         bool   `json:"changed,omitempty"`
	CopiedLen       int    `json:"copied_len,omitempty"`
	Restored        bool   `json:"restored,omitempty"`
}

type FocusGuardReport struct {
	ForegroundBefore      uint64 `json:"foreground_before,omitempty"`
	ForegroundAfterLaunch uint64 `json:"foreground_after_launch,omitempty"`
	FocusStolenOnLaunch   bool   `json:"focus_stolen_on_launch"`
	ForegroundRestored    bool   `json:"foreground_restored,omitempty"`
}

type IslandE2EResult struct {
	DriverUsed      string               `json:"driver_used"`
	Platform        string               `json:"platform"`
	MutexSuffix     string               `json:"mutex_suffix,omitempty"`
	CrashLogPath    string               `json:"crash_log_path,omitempty"`
	IslandPID       int                  `json:"island_pid,omitempty"`
	IslandHWND      uint64               `json:"island_hwnd,omitempty"`
	ExecutablePath  string               `json:"executable_path,omitempty"`
	Bounds          [4]int               `json:"bounds,omitempty"`
	ExpandedBounds  [4]int               `json:"expanded_bounds,omitempty"`
	DPI             int                  `json:"dpi,omitempty"`
	ConsoleFlash    bool                 `json:"console_flash"`
	CUADebugSummary string               `json:"cua_debug_summary,omitempty"`
	OrphanExitCode  int                  `json:"orphan_exit_code,omitempty"`
	ThemeDumpCount  int                  `json:"theme_dump_count,omitempty"`
	ThemeDumpBad    int                  `json:"theme_dump_bad,omitempty"`
	ClipboardGuard  ClipboardGuardReport `json:"clipboard_guard"`
	FocusGuard      FocusGuardReport     `json:"focus_guard"`
	Screenshots     []string             `json:"screenshots,omitempty"`
}

type DesktopE2EReport struct {
	OK              bool                 `json:"ok"`
	GeneratedAtUTC  string               `json:"generated_at_utc"`
	Prefix          string               `json:"prefix"`
	Env             map[string]any       `json:"env"`
	Drivers         map[string]any       `json:"drivers"`
	WindowBounds    map[string]any       `json:"window_bounds"`
	InstallFlow     *InstallFlowResult   `json:"install_flow,omitempty"`
	Browser         *BrowserRunResult    `json:"browser,omitempty"`
	Island          *IslandE2EResult     `json:"island,omitempty"`
	Steps           []StepResult         `json:"steps"`
	Screenshots     []ScreenshotMetric   `json:"screenshots"`
	ContactSheet    string               `json:"contact_sheet,omitempty"`
	ClipboardGuard  ClipboardGuardReport `json:"clipboard_guard"`
	FocusGuard      FocusGuardReport     `json:"focus_guard"`
	Recommendations []string             `json:"recommendations,omitempty"`
	Cleanup         map[string]any       `json:"cleanup"`
}

func parseFlags() (options, error) {
	var o options
	flag.StringVar(&o.evidenceDir, "evidence-dir", "", "absolute directory for JSON report, PNG screenshots, and contact sheet (required)")
	flag.StringVar(&o.workspace, "workspace", "", "agy-dart repository root (defaults to cwd)")
	flag.StringVar(&o.prefix, "prefix", "desktop-e2e", "filename prefix for saved evidence files")
	flag.StringVar(&o.bin, "bin", "", "optional prebuilt agy-dart binary")
	flag.StringVar(&o.hookFastBin, "hook-fast-bin", "", "optional prebuilt agy-dart-hook.exe binary")
	flag.StringVar(&o.browser, "browser", "", "optional Chrome/Edge executable path")
	flag.StringVar(&o.browserDriver, "browser-driver", "auto", "auto|playwright-cli|builtin")
	flag.StringVar(&o.playwrightCLI, "playwright-cli", "", "optional explicit playwright-cli executable path")
	flag.StringVar(&o.desktopDriver, "desktop-driver", "auto", "auto|cua|builtin")
	flag.StringVar(&o.cuaDriver, "cua-driver", "", "optional explicit cua-driver executable path")
	flag.StringVar(&o.monitor, "monitor", "auto", "auto|primary|secondary")
	flag.StringVar(&o.windowPos, "window-pos", "", "optional explicit x,y pixel position for visible browser window")
	flag.BoolVar(&o.noForeground, "no-foreground", false, "skip steps requiring brief foreground focus")
	flag.BoolVar(&o.noClipboard, "no-clipboard", false, "skip clipboard write verification step")
	flag.BoolVar(&o.checkFeatures, "check-features", false, "validate verify-agy-dart feature map structure and exit (no --evidence-dir required)")
	flag.StringVar(&o.inspectPNGArg, "inspect-png", "", "standalone: inspect comma-separated PNG path(s) for blank/blurry metrics")
	flag.StringVar(&o.comparePNGArg, "compare-png", "", "standalone: compare before.png,after.png side-by-side")
	flag.StringVar(&o.compareSpec, "compare-spec", "", "standalone: JSON spec for side-by-side before/after comparison sheet")
	flag.StringVar(&o.roiCropArg, "roi-crop", "", "standalone: crop fractional region src.png:x,y,w,h")
	flag.StringVar(&o.roiSpec, "roi-spec", "", "standalone: JSON spec for fractional ROI crop zoom sheet")
	flag.StringVar(&o.gridSpec, "grid-spec", "", "standalone: JSON spec for multi-column contact sheet")
	flag.BoolVar(&o.backdropCapture, "backdrop-capture", false, "standalone (Windows): capture visible window over solid neutral backdrop")
	flag.StringVar(&o.outPath, "out", "", "standalone: output PNG path")
	flag.StringVar(&o.title, "title", "", "standalone: sheet title override")
	flag.StringVar(&o.beforeLabel, "before-label", "", "standalone: label for before image in --compare-png")
	flag.StringVar(&o.afterLabel, "after-label", "", "standalone: label for after image in --compare-png")
	flag.IntVar(&o.cols, "cols", 0, "standalone: grid/ROI column count override")
	flag.IntVar(&o.width, "width", 0, "standalone: sheet logical width override")
	flag.IntVar(&o.scale, "scale", 0, "standalone: sheet device scale factor override")
	flag.BoolVar(&o.noBrowser, "no-browser", false, "standalone: force pure-Go fallback renderer instead of headless browser")
	flag.StringVar(&o.caption, "caption", "", "standalone: caption override for --compare-png or --roi-crop")
	flag.StringVar(&o.badge, "badge", "", "standalone: optional badge label for --roi-crop")
	flag.StringVar(&o.tone, "tone", "", "standalone: optional badge tone (bad|good|info) for --roi-crop")
	flag.Float64Var(&o.minStd, "min-std", 1.5, "standalone: minimum luminance std-dev before PNG is flagged blank")
	flag.Float64Var(&o.minP99, "min-p99", 8.0, "standalone: minimum 99th-percentile gradient before PNG is flagged blurry")
	flag.IntVar(&o.targetPID, "pid", 0, "standalone (--backdrop-capture): target window process ID")
	flag.StringVar(&o.windowClass, "window-class", "", "standalone (--backdrop-capture): target Win32 window class name")
	flag.IntVar(&o.pad, "pad", 16, "standalone (--backdrop-capture): neutral backdrop padding in pixels")
	flag.StringVar(&o.bgHex, "bg", "808080", "standalone (--backdrop-capture): neutral backdrop hex color RRGGBB")
	flag.Parse()
	o.inspectExtra = flag.Args()

	if strings.TrimSpace(o.workspace) == "" {
		wd, err := os.Getwd()
		if err != nil {
			return o, err
		}
		o.workspace = wd
	}
	absWS, err := filepath.Abs(o.workspace)
	if err != nil {
		return o, err
	}
	o.workspace = absWS
	if mode, err := validateStandaloneMode(o); err != nil {
		return o, err
	} else if mode != "" {
		return o, nil
	}

	if strings.TrimSpace(o.evidenceDir) == "" {
		return o, errors.New("missing required --evidence-dir <dir>")
	}
	absEv, err := filepath.Abs(o.evidenceDir)
	if err != nil {
		return o, err
	}
	if isInsideGitRepo(absEv) {
		return o, fmt.Errorf("--evidence-dir %q must be outside any git repository", absEv)
	}
	o.evidenceDir = absEv
	o.browserDriver = strings.ToLower(strings.TrimSpace(o.browserDriver))
	switch o.browserDriver {
	case "auto", "playwright-cli", "builtin":
	default:
		return o, fmt.Errorf("invalid --browser-driver %q (want auto|playwright-cli|builtin)", o.browserDriver)
	}
	o.desktopDriver = strings.ToLower(strings.TrimSpace(o.desktopDriver))
	switch o.desktopDriver {
	case "auto", "cua", "builtin":
	default:
		return o, fmt.Errorf("invalid --desktop-driver %q (want auto|cua|builtin)", o.desktopDriver)
	}
	o.monitor = strings.ToLower(strings.TrimSpace(o.monitor))
	switch o.monitor {
	case "auto", "primary", "secondary":
	default:
		return o, fmt.Errorf("invalid --monitor %q (want auto|primary|secondary)", o.monitor)
	}
	if strings.TrimSpace(o.windowPos) != "" {
		if _, _, ok := parseWindowPos(o.windowPos); !ok {
			return o, fmt.Errorf("invalid --window-pos %q (want x,y integers)", o.windowPos)
		}
	}
	if strings.TrimSpace(o.browser) != "" {
		if _, err := os.Stat(o.browser); err != nil {
			return o, fmt.Errorf("invalid --browser %q: %w", o.browser, err)
		}
	}
	o.prefix = sanitizePrefix(o.prefix)
	return o, nil
}

func isInsideGitRepo(dir string) bool {
	cur := filepath.Clean(dir)
	for {
		if _, err := os.Stat(filepath.Join(cur, ".git")); err == nil {
			return true
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return false
		}
		cur = parent
	}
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
		return "desktop-e2e"
	}
	return b.String()
}

func selectMonitor(mons []MonitorRect, pref string) MonitorRect {
	if len(mons) == 0 {
		return MonitorRect{Name: "fallback", Primary: true, Right: 1280, Bottom: 800, WorkRight: 1280, WorkBottom: 760}
	}
	switch strings.ToLower(pref) {
	case "primary":
		for _, m := range mons {
			if m.Primary {
				return m
			}
		}
	case "secondary":
		for _, m := range mons {
			if !m.Primary {
				return m
			}
		}
	default:
		for _, m := range mons {
			if !m.Primary {
				return m
			}
		}
	}
	return mons[0]
}

func isolatedEnv(homeDir, dbPath, cfgPath string, extra ...string) []string {
	exactSkip := map[string]bool{
		"HOME": true, "USERPROFILE": true, "HOMEDRIVE": true, "HOMEPATH": true,
		"PORT": true, "CONVERSATION_ID": true,
	}
	prefixSkip := []string{"ANTIGRAVITY_", "AGY_DART_", "AGY_FAST_", "SIDECAR_"}
	var out []string
	for _, kv := range os.Environ() {
		k, _, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		up := strings.ToUpper(k)
		if exactSkip[up] {
			continue
		}
		skip := false
		for _, p := range prefixSkip {
			if strings.HasPrefix(up, p) {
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

func buildOrUseBinary(opts options, tmpDir string) (string, error) {
	if strings.TrimSpace(opts.bin) != "" {
		abs, err := filepath.Abs(opts.bin)
		if err != nil {
			return "", err
		}
		if _, err := os.Stat(abs); err != nil {
			return "", err
		}
		return abs, nil
	}
	name := "agy-dart"
	if runtime.GOOS == "windows" {
		name = "agy-dart.exe"
	}
	binPath := filepath.Join(tmpDir, name)
	cmd := exec.Command("go", "build", "-ldflags=-s -w", "-o", binPath, "./cmd/agy-dart")
	cmd.Dir = opts.workspace
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("go build ./cmd/agy-dart failed: %w\n%s", err, string(out))
	}
	return binPath, nil
}

type sidecarProc struct {
	cmd     *exec.Cmd
	baseURL string
	stderr  *lockedBuf
	mu      sync.Mutex
	stopped bool
}

func startSidecarProc(binPath string, args []string, env []string, dir string) (*sidecarProc, error) {
	if len(args) == 0 {
		args = []string{"sidecar"}
	}
	cmd := exec.Command(binPath, args...)
	cmd.Dir = dir
	cmd.Env = env
	configureHiddenCmd(cmd)
	outR, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	errBuf := &lockedBuf{}
	cmd.Stderr = errBuf
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	ch := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(outR)
		for sc.Scan() {
			if u := matchListenURL(sc.Text()); u != "" {
				ch <- u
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
		return nil, fmt.Errorf("sidecar timeout waiting for listen URL (stderr=%q)", errBuf.String())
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
	if s.stopped {
		s.mu.Unlock()
		return s.stderr.Len()
	}
	s.stopped = true
	s.mu.Unlock()
	if s.cmd.Process != nil {
		_ = s.cmd.Process.Kill()
	}
	_ = s.cmd.Wait()
	return s.stderr.Len()
}

func fetchSidecarPageToken(baseURL string) (string, error) {
	c := &http.Client{Timeout: 5 * time.Second}
	resp, err := c.Get(baseURL + "/")
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	re := regexp.MustCompile(`<meta\s+name="agy-dart-token"\s+content="([^"]+)"`)
	if m := re.FindSubmatch(body); len(m) >= 2 {
		return string(m[1]), nil
	}
	return "", fmt.Errorf("meta[name=agy-dart-token] not found in GET /")
}

func postPopout(baseURL, token string, payload map[string]any) (map[string]any, error) {
	b, _ := json.Marshal(payload)
	req, err := http.NewRequest("POST", baseURL+"/api/popout", bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Agy-Dart-Token", token)
	resp, err := (&http.Client{Timeout: 8 * time.Second}).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var out map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		return out, fmt.Errorf("POST /api/popout HTTP %d: %v", resp.StatusCode, out)
	}
	return out, nil
}

func waitSSEContains(ctx context.Context, baseURL, token, substr string, timeout time.Duration) error {
	sctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(sctx, "GET", baseURL+"/api/island-stream", nil)
	if err != nil {
		return err
	}
	req.Header.Set("X-Agy-Dart-Token", token)
	resp, err := (&http.Client{}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 0, 16*1024), 512*1024)
	for sc.Scan() {
		if strings.Contains(sc.Text(), substr) {
			return nil
		}
	}
	return fmt.Errorf("SSE /api/island-stream did not contain %q within %s", substr, timeout)
}

func seedSearchDoc(ctx context.Context, binPath string, env []string, fixtureDir string) error {
	sample := filepath.Join(fixtureDir, "sample.md")
	if err := os.WriteFile(sample, []byte("# Desktop E2E Fixture\n\nToken: agyDartDesktopToken\n"), 0o644); err != nil {
		return err
	}
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, binPath, "mcp", "context")
	cmd.Dir = fixtureDir
	cmd.Env = env
	configureHiddenCmd(cmd)
	inW, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	outR, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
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
	for _, line := range []string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05","capabilities":{},"clientInfo":{"name":"desktope2e-seed","version":"1.0.0"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized","params":{}}`,
		fmt.Sprintf(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"ctx_index","arguments":{"cwd":%q,"path":%q,"label":"desktop-e2e-seed"}}}`, fixtureDir, sample),
	} {
		_, _ = inW.Write([]byte(line + "\n"))
	}
	_ = inW.Close()
	sc := bufio.NewScanner(outR)
	for sc.Scan() {
		if strings.Contains(sc.Text(), `"id":2`) {
			return nil
		}
	}
	return fmt.Errorf("ctx_index seed returned no id=2 response")
}

func truncateStr(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen]
}

func envValue(env []string, key string) string {
	prefix := key + "="
	for i := len(env) - 1; i >= 0; i-- {
		if strings.HasPrefix(env[i], prefix) {
			return strings.TrimPrefix(env[i], prefix)
		}
	}
	return ""
}

func missingDriverRecommendations(opts options, pwFound string, cuaAvailable bool) []string {
	var recs []string
	if opts.browserDriver != "builtin" && pwFound == "" {
		recs = append(recs, "playwright-cli not detected: install @playwright/cli (e.g. `PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD=1 npm install -g @playwright/cli` to reuse system Chrome/Edge without downloading extra browsers) for full Tier 1 visible-browser E2E; fell back automatically to the built-in pure-Go visible CDP driver.")
	}
	if opts.desktopDriver != "builtin" && !cuaAvailable {
		recs = append(recs, "cua-driver not detected: install cua-driver (https://github.com/trycua/cua) for full Tier 1 cross-platform OS window inspection/control; fell back automatically to the built-in pure-Go OS driver.")
	}
	return recs
}

func run() error {
	opts, err := parseFlags()
	if err != nil {
		return err
	}
	if opts.checkFeatures {
		return runCheckFeatures(opts.workspace)
	}
	if handled, err := maybeRunStandaloneVisualTool(opts); handled {
		return err
	}
	if err := os.MkdirAll(opts.evidenceDir, 0o755); err != nil {
		return err
	}
	ctx := context.Background()

	tmpDir, err := os.MkdirTemp("", "agy-desktope2e-*")
	if err != nil {
		return err
	}

	homeDir := filepath.Join(tmpDir, "home")
	fixtureDir := filepath.Join(tmpDir, "fixture")
	_ = os.MkdirAll(homeDir, 0o755)
	_ = os.MkdirAll(fixtureDir, 0o755)
	dbPath := filepath.Join(tmpDir, "context.db")
	cfgPath := filepath.Join(tmpDir, "config.json")
	_ = os.WriteFile(cfgPath, []byte(fmt.Sprintf("{\"dbPath\":%q}\n", dbPath)), 0o644)

	binPath, err := buildOrUseBinary(opts, tmpDir)
	if err != nil {
		_ = os.RemoveAll(tmpDir)
		return err
	}

	mons := detectMonitors()
	targetMon := selectMonitor(mons, opts.monitor)
	interactive := hasInteractiveDisplay()
	browserPath, _ := findSystemBrowser(opts.browser)
	pwFound := resolvePlaywrightCLI(opts.playwrightCLI, opts.browserDriver)

	cua := resolveCUAClient(opts.cuaDriver, opts.desktopDriver, "agy-desktope2e-"+opts.prefix)
	if opts.desktopDriver == "cua" && !cua.available {
		_ = os.RemoveAll(tmpDir)
		return fmt.Errorf("requested --desktop-driver cua but cua-driver executable not found")
	}
	var cuaStatusTxt string
	if cua.available {
		_, cuaStatusTxt, _ = cua.status(ctx)
		if interactive && (opts.desktopDriver == "cua" || opts.desktopDriver == "auto") {
			if err := cua.ensureRunning(ctx); err != nil && opts.desktopDriver == "cua" {
				_ = cua.stopIfStarted(ctx)
				_ = os.RemoveAll(tmpDir)
				return fmt.Errorf("requested --desktop-driver cua failed: %w", err)
			}
		}
	}

	recs := missingDriverRecommendations(opts, pwFound, cua.available)
	for _, rec := range recs {
		fmt.Fprintf(os.Stderr, "[desktope2e] recommendation: %s\n", rec)
	}

	report := DesktopE2EReport{
		GeneratedAtUTC:  time.Now().UTC().Format(time.RFC3339),
		Prefix:          opts.prefix,
		Recommendations: recs,
		Env: map[string]any{
			"os":                  runtime.GOOS,
			"arch":                runtime.GOARCH,
			"interactive_display": interactive,
			"monitors":            mons,
			"selected_monitor":    targetMon,
			"browser_path":        browserPath,
		},
		Drivers: map[string]any{
			"browser_driver_requested": opts.browserDriver,
			"desktop_driver_requested": opts.desktopDriver,
			"playwright_cli_detected":  pwFound,
			"cua_driver_detected":      cua.bin,
			"cua_initial_status":       cuaStatusTxt,
			"cua_was_running":          cua.wasRunning,
		},
		WindowBounds: map[string]any{},
		Cleanup:      map[string]any{},
	}

	installRes, installSteps := runInstallFlow(ctx, binPath, opts.hookFastBin, opts.workspace, tmpDir)
	report.InstallFlow = installRes
	report.Steps = append(report.Steps, installSteps...)

	mutexSuffix := fmt.Sprintf("e2e_%d", time.Now().UnixNano()%1_000_000_000)
	crashLog := filepath.Join(tmpDir, "island-crash.log")
	baseEnv := isolatedEnv(homeDir, dbPath, cfgPath,
		"AGY_DART_ISLAND_MUTEX_SUFFIX="+mutexSuffix,
		"AGY_DART_ISLAND_LOG_PATH="+crashLog,
	)
	if err := seedSearchDoc(ctx, binPath, baseEnv, fixtureDir); err != nil {
		report.Steps = append(report.Steps, StepResult{Name: "seed_search_doc", Status: "fail", Error: err.Error()})
	} else {
		report.Steps = append(report.Steps, StepResult{Name: "seed_search_doc", Status: "pass", Detail: "indexed agyDartDesktopToken"})
	}

	scEnv := append(append([]string(nil), baseEnv...),
		"PORT=0",
		"AGY_DART_DISABLE_LIVENESS_GUARD=1",
	)
	scProc, err := startSidecarProc(binPath, []string{"sidecar"}, scEnv, homeDir)
	if err != nil {
		report.Steps = append(report.Steps, StepResult{Name: "sidecar_start", Status: "fail", Error: err.Error()})
	} else {
		defer scProc.stop()
		token, err := fetchSidecarPageToken(scProc.baseURL)
		if err != nil {
			report.Steps = append(report.Steps, StepResult{Name: "sidecar_token", Status: "fail", Error: err.Error()})
		} else {
			report.Steps = append(report.Steps, StepResult{Name: "sidecar_start", Status: "pass", Detail: scProc.baseURL})

			brRes, brSteps := runBrowserDashboard(ctx, opts, scProc.baseURL, token, tmpDir, targetMon, cua)
			report.Browser = brRes
			report.Steps = append(report.Steps, brSteps...)
			report.Drivers["browser_driver_used"] = brRes.DriverUsed
			report.WindowBounds["browser"] = map[string]any{"pos": brRes.WindowPos, "size": brRes.WindowSize}

			islRes, islSteps := runIslandE2E(ctx, opts, binPath, scProc.baseURL, token, tmpDir, baseEnv, scProc, cua, targetMon)
			report.Island = islRes
			report.Steps = append(report.Steps, islSteps...)
			report.Drivers["desktop_driver_used"] = islRes.DriverUsed
			report.WindowBounds["island_pill"] = islRes.Bounds
			report.WindowBounds["island_expanded"] = islRes.ExpandedBounds
			report.ClipboardGuard = islRes.ClipboardGuard
			report.FocusGuard = islRes.FocusGuard
		}
		scStderr := scProc.stop()
		report.Cleanup["sidecar_stderr_bytes"] = scStderr
	}

	if err := cua.stopIfStarted(ctx); err != nil {
		report.Cleanup["cua_stop_error"] = err.Error()
		report.Steps = append(report.Steps, StepResult{Name: "cua_cleanup_stop", Status: "fail", Error: err.Error()})
	} else {
		report.Cleanup["cua_started_by_us"] = cua.startedByUs
		report.Cleanup["cua_stopped_by_us"] = cua.stoppedByUs
	}

	var sheetItems []ContactSheetItem
	var allShots []string
	if report.Browser != nil {
		allShots = append(allShots, report.Browser.Screenshots...)
	}
	if report.Island != nil {
		allShots = append(allShots, report.Island.Screenshots...)
	}
	for _, p := range allShots {
		lbl := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(p), opts.prefix+"--"), ".png")
		m := inspectPNG(lbl, p)
		report.Screenshots = append(report.Screenshots, m)
		if m.Blank || m.Blurry || m.Error != "" {
			report.Steps = append(report.Steps, StepResult{Name: "png_quality_" + lbl, Status: "fail", Error: fmt.Sprintf("blank=%v blurry=%v err=%s std=%.2f p99=%.2f", m.Blank, m.Blurry, m.Error, m.StdLuma, m.P99Grad)})
		} else {
			sheetItems = append(sheetItems, ContactSheetItem{Label: lbl, Path: p})
		}
	}

	if len(sheetItems) > 0 {
		sheetPath := filepath.Join(opts.evidenceDir, opts.prefix+"--contact-sheet.png")
		if err := renderContactSheet(sheetItems, sheetPath); err != nil {
			report.Steps = append(report.Steps, StepResult{Name: "contact_sheet", Status: "fail", Error: err.Error()})
		} else {
			report.ContactSheet = sheetPath
			report.Steps = append(report.Steps, StepResult{Name: "contact_sheet", Status: "pass", Detail: filepath.Base(sheetPath)})
		}
	}

	_ = os.RemoveAll(tmpDir)
	report.Cleanup["temp_dir_removed"] = tmpDir

	missingEv := 0
	for _, p := range allShots {
		if _, err := os.Stat(p); err != nil {
			missingEv++
		}
	}
	report.Cleanup["evidence_files_missing"] = missingEv

	ok := missingEv == 0
	for _, st := range report.Steps {
		if st.Status == "fail" {
			ok = false
			break
		}
	}
	report.OK = ok

	reportPath := filepath.Join(opts.evidenceDir, opts.prefix+"--desktop-e2e.json")
	b, _ := json.MarshalIndent(report, "", "  ")
	if err := os.WriteFile(reportPath, append(b, '\n'), 0o644); err != nil {
		return err
	}

	fmt.Println(string(b))
	if !ok {
		return fmt.Errorf("desktop E2E failed; see %s", reportPath)
	}
	return nil
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
