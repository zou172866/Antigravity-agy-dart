package handoff

import (
	"agy-dart/internal/lazyre"
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"agy-dart/internal/identity"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/proc"
	"agy-dart/internal/security"
	"agy-dart/internal/store"
	"agy-dart/internal/transcript"
	"agy-dart/internal/utf8cap"
)

const (
	DefaultMaxBytes           = 5800
	defaultRecentSourcesLimit = 5
	defaultGitTimeout         = 2 * time.Second
	maxDiffStatBytes          = 1600
	maxDiffStatLines          = 24
	maxConstraints            = 12
)

type StallContext struct {
	Severity          string
	Phase             string
	Subphase          string
	SilentSec         float64
	ThresholdSec      float64
	ContextTokens     int
	Model             string
	CauseID           string
	CauseLabel        string
	ActiveTool        string
	LastCompletedTool string
	ActiveToolSummary string
	LastUserInput     string
	Tips              []string
}

type BriefOptions struct {
	SessionID             identity.SessionID
	Workspace             string
	TranscriptPath        pathutil.Abs
	ConversationConfirmed *bool
	StallContext          *StallContext
	OpenTasks             []string
	MaxBytes              int
	RecentSourcesLimit    int
	GitTimeout            time.Duration
}

type Brief struct {
	SessionID           string
	Workspace           string
	Branch              string
	GitDiffStat         string
	StallContext        *StallContext
	Checkpoint          store.SessionCheckpoint
	RecentSources       []store.SourceSummary
	UserConstraints     []string
	OpenTasks           []string
	Summary             string
	Markdown            string
	RedactedSecrets     int
	Truncated           bool
	PreviewOmitted      bool `json:"-"`
	WorkspaceUnverified bool `json:"-"`
}

const nextStepLine = "Use `ctx_resume` for the current session and `ctx_search` with `sourceId` and `ord` to inspect indexed details."

func deriveBrainRootFromTranscriptPath(txPath pathutil.Abs, convID identity.ConvID) pathutil.Abs {
	if txPath == "" || convID == "" {
		return ""
	}
	logsDir := filepath.Dir(string(txPath))
	if !strings.EqualFold(filepath.Base(logsDir), "logs") {
		return ""
	}
	sysGenDir := filepath.Dir(logsDir)
	if !strings.EqualFold(filepath.Base(sysGenDir), ".system_generated") {
		return ""
	}
	convDir := filepath.Dir(sysGenDir)
	if filepath.Base(convDir) != string(identity.SanitizeConvID(string(convID))) {
		return ""
	}
	root := filepath.Dir(convDir)
	if root == "" || root == convDir {
		return ""
	}
	return pathutil.Abs(root)
}

