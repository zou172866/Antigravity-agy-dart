package devtools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agy-dart/internal/coexist"
	"agy-dart/internal/config"
)

func writeAuditPluginFixture(t *testing.T, pluginsRoot, dirName string, files map[string]string) string {
	t.Helper()
	dir := filepath.Join(pluginsRoot, dirName)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for rel, content := range files {
		full := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestAuditCacheCoexistenceWarningsAndDedup(t *testing.T) {
	home := t.TempDir()
	ws := t.TempDir()
	homeCfg := filepath.Join(home, ".gemini", "config")
	homePlugins := filepath.Join(homeCfg, "plugins")

	writeAuditPluginFixture(t, homePlugins, "agy-dart", map[string]string{
		"plugin.json": `{"name":"agy-dart"}`,
	})
	writeAuditPluginFixture(t, homePlugins, "agy-fast", map[string]string{
		"plugin.json":     `{"name":"agy-fast"}`,
		"mcp_config.json": `{"mcpServers":{}}`,
	})
	writeAuditPluginFixture(t, homePlugins, "context-mode", map[string]string{
		"plugin.json": `{"name":"context-mode"}`,
	})
	toklessDir := writeAuditPluginFixture(t, homePlugins, "tokless", map[string]string{
		"plugin.json": `{"name":"tokless"}`,
		"hooks.json":  `{"hooks":{"PreToolUse":[{"matcher":"read_file"}]}}`,
	})
	writeAuditPluginFixture(t, homePlugins, "agy-market", map[string]string{
		"plugin.json": `{"name":"agy-market"}`,
	})
	writeAuditPluginFixture(t, homePlugins, "obsidian-prism", map[string]string{
		"plugin.json": `{"name":"obsidian-prism"}`,
	})

	env := config.MapEnv{
		HomeDir: home,
		CwdDir:  ws,
		Vars:    map[string]string{"AGY_DART_CONFIG_PATH": filepath.Join(home, "missing.json")},
	}

	rep, err := AuditCache(context.Background(), env, CacheAuditOptions{
		WorkspaceDir: ws,
		ConfigDir:    homeCfg,
		NoLive:       true,
	})
	if err != nil {
		t.Fatalf("AuditCache: %v", err)
	}
	if len(rep.CoexistenceWarnings) != 3 {
		t.Fatalf("expected 3 deduplicated coexistence warnings, got %+v", rep.CoexistenceWarnings)
	}
	if rep.CoexistenceWarnings[0].Plugin != "agy-fast" ||
		rep.CoexistenceWarnings[1].Plugin != "context-mode" ||
		rep.CoexistenceWarnings[2].Plugin != "tokless" {
		t.Fatalf("unexpected sorted warning order: %+v", rep.CoexistenceWarnings)
	}
	if rep.CoexistenceWarnings[0].Kind != coexist.KindDuplicateFastMCPAndSessionStart ||
		rep.CoexistenceWarnings[1].Kind != coexist.KindDuplicateContextGuard ||
		rep.CoexistenceWarnings[2].Kind != coexist.KindDuplicateReadGuardHook {
		t.Fatalf("unexpected warning kinds: %+v", rep.CoexistenceWarnings)
	}

	md := formatCacheAuditMarkdown(rep)
	for _, want := range []string{
		"### Plugin Coexistence Warnings",
		"`agy-fast`",
		"`context-mode`",
		"`tokless`",
		"`duplicate_fast_mcp_and_session_start`",
		"`duplicate_context_guard`",
		"`duplicate_read_guard_hook`",
	} {
		if !strings.Contains(md, want) {
			t.Fatalf("audit markdown missing %q:\n%s", want, md)
		}
	}

	rawJSON, err := json.Marshal(rep)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(rawJSON), `"coexistenceWarnings"`) {
		t.Fatalf("expected coexistenceWarnings JSON key: %s", string(rawJSON))
	}

	if err := os.WriteFile(filepath.Join(toklessDir, "hooks.json"), []byte(`{}`), 0o644); err != nil {
		t.Fatal(err)
	}
	repNoTokless, err := AuditCache(context.Background(), env, CacheAuditOptions{
		WorkspaceDir: ws,
		ConfigDir:    homeCfg,
		NoLive:       true,
	})
	if err != nil {
		t.Fatalf("AuditCache(empty tokless hooks): %v", err)
	}
	if len(repNoTokless.CoexistenceWarnings) != 2 {
		t.Fatalf("expected 2 warnings after emptying tokless hooks.json, got %+v", repNoTokless.CoexistenceWarnings)
	}
	if repNoTokless.CoexistenceWarnings[0].Plugin != "agy-fast" || repNoTokless.CoexistenceWarnings[1].Plugin != "context-mode" {
		t.Fatalf("unexpected remaining warnings: %+v", repNoTokless.CoexistenceWarnings)
	}

	customCfg := filepath.Join(home, "alt-config")
	writeAuditPluginFixture(t, filepath.Join(customCfg, "plugins"), "tokless", map[string]string{
		"plugin.json": `{"name":"tokless"}`,
		"hooks.json":  `{"PreToolUse":[{"matcher":"read_file"}]}`,
	})
	repMerged, err := AuditCache(context.Background(), env, CacheAuditOptions{
		WorkspaceDir: ws,
		ConfigDir:    customCfg,
		NoLive:       true,
	})
	if err != nil {
		t.Fatalf("AuditCache(merged): %v", err)
	}
	if len(repMerged.CoexistenceWarnings) != 3 {
		t.Fatalf("expected 3 merged warnings across customCfg and homeCfg, got %+v", repMerged.CoexistenceWarnings)
	}
}

func TestAuditCacheOmitsCoexistenceSectionWhenClean(t *testing.T) {
	home := t.TempDir()
	ws := t.TempDir()
	homeCfg := filepath.Join(home, ".gemini", "config")
	homePlugins := filepath.Join(homeCfg, "plugins")

	writeAuditPluginFixture(t, homePlugins, "agy-dart", map[string]string{
		"plugin.json": `{"name":"agy-dart"}`,
	})
	writeAuditPluginFixture(t, homePlugins, "agy-market", map[string]string{
		"plugin.json": `{"name":"agy-market"}`,
	})
	writeAuditPluginFixture(t, homePlugins, "obsidian-prism", map[string]string{
		"plugin.json": `{"name":"obsidian-prism"}`,
	})
	writeAuditPluginFixture(t, homePlugins, "tokless", map[string]string{
		"plugin.json": `{"name":"tokless"}`,
	})

	env := config.MapEnv{
		HomeDir: home,
		CwdDir:  ws,
		Vars:    map[string]string{"AGY_DART_CONFIG_PATH": filepath.Join(home, "missing.json")},
	}
	rep, err := AuditCache(context.Background(), env, CacheAuditOptions{
		WorkspaceDir: ws,
		ConfigDir:    homeCfg,
		NoLive:       true,
	})
	if err != nil {
		t.Fatalf("AuditCache: %v", err)
	}
	if len(rep.CoexistenceWarnings) != 0 {
		t.Fatalf("expected 0 warnings, got %+v", rep.CoexistenceWarnings)
	}
	md := formatCacheAuditMarkdown(rep)
	if strings.Contains(md, "### Plugin Coexistence Warnings") {
		t.Fatalf("expected no Plugin Coexistence Warnings section when clean:\n%s", md)
	}
	rawJSON, err := json.Marshal(rep)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rawJSON), "coexistenceWarnings") {
		t.Fatalf("expected coexistenceWarnings omitted when empty: %s", string(rawJSON))
	}
}

