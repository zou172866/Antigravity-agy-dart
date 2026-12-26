package hooks

import (
	"agy-dart/internal/lazyre"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"agy-dart/internal/checkid"
	"agy-dart/internal/config"
	"agy-dart/internal/edit"
	"agy-dart/internal/handoff"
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

	return Emit(PostToolVerdict{})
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
		if inner := parseMaybeJSONMap(c.Tool.Args["Arguments"]); inner != nil {
			toolArgs = inner
		} else if inner := parseMaybeJSONMap(c.Tool.Args["arguments"]); inner != nil {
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
			byName := make(map[string][]store.BatchCheckItem, len(batchCmds))
			for i, bc := range batchCmds {
				name := strings.TrimSpace(bc.Name)
				if name == "" {
					name = fmt.Sprintf("check-%d", i+1)
				}
				byName[name] = append(byName[name], bc)
			}
			for _, b := range bound {
				var item store.BatchCheckItem
				matchedByName := false
				if q := byName[b.Name]; len(q) > 0 {
					for qi, cand := range q {
						candKey := checkid.CheckDirectoryKey(cand.Cwd, worktree)
						if (b.Command == "" || cand.Command == b.Command) && (!b.CwdBound || candKey == b.CwdKey) {
							item = cand
							byName[b.Name] = append(q[:qi], q[qi+1:]...)
							matchedByName = true
							break
						}
					}
				}
				if !matchedByName {
					item = store.BatchCheckItem{Name: b.Name, Command: b.Command, Cwd: verifyCwd}
					if b.CwdBound {
						for _, bc := range batchCmds {
							if (b.Command == "" || bc.Command == b.Command) && checkid.CheckDirectoryKey(bc.Cwd, worktree) == b.CwdKey {
								item.Cwd = bc.Cwd
								if item.Command == "" {
									item.Command = bc.Command
								}
								break
							}
						}
					}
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
		isFullHeaderPass := hasChecksHeader &&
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
		if isFullHeaderPass && len(passedCmds) == 0 {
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
	var restoreLegacy store.LegacyRestoreFn
	if !timedOut {
		if cp, cpErr := db.CheckpointRaw(c.ID.Session); cpErr == nil && store.HasLegacyChecks(cp, true) {
			var env config.Env
			if rt != nil {
				env = rt.Env
			}
			roots, includeDefault, lookupEnv := envBrainRootsAndDefault(env, inferBrainRootsFromTranscriptPath(c.Transcript, c.ID.Direct))
			restoreLegacy = handoff.LegacyCheckEvidence(identity.ConvID(c.ID.Session), cp, handoff.LegacyCheckEvidenceOptions{
				ForRetry:            true,
				RetryCallID:         c.Tool.ToolUseID,
				TranscriptPath:      c.Transcript,
				BrainRoots:          roots,
				IncludeDefaultRoots: includeDefault,
				LookupEnv:           lookupEnv,
			})
		}
	}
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
		RestoreLegacy:       restoreLegacy,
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
	if tc == nil {
		return false
	}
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
			mcpArgs := parseMaybeJSONMap(tc.Args["Arguments"])
			if mcpArgs == nil {
				mcpArgs = parseMaybeJSONMap(tc.Args["arguments"])
			}
			cmd, _ := extractApplyEditsVerify(mcpArgs)
			return cmd != ""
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
