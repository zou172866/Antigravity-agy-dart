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

	sections := []string{receipt.Markdown()}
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

	return d.eventReply(c, store.Event{
		SessionID: sessID,
		Worktree:  string(root.Real()),
		Kind:      "fast_edit",
		Tool:      "apply_edits",
		Path:      utf8cap.Truncate(strings.Join(appliedPaths, ", "), 120),
		OK:        !isErr,
	}, func(b utf8cap.Budget) mcp.Payload {
		text := fitApplyEditsResponse(ctx, d, root, sessID, sections, verifyOut, diffBlocks, b, denySensitive)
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
	sections []string,
	verifyOut *applyEditsVerifyOutput,
	diffBlocks []string,
	b utf8cap.Budget,
	denySensitive bool,
) string {
	limit := sectionLimit(defaultInlineCap, b)

	const sep = "\n\n"
	var fits []func(int) string
	var footer string
	if verifyOut != nil && !verifyOut.notRunNotice {
		fits = []func(int) string{nil, verifyOut.fitSection}
		// File rows and verification share the response. Keep both recoverable if either is clipped.
		if d.Store != nil && (verifyOut.truncated ||
			utf8cap.EscapedLen(sections[0])+utf8cap.EscapedLen(sep)+utf8cap.EscapedLen(verifyOut.section) > limit) {
			footer, _ = archiveOverflowToStoreWithMode(ctx, d, root, sessID, "apply_edits_verify", verifyOut.fullArchive+sep+sections[0], verifyOut.partialArchive)
		}
	}
	available := limit - utf8cap.EscapedLen(footer)
	if available <= 0 {
		footer, available = "", limit
	}
	text := fitSectionsWaterFillCustom(sections, fits, available, b, sep)
	if verifyOut != nil && verifyOut.failed && !verifyOut.timedOut {
		remaining := available - utf8cap.EscapedLen(text) - utf8cap.EscapedLen(sep)
		if h := filters.HydrateErrorContext(verifyOut.rawCombined, root, verifyOut.verifyRel, remaining, denySensitive); h != "" {
			text += sep + h
		}
	}
	text += footer
	if len(diffBlocks) > 0 {
		text = appendDiffBlocksWithinBudget(text, diffBlocks, limit)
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
	timeout := min(time.Duration(reqTimeoutSec)*time.Second, remaining)

	maxVerifyChars := clampIntPtr(maxVerifyCharsPtr, 4000, 300, 7500)

	checkEnv := sandbox.BuildNonInteractiveCheckEnv(nil)
	out, execErr := sandbox.ShellExecWithEnv(ctx, spec.Command, verifyDir, timeout, checkEnv)
	if d.Cache != nil {
		d.Cache.Clear()
	}

	isSpawnErr := execErr != nil && !out.TimedOut && out.ExitCode == 0
	var spawnMsg string
	status := "PASS"
	outcome := "pass"
	if out.TimedOut {
		status = "TIMEOUT"
		outcome = "timeout"
	} else if isSpawnErr {
		status = "ERROR (spawn)"
		spawnMsg = fmt.Sprintf("spawn error: %v", execErr)
		outcome = "fail"
	} else if !out.OK || out.ExitCode != 0 {
		status = fmt.Sprintf("FAIL (%s)", filters.FormatExitFailureLabel(out.ExitCode, out.Signal))
		outcome = "fail"
	}

	passed := outcome == "pass"
	redactedCombined, redactedArchive, partialArchive, _ := prepareCheckOutput(out, spawnMsg)
	usePassFormat := out.ExitCode == 0 && !out.TimedOut && !isSpawnErr
	var body string
	truncated := partialArchive
	if usePassFormat {
		var passTrunc bool
		body, passTrunc = formatPassingCheckOutput(spec.Command, redactedCombined, out.ExitCode, maxVerifyChars, maxVerifyChars)
		truncated = truncated || passTrunc
	} else if redactedCombined != "" {
		var compTrunc bool
		body, compTrunc = formatCompactFailure(redactedCombined, maxVerifyChars, maxVerifyChars)
		truncated = truncated || compTrunc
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
	} else if !passed {
		if crashNote := filters.CrashDiagnosticNote(out.ExitCode, out.Signal); crashNote != "" {
			diagSuffix = "\n" + crashNote
			body = strings.TrimRight(body, "\n") + diagSuffix
		}
	}

	exitCode := out.ExitCode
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
	heading := fmt.Sprintf("Verify [%s in %dms] `%s`:\n", status, out.Elapsed.Milliseconds(), cmdEcho)
	prefix := heading + truncNotice
	section := prefix + body
	fullArchive := heading + redactedArchive
	fitSection := func(alloc int) string {
		rem := alloc - utf8cap.EscapedLen(prefix) - utf8cap.EscapedLen(diagSuffix)
		if rem <= 0 {
			return utf8cap.TruncateEscaped(prefix, utf8cap.Budget(alloc))
		}
		charLim := min(maxVerifyChars, rem)
		var fitted string
		if usePassFormat {
			fitted, _ = formatPassingCheckOutput(spec.Command, redactedCombined, out.ExitCode, rem, charLim)
		} else {
			fitted = fitCompactFailure(redactedCombined, charLim, rem)
		}
		fitted, _ = security.Redact(fitted)
		if strings.TrimSpace(fitted) == "" {
			fitted = "(no output)"
		}
		if len(fitted) > rem || utf8cap.EscapedLen(fitted) > rem {
			fitted = fitToolText(fitted, charLim, rem, !usePassFormat, false)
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
		failed:         !passed,
		timedOut:       out.TimedOut,
	}, nil
}

func inferVerifyKind(cmd string) string {
	return checkid.ClassifyVerificationKind(cmd)
}
