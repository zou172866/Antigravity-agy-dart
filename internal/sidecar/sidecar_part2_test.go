package sidecar

import (
	agydart "agy-dart"
	"agy-dart/internal/config"
	"agy-dart/internal/identity"
	"agy-dart/internal/lease"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/sqlite"
	"agy-dart/internal/store"
	"agy-dart/internal/update"
	"agy-dart/internal/watchdog"
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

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

	for _, allowed := range []string{"default", " DEFAULT ", "__unbound__", " __UNBOUND__ ", "conv-global-1"} {
		recAllowed := doPost("/api/watchdog/action", fmt.Sprintf(`{"action":"setTtlKeepalive","conversationId":%q,"enabled":true}`, allowed))
		if recAllowed.Code != http.StatusOK {
			t.Fatalf("setTtlKeepalive allowed conversationId %q: got %d (%s), want 200", allowed, recAllowed.Code, recAllowed.Body.String())
		}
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
		`{"action":"setTtlKeepalive","conversationId":"global","enabled":true}`,
		`{"action":"setTtlKeepalive","conversationId":"GLOBAL","enabled":true}`,
		`{"action":"setTtlKeepalive","conversationId":" global ","enabled":true}`,
		`{"action":"setTtlKeepalive","conversationId":"all","enabled":true}`,
		`{"action":"setTtlKeepalive","conversationId":"ALL","enabled":true}`,
		`{"action":"setTtlKeepalive","conversationId":"app","enabled":true}`,
		`{"action":"setTtlKeepalive","conversationId":"lifetime","enabled":true}`,
	} {
		recBad := doPost("/api/watchdog/action", bad)
		if recBad.Code != http.StatusBadRequest {
			t.Fatalf("bad setTtlKeepalive %s: got %d (%s), want 400", bad, recBad.Code, recBad.Body.String())
		}
	}
}

