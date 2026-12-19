package contexttools

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"agy-dart/internal/config"
	"agy-dart/internal/identity"
	"agy-dart/internal/mcp"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/stablejson"
	"agy-dart/internal/store"
	"agy-dart/internal/utf8cap"
	"agy-dart/internal/workspace"
)

type testHarness struct {
	t      *testing.T
	tmpDir string
	wsDir  string
	dbPath string
	db     *store.DB
	env    config.MapEnv
	deps   Deps
}

func newTestHarness(t *testing.T, profile mcp.Profile, extraEnv map[string]string) *testHarness {
	t.Helper()
	tmpDir := t.TempDir()
	wsDir := filepath.Join(tmpDir, "workspace")
	if err := os.MkdirAll(wsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(tmpDir, "context.db")

	envMap := map[string]string{
		"HOME":               tmpDir,
		"USERPROFILE":        tmpDir,
		"AGY_DART_DB_PATH":   dbPath,
		"AGY_DART_TEST_MODE": "1",
	}
	for k, v := range extraEnv {
		envMap[k] = v
	}
	env := config.MapEnv{
		Vars:    envMap,
		HomeDir: tmpDir,
		CwdDir:  wsDir,
	}
	cfgProv := config.NewProvider(env)
	wsRes := workspace.NewResolver(cfgProv, env)

	var dbOnce sync.Mutex
	var db *store.DB
	h := &testHarness{
		t:      t,
		tmpDir: tmpDir,
		wsDir:  wsDir,
		dbPath: dbPath,
		env:    env,
	}
	h.deps = Deps{
		Config:    cfgProv,
		Workspace: wsRes,
		Profile:   profile,
		Env:       env,
		Store: func() (*store.DB, error) {
			dbOnce.Lock()
			defer dbOnce.Unlock()
			if db != nil {
				return db, nil
			}
			absDB, err := pathutil.Resolve("", dbPath)
			if err != nil {
				return nil, err
			}
			opened, err := store.Open(absDB, store.CreateIfMissing, store.ServerProfile)
			if err != nil {
				return nil, err
			}
			db = opened
			h.db = opened
			return db, nil
		},
	}
	t.Cleanup(func() {
		dbOnce.Lock()
		defer dbOnce.Unlock()
		if db != nil {
			_ = db.Close()
		}
	})
	return h
}

type pipeClient struct {
	t      *testing.T
	inW    *io.PipeWriter
	outR   *bufio.Reader
	cancel context.CancelFunc
	done   chan struct{}
	nextID int
}

func startPipeServer(t *testing.T, h *testHarness, version string) *pipeClient {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()

	ctx, cancel := context.WithCancel(context.Background())
	srv := mcp.NewServer(mcp.Options{
		Name:      "agy-dart-context",
		Version:   version,
		Profile:   h.deps.Profile,
		Tools:     Tools(h.deps),
		Resources: Resources(version),
		WireCap:   mcp.DefaultWireCap,
	})

	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = srv.ServeStream(ctx, inR, outW)
		_ = outW.Close()
	}()

	pc := &pipeClient{
		t:      t,
		inW:    inW,
		outR:   bufio.NewReader(outR),
		cancel: cancel,
		done:   done,
	}
	t.Cleanup(func() {
		_ = inW.Close()
		cancel()
		<-done
	})
	return pc
}

func (c *pipeClient) call(method string, params any) (map[string]any, string) {
	c.t.Helper()
	c.nextID++
	req := map[string]any{
		"jsonrpc": "2.0",
		"id":      c.nextID,
		"method":  method,
	}
	if params != nil {
		req["params"] = params
	}
	b, err := json.Marshal(req)
	if err != nil {
		c.t.Fatal(err)
	}
	if _, err := c.inW.Write(append(b, '\n')); err != nil {
		c.t.Fatal(err)
	}

	line, err := c.outR.ReadString('\n')
	if err != nil {
		c.t.Fatalf("read response for %s: %v", method, err)
	}
	if len(line) > mcp.DefaultWireCap && method == "tools/call" {
		c.t.Fatalf("tools/call wire frame exceeded %d bytes: got %d", mcp.DefaultWireCap, len(line))
	}
	var resp map[string]any
	if err := json.Unmarshal([]byte(line), &resp); err != nil {
		c.t.Fatalf("unmarshal response for %s: %v\nraw: %s", method, err, line)
	}
	return resp, line
}

func (c *pipeClient) callTool(name string, args map[string]any, meta map[string]any) (map[string]any, map[string]any, string) {
	c.t.Helper()
	params := map[string]any{
		"name":      name,
		"arguments": args,
	}
	if meta != nil {
		params["_meta"] = meta
	}
	resp, rawLine := c.call("tools/call", params)
	res, ok := resp["result"].(map[string]any)
	if !ok {
		c.t.Fatalf("%s returned non-result: %s", name, rawLine)
	}
	if isErr, _ := res["isError"].(bool); isErr {
		c.t.Fatalf("%s returned tool error: %s", name, rawLine)
	}
	content, _ := res["content"].([]any)
	if len(content) == 0 {
		c.t.Fatalf("%s returned empty content: %s", name, rawLine)
	}
	first, _ := content[0].(map[string]any)
	text, _ := first["text"].(string)
	var parsed map[string]any
	if err := json.Unmarshal([]byte(text), &parsed); err != nil {
		c.t.Fatalf("%s text is not valid JSON: %v\ntext: %s", name, err, text)
	}
	return parsed, res, text
}

