package filters

import (
	"agy-dart/internal/lazyre"
	"fmt"
	"strings"
	"unicode/utf8"

	"agy-dart/internal/security"
	"agy-dart/internal/utf8cap"
)

var (
	gradleCmdRE                 = lazyre.New(`(?i)^(?:\.[\\/])?(?:gradlew|gradle)(?:\.bat|\.cmd|\.exe)?(?:\s|$)`)
	gradleLeadStripRE           = lazyre.New(`(?i)^(?:\.[\\/])?(?:gradlew|gradle)(?:\.bat|\.cmd|\.exe)?(?:\s+|$)`)
	gradleNoisyTaskRE           = lazyre.New(`(?i)^\s*>\s*Task\s+\S+\s+(?:UP-TO-DATE|FROM-CACHE|NO-SOURCE|SKIPPED)\s*$`)
	gradleBareTaskRE            = lazyre.New(`^\s*>\s*Task\s+\S+\s*$`)
	gradleFailedTaskRE          = lazyre.New(`(?i)^\s*>\s*Task\s+\S+\s+FAILED\s*$`)
	gradleDownloadOrTransformRE = lazyre.New(`(?i)^\s*(?:Download(?:ing|ed)?\s+https?://|Progress\s*\(|>\s*Transform\s+)`)
	gradleProgressBarRE         = lazyre.New(`(?i)^\s*(?:<[=-]+>\s*\d+%\s+(?:INITIALIZING|CONFIGURING|EXECUTING|WAITING)\b|>\s*IDLE\s*$)`)
	gradleBoilerplateRE         = lazyre.New(`(?i)^\s*(?:>\s*Configure project\b|Starting a Gradle Daemon\b|Reusing configuration cache\.|Configuration cache entry (?:reused|stored)\.|Calculating task graph as no cached configuration is available\b)`)
	gradleTryHeaderRE           = lazyre.New(`^\s*\*\s*Try:\s*$`)
	gradleTryAdviceRE           = lazyre.New(`(?i)^\s*>\s*(?:Run with --(?:stacktrace|info|debug|scan)\b|Get more help at https?://help\.gradle\.org)`)
	gradleMilestoneRE           = lazyre.New(`(?i)^\s*(?:BUILD\s+(?:SUCCESSFUL|FAILED)\b|\d+\s+actionable\s+tasks?:|\d+\s+tests?\s+completed\b)`)
	gradleFailureSectionRE      = lazyre.New(`(?i)^\s*(?:FAILURE:\s+Build failed|\*\s*(?:What went wrong|Where|Exception is):)`)
	gradleKotlinDiagRE          = lazyre.New(`^\s*[ew]:\s+\S`)
	gradleInternalStackFrameRE  = lazyre.New(`^\s+at\s+(?:org\.gradle\.internal\.|org\.gradle\.execution\.|org\.gradle\.process\.|org\.gradle\.api\.internal\.|org\.codehaus\.groovy\.|groovy\.lang\.|java\.base/(?:jdk\.internal\.reflect\.|java\.lang\.reflect\.)|sun\.reflect\.)`)
)

var gradleReportTasks = map[string]bool{
	"dependencies":             true,
	"dependencyinsight":        true,
	"tasks":                    true,
	"projects":                 true,
	"properties":               true,
	"help":                     true,
	"components":               true,
	"model":                    true,
	"outgoingvariants":         true,
	"resolvableconfigurations": true,
}

func hasGradleSkipToken(cmd string) bool {
	for _, tok := range strings.Fields(cmd) {
		switch tok {
		case "-v", "-t", "--continuous", "--status", "--stop", "--scan", "init":
			return true
		}
	}
	return false
}

func isGradleDiagnosticLine(line string) bool {
	return gradleKotlinDiagRE.MatchString(line) || gradleFailedTaskRE.MatchString(line) || isCommandDiagnostic(line)
}

func isGradleReportTask(taskArgs string) bool {
	for _, tok := range strings.Fields(taskArgs) {
		seg := tok
		if idx := strings.LastIndexByte(tok, ':'); idx >= 0 {
			seg = tok[idx+1:]
		}
		if gradleReportTasks[strings.ToLower(seg)] {
			return true
		}
	}
	return false
}

// StripGradleCommandPrefix removes a leading gradle/gradlew executable token.
func StripGradleCommandPrefix(cmd string) string {
	return gradleLeadStripRE.ReplaceAllString(cmd, "")
}

func extractGradleTaskArgs(command string) string {
	trimmed := strings.TrimSpace(command)
	if trimmed == "" {
		return ""
	}
	inner := trimmed
	if _, unwrappedInner, _, ok := security.UnwrapSafeCompoundCommand(trimmed); ok && unwrappedInner != "" {
		inner = unwrappedInner
	}
	return StripGradleCommandPrefix(inner)
}

