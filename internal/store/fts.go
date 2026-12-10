package store

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"agy-dart/internal/identity"
	"agy-dart/internal/utf8cap"
)

var sourceCounter atomic.Int64

var (
	porterQueryTokRE  = regexp.MustCompile(`[a-zA-Z0-9_\x{0080}-\x{ffff}]+`)
	triQueryTokRE     = regexp.MustCompile(`[a-zA-Z0-9_\x{0080}-\x{ffff}]{3,}`)
	shortCJKExtractRE = regexp.MustCompile(`[a-zA-Z0-9_]+(?:-[a-zA-Z0-9_]+)*|[\x{3040}-\x{30ff}\x{3400}-\x{9fff}\x{ac00}-\x{d7af}\x{f900}-\x{faff}]+`)
	shortCJKExactRE   = regexp.MustCompile(`^[\x{3040}-\x{30ff}\x{3400}-\x{9fff}\x{ac00}-\x{d7af}\x{f900}-\x{faff}]{2}$`)
	mdHeadingSignalRE = regexp.MustCompile(`(?m)^#{1,6}\s+\S`)
	mdExtRE           = regexp.MustCompile(`(?i)\.(?:md|mdx|markdown|mdown|mkd)$`)
	mdFenceRE         = regexp.MustCompile("^(\\s*)(`{3,}|~{3,})(.*)$")
	snippetTokenRE    = regexp.MustCompile(`[a-zA-Z0-9_]+(?:-[a-zA-Z0-9_]+)*|[\x{3040}-\x{30ff}\x{3400}-\x{9fff}\x{ac00}-\x{d7af}\x{f900}-\x{faff}]{2,}`)
)

type Chunk struct {
	Ord   int    `json:"ord"`
	Title string `json:"title"`
	Body  string `json:"body"`
}

type IndexInput struct {
	SessionID  identity.SessionID
	Worktree   string
	Agent      string
	Kind       string
	Label      string
	Content    string
	SourceID   string
	IsMarkdown *bool
	Dedup      bool
}

type SourceRef struct {
	SourceID     string `json:"sourceId"`
	BytesTotal   int    `json:"bytesTotal"`
	ChunkCount   int    `json:"chunkCount"`
	Label        string `json:"label"`
	ContentHash  string `json:"contentHash"`
	Deduplicated bool   `json:"deduplicated"`
}

type SearchQuery struct {
	Queries       []string
	SourceID      string
	SessionID     identity.SessionID
	Worktree      string
	Scope         string
	Limit         int
	Offset        int
	IncludeMemory *bool
	SinceTs       int64
}

type Hit struct {
	SourceID string  `json:"sourceId"`
	Ord      int     `json:"ord"`
	Title    string  `json:"title"`
	RRFScore float64 `json:"rrfScore"`
	Matches  int     `json:"matches"`
	Snippet  string  `json:"snippet"`
}

type SearchResult struct {
	Hits                []Hit  `json:"hits"`
	TotalMatches        int    `json:"totalMatches"`
	Returned            int    `json:"returned"`
	Offset              int    `json:"offset"`
	Limit               int    `json:"limit"`
	HasTruncatedSnippet bool   `json:"hasTruncatedSnippets"`
	TruncatedHits       []bool `json:"truncatedHits"`
}

type ChunkWindowQuery struct {
	SourceID      string
	Ord           int
	Around        int
	SessionID     identity.SessionID
	Worktree      string
	Scope         string
	IncludeMemory *bool
}

type ChunkWindowResult struct {
	SourceID   string  `json:"sourceId"`
	Label      string  `json:"label"`
	Kind       string  `json:"kind"`
	ChunkCount int     `json:"chunkCount"`
	Ord        int     `json:"ord"`
	StartOrd   int     `json:"startOrd"`
	EndOrd     int     `json:"endOrd"`
	HasPrev    bool    `json:"hasPrev"`
	HasNext    bool    `json:"hasNext"`
	Chunks     []Chunk `json:"chunks"`
}

type SourceSummary struct {
	ID         string `json:"id"`
	Label      string `json:"label"`
	Kind       string `json:"kind"`
	BytesTotal int    `json:"bytesTotal"`
	ChunkCount int    `json:"chunkCount"`
	CreatedAt  string `json:"createdAt"`
}

type Event struct {
	SessionID        identity.SessionID
	Worktree         string
	Agent            string
	Kind             string
	Tool             string
	Key              string
	Path             string
	OK               bool
	ExitCode         *int
	Bytes            int
	Body             string
	Turn             int
	SandboxBytes     int
	ReturnedBytes    int
	ExecutionReceipt string
	SourceID         string
	ClaimFingerprint string
	ClaimedConv      string
}

type EventRow struct {
	Seq              int64  `json:"seq"`
	SessionID        string `json:"sessionId"`
	Worktree         string `json:"worktree"`
	Agent            string `json:"agent"`
	Kind             string `json:"kind"`
	Tool             string `json:"tool,omitempty"`
	Key              string `json:"key,omitempty"`
	Path             string `json:"path,omitempty"`
	OK               bool   `json:"ok"`
	ExitCode         *int   `json:"exitCode,omitempty"`
	Bytes            int    `json:"bytes"`
	Body             string `json:"body,omitempty"`
	Turn             int    `json:"turn"`
	SandboxBytes     int    `json:"sandboxBytes"`
	ReturnedBytes    int    `json:"returnedBytes"`
	ExecutionReceipt string `json:"executionReceipt,omitempty"`
	SourceID         string `json:"sourceId,omitempty"`
	CreatedAt        string `json:"createdAt"`
}

