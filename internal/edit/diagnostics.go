package edit

import (
	"fmt"
	"strconv"
	"strings"

	"agy-dart/internal/textdiff"
	"agy-dart/internal/utf8cap"
)

const (
	maxAutoShiftLines = 50
	maxDiffLinesNew   = 40
	tabMarkerLegend   = " (→ = \\t tab; use real \\t in target, not →)"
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
		} else if len(matches) == 1 {
			gIdx := matches[0]
			mLine := offsetToLine(lineStarts, gIdx)
			if replaceAll {
				notes = append(notes, fmt.Sprintf("Exact match found outside range at L%d (auto-shift disabled for replaceAll: true) — adjust startLine/endLine or omit them.", mLine))
			} else if len(normTarget) > 1 && gIdx+1 <= len(norm)-len(normTarget) && strings.Index(norm[gIdx+1:], normTarget) >= 0 {
				notes = append(notes, fmt.Sprintf("Match found outside range at L%d, but auto-shift skipped due to overlapping match — adjust startLine/endLine or provide more context.", mLine))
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
