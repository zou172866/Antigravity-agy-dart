package sandbox

import (
	"agy-dart/internal/lazyre"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"agy-dart/internal/security"
	"agy-dart/internal/sqlite"
)

const (
	DefaultArchiveMaxBytes int64 = 32 << 20
	archiveSegmentBytes          = 256 << 10
)

var (
	blankAssignmentLineRE = lazyre.New(`^[\s"'=:]+$`)
	secretPrefixLineRE    = lazyre.New(`(?i)(?:authorization|bearer|(?:api|secret|access|auth|private|encryption|master)[_-]?key|(?:auth|access|refresh|session|bearer|api|secret)[_-]?token|(?:client|api|signing|jwt|webhook|session|cookie|app|token)[_-]?secret|(?:db|database|redis|mysql|postgres(?:ql)?|mongo(?:db)?|smtp|admin|root|auth|app|master)[_-]?pass(?:word|wd)?)[\s"'=:]*$`)
	nonSpaceWordRE        = lazyre.New(`\S+`)
)

func SafeLineBreak(text string) int {
	boundary := strings.LastIndexByte(text, '\n')
	for boundary >= 0 {
		prev := -1
		if boundary > 0 {
			prev = strings.LastIndexByte(text[:boundary], '\n')
		}
		line := strings.TrimSpace(text[prev+1 : boundary])
		if line != "" && !blankAssignmentLineRE.MatchString(line) && !secretPrefixLineRE.MatchString(line) {
			return boundary + 1
		}
		boundary = prev
	}
	return 0
}

func SafeArchiveTail(text string) string {
	start := strings.IndexByte(text, '\n')
	for start != -1 {
		rest := text[start+1:]
		relEnd := strings.IndexByte(rest, '\n')
		if relEnd == -1 {
			return ""
		}
		end := start + 1 + relEnd
		line := text[start+1 : end+1]
		if SafeLineBreak(line) > 0 {
			return text[end+1:]
		}
		start = end
	}
	return ""
}

// RetainedOutputEdges preserves safe line-bounded or word-bounded edges when a
// giant single-line record has no newline to cut on, never emitting a raw
// fragment of a credential token spanning the omitted gap.
func RetainedOutputEdges(head, tail, gap string) string {
	first := head[:SafeLineBreak(head)]
	last := SafeArchiveTail(tail)
	if first == "" && !strings.Contains(head, "\n") {
		sample := head
		if len(sample) > 32768 {
			sample = sample[:32768]
		}
		endSpace := strings.LastIndexByte(sample, ' ')
		endTab := strings.LastIndexByte(sample, '\t')
		end := endSpace
		if endTab > end {
			end = endTab
		}
		if end > 0 {
			redacted, _ := security.Redact(sample[:end])
			first = redacted
		}
	}
	if last == "" && !strings.Contains(strings.TrimRight(tail, " \t\r\n"), "\n") {
		for _, loc := range nonSpaceWordRE.FindAllStringIndex(tail, -1) {
			word := tail[loc[0]:loc[1]]
			if loc[0] == 0 && len(word) < 128 {
				continue
			}
			if SafeLineBreak(word+"\n") == 0 {
				continue
			}
			rest := strings.TrimLeft(tail[loc[1]:], " \t\r\n")
			redacted, _ := security.Redact(rest)
			last = redacted
			break
		}
	}
	return first + gap + last
}

type LargeOutputArchive struct {
	mu         sync.Mutex
	maxBytes   int64
	remaining  int64
	nextStream int
	tmpDir     string
	db         *sql.DB
	failed     bool
	failReason string
}

func NewLargeOutputArchive(maxBytes int64) *LargeOutputArchive {
	if maxBytes <= 0 {
		maxBytes = DefaultArchiveMaxBytes
	}
	return &LargeOutputArchive{
		maxBytes:  maxBytes,
		remaining: maxBytes,
	}
}

