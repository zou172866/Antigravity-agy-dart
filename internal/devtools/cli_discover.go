package devtools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"agy-dart/internal/config"
	"agy-dart/internal/filters"
	"agy-dart/internal/lazyre"
	"agy-dart/internal/security"
)

const (
	DefaultDiscoverDays            = DefaultRetroDays
	DefaultDiscoverRecent          = DefaultRetroRecent
	DefaultDiscoverMaxBudgetMs     = DefaultRetroMaxBudgetMs
	maxDiscoverTranscriptBytes     = maxRetroTranscriptBytes
	maxDiscoverSuggestedRules      = 5
	discoverSuggestMinTotalBytes   = 4096
	discoverSuggestMinRepeatBytes  = 2048
	discoverSuggestDefaultMaxLines = 80
)

var (
	// Prefer transcript_full.jsonl so 4-45 KB outputs are not collapsed by compact log folding.
	discoverPreferredSubpaths = [][]string{
		{".system_generated", "logs", "transcript_full.jsonl"},
		{".system_generated", "transcript_full.jsonl"},
		{"transcript_full.jsonl"},
		{".system_generated", "logs", "transcript.jsonl"},
		{".system_generated", "transcript.jsonl"},
		{"transcript.jsonl"},
	}

	discoverShellTools = map[string]bool{
		"run_command":  true,
		"bash":         true,
		"pwsh":         true,
		"exec_command": true,
	}

	discoverSubcommandCLIs = map[string]bool{
		"adb": true, "apt": true, "apt-get": true, "aws": true, "az": true,
		"agy-dart": true, "brew": true, "bun": true, "bundle": true, "cargo": true,
		"choco": true, "claude": true, "codex": true, "composer": true,
		"conda": true, "dart": true, "dnf": true, "docker": true, "dotnet": true,
		"fastlane": true, "flutter": true, "gcloud": true, "gh": true, "git": true,
		"glab": true, "go": true, "gradle": true, "gradlew": true, "helm": true,
		"just": true, "kubectl": true, "make": true, "mix": true,
		"mvn": true, "mvnw": true, "npm": true, "npx": true,
		"openssl": true, "orca": true, "pdm": true, "pip": true, "pip3": true,
		"pnpm": true, "pod": true, "podman": true, "poetry": true,
		"python": true, "python3": true, "rails": true, "rye": true,
		"scoop": true, "swift": true, "systemctl": true, "terraform": true,
		"tofu": true, "uv": true, "winget": true, "yarn": true, "yum": true,
	}

	discoverEnvAssignRE       = lazyre.New(`^[A-Za-z_][A-Za-z0-9_]*=`)
	discoverSafeExeTokenRE    = lazyre.New(`^[a-z0-9][a-z0-9._-]{0,31}$`)
	discoverSafeSubcmdTokenRE = lazyre.New(`^[a-z][a-z0-9_-]{0,23}$`)
	discoverSlugInvalidRE     = lazyre.New(`[^a-zA-Z0-9._-]+`)

	discoverHeaderMetaRE      = lazyre.New(`(?i)^(?:Created At|Completed At|Duration|A pre-tool hook changed\b)`)
	discoverHeaderExitRE      = lazyre.New(`(?i)^(?:Command\s+)?exited with code\s+(-?\d+)\.?\s*$`)
	discoverHeaderOutLabelRE  = lazyre.New(`(?i)^(?:Command output|Log output):\s*$`)
	discoverHeaderNoOutRE     = lazyre.New(`(?i)^No output from the command\.?\s*$`)
	discoverBgLaunchLineRE    = lazyre.New(`(?i)^(?:tool is running as a background task|command is still running in the background|running as a background task|background task with task id)\b`)
	discoverSpillBannerRE     = lazyre.New(`(?i)(?:^|\n)The tool's output was truncated due to being too long\.`)
	discoverCompactTruncRE    = lazyre.New(`(?i)(?:^|\n)<truncated\s+\d+(?:\s+of\s+\d+)?\s+bytes\b[^>]*>`)
	discoverPendingStatusRE   = lazyre.New(`(?i)^(?:RUNNING|PENDING|QUEUED|IN_PROGRESS)$`)
	discoverCanceledStatusRE  = lazyre.New(`(?i)^(?:CANCELED|CANCELLED|ABORTED|INTERRUPTED)$`)
	discoverCanceledContentRE = lazyre.New(`(?i)(?:tool execution was cancel(?:ed|led)|user cancel(?:ed|led)|command (?:was )?cancel(?:ed|led))`)
)

type CLIDiscoverSummary struct {
	TotalShellCalls      int            `json:"totalShellCalls"`
	Filtered             int            `json:"filtered"`
	Exempt               int            `json:"exempt"`
	Missed               int            `json:"missed"`
	Insufficient         int            `json:"insufficient"`
	IDPaired             int            `json:"idPaired"`
	TurnVerified         int            `json:"turnVerified"`
	FilteredByReason     map[string]int `json:"filteredByReason"`
	ExemptByReason       map[string]int `json:"exemptByReason"`
	InsufficientByReason map[string]int `json:"insufficientByReason"`
}

type CLIDiscoverMissedFamily struct {
	Family              string `json:"family"`
	Calls               int    `json:"calls"`
	Sessions            int    `json:"sessions"`
	TotalObservedBytes  int64  `json:"totalObservedBytes"`
	MedianObservedBytes int64  `json:"medianObservedBytes"`
	MaxObservedBytes    int64  `json:"maxObservedBytes"`
	IDPairedCalls       int    `json:"idPairedCalls"`
	TurnVerifiedCalls   int    `json:"turnVerifiedCalls"`
	SampleStatus        string `json:"sampleStatus"`
}

type CLIDiscoverFilterSuggestion struct {
	ID                 string `json:"id"`
	Family             string `json:"family"`
	Match              string `json:"match"`
	MaxLines           int    `json:"maxLines"`
	PreserveTailOnFail bool   `json:"preserveTailOnFail"`
	Calls              int    `json:"calls"`
	Sessions           int    `json:"sessions"`
	TotalObservedBytes int64  `json:"totalObservedBytes"`
}

type CLIDiscoverSuggestedFiltersDoc struct {
	ReadOnly bool                          `json:"readOnly"`
	Note     string                        `json:"note"`
	Rules    []CLIDiscoverFilterSuggestion `json:"rules"`
}

