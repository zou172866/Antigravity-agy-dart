package slice

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"agy-dart/internal/index"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/security"
	"agy-dart/internal/utf8cap"
)

const maxFileBytes = 2 << 20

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
	relPosix := sp.Rel()
	if denySensitive && (security.IsSensitivePath(relPosix) || security.IsSensitivePath(string(sp.Real()))) {
		return Response{}, errors.New("sensitive file denied")
	}

	var data []byte
	encoding := "utf-8"
	fromIndex := false
	if ws != nil {
		if fid, ok := ws.LookupByRel(relPosix); ok {
			if rec, fresh, freshOk := ws.ReadFreshContent(fid); freshOk {
				data = fresh
				if rec.Encoding != "" {
					encoding = rec.Encoding
				}
				fromIndex = rec.Content != nil
			}
		}
	}
	if data == nil {
		realTarget := string(sp.Real())
		st, sErr := os.Stat(realTarget)
		if sErr != nil {
			return Response{}, sErr
		}
		if !st.Mode().IsRegular() {
			return Response{}, errors.New("target is not a regular file")
		}
		if st.Size() > maxFileBytes {
			return Response{}, errors.New("file exceeds 2 MiB slice limit")
		}
		b, rErr := os.ReadFile(realTarget)
		if rErr != nil {
			return Response{}, rErr
		}
		dec, decErr := utf8cap.DecodeText(b)
		if decErr != nil {
			return Response{}, decErr
		}
		data = dec.Data
		encoding = dec.Encoding
	}

	lines := strings.Split(string(data), "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	for i := range lines {
		lines[i] = strings.TrimSuffix(lines[i], "\r")
	}

	segs := make([]Segment, 0, len(ranges))
	for _, r := range ranges {
		s := r.Start
		e := r.End
		if s < 1 {
			s = 1
		}
		if e <= 0 || e > len(lines) {
			e = len(lines)
		}
		if s > e || s > len(lines) {
			segs = append(segs, Segment{Start: s, End: e, Lines: []string{}})
			continue
		}
		segLines := make([]string, e-s+1)
		copy(segLines, lines[s-1:e])
		segs = append(segs, Segment{Start: s, End: e, Lines: segLines})
	}
	return Response{
		File:       relPosix,
		TotalLines: len(lines),
		Segments:   segs,
		FromIndex:  fromIndex,
		Encoding:   encoding,
	}, nil
}
