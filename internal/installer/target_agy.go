package installer

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	agydart "agy-dart"
	"agy-dart/internal/pathutil"
)

var (
	FastMCPToolNames = []string{
		"apply_edits",
		"batch_search",
		"read_slices",
		"run_checks",
	}
	ContextMCPToolNames = []string{
		"ctx_batch",
		"ctx_doctor",
		"ctx_execute",
		"ctx_index",
		"ctx_purge",
		"ctx_resume",
		"ctx_search",
		"ctx_stats",
	}
)

const (
	postToolUseCommon             = "edit_file|write_file|replace_file_content|multi_replace_file_content|write_to_file|.*apply_edits|.*run_checks|.*batch_search|.*read_slices|.*ctx_resume|.*ctx_execute|.*ctx_index|.*ctx_batch|.*ctx_search|call_mcp_tool"
	postToolUseMatcherWithRead    = "run_command|read_file|view_file|" + postToolUseCommon
	postToolUseMatcherWithoutRead = "run_command|" + postToolUseCommon
)

type agyTarget struct{}

func (agyTarget) Name() TargetName { return TargetAgy }

func (agyTarget) Detect(l Layout) bool {
	if _, err := os.Stat(string(l.PluginRoot)); err == nil {
		return true
	}
	if _, err := os.Stat(filepath.Join(string(l.Home), ".gemini")); err == nil {
		return true
	}
	return false
}

func (agyTarget) Precondition(_ Layout, _ Options, _ func(pathutil.Abs) ([]byte, error)) error {
	return nil
}