type CLIDiscoverReport struct {
	Mode                  string                          `json:"mode"`
	WindowDays            int                             `json:"windowDays"`
	RecentLimit           int                             `json:"recentLimit"`
	WorkspaceFilter       *string                         `json:"workspaceFilter"`
	SessionsDiscovered    int                             `json:"sessionsDiscovered"`
	SessionsScanned       int                             `json:"sessionsScanned"`
	SessionsMatched       int                             `json:"sessionsMatched"`
	FullSessions          int                             `json:"fullSessions"`
	CompactSessions       int                             `json:"compactSessions"`
	TailTruncatedSessions int                             `json:"tailTruncatedSessions"`
	BudgetTruncated       bool                            `json:"budgetTruncated"`
	Truncated             bool                            `json:"truncated"`
	ElapsedMs             int64                           `json:"elapsedMs"`
	Summary               CLIDiscoverSummary              `json:"summary"`
	Missed                []CLIDiscoverMissedFamily       `json:"missed"`
	SuggestedFilters      *CLIDiscoverSuggestedFiltersDoc `json:"suggestedFilters,omitempty"`
}

type discoverLine struct {
	step      map[string]any
	malformed bool
}

type discoverParsedCall struct {
	isShell    bool
	cmd        string
	cwd        string
	args       map[string]any
	callID     string
	idConflict bool
}

type discoverParsedResult struct {
	step        map[string]any
	resID       string
	conflictIDs []string
	idConflict  bool
}

type discoverReceiptKind uint8

const (
	discoverReceiptNone discoverReceiptKind = iota
	discoverReceiptCompleted
	discoverReceiptBackgroundLaunch
	discoverReceiptTruncatedOrSpilled
)

type discoverReceiptCheck struct {
	kind          discoverReceiptKind
	observedBytes int64
	hasBody       bool
	insufficient  string
}

type discoverMissedAcc struct {
	family       string
	calls        int
	sessions     map[string]struct{}
	bytes        []int64
	totalBytes   int64
	maxBytes     int64
	idPaired     int
	turnVerified int
}

// RunCLIDiscover executes bounded offline transcript discovery for `audit cli --discover`
// and formats the result as JSON or Markdown. It never accesses SQLite, never re-runs
// commands, and never modifies user or project filter configuration files.
func RunCLIDiscover(ctx context.Context, env config.Env, opts CLIAuditOptions) (string, error) {
	rep := AuditCLIDiscover(ctx, env, opts)
	if opts.JSON {
		return formatJSON(rep)
	}
	return formatCLIDiscoverMarkdown(rep), nil
}

// AuditCLIDiscover performs the read-only bounded offline transcript scan.
func AuditCLIDiscover(_ context.Context, env config.Env, opts CLIAuditOptions) CLIDiscoverReport {
	start := time.Now()
	if env == nil {
		env = config.OSEnv()
	}
	cfg := config.Load(env)

	safeDays := opts.Days
	if safeDays < 1 {
		safeDays = DefaultDiscoverDays
	} else if safeDays > 365 {
		safeDays = 365
	}
	safeRecent := opts.Recent
	if safeRecent < 1 {
		safeRecent = DefaultDiscoverRecent
	} else if safeRecent > 200 {
		safeRecent = 200
	}
	safeBudgetMs := opts.MaxBudgetMs
	if safeBudgetMs < 100 {
		safeBudgetMs = DefaultDiscoverMaxBudgetMs
	} else if safeBudgetMs > 10000 {
		safeBudgetMs = 10000
	}
	deadline := start.Add(time.Duration(safeBudgetMs) * time.Millisecond)

	nowMs := opts.NowMs
	if nowMs <= 0 {
		nowMs = time.Now().UnixMilli()
	}
	windowStartMs := nowMs - int64(safeDays)*86400000

	resolvedWorkspace := ""
	var wsFilterPtr *string
	if ws := strings.TrimSpace(opts.Workspace); ws != "" {
		if abs, err := filepath.Abs(ws); err == nil {
			resolvedWorkspace = abs
			label := shortRetroWorkspaceLabel(abs)
			wsFilterPtr = &label
		}
	}

	roots := resolveRetroBrainRoots(env, opts.BrainRoots)
	extraBuf := 0
	if resolvedWorkspace != "" {
		extraBuf = safeRecent
	}
	candidates, totalDiscovered, budgetTruncated := discoverTranscriptsWithSubpaths(
		roots, windowStartMs, safeRecent, deadline, extraBuf, discoverPreferredSubpaths,
	)

	summary := CLIDiscoverSummary{
		FilteredByReason:     make(map[string]int),
		ExemptByReason:       make(map[string]int),
		InsufficientByReason: make(map[string]int),
	}
	missedMap := make(map[string]*discoverMissedAcc)

	sessionsScanned := 0
	sessionsMatched := 0
	fullSessions := 0
	compactSessions := 0
	tailTruncatedSessions := 0

	for _, cand := range candidates {
		if sessionsMatched >= safeRecent {
			break
		}
		if time.Now().After(deadline) {
			budgetTruncated = true
			break
		}

		lines, tailTrunc, lineBudgetHit := readDiscoverTranscriptLinesBounded(cand.filePath, maxDiscoverTranscriptBytes, deadline)
		if lineBudgetHit {
			budgetTruncated = true
		}
		if tailTrunc {
			tailTruncatedSessions++
		}
		if len(lines) == 0 {
			if lineBudgetHit {
				break
			}
			continue
		}
		sessionsScanned++
		isFull := strings.EqualFold(filepath.Base(cand.filePath), "transcript_full.jsonl")
		if isFull {
			fullSessions++
		} else {
			compactSessions++
		}

		validSteps := make([]map[string]any, 0, len(lines))
		for _, ln := range lines {
			if !ln.malformed && ln.step != nil {
				validSteps = append(validSteps, ln.step)
			}
		}
		if len(validSteps) == 0 {
			continue
		}

		wsInfo := inferRetroSessionWorkspaces(validSteps)
		if resolvedWorkspace != "" && !retroWorkspaceMatches(wsInfo, resolvedWorkspace) {
			continue
		}
		sessionsMatched++

		scanDiscoverSession(cand.convID, lines, wsInfo.primary, resolvedWorkspace, cfg, env, deadline, &budgetTruncated, &summary, missedMap)
		if budgetTruncated {
			break
		}
	}

	missed := buildMissedRanking(missedMap)
	var suggested *CLIDiscoverSuggestedFiltersDoc
	if opts.SuggestFilters {
		suggested = buildSuggestedFiltersDraft(missed)
	}

	return CLIDiscoverReport{
		Mode:                  "discover",
		WindowDays:            safeDays,
		RecentLimit:           safeRecent,
		WorkspaceFilter:       wsFilterPtr,
		SessionsDiscovered:    totalDiscovered,
		SessionsScanned:       sessionsScanned,
		SessionsMatched:       sessionsMatched,
		FullSessions:          fullSessions,
		CompactSessions:       compactSessions,
		TailTruncatedSessions: tailTruncatedSessions,
		BudgetTruncated:       budgetTruncated,
		Truncated:             tailTruncatedSessions > 0 || budgetTruncated,
		ElapsedMs:             time.Since(start).Milliseconds(),
		Summary:               summary,
		Missed:                missed,
		SuggestedFilters:      suggested,
	}
}

