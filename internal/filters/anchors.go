package filters

import (
	"agy-dart/internal/lazyre"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	"agy-dart/internal/utf8cap"
)

var (
	failErrorLineRE    = lazyre.New(`(?i)(?:(?:^|\b)(?:error|err!|fail(?:ed|ure)?|fatal|panic|exception|traceback|assertionerror|syntaxerror|typeerror|referenceerror|rangeerror|enoent|eacces|econnrefused|not\s+ok|segmentation fault|segfault)(?:\b|:|$)|(?:^|\s)[✖✗](?:\s|$)|\bERR_[A-Z0-9_]{3,}\b)`)
	pascalErrorClassRE = lazyre.New(`\b[A-Z][A-Za-z0-9_]*(?:Error|Exception)\b(?:\s*[:\[(]|$)`)
	kotlinErrorLineRE  = lazyre.New(`^\s*e:\s+(?:file:///|[^\r\n]+\.kts?:\s*(?:\d+|\(\d+,\s*\d+\)))`)
	zeroErrorCountRE   = lazyre.New(`(?i)\b0\s+(?:errors?|fail(?:ed|ures?)?)\b`)
	zeroErrorKVRE      = lazyre.New(`(?i)\b(?:errors?|fail(?:ed|ures?)?)\s*[:=]?\s*0(?:\s+(?:pass(?:ed)?|fail(?:ed|ures?)?|errors?|warnings?|skipped?|ignored|todo|total|ok|tests?|suites?|assertions?|duration)\b|[.,;)\]\}|/(]|$)`)
	failureTimeoutRE   = lazyre.New(`(?i)\btimed\s+out\b`)
)

