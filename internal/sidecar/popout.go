package sidecar

import (
	"context"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"

	agydart "agy-dart"
	"agy-dart/internal/config"
	"agy-dart/internal/store"
)

type PopoutRequest struct {
	Action      PopoutAction `json:"action"`
	Enabled     *bool        `json:"enabled,omitempty"`
	FocusOnly   *bool        `json:"hostOnly,omitempty"`
	AlwaysOnTop *bool        `json:"alwaysOnTop,omitempty"`
	Theme       string       `json:"theme,omitempty"`
	Palette     string       `json:"palette,omitempty"`
	Lang        string       `json:"lang,omitempty"`
	ShowQuota   *bool        `json:"showQuota,omitempty"`
	AutoLaunch  *bool        `json:"autoLaunch,omitempty"`
	Browser     string       `json:"browser,omitempty"`
}

type PopoutStatus struct {
	OK                   bool   `json:"ok"`
	Open                 bool   `json:"open"`
	FocusedExisting      bool   `json:"focusedExisting,omitempty"`
	AlwaysOnTop          bool   `json:"alwaysOnTop"`
	AlwaysOnTopSupported bool   `json:"alwaysOnTopSupported"`
	PopoutURL            string `json:"popoutUrl"`
	WindowTitle          string `json:"windowTitle"`
	Mode                 string `json:"mode,omitempty"`
	Browser              string `json:"browser,omitempty"`
	Theme                string `json:"theme,omitempty"`
	Palette              string `json:"palette,omitempty"`
	Lang                 string `json:"lang,omitempty"`
	ShowQuota            bool   `json:"showQuota"`
	HostOnly             bool   `json:"hostOnly"`
	AutoLaunch           bool   `json:"autoLaunch"`
	PersistedAutoLaunch  *bool  `json:"persistedAutoLaunch,omitempty"`
	PrefsSeq             int64  `json:"prefsSeq"`
	FocusSeq             int64  `json:"focusSeq"`
	SuppressedInTest     bool   `json:"suppressedInTest,omitempty"`
	Error                string `json:"error,omitempty"`
}

type PopoutManager struct {
	mu          sync.Mutex
	env         config.Env
	db          *store.DB
	cfg         *config.Provider
	mode        Mode
	child       *exec.Cmd
	open        bool
	opening     bool
	alwaysOnTop bool
	showQuota   *bool
	hostOnly    *bool
	autoLaunch  *bool
	popoutMode  string
	browser     string
	theme       string
	palette     string
	lang        string
	prefsSeq    int64
	focusSeq    int64
	baseURL     string
	token       string
	companionLn net.Listener
	companionSv *http.Server
	handlerFn   func(token string) http.Handler
}

func NewPopoutManager(env config.Env, mode Mode, baseURL string, token string, handlerFn func(token string) http.Handler) *PopoutManager {
	if env == nil {
		env = config.OSEnv()
	}
	return &PopoutManager{
		env:       env,
		mode:      mode,
		baseURL:   baseURL,
		token:     token,
		handlerFn: handlerFn,
	}
}

func (m *PopoutManager) SetBaseURL(u string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.baseURL = u
}

func (m *PopoutManager) AttachRuntime(db *store.DB, cfg *config.Provider) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if db != nil {
		m.db = db
	}
	if cfg != nil {
		m.cfg = cfg
	}
}

func (m *PopoutManager) SyncAppearance(theme, palette, lang string, bumpPrefs bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	changed := false
	t := strings.ToLower(strings.TrimSpace(theme))
	if validEffectiveThemes[t] && m.theme != t {
		m.theme = t
		changed = true
	}
	p := strings.ToLower(strings.TrimSpace(palette))
	if validUIPalettes[p] && m.palette != p {
		m.palette = p
		changed = true
	}
	l := strings.ToLower(strings.TrimSpace(lang))
	if validUILocales[l] && m.lang != l {
		m.lang = l
		changed = true
	}
	if bumpPrefs && changed {
		m.prefsSeq++
	}
}