func retroWorkspaceMatches(wsInfo retroWorkspaceInfo, resolvedWorkspace string) bool {
	for _, p := range wsInfo.explicitRaw {
		if isPathInsideOrEqual(p, resolvedWorkspace) {
			return true
		}
	}
	for _, p := range wsInfo.toolCwdRaw {
		if isPathInsideOrEqual(p, resolvedWorkspace) {
			return true
		}
	}
	for _, p := range wsInfo.touchedPaths {
		if isPathInsideOrEqual(p, resolvedWorkspace) {
			return true
		}
	}
	return false
}

func readDiscoverTranscriptLinesBounded(filePath string, maxBytes int64, deadline time.Time) ([]discoverLine, bool, bool) {
	f, err := os.Open(filePath)
	if err != nil {
		return nil, false, false
	}
	defer func() { _ = f.Close() }()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() == 0 {
		return nil, false, false
	}

	tailTruncated := false
	var chunk []byte
	if st.Size() <= maxBytes {
		chunk, err = io.ReadAll(f)
		if err != nil {
			return nil, false, false
		}
	} else {
		tailTruncated = true
		start := st.Size() - maxBytes - 1
		if _, err := f.Seek(start, io.SeekStart); err != nil {
			return nil, true, false
		}
		buf := make([]byte, maxBytes+1)
		n, rErr := io.ReadFull(f, buf)
		if rErr != nil && !errors.Is(rErr, io.EOF) && !errors.Is(rErr, io.ErrUnexpectedEOF) {
			return nil, true, false
		}
		chunk = buf[:n]
		if nl := bytes.IndexByte(chunk, '\n'); nl >= 0 {
			chunk = chunk[nl+1:]
		} else {
			chunk = nil
		}
	}

	rawLines := bytes.Split(chunk, []byte{'\n'})
	out := make([]discoverLine, 0, len(rawLines))
	for idx, line := range rawLines {
		if idx&63 == 0 && time.Now().After(deadline) {
			return out, tailTruncated, true
		}
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) == 0 {
			continue
		}
		if trimmed[0] != '{' {
			out = append(out, discoverLine{malformed: true})
			continue
		}
		var m map[string]any
		if json.Unmarshal(trimmed, &m) != nil || m == nil {
			out = append(out, discoverLine{malformed: true})
			continue
		}
		out = append(out, discoverLine{step: m})
	}
	return out, tailTruncated, false
}

