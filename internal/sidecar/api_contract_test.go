package sidecar

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode"

	"agy-dart"
	"agy-dart/internal/config"
	"agy-dart/internal/hostapi"
	"agy-dart/internal/identity"
	"agy-dart/internal/lease"
	"agy-dart/internal/notify"
	"agy-dart/internal/quota"
	"agy-dart/internal/store"
	"agy-dart/internal/update"
	"agy-dart/internal/watchdog"
)

const testContractToken = "contract-test-token-0123456789abcdef"

const sampleQuotaUsageJSON = `{
  "status": "SUCCESS",
  "command": {
    "data": {
      "groups": [
        {
          "name": "Gemini",
          "buckets": [
            {"id": "gemini-5h", "window": "5h", "remaining_fraction": 0.75, "reset_time": "2026-12-09T12:00:00Z"}
          ]
        }
      ]
    }
  }
}`

type contractHarness struct {
	handler   http.Handler
	svc       *Service
	host      *fakeConversations
	db        *store.DB
	wd        *watchdog.Monitor
	restarted bool
}

func newContractHarness(t *testing.T, mode Mode, withOptionalDeps bool) *contractHarness {
	t.Helper()
	ch := &contractHarness{}
	env := config.MapEnv{
		HomeDir: t.TempDir(),
		CwdDir:  t.TempDir(),
		Vars: map[string]string{
			"AGY_DART_DISABLE_POPOUT_SPAWN": "1",
		},
	}
	assets := agydart.Dashboard()
	page, err := NewPageRenderer(assets, "9.9.9-contract")
	if err != nil {
		t.Fatal(err)
	}

	var db *store.DB
	var host *fakeConversations
	var wd *watchdog.Monitor
	var cfg *config.Provider
	var qFetcher *quota.Fetcher
	var upd *update.Coordinator
	var popMgr *PopoutManager

	if withOptionalDeps {
		db = newTestDB(t)
		host = &fakeConversations{}
		cfg = config.NewProvider(env)
		now := int64(1_700_000_000_000)
		wd = watchdog.New(watchdog.Deps{
			DB:        db,
			Config:    cfg,
			Host:      host,
			NowWallMs: func() int64 { return now },
			NowMono:   func() time.Duration { return 10 * time.Second },
			FocusFn: func(_ context.Context, _ watchdog.FocusRequest) error {
				return nil
			},
		})
		qFetcher = quota.NewFetcher(
			quota.WithEnabled(true),
			quota.WithRunner(func(_ context.Context, _ string, _ []string, _ []string) (string, string, int, error) {
				return sampleQuotaUsageJSON, "", 0, nil
			}),
		)

		payload := []byte("binary-payload")
		sum := sha256.Sum256(payload)
		shaHex := hex.EncodeToString(sum[:])
		exePath := filepath.Join(t.TempDir(), "agy-dart.exe")
		if err := os.WriteFile(exePath, []byte("old-binary"), 0o755); err != nil {
			t.Fatal(err)
		}
		relJSON := fmt.Sprintf(
			`{"version":"2.0.6","tag":"v2.0.6","assetName":%q,"assetUrl":"https://github.com/zou172866/Antigravity-agy-dart/releases/download/v2.0.6/%s","assetSha256":%q,"singleBinary":true}`,
			update.PlatformAsset(), update.PlatformAsset(), shaHex,
		)
		upd = update.NewCoordinator(
			update.WithCurrentVersion("2.0.5"),
			update.WithExecutablePath(exePath),
			update.WithStore(db),
			update.WithRequireSignature(false),
			update.WithFetcher(func(_ context.Context, rawURL string, _ int64) ([]byte, error) {
				if strings.HasSuffix(rawURL, "latest.json") {
					return []byte(relJSON), nil
				}
				return payload, nil
			}),
		)
	}

	var svc *Service
	var appearanceFn func() (store.UIAppearance, bool)
	var hostIface hostapi.Conversations
	if host != nil {
		hostIface = host
	}
	if db != nil {
		appearanceFn = func() (store.UIAppearance, bool) {
			app, ok, err := store.GetMeta(db.Q, store.KeyUIAppearance())
			return app, err == nil && ok
		}
	}

	popMgr = NewPopoutManager(env, mode, "", testContractToken, func(companionToken string) http.Handler {
		return NewHandler(svc.Routes(), StandaloneFront(companionToken), assets, page, appearanceFn)
	})
	t.Cleanup(popMgr.Close)

	svc = NewService(ServiceDeps{
		DB:       db,
		Watchdog: wd,
		Host:     hostIface,
		Update:   upd,
		Quota:    qFetcher,
		Config:   cfg,
		Env:      env,
		Popout:   popMgr,
		OnRestart: func() {
			ch.restarted = true
		},
		StreamPing: 50 * time.Millisecond,
		StreamPoll: 50 * time.Millisecond,
	})

	var front Front
	if mode == ModeSidecarApp {
		var err error
		front, err = SidecarAppFront(testContractToken, func() []byte { return []byte("// preload\n") })
		if err != nil {
			t.Fatalf("SidecarAppFront: %v", err)
		}
	} else {
		front = StandaloneFront(testContractToken)
	}
	ch.handler = NewHandler(svc.Routes(), front, assets, page, appearanceFn)
	ch.svc = svc
	ch.host = host
	ch.db = db
	ch.wd = wd
	return ch
}