func (m *PopoutManager) resolveBoolPrefLocked(slot **bool, key store.MetaKey[string], fallback bool) bool {
	if *slot != nil {
		return **slot
	}
	if m.db != nil {
		if raw, ok, err := store.GetMeta(m.db.Q, key); err == nil && ok && (raw == "0" || raw == "1") {
			v := raw == "1"
			*slot = &v
			return v
		}
	}
	return fallback
}

func (m *PopoutManager) resolveAutoLaunchLocked() bool {
	fallback := false
	if m.cfg != nil {
		cfgSnap := m.cfg.Current()
		if cfgSnap.SourceOf("islandAutoLaunch") == config.SourceEnv {
			return cfgSnap.IslandAutoLaunch
		}
		fallback = cfgSnap.IslandAutoLaunch
	}
	return m.resolveBoolPrefLocked(&m.autoLaunch, store.KeyIslandAutoLaunch(), fallback)
}

func (m *PopoutManager) setBoolPref(enabled *bool, key store.MetaKey[string], slot **bool) PopoutStatus {
	if enabled == nil {
		return PopoutStatus{OK: false, Error: "Field 'enabled' must be a boolean"}
	}
	v := *enabled
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.db != nil {
		_ = store.SetMeta(m.db.Q, key, bool01(v))
	}
	*slot = &v
	m.prefsSeq++
	return m.statusLocked()
}

func (m *PopoutManager) resolveAppearanceLocked() (theme, palette, lang string) {
	theme = m.theme
	palette = m.palette
	lang = m.lang
	var app store.UIAppearance
	var hasApp bool
	if m.db != nil {
		if existing, ok := store.LoadUIAppearance(m.db.Q); ok {
			app = existing
			hasApp = true
		}
	}
	if !validEffectiveThemes[theme] {
		if hasApp && validEffectiveThemes[strings.ToLower(strings.TrimSpace(app.Theme))] {
			theme = strings.ToLower(strings.TrimSpace(app.Theme))
		} else {
			theme = "light"
		}
	}
	if !validUIPalettes[palette] {
		if hasApp && validUIPalettes[strings.ToLower(strings.TrimSpace(app.Palette))] {
			palette = strings.ToLower(strings.TrimSpace(app.Palette))
		} else {
			palette = "macaron"
		}
	}
	if !validUILocales[lang] {
		if m.env != nil {
			for _, k := range []string{"AGY_DART_UI_LANG", "AGY_DART_LANG"} {
				if v, ok := m.env.Lookup(k); ok {
					low := strings.ToLower(strings.TrimSpace(v))
					if validUILocales[low] {
						lang = low
						break
					}
				}
			}
		}
		if !validUILocales[lang] && hasApp {
			low := strings.ToLower(strings.TrimSpace(app.Lang))
			if validUILocales[low] {
				lang = low
			}
		}
		if !validUILocales[lang] && m.cfg != nil {
			cfgSnap := m.cfg.Current()
			if cfgSnap.SourceOf("uiLang") != config.SourceDefault {
				low := strings.ToLower(strings.TrimSpace(cfgSnap.UILang))
				if validUILocales[low] {
					lang = low
				}
			}
		}
	}
	return theme, palette, lang
}

func (m *PopoutManager) Status() PopoutStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.statusLocked()
}

func (m *PopoutManager) statusLocked() PopoutStatus {
	popURL := ""
	if m.baseURL != "" {
		popURL = strings.TrimRight(m.baseURL, "/") + "/?popout=1"
	}
	theme, palette, lang := m.resolveAppearanceLocked()
	return PopoutStatus{
		OK:                   true,
		Open:                 m.open,
		AlwaysOnTop:          m.alwaysOnTop,
		AlwaysOnTopSupported: runtime.GOOS == "windows" || runtime.GOOS == "darwin",
		PopoutURL:            popURL,
		WindowTitle:          PopoutWindowTitle,
		Mode:                 m.popoutMode,
		Browser:              m.browser,
		Theme:                theme,
		Palette:              palette,
		Lang:                 lang,
		ShowQuota:            m.resolveBoolPrefLocked(&m.showQuota, store.KeyIslandShowQuota(), true),
		HostOnly:             m.resolveBoolPrefLocked(&m.hostOnly, store.KeyIslandHostOnly(), true),
		AutoLaunch:           m.resolveAutoLaunchLocked(),
		PrefsSeq:             m.prefsSeq,
		FocusSeq:             m.focusSeq,
	}
}

