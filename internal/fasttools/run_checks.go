package fasttools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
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
	spec             normalizedCheck
	skippedForBudget bool
	passed           bool
	output           sandbox.Output
	err              error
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

	root, _, err := d.Workspace.Root(ctx, args.Cwd, c.Session)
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
	sem := make(chan struct{}, concurrency)
	var wg sync.WaitGroup

	for i, sp := range specs {
		wg.Add(1)
		go func(idx int, nc normalizedCheck) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				outcomes[idx] = checkOutcome{spec: nc, skippedForBudget: true}
				return
			}
			defer func() { <-sem }()

			remaining := time.Until(callDeadline)
			if remaining < 500*time.Millisecond {
				outcomes[idx] = checkOutcome{spec: nc, skippedForBudget: true}
				return
			}
			effTimeout := nc.timeout
			if remaining < effTimeout {
				effTimeout = remaining
			}
			if effTimeout < 100*time.Millisecond {
				effTimeout = 100 * time.Millisecond
			}

			out, execErr := sandbox.ShellExec(ctx, nc.command, nc.dir, effTimeout)
			passed := execErr == nil && !out.TimedOut && out.ExitCode == 0
			outcomes[idx] = checkOutcome{
				spec:   nc,
				passed: passed,
				output: out,
				err:    execErr,
			}
		}(i, sp)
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
	perCheckBodies := make([]string, len(outcomes))
	var totalRawBytes int64
	var summaryNames []string
	var firstFailName string
	var firstFailExcerpt string
	var firstFailCmd string
	var firstFailExit int
	hasFirstFailExit := false
	firstFailTimedOut := false

	for i, o := range outcomes {
		if i < 3 {
			summaryNames = append(summaryNames, o.spec.name)
		}
		if o.skippedForBudget {
			blocks[i] = fmt.Sprintf("## [SKIPPED] %s\n$ %s\n[NOT RUN: %ds MCP call budget exhausted]", o.spec.name, o.spec.command, budgetSecDisplay)
			continue
		}

		combined := combineVerifyOutput(o.output.Stdout, o.output.Stderr)
		totalRawBytes += int64(len(combined))

		badge := fmt.Sprintf("FAIL (exit %d)", o.output.ExitCode)
		isSpawnErr := o.err != nil && o.output.ExitCode == 0 && !o.output.TimedOut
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
			} else if strings.TrimSpace(combined) == "" {
				body = "(no output)"
			} else {
				body = combined
			}
			blocks[i] = fmt.Sprintf("## [%s] %s (%dms)\n$ %s\n%s%s", badge, o.spec.name, o.output.Elapsed.Milliseconds(), o.spec.command, truncNotice, body)
		} else {
			if isSpawnErr {
				body = fmt.Sprintf("spawn error: %v", o.err)
			} else if o.passed {
				if rule, ok := filters.Match(filters.Builtin(), o.spec.command, security.ShellAuto); ok {
					body = filters.Apply(rule, []byte(combined), o.output.ExitCode, utf8cap.Budget(maxChars))
				} else {
					body = filters.TruncateHeadTailUTF8(filters.StripANSIAndProgress(combined), maxChars, "\n... [output truncated] ...\n")
				}
			} else {
				compacted, _ := filters.CompactFailureWithErrorAnchors(filters.StripANSIAndProgress(combined), maxChars)
				body = compacted
			}
			if strings.TrimSpace(body) == "" {
				body = "(no output)"
			}
			if o.passed {
				blocks[i] = fmt.Sprintf("- [PASS %dms] %s (`%s`): %s%s", o.output.Elapsed.Milliseconds(), o.spec.name, o.spec.command, truncNotice, body)
			} else {
				blocks[i] = fmt.Sprintf("## [%s %dms] %s\n$ %s\n%s%s", badge, o.output.Elapsed.Milliseconds(), o.spec.name, o.spec.command, truncNotice, body)
			}
		}
		perCheckBodies[i] = body

		if !o.passed && (firstFailCmd == "" || (firstFailTimedOut && !o.output.TimedOut)) {
			firstFailName = o.spec.name
			firstFailCmd = o.spec.command
			firstFailExcerpt = body
			firstFailExit = o.output.ExitCode
			hasFirstFailExit = !isSpawnErr || o.output.ExitCode != 0
			firstFailTimedOut = o.output.TimedOut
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
		} else if !o.output.TimedOut && !o.skippedForBudget {
			isSpawnErr := o.err != nil && o.output.ExitCode == 0 && !o.output.TimedOut
			if !isSpawnErr || o.output.ExitCode != 0 {
				exitVal := o.output.ExitCode
				item.ExitCode = &exitVal
			}
			item.FailureExcerpt = perCheckBodies[i]
			failedCmds = append(failedCmds, item)
		}
	}
	isPureTimeout := len(failedCmds) == 0 && anyTimedOut
	outcomeStr := "pass"
	if isPureTimeout {
		outcomeStr = "timeout"
	} else if !allPassed {
		outcomeStr = "fail"
	}
	var topExit *int
	if allPassed {
		zero := 0
		topExit = &zero
	} else if hasFirstFailExit {
		topExit = &firstFailExit
	}
	d.recordVerification(sessID, store.Verification{
		Kind:            "test",
		Name:            firstFailName,
		Command:         verCmd,
		RuleID:          "run_checks",
		ExitCode:        topExit,
		Passed:          &allPassed,
		Outcome:         outcomeStr,
		TimedOut:        isPureTimeout,
		Summary:         summaryHeader,
		FailureExcerpt:  firstFailExcerpt,
		Worktree:        string(root.Real()),
		Cwd:             string(root.Real()),
		BatchCommands:   batchCmds,
		PassedCommands:  passedCmds,
		FailedCommands:  failedCmds,
		BatchTotalCount: len(specs),
	})

	return mcp.Fitted(func(b utf8cap.Budget) mcp.Payload {
		avail := int(b)
		if maxChars < avail || avail <= 0 {
			avail = maxChars
		}
		headerCost := utf8cap.EscapedLen(summaryHeader) + 2
		bodyBudget := avail - headerCost
		if bodyBudget < 200 {
			bodyBudget = 200
		}
		fittedBody := fitSectionsWaterFill(blocks, bodyBudget, utf8cap.Budget(bodyBudget), "\n\n")
		text := summaryHeader
		if fittedBody != "" {
			text = summaryHeader + "\n\n" + fittedBody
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