func TestAuditCacheDiscoversSyncedHostsAndWorkspacePlugins(t *testing.T) {
	home := t.TempDir()
	ws := t.TempDir()
	homeCfg := filepath.Join(home, ".gemini", "config")
	writeAuditPluginFixture(t, filepath.Join(ws, ".agents", "plugins"), "context-mode", map[string]string{
		"plugin.json": `{"name":"context-mode"}`,
	})
	altPlugins := filepath.Join(home, "alt-host", "plugins")
	writeAuditPluginFixture(t, altPlugins, "agy-fast", map[string]string{
		"plugin.json": `{"name":"agy-fast"}`,
	})
	regPath := filepath.Join(home, ".agy-dart", "synced-hosts", "alt.json")
	if err := os.MkdirAll(filepath.Dir(regPath), 0o755); err != nil {
		t.Fatal(err)
	}
	regBody, _ := json.Marshal(map[string]string{"target": filepath.Join(altPlugins, "agy-dart")})
	if err := os.WriteFile(regPath, regBody, 0o644); err != nil {
		t.Fatal(err)
	}

	env := config.MapEnv{
		HomeDir: home,
		CwdDir:  ws,
		Vars:    map[string]string{"AGY_DART_CONFIG_PATH": filepath.Join(home, "missing.json")},
	}
	rep, err := AuditCache(context.Background(), env, CacheAuditOptions{
		WorkspaceDir: ws,
		ConfigDir:    homeCfg,
		NoLive:       true,
	})
	if err != nil {
		t.Fatalf("AuditCache: %v", err)
	}
	if len(rep.CoexistenceWarnings) != 2 || rep.CoexistenceWarnings[0].Plugin != "agy-fast" || rep.CoexistenceWarnings[1].Plugin != "context-mode" {
		t.Fatalf("expected 2 discovered coexistence warnings, got %+v", rep.CoexistenceWarnings)
	}
}

