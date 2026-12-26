package filters

import (
	"fmt"
	"sort"
	"strings"
)

// TemplateFoldResult reports the outcome of CollapseRepetitiveLogTemplates.
type TemplateFoldResult struct {
	Folded            bool
	Text              string
	RawBytes          int
	FoldedBytes       int
	SavedBytes        int
	BlockGroupsFolded int
	LineGroupsFolded  int
	FoldedLines       int
}

func isASCIIWS(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\f' || b == '\r'
}

func isASCIIWordByte(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z') || b == '_'
}

func isASCIIDigit(b byte) bool {
	return b >= '0' && b <= '9'
}

func isHexByte(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'a' && b <= 'f') || (b >= 'A' && b <= 'F')
}

func isEndBoundary(s string, end int) bool {
	return end == len(s) || !isASCIIWordByte(s[end])
}

func matchISOTS(s string, i int) int {
	n := len(s)
	if i+19 > n {
		return 0
	}
	if !isASCIIDigit(s[i]) || !isASCIIDigit(s[i+1]) || !isASCIIDigit(s[i+2]) || !isASCIIDigit(s[i+3]) ||
		s[i+4] != '-' ||
		!isASCIIDigit(s[i+5]) || !isASCIIDigit(s[i+6]) ||
		s[i+7] != '-' ||
		!isASCIIDigit(s[i+8]) || !isASCIIDigit(s[i+9]) ||
		(s[i+10] != 'T' && s[i+10] != ' ') ||
		!isASCIIDigit(s[i+11]) || !isASCIIDigit(s[i+12]) ||
		s[i+13] != ':' ||
		!isASCIIDigit(s[i+14]) || !isASCIIDigit(s[i+15]) ||
		s[i+16] != ':' ||
		!isASCIIDigit(s[i+17]) || !isASCIIDigit(s[i+18]) {
		return 0
	}
	baseEnd := i + 19
	afterFrac := baseEnd
	if baseEnd+1 < n && s[baseEnd] == '.' && isASCIIDigit(s[baseEnd+1]) {
		afterFrac = baseEnd + 2
		for afterFrac < n && isASCIIDigit(s[afterFrac]) {
			afterFrac++
		}
	}
	if afterFrac < n {
		c := s[afterFrac]
		if c == 'Z' {
			if isEndBoundary(s, afterFrac+1) {
				return afterFrac + 1
			}
		} else if (c == '+' || c == '-') && afterFrac+5 <= n && isASCIIDigit(s[afterFrac+1]) && isASCIIDigit(s[afterFrac+2]) {
			q := afterFrac + 3
			if q < n && s[q] == ':' {
				q++
			}
			if q+2 <= n && isASCIIDigit(s[q]) && isASCIIDigit(s[q+1]) && isEndBoundary(s, q+2) {
				return q + 2
			}
		}
	}
	if isEndBoundary(s, afterFrac) {
		return afterFrac
	}
	if afterFrac != baseEnd && isEndBoundary(s, baseEnd) {
		return baseEnd
	}
	return 0
}

func matchClockTS(s string, i int) int {
	n := len(s)
	if i+8 > n {
		return 0
	}
	if !isASCIIDigit(s[i]) || !isASCIIDigit(s[i+1]) ||
		s[i+2] != ':' ||
		!isASCIIDigit(s[i+3]) || !isASCIIDigit(s[i+4]) ||
		s[i+5] != ':' ||
		!isASCIIDigit(s[i+6]) || !isASCIIDigit(s[i+7]) {
		return 0
	}
	baseEnd := i + 8
	if baseEnd+1 < n && s[baseEnd] == '.' && isASCIIDigit(s[baseEnd+1]) {
		fracStart := baseEnd + 1
		afterFrac := baseEnd + 2
		for afterFrac < n && isASCIIDigit(s[afterFrac]) {
			afterFrac++
		}
		if afterFrac < n && s[afterFrac] == '-' && matchISOTS(s, fracStart) > 0 {
			if isEndBoundary(s, baseEnd) {
				return baseEnd
			}
			return 0
		}
		if isEndBoundary(s, afterFrac) {
			return afterFrac
		}
	}
	if isEndBoundary(s, baseEnd) {
		return baseEnd
	}
	return 0
}

func matchUUID(s string, i int) int {
	if i+36 > len(s) || s[i+8] != '-' || s[i+13] != '-' || s[i+18] != '-' || s[i+23] != '-' {
		return 0
	}
	for j := 0; j < 36; j++ {
		if j == 8 || j == 13 || j == 18 || j == 23 {
			continue
		}
		if !isHexByte(s[i+j]) {
			return 0
		}
	}
	if isEndBoundary(s, i+36) {
		return i + 36
	}
	return 0
}