func scanDiscoverSession(
	convID string,
	lines []discoverLine,
	sessionWorkspace string,
	resolvedWorkspace string,
	cfg config.Snapshot,
	env config.Env,
	deadline time.Time,
	budgetTruncated *bool,
	summary *CLIDiscoverSummary,
	missedMap map[string]*discoverMissedAcc,
) {
	recordFiltered := func(reason string) {
		summary.Filtered++
		summary.FilteredByReason[reason]++
	}
	recordExempt := func(reason string) {
		summary.Exempt++
		summary.ExemptByReason[reason]++
	}
	recordInsufficient := func(reason string) {
		summary.Insufficient++
		summary.InsufficientByReason[reason]++
	}

	// Track IDs previously seen on calls within the same owner in this scanned window
	// to avoid cross-turn duplicate ID collisions.
	seenCallIDsByOwner := make(map[string]int)
	for _, ln := range lines {
		if ln.malformed || ln.step == nil || !isDiscoverPlannerStep(ln.step) {
			continue
		}
		owner := discoverStepOwnerKey(ln.step)
		for _, pc := range extractDiscoverCalls(ln.step) {
			if pc.callID != "" {
				seenCallIDsByOwner[owner+"\x00"+pc.callID]++
			}
		}
	}

	for i := 0; i < len(lines); i++ {
		if i&31 == 0 && time.Now().After(deadline) {
			*budgetTruncated = true
			return
		}
		ln := lines[i]
		if ln.malformed || ln.step == nil || !isDiscoverPlannerStep(ln.step) {
			continue
		}

		calls := extractDiscoverCalls(ln.step)
		if len(calls) == 0 {
			continue
		}
		shellCallCount := 0
		shellCallIdx := -1
		for idx, pc := range calls {
			if pc.isShell {
				shellCallCount++
				shellCallIdx = idx
			}
		}
		if shellCallCount == 0 {
			continue
		}

		plannerOwner := discoverStepOwnerKey(ln.step)
		plannerWorker := isDiscoverWorkerStep(ln.step)
		plannerCwd := decodeDiscoverCommandArg(ln.step["cwd"])

		// Collect result segment strictly bounded by next planner or user step.
		var following []discoverParsedResult
		cleanContiguous := !plannerWorker
		for j := i + 1; j < len(lines); j++ {
			nxt := lines[j]
			if nxt.malformed || nxt.step == nil {
				cleanContiguous = false
				continue
			}
			if isDiscoverTurnBoundary(nxt.step) {
				break
			}
			nxtWorker := isDiscoverWorkerStep(nxt.step)
			nxtOwner := discoverStepOwnerKey(nxt.step)
			sameOwner := nxtWorker == plannerWorker &&
				(plannerOwner == nxtOwner || (plannerOwner != "" && nxtOwner == ""))
			if !sameOwner {
				cleanContiguous = false
				continue
			}
			if isDiscoverResultStep(nxt.step) {
				rid, conflictIDs, conflict := extractDiscoverResultID(nxt.step)
				following = append(following, discoverParsedResult{
					step:        nxt.step,
					resID:       rid,
					conflictIDs: conflictIDs,
					idConflict:  conflict,
				})
				continue
			}
			cleanContiguous = false
		}

		anyID := false
		batchCallIDCount := make(map[string]int, len(calls))
		for _, pc := range calls {
			if pc.callID != "" || pc.idConflict {
				anyID = true
			}
			if pc.callID != "" {
				batchCallIDCount[pc.callID]++
			}
		}
		batchResIDCount := make(map[string]int, len(following))
		resByID := make(map[string]int, len(following))
		resConflictByID := make(map[string]bool)
		for rIdx, res := range following {
			if res.resID != "" || res.idConflict {
				anyID = true
			}
			if res.idConflict {
				for _, cid := range res.conflictIDs {
					resConflictByID[cid] = true
				}
			}
			if res.resID != "" {
				batchResIDCount[res.resID]++
				if _, exists := resByID[res.resID]; !exists {
					resByID[res.resID] = rIdx
				}
			}
		}

		// Precompute TurnVerified Antigravity eligibility once per batch.
		turnVerifiedIdx := -1
		turnVerifiedReason := ""
		var turnVerifiedCheck discoverReceiptCheck
		if !anyID {
			if !cleanContiguous {
				turnVerifiedReason = "turn_not_contiguous_without_id"
			} else if shellCallCount > 1 {
				turnVerifiedReason = "parallel_shell_calls_without_id"
			} else if len(calls) != len(following) {
				turnVerifiedReason = "turn_count_mismatch_without_id"
			} else {
				receiptCount := 0
				receiptIdx := -1
				var soleCheck discoverReceiptCheck
				for rIdx, res := range following {
					chk := inspectAntigravityShellReceipt(res.step)
					if chk.kind != discoverReceiptNone {
						receiptCount++
						receiptIdx = rIdx
						soleCheck = chk
					}
				}
				if receiptCount == 1 && receiptIdx == shellCallIdx {
					turnVerifiedIdx = receiptIdx
					turnVerifiedCheck = soleCheck
				} else {
					turnVerifiedReason = "unverified_shell_receipt_without_id"
				}
			}
		}

		for cIdx, pc := range calls {
			if !pc.isShell {
				continue
			}
			cmd := strings.TrimSpace(pc.cmd)
			if cmd == "" {
				continue
			}
			summary.TotalShellCalls++

			// 1. Self-invocation (cli-filter wrapper) is always already filtered.
			if filters.IsSelfInvocation(cmd) {
				recordFiltered("self_invocation")
				continue
			}

			// 2. Call-side async/daemon bypass (matches PreToolUse hook ordering).
			if isDiscoverAsyncOrDaemonCall(pc.args, cfg.CLIFilterAsyncBypassMs) {
				recordExempt("async_or_daemon")
				continue
			}

			// 3. Single-source-of-truth filter & ShellSafe evaluation.
			callCwd := pc.cwd
			if callCwd == "" {
				callCwd = plannerCwd
			}
			if callCwd == "" {
				callCwd = sessionWorkspace
			}
			fallbackCwd := sessionWorkspace
			if fallbackCwd == "" {
				fallbackCwd = resolvedWorkspace
			}
			eval := filters.EvaluateCommand(cmd, filters.MatchOptions{
				Cwd:         callCwd,
				FallbackCwd: fallbackCwd,
				Env:         env,
				Shell:       security.ShellAuto,
			})
			switch eval.Status {
			case filters.EvalSelfInvocation:
				recordFiltered("self_invocation")
				continue
			case filters.EvalMatched:
				recordFiltered("matched_rule")
				continue
			case filters.EvalUnsafeShell:
				recordExempt("unsafe_shell")
				continue
			case filters.EvalCoreSkipFlag:
				recordExempt("core_skip_flag")
				continue
			case filters.EvalShortIS:
				recordExempt("short_is_flag")
				continue
			case filters.EvalRuleSkipFlag:
				recordExempt("rule_skip_flag")
				continue
			case filters.EvalCommandTooLong:
				recordExempt("command_too_long")
				continue
			case filters.EvalEmpty:
				continue
			}

			// 4. EvalUnmatched: pair strictly to verify observed output.
			var (
				pairedStep  map[string]any
				pairingMode string
				preCheck    *discoverReceiptCheck
			)
			if anyID {
				if pc.idConflict {
					recordInsufficient("conflicting_tool_call_id")
					continue
				}
				if pc.callID == "" {
					recordInsufficient("missing_tool_call_id")
					continue
				}
				ownerKey := plannerOwner + "\x00" + pc.callID
				if batchCallIDCount[pc.callID] > 1 || seenCallIDsByOwner[ownerKey] > 1 || batchResIDCount[pc.callID] > 1 || resConflictByID[pc.callID] {
					recordInsufficient("duplicate_tool_call_id")
					continue
				}
				rIdx, ok := resByID[pc.callID]
				if !ok {
					recordInsufficient("unpaired_tool_call")
					continue
				}
				if following[rIdx].idConflict {
					recordInsufficient("conflicting_tool_call_id")
					continue
				}
				pairedStep = following[rIdx].step
				pairingMode = "id"
			} else {
				if turnVerifiedIdx < 0 || cIdx != shellCallIdx {
					recordInsufficient(turnVerifiedReason)
					continue
				}
				pairedStep = following[turnVerifiedIdx].step
				pairingMode = "turn_verified"
				chkCopy := turnVerifiedCheck
				preCheck = &chkCopy
			}

			if pairingMode == "id" {
				summary.IDPaired++
			} else {
				summary.TurnVerified++
			}

			// 5. Inspect paired result payload without following external files or stripping body.
			outcome := evaluatePairedDiscoverResult(pairedStep, pairingMode, preCheck)
			switch outcome.category {
			case "filtered":
				recordFiltered(outcome.reason)
			case "exempt":
				recordExempt(outcome.reason)
			case "insufficient":
				recordInsufficient(outcome.reason)
			case "missed":
				family := sanitizeCommandFamily(eval.Inner)
				summary.Missed++
				acc := missedMap[family]
				if acc == nil {
					acc = &discoverMissedAcc{
						family:   family,
						sessions: make(map[string]struct{}),
					}
					missedMap[family] = acc
				}
				acc.calls++
				acc.sessions[convID] = struct{}{}
				acc.bytes = append(acc.bytes, outcome.observedBytes)
				acc.totalBytes += outcome.observedBytes
				if outcome.observedBytes > acc.maxBytes {
					acc.maxBytes = outcome.observedBytes
				}
				if pairingMode == "id" {
					acc.idPaired++
				} else {
					acc.turnVerified++
				}
			}
		}
	}
}

type pairedDiscoverOutcome struct {
	category      string
	reason        string
	observedBytes int64
}

