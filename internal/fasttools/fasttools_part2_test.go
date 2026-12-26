package fasttools_test

import (
	"agy-dart/internal/config"
	"agy-dart/internal/fasttools"
	"agy-dart/internal/identity"
	"agy-dart/internal/index"
	"agy-dart/internal/mcp"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/store"
	"agy-dart/internal/workspace"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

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

func TestApplyEditsVerifyCwdPreservesWorktreeAndRunChecksMixedTimeoutFail(t *testing.T) {
	wsDir := t.TempDir()
	subDir := filepath.Join(wsDir, "subpkg")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(subDir, "target.txt"), []byte("before\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	dbPath := pathutil.Abs(filepath.Join(t.TempDir(), "context.db"))
	db, err := store.Open(dbPath, store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	t.Setenv("ANTIGRAVITY_CONVERSATION_ID", "conv-fasttools-verify")
	pc := startTestMCP(t, mcp.Compact, fasttools.Deps{
		Store: func() (*store.DB, error) { return db, nil },
	})

	// 1. apply_edits with object verify: {command, cwd: "subpkg"} must keep Worktree == wsDir.
	txt, isErr, _ := pc.callTool("apply_edits", map[string]any{
		"cwd":         wsDir,
		"toolSummary": "Edit with subpkg verify",
		"edits": []any{
			map[string]any{
				"path": "subpkg/target.txt",
				"hunks": []any{
					map[string]any{"target": "before", "replacement": "after"},
				},
			},
		},
		"verify": map[string]any{
			"command": "node -e \"process.exit(0)\"",
			"cwd":     "subpkg",
		},
	})
	if isErr || !strings.Contains(txt, "Verify [PASS") {
		t.Fatalf("expected apply_edits verify pass, isErr=%v txt:\n%s", isErr, txt)
	}
	cp, err := db.Checkpoint(identity.SessionID("all"))
	if err != nil {
		t.Fatal(err)
	}
	evalPath := func(p string) string {
		if resolved, err := filepath.EvalSymlinks(p); err == nil {
			return filepath.Clean(resolved)
		}
		return filepath.Clean(p)
	}
	if !strings.EqualFold(evalPath(cp.Worktree), evalPath(wsDir)) {
		t.Fatalf("expected checkpoint Worktree %q, got %q", wsDir, cp.Worktree)
	}

	// 2. run_checks with 1 timed-out check AND 1 non-timeout failed check must record outcome="fail"
	//    with unresolvedCount >= 1.
	rcTxt, _, _ := pc.callTool("run_checks", map[string]any{
		"cwd":         wsDir,
		"toolSummary": "Mixed timeout and fail",
		"commands": []any{
			map[string]any{
				"name":       "slow-timeout",
				"command":    "node -e \"setTimeout(()=>{}, 5000)\"",
				"timeoutSec": 1,
			},
			map[string]any{
				"name":    "fast-fail",
				"command": "node -e \"console.error('boom'); process.exit(1)\"",
			},
		},
	})
	if !strings.Contains(rcTxt, "TIMEOUT") || !strings.Contains(rcTxt, "FAIL") {
		t.Fatalf("expected both TIMEOUT and FAIL in output:\n%s", rcTxt)
	}
	cp2, err := db.Checkpoint(identity.SessionID("all"))
	if err != nil {
		t.Fatal(err)
	}
	if cp2.LastTest == nil || cp2.LastTest.Outcome != "fail" || cp2.LastTest.TimedOut || cp2.LastTest.UnresolvedCount < 1 {
		t.Fatalf("expected mixed timeout+fail to record outcome=fail with unresolvedCount>=1, got %+v", cp2.LastTest)
	}
}

func TestRunChecksPerCheckErrorPersistence(t *testing.T) {
	wsDir := t.TempDir()
	dbDir := t.TempDir()
	dbPath := pathutil.Abs(filepath.Join(dbDir, "per-check.db"))
	db, err := store.Open(dbPath, store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	storeFn := func() (*store.DB, error) { return db, nil }

	suiteAPath := filepath.Join(wsDir, "suite-a.mjs")
	suiteBPath := filepath.Join(wsDir, "suite-b.mjs")
	if err := os.WriteFile(suiteAPath, []byte("console.error('FAIL_A'); process.exit(1);\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(suiteBPath, []byte("console.error('FAIL_B'); process.exit(2);\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	pc := startTestMCP(t, mcp.Compact, fasttools.Deps{
		Pool:  index.NewPool(2, index.DefaultFullBudgetBytes),
		Store: storeFn,
		Cache: fasttools.NewSearchCache(),
	})

	rcTxt, _, _ := pc.callTool("run_checks", map[string]any{
		"cwd":         wsDir,
		"failFast":    false,
		"toolSummary": "Run two failing suites",
		"commands": []any{
			map[string]any{"name": "suite-a", "command": "node suite-a.mjs"},
			map[string]any{"name": "suite-b", "command": "node suite-b.mjs"},
		},
	})
	if !strings.Contains(rcTxt, "FAIL_A") || !strings.Contains(rcTxt, "FAIL_B") {
		t.Fatalf("expected both FAIL_A and FAIL_B in run_checks output:\n%s", rcTxt)
	}

	// Fix ONLY suite-a and re-run ONLY suite-a.
	if err := os.WriteFile(suiteAPath, []byte("console.log('PASS_A'); process.exit(0);\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	passTxt, isErr, _ := pc.callTool("run_checks", map[string]any{
		"cwd":         wsDir,
		"toolSummary": "Retry suite-a",
		"commands": []any{
			map[string]any{"name": "suite-a", "command": "node suite-a.mjs"},
		},
	})
	if isErr || !strings.Contains(passTxt, "PASS") {
		t.Fatalf("expected suite-a retry to pass, isErr=%v txt:\n%s", isErr, passTxt)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	db2, err := store.Open(dbPath, store.MustExist, store.ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db2.Close() }()

	cp, err := db2.Checkpoint(identity.SessionID("all"))
	if err != nil {
		t.Fatal(err)
	}
	if cp.LastTest == nil || cp.LastTest.UnresolvedCount != 1 || len(cp.LastTest.UnresolvedFailures) != 1 {
		t.Fatalf("expected ONLY suite-b unresolved after retrying suite-a, got %+v", cp.LastTest)
	}
	rem := cp.LastTest.UnresolvedFailures[0]
	if rem.Command != "node suite-b.mjs" {
		t.Fatalf("expected remaining command node suite-b.mjs, got %q", rem.Command)
	}
	if rem.ExitCode == nil || *rem.ExitCode != 2 {
		t.Fatalf("expected remaining exit code 2 (not 1), got %v", rem.ExitCode)
	}
	if !strings.Contains(rem.FailureExcerpt, "FAIL_B") || strings.Contains(rem.FailureExcerpt, "FAIL_A") {
		t.Fatalf("expected remaining excerpt to contain ONLY FAIL_B (no FAIL_A), got %q", rem.FailureExcerpt)
	}
}

func TestRunChecksFailFastDefaultSequentialAndCheckpoint(t *testing.T) {
	wsDir := t.TempDir()
	dbDir := t.TempDir()
	dbPath := pathutil.Abs(filepath.Join(dbDir, "failfast.db"))
	db, err := store.Open(dbPath, store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	storeFn := func() (*store.DB, error) { return db, nil }

	firstPath := filepath.Join(wsDir, "first.mjs")
	secondPath := filepath.Join(wsDir, "second.mjs")
	markerPath := filepath.Join(wsDir, "second-ran.marker")
	if err := os.WriteFile(firstPath, []byte("console.error('FF_FIRST_4'); process.exit(4);\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(secondPath, []byte("import fs from 'node:fs'; fs.writeFileSync('second-ran.marker', 'ran'); console.error('FF_SECOND_5'); process.exit(5);\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	pc := startTestMCP(t, mcp.Compact, fasttools.Deps{
		Pool:  index.NewPool(2, index.DefaultFullBudgetBytes),
		Store: storeFn,
		Cache: fasttools.NewSearchCache(),
	})

	rcTxt, isErr, _ := pc.callTool("run_checks", map[string]any{
		"cwd":         wsDir,
		"failFast":    true,
		"toolSummary": "Run failFast checks",
		"commands": []any{
			map[string]any{"name": "first", "command": "node first.mjs"},
			map[string]any{"name": "second", "command": "node second.mjs"},
		},
	})
	if isErr {
		t.Fatalf("run_checks returned protocol error: %s", rcTxt)
	}
	if _, statErr := os.Stat(markerPath); !os.IsNotExist(statErr) {
		t.Fatalf("expected second command to be skipped (never executed), but marker exists (stat err=%v)", statErr)
	}
	if !strings.Contains(rcTxt, "FF_FIRST_4") || !strings.Contains(rcTxt, "[SKIPPED] second") || strings.Contains(rcTxt, "FF_SECOND_5") {
		t.Fatalf("unexpected failFast output:\n%s", rcTxt)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	db2, err := store.Open(dbPath, store.MustExist, store.ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db2.Close() }()

	cp, err := db2.Checkpoint(identity.SessionID("all"))
	if err != nil {
		t.Fatal(err)
	}
	if cp.LastTest == nil || cp.LastTest.Outcome != "fail" || cp.LastTest.MissingDetails {
		t.Fatalf("expected LastTest outcome=fail with MissingDetails=false, got %+v", cp.LastTest)
	}
	if cp.LastTest.ExitCode == nil || *cp.LastTest.ExitCode != 4 {
		t.Fatalf("expected LastTest.ExitCode=4, got %v", cp.LastTest.ExitCode)
	}
	if !strings.Contains(cp.LastTest.FailureExcerpt, "FF_FIRST_4") {
		t.Fatalf("expected LastTest.FailureExcerpt to contain FF_FIRST_4, got %q", cp.LastTest.FailureExcerpt)
	}
	if cp.LastTest.UnresolvedCount != 1 || len(cp.LastTest.UnresolvedFailures) != 1 {
		t.Fatalf("expected ONLY 1 unresolved failure (first), got %+v", cp.LastTest)
	}
	uf := cp.LastTest.UnresolvedFailures[0]
	if uf.Name != "first" || uf.Command != "node first.mjs" || uf.MissingDetails {
		t.Fatalf("unexpected unresolved failure: %+v", uf)
	}
	if uf.ExitCode == nil || *uf.ExitCode != 4 {
		t.Fatalf("expected unresolved exitCode=4, got %v", uf.ExitCode)
	}
	if !strings.Contains(uf.FailureExcerpt, "FF_FIRST_4") || strings.Contains(uf.FailureExcerpt, "FF_SECOND_5") {
		t.Fatalf("expected unresolved FailureExcerpt to contain ONLY FF_FIRST_4, got %q", uf.FailureExcerpt)
	}
}