func matchHexAddr(s string, i int) int {
	n := len(s)
	if i+2 >= n || s[i] != '0' || (s[i+1] != 'x' && s[i+1] != 'X') || !isHexByte(s[i+2]) {
		return 0
	}
	p := i + 3
	for p < n && isHexByte(s[p]) {
		p++
	}
	if isEndBoundary(s, p) {
		return p
	}
	return 0
}

func matchDuration(s string, i int) int {
	n := len(s)
	p := i
	if p >= n || !isASCIIDigit(s[p]) {
		return 0
	}
	for p < n && isASCIIDigit(s[p]) {
		p++
	}
	if p+1 < n && s[p] == '.' && isASCIIDigit(s[p+1]) {
		p += 2
		for p < n && isASCIIDigit(s[p]) {
			p++
		}
	}
	for p < n && isASCIIWS(s[p]) {
		p++
	}
	if p >= n {
		return 0
	}
	c := s[p]
	if c >= 'A' && c <= 'Z' {
		c += 32
	}
	switch c {
	case 'm', 'u', 'n':
		if p+1 < n && (s[p+1] == 's' || s[p+1] == 'S') && isEndBoundary(s, p+2) {
			return p + 2
		}
	case 's':
		if isEndBoundary(s, p+1) {
			return p + 1
		}
	case 0xC2:
		if p+2 < n && s[p+1] == 0xB5 && (s[p+2] == 's' || s[p+2] == 'S') && isEndBoundary(s, p+3) {
			return p + 3
		}
	case 0xCE:
		if p+2 < n && s[p+1] == 0x9C && (s[p+2] == 's' || s[p+2] == 'S') && isEndBoundary(s, p+3) {
			return p + 3
		}
	}
	return 0
}

func matchNumber(s string, i int) int {
	n := len(s)
	p := i
	if p >= n || !isASCIIDigit(s[p]) {
		return 0
	}
	for p < n && isASCIIDigit(s[p]) {
		p++
	}
	intEnd := p
	if p+1 < n && s[p] == '.' && isASCIIDigit(s[p+1]) {
		fracStart := p + 1
		q := p + 2
		for q < n && isASCIIDigit(s[q]) {
			q++
		}
		if q < n {
			if s[q] == '-' && (matchISOTS(s, fracStart) > 0 || matchUUID(s, fracStart) > 0) {
				return intEnd
			}
			if s[q] == ':' && matchClockTS(s, fracStart) > 0 {
				return intEnd
			}
		}
		if isEndBoundary(s, q) {
			return q
		}
	}
	if isEndBoundary(s, intEnd) {
		return intEnd
	}
	return 0
}

func collapseASCIIWhitespace(s string) string {
	n := len(s)
	prevSpace := false
	need := false
	for i := 0; i < n; i++ {
		c := s[i]
		if c == ' ' {
			if prevSpace {
				need = true
				break
			}
			prevSpace = true
		} else if isASCIIWS(c) {
			need = true
			break
		} else {
			prevSpace = false
		}
	}
	if !need {
		return s
	}
	var b strings.Builder
	b.Grow(n)
	copyStart := 0
	for i := 0; i < n; {
		if !isASCIIWS(s[i]) {
			i++
			continue
		}
		j := i + 1
		for j < n && isASCIIWS(s[j]) {
			j++
		}
		if j == i+1 && s[i] == ' ' {
			i = j
			continue
		}
		b.WriteString(s[copyStart:i])
		b.WriteByte(' ')
		copyStart = j
		i = j
	}
	if copyStart < n {
		b.WriteString(s[copyStart:])
	}
	return b.String()
}

func hasTestTotalPrefix(s string) bool {
	n := len(s)
	i := 0
	for i < n && s[i] <= ' ' && isASCIIWS(s[i]) {
		i++
	}
	if i >= n {
		return false
	}
	if s[i] == '#' {
		i++
		for i < n && s[i] <= ' ' && isASCIIWS(s[i]) {
			i++
		}
	} else if i+2 < n && s[i] == 0xE2 && s[i+1] == 0x84 && s[i+2] == 0xB9 {
		i += 3
		for i < n && s[i] <= ' ' && isASCIIWS(s[i]) {
			i++
		}
	}
	if i >= n {
		return false
	}
	c := s[i]
	if c >= '0' && c <= '9' {
		return true
	}
	if c >= 'A' && c <= 'Z' {
		c += 32
	}
	switch c {
	case 't', 's', 'p', 'f', 'c', 'd', 'r':
		return true
	case 0xC5:
		return i+1 < n && s[i+1] == 0xBF
	}
	return false
}

