package hooks

import (
	"encoding/json"
	"path/filepath"
	"regexp"
	"strings"

	"agy-dart/internal/edit"
	"agy-dart/internal/lease"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/store"
)

var applyPatchPathRE = regexp.MustCompile(`(?im)^\*\*\*\s+(?:(?:Add|Update|Delete)\s+File|Move\s+to):\s*(.+)$`)

type postToolUseHandler struct{}

func (postToolUseHandler) Gate(_ *Runtime) Step[PostToolVerdict] {
	return Continue[PostToolVerdict]()
}

func (postToolUseHandler) Fast(rt *Runtime, c Call) Step[PostToolVerdict] {
	if c.Tool == nil {
		return Done(PostToolVerdict{})
	}
	hasClaudePending := c.Dialect == ClaudeCode && c.Tool.Name == "read_file" && c.Tool.ToolUseID != "" && rt.DBExists()
	invPaths, clearAll := extractInvalidationTargets(c.Tool, c.CwdRaw)
	needsVerify := toolNeedsVerificationCheck(c.Tool)
	needsLease := c.ID.Direct != "" && c.ID.Direct != "default" && rt.Config.StallWatchdog && rt.DBExists()

	if !hasClaudePending && !clearAll && len(invPaths) == 0 && !needsVerify && !needsLease {
		return Done(PostToolVerdict{})
	}
	return Continue[PostToolVerdict]()
}

func (postToolUseHandler) Slow(rt *Runtime, c Call, db *store.DB) Outcome[PostToolVerdict] {
	if c.Tool == nil {
		return Emit(PostToolVerdict{})
	}
	nowMs := rt.Now()
	bare := stripHostNamespace(c.Tool.Name)

	if c.Dialect == ClaudeCode && c.Tool.Name == "read_file" && c.Tool.ToolUseID != "" {
		if pr, ok, err := store.PopClaudeRead(db.Q, c.ID.Session, c.Tool.ToolUseID); err == nil && ok {
			endLine := -1
			if pr.Read.EndLine != nil {
				endLine = *pr.Read.EndLine
			}
			ct := pr.Read.CtimeMs
			if pr.TrackDedup {
				_ = db.RecordRead(store.FileRead{
					SessionID:         c.ID.Session,
					FilePath:          pr.Read.FilePath,
					StartLine:         pr.Read.StartLine,
					EndLine:           endLine,
					MtimeMs:           pr.Read.MtimeMs,
					FileSize:          pr.Read.FileSize,
					CtimeMs:           &ct,
					Ino:               pr.Read.Ino,
					ByteEst:           pr.Read.ByteEst,
					ReadTs:            nowMs,
					ReadStep:          pr.Read.StepIdx,
					ReadTurnSeq:       pr.Read.TurnSeq,
					ReadContextTokens: pr.Read.ContextTokens,
				})
			}
		}
	}

	invPaths, clearAll := extractInvalidationTargets(c.Tool, c.CwdRaw)
	if clearAll {
		_ = db.ClearSessionReads(c.ID.Session)
	} else {
		if (bare == "apply_edits" || strings.HasSuffix(bare, "_apply_edits") || isWrappedMCPTool(c.Tool, "apply_edits")) && c.Result != nil && c.Result.Output != "" {
			if rec, ok := edit.ParseReceipt(c.Result.Output); ok && !rec.DryRun {
				var receiptPaths []pathutil.Abs
				for _, af := range rec.Applied {
					if abs, err := pathutil.Resolve(c.CwdRaw, af.Path); err == nil {
						receiptPaths = append(receiptPaths, abs)
					}
				}
				if len(receiptPaths) > 0 {
					invPaths = receiptPaths
				}
			}
		}

		if len(invPaths) > 0 {
			_ = db.InvalidateReads(c.ID.Session, invPaths)
			rawPaths := make([]string, len(invPaths))
			for i, p := range invPaths {
				rawPaths[i] = string(p)
			}
			_, _ = db.RecordModifiedFile(c.ID.Session, rawPaths, c.CwdRaw, bare)
		}
	}

	if toolNeedsVerificationCheck(c.Tool) && c.Result != nil {
		recordToolVerification(db, c, bare)
	}

	if c.ID.Direct != "" && c.ID.Direct != "default" && rt.Config.StallWatchdog {
		_ = db.Update(rt.Ctx, func(tx *store.Tx) error {
			return store.UpdateLease(tx, c.ID.Direct, func(old lease.Lease) (lease.Lease, bool) {
				tc := lease.ClassifyToolWithBypass(c.Tool.RawName, lease.ToolArgs(c.Tool.Args), rt.Config.CLIFilterAsyncBypassMs)
				var respText string
				if c.Result != nil {
					respText = c.Result.Output
				}
				return lease.Transition(old, lease.PostToolUse{
					ToolCallID:   c.Tool.ToolUseID,
					Tool:         tc,
					ResponseText: respText,
					EventTs:      nowMs,
				}, nowMs)
			})
		})
	}

	return Emit(PostToolVerdict{})
}

