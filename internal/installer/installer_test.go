package installer

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	agydart "agy-dart"
	"agy-dart/internal/config"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/proc"
	"agy-dart/internal/store"
)

func testEnvAndSourceBin(t *testing.T) (config.MapEnv, string) {
	t.Helper()
	home := t.TempDir()
	srcBin := filepath.Join(t.TempDir(), binaryFileName())
	if err := os.WriteFile(srcBin, []byte("fake-agy-dart-binary"), 0o755); err != nil {
		t.Fatalf("write fake source binary: %v", err)
	}
	env := config.MapEnv{
		HomeDir: home,
		CwdDir:  home,
		Vars: map[string]string{
			"HOME":                 home,
			"USERPROFILE":          home,
			"AGY_DART_DB_PATH":     filepath.Join(home, ".agy-dart", "context.db"),
			"AGY_DART_CONFIG_PATH": filepath.Join(home, ".agy-dart", "config.json"),
		},
	}
	return env, srcBin
}

func TestAgyManifestGoldenShapes(t *testing.T) {
	hooksRaw, err := BuildAgyHooksJSON("/opt/agy-dart/bin/agy-dart", ModeHost45k)
	if err != nil {
		t.Fatalf("BuildAgyHooksJSON: %v", err)
	}
	var hooksDoc map[string]any
	if err := json.Unmarshal(hooksRaw, &hooksDoc); err != nil {
		t.Fatalf("unmarshal hooks.json: %v", err)
	}
	lc, ok := hooksDoc["agy-dart-lifecycle"].(map[string]any)
	if !ok {
		t.Fatalf("hooks.json missing agy-dart-lifecycle wrapper: %s", hooksRaw)
	}
	preList := lc["PreToolUse"].([]any)
	pre0 := preList[0].(map[string]any)
	if pre0["matcher"] != "run_command|read_file|view_file" {
		t.Fatalf("unexpected PreToolUse matcher: %v", pre0["matcher"])
	}
	nestedPre := pre0["hooks"].([]any)
	if len(nestedPre) != 1 || nestedPre[0].(map[string]any)["timeout"] != float64(10) {
		t.Fatalf("unexpected PreToolUse nested hooks: %v", pre0["hooks"])
	}
	if !strings.Contains(nestedPre[0].(map[string]any)["command"].(string), "hook pre-tool-use") {
		t.Fatalf("PreToolUse command must invoke hook pre-tool-use: %v", nestedPre[0])
	}
	postList := lc["PostToolUse"].([]any)
	post0 := postList[0].(map[string]any)
	for _, name := range []string{"batch_search", "read_slices", "ctx_search", "call_mcp_tool"} {
		if !strings.Contains(post0["matcher"].(string), name) {
			t.Errorf("no PostToolUse receipt for %s", name)
		}
	}
	if _, ok := post0["hooks"].([]any); !ok {
		t.Fatalf("PostToolUse missing nested hooks array")
	}
	if len(lc["SessionStart"].([]any)) != 1 || len(lc["PreInvocation"].([]any)) != 1 || len(lc["Stop"].([]any)) != 1 {
		t.Fatalf("missing lifecycle events in hooks.json")
	}

	mcpRaw, err := BuildAgyMCPConfigJSON("/opt/agy-dart/bin/agy-dart", ToolLoadingFastEager)
	if err != nil {
		t.Fatalf("BuildAgyMCPConfigJSON: %v", err)
	}
	var mcpDoc map[string]any
	if err := json.Unmarshal(mcpRaw, &mcpDoc); err != nil {
		t.Fatalf("unmarshal mcp_config.json: %v", err)
	}
	servers := mcpDoc["mcpServers"].(map[string]any)
	if _, hasFast := servers["fast"]; !hasFast {
		t.Fatalf("mcp_config.json missing 'fast' key: %v", servers)
	}
	if _, hasCtx := servers["context"]; !hasCtx {
		t.Fatalf("mcp_config.json missing 'context' key: %v", servers)
	}
	if _, bad := servers["agy-dart_fast"]; bad {
		t.Fatalf("mcp_config.json must NEVER use agy-dart_fast key")
	}
	fastSrv := servers["fast"].(map[string]any)
	fastTools := fastSrv["tools"].(map[string]any)
	if len(fastTools) != len(FastMCPToolNames) {
		t.Fatalf("expected %d eager fast tools, got %d", len(FastMCPToolNames), len(fastTools))
	}
	ctxSrv := servers["context"].(map[string]any)
	if ctxSrv["timeoutSeconds"] != float64(310) {
		t.Fatalf("expected timeoutSeconds 310, got %v", ctxSrv["timeoutSeconds"])
	}
	if _, hasTools := ctxSrv["tools"]; hasTools {
		t.Fatalf("fast-eager should not mark context tools eager")
	}

	sidecarRaw, err := BuildAgySidecarJSON("/opt/agy-dart/bin/agy-dart")
	if err != nil {
		t.Fatalf("BuildAgySidecarJSON: %v", err)
	}
	var sidecarDoc map[string]any
	if err := json.Unmarshal(sidecarRaw, &sidecarDoc); err != nil {
		t.Fatalf("unmarshal sidecar.json: %v", err)
	}
	if sidecarDoc["display_name"] != "agy-dart Context" || sidecarDoc["restart_policy"] != "always" || sidecarDoc["has_web_ui"] != true {
		t.Fatalf("sidecar.json missing top-level metadata: %v", sidecarDoc)
	}
	perms := sidecarDoc["agent_permissions"].(map[string]any)
	if perms["allows_user_interactions"] != true {
		t.Fatalf("sidecar.json missing allows_user_interactions: %v", perms)
	}
	uiCfg := sidecarDoc["ui_config"].(map[string]any)
	views := uiCfg["views"].([]any)
	if views[0].(map[string]any)["entrypoint"] != "SIDECAR_UI_ENTRYPOINT_AUX_PANE" {
		t.Fatalf("sidecar.json missing SIDECAR_UI_ENTRYPOINT_AUX_PANE: %v", views)
	}
}