func normalizeLogTemplateLine(line string, isAnchor bool) string {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return ""
	}
	n := len(trimmed)

	var b strings.Builder
	copyStart := 0
	written := false
	emit := func(start, end int, repl string) {
		if !written {
			b.Grow(n)
			written = true
		}
		b.WriteString(trimmed[copyStart:start])
		b.WriteString(repl)
		copyStart = end
	}

	for i := 0; i < n; {
		c := trimmed[i]
		if c <= ' ' && isASCIIWS(c) {
			j := i + 1
			for j < n && trimmed[j] <= ' ' && isASCIIWS(trimmed[j]) {
				j++
			}
			if j > i+1 || c != ' ' {
				emit(i, j, " ")
			}
			i = j
			continue
		}
		if i == 0 || !isASCIIWordByte(trimmed[i-1]) {
			if c >= '0' && c <= '9' {
				if end := matchISOTS(trimmed, i); end > 0 {
					emit(i, end, "<TS>")
					i = end
					continue
				}
				if end := matchClockTS(trimmed, i); end > 0 {
					emit(i, end, "<TIME>")
					i = end
					continue
				}
				if end := matchUUID(trimmed, i); end > 0 {
					emit(i, end, "<UUID>")
					i = end
					continue
				}
				if c == '0' {
					if end := matchHexAddr(trimmed, i); end > 0 {
						emit(i, end, "<HEX>")
						i = end
						continue
					}
				}
				if end := matchDuration(trimmed, i); end > 0 {
					emit(i, end, "<DUR>")
					i = end
					continue
				}
				if !isAnchor {
					if end := matchNumber(trimmed, i); end > 0 {
						emit(i, end, "<NUM>")
						i = end
						continue
					}
				}
			} else if isHexByte(c) {
				if end := matchUUID(trimmed, i); end > 0 {
					emit(i, end, "<UUID>")
					i = end
					continue
				}
			}
		}
		i++
	}
	if !written {
		return trimmed
	}
	if copyStart < n {
		b.WriteString(trimmed[copyStart:])
	}
	return b.String()
}

func isRedundantPeriodicIDs(arr []uint32, start, length int) bool {
	half := length / 2
	for p := 1; p < length; p++ {
		matches := true
		for j := p; j < length; j++ {
			if arr[start+j] != arr[start+(j%p)] {
				matches = false
				break
			}
		}
		if !matches {
			continue
		}
		if p <= half {
			return true
		}
		if start+length < len(arr) && arr[start+length] == arr[start+(length%p)] {
			return true
		}
	}
	return false
}

