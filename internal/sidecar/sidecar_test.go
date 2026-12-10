package sidecar

import (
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

	agydart "agy-dart"
	"agy-dart/internal/config"
	"agy-dart/internal/hostapi"
	"agy-dart/internal/identity"
	"agy-dart/internal/lease"
	"agy-dart/internal/notify"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/proc"
	"agy-dart/internal/store"
	"agy-dart/internal/update"
	"agy-dart/internal/watchdog"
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

	// 1. GET / with allowed loopback Host must return 200 and NEVER embed uiTok.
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

	// 2. Host, Origin, Referer, and Sec-Fetch-Site guards must reject attacker requests on GET / and POST /api/*.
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

	// Verify bound conversation scope isolates unrelated sessions.
	recBound := postSearch(`{"query":"agyDartVerifyToken","scope":"conversation","conversationId":"other-conv"}`)
	if recBound.Code != http.StatusOK || !strings.Contains(recBound.Body.String(), `"hits":[]`) {
		t.Fatalf("expected bound conversation isolation with empty hits, got code=%d body=%s", recBound.Code, recBound.Body.String())
	}

	// Verify lifetime scope searches across sessions.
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

	// Verify non-matching query still returns non-null JSON array [] for hits.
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

	// Standalone UI sends only {"sourceId": ...} and reads top-level data.chunks.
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

	// Bound conversationId must isolate sources belonging to another session.
	recBound := postChunks(`{"sourceId":"` + ref.SourceID + `","conversationId":"other-conv"}`)
	if recBound.Code != http.StatusOK || !strings.Contains(recBound.Body.String(), `"chunks":[]`) {
		t.Fatalf("expected bound conversation isolation with empty chunks, got code=%d body=%s", recBound.Code, recBound.Body.String())
	}

	// Unknown sourceId returns non-null empty chunks array.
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

func TestPopoutPreferenceActionsAndPersistence(t *testing.T) {
	const tok = "popout-prefs-token-123"
	h, _, _, db := newTestSetup(t, ModeStandalone, tok)

	postPopout := func(handler http.Handler, payload string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/api/popout", strings.NewReader(payload))
		req.Host = "127.0.0.1:8765"
		req.Header.Set("X-Agy-Dart-Token", tok)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	// Initial status defaults: showQuota=true, hostOnly=true, autoLaunch=false, alwaysOnTop=false, prefsSeq=0, focusSeq=0
	recInit := postPopout(h, `{"action":"status"}`)
	if recInit.Code != http.StatusOK {
		t.Fatalf("initial status: got %d (%s)", recInit.Code, recInit.Body.String())
	}
	var st0 map[string]any
	if err := json.Unmarshal(recInit.Body.Bytes(), &st0); err != nil {
		t.Fatal(err)
	}
	assertKeysPresentAndNoPascal(t, st0,
		[]string{"ok", "alwaysOnTop", "showQuota", "hostOnly", "autoLaunch", "prefsSeq", "focusSeq"},
		[]string{"OK", "AlwaysOnTop", "ShowQuota", "HostOnly", "AutoLaunch", "PrefsSeq", "FocusSeq"},
	)
	if st0["showQuota"] != true || st0["hostOnly"] != true || st0["autoLaunch"] != false || st0["alwaysOnTop"] != false {
		t.Fatalf("unexpected initial popout prefs: %v", st0)
	}
	if st0["prefsSeq"] != float64(0) || st0["focusSeq"] != float64(0) {
		t.Fatalf("expected prefsSeq=0 focusSeq=0, got %v", st0)
	}

	// Test all 4 preference actions: each returns 200 and monotonically bumps prefsSeq
	cases := []struct {
		payload string
		field   string
		want    bool
		wantSeq float64
	}{
		{`{"action":"setShowQuota","enabled":false}`, "showQuota", false, 1},
		{`{"action":"setHostOnly","enabled":false}`, "hostOnly", false, 2},
		{`{"action":"setAutoLaunch","enabled":true}`, "autoLaunch", true, 3},
		{`{"action":"setAlwaysOnTop","enabled":true}`, "alwaysOnTop", true, 4},
	}
	for _, tc := range cases {
		rec := postPopout(h, tc.payload)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: got %d (%s), want 200", tc.payload, rec.Code, rec.Body.String())
		}
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if body["ok"] != true || body[tc.field] != tc.want || body["prefsSeq"] != tc.wantSeq {
			t.Fatalf("%s: got %v, want %s=%v prefsSeq=%v", tc.payload, body, tc.field, tc.want, tc.wantSeq)
		}
	}

	// Verify status reflects all 4 changes
	recAfter := postPopout(h, `{"action":"status"}`)
	if recAfter.Code != http.StatusOK {
		t.Fatalf("status after: got %d", recAfter.Code)
	}
	var stAfter map[string]any
	if err := json.Unmarshal(recAfter.Body.Bytes(), &stAfter); err != nil {
		t.Fatal(err)
	}
	if stAfter["showQuota"] != false || stAfter["hostOnly"] != false || stAfter["autoLaunch"] != true || stAfter["alwaysOnTop"] != true || stAfter["prefsSeq"] != float64(4) {
		t.Fatalf("status did not reflect updates: %v", stAfter)
	}

	// Verify SQLite persistence across a fresh PopoutManager + Service sharing db
	env2 := config.MapEnv{Vars: map[string]string{"AGY_DART_DISABLE_POPOUT_SPAWN": "1"}}
	popMgr2 := NewPopoutManager(env2, ModeStandalone, "", tok, nil)
	svc2 := NewService(ServiceDeps{DB: db, Env: env2, Popout: popMgr2})
	assets := agydart.Dashboard()
	page, err := NewPageRenderer(assets, "9.9.9-test")
	if err != nil {
		t.Fatal(err)
	}
	h2 := NewHandler(svc2.Routes(), StandaloneFront(tok), assets, page, nil)
	recPersist := postPopout(h2, `{"action":"status"}`)
	if recPersist.Code != http.StatusOK {
		t.Fatalf("persisted status: got %d", recPersist.Code)
	}
	var stPersist map[string]any
	if err := json.Unmarshal(recPersist.Body.Bytes(), &stPersist); err != nil {
		t.Fatal(err)
	}
	if stPersist["showQuota"] != false || stPersist["hostOnly"] != false || stPersist["autoLaunch"] != true {
		t.Fatalf("SQLite did not persist popout prefs: %v", stPersist)
	}

	// Verify focusSeq bumps when open focuses an existing island child
	_ = postPopout(h, `{"action":"open"}`)
	recOpen2 := postPopout(h, `{"action":"open"}`)
	if recOpen2.Code != http.StatusOK {
		t.Fatalf("second open: got %d (%s)", recOpen2.Code, recOpen2.Body.String())
	}
	var open2 map[string]any
	if err := json.Unmarshal(recOpen2.Body.Bytes(), &open2); err != nil {
		t.Fatal(err)
	}
	if open2["focusSeq"] != float64(1) {
		t.Fatalf("expected focusSeq=1 on second open, got %v", open2)
	}

	// Verify bad payloads return 400
	for _, bad := range []string{
		`{"action":"setShowQuota"}`,
		`{"action":"setShowQuota","enabled":"yes"}`,
		`{"action":"setShowQuota","enabled":"true"}`,
		`{"action":"setShowQuota","enabled":123}`,
		`{"action":"setShowQuota","enabled":null}`,
		`{"action":"setHostOnly"}`,
		`{"action":"setHostOnly","enabled":1}`,
		`{"action":"setAutoLaunch"}`,
		`{"action":"setAutoLaunch","enabled":"false"}`,
		`{"action":"setAlwaysOnTop"}`,
		`{"action":"setAlwaysOnTop","enabled":[]}`,
	} {
		recBad := postPopout(h, bad)
		if recBad.Code != http.StatusBadRequest {
			t.Fatalf("bad popout payload %s: got %d (%s), want 400", bad, recBad.Code, recBad.Body.String())
		}
	}
}

func TestWatchdogCamelCaseAndSetTTLKeepalive(t *testing.T) {
	const tok = "wd-parity-token-123"
	db := newTestDB(t)
	now := time.Now().UnixMilli()
	cid := identity.ConvID("conv-parity-1")
	if err := db.Update(context.Background(), func(tx *store.Tx) error {
		return store.SetMeta(tx.Q, store.KeyWatchdogLease(cid), lease.Lease{
			V:               1,
			ConversationID:  cid,
			Phase:           lease.LLMInflight,
			PhaseChangedTs:  now - 200_000,
			UpdatedTs:       now - 200_000,
			LastHeartbeatTs: now - 200_000,
			ConvTitle:       "Parity Session",
			Cwd:             "/repo/agy-dart",
			WorkspaceLabel:  "agy-dart",
			ActiveTool:      "run_command",
			ContextTokens:   42000,
			WindowTokens:    200000,
			CacheTtlSec:     300,
			Model:           "gemini-2.5-pro",
		})
	}); err != nil {
		t.Fatal(err)
	}

	env := config.MapEnv{Vars: map[string]string{"AGY_DART_DISABLE_POPOUT_SPAWN": "1"}}
	wd := watchdog.New(watchdog.Deps{
		DB:        db,
		Config:    config.NewProvider(env),
		NowWallMs: func() int64 { return now },
		NowMono:   func() time.Duration { return 10 * time.Second },
	})
	wd.Tick(context.Background())

	svc := NewService(ServiceDeps{
		DB:       db,
		Watchdog: wd,
		Config:   config.NewProvider(env),
		Env:      env,
	})
	assets := agydart.Dashboard()
	page, err := NewPageRenderer(assets, "9.9.9-test")
	if err != nil {
		t.Fatal(err)
	}
	h := NewHandler(svc.Routes(), StandaloneFront(tok), assets, page, nil)

	doPost := func(path, payload string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", path, strings.NewReader(payload))
		req.Host = "127.0.0.1:8765"
		req.Header.Set("X-Agy-Dart-Token", tok)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// 1. Verify /api/watchdog serializes SessionStatus with exact camelCase keys and string severity
	recWd := doPost("/api/watchdog", `{}`)
	if recWd.Code != http.StatusOK {
		t.Fatalf("POST /api/watchdog: got %d (%s)", recWd.Code, recWd.Body.String())
	}
	var wdMap map[string]any
	if err := json.Unmarshal(recWd.Body.Bytes(), &wdMap); err != nil {
		t.Fatal(err)
	}
	sessList, ok := wdMap["sessions"].([]any)
	if !ok || len(sessList) != 1 {
		t.Fatalf("expected 1 session in /api/watchdog, got %v", wdMap["sessions"])
	}
	sess0, ok := sessList[0].(map[string]any)
	if !ok {
		t.Fatalf("session[0] not object: %T", sessList[0])
	}
	assertKeysPresentAndNoPascal(t, sess0,
		[]string{"conversationId", "phase", "subphase", "severity", "rawSeverity", "silentSec", "stalledSec", "suspectSec", "progressPct", "causeId", "incidentKey", "updatedTs", "ackedUntilTs", "isSubagent", "selfHealed", "convTitle", "cwd", "workspaceLabel", "activeTool", "activeToolSummary", "contextTokens", "model"},
		[]string{"ConversationID", "Phase", "Severity", "RawSeverity", "SilentSec", "StalledSec", "SuspectSec", "ProgressPct", "CauseID", "IncidentKey", "UpdatedTs", "AckedUntilTs", "IsSubagent", "SelfHealed", "ConvTitle", "Cwd", "WorkspaceLabel", "ActiveTool", "ActiveToolSummary", "ContextTokens", "Model"},
	)
	if sess0["conversationId"] != "conv-parity-1" || sess0["convTitle"] != "Parity Session" {
		t.Fatalf("unexpected session values: %v", sess0)
	}
	if _, isStr := sess0["severity"].(string); !isStr {
		t.Fatalf("expected string severity (e.g. stalled), got %T (%v)", sess0["severity"], sess0["severity"])
	}

	// 2. Verify /api/watchdog/action snooze serializes ActionResult in camelCase
	recSnooze := doPost("/api/watchdog/action", `{"action":"snooze","conversationId":"conv-parity-1","snoozeSec":120}`)
	if recSnooze.Code != http.StatusOK {
		t.Fatalf("POST /api/watchdog/action snooze: got %d (%s)", recSnooze.Code, recSnooze.Body.String())
	}
	var snoozeMap map[string]any
	if err := json.Unmarshal(recSnooze.Body.Bytes(), &snoozeMap); err != nil {
		t.Fatal(err)
	}
	assertKeysPresentAndNoPascal(t, snoozeMap,
		[]string{"ok", "conversationId", "snoozedUntilTs", "phase"},
		[]string{"OK", "ConversationID", "SnoozedUntilTs", "Phase", "ClearedCount", "Focused", "Error"},
	)

	// 3. Verify setTtlKeepalive valid payloads (enabled, maxCount, intervalSec, unbound, followGlobal)
	recKA1 := doPost("/api/watchdog/action", `{"action":"setTtlKeepalive","conversationId":"conv-parity-1","enabled":true}`)
	if recKA1.Code != http.StatusOK {
		t.Fatalf("setTtlKeepalive enabled: got %d (%s)", recKA1.Code, recKA1.Body.String())
	}
	var ka1 map[string]any
	if err := json.Unmarshal(recKA1.Body.Bytes(), &ka1); err != nil {
		t.Fatal(err)
	}
	if ka1["ok"] != true || ka1["ttlKeepaliveEnabled"] != true || ka1["conversationId"] != "conv-parity-1" {
		t.Fatalf("unexpected setTtlKeepalive enabled response: %v", ka1)
	}

	recKA2 := doPost("/api/watchdog/action", `{"action":"setTtlKeepalive","conversationId":"conv-parity-1","maxCount":5,"intervalSec":180}`)
	if recKA2.Code != http.StatusOK {
		t.Fatalf("setTtlKeepalive maxCount+intervalSec: got %d (%s)", recKA2.Code, recKA2.Body.String())
	}
	var ka2 map[string]any
	if err := json.Unmarshal(recKA2.Body.Bytes(), &ka2); err != nil {
		t.Fatal(err)
	}
	if ka2["ttlKeepaliveMaxCount"] != float64(5) || ka2["ttlKeepaliveIntervalSec"] != float64(180) {
		t.Fatalf("unexpected setTtlKeepalive maxCount/intervalSec response: %v", ka2)
	}

	// Unbound (no conversationId) setTtlKeepalive must succeed
	recKAUnbound := doPost("/api/watchdog/action", `{"action":"setTtlKeepalive","maxCount":4}`)
	if recKAUnbound.Code != http.StatusOK {
		t.Fatalf("setTtlKeepalive unbound: got %d (%s)", recKAUnbound.Code, recKAUnbound.Body.String())
	}

	// followGlobal resets custom override
	recKAFollow := doPost("/api/watchdog/action", `{"action":"setTtlKeepalive","conversationId":"conv-parity-1","followGlobal":true}`)
	if recKAFollow.Code != http.StatusOK {
		t.Fatalf("setTtlKeepalive followGlobal: got %d (%s)", recKAFollow.Code, recKAFollow.Body.String())
	}
	var kaFollow map[string]any
	if err := json.Unmarshal(recKAFollow.Body.Bytes(), &kaFollow); err != nil {
		t.Fatal(err)
	}
	if kaFollow["isCustomOverride"] != false {
		t.Fatalf("expected isCustomOverride=false after followGlobal, got %v", kaFollow)
	}

	// Invalid setTtlKeepalive payloads must return 400
	for _, bad := range []string{
		`{"action":"setTtlKeepalive","maxCount":0}`,
		`{"action":"setTtlKeepalive","maxCount":21}`,
		`{"action":"setTtlKeepalive","maxCount":1.5}`,
		`{"action":"setTtlKeepalive","maxCount":"bad"}`,
		`{"action":"setTtlKeepalive","maxCount":true}`,
		`{"action":"setTtlKeepalive","maxCount":null}`,
		`{"action":"setTtlKeepalive","intervalSec":30}`,
		`{"action":"setTtlKeepalive","intervalSec":3601}`,
		`{"action":"setTtlKeepalive","intervalSec":"bad"}`,
		`{"action":"setTtlKeepalive","enabled":"notabool"}`,
		`{"action":"setTtlKeepalive","enabled":null}`,
		`{"action":"setTtlKeepalive","conversationId":"../evil"}`,
	} {
		recBad := doPost("/api/watchdog/action", bad)
		if recBad.Code != http.StatusBadRequest {
			t.Fatalf("bad setTtlKeepalive %s: got %d (%s), want 400", bad, recBad.Code, recBad.Body.String())
		}
	}
}

func TestVersionEndpointCamelCase(t *testing.T) {
	const tok = "version-camel-token-123"
	relJSON := `{"version":"99.0.0","tag":"v99.0.0","assetName":"agy-dart-99.0.0.tar.gz","assetUrl":"https://github.com/zou172866/Antigravity-agy-dart/releases/download/v99.0.0/agy-dart-99.0.0.tar.gz","assetSha256":"` + strings.Repeat("a", 64) + `"}`
	coord := update.NewCoordinator(
		update.WithCurrentVersion("1.0.0"),
		update.WithFetcher(func(_ context.Context, _ string, _ int64) ([]byte, error) {
			return []byte(relJSON), nil
		}),
	)
	svc := NewService(ServiceDeps{Update: coord})
	assets := agydart.Dashboard()
	page, err := NewPageRenderer(assets, "1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	h := NewHandler(svc.Routes(), StandaloneFront(tok), assets, page, nil)

	postVer := func(payload string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/api/version", strings.NewReader(payload))
		req.Host = "127.0.0.1:8765"
		req.Header.Set("X-Agy-Dart-Token", tok)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// Cached / idle state check
	recIdle := postVer(`{"mode":"auto"}`)
	if recIdle.Code != http.StatusOK {
		t.Fatalf("POST /api/version idle: got %d (%s)", recIdle.Code, recIdle.Body.String())
	}
	var idleBody map[string]any
	if err := json.Unmarshal(recIdle.Body.Bytes(), &idleBody); err != nil {
		t.Fatal(err)
	}
	if idleBody["ok"] != true || idleBody["status"] != "idle" || idleBody["currentVersion"] != "1.0.0" {
		t.Fatalf("unexpected /api/version idle body: %v", idleBody)
	}
	stateMap, ok := idleBody["state"].(map[string]any)
	if !ok {
		t.Fatalf("expected state object, got %T", idleBody["state"])
	}
	assertKeysPresentAndNoPascal(t, stateMap,
		[]string{"status", "busy", "currentVersion", "latestVersion", "lastCheckAt", "lastError", "restartRequired"},
		[]string{"Status", "Busy", "CurrentVersion", "LatestVersion", "LastCheckAt", "LastError", "RestartRequired"},
	)

	// Fresh manual check
	recFresh := postVer(`{"mode":"manual","fresh":true}`)
	if recFresh.Code != http.StatusOK {
		t.Fatalf("POST /api/version fresh: got %d (%s)", recFresh.Code, recFresh.Body.String())
	}
	var freshBody map[string]any
	if err := json.Unmarshal(recFresh.Body.Bytes(), &freshBody); err != nil {
		t.Fatal(err)
	}
	if freshBody["status"] != "update" || freshBody["latestVersion"] != "99.0.0" || freshBody["currentVersion"] != "1.0.0" {
		t.Fatalf("unexpected /api/version fresh body: %v", freshBody)
	}
	freshState := freshBody["state"].(map[string]any)
	if freshState["latestVersion"] != "99.0.0" || freshState["status"] != "checked" {
		t.Fatalf("unexpected fresh state: %v", freshState)
	}
}

func TestIslandStateAndStreamEnrichedSnapshot(t *testing.T) {
	const tok = "island-snapshot-token-123"
	db := newTestDB(t)
	now := time.Now().UnixMilli()
	cid := identity.ConvID("conv-island-1")
	if err := db.Update(context.Background(), func(tx *store.Tx) error {
		return store.SetMeta(tx.Q, store.KeyWatchdogLease(cid), lease.Lease{
			V:              1,
			ConversationID: cid,
			Phase:          lease.Idle,
			Subphase:       "stopped",
			StopReason:     "end_turn",
			ConvTitle:      "Island Conv",
			WorkspaceLabel: "agy-dart",
			ContextTokens:  100000,
			WindowTokens:   200000,
			CacheTtlSec:    300,
			IdleAnchorTs:   now - 60_000,
			CacheOriginTs:  now - 60_000,
			UpdatedTs:      now - 60_000,
		})
	}); err != nil {
		t.Fatal(err)
	}

	env := config.MapEnv{Vars: map[string]string{"AGY_DART_DISABLE_POPOUT_SPAWN": "1"}}
	cfgProv := config.NewProvider(env)
	wd := watchdog.New(watchdog.Deps{
		DB:        db,
		Config:    cfgProv,
		NowWallMs: func() int64 { return now },
		NowMono:   func() time.Duration { return 10 * time.Second },
	})
	wd.Tick(context.Background())

	popMgr := NewPopoutManager(env, ModeStandalone, "", tok, nil)
	svc := NewService(ServiceDeps{
		DB:         db,
		Watchdog:   wd,
		Config:     cfgProv,
		Env:        env,
		Popout:     popMgr,
		StreamPing: 50 * time.Millisecond,
		StreamPoll: 50 * time.Millisecond,
	})
	assets := agydart.Dashboard()
	page, err := NewPageRenderer(assets, "9.9.9-test")
	if err != nil {
		t.Fatal(err)
	}
	h := NewHandler(svc.Routes(), StandaloneFront(tok), assets, page, nil)

	// Enable keepalive with maxCount=4 for conv-island-1 and toggle showQuota=false
	reqKA := httptest.NewRequest("POST", "/api/watchdog/action", strings.NewReader(`{"action":"setTtlKeepalive","conversationId":"conv-island-1","maxCount":4}`))
	reqKA.Host = "127.0.0.1:8765"
	reqKA.Header.Set("X-Agy-Dart-Token", tok)
	reqKA.Header.Set("Content-Type", "application/json")
	recKA := httptest.NewRecorder()
	h.ServeHTTP(recKA, reqKA)
	if recKA.Code != http.StatusOK {
		t.Fatalf("setTtlKeepalive: got %d", recKA.Code)
	}

	reqSQ := httptest.NewRequest("POST", "/api/popout", strings.NewReader(`{"action":"setShowQuota","enabled":false}`))
	reqSQ.Host = "127.0.0.1:8765"
	reqSQ.Header.Set("X-Agy-Dart-Token", tok)
	reqSQ.Header.Set("Content-Type", "application/json")
	recSQ := httptest.NewRecorder()
	h.ServeHTTP(recSQ, reqSQ)
	if recSQ.Code != http.StatusOK {
		t.Fatalf("setShowQuota: got %d", recSQ.Code)
	}

	// Verify /api/island-state autoFollow picks conv-island-1 and populates all native fields
	reqState := httptest.NewRequest("GET", "/api/island-state", nil)
	reqState.Host = "127.0.0.1:8765"
	reqState.Header.Set("X-Agy-Dart-Token", tok)
	recState := httptest.NewRecorder()
	h.ServeHTTP(recState, reqState)
	if recState.Code != http.StatusOK {
		t.Fatalf("GET /api/island-state: got %d (%s)", recState.Code, recState.Body.String())
	}

	assertIslandPayload := func(raw []byte) {
		t.Helper()
		var snap map[string]any
		if err := json.Unmarshal(raw, &snap); err != nil {
			t.Fatal(err)
		}
		assertKeysPresentAndNoPascal(t, snap,
			[]string{"ok", "status", "autoFollow", "activeConversationId", "activeConversationTitle", "activePhase", "isBusy", "hasUsage", "contextTokens", "windowTokens", "contextPct", "watermark", "ttlRemainingSec", "ttlMaxSec", "keepalive", "quota", "sessions"},
			[]string{"OK", "Status", "Sessions"},
		)
		if snap["activeConversationId"] != "conv-island-1" || snap["activeConversationTitle"] != "Island Conv" {
			t.Fatalf("unexpected active conversation in island snapshot: %v", snap)
		}
		if snap["hasUsage"] != true || snap["contextPct"] != float64(50) || snap["ttlMaxSec"] != float64(300) {
			t.Fatalf("unexpected usage metrics: hasUsage=%v contextPct=%v ttlMaxSec=%v", snap["hasUsage"], snap["contextPct"], snap["ttlMaxSec"])
		}
		ttlRem, ok := snap["ttlRemainingSec"].(float64)
		if !ok || ttlRem < 0 || ttlRem > 300 {
			t.Fatalf("unexpected ttlRemainingSec: %v", snap["ttlRemainingSec"])
		}
		stObj := snap["status"].(map[string]any)
		assertKeysPresentAndNoPascal(t, stObj,
			[]string{"prefsSeq", "showQuota", "hostOnly", "autoLaunch", "alwaysOnTop", "focusSeq"},
			[]string{"PrefsSeq", "ShowQuota", "HostOnly", "AutoLaunch", "AlwaysOnTop", "FocusSeq"},
		)
		if stObj["showQuota"] != false || stObj["prefsSeq"] != float64(1) {
			t.Fatalf("unexpected status prefs in island snapshot: %v", stObj)
		}
		kaObj := snap["keepalive"].(map[string]any)
		if kaObj["enabled"] != true || kaObj["maxCount"] != float64(4) {
			t.Fatalf("unexpected keepalive in island snapshot: %v", kaObj)
		}
		sessArr, ok := snap["sessions"].([]any)
		if !ok || len(sessArr) != 1 {
			t.Fatalf("expected non-null sessions array with 1 item, got %v", snap["sessions"])
		}
		sess0 := sessArr[0].(map[string]any)
		if sess0["conversationId"] != "conv-island-1" {
			t.Fatalf("expected camelCase conversationId on island session, got %v", sess0)
		}
	}
	assertIslandPayload(recState.Body.Bytes())

	// Also verify /api/island-stream SSE emits the enriched snapshot
	srv := httptest.NewServer(h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	sseReq, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/api/island-stream", nil)
	sseReq.Header.Set("X-Agy-Dart-Token", tok)
	sseResp, err := http.DefaultClient.Do(sseReq)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sseResp.Body.Close() }()
	sc := bufio.NewScanner(sseResp.Body)
	var dataLine string
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "data: ") {
			dataLine = strings.TrimPrefix(line, "data: ")
			break
		}
	}
	if dataLine == "" {
		t.Fatalf("missing SSE snapshot data line")
	}
	assertIslandPayload([]byte(dataLine))

	// Empty sessions must serialize as [] (not null)
	svcEmpty := NewService(ServiceDeps{Env: env})
	snapEmpty := svcEmpty.buildIslandSnapshot(context.Background(), "", true)
	emptyJSON, err := json.Marshal(snapEmpty)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(emptyJSON), `"sessions":[]`) {
		t.Fatalf("expected non-null empty sessions array, got %s", string(emptyJSON))
	}
}

func TestSetTTLKeepaliveConcurrentAndNullInterval(t *testing.T) {
	const tok = "ka-race-token-123"
	_, _, _, db := newTestSetup(t, ModeStandalone, tok)

	env := config.MapEnv{Vars: map[string]string{"AGY_DART_DISABLE_POPOUT_SPAWN": "1"}}
	cfg := config.NewProvider(env)
	wd := watchdog.New(watchdog.Deps{DB: db, Config: cfg})
	svc := NewService(ServiceDeps{DB: db, Watchdog: wd, Config: cfg, Env: env})
	assets := agydart.Dashboard()
	page, err := NewPageRenderer(assets, "9.9.9-test")
	if err != nil {
		t.Fatal(err)
	}
	h := NewHandler(svc.Routes(), StandaloneFront(tok), assets, page, nil)

	postAction := func(payload string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/api/watchdog/action", strings.NewReader(payload))
		req.Host = "127.0.0.1:8765"
		req.Header.Set("X-Agy-Dart-Token", tok)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	for i := 0; i < 40; i++ {
		convID := fmt.Sprintf("race-conv-%d", i)
		if rec := postAction(fmt.Sprintf(`{"action":"setTtlKeepalive","conversationId":%q,"enabled":true}`, convID)); rec.Code != http.StatusOK {
			t.Fatalf("enable %s: got %d (%s)", convID, rec.Code, rec.Body.String())
		}

		start := make(chan struct{})
		var wg sync.WaitGroup
		wg.Add(2)
		var rec1, rec2 *httptest.ResponseRecorder
		go func() {
			defer wg.Done()
			<-start
			rec1 = postAction(fmt.Sprintf(`{"action":"setTtlKeepalive","conversationId":%q,"maxCount":9}`, convID))
		}()
		go func() {
			defer wg.Done()
			<-start
			rec2 = postAction(fmt.Sprintf(`{"action":"setTtlKeepalive","conversationId":%q,"intervalSec":600}`, convID))
		}()
		close(start)
		wg.Wait()
		if rec1.Code != http.StatusOK || rec2.Code != http.StatusOK {
			t.Fatalf("concurrent setTtlKeepalive %s: codes=%d,%d bodies=%s | %s", convID, rec1.Code, rec2.Code, rec1.Body.String(), rec2.Body.String())
		}

		saved, ok, err := store.GetMeta(db.Q, store.KeyKeepaliveConv(identity.ConvID(convID)))
		if err != nil || !ok {
			t.Fatalf("GetMeta %s: ok=%v err=%v", convID, ok, err)
		}
		if saved.MaxCount == nil || *saved.MaxCount != 9 || saved.IntervalSec == nil || *saved.IntervalSec != 600 || saved.Enabled == nil || !*saved.Enabled {
			t.Fatalf("lost update on %s: saved=%+v", convID, saved)
		}
	}

	// intervalSec: null resets interval to 0 (auto) without toggling enabled off.
	recNull := postAction(`{"action":"setTtlKeepalive","conversationId":"race-conv-0","intervalSec":null}`)
	if recNull.Code != http.StatusOK {
		t.Fatalf("intervalSec null: got %d (%s)", recNull.Code, recNull.Body.String())
	}
	var nullResp struct {
		OK          bool `json:"ok"`
		Enabled     bool `json:"ttlKeepaliveEnabled"`
		MaxCount    int  `json:"ttlKeepaliveMaxCount"`
		IntervalSec int  `json:"ttlKeepaliveIntervalSec"`
	}
	if err := json.Unmarshal(recNull.Body.Bytes(), &nullResp); err != nil {
		t.Fatal(err)
	}
	if !nullResp.OK || !nullResp.Enabled || nullResp.MaxCount != 9 || nullResp.IntervalSec != 0 {
		t.Fatalf("unexpected intervalSec:null response: %+v (body=%s)", nullResp, recNull.Body.String())
	}
}

func TestSetGlobalKeepalivePersistsAcrossRestartAndHydratesWatchdog(t *testing.T) {
	const tok = "tok-global-ka"
	_, _, _, db := newTestSetup(t, ModeStandalone, tok)

	env := config.MapEnv{Vars: map[string]string{"AGY_DART_DISABLE_POPOUT_SPAWN": "1"}}
	cfgProv := config.NewProvider(env)
	assets := agydart.Dashboard()
	page, err := NewPageRenderer(assets, "9.9.9-test")
	if err != nil {
		t.Fatal(err)
	}

	makeHandler := func() http.Handler {
		mon := watchdog.New(watchdog.Deps{DB: db, Config: cfgProv})
		svc := NewService(ServiceDeps{DB: db, Config: cfgProv, Watchdog: mon, Env: env})
		return NewHandler(svc.Routes(), StandaloneFront(tok), assets, page, nil)
	}

	post := func(h http.Handler, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		req.Host = "127.0.0.1:4242"
		req.Header.Set("X-Agy-Dart-Token", tok)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	h1 := makeHandler()
	recSet := post(h1, "/api/watchdog/action", `{"action":"setGlobalKeepalive","maxCount":5,"enabled":true}`)
	if recSet.Code != http.StatusOK {
		t.Fatalf("setGlobalKeepalive 5: got %d (%s)", recSet.Code, recSet.Body.String())
	}
	var setResp struct {
		OK                         bool `json:"ok"`
		GlobalTtlKeepaliveMaxCount int  `json:"globalTtlKeepaliveMaxCount"`
	}
	if err := json.Unmarshal(recSet.Body.Bytes(), &setResp); err != nil {
		t.Fatal(err)
	}
	if !setResp.OK || setResp.GlobalTtlKeepaliveMaxCount != 5 {
		t.Fatalf("unexpected setGlobalKeepalive response: %+v", setResp)
	}

	// Simulate fresh Monitor + Service reload backed by the same SQLite DB.
	h2 := makeHandler()
	recWd := post(h2, "/api/watchdog", `{}`)
	if recWd.Code != http.StatusOK {
		t.Fatalf("/api/watchdog after reload: got %d (%s)", recWd.Code, recWd.Body.String())
	}
	var wdResp struct {
		OK                         bool `json:"ok"`
		GlobalTtlKeepaliveMaxCount int  `json:"globalTtlKeepaliveMaxCount"`
	}
	if err := json.Unmarshal(recWd.Body.Bytes(), &wdResp); err != nil {
		t.Fatal(err)
	}
	if !wdResp.OK || wdResp.GlobalTtlKeepaliveMaxCount != 5 {
		t.Fatalf("expected hydrated globalTtlKeepaliveMaxCount=5 after reload, got %+v (body=%s)", wdResp, recWd.Body.String())
	}

	// Setting maxCount=0 turns global keepalive off and persists 0.
	recOff := post(h2, "/api/watchdog/action", `{"action":"setGlobalKeepalive","maxCount":0,"enabled":false}`)
	if recOff.Code != http.StatusOK {
		t.Fatalf("setGlobalKeepalive 0: got %d (%s)", recOff.Code, recOff.Body.String())
	}
	saved, ok, err := store.GetMeta(db.Q, store.KeyKeepaliveGlobalMax())
	if err != nil || !ok || saved != 0 {
		t.Fatalf("expected persisted global max 0, got saved=%d ok=%v err=%v", saved, ok, err)
	}
}
