package islandwin

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// fullSnapshotJSON is snapshot 1 of TestStateMachineAndSse
// (the C++ island's unit_tests.cpp:360-365).
const fullSnapshotJSON = `{"ok":true,"status":{"alwaysOnTop":false,"prefsSeq":5,"focusSeq":1,"showQuota":false,"hostOnly":true,"palette":"kairos","theme":"mocha","lang":"en"},` +
	`"activeConversationId":"c1","activeConversationTitle":"Fix\r\nBug","activePhase":"LLM_INFLIGHT","isBusy":true,` +
	`"hasUsage":true,"contextTokens":120000,"windowTokens":200000,"contextPct":60,"watermark":"warn","ttlRemainingSec":180,"ttlMaxSec":300,` +
	`"keepalive":{"enabled":true,"usedCount":1,"maxCount":5},` +
	`"quota":{"available":true,"fetchedAt":1699999900000,"gemini":{"fiveHour":{"remainingPct":80,"resetAtMs":1700000000000,"level":"ok"},"weekly":{"remainingPct":40,"resetAtMs":1700090000000,"level":"warn"}}}}`

const testNowMs int64 = 1700000000000

func mustJSONObject(t testing.TB, raw string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		t.Fatalf("decode %q: %v", raw, err)
	}
	return m
}

func newTestState(cfg IslandConfig, nowMs int64) *IslandState {
	st := NewIslandState()
	st.InitFromConfig(cfg, nowMs)
	return st
}

