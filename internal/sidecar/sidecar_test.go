package sidecar

import (
	agydart "agy-dart"
	"agy-dart/internal/config"
	"agy-dart/internal/hostapi"
	"agy-dart/internal/identity"
	"agy-dart/internal/lease"
	"agy-dart/internal/notify"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/proc"
	"agy-dart/internal/store"
	"agy-dart/internal/watchdog"
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"
)

type fakeConversations struct {
	mu       sync.Mutex
	lastSend struct {
		id  identity.ConvID
		msg string
		opt hostapi.SendOptions
	}
	lastStart struct {
		msg string
		opt hostapi.StartOptions
	}
	lastMetaID identity.ConvID
}

func (f *fakeConversations) Metadata(_ context.Context, c identity.ConvID) (hostapi.ConversationMeta, error) {
	f.mu.Lock()
	f.lastMetaID = c
	f.mu.Unlock()
	return hostapi.ConversationMeta{
		ID:    c,
		Title: "Fake Conversation",
	}, nil
}

func (f *fakeConversations) Summary(c identity.ConvID) (hostapi.Summary, bool) {
	return hostapi.Summary{Found: true, Title: "Fake Summary"}, true
}

func (f *fakeConversations) Send(_ context.Context, c identity.ConvID, msg string, o hostapi.SendOptions) error {
	f.mu.Lock()
	f.lastSend.id = c
	f.lastSend.msg = msg
	f.lastSend.opt = o
	f.mu.Unlock()
	return nil
}

func (f *fakeConversations) Start(_ context.Context, msg string, o hostapi.StartOptions) (identity.ConvID, error) {
	f.mu.Lock()
	f.lastStart.msg = msg
	f.lastStart.opt = o
	f.mu.Unlock()
	return identity.ConvID("conv-new-123"), nil
}