func TestAgyRoundTripModeToolLoadingAndLocalRules(t *testing.T) {
	ctx := context.Background()
	env, srcBin := testEnvAndSourceBin(t)

	localRule := filepath.Join(env.Home(), ".gemini", "config", "plugins", "agy-dart", "rules", "my.local.md")
	if err := os.MkdirAll(filepath.Dir(localRule), 0o755); err != nil {
		t.Fatalf("mkdir rules: %v", err)
	}
	if err := os.WriteFile(localRule, []byte("# user local rule\n"), 0o644); err != nil {
		t.Fatalf("write local rule: %v", err)
	}

	res, err := Install(ctx, env, Options{
		Targets:      []TargetName{TargetAgy},
		SourceBinary: srcBin,
	})
	if err != nil {
		t.Fatalf("Install agy: %v", err)
	}
	if !res.OK || res.Changed == 0 {
		t.Fatalf("unexpected install result: %+v", res)
	}

	for _, rel := range []string{
		"hooks.json",
		"mcp_config.json",
		"plugin.json",
		filepath.Join("assets", "logo.svg"),
		filepath.Join("bin", binaryFileName()),
		filepath.Join("sidecars", "dashboard", "sidecar.json"),
		filepath.Join("sidecars", "dashboard", "popout-island-mac.js"),
		filepath.Join("skills", "agy-dart", "SKILL.md"),
		filepath.Join("rules", "AGENTS.md"),
		filepath.Join("rules", "my.local.md"),
	} {
		p := filepath.Join(res.PluginRoot, rel)
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("expected installed file %s: %v", p, err)
		}
	}

	doc, err := Doctor(ctx, env, Options{Targets: []TargetName{TargetAgy}, SourceBinary: srcBin})
	if err != nil {
		t.Fatalf("Doctor: %v", err)
	}
	if !doc.OK || doc.Targets[0].State != "installed" {
		t.Fatalf("expected healthy agy doctor report, got %+v", doc)
	}

	if _, err := SetMode(ctx, env, Options{Mode: ModeStrict8k, SourceBinary: srcBin}); err != nil {
		t.Fatalf("SetMode strict-8k: %v", err)
	}
	db, err := store.Open(pathutil.Abs(env.Vars["AGY_DART_DB_PATH"]), store.MustExist, store.ServerProfile)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	cutoff, ok, err := store.GetMeta(db.Q, store.KeyCutoffGlobal())
	_ = db.Close()
	if err != nil || !ok || cutoff != 8192 {
		t.Fatalf("expected global cutoff 8192, got %d (ok=%v err=%v)", cutoff, ok, err)
	}

	if _, err := SetMode(ctx, env, Options{Mode: ModeNoReadHook, SourceBinary: srcBin}); err != nil {
		t.Fatalf("SetMode no-read-hook: %v", err)
	}
	hooksRaw, _ := os.ReadFile(filepath.Join(res.PluginRoot, "hooks.json"))
	if !strings.Contains(string(hooksRaw), `"matcher": "run_command"`) {
		t.Fatalf("expected no-read-hook matcher in hooks.json: %s", hooksRaw)
	}

	if _, err := SetMode(ctx, env, Options{Mode: ModeBalanced16, Project: pathutil.Abs(t.TempDir()), SourceBinary: srcBin}); err == nil {
		t.Fatalf("expected error for cutoff-changing mode with --project")
	}

	if _, err := SetToolLoading(ctx, env, Options{ToolLoading: ToolLoadingEager, SourceBinary: srcBin}); err != nil {
		t.Fatalf("SetToolLoading eager: %v", err)
	}
	mcpRaw, _ := os.ReadFile(filepath.Join(res.PluginRoot, "mcp_config.json"))
	if !strings.Contains(string(mcpRaw), `"ctx_search"`) {
		t.Fatalf("expected eager context tools in mcp_config.json: %s", mcpRaw)
	}

	if _, err := SetToolLoading(ctx, env, Options{ToolLoading: ToolLoadingLazy, SourceBinary: srcBin}); err != nil {
		t.Fatalf("SetToolLoading lazy: %v", err)
	}
	mcpRaw, _ = os.ReadFile(filepath.Join(res.PluginRoot, "mcp_config.json"))
	if strings.Contains(string(mcpRaw), `"apply_edits"`) {
		t.Fatalf("expected no eager tools in lazy mode: %s", mcpRaw)
	}

	if _, err := Uninstall(ctx, env, Options{Targets: []TargetName{TargetAgy}, SourceBinary: srcBin}); err != nil {
		t.Fatalf("Uninstall agy: %v", err)
	}
	if _, err := os.Stat(filepath.Join(res.PluginRoot, "hooks.json")); !os.IsNotExist(err) {
		t.Fatalf("expected hooks.json removed after uninstall")
	}
	gotLocal, err := os.ReadFile(localRule)
	if err != nil || string(gotLocal) != "# user local rule\n" {
		t.Fatalf("expected rules/my.local.md preserved after uninstall, got err=%v content=%q", err, gotLocal)
	}
}

func TestClaudeRoundTripPreservesUnrelatedKeys(t *testing.T) {
	ctx := context.Background()
	env, srcBin := testEnvAndSourceBin(t)

	claudeJSON := filepath.Join(env.Home(), ".claude.json")
	settingsJSON := filepath.Join(env.Home(), ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(settingsJSON), 0o755); err != nil {
		t.Fatalf("mkdir .claude: %v", err)
	}
	if err := os.WriteFile(claudeJSON, []byte(`{"theme":"dark","mcpServers":{"other":{"command":"echo"}}}`), 0o600); err != nil {
		t.Fatalf("write .claude.json: %v", err)
	}
	if err := os.WriteFile(settingsJSON, []byte(`{"model":"sonnet","hooks":{"PreToolUse":[{"matcher":"Write","hooks":[{"type":"command","command":"true"}]}]}}`), 0o600); err != nil {
		t.Fatalf("write settings.json: %v", err)
	}

	if _, err := Install(ctx, env, Options{Targets: []TargetName{TargetClaude}, SourceBinary: srcBin}); err != nil {
		t.Fatalf("Install claude: %v", err)
	}
	doc, err := Doctor(ctx, env, Options{Targets: []TargetName{TargetClaude}, SourceBinary: srcBin})
	if err != nil || !doc.OK {
		t.Fatalf("Doctor claude failed: err=%v doc=%+v", err, doc)
	}

	if _, err := os.Stat(filepath.Join(env.Home(), ".claude", "skills", "agy-dart", "SKILL.md")); err != nil {
		t.Fatalf("expected claude SKILL.md: %v", err)
	}
	rawClaude, _ := os.ReadFile(claudeJSON)
	if !strings.Contains(string(rawClaude), `"agy-dart_fast"`) || !strings.Contains(string(rawClaude), `"other"`) {
		t.Fatalf("unexpected .claude.json after install: %s", rawClaude)
	}

	if _, err := Uninstall(ctx, env, Options{Targets: []TargetName{TargetClaude}, SourceBinary: srcBin}); err != nil {
		t.Fatalf("Uninstall claude: %v", err)
	}
	rawClaudeAfter, _ := os.ReadFile(claudeJSON)
	if strings.Contains(string(rawClaudeAfter), `"agy-dart_fast"`) || !strings.Contains(string(rawClaudeAfter), `"other"`) {
		t.Fatalf("unexpected .claude.json after uninstall: %s", rawClaudeAfter)
	}
	rawSettingsAfter, _ := os.ReadFile(settingsJSON)
	if strings.Contains(string(rawSettingsAfter), `hook pre-tool-use`) || !strings.Contains(string(rawSettingsAfter), `"Write"`) {
		t.Fatalf("unexpected settings.json after uninstall: %s", rawSettingsAfter)
	}
}

