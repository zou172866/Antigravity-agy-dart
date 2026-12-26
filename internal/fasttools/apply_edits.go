package fasttools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"agy-dart/internal/checkid"
	"agy-dart/internal/edit"
	"agy-dart/internal/filters"
	"agy-dart/internal/identity"
	"agy-dart/internal/mcp"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/sandbox"
	"agy-dart/internal/security"
	"agy-dart/internal/store"
	"agy-dart/internal/utf8cap"
)

const hostCorruptionMsg = "Error [HOST_SERIALIZATION_CORRUPTION]: 'edits' must be a non-empty array of file edit objects, " +
	"but arrived empty or with corrupted non-object elements (known Antigravity call_mcp_tool nested-array serialization bug). " +
	"Do NOT retry apply_edits in this turn — immediately fall back to built-in parallel edit_file / write_file calls."

type applyEditsArgs struct {
	Cwd              string                 `json:"cwd"`
	Edits            mcp.HostArray[editArg] `json:"edits"`
	DryRun           bool                   `json:"dryRun"`
	BestEffort       bool                   `json:"bestEffort"`
	Diff             bool                   `json:"diff"`
	Verify           json.RawMessage        `json:"verify"`
	VerifyTimeoutSec *int                   `json:"verifyTimeoutSec"`
	MaxVerifyChars   *int                   `json:"maxVerifyChars"`
}

type editArg struct {
	Path      string    `json:"path"`
	Hunks     []hunkArg `json:"hunks"`
	Create    *string   `json:"create"`
	Overwrite bool      `json:"overwrite"`
}

type hunkArg struct {
	Target      string `json:"target"`
	Replacement string `json:"replacement"`
	StartLine   int    `json:"startLine"`
	EndLine     int    `json:"endLine"`
	ReplaceAll  bool   `json:"replaceAll"`
	conflictErr string
}

func (h *hunkArg) UnmarshalJSON(data []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	pickString := func(keys ...string) (val string, present bool, errMsg string) {
		var firstKey string
		for _, k := range keys {
			rm, ok := raw[k]
			if !ok || strings.TrimSpace(string(rm)) == "null" {
				continue
			}
			var s string
			if err := json.Unmarshal(rm, &s); err != nil {
				return "", false, fmt.Sprintf("field %q must be a string", k)
			}
			if !present {
				val = s
				present = true
				firstKey = k
			} else if s != val {
				return "", false, fmt.Sprintf("conflicting hunk fields %q and %q disagree", firstKey, k)
			}
		}
		return val, present, ""
	}

	targetVal, _, tErr := pickString("target", "oldText", "old_string")
	if tErr != "" {
		h.conflictErr = tErr
		return nil
	}
	replVal, _, rErr := pickString("replacement", "newText", "new_string")
	if rErr != "" {
		h.conflictErr = rErr
		return nil
	}
	h.Target = targetVal
	h.Replacement = replVal

	if rm, ok := raw["startLine"]; ok && strings.TrimSpace(string(rm)) != "null" {
		if err := json.Unmarshal(rm, &h.StartLine); err != nil {
			h.conflictErr = fmt.Sprintf("invalid startLine: %v", err)
			return nil
		}
	}
	if rm, ok := raw["endLine"]; ok && strings.TrimSpace(string(rm)) != "null" {
		if err := json.Unmarshal(rm, &h.EndLine); err != nil {
			h.conflictErr = fmt.Sprintf("invalid endLine: %v", err)
			return nil
		}
	}
	if rm, ok := raw["replaceAll"]; ok && strings.TrimSpace(string(rm)) != "null" {
		if err := json.Unmarshal(rm, &h.ReplaceAll); err != nil {
			h.conflictErr = fmt.Sprintf("invalid replaceAll: %v", err)
			return nil
		}
	}
	return nil
}

type verifySpec struct {
	Command    string `json:"command"`
	Cwd        string `json:"cwd"`
	TimeoutSec *int   `json:"timeoutSec"`
}