func BuildBrief(ctx context.Context, q store.Q, opts BriefOptions) Brief {
	if ctx == nil {
		ctx = context.Background()
	}

	sid := strings.TrimSpace(string(opts.SessionID))
	if sid == "" {
		sid = "default"
	}
	budget := opts.MaxBytes
	if budget <= 0 {
		budget = DefaultMaxBytes
	}
	srcLimit := opts.RecentSourcesLimit
	if srcLimit <= 0 {
		srcLimit = defaultRecentSourcesLimit
	}
	gitTimeout := opts.GitTimeout
	if gitTimeout <= 0 {
		gitTimeout = defaultGitTimeout
	}

	workspace := strings.TrimSpace(opts.Workspace)
	confirmedConv := opts.ConversationConfirmed == nil || *opts.ConversationConfirmed
	if workspace == "" && confirmedConv && opts.TranscriptPath != "" {
		workspace = ExtractWorkspaceFromTranscript(opts.TranscriptPath, string(opts.SessionID))
	}
	branch, diffStat, diffHits := inspectGit(ctx, workspace, gitTimeout)

	var cp store.SessionCheckpoint
	var sources []store.SourceSummary
	if q != (store.Q{}) {
		if got, err := q.Checkpoint(identity.SessionID(sid)); err == nil {
			cp = got
		}
		if got, err := q.RecentSources(identity.SessionID(sid), srcLimit); err == nil {
			sources = got
		}
	}
	if len(sources) > srcLimit {
		sources = sources[:srcLimit]
	}

	var constraints []string
	var disputed, familyIncomplete bool
	var incompleteConstraints, constraintsOmitted, tasksOmitted bool
	var constraintCount, taskCount int
	var openTasks []string
	openTasksResolved := false
	if confirmedConv && opts.TranscriptPath != "" {
		rawCP := cp
		if q != (store.Q{}) {
			if gotRaw, err := q.CheckpointRaw(identity.SessionID(sid)); err == nil {
				rawCP = gotRaw
			}
		}
		var brainRoots []pathutil.Abs
		if root := deriveBrainRootFromTranscriptPath(opts.TranscriptPath, identity.ConvID(sid)); root != "" {
			brainRoots = []pathutil.Abs{root}
		}
		rec := RecoverSession(RecoverSessionOptions{
			FamilyWorkspace:     workspace,
			ConvID:              identity.ConvID(sid),
			Store:               q,
			Checkpoint:          rawCP,
			CheckpointSessionID: sid,
			TranscriptPath:      opts.TranscriptPath,
			BrainRoots:          brainRoots,
			IncludeDefaultRoots: true,
			ConstraintDetail:    false,
		})
		constraints = rec.UserConstraints
		constraintsOmitted = rec.UserConstraintsOmitted
		constraintCount = len(rec.FullUserConstraints)
		tasksOmitted, taskCount = rec.OpenTasksOmitted, rec.OpenTaskCount
		cp, familyIncomplete = rec.Checkpoint, rec.FamilyIncomplete
		disputed = rec.Disputed
		incompleteConstraints = rec.UserConstraintsIncomplete || rec.AuthorityUnverified
		if rec.OpenTasksResolved {
			openTasks = cleanStringList(rec.OpenTasks, 8)
			openTasksResolved = true
		}
	} else if confirmedConv && workspace != "" && q != (store.Q{}) {
		cp, familyIncomplete = q.WithRootCheckpoint(identity.ConvID(sid), workspace, cp)
	}
	if !openTasksResolved {
		openTasks = cleanStringList(opts.OpenTasks, 8)
		taskCount = len(opts.OpenTasks)
		tasksOmitted = taskCount > len(openTasks)
	}

	var inlineHits int
	cleanInline := func(s string, maxBytes int) string {
		out, h := sanitizeInline(s, maxBytes)
		inlineHits += h
		return out
	}

	var sections []string
	var summaryParts []string

	headerLines := []string{
		"# agy-dart Handoff Brief",
		fmt.Sprintf("- **Session**: `%s`", cleanInline(sid, 96)),
	}
	if workspace != "" {
		headerLines = append(headerLines, fmt.Sprintf("- **Workspace**: `%s`", cleanInline(strings.ReplaceAll(workspace, "\\", "/"), 220)))
	}
	if branch != "" {
		headerLines = append(headerLines, fmt.Sprintf("- **Git Branch**: `%s`", cleanInline(branch, 120)))
		summaryParts = append(summaryParts, "branch="+cleanInline(branch, 48))
	}
	sections = append(sections, strings.Join(headerLines, "\n"))

	if opts.StallContext != nil && (opts.StallContext.Phase != "" || opts.StallContext.Severity != "" || opts.StallContext.CauseID != "") {
		sc := opts.StallContext
		var stallLines []string
		sev := sc.Severity
		if sev == "" {
			sev = "stalled"
		}
		sevUpper := strings.ToUpper(sev)
		var silentPart string
		if sc.SilentSec > 0 {
			if sc.ThresholdSec > 0 {
				silentPart = fmt.Sprintf(" (silent %s / threshold %s)", formatDurationCompact(sc.SilentSec), formatDurationCompact(sc.ThresholdSec))
			} else {
				silentPart = fmt.Sprintf(" (silent %s)", formatDurationCompact(sc.SilentSec))
			}
		}
		stallLines = append(stallLines, fmt.Sprintf("- **Status**: %s%s", cleanInline(sevUpper, 24), silentPart))

		if sc.Phase != "" {
			var subPart, ctxPart, modelPart string
			if sc.Subphase != "" {
				subPart = fmt.Sprintf(" (%s)", cleanInline(sc.Subphase, 48))
			}
			if sc.ContextTokens > 0 {
				ctxPart = fmt.Sprintf(" · %s tok", formatTokensK(sc.ContextTokens))
			}
			if sc.Model != "" {
				modelPart = fmt.Sprintf(" · `%s`", cleanInline(sc.Model, 64))
			}
			stallLines = append(stallLines, fmt.Sprintf("- **Phase**: `%s`%s%s%s", cleanInline(sc.Phase, 32), subPart, ctxPart, modelPart))
		}
		if sc.CauseLabel != "" || sc.CauseID != "" {
			cLabel := sc.CauseLabel
			if cLabel == "" {
				cLabel = sc.CauseID
			}
			var cIDPart string
			if sc.CauseID != "" && sc.CauseLabel != "" {
				cIDPart = fmt.Sprintf(" (`%s`)", cleanInline(sc.CauseID, 48))
			}
			stallLines = append(stallLines, fmt.Sprintf("- **Suspected Cause**: %s%s", cleanInline(cLabel, 120), cIDPart))
		}
		toolName := sc.ActiveTool
		if toolName == "" {
			toolName = sc.LastCompletedTool
		}
		if toolName != "" || sc.ActiveToolSummary != "" {
			toolLabel := "`tool`"
			if toolName != "" {
				toolLabel = fmt.Sprintf("`%s`", cleanInline(toolName, 64))
			}
			var sumPart string
			if sc.ActiveToolSummary != "" {
				sumPart = fmt.Sprintf(" — `%s`", cleanInline(sc.ActiveToolSummary, 160))
			}
			stallLines = append(stallLines, fmt.Sprintf("- **Last Tool / Command**: %s%s", toolLabel, sumPart))
		}
		if sc.LastUserInput != "" {
			stallLines = append(stallLines, fmt.Sprintf("- **Last User Input**: %s", cleanInline(sc.LastUserInput, 220)))
		}
		var cleanTips []string
		for _, tip := range sc.Tips {
			if len(cleanTips) >= 2 {
				break
			}
			if t := strings.TrimSpace(tip); t != "" {
				cleanTips = append(cleanTips, fmt.Sprintf("  %d. %s", len(cleanTips)+1, cleanInline(t, 220)))
			}
		}
		if len(cleanTips) > 0 {
			stallLines = append(stallLines, "- **Troubleshooting**:\n"+strings.Join(cleanTips, "\n"))
		}
		if len(stallLines) > 0 {
			sections = append(sections, "## Stall Rescue Snapshot\n"+strings.Join(stallLines, "\n"))
			summaryParts = append([]string{"stall=" + cleanInline(strings.ToLower(sev), 16)}, summaryParts...)
		}
	}

	if diffStat != "" {
		sections = append(sections, "## Git Diff Stat\n"+wrapSafeFence(diffStat, "text"))
	}

	var cpLines []string
	modCount := cp.ModifiedFileCount
	if len(cp.ModifiedFiles) > modCount {
		modCount = len(cp.ModifiedFiles)
	}
	if len(cp.ModifiedFiles) > 0 {
		limit := min(12, len(cp.ModifiedFiles))
		shown := make([]string, 0, limit)
		for _, f := range cp.ModifiedFiles[:limit] {
			shown = append(shown, fmt.Sprintf("`%s`", cleanInline(f, 160)))
		}
		extra := ""
		if modCount > len(shown) {
			extra = fmt.Sprintf(" (+%d more)", modCount-len(shown))
		}
		cpLines = append(cpLines, fmt.Sprintf("- **Modified Files (%d)**: %s%s", modCount, strings.Join(shown, ", "), extra))
		summaryParts = append(summaryParts, fmt.Sprintf("%d modified", modCount))
	}
	if line, h := formatVerificationLineHits("Last Test", cp.LastTest); line != "" {
		inlineHits += h
		cpLines = append(cpLines, line)
		part, ph := verifySummaryPart("test", cp.LastTest)
		inlineHits += ph
		summaryParts = append(summaryParts, part)
	}
	if line, h := formatVerificationLineHits("Last Build", cp.LastBuild); line != "" {
		inlineHits += h
		cpLines = append(cpLines, line)
		part, ph := verifySummaryPart("build", cp.LastBuild)
		inlineHits += ph
		summaryParts = append(summaryParts, part)
	}
	if familyIncomplete {
		cpLines = append(cpLines, "- "+FamilyIncompleteHint)
	}
	if len(cpLines) > 0 {
		sections = append(sections, "## Session Checkpoint\n"+strings.Join(cpLines, "\n"))
	}

	if len(sources) > 0 {
		srcLines := make([]string, 0, len(sources))
		for _, src := range sources {
			id := cleanInline(src.ID, 80)
			label := cleanInline(src.Label, 160)
			if label == "" {
				label = "untitled"
			}
			sz := formatBytesCompact(src.BytesTotal)
			chunkNote := ""
			if src.ChunkCount > 0 {
				unit := "chunks"
				if src.ChunkCount == 1 {
					unit = "chunk"
				}
				chunkNote = fmt.Sprintf(", %d %s", src.ChunkCount, unit)
			}
			srcLines = append(srcLines, fmt.Sprintf("- `%s` — %s (%s%s)", id, label, sz, chunkNote))
		}
		sections = append(sections, "## Indexed FTS5 Handles\n"+strings.Join(srcLines, "\n"))
		unit := "sources"
		if len(sources) == 1 {
			unit = "source"
		}
		summaryParts = append(summaryParts, fmt.Sprintf("%d FTS5 %s", len(sources), unit))
	}

	if disputed || incompleteConstraints || constraintsOmitted || len(constraints) > 0 {
		cLines := make([]string, 0, len(constraints)+1)
		if disputed {
			cLines = append(cLines, "- Transcript records disagree. Verify permissions with the user before acting.")
		} else if incompleteConstraints {
			cLines = append(cLines, "- Transcript evidence is incomplete. Verify missing instructions and permissions with the user before acting.")
		}
		if constraintsOmitted && constraintCount > len(constraints) {
			cLines = append(cLines, fmt.Sprintf("- Showing %d of %d constraints. Use ctx_resume and its userConstraintLookup with ctx_search before acting.", len(constraints), constraintCount))
		}
		for _, c := range constraints {
			cLines = append(cLines, "- "+cleanInline(c, 220))
		}
		sections = append(sections, "## User Constraints\n"+strings.Join(cLines, "\n"))
		if len(constraints) > 0 {
			summaryParts = append(summaryParts, fmt.Sprintf("%d constraints", len(constraints)))
		}
	}

	if len(openTasks) > 0 || tasksOmitted {
		tLines := make([]string, 0, len(openTasks)+1)
		if tasksOmitted {
			note := "Partial task list."
			if taskCount > len(openTasks) {
				note = fmt.Sprintf("Showing %d of %d open tasks.", len(openTasks), taskCount)
			}
			tLines = append(tLines, "- "+note+" Check task.md or the current plan for details.")
		}
		for _, t := range openTasks {
			tLines = append(tLines, "- "+cleanInline(t, 200))
		}
		sections = append(sections, "## Open Tasks\n"+strings.Join(tLines, "\n"))
	}

	nextStepSection := "## Next Step\n" + nextStepLine

	rawBody := strings.Join(sections, "\n\n")
	redactedBody, hits1 := security.Redact(rawBody)
	fullMarkdown := redactedBody + "\n\n" + nextStepSection

	markdown := fullMarkdown
	truncated := false
	if len(markdown) > budget {
		truncated = true
		footerBlock := fmt.Sprintf("\n\n... [truncated to <=%d B]\n\n%s", budget, nextStepSection)
		if budget > len(footerBlock)+32 {
			bodyBudget := budget - len(footerBlock)
			cutBody := utf8cap.Truncate(redactedBody, bodyBudget)
			if lastNL := strings.LastIndexByte(cutBody, '\n'); lastNL > 0 && lastNL >= (bodyBudget*6)/10 {
				cutBody = strings.TrimRight(cutBody[:lastNL], " \t\r\n")
			}
			markdown = ensureClosedFencesWithinBudget(cutBody, bodyBudget) + footerBlock
		} else {
			markdown = ensureClosedFencesWithinBudget(fullMarkdown, budget)
		}
		if len(markdown) > budget || hasUnclosedFence(markdown) {
			markdown = ensureClosedFencesWithinBudget(markdown, budget)
		}
	}

	rawSummary := "session=" + cleanInline(sid, 48)
	if len(summaryParts) > 0 {
		rawSummary = strings.Join(summaryParts, " | ")
	}
	summary, hits2 := security.Redact(rawSummary)

	redactedConstraints := make([]string, 0, len(constraints))
	for _, c := range constraints {
		rc, h := security.Redact(c)
		hits2 += h
		redactedConstraints = append(redactedConstraints, rc)
	}
	redactedDiff, hDiff := security.Redact(diffStat)
	hits2 += hDiff

	return Brief{
		SessionID:           sid,
		Workspace:           workspace,
		Branch:              branch,
		GitDiffStat:         redactedDiff,
		StallContext:        opts.StallContext,
		Checkpoint:          cp,
		RecentSources:       sources,
		UserConstraints:     redactedConstraints,
		OpenTasks:           openTasks,
		Summary:             summary,
		Markdown:            markdown,
		RedactedSecrets:     inlineHits + diffHits + hits1 + hits2,
		Truncated:           truncated,
		PreviewOmitted:      constraintsOmitted || tasksOmitted || incompleteConstraints || disputed || familyIncomplete,
		WorkspaceUnverified: familyIncomplete,
	}
}

