package store

import (
	"agy-dart/internal/lazyre"
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"agy-dart/internal/identity"
	"agy-dart/internal/security"
	"agy-dart/internal/utf8cap"
)

var sourceCounter atomic.Int64

var (
	porterQueryTokRE  = lazyre.New(`[a-zA-Z0-9_\x{0080}-\x{ffff}]+`)
	triQueryTokRE     = lazyre.New(`[a-zA-Z0-9_\x{0080}-\x{ffff}]{3,}`)
	shortCJKExtractRE = lazyre.New(`[a-zA-Z0-9_]+(?:-[a-zA-Z0-9_]+)*|[\x{3040}-\x{30ff}\x{3400}-\x{9fff}\x{ac00}-\x{d7af}\x{f900}-\x{faff}]+`)
	shortCJKExactRE   = lazyre.New(`^[\x{3040}-\x{30ff}\x{3400}-\x{9fff}\x{ac00}-\x{d7af}\x{f900}-\x{faff}]{2}$`)
	mdExtRE           = lazyre.New(`(?i)\.(?:md|mdx|markdown|mdown|mkd)$`)
	snippetTokenRE    = lazyre.New(`[a-zA-Z0-9_]+(?:-[a-zA-Z0-9_]+)*|[\x{3040}-\x{30ff}\x{3400}-\x{9fff}\x{ac00}-\x{d7af}\x{f900}-\x{faff}]{2,}`)
)

const (
	chunkMetaInsertBatchSize    = 32
	chunkMeta157InsertBatchSize = 16
)

var (
	memSessionCacheMu sync.RWMutex
	memSessionCache   = make(map[string][]string)

	chunkMetaFullBatchSQL    = buildChunkMetaInsertSQL(chunkMetaInsertBatchSize)
	chunkMeta157FullBatchSQL = buildChunkMeta157InsertSQL(chunkMeta157InsertBatchSize)
)

func buildChunkMetaInsertSQL(rows int) string {
	const prefix = "INSERT OR REPLACE INTO chunk_meta (source_id, ord, start_line, end_line, scope) VALUES "
	const tuple = "(?,?,?,?,?)"
	var b strings.Builder
	b.Grow(len(prefix) + rows*(len(tuple)+1))
	b.WriteString(prefix)
	for i := 0; i < rows; i++ {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(tuple)
	}
	return b.String()
}

func buildChunkMeta157InsertSQL(rows int) string {
	const prefix = "INSERT INTO chunk_meta (source_id, session_id, worktree, agent, ord, body, title, start_line, end_line, scope) VALUES "
	const tuple = "(?,?,?,?,?,?,?,?,?,?)"
	var b strings.Builder
	b.Grow(len(prefix) + rows*(len(tuple)+1))
	b.WriteString(prefix)
	for i := 0; i < rows; i++ {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(tuple)
	}
	return b.String()
}

type Chunk struct {
	Ord       int    `json:"ord"`
	Title     string `json:"title"`
	Body      string `json:"body"`
	StartLine int    `json:"startLine,omitempty"`
	EndLine   int    `json:"endLine,omitempty"`
	Scope     string `json:"scope,omitempty"`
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
	Verbatim   bool // Preserve original line endings and trailing whitespace for command replay.
	Dedup      bool
	JIT        bool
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
	Queries          []string
	SourceID         string
	SourceIDs        []string
	SessionID        identity.SessionID
	Worktree         string
	Scope            string
	Limit            int
	Offset           int
	IncludeMemory    *bool
	IncludeFamily    bool
	IncludeAnonymous bool
	SinceTs          int64
	Reverse          bool
}

type Hit struct {
	matchPos  int     // One-based byte position when SQLite matched a nonliteral token.
	SourceID  string  `json:"sourceId"`
	Ord       int     `json:"ord"`
	Title     string  `json:"title"`
	RRFScore  float64 `json:"rrfScore"`
	Matches   int     `json:"matches"`
	Snippet   string  `json:"snippet"`
	StartLine int     `json:"startLine,omitempty"`
	EndLine   int     `json:"endLine,omitempty"`
	Context   string  `json:"context,omitempty"`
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
	SourceID         string
	Ord              int
	Around           int
	SessionID        identity.SessionID
	Worktree         string
	Scope            string
	IncludeMemory    *bool
	IncludeFamily    bool
	IncludeAnonymous bool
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
	OutputBytes      *int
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
	return chunkSemantic(text, maxBytes, label, isMarkdown)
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
	rem := utf8cap.WellFormed(line)
	if len(rem) <= maxBytes {
		if len(rem) == 0 {
			return nil
		}
		return []string{rem}
	}
	parts := make([]string, 0, (len(rem)+maxBytes-1)/maxBytes)
	for len(rem) > maxBytes {
		cut := maxBytes
		for cut > 0 && !utf8.RuneStart(rem[cut]) {
			cut--
		}
		if cut == 0 {
			_, size := utf8.DecodeRuneInString(rem)
			if size <= 0 {
				break
			}
			cut = size
		} else if safe := wordSafeCut(rem, cut); safe > 0 && safe <= cut {
			cut = safe
		}
		parts = append(parts, rem[:cut])
		rem = rem[cut:]
	}
	if len(rem) > 0 {
		parts = append(parts, rem)
	}
	return parts
}

