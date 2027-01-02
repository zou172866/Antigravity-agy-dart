package ignore

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestProfilesAndPruned(t *testing.T) {
	walk := Pruned(ProfileWalk)
	snap := Pruned(ProfileSnapshot)
	rg := Pruned(ProfileRipgrep)

	for _, must := range []string{".git", "node_modules", "dist", "build", "target", "coverage", "__pycache__", ".venv", ".next"} {
		if _, ok := walk[must]; !ok {
			t.Fatalf("ProfileWalk missing %s", must)
		}
		if _, ok := snap[must]; !ok {
			t.Fatalf("ProfileSnapshot missing %s", must)
		}
		if _, ok := rg[must]; !ok {
			t.Fatalf("ProfileRipgrep missing %s", must)
		}
	}
	if _, ok := walk[".worktrees"]; !ok {
		t.Fatal("ProfileWalk should include .worktrees")
	}
	if _, ok := snap["vendor"]; !ok {
		t.Fatal("ProfileSnapshot should include vendor")
	}

	delete(walk, ".git")
	if _, ok := Pruned(ProfileWalk)[".git"]; !ok {
		t.Fatal("Pruned returned shared map")
	}
}

func TestNestedIgnoreOverridesAndNegation(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte("*.log\n!keep.log\nbuild-out/\n/toponly.txt\n#comment\n\\#hash.txt\n\\!bang.txt\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(root, "sub")
	if err := os.MkdirAll(filepath.Join(sub, "deep"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, ".gitignore"), []byte("!subkeep.log\n/localonly.txt\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, ".antigravityignore"), []byte("secret-notes/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "deep", ".rgignore"), []byte("!deep.log\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	m := Load(root, ProfileWalk)

	cases := []struct {
		path  string
		isDir bool
		want  bool
	}{
		{"app.log", false, true},
		{"keep.log", false, false},
		{"build-out/a.js", false, true},
		{"toponly.txt", false, true},
		{"sub/toponly.txt", false, false},
		{"#hash.txt", false, true},
		{"!bang.txt", false, true},
		{"sub/app.log", false, true},
		{"sub/subkeep.log", false, false},
		{"sub/localonly.txt", false, true},
		{"sub/deep/localonly.txt", false, false},
		{"sub/secret-notes/a.md", false, true},
		{"sub/deep/deep.log", false, false},
		{"node_modules/pkg/index.js", false, true},
		{".git/config", false, true},
	}

	for _, tc := range cases {
		if got := m.Ignored(tc.path, tc.isDir); got != tc.want {
			t.Errorf("Ignored(%q, %v) = %v, want %v", tc.path, tc.isDir, got, tc.want)
		}
	}
}

func TestAgentsHiddenDirExceptionAndLoad(t *testing.T) {
	root := t.TempDir()
	m := Load(root, ProfileWalk)

	if m.Ignored(".agents", true) {
		t.Fatal(".agents directory should not be ignored by default")
	}
	if m.Ignored(".agents/skills/foo/SKILL.md", false) {
		t.Fatal("files inside .agents should not be ignored by default")
	}
	if !m.Ignored(".hidden/foo.txt", false) {
		t.Fatal("other hidden directories should be ignored by default")
	}
	if !m.Ignored(".vscode", true) {
		t.Fatal(".vscode directory should be ignored by default")
	}

	if err := os.WriteFile(filepath.Join(root, ".antigravityignore"), []byte(".agents/private/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	m = Load(root, ProfileWalk)
	if !m.Ignored(".agents/private/key.txt", false) {
		t.Fatal("expected .agents/private/key.txt to be ignored after Load")
	}
	if m.Ignored(".agents/skills/foo/SKILL.md", false) {
		t.Fatal("expected .agents/skills/foo/SKILL.md to remain unignored")
	}
}

func TestTrailingGlobstarAndNegatedDescendants(t *testing.T) {
	root := t.TempDir()
	for _, tc := range []struct {
		patterns string
		ignored  []string
		visible  []string
	}{
		{"foo/**\n!foo/keep\n!foo/sub/keep\n",
			[]string{"foo/drop", "foo/sub/", "foo/sub/keep"},
			[]string{"foo/", "foo/keep", "other/foo/drop"}},
		{"foo/**\n!foo/sub/\n!foo/sub/keep\n",
			[]string{"foo/keep", "foo/sub/drop"},
			[]string{"foo/", "foo/sub/", "foo/sub/keep"}},
		{"foo/\n!foo/**\n",
			[]string{"foo/", "foo/keep", "foo/sub/keep"}, nil},
		{"foo/**/\n",
			[]string{"foo/sub/", "foo/sub/keep"},
			[]string{"foo/", "foo/keep"}},
		{"**/foo/**\n!**/foo/keep\n",
			[]string{"foo/drop", "other/foo/drop"},
			[]string{"other/foo/", "foo/keep", "other/foo/keep"}},
		{"foo/**\n!foo/**\nfoo/drop\n",
			[]string{"foo/drop"}, []string{"foo/keep", "foo/sub/keep"}},
	} {
		if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte(tc.patterns), 0o600); err != nil {
			t.Fatal(err)
		}
		m := Load(root, ProfileWalk)
		for want, paths := range map[bool][]string{true: tc.ignored, false: tc.visible} {
			for _, p := range paths {
				if got := m.Ignored(p, strings.HasSuffix(p, "/")); got != want {
					t.Errorf("rules %q: Ignored(%q) = %v, want %v", tc.patterns, p, got, want)
				}
			}
		}
	}
}

func TestOnDemandDirLoadAndSizeCap(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "pkg")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, ".gitignore"), []byte("*.generated.txt\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, ".ignore"), []byte("*.gen.go\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	big := strings.Repeat("*.tmp\n", (MaxIgnoreFileBytes/6)+100)
	if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte(big), 0o644); err != nil {
		t.Fatal(err)
	}

	m := Load(root, ProfileWalk)
	if m.Ignored("foo.tmp", false) {
		t.Fatal("oversized .gitignore should be ignored fail-open")
	}
	if !m.Ignored("pkg/types.gen.go", false) {
		t.Fatal("expected pkg/.ignore rule to apply on demand")
	}
	if !m.Ignored("pkg/schema.generated.txt", false) {
		t.Fatal("expected pkg/.gitignore rule to apply on demand")
	}
	if m.Ignored("pkg/types.go", false) {
		t.Fatal("expected non-matching pkg/types.go to remain visible")
	}
}

func TestIsIgnoreFile(t *testing.T) {
	for _, p := range []string{".gitignore", "sub/.ignore", "a/b/.rgignore", ".antigravityignore", `win\sub\.gitignore`} {
		if !IsIgnoreFile(p) {
			t.Errorf("IsIgnoreFile(%q) = false, want true", p)
		}
	}
	for _, p := range []string{"src/main.go", ".env", "gitignore", ".git/config"} {
		if IsIgnoreFile(p) {
			t.Errorf("IsIgnoreFile(%q) = true, want false", p)
		}
	}
}

func TestGlobMatchEdgeCases(t *testing.T) {
	cases := []struct {
		pat    string
		target string
		want   bool
	}{
		{"**/*.ts", "a/b/c.ts", true},
		{"**/*.ts", "c.ts", true},
		{"**/*.ts", "a/b/c.js", false},
		{"a/**/b/**/c", "a/b/c", true},
		{"a/**/b/**/c", "a/x/y/b/z/c", true},
		{"a/**/b/**/c", "a/x/y/c", false},
		{"foo/**", "foo", false},
		{"foo/**", "foo/child", true},
		{"**/foo/**", "nested/foo", false},
		{"**/foo/**", "nested/foo/deeper/file", true},
		{"src/?at.go", "src/cat.go", true},
		{"src/?at.go", "src/at.go", false},
		{"*.go", "main.go", true},
		{"*.go", "dir/main.go", false},
		{"**", "a/b/c", true},
		{"", "", true},
	}
	for _, tc := range cases {
		if got := GlobMatch(tc.pat, tc.target); got != tc.want {
			t.Errorf("GlobMatch(%q, %q) = %v, want %v", tc.pat, tc.target, got, tc.want)
		}
	}
}

func TestLikelyBinaryAndMatchesFileType(t *testing.T) {
	if LikelyBinary(nil) {
		t.Fatal("empty buffer should not be binary")
	}
	if !LikelyBinary([]byte("abc\x00def")) {
		t.Fatal("expected NUL buffer to be binary")
	}
	if LikelyBinary([]byte("hello world\n\tUTF-8 中文\n")) {
		t.Fatal("expected UTF-8 text not to be binary")
	}
	ctrl := append([]byte("hello"), 0x01, 0x02, 0x03, 0x04, 0x05)
	if !LikelyBinary(ctrl) {
		t.Fatal("expected >30% control bytes to be binary")
	}

	ftCases := []struct {
		path string
		ft   string
		want bool
	}{
		{"a/b.ts", "ts", true},
		{"a/b.tsx", "ts", true},
		{"a/b.mjs", "js", true},
		{"a/b.go", "go", true},
		{"a/b.pyi", "py", true},
		{"a/b.rs", "rust", true},
		{"a/b.dart", "dart", true},
		{"a/b.mdx", "md", true},
		{"a/b.jsonc", "json", true},
		{"a/b.yml", "yaml", true},
		{"a/b.java", "java", true},
		{"pkg/Makefile", "make", true},
		{"GNUmakefile", "makefile", true},
		{"config/rules.mk", "makefile", true},
		{"pkg/Makefile.txt", "make", false},
		{"src/App.m", "objc", true},
		{"src/Printer.mm", "objcpp", true},
		{"include/Client.h", "objc", true},
		{"src/App.m", "objcpp", false},
		{"a/b.go", "ts", false},
		{"a/b.custom", "custom", true},
		{"a/b.go", "", true},
	}
	for _, tc := range ftCases {
		if got := MatchesFileType(tc.path, tc.ft); got != tc.want {
			t.Errorf("MatchesFileType(%q, %q) = %v, want %v", tc.path, tc.ft, got, tc.want)
		}
	}
}

func TestEscapedWildcardsStayLiteral(t *testing.T) {
	root := t.TempDir()
	rules := strings.Join([]string{
		`lit\*star.txt`,
		`lit\?q.txt`,
		`pre*\*end`,
	}, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte(rules), 0o644); err != nil {
		t.Fatal(err)
	}
	m := Load(root, ProfileWalk)
	cases := []struct {
		path string
		want bool
	}{
		{"lit*star.txt", true},
		{"litABCstar.txt", false},
		{"lit?q.txt", true},
		{"litXq.txt", false},
		{"preX*Y*end", true},
		{"preXend", false},
	}
	for _, tc := range cases {
		if got := m.Ignored(tc.path, false); got != tc.want {
			t.Errorf("Ignored(%q, false) = %v, want %v", tc.path, got, tc.want)
		}
	}

	// Ignored normalizes '\\' to '/' for Windows relative paths, so verify escaped
	// literal backslashes directly at rule parsing and segment matching.
	rWild, ok := parseRuleLine(`slash\\*.log`, false)
	if !ok || !ruleMatchesCandidate(rWild, []string{`slash\sub.log`}, false) || ruleMatchesCandidate(rWild, []string{"slashXsub.log"}, false) {
		t.Fatalf("unexpected match behavior for escaped backslash before wildcard: ok=%v rule=%+v", ok, rWild)
	}
	rExact, ok := parseRuleLine(`exact\\file`, false)
	if !ok || !ruleMatchesCandidate(rExact, []string{`exact\file`}, false) || ruleMatchesCandidate(rExact, []string{"exactfile"}, false) {
		t.Fatalf("unexpected match behavior for escaped backslash literal: ok=%v rule=%+v", ok, rExact)
	}
}

func TestConcurrentIgnoredAcrossSubdirs(t *testing.T) {
	root := t.TempDir()
	subA := filepath.Join(root, "pkgA")
	subB := filepath.Join(root, "pkgB")
	subBDeep := filepath.Join(subB, "deep")
	for _, d := range []string{subA, subBDeep} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte("*.tmp\n!keep.tmp\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(subA, ".gitignore"), []byte("*.gen\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(subB, ".ignore"), []byte("*.out\n!keep.out\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(subBDeep, ".gitignore"), []byte("*.deep\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	checks := []struct {
		path  string
		isDir bool
		want  bool
	}{
		{"pkgA/file.tmp", false, true},
		{"pkgA/keep.tmp", false, false},
		{"pkgA/types.gen", false, true},
		{"pkgA/types.go", false, false},
		{"pkgB/build.out", false, true},
		{"pkgB/keep.out", false, false},
		{"pkgB/types.gen", false, false},
		{"pkgB/deep/item.deep", false, true},
		{"pkgB/deep/build.out", false, true},
		{"pkgB/deep/keep.out", false, false},
		{"pkgB/deep/item.go", false, false},
	}

	for round := range 4 {
		m := Load(root, ProfileWalk)
		start := make(chan struct{})
		var wg sync.WaitGroup
		for g := range 8 {
			wg.Add(1)
			go func(id int) {
				defer wg.Done()
				<-start
				for i := range 50 {
					tc := checks[(id+i)%len(checks)]
					if got := m.Ignored(tc.path, tc.isDir); got != tc.want {
						t.Errorf("round %d goroutine %d Ignored(%q, %v) = %v, want %v", round, id, tc.path, tc.isDir, got, tc.want)
					}
				}
			}(g)
		}
		close(start)
		wg.Wait()
	}
}

func TestGitInfoExcludeAndPrecedence(t *testing.T) {
	root := t.TempDir()
	excludeDir := filepath.Join(root, ".git", "info")
	if err := os.MkdirAll(excludeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	excludeFile := filepath.Join(excludeDir, "exclude")
	if err := os.WriteFile(excludeFile, []byte("secret.txt\noverride.log\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte("!override.log\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	m := Load(root, ProfileWalk)
	if !m.Ignored("secret.txt", false) {
		t.Fatal("expected secret.txt ignored by .git/info/exclude")
	}
	if m.Ignored("override.log", false) {
		t.Fatal("expected .gitignore negation to override .git/info/exclude")
	}
	if m.Ignored("public.txt", false) {
		t.Fatal("expected public.txt not ignored")
	}

	if err := os.WriteFile(excludeFile, []byte("secret.txt\noverride.log\nadded.txt\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	m = Load(root, ProfileWalk)
	if !m.Ignored("added.txt", false) {
		t.Fatal("expected added.txt ignored after Load reads updated .git/info/exclude")
	}
	if !m.Ignored("secret.txt", false) {
		t.Fatal("expected secret.txt to remain ignored after Load")
	}
	if m.Ignored("override.log", false) {
		t.Fatal("expected .gitignore negation to still override .git/info/exclude after Load")
	}
}