func inspectGit(ctx context.Context, workspace string, timeout time.Duration) (branch string, diffStat string, diffHits int) {
	if workspace == "" {
		return "", "", 0
	}
	if branchArgs, err := security.ValidateReadOnlyGitArgs([]string{"rev-parse", "--abbrev-ref", "HEAD"}); err == nil {
		res, err := proc.Run(ctx, proc.Spec{
			Path:    "git",
			Args:    branchArgs,
			Dir:     workspace,
			Timeout: timeout,
		})
		if err == nil && res.ExitCode == 0 && !res.TimedOut {
			b := strings.TrimSpace(string(res.Stdout.Bytes()))
			if b != "" && b != "HEAD" {
				branch = b
			}
		}
	}
	if branch == "" {
		if symArgs, err := security.ValidateReadOnlyGitArgs([]string{"rev-parse", "--is-inside-work-tree"}); err == nil {
			res, err := proc.Run(ctx, proc.Spec{
				Path:    "git",
				Args:    symArgs,
				Dir:     workspace,
				Timeout: timeout,
			})
			if err != nil || res.ExitCode != 0 || strings.TrimSpace(string(res.Stdout.Bytes())) != "true" {
				return "", "", 0
			}
		} else {
			return "", "", 0
		}
	}

	if diffArgs, err := security.ValidateReadOnlyGitArgs([]string{"diff", "--stat", "--no-color"}); err == nil {
		res, err := proc.Run(ctx, proc.Spec{
			Path:    "git",
			Args:    diffArgs,
			Dir:     workspace,
			Timeout: timeout,
		})
		if err == nil && res.ExitCode == 0 && !res.TimedOut {
			diffStat, diffHits = boundDiffStat(string(res.Stdout.Bytes()))
		}
	}
	return branch, diffStat, diffHits
}

func boundDiffStat(raw string) (string, int) {
	trimmed := strings.TrimSpace(strings.ReplaceAll(raw, "\r\n", "\n"))
	if trimmed == "" {
		return "", 0
	}
	redacted, hits := security.Redact(trimmed)
	lines := strings.Split(redacted, "\n")
	if len(lines) > maxDiffStatLines {
		omitted := len(lines) - maxDiffStatLines
		kept := append([]string(nil), lines[:maxDiffStatLines-1]...)
		kept = append(kept, fmt.Sprintf("... (%d more lines)", omitted))
		kept = append(kept, lines[len(lines)-1])
		redacted = strings.Join(kept, "\n")
	}
	if len(redacted) > maxDiffStatBytes {
		return strings.TrimRight(utf8cap.Truncate(redacted, maxDiffStatBytes), " \t\r\n") + "\n... [diff stat truncated]", hits
	}
	return redacted, hits
}

func unresolvedSlotCount(slot *store.VerificationSlot) int {
	if slot == nil {
		return 0
	}
	return max(slot.UnresolvedCount, len(slot.UnresolvedFailures))
}

const unresolvedPreviewLimit = 3

func unresolvedSlotLabels(failures []store.UnresolvedFailure) (string, int) {
	var labels []string
	var hits int
	for _, f := range failures {
		lbl := strings.TrimSpace(f.Name)
		if lbl == "" {
			lbl = strings.TrimSpace(f.Command)
		} else if cmd := strings.TrimSpace(f.Command); cmd != "" && cmd != lbl {
			cRed, ch := sanitizeInline(cmd, 60)
			hits += ch
			lbl = fmt.Sprintf("%s (%s)", lbl, cRed)
		}
		if lbl != "" {
			lRed, lh := sanitizeInline(lbl, 80)
			hits += lh
			labels = append(labels, lRed)
		}
		if len(labels) == unresolvedPreviewLimit {
			break
		}
	}
	return strings.Join(labels, ", "), hits
}

func verifySummaryPart(prefix string, slot *store.VerificationSlot) (string, int) {
	if n := unresolvedSlotCount(slot); n > 0 {
		if lbls, h := unresolvedSlotLabels(slot.UnresolvedFailures); lbls != "" {
			return fmt.Sprintf("%s=FAIL (%d unresolved: %s)", prefix, n, lbls), h
		}
		return fmt.Sprintf("%s=FAIL (%d unresolved)", prefix, n), 0
	}
	if slot.OK {
		return prefix + "=PASS", 0
	}
	return prefix + "=FAIL", 0
}

func formatVerificationLine(label string, slot *store.VerificationSlot) string {
	line, _ := formatVerificationLineHits(label, slot)
	return line
}