func TestCodexRoundTripAndInlineTableRejection(t *testing.T) {
	ctx := context.Background()
	env, srcBin := testEnvAndSourceBin(t)

	codexDir := filepath.Join(env.Home(), ".codex")
	if err := os.MkdirAll(codexDir, 0o755); err != nil {
		t.Fatalf("mkdir .codex: %v", err)
	}
	configPath := filepath.Join(codexDir, "config.toml")

	for _, bad := range []string{
		"model = \"gpt-5\"\nmcp_servers = {}\n",
		"[[mcp_servers]]\nname = \"foo\"\n",
	} {
		if err := os.WriteFile(configPath, []byte(bad), 0o600); err != nil {
			t.Fatalf("write bad config.toml: %v", err)
		}
		_, err := Install(ctx, env, Options{Targets: []TargetName{TargetCodex}, SourceBinary: srcBin})
		if err == nil || !strings.Contains(strings.ToLower(err.Error()), "cannot install agy-dart into codex config.toml") {
			t.Fatalf("expected Codex inline/array rejection for %q, got %v", bad, err)
		}
		got, _ := os.ReadFile(configPath)
		if string(got) != bad {
			t.Fatalf("expected config.toml untouched after rejection")
		}
	}

	validWithMultiline := "note = \"\"\"\nmcp_servers = {}\n\"\"\"\nmodel = \"gpt-5\"\n"
	if err := os.WriteFile(configPath, []byte(validWithMultiline), 0o600); err != nil {
		t.Fatalf("write valid config.toml: %v", err)
	}
	if _, err := Install(ctx, env, Options{Targets: []TargetName{TargetCodex}, SourceBinary: srcBin}); err != nil {
		t.Fatalf("Install codex: %v", err)
	}
	doc, err := Doctor(ctx, env, Options{Targets: []TargetName{TargetCodex}, SourceBinary: srcBin})
	if err != nil || !doc.OK {
		t.Fatalf("Doctor codex failed: err=%v doc=%+v", err, doc)
	}

	if _, err := Uninstall(ctx, env, Options{Targets: []TargetName{TargetCodex}, SourceBinary: srcBin}); err != nil {
		t.Fatalf("Uninstall codex: %v", err)
	}
	after, _ := os.ReadFile(configPath)
	if string(after) != validWithMultiline {
		t.Fatalf("expected config.toml restored exactly, got %q", after)
	}
}

func TestDSHRoundTripYAMLReserializationAndHostileEdits(t *testing.T) {
	ctx := context.Background()
	env, srcBin := testEnvAndSourceBin(t)

	patchDir := filepath.Join(env.Home(), ".dsh", "profiles", "desktop")
	if err := os.MkdirAll(patchDir, 0o755); err != nil {
		t.Fatalf("mkdir dsh profile: %v", err)
	}
	patchFile := filepath.Join(patchDir, "cordis.patch.yml")
	if err := os.WriteFile(patchFile, []byte("[]\n"), 0o600); err != nil {
		t.Fatalf("write cordis.patch.yml: %v", err)
	}

	if _, err := Install(ctx, env, Options{Targets: []TargetName{TargetDSH}, SourceBinary: srcBin}); err != nil {
		t.Fatalf("Install dsh: %v", err)
	}
	rawPatch, err := os.ReadFile(patchFile)
	if err != nil {
		t.Fatalf("read cordis.patch.yml: %v", err)
	}
	if !strings.Contains(string(rawPatch), "agy-dart-native") {
		t.Fatalf("expected agy-dart-native in full DSH install: %s", rawPatch)
	}

	reformatted := strings.ReplaceAll(string(rawPatch), "args: ['mcp', 'fast']", "args: [ 'mcp', 'fast' ]")
	reformatted = strings.ReplaceAll(reformatted, "args: ['mcp', 'context']", "args: [ 'mcp', 'context' ]")
	reformatted = strings.Replace(reformatted, "\n# <<< agy-dart <<<\n", "\n\n# <<< agy-dart <<<\n", 1)
	if err := os.WriteFile(patchFile, []byte(reformatted), 0o600); err != nil {
		t.Fatalf("write reformatted patch: %v", err)
	}
	doc, err := Doctor(ctx, env, Options{Targets: []TargetName{TargetDSH}, SourceBinary: srcBin})
	if err != nil || !doc.OK {
		t.Fatalf("Doctor should accept DSH host re-serialization, got err=%v doc=%+v", err, doc)
	}

	if _, err := Uninstall(ctx, env, Options{Targets: []TargetName{TargetDSH}, SourceBinary: srcBin}); err != nil {
		t.Fatalf("Uninstall dsh: %v", err)
	}
	afterUninstall, _ := os.ReadFile(patchFile)
	if string(afterUninstall) != "[]\n" {
		t.Fatalf("expected []\\n restored on uninstall, got %q", afterUninstall)
	}

	if _, err := Install(ctx, env, Options{Targets: []TargetName{TargetDSH}, MCPOnly: true, SourceBinary: srcBin}); err != nil {
		t.Fatalf("Install dsh --mcp-only: %v", err)
	}
	mcpOnlyRaw, _ := os.ReadFile(patchFile)
	if strings.Contains(string(mcpOnlyRaw), "agy-dart-native") {
		t.Fatalf("expected --mcp-only to omit agy-dart-native: %s", mcpOnlyRaw)
	}

	hostileMutations := []struct {
		name string
		edit func(string) string
	}{
		{"stringified timeout", func(s string) string {
			return strings.Replace(s, "toolCallTimeoutMs: 180000", "toolCallTimeoutMs: '180000'", 1)
		}},
		{"inline comment", func(s string) string { return strings.Replace(s, "transport: stdio", "transport: stdio # comment", 1) }},
		{"duplicate key", func(s string) string {
			return strings.Replace(s, "transport: stdio", "transport: stdio\n        transport: stdio", 1)
		}},
		{"tab indentation", func(s string) string { return strings.Replace(s, "        transport: stdio", "\ttransport: stdio", 1) }},
		{"anchor/tag", func(s string) string { return strings.Replace(s, "transport: stdio", "transport: &a stdio", 1) }},
		{"document marker", func(s string) string { return strings.Replace(s, "- insert:", "---\n- insert:", 1) }},
	}
	for _, tc := range hostileMutations {
		hostile := tc.edit(string(mcpOnlyRaw))
		if err := os.WriteFile(patchFile, []byte(hostile), 0o600); err != nil {
			t.Fatalf("write hostile %s: %v", tc.name, err)
		}
		_, err := Install(ctx, env, Options{Targets: []TargetName{TargetDSH}, MCPOnly: true, SourceBinary: srcBin})
		if err == nil || !strings.Contains(strings.ToLower(err.Error()), "conflicting agy-dart dsh patch block") {
			t.Fatalf("expected conflicting block error for %s, got %v", tc.name, err)
		}
		got, _ := os.ReadFile(patchFile)
		if string(got) != hostile {
			t.Fatalf("expected hostile file untouched for %s", tc.name)
		}
	}
}