func evaluatePairedDiscoverResult(step map[string]any, pairingMode string, preCheck *discoverReceiptCheck) pairedDiscoverOutcome {
	rawText := extractDiscoverResultText(step)
	parsed := parseDiscoverHarnessBody(rawText)

	// Background launch receipt is explicitly exempt and never counted as missed bytes.
	if (preCheck != nil && preCheck.kind == discoverReceiptBackgroundLaunch) || parsed.isBackgroundLaunch {
		return pairedDiscoverOutcome{category: "exempt", reason: "background_launch"}
	}

	// Historical cli-filter output marker confirms it was already filtered.
	if strings.Contains(rawText, "[agy-dart cli-filter:") {
		return pairedDiscoverOutcome{category: "filtered", reason: "output_marker"}
	}

	if hasDiscoverTruncatedContentField(step) {
		return pairedDiscoverOutcome{category: "insufficient", reason: "truncated_field"}
	}
	if parsed.isTruncatedOrSpill || discoverSpillBannerRE.MatchString(rawText) {
		return pairedDiscoverOutcome{category: "insufficient", reason: "output_spilled"}
	}
	if discoverCompactTruncRE.MatchString(rawText) {
		return pairedDiscoverOutcome{category: "insufficient", reason: "output_truncated"}
	}

	status := strings.TrimSpace(discoverStrField(step, "status"))
	if discoverPendingStatusRE.MatchString(status) {
		return pairedDiscoverOutcome{category: "insufficient", reason: "pending_result"}
	}
	_, hasExit := discoverFiniteExitCode(step)
	if discoverCanceledStatusRE.MatchString(status) {
		return pairedDiscoverOutcome{category: "insufficient", reason: "canceled_result"}
	}
	if parsed.hasHarnessBoundary {
		if discoverCanceledContentRE.MatchString(rawText[:parsed.bodyStart]) {
			return pairedDiscoverOutcome{category: "insufficient", reason: "canceled_result"}
		}
	} else if !hasExit && discoverCanceledContentRE.MatchString(rawText) {
		return pairedDiscoverOutcome{category: "insufficient", reason: "canceled_result"}
	}

	if preCheck != nil {
		if preCheck.insufficient != "" {
			return pairedDiscoverOutcome{category: "insufficient", reason: preCheck.insufficient}
		}
		if preCheck.hasBody {
			return pairedDiscoverOutcome{category: "missed", observedBytes: preCheck.observedBytes}
		}
	}

	// ID-paired path: strip leading Antigravity harness headers if present; otherwise rawText is the output.
	if parsed.hasHarnessBoundary {
		return pairedDiscoverOutcome{category: "missed", observedBytes: int64(len(parsed.body))}
	}
	if pairingMode == "id" {
		if rawText == "" {
			if !hasExit && status == "" {
				return pairedDiscoverOutcome{category: "insufficient", reason: "empty_unconfirmed_result"}
			}
		}
		return pairedDiscoverOutcome{category: "missed", observedBytes: int64(len(rawText))}
	}
	return pairedDiscoverOutcome{category: "insufficient", reason: "unverified_shell_receipt_without_id"}
}

type parsedHarnessBody struct {
	hasHeaderExit      bool
	headerExitCode     int
	hasHarnessBoundary bool
	isNoOutput         bool
	isBackgroundLaunch bool
	isTruncatedOrSpill bool
	bodyStart          int
	body               string
}

func parseDiscoverHarnessBody(rawText string) parsedHarnessBody {
	var res parsedHarnessBody
	if rawText == "" {
		return res
	}
	pos := 0
	n := len(rawText)
	sawAnyHeader := false
	for lineIdx := 0; pos < n && lineIdx < 16; lineIdx++ {
		lineEnd := strings.IndexByte(rawText[pos:], '\n')
		var line string
		nextPos := n
		if lineEnd >= 0 {
			line = rawText[pos : pos+lineEnd]
			nextPos = pos + lineEnd + 1
		} else {
			line = rawText[pos:]
		}
		trimmed := strings.TrimSpace(strings.TrimRight(line, "\r"))

		if trimmed == "" {
			if sawAnyHeader {
				pos = nextPos
				continue
			}
			break
		}
		if discoverHeaderMetaRE.MatchString(trimmed) {
			sawAnyHeader = true
			pos = nextPos
			continue
		}
		if discoverBgLaunchLineRE.MatchString(trimmed) {
			res.isBackgroundLaunch = true
			return res
		}
		if strings.HasPrefix(strings.ToLower(trimmed), "the tool's output was truncated due to being too long.") ||
			strings.HasPrefix(strings.ToLower(trimmed), "here is a preview with the middle of the output truncated:") {
			sawAnyHeader = true
			res.isTruncatedOrSpill = true
			pos = nextPos
			continue
		}
		if m := discoverHeaderExitRE.FindStringSubmatch(trimmed); len(m) == 2 {
			if code, err := strconv.Atoi(m[1]); err == nil {
				res.hasHeaderExit = true
				res.headerExitCode = code
				sawAnyHeader = true
				pos = nextPos
				continue
			}
		}
		if discoverHeaderNoOutRE.MatchString(trimmed) {
			rest := strings.TrimSpace(rawText[nextPos:])
			if rest == "" {
				res.hasHarnessBoundary = true
				res.isNoOutput = true
				res.bodyStart = nextPos
				res.body = ""
				return res
			}
			break
		}
		if discoverHeaderOutLabelRE.MatchString(trimmed) {
			res.hasHarnessBoundary = true
			res.bodyStart = nextPos
			if nextPos <= n {
				res.body = rawText[nextPos:]
			}
			return res
		}
		break
	}
	return res
}

// inspectAntigravityShellReceipt checks strict structural evidence that a GENERIC/TOOL_RESULT
// step is an Antigravity shell command receipt (never satisfied by plain body text alone).
func inspectAntigravityShellReceipt(step map[string]any) discoverReceiptCheck {
	rawText := extractDiscoverResultText(step)
	parsed := parseDiscoverHarnessBody(rawText)

	if parsed.isBackgroundLaunch {
		return discoverReceiptCheck{kind: discoverReceiptBackgroundLaunch}
	}

	exitCode, hasExit := discoverFiniteExitCode(step)
	if !hasExit {
		return discoverReceiptCheck{kind: discoverReceiptNone}
	}
	if parsed.hasHeaderExit && parsed.headerExitCode != exitCode {
		return discoverReceiptCheck{kind: discoverReceiptNone}
	}
	if hasDiscoverTruncatedContentField(step) {
		return discoverReceiptCheck{kind: discoverReceiptTruncatedOrSpilled, insufficient: "truncated_field"}
	}
	if parsed.isTruncatedOrSpill || discoverSpillBannerRE.MatchString(rawText) {
		return discoverReceiptCheck{kind: discoverReceiptTruncatedOrSpilled, insufficient: "output_spilled"}
	}
	if discoverCompactTruncRE.MatchString(rawText) {
		return discoverReceiptCheck{kind: discoverReceiptTruncatedOrSpilled, insufficient: "output_truncated"}
	}
	if parsed.hasHarnessBoundary {
		return discoverReceiptCheck{
			kind:          discoverReceiptCompleted,
			observedBytes: int64(len(parsed.body)),
			hasBody:       true,
		}
	}
	return discoverReceiptCheck{kind: discoverReceiptNone}
}

func isDiscoverPlannerStep(step map[string]any) bool {
	t := strings.ToUpper(strings.TrimSpace(discoverStrField(step, "type")))
	if t == "PLANNER_RESPONSE" || t == "ASSISTANT" || t == "ASSISTANT_MESSAGE" {
		return true
	}
	r := strings.ToLower(strings.TrimSpace(discoverStrField(step, "role")))
	return t == "" && r == "assistant"
}

func isDiscoverTurnBoundary(step map[string]any) bool {
	if isDiscoverPlannerStep(step) {
		return true
	}
	t := strings.ToUpper(strings.TrimSpace(discoverStrField(step, "type")))
	if t == "USER_INPUT" || t == "USER" || t == "USER_MESSAGE" {
		return true
	}
	r := strings.ToLower(strings.TrimSpace(discoverStrField(step, "role")))
	return t == "" && r == "user"
}

