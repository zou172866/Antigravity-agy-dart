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

func (m *PopoutManager) resolveShowQuotaLocked() bool {
	if m.showQuota != nil {
		return *m.showQuota
	}
	if m.db != nil {
		if raw, ok, err := store.GetMeta(m.db.Q, store.KeyIslandShowQuota()); err == nil && ok {
			if raw == "0" {
				v := false
				m.showQuota = &v
				return false
			}
			if raw == "1" {
				v := true
				m.showQuota = &v
				return true
			}
		}
	}
	return true
}

func (m *PopoutManager) resolveHostOnlyLocked() bool {
	if m.hostOnly != nil {
		return *m.hostOnly
	}
	if m.db != nil {
		if raw, ok, err := store.GetMeta(m.db.Q, store.KeyIslandHostOnly()); err == nil && ok {
			if raw == "0" {
				v := false
				m.hostOnly = &v
				return false
			}
			if raw == "1" {
				v := true
				m.hostOnly = &v
				return true
			}
		}
	}
	return true
}

func (m *PopoutManager) resolveAutoLaunchLocked() bool {
	var cfgSnap config.Snapshot
	hasCfg := false
	if m.cfg != nil {
		cfgSnap = m.cfg.Current()
		hasCfg = true
		if cfgSnap.SourceOf("islandAutoLaunch") == config.SourceEnv {
			return cfgSnap.IslandAutoLaunch
		}
	}
	if m.autoLaunch != nil {
		return *m.autoLaunch
	}
	if m.db != nil {
		if raw, ok, err := store.GetMeta(m.db.Q, store.KeyIslandAutoLaunch()); err == nil && ok {
			if raw == "0" {
				v := false
				m.autoLaunch = &v
				return false
			}
			if raw == "1" {
				v := true
				m.autoLaunch = &v
				return true
			}
		}
	}
	if hasCfg {
		return cfgSnap.IslandAutoLaunch
	}
	return false
}