func TestTargetsLockActiveAndStaleReclaim(t *testing.T) {
	lockPath := pathutil.Abs(filepath.Join(t.TempDir(), "targets.lock"))

	deadOrOther := 999999
	if err := os.WriteFile(string(lockPath), []byte(`{"pid":999999,"startedAt":1700000000000,"token":"other"}`), 0o600); err != nil {
		t.Fatalf("write lock: %v", err)
	}
	_, err := AcquireTargetsLock(lockPath, LockOptions{
		Action:     "install",
		ProbePID:   func(pid int) bool { return pid == deadOrOther },
		Now:        func() time.Time { return time.UnixMilli(1700000001000) },
		MaxRetries: 2,
		RetryDelay: time.Millisecond,
	})
	if err == nil || !strings.Contains(err.Error(), "already in progress") {
		t.Fatalf("expected active lock error, got %v", err)
	}

	h, err := AcquireTargetsLock(lockPath, LockOptions{
		Action:     "install",
		ProbePID:   func(int) bool { return false },
		MaxRetries: 2,
		RetryDelay: time.Millisecond,
	})
	if err != nil {
		t.Fatalf("expected stale lock reclaim to succeed, got %v", err)
	}
	h.Release()
	if _, err := os.Stat(string(lockPath)); !os.IsNotExist(err) {
		t.Fatalf("expected lock file removed after Release()")
	}
}

func TestMainJSONOutput(t *testing.T) {
	env, srcBin := testEnvAndSourceBin(t)
	var out, errBuf bytes.Buffer
	io := proc.Stdio{In: strings.NewReader(""), Out: &out, Err: &errBuf}
	code := Main(io, env, Options{
		Action:       ActionInstall,
		Targets:      []TargetName{TargetAgy},
		JSON:         true,
		SourceBinary: srcBin,
	})
	if code != 0 {
		t.Fatalf("Main install failed with code %d stderr=%s", code, errBuf.String())
	}
	var res Result
	if err := json.Unmarshal(out.Bytes(), &res); err != nil {
		t.Fatalf("unmarshal Main JSON output: %v\n%s", err, out.String())
	}
	if !res.OK || res.Action != ActionInstall {
		t.Fatalf("unexpected Main result: %+v", res)
	}
}

func TestOptInBinShimInstallAndUninstall(t *testing.T) {
	ctx := context.Background()
	env, srcBin := testEnvAndSourceBin(t)
	defaultShimDir := filepath.Join(env.HomeDir, ".local", "bin")

	// 1. Strictly opt-in: without --bin-shim, ~/.local/bin must NOT be created or touched.
	if _, err := Install(ctx, env, Options{Targets: []TargetName{TargetAgy}, SourceBinary: srcBin}); err != nil {
		t.Fatalf("Install without BinShim: %v", err)
	}
	if _, err := os.Stat(defaultShimDir); !os.IsNotExist(err) {
		t.Fatalf("expected %s to remain untouched when BinShim is false", defaultShimDir)
	}

	// 2. With BinShim: true (default ~/.local/bin), creates shims with marker.
	res, err := Install(ctx, env, Options{Targets: []TargetName{TargetAgy}, BinShim: true, SourceBinary: srcBin})
	if err != nil {
		t.Fatalf("Install with BinShim: %v", err)
	}
	if !res.OK || res.Changed == 0 {
		t.Fatalf("unexpected Install result: %+v", res)
	}
	for _, name := range shimFileNamesForOS() {
		p := filepath.Join(defaultShimDir, name)
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("expected shim %s to exist: %v", p, err)
		}
		if !strings.Contains(string(raw), binShimMarker) {
			t.Fatalf("shim %s missing marker %q: %s", p, binShimMarker, string(raw))
		}
	}

	// 3. Uninstall with BinShim: true removes only marker-bearing shims.
	if _, err := Uninstall(ctx, env, Options{Targets: []TargetName{TargetAgy}, BinShim: true}); err != nil {
		t.Fatalf("Uninstall with BinShim: %v", err)
	}
	for _, name := range shimFileNamesForOS() {
		p := filepath.Join(defaultShimDir, name)
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("expected shim %s to be removed on Uninstall --bin-shim", p)
		}
	}

	// 4. Custom --bin-shim-dir: refuse to overwrite non-agy-dart file, and uninstall must NOT remove foreign file.
	customDir := filepath.Join(t.TempDir(), "custom-bin")
	if err := os.MkdirAll(customDir, 0o755); err != nil {
		t.Fatal(err)
	}
	foreignPath := filepath.Join(customDir, shimFileNamesForOS()[0])
	foreignContent := "#!/bin/sh\necho keep-me\n"
	if err := os.WriteFile(foreignPath, []byte(foreignContent), 0o755); err != nil {
		t.Fatal(err)
	}
	_, err = Install(ctx, env, Options{
		Targets:      []TargetName{TargetAgy},
		BinShim:      true,
		BinShimDir:   customDir,
		SourceBinary: srcBin,
	})
	if err == nil || !strings.Contains(err.Error(), "refusing to overwrite") {
		t.Fatalf("expected refusal to overwrite foreign file, got %v", err)
	}
	gotForeign, _ := os.ReadFile(foreignPath)
	if string(gotForeign) != foreignContent {
		t.Fatalf("foreign file was modified: %q", string(gotForeign))
	}

	if _, err := Uninstall(ctx, env, Options{
		Targets:    []TargetName{TargetAgy},
		BinShim:    true,
		BinShimDir: customDir,
	}); err != nil {
		t.Fatalf("Uninstall --bin-shim with foreign file: %v", err)
	}
	gotForeign, err = os.ReadFile(foreignPath)
	if err != nil || string(gotForeign) != foreignContent {
		t.Fatalf("uninstall must NEVER remove non-agy-dart file: err=%v content=%q", err, string(gotForeign))
	}
}