func ChunkContentDetailed(text string, maxBytes int, label string, isMarkdown *bool) []Chunk {
	if text == "" {
		return nil
	}
	if maxBytes <= 0 {
		maxBytes = MaxChunkBytes
	}
	normalized := strings.ReplaceAll(text, "\r\n", "\n")
	useMD := false
	if isMarkdown != nil {
		useMD = *isMarkdown
	} else {
		useMD = isMarkdownContent(normalized, label)
	}
	lines := strings.Split(normalized, "\n")

	if !useMD {
		title := label
		if title == "" {
			title = "untitled"
		}
		var out []Chunk
		var cur []string
		curBytes := 0
		for _, line := range lines {
			lineBytes := len(line) + 1
			if lineBytes > maxBytes {
				if len(cur) > 0 {
					out = append(out, Chunk{Ord: len(out), Title: title, Body: strings.Join(cur, "\n")})
					cur = nil
					curBytes = 0
				}
				for _, part := range splitOversizedLine(line, maxBytes) {
					out = append(out, Chunk{Ord: len(out), Title: title, Body: part})
				}
				continue
			}
			if curBytes+lineBytes > maxBytes && len(cur) > 0 {
				out = append(out, Chunk{Ord: len(out), Title: title, Body: strings.Join(cur, "\n")})
				cur = []string{line}
				curBytes = lineBytes
			} else {
				cur = append(cur, line)
				curBytes += lineBytes
			}
		}
		if len(cur) > 0 {
			out = append(out, Chunk{Ord: len(out), Title: title, Body: strings.Join(cur, "\n")})
		}
		return out
	}

	type heading struct {
		level int
		text  string
	}
	var chunks []Chunk
	var stack []heading
	var curLines []string
	var curInFence []bool
	curBytes := 0
	curHeadingPath := ""
	inFence := false
	var fenceChar byte
	fenceLen := 0

	formatTitle := func(hPath string) string {
		if label != "" && hPath != "" {
			return label + " :: " + hPath
		}
		if hPath != "" {
			return hPath
		}
		if label != "" {
			return label
		}
		return "untitled"
	}

	headingPathStr := func() string {
		if len(stack) == 0 {
			return ""
		}
		parts := make([]string, len(stack))
		for i, h := range stack {
			parts[i] = h.text
		}
		return strings.Join(parts, " > ")
	}

	flush := func() {
		if len(curLines) == 0 {
			return
		}
		body := strings.TrimRight(strings.Join(curLines, "\n"), " \t\r\n")
		if body != "" {
			chunks = append(chunks, Chunk{Ord: len(chunks), Title: formatTitle(curHeadingPath), Body: body})
		}
		curLines = nil
		curInFence = nil
		curBytes = 0
	}

	for _, line := range lines {
		if len(line) <= 1024 {
			if m := mdFenceRE.FindStringSubmatch(line); len(m) == 4 {
				marker := m[2]
				rest := m[3]
				if !inFence {
					if marker[0] == '~' || !strings.Contains(rest, "`") {
						inFence = true
						fenceChar = marker[0]
						fenceLen = len(marker)
					}
				} else if marker[0] == fenceChar && len(marker) >= fenceLen && strings.TrimSpace(rest) == "" {
					inFence = false
					fenceChar = 0
					fenceLen = 0
				}
			}
		}

		if !inFence {
			if lvl, hText, ok := parseMarkdownHeading(line); ok {
				prevLvl := 0
				if len(stack) > 0 {
					prevLvl = stack[len(stack)-1].level
				}
				isSiblingOrAscent := prevLvl > 0 && lvl <= prevLvl
				childThreshold := maxBytes / 5
				if childThreshold > 512 {
					childThreshold = 512
				}
				if len(curLines) > 0 && (isSiblingOrAscent || curBytes >= childThreshold) {
					flush()
				}
				for len(stack) > 0 && stack[len(stack)-1].level >= lvl {
					stack = stack[:len(stack)-1]
				}
				stack = append(stack, heading{level: lvl, text: hText})
				curHeadingPath = headingPathStr()
			}
		}

		lineBytes := len(line) + 1
		if lineBytes > maxBytes {
			flush()
			for _, part := range splitOversizedLine(line, maxBytes) {
				chunks = append(chunks, Chunk{Ord: len(chunks), Title: formatTitle(curHeadingPath), Body: part})
			}
			continue
		}

		if curBytes+lineBytes > maxBytes && len(curLines) > 0 {
			splitIdx := -1
			if !inFence {
				for k := len(curLines) - 1; k >= len(curLines)/2; k-- {
					if !curInFence[k] && strings.TrimSpace(curLines[k]) == "" {
						splitIdx = k
						break
					}
				}
			}
			if splitIdx > 0 {
				head := strings.TrimRight(strings.Join(curLines[:splitIdx], "\n"), " \t\r\n")
				if head != "" {
					chunks = append(chunks, Chunk{Ord: len(chunks), Title: formatTitle(curHeadingPath), Body: head})
				}
				tail := append([]string{}, curLines[splitIdx+1:]...)
				tailFence := append([]bool{}, curInFence[splitIdx+1:]...)
				tailPlus := append(append([]string{}, tail...), line)
				tailPlusBytes := len(strings.Join(tailPlus, "\n")) + 1
				if tailPlusBytes <= maxBytes {
					curLines = tailPlus
					curInFence = append(tailFence, inFence)
					curBytes = tailPlusBytes
				} else {
					tailBody := strings.TrimRight(strings.Join(tail, "\n"), " \t\r\n")
					if tailBody != "" {
						chunks = append(chunks, Chunk{Ord: len(chunks), Title: formatTitle(curHeadingPath), Body: tailBody})
					}
					curHeadingPath = headingPathStr()
					curLines = []string{line}
					curInFence = []bool{inFence}
					curBytes = lineBytes
				}
			} else {
				flush()
				curHeadingPath = headingPathStr()
				curLines = []string{line}
				curInFence = []bool{inFence}
				curBytes = lineBytes
			}
		} else {
			if len(curLines) == 0 {
				curHeadingPath = headingPathStr()
			}
			curLines = append(curLines, line)
			curInFence = append(curInFence, inFence)
			curBytes += lineBytes
		}
	}

	flush()
	return chunks
}

