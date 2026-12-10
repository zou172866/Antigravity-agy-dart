package agydart

import (
	"bytes"
	"io/fs"
	"os/exec"
	"sort"
	"strings"
	"testing"
)

func TestBundleMatchesTrackedFiles(t *testing.T) {
	cmd := exec.Command("git", "ls-files", "skills", "rules", "dsh/plugin.mjs", "plugin.json")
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
	matches := diagnosticsAppInfoRe.FindAllIndex(diagnostics, -1)
	if len(matches) != 1 {
		t.Fatalf("expected exactly 1 appInfo.version match in diagnostics.html, got %d", len(matches))
	}

	out := Diagnostics("9.9.9")
	want := []byte(`appInfo: { name: "agy-dart-diagnostics", version: "9.9.9" }`)
	if !bytes.Contains(out, want) {
		t.Fatalf("Diagnostics output missing %q", want)
	}
	if bytes.Contains(out, []byte(`appInfo: { name: "agy-dart-diagnostics", version: "1.21.12" }`)) {
		t.Fatal("Diagnostics output still contains old version literal")
	}
}

func TestDashboardAssets(t *testing.T) {
	dash := Dashboard()
	required := []string{
		"index.html",
		"ui/app.js",
		"popout-island-win.ps1",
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

	winScript := PopoutIslandWinScript()
	if len(winScript) == 0 {
		t.Fatal("PopoutIslandWinScript is empty")
	}
	macScript := PopoutIslandMacScript()
	if len(macScript) == 0 {
		t.Fatal("PopoutIslandMacScript is empty")
	}
}