func TestDoctorFilterDiagnosticsGlobalProjectDedupAndSanitize(t *testing.T) {
	env, srcBin := testEnvAndSourceBin(t)
	ctx := context.Background()
	if _, err := Install(ctx, env, Options{Targets: []TargetName{TargetAgy}, SourceBinary: srcBin}); err != nil {
		t.Fatalf("Install: %v", err)
	}

	projDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(projDir, ".agy-dart"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(env.HomeDir, ".agy-dart"), 0o755); err != nil {
		t.Fatal(err)
	}

	// Project filters with 7 rejected rules (tests 5-item cap + sanitization).
	projFilters := `{
  "rules": [
    {"id": "good-proj", "match": "^projtool\\b"},
    {"id": "bad1", "match": "[unclosed"},
    {"id": "bad2", "match": "[unclosed"},
    {"id": "bad3", "match": "[unclosed"},
    {"id": "bad4", "match": "[unclosed"},
    {"id": "bad5", "match": "[unclosed"},
    {"id": "bad6", "match": "[unclosed"},
    {"id": "bad7", "match": "[unclosed"}
  ]
}`
	if err := os.WriteFile(filepath.Join(projDir, ".agy-dart", "filters.json"), []byte(projFilters), 0o644); err != nil {
		t.Fatal(err)
	}
	globalFilters := `{"rules":[{"id":"good-global","match":"^gtool\\b"}]}`
	if err := os.WriteFile(filepath.Join(env.HomeDir, ".agy-dart", "filters.json"), []byte(globalFilters), 0o644); err != nil {
		t.Fatal(err)
	}

	envProj := env
	envProj.CwdDir = projDir
	rep, err := Doctor(ctx, envProj, Options{Targets: []TargetName{TargetAgy}})
	if err != nil {
		t.Fatalf("Doctor: %v", err)
	}
	if rep.ProjectFilters == nil || !rep.ProjectFilters.Exists || rep.ProjectFilters.LoadedCount != 1 || rep.ProjectFilters.RejectedCount != 7 {
		t.Fatalf("unexpected ProjectFilters: %+v", rep.ProjectFilters)
	}
	if rep.GlobalFilters == nil || !rep.GlobalFilters.Exists || rep.GlobalFilters.LoadedCount != 1 {
		t.Fatalf("unexpected GlobalFilters: %+v", rep.GlobalFilters)
	}

	// CLI Main text output prints both sections and caps rejected at 5 with "+2 more".
	var out, errBuf bytes.Buffer
	code := Main(proc.Stdio{Out: &out, Err: &errBuf}, envProj, Options{Action: ActionDoctor, Targets: []TargetName{TargetAgy}, SourceBinary: srcBin})
	if code != 0 {
		t.Fatalf("Main doctor exit=%d stdout=%s stderr=%s", code, out.String(), errBuf.String())
	}
	txt := out.String()
	if !strings.Contains(txt, "Project filters : 1 loaded, 7 rejected") {
		t.Fatalf("missing Project filters summary:\n%s", txt)
	}
	if !strings.Contains(txt, "(+2 more rejected; pass --json for full list)") {
		t.Fatalf("expected 5-item cap notice:\n%s", txt)
	}
	if !strings.Contains(txt, "Global filters  : 1 loaded, 0 rejected") {
		t.Fatalf("missing Global filters summary:\n%s", txt)
	}

	// When cwd == HOME, Global filters section is deduped in text output.
	out.Reset()
	errBuf.Reset()
	envHome := env
	envHome.CwdDir = env.HomeDir
	code = Main(proc.Stdio{Out: &out, Err: &errBuf}, envHome, Options{Action: ActionDoctor, Targets: []TargetName{TargetAgy}, SourceBinary: srcBin})
	if code != 0 {
		t.Fatalf("Main doctor at home exit=%d stdout=%s stderr=%s", code, out.String(), errBuf.String())
	}
	if strings.Contains(out.String(), "Global filters") {
		t.Fatalf("expected Global filters section deduped when cwd == HOME:\n%s", out.String())
	}
}