func isDiscoverResultStep(step map[string]any) bool {
	t := strings.ToUpper(strings.TrimSpace(discoverStrField(step, "type")))
	if t == "TOOL_RESULT" || t == "GENERIC" {
		return true
	}
	r := strings.ToLower(strings.TrimSpace(discoverStrField(step, "role")))
	return t == "" && r == "tool"
}

func isDiscoverWorkerStep(step map[string]any) bool {
	if isSubagentTranscriptStep(step) {
		return true
	}
	for _, k := range []string{"isSwarmWorker", "is_swarm_worker", "worker", "isWorker", "is_worker"} {
		if b, ok := step[k].(bool); ok && b {
			return true
		}
	}
	if src, ok := step["source"].(map[string]any); ok && src != nil {
		kind := strings.ToLower(strings.TrimSpace(discoverStrField(src, "kind")))
		if kind == "worker" || kind == "subagent" {
			return true
		}
	}
	return false
}

func discoverStepOwnerKey(step map[string]any) string {
	for _, k := range []string{"conversationId", "conversation_id"} {
		if s := strings.TrimSpace(discoverStrField(step, k)); s != "" {
			return s
		}
	}
	return ""
}

func extractDiscoverCalls(step map[string]any) []discoverParsedCall {
	raw, ok := step["tool_calls"].([]any)
	if !ok {
		raw, _ = step["toolCalls"].([]any)
	}
	if len(raw) == 0 {
		return nil
	}
	out := make([]discoverParsedCall, 0, len(raw))
	for _, item := range raw {
		cm, _ := item.(map[string]any)
		bare, args, ok := parseAuditToolCall(cm, decodeDiscoverCommandArg)
		if !ok {
			continue
		}
		callID, idConflict := extractDiscoverCallID(cm)
		isShell := discoverShellTools[bare]
		cmd := ""
		cwd := ""
		if isShell {
			cmd = decodeDiscoverCommandArg(firstNonNil(args["CommandLine"], args["command"], args["cmd"]))
			cwd = decodeDiscoverCommandArg(firstNonNil(args["Cwd"], args["cwd"]))
		}
		out = append(out, discoverParsedCall{
			isShell:    isShell,
			cmd:        cmd,
			cwd:        cwd,
			args:       args,
			callID:     callID,
			idConflict: idConflict,
		})
	}
	return out
}

func extractDiscoverCallID(cm map[string]any) (string, bool) {
	id, _, conflict := extractDistinctIDField(cm, "id", "tool_call_id", "call_id", "toolCallId")
	return id, conflict
}

func extractDiscoverResultID(step map[string]any) (string, []string, bool) {
	// Never read step["id"] on result steps (that may be a step/event ID, not a call reference).
	return extractDistinctIDField(step, "tool_call_id", "call_id", "toolCallId")
}

func extractDistinctIDField(m map[string]any, keys ...string) (string, []string, bool) {
	if m == nil {
		return "", nil, false
	}
	found := ""
	var all []string
	conflict := false
	for _, k := range keys {
		v := strings.TrimSpace(discoverStrField(m, k))
		if v == "" {
			continue
		}
		if found == "" {
			found = v
			all = append(all, v)
		} else if found != v {
			conflict = true
			all = append(all, v)
		}
	}
	if conflict {
		return "", all, true
	}
	return found, nil, false
}

func discoverStrField(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	if s, ok := m[key].(string); ok {
		return s
	}
	return ""
}

// decodeDiscoverCommandArg decodes Antigravity's double-JSON-quoted string args while
// strictly preserving internal shell quotes (never blindly slicing outer quotes).
func decodeDiscoverCommandArg(v any) string {
	s, ok := v.(string)
	if !ok {
		return ""
	}
	trimmed := strings.TrimSpace(s)
	if len(trimmed) >= 2 && trimmed[0] == '"' && trimmed[len(trimmed)-1] == '"' {
		var decoded string
		if json.Unmarshal([]byte(trimmed), &decoded) == nil {
			return strings.TrimSpace(decoded)
		}
	}
	return trimmed
}

func parseDiscoverBoolArg(args map[string]any, keys ...string) (bool, bool) {
	if args == nil {
		return false, false
	}
	for _, k := range keys {
		v, ok := args[k]
		if !ok || v == nil {
			continue
		}
		switch x := v.(type) {
		case bool:
			return x, true
		case string:
			s := strings.ToLower(strings.TrimSpace(decodeDiscoverCommandArg(x)))
			if s == "true" {
				return true, true
			}
			if s == "false" {
				return false, true
			}
		}
	}
	return false, false
}

func parseDiscoverIntArg(args map[string]any, keys ...string) (int, bool) {
	if args == nil {
		return 0, false
	}
	for _, k := range keys {
		v, ok := args[k]
		if !ok || v == nil {
			continue
		}
		switch x := v.(type) {
		case int:
			return x, true
		case int64:
			return int(x), true
		case float64:
			if float64(int(x)) == x {
				return int(x), true
			}
		case json.Number:
			if n, err := x.Int64(); err == nil {
				return int(n), true
			}
		case string:
			s := strings.TrimSpace(decodeDiscoverCommandArg(x))
			if n, err := strconv.Atoi(s); err == nil {
				return n, true
			}
		}
	}
	return 0, false
}

func isDiscoverAsyncOrDaemonCall(args map[string]any, asyncBypassMs int) bool {
	if isDaemon, ok := parseDiscoverBoolArg(args, "IsDaemon", "isDaemon", "run_in_background", "runInBackground"); ok && isDaemon {
		return true
	}
	if asyncBypassMs > 0 {
		if waitMs, ok := parseDiscoverIntArg(args, "WaitMsBeforeAsync", "waitMsBeforeAsync"); ok && waitMs >= 0 && waitMs <= asyncBypassMs {
			return true
		}
	}
	return false
}

func discoverFiniteExitCode(step map[string]any) (int, bool) {
	if step == nil {
		return 0, false
	}
	for _, k := range []string{"exit_code", "exitCode"} {
		v, ok := step[k]
		if !ok || v == nil {
			continue
		}
		switch x := v.(type) {
		case int:
			return x, true
		case int64:
			return int(x), true
		case float64:
			if float64(int(x)) == x {
				return int(x), true
			}
		case json.Number:
			if n, err := x.Int64(); err == nil {
				return int(n), true
			}
		}
	}
	return 0, false
}

func hasDiscoverTruncatedContentField(step map[string]any) bool {
	if step == nil {
		return false
	}
	raw, ok := step["truncated_fields"].([]any)
	if !ok {
		raw, _ = step["truncatedFields"].([]any)
	}
	for _, item := range raw {
		s, ok := item.(string)
		if !ok {
			continue
		}
		low := strings.ToLower(strings.TrimSpace(s))
		if low == "content" || low == "output" || low == "tool_result" {
			return true
		}
	}
	return false
}

