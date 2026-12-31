package installer

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agy-dart/internal/pathutil"
)

func seedMigration(t *testing.T, p, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
}

func readMigration(t *testing.T, p string) string {
	t.Helper()
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestMigrateNodeHost(t *testing.T) {
	for _, host := range []TargetName{TargetClaude, TargetDSH, TargetCodex} {
		t.Run(string(host), func(t *testing.T) {
			env, src := testEnvAndSourceBin(t)
			home := env.Home()
			node := filepath.Join(home, "node bin", "node")
			opts := Options{Targets: []TargetName{host}, SourceBinary: src}
			l, _ := ResolveLayout(env, opts)
			undo := map[string]any{"executable": node}
			var file, content string
			switch host {
			case TargetClaude:
				file = filepath.Join(home, ".claude", "settings.json")
				hooks := map[string][]any{}
				hooks["PreToolUse"] = []any{map[string]any{"matcher": "Read", "hooks": []any{map[string]any{"type": "command", "command": "KEEP_CUSTOM"}}}}
				for _, event := range []string{"PreToolUse", "PostToolUse", "PostToolUseFailure"} {
					matcher, script := "Read", "post-tool-use.mjs"
					if event == "PreToolUse" {
						matcher, script = "Read|Bash", "pre-tool-use.mjs"
					}
					cmd := quoteShellArg(node) + " " + quoteShellArg(filepath.Join(string(l.Runtime), "hooks", script))
					hooks[event] = append(hooks[event], map[string]any{"matcher": matcher, "hooks": []any{map[string]any{"type": "command", "command": cmd}}})
				}
				hooks["PreToolUse"] = append(hooks["PreToolUse"], map[string]any{"matcher": "Read", "hooks": []any{map[string]any{"type": "command", "command": "KEEP_AFTER"}}})
				b, _ := json.Marshal(map[string]any{"hooks": hooks, "account": int64(9007199254740993)})
				content = string(b)
				undo = map[string]any{"edits": []any{undo, undo, undo}}
			case TargetDSH:
				file = filepath.Join(home, ".dsh", "profiles", "desktop", "cordis.patch.yml")
				rt := filepath.Join(home, ".agy-dart", "dsh-runtime")
				body := dshBlockBody(node, rt, false)
				body = strings.Replace(body, "'mcp', 'fast'", yamlStr(filepath.Join(rt, "fast", "mcp-server.mjs")), 1)
				body = strings.Replace(body, "'mcp', 'context'", yamlStr(filepath.Join(rt, "context", "server.js")), 1)
				// DSH re-serializes the closing comment with the insert list's indentation.
				content = "- id: KEEP_CUSTOM\n" + managedBlockStart + "\n" + body + "\n  " + managedBlockEnd + "\n"
				undo["dedicated"] = true
				undo["mcpOnly"] = false
			case TargetCodex:
				file = filepath.Join(home, ".codex", "config.toml")
				body := codexBlockBody(node)
				for name, target := range map[string]string{"fast": "fast/mcp-server.mjs", "context": "context/server.js"} {
					src, _ := json.Marshal([]string{"mcp", name})
					dst, _ := json.Marshal([]string{filepath.Join(string(l.Runtime), target)})
					body = strings.Replace(body, string(src), string(dst), 1)
				}
				content = "model = \"KEEP_CUSTOM\"\n" + managedBlockStart + "\n" + body + "\n" + managedBlockEnd + "\n"
			}
			seedMigration(t, file, content)
			journal, _ := json.Marshal(map[string]any{"version": 2, "files": map[string]any{file: map[string]any{"before": sha256Hex([]byte("KEEP_CUSTOM")), "after": sha256Hex([]byte(content)), "undo": undo}}})
			seedMigration(t, string(journalPathFor(l, host)), string(journal))
			ctx := context.Background()
			for i := 0; i < 2; i++ {
				if _, err := Install(ctx, env, opts); err != nil {
					t.Fatal(err)
				}
				got := readMigration(t, file)
				if strings.Contains(got, "-tool-use.mjs") || strings.Contains(got, "mcp-server.mjs") || !strings.Contains(got, "KEEP_CUSTOM") {
					t.Fatalf("old runtime or missing unrelated setting: %s", got)
				}
				if host == TargetClaude && (strings.Count(got, " hook ") != 3 || !strings.Contains(got, "9007199254740993") || strings.Index(got, " hook pre-tool-use") > strings.Index(got, "KEEP_AFTER")) {
					t.Fatalf("expected one Go hook per event: %s", got)
				}
			}
			if _, err := Uninstall(ctx, env, opts); err != nil {
				t.Fatal(err)
			}
			got := readMigration(t, file)
			if !strings.Contains(got, "KEEP_CUSTOM") || strings.Contains(got, "agy-dart") {
				t.Fatalf("unexpected config after removal: %s", got)
			}
		})
	}
}

func TestRejectedDSHMigrationRetainsOldBlock(t *testing.T) {
	env, src := testEnvAndSourceBin(t)
	file := filepath.Join(env.Home(), ".dsh", "profiles", "desktop", "cordis.patch.yml")
	before := "- id: custom\n" + managedBlockStart + "\n- id: unrecognized\n" + managedBlockEnd + "\n"
	seedMigration(t, file, before)
	opts := Options{Targets: []TargetName{TargetDSH}, SourceBinary: src}
	l, _ := ResolveLayout(env, opts)
	jpath := string(journalPathFor(l, TargetDSH))
	receipt, _ := json.Marshal(map[string]any{"version": 2, "files": map[string]any{file: map[string]any{"undo": map[string]any{"executable": "node"}}}})
	seedMigration(t, jpath, string(receipt))
	if _, err := Install(context.Background(), env, opts); err == nil {
		t.Fatal("unrecognized block accepted")
	}
	_, _ = Uninstall(context.Background(), env, opts)
	if got := readMigration(t, file); got != before || readMigration(t, jpath) != string(receipt) {
		t.Fatal("uninstall removed block after refused install")
	}
}

func TestMigrateDSHProfilesSeparately(t *testing.T) {
	env, src := testEnvAndSourceBin(t)
	ctx := context.Background()
	opts := Options{Targets: []TargetName{TargetDSH}, SourceBinary: src, Profile: "desktop"}
	if _, err := Install(ctx, env, opts); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(env.Home(), ".dsh", "profiles", "desktop", "cordis.patch.yml")
	seedMigration(t, path, readMigration(t, path)+"- id: KEEP_CUSTOM\n")
	opts.Profile = "web"
	opts.MCPOnly = true
	if _, err := Install(ctx, env, opts); err != nil {
		t.Fatal(err)
	}
	opts.MCPOnly = false
	if _, err := Uninstall(ctx, env, opts); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(readMigration(t, path), "agy-dart-native") {
		t.Fatal("lost desktop profile")
	}
	l, _ := ResolveLayout(env, opts)
	if _, err := os.Stat(filepath.Join(string(l.Runtime), "dsh", "plugin.mjs")); err != nil {
		t.Fatal(err)
	}
	opts.Profile = "desktop"
	if _, err := Uninstall(ctx, env, opts); err != nil {
		t.Fatal(err)
	}
	if got := readMigration(t, path); got != "- id: KEEP_CUSTOM\n" {
		t.Fatal(got)
	}
}

func TestMigrateAntigravityHosts(t *testing.T) {
	env, src := testEnvAndSourceBin(t)
	home := env.Home()
	other := filepath.Join(home, "other")
	env.Vars["GEMINI_HOME"] = other
	t3 := filepath.Join(home, ".t3", "userdata", "providers", "antigravity")
	first := filepath.Join(other, "config", "plugins", "agy-dart")
	second := filepath.Join(t3, "demo", "plugins", "agy-dart")
	foreign := filepath.Join(t3, "foreign", "plugins", "agy-dart", "plugin.json")
	seedMigration(t, foreign, `{"name":"foreign"}`)
	if err := os.MkdirAll(filepath.Dir(second), 0700); err != nil {
		t.Fatal(err)
	}
	opts := Options{SourceBinary: src}
	l, _ := ResolveLayout(env, opts)
	marker, _ := json.Marshal(map[string]any{"primary": normFileKey(l.PluginRoot), "target": first, "files": []string{"plugin.json"}})
	seedMigration(t, filepath.Join(first, "plugin.json"), `{"name":"agy-dart","version":"1.22.17"}`)
	seedMigration(t, filepath.Join(first, ".agy-dart-sync.json"), string(marker))
	seedMigration(t, filepath.Join(first, "rules", "notes.local.md"), "KEEP_CUSTOM")
	ctx := context.Background()
	project := opts
	project.Project = pathutil.Abs(filepath.Join(home, "project"))
	if _, err := Install(ctx, env, project); err != nil {
		t.Fatal(err)
	}
	mixed := project
	mixed.Targets = []TargetName{TargetAll}
	if _, err := Install(ctx, env, mixed); err == nil {
		t.Fatal("--project accepted global host installation")
	}
	if _, err := Uninstall(ctx, env, mixed); err == nil {
		t.Fatal("--project accepted global host removal")
	}
	single := opts
	single.NoSyncHosts = true
	if _, err := Install(ctx, env, single); err != nil {
		t.Fatal(err)
	}
	if _, err := Uninstall(ctx, env, single); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(readMigration(t, filepath.Join(first, "plugin.json")), "1.22.17") {
		t.Fatal("project or --no-sync-hosts modified secondary host")
	}
	seedMigration(t, filepath.Join(filepath.Dir(src), shimBinaryFileName()), "shim")
	for i := 0; i < 2; i++ {
		if result, err := Install(ctx, env, opts); err != nil {
			t.Fatal(err)
		} else if len(result.SkippedHosts) != 1 || result.SkippedHosts[0] != filepath.Dir(foreign) {
			t.Fatalf("unreported unowned host: %+v", result)
		}
		for _, p := range []string{first, second} {
			if got := readMigration(t, filepath.Join(p, "hooks.json")); !strings.Contains(got, "hook pre-tool-use") {
				t.Fatalf("hook not switched in %s", p)
			}
			if readMigration(t, filepath.Join(p, "bin", shimBinaryFileName())) != "shim" {
				t.Fatal("missing local shim in", p)
			}
		}
	}
	if _, err := Uninstall(ctx, env, opts); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{first, second} {
		if _, err := os.Stat(filepath.Join(p, "plugin.json")); !os.IsNotExist(err) {
			t.Fatalf("left managed plugin in %s", p)
		}
	}
	if readMigration(t, foreign) != `{"name":"foreign"}` || readMigration(t, filepath.Join(first, "rules", "notes.local.md")) != "KEEP_CUSTOM" {
		t.Fatal("modified unowned files")
	}
}

func TestInstallPlansRollback(t *testing.T) {
	root := t.TempDir()
	abs := func(name string) pathutil.Abs { return pathutil.Abs(filepath.Join(root, name)) }
	seedMigration(t, string(abs("settings")), "OLD")
	seedMigration(t, string(abs("receipt")), "PREVIOUS")
	plans := []installPlan{
		{path: abs("receipt"), journal: NewJournal(), changes: []Change{
			{Path: abs("settings"), Kind: ChangeUpdate, Before: []byte("OLD"), After: []byte("NEW")},
			{Path: abs("new"), Kind: ChangeCreate, After: []byte("NEW")},
		}},
		{path: abs("other-receipt"), journal: NewJournal(), changes: []Change{
			{Path: abs("settings/impossible"), Kind: ChangeCreate},
		}},
	}
	if err := applyPlans(context.Background(), plans); err == nil {
		t.Fatal("expected install failure")
	}
	if readMigration(t, string(abs("settings"))) != "OLD" || readMigration(t, string(abs("receipt"))) != "PREVIOUS" {
		t.Fatal("rollback lost previous config or journal")
	}
	if _, err := os.Stat(string(abs("new"))); !os.IsNotExist(err) {
		t.Fatal("created file survived failure")
	}
}