func TestApplySavesJournalOnlyForSucceededMutations(t *testing.T) {
	dir := t.TempDir()
	okPath := pathutil.Abs(filepath.Join(dir, "ok.txt"))
	blocker := filepath.Join(dir, "not-a-dir")
	if err := os.WriteFile(blocker, []byte("file"), 0o600); err != nil {
		t.Fatal(err)
	}
	failPath := pathutil.Abs(filepath.Join(blocker, "child.txt"))
	laterPath := pathutil.Abs(filepath.Join(dir, "later.txt"))
	jPath := pathutil.Abs(filepath.Join(dir, "journal.json"))

	changes := []Change{
		{Path: okPath, Kind: ChangeCreate, After: []byte("ok"), Mode: 0o600, OwnedNew: true},
		{Path: failPath, Kind: ChangeCreate, After: []byte("fail"), Mode: 0o600, OwnedNew: true},
		{Path: laterPath, Kind: ChangeCreate, After: []byte("later"), Mode: 0o600, OwnedNew: true},
	}

	j := NewJournal()
	if err := Apply(context.Background(), changes, j, jPath); err == nil {
		t.Fatalf("expected mid-apply error when parent path is a regular file")
	}

	loaded, err := LoadJournal(jPath)
	if err != nil {
		t.Fatalf("LoadJournal after partial apply: %v", err)
	}
	if _, hasOK := loaded.Files[normFileKey(okPath)]; !hasOK {
		t.Fatalf("expected succeeded file recorded in journal: %+v", loaded.Files)
	}
	if _, hasFail := loaded.Files[normFileKey(failPath)]; hasFail {
		t.Fatalf("failed file must not be recorded in journal: %+v", loaded.Files)
	}
	if _, hasLater := loaded.Files[normFileKey(laterPath)]; hasLater {
		t.Fatalf("unapplied later file must not be recorded in journal: %+v", loaded.Files)
	}
	if _, err := os.Stat(string(laterPath)); !os.IsNotExist(err) {
		t.Fatalf("later file must not have been written after failure")
	}

	// Verify ChangeDelete is retained in journal if removal fails.
	dirPath := pathutil.Abs(filepath.Join(dir, "nonempty-dir"))
	if err := os.MkdirAll(filepath.Join(string(dirPath), "inside"), 0o755); err != nil {
		t.Fatal(err)
	}
	delJ := NewJournal()
	delJ.Files[normFileKey(dirPath)] = JournalEntry{Path: string(dirPath), Kind: "create", OwnedNew: true}
	delJPath := pathutil.Abs(filepath.Join(dir, "del-journal.json"))
	if err := Apply(context.Background(), []Change{{Path: dirPath, Kind: ChangeDelete}}, delJ, delJPath); err == nil {
		t.Fatalf("expected error deleting non-empty directory")
	}
	if _, stillTracked := delJ.Files[normFileKey(dirPath)]; !stillTracked {
		t.Fatalf("failed delete must stay tracked in journal")
	}
}

func TestDSHDesiredCheckedSurfacesInvalidProfile(t *testing.T) {
	home := pathutil.Abs(t.TempDir())
	l := Layout{Home: home, Runtime: pathutil.Abs(filepath.Join(string(home), ".agy-dart"))}
	if _, err := (dshTarget{}).desiredChecked(l, Options{Profile: "../escape"}); err == nil {
		t.Fatalf("expected invalid DSH profile error from desiredChecked")
	}
}