func parseVerifySpec(raw json.RawMessage) (*verifySpec, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return nil, nil
	}
	if trimmed[0] == '"' {
		var cmd string
		if err := json.Unmarshal(raw, &cmd); err != nil {
			return nil, fmt.Errorf("Validation failed (0 files modified): 'verify' must be a command string or an object.")
		}
		if strings.TrimSpace(cmd) == "" {
			return nil, nil
		}
		return &verifySpec{Command: cmd}, nil
	}
	if trimmed[0] == '{' {
		var spec verifySpec
		if err := json.Unmarshal(raw, &spec); err != nil {
			return nil, fmt.Errorf("Validation failed (0 files modified): 'verify' must be a command string or an object.")
		}
		if strings.TrimSpace(spec.Command) == "" {
			return nil, fmt.Errorf("Validation failed (0 files modified): 'verify.command' must be a non-empty string.")
		}
		return &spec, nil
	}
	return nil, fmt.Errorf("Validation failed (0 files modified): 'verify' must be a command string or an object.")
}

func newApplyEditsTool(d Deps) mcp.Tool {
	return mcp.Tool{
		Name:        "apply_edits",
		Description: "Atomic edits+verify (cwd; bestEffort, diff; verify<=7500)",
		Schema:      applyEditsSchema(),
		Timeout:     d.Budget,
		Call: func(ctx context.Context, c mcp.Call) mcp.Reply {
			return runApplyEdits(ctx, d, c)
		},
	}
}