func (m *PopoutManager) resolveAppearanceLocked() (theme, palette, lang string) {
	theme = m.theme
	palette = m.palette
	lang = m.lang
	var app store.UIAppearance
	var hasApp bool
	if m.db != nil {
		if existing, ok, err := store.GetMeta(m.db.Q, store.KeyUIAppearance()); err == nil && ok {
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
			low := strings.ToLower(strings.TrimSpace(m.cfg.Current().UILang))
			if validUILocales[low] {
				lang = low
			}
		}
		if !validUILocales[lang] {
			lang = "en"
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
		AlwaysOnTop:          m.alwaysOnTop,
		AlwaysOnTopSupported: runtime.GOOS == "windows" || runtime.GOOS == "darwin",
		PopoutURL:            popURL,
		WindowTitle:          PopoutWindowTitle,
		Mode:                 m.popoutMode,
		Browser:              m.browser,
		Theme:                theme,
		Palette:              palette,
		Lang:                 lang,
		ShowQuota:            m.resolveShowQuotaLocked(),
		HostOnly:             m.resolveHostOnlyLocked(),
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
	srv := m.companionSv
	m.companionSv = nil
	m.companionLn = nil
	if m.mode == ModeSidecarApp {
		m.baseURL = ""
		m.token = ""
	}
	m.mu.Unlock()
	if srv != nil {
		_ = srv.Close()
	}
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
		if req.Enabled == nil {
			return PopoutStatus{OK: false, Error: "Field 'enabled' must be a boolean"}
		}
		v := *req.Enabled
		m.mu.Lock()
		if m.db != nil {
			val := "0"
			if v {
				val = "1"
			}
			_ = store.SetMeta(m.db.Q, store.KeyIslandShowQuota(), val)
		}
		m.showQuota = &v
		m.prefsSeq++
		st := m.statusLocked()
		m.mu.Unlock()
		return st
	case "sethostonly":
		if req.Enabled == nil {
			return PopoutStatus{OK: false, Error: "Field 'enabled' must be a boolean"}
		}
		v := *req.Enabled
		m.mu.Lock()
		if m.db != nil {
			val := "0"
			if v {
				val = "1"
			}
			_ = store.SetMeta(m.db.Q, store.KeyIslandHostOnly(), val)
		}
		m.hostOnly = &v
		m.prefsSeq++
		st := m.statusLocked()
		m.mu.Unlock()
		return st
	case "setautolaunch":
		if req.Enabled == nil {
			return PopoutStatus{OK: false, Error: "Field 'enabled' must be a boolean"}
		}
		v := *req.Enabled
		m.mu.Lock()
		if m.db != nil {
			val := "0"
			if v {
				val = "1"
			}
			_ = store.SetMeta(m.db.Q, store.KeyIslandAutoLaunch(), val)
		}
		m.autoLaunch = &v
		m.prefsSeq++
		st := m.statusLocked()
		st.PersistedAutoLaunch = &v
		m.mu.Unlock()
		return st
	case "theme", "settheme":
		theme := strings.ToLower(strings.TrimSpace(req.Theme))
		palette := strings.ToLower(strings.TrimSpace(req.Palette))
		if action == "settheme" || theme != "" {
			if !validEffectiveThemes[theme] {
				return PopoutStatus{OK: false, Error: "Field 'theme' must be 'light' or 'mocha'"}
			}
		}
		if palette != "" && !validUIPalettes[palette] {
			return PopoutStatus{OK: false, Error: "Field 'palette' must be a supported palette"}
		}
		m.mu.Lock()
		if theme != "" {
			m.theme = theme
		}
		if palette != "" {
			m.palette = palette
		}
		m.prefsSeq++
		st := m.statusLocked()
		m.mu.Unlock()
		return st
	case "close":
		m.Close()
		return m.Status()
	case "open":
		applyAlwaysOnTop()
		baseURL, token, err := m.EnsureCompanion()
		if err != nil {
			return PopoutStatus{OK: false, Error: err.Error()}
		}
		popURL := strings.TrimRight(baseURL, "/") + "/?popout=1"
		if !isLoopbackHTTPURL(popURL) {
			return PopoutStatus{OK: false, Error: "non_loopback_popout_url"}
		}
		if v, ok := m.env.Lookup("AGY_DART_DISABLE_POPOUT_SPAWN"); ok && v == "1" {
			m.mu.Lock()
			if m.popoutMode == "island" {
				m.focusSeq++
			} else if m.popoutMode == "" {
				m.popoutMode = "island"
			}
			st := m.statusLocked()
			m.mu.Unlock()
			st.PopoutURL = popURL
			st.SuppressedInTest = true
			return st
		}
		browserName, launchErr := m.launchCompanionProcess(baseURL, popURL, token, req)
		if launchErr != nil {
			return PopoutStatus{OK: false, PopoutURL: popURL, Error: launchErr.Error()}
		}
		m.mu.Lock()
		m.browser = browserName
		if m.popoutMode == "" {
			m.popoutMode = "island"
		}
		st := m.statusLocked()
		m.mu.Unlock()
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

// buildWindowsIslandEnv produces the exact environment contract read by internal/islandwin/config.go.
// Tokens and API base URLs are passed strictly via process environment, never CLI argv.
func buildWindowsIslandEnv(baseURL, token string, st PopoutStatus, req PopoutRequest, parentPID int) []string {
	theme := st.Theme
	if t := strings.ToLower(strings.TrimSpace(req.Theme)); validEffectiveThemes[t] {
		theme = t
	}
	palette := st.Palette
	if p := strings.ToLower(strings.TrimSpace(req.Palette)); validUIPalettes[p] {
		palette = p
	}
	lang := st.Lang
	if l := strings.ToLower(strings.TrimSpace(req.Lang)); validUILocales[l] {
		lang = l
	}
	pin := st.AlwaysOnTop
	if req.AlwaysOnTop != nil {
		pin = *req.AlwaysOnTop
	}
	showQuota := st.ShowQuota
	if req.ShowQuota != nil {
		showQuota = *req.ShowQuota
	}
	hostOnly := st.HostOnly
	if req.FocusOnly != nil {
		hostOnly = *req.FocusOnly
	}
	autoLaunch := st.AutoLaunch
	if req.AutoLaunch != nil {
		autoLaunch = *req.AutoLaunch
	}

	env := []string{
		"AGY_DART_ISLAND_API_BASE=" + strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		"AGY_DART_ISLAND_TOKEN=" + token,
		"AGY_DART_ISLAND_THEME=" + theme,
		"AGY_DART_ISLAND_PALETTE=" + palette,
		"AGY_DART_ISLAND_LANG=" + lang,
		"AGY_DART_ISLAND_PIN=" + bool01(pin),
		"AGY_DART_ISLAND_SHOW_QUOTA=" + bool01(showQuota),
		"AGY_DART_ISLAND_HOST_ONLY=" + bool01(hostOnly),
		"AGY_DART_ISLAND_AUTO_LAUNCH=" + bool01(autoLaunch),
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
	theme := st.Theme
	if t := strings.ToLower(strings.TrimSpace(req.Theme)); validEffectiveThemes[t] {
		theme = t
	}
	palette := st.Palette
	if p := strings.ToLower(strings.TrimSpace(req.Palette)); validUIPalettes[p] {
		palette = p
	}
	lang := st.Lang
	if l := strings.ToLower(strings.TrimSpace(req.Lang)); validUILocales[l] {
		lang = l
	}
	pin := st.AlwaysOnTop
	if req.AlwaysOnTop != nil {
		pin = *req.AlwaysOnTop
	}
	hostOnly := st.HostOnly
	if req.FocusOnly != nil {
		hostOnly = *req.FocusOnly
	}

	q := url.Values{}
	q.Set("popout", "1")
	q.Set("frameless", "1")
	if theme != "" {
		q.Set("theme", theme)
	}
	if palette != "" {
		q.Set("palette", palette)
	}
	if lang != "" {
		q.Set("lang", lang)
	}
	islandURL := strings.TrimRight(strings.TrimSpace(baseURL), "/") + "/?" + q.Encode()

	env := []string{
		"AGY_DART_ISLAND_URL=" + islandURL,
		"AGY_DART_ISLAND_PIN=" + bool01(pin),
		"AGY_DART_ISLAND_HOST_ONLY=" + bool01(hostOnly),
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

func (m *PopoutManager) launchCompanionProcess(baseURL, popURL, token string, req PopoutRequest) (string, error) {
	st := m.Status()
	parentPID := os.Getpid()

	if nativeWindowsIslandSupported(runtime.GOOS, runtime.GOARCH) && strings.ToLower(req.Browser) != "browser" {
		if exe, err := os.Executable(); err == nil {
			cmd := windowsIslandCommand(exe, buildWindowsIslandEnv(baseURL, token, st, req, parentPID))
			if err := cmd.Start(); err == nil {
				_ = cmd.Process.Release() // the island watches the parent PID itself
				return "native-island-win", nil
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
					go func() {
						if wErr := cmd.Wait(); wErr != nil {
							detail := ""
							if msg := stderrBuf.String(); msg != "" {
								detail = ": " + msg
							}
							log.Printf("agy-dart popout: macOS island exited with error: %v%s", wErr, detail)
						}
						cleanup()
					}()
					return "macos-wkwebview", nil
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
				return candidate, nil
			}
		}
	}
	return "", fmt.Errorf("no companion browser or native island binary available")
}
