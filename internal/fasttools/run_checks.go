package fasttools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"agy-dart/internal/filters"
	"agy-dart/internal/mcp"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/sandbox"
	"agy-dart/internal/security"
	"agy-dart/internal/store"
	"agy-dart/internal/utf8cap"
)

type runChecksArgs struct {
	Cwd         string                         `json:"cwd"`
	Commands    mcp.HostArray[json.RawMessage] `json:"commands"`
	Concurrency *int                           `json:"concurrency"`
	FailFast    bool                           `json:"failFast"`
	TimeoutSec  *int                           `json:"timeoutSec"`
	OutputMode  string                         `json:"outputMode"`
	MaxChars    *int                           `json:"maxChars"`
}

type checkCommandArg struct {
	Name       string `json:"name"`
	Command    string `json:"command"`
	Cwd        string `json:"cwd"`
	TimeoutSec *int   `json:"timeoutSec"`
}

type normalizedCheck struct {
	index   int
	name    string
	command string
	dir     pathutil.Abs
	timeout time.Duration
}

type checkOutcome struct {
	spec                normalizedCheck
	skippedForBudget    bool
	skippedByFailFast   bool
	cancelledByFailFast bool
	passed              bool
	output              sandbox.Output
	err                 error
}

func newRunChecksTool(d Deps) mcp.Tool {
	return mcp.Tool{
		Name:        "run_checks",
		Description: "Run shell checks concurrently (cwd; maxChars<=8800)",
		Schema:      runChecksSchema(),
		Timeout:     d.Budget,
		Call: func(ctx context.Context, c mcp.Call) mcp.Reply {
			return runChecks(ctx, d, c)
		},
	}
}

