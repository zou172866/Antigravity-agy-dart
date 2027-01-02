package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"agy-dart/internal/cli"
	"agy-dart/internal/config"
	"agy-dart/internal/installer"
	"agy-dart/internal/mcp"
	"agy-dart/internal/proc"
)

var readonlyToolSet = map[string]bool{
	"batch_search": true,
	"read_slices":  true,
	"ctx_search":   true,
	"ctx_doctor":   true,
	"ctx_stats":    true,
}

var minimalToolSet = map[string]bool{
	"batch_search": true,
	"read_slices":  true,
	"ctx_search":   true,
	"ctx_resume":   true,
}

func serverAllToolNames(server string) []string {
	switch server {
	case "fast":
		return append([]string(nil), installer.FastMCPToolNames...)
	case "context":
		return append([]string(nil), installer.ContextMCPToolNames...)
	case "unified":
		out := make([]string, 0, len(installer.FastMCPToolNames)+len(installer.ContextMCPToolNames))
		out = append(out, installer.FastMCPToolNames...)
		out = append(out, installer.ContextMCPToolNames...)
		return out
	default:
		return nil
	}
}

func resolveAllowedToolNames(server, profile, toolsRaw string, toolsSet bool, env config.Env, allowEnvFallback bool) ([]string, []string, error) {
	allNames := serverAllToolNames(server)
	if len(allNames) == 0 {
		return nil, nil, fmt.Errorf("unknown mcp server %q", server)
	}
	known := make(map[string]bool, len(allNames))
	for _, n := range allNames {
		known[n] = true
	}

	prof := strings.ToLower(strings.TrimSpace(profile))
	if prof == "" {
		prof = "full"
	}
	var profSet map[string]bool
	switch prof {
	case "full":
		profSet = known
	case "readonly":
		profSet = readonlyToolSet
	case "minimal":
		profSet = minimalToolSet
	default:
		return nil, nil, fmt.Errorf("invalid --profile %q (want full|readonly|minimal)", profile)
	}

	raw := toolsRaw
	hasExplicitTools := toolsSet
	if !hasExplicitTools && allowEnvFallback && env != nil {
		if envVal, ok := env.Lookup("AGY_DART_TOOLS"); ok && strings.TrimSpace(envVal) != "" {
			raw = envVal
			hasExplicitTools = true
		}
	}

	if hasExplicitTools {
		parts := strings.Split(raw, ",")
		selected := make([]string, 0, len(parts))
		seen := make(map[string]bool, len(parts))
		for _, p := range parts {
			name := strings.TrimSpace(p)
			if name == "" {
				continue
			}
			if !known[name] {
				return nil, nil, fmt.Errorf("unknown tool %q for server %q (valid: %s)", name, server, strings.Join(allNames, ", "))
			}
			if !profSet[name] {
				return nil, nil, fmt.Errorf("tool %q is disallowed by --profile %s", name, prof)
			}
			if !seen[name] {
				seen[name] = true
				selected = append(selected, name)
			}
		}
		if len(selected) == 0 {
			return nil, nil, fmt.Errorf("tool filter resolved to an empty tool set")
		}
		return selected, selected, nil
	}

	selected := make([]string, 0, len(allNames))
	for _, n := range allNames {
		if profSet[n] {
			selected = append(selected, n)
		}
	}
	if len(selected) == 0 {
		return nil, nil, fmt.Errorf("profile %q resolved to an empty tool set for server %q", prof, server)
	}
	return selected, nil, nil
}

func filterMCPTools(tools []mcp.Tool, allowedNames []string) []mcp.Tool {
	allow := make(map[string]bool, len(allowedNames))
	for _, n := range allowedNames {
		allow[n] = true
	}
	out := make([]mcp.Tool, 0, len(allowedNames))
	for _, t := range tools {
		if allow[t.Name] {
			out = append(out, t)
		}
	}
	return out
}

func resolveSchemaCompat(cmd cli.Command, env config.Env, allowEnvFallback bool) (mcp.SchemaCompat, string, error) {
	raw := cmd.SchemaCompat
	if !cmd.SchemaCompatSet {
		if allowEnvFallback && env != nil {
			if envVal, ok := env.Lookup("AGY_DART_SCHEMA_COMPAT"); ok && strings.TrimSpace(envVal) != "" {
				raw = strings.ToLower(strings.TrimSpace(envVal))
			}
		}
	}
	switch raw {
	case "", "standard":
		return mcp.SchemaCompatStandard, "standard", nil
	case "minimal":
		return mcp.SchemaCompatMinimal, "minimal", nil
	default:
		return mcp.SchemaCompatStandard, "", fmt.Errorf("invalid schema-compat %q (want standard|minimal)", raw)
	}
}

func resolveExecutablePath() string {
	if exe, err := os.Executable(); err == nil && strings.TrimSpace(exe) != "" {
		return filepath.Clean(exe)
	}
	if len(os.Args) > 0 && strings.TrimSpace(os.Args[0]) != "" {
		return filepath.Clean(os.Args[0])
	}
	return "agy-dart"
}

