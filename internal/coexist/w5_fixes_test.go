package coexist

import (
	"os"
	"path/filepath"
	"testing"
)

func TestHasPreToolUseHookSchemaScoped(t *testing.T) {
	dir := t.TempDir()
	cases := []struct {
		name string
		body string
		want bool
	}{
		{"metadata_nested", `{"metadata":{"PreToolUse":[{"matcher":"read_file"}]}}`, false},
		{"disabled_nested", `{"disabled":{"PreToolUse":["x"]}}`, false},
		{"deep_nested", `{"tokless":{"nested":{"PreToolUse":[{"matcher":"read_file"}]}}}`, false},
		{"empty_top_level", `{"PreToolUse":[]}`, false},
		{"empty_hooks_nested", `{"hooks":{"PreToolUse":[]}}`, false},
		{"empty_plugin_nested", `{"tokless":{"PreToolUse":[]}}`, false},
		{"top_level_active", `{"PreToolUse":[{"matcher":"read_file"}]}`, true},
		{"hooks_schema_active", `{"hooks":{"PreToolUse":[{"matcher":"read_file"}]}}`, true},
		{"plugin_namespaced_active", `{"tokless":{"PreToolUse":[{"matcher":"read_file"}]}}`, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := filepath.Join(dir, tc.name+".json")
			writeFile(t, p, tc.body)
			if got := hasPreToolUseHook(p, "tokless"); got != tc.want {
				t.Errorf("hasPreToolUseHook(%s) = %v, want %v", tc.body, got, tc.want)
			}
		})
	}
}

func TestDiscoverPluginDirsIncludesAntigravityAndT3(t *testing.T) {
	home := t.TempDir()
	wantDirs := []string{
		filepath.Join(home, ".gemini", "antigravity", "plugins"),
		filepath.Join(home, ".t3", "userdata", "providers", "antigravity", "prov1", "plugins"),
		filepath.Join(home, ".t3", "userdata", "providers", "antigravity", "prov2", ".gemini", "config", "plugins"),
	}
	for _, d := range wantDirs {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	got := DiscoverPluginDirs(DiscoverOptions{HomeDir: home})
	set := make(map[string]bool, len(got))
	for _, d := range got {
		set[canonicalPathKey(d)] = true
	}
	for _, want := range wantDirs {
		if !set[canonicalPathKey(want)] {
			t.Errorf("DiscoverPluginDirs missing %q; got %v", want, got)
		}
	}
}