func SameWorktree(a, b string) bool {
	left := normalizeWorktreeForMatch(a)
	return left != "" && left == normalizeWorktreeForMatch(b)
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

func (q Q) matchSQL(col, wt string, args *[]any) string {
	*args = append(*args, wt)
	match := worktreeMatchSQL(col)
	if wt != q.readWorkspace || q.readReal == "" || q.readReal == wt {
		return match
	}
	*args = append(*args, q.readReal)
	return "(" + match + " OR " + match + ")"
}

func (q Q) sourceBindingFilter(args *[]any) string {
	// SessionWorkspace.Dir accepts both the JS cwd and Go workspace keys.
	dir := `coalesce(nullif(trim(json_extract(m.value, '$.cwd')), ''), json_extract(m.value, '$.workspace'), '')`
	return `NOT EXISTS (SELECT 1 FROM meta m WHERE m.key = 'session_workspace:' || s.session_id
		AND CASE WHEN json_valid(m.value) THEN NOT (` + q.matchSQL(dir, q.readWorkspace, args) + `) ELSE 1 END)`
}

func computeWorkspaceMemorySessionIDs(worktree string) []string {
	trimmed := strings.TrimSpace(worktree)
	if trimmed == "" {
		return nil
	}
	memSessionCacheMu.RLock()
	if cached, ok := memSessionCache[trimmed]; ok {
		memSessionCacheMu.RUnlock()
		return cached
	}
	memSessionCacheMu.RUnlock()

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
	resolvedSymlink := false
	if abs, err := filepath.Abs(trimmed); err == nil {
		addPath(abs)
		if real, err := filepath.EvalSymlinks(abs); err == nil {
			addPath(real)
			resolvedSymlink = true
		}
	} else {
		addPath(trimmed)
	}
	if resolvedSymlink {
		memSessionCacheMu.Lock()
		if len(memSessionCache) >= 64 {
			clear(memSessionCache)
		}
		memSessionCache[trimmed] = out
		memSessionCacheMu.Unlock()
	}
	return out
}

func (db *DB) IndexContent(in IndexInput) (SourceRef, error) {
	var ref SourceRef
	err := db.Update(context.Background(), func(tx *Tx) error {
		var iErr error
		ref, iErr = tx.IndexContent(in)
		return iErr
	})
	return ref, err
}

func (q Q) IndexContent(in IndexInput) (SourceRef, error) {
	sid := cmp.Or(string(in.SessionID), "default")
	wt := cmp.Or(strings.TrimSpace(in.Worktree), ".")
	normWt := normalizeWorktreeForMatch(wt)
	ag := cmp.Or(in.Agent, "antigravity")
	kind := cmp.Or(in.Kind, "content")
	lbl := cmp.Or(in.Label, "untitled")

	h := sha256.New()
	_, _ = io.WriteString(h, in.Content)
	contentHash := hex.EncodeToString(h.Sum(nil))
	totalBytes := len(in.Content)
	now := time.Now().UnixMilli()

	if in.Dedup && !in.Verbatim && !in.JIT && in.SourceID == "" && totalBytes > 0 {
		var existing SourceRef
		err := q.qe.QueryRow(
			fmt.Sprintf(`
				SELECT id, label, bytes_total, chunk_count
				FROM sources
				WHERE session_id = ? AND %s AND content_hash = ? AND substr(id, 1, 4) != 'jit_'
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
		prefix := "s_"
		if in.JIT {
			prefix = "jit_"
		}
		id = fmt.Sprintf("%s%d_%x_%d", prefix, now, rb, cnt)
	}
	isoDate := time.UnixMilli(now).UTC().Format(time.RFC3339Nano)
	var chunks []Chunk
	if in.Verbatim {
		line := 1
		for i, part := range splitOversizedLine(in.Content, MaxChunkBytes) {
			end := line + strings.Count(part, "\n")
			chunks = append(chunks, Chunk{Ord: i, Body: part, StartLine: line, EndLine: end})
			line = end
		}
	} else {
		chunks = ChunkContentDetailed(in.Content, MaxChunkBytes, lbl, in.IsMarkdown)
	}

	if q.isV157 {
		if !isFresh {
			if _, err := q.qe.Exec("DELETE FROM chunk_meta WHERE source_id = ?", id); err != nil {
				return SourceRef{}, err
			}
			if _, err := q.qe.Exec("DELETE FROM sources WHERE id = ?", id); err != nil {
				return SourceRef{}, err
			}
		}

		if len(chunks) > 0 {
			var metaFullStmt *sql.Stmt
			var err error
			if len(chunks) >= chunkMeta157InsertBatchSize*2 {
				metaFullStmt, err = q.qe.Prepare(chunkMeta157FullBatchSQL)
				if err != nil {
					return SourceRef{}, err
				}
				defer metaFullStmt.Close()
			}
			args := make([]any, 0, min(len(chunks), chunkMeta157InsertBatchSize)*10)
			for start := 0; start < len(chunks); start += chunkMeta157InsertBatchSize {
				end := min(start+chunkMeta157InsertBatchSize, len(chunks))
				n := end - start
				args = args[:0]
				for i := start; i < end; i++ {
					ch := chunks[i]
					title := ch.Title
					if title == "" {
						if ch.Scope != "" && ch.Scope != lbl {
							title = lbl + " :: " + ch.Scope
						} else {
							title = lbl
						}
					}
					startLine := ch.StartLine
					if startLine <= 0 {
						startLine = 1
					}
					endLine := ch.EndLine
					if endLine < startLine {
						endLine = startLine
					}
					args = append(args, id, sid, wt, ag, i, ch.Body, title, startLine, endLine, ch.Scope)
				}
				if n == chunkMeta157InsertBatchSize && metaFullStmt != nil {
					if _, err := metaFullStmt.Exec(args...); err != nil {
						return SourceRef{}, err
					}
				} else {
					sqlStr := chunkMeta157FullBatchSQL
					if n != chunkMeta157InsertBatchSize {
						sqlStr = buildChunkMeta157InsertSQL(n)
					}
					if _, err := q.qe.Exec(sqlStr, args...); err != nil {
						return SourceRef{}, err
					}
				}
			}
		}

		// INSERT INTO sources fires source_index_fts (AFTER INSERT ON sources) to populate
		// both external-content FTS5 tables (chunks & chunks_tri) zero-copy inside SQLite.
		if _, err := q.qe.Exec(`
			INSERT INTO sources (
				id, session_id, worktree, agent, kind, label, bytes_total, chunk_count, created_ts, created_at, accessed_ts, content_hash
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`, id, sid, wt, ag, kind, lbl, totalBytes, len(chunks), now, isoDate, now, contentHash); err != nil {
			return SourceRef{}, err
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

	if !isFresh {
		if _, err := q.qe.Exec("DELETE FROM chunks WHERE source_id = ?", id); err != nil {
			return SourceRef{}, err
		}
		if _, err := q.qe.Exec("DELETE FROM chunks_tri WHERE source_id = ?", id); err != nil {
			return SourceRef{}, err
		}
		if _, err := q.qe.Exec("DELETE FROM chunk_meta WHERE source_id = ?", id); err != nil {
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

	if len(chunks) > 0 {
		// Reuse prepared statements per FTS5 virtual table (multi-row VALUES on FTS5 virtual
		// tables is slower in WASM due to simultaneous linear-memory copies), and batch-insert
		// regular B-tree chunk_meta rows in groups of chunkMetaInsertBatchSize (<=160 params).
		chunksStmt, err := q.qe.Prepare("INSERT INTO chunks (source_id, session_id, worktree, agent, ord, body, title) VALUES (?, ?, ?, ?, ?, ?, ?)")
		if err != nil {
			return SourceRef{}, err
		}
		for i, ch := range chunks {
			title := ch.Title
			if title == "" {
				if ch.Scope != "" && ch.Scope != lbl {
					title = lbl + " :: " + ch.Scope
				} else {
					title = lbl
				}
			}
			if _, err := chunksStmt.Exec(id, sid, wt, ag, i, ch.Body, title); err != nil {
				_ = chunksStmt.Close()
				return SourceRef{}, err
			}
		}
		if err := chunksStmt.Close(); err != nil {
			return SourceRef{}, err
		}

		triStmt, err := q.qe.Prepare("INSERT INTO chunks_tri (source_id, session_id, ord, body) VALUES (?, ?, ?, ?)")
		if err != nil {
			return SourceRef{}, err
		}
		for i, ch := range chunks {
			if _, err := triStmt.Exec(id, sid, i, ch.Body); err != nil {
				_ = triStmt.Close()
				return SourceRef{}, err
			}
		}
		if err := triStmt.Close(); err != nil {
			return SourceRef{}, err
		}

		var metaFullStmt *sql.Stmt
		if len(chunks) >= chunkMetaInsertBatchSize*2 {
			metaFullStmt, err = q.qe.Prepare(chunkMetaFullBatchSQL)
			if err != nil {
				return SourceRef{}, err
			}
			defer metaFullStmt.Close()
		}
		args := make([]any, 0, min(len(chunks), chunkMetaInsertBatchSize)*5)
		for start := 0; start < len(chunks); start += chunkMetaInsertBatchSize {
			end := min(start+chunkMetaInsertBatchSize, len(chunks))
			n := end - start
			args = args[:0]
			for i := start; i < end; i++ {
				ch := chunks[i]
				startLine := ch.StartLine
				if startLine <= 0 {
					startLine = 1
				}
				endLine := ch.EndLine
				if endLine < startLine {
					endLine = startLine
				}
				args = append(args, id, i, startLine, endLine, ch.Scope)
			}
			if n == chunkMetaInsertBatchSize && metaFullStmt != nil {
				if _, err := metaFullStmt.Exec(args...); err != nil {
					return SourceRef{}, err
				}
			} else {
				sqlStr := chunkMetaFullBatchSQL
				if n != chunkMetaInsertBatchSize {
					sqlStr = buildChunkMetaInsertSQL(n)
				}
				if _, err := q.qe.Exec(sqlStr, args...); err != nil {
					return SourceRef{}, err
				}
			}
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

func (q Q) SourceExists(id string) bool {
	if strings.TrimSpace(id) == "" {
		return false
	}
	var found string
	err := q.qe.QueryRow("SELECT id FROM sources WHERE id = ? LIMIT 1", id).Scan(&found)
	return err == nil && found != ""
}

func (q Q) TouchSource(id string, nowMs int64) {
	if strings.TrimSpace(id) == "" {
		return
	}
	if nowMs <= 0 {
		nowMs = time.Now().UnixMilli()
	}
	_, _ = q.qe.Exec("UPDATE sources SET accessed_ts = ? WHERE id = ?", nowMs, id)
}

func isPureASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

func isASCIIWordByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_'
}

func quoteASCIIWordTokens(s string, minLen int) string {
	var b strings.Builder
	i := 0
	for i < len(s) {
		for i < len(s) && !isASCIIWordByte(s[i]) {
			i++
		}
		start := i
		for i < len(s) && isASCIIWordByte(s[i]) {
			i++
		}
		if i-start >= minLen {
			if b.Len() > 0 {
				b.WriteByte(' ')
			}
			b.WriteByte('"')
			b.WriteString(s[start:i])
			b.WriteByte('"')
		}
	}
	return b.String()
}

func sanitizeFtsQuery(query string) string {
	trimmed := strings.TrimSpace(query)
	if trimmed == "" {
		return ""
	}
	if isPureASCII(trimmed) {
		return quoteASCIIWordTokens(trimmed, 1)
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
	if isPureASCII(query) {
		return quoteASCIIWordTokens(query, 3)
	}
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
	if trimmed == "" || isPureASCII(trimmed) {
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
	sid := normSessionID(s.SessionID)
	isAnon := sid == "default" || strings.HasPrefix(sid, "workspace:")
	wt := strings.TrimSpace(s.Worktree)
	wtNorm := normalizeWorktreeForMatch(wt)
	allowMemory := s.IncludeMemory == nil || *s.IncludeMemory

	targetSourceIDs, impossibleFilter := resolveTargetSourceIDs(s.SourceID, s.SourceIDs)
	if impossibleFilter {
		return SearchResult{Hits: []Hit{}, Offset: skipHits, Limit: maxHits}, nil
	}
	hasMemTarget := false
	for _, id := range targetSourceIDs {
		if strings.HasPrefix(id, "mem:") {
			hasMemTarget = true
			break
		}
	}

	var memSessions []string
	if allowMemory && (len(targetSourceIDs) == 0 || hasMemTarget) && wt != "" {
		memSessions = computeWorkspaceMemorySessionIDs(wt)
	}

	addSourceCond := func(conds *[]string, b *[]any) {
		if len(targetSourceIDs) == 1 {
			*conds = append(*conds, "c.source_id = ?")
			*b = append(*b, targetSourceIDs[0])
		} else if len(targetSourceIDs) > 1 {
			ph := make([]string, len(targetSourceIDs))
			for i, id := range targetSourceIDs {
				ph[i] = "?"
				*b = append(*b, id)
			}
			*conds = append(*conds, fmt.Sprintf("c.source_id IN (%s)", strings.Join(ph, ",")))
		}
	}

	var family []string
	if s.IncludeFamily && scope == "session" && !isAnon {
		family = q.relatedSessions(sid, wtNorm)
	}
	// Keep Porter, trigram and short CJK searches on the same scope.
	sourceScope := func(porter bool) ([]string, []any, bool) {
		var scopeConds []string
		var scopeBindings []any
		if !allowMemory {
			scopeConds = append(scopeConds, "c.session_id NOT LIKE 'memory:%'")
		}
		addSourceCond(&scopeConds, &scopeBindings)
		if s.SinceTs > 0 {
			scopeConds = append(scopeConds, "s.created_ts >= ?")
			scopeBindings = append(scopeBindings, s.SinceTs)
		}

		joinSources := s.SinceTs > 0
		addSessionIn := func(ids []string) string {
			if len(ids) == 1 {
				scopeBindings = append(scopeBindings, ids[0])
				return "c.session_id = ?"
			}
			ph := make([]string, len(ids))
			for i, id := range ids {
				ph[i] = "?"
				scopeBindings = append(scopeBindings, id)
			}
			return fmt.Sprintf("c.session_id IN (%s)", strings.Join(ph, ","))
		}

		if scope == "session" {
			sessMatch := addSessionIn(append([]string{sid}, memSessions...))
			if isAnon && s.IncludeAnonymous {
				sessMatch = "(" + sessMatch + " OR c.session_id LIKE 'workspace:%')"
			} else if isAnon {
				joinSources = true
				scopeBindings = append(scopeBindings, sid, wtNorm)
				sessMatch = fmt.Sprintf("(%s OR (s.origin_session_id = ? AND (? = '' OR %s)))", sessMatch, q.matchSQL("s.worktree", wtNorm, &scopeBindings))
			} else if len(family) > 0 {
				joinSources = true
				sessMatch = fmt.Sprintf("(%s OR (%s AND s.session_id = c.session_id AND %s AND s.kind IN ('%s')))", sessMatch,
					addSessionIn(family), q.matchSQL("s.worktree", wtNorm, &scopeBindings), strings.Join(familyKinds, "','"))
			}
			scopeConds = append(scopeConds, sessMatch)
			if q.readWorkspace != "" {
				joinSources = true
				scopeConds = append(scopeConds, q.matchSQL("s.worktree", q.readWorkspace, &scopeBindings))
			}
		} else if scope == "worktree" {
			if wtNorm != "" {
				if !porter {
					joinSources = true
				}
				col := "s.worktree"
				if porter {
					col = "c.worktree"
				}
				matchWS := q.matchSQL(col, wtNorm, &scopeBindings)
				if len(memSessions) > 0 {
					scopeConds = append(scopeConds, fmt.Sprintf("(%s OR %s)", matchWS, addSessionIn(memSessions)))
				} else {
					scopeConds = append(scopeConds, matchWS)
				}
			} else {
				scopeConds = append(scopeConds, addSessionIn([]string{sid}))
			}
		}
		// A stale source can still name this worktree after its owning
		// session was bound elsewhere. Filter before ranking and pagination.
		if q.readWorkspace != "" && (scope == "worktree" || (isAnon && scope == "session")) {
			joinSources = true
			scopeConds = append(scopeConds, q.sourceBindingFilter(&scopeBindings))
		}
		return scopeConds, scopeBindings, joinSources
	}

	var porterTerms []string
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
		if spec.isPorter {
			porterTerms = terms
		}

		scopeConds, scopeBindings, joinSources := sourceScope(spec.isPorter)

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
		if len(terms) == 1 {
			conds := append([]string{fmt.Sprintf("%s MATCH ?", spec.table)}, scopeConds...)
			bindings = append(bindings, terms[0])
			bindings = append(bindings, scopeBindings...)
			rankedStreams = append(rankedStreams, fmt.Sprintf(`
			SELECT c.source_id, c.ord, %s AS porter_id, %s AS tri_id,
			       row_number() OVER (ORDER BY c.rank, c.source_id, c.ord) AS position
			FROM %s c
			%s
			WHERE %s
		`, porterCol, triCol, spec.table, joinSQL, strings.Join(conds, " AND ")))
		} else {
			termsJSON, _ := json.Marshal(terms)
			conds := append([]string{fmt.Sprintf("%s MATCH q.value", spec.table)}, scopeConds...)
			bindings = append(bindings, string(termsJSON))
			bindings = append(bindings, scopeBindings...)
			rankedStreams = append(rankedStreams, fmt.Sprintf(`
			SELECT c.source_id, c.ord, %s AS porter_id, %s AS tri_id,
			       row_number() OVER (PARTITION BY q.key ORDER BY c.rank, c.source_id, c.ord) AS position
			FROM json_each(?) q CROSS JOIN %s c
			%s
			WHERE %s
		`, porterCol, triCol, spec.table, joinSQL, strings.Join(conds, " AND ")))
		}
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
		conds, scopeBindings, joinSources := sourceScope(true)
		bindings = append(bindings, scopeBindings...)
		for _, term := range cjkTerms {
			conds = append(conds, "(instr(lower(coalesce(c.body, '')), ?) > 0 OR instr(lower(coalesce(c.title, '')), ?) > 0)")
			bindings = append(bindings, term, term)
		}
		joinSQL := ""
		if joinSources {
			joinSQL = "LEFT JOIN sources s ON s.id = c.source_id"
		}
		cjkTable, cjkIDCol := "chunks", "c.rowid"
		if q.isV157 {
			cjkTable, cjkIDCol = "chunk_meta", "c.chunk_id"
		}
		rankedStreams = append(rankedStreams, fmt.Sprintf(`
			SELECT c.source_id, c.ord, %s AS porter_id, NULL AS tri_id,
			       row_number() OVER (
			         ORDER BY
			           CASE WHEN instr(lower(coalesce(c.title, '')), ?) > 0 THEN 0 ELSE 1 END ASC,
			           (length(lower(coalesce(c.body, ''))) - length(replace(lower(coalesce(c.body, '')), ?, ''))) DESC,
			           c.source_id ASC,
			           c.ord ASC
			       ) AS position
			FROM %s c
			%s
			WHERE %s
		`, cjkIDCol, cjkTable, joinSQL, strings.Join(conds, " AND ")))
	}

	if len(rankedStreams) == 0 {
		return SearchResult{Hits: []Hit{}, Offset: skipHits, Limit: maxHits}, nil
	}

	bindings = append(bindings, RRFK, maxHits, skipHits)
	pageSQL := "SELECT * FROM fused ORDER BY rrfScore DESC, sourceId, ord"
	orderSQL := "page.rrfScore DESC, page.sourceId, page.ord"
	if s.Reverse {
		pageSQL = `SELECT f.*, COALESCE(s.created_ts, 0) AS createdTs, COALESCE(s.rowid, 0) AS srcRowid
			FROM fused f LEFT JOIN sources s ON s.id = f.sourceId
			ORDER BY createdTs DESC, srcRowid DESC, f.ord DESC`
		orderSQL = "page.createdTs DESC, page.srcRowid DESC, page.ord DESC"
	}
	var sqlText string
	if q.isV157 {
		// In schema 157, both external-content FTS5 tables share chunk_meta.chunk_id as rowid,
		// so a single PK lookup returns body, title, and line/scope metadata together.
		sqlText = fmt.Sprintf(`
			WITH ranked AS (%s),
			fused AS MATERIALIZED (
				SELECT source_id AS sourceId, ord, max(porter_id) AS porterRowid, max(tri_id) AS triRowid,
				       sum(1.0 / (? + position)) AS rrfScore, count(*) AS matches
				FROM ranked GROUP BY source_id, ord
			),
			page AS (%s LIMIT ? OFFSET ?)
			SELECT totals.totalMatches, page.sourceId, page.ord, page.porterRowid, page.triRowid, page.rrfScore, page.matches,
			       COALESCE(cm.body, ''), COALESCE(cm.title, ''),
			       COALESCE(cm.start_line, 0), COALESCE(cm.end_line, 0), COALESCE(cm.scope, '')
			FROM (SELECT count(*) AS totalMatches FROM fused) totals
			LEFT JOIN page ON 1
			LEFT JOIN chunk_meta cm ON cm.chunk_id = COALESCE(page.porterRowid, page.triRowid)
			ORDER BY %s
		`, strings.Join(rankedStreams, " UNION ALL "), pageSQL, orderSQL)
	} else {
		// IndexContent writes both FTS tables in chunk order. For trigram-only hits,
		// use the rowid to find the title only if the source and ordinal agree.
		// Older indexes with different rowids still use the fallback below.
		sqlText = fmt.Sprintf(`
			WITH ranked AS (%s),
			fused AS MATERIALIZED (
				SELECT source_id AS sourceId, ord, max(porter_id) AS porterRowid, max(tri_id) AS triRowid,
				       sum(1.0 / (? + position)) AS rrfScore, count(*) AS matches
				FROM ranked GROUP BY source_id, ord
			),
			page AS (%s LIMIT ? OFFSET ?)
			SELECT totals.totalMatches, page.sourceId, page.ord, page.porterRowid, page.triRowid, page.rrfScore, page.matches,
			       COALESCE(ct.body, cp.body, ''), COALESCE(cp.title, ''),
			       COALESCE(cm.start_line, 0), COALESCE(cm.end_line, 0), COALESCE(cm.scope, '')
			FROM (SELECT count(*) AS totalMatches FROM fused) totals
			LEFT JOIN page ON 1
			LEFT JOIN chunks cp ON cp.rowid = COALESCE(page.porterRowid, page.triRowid)
			       AND cp.source_id = page.sourceId AND cp.ord = page.ord
			LEFT JOIN chunks_tri ct ON ct.rowid = page.triRowid AND page.porterRowid IS NULL
			LEFT JOIN chunk_meta cm ON cm.source_id = page.sourceId AND cm.ord = page.ord
			ORDER BY %s
		`, strings.Join(rankedStreams, " UNION ALL "), pageSQL, orderSQL)
	}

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
		body        string
		title       string
		startLine   int
		endLine     int
		scopeCtx    string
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
		var body, title, scopeCtx string
		var startLine, endLine int
		if err := rows.Scan(&tot, &srcID, &ord, &pRow, &tRow, &score, &m, &body, &title, &startLine, &endLine, &scopeCtx); err != nil {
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
				body:        body,
				title:       title,
				startLine:   startLine,
				endLine:     endLine,
				scopeCtx:    scopeCtx,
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
		body, title := rh.body, rh.title
		if !q.isV157 {
			if body == "" && rh.triRowid.Valid {
				_ = q.qe.QueryRow("SELECT body FROM chunks_tri WHERE rowid = ? LIMIT 1", rh.triRowid.Int64).Scan(&body)
			}
			if title == "" {
				_ = q.qe.QueryRow("SELECT title FROM chunks WHERE source_id = ? AND ord = ? LIMIT 1", rh.sourceID, rh.ord).Scan(&title)
			}
		}
		if title == "" {
			title = rh.sourceID
		}
		if !touched[rh.sourceID] {
			touched[rh.sourceID] = true
			_, _ = q.qe.Exec("UPDATE sources SET accessed_ts = ? WHERE id = ?", nowTs, rh.sourceID)
		}
		startLine, endLine, scopeCtx := rh.startLine, rh.endLine, rh.scopeCtx
		hasMeta := startLine > 0
		snippet, trunc := extractContextualSnippet(body, terms, startLine, scopeCtx, SnippetMaxBytes)
		// Only the first oversized result is shortened again on the wire.
		var pos int
		needsExcerpt := trunc || len(hits) == 0 && utf8cap.EscapedLen(body) > SnippetMaxBytes
		if rh.porterRowid.Valid && needsExcerpt && snippetAnchor(snippet, terms) < 0 {
			pos = q.porterMatchPosition(rh.porterRowid.Int64, body, porterTerms)
			if pos > 0 && trunc {
				snippet, pos = ExcerptAt(body, pos-1, SnippetMaxBytes)
				pos++
			}
		}
		if trunc {
			anyTruncated = true
		}
		truncatedHits = append(truncatedHits, trunc)
		hit := Hit{
			SourceID: rh.sourceID,
			Ord:      rh.ord,
			Title:    title,
			RRFScore: math.Round(rh.rrfScore*100000) / 100000,
			Matches:  rh.matches,
			Snippet:  snippet,
			matchPos: pos,
		}
		if hasMeta {
			hit.StartLine = startLine
			hit.EndLine = endLine
			hit.Context = scopeCtx
		}
		hits = append(hits, hit)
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

func resolveTargetSourceIDs(single string, list []string) ([]string, bool) {
	single = strings.TrimSpace(single)
	if len(list) == 0 {
		if single == "" {
			return nil, false
		}
		return []string{single}, false
	}
	seen := make(map[string]bool, len(list))
	out := make([]string, 0, len(list))
	for _, raw := range list {
		id := strings.TrimSpace(raw)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	if single != "" {
		if !seen[single] {
			return nil, true
		}
		return []string{single}, false
	}
	return out, false
}

func extractContextualSnippet(body string, terms []string, startLine int, scope string, limit int) (string, bool) {
	if len(body) <= limit {
		return body, false
	}
	lines := strings.Split(body, "\n")
	if len(lines) <= 1 || limit <= 160 {
		return extractMatchCenteredSnippet(body, terms, limit)
	}

	bestIdx := -1
	bestHits := 0
	for i, line := range lines {
		lower := strings.ToLower(line)
		hits := 0
		for _, term := range terms {
			if strings.Contains(lower, term) {
				hits++
			}
		}
		if hits > bestHits {
			bestHits = hits
			bestIdx = i
		}
	}
	if bestIdx < 0 {
		bestIdx = 0
	}
	if len(lines[bestIdx]) > limit-160 {
		return extractMatchCenteredSnippet(body, terms, limit)
	}

	baseLine := startLine
	if baseLine <= 0 {
		baseLine = 1
	}
	lo := bestIdx
	hi := bestIdx
	curBytes := len(lines[bestIdx])
	const markerReserve = 160
	budget := limit - markerReserve
	if budget < len(lines[bestIdx]) {
		budget = limit
	}

	canUp := lo > 0
	canDown := hi < len(lines)-1
	for (canUp || canDown) && curBytes < budget {
		progressed := false
		if canUp && lo > 0 {
			add := len(lines[lo-1]) + 1
			if curBytes+add <= budget {
				lo--
				curBytes += add
				progressed = true
			} else {
				canUp = false
			}
		} else {
			canUp = false
		}
		if canDown && hi < len(lines)-1 {
			add := len(lines[hi+1]) + 1
			if curBytes+add <= budget {
				hi++
				curBytes += add
				progressed = true
			} else {
				canDown = false
			}
		} else {
			canDown = false
		}
		if !progressed {
			break
		}
	}

	assemble := func(a, b int) string {
		var parts []string
		if a > 0 {
			ctxTag := ""
			if scope != "" {
				ctxTag = " [" + utf8cap.Truncate(scope, 48) + "]"
			}
			parts = append(parts, fmt.Sprintf("... [%d lines above omitted; lines %d-%d%s]", a, baseLine+a, baseLine+b, ctxTag))
		}
		parts = append(parts, strings.Join(lines[a:b+1], "\n"))
		if b < len(lines)-1 {
			parts = append(parts, fmt.Sprintf("... [%d lines below omitted]", len(lines)-1-b))
		}
		return strings.Join(parts, "\n")
	}

	out := assemble(lo, hi)
	for len(out) > limit && (hi > bestIdx || lo < bestIdx) {
		if hi > bestIdx && (hi-bestIdx >= bestIdx-lo || lo == bestIdx) {
			hi--
		} else if lo < bestIdx {
			lo++
		}
		out = assemble(lo, hi)
	}
	if len(out) > limit {
		return extractMatchCenteredSnippet(body, terms, limit)
	}
	return out, lo > 0 || hi < len(lines)-1
}

// SQLite can match a stem or a diacritic variant with no literal occurrence.
// Locate its first token only if we would otherwise lose the evidence.
func (q Q) porterMatchPosition(rowID int64, body string, terms []string) int {
	// A delimiter with distinct ends cannot overlap a preceding control run.
	mark := "\x1f\x1e"
	for strings.Contains(body, mark) {
		mark = "\x1f-" + mark[1:]
	}
	// Prefer nearby matches. Locate the selected span in the original
	// to retain its exact byte boundaries even across embedded NULs.
	var marked string
	err := q.qe.QueryRow(`SELECT snippet(chunks,5,?1,?1,'',3)
		FROM chunks WHERE rowid=?2 AND chunks MATCH ?3 AND body=?4`, mark, rowID, strings.Join(terms, " OR "), body).Scan(&marked)
	if err != nil {
		return 0
	}
	before, _, found := strings.Cut(marked, mark)
	if found {
		if start := strings.Index(body, strings.ReplaceAll(marked, mark, "")); start >= 0 {
			return start + len(before) + 1
		}
	}
	return 0
}

func prepareSnippetTerms(queries []string) []string {
	seen := make(map[string]bool)
	var terms []string
	add := func(term string) {
		if len(term) >= 2 && !seen[term] {
			seen[term] = true
			terms = append(terms, term)
		}
	}
	for _, query := range queries {
		t := strings.ToLower(strings.TrimSpace(query))
		tokens := snippetTokenRE.FindAllString(t, -1)
		// ASCII punctuation alone cannot produce a search hit.
		if len(tokens) == 0 && isPureASCII(t) {
			continue
		}
		add(t)
		for _, tok := range tokens {
			add(tok)
		}
	}
	return terms
}

// SnippetPreview anchors repeated fits to the same match in the supplied text.
func (h Hit) SnippetPreview(body string, queries []string) func(string, int) string {
	anchor := -1
	if h.matchPos > 0 && h.matchPos <= len(h.Snippet) {
		prefix := h.Snippet[:h.matchPos-1]
		if body != h.Snippet {
			prefix, _ = security.Redact(prefix)
		}
		if strings.HasPrefix(body, prefix) {
			anchor = len(prefix)
		}
	}
	if anchor < 0 {
		anchor = snippetAnchor(body, prepareSnippetTerms(queries))
	}
	return func(_ string, limit int) string {
		text, _ := ExcerptAt(body, anchor, limit)
		return text
	}
}

func extractMatchCenteredSnippet(body string, terms []string, limit int) (string, bool) {
	text, _ := ExcerptAt(body, snippetAnchor(body, terms), limit)
	return text, len(body) > limit
}

func snippetAnchor(body string, terms []string) int {
	lower := strings.ToLower(body)
	for _, term := range terms {
		if idx := strings.Index(lower, term); idx >= 0 {
			return SnippetOffset(body, lower, idx)
		}
	}
	return -1
}

// SnippetOffset maps a match in strings.ToLower(body) to a byte offset in body.
// Lowercasing preserves rune order but can change UTF-8 widths.
func SnippetOffset(body, lower string, match int) int {
	if lower == body {
		return match
	}
	remaining := utf8.RuneCountInString(lower[:match])
	for pos := range body {
		if remaining == 0 {
			return pos
		}
		remaining--
	}
	return len(body)
}

// ExcerptAt returns a byte-limited snippet and the match offset within it.
// anchor is a UTF-8 byte offset in body, or -1 if the match is unknown.
func ExcerptAt(body string, anchor, limit int) (string, int) {
	if len(body) <= limit {
		return body, anchor
	}
	const head = "... [excerpt]\n"
	const tail = "\n..."
	if limit <= len(tail)+16 {
		return utf8cap.Truncate(body, limit), -1
	}

	prefix := ""
	inner := limit - len(head) - len(tail)
	if inner > 16 && anchor > (limit-len(tail))*65/100 {
		start := anchor - inner*30/100
		for start < len(body) && !utf8.RuneStart(body[start]) {
			start++
		}
		if nl := strings.IndexByte(body[start:min(anchor, start+80)], '\n'); nl >= 0 {
			start += nl + 1
		}
		prefix = head
		body = body[start:]
		anchor += len(prefix) - start
		limit -= len(prefix)
	}
	if len(body) <= limit {
		return prefix + body, anchor
	}
	return prefix + utf8cap.Truncate(body, limit-len(tail)) + tail, anchor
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
	sqlSrc := "SELECT id, session_id, origin_session_id, worktree, kind, label, chunk_count FROM sources s WHERE id = ?"
	bindings := []any{srcID}
	if q.readWorkspace != "" && req.Scope != "all" && (req.Scope == "worktree" || strings.HasPrefix(string(req.SessionID), "workspace:")) {
		sqlSrc += " AND " + q.sourceBindingFilter(&bindings)
	}
	err := q.qe.QueryRow(sqlSrc, bindings...).Scan(&src.id, &src.sid, &origin, &src.worktree, &src.kind, &src.label, &src.chunkCount)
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
	effSid := normSessionID(req.SessionID)
	effWtNorm := normalizeWorktreeForMatch(req.Worktree)
	sameWorkspace := q.matchesWorktree(src.worktree, effWtNorm)
	memSids := computeWorkspaceMemorySessionIDs(req.Worktree)

	if scope == "worktree" {
		if effWtNorm != "" {
			if !sameWorkspace && !(allowMemory && slices.Contains(memSids, src.sid)) {
				return nil, nil
			}
		} else if src.sid != effSid {
			return nil, nil
		}
	} else if scope == "session" {
		if q.readWorkspace != "" && !q.matchesWorktree(src.worktree, q.readWorkspace) {
			return nil, nil
		}
		isAnon := effSid == "default" || strings.HasPrefix(effSid, "workspace:")
		if isAnon {
			directOK := src.sid == effSid || (req.IncludeAnonymous && strings.HasPrefix(src.sid, "workspace:")) || (allowMemory && slices.Contains(memSids, src.sid))
			originOK := src.originSid == effSid && (effWtNorm == "" || sameWorkspace)
			if !directOK && !originOK {
				return nil, nil
			}
		} else if src.sid != effSid && !(allowMemory && slices.Contains(memSids, src.sid)) {
			if !req.IncludeFamily || !sameWorkspace || !slices.Contains(familyKinds, src.kind) ||
				!slices.Contains(q.relatedSessions(effSid, effWtNorm), src.sid) {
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
	var rows *sql.Rows
	if q.isV157 {
		rows, err = q.qe.Query(`
			SELECT ord, body, title, COALESCE(start_line, 0), COALESCE(end_line, 0), COALESCE(scope, '')
			FROM chunk_meta
			WHERE source_id = ? AND ord >= ? AND ord <= ?
			ORDER BY ord ASC
		`, src.id, startOrd, endOrd)
	} else {
		rows, err = q.qe.Query(`
			SELECT c.ord, c.body, c.title, COALESCE(cm.start_line, 0), COALESCE(cm.end_line, 0), COALESCE(cm.scope, '')
			FROM chunks c
			LEFT JOIN chunk_meta cm ON cm.source_id = c.source_id AND cm.ord = c.ord
			WHERE c.source_id = ? AND c.ord >= ? AND c.ord <= ?
			ORDER BY c.ord ASC
		`, src.id, startOrd, endOrd)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var chunks []Chunk
	for rows.Next() {
		var c Chunk
		var title sql.NullString
		var sl, el int
		var sc string
		if err := rows.Scan(&c.Ord, &c.Body, &title, &sl, &el, &sc); err != nil {
			return nil, err
		}
		c.Title = title.String
		if c.Title == "" {
			c.Title = src.label
		}
		if sl > 0 {
			c.StartLine = sl
			c.EndLine = el
			c.Scope = sc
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
	return q.RecentSourcesSince(sessionID, limit, 0)
}

func (q Q) RecentSourcesSince(sessionID identity.SessionID, limit int, since int64) ([]SourceSummary, error) {
	if limit <= 0 {
		limit = 5
	}
	sid := normSessionID(sessionID)
	var rows *sql.Rows
	var err error
	if since > 0 {
		rows, err = q.qe.Query("SELECT id, label, kind, bytes_total, chunk_count, created_at FROM sources WHERE "+appSourceFilter+" ORDER BY created_ts DESC LIMIT ?", since, appStartISO(since), limit)
	} else if sid == "all" || sid == "lifetime" {
		rows, err = q.qe.Query(
			"SELECT id, label, kind, bytes_total, chunk_count, created_at FROM sources ORDER BY created_ts DESC LIMIT ?",
			limit,
		)
	} else if q.readWorkspace != "" {
		args := []any{sid}
		match := q.matchSQL("worktree", q.readWorkspace, &args)
		rows, err = q.qe.Query("SELECT id, label, kind, bytes_total, chunk_count, created_at FROM sources WHERE session_id = ? AND "+match+" ORDER BY created_ts DESC LIMIT ?", append(args, limit)...)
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

// Bind the final MCP text, after fitting and redaction. Never store the reply
// itself just to correlate an anonymous event with a host callback.
func (e *Event) BindReply(text string) {
	// Include direct replies so their callbacks cannot claim an identical
	// anonymous result from a parallel conversation.
	e.ClaimFingerprint = replyFingerprint(text)
}

// StripTimestampHeaders normalizes line endings to LF and removes leading
// host transcript timestamp headers ("Created At:" / "Completed At:").
func StripTimestampHeaders(text string) string {
	s := strings.ReplaceAll(text, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	for {
		if !strings.HasPrefix(s, "Created At:") && !strings.HasPrefix(s, "Completed At:") {
			return s
		}
		nl := strings.IndexByte(s, '\n')
		if nl < 0 {
			return s
		}
		s = s[nl+1:]
	}
}

func normalizeReplyForFingerprint(text string) string {
	return strings.TrimSpace(StripTimestampHeaders(text))
}

func fingerprintNormalizedReply(norm string) string {
	sum := sha256.Sum256([]byte(norm))
	return fmt.Sprintf("reply:%x", sum)
}

// ReplyFingerprint returns the canonical SHA-256 claim fingerprint for text after
// normalizing line endings and stripping host transcript timestamp headers.
// Returns "" when the normalized body is empty.
func ReplyFingerprint(text string) string {
	norm := normalizeReplyForFingerprint(text)
	if norm == "" {
		return ""
	}
	return fingerprintNormalizedReply(norm)
}

func replyFingerprint(text string) string {
	return fingerprintNormalizedReply(normalizeReplyForFingerprint(text))
}

func isReplyFingerprint(fp string) bool {
	if len(fp) != len("reply:")+64 || !strings.HasPrefix(fp, "reply:") {
		return false
	}
	for i := len("reply:"); i < len(fp); i++ {
		c := fp[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func dedupAnonSessions(realDirs []string) []identity.SessionID {
	seen := make(map[identity.SessionID]struct{}, len(realDirs))
	out := make([]identity.SessionID, 0, len(realDirs))
	for _, dir := range realDirs {
		if dir == "" {
			continue
		}
		sid := identity.AnonymousSession(dir)
		if _, dup := seen[sid]; dup {
			continue
		}
		seen[sid] = struct{}{}
		out = append(out, sid)
	}
	return out
}

func isHex32Receipt(receipt string) bool {
	if len(receipt) != 32 {
		return false
	}
	for i := 0; i < len(receipt); i++ {
		c := receipt[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

// Claim only the counters. The original event, its source and any private
// recovery data keep their original access scope. Ambiguous matches stay put.
func (q Q) ClaimReplyStats(owner identity.ConvID, realDir, tool, text string, now int64) error {
	if realDir == "" {
		return nil
	}
	return q.ClaimReplyStatsInDirs(owner, []string{realDir}, tool, text, now)
}

// ClaimReplyStatsInDirs attributes a single unambiguous anonymous MCP reply across
// all verified workspace directories of owner in one atomic uniqueness check.
func (q Q) ClaimReplyStatsInDirs(owner identity.ConvID, realDirs []string, tool, text string, now int64) error {
	return q.claimFingerprintStatsInDirs(owner, realDirs, tool, ReplyFingerprint(text), now, 0)
}

// ClaimReplayFingerprintStatsInDirs is the replay-safe variant for transcript scans:
// it accepts a precomputed ReplyFingerprint and caps owner's already-attributed matching
// events across all directories within the superset window [-2m, +2s] to maxOwned so
// replaying older steps (including cross-root or 60s-boundary steps) cannot steal a
// sibling session's anonymous event.
func (q Q) ClaimReplayFingerprintStatsInDirs(owner identity.ConvID, realDirs []string, tool, fp string, now int64, maxOwned int) error {
	if maxOwned <= 0 {
		return nil
	}
	return q.claimFingerprintStatsInDirs(owner, realDirs, tool, fp, now, maxOwned)
}

func (q Q) claimFingerprintStatsInDirs(owner identity.ConvID, realDirs []string, tool, fp string, now int64, maxOwned int) error {
	if owner.IsDefaultOrEmpty() || tool == "" || !isReplyFingerprint(fp) {
		return nil
	}
	anons := dedupAnonSessions(realDirs)
	if len(anons) == 0 {
		return nil
	}
	nowSec := now / 1000
	anonPlaceholders := strings.Repeat("?,", len(anons))
	anonPlaceholders = anonPlaceholders[:len(anonPlaceholders)-1]
	args := make([]any, 0, 2*len(anons)+13)
	args = append(args, owner)
	for _, sid := range anons {
		args = append(args, sid)
	}
	args = append(args, fp)
	for _, sid := range anons {
		args = append(args, sid)
	}
	args = append(args, owner, tool, nowSec, nowSec)

	replayGuard := ""
	if maxOwned > 0 {
		// Any candidate counted in [nowSec-60, nowSec+1] can only match a DB row whose
		// created_at lies in [nowSec-120, nowSec+2]. Counting owner's attributed rows
		// across all directories over [-2m, +2s] ensures alreadyOwned never undercounts
		// relative to transcript expectedCount.
		replayGuard = `
		  AND (
			SELECT COUNT(*) FROM events
			WHERE claim_fingerprint = ? AND tool = ?
			  AND (claimed_conv = ? OR session_id = ?)
			  AND julianday(created_at) BETWEEN julianday(?, 'unixepoch', '-2 minutes') AND julianday(?, 'unixepoch', '+2 seconds')
		  ) < ?`
		args = append(args, fp, tool, owner, owner, nowSec, nowSec, maxOwned)
	}

	query := fmt.Sprintf(`
		UPDATE events SET claimed_conv = ?
		WHERE session_id IN (%s) AND claimed_conv IS NULL AND seq = (
			SELECT CASE WHEN COUNT(*) = 1 THEN MAX(seq) END FROM events
			WHERE claim_fingerprint = ? AND session_id IN (%s, ?) AND tool = ? AND claimed_conv IS NULL
			  AND julianday(created_at) BETWEEN julianday(?, 'unixepoch', '-1 minute') AND julianday(?, 'unixepoch', '+1 second')
		)%s`, anonPlaceholders, anonPlaceholders, replayGuard)
	_, err := q.qe.Exec(query, args...)
	return err
}

// ClaimExecutionReceiptStats attributes an anonymous context tool execution/index/batch
// event by its unique 32-hex executionReceipt for stats only, preserving session_id
// isolation and refusing already-purged rows (claim_fingerprint IS NULL).
func (q Q) ClaimExecutionReceiptStats(owner identity.ConvID, realDirs []string, receipt string) error {
	if owner.IsDefaultOrEmpty() || !isHex32Receipt(receipt) {
		return nil
	}
	anons := dedupAnonSessions(realDirs)
	if len(anons) == 0 {
		return nil
	}
	anonPlaceholders := strings.Repeat("?,", len(anons))
	anonPlaceholders = anonPlaceholders[:len(anonPlaceholders)-1]
	args := make([]any, 0, len(anons)+2)
	args = append(args, owner, receipt)
	for _, sid := range anons {
		args = append(args, sid)
	}
	query := fmt.Sprintf(`
		UPDATE events SET claimed_conv = ?
		WHERE execution_receipt = ?
		  AND session_id IN (%s)
		  AND tool IN ('ctx_execute', 'ctx_index', 'ctx_batch')
		  AND claimed_conv IS NULL
		  AND claim_fingerprint IS NOT NULL`, anonPlaceholders)
	_, err := q.qe.Exec(query, args...)
	return err
}

func (q Q) RecordEvent(e Event) (int64, error) {
	now := time.Now().UTC().Format("2006-01-02T15:04:05.000000000Z")
	sid := cmp.Or(string(e.SessionID), "default")
	wt := cmp.Or(e.Worktree, ".")
	ag := cmp.Or(e.Agent, "antigravity")
	kind := cmp.Or(e.Kind, "tool")
	okInt := 0
	if e.OK {
		okInt = 1
	}
	var exitCode int64
	if e.ExitCode != nil {
		exitCode = int64(*e.ExitCode)
	} else if !e.OK {
		exitCode = 1
	}

	nullStr := func(s string) sql.NullString {
		return sql.NullString{String: s, Valid: s != ""}
	}

	outBytes := e.ReturnedBytes
	if e.OutputBytes != nil {
		outBytes = *e.OutputBytes
	}

	res, err := q.qe.Exec(`
		INSERT INTO events (
			session_id, worktree, agent, kind, tool, key, path, ok, exit_code, bytes, body, turn,
			sandbox_bytes, returned_bytes, output_bytes, execution_receipt, source_id, claim_fingerprint, claimed_conv,
			created_at, accessed_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`,
		sid, wt, ag, kind,
		nullStr(e.Tool), nullStr(e.Key), nullStr(e.Path),
		okInt, exitCode, e.Bytes, nullStr(e.Body), e.Turn,
		e.SandboxBytes, e.ReturnedBytes, outBytes,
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
	if errors.Is(err, sql.ErrNoRows) || (err == nil && q.readWorkspace != "" && !q.matchesWorktree(ev.Worktree, q.readWorkspace)) {
		return nil, nil
	}
	return ev, err
}

func (q Q) RecentEvents(sessionID identity.SessionID, limit int) ([]EventRow, error) {
	return q.RecentEventsSince(sessionID, limit, 0)
}

func (q Q) RecentEventsSince(sessionID identity.SessionID, limit int, since int64) ([]EventRow, error) {
	if limit <= 0 {
		limit = 5
	}
	sid := normSessionID(sessionID)
	var rows *sql.Rows
	var err error
	const cols = `seq, session_id, worktree, agent, kind, tool, key, path, ok, exit_code,
		bytes, body, turn, sandbox_bytes, returned_bytes, execution_receipt, source_id, created_at`
	// Pure delivery counters must not evict failure evidence from the resume window.
	const journalFilter = `kind NOT IN ('retrieval', 'fast_edit', 'guard_retry') AND NOT (kind IN ('fast_check', 'fast_search', 'fast_slice', 'fast_read') AND bytes <= returned_bytes)`
	if since > 0 {
		rows, err = q.qe.Query("SELECT "+cols+" FROM events WHERE julianday(created_at) >= julianday(?) AND "+journalFilter+" ORDER BY seq DESC LIMIT ?", appStartISO(since), limit)
	} else if sid == "all" || sid == "lifetime" {
		rows, err = q.qe.Query("SELECT "+cols+" FROM events WHERE "+journalFilter+" ORDER BY seq DESC LIMIT ?", limit)
	} else if q.readWorkspace != "" {
		args := []any{sid}
		match := q.matchSQL("worktree", q.readWorkspace, &args)
		rows, err = q.qe.Query("SELECT "+cols+" FROM events WHERE session_id = ? AND "+match+" AND "+journalFilter+" ORDER BY seq DESC LIMIT ?", append(args, limit)...)
	} else {
		rows, err = q.qe.Query("SELECT "+cols+" FROM events WHERE session_id = ? AND "+journalFilter+" ORDER BY seq DESC LIMIT ?", sid, limit)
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
