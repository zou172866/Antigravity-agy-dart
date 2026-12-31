package search

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"agy-dart/internal/ignore"
	"agy-dart/internal/index"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/security"
	"agy-dart/internal/utf8cap"
)

var ErrStaleCursor = errors.New("Invalid or stale cursor. Restart this single-file text or regex search without cursor.")

// A page is fitted to the final MCP byte budget after all queries finish.
// Keep a restart point for each hit so the caller advances only past delivered rows.
type FilePage struct {
	File       string
	Encoding   string
	Lines      []LineMatch
	More       bool
	scope      [32]byte
	ends       []int64
	firstStart int64
	skip       int
}

func (p *FilePage) cursor(offset int64, line, skip int) string {
	var token [32]byte
	binary.BigEndian.PutUint64(token[:8], uint64(offset))
	binary.BigEndian.PutUint64(token[8:16], uint64(line))
	binary.BigEndian.PutUint32(token[16:20], uint32(skip))
	sum := sha256.Sum256(append(p.scope[:], token[:20]...))
	copy(token[20:], sum[:12])
	return base64.RawURLEncoding.EncodeToString(token[:])
}

func (p *FilePage) CursorAfter(hits int) string {
	if hits == len(p.Lines) && !p.More {
		return ""
	}
	return p.cursor(p.ends[hits-1], p.Lines[hits-1].LineNumber, 0)
}

// Re-read the first match in full when it spans pages. Its prefix can contain
// the only match on that line, and redaction must precede any byte slicing.
func (p *FilePage) CursorWithinFirst(shown int) string {
	return p.cursor(p.firstStart, p.Lines[0].LineNumber-1, p.skip+shown)
}