func formatVerificationLineHits(label string, slot *store.VerificationSlot) (string, int) {
	if slot == nil {
		return "", 0
	}
	var hits int
	firstNonEmpty := func(raw string) (string, int) {
		redErr, eh := security.Redact(raw)
		firstLine := redErr
		for ln := range strings.SplitSeq(redErr, "\n") {
			if tr := strings.TrimSpace(ln); tr != "" {
				firstLine = tr
				break
			}
		}
		s, sh := sanitizeInline(firstLine, 180)
		return s, eh + sh
	}
	status := "FAIL"
	if slot.OK {
		status = "PASS"
	}
	exitPart := ""
	if slot.ExitCode != nil {
		exitPart = fmt.Sprintf(" (exit %d)", *slot.ExitCode)
	}
	cmdPart := ""
	if slot.Command != "" {
		c, h := sanitizeInline(slot.Command, 120)
		hits += h
		cmdPart = fmt.Sprintf(" `%s`", c)
	}
	summaryPart := ""
	errText := slot.Summary
	if !slot.OK && slot.CheckKey != "" {
		for _, detail := range slot.UnresolvedFailures {
			if detail.CheckKey == slot.CheckKey && detail.FailureExcerpt != "" && detail.Summary == "" {
				errText = detail.FailureExcerpt
				break
			}
		}
	}
	if !slot.OK && strings.TrimSpace(errText) == "" && slot.FailureExcerpt != "" {
		errText = slot.FailureExcerpt
	}
	if strings.TrimSpace(errText) != "" {
		s, sh := firstNonEmpty(errText)
		hits += sh
		summaryPart = " — " + s
	}
	srcPart := ""
	if slot.SourceID != "" {
		src, sh := sanitizeInline(slot.SourceID, 64)
		hits += sh
		srcPart = fmt.Sprintf(" [sourceId: `%s`]", src)
	}

	nUnresolved := unresolvedSlotCount(slot)
	if !slot.OK {
		unresolvedPart := ""
		if nUnresolved > 0 {
			if lbls, lh := unresolvedSlotLabels(slot.UnresolvedFailures); lbls != "" {
				hits += lh
				unresolvedPart = fmt.Sprintf(" [%d unresolved: %s]", nUnresolved, lbls)
			} else {
				unresolvedPart = fmt.Sprintf(" [%d unresolved]", nUnresolved)
			}
		}
		return fmt.Sprintf("- **%s**: %s%s%s%s%s%s", label, status, exitPart, cmdPart, summaryPart, unresolvedPart, srcPart), hits
	}

	head := fmt.Sprintf("- **%s**: %s%s%s%s%s", label, status, exitPart, cmdPart, summaryPart, srcPart)
	if nUnresolved == 0 {
		return head, hits
	}

	formatFailureDetail := func(f store.UnresolvedFailure) string {
		fName := strings.TrimSpace(f.Name)
		fCmd := strings.TrimSpace(f.Command)
		var nameCmd string
		switch {
		case fName != "" && fCmd != "" && fName != fCmd:
			nf, nh := sanitizeInline(fName, 80)
			cf, ch := sanitizeInline(fCmd, 120)
			hits += nh + ch
			nameCmd = fmt.Sprintf("%s (`%s`)", nf, cf)
		case fCmd != "":
			cf, ch := sanitizeInline(fCmd, 120)
			hits += ch
			nameCmd = fmt.Sprintf("`%s`", cf)
		case fName != "":
			nf, nh := sanitizeInline(fName, 80)
			hits += nh
			nameCmd = nf
		default:
			nameCmd = "unknown check"
		}
		fExit := ""
		if f.ExitCode != nil {
			fExit = fmt.Sprintf(" (exit %d)", *f.ExitCode)
		}
		fReasonRaw := f.FailureExcerpt
		if strings.TrimSpace(fReasonRaw) == "" {
			fReasonRaw = f.Summary
		}
		fReason := ""
		if strings.TrimSpace(fReasonRaw) != "" {
			r, rh := firstNonEmpty(fReasonRaw)
			hits += rh
			fReason = " — " + r
		}
		fSrc := ""
		if f.SourceID != "" {
			src, sh := sanitizeInline(f.SourceID, 64)
			hits += sh
			fSrc = fmt.Sprintf(" [sourceId: `%s`]", src)
		}
		return nameCmd + fExit + fReason + fSrc
	}

	lines := []string{head}
	if len(slot.UnresolvedFailures) == 0 {
		noun := "failure"
		if nUnresolved != 1 {
			noun = "failures"
		}
		lines = append(lines, fmt.Sprintf("  - **Prior unresolved %s (%d)**: recover via `ctx_resume`", noun, nUnresolved))
		return strings.Join(lines, "\n"), hits
	}
	if nUnresolved == 1 && len(slot.UnresolvedFailures) == 1 {
		lines = append(lines, fmt.Sprintf("  - **Prior unresolved failure (1)**: %s", formatFailureDetail(slot.UnresolvedFailures[0])))
		return strings.Join(lines, "\n"), hits
	}
	lines = append(lines, fmt.Sprintf("  - **Prior unresolved failures (%d)**:", nUnresolved))
	limit := min(unresolvedPreviewLimit, len(slot.UnresolvedFailures))
	for _, f := range slot.UnresolvedFailures[:limit] {
		lines = append(lines, "    - "+formatFailureDetail(f))
	}
	if omitted := nUnresolved - limit; omitted > 0 {
		lines = append(lines, fmt.Sprintf("    - (+%d more unresolved)", omitted))
	}
	return strings.Join(lines, "\n"), hits
}

func formatBytesCompact(b int) string {
	if b <= 0 {
		return "0 B"
	}
	if b < 1024 {
		return fmt.Sprintf("%d B", b)
	}
	if b < 1024*1024 {
		return fmt.Sprintf("%.1f KB", float64(b)/1024.0)
	}
	return fmt.Sprintf("%.2f MB", float64(b)/(1024.0*1024.0))
}

func formatTokensK(tokens int) string {
	if tokens <= 0 {
		return "0"
	}
	if tokens < 1000 {
		return strconv.Itoa(tokens)
	}
	return fmt.Sprintf("%dk", int(math.Round(float64(tokens)/1000.0)))
}

func formatDurationCompact(sec float64) string {
	s := int(math.Round(sec))
	if s < 0 {
		s = 0
	}
	if s < 60 {
		return fmt.Sprintf("%ds", s)
	}
	if s >= 3600 {
		h := s / 3600
		m := (s % 3600) / 60
		if m > 0 {
			return fmt.Sprintf("%dh %dm", h, m)
		}
		return fmt.Sprintf("%dh", h)
	}
	m := s / 60
	r := s % 60
	if r > 0 {
		return fmt.Sprintf("%dm %ds", m, r)
	}
	return fmt.Sprintf("%dm", m)
}

func sanitizeInline(s string, maxBytes int) (string, int) {
	if s == "" {
		return "", 0
	}
	valid := strings.ToValidUTF8(s, "\uFFFD")
	redacted, hits := security.Redact(valid)
	var b strings.Builder
	b.Grow(len(redacted))
	inSpace := false
	for _, r := range redacted {
		if r == '\r' || r == '\n' || r == '\t' || unicode.IsSpace(r) {
			if !inSpace && b.Len() > 0 {
				b.WriteByte(' ')
				inSpace = true
			}
			continue
		}
		inSpace = false
		b.WriteRune(r)
	}
	flat := strings.TrimSpace(b.String())
	if maxBytes > 0 && len(flat) > maxBytes {
		capLen := max(8, maxBytes-3)
		return utf8cap.Truncate(flat, capLen) + "...", hits
	}
	return flat, hits
}

func wrapSafeFence(content, lang string) string {
	norm := strings.ReplaceAll(strings.ReplaceAll(content, "\r\n", "\n"), "\r", "\n")
	maxRun := maxBacktickRun(norm)
	fence := strings.Repeat("`", max(3, maxRun+1))
	return fence + lang + "\n" + norm + "\n" + fence
}

func maxBacktickRun(s string) int {
	maxRun := 0
	cur := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '`' {
			cur++
			if cur > maxRun {
				maxRun = cur
			}
		} else {
			cur = 0
		}
	}
	return maxRun
}

type fenceState struct {
	ch  byte
	len int
}

