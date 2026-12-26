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

func TestAgentsHiddenDirExceptionAndReload(t *testing.T) {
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
	m.Reload(root)
	if !m.Ignored(".agents/private/key.txt", false) {
		t.Fatal("expected .agents/private/key.txt to be ignored after Reload")
	}
	if m.Ignored(".agents/skills/foo/SKILL.md", false) {
		t.Fatal("expected .agents/skills/foo/SKILL.md to remain unignored")
	}
}

func TestLoadForDirAndSizeCap(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "pkg")
	if err := os.MkdirAll(sub, 0o755); err != nil {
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
	m.LoadForDir(sub)
	if m.Ignored("foo.tmp", false) {
		t.Fatal("oversized .gitignore should be ignored fail-open")
	}
	if !m.Ignored("pkg/types.gen.go", false) {
		t.Fatal("expected pkg/.ignore rule to apply")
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

func TestConcurrentReloadIgnoredAndLoadForDir(t *testing.T) {
	rootA := t.TempDir()
	rootB := t.TempDir()
	subA := filepath.Join(rootA, "pkg")
	subB := filepath.Join(rootB, "pkg")
	for _, d := range []string{subA, subB} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.WriteFile(filepath.Join(rootA, ".gitignore"), []byte("*.tmp\n"), 0o644)
	_ = os.WriteFile(filepath.Join(rootB, ".gitignore"), []byte("*.bak\n"), 0o644)
	_ = os.WriteFile(filepath.Join(subA, ".ignore"), []byte("*.gen\n"), 0o644)
	_ = os.WriteFile(filepath.Join(subB, ".ignore"), []byte("*.out\n"), 0o644)

	m := Load(rootA, ProfileWalk)
	var wg sync.WaitGroup
	for g := range 4 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := range 50 {
				if id == 0 {
					if i%2 == 0 {
						m.Reload(rootB)
					} else {
						m.Reload(rootA)
					}
					continue
				}
				if i%2 == 0 {
					m.LoadForDir(subA)
					_ = m.Ignored("pkg/file.tmp", false)
				} else {
					m.LoadForDir(subB)
					_ = m.Ignored("pkg/file.bak", false)
				}
			}
		}(g)
	}
	wg.Wait()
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
	m.Reload(root)
	if !m.Ignored("added.txt", false) {
		t.Fatal("expected added.txt ignored after Reload reads updated .git/info/exclude")
	}
}
