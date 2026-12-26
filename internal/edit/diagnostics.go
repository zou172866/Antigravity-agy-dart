package edit

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"agy-dart/internal/textdiff"
	"agy-dart/internal/utf8cap"
)

const (
	maxAutoShiftLines      = 50
	maxDiffLinesNew        = 40
	maxClosestSnippetLines = 10
	minClosestMatchScore   = 2.5
	tabMarkerLegend        = " (→ = \\t tab; use real \\t in target, not →)"
)

func formatLineSpanLabel(start, end int) string {
	if end <= 0 || start == end {
		return strconv.Itoa(start)
	}
	return fmt.Sprintf("%d-%d", start, end)
}

func computeDriftDistance(reqStart, reqEnd, matchStart, matchEnd int) int {
	if matchEnd < reqStart {
		return reqStart - matchEnd
	}
	if matchStart > reqEnd {
		return matchStart - reqEnd
	}
	return 0
}

// findUniqueGlobalAutoShift recovers a hunk whose target missed its requested
// startLine..endLine window ONLY when there is a single globally unique,
// non-overlapping match in the file within maxAutoShiftLines lines of the window.
func findUniqueGlobalAutoShift(norm, normTarget string, lineStarts []int, startLine, endLine int) (offset int, shiftLabel string, drift int, ok bool) {
	if normTarget == "" {
		return 0, "", 0, false
	}
	var matches []int
	pos := 0
	for pos <= len(norm)-len(normTarget) {
		relIdx := strings.Index(norm[pos:], normTarget)
		if relIdx < 0 {
			break
		}
		absIdx := pos + relIdx
		matches = append(matches, absIdx)
		if len(matches) > 1 {
			return 0, "", 0, false
		}
		pos = absIdx + len(normTarget)
	}
	if len(matches) != 1 {
		return 0, "", 0, false
	}

	off := matches[0]
	// Reject overlapping self-match inside norm (e.g. target="aa" in "aaa").
	if len(normTarget) > 1 && off+1 <= len(norm)-len(normTarget) {
		if strings.Index(norm[off+1:], normTarget) >= 0 {
			return 0, "", 0, false
		}
	}

	reqStart := max(1, startLine)
	reqEnd := endLine
	if reqEnd == 0 {
		reqEnd = len(lineStarts)
	}
	matchStart := offsetToLine(lineStarts, off)
	matchEnd := offsetToLine(lineStarts, max(off, off+len(normTarget)-1))
	drift = computeDriftDistance(reqStart, reqEnd, matchStart, matchEnd)
	if drift > maxAutoShiftLines {
		return 0, "", drift, false
	}

	label := fmt.Sprintf("L%s->L%s",
		formatLineSpanLabel(reqStart, reqEnd),
		formatLineSpanLabel(matchStart, matchEnd),
	)
	return off, label, drift, true
}