func stripANSIFast(s string) string {
	idx := strings.IndexByte(s, '\x1b')
	if idx < 0 {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	n := len(s)
	start := 0
	for i := idx; i < n; {
		if s[i] != '\x1b' {
			next := strings.IndexByte(s[i:], '\x1b')
			if next < 0 {
				break
			}
			i += next
		}
		if i+1 >= n {
			break
		}
		c := s[i+1]
		end := -1
		switch {
		case c == ']': // OSC: \x1b][^\x07\x1b]*(?:\x07|\x1b\\)
			j := i + 2
			for j < n && s[j] != '\x07' && s[j] != '\x1b' {
				j++
			}
			if j < n && s[j] == '\x07' {
				end = j + 1
			} else if j+1 < n && s[j] == '\x1b' && s[j+1] == '\\' {
				end = j + 2
			}
		case c == '[': // CSI: \x1b\[[0-9:;<=>?]*[ -/]*[@-~]
			j := i + 2
			for j < n && s[j] >= '0' && s[j] <= '?' {
				j++
			}
			for j < n && s[j] >= ' ' && s[j] <= '/' {
				j++
			}
			if j < n && s[j] >= '@' && s[j] <= '~' {
				end = j + 1
			}
		case c >= ' ' && c <= '/': // NF: \x1b[ -/]+[0-~]
			j := i + 2
			for j < n && s[j] >= ' ' && s[j] <= '/' {
				j++
			}
			if j < n && s[j] >= '0' && s[j] <= '~' {
				end = j + 1
			}
		case (c >= '@' && c <= 'Z') || (c >= '\\' && c <= '_'): // short escape: \x1b[@-Z\\-_]
			end = i + 2
		}
		if end > i {
			b.WriteString(s[start:i])
			start = end
			i = end
		} else {
			i++
		}
	}
	if start == 0 {
		return s
	}
	b.WriteString(s[start:])
	return b.String()
}

func containsFoldASCII(s, lowerNeedle string) bool {
	nl := len(lowerNeedle)
	if nl == 0 {
		return true
	}
	if len(s) < nl {
		return false
	}
	first := lowerNeedle[0]
	firstUp := first
	if first >= 'a' && first <= 'z' {
		firstUp = first - 32
	}
	limit := len(s) - nl
	for i := 0; i <= limit; i++ {
		c := s[i]
		if c != first && c != firstUp {
			continue
		}
		ok := true
		for j := 1; j < nl; j++ {
			hc := s[i+j]
			if hc >= 'A' && hc <= 'Z' {
				hc += 32
			}
			if hc != lowerNeedle[j] {
				ok = false
				break
			}
		}
		if ok {
			return true
		}
	}
	return false
}

func matchFoldAt(s string, i int, lower string) bool {
	if i+len(lower) > len(s) {
		return false
	}
	for j := 1; j < len(lower); j++ {
		c := s[i+j]
		if c >= 'A' && c <= 'Z' {
			c += 32
		}
		if c != lower[j] {
			return false
		}
	}
	return true
}

func hasFailureLineHint(s string, includeTimeout bool) bool {
	n := len(s)
	for i := 0; i < n; i++ {
		raw := s[i]
		c := raw
		if c >= 'A' && c <= 'Z' {
			c += 32
		}
		switch c {
		case 'e':
			if raw == 'e' && i+1 < n && s[i+1] == ':' {
				return true
			}
			if matchFoldAt(s, i, "err") ||
				matchFoldAt(s, i, "except") ||
				matchFoldAt(s, i, "enoent") ||
				matchFoldAt(s, i, "eacces") ||
				matchFoldAt(s, i, "econnrefused") {
				return true
			}
		case 'f':
			if matchFoldAt(s, i, "fail") || matchFoldAt(s, i, "fatal") {
				return true
			}
		case 'p':
			if matchFoldAt(s, i, "panic") {
				return true
			}
		case 't':
			if matchFoldAt(s, i, "trace") || (includeTimeout && matchFoldAt(s, i, "timed")) {
				return true
			}
		case 's':
			if matchFoldAt(s, i, "segfault") || matchFoldAt(s, i, "segmentation") {
				return true
			}
		case 'n':
			if matchFoldAt(s, i, "not") {
				return true
			}
		case 0xE2:
			if i+2 < n && s[i+1] == 0x9C && (s[i+2] == 0x96 || s[i+2] == 0x97) {
				return true
			}
		}
	}
	return false
}

func StripANSIAndProgress(text string) string {
	if text == "" {
		return ""
	}
	if !strings.ContainsRune(text, '\x1b') && !strings.ContainsRune(text, '\r') {
		return text
	}
	clean := stripANSIFast(text)
	clean = strings.ReplaceAll(clean, "\r\n", "\n")
	if strings.ContainsRune(clean, '\r') {
		lines := strings.Split(clean, "\n")
		for i, line := range lines {
			if !strings.ContainsRune(line, '\r') {
				continue
			}
			parts := strings.Split(line, "\r")
			last := ""
			for _, p := range parts {
				if p != "" {
					last = p
				}
			}
			lines[i] = last
		}
		clean = strings.Join(lines, "\n")
	}
	return clean
}

func IsFailureAnchorLine(line string, includeTimeout bool) bool {
	if strings.TrimSpace(line) == "" {
		return false
	}
	if !hasFailureLineHint(line, includeTimeout) {
		return false
	}
	cleaned := line
	if strings.ContainsRune(cleaned, '0') && (containsFoldASCII(cleaned, "err") || containsFoldASCII(cleaned, "fail")) {
		cleaned = zeroErrorCountRE.ReplaceAllString(cleaned, " ")
		cleaned = zeroErrorKVRE.ReplaceAllString(cleaned, " ")
		if strings.TrimSpace(cleaned) == "" {
			return false
		}
		if !hasFailureLineHint(cleaned, includeTimeout) {
			return false
		}
	}
	return failErrorLineRE.MatchString(cleaned) ||
		pascalErrorClassRE.MatchString(cleaned) ||
		kotlinErrorLineRE.MatchString(cleaned) ||
		(includeTimeout && failureTimeoutRE.MatchString(cleaned))
}

func truncateTailUTF8(s string, maxBytes int) string {
	if s == "" || maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return utf8cap.WellFormed(s)
	}
	start := len(s) - maxBytes
	for start < len(s) && !utf8.RuneStart(s[start]) {
		start++
	}
	return utf8cap.WellFormed(s[start:])
}

