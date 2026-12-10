package fasttools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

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
		Description: "Atomic edits (cwd; verify maxVerifyChars<=7500): group hunks by path, bestEffort skips bad files",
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

	root, confirmed, err := d.Workspace.Root(ctx, args.Cwd, c.Session)
	if err != nil {
		return mcp.Errorf("Validation failed (0 files modified): %v", err)
	}
	if !confirmed {
		return mcp.Errorf("Validation failed (0 files modified): workspace root could not be confirmed; pass an explicit 'cwd'.")
	}
	if pathutil.InsideInstalledPlugin(root.Real()) {
		return mcp.Errorf("Validation failed (0 files modified): writes to protected plugin directory (%s) are forbidden.", root.Real())
	}

	denySensitive := d.denySensitive()
	domainEdits := make([]edit.Edit, 0, len(args.Edits))
	for _, ed := range args.Edits {
		if denySensitive && strings.TrimSpace(ed.Path) != "" {
			if sp, spErr := root.ResolveSafe(ed.Path); spErr == nil {
				if security.IsSensitivePath(sp.Rel()) || security.IsSensitivePath(string(sp.Real())) {
					return mcp.Errorf("Validation failed (0 files modified):\n- %s: blocked sensitive file because sensitiveFileGuard is set to 'deny'", sp.Rel())
				}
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
	}

	sessID := d.sessionID(c, root)
	if !args.DryRun && len(appliedPaths) > 0 {
		d.recordModifiedFiles(sessID, appliedPaths, string(root.Real()), "apply_edits")
	}

	sections := []string{receiptText}

	if !args.DryRun && vSpec != nil {
		if len(receipt.Errors) > 0 || len(receipt.RolledBack) > 0 {
			sections = append(sections, "Verify skipped because failed file(s) remain; fix only the failed file(s) and re-run verify.")
		} else {
			verifySection, vErr := runApplyEditsVerify(ctx, d, root, sessID, vSpec, args.VerifyTimeoutSec, args.MaxVerifyChars, callDeadline)
			if vErr != nil {
				sections = append(sections, vErr.Error())
				isErr = true
			} else if verifySection != "" {
				sections = append(sections, verifySection)
			}
		}
	}

	rawBytes := 0
	for _, s := range sections {
		rawBytes += len(s)
	}

	return mcp.Fitted(func(b utf8cap.Budget) mcp.Payload {
		text := fitSectionsWaterFill(sections, defaultInlineCap, b, "\n\n")
		d.recordEvent(store.Event{
			SessionID:     sessID,
			Worktree:      string(root.Real()),
			Kind:          "fast_edit",
			Tool:          "apply_edits",
			Path:          utf8cap.Truncate(strings.Join(appliedPaths, ", "), 120),
			OK:            !isErr,
			Bytes:         rawBytes,
			ReturnedBytes: len(text),
		})
		return mcp.Payload{Text: text, IsError: isErr}
	})
}

func runApplyEditsVerify(
	ctx context.Context,
	d Deps,
	root pathutil.ConfirmedRoot,
	sessID identity.SessionID,
	spec *verifySpec,
	topTimeoutSec *int,
	maxVerifyCharsPtr *int,
	callDeadline time.Time,
) (string, error) {
	remaining := time.Until(callDeadline)
	if remaining < 500*time.Millisecond {
		return fmt.Sprintf("Verify [NOT RUN: %ds MCP call budget exhausted] `%s`", int(d.Budget.Seconds()), spec.Command), nil
	}

	verifyDir := root.Real()
	if strings.TrimSpace(spec.Cwd) != "" {
		resolved, err := pathutil.Resolve(string(root.Real()), spec.Cwd)
		if err != nil {
			return "", fmt.Errorf("Verify failed: invalid verify.cwd %q (%v)", spec.Cwd, err)
		}
		st, sErr := os.Stat(string(resolved))
		if sErr != nil || !st.IsDir() {
			return "", fmt.Errorf("Verify failed: verify.cwd is not an existing directory: %s", resolved)
		}
		verifyDir = resolved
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

	out, _ := sandbox.ShellExec(ctx, spec.Command, verifyDir, timeout)
	if d.Cache != nil {
		d.Cache.Clear()
	}

	status := "PASS"
	outcome := "pass"
	if out.TimedOut {
		status = "TIMEOUT"
		outcome = "timeout"
	} else if !out.OK || out.ExitCode != 0 {
		status = fmt.Sprintf("FAIL (exit %d)", out.ExitCode)
		outcome = "fail"
	}

	combined := combineVerifyOutput(out.Stdout, out.Stderr)
	var body string
	if out.ExitCode == 0 && !out.TimedOut {
		if rule, ok := filters.Match(filters.Builtin(), spec.Command, security.ShellAuto); ok {
			body = filters.Apply(rule, []byte(combined), out.ExitCode, utf8cap.Budget(maxVerifyChars))
		} else {
			body = filters.TruncateHeadTailUTF8(filters.StripANSIAndProgress(combined), maxVerifyChars, "\n... [output truncated] ...\n")
		}
	} else {
		compacted, _ := filters.CompactFailureWithErrorAnchors(filters.StripANSIAndProgress(combined), maxVerifyChars)
		body = compacted
	}
	if strings.TrimSpace(body) == "" {
		body = "(no output)"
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
		Worktree:       string(verifyDir),
	})

	cmdEcho := strings.ReplaceAll(strings.ReplaceAll(spec.Command, "\r", " "), "\n", " ")
	truncNotice := ""
	if out.Truncated {
		truncNotice = "[middle process output omitted]\n"
	}
	return fmt.Sprintf("Verify [%s in %dms] `%s`:\n%s%s", status, out.Elapsed.Milliseconds(), cmdEcho, truncNotice, body), nil
}

func combineVerifyOutput(stdout, stderr string) string {
	outNorm := strings.TrimRight(strings.ReplaceAll(stdout, "\r\n", "\n"), "\n")
	errNorm := strings.TrimRight(strings.ReplaceAll(stderr, "\r\n", "\n"), "\n")
	if outNorm == "" {
		return errNorm
	}
	if errNorm == "" {
		return outNorm
	}
	return outNorm + "\n" + errNorm
}

func inferVerifyKind(cmd string) string {
	lower := strings.ToLower(cmd)
	if strings.Contains(lower, "build") || strings.Contains(lower, "tsc") || strings.Contains(lower, "compile") {
		return "build"
	}
	return "test"
}