func TestProjectJournalIsolationAndContainment(t *testing.T) {
	ctx := context.Background()
	env, srcBin := testEnvAndSourceBin(t)

	// 1. Global install stays intact when uninstalling --project in a fresh project.
	globalRes, err := Install(ctx, env, Options{Targets: []TargetName{TargetAgy}, SourceBinary: srcBin})
	if err != nil {
		t.Fatalf("global Install: %v", err)
	}
	freshProj := pathutil.Abs(t.TempDir())
	if _, err := Uninstall(ctx, env, Options{Targets: []TargetName{TargetAgy}, Project: freshProj}); err != nil {
		t.Fatalf("Uninstall fresh --project: %v", err)
	}
	for _, rel := range []string{"hooks.json", "mcp_config.json", filepath.Join("bin", binaryFileName())} {
		if _, err := os.Stat(filepath.Join(globalRes.PluginRoot, rel)); err != nil {
			t.Fatalf("global file %s must remain after uninstalling unrelated --project: %v", rel, err)
		}
	}
	if _, err := os.Stat(filepath.Join(env.HomeDir, ".agy-dart", "agy-install.json")); err != nil {
		t.Fatalf("global journal must remain after uninstalling unrelated --project: %v", err)
	}

	// 2. Installing --project in A then B must keep A intact; uninstalling B must keep A intact and leave no stray files in B.
	projA := pathutil.Abs(t.TempDir())
	projB := pathutil.Abs(t.TempDir())
	resA, err := Install(ctx, env, Options{Targets: []TargetName{TargetAgy}, Project: projA, SourceBinary: srcBin})
	if err != nil {
		t.Fatalf("Install project A: %v", err)
	}
	resB, err := Install(ctx, env, Options{Targets: []TargetName{TargetAgy}, Project: projB, SourceBinary: srcBin})
	if err != nil {
		t.Fatalf("Install project B: %v", err)
	}
	for _, rel := range []string{"hooks.json", "mcp_config.json", filepath.Join("sidecars", "dashboard", "sidecar.json"), filepath.Join("bin", binaryFileName())} {
		if _, err := os.Stat(filepath.Join(resA.PluginRoot, rel)); err != nil {
			t.Fatalf("project A file %s deleted by project B install: %v", rel, err)
		}
		if _, err := os.Stat(filepath.Join(resB.PluginRoot, rel)); err != nil {
			t.Fatalf("project B file %s missing after install: %v", rel, err)
		}
	}
	if _, err := Uninstall(ctx, env, Options{Targets: []TargetName{TargetAgy}, Project: projB}); err != nil {
		t.Fatalf("Uninstall project B: %v", err)
	}
	for _, rel := range []string{"hooks.json", "mcp_config.json", filepath.Join("bin", binaryFileName())} {
		if _, err := os.Stat(filepath.Join(resA.PluginRoot, rel)); err != nil {
			t.Fatalf("project A file %s deleted by project B uninstall: %v", rel, err)
		}
		if _, err := os.Stat(filepath.Join(globalRes.PluginRoot, rel)); err != nil {
			t.Fatalf("global file %s deleted by project B uninstall: %v", rel, err)
		}
	}
	if _, err := os.Stat(filepath.Join(resB.PluginRoot, "hooks.json")); !os.IsNotExist(err) {
		t.Fatalf("project B hooks.json must be removed after uninstall")
	}
	if _, err := os.Stat(resB.PluginRoot); !os.IsNotExist(err) {
		t.Fatalf("project B plugin root %s should be removed when empty after uninstall, err=%v", resB.PluginRoot, err)
	}

	// 3. Stale journal entry outside project root must never be deleted by Install or Uninstall.
	outsideFile := filepath.Join(t.TempDir(), "keep-outside.txt")
	if err := os.WriteFile(outsideFile, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	layoutA, err := ResolveLayout(env, Options{Project: projA})
	if err != nil {
		t.Fatal(err)
	}
	jPathA := journalPathFor(layoutA, TargetAgy)
	jA, err := LoadJournal(jPathA)
	if err != nil {
		t.Fatal(err)
	}
	jA.Files[normFileKey(pathutil.Abs(outsideFile))] = JournalEntry{
		Path:     outsideFile,
		Kind:     "create",
		OwnedNew: true,
	}
	if err := SaveJournal(jPathA, jA); err != nil {
		t.Fatal(err)
	}
	if _, err := Install(ctx, env, Options{Targets: []TargetName{TargetAgy}, Project: projA, SourceBinary: srcBin}); err != nil {
		t.Fatalf("re-Install project A with poisoned journal: %v", err)
	}
	if got, err := os.ReadFile(outsideFile); err != nil || string(got) != "keep" {
		t.Fatalf("outside file must not be deleted by stale cleanup on Install: err=%v got=%q", err, got)
	}
	if _, err := Uninstall(ctx, env, Options{Targets: []TargetName{TargetAgy}, Project: projA}); err != nil {
		t.Fatalf("Uninstall project A with poisoned journal: %v", err)
	}
	if got, err := os.ReadFile(outsideFile); err != nil || string(got) != "keep" {
		t.Fatalf("outside file must not be deleted by Uninstall: err=%v got=%q", err, got)
	}

	// 4. Shared runtime binary is preserved if a project journal still references it.
	if _, err := Install(ctx, env, Options{Targets: []TargetName{TargetClaude}, SourceBinary: srcBin}); err != nil {
		t.Fatalf("Install claude: %v", err)
	}
	layoutC, err := ResolveLayout(env, Options{})
	if err != nil {
		t.Fatal(err)
	}
	projRef := pathutil.Abs(t.TempDir())
	layoutRef, err := ResolveLayout(env, Options{Project: projRef})
	if err != nil {
		t.Fatal(err)
	}
	jRef := NewJournal()
	jRef.Files[normFileKey(layoutC.Bin)] = JournalEntry{
		Path:     string(layoutC.Bin),
		Kind:     "create",
		OwnedNew: true,
	}
	if err := SaveJournal(journalPathFor(layoutRef, TargetAgy), jRef); err != nil {
		t.Fatal(err)
	}
	if _, err := Uninstall(ctx, env, Options{Targets: []TargetName{TargetClaude}}); err != nil {
		t.Fatalf("Uninstall claude: %v", err)
	}
	if _, err := os.Stat(string(layoutC.Bin)); err != nil {
		t.Fatalf("shared runtime binary must remain while project journal references it: %v", err)
	}
}

func TestUpgradeOverV12217CleanUninstall(t *testing.T) {
	ctx := context.Background()
	env, srcBin := testEnvAndSourceBin(t)
	layout, err := ResolveLayout(env, Options{})
	if err != nil {
		t.Fatal(err)
	}

	// Seed v1.22.17-style Node plugin files + user .local.md rule before Go install.
	seedFiles := map[string]string{
		"hooks.json":      `{"agy-dart-lifecycle":{"PreToolUse":[{"matcher":"run_command|read_file|view_file","hooks":[{"type":"command","command":"node hook.mjs","timeout":10}]}]}}` + "\n",
		"mcp_config.json": `{"mcpServers":{"fast":{"command":"node","args":["${PLUGIN_ROOT}/fast/mcp-server.mjs"]},"context":{"command":"node","args":["${PLUGIN_ROOT}/context/server.js"],"timeoutSeconds":310}}}` + "\n",
		filepath.Join("sidecars", "dashboard", "sidecar.json"):         `{"command":"node","args":["server.mjs"],"restart_policy":"always"}` + "\n",
		filepath.Join("sidecars", "dashboard", "popout-island-mac.js"): string(agydart.PopoutIslandMacScript()),
		"plugin.json":                                   `{"name":"agy-dart","version":"1.22.17"}` + "\n",
		filepath.Join("rules", "AGENTS.md"):             "# v1.22.17 rule\n",
		filepath.Join("rules", "AGENTS.local.md"):       "# user local rule\n",
		filepath.Join("skills", "agy-dart", "SKILL.md"): "# v1.22.17 skill\n",
	}
	for rel, content := range seedFiles {
		dst := filepath.Join(string(layout.PluginRoot), rel)
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dst, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := Install(ctx, env, Options{Targets: []TargetName{TargetAgy}, SourceBinary: srcBin}); err != nil {
		t.Fatalf("Go Install over v1.22.17: %v", err)
	}
	hooksAfterInstall, err := os.ReadFile(filepath.Join(string(layout.PluginRoot), "hooks.json"))
	if err != nil || !strings.Contains(string(hooksAfterInstall), "hook pre-tool-use") {
		t.Fatalf("expected Go hooks.json active after install, err=%v raw=%s", err, hooksAfterInstall)
	}
	mcpAfterInstall, err := os.ReadFile(filepath.Join(string(layout.PluginRoot), "mcp_config.json"))
	if err != nil {
		t.Fatalf("read mcp_config.json after install: %v", err)
	}
	var mcpDoc struct {
		MCPServers map[string]struct {
			Command string `json:"command"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(mcpAfterInstall, &mcpDoc); err != nil {
		t.Fatalf("unmarshal mcp_config.json: %v\n%s", err, mcpAfterInstall)
	}
	if normFileKey(pathutil.Abs(mcpDoc.MCPServers["fast"].Command)) != normFileKey(layout.PluginBin) ||
		normFileKey(pathutil.Abs(mcpDoc.MCPServers["context"].Command)) != normFileKey(layout.PluginBin) {
		t.Fatalf("expected Go mcp_config.json pointing to %s, got %+v", layout.PluginBin, mcpDoc.MCPServers)
	}
	sidecarAfterInstall, err := os.ReadFile(filepath.Join(string(layout.PluginRoot), "sidecars", "dashboard", "sidecar.json"))
	if err != nil || !strings.Contains(string(sidecarAfterInstall), `"sidecar"`) {
		t.Fatalf("expected Go sidecar.json active after install, err=%v raw=%s", err, sidecarAfterInstall)
	}

	if _, err := Uninstall(ctx, env, Options{Targets: []TargetName{TargetAgy}}); err != nil {
		t.Fatalf("Go Uninstall after upgrade: %v", err)
	}
	for _, rel := range []string{
		filepath.Join("bin", binaryFileName()),
		"hooks.json",
		"mcp_config.json",
		filepath.Join("sidecars", "dashboard", "sidecar.json"),
		filepath.Join("sidecars", "dashboard", "popout-island-mac.js"),
		"plugin.json",
		filepath.Join("rules", "AGENTS.md"),
		filepath.Join("skills", "agy-dart", "SKILL.md"),
	} {
		p := filepath.Join(string(layout.PluginRoot), rel)
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("expected %s removed after uninstall over v1.22.17, err=%v", p, err)
		}
	}
	localRulePath := filepath.Join(string(layout.PluginRoot), "rules", "AGENTS.local.md")
	if got, err := os.ReadFile(localRulePath); err != nil || string(got) != "# user local rule\n" {
		t.Fatalf("expected AGENTS.local.md preserved without --purge, err=%v got=%q", err, got)
	}
	if err := filepath.WalkDir(string(layout.PluginRoot), func(path string, d os.DirEntry, werr error) error {
		if werr != nil || d.IsDir() {
			return werr
		}
		raw, rerr := os.ReadFile(path)
		if rerr != nil {
			return rerr
		}
		if strings.Contains(string(raw), binaryFileName()) || strings.Contains(string(raw), filepath.Base(string(layout.PluginRoot))) {
			t.Fatalf("dangling reference left in %s after uninstall: %s", path, raw)
		}
		return nil
	}); err != nil {
		t.Fatalf("walk plugin root after uninstall: %v", err)
	}

	// Re-install and uninstall with --purge should also remove AGENTS.local.md.
	if _, err := Install(ctx, env, Options{Targets: []TargetName{TargetAgy}, SourceBinary: srcBin}); err != nil {
		t.Fatalf("re-Install: %v", err)
	}
	if _, err := Uninstall(ctx, env, Options{Targets: []TargetName{TargetAgy}, Purge: true}); err != nil {
		t.Fatalf("Uninstall --purge: %v", err)
	}
	if _, err := os.Stat(localRulePath); !os.IsNotExist(err) {
		t.Fatalf("expected AGENTS.local.md removed with --purge, err=%v", err)
	}
}

func TestModePreservedInStatusAndAcrossToolLoadingSwitch(t *testing.T) {
	env, srcBin := testEnvAndSourceBin(t)

	runJSON := func(opts Options) string {
		t.Helper()
		opts.JSON = true
		opts.SourceBinary = srcBin
		var out, errBuf bytes.Buffer
		code := Main(proc.Stdio{In: strings.NewReader(""), Out: &out, Err: &errBuf}, env, opts)
		if code != 0 {
			t.Fatalf("Main(%s) exit=%d stderr=%s", opts.Action, code, errBuf.String())
		}
		return out.String()
	}

	runJSON(Options{Action: ActionInstall, Targets: []TargetName{TargetAgy}, Mode: ModeStrict8k})

	var stBefore StatusReport
	if err := json.Unmarshal([]byte(runJSON(Options{Action: ActionStatus, Targets: []TargetName{TargetAgy}})), &stBefore); err != nil {
		t.Fatalf("unmarshal status before: %v", err)
	}
	if stBefore.Mode != ModeStrict8k {
		t.Fatalf("expected status mode %q before tool-loading switch, got %q", ModeStrict8k, stBefore.Mode)
	}

	var docBefore DoctorReport
	if err := json.Unmarshal([]byte(runJSON(Options{Action: ActionDoctor, Targets: []TargetName{TargetAgy}})), &docBefore); err != nil {
		t.Fatalf("unmarshal doctor before: %v", err)
	}
	if docBefore.CutoffBytes != 8192 || docBefore.Mode != ModeStrict8k {
		t.Fatalf("expected doctor cutoff 8192 / strict-8k before switch, got %+v", docBefore)
	}

	var tlRes Result
	if err := json.Unmarshal([]byte(runJSON(Options{Action: ActionToolLoading, ToolLoading: ToolLoadingLazy})), &tlRes); err != nil {
		t.Fatalf("unmarshal tool-loading result: %v", err)
	}
	if tlRes.ToolLoading != ToolLoadingLazy || tlRes.Mode != ModeStrict8k {
		t.Fatalf("expected tool-loading lazy / strict-8k, got %+v", tlRes)
	}

	var stAfter StatusReport
	if err := json.Unmarshal([]byte(runJSON(Options{Action: ActionStatus, Targets: []TargetName{TargetAgy}})), &stAfter); err != nil {
		t.Fatalf("unmarshal status after: %v", err)
	}
	if stAfter.ToolLoading != ToolLoadingLazy || stAfter.Mode != ModeStrict8k {
		t.Fatalf("expected status toolLoading=lazy mode=strict-8k after switch, got %+v", stAfter)
	}

	var docAfter DoctorReport
	if err := json.Unmarshal([]byte(runJSON(Options{Action: ActionDoctor, Targets: []TargetName{TargetAgy}})), &docAfter); err != nil {
		t.Fatalf("unmarshal doctor after: %v", err)
	}
	if docAfter.CutoffBytes != 8192 || docAfter.Mode != ModeStrict8k || docAfter.ToolLoading != ToolLoadingLazy {
		t.Fatalf("expected doctor cutoff 8192 / strict-8k / lazy after switch, got %+v", docAfter)
	}

	db, err := store.Open(pathutil.Abs(env.Vars["AGY_DART_DB_PATH"]), store.MustExist, store.ServerProfile)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	cutoff, ok, err := store.GetMeta(db.Q, store.KeyCutoffGlobal())
	_ = db.Close()
	if err != nil || !ok || cutoff != 8192 {
		t.Fatalf("expected DB cutoff preserved at 8192, got %d (ok=%v err=%v)", cutoff, ok, err)
	}
}