func (h *contractHarness) doJSON(t *testing.T, mode Mode, method, path, body string) (int, map[string]any, http.Header) {
	t.Helper()
	var bodyReader *strings.Reader
	if body != "" {
		bodyReader = strings.NewReader(body)
	} else if method == http.MethodPost {
		bodyReader = strings.NewReader("{}")
	}
	var req *http.Request
	if bodyReader != nil {
		req = httptest.NewRequest(method, path, bodyReader)
	} else {
		req = httptest.NewRequest(method, path, nil)
	}
	req.Host = "127.0.0.1:8765"
	if mode == ModeSidecarApp {
		req.Header.Set("X-Sidecar-Token", testContractToken)
	} else {
		req.Header.Set("X-Agy-Dart-Token", testContractToken)
	}
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	h.handler.ServeHTTP(rec, req)

	var decoded any
	if err := json.Unmarshal(rec.Body.Bytes(), &decoded); err != nil {
		t.Fatalf("%s %s: invalid JSON (%v): %s", method, path, err, rec.Body.String())
	}
	obj, ok := decoded.(map[string]any)
	if !ok {
		t.Fatalf("%s %s: expected JSON object, got %T: %s", method, path, decoded, rec.Body.String())
	}
	return rec.Code, obj, rec.Header()
}

// assertCamelCaseTree verifies that every JSON object key in a decoded value
// starts with a lowercase letter (camelCase), except inside map values explicitly
// exempted (e.g. dynamic config keys if any — though config keys are camelCase too,
// and featureRoi.features uses snake_case feature names).
func assertCamelCaseTree(t *testing.T, route string, v any, path string) {
	t.Helper()
	switch node := v.(type) {
	case map[string]any:
		for k, child := range node {
			if path == ".featureRoi.features" {
				assertCamelCaseTree(t, route, child, path+"."+k)
				continue
			}
			for _, r := range k {
				if unicode.IsUpper(r) {
					t.Fatalf("%s: PascalCase/uppercase-initial key %q at %s", route, k, path)
				}
				break
			}
			assertCamelCaseTree(t, route, child, path+"."+k)
		}
	case []any:
		for i, child := range node {
			assertCamelCaseTree(t, route, child, fmt.Sprintf("%s[%d]", path, i))
		}
	}
}

func assertNonNullArray(t *testing.T, route string, obj map[string]any, key string) {
	t.Helper()
	v, exists := obj[key]
	if !exists {
		t.Fatalf("%s: missing array key %q in %v", route, key, obj)
	}
	if v == nil {
		t.Fatalf("%s: key %q serialized as null instead of []", route, key)
	}
	if _, ok := v.([]any); !ok {
		t.Fatalf("%s: key %q expected []any, got %T", route, key, v)
	}
}

