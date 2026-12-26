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
	"agy-dart/internal/mcp"
	"agy-dart/internal/pathutil"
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
	if err := os.WriteFile(filepath.Join(ws, "a.txt"), []byte("NEEDLE_OK\n"), 0o644); err != nil {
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
			{"type": "text", "pattern": "NEEDLE_OK"},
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

	env := config.MapEnv{HomeDir: ws, CwdDir: ws}
	prov := config.NewProvider(env)
	d := Deps{Config: prov, Workspace: workspace.NewResolver(prov, env)}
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
	// Force identical mtime and size to prove explicit L1 invalidation fired.
	if err := os.Chtimes(filePath, fixedTime, fixedTime); err != nil {
		t.Fatal(err)
	}
	out2 := readTool.Call(context.Background(), mcp.Call{Args: readArgs}).Fit(defaultInlineCap).Text
	if !strings.Contains(out2, "Bravo") || strings.Contains(out2, "Alpha") {
		t.Fatalf("expected L1 caches invalidated after apply_edits, got:\n%s", out2)
	}
}

func TestRunChecksCountsSkippedSeparately(t *testing.T) {
	ws := t.TempDir()
	dbPath := filepath.Join(t.TempDir(), "state.sqlite")
	db, err := store.Open(pathutil.Abs(dbPath), store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	env := config.MapEnv{HomeDir: ws, CwdDir: ws}
	prov := config.NewProvider(env)
	d := Deps{
		Config:    prov,
		Workspace: workspace.NewResolver(prov, env),
		Store:     func() (*store.DB, error) { return db, nil },
		Budget:    10 * time.Second,
	}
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
	dbPath := filepath.Join(t.TempDir(), "state.sqlite")
	db, err := store.Open(pathutil.Abs(dbPath), store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	env := config.MapEnv{HomeDir: ws, CwdDir: ws}
	prov := config.NewProvider(env)
	d := Deps{
		Config:    prov,
		Workspace: workspace.NewResolver(prov, env),
		Store:     func() (*store.DB, error) { return db, nil },
		Budget:    10 * time.Millisecond,
	}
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
	dbPath := filepath.Join(t.TempDir(), "state.sqlite")
	db, err := store.Open(pathutil.Abs(dbPath), store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	env := config.MapEnv{HomeDir: ws, CwdDir: ws}
	prov := config.NewProvider(env)
	d := Deps{
		Config:    prov,
		Workspace: workspace.NewResolver(prov, env),
		Store:     func() (*store.DB, error) { return db, nil },
		Budget:    10 * time.Second,
	}
	tl := findTool(t, d, "run_checks")

	secretA := "sk-ant-api03-" + strings.Repeat("a", 32)
	secretB := "ghp_" + strings.Repeat("b", 36)
	raw, _ := json.Marshal(map[string]any{
		"cwd": ws,
		"commands": []map[string]any{
			{"name": "deploy " + secretA, "command": "echo ok"},
			{"name": "verify " + secretB, "command": "echo ok"},
		},
	})
	_ = tl.Call(context.Background(), mcp.Call{Args: raw, Meta: mcp.Meta{ConversationID: "conv-redact-name"}}).Fit(defaultInlineCap)

	// Query event directly because delivery-only fast_check rows (bytes <= returned_bytes)
	// are excluded from RecentEvents' resume window.
	ev, err := db.Q.GetEventBySeq(1, "conv-redact-name")
	if err != nil || ev == nil {
		t.Fatalf("GetEventBySeq(1): ev=%+v err=%v", ev, err)
	}
	gotPath := ev.Path
	if strings.Contains(gotPath, secretA) || strings.Contains(gotPath, "sk-ant-") {
		t.Fatalf("events.path leaked Anthropic secret: %q", gotPath)
	}
	if strings.Contains(gotPath, secretB) || strings.Contains(gotPath, "ghp_") {
		t.Fatalf("events.path leaked GitHub secret: %q", gotPath)
	}
	if !strings.Contains(gotPath, "[REDACTED:") {
		t.Fatalf("expected redaction marker in events.path, got %q", gotPath)
	}
}

func TestBoundSliceLineAndRenderSliceRangeMarkers(t *testing.T) {
	longLine := strings.Repeat("a", 5000) + strings.Repeat("b", 5000)
	bounded := boundSliceLine(longLine, 4401)
	if !strings.Contains(bounded, "...[omitted]...") {
		t.Fatalf("expected omission marker in boundSliceLine")
	}

	ranged := renderSliceRange("## Slice: big.txt (2000 lines)\n", 2000, 1, 2000, func(ln int) string {
		return strings.Repeat("x", 40)
	})
	if !strings.Contains(ranged, "lines omitted]") {
		t.Fatalf("expected middle line omission marker in renderSliceRange")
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
