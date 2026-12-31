package agydart

import (
	"bytes"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"sort"
	"strings"
	"testing"
)

func TestBundleMatchesTrackedFiles(t *testing.T) {
	cmd := exec.Command("git", "ls-files", "skills", "rules", "dsh/plugin.mjs", "opencode/agy-dart.js", "plugin.json", "assets/logo.svg")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git ls-files: %v", err)
	}

	var want []string
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			want = append(want, line)
		}
	}
	sort.Strings(want)

	var got []string
	err = fs.WalkDir(Bundle(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			got = append(got, p)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk Bundle: %v", err)
	}
	sort.Strings(got)

	if len(got) != len(want) {
		t.Fatalf("Bundle file count = %d, git ls-files = %d\ngot:  %v\nwant: %v", len(got), len(want), got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("Bundle mismatch at %d: got %q, want %q", i, got[i], want[i])
		}
	}
}

func TestDiagnosticsVersionReplacement(t *testing.T) {
	matches := diagnosticsAppInfoRe().FindAllIndex(diagnostics, -1)
	if len(matches) != 1 {
		t.Fatalf("expected exactly 1 agy-app-info placeholder match in diagnostics.html, got %d", len(matches))
	}

	out := Diagnostics("9.9.9")
	want := []byte(`<script type="application/json" id="agy-app-info">{"name":"agy-dart-diagnostics","version":"9.9.9"}</script>`)
	if !bytes.Contains(out, want) {
		t.Fatalf("Diagnostics output missing %q", want)
	}
	if bytes.Contains(out, []byte("__AGY_DART_VERSION__")) {
		t.Fatal("Diagnostics output still contains unreplaced __AGY_DART_VERSION__ placeholder")
	}

	escaped := Diagnostics(`1.0.0"</script><script>alert(1)`)
	if bytes.Contains(escaped, []byte("</script><script>")) {
		t.Fatal("Diagnostics failed to JSON-escape HTML breakout characters in version")
	}
}

func TestDashboardAssets(t *testing.T) {
	dash := Dashboard()
	required := []string{
		"index.html",
		"ui/app.js",
		"ui/styles.css",
		"popout-island-mac.js",
	}
	for _, name := range required {
		data, err := fs.ReadFile(dash, name)
		if err != nil {
			t.Fatalf("Dashboard missing %s: %v", name, err)
		}
		if len(data) == 0 {
			t.Fatalf("Dashboard %s is empty", name)
		}
	}

	macScript := PopoutIslandMacScript()
	if len(macScript) == 0 {
		t.Fatal("PopoutIslandMacScript is empty")
	}
}

func TestDockerignoreAllowsEmbedPaths(t *testing.T) {
	embedSrc, err := os.ReadFile("embed.go")
	if err != nil {
		t.Fatalf("read embed.go: %v", err)
	}
	var embedPaths []string
	for _, line := range strings.Split(strings.ReplaceAll(string(embedSrc), "\r\n", "\n"), "\n") {
		tr := strings.TrimSpace(line)
		if !strings.HasPrefix(tr, "//go:embed ") {
			continue
		}
		for _, tok := range strings.Fields(strings.TrimPrefix(tr, "//go:embed ")) {
			tok = strings.TrimPrefix(tok, "all:")
			tok = strings.Trim(path.Clean(tok), "/")
			if tok != "" && tok != "." {
				embedPaths = append(embedPaths, tok)
			}
		}
	}
	if len(embedPaths) == 0 {
		t.Fatal("expected at least one //go:embed path in embed.go")
	}

	ignoreRaw, err := os.ReadFile(".dockerignore")
	if err != nil {
		t.Fatalf("read .dockerignore: %v", err)
	}
	var patterns []string
	for _, line := range strings.Split(strings.ReplaceAll(string(ignoreRaw), "\r\n", "\n"), "\n") {
		tr := strings.TrimSpace(line)
		if tr == "" || strings.HasPrefix(tr, "#") || strings.HasPrefix(tr, "!") {
			continue
		}
		tr = strings.Trim(path.Clean(tr), "/")
		if tr != "" && tr != "." {
			patterns = append(patterns, tr)
		}
	}

	for _, ep := range embedPaths {
		if excludedByDockerignore(ep, patterns) {
			t.Errorf(".dockerignore excludes embedded path %q", ep)
		}
	}
}

func excludedByDockerignore(rel string, patterns []string) bool {
	parts := strings.Split(rel, "/")
	for _, pat := range patterns {
		if strings.HasPrefix(pat, "**/") {
			sub := strings.TrimPrefix(pat, "**/")
			for i := range parts {
				suffix := strings.Join(parts[i:], "/")
				if suffix == sub {
					return true
				}
				if ok, _ := path.Match(sub, suffix); ok {
					return true
				}
			}
			continue
		}
		for i := range parts {
			prefix := strings.Join(parts[:i+1], "/")
			if prefix == pat {
				return true
			}
			if ok, _ := path.Match(pat, prefix); ok {
				return true
			}
		}
	}
	return false
}
