package installer

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agy-dart/internal/config"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/update"
)

func TestMCPUpdateFixedPath(t *testing.T) {
	root := filepath.Join(t.TempDir(), "agy-dart-codex")
	env := config.MapEnv{HomeDir: filepath.Join(root, "profile"), Vars: map[string]string{}}
	exe := filepath.Join(root, "bin", "2.0.1-demo", binaryFileName())
	seedMigration(t, exe, "old")
	u := newMCPUpdater(env, exe)
	if u == nil || newMCPUpdater(env, os.Args[0]) != nil {
		t.Fatal("expected only the dedicated program to be eligible")
	}
	calls := 0
	check := func() {
		u.check(t.Context(), update.WithFetcher(func(context.Context, string, int64) ([]byte, error) {
			calls++
			return nil, errors.New("offline")
		}))
	}
	seedMigration(t, config.ConfigPath(env), `{"autoUpdateInstall":false}`)
	check()
	seedMigration(t, config.ConfigPath(env), `{"autoUpdateInstall":true,"autoUpdateCheck":false}`)
	check()
	if calls != 0 {
		t.Fatal("network request after opt-out")
	}
	if err := os.Remove(config.ConfigPath(env)); err != nil {
		t.Fatal(err)
	}
	check()
	first := calls
	check()
	if first == 0 || calls != first {
		t.Fatalf("expected a single check with retries, got %d then %d", first, calls)
	}
	env.Vars["AGY_DART_DISABLE_AUTO_UPDATE_INSTALL"] = "1"
	if err := u.install(t.Context(), []byte("new")); err == nil || readMigration(t, exe) != "old" {
		t.Fatal("installation after opt-out")
	}
	delete(env.Vars, "AGY_DART_DISABLE_AUTO_UPDATE_INSTALL")
	if err := u.install(t.Context(), []byte("new")); err != nil || readMigration(t, exe) != "new" {
		t.Fatalf("fixed path update: %v", err)
	}
	if err := u.install(t.Context(), []byte("stale")); err == nil || readMigration(t, exe) != "new" {
		t.Fatal("old process overwrote the new program")
	}
}

func TestMCPRuntimeUpdate(t *testing.T) {
	for _, mcpOnly := range []bool{false, true} {
		env, src := testEnvAndSourceBin(t)
		seedMigration(t, filepath.Join(filepath.Dir(src), shimBinaryFileName()), "old shim")
		opts := Options{Targets: []TargetName{TargetCodex, TargetDSH}, SourceBinary: src, Profile: "work", MCPOnly: mcpOnly}
		if _, err := Install(t.Context(), env, opts); err != nil {
			t.Fatal(err)
		}
		l, _ := ResolveLayout(env, opts)
		if u := newMCPUpdater(env, string(l.Bin)); u == nil || !u.enabled() {
			t.Fatal("expected shared runtime updates by default")
		}
		patch := filepath.Join(env.Home(), ".dsh", "profiles", "work", "cordis.patch.yml")
		toml := filepath.Join(env.Home(), ".codex", "config.toml")
		original := readMigration(t, patch)
		seedMigration(t, toml, readMigration(t, toml)+"# keep\n")
		staged, _ := ResolveLayout(config.MapEnv{HomeDir: t.TempDir()}, Options{})
		plugin := filepath.Join(string(l.Runtime), "dsh", "plugin.mjs")
		seedMigration(t, string(staged.Bin), "new")
		seedMigration(t, string(staged.ShimBin), "new shim")
		seedMigration(t, filepath.Join(string(staged.Runtime), "dsh", "plugin.mjs"), "new plugin")
		seedMigration(t, string(l.ShimBin), "local edit")
		if err := refreshMCPRuntime(t.Context(), l, staged); err == nil || readMigration(t, string(l.Bin)) != readMigration(t, src) {
			t.Fatal("modified launcher should prevent partial update")
		}
		seedMigration(t, string(l.ShimBin), "old shim")
		if err := refreshMCPRuntime(t.Context(), l, staged); err != nil {
			t.Fatal(err)
		}
		if readMigration(t, string(l.Bin)) != "new" || readMigration(t, string(l.ShimBin)) != "new shim" ||
			readMigration(t, patch) != original || !strings.HasSuffix(readMigration(t, toml), "# keep\n") {
			t.Fatal("wrong runtime or changed user settings")
		}
		if mcpOnly {
			if _, err := os.Stat(plugin); !os.IsNotExist(err) {
				t.Fatal("added a native plugin")
			}
		} else if readMigration(t, plugin) != "new plugin" {
			t.Fatal("stale adapter")
		}
		for _, host := range opts.Targets {
			j, err := LoadJournal(journalPathFor(l, host))
			if err != nil {
				t.Fatal(err)
			}
			for _, p := range []pathutil.Abs{l.Bin, l.ShimBin} {
				if j.Files[normFileKey(p)].AfterHash != sha256Hex([]byte(readMigration(t, string(p)))) {
					t.Fatalf("%s receipt not updated for %s", host, p)
				}
			}
		}
	}
}

func TestMCPUpdateAfterSeparateInstalls(t *testing.T) {
	env, src := testEnvAndSourceBin(t)
	seedMigration(t, filepath.Join(filepath.Dir(src), shimBinaryFileName()), "shim")
	opts := Options{SourceBinary: src}
	for _, host := range []TargetName{TargetCodex, TargetDSH} {
		opts.Targets = []TargetName{host}
		if _, err := Install(t.Context(), env, opts); err != nil {
			t.Fatal(err)
		}
	}
	opts.Targets = []TargetName{TargetCodex}
	if _, err := Uninstall(t.Context(), env, opts); err != nil {
		t.Fatal(err)
	}
	l, _ := ResolveLayout(env, opts)
	if newMCPUpdater(env, string(l.Bin)) == nil {
		t.Fatal("uninstalling Codex disabled updates for DSH")
	}
}