func extractDiscoverResultText(step map[string]any) string {
	if step == nil {
		return ""
	}
	for _, k := range []string{"content", "output", "tool_result"} {
		v, exists := step[k]
		if !exists || v == nil {
			continue
		}
		if s, ok := v.(string); ok {
			return s
		}
		if t := extractRetroStepText(v); t != "" {
			return t
		}
	}
	return ""
}

// sanitizeCommandFamily extracts only a safe normalized executable (+ whitelisted subcommand),
// stripping paths, flags, positional args, env assignments, URLs, and redacting defensively.
func sanitizeCommandFamily(innerCmd string) string {
	tokens := tokenizeDiscoverSimple(innerCmd)
	for len(tokens) > 0 && discoverEnvAssignRE.MatchString(tokens[0]) {
		tokens = tokens[1:]
	}
	if len(tokens) == 0 {
		return "<redacted-cmd>"
	}

	exeRaw := tokens[0]
	if idx := strings.LastIndexAny(exeRaw, `/\`); idx >= 0 {
		exeRaw = exeRaw[idx+1:]
	}
	exe := strings.ToLower(strings.TrimSpace(exeRaw))
	for _, ext := range []string{".exe", ".cmd", ".bat", ".ps1", ".sh"} {
		if strings.HasSuffix(exe, ext) && len(exe) > len(ext) {
			exe = strings.TrimSuffix(exe, ext)
			break
		}
	}
	if !discoverSafeExeTokenRE.MatchString(exe) {
		return "<redacted-cmd>"
	}

	family := exe
	if discoverSubcommandCLIs[exe] && len(tokens) > 1 {
		idx := 1
		// Handle high-frequency `git -C <dir> <subcmd>` without retaining the directory argument.
		if exe == "git" {
			for idx+1 < len(tokens) && tokens[idx] == "-C" {
				idx += 2
			}
		}
		if exe == "python" || exe == "python3" {
			if idx+1 < len(tokens) && tokens[idx] == "-m" {
				mod := strings.ToLower(strings.TrimSpace(tokens[idx+1]))
				if discoverSafeSubcmdTokenRE.MatchString(mod) {
					family = exe + " -m " + mod
				}
			}
		} else if idx < len(tokens) {
			sub := strings.ToLower(strings.TrimSpace(tokens[idx]))
			if discoverSafeSubcmdTokenRE.MatchString(sub) {
				family = exe + " " + sub
				if (exe == "docker" || exe == "podman") && sub == "compose" && idx+1 < len(tokens) {
					sub2 := strings.ToLower(strings.TrimSpace(tokens[idx+1]))
					if discoverSafeSubcmdTokenRE.MatchString(sub2) {
						family = family + " " + sub2
					}
				}
			}
		}
	}

	redacted, count := security.Redact(family)
	if count > 0 || redacted != family || strings.Contains(redacted, "[REDACTED") {
		return "<redacted-cmd>"
	}
	return family
}

func tokenizeDiscoverSimple(s string) []string {
	var tokens []string
	var cur strings.Builder
	hasCur := false
	var quote byte
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if quote != 0 {
			if quote == '"' && ch == '\\' && i+1 < len(s) && (s[i+1] == '"' || s[i+1] == '\\') {
				cur.WriteByte(s[i+1])
				i++
				hasCur = true
				continue
			}
			if ch == quote {
				quote = 0
			} else {
				cur.WriteByte(ch)
			}
			hasCur = true
			continue
		}
		switch ch {
		case '\'', '"':
			quote = ch
			hasCur = true
		case ' ', '\t':
			if hasCur {
				tokens = append(tokens, cur.String())
				cur.Reset()
				hasCur = false
			}
		default:
			cur.WriteByte(ch)
			hasCur = true
		}
	}
	if hasCur {
		tokens = append(tokens, cur.String())
	}
	return tokens
}

func buildMissedRanking(missedMap map[string]*discoverMissedAcc) []CLIDiscoverMissedFamily {
	out := make([]CLIDiscoverMissedFamily, 0, len(missedMap))
	for _, acc := range missedMap {
		sort.Slice(acc.bytes, func(i, j int) bool { return acc.bytes[i] < acc.bytes[j] })
		var median int64
		if n := len(acc.bytes); n > 0 {
			if n%2 == 1 {
				median = acc.bytes[n/2]
			} else {
				median = (acc.bytes[n/2-1] + acc.bytes[n/2]) / 2
			}
		}
		sampleStatus := "complete_single_session"
		if len(acc.sessions) >= 2 {
			sampleStatus = "complete_multi_session"
		}
		out = append(out, CLIDiscoverMissedFamily{
			Family:              acc.family,
			Calls:               acc.calls,
			Sessions:            len(acc.sessions),
			TotalObservedBytes:  acc.totalBytes,
			MedianObservedBytes: median,
			MaxObservedBytes:    acc.maxBytes,
			IDPairedCalls:       acc.idPaired,
			TurnVerifiedCalls:   acc.turnVerified,
			SampleStatus:        sampleStatus,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].TotalObservedBytes != out[j].TotalObservedBytes {
			return out[i].TotalObservedBytes > out[j].TotalObservedBytes
		}
		if out[i].Calls != out[j].Calls {
			return out[i].Calls > out[j].Calls
		}
		return out[i].Family < out[j].Family
	})
	return out
}

func buildSuggestedFiltersDraft(missed []CLIDiscoverMissedFamily) *CLIDiscoverSuggestedFiltersDoc {
	doc := &CLIDiscoverSuggestedFiltersDoc{
		ReadOnly: true,
		Note:     "Read-only draft validated via security.CompileUserRegex; never written automatically. Review before copying into ~/.agy-dart/filters.json or .agy-dart/filters.json.",
		Rules:    make([]CLIDiscoverFilterSuggestion, 0),
	}
	usedIDs := make(map[string]bool)

	for _, item := range missed {
		if len(doc.Rules) >= maxDiscoverSuggestedRules {
			break
		}
		if item.Family == "" || strings.HasPrefix(item.Family, "<") {
			continue
		}
		if item.TotalObservedBytes < discoverSuggestMinTotalBytes &&
			!(item.Calls >= 2 && item.TotalObservedBytes >= discoverSuggestMinRepeatBytes) {
			continue
		}
		// Skip families already matched by a built-in rule (e.g., invoked with leading env var).
		if filters.EvaluateCommand(item.Family, filters.MatchOptions{BuiltinOnly: true, Shell: security.ShellAuto}).Status == filters.EvalMatched {
			continue
		}

		pattern, ok := buildSafeFamilyMatchRegex(item.Family)
		if !ok {
			continue
		}
		re, err := security.CompileUserRegex(pattern, false, false)
		if err != nil || !re.MatchString(item.Family) {
			continue
		}

		id := makeSuggestedRuleID(item.Family, usedIDs)
		if id == "" {
			continue
		}
		usedIDs[id] = true

		doc.Rules = append(doc.Rules, CLIDiscoverFilterSuggestion{
			ID:                 id,
			Family:             item.Family,
			Match:              pattern,
			MaxLines:           discoverSuggestDefaultMaxLines,
			PreserveTailOnFail: true,
			Calls:              item.Calls,
			Sessions:           item.Sessions,
			TotalObservedBytes: item.TotalObservedBytes,
		})
	}
	return doc
}

func buildSafeFamilyMatchRegex(family string) (string, bool) {
	parts := strings.Fields(family)
	if len(parts) == 0 || len(parts) > 3 {
		return "", false
	}
	var b strings.Builder
	b.WriteString(`(?i)^`)
	b.WriteString(regexp.QuoteMeta(parts[0]))
	b.WriteString(`(?:\.exe|\.cmd|\.bat)?`)
	for _, p := range parts[1:] {
		b.WriteString(`\s+`)
		b.WriteString(regexp.QuoteMeta(p))
	}
	b.WriteString(`(?:\s|$)`)
	return b.String(), true
}

func makeSuggestedRuleID(family string, used map[string]bool) string {
	slug := strings.Trim(discoverSlugInvalidRE.ReplaceAllString(strings.ToLower(family), "-"), ".-_")
	if slug == "" {
		return ""
	}
	base := "discover-" + slug
	if len(base) > 48 {
		base = strings.TrimRight(base[:48], ".-_")
	}
	cand := base
	for n := 2; used[cand]; n++ {
		suffix := fmt.Sprintf("-%d", n)
		prefix := base
		if len(prefix)+len(suffix) > 48 {
			prefix = strings.TrimRight(prefix[:48-len(suffix)], ".-_")
		}
		cand = prefix + suffix
	}
	if !filters.IsValidCustomRuleID(cand) {
		return ""
	}
	return cand
}

func formatCLIDiscoverMarkdown(rep CLIDiscoverReport) string {
	var b strings.Builder
	b.WriteString("# agy-dart CLI Filter Discovery Audit (Offline Read-Only)\n\n")
	wsLabel := "all"
	if rep.WorkspaceFilter != nil && *rep.WorkspaceFilter != "" {
		wsLabel = *rep.WorkspaceFilter
	}
	fmt.Fprintf(&b, "- **Window**: last %d days | **Recent Limit**: %d | **Workspace**: `%s`\n", rep.WindowDays, rep.RecentLimit, wsLabel)
	fmt.Fprintf(&b, "- **Sessions**: matched %d / scanned %d / discovered %d (full=%d, compact=%d, tail-truncated=%d, budget-truncated=%v, elapsed=%dms)\n",
		rep.SessionsMatched, rep.SessionsScanned, rep.SessionsDiscovered,
		rep.FullSessions, rep.CompactSessions, rep.TailTruncatedSessions, rep.BudgetTruncated, rep.ElapsedMs)
	fmt.Fprintf(&b, "- **Shell Calls**: total=%d | **filtered**=%d | **exempt**=%d | **missed**=%d | **insufficient**=%d\n",
		rep.Summary.TotalShellCalls, rep.Summary.Filtered, rep.Summary.Exempt, rep.Summary.Missed, rep.Summary.Insufficient)
	fmt.Fprintf(&b, "- **Verified Pairing**: `idPaired`=%d | `turnVerified`=%d\n", rep.Summary.IDPaired, rep.Summary.TurnVerified)
	if rep.Truncated {
		b.WriteString("- **Notice**: scan was bounded (`truncated=true`; tail-capped at 2 MiB/session or 2.8s total budget).\n")
	}

	writeReasonSummary(&b, "Filtered breakdown", rep.Summary.FilteredByReason)
	writeReasonSummary(&b, "Exempt breakdown", rep.Summary.ExemptByReason)
	writeReasonSummary(&b, "Insufficient breakdown", rep.Summary.InsufficientByReason)

	if len(rep.Missed) == 0 {
		b.WriteString("\nNo safe unmatched commands with complete paired output were observed in this window.\n")
	} else {
		b.WriteString("\n## Missed Command Families (Observed Complete Output Bytes — Not Estimated Savings)\n\n")
		b.WriteString("| Command Family | Calls | Sessions | Observed Total | Median | Max | Pairing (ID / Turn) | Sample |\n")
		b.WriteString("| :--- | ---: | ---: | ---: | ---: | ---: | ---: | :--- |\n")
		for _, m := range rep.Missed {
			fmt.Fprintf(&b, "| `%s` | %d | %d | %s | %s | %s | %d / %d | `%s` |\n",
				m.Family, m.Calls, m.Sessions,
				formatUnsignedBytes(m.TotalObservedBytes),
				formatUnsignedBytes(m.MedianObservedBytes),
				formatUnsignedBytes(m.MaxObservedBytes),
				m.IDPairedCalls, m.TurnVerifiedCalls, m.SampleStatus)
		}
	}

	if rep.SuggestedFilters != nil {
		b.WriteString("\n## Suggested `filters.json` Draft (Read-Only)\n\n")
		fmt.Fprintf(&b, "> %s\n\n", rep.SuggestedFilters.Note)
		if len(rep.SuggestedFilters.Rules) == 0 {
			b.WriteString("No missed command families met the suggestion signal threshold.\n")
		} else {
			type draftRule struct {
				ID                 string `json:"id"`
				Match              string `json:"match"`
				MaxLines           int    `json:"maxLines"`
				PreserveTailOnFail bool   `json:"preserveTailOnFail"`
			}
			type draftDoc struct {
				Rules []draftRule `json:"rules"`
			}
			d := draftDoc{Rules: make([]draftRule, 0, len(rep.SuggestedFilters.Rules))}
			for _, r := range rep.SuggestedFilters.Rules {
				d.Rules = append(d.Rules, draftRule{
					ID:                 r.ID,
					Match:              r.Match,
					MaxLines:           r.MaxLines,
					PreserveTailOnFail: r.PreserveTailOnFail,
				})
			}
			if raw, err := json.MarshalIndent(d, "", "  "); err == nil {
				b.WriteString("```json\n")
				b.Write(raw)
				b.WriteString("\n```\n")
			}
		}
	}

	return b.String()
}

func writeReasonSummary(b *strings.Builder, label string, m map[string]int) {
	if len(m) == 0 {
		return
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("`%s`=%d", k, m[k]))
	}
	fmt.Fprintf(b, "- **%s**: %s\n", label, strings.Join(parts, ", "))
}