func TestAuditCacheDetectsToolLoadingFromMCPConfig(t *testing.T) {
	runCase := func(t *testing.T, mcpCfgJSON string, extraVars map[string]string, want string) {
		t.Helper()
		home := t.TempDir()
		ws := t.TempDir()
		homeCfg := filepath.Join(home, ".gemini", "config")
		writeAuditPluginFixture(t, filepath.Join(homeCfg, "plugins"), "agy-dart", map[string]string{
			"plugin.json":     `{"name":"agy-dart"}`,
			"mcp_config.json": mcpCfgJSON,
		})
		vars := map[string]string{
			"AGY_DART_CONFIG_PATH": filepath.Join(home, "missing.json"),
		}
		for k, v := range extraVars {
			vars[k] = v
		}
		env := config.MapEnv{HomeDir: home, CwdDir: ws, Vars: vars}
		rep, err := AuditCache(context.Background(), env, CacheAuditOptions{
			WorkspaceDir: ws,
			ConfigDir:    homeCfg,
			NoLive:       true,
		})
		if err != nil {
			t.Fatalf("AuditCache: %v", err)
		}
		if rep.ToolLoading != want {
			t.Fatalf("ToolLoading=%q, want %q", rep.ToolLoading, want)
		}
	}

	t.Run("auto-detects lazy", func(t *testing.T) {
		runCase(t, `{"mcpServers":{"fast":{"command":"agy-dart"},"context":{"command":"agy-dart"}}}`, nil, "lazy")
	})
	t.Run("auto-detects eager", func(t *testing.T) {
		runCase(t, `{"mcpServers":{"fast":{"tools":{"batch_search":{"eager":true}}},"context":{"tools":{"ctx_search":{"eager":true}}}}}`, nil, "eager")
	})
	t.Run("explicit env override wins over mcp_config", func(t *testing.T) {
		runCase(
			t,
			`{"mcpServers":{"fast":{"command":"agy-dart"},"context":{"command":"agy-dart"}}}`,
			map[string]string{"AGY_DART_TOOL_LOADING": "eager"},
			"eager",
		)
	})
	t.Run("explicit config file override wins over mcp_config", func(t *testing.T) {
		home := t.TempDir()
		ws := t.TempDir()
		homeCfg := filepath.Join(home, ".gemini", "config")
		cfgFile := filepath.Join(home, "config.json")
		if err := os.WriteFile(cfgFile, []byte(`{"toolLoading":"fast-eager"}`), 0o644); err != nil {
			t.Fatal(err)
		}
		writeAuditPluginFixture(t, filepath.Join(homeCfg, "plugins"), "agy-dart", map[string]string{
			"plugin.json":     `{"name":"agy-dart"}`,
			"mcp_config.json": `{"mcpServers":{"fast":{"command":"agy-dart"},"context":{"command":"agy-dart"}}}`,
		})
		env := config.MapEnv{
			HomeDir: home,
			CwdDir:  ws,
			Vars:    map[string]string{"AGY_DART_CONFIG_PATH": cfgFile},
		}
		rep, err := AuditCache(context.Background(), env, CacheAuditOptions{
			WorkspaceDir: ws,
			ConfigDir:    homeCfg,
			NoLive:       true,
		})
		if err != nil {
			t.Fatalf("AuditCache: %v", err)
		}
		if rep.ToolLoading != "fast-eager" {
			t.Fatalf("ToolLoading=%q, want %q", rep.ToolLoading, "fast-eager")
		}
	})
}