func TestVersionEndpointCamelCase(t *testing.T) {
	const tok = "version-camel-token-123"
	relJSON := `{"version":"1.1.0","tag":"v1.1.0","singleBinary":true,"assetName":"` + update.PlatformAsset() + `","assetUrl":"https://github.com/zou172866/Antigravity-agy-dart/releases/download/v1.1.0/` + update.PlatformAsset() + `","assetSha256":"` + strings.Repeat("a", 64) + `"}`
	coord := update.NewCoordinator(
		update.WithCurrentVersion("1.0.0"),
		update.WithRequireSignature(false),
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
	if freshBody["status"] != "update" || freshBody["latestVersion"] != "1.1.0" || freshBody["currentVersion"] != "1.0.0" {
		t.Fatalf("unexpected /api/version fresh body: %v", freshBody)
	}
	freshState := freshBody["state"].(map[string]any)
	if freshState["latestVersion"] != "1.1.0" || freshState["status"] != "checked" {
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

	// Setting intervalSec alone persists cache:ttl_keepalive_global_interval_sec without resetting maxCount.
	recIv := post(h2, "/api/watchdog/action", `{"action":"setGlobalKeepalive","intervalSec":240}`)
	if recIv.Code != http.StatusOK {
		t.Fatalf("setGlobalKeepalive intervalSec 240: got %d (%s)", recIv.Code, recIv.Body.String())
	}
	if recBad := post(h2, "/api/watchdog/action", `{"action":"setGlobalKeepalive","intervalSec":30}`); recBad.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for intervalSec=30, got %d (%s)", recBad.Code, recBad.Body.String())
	}
	h3 := makeHandler()
	recWdIv := post(h3, "/api/watchdog", `{}`)
	if recWdIv.Code != http.StatusOK {
		t.Fatalf("/api/watchdog after interval reload: got %d (%s)", recWdIv.Code, recWdIv.Body.String())
	}
	var wdIvResp struct {
		OK                            bool `json:"ok"`
		GlobalTtlKeepaliveMaxCount    int  `json:"globalTtlKeepaliveMaxCount"`
		GlobalTtlKeepaliveIntervalSec *int `json:"globalTtlKeepaliveIntervalSec"`
	}
	if err := json.Unmarshal(recWdIv.Body.Bytes(), &wdIvResp); err != nil {
		t.Fatal(err)
	}
	if !wdIvResp.OK || wdIvResp.GlobalTtlKeepaliveMaxCount != 5 || wdIvResp.GlobalTtlKeepaliveIntervalSec == nil || *wdIvResp.GlobalTtlKeepaliveIntervalSec != 240 {
		t.Fatalf("expected maxCount=5 and intervalSec=240 after reload, got %+v (body=%s)", wdIvResp, recWdIv.Body.String())
	}
	recIsland := post(h3, "/api/island-state", `{"autoFollow":true}`)
	if recIsland.Code != http.StatusOK {
		t.Fatalf("/api/island-state: got %d (%s)", recIsland.Code, recIsland.Body.String())
	}
	var islandResp struct {
		Keepalive struct {
			IntervalSec *int `json:"intervalSec"`
		} `json:"keepalive"`
	}
	if err := json.Unmarshal(recIsland.Body.Bytes(), &islandResp); err != nil {
		t.Fatal(err)
	}
	if islandResp.Keepalive.IntervalSec == nil || *islandResp.Keepalive.IntervalSec != 240 {
		t.Fatalf("expected island keepalive.intervalSec=240, got %+v (body=%s)", islandResp, recIsland.Body.String())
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

func TestHandleHandoffInfersMetaWorkspaceAndValidatesCwd(t *testing.T) {
	const tok = "0123456789abcdef0123456789abcdef0123456789abcdef"
	h, _, _, db := newTestSetup(t, ModeStandalone, tok)

	wsDir := t.TempDir()
	outsideDir := t.TempDir()
	convID := identity.ConvID("conv-handoff-infer-1")
	if err := store.SetMeta(db.Q, store.KeySessionWorkspace(convID), store.SessionWorkspace{
		Cwd:       wsDir,
		UpdatedTs: 5000,
	}); err != nil {
		t.Fatal(err)
	}

	postHandoff := func(body string) map[string]any {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/api/handoff", strings.NewReader(body))
		req.Host = "127.0.0.1:8765"
		req.Header.Set("X-Agy-Dart-Token", tok)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("POST /api/handoff (%s): got %d (%s)", body, rec.Code, rec.Body.String())
		}
		var out map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	// Empty cwd falls back to store meta workspace
	resp := postHandoff(`{"conversationId":"conv-handoff-infer-1","mode":"agent"}`)
	brief := resp["brief"].(map[string]any)
	if gotWs, _ := brief["workspace"].(string); gotWs == "" {
		t.Fatalf("expected inferred workspace in brief, got %v", brief)
	}

	// External cwd not in known worktrees is rejected (empty workspace)
	respOut := postHandoff(fmt.Sprintf(`{"conversationId":"conv-handoff-infer-1","mode":"agent","cwd":%q}`, outsideDir))
	briefOut := respOut["brief"].(map[string]any)
	if gotWs, _ := briefOut["workspace"].(string); gotWs != "" {
		t.Fatalf("expected unallowed external cwd rejected, got %q", gotWs)
	}

	// Unconfirmed conversation in agent mode skips workspace inference
	respUnconf := postHandoff(`{"scope":"conversation","conversationId":"default","mode":"agent"}`)
	briefUnconf := respUnconf["brief"].(map[string]any)
	if gotWs, _ := briefUnconf["workspace"].(string); gotWs != "" {
		t.Fatalf("expected unconfirmed conversation to skip workspace inference, got %q", gotWs)
	}
}

func TestSidecarSecurityContainmentAndHeaderValidation(t *testing.T) {
	const tok = "sec-hardening-token-123"
	h, _, _, _ := newTestSetup(t, ModeStandalone, tok)

	// 1. /ui/ route containment: traversal out of ui/ must return 404
	for _, path := range []string{"/ui/../index.html", "/ui/../popout-island-mac.js"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Host = "127.0.0.1:8765"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("GET %s: got %d, want 404", path, rec.Code)
		}
	}

	// 2. Host header port range validation: out-of-range ports must return 403
	for _, badHost := range []string{"127.0.0.1:99999", "127.0.0.1:0", "localhost:65536", "[::1]:0"} {
		req := httptest.NewRequest(http.MethodPost, "/api/maintenance", strings.NewReader(`{}`))
		req.Host = badHost
		req.Header.Set("X-Agy-Dart-Token", tok)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("Host %q: got %d, want 403", badHost, rec.Code)
		}
	}

	// 3. Referer userinfo smuggling must return 403
	reqRef := httptest.NewRequest(http.MethodPost, "/api/maintenance", strings.NewReader(`{}`))
	reqRef.Host = "127.0.0.1:8765"
	reqRef.Header.Set("X-Agy-Dart-Token", tok)
	reqRef.Header.Set("Content-Type", "application/json")
	reqRef.Header.Set("Referer", "http://evil.com@127.0.0.1:8765/p")
	recRef := httptest.NewRecorder()
	h.ServeHTTP(recRef, reqRef)
	if recRef.Code != http.StatusForbidden {
		t.Fatalf("Referer with userinfo: got %d, want 403", recRef.Code)
	}

	// 4. Maintenance uiAppearance must validate theme/palette/lang allowlists
	for _, badBody := range []string{
		`{"action":"uiAppearance","theme":"evil-theme"}`,
		`{"action":"uiAppearance","palette":"evil-palette"}`,
		`{"action":"uiAppearance","lang":"xx"}`,
	} {
		reqM := httptest.NewRequest(http.MethodPost, "/api/maintenance", strings.NewReader(badBody))
		reqM.Host = "127.0.0.1:8765"
		reqM.Header.Set("X-Agy-Dart-Token", tok)
		reqM.Header.Set("Content-Type", "application/json")
		recM := httptest.NewRecorder()
		h.ServeHTTP(recM, reqM)
		if recM.Code != http.StatusBadRequest {
			t.Fatalf("POST /api/maintenance %s: got %d, want 400 (%s)", badBody, recM.Code, recM.Body.String())
		}
	}
}

func TestHandleHandoffUsesDepsEnv(t *testing.T) {
	fakeGemini := t.TempDir()
	convID := "conv-handoff-env-123"
	logsDir := filepath.Join(fakeGemini, "antigravity", "brain", convID, ".system_generated", "logs")
	if err := os.MkdirAll(logsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	tx := filepath.Join(logsDir, "transcript.jsonl")
	if err := os.WriteFile(tx, []byte(`{"step_index":0,"type":"USER_INPUT","content":"Do not edit secrets.yaml"}`+"\n"+`{"step_index":1,"type":"CHECKPOINT","compacted":true}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	svc := NewService(ServiceDeps{
		Env: config.MapEnv{
			HomeDir: t.TempDir(),
			Vars:    map[string]string{"ANTIGRAVITY_GEMINI_DIR": fakeGemini},
		},
	})
	res, err := svc.handleHandoff(context.Background(), &http.Request{Method: http.MethodPost}, map[string]any{
		"conversationId": convID,
		"confirmed":      true,
	})
	if err != nil {
		t.Fatal(err)
	}
	hr := res.(HandoffResponse)
	if !strings.Contains(hr.Markdown, "secrets.yaml") {
		t.Fatalf("handleHandoff ignored ServiceDeps.Env ANTIGRAVITY_GEMINI_DIR; markdown=%q", hr.Markdown)
	}
}

func TestSidecarHardeningD1aToD1e(t *testing.T) {
	db, err := store.Open(pathutil.Abs(filepath.Join(t.TempDir(), "s.db")), store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	svc := NewService(ServiceDeps{DB: db, Env: config.MapEnv{}})

	// D1a: handleSearch must truncate on UTF-8 rune boundaries so CJK queries match.
	q := strings.Repeat("中", 90)
	if _, err := db.Q.IndexContent(store.IndexInput{
		SessionID: "default", Worktree: "/tmp", Kind: "note", Label: "cjk", Content: q,
	}); err != nil {
		t.Fatal(err)
	}
	sRes, err := svc.handleSearch(context.Background(), nil, map[string]any{"query": q})
	if err != nil {
		t.Fatal(err)
	}
	if sr := sRes.(SearchResponse); sr.Returned == 0 {
		t.Fatalf("handleSearch returned 0 hits for 90-rune CJK query")
	}

	// D1b: handleCutoff rejects NaN/Inf/negative/overflow/fractional floats and accepts integers.
	for _, bad := range []any{float64(1e30), float64(-1), float64(1.5), math.NaN(), math.Inf(1)} {
		if _, err := svc.handleCutoff(context.Background(), nil, map[string]any{"cutoffBytes": bad}); err == nil {
			t.Fatalf("handleCutoff(%v) unexpectedly succeeded", bad)
		}
	}
	if res, err := svc.handleCutoff(context.Background(), nil, map[string]any{"cutoffBytes": float64(1024)}); err != nil || res.(CutoffResponse).CutoffBytes != 1024 {
		t.Fatalf("handleCutoff(1024) failed: res=%+v err=%v", res, err)
	}

	// D1c: handleMaintenance uiAppearance merges omitted fields with existing values.
	if err := store.SetMeta(db.Q, store.KeyUIAppearance(), store.UIAppearance{
		Theme: "mocha", Palette: "sakura", Lang: "zh", HandoffGreeting: "partner",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.handleMaintenance(context.Background(), nil, map[string]any{"action": "uiAppearance", "theme": "light"}); err != nil {
		t.Fatal(err)
	}
	gotApp, _, err := store.GetMeta(db.Q, store.KeyUIAppearance())
	if err != nil {
		t.Fatal(err)
	}
	if gotApp.Theme != "light" || gotApp.Palette != "sakura" || gotApp.Lang != "zh" || gotApp.HandoffGreeting != "partner" {
		t.Fatalf("handleMaintenance clobbered omitted UIAppearance fields: %+v", gotApp)
	}

	// D1e: handleExemptions toggleCategory & reset.
	if _, err := svc.handleExemptions(context.Background(), nil, map[string]any{"action": "add", "ext": ".foo"}); err != nil {
		t.Fatal(err)
	}
	togOff, err := svc.handleExemptions(context.Background(), nil, map[string]any{"action": "toggleCategory", "ext": "images"})
	if err != nil {
		t.Fatal(err)
	}
	if cats := togOff.(ExemptionsResponse).ActiveCategories; len(cats) != 5 {
		t.Fatalf("toggleCategory off failed: %+v", togOff)
	}
	togOn, err := svc.handleExemptions(context.Background(), nil, map[string]any{"action": "toggleCategory", "ext": "images"})
	if err != nil || len(togOn.(ExemptionsResponse).ActiveCategories) != 6 {
		t.Fatalf("toggleCategory on failed: %+v err=%v", togOn, err)
	}
	_, _ = svc.handleExemptions(context.Background(), nil, map[string]any{"action": "toggleCategory", "ext": "code"})
	resetRes, err := svc.handleExemptions(context.Background(), nil, map[string]any{"action": "reset"})
	if err != nil {
		t.Fatal(err)
	}
	rr := resetRes.(ExemptionsResponse)
	if len(rr.Exemptions) != 0 || len(rr.ActiveCategories) != 6 {
		t.Fatalf("reset failed: %+v", rr)
	}

	// D1e: handleRemoteNotify honors enabled=false, url, and cooldownSec.
	if _, err := svc.handleRemoteNotify(context.Background(), nil, map[string]any{
		"enabled":     false,
		"channel":     "webhook",
		"url":         "https://example.invalid/hook",
		"cooldownSec": float64(120),
	}); err != nil {
		t.Fatal(err)
	}
	rnCfg, ok, err := store.GetMeta(db.Q, store.KeyRemoteNotifyConfig())
	if err != nil || !ok || rnCfg.Enabled || rnCfg.Webhook != "https://example.invalid/hook" || rnCfg.CooldownSec != 120 {
		t.Fatalf("handleRemoteNotify persisted wrong config: ok=%v err=%v cfg=%+v", ok, err, rnCfg)
	}
	// Partial update omitting enabled/channel/url must preserve previous values.
	if _, err := svc.handleRemoteNotify(context.Background(), nil, map[string]any{
		"cooldownSec": float64(60),
	}); err != nil {
		t.Fatalf("partial handleRemoteNotify failed: %v", err)
	}
	rnCfg2, ok, err := store.GetMeta(db.Q, store.KeyRemoteNotifyConfig())
	if err != nil || !ok || rnCfg2.Enabled || rnCfg2.Channel != "webhook" || rnCfg2.Webhook != "https://example.invalid/hook" || rnCfg2.CooldownSec != 60 {
		t.Fatalf("partial handleRemoteNotify clobbered existing fields: ok=%v err=%v cfg=%+v", ok, err, rnCfg2)
	}

	// D1e: handleWatchdogAction forwards params for setDesktopNotify, snooze, setConvKeepalive, focus.
	wd := watchdog.New(watchdog.Deps{DB: db})
	wdSvc := NewService(ServiceDeps{DB: db, Watchdog: wd, Env: config.MapEnv{}})
	if _, err := wdSvc.handleWatchdogAction(context.Background(), nil, map[string]any{"action": "setDesktopNotify", "enabled": false}); err != nil {
		t.Fatalf("setDesktopNotify failed: %v", err)
	}
	if _, err := wdSvc.handleWatchdogAction(context.Background(), nil, map[string]any{"action": "setConvKeepalive", "conversationId": "conv-1", "enabled": true, "maxCount": float64(4), "intervalSec": float64(90)}); err != nil {
		t.Fatalf("setConvKeepalive failed: %v", err)
	}
	kaCfg, ok, err := store.GetMeta(db.Q, store.KeyKeepaliveConv(identity.ConvID("conv-1")))
	if err != nil || !ok || kaCfg.Enabled == nil || !*kaCfg.Enabled || kaCfg.MaxCount == nil || *kaCfg.MaxCount != 4 || kaCfg.IntervalSec == nil || *kaCfg.IntervalSec != 90 {
		t.Fatalf("setConvKeepalive dropped params: ok=%v err=%v cfg=%+v", ok, err, kaCfg)
	}
	if _, err := wdSvc.handleWatchdogAction(context.Background(), nil, map[string]any{"action": "snooze", "conversationId": "conv-1", "snoozeSec": float64(0)}); err == nil {
		t.Fatal("expected snoozeSec=0 to return 400")
	}
	if _, err := wdSvc.handleWatchdogAction(context.Background(), nil, map[string]any{"action": "focus", "conversationId": "conv-1", "skipOSFocus": "bad"}); err == nil {
		t.Fatal("expected non-bool skipOSFocus to return 400")
	}
}

func TestIsReservedIslandConvIDGlobal(t *testing.T) {
	for _, id := range []string{"global", "GLOBAL", " Global "} {
		if !isReservedIslandConvID(id) {
			t.Errorf("isReservedIslandConvID(%q) = false, want true", id)
		}
	}
	if isReservedIslandConvID("conv-global-1") {
		t.Errorf("isReservedIslandConvID(%q) = true, want false", "conv-global-1")
	}
}

func TestKeepaliveSiblingActionsConvIDValidation(t *testing.T) {
	const tok = "ka-sibling-convid-token"
	db := newTestDB(t)
	env := config.MapEnv{Vars: map[string]string{"AGY_DART_DISABLE_POPOUT_SPAWN": "1"}}
	wd := watchdog.New(watchdog.Deps{
		DB:     db,
		Config: config.NewProvider(env),
	})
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

	postAction := func(payload string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/watchdog/action", strings.NewReader(payload))
		req.Host = "127.0.0.1:8765"
		req.Header.Set("X-Agy-Dart-Token", tok)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	rejected := []string{
		"global",
		"GLOBAL",
		" global ",
		"all",
		"ALL",
		"app",
		"APP",
		"lifetime",
		"LIFETIME",
		"../evil",
	}

	actions := []struct {
		name     string
		rejected []string
		allowed  []string
		extra    string
	}{
		{
			name:     "resetTtlKeepalive",
			rejected: rejected,
			allowed:  []string{"", "default", " DEFAULT ", "__unbound__", " __UNBOUND__ ", "conv-123"},
		},
		{
			name:     "resetTtlKeepaliveOverride",
			rejected: rejected,
			allowed:  []string{"", "default", " DEFAULT ", "__unbound__", " __UNBOUND__ ", "conv-123"},
		},
		{
			name:     "setConvKeepalive",
			rejected: append([]string{"", "   ", "default", "DEFAULT", " default "}, rejected...),
			allowed:  []string{"__unbound__", " __UNBOUND__ ", "conv-123"},
			extra:    `,"enabled":true`,
		},
	}

	for _, tc := range actions {
		for _, bad := range tc.rejected {
			body := fmt.Sprintf(`{"action":%q,"conversationId":%q%s}`, tc.name, bad, tc.extra)
			rec := postAction(body)
			if rec.Code != http.StatusBadRequest {
				t.Errorf("%s rejected conversationId %q: got %d (%s), want 400", tc.name, bad, rec.Code, rec.Body.String())
			} else if !strings.Contains(rec.Body.String(), "Invalid 'conversationId' value") {
				t.Errorf("%s rejected conversationId %q: got body %s, want Invalid 'conversationId' value", tc.name, bad, rec.Body.String())
			}
		}
		for _, good := range tc.allowed {
			body := fmt.Sprintf(`{"action":%q,"conversationId":%q%s}`, tc.name, good, tc.extra)
			rec := postAction(body)
			if rec.Code != http.StatusOK {
				t.Errorf("%s allowed conversationId %q: got %d (%s), want 200", tc.name, good, rec.Code, rec.Body.String())
			}
		}
	}
}

func TestDesktopNotifyPersistenceAndEcho(t *testing.T) {
	const tok = "desktop-notify-echo-token"
	db := newTestDB(t)

	// Seed v1-compatible SQLite meta keys directly to reproduce "DB has true, panel echoes Off".
	rawDB, err := sqlite.Open(db.DBPath(), sqlite.Options{})
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range map[string]string{
		"watchdog:desktop_notify":  "true",
		"cache:ttl_desktop_notify": "true",
		"safety_desktop_notify":    "1",
	} {
		if _, err := rawDB.Exec("INSERT INTO meta (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value", k, v); err != nil {
			_ = rawDB.Close()
			t.Fatal(err)
		}
	}
	_ = rawDB.Close()

	makeHandler := func() http.Handler {
		env := config.MapEnv{Vars: map[string]string{"AGY_DART_DISABLE_POPOUT_SPAWN": "1"}}
		cfg := config.NewProvider(env)
		wd := watchdog.New(watchdog.Deps{DB: db, Config: cfg})
		wd.Tick(t.Context())
		svc := NewService(ServiceDeps{DB: db, Watchdog: wd, Config: cfg, Env: env})
		assets := agydart.Dashboard()
		page, err := NewPageRenderer(assets, "9.9.9-test")
		if err != nil {
			t.Fatal(err)
		}
		return NewHandler(svc.Routes(), StandaloneFront(tok), assets, page, nil)
	}

	reqJSON := func(h http.Handler, method, path, body string) map[string]any {
		t.Helper()
		var req *http.Request
		if body != "" {
			req = httptest.NewRequest(method, path, strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
		} else {
			req = httptest.NewRequest(method, path, nil)
		}
		req.Host = "127.0.0.1:8765"
		req.Header.Set("X-Agy-Dart-Token", tok)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s %s returned %d: %s", method, path, rec.Code, rec.Body.String())
		}
		var out map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode %s %s: %v", method, path, err)
		}
		return out
	}

	h1 := makeHandler()
	wd1 := reqJSON(h1, http.MethodGet, "/api/watchdog", "")
	if wd1["desktopNotifyEnabled"] != true {
		t.Fatalf("/api/watchdog desktopNotifyEnabled = %v, want true (payload=%v)", wd1["desktopNotifyEnabled"], wd1)
	}
	if wd1["ttlDesktopNotifyEnabled"] != true {
		t.Fatalf("/api/watchdog ttlDesktopNotifyEnabled = %v, want true (payload=%v)", wd1["ttlDesktopNotifyEnabled"], wd1)
	}
	sf1 := reqJSON(h1, http.MethodGet, "/api/safety-audit", "")
	if sf1["desktopNotifyEnabled"] != true {
		t.Fatalf("/api/safety-audit desktopNotifyEnabled = %v, want true (payload=%v)", sf1["desktopNotifyEnabled"], sf1)
	}

	// Toggle watchdog desktop notify OFF without clobbering TTL or safety notify.
	_ = reqJSON(h1, http.MethodPost, "/api/watchdog/action", `{"action":"setDesktopNotify","enabled":false}`)
	h2 := makeHandler() // fresh monitor+service must reload persisted state from SQLite
	wd2 := reqJSON(h2, http.MethodGet, "/api/watchdog", "")
	sf2 := reqJSON(h2, http.MethodGet, "/api/safety-audit", "")
	if wd2["desktopNotifyEnabled"] != false || wd2["ttlDesktopNotifyEnabled"] != true || sf2["desktopNotifyEnabled"] != true {
		t.Fatalf("after setDesktopNotify=false: wd=%v sf=%v", wd2, sf2)
	}

	// Toggle TTL and safety notify independently and verify persistence across restart.
	_ = reqJSON(h2, http.MethodPost, "/api/watchdog/action", `{"action":"setTtlDesktopNotify","enabled":false}`)
	_ = reqJSON(h2, http.MethodPost, "/api/watchdog/action", `{"action":"setSafetyDesktopNotify","enabled":false}`)
	h3 := makeHandler()
	wd3 := reqJSON(h3, http.MethodGet, "/api/watchdog", "")
	sf3 := reqJSON(h3, http.MethodGet, "/api/safety-audit", "")
	if wd3["desktopNotifyEnabled"] != false || wd3["ttlDesktopNotifyEnabled"] != false || sf3["desktopNotifyEnabled"] != false {
		t.Fatalf("after toggling TTL & safety off: wd=%v sf=%v", wd3, sf3)
	}
}
