package contexttools

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"agy-dart/internal/config"
	"agy-dart/internal/filters"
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
	crushed, ok := filters.CrushJSON(strings.Join(lines, "\n"), 1200)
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

func TestShedReplyPreservesRecoveryPriorityUnderWireCap(t *testing.T) {
	bigEvents := make([]string, 40)
	for i := range bigEvents {
		bigEvents[i] = fmt.Sprintf("event-%02d-%s", i, strings.Repeat("e", 180))
	}
	bigSources := make([]string, 20)
	for i := range bigSources {
		bigSources[i] = fmt.Sprintf("source-%02d-%s", i, strings.Repeat("s", 160))
	}
	sr := newShedReply(stablejson.Ordered{
		{Key: "sessionId", Value: "conv-shed-priority"},
		{Key: "sessionCheckpoint", Value: &store.SessionCheckpoint{
			Worktree:          "/tmp/ws",
			ModifiedFiles:     []string{"a.go", "b.go"},
			ModifiedFileCount: 2,
		}},
		{Key: "recentSources", Value: bigSources},
		{Key: "recentEvents", Value: bigEvents},
		{Key: "userConstraints", Value: []string{"Never violate wire budget"}},
		{Key: "activeSkills", Value: []resumeActiveSkill{{Path: ".agents/skills/foo/SKILL.md", LastReadStep: 12}}},
		{Key: "hotFiles", Value: []resumeHotFile{{Path: "internal/app.go", Role: "edited", LineRange: "L1-L40", DiskStatus: "OK"}}},
	})

	payload := sr.Fit(utf8cap.Budget(8800))
	if utf8cap.EscapedLen(payload.Text) > 8800 {
		t.Fatalf("wire frame exceeded 8800 B: %d", utf8cap.EscapedLen(payload.Text))
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(payload.Text), &parsed); err != nil {
		t.Fatalf("shed output invalid JSON: %v", err)
	}
	if _, ok := parsed["userConstraints"]; !ok {
		t.Fatalf("expected userConstraints preserved: %s", payload.Text)
	}
	if skills, ok := parsed["activeSkills"].([]any); !ok || len(skills) != 1 {
		t.Fatalf("expected activeSkills preserved ahead of recentEvents/recentSources: %s", payload.Text)
	}
	if hot, ok := parsed["hotFiles"].([]any); !ok || len(hot) != 1 {
		t.Fatalf("expected hotFiles preserved ahead of recentEvents/recentSources: %s", payload.Text)
	}
}

func TestContextToolsFailFastInsidePluginDirAndResolveSQLiteFallback(t *testing.T) {
	tmpDir := t.TempDir()
	pluginCwd := filepath.Join(tmpDir, ".gemini", "config", "plugins", "agy-dart")
	if err := os.MkdirAll(pluginCwd, 0o755); err != nil {
		t.Fatal(err)
	}
	dbPath := pathutil.Abs(filepath.Join(tmpDir, "context.db"))

	env := config.MapEnv{
		Vars: map[string]string{
			"HOME":             tmpDir,
			"USERPROFILE":      tmpDir,
			"AGY_DART_DB_PATH": string(dbPath),
		},
		HomeDir: tmpDir,
		CwdDir:  pluginCwd,
	}
	cfgProv := config.NewProvider(env)
	wsRes := workspace.NewResolver(cfgProv, env)
	wsRes.SetExistingStore(func() (*store.DB, error) {
		return store.Open(dbPath, store.MustExist, store.ServerProfile)
	})

	var storeDB *store.DB
	defer func() {
		if storeDB != nil {
			_ = storeDB.Close()
		}
	}()
	deps := Deps{
		Config:    cfgProv,
		Workspace: wsRes,
		Profile:   mcp.Compact,
		Env:       env,
		Store: func() (*store.DB, error) {
			if storeDB != nil {
				return storeDB, nil
			}
			opened, err := store.Open(dbPath, store.CreateIfMissing, store.ServerProfile)
			if err != nil {
				return nil, err
			}
			storeDB = opened
			return storeDB, nil
		},
	}

	// Zero active workspaces and no DB -> fail fast inside plugin dir, without creating DB.
	var doctorTool mcp.Tool
	for _, tl := range Tools(deps) {
		if tl.Name == "ctx_doctor" {
			doctorTool = tl
			break
		}
	}
	reply := doctorTool.Call(context.Background(), mcp.Call{Args: json.RawMessage(`{}`)})
	payload := reply.Fit(utf8cap.MaxWireBytes)
	if !payload.IsError || !strings.Contains(payload.Text, "inside plugin directory") || !strings.Contains(payload.Text, "'cwd'") {
		t.Fatalf("expected ctx_doctor fail-fast inside plugin dir, got: %+v", payload)
	}
	if _, statErr := os.Stat(string(dbPath)); !os.IsNotExist(statErr) {
		t.Fatalf("0-SQLite invariant violated in contexttools: DB file created (statErr=%v)", statErr)
	}

	// Create DB with session workspace for explicit meta ConversationID -> resolves cleanly.
	db, err := deps.Store()
	if err != nil {
		t.Fatal(err)
	}

	wsDir := t.TempDir()
	active := true
	if err := store.SetMeta(db.Q, store.KeySessionWorkspace("conv-ctx-1"), store.SessionWorkspace{
		Cwd:       wsDir,
		Active:    &active,
		UpdatedTs: time.Now().UnixMilli(),
	}); err != nil {
		t.Fatal(err)
	}
	wsRes.SetExistingStore(func() (*store.DB, error) { return db, nil })

	replyOK := doctorTool.Call(context.Background(), mcp.Call{
		Args: json.RawMessage(`{}`),
		Meta: mcp.Meta{ConversationID: "conv-ctx-1"},
	})
	payloadOK := replyOK.Fit(utf8cap.MaxWireBytes)
	if payloadOK.IsError {
		t.Fatalf("expected ctx_doctor to resolve via session workspace, got error: %+v", payloadOK)
	}
}