func (m *PopoutManager) EnsureCompanion() (string, string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.baseURL != "" && m.token != "" {
		return m.baseURL, m.token, nil
	}
	if m.handlerFn == nil {
		return "", "", fmt.Errorf("companion handler unavailable")
	}
	tok, err := GenerateToken()
	if err != nil {
		return "", "", err
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", "", err
	}
	addr := ln.Addr().(*net.TCPAddr)
	baseURL := fmt.Sprintf("http://127.0.0.1:%d", addr.Port)
	srv := &http.Server{
		Handler: m.handlerFn(string(tok)),
	}
	m.companionLn = ln
	m.companionSv = srv
	m.baseURL = baseURL
	m.token = string(tok)
	go func() {
		_ = srv.Serve(ln)
	}()
	return baseURL, string(tok), nil
}

func (m *PopoutManager) Close() {
	m.mu.Lock()
	child := m.child
	m.child = nil
	m.open = false
	m.opening = false
	m.popoutMode = ""
	m.browser = ""
	srv := m.companionSv
	m.companionSv = nil
	m.companionLn = nil
	if m.mode == ModeSidecarApp {
		m.baseURL = ""
		m.token = ""
	}
	m.mu.Unlock()
	if child != nil && child.Process != nil {
		_ = child.Process.Kill()
	}
	if srv != nil {
		_ = srv.Close()
	}
}

func (m *PopoutManager) watchChild(cmd *exec.Cmd, onExit func(error)) {
	err := cmd.Wait()
	if onExit != nil {
		onExit(err)
	}
	m.mu.Lock()
	if m.child == cmd {
		m.child = nil
		m.open = false
		m.popoutMode = ""
		m.browser = ""
	}
	m.mu.Unlock()
}