func stripGradleNoiseLines(text string) (rawLineCount int, lines []string) {
	rawLines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	stage1 := make([]string, 0, len(rawLines))
	for _, raw := range rawLines {
		line := strings.TrimRight(raw, " \t\r")
		if strings.TrimSpace(line) == "" {
			if len(stage1) > 0 && stage1[len(stage1)-1] != "" {
				stage1 = append(stage1, "")
			}
			continue
		}
		rawLineCount++
		if gradleNoisyTaskRE.MatchString(line) {
			continue
		}
		if gradleProgressBarRE.MatchString(line) {
			continue
		}
		if (gradleDownloadOrTransformRE.MatchString(line) || gradleBoilerplateRE.MatchString(line)) && !isGradleDiagnosticLine(line) {
			continue
		}
		stage1 = append(stage1, line)
	}

	// Drop bare `> Task :mod:name` headers that produced no output before the next task or build summary.
	stage2 := make([]string, 0, len(stage1))
	for i, line := range stage1 {
		if gradleBareTaskRE.MatchString(line) {
			nextNonEmpty := ""
			for j := i + 1; j < len(stage1); j++ {
				if strings.TrimSpace(stage1[j]) != "" {
					nextNonEmpty = stage1[j]
					break
				}
			}
			if nextNonEmpty == "" ||
				gradleBareTaskRE.MatchString(nextNonEmpty) ||
				gradleFailedTaskRE.MatchString(nextNonEmpty) ||
				gradleMilestoneRE.MatchString(nextNonEmpty) ||
				gradleFailureSectionRE.MatchString(nextNonEmpty) {
				continue
			}
		}
		if strings.TrimSpace(line) == "" && (len(stage2) == 0 || stage2[len(stage2)-1] == "") {
			continue
		}
		stage2 = append(stage2, line)
	}
	for len(stage2) > 0 && strings.TrimSpace(stage2[len(stage2)-1]) == "" {
		stage2 = stage2[:len(stage2)-1]
	}
	return rawLineCount, stage2
}

func compactGradleFailureOverflow(lines []string) []string {
	// 1. Strip boilerplate `* Try:` advice block to free budget for real errors & stack traces.
	noTry := make([]string, 0, len(lines))
	inTryBlock := false
	for _, line := range lines {
		if gradleTryHeaderRE.MatchString(line) {
			inTryBlock = true
			continue
		}
		if inTryBlock {
			if strings.TrimSpace(line) == "" || gradleTryAdviceRE.MatchString(line) {
				continue
			}
			inTryBlock = false
		}
		noTry = append(noTry, line)
	}

	// 2. Fold long runs (>= 4) of internal Gradle/JDK/Groovy reflection frames while keeping user frames & Caused by.
	folded := make([]string, 0, len(noTry))
	for i := 0; i < len(noTry); {
		if gradleInternalStackFrameRE.MatchString(noTry[i]) {
			j := i
			for j < len(noTry) && gradleInternalStackFrameRE.MatchString(noTry[j]) {
				j++
			}
			runLen := j - i
			if runLen >= 4 {
				folded = append(folded, noTry[i], fmt.Sprintf("    ... [%d internal gradle/jdk frames omitted]", runLen-1))
			} else {
				folded = append(folded, noTry[i:j]...)
			}
			i = j
			continue
		}
		folded = append(folded, noTry[i])
		i++
	}
	return folded
}