func splitLinesPreserve(s string) []string {
	lines := strings.Split(s, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

func formatVisibleTabs(line string) (rendered string, hasTabs bool) {
	if !strings.ContainsRune(line, '\t') {
		return line, false
	}
	return strings.ReplaceAll(line, "\t", "→"), true
}

func leadingWhitespace(line string) string {
	for i := 0; i < len(line); i++ {
		if line[i] != ' ' && line[i] != '\t' {
			return line[:i]
		}
	}
	return line
}

func normalizeLineWS(line string) string {
	return strings.Trim(line, " \t")
}

func classifyWhitespaceDiff(fileLines, targetLines []string) string {
	var fileHasTabs, fileHasSpaces, targetHasTabs, targetHasSpaces bool
	var indentMismatch, trailingMismatch bool

	for i := 0; i < len(fileLines) && i < len(targetLines); i++ {
		fl, tl := fileLines[i], targetLines[i]
		fWS := leadingWhitespace(fl)
		tWS := leadingWhitespace(tl)
		if strings.ContainsRune(fWS, '\t') {
			fileHasTabs = true
		}
		if strings.ContainsRune(fWS, ' ') {
			fileHasSpaces = true
		}
		if strings.ContainsRune(tWS, '\t') {
			targetHasTabs = true
		}
		if strings.ContainsRune(tWS, ' ') {
			targetHasSpaces = true
		}
		if fWS != tWS && strings.TrimLeft(fl, " \t") == strings.TrimLeft(tl, " \t") {
			indentMismatch = true
		}
		if strings.TrimRight(fl, " \t") == strings.TrimRight(tl, " \t") && fl != tl {
			trailingMismatch = true
		}
	}

	switch {
	case fileHasTabs && !targetHasTabs && targetHasSpaces:
		return "file uses tab (\\t) indentation while target uses spaces"
	case !fileHasTabs && fileHasSpaces && targetHasTabs:
		return "file uses spaces while target uses tab (\\t) indentation"
	case indentMismatch:
		return "leading indentation width differs"
	case trailingMismatch:
		return "trailing whitespace differs"
	default:
		return "whitespace/indentation differs"
	}
}

func buildTargetNotFoundDiagnostic(norm, normTarget string, lineStarts []int, startLine, endLine int, replaceAll bool) string {
	var notes []string

	if strings.ContainsRune(normTarget, '→') {
		notes = append(notes, "Target contains literal '→' marker — in diffs/diagnostics, → stands for '\\t' (tab); use real '\\t' characters in target.")
	}

	hasExactOutsideHint := false
	if startLine > 0 || endLine > 0 {
		var matches []int
		pos := 0
		for pos <= len(norm)-len(normTarget) {
			relIdx := strings.Index(norm[pos:], normTarget)
			if relIdx < 0 {
				break
			}
			absIdx := pos + relIdx
			matches = append(matches, absIdx)
			pos = absIdx + max(1, len(normTarget))
		}
		if len(matches) > 1 {
			var hitLines []string
			for i, off := range matches {
				if i >= 5 {
					break
				}
				hitLines = append(hitLines, strconv.Itoa(offsetToLine(lineStarts, off)))
			}
			notes = append(notes, fmt.Sprintf("Target matched %d times outside range (lines: %s); auto-shift skipped because match is not unique — adjust startLine/endLine or omit them.", len(matches), strings.Join(hitLines, ", ")))
			hasExactOutsideHint = true
		} else if len(matches) == 1 {
			gIdx := matches[0]
			mLine := offsetToLine(lineStarts, gIdx)
			if replaceAll {
				notes = append(notes, fmt.Sprintf("Exact match found outside range at L%d (auto-shift disabled for replaceAll: true) — adjust startLine/endLine or omit them.", mLine))
				hasExactOutsideHint = true
			} else if len(normTarget) > 1 && gIdx+1 <= len(norm)-len(normTarget) && strings.Index(norm[gIdx+1:], normTarget) >= 0 {
				notes = append(notes, fmt.Sprintf("Match found outside range at L%d, but auto-shift skipped due to overlapping match — adjust startLine/endLine or provide more context.", mLine))
				hasExactOutsideHint = true
			} else {
				reqStart := max(1, startLine)
				reqEnd := endLine
				if reqEnd == 0 {
					reqEnd = len(lineStarts)
				}
				mEnd := offsetToLine(lineStarts, max(gIdx, gIdx+len(normTarget)-1))
				drift := computeDriftDistance(reqStart, reqEnd, mLine, mEnd)
				if drift > maxAutoShiftLines {
					notes = append(notes, fmt.Sprintf("Exact match found outside range at L%d (drift %d lines > %d auto-shift limit) — adjust startLine/endLine or omit them.", mLine, drift, maxAutoShiftLines))
					hasExactOutsideHint = true
				}
			}
		}
	}

	fileLines := splitLinesPreserve(norm)
	targetLines := splitLinesPreserve(normTarget)
	if len(fileLines) > 0 && len(targetLines) > 0 && len(targetLines) <= len(fileLines) {
		searchStart := 0
		searchEnd := len(fileLines) - len(targetLines)
		matchIdx := -1
		if startLine > 0 || endLine > 0 {
			wS := max(0, startLine-1)
			wE := len(fileLines) - len(targetLines)
			if endLine > 0 {
				wE = min(wE, endLine-1)
			}
			for i := wS; i <= wE; i++ {
				if linesMatchNormalizedWS(fileLines[i:i+len(targetLines)], targetLines) {
					matchIdx = i
					break
				}
			}
		}
		if matchIdx < 0 {
			for i := searchStart; i <= searchEnd; i++ {
				if linesMatchNormalizedWS(fileLines[i:i+len(targetLines)], targetLines) {
					matchIdx = i
					break
				}
			}
		}
		if matchIdx >= 0 {
			reason := classifyWhitespaceDiff(fileLines[matchIdx:matchIdx+len(targetLines)], targetLines)
			snippet, hasTabs := renderNumberedSnippet(fileLines, matchIdx+1, min(len(fileLines), matchIdx+len(targetLines)), 3)
			legend := ""
			if hasTabs {
				legend = tabMarkerLegend
			}
			notes = append(notes, fmt.Sprintf("Whitespace mismatch near L%d (%s)%s:\n%s", matchIdx+1, reason, legend, snippet))
			return " " + strings.Join(notes, " ")
		}
	}

	if !hasExactOutsideHint && len(fileLines) > 0 && len(targetLines) > 0 {
		if closest := findClosestRegionSnippet(fileLines, targetLines, startLine, endLine); closest != "" {
			notes = append(notes, closest)
			return " " + strings.Join(notes, " ")
		}
	}

	// Fallback: show a compact nearby slice when startLine/endLine was given or target is missing.
	if len(fileLines) > 0 && (startLine > 0 || endLine > 0) {
		s := max(1, startLine)
		e := min(len(fileLines), s+2)
		if endLine > 0 && endLine < e {
			e = endLine
		}
		snippet, hasTabs := renderNumberedSnippet(fileLines, s, e, 3)
		if snippet != "" {
			legend := ""
			if hasTabs {
				legend = tabMarkerLegend
			}
			notes = append(notes, fmt.Sprintf("Actual lines near L%d%s:\n%s", s, legend, snippet))
		}
	}

	if len(notes) == 0 {
		return ""
	}
	return " " + strings.Join(notes, " ")
}

func isASCIIWordTokenByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_' || b == '$'
}

func isCJKUnifiedRune(r rune) bool {
	return r >= 0x4E00 && r <= 0x9FFF
}

func extractLineTokens(trimmedLine string) map[string]struct{} {
	tokens := make(map[string]struct{})
	n := len(trimmedLine)
	i := 0
	for i < n {
		b := trimmedLine[i]
		if isASCIIWordTokenByte(b) {
			start := i
			for i < n && isASCIIWordTokenByte(trimmedLine[i]) {
				i++
			}
			if i-start >= 3 {
				tokens[trimmedLine[start:i]] = struct{}{}
			}
			continue
		}
		if b >= 0x80 {
			start := i
			cjkCount := 0
			for i < n && trimmedLine[i] >= 0x80 {
				r, width := utf8.DecodeRuneInString(trimmedLine[i:])
				if width == 0 || !isCJKUnifiedRune(r) {
					if cjkCount == 0 {
						i += max(1, width)
					}
					break
				}
				cjkCount++
				i += width
			}
			if cjkCount >= 2 {
				tokens[trimmedLine[start:i]] = struct{}{}
			}
			continue
		}
		i++
	}
	if len(tokens) > 0 {
		return tokens
	}
	for _, field := range strings.Fields(trimmedLine) {
		if len(field) >= 2 {
			tokens[field] = struct{}{}
		}
	}
	return tokens
}

func tokenWeight(tok string) int {
	if len(tok) >= 12 && tok[0] >= 0x80 {
		// A 4+ rune CJK phrase carries multiple words of signal.
		if utf8.RuneCountInString(tok) >= 4 {
			return 3
		}
	}
	return 1
}

func tokenOverlapRatio(lineTokens, anchorTokens map[string]struct{}) (hits int, ratio float64) {
	if len(anchorTokens) == 0 || len(lineTokens) == 0 {
		return 0, 0
	}
	totalWeight := 0
	hitWeight := 0
	for tok := range anchorTokens {
		w := tokenWeight(tok)
		totalWeight += w
		if _, ok := lineTokens[tok]; ok {
			hits++
			hitWeight += w
		}
	}
	if totalWeight == 0 {
		return 0, 0
	}
	return hits, float64(hitWeight) / float64(totalWeight)
}

func findClosestRegionSnippet(fileLines, targetLines []string, startLine, endLine int) string {
	var trimmedTargets []string
	for _, tl := range targetLines {
		if t := strings.TrimSpace(tl); t != "" {
			trimmedTargets = append(trimmedTargets, t)
		}
	}
	if len(trimmedTargets) == 0 {
		return ""
	}

	firstAnchor := trimmedTargets[0]
	for _, tl := range trimmedTargets {
		if len(tl) >= 6 {
			firstAnchor = tl
			break
		}
	}
	longestAnchor := trimmedTargets[0]
	for _, tl := range trimmedTargets {
		if len(tl) > len(longestAnchor) {
			longestAnchor = tl
		}
	}

	primaryTokens := extractLineTokens(firstAnchor)
	longestTokens := extractLineTokens(longestAnchor)
	var lookaheadTokens []map[string]struct{}
	if len(trimmedTargets) > 1 {
		lookahead := min(len(trimmedTargets), 6)
		lookaheadTokens = make([]map[string]struct{}, lookahead)
		for k := 1; k < lookahead; k++ {
			lookaheadTokens[k] = extractLineTokens(trimmedTargets[k])
		}
	}

	trimmedFileLines := make([]string, len(fileLines))
	for i, fl := range fileLines {
		trimmedFileLines[i] = strings.TrimSpace(fl)
	}

	scoreWindow := func(scanStart, scanEnd int) (int, float64) {
		bestIdx := -1
		bestScore := 0.0
		for i := scanStart; i <= scanEnd; i++ {
			line := trimmedFileLines[i]
			if line == "" {
				continue
			}
			score := 0.0
			var lineTokens map[string]struct{}
			getLineTokens := func() map[string]struct{} {
				if lineTokens == nil {
					lineTokens = extractLineTokens(line)
				}
				return lineTokens
			}

			if line == firstAnchor {
				score += 10
			} else if len(firstAnchor) >= 8 && (strings.Contains(line, firstAnchor) || strings.Contains(firstAnchor, line)) {
				score += 6
			} else if len(primaryTokens) > 0 {
				hits, ratio := tokenOverlapRatio(getLineTokens(), primaryTokens)
				if hits >= 2 || (hits >= 1 && len(primaryTokens) <= 2 && hits == len(primaryTokens)) {
					score += 4.0 * ratio
				}
			}

			if longestAnchor != firstAnchor {
				if line == longestAnchor {
					score += 8
				} else if len(longestAnchor) >= 10 && strings.Contains(line, longestAnchor) {
					score += 5
				} else if len(longestTokens) >= 2 {
					hits, ratio := tokenOverlapRatio(getLineTokens(), longestTokens)
					if hits >= 2 {
						score += 3.0 * ratio
					}
				}
			}

			if score >= 2 && len(trimmedTargets) > 1 {
				lookahead := min(len(trimmedTargets), 6)
				for k := 1; k < lookahead && i+k < len(trimmedFileLines); k++ {
					nextLine := trimmedFileLines[i+k]
					tgtLine := trimmedTargets[k]
					if nextLine == "" || tgtLine == "" {
						continue
					}
					if nextLine == tgtLine || (len(tgtLine) >= 8 && strings.Contains(nextLine, tgtLine)) {
						score += 3
					} else if len(lookaheadTokens[k]) > 0 {
						hits, ratio := tokenOverlapRatio(extractLineTokens(nextLine), lookaheadTokens[k])
						if hits >= 2 || (hits >= 1 && ratio >= 0.5) {
							score += 1.5
						}
					}
				}
			}

			if score > bestScore {
				bestScore = score
				bestIdx = i
			}
		}
		return bestIdx, bestScore
	}

	bestIdx := -1
	bestScore := 0.0
	if startLine > 0 || endLine > 0 {
		s := max(0, startLine-1)
		e := len(trimmedFileLines) - 1
		if endLine > 0 && endLine-1 < e {
			e = endLine - 1
		}
		if s <= e {
			bestIdx, bestScore = scoreWindow(s, e)
		}
	}
	if bestScore < minClosestMatchScore {
		bestIdx, bestScore = scoreWindow(0, len(trimmedFileLines)-1)
	}
	if bestIdx < 0 || bestScore < minClosestMatchScore {
		return ""
	}

	span := min(max(len(targetLines), 4), 8)
	from := max(1, bestIdx+1-2)
	to := min(len(fileLines), min(from+maxClosestSnippetLines-1, bestIdx+1+span+1))
	snippet, hasTabs := renderNumberedSnippet(fileLines, from, to, maxClosestSnippetLines)
	if snippet == "" {
		return ""
	}
	legend := ""
	if hasTabs {
		legend = tabMarkerLegend
	}
	return fmt.Sprintf("Closest match near L%d (L%d-%d)%s:\n%s", bestIdx+1, from, to, legend, snippet)
}

func linesMatchNormalizedWS(fileSlice, targetLines []string) bool {
	if len(fileSlice) != len(targetLines) {
		return false
	}
	nonEmpty := false
	for i := range targetLines {
		nf := normalizeLineWS(fileSlice[i])
		nt := normalizeLineWS(targetLines[i])
		if nf != nt {
			return false
		}
		if nt != "" {
			nonEmpty = true
		}
	}
	return nonEmpty
}

func renderNumberedSnippet(fileLines []string, startLine, endLine, maxLines int) (string, bool) {
	if startLine < 1 || startLine > len(fileLines) || endLine < startLine {
		return "", false
	}
	limitEnd := min(endLine, startLine+maxLines-1)
	if limitEnd > len(fileLines) {
		limitEnd = len(fileLines)
	}
	hasTabs := false
	var lines []string
	for ln := startLine; ln <= limitEnd; ln++ {
		vis, tabs := formatVisibleTabs(fileLines[ln-1])
		if tabs {
			hasTabs = true
		}
		if len(vis) > 120 {
			vis = utf8cap.Truncate(vis, 117) + "..."
		}
		lines = append(lines, fmt.Sprintf("  L%d: %s", ln, vis))
	}
	if limitEnd < endLine {
		lines = append(lines, fmt.Sprintf("  ... (+%d more lines)", endLine-limitEnd))
	}
	return strings.Join(lines, "\n"), hasTabs
}

// BuildUnifiedDiff renders a compact +/-2 context unified diff for a PlannedFile.
func BuildUnifiedDiff(pf PlannedFile) string {
	oldNorm := strings.ReplaceAll(string(pf.OriginalContent), "\r\n", "\n")
	newNorm := strings.ReplaceAll(string(pf.NewContent), "\r\n", "\n")
	if !pf.Existed {
		newLines := splitLinesPreserve(newNorm)
		if len(newLines) == 0 {
			return fmt.Sprintf("--- /dev/null\n+++ b/%s\n@@ -0,0 +0,0 @@", pf.RelPath)
		}
		var b strings.Builder
		limit := min(len(newLines), maxDiffLinesNew)
		fmt.Fprintf(&b, "--- /dev/null\n+++ b/%s\n@@ -0,0 +1,%d @@", pf.RelPath, len(newLines))
		for i := 0; i < limit; i++ {
			b.WriteString("\n+")
			b.WriteString(newLines[i])
		}
		if len(newLines) > limit {
			fmt.Fprintf(&b, "\n... (+%d more lines)", len(newLines)-limit)
		}
		return b.String()
	}
	hunks := textdiff.Unified(oldNorm, newNorm, 1, 2)
	if strings.TrimSpace(hunks) == "" {
		return ""
	}
	return fmt.Sprintf("--- a/%s\n+++ b/%s\n%s", pf.RelPath, pf.RelPath, strings.TrimRight(hunks, "\n"))
}