func TestStateMachineAndSse(t *testing.T) {
	cfg := defaultConfig()
	st := newTestState(cfg, testNowMs)
	st.HasGaugeRendered = true

	oc1 := st.ApplySnapshotJSON(fullSnapshotJSON, testNowMs)
	if !oc1.Applied {
		t.Fatal("snapshot 1 not applied")
	}
	if !oc1.TopmostChanged || st.Topmost {
		t.Errorf("alwaysOnTop=false: changed=%v topmost=%v", oc1.TopmostChanged, st.Topmost)
	}
	if !oc1.ShowQuotaChanged || st.ShowQuota {
		t.Errorf("first prefsSeq syncs untouched showQuota: changed=%v showQuota=%v", oc1.ShowQuotaChanged, st.ShowQuota)
	}
	if oc1.ThemeChanged || st.ThemeKey != "macaron:light" || st.Lang != "zh" {
		t.Errorf("first prefsSeq must not overwrite initial palette/lang: changed=%v theme=%q lang=%q", oc1.ThemeChanged, st.ThemeKey, st.Lang)
	}
	if oc1.FocusRequested {
		t.Error("first focusSeq must not request focus")
	}
	if oc1.NudgeImpulse <= 200.0 {
		t.Errorf("ok -> warn while collapsed: nudge=%v, want > 200", oc1.NudgeImpulse)
	}
	if got := st.SanitizedConvTitle(); got != "Fix Bug" {
		t.Errorf("SanitizedConvTitle = %q, want %q", got, "Fix Bug")
	}
	if !st.QuotaAvailable || st.Quota5hPct != 80 || st.QuotaWkPct != 40 || st.QuotaWkLevel != "warn" {
		t.Errorf("quota: available=%v 5h=%d wk=%d wkLevel=%q", st.QuotaAvailable, st.Quota5hPct, st.QuotaWkPct, st.QuotaWkLevel)
	}
	if st.ActiveConvID != "c1" || !st.IsBusy || st.KeepaliveMax != 5 || st.ContextPct != 60 || st.TTLRem != 180 {
		t.Errorf("snapshot fields: conv=%q busy=%v keepMax=%d pct=%d ttl=%d", st.ActiveConvID, st.IsBusy, st.KeepaliveMax, st.ContextPct, st.TTLRem)
	}

	snap2 := `{"ok":true,"status":{"prefsSeq":6,"focusSeq":2,"palette":"kairos","theme":"mocha","lang":"en"},` +
		`"hasUsage":true,"contextTokens":160000,"windowTokens":200000,"contextPct":80,"watermark":"critical","ttlRemainingSec":100,"ttlMaxSec":300}`
	oc2 := st.ApplySnapshotJSON(snap2, testNowMs+1000)
	if !oc2.Applied || !oc2.ThemeChanged || !oc2.LangChanged || !oc2.FocusRequested {
		t.Errorf("newer prefsSeq/focusSeq: %+v", oc2)
	}
	if st.ThemeKey != "kairos:mocha" || st.Lang != "en" {
		t.Errorf("theme=%q lang=%q, want kairos:mocha en", st.ThemeKey, st.Lang)
	}
	if st.ActiveConvID != "c1" || st.ActiveConvTitle != "Fix\r\nBug" {
		t.Errorf("snapshot without activeConversationId must keep conv: %q %q", st.ActiveConvID, st.ActiveConvTitle)
	}
	if !st.QuotaAvailable || st.Quota5hPct != 80 {
		t.Error("snapshot without quota key must keep quota")
	}
	if !st.IsBusy {
		t.Error("without isBusy, busy is derived from the kept activePhase LLM_INFLIGHT")
	}

	ocStale := st.ApplySnapshotJSON(`{"ok":true,"status":{"prefsSeq":4,"focusSeq":2,"palette":"candy","theme":"light","lang":"zh"}}`, testNowMs+1500)
	if ocStale.ThemeChanged || ocStale.LangChanged || ocStale.FocusRequested || st.ThemeKey != "kairos:mocha" || st.Lang != "en" {
		t.Errorf("stale prefsSeq / same focusSeq must be ignored: %+v theme=%q lang=%q", ocStale, st.ThemeKey, st.Lang)
	}

	st.Expanded = true
	ocKeep := st.ApplySnapshotJSON(`{"ok":true,"keepalive":{"enabled":true,"usedCount":3,"maxCount":99}}`, testNowMs+2000)
	if ocKeep.NudgeImpulse != 140.0 || st.KeepaliveMax != 20 {
		t.Errorf("keepalive used 1 -> 3 while expanded: nudge=%v keepMax=%d", ocKeep.NudgeImpulse, st.KeepaliveMax)
	}
	st.HostHidden = true
	ocHidden := st.ApplySnapshotJSON(`{"ok":true,"keepalive":{"usedCount":9}}`, testNowMs+2100)
	if ocHidden.NudgeImpulse != 0 {
		t.Errorf("hidden host must not nudge: %v", ocHidden.NudgeImpulse)
	}
	st.HostHidden = false
	st.Expanded = false

	if st.ApplySnapshotJSON(`{"ok":false,"hasUsage":true}`, testNowMs).Applied ||
		st.ApplySnapshotJSON("  \r\n", testNowMs).Applied ||
		st.ApplySnapshotJSON("null", testNowMs).Applied ||
		st.ApplySnapshotJSON(`[{"ok":true}]`, testNowMs).Applied ||
		st.ApplySnapshotJSON(`{"ok":true`, testNowMs).Applied ||
		st.ApplySnapshotJSON(`{"ok":"true"}`, testNowMs).Applied {
		t.Error("non-{ok:true} snapshots must not apply")
	}
	if !st.ApplySnapshotJSON("\xEF\xBB\xBF{\"ok\":true}", testNowMs).Applied {
		t.Error("UTF-8 BOM must be skipped like the native parser")
	}
	deep := `{"ok":true,"x":` + strings.Repeat("[", 31) + strings.Repeat("]", 31) + `}`
	if !st.ApplySnapshotJSON(deep, testNowMs).Applied {
		t.Error("32 nested containers must parse")
	}
	tooDeep := `{"ok":true,"x":` + strings.Repeat("[", 32) + strings.Repeat("]", 32) + `}`
	if st.ApplySnapshotJSON(tooDeep, testNowMs).Applied {
		t.Error("33 nested containers must be rejected")
	}
	if st.ApplySnapshotJSON(`{"ok":true,"x":"`+strings.Repeat("a", maxSnapshotJSONBytes)+`"}`, testNowMs).Applied {
		t.Error("snapshots over 1 MiB must be rejected")
	}

	// Quota reset crossing (once per 3 minutes) and quota:null reset.
	st.ApplySnapshotJSON(fullSnapshotJSON, testNowMs)
	st.ShowQuota = true
	if !st.CheckQuotaResetCrossed(testNowMs) {
		t.Error("5h reset passed since fetch: want crossed")
	}
	if st.CheckQuotaResetCrossed(testNowMs + 179999) {
		t.Error("crossing must be throttled for 180 s")
	}
	if !st.CheckQuotaResetCrossed(testNowMs + 180000) {
		t.Error("crossing must fire again after 180 s")
	}
	st.QuotaRefreshing = true
	if st.CheckQuotaResetCrossed(testNowMs + 400000) {
		t.Error("refreshing quota must not trigger")
	}
	st.ApplySnapshotJSON(`{"ok":true,"quota":null}`, testNowMs)
	if st.QuotaAvailable || st.Quota5hPct != -1 || st.QuotaWkPct != -1 || st.QuotaRefreshing || st.ShouldShowQuotaRow() {
		t.Errorf("quota:null must reset quota: %+v", st)
	}
	st.ApplySnapshotJSON(`{"ok":true,"quota":{"available":true,"refreshing":true,"gemini":{"fiveHour":{"remainingPct":120.6,"level":"CRITICAL "},"weekly":{"disabled":true,"remainingPct":5}}}}`, testNowMs)
	if st.Quota5hPct != 100 || st.Quota5hLevel != "critical" || st.QuotaWkPct != -1 || !st.QuotaRefreshing {
		t.Errorf("quota buckets: 5h=%d %q wk=%d refreshing=%v", st.Quota5hPct, st.Quota5hLevel, st.QuotaWkPct, st.QuotaRefreshing)
	}
	st.ApplySnapshotJSON(`{"ok":true,"quota":{"available":false,"refreshing":true}}`, testNowMs)
	if st.QuotaAvailable || !st.QuotaRefreshing || st.Quota5hPct != -1 {
		t.Errorf("unavailable quota keeps refreshing flag only: available=%v refreshing=%v", st.QuotaAvailable, st.QuotaRefreshing)
	}

	// Single-flight bool persist queue.
	var pq SingleFlightBoolPersist
	if v, ok := pq.RequestPersist(false); !ok || v {
		t.Errorf("first request = (%v,%v), want (false,true)", v, ok)
	}
	if _, ok := pq.RequestPersist(true); ok {
		t.Error("request while in flight must queue")
	}
	if _, ok := pq.RequestPersist(false); ok {
		t.Error("second queued request must coalesce")
	}
	if v, ok := pq.CompleteAndNext(); !ok || v {
		t.Errorf("next = (%v,%v), want latest (false,true)", v, ok)
	}
	if _, ok := pq.CompleteAndNext(); ok || pq.HasPendingOrInFlight() {
		t.Error("queue must drain")
	}

	// A locally touched or in-flight preference is not overwritten by the first prefsSeq.
	st2 := newTestState(cfg, testNowMs)
	st2.ShowQuotaPersist.RequestPersist(false)
	st2.ShowQuota = false
	st2.HostOnlyPersist.LocalTouched = true
	oc := st2.ApplySnapshotJSON(`{"ok":true,"status":{"prefsSeq":1,"showQuota":true,"hostOnly":false,"autoLaunch":true}}`, testNowMs)
	if oc.ShowQuotaChanged || st2.ShowQuota || oc.HostOnlyChanged || !st2.HostOnly || !oc.AutoLaunchChanged || !st2.AutoLaunch {
		t.Errorf("first prefsSeq with local edits: %+v showQuota=%v hostOnly=%v autoLaunch=%v", oc, st2.ShowQuota, st2.HostOnly, st2.AutoLaunch)
	}
	st2.ShowQuotaPersist.CompleteAndNext()
	oc = st2.ApplySnapshotJSON(`{"ok":true,"status":{"prefsSeq":2,"showQuota":true,"hostOnly":false}}`, testNowMs)
	if !oc.ShowQuotaChanged || !st2.ShowQuota || !oc.HostOnlyChanged || st2.HostOnly {
		t.Errorf("newer prefsSeq syncs settled prefs: %+v", oc)
	}

	// Locked conversation keeps its id and only accepts its own title.
	st2.ApplySnapshotJSON(`{"ok":true,"activeConversationId":"conv-L","activeConversationTitle":"Locked One"}`, testNowMs)
	st2.AutoFollow = false
	st2.LockedConvID = "conv-L"
	oc = st2.ApplySnapshotJSON(`{"ok":true,"activeConversationId":"conv-X","activeConversationTitle":"Other"}`, testNowMs)
	if oc.TargetConvChanged || oc.TitleChanged || st2.ResolveTargetConvID() != "conv-L" || st2.ActiveConvTitle != "Locked One" {
		t.Errorf("locked: %+v target=%q title=%q", oc, st2.ResolveTargetConvID(), st2.ActiveConvTitle)
	}
	if got := st2.FormatSubtitleText(); got != "锁定：Locked One" {
		t.Errorf("FormatSubtitleText = %q", got)
	}
	st2.ApplySnapshotJSON(`{"ok":true,"activeConversationId":"conv-L","activeConversationTitle":"  Renamed  "}`, testNowMs)
	if st2.ActiveConvTitle != "Renamed" {
		t.Errorf("own title must apply trimmed: %q", st2.ActiveConvTitle)
	}
	st2.AutoFollow = true
	st2.ApplySnapshotJSON(`{"ok":true,"activeConversationId":"bad/id"}`, testNowMs)
	if st2.ActiveConvID != "" || st2.ActiveConvTitle != "" {
		t.Errorf("invalid id clears target and title: %q %q", st2.ActiveConvID, st2.ActiveConvTitle)
	}
	st2.ApplySnapshotJSON(`{"ok":true,"activeConversationId":"abcdefghijk"}`, testNowMs)
	if got := st2.FormatConvTipLabel(); got != "abcdefgh" {
		t.Errorf("FormatConvTipLabel = %q, want first 8 chars", got)
	}

	// isBusy explicit bool wins, otherwise derived from activePhase.
	st2.ApplySnapshotJSON(`{"ok":true,"activePhase":"TOOL_RUNNING"}`, testNowMs)
	if !st2.IsBusy {
		t.Error("TOOL_RUNNING must derive busy")
	}
	st2.ApplySnapshotJSON(`{"ok":true,"activePhase":"THINKING","isBusy":false}`, testNowMs)
	if st2.IsBusy || st2.ActivePhase != "THINKING" {
		t.Error("explicit isBusy=false must win")
	}
	st2.ApplySnapshotJSON(`{"ok":true,"activePhase":"","isBusy":"yes"}`, testNowMs)
	if !st2.IsBusy || st2.ActivePhase != "THINKING" {
		t.Error("empty activePhase keeps phase; non-bool isBusy derives from phase")
	}

	// SSE parser & dedupe (unit_tests.cpp:398-415).
	var sse SseParser
	if evs := sse.FeedBytes([]byte(": keepalive\r\ndata: {\"ok\":true")); len(evs) != 0 {
		t.Fatalf("incomplete SSE chunk emitted %d events", len(evs))
	}
	evs := sse.FeedBytes([]byte("}\r\n\r\ndata: line1\ndata: line2\n\n"))
	if len(evs) != 2 || evs[0] != `{"ok":true}` || evs[1] != "line1\nline2" {
		t.Fatalf("SSE parsed events = %#v", evs)
	}

	var dedupe SnapshotDeduplicator
	if !dedupe.ShouldDispatch(`{"a":1}`, false) {
		t.Error("first dispatch should pass")
	}
	if dedupe.ShouldDispatch(`{"a":1}`, false) {
		t.Error("duplicate dispatch should be suppressed")
	}
	if !dedupe.ShouldDispatch(`{"a":1}`, true) {
		t.Error("force=true should bypass dedupe")
	}
	if !dedupe.ShouldDispatch(`{"a":2}`, false) {
		t.Error("changed payload should pass")
	}
	dedupe.Reset()
	if !dedupe.ShouldDispatch(`{"a":2}`, false) {
		t.Error("dispatch after Reset should pass")
	}

	testComputeLiveTTL(t)
	testApplyDemoSeed(t)
	testPickConversationFromWatchdog(t)
	testBuildLegacyMergedSnapshot(t)
}