func stepFenceState(open *fenceState, rawLine string) (*fenceState, bool) {
	stripped := strings.TrimLeft(rawLine, " ")
	for strings.HasPrefix(stripped, ">") {
		stripped = strings.TrimLeft(stripped[1:], " ")
	}
	if open == nil {
		if len(stripped) >= 3 && (stripped[0] == '`' || stripped[0] == '~') {
			ch := stripped[0]
			run := 0
			for run < len(stripped) && stripped[run] == ch {
				run++
			}
			if run >= 3 {
				info := stripped[run:]
				if ch == '`' && strings.ContainsRune(info, '`') {
					return nil, false
				}
				return &fenceState{ch: ch, len: run}, true
			}
		}
		return nil, false
	}
	run := 0
	for run < len(stripped) && stripped[run] == open.ch {
		run++
	}
	if run >= open.len && strings.TrimSpace(stripped[run:]) == "" {
		return nil, true
	}
	return open, false
}

func detectOpenFence(md string) *fenceState {
	if md == "" {
		return nil
	}
	norm := strings.ReplaceAll(md, "\r\n", "\n")
	lines := strings.Split(norm, "\n")
	var open *fenceState
	for _, line := range lines {
		open, _ = stepFenceState(open, line)
	}
	return open
}

func hasUnclosedFence(md string) bool {
	return detectOpenFence(md) != nil
}

func ensureClosedFencesWithinBudget(md string, budget int) string {
	out := md
	if len(out) > budget {
		out = utf8cap.Truncate(out, budget)
	}
	for range 6 {
		open := detectOpenFence(out)
		if open == nil {
			return out
		}
		closeFence := "\n" + strings.Repeat(string(open.ch), open.len)
		if budget <= len(closeFence) {
			break
		}
		if len(out)+len(closeFence) <= budget {
			return out + closeFence
		}
		nextTrimmed := utf8cap.Truncate(out, budget-len(closeFence))
		nextOpen := detectOpenFence(nextTrimmed)
		if nextOpen == nil {
			return nextTrimmed
		}
		nextClose := "\n" + strings.Repeat(string(nextOpen.ch), nextOpen.len)
		if len(nextTrimmed)+len(nextClose) <= budget {
			return nextTrimmed + nextClose
		}
		if nextTrimmed == out {
			break
		}
		out = nextTrimmed
	}
	lines := strings.Split(out, "\n")
	for len(lines) > 0 && detectOpenFence(strings.Join(lines, "\n")) != nil {
		lines = lines[:len(lines)-1]
	}
	return utf8cap.Truncate(strings.Join(lines, "\n"), budget)
}

func cleanStringList(items []string, limit int) []string {
	if len(items) == 0 {
		return nil
	}
	out := make([]string, 0, min(limit, len(items)))
	seen := make(map[string]bool, len(items))
	for _, it := range items {
		s := strings.TrimSpace(it)
		if s == "" {
			continue
		}
		key := strings.ToLower(s)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, s)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out
}

var (
	reProhibitionZH = lazyre.New(`禁止|不得|不能|不要|不可|切勿|严禁|不许|勿|仅限|只能|必须先|务必先`)
	reProhibitionEN = lazyre.New(`(?i)\b(?:do not|don't|never|must not|mustn't|cannot|can't|forbid|prohibit|disallow|avoid|until|unless)\b`)
	reListHeaderZH  = lazyre.New(`(?:约束|限制|禁区|禁止|规则|边界|原则|要求|注意事项)`)
	reListHeaderEN  = lazyre.New(`(?i)\b(?:constraints?|rules?|restrictions?|boundaries|forbidden|requirements?|do not|don't)\b`)
)

type quotePair struct {
	close rune
	bit   uint32
	shell string
}

var quotePairs = map[rune]quotePair{
	'"':      {close: '"', shell: `""`, bit: 1 << 0},
	'\'':     {close: '\'', shell: `''`, bit: 1 << 1},
	'\u201c': {close: '\u201d', shell: "\u201c\u201d", bit: 1 << 2},
	'\u2018': {close: '\u2019', shell: "\u2018\u2019", bit: 1 << 3},
	'「':      {close: '」', shell: "「」", bit: 1 << 4},
	'『':      {close: '』', shell: "『』", bit: 1 << 5},
	'«':      {close: '»', shell: "«»", bit: 1 << 6},
}

type savedSpan struct {
	raw   string
	shell string
}

type maskedLine struct {
	original    string
	masked      string
	tokenPrefix string
	tokenSuffix string
	saved       []savedSpan
}

