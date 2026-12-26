package filters

import (
	"agy-dart/internal/lazyre"
	"agy-dart/internal/utf8cap"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

var (
	gitDiffExplicitCtxRE = lazyre.New(`(?:^|\s)(?:-U\s*\d+|--unified(?:=\d+)?|-W|--function-context|--word-diff(?:=\S+)?)(?:\s|$)`)
	gitDiffWordDiffRE    = lazyre.New(`(?:^|\s)--word-diff(?:=\S+)?(?:\s|$)`)
	gitDiffMetaLineRE    = lazyre.New(`(?i)^(?:warning|error|fatal):`)
)

func FilterGitDiff(combined string, exitCode int, opts *FilterOptions) string {
	if exitCode != 0 {
		return combined
	}
	cmdStr := ""
	maxBytes := MaxFilteredOutputBytes
	sourceID := ""
	if opts != nil {
		cmdStr = opts.Command
		if opts.MaxBytes > 0 {
			maxBytes = opts.MaxBytes
		}
		sourceID = opts.SourceID
	}
	hasExplicitCtx := gitDiffExplicitCtxRE.MatchString(cmdStr)
	isWordDiff := gitDiffWordDiffRE.MatchString(cmdStr)

	type diffFile struct {
		name           string
		added, removed int
	}
	type diffEntry struct {
		text string
		kind string
	}

	lines := strings.Split(strings.ReplaceAll(combined, "\r\n", "\n"), "\n")
	var files []diffFile
	var cur *diffFile
	var entries []diffEntry
	inHunk := false

	for _, line := range lines {
		if (!isWordDiff || !inHunk) && gitDiffMetaLineRE.MatchString(line) {
			entries = append(entries, diffEntry{text: line, kind: "meta"})
			continue
		}
		if strings.HasPrefix(line, "diff --git ") {
			inHunk = false
			name := parseGitDiffPath(line)
			if name == "" {
				name = line[11:]
			}
			files = append(files, diffFile{name: name})
			cur = &files[len(files)-1]
			entries = append(entries, diffEntry{text: "=== " + name, kind: "file"})
			continue
		}
		if !inHunk && (strings.HasPrefix(line, "index ") || strings.HasPrefix(line, "--- ") || strings.HasPrefix(line, "+++ ")) {
			continue
		}
		if strings.HasPrefix(line, "@@ ") {
			inHunk = true
			entries = append(entries, diffEntry{text: line, kind: "hunk"})
			continue
		}
		if !inHunk {
			for _, p := range []string{"new file mode ", "deleted file mode ", "old mode ", "new mode ", "Binary files ", "rename from ", "rename to ", "copy from ", "copy to "} {
				if strings.HasPrefix(line, p) {
					entries = append(entries, diffEntry{text: line, kind: "meta"})
					break
				}
			}
			continue
		}
		if strings.Contains(line, "{+") || strings.Contains(line, "[-") {
			if cur != nil {
				if strings.Contains(line, "{+") {
					cur.added++
				}
				if strings.Contains(line, "[-") {
					cur.removed++
				}
			}
			entries = append(entries, diffEntry{text: line, kind: "change"})
			continue
		}
		if !isWordDiff {
			if strings.HasPrefix(line, "+") {
				if cur != nil {
					cur.added++
				}
				entries = append(entries, diffEntry{text: line, kind: "change"})
				continue
			}
			if strings.HasPrefix(line, "-") {
				if cur != nil {
					cur.removed++
				}
				entries = append(entries, diffEntry{text: line, kind: "change"})
				continue
			}
		}
		if strings.HasPrefix(line, " ") || line == "" || strings.HasPrefix(line, `\ No newline`) || isWordDiff {
			entries = append(entries, diffEntry{text: line, kind: "context"})
		}
	}

	if len(files) == 0 {
		return combined
	}

	var header []string
	header = append(header, fmt.Sprintf("Files changed: %d", len(files)))
	limit := len(files)
	if limit > 40 {
		limit = 40
	}
	for i := 0; i < limit; i++ {
		header = append(header, fmt.Sprintf("  %s (+%d / -%d)", files[i].name, files[i].added, files[i].removed))
	}
	if len(files) > 40 {
		header = append(header, fmt.Sprintf("  ... (+%d more files)", len(files)-40))
	}
	header = append(header, "")
	summaryHeader := strings.Join(header, "\n")

	hunkBudget := maxBytes - len(summaryHeader) - 180
	if hunkBudget < 800 {
		hunkBudget = 800
	}
	ctxHint := "ctx_search"
	if sourceID != "" {
		ctxHint = fmt.Sprintf(`ctx_search(sourceId:"%s")`, sourceID)
	}
	omitted := fmt.Sprintf("\n... [middle diff lines omitted; narrow with 'git diff -- <file>' or %s] ...\n", ctxHint)

	allLines := make([]string, len(entries))
	for i, e := range entries {
		allLines[i] = e.text
	}
	allText := strings.Join(allLines, "\n")
	if len(allText) <= hunkBudget {
		return summaryHeader + allText
	}
	if hasExplicitCtx {
		if opts != nil {
			opts.Notes = append(opts.Notes, "context-preserved, capped")
		}
		return summaryHeader + TruncateHeadTailUTF8(allText, hunkBudget, omitted)
	}

	keepCtx := make([]bool, len(entries))
	for i, e := range entries {
		if e.kind != "context" {
			keepCtx[i] = true
		}
		if e.kind == "change" {
			if i > 0 && entries[i-1].kind == "context" {
				keepCtx[i-1] = true
			}
			if i+1 < len(entries) && entries[i+1].kind == "context" {
				keepCtx[i+1] = true
			}
		}
	}
	var ctx1Lines []string
	dropped := 0
	for i, e := range entries {
		if keepCtx[i] {
			ctx1Lines = append(ctx1Lines, e.text)
		} else {
			dropped++
		}
	}
	ctx1Text := strings.Join(ctx1Lines, "\n")
	if len(ctx1Text) <= hunkBudget {
		if dropped > 0 && opts != nil {
			opts.Notes = append(opts.Notes, "context trimmed to 1 line")
		}
		return summaryHeader + ctx1Text
	}

	var compactLines []string
	for _, e := range entries {
		if e.kind != "context" {
			compactLines = append(compactLines, e.text)
		}
	}
	if opts != nil {
		opts.Notes = append(opts.Notes, "context compacted")
	}
	return summaryHeader + TruncateHeadTailUTF8(strings.Join(compactLines, "\n"), hunkBudget, omitted)
}

func parseGitDiffPath(line string) string {
	if len(line) <= 11 {
		return ""
	}
	rest := strings.TrimSpace(line[11:])
	if idx := strings.LastIndex(rest, " b/"); idx >= 0 {
		return strings.TrimSpace(rest[idx+3:])
	}
	if idx := strings.LastIndex(rest, ` "b/`); idx >= 0 {
		return strings.Trim(strings.TrimSpace(rest[idx+2:]), `"`)
	}
	return strings.TrimPrefix(rest, "a/")
}

var gitCommitHeaderRE = lazyre.New(`(?i)^commit\s+([0-9a-f]{7,40})`)

func filterGitLog(combined string, exitCode int, opts *FilterOptions) string {
	if exitCode != 0 || len(combined) <= opts.MaxBytes {
		return combined
	}
	var commits []string
	commitIdx := -1
	var curHash, curAuthor, curDate, curMsg string
	sawHeader := false
	flush := func() {
		if curHash == "" {
			return
		}
		sha := curHash
		if len(sha) > 8 {
			sha = sha[:8]
		}
		var b strings.Builder
		b.WriteString(sha)
		if curDate != "" {
			b.WriteString(" [" + curDate + "]")
		}
		if curAuthor != "" {
			b.WriteString(" <" + curAuthor + ">")
		}
		if curMsg != "" {
			b.WriteString(" " + curMsg)
		}
		commits[commitIdx] = strings.TrimSpace(b.String())
		curHash, curAuthor, curDate, curMsg = "", "", "", ""
	}
	for _, raw := range strings.Split(combined, "\n") {
		line := strings.TrimRight(raw, " \t\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		if m := gitCommitHeaderRE.FindStringSubmatch(line); m != nil {
			sawHeader = true
			flush()
			curHash = m[1]
			commitIdx = len(commits)
			commits = append(commits, "")
			continue
		}
		if sawHeader {
			if strings.HasPrefix(line, "Author:") {
				a := strings.TrimSpace(line[7:])
				if lt := strings.IndexByte(a, '<'); lt >= 0 {
					a = strings.TrimSpace(a[:lt])
				}
				if len(a) > 24 {
					a = a[:24]
				}
				curAuthor = a
			} else if strings.HasPrefix(line, "Date:") {
				d := strings.TrimSpace(line[5:])
				if len(d) > 16 {
					d = d[:16]
				}
				curDate = d
			} else if curMsg == "" {
				m := strings.TrimSpace(line)
				if len(m) > 100 {
					m = m[:100]
				}
				curMsg = m
			}
		}
	}
	flush()
	if !sawHeader {
		return combined
	}
	return strings.Join(commits, "\n")
}

var (
	passReporterRE  = lazyre.New(`^\s*(?:TAP version \d+$|# Subtest: |ok \d+(?:\s+-\s|$)|[✔✓]\s+.*\([\d.]+\s*(?:ms|s)\)\s*$|--- PASS: |PASS\s+\S+\.(?:[cm]?[jt]sx?|py)\b|test \S+ \.\.\. ok$|---$|\.\.\.$|\d+\.\.\d+$)`)
	tapTestMetaRE   = lazyre.New(`^\s+(?:duration_ms:\s+[\d.]+|type:\s+['"]?(?:test|suite)['"]?)\s*$`)
	testTotalLineRE = lazyre.New(`(?i)^\s*(?:[#ℹ]\s*)?(?:(?:tests?|suites?|pass|fail|cancelled|skipped|todo|duration_ms)\s+\d|(?:Tests|Test Suites|test result):|\d+ passed\b|Ran \d+ tests?\b)`)
	passNoiseRE     = lazyre.New(`(?i)^\s*(?:✔|✓|ok\s+\d+|PASS\s+|test\s+\S+\s+\.\.\.\s+ok\s*$|---\s+PASS:|passed\b.*\[100%\]|\.\s*$)`)
	warnWordRE      = lazyre.New(`(?i)\bwarn(?:ing)?\b`)
)

func splitAlternatingDigits(s string) []string {
	var parts []string
	i := 0
	n := len(s)
	for i < n {
		start := i
		for i < n && (s[i] < '0' || s[i] > '9') {
			i++
		}
		parts = append(parts, s[start:i])
		if i < n {
			dStart := i
			for i < n && s[i] >= '0' && s[i] <= '9' {
				i++
			}
			parts = append(parts, s[dStart:i])
		}
	}
	if len(parts)%2 == 0 {
		parts = append(parts, "")
	}
	return parts
}

func repeatedRunEnd(lines []string, start int) int {
	first := lines[start]
	end := start + 1
	if end >= len(lines) {
		return end
	}
	second := lines[end]
	if first == second {
		for end < len(lines) && lines[end] == first {
			end++
		}
		return end
	}
	left := splitAlternatingDigits(first)
	right := splitAlternatingDigits(second)
	if len(left) != len(right) {
		return end
	}
	counter := -1
	for i := range left {
		if left[i] != right[i] {
			counter = i
			break
		}
	}
	if counter < 0 || counter%2 == 0 {
		return end
	}
	initial, err := strconv.ParseInt(left[counter], 10, 64)
	if err != nil {
		return end
	}
	prefix := strings.Join(left[:counter], "")
	suffix := strings.Join(left[counter+1:], "")
	width := len(left[counter])
	for end < len(lines) {
		val := fmt.Sprintf("%0*d", width, initial+int64(end-start))
		if lines[end] != prefix+val+suffix {
			break
		}
		end++
	}
	return end
}

func truncateHeadTailUTF8Chars(text string, maxBytes, maxChars int, marker string) string {
	if text == "" || maxBytes <= 0 || maxChars <= 0 {
		return ""
	}
	if len(text) <= maxBytes && utf8.RuneCountInString(text) <= maxChars {
		return text
	}
	if marker == "" {
		marker = "\n... [middle output omitted] ...\n"
	}
	markerRunes := utf8.RuneCountInString(marker)
	availBytes := maxBytes - len(marker)
	availRunes := maxChars - markerRunes
	if availBytes < 200 || availRunes < 200 {
		return truncateRunesTail(truncateTailUTF8(text, maxBytes), maxChars)
	}
	headBytes := (availBytes * 35) / 100
	tailBytes := availBytes - headBytes
	headRunes := (availRunes * 35) / 100
	tailRunes := availRunes - headRunes
	head := strings.TrimRight(truncateRunesHead(utf8cap.Truncate(text, headBytes), headRunes), " \t\r\n")
	tail := strings.TrimLeft(truncateRunesTail(truncateTailUTF8(text, tailBytes), tailRunes), " \t\r\n")
	return head + marker + tail
}

// CompactPassingTestOutput compacts passing test output while protecting TAP
// directives (`# SKIP`/`# TODO`), warnings, test totals, and folding runs of
// >= 4 repeated non-directive lines.
func CompactPassingTestOutput(text string, maxBytes, maxChars int) string {
	if maxBytes <= 0 {
		maxBytes = MaxFilteredOutputBytes
	}
	if maxChars <= 0 {
		maxChars = maxBytes
	}
	fits := func(v string) bool {
		return utf8.RuneCountInString(v) <= maxChars && len(v) <= maxBytes
	}
	if fits(text) {
		return text
	}
	lines := nonEmptyLines(text)
	header := fmt.Sprintf("PASS (exit 0) — %d raw lines compacted:\n", len(lines))
	if !fits(header) {
		return utf8cap.Truncate(truncateRunesHead(header, maxChars), maxBytes)
	}

	var withoutReporter []string
	for _, l := range lines {
		if !(passReporterRE.MatchString(l) || tapTestMetaRE.MatchString(l)) ||
			IsTapDirectiveResultLine(l) || warnWordRE.MatchString(l) || IsFailureAnchorLine(l, false) {
			withoutReporter = append(withoutReporter, l)
		}
	}
	diagnostics := withoutReporter
	if len(diagnostics) == 0 {
		diagnostics = lines
	}
	body := strings.Join(diagnostics, "\n")
	if fits(header + body) {
		return header + body
	}

	var kept []string
	for start := 0; start < len(diagnostics); {
		end := start + 1
		if !IsTapDirectiveResultLine(diagnostics[start]) {
			end = repeatedRunEnd(diagnostics, start)
		}
		if end-start >= 4 {
			kept = append(kept, diagnostics[start], fmt.Sprintf("... [%d repeated lines omitted] ...", end-start-2), diagnostics[end-1])
		} else {
			kept = append(kept, diagnostics[start:end]...)
		}
		start = end
	}
	body = strings.Join(kept, "\n")
	if fits(header + body) {
		return header + body
	}

	var summaries, other []string
	for _, l := range kept {
		if testTotalLineRE.MatchString(l) || IsTapDirectiveResultLine(l) || warnWordRE.MatchString(l) || IsFailureAnchorLine(l, false) {
			summaries = append(summaries, l)
		} else {
			other = append(other, l)
		}
	}
	const marker = "\n... [middle output omitted] ...\n"
	availBytes := maxBytes - len(header)
	availChars := maxChars - utf8.RuneCountInString(header)
	otherText := strings.Join(other, "\n")
	sepCost := 0
	if len(other) > 0 {
		sepCost = 1
	}
	sumBytes := availBytes - len(otherText) - sepCost
	if half := availBytes / 2; half > sumBytes {
		sumBytes = half
	}
	sumChars := availChars - utf8.RuneCountInString(otherText) - sepCost
	if half := availChars / 2; half > sumChars {
		sumChars = half
	}
	summary := truncateHeadTailUTF8Chars(strings.Join(summaries, "\n"), sumBytes, sumChars, marker)
	tail := summary
	if summary != "" && len(other) > 0 {
		tail = "\n" + summary
	}
	body = truncateHeadTailUTF8Chars(otherText, availBytes-len(tail), availChars-utf8.RuneCountInString(tail), marker)
	return header + body + tail
}

func filterTestRunner(combined string, exitCode int, opts *FilterOptions) string {
	if exitCode == 0 {
		maxBytes := MaxFilteredOutputBytes
		if opts != nil && opts.MaxBytes > 0 {
			maxBytes = opts.MaxBytes
		}
		return CompactPassingTestOutput(combined, maxBytes, maxBytes)
	}

	var kept []string
	emptyRun := 0
	started := false
	for _, raw := range strings.Split(combined, "\n") {
		line := strings.TrimRight(raw, " \t\r")
		if strings.TrimSpace(line) == "" {
			if started && emptyRun == 0 {
				emptyRun = 1
				kept = append(kept, "")
			}
			continue
		}
		if passNoiseRE.MatchString(line) && !IsTapDirectiveResultLine(line) {
			continue
		}
		started = true
		emptyRun = 0
		kept = append(kept, line)
	}
	for len(kept) > 0 && kept[len(kept)-1] == "" {
		kept = kept[:len(kept)-1]
	}
	if len(kept) == 0 {
		return combined
	}
	kept[0] = strings.TrimLeft(kept[0], " \t")
	return strings.Join(kept, "\n")
}

var (
	buildMilestoneRE = lazyre.New(`(?i)built in|compiled|finished|done in|succeeded|bundle|dist/`)
	diagnosticWordRE = lazyre.New(`(?i)\b(?:warn(?:ing)?s?|deprecated|fallback|falling back|vulnerabilit(?:y|ies)|CrashLoopBackOff|OOMKilled|ImagePullBackOff|Unhealthy)\b`)
	buildProgressRE  = lazyre.New(`(?i)^\s*(?:Compiling\s+|Downloading\s+|Updating\s+|Checking\s+|Fetching\s+|transforming\s*\(|rendering chunks|computing gzip)`)
)

func isCommandDiagnostic(line string) bool {
	return diagnosticWordRE.MatchString(line) || IsFailureAnchorLine(line, true)
}

func fitBuildOutputEnds(text string, maxBytes int) string {
	if maxBytes <= 0 || len(text) <= maxBytes {
		return text
	}
	marker := "\n... [middle build output omitted] ...\n"
	if maxBytes < 240 {
		marker = "..."
	}
	if maxBytes < len(marker)+2 {
		return utf8cap.Truncate(text, maxBytes)
	}
	avail := maxBytes - len(marker)
	head := strings.TrimRight(utf8cap.Truncate(text, avail/2), " \t\r\n")
	tail := strings.TrimLeft(truncateTailUTF8(text, avail-avail/2), " \t\r\n")
	return head + marker + tail
}

func CompactPassingBuildOutput(text string, maxBytes, maxChars int) string {
	if maxBytes <= 0 {
		maxBytes = MaxFilteredOutputBytes
	}
	if maxChars <= 0 {
		maxChars = maxBytes
	}
	if len(text) <= maxBytes && utf8.RuneCountInString(text) <= maxChars {
		return text
	}
	lines := nonEmptyLines(text)
	if len(lines) == 0 {
		return text
	}
	lastIdx := len(lines) - 1
	var highlights []string
	for i, l := range lines {
		diagHit := isCommandDiagnostic(l) || (i > 0 && isCommandDiagnostic(lines[i-1]))
		if diagHit || buildMilestoneRE.MatchString(l) || i == lastIdx {
			highlights = append(highlights, l)
		}
	}
	header := fmt.Sprintf("OK (exit 0) — %d raw lines compacted:\n", len(lines))
	joined := strings.Join(highlights, "\n")
	if len(highlights) > 1 && len(header)+len(joined) <= maxBytes && utf8.RuneCountInString(header)+utf8.RuneCountInString(joined) <= maxChars {
		return header + joined
	}
	return fitBuildOutputEndsWithChars(joined, maxBytes, maxChars)
}

func filterBuildLint(combined string, exitCode int, opts *FilterOptions) string {
	if exitCode == 0 {
		maxBytes := MaxFilteredOutputBytes
		if opts != nil && opts.MaxBytes > 0 {
			maxBytes = opts.MaxBytes
		}
		return CompactPassingBuildOutput(combined, maxBytes, maxBytes)
	}

	var kept []string
	for _, raw := range strings.Split(combined, "\n") {
		l := strings.TrimRight(raw, " \t\r")
		if strings.TrimSpace(l) == "" {
			continue
		}
		if buildProgressRE.MatchString(l) && !isCommandDiagnostic(l) {
			continue
		}
		if len(kept) > 0 && kept[len(kept)-1] == l {
			continue
		}
		kept = append(kept, l)
	}
	return strings.Join(kept, "\n")
}

func selectCommandEvidence(text string, exitCode int, maxBytes int, summaryRE *lazyre.Regexp) string {
	if exitCode != 0 || len(text) <= maxBytes {
		return text
	}
	lines := nonEmptyLines(text)
	if len(lines) <= 2 {
		return text
	}
	diags := make([]bool, len(lines))
	for i, l := range lines {
		diags[i] = isCommandDiagnostic(l)
	}
	var highlights []string
	for i, l := range lines {
		essential := i == 0 || i == len(lines)-1 || diags[i] || (i > 0 && diags[i-1])
		if essential || summaryRE.MatchString(l) {
			highlights = append(highlights, l)
		}
	}
	joined := strings.Join(highlights, "\n")
	if joined == lines[0]+"\n"+lines[len(lines)-1] {
		return text
	}
	return joined
}

var (
	fundingNoiseRE = lazyre.New(`(?i)^\s*\d+ packages? (?:are|is) looking for funding\s*$`)
	pkgSummaryRE   = lazyre.New(`(?i)added|removed|changed|audited|up to date|done in|installed|successfully|resolved|packages`)
	dockerSummary  = lazyre.New(`(?i)^#\d+\s+\[|naming to|exporting to image|FINISHED|Successfully built|Successfully tagged`)
	ghImportantRE  = lazyre.New(`(?i)(?:^(?:title|state|author|labels|assignees|reviewers|projects|milestone|number|url|branch|head|base|status|conclusion|workflow|job|step|checks?):|\b(?:FAIL|FAILED|ERROR|WARN|WARNING|CANCELLED|TIMED_OUT|SKIPPED|PENDING|PASS|PASSED|SUCCESS)\b|[✓✔✘×✗])`)
	kubeProbeRE    = lazyre.New(`(?i)(?:kube-probe|GET\s+\/(?:healthz|livez|readyz|metrics)\b).*\s200\b`)
	kubeSummaryRE  = lazyre.New(`(?i)kube-probe|ErrImagePull|Evicted|BackOff|Pending|Terminating|Events:|Conditions:|Status:|State:|Restart Count:`)
	tfRefreshRE    = lazyre.New(`(?i)^\s*\S+:\s+(?:Refreshing state|Reading\.\.\.|Read complete after|Still reading|Still creating|Still modifying|Still destroying)\b`)
	tfKeepRE       = lazyre.New(`(?i)(?:^\s*#\s+\S+\s+(?:will be|must be|has changed|is tainted)|^\s*[+\-~!]\s+(?:resource|module|data)|^Plan:|^Apply complete!|^Destroy complete!|^No changes\.|^Success!|^Outputs:|^(?:│\s*)?(?:Error|Warning):|^[╷╵])`)
	pwPassLineRE   = lazyre.New(`(?i)^\s*(?:✓|✔|ok\s+\d+)\s+\d+\s+\[[^\]]+\]`)
)

func filterPkgInstall(combined string, exitCode int, opts *FilterOptions) string {
	var clean []string
	for _, l := range strings.Split(combined, "\n") {
		if !fundingNoiseRE.MatchString(l) {
			clean = append(clean, l)
		}
	}
	return selectCommandEvidence(strings.Join(clean, "\n"), exitCode, opts.MaxBytes, pkgSummaryRE)
}

func filterDockerBuild(combined string, exitCode int, opts *FilterOptions) string {
	return selectCommandEvidence(combined, exitCode, opts.MaxBytes, dockerSummary)
}

func filterGhCli(combined string, exitCode int, opts *FilterOptions) string {
	if exitCode != 0 {
		return combined
	}
	if strings.HasPrefix(strings.TrimSpace(combined), "diff --git ") {
		return FilterGitDiff(combined, exitCode, opts)
	}
	return selectCommandEvidence(combined, exitCode, opts.MaxBytes, ghImportantRE)
}

func filterKubectl(combined string, exitCode int, opts *FilterOptions) string {
	if len(combined) <= opts.MaxBytes {
		return combined
	}
	lines := nonEmptyLines(combined)
	var deduped []string
	repeat := 0
	for _, l := range lines {
		if len(deduped) > 0 && deduped[len(deduped)-1] == l {
			repeat++
			continue
		}
		if repeat > 0 {
			deduped = append(deduped, fmt.Sprintf("  ... [repeated %dx]", repeat))
			repeat = 0
		}
		deduped = append(deduped, l)
	}
	if repeat > 0 {
		deduped = append(deduped, fmt.Sprintf("  ... [repeated %dx]", repeat))
	}
	if exitCode != 0 {
		return strings.Join(deduped, "\n")
	}
	var cleaned []string
	for _, l := range deduped {
		if !kubeProbeRE.MatchString(l) || isCommandDiagnostic(l) {
			cleaned = append(cleaned, l)
		}
	}
	return selectCommandEvidence(strings.Join(cleaned, "\n"), 0, opts.MaxBytes, kubeSummaryRE)
}

func filterTerraform(combined string, exitCode int, opts *FilterOptions) string {
	var kept []string
	for _, raw := range strings.Split(combined, "\n") {
		l := strings.TrimRight(raw, " \t\r")
		if !tfRefreshRE.MatchString(l) || isCommandDiagnostic(l) {
			kept = append(kept, l)
		}
	}
	return selectCommandEvidence(strings.Join(kept, "\n"), exitCode, opts.MaxBytes, tfKeepRE)
}

func filterPlaywright(combined string, exitCode int, opts *FilterOptions) string {
	var kept []string
	for _, raw := range strings.Split(combined, "\n") {
		l := strings.TrimRight(raw, " \t\r")
		if !pwPassLineRE.MatchString(l) || IsTapDirectiveResultLine(l) {
			kept = append(kept, l)
		}
	}
	collapsed := strings.TrimSpace(strings.Join(kept, "\n"))
	if collapsed == "" {
		collapsed = combined
	}
	if exitCode == 0 {
		return filterTestRunner(collapsed, 0, opts)
	}
	return collapsed
}

func nonEmptyLines(s string) []string {
	var out []string
	for _, raw := range strings.Split(s, "\n") {
		t := strings.TrimRight(raw, " \t\r")
		if strings.TrimSpace(t) != "" {
			out = append(out, t)
		}
	}
	return out
}
