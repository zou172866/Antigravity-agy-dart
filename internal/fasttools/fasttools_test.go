package fasttools_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"golang.org/x/text/encoding/simplifiedchinese"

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
	err   *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	}
	delay time.Duration
}

type pipeClient struct {
	t          *testing.T
	inW        *io.PipeWriter
	outR       *bufio.Reader
	outRC      io.Closer
	doneCh     chan int
	nextID     int
	rootsCalls int
	onRoots    func(callNum int) rootsHandlerResult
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
			var replyPayload map[string]any
			if c.onRoots != nil {
				res := c.onRoots(c.rootsCalls)
				if res.delay > 0 {
					time.Sleep(res.delay)
				}
				if res.err != nil {
					replyPayload = map[string]any{
						"jsonrpc": "2.0",
						"id":      peek.ID,
						"error":   res.err,
					}
				} else {
					items := make([]map[string]string, 0, len(res.roots))
					for _, r := range res.roots {
						items = append(items, map[string]string{"uri": r})
					}
					replyPayload = map[string]any{
						"jsonrpc": "2.0",
						"id":      peek.ID,
						"result":  map[string]any{"roots": items},
					}
				}
			} else {
				replyPayload = map[string]any{
					"jsonrpc": "2.0",
					"id":      peek.ID,
					"result":  map[string]any{"roots": []any{}},
				}
			}
			reply, _ := json.Marshal(replyPayload)
			_, _ = c.inW.Write(append(reply, '\n'))
			continue
		}
		return json.RawMessage(trimmed), len(trimmed)
	}
}