func maskQuotedSpansForLine(line string) maskedLine {
	if line == "" {
		return maskedLine{}
	}
	tokenPrefix := "\uE000Q"
	if strings.Contains(line, tokenPrefix) {
		used := make(map[string]bool)
		pos := 0
		for {
			idx := strings.Index(line[pos:], "\uE000Q")
			if idx < 0 {
				break
			}
			start := pos + idx + len("\uE000Q")
			end := min(len(line), start+13)
			for k := start; k < end; k++ {
				if line[k] == '_' {
					if k > start {
						used[line[start:k]] = true
					}
					break
				}
			}
			pos = start
		}
		salt := 0
		for used[strconv.Itoa(salt)] {
			salt++
		}
		tokenPrefix = fmt.Sprintf("\uE000Q%d_", salt)
	}
	const tokenSuffix = "\uE001"

	var out strings.Builder
	out.Grow(len(line))
	var saved []savedSpan
	var missingQuoteMask uint32
	var missingBacktickMask uint32
	var numBuf [20]byte

	chunkStart := 0
	n := len(line)
	for i := 0; i < n; {
		b := line[i]
		if b == '`' {
			runEnd := i + 1
			for runEnd < n && line[runEnd] == '`' {
				runEnd++
			}
			tickLen := runEnd - i
			if tickLen <= 16 && (missingBacktickMask&(1<<uint(tickLen-1))) != 0 {
				i = runEnd
				continue
			}
			searchPos := runEnd
			closeStart := -1
			for searchPos < n {
				rel := strings.IndexByte(line[searchPos:], '`')
				if rel < 0 {
					break
				}
				nextTick := searchPos + rel
				nextEnd := nextTick + 1
				for nextEnd < n && line[nextEnd] == '`' {
					nextEnd++
				}
				if nextEnd-nextTick == tickLen {
					closeStart = nextTick
					break
				}
				searchPos = nextEnd
			}
			if closeStart < 0 {
				if tickLen <= 16 {
					missingBacktickMask |= 1 << uint(tickLen-1)
				}
				i = runEnd
				continue
			}
			if i > chunkStart {
				out.WriteString(line[chunkStart:i])
			}
			idx := len(saved)
			var shell string
			switch tickLen {
			case 1:
				shell = "``"
			case 2:
				shell = "````"
			default:
				ticks := line[i:runEnd]
				shell = ticks + ticks
			}
			saved = append(saved, savedSpan{
				raw:   line[i : closeStart+tickLen],
				shell: shell,
			})
			out.WriteString(tokenPrefix)
			out.Write(strconv.AppendInt(numBuf[:0], int64(idx), 10))
			out.WriteString(tokenSuffix)
			i = closeStart + tickLen
			chunkStart = i
			continue
		}

		if b < utf8.RuneSelf && b != '"' && b != '\'' {
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(line[i:])
		spec, ok := quotePairs[r]
		if !ok || (missingQuoteMask&spec.bit) != 0 {
			i += size
			continue
		}
		if r == '\'' && i > 0 && isASCIIWordByte(line[i-1]) {
			i += size
			continue
		}

		closeIdx := -1
		if r == '\'' || r == '\u2018' {
			searchFrom := i + size
			for searchFrom < n {
				rel := strings.IndexRune(line[searchFrom:], spec.close)
				if rel < 0 {
					break
				}
				cand := searchFrom + rel
				after := cand + utf8.RuneLen(spec.close)
				if after >= n || !isASCIIWordByte(line[after]) {
					closeIdx = cand
					break
				}
				searchFrom = after
			}
		} else {
			if rel := strings.IndexRune(line[i+size:], spec.close); rel >= 0 {
				closeIdx = i + size + rel
			}
		}

		if closeIdx < 0 {
			missingQuoteMask |= spec.bit
			i += size
			continue
		}

		if i > chunkStart {
			out.WriteString(line[chunkStart:i])
		}
		closeEnd := closeIdx + utf8.RuneLen(spec.close)
		idx := len(saved)
		saved = append(saved, savedSpan{
			raw:   line[i:closeEnd],
			shell: spec.shell,
		})
		out.WriteString(tokenPrefix)
		out.Write(strconv.AppendInt(numBuf[:0], int64(idx), 10))
		out.WriteString(tokenSuffix)
		i = closeEnd
		chunkStart = i
	}

	if len(saved) == 0 {
		return maskedLine{original: line, masked: line}
	}
	if chunkStart < n {
		out.WriteString(line[chunkStart:])
	}
	return maskedLine{
		original:    line,
		masked:      out.String(),
		tokenPrefix: tokenPrefix,
		tokenSuffix: tokenSuffix,
		saved:       saved,
	}
}

func (m maskedLine) replaceTokens(seg string, useRaw bool) string {
	if len(m.saved) == 0 || m.tokenPrefix == "" {
		return seg
	}
	var b strings.Builder
	b.Grow(len(seg))
	pos := 0
	prefixLen := len(m.tokenPrefix)
	suffixLen := len(m.tokenSuffix)
	for {
		rel := strings.Index(seg[pos:], m.tokenPrefix)
		if rel < 0 {
			b.WriteString(seg[pos:])
			break
		}
		start := pos + rel
		b.WriteString(seg[pos:start])
		numStart := start + prefixLen
		endRel := strings.Index(seg[numStart:], m.tokenSuffix)
		if endRel < 0 {
			b.WriteString(seg[start:])
			break
		}
		numStr := seg[numStart : numStart+endRel]
		idx := -1
		if len(numStr) > 0 && len(numStr) <= 9 {
			v := 0
			ok := true
			for k := 0; k < len(numStr); k++ {
				c := numStr[k]
				if c < '0' || c > '9' {
					ok = false
					break
				}
				v = v*10 + int(c-'0')
			}
			if ok {
				idx = v
			}
		}
		if idx < 0 || idx >= len(m.saved) {
			b.WriteString(seg[start : numStart+endRel+suffixLen])
		} else if useRaw {
			b.WriteString(m.saved[idx].raw)
		} else {
			b.WriteString(m.saved[idx].shell)
		}
		pos = numStart + endRel + suffixLen
	}
	return b.String()
}

func (m maskedLine) toTriggerText(seg string) string { return m.replaceTokens(seg, false) }
func (m maskedLine) toOriginalText(seg string) string {
	if seg == m.masked && m.original != "" {
		return m.original
	}
	return m.replaceTokens(seg, true)
}

// toMatchText replaces masked-span tokens with a single non-word separator ';'
// and collapses consecutive token/whitespace runs into one ';', preserving exact
// word-boundary and phrase-separation semantics for prohibition/classification regexes
// while shrinking backtick/quote-heavy inputs to O(non-quoted text).
func (m maskedLine) toMatchText(seg string) string {
	if len(m.saved) == 0 || m.tokenPrefix == "" {
		return seg
	}
	var b strings.Builder
	prefixLen := len(m.tokenPrefix)
	suffixLen := len(m.tokenSuffix)
	pos := 0
	prevWasSep := false
	for {
		rel := strings.Index(seg[pos:], m.tokenPrefix)
		if rel < 0 {
			if pos < len(seg) {
				b.WriteString(seg[pos:])
			}
			break
		}
		start := pos + rel
		between := seg[pos:start]
		if !prevWasSep || strings.Trim(between, " \t") != "" {
			b.WriteString(between)
			prevWasSep = false
		}
		numStart := start + prefixLen
		endRel := strings.Index(seg[numStart:], m.tokenSuffix)
		if endRel < 0 {
			b.WriteString(seg[start:])
			break
		}
		numStr := seg[numStart : numStart+endRel]
		idx := -1
		if len(numStr) > 0 && len(numStr) <= 9 {
			v := 0
			ok := true
			for k := 0; k < len(numStr); k++ {
				c := numStr[k]
				if c < '0' || c > '9' {
					ok = false
					break
				}
				v = v*10 + int(c-'0')
			}
			if ok {
				idx = v
			}
		}
		if idx < 0 || idx >= len(m.saved) {
			b.WriteString(seg[start : numStart+endRel+suffixLen])
			prevWasSep = false
		} else if !prevWasSep {
			b.WriteByte(';')
			prevWasSep = true
		}
		pos = numStart + endRel + suffixLen
	}
	return b.String()
}

func hasNonASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return true
		}
	}
	return false
}

func isObjectClueASCII(b byte) bool {
	return (b >= 'a' && b <= 'z') ||
		(b >= 'A' && b <= 'Z') ||
		(b >= '0' && b <= '9') ||
		b == '_' || b == '.' || b == '/' || b == '\\' || b == '-'
}

// hasObjectClue checks for at least two consecutive ASCII object-clue characters
// ([A-Za-z0-9_./\\-]{2,}) or two consecutive CJK ideographs ([\u4e00-\u9fff]{2,}),
// without Unicode case-folding extras (e.g. U+017F ſ, U+212A K).
func hasObjectClue(s string) bool {
	asciiRun := 0
	cjkRun := 0
	for i := 0; i < len(s); {
		b := s[i]
		if b < utf8.RuneSelf {
			cjkRun = 0
			if isObjectClueASCII(b) {
				asciiRun++
				if asciiRun >= 2 {
					return true
				}
			} else {
				asciiRun = 0
			}
			i++
			continue
		}
		asciiRun = 0
		r, size := utf8.DecodeRuneInString(s[i:])
		if r >= 0x4e00 && r <= 0x9fff {
			cjkRun++
			if cjkRun >= 2 {
				return true
			}
		} else {
			cjkRun = 0
		}
		i += size
	}
	return false
}

func isASCIIWordByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_'
}

func isASCIIAlpha(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

type maskedSentence struct {
	text     string
	question bool
}

func splitMaskedLineSentences(masked string) []string {
	parts := splitMaskedLineSentencesWithMeta(masked)
	if len(parts) == 0 {
		return nil
	}
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if !p.question {
			out = append(out, p.text)
		}
	}
	return out
}