func TestInitializeToolsListAndResourcesWithAndWithoutUI(t *testing.T) {
	for _, withUI := range []bool{false, true} {
		for _, prof := range []mcp.Profile{mcp.Compact, mcp.Full} {
			name := fmt.Sprintf("ui=%v_profile=%d", withUI, prof)
			t.Run(name, func(t *testing.T) {
				h := newTestHarness(t, prof, nil)
				pc := startPipeServer(t, h, "9.9.9-test")

				initParams := map[string]any{
					"protocolVersion": "2025-03-26",
					"capabilities":    map[string]any{},
				}
				if withUI {
					initParams["capabilities"] = map[string]any{
						"extensions": map[string]any{
							mcp.MCPAppExtensionID: map[string]any{
								"mimeTypes": []string{mcp.MCPAppMIMEType},
							},
						},
					}
				}
				initResp, _ := pc.call("initialize", initParams)
				initRes := initResp["result"].(map[string]any)
				caps := initRes["capabilities"].(map[string]any)
				if withUI {
					if _, ok := caps["resources"]; !ok {
						t.Fatalf("expected resources capability when UI negotiated")
					}
				} else {
					if _, ok := caps["resources"]; ok {
						t.Fatalf("did not expect resources capability without UI")
					}
				}

				listResp, _ := pc.call("tools/list", nil)
				tools := listResp["result"].(map[string]any)["tools"].([]any)
				if len(tools) != 8 {
					t.Fatalf("expected 8 tools, got %d", len(tools))
				}
				expectedOrder := []string{
					"ctx_batch", "ctx_doctor", "ctx_execute", "ctx_index",
					"ctx_purge", "ctx_resume", "ctx_search", "ctx_stats",
				}
				for i, item := range tools {
					tm := item.(map[string]any)
					toolName := tm["name"].(string)
					if toolName != expectedOrder[i] {
						t.Fatalf("tool[%d] = %q, want %q", i, toolName, expectedOrder[i])
					}
					_, hasMeta := tm["_meta"]
					wantUI := withUI && (toolName == "ctx_stats" || toolName == "ctx_doctor")
					if hasMeta != wantUI {
						t.Fatalf("tool %q _meta present=%v, want %v", toolName, hasMeta, wantUI)
					}
					if prof == mcp.Full {
						if _, hasAnn := tm["annotations"]; !hasAnn {
							t.Fatalf("tool %q missing annotations in full profile", toolName)
						}
						schema := tm["inputSchema"].(map[string]any)
						props := schema["properties"].(map[string]any)
						for pk, pv := range props {
							pm := pv.(map[string]any)
							if desc, _ := pm["description"].(string); desc == "" {
								t.Fatalf("full profile tool %q property %q missing description", toolName, pk)
							}
						}
					}
				}

				resListResp, _ := pc.call("resources/list", nil)
				resources := resListResp["result"].(map[string]any)["resources"].([]any)
				if withUI && len(resources) != 1 {
					t.Fatalf("expected 1 resource with UI, got %d", len(resources))
				}
				if !withUI && len(resources) != 0 {
					t.Fatalf("expected 0 resources without UI, got %d", len(resources))
				}

				if withUI {
					readResp, _ := pc.call("resources/read", map[string]any{"uri": MCPAppResourceURI})
					contents := readResp["result"].(map[string]any)["contents"].([]any)
					html := contents[0].(map[string]any)["text"].(string)
					if !strings.Contains(html, "9.9.9-test") {
						t.Fatalf("expected version 9.9.9-test injected into diagnostics.html")
					}
				}
			})
		}
	}
}