func resolveMCPCommandPath(direct bool) string {
	exe := resolveExecutablePath()
	if direct {
		return exe
	}
	shimName := "agy-dart-shim"
	if runtime.GOOS == "windows" {
		shimName = "agy-dart-shim.exe"
	}
	cand := filepath.Join(filepath.Dir(exe), shimName)
	if st, err := os.Stat(cand); err == nil && !st.IsDir() {
		return cand
	}
	return exe
}

func runMCPConfig(cmd cli.Command, stdio proc.Stdio, env config.Env) int {
	allowedNames, explicitTools, err := resolveAllowedToolNames(
		cmd.MCPConfigServer,
		cmd.Profile,
		cmd.ToolsRaw,
		cmd.ToolsSet,
		env,
		false,
	)
	if err != nil {
		_, _ = fmt.Fprintf(stdio.Err, "agy-dart mcp-config: %v\n", err)
		return 2
	}

	_, compatStr, err := resolveSchemaCompat(cmd, env, false)
	if err != nil {
		_, _ = fmt.Fprintf(stdio.Err, "agy-dart mcp-config: %v\n", err)
		return 2
	}

	exe := resolveMCPCommandPath(cmd.Direct)
	args := []string{"mcp", cmd.MCPConfigServer}
	if cmd.Profile != "" && cmd.Profile != "full" {
		args = append(args, "--profile", cmd.Profile)
	}
	if len(explicitTools) > 0 {
		args = append(args, "--tools", strings.Join(explicitTools, ","))
	}
	if compatStr != "standard" {
		args = append(args, "--schema-compat", compatStr)
	}
	defaultSchemaProfile := "compact"
	if cmd.MCPConfigServer == "unified" {
		defaultSchemaProfile = "full"
	}
	if cmd.SchemaProfileSet && cmd.SchemaProfile != "" && cmd.SchemaProfile != defaultSchemaProfile {
		args = append(args, "--schema-profile", cmd.SchemaProfile)
	} else if !cmd.SchemaProfileSet && cmd.Host == "agy" && cmd.MCPConfigServer == "unified" {
		args = append(args, "--schema-profile", "compact")
	}

	if !cmd.RulesOnly {
		doc := buildMCPConfigSnippet(cmd.Host, cmd.MCPConfigServer, exe, args)
		raw, err := json.MarshalIndent(doc, "", "  ")
		if err != nil {
			_, _ = fmt.Fprintf(stdio.Err, "agy-dart mcp-config: %v\n", err)
			return 1
		}
		_, _ = fmt.Fprintln(stdio.Out, string(raw))
	}

	if cmd.Rules || cmd.RulesOnly {
		if !cmd.RulesOnly {
			_, _ = fmt.Fprintln(stdio.Out)
		}
		_, _ = fmt.Fprint(stdio.Out, renderCompactAgentRules(allowedNames, exe))
	}
	return 0
}

func buildMCPConfigSnippet(host, server, exe string, args []string) map[string]any {
	entry := map[string]any{
		"command": exe,
		"args":    args,
	}
	if host == "agy" && (server == "context" || server == "unified") {
		entry["timeoutSeconds"] = 310
	}

	group, key := "mcpServers", "agy-dart"
	if host == "codex" {
		group, key = "mcp_servers", "agy_dart"
	}
	if server == "fast" || server == "context" {
		if host == "agy" {
			key = server
		} else {
			key += "_" + server
		}
	}
	return map[string]any{group: map[string]any{key: entry}}
}

func renderCompactAgentRules(allowedNames []string, exe string) string {
	has := make(map[string]bool, len(allowedNames))
	for _, n := range allowedNames {
		has[n] = true
	}
	var lines []string
	lines = append(lines, "## agy-dart Tool Routing (<=8.8 KB UTF-8 replies)")
	if has["batch_search"] {
		lines = append(lines, "- Search workspace/git in batches with `batch_search`.")
	}
	if has["read_slices"] {
		lines = append(lines, "- Outline large files and read targeted ranges with `read_slices`.")
	}
	if has["apply_edits"] {
		lines = append(lines, "- Group same-file hunks and optional verify into `apply_edits`.")
	}
	if has["run_checks"] {
		lines = append(lines, "- Run short build/test checks concurrently with `run_checks`.")
	}
	if has["ctx_execute"] {
		lines = append(lines, "- Filter >16 KB logs/JSON/CSV locally via `ctx_execute` (use scratch file + `args` for >5 lines).")
	}
	if has["ctx_index"] && has["ctx_search"] {
		lines = append(lines, "- Index long docs/URLs with `ctx_index` and query snippets via `ctx_search`.")
	} else if has["ctx_search"] {
		lines = append(lines, "- Query indexed snippets or JIT paths via `ctx_search`.")
	}
	if has["ctx_resume"] {
		lines = append(lines, "- Restore modified files, checks, and handles after `/compact` with `ctx_resume`.")
	}
	if has["ctx_doctor"] && has["ctx_stats"] {
		lines = append(lines, "- Inspect DB/config health and token savings with `ctx_doctor` / `ctx_stats`.")
	} else if has["ctx_doctor"] {
		lines = append(lines, "- Inspect DB/config health with `ctx_doctor`.")
	} else if has["ctx_stats"] {
		lines = append(lines, "- Inspect token savings with `ctx_stats`.")
	}
	lines = append(lines, fmt.Sprintf("- CLI fallback: `%s swarm-brief`", exe))
	return strings.Join(lines, "\n") + "\n"
}