func TestAPIContractCharacterizationAllRoutes(t *testing.T) {
	h := newContractHarness(t, ModeStandalone, true)
	ctx := context.Background()
	now := int64(1_700_000_000_000)

	// Seed deterministic data in DB for search, source-chunks, watchdog, resume, island-state.
	ref, err := h.db.IndexContent(store.IndexInput{
		SessionID: identity.SessionID("conv-contract-1"),
		Kind:      "file",
		Label:     "contract-doc.md",
		Content:   "# Contract Fixture\n\nToken: contractMatchAlpha.\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.db.Q.RecordModifiedFile(identity.SessionID("conv-contract-1"), []string{"internal/sidecar/service.go"}, ".", "edit_file"); err != nil {
		t.Fatal(err)
	}
	if err := h.db.Update(ctx, func(tx *store.Tx) error {
		return store.SetMeta(tx.Q, store.KeyWatchdogLease(identity.ConvID("conv-contract-1")), lease.Lease{
			V:              1,
			ConversationID: identity.ConvID("conv-contract-1"),
			Phase:          lease.LLMInflight,
			ConvTitle:      "Contract Conv",
			WorkspaceLabel: "agy-dart",
			ContextTokens:  50000,
			WindowTokens:   200000,
			CacheTtlSec:    300,
			UpdatedTs:      now - 10_000,
			PhaseChangedTs: now - 10_000,
		})
	}); err != nil {
		t.Fatal(err)
	}
	h.wd.Tick(ctx)

	covered := make(map[string]bool)

	checkRoute := func(method, path, body string, requiredKeys []string) map[string]any {
		t.Helper()
		basePath := strings.Split(path, "?")[0]
		covered[basePath] = true
		code, obj, _ := h.doJSON(t, ModeStandalone, method, path, body)
		if code != http.StatusOK {
			t.Fatalf("%s %s: got HTTP %d (%v), want 200", method, path, code, obj)
		}
		assertCamelCaseTree(t, basePath, obj, "")
		for _, k := range requiredKeys {
			if _, ok := obj[k]; !ok {
				t.Fatalf("%s %s: missing key %q in %v", method, path, k, obj)
			}
		}
		return obj
	}

	// Read routes (11)
	statsObj := checkRoute("POST", "/api/stats", `{"scope":"conversation","conversationId":"conv-contract-1"}`, []string{
		"ok", "scope", "sessionId", "version", "stats", "featureRoi", "netRoi", "quota", "paused", "cliFilter", "readDedup",
	})
	if statsObj["ok"] != true || statsObj["scope"] != "conversation" {
		t.Fatalf("unexpected /api/stats: %v", statsObj)
	}

	cliStatsObj := checkRoute("POST", "/api/cli-stats", `{"scope":"conversation","conversationId":"conv-contract-1","days":14}`, []string{
		"ok", "scope", "sessionId", "report",
	})
	if cliStatsObj["ok"] != true || cliStatsObj["scope"] != "conversation" {
		t.Fatalf("unexpected /api/cli-stats: %v", cliStatsObj)
	}
	cliReportObj := cliStatsObj["report"].(map[string]any)
	for _, k := range []string{
		"indexedSources", "recalledSources", "recallRatePercent",
		"recallCalls", "recallOutputBytes", "sharedDedupSources", "legacyIndexedSources",
	} {
		if _, ok := cliReportObj[k]; !ok {
			t.Fatalf("/api/cli-stats.report missing key %q in %v", k, cliReportObj)
		}
	}
	assertNonNullArray(t, "/api/cli-stats.report", cliReportObj, "byRule")
	assertNonNullArray(t, "/api/cli-stats.report", cliReportObj, "byDay")

	checkRoute("POST", "/api/doctor", `{}`, []string{"ok", "version", "doctor", "config", "configErr"})

	resumeObj := checkRoute("POST", "/api/resume", `{"conversationId":"conv-contract-1"}`, []string{
		"ok", "sessionId", "sessionCheckpoint", "recentSources", "recentEvents",
	})
	assertNonNullArray(t, "/api/resume", resumeObj, "recentSources")
	assertNonNullArray(t, "/api/resume", resumeObj, "recentEvents")

	chunksObj := checkRoute("POST", "/api/source-chunks", fmt.Sprintf(`{"sourceId":%q,"conversationId":"conv-contract-1"}`, ref.SourceID), []string{
		"ok", "sourceId", "chunks",
	})
	assertNonNullArray(t, "/api/source-chunks", chunksObj, "chunks")

	checkRoute("POST", "/api/cache-diag", `{"conversationId":"conv-contract-1"}`, []string{
		"ok", "sessionId", "cacheTtlSec", "estimatedTtlSec", "watermark", "modelProfile",
	})
	checkRoute("POST", "/api/kv", `{"conversationId":"conv-contract-1"}`, []string{
		"ok", "sessionId", "cacheTtlSec", "estimatedTtlSec", "watermark", "modelProfile",
	})

	handoffObj := checkRoute("POST", "/api/handoff", `{"conversationId":"conv-contract-1","mode":"agent"}`, []string{
		"ok", "sessionId", "mode", "brief",
	})
	briefObj := handoffObj["brief"].(map[string]any)
	assertNonNullArray(t, "/api/handoff.brief", briefObj, "recentSources")
	assertNonNullArray(t, "/api/handoff.brief", briefObj, "userConstraints")
	assertNonNullArray(t, "/api/handoff.brief", briefObj, "openTasks")

	wdObj := checkRoute("POST", "/api/watchdog", `{}`, []string{
		"ok", "enabled", "lastTickTs", "keepaliveBusy", "sessions",
	})
	assertNonNullArray(t, "/api/watchdog", wdObj, "sessions")

	checkRoute("POST", "/api/safety-audit", `{}`, []string{"ok", "status", "audit"})

	islandObj := checkRoute("GET", "/api/island-state", "", []string{
		"ok", "status", "autoFollow", "activeConversationId", "activeConversationTitle", "activePhase",
		"isBusy", "hasUsage", "contextTokens", "windowTokens", "contextPct", "watermark",
		"ttlRemainingSec", "ttlMaxSec", "keepalive", "quota", "sessions",
	})
	assertNonNullArray(t, "/api/island-state", islandObj, "sessions")

	// Mutate routes. A missing confirmation must never trigger a copy.
	if status, obj, _ := h.doJSON(t, ModeStandalone, "POST", "/api/memory-migrate", "{}"); status != http.StatusBadRequest {
		t.Fatalf("memory migration without confirmation: %d %v", status, obj)
	}
	covered["/api/memory-migrate"] = true
	searchObj := checkRoute("POST", "/api/search", `{"query":"contractMatchAlpha","conversationId":"conv-contract-1"}`, []string{
		"ok", "hits", "totalMatches", "returned", "offset", "limit", "hasTruncatedSnippets", "truncatedHits",
	})
	assertNonNullArray(t, "/api/search", searchObj, "hits")
	assertNonNullArray(t, "/api/search", searchObj, "truncatedHits")

	checkRoute("POST", "/api/version", `{"fresh":true,"source":"auto"}`, []string{
		"ok", "status", "currentVersion", "latestVersion", "releaseTag", "release", "state",
	})
	checkRoute("POST", "/api/quota", `{"refresh":true}`, []string{"ok", "quota"})
	checkRoute("POST", "/api/cutoff", `{"cutoffBytes":4096,"conversationId":"conv-contract-1"}`, []string{"ok", "cutoffBytes"})

	exObj := checkRoute("POST", "/api/exemptions", `{}`, []string{"ok", "exemptions"})
	assertNonNullArray(t, "/api/exemptions", exObj, "exemptions")

	checkRoute("POST", "/api/toggle-active", `{"paused":true}`, []string{"ok", "paused"})
	checkRoute("POST", "/api/paused", `{"paused":false}`, []string{"ok", "paused"})
	checkRoute("POST", "/api/purge", `{"scope":"conversation","conversationId":"conv-contract-purge"}`, []string{"ok", "purged", "deletedRows"})
	checkRoute("POST", "/api/maintenance", `{"action":"optimize"}`, []string{"ok", "ftsOptimized", "vacuumed", "checkpointStatus", "storageHealth"})
	checkRoute("POST", "/api/maintenance", `{"action":"uiAppearance","theme":"mocha","palette":"sakura","lang":"en"}`, []string{"ok", "appearance"})
	checkRoute("POST", "/api/cli-filter", `{"enabled":true}`, []string{"ok", "enabled"})
	checkRoute("POST", "/api/read-dedup", `{"enabled":true}`, []string{"ok", "enabled"})

	checkRoute("POST", "/api/watchdog/action", `{"action":"setUiAppearance","themeMode":"mocha","palette":"macaron","effectiveTheme":"mocha"}`, []string{"ok", "uiAppearance"})
	checkRoute("POST", "/api/watchdog/action", `{"action":"setUiLang","lang":"zh"}`, []string{"ok", "uiLang", "uiLangSource"})
	checkRoute("POST", "/api/watchdog/action", `{"action":"setTtlKeepalive","conversationId":"conv-contract-1","enabled":true,"maxCount":4}`, []string{
		"ok", "action", "conversationId", "isCustomOverride", "ttlKeepaliveEnabled", "ttlKeepaliveMaxCount", "ttlKeepaliveIntervalSec",
	})
	checkRoute("POST", "/api/watchdog/action", `{"action":"resetTtlKeepalive","conversationId":"conv-contract-1"}`, []string{
		"ok", "action", "conversationId", "isCustomOverride", "ttlKeepaliveEnabled", "ttlKeepaliveMaxCount", "ttlKeepaliveIntervalSec",
	})
	checkRoute("POST", "/api/watchdog/action", `{"action":"resetTtlKeepaliveOverride","conversationId":"conv-contract-1"}`, []string{
		"ok", "action", "conversationId", "isCustomOverride", "ttlKeepaliveEnabled", "ttlKeepaliveMaxCount", "ttlKeepaliveIntervalSec",
	})
	globalKAObj := checkRoute("POST", "/api/watchdog/action", `{"action":"setGlobalKeepalive","maxCount":5,"enabled":true}`, []string{
		"ok", "action", "globalTtlKeepaliveMaxCount",
	})
	assertMatchesOverloadStruct(t, "WatchdogActionOverloads", string(watchdog.ActionSetGlobalKA), globalKAObj)
	checkRoute("POST", "/api/watchdog/action", `{"action":"snooze","conversationId":"conv-contract-1","snoozeSec":120}`, []string{
		"ok", "conversationId", "snoozedUntilTs", "phase",
	})

	checkRoute("POST", "/api/remote-notify", `{"channel":"webhook","webhook":"https://example.com/hook"}`, []string{"ok"})
	checkRoute("POST", "/api/star-prompt", `{"state":"dismissed"}`, []string{"ok", "state"})
	checkRoute("POST", "/api/popout", `{"action":"status"}`, []string{
		"ok", "alwaysOnTop", "alwaysOnTopSupported", "popoutUrl", "windowTitle", "showQuota", "hostOnly", "autoLaunch", "prefsSeq", "focusSeq",
	})
	checkRoute("POST", "/api/auto-update", `{"enabled":true,"source":"auto"}`, []string{"ok", "enabled"})
	if code, _, _ := h.doJSON(t, ModeStandalone, "POST", "/api/update", `{"version":"2.0.7"}`); code != 400 || h.restarted {
		t.Fatalf("changed update target: status=%d restarted=%v", code, h.restarted)
	}
	updateObj := checkRoute("POST", "/api/update", `{"source":"auto"}`, []string{"ok", "updated", "version"})
	if updateObj["updated"] != true || !h.restarted {
		t.Fatalf("expected /api/update to apply and trigger restart: obj=%v restarted=%v", updateObj, h.restarted)
	}

	// Host RPC routes (3) via SidecarApp front
	hApp := newContractHarness(t, ModeSidecarApp, true)
	checkHost := func(path, body string, requiredKeys []string) {
		t.Helper()
		covered[path] = true
		code, obj, _ := hApp.doJSON(t, ModeSidecarApp, "POST", path, body)
		if code != http.StatusOK {
			t.Fatalf("POST %s: got HTTP %d (%v), want 200", path, code, obj)
		}
		assertCamelCaseTree(t, path, obj, "")
		for _, k := range requiredKeys {
			if _, ok := obj[k]; !ok {
				t.Fatalf("POST %s: missing key %q in %v", path, k, obj)
			}
		}
	}
	checkHost("/_sidecar/send-message", `{"conversationId":"conv-1","message":"hello"}`, []string{"ok"})
	checkHost("/_sidecar/new-conversation", `{"message":"start","model":"flash"}`, []string{"ok", "conversationId"})
	checkHost("/_sidecar/get-conversation-metadata", `{"conversationId":"conv-1"}`, []string{
		"id", "title", "projectId", "parentConversationId", "rootConversationId",
		"isBattleMode", "isSubagent", "archived", "runState", "isRunning", "isCancelling", "updateTime",
	})

	// SSE /api/island-stream
	covered["/api/island-stream"] = true
	srv := httptest.NewServer(h.handler)
	defer srv.Close()
	sseCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	sseReq, err := http.NewRequestWithContext(sseCtx, "GET", srv.URL+"/api/island-stream", nil)
	if err != nil {
		t.Fatal(err)
	}
	sseReq.Header.Set("X-Agy-Dart-Token", testContractToken)
	sseResp, err := http.DefaultClient.Do(sseReq)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sseResp.Body.Close() }()
	if sseResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/island-stream: got %d", sseResp.StatusCode)
	}
	sc := bufio.NewScanner(sseResp.Body)
	var sseData string
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "data: ") {
			sseData = strings.TrimPrefix(line, "data: ")
			break
		}
	}
	if sseData == "" {
		t.Fatal("missing SSE data line")
	}
	var sseObj map[string]any
	if err := json.Unmarshal([]byte(sseData), &sseObj); err != nil {
		t.Fatal(err)
	}
	assertCamelCaseTree(t, "/api/island-stream", sseObj, "")
	assertNonNullArray(t, "/api/island-stream", sseObj, "sessions")

	// Assert every route registered in Service.Routes() was covered.
	for _, rt := range h.svc.Routes() {
		if !covered[rt.Path] {
			t.Fatalf("route %s returned by Service.Routes() was not covered by characterization test", rt.Path)
		}
	}
}