func (c *pipeClient) notify(method string, params any) {
	c.t.Helper()
	msg := map[string]any{
		"jsonrpc": "2.0",
		"method":  method,
	}
	if params != nil {
		msg["params"] = params
	}
	b, err := json.Marshal(msg)
	if err != nil {
		c.t.Fatalf("marshal notification: %v", err)
	}
	if _, err := c.inW.Write(append(b, '\n')); err != nil {
		c.t.Fatalf("write notification: %v", err)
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

func TestReadSlicesAndSearchNonUTF8Encoding(t *testing.T) {
	wsDir := t.TempDir()

	encodeUTF16LE := func(s string) []byte {
		u := utf16.Encode([]rune(s))
		b := make([]byte, 2+len(u)*2)
		b[0], b[1] = 0xFF, 0xFE
		for i, v := range u {
			binary.LittleEndian.PutUint16(b[2+i*2:], v)
		}
		return b
	}

	if err := os.WriteFile(filepath.Join(wsDir, "u16.go"), encodeUTF16LE("package demo\n\nfunc U16Func() {\n\t// 中文注释\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gbContent := "package demo\n\nfunc GbFunc() string {\n\treturn \"你好世界\"\n}\n"
	gbBytes, err := simplifiedchinese.GB18030.NewEncoder().Bytes([]byte(gbContent))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wsDir, "gb.go"), gbBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wsDir, "corrupt.txt"), []byte{0xFF, 0x80, 0xFE, '\n'}, 0o644); err != nil {
		t.Fatal(err)
	}

	pc := startTestMCP(t, mcp.Compact, fasttools.Deps{
		Workspace: workspace.NewResolver(nil, nil),
		Cache:     fasttools.NewSearchCache(),
	})

	txt, isErr, _ := pc.callTool("read_slices", map[string]any{
		"cwd":         wsDir,
		"toolSummary": "Read UTF-16 and GB18030 slices",
		"outlines":    []string{"u16.go", "gb.go"},
		"lineRanges":  []string{"u16.go:3-5", "gb.go:3-5"},
	})
	if isErr {
		t.Fatalf("read_slices failed: %s", txt)
	}
	for _, want := range []string{
		"u16.go (5 lines) [encoding: utf-16le, read-only]",
		"gb.go (5 lines) [encoding: gb18030, read-only]",
		"U16Func",
		"GbFunc",
		"// 中文注释",
		"你好世界",
	} {
		if !strings.Contains(txt, want) {
			t.Fatalf("expected %q in read_slices output:\n%s", want, txt)
		}
	}

	txtCached, isErr, _ := pc.callTool("read_slices", map[string]any{
		"cwd":         wsDir,
		"toolSummary": "Re-read cached GB18030 slice",
		"outlines":    []string{"gb.go"},
		"lineRanges":  []string{"gb.go:1-4"},
	})
	if isErr || !strings.Contains(txtCached, "[encoding: gb18030, read-only]") {
		t.Fatalf("expected cached [encoding: gb18030, read-only] label, got isErr=%v\n%s", isErr, txtCached)
	}

	badTxt, _, _ := pc.callTool("read_slices", map[string]any{
		"cwd":         wsDir,
		"toolSummary": "Read corrupt encoding",
		"lineRanges":  []string{"corrupt.txt:1-1"},
	})
	if !strings.Contains(badTxt, "unsupported non-UTF-8 text encoding") {
		t.Fatalf("expected unsupported non-UTF-8 text encoding error, got:\n%s", badTxt)
	}

	srchTxt, isErr, _ := pc.callTool("batch_search", map[string]any{
		"cwd":         wsDir,
		"toolSummary": "Search non-UTF-8 files",
		"queries": []map[string]any{
			{"type": "text", "pattern": "中文注释"},
			{"type": "text", "pattern": "你好世界"},
		},
	})
	if isErr {
		t.Fatalf("batch_search failed: %s", srchTxt)
	}
	if !strings.Contains(srchTxt, "u16.go [encoding: utf-16le, read-only]") || !strings.Contains(srchTxt, "gb.go [encoding: gb18030, read-only]") {
		t.Fatalf("expected encoding labels in batch_search:\n%s", srchTxt)
	}
}

func TestSmartSearchSymbolEnclosingAndRelated(t *testing.T) {
	wsDir := t.TempDir()
	writeF := func(rel, content string) {
		t.Helper()
		abs := filepath.Join(wsDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(abs, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	writeF("src/dep.ts", "export function helperDep(): number {\n  return 7;\n}\n")
	writeF("src/core.ts", strings.Join([]string{
		`import { helperDep } from "./dep";`,
		"",
		"export function computeScore(x: number): number {",
		"  const base = helperDep();",
		"  // computeScore comment mention",
		"  return base + x;",
		"}",
	}, "\n")+"\n")
	writeF("src/consumer.ts", strings.Join([]string{
		`import { computeScore } from "./core";`,
		"",
		"export function runConsumer(): number {",
		"  return computeScore(3);",
		"}",
	}, "\n")+"\n")
	writeF("src/core.test.ts", strings.Join([]string{
		`import { computeScore } from "./core";`,
		"computeScore(10);",
	}, "\n")+"\n")

	var bigGo strings.Builder
	bigGo.WriteString("package demo\n\nfunc BigBlock() int {\n")
	for i := 1; i <= 50; i++ {
		if i == 25 {
			bigGo.WriteString("\treturn computeScoreFallback()\n")
		} else {
			fmt.Fprintf(&bigGo, "\t_ = %d\n", i)
		}
	}
	bigGo.WriteString("}\n")
	writeF("big.go", bigGo.String())

	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", wsDir}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
		}
	}
	runGit("init")
	runGit("config", "user.email", "test@example.com")
	runGit("config", "user.name", "Test")
	runGit("add", "src/core.ts", "src/dep.ts", "src/consumer.ts")
	runGit("commit", "-m", "initial commit")

	pool := index.NewPool(4, index.DefaultFullBudgetBytes)
	pc := startTestMCP(t, mcp.Compact, fasttools.Deps{
		Workspace: workspace.NewResolver(nil, nil),
		Pool:      pool,
		Cache:     fasttools.NewSearchCache(),
	})

	symTxt, isErr, wireN := pc.callTool("batch_search", map[string]any{
		"cwd":         wsDir,
		"toolSummary": "Symbol search computeScore",
		"queries": []map[string]any{
			{"type": "symbol", "pattern": "computeScore", "maxResults": 3},
		},
	})
	if isErr || wireN > utf8cap.MaxWireBytes {
		t.Fatalf("symbol search failed (isErr=%v wire=%d): %s", isErr, wireN, symTxt)
	}
	defIdx := strings.Index(symTxt, "[definitions]")
	impIdx := strings.Index(symTxt, "[exports/imports]")
	if defIdx < 0 || impIdx < 0 || defIdx > impIdx {
		t.Fatalf("expected [definitions] before [exports/imports], got:\n%s", symTxt)
	}
	if !strings.Contains(symTxt, "export function computeScore") {
		t.Fatalf("expected definition line in symbol output:\n%s", symTxt)
	}

	encTxt, isErr, wireN := pc.callTool("batch_search", map[string]any{
		"cwd":         wsDir,
		"toolSummary": "Enclosing block search",
		"queries": []map[string]any{
			{"type": "text", "pattern": "helperDep", "enclosing": true},
			{"type": "text", "pattern": "computeScoreFallback", "enclosing": true},
		},
	})
	if isErr || wireN > utf8cap.MaxWireBytes {
		t.Fatalf("enclosing search failed (isErr=%v wire=%d): %s", isErr, wireN, encTxt)
	}
	if !strings.Contains(encTxt, "[function computeScore L3-L7]") || !strings.Contains(encTxt, "> 4:   const base = helperDep();") {
		t.Fatalf("expected TS enclosing block with hit marker, got:\n%s", encTxt)
	}
	if !strings.Contains(encTxt, "[function BigBlock L3-L54]") || !strings.Contains(encTxt, "  ...") {
		t.Fatalf("expected bounded >40-line Go enclosing block with ellipsis, got:\n%s", encTxt)
	}

	relTxt, isErr, wireN := pc.callTool("batch_search", map[string]any{
		"cwd":         wsDir,
		"toolSummary": "Related files for core.ts",
		"queries": []map[string]any{
			{"type": "related", "pattern": "src/core.ts"},
		},
	})
	if isErr || wireN > utf8cap.MaxWireBytes {
		t.Fatalf("related search failed (isErr=%v wire=%d): %s", isErr, wireN, relTxt)
	}
	for _, want := range []string{
		"Imports:\n  src/dep.ts",
		"Imported by:",
		"src/consumer.ts",
		"Tests:\n  src/core.test.ts",
		"Git co-change:",
		"src/dep.ts (1/1)",
	} {
		if !strings.Contains(relTxt, want) {
			t.Fatalf("expected %q in related output:\n%s", want, relTxt)
		}
	}

	var manyUsages strings.Builder
	for i := 0; i < 210; i++ {
		fmt.Fprintf(&manyUsages, "call(orphanSym_%d, orphanSym)\n", i)
	}
	writeF("src/many_usages.ts", manyUsages.String())
	if _, err := pool.GetOrBuild(pathutil.Abs(wsDir)); err == nil {
		_ = pool.Invalidate(pathutil.Abs(wsDir), nil)
	}
	capTxt, isErr, _ := pc.callTool("batch_search", map[string]any{
		"cwd":         wsDir,
		"toolSummary": "Symbol 200-match cap and count mode",
		"queries": []map[string]any{
			{"type": "symbol", "pattern": "orphanSym", "maxResults": 5},
			{"type": "symbol", "pattern": "computeScore", "outputMode": "count"},
		},
	})
	if isErr {
		t.Fatalf("symbol cap/count search failed: %s", capTxt)
	}
	if !strings.Contains(capTxt, "200-match cap reached with 0 definitions found") || !strings.Contains(capTxt, "src/core.ts: 2 matching lines") {
		t.Fatalf("expected 200-match cap note and count summary, got:\n%s", capTxt)
	}

	t.Setenv("AGY_DART_SENSITIVE_FILE_GUARD", "deny")
	nonGitDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(nonGitDir, "a.go"), []byte("package p\nfunc A() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nonGitDir, ".env"), []byte("SECRET=1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	nonGitRel, _, _ := pc.callTool("batch_search", map[string]any{
		"cwd":         nonGitDir,
		"toolSummary": "Related in non-git and sensitive check",
		"queries": []map[string]any{
			{"type": "related", "pattern": "a.go"},
			{"type": "related", "pattern": ".env"},
		},
	})
	if !strings.Contains(nonGitRel, "Git co-change: (none)") || !strings.Contains(nonGitRel, "sensitive file denied") {
		t.Fatalf("unexpected non-git / sensitive related output:\n%s", nonGitRel)
	}
}

func TestFastToolsFailFastInsidePluginDirAndResolveSQLiteFallback(t *testing.T) {
	pluginBase := t.TempDir()
	pluginCwd := filepath.Join(pluginBase, ".gemini", "config", "plugins", "agy-dart")
	if err := os.MkdirAll(pluginCwd, 0o755); err != nil {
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

	cases := []struct {
		tool string
		args map[string]any
	}{
		{
			tool: "batch_search",
			args: map[string]any{
				"toolSummary": "Search inside plugin guard",
				"queries":     []map[string]any{{"type": "text", "pattern": "hello"}},
			},
		},
		{
			tool: "read_slices",
			args: map[string]any{
				"toolSummary": "Read inside plugin guard",
				"outlines":    []string{"README.md"},
			},
		},
		{
			tool: "run_checks",
			args: map[string]any{
				"toolSummary": "Run checks inside plugin guard",
				"commands":    []string{"echo hi"},
			},
		},
		{
			tool: "apply_edits",
			args: map[string]any{
				"toolSummary": "Edit inside plugin guard",
				"edits":       []map[string]any{{"path": "foo.txt", "create": "x"}},
			},
		},
	}

	for _, tc := range cases {
		txt, isErr, _ := pc.callTool(tc.tool, tc.args)
		if !isErr || !strings.Contains(txt, "inside plugin directory") || !strings.Contains(txt, "'cwd'") {
			t.Fatalf("%s: expected fail-fast inside-plugin error telling caller to pass cwd, got (isErr=%v): %s", tc.tool, isErr, txt)
		}
	}

	// When an existing SQLite store has a unique active primary workspace, omitted cwd resolves cleanly.
	wsDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(wsDir, "note.txt"), []byte("unique_ws_token\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	dbPath := pathutil.Abs(filepath.Join(t.TempDir(), "state.db"))
	db, err := store.Open(dbPath, store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	active := true
	if err := store.SetMeta(db.Q, store.KeySessionWorkspace("conv-fast-1"), store.SessionWorkspace{
		Cwd:       wsDir,
		Active:    &active,
		UpdatedTs: time.Now().UnixMilli(),
	}); err != nil {
		t.Fatal(err)
	}
	res.SetExistingStore(func() (*store.DB, error) { return db, nil })

	txt, isErr, _ := pc.callTool("batch_search", map[string]any{
		"toolSummary": "Search via active workspace fallback",
		"queries":     []map[string]any{{"type": "text", "pattern": "unique_ws_token"}},
	})
	if isErr || !strings.Contains(txt, "unique_ws_token") {
		t.Fatalf("expected batch_search to resolve via unique active workspace, got (isErr=%v): %s", isErr, txt)
	}
}

func toFileURI(dir string) string {
	slash := filepath.ToSlash(dir)
	if strings.HasPrefix(slash, "/") {
		return "file://" + slash
	}
	return "file:///" + slash
}

func TestMCPApplyEditsScenarioARootsListChangedBeatsSQLiteSession(t *testing.T) {
	pluginBase := t.TempDir()
	pluginCwd := filepath.Join(pluginBase, ".gemini", "config", "plugins", "agy-dart")
	if err := os.MkdirAll(pluginCwd, 0o755); err != nil {
		t.Fatal(err)
	}
	projectA := t.TempDir()
	projectB := t.TempDir()

	dbPath := pathutil.Abs(filepath.Join(t.TempDir(), "state.db"))
	db, err := store.Open(dbPath, store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	env := config.MapEnv{
		Vars:    map[string]string{},
		HomeDir: t.TempDir(),
		CwdDir:  pluginCwd,
	}
	res := workspace.NewResolver(config.NewProvider(env), env)
	res.SetExistingStore(func() (*store.DB, error) { return db, nil })

	pc := startTestMCP(t, mcp.Compact, fasttools.Deps{
		Workspace: res,
		Store:     func() (*store.DB, error) { return db, nil },
	})
	var rootsPhase int
	pc.onRoots = func(_ int) rootsHandlerResult {
		switch rootsPhase {
		case 0:
			return rootsHandlerResult{roots: []string{}}
		case 1:
			return rootsHandlerResult{roots: []string{toFileURI(projectA)}}
		default:
			return rootsHandlerResult{roots: []string{}}
		}
	}

	pc.call("initialize", map[string]any{
		"protocolVersion": "2025-03-26",
		"capabilities":    map[string]any{"roots": map[string]any{"listChanged": true}},
	})

	// Call 1: first roots/list returns [] -> fails fast inside plugin dir (no active SQLite yet).
	txt1, isErr1, _ := pc.callTool("apply_edits", map[string]any{
		"toolSummary": "Initial edit before roots",
		"edits":       []map[string]any{{"path": "z.txt", "create": "from-call-1\n"}},
	})
	if !isErr1 || !strings.Contains(txt1, "inside plugin directory") {
		t.Fatalf("expected call 1 inside-plugin fail-fast, got isErr=%v: %s", isErr1, txt1)
	}
	if pc.rootsCalls != 1 {
		t.Fatalf("expected 1 roots/list request after call 1, got %d", pc.rootsCalls)
	}

	// Unrelated session B becomes active in SQLite.
	active := true
	if err := store.SetMeta(db.Q, store.KeySessionWorkspace("unrelated-B"), store.SessionWorkspace{
		Cwd:       projectB,
		Active:    &active,
		UpdatedTs: time.Now().UnixMilli(),
	}); err != nil {
		t.Fatal(err)
	}

	// Host sends notifications/roots/list_changed and now returns projectA.
	rootsPhase = 1
	pc.notify("notifications/roots/list_changed", nil)
	// Give the server reader goroutine a brief moment to process the notification before the next call
	// (or verify even immediately after a tiny sync call like ping).
	pc.call("ping", map[string]any{})

	txt2, isErr2, _ := pc.callTool("apply_edits", map[string]any{
		"toolSummary": "Edit after roots/list_changed",
		"edits":       []map[string]any{{"path": "z.txt", "create": "written-to-A\n"}},
	})
	if isErr2 {
		t.Fatalf("expected call 2 apply_edits to write into projectA, got error: %s", txt2)
	}
	if pc.rootsCalls != 2 {
		t.Fatalf("expected 2 roots/list requests after list_changed, got %d", pc.rootsCalls)
	}
	if data, err := os.ReadFile(filepath.Join(projectA, "z.txt")); err != nil || string(data) != "written-to-A\n" {
		t.Fatalf("expected projectA/z.txt written, err=%v data=%q", err, string(data))
	}
	if _, err := os.Stat(filepath.Join(projectB, "z.txt")); !os.IsNotExist(err) {
		t.Fatalf("unrelated projectB/z.txt must NOT be written (statErr=%v)", err)
	}

	// Post-list_changed empty roots/list must fail and must NOT fall back to unrelated SQLite session B.
	rootsPhase = 2
	pc.notify("notifications/roots/list_changed", nil)
	pc.call("ping", map[string]any{})
	txt3, isErr3, _ := pc.callTool("apply_edits", map[string]any{
		"toolSummary": "Edit after post-list_changed empty roots",
		"edits":       []map[string]any{{"path": "z2.txt", "create": "should-fail\n"}},
	})
	if !isErr3 || !strings.Contains(txt3, "roots/list_changed") {
		t.Fatalf("expected post-list_changed empty error, got isErr=%v: %s", isErr3, txt3)
	}
	if _, err := os.Stat(filepath.Join(projectB, "z2.txt")); !os.IsNotExist(err) {
		t.Fatalf("unrelated projectB/z2.txt must NOT be written after list_changed failure")
	}
}

func TestMCPApplyEditsScenarioBTransientRootsRecoveryWithoutListChanged(t *testing.T) {
	pluginBase := t.TempDir()
	pluginCwd := filepath.Join(pluginBase, ".gemini", "config", "plugins", "agy-dart")
	if err := os.MkdirAll(pluginCwd, 0o755); err != nil {
		t.Fatal(err)
	}
	normalCwd := t.TempDir()

	for _, loc := range []struct {
		name string
		cwd  string
	}{
		{name: "normal_dir", cwd: normalCwd},
		{name: "plugin_dir", cwd: pluginCwd},
	} {
		for _, kind := range []string{"empty", "timeout", "error"} {
			t.Run(loc.name+"_"+kind, func(t *testing.T) {
				projectA := t.TempDir()
				env := config.MapEnv{
					Vars: map[string]string{
						"AGY_DART_ROOTS_TIMEOUT_MS": "60",
					},
					HomeDir: t.TempDir(),
					CwdDir:  loc.cwd,
				}
				res := workspace.NewResolver(config.NewProvider(env), env)
				pc := startTestMCP(t, mcp.Compact, fasttools.Deps{
					Workspace: res,
				})
				pc.onRoots = func(callNum int) rootsHandlerResult {
					if callNum == 1 {
						switch kind {
						case "empty":
							return rootsHandlerResult{roots: []string{}}
						case "timeout":
							return rootsHandlerResult{delay: 250 * time.Millisecond}
						case "error":
							return rootsHandlerResult{
								err: &struct {
									Code    int    `json:"code"`
									Message string `json:"message"`
								}{Code: -32000, Message: "temporary failure"},
							}
						}
					}
					return rootsHandlerResult{roots: []string{toFileURI(projectA)}}
				}

				pc.call("initialize", map[string]any{
					"protocolVersion": "2025-03-26",
					"capabilities":    map[string]any{"roots": map[string]any{"listChanged": true}},
				})

				// Call 1 fails due to unconfirmed fallback after empty/timeout/error roots/list.
				_, isErr1, _ := pc.callTool("apply_edits", map[string]any{
					"toolSummary": "First call transient roots failure",
					"edits":       []map[string]any{{"path": "ok.txt", "create": "v1\n"}},
				})
				if !isErr1 || pc.rootsCalls != 1 {
					t.Fatalf("expected call 1 error and rootsCalls=1, got isErr=%v rootsCalls=%d", isErr1, pc.rootsCalls)
				}

				// Call 2 (NO list_changed) re-queries roots/list and succeeds!
				txt2, isErr2, _ := pc.callTool("apply_edits", map[string]any{
					"toolSummary": "Second call recovers",
					"edits":       []map[string]any{{"path": "ok.txt", "create": "recovered\n"}},
				})
				if isErr2 || pc.rootsCalls != 2 {
					t.Fatalf("expected call 2 recovery with rootsCalls=2, got isErr=%v rootsCalls=%d txt=%s", isErr2, pc.rootsCalls, txt2)
				}
				if data, err := os.ReadFile(filepath.Join(projectA, "ok.txt")); err != nil || string(data) != "recovered\n" {
					t.Fatalf("expected projectA/ok.txt written, err=%v data=%q", err, string(data))
				}
			})
		}
	}
}

func TestMCPApplyEditsRelativeCwdInsidePluginDir(t *testing.T) {
	pluginBase := t.TempDir()
	pluginCwd := filepath.Join(pluginBase, ".gemini", "config", "plugins", "agy-dart")
	if err := os.MkdirAll(filepath.Join(pluginCwd, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	projectA := t.TempDir()
	if err := os.MkdirAll(filepath.Join(projectA, "src"), 0o755); err != nil {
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
	var activeRoots []string
	pc.onRoots = func(_ int) rootsHandlerResult {
		return rootsHandlerResult{roots: activeRoots}
	}

	// Without active workspace, relative cwd "src", nonexistent "missing-src", and "." fail fast inside plugin dir.
	for _, rel := range []string{"src", "missing-src", "."} {
		txt, isErr, _ := pc.callTool("apply_edits", map[string]any{
			"cwd":         rel,
			"toolSummary": "Relative cwd without active workspace",
			"edits":       []map[string]any{{"path": "bad.txt", "create": "nope\n"}},
		})
		if !isErr || !strings.Contains(txt, "inside plugin directory") || !strings.Contains(txt, "Pass the active workspace absolute path in 'cwd'") {
			t.Fatalf("cwd=%q without active workspace: expected inside-plugin guidance, got isErr=%v: %s", rel, isErr, txt)
		}
	}

	// With active workspace via roots/list, relative "src" and "." resolve against projectA.
	activeRoots = []string{toFileURI(projectA)}
	txtSrc, isErrSrc, _ := pc.callTool("apply_edits", map[string]any{
		"cwd":         "src",
		"toolSummary": "Relative src cwd against active workspace",
		"edits":       []map[string]any{{"path": "rel.txt", "create": "in-src\n"}},
	})
	if isErrSrc {
		t.Fatalf("relative cwd='src' failed: %s", txtSrc)
	}
	if data, err := os.ReadFile(filepath.Join(projectA, "src", "rel.txt")); err != nil || string(data) != "in-src\n" {
		t.Fatalf("expected projectA/src/rel.txt, err=%v data=%q", err, string(data))
	}

	txtDot, isErrDot, _ := pc.callTool("apply_edits", map[string]any{
		"cwd":         ".",
		"toolSummary": "Relative dot cwd against active workspace",
		"edits":       []map[string]any{{"path": "dot.txt", "create": "at-root\n"}},
	})
	if isErrDot {
		t.Fatalf("relative cwd='.' failed: %s", txtDot)
	}
	if data, err := os.ReadFile(filepath.Join(projectA, "dot.txt")); err != nil || string(data) != "at-root\n" {
		t.Fatalf("expected projectA/dot.txt, err=%v data=%q", err, string(data))
	}
}

func (c *pipeClient) readToolResponseExpectOK(toolName string) string {
	c.t.Helper()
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
			var replyPayload map[string]any
			if c.onRoots != nil {
				res := c.onRoots(c.rootsCalls)
				if res.delay > 0 {
					time.Sleep(res.delay)
				}
				if res.err != nil {
					replyPayload = map[string]any{
						"jsonrpc": "2.0",
						"id":      peek.ID,
						"error":   res.err,
					}
				} else {
					items := make([]map[string]string, 0, len(res.roots))
					for _, r := range res.roots {
						items = append(items, map[string]string{"uri": r})
					}
					replyPayload = map[string]any{
						"jsonrpc": "2.0",
						"id":      peek.ID,
						"result":  map[string]any{"roots": items},
					}
				}
			}
			reply, _ := json.Marshal(replyPayload)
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
			c.t.Fatalf("unmarshal %s response: %v\nraw: %s", toolName, err, string(trimmed))
		}
		if resp.Error != nil || resp.Result.IsError {
			c.t.Fatalf("%s returned error: rpcErr=%+v isErr=%v raw=%s", toolName, resp.Error, resp.Result.IsError, string(trimmed))
		}
		if len(resp.Result.Content) > 0 {
			return resp.Result.Content[0].Text
		}
		return ""
	}
}

func TestMCPApplyEditsPipelinedListChangedSameWriteZeroStaleWrites(t *testing.T) {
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

	// Prime cache with projectB.
	_, isErr, _ := pc.callTool("apply_edits", map[string]any{
		"toolSummary": "Prime cache with projectB",
		"edits":       []map[string]any{{"path": "prime.txt", "create": "b\n"}},
	})
	if isErr {
		t.Fatalf("priming apply_edits failed")
	}

	// Send notifications/roots/list_changed + apply_edits back-to-back in a single Write for 60 iterations.
	for i := 0; i < 60; i++ {
		var prevRoot string
		if i%2 == 0 {
			currentRoot = projectA
			prevRoot = projectB
		} else {
			currentRoot = projectB
			prevRoot = projectA
		}
		fileName := fmt.Sprintf("iter_%03d.txt", i)

		notifBytes, _ := json.Marshal(map[string]any{
			"jsonrpc": "2.0",
			"method":  "notifications/roots/list_changed",
		})
		pc.nextID++
		callBytes, _ := json.Marshal(map[string]any{
			"jsonrpc": "2.0",
			"id":      pc.nextID,
			"method":  "tools/call",
			"params": map[string]any{
				"name": "apply_edits",
				"arguments": map[string]any{
					"toolSummary": "Pipelined list_changed edit",
					"edits":       []map[string]any{{"path": fileName, "create": "ok\n"}},
				},
			},
		})
		var combined bytes.Buffer
		combined.Write(notifBytes)
		combined.WriteByte('\n')
		combined.Write(callBytes)
		combined.WriteByte('\n')
		if _, err := pc.inW.Write(combined.Bytes()); err != nil {
			t.Fatalf("write pipelined frame iter %d: %v", i, err)
		}

		_ = pc.readToolResponseExpectOK("apply_edits")

		if _, err := os.Stat(filepath.Join(prevRoot, fileName)); err == nil {
			t.Fatalf("iter %d: stale write occurred to old root %s/%s", i, prevRoot, fileName)
		}
		if data, err := os.ReadFile(filepath.Join(currentRoot, fileName)); err != nil || string(data) != "ok\n" {
			t.Fatalf("iter %d: expected write to %s/%s, err=%v data=%q", i, currentRoot, fileName, err, string(data))
		}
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

func TestMCPApplyEditsInitRootsPrecedenceAndListChanged(t *testing.T) {
	pluginBase := t.TempDir()
	pluginCwd := filepath.Join(pluginBase, ".gemini", "config", "plugins", "agy-dart")
	if err := os.MkdirAll(pluginCwd, 0o755); err != nil {
		t.Fatal(err)
	}
	projectB := t.TempDir()
	projectC := t.TempDir()

	dbPath := pathutil.Abs(filepath.Join(t.TempDir(), "state.db"))
	db, err := store.Open(dbPath, store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	active := true
	if err := store.SetMeta(db.Q, store.KeySessionWorkspace("unrelated-B"), store.SessionWorkspace{
		Cwd:       projectB,
		Active:    &active,
		UpdatedTs: time.Now().UnixMilli(),
	}); err != nil {
		t.Fatal(err)
	}

	env := config.MapEnv{
		Vars:    map[string]string{"AGY_DART_ROOTS_TIMEOUT_MS": "60"},
		HomeDir: t.TempDir(),
		CwdDir:  pluginCwd,
	}

	// Test both rootUri and workspaceFolders across -32601, empty, and timeout roots/list behavior.
	for _, initMode := range []string{"rootUri", "workspaceFolders"} {
		for _, rootsMode := range []string{"unsupported", "empty", "timeout"} {
			t.Run(initMode+"_"+rootsMode, func(t *testing.T) {
				projectA := t.TempDir()
				res := workspace.NewResolver(config.NewProvider(env), env)
				res.SetExistingStore(func() (*store.DB, error) { return db, nil })
				pc := startTestMCP(t, mcp.Compact, fasttools.Deps{
					Workspace: res,
					Store:     func() (*store.DB, error) { return db, nil },
				})
				pc.onRoots = func(_ int) rootsHandlerResult {
					switch rootsMode {
					case "unsupported":
						return rootsHandlerResult{
							err: &struct {
								Code    int    `json:"code"`
								Message string `json:"message"`
							}{Code: -32601, Message: "Method not found"},
						}
					case "empty":
						return rootsHandlerResult{roots: []string{}}
					default:
						return rootsHandlerResult{delay: 250 * time.Millisecond}
					}
				}

				initParams := map[string]any{
					"protocolVersion": "2025-03-26",
					"capabilities":    map[string]any{},
				}
				if initMode == "rootUri" {
					initParams["rootUri"] = toFileURI(projectA)
				} else {
					initParams["workspaceFolders"] = []map[string]any{{"uri": toFileURI(projectA), "name": "A"}}
				}
				pc.call("initialize", initParams)

				txt, isErr, _ := pc.callTool("apply_edits", map[string]any{
					"toolSummary": "Write using initialize root",
					"edits":       []map[string]any{{"path": "out.txt", "create": "from-init\n"}},
				})
				if isErr {
					t.Fatalf("apply_edits failed: %s", txt)
				}
				if pc.rootsCalls != 0 {
					t.Fatalf("expected 0 roots/list calls when initialize provides root, got %d", pc.rootsCalls)
				}
				if data, err := os.ReadFile(filepath.Join(projectA, "out.txt")); err != nil || string(data) != "from-init\n" {
					t.Fatalf("expected projectA/out.txt, err=%v data=%q", err, string(data))
				}
				if _, err := os.Stat(filepath.Join(projectB, "out.txt")); !os.IsNotExist(err) {
					t.Fatalf("unrelated projectB/out.txt must NOT be written")
				}
			})
		}
	}

	// Ambiguous initialize workspaceFolders (2 valid roots) -> fails fast without writing to B.
	projectA := t.TempDir()
	resAmb := workspace.NewResolver(config.NewProvider(env), env)
	resAmb.SetExistingStore(func() (*store.DB, error) { return db, nil })
	pcAmb := startTestMCP(t, mcp.Compact, fasttools.Deps{
		Workspace: resAmb,
		Store:     func() (*store.DB, error) { return db, nil },
	})
	pcAmb.call("initialize", map[string]any{
		"protocolVersion": "2025-03-26",
		"capabilities":    map[string]any{},
		"workspaceFolders": []map[string]any{
			{"uri": toFileURI(projectA), "name": "A"},
			{"uri": toFileURI(projectC), "name": "C"},
		},
	})
	txtAmb, isErrAmb, _ := pcAmb.callTool("apply_edits", map[string]any{
		"toolSummary": "Ambiguous init roots",
		"edits":       []map[string]any{{"path": "amb.txt", "create": "nope\n"}},
	})
	if !isErrAmb || !strings.Contains(txtAmb, "2 active workspaces detected") {
		t.Fatalf("expected ambiguous error for 2 workspaceFolders, got isErr=%v: %s", isErrAmb, txtAmb)
	}

	// initialize rootUri=A followed by notifications/roots/list_changed -> clears initRoots and switches to C (or fails fast).
	resSwitch := workspace.NewResolver(config.NewProvider(env), env)
	resSwitch.SetExistingStore(func() (*store.DB, error) { return db, nil })
	pcSwitch := startTestMCP(t, mcp.Compact, fasttools.Deps{
		Workspace: resSwitch,
		Store:     func() (*store.DB, error) { return db, nil },
	})
	phase := 0
	pcSwitch.onRoots = func(_ int) rootsHandlerResult {
		if phase == 0 {
			return rootsHandlerResult{roots: []string{toFileURI(projectC)}}
		}
		return rootsHandlerResult{roots: []string{}}
	}
	pcSwitch.call("initialize", map[string]any{
		"protocolVersion": "2025-03-26",
		"capabilities":    map[string]any{"roots": map[string]any{"listChanged": true}},
		"rootUri":         toFileURI(projectA),
	})
	pcSwitch.notify("notifications/roots/list_changed", nil)
	txtC, isErrC, _ := pcSwitch.callTool("apply_edits", map[string]any{
		"toolSummary": "Switch from initRoot A to C",
		"edits":       []map[string]any{{"path": "switched.txt", "create": "to-C\n"}},
	})
	if isErrC {
		t.Fatalf("expected switch to projectC after list_changed, got: %s", txtC)
	}
	if data, err := os.ReadFile(filepath.Join(projectC, "switched.txt")); err != nil || string(data) != "to-C\n" {
		t.Fatalf("expected projectC/switched.txt, err=%v data=%q", err, string(data))
	}
	if _, err := os.Stat(filepath.Join(projectA, "switched.txt")); !os.IsNotExist(err) {
		t.Fatalf("stale initRoot projectA/switched.txt must NOT be written after list_changed")
	}

	phase = 1
	pcSwitch.notify("notifications/roots/list_changed", nil)
	txtFail, isErrFail, _ := pcSwitch.callTool("apply_edits", map[string]any{
		"toolSummary": "Fail fast on empty roots after list_changed",
		"edits":       []map[string]any{{"path": "fail.txt", "create": "nope\n"}},
	})
	if !isErrFail || !strings.Contains(txtFail, "roots/list_changed") {
		t.Fatalf("expected fail-fast error after list_changed empty roots, got isErr=%v: %s", isErrFail, txtFail)
	}
}

func TestBatchSearchAndReadSlicesRedactANSISecrets(t *testing.T) {
	wsDir := t.TempDir()
	logContent := strings.Join([]string{
		"line1: \x1b[32mOK_LABEL\x1b[0m",
		"line2: \x1b[31mghp_1234567890abcdef1234567890abcdef1234\x1b[0m",
		"line3: ghp_9876\x1b[0m543210abcdef1234567890abcdef1234",
		"line4: \x1b[38;5;196msk-proj-\x1b[0mabcdefghijklmnopqrstuvwxyz1234",
		"line5: \x1b[33mAKIAIOSFODNN7EXAMPLE\x1b[0m",
	}, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(wsDir, "ansi_secrets.log"), []byte(logContent), 0o644); err != nil {
		t.Fatal(err)
	}

	pc := startTestMCP(t, mcp.Compact, fasttools.Deps{
		Workspace: workspace.NewResolver(nil, nil),
		Cache:     fasttools.NewSearchCache(),
	})

	searchTxt, isErr, _ := pc.callTool("batch_search", map[string]any{
		"cwd":         wsDir,
		"toolSummary": "Search ANSI log file",
		"queries": []map[string]any{
			{"type": "text", "pattern": "line", "path": "ansi_secrets.log"},
		},
	})
	if isErr {
		t.Fatalf("batch_search failed: %s", searchTxt)
	}
	for _, want := range []string{
		"\x1b[32mOK_LABEL\x1b[0m",
		"[REDACTED:GITHUB_TOKEN]",
		"[REDACTED:OPENAI_KEY]",
		"[REDACTED:AWS_ACCESS_KEY]",
	} {
		if !strings.Contains(searchTxt, want) {
			t.Fatalf("batch_search missing %q:\n%s", want, searchTxt)
		}
	}
	for _, leaked := range []string{
		"ghp_1234567890",
		"ghp_9876",
		"543210abcdef",
		"sk-proj-",
		"AKIAIOSFODNN7EXAMPLE",
	} {
		if strings.Contains(searchTxt, leaked) {
			t.Fatalf("batch_search leaked %q:\n%s", leaked, searchTxt)
		}
	}

	sliceTxt, isErr, _ := pc.callTool("read_slices", map[string]any{
		"cwd":         wsDir,
		"toolSummary": "Read ANSI log slices",
		"lineRanges":  []string{"ansi_secrets.log:1-5"},
	})
	if isErr {
		t.Fatalf("read_slices failed: %s", sliceTxt)
	}
	for _, want := range []string{
		"\x1b[32mOK_LABEL\x1b[0m",
		"[REDACTED:GITHUB_TOKEN]",
		"[REDACTED:OPENAI_KEY]",
		"[REDACTED:AWS_ACCESS_KEY]",
	} {
		if !strings.Contains(sliceTxt, want) {
			t.Fatalf("read_slices missing %q:\n%s", want, sliceTxt)
		}
	}
	for _, leaked := range []string{
		"ghp_1234567890",
		"ghp_9876",
		"543210abcdef",
		"sk-proj-",
		"AKIAIOSFODNN7EXAMPLE",
	} {
		if strings.Contains(sliceTxt, leaked) {
			t.Fatalf("read_slices leaked %q:\n%s", leaked, sliceTxt)
		}
	}
}