func testComputeLiveTTL(t *testing.T) {
	st := NewIslandState()
	st.TTLRem = 100
	st.TTLSyncedAtMs = testNowMs
	if got := st.ComputeLiveTTL(testNowMs + 30999); got != 70 {
		t.Errorf("ComputeLiveTTL(+30.999s) = %d, want 70", got)
	}
	if got := st.ComputeLiveTTL(testNowMs + 500000); got != 0 {
		t.Errorf("ComputeLiveTTL past expiry = %d, want 0", got)
	}
	if got := st.ComputeLiveTTL(testNowMs - 5000); got != 100 {
		t.Errorf("ComputeLiveTTL before sync = %d, want 100", got)
	}
	st.IsDemoMode = true
	if got := st.ComputeLiveTTL(testNowMs + 30000); got != 100 {
		t.Errorf("demo TTL must stay frozen, got %d", got)
	}
	st.IsDemoMode = false
	st.TTLRem = -1
	if got := st.ComputeLiveTTL(testNowMs + 30000); got != -1 {
		t.Errorf("unknown TTL = %d, want -1", got)
	}
}

func testApplyDemoSeed(t *testing.T) {
	cfg := defaultConfig()
	cfg.IsDemoMode = true
	cfg.InitPalette = "nope"
	cfg.InitLang = "fr"
	cfg.InitConvID = " conv-demo "
	st := newTestState(cfg, testNowMs)
	if st.ThemeKey != "macaron:light" || st.Lang != "zh" || st.ActiveConvID != "conv-demo" {
		t.Errorf("InitFromConfig fallbacks: theme=%q lang=%q conv=%q", st.ThemeKey, st.Lang, st.ActiveConvID)
	}
	if !st.HasUsage || st.ContextTokens != 86400 || st.ContextPct != 43 || !st.IsBusy || st.ActivePhase != "LLM_INFLIGHT" ||
		st.TTLRem != 222 || st.KeepaliveMax != 3 || st.Quota5hPct != 94 || st.QuotaWkPct != 52 {
		t.Errorf("demo seed: %+v", st)
	}
	if st.Quota5hResetAtMs != testNowMs+(3*3600+6*60)*1000 || st.QuotaWkResetAtMs != testNowMs+(2*86400+19*3600)*1000 {
		t.Errorf("demo reset times: %d %d", st.Quota5hResetAtMs, st.QuotaWkResetAtMs)
	}
	if !st.ShouldShowQuotaRow() || st.CheckQuotaResetCrossed(st.Quota5hResetAtMs+1) {
		t.Error("demo shows quota row but never triggers a quota refresh")
	}
}

func testPickConversationFromWatchdog(t *testing.T) {
	st := NewIslandState()
	st.ActiveConvID = "conv-old"
	wd := mustJSONObject(t, `{
		"lastHostFocused":{"conversationId":"conv-focus","ts":100,"title":"Focused"},
		"sessions":[
			{"conversationId":"conv-sub","isSubagent":true,"lastUserTurnTs":999},
			{"conversationId":"conv-cli","isCliSession":true,"lastUserTurnTs":999},
			{"conversationId":"conv-stale","subphase":"stale_cleanup","lastUserTurnTs":999},
			{"conversationId":"conv-synth","lastTurnSynthetic":true,"startedTs":900},
			{"conversationId":"conv-new","lastUserTurnTs":0,"startedTs":500,"workspaceLabel":"ws-new","phase":"TOOL_RUNNING"},
			{"conversationId":"conv-mid","lastActivityTs":300,"convTitle":"Mid"}
		]}`)
	pick := st.PickConversationFromWatchdog(wd, nil)
	if pick.BestID != "conv-new" || pick.BestTitle != "ws-new" || pick.ActivePhase != "TOOL_RUNNING" {
		t.Errorf("newest real user turn wins: %+v", pick)
	}

	status := mustJSONObject(t, `{"lastHostFocused":{"conversationId":"conv-focus","ts":100,"title":"Focused"}}`)
	wd2 := mustJSONObject(t, `{"sessions":[{"conversationId":"conv-focus","phase":"THINKING"},{"conversationId":"conv-older","lastUserTurnTs":50}]}`)
	pick = st.PickConversationFromWatchdog(wd2, status)
	if pick.BestID != "conv-focus" || pick.BestTitle != "Focused" || pick.ActivePhase != "THINKING" {
		t.Errorf("host focus from status fallback wins: %+v", pick)
	}

	st.AutoFollow = false
	st.LockedConvID = "conv-lock"
	wd3 := mustJSONObject(t, `{"sessions":[{"conversationId":"conv-new","lastUserTurnTs":500},{"conversationId":"conv-lock","phase":"LLM_INFLIGHT","convTitle":"Locked"}]}`)
	pick = st.PickConversationFromWatchdog(wd3, nil)
	if pick.BestID != "conv-lock" || pick.BestTitle != "Locked" || pick.ActivePhase != "LLM_INFLIGHT" {
		t.Errorf("locked target ignores newer sessions: %+v", pick)
	}

	pick = NewIslandState().PickConversationFromWatchdog(nil, nil)
	if pick.BestID != "" || pick.BestTitle != "" || pick.ActivePhase != "IDLE" {
		t.Errorf("no watchdog: %+v", pick)
	}
}

func testBuildLegacyMergedSnapshot(t *testing.T) {
	st := NewIslandState()
	status := mustJSONObject(t, `{"alwaysOnTop":true,"prefsSeq":3}`)
	kv := mustJSONObject(t, `{"modelProfile":{"windowTokens":100000},"transcriptFound":true,"turnsWithUsage":2,
		"currentContextTokens":33333,"watermark":"WARN","cacheTtlSec":20,"ttlRemainingSec":12.9,
		"ttlKeepalive":{"enabled":true,"usedCount":2,"maxCount":4}}`)
	pick := WatchdogPickResult{BestID: "conv-1", BestTitle: "One", ActivePhase: "THINKING"}
	merged := st.BuildLegacyMergedSnapshot(status, pick, kv)

	want := map[string]any{
		"ok": true, "autoFollow": true, "activeConversationId": "conv-1", "activeConversationTitle": "One",
		"activePhase": "THINKING", "isBusy": true, "hasUsage": true, "contextTokens": 33333, "windowTokens": 100000,
		"contextPct": 33, "watermark": "warn", "ttlRemainingSec": 12, "ttlMaxSec": 30,
	}
	for k, v := range want {
		if merged[k] != v {
			t.Errorf("merged[%q] = %#v, want %#v", k, merged[k], v)
		}
	}
	ka, _ := merged["keepalive"].(map[string]any)
	if ka["enabled"] != true || ka["usedCount"] != 2 || ka["maxCount"] != 4 {
		t.Errorf("keepalive = %#v", ka)
	}
	if _, ok := merged["status"].(map[string]any); !ok {
		t.Error("status must be carried over")
	}

	raw, err := json.Marshal(merged)
	if err != nil {
		t.Fatal(err)
	}
	st.HasGaugeRendered = true
	oc := st.ApplySnapshotJSON(string(raw), testNowMs)
	if !oc.Applied || st.ActiveConvID != "conv-1" || st.ContextPct != 33 || st.Watermark != "warn" || st.TTLMax != 30 || st.KeepaliveMax != 4 {
		t.Errorf("merged snapshot round trip: %+v state=%+v", oc, st)
	}

	empty := NewIslandState().BuildLegacyMergedSnapshot(nil, WatchdogPickResult{ActivePhase: "IDLE"}, nil)
	if _, ok := empty["status"]; ok {
		t.Error("nil status must be omitted")
	}
	if empty["hasUsage"] != false || empty["contextPct"] != 0 || empty["ttlRemainingSec"] != -1 ||
		empty["ttlMaxSec"] != 300 || empty["windowTokens"] != 200000 || empty["isBusy"] != false {
		t.Errorf("empty merge: %#v", empty)
	}
	if ka, _ := empty["keepalive"].(map[string]any); ka["enabled"] != false || ka["usedCount"] != 0 || ka["maxCount"] != 1 {
		t.Errorf("empty keepalive: %#v", ka)
	}
}