func TestAPIContractNonNullArraysAndNilDeps(t *testing.T) {
	// Empty/nil deps must still return [] (never null) and {} for maps.
	hNil := newContractHarness(t, ModeStandalone, false)

	_, statsNil, _ := hNil.doJSON(t, ModeStandalone, "POST", "/api/stats", `{}`)
	assertCamelCaseTree(t, "/api/stats(nil)", statsNil, "")
	roi := statsNil["featureRoi"].(map[string]any)
	if roi["features"] == nil {
		t.Fatalf("/api/stats(nil): featureRoi.features must be {}, got null")
	}

	_, cliStatsNil, _ := hNil.doJSON(t, ModeStandalone, "POST", "/api/cli-stats", `{}`)
	assertCamelCaseTree(t, "/api/cli-stats(nil)", cliStatsNil, "")
	cliNilRep := cliStatsNil["report"].(map[string]any)
	assertNonNullArray(t, "/api/cli-stats(nil).report", cliNilRep, "byRule")
	assertNonNullArray(t, "/api/cli-stats(nil).report", cliNilRep, "byDay")

	_, resumeNil, _ := hNil.doJSON(t, ModeStandalone, "POST", "/api/resume", `{}`)
	assertNonNullArray(t, "/api/resume(nil)", resumeNil, "recentSources")
	assertNonNullArray(t, "/api/resume(nil)", resumeNil, "recentEvents")

	_, chunksNil, _ := hNil.doJSON(t, ModeStandalone, "POST", "/api/source-chunks", `{"sourceId":"missing"}`)
	assertNonNullArray(t, "/api/source-chunks(nil)", chunksNil, "chunks")

	_, wdNil, _ := hNil.doJSON(t, ModeStandalone, "POST", "/api/watchdog", `{}`)
	assertNonNullArray(t, "/api/watchdog(nil)", wdNil, "sessions")

	_, searchNil, _ := hNil.doJSON(t, ModeStandalone, "POST", "/api/search", `{"query":"anything"}`)
	assertNonNullArray(t, "/api/search(nil)", searchNil, "hits")
	assertNonNullArray(t, "/api/search(nil)", searchNil, "truncatedHits")

	_, exNil, _ := hNil.doJSON(t, ModeStandalone, "POST", "/api/exemptions", `{}`)
	assertNonNullArray(t, "/api/exemptions(nil)", exNil, "exemptions")

	_, islandNil, _ := hNil.doJSON(t, ModeStandalone, "GET", "/api/island-state", "")
	assertNonNullArray(t, "/api/island-state(nil)", islandNil, "sessions")

	// Empty DB (with DB != nil, Watchdog != nil, no records) must also emit [].
	hEmpty := newContractHarness(t, ModeStandalone, true)

	_, cliStatsEmpty, _ := hEmpty.doJSON(t, ModeStandalone, "POST", "/api/cli-stats", `{}`)
	cliEmptyRep := cliStatsEmpty["report"].(map[string]any)
	assertNonNullArray(t, "/api/cli-stats(empty).report", cliEmptyRep, "byRule")
	assertNonNullArray(t, "/api/cli-stats(empty).report", cliEmptyRep, "byDay")

	_, resumeEmpty, _ := hEmpty.doJSON(t, ModeStandalone, "POST", "/api/resume", `{}`)
	assertNonNullArray(t, "/api/resume(empty)", resumeEmpty, "recentSources")
	assertNonNullArray(t, "/api/resume(empty)", resumeEmpty, "recentEvents")
	cp := resumeEmpty["sessionCheckpoint"].(map[string]any)
	assertNonNullArray(t, "/api/resume(empty).sessionCheckpoint", cp, "modifiedFiles")

	_, chunksEmpty, _ := hEmpty.doJSON(t, ModeStandalone, "POST", "/api/source-chunks", `{"sourceId":"does-not-exist"}`)
	assertNonNullArray(t, "/api/source-chunks(empty)", chunksEmpty, "chunks")

	_, searchEmpty, _ := hEmpty.doJSON(t, ModeStandalone, "POST", "/api/search", `{"query":"noSuchTermXYZ"}`)
	assertNonNullArray(t, "/api/search(empty)", searchEmpty, "hits")
	assertNonNullArray(t, "/api/search(empty)", searchEmpty, "truncatedHits")

	_, wdEmpty, _ := hEmpty.doJSON(t, ModeStandalone, "POST", "/api/watchdog", `{}`)
	assertNonNullArray(t, "/api/watchdog(empty)", wdEmpty, "sessions")

	_, handoffEmpty, _ := hEmpty.doJSON(t, ModeStandalone, "POST", "/api/handoff", `{}`)
	briefEmpty := handoffEmpty["brief"].(map[string]any)
	assertNonNullArray(t, "/api/handoff(empty).brief", briefEmpty, "recentSources")
	assertNonNullArray(t, "/api/handoff(empty).brief", briefEmpty, "userConstraints")
	assertNonNullArray(t, "/api/handoff(empty).brief", briefEmpty, "openTasks")

	// Quota disabled vs enabled, Update unavailable, Version cached vs error
	codeQ, quotaNil, _ := hNil.doJSON(t, ModeStandalone, "POST", "/api/quota", `{}`)
	if codeQ != 200 || quotaNil["ok"] != true || quotaNil["enabled"] != false {
		t.Fatalf("/api/quota(nil): got %d %v", codeQ, quotaNil)
	}
	codeU, updNil, _ := hNil.doJSON(t, ModeStandalone, "POST", "/api/update", `{}`)
	if codeU != 200 || updNil["ok"] != false || updNil["error"] == "" {
		t.Fatalf("/api/update(nil): got %d %v", codeU, updNil)
	}
}

