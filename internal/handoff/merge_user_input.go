package handoff

import (
	"strings"

	"agy-dart/internal/transcript"
)

func splitNonEmptyTrimmedLines(s string) []string {
	norm := strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	raw := strings.Split(norm, "\n")
	out := make([]string, 0, len(raw))
	for _, line := range raw {
		if t := strings.TrimSpace(line); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func isContiguousSubsequence(needle, haystack []string) bool {
	if len(needle) == 0 || len(needle) > len(haystack) {
		return false
	}
	for i := 0; i <= len(haystack)-len(needle); i++ {
		matched := true
		for j := range needle {
			if haystack[i+j] != needle[j] {
				matched = false
				break
			}
		}
		if matched {
			return true
		}
	}
	return false
}

func mergeFileKey(raw string) string {
	s := strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/")
	if s == "" {
		return ""
	}
	cleaned := cleanSlashPathPreservingPrefix(s)
	for strings.HasPrefix(cleaned, "./") {
		cleaned = strings.TrimPrefix(cleaned, "./")
	}
	return strings.ToLower(cleaned)
}

func decisionFiles(d RecoveryDecision) []string {
	seen := make(map[string]bool)
	var out []string
	add := func(raw string) {
		fk := mergeFileKey(raw)
		if fk == "" || seen[fk] {
			return
		}
		seen[fk] = true
		out = append(out, fk)
	}
	add(d.File)
	for _, f := range d.Files {
		add(f)
	}
	for _, t := range d.Targets {
		add(t.File)
	}
	if d.Scope != nil {
		for _, m := range d.Scope.Members {
			add(m.File)
		}
	}
	return out
}

type mergeTopRestrictions struct {
	allBlocked       bool
	blockedActions   map[string]bool
	banAllEdit       bool
	exclusiveEdit    bool
	prevSrcRevoked   bool
	unresolvedAppend bool
	releaseAll       bool
	releaseTargets   map[string]bool
	fileActions      map[string]map[string]bool
}

func collectTopRestrictions(topText string) mergeTopRestrictions {
	r := mergeTopRestrictions{
		blockedActions: make(map[string]bool),
		releaseTargets: make(map[string]bool),
		fileActions:    make(map[string]map[string]bool),
	}
	msg := parseInstructions(topText)
	for _, rule := range msg.rules {
		if !rule.hasDecision {
			continue
		}
		d := rule.decision
		if d.Unresolved {
			if d.Action == "all" {
				r.allBlocked = true
			} else if d.Action != "" {
				r.blockedActions[d.Action] = true
			}
			continue
		}
		switch d.Action {
		case "all":
			r.allBlocked = true
		case "previous-source-edit":
			r.prevSrcRevoked = true
		case "append":
			r.unresolvedAppend = true
		case "release":
			if d.Kind == transcript.InstructionRevocation || d.Hold {
				if d.Target == "" {
					r.releaseAll = true
				} else {
					r.releaseTargets[d.Target] = true
				}
				if d.ReleaseType != "" {
					r.releaseTargets[d.ReleaseType] = true
				}
			}
		case "edit", "read", "file":
			if d.Action == "edit" && d.Exclusive {
				if !d.Grant && len(decisionFiles(d)) == 0 {
					r.banAllEdit = true
				} else if d.Grant {
					r.exclusiveEdit = true
				}
			}
			if d.Kind == transcript.InstructionRestriction || d.Kind == transcript.InstructionRevocation || d.Hold {
				for _, fk := range decisionFiles(d) {
					acts := r.fileActions[fk]
					if acts == nil {
						acts = make(map[string]bool)
						r.fileActions[fk] = acts
					}
					acts[d.Action] = true
				}
			}
		}
	}
	return r
}

func (r mergeTopRestrictions) conflictsWith(d RecoveryDecision) bool {
	if !d.Grant && d.Kind != transcript.InstructionGrant && d.Kind != transcript.InstructionScope {
		return false
	}
	if r.allBlocked || r.blockedActions[d.Action] {
		return true
	}
	if d.Action == "release" {
		return r.releaseAll || r.releaseTargets[d.Target] || (d.ReleaseType != "" && r.releaseTargets[d.ReleaseType])
	}
	if d.Action != "edit" && d.Action != "read" && d.Action != "file" {
		return false
	}
	if r.blockedActions["file"] && (d.Action == "edit" || d.Action == "read") {
		return true
	}
	if d.Append && r.unresolvedAppend {
		return true
	}
	if d.Action == "edit" && (r.banAllEdit || r.exclusiveEdit) {
		return true
	}
	files := decisionFiles(d)
	if d.Action == "edit" && r.prevSrcRevoked {
		if len(files) == 0 {
			return true
		}
		for _, fk := range files {
			if !reDocPath.MatchString(fk) {
				return true
			}
		}
	}
	for _, fk := range files {
		acts := r.fileActions[fk]
		if acts == nil {
			continue
		}
		if acts[d.Action] || acts["file"] || (d.Action == "file" && (acts["edit"] || acts["read"])) {
			return true
		}
	}
	return false
}

func clauseConflictsWithTop(clause string, restrictions mergeTopRestrictions) bool {
	d, ok := ClassifyRecoveryInstruction(clause)
	if !ok {
		return false
	}
	return restrictions.conflictsWith(d)
}

func splitLineIntoMergeClauses(line string) []string {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return nil
	}
	q := maskQuotedSpansForLine(trimmed)
	var out []string
	for _, sub := range splitInlineMixedBullets(q.masked) {
		subClean, _ := stripBulletPrefix(sub)
		for _, sent := range splitMaskedLineSentencesWithMeta(subClean) {
			for _, span := range decisionClauses(sent.text, q) {
				text := strings.TrimSpace(q.toOriginalText(span))
				if text != "" {
					out = append(out, text)
				}
			}
		}
	}
	if len(out) == 0 {
		return []string{trimmed}
	}
	return out
}

func clauseHeader(cl string) string {
	header := strings.TrimSpace(cl)
	if hb, ok := stripBulletPrefix(header); ok && hb != "" {
		header = hb
	}
	header = strings.TrimSpace(strings.TrimLeft(header, "#"))
	if strings.HasPrefix(header, "**") && strings.HasSuffix(header, "**") && len(header) >= 4 {
		header = strings.TrimSpace(header[2 : len(header)-2])
	}
	return header
}

func detectReportHeaderForLine(trimmed string, indent int) *reportState {
	q := maskQuotedSpansForLine(trimmed)
	for _, cl := range splitLineIntoMergeClauses(trimmed) {
		header := clauseHeader(cl)
		if isReportedStatementHeader(header) {
			intro := reReportedProse.FindStringIndex(q.masked)
			bodyAfter := ""
			if intro != nil {
				bodyAfter = strings.TrimLeft(q.masked[intro[1]:], " \t")
			}
			_, bodyHasBullet := stripBulletPrefix(bodyAfter)
			return &reportState{
				indent:     indent,
				heading:    strings.HasSuffix(header, ":") || strings.HasSuffix(header, "："),
				blank:      false,
				hasListInd: bodyHasBullet,
				listIndent: indent,
			}
		}
	}
	return nil
}

func scanTrailingTopContext(topRawLines []string) (*fenceState, *reportState) {
	var fence *fenceState
	var report *reportState
	for _, rawLine := range topRawLines {
		nextFence, isBoundary := stepFenceState(fence, rawLine)
		if isBoundary {
			fence = nextFence
			if report != nil && fence == nil {
				report.heading = false
			}
			continue
		}
		if fence != nil {
			continue
		}
		trimmed := strings.TrimSpace(rawLine)
		if trimmed == "" {
			if report != nil {
				report.blank = true
			}
			continue
		}
		_, isBullet := stripBulletPrefix(trimmed)
		indent := len(rawLine) - len(strings.TrimLeft(rawLine, " \t"))
		if report != nil {
			sibling := isBullet && report.hasListInd && indent >= report.listIndent
			if !report.blank || report.heading || sibling || indent > report.indent {
				if isBullet && !report.hasListInd {
					report.hasListInd = true
					report.listIndent = indent
				}
				report.blank = false
				report.heading = false
				continue
			}
			report = nil
		}
		if lr := detectReportHeaderForLine(trimmed, indent); lr != nil {
			report = lr
		}
	}
	return fence, report
}

func mergeUserInputText(topText, itemsText string) string {
	topLines := splitNonEmptyTrimmedLines(topText)
	itemLines := splitNonEmptyTrimmedLines(itemsText)
	if len(topLines) == 0 {
		return itemsText
	}
	if len(itemLines) == 0 {
		return topText
	}
	if len(topLines) == len(itemLines) && isContiguousSubsequence(topLines, itemLines) {
		return topText
	}
	if isContiguousSubsequence(itemLines, topLines) {
		return topText
	}

	restrictions := collectTopRestrictions(topText)
	seenTop := make(map[string]bool, len(topLines))
	for _, line := range topLines {
		seenTop[line] = true
	}

	normTop := strings.ReplaceAll(strings.ReplaceAll(topText, "\r\n", "\n"), "\r", "\n")
	topRawLines := strings.Split(normTop, "\n")
	normItems := strings.ReplaceAll(strings.ReplaceAll(itemsText, "\r\n", "\n"), "\r", "\n")
	itemRawLines := strings.Split(normItems, "\n")

	firstTopIdx := -1
	{
		var scanFence *fenceState
		var scanReport *reportState
		for idx, rawLine := range itemRawLines {
			nextFence, isBoundary := stepFenceState(scanFence, rawLine)
			trimmed := strings.TrimSpace(rawLine)
			if isBoundary {
				scanFence = nextFence
				if scanReport != nil && scanFence == nil {
					scanReport.heading = false
				}
				continue
			}
			if scanFence != nil {
				continue
			}
			if trimmed == "" {
				if scanReport != nil {
					scanReport.blank = true
				}
				continue
			}
			_, isBullet := stripBulletPrefix(trimmed)
			indent := len(rawLine) - len(strings.TrimLeft(rawLine, " \t"))
			if scanReport != nil {
				sibling := isBullet && scanReport.hasListInd && indent >= scanReport.listIndent
				if !scanReport.blank || scanReport.heading || sibling || indent > scanReport.indent {
					if isBullet && !scanReport.hasListInd {
						scanReport.hasListInd = true
						scanReport.listIndent = indent
					}
					scanReport.blank = false
					scanReport.heading = false
					continue
				}
				scanReport = nil
			}
			if seenTop[trimmed] {
				firstTopIdx = idx
				break
			}
			if lr := detectReportHeaderForLine(trimmed, indent); lr != nil {
				scanReport = lr
			}
		}
	}

	var preGrants []string
	var extraClauses []string
	seenExtra := make(map[string]bool, len(itemLines))
	var fence *fenceState
	var report *reportState
	reportBlankPending := false
	lastTarget := ""

	for lineIdx, rawLine := range itemRawLines {
		nextFence, isBoundary := stepFenceState(fence, rawLine)
		trimmed := strings.TrimSpace(rawLine)
		if isBoundary {
			fence = nextFence
			if report != nil && fence == nil {
				report.heading = false
			}
			if trimmed != "" {
				extraClauses = append(extraClauses, trimmed)
				lastTarget = "extra"
			}
			continue
		}
		if fence != nil {
			if trimmed != "" {
				extraClauses = append(extraClauses, trimmed)
				lastTarget = "extra"
			}
			continue
		}
		if trimmed == "" {
			if report != nil {
				report.blank = true
				reportBlankPending = true
			}
			continue
		}

		_, isBullet := stripBulletPrefix(trimmed)
		indent := len(rawLine) - len(strings.TrimLeft(rawLine, " \t"))
		if report != nil {
			sibling := isBullet && report.hasListInd && indent >= report.listIndent
			if !report.blank || report.heading || sibling || indent > report.indent {
				if isBullet && !report.hasListInd {
					report.hasListInd = true
					report.listIndent = indent
				}
				report.blank = false
				report.heading = false
				reportBlankPending = false
				extraClauses = append(extraClauses, trimmed)
				lastTarget = "extra"
				continue
			}
			if reportBlankPending {
				extraClauses = append(extraClauses, "")
				reportBlankPending = false
			}
			report = nil
		}

		lineReport := detectReportHeaderForLine(trimmed, indent)
		if seenTop[trimmed] || seenExtra[trimmed] {
			if lineReport != nil {
				report = lineReport
				extraClauses = append(extraClauses, trimmed)
				lastTarget = "extra"
			}
			continue
		}
		seenExtra[trimmed] = true

		// Keep disclaimers anchored to the clause they qualify so they cannot erase topText bans.
		if discScope := exampleScope(clauseHeader(trimmed)); discScope != "" {
			if discScope == "sentence" && lastTarget == "extra" {
				extraClauses = append(extraClauses, trimmed)
			} else {
				preGrants = append(preGrants, trimmed)
				lastTarget = "pre"
			}
			continue
		}

		clauses := splitLineIntoMergeClauses(trimmed)
		lineMsg := parseInstructions(trimmed)
		hasConflict := false
		for _, rule := range lineMsg.rules {
			if rule.hasDecision && restrictions.conflictsWith(rule.decision) {
				hasConflict = true
				break
			}
		}

		if lineReport != nil {
			report = lineReport
		}

		if !hasConflict {
			if firstTopIdx >= 0 && lineIdx < firstTopIdx && lineReport == nil {
				preGrants = append(preGrants, trimmed)
				lastTarget = "pre"
			} else {
				extraClauses = append(extraClauses, trimmed)
				lastTarget = "extra"
			}
			continue
		}
		if len(clauses) == 1 {
			preGrants = append(preGrants, trimmed)
			lastTarget = "pre"
			continue
		}
		reportedInLine := false
		for _, cl := range clauses {
			if isReportedStatementHeader(clauseHeader(cl)) {
				reportedInLine = true
			}
			if seenTop[cl] || seenExtra[cl] {
				continue
			}
			seenExtra[cl] = true
			if !reportedInLine && clauseConflictsWithTop(cl, restrictions) {
				preGrants = append(preGrants, cl)
				lastTarget = "pre"
			} else {
				extraClauses = append(extraClauses, cl)
				lastTarget = "extra"
			}
		}
	}
	if reportBlankPending {
		extraClauses = append(extraClauses, "")
	}

	if len(preGrants) == 0 && len(extraClauses) == 0 {
		return topText
	}
	var closers []string
	if len(extraClauses) > 0 {
		topFence, topReport := scanTrailingTopContext(topRawLines)
		if topFence != nil {
			closers = append(closers, strings.Repeat(string(topFence.ch), topFence.len))
		}
		if topReport != nil {
			if topReport.heading {
				closers = append(closers, "<!-- -->", "")
			} else if !topReport.blank {
				closers = append(closers, "")
			}
		}
	}
	merged := make([]string, 0, len(preGrants)+len(topRawLines)+len(closers)+len(extraClauses))
	merged = append(merged, preGrants...)
	merged = append(merged, topRawLines...)
	merged = append(merged, closers...)
	merged = append(merged, extraClauses...)
	return strings.Join(merged, "\n")
}
