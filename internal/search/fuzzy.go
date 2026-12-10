package search

import (
	"sort"
	"strings"
	"unicode/utf8"

	"agy-dart/internal/index"
)

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] > 127 {
			return false
		}
	}
	return true
}

func asciiLower(s string) string {
	hasUpper := false
	for i := 0; i < len(s); i++ {
		if s[i] >= 'A' && s[i] <= 'Z' {
			hasUpper = true
			break
		}
	}
	if !hasUpper {
		return s
	}
	b := make([]byte, len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		b[i] = c
	}
	return string(b)
}

func findContiguousRunes(haystack, needle []rune) int {
	if len(needle) == 0 {
		return 0
	}
	if len(needle) > len(haystack) {
		return -1
	}
	limit := len(haystack) - len(needle)
	for i := 0; i <= limit; i++ {
		match := true
		for j := 0; j < len(needle); j++ {
			if haystack[i+j] != needle[j] {
				match = false
				break
			}
		}
		if match {
			return i
		}
	}
	return -1
}

func subsequenceCost(needle, haystack string) (int, bool) {
	if needle == "" {
		return 2147483647, true
	}
	if isASCII(needle) && isASCII(haystack) {
		q := asciiLower(needle)
		h := asciiLower(haystack)
		if idx := strings.Index(h, q); idx >= 0 {
			if idx == 0 {
				return -100, true
			}
			gap := idx
			if gap > 25 {
				gap = 25
			}
			return -60 + gap, true
		}
		cursor := 0
		first := -1
		last := -1
		for i := 0; i < len(q); i++ {
			target := q[i]
			for cursor < len(h) && h[cursor] != target {
				cursor++
			}
			if cursor == len(h) {
				return 0, false
			}
			if first < 0 {
				first = cursor
			}
			last = cursor
			cursor++
		}
		cost := last - first + 1 - len(q)
		if cost < 0 {
			cost = 0
		}
		if first == 0 {
			cost -= 20
		}
		return cost, true
	}

	qRunes := []rune(strings.ToLower(needle))
	hRunes := []rune(strings.ToLower(haystack))
	if !utf8.ValidString(needle) || !utf8.ValidString(haystack) {
		return 0, false
	}
	if idx := findContiguousRunes(hRunes, qRunes); idx >= 0 {
		if idx == 0 {
			return -100, true
		}
		gap := idx
		if gap > 25 {
			gap = 25
		}
		return -60 + gap, true
	}
	cursor := 0
	first := -1
	last := -1
	for _, ch := range qRunes {
		for cursor < len(hRunes) && hRunes[cursor] != ch {
			cursor++
		}
		if cursor == len(hRunes) {
			return 0, false
		}
		if first < 0 {
			first = cursor
		}
		last = cursor
		cursor++
	}
	cost := last - first + 1 - len(qRunes)
	if cost < 0 {
		cost = 0
	}
	if first == 0 {
		cost -= 20
	}
	return cost, true
}

func scoreSubsequence(query, target string) int {
	cost, ok := subsequenceCost(query, target)
	if !ok {
		return -1
	}
	s := 1000 - cost
	if s < 1 {
		return 1
	}
	return s
}

func fuzzyQueryTokens(query string) []string {
	trimmed := strings.TrimSpace(strings.ReplaceAll(query, `\`, "/"))
	if trimmed == "" {
		return nil
	}
	return strings.Fields(trimmed)
}

func FuzzyScore(pattern, relPosix string) int {
	tokens := fuzzyQueryTokens(pattern)
	if len(tokens) == 0 {
		return -1
	}
	slashIdx := strings.LastIndexByte(relPosix, '/')
	basename := relPosix
	if slashIdx >= 0 {
		basename = relPosix[slashIdx+1:]
	}
	totalScore := 0
	for _, token := range tokens {
		fullScore := scoreSubsequence(token, relPosix)
		if fullScore < 0 {
			return -1
		}
		baseScore := -1
		if !strings.Contains(token, "/") {
			baseScore = scoreSubsequence(token, basename)
		}
		if baseScore >= 0 && baseScore+45 > fullScore {
			totalScore += baseScore + 45
		} else {
			totalScore += fullScore
		}
		if strings.EqualFold(basename, token) {
			totalScore += 60
		}
	}
	return totalScore
}

func rankFuzzyRecords(files []index.FileRecord, subPrefix string, q Query, maxResults int, engine string) Result {
	type scored struct {
		rel   string
		score int
		mtime int64
	}
	var cands []scored
	for _, rec := range files {
		if q.DenySensitive && rec.Sensitive {
			continue
		}
		if !matchesPathFilter(rec.RelPosix, subPrefix, q) {
			continue
		}
		sc := FuzzyScore(q.Pattern, rec.RelPosix)
		if sc >= 0 {
			cands = append(cands, scored{rel: rec.RelPosix, score: sc, mtime: rec.ModTime})
		}
	}
	sort.Slice(cands, func(i, j int) bool {
		if q.Sort == SortMtime && cands[i].mtime != cands[j].mtime {
			return cands[i].mtime > cands[j].mtime
		}
		if cands[i].score != cands[j].score {
			return cands[i].score > cands[j].score
		}
		if len(cands[i].rel) != len(cands[j].rel) {
			return len(cands[i].rel) < len(cands[j].rel)
		}
		return cands[i].rel < cands[j].rel
	})
	res := Result{Engine: engine}
	if len(cands) > maxResults {
		cands = cands[:maxResults]
		res.Truncated = true
	}
	for _, c := range cands {
		res.Files = append(res.Files, FileMatch{File: c.rel, Count: c.score})
	}
	res.TotalMatches = len(res.Files)
	return res
}