func runChecks(ctx context.Context, d Deps, c mcp.Call) mcp.Reply {
	callDeadline := time.Now().Add(d.Budget)

	var args runChecksArgs
	if err := json.Unmarshal(c.Args, &args); err != nil {
		return mcp.Errorf("Error: invalid run_checks arguments (%v).", err)
	}
	if len(args.Commands) == 0 {
		return mcp.Errorf("Error: 'commands' must be a non-empty array of check commands.")
	}
	if len(args.Commands) > 12 {
		return mcp.Errorf("Error: 'commands' supports at most 12 commands per call.")
	}

	root, err := d.resolveWorkspace(ctx, c, args.Cwd, false)
	if err != nil {
		return mcp.Errorf("Error: %v", err)
	}

	concurrency := clampIntPtr(args.Concurrency, 4, 1, 8)
	defaultTimeoutSec := clampIntPtr(args.TimeoutSec, 60, 1, defaultCallBudgetS)
	outputMode := "compact"
	if strings.EqualFold(strings.TrimSpace(args.OutputMode), "full") {
		outputMode = "full"
	}
	maxChars := clampIntPtr(args.MaxChars, 8000, 500, defaultInlineCap)

	specs := make([]normalizedCheck, 0, len(args.Commands))
	for i, raw := range args.Commands {
		trimmed := strings.TrimSpace(string(raw))
		var item checkCommandArg
		if len(trimmed) > 0 && trimmed[0] == '"' {
			if uErr := json.Unmarshal(raw, &item.Command); uErr != nil {
				return mcp.Errorf("Error: commands[%d] must contain a non-empty 'command' string.", i)
			}
		} else {
			if uErr := json.Unmarshal(raw, &item); uErr != nil {
				return mcp.Errorf("Error: commands[%d] must be a command string or object.", i)
			}
		}
		cmd := strings.TrimSpace(item.Command)
		if cmd == "" {
			return mcp.Errorf("Error: commands[%d] must contain a non-empty 'command' string.", i)
		}
		dir := root.Real()
		if strings.TrimSpace(item.Cwd) != "" {
			resolved, rErr := pathutil.Resolve(string(root.Real()), item.Cwd)
			if rErr != nil {
				return mcp.Errorf("Error: commands[%d].cwd invalid: %v", i, rErr)
			}
			st, sErr := os.Stat(string(resolved))
			if sErr != nil || !st.IsDir() {
				return mcp.Errorf("Error: commands[%d].cwd is not an existing directory: %s", i, resolved)
			}
			dir = resolved
		}
		name := strings.TrimSpace(item.Name)
		if name == "" {
			name = fmt.Sprintf("check-%d", i+1)
		}
		tSec := clampIntPtr(item.TimeoutSec, defaultTimeoutSec, 1, defaultCallBudgetS)
		specs = append(specs, normalizedCheck{
			index:   i,
			name:    name,
			command: cmd,
			dir:     dir,
			timeout: time.Duration(tSec) * time.Second,
		})
	}

	wallStart := time.Now()
	outcomes := make([]checkOutcome, len(specs))
	checkEnv := sandbox.BuildNonInteractiveCheckEnv(nil)

	runCtx, cancelFailFast := context.WithCancel(ctx)
	defer cancelFailFast()

	workerCount := concurrency
	if workerCount > len(specs) {
		workerCount = len(specs)
	}
	var nextIdx atomic.Int32
	var wg sync.WaitGroup
	for w := 0; w < workerCount; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				idx := int(nextIdx.Add(1) - 1)
				if idx >= len(specs) {
					return
				}
				nc := specs[idx]

				if ctx.Err() != nil {
					outcomes[idx] = checkOutcome{spec: nc, skippedForBudget: true}
					continue
				}
				if args.FailFast && runCtx.Err() != nil {
					outcomes[idx] = checkOutcome{spec: nc, skippedByFailFast: true}
					continue
				}
				remaining := time.Until(callDeadline)
				if remaining < 500*time.Millisecond {
					outcomes[idx] = checkOutcome{spec: nc, skippedForBudget: true}
					continue
				}
				effTimeout := nc.timeout
				if remaining < effTimeout {
					effTimeout = remaining
				}
				if effTimeout < 100*time.Millisecond {
					effTimeout = 100 * time.Millisecond
				}

				out, execErr := sandbox.ShellExecWithEnv(runCtx, nc.command, nc.dir, effTimeout, checkEnv)
				cancelled := args.FailFast && !out.TimedOut && ctx.Err() == nil && errors.Is(execErr, context.Canceled)
				passed := execErr == nil && !out.TimedOut && out.ExitCode == 0 && !cancelled
				if !passed && !cancelled && args.FailFast {
					cancelFailFast()
				}
				outcomes[idx] = checkOutcome{
					spec:                nc,
					cancelledByFailFast: cancelled,
					passed:              passed,
					output:              out,
					err:                 execErr,
				}
			}
		}()
	}
	wg.Wait()

	if d.Cache != nil {
		d.Cache.Clear()
	}

	wallMs := time.Since(wallStart).Milliseconds()
	passedCount := 0
	for _, o := range outcomes {
		if o.passed {
			passedCount++
		}
	}
	failedCount := len(outcomes) - passedCount

	var summaryHeader string
	if failedCount == 0 {
		summaryHeader = fmt.Sprintf("Checks: %d/%d passed (wall: %dms)", passedCount, len(outcomes), wallMs)
	} else {
		summaryHeader = fmt.Sprintf("Checks: %d/%d passed, %d failed (wall: %dms)", passedCount, len(outcomes), failedCount, wallMs)
	}

	budgetSecDisplay := int(d.Budget.Seconds())
	if budgetSecDisplay <= 0 {
		budgetSecDisplay = defaultCallBudgetS
	}

	blocks := make([]string, len(outcomes))
	archiveBlocks := make([]string, len(outcomes))
	var totalRawBytes int64
	var summaryNames []string
	var firstFailExcerpt string
	var firstFailCmd string
	var firstFailExit int
	var firstFailRaw string
	var firstFailCwdRel string
	firstFailTimedOut := false
	anyOutputTruncated := false
	anyOutputPartial := false
	denySensitive := d.denySensitive()

	for i, o := range outcomes {
		if i < 3 {
			summaryNames = append(summaryNames, o.spec.name)
		}
		if o.skippedByFailFast {
			line := fmt.Sprintf("- [SKIPPED] %s (`%s`): skipped (failFast)", o.spec.name, o.spec.command)
			blocks[i] = line
			archiveBlocks[i] = line
			continue
		}
		if o.cancelledByFailFast {
			line := fmt.Sprintf("- [CANCELLED %dms] %s (`%s`): cancelled (failFast)", o.output.Elapsed.Milliseconds(), o.spec.name, o.spec.command)
			blocks[i] = line
			archiveBlocks[i] = line
			continue
		}
		if o.skippedForBudget {
			line := fmt.Sprintf("## [SKIPPED] %s\n$ %s\n[NOT RUN: %ds MCP call budget exhausted]", o.spec.name, o.spec.command, budgetSecDisplay)
			blocks[i] = line
			archiveBlocks[i] = line
			continue
		}

		combined := combineCheckInlineOutput(o.output)
		cleanCombined := filters.StripANSIAndProgress(combined)
		redactedCombined, _ := security.Redact(cleanCombined)
		archiveCombined, isPartial := combineCheckFullOutput(o.output)
		cleanArchive := filters.StripANSIAndProgress(archiveCombined)
		redactedArchive, _ := security.Redact(cleanArchive)
		totalRawBytes += int64(len(combined))
		if o.output.Truncated || isPartial {
			anyOutputTruncated = true
		}
		if isPartial {
			anyOutputPartial = true
		}

		badge := fmt.Sprintf("FAIL (%s)", filters.FormatExitFailureLabel(o.output.ExitCode, o.output.Signal))
		isSpawnErr := o.err != nil && o.output.ExitCode == 0 && !o.output.TimedOut && o.output.Signal == ""
		if isSpawnErr {
			badge = "ERROR"
		} else if o.output.TimedOut {
			badge = "TIMEOUT"
		} else if o.passed {
			badge = "PASS"
		}

		truncNotice := ""
		if o.output.Truncated {
			truncNotice = "[middle process output omitted] "
		}

		var body string
		if outputMode == "full" {
			if isSpawnErr {
				body = fmt.Sprintf("spawn error: %v", o.err)
			} else if strings.TrimSpace(redactedCombined) == "" {
				body = "(no output)"
			} else {
				body = redactedCombined
			}
		} else {
			if isSpawnErr {
				body = fmt.Sprintf("spawn error: %v", o.err)
			} else if o.passed {
				if rule, ok := filters.Match(filters.Builtin(), o.spec.command, security.ShellAuto); ok {
					body = filters.Apply(rule, []byte(redactedCombined), o.output.ExitCode, utf8cap.Budget(maxChars))
					if len(redactedCombined) > maxChars && len(body) < len(redactedCombined) {
						anyOutputTruncated = true
					}
				} else {
					body = filters.TruncateHeadTailUTF8(redactedCombined, maxChars, "\n... [output truncated] ...\n")
					if len(redactedCombined) > maxChars {
						anyOutputTruncated = true
					}
				}
			} else {
				if compacted, compTrunc := filters.CompactFailureWithErrorAnchors(redactedCombined, maxChars); compacted != "" {
					body = compacted
					if compTrunc {
						anyOutputTruncated = true
					}
				} else if redactedCombined != "" {
					body = filters.TruncateHeadTailUTF8(redactedCombined, maxChars, "\n... [output truncated] ...\n")
					if len(redactedCombined) > maxChars {
						anyOutputTruncated = true
					}
				}
			}
			if strings.TrimSpace(body) == "" {
				body = "(no output)"
			}
		}
		body, _ = security.Redact(body)

		if o.output.TimedOut {
			if watchHint := filters.DetectWatchModeHint(o.spec.command); watchHint != "" {
				body = strings.TrimRight(body, "\n") + "\n" + watchHint
			}
		} else if !o.passed && !isSpawnErr {
			if crashNote := filters.CrashDiagnosticNote(o.output.ExitCode, o.output.Signal); crashNote != "" {
				body = strings.TrimRight(body, "\n") + "\n" + crashNote
			}
		}

		if outputMode == "full" {
			blocks[i] = fmt.Sprintf("## [%s] %s (%dms)\n$ %s\n%s%s", badge, o.spec.name, o.output.Elapsed.Milliseconds(), o.spec.command, truncNotice, body)
		} else if o.passed {
			blocks[i] = fmt.Sprintf("- [PASS %dms] %s (`%s`): %s%s", o.output.Elapsed.Milliseconds(), o.spec.name, o.spec.command, truncNotice, body)
		} else {
			blocks[i] = fmt.Sprintf("## [%s %dms] %s\n$ %s\n%s%s", badge, o.output.Elapsed.Milliseconds(), o.spec.name, o.spec.command, truncNotice, body)
		}

		archBody := redactedArchive
		if isSpawnErr {
			archBody = fmt.Sprintf("spawn error: %v", o.err)
		} else if strings.TrimSpace(archBody) == "" {
			archBody = "(no output)"
		}
		archiveBlocks[i] = fmt.Sprintf("## [%s %dms] %s\n$ %s\n%s", badge, o.output.Elapsed.Milliseconds(), o.spec.name, o.spec.command, archBody)

		if !o.passed && firstFailCmd == "" {
			firstFailCmd = o.spec.command
			firstFailExcerpt = body
			firstFailExit = o.output.ExitCode
			firstFailTimedOut = o.output.TimedOut
			if !isSpawnErr && !o.output.TimedOut {
				firstFailRaw = redactedArchive
				if sp, spErr := root.ResolveSafe(string(o.spec.dir)); spErr == nil {
					firstFailCwdRel = sp.Rel()
				}
			}
		}
	}

	sessID := d.sessionID(c, root)
	allPassed := failedCount == 0
	verCmd := summaryHeader
	if len(specs) == 1 {
		verCmd = specs[0].command
	} else if firstFailCmd != "" {
		verCmd = firstFailCmd
	}
	outcomeStr := "pass"
	if firstFailTimedOut {
		outcomeStr = "timeout"
	} else if !allPassed {
		outcomeStr = "fail"
	}
	d.recordVerification(sessID, store.Verification{
		Kind:           "test",
		Command:        verCmd,
		ExitCode:       &firstFailExit,
		Passed:         &allPassed,
		Outcome:        outcomeStr,
		TimedOut:       firstFailTimedOut,
		Summary:        summaryHeader,
		FailureExcerpt: firstFailExcerpt,
		Worktree:       string(root.Real()),
	})

	fullJoinedInline := summaryHeader + "\n\n" + strings.Join(blocks, "\n\n")

	return mcp.Fitted(func(b utf8cap.Budget) mcp.Payload {
		avail := int(b)
		if maxChars < avail || avail <= 0 {
			avail = maxChars
		}
		archiveFooter := ""
		footerCost := 0
		needArchive := anyOutputTruncated || utf8cap.EscapedLen(fullJoinedInline) > avail
		if needArchive && d.Store != nil {
			fullRaw := summaryHeader + "\n\n" + strings.Join(archiveBlocks, "\n\n")
			if f, ok := archiveOverflowToStoreWithMode(ctx, d, root, sessID, "run_checks", fullRaw, anyOutputPartial); ok {
				if cLen := utf8cap.EscapedLen(f); avail > cLen+200 {
					archiveFooter = f
					footerCost = cLen
				}
			}
		}

		headerCost := utf8cap.EscapedLen(summaryHeader) + 2
		bodyBudget := (avail - footerCost) - headerCost
		if bodyBudget < 200 {
			bodyBudget = 200
		}
		fittedBody := fitSectionsWaterFill(blocks, bodyBudget, utf8cap.Budget(bodyBudget), "\n\n")
		text := summaryHeader
		if fittedBody != "" {
			text = summaryHeader + "\n\n" + fittedBody
		}
		if firstFailRaw != "" && outputMode != "full" {
			hydAvail := (avail - footerCost) - utf8cap.EscapedLen(text) - 2
			if hydAvail >= 140 {
				if hyd := filters.HydrateErrorContext(firstFailRaw, root, firstFailCwdRel, hydAvail, denySensitive); hyd != "" {
					text += "\n\n" + hyd
				}
			}
		}
		if archiveFooter != "" {
			limit := int(b)
			if avail < limit || limit <= 0 {
				limit = avail
			}
			text = appendArchiveFooterWithinBudget(text, archiveFooter, limit)
		}
		if utf8cap.EscapedLen(text) > int(b) {
			text = utf8cap.TruncateEscaped(text, b)
		}

		d.recordEvent(store.Event{
			SessionID:     sessID,
			Worktree:      string(root.Real()),
			Kind:          "fast_check",
			Tool:          "run_checks",
			Key:           outputMode,
			Path:          utf8cap.Truncate(strings.Join(summaryNames, ", "), 120),
			OK:            allPassed,
			Bytes:         int(totalRawBytes),
			ReturnedBytes: len(text),
		})
		return mcp.Payload{Text: text}
	})
}
