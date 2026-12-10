package search

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agy-dart/internal/index"
	"agy-dart/internal/pathutil"
)

func setupTestWorkspace(t *testing.T) (string, *index.Workspace) {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		"src/app.go":         "package main\n\nfunc HelloWorld() string {\n\treturn \"Hello World\"\n}\n",
		"src/util.go":        "package main\n\nfunc helperFunc() {}\nfunc AnotherLine() {}\n",
		"docs/readme.md":     "# Project\nhello world\nsecond line\nthird line\n",
		".env":               "API_KEY=sk-ant-12345678901234567890\n",
		"secrets.json":       `{"API_KEY":"secret"}` + "\n",
		"public.env.example": "API_KEY=placeholder\n",
		"bin/data.bin":       "abc\x00def",
	}
	for rel, content := range files {
		abs := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(abs, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	if err := os.Chtimes(filepath.Join(dir, "src", "app.go"), now.Add(-2*time.Hour), now.Add(-2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(filepath.Join(dir, "docs", "readme.md"), now.Add(-1*time.Hour), now.Add(-1*time.Hour)); err != nil {
		t.Fatal(err)
	}

	ws, err := index.BuildWorkspace(pathutil.Abs(dir), 32<<20)
	if err != nil {
		t.Fatalf("BuildWorkspace: %v", err)
	}
	return dir, ws
}

func TestQueryCaseSensitiveDefaultFalse(t *testing.T) {
	dir, ws := setupTestWorkspace(t)

	for _, run := range []struct {
		name string
		fn   func(Query) (Result, error)
	}{
		{"indexed", func(q Query) (Result, error) { return RunIndexed(ws, q) }},
		{"cold", func(q Query) (Result, error) { return ColdSearch(dir, q) }},
	} {
		t.Run(run.name, func(t *testing.T) {
			res, err := run.fn(Query{Kind: KindText, Pattern: "hello world", DenySensitive: true})
			if err != nil {
				t.Fatalf("search failed: %v", err)
			}
			if len(res.Files) != 2 {
				t.Fatalf("expected 2 files for case-insensitive default, got %d (%+v)", len(res.Files), res.Files)
			}

			resCS, err := run.fn(Query{Kind: KindText, Pattern: "Hello World", CaseSensitive: true, DenySensitive: true})
			if err != nil {
				t.Fatalf("case-sensitive search failed: %v", err)
			}
			if len(resCS.Files) != 1 || resCS.Files[0].File != "src/app.go" {
				t.Fatalf("expected only src/app.go, got %+v", resCS.Files)
			}
		})
	}
}

func TestRegexSafetyF4AndMultiline(t *testing.T) {
	dir, ws := setupTestWorkspace(t)

	unsafePatterns := []struct {
		pat       string
		cs        bool
		multiline bool
	}{
		{`[^a]+A+[^a]+A+!`, true, false},
		{`.+$.+$.+$.+!`, false, true},
		{`\p{L}+\p{L}+!`, false, true},
		{`(\u03c2|\u03c3)+!`, false, false},
	}
	for _, tc := range unsafePatterns {
		q := Query{Kind: KindRegex, Pattern: tc.pat, CaseSensitive: tc.cs, Multiline: tc.multiline}
		if _, err := RunIndexed(ws, q); err == nil || !strings.Contains(err.Error(), "ERROR: Unsafe regex:") {
			t.Fatalf("expected ERROR: Unsafe regex for %q, got %v", tc.pat, err)
		}
		if _, err := ColdSearch(dir, q); err == nil || !strings.Contains(err.Error(), "ERROR: Unsafe regex:") {
			t.Fatalf("cold: expected ERROR: Unsafe regex for %q, got %v", tc.pat, err)
		}
	}

	if err := os.WriteFile(filepath.Join(dir, "docs", "escape.txt"), []byte("foo-bar\nalpha\nbeta\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	resEsc, err := ColdSearch(dir, Query{Kind: KindRegex, Pattern: `foo\-bar`, Multiline: true})
	if err != nil {
		t.Fatalf("expected valid regex for foo\\-bar, got %v", err)
	}
	if resEsc.TotalMatches != 1 || resEsc.Files[0].File != "docs/escape.txt" {
		t.Fatalf("unexpected escape match result: %+v", resEsc)
	}

	resML, err := ColdSearch(dir, Query{Kind: KindRegex, Pattern: `alpha\nbeta`, Multiline: true})
	if err != nil {
		t.Fatalf("multiline regex failed: %v", err)
	}
	if resML.TotalMatches != 1 || resML.Files[0].File != "docs/escape.txt" {
		t.Fatalf("expected multiline match in docs/escape.txt, got %+v", resML)
	}
}

func TestFuzzyMultiTokenAndBasenameBonus(t *testing.T) {
	if s := FuzzyScore("app", "src/app.go"); s <= 0 {
		t.Fatalf("expected positive score for app in src/app.go, got %d", s)
	}
	if s := FuzzyScore("src app", "src/app.go"); s <= 0 {
		t.Fatalf("expected positive multi-token score, got %d", s)
	}
	if s := FuzzyScore("src missing", "src/app.go"); s >= 0 {
		t.Fatalf("expected -1 when any token misses, got %d", s)
	}
	exactBase := FuzzyScore("app.go", "deep/nested/app.go")
	partialBase := FuzzyScore("app.go", "deep/nested/app.go.bak")
	if exactBase <= partialBase {
		t.Fatalf("expected exact basename bonus (%d) > partial (%d)", exactBase, partialBase)
	}

	dir, ws := setupTestWorkspace(t)
	res, err := RunIndexed(ws, Query{Kind: KindFuzzy, Pattern: "src app"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Files) == 0 || res.Files[0].File != "src/app.go" {
		t.Fatalf("expected src/app.go top fuzzy hit, got %+v", res.Files)
	}
	_ = dir
}

func TestOutputModesContextSortAndSensitive(t *testing.T) {
	dir, ws := setupTestWorkspace(t)

	resCount, err := RunIndexed(ws, Query{Kind: KindText, Pattern: "line", Output: OutputCount, DenySensitive: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(resCount.Files) != 2 || resCount.Files[0].File != "docs/readme.md" || resCount.Files[0].Count != 2 {
		t.Fatalf("unexpected OutputCount result: %+v", resCount)
	}

	resFWM, err := RunIndexed(ws, Query{Kind: KindText, Pattern: "line", Output: OutputFilesWithMatches, DenySensitive: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(resFWM.Files) != 2 || resFWM.Files[0].Count != 1 {
		t.Fatalf("unexpected OutputFilesWithMatches result: %+v", resFWM)
	}

	resCtx, err := RunIndexed(ws, Query{Kind: KindText, Pattern: "second", ContextLines: 1, DenySensitive: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(resCtx.Files) != 1 || len(resCtx.Files[0].Lines) != 3 {
		t.Fatalf("expected 3 lines with ContextLines=1, got %+v", resCtx.Files)
	}

	resMtime, err := ColdSearch(dir, Query{Kind: KindText, Pattern: "hello world", Sort: SortMtime, DenySensitive: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(resMtime.Files) != 2 || resMtime.Files[0].File != "docs/readme.md" {
		t.Fatalf("expected newer docs/readme.md first with SortMtime, got %+v", resMtime.Files)
	}

	resSens, err := RunIndexed(ws, Query{Kind: KindText, Pattern: "API_KEY", DenySensitive: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(resSens.Files) != 1 || resSens.Files[0].File != "public.env.example" {
		t.Fatalf("expected only public.env.example when DenySensitive=true, got %+v", resSens.Files)
	}
}

func TestKindGit(t *testing.T) {
	dir := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
		}
	}
	runGit("init")
	runGit("config", "user.email", "test@example.com")
	runGit("config", "user.name", "Test")
	if err := os.WriteFile(filepath.Join(dir, "hello.txt"), []byte("hello git search\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", "hello.txt")
	runGit("commit", "-m", "initial")

	res, err := Run(context.Background(), nil, pathutil.Abs(dir), Query{
		Kind:    KindGit,
		GitArgs: []string{"grep", "-n", "hello"},
	})
	if err != nil {
		t.Fatalf("KindGit failed: %v", err)
	}
	if !strings.Contains(res.GitOutput, "hello.txt:1:hello git search") {
		t.Fatalf("unexpected GitOutput: %q", res.GitOutput)
	}

	if _, err := Run(context.Background(), nil, pathutil.Abs(dir), Query{
		Kind:    KindGit,
		GitArgs: []string{"-c", "core.pager=cat", "status"},
	}); err == nil {
		t.Fatal("expected unsafe -c flag to be rejected")
	}

	resCount, err := Run(context.Background(), nil, pathutil.Abs(dir), Query{
		Kind:    KindGit,
		Pattern: "grep -c hello",
	})
	if err != nil || !strings.Contains(resCount.GitOutput, "hello.txt:1") {
		t.Fatalf("expected git grep -c hello to succeed, got out=%q err=%v", resCount.GitOutput, err)
	}

	resNoMatch, err := Run(context.Background(), nil, pathutil.Abs(dir), Query{
		Kind:    KindGit,
		Pattern: "grep -n DEFINITELY_NOT_FOUND_PATTERN",
	})
	if err != nil {
		t.Fatalf("expected git grep with zero matches to return nil error, got: %v", err)
	}
	if resNoMatch.GitOutput != "" || resNoMatch.TotalMatches != 0 {
		t.Fatalf("expected empty git grep result on zero matches, got: %+v", resNoMatch)
	}
}

func TestNoiseExclusionsAndOptInsAndContextLines20(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"src/main.go":        "package main\nfunc main() { _ = \"NOISE_HIT\" }\n",
		"package-lock.json":  `{"name":"NOISE_HIT"}` + "\n",
		"pnpm-lock.yaml":     "NOISE_HIT: 1\n",
		"yarn.lock":          "NOISE_HIT\n",
		"bun.lock":           "NOISE_HIT\n",
		"Cargo.lock":         "NOISE_HIT\n",
		"go.sum":             "NOISE_HIT v1.0.0\n",
		"uv.lock":            "NOISE_HIT\n",
		"poetry.lock":        "NOISE_HIT\n",
		"composer.lock":      "NOISE_HIT\n",
		"Gemfile.lock":       "NOISE_HIT\n",
		"Podfile.lock":       "NOISE_HIT\n",
		"static/app.min.js":  "var x='NOISE_HIT';\n",
		"static/app.min.css": ".a{content:'NOISE_HIT'}\n",
		"static/app.min.mjs": "export const x='NOISE_HIT';\n",
		"static/app.min.cjs": "exports.x='NOISE_HIT';\n",
		"static/app.js.map":  `{"sources":["NOISE_HIT"]}` + "\n",
	}
	for rel, content := range files {
		abs := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(abs, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "bun.lockb"), []byte("NOISE_HIT\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	var longBuf strings.Builder
	for i := 1; i <= 35; i++ {
		if i == 18 {
			fmt.Fprintf(&longBuf, "line %02d TARGET_CTX_20\n", i)
		} else {
			fmt.Fprintf(&longBuf, "line %02d filler\n", i)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "src", "long.txt"), []byte(longBuf.String()), 0o644); err != nil {
		t.Fatal(err)
	}

	ws, err := index.BuildWorkspace(pathutil.Abs(dir), 32<<20)
	if err != nil {
		t.Fatal(err)
	}

	for _, runner := range []struct {
		name string
		fn   func(Query) (Result, error)
	}{
		{"indexed", func(q Query) (Result, error) { return RunIndexed(ws, q) }},
		{"cold", func(q Query) (Result, error) { return ColdSearch(dir, q) }},
	} {
		t.Run(runner.name, func(t *testing.T) {
			for _, kind := range []Kind{KindText, KindRegex, KindSymbol} {
				res, err := runner.fn(Query{Kind: kind, Pattern: "NOISE_HIT"})
				if err != nil {
					t.Fatalf("kind %s failed: %v", kind, err)
				}
				if len(res.Files) != 1 || res.Files[0].File != "src/main.go" {
					t.Fatalf("kind %s expected only src/main.go (noise excluded), got %+v", kind, res.Files)
				}
			}

			// Opt-in via Glob
			resLock, err := runner.fn(Query{Kind: KindText, Pattern: "NOISE_HIT", Glob: "*.lock"})
			if err != nil || len(resLock.Files) == 0 {
				t.Fatalf("expected *.lock glob opt-in to match lockfiles, got %+v err=%v", resLock.Files, err)
			}
			resSum, err := runner.fn(Query{Kind: KindText, Pattern: "NOISE_HIT", Glob: "go.sum"})
			if err != nil || len(resSum.Files) != 1 || resSum.Files[0].File != "go.sum" {
				t.Fatalf("expected go.sum glob opt-in, got %+v err=%v", resSum.Files, err)
			}
			resMin, err := runner.fn(Query{Kind: KindText, Pattern: "NOISE_HIT", Glob: "*.min.js"})
			if err != nil || len(resMin.Files) != 1 || resMin.Files[0].File != "static/app.min.js" {
				t.Fatalf("expected *.min.js glob opt-in, got %+v err=%v", resMin.Files, err)
			}
			resMap, err := runner.fn(Query{Kind: KindText, Pattern: "NOISE_HIT", Glob: "*.map"})
			if err != nil || len(resMap.Files) != 1 || resMap.Files[0].File != "static/app.js.map" {
				t.Fatalf("expected *.map glob opt-in, got %+v err=%v", resMap.Files, err)
			}

			// Opt-in via SubPath targeting specific file
			resSub, err := runner.fn(Query{Kind: KindText, Pattern: "NOISE_HIT", SubPath: "package-lock.json"})
			if err != nil || len(resSub.Files) != 1 || resSub.Files[0].File != "package-lock.json" {
				t.Fatalf("expected SubPath targeting specific lockfile to opt in, got %+v err=%v", resSub.Files, err)
			}

			// ContextLines up to 20
			resCtx15, err := runner.fn(Query{Kind: KindText, Pattern: "TARGET_CTX_20", ContextLines: 15})
			if err != nil || len(resCtx15.Files) != 1 || len(resCtx15.Files[0].Lines) != 31 {
				t.Fatalf("expected 31 lines for ContextLines=15, got %+v err=%v", resCtx15.Files, err)
			}
			resCtx25, err := runner.fn(Query{Kind: KindText, Pattern: "TARGET_CTX_20", ContextLines: 25})
			if err != nil || len(resCtx25.Files) != 1 || len(resCtx25.Files[0].Lines) != 35 {
				t.Fatalf("expected 35 lines (clamped to 20 before/after), got %+v err=%v", resCtx25.Files, err)
			}
		})
	}
}
