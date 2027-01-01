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
		{"cold", func(q Query) (Result, error) { return ColdSearchCtx(context.Background(), dir, q) }},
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
		{`(a+)+$`, false, false},
		{`([a-zA-Z]+)*`, false, false},
		{`(a|aa)+`, false, false},
		{`(.*a){20}`, false, true},
	}
	for _, tc := range unsafePatterns {
		q := Query{Kind: KindRegex, Pattern: tc.pat, CaseSensitive: tc.cs, Multiline: tc.multiline}
		if _, err := RunIndexed(ws, q); err == nil || !strings.Contains(err.Error(), "ERROR: Unsafe regex:") {
			t.Fatalf("expected ERROR: Unsafe regex for %q, got %v", tc.pat, err)
		}
		if _, err := ColdSearchCtx(context.Background(), dir, q); err == nil || !strings.Contains(err.Error(), "ERROR: Unsafe regex:") {
			t.Fatalf("cold: expected ERROR: Unsafe regex for %q, got %v", tc.pat, err)
		}
	}

	if err := os.WriteFile(filepath.Join(dir, "docs", "escape.txt"), []byte("foo-bar\nfoo 1 bar 2 baz\nline:42:ok\nxyzAAA\nalpha\nbeta\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	wsWithEscape, err := index.BuildWorkspace(pathutil.Abs(dir), 32<<20)
	if err != nil {
		t.Fatalf("BuildWorkspace after escape.txt: %v", err)
	}
	for _, pat := range []struct {
		pattern string
		cs      bool
	}{
		{`foo.*bar.*baz`, false},
		{`.*:\d+.*`, false},
		{`[^a]+A+`, true},
	} {
		q := Query{Kind: KindRegex, Pattern: pat.pattern, CaseSensitive: pat.cs}
		res, err := ColdSearchCtx(context.Background(), dir, q)
		if err != nil || res.TotalMatches == 0 {
			t.Fatalf("cold: normal regex %q should compile and match cleanly, got res=%+v err=%v", pat.pattern, res, err)
		}
		idxRes, err := RunIndexed(wsWithEscape, q)
		if err != nil || idxRes.TotalMatches != res.TotalMatches {
			t.Fatalf("indexed: normal regex %q mismatch: idx=%+v cold=%+v err=%v", pat.pattern, idxRes, res, err)
		}
	}
	resEsc, err := ColdSearchCtx(context.Background(), dir, Query{Kind: KindRegex, Pattern: `foo\-bar`, Multiline: true})
	if err != nil {
		t.Fatalf("expected valid regex for foo\\-bar, got %v", err)
	}
	if resEsc.TotalMatches != 1 || resEsc.Files[0].File != "docs/escape.txt" {
		t.Fatalf("unexpected escape match result: %+v", resEsc)
	}

	resML, err := ColdSearchCtx(context.Background(), dir, Query{Kind: KindRegex, Pattern: `alpha\nbeta`, Multiline: true})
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

	limited, err := ColdSearchCtx(context.Background(), dir, Query{Kind: KindRegex, Pattern: "Project|package|func|return", ContextLines: 1, MaxResults: 3, DenySensitive: true})
	if err != nil {
		t.Fatal(err)
	}
	if !limited.Truncated || limited.TotalMatches != 3 || len(limited.Files) != 2 {
		t.Fatalf("expected two files sharing three matches, got %+v", limited)
	}
	lines := limited.Files[1].Lines
	if len(lines) != 4 || lines[3].LineNumber != 4 || lines[3].IsMatch {
		t.Fatalf("expected the return line as context for the last match, got %+v", lines)
	}

	resMtime, err := ColdSearchCtx(context.Background(), dir, Query{Kind: KindText, Pattern: "hello world", Sort: SortMtime, DenySensitive: true})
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
		{"cold", func(q Query) (Result, error) { return ColdSearchCtx(context.Background(), dir, q) }},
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

func TestRegexTrigramCandidateNarrowingSoundness(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"alpha.go": "package p\nfunc SiblingDataRoot() {}\n",
		"beta.go":  "package p\nfunc ResolveRepoPath() {}\n",
		"gamma.go": "package p\n// 中文註解與無關內容\nvar count = 12345\n",
		"fold.go":  "package p\n// \u212aelvin and \u017fymbol\n",
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	ws, err := index.BuildWorkspace(pathutil.Abs(dir), 0)
	if err != nil {
		t.Fatal(err)
	}

	candsCI, ok := lookupRegexCandidates(ws, `(?i)SiblingDataRoot|ResolveRepoPath`)
	if !ok {
		t.Fatalf("expected case-insensitive alternation regex to narrow candidates")
	}
	snap := ws.FilesSnapshot()
	for _, fid := range candsCI {
		if snap[fid].RelPosix == "gamma.go" {
			t.Fatalf("expected unrelated CJK file gamma.go to be excluded from candidates, got %v", candsCI)
		}
	}
	candsCS, ok := lookupRegexCandidates(ws, `SiblingDataRoot|ResolveRepoPath`)
	if !ok || len(candsCS) != 2 {
		t.Fatalf("expected case-sensitive alternation regex to narrow to exactly 2 files, got ok=%v cands=%v", ok, candsCS)
	}

	if _, ok := lookupRegexCandidates(ws, `(?i)a.*b|[0-9]{4}`); ok {
		t.Fatalf("expected unconstrained alternation to fall back to full scan")
	}
	if ids, ok := lookupRegexCandidates(ws, `(?i)中文註解`); !ok || len(ids) != 1 || snap[ids[0]].RelPosix != "gamma.go" {
		t.Fatalf("expected uncased literal to narrow to gamma.go, got ok=%v ids=%v", ok, ids)
	}

	cases := []Query{
		{Kind: KindRegex, Pattern: `SiblingDataRoot|ResolveRepoPath`, Output: OutputFilesWithMatches},
		{Kind: KindRegex, Pattern: `func\s+SiblingDataRoot\(`, Output: OutputFilesWithMatches},
		{Kind: KindSymbol, Pattern: `ResolveRepoPath`, Output: OutputFilesWithMatches},
		{Kind: KindSymbol, Pattern: `中文註解與無關內容`, Output: OutputFilesWithMatches},
		{Kind: KindRegex, Pattern: `kelvin`, CaseSensitive: false, Output: OutputFilesWithMatches},
		{Kind: KindRegex, Pattern: `symbol`, CaseSensitive: false, Output: OutputFilesWithMatches},
		{Kind: KindRegex, Pattern: `[0-9]{5}`, Output: OutputFilesWithMatches},
		{Kind: KindRegex, Pattern: `NoSuchIdentifierAnywhere`, Output: OutputFilesWithMatches},
	}
	for _, q := range cases {
		idxRes, err := RunIndexed(ws, q)
		if err != nil {
			t.Fatalf("RunIndexed(%+v): %v", q, err)
		}
		coldRes, err := ColdSearchCtx(context.Background(), dir, q)
		if err != nil {
			t.Fatalf("ColdSearchCtx(%+v): %v", q, err)
		}
		if len(idxRes.Files) != len(coldRes.Files) {
			t.Fatalf("indexed vs cold mismatch for %+v: indexed=%+v cold=%+v", q, idxRes.Files, coldRes.Files)
		}
		for i := range idxRes.Files {
			if idxRes.Files[i].File != coldRes.Files[i].File {
				t.Fatalf("file mismatch at %d for %+v: %q vs %q", i, q, idxRes.Files[i].File, coldRes.Files[i].File)
			}
		}
	}
}

func TestZeroAllocByteScannerCRLFContextAndUnicodeFoldParity(t *testing.T) {
	dir := t.TempDir()
	crlfBody := "line1\r\nfunc AlphaHit() {}\r\nline3\r\nfunc BetaHit() {}\r\nline5\r\n"
	unicodeBody := "Turkish \u0130stanbul\nKelvin \u212aelvin_mark\nLong \u017fymbol_mark\n缓存line3 line3预览\n"
	if err := os.WriteFile(filepath.Join(dir, "crlf.go"), []byte(crlfBody), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "uni.txt"), []byte(unicodeBody), 0o644); err != nil {
		t.Fatal(err)
	}

	ws, err := index.BuildWorkspace(pathutil.Abs(dir), 0)
	if err != nil {
		t.Fatal(err)
	}

	res, err := RunIndexed(ws, Query{
		Kind:         KindRegex,
		Pattern:      `AlphaHit|BetaHit`,
		ContextLines: 1,
		MaxResults:   1,
		Output:       OutputContent,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Truncated || len(res.Files) != 1 || len(res.Files[0].Lines) != 3 {
		t.Fatalf("expected truncated 3 lines (ctx=1 around line 2), got %+v", res)
	}
	for _, lm := range res.Files[0].Lines {
		if strings.Contains(lm.Text, "\r") {
			t.Fatalf("expected CR stripped from line %d: %q", lm.LineNumber, lm.Text)
		}
	}

	cntRes, err := RunIndexed(ws, Query{Kind: KindRegex, Pattern: `AlphaHit|BetaHit`, Output: OutputCount})
	if err != nil || len(cntRes.Files) != 1 || cntRes.Files[0].Count != 2 {
		t.Fatalf("expected count=2 for alternation, got %+v err=%v", cntRes, err)
	}

	for _, tc := range []struct {
		kind Query
		want string
	}{
		{Query{Kind: KindText, Pattern: "istanbul", CaseSensitive: false, Output: OutputFilesWithMatches}, "uni.txt"},
		{Query{Kind: KindText, Pattern: "İ", SubPath: "crlf.go", Output: OutputFilesWithMatches}, "crlf.go"},
		{Query{Kind: KindText, Pattern: "kelvin_mark", CaseSensitive: false, Output: OutputFilesWithMatches}, "uni.txt"},
		{Query{Kind: KindRegex, Pattern: "kelvin_mark|symbol_mark", CaseSensitive: false, Output: OutputFilesWithMatches}, "uni.txt"},
		{Query{Kind: KindSymbol, Pattern: "line3", Output: OutputFilesWithMatches}, "crlf.go"},
	} {
		idxR, err := RunIndexed(ws, tc.kind)
		if err != nil || len(idxR.Files) != 1 || idxR.Files[0].File != tc.want {
			t.Fatalf("RunIndexed(%+v) = %+v err=%v", tc.kind, idxR, err)
		}
		coldR, err := ColdSearchCtx(context.Background(), dir, tc.kind)
		if err != nil || len(coldR.Files) != 1 || coldR.Files[0].File != tc.want {
			t.Fatalf("ColdSearchCtx(%+v) = %+v err=%v", tc.kind, coldR, err)
		}
	}

	complexRes, err := RunIndexed(ws, Query{
		Kind:          KindRegex,
		Pattern:       `alpha.*hit`,
		CaseSensitive: false,
		Output:        OutputCount,
	})
	if err != nil || len(complexRes.Files) != 1 || complexRes.Files[0].Count != 1 {
		t.Fatalf("expected coregex complex regex match count=1, got %+v err=%v", complexRes, err)
	}

	mlRes, err := RunIndexed(ws, Query{
		Kind:      KindRegex,
		Pattern:   `AlphaHit\(\) \{\}\nline3`,
		Multiline: true,
		Output:    OutputFilesWithMatches,
	})
	if err != nil || len(mlRes.Files) != 1 || mlRes.Files[0].File != "crlf.go" {
		t.Fatalf("expected coregex multiline match in crlf.go, got %+v err=%v", mlRes, err)
	}
}

func TestNonASCIICaseInsensitiveAlternationRegression(t *testing.T) {
	dir := t.TempDir()
	body := "use of DEPRECATED symbol\n系統警告訊息\n發生错误代碼\n"
	if err := os.WriteFile(filepath.Join(dir, "sample.txt"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	ws, err := index.BuildWorkspace(pathutil.Abs(dir), 0)
	if err != nil {
		t.Fatal(err)
	}
	q := Query{
		Kind:          KindRegex,
		Pattern:       `\bwarn(?:ing)?\b|\bdeprecated\b|警告|错误`,
		CaseSensitive: false,
		Output:        OutputCount,
	}
	idxRes, err := RunIndexed(ws, q)
	if err != nil || len(idxRes.Files) != 1 || idxRes.Files[0].Count != 3 {
		t.Fatalf("RunIndexed non-ASCII (?i) alternation failed: res=%+v err=%v", idxRes, err)
	}
	coldRes, err := ColdSearchCtx(context.Background(), dir, q)
	if err != nil || len(coldRes.Files) != 1 || coldRes.Files[0].Count != 3 {
		t.Fatalf("ColdSearchCtx non-ASCII (?i) alternation failed: res=%+v err=%v", coldRes, err)
	}
}

func TestKindGitSensitiveGuardAndSubPathContainment(t *testing.T) {
	dir := t.TempDir()
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "leak.txt"), []byte("OUTSIDE_MARKER\n"), 0o644); err != nil {
		t.Fatal(err)
	}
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
	if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte(".env\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("SHARED_TOKEN=sk-ant-api03-abcdefghijklmnopqrstuvwxyz123456\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sub", "app.txt"), []byte("SHARED_TOKEN=ghp_1234567890abcdefghijklmnopqrstuvwxyz\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", ".gitignore", "sub/app.txt")
	runGit("commit", "-m", "initial")

	// 1. DenySensitive=true rejects --no-exclude-standard on git grep.
	if _, err := Run(context.Background(), nil, pathutil.Abs(dir), Query{
		Kind:          KindGit,
		Pattern:       "grep --untracked --no-exclude-standard SHARED_TOKEN",
		DenySensitive: true,
	}); err == nil {
		t.Fatal("expected --no-exclude-standard to be rejected when DenySensitive=true")
	}

	// 2. DenySensitive=true filters out .env matches (even with --untracked) and redacts secrets in non-sensitive files.
	// Force-add .env so git grep would see it if not filtered.
	runGit("add", "-f", ".env")
	runGit("commit", "-m", "add env")

	res, err := Run(context.Background(), nil, pathutil.Abs(dir), Query{
		Kind:          KindGit,
		Pattern:       "grep -n SHARED_TOKEN",
		DenySensitive: true,
	})
	if err != nil {
		t.Fatalf("KindGit grep failed: %v", err)
	}
	if strings.Contains(res.GitOutput, ".env:") || strings.Contains(res.GitOutput, "sk-ant-") {
		t.Fatalf("expected .env match to be filtered out, got %q", res.GitOutput)
	}
	if !strings.Contains(res.GitOutput, "sub/app.txt:1:SHARED_TOKEN=[REDACTED:GITHUB_TOKEN]") {
		t.Fatalf("expected non-sensitive file output to be present and redacted, got %q", res.GitOutput)
	}

	// Also verify file:text format (without -n) filters .env.
	resNoLine, err := Run(context.Background(), nil, pathutil.Abs(dir), Query{
		Kind:          KindGit,
		Pattern:       "grep SHARED_TOKEN",
		DenySensitive: true,
	})
	if err != nil {
		t.Fatalf("KindGit grep without -n failed: %v", err)
	}
	if strings.Contains(resNoLine.GitOutput, ".env:") {
		t.Fatalf("expected .env: match without -n to be filtered out, got %q", resNoLine.GitOutput)
	}

	// 3. Out-of-workspace SubPath returns an error instead of widening to workspace root.
	ws, err := index.BuildWorkspace(pathutil.Abs(dir), 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, badSub := range []string{"../outside", outside} {
		if _, err := Run(context.Background(), ws, pathutil.Abs(dir), Query{Kind: KindText, Pattern: "SHARED_TOKEN", SubPath: badSub}); err == nil {
			t.Fatalf("RunIndexed expected error for escaping SubPath %q", badSub)
		}
		if _, err := ColdSearchCtx(context.Background(), dir, Query{Kind: KindText, Pattern: "SHARED_TOKEN", SubPath: badSub}); err == nil {
			t.Fatalf("ColdSearchCtx expected error for escaping SubPath %q", badSub)
		}
		if _, err := Run(context.Background(), ws, pathutil.Abs(dir), Query{Kind: KindGit, Pattern: "grep SHARED_TOKEN", SubPath: badSub}); err == nil {
			t.Fatalf("KindGit expected error for escaping SubPath %q", badSub)
		}
	}
	// Valid SubPaths ("", ".", "sub") still succeed.
	for _, okSub := range []string{"", ".", "sub"} {
		if r, err := Run(context.Background(), ws, pathutil.Abs(dir), Query{Kind: KindText, Pattern: "SHARED_TOKEN", SubPath: okSub, DenySensitive: true}); err != nil || len(r.Files) == 0 {
			t.Fatalf("expected valid SubPath %q to succeed, got files=%+v err=%v", okSub, r.Files, err)
		}
	}
}

func TestSearchLineAnchoredRegexUnicodeFoldMultilineCRLF(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"kelvin_lf.txt":   "header\n\u212aelvin\nfooter\n",
		"kelvin_crlf.txt": "header\r\n\u212aelvin\r\nfooter\r\n",
		"socks_lf.txt":    "header\n\u017focks\nfooter\n",
		"socks_crlf.txt":  "header\r\n\u017focks\r\nfooter\r\n",
		"miss_kelvin.txt": "header\nunrelated \u212a line\nfooter\n",
		"miss_socks.txt":  "header\nunrelated \u017f line\nfooter\n",
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ws, err := index.BuildWorkspace(pathutil.Abs(dir), 0)
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		pattern   string
		wantFiles []string
		wantLine  int
		wantText  string
	}{
		{
			pattern:   `^kelvin$`,
			wantFiles: []string{"kelvin_crlf.txt", "kelvin_lf.txt"},
			wantLine:  2,
			wantText:  "\u212aelvin",
		},
		{
			pattern:   `^socks$`,
			wantFiles: []string{"socks_crlf.txt", "socks_lf.txt"},
			wantLine:  2,
			wantText:  "\u017focks",
		},
	}

	for _, tc := range cases {
		for _, runner := range []struct {
			name string
			fn   func(Query) (Result, error)
		}{
			{"indexed", func(q Query) (Result, error) { return RunIndexed(ws, q) }},
			{"cold", func(q Query) (Result, error) { return ColdSearchCtx(context.Background(), dir, q) }},
		} {
			q := Query{
				Kind:          KindRegex,
				Pattern:       tc.pattern,
				CaseSensitive: false,
				Multiline:     false,
				Output:        OutputContent,
			}
			res, err := runner.fn(q)
			if err != nil {
				t.Fatalf("%s %s error: %v", runner.name, tc.pattern, err)
			}
			if len(res.Files) != len(tc.wantFiles) {
				t.Fatalf("%s %s got %d files (%+v), want %v", runner.name, tc.pattern, len(res.Files), res.Files, tc.wantFiles)
			}
			for i, wantFile := range tc.wantFiles {
				fm := res.Files[i]
				if fm.File != wantFile {
					t.Fatalf("%s %s file[%d] = %q, want %q", runner.name, tc.pattern, i, fm.File, wantFile)
				}
				if len(fm.Lines) != 1 || fm.Lines[0].LineNumber != tc.wantLine || fm.Lines[0].Text != tc.wantText {
					t.Fatalf("%s %s %s lines = %+v, want line %d %q", runner.name, tc.pattern, wantFile, fm.Lines, tc.wantLine, tc.wantText)
				}
			}
		}
	}

	pureCases := []struct {
		pattern   string
		wantFiles []string
	}{
		{pattern: `kelvin`, wantFiles: []string{"kelvin_crlf.txt", "kelvin_lf.txt"}},
		{pattern: `socks`, wantFiles: []string{"socks_crlf.txt", "socks_lf.txt"}},
	}
	for _, tc := range pureCases {
		res, err := RunIndexed(ws, Query{
			Kind:          KindRegex,
			Pattern:       tc.pattern,
			CaseSensitive: false,
			Multiline:     false,
			Output:        OutputFilesWithMatches,
		})
		if err != nil {
			t.Fatalf("pure %s error: %v", tc.pattern, err)
		}
		if len(res.Files) != len(tc.wantFiles) {
			t.Fatalf("pure %s got files %+v, want %v", tc.pattern, res.Files, tc.wantFiles)
		}
		for i, wantFile := range tc.wantFiles {
			if res.Files[i].File != wantFile {
				t.Fatalf("pure %s file[%d] = %q, want %q", tc.pattern, i, res.Files[i].File, wantFile)
			}
		}
	}
}

func TestMatchContentLinesSplittingAndModes(t *testing.T) {
	qMatchAll := Query{Kind: KindRegex, Pattern: `^.*$`, Output: OutputContent}
	mAll, err := compileQueryMatcher(qMatchAll)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		data string
		want []string
	}{
		{"trailing_lf", "a\nb\n", []string{"a", "b"}},
		{"no_trailing_lf", "a\nb", []string{"a", "b"}},
		{"crlf", "a\r\nb\r\n", []string{"a", "b"}},
		{"double_cr_single_trim", "a\r\r\nb\r", []string{"a\r", "b"}},
		{"empty_lines", "\n\n", []string{"", ""}},
	} {
		lines, cnt, trunc := matchContentLines([]byte(tc.data), qMatchAll, mAll, 10, 0)
		if trunc || cnt != len(tc.want) || len(lines) != len(tc.want) {
			t.Fatalf("%s: got lines=%+v cnt=%d trunc=%v, want %d lines", tc.name, lines, cnt, trunc, len(tc.want))
		}
		for i, w := range tc.want {
			if lines[i].LineNumber != i+1 || lines[i].Text != w || !lines[i].IsMatch {
				t.Fatalf("%s[%d]: got %+v, want line %d %q", tc.name, i, lines[i], i+1, w)
			}
		}
	}

	data := []byte("head\r\nhit1\r\nhit2\r\ntail")
	qHit := Query{Kind: KindText, Pattern: "hit", Output: OutputContent}
	mHit, err := compileQueryMatcher(qHit)
	if err != nil {
		t.Fatal(err)
	}
	lines, cnt, trunc := matchContentLines(data, qHit, mHit, 1, 0)
	if !trunc || cnt != 1 || len(lines) != 1 || lines[0].LineNumber != 2 || lines[0].Text != "hit1" || !lines[0].IsMatch {
		t.Fatalf("ctx=0 cap=1: got lines=%+v cnt=%d trunc=%v", lines, cnt, trunc)
	}
	lines, cnt, trunc = matchContentLines(data, qHit, mHit, 1, 1)
	if !trunc || cnt != 1 || len(lines) != 3 || lines[0].Text != "head" || lines[1].Text != "hit1" || !lines[1].IsMatch || lines[2].Text != "hit2" || lines[2].IsMatch {
		t.Fatalf("ctx=1 cap=1: got lines=%+v cnt=%d trunc=%v", lines, cnt, trunc)
	}
	qCount := Query{Kind: KindText, Pattern: "hit", Output: OutputCount}
	lines, cnt, trunc = matchContentLines(data, qCount, mHit, 1, 2)
	if lines != nil || cnt != 2 || trunc {
		t.Fatalf("count mode: got lines=%+v cnt=%d trunc=%v", lines, cnt, trunc)
	}
	qFWM := Query{Kind: KindText, Pattern: "hit", Output: OutputFilesWithMatches}
	lines, cnt, trunc = matchContentLines(data, qFWM, mHit, 1, 2)
	if lines != nil || cnt != 1 || trunc {
		t.Fatalf("files_with_matches mode: got lines=%+v cnt=%d trunc=%v", lines, cnt, trunc)
	}
}
