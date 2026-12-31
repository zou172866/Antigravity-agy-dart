package fasttools

import (
	"agy-dart/internal/lazyre"
	"sort"
	"strings"
	"unicode/utf8"

	"agy-dart/internal/filters"
	"agy-dart/internal/security"
	"agy-dart/internal/utf8cap"
)

var (
	genericBoolFieldRE = lazyre.New(`(?i)[:=]\s*(?:true|false)\b`)
	genericDiagWarnRE  = lazyre.New(`(?i)\bwarn(?:ing)?\b|\bdeprecated\b|警告|错误`)
	summaryLineRE      = lazyre.New(`(?i)\b(?:passed|tests?|specs?|suites?|ok|warnings?|errors?|built in|compiled|done in|finished)\b`)
	decisionLineRE     = lazyre.New(`(?i)(?:allowed|approved|authorized|permitted|denied|blocked|forbidden|rollout|release|deploy|publish|gate)["']?\s*[:=]\s*["']?(?:true|false|yes|no|0|1|allow(?:ed)?|deny|denied|blocked|approved|rejected)\b|(?:禁止|不得|不允许|不要|暂停|暂缓|允许|批准)(?:上线|发布|发版|部署)|\bdo not (?:deploy|release|publish|ship)\b`)
)

const (
	lineHintDecision uint8 = 1 << iota
	lineHintDiagWarn
	lineHintBoolField
	lineExactBoolField
	lineHintSummary
)

var asciiWordTable = func() [256]bool {
	var t [256]bool
	for c := '0'; c <= '9'; c++ {
		t[c] = true
	}
	for c := 'A'; c <= 'Z'; c++ {
		t[c] = true
	}
	for c := 'a'; c <= 'z'; c++ {
		t[c] = true
	}
	t['_'] = true
	return t
}()

func isRE2Space(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\f' || b == '\r'
}

func hasPrefixFoldASCII(s string, pos int, lower string) bool {
	if pos < 0 || pos+len(lower) > len(s) {
		return false
	}
	for j := 0; j < len(lower); j++ {
		lb := lower[j]
		sb := s[pos+j]
		if lb >= 'a' && lb <= 'z' {
			if sb|0x20 != lb {
				return false
			}
		} else if sb != lb {
			return false
		}
	}
	return true
}

func hasSuffixFoldASCII(s string, end int, lower string) bool {
	return hasPrefixFoldASCII(s, end-len(lower), lower)
}

func hasNonASCIIInWindow(s string, start, end int) bool {
	if start < 0 {
		start = 0
	}
	for k := start; k < end; k++ {
		if s[k] >= utf8.RuneSelf {
			return true
		}
	}
	return false
}

func matchesDecisionKeyBeforeSep(line string, sepIdx int) bool {
	j := sepIdx - 1
	for j >= 0 && isRE2Space(line[j]) {
		j--
	}
	if j >= 0 && (line[j] == '"' || line[j] == '\'') {
		j--
	}
	if j < 0 {
		return false
	}
	end := j + 1
	switch line[j] | 0x20 {
	case 'd':
		return hasSuffixFoldASCII(line, end, "allowed") ||
			hasSuffixFoldASCII(line, end, "approved") ||
			hasSuffixFoldASCII(line, end, "authorized") ||
			hasSuffixFoldASCII(line, end, "permitted") ||
			hasSuffixFoldASCII(line, end, "denied") ||
			hasSuffixFoldASCII(line, end, "blocked") ||
			hasNonASCIIInWindow(line, end-11, end)
	case 'n':
		return hasSuffixFoldASCII(line, end, "forbidden")
	case 't':
		return hasSuffixFoldASCII(line, end, "rollout")
	case 'e':
		return hasSuffixFoldASCII(line, end, "gate") ||
			hasSuffixFoldASCII(line, end, "release") ||
			hasNonASCIIInWindow(line, end-8, end)
	case 'y':
		return hasSuffixFoldASCII(line, end, "deploy")
	case 'h':
		return hasSuffixFoldASCII(line, end, "publish") ||
			hasNonASCIIInWindow(line, end-8, end)
	default:
		return false
	}
}

