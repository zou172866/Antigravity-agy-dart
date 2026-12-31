package fasttools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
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

	var nextIdx atomic.Int32
	var wg sync.WaitGroup
	for range min(concurrency, len(specs)) {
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
				effTimeout := min(nc.timeout, remaining)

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
	summaryTruncated := false
	anyOutputPartial := false
	denySensitive := denySensitiveFor(cfg)

	for i, o := range outcomes {
		safeName := sanitizeCheckText(o.spec.name)
		safeCmd := sanitizeCheckText(o.spec.command)
		if i < 3 {
			summaryNames = append(summaryNames, safeName)
		}
		if o.skippedByFailFast || o.cancelledByFailFast {
			badge, reason := "SKIPPED", "skipped"
			if o.cancelledByFailFast {
				badge, reason = fmt.Sprintf("CANCELLED %dms", o.output.Elapsed.Milliseconds()), "cancelled"
			}
			label := fmt.Sprintf("[%s] %s", badge, safeName)
			perCheckBodies[i] = "## " + label
			line := fmt.Sprintf("- %s (`%s`): %s (failFast)", label, safeCmd, reason)
			blocks[i], archiveBlocks[i] = line, line
			continue
		}
		if o.skippedForBudget {
			line := fmt.Sprintf("## [SKIPPED] %s\n$ %s\n[NOT RUN: %ds MCP call budget exhausted]", safeName, safeCmd, budgetSecDisplay)
			blocks[i] = line
			archiveBlocks[i] = line
			continue
		}

		redactedCombined, redactedArchive, partial, rawBytes := prepareCheckOutput(o.output, "")
		anyOutputPartial = anyOutputPartial || partial
		totalRawBytes += int64(rawBytes)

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
					summaryTruncated = true
				}
			} else if redactedCombined != "" {
				var compTrunc bool
				body, compTrunc = formatCompactFailure(redactedCombined, maxChars, maxChars)
				summaryTruncated = summaryTruncated || compTrunc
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
			blocks[i] = fmt.Sprintf("## [%s] %s (%dms)\n$ %s\n%s%s", badge, safeName, o.output.Elapsed.Milliseconds(), safeCmd, truncNotice, body)
		} else if o.passed {
			prefix := fmt.Sprintf("- [PASS %dms] %s (`%s`): %s", o.output.Elapsed.Milliseconds(), safeName, safeCmd, truncNotice)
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
			prefix := fmt.Sprintf("## [%s %dms] %s\n$ %s\n%s", badge, o.output.Elapsed.Milliseconds(), safeName, safeCmd, truncNotice)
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
			archBody = sanitizeCheckText(fmt.Sprintf("spawn error: %v", o.err))
		} else if strings.TrimSpace(archBody) == "" {
			archBody = "(no output)"
		}
		archiveBlocks[i] = fmt.Sprintf("## [%s %dms] %s\n$ %s\n%s", badge, o.output.Elapsed.Milliseconds(), safeName, safeCmd, archBody)

		if !o.passed && (firstFailCmd == "" || (firstFailTimedOut && !o.output.TimedOut)) {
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
			})
		}
	}

	sepCost := utf8cap.EscapedLen("\n\n")
	headerCost := utf8cap.EscapedLen(summaryHeader) + sepCost
	joinedLen := headerCost + sepCost*(len(blocks)-1)
	for _, block := range blocks {
		joinedLen += utf8cap.EscapedLen(block)
	}

	sandboxBytes := int(totalRawBytes)
	if anyOutputPartial {
		sandboxBytes = 0
	}
	events := d
	events.Store = getDB
	return events.eventReply(c, store.Event{
		SessionID:    sessID,
		Worktree:     string(root.Real()),
		Kind:         "fast_check",
		Tool:         "run_checks",
		Key:          outputMode,
		Path:         utf8cap.Truncate(strings.Join(summaryNames, ", "), 120),
		OK:           allPassed,
		Bytes:        int(totalRawBytes),
		SandboxBytes: sandboxBytes,
	}, func(b utf8cap.Budget) mcp.Payload {
		avail := int(b)
		if maxChars < avail || avail <= 0 {
			avail = maxChars
		}
		archiveFooter := ""
		footerCost := 0
		needArchive := anyOutputPartial || summaryTruncated || joinedLen > avail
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

		bodyBudget := (avail - footerCost) - headerCost
		if bodyBudget < 200 {
			bodyBudget = 200
		}
		inline := blocks
		sep := "\n\n"
		if failedCount > 0 && failedCount < len(outcomes) && joinedLen > avail-footerCost {
			sep = "\n"
			room := bodyBudget - utf8cap.EscapedLen(sep)*(len(blocks)-1)
			inline = fitMixedChecks(blocks, perCheckBodies, outcomes, room, outputMode == "full")
		}
		fittedBody := fitSectionsWaterFillCustom(inline, customFits, bodyBudget, utf8cap.Budget(bodyBudget), sep)
		text := summaryHeader
		if fittedBody != "" {
			text = summaryHeader + "\n\n" + fittedBody
		}
		if firstFailRaw != "" && outputMode != "full" {
			hydAvail := (avail - footerCost) - utf8cap.EscapedLen(text) - sepCost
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

		return mcp.Payload{Text: text}
	}), allPassed
}

// Keep the original order and status of each check. Spend the space left
// after failures on passing output. Drop echoed failFast commands first.
func fitMixedChecks(blocks, bodies []string, outcomes []checkOutcome, remaining int, full bool) []string {
	wants := make([]int, len(blocks))
	share := remaining / len(blocks)
	out := slices.Clone(blocks)
	for i, o := range outcomes {
		if o.skippedByFailFast || o.cancelledByFailFast {
			out[i] = bodies[i]
		}
		size := utf8cap.EscapedLen(out[i])
		if o.passed && size > share {
			wants[i] = size
		} else {
			remaining -= size
		}
	}
	allocs := utf8cap.WaterFill(wants, remaining)
	for i, want := range wants {
		if want <= allocs[i] {
			continue
		}
		o := outcomes[i]
		safeName := sanitizeCheckText(o.spec.name)
		title := fmt.Sprintf("- [PASS %dms] %s: ", o.output.Elapsed.Milliseconds(), safeName)
		if full {
			title = fmt.Sprintf("## [PASS] %s (%dms)\n", safeName, o.output.Elapsed.Milliseconds())
		}
		cost := utf8cap.EscapedLen(title)
		room := allocs[i] - cost
		var body string
		switch {
		case room <= 0:
			body = "..."
		case full:
			body = fitToolText(bodies[i], room, room, true, false)
		default:
			body = formatGenericPassingOutput(bodies[i], room, room)
		}
		// Only borrow failure space for warnings or decisions lost in the normal fit.
		if allocs[i] < share {
			var evidence []string
			missing := false
			for line := range strings.SplitSeq(bodies[i], "\n") {
				if scanLineHints(line, false)&(lineHintDiagWarn|lineHintDecision) == 0 {
					continue
				}
				if genericDiagWarnRE.MatchString(line) || decisionLineRE.MatchString(line) {
					evidence = append(evidence, line)
					missing = missing || !strings.Contains(body, line)
				}
			}
			if missing {
				body = summarizePassingLines(evidence, share-cost, share-cost, "... ")
			}
		}
		out[i] = title + body
	}
	return out
}

func sanitizeCheckText(s string) string {
	clean := filters.StripANSIAndProgress(s)
	redacted, _ := security.Redact(clean)
	return redacted
}