func isMarkdownContent(text, label string) bool {
	if mdExtRE.MatchString(strings.TrimSpace(label)) {
		return true
	}
	return len(mdHeadingSignalRE.FindAllString(text, 2)) >= 2
}

func parseMarkdownHeading(line string) (int, string, bool) {
	if len(line) == 0 || len(line) > 1024 || line[0] != '#' {
		return 0, "", false
	}
	hashes := 0
	for hashes < len(line) && hashes <= 6 && line[hashes] == '#' {
		hashes++
	}
	if hashes < 1 || hashes > 6 || hashes >= len(line) {
		return 0, "", false
	}
	if line[hashes] != ' ' && line[hashes] != '\t' {
		return 0, "", false
	}
	text := strings.TrimSpace(line[hashes+1:])
	if text == "" {
		return 0, "", false
	}
	trimmedRight := strings.TrimRight(text, "#")
	if len(trimmedRight) < len(text) && (trimmedRight == "" || trimmedRight[len(trimmedRight)-1] == ' ' || trimmedRight[len(trimmedRight)-1] == '\t') {
		text = strings.TrimSpace(trimmedRight)
	}
	if text == "" {
		return 0, "", false
	}
	return hashes, text, true
}

func splitOversizedLine(line string, maxBytes int) []string {
	if maxBytes <= 0 {
		maxBytes = 1
	}
	var parts []string
	rem := line
	for len(rem) > maxBytes {
		part := utf8cap.Truncate(rem, maxBytes)
		if part == "" {
			_, size := utf8.DecodeRuneInString(rem)
			if size <= 0 {
				break
			}
			part = rem[:size]
		}
		parts = append(parts, part)
		rem = rem[len(part):]
	}
	if len(rem) > 0 {
		parts = append(parts, rem)
	}
	return parts
}

func normalizeWorktreeForMatch(p string) string {
	trimmed := strings.TrimSpace(p)
	if trimmed == "" {
		return ""
	}
	if runtime.GOOS == "windows" {
		stripped := strings.TrimRight(trimmed, "/\\")
		stripped = strings.ReplaceAll(stripped, "\\", "/")
		return strings.ToLower(stripped)
	}
	stripped := strings.TrimRight(trimmed, "/")
	if stripped == "" && strings.HasPrefix(trimmed, "/") {
		return "/"
	}
	return stripped
}

func worktreeMatchSQL(col string) string {
	if runtime.GOOS == "windows" {
		return fmt.Sprintf("lower(replace(rtrim(%s, '/\\'), '\\', '/')) = ?", col)
	}
	return fmt.Sprintf("(CASE WHEN rtrim(%s, '/') = '' AND %s != '' THEN '/' ELSE rtrim(%s, '/') END) = ?", col, col, col)
}