func TestAPIContractQueryBodyMergeAndErrorEnvelopes(t *testing.T) {
	h := newContractHarness(t, ModeStandalone, true)

	// 1. Query param on GET KindRead
	code, obj, _ := h.doJSON(t, ModeStandalone, "GET", "/api/stats?scope=lifetime", "")
	if code != 200 || obj["scope"] != "lifetime" || obj["sessionId"] != "all" {
		t.Fatalf("GET query param scope=lifetime: got %d %v", code, obj)
	}

	// 2. Body overrides query param on POST
	code, obj, _ = h.doJSON(t, ModeStandalone, "POST", "/api/stats?scope=lifetime", `{"scope":"app"}`)
	if code != 200 || obj["scope"] != "app" || obj["sessionId"] != "app" {
		t.Fatalf("POST body override query param: got %d %v", code, obj)
	}

	// 3. Query param preserved when body does not override it
	code, obj, _ = h.doJSON(t, ModeStandalone, "POST", "/api/source-chunks?sourceId=missing-from-query", `{}`)
	if code != 200 || obj["sourceId"] != "missing-from-query" {
		t.Fatalf("POST query fallback: got %d %v", code, obj)
	}

	// 4. SidecarApp strips query param ?token= so it never pollutes handler data
	hApp := newContractHarness(t, ModeSidecarApp, true)
	req := httptest.NewRequest("POST", "/api/stats?token="+testContractToken+"&scope=app", strings.NewReader(`{}`))
	req.Host = "127.0.0.1:8765"
	rec := httptest.NewRecorder()
	hApp.handler.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("SidecarApp ?token= auth: got %d (%s)", rec.Code, rec.Body.String())
	}
	data, _, err := decodeRequestData(req, ModeSidecarApp)
	if err != nil {
		t.Fatal(err)
	}
	if _, leaked := data["token"]; leaked {
		t.Fatalf("decodeRequestData leaked token into handler data: %v", data)
	}

	// 5. Error envelopes: 400 apiError {"ok": false, "error": "..."} vs 400 JSON parse / 500 {"error": "..."}
	codeBad, errBad, _ := h.doJSON(t, ModeStandalone, "POST", "/api/source-chunks", `{}`)
	if codeBad != http.StatusBadRequest || errBad["ok"] != false || errBad["error"] != "sourceId is required" {
		t.Fatalf("400 apiError envelope: got %d %v", codeBad, errBad)
	}

	codeParse, errParse, _ := h.doJSON(t, ModeStandalone, "POST", "/api/stats", `{not-json`)
	if codeParse != http.StatusBadRequest || errParse["error"] == nil {
		t.Fatalf("400 parse error envelope: got %d %v", codeParse, errParse)
	}
	if _, hasOK := errParse["ok"]; hasOK {
		t.Fatalf("400 parse error envelope should not include ok: %v", errParse)
	}

	// 500 internal error when Host is nil
	hNil := newContractHarness(t, ModeSidecarApp, false)
	code500, err500, _ := hNil.doJSON(t, ModeSidecarApp, "POST", "/_sidecar/send-message", `{"conversationId":"c1","message":"hi"}`)
	if code500 != http.StatusInternalServerError || err500["error"] != "hostapi unavailable" {
		t.Fatalf("500 internal error envelope: got %d %v", code500, err500)
	}

	// Version error envelope (ok: false, status: "error", reason: "network")
	updErr := update.NewCoordinator(
		update.WithCurrentVersion("1.0.0"),
		update.WithFetcher(func(_ context.Context, _ string, _ int64) ([]byte, error) {
			return nil, errors.New("network down")
		}),
	)
	svcErr := NewService(ServiceDeps{Update: updErr})
	hErr := NewHandler(svcErr.Routes(), StandaloneFront(testContractToken), agydart.Dashboard(), PageRenderer{}, nil)
	reqV := httptest.NewRequest("POST", "/api/version", strings.NewReader(`{"fresh":true}`))
	reqV.Host = "127.0.0.1:8765"
	reqV.Header.Set("X-Agy-Dart-Token", testContractToken)
	reqV.Header.Set("Content-Type", "application/json")
	recV := httptest.NewRecorder()
	hErr.ServeHTTP(recV, reqV)
	var vObj map[string]any
	if err := json.Unmarshal(recV.Body.Bytes(), &vObj); err != nil {
		t.Fatal(err)
	}
	if recV.Code != 200 || vObj["ok"] != false || vObj["status"] != "error" || vObj["reason"] != "network" {
		t.Fatalf("version error envelope: got %d %v", recV.Code, vObj)
	}
}

