package installer

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agy-dart/internal/coexist"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/proc"
)

func writePluginFixture(t *testing.T, pluginsRoot, dirName string, files map[string]string) string {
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

func TestDoctorCoexistenceWarnings(t *testing.T) {
	env, srcBin := testEnvAndSourceBin(t)
	ctx := context.Background()
	if _, err := Install(ctx, env, Options{Targets: []TargetName{TargetAgy}, SourceBinary: srcBin}); err != nil {
		t.Fatalf("Install: %v", err)
	}

	pluginsDir := filepath.Join(env.HomeDir, ".gemini", "config", "plugins")
	writePluginFixture(t, pluginsDir, "agy-fast", map[string]string{
		"plugin.json":     `{"name":"agy-fast"}`,
		"mcp_config.json": `{"mcpServers":{}}`,
	})
	writePluginFixture(t, pluginsDir, "context-mode", map[string]string{
		"plugin.json": `{"name":"antigravity-plugin-context-mode"}`,
		"hooks.json":  `{"context-mode":{"PreToolUse":[{"matcher":"run_command"}]}}`,
	})
	toklessDir := writePluginFixture(t, pluginsDir, "tokless", map[string]string{
		"plugin.json": `{"name":"tokless"}`,
		"hooks.json":  `{"tokless":{"PreToolUse":[{"matcher":"read_file"}]}}`,
	})
	writePluginFixture(t, pluginsDir, "agy-market", map[string]string{
		"plugin.json": `{"name":"agy-market"}`,
	})
	writePluginFixture(t, pluginsDir, "obsidian-prism", map[string]string{
		"plugin.json": `{"name":"obsidian-prism"}`,
	})
	writePluginFixture(t, pluginsDir, "agy-meme", map[string]string{
		"plugin.json": `{"name":"agy-meme"}`,
	})
	writePluginFixture(t, pluginsDir, "self-copy", map[string]string{
		"plugin.json": `{"name":"agy-dart"}`,
	})

	rep, err := Doctor(ctx, env, Options{Targets: []TargetName{TargetAgy}, SourceBinary: srcBin})
	if err != nil {
		t.Fatalf("Doctor: %v", err)
	}
	if !rep.OK {
		t.Fatalf("coexistence warnings must be non-fatal, got OK=false: %+v", rep)
	}
	if len(rep.CoexistenceWarnings) != 3 {
		t.Fatalf("expected 3 coexistence warnings, got %d: %+v", len(rep.CoexistenceWarnings), rep.CoexistenceWarnings)
	}

	wantOrder := []struct {
		plugin   string
		severity string
		kind     string
	}{
		{"agy-fast", coexist.SeverityHigh, coexist.KindDuplicateFastMCPAndSessionStart},
		{"antigravity-plugin-context-mode", coexist.SeverityHigh, coexist.KindDuplicateContextGuard},
		{"tokless", coexist.SeverityMedium, coexist.KindDuplicateReadGuardHook},
	}
	for i, want := range wantOrder {
		got := rep.CoexistenceWarnings[i]
		if got.Plugin != want.plugin || got.Severity != want.severity || got.Kind != want.kind {
			t.Fatalf("warning[%d] = %+v, want plugin=%q severity=%q kind=%q", i, got, want.plugin, want.severity, want.kind)
		}
		if got.Path == "" || got.Reason == "" || got.Recommendation == "" {
			t.Fatalf("warning[%d] missing required text fields: %+v", i, got)
		}
	}

	rawJSON, err := json.Marshal(rep)
	if err != nil {
		t.Fatalf("marshal DoctorReport: %v", err)
	}
	var decoded struct {
		CoexistenceWarnings []map[string]any `json:"coexistenceWarnings"`
	}
	if err := json.Unmarshal(rawJSON, &decoded); err != nil {
		t.Fatalf("unmarshal DoctorReport: %v", err)
	}
	if len(decoded.CoexistenceWarnings) != 3 {
		t.Fatalf("expected 3 JSON coexistenceWarnings, got %s", string(rawJSON))
	}

	var out, errBuf bytes.Buffer
	code := Main(proc.Stdio{Out: &out, Err: &errBuf}, env, Options{
		Action:       ActionDoctor,
		Targets:      []TargetName{TargetAgy},
		SourceBinary: srcBin,
	})
	if code != 0 {
		t.Fatalf("Main doctor exit=%d stderr=%s", code, errBuf.String())
	}
	txt := out.String()
	for _, want := range []string{
		"Coexistence warnings (3):",
		"agy-fast",
		"duplicate_fast_mcp_and_session_start",
		"antigravity-plugin-context-mode",
		"duplicate_context_guard",
		"tokless",
		"duplicate_read_guard_hook",
	} {
		if !strings.Contains(txt, want) {
			t.Fatalf("doctor text output missing %q:\n%s", want, txt)
		}
	}

	hooksPath := filepath.Join(toklessDir, "hooks.json")
	for _, tc := range []struct {
		name    string
		prepare func()
	}{
		{
			name: "missing hooks.json",
			prepare: func() {
				if err := os.Remove(hooksPath); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "empty object hooks.json",
			prepare: func() {
				if err := os.WriteFile(hooksPath, []byte(`{}`), 0o644); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "empty PreToolUse array",
			prepare: func() {
				if err := os.WriteFile(hooksPath, []byte(`{"tokless":{"PreToolUse":[]}}`), 0o644); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "PreToolUse only in string value",
			prepare: func() {
				if err := os.WriteFile(hooksPath, []byte(`{"note":"PreToolUse disabled"}`), 0o644); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "SessionStart only",
			prepare: func() {
				if err := os.WriteFile(hooksPath, []byte(`{"tokless":{"SessionStart":[{"command":"echo ok"}]}}`), 0o644); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "invalid json",
			prepare: func() {
				if err := os.WriteFile(hooksPath, []byte(`{"PreToolUse": [broken`), 0o644); err != nil {
					t.Fatal(err)
				}
			},
		},
	} {
		t.Run("tokless_"+tc.name, func(t *testing.T) {
			tc.prepare()
			r, rErr := Doctor(ctx, env, Options{Targets: []TargetName{TargetAgy}, SourceBinary: srcBin})
			if rErr != nil {
				t.Fatalf("Doctor: %v", rErr)
			}
			if len(r.CoexistenceWarnings) != 2 {
				t.Fatalf("expected 2 warnings without guarded tokless, got %+v", r.CoexistenceWarnings)
			}
			if r.CoexistenceWarnings[0].Plugin != "agy-fast" || r.CoexistenceWarnings[1].Plugin != "antigravity-plugin-context-mode" {
				t.Fatalf("unexpected remaining warnings: %+v", r.CoexistenceWarnings)
			}
		})
	}
}

func TestDoctorNoCoexistenceWarningsWhenOnlyBenignAndMetaOverride(t *testing.T) {
	env, srcBin := testEnvAndSourceBin(t)
	ctx := context.Background()
	if _, err := Install(ctx, env, Options{Targets: []TargetName{TargetAgy}, SourceBinary: srcBin}); err != nil {
		t.Fatalf("Install: %v", err)
	}

	pluginsDir := filepath.Join(env.HomeDir, ".gemini", "config", "plugins")
	writePluginFixture(t, pluginsDir, "agy-market", map[string]string{
		"plugin.json": `{"name":"agy-market"}`,
	})
	writePluginFixture(t, pluginsDir, "obsidian-prism", map[string]string{
		"plugin.json": `{"name":"obsidian-prism"}`,
	})
	writePluginFixture(t, pluginsDir, "tokless", map[string]string{
		"plugin.json": `{"name":"tokless"}`,
	})

	rep, err := Doctor(ctx, env, Options{Targets: []TargetName{TargetAgy}, SourceBinary: srcBin})
	if err != nil {
		t.Fatalf("Doctor: %v", err)
	}
	if len(rep.CoexistenceWarnings) != 0 {
		t.Fatalf("expected zero coexistence warnings for benign plugins, got %+v", rep.CoexistenceWarnings)
	}
	rawJSON, err := json.Marshal(rep)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rawJSON), "coexistenceWarnings") {
		t.Fatalf("expected coexistenceWarnings omitted when empty: %s", string(rawJSON))
	}

	writePluginFixture(t, pluginsDir, "renamed-fast", map[string]string{
		"plugin.json": `{"name":"agy-fast"}`,
	})
	rep2, err := Doctor(ctx, env, Options{Targets: []TargetName{TargetAgy}, SourceBinary: srcBin})
	if err != nil {
		t.Fatalf("Doctor: %v", err)
	}
	if len(rep2.CoexistenceWarnings) != 1 || rep2.CoexistenceWarnings[0].Plugin != "agy-fast" {
		t.Fatalf("expected plugin.json name override to detect agy-fast, got %+v", rep2.CoexistenceWarnings)
	}
}

func TestDoctorCoexistenceDiscoversSyncedHostsAndWorkspacePlugins(t *testing.T) {
	env, srcBin := testEnvAndSourceBin(t)
	ctx := context.Background()
	if _, err := Install(ctx, env, Options{Targets: []TargetName{TargetAgy}, SourceBinary: srcBin}); err != nil {
		t.Fatalf("Install: %v", err)
	}

	wsDir := filepath.Join(env.HomeDir, "project-ws")
	writePluginFixture(t, filepath.Join(wsDir, ".agents", "plugins"), "context-mode", map[string]string{
		"plugin.json": `{"name":"context-mode"}`,
	})
	syncedPlugins := filepath.Join(env.HomeDir, "alt-host", "plugins")
	writePluginFixture(t, syncedPlugins, "agy-fast", map[string]string{
		"plugin.json": `{"name":"agy-fast"}`,
	})
	regPath := filepath.Join(env.HomeDir, ".agy-dart", "synced-hosts", "alt.json")
	if err := os.MkdirAll(filepath.Dir(regPath), 0o755); err != nil {
		t.Fatal(err)
	}
	regBody, _ := json.Marshal(map[string]string{
		"target": filepath.Join(syncedPlugins, "agy-dart"),
	})
	if err := os.WriteFile(regPath, regBody, 0o644); err != nil {
		t.Fatal(err)
	}

	rep, err := Doctor(ctx, env, Options{Targets: []TargetName{TargetAgy}, SourceBinary: srcBin, Project: pathutil.Abs(wsDir)})
	if err != nil {
		t.Fatalf("Doctor: %v", err)
	}
	if len(rep.CoexistenceWarnings) != 2 {
		t.Fatalf("expected 2 discovered coexistence warnings, got %+v", rep.CoexistenceWarnings)
	}
	if rep.CoexistenceWarnings[0].Plugin != "agy-fast" || rep.CoexistenceWarnings[1].Plugin != "context-mode" {
		t.Fatalf("unexpected warnings: %+v", rep.CoexistenceWarnings)
	}
}