func TestCopyControllerAndTooltips(t *testing.T) {
	// 1. Target conversation id validation and authoritative empty clear.
	for _, id := range []string{"conv-alpha-1", "a.b_c-1", "  conv-trim  "} {
		if !IsValidTargetConvID(id) {
			t.Errorf("IsValidTargetConvID(%q) = false", id)
		}
	}
	for _, id := range []string{"", "default", "DEFAULT", "app", "all", "global", "GLOBAL", "lifetime", "session", "__unbound__",
		"null", "undefined", "bad..id", "bad/id", "bad space", strings.Repeat("a", 161)} {
		if IsValidTargetConvID(id) {
			t.Errorf("IsValidTargetConvID(%q) = true", id)
		}
	}

	cfg := defaultConfig()
	cfg.InitLang = "zh"
	st := newTestState(cfg, testNowMs)

	ocA := st.ApplySnapshotJSON(`{"ok":true,"activeConversationId":"conv-A","activeConversationTitle":"Alpha Long Conversation Title"}`, testNowMs)
	if !ocA.Applied || !ocA.TargetConvChanged || st.ResolveTargetConvID() != "conv-A" {
		t.Fatalf("bind conv-A: %+v target=%q", ocA, st.ResolveTargetConvID())
	}
	ocLegacy := st.ApplySnapshotJSON(`{"ok":true,"hasUsage":true,"contextTokens":5000,"windowTokens":200000,"contextPct":3}`, testNowMs+100)
	if !ocLegacy.Applied || ocLegacy.TargetConvChanged || st.ResolveTargetConvID() != "conv-A" {
		t.Errorf("legacy snapshot without activeConversationId keeps conv-A: %+v", ocLegacy)
	}
	ocClear := st.ApplySnapshotJSON(`{"ok":true,"activeConversationId":"","activeConversationTitle":""}`, testNowMs+200)
	if !ocClear.Applied || !ocClear.TargetConvChanged || st.ResolveTargetConvID() != "" || st.ActiveConvTitle != "" {
		t.Errorf("authoritative empty id clears target: %+v title=%q", ocClear, st.ActiveConvTitle)
	}
	st.ApplySnapshotJSON(`{"ok":true,"activeConversationId":"conv-A","activeConversationTitle":"Alpha"}`, testNowMs+300)

	ctrl := NewCopyActionController()
	if ctrl.TargetEpoch() != 1 || ctrl.IsPending() || ctrl.ActiveOpSeq() != 0 || ctrl.PendingBtn() != FlashButtonNone {
		t.Fatal("new controller must be idle at epoch 1")
	}
	clipBuf := "PRESERVED_INIT"
	clipBusy := false
	writeClip := func(text string) bool {
		if clipBusy {
			return false
		}
		clipBuf = text
		return true
	}
	zh := func(key string) string { return GetUIText(key, true) }

	// 2. CopyPrompt request shape, busy feedback and coalescing.
	e1 := ctrl.Trigger(FlashButtonCopyPrompt, st, true, writeClip)
	if !e1.StartRequest || !e1.IsBusyFlash || !e1.StopCollapseTimer || !e1.StartDeadlineTimer {
		t.Errorf("prompt trigger effect: %+v", e1)
	}
	if e1.DeadlineMs != 12000 || e1.Request.TimeoutMs != 12000 || e1.Request.Route != "/api/handoff" || e1.FlashText != zh("copyBusy") {
		t.Errorf("prompt trigger timing/text: %+v", e1)
	}
	p := e1.Request.Payload
	if p["mode"] != "agent" || p["includeHandoffPrompt"] != true || p["conversationId"] != "conv-A" ||
		p["conversationConfirmed"] != true || p["scope"] != "conversation" {
		t.Errorf("prompt payload: %#v", p)
	}
	if !ctrl.IsPending() || ctrl.PendingBtn() != FlashButtonCopyPrompt {
		t.Error("prompt must be pending")
	}
	eDup := ctrl.Trigger(FlashButtonCopyPrompt, st, true, writeClip)
	if eDup.StartRequest || eDup.HasFlash || ctrl.ActiveOpSeq() != e1.Request.OpSeq {
		t.Errorf("duplicate click must coalesce: %+v", eDup)
	}

	srvResp := mustJSONObject(t, `{"ok":true,"scope":"conversation","mode":"agent","confirmedConversation":true,"conversationId":"conv-A",`+
		`"anchors":{"confirmed":true,"conversationId":"conv-A"},"handoffPrompt":{"zh":"宝宝，交接单A","en":"Sweetie, brief A"}}`)
	e1Done := ctrl.OnHTTPResponse(e1.Request.OpSeq, srvResp, st, writeClip)
	if ctrl.IsPending() || !e1Done.StopDeadlineTimer || e1Done.IsBusyFlash || !e1Done.ScheduleCollapseCheck || e1Done.FocusHoldMs != FeedbackHoldMs {
		t.Errorf("prompt done effect: %+v", e1Done)
	}
	if e1Done.FlashText != zh("copied") || clipBuf != "宝宝，交接单A" {
		t.Errorf("prompt done: flash=%q clip=%q", e1Done.FlashText, clipBuf)
	}

	// 3. CopyBrief copies markdown; empty markdown preserves the clipboard.
	eBrief := ctrl.Trigger(FlashButtonCopyBrief, st, true, writeClip)
	if !eBrief.StartRequest || eBrief.Request.Payload["mode"] != "full" {
		t.Errorf("brief payload: %#v", eBrief.Request.Payload)
	}
	if _, has := eBrief.Request.Payload["includeHandoffPrompt"]; has {
		t.Error("brief must not request handoffPrompt")
	}
	briefResp := mustJSONObject(t, `{"ok":true,"scope":"conversation","conversationId":"conv-A","markdown":"# Full Brief A"}`)
	eBriefDone := ctrl.OnHTTPResponse(eBrief.Request.OpSeq, briefResp, st, writeClip)
	if eBriefDone.FlashText != zh("copied") || clipBuf != "# Full Brief A" {
		t.Errorf("brief done: flash=%q clip=%q", eBriefDone.FlashText, clipBuf)
	}

	clipBuf = "KEEP_EMPTY_BRIEF"
	eBriefEmpty := ctrl.Trigger(FlashButtonCopyBrief, st, true, writeClip)
	briefEmptyResp := mustJSONObject(t, `{"ok":true,"scope":"conversation","conversationId":"conv-A","markdown":""}`)
	eBriefEmptyDone := ctrl.OnHTTPResponse(eBriefEmpty.Request.OpSeq, briefEmptyResp, st, writeClip)
	if eBriefEmptyDone.FlashText != zh("copyErr") || clipBuf != "KEEP_EMPTY_BRIEF" {
		t.Errorf("empty brief: flash=%q clip=%q", eBriefEmptyDone.FlashText, clipBuf)
	}
	for _, bad := range []string{
		`{"ok":false,"scope":"conversation","conversationId":"conv-A","markdown":"x"}`,
		`{"ok":true,"scope":"workspace","conversationId":"conv-A","markdown":"x"}`,
		`{"ok":true,"scope":"conversation","conversationId":"conv-Z","markdown":"x"}`,
	} {
		e := ctrl.Trigger(FlashButtonCopyBrief, st, true, writeClip)
		if done := ctrl.OnHTTPResponse(e.Request.OpSeq, mustJSONObject(t, bad), st, writeClip); done.FlashText != zh("copyErr") || clipBuf != "KEEP_EMPTY_BRIEF" {
			t.Errorf("brief %s: flash=%q clip=%q", bad, done.FlashText, clipBuf)
		}
	}

	// 4. Legacy server (no handoffPrompt) formats anchors -> copiedCompat;
	// an empty handoffPrompt is authoritative -> copyErr, clipboard kept.
	eLeg := ctrl.Trigger(FlashButtonCopyPrompt, st, true, writeClip)
	legResp := mustJSONObject(t, `{"ok":true,"scope":"conversation","mode":"agent","confirmedConversation":true,"conversationId":"conv-A",`+
		`"anchors":{"confirmed":true,"conversationId":"conv-A","gitHeadStatus":"unknown","gitDirtyEntries":null}}`)
	eLegDone := ctrl.OnHTTPResponse(eLeg.Request.OpSeq, legResp, st, writeClip)
	if eLegDone.FlashText != zh("copiedCompat") {
		t.Errorf("legacy prompt flash = %q", eLegDone.FlashText)
	}
	if !strings.Contains(clipBuf, "HEAD 未知；") || !strings.Contains(clipBuf, "：未知") {
		t.Errorf("legacy prompt must report unknown HEAD and dirty entries:\n%s", clipBuf)
	}
	clipBuf = "KEEP_EMPTY_PROMPT"
	eEmptyHP := ctrl.Trigger(FlashButtonCopyPrompt, st, true, writeClip)
	emptyHP := mustJSONObject(t, `{"ok":true,"scope":"conversation","confirmedConversation":true,"conversationId":"conv-A",`+
		`"anchors":{"confirmed":true},"handoffPrompt":{"zh":"  ","en":""},"markdown":"# fallback must not be used"}`)
	if done := ctrl.OnHTTPResponse(eEmptyHP.Request.OpSeq, emptyHP, st, writeClip); done.FlashText != zh("copyErr") || clipBuf != "KEEP_EMPTY_PROMPT" {
		t.Errorf("empty handoffPrompt: flash=%q clip=%q", done.FlashText, clipBuf)
	}
	eUnconf := ctrl.Trigger(FlashButtonCopyPrompt, st, true, writeClip)
	unconf := mustJSONObject(t, `{"ok":true,"scope":"conversation","confirmedConversation":false,"conversationId":"conv-A","anchors":{"confirmed":true}}`)
	if done := ctrl.OnHTTPResponse(eUnconf.Request.OpSeq, unconf, st, writeClip); done.FlashText != zh("copyFail") || clipBuf != "KEEP_EMPTY_PROMPT" {
		t.Errorf("unconfirmed prompt: flash=%q clip=%q", done.FlashText, clipBuf)
	}
	eUnconfBrief := ctrl.Trigger(FlashButtonCopyBrief, st, true, writeClip)
	unconfBrief := mustJSONObject(t, `{"ok":true,"scope":"conversation","confirmedConversation":false,"conversationId":"conv-A","markdown":"# Secret Brief"}`)
	if done := ctrl.OnHTTPResponse(eUnconfBrief.Request.OpSeq, unconfBrief, st, writeClip); done.FlashText != zh("copyFail") || clipBuf != "KEEP_EMPTY_PROMPT" {
		t.Errorf("unconfirmed brief: flash=%q clip=%q", done.FlashText, clipBuf)
	}
	eUnconfCompact := ctrl.Trigger(FlashButtonCopyCompact, st, true, writeClip)
	unconfCompact := mustJSONObject(t, `{"ok":true,"scope":"conversation","confirmedConversation":false,"conversationId":"conv-A","compactCommand":{"zh":"/compact secret","en":"/compact secret"}}`)
	if done := ctrl.OnHTTPResponse(eUnconfCompact.Request.OpSeq, unconfCompact, st, writeClip); done.FlashText != zh("copyFail") || clipBuf != "KEEP_EMPTY_PROMPT" {
		t.Errorf("unconfirmed compact: flash=%q clip=%q", done.FlashText, clipBuf)
	}
	eNil := ctrl.Trigger(FlashButtonCopyPrompt, st, true, writeClip)
	if done := ctrl.OnHTTPResponse(eNil.Request.OpSeq, nil, st, writeClip); done.FlashText != zh("copyErr") || clipBuf != "KEEP_EMPTY_PROMPT" {
		t.Errorf("failed prompt request: flash=%q clip=%q", done.FlashText, clipBuf)
	}

	// 5. Cross-button out-of-order: Prompt -> Brief, Brief wins, late Prompt dropped.
	clipBuf = "BEFORE_RACE"
	eRacePrompt := ctrl.Trigger(FlashButtonCopyPrompt, st, true, writeClip)
	eRaceBrief := ctrl.Trigger(FlashButtonCopyBrief, st, true, writeClip)
	eRaceBriefDone := ctrl.OnHTTPResponse(eRaceBrief.Request.OpSeq, briefResp, st, writeClip)
	if eRaceBriefDone.FlashText != zh("copied") || clipBuf != "# Full Brief A" {
		t.Errorf("race brief: flash=%q clip=%q", eRaceBriefDone.FlashText, clipBuf)
	}
	if late := ctrl.OnHTTPResponse(eRacePrompt.Request.OpSeq, srvResp, st, writeClip); late.HasFlash || clipBuf != "# Full Brief A" {
		t.Errorf("late prompt must be dropped: %+v clip=%q", late, clipBuf)
	}

	// 6. A -> B -> A epoch guard: late A response dropped, clipboard kept.
	clipBuf = "KEEP_ABA"
	eAba := ctrl.Trigger(FlashButtonCopyPrompt, st, true, writeClip)
	st.ApplySnapshotJSON(`{"ok":true,"activeConversationId":"conv-B"}`, testNowMs+400)
	eCtxB := ctrl.OnContextChanged(st)
	if !eCtxB.StopDeadlineTimer || !eCtxB.ClearFlash || ctrl.IsPending() || ctrl.TargetEpoch() < 2 {
		t.Errorf("context change: %+v pending=%v", eCtxB, ctrl.IsPending())
	}
	st.ApplySnapshotJSON(`{"ok":true,"activeConversationId":"conv-A"}`, testNowMs+500)
	ctrl.OnContextChanged(st)
	if late := ctrl.OnHTTPResponse(eAba.Request.OpSeq, srvResp, st, writeClip); late.HasFlash || clipBuf != "KEEP_ABA" {
		t.Errorf("A-B-A late response must be dropped: %+v clip=%q", late, clipBuf)
	}

	// 7. Timeout, late arrival dropped, retry works.
	clipBuf = "KEEP_TIMEOUT"
	eTo := ctrl.Trigger(FlashButtonCopyPrompt, st, true, writeClip)
	eToFire := ctrl.OnDeadlineTimeout(eTo.Request.OpSeq, st, writeClip)
	if ctrl.IsPending() || eToFire.FlashText != zh("copyTimeout") || clipBuf != "KEEP_TIMEOUT" {
		t.Errorf("timeout: %+v clip=%q", eToFire, clipBuf)
	}
	if late := ctrl.OnHTTPResponse(eTo.Request.OpSeq, srvResp, st, writeClip); late.HasFlash || clipBuf != "KEEP_TIMEOUT" {
		t.Errorf("late response after timeout must be dropped: %+v", late)
	}
	eRetry := ctrl.Trigger(FlashButtonCopyPrompt, st, true, writeClip)
	if done := ctrl.OnHTTPResponse(eRetry.Request.OpSeq, srvResp, st, writeClip); done.FlashText != zh("copied") || clipBuf != "宝宝，交接单A" {
		t.Errorf("retry: flash=%q clip=%q", done.FlashText, clipBuf)
	}

	// Compact timeout copies the generic fallback; the late response is dropped.
	clipBuf = "KEEP_COMPACT"
	eCmpTo := ctrl.Trigger(FlashButtonCopyCompact, st, true, writeClip)
	if eCmpTo.Request.Payload["mode"] != "agent" {
		t.Errorf("compact payload: %#v", eCmpTo.Request.Payload)
	}
	eCmpToFire := ctrl.OnDeadlineTimeout(eCmpTo.Request.OpSeq, st, writeClip)
	if eCmpToFire.FlashText != zh("copiedGeneric") || !strings.HasPrefix(clipBuf, "/compact 保留当前任务目标") {
		t.Errorf("compact timeout: flash=%q clip=%q", eCmpToFire.FlashText, clipBuf)
	}
	lateCmp := mustJSONObject(t, `{"ok":true,"scope":"conversation","conversationId":"conv-A","compactCommand":{"zh":"/compact LATE"}}`)
	if late := ctrl.OnHTTPResponse(eCmpTo.Request.OpSeq, lateCmp, st, writeClip); late.HasFlash || strings.Contains(clipBuf, "LATE") {
		t.Errorf("late compact must be dropped: %+v clip=%q", late, clipBuf)
	}

	// Compact success, missing command fallback and wrong conversation error.
	eCmp := ctrl.Trigger(FlashButtonCopyCompact, st, true, writeClip)
	if done := ctrl.OnHTTPResponse(eCmp.Request.OpSeq, lateCmp, st, writeClip); done.FlashText != zh("copied") || clipBuf != "/compact LATE" {
		t.Errorf("compact success: flash=%q clip=%q", done.FlashText, clipBuf)
	}
	eCmpNoCmd := ctrl.Trigger(FlashButtonCopyCompact, st, true, writeClip)
	noCmd := mustJSONObject(t, `{"ok":true,"scope":"conversation","conversationId":"conv-A","compactCommand":{"zh":" ","en":"/compact EN"}}`)
	if done := ctrl.OnHTTPResponse(eCmpNoCmd.Request.OpSeq, noCmd, st, writeClip); done.FlashText != zh("copied") || clipBuf != "/compact EN" {
		t.Errorf("compact en fallback: flash=%q clip=%q", done.FlashText, clipBuf)
	}
	eCmpFail := ctrl.Trigger(FlashButtonCopyCompact, st, true, writeClip)
	if done := ctrl.OnHTTPResponse(eCmpFail.Request.OpSeq, mustJSONObject(t, `{"ok":false}`), st, writeClip); done.FlashText != zh("copiedGeneric") || !strings.HasPrefix(clipBuf, "/compact 保留") {
		t.Errorf("compact failure fallback: flash=%q clip=%q", done.FlashText, clipBuf)
	}
	clipBuf = "KEEP_WRONG_SCOPE"
	eCmpWrong := ctrl.Trigger(FlashButtonCopyCompact, st, true, writeClip)
	wrong := mustJSONObject(t, `{"ok":true,"scope":"conversation","conversationId":"conv-Z","compactCommand":{"zh":"/compact Z"}}`)
	if done := ctrl.OnHTTPResponse(eCmpWrong.Request.OpSeq, wrong, st, writeClip); done.FlashText != zh("copyErr") || clipBuf != "KEEP_WRONG_SCOPE" {
		t.Errorf("compact wrong conversation: flash=%q clip=%q", done.FlashText, clipBuf)
	}

	// Stale compact response after a target switch never triggers the fallback.
	clipBuf = "KEEP_STALE_COMPACT"
	eCmpStale := ctrl.Trigger(FlashButtonCopyCompact, st, true, writeClip)
	st.ApplySnapshotJSON(`{"ok":true,"activeConversationId":"conv-B"}`, testNowMs+600)
	ctrl.OnContextChanged(st)
	if stale := ctrl.OnHTTPResponse(eCmpStale.Request.OpSeq, nil, st, writeClip); stale.HasFlash || clipBuf != "KEEP_STALE_COMPACT" {
		t.Errorf("stale compact: %+v clip=%q", stale, clipBuf)
	}
	if stale := ctrl.OnDeadlineTimeout(eCmpStale.Request.OpSeq, st, writeClip); stale.HasFlash || clipBuf != "KEEP_STALE_COMPACT" {
		t.Errorf("stale compact timeout: %+v clip=%q", stale, clipBuf)
	}

	// 8. A -> unbound: Prompt says No Session, Compact copies the local generic command.
	st.ApplySnapshotJSON(`{"ok":true,"activeConversationId":""}`, testNowMs+700)
	ctrl.OnContextChanged(st)
	clipBuf = "KEEP_UNBOUND"
	eNoSess := ctrl.Trigger(FlashButtonCopyPrompt, st, true, writeClip)
	if eNoSess.StartRequest || eNoSess.FlashText != zh("copyFail") || clipBuf != "KEEP_UNBOUND" {
		t.Errorf("unbound prompt: %+v clip=%q", eNoSess, clipBuf)
	}
	eCmpUnbound := ctrl.Trigger(FlashButtonCopyCompact, st, true, writeClip)
	if eCmpUnbound.StartRequest || eCmpUnbound.FlashText != zh("copiedGeneric") || !strings.HasPrefix(clipBuf, "/compact 保留当前任务目标") {
		t.Errorf("unbound compact: %+v clip=%q", eCmpUnbound, clipBuf)
	}

	// 9. Clipboard busy -> copyClipErr, clipboard kept, retry succeeds.
	st.ApplySnapshotJSON(`{"ok":true,"activeConversationId":"conv-A"}`, testNowMs+800)
	ctrl.OnContextChanged(st)
	clipBuf = "KEEP_BUSY"
	clipBusy = true
	eBusy := ctrl.Trigger(FlashButtonCopyPrompt, st, true, writeClip)
	if done := ctrl.OnHTTPResponse(eBusy.Request.OpSeq, srvResp, st, writeClip); done.FlashText != zh("copyClipErr") || clipBuf != "KEEP_BUSY" {
		t.Errorf("clipboard busy: flash=%q clip=%q", done.FlashText, clipBuf)
	}
	clipBusy = false
	eBusyRetry := ctrl.Trigger(FlashButtonCopyPrompt, st, true, writeClip)
	if done := ctrl.OnHTTPResponse(eBusyRetry.Request.OpSeq, srvResp, st, writeClip); done.FlashText != zh("copied") || clipBuf != "宝宝，交接单A" {
		t.Errorf("clipboard retry: flash=%q clip=%q", done.FlashText, clipBuf)
	}

	// Offline (no net client): Prompt -> copyErr, Compact -> local generic.
	clipBuf = "KEEP_OFFLINE"
	if e := ctrl.Trigger(FlashButtonCopyBrief, st, false, writeClip); e.StartRequest || e.FlashText != zh("copyErr") || clipBuf != "KEEP_OFFLINE" {
		t.Errorf("offline brief: %+v", e)
	}
	if e := ctrl.Trigger(FlashButtonCopyCompact, st, false, writeClip); e.FlashText != zh("copiedGeneric") || !strings.HasPrefix(clipBuf, "/compact 保留") {
		t.Errorf("offline compact: %+v clip=%q", e, clipBuf)
	}

	// Language switch while pending drops the response; CancelAll abandons it.
	ePend := ctrl.Trigger(FlashButtonCopyPrompt, st, true, writeClip)
	st.Lang = "en"
	if late := ctrl.OnHTTPResponse(ePend.Request.OpSeq, srvResp, st, writeClip); late.HasFlash {
		t.Errorf("response after language switch must be dropped: %+v", late)
	}
	ePend = ctrl.Trigger(FlashButtonCopyPrompt, st, true, writeClip)
	if !ePend.StartRequest || ePend.FlashText != GetUIText("copyBusy", false) {
		t.Errorf("english trigger: %+v", ePend)
	}
	if c := ctrl.CancelAll(); !c.StopDeadlineTimer || !c.ClearFlash || ctrl.IsPending() {
		t.Errorf("CancelAll: %+v", c)
	}
	if late := ctrl.OnHTTPResponse(ePend.Request.OpSeq, srvResp, st, writeClip); late.HasFlash {
		t.Error("response after CancelAll must be dropped")
	}
	st.Lang = "zh"

	// Demo mode copies fixed text locally.
	st.IsDemoMode = true
	if e := ctrl.Trigger(FlashButtonCopyBrief, st, true, writeClip); e.StartRequest || e.FlashText != zh("copied") || clipBuf != "[agy-dart] Live Brief Demo" {
		t.Errorf("demo brief: %+v clip=%q", e, clipBuf)
	}
	st.IsDemoMode = false

	// 10. Tooltip and subtitle text (geometry hit-tests belong to the renderer, PR-B2).
	st.ActiveConvTitle = "Very Long Active Conversation Title That Truncates With Ellipsis In Card"
	if got := st.FormatSubtitleText(); got != "跟随："+st.ActiveConvTitle {
		t.Errorf("FormatSubtitleText = %q", got)
	}
	for _, tc := range []struct {
		key  string
		isZh bool
		want string
	}{
		{"tipCopyPrompt", true, "交接指令"},
		{"tipCopyBrief", true, "实时事实简报"},
		{"tipKeepMinus", true, "减少"},
		{"tipKeepPlus", true, "增加"},
		{"tipCopyPrompt", false, "4-section"},
		{"tipCopyBrief", false, "Markdown"},
		{"tipKeepMinus", false, "Decrease"},
		{"tipKeepPlus", false, "Increase"},
	} {
		if got := GetUIText(tc.key, tc.isZh); !strings.Contains(got, tc.want) {
			t.Errorf("GetUIText(%q, %v) = %q, want it to contain %q", tc.key, tc.isZh, got, tc.want)
		}
	}
	st.Lang = "en"
	if got := st.FormatSubtitleText(); !strings.HasPrefix(got, "Following: ") {
		t.Errorf("english subtitle = %q", got)
	}
}

