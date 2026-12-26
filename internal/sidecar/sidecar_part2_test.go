package sidecar

import (
	agydart "agy-dart"
	"agy-dart/internal/config"
	"agy-dart/internal/identity"
	"agy-dart/internal/lease"
	"agy-dart/internal/store"
	"agy-dart/internal/update"
	"agy-dart/internal/watchdog"
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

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

	recKAUnbound := doPost("/api/watchdog/action", `{"action":"setTtlKeepalive","maxCount":4}`)
	if recKAUnbound.Code != http.StatusOK {
		t.Fatalf("setTtlKeepalive unbound: got %d (%s)", recKAUnbound.Code, recKAUnbound.Body.String())
	}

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

	recOff := post(h2, "/api/watchdog/action", `{"action":"setGlobalKeepalive","maxCount":0,"enabled":false}`)
	if recOff.Code != http.StatusOK {
		t.Fatalf("setGlobalKeepalive 0: got %d (%s)", recOff.Code, recOff.Body.String())
	}
	saved, ok, err := store.GetMeta(db.Q, store.KeyKeepaliveGlobalMax())
	if err != nil || !ok || saved != 0 {
		t.Fatalf("expected persisted global max 0, got saved=%d ok=%v err=%v", saved, ok, err)
	}
}

func TestSidecarInterrogateB2Regressions(t *testing.T) {
	const tok = "tok-interrogate-b2"
	ctx := context.Background()
	db := newTestDB(t)
	now := int64(1_700_000_000_000)
	env := config.MapEnv{
		HomeDir: t.TempDir(),
		CwdDir:  t.TempDir(),
		Vars:    map[string]string{"AGY_DART_DISABLE_POPOUT_SPAWN": "1"},
	}
	cfg := config.NewProvider(env)
	desk := &fakeDesktopNotifier{}
	focusCalls := 0
	wd := watchdog.New(watchdog.Deps{
		DB:        db,
		Config:    cfg,
		Host:      &fakeConversations{},
		Notifiers: watchdog.Notifiers{Desktop: desk},
		NowWallMs: func() int64 { return now },
		NowMono:   func() time.Duration { return 10 * time.Second },
		FocusFn: func(_ context.Context, _ watchdog.FocusRequest) error {
			focusCalls++
			return nil
		},
	})
	cid := identity.ConvID("conv-b2-reg")
	if err := db.Update(ctx, func(tx *store.Tx) error {
		return store.SetMeta(tx.Q, store.KeyWatchdogLease(cid), lease.Lease{
			V: 1, ConversationID: cid, Phase: lease.LLMInflight,
			UpdatedTs: now - 200_000, PhaseChangedTs: now - 200_000, LastHeartbeatTs: now - 200_000,
		})
	}); err != nil {
		t.Fatal(err)
	}

	popMgr := NewPopoutManager(env, ModeStandalone, "", tok, nil)
	popMgr.SetBaseURL("http://127.0.0.1:44444")
	t.Cleanup(popMgr.Close)
	svc := NewService(ServiceDeps{DB: db, Watchdog: wd, Config: cfg, Env: env, Popout: popMgr})
	assets := agydart.Dashboard()
	page, err := NewPageRenderer(assets, "1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	h := NewHandler(svc.Routes(), StandaloneFront(tok), assets, page, nil)

	doReq := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Host = "127.0.0.1:8765"
		req.Header.Set("X-Agy-Dart-Token", tok)
		if method == http.MethodPost {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// /ui/../ path traversal must return 404.
	for _, p := range []string{"/ui/../index.html", "/ui/../popout-island-mac.js", "/ui/sub/../../index.html"} {
		rec := doReq(http.MethodGet, p, "")
		if rec.Code != http.StatusNotFound {
			t.Errorf("GET %s: got %d, want 404", p, rec.Code)
		}
	}

	// UTF-8 rune-safe query truncation in /api/search.
	cjk90 := strings.Repeat("中", 90)
	if _, err := db.IndexContent(store.IndexInput{
		SessionID: identity.SessionID("conv-b2-reg"),
		Kind:      "file",
		Label:     "cjk.md",
		Content:   "prefix " + strings.Repeat("中", 300) + " suffix",
	}); err != nil {
		t.Fatal(err)
	}
	recSearch := doReq(http.MethodPost, "/api/search", fmt.Sprintf(`{"query":%q,"conversationId":"conv-b2-reg"}`, cjk90))
	if recSearch.Code != http.StatusOK || !strings.Contains(recSearch.Body.String(), `"returned":1`) {
		t.Fatalf("expected 1 hit for 90 CJK runes, got %d %s", recSearch.Code, recSearch.Body.String())
	}

	// /api/cutoff rejects negative, fractional, and overflow floats.
	for _, body := range []string{`{"cutoffBytes":-1}`, `{"cutoffBytes":1.5}`, `{"cutoffBytes":1e30}`} {
		rec := doReq(http.MethodPost, "/api/cutoff", body)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("cutoff %s: got %d (%s), want 400", body, rec.Code, rec.Body.String())
		}
	}
	if rec := doReq(http.MethodPost, "/api/cutoff", `{"cutoffBytes":1024}`); rec.Code != http.StatusOK {
		t.Errorf("cutoff 1024: got %d (%s), want 200", rec.Code, rec.Body.String())
	}

	// /api/maintenance uiAppearance merges partial fields instead of wiping omitted ones.
	if rec := doReq(http.MethodPost, "/api/maintenance", `{"action":"uiAppearance","theme":"mocha","palette":"sakura","lang":"zh"}`); rec.Code != http.StatusOK {
		t.Fatalf("seed uiAppearance: %d %s", rec.Code, rec.Body.String())
	}
	if rec := doReq(http.MethodPost, "/api/maintenance", `{"action":"uiAppearance","theme":"light"}`); rec.Code != http.StatusOK {
		t.Fatalf("partial uiAppearance: %d %s", rec.Code, rec.Body.String())
	}
	app, ok, err := store.GetMeta(db.Q, store.KeyUIAppearance())
	if err != nil || !ok || app.Theme != "light" || app.Palette != "sakura" || app.Lang != "zh" {
		t.Fatalf("partial uiAppearance wiped fields: ok=%v err=%v app=%+v", ok, err, app)
	}

	// setGlobalKeepalive honors enabled:false even when maxCount is supplied.
	recKAOff := doReq(http.MethodPost, "/api/watchdog/action", `{"action":"setGlobalKeepalive","maxCount":5,"enabled":false}`)
	if recKAOff.Code != http.StatusOK || !strings.Contains(recKAOff.Body.String(), `"globalTtlKeepaliveMaxCount":0`) {
		t.Fatalf("setGlobalKeepalive enabled:false with maxCount:5: got %d %s", recKAOff.Code, recKAOff.Body.String())
	}

	// Watchdog params forwarded for setDesktopNotify, snooze, setConvKeepalive, focus.
	if rec := doReq(http.MethodPost, "/api/watchdog/action", `{"action":"setDesktopNotify","enabled":false}`); rec.Code != http.StatusOK {
		t.Fatalf("setDesktopNotify: %d %s", rec.Code, rec.Body.String())
	}
	wd.Tick(ctx)
	if len(desk.msgs) != 0 {
		t.Fatalf("expected 0 desktop alerts after enabled:false, got %d", len(desk.msgs))
	}
	recSnooze := doReq(http.MethodPost, "/api/watchdog/action", `{"action":"snooze","conversationId":"conv-b2-reg","snoozeSec":60}`)
	var snoozeResp struct {
		SnoozedUntilTs int64 `json:"snoozedUntilTs"`
	}
	if err := json.Unmarshal(recSnooze.Body.Bytes(), &snoozeResp); err != nil || snoozeResp.SnoozedUntilTs != now+60_000 {
		t.Fatalf("snoozeSec=60 not forwarded: got %s err=%v", recSnooze.Body.String(), err)
	}
	if rec := doReq(http.MethodPost, "/api/watchdog/action", `{"action":"setConvKeepalive","conversationId":"conv-b2-reg","enabled":false,"maxCount":7,"intervalSec":120}`); rec.Code != http.StatusOK {
		t.Fatalf("setConvKeepalive: %d %s", rec.Code, rec.Body.String())
	}
	ks, ok, _ := store.GetMeta(db.Q, store.KeyKeepaliveConv(cid))
	if !ok || ks.Enabled == nil || *ks.Enabled || ks.MaxCount == nil || *ks.MaxCount != 7 || ks.IntervalSec == nil || *ks.IntervalSec != 120 {
		t.Fatalf("setConvKeepalive dropped fields: ok=%v ks=%+v", ok, ks)
	}
	if rec := doReq(http.MethodPost, "/api/watchdog/action", `{"action":"focus","conversationId":"conv-b2-reg","skipOSFocus":true}`); rec.Code != http.StatusOK {
		t.Fatalf("focus skipOSFocus: %d %s", rec.Code, rec.Body.String())
	}
	if focusCalls != 0 {
		t.Fatalf("focus skipOSFocus:true still invoked FocusFn %d times", focusCalls)
	}

	// handlePopout forwards hostOnly/showQuota/autoLaunch on open and rejects unknown action before mutating alwaysOnTop.
	recOpen := doReq(http.MethodPost, "/api/popout", `{"action":"open","hostOnly":false,"showQuota":false,"autoLaunch":true}`)
	if recOpen.Code != http.StatusOK {
		t.Fatalf("popout open: %d %s", recOpen.Code, recOpen.Body.String())
	}
	var openSt PopoutStatus
	if err := json.Unmarshal(recOpen.Body.Bytes(), &openSt); err != nil {
		t.Fatal(err)
	}
	if openSt.HostOnly || openSt.ShowQuota || !openSt.AutoLaunch {
		t.Fatalf("popout open dropped flags: %+v", openSt)
	}
	if rec := doReq(http.MethodPost, "/api/popout", `{"action":"bogus","alwaysOnTop":true}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("popout bogus: got %d, want 400", rec.Code)
	}
	if popMgr.Status().AlwaysOnTop {
		t.Fatalf("unknown popout action mutated alwaysOnTop to true")
	}

	// PopoutManager.Close clears baseURL/token in sidecar-app mode so reopen works.
	sidecarPop := NewPopoutManager(env, ModeSidecarApp, "", "", func(token string) http.Handler {
		return NewHandler(svc.Routes(), StandaloneFront(token), assets, page, nil)
	})
	u1, t1, err := sidecarPop.EnsureCompanion()
	if err != nil || u1 == "" || t1 == "" {
		t.Fatalf("EnsureCompanion first: u=%q t=%q err=%v", u1, t1, err)
	}
	sidecarPop.Close()
	u2, t2, err := sidecarPop.EnsureCompanion()
	if err != nil || u2 == "" || t2 == "" {
		t.Fatalf("EnsureCompanion after Close: u=%q t=%q err=%v", u2, t2, err)
	}
	defer sidecarPop.Close()
	resp, err := http.Get(u2 + "/")
	if err != nil {
		t.Fatalf("companion unreachable after Close+reopen: %v", err)
	}
	_ = resp.Body.Close()

	// handleExemptions handles toggleCategory and reset.
	_ = doReq(http.MethodPost, "/api/exemptions", `{"action":"add","ext":".foo"}`)
	recTog := doReq(http.MethodPost, "/api/exemptions", `{"action":"toggleCategory","ext":"images"}`)
	if recTog.Code != http.StatusOK || strings.Contains(recTog.Body.String(), `"images"`) {
		t.Fatalf("toggleCategory images did not disable images: %d %s", recTog.Code, recTog.Body.String())
	}
	recReset := doReq(http.MethodPost, "/api/exemptions", `{"action":"reset"}`)
	if recReset.Code != http.StatusOK || !strings.Contains(recReset.Body.String(), `"exemptions":[]`) || !strings.Contains(recReset.Body.String(), `"images"`) {
		t.Fatalf("exemptions reset failed: %d %s", recReset.Code, recReset.Body.String())
	}

	// handleRemoteNotify honors enabled:false, url fallback, and cooldownSec.
	if rec := doReq(http.MethodPost, "/api/remote-notify", `{"action":"save","channel":"webhook","enabled":false,"url":"https://example.com/hook","cooldownSec":120}`); rec.Code != http.StatusOK {
		t.Fatalf("remote-notify save: %d %s", rec.Code, rec.Body.String())
	}
	rn, ok, _ := store.GetMeta(db.Q, store.KeyRemoteNotifyConfig())
	if !ok || rn.Enabled || rn.Webhook != "https://example.com/hook" || rn.CooldownSec != 120 {
		t.Fatalf("remote-notify save lost fields: ok=%v rn=%+v", ok, rn)
	}
}

func TestIsReservedIslandConvIDReservesGlobal(t *testing.T) {
	for _, reserved := range []string{"", " ", "default", "__unbound__", "all", "app", "lifetime", "global", "GLOBAL", " Global "} {
		if !isReservedIslandConvID(reserved) {
			t.Errorf("isReservedIslandConvID(%q) = false, want true", reserved)
		}
	}
	for _, normal := range []string{"conv-123", "global-1", "my-global"} {
		if isReservedIslandConvID(normal) {
			t.Errorf("isReservedIslandConvID(%q) = true, want false", normal)
		}
	}
}

func TestSetTTLKeepaliveRejectsReservedPseudoIDs(t *testing.T) {
	const tok = "ka-reserved-token"
	h, _, _, _ := newTestSetup(t, ModeStandalone, tok)
	doPost := func(payload string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/watchdog/action", strings.NewReader(payload))
		req.Host = "127.0.0.1:8765"
		req.Header.Set("X-Agy-Dart-Token", tok)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	actions := []string{
		string(watchdog.ActionSetTTLKeepalive),
		string(watchdog.ActionResetTTLKeepalive),
		string(watchdog.ActionResetTTLKeepaliveOverride),
		string(watchdog.ActionSetConvKeepalive),
	}
	for _, action := range actions {
		badIDs := []string{"global", "GLOBAL", " global ", "all", "ALL", " ALL ", "app", "APP", " app ", "lifetime", "LIFETIME", " lifetime ", "../bad"}
		goodIDs := []string{"", "   ", "default", "DEFAULT", " default ", "__unbound__", "__UNBOUND__", " __unbound__ ", "conv-123"}
		if action == string(watchdog.ActionSetConvKeepalive) {
			badIDs = append([]string{"", "   ", "default", "DEFAULT", " default ", "../evil"}, badIDs...)
			goodIDs = []string{"__unbound__", "__UNBOUND__", " __unbound__ ", "conv-123"}
		}
		for _, bad := range badIDs {
			body, err := json.Marshal(map[string]any{"action": action, "conversationId": bad, "enabled": true})
			if err != nil {
				t.Fatal(err)
			}
			rec := doPost(string(body))
			if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "Invalid 'conversationId' value") {
				t.Errorf("%s conversationId=%q: got %d (%s), want 400 Invalid 'conversationId' value", action, bad, rec.Code, rec.Body.String())
			}
		}
		for _, good := range goodIDs {
			body, err := json.Marshal(map[string]any{"action": action, "conversationId": good, "enabled": true})
			if err != nil {
				t.Fatal(err)
			}
			rec := doPost(string(body))
			if rec.Code != http.StatusOK {
				t.Errorf("%s conversationId=%q: got %d (%s), want 200", action, good, rec.Code, rec.Body.String())
			}
		}
	}
}

func TestSetConvKeepaliveWithRealWatchdogReturns400OnEmptyOrDefault(t *testing.T) {
	const tok = "ka-real-wd-token"
	db := newTestDB(t)
	now := int64(1_700_000_000_000)
	env := config.MapEnv{
		HomeDir: t.TempDir(),
		CwdDir:  t.TempDir(),
		Vars:    map[string]string{"AGY_DART_DISABLE_POPOUT_SPAWN": "1"},
	}
	cfg := config.NewProvider(env)
	wd := watchdog.New(watchdog.Deps{
		DB:        db,
		Config:    cfg,
		Host:      &fakeConversations{},
		NowWallMs: func() int64 { return now },
		NowMono:   func() time.Duration { return 10 * time.Second },
	})
	svc := NewService(ServiceDeps{DB: db, Watchdog: wd, Config: cfg, Env: env})
	assets := agydart.Dashboard()
	page, err := NewPageRenderer(assets, "1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	h := NewHandler(svc.Routes(), StandaloneFront(tok), assets, page, nil)

	doPost := func(convID string) *httptest.ResponseRecorder {
		body, err := json.Marshal(map[string]any{
			"action":         string(watchdog.ActionSetConvKeepalive),
			"conversationId": convID,
			"enabled":        true,
		})
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, "/api/watchdog/action", strings.NewReader(string(body)))
		req.Host = "127.0.0.1:8765"
		req.Header.Set("X-Agy-Dart-Token", tok)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	for _, bad := range []string{"", "   ", "default", "DEFAULT", " default ", "global", "all", "app", "lifetime", "../evil"} {
		rec := doPost(bad)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "Invalid 'conversationId' value") {
			t.Errorf("setConvKeepalive real watchdog conversationId=%q: got %d (%s), want 400 Invalid 'conversationId' value", bad, rec.Code, rec.Body.String())
		}
	}
	for _, good := range []string{"__unbound__", "conv-123"} {
		rec := doPost(good)
		if rec.Code != http.StatusOK {
			t.Errorf("setConvKeepalive real watchdog conversationId=%q: got %d (%s), want 200", good, rec.Code, rec.Body.String())
		}
	}
}