func TestAuditCacheConfigDirEnvAutoDetection(t *testing.T) {
	cases := []struct {
		name      string
		envKey    string
		wantMode  string
		writeHome bool
	}{
		{
			name:      "ANTIGRAVITY_CONFIG_DIR",
			envKey:    "ANTIGRAVITY_CONFIG_DIR",
			wantMode:  "lazy",
			writeHome: true,
		},
		{
			name:      "GEMINI_CONFIG_DIR",
			envKey:    "GEMINI_CONFIG_DIR",
			wantMode:  "lazy",
			writeHome: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			ws := t.TempDir()
			customCfg := filepath.Join(t.TempDir(), "custom-cfg")
			if tc.writeHome {
				writeAuditPluginFixture(t, filepath.Join(home, ".gemini", "config", "plugins"), "agy-dart", map[string]string{
					"plugin.json":     `{"name":"agy-dart"}`,
					"mcp_config.json": `{"mcpServers":{"fast":{"tools":{"batch_search":{"eager":true}}},"context":{"tools":{"ctx_search":{"eager":true}}}}}`,
				})
			}
			writeAuditPluginFixture(t, filepath.Join(customCfg, "plugins"), "agy-dart", map[string]string{
				"plugin.json":     `{"name":"agy-dart"}`,
				"mcp_config.json": `{"mcpServers":{"fast":{"command":"agy-dart"},"context":{"command":"agy-dart"}}}`,
			})
			env := config.MapEnv{
				HomeDir: home,
				CwdDir:  ws,
				Vars: map[string]string{
					"AGY_DART_CONFIG_PATH": filepath.Join(home, "missing.json"),
					tc.envKey:              customCfg,
				},
			}
			rep, err := AuditCache(context.Background(), env, CacheAuditOptions{
				WorkspaceDir: ws,
				NoLive:       true,
			})
			if err != nil {
				t.Fatalf("AuditCache: %v", err)
			}
			if rep.ToolLoading != tc.wantMode {
				t.Fatalf("%s: ToolLoading=%q, want %q", tc.envKey, rep.ToolLoading, tc.wantMode)
			}
		})
	}
}