func runApplyEdits(ctx context.Context, d Deps, c mcp.Call) mcp.Reply {
	callDeadline := time.Now().Add(d.Budget)

	var args applyEditsArgs
	if err := json.Unmarshal(c.Args, &args); err != nil {
		if errors.Is(err, mcp.ErrHostCorruption) {
			return mcp.Errorf("%s", hostCorruptionMsg)
		}
		return mcp.Errorf("Error: invalid apply_edits arguments (%v).", err)
	}
	if len(args.Edits) == 0 {
		return mcp.Errorf("%s", hostCorruptionMsg)
	}
	if len(args.Edits) > 50 {
		return mcp.Errorf("Error: 'edits' supports at most 50 file entries per call.")
	}

	vSpec, err := parseVerifySpec(args.Verify)
	if err != nil {
		return mcp.Errorf("%s", err.Error())
	}

	root, _, err := d.resolveWorkspace(ctx, c, args.Cwd, true)
	if err != nil {
		return mcp.Errorf("Validation failed (0 files modified): %v", err)
	}
	if pathutil.InsideInstalledPlugin(root.Real()) {
		return mcp.Errorf("Validation failed (0 files modified): writes to protected plugin directory (%s) are forbidden.", root.Real())
	}

	cfg := d.currentConfigFor(string(root.Logical()))
	denySensitive := denySensitiveFor(cfg)
	domainEdits := make([]edit.Edit, 0, len(args.Edits))
	for _, ed := range args.Edits {
		for hi, h := range ed.Hunks {
			if h.conflictErr != "" {
				label := strings.TrimSpace(ed.Path)
				if label == "" {
					label = "<entry>"
				}
				return mcp.Errorf("Validation failed (0 files modified): %s hunk #%d: %s", label, hi+1, h.conflictErr)
			}
		}
		if denySensitive && strings.TrimSpace(ed.Path) != "" {
			if sp, spErr := root.ResolveSafe(ed.Path); spErr == nil {
				if security.IsSensitivePath(sp.Rel()) || security.IsSensitivePath(string(sp.Real())) {
					return mcp.Errorf("Validation failed (0 files modified):\n- %s: blocked sensitive file because %s", sp.Rel(), cfg.SensitiveFileGuardReason())
				}
			} else if security.IsSensitivePath(ed.Path) {
				return mcp.Errorf("Validation failed (0 files modified):\n- %s: blocked sensitive file because %s", ed.Path, cfg.SensitiveFileGuardReason())
			}
		}
		hunks := make([]edit.Hunk, len(ed.Hunks))
		for i, h := range ed.Hunks {
			hunks[i] = edit.Hunk{
				Target:      h.Target,
				Replacement: h.Replacement,
				StartLine:   h.StartLine,
				EndLine:     h.EndLine,
				ReplaceAll:  h.ReplaceAll,
			}
		}
		domainEdits = append(domainEdits, edit.Edit{
			Path:      ed.Path,
			Hunks:     hunks,
			Create:    ed.Create,
			Overwrite: ed.Overwrite,
		})
	}

	var preResolvedVerifyDir pathutil.Abs
	var preResolvedVerifyRel string
	if vSpec != nil {
		vDir, vRel, vErr := resolveApplyEditsVerifyDir(root, vSpec.Cwd)
		if vErr != nil {
			return mcp.Errorf("Validation failed (0 files modified): %s", vErr.Error())
		}
		preResolvedVerifyDir = vDir
		preResolvedVerifyRel = vRel
	}

	plan, prepErrs := edit.Prepare(root, domainEdits)
	if len(prepErrs) > 0 && (!args.BestEffort || len(plan.Files) == 0) {
		prefix := "Atomic edit aborted (0 files modified):"
		if args.BestEffort {
			prefix = "Edit aborted (0 files modified):"
		}
		var b strings.Builder
		b.WriteString(prefix)
		for _, pe := range prepErrs {
			b.WriteString("\n- ")
			b.WriteString(pe.Error())
		}
		return mcp.Errorf("%s", b.String())
	}

	mode := edit.ModeAtomic
	if args.DryRun {
		mode = edit.ModeDryRun
	} else if args.BestEffort {
		mode = edit.ModeBestEffort
	}

	receipt := edit.Commit(plan, mode)
	receiptText := receipt.Markdown()
	isErr := receipt.Aborted || len(receipt.RolledBack) > 0 || (args.BestEffort && len(receipt.Errors) > 0)

	var appliedPaths []string
	var absPaths []pathutil.Abs
	if !args.DryRun && len(receipt.Applied) > 0 {
		for _, a := range receipt.Applied {
			appliedPaths = append(appliedPaths, a.Path)
			if sp, spErr := root.ResolveSafe(a.Path); spErr == nil {
				absPaths = append(absPaths, sp.Real())
			}
		}
		if d.Pool != nil && len(absPaths) > 0 {
			_ = d.Pool.Invalidate(root.Real(), absPaths)
		}
		if d.Cache != nil {
			d.Cache.Clear()
		}
		if d.Store != nil && len(absPaths) > 0 {
			if db, dbErr := d.Store(); dbErr == nil && db != nil {
				_, _ = db.DeleteOutline(absPaths)
			}
		}
		for _, ap := range absPaths {
			invalidateFileL1(string(ap))
		}
	}

	sessID := d.sessionID(c, root)
	if !args.DryRun && len(appliedPaths) > 0 {
		d.recordModifiedFiles(sessID, appliedPaths, string(root.Real()), "apply_edits")
	}

	sections := []string{receiptText}
	var verifyOut *applyEditsVerifyOutput

	if !args.DryRun && vSpec != nil {
		if len(receipt.Errors) > 0 || len(receipt.RolledBack) > 0 {
			sections = append(sections, "Verify skipped because failed file(s) remain; fix only the failed file(s) and re-run verify.")
		} else {
			vo, vErr := runApplyEditsVerify(ctx, d, root, preResolvedVerifyDir, preResolvedVerifyRel, sessID, vSpec, args.VerifyTimeoutSec, args.MaxVerifyChars, callDeadline)
			if vErr != nil {
				sections = append(sections, vErr.Error())
				isErr = true
			} else if vo != nil {
				verifyOut = vo
				sections = append(sections, vo.section)
			}
		}
	}

	var diffBlocks []string
	if args.Diff && len(plan.Files) > 0 {
		appliedSet := make(map[string]bool, len(receipt.Applied))
		for _, a := range receipt.Applied {
			appliedSet[a.Path] = true
		}
		for _, pf := range plan.Files {
			if len(appliedSet) > 0 && !appliedSet[pf.RelPath] {
				continue
			}
			if ud := edit.BuildUnifiedDiff(pf); ud != "" {
				diffBlocks = append(diffBlocks, ud)
			}
		}
	}

	return mcp.Fitted(func(b utf8cap.Budget) mcp.Payload {
		text := fitApplyEditsResponse(ctx, d, root, sessID, receiptText, sections, verifyOut, diffBlocks, b, denySensitive)
		d.recordEvent(store.Event{
			SessionID:     sessID,
			Worktree:      string(root.Real()),
			Kind:          "fast_edit",
			Tool:          "apply_edits",
			Path:          utf8cap.Truncate(strings.Join(appliedPaths, ", "), 120),
			OK:            !isErr,
			Bytes:         0,
			SandboxBytes:  0,
			ReturnedBytes: len(text),
		})
		return mcp.Payload{Text: text, IsError: isErr}
	})
}

