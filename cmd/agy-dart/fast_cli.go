package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"agy-dart/internal/cli"
	"agy-dart/internal/config"
	"agy-dart/internal/fasttools"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/proc"
	"agy-dart/internal/security"
	"agy-dart/internal/utf8cap"
)

const maxCLIJSONPayloadBytes = 2 * 1024 * 1024

func runFastToolCLI(cmd cli.Command, stdio proc.Stdio, env config.Env) int {
	if env == nil {
		env = config.OSEnv()
	}
	toolEnv := config.WithSandboxTmp(env, cmd.SandboxTmp)

	envCwd := toolEnv.Cwd()
	if envCwd == "" {
		envCwd, _ = os.Getwd()
	}

	var payload map[string]any
	hasJSONInput := cmd.JSONRawSet || cmd.JSONB64Set || cmd.FromFileSet || cmd.Stdin
	if hasJSONInput {
		var rawBytes []byte
		var err error
		switch {
		case cmd.JSONRawSet:
			rawBytes = []byte(cmd.JSONRaw)
		case cmd.JSONB64Set:
			rawBytes, err = decodeBase64JSONBytes(cmd.JSONB64)
		case cmd.FromFileSet:
			rawBytes, err = readCLIJSONFile(cmd.FromFile, cmd.Cwd, envCwd, toolEnv.Home())
		case cmd.Stdin:
			rawBytes, err = readCLIStdin(stdio.In)
		}
		if err != nil {
			_, _ = fmt.Fprintf(stdio.Err, "agy-dart %s: %v\n", cmd.Role, err)
			return 2
		}
		payload, err = parseToolJSONPayload(rawBytes, cmd.Role)
		if err != nil {
			_, _ = fmt.Fprintf(stdio.Err, "agy-dart %s: %v\n", cmd.Role, err)
			return 2
		}
		if rawCwd, exists := payload["cwd"]; exists && rawCwd != nil {
			if _, ok := rawCwd.(string); !ok {
				_, _ = fmt.Fprintf(stdio.Err, "agy-dart %s: 'cwd' in JSON input must be a string\n", cmd.Role)
				return 2
			}
		}
	}

	effectiveCwd := resolveEffectiveCLICwd(cmd.Cwd, payload, envCwd, toolEnv.Home())
	if hasJSONInput {
		payload["cwd"] = effectiveCwd
		applyJSONFlagOverrides(cmd, payload)
	} else {
		payload = buildInlineToolPayload(cmd, effectiveCwd)
	}

	rawArgs, err := json.Marshal(payload)
	if err != nil {
		_, _ = fmt.Fprintf(stdio.Err, "agy-dart %s: marshal arguments: %v\n", cmd.Role, err)
		return 2
	}

	toolName := canonicalFastToolName(cmd.Role)
	rt := newFastRuntime(toolEnv)
	defer rt.close()

	res, exitCode, found := fasttools.CallForCLI(context.Background(), rt.fastDeps, toolName, rawArgs, utf8cap.Budget(utf8cap.MaxWireBytes))
	if !found {
		_, _ = fmt.Fprintf(stdio.Err, "agy-dart %s: tool %q not registered\n", cmd.Role, toolName)
		return 2
	}
	text := utf8cap.WellFormed(res.Text)
	if rt.cfgProv.CurrentForWorkspace(effectiveCwd).SecretRedaction {
		redacted, _ := security.Redact(text)
		text = utf8cap.WellFormed(redacted)
	}
	if utf8cap.EscapedLen(text) > utf8cap.MaxWireBytes {
		text = utf8cap.TruncateEscaped(text, utf8cap.Budget(utf8cap.MaxWireBytes))
	}

	_, _ = fmt.Fprintln(stdio.Out, strings.TrimRight(text, "\n"))
	return exitCode
}

func canonicalFastToolName(role cli.Role) string {
	switch role {
	case cli.RoleSearch:
		return "batch_search"
	case cli.RoleSlice:
		return "read_slices"
	case cli.RoleEdit:
		return "apply_edits"
	case cli.RoleCheck:
		return "run_checks"
	default:
		return ""
	}
}