func TestAuditCacheWorkspaceOnlyAndExplicitConfigDirIsolation(t *testing.T) {
	t.Run("workspace_only_skips_global_and_synced_plugins", func(t *testing.T) {
		home := t.TempDir()
		ws := t.TempDir()
		homeCfg := filepath.Join(home, ".gemini", "config")
		writeAuditPluginFixture(t, filepath.Join(homeCfg, "plugins"), "agy-fast", map[string]string{
			"plugin.json": `{"name":"agy-fast"}`,
		})
		writeAuditPluginFixture(t, filepath.Join(homeCfg, "plugins"), "agy-dart", map[string]string{
			"plugin.json":     `{"name":"agy-dart"}`,
			"mcp_config.json": `{"mcpServers":{"fast":{"command":"agy-dart"},"context":{"command":"agy-dart"}}}`,
		})
		altPlugins := filepath.Join(home, "alt-host", "plugins")
		writeAuditPluginFixture(t, altPlugins, "tokless", map[string]string{
			"plugin.json": `{"name":"tokless"}`,
			"hooks.json":  `{"hooks":{"PreToolUse":[{"matcher":"read_file"}]}}`,
		})
		regPath := filepath.Join(home, ".agy-dart", "synced-hosts", "alt.json")
		if err := os.MkdirAll(filepath.Dir(regPath), 0o755); err != nil {
			t.Fatal(err)
		}
		regBody, _ := json.Marshal(map[string]string{"target": filepath.Join(altPlugins, "agy-dart")})
		if err := os.WriteFile(regPath, regBody, 0o644); err != nil {
			t.Fatal(err)
		}
		writeAuditPluginFixture(t, filepath.Join(ws, ".agents", "plugins"), "context-mode", map[string]string{
			"plugin.json": `{"name":"context-mode"}`,
		})

		env := config.MapEnv{
			HomeDir: home,
			CwdDir:  ws,
			Vars:    map[string]string{"AGY_DART_CONFIG_PATH": filepath.Join(home, "missing.json")},
		}
		rep, err := AuditCache(context.Background(), env, CacheAuditOptions{
			WorkspaceDir:  ws,
			WorkspaceOnly: true,
			NoLive:        true,
		})
		if err != nil {
			t.Fatalf("AuditCache(WorkspaceOnly): %v", err)
		}
		if len(rep.CoexistenceWarnings) != 1 || rep.CoexistenceWarnings[0].Plugin != "context-mode" {
			t.Fatalf("WorkspaceOnly leaked global/synced plugins: %+v", rep.CoexistenceWarnings)
		}
		if rep.ToolLoading != "fast-eager" {
			t.Fatalf("WorkspaceOnly leaked global mcp_config.json: ToolLoading=%q, want fast-eager", rep.ToolLoading)
		}
	})

	for _, tc := range []struct {
		name      string
		optConfig bool
		envKey    string
	}{
		{name: "explicit_opts_config_dir_no_home_fallback", optConfig: true},
		{name: "ANTIGRAVITY_CONFIG_DIR_no_home_fallback", envKey: "ANTIGRAVITY_CONFIG_DIR"},
		{name: "GEMINI_CONFIG_DIR_no_home_fallback", envKey: "GEMINI_CONFIG_DIR"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			ws := t.TempDir()
			emptyCfg := filepath.Join(t.TempDir(), "empty-cfg")
			if err := os.MkdirAll(filepath.Join(emptyCfg, "plugins"), 0o755); err != nil {
				t.Fatal(err)
			}
			writeAuditPluginFixture(t, filepath.Join(home, ".gemini", "config", "plugins"), "agy-dart", map[string]string{
				"plugin.json":     `{"name":"agy-dart"}`,
				"mcp_config.json": `{"mcpServers":{"fast":{"command":"agy-dart"},"context":{"command":"agy-dart"}}}`,
			})
			vars := map[string]string{"AGY_DART_CONFIG_PATH": filepath.Join(home, "missing.json")}
			opts := CacheAuditOptions{WorkspaceDir: ws, NoLive: true}
			if tc.optConfig {
				opts.ConfigDir = emptyCfg
			} else {
				vars[tc.envKey] = emptyCfg
			}
			env := config.MapEnv{HomeDir: home, CwdDir: ws, Vars: vars}
			rep, err := AuditCache(context.Background(), env, opts)
			if err != nil {
				t.Fatalf("AuditCache: %v", err)
			}
			if rep.ToolLoading != "fast-eager" {
				t.Fatalf("%s leaked HOME mcp_config.json: ToolLoading=%q, want fast-eager", tc.name, rep.ToolLoading)
			}
		})
	}
}
