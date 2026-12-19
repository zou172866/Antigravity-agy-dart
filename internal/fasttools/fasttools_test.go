package fasttools_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agy-dart/internal/config"
	"agy-dart/internal/fasttools"
	"agy-dart/internal/identity"
	"agy-dart/internal/index"
	"agy-dart/internal/mcp"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/proc"
	"agy-dart/internal/store"
	"agy-dart/internal/utf8cap"
	"agy-dart/internal/workspace"
)

type rootsHandlerResult struct {
	roots []string
}

type pipeClient struct {
	t          *testing.T
	inW        *io.PipeWriter
	outR       *bufio.Reader
	outRC      io.Closer
	doneCh     chan int
	nextID     int
	rootsCalls int
	onRoots    func(callIdx int) rootsHandlerResult
}

func startTestMCP(t *testing.T, profile mcp.Profile, deps fasttools.Deps) *pipeClient {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	doneCh := make(chan int, 1)

	tools := fasttools.Tools(deps)
	go func() {
		code := mcp.Serve(context.Background(), proc.Stdio{
			In:  inR,
			Out: outW,
		}, mcp.Options{
			Name:    "agy-dart_fast",
			Version: "test",
			Profile: profile,
			Tools:   tools,
		})
		_ = outW.Close()
		doneCh <- code
	}()

	pc := &pipeClient{
		t:      t,
		inW:    inW,
		outR:   bufio.NewReader(outR),
		outRC:  outR,
		doneCh: doneCh,
	}
	t.Cleanup(func() {
		_ = inW.Close()
		_ = outR.Close()
		<-doneCh
	})
	return pc
}

func (c *pipeClient) call(method string, params any) (json.RawMessage, int) {
	c.t.Helper()
	c.nextID++
	reqID := c.nextID
	req := map[string]any{
		"jsonrpc": "2.0",
		"id":      reqID,
		"method":  method,
		"params":  params,
	}
	b, err := json.Marshal(req)
	if err != nil {
		c.t.Fatalf("marshal request: %v", err)
	}
	if _, err := c.inW.Write(append(b, '\n')); err != nil {
		c.t.Fatalf("write request: %v", err)
	}
	for {
		line, err := c.outR.ReadBytes('\n')
		if err != nil {
			c.t.Fatalf("read response: %v", err)
		}
		trimmed := bytes.TrimSpace(line)
		var peek struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		if json.Unmarshal(trimmed, &peek) == nil && peek.Method == "roots/list" {
			c.rootsCalls++
			var roots []string
			if c.onRoots != nil {
				roots = c.onRoots(c.rootsCalls).roots
			}
			if roots == nil {
				roots = []string{}
			}
			rootObjs := make([]map[string]any, 0, len(roots))
			for _, u := range roots {
				rootObjs = append(rootObjs, map[string]any{"uri": u})
			}
			reply, _ := json.Marshal(map[string]any{
				"jsonrpc": "2.0",
				"id":      peek.ID,
				"result":  map[string]any{"roots": rootObjs},
			})
			_, _ = c.inW.Write(append(reply, '\n'))
			continue
		}
		return json.RawMessage(trimmed), len(trimmed)
	}
}