// PageFile scans a named file without requiring a warm workspace index. A nil
// page delegates directories, non-line modes and legacy encodings to Run.
func PageFile(ctx context.Context, root pathutil.ConfirmedRoot, q Query, cursor string) (*FilePage, error) {
	var fallback error
	if cursor != "" {
		fallback = ErrStaleCursor
	}
	if q.SubPath == "" || (q.Kind != KindText && q.Kind != KindRegex) || q.Output != OutputContent {
		return nil, fallback
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	sp, err := root.ResolveSafe(strings.TrimSpace(q.SubPath))
	if err != nil {
		return nil, fallback
	}
	rel := sp.Rel()
	name := string(sp.Real())
	st, err := os.Stat(name)
	if err != nil || !st.Mode().IsRegular() {
		return nil, fallback
	}
	// Like the workspace walk, do not follow links or open excluded files.
	matcher := ignore.Load(string(root.Real()), ignore.ProfileWalk)
	matcher.IncludeDist(q.ExplicitDist(string(root.Logical())))
	if filepath.Join(string(root.Real()), filepath.FromSlash(rel)) != name || strings.HasPrefix(filepath.Base(rel), ".") ||
		(q.DenySensitive && security.IsSensitivePath(rel)) || matcher.Ignored(rel, false) || !matchesPathFilter(rel, rel, q) {
		return &FilePage{}, fallback
	}
	match, err := compileQueryMatcher(q)
	if err != nil {
		return nil, err
	}
	stamp, err := index.ReadStamp(name)
	if err != nil {
		return nil, err
	}
	limit, _ := q.resultLimits(true)
	q.MaxResults = 0 // A different page size does not change the match set.
	scope, err := json.Marshal([]any{root.Real(), name, stamp, q})
	if err != nil {
		return nil, err
	}
	page := &FilePage{File: rel, scope: sha256.Sum256(scope)}
	var offset int64
	var lineNo int
	if cursor != "" {
		raw, err := base64.RawURLEncoding.DecodeString(cursor)
		if err != nil || len(raw) != 32 {
			return nil, ErrStaleCursor
		}
		offset = int64(binary.BigEndian.Uint64(raw[:8]))
		lineNo = int(binary.BigEndian.Uint64(raw[8:16]))
		page.skip = int(binary.BigEndian.Uint32(raw[16:20]))
		if offset < 0 || offset >= stamp.Size || lineNo < 0 || page.cursor(offset, lineNo, page.skip) != cursor {
			return nil, ErrStaleCursor
		}
	}
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if q.ContextLines > 0 || (q.Kind == KindRegex && q.Multiline) {
		if stamp.Size > index.MaxFileBytes {
			return nil, fmt.Errorf("file exceeds the %d MiB multiline/context limit. Use a line search without contextLines", index.MaxFileBytes>>20)
		}
		data, err := io.ReadAll(io.LimitReader(f, index.MaxFileBytes+1))
		if err != nil {
			return nil, err
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		decoded, err := utf8cap.DecodeText(data)
		if err != nil {
			return nil, fallback
		}
		page.Encoding = decoded.Encoding
		page.contextRows(decoded.Data, q, match, offset, lineNo, limit)
	} else if err := page.scanLines(ctx, f, match, offset, lineNo, limit); err != nil {
		if errors.Is(err, utf8cap.ErrUnsupportedEncoding) {
			return nil, fallback
		}
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if after, err := index.ReadStamp(name); err != nil || after != stamp {
		return nil, ErrStaleCursor
	}
	if page.skip > 0 {
		if len(page.Lines) == 0 || page.skip > len(page.Lines[0].Text) {
			return nil, ErrStaleCursor
		}
		page.Lines[0].Text = page.Lines[0].Text[page.skip:]
	}
	return page, nil
}

// Preserve cross-line regex anchors and merged context windows by matching
// the original bounded input. Here the restart position counts prior hits,
// and lineNo excludes already delivered context. Look ahead by one hit so
// the next page's first match never becomes this page's trailing context.
func (p *FilePage) contextRows(data []byte, q Query, m compiledMatcher, offset int64, lineNo, limit int) {
	p.firstStart = offset
	rows, _, _ := matchContentLines(data, q, m, int(offset)+limit+1, q.ContextLines)
	through := 0
	for _, line := range rows {
		if line.LineNumber <= lineNo {
			continue
		}
		if limit == 0 && (line.IsMatch || line.LineNumber > through) {
			p.More = true
			break
		}
		if line.IsMatch {
			through = line.LineNumber + q.ContextLines
			limit--
			offset++
		}
		line.Text, _ = security.Redact(line.Text)
		p.Lines = append(p.Lines, line)
		p.ends = append(p.ends, offset)
	}
}

func (page *FilePage) scanLines(ctx context.Context, f *os.File, match compiledMatcher, offset int64, lineNo, limit int) error {
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return err
	}
	scan := bufio.NewScanner(f)
	scan.Buffer(make([]byte, 64<<10), index.MaxFileBytes+1)
	var start int64
	scan.Split(func(data []byte, eof bool) (int, []byte, error) {
		n, tok, err := bufio.ScanLines(data, eof)
		start = offset
		offset += int64(n)
		return n, tok, err
	})
	var bytesShown int
	for scan.Scan() {
		if err := ctx.Err(); err != nil {
			return err
		}
		lineNo++
		line := scan.Bytes()
		if lineNo == 1 {
			line = bytes.TrimPrefix(line, []byte("\xef\xbb\xbf"))
		}
		if !utf8.Valid(line) {
			// An ASCII first page may precede GB18030 text. Keep the
			// scanner's raw file offsets, even when the decoded size differs.
			decoded, err := utf8cap.DecodeText(line)
			if err != nil || decoded.Encoding != "gb18030" {
				return utf8cap.ErrUnsupportedEncoding
			}
			line, page.Encoding = decoded.Data, decoded.Encoding
		} else if utf8cap.IsLikelyBinary(line) {
			return utf8cap.ErrUnsupportedEncoding
		}
		if !match.lineBytesFn(line) {
			continue
		}
		if len(page.Lines) == limit || bytesShown >= utf8cap.MaxWireBytes {
			page.More = true
			break
		}
		text, _ := security.Redact(string(line))
		if len(page.Lines) == 0 {
			page.firstStart = start
		}
		page.Lines = append(page.Lines, LineMatch{LineNumber: lineNo, Text: text, IsMatch: true})
		page.ends = append(page.ends, offset)
		bytesShown += len(text)
	}
	if err := scan.Err(); err != nil {
		return fmt.Errorf("cannot read complete search line: %w", err)
	}
	return nil
}
