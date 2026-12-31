package contexttools

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agy-dart/internal/identity"
	"agy-dart/internal/mcp"
	"agy-dart/internal/sqlite"
	"agy-dart/internal/store"
	"agy-dart/internal/utf8cap"
)

func TestIssue41CtxStatsAllAndLifetimeAggregate(t *testing.T) {
	h := newTestHarness(t, mcp.Compact, nil)
	pc := startPipeServer(t, h, "9.9.9-test")

	db, err := h.deps.openStore()
	if err != nil {
		t.Fatalf("openStore: %v", err)
	}
	if _, err := db.RecordEvent(store.Event{
		SessionID:     identity.SessionID("sess-alpha"),
		Worktree:      h.wsDir,
		Kind:          "cli_filter",
		Tool:          "run_command",
		OK:            true,
		Bytes:         10000,
		SandboxBytes:  10000,
		ReturnedBytes: 500,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.RecordEvent(store.Event{
		SessionID:     identity.SessionID("sess-beta"),
		Worktree:      h.wsDir,
		Kind:          "fast_read",
		Tool:          "read_slices",
		OK:            true,
		Bytes:         20000,
		SandboxBytes:  20000,
		ReturnedBytes: 1000,
	}); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		arg  string
		want string
	}{
		{"all", "all"},
		{"ALL", "all"},
		{" lifetime ", "lifetime"},
	} {
		parsed, rawRes, _ := pc.callTool("ctx_stats", map[string]any{
			"cwd":       h.wsDir,
			"sessionId": tc.arg,
		}, nil)
		statsMap, ok := parsed["stats"].(map[string]any)
		if !ok {
			t.Fatalf("ctx_stats(%q) missing stats map (raw=%v)", tc.arg, rawRes)
		}
		if statsMap["sessionId"] != tc.want {
			t.Fatalf("ctx_stats(%q) sessionId=%v, want %q", tc.arg, statsMap["sessionId"], tc.want)
		}
		if gotCalls := int64(statsMap["calls"].(float64)); gotCalls != 2 {
			t.Fatalf("ctx_stats(%q) calls=%d, want 2 (raw=%v)", tc.arg, gotCalls, rawRes)
		}
		if gotKept := int64(statsMap["keptOutBytes"].(float64)); gotKept != 8500 {
			t.Fatalf("ctx_stats(%q) keptOutBytes=%d, want 8500", tc.arg, gotKept)
		}
	}
}

func TestIssue41CtxStatsRejectsResetOnAllAndLifetime(t *testing.T) {
	h := newTestHarness(t, mcp.Compact, nil)
	pc := startPipeServer(t, h, "9.9.9-test")

	db, err := h.deps.openStore()
	if err != nil {
		t.Fatalf("openStore: %v", err)
	}
	if _, err := db.RecordEvent(store.Event{
		SessionID:     identity.SessionID("sess-keep"),
		Worktree:      h.wsDir,
		Kind:          "cli_filter",
		Tool:          "run_command",
		OK:            true,
		Bytes:         5000,
		SandboxBytes:  5000,
		ReturnedBytes: 200,
	}); err != nil {
		t.Fatal(err)
	}

	for _, sid := range []string{"all", "ALL", "lifetime", " Lifetime "} {
		resp, rawLine := pc.call("tools/call", map[string]any{
			"name": "ctx_stats",
			"arguments": map[string]any{
				"cwd":       h.wsDir,
				"sessionId": sid,
				"reset":     true,
			},
		})
		res, ok := resp["result"].(map[string]any)
		if !ok {
			t.Fatalf("ctx_stats(%q, reset:true) non-result: %s", sid, rawLine)
		}
		if isErr, _ := res["isError"].(bool); !isErr {
			t.Fatalf("ctx_stats(%q, reset:true) expected isError=true, got %s", sid, rawLine)
		}
		content, _ := res["content"].([]any)
		text, _ := content[0].(map[string]any)["text"].(string)
		if !strings.Contains(text, `ctx_purge(scope: "all")`) {
			t.Fatalf("ctx_stats(%q, reset:true) error should mention ctx_purge(scope: \"all\"), got %q", sid, text)
		}
	}

	st, err := db.Stats(identity.SessionID("sess-keep"), 0)
	if err != nil {
		t.Fatalf("Stats: %v", err)
	}
	if st.Calls != 1 {
		t.Fatalf("expected existing event to remain intact, got calls=%d", st.Calls)
	}
}

func TestIssue41CtxStatsNetROIStandardAndUIMode(t *testing.T) {
	const maxWireBytes = 9011
	h := newTestHarness(t, mcp.Compact, nil)
	db, err := h.deps.openStore()
	if err != nil {
		t.Fatalf("openStore: %v", err)
	}
	for i := 0; i < 6; i++ {
		cid := identity.ConvID("idle-" + string(rune('a'+i)))
		if err := store.SetMeta(db.Q, store.KeyTurnSeq(cid), store.Timed[int64]{V: 1, Ts: 1000}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.RecordEvent(store.Event{
		SessionID:     identity.SessionID("sess-small"),
		Worktree:      h.wsDir,
		Kind:          "cli_filter",
		Tool:          "run_command",
		OK:            true,
		Bytes:         2000,
		SandboxBytes:  2000,
		ReturnedBytes: 400,
	}); err != nil {
		t.Fatal(err)
	}

	pcStd := startPipeServer(t, h, "9.9.9-test")
	parsed, _, rawText := pcStd.callTool("ctx_stats", map[string]any{
		"cwd":       h.wsDir,
		"sessionId": "all",
	}, nil)
	if len(rawText) > maxWireBytes {
		t.Fatalf("standard ctx_stats exceeded %d bytes: got %d", maxWireBytes, len(rawText))
	}
	netROI, ok := parsed["netRoi"].(map[string]any)
	if !ok {
		t.Fatalf("standard ctx_stats missing netRoi: %v", parsed)
	}
	if int64(netROI["trackedSessions"].(float64)) != 7 {
		t.Fatalf("trackedSessions=%v, want 7", netROI["trackedSessions"])
	}
	if netROI["recommendedToolLoading"] != "lazy" {
		t.Fatalf("recommendedToolLoading=%v, want lazy", netROI["recommendedToolLoading"])
	}
	rec, _ := netROI["recommendation"].(string)
	if !strings.Contains(rec, "tool-loading lazy") {
		t.Fatalf("recommendation missing tool-loading lazy: %q", rec)
	}
	report, _ := parsed["report"].(string)
	if !strings.Contains(report, "Net ROI (7 sess)") || !strings.Contains(report, "tool-loading lazy") {
		t.Fatalf("report missing Net ROI summary: %q", report)
	}

	pcUI := startPipeServer(t, h, "9.9.9-test")
	pcUI.call("initialize", map[string]any{
		"protocolVersion": "2025-03-26",
		"capabilities": map[string]any{
			"extensions": map[string]any{
				mcp.MCPAppExtensionID: map[string]any{
					"mimeTypes": []string{mcp.MCPAppMIMEType},
				},
			},
		},
	})
	uiParsed, uiRawRes, uiRawText := pcUI.callTool("ctx_stats", map[string]any{
		"cwd":       h.wsDir,
		"sessionId": "all",
	}, nil)
	if len(uiRawText) > maxWireBytes {
		t.Fatalf("UI ctx_stats text exceeded %d bytes: got %d", maxWireBytes, len(uiRawText))
	}
	if uiParsed["uiRendered"] != true {
		t.Fatalf("expected uiRendered=true, got %v", uiParsed)
	}
	uiNetSummary, ok := uiParsed["netRoi"].(map[string]any)
	if !ok || uiNetSummary["recommendedToolLoading"] != "lazy" {
		t.Fatalf("UI summary missing netRoi lazy rec: %v", uiParsed)
	}
	sc, ok := uiRawRes["structuredContent"].(map[string]any)
	if !ok {
		t.Fatalf("UI missing structuredContent: %v", uiRawRes)
	}
	scNet, ok := sc["netRoi"].(map[string]any)
	if !ok || int64(scNet["trackedSessions"].(float64)) != 7 || scNet["recommendedToolLoading"] != "lazy" {
		t.Fatalf("UI structuredContent.netRoi unexpected: %v", sc["netRoi"])
	}
}

func TestIssue41CtxStatsUsesMCPConfigAndExplicitToolLoading(t *testing.T) {
	writeMCPCfg := func(t *testing.T, homeDir, content string) {
		t.Helper()
		p := filepath.Join(homeDir, ".gemini", "config", "plugins", "agy-dart", "mcp_config.json")
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	seedIdle := func(t *testing.T, h *testHarness) {
		t.Helper()
		db, err := h.deps.openStore()
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 6; i++ {
			cid := identity.ConvID("tl-idle-" + string(rune('a'+i)))
			if err := store.SetMeta(db.Q, store.KeyTurnSeq(cid), store.Timed[int64]{V: 1, Ts: 1000}); err != nil {
				t.Fatal(err)
			}
		}
	}

	hLazy := newTestHarness(t, mcp.Compact, nil)
	seedIdle(t, hLazy)
	writeMCPCfg(t, hLazy.tmpDir, `{"mcpServers":{"fast":{"command":"agy-dart"},"context":{"command":"agy-dart"}}}`)
	pcLazy := startPipeServer(t, hLazy, "9.9.9-test")
	pcLazy.call("initialize", map[string]any{
		"protocolVersion": "2025-03-26",
		"capabilities": map[string]any{
			"extensions": map[string]any{
				mcp.MCPAppExtensionID: map[string]any{"mimeTypes": []string{mcp.MCPAppMIMEType}},
			},
		},
	})
	uiLazy, uiLazyRes, _ := pcLazy.callTool("ctx_stats", map[string]any{"cwd": hLazy.wsDir, "sessionId": "all"}, nil)
	uiNet := uiLazy["netRoi"].(map[string]any)
	if uiNet["currentToolLoading"] != "lazy" {
		t.Fatalf("UI netRoi.currentToolLoading=%v, want lazy", uiNet["currentToolLoading"])
	}
	rec, _ := uiNet["recommendation"].(string)
	if !strings.Contains(rec, "Already running lazy") || strings.Contains(rec, "run agy-dart tool-loading lazy") {
		t.Fatalf("lazy UI recommendation must not repeat switch command, got %q", rec)
	}
	scLazy := uiLazyRes["structuredContent"].(map[string]any)["netRoi"].(map[string]any)
	if int64(scLazy["standingTaxTokensPerSession"].(float64)) != store.DefaultLazyStandingTaxTokens {
		t.Fatalf("expected lazy tax %d, got %v", store.DefaultLazyStandingTaxTokens, scLazy["standingTaxTokensPerSession"])
	}

	pcLazyStd := startPipeServer(t, hLazy, "9.9.9-test")
	stdLazy, _, _ := pcLazyStd.callTool("ctx_stats", map[string]any{"cwd": hLazy.wsDir, "sessionId": "all"}, nil)
	if repStr, _ := stdLazy["report"].(string); strings.Contains(repStr, "Recommendation:") {
		t.Fatalf("lazy text report must not emit duplicate Recommendation line:\n%s", repStr)
	}

	hEager := newTestHarness(t, mcp.Compact, nil)
	seedIdle(t, hEager)
	writeMCPCfg(t, hEager.tmpDir, `{"mcpServers":{"fast":{"tools":{"batch_search":{"eager":true}}},"context":{"tools":{"ctx_search":{"eager":true}}}}}`)
	pcEager := startPipeServer(t, hEager, "9.9.9-test")
	parsedEager, _, _ := pcEager.callTool("ctx_stats", map[string]any{"cwd": hEager.wsDir, "sessionId": "all"}, nil)
	netEager := parsedEager["netRoi"].(map[string]any)
	if netEager["currentToolLoading"] != "eager" || int64(netEager["standingTaxTokensPerSession"].(float64)) != store.DefaultEagerStandingTaxTokens {
		t.Fatalf("expected eager mode and tax %d, got %+v", store.DefaultEagerStandingTaxTokens, netEager)
	}
	hint := fmt.Sprintf("%d -> %d", store.DefaultEagerStandingTaxTokens, store.DefaultLazyStandingTaxTokens)
	if eRec, _ := netEager["recommendation"].(string); !strings.Contains(eRec, hint) {
		t.Fatalf("expected eager savings hint %s, got %q", hint, eRec)
	}

	hOverride := newTestHarness(t, mcp.Compact, map[string]string{
		"AGY_DART_TOOL_LOADING": "eager",
	})
	seedIdle(t, hOverride)
	writeMCPCfg(t, hOverride.tmpDir, `{"mcpServers":{"fast":{"command":"agy-dart"},"context":{"command":"agy-dart"}}}`)
	pcOv := startPipeServer(t, hOverride, "9.9.9-test")
	parsedOv, _, _ := pcOv.callTool("ctx_stats", map[string]any{"cwd": hOverride.wsDir, "sessionId": "all"}, nil)
	netOv := parsedOv["netRoi"].(map[string]any)
	if netOv["currentToolLoading"] != "eager" {
		t.Fatalf("expected explicit AGY_DART_TOOL_LOADING=eager to override mcp_config.json, got %+v", netOv)
	}
}

func TestDoctorCoexistenceWarningsAndWireCap(t *testing.T) {
	h := newTestHarness(t, mcp.Compact, nil)
	pcClean := startPipeServer(t, h, "1.0.0")
	cleanParsed, _, _ := pcClean.callTool("ctx_doctor", map[string]any{"cwd": h.wsDir}, nil)
	if _, has := cleanParsed["coexistenceWarnings"]; has {
		t.Fatalf("expected coexistenceWarnings omitted when clean, got %v", cleanParsed["coexistenceWarnings"])
	}

	writePlugin := func(dir, name, manifest, hooks string) {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(p, "plugin.json"), []byte(manifest), 0o644); err != nil {
			t.Fatal(err)
		}
		if hooks != "" {
			if err := os.WriteFile(filepath.Join(p, "hooks.json"), []byte(hooks), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}

	homePlugins := filepath.Join(h.tmpDir, ".gemini", "config", "plugins")
	wsPlugins := filepath.Join(h.wsDir, ".agents", "plugins")
	syncedPlugins := filepath.Join(h.tmpDir, "alt-host", "plugins")
	writePlugin(homePlugins, "agy-fast", `{"name":"agy-fast"}`, "")
	writePlugin(wsPlugins, "context-mode", `{"name":"context-mode"}`, "")
	writePlugin(syncedPlugins, "tokless", `{"name":"tokless"}`, `{"PreToolUse":[{"matcher":"read_file"}]}`)
	regFile := filepath.Join(h.tmpDir, ".agy-dart", "synced-hosts", "alt.json")
	if err := os.MkdirAll(filepath.Dir(regFile), 0o755); err != nil {
		t.Fatal(err)
	}
	regJSON := `{"target":"` + filepath.ToSlash(filepath.Join(syncedPlugins, "agy-dart")) + `"}`
	if err := os.WriteFile(regFile, []byte(regJSON), 0o644); err != nil {
		t.Fatal(err)
	}

	pcStd := startPipeServer(t, h, "1.0.0")
	stdParsed, _, stdRaw := pcStd.callTool("ctx_doctor", map[string]any{"cwd": h.wsDir}, nil)
	if utf8cap.EscapedLen(stdRaw) > utf8cap.MaxWireBytes {
		t.Fatalf("ctx_doctor exceeded 8.8 KB wire cap: %d", utf8cap.EscapedLen(stdRaw))
	}
	cw, ok := stdParsed["coexistenceWarnings"].([]any)
	if !ok || len(cw) != 3 {
		t.Fatalf("expected 3 coexistenceWarnings in ctx_doctor, got %v", stdParsed["coexistenceWarnings"])
	}

	pcUI := startPipeServer(t, h, "1.0.0")
	pcUI.call("initialize", map[string]any{
		"protocolVersion": "2025-03-26",
		"capabilities": map[string]any{
			"extensions": map[string]any{
				mcp.MCPAppExtensionID: map[string]any{"mimeTypes": []string{mcp.MCPAppMIMEType}},
			},
		},
	})
	uiParsed, uiRawRes, uiRaw := pcUI.callTool("ctx_doctor", map[string]any{"cwd": h.wsDir}, nil)
	if utf8cap.EscapedLen(uiRaw) > utf8cap.MaxWireBytes {
		t.Fatalf("UI ctx_doctor summary exceeded 8.8 KB wire cap: %d", utf8cap.EscapedLen(uiRaw))
	}
	if int(uiParsed["coexistenceWarningsCount"].(float64)) != 3 {
		t.Fatalf("expected coexistenceWarningsCount=3 in UI summary, got %v", uiParsed)
	}
	scCW, ok := uiRawRes["structuredContent"].(map[string]any)["coexistenceWarnings"].([]any)
	if !ok || len(scCW) != 3 {
		t.Fatalf("expected 3 coexistenceWarnings in UI structuredContent, got %v", uiRawRes["structuredContent"])
	}
}

func TestIssue41CtxStatsAppScopeAndResetGuard(t *testing.T) {
	h := newTestHarness(t, mcp.Compact, nil)
	db, err := h.deps.openStore()
	if err != nil {
		t.Fatalf("openStore: %v", err)
	}
	const startTs int64 = 1700000000000
	h.deps.AppStartTs = startTs

	oldSeq, err := db.RecordEvent(store.Event{
		SessionID:     identity.SessionID("sess-old"),
		Worktree:      h.wsDir,
		Kind:          "cli_filter",
		Tool:          "run_command",
		OK:            true,
		Bytes:         9000,
		SandboxBytes:  9000,
		ReturnedBytes: 500,
	})
	if err != nil {
		t.Fatal(err)
	}
	newSeq, err := db.RecordEvent(store.Event{
		SessionID:     identity.SessionID("sess-new"),
		Worktree:      h.wsDir,
		Kind:          "cli_filter",
		Tool:          "run_command",
		OK:            true,
		Bytes:         5000,
		SandboxBytes:  5000,
		ReturnedBytes: 1000,
	})
	if err != nil {
		t.Fatal(err)
	}
	rawSQL, err := sqlite.Open(db.DBPath(), sqlite.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rawSQL.Close() }()
	if _, err := rawSQL.Exec(`UPDATE events SET created_at = ? WHERE seq = ?`, "2023-11-14T22:13:19.000Z", oldSeq); err != nil {
		t.Fatal(err)
	}
	if _, err := rawSQL.Exec(`UPDATE events SET created_at = ? WHERE seq = ?`, "2023-11-14T22:13:21.000Z", newSeq); err != nil {
		t.Fatal(err)
	}
	if err := store.SetMeta(db.Q, store.KeyTurnSeq(identity.ConvID("old-idle")), store.Timed[int64]{V: 1, Ts: startTs - 1000}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetMeta(db.Q, store.KeyTurnSeq(identity.ConvID("new-idle")), store.Timed[int64]{V: 1, Ts: startTs + 1000}); err != nil {
		t.Fatal(err)
	}
	if err := db.RecordGhostInterception(store.GhostInterception{
		SessionID:   identity.SessionID("sess-old"),
		FilePath:    "/tmp/old.txt",
		FileSize:    20000,
		CutoffBytes: 10000,
		NowMs:       startTs - 1000,
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.RecordGhostInterception(store.GhostInterception{
		SessionID:   identity.SessionID("sess-new"),
		FilePath:    "/tmp/new.txt",
		FileSize:    20000,
		CutoffBytes: 10000,
		NowMs:       startTs + 1000,
	}); err != nil {
		t.Fatal(err)
	}

	pc := startPipeServer(t, h, "9.9.9-test")

	for _, sid := range []string{"app", "APP", " app "} {
		parsed, rawRes, _ := pc.callTool("ctx_stats", map[string]any{
			"cwd":       h.wsDir,
			"sessionId": sid,
		}, nil)
		statsMap, ok := parsed["stats"].(map[string]any)
		if !ok {
			t.Fatalf("ctx_stats(%q) missing stats: %v", sid, rawRes)
		}
		if statsMap["sessionId"] != "app" {
			t.Fatalf("ctx_stats(%q) sessionId=%v, want app", sid, statsMap["sessionId"])
		}
		if got := int64(statsMap["calls"].(float64)); got != 1 {
			t.Fatalf("ctx_stats(%q) calls=%d, want 1", sid, got)
		}
		if got := int64(statsMap["keptOutBytes"].(float64)); got != 4000 {
			t.Fatalf("ctx_stats(%q) keptOutBytes=%d, want 4000", sid, got)
		}
		ghostMap, _ := parsed["ghost"].(map[string]any)
		if got := int64(ghostMap["totalBlocked"].(float64)); got != 1 {
			t.Fatalf("ctx_stats(%q) ghost.totalBlocked=%d, want 1", sid, got)
		}
		roiMap, _ := parsed["featureRoi"].(map[string]any)
		featuresMap, _ := roiMap["features"].(map[string]any)
		cliROI, _ := featuresMap["cli_filter"].(map[string]any)
		if got := int64(cliROI["calls"].(float64)); got != 1 {
			t.Fatalf("ctx_stats(%q) featureRoi.cli_filter.calls=%d, want 1", sid, got)
		}
		netMap, _ := parsed["netRoi"].(map[string]any)
		if got := int64(netMap["trackedSessions"].(float64)); got != 2 {
			t.Fatalf("ctx_stats(%q) netRoi.trackedSessions=%d, want 2", sid, got)
		}
		if got := int64(netMap["activeSessions"].(float64)); got != 1 {
			t.Fatalf("ctx_stats(%q) netRoi.activeSessions=%d, want 1", sid, got)
		}
	}

	resp, rawLine := pc.call("tools/call", map[string]any{
		"name": "ctx_stats",
		"arguments": map[string]any{
			"cwd":       h.wsDir,
			"sessionId": "app",
			"reset":     true,
		},
	})
	res := resp["result"].(map[string]any)
	if isErr, _ := res["isError"].(bool); !isErr {
		t.Fatalf("ctx_stats(app, reset:true) expected isError=true, got %s", rawLine)
	}
	text := res["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(text, `ctx_purge(scope: "all")`) {
		t.Fatalf("ctx_stats(app, reset:true) error missing ctx_purge(scope: \"all\"): %q", text)
	}
}