func recordToolVerification(db *store.DB, c Call, bare string) {
	passed := !c.Result.IsError
	if c.Result.ExitCode != nil {
		passed = *c.Result.ExitCode == 0
	}
	outcome := "passed"
	if !passed {
		outcome = "failed"
	}
	kind := "test"
	if bare == "apply_edits" || strings.HasSuffix(bare, "_apply_edits") || isWrappedMCPTool(c.Tool, "apply_edits") {
		kind = "build"
	}
	cmdStr, _ := strVal(c.Tool.Args["verify"])
	if cmdStr == "" {
		cmdStr = bare
	}
	summary := outcome
	if c.Result.Output != "" {
		lines := strings.Split(strings.TrimSpace(c.Result.Output), "\n")
		if len(lines) > 0 {
			last := strings.TrimSpace(lines[len(lines)-1])
			if last != "" {
				if len(last) > 200 {
					last = last[:200]
				}
				summary = last
			}
		}
	}
	_, _ = db.RecordVerification(c.ID.Session, store.Verification{
		Kind:     kind,
		Command:  cmdStr,
		ExitCode: c.Result.ExitCode,
		Passed:   &passed,
		Outcome:  outcome,
		Summary:  summary,
		Worktree: c.CwdRaw,
	})
}

func stripHostNamespace(raw string) string {
	s := strings.TrimSpace(raw)
	if idx := strings.LastIndex(s, ":"); idx >= 0 {
		return s[idx+1:]
	}
	return s
}

func isWrappedMCPTool(tc *ToolCall, target string) bool {
	if tc == nil || stripHostNamespace(tc.Name) != "call_mcp_tool" {
		return false
	}
	mcpTool := stripHostNamespace(firstNonEmptyStr(tc.Args, "ToolName", "toolName"))
	return mcpTool == target || strings.HasSuffix(mcpTool, "_"+target)
}

func toolNeedsVerificationCheck(tc *ToolCall) bool {
	if tc == nil {
		return false
	}
	bare := stripHostNamespace(tc.Name)
	if bare == "run_checks" || strings.HasSuffix(bare, "_run_checks") {
		return true
	}
	if bare == "apply_edits" || strings.HasSuffix(bare, "_apply_edits") {
		if v, ok := strVal(tc.Args["verify"]); ok && v != "" {
			return true
		}
		return false
	}
	if bare == "call_mcp_tool" {
		mcpTool := stripHostNamespace(firstNonEmptyStr(tc.Args, "ToolName", "toolName"))
		if mcpTool == "run_checks" || strings.HasSuffix(mcpTool, "_run_checks") {
			return true
		}
		if mcpTool == "apply_edits" || strings.HasSuffix(mcpTool, "_apply_edits") {
			mcpArgs := parseMaybeJSONMap(tc.Args["Arguments"])
			if mcpArgs == nil {
				mcpArgs = parseMaybeJSONMap(tc.Args["arguments"])
			}
			if v, ok := strVal(mcpArgs["verify"]); ok && v != "" {
				return true
			}
		}
	}
	return false
}