func (m *PopoutManager) Handle(_ context.Context, req PopoutRequest) PopoutStatus {
	action := strings.ToLower(strings.TrimSpace(string(req.Action)))
	if action == "" {
		action = "status"
	}
	applyAlwaysOnTop := func() {
		if req.AlwaysOnTop != nil {
			m.mu.Lock()
			m.alwaysOnTop = *req.AlwaysOnTop
			m.mu.Unlock()
		}
	}
	switch action {
	case "status", "pin":
		applyAlwaysOnTop()
		return m.Status()
	case "setalwaysontop":
		if req.Enabled == nil {
			return PopoutStatus{OK: false, Error: "Field 'enabled' must be a boolean"}
		}
		m.mu.Lock()
		m.alwaysOnTop = *req.Enabled
		m.prefsSeq++
		st := m.statusLocked()
		m.mu.Unlock()
		return st
	case "setshowquota":
		return m.setBoolPref(req.Enabled, store.KeyIslandShowQuota(), &m.showQuota)
	case "sethostonly":
		return m.setBoolPref(req.Enabled, store.KeyIslandHostOnly(), &m.hostOnly)
	case "setautolaunch":
		st := m.setBoolPref(req.Enabled, store.KeyIslandAutoLaunch(), &m.autoLaunch)
		if st.OK && req.Enabled != nil {
			v := *req.Enabled
			st.PersistedAutoLaunch = &v
		}
		return st
	case "theme", "settheme":
		theme := strings.ToLower(strings.TrimSpace(req.Theme))
		palette := strings.ToLower(strings.TrimSpace(req.Palette))
		lang := strings.ToLower(strings.TrimSpace(req.Lang))
		if action == "settheme" || theme != "" {
			if !validEffectiveThemes[theme] {
				return PopoutStatus{OK: false, Error: "Field 'theme' must be 'light' or 'mocha'"}
			}
		}
		if palette != "" && !validUIPalettes[palette] {
			return PopoutStatus{OK: false, Error: "Field 'palette' must be a supported palette"}
		}
		if lang != "" && !validUILocales[lang] {
			return PopoutStatus{OK: false, Error: "Field 'lang' must be 'zh' or 'en'"}
		}
		m.mu.Lock()
		if theme != "" {
			m.theme = theme
		}
		if palette != "" {
			m.palette = palette
		}
		if lang != "" {
			m.lang = lang
		}
		m.prefsSeq++
		st := m.statusLocked()
		m.mu.Unlock()
		return st
	case "close":
		m.Close()
		return m.Status()
	case "open":
		m.mu.Lock()
		if req.AlwaysOnTop != nil {
			m.alwaysOnTop = *req.AlwaysOnTop
		}
		if t := strings.ToLower(strings.TrimSpace(req.Theme)); validEffectiveThemes[t] {
			m.theme = t
		}
		if p := strings.ToLower(strings.TrimSpace(req.Palette)); validUIPalettes[p] {
			m.palette = p
		}
		if l := strings.ToLower(strings.TrimSpace(req.Lang)); validUILocales[l] {
			m.lang = l
		}
		if m.open || m.opening {
			m.focusSeq++
			st := m.statusLocked()
			m.mu.Unlock()
			st.FocusedExisting = true
			return st
		}
		m.opening = true
		m.mu.Unlock()

		clearOpening := func() {
			m.mu.Lock()
			m.opening = false
			m.mu.Unlock()
		}

		baseURL, token, err := m.EnsureCompanion()
		if err != nil {
			clearOpening()
			return PopoutStatus{OK: false, Error: err.Error()}
		}
		popURL := strings.TrimRight(baseURL, "/") + "/?popout=1"
		if !isLoopbackHTTPURL(popURL) {
			clearOpening()
			return PopoutStatus{OK: false, Error: "non_loopback_popout_url"}
		}
		if v, ok := m.env.Lookup("AGY_DART_DISABLE_POPOUT_SPAWN"); ok && v == "1" {
			m.mu.Lock()
			m.opening = false
			m.open = true
			if m.popoutMode == "" {
				m.popoutMode = "island"
			}
			st := m.statusLocked()
			m.mu.Unlock()
			st.PopoutURL = popURL
			st.SuppressedInTest = true
			return st
		}
		browserName, child, onExit, launchErr := m.launchCompanionProcess(baseURL, popURL, token, req)
		if launchErr != nil {
			clearOpening()
			return PopoutStatus{OK: false, PopoutURL: popURL, Error: launchErr.Error()}
		}
		m.mu.Lock()
		m.opening = false
		m.child = child
		m.open = true
		m.browser = browserName
		if m.popoutMode == "" {
			m.popoutMode = "island"
		}
		st := m.statusLocked()
		m.mu.Unlock()
		if child != nil {
			go m.watchChild(child, onExit)
		}
		st.PopoutURL = popURL
		return st
	default:
		return PopoutStatus{OK: false, Error: "unknown popout action"}
	}
}

func isLoopbackHTTPURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || !strings.EqualFold(u.Scheme, "http") {
		return false
	}
	h := strings.ToLower(u.Hostname())
	return h == "127.0.0.1" || h == "localhost" || h == "::1"
}

func bool01(v bool) string {
	if v {
		return "1"
	}
	return "0"
}

func applyPopoutPrefOverrides(st PopoutStatus, req PopoutRequest) PopoutStatus {
	if t := strings.ToLower(strings.TrimSpace(req.Theme)); validEffectiveThemes[t] {
		st.Theme = t
	}
	if p := strings.ToLower(strings.TrimSpace(req.Palette)); validUIPalettes[p] {
		st.Palette = p
	}
	if l := strings.ToLower(strings.TrimSpace(req.Lang)); validUILocales[l] {
		st.Lang = l
	}
	if req.AlwaysOnTop != nil {
		st.AlwaysOnTop = *req.AlwaysOnTop
	}
	if req.FocusOnly != nil {
		st.HostOnly = *req.FocusOnly
	}
	return st
}