func newTestDB(t *testing.T) *store.DB {
	t.Helper()
	dbPath, err := pathutil.Resolve("", filepath.Join(t.TempDir(), "context.db"))
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(dbPath, store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func newTestSetup(t *testing.T, mode Mode, token string) (http.Handler, *Service, *fakeConversations, *store.DB) {
	t.Helper()
	db := newTestDB(t)
	host := &fakeConversations{}
	env := config.MapEnv{
		Vars: map[string]string{
			"AGY_DART_DISABLE_POPOUT_SPAWN": "1",
		},
	}
	assets := agydart.Dashboard()
	page, err := NewPageRenderer(assets, "9.9.9-test")
	if err != nil {
		t.Fatal(err)
	}
	appearanceFn := func() (store.UIAppearance, bool) {
		app, ok, err := store.GetMeta(db.Q, store.KeyUIAppearance())
		return app, err == nil && ok
	}

	var svc *Service
	var popMgr *PopoutManager
	popMgr = NewPopoutManager(env, mode, "", token, func(companionToken string) http.Handler {
		return NewHandler(svc.Routes(), StandaloneFront(companionToken), assets, page, appearanceFn)
	})
	t.Cleanup(popMgr.Close)

	svc = NewService(ServiceDeps{
		DB:         db,
		Host:       host,
		Env:        env,
		Popout:     popMgr,
		StreamPing: 50 * time.Millisecond,
		StreamPoll: 50 * time.Millisecond,
	})

	var front Front
	if mode == ModeSidecarApp {
		front = SidecarAppFront(token, func() []byte { return []byte("// custom-preload\n") })
	} else {
		front = StandaloneFront(token)
	}
	return NewHandler(svc.Routes(), front, assets, page, appearanceFn), svc, host, db
}

func TestDetectMode(t *testing.T) {
	full := config.MapEnv{
		Vars: map[string]string{
			"ANTIGRAVITY_LS_ADDRESS":       "127.0.0.1:42000",
			"ANTIGRAVITY_CSRF_TOKEN":       "csrf",
			"ANTIGRAVITY_SIDECAR_WEB_PORT": "9000",
			"ANTIGRAVITY_SIDECAR_UI_TOKEN": "ui-secret",
		},
	}
	if got := DetectMode(full); got != ModeSidecarApp {
		t.Fatalf("expected ModeSidecarApp, got %v", got)
	}

	emptyToken := config.MapEnv{
		Vars: map[string]string{
			"ANTIGRAVITY_LS_ADDRESS":       "127.0.0.1:42000",
			"ANTIGRAVITY_CSRF_TOKEN":       "csrf",
			"ANTIGRAVITY_SIDECAR_WEB_PORT": "9000",
			"ANTIGRAVITY_SIDECAR_UI_TOKEN": "   ",
		},
	}
	if got := DetectMode(emptyToken); got != ModeStandalone {
		t.Fatalf("empty UI token must refuse SidecarApp, got %v", got)
	}

	forcedHTTP := config.MapEnv{
		Vars: map[string]string{
			"ANTIGRAVITY_LS_ADDRESS":       "127.0.0.1:42000",
			"ANTIGRAVITY_CSRF_TOKEN":       "csrf",
			"ANTIGRAVITY_SIDECAR_WEB_PORT": "9000",
			"ANTIGRAVITY_SIDECAR_UI_TOKEN": "ui-secret",
			"SIDECAR_FORCE_HTTP":           "1",
		},
	}
	if got := DetectMode(forcedHTTP); got != ModeStandalone {
		t.Fatalf("SIDECAR_FORCE_HTTP=1 must force ModeStandalone, got %v", got)
	}
}

func TestStandaloneSecurityMatrix(t *testing.T) {
	const tok = "0123456789abcdef0123456789abcdef0123456789abcdef"
	h, _, _, _ := newTestSetup(t, ModeStandalone, tok)

	doReq := func(method, target string, body io.Reader, hdrs map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, target, body)
		req.Host = "127.0.0.1:8765"
		for k, v := range hdrs {
			if k == "Host" {
				req.Host = v
			} else {
				req.Header.Set(k, v)
			}
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	if rec := doReq("GET", "/api/stats", nil, map[string]string{"Host": "evil.com:8765", "X-Agy-Dart-Token": tok}); rec.Code != 403 {
		t.Fatalf("bad Host: got %d, want 403", rec.Code)
	}

	if rec := doReq("GET", "/api/stats", nil, map[string]string{"Origin": "http://127.0.0.1:9999", "X-Agy-Dart-Token": tok}); rec.Code != 403 {
		t.Fatalf("cross-port Origin: got %d, want 403", rec.Code)
	}

	if rec := doReq("GET", "/api/stats", nil, map[string]string{"Referer": "http://evil.com/x", "X-Agy-Dart-Token": tok}); rec.Code != 403 {
		t.Fatalf("bad Referer: got %d, want 403", rec.Code)
	}

	if rec := doReq("GET", "/api/stats", nil, map[string]string{"Sec-Fetch-Site": "cross-site", "X-Agy-Dart-Token": tok}); rec.Code != 403 {
		t.Fatalf("cross-site /api/stats: got %d, want 403", rec.Code)
	}
	if rec := doReq("GET", "/api/stats", nil, map[string]string{"Sec-Fetch-Site": "same-site", "X-Agy-Dart-Token": tok}); rec.Code != 403 {
		t.Fatalf("same-site /api/stats: got %d, want 403", rec.Code)
	}
	if rec := doReq("GET", "/ui/app.js", nil, map[string]string{"Sec-Fetch-Site": "same-site"}); rec.Code != 200 {
		t.Fatalf("same-site /ui/app.js: got %d, want 200", rec.Code)
	}

	for _, p := range []string{"/api/purge", "/api/search"} {
		rec := doReq("GET", p, nil, nil)
		if rec.Code != 405 {
			t.Fatalf("GET %s without token: got %d, want 405", p, rec.Code)
		}
		if rec.Header().Get("Allow") != "POST" {
			t.Fatalf("GET %s Allow header: got %q, want POST", p, rec.Header().Get("Allow"))
		}
	}

	if rec := doReq("GET", "/api/stats", nil, nil); rec.Code != 403 {
		t.Fatalf("missing token GET /api/stats: got %d, want 403", rec.Code)
	}
	if rec := doReq("GET", "/api/stats", nil, map[string]string{"X-Agy-Dart-Token": "wrong"}); rec.Code != 403 {
		t.Fatalf("wrong token GET /api/stats: got %d, want 403", rec.Code)
	}

	if rec := doReq("POST", "/api/search", strings.NewReader(`{"query":"a"}`), map[string]string{
		"X-Agy-Dart-Token": tok,
		"Content-Type":     "text/plain",
	}); rec.Code != 415 {
		t.Fatalf("bad Content-Type: got %d, want 415", rec.Code)
	}

	oversized := strings.Repeat("a", int(MaxRequestBodyBytes)+10)
	recCL := doReq("POST", "/api/search", strings.NewReader(fmt.Sprintf(`{"query":%q}`, oversized)), map[string]string{
		"X-Agy-Dart-Token": tok,
		"Content-Type":     "application/json",
	})
	if recCL.Code != 413 || recCL.Header().Get("Connection") != "close" {
		t.Fatalf("oversized Content-Length: got code=%d conn=%q, want 413 close", recCL.Code, recCL.Header().Get("Connection"))
	}

	reqUnknownCL := httptest.NewRequest("POST", "/api/search", io.NopCloser(strings.NewReader(fmt.Sprintf(`{"query":%q}`, oversized))))
	reqUnknownCL.Host = "127.0.0.1:8765"
	reqUnknownCL.ContentLength = -1
	reqUnknownCL.Header.Set("X-Agy-Dart-Token", tok)
	reqUnknownCL.Header.Set("Content-Type", "application/json")
	recChunked := httptest.NewRecorder()
	h.ServeHTTP(recChunked, reqUnknownCL)
	if recChunked.Code != 413 || recChunked.Header().Get("Connection") != "close" {
		t.Fatalf("oversized chunked body: got code=%d conn=%q, want 413 close", recChunked.Code, recChunked.Header().Get("Connection"))
	}

	if rec := doReq("POST", "/api/search", strings.NewReader(`{"queries":["alpha","beta"]}`), map[string]string{
		"X-Agy-Dart-Token": tok,
		"Content-Type":     "application/json; charset=utf-8",
	}); rec.Code != 200 {
		t.Fatalf("valid POST /api/search: got %d (%s), want 200", rec.Code, rec.Body.String())
	}
}

func TestSidecarAppMatrixAndHostRPC(t *testing.T) {
	const uiTok = "sidecar-ui-token-xyz"
	h, _, host, _ := newTestSetup(t, ModeSidecarApp, uiTok)

	reqGet := httptest.NewRequest("GET", "/api/stats", nil)
	reqGet.Host = "127.0.0.1:8765"
	recGet := httptest.NewRecorder()
	h.ServeHTTP(recGet, reqGet)
	if recGet.Code != 405 {
		t.Fatalf("SidecarApp GET /api/stats: got %d, want 405", recGet.Code)
	}

	reqNoTok := httptest.NewRequest("POST", "/api/stats", strings.NewReader(`{}`))
	reqNoTok.Host = "127.0.0.1:8765"
	recNoTok := httptest.NewRecorder()
	h.ServeHTTP(recNoTok, reqNoTok)
	if recNoTok.Code != 401 {
		t.Fatalf("SidecarApp POST without token: got %d, want 401", recNoTok.Code)
	}

	reqOK := httptest.NewRequest("POST", "/api/stats", strings.NewReader(`{}`))
	reqOK.Host = "127.0.0.1:8765"
	reqOK.Header.Set("X-Sidecar-Token", uiTok)
	recOK := httptest.NewRecorder()
	h.ServeHTTP(recOK, reqOK)
	if recOK.Code != 200 {
		t.Fatalf("SidecarApp POST with token: got %d (%s), want 200", recOK.Code, recOK.Body.String())
	}

	reqPreload := httptest.NewRequest("GET", "/preload.js", nil)
	reqPreload.Host = "127.0.0.1:8765"
	recPreload := httptest.NewRecorder()
	h.ServeHTTP(recPreload, reqPreload)
	if recPreload.Code != 200 || !strings.Contains(recPreload.Body.String(), "custom-preload") {
		t.Fatalf("GET /preload.js: got %d %q", recPreload.Code, recPreload.Body.String())
	}

	reqMeta := httptest.NewRequest("POST", "/_sidecar/get-conversation-metadata?token="+uiTok, strings.NewReader(`{"conversationId":"conv-42"}`))
	reqMeta.Host = "127.0.0.1:8765"
	recMeta := httptest.NewRecorder()
	h.ServeHTTP(recMeta, reqMeta)
	if recMeta.Code != 200 || !strings.Contains(recMeta.Body.String(), "Fake Conversation") {
		t.Fatalf("POST /_sidecar/get-conversation-metadata: got %d %s", recMeta.Code, recMeta.Body.String())
	}
	if host.lastMetaID != "conv-42" {
		t.Fatalf("expected host.Metadata called with conv-42, got %q", host.lastMetaID)
	}

	reqPop := httptest.NewRequest("POST", "/api/popout", strings.NewReader(`{"action":"open"}`))
	reqPop.Host = "127.0.0.1:8765"
	reqPop.Header.Set("X-Sidecar-Token", uiTok)
	recPop := httptest.NewRecorder()
	h.ServeHTTP(recPop, reqPop)
	if recPop.Code != 200 {
		t.Fatalf("SidecarApp POST /api/popout: got %d %s", recPop.Code, recPop.Body.String())
	}
	var popResp PopoutStatus
	if err := json.Unmarshal(recPop.Body.Bytes(), &popResp); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(popResp.PopoutURL, "http://127.0.0.1:") {
		t.Fatalf("expected companion loopback PopoutURL, got %q", popResp.PopoutURL)
	}
}

func TestPageRendererAndCSP(t *testing.T) {
	const tok = "page-token-123"
	hStandalone, _, _, db := newTestSetup(t, ModeStandalone, tok)
	if err := store.SetMeta(db.Q, store.KeyUIAppearance(), store.UIAppearance{
		Theme:   "mocha",
		Palette: "macaron",
	}); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest("GET", "/?popout=1", nil)
	req.Host = "127.0.0.1:8765"
	rec := httptest.NewRecorder()
	hStandalone.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("GET /?popout=1: got %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		`<meta name="agy-dart-version" content="v9.9.9-test">`,
		`data-popout="1"`,
		`data-saved-theme-mode="mocha"`,
		`data-saved-palette="macaron"`,
		`<meta name="agy-dart-token" content="page-token-123">`,
		`<title>agy-dart Dynamic Island</title>`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("rendered HTML missing %q", want)
		}
	}
	standaloneCSP := rec.Header().Get("Content-Security-Policy")
	if !strings.Contains(standaloneCSP, "frame-ancestors 'none'") {
		t.Fatalf("Standalone CSP missing frame-ancestors 'none': %q", standaloneCSP)
	}
	if !strings.Contains(standaloneCSP, "script-src 'self'") || strings.Contains(standaloneCSP, "'unsafe-inline'") {
		t.Fatalf("Standalone CSP must enforce strict script-src/style-src without 'unsafe-inline': %q", standaloneCSP)
	}
	if rec.Header().Get("X-Frame-Options") != "DENY" {
		t.Fatalf("Standalone missing X-Frame-Options: DENY")
	}

	hSidecar, _, _, _ := newTestSetup(t, ModeSidecarApp, tok)
	reqS := httptest.NewRequest("GET", "/", nil)
	reqS.Host = "127.0.0.1:8765"
	recS := httptest.NewRecorder()
	hSidecar.ServeHTTP(recS, reqS)
	sidecarCSP := recS.Header().Get("Content-Security-Policy")
	if strings.Contains(sidecarCSP, "frame-ancestors") {
		t.Fatalf("SidecarApp CSP must not contain frame-ancestors")
	}
	if !strings.Contains(sidecarCSP, "script-src 'self'") || strings.Contains(sidecarCSP, "'unsafe-inline'") {
		t.Fatalf("SidecarApp CSP must enforce strict script-src/style-src without 'unsafe-inline': %q", sidecarCSP)
	}
	if recS.Header().Get("X-Frame-Options") != "" {
		t.Fatalf("SidecarApp must not set X-Frame-Options")
	}
}

func TestIslandStreamSSE(t *testing.T) {
	const tok = "sse-token-456"
	h, _, _, _ := newTestSetup(t, ModeStandalone, tok)
	srv := httptest.NewServer(h)
	defer srv.Close()

	resp403, err := http.Get(srv.URL + "/api/island-stream")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp403.Body.Close()
	if resp403.StatusCode != 403 {
		t.Fatalf("unauthenticated SSE: got %d, want 403", resp403.StatusCode)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", srv.URL+"/api/island-stream", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Agy-Dart-Token", tok)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != 200 {
		t.Fatalf("authenticated SSE: got %d, want 200", resp.StatusCode)
	}
	scanner := bufio.NewScanner(resp.Body)
	var sawEvent, sawData bool
	for scanner.Scan() {
		line := scanner.Text()
		if line == "event: snapshot" {
			sawEvent = true
		}
		if strings.HasPrefix(line, "data: {") {
			sawData = true
			break
		}
	}
	if !sawEvent || !sawData {
		t.Fatalf("expected SSE event: snapshot and data payload, got event=%v data=%v", sawEvent, sawData)
	}
}

func TestPageRendererExactOnceMarkersAndAssets(t *testing.T) {
	const tok = "cutover-token-xyz"
	db := newTestDB(t)
	if err := store.SetMeta(db.Q, store.KeyUIAppearance(), store.UIAppearance{
		Theme:   "mocha",
		Palette: "sakura",
	}); err != nil {
		t.Fatal(err)
	}
	appearanceFn := func() (store.UIAppearance, bool) {
		app, ok, err := store.GetMeta(db.Q, store.KeyUIAppearance())
		if err != nil || !ok {
			return store.UIAppearance{}, false
		}
		return app, true
	}
	assets := agydart.Dashboard()
	page, err := NewPageRenderer(assets, "2.4.6-test")
	if err != nil {
		t.Fatalf("NewPageRenderer failed: %v", err)
	}
	h := NewHandler(nil, StandaloneFront(tok), assets, page, appearanceFn)
	get := func(target string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		req.Host = "127.0.0.1:8765"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	inlineAttrRe := regexp.MustCompile(`(?i)\b(?:on[a-z]+|style)\s*=`)

	// 1. Default GET / and /index.html?popout=1 serve promoted Preact dashboard with exact markers and zero inline handlers/styles.
	for _, target := range []string{"/?popout=1", "/index.html?popout=1"} {
		rec := get(target)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s status=%d, want 200", target, rec.Code)
		}
		body := rec.Body.String()
		if inlineAttrRe.MatchString(body) {
			t.Fatalf("GET %s contains prohibited inline event handler or style= attribute:\n%s", target, body)
		}
		if strings.Contains(body, `/ui/v2/`) {
			t.Fatalf("GET %s must NOT reference legacy /ui/v2/ strangler path", target)
		}
		for _, want := range []string{
			`<meta name="agy-dart-version" content="v2.4.6-test">`,
			`<meta name="agy-dart-token" content="cutover-token-xyz">`,
			`data-popout="1"`,
			`data-saved-theme-mode="mocha"`,
			`data-saved-palette="sakura"`,
			`<title>` + PopoutWindowTitle + `</title>`,
			`<script src="/ui/theme-init.js"></script>`,
			`<link rel="stylesheet" href="/ui/styles.css">`,
		} {
			if !strings.Contains(body, want) {
				t.Fatalf("GET %s missing %q in:\n%s", target, want, body)
			}
		}
		preloadIdx := strings.Index(body, `<script src="/preload.js"></script>`)
		appIdx := strings.Index(body, `<script type="module" src="/ui/app.js"></script>`)
		if preloadIdx < 0 || appIdx < 0 || preloadIdx >= appIdx {
			t.Fatalf("GET %s must load /preload.js before /ui/app.js (preload=%d app=%d)", target, preloadIdx, appIdx)
		}
	}

	// 2. Promoted JS & CSS static bundles resolve via embedded FS; deleted v2 & legacy vanilla JS return 404.
	for _, assetPath := range []string{"/ui/app.js", "/ui/styles.css", "/ui/theme-init.js", "/ui/popout-worker.js", "/ui/favicon.svg"} {
		recAsset := get(assetPath)
		if recAsset.Code != http.StatusOK || recAsset.Body.Len() == 0 {
			t.Fatalf("GET %s failed: status=%d len=%d", assetPath, recAsset.Code, recAsset.Body.Len())
		}
	}
	for _, removedPath := range []string{"/ui/v2/app.js", "/ui/i18n.js", "/ui/theme-nav.js", "/ui/handoff-prompt.js", "/ui/search-state.js"} {
		recGone := get(removedPath)
		if recGone.Code != http.StatusNotFound {
			t.Fatalf("GET %s should be 404 after P4 cleanup, got %d", removedPath, recGone.Code)
		}
	}

	// 3. Fail loudly when required index.html markers do not occur exact-once.
	validHTML := `<!DOCTYPE html>
<html lang="en">
<head>
  <meta name="agy-dart-version" content="__AGY_DART_VERSION__">
  <title>agy-dart Context Inspector</title>
</head>
<body><div id="app"></div></body>
</html>`
	cases := []struct {
		name string
		html string
	}{
		{"missing version meta", strings.Replace(validHTML, versionMetaPlaceholder, "", 1)},
		{"duplicate version meta", validHTML + versionMetaPlaceholder},
		{"missing html open", strings.Replace(validHTML, htmlOpenMarker, "<html>", 1)},
		{"missing title", strings.Replace(validHTML, titleMarker, "<title>other</title>", 1)},
		{"duplicate head close", strings.Replace(validHTML, headCloseMarker, "</head></head>", 1)},
	}
	for _, tc := range cases {
		mfs := fstest.MapFS{
			"index.html": {Data: []byte(tc.html)},
		}
		if _, err := NewPageRenderer(mfs, "1.0.0"); err == nil {
			t.Fatalf("expected error for %s, got nil", tc.name)
		}
	}
}

func TestBundleExportsNativeAndTestHooks(t *testing.T) {
	data, err := fs.ReadFile(agydart.Dashboard(), "ui/app.js")
	if err != nil {
		t.Fatalf("read embedded ui/app.js: %v", err)
	}
	bundle := string(data)
	requiredGlobals := []string{
		"window.__agyIslandNativePointerEnter",
		"window.__agyIslandNativePointerLeave",
		"window.__agyIslandNativeHostHide",
		"window.apiFetch",
	}
	for _, sym := range requiredGlobals {
		if !strings.Contains(bundle, sym) {
			t.Fatalf("built ui/app.js missing required global assignment %q", sym)
		}
	}
}

func TestHostLivenessGuardTwoMissTrigger(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	aliveVal := true
	portFreeVal := false
	var reasonMu sync.Mutex
	var gotReason string
	done := make(chan struct{})

	g := NewHostLivenessGuard(LivenessConfig{
		PPID:         12345,
		LSAddress:    "127.0.0.1:42001",
		Grace:        60 * time.Second,
		ConfirmCount: 2,
		Now:          func() time.Time { return now },
		IsPidAlive: func(_ int) *bool {
			v := aliveVal
			return &v
		},
		ProbePortFree: func(_ LoopbackTarget) *bool {
			v := portFreeVal
			return &v
		},
		OnHostGone: func(reason string) {
			reasonMu.Lock()
			gotReason = reason
			reasonMu.Unlock()
			close(done)
		},
	})
	g.mu.Lock()
	g.bootAt = now
	g.mu.Unlock()

	g.CheckPPID()
	g.CheckPort()
	if !g.State().SeenPpidAlive || !g.State().SeenPortBusy {
		t.Fatalf("expected prior alive observations recorded")
	}

	aliveVal = false
	g.CheckPPID()
	if g.State().PpidMissStreak != 0 || g.State().Triggered {
		t.Fatalf("must not increment streak inside grace window")
	}

	now = now.Add(61 * time.Second)
	g.CheckPPID()
	if g.State().PpidMissStreak != 1 || g.State().Triggered {
		t.Fatalf("expected streak=1 without trigger, got %+v", g.State())
	}
	g.CheckPPID()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatalf("expected OnHostGone after 2nd miss")
	}
	reasonMu.Lock()
	if gotReason != "ppid_gone:12345" {
		t.Fatalf("got reason %q, want ppid_gone:12345", gotReason)
	}
	reasonMu.Unlock()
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

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.String()
}

func TestMainSidecarAppPrintsListeningLine(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	var outBuf, errBuf syncBuffer
	home := t.TempDir()
	env := config.MapEnv{
		HomeDir: home,
		CwdDir:  home,
		Vars: map[string]string{
			"ANTIGRAVITY_LS_ADDRESS":          "127.0.0.1:42999",
			"ANTIGRAVITY_CSRF_TOKEN":          "csrf",
			"ANTIGRAVITY_SIDECAR_WEB_PORT":    "0",
			"ANTIGRAVITY_SIDECAR_UI_TOKEN":    "ui-tok",
			"AGY_DART_DISABLE_LIVENESS_GUARD": "1",
		},
	}
	done := make(chan int, 1)
	go func() {
		done <- Main(ctx, proc.Stdio{In: strings.NewReader(""), Out: &outBuf, Err: &errBuf}, env, Options{})
	}()

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(outBuf.String(), "[sidecar] listening on 127.0.0.1:") {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	code := <-done
	if code != 0 {
		t.Fatalf("Main exited %d, stderr=%s", code, errBuf.String())
	}
	if !strings.Contains(outBuf.String(), "[sidecar] listening on 127.0.0.1:") {
		t.Fatalf("expected [sidecar] listening line, got %q", outBuf.String())
	}
}

type fakeDesktopNotifier struct {
	mu   sync.Mutex
	msgs []notify.Message
}

func (f *fakeDesktopNotifier) Show(_ context.Context, m notify.Message) (bool, error) {
	f.mu.Lock()
	f.msgs = append(f.msgs, m)
	f.mu.Unlock()
	return false, nil
}

func TestBuildWatchdogDepsAndStallNotification(t *testing.T) {
	var remoteHits sync.Mutex
	var remoteBodies []string
	tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		remoteHits.Lock()
		remoteBodies = append(remoteBodies, string(body))
		remoteHits.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer tlsSrv.Close()

	home := t.TempDir()
	memDir := filepath.Join(home, "memory")
	logPath := filepath.Join(home, "diag.log")
	db := newTestDB(t)
	now := int64(1_700_000_000_000)

	cid := identity.ConvID("conv-sidecar-wd-1")
	if err := db.Update(context.Background(), func(tx *store.Tx) error {
		return store.SetMeta(tx.Q, store.KeyWatchdogLease(cid), lease.Lease{
			V:               1,
			ConversationID:  cid,
			Phase:           lease.LLMInflight,
			PhaseChangedTs:  now - 200_000,
			UpdatedTs:       now - 200_000,
			LastHeartbeatTs: now - 200_000,
			Cwd:             home,
		})
	}); err != nil {
		t.Fatalf("seed lease: %v", err)
	}

	env := config.MapEnv{
		HomeDir: home,
		CwdDir:  home,
		Vars: map[string]string{
			"AGY_DART_DEBUG_LOG":               logPath,
			"AGY_DART_WATCHDOG_DESKTOP_NOTIFY": "1",
			"AGY_DART_REMOTE_NOTIFY":           "1",
			"AGY_DART_REMOTE_NOTIFY_CHANNEL":   "webhook",
			"AGY_DART_REMOTE_NOTIFY_URL":       tlsSrv.URL + "/hook",
			"AGY_DART_ALLOW_PRIVATE_URLS":      "1",
			"AGY_DART_MEMORY_BANK":             "1",
			"AGY_DART_MEMORY_AUTO_DISTILL":     "1",
			"AGY_DART_MEMORY_DIR":              memDir,
		},
	}
	cfgProv := config.NewProvider(env)
	desk := &fakeDesktopNotifier{}
	var focusedConv identity.ConvID

	deps := buildWatchdogDeps(env, cfgProv, db, &fakeConversations{}, Options{
		desktopNotifier: desk,
		remoteTLS:       tlsSrv.Client().Transport.(*http.Transport).TLSClientConfig,
		FocusFn: func(_ context.Context, req watchdog.FocusRequest) error {
			focusedConv = req.ConversationID
			return nil
		},
	})
	if deps.Notifiers.Desktop == nil || deps.Notifiers.Remote == nil || deps.Distiller == nil || deps.FocusFn == nil || deps.Log == nil {
		t.Fatalf("expected all watchdog deps wired, got %+v", deps)
	}
	deps.NowWallMs = func() int64 { return now }
	deps.NowMono = func() time.Duration { return 10 * time.Second }

	wd := watchdog.New(deps)
	wd.Tick(context.Background())

	desk.mu.Lock()
	deskCount := len(desk.msgs)
	desk.mu.Unlock()
	if deskCount != 1 {
		t.Fatalf("expected 1 desktop stall alert, got %d", deskCount)
	}

	remoteHits.Lock()
	remCount := len(remoteBodies)
	remoteHits.Unlock()
	if remCount != 1 {
		t.Fatalf("expected 1 remote TLS webhook alert, got %d", remCount)
	}

	if err := deps.Distiller.Distill(context.Background(), cid, "distilled summary entry"); err != nil {
		t.Fatalf("distill: %v", err)
	}
	var nilDBDistiller = &memoryBankDistiller{cfgProv: cfgProv}
	if err := nilDBDistiller.Distill(context.Background(), cid, "ignored"); err != nil {
		t.Fatalf("nil DB distiller should fail-open, got %v", err)
	}

	if res, err := wd.Act(context.Background(), watchdog.UserAction{
		Kind:           watchdog.ActionFocus,
		ConversationID: cid,
	}); err != nil || !res.Focused || focusedConv != cid {
		t.Fatalf("expected FocusFn invoked for %s, got res=%+v focused=%s err=%v", cid, res, focusedConv, err)
	}

	deps.Log.Printf("sidecar watchdog wired")
	if _, err := os.Stat(logPath); err != nil {
		t.Fatalf("expected diag log written to %s: %v", logPath, err)
	}
}

func TestFocusWindowReturnsErrorWhenNotFound(t *testing.T) {
	err := focusWindow(context.Background(), "__nonexistent_agy_dart_window_xyz__")
	if err == nil {
		t.Fatal("expected focusWindow to return non-nil error for nonexistent window title")
	}
}

func TestScoreFocusWindow(t *testing.T) {
	if sc := scoreFocusWindow("myproj - Notepad", "notepad.exe", "myproj"); sc != 0 {
		t.Fatalf("expected notepad.exe to be rejected (score 0), got %d", sc)
	}
	if sc := scoreFocusWindow("myproj - Google Chrome", "chrome.exe", "myproj"); sc != 0 {
		t.Fatalf("expected chrome.exe to be rejected (score 0), got %d", sc)
	}
	if sc := scoreFocusWindow("myproj - Antigravity docs - Google Chrome", "chrome.exe", "myproj"); sc != 0 {
		t.Fatalf("expected chrome.exe tab mentioning Antigravity to be rejected (score 0), got %d", sc)
	}
	agyScore := scoreFocusWindow("myproj - Antigravity", "antigravity.exe", "myproj")
	elecScore := scoreFocusWindow("myproj - Antigravity", "electron.exe", "myproj")
	if agyScore <= elecScore || elecScore <= 0 {
		t.Fatalf("expected antigravity.exe (%d) > electron.exe (%d) > 0", agyScore, elecScore)
	}
	if sc := scoreFocusWindow("otherproj - Antigravity", "antigravity.exe", "myproj"); sc != 0 {
		t.Fatalf("expected non-matching hint title to be rejected (score 0), got %d", sc)
	}
	if sc := scoreFocusWindow("myproj - Antigravity", "antigravity.exe", "Antigravity"); sc <= 0 {
		t.Fatalf("expected default Antigravity hint to match, got %d", sc)
	}
}

func TestSidecarAppSecurityAndNoTokenLeak(t *testing.T) {
	const uiTok = "uitoken-SECRET-0123456789abcdef"
	h, _, _, _ := newTestSetup(t, ModeSidecarApp, uiTok)

	reqOK := httptest.NewRequest("GET", "/", nil)
	reqOK.Host = "127.0.0.1:8765"
	recOK := httptest.NewRecorder()
	h.ServeHTTP(recOK, reqOK)
	if recOK.Code != 200 {
		t.Fatalf("GET / with loopback Host: got %d, want 200", recOK.Code)
	}
	if strings.Contains(recOK.Body.String(), uiTok) {
		t.Fatalf("GET / leaked ANTIGRAVITY_SIDECAR_UI_TOKEN into rendered HTML")
	}

	for _, tc := range []struct {
		name   string
		method string
		path   string
		host   string
		hdrs   map[string]string
	}{
		{
			name:   "GET / bad Host",
			method: "GET",
			path:   "/",
			host:   "attacker.example:8765",
		},
		{
			name:   "GET /preload.js bad Host",
			method: "GET",
			path:   "/preload.js",
			host:   "attacker.example:8765",
		},
		{
			name:   "POST /api/doctor bad Host",
			method: "POST",
			path:   "/api/doctor",
			host:   "attacker.example:8765",
			hdrs:   map[string]string{"X-Sidecar-Token": uiTok, "Content-Type": "application/json"},
		},
		{
			name:   "POST /api/doctor bad Origin",
			method: "POST",
			path:   "/api/doctor",
			host:   "127.0.0.1:8765",
			hdrs:   map[string]string{"Origin": "http://attacker.example:8765", "X-Sidecar-Token": uiTok, "Content-Type": "application/json"},
		},
		{
			name:   "POST /api/doctor bad Referer",
			method: "POST",
			path:   "/api/doctor",
			host:   "127.0.0.1:8765",
			hdrs:   map[string]string{"Referer": "http://attacker.example/page", "X-Sidecar-Token": uiTok, "Content-Type": "application/json"},
		},
		{
			name:   "POST /api/doctor cross-site Sec-Fetch-Site",
			method: "POST",
			path:   "/api/doctor",
			host:   "127.0.0.1:8765",
			hdrs:   map[string]string{"Sec-Fetch-Site": "cross-site", "X-Sidecar-Token": uiTok, "Content-Type": "application/json"},
		},
	} {
		var body io.Reader
		if tc.method == "POST" {
			body = strings.NewReader("{}")
		}
		req := httptest.NewRequest(tc.method, tc.path, body)
		req.Host = tc.host
		for k, v := range tc.hdrs {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != 403 {
			t.Fatalf("%s: got %d (%s), want 403", tc.name, rec.Code, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), uiTok) {
			t.Fatalf("%s: response leaked uiTok", tc.name)
		}
	}
}

func TestMainPopoutExplicitPort(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	wantPort := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	runMainAndReadURL := func(extraEnv map[string]string) string {
		t.Helper()
		tmp := t.TempDir()
		vars := map[string]string{
			"HOME":                            tmp,
			"USERPROFILE":                     tmp,
			"AGY_DART_DB_PATH":                filepath.Join(tmp, "context.db"),
			"AGY_DART_CONFIG_PATH":            filepath.Join(tmp, "config.json"),
			"AGY_DART_DISABLE_POPOUT_SPAWN":   "1",
			"AGY_DART_DISABLE_LIVENESS_GUARD": "1",
		}
		for k, v := range extraEnv {
			vars[k] = v
		}
		pr, pw := io.Pipe()
		var errBuf bytes.Buffer
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() {
			defer close(done)
			_ = Main(ctx, proc.Stdio{In: strings.NewReader(""), Out: pw, Err: &errBuf}, config.MapEnv{Vars: vars}, Options{Popout: true})
			_ = pw.Close()
		}()
		t.Cleanup(func() {
			cancel()
			<-done
		})

		sc := bufio.NewScanner(pr)
		urlCh := make(chan string, 1)
		go func() {
			for sc.Scan() {
				line := sc.Text()
				if idx := strings.Index(line, "http://127.0.0.1:"); idx >= 0 {
					urlCh <- strings.TrimSpace(line[idx:])
					return
				}
			}
			close(urlCh)
		}()

		select {
		case u := <-urlCh:
			cancel()
			<-done
			if u == "" {
				t.Fatalf("Main exited without listen URL (stderr=%q)", errBuf.String())
			}
			return u
		case <-time.After(10 * time.Second):
			cancel()
			<-done
			t.Fatalf("timed out waiting for Main listen URL (stderr=%q)", errBuf.String())
			return ""
		}
	}

	gotExplicit := runMainAndReadURL(map[string]string{
		"AGY_DART_DASHBOARD_PORT": strconv.Itoa(wantPort),
		"PORT":                    strconv.Itoa(wantPort),
	})
	wantURL := fmt.Sprintf("http://127.0.0.1:%d", wantPort)
	if gotExplicit != wantURL {
		t.Fatalf("sidecar --popout with explicit AGY_DART_DASHBOARD_PORT+PORT: got %q, want %q", gotExplicit, wantURL)
	}

	gotEphemeral := runMainAndReadURL(map[string]string{
		"PORT": strconv.Itoa(wantPort),
	})
	if gotEphemeral == wantURL {
		t.Fatalf("sidecar --popout without AGY_DART_DASHBOARD_PORT should bind ephemeral port, not %q", wantURL)
	}
}

func TestSidecarFaviconSVG(t *testing.T) {
	const tok = "favicon-token-123456"
	for _, mode := range []Mode{ModeStandalone, ModeSidecarApp} {
		h, _, _, _ := newTestSetup(t, mode, tok)
		req := httptest.NewRequest("GET", "/ui/favicon.svg", nil)
		req.Host = "127.0.0.1:8765"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s GET /ui/favicon.svg: got %d, want 200", mode, rec.Code)
		}
		if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "image/svg+xml") {
			t.Fatalf("%s GET /ui/favicon.svg Content-Type: got %q, want image/svg+xml", mode, ct)
		}
		if !strings.Contains(rec.Body.String(), "<svg") {
			t.Fatalf("%s GET /ui/favicon.svg body missing <svg", mode)
		}
	}
}

func TestWatchdogActionSetUIAppearanceAndLang(t *testing.T) {
	const tok = "wd-appearance-token-123"
	db := newTestDB(t)
	assets := agydart.Dashboard()
	page, err := NewPageRenderer(assets, "9.9.9-test")
	if err != nil {
		t.Fatal(err)
	}
	wd := watchdog.New(watchdog.Deps{DB: db})
	svc := NewService(ServiceDeps{
		DB:       db,
		Watchdog: wd,
	})
	appearanceFn := func() (store.UIAppearance, bool) {
		app, ok, err := store.GetMeta(db.Q, store.KeyUIAppearance())
		return app, err == nil && ok
	}
	h := NewHandler(svc.Routes(), StandaloneFront(tok), assets, page, appearanceFn)

	postAction := func(payload string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/api/watchdog/action", strings.NewReader(payload))
		req.Host = "127.0.0.1:8765"
		req.Header.Set("X-Agy-Dart-Token", tok)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	rec := postAction(`{"action":"setUiAppearance","themeMode":"mocha","palette":"sakura","effectiveTheme":"mocha"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST setUiAppearance: got %d (%s), want 200", rec.Code, rec.Body.String())
	}
	var appResp struct {
		OK           bool `json:"ok"`
		UIAppearance struct {
			ThemeMode string `json:"themeMode"`
			Palette   string `json:"palette"`
		} `json:"uiAppearance"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &appResp); err != nil {
		t.Fatal(err)
	}
	if !appResp.OK || appResp.UIAppearance.ThemeMode != "mocha" || appResp.UIAppearance.Palette != "sakura" {
		t.Fatalf("unexpected setUiAppearance response: %s", rec.Body.String())
	}

	recLang := postAction(`{"action":"setUiLang","lang":"en"}`)
	if recLang.Code != http.StatusOK {
		t.Fatalf("POST setUiLang: got %d (%s), want 200", recLang.Code, recLang.Body.String())
	}

	saved, ok, err := store.GetMeta(db.Q, store.KeyUIAppearance())
	if err != nil || !ok {
		t.Fatalf("GetMeta ui:appearance failed: ok=%v err=%v", ok, err)
	}
	if saved.Theme != "mocha" || saved.Palette != "sakura" || saved.Lang != "en" {
		t.Fatalf("persisted UIAppearance = %+v, want theme=mocha palette=sakura lang=en", saved)
	}

	if badRec := postAction(`{"action":"setUiAppearance","themeMode":"invalid"}`); badRec.Code != http.StatusBadRequest {
		t.Fatalf("invalid themeMode: got %d, want 400", badRec.Code)
	}
	if badLang := postAction(`{"action":"setUiLang","lang":"fr"}`); badLang.Code != http.StatusBadRequest {
		t.Fatalf("invalid lang: got %d, want 400", badLang.Code)
	}
}

func TestPopoutSetTheme(t *testing.T) {
	const tok = "popout-theme-token-123"
	h, _, _, _ := newTestSetup(t, ModeStandalone, tok)

	postPopout := func(payload string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/api/popout", strings.NewReader(payload))
		req.Host = "127.0.0.1:8765"
		req.Header.Set("X-Agy-Dart-Token", tok)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	rec := postPopout(`{"action":"setTheme","theme":"mocha","palette":"sakura"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/popout setTheme: got %d (%s), want 200", rec.Code, rec.Body.String())
	}
	var st struct {
		OK      bool   `json:"ok"`
		Theme   string `json:"theme"`
		Palette string `json:"palette"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if !st.OK || st.Theme != "mocha" || st.Palette != "sakura" {
		t.Fatalf("unexpected setTheme response: %s", rec.Body.String())
	}

	recStatus := postPopout(`{"action":"status"}`)
	if recStatus.Code != http.StatusOK {
		t.Fatalf("POST /api/popout status: got %d", recStatus.Code)
	}
	var stAfter struct {
		Theme   string `json:"theme"`
		Palette string `json:"palette"`
	}
	if err := json.Unmarshal(recStatus.Body.Bytes(), &stAfter); err != nil {
		t.Fatal(err)
	}
	if stAfter.Theme != "mocha" || stAfter.Palette != "sakura" {
		t.Fatalf("popout status did not preserve theme/palette: %s", recStatus.Body.String())
	}

	if bad := postPopout(`{"action":"setTheme","theme":"neon"}`); bad.Code != http.StatusBadRequest {
		t.Fatalf("invalid popout theme: got %d, want 400", bad.Code)
	}
}

func TestSearchResponseShapeMatchesUI(t *testing.T) {
	const tok = "search-shape-token-123"
	h, _, _, db := newTestSetup(t, ModeStandalone, tok)

	if _, err := db.IndexContent(store.IndexInput{
		SessionID: identity.AnonymousSession("/tmp/ui-verify-fixture"),
		Kind:      "file",
		Label:     "ui-verify-seed",
		Content:   "# Sidecar UI Verify Fixture\n\nUnique token for dashboard search: agyDartVerifyToken.\n",
	}); err != nil {
		t.Fatalf("IndexContent: %v", err)
	}

	postSearch := func(payload string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/api/search", strings.NewReader(payload))
		req.Host = "127.0.0.1:8765"
		req.Header.Set("X-Agy-Dart-Token", tok)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	rec := postSearch(`{"query":"agyDartVerifyToken","scope":"conversation","conversationId":""}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/search: got %d (%s), want 200", rec.Code, rec.Body.String())
	}
	var resp struct {
		OK   bool `json:"ok"`
		Hits []struct {
			SourceID string  `json:"sourceId"`
			Title    string  `json:"title"`
			RRFScore float64 `json:"rrfScore"`
			Snippet  string  `json:"snippet"`
		} `json:"hits"`
		TotalMatches int `json:"totalMatches"`
		Returned     int `json:"returned"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if !resp.OK || len(resp.Hits) == 0 {
		t.Fatalf("expected top-level hits for seeded token, got body=%s", rec.Body.String())
	}
	hit := resp.Hits[0]
	if hit.SourceID == "" || hit.Title == "" || hit.RRFScore <= 0 || !strings.Contains(hit.Snippet, "agyDartVerifyToken") {
		t.Fatalf("unexpected hit payload: %+v", hit)
	}

	recBound := postSearch(`{"query":"agyDartVerifyToken","scope":"conversation","conversationId":"other-conv"}`)
	if recBound.Code != http.StatusOK || !strings.Contains(recBound.Body.String(), `"hits":[]`) {
		t.Fatalf("expected bound conversation isolation with empty hits, got code=%d body=%s", recBound.Code, recBound.Body.String())
	}

	recLife := postSearch(`{"query":"agyDartVerifyToken","scope":"lifetime","conversationId":"other-conv"}`)
	if recLife.Code != http.StatusOK {
		t.Fatalf("POST /api/search lifetime: got %d (%s)", recLife.Code, recLife.Body.String())
	}
	var lifeResp struct {
		Hits []json.RawMessage `json:"hits"`
	}
	if err := json.Unmarshal(recLife.Body.Bytes(), &lifeResp); err != nil {
		t.Fatal(err)
	}
	if len(lifeResp.Hits) == 0 {
		t.Fatalf("expected lifetime search hits, got %s", recLife.Body.String())
	}

	recEmpty := postSearch(`{"query":"nonExistentTokenXYZ987","scope":"conversation","conversationId":""}`)
	if recEmpty.Code != http.StatusOK || !strings.Contains(recEmpty.Body.String(), `"hits":[]`) {
		t.Fatalf("expected non-null empty hits array, got code=%d body=%s", recEmpty.Code, recEmpty.Body.String())
	}
}

func TestSourceChunksResponseShapeMatchesUI(t *testing.T) {
	const tok = "source-chunks-token-123"
	h, _, _, db := newTestSetup(t, ModeStandalone, tok)

	ref, err := db.IndexContent(store.IndexInput{
		SessionID: identity.AnonymousSession("/tmp/source-chunks-fixture"),
		Kind:      "file",
		Label:     "chunk-seed.md",
		Content:   "# Chunk Seed\n\nBody text for source chunks inspector.\n",
	})
	if err != nil {
		t.Fatalf("IndexContent: %v", err)
	}

	postChunks := func(payload string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/api/source-chunks", strings.NewReader(payload))
		req.Host = "127.0.0.1:8765"
		req.Header.Set("X-Agy-Dart-Token", tok)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	rec := postChunks(`{"sourceId":"` + ref.SourceID + `"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/source-chunks: got %d (%s), want 200", rec.Code, rec.Body.String())
	}
	var resp struct {
		OK       bool   `json:"ok"`
		SourceID string `json:"sourceId"`
		Chunks   []struct {
			Title string `json:"title"`
			Body  string `json:"body"`
		} `json:"chunks"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if !resp.OK || resp.SourceID != ref.SourceID || len(resp.Chunks) == 0 {
		t.Fatalf("expected top-level chunks for seeded sourceId, got body=%s", rec.Body.String())
	}
	if !strings.Contains(resp.Chunks[0].Body, "Body text for source chunks inspector.") {
		t.Fatalf("unexpected chunk body: %+v", resp.Chunks[0])
	}

	recBound := postChunks(`{"sourceId":"` + ref.SourceID + `","conversationId":"other-conv"}`)
	if recBound.Code != http.StatusOK || !strings.Contains(recBound.Body.String(), `"chunks":[]`) {
		t.Fatalf("expected bound conversation isolation with empty chunks, got code=%d body=%s", recBound.Code, recBound.Body.String())
	}

	recMissing := postChunks(`{"sourceId":"non-existent-source-id"}`)
	if recMissing.Code != http.StatusOK || !strings.Contains(recMissing.Body.String(), `"chunks":[]`) {
		t.Fatalf("expected non-null empty chunks for missing sourceId, got code=%d body=%s", recMissing.Code, recMissing.Body.String())
	}
}

func assertKeysPresentAndNoPascal(t *testing.T, obj map[string]any, required []string, forbidden []string) {
	t.Helper()
	for _, k := range required {
		if _, ok := obj[k]; !ok {
			t.Fatalf("expected JSON key %q in %v", k, obj)
		}
	}
	for _, k := range forbidden {
		if _, ok := obj[k]; ok {
			t.Fatalf("unexpected PascalCase JSON key %q in %v", k, obj)
		}
	}
}

func TestHandoffUnconfirmedConversationZeroLeak(t *testing.T) {
	const tok = "handoff-unconfirmed-token-123"
	h, _, _, db := newTestSetup(t, ModeStandalone, tok)
	sess := identity.SessionID("conv-secret-1")
	if _, err := db.IndexContent(store.IndexInput{
		SessionID: sess,
		Kind:      "file",
		Label:     "SECRET_MARKER_XYZ",
		Content:   "secret conversation content SECRET_MARKER_XYZ",
	}); err != nil {
		t.Fatalf("IndexContent: %v", err)
	}

	postHandoff := func(payload string) string {
		req := httptest.NewRequest(http.MethodPost, "/api/handoff", strings.NewReader(payload))
		req.Host = "127.0.0.1:8765"
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Agy-Dart-Token", tok)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("POST /api/handoff status=%d body=%s", rec.Code, rec.Body.String())
		}
		return rec.Body.String()
	}

	confirmedBody := postHandoff(`{"scope":"conversation","conversationId":"conv-secret-1","mode":"agent","conversationConfirmed":true,"includeHandoffPrompt":true}`)
	if !strings.Contains(confirmedBody, "SECRET_MARKER_XYZ") || !strings.Contains(confirmedBody, `"confirmedConversation":true`) {
		t.Fatalf("confirmed handoff should include marker and confirmedConversation=true, got: %s", confirmedBody)
	}

	unconfirmedBody := postHandoff(`{"scope":"conversation","conversationId":"conv-secret-1","mode":"agent","conversationConfirmed":false,"includeHandoffPrompt":true}`)
	if strings.Contains(unconfirmedBody, "SECRET_MARKER_XYZ") {
		t.Fatalf("unconfirmed handoff leaked conversation marker: %s", unconfirmedBody)
	}
	if !strings.Contains(unconfirmedBody, `"confirmedConversation":false`) {
		t.Fatalf("unconfirmed handoff missing confirmedConversation=false: %s", unconfirmedBody)
	}

	for _, payload := range []string{
		`{"scope":"global","conversationId":"conv-secret-1","mode":"agent","includeHandoffPrompt":true}`,
		`{"scope":"global","conversationId":"conv-secret-1","mode":"agent","conversationConfirmed":true,"includeHandoffPrompt":true}`,
		`{"scope":"global","sessionId":"conv-secret-1","mode":"agent","includeHandoffPrompt":true}`,
		`{"scope":"GLOBAL","conversationId":"conv-secret-1","mode":"agent","includeHandoffPrompt":true}`,
		`{"scope":"GLOBAL","conversationId":"conv-secret-1","mode":"agent","conversationConfirmed":true,"includeHandoffPrompt":true}`,
		`{"scope":"Global","sessionId":"conv-secret-1","mode":"agent","includeHandoffPrompt":true}`,
	} {
		globalBody := postHandoff(payload)
		if strings.Contains(globalBody, "SECRET_MARKER_XYZ") {
			t.Fatalf("global scope handoff leaked conversation marker for %s: %s", payload, globalBody)
		}
		if !strings.Contains(globalBody, `"scope":"global"`) || !strings.Contains(globalBody, `"confirmedConversation":false`) {
			t.Fatalf("global scope handoff expected scope=global and confirmedConversation=false for %s: %s", payload, globalBody)
		}
	}
}