func decodeBase64JSONBytes(raw string) ([]byte, error) {
	cleaned := strings.Map(func(r rune) rune {
		if r == ' ' || r == '\t' || r == '\r' || r == '\n' {
			return -1
		}
		return r
	}, raw)
	if cleaned == "" {
		return nil, errors.New("--json-b64 payload cannot be empty")
	}
	normalized := strings.NewReplacer("-", "+", "_", "/").Replace(cleaned)
	var (
		decoded []byte
		err     error
	)
	if strings.Contains(normalized, "=") {
		decoded, err = base64.StdEncoding.DecodeString(normalized)
	} else {
		decoded, err = base64.RawStdEncoding.DecodeString(normalized)
	}
	if err != nil {
		return nil, fmt.Errorf("invalid base64 payload in --json-b64: %w", err)
	}
	if len(decoded) > maxCLIJSONPayloadBytes {
		return nil, fmt.Errorf("--json-b64 payload exceeds %d bytes limit", maxCLIJSONPayloadBytes)
	}
	return decoded, nil
}

func readCLIJSONFile(fileArg, flagCwd, envCwd, home string) ([]byte, error) {
	trimmed := strings.TrimSpace(fileArg)
	expanded := pathutil.ExpandHome(trimmed, home)
	candidate := expanded
	if !filepath.IsAbs(candidate) {
		base := envCwd
		if strings.TrimSpace(flagCwd) != "" {
			cwdExp := pathutil.ExpandHome(strings.TrimSpace(flagCwd), home)
			if !filepath.IsAbs(cwdExp) && envCwd != "" {
				cwdExp = filepath.Join(envCwd, cwdExp)
			}
			base = cwdExp
		}
		if base != "" {
			primary := filepath.Join(base, candidate)
			fallback := filepath.Join(envCwd, candidate)
			candidate = primary
			if fallback != primary {
				if _, err := os.Stat(primary); errors.Is(err, os.ErrNotExist) {
					if _, ferr := os.Stat(fallback); ferr == nil {
						candidate = fallback
					}
				}
			}
		}
	}

	info, err := os.Stat(candidate)
	if err != nil {
		return nil, fmt.Errorf("cannot read --from-file %q: %w", fileArg, err)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("--from-file path is not a regular file: %s", fileArg)
	}
	if info.Size() > maxCLIJSONPayloadBytes {
		return nil, fmt.Errorf("--from-file payload exceeds %d bytes limit", maxCLIJSONPayloadBytes)
	}
	data, err := os.ReadFile(candidate)
	if err != nil {
		return nil, fmt.Errorf("cannot read --from-file %q: %w", fileArg, err)
	}
	return data, nil
}

func readCLIStdin(in io.Reader) ([]byte, error) {
	if in == nil {
		return nil, errors.New("--stdin specified but stdin is empty")
	}
	lr := io.LimitReader(in, maxCLIJSONPayloadBytes+1)
	data, err := io.ReadAll(lr)
	if err != nil {
		return nil, fmt.Errorf("failed reading stdin: %w", err)
	}
	if len(data) > maxCLIJSONPayloadBytes {
		return nil, fmt.Errorf("--stdin payload exceeds %d bytes limit", maxCLIJSONPayloadBytes)
	}
	return data, nil
}