func splitMaskedLineSentencesWithMeta(masked string) []maskedSentence {
	trimmed := strings.TrimSpace(masked)
	if trimmed == "" {
		return nil
	}
	var out []maskedSentence
	start := 0
	n := len(trimmed)
	for i := 0; i < n; {
		b := trimmed[i]
		if b != ';' && b != 0xE3 && b != 0xEF {
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(trimmed[i:])
		if r == '。' || r == '！' || r == '？' || r == '；' || r == ';' {
			seg := strings.TrimSpace(trimmed[start:i])
			isQuestion := r == '？'
			j := i + size
			for j < n {
				nr, nsize := utf8.DecodeRuneInString(trimmed[j:])
				if nr == '。' || nr == '！' || nr == '？' || nr == '；' || nr == ';' {
					if nr == '？' {
						isQuestion = true
					}
					j += nsize
				} else {
					break
				}
			}
			if seg != "" {
				splitASCIISentencesWithMeta(seg, isQuestion, &out)
			}
			start = j
			i = j
			continue
		}
		i += size
	}
	if start < n {
		if seg := strings.TrimSpace(trimmed[start:]); seg != "" {
			splitASCIISentencesWithMeta(seg, false, &out)
		}
	}
	return out
}

func splitASCIISentencesWithMeta(chunk string, chunkQuestion bool, out *[]maskedSentence) {
	start := 0
	n := len(chunk)
	for i := 0; i < n; i++ {
		ch := chunk[i]
		if ch != '.' && ch != '!' && ch != '?' {
			continue
		}
		if ch == '.' && i > 0 && isASCIIAlpha(chunk[i-1]) && (i == 1 || !isASCIIWordByte(chunk[i-2])) {
			continue
		}
		j := i + 1
		hasSpace := false
		for j < n && (chunk[j] == ' ' || chunk[j] == '\t') {
			hasSpace = true
			j++
		}
		if !hasSpace || j >= n {
			continue
		}
		seg := strings.TrimSpace(chunk[start:i])
		if seg != "" {
			q := chunkQuestion || ch == '?' || strings.HasSuffix(seg, "?") || strings.HasSuffix(seg, "？")
			*out = append(*out, maskedSentence{text: seg, question: q})
		}
		start = j
		i = j - 1
	}
	if start < n {
		seg := strings.TrimSpace(chunk[start:])
		if seg != "" {
			q := chunkQuestion || strings.HasSuffix(seg, "?") || strings.HasSuffix(seg, "？")
			*out = append(*out, maskedSentence{text: seg, question: q})
		}
	}
}

func stripBulletPrefix(trimmed string) (body string, isBullet bool) {
	if trimmed == "" {
		return "", false
	}
	if strings.HasPrefix(trimmed, "- ") || strings.HasPrefix(trimmed, "* ") || strings.HasPrefix(trimmed, "+ ") {
		return strings.TrimSpace(trimmed[2:]), true
	}
	if strings.HasPrefix(trimmed, "•") {
		return strings.TrimSpace(strings.TrimPrefix(trimmed, "•")), true
	}
	if strings.HasPrefix(trimmed, "(") || strings.HasPrefix(trimmed, "（") {
		openLen := 1
		if strings.HasPrefix(trimmed, "（") {
			openLen = len("（")
		}
		j := openLen
		for j < len(trimmed) && trimmed[j] >= '0' && trimmed[j] <= '9' {
			j++
		}
		if j > openLen && j < len(trimmed) {
			if trimmed[j] == ')' {
				return strings.TrimSpace(trimmed[j+1:]), true
			}
			if strings.HasPrefix(trimmed[j:], "）") {
				return strings.TrimSpace(trimmed[j+len("）"):]), true
			}
		}
	}
	j := 0
	for j < len(trimmed) && trimmed[j] >= '0' && trimmed[j] <= '9' {
		j++
	}
	if j > 0 && j < len(trimmed) {
		rest := trimmed[j:]
		if strings.HasPrefix(rest, ". ") || strings.HasPrefix(rest, ") ") {
			return strings.TrimSpace(rest[2:]), true
		}
		if strings.HasPrefix(rest, "、") {
			return strings.TrimSpace(rest[len("、"):]), true
		}
	}
	return trimmed, false
}

func splitInlineMixedBullets(line string) []string {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return nil
	}
	var items []string
	start := 0
	n := len(trimmed)
	for i := 0; i < n; i++ {
		if i > 0 && (trimmed[i] == ' ' || trimmed[i] == '\t') {
			j := i + 1
			for j < n && (trimmed[j] == ' ' || trimmed[j] == '\t') {
				j++
			}
			if j >= n {
				break
			}
			c := trimmed[j]
			if c != '-' && c != '*' && c != '+' && c != '(' && (c < '0' || c > '9') && c < utf8.RuneSelf {
				i = j - 1
				continue
			}
			rest := trimmed[j:]
			if _, ok := stripBulletPrefix(rest); ok {
				if seg := strings.TrimSpace(trimmed[start:i]); seg != "" {
					items = append(items, seg)
				}
				start = j
				i = start
			} else {
				i = j - 1
			}
		}
	}
	if start < n {
		if seg := strings.TrimSpace(trimmed[start:]); seg != "" {
			items = append(items, seg)
		}
	}
	return items
}

func isConstraintListHeader(triggerLine string) bool {
	if triggerLine == "" || len(triggerLine) > 120 {
		return false
	}
	if strings.HasSuffix(triggerLine, "?") || strings.HasSuffix(triggerLine, "？") {
		return false
	}
	isHeading := strings.HasPrefix(triggerLine, "#") ||
		strings.HasSuffix(triggerLine, ":") ||
		strings.HasSuffix(triggerLine, "：") ||
		strings.HasSuffix(triggerLine, ":**") ||
		strings.HasSuffix(triggerLine, "：**")
	if !isHeading {
		return false
	}
	return reListHeaderZH.MatchString(triggerLine) || reListHeaderEN.MatchString(triggerLine)
}

func hasExplicitProhibition(triggerText, originalText string) bool {
	if triggerText == "" || originalText == "" {
		return false
	}
	if (!hasNonASCII(triggerText) || !reProhibitionZH.MatchString(triggerText)) && !reProhibitionEN.MatchString(triggerText) {
		return false
	}
	return hasObjectClue(originalText)
}

func ExtractUserConstraints(texts []string) []string {
	var tier1 []string
	var tier2 []string

	for _, rawText := range texts {
		if strings.TrimSpace(rawText) == "" {
			continue
		}
		lines := strings.Split(strings.ReplaceAll(rawText, "\r\n", "\n"), "\n")
		var openFence *fenceState
		inConstraintList := false

		for _, rawLine := range lines {
			nextOpen, isBoundary := stepFenceState(openFence, rawLine)
			if isBoundary {
				openFence = nextOpen
				inConstraintList = false
				continue
			}
			if openFence != nil {
				continue
			}
			trimmed := strings.TrimSpace(rawLine)
			if trimmed == "" {
				inConstraintList = false
				continue
			}

			if inConstraintList {
				if body, ok := stripBulletPrefix(trimmed); ok && body != "" {
					for _, sub := range splitInlineMixedBullets(body) {
						subBody, _ := stripBulletPrefix(sub)
						if subBody == "" {
							continue
						}
						q := maskQuotedSpansForLine(subBody)
						trig := strings.TrimSpace(q.toMatchText(q.masked))
						if trig == "" {
							continue
						}
						if hasExplicitProhibition(trig, subBody) || transcript.ClassifyInstructionKind(trig) != transcript.InstructionGeneral {
							tier1 = append(tier1, subBody)
						} else {
							tier2 = append(tier2, subBody)
						}
					}
					continue
				}
				inConstraintList = false
			}

			lineMask := maskQuotedSpansForLine(trimmed)
			if strings.HasPrefix(trimmed, "#") ||
				strings.HasSuffix(trimmed, ":") ||
				strings.HasSuffix(trimmed, "：") ||
				strings.HasSuffix(trimmed, ":**") ||
				strings.HasSuffix(trimmed, "：**") {
				triggerLine := strings.TrimSpace(lineMask.toTriggerText(lineMask.masked))
				if isConstraintListHeader(triggerLine) {
					inConstraintList = true
					continue
				}
			}

			for _, sub := range splitInlineMixedBullets(lineMask.masked) {
				subClean, _ := stripBulletPrefix(sub)
				for _, maskedSeg := range splitMaskedLineSentences(subClean) {
					trig := strings.TrimSpace(lineMask.toMatchText(maskedSeg))
					if trig == "" {
						continue
					}
					hasProhib := (hasNonASCII(trig) && reProhibitionZH.MatchString(trig)) || reProhibitionEN.MatchString(trig)
					if hasProhib {
						orig := strings.TrimSpace(lineMask.toOriginalText(maskedSeg))
						if orig == "" {
							continue
						}
						if hasObjectClue(orig) {
							tier1 = append(tier1, orig)
							continue
						}
						kind := transcript.ClassifyInstructionKind(trig)
						if kind == transcript.InstructionRestriction ||
							kind == transcript.InstructionRevocation ||
							kind == transcript.InstructionScope {
							tier1 = append(tier1, orig)
						}
						continue
					}
					kind := transcript.ClassifyInstructionKind(trig)
					if kind == transcript.InstructionRestriction ||
						kind == transcript.InstructionRevocation ||
						kind == transcript.InstructionScope {
						orig := strings.TrimSpace(lineMask.toOriginalText(maskedSeg))
						if orig != "" {
							tier1 = append(tier1, orig)
						}
					}
				}
			}
		}
	}

	combined := make([]string, 0, len(tier1)+len(tier2))
	combined = append(combined, tier1...)
	combined = append(combined, tier2...)
	slices.Reverse(combined)
	out := cleanStringList(combined, maxConstraints)
	slices.Reverse(out)
	return out
}

