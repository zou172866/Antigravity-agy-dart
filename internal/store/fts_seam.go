package store

import (
	"agy-dart/internal/lazyre"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"math"
	"strings"

	"agy-dart/internal/utf8cap"
)

var (
	seamShortCJKRE   = lazyre.New(`^[\x{3040}-\x{30ff}\x{3400}-\x{9fff}\x{ac00}-\x{d7af}\x{f900}-\x{faff}]{2,4}$`)
	seamSingleWordRE = lazyre.New(`^[\p{L}\p{N}_-]{5,128}$`)
)

func isWordSafeSep(b byte) bool {
	if b >= 128 {
		return false
	}
	if (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_' || b == '-' {
		return false
	}
	return true
}

// wordSafeCut adjusts a UTF-8 byte boundary cut backward up to min(256, 25%) bytes
// to avoid splitting an ASCII identifier across chunks.
func wordSafeCut(s string, cut int) int {
	if cut <= 0 || cut >= len(s) {
		return cut
	}
	if isWordSafeSep(s[cut]) || isWordSafeSep(s[cut-1]) {
		return cut
	}
	floor := cut - 256
	if pct := int(math.Ceil(float64(cut) * 0.75)); pct > floor {
		floor = pct
	}
	if floor < 1 {
		floor = 1
	}
	for i := cut - 1; i >= floor; i-- {
		if isWordSafeSep(s[i]) {
			return i + 1
		}
	}
	return cut
}

type trigramScopeInfo struct {
	filters      []string
	params       []any
	singleSource bool
}

type seamChunk struct {
	ord   int
	title string
	body  string
}

type seamSourceMeta struct {
	id          string
	chunkCount  int
	bytesTotal  int
	contentHash string
}

func sha256HexString(s string) string {
	h := sha256.New()
	_, _ = io.WriteString(h, s)
	return hex.EncodeToString(h.Sum(nil))
}

func reconstructWithJoins(bodies []string, joins []bool, nl string) string {
	var b strings.Builder
	for i, body := range bodies {
		if i > 0 {
			if !joins[i-1] {
				b.WriteString(nl)
			}
		}
		b.WriteString(body)
	}
	return b.String()
}

func matchesSourceHash(text string, meta seamSourceMeta) bool {
	return len(text) == meta.bytesTotal && sha256HexString(text) == meta.contentHash
}

// verifiedLineJoins determines which adjacent chunks are continuations of a
// single oversized line (as opposed to separated by a real newline) and verifies
// the exact reconstruction against the source's content_hash.
func verifiedLineJoins(chunks []seamChunk, meta seamSourceMeta) []bool {
	if len(chunks) < 2 || meta.contentHash == "" || meta.bytesTotal <= 0 {
		return nil
	}
	bodies := make([]string, len(chunks))
	for i, ch := range chunks {
		bodies[i] = ch.body
	}
	joins := make([]bool, len(chunks)-1)
	if matchesSourceHash(strings.Join(bodies, ""), meta) {
		for i := range joins {
			joins[i] = true
		}
		return joins
	}
	for i := 0; i < len(chunks)-1; i++ {
		left, right := bodies[i], bodies[i+1]
		if strings.Contains(left, "\n") || strings.Contains(right, "\n") {
			continue
		}
		pair := left + right
		if len(pair) <= MaxChunkBytes {
			continue
		}
		cut := len(utf8cap.Truncate(pair, MaxChunkBytes))
		if len(left) == cut || len(left) == wordSafeCut(pair, cut) {
			joins[i] = true
		}
	}
	check := func(cand []bool) bool {
		lf := reconstructWithJoins(bodies, cand, "\n")
		if matchesSourceHash(lf, meta) || matchesSourceHash(lf+"\n", meta) {
			return true
		}
		crlf := reconstructWithJoins(bodies, cand, "\r\n")
		return matchesSourceHash(crlf, meta) || matchesSourceHash(crlf+"\r\n", meta)
	}
	if check(joins) {
		return joins
	}
	// Up to 8 single-boundary flips (right-to-left) for a line that ended on an exact block boundary.
	flips := 0
	for i := len(joins) - 1; i >= 0 && flips < 8; i-- {
		if !joins[i] {
			continue
		}
		flips++
		joins[i] = false
		if check(joins) {
			return joins
		}
		joins[i] = true
	}
	return nil
}

func seamSliceRunes(s string, count int, fromEnd bool) string {
	if count <= 0 || s == "" {
		return ""
	}
	rs := []rune(s)
	if len(rs) <= count {
		return s
	}
	if fromEnd {
		return string(rs[len(rs)-count:])
	}
	return string(rs[:count])
}