// CollapseRepetitiveLogTemplates mirrors upstream collapseRepetitiveLogTemplates:
//  1. Multi-line block self-repeat folding (2..10 lines, occurrences >= 3).
//  2. Non-contiguous single-line template clustering (occurrences >= 4).
//  3. Protects unique failure anchors, test totals, and TAP directives.
//  4. Anti-bloat guard: applies only when UTF-8 bytes strictly decrease and
//     either saves >= 128 B or folds >= 3 redundant items.
func CollapseRepetitiveLogTemplates(text string) TemplateFoldResult {
	const (
		safeMinBlock      = 2
		safeMaxBlock      = 10
		safeMinBlockCount = 3
		safeMinLineCount  = 4
		safeMinSavedBytes = 128
		safeMinFolded     = 3
	)
	if text == "" {
		return TemplateFoldResult{}
	}
	normalized := text
	if strings.ContainsRune(normalized, '\r') {
		normalized = strings.ReplaceAll(normalized, "\r\n", "\n")
		normalized = strings.ReplaceAll(normalized, "\r", "\n")
	}
	rawBytes := len(normalized)
	empty := TemplateFoldResult{
		Folded:      false,
		Text:        text,
		RawBytes:    rawBytes,
		FoldedBytes: rawBytes,
	}
	rawLines := strings.Split(normalized, "\n")
	n := len(rawLines)
	minLines := safeMinLineCount
	if prod := safeMinBlock * safeMinBlockCount; prod < minLines {
		minLines = prod
	}
	if n < minLines {
		return empty
	}

	isTotal := make([]bool, n)
	normIDs := make([]uint32, n)
	idMap := make(map[string]uint32, n/4+16)
	idFreq := make([]int, 1, n/4+16)
	nextID := uint32(1)

	for i, raw := range rawLines {
		total := (hasTestTotalPrefix(raw) && testTotalLineRE.MatchString(raw)) || IsTapDirectiveResultLine(raw)
		anchor := !total && IsFailureAnchorLine(raw, true)
		isTotal[i] = total
		norm := normalizeLogTemplateLine(raw, anchor)
		if norm != "" {
			id, ok := idMap[norm]
			if !ok {
				id = nextID
				nextID++
				idMap[norm] = id
				idFreq = append(idFreq, 0)
			}
			normIDs[i] = id
			if !total {
				idFreq[id]++
			}
		}
	}

	freqLines := 0
	for i := 0; i < n; i++ {
		if !isTotal[i] && normIDs[i] != 0 && idFreq[normIDs[i]] >= safeMinBlockCount {
			freqLines++
		}
	}

	// Pass 1: Multi-line block self-repeat folding (longest non-periodic 2..10 line blocks first)
	blockAction := make([]uint8, n)
	blockMarkerAfter := make(map[int]string)
	blockGroupsFolded := 0
	blockSuppressedOccurrences := 0
	blockSuppressedLines := 0

	type blockKey struct {
		n   uint8
		ids [safeMaxBlock]uint32
	}
	type blockBucket struct {
		starts  []int
		lastEnd int
	}

	if freqLines >= safeMinBlock*safeMinBlockCount {
		for L := safeMaxBlock; L >= safeMinBlock; L-- {
			buckets := make(map[blockKey]*blockBucket)
			for i := 0; i <= n-L; i++ {
				if blockAction[i] != 0 {
					continue
				}
				headID := normIDs[i]
				if headID == 0 || idFreq[headID] < safeMinBlockCount {
					continue
				}
				tailID := normIDs[i+L-1]
				if tailID == 0 || idFreq[tailID] < safeMinBlockCount {
					continue
				}
				valid := true
				nonEmptyCount := 0
				var key blockKey
				key.n = uint8(L)
				for j := 0; j < L; j++ {
					idx := i + j
					if blockAction[idx] != 0 || isTotal[idx] {
						valid = false
						break
					}
					id := normIDs[idx]
					if id != 0 {
						if idFreq[id] < safeMinBlockCount {
							valid = false
							break
						}
						nonEmptyCount++
					}
					key.ids[j] = id
				}
				if !valid || nonEmptyCount < 2 {
					continue
				}
				if isRedundantPeriodicIDs(normIDs, i, L) {
					continue
				}

				b := buckets[key]
				if b == nil {
					buckets[key] = &blockBucket{starts: []int{i}, lastEnd: i + L}
				} else if i >= b.lastEnd {
					b.starts = append(b.starts, i)
					b.lastEnd = i + L
				}
			}

			var winners [][]int
			for _, b := range buckets {
				if len(b.starts) >= safeMinBlockCount {
					winners = append(winners, b.starts)
				}
			}
			if len(winners) == 0 {
				continue
			}
			sort.Slice(winners, func(a, b int) bool {
				if len(winners[a]) != len(winners[b]) {
					return len(winners[a]) > len(winners[b])
				}
				return winners[a][0] < winners[b][0]
			})

			for _, starts := range winners {
				var validStarts []int
				for _, s := range starts {
					free := true
					for j := 0; j < L; j++ {
						if blockAction[s+j] != 0 {
							free = false
							break
						}
					}
					if free {
						validStarts = append(validStarts, s)
					}
				}
				if len(validStarts) < safeMinBlockCount {
					continue
				}

				firstStart := validStarts[0]
				lastStart := validStarts[len(validStarts)-1]
				for j := 0; j < L; j++ {
					blockAction[firstStart+j] = 1
				}
				for k := 1; k < len(validStarts); k++ {
					st := validStarts[k]
					for j := 0; j < L; j++ {
						blockAction[st+j] = 2
					}
				}

				lastDiffHint := ""
				for j := 0; j < L; j++ {
					aLine := rawLines[firstStart+j]
					bLine := rawLines[lastStart+j]
					if aLine != bLine {
						cleanDiff := collapseASCIIWhitespace(strings.TrimSpace(bLine))
						runes := []rune(cleanDiff)
						if len(runes) > 110 {
							lastDiffHint = string(runes[:107]) + "..."
						} else {
							lastDiffHint = cleanDiff
						}
						break
					}
				}
				marker := fmt.Sprintf("... [similar block repeated ×%d total]", len(validStarts))
				if lastDiffHint != "" {
					marker = fmt.Sprintf("... [similar block repeated ×%d total; last: %s]", len(validStarts), lastDiffHint)
				}
				blockMarkerAfter[firstStart+L-1] = marker
				blockGroupsFolded++
				blockSuppressedOccurrences += len(validStarts) - 1
				blockSuppressedLines += (len(validStarts) - 1) * L
			}
		}
	}

	type stageItem struct {
		raw     string
		normID  uint32
		isTotal bool
		locked  bool
	}
	stage1 := make([]stageItem, 0, n)
	hasBlockMarkers := len(blockMarkerAfter) > 0
	prevSuppressed := false
	for i := 0; i < n; i++ {
		act := blockAction[i]
		if act == 2 {
			prevSuppressed = true
			continue
		}
		if prevSuppressed && strings.TrimSpace(rawLines[i]) == "" {
			prevSuppressed = false
			continue
		}
		prevSuppressed = false
		stage1 = append(stage1, stageItem{
			raw:     rawLines[i],
			normID:  normIDs[i],
			isTotal: isTotal[i],
			locked:  act == 1,
		})
		if hasBlockMarkers {
			if marker, ok := blockMarkerAfter[i]; ok {
				stage1 = append(stage1, stageItem{
					raw:    marker,
					locked: true,
				})
			}
		}
	}

	// Pass 2: Non-contiguous single-line template clustering (occurrences >= safeMinLineCount)
	tplBuckets := make(map[uint32][]int)
	var tplOrder []uint32
	for i, item := range stage1 {
		if item.locked || item.isTotal || item.normID == 0 || idFreq[item.normID] < safeMinLineCount {
			continue
		}
		if _, exists := tplBuckets[item.normID]; !exists {
			tplOrder = append(tplOrder, item.normID)
		}
		tplBuckets[item.normID] = append(tplBuckets[item.normID], i)
	}

	suppressIdx := make([]bool, len(stage1))
	insertAfter := make(map[int][]string)
	insertBefore := make(map[int][]string)
	lineGroupsFolded := 0
	singleLinesSuppressed := 0

	for _, key := range tplOrder {
		idxs := tplBuckets[key]
		if len(idxs) < safeMinLineCount {
			continue
		}
		firstIdx := idxs[0]
		lastIdx := idxs[len(idxs)-1]
		keepLast := stage1[lastIdx].raw != stage1[firstIdx].raw
		keptCount := 1
		if keepLast {
			keptCount = 2
		}
		foldedInGroup := len(idxs) - keptCount
		if foldedInGroup <= 0 {
			continue
		}

		for k := 1; k < len(idxs); k++ {
			idx := idxs[k]
			if keepLast && idx == lastIdx {
				continue
			}
			suppressIdx[idx] = true
		}
		marker := fmt.Sprintf("... [×%d similar lines folded]", foldedInGroup)
		if keepLast {
			insertBefore[lastIdx] = append(insertBefore[lastIdx], marker)
		} else {
			insertAfter[firstIdx] = append(insertAfter[firstIdx], marker)
		}
		lineGroupsFolded++
		singleLinesSuppressed += foldedInGroup
	}

	totalFoldedItems := blockSuppressedOccurrences + singleLinesSuppressed
	totalFoldedLines := blockSuppressedLines + singleLinesSuppressed
	if totalFoldedItems == 0 {
		return empty
	}

	hasBefore := len(insertBefore) > 0
	hasAfter := len(insertAfter) > 0
	outLines := make([]string, 0, len(stage1))
	for i, item := range stage1 {
		if suppressIdx[i] {
			continue
		}
		if hasBefore {
			if pre := insertBefore[i]; len(pre) > 0 {
				outLines = append(outLines, pre...)
			}
		}
		outLines = append(outLines, item.raw)
		if hasAfter {
			if post := insertAfter[i]; len(post) > 0 {
				outLines = append(outLines, post...)
			}
		}
	}

	candidate := strings.Join(outLines, "\n")
	foldedBytes := len(candidate)
	savedBytes := rawBytes - foldedBytes
	if !(foldedBytes < rawBytes && (savedBytes >= safeMinSavedBytes || totalFoldedItems >= safeMinFolded)) {
		return empty
	}

	return TemplateFoldResult{
		Folded:            true,
		Text:              candidate,
		RawBytes:          rawBytes,
		FoldedBytes:       foldedBytes,
		SavedBytes:        savedBytes,
		BlockGroupsFolded: blockGroupsFolded,
		LineGroupsFolded:  lineGroupsFolded,
		FoldedLines:       totalFoldedLines,
	}
}