func parseToolJSONPayload(raw []byte, role cli.Role) (map[string]any, error) {
	if len(raw) >= 2 && ((raw[0] == 0xFF && raw[1] == 0xFE) || (raw[0] == 0xFE && raw[1] == 0xFF)) {
		return nil, errors.New("JSON payload appears to be UTF-16 encoded; pass UTF-8 JSON instead")
	}
	if !utf8.Valid(raw) {
		return nil, errors.New("JSON payload is not valid UTF-8")
	}
	raw = bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, errors.New("JSON input is empty")
	}

	var parsed any
	if err := json.Unmarshal(trimmed, &parsed); err != nil {
		return nil, fmt.Errorf("invalid JSON input: %w", err)
	}

	switch v := parsed.(type) {
	case map[string]any:
		out := make(map[string]any, len(v))
		for k, val := range v {
			out[k] = val
		}
		return out, nil
	case []any:
		switch role {
		case cli.RoleSearch:
			return map[string]any{"queries": v}, nil
		case cli.RoleEdit:
			return map[string]any{"edits": v}, nil
		case cli.RoleCheck:
			return map[string]any{"commands": v}, nil
		case cli.RoleSlice:
			allStrings := true
			for _, item := range v {
				if _, ok := item.(string); !ok {
					allStrings = false
					break
				}
			}
			if allStrings {
				return map[string]any{"lineRanges": v}, nil
			}
			return map[string]any{"slices": v}, nil
		}
	}
	return nil, errors.New("JSON input must be a JSON object (or shorthand array)")
}

func resolveEffectiveCLICwd(flagCwd string, payload map[string]any, envCwd, home string) string {
	raw := strings.TrimSpace(flagCwd)
	if raw == "" && payload != nil {
		if s, ok := payload["cwd"].(string); ok {
			raw = strings.TrimSpace(s)
		}
	}
	if raw == "" {
		raw = envCwd
	}
	if raw == "" {
		raw, _ = os.Getwd()
	}
	expanded := pathutil.ExpandHome(raw, home)
	if !filepath.IsAbs(expanded) && envCwd != "" {
		expanded = filepath.Join(envCwd, expanded)
	}
	if abs, err := filepath.Abs(expanded); err == nil {
		return abs
	}
	return filepath.Clean(expanded)
}

func applyJSONFlagOverrides(cmd cli.Command, payload map[string]any) {
	switch cmd.Role {
	case cli.RoleSearch, cli.RoleSlice, cli.RoleCheck:
		if cmd.HasMaxChars {
			payload["maxChars"] = cmd.MaxChars
		}
		if cmd.Role == cli.RoleSlice && cmd.SliceMode != "" {
			payload["mode"] = cmd.SliceMode
		}
		if cmd.Role == cli.RoleCheck {
			if cmd.CheckFailFastSet {
				payload["failFast"] = cmd.CheckFailFast
			}
			if cmd.CheckOutputMode != "" {
				payload["outputMode"] = cmd.CheckOutputMode
			}
			if cmd.CheckConcurrency > 0 {
				payload["concurrency"] = cmd.CheckConcurrency
			}
			if cmd.CheckTimeoutSec > 0 {
				payload["timeoutSec"] = cmd.CheckTimeoutSec
			}
		}
	case cli.RoleEdit:
		if cmd.EditDryRunSet {
			payload["dryRun"] = cmd.EditDryRun
		}
		if cmd.EditDiffSet {
			payload["diff"] = cmd.EditDiff
		}
		if cmd.EditBestEffortSet {
			payload["bestEffort"] = cmd.EditBestEffort
		}
		if cmd.EditVerifySet {
			payload["verify"] = cmd.EditVerify
		}
		if cmd.EditVerifyTimeout > 0 {
			payload["verifyTimeoutSec"] = cmd.EditVerifyTimeout
		}
		if cmd.EditMaxVerifyChars > 0 {
			payload["maxVerifyChars"] = cmd.EditMaxVerifyChars
		} else if cmd.HasMaxChars {
			v := cmd.MaxChars
			if v < 300 {
				v = 300
			} else if v > 7500 {
				v = 7500
			}
			payload["maxVerifyChars"] = v
		}
	}
}