var (
	startupSnapshotWorkspacePrefixes = []string{
		"[agy-dart startup snapshot] Workspace:",
		"[agy-fast startup snapshot] Workspace:",
	}
	reHostDeliveryMessage = lazyre.New(`(?im)(?:^|\n)\s*\[Message\][ \t]+timestamp=\S+[ \t]+sender=\S+`)
	reSubagentMsgWrapper  = lazyre.New(`(?i)\[Message\]\s+timestamp=\S+\s+sender=[0-9a-f-]{8,}|<original_task>|<subagent_reminder>|\brunning as a subagent,\s*invoked by a caller agent\b`)
)

// ExtractWorkspaceFromTranscript reads the head steps of txPath looking for a genuine
// SessionStart startup snapshot Workspace line belonging to conversationID, rejecting
// user/planner spoofing, subagent/error steps, host delivery wrappers, and unsafe roots.
func ExtractWorkspaceFromTranscript(txPath pathutil.Abs, conversationID string) string {
	if txPath == "" {
		return ""
	}
	f, err := os.Open(string(txPath))
	if err != nil {
		return ""
	}
	defer f.Close()

	convID := strings.TrimSpace(conversationID)
	home, _ := os.UserHomeDir()
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 64*1024), 2*1024*1024)
	stepCount := 0
	for scanner.Scan() && stepCount < 128 {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || line[0] != '{' {
			continue
		}
		stepCount++
		var step map[string]any
		if json.Unmarshal([]byte(line), &step) != nil || step == nil {
			continue
		}
		if ws := extractWorkspaceFromStepMap(step, convID, home); ws != "" {
			return ws
		}
	}
	return ""
}

func extractWorkspaceFromStepMap(step map[string]any, convID, home string) string {
	if convID != "" {
		for _, k := range []string{"conversation_id", "conversationId", "session_id", "sessionId"} {
			if id, ok := step[k].(string); ok {
				if trimmed := strings.TrimSpace(id); trimmed != "" && trimmed != convID {
					return ""
				}
			}
		}
	}
	if isSubagentStepMap(step) {
		return ""
	}
	if st, ok := step["status"].(string); ok {
		su := strings.ToUpper(strings.TrimSpace(st))
		if su == "ERROR" || su == "FAILED" {
			return ""
		}
	}
	rawType := ""
	if t, ok := step["type"].(string); ok {
		rawType = strings.TrimPrefix(strings.ToUpper(strings.TrimSpace(t)), "CORTEX_STEP_TYPE_")
	}
	role := ""
	if r, ok := step["role"].(string); ok {
		role = strings.ToLower(strings.TrimSpace(r))
	}
	isSystemStep := rawType == "SYSTEM_MESSAGE" || rawType == "SYSTEM" || (rawType == "" && role == "system")
	if !isSystemStep {
		return ""
	}
	rawText := extractStepAnyText(step["content"])
	if rawText == "" {
		rawText = extractStepAnyText(step["text"])
	}
	if rawText == "" {
		return ""
	}
	if reHostDeliveryMessage.MatchString(rawText) || reSubagentMsgWrapper.MatchString(rawText) {
		return ""
	}
	norm := strings.ReplaceAll(rawText, "\r\n", "\n")
	for _, line := range strings.Split(norm, "\n") {
		trimmedLine := strings.TrimSpace(line)
		for _, prefix := range startupSnapshotWorkspacePrefixes {
			if strings.HasPrefix(trimmedLine, prefix) {
				cand := strings.TrimSpace(trimmedLine[len(prefix):])
				if cand != "" && isSafeWorkspaceDirHandoff(cand, home) {
					if abs, err := filepath.Abs(cand); err == nil {
						return abs
					}
				}
			}
		}
	}
	return ""
}

func isSubagentStepMap(step map[string]any) bool {
	for _, k := range []string{"subagent", "is_subagent", "isSubagent", "isSidechain"} {
		if b, ok := step[k].(bool); ok && b {
			return true
		}
	}
	for _, k := range []string{"subagent_id", "subagentId"} {
		if s, ok := step[k].(string); ok && strings.TrimSpace(s) != "" {
			return true
		}
	}
	return false
}

func extractStepAnyText(v any) string {
	return extractStepText(v, nil)
}

func extractStepText(v any, accept func(map[string]any) bool) string {
	switch x := v.(type) {
	case string:
		if strings.TrimSpace(x) != "" {
			return x
		}
	case []any:
		var parts []string
		for _, item := range x {
			if s := extractStepText(item, accept); s != "" {
				parts = append(parts, s)
			}
		}
		return joinUserInputFragments(parts)
	case map[string]any:
		if accept != nil && !accept(x) {
			return ""
		}
		topText, _ := x["text"].(string)
		if merged := mergeUserInputText(topText, extractStepText(x["items"], accept)); merged != "" {
			return merged
		}
		for _, key := range []string{"content", "parts"} {
			if s := extractStepText(x[key], accept); s != "" {
				return s
			}
		}
	}
	return ""
}

func isSafeWorkspaceDirHandoff(dirPath, home string) bool {
	trimmed := strings.TrimSpace(dirPath)
	if trimmed == "" || strings.ContainsRune(trimmed, 0) || !filepath.IsAbs(trimmed) {
		return false
	}
	if len(trimmed) >= 2 && (trimmed[0] == '\\' || trimmed[0] == '/') && (trimmed[1] == '\\' || trimmed[1] == '/') {
		return false
	}
	abs, err := filepath.Abs(trimmed)
	if err != nil {
		return false
	}
	if len(abs) >= 2 && (abs[0] == '\\' || abs[0] == '/') && (abs[1] == '\\' || abs[1] == '/') {
		return false
	}
	st, err := os.Stat(abs)
	if err != nil || !st.IsDir() {
		return false
	}
	realPath, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return false
	}
	if len(realPath) >= 2 && (realPath[0] == '\\' || realPath[0] == '/') && (realPath[1] == '\\' || realPath[1] == '/') {
		return false
	}
	isRoot := func(p string) bool {
		c := filepath.Clean(p)
		if runtime.GOOS == "windows" {
			vol := filepath.VolumeName(c)
			if vol != "" {
				return strings.EqualFold(c, vol+string(filepath.Separator))
			}
		}
		return filepath.Dir(c) == c
	}
	if isRoot(abs) || isRoot(realPath) {
		return false
	}
	if home == "" {
		return true
	}
	homeAbs, err := filepath.Abs(home)
	if err != nil {
		return true
	}
	realHome := homeAbs
	if eval, err := filepath.EvalSymlinks(homeAbs); err == nil {
		realHome = eval
	}
	return !pathutil.Contains(pathutil.Abs(abs), pathutil.Abs(homeAbs)) &&
		!pathutil.Contains(pathutil.Abs(abs), pathutil.Abs(realHome)) &&
		!pathutil.Contains(pathutil.Abs(realPath), pathutil.Abs(homeAbs)) &&
		!pathutil.Contains(pathutil.Abs(realPath), pathutil.Abs(realHome))
}