// matchesBoolAfterSep classifies `(?i)[:=]\s*(?:true|false)\b` at sepIdx.
// Returns (exact, maybe): exact means guaranteed match without running the regex;
// maybe means a non-ASCII case-fold candidate (e.g. 'ſ') requires regex verification.
func matchesBoolAfterSep(line string, sepIdx int) (exact bool, maybe bool) {
	k := sepIdx + 1
	for k < len(line) && isRE2Space(line[k]) {
		k++
	}
	if k >= len(line) {
		return false, false
	}
	switch line[k] | 0x20 {
	case 't':
		if hasPrefixFoldASCII(line, k, "true") && (k+4 == len(line) || !asciiWordTable[line[k+4]]) {
			return true, false
		}
		return false, false
	case 'f':
		if hasPrefixFoldASCII(line, k, "false") && (k+5 == len(line) || !asciiWordTable[line[k+5]]) {
			return true, false
		}
		if hasPrefixFoldASCII(line, k, "fal") && k+3 < len(line) && line[k+3] >= utf8.RuneSelf {
			return false, true
		}
		return false, false
	default:
		return false, false
	}
}

// scanLineHints computes a lossless bitmask of which passing-output regexes can
// possibly match line in a single O(len(line)) pass without allocations.
func scanLineHints(line string, checkBool bool) uint8 {
	var hints uint8
	allMask := lineHintDecision | lineHintDiagWarn | lineHintSummary
	if checkBool {
		allMask |= lineExactBoolField
	}
	hasNonASCII := false
	prevWord := false

	for i := 0; i < len(line); i++ {
		b := line[i]
		if b >= utf8.RuneSelf {
			hasNonASCII = true
			if b == 0xC5 {
				// UTF-8 lead byte for U+017F ('ſ'), which case-folds to 's'.
				hints |= lineHintSummary
			}
			prevWord = false
			continue
		}
		if b == ':' || b == '=' {
			if hints&lineHintDecision == 0 && matchesDecisionKeyBeforeSep(line, i) {
				hints |= lineHintDecision
			}
			if checkBool && hints&lineExactBoolField == 0 {
				if exact, maybe := matchesBoolAfterSep(line, i); exact {
					hints |= lineExactBoolField
				} else if maybe {
					hints |= lineHintBoolField
				}
			}
			prevWord = false
			if hints&allMask == allMask {
				return hints
			}
			continue
		}
		if b == ' ' {
			if hints&lineHintDecision == 0 && i >= 2 && i+4 < len(line) &&
				(line[i-2]|0x20) == 'd' && (line[i-1]|0x20) == 'o' &&
				(line[i+1]|0x20) == 'n' && (line[i+2]|0x20) == 'o' &&
				(line[i+3]|0x20) == 't' && line[i+4] == ' ' {
				hints |= lineHintDecision
			}
			prevWord = false
			continue
		}
		if !prevWord {
			switch b | 0x20 {
			case 'w':
				if hints&(lineHintDiagWarn|lineHintSummary) != (lineHintDiagWarn | lineHintSummary) {
					if hasPrefixFoldASCII(line, i, "warn") {
						hints |= lineHintDiagWarn
						if hasPrefixFoldASCII(line, i, "warning") {
							hints |= lineHintSummary
						}
					}
				}
			case 'd':
				if hints&lineHintDiagWarn == 0 && hasPrefixFoldASCII(line, i, "deprecated") {
					hints |= lineHintDiagWarn
				}
				if hints&lineHintSummary == 0 && hasPrefixFoldASCII(line, i, "done in") {
					hints |= lineHintSummary
				}
			case 'p':
				if hints&lineHintSummary == 0 && (hasPrefixFoldASCII(line, i, "passed") ||
					(hasPrefixFoldASCII(line, i, "pa") && hasNonASCIIInWindow(line, i+2, min(i+7, len(line))))) {
					hints |= lineHintSummary
				}
			case 't':
				if hints&lineHintSummary == 0 && (hasPrefixFoldASCII(line, i, "test") ||
					(hasPrefixFoldASCII(line, i, "te") && hasNonASCIIInWindow(line, i+2, min(i+6, len(line))))) {
					hints |= lineHintSummary
				}
			case 's':
				if hints&lineHintSummary == 0 && (hasPrefixFoldASCII(line, i, "spec") || hasPrefixFoldASCII(line, i, "suite")) {
					hints |= lineHintSummary
				}
			case 'o':
				if hints&lineHintSummary == 0 && i+1 < len(line) && ((line[i+1]|0x20) == 'k' || line[i+1] >= utf8.RuneSelf) {
					hints |= lineHintSummary
				}
			case 'e':
				if hints&lineHintSummary == 0 && hasPrefixFoldASCII(line, i, "error") {
					hints |= lineHintSummary
				}
			case 'b':
				if hints&lineHintSummary == 0 && hasPrefixFoldASCII(line, i, "built in") {
					hints |= lineHintSummary
				}
			case 'c':
				if hints&lineHintSummary == 0 && hasPrefixFoldASCII(line, i, "compiled") {
					hints |= lineHintSummary
				}
			case 'f':
				if hints&lineHintSummary == 0 && (hasPrefixFoldASCII(line, i, "finished") ||
					(hasPrefixFoldASCII(line, i, "fini") && hasNonASCIIInWindow(line, i+4, min(i+9, len(line))))) {
					hints |= lineHintSummary
				}
			}
		}
		prevWord = asciiWordTable[b]
	}

	if hasNonASCII {
		if hints&lineHintDecision == 0 && (strings.Contains(line, "上线") || strings.Contains(line, "发布") || strings.Contains(line, "发版") || strings.Contains(line, "部署")) {
			hints |= lineHintDecision
		}
		if hints&lineHintDiagWarn == 0 && (strings.Contains(line, "警告") || strings.Contains(line, "错误")) {
			hints |= lineHintDiagWarn
		}
	}
	return hints
}