func TestGeneratedAPIContractUpToDate(t *testing.T) {
	generated, err := GenerateAPIContract(EndpointRegistry(), ActionOverloadRegistry(), EnumValues())
	if err != nil {
		t.Fatalf("GenerateAPIContract: %v", err)
	}
	if strings.Contains(generated, "\r\n") {
		t.Fatalf("generated api-contract.d.ts must use LF line endings only")
	}

	contractPath := filepath.Join("..", "..", "web", "src", "generated", "api-contract.d.ts")
	checkedIn, err := os.ReadFile(contractPath)
	if err != nil {
		t.Fatalf("read checked-in %s: %v (run `go run ./cmd/gen-ui-types`)", contractPath, err)
	}
	if string(checkedIn) != generated {
		t.Fatalf("%s is out of date; run `go run ./cmd/gen-ui-types` to regenerate", contractPath)
	}

	// Verify EndpointRegistry covers exact same paths as Service.Routes()
	svc := NewService(ServiceDeps{})
	regMap := make(map[string]Kind)
	for _, ep := range EndpointRegistry() {
		regMap[ep.Path] = ep.Kind
	}
	for _, rt := range svc.Routes() {
		k, ok := regMap[rt.Path]
		if !ok {
			t.Fatalf("Service.Routes() route %s is missing from EndpointRegistry()", rt.Path)
		}
		if k != rt.Kind {
			t.Fatalf("EndpointRegistry() kind mismatch for %s: got %v, want %v", rt.Path, k, rt.Kind)
		}
		delete(regMap, rt.Path)
	}
	if len(regMap) != 0 {
		t.Fatalf("EndpointRegistry() contains extra routes not in Service.Routes(): %v", regMap)
	}
}

