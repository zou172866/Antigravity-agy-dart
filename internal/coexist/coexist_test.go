package coexist

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func makeDirLink(t *testing.T, linkPath, targetDir string) bool {
	t.Helper()
	if runtime.GOOS == "windows" {
		cmd := exec.Command("cmd", "/c", "mklink", "/J", linkPath, targetDir)
		if err := cmd.Run(); err == nil {
			return true
		}
	}
	if err := os.Symlink(targetDir, linkPath); err == nil {
		return true
	}
	return false
}

func TestDiscoverPluginDirsAllSourcesAndBounds(t *testing.T) {
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	cfgDir := filepath.Join(tmp, "custom-cfg")
	wsDir := filepath.Join(tmp, "ws")
	syncedTargetA := filepath.Join(tmp, "host-a", "plugins")
	syncedPrimaryB := filepath.Join(tmp, "host-b", "plugins")
	execPlugins := filepath.Join(tmp, "self-host", "plugins")
	execBin := filepath.Join(execPlugins, "agy-dart", "bin", "agy-dart.exe")
	execFlatPlugins := filepath.Join(tmp, "self-flat", "plugins")
	execFlatBin := filepath.Join(execFlatPlugins, "agy-dart", "agy-dart.exe")

	for _, d := range []string{
		filepath.Join(cfgDir, "plugins"),
		filepath.Join(home, ".gemini", "config", "plugins"),
		filepath.Join(wsDir, ".agents", "plugins"),
		syncedTargetA,
		syncedPrimaryB,
	} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(t, filepath.Join(execPlugins, "agy-dart", "plugin.json"), `{"name":"agy-dart"}`)
	writeFile(t, execBin, "bin")
	writeFile(t, filepath.Join(execFlatPlugins, "agy-dart", "plugin.json"), `{"name":"agy-dart"}`)
	writeFile(t, execFlatBin, "bin")

	regDir := filepath.Join(home, ".agy-dart", "synced-hosts")
	writeFile(t, filepath.Join(regDir, "01-valid.json"),
		fmt.Sprintf(`{"target":%q,"primary":%q}`, filepath.Join(syncedTargetA, "agy-dart"), filepath.Join(syncedPrimaryB, "agy-dart")))
	writeFile(t, filepath.Join(regDir, "02-bad.json"), `{not-json`)
	writeFile(t, filepath.Join(regDir, "03-oversized.json"), strings.Repeat(" ", maxSyncedHostBytes+10))
	for i := 0; i < 70; i++ {
		p := filepath.Join(tmp, fmt.Sprintf("extra-%02d", i), "plugins", "agy-dart")
		writeFile(t, filepath.Join(regDir, fmt.Sprintf("10-many-%02d.json", i)), fmt.Sprintf(`{"target":%q}`, p))
	}

	dirs := DiscoverPluginDirs(DiscoverOptions{
		HomeDir:      home,
		ConfigDir:    cfgDir,
		WorkspaceDir: wsDir,
		ExecPath:     execBin,
	})
	dirSet := make(map[string]bool, len(dirs))
	for _, d := range dirs {
		dirSet[canonicalPathKey(d)] = true
	}
	for _, want := range []string{
		filepath.Join(cfgDir, "plugins"),
		filepath.Join(home, ".gemini", "config", "plugins"),
		filepath.Join(wsDir, ".agents", "plugins"),
		syncedTargetA,
		syncedPrimaryB,
		execPlugins,
	} {
		if !dirSet[canonicalPathKey(want)] {
			t.Fatalf("DiscoverPluginDirs missing %q; got %v", want, dirs)
		}
	}
	if len(dirs) > 68 {
		t.Fatalf("expected synced-hosts scan bounded to 64 files, got %d dirs", len(dirs))
	}

	flatDirs := DiscoverPluginDirs(DiscoverOptions{ExecPath: execFlatBin})
	if len(flatDirs) != 1 || canonicalPathKey(flatDirs[0]) != canonicalPathKey(execFlatPlugins) {
		t.Fatalf("expected flat exec self-location [%q], got %v", execFlatPlugins, flatDirs)
	}

	unrelatedBin := filepath.Join(tmp, "other", "bin", "tool.exe")
	writeFile(t, filepath.Join(tmp, "other", "plugin.json"), `{"name":"other-plugin"}`)
	writeFile(t, unrelatedBin, "bin")
	if got := DiscoverPluginDirs(DiscoverOptions{ExecPath: unrelatedBin}); len(got) != 0 {
		t.Fatalf("expected unrelated exec to return no dirs, got %v", got)
	}
}