func allowOutsideVerifyCwd() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("AGY_DART_ALLOW_OUTSIDE_VERIFY_CWD"))) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func resolveApplyEditsVerifyDir(root pathutil.ConfirmedRoot, verifyCwd string) (pathutil.Abs, string, error) {
	trimmed := strings.TrimSpace(verifyCwd)
	if trimmed == "" {
		return root.Real(), "", nil
	}
	if !allowOutsideVerifyCwd() {
		sp, err := root.ResolveSafe(trimmed)
		if err != nil {
			return "", "", fmt.Errorf("verify.cwd %q must stay inside workspace root (%v; set AGY_DART_ALLOW_OUTSIDE_VERIFY_CWD=1 to override)", verifyCwd, err)
		}
		st, sErr := os.Stat(string(sp.Real()))
		if sErr != nil || !st.IsDir() {
			return "", "", fmt.Errorf("verify.cwd is not an existing directory: %s", sp.Real())
		}
		return sp.Real(), sp.Rel(), nil
	}
	resolved, err := pathutil.Resolve(string(root.Real()), trimmed)
	if err != nil {
		return "", "", fmt.Errorf("invalid verify.cwd %q (%v)", verifyCwd, err)
	}
	st, sErr := os.Stat(string(resolved))
	if sErr != nil || !st.IsDir() {
		return "", "", fmt.Errorf("verify.cwd is not an existing directory: %s", resolved)
	}
	rel := ""
	if sp, spErr := root.ResolveSafe(trimmed); spErr == nil {
		rel = sp.Rel()
	}
	return resolved, rel, nil
}

type applyEditsVerifyOutput struct {
	section        string
	fitSection     func(int) string
	fullArchive    string
	rawCombined    string
	verifyRel      string
	truncated      bool
	partialArchive bool
	failed         bool
	timedOut       bool
	notRunNotice   bool
}

