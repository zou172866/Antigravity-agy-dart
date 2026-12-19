package hooks

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"agy-dart/internal/edit"
	"agy-dart/internal/lease"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/store"
)

var (
	applyPatchPathRE          = regexp.MustCompile(`(?im)^\*\*\*\s+(?:(?:Add|Update|Delete)\s+File|Move\s+to):\s*(.+)$`)
	runChecksHeaderRE         = regexp.MustCompile(`^Checks:\s*(\d+)/(\d+)\s+passed(?:,\s*(\d+)\s+failed)?`)
	runChecksBlockRE          = regexp.MustCompile(`(?m)^(?:##|-)[ \t]+\[(PASS|FAIL|ERROR|TIMEOUT|SKIPPED|CANCELLED)\b[^\]]*\][ \t]+(.+?)\s*$`)
	runChecksExitRE           = regexp.MustCompile(`(?i)\bexit\s+(\d+)\b`)
	runChecksCompactTailRE    = regexp.MustCompile("^(.+?)\\s+\\(`([^`]+)`\\):(?:\\s|$)")
	runChecksDurationSuffixRE = regexp.MustCompile(`(?i)\s+\(\d+(?:\.\d+)?\s*(?:ms|s)\)$`)
	applyEditsVerifyBannerRE  = regexp.MustCompile(`(?i)Verify\s+\[(PASS|FAIL|TIMEOUT)[^\]]*\]\s*[^\n]*:`)
)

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
	outcome := "pass"
	if !passed {
		outcome = "fail"
	}
	timedOut := false
	kind := "test"

	toolArgs := c.Tool.Args
	if stripHostNamespace(c.Tool.Name) == "call_mcp_tool" {
		if inner := parseMaybeJSONMap(c.Tool.Args["Arguments"]); inner != nil {
			toolArgs = inner
		} else if inner := parseMaybeJSONMap(c.Tool.Args["arguments"]); inner != nil {
			toolArgs = inner
		}
	}

	verifyCwd := c.CwdRaw
	if callCwd, ok := strVal(toolArgs["cwd"]); ok && callCwd != "" {
		if filepath.IsAbs(callCwd) || verifyCwd == "" {
			verifyCwd = callCwd
		} else {
			verifyCwd = filepath.Join(verifyCwd, callCwd)
		}
	}

	var batchCmds, passedCmds, failedCmds []store.BatchCheckItem
	var batchTotalCount int
	var failureExcerpt string
	isRunChecks := bare == "run_checks" || strings.HasSuffix(bare, "_run_checks") || isWrappedMCPTool(c.Tool, "run_checks")
	isApplyEdits := bare == "apply_edits" || strings.HasSuffix(bare, "_apply_edits") || isWrappedMCPTool(c.Tool, "apply_edits")
	if isRunChecks {
		batchCmds = extractRunChecksCommands(toolArgs)
		for i := range batchCmds {
			if batchCmds[i].Cwd == "" {
				batchCmds[i].Cwd = verifyCwd
			} else if !filepath.IsAbs(batchCmds[i].Cwd) && verifyCwd != "" {
				batchCmds[i].Cwd = filepath.Join(verifyCwd, batchCmds[i].Cwd)
			}
		}
		batchTotalCount = len(batchCmds)
		timeoutCount := 0
		skippedOrCancelledCount := 0
		hasChecksHeader := false
		headerPassedCnt := 0
		headerTotalCnt := 0
		headerFailedCnt := 0
		if c.Result.Output != "" {
			if m := runChecksHeaderRE.FindStringSubmatch(strings.TrimSpace(c.Result.Output)); len(m) == 4 {
				hasChecksHeader = true
				if pc, err := strconv.Atoi(m[1]); err == nil {
					headerPassedCnt = pc
				}
				if tot, err := strconv.Atoi(m[2]); err == nil {
					headerTotalCnt = tot
					if tot > batchTotalCount {
						batchTotalCount = tot
					}
				}
				if m[3] != "" {
					if fc, err := strconv.Atoi(m[3]); err == nil {
						headerFailedCnt = fc
					}
				}
				if diff := headerTotalCnt - headerPassedCnt; diff > headerFailedCnt {
					headerFailedCnt = diff
				}
				if headerFailedCnt > 0 {
					passed = false
					outcome = "fail"
				}
			}
			byName := make(map[string][]store.BatchCheckItem, len(batchCmds))
			for i, bc := range batchCmds {
				name := strings.TrimSpace(bc.Name)
				if name == "" {
					name = fmt.Sprintf("check-%d", i+1)
				}
				byName[name] = append(byName[name], bc)
			}
			blockMatches := runChecksBlockRE.FindAllStringSubmatchIndex(c.Result.Output, -1)
			for idx, loc := range blockMatches {
				status := strings.ToUpper(c.Result.Output[loc[2]:loc[3]])
				rawTail := strings.TrimSpace(c.Result.Output[loc[4]:loc[5]])
				bName := rawTail
				bCmd := ""
				if cm := runChecksCompactTailRE.FindStringSubmatch(rawTail); len(cm) == 3 {
					bName = strings.TrimSpace(cm[1])
					bCmd = strings.TrimSpace(cm[2])
				} else {
					bName = strings.TrimSpace(runChecksDurationSuffixRE.ReplaceAllString(rawTail, ""))
				}
				var item store.BatchCheckItem
				if q := byName[bName]; len(q) > 0 {
					item = q[0]
					byName[bName] = q[1:]
				} else {
					item = store.BatchCheckItem{Name: bName, Cwd: verifyCwd}
				}
				if item.Cwd == "" {
					item.Cwd = verifyCwd
				}
				if item.Command == "" && bCmd != "" {
					item.Command = bCmd
				}
				blockEnd := len(c.Result.Output)
				if idx+1 < len(blockMatches) {
					blockEnd = blockMatches[idx+1][0]
				}
				body := ""
				if blockEnd > loc[1] {
					body = strings.TrimSpace(c.Result.Output[loc[1]:blockEnd])
					if strings.HasPrefix(body, "$ ") {
						cmdLine := body[2:]
						if nl := strings.IndexByte(body, '\n'); nl >= 0 {
							cmdLine = body[2:nl]
							body = strings.TrimSpace(body[nl+1:])
						} else {
							body = ""
						}
						if item.Command == "" {
							item.Command = strings.TrimSpace(cmdLine)
						}
					}
				}
				switch status {
				case "PASS":
					passedCmds = append(passedCmds, item)
				case "FAIL", "ERROR":
					headerLine := c.Result.Output[loc[0]:loc[4]]
					if em := runChecksExitRE.FindStringSubmatch(headerLine); len(em) == 2 {
						if code, err := strconv.Atoi(em[1]); err == nil {
							item.ExitCode = &code
						}
					}
					item.FailureExcerpt = body
					failedCmds = append(failedCmds, item)
				case "TIMEOUT":
					timeoutCount++
				case "SKIPPED", "CANCELLED":
					skippedOrCancelledCount++
				}
			}
			if len(failedCmds) == 0 && timeoutCount > 0 {
				passed = false
				outcome = "timeout"
				timedOut = true
			} else if len(failedCmds) > 0 || skippedOrCancelledCount > 0 {
				passed = false
				outcome = "fail"
				timedOut = false
			}
		}
		hasBlockEvidence := len(passedCmds) > 0 || len(failedCmds) > 0 || timeoutCount > 0 || skippedOrCancelledCount > 0
		isFullHeaderPass := hasChecksHeader &&
			headerTotalCnt > 0 &&
			headerPassedCnt == headerTotalCnt &&
			headerFailedCnt == 0 &&
			len(batchCmds) > 0 &&
			len(batchCmds) == headerTotalCnt &&
			len(failedCmds) == 0 &&
			timeoutCount == 0 &&
			skippedOrCancelledCount == 0 &&
			!c.Result.IsError &&
			(c.Result.ExitCode == nil || *c.Result.ExitCode == 0)
		if !isFullHeaderPass && !hasBlockEvidence {
			if !c.Result.IsError && (c.Result.ExitCode == nil || *c.Result.ExitCode == 0) {
				return
			}
		}
		if isFullHeaderPass && len(passedCmds) == 0 {
			passedCmds = batchCmds
		}
	}

	cmdStr := ""
	nameStr := ""
	if isApplyEdits {
		cmdStr, _ = strVal(toolArgs["verify"])
		kind = "build"
		matchedBanner := false
		if c.Result.Output != "" {
			if loc := applyEditsVerifyBannerRE.FindStringSubmatchIndex(c.Result.Output); len(loc) >= 4 {
				matchedBanner = true
				status := strings.ToUpper(c.Result.Output[loc[2]:loc[3]])
				switch status {
				case "PASS":
					passed = true
					outcome = "pass"
					timedOut = false
				case "TIMEOUT":
					passed = false
					outcome = "timeout"
					timedOut = true
				case "FAIL":
					passed = false
					outcome = "fail"
					timedOut = false
					failureExcerpt = strings.TrimSpace(c.Result.Output[loc[1]:])
				}
			}
		}
		if !matchedBanner && !c.Result.IsError && (c.Result.ExitCode == nil || *c.Result.ExitCode == 0) {
			return
		}
	}
	if cmdStr == "" && len(failedCmds) > 0 && failedCmds[0].Command != "" {
		cmdStr = failedCmds[0].Command
		nameStr = failedCmds[0].Name
	} else if cmdStr == "" && len(batchCmds) == 1 && batchCmds[0].Command != "" {
		cmdStr = batchCmds[0].Command
		nameStr = batchCmds[0].Name
	}
	if cmdStr == "" {
		cmdStr = bare
	}
	summary := outcome
	if c.Result.Output != "" {
		lines := strings.Split(strings.TrimSpace(c.Result.Output), "\n")
		if len(lines) > 0 {
			first := strings.TrimSpace(lines[0])
			if isRunChecks && strings.HasPrefix(first, "Checks:") {
				summary = first
			} else {
				last := strings.TrimSpace(lines[len(lines)-1])
				if last != "" {
					summary = last
				}
			}
			if len(summary) > 200 {
				summary = summary[:200]
			}
		}
	}
	ruleID := ""
	if isRunChecks {
		ruleID = "run_checks"
	} else if isApplyEdits {
		ruleID = "apply_edits_verify"
	}
	exitCode := c.Result.ExitCode
	if exitCode == nil && len(failedCmds) > 0 && failedCmds[0].ExitCode != nil {
		exitVal := *failedCmds[0].ExitCode
		exitCode = &exitVal
	}
	if failureExcerpt == "" && len(failedCmds) > 0 && failedCmds[0].FailureExcerpt != "" {
		failureExcerpt = failedCmds[0].FailureExcerpt
	}
	_, _ = db.RecordVerification(c.ID.Session, store.Verification{
		Kind:            kind,
		Name:            nameStr,
		Command:         cmdStr,
		RuleID:          ruleID,
		ExitCode:        exitCode,
		Passed:          &passed,
		Outcome:         outcome,
		TimedOut:        timedOut,
		Summary:         summary,
		FailureExcerpt:  failureExcerpt,
		Worktree:        c.CwdRaw,
		Cwd:             verifyCwd,
		BatchCommands:   batchCmds,
		PassedCommands:  passedCmds,
		FailedCommands:  failedCmds,
		BatchTotalCount: batchTotalCount,
	})
}

func extractRunChecksCommands(args map[string]any) []store.BatchCheckItem {
	if args == nil {
		return nil
	}
	var arr []any
	switch raw := args["commands"].(type) {
	case []any:
		arr = raw
	case string:
		_ = json.Unmarshal([]byte(raw), &arr)
	}
	var out []store.BatchCheckItem
	for i, it := range arr {
		var name, cmd, cwd string
		switch v := it.(type) {
		case string:
			cmd = strings.TrimSpace(v)
		case map[string]any:
			name, _ = strVal(v["name"])
			cmd, _ = strVal(v["command"])
			cwd, _ = strVal(v["cwd"])
		default:
			continue
		}
		if name == "" && cmd == "" {
			continue
		}
		if name == "" {
			name = fmt.Sprintf("check-%d", i+1)
		}
		out = append(out, store.BatchCheckItem{
			Name:    name,
			Command: cmd,
			Cwd:     cwd,
		})
	}
	return out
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