// CompactPassingGradleOutput strips Gradle noise lines and compacts passing
// output within maxBytes (UTF-8) and maxChars (runes), preserving report tasks
// (`dependencies`, `tasks`, etc.) via head/tail preservation.
func CompactPassingGradleOutput(text string, maxBytes, maxChars int, command string) string {
	if maxBytes <= 0 {
		maxBytes = MaxFilteredOutputBytes
	}
	if maxChars <= 0 {
		maxChars = maxBytes
	}
	fits := func(v string) bool {
		return utf8.RuneCountInString(v) <= maxChars && len(v) <= maxBytes
	}
	rawLineCount, lines := stripGradleNoiseLines(text)
	cleaned := strings.TrimSpace(strings.Join(lines, "\n"))
	if cleaned != "" && fits(cleaned) {
		return cleaned
	}
	taskArgs := extractGradleTaskArgs(command)
	if taskArgs != "" && isGradleReportTask(taskArgs) {
		src := cleaned
		if src == "" {
			src = text
		}
		return fitBuildOutputEndsWithChars(src, maxBytes, maxChars)
	}
	var nonEmpty []string
	for _, l := range lines {
		if strings.TrimSpace(l) != "" {
			nonEmpty = append(nonEmpty, l)
		}
	}
	if len(nonEmpty) == 0 {
		return fitBuildOutputEndsWithChars(text, maxBytes, maxChars)
	}

	last := len(nonEmpty) - 1
	diagFlags := make([]bool, len(nonEmpty))
	for i, l := range nonEmpty {
		diagFlags[i] = isGradleDiagnosticLine(l)
	}
	keepIdx := map[int]bool{last: true}
	for i, l := range nonEmpty {
		if diagFlags[i] || gradleMilestoneRE.MatchString(l) {
			keepIdx[i] = true
			if diagFlags[i] {
				if i+1 < len(nonEmpty) && !gradleBareTaskRE.MatchString(nonEmpty[i+1]) {
					keepIdx[i+1] = true
				}
				for prev := i - 1; prev >= 0; prev-- {
					if gradleBareTaskRE.MatchString(nonEmpty[prev]) {
						keepIdx[prev] = true
						break
					}
					if gradleMilestoneRE.MatchString(nonEmpty[prev]) {
						break
					}
				}
			}
		}
	}

	highlights := make([]string, 0, len(keepIdx))
	for i, l := range nonEmpty {
		if keepIdx[i] {
			highlights = append(highlights, l)
		}
	}
	header := fmt.Sprintf("OK (exit 0) — %d raw lines compacted:\n", rawLineCount)
	joined := strings.Join(highlights, "\n")
	summary := header + joined
	if len(highlights) > 0 && fits(summary) {
		return summary
	}
	src := joined
	if len(highlights) == 0 {
		src = cleaned
		if src == "" {
			src = text
		}
	}
	return fitBuildOutputEndsWithChars(src, maxBytes, maxChars)
}

func filterGradle(combined string, exitCode int, opts *FilterOptions) string {
	maxBytes := MaxFilteredOutputBytes
	cmd := ""
	if opts != nil {
		if opts.MaxBytes > 0 {
			maxBytes = opts.MaxBytes
		}
		cmd = opts.Command
	}
	if exitCode == 0 {
		return CompactPassingGradleOutput(combined, maxBytes, maxBytes, cmd)
	}
	_, lines := stripGradleNoiseLines(combined)
	deduped := make([]string, 0, len(lines))
	for _, line := range lines {
		if strings.TrimSpace(line) != "" && len(deduped) > 0 && deduped[len(deduped)-1] == line {
			continue
		}
		deduped = append(deduped, line)
	}
	candidate := strings.TrimSpace(strings.Join(deduped, "\n"))
	if candidate == "" {
		return combined
	}
	if len(candidate) <= maxBytes {
		return candidate
	}
	compacted := strings.TrimSpace(strings.Join(compactGradleFailureOverflow(deduped), "\n"))
	if compacted != "" {
		if len(compacted) > maxBytes {
			return fitBuildOutputEndsWithChars(compacted, maxBytes, maxBytes)
		}
		return compacted
	}
	return fitBuildOutputEndsWithChars(candidate, maxBytes, maxBytes)
}

func truncateRunesHead(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	count := 0
	for idx := range s {
		if count == maxRunes {
			return s[:idx]
		}
		count++
	}
	return s
}

func truncateRunesTail(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	total := utf8.RuneCountInString(s)
	if total <= maxRunes {
		return s
	}
	skip := total - maxRunes
	count := 0
	for idx := range s {
		if count == skip {
			return s[idx:]
		}
		count++
	}
	return ""
}

func fitBuildOutputEndsWithChars(text string, maxBytes, maxChars int) string {
	if maxBytes <= 0 {
		return ""
	}
	if maxChars <= 0 {
		maxChars = maxBytes
	}
	if len(text) <= maxBytes && utf8.RuneCountInString(text) <= maxChars {
		return text
	}
	marker := "\n... [middle build output omitted] ...\n"
	limit := maxBytes
	if maxChars < limit {
		limit = maxChars
	}
	if limit < 240 {
		marker = "..."
	}
	markerRunes := utf8.RuneCountInString(marker)
	if maxBytes < len(marker)+2 || maxChars < markerRunes+2 {
		return truncateRunesHead(utf8cap.Truncate(text, maxBytes), maxChars)
	}
	availBytes := maxBytes - len(marker)
	availRunes := maxChars - markerRunes
	head := strings.TrimRight(truncateRunesHead(utf8cap.Truncate(text, availBytes/2), availRunes/2), " \t\r\n")
	tail := strings.TrimLeft(truncateRunesTail(truncateTailUTF8(text, availBytes-availBytes/2), availRunes-availRunes/2), " \t\r\n")
	return head + marker + tail
}