func quoteShellArg(v string) string {
	if runtime.GOOS == "windows" {
		return `"` + strings.ReplaceAll(v, `\`, `/`) + `"`
	}
	return `'` + strings.ReplaceAll(v, `'`, `'\''`) + `'`
}

func hookCommandString(binPath, event string) string {
	return quoteShellArg(binPath) + " hook " + event
}

func BuildAgyHooksJSON(binPath string, mode ReadMode) ([]byte, error) {
	readHook := mode != ModeNoReadHook
	preMatcher := "run_command|read_file|view_file"
	postMatcher := postToolUseMatcherWithRead
	if !readHook {
		preMatcher = "run_command"
		postMatcher = postToolUseMatcherWithoutRead
	}

	doc := map[string]any{
		"agy-dart-lifecycle": map[string]any{
			"SessionStart": []map[string]any{
				{
					"type":    "command",
					"command": hookCommandString(binPath, "session-start"),
					"timeout": 8,
				},
			},
			"PreToolUse": []map[string]any{
				{
					"matcher": preMatcher,
					"hooks": []map[string]any{
						{
							"type":    "command",
							"command": hookCommandString(binPath, "pre-tool-use"),
							"timeout": 10,
						},
					},
				},
			},
			"PostToolUse": []map[string]any{
				{
					"matcher": postMatcher,
					"hooks": []map[string]any{
						{
							"type":    "command",
							"command": hookCommandString(binPath, "post-tool-use"),
							"timeout": 5,
						},
					},
				},
			},
			"PreInvocation": []map[string]any{
				{
					"type":    "command",
					"command": hookCommandString(binPath, "pre-invocation"),
					"timeout": 5,
				},
			},
			"Stop": []map[string]any{
				{
					"type":    "command",
					"command": hookCommandString(binPath, "stop"),
					"timeout": 5,
				},
			},
		},
	}

	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(out, '\n'), nil
}

func buildEagerToolsMap(names []string) map[string]map[string]bool {
	m := make(map[string]map[string]bool, len(names))
	for _, n := range names {
		m[n] = map[string]bool{"eager": true}
	}
	return m
}

func BuildAgyMCPConfigJSON(binPath string, loading ToolLoading) ([]byte, error) {
	norm := NormalizeToolLoading(string(loading))
	if norm == "" {
		norm = ToolLoadingFastEager
	}

	fastEntry := map[string]any{
		"command": binPath,
		"args":    []string{"mcp", "fast"},
	}
	if norm == ToolLoadingFastEager || norm == ToolLoadingEager {
		fastEntry["tools"] = buildEagerToolsMap(FastMCPToolNames)
	}

	contextEntry := map[string]any{
		"command":        binPath,
		"args":           []string{"mcp", "context"},
		"timeoutSeconds": 310,
	}
	if norm == ToolLoadingEager {
		contextEntry["tools"] = buildEagerToolsMap(ContextMCPToolNames)
	}

	doc := map[string]any{
		"mcpServers": map[string]any{
			"fast":    fastEntry,
			"context": contextEntry,
		},
	}
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(out, '\n'), nil
}

func BuildAgyUnifiedMCPConfigJSON(binPath string, loading ToolLoading) ([]byte, error) {
	norm := NormalizeToolLoading(string(loading))
	if norm == "" {
		norm = ToolLoadingFastEager
	}

	entry := map[string]any{
		"command":        binPath,
		"args":           []string{"mcp", "unified", "--schema-profile", "compact"},
		"timeoutSeconds": 310,
	}
	switch norm {
	case ToolLoadingFastEager:
		entry["tools"] = buildEagerToolsMap(FastMCPToolNames)
	case ToolLoadingEager:
		all := make([]string, 0, len(FastMCPToolNames)+len(ContextMCPToolNames))
		all = append(all, FastMCPToolNames...)
		all = append(all, ContextMCPToolNames...)
		entry["tools"] = buildEagerToolsMap(all)
	}

	doc := map[string]any{
		"mcpServers": map[string]any{
			"agy-dart": entry,
		},
	}
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(out, '\n'), nil
}

func BuildAgySidecarJSON(binPath string) ([]byte, error) {
	doc := map[string]any{
		"command":        binPath,
		"args":           []string{"sidecar"},
		"restart_policy": "always",
		"display_name":   "agy-dart Context",
		"description":    "Live context window savings, token reduction telemetry, cutoff control, and SQLite FTS5 search inspector for agy-dart.",
		"has_web_ui":     true,
		"agent_permissions": map[string]any{
			"allows_user_interactions": true,
		},
		"ui_config": map[string]any{
			"display_name": "agy-dart Context",
			"views": []map[string]any{
				{
					"path":       "/",
					"entrypoint": "SIDECAR_UI_ENTRYPOINT_AUX_PANE",
					"title":      "agy-dart Context",
				},
			},
		},
	}
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(out, '\n'), nil
}

func (agyTarget) Desired(l Layout, o Options) []Artifact {
	pluginBin := l.PluginBin
	if pluginBin == "" {
		pluginBin = pathutil.Abs(filepath.Join(string(l.PluginRoot), "bin", binaryFileName()))
	}
	binStr := filepath.ToSlash(string(pluginBin))
	if runtime.GOOS == "windows" {
		binStr = string(pluginBin)
	}

	artifacts, mcpBinStr, _ := mcpBinaries(pluginBin, o)

	mode := o.Mode
	if mode == "" {
		mode = ModeHost45k
	}
	loading := o.ToolLoading
	if loading == "" {
		loading = ToolLoadingFastEager
	}

	hooksBytes, _ := BuildAgyHooksJSON(binStr, mode)
	var mcpBytes []byte
	if o.MCPTopology == "unified" {
		mcpBytes, _ = BuildAgyUnifiedMCPConfigJSON(mcpBinStr, loading)
	} else {
		mcpBytes, _ = BuildAgyMCPConfigJSON(mcpBinStr, loading)
	}
	sidecarBytes, _ := BuildAgySidecarJSON(binStr)

	artifacts = append(artifacts,
		File{
			Path:    pathutil.Abs(filepath.Join(string(l.PluginRoot), "hooks.json")),
			Content: hooksBytes,
			Mode:    0o644,
		},
		File{
			Path:    pathutil.Abs(filepath.Join(string(l.PluginRoot), "mcp_config.json")),
			Content: mcpBytes,
			Mode:    0o644,
		},
		File{
			Path:    pathutil.Abs(filepath.Join(string(l.PluginRoot), "sidecars", "dashboard", "sidecar.json")),
			Content: sidecarBytes,
			Mode:    0o644,
		},
		File{
			Path:    pathutil.Abs(filepath.Join(string(l.PluginRoot), "sidecars", "dashboard", "popout-island-mac.js")),
			Content: agydart.PopoutIslandMacScript(),
			Mode:    0o755,
		},
	)

	bundle := agydart.Bundle()
	for _, name := range []string{"plugin.json", "assets/logo.svg"} {
		data, err := fs.ReadFile(bundle, name)
		if err == nil {
			artifacts = append(artifacts, File{
				Path:    pathutil.Abs(filepath.Join(string(l.PluginRoot), name)),
				Content: data,
				Mode:    0o644,
			})
		}
	}

	artifacts = append(artifacts, Tree{
		Dst:       pathutil.Abs(filepath.Join(string(l.PluginRoot), "skills")),
		Src:       bundle,
		SrcPrefix: "skills",
	})
	artifacts = append(artifacts, Tree{
		Dst:           pathutil.Abs(filepath.Join(string(l.PluginRoot), "rules")),
		Src:           bundle,
		SrcPrefix:     "rules",
		PreserveGlobs: []string{"*.local.md"},
	})

	rulesDir := filepath.Join(string(l.PluginRoot), "rules")
	if entries, err := os.ReadDir(rulesDir); err == nil {
		for _, ent := range entries {
			if !ent.IsDir() && strings.HasSuffix(strings.ToLower(ent.Name()), ".local.md") {
				artifacts = append(artifacts, File{
					Path:             pathutil.Abs(filepath.Join(rulesDir, ent.Name())),
					PreserveIfExists: true,
				})
			}
		}
	}

	return artifacts
}
