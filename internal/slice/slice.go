package slice

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"

	"agy-dart/internal/index"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/security"
	"agy-dart/internal/utf8cap"
)

const MaxFileBytes = 2 << 20

var ErrTooLarge = errors.New("file exceeds 2 MiB slice limit")

type Range struct {
	Start int `json:"start"`
	End   int `json:"end"`
}

type Request struct {
	Root          pathutil.ConfirmedRoot
	Path          string
	Ranges        []Range
	DenySensitive bool
}

type Segment struct {
	Start int      `json:"start"`
	End   int      `json:"end"`
	Lines []string `json:"lines"`
}

type Response struct {
	File       string    `json:"file"`
	TotalLines int       `json:"totalLines"`
	Segments   []Segment `json:"segments"`
	FromIndex  bool      `json:"fromIndex"`
	Encoding   string    `json:"encoding,omitempty"`
}

func ParseLineRangeSpec(spec string) (string, []Range, error) {
	trimmed := strings.TrimSpace(spec)
	if trimmed == "" {
		return "", nil, errors.New("empty line range spec")
	}
	colonIdx := strings.LastIndexByte(trimmed, ':')
	if colonIdx <= 1 && len(trimmed) >= 2 && ((trimmed[0] >= 'a' && trimmed[0] <= 'z') || (trimmed[0] >= 'A' && trimmed[0] <= 'Z')) && trimmed[1] == ':' {
		return "", nil, fmt.Errorf("missing line ranges in spec %q", spec)
	}
	if colonIdx <= 0 || colonIdx == len(trimmed)-1 {
		return "", nil, fmt.Errorf("invalid line range spec %q", spec)
	}
	filePath := strings.TrimSpace(trimmed[:colonIdx])
	rangePart := strings.TrimSpace(trimmed[colonIdx+1:])
	if filePath == "" || rangePart == "" {
		return "", nil, fmt.Errorf("invalid line range spec %q", spec)
	}

	parts := strings.Split(rangePart, ",")
	ranges := make([]Range, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if dash := strings.IndexByte(part, '-'); dash >= 0 {
			sStr := strings.TrimSpace(part[:dash])
			eStr := strings.TrimSpace(part[dash+1:])
			s, err := strconv.Atoi(sStr)
			if err != nil || s < 1 {
				return "", nil, fmt.Errorf("invalid start line %q in spec %q", sStr, spec)
			}
			e, err := strconv.Atoi(eStr)
			if err != nil || e < s {
				return "", nil, fmt.Errorf("invalid end line %q in spec %q", eStr, spec)
			}
			ranges = append(ranges, Range{Start: s, End: e})
			continue
		}
		n, err := strconv.Atoi(part)
		if err != nil || n < 1 {
			return "", nil, fmt.Errorf("invalid line number %q in spec %q", part, spec)
		}
		ranges = append(ranges, Range{Start: n, End: n})
	}
	if len(ranges) == 0 {
		return "", nil, fmt.Errorf("no line ranges parsed from %q", spec)
	}
	return filePath, ranges, nil
}

func Read(ws *index.Workspace, req Request) (Response, error) {
	sp, err := req.Root.ResolveSafe(req.Path)
	if err != nil {
		return Response{}, err
	}
	return ReadSafe(ws, sp, req.Ranges, req.DenySensitive)
}

func ReadSafe(ws *index.Workspace, sp pathutil.SafePath, ranges []Range, denySensitive bool) (Response, error) {
	text, encoding, indexed, err := ReadText(ws, sp, denySensitive)
	if err != nil {
		return Response{}, err
	}
	lines := SplitLines(text)
	return Response{
		File:       sp.Rel(),
		TotalLines: len(lines),
		Segments:   segments(lines, ranges),
		FromIndex:  indexed,
		Encoding:   encoding,
	}, nil
}

// ReadText applies the slice limit to the original file before decoding or using the index.
func ReadText(ws *index.Workspace, sp pathutil.SafePath, denySensitive bool) (text, encoding string, fromIndex bool, err error) {
	relPosix := sp.Rel()
	if denySensitive && (security.IsSensitivePath(relPosix) || security.IsSensitivePath(string(sp.Real()))) {
		return "", "", false, errors.New("sensitive file denied")
	}

	realTarget := string(sp.Real())
	if err := checkFile(os.Stat(realTarget)); err != nil {
		return "", "", false, err
	}
	if rec, data, ok := ws.ReadFreshByRel(relPosix); ok {
		return string(data), rec.Encoding, rec.Content != nil, nil
	}
	f, err := os.Open(realTarget)
	if err != nil {
		return "", "", false, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err := checkFile(info, err); err != nil {
		return "", "", false, err
	}
	var raw bytes.Buffer
	raw.Grow(int(info.Size()) + bytes.MinRead)
	if _, err := raw.ReadFrom(io.LimitReader(f, MaxFileBytes+1)); err != nil {
		return "", "", false, err
	}
	if raw.Len() > MaxFileBytes {
		return "", "", false, ErrTooLarge
	}
	dec, err := utf8cap.DecodeText(raw.Bytes())
	return dec.Text, dec.Encoding, false, err
}

func checkFile(st os.FileInfo, err error) error {
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() {
		return errors.New("target is not a regular file")
	}
	if st.Size() > MaxFileBytes {
		return ErrTooLarge
	}
	return nil
}

// SplitLines removes CRLF endings and the final empty item after a newline.
func SplitLines(s string) []string {
	lines := strings.Split(s, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	for i := range lines {
		lines[i] = strings.TrimSuffix(lines[i], "\r")
	}
	return lines
}

// segments returns independent copies of the requested line ranges.
func segments(lines []string, ranges []Range) []Segment {
	segs := make([]Segment, len(ranges))
	for i, r := range ranges {
		s, e := max(1, r.Start), r.End
		if e <= 0 || e > len(lines) {
			e = len(lines)
		}
		if s > e {
			segs[i] = Segment{Start: s, End: s, Lines: []string{}}
			continue
		}
		segs[i] = Segment{Start: s, End: e, Lines: slices.Clone(lines[s-1 : e])}
	}
	return segs
}