func TestSchemaGeneratorRefusesUntaggedFieldsAndDeterministic(t *testing.T) {
	type BadUntaggedDTO struct {
		OK       bool   `json:"ok"`
		Untagged string // missing json tag
	}
	if _, err := generateAPIContractWithExtra(
		EndpointRegistry(),
		ActionOverloadRegistry(),
		EnumValues(),
		[]any{BadUntaggedDTO{}},
	); err == nil {
		t.Fatalf("expected GenerateAPIContract to fail when an exported DTO field lacks a json tag")
	}

	first, err := GenerateAPIContract(EndpointRegistry(), ActionOverloadRegistry(), EnumValues())
	if err != nil {
		t.Fatal(err)
	}
	second, err := GenerateAPIContract(EndpointRegistry(), ActionOverloadRegistry(), EnumValues())
	if err != nil {
		t.Fatal(err)
	}
	if first != second {
		t.Fatalf("GenerateAPIContract output is non-deterministic across runs")
	}
}

func TestSchemaGeneratorUsesKindStreamNotHardcodedPath(t *testing.T) {
	type customEvent struct {
		OK bool `json:"ok"`
	}
	dts, err := GenerateAPIContract([]EndpointSpec{
		{Path: "/api/custom-island-stream", Kind: KindStream, Request: IslandStateRequest{}, Response: IslandSnapshotResponse{}},
		{Path: "/api/other-stream", Kind: KindStream, Request: EmptyRequest{}, Response: customEvent{}},
	}, nil, EnumValues())
	if err != nil {
		t.Fatalf("GenerateAPIContract: %v", err)
	}
	if !strings.Contains(dts, `"/api/custom-island-stream": { kind: "stream"; request: IslandStateRequest; response: IslandSnapshotEvent };`) {
		t.Fatalf("expected custom KindStream IslandSnapshotResponse to map to IslandSnapshotEvent:\n%s", dts)
	}
	if !strings.Contains(dts, `"/api/other-stream": { kind: "stream"; request: EmptyRequest; response: customEvent };`) {
		t.Fatalf("expected non-island KindStream endpoint to keep its own response type:\n%s", dts)
	}
}

