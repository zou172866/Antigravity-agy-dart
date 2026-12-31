package fasttools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"agy-dart/internal/config"
	"agy-dart/internal/index"
	"agy-dart/internal/mcp"
	"agy-dart/internal/outline"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/slice"
	"agy-dart/internal/store"
	"agy-dart/internal/workspace"
)

func findTool(t *testing.T, d Deps, name string) mcp.Tool {
	t.Helper()
	for _, tl := range Tools(d) {
		if tl.Name == name {
			return tl
		}
	}
	t.Fatalf("tool %s not found", name)
	return mcp.Tool{}
}

func TestBatchSearchErrorTelemetryAndIsError(t *testing.T) {
	ws := t.TempDir()
	const needle = "中文会话跨窗口搜索归档"
	if err := os.WriteFile(filepath.Join(ws, "a.txt"), []byte(needle+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var events []store.Event
	env := config.MapEnv{HomeDir: ws, CwdDir: ws}
	prov := config.NewProvider(env)
	d := Deps{
		Config:        prov,
		Workspace:     workspace.NewResolver(prov, env),
		RecordEventFn: func(ev store.Event) { events = append(events, ev) },
	}
	tl := findTool(t, d, "batch_search")

	allBadRaw, _ := json.Marshal(map[string]any{
		"cwd": ws,
		"queries": []map[string]any{
			{"type": "regex", "pattern": "[unclosed"},
			{"type": "related", "pattern": "does_not_exist.go"},
		},
	})
	allBad := tl.Call(context.Background(), mcp.Call{Args: allBadRaw}).Fit(defaultInlineCap)
	if !allBad.IsError {
		t.Fatalf("expected IsError=true when all queries fail, got:\n%s", allBad.Text)
	}
	if len(events) != 1 || events[0].OK {
		t.Fatalf("expected recorded event OK=false when all queries fail, got %+v", events)
	}

	partialRaw, _ := json.Marshal(map[string]any{
		"cwd": ws,
		"queries": []map[string]any{
			{"type": "text", "pattern": needle},
			{"type": "regex", "pattern": "[unclosed"},
		},
	})
	partial := tl.Call(context.Background(), mcp.Call{Args: partialRaw}).Fit(defaultInlineCap)
	if partial.IsError {
		t.Fatalf("expected IsError=false on partial failure so valid hits survive, got:\n%s", partial.Text)
	}
	if len(events) != 2 || events[1].OK {
		t.Fatalf("expected recorded event OK=false on partial failure, got %+v", events)
	}
	if events[1].Path != "text:中文会话跨窗口搜索归, regex:[unclosed" {
		t.Fatalf("unexpected query summary %q", events[1].Path)
	}
}

func rewritePreservingMtime(t *testing.T, path, text string) {
	t.Helper()
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(25 * time.Millisecond) // Allow a distinct filesystem change time.
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, st.ModTime(), st.ModTime()); err != nil {
		t.Fatal(err)
	}
}

func TestOutlineAndSliceShareDecodedSource(t *testing.T) {
	ws := t.TempDir()
	d, _ := testDepsWithStore(t, ws)
	read := findTool(t, d, "read_slices")
	for _, first := range []string{"outlines", "lineRanges"} {
		name := first + ".js"
		p := filepath.Join(ws, name)
		const src = "function probe() {\r\n  return 1;\r\n}\r\n"
		if err := os.WriteFile(p, []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
		real, err := filepath.EvalSymlinks(p)
		if err != nil {
			t.Fatal(err)
		}
		key := normalizeCacheKey(real)
		defer invalidateFileL1(real)
		order := []string{"outlines", "lineRanges"}
		if first == "lineRanges" {
			order[0], order[1] = order[1], order[0]
		}
		for _, field := range order {
			target := name
			if field == "lineRanges" {
				target += ":1-2"
			}
			args, _ := json.Marshal(map[string]any{"cwd": ws, field: []string{target}})
			got := read.Call(context.Background(), mcp.Call{Args: args}).Fit(defaultInlineCap)
			if got.IsError || !strings.Contains(got.Text, "probe") {
				t.Fatalf("%s: %s", field, got.Text)
			}
			stamp, err := index.ReadStamp(p)
			if hit := sliceL1.get(key, stamp); err != nil || hit == nil || hit.text != src {
				t.Fatalf("%s did not cache the shared text: %v", field, err)
			}
		}
	}
}

func TestSliceL1BudgetIncludesLineStorage(t *testing.T) {
	dir := t.TempDir()
	stamp := index.FileStamp{Size: maxSliceCacheFileB}
	// Four short-line files fit by text size alone, but not with the line arrays.
	for _, name := range []string{"a", "b", "c", "d"} {
		key := normalizeCacheKey(filepath.Join(dir, name))
		defer invalidateFileL1(key)
		putSliceL1(key, stamp, "utf-8", strings.Repeat("x\n", maxSliceCacheFileB/2), make([]string, maxSliceCacheFileB/2))
		// Each outline has just one top-level symbol. Its children count too.
		putOutlineL1(key, outlineStamp{stamp, name}, 20000, "utf-8", []outline.Symbol{{Children: make([]outline.Symbol, 20000)}})
	}
	for _, name := range []string{"a", "d"} {
		key := normalizeCacheKey(filepath.Join(dir, name))
		lineHit := sliceL1.get(key, stamp) != nil
		outlineHit := outlineL1.get(key, outlineStamp{stamp, name}) != nil
		if want := name == "d"; lineHit != want || outlineHit != want {
			t.Fatalf("cache after eviction for %s: slice=%t outline=%t, want %t", name, lineHit, outlineHit, want)
		}
	}
}

func testDepsWithStore(t *testing.T, ws string) (Deps, *store.DB) {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "state.sqlite")
	db, err := store.Open(pathutil.Abs(dbPath), store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	env := config.MapEnv{HomeDir: ws, CwdDir: ws}
	prov := config.NewProvider(env)
	d := Deps{
		Config:    prov,
		Workspace: workspace.NewResolver(prov, env),
		Store:     func() (*store.DB, error) { return db, nil },
	}
	return d, db
}

func TestApplyEditsInvalidatesSliceAndOutlineL1Cache(t *testing.T) {
	ws := t.TempDir()
	filePath := filepath.Join(ws, "same_size.go")
	orig := "package p\n\nfunc Alpha() int { return 1 }\n"
	updated := "package p\n\nfunc Bravo() int { return 2 }\n"
	if len(orig) != len(updated) {
		t.Fatalf("test precondition: len mismatch")
	}
	fixedTime := time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := os.WriteFile(filePath, []byte(orig), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(filePath, fixedTime, fixedTime); err != nil {
		t.Fatal(err)
	}

	d, _ := testDepsWithStore(t, ws)
	readTool := findTool(t, d, "read_slices")
	editTool := findTool(t, d, "apply_edits")

	readArgs, _ := json.Marshal(map[string]any{
		"cwd":        ws,
		"outlines":   []string{"same_size.go"},
		"lineRanges": []string{"same_size.go:1-5"},
	})
	out1 := readTool.Call(context.Background(), mcp.Call{Args: readArgs}).Fit(defaultInlineCap).Text
	if !strings.Contains(out1, "Alpha") {
		t.Fatalf("expected Alpha before edit, got:\n%s", out1)
	}

	editArgs, _ := json.Marshal(map[string]any{
		"cwd": ws,
		"edits": []map[string]any{
			{"path": "same_size.go", "hunks": []map[string]any{
				{"target": "Alpha() int { return 1 }", "replacement": "Bravo() int { return 2 }"},
			}},
		},
	})
	if res := editTool.Call(context.Background(), mcp.Call{Args: editArgs}).Fit(defaultInlineCap); res.IsError {
		t.Fatalf("apply_edits failed: %s", res.Text)
	}
	// Both the in-memory and persistent caches saw the original file.
	if err := os.Chtimes(filePath, fixedTime, fixedTime); err != nil {
		t.Fatal(err)
	}
	out2 := readTool.Call(context.Background(), mcp.Call{Args: readArgs}).Fit(defaultInlineCap).Text
	if !strings.Contains(out2, "Bravo") || strings.Contains(out2, "Alpha") {
		t.Fatalf("expected L1 caches invalidated after apply_edits, got:\n%s", out2)
	}

	rewritePreservingMtime(t, filePath, orig)
	out3 := readTool.Call(context.Background(), mcp.Call{Args: readArgs}).Fit(defaultInlineCap).Text
	if strings.Count(out3, "Alpha") != 2 || strings.Contains(out3, "Bravo") {
		t.Fatalf("expected fresh outline and lines after external edit, got:\n%s", out3)
	}
	if runtime.GOOS != "windows" {
		// A link with a different filename can select a different parser.
		if err := os.Symlink("same_size.go", filepath.Join(ws, "alias.txt")); err != nil {
			t.Fatal(err)
		}
		args, _ := json.Marshal(map[string]any{"cwd": ws, "outlines": []string{"alias.txt"}})
		alias := readTool.Call(context.Background(), mcp.Call{Args: args}).Fit(defaultInlineCap)
		if alias.IsError || strings.Contains(alias.Text, "Alpha") {
			t.Fatalf("text alias inherited the Go outline: %s", alias.Text)
		}
		invalidateFileL1(filePath)
		if out := readTool.Call(context.Background(), mcp.Call{Args: readArgs}).Fit(defaultInlineCap); strings.Count(out.Text, "Alpha") != 2 {
			t.Fatalf("stored alias outline replaced the Go outline: %s", out.Text)
		}
	}
}

func TestRunChecksCountsSkippedSeparately(t *testing.T) {
	ws := t.TempDir()
	d, _ := testDepsWithStore(t, ws)
	d.Budget = 10 * time.Second
	tl := findTool(t, d, "run_checks")

	failCmd := "exit 1"
	okCmd := "echo ok"
	if runtime.GOOS == "windows" {
		failCmd = "exit /b 1"
	}
	raw, _ := json.Marshal(map[string]any{
		"cwd":      ws,
		"failFast": true,
		"commands": []map[string]any{
			{"name": "c1", "command": failCmd},
			{"name": "c2", "command": okCmd},
		},
	})
	pay := tl.Call(context.Background(), mcp.Call{Args: raw}).Fit(defaultInlineCap)
	firstLine, _, _ := strings.Cut(pay.Text, "\n")
	if !strings.Contains(firstLine, "1 failed") || !strings.Contains(firstLine, "1 skipped") {
		t.Fatalf("expected '1 failed, 1 skipped' in summaryHeader, got: %q", firstLine)
	}
}

func TestRunChecksBudgetSkippedDoesNotRecordFail(t *testing.T) {
	ws := t.TempDir()
	d, db := testDepsWithStore(t, ws)
	d.Budget = 10 * time.Millisecond
	tl := findTool(t, d, "run_checks")
	raw, _ := json.Marshal(map[string]any{
		"cwd":      ws,
		"commands": []string{"echo hi"},
	})
	pay := tl.Call(context.Background(), mcp.Call{Args: raw, Meta: mcp.Meta{ConversationID: "conv-skip-budget"}}).Fit(defaultInlineCap)
	if !strings.Contains(pay.Text, "1 skipped") {
		t.Fatalf("expected 1 skipped in summaryHeader, got:\n%s", pay.Text)
	}
	cp, err := db.CheckpointRaw("conv-skip-budget")
	if err == nil && cp.LastTest != nil && cp.LastTest.Outcome == "fail" {
		t.Fatalf("budget-skipped check must not record Outcome=fail, got %+v", cp.LastTest)
	}
}

func TestRunChecksRedactsSecretInEventPath(t *testing.T) {
	ws := t.TempDir()
	d, db := testDepsWithStore(t, ws)
	d.Budget = 10 * time.Second
	tl := findTool(t, d, "run_checks")

	secretA := "sk-ant-api03-" + strings.Repeat("a", 32)
	secretB := "ghp_" + strings.Repeat("b", 36)
	raw, _ := json.Marshal(map[string]any{
		"cwd": ws,
		"commands": []map[string]any{
			{"name": "deploy " + secretA, "command": "echo ok"},
			{"name": "verify " + secretB, "command": "echo " + secretB},
		},
	})
	reply := tl.Call(context.Background(), mcp.Call{Args: raw, Meta: mcp.Meta{ConversationID: "conv-redact-name"}}).Fit(defaultInlineCap)
	leaked := func(text string) bool {
		return strings.Contains(text, "sk-ant-") || strings.Contains(text, "ghp_")
	}
	if leaked(reply.Text) {
		t.Fatal("run_checks must redact names and commands before fitting the reply")
	}

	// Query event directly because delivery-only fast_check rows (bytes <= returned_bytes)
	// are excluded from RecentEvents' resume window.
	ev, err := db.Q.GetEventBySeq(1, "conv-redact-name")
	if err != nil || ev == nil {
		t.Fatalf("GetEventBySeq(1): ev=%+v err=%v", ev, err)
	}
	if leaked(ev.Path) {
		t.Fatal("events.path leaked a secret in the command name")
	}
	if !strings.Contains(ev.Path, "[REDACTED:") {
		t.Fatalf("expected redaction marker in events.path, got %q", ev.Path)
	}
}

func TestBoundSliceLineAndRenderSliceRangeMarkers(t *testing.T) {
	rows := strings.Split(strings.Repeat("abcdefghij\n", 2000), "\n")
	ranged := formatSliceBlocks("big.txt", "utf-8", rows[:2000], []slice.Range{{Start: 1, End: 2000}})[0]
	if !strings.Contains(ranged, "lines omitted]") {
		t.Fatalf("expected middle line omission marker in renderSliceRange")
	}

	// Equal rune counts can use very different byte budgets on each side.
	mixed := strings.Repeat("中", 3000) + strings.Repeat("x", 9000)
	block := formatSliceBlocks("mix.txt", "utf-8", []string{mixed}, []slice.Range{{Start: 1, End: 1}})[0]
	if !strings.Contains(block, "...[omitted]...") {
		t.Fatal("expected omission marker in boundSliceLine")
	}
	full := "## Slice: mix.txt (1 lines)\n--- L1-L1 (of 1) ---\n1: " + mixed
	got := fitToolText(block, defaultInlineCap, defaultInlineCap, true, false)
	if got != fitToolTextRef(full, defaultInlineCap, defaultInlineCap, true, false) {
		t.Fatal("early clipping changed the visible ends of a mixed-language line")
	}
}

func TestFastToolsAnnotationsAndCompactSchemaDerived(t *testing.T) {
	sc := applyEditsSchema()
	var ann struct {
		OpenWorldHint bool `json:"openWorldHint"`
	}
	if err := json.Unmarshal(sc.Annotations, &ann); err != nil || !ann.OpenWorldHint {
		t.Fatalf("expected apply_edits openWorldHint=true, got err=%v ann=%s", err, sc.Annotations)
	}
	for _, tl := range Tools(Deps{}) {
		if strings.Contains(string(tl.Schema.Compact), `"description"`) ||
			strings.Contains(string(tl.Schema.Compact), `"toolSummary"`) ||
			strings.Contains(string(tl.Schema.Compact), `"minItems"`) {
			t.Fatalf("tool %s compact schema leaked stripped metadata: %s", tl.Name, tl.Schema.Compact)
		}
	}
}

// A subagent may run before its watchdog lease exists. The two MCP
// processes must agree on the owner of its edits and failed checks.
func TestRecoveryUsesDirectSession(t *testing.T) {
	meta := mcp.Meta{RootConversationID: "root-session", ParentConversationID: "parent-session", ConversationID: "child-session"}
	t.Setenv("ANTIGRAVITY_ROOT_CONVERSATION_ID", meta.RootConversationID)
	t.Setenv("ANTIGRAVITY_CONVERSATION_ID", meta.ConversationID)
	for _, call := range []mcp.Call{{Meta: meta}, {}} {
		if id := (Deps{}).sessionID(call, pathutil.ConfirmedRoot{}); id != "child-session" {
			t.Errorf("checkpoint attributed to %s", id)
		}
	}
}