func (q Q) splitWordHits(query string, scope *trigramScopeInfo, skipHits, maxHits int) (SearchResult, error) {
	empty := SearchResult{Hits: []Hit{}, Offset: skipHits, Limit: maxHits}
	word := strings.TrimSpace(query)
	isCJK := seamShortCJKRE.MatchString(word)
	if !isCJK && !seamSingleWordRE.MatchString(word) {
		return empty, nil
	}
	wordRunes := []rune(word)
	if len(wordRunes) < 2 {
		return empty, nil
	}
	lowWord := strings.ToLower(word)

	var conds []string
	var params []any
	conds = append(conds, "c.ord = 0")
	conds = append(conds, fmt.Sprintf("s.chunk_count BETWEEN 2 AND 256 AND s.bytes_total <= %d", 256*MaxChunkBytes))
	conds = append(conds, scope.filters...)
	params = append(params, scope.params...)

	candLimit := 128
	if scope.singleSource {
		candLimit = 1
	}
	params = append(params, candLimit)

	sqlText := fmt.Sprintf(`
		SELECT s.id, s.chunk_count, s.bytes_total, COALESCE(s.content_hash, '')
		FROM chunks_tri c
		JOIN sources s ON s.id = c.source_id AND s.session_id = c.session_id
		WHERE %s
		ORDER BY c.rowid DESC
		LIMIT ?
	`, strings.Join(conds, " AND "))

	rows, err := q.qe.Query(sqlText, params...)
	if err != nil {
		return empty, err
	}
	var cands []seamSourceMeta
	seenSrc := make(map[string]bool)
	for rows.Next() {
		var m seamSourceMeta
		if sErr := rows.Scan(&m.id, &m.chunkCount, &m.bytesTotal, &m.contentHash); sErr != nil {
			_ = rows.Close()
			return empty, sErr
		}
		if !seenSrc[m.id] {
			seenSrc[m.id] = true
			cands = append(cands, m)
		}
	}
	if rErr := rows.Err(); rErr != nil {
		_ = rows.Close()
		return empty, rErr
	}
	_ = rows.Close()

	chunkBudget := 256
	var allHits []Hit
	for _, meta := range cands {
		if chunkBudget <= 0 || meta.chunkCount > chunkBudget {
			continue
		}
		cRows, err := q.qe.Query(
			"SELECT ord, title, body FROM chunks WHERE source_id = ? ORDER BY ord ASC",
			meta.id,
		)
		if err != nil {
			return empty, err
		}
		var chunks []seamChunk
		for cRows.Next() {
			var ch seamChunk
			if sErr := cRows.Scan(&ch.ord, &ch.title, &ch.body); sErr != nil {
				_ = cRows.Close()
				return empty, sErr
			}
			chunks = append(chunks, ch)
		}
		if rErr := cRows.Err(); rErr != nil {
			_ = cRows.Close()
			return empty, rErr
		}
		_ = cRows.Close()
		chunkBudget -= len(chunks)
		if len(chunks) < 2 {
			continue
		}

		// Fast seam check before running sha256 verification.
		seamNeed := len(wordRunes) - 1
		var candidateSeams []int
		for i := 0; i < len(chunks)-1; i++ {
			leftTail := seamSliceRunes(chunks[i].body, seamNeed, true)
			rightHead := seamSliceRunes(chunks[i+1].body, seamNeed, false)
			seamText := leftTail + rightHead
			if isCJK {
				if strings.Contains(seamText, word) {
					candidateSeams = append(candidateSeams, i)
				}
			} else {
				if strings.Contains(strings.ToLower(seamText), lowWord) {
					candidateSeams = append(candidateSeams, i)
				}
			}
		}
		if len(candidateSeams) == 0 {
			continue
		}
		joins := verifiedLineJoins(chunks, meta)
		if joins == nil {
			continue
		}
		for _, idx := range candidateSeams {
			if idx >= len(joins) || !joins[idx] {
				continue
			}
			// Build a contextual snippet around the seam.
			leftSnippet := seamSliceRunes(chunks[idx].body, 120, true)
			rightSnippet := seamSliceRunes(chunks[idx+1].body, 120, false)
			snippet := utf8cap.Truncate(strings.TrimSpace(leftSnippet+rightSnippet), SnippetMaxBytes)
			title := chunks[idx].title
			if title == "" {
				title = meta.id
			}
			allHits = append(allHits, Hit{
				SourceID: meta.id,
				Ord:      chunks[idx].ord,
				Title:    title,
				RRFScore: 0.01,
				Matches:  1,
				Snippet:  snippet,
			})
		}
	}

	total := len(allHits)
	if skipHits >= total {
		return SearchResult{Hits: []Hit{}, TotalMatches: total, Offset: skipHits, Limit: maxHits}, nil
	}
	end := skipHits + maxHits
	if end > total {
		end = total
	}
	page := allHits[skipHits:end]
	return SearchResult{
		Hits:         page,
		TotalMatches: total,
		Returned:     len(page),
		Offset:       skipHits,
		Limit:        maxHits,
	}, nil
}