func buildInlineToolPayload(cmd cli.Command, effectiveCwd string) map[string]any {
	payload := map[string]any{
		"cwd": effectiveCwd,
	}
	switch cmd.Role {
	case cli.RoleSearch:
		qType := cmd.SearchType
		if qType == "" {
			qType = "text"
		}
		queries := make([]map[string]any, 0, len(cmd.Positionals))
		for _, pat := range cmd.Positionals {
			q := map[string]any{
				"type":    qType,
				"pattern": pat,
			}
			if cmd.SearchPath != "" {
				q["path"] = cmd.SearchPath
			}
			if cmd.SearchGlob != "" {
				q["glob"] = cmd.SearchGlob
			}
			if cmd.SearchFileType != "" {
				q["fileType"] = cmd.SearchFileType
			}
			if cmd.SearchOutputMode != "" {
				q["outputMode"] = cmd.SearchOutputMode
			}
			if cmd.SearchSortBy != "" {
				q["sortBy"] = cmd.SearchSortBy
			}
			if cmd.SearchHasContext {
				q["contextLines"] = cmd.SearchContext
			}
			if cmd.SearchHasMaxResults {
				q["maxResults"] = cmd.SearchMaxResults
			}
			if cmd.SearchCaseSensitive {
				q["caseSensitive"] = true
			} else if cmd.SearchIgnoreCase {
				q["caseSensitive"] = false
			}
			if cmd.SearchMultiline {
				q["multiline"] = true
			}
			if cmd.SearchEnclosing {
				q["enclosing"] = true
			}
			queries = append(queries, q)
		}
		payload["queries"] = queries
		if cmd.HasMaxChars {
			payload["maxChars"] = cmd.MaxChars
		}

	case cli.RoleSlice:
		var lineRanges []string
		symbols := append([]string(nil), cmd.SliceSymbols...)
		for _, pos := range cmd.Positionals {
			if strings.Contains(pos, "::") {
				symbols = append(symbols, pos)
			} else {
				lineRanges = append(lineRanges, pos)
			}
		}
		if len(cmd.SliceOutlines) > 0 {
			payload["outlines"] = cmd.SliceOutlines
		}
		if len(symbols) > 0 {
			payload["symbols"] = symbols
		}
		if len(lineRanges) > 0 {
			payload["lineRanges"] = lineRanges
		}
		if cmd.SliceMode != "" {
			payload["mode"] = cmd.SliceMode
		}
		if cmd.HasMaxChars {
			payload["maxChars"] = cmd.MaxChars
		}

	case cli.RoleEdit:
		edits := make([]map[string]any, 0, len(cmd.EditSpecs))
		for _, spec := range cmd.EditSpecs {
			hunks := make([]map[string]any, 0, len(spec.Hunks))
			for _, h := range spec.Hunks {
				hm := map[string]any{
					"target":      h.Target,
					"replacement": h.Replacement,
				}
				if h.ReplaceAll {
					hm["replaceAll"] = true
				}
				if h.StartLine > 0 {
					hm["startLine"] = h.StartLine
				}
				if h.EndLine > 0 {
					hm["endLine"] = h.EndLine
				}
				hunks = append(hunks, hm)
			}
			edits = append(edits, map[string]any{
				"path":  spec.Path,
				"hunks": hunks,
			})
		}
		payload["edits"] = edits
		applyJSONFlagOverrides(cmd, payload)

	case cli.RoleCheck:
		payload["commands"] = cmd.Positionals
		applyJSONFlagOverrides(cmd, payload)
	}
	return payload
}

const swarmBriefText = `## agy-dart Worker CLI
Batch ops via agy-dart (<=8.8KB UTF-8, redacted):
- search: agy-dart search <pat> [--type text|regex|glob|fuzzy|symbol|related|git] [--path <d>] [--glob <g>]
- slice: agy-dart slice <file:start-end> [--outline <f>] [--symbol <f::s>] [--mode outline|skeleton]
- outline: agy-dart outline <file> [--map]
- edit: agy-dart edit --path <f> --old <t> --new <r> [--replace-all] [--start-line N] [--end-line N] [--diff] [--dry-run] [--best-effort] [--verify <cmd>]
- check: agy-dart check "<c1>" ["<c2>"] [--fail-fast] [--output-mode compact|full] [--concurrency N] [--timeout S]
JSON input (search/slice/edit/check): --json '<json>' | --json-b64 <b64> | --from-file <path> | --stdin [--cwd <dir>] [--sandbox-tmp]`

func runSwarmBrief(_ cli.Command, stdio proc.Stdio) int {
	_, _ = fmt.Fprintln(stdio.Out, swarmBriefText)
	return 0
}