func BenchmarkApplySnapshot(b *testing.B) {
	st := newTestState(defaultConfig(), testNowMs)
	st.HasGaugeRendered = true
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if !st.ApplySnapshotJSON(fullSnapshotJSON, testNowMs).Applied {
			b.Fatal("snapshot not applied")
		}
	}
}

func applySnapshotLegacyRef(s *IslandState, rawJSON string, nowMs int64) SnapshotApplyOutcome {
	var out SnapshotApplyOutcome
	if trimASCII(rawJSON) == "" {
		return out
	}
	snap, ok := parseSnapshotObject(rawJSON)
	if !ok || !jAsBool(snap["ok"], false) {
		return out
	}
	out.Applied = true
	s.ConsecutiveErrors = 0
	if status, ok := jsonObject(snap["status"]); ok {
		if aot, ok := jsonBool(status["alwaysOnTop"]); ok && s.Topmost != aot {
			s.Topmost = aot
			out.TopmostChanged = true
		}
		if ps := status["prefsSeq"]; jsonIsNumber(ps) {
			pSeq := jAsInt64(ps, -1)
			newer := s.LastPrefsSeq >= 0 && pSeq > s.LastPrefsSeq
			canSync := func(p *SingleFlightBoolPersist) bool {
				return !p.HasPendingOrInFlight() && ((s.LastPrefsSeq < 0 && !p.LocalTouched) || newer)
			}
			syncBool := func(p *SingleFlightBoolPersist, key string, field *bool, changed *bool) {
				if !canSync(p) {
					return
				}
				if v, ok := jsonBool(status[key]); ok && *field != v {
					*field = v
					*changed = true
				}
			}
			syncBool(&s.ShowQuotaPersist, "showQuota", &s.ShowQuota, &out.ShowQuotaChanged)
			syncBool(&s.HostOnlyPersist, "hostOnly", &s.HostOnly, &out.HostOnlyChanged)
			syncBool(&s.AutoLaunchPersist, "autoLaunch", &s.AutoLaunch, &out.AutoLaunchChanged)
			if newer {
				cur := s.CurrentTheme()
				sPal := cur.Palette
				if pal, ok := jsonString(status["palette"]); ok && pal != "" {
					sPal = toLowerASCII(trimASCII(pal))
				}
				sThm := cur.Theme
				if thm, ok := jsonString(status["theme"]); ok && thm != "" {
					sThm = toLowerASCII(trimASCII(thm))
				}
				if k := sPal + ":" + sThm; HasThemeKey(k) && s.ThemeKey != k {
					s.ThemeKey = k
					out.ThemeChanged = true
				}
				if l, ok := jsonString(status["lang"]); ok && l != "" {
					sLang := toLowerASCII(trimASCII(l))
					if (sLang == "zh" || sLang == "en") && s.Lang != sLang {
						s.Lang = sLang
						out.LangChanged = true
					}
				}
			}
			if pSeq > s.LastPrefsSeq {
				s.LastPrefsSeq = pSeq
			}
		}
		if fs := status["focusSeq"]; jsonIsNumber(fs) {
			fSeq := jAsInt64(fs, -1)
			if s.LastFocusSeq >= 0 && fSeq > s.LastFocusSeq {
				out.FocusRequested = true
			}
			if fSeq > s.LastFocusSeq {
				s.LastFocusSeq = fSeq
			}
		}
	}

	prevWatermark := s.Watermark
	prevKeepUsed := s.KeepaliveUsed
	prevTargetConv := s.ResolveTargetConvID()
	prevTitle := s.ActiveConvTitle

	snapConvID := ""
	cidVal, hasSnapConvField := snap["activeConversationId"]
	if cid, ok := jsonString(cidVal); ok {
		snapConvID = trimASCII(cid)
	}
	invalidSnapConv := hasSnapConvField && !IsValidTargetConvID(snapConvID)
	if hasSnapConvField && s.AutoFollow {
		if IsValidTargetConvID(snapConvID) {
			s.ActiveConvID = snapConvID
		} else {
			s.ActiveConvID = ""
			s.ActiveConvTitle = ""
		}
	}
	if titleVal, present := snap["activeConversationTitle"]; present && !invalidSnapConv {
		if s.AutoFollow || s.LockedConvID == "" || snapConvID == s.LockedConvID {
			title, _ := jsonString(titleVal)
			s.ActiveConvTitle = trimASCII(title)
		}
	} else if invalidSnapConv && (s.AutoFollow || s.LockedConvID == "") {
		s.ActiveConvTitle = ""
	} else if hasSnapConvField && s.AutoFollow && s.ActiveConvID == "" {
		s.ActiveConvTitle = ""
	}
	out.TargetConvChanged = s.ResolveTargetConvID() != prevTargetConv
	out.TitleChanged = s.ActiveConvTitle != prevTitle
	if phase, ok := jsonString(snap["activePhase"]); ok && phase != "" {
		s.ActivePhase = phase
	}
	if busy, ok := jsonBool(snap["isBusy"]); ok {
		s.IsBusy = busy
	} else {
		s.IsBusy = isBusyPhase(s.ActivePhase)
	}

	if ka, ok := jsonObject(snap["keepalive"]); ok {
		s.KeepaliveOn = jAsBool(ka["enabled"], false)
		s.KeepaliveUsed = jAsInt(ka["usedCount"], 0)
		s.KeepaliveMax = min(max(jAsInt(ka["maxCount"], 1), 1), 20)
	}

	winTok := 200000
	if wt := snap["windowTokens"]; jAsInt(wt, 0) > 0 {
		winTok = jAsInt(wt, 200000)
	}
	s.WindowTokens = winTok

	if jAsBool(snap["hasUsage"], false) {
		s.HasUsage = true
		s.ContextTokens = max(0, jAsInt(snap["contextTokens"], 0))
		s.ContextPct = min(max(jAsInt(snap["contextPct"], 0), 0), 100)
		if wm, ok := jsonString(snap["watermark"]); ok {
			s.Watermark = normalizeWatermark(wm)
		} else {
			s.Watermark = "ok"
		}
		s.TTLMax = 300
		if tm := snap["ttlMaxSec"]; jAsInt(tm, 0) >= 30 {
			s.TTLMax = jAsInt(tm, 300)
		}
		if tr := snap["ttlRemainingSec"]; jsonIsNumber(tr) && jAsInt(tr, -1) >= 0 {
			s.TTLRem = jAsInt(tr, -1)
			s.TTLSyncedAtMs = nowMs
		} else {
			s.TTLRem = -1
		}
	} else {
		s.HasUsage = false
		s.ContextTokens = 0
		s.ContextPct = 0
		s.Watermark = "ok"
		s.TTLRem = -1
	}

	if q, present := snap["quota"]; present {
		qm, _ := jsonObject(q)
		s.ApplyQuotaJSON(qm)
	}

	if s.HasGaugeRendered && !s.HostHidden {
		if watermarkRank(s.Watermark) > watermarkRank(prevWatermark) {
			out.NudgeImpulse = 260.0
			if s.Expanded {
				out.NudgeImpulse = 170.0
			}
		} else if s.KeepaliveUsed > prevKeepUsed {
			out.NudgeImpulse = 220.0
			if s.Expanded {
				out.NudgeImpulse = 140.0
			}
		}
	}
	return out
}