func fitApplyEditsResponse(
	ctx context.Context,
	d Deps,
	root pathutil.ConfirmedRoot,
	sessID identity.SessionID,
	receiptText string,
	sections []string,
	verifyOut *applyEditsVerifyOutput,
	diffBlocks []string,
	b utf8cap.Budget,
	denySensitive bool,
) string {
	limit := int(b)
	if limit <= 0 || defaultInlineCap < limit {
		limit = defaultInlineCap
	}

	if verifyOut == nil || verifyOut.notRunNotice {
		text := fitSectionsWaterFill(sections, limit, utf8cap.Budget(limit), "\n\n")
		if len(diffBlocks) > 0 {
			text = appendDiffBlocksWithinBudget(text, diffBlocks, limit)
		}
		return text
	}

	text := receiptText
	verifyAvail := limit - utf8cap.EscapedLen(text) - 2
	verifyStr := verifyOut.section
	wasTruncated := verifyOut.truncated || utf8cap.EscapedLen(verifyStr) > verifyAvail

	hyd := ""
	if verifyOut.failed && !verifyOut.timedOut && !wasTruncated {
		hydBudget := verifyAvail - utf8cap.EscapedLen(verifyStr) - 2
		if hydBudget >= 140 {
			hyd = filters.HydrateErrorContext(verifyOut.rawCombined, root, verifyOut.verifyRel, hydBudget, denySensitive)
		}
	}

	archiveFooter := ""
	if wasTruncated && d.Store != nil {
		if f, ok := archiveOverflowToStoreWithMode(ctx, d, root, sessID, "apply_edits_verify", verifyOut.fullArchive, verifyOut.partialArchive); ok {
			archiveFooter = f
		}
	}

	if verifyAvail > 0 {
		reserve := utf8cap.EscapedLen(archiveFooter)
		if hyd != "" && utf8cap.EscapedLen(verifyStr)+2+utf8cap.EscapedLen(hyd)+reserve <= verifyAvail {
			verifyStr += "\n\n" + hyd
		}
		if reserve > 0 && reserve < verifyAvail {
			targetBudget := verifyAvail - reserve
			if utf8cap.EscapedLen(verifyStr) > targetBudget {
				if verifyOut.fitSection != nil {
					verifyStr = verifyOut.fitSection(targetBudget)
				}
				if utf8cap.EscapedLen(verifyStr) > targetBudget {
					verifyStr = utf8cap.TruncateEscaped(verifyStr, utf8cap.Budget(targetBudget))
				}
			}
			verifyStr += archiveFooter
		} else if utf8cap.EscapedLen(verifyStr) > verifyAvail {
			if verifyOut.fitSection != nil {
				verifyStr = verifyOut.fitSection(verifyAvail)
			}
			if utf8cap.EscapedLen(verifyStr) > verifyAvail {
				verifyStr = utf8cap.TruncateEscaped(verifyStr, utf8cap.Budget(verifyAvail))
			}
		}
		text += "\n\n" + verifyStr
	}

	if verifyOut.failed && !verifyOut.timedOut && hyd == "" {
		hydBudget := limit - utf8cap.EscapedLen(text) - 2
		if hydBudget >= 140 {
			if h := filters.HydrateErrorContext(verifyOut.rawCombined, root, verifyOut.verifyRel, hydBudget, denySensitive); h != "" {
				if archiveFooter != "" && strings.HasSuffix(text, archiveFooter) {
					base := strings.TrimSuffix(text, archiveFooter)
					text = appendArchiveFooterWithinBudget(base+"\n\n"+h, archiveFooter, limit)
				} else {
					text += "\n\n" + h
				}
			}
		}
	}

	if len(diffBlocks) > 0 {
		text = appendDiffBlocksWithinBudget(text, diffBlocks, limit)
	}
	if utf8cap.EscapedLen(text) > int(b) {
		text = utf8cap.TruncateEscaped(text, b)
	}
	return text
}

func appendDiffBlocksWithinBudget(text string, diffBlocks []string, limit int) string {
	rem := limit - utf8cap.EscapedLen(text)
	header := "\n\n## Diffs"
	if rem < utf8cap.EscapedLen(header)+40 {
		return text
	}
	var out strings.Builder
	out.WriteString(text)
	out.WriteString(header)
	rem -= utf8cap.EscapedLen(header)
	for _, db := range diffBlocks {
		entry := "\n" + db
		cost := utf8cap.EscapedLen(entry)
		if cost <= rem {
			out.WriteString(entry)
			rem -= cost
			continue
		}
		if rem >= 60 {
			marker := "\n... [diff truncated]"
			avail := rem - utf8cap.EscapedLen(marker)
			if avail > 20 {
				out.WriteString(utf8cap.TruncateEscaped(entry, utf8cap.Budget(avail)))
				out.WriteString(marker)
			}
		}
		break
	}
	return out.String()
}

