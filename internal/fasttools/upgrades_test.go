package fasttools_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"agy-dart/internal/fasttools"
	"agy-dart/internal/identity"
	"agy-dart/internal/mcp"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/sandbox"
	"agy-dart/internal/sqlite"
	"agy-dart/internal/store"
	"agy-dart/internal/utf8cap"
)

var sourceIDBadgeRE = regexp.MustCompile(`ctx_search\(sourceId:\s*"([^"]+)"\)`)

func sleepAndFailWatchCmd(seconds int) string {
	if runtime.GOOS == "windows" {
		return fmt.Sprintf("Write-Output 'npx vitest --watch'; Start-Sleep -Seconds %d", seconds)
	}
	return fmt.Sprintf("echo npx vitest --watch && sleep %d", seconds)
}

func sleepCmd(seconds int) string {
	if runtime.GOOS == "windows" {
		return fmt.Sprintf("Start-Sleep -Seconds %d", seconds)
	}
	return fmt.Sprintf("sleep %d", seconds)
}

func printCICmd() string {
	if runtime.GOOS == "windows" {
		return `Write-Output "CI=[$env:CI]"`
	}
	return `printf 'CI=[%s]\n' "${CI-}"`
}

func clearCIAndPrintCmd() string {
	if runtime.GOOS == "windows" {
		return `$env:CI=''; Write-Output "CI=[$env:CI]"`
	}
	return `CI= sh -c 'printf "CI=[%s]\n" "${CI-}"'`
}

func exitCodeCmd(code string) string {
	if runtime.GOOS == "windows" {
		return fmt.Sprintf("[Environment]::Exit(%s)", code)
	}
	return "exit " + code
}

func failWithErrorLineCmd(line string) string {
	if runtime.GOOS == "windows" {
		return fmt.Sprintf("Write-Output %q; exit 1", line)
	}
	return fmt.Sprintf("printf '%%s\\n' %q && exit 1", line)
}

func TestReadSlicesSkeletonModeAndSymbols(t *testing.T) {
	wsDir := t.TempDir()
	pySrc := `from dataclasses import dataclass

@dataclass
class UserRepo:
    table: str

    def find_one(self, user_id: str) -> str:
        prefix = "usr_"
        result = prefix + user_id
        return result

def standalone(flag: bool) -> int:
    if flag:
        return 42
    return 0
`
	if err := os.WriteFile(filepath.Join(wsDir, "repo.py"), []byte(pySrc), 0o644); err != nil {
		t.Fatal(err)
	}
	sqlSrc := "CREATE TABLE accounts (id INT PRIMARY KEY);\nCREATE VIEW active_accounts AS SELECT id FROM accounts;\n"
	if err := os.WriteFile(filepath.Join(wsDir, "schema.sql"), []byte(sqlSrc), 0o644); err != nil {
		t.Fatal(err)
	}

	pc := startTestMCP(t, mcp.Compact, fasttools.Deps{Budget: 30 * time.Second})

	// 1. Skeleton mode collapses bodies while keeping signatures & decorators.
	skelTxt, isErr, wire := pc.callTool("read_slices", map[string]any{
		"cwd":      wsDir,
		"outlines": []string{"repo.py", "schema.sql"},
		"mode":     "skeleton",
	})
	if isErr || wire > 8800 {
		t.Fatalf("skeleton read_slices error=%v wire=%d:\n%s", isErr, wire, skelTxt)
	}
	if !strings.Contains(skelTxt, "## Skeleton: repo.py") || !strings.Contains(skelTxt, "def find_one(self, user_id: str) -> str:") {
		t.Fatalf("expected Python skeleton output, got:\n%s", skelTxt)
	}
	if strings.Contains(skelTxt, `prefix = "usr_"`) {
		t.Fatalf("expected method body collapsed in skeleton mode, got:\n%s", skelTxt)
	}
	if !strings.Contains(skelTxt, "accounts") {
		t.Fatalf("expected SQL outline symbols in read_slices, got:\n%s", skelTxt)
	}

	// 2. Direct symbol-body slicing (`path::sym1,Cls.m`).
	symTxt, isErr, wire := pc.callTool("read_slices", map[string]any{
		"cwd":     wsDir,
		"symbols": []string{"repo.py::standalone,UserRepo.find_one,missing_sym"},
	})
	if isErr || wire > 8800 {
		t.Fatalf("symbols read_slices error=%v wire=%d:\n%s", isErr, wire, symTxt)
	}
	if !strings.Contains(symTxt, "## Symbol Slice: repo.py") ||
		!strings.Contains(symTxt, "UserRepo.find_one") ||
		!strings.Contains(symTxt, `prefix = "usr_"`) ||
		!strings.Contains(symTxt, "standalone") ||
		!strings.Contains(symTxt, "[not found] missing_sym") {
		t.Fatalf("unexpected symbol slice output:\n%s", symTxt)
	}

	// 3. Invalid mode rejected cleanly.
	errTxt, isErr, _ := pc.callTool("read_slices", map[string]any{
		"cwd":      wsDir,
		"outlines": []string{"repo.py"},
		"mode":     "bogus",
	})
	if !isErr || !strings.Contains(errTxt, "invalid mode") {
		t.Fatalf("expected invalid mode error, got isErr=%v: %s", isErr, errTxt)
	}
}