func TestResourcesReadOverride(t *testing.T) {
	overridePath := filepath.Join(t.TempDir(), "custom.html")
	if err := os.WriteFile(overridePath, []byte("<html>custom-ui</html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AGY_DART_MCP_APP_HTML", overridePath)

	res := Resources("1.0.0")
	data, err := res[0].Read()
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "<html>custom-ui</html>" {
		t.Fatalf("expected override HTML, got %q", string(data))
	}
}

func TestDoctorMaskedSecretsAndFilterRejections(t *testing.T) {
	h := newTestHarness(t, mcp.Compact, map[string]string{
		"AGY_DART_REMOTE_NOTIFY_TOKEN":  "super-secret-token-value",
		"AGY_DART_REMOTE_NOTIFY_URL":    "https://hooks.example.com/secret",
		"AGY_DART_REMOTE_NOTIFY_TARGET": "chan-123",
	})
	filterDir := filepath.Join(h.wsDir, ".agy-dart")
	if err := os.MkdirAll(filterDir, 0o755); err != nil {
		t.Fatal(err)
	}
	filterJSON := `{"rules":[{"id":"bad-rule","match":"[unclosed","keep":"ok"},{"id":"good-rule","match":"^echo ","keep":"ok"}]}`
	if err := os.WriteFile(filepath.Join(filterDir, "filters.json"), []byte(filterJSON), 0o644); err != nil {
		t.Fatal(err)
	}

	pc := startPipeServer(t, h, "1.0.0")
	pc.call("initialize", map[string]any{
		"protocolVersion": "2025-03-26",
		"capabilities": map[string]any{
			"extensions": map[string]any{
				mcp.MCPAppExtensionID: map[string]any{
					"mimeTypes": []string{mcp.MCPAppMIMEType},
				},
			},
		},
	})

	parsed, rawRes, rawText := pc.callTool("ctx_doctor", map[string]any{"cwd": h.wsDir}, nil)
	if strings.Contains(rawText, "super-secret-token-value") {
		t.Fatalf("secret leaked in ctx_doctor text: %s", rawText)
	}
	if parsed["uiRendered"] != true {
		t.Fatalf("expected uiRendered=true for UI client, got %v", parsed)
	}
	sc, ok := rawRes["structuredContent"].(map[string]any)
	if !ok || sc["kind"] != "ctx_doctor" {
		t.Fatalf("expected structuredContent kind=ctx_doctor, got %v", rawRes["structuredContent"])
	}
	scBytes, _ := json.Marshal(sc)
	if strings.Contains(string(scBytes), "super-secret-token-value") {
		t.Fatalf("secret leaked in structuredContent")
	}
	docMap := sc["doctor"].(map[string]any)
	if !strings.Contains(docMap["dbPath"].(string), filepath.Base(h.dbPath)) {
		t.Fatalf("expected isolated temp dbPath, got %v", docMap["dbPath"])
	}
	pf := sc["projectFilters"].(map[string]any)
	if int(pf["rejectedCount"].(float64)) < 1 {
		t.Fatalf("expected >=1 rejected filter rule, got %v", pf)
	}
}

func TestIndexSearchExecuteBatchResumeStatsPurgeE2E(t *testing.T) {
	h := newTestHarness(t, mcp.Compact, nil)
	pc := startPipeServer(t, h, "1.0.0")
	pc.call("initialize", map[string]any{
		"protocolVersion": "2025-03-26",
		"capabilities": map[string]any{
			"extensions": map[string]any{
				mcp.MCPAppExtensionID: map[string]any{
					"mimeTypes": []string{mcp.MCPAppMIMEType},
				},
			},
		},
	})

	idx1, _, _ := pc.callTool("ctx_index", map[string]any{
		"cwd":     h.wsDir,
		"label":   "arch-notes",
		"content": "# Section One\nPorter stemming and quantum_flux_token_alpha.\n\n# Section Two\n中文測試與細節。\n",
	}, nil)
	srcID := idx1["sourceId"].(string)
	if srcID == "" {
		t.Fatalf("expected non-empty sourceId")
	}

	sampleFile := filepath.Join(h.wsDir, "doc.md")
	if err := os.WriteFile(sampleFile, []byte("# File Doc\nindexed_from_local_file\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	idxFile, _, _ := pc.callTool("ctx_index", map[string]any{
		"cwd":  h.wsDir,
		"path": "doc.md",
	}, nil)
	if idxFile["sourceId"].(string) == "" {
		t.Fatalf("expected sourceId for file index")
	}

	ssrfResp, _ := pc.call("tools/call", map[string]any{
		"name":      "ctx_index",
		"arguments": map[string]any{"cwd": h.wsDir, "url": "http://127.0.0.1:8080/secret"},
	})
	if isErr, _ := ssrfResp["result"].(map[string]any)["isError"].(bool); !isErr {
		t.Fatalf("expected SSRF private URL to be blocked")
	}

	srch1, _, _ := pc.callTool("ctx_search", map[string]any{
		"cwd":     h.wsDir,
		"queries": []string{"quantum_flux_token_alpha"},
	}, nil)
	if int(srch1["returned"].(float64)) < 1 {
		t.Fatalf("expected Porter search hit, got %v", srch1)
	}
	srchCJK, _, _ := pc.callTool("ctx_search", map[string]any{
		"cwd":     h.wsDir,
		"queries": []string{"中文測試"},
	}, nil)
	if int(srchCJK["returned"].(float64)) < 1 {
		t.Fatalf("expected CJK trigram hit, got %v", srchCJK)
	}
	win, _, _ := pc.callTool("ctx_search", map[string]any{
		"cwd":           h.wsDir,
		"sourceId":      srcID,
		"ord":           0,
		"contextChunks": 1,
	}, nil)
	if win["mode"] != "chunk_window" || win["found"] != true {
		t.Fatalf("expected chunk_window found=true, got %v", win)
	}

	var rows []map[string]any
	for i := 0; i < 120; i++ {
		st := 200
		if i == 55 {
			st = 502
		}
		rows = append(rows, map[string]any{
			"id":      i,
			"service": "gateway",
			"status":  st,
			"payload": strings.Repeat("x", 120),
		})
	}
	bigJSON, _ := json.Marshal(rows)
	jsonFile := filepath.Join(h.wsDir, "data.json")
	if err := os.WriteFile(jsonFile, bigJSON, 0o644); err != nil {
		t.Fatal(err)
	}
	execRes, _, execRaw := pc.callTool("ctx_execute", map[string]any{
		"cwd":      h.wsDir,
		"intent":   "emit large json",
		"language": "shell",
		"code":     fmt.Sprintf("cat %q", jsonFile),
	}, nil)
	if !strings.HasPrefix(execRaw, `{"executionReceipt":"`) {
		t.Fatalf("expected executionReceipt as FIRST JSON key, got: %.80s", execRaw)
	}
	if execRes["crushedJson"] != true {
		t.Fatalf("expected crushedJson=true for large JSON output, got %v", execRes)
	}
	var crushedCheck map[string]any
	if err := json.Unmarshal([]byte(execRes["output"].(string)), &crushedCheck); err != nil {
		t.Fatalf("crushed output is not valid JSON: %v", err)
	}
	if crushedCheck["_crushed"] != true {
		t.Fatalf("expected _crushed=true in crushed output")
	}

	execMeta, _, _ := pc.callTool("ctx_execute", map[string]any{
		"cwd":       h.wsDir,
		"language":  "shell",
		"code":      "echo host_wins_test",
		"sessionId": "arg-session-ignored",
	}, map[string]any{
		"conversationId": "host-conv-winner",
	})
	if _, hasReceipt := execMeta["executionReceipt"]; hasReceipt {
		t.Fatalf("named host session should not emit anonymous executionReceipt")
	}

	batchRes, _, _ := pc.callTool("ctx_batch", map[string]any{
		"cwd":      h.wsDir,
		"commands": []string{"echo alpha_batch_one", "echo beta_batch_two"},
		"queries":  []string{"beta_batch_two"},
	}, nil)
	if int(batchRes["commandsRun"].(float64)) != 2 {
		t.Fatalf("expected commandsRun=2, got %v", batchRes)
	}
	if !strings.Contains(batchRes["content"].(string), "beta_batch_two") {
		t.Fatalf("expected batch query hit, got %v", batchRes["content"])
	}

	resumeFull, _, _ := pc.callTool("ctx_resume", map[string]any{
		"cwd": h.wsDir,
	}, nil)
	events := resumeFull["recentEvents"].([]any)
	if len(events) == 0 {
		t.Fatalf("expected recentEvents in ctx_resume")
	}
	firstSeq := int64(events[0].(map[string]any)["seq"].(float64))
	resumeSeq, _, _ := pc.callTool("ctx_resume", map[string]any{
		"cwd": h.wsDir,
		"seq": firstSeq,
	}, nil)
	if resumeSeq["event"] == nil {
		t.Fatalf("expected event for seq=%d", firstSeq)
	}

	statsRes, statsRawRes, _ := pc.callTool("ctx_stats", map[string]any{
		"cwd": h.wsDir,
	}, nil)
	if statsRes["uiRendered"] != true {
		t.Fatalf("expected uiRendered=true on ctx_stats")
	}
	sc := statsRawRes["structuredContent"].(map[string]any)
	if sc["kind"] != "ctx_stats" {
		t.Fatalf("expected structuredContent kind=ctx_stats, got %v", sc["kind"])
	}

	purgeRes, _, _ := pc.callTool("ctx_purge", map[string]any{
		"cwd":   h.wsDir,
		"scope": "session",
	}, nil)
	if purgeRes["ok"] != true || purgeRes["purged"] != "session" {
		t.Fatalf("unexpected purge result: %v", purgeRes)
	}
}

func TestCrushJSONAndShedReplyWireBudget(t *testing.T) {
	var lines []string
	for i := 0; i < 30; i++ {
		lines = append(lines, fmt.Sprintf(`{"idx":%d,"level":"%s","msg":"%s"}`, i, func() string {
			if i == 14 {
				return "error"
			}
			return "info"
		}(), strings.Repeat("d", 100)))
	}
	crushed, ok := CrushJSON(strings.Join(lines, "\n"), 1200)
	if !ok || !crushed.Crushed || len(crushed.Text) > 1200 {
		t.Fatalf("CrushJSON JSONL failed: ok=%v len=%d", ok, len(crushed.Text))
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(crushed.Text), &parsed); err != nil {
		t.Fatalf("crushed JSONL not valid JSON: %v", err)
	}
	if parsed["format"] != "jsonl" {
		t.Fatalf("expected format=jsonl, got %v", parsed["format"])
	}

	sr := newShedReply(stablejson.Ordered{
		{Key: "executionReceipt", Value: "0123456789abcdef0123456789abcdef"},
		{Key: "sessionId", Value: "workspace:abc"},
		{Key: "sourceId", Value: "src-123"},
		{Key: "crushedJson", Value: true},
		{Key: "rawBytes", Value: 50000},
		{Key: "returnedBytes", Value: 20000},
		{Key: "output", Value: strings.Repeat(`{"a":"`+strings.Repeat("z", 200)+`"}`, 1)},
		{Key: "recentEvents", Value: []string{"e1", "e2", "e3"}},
		{Key: "sessionCheckpoint", Value: &store.SessionCheckpoint{
			Worktree:          "/tmp/ws",
			ModifiedFiles:     []string{"a.go", "b.go", "c.go", "d.go", "e.go", "f.go"},
			ModifiedFileCount: 6,
		}},
		{Key: "userConstraints", Value: []string{strings.Repeat("rule-", 100), strings.Repeat("rule2-", 100)}},
	})
	sr.structured = json.RawMessage(`{"kind":"ctx_doctor","huge":"` + strings.Repeat("x", 5000) + `"}`)
	sr.structuredKind = "ctx_doctor"

	payload := sr.Fit(utf8cap.Budget(1200))
	if utf8cap.EscapedLen(payload.Text) > 1200 {
		t.Fatalf("shedReply exceeded budget: %d > 1200", utf8cap.EscapedLen(payload.Text))
	}
	if !strings.HasPrefix(payload.Text, `{"executionReceipt":"0123456789abcdef0123456789abcdef"`) {
		t.Fatalf("expected executionReceipt first after shedding, got: %.80s", payload.Text)
	}
	var outObj map[string]any
	if err := json.Unmarshal([]byte(payload.Text), &outObj); err != nil {
		t.Fatalf("shedReply output is not valid JSON: %v\n%s", err, payload.Text)
	}
	if outStr, ok := outObj["output"].(string); ok {
		var outJSON map[string]any
		if err := json.Unmarshal([]byte(outStr), &outJSON); err != nil {
			t.Fatalf("shed crushedJson output field is not valid JSON: %v\n%s", err, outStr)
		}
	}

	if !isAnonymousSession(identity.AnonymousSession(t.TempDir())) {
		t.Fatalf("expected AnonymousSession to be classified as anonymous")
	}
}

func TestResumeSearchPaginationExpandAndNegativeControls(t *testing.T) {
	base := t.TempDir()
	wsDir := filepath.Join(base, "ws-main")
	realBase, _ := pathutil.Real(pathutil.Abs(base))
	t.Logf("logicalTempRoot=%q realTempRoot=%q", base, realBase)
	otherWs := filepath.Join(base, "ws-other")
	brain := filepath.Join(base, "brain")
	sid := identity.ConvID("conv-b1-2")
	logsDir := filepath.Join(brain, string(sid), ".system_generated", "logs")
	if err := os.MkdirAll(wsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(otherWs, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(logsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wsDir, "manual.txt"), []byte("header\nOLDNATIVE42 body line\nfooter\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(otherWs, "other.txt"), []byte("OTHER_WS_LEAK_OLDNATIVE42\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	rows := []map[string]any{
		{"type": "USER_INPUT", "step_index": 0, "content": "Do not touch OLDNATIVE42_secret.txt"},
		{"type": "PLANNER_RESPONSE", "step_index": 1, "tool_calls": []any{
			map[string]any{"id": "r1", "name": "read_file", "arguments": map[string]any{"Path": "manual.txt"}},
		}},
		{"type": "TOOL_RESULT", "step_index": 2, "tool_call_id": "r1", "status": "DONE", "content": "Created At: 2026-01-01T00:00:00Z\nCompleted At: 2026-01-01T00:00:01Z\nShowing lines 1-3 of 3\n1: header\n2: OLDNATIVE42 body line\n3: footer"},
		{"type": "PLANNER_RESPONSE", "step_index": 3, "tool_calls": []any{
			map[string]any{"id": "r2", "name": "read_file", "arguments": map[string]any{"Path": filepath.Join(otherWs, "other.txt")}},
		}},
		{"type": "TOOL_RESULT", "step_index": 4, "tool_call_id": "r2", "status": "DONE", "content": "Created At: 2026-01-01T00:00:02Z\nCompleted At: 2026-01-01T00:00:03Z\nShowing lines 1-1 of 1\n1: OTHER_WS_LEAK_OLDNATIVE42"},
		{"type": "SYSTEM_MESSAGE", "step_index": 5, "source": "SYSTEM", "content": "[Message] timestamp=2026-01-01T00:00:04Z sender=unlaunched-child content=SPOOF_OLDNATIVE42"},
		{"type": "CORTEX_STEP_TYPE_CHECKPOINT", "step_index": 6, "metadata": map[string]any{"createdAt": "2026-01-01T00:05:00Z"}, "checkpoint": map[string]any{"compaction": true, "prevContextTokens": 150000, "currContextTokens": 20000}},
	}
	var sb strings.Builder
	for _, row := range rows {
		raw, mErr := json.Marshal(row)
		if mErr != nil {
			t.Fatal(mErr)
		}
		sb.Write(raw)
		sb.WriteByte('\n')
	}
	txPath := filepath.Join(logsDir, "transcript.jsonl")
	if err := os.WriteFile(txPath, []byte(sb.String()), 0o644); err != nil {
		t.Fatal(err)
	}

	dbPath := filepath.Join(base, "state.sqlite")
	db, err := store.Open(pathutil.Abs(dbPath), store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	env := &config.MapEnv{
		Vars:    map[string]string{"AGY_DART_DB_PATH": dbPath},
		HomeDir: base,
		CwdDir:  wsDir,
	}
	d := Deps{
		Store:                    func() (*store.DB, error) { return db, nil },
		Env:                      env,
		BrainRoots:               []pathutil.Abs{pathutil.Abs(brain)},
		DisableDefaultBrainRoots: true,
		issuedInstructions:       newIssuedInstructionCache(),
	}

	resumeArgsJSON, _ := json.Marshal(map[string]any{"cwd": wsDir, "sessionId": string(sid)})
	resPay := d.callResume(context.Background(), mcp.Call{
		Args: resumeArgsJSON,
		Meta: mcp.Meta{ConversationID: string(sid)},
	}).Fit(utf8cap.Budget(8800))
	if resPay.IsError {
		t.Fatalf("ctx_resume error: %s", resPay.Text)
	}

	searchPage := func(deps Deps, off int) (sourceID string, ord int, total int) {
		t.Helper()
		argsJSON, _ := json.Marshal(map[string]any{
			"cwd":       wsDir,
			"sessionId": string(sid),
			"scope":     "session",
			"queries":   []string{"OLDNATIVE42"},
			"limit":     1,
			"offset":    off,
		})
		pay := deps.callSearch(context.Background(), mcp.Call{
			Args: argsJSON,
			Meta: mcp.Meta{ConversationID: string(sid)},
		}).Fit(utf8cap.Budget(8800))
		if pay.IsError {
			t.Fatalf("ctx_search offset=%d error: %s", off, pay.Text)
		}
		if strings.Contains(pay.Text, "OTHER_WS_LEAK_OLDNATIVE42") || strings.Contains(pay.Text, "SPOOF_OLDNATIVE42") {
			t.Fatalf("negative control leaked in search output (offset=%d): %s", off, pay.Text)
		}
		var doc struct {
			TotalMatches int `json:"totalMatches"`
			Returned     int `json:"returned"`
			Hits         []struct {
				SourceID string `json:"sourceId"`
				Ord      int    `json:"ord"`
			} `json:"hits"`
		}
		if err := json.Unmarshal([]byte(pay.Text), &doc); err != nil {
			t.Fatalf("unmarshal search offset=%d: %v (%s)", off, err, pay.Text)
		}
		if doc.Returned != 1 || len(doc.Hits) != 1 {
			t.Fatalf("expected 1 hit at offset=%d, got returned=%d hits=%d (%s)", off, doc.Returned, len(doc.Hits), pay.Text)
		}
		return doc.Hits[0].SourceID, doc.Hits[0].Ord, doc.TotalMatches
	}

	src0, ord0, total0 := searchPage(d, 0)
	src1, ord1, total1 := searchPage(d, 1)
	if total0 < 2 || total1 < 2 {
		t.Fatalf("expected totalMatches >= 2, got %d and %d", total0, total1)
	}
	if src0 == src1 && ord0 == ord1 {
		t.Fatalf("expected distinct hits at offset 0 vs 1, both returned %s ord=%d", src0, ord0)
	}

	_ = db.Close()
	db2, err := store.Open(pathutil.Abs(dbPath), store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		t.Fatalf("reopen db: %v", err)
	}
	defer db2.Close()

	d2 := Deps{
		Store:                    func() (*store.DB, error) { return db2, nil },
		Env:                      env,
		BrainRoots:               []pathutil.Abs{pathutil.Abs(brain)},
		DisableDefaultBrainRoots: true,
		issuedInstructions:       newIssuedInstructionCache(),
	}

	for _, hit := range []struct {
		sourceID string
		ord      int
	}{
		{src0, ord0},
		{src1, ord1},
	} {
		expJSON, _ := json.Marshal(map[string]any{
			"cwd":       wsDir,
			"sessionId": string(sid),
			"scope":     "session",
			"sourceId":  hit.sourceID,
			"ord":       hit.ord,
		})
		expPay := d2.callSearch(context.Background(), mcp.Call{
			Args: expJSON,
			Meta: mcp.Meta{ConversationID: string(sid)},
		}).Fit(utf8cap.Budget(8800))
		if expPay.IsError {
			t.Fatalf("expand %s ord=%d error: %s", hit.sourceID, hit.ord, expPay.Text)
		}
		var expDoc struct {
			Found  bool          `json:"found"`
			Chunks []store.Chunk `json:"chunks"`
		}
		if err := json.Unmarshal([]byte(expPay.Text), &expDoc); err != nil {
			t.Fatalf("unmarshal expand: %v (%s)", err, expPay.Text)
		}
		if !expDoc.Found || len(expDoc.Chunks) == 0 || !strings.Contains(expDoc.Chunks[0].Body, "OLDNATIVE42") {
			t.Fatalf("expected found=true with OLDNATIVE42 body for %s ord=%d, got %s", hit.sourceID, hit.ord, expPay.Text)
		}
	}
}

func TestReadHistoryShortPathAndSymlinkRoot(t *testing.T) {
	base := t.TempDir()
	realWs := filepath.Join(base, "real-ws")
	linkWs := filepath.Join(base, "linked-ws")
	outside := filepath.Join(base, "outside")
	brain := filepath.Join(base, "brain")
	sid := identity.ConvID("conv-r3-b1-01")
	logsDir := filepath.Join(brain, string(sid), ".system_generated", "logs")
	for _, d := range []string{realWs, outside, logsDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(realWs, "manual.txt"), []byte("line1\nSHORTPATH_BODY_TEST\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("OUTSIDE_SECRET_TEST\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	makeLink := func(link, target string) {
		t.Helper()
		if err := os.Symlink(target, link); err == nil {
			return
		}
		if runtime.GOOS == "windows" {
			if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err == nil {
				return
			} else {
				t.Skipf("symlink and junction unavailable: %v (%s)", err, string(out))
			}
		}
		t.Skip("symlink unavailable")
	}
	makeLink(linkWs, realWs)
	makeLink(filepath.Join(realWs, "escape-link"), outside)
	t.Logf("logicalRoot=%q realRoot=%q", linkWs, realWs)

	if vis := rhVisibleTargets([]string{"escape-link/secret.txt"}, linkWs, nil); len(vis) != 0 {
		t.Fatalf("expected internal escape link to be blocked, got %v", vis)
	}
	if vis := rhVisibleTargets([]string{"manual.txt"}, linkWs, nil); len(vis) != 1 || vis[0] != "manual.txt" {
		t.Fatalf("expected manual.txt visible under linked workspace root, got %v", vis)
	}

	txPath := filepath.Join(logsDir, "transcript.jsonl")
	txLines := strings.Join([]string{
		`{"type":"USER_INPUT","step_index":0,"content":"Always enforce SHORTPATH_RULE_TEST."}`,
		`{"type":"PLANNER_RESPONSE","step_index":1,"tool_calls":[{"id":"r1","name":"read_file","arguments":{"Path":"manual.txt"}}]}`,
		`{"type":"TOOL_RESULT","step_index":2,"tool_call_id":"r1","status":"DONE","content":"Showing lines 1-2 of 2\n1: line1\n2: SHORTPATH_BODY_TEST"}`,
		`{"type":"CHECKPOINT","step_index":3,"compacted":true,"created_at":"2026-12-17T00:01:00Z"}`,
	}, "\n") + "\n"
	if err := os.WriteFile(txPath, []byte(txLines), 0o644); err != nil {
		t.Fatal(err)
	}

	dbPath := filepath.Join(base, "state.sqlite")
	db, err := store.Open(pathutil.Abs(dbPath), store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	d := Deps{
		Store: func() (*store.DB, error) { return db, nil },
		Env: &config.MapEnv{
			Vars:    map[string]string{"AGY_DART_DB_PATH": dbPath},
			HomeDir: base,
			CwdDir:  linkWs,
		},
		BrainRoots:               []pathutil.Abs{pathutil.Abs(brain)},
		DisableDefaultBrainRoots: true,
		issuedInstructions:       newIssuedInstructionCache(),
	}

	searchJSON, _ := json.Marshal(map[string]any{
		"cwd":       linkWs,
		"sessionId": string(sid),
		"scope":     "session",
		"queries":   []string{"SHORTPATH_BODY_TEST", "SHORTPATH_RULE_TEST"},
	})
	pay := d.callSearch(context.Background(), mcp.Call{
		Args: searchJSON,
		Meta: mcp.Meta{ConversationID: string(sid)},
	}).Fit(utf8cap.Budget(8800))
	if pay.IsError {
		t.Fatalf("ctx_search error: %s", pay.Text)
	}
	if !strings.Contains(pay.Text, "read-history:") || !strings.Contains(pay.Text, "user-instructions:") {
		t.Fatalf("expected both read-history and user-instructions hits under symlink/junction root, got: %s", pay.Text)
	}
}

func TestCtxSearchWindowsNTFSJunctionBypassBlocked(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows NTFS directory junction test")
	}

	base := t.TempDir()
	realWs := filepath.Join(base, "real-ws")
	linkWs := filepath.Join(base, "linked-ws")
	outside := filepath.Join(base, "outside")
	subDir := filepath.Join(realWs, "sub")
	brain := filepath.Join(base, "brain")
	sid := identity.ConvID("conv-r3-junc-01")
	logsDir := filepath.Join(brain, string(sid), ".system_generated", "logs")
	for _, d := range []string{realWs, subDir, outside, logsDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(realWs, "manual.txt"), []byte("line1\nMANUAL_JUNC_BODY\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("OUTSIDE_SECRET_JUNC\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	mkJunction := func(link, target string) {
		t.Helper()
		if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
			t.Skipf("mklink /J unavailable: %v (%s)", err, string(out))
		}
	}
	mkJunction(linkWs, realWs)
	mkJunction(filepath.Join(realWs, "top-junc"), outside)
	mkJunction(filepath.Join(subDir, "nested-junc"), outside)

	for _, blocked := range []string{"top-junc/secret.txt", "sub/nested-junc/secret.txt", "sub/nested-junc/deleted.txt"} {
		if vis := rhVisibleTargets([]string{blocked}, realWs, nil); len(vis) != 0 {
			t.Fatalf("expected junction path %q blocked under realWs, got %v", blocked, vis)
		}
		if vis := rhVisibleTargets([]string{blocked}, linkWs, nil); len(vis) != 0 {
			t.Fatalf("expected junction path %q blocked under linkWs, got %v", blocked, vis)
		}
	}
	if vis := rhVisibleTargets([]string{"manual.txt"}, linkWs, nil); len(vis) != 1 || vis[0] != "manual.txt" {
		t.Fatalf("expected manual.txt visible under junction root, got %v", vis)
	}

	txPath := filepath.Join(logsDir, "transcript.jsonl")
	txLines := strings.Join([]string{
		`{"type":"USER_INPUT","step_index":0,"content":"Always enforce MANUAL_JUNC_RULE."}`,
		`{"type":"PLANNER_RESPONSE","step_index":1,"tool_calls":[{"id":"r1","name":"read_file","arguments":{"Path":"top-junc/secret.txt"}}]}`,
		`{"type":"TOOL_RESULT","step_index":2,"tool_call_id":"r1","status":"DONE","content":"Showing lines 1-1 of 1\n1: OUTSIDE_SECRET_JUNC"}`,
		`{"type":"PLANNER_RESPONSE","step_index":3,"tool_calls":[{"id":"r2","name":"read_file","arguments":{"Path":"sub/nested-junc/secret.txt"}}]}`,
		`{"type":"TOOL_RESULT","step_index":4,"tool_call_id":"r2","status":"DONE","content":"Showing lines 1-1 of 1\n1: OUTSIDE_SECRET_JUNC"}`,
		`{"type":"PLANNER_RESPONSE","step_index":5,"tool_calls":[{"id":"r3","name":"read_file","arguments":{"Path":"sub/nested-junc/deleted.txt"}}]}`,
		`{"type":"TOOL_RESULT","step_index":6,"tool_call_id":"r3","status":"DONE","content":"Showing lines 1-1 of 1\n1: DELETED_JUNC_BODY"}`,
		`{"type":"PLANNER_RESPONSE","step_index":7,"tool_calls":[{"id":"r4","name":"read_file","arguments":{"Path":"manual.txt"}}]}`,
		`{"type":"TOOL_RESULT","step_index":8,"tool_call_id":"r4","status":"DONE","content":"Showing lines 1-2 of 2\n1: line1\n2: MANUAL_JUNC_BODY"}`,
		`{"type":"CHECKPOINT","step_index":9,"compacted":true,"created_at":"2026-12-17T00:01:00Z"}`,
	}, "\n") + "\n"
	if err := os.WriteFile(txPath, []byte(txLines), 0o644); err != nil {
		t.Fatal(err)
	}

	dbPath := filepath.Join(base, "state.sqlite")
	db, err := store.Open(pathutil.Abs(dbPath), store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	d := Deps{
		Store: func() (*store.DB, error) { return db, nil },
		Env: &config.MapEnv{
			Vars:    map[string]string{"AGY_DART_DB_PATH": dbPath},
			HomeDir: base,
			CwdDir:  linkWs,
		},
		BrainRoots:               []pathutil.Abs{pathutil.Abs(brain)},
		DisableDefaultBrainRoots: true,
		issuedInstructions:       newIssuedInstructionCache(),
	}

	blockedJSON, _ := json.Marshal(map[string]any{
		"cwd":       linkWs,
		"sessionId": string(sid),
		"scope":     "session",
		"queries":   []string{"OUTSIDE_SECRET_JUNC", "DELETED_JUNC_BODY"},
	})
	blockedPay := d.callSearch(context.Background(), mcp.Call{
		Args: blockedJSON,
		Meta: mcp.Meta{ConversationID: string(sid)},
	}).Fit(utf8cap.Budget(8800))
	if blockedPay.IsError {
		t.Fatalf("ctx_search error: %s", blockedPay.Text)
	}
	var blockedRes struct {
		TotalMatches int `json:"totalMatches"`
	}
	if err := json.Unmarshal([]byte(blockedPay.Text), &blockedRes); err != nil {
		t.Fatalf("unmarshal blocked search response: %v (%s)", err, blockedPay.Text)
	}
	if blockedRes.TotalMatches != 0 {
		t.Fatalf("expected totalMatches == 0 for junction targets, got %d (%s)", blockedRes.TotalMatches, blockedPay.Text)
	}

	allowedJSON, _ := json.Marshal(map[string]any{
		"cwd":       linkWs,
		"sessionId": string(sid),
		"scope":     "session",
		"queries":   []string{"MANUAL_JUNC_BODY", "MANUAL_JUNC_RULE"},
	})
	allowedPay := d.callSearch(context.Background(), mcp.Call{
		Args: allowedJSON,
		Meta: mcp.Meta{ConversationID: string(sid)},
	}).Fit(utf8cap.Budget(8800))
	if allowedPay.IsError {
		t.Fatalf("ctx_search error: %s", allowedPay.Text)
	}
	var allowedRes struct {
		TotalMatches int `json:"totalMatches"`
	}
	if err := json.Unmarshal([]byte(allowedPay.Text), &allowedRes); err != nil {
		t.Fatalf("unmarshal allowed search response: %v (%s)", err, allowedPay.Text)
	}
	if allowedRes.TotalMatches != 2 {
		t.Fatalf("expected totalMatches == 2 under junction workspace root, got %d (%s)", allowedRes.TotalMatches, allowedPay.Text)
	}
}
