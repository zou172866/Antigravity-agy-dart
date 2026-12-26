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
	"agy-dart/internal/handoff"
	"agy-dart/internal/identity"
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
		Description: "Run shell checks concurrently (cwd; failFast, compact/full; <=8800)",
		Schema:      runChecksSchema(),
		Timeout:     d.Budget,
		Call: func(ctx context.Context, c mcp.Call) mcp.Reply {
			return runChecks(ctx, d, c)
		},
	}
}

func runChecks(ctx context.Context, d Deps, c mcp.Call) mcp.Reply {
	reply, _ := runChecksOutcome(ctx, d, c)
	return reply
}

func runChecksOutcome(ctx context.Context, d Deps, c mcp.Call) (mcp.Reply, bool) {
	callDeadline := time.Now().Add(d.Budget)

	var args runChecksArgs
	if err := json.Unmarshal(c.Args, &args); err != nil {
		return mcp.Errorf("Error: invalid run_checks arguments (%v).", err), false
	}
	if len(args.Commands) == 0 {
		return mcp.Errorf("Error: 'commands' must be a non-empty array of check commands."), false
	}
	if len(args.Commands) > 12 {
		return mcp.Errorf("Error: 'commands' supports at most 12 commands per call."), false
	}

	root, confirmed, err := d.resolveWorkspace(ctx, c, args.Cwd, false)
	if err != nil {
		return mcp.Errorf("Error: %v", err), false
	}
	cfg := d.currentConfig()
	if confirmed {
		cfg = d.currentConfigFor(string(root.Logical()))
	}

	defaultConcurrency := 4
	if args.FailFast {
		defaultConcurrency = 1
	}
	concurrency := clampIntPtr(args.Concurrency, defaultConcurrency, 1, 8)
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
				return mcp.Errorf("Error: commands[%d] must contain a non-empty 'command' string.", i), false
			}
		} else {
			if uErr := json.Unmarshal(raw, &item); uErr != nil {
				return mcp.Errorf("Error: commands[%d] must be a command string or object.", i), false
			}
		}
		cmd := strings.TrimSpace(item.Command)
		if cmd == "" {
			return mcp.Errorf("Error: commands[%d] must contain a non-empty 'command' string.", i), false
		}
		dir := root.Real()
		if strings.TrimSpace(item.Cwd) != "" {
			resolved, rErr := pathutil.Resolve(string(root.Real()), item.Cwd)
			if rErr != nil {
				return mcp.Errorf("Error: commands[%d].cwd invalid: %v", i, rErr), false
			}
			st, sErr := os.Stat(string(resolved))
			if sErr != nil || !st.IsDir() {
				return mcp.Errorf("Error: commands[%d].cwd is not an existing directory: %s", i, resolved), false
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
	failedCount := 0
	skippedCount := 0
	cancelledCount := 0
	for _, o := range outcomes {
		switch {
		case o.passed:
			passedCount++
		case o.skippedForBudget || o.skippedByFailFast:
			skippedCount++
		case o.cancelledByFailFast:
			cancelledCount++
		default:
			failedCount++
		}
	}

	var summaryParts []string
	if failedCount > 0 {
		summaryParts = append(summaryParts, fmt.Sprintf("%d failed", failedCount))
	}
	if skippedCount > 0 {
		summaryParts = append(summaryParts, fmt.Sprintf("%d skipped", skippedCount))
	}
	if cancelledCount > 0 {
		summaryParts = append(summaryParts, fmt.Sprintf("%d cancelled", cancelledCount))
	}
	var summaryHeader string
	if len(summaryParts) == 0 {
		summaryHeader = fmt.Sprintf("Checks: %d/%d passed (wall: %dms)", passedCount, len(outcomes), wallMs)
	} else {
		summaryHeader = fmt.Sprintf("Checks: %d/%d passed, %s (wall: %dms)", passedCount, len(outcomes), strings.Join(summaryParts, ", "), wallMs)
	}

	budgetSecDisplay := int(d.Budget.Seconds())
	if budgetSecDisplay <= 0 {
		budgetSecDisplay = defaultCallBudgetS
	}

	blocks := make([]string, len(outcomes))
	customFits := make([]func(int) string, len(outcomes))
	archiveBlocks := make([]string, len(outcomes))
	perCheckBodies := make([]string, len(outcomes))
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
	denySensitive := denySensitiveFor(cfg)

	for i, o := range outcomes {
		safeName := sanitizeCheckMeta(o.spec.name)
		safeCmd := sanitizeCheckMeta(o.spec.command)
		if i < 3 {
			summaryNames = append(summaryNames, safeName)
		}
		if o.skippedByFailFast {
			line := fmt.Sprintf("- [SKIPPED] %s (`%s`): skipped (failFast)", o.spec.name, o.spec.command)
			blocks[i] = line
			archiveBlocks[i] = fmt.Sprintf("- [SKIPPED] %s (`%s`): skipped (failFast)", safeName, safeCmd)
			continue
		}
		if o.cancelledByFailFast {
			line := fmt.Sprintf("- [CANCELLED %dms] %s (`%s`): cancelled (failFast)", o.output.Elapsed.Milliseconds(), o.spec.name, o.spec.command)
			blocks[i] = line
			archiveBlocks[i] = fmt.Sprintf("- [CANCELLED %dms] %s (`%s`): cancelled (failFast)", o.output.Elapsed.Milliseconds(), safeName, safeCmd)
			continue
		}
		if o.skippedForBudget {
			line := fmt.Sprintf("## [SKIPPED] %s\n$ %s\n[NOT RUN: %ds MCP call budget exhausted]", o.spec.name, o.spec.command, budgetSecDisplay)
			blocks[i] = line
			archiveBlocks[i] = fmt.Sprintf("## [SKIPPED] %s\n$ %s\n[NOT RUN: %ds MCP call budget exhausted]", safeName, safeCmd, budgetSecDisplay)
			continue
		}

		combined := combineCheckInlineOutput(o.output)
		cleanCombined := filters.StripANSIAndProgress(combined)
		redactedCombined, _ := security.Redact(cleanCombined)
		var isPartial bool
		redactedArchive := redactedCombined
		if o.output.Truncated || o.output.StdoutTail != "" || o.output.StderrTail != "" {
			var archiveCombined string
			archiveCombined, isPartial = combineCheckFullOutput(o.output)
			if archiveCombined != combined {
				cleanArchive := filters.StripANSIAndProgress(archiveCombined)
				redactedArchive, _ = security.Redact(cleanArchive)
			}
		}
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
				var passTrunc bool
				body, passTrunc = formatPassingCheckOutput(o.spec.command, redactedCombined, o.output.ExitCode, maxChars, maxChars)
				if passTrunc {
					anyOutputTruncated = true
				}
			} else {
				if filters.HasTapDirective(redactedCombined) {
					body = fitCompactFailure(redactedCombined, maxChars, maxChars)
					if body != redactedCombined {
						anyOutputTruncated = true
					}
				} else if compacted, compTrunc := filters.CompactFailureWithErrorAnchors(redactedCombined, maxChars); compacted != "" {
					body = compacted
					if compTrunc {
						anyOutputTruncated = true
					}
				} else if redactedCombined != "" {
					body = fitCompactFailure(redactedCombined, maxChars, maxChars)
					if body != redactedCombined {
						anyOutputTruncated = true
					}
				}
			}
			if strings.TrimSpace(body) == "" {
				body = "(no output)"
			}
		}
		body, _ = security.Redact(body)

		diagSuffix := ""
		if o.output.TimedOut {
			if watchHint := filters.DetectWatchModeHint(o.spec.command); watchHint != "" {
				diagSuffix = "\n" + watchHint
				body = strings.TrimRight(body, "\n") + diagSuffix
			}
		} else if !o.passed && !isSpawnErr {
			if crashNote := filters.CrashDiagnosticNote(o.output.ExitCode, o.output.Signal); crashNote != "" {
				diagSuffix = "\n" + crashNote
				body = strings.TrimRight(body, "\n") + diagSuffix
			}
		}
		perCheckBodies[i] = body

		if outputMode == "full" {
			blocks[i] = fmt.Sprintf("## [%s] %s (%dms)\n$ %s\n%s%s", badge, o.spec.name, o.output.Elapsed.Milliseconds(), o.spec.command, truncNotice, body)
		} else if o.passed {
			prefix := fmt.Sprintf("- [PASS %dms] %s (`%s`): %s", o.output.Elapsed.Milliseconds(), o.spec.name, o.spec.command, truncNotice)
			blocks[i] = prefix + body
			if !isSpawnErr {
				cmdCopy := o.spec.command
				rawCopy := redactedCombined
				exitCopy := o.output.ExitCode
				bodyCopy := body
				customFits[i] = func(alloc int) string {
					rem := alloc - utf8cap.EscapedLen(prefix)
					if rem <= 0 {
						return utf8cap.TruncateEscaped(prefix, utf8cap.Budget(alloc))
					}
					if fitsToolBudget(bodyCopy, rem, rem) {
						return prefix + bodyCopy
					}
					fitted, _ := formatPassingCheckOutput(cmdCopy, rawCopy, exitCopy, rem, rem)
					fitted, _ = security.Redact(fitted)
					if strings.TrimSpace(fitted) == "" {
						fitted = "(no output)"
					}
					if len(fitted) > rem || utf8cap.EscapedLen(fitted) > rem {
						fitted = fitToolText(fitted, rem, rem, false, false)
					}
					return prefix + fitted
				}
			}
		} else {
			prefix := fmt.Sprintf("## [%s %dms] %s\n$ %s\n%s", badge, o.output.Elapsed.Milliseconds(), o.spec.name, o.spec.command, truncNotice)
			blocks[i] = prefix + body
			if !isSpawnErr {
				rawCopy := redactedCombined
				suffixCopy := diagSuffix
				customFits[i] = func(alloc int) string {
					rem := alloc - utf8cap.EscapedLen(prefix) - utf8cap.EscapedLen(suffixCopy)
					if rem <= 0 {
						return utf8cap.TruncateEscaped(prefix, utf8cap.Budget(alloc))
					}
					fitted := fitCompactFailure(rawCopy, rem, rem)
					fitted, _ = security.Redact(fitted)
					if strings.TrimSpace(fitted) == "" {
						fitted = "(no output)"
					}
					if len(fitted) > rem || utf8cap.EscapedLen(fitted) > rem {
						fitted = fitToolText(fitted, rem, rem, true, false)
					}
					return prefix + strings.TrimRight(fitted, "\n") + suffixCopy
				}
			}
		}

		archBody := redactedArchive
		if isSpawnErr {
			archBody = sanitizeCheckMeta(fmt.Sprintf("spawn error: %v", o.err))
		} else if strings.TrimSpace(archBody) == "" {
			archBody = "(no output)"
		}
		archiveBlocks[i] = fmt.Sprintf("## [%s %dms] %s\n$ %s\n%s", badge, o.output.Elapsed.Milliseconds(), safeName, safeCmd, archBody)

		if !o.passed && !o.skippedForBudget && !o.skippedByFailFast && !o.cancelledByFailFast && (firstFailCmd == "" || (firstFailTimedOut && !o.output.TimedOut)) {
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
	allPassed := len(outcomes) > 0 && passedCount == len(outcomes)
	verCmd := summaryHeader
	if len(specs) == 1 {
		verCmd = specs[0].command
	} else if firstFailCmd != "" {
		verCmd = firstFailCmd
	}
	batchCmds := make([]store.BatchCheckItem, 0, len(specs))
	for _, s := range specs {
		batchCmds = append(batchCmds, store.BatchCheckItem{
			Name:    s.name,
			Command: s.command,
			Cwd:     string(s.dir),
		})
	}
	var passedCmds, failedCmds []store.BatchCheckItem
	anyTimedOut := false
	for i, o := range outcomes {
		if o.output.TimedOut {
			anyTimedOut = true
		}
		item := store.BatchCheckItem{
			Name:    o.spec.name,
			Command: o.spec.command,
			Cwd:     string(o.spec.dir),
		}
		if o.passed {
			passedCmds = append(passedCmds, item)
		} else if !o.output.TimedOut && !o.skippedForBudget && !o.skippedByFailFast && !o.cancelledByFailFast {
			exitVal := o.output.ExitCode
			item.ExitCode = &exitVal
			item.FailureExcerpt = perCheckBodies[i]
			failedCmds = append(failedCmds, item)
		}
	}
	isPureTimeout := len(failedCmds) == 0 && anyTimedOut
	isPureSkipped := failedCount == 0 && !anyTimedOut && (skippedCount > 0 || cancelledCount > 0)
	outcomeStr := "pass"
	if isPureTimeout {
		outcomeStr = "timeout"
	} else if failedCount > 0 {
		outcomeStr = "fail"
	} else if isPureSkipped {
		outcomeStr = "skipped"
	}
	var (
		cachedDB *store.DB
	)
	getDB := func() (*store.DB, error) {
		if d.Store == nil {
			return nil, nil
		}
		if cachedDB == nil {
			if db, err := d.Store(); err == nil && db != nil {
				cachedDB = db
			} else {
				return nil, err
			}
		}
		return cachedDB, nil
	}

	if !isPureSkipped || passedCount > 0 {
		var restoreLegacy store.LegacyRestoreFn
		if !isPureTimeout && d.Store != nil {
			if db, dbErr := getDB(); dbErr == nil && db != nil {
				if cp, cpErr := db.CheckpointRaw(sessID); cpErr == nil && store.HasLegacyChecks(cp, true) {
					restoreLegacy = handoff.LegacyCheckEvidence(identity.ConvID(sessID), cp, handoff.LegacyCheckEvidenceOptions{
						ForRetry: true,
					})
				}
			}
		}
		if db, _ := getDB(); db != nil {
			_, _ = db.RecordVerification(sessID, store.Verification{
				Kind:            "test",
				Command:         verCmd,
				RuleID:          "run_checks",
				ExitCode:        &firstFailExit,
				Passed:          &allPassed,
				Outcome:         outcomeStr,
				TimedOut:        isPureTimeout,
				Summary:         summaryHeader,
				FailureExcerpt:  firstFailExcerpt,
				Worktree:        string(root.Real()),
				BatchCommands:   batchCmds,
				PassedCommands:  passedCmds,
				FailedCommands:  failedCmds,
				BatchTotalCount: len(specs),
				RestoreLegacy:   restoreLegacy,
			})
		}
	}

	joinedLen := len(summaryHeader)
	if len(blocks) > 0 {
		joinedLen += 2 * len(blocks)
		for _, blk := range blocks {
			joinedLen += len(blk)
		}
	}

	return mcp.Fitted(func(b utf8cap.Budget) mcp.Payload {
		avail := int(b)
		if maxChars < avail || avail <= 0 {
			avail = maxChars
		}
		archiveFooter := ""
		footerCost := 0
		needArchive := anyOutputTruncated || joinedLen > avail
		if !needArchive {
			fullJoinedInline := summaryHeader + "\n\n" + strings.Join(blocks, "\n\n")
			needArchive = utf8cap.EscapedLen(fullJoinedInline) > avail
		}
		if needArchive && d.Store != nil {
			if db, _ := getDB(); db != nil {
				fullRaw := summaryHeader + "\n\n" + strings.Join(archiveBlocks, "\n\n")
				if f, ok := storeOverflowContentWithDB(ctx, db, root, sessID, "run_checks", fullRaw, anyOutputPartial); ok {
					if cLen := utf8cap.EscapedLen(f); avail > cLen+200 {
						archiveFooter = f
						footerCost = cLen
					}
				}
			}
		}

		headerCost := utf8cap.EscapedLen(summaryHeader) + 2
		bodyBudget := (avail - footerCost) - headerCost
		if bodyBudget < 200 {
			bodyBudget = 200
		}
		fittedBody := fitSectionsWaterFillCustom(blocks, customFits, bodyBudget, utf8cap.Budget(bodyBudget), "\n\n")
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
		if len(text) > int(b) || utf8cap.EscapedLen(text) > int(b) {
			text = utf8cap.TruncateEscaped(text, b)
		}

		sandboxBytes := int(totalRawBytes)
		if anyOutputTruncated {
			sandboxBytes = 0
		}
		ev := store.Event{
			SessionID:     sessID,
			Worktree:      string(root.Real()),
			Kind:          "fast_check",
			Tool:          "run_checks",
			Key:           outputMode,
			Path:          utf8cap.Truncate(strings.Join(summaryNames, ", "), 120),
			OK:            allPassed,
			Bytes:         int(totalRawBytes),
			SandboxBytes:  sandboxBytes,
			ReturnedBytes: len(text),
		}
		if d.RecordEventFn != nil {
			d.RecordEventFn(ev)
		} else if db, _ := getDB(); db != nil {
			_, _ = db.RecordEvent(ev)
		}
		return mcp.Payload{Text: text}
	}), allPassed
}

func sanitizeCheckMeta(s string) string {
	clean := filters.StripANSIAndProgress(s)
	redacted, _ := security.Redact(clean)
	return redacted
}