func TruncateHeadTailUTF8(text string, maxBytes int, marker string) string {
	if text == "" || maxBytes <= 0 {
		return ""
	}
	if len(text) <= maxBytes {
		return text
	}
	if marker == "" {
		marker = "\n... [middle omitted to stay <=8.8KB; tail failure/summary preserved] ...\n"
	}
	avail := maxBytes - len(marker)
	if avail < 200 {
		return truncateTailUTF8(text, maxBytes)
	}
	headBytes := (avail * 35) / 100
	tailBytes := avail - headBytes
	head := strings.TrimRight(utf8cap.Truncate(text, headBytes), " \t\r\n")
	tail := strings.TrimLeft(truncateTailUTF8(text, tailBytes), " \t\r\n")
	return head + marker + tail
}

type anchorBlock struct {
	start   int
	end     int
	anchors []int
}

type chosenLine struct {
	text  string
	prio  float64
	bytes int
}

func CompactFailureWithErrorAnchors(text string, maxBytes int) (string, bool) {
	if text == "" || maxBytes < 450 {
		return "", false
	}
	normalized := strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	if len(normalized) <= maxBytes {
		return normalized, false
	}
	rawLines := strings.Split(normalized, "\n")
	numLines := len(rawLines)
	if numLines < 10 {
		return "", false
	}

	var anchors []int
	anchorSet := make(map[int]bool)
	for i, line := range rawLines {
		if IsFailureAnchorLine(line, true) {
			anchors = append(anchors, i)
			anchorSet[i] = true
		}
	}
	if len(anchors) == 0 {
		return "", false
	}

	const ctxRadius = 3
	var blocks []anchorBlock
	for _, a := range anchors {
		start := a - ctxRadius
		if start < 0 {
			start = 0
		}
		end := a + ctxRadius
		if end >= numLines {
			end = numLines - 1
		}
		if len(blocks) > 0 && start <= blocks[len(blocks)-1].end+1 {
			prev := &blocks[len(blocks)-1]
			if end > prev.end {
				prev.end = end
			}
			prev.anchors = append(prev.anchors, a)
		} else {
			blocks = append(blocks, anchorBlock{start: start, end: end, anchors: []int{a}})
		}
	}

	const clipSuffix = " ...[clipped]"
	clipLine := func(raw string, capBytes int, fromTail bool) string {
		if capBytes < 16 {
			capBytes = 16
		}
		if len(raw) <= capBytes {
			return raw
		}
		if capBytes <= len(clipSuffix)+16 {
			if fromTail {
				return truncateTailUTF8(raw, capBytes)
			}
			return utf8cap.Truncate(raw, capBytes)
		}
		innerCap := capBytes - len(clipSuffix)
		if fromTail {
			return "...[clipped] " + truncateTailUTF8(raw, innerCap)
		}
		return utf8cap.Truncate(raw, innerCap) + clipSuffix
	}

	chosen := make(map[int]*chosenLine)
	usedBytes := 0

	trySelect := func(idx int, budgetCap int, prio float64, allowClip bool, maxLineShare int, fromTail bool) bool {
		if idx < 0 || idx >= numLines {
			return false
		}
		if ex, ok := chosen[idx]; ok {
			if prio < ex.prio {
				ex.prio = prio
			}
			return true
		}
		rem := budgetCap - usedBytes
		if rem < 2 {
			return false
		}
		raw := rawLines[idx]
		rawBytes := len(raw) + 1
		effCap := rem - 1
		if allowClip && maxLineShare > 0 {
			share := maxLineShare
			if share < 120 {
				share = 120
			}
			if share < effCap {
				effCap = share
			}
		}
		if rawBytes <= rem && (!allowClip || maxLineShare <= 0 || rawBytes-1 <= effCap) {
			chosen[idx] = &chosenLine{text: raw, prio: prio, bytes: rawBytes}
			usedBytes += rawBytes
			return true
		}
		if allowClip && effCap >= 48 {
			clipped := clipLine(raw, effCap, fromTail)
			cb := len(clipped) + 1
			if cb <= rem {
				chosen[idx] = &chosenLine{text: clipped, prio: prio, bytes: cb}
				usedBytes += cb
				return true
			}
		}
		return false
	}

	addRange := func(start, end, allocBudget int, prio float64, fromTail bool) {
		if allocBudget <= 0 || start > end {
			return
		}
		capBytes := usedBytes + allocBudget
		addedAny := false
		if fromTail {
			for i := end; i >= start; i-- {
				if ex, ok := chosen[i]; ok {
					if prio < ex.prio {
						ex.prio = prio
					}
					addedAny = true
					continue
				}
				rem := capBytes - usedBytes
				if rem < 24 {
					break
				}
				lineShare := (allocBudget * 65) / 100
				if lineShare < 160 {
					lineShare = 160
				}
				if lineShare > rem-1 {
					lineShare = rem - 1
				}
				effPrio := prio
				if (anchorSet[i] || i == numLines-1) && effPrio > 2 {
					effPrio = 2
				}
				if !trySelect(i, capBytes, effPrio, !addedAny || rem >= 96, lineShare, true) {
					break
				}
				addedAny = true
			}
		} else {
			for i := start; i <= end; i++ {
				if ex, ok := chosen[i]; ok {
					if prio < ex.prio {
						ex.prio = prio
					}
					addedAny = true
					continue
				}
				rem := capBytes - usedBytes
				if rem < 24 {
					break
				}
				lineShare := (allocBudget * 65) / 100
				if lineShare < 160 {
					lineShare = 160
				}
				if lineShare > rem-1 {
					lineShare = rem - 1
				}
				if !trySelect(i, capBytes, prio, !addedAny || rem >= 96, lineShare, false) {
					break
				}
				addedAny = true
			}
		}
	}

	addErrorBlock := func(b anchorBlock, allocBudget int, anchorPrio, ctxPrio float64, fromLast bool) int {
		if allocBudget <= 0 {
			return 0
		}
		startUsed := usedBytes
		capBytes := startUsed + allocBudget
		singleCap := (allocBudget * 55) / 100
		if singleCap < 180 {
			singleCap = 180
		}
		ordered := make([]int, len(b.anchors))
		copy(ordered, b.anchors)
		if fromLast {
			for l, r := 0, len(ordered)-1; l < r; l, r = l+1, r-1 {
				ordered[l], ordered[r] = ordered[r], ordered[l]
			}
		}
		for _, a := range ordered {
			if capBytes-usedBytes < 32 {
				break
			}
			trySelect(a, capBytes, anchorPrio, true, singleCap, false)
			followEnd := a + ctxRadius
			if followEnd > b.end {
				followEnd = b.end
			}
			for i := a + 1; i <= followEnd; i++ {
				if capBytes-usedBytes < 32 {
					break
				}
				p := anchorPrio + 0.5
				if anchorSet[i] {
					p = anchorPrio
				}
				trySelect(i, capBytes, p, true, singleCap, false)
			}
			prevStart := a - ctxRadius
			if prevStart < b.start {
				prevStart = b.start
			}
			for i := prevStart; i < a; i++ {
				if capBytes-usedBytes < 32 {
					break
				}
				if _, ok := chosen[i]; ok {
					continue
				}
				trySelect(i, capBytes, ctxPrio, false, 0, false)
			}
		}
		return usedBytes - startUsed
	}

	const baseMarkerReserve = 200
	const extraBlockMarkerCost = 42
	contentBudget := maxBytes - baseMarkerReserve
	if contentBudget < 220 {
		contentBudget = 220
	}

	tailStart := numLines - 15
	if tailStart < 0 {
		tailStart = 0
	}
	addRange(tailStart, numLines-1, (contentBudget*24)/100, 3, true)

	headEnd := 5
	if headEnd >= numLines {
		headEnd = numLines - 1
	}
	addRange(0, headEnd, (contentBudget*12)/100, 5, false)

	remAfter := contentBudget - usedBytes
	if remAfter < 0 {
		remAfter = 0
	}
	if len(blocks) == 1 {
		if len(blocks[0].anchors) >= 2 {
			addErrorBlock(blocks[0], (remAfter*55)/100, 1, 4, false)
			tailBudget := contentBudget - usedBytes
			if tailBudget < 0 {
				tailBudget = 0
			}
			addErrorBlock(blocks[0], tailBudget, 2, 4, true)
		} else {
			addErrorBlock(blocks[0], remAfter, 1, 4, false)
		}
	} else {
		addErrorBlock(blocks[0], (remAfter*52)/100, 1, 4, false)
		lastBlock := blocks[len(blocks)-1]
		remBeforeLast := contentBudget - usedBytes
		if remBeforeLast < 0 {
			remBeforeLast = 0
		}
		lastBudget := remBeforeLast
		if len(blocks) > 2 {
			lastBudget = (remBeforeLast * 55) / 100
		}
		addErrorBlock(lastBlock, lastBudget, 2, 4, true)
		for bi := 1; bi < len(blocks)-1; bi++ {
			rem := contentBudget - usedBytes - extraBlockMarkerCost
			if rem < 120 {
				break
			}
			alloc := (contentBudget * 25) / 100
			if rem < alloc {
				alloc = rem
			}
			if addErrorBlock(blocks[bi], alloc, 6, 6.5, false) > 0 {
				usedBytes += extraBlockMarkerCost
			}
		}
	}

	if unused := contentBudget - usedBytes; unused > 400 {
		s := numLines - 60
		if s < 0 {
			s = 0
		}
		addRange(s, numLines-1, unused, 7, true)
	}

	if len(chosen) == 0 {
		return "", false
	}

	assemble := func() string {
		idxs := make([]int, 0, len(chosen))
		for k := range chosen {
			idxs = append(idxs, k)
		}
		sort.Ints(idxs)
		var out []string
		if idxs[0] > 0 {
			out = append(out, fmt.Sprintf("... [%d lines omitted] ...", idxs[0]))
		}
		for k, idx := range idxs {
			if k > 0 && idx > idxs[k-1]+1 {
				out = append(out, fmt.Sprintf("... [%d lines omitted] ...", idx-idxs[k-1]-1))
			}
			out = append(out, chosen[idx].text)
		}
		if last := idxs[len(idxs)-1]; last < numLines-1 {
			out = append(out, fmt.Sprintf("... [%d lines omitted] ...", numLines-1-last))
		}
		return strings.Join(out, "\n")
	}

	assembled := assemble()
	for len(assembled) > maxBytes && len(chosen) > 1 {
		victim := -1
		worstPrio := -1.0
		worstBytes := -1
		for idx, entry := range chosen {
			if entry.prio > worstPrio || (entry.prio == worstPrio && entry.bytes > worstBytes) {
				worstPrio = entry.prio
				worstBytes = entry.bytes
				victim = idx
			}
		}
		if victim < 0 {
			break
		}
		delete(chosen, victim)
		assembled = assemble()
	}
	if len(assembled) > maxBytes && len(chosen) == 1 {
		for onlyIdx, entry := range chosen {
			overhead := len(assembled) - len(entry.text)
			capB := maxBytes - overhead
			if capB < 16 {
				capB = 16
			}
			clipped := clipLine(entry.text, capB, false)
			chosen[onlyIdx] = &chosenLine{text: clipped, prio: entry.prio, bytes: len(clipped) + 1}
		}
		assembled = assemble()
	}
	if len(assembled) > maxBytes {
		assembled = utf8cap.Truncate(assembled, maxBytes)
	}
	return assembled, true
}