func TestScanDirsAndDiscoverSameFileJunctionDedup(t *testing.T) {
	tmp := t.TempDir()
	realPlugins := filepath.Join(tmp, "real", "plugins")
	writeFile(t, filepath.Join(realPlugins, "agy-fast", "plugin.json"), `{"name":"agy-fast"}`)

	linkRoot := filepath.Join(tmp, "link-root-plugins")
	if !makeDirLink(t, linkRoot, realPlugins) {
		t.Skip("OS does not permit creating directory junctions or symlinks in temp dir")
	}

	altPlugins := filepath.Join(tmp, "alt", "plugins")
	if err := os.MkdirAll(altPlugins, 0o755); err != nil {
		t.Fatal(err)
	}
	linkPlugin := filepath.Join(altPlugins, "agy-fast")
	if !makeDirLink(t, linkPlugin, filepath.Join(realPlugins, "agy-fast")) {
		t.Skip("OS does not permit creating nested directory junction/symlink")
	}

	home := filepath.Join(tmp, "home")
	regDir := filepath.Join(home, ".agy-dart", "synced-hosts")
	writeFile(t, filepath.Join(regDir, "dup.json"),
		fmt.Sprintf(`{"target":%q,"primary":%q}`, filepath.Join(linkRoot, "agy-fast"), filepath.Join(realPlugins, "agy-fast")))

	dirs := DiscoverPluginDirs(DiscoverOptions{HomeDir: home})
	var realCount int
	for _, d := range dirs {
		if canonicalPathKey(d) == canonicalPathKey(realPlugins) || canonicalPathKey(d) == canonicalPathKey(linkRoot) {
			realCount++
		}
	}
	if realCount != 1 {
		t.Fatalf("expected junction/symlink plugin roots folded to 1 entry, got %d in %v", realCount, dirs)
	}

	warnings := ScanDirs(realPlugins, linkRoot, altPlugins)
	if len(warnings) != 1 {
		t.Fatalf("expected exactly 1 deduplicated warning across junctions, got %d: %+v", len(warnings), warnings)
	}
	if warnings[0].Plugin != "agy-fast" {
		t.Fatalf("unexpected plugin warning: %+v", warnings[0])
	}
}

func TestDetectToolLoadingFromMCPConfigs(t *testing.T) {
	tmp := t.TempDir()
	missingDir := filepath.Join(tmp, "missing")
	badDir := filepath.Join(tmp, "bad")
	emptyObjDir := filepath.Join(tmp, "empty")
	lazyDir := filepath.Join(tmp, "lazy")
	fastEagerDir := filepath.Join(tmp, "fast-eager")
	bothEagerDir := filepath.Join(tmp, "both-eager")
	ctxOnlyEagerDir := filepath.Join(tmp, "ctx-only-eager")

	writeFile(t, filepath.Join(badDir, "agy-dart", "mcp_config.json"), `{invalid`)
	writeFile(t, filepath.Join(emptyObjDir, "agy-dart", "mcp_config.json"), `{}`)
	writeFile(t, filepath.Join(lazyDir, "agy-dart", "mcp_config.json"),
		`{"mcpServers":{"fast":{"command":"agy-dart"},"context":{"command":"agy-dart","tools":{"ctx_search":{"eager":false}}}}}`)
	writeFile(t, filepath.Join(fastEagerDir, "agy-dart", "mcp_config.json"),
		`{"mcpServers":{"fast":{"tools":{"batch_search":{"eager":true}}},"context":{"command":"agy-dart"}}}`)
	writeFile(t, filepath.Join(bothEagerDir, "agy-dart", "mcp_config.json"),
		`{"mcpServers":{"fast":{"tools":{"batch_search":{"eager":true}}},"context":{"tools":{"ctx_search":{"eager":true}}}}}`)
	writeFile(t, filepath.Join(ctxOnlyEagerDir, "agy-dart", "mcp_config.json"),
		`{"mcpServers":{"context":{"tools":{"ctx_execute":{"eager":true}}}}}`)

	if mode, ok := DetectToolLoadingFromMCPConfigs([]string{missingDir, badDir, emptyObjDir}); ok || mode != "" {
		t.Fatalf("expected ('', false) for invalid configs, got (%q, %v)", mode, ok)
	}
	for _, tc := range []struct {
		name string
		dirs []string
		want string
	}{
		{"lazy_after_invalid", []string{missingDir, badDir, emptyObjDir, lazyDir}, "lazy"},
		{"fast_eager", []string{fastEagerDir, lazyDir}, "fast-eager"},
		{"both_eager", []string{bothEagerDir}, "eager"},
		{"ctx_only_eager", []string{ctxOnlyEagerDir}, "eager"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mode, ok := DetectToolLoadingFromMCPConfigs(tc.dirs)
			if !ok || mode != tc.want {
				t.Fatalf("DetectToolLoadingFromMCPConfigs = (%q, %v), want (%q, true)", mode, ok, tc.want)
			}
		})
	}
}