func computeWorkspaceMemorySessionIDs(worktree string) []string {
	trimmed := strings.TrimSpace(worktree)
	if trimmed == "" {
		return nil
	}
	seen := make(map[string]bool)
	var out []string
	addPath := func(p string) {
		if p == "" {
			return
		}
		norm := p
		if runtime.GOOS == "windows" {
			norm = strings.ToLower(p)
		}
		sum := sha256.Sum256([]byte(norm))
		id := "memory:" + hex.EncodeToString(sum[:])[:12]
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	if abs, err := filepath.Abs(trimmed); err == nil {
		addPath(abs)
		if real, err := filepath.EvalSymlinks(abs); err == nil {
			addPath(real)
		}
	} else {
		addPath(trimmed)
	}
	return out
}

func (q Q) IndexContent(in IndexInput) (SourceRef, error) {
	sid := string(in.SessionID)
	if sid == "" {
		sid = "default"
	}
	wt := strings.TrimSpace(in.Worktree)
	if wt == "" {
		wt = "."
	}
	normWt := normalizeWorktreeForMatch(wt)
	ag := in.Agent
	if ag == "" {
		ag = "antigravity"
	}
	kind := in.Kind
	if kind == "" {
		kind = "content"
	}
	lbl := in.Label
	if lbl == "" {
		lbl = "untitled"
	}

	sum := sha256.Sum256([]byte(in.Content))
	contentHash := hex.EncodeToString(sum[:])
	totalBytes := len(in.Content)
	now := time.Now().UnixMilli()

	if in.Dedup && in.SourceID == "" && totalBytes > 0 {
		var existing SourceRef
		err := q.qe.QueryRow(
			fmt.Sprintf(`
				SELECT id, label, bytes_total, chunk_count
				FROM sources
				WHERE session_id = ? AND %s AND content_hash = ?
				ORDER BY accessed_ts DESC
				LIMIT 1
			`, worktreeMatchSQL("worktree")),
			sid, normWt, contentHash,
		).Scan(&existing.SourceID, &existing.Label, &existing.BytesTotal, &existing.ChunkCount)
		if err == nil {
			_, _ = q.qe.Exec("UPDATE sources SET accessed_ts = ? WHERE id = ?", now, existing.SourceID)
			existing.ContentHash = contentHash
			existing.Deduplicated = true
			return existing, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return SourceRef{}, err
		}
	}

	isFresh := in.SourceID == ""
	id := in.SourceID
	if id == "" {
		var rb [3]byte
		_, _ = rand.Read(rb[:])
		cnt := sourceCounter.Add(1)
		id = fmt.Sprintf("s_%d_%x_%d", now, rb, cnt)
	}
	isoDate := time.UnixMilli(now).UTC().Format(time.RFC3339Nano)
	chunks := ChunkContentDetailed(in.Content, MaxChunkBytes, lbl, in.IsMarkdown)

	if !isFresh {
		if _, err := q.qe.Exec("DELETE FROM chunks WHERE source_id = ?", id); err != nil {
			return SourceRef{}, err
		}
		if _, err := q.qe.Exec("DELETE FROM chunks_tri WHERE source_id = ?", id); err != nil {
			return SourceRef{}, err
		}
	}

	if _, err := q.qe.Exec(`
		INSERT OR REPLACE INTO sources (
			id, session_id, worktree, agent, kind, label, bytes_total, chunk_count, created_ts, created_at, accessed_ts, content_hash
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, id, sid, wt, ag, kind, lbl, totalBytes, len(chunks), now, isoDate, now, contentHash); err != nil {
		return SourceRef{}, err
	}

	for i, ch := range chunks {
		title := ch.Title
		if title == "" {
			title = lbl
		}
		if _, err := q.qe.Exec(
			"INSERT INTO chunks (source_id, session_id, worktree, agent, ord, body, title) VALUES (?, ?, ?, ?, ?, ?, ?)",
			id, sid, wt, ag, i, ch.Body, title,
		); err != nil {
			return SourceRef{}, err
		}
		if _, err := q.qe.Exec(
			"INSERT INTO chunks_tri (source_id, session_id, ord, body) VALUES (?, ?, ?, ?)",
			id, sid, i, ch.Body,
		); err != nil {
			return SourceRef{}, err
		}
	}

	return SourceRef{
		SourceID:     id,
		BytesTotal:   totalBytes,
		ChunkCount:   len(chunks),
		Label:        lbl,
		ContentHash:  contentHash,
		Deduplicated: false,
	}, nil
}

func sanitizeFtsQuery(query string) string {
	trimmed := strings.TrimSpace(query)
	if trimmed == "" {
		return ""
	}
	var cleaned strings.Builder
	for _, r := range trimmed {
		if r < 0x20 {
			cleaned.WriteByte(' ')
		} else {
			cleaned.WriteRune(r)
		}
	}
	tokens := porterQueryTokRE.FindAllString(cleaned.String(), -1)
	if len(tokens) == 0 {
		return ""
	}
	quoted := make([]string, len(tokens))
	for i, t := range tokens {
		quoted[i] = `"` + strings.ReplaceAll(t, `"`, `""`) + `"`
	}
	return strings.Join(quoted, " ")
}

func sanitizeTrigramQuery(query string) string {
	tokens := triQueryTokRE.FindAllString(query, -1)
	if len(tokens) == 0 {
		return ""
	}
	quoted := make([]string, len(tokens))
	for i, t := range tokens {
		quoted[i] = `"` + strings.ReplaceAll(t, `"`, `""`) + `"`
	}
	return strings.Join(quoted, " ")
}

func extractShortCJKQueryTerms(query string) []string {
	trimmed := strings.TrimSpace(query)
	if trimmed == "" {
		return nil
	}
	raw := shortCJKExtractRE.FindAllString(trimmed, -1)
	if len(raw) == 0 {
		return nil
	}
	hasShortCJK := false
	for _, t := range raw {
		if shortCJKExactRE.MatchString(t) {
			hasShortCJK = true
			break
		}
	}
	if !hasShortCJK {
		return nil
	}
	seen := make(map[string]bool)
	var terms []string
	for _, t := range raw {
		norm := strings.ToLower(t)
		if norm == "" || seen[norm] {
			continue
		}
		seen[norm] = true
		terms = append(terms, norm)
		if len(terms) >= 8 {
			break
		}
	}
	return terms
}

func (q Q) Search(s SearchQuery) (SearchResult, error) {
	maxHits := s.Limit
	if maxHits <= 0 {
		maxHits = 5
	}
	if maxHits > 20 {
		maxHits = 20
	}
	skipHits := s.Offset
	if skipHits < 0 {
		skipHits = 0
	}
	scope := s.Scope
	if scope != "all" && scope != "worktree" {
		scope = "session"
	}
	sid := strings.TrimSpace(string(s.SessionID))
	if sid == "" {
		sid = "default"
	}
	isAnon := sid == "default" || strings.HasPrefix(sid, "workspace:")
	wt := strings.TrimSpace(s.Worktree)
	wtNorm := normalizeWorktreeForMatch(wt)
	allowMemory := s.IncludeMemory == nil || *s.IncludeMemory
	isMemSource := strings.HasPrefix(s.SourceID, "mem:")

	var memSessions []string
	if allowMemory && (s.SourceID == "" || isMemSource) && wt != "" {
		memSessions = computeWorkspaceMemorySessionIDs(wt)
	}

	var rankedStreams []string
	var bindings []any

	type streamSpec struct {
		table    string
		isPorter bool
		sanitize func(string) string
	}
	for _, spec := range []streamSpec{
		{table: "chunks", isPorter: true, sanitize: sanitizeFtsQuery},
		{table: "chunks_tri", isPorter: false, sanitize: sanitizeTrigramQuery},
	} {
		var terms []string
		for _, ql := range s.Queries {
			if tok := spec.sanitize(ql); tok != "" {
				terms = append(terms, tok)
			}
		}
		if len(terms) == 0 {
			continue
		}
		termsJSON, _ := json.Marshal(terms)
		conds := []string{fmt.Sprintf("%s MATCH q.value", spec.table)}
		bindings = append(bindings, string(termsJSON))

		if !allowMemory {
			conds = append(conds, "c.session_id NOT LIKE 'memory:%'")
		}
		if s.SourceID != "" {
			conds = append(conds, "c.source_id = ?")
			bindings = append(bindings, s.SourceID)
		}
		if s.SinceTs > 0 {
			conds = append(conds, "s.created_ts >= ?")
			bindings = append(bindings, s.SinceTs)
		}

		joinSources := s.SinceTs > 0
		addSessionIn := func(ids []string) string {
			ph := make([]string, len(ids))
			for i, id := range ids {
				ph[i] = "?"
				bindings = append(bindings, id)
			}
			return fmt.Sprintf("c.session_id IN (%s)", strings.Join(ph, ","))
		}

		if scope == "session" {
			if isAnon {
				joinSources = true
				ids := append([]string{sid}, memSessions...)
				sessMatch := addSessionIn(ids)
				conds = append(conds, fmt.Sprintf("(%s OR (s.origin_session_id = ? AND (? = '' OR %s)))", sessMatch, worktreeMatchSQL("s.worktree")))
				bindings = append(bindings, sid, wtNorm, wtNorm)
			} else {
				ids := append([]string{sid}, memSessions...)
				conds = append(conds, addSessionIn(ids))
			}
		} else if scope == "worktree" {
			if wtNorm != "" {
				if !spec.isPorter {
					joinSources = true
				}
				var matchWS string
				if spec.isPorter {
					matchWS = worktreeMatchSQL("c.worktree")
				} else {
					matchWS = worktreeMatchSQL("s.worktree")
				}
				bindings = append(bindings, wtNorm)
				if len(memSessions) > 0 {
					conds = append(conds, fmt.Sprintf("(%s OR %s)", matchWS, addSessionIn(memSessions)))
				} else {
					conds = append(conds, matchWS)
				}
			} else {
				conds = append(conds, addSessionIn([]string{sid}))
			}
		}

		porterCol := "NULL"
		triCol := "c.rowid"
		if spec.isPorter {
			porterCol = "c.rowid"
			triCol = "NULL"
		}
		joinSQL := ""
		if joinSources {
			joinSQL = "LEFT JOIN sources s ON s.id = c.source_id"
		}
		rankedStreams = append(rankedStreams, fmt.Sprintf(`
			SELECT c.source_id, c.ord, %s AS porter_id, %s AS tri_id,
			       row_number() OVER (PARTITION BY q.key ORDER BY c.rank, c.source_id, c.ord) AS position
			FROM json_each(?) q CROSS JOIN %s c
			%s
			WHERE %s
		`, porterCol, triCol, spec.table, joinSQL, strings.Join(conds, " AND ")))
	}

	seenCJK := make(map[string]bool)
	var cjkQueries [][]string
	for _, ql := range s.Queries {
		terms := extractShortCJKQueryTerms(ql)
		if len(terms) == 0 {
			continue
		}
		key := strings.Join(terms, "\x00")
		if seenCJK[key] {
			continue
		}
		seenCJK[key] = true
		cjkQueries = append(cjkQueries, terms)
		if len(cjkQueries) >= 20 {
			break
		}
	}
	for _, cjkTerms := range cjkQueries {
		primary := cjkTerms[0]
		for _, t := range cjkTerms {
			if shortCJKExactRE.MatchString(t) {
				primary = t
				break
			}
		}
		bindings = append(bindings, primary, primary)
		var conds []string
		if !allowMemory {
			conds = append(conds, "c.session_id NOT LIKE 'memory:%'")
		}
		if s.SourceID != "" {
			conds = append(conds, "c.source_id = ?")
			bindings = append(bindings, s.SourceID)
		}
		if s.SinceTs > 0 {
			conds = append(conds, "s.created_ts >= ?")
			bindings = append(bindings, s.SinceTs)
		}
		joinSources := s.SinceTs > 0
		addSessionIn := func(ids []string) string {
			ph := make([]string, len(ids))
			for i, id := range ids {
				ph[i] = "?"
				bindings = append(bindings, id)
			}
			return fmt.Sprintf("c.session_id IN (%s)", strings.Join(ph, ","))
		}
		if scope == "session" {
			if isAnon {
				joinSources = true
				ids := append([]string{sid}, memSessions...)
				sessMatch := addSessionIn(ids)
				conds = append(conds, fmt.Sprintf("(%s OR (s.origin_session_id = ? AND (? = '' OR %s)))", sessMatch, worktreeMatchSQL("s.worktree")))
				bindings = append(bindings, sid, wtNorm, wtNorm)
			} else {
				ids := append([]string{sid}, memSessions...)
				conds = append(conds, addSessionIn(ids))
			}
		} else if scope == "worktree" {
			if wtNorm != "" {
				matchWS := worktreeMatchSQL("c.worktree")
				bindings = append(bindings, wtNorm)
				if len(memSessions) > 0 {
					conds = append(conds, fmt.Sprintf("(%s OR %s)", matchWS, addSessionIn(memSessions)))
				} else {
					conds = append(conds, matchWS)
				}
			} else {
				conds = append(conds, addSessionIn([]string{sid}))
			}
		}
		for _, term := range cjkTerms {
			conds = append(conds, "(instr(lower(coalesce(c.body, '')), ?) > 0 OR instr(lower(coalesce(c.title, '')), ?) > 0)")
			bindings = append(bindings, term, term)
		}
		joinSQL := ""
		if joinSources {
			joinSQL = "LEFT JOIN sources s ON s.id = c.source_id"
		}
		rankedStreams = append(rankedStreams, fmt.Sprintf(`
			SELECT c.source_id, c.ord, c.rowid AS porter_id, NULL AS tri_id,
			       row_number() OVER (
			         ORDER BY
			           CASE WHEN instr(lower(coalesce(c.title, '')), ?) > 0 THEN 0 ELSE 1 END ASC,
			           (length(lower(coalesce(c.body, ''))) - length(replace(lower(coalesce(c.body, '')), ?, ''))) DESC,
			           c.source_id ASC,
			           c.ord ASC
			       ) AS position
			FROM chunks c
			%s
			WHERE %s
		`, joinSQL, strings.Join(conds, " AND ")))
	}

	if len(rankedStreams) == 0 {
		return SearchResult{Hits: []Hit{}, Offset: skipHits, Limit: maxHits}, nil
	}

	bindings = append(bindings, RRFK, maxHits, skipHits)
	sqlText := fmt.Sprintf(`
		WITH ranked AS (%s),
		fused AS MATERIALIZED (
			SELECT source_id AS sourceId, ord, max(porter_id) AS porterRowid, max(tri_id) AS triRowid,
			       sum(1.0 / (? + position)) AS rrfScore, count(*) AS matches
			FROM ranked GROUP BY source_id, ord
		),
		page AS (SELECT * FROM fused ORDER BY rrfScore DESC, sourceId, ord LIMIT ? OFFSET ?)
		SELECT totals.totalMatches, page.sourceId, page.ord, page.porterRowid, page.triRowid, page.rrfScore, page.matches
		FROM (SELECT count(*) AS totalMatches FROM fused) totals LEFT JOIN page ON 1
		ORDER BY page.rrfScore DESC, page.sourceId, page.ord
	`, strings.Join(rankedStreams, " UNION ALL "))

	rows, err := q.qe.Query(sqlText, bindings...)
	if err != nil {
		return SearchResult{}, err
	}
	defer rows.Close()

	type rawHit struct {
		sourceID    string
		ord         int
		porterRowid sql.NullInt64
		triRowid    sql.NullInt64
		rrfScore    float64
		matches     int
	}
	var rawHits []rawHit
	totalMatches := 0
	for rows.Next() {
		var tot int
		var srcID sql.NullString
		var ord sql.NullInt64
		var pRow, tRow sql.NullInt64
		var score sql.NullFloat64
		var m sql.NullInt64
		if err := rows.Scan(&tot, &srcID, &ord, &pRow, &tRow, &score, &m); err != nil {
			return SearchResult{}, err
		}
		totalMatches = tot
		if srcID.Valid {
			rawHits = append(rawHits, rawHit{
				sourceID:    srcID.String,
				ord:         int(ord.Int64),
				porterRowid: pRow,
				triRowid:    tRow,
				rrfScore:    score.Float64,
				matches:     int(m.Int64),
			})
		}
	}
	if err := rows.Err(); err != nil {
		return SearchResult{}, err
	}

	nowTs := time.Now().UnixMilli()
	touched := make(map[string]bool)
	hits := make([]Hit, 0, len(rawHits))
	truncatedHits := make([]bool, 0, len(rawHits))
	anyTruncated := false
	terms := prepareSnippetTerms(s.Queries)

	for _, rh := range rawHits {
		var body, title string
		if rh.porterRowid.Valid {
			_ = q.qe.QueryRow("SELECT body, title FROM chunks WHERE rowid = ? LIMIT 1", rh.porterRowid.Int64).Scan(&body, &title)
		}
		if body == "" && rh.triRowid.Valid {
			_ = q.qe.QueryRow("SELECT body FROM chunks_tri WHERE rowid = ? LIMIT 1", rh.triRowid.Int64).Scan(&body)
		}
		if title == "" {
			_ = q.qe.QueryRow("SELECT title FROM chunks WHERE source_id = ? AND ord = ? LIMIT 1", rh.sourceID, rh.ord).Scan(&title)
		}
		if title == "" {
			title = rh.sourceID
		}
		if !touched[rh.sourceID] {
			touched[rh.sourceID] = true
			_, _ = q.qe.Exec("UPDATE sources SET accessed_ts = ? WHERE id = ?", nowTs, rh.sourceID)
		}
		snippet, trunc := extractMatchCenteredSnippet(body, terms, SnippetMaxBytes)
		if trunc {
			anyTruncated = true
		}
		truncatedHits = append(truncatedHits, trunc)
		hits = append(hits, Hit{
			SourceID: rh.sourceID,
			Ord:      rh.ord,
			Title:    title,
			RRFScore: math.Round(rh.rrfScore*100000) / 100000,
			Matches:  rh.matches,
			Snippet:  snippet,
		})
	}

	return SearchResult{
		Hits:                hits,
		TotalMatches:        totalMatches,
		Returned:            len(hits),
		Offset:              skipHits,
		Limit:               maxHits,
		HasTruncatedSnippet: anyTruncated,
		TruncatedHits:       truncatedHits,
	}, nil
}

func prepareSnippetTerms(queries []string) []string {
	seen := make(map[string]bool)
	var terms []string
	for _, q := range queries {
		t := strings.ToLower(strings.TrimSpace(q))
		if len(t) >= 2 && !seen[t] {
			seen[t] = true
			terms = append(terms, t)
		}
		for _, tok := range snippetTokenRE.FindAllString(t, -1) {
			if len(tok) >= 2 && !seen[tok] {
				seen[tok] = true
				terms = append(terms, tok)
			}
		}
	}
	return terms
}

func extractMatchCenteredSnippet(body string, terms []string, limit int) (string, bool) {
	if len(body) <= limit {
		return body, false
	}
	const headEllipsis = "... [excerpt]\n"
	const tailEllipsis = "\n..."
	if limit <= len(tailEllipsis)+16 {
		return utf8cap.Truncate(body, limit), true
	}

	lower := strings.ToLower(body)
	anchor := -1
	for _, term := range terms {
		if idx := strings.Index(lower, term); idx >= 0 {
			anchor = idx
			break
		}
	}
	if anchor < 0 {
		return utf8cap.Truncate(body, limit-len(tailEllipsis)) + tailEllipsis, true
	}

	winStart := 0
	headOnlyBudget := limit - len(tailEllipsis)
	if anchor > (headOnlyBudget*65)/100 && limit > len(headEllipsis)+len(tailEllipsis)+16 {
		inner := limit - len(headEllipsis) - len(tailEllipsis)
		winStart = anchor - (inner*30)/100
		if winStart < 0 {
			winStart = 0
		}
		for winStart < len(body) && !utf8.RuneStart(body[winStart]) {
			winStart++
		}
		if nl := strings.IndexByte(body[winStart:min(anchor, winStart+80)], '\n'); nl >= 0 {
			winStart += nl + 1
		}
	}

	hasHead := winStart > 0
	maxNoTail := limit
	if hasHead {
		maxNoTail -= len(headEllipsis)
	}
	if len(body)-winStart <= maxNoTail {
		out := body[winStart:]
		if hasHead {
			return headEllipsis + out, true
		}
		return out, false
	}

	maxWithTail := maxNoTail - len(tailEllipsis)
	slice := utf8cap.Truncate(body[winStart:], maxWithTail)
	var b strings.Builder
	if hasHead {
		b.WriteString(headEllipsis)
	}
	b.WriteString(slice)
	b.WriteString(tailEllipsis)
	return b.String(), true
}

func (q Q) ChunkWindow(req ChunkWindowQuery) (*ChunkWindowResult, error) {
	srcID := strings.TrimSpace(req.SourceID)
	if srcID == "" || req.Ord < 0 {
		return nil, nil
	}
	effCtx := req.Around
	if effCtx < 0 {
		effCtx = 0
	}
	if effCtx > 3 {
		effCtx = 3
	}

	var src struct {
		id, sid, originSid, worktree, kind, label string
		chunkCount                                int
	}
	var origin sql.NullString
	err := q.qe.QueryRow(
		"SELECT id, session_id, origin_session_id, worktree, kind, label, chunk_count FROM sources WHERE id = ? LIMIT 1",
		srcID,
	).Scan(&src.id, &src.sid, &origin, &src.worktree, &src.kind, &src.label, &src.chunkCount)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	src.originSid = origin.String

	allowMemory := req.IncludeMemory == nil || *req.IncludeMemory
	if !allowMemory && strings.HasPrefix(src.sid, "memory:") {
		return nil, nil
	}

	scope := req.Scope
	if scope != "all" && scope != "worktree" {
		scope = "session"
	}
	effSid := strings.TrimSpace(string(req.SessionID))
	if effSid == "" {
		effSid = "default"
	}
	effWtNorm := normalizeWorktreeForMatch(req.Worktree)
	srcWtNorm := normalizeWorktreeForMatch(src.worktree)
	memSids := computeWorkspaceMemorySessionIDs(req.Worktree)

	inSlice := func(sl []string, target string) bool {
		for _, v := range sl {
			if v == target {
				return true
			}
		}
		return false
	}

	if scope == "worktree" {
		if effWtNorm != "" {
			if srcWtNorm != effWtNorm && !(allowMemory && inSlice(memSids, src.sid)) {
				return nil, nil
			}
		} else if src.sid != effSid {
			return nil, nil
		}
	} else if scope == "session" {
		isAnon := effSid == "default" || strings.HasPrefix(effSid, "workspace:")
		if isAnon {
			directOK := src.sid == effSid || (allowMemory && inSlice(memSids, src.sid))
			originOK := src.originSid == effSid && (effWtNorm == "" || srcWtNorm == effWtNorm)
			if !directOK && !originOK {
				return nil, nil
			}
		} else {
			if src.sid != effSid && !(allowMemory && inSlice(memSids, src.sid)) {
				return nil, nil
			}
		}
	}

	_, _ = q.qe.Exec("UPDATE sources SET accessed_ts = ? WHERE id = ?", time.Now().UnixMilli(), src.id)

	if src.chunkCount <= 0 || req.Ord >= src.chunkCount {
		return &ChunkWindowResult{
			SourceID:   src.id,
			Label:      src.label,
			Kind:       src.kind,
			ChunkCount: src.chunkCount,
			Ord:        req.Ord,
			StartOrd:   req.Ord,
			EndOrd:     req.Ord,
			Chunks:     []Chunk{},
		}, nil
	}

	startOrd := max(0, req.Ord-effCtx)
	endOrd := min(src.chunkCount-1, req.Ord+effCtx)
	rows, err := q.qe.Query(
		"SELECT ord, body, title FROM chunks WHERE source_id = ? AND ord >= ? AND ord <= ? ORDER BY ord ASC",
		src.id, startOrd, endOrd,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var chunks []Chunk
	for rows.Next() {
		var c Chunk
		var title sql.NullString
		if err := rows.Scan(&c.Ord, &c.Body, &title); err != nil {
			return nil, err
		}
		c.Title = title.String
		if c.Title == "" {
			c.Title = src.label
		}
		chunks = append(chunks, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	return &ChunkWindowResult{
		SourceID:   src.id,
		Label:      src.label,
		Kind:       src.kind,
		ChunkCount: src.chunkCount,
		Ord:        req.Ord,
		StartOrd:   startOrd,
		EndOrd:     endOrd,
		HasPrev:    startOrd > 0,
		HasNext:    endOrd < src.chunkCount-1,
		Chunks:     chunks,
	}, nil
}

func (q Q) RecentSources(sessionID identity.SessionID, limit int) ([]SourceSummary, error) {
	if limit <= 0 {
		limit = 5
	}
	sid := strings.TrimSpace(string(sessionID))
	if sid == "" {
		sid = "default"
	}
	var rows *sql.Rows
	var err error
	if sid == "all" || sid == "lifetime" {
		rows, err = q.qe.Query(
			"SELECT id, label, kind, bytes_total, chunk_count, created_at FROM sources ORDER BY created_ts DESC LIMIT ?",
			limit,
		)
	} else {
		rows, err = q.qe.Query(
			"SELECT id, label, kind, bytes_total, chunk_count, created_at FROM sources WHERE session_id = ? ORDER BY created_ts DESC LIMIT ?",
			sid, limit,
		)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []SourceSummary
	for rows.Next() {
		var s SourceSummary
		if err := rows.Scan(&s.ID, &s.Label, &s.Kind, &s.BytesTotal, &s.ChunkCount, &s.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (q Q) RecordEvent(e Event) (int64, error) {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	sid := string(e.SessionID)
	if sid == "" {
		sid = "default"
	}
	wt := e.Worktree
	if wt == "" {
		wt = "."
	}
	ag := e.Agent
	if ag == "" {
		ag = "antigravity"
	}
	kind := e.Kind
	if kind == "" {
		kind = "tool"
	}
	okInt := 0
	if e.OK {
		okInt = 1
	}
	var exitCode sql.NullInt64
	if e.ExitCode != nil {
		exitCode = sql.NullInt64{Int64: int64(*e.ExitCode), Valid: true}
	} else if e.OK {
		exitCode = sql.NullInt64{Int64: 0, Valid: true}
	} else {
		exitCode = sql.NullInt64{Int64: 1, Valid: true}
	}

	nullStr := func(s string) sql.NullString {
		if s == "" {
			return sql.NullString{}
		}
		return sql.NullString{String: s, Valid: true}
	}

	res, err := q.qe.Exec(`
		INSERT INTO events (
			session_id, worktree, agent, kind, tool, key, path, ok, exit_code, bytes, body, turn,
			sandbox_bytes, returned_bytes, execution_receipt, source_id, claim_fingerprint, claimed_conv,
			created_at, accessed_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`,
		sid, wt, ag, kind,
		nullStr(e.Tool), nullStr(e.Key), nullStr(e.Path),
		okInt, exitCode, e.Bytes, nullStr(e.Body), e.Turn,
		e.SandboxBytes, e.ReturnedBytes,
		nullStr(e.ExecutionReceipt), nullStr(e.SourceID), nullStr(e.ClaimFingerprint), nullStr(e.ClaimedConv),
		now, now,
	)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (q Q) GetEventBySeq(seq int64, sessionID identity.SessionID) (*EventRow, error) {
	if seq <= 0 {
		return nil, nil
	}
	sid := strings.TrimSpace(string(sessionID))
	if sid == "app" {
		return nil, nil
	}

	var row *sql.Row
	if sid != "" && sid != "all" && sid != "lifetime" {
		row = q.qe.QueryRow(`
			SELECT seq, session_id, worktree, agent, kind, tool, key, path, ok, exit_code,
			       bytes, body, turn, sandbox_bytes, returned_bytes, execution_receipt, source_id, created_at
			FROM events WHERE seq = ? AND session_id = ?
		`, seq, sid)
	} else {
		row = q.qe.QueryRow(`
			SELECT seq, session_id, worktree, agent, kind, tool, key, path, ok, exit_code,
			       bytes, body, turn, sandbox_bytes, returned_bytes, execution_receipt, source_id, created_at
			FROM events WHERE seq = ?
		`, seq)
	}

	ev, err := scanEventRow(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return ev, err
}

func (q Q) RecentEvents(sessionID identity.SessionID, limit int) ([]EventRow, error) {
	if limit <= 0 {
		limit = 5
	}
	sid := strings.TrimSpace(string(sessionID))
	if sid == "" {
		sid = "default"
	}
	var rows *sql.Rows
	var err error
	const cols = `seq, session_id, worktree, agent, kind, tool, key, path, ok, exit_code,
		bytes, body, turn, sandbox_bytes, returned_bytes, execution_receipt, source_id, created_at`
	if sid == "all" || sid == "lifetime" {
		rows, err = q.qe.Query("SELECT "+cols+" FROM events ORDER BY seq DESC LIMIT ?", limit)
	} else {
		rows, err = q.qe.Query("SELECT "+cols+" FROM events WHERE session_id = ? ORDER BY seq DESC LIMIT ?", sid, limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []EventRow
	for rows.Next() {
		ev, err := scanEventRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *ev)
	}
	return out, rows.Err()
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanEventRow(s rowScanner) (*EventRow, error) {
	var ev EventRow
	var tool, key, path, body, receipt, srcID sql.NullString
	var okInt int
	var exitCode sql.NullInt64
	if err := s.Scan(
		&ev.Seq, &ev.SessionID, &ev.Worktree, &ev.Agent, &ev.Kind,
		&tool, &key, &path, &okInt, &exitCode,
		&ev.Bytes, &body, &ev.Turn, &ev.SandboxBytes, &ev.ReturnedBytes,
		&receipt, &srcID, &ev.CreatedAt,
	); err != nil {
		return nil, err
	}
	ev.Tool = tool.String
	ev.Key = key.String
	ev.Path = path.String
	ev.OK = okInt != 0
	if exitCode.Valid {
		v := int(exitCode.Int64)
		ev.ExitCode = &v
	}
	ev.Body = body.String
	ev.ExecutionReceipt = receipt.String
	ev.SourceID = srcID.String
	return &ev, nil
}