func (a *LargeOutputArchive) Remaining() int64 {
	if a == nil {
		return 0
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.remaining
}

func (a *LargeOutputArchive) Failed() (bool, string) {
	if a == nil {
		return false, ""
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.failed, a.failReason
}

func (a *LargeOutputArchive) ensureDB() error {
	if a.db != nil {
		return nil
	}
	if a.failed {
		return errors.New(a.failReason)
	}
	dir, err := os.MkdirTemp("", "agy-dart-archive-*")
	if err != nil {
		a.failed = true
		a.failReason = "temporary archive directory unavailable"
		return err
	}
	dbPath := filepath.Join(dir, "archive.db")
	db, err := sqlite.Open(dbPath, sqlite.Options{BusyTimeout: 2 * time.Second})
	if err != nil {
		_ = os.RemoveAll(dir)
		a.failed = true
		a.failReason = "temporary archive storage unavailable"
		return err
	}
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS parts (
		source_id TEXT NOT NULL,
		ord INTEGER NOT NULL,
		text TEXT NOT NULL,
		PRIMARY KEY(source_id, ord)
	) WITHOUT ROWID`); err != nil {
		_ = db.Close()
		_ = os.RemoveAll(dir)
		a.failed = true
		a.failReason = "temporary archive schema failed"
		return err
	}
	a.tmpDir = dir
	a.db = db
	return nil
}

type ArchiveStream struct {
	archive    *LargeOutputArchive
	sourceID   string
	ord        int
	pending    strings.Builder
	utf8Carry  []byte
	nextCheck  int
	redactions int
	written    int64
	finished   bool
}

func (a *LargeOutputArchive) StartStream(sourceID string) (*ArchiveStream, error) {
	if a == nil {
		return nil, errors.New("nil archive")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.ensureDB(); err != nil {
		return nil, err
	}
	a.nextStream++
	if strings.TrimSpace(sourceID) == "" {
		sourceID = fmt.Sprintf("stream-%d", a.nextStream)
	}
	return &ArchiveStream{
		archive:   a,
		sourceID:  sourceID,
		nextCheck: archiveSegmentBytes,
	}, nil
}

func (s *ArchiveStream) SourceID() string { return s.sourceID }

func (s *ArchiveStream) Redactions() int { return s.redactions }

func (s *ArchiveStream) BytesWritten() int64 { return s.written }

func (s *ArchiveStream) Write(p []byte) (int, error) {
	if len(p) == 0 || s.finished {
		return len(p), nil
	}
	data := p
	if len(s.utf8Carry) > 0 {
		combined := make([]byte, len(s.utf8Carry)+len(p))
		copy(combined, s.utf8Carry)
		copy(combined[len(s.utf8Carry):], p)
		s.utf8Carry = nil
		data = combined
	}
	valid, rem := trimIncompleteUTF8(data)
	if len(rem) > 0 {
		s.utf8Carry = append([]byte(nil), rem...)
	}
	if len(valid) > 0 {
		s.pending.Write(valid)
		if err := s.flush(false); err != nil {
			return len(p), err
		}
	}
	return len(p), nil
}

func (s *ArchiveStream) Finish() error {
	if s.finished {
		return nil
	}
	s.finished = true
	if len(s.utf8Carry) > 0 {
		s.pending.WriteString(strings.ToValidUTF8(string(s.utf8Carry), "\uFFFD"))
		s.utf8Carry = nil
	}
	return s.flush(true)
}

func (s *ArchiveStream) flush(end bool) error {
	if end {
		text := s.pending.String()
		s.pending.Reset()
		return s.saveSegment(text)
	}
	if s.pending.Len() < s.nextCheck {
		return nil
	}
	cur := s.pending.String()
	boundary := SafeLineBreak(cur)
	if boundary > 0 {
		if err := s.saveSegment(cur[:boundary]); err != nil {
			s.pending.Reset()
			return err
		}
		s.pending.Reset()
		s.pending.WriteString(cur[boundary:])
	}
	if int64(s.pending.Len()) > s.archive.maxBytes {
		s.pending.Reset()
		return errors.New("record exceeds archive budget")
	}
	next := s.pending.Len() * 2
	if next < archiveSegmentBytes {
		next = archiveSegmentBytes
	}
	if int64(next) > s.archive.maxBytes {
		next = int(s.archive.maxBytes)
	}
	s.nextCheck = next
	return nil
}

func (s *ArchiveStream) saveSegment(text string) error {
	if text == "" {
		return nil
	}
	redacted, hits := security.Redact(text)
	s.redactions += hits

	s.archive.mu.Lock()
	defer s.archive.mu.Unlock()
	if s.archive.failed || s.archive.db == nil {
		return errors.New("temporary archive unavailable")
	}
	if s.archive.remaining <= 0 {
		return nil
	}
	if int64(len(redacted)) > s.archive.remaining {
		limit := int(s.archive.remaining)
		for limit > 0 && !utf8.RuneStart(redacted[limit]) {
			limit--
		}
		redacted = redacted[:limit]
		if redacted == "" {
			s.archive.remaining = 0
			return nil
		}
	}
	if _, err := s.archive.db.Exec(
		`INSERT INTO parts (source_id, ord, text) VALUES (?, ?, ?)`,
		s.sourceID, s.ord, redacted,
	); err != nil {
		s.archive.failed = true
		s.archive.failReason = "temporary archive write failed"
		return err
	}
	s.ord++
	s.archive.remaining -= int64(len(redacted))
	s.written += int64(len(redacted))
	return nil
}

func (a *LargeOutputArchive) Parts(sourceID string) ([]string, error) {
	if a == nil {
		return nil, nil
	}
	a.mu.Lock()
	db := a.db
	a.mu.Unlock()
	if db == nil {
		return nil, nil
	}
	rows, err := db.Query(`SELECT text FROM parts WHERE source_id = ? ORDER BY ord`, sourceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var part string
		if err := rows.Scan(&part); err != nil {
			return nil, err
		}
		out = append(out, part)
	}
	return out, rows.Err()
}

func (a *LargeOutputArchive) ReadAll(sourceID string) (string, error) {
	parts, err := a.Parts(sourceID)
	if err != nil {
		return "", err
	}
	return strings.Join(parts, ""), nil
}

func (a *LargeOutputArchive) Search(sourceID, query string) ([]string, error) {
	if a == nil || query == "" {
		return nil, nil
	}
	parts, err := a.Parts(sourceID)
	if err != nil {
		return nil, err
	}
	q := strings.ToLower(query)
	var hits []string
	for _, p := range parts {
		if strings.Contains(strings.ToLower(p), q) {
			hits = append(hits, p)
		}
	}
	return hits, nil
}

func (a *LargeOutputArchive) Close() error {
	if a == nil {
		return nil
	}
	a.mu.Lock()
	db := a.db
	dir := a.tmpDir
	a.db = nil
	a.tmpDir = ""
	a.mu.Unlock()

	var closeErr error
	if db != nil {
		closeErr = db.Close()
	}
	if dir != "" {
		if rmErr := os.RemoveAll(dir); closeErr == nil {
			closeErr = rmErr
		}
	}
	return closeErr
}

func trimIncompleteUTF8(b []byte) (valid []byte, rem []byte) {
	n := len(b)
	if n == 0 {
		return b, nil
	}
	i := n - 1
	for i >= 0 && n-i <= 4 && (b[i]&0xc0) == 0x80 {
		i--
	}
	if i < 0 || n-i > 4 {
		return b, nil
	}
	if b[i] < utf8.RuneSelf || utf8.FullRune(b[i:]) {
		return b, nil
	}
	return b[:i], b[i:]
}