func extractInvalidationTargets(tc *ToolCall, cwd string) ([]pathutil.Abs, bool) {
	if tc == nil {
		return nil, false
	}
	bare := stripHostNamespace(tc.Name)
	lower := strings.ToLower(bare)
	args := tc.Args

	var paths []pathutil.Abs
	addPath := func(raw, base string) {
		raw = cleanHookPath(raw)
		if raw == "" {
			return
		}
		if base == "" {
			base = cwd
		}
		if abs, err := pathutil.Resolve(base, raw); err == nil {
			paths = append(paths, abs)
		}
	}

	switch {
	case bare == "edit_file" || bare == "write_file" || bare == "replace_file_content" ||
		bare == "multi_replace_file_content" || bare == "write_to_file" ||
		lower == "edit" || lower == "write" ||
		(lower == "str_replace_editor" && !strings.EqualFold(firstNonEmptyStr(args, "command"), "view")):
		p := firstNonEmptyStr(args, "Path", "path", "file_path", "TargetFile", "targetFile", "filePath", "AbsolutePath", "absolutePath")
		addPath(p, cwd)

	case lower == "apply_patch":
		if patchText, ok := args["input"].(string); ok {
			for _, m := range applyPatchPathRE.FindAllStringSubmatch(patchText, -1) {
				if len(m) > 1 {
					addPath(m[1], cwd)
				}
			}
		}

	case bare == "apply_edits" || strings.HasSuffix(bare, "_apply_edits"):
		if dry, _ := args["dryRun"].(bool); !dry {
			editCwd := cwd
			if c := firstNonEmptyStr(args, "cwd"); c != "" {
				if !filepath.IsAbs(c) && cwd != "" {
					editCwd = filepath.Join(cwd, c)
				} else {
					editCwd = c
				}
			}
			for _, e := range extractEditEntries(args["edits"]) {
				if p := firstNonEmptyStr(e, "path"); p != "" {
					addPath(p, editCwd)
				}
			}
		}

	case bare == "ctx_resume" || strings.HasSuffix(bare, "_ctx_resume"):
		if args["seq"] == nil {
			return nil, true
		}

	case bare == "call_mcp_tool":
		mcpTool := stripHostNamespace(firstNonEmptyStr(args, "ToolName", "toolName"))
		mcpArgs := parseMaybeJSONMap(args["Arguments"])
		if mcpArgs == nil {
			mcpArgs = parseMaybeJSONMap(args["arguments"])
		}
		if mcpTool == "apply_edits" || strings.HasSuffix(mcpTool, "_apply_edits") {
			if dry, _ := mcpArgs["dryRun"].(bool); !dry {
				editCwd := cwd
				if c := firstNonEmptyStr(mcpArgs, "cwd"); c != "" {
					if !filepath.IsAbs(c) && cwd != "" {
						editCwd = filepath.Join(cwd, c)
					} else {
						editCwd = c
					}
				}
				for _, e := range extractEditEntries(mcpArgs["edits"]) {
					if p := firstNonEmptyStr(e, "path"); p != "" {
						addPath(p, editCwd)
					}
				}
			}
		} else if mcpTool == "ctx_resume" || strings.HasSuffix(mcpTool, "_ctx_resume") {
			if mcpArgs["seq"] == nil {
				return nil, true
			}
		}
	}

	return paths, false
}

func extractEditEntries(v any) []map[string]any {
	var arr []any
	switch x := v.(type) {
	case []any:
		arr = x
	case string:
		_ = json.Unmarshal([]byte(x), &arr)
	}
	var out []map[string]any
	for _, item := range arr {
		if m, ok := item.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func parseMaybeJSONMap(v any) map[string]any {
	switch x := v.(type) {
	case map[string]any:
		return x
	case string:
		var m map[string]any
		if json.Unmarshal([]byte(x), &m) == nil {
			return m
		}
	}
	return nil
}

func cleanHookPath(raw string) string {
	p := strings.TrimSpace(raw)
	for (strings.HasPrefix(p, `"`) && strings.HasSuffix(p, `"`)) ||
		(strings.HasPrefix(p, `'`) && strings.HasSuffix(p, `'`)) {
		if len(p) < 2 {
			break
		}
		p = strings.TrimSpace(p[1 : len(p)-1])
	}
	if idx := strings.Index(p, "#L"); idx >= 0 {
		p = p[:idx]
	}
	if strings.HasPrefix(strings.ToLower(p), "file://") {
		p = strings.TrimPrefix(p, "file://")
		if len(p) >= 3 && p[0] == '/' && p[2] == ':' {
			p = p[1:]
		}
	}
	return strings.TrimSpace(p)
}