func (c *pipeClient) callTool(name string, args any) (text string, isError bool, wireBytes int) {
	c.t.Helper()
	raw, n := c.call("tools/call", map[string]any{
		"name":      name,
		"arguments": args,
		"_meta": map[string]any{
			"sessionId": "test-session",
		},
	})
	if n > utf8cap.MaxWireBytes {
		c.t.Fatalf("wire frame for %s exceeded %d bytes: got %d", name, utf8cap.MaxWireBytes, n)
	}
	var resp struct {
		Error *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
		Result struct {
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
			IsError bool `json:"isError"`
		} `json:"result"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		c.t.Fatalf("unmarshal tool response: %v\nraw: %s", err, string(raw))
	}
	if resp.Error != nil {
		c.t.Fatalf("unexpected JSON-RPC error for %s: %d %s", name, resp.Error.Code, resp.Error.Message)
	}
	if len(resp.Result.Content) > 0 {
		text = resp.Result.Content[0].Text
	}
	return text, resp.Result.IsError, n
}

func openTestStore(t *testing.T, dir string) func() (*store.DB, error) {
	t.Helper()
	dbAbs, err := pathutil.Resolve("", filepath.Join(dir, ".agy-test-context.db"))
	if err != nil {
		t.Fatalf("resolve db path: %v", err)
	}
	db, err := store.Open(dbAbs, store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		t.Fatalf("open test store: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return func() (*store.DB, error) { return db, nil }
}

func TestInitializeAndToolsListProfiles(t *testing.T) {
	for _, profile := range []mcp.Profile{mcp.Compact, mcp.Full} {
		name := "compact"
		if profile == mcp.Full {
			name = "full"
		}
		t.Run(name, func(t *testing.T) {
			pc := startTestMCP(t, profile, fasttools.Deps{})
			initRaw, _ := pc.call("initialize", map[string]any{
				"protocolVersion": "2025-03-26",
				"capabilities":    map[string]any{},
				"clientInfo":      map[string]any{"name": "test", "version": "1.0"},
			})
			if !strings.Contains(string(initRaw), "agy-dart_fast") {
				t.Fatalf("expected serverInfo name in initialize response: %s", string(initRaw))
			}

			list1, _ := pc.call("tools/list", map[string]any{})
			list2, _ := pc.call("tools/list", map[string]any{})

			var env1, env2 struct {
				Result json.RawMessage `json:"result"`
			}
			if err := json.Unmarshal(list1, &env1); err != nil {
				t.Fatalf("unmarshal list1: %v", err)
			}
			if err := json.Unmarshal(list2, &env2); err != nil {
				t.Fatalf("unmarshal list2: %v", err)
			}
			h1 := sha256.Sum256(env1.Result)
			h2 := sha256.Sum256(env2.Result)
			if h1 != h2 {
				t.Fatalf("tools/list result not deterministic: %s != %s", hex.EncodeToString(h1[:]), hex.EncodeToString(h2[:]))
			}

			var parsed struct {
				Result struct {
					Tools []struct {
						Name        string          `json:"name"`
						Annotations json.RawMessage `json:"annotations"`
						InputSchema struct {
							Properties map[string]map[string]any `json:"properties"`
							Required   []string                  `json:"required"`
						} `json:"inputSchema"`
					} `json:"tools"`
				} `json:"result"`
			}
			if err := json.Unmarshal(list1, &parsed); err != nil {
				t.Fatalf("unmarshal tools/list: %v", err)
			}
			if len(parsed.Result.Tools) != 4 {
				t.Fatalf("expected 4 tools, got %d", len(parsed.Result.Tools))
			}
			wantOrder := []string{"apply_edits", "batch_search", "read_slices", "run_checks"}
			for i, want := range wantOrder {
				got := parsed.Result.Tools[i]
				if got.Name != want {
					t.Fatalf("tool[%d] = %q, want %q", i, got.Name, want)
				}
				for _, r := range got.InputSchema.Required {
					if r == "toolSummary" {
						t.Fatalf("%s must not declare host-injected toolSummary in inputSchema.required", got.Name)
					}
				}
				if profile == mcp.Full {
					if len(got.Annotations) == 0 {
						t.Fatalf("%s missing annotations in full profile", got.Name)
					}
					for propName, prop := range got.InputSchema.Properties {
						if desc, _ := prop["description"].(string); desc == "" {
							t.Fatalf("%s.%s missing description in full profile", got.Name, propName)
						}
					}
				} else if len(got.Annotations) != 0 {
					t.Fatalf("%s should omit annotations in compact profile", got.Name)
				}
			}
		})
	}
}

func TestEndToEndFastToolsWorkflow(t *testing.T) {
	wsDir := t.TempDir()
	dbDir := t.TempDir()
	storeFn := openTestStore(t, dbDir)

	if err := os.WriteFile(filepath.Join(wsDir, "main.go"), []byte(
		"package main\n\nfunc Hello() string {\n\treturn \"world\"\n}\n\nfunc Helper() int {\n\treturn 42\n}\n",
	), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wsDir, "notes.txt"), []byte(
		"alpha line\nbeta MATCH_ME line\ngamma line\n",
	), 0o644); err != nil {
		t.Fatal(err)
	}
	var bigLines strings.Builder
	for i := 0; i < 400; i++ {
		fmt.Fprintf(&bigLines, "line %03d GIANT_MATCH_TOKEN_%03d padding_text_for_wire_budget_test\n", i, i)
	}
	if err := os.WriteFile(filepath.Join(wsDir, "giant.txt"), []byte(bigLines.String()), 0o644); err != nil {
		t.Fatal(err)
	}

	pool := index.NewPool(4, index.DefaultFullBudgetBytes)
	cache := fasttools.NewSearchCache()
	pc := startTestMCP(t, mcp.Compact, fasttools.Deps{
		Pool:  pool,
		Store: storeFn,
		Cache: cache,
	})

	txt, isErr, _ := pc.callTool("batch_search", map[string]any{
		"cwd":         wsDir,
		"toolSummary": "Search test workspace",
		"queries": []map[string]any{
			{"type": "text", "pattern": "MATCH_ME"},
			{"type": "glob", "pattern": "*.go", "outputMode": "files_with_matches"},
			{"type": "fuzzy", "pattern": "main"},
		},
	})
	if isErr {
		t.Fatalf("batch_search failed: %s", txt)
	}
	if !strings.Contains(txt, "## Query 1 [text] MATCH_ME") || !strings.Contains(txt, "notes.txt") || !strings.Contains(txt, "main.go") {
		t.Fatalf("unexpected batch_search output:\n%s", txt)
	}

	giantTxt, isErr, wireN := pc.callTool("batch_search", map[string]any{
		"cwd":         wsDir,
		"maxChars":    30000,
		"toolSummary": "Giant search cap check",
		"queries": []map[string]any{
			{"type": "text", "pattern": "GIANT_MATCH_TOKEN_", "maxResults": 200},
		},
	})
	if isErr || wireN > utf8cap.MaxWireBytes || !strings.Contains(giantTxt, "GIANT_MATCH_TOKEN_000") {
		t.Fatalf("giant batch_search failed or exceeded cap (isErr=%v, wire=%d)", isErr, wireN)
	}

	sliceTxt, isErr, _ := pc.callTool("read_slices", map[string]any{
		"cwd":         wsDir,
		"toolSummary": "Outline and slice files",
		"outlines":    []string{"main.go"},
		"lineRanges":  []string{"notes.txt:1-2"},
	})
	if isErr {
		t.Fatalf("read_slices failed: %s", sliceTxt)
	}
	if !strings.Contains(sliceTxt, "Hello") || !strings.Contains(sliceTxt, "alpha line") {
		t.Fatalf("unexpected read_slices output:\n%s", sliceTxt)
	}
	sliceTxt2, isErr, _ := pc.callTool("read_slices", map[string]any{
		"cwd":         wsDir,
		"toolSummary": "Re-outline cached file",
		"outlines":    []string{"main.go"},
	})
	if isErr || !strings.Contains(sliceTxt2, "Helper") {
		t.Fatalf("cached read_slices failed: %s", sliceTxt2)
	}

	corruptTxt, isErr, _ := pc.callTool("apply_edits", map[string]any{
		"cwd":         wsDir,
		"toolSummary": "Corrupted edits test",
		"edits":       []any{},
	})
	if !isErr || !strings.Contains(corruptTxt, "HOST_SERIALIZATION_CORRUPTION") {
		t.Fatalf("expected HOST_SERIALIZATION_CORRUPTION, got (isErr=%v): %s", isErr, corruptTxt)
	}

	rbTxt, isErr, _ := pc.callTool("apply_edits", map[string]any{
		"cwd":         wsDir,
		"toolSummary": "Rollback test",
		"edits": []map[string]any{
			{"path": "created.txt", "create": "hello\n"},
			{"path": "notes.txt", "hunks": []map[string]any{{"target": "NON_EXISTENT_TARGET", "replacement": "x"}}},
		},
	})
	if !isErr || !strings.Contains(rbTxt, "Atomic edit aborted") {
		t.Fatalf("expected atomic abort, got (isErr=%v): %s", isErr, rbTxt)
	}
	if _, err := os.Stat(filepath.Join(wsDir, "created.txt")); !os.IsNotExist(err) {
		t.Fatalf("created.txt should not exist after atomic abort")
	}

	editTxt, isErr, _ := pc.callTool("apply_edits", map[string]any{
		"cwd":         wsDir,
		"toolSummary": "Atomic edit with verify",
		"edits": []map[string]any{
			{"path": "created.txt", "create": "hello\n"},
			{"path": "notes.txt", "hunks": []map[string]any{{"target": "MATCH_ME", "replacement": "UPDATED_ME"}}},
		},
		"verify": "echo VERIFY_OK",
	})
	if isErr {
		t.Fatalf("apply_edits failed: %s", editTxt)
	}
	if !strings.Contains(editTxt, "Applied edits to 2 file(s)") || !strings.Contains(editTxt, "Verify [PASS") || !strings.Contains(editTxt, "VERIFY_OK") {
		t.Fatalf("unexpected apply_edits output:\n%s", editTxt)
	}

	chkTxt, isErr, _ := pc.callTool("run_checks", map[string]any{
		"cwd":         wsDir,
		"toolSummary": "Run parallel checks",
		"commands": []any{
			map[string]any{"name": "ok-check", "command": "echo CHECK_PASS"},
			map[string]any{"name": "fail-check", "command": "echo Error: boom && exit 1"},
		},
	})
	if isErr {
		t.Fatalf("run_checks returned protocol error: %s", chkTxt)
	}
	if !strings.Contains(chkTxt, "Checks: 1/2 passed, 1 failed") || !strings.Contains(chkTxt, "[PASS") || !strings.Contains(chkTxt, "[FAIL (exit 1)") {
		t.Fatalf("unexpected run_checks output:\n%s", chkTxt)
	}

	db, _ := storeFn()
	cp, err := db.Checkpoint(identity.SessionID("test-session"))
	if err != nil {
		t.Fatalf("Checkpoint query failed: %v", err)
	}
	if cp.ModifiedFileCount < 2 || cp.LastTest == nil || cp.LastTest.Outcome != "fail" {
		t.Fatalf("unexpected checkpoint state: %+v", cp)
	}
}

func TestRunChecksBudgetExhaustedSkipsRemaining(t *testing.T) {
	wsDir := t.TempDir()
	pc := startTestMCP(t, mcp.Compact, fasttools.Deps{
		Budget: 100 * time.Millisecond,
	})
	txt, isErr, _ := pc.callTool("run_checks", map[string]any{
		"cwd":         wsDir,
		"toolSummary": "Budget skip check",
		"concurrency": 1,
		"commands": []any{
			map[string]any{"name": "slow", "command": "ping -n 2 127.0.0.1 >nul || sleep 1"},
			map[string]any{"name": "never-runs", "command": "echo SHOULD_SKIP"},
		},
	})
	if isErr {
		t.Fatalf("run_checks failed: %s", txt)
	}
	if !strings.Contains(txt, "## [SKIPPED] never-runs") {
		t.Fatalf("expected [SKIPPED] for second command when budget exhausted, got:\n%s", txt)
	}
}

func TestApplyEditsRejectsUnconfirmedRoot(t *testing.T) {
	res := workspace.NewResolver(nil, nil)
	pc := startTestMCP(t, mcp.Compact, fasttools.Deps{
		Workspace: res,
	})
	txt, isErr, _ := pc.callTool("apply_edits", map[string]any{
		"toolSummary": "Unconfirmed root test",
		"edits": []map[string]any{
			{"path": "foo.txt", "create": "x"},
		},
	})
	if !isErr || !strings.Contains(txt, "workspace root could not be confirmed") {
		t.Fatalf("expected unconfirmed root error, got (isErr=%v): %s", isErr, txt)
	}
}

func TestBatchSearchCacheWithIndexedOver512Files(t *testing.T) {
	wsDir := t.TempDir()
	for i := 0; i < 600; i++ {
		name := fmt.Sprintf("f_%03d.txt", i)
		content := fmt.Sprintf("line %d common_token\n", i)
		if i == 599 {
			content = "UNIQUE_600_TOK initial\n"
		}
		if err := os.WriteFile(filepath.Join(wsDir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	res := workspace.NewResolver(nil, nil)
	root, _, err := res.Root(context.Background(), wsDir, nil)
	if err != nil {
		t.Fatal(err)
	}
	pool := index.NewPool(4, index.DefaultFullBudgetBytes)
	ws, err := pool.GetOrBuild(root.Real())
	if err != nil {
		t.Fatal(err)
	}
	cache := fasttools.NewSearchCache()
	pc := startTestMCP(t, mcp.Compact, fasttools.Deps{
		Workspace: res,
		Pool:      pool,
		Cache:     cache,
	})

	txt1, isErr, _ := pc.callTool("batch_search", map[string]any{
		"cwd":         wsDir,
		"toolSummary": "Search >512 files first",
		"queries":     []map[string]any{{"type": "text", "pattern": "UNIQUE_600_TOK"}},
	})
	if isErr || !strings.Contains(txt1, "f_599.txt") {
		t.Fatalf("first batch_search failed: isErr=%v txt=%s", isErr, txt1)
	}

	txt2, isErr, _ := pc.callTool("batch_search", map[string]any{
		"cwd":         wsDir,
		"toolSummary": "Search >512 files cached",
		"queries":     []map[string]any{{"type": "text", "pattern": "UNIQUE_600_TOK"}},
	})
	if isErr || txt2 != txt1 {
		t.Fatalf("second batch_search mismatch: isErr=%v txt2=%s", isErr, txt2)
	}

	if err := os.WriteFile(filepath.Join(wsDir, "f_599.txt"), []byte("UNIQUE_600_TOK updated_after_edit\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	txt3, isErr, _ := pc.callTool("batch_search", map[string]any{
		"cwd":         wsDir,
		"toolSummary": "Search >512 files after edit",
		"queries":     []map[string]any{{"type": "text", "pattern": "UNIQUE_600_TOK"}},
	})
	if isErr || !strings.Contains(txt3, "updated_after_edit") || ws.Generation() < 2 {
		t.Fatalf("expected cache invalidation via generation bump (gen=%d): isErr=%v txt=%s", ws.Generation(), isErr, txt3)
	}
}

func TestBatchSearchCacheAfterPoolLRUEvictionAndRebuild(t *testing.T) {
	mkWs := func(content string) (string, pathutil.Abs) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		res := workspace.NewResolver(nil, nil)
		root, _, err := res.Root(context.Background(), dir, nil)
		if err != nil {
			t.Fatal(err)
		}
		return dir, root.Real()
	}

	targetDir, targetRoot := mkWs("alpha_evict_tok initial\n")
	_, sib1Root := mkWs("sib1 filler\n")
	_, sib2Root := mkWs("sib2 filler\n")

	pool := index.NewPool(2, index.DefaultFullBudgetBytes)
	ws1, err := pool.GetOrBuild(targetRoot)
	if err != nil {
		t.Fatal(err)
	}
	cache := fasttools.NewSearchCache()
	pc := startTestMCP(t, mcp.Compact, fasttools.Deps{
		Pool:  pool,
		Cache: cache,
	})

	txt1, isErr, _ := pc.callTool("batch_search", map[string]any{
		"cwd":         targetDir,
		"toolSummary": "Warm cache before LRU eviction",
		"queries":     []map[string]any{{"type": "text", "pattern": "alpha_evict_tok"}},
	})
	if isErr || !strings.Contains(txt1, "alpha_evict_tok initial") {
		t.Fatalf("expected initial match before eviction: isErr=%v txt=%s", isErr, txt1)
	}

	if _, err := pool.GetOrBuild(sib1Root); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.GetOrBuild(sib2Root); err != nil {
		t.Fatal(err)
	}
	if pool.Get(targetRoot) != nil {
		t.Fatal("expected target workspace to be evicted from 2-slot Pool")
	}

	if err := os.WriteFile(filepath.Join(targetDir, "a.txt"), []byte("beta_evict_tok updated\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	ws2, err := pool.GetOrBuild(targetRoot)
	if err != nil {
		t.Fatal(err)
	}
	if ws2 == ws1 {
		t.Fatal("expected rebuilt workspace instance after eviction")
	}

	txt2, isErr, _ := pc.callTool("batch_search", map[string]any{
		"cwd":         targetDir,
		"toolSummary": "Search after LRU eviction and rebuild",
		"queries":     []map[string]any{{"type": "text", "pattern": "alpha_evict_tok"}},
	})
	if isErr {
		t.Fatalf("batch_search after rebuild failed: %s", txt2)
	}
	if strings.Contains(txt2, "alpha_evict_tok initial") || !strings.Contains(txt2, "(no matches)") {
		t.Fatalf("stale pre-eviction SearchCache hit after rebuild (ws1.gen=%d, ws2.gen=%d):\n%s", ws1.Generation(), ws2.Generation(), txt2)
	}

	txt3, isErr, _ := pc.callTool("batch_search", map[string]any{
		"cwd":         targetDir,
		"toolSummary": "Verify updated content after rebuild",
		"queries":     []map[string]any{{"type": "text", "pattern": "beta_evict_tok"}},
	})
	if isErr || !strings.Contains(txt3, "beta_evict_tok updated") {
		t.Fatalf("expected updated content after rebuild: isErr=%v txt=%s", isErr, txt3)
	}
}

func toFileURI(dir string) string {
	slash := filepath.ToSlash(dir)
	if !strings.HasPrefix(slash, "/") {
		slash = "/" + slash
	}
	return "file://" + slash
}

func (c *pipeClient) readToolResponseExpectOK(name string) string {
	c.t.Helper()
	for {
		line, err := c.outR.ReadBytes('\n')
		if err != nil {
			c.t.Fatalf("read response for %s: %v", name, err)
		}
		trimmed := bytes.TrimSpace(line)
		var peek struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		if json.Unmarshal(trimmed, &peek) == nil && peek.Method == "roots/list" {
			c.rootsCalls++
			var roots []string
			if c.onRoots != nil {
				roots = c.onRoots(c.rootsCalls).roots
			}
			if roots == nil {
				roots = []string{}
			}
			rootObjs := make([]map[string]any, 0, len(roots))
			for _, u := range roots {
				rootObjs = append(rootObjs, map[string]any{"uri": u})
			}
			reply, _ := json.Marshal(map[string]any{
				"jsonrpc": "2.0",
				"id":      peek.ID,
				"result":  map[string]any{"roots": rootObjs},
			})
			_, _ = c.inW.Write(append(reply, '\n'))
			continue
		}
		var resp struct {
			Error *struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
			Result struct {
				Content []struct {
					Text string `json:"text"`
				} `json:"content"`
				IsError bool `json:"isError"`
			} `json:"result"`
		}
		if err := json.Unmarshal(trimmed, &resp); err != nil {
			c.t.Fatalf("unmarshal response for %s: %v\nraw: %s", name, err, string(trimmed))
		}
		if resp.Error != nil {
			c.t.Fatalf("unexpected JSON-RPC error for %s: %d %s", name, resp.Error.Code, resp.Error.Message)
		}
		if resp.Result.IsError {
			txt := ""
			if len(resp.Result.Content) > 0 {
				txt = resp.Result.Content[0].Text
			}
			c.t.Fatalf("unexpected tool error for %s: %s", name, txt)
		}
		if len(resp.Result.Content) > 0 {
			return resp.Result.Content[0].Text
		}
		return ""
	}
}

func TestMCPApplyEditsBatchArrayListChangedSameWriteZeroStaleWrites(t *testing.T) {
	pluginBase := t.TempDir()
	pluginCwd := filepath.Join(pluginBase, ".gemini", "config", "plugins", "agy-dart")
	if err := os.MkdirAll(pluginCwd, 0o755); err != nil {
		t.Fatal(err)
	}
	projectA := t.TempDir()
	projectB := t.TempDir()

	env := config.MapEnv{
		Vars:    map[string]string{},
		HomeDir: t.TempDir(),
		CwdDir:  pluginCwd,
	}
	res := workspace.NewResolver(config.NewProvider(env), env)
	pc := startTestMCP(t, mcp.Compact, fasttools.Deps{
		Workspace: res,
	})

	currentRoot := projectB
	pc.onRoots = func(_ int) rootsHandlerResult {
		return rootsHandlerResult{roots: []string{toFileURI(currentRoot)}}
	}

	pc.call("initialize", map[string]any{
		"protocolVersion": "2025-03-26",
		"capabilities":    map[string]any{"roots": map[string]any{"listChanged": true}},
	})

	_, isErr, _ := pc.callTool("apply_edits", map[string]any{
		"toolSummary": "Prime cache with projectB",
		"edits":       []map[string]any{{"path": "prime.txt", "create": "b\n"}},
	})
	if isErr {
		t.Fatalf("priming apply_edits failed")
	}

	for i := 0; i < 100; i++ {
		var prevRoot string
		if i%2 == 0 {
			currentRoot = projectA
			prevRoot = projectB
		} else {
			currentRoot = projectB
			prevRoot = projectA
		}
		fileName := fmt.Sprintf("batch_iter_%03d.txt", i)

		batchNotifBytes, _ := json.Marshal([]map[string]any{{
			"jsonrpc": "2.0",
			"method":  "notifications/roots/list_changed",
		}})
		pc.nextID++
		callBytes, _ := json.Marshal(map[string]any{
			"jsonrpc": "2.0",
			"id":      pc.nextID,
			"method":  "tools/call",
			"params": map[string]any{
				"name": "apply_edits",
				"arguments": map[string]any{
					"toolSummary": "Batch array pipelined list_changed edit",
					"edits":       []map[string]any{{"path": fileName, "create": "ok\n"}},
				},
			},
		})
		var combined bytes.Buffer
		combined.Write(batchNotifBytes)
		combined.WriteByte('\n')
		combined.Write(callBytes)
		combined.WriteByte('\n')
		if _, err := pc.inW.Write(combined.Bytes()); err != nil {
			t.Fatalf("write batch pipelined frame iter %d: %v", i, err)
		}

		_ = pc.readToolResponseExpectOK("apply_edits")

		if _, err := os.Stat(filepath.Join(prevRoot, fileName)); err == nil {
			t.Fatalf("iter %d: stale write occurred to old root %s/%s after batch-array list_changed", i, prevRoot, fileName)
		}
		if data, err := os.ReadFile(filepath.Join(currentRoot, fileName)); err != nil || string(data) != "ok\n" {
			t.Fatalf("iter %d: expected write to %s/%s, err=%v data=%q", i, currentRoot, fileName, err, string(data))
		}
	}
}

func TestMCPProjectSwitchReadsAndEditsNewRootWithoutTouchingOldRoot(t *testing.T) {
	pluginBase := t.TempDir()
	pluginCwd := filepath.Join(pluginBase, ".gemini", "config", "plugins", "agy-dart")
	if err := os.MkdirAll(pluginCwd, 0o755); err != nil {
		t.Fatal(err)
	}
	projectA := t.TempDir()
	projectB := t.TempDir()

	if err := os.WriteFile(filepath.Join(projectA, "marker.txt"), []byte("FROM_A\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projectB, "marker.txt"), []byte("FROM_B\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	env := config.MapEnv{
		Vars:    map[string]string{},
		HomeDir: t.TempDir(),
		CwdDir:  pluginCwd,
	}
	res := workspace.NewResolver(config.NewProvider(env), env)
	pc := startTestMCP(t, mcp.Compact, fasttools.Deps{
		Workspace: res,
	})

	currentRoot := projectA
	pc.onRoots = func(_ int) rootsHandlerResult {
		return rootsHandlerResult{roots: []string{toFileURI(currentRoot)}}
	}

	pc.call("initialize", map[string]any{
		"protocolVersion": "2025-03-26",
		"capabilities":    map[string]any{"roots": map[string]any{"listChanged": true}},
	})

	txtA, isErr, _ := pc.callTool("read_slices", map[string]any{
		"toolSummary": "Read marker in project A",
		"lineRanges":  []string{"marker.txt:1-5"},
	})
	if isErr || !strings.Contains(txtA, "FROM_A") {
		t.Fatalf("expected FROM_A from project A, isErr=%v txt=%s", isErr, txtA)
	}

	currentRoot = projectB
	notif, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"method":  "notifications/roots/list_changed",
	})
	if _, err := pc.inW.Write(append(notif, '\n')); err != nil {
		t.Fatalf("write roots/list_changed: %v", err)
	}

	txtB, isErr, _ := pc.callTool("read_slices", map[string]any{
		"toolSummary": "Read marker in project B",
		"lineRanges":  []string{"marker.txt:1-5"},
	})
	if isErr || !strings.Contains(txtB, "FROM_B") || strings.Contains(txtB, "FROM_A") {
		t.Fatalf("expected FROM_B from project B after switch, isErr=%v txt=%s", isErr, txtB)
	}

	_, isErr, _ = pc.callTool("apply_edits", map[string]any{
		"toolSummary": "Create disposable file in B",
		"edits":       []map[string]any{{"path": "disposable_b.txt", "create": "only_in_b\n"}},
	})
	if isErr {
		t.Fatalf("apply_edits in B failed")
	}
	if _, err := os.Stat(filepath.Join(projectA, "disposable_b.txt")); err == nil {
		t.Fatalf("stale write leaked into project A")
	}
	if dataA, err := os.ReadFile(filepath.Join(projectA, "marker.txt")); err != nil || string(dataA) != "FROM_A\n" {
		t.Fatalf("project A marker.txt was altered: err=%v data=%q", err, string(dataA))
	}
	if dataB, err := os.ReadFile(filepath.Join(projectB, "disposable_b.txt")); err != nil || string(dataB) != "only_in_b\n" {
		t.Fatalf("expected disposable_b.txt in project B, err=%v data=%q", err, string(dataB))
	}
}