func runApplyEditsVerify(
	ctx context.Context,
	d Deps,
	root pathutil.ConfirmedRoot,
	verifyDir pathutil.Abs,
	verifyRel string,
	sessID identity.SessionID,
	spec *verifySpec,
	topTimeoutSec *int,
	maxVerifyCharsPtr *int,
	callDeadline time.Time,
) (*applyEditsVerifyOutput, error) {
	remaining := time.Until(callDeadline)
	if remaining < 500*time.Millisecond {
		msg := fmt.Sprintf("Verify [NOT RUN: %ds MCP call budget exhausted] `%s`", int(d.Budget.Seconds()), spec.Command)
		return &applyEditsVerifyOutput{section: msg, notRunNotice: true}, nil
	}

	if verifyDir == "" {
		var err error
		verifyDir, verifyRel, err = resolveApplyEditsVerifyDir(root, spec.Cwd)
		if err != nil {
			return nil, fmt.Errorf("Verify failed: %v", err)
		}
	}

	reqTimeoutSec := clampIntPtr(spec.TimeoutSec, clampIntPtr(topTimeoutSec, 60, 1, defaultCallBudgetS), 1, defaultCallBudgetS)
	timeout := time.Duration(reqTimeoutSec) * time.Second
	if remaining < timeout {
		timeout = remaining
	}
	if timeout < 100*time.Millisecond {
		timeout = 100 * time.Millisecond
	}

	maxVerifyChars := clampIntPtr(maxVerifyCharsPtr, 4000, 300, 7500)

	checkEnv := sandbox.BuildNonInteractiveCheckEnv(nil)
	out, execErr := sandbox.ShellExecWithEnv(ctx, spec.Command, verifyDir, timeout, checkEnv)
	if d.Cache != nil {
		d.Cache.Clear()
	}

	isSpawnErr := execErr != nil && !out.TimedOut && out.ExitCode == 0
	status := "PASS"
	outcome := "pass"
	failed := false
	if out.TimedOut {
		status = "TIMEOUT"
		outcome = "timeout"
		failed = true
	} else if isSpawnErr {
		status = "ERROR (spawn)"
		outcome = "fail"
		failed = true
	} else if !out.OK || out.ExitCode != 0 {
		status = fmt.Sprintf("FAIL (%s)", filters.FormatExitFailureLabel(out.ExitCode, out.Signal))
		outcome = "fail"
		failed = true
	}

	combined := combineCheckInlineOutput(out)
	archiveCombined, partialArchive := combineCheckFullOutput(out)
	if isSpawnErr {
		spawnMsg := fmt.Sprintf("spawn error: %v", execErr)
		if strings.TrimSpace(combined) == "" {
			combined = spawnMsg
		} else {
			combined = spawnMsg + "\n" + combined
		}
		if strings.TrimSpace(archiveCombined) == "" {
			archiveCombined = spawnMsg
		} else {
			archiveCombined = spawnMsg + "\n" + archiveCombined
		}
	}
	cleanCombined := filters.StripANSIAndProgress(combined)
	redactedCombined, _ := security.Redact(cleanCombined)
	cleanArchive := filters.StripANSIAndProgress(archiveCombined)
	redactedArchive, _ := security.Redact(cleanArchive)
	var body string
	truncated := out.Truncated || partialArchive
	if out.ExitCode == 0 && !out.TimedOut && !isSpawnErr {
		var passTrunc bool
		body, passTrunc = formatPassingCheckOutput(spec.Command, redactedCombined, out.ExitCode, maxVerifyChars, maxVerifyChars)
		if passTrunc {
			truncated = true
		}
	} else {
		if filters.HasTapDirective(redactedCombined) {
			body = fitCompactFailure(redactedCombined, maxVerifyChars, maxVerifyChars)
			if body != redactedCombined {
				truncated = true
			}
		} else if compacted, compTrunc := filters.CompactFailureWithErrorAnchors(redactedCombined, maxVerifyChars); compacted != "" {
			body = compacted
			if compTrunc {
				truncated = true
			}
		} else if redactedCombined != "" {
			body = fitCompactFailure(redactedCombined, maxVerifyChars, maxVerifyChars)
			if body != redactedCombined {
				truncated = true
			}
		}
	}
	if utf8cap.EscapedLen(redactedArchive) > utf8cap.EscapedLen(body) && utf8cap.EscapedLen(redactedCombined) > maxVerifyChars {
		truncated = true
	}
	if strings.TrimSpace(body) == "" {
		body = "(no output)"
	}
	body, _ = security.Redact(body)

	diagSuffix := ""
	if out.TimedOut {
		if watchHint := filters.DetectWatchModeHint(spec.Command); watchHint != "" {
			diagSuffix = "\n" + watchHint
			body = strings.TrimRight(body, "\n") + diagSuffix
		}
	} else if failed {
		if crashNote := filters.CrashDiagnosticNote(out.ExitCode, out.Signal); crashNote != "" {
			diagSuffix = "\n" + crashNote
			body = strings.TrimRight(body, "\n") + diagSuffix
		}
	}

	exitCode := out.ExitCode
	passed := outcome == "pass"
	d.recordVerification(sessID, store.Verification{
		Kind:           inferVerifyKind(spec.Command),
		Command:        spec.Command,
		ExitCode:       &exitCode,
		Passed:         &passed,
		Outcome:        outcome,
		TimedOut:       out.TimedOut,
		Summary:        fmt.Sprintf("Verify [%s in %dms]", status, out.Elapsed.Milliseconds()),
		FailureExcerpt: body,
		Worktree:       string(root.Real()),
		Cwd:            string(verifyDir),
	})

	cmdEcho := strings.ReplaceAll(strings.ReplaceAll(spec.Command, "\r", " "), "\n", " ")
	truncNotice := ""
	if out.Truncated {
		truncNotice = "[middle process output omitted]\n"
	}
	prefix := fmt.Sprintf("Verify [%s in %dms] `%s`:\n%s", status, out.Elapsed.Milliseconds(), cmdEcho, truncNotice)
	section := prefix + body
	fullArchive := fmt.Sprintf("Verify [%s in %dms] `%s`:\n%s", status, out.Elapsed.Milliseconds(), cmdEcho, redactedArchive)
	fitSection := func(alloc int) string {
		rem := alloc - utf8cap.EscapedLen(prefix) - utf8cap.EscapedLen(diagSuffix)
		if rem <= 0 {
			return utf8cap.TruncateEscaped(prefix, utf8cap.Budget(alloc))
		}
		charLim := maxVerifyChars
		if rem < charLim {
			charLim = rem
		}
		var fitted string
		if out.ExitCode == 0 && !out.TimedOut && !isSpawnErr {
			fitted, _ = formatPassingCheckOutput(spec.Command, redactedCombined, out.ExitCode, rem, charLim)
		} else {
			fitted = fitCompactFailure(redactedCombined, charLim, rem)
		}
		fitted, _ = security.Redact(fitted)
		if strings.TrimSpace(fitted) == "" {
			fitted = "(no output)"
		}
		return prefix + strings.TrimRight(fitted, "\n") + diagSuffix
	}
	return &applyEditsVerifyOutput{
		section:        section,
		fitSection:     fitSection,
		fullArchive:    fullArchive,
		rawCombined:    redactedArchive,
		verifyRel:      verifyRel,
		truncated:      truncated,
		partialArchive: partialArchive,
		failed:         failed,
		timedOut:       out.TimedOut,
	}, nil
}

func inferVerifyKind(cmd string) string {
	return checkid.ClassifyVerificationKind(cmd)
}
