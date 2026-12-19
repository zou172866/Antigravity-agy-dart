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
		filepath.Join("bin", binaryFileName()),
		filepath.Join("sidecars", "dashboard", "sidecar.json"),
		filepath.Join("sidecars", "dashboard", "popout-island-win.ps1"),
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