// extractGenericFieldKey matches `^([^\s:=]{1,128})\s*[:=]` without regexp allocation.
func extractGenericFieldKey(line string) (string, bool) {
	n := 0
	i := 0
	for i < len(line) && n < 128 {
		b := line[i]
		if b < utf8.RuneSelf {
			if b == ' ' || b == '\t' || b == '\n' || b == '\f' || b == '\r' || b == ':' || b == '=' {
				break
			}
			i++
			n++
			continue
		}
		_, sz := utf8.DecodeRuneInString(line[i:])
		i += sz
		n++
	}
	if n == 0 {
		return "", false
	}
	keyEnd := i
	for i < len(line) {
		b := line[i]
		if b == ' ' || b == '\t' || b == '\n' || b == '\f' || b == '\r' {
			i++
			continue
		}
		if b == ':' || b == '=' {
			return line[:keyEnd], true
		}
		return "", false
	}
	return "", false
}

func fitsToolBudget(s string, maxChars, maxBytes int) bool {
	if maxChars < 0 || maxBytes < 0 || len(s) > maxBytes {
		return false
	}
	if len(s) <= maxChars {
		return utf8cap.EscapedLen(s) <= maxBytes
	}
	if (len(s)+utf8.UTFMax-1)/utf8.UTFMax > maxChars {
		return false
	}
	return utf8.RuneCountInString(s) <= maxChars && utf8cap.EscapedLen(s) <= maxBytes
}

func fitToolText(text string, maxChars, maxBytes int, keepTail, inline bool) string {
	if maxChars <= 0 || maxBytes <= 0 {
		return ""
	}
	if fitsToolBudget(text, maxChars, maxBytes) {
		return text
	}

	limit := min(maxChars, maxBytes)
	marker := ""
	if !inline && limit >= 64 {
		marker = "\n... [truncated] ...\n"
	} else if limit >= 6 {
		marker = "..."
	}

	// The tail gets the odd rune. Each step adds exactly one rune to the
	// previous candidate, so the first one over budget ends the search.
	remaining := maxBytes - utf8cap.EscapedLen(marker)
	count := min(maxChars-utf8.RuneCountInString(marker), remaining)
	left, right := 0, len(text)
	for i := range count {
		var r rune
		var size int
		tail := keepTail && i%2 == 0
		if tail {
			r, size = utf8.DecodeLastRuneInString(text[left:right])
		} else {
			r, size = utf8.DecodeRuneInString(text[left:right])
		}
		remaining -= utf8cap.EscapedRuneLen(r)
		if remaining < 0 || right-left == size { // Truncation omits at least one rune.
			break
		}
		if tail {
			right -= size
		} else {
			left += size
		}
	}
	// Match rune decoding independently, even if the marker is empty.
	head, tail := text[:left], text[right:]
	if !utf8.ValidString(head) || !utf8.ValidString(tail) {
		return string([]rune(head)) + marker + string([]rune(tail))
	}
	return head + marker + tail
}