// buildWindowsIslandEnv produces the exact environment contract read by internal/islandwin/config.go.
// Tokens and API base URLs are passed strictly via process environment, never CLI argv.
func buildWindowsIslandEnv(baseURL, token string, st PopoutStatus, req PopoutRequest, parentPID int) []string {
	st = applyPopoutPrefOverrides(st, req)
	if req.ShowQuota != nil {
		st.ShowQuota = *req.ShowQuota
	}
	if req.AutoLaunch != nil {
		st.AutoLaunch = *req.AutoLaunch
	}

	env := []string{
		"AGY_DART_ISLAND_API_BASE=" + strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		"AGY_DART_ISLAND_TOKEN=" + token,
		"AGY_DART_ISLAND_THEME=" + st.Theme,
		"AGY_DART_ISLAND_PALETTE=" + st.Palette,
		"AGY_DART_ISLAND_LANG=" + st.Lang,
		"AGY_DART_ISLAND_PIN=" + bool01(st.AlwaysOnTop),
		"AGY_DART_ISLAND_SHOW_QUOTA=" + bool01(st.ShowQuota),
		"AGY_DART_ISLAND_HOST_ONLY=" + bool01(st.HostOnly),
		"AGY_DART_ISLAND_AUTO_LAUNCH=" + bool01(st.AutoLaunch),
	}
	if parentPID > 1 {
		env = append(env, "AGY_DART_ISLAND_PARENT_PID="+strconv.Itoa(parentPID))
	}
	return env
}

// buildMacOSIslandEnv produces the exact environment contract read by sidecars/dashboard/popout-island-mac.js.
// Target URL and preferences are passed strictly via process environment, never CLI argv.
// The standalone CSRF token is intentionally omitted: StandaloneFront's PageRenderer injects
// <meta name="agy-dart-token"> into HTML, and ?token= would make api-client.ts misclassify
// the island as sidecar-app (skipping SSE and sending dual auth headers).
func buildMacOSIslandEnv(baseURL string, st PopoutStatus, req PopoutRequest, parentPID int) []string {
	st = applyPopoutPrefOverrides(st, req)

	q := url.Values{}
	q.Set("popout", "1")
	q.Set("frameless", "1")
	if st.Theme != "" {
		q.Set("theme", st.Theme)
	}
	if st.Palette != "" {
		q.Set("palette", st.Palette)
	}
	if reqLang := strings.ToLower(strings.TrimSpace(req.Lang)); validUILocales[reqLang] {
		q.Set("lang", reqLang)
	}
	islandURL := strings.TrimRight(strings.TrimSpace(baseURL), "/") + "/?" + q.Encode()

	env := []string{
		"AGY_DART_ISLAND_URL=" + islandURL,
		"AGY_DART_ISLAND_PIN=" + bool01(st.AlwaysOnTop),
		"AGY_DART_ISLAND_HOST_ONLY=" + bool01(st.HostOnly),
	}
	if parentPID > 1 {
		env = append(env, "AGY_DART_ISLAND_PARENT_PID="+strconv.Itoa(parentPID))
	}
	return env
}

// writeTempMacOSIslandScript creates a 0600, O_EXCL temp file with an unpredictable name.
func writeTempMacOSIslandScript(script []byte) (string, func(), error) {
	f, err := os.CreateTemp("", "agy-dart-island-*.js")
	if err != nil {
		return "", nil, err
	}
	path := f.Name()
	cleanup := func() { _ = os.Remove(path) }
	if _, err := f.Write(script); err != nil {
		_ = f.Close()
		cleanup()
		return "", nil, err
	}
	if err := f.Close(); err != nil {
		cleanup()
		return "", nil, err
	}
	return path, cleanup, nil
}

// nativeWindowsIslandSupported mirrors the build constraint of
// internal/islandwin/run_windows.go: elsewhere "agy-dart island" only prints
// an unsupported-platform error, so the launcher must use a browser instead.
func nativeWindowsIslandSupported(goos, goarch string) bool {
	return goos == "windows" && (goarch == "amd64" || goarch == "arm64")
}

var ambientIslandEnvStripKeys = map[string]bool{
	"AGY_DART_ISLAND_DEMO":          true,
	"AGY_DART_ISLAND_DEMO_DUMP_DIR": true,
	"AGY_DART_ISLAND_SMOKE_EXIT_MS": true,
	"AGY_DART_ISLAND_CONV_ID":       true,
}

