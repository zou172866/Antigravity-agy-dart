package handoff

import (
	"strings"

	"agy-dart/internal/transcript"
)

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

type mergeContextScanner struct {
	fence              *fenceState
	report             *reportState
	reportBlankPending bool
}

func (s *mergeContextScanner) step(rawLine string) (trimmed string, indent int, inContext, flushBlank bool) {
	nextFence, isBoundary := stepFenceState(s.fence, rawLine)
	trimmed = strings.TrimSpace(rawLine)
	if isBoundary {
		s.fence = nextFence
		if s.report != nil && s.fence == nil {
			s.report.heading = false
		}
		return trimmed, 0, true, false
	}
	if s.fence != nil {
		return trimmed, 0, true, false
	}
	if trimmed == "" {
		if s.report != nil {
			s.report.blank = true
			s.reportBlankPending = true
		}
		return "", 0, true, false
	}
	_, isBullet := stripBulletPrefix(trimmed)
	indent = len(rawLine) - len(strings.TrimLeft(rawLine, " \t"))
	if s.report != nil {
		sibling := isBullet && s.report.hasListInd && indent >= s.report.listIndent
		if !s.report.blank || s.report.heading || sibling || indent > s.report.indent {
			if isBullet && !s.report.hasListInd {
				s.report.hasListInd = true
				s.report.listIndent = indent
			}
			s.report.blank = false
			s.report.heading = false
			s.reportBlankPending = false
			return trimmed, indent, true, false
		}
		flushBlank = s.reportBlankPending
		s.reportBlankPending = false
		s.report = nil
		return trimmed, indent, false, flushBlank
	}
	return trimmed, indent, false, false
}

func scanMergeContext(rawLines []string, stopOn map[string]bool) (*fenceState, *reportState, int) {
	var s mergeContextScanner
	for idx, rawLine := range rawLines {
		trimmed, indent, inContext, _ := s.step(rawLine)
		if inContext {
			continue
		}
		if stopOn != nil && stopOn[trimmed] {
			return s.fence, s.report, idx
		}
		if lr := detectReportHeaderForLine(trimmed, indent); lr != nil {
			s.report = lr
		}
	}
	return s.fence, s.report, -1
}

func mergeUserInputText(topText, itemsText string) string {
	topLines, itemLines, direct, done := transcript.PrepareUserInputMerge(topText, itemsText)
	if done {
		return direct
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

	_, _, firstTopIdx := scanMergeContext(itemRawLines, seenTop)

	var preGrants []string
	var extraClauses []string
	seenExtra := make(map[string]bool, len(itemLines))
	var ctx mergeContextScanner
	lastTarget := ""

	for lineIdx, rawLine := range itemRawLines {
		trimmed, indent, inContext, flushBlank := ctx.step(rawLine)
		if inContext {
			if trimmed != "" {
				extraClauses = append(extraClauses, trimmed)
				lastTarget = "extra"
			}
			continue
		}
		if flushBlank {
			extraClauses = append(extraClauses, "")
		}

		lineReport := detectReportHeaderForLine(trimmed, indent)
		if seenTop[trimmed] || seenExtra[trimmed] {
			if lineReport != nil {
				ctx.report = lineReport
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
			ctx.report = lineReport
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
	if ctx.reportBlankPending {
		extraClauses = append(extraClauses, "")
	}

	if len(preGrants) == 0 && len(extraClauses) == 0 {
		return topText
	}
	var closers []string
	if len(extraClauses) > 0 {
		topFence, topReport, _ := scanMergeContext(topRawLines, nil)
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