func normalizeDecisionKey(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range strings.ToLower(s) {
		switch r {
		case ' ', '\t', '\r', '\n', '"', '\'':
			continue
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

type decisionSpan struct {
	first int
	last  int
}

// formatGenericPassingOutput preserves short custom-check receipts verbatim,
// flags omissions when oversized, and preserves conflicting rollout/permission
// decision lines (EN & ZH) in original order within exact utf8cap.EscapedLen
// and rune budgets.
func formatGenericPassingOutput(output string, maxBytes, maxChars int) string {
	if maxBytes <= 0 || maxChars <= 0 {
		return ""
	}
	if fitsToolBudget(output, maxChars, maxBytes) {
		return output
	}
	rawLines := strings.Split(output, "\n")
	lines := rawLines[:0]
	for _, l := range rawLines {
		t := strings.TrimSpace(l)
		if t != "" {
			lines = append(lines, t)
		}
	}
	limit := min(maxBytes, maxChars)
	notice := "..."
	if limit >= 120 {
		notice = "[output omitted, run_checks outputMode=full if safe]\n"
	} else if limit >= 40 {
		notice = "[omitted]\n"
	}
	return summarizePassingLines(lines, maxBytes, maxChars, notice)
}

func summarizePassingLines(lines []string, maxBytes, maxChars int, notice string) string {
	if len(lines) == 0 {
		return ""
	}
	chars := maxChars - utf8.RuneCountInString(notice)
	bytes := maxBytes - utf8cap.EscapedLen(notice)
	if chars <= 0 || bytes <= 0 {
		return fitToolText(notice, maxChars, maxBytes, false, true)
	}
	if len(lines) == 1 {
		return notice + fitToolText(lines[0], chars, bytes, true, false)
	}

	priority := make([]bool, len(lines))
	priority[len(lines)-1] = true
	priorityCount := 1
	markPriority := func(i int) {
		if !priority[i] {
			priority[i] = true
			priorityCount++
		}
	}
	decisions := make(map[string]*decisionSpan)
	decisionRows := make(map[string]int)
	var diagnostics []int
	latest := make(map[string]int)
	var summaries []int
	var selected []string
	selectedBytes := 0
	appendSelected := func(line string) {
		if len(selected) > 0 {
			selectedBytes++
		}
		selectedBytes += len(line)
		selected = append(selected, line)
	}

	for i, line := range lines {
		fieldKey, hasField := extractGenericFieldKey(line)
		if hasField {
			latest[fieldKey] = i
		}
		hints := scanLineHints(line, hasField)
		var matches [][]int
		if hints&lineHintDecision != 0 {
			matches = decisionLineRE.FindAllStringIndex(line, -1)
		}
		if len(matches) > 0 {
			if !fitsToolBudget(line, chars, bytes) {
				// Keep the original qualifier, e.g. "disallowed" must not become "allowed".
				line = line[:matches[len(matches)-1][1]] + " ..."
				lines[i] = line
			}
			for _, m := range matches {
				key := normalizeDecisionKey(line[m[0]:m[1]])
				if span, ok := decisions[key]; ok {
					span.last = i
				} else {
					decisions[key] = &decisionSpan{first: i, last: i}
				}
			}
			decisionRows[line] = i
			markPriority(i)
			appendSelected(line)
		} else if (hints&lineHintDiagWarn != 0 && genericDiagWarnRE.MatchString(line)) || filters.IsFailureAnchorLine(line, false) || filters.HasTapDirective(line) {
			diagnostics = append(diagnostics, i)
			markPriority(i)
			appendSelected(line)
		} else if hasField && (hints&lineExactBoolField != 0 || (hints&lineHintBoolField != 0 && genericBoolFieldRE.MatchString(line))) {
			markPriority(i)
			appendSelected(line)
		} else if hints&lineHintSummary != 0 && summaryLineRE.MatchString(line) {
			summaries = append(summaries, i)
			appendSelected(line)
		} else if i == 0 || hasField || priority[i] {
			appendSelected(line)
		}
	}

	if selectedBytes <= bytes {
		body := strings.Join(selected, "\n")
		if fitsToolBudget(body, chars, bytes) {
			return notice + body
		}
	}

	// Collapse repeated progress fields before trimming diagnostics or boolean decisions.
	reduced := make([]bool, len(lines))
	copy(reduced, priority)
	reduced[0] = true
	if len(summaries) > 0 {
		start := len(summaries) - 2
		if start < 0 {
			start = 0
		}
		for _, idx := range summaries[start:] {
			reduced[idx] = true
		}
	}
	for _, idx := range latest {
		reduced[idx] = true
	}

	var compactLines []string
	var anchorLines []string
	compactBytes := 0
	anchorBytes := 0
	for i, line := range lines {
		if reduced[i] {
			if len(compactLines) > 0 {
				compactBytes++
			}
			compactBytes += len(line)
			compactLines = append(compactLines, line)
		}
		if priority[i] {
			if len(anchorLines) > 0 {
				anchorBytes++
			}
			anchorBytes += len(line)
			anchorLines = append(anchorLines, line)
		}
	}
	var compact string
	if compactBytes <= bytes {
		compact = strings.Join(compactLines, "\n")
		if fitsToolBudget(compact, chars, bytes) {
			return notice + compact
		}
	}

	var anchors string
	if len(decisions) > 0 {
		anchorsFit := false
		if anchorBytes <= bytes {
			anchors = strings.Join(anchorLines, "\n")
			anchorsFit = fitsToolBudget(anchors, chars, bytes)
		}
		if !anchorsFit {
			// Select whole lines newest first within exact JSON-escaped byte + rune budget,
			// then emit them in original order.
			kept := make(map[int]bool)
			remainingChars := chars
			remainingBytes := bytes
			take := func(i int) {
				if i < 0 || i >= len(lines) || kept[i] {
					return
				}
				sepChars := 0
				sepBytes := 0
				if len(kept) > 0 {
					sepChars = 1
					sepBytes = 2 // JSON-escaped "\n"
				}
				if len(lines[i])+sepBytes > remainingBytes {
					return
				}
				lineChars := utf8.RuneCountInString(lines[i]) + sepChars
				if lineChars > remainingChars {
					return
				}
				lineBytes := utf8cap.EscapedLen(lines[i]) + sepBytes
				if lineBytes > remainingBytes {
					return
				}
				kept[i] = true
				remainingChars -= lineChars
				remainingBytes -= lineBytes
			}

			spans := make([]decisionSpan, 0, len(decisions))
			for _, s := range decisions {
				spans = append(spans, *s)
			}
			sort.Slice(spans, func(a, b int) bool {
				if spans[a].last != spans[b].last {
					return spans[a].last > spans[b].last
				}
				return spans[a].first > spans[b].first
			})
			for _, span := range spans {
				take(span.last)
			}
			for _, span := range spans {
				take(span.first)
			}
			take(len(lines) - 1)
			take(0)
			for _, idx := range diagnostics {
				take(idx)
			}
			for i := len(lines) - 1; i >= 0; i-- {
				if decisionRows[lines[i]] == i {
					take(i)
				}
			}
			latestIdxs := make([]int, 0, len(latest))
			for _, idx := range latest {
				latestIdxs = append(latestIdxs, idx)
			}
			sort.Ints(latestIdxs)
			for _, idx := range latestIdxs {
				take(idx)
			}

			if len(kept) > 0 {
				emitted := make([]string, 0, len(kept))
				for i, line := range lines {
					if kept[i] {
						emitted = append(emitted, line)
					}
				}
				return notice + strings.Join(emitted, "\n")
			}
		}
	}

	target := compact
	if priorityCount > 1 {
		if anchors == "" && len(anchorLines) > 0 {
			anchors = strings.Join(anchorLines, "\n")
		}
		target = anchors
	} else if compact == "" && len(compactLines) > 0 {
		compact = strings.Join(compactLines, "\n")
		target = compact
	}
	return notice + fitToolText(target, chars, bytes, true, false)
}

// formatCompactFailure formats failure text within maxChars (runes) and maxBytes
// (JSON-escaped bytes), stripping TAP `# SKIP`/`# TODO` directive blocks first,
// applying structured diagnostic grouping before falling back to error-anchor
// compaction and truncation, and re-attaching TAP directives within budget.
func formatCompactFailure(text string, maxChars, maxBytes int) (string, bool) {
	if maxChars <= 0 || maxBytes <= 0 {
		return "", text != ""
	}
	fits := fitsToolBudget(text, maxChars, maxBytes)
	anchorBudget := min(maxChars, maxBytes)
	if filters.HasTapDirective(text) {
		var directives []string
		norm := text
		if strings.Contains(norm, "\r\n") {
			norm = strings.ReplaceAll(norm, "\r\n", "\n")
		}
		for _, line := range strings.Split(norm, "\n") {
			if filters.IsTapDirectiveResultLine(line) {
				directives = append(directives, line)
			}
		}
		if len(directives) > 0 {
			failures := filters.StripTapDirectiveBlocks(text)
			directiveText := strings.Join(directives, "\n")
			const marker = "\n... [TAP details omitted]"

			// The leading newline costs two escaped bytes and one character.
			if fits {
				tapBytes := utf8cap.EscapedLen(directiveText) + 2
				tapChars := utf8.RuneCountInString(directiveText) + 1
				if remBytes, remChars := maxBytes-tapBytes, maxChars-tapChars; remBytes > 0 && remChars > 0 {
					if dg := filters.GroupDiagnostics(failures, filters.DiagGroupBudget{
						TriggerBytes: maxBytes,
						RenderBytes:  remBytes,
						RenderChars:  remChars,
					}); dg.Grouped {
						cand := dg.Text + "\n" + directiveText
						if fitsToolBudget(cand, maxChars, maxBytes) && len(cand) < len(text) && utf8cap.EscapedLen(cand) < utf8cap.EscapedLen(text) {
							return cand, true
						}
					}
				}
				return text, false
			}

			primary := failures
			grouped := false
			tapReserveBytes := 0
			tapReserveChars := 0
			if maxBytes > 450 {
				tapReserveBytes = min(utf8cap.EscapedLen(directiveText)+2, maxBytes/5, maxBytes-450)
			}
			if maxChars > 450 {
				tapReserveChars = min(utf8.RuneCountInString(directiveText)+1, maxChars/5, maxChars-450)
			}
			diagBytes := maxBytes - tapReserveBytes
			diagChars := maxChars - tapReserveChars
			if diagBytes > 0 && diagChars > 0 {
				if dg := filters.GroupDiagnostics(failures, filters.DiagGroupBudget{
					TriggerBytes: diagBytes,
					RenderBytes:  diagBytes,
					RenderChars:  diagChars,
				}); dg.Grouped {
					primary = dg.Text
					grouped = true
				}
			}
			if !grouped && !fitsToolBudget(failures+marker, maxChars, maxBytes) {
				if compacted, _ := filters.CompactFailureWithErrorAnchors(failures, anchorBudget); compacted != "" {
					primary = compacted
				}
			}
			if primary != "" {
				if all := primary + "\n" + directiveText; fitsToolBudget(all, maxChars, maxBytes) {
					return all, true
				}
				result := primary + marker
				if !fitsToolBudget(result, maxChars, maxBytes) {
					return fitToolText(primary, maxChars, maxBytes, true, false), true
				}
				for _, line := range directives {
					next := result + "\n" + line
					if !fitsToolBudget(next, maxChars, maxBytes) {
						break
					}
					result = next
				}
				return result, true
			}
		}
	}

	if dg := filters.GroupDiagnostics(text, filters.DiagGroupBudget{
		TriggerBytes: maxBytes,
		RenderBytes:  maxBytes,
		RenderChars:  maxChars,
	}); dg.Grouped && fitsToolBudget(dg.Text, maxChars, maxBytes) {
		return dg.Text, true
	}
	if fits {
		return text, false
	}

	if compacted, _ := filters.CompactFailureWithErrorAnchors(text, anchorBudget); compacted != "" && fitsToolBudget(compacted, maxChars, maxBytes) {
		return compacted, true
	}
	return fitToolText(text, maxChars, maxBytes, true, false), true
}

// fitCompactFailure fits failure text within maxChars (runes) and maxBytes
// (JSON-escaped bytes), reusing formatCompactFailure for secondary re-fitting.
func fitCompactFailure(text string, maxChars, maxBytes int) string {
	out, _ := formatCompactFailure(text, maxChars, maxBytes)
	return out
}

func formatPassingCheckOutput(command, redactedCombined string, exitCode, maxBytes, maxChars int) (string, bool) {
	if maxBytes <= 0 || maxChars <= 0 {
		return "", redactedCombined != ""
	}
	if rule, ok := filters.Match(filters.Builtin(), command, security.ShellAuto); ok {
		budget := maxBytes
		if maxChars < budget {
			budget = maxChars
		}
		body := filters.ApplyWithOptions(rule, []byte(redactedCombined), exitCode, utf8cap.Budget(budget), filters.FilterOptions{
			Command: command,
		})
		if !fitsToolBudget(body, maxChars, maxBytes) {
			body = fitToolText(body, maxChars, maxBytes, false, false)
		}
		truncated := len(redactedCombined) > budget && len(body) < len(redactedCombined)
		return body, truncated
	}
	body := formatGenericPassingOutput(redactedCombined, maxBytes, maxChars)
	return body, body != redactedCombined
}