func TestApplySnapshotJSONDirectParserParity(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		prep func(*IslandState)
	}{
		{"full", fullSnapshotJSON, func(s *IslandState) { s.HasGaugeRendered = true }},
		{"bom_and_ws", "\xEF\xBB\xBF \r\n\t " + fullSnapshotJSON + " \t\n", func(s *IslandState) { s.HasGaugeRendered = true }},
		{"empty", "", nil},
		{"whitespace_only", "   \r\n\t  ", nil},
		{"bom_only", "\xEF\xBB\xBF  ", nil},
		{"null_root", "null", nil},
		{"array_root", `[{"ok":true}]`, nil},
		{"string_root", `"ok"`, nil},
		{"number_root", `123`, nil},
		{"ok_false", `{"ok":false,"hasUsage":true}`, nil},
		{"ok_wrong_type", `{"ok":"true"}`, nil},
		{"ok_missing", `{"hasUsage":true}`, nil},
		{"dup_ok_last_wins_false", `{"ok":true,"ok":false,"contextTokens":99}`, nil},
		{"dup_ok_last_wins_wrong_type", `{"ok":true,"ok":"true"}`, nil},
		{"dup_ok_last_wins_true", `{"ok":false,"ok":true,"hasUsage":true,"contextPct":42}`, nil},
		{"escaped_keys_and_values", `{"\u006fk":true,"active\u0043onversationId":"conv-1","activeConversationTitle":"Hi \uD83D\uDE00 \"q\" \\ \/ \b\f\n\r\t \u4e2d","status":{"prefsSeq":2,"focusSeq":1,"lang":"en","palette":"kairos","theme":"mocha"}}`, func(s *IslandState) { s.LastPrefsSeq = 1; s.LastFocusSeq = 0 }},
		{"lone_surrogates", `{"ok":true,"activeConversationId":"c1","activeConversationTitle":"a\uD800b\uDC00c\uD83D\u0041"}`, nil},
		{"invalid_utf8_bytes", "{\"ok\":true,\"activeConversationId\":\"c1\",\"activeConversationTitle\":\"x\xff\xfe y\"}", nil},
		{"dup_status_replaced_by_null", `{"ok":true,"status":{"alwaysOnTop":false,"prefsSeq":9,"showQuota":false},"status":null}`, nil},
		{"dup_status_replaced_by_obj", `{"ok":true,"status":{"prefsSeq":5,"showQuota":false,"hostOnly":false},"status":{"alwaysOnTop":false,"autoLaunch":true}}`, nil},
		{"dup_status_field_wrong_type", `{"ok":true,"status":{"prefsSeq":5,"prefsSeq":"bad","alwaysOnTop":false,"alwaysOnTop":1,"focusSeq":9,"focusSeq":null,"showQuota":false,"showQuota":"no","lang":"en","lang":123}}`, func(s *IslandState) { s.LastPrefsSeq = 1; s.LastFocusSeq = 1 }},
		{"all_outcome_flags", `{"ok":true,"status":{"alwaysOnTop":false,"prefsSeq":10,"focusSeq":10,"showQuota":false,"hostOnly":false,"autoLaunch":true,"palette":"kairos","theme":"mocha","lang":"en"},"activeConversationId":"new-c","activeConversationTitle":"New Title","hasUsage":true,"watermark":"critical","contextPct":95,"contextTokens":190000,"windowTokens":200000,"ttlMaxSec":120,"ttlRemainingSec":45,"keepalive":{"enabled":true,"usedCount":2,"maxCount":10}}`, func(s *IslandState) { s.HasGaugeRendered = true; s.LastPrefsSeq = 1; s.LastFocusSeq = 1 }},
		{"wrong_types_everywhere", `{"ok":true,"status":[],"activeConversationId":123,"activeConversationTitle":456,"activePhase":789,"isBusy":"yes","keepalive":"no","windowTokens":"bad","hasUsage":1,"contextTokens":"x","contextPct":true,"watermark":9,"ttlMaxSec":"z","ttlRemainingSec":"w","quota":"bad"}`, nil},
		{"conv_id_dup_null", `{"ok":true,"activeConversationId":"valid-1","activeConversationTitle":"T1","activeConversationId":null}`, func(s *IslandState) { s.ActiveConvID = "old"; s.ActiveConvTitle = "Old" }},
		{"title_wrong_type_clears", `{"ok":true,"activeConversationId":"c1","activeConversationTitle":999}`, func(s *IslandState) { s.ActiveConvID = "c1"; s.ActiveConvTitle = "Old" }},
		{"keepalive_missing_max_and_nulls", `{"ok":true,"keepalive":{"enabled":true,"usedCount":3.9,"maxCount":null},"keepalive":{"enabled":false,"usedCount":"x"}}`, nil},
		{"keepalive_clamp", `{"ok":true,"keepalive":{"enabled":true,"usedCount":2,"maxCount":99}}`, nil},
		{"quota_null", `{"ok":true,"quota":null}`, func(s *IslandState) { s.ApplySnapshotJSON(fullSnapshotJSON, testNowMs) }},
		{"quota_dup_null", `{"ok":true,"quota":{"available":true,"gemini":{"fiveHour":{"remainingPct":50}}},"quota":null}`, nil},
		{"quota_unavailable_refreshing", `{"ok":true,"quota":{"available":false,"refreshing":true,"stale":true,"fetchedAt":123}}`, nil},
		{"quota_dup_gemini_invalid", `{"ok":true,"quota":{"available":true,"gemini":{"fiveHour":{"remainingPct":80}},"gemini":[]}}`, nil},
		{"quota_bucket_edge_cases", `{"ok":true,"quota":{"available":true,"stale":true,"fetchedAt":1700000000123.7,"gemini":{"fiveHour":{"remainingPct":120.6,"resetAtMs":1e12,"level":"CRITICAL"},"weekly":{"remainingPct":-5,"disabled":false,"level":123}}}}`, nil},
		{"quota_bucket_disabled_and_overflow", `{"ok":true,"quota":{"available":true,"gemini":{"fiveHour":{"remainingPct":2147483648,"level":"warn"},"weekly":{"remainingPct":50,"disabled":true}}}}`, nil},
		{"quota_bucket_huge_exp_and_underflow", `{"ok":true,"quota":{"available":true,"gemini":{"fiveHour":{"remainingPct":1e20,"level":"ok"},"weekly":{"remainingPct":1e-400,"level":"ok"}}}}`, nil},
		{"quota_bucket_dup_override", `{"ok":true,"quota":{"available":true,"gemini":{"fiveHour":{"remainingPct":80,"level":"warn"},"fiveHour":{"remainingPct":"bad"}}}}`, nil},
		{"usage_zero_ttl_and_neg_ttl", `{"ok":true,"hasUsage":true,"contextTokens":-5,"contextPct":150,"watermark":"WARN ","ttlMaxSec":29,"ttlRemainingSec":0}`, nil},
		{"usage_ttl_negative", `{"ok":true,"hasUsage":true,"ttlRemainingSec":-1,"ttlMaxSec":30}`, nil},
		{"usage_ttl_float_trunc", `{"ok":true,"hasUsage":true,"ttlRemainingSec":12.9,"windowTokens":-50}`, nil},
		{"unknown_nested_types", `{"ok":true,"u1":[1,true,false,null,"s\n",{"k":[{}]}],"u2":-0,"u3":1.5e-2,"u4":1e-400,"u5":99999999999999999999,"hasUsage":true,"contextPct":17}`, nil},
		{"depth_32_ok", `{"ok":true,"x":` + strings.Repeat("[", 31) + strings.Repeat("]", 31) + `}`, nil},
		{"depth_33_reject", `{"ok":true,"x":` + strings.Repeat("[", 32) + strings.Repeat("]", 32) + `}`, nil},
		{"depth_33_in_known_skip", `{"ok":true,"status":` + strings.Repeat("[", 32) + strings.Repeat("]", 32) + `}`, nil},
		{"over_1mib_reject", `{"ok":true,"x":"` + strings.Repeat("a", maxSnapshotJSONBytes) + `"}`, nil},
		{"malformed_trailing_comma_obj", `{"ok":true,}`, nil},
		{"malformed_trailing_comma_arr", `{"ok":true,"a":[1,]}`, nil},
		{"malformed_leading_zero", `{"ok":true,"contextTokens":01}`, nil},
		{"malformed_bare_minus", `{"ok":true,"contextTokens":-}`, nil},
		{"malformed_trailing_dot", `{"ok":true,"contextTokens":1.}`, nil},
		{"malformed_bad_exp", `{"ok":true,"contextTokens":1e}`, nil},
		{"malformed_overflow_num", `{"ok":true,"contextTokens":1e400}`, nil},
		{"malformed_overflow_unknown_num", `{"ok":true,"extra":1e400}`, nil},
		{"malformed_control_char", "{\"ok\":true,\"x\":\"a\x01b\"}", nil},
		{"malformed_bad_escape", `{"ok":true,"x":"\x"}`, nil},
		{"malformed_bad_unicode_hex", `{"ok":true,"x":"\u123Z"}`, nil},
		{"malformed_missing_colon", `{"ok" true}`, nil},
		{"malformed_trailing_garbage", `{"ok":true} garbage`, nil},
		{"malformed_truncated_key", `{"ok":true,"x`, nil},
		{"malformed_truncated_lit", `{"ok":tru`, nil},
		{"malformed_non_string_key", `{ok:true}`, nil},
		{"malformed_after_valid_fields", `{"ok":true,"hasUsage":true,"contextPct":99,"bad":}`, nil},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := defaultConfig()
			sDirect := newTestState(cfg, testNowMs)
			sLegacy := newTestState(cfg, testNowMs)
			if tc.prep != nil {
				tc.prep(sDirect)
				tc.prep(sLegacy)
			}
			ocDirect := sDirect.ApplySnapshotJSON(tc.raw, testNowMs+500)
			ocLegacy := applySnapshotLegacyRef(sLegacy, tc.raw, testNowMs+500)
			if ocDirect != ocLegacy {
				t.Fatalf("outcome mismatch:\n  direct=%+v\n  legacy=%+v", ocDirect, ocLegacy)
			}
			if !reflect.DeepEqual(sDirect, sLegacy) {
				t.Fatalf("state mismatch:\n  direct=%+v\n  legacy=%+v", sDirect, sLegacy)
			}
		})
	}
}