func assertMatchesOverloadStruct(t *testing.T, groupName, key string, obj map[string]any) {
	t.Helper()
	var entry *OverloadEntry
	for _, g := range ActionOverloadRegistry() {
		if g.Name != groupName {
			continue
		}
		for i := range g.Entries {
			if g.Entries[i].Key == key {
				entry = &g.Entries[i]
				break
			}
		}
	}
	if entry == nil {
		t.Fatalf("missing overload %s[%q]", groupName, key)
	}
	for _, v := range entry.Variants {
		rt := reflect.TypeOf(v)
		if rt.Kind() != reflect.Struct {
			continue
		}
		allowed := make(map[string]bool)
		required := make([]string, 0)
		for i := 0; i < rt.NumField(); i++ {
			sf := rt.Field(i)
			if !sf.IsExported() {
				continue
			}
			tag := sf.Tag.Get("json")
			if tag == "" || tag == "-" {
				continue
			}
			parts := strings.Split(tag, ",")
			name := parts[0]
			if name == "" {
				continue
			}
			allowed[name] = true
			omitempty := false
			for _, opt := range parts[1:] {
				if opt == "omitempty" {
					omitempty = true
				}
			}
			if !omitempty {
				required = append(required, name)
			}
		}
		matched := true
		for k := range obj {
			if !allowed[k] {
				matched = false
				break
			}
		}
		if matched {
			for _, req := range required {
				if _, ok := obj[req]; !ok {
					matched = false
					break
				}
			}
		}
		if matched {
			return
		}
	}
	t.Fatalf("%s[%q] response %v did not match any declared struct variant %+v", groupName, key, obj, entry.Variants)
}

func assertStringSetEqual(t *testing.T, name string, gotSlice []string, want map[string]bool) {
	t.Helper()
	got := make(map[string]bool, len(gotSlice))
	for _, v := range gotSlice {
		if got[v] {
			t.Fatalf("%s contains duplicate value %q", name, v)
		}
		got[v] = true
		if !want[v] {
			t.Fatalf("%s contains unexpected value %q", name, v)
		}
	}
	for k := range want {
		if !got[k] {
			t.Fatalf("%s missing domain validator value %q", name, k)
		}
	}
}

func TestEnumRegistryMatchesDomainValidators(t *testing.T) {
	enums := EnumValues()
	assertStringSetEqual(t, "EnumValues().LeasePhases", enums.LeasePhases, map[string]bool{
		lease.Idle.String():        true,
		lease.LLMInflight.String(): true,
		lease.ToolRunning.String(): true,
		lease.SubagentBG.String():  true,
	})
	for _, p := range enums.LeasePhases {
		if _, ok := lease.ParsePhase(p); !ok {
			t.Fatalf("EnumValues().LeasePhases contains invalid phase %q", p)
		}
	}
	assertStringSetEqual(t, "EnumValues().LeaseSeverities", enums.LeaseSeverities, map[string]bool{
		lease.SeverityIdle.String():    true,
		lease.SeverityActive.String():  true,
		lease.SeveritySuspect.String(): true,
		lease.SeverityStalled.String(): true,
		lease.SeveritySnoozed.String(): true,
	})
	for _, sev := range enums.LeaseSeverities {
		if _, ok := lease.ParseSeverity(sev); !ok {
			t.Fatalf("EnumValues().LeaseSeverities contains invalid severity %q", sev)
		}
	}
	assertStringSetEqual(t, "EnumValues().UIPalettes", enums.UIPalettes, validUIPalettes)
	assertStringSetEqual(t, "EnumValues().UIThemeModes", enums.UIThemeModes, validUIThemeModes)
	assertStringSetEqual(t, "EnumValues().EffectiveThemes", enums.EffectiveThemes, validEffectiveThemes)
	assertStringSetEqual(t, "EnumValues().UILocales", enums.UILocales, validUILocales)
	assertStringSetEqual(t, "EnumValues().RemoteNotifyChannels", enums.RemoteNotifyChannels, map[string]bool{
		string(notify.ChannelWebhook):  true,
		string(notify.ChannelTelegram): true,
		string(notify.ChannelFeishu):   true,
		string(notify.ChannelDingTalk): true,
		string(notify.ChannelBark):     true,
		string(notify.ChannelNtfy):     true,
	})
	assertStringSetEqual(t, "EnumValues().UpdateSources", enums.UpdateSources, map[string]bool{
		string(update.SourceAuto):     true,
		string(update.SourceOfficial): true,
		string(update.SourceCN):       true,
	})
	assertStringSetEqual(t, "EnumValues().PurgeScopes", enums.PurgeScopes, map[string]bool{
		string(store.PurgeSession):  true,
		string(store.PurgeWorktree): true,
		string(store.PurgeAll):      true,
		string(store.PurgeStale):    true,
		string(store.PurgeApp):      true,
	})
}