func TestRunChecksFailFastCWatchHydrateCrashAndOverflow(t *testing.T) {
	wsDir := t.TempDir()
	dbDir := t.TempDir()
	storeFn := openTestStore(t, dbDir)

	// Prepare workspace file for error hydration + sensitive file check.
	if err := os.MkdirAll(filepath.Join(wsDir, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wsDir, "src", "calc.go"), []byte("package src\n\nfunc broken() {\n\tbadSymbol()\n\treturn\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wsDir, ".env"), []byte("SECRET_KEY=super_secret_env\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	pc := startTestMCP(t, mcp.Compact, fasttools.Deps{
		Budget: 30 * time.Second,
		Store:  storeFn,
	})

	// 1. failFast sequential: fails on #1, skips #2 queued.
	sentinel := filepath.Join(wsDir, "second_ran.txt")
	secondCmd := fmt.Sprintf("touch %q", sentinel)
	if runtime.GOOS == "windows" {
		secondCmd = fmt.Sprintf("Set-Content -Path %q -Value 'ran'", sentinel)
	}
	ffSeqTxt, isErr, _ := pc.callTool("run_checks", map[string]any{
		"cwd":         wsDir,
		"concurrency": 1,
		"failFast":    true,
		"commands": []any{
			map[string]any{"name": "first-fail", "command": failWithErrorLineCmd("src/calc.go:4:2: undefined: badSymbol")},
			map[string]any{"name": "queued-second", "command": secondCmd},
		},
	})
	if isErr {
		t.Fatalf("run_checks protocol error: %s", ffSeqTxt)
	}
	if !strings.Contains(ffSeqTxt, "[SKIPPED] queued-second") || !strings.Contains(ffSeqTxt, "skipped (failFast)") {
		t.Fatalf("expected failFast skip for queued command, got:\n%s", ffSeqTxt)
	}
	if _, statErr := os.Stat(sentinel); !os.IsNotExist(statErr) {
		t.Fatalf("second command executed despite failFast:\n%s", ffSeqTxt)
	}
	// Error hydration included for src/calc.go:4:2.
	if !strings.Contains(ffSeqTxt, "Error context:") || !strings.Contains(ffSeqTxt, "> 4 | \tbadSymbol()") {
		t.Fatalf("expected error hydration snippet in run_checks failure output:\n%s", ffSeqTxt)
	}

	// 2. failFast concurrent cancellation: slow in-flight sibling cancelled cleanly.
	quickFailCmd := "echo boom && exit 1"
	if runtime.GOOS == "windows" {
		quickFailCmd = "Write-Output 'boom'; exit 1"
	}
	ffParTxt, isErr, _ := pc.callTool("run_checks", map[string]any{
		"cwd":         wsDir,
		"concurrency": 2,
		"failFast":    true,
		"commands": []any{
			map[string]any{"name": "quick-fail", "command": quickFailCmd},
			map[string]any{"name": "slow-sibling", "command": sleepCmd(5)},
		},
	})
	if isErr {
		t.Fatalf("run_checks concurrent failFast error: %s", ffParTxt)
	}
	if !strings.Contains(ffParTxt, "[CANCELLED") || !strings.Contains(ffParTxt, "cancelled (failFast)") {
		t.Fatalf("expected cancelled sibling with cancelled (failFast), got:\n%s", ffParTxt)
	}

	// 3. Default CI=1 (when parent env has CI unset) + explicit CI="" override inside command.
	prevCI, hadCI := os.LookupEnv("CI")
	_ = os.Unsetenv("CI")
	t.Cleanup(func() {
		if hadCI {
			_ = os.Setenv("CI", prevCI)
		} else {
			_ = os.Unsetenv("CI")
		}
	})
	ciTxt, isErr, _ := pc.callTool("run_checks", map[string]any{
		"cwd": wsDir,
		"commands": []any{
			map[string]any{"name": "ci-default", "command": printCICmd()},
			map[string]any{"name": "ci-empty", "command": clearCIAndPrintCmd()},
		},
	})
	if isErr {
		t.Fatalf("ci run_checks failed: %s", ciTxt)
	}
	if !strings.Contains(ciTxt, "CI=[1]") || !strings.Contains(ciTxt, "CI=[]") {
		t.Fatalf("expected CI=[1] default and CI=[] explicit override, got:\n%s", ciTxt)
	}

	// 4. Watch-mode timeout hint + Crash diagnostics (POSIX 137; live Windows NTSTATUS on Windows).
	diagCmds := []any{
		map[string]any{"name": "watch-to", "command": sleepAndFailWatchCmd(4), "timeoutSec": 1},
		map[string]any{"name": "oom-137", "command": exitCodeCmd("137")},
	}
	if runtime.GOOS == "windows" {
		diagCmds = append(diagCmds, map[string]any{"name": "nt-access", "command": exitCodeCmd("-1073741819")})
	}
	diagTxt, isErr, _ := pc.callTool("run_checks", map[string]any{
		"cwd":      wsDir,
		"commands": diagCmds,
	})
	if isErr {
		t.Fatalf("diag run_checks failed: %s", diagTxt)
	}
	if !strings.Contains(diagTxt, "watch/dev-server") {
		t.Fatalf("expected watch-mode timeout hint, got:\n%s", diagTxt)
	}
	if !strings.Contains(diagTxt, "SIGKILL / exit 137") {
		t.Fatalf("expected exit 137 SIGKILL/OOM label, got:\n%s", diagTxt)
	}
	if runtime.GOOS == "windows" {
		if !strings.Contains(diagTxt, "0xC0000005") || !strings.Contains(diagTxt, "STATUS_ACCESS_VIOLATION") {
			t.Fatalf("expected Windows NTSTATUS ACCESS_VIOLATION diagnostic, got:\n%s", diagTxt)
		}
	}

	// 5. Overflow archiving into SQLite FTS5 with secret redaction & NO spill files.
	bigLine := "NEEDLE_ARCHIVED_LINE token=ghp_1234567890abcdef1234567890abcdef123456"
	var cmdScript string
	if runtime.GOOS == "windows" {
		cmdScript = fmt.Sprintf(`1..220 | ForEach-Object { Write-Output "$_ %s" }`, bigLine)
	} else {
		cmdScript = fmt.Sprintf(`i=1; while [ "$i" -le 220 ]; do echo "$i %s"; i=$((i+1)); done`, bigLine)
	}
	archTxt, isErr, wire := pc.callTool("run_checks", map[string]any{
		"cwd":      wsDir,
		"maxChars": 1500,
		"commands": []any{
			map[string]any{"name": "big-out", "command": cmdScript},
		},
	})
	if isErr || wire > 8800 {
		t.Fatalf("archive run_checks failed err=%v wire=%d:\n%s", isErr, wire, archTxt)
	}
	m := sourceIDBadgeRE.FindStringSubmatch(archTxt)
	if m == nil {
		t.Fatalf("expected ctx_search(sourceId: ...) footer in overflow run_checks output:\n%s", archTxt)
	}
	sourceID := m[1]

	// Confirm archived content is searchable in SQLite FTS5 and secret was redacted!
	db, _ := storeFn()
	sr, sErr := db.Search(store.SearchQuery{
		Queries:  []string{"NEEDLE_ARCHIVED_LINE"},
		SourceID: sourceID,
		Worktree: wsDir,
		Scope:    "all",
	})
	if sErr != nil || len(sr.Hits) == 0 {
		t.Fatalf("expected searchable archived FTS5 hit for sourceId %s (err=%v, hits=%d)", sourceID, sErr, len(sr.Hits))
	}
	if strings.Contains(sr.Hits[0].Snippet, "ghp_1234567890abcdef") {
		t.Fatalf("expected secret redacted before FTS5 archival, got snippet:\n%s", sr.Hits[0].Snippet)
	}
	if _, statErr := os.Stat(filepath.Join(dbDir, "spills")); !os.IsNotExist(statErr) {
		t.Fatalf("spills directory must never be created: %v", statErr)
	}
}

func TestApplyEditsDiffAliasAutoShiftVerifyCwdAndArchive(t *testing.T) {
	wsDir := t.TempDir()
	outsideDir := t.TempDir()
	dbDir := t.TempDir()
	storeFn := openTestStore(t, dbDir)

	var content strings.Builder
	for i := 1; i <= 75; i++ {
		switch i {
		case 30:
			content.WriteString("func shiftedTarget() int {\n\treturn 1\n}\n")
		case 72:
			content.WriteString("func aliasTarget() string { return \"old\" }\n")
		default:
			content.WriteString("// padding line\n")
		}
	}
	targetFile := filepath.Join(wsDir, "app.go")
	if err := os.WriteFile(targetFile, []byte(content.String()), 0o644); err != nil {
		t.Fatal(err)
	}

	pc := startTestMCP(t, mcp.Compact, fasttools.Deps{
		Budget: 30 * time.Second,
		Store:  storeFn,
	})

	// 1. Conflicting canonical + alias fields rejected with 0 files modified.
	confTxt, isErr, _ := pc.callTool("apply_edits", map[string]any{
		"cwd": wsDir,
		"edits": []any{
			map[string]any{
				"path": "app.go",
				"hunks": []any{
					map[string]any{
						"target":      "foo",
						"oldText":     "bar",
						"replacement": "baz",
					},
				},
			},
		},
	})
	if !isErr || !strings.Contains(confTxt, "0 files modified") || !strings.Contains(confTxt, "disagree") {
		t.Fatalf("expected conflicting alias rejection with 0 files modified, got isErr=%v:\n%s", isErr, confTxt)
	}

	// 2. Escaping verify.cwd blocked by default with 0 files modified.
	escTxt, isErr, _ := pc.callTool("apply_edits", map[string]any{
		"cwd":    wsDir,
		"verify": map[string]any{"command": "echo hi", "cwd": outsideDir},
		"edits": []any{
			map[string]any{
				"path":  "app.go",
				"hunks": []any{map[string]any{"oldText": `return "old"`, "newText": `return "new"`}},
			},
		},
	})
	if !isErr || !strings.Contains(escTxt, "0 files modified") || !strings.Contains(escTxt, "AGY_DART_ALLOW_OUTSIDE_VERIFY_CWD=1") {
		t.Fatalf("expected verify.cwd escape rejection, got isErr=%v:\n%s", isErr, escTxt)
	}
	rawAfterEsc, _ := os.ReadFile(targetFile)
	if !strings.Contains(string(rawAfterEsc), `return "old"`) {
		t.Fatal("file must not be modified when verify.cwd fails validation")
	}

	// 3. Auto-shifted <=50 lines + oldText/newText coercion + diff: true + verify overflow archive.
	bigVerify := "VERIFY_NEEDLE_ARCHIVE secret=ghp_zzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzz"
	var vCmd string
	if runtime.GOOS == "windows" {
		vCmd = fmt.Sprintf(`1..120 | ForEach-Object { Write-Output "$_ %s" }`, bigVerify)
	} else {
		vCmd = fmt.Sprintf(`i=1; while [ "$i" -le 120 ]; do echo "$i %s"; i=$((i+1)); done`, bigVerify)
	}
	okTxt, isErr, wire := pc.callTool("apply_edits", map[string]any{
		"cwd":            wsDir,
		"diff":           true,
		"maxVerifyChars": 600,
		"verify":         map[string]any{"command": vCmd},
		"edits": []any{
			map[string]any{
				"path": "app.go",
				"hunks": []any{
					// Drifted from L1-L3 to L30-L32 (gap < 50)
					map[string]any{
						"oldText":   "func shiftedTarget() int {\n\treturn 1\n}",
						"newText":   "func shiftedTarget() int {\n\treturn 42\n}",
						"startLine": 1,
						"endLine":   3,
					},
					map[string]any{
						"old_string": `return "old"`,
						"new_string": `return "new"`,
					},
				},
			},
		},
	})
	if isErr || wire > 8800 {
		t.Fatalf("apply_edits failed isErr=%v wire=%d:\n%s", isErr, wire, okTxt)
	}
	if !strings.Contains(okTxt, "auto-shifted L1-3->L30") {
		t.Fatalf("expected auto-shifted annotation in receipt, got:\n%s", okTxt)
	}
	if !strings.Contains(okTxt, "## Diffs") || !strings.Contains(okTxt, "--- a/app.go") || !strings.Contains(okTxt, "+\treturn 42") {
		t.Fatalf("expected unified diff block in output, got:\n%s", okTxt)
	}
	if m := sourceIDBadgeRE.FindStringSubmatch(okTxt); m == nil {
		t.Fatalf("expected FTS5 archive footer for truncated verify output, got:\n%s", okTxt)
	}

	// 4. Opt-out AGY_DART_ALLOW_OUTSIDE_VERIFY_CWD=1 allows external verify.cwd.
	t.Setenv("AGY_DART_ALLOW_OUTSIDE_VERIFY_CWD", "1")
	optTxt, isErr, _ := pc.callTool("apply_edits", map[string]any{
		"cwd":    wsDir,
		"verify": map[string]any{"command": "echo OUTSIDE_VERIFY_OK", "cwd": outsideDir},
		"edits": []any{
			map[string]any{
				"path":  "app.go",
				"hunks": []any{map[string]any{"target": `return "new"`, "replacement": `return "final"`}},
			},
		},
	})
	if isErr || !strings.Contains(optTxt, "OUTSIDE_VERIFY_OK") {
		t.Fatalf("expected outside verify.cwd opt-out to succeed, got isErr=%v:\n%s", isErr, optTxt)
	}
}

func TestBatchSearchOverflowArchivingAndRedaction(t *testing.T) {
	wsDir := t.TempDir()
	dbDir := t.TempDir()
	storeFn := openTestStore(t, dbDir)

	var sb strings.Builder
	for i := 0; i < 200; i++ {
		fmt.Fprintf(&sb, "line %03d SEARCH_OVERFLOW_NEEDLE secret=ghp_1234567890abcdef1234567890abcdef123456\n", i)
	}
	if err := os.WriteFile(filepath.Join(wsDir, "big.txt"), []byte(sb.String()), 0o644); err != nil {
		t.Fatal(err)
	}

	pc := startTestMCP(t, mcp.Compact, fasttools.Deps{
		Budget: 30 * time.Second,
		Store:  storeFn,
	})
	txt, isErr, wire := pc.callTool("batch_search", map[string]any{
		"cwd":      wsDir,
		"maxChars": 1200,
		"queries": []any{
			map[string]any{"type": "text", "pattern": "SEARCH_OVERFLOW_NEEDLE", "maxResults": 100},
		},
	})
	if isErr || wire > 8800 {
		t.Fatalf("batch_search overflow failed isErr=%v wire=%d:\n%s", isErr, wire, txt)
	}
	m := sourceIDBadgeRE.FindStringSubmatch(txt)
	if m == nil {
		t.Fatalf("expected archived sourceId footer in batch_search overflow, got:\n%s", txt)
	}
	db, _ := storeFn()
	sr, err := db.Search(store.SearchQuery{
		Queries:  []string{"SEARCH_OVERFLOW_NEEDLE"},
		SourceID: m[1],
		Worktree: wsDir,
		Scope:    "all",
	})
	if err != nil || len(sr.Hits) == 0 {
		t.Fatalf("archived batch_search output not found in FTS5 (err=%v, hits=%d)", err, len(sr.Hits))
	}
	if strings.Contains(sr.Hits[0].Snippet, "ghp_1234567890abcdef") {
		t.Fatalf("expected secret redacted in archived batch_search hit:\n%s", sr.Hits[0].Snippet)
	}
}

func TestToolSchemasExposeNewUpgradeFields(t *testing.T) {
	for _, profile := range []mcp.Profile{mcp.Compact, mcp.Full} {
		pc := startTestMCP(t, profile, fasttools.Deps{Budget: 10 * time.Second})
		raw, _ := pc.call("tools/list", map[string]any{})
		s := string(raw)
		for _, field := range []string{`"mode"`, `"symbols"`, `"diff"`, `"failFast"`} {
			if !strings.Contains(s, field) {
				t.Fatalf("profile %v missing schema field %s", profile, field)
			}
		}
	}
}

func TestCompactFastToolsSchemaBudgetAndDescriptions(t *testing.T) {
	const maxCompactToolsBytes = 2950

	compactPC := startTestMCP(t, mcp.Compact, fasttools.Deps{Budget: 10 * time.Second})
	compactRaw, _ := compactPC.call("tools/list", map[string]any{})
	var compactEnv struct {
		Result struct {
			Tools json.RawMessage `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(compactRaw, &compactEnv); err != nil {
		t.Fatalf("unmarshal compact tools/list: %v", err)
	}
	compactBytes := len(strings.TrimSpace(string(compactEnv.Result.Tools)))
	if compactBytes > maxCompactToolsBytes {
		t.Fatalf("compact tools/list bytes = %d, want <= %d", compactBytes, maxCompactToolsBytes)
	}

	var compactTools []struct {
		Name        string          `json:"name"`
		Description string          `json:"description"`
		InputSchema json.RawMessage `json:"inputSchema"`
	}
	if err := json.Unmarshal(compactEnv.Result.Tools, &compactTools); err != nil {
		t.Fatalf("unmarshal compact tools array: %v", err)
	}
	descByName := make(map[string]string, len(compactTools))
	for _, tool := range compactTools {
		descByName[tool.Name] = tool.Description
		schemaStr := string(tool.InputSchema)
		for _, redundant := range []string{`"minItems"`, `"maxItems"`, `"minimum"`, `"maximum"`, `"toolSummary"`} {
			if strings.Contains(schemaStr, redundant) {
				t.Fatalf("compact %s inputSchema still contains redundant key %s", tool.Name, redundant)
			}
		}
	}
	for _, want := range []string{"symbol", "related"} {
		if !strings.Contains(descByName["batch_search"], want) {
			t.Fatalf("batch_search compact description %q missing %q", descByName["batch_search"], want)
		}
	}
	for _, want := range []string{"skeleton", "symbols"} {
		if !strings.Contains(descByName["read_slices"], want) {
			t.Fatalf("read_slices compact description %q missing %q", descByName["read_slices"], want)
		}
	}

	fullPC := startTestMCP(t, mcp.Full, fasttools.Deps{Budget: 10 * time.Second})
	fullRaw, _ := fullPC.call("tools/list", map[string]any{})
	var fullEnv struct {
		Result struct {
			Tools []struct {
				Name        string          `json:"name"`
				Annotations json.RawMessage `json:"annotations"`
				InputSchema struct {
					Properties map[string]map[string]any `json:"properties"`
				} `json:"inputSchema"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(fullRaw, &fullEnv); err != nil {
		t.Fatalf("unmarshal full tools/list: %v", err)
	}
	if len(fullEnv.Result.Tools) != 4 {
		t.Fatalf("full tools count = %d, want 4", len(fullEnv.Result.Tools))
	}
	for _, tool := range fullEnv.Result.Tools {
		if len(tool.Annotations) == 0 {
			t.Fatalf("full %s missing annotations", tool.Name)
		}
		if _, ok := tool.InputSchema.Properties["toolSummary"]; !ok {
			t.Fatalf("full %s missing toolSummary property", tool.Name)
		}
		for propName, prop := range tool.InputSchema.Properties {
			if desc, _ := prop["description"].(string); desc == "" {
				t.Fatalf("full %s.%s missing description", tool.Name, propName)
			}
		}
	}
}

func TestReadSlicesGoRustTSQualifiedMethods(t *testing.T) {
	wsDir := t.TempDir()
	goSrc := `package demo

type A struct{}
type B struct{}
type Box[T any] struct{ V T }

func (a *A) Run() string {
	return "go-A"
}

func (b B) Run() string {
	return "go-B"
}

func (g *Box[T]) Run() string {
	return "go-Box"
}
`
	rsSrc := `pub struct A;

impl A {
    pub fn run(&self) -> &'static str {
        "rust-A"
    }
}

pub struct Boxed<T>(T);

impl<T: Clone> Display for Boxed<T> {
    fn run(&self) -> &'static str {
        "rust-Boxed"
    }
}
`
	tsSrc := `export class A {
  run(): string {
    return "ts-A";
  }
}
`
	if err := os.WriteFile(filepath.Join(wsDir, "two.go"), []byte(goSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wsDir, "r.rs"), []byte(rsSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wsDir, "t.ts"), []byte(tsSrc), 0o644); err != nil {
		t.Fatal(err)
	}

	pc := startTestMCP(t, mcp.Compact, fasttools.Deps{Budget: 30 * time.Second})

	symTxt, isErr, wire := pc.callTool("read_slices", map[string]any{
		"cwd":     wsDir,
		"symbols": []string{"two.go::A.Run,B.Run", "r.rs::A.run", "t.ts::A.run"},
	})
	if isErr || wire > 8800 {
		t.Fatalf("read_slices symbols error=%v wire=%d:\n%s", isErr, wire, symTxt)
	}
	if strings.Contains(symTxt, "[not found]") {
		t.Fatalf("expected all qualified symbols found, got:\n%s", symTxt)
	}
	for _, want := range []string{`return "go-A"`, `return "go-B"`, `"rust-A"`, `return "ts-A";`} {
		if !strings.Contains(symTxt, want) {
			t.Fatalf("expected %q in symbol slice output:\n%s", want, symTxt)
		}
	}

	// Bare method name Run still works cleanly in Go.
	bareTxt, isErr, _ := pc.callTool("read_slices", map[string]any{
		"cwd":     wsDir,
		"symbols": []string{"two.go::Run"},
	})
	if isErr || !strings.Contains(bareTxt, `return "go-A"`) || !strings.Contains(bareTxt, `return "go-B"`) {
		t.Fatalf("expected bare Go Run query to match receiver methods:\n%s", bareTxt)
	}
}

func TestANSISecretRedactionAndNoSensitiveHydrationUnderDefaultConfig(t *testing.T) {
	wsDir := t.TempDir()
	dbDir := t.TempDir()
	storeFn := openTestStore(t, dbDir)

	// Sensitive files for hydration boundary check under default config (sensitiveFileGuard: "off").
	if err := os.MkdirAll(filepath.Join(wsDir, "conf"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wsDir, ".env"), []byte("DOTENV_SECRET=root_env_secret_123\nSECOND_SECRET=line2_secret_456\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wsDir, "conf", ".env"), []byte("CONF_SECRET=conf_env_secret_789\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wsDir, ".env.local"), []byte("LOCAL_SECRET=local_env_secret_abc\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wsDir, "id.pem"), []byte("-----BEGIN PRIVATE KEY-----\nPEM_SECRET_BODY\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wsDir, "ok.txt"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	pc := startTestMCP(t, mcp.Compact, fasttools.Deps{
		Budget: 30 * time.Second,
		Store:  storeFn,
	})

	// 1. ANSI-wrapped secrets in run_checks (compact + full) and SQLite chunks/chunks_tri.
	ghToken := "ghp_1234567890abcdef1234567890abcdef1234"
	awsKey := "AKIAIOSFODNN7EXAMPLE"
	var bigSecretCmd string
	if runtime.GOOS == "windows" {
		scriptPath := filepath.Join(wsDir, "emit_ansi.ps1")
		scriptBody := fmt.Sprintf("$e = [char]27\n1..160 | ForEach-Object { Write-Output \"$_ ANSI_NEEDLE $e[31m%s$e[0m $e[32m%s$e[0m\" }\n", ghToken, awsKey)
		if err := os.WriteFile(scriptPath, []byte(scriptBody), 0o644); err != nil {
			t.Fatal(err)
		}
		bigSecretCmd = `& .\emit_ansi.ps1`
	} else {
		scriptPath := filepath.Join(wsDir, "emit_ansi.sh")
		scriptBody := fmt.Sprintf("i=1; while [ \"$i\" -le 160 ]; do printf '%%d ANSI_NEEDLE \\033[31m%s\\033[0m \\033[32m%s\\033[0m\\n' \"$i\"; i=$((i+1)); done\n", ghToken, awsKey)
		if err := os.WriteFile(scriptPath, []byte(scriptBody), 0o755); err != nil {
			t.Fatal(err)
		}
		bigSecretCmd = `sh ./emit_ansi.sh`
	}

	for _, mode := range []string{"compact", "full"} {
		outTxt, isErr, wire := pc.callTool("run_checks", map[string]any{
			"cwd":        wsDir,
			"outputMode": mode,
			"maxChars":   1500,
			"commands": []any{
				map[string]any{"name": "ansi-sec-" + mode, "command": bigSecretCmd},
			},
		})
		if isErr || wire > 8800 {
			t.Fatalf("run_checks (%s) failed err=%v wire=%d:\n%s", mode, isErr, wire, outTxt)
		}
		if strings.Contains(outTxt, "ghp_") || strings.Contains(outTxt, "AKIA") {
			t.Fatalf("raw secret leaked in run_checks %s output:\n%s", mode, outTxt)
		}
		m := sourceIDBadgeRE.FindStringSubmatch(outTxt)
		if m == nil {
			t.Fatalf("expected archive footer in %s output:\n%s", mode, outTxt)
		}
		db, _ := storeFn()
		sr, sErr := db.Search(store.SearchQuery{
			Queries:  []string{"ANSI_NEEDLE"},
			SourceID: m[1],
			Worktree: wsDir,
			Scope:    "all",
		})
		if sErr != nil || len(sr.Hits) == 0 {
			t.Fatalf("expected archived ANSI_NEEDLE in %s mode (err=%v, hits=%d)", mode, sErr, len(sr.Hits))
		}
		rawDB, oErr := sqlite.Open(db.DBPath(), sqlite.Options{ReadOnly: true})
		if oErr != nil {
			t.Fatalf("open readonly sqlite: %v", oErr)
		}
		var cnt int
		if err := rawDB.QueryRow(
			"SELECT COUNT(*) FROM chunks WHERE source_id = ? AND (body LIKE '%ghp_%' OR body LIKE '%AKIA%')",
			m[1],
		).Scan(&cnt); err != nil || cnt != 0 {
			_ = rawDB.Close()
			t.Fatalf("raw secret found in SQLite chunks for sourceId %s (cnt=%d, err=%v)", m[1], cnt, err)
		}
		if err := rawDB.QueryRow(
			"SELECT COUNT(*) FROM chunks_tri WHERE source_id = ? AND (body LIKE '%ghp_%' OR body LIKE '%AKIA%')",
			m[1],
		).Scan(&cnt); err != nil || cnt != 0 {
			_ = rawDB.Close()
			t.Fatalf("raw secret found in SQLite chunks_tri for sourceId %s (cnt=%d, err=%v)", m[1], cnt, err)
		}
		_ = rawDB.Close()
	}

	// Also verify apply_edits(verify) strips ANSI before redaction.
	editTxt, isErr, wire := pc.callTool("apply_edits", map[string]any{
		"cwd":            wsDir,
		"maxVerifyChars": 1000,
		"verify":         map[string]any{"command": bigSecretCmd},
		"edits": []any{
			map[string]any{
				"path":  "ok.txt",
				"hunks": []any{map[string]any{"target": "hello", "replacement": "hello!"}},
			},
		},
	})
	if isErr || wire > 8800 {
		t.Fatalf("apply_edits ansi verify failed err=%v wire=%d:\n%s", isErr, wire, editTxt)
	}
	if strings.Contains(editTxt, "ghp_") || strings.Contains(editTxt, "AKIA") {
		t.Fatalf("raw secret leaked in apply_edits(verify) output:\n%s", editTxt)
	}

	// 2. Error hydration under default config MUST NOT hydrate sensitive files.
	absEnv := filepath.Join(wsDir, ".env")
	var sensErrCmd string
	if runtime.GOOS == "windows" {
		sensErrCmd = fmt.Sprintf(`Write-Output './.env:1: err1'; Write-Output 'conf/.env:1: err2'; Write-Output %q; Write-Output '.env.local:1: err4'; Write-Output 'id.pem:1: err5'; exit 1`, absEnv+":2: err3")
	} else {
		sensErrCmd = fmt.Sprintf(`printf './.env:1: err1\nconf/.env:1: err2\n%s:2: err3\n.env.local:1: err4\nid.pem:1: err5\n' && exit 1`, absEnv)
	}
	hydTxt, isErr, _ := pc.callTool("run_checks", map[string]any{
		"cwd": wsDir,
		"commands": []any{
			map[string]any{"name": "sens-hyd", "command": sensErrCmd},
		},
	})
	if isErr {
		t.Fatalf("run_checks protocol error: %s", hydTxt)
	}
	for _, leak := range []string{"DOTENV_SECRET", "SECOND_SECRET", "CONF_SECRET", "LOCAL_SECRET", "PEM_SECRET_BODY", "Error context:"} {
		if strings.Contains(hydTxt, leak) {
			t.Fatalf("sensitive file hydrated under default config (%q):\n%s", leak, hydTxt)
		}
	}
	// Small failure must NOT be archived unnecessarily.
	if strings.Contains(hydTxt, "ctx_search(sourceId:") {
		t.Fatalf("small failure must not be archived to SQLite:\n%s", hydTxt)
	}
}

func TestBatchSearchCachedArchiveFooterAndAnonymousSession(t *testing.T) {
	for _, k := range []string{"ANTIGRAVITY_ROOT_CONVERSATION_ID", "ANTIGRAVITY_PARENT_CONVERSATION_ID", "ANTIGRAVITY_CONVERSATION_ID", "CONVERSATION_ID"} {
		t.Setenv(k, "")
	}
	wsDir := t.TempDir()
	dbDir := t.TempDir()
	storeFn := openTestStore(t, dbDir)

	var sb strings.Builder
	for i := 0; i < 160; i++ {
		fmt.Fprintf(&sb, "row %03d CACHE_FOOTER_NEEDLE padding_text_value\n", i)
	}
	if err := os.WriteFile(filepath.Join(wsDir, "big.txt"), []byte(sb.String()), 0o644); err != nil {
		t.Fatal(err)
	}

	pc := startTestMCP(t, mcp.Compact, fasttools.Deps{
		Budget: 30 * time.Second,
		Cache:  fasttools.NewSearchCache(),
		Store:  storeFn,
	})

	// Send call with NO _meta (no conversationId/sessionId) to exercise AnonymousSession alignment.
	callNoMeta := func(name string, args any) string {
		t.Helper()
		raw, n := pc.call("tools/call", map[string]any{
			"name":      name,
			"arguments": args,
		})
		if n > 8800 {
			t.Fatalf("wire exceeded 8800: %d", n)
		}
		var resp struct {
			Result struct {
				Content []struct {
					Text string `json:"text"`
				} `json:"content"`
			} `json:"result"`
		}
		if err := json.Unmarshal(raw, &resp); err != nil || len(resp.Result.Content) == 0 {
			t.Fatalf("bad response: %s (%v)", string(raw), err)
		}
		return resp.Result.Content[0].Text
	}

	reqArgs := map[string]any{
		"cwd":      wsDir,
		"maxChars": 1200,
		"queries": []any{
			map[string]any{"type": "text", "pattern": "CACHE_FOOTER_NEEDLE", "maxResults": 100},
		},
	}
	txt1 := callNoMeta("batch_search", reqArgs)
	m1 := sourceIDBadgeRE.FindStringSubmatch(txt1)
	if m1 == nil {
		t.Fatalf("first batch_search overflow missing archive footer:\n%s", txt1)
	}

	// Second identical call hits SearchCache and MUST retain the archive footer.
	txt2 := callNoMeta("batch_search", reqArgs)
	m2 := sourceIDBadgeRE.FindStringSubmatch(txt2)
	if m2 == nil || m2[1] != m1[1] {
		t.Fatalf("cached batch_search lost archive footer:\nfirst:\n%s\nsecond:\n%s", txt1, txt2)
	}

	// Confirm indexed under AnonymousSession(realRoot), NOT "default".
	cr, err := pathutil.ConfirmRoot(wsDir)
	if err != nil {
		t.Fatal(err)
	}
	expectedSess := identity.AnonymousSession(string(cr.Real()))
	db, _ := storeFn()
	sr, err := db.Search(store.SearchQuery{
		Queries:   []string{"CACHE_FOOTER_NEEDLE"},
		SourceID:  m1[1],
		SessionID: expectedSess,
		Worktree:  string(cr.Real()),
		Scope:     "session",
	})
	if err != nil || len(sr.Hits) == 0 {
		t.Fatalf("archived overflow not searchable under AnonymousSession %q (err=%v, hits=%d)", expectedSess, err, len(sr.Hits))
	}
}

func TestPartialCaptureSeamScrubbingAndFooter(t *testing.T) {
	wsDir := t.TempDir()
	dbDir := t.TempDir()
	storeFn := openTestStore(t, dbDir)
	root, err := pathutil.ConfirmRoot(wsDir)
	if err != nil {
		t.Fatal(err)
	}
	sessID := identity.AnonymousSession(string(root.Real()))
	deps := fasttools.Deps{Budget: 30 * time.Second, Store: storeFn}

	fullSecret := "ghp_1234567890abcdef1234567890abcdef1234"
	headHalf := fullSecret[:20] // "ghp_1234567890abcdef"
	tailHalf := fullSecret[20:] // "1234567890abcdef1234"

	cases := []struct {
		name      string
		output    sandbox.Output
		wantHead  string
		wantTail  string
		wantErrIn string
	}{
		{
			name: "multiline_head_tail_secret_sliced_at_seam",
			output: sandbox.Output{
				Stdout:     "SAFE_HEAD_LINE_1\nSAFE_HEAD_LINE_2\ntoken=" + headHalf,
				StdoutTail: tailHalf + "\nSAFE_TAIL_LINE_1\nSAFE_TAIL_LINE_2\n",
				Stderr:     "ERR_HEAD_OK\nauth=" + headHalf,
				StderrTail: tailHalf + "\nERR_TAIL_OK\n",
				Truncated:  true,
			},
			wantHead:  "SAFE_HEAD_LINE_1",
			wantTail:  "SAFE_TAIL_LINE_1",
			wantErrIn: "ERR_TAIL_OK",
		},
		{
			name: "single_huge_line_without_newlines",
			output: sandbox.Output{
				Stdout:     "SINGLE_HEAD_TOKEN token=" + headHalf,
				StdoutTail: tailHalf + " SINGLE_TAIL_TOKEN",
				Truncated:  true,
			},
			wantHead: "SINGLE_HEAD_TOKEN",
			wantTail: "SINGLE_TAIL_TOKEN",
		},
	}

	db, err := storeFn()
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			inline := fasttools.CombineCheckInlineOutputForTest(tc.output)
			if strings.Contains(inline, "ghp_") {
				t.Fatalf("inline output leaked partial secret at seam:\n%s", inline)
			}

			combined, partial := fasttools.CombineCheckFullOutputForTest(tc.output)
			if !partial {
				t.Fatalf("expected partial=true for tail-captured output")
			}
			if !strings.Contains(combined, tc.wantHead) || !strings.Contains(combined, tc.wantTail) {
				t.Fatalf("expected preserved safe head/tail in combined output:\n%s", combined)
			}
			if tc.wantErrIn != "" && !strings.Contains(combined, tc.wantErrIn) {
				t.Fatalf("expected preserved stderr tail %q in combined output:\n%s", tc.wantErrIn, combined)
			}
			if strings.Contains(combined, "ghp_") || strings.Contains(combined, headHalf) || strings.Contains(combined, tailHalf) {
				t.Fatalf("combined output retained sliced secret fragment across seam:\n%s", combined)
			}

			footer, ok := fasttools.ArchiveOverflowToStoreWithModeForTest(context.Background(), deps, root, sessID, "run_checks", combined, partial)
			if !ok {
				t.Fatalf("archiveOverflowToStoreWithMode returned ok=false")
			}
			if !strings.Contains(footer, "captured output archived (middle omitted): ctx_search(sourceId: ") {
				t.Fatalf("expected partial capture footer wording, got %q", footer)
			}
			m := sourceIDBadgeRE.FindStringSubmatch(footer)
			if m == nil {
				t.Fatalf("missing sourceId in footer: %q", footer)
			}
			sourceID := m[1]

			// Verify ZERO ghp_ fragment (even partial) exists in SQLite chunks / chunks_tri.
			rawDB, oErr := sqlite.Open(db.DBPath(), sqlite.Options{ReadOnly: true})
			if oErr != nil {
				t.Fatalf("open readonly sqlite: %v", oErr)
			}
			for _, tbl := range []string{"chunks", "chunks_tri"} {
				var cnt int
				q := fmt.Sprintf("SELECT COUNT(*) FROM %s WHERE source_id = ? AND (body LIKE '%%ghp_%%' OR body LIKE ? OR body LIKE ?)", tbl)
				if err := rawDB.QueryRow(q, sourceID, "%"+headHalf+"%", "%"+tailHalf+"%").Scan(&cnt); err != nil || cnt != 0 {
					_ = rawDB.Close()
					t.Fatalf("secret fragment found in SQLite %s for sourceId %s (cnt=%d, err=%v)", tbl, sourceID, cnt, err)
				}
			}
			_ = rawDB.Close()

			// Verify wire response stays <= 8,800 B even with a huge body and longer partial footer.
			hugeBody := strings.Repeat("A", 9500)
			budget := utf8cap.Budget(utf8cap.MaxWireBytes - 200)
			wireText := fasttools.FitPartialVerifyResponseForTest(context.Background(), deps, root, sessID, "Applied 1 edit", tc.output, hugeBody, budget)
			if !strings.Contains(wireText, "captured output archived (middle omitted)") {
				t.Fatalf("expected partial archive footer in fitted response, got:\n%s", wireText)
			}
			envelope, mErr := json.Marshal(map[string]any{
				"jsonrpc": "2.0",
				"id":      1,
				"result": map[string]any{
					"content": []map[string]any{{"type": "text", "text": wireText}},
				},
			})
			if mErr != nil {
				t.Fatal(mErr)
			}
			if len(envelope) > utf8cap.MaxWireBytes {
				t.Fatalf("wire response exceeded %d bytes: got %d", utf8cap.MaxWireBytes, len(envelope))
			}
		})
	}

	// Non-partial overflow still keeps the full output archived wording.
	fullFooter, ok := fasttools.ArchiveOverflowToStoreWithModeForTest(context.Background(), deps, root, sessID, "run_checks", "FULL_OUTPUT_LINE_OK\n", false)
	if !ok || !strings.Contains(fullFooter, "full output archived: ctx_search(sourceId: ") {
		t.Fatalf("expected full output archived footer when partial=false, got ok=%v footer=%q", ok, fullFooter)
	}

	// Multi-line PEM private key split right across the Head/Tail seam must NOT leave raw key lines in SQLite.
	pemHead := "prefix ok\n-----BEGIN PRIVATE KEY-----\nMIIEvQIBADANBgkqhkiG9w0BAQEFAASCBKcwggSjAgEAAoIBAQCSEAMHEAD001\nMIIEvQIBADANBgkqhkiG9w0BAQEFAASCBKcwggSjAgEAAoIBAQCSEAMHEAD002"
	pemTail := "MIIEvQIBADANBgkqhkiG9w0BAQEFAASCBKcwggSjAgEAAoIBAQCSEAMTAIL001\nMIIEvQIBADANBgkqhkiG9w0BAQEFAASCBKcwggSjAgEAAoIBAQCSEAMTAIL002\n-----END PRIVATE KEY-----\nsuffix ok\n"
	pemCombined, pemPartial := fasttools.CombineCheckFullOutputForTest(sandbox.Output{
		Stdout:     pemHead,
		StdoutTail: pemTail,
		Truncated:  true,
	})
	if !pemPartial {
		t.Fatalf("expected partial=true for PEM seam split")
	}
	for _, leaked := range []string{"BEGIN PRIVATE KEY", "END PRIVATE KEY", "SEAMHEAD001", "SEAMHEAD002", "SEAMTAIL001", "SEAMTAIL002"} {
		if strings.Contains(pemCombined, leaked) {
			t.Fatalf("multi-line PEM fragment %q leaked across seam:\n%s", leaked, pemCombined)
		}
	}
	if !strings.Contains(pemCombined, "prefix ok") || !strings.Contains(pemCombined, "suffix ok") {
		t.Fatalf("expected surrounding non-PEM lines preserved, got:\n%s", pemCombined)
	}

	// Non-key banners like "-----BEGIN TEST REPORT-----" / "-----END TEST REPORT-----"
	// MUST NOT wipe normal log output across the seam.
	bannerHead := "-----BEGIN TEST REPORT-----\n" + strings.Repeat("log line ok\n", 200) + "FAIL: important_test\npartial_tail_line"
	bannerTail := "partial_head_line\nTAIL_KEEP_BEFORE\n-----END TEST REPORT-----\nTAIL_KEEP_AFTER\n"
	bannerCombined, _ := fasttools.CombineCheckFullOutputForTest(sandbox.Output{
		Stdout:     bannerHead,
		StdoutTail: bannerTail,
		Truncated:  true,
	})
	for _, want := range []string{"-----BEGIN TEST REPORT-----", "FAIL: important_test", "TAIL_KEEP_BEFORE", "-----END TEST REPORT-----", "TAIL_KEEP_AFTER"} {
		if !strings.Contains(bannerCombined, want) {
			t.Fatalf("non-PEM banner wiped expected output %q:\n%s", want, bannerCombined)
		}
	}
}

func TestApplyEditsVerifyCwdBlocksWindowsJunction(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows-only directory junction test")
	}

	wsDir := t.TempDir()
	outsideDir := t.TempDir()
	targetFile := filepath.Join(wsDir, "app.go")
	orig := "package app\n\nfunc Value() int { return 1 }\n"
	if err := os.WriteFile(targetFile, []byte(orig), 0o644); err != nil {
		t.Fatal(err)
	}

	jnPath := filepath.Join(wsDir, "out_jn")
	out, err := exec.Command("cmd", "/c", "mklink", "/J", jnPath, outsideDir).CombinedOutput()
	if err != nil {
		t.Fatalf("mklink /J failed: %v\n%s", err, string(out))
	}
	t.Cleanup(func() { _ = os.Remove(jnPath) })

	pc := startTestMCP(t, mcp.Compact, fasttools.Deps{Budget: 30 * time.Second})
	respTxt, isErr, wire := pc.callTool("apply_edits", map[string]any{
		"cwd":    wsDir,
		"verify": map[string]any{"command": "echo SHOULD_NOT_RUN", "cwd": "out_jn"},
		"edits": []any{
			map[string]any{
				"path":  "app.go",
				"hunks": []any{map[string]any{"target": "return 1", "replacement": "return 2"}},
			},
		},
	})
	if wire > utf8cap.MaxWireBytes {
		t.Fatalf("wire exceeded %d: %d", utf8cap.MaxWireBytes, wire)
	}
	if !isErr || !strings.Contains(respTxt, "0 files modified") || !strings.Contains(respTxt, "AGY_DART_ALLOW_OUTSIDE_VERIFY_CWD=1") {
		t.Fatalf("expected verify.cwd Windows junction escape rejection before edits, got isErr=%v:\n%s", isErr, respTxt)
	}
	after, readErr := os.ReadFile(targetFile)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if string(after) != orig {
		t.Fatalf("target file was modified despite verify.cwd Windows junction escape:\n%s", string(after))
	}

	// Volume GUID junction (mklink /J ws\vjunc \\?\Volume{...}\...\outside) MUST also be blocked
	// for both apply_edits file creation and verify.cwd.
	outsideReal, rErr := pathutil.Real(pathutil.Abs(outsideDir))
	if rErr != nil {
		t.Fatalf("Real(outsideDir) failed: %v", rErr)
	}
	volDrive := filepath.VolumeName(string(outsideReal))
	if len(volDrive) == 2 && volDrive[1] == ':' {
		volOut, vErr := exec.Command("mountvol", volDrive+`\`, "/L").CombinedOutput()
		volGUID := strings.TrimSpace(string(volOut))
		if vErr == nil && strings.HasPrefix(strings.ToLower(volGUID), `\\?\volume{`) {
			relWithoutDrive := strings.TrimLeft(string(outsideReal)[len(volDrive):], `\`)
			volTarget := strings.TrimRight(volGUID, `\`) + `\` + relWithoutDrive
			vjnPath := filepath.Join(wsDir, "vjunc")
			outV, mkErr := exec.Command("cmd", "/c", "mklink", "/J", vjnPath, volTarget).CombinedOutput()
			if mkErr != nil {
				t.Fatalf("mklink /J volume GUID failed: %v\n%s", mkErr, string(outV))
			}
			t.Cleanup(func() { _ = os.Remove(vjnPath) })

			createTxt, createIsErr, _ := pc.callTool("apply_edits", map[string]any{
				"cwd": wsDir,
				"edits": []any{
					map[string]any{
						"path":   "vjunc/pwn.txt",
						"create": "pwned\n",
					},
				},
			})
			if !createIsErr {
				t.Fatalf("expected apply_edits create through Volume GUID junction to fail, got:\n%s", createTxt)
			}
			if _, statErr := os.Stat(filepath.Join(outsideDir, "pwn.txt")); statErr == nil {
				t.Fatalf("apply_edits created file outside workspace through Volume GUID junction")
			}

			verTxt, verIsErr, _ := pc.callTool("apply_edits", map[string]any{
				"cwd":    wsDir,
				"verify": map[string]any{"command": "echo SHOULD_NOT_RUN", "cwd": "vjunc"},
				"edits": []any{
					map[string]any{
						"path":  "app.go",
						"hunks": []any{map[string]any{"target": "return 1", "replacement": "return 2"}},
					},
				},
			})
			if !verIsErr || !strings.Contains(verTxt, "0 files modified") || !strings.Contains(verTxt, "AGY_DART_ALLOW_OUTSIDE_VERIFY_CWD=1") {
				t.Fatalf("expected verify.cwd Volume GUID junction escape rejection, got isErr=%v:\n%s", verIsErr, verTxt)
			}
		}
	}
}