func mergeWindowsIslandEnv(baseEnv, islandEnv []string) []string {
	overrides := make(map[string]bool, len(islandEnv))
	for _, kv := range islandEnv {
		if k, _, ok := strings.Cut(kv, "="); ok && k != "" {
			overrides[strings.ToUpper(k)] = true
		}
	}
	out := make([]string, 0, len(baseEnv)+len(islandEnv))
	for _, kv := range baseEnv {
		k, _, ok := strings.Cut(kv, "=")
		if !ok || k == "" {
			continue
		}
		upper := strings.ToUpper(k)
		if ambientIslandEnvStripKeys[upper] || overrides[upper] {
			continue
		}
		out = append(out, kv)
	}
	return append(out, islandEnv...)
}

// windowsIslandCommand runs the island built into exe without a console
// window. The API URL and token stay in islandEnv because argv is readable by
// other processes.
func windowsIslandCommand(exe string, islandEnv []string) *exec.Cmd {
	cmd := exec.Command(exe, "island")
	cmd.Env = mergeWindowsIslandEnv(os.Environ(), islandEnv)
	hideConsoleWindow(cmd)
	return cmd
}

const maxIslandStderrBytes = 4096

type boundedStderrBuffer struct {
	mu        sync.Mutex
	limit     int
	buf       []byte
	truncated bool
}

func (b *boundedStderrBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.limit <= 0 {
		b.truncated = b.truncated || len(p) > 0
		return len(p), nil
	}
	rem := b.limit - len(b.buf)
	if rem > 0 {
		if len(p) <= rem {
			b.buf = append(b.buf, p...)
		} else {
			b.buf = append(b.buf, p[:rem]...)
			b.truncated = true
		}
	} else if len(p) > 0 {
		b.truncated = true
	}
	return len(p), nil
}

func (b *boundedStderrBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := strings.TrimSpace(string(b.buf))
	if out == "" {
		return ""
	}
	if b.truncated {
		return out + " (truncated)"
	}
	return out
}

func (m *PopoutManager) launchCompanionProcess(baseURL, popURL, token string, req PopoutRequest) (string, *exec.Cmd, func(error), error) {
	st := m.Status()
	parentPID := os.Getpid()

	if nativeWindowsIslandSupported(runtime.GOOS, runtime.GOARCH) && strings.ToLower(req.Browser) != "browser" {
		if exe, err := os.Executable(); err == nil {
			cmd := windowsIslandCommand(exe, buildWindowsIslandEnv(baseURL, token, st, req, parentPID))
			if err := cmd.Start(); err == nil {
				return "native-island-win", cmd, nil, nil
			}
		}
	}

	if runtime.GOOS == "darwin" && strings.ToLower(req.Browser) != "browser" {
		if script := agydart.PopoutIslandMacScript(); len(script) > 0 {
			if tmpScript, cleanup, err := writeTempMacOSIslandScript(script); err == nil {
				cmd := exec.Command("osascript", "-l", "JavaScript", tmpScript)
				cmd.Env = append(os.Environ(), buildMacOSIslandEnv(baseURL, st, req, parentPID)...)
				stderrBuf := &boundedStderrBuffer{limit: maxIslandStderrBytes}
				cmd.Stderr = stderrBuf
				if err := cmd.Start(); err == nil {
					onExit := func(wErr error) {
						if wErr != nil {
							detail := ""
							if msg := stderrBuf.String(); msg != "" {
								detail = ": " + msg
							}
							log.Printf("agy-dart popout: macOS island exited with error: %v%s", wErr, detail)
						}
						cleanup()
					}
					return "macos-wkwebview", cmd, onExit, nil
				}
				cleanup()
			}
		}
	}

	for _, candidate := range []string{"msedge", "google-chrome", "chromium", "firefox"} {
		if p, err := exec.LookPath(candidate); err == nil {
			arg := "--app=" + popURL
			if candidate == "firefox" {
				arg = popURL
			}
			cmd := exec.Command(p, arg)
			if err := cmd.Start(); err == nil {
				return candidate, cmd, nil, nil
			}
		}
	}
	return "", nil, nil, fmt.Errorf("no companion browser or native island binary available")
}
