package hooks

import (
	"agy-dart/internal/lazyre"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"agy-dart/internal/checkid"
	"agy-dart/internal/edit"
	"agy-dart/internal/identity"
	"agy-dart/internal/lease"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/security"
	"agy-dart/internal/store"
	"agy-dart/internal/utf8cap"
)

var (
	applyPatchPathRE         = lazyre.New(`(?im)^\*\*\*\s+(?:(?:Add|Update|Delete)\s+File|Move\s+to):\s*(.+)$`)
	runChecksHeaderRE        = lazyre.New(`^Checks:\s*(\d+)/(\d+)\s+passed(?:,\s*(\d+)\s+failed)?`)
	applyEditsVerifyBannerRE = lazyre.New(`(?i)Verify\s+\[?(PASS|FAIL|TIMEOUT)(?:\b|[^\]\n]*)\]?[^\n]*:`)
	savingsToolRE            = lazyre.New(`^(?:mcp_+agy[-_]dart(?:_(?:fast|context|unified|agy[-_]dart))?_+)?(batch_search|read_slices|apply_edits|run_checks|ctx_execute|ctx_batch|ctx_index|ctx_search)$`)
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
	invPaths, clearAll := extractInvalidationTargets(c.Tool, c.CwdRaw, nil)
	needsVerify := toolNeedsVerificationCheck(c.Tool)
	needsLease := c.ID.Direct != "" && c.ID.Direct != "default" && rt.Config.StallWatchdog && rt.DBExists()

	if !hasClaudePending && !clearAll && len(invPaths) == 0 && !needsVerify && !needsLease {
		if rt.Config.CLIFilter && canFoldCommand(c) {
			return Continue[PostToolVerdict]()
		}
		if _, _, ok := savingsTool(c); ok {
			return NeedStore[PostToolVerdict](store.MustExist)
		}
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
	if tool, args, ok := savingsTool(c); ok {
		claimToolSavings(db.Q, c, tool, args, nowMs)
	}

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

	invPaths, clearAll := extractInvalidationTargets(c.Tool, c.CwdRaw, c.Result)
	if clearAll {
		if owner := successfulResumeOwner(db.Q, c); owner != "" {
			_ = db.ClearSessionReads(identity.SessionID(owner))
		}
	} else if len(invPaths) > 0 {
		_ = db.InvalidateReads(c.ID.Session, invPaths)
		rawPaths := make([]string, len(invPaths))
		for i, p := range invPaths {
			rawPaths[i] = string(p)
		}
		_, _ = db.RecordModifiedFile(c.ID.Session, rawPaths, c.CwdRaw, bare)
	}

	if toolNeedsVerificationCheck(c.Tool) && c.Result != nil {
		recordToolVerificationWithRuntime(rt, db, c, bare)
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

	return foldCommandOutput(rt, c, db)
}

func savingsTool(c Call) (string, map[string]any, bool) {
	if c.Dialect != Antigravity || c.Result == nil || c.Result.Output == "" || c.ID.Direct.IsDefaultOrEmpty() {
		return "", nil, false
	}
	name, args := stripHostNamespace(c.Tool.Name), c.Tool.Args
	if name == "call_mcp_tool" {
		server := firstNonEmptyStr(args, "ServerName", "serverName")
		name = "mcp_" + server + "_" + firstNonEmptyStr(args, "ToolName", "toolName")
		args = wrappedMCPArgs(args)
	}
	if match := savingsToolRE.FindStringSubmatch(name); match != nil {
		return match[1], args, true
	}
	return "", nil, false
}

func claimToolSavings(q store.Q, c Call, tool string, args map[string]any, now int64) {
	owner := identity.SanitizeConvID(identity.ExtractBag(c.Raw).ConversationID)
	if owner == "" || c.Cwd == "" {
		return
	}
	root, err := pathutil.Real(c.Cwd)
	if err != nil {
		return
	}
	dir := root
	if p := firstNonEmptyStr(args, "cwd"); p != "" {
		abs, err := pathutil.Resolve(string(c.Cwd), p)
		if err != nil {
			return
		}
		dir, err = pathutil.Real(abs)
		if err != nil || !pathutil.Contains(root, dir) {
			return
		}
	}
	_ = q.ClaimReplyStats(owner, string(dir), tool, c.Result.Output, now)
}

func recordToolVerification(db *store.DB, c Call, bare string) {
	recordToolVerificationWithRuntime(nil, db, c, bare)
}

func recordToolVerificationWithRuntime(rt *Runtime, db *store.DB, c Call, bare string) {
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
		if inner := wrappedMCPArgs(c.Tool.Args); inner != nil {
			toolArgs = inner
		}
	}

	worktree := c.CwdRaw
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
	var missingDetails bool
	var missingFailureCount int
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
		skippedCount := 0
		hasChecksHeader := false
		headerOnly := !strings.ContainsAny(strings.TrimSpace(c.Result.Output), "\r\n")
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
					missingFailureCount = headerFailedCnt
				}
			}
			specs := make([]checkid.RunCheckCommandSpec, len(batchCmds))
			distinctDirs := make(map[string]bool)
			for i, bc := range batchCmds {
				ck := checkid.CheckDirectoryKey(bc.Cwd, worktree)
				distinctDirs[ck] = true
				specs[i] = checkid.RunCheckCommandSpec{
					Name:    bc.Name,
					Command: bc.Command,
					CwdKey:  ck,
				}
			}
			blocks := checkid.ParseRunCheckBlocks(c.Result.Output, specs)
			ordered := len(blocks) == batchTotalCount && batchTotalCount == len(specs) && len(distinctDirs) > 1
			bound := checkid.BindCheckResults(specs, blocks, ordered)
			for _, b := range bound {
				var item store.BatchCheckItem
				if b.CwdBound {
					item = batchCmds[b.BatchIndex]
				}
				switch b.Kind {
				case "pass":
					if b.CwdBound {
						passedCmds = append(passedCmds, item)
					}
				case "fail", "error":
					if !b.CwdBound {
						missingDetails = true
						continue
					}
					item.ExitCode = b.ExitCode
					redactedBody, _ := security.Redact(b.Body)
					item.FailureExcerpt = redactedBody
					failedCmds = append(failedCmds, item)
				case "timeout":
					timeoutCount++
				case "skipped", "cancelled":
					skippedCount++
				}
			}
			if len(failedCmds) == 0 && !missingDetails && timeoutCount > 0 {
				passed = false
				outcome = "timeout"
				timedOut = true
				missingFailureCount = 0
			} else if len(failedCmds) > 0 || missingDetails || skippedCount > 0 {
				passed = false
				outcome = "fail"
				timedOut = false
				accounted := len(failedCmds) + timeoutCount + skippedCount
				if missingFailureCount > accounted {
					missingDetails = true
					missingFailureCount -= accounted
				} else if !missingDetails {
					missingFailureCount = 0
				}
			} else if !passed && (missingFailureCount > 0 || batchTotalCount > 0) {
				missingDetails = true
			}
		}
		hasBlockEvidence := len(passedCmds) > 0 || len(failedCmds) > 0 || timeoutCount > 0 || skippedCount > 0 || missingDetails
		isFullHeaderPass := hasChecksHeader && headerOnly &&
			headerTotalCnt > 0 &&
			headerPassedCnt == headerTotalCnt &&
			headerFailedCnt == 0 &&
			len(batchCmds) > 0 &&
			len(batchCmds) == headerTotalCnt &&
			len(failedCmds) == 0 &&
			timeoutCount == 0 &&
			skippedCount == 0 &&
			!missingDetails &&
			!c.Result.IsError &&
			(c.Result.ExitCode == nil || *c.Result.ExitCode == 0)
		// Transport acks (including outer exitCode=0 without a receipt) or all-skipped
		// non-error receipts carry no completion evidence and must not overwrite stored failures.
		if !c.Result.IsError && (c.Result.ExitCode == nil || *c.Result.ExitCode == 0) {
			if (!isFullHeaderPass && !hasBlockEvidence) || (len(passedCmds) == 0 && len(failedCmds) == 0 && timeoutCount == 0 && !missingDetails && skippedCount > 0) {
				return
			}
		}
		if isFullHeaderPass {
			passedCmds = batchCmds
		}
	}

	cmdStr := ""
	if isApplyEdits {
		if dry, _ := toolArgs["dryRun"].(bool); dry {
			return
		}
		var vSubCwd string
		cmdStr, vSubCwd = extractApplyEditsVerify(toolArgs)
		if vSubCwd != "" {
			if filepath.IsAbs(vSubCwd) || verifyCwd == "" {
				verifyCwd = vSubCwd
			} else {
				verifyCwd = filepath.Join(verifyCwd, vSubCwd)
			}
		}
		if cmdStr != "" {
			kind = checkid.ClassifyVerificationKind(cmdStr)
		} else {
			kind = "build"
		}
		if c.Result.Output == "" {
			return
		}
		loc := applyEditsVerifyBannerRE.FindStringSubmatchIndex(c.Result.Output)
		if len(loc) < 4 {
			return
		}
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
	if cmdStr == "" && len(failedCmds) > 0 && failedCmds[0].Command != "" {
		cmdStr = failedCmds[0].Command
	} else if cmdStr == "" && len(batchCmds) == 1 && batchCmds[0].Command != "" {
		cmdStr = batchCmds[0].Command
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
	summary, _ = security.Redact(summary)
	summary = utf8cap.Truncate(summary, 200)
	failureExcerpt, _ = security.Redact(failureExcerpt)
	_, _ = db.RecordVerification(c.ID.Session, store.Verification{
		Kind:                kind,
		Command:             cmdStr,
		RuleID:              ruleID,
		ExitCode:            exitCode,
		Passed:              &passed,
		Outcome:             outcome,
		TimedOut:            timedOut,
		Summary:             summary,
		FailureExcerpt:      failureExcerpt,
		Worktree:            worktree,
		Cwd:                 verifyCwd,
		BatchCommands:       batchCmds,
		PassedCommands:      passedCmds,
		FailedCommands:      failedCmds,
		BatchTotalCount:     batchTotalCount,
		MissingDetails:      missingDetails,
		MissingFailureCount: missingFailureCount,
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

func extractApplyEditsVerify(args map[string]any) (string, string) {
	if args == nil {
		return "", ""
	}
	if v, ok := strVal(args["verify"]); ok && strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v), ""
	}
	if vm, ok := args["verify"].(map[string]any); ok {
		cmd, _ := strVal(vm["command"])
		vCwd, _ := strVal(vm["cwd"])
		return strings.TrimSpace(cmd), strings.TrimSpace(vCwd)
	}
	return "", ""
}

func toolNeedsVerificationCheck(tc *ToolCall) bool {
	bare := stripHostNamespace(tc.Name)
	if bare == "run_checks" || strings.HasSuffix(bare, "_run_checks") {
		return true
	}
	if bare == "apply_edits" || strings.HasSuffix(bare, "_apply_edits") {
		cmd, _ := extractApplyEditsVerify(tc.Args)
		return cmd != ""
	}
	if bare == "call_mcp_tool" {
		mcpTool := stripHostNamespace(firstNonEmptyStr(tc.Args, "ToolName", "toolName"))
		if mcpTool == "run_checks" || strings.HasSuffix(mcpTool, "_run_checks") {
			return true
		}
		if mcpTool == "apply_edits" || strings.HasSuffix(mcpTool, "_apply_edits") {
			mcpArgs := wrappedMCPArgs(tc.Args)
			cmd, _ := extractApplyEditsVerify(mcpArgs)
			return cmd != ""
		}
	}
	return false
}

// A requested ID, a parent link and a successful result alone do not identify
// the caller. Require the host's direct conversation and a matching receipt.
func successfulResumeOwner(q store.Q, c Call) identity.ConvID {
	owner := identity.SanitizeConvID(identity.ExtractBag(c.Raw).ConversationID)
	if owner == "" || c.Result == nil || c.Result.IsError || (c.Result.ExitCode != nil && *c.Result.ExitCode != 0) {
		return ""
	}
	var receipt struct {
		SessionID         string
		ReadOnly          bool
		SessionCheckpoint *struct{}
	}
	if json.Unmarshal([]byte(c.Result.Output), &receipt) != nil || receipt.ReadOnly || receipt.SessionCheckpoint == nil || receipt.SessionID != string(owner) {
		return ""
	}
	args := c.Tool.Args
	if stripHostNamespace(c.Tool.Name) == "call_mcp_tool" {
		args = wrappedMCPArgs(c.Tool.Args)
		if args == nil {
			return ""
		}
	}
	if sid := firstNonEmptyStr(args, "sessionId"); sid != "" && sid != string(owner) {
		return ""
	}
	sw, bound, err := store.GetMeta(q, store.KeySessionWorkspace(owner))
	if err != nil || c.Cwd == "" || (bound && !store.SameWorktree(sw.Dir(), string(c.Cwd))) {
		return ""
	}
	if cwd := firstNonEmptyStr(args, "cwd"); cwd != "" && !store.SameWorktree(cwd, string(c.Cwd)) {
		return ""
	}
	return owner
}

func extractInvalidationTargets(tc *ToolCall, cwd string, result *ToolResult) ([]pathutil.Abs, bool) {
	bare := stripHostNamespace(tc.Name)
	lower := strings.ToLower(bare)
	args := tc.Args
	mcpName := bare
	if bare == "call_mcp_tool" {
		mcpName = stripHostNamespace(firstNonEmptyStr(args, "ToolName", "toolName"))
		args = wrappedMCPArgs(args)
	}
	var paths []pathutil.Abs
	addPath := func(raw, base string) {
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
		addPath(cleanHookPath(p), cwd)

	case lower == "apply_patch":
		if patchText, ok := args["input"].(string); ok {
			for _, m := range applyPatchPathRE.FindAllStringSubmatch(patchText, -1) {
				if len(m) > 1 {
					addPath(cleanHookPath(m[1]), cwd)
				}
			}
		}

	case mcpName == "apply_edits" || strings.HasSuffix(mcpName, "_apply_edits"):
		if dry, _ := args["dryRun"].(bool); dry {
			return nil, false
		}
		editCwd := firstNonEmptyStr(args, "cwd")
		if editCwd != "" && !filepath.IsAbs(editCwd) {
			editCwd = filepath.Join(cwd, editCwd)
		}
		entries := extractEditEntries(args["edits"])
		var output string
		if result != nil {
			output = result.Output
		}
		if rec, ok := edit.ParseReceipt(output); ok {
			if rec.DryRun {
				return nil, false
			}
			// Only a complete success count can account for rows clipped from the reply.
			clipped := len(rec.Applied) < len(entries) &&
				strings.HasPrefix(strings.TrimSpace(output), fmt.Sprintf("Applied edits to %d file(s):", len(entries)))
			if !clipped {
				for _, file := range rec.Applied {
					addPath(file.Path, editCwd)
				}
				return paths, false
			}
		}
		for _, e := range entries {
			addPath(cleanHookPath(firstNonEmptyStr(e, "path")), editCwd)
		}

	case mcpName == "ctx_resume" || strings.HasSuffix(mcpName, "_ctx_resume"):
		if args["seq"] == nil {
			return nil, true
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

func wrappedMCPArgs(args map[string]any) map[string]any {
	if inner := parseMaybeJSONMap(args["Arguments"]); inner != nil {
		return inner
	}
	return parseMaybeJSONMap(args["arguments"])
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

func extractRunCommandLine(args map[string]any) string {
	if args == nil {
		return ""
	}
	for _, k := range []string{"CommandLine", "commandLine", "command", "cmd"} {
		if s, ok := args[k].(string); ok && strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}
