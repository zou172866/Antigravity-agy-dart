package search

import (
	"agy-dart/internal/lazyre"
	"bytes"
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"regexp/syntax"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/coregx/coregex"

	"agy-dart/internal/ignore"
	"agy-dart/internal/index"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/security"
	"agy-dart/internal/utf8cap"
)

const maxFileBytes = 2 << 20

type Kind uint8

const (
	KindText Kind = iota
	KindRegex
	KindGlob
	KindFuzzy
	KindGit
	KindSymbol
	KindRelated
)

func (k Kind) String() string {
	switch k {
	case KindText:
		return "text"
	case KindRegex:
		return "regex"
	case KindGlob:
		return "glob"
	case KindFuzzy:
		return "fuzzy"
	case KindGit:
		return "git"
	case KindSymbol:
		return "symbol"
	case KindRelated:
		return "related"
	default:
		return "unknown"
	}
}

func ParseKind(s string) (Kind, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "text":
		return KindText, nil
	case "regex":
		return KindRegex, nil
	case "glob":
		return KindGlob, nil
	case "fuzzy":
		return KindFuzzy, nil
	case "git":
		return KindGit, nil
	case "symbol":
		return KindSymbol, nil
	case "related":
		return KindRelated, nil
	default:
		return KindText, fmt.Errorf("unknown search kind %q", s)
	}
}

type OutputMode uint8

const (
	OutputContent OutputMode = iota
	OutputFilesWithMatches
	OutputCount
)

func (o OutputMode) String() string {
	switch o {
	case OutputContent:
		return "content"
	case OutputFilesWithMatches:
		return "files_with_matches"
	case OutputCount:
		return "count"
	default:
		return "content"
	}
}

type SortBy uint8

const (
	SortPath SortBy = iota
	SortMtime
)

func (s SortBy) String() string {
	switch s {
	case SortPath:
		return "path"
	case SortMtime:
		return "mtime"
	default:
		return "path"
	}
}

type Query struct {
	Kind          Kind
	Pattern       string
	GitArgs       []string
	SubPath       string
	Glob          string
	FileType      string
	CaseSensitive bool
	Multiline     bool
	Output        OutputMode
	Sort          SortBy
	ContextLines  int
	MaxResults    int
	DenySensitive bool
}

type LineMatch struct {
	LineNumber int    `json:"lineNumber"`
	Text       string `json:"text"`
	IsMatch    bool   `json:"isMatch"`
}

type FileMatch struct {
	File     string      `json:"file"`
	Count    int         `json:"count"`
	Encoding string      `json:"encoding,omitempty"`
	Lines    []LineMatch `json:"lines,omitempty"`
}

type Result struct {
	Files        []FileMatch `json:"files"`
	TotalMatches int         `json:"totalMatches"`
	Truncated    bool        `json:"truncated"`
	Engine       string      `json:"engine"`
	GitOutput    string      `json:"gitOutput,omitempty"`
}

func clampInt(v, def, minV, maxV int) int {
	if v == 0 {
		return def
	}
	if v < minV {
		return minV
	}
	if v > maxV {
		return maxV
	}
	return v
}

func clampContext(v int) int {
	if v < 0 {
		return 0
	}
	if v > 20 {
		return 20
	}
	return v
}

func normalizeSubPath(root, sub string) (string, error) {
	trimmed := strings.TrimSpace(sub)
	if trimmed == "" {
		return "", nil
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	abs := trimmed
	if !filepath.IsAbs(abs) {
		abs = filepath.Join(absRoot, trimmed)
	} else {
		abs = filepath.Clean(abs)
	}
	rel, err := filepath.Rel(absRoot, abs)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("search path %q escapes workspace root", sub)
	}
	if rel == "." {
		return "", nil
	}
	return strings.TrimSuffix(filepath.ToSlash(rel), "/"), nil
}

var (
	defaultLockfiles = map[string]bool{
		"package-lock.json": true,
		"pnpm-lock.yaml":    true,
		"yarn.lock":         true,
		"bun.lock":          true,
		"bun.lockb":         true,
		"cargo.lock":        true,
		"go.sum":            true,
		"uv.lock":           true,
		"poetry.lock":       true,
		"composer.lock":     true,
		"gemfile.lock":      true,
		"podfile.lock":      true,
	}
	defaultMinifiedSuffixes = []string{".min.js", ".min.css", ".min.mjs", ".min.cjs"}
	globTargetsLockRE       = lazyre.New(`(?i)(?:^|[^a-z0-9])lock(?:file|b|(?:$|[^a-z0-9/\\]))|go\.sum|\.sum\b`)
	globTargetsMinRE        = lazyre.New(`(?i)\.min(?:\.|[*?[{}]|,|$)|\.\{(?:[^}]*,)?min(?:\.|[*?[{]|[,}])`)
	globTargetsMapRE        = lazyre.New(`(?i)\.map(?:[^a-z0-9]|$)|\.\{(?:[^}]*,)?map(?:[*?[{]|[,}])`)
)

type noiseExcludeFlags struct {
	lockfiles  bool
	minified   bool
	sourcemaps bool
}

func resolveNoiseExcludeFlags(q Query, targetsSingleFile bool) noiseExcludeFlags {
	if targetsSingleFile {
		return noiseExcludeFlags{}
	}
	if q.Kind != KindText && q.Kind != KindRegex && q.Kind != KindSymbol {
		return noiseExcludeFlags{}
	}
	positiveGlob := ""
	if q.Glob != "" && !strings.HasPrefix(q.Glob, "!") {
		positiveGlob = q.Glob
	}
	ft := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(q.FileType), "."))
	return noiseExcludeFlags{
		lockfiles:  !(positiveGlob != "" && globTargetsLockRE.MatchString(positiveGlob)) && ft != "lock" && ft != "lockb" && ft != "sum",
		minified:   !(positiveGlob != "" && globTargetsMinRE.MatchString(positiveGlob)),
		sourcemaps: !(positiveGlob != "" && globTargetsMapRE.MatchString(positiveGlob)) && ft != "map",
	}
}

func (f noiseExcludeFlags) excludes(relPosix string) bool {
	if !f.lockfiles && !f.minified && !f.sourcemaps {
		return false
	}
	lower := strings.ToLower(path.Base(relPosix))
	if f.lockfiles && defaultLockfiles[lower] {
		return true
	}
	if f.minified {
		for _, suf := range defaultMinifiedSuffixes {
			if strings.HasSuffix(lower, suf) {
				return true
			}
		}
	}
	if f.sourcemaps && strings.HasSuffix(lower, ".map") {
		return true
	}
	return false
}

// BuildSymbolRegexPattern wraps sym in word boundaries when edges are identifier characters.
func BuildSymbolRegexPattern(sym string) string {
	if sym == "" {
		return ""
	}
	prefix := ""
	first := sym[0]
	if (first >= 'A' && first <= 'Z') || (first >= 'a' && first <= 'z') || (first >= '0' && first <= '9') || first == '_' {
		prefix = `\b`
	}
	suffix := ""
	last := sym[len(sym)-1]
	if (last >= 'A' && last <= 'Z') || (last >= 'a' && last <= 'z') || (last >= '0' && last <= '9') || last == '_' {
		suffix = `\b`
	}
	return prefix + regexp.QuoteMeta(sym) + suffix
}

func matchesPathFilter(relPosix, subPrefix string, q Query) bool {
	if subPrefix != "" && relPosix != subPrefix && !strings.HasPrefix(relPosix, subPrefix+"/") {
		return false
	}
	if !ignore.MatchesFileType(relPosix, q.FileType) {
		return false
	}
	if q.Glob != "" {
		neg := strings.HasPrefix(q.Glob, "!")
		pat := strings.TrimPrefix(q.Glob, "!")
		matched := ignore.GlobMatch(pat, relPosix)
		if !matched && !strings.Contains(pat, "/") {
			matched = ignore.GlobMatch(pat, filepath.Base(relPosix))
		}
		if neg {
			if matched {
				return false
			}
		} else if !matched {
			return false
		}
	}
	return true
}

type compiledMatcher struct {
	re          *regexp.Regexp
	cre         *coregex.Regexp
	lineBytesFn func([]byte) bool
	mayMatchBuf func([]byte) bool
	isRegex     bool
}

var (
	utf8DottedCapIBytes = []byte{0xc4, 0xb0}
	utf8LongSBytes      = []byte{0xc5, 0xbf}
	utf8KelvinSignBytes = []byte{0xe2, 0x84, 0xaa}
)

func isASCIIBytes(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

func containsASCIIByte(s string, a, b byte) bool {
	for i := 0; i < len(s); i++ {
		if s[i] == a || s[i] == b {
			return true
		}
	}
	return false
}

func bytesContainsASCIIFold(haystack, lowerNeedle []byte) bool {
	n := len(lowerNeedle)
	if n == 0 {
		return true
	}
	if len(haystack) < n {
		return false
	}
	first := lowerNeedle[0]
	firstUpper := first
	if first >= 'a' && first <= 'z' {
		firstUpper = first - 32
	}
	limit := len(haystack) - n
	if first == firstUpper {
		for i := 0; i <= limit; {
			off := bytes.IndexByte(haystack[i:limit+1], first)
			if off < 0 {
				return false
			}
			idx := i + off
			matched := true
			for j := 1; j < n; j++ {
				c := haystack[idx+j]
				if c >= 'A' && c <= 'Z' {
					c += 32
				}
				if c != lowerNeedle[j] {
					matched = false
					break
				}
			}
			if matched {
				return true
			}
			i = idx + 1
		}
		return false
	}
	for i := 0; i <= limit; i++ {
		c := haystack[i]
		if c != first && c != firstUpper {
			continue
		}
		matched := true
		for j := 1; j < n; j++ {
			hc := haystack[i+j]
			if hc >= 'A' && hc <= 'Z' {
				hc += 32
			}
			if hc != lowerNeedle[j] {
				matched = false
				break
			}
		}
		if matched {
			return true
		}
	}
	return false
}

type literalBranch struct {
	raw        []byte
	lower      []byte
	foldCase   bool
	needLongS  bool
	needKelvin bool
}

func extractPureLiteralBranches(re *syntax.Regexp) ([]literalBranch, bool) {
	if re == nil {
		return nil, false
	}
	switch re.Op {
	case syntax.OpCapture:
		if len(re.Sub) == 1 {
			return extractPureLiteralBranches(re.Sub[0])
		}
		return nil, false
	case syntax.OpLiteral:
		lit := string(re.Rune)
		if lit == "" || strings.ContainsAny(lit, "\r\n") {
			return nil, false
		}
		fold := (re.Flags & syntax.FoldCase) != 0
		if fold && !isASCIIBytes(lit) {
			return nil, false
		}
		b := literalBranch{
			raw:      []byte(lit),
			foldCase: fold,
		}
		if fold {
			b.lower = []byte(strings.ToLower(lit))
			b.needLongS = containsASCIIByte(lit, 's', 'S')
			b.needKelvin = containsASCIIByte(lit, 'k', 'K')
		}
		return []literalBranch{b}, true
	case syntax.OpAlternate:
		if len(re.Sub) == 0 || len(re.Sub) > 16 {
			return nil, false
		}
		out := make([]literalBranch, 0, len(re.Sub))
		for _, sub := range re.Sub {
			bs, ok := extractPureLiteralBranches(sub)
			if !ok {
				return nil, false
			}
			out = append(out, bs...)
		}
		return out, len(out) > 0
	default:
		return nil, false
	}
}

func matchLiteralBranch(buf []byte, b literalBranch) bool {
	if !b.foldCase {
		return bytes.Contains(buf, b.raw)
	}
	if bytesContainsASCIIFold(buf, b.lower) {
		return true
	}
	return (b.needLongS && bytes.Contains(buf, utf8LongSBytes)) ||
		(b.needKelvin && bytes.Contains(buf, utf8KelvinSignBytes))
}

func extractBufPreFilter(re *syntax.Regexp) func([]byte) bool {
	if re == nil {
		return nil
	}
	switch re.Op {
	case syntax.OpCapture, syntax.OpPlus:
		if len(re.Sub) == 1 {
			return extractBufPreFilter(re.Sub[0])
		}
		return nil
	case syntax.OpRepeat:
		if re.Min >= 1 && len(re.Sub) == 1 {
			return extractBufPreFilter(re.Sub[0])
		}
		return nil
	case syntax.OpLiteral:
		lit := string(re.Rune)
		if len(lit) < 2 || strings.ContainsAny(lit, "\r\n") {
			return nil
		}
		fold := (re.Flags & syntax.FoldCase) != 0
		if fold && !isASCIIBytes(lit) {
			return nil
		}
		b := literalBranch{raw: []byte(lit), foldCase: fold}
		if fold {
			b.lower = []byte(strings.ToLower(lit))
			b.needLongS = containsASCIIByte(lit, 's', 'S')
			b.needKelvin = containsASCIIByte(lit, 'k', 'K')
		}
		return func(buf []byte) bool { return matchLiteralBranch(buf, b) }
	case syntax.OpConcat:
		var bestLit string
		var bestFold bool
		for _, sub := range re.Sub {
			for sub.Op == syntax.OpCapture && len(sub.Sub) == 1 {
				sub = sub.Sub[0]
			}
			if sub.Op != syntax.OpLiteral {
				continue
			}
			lit := string(sub.Rune)
			if len(lit) <= len(bestLit) || strings.ContainsAny(lit, "\r\n") {
				continue
			}
			fold := (sub.Flags & syntax.FoldCase) != 0
			if fold && !isASCIIBytes(lit) {
				continue
			}
			bestLit = lit
			bestFold = fold
		}
		if len(bestLit) >= 2 {
			b := literalBranch{raw: []byte(bestLit), foldCase: bestFold}
			if bestFold {
				b.lower = []byte(strings.ToLower(bestLit))
				b.needLongS = containsASCIIByte(bestLit, 's', 'S')
				b.needKelvin = containsASCIIByte(bestLit, 'k', 'K')
			}
			return func(buf []byte) bool { return matchLiteralBranch(buf, b) }
		}
		return nil
	case syntax.OpAlternate:
		if len(re.Sub) == 0 || len(re.Sub) > 16 {
			return nil
		}
		subs := make([]func([]byte) bool, 0, len(re.Sub))
		for _, sub := range re.Sub {
			fn := extractBufPreFilter(sub)
			if fn == nil {
				return nil
			}
			subs = append(subs, fn)
		}
		return func(buf []byte) bool {
			for _, fn := range subs {
				if fn(buf) {
					return true
				}
			}
			return false
		}
	default:
		return nil
	}
}

func buildRegexMatcher(re *regexp.Regexp, multiline bool) compiledMatcher {
	m := compiledMatcher{
		re:          re,
		lineBytesFn: re.Match,
		isRegex:     true,
	}
	if isASCIIBytes(re.String()) {
		if cre, err := coregex.Compile(re.String()); err == nil {
			m.cre = cre
			m.lineBytesFn = cre.Match
		}
	}
	parsed, err := syntax.Parse(re.String(), syntax.Perl)
	if err != nil {
		return m
	}
	if !multiline {
		if branches, ok := extractPureLiteralBranches(parsed); ok {
			m.mayMatchBuf = func(buf []byte) bool {
				for _, b := range branches {
					if matchLiteralBranch(buf, b) {
						return true
					}
				}
				return false
			}
			m.lineBytesFn = func(buf []byte) bool {
				for _, b := range branches {
					if !b.foldCase {
						if bytes.Contains(buf, b.raw) {
							return true
						}
						continue
					}
					if bytesContainsASCIIFold(buf, b.lower) {
						return true
					}
					if (b.needLongS && bytes.Contains(buf, utf8LongSBytes)) ||
						(b.needKelvin && bytes.Contains(buf, utf8KelvinSignBytes)) {
						return re.Match(buf)
					}
				}
				return false
			}
			return m
		}
	}
	m.mayMatchBuf = extractBufPreFilter(parsed)
	return m
}

func compileQueryMatcher(q Query) (compiledMatcher, error) {
	if q.Kind == KindSymbol {
		sym := strings.TrimSpace(q.Pattern)
		if sym == "" {
			return compiledMatcher{}, fmt.Errorf("symbol 'pattern' must be a non-empty identifier")
		}
		re, err := security.CompileUserRegex(BuildSymbolRegexPattern(sym), q.CaseSensitive, false)
		if err != nil {
			return compiledMatcher{}, fmt.Errorf("ERROR: %w", err)
		}
		return buildRegexMatcher(re, false), nil
	}
	if q.Kind == KindRegex {
		re, err := security.CompileUserRegex(q.Pattern, q.CaseSensitive, q.Multiline)
		if err != nil {
			return compiledMatcher{}, fmt.Errorf("ERROR: %w", err)
		}
		return buildRegexMatcher(re, q.Multiline), nil
	}
	if q.CaseSensitive {
		needle := []byte(q.Pattern)
		fn := func(buf []byte) bool { return bytes.Contains(buf, needle) }
		return compiledMatcher{lineBytesFn: fn, mayMatchBuf: fn}, nil
	}
	lowNeedle := strings.ToLower(q.Pattern)
	if isASCIIBytes(q.Pattern) {
		lowerBytes := []byte(lowNeedle)
		needI := containsASCIIByte(lowNeedle, 'i', 'I')
		needK := containsASCIIByte(lowNeedle, 'k', 'K')
		fn := func(buf []byte) bool {
			if bytesContainsASCIIFold(buf, lowerBytes) {
				return true
			}
			if (needI && bytes.Contains(buf, utf8DottedCapIBytes)) ||
				(needK && bytes.Contains(buf, utf8KelvinSignBytes)) {
				return strings.Contains(strings.ToLower(string(buf)), lowNeedle)
			}
			return false
		}
		return compiledMatcher{lineBytesFn: fn, mayMatchBuf: fn}, nil
	}
	return compiledMatcher{
		lineBytesFn: func(line []byte) bool { return strings.Contains(strings.ToLower(string(line)), lowNeedle) },
	}, nil
}

func matchContentLines(data []byte, q Query, m compiledMatcher, perFileCap int, contextLines int) ([]LineMatch, int, bool) {
	if len(data) == 0 {
		return nil, 0, false
	}
	if m.mayMatchBuf != nil && !m.mayMatchBuf(data) {
		return nil, 0, false
	}

	summary := q.Output == OutputCount || q.Output == OutputFilesWithMatches
	if q.Multiline && m.isRegex {
		content := strings.ReplaceAll(string(data), "\r\n", "\n")
		if q.Output == OutputFilesWithMatches {
			matched := false
			if m.cre != nil {
				matched = m.cre.MatchString(content)
			} else {
				matched = m.re.MatchString(content)
			}
			if matched {
				return nil, 1, false
			}
			return nil, 0, false
		}
		var locs [][]int
		if m.cre != nil {
			locs = m.cre.FindAllStringIndex(content, -1)
		} else {
			locs = m.re.FindAllStringIndex(content, -1)
		}
		if len(locs) == 0 {
			return nil, 0, false
		}
		rawLines := strings.Split(content, "\n")
		if len(rawLines) > 0 && rawLines[len(rawLines)-1] == "" {
			rawLines = rawLines[:len(rawLines)-1]
		}
		count := 0
		truncated := false
		matchedIndices := make([]int, 0, 8)
		lineStart := 0
		lineIdx := 0
		seenLine := -1
		for _, loc := range locs {
			pos := loc[0]
			for lineIdx < len(rawLines) && lineStart+len(rawLines[lineIdx])+1 <= pos {
				lineStart += len(rawLines[lineIdx]) + 1
				lineIdx++
			}
			if lineIdx >= len(rawLines) {
				break
			}
			count++
			if summary {
				continue
			}
			if lineIdx != seenLine {
				if len(matchedIndices) == perFileCap {
					truncated = true
					break
				}
				matchedIndices = append(matchedIndices, lineIdx)
				seenLine = lineIdx
			}
		}
		if count == 0 || summary {
			return nil, count, truncated
		}
		return buildContextLineMatches(rawLines, matchedIndices, contextLines), len(matchedIndices), truncated
	}

	if contextLines == 0 || summary {
		count := 0
		truncated := false
		var lines []LineMatch
		if !summary {
			lines = make([]LineMatch, 0, min(perFileCap, 8))
		}
		lineNo := 0
		for pos := 0; pos < len(data); {
			lineNo++
			nl := bytes.IndexByte(data[pos:], '\n')
			var end, next int
			if nl < 0 {
				end = len(data)
				next = len(data)
			} else {
				end = pos + nl
				next = end + 1
			}
			line := data[pos:end]
			if len(line) > 0 && line[len(line)-1] == '\r' {
				line = line[:len(line)-1]
			}
			pos = next
			if !m.lineBytesFn(line) {
				continue
			}
			count++
			if q.Output == OutputFilesWithMatches {
				return nil, 1, false
			}
			if summary {
				continue
			}
			if len(lines) == perFileCap {
				truncated = true
				break
			}
			lines = append(lines, LineMatch{LineNumber: lineNo, Text: string(line), IsMatch: true})
		}
		if count == 0 || summary {
			return nil, count, truncated
		}
		return lines, len(lines), truncated
	}

	type lineSpan struct {
		start int
		end   int
	}
	spans := make([]lineSpan, 0, 64)
	matchedIndices := make([]int, 0, 8)
	truncated := false
	for pos := 0; pos < len(data); {
		nl := bytes.IndexByte(data[pos:], '\n')
		var end, next int
		if nl < 0 {
			end = len(data)
			next = len(data)
		} else {
			end = pos + nl
			next = end + 1
		}
		lineEnd := end
		if lineEnd > pos && data[lineEnd-1] == '\r' {
			lineEnd--
		}
		idx := len(spans)
		spans = append(spans, lineSpan{start: pos, end: lineEnd})
		line := data[pos:lineEnd]
		pos = next
		if truncated {
			if len(matchedIndices) > 0 && idx > matchedIndices[len(matchedIndices)-1]+contextLines {
				break
			}
			continue
		}
		if !m.lineBytesFn(line) {
			continue
		}
		if len(matchedIndices) == perFileCap {
			truncated = true
			continue
		}
		matchedIndices = append(matchedIndices, idx)
	}
	if len(matchedIndices) == 0 {
		return nil, 0, truncated
	}
	lineSet := make(map[int]LineMatch, len(matchedIndices)*(1+2*contextLines))
	for _, mIdx := range matchedIndices {
		from := mIdx - contextLines
		if from < 0 {
			from = 0
		}
		to := mIdx + contextLines
		if to >= len(spans) {
			to = len(spans) - 1
		}
		for j := from; j <= to; j++ {
			ln := j + 1
			prev, ok := lineSet[ln]
			if j == mIdx {
				sp := spans[j]
				lineSet[ln] = LineMatch{LineNumber: ln, Text: string(data[sp.start:sp.end]), IsMatch: true}
			} else if !ok || !prev.IsMatch {
				sp := spans[j]
				lineSet[ln] = LineMatch{LineNumber: ln, Text: string(data[sp.start:sp.end]), IsMatch: false}
			}
		}
	}
	lines := make([]LineMatch, 0, len(lineSet))
	for _, lm := range lineSet {
		lines = append(lines, lm)
	}
	sort.Slice(lines, func(i, j int) bool { return lines[i].LineNumber < lines[j].LineNumber })
	return lines, len(matchedIndices), truncated
}

func buildContextLineMatches(rawLines []string, matchedIndices []int, contextLines int) []LineMatch {
	lineSet := make(map[int]LineMatch, len(matchedIndices)*(1+2*contextLines))
	for _, mIdx := range matchedIndices {
		from := mIdx - contextLines
		if from < 0 {
			from = 0
		}
		to := mIdx + contextLines
		if to >= len(rawLines) {
			to = len(rawLines) - 1
		}
		for j := from; j <= to; j++ {
			ln := j + 1
			prev, ok := lineSet[ln]
			if j == mIdx {
				lineSet[ln] = LineMatch{LineNumber: ln, Text: rawLines[j], IsMatch: true}
			} else if !ok || !prev.IsMatch {
				lineSet[ln] = LineMatch{LineNumber: ln, Text: rawLines[j], IsMatch: false}
			}
		}
	}
	lines := make([]LineMatch, 0, len(lineSet))
	for _, lm := range lineSet {
		lines = append(lines, lm)
	}
	sort.Slice(lines, func(i, j int) bool { return lines[i].LineNumber < lines[j].LineNumber })
	return lines
}

func Run(ctx context.Context, ws *index.Workspace, root pathutil.Abs, q Query) (Result, error) {
	if q.Kind == KindGit {
		args := q.GitArgs
		if len(args) == 0 && strings.TrimSpace(q.Pattern) != "" {
			var tErr error
			args, tErr = security.TokenizeGitArgs(strings.TrimSpace(q.Pattern))
			if tErr != nil {
				return Result{}, tErr
			}
		}
		r := root
		if r == "" && ws != nil {
			r = ws.Root()
		}
		if q.SubPath != "" && r != "" {
			if _, err := normalizeSubPath(string(r), q.SubPath); err != nil {
				return Result{}, err
			}
		}
		return RunGit(ctx, r, args, q.MaxResults, q.DenySensitive)
	}
	if q.Kind == KindRelated {
		return Result{}, fmt.Errorf("related query is handled at the fasttools layer")
	}
	if ws != nil {
		return RunIndexed(ws, q)
	}
	return ColdSearchCtx(ctx, string(root), q)
}

func RunIndexed(ws *index.Workspace, q Query) (Result, error) {
	ws.RecordHit()
	maxResults := clampInt(q.MaxResults, 40, 1, 200)
	contextLines := clampContext(q.ContextLines)
	perFileCap := maxResults
	if perFileCap > 50 {
		perFileCap = 50
	}
	subPrefix, err := normalizeSubPath(string(ws.Root()), q.SubPath)
	if err != nil {
		return Result{}, err
	}
	targetsFile := false
	if subPrefix != "" {
		if _, ok := ws.LookupByRel(subPrefix); ok {
			targetsFile = true
		} else if st, sErr := os.Stat(filepath.Join(string(ws.Root()), filepath.FromSlash(subPrefix))); sErr == nil && st.Mode().IsRegular() {
			targetsFile = true
		}
	}
	noise := resolveNoiseExcludeFlags(q, targetsFile)
	engine := "index-" + string(ws.Mode())

	if q.Kind == KindGlob || q.Kind == KindFuzzy {
		return runPathQuery(ws.FilesSnapshot(), subPrefix, q, maxResults, engine), nil
	}

	matcher, err := compileQueryMatcher(q)
	if err != nil {
		return Result{}, err
	}

	var candFids []uint32
	if q.Kind == KindText {
		if cands, ok := ws.LookupCandidates(q.Pattern, q.CaseSensitive); ok {
			candFids = cands
		}
	} else if matcher.re != nil {
		if cands, ok := lookupRegexCandidates(ws, matcher.re.String()); ok {
			candFids = cands
		}
	}
	files := ws.FilesSnapshot()
	if candFids == nil {
		candFids = make([]uint32, len(files))
		for i := range files {
			candFids[i] = uint32(i)
		}
	}
	if len(candFids) > 1 && (ws.OrderDirty() || q.Sort == SortMtime) {
		sort.Slice(candFids, func(i, j int) bool {
			ai, aj := int(candFids[i]), int(candFids[j])
			if ai < 0 || ai >= len(files) || aj < 0 || aj >= len(files) {
				return ai < aj
			}
			if q.Sort == SortMtime && files[ai].ModTime != files[aj].ModTime {
				return files[ai].ModTime > files[aj].ModTime
			}
			return files[ai].RelPosix < files[aj].RelPosix
		})
	}

	summary := q.Output == OutputCount || q.Output == OutputFilesWithMatches
	res := Result{Engine: engine}
	for _, ufid := range candFids {
		fid := int(ufid)
		if fid < 0 || fid >= len(files) {
			continue
		}
		rec := files[fid]
		if q.DenySensitive && (rec.Sensitive || security.IsSensitivePath(rec.RelPosix)) {
			continue
		}
		if noise.excludes(rec.RelPosix) {
			continue
		}
		if !matchesPathFilter(rec.RelPosix, subPrefix, q) {
			continue
		}
		freshRec, data, ok := ws.ReadFreshContent(fid)
		if !ok {
			continue
		}
		budget := maxResults - res.TotalMatches
		if !summary && budget <= 0 {
			res.Truncated = true
			break
		}
		capForFile := perFileCap
		if !summary && budget < capForFile {
			capForFile = budget
		}
		lines, cnt, fileTrunc := matchContentLines(data, q, matcher, capForFile, contextLines)
		if cnt == 0 {
			continue
		}
		enc := ""
		if freshRec.Encoding != "" && freshRec.Encoding != "utf-8" {
			enc = freshRec.Encoding
		}
		if summary {
			if len(res.Files) >= maxResults {
				res.Truncated = true
				break
			}
			res.Files = append(res.Files, FileMatch{File: rec.RelPosix, Count: cnt, Encoding: enc})
			continue
		}
		if fileTrunc {
			res.Truncated = true
		}
		res.Files = append(res.Files, FileMatch{File: rec.RelPosix, Count: cnt, Encoding: enc, Lines: lines})
		res.TotalMatches += cnt
		if res.TotalMatches >= maxResults {
			res.Truncated = true
			break
		}
	}
	return res, nil
}

func ColdSearch(root string, q Query) (Result, error) {
	return ColdSearchCtx(context.Background(), root, q)
}

func ColdSearchCtx(ctx context.Context, root string, q Query) (Result, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return Result{}, err
	}
	maxResults := clampInt(q.MaxResults, 40, 1, 200)
	contextLines := clampContext(q.ContextLines)
	perFileCap := maxResults
	if perFileCap > 50 {
		perFileCap = 50
	}
	subPrefix, err := normalizeSubPath(absRoot, q.SubPath)
	if err != nil {
		return Result{}, err
	}
	targetsFile := false
	if subPrefix != "" {
		if st, sErr := os.Stat(filepath.Join(absRoot, filepath.FromSlash(subPrefix))); sErr == nil && st.Mode().IsRegular() {
			targetsFile = true
		}
	}
	noise := resolveNoiseExcludeFlags(q, targetsFile)

	walkRes, err := index.WalkWorkspaceFilesCtx(ctx, pathutil.Abs(absRoot), false, index.WalkOptions{})
	if err != nil {
		return Result{}, err
	}
	rels := walkRes.Files

	if q.Kind == KindGlob || q.Kind == KindFuzzy {
		recs := make([]index.FileRecord, len(rels))
		for i, rel := range rels {
			var mtime int64
			if q.Sort == SortMtime {
				if st, sErr := os.Stat(filepath.Join(absRoot, filepath.FromSlash(rel))); sErr == nil {
					mtime = st.ModTime().UnixNano()
				}
			}
			recs[i] = index.FileRecord{
				RelPosix:  rel,
				ModTime:   mtime,
				Sensitive: security.IsSensitivePath(rel),
			}
		}
		res := runPathQuery(recs, subPrefix, q, maxResults, "cold-parallel")
		if walkRes.Truncated {
			res.Truncated = true
		}
		return res, nil
	}

	matcher, err := compileQueryMatcher(q)
	if err != nil {
		return Result{}, err
	}

	filtered := make([]string, 0, len(rels))
	for _, rel := range rels {
		if q.DenySensitive && security.IsSensitivePath(rel) {
			continue
		}
		if noise.excludes(rel) {
			continue
		}
		if matchesPathFilter(rel, subPrefix, q) {
			filtered = append(filtered, rel)
		}
	}

	type hit struct {
		idx       int
		mtime     int64
		fm        FileMatch
		truncated bool
	}
	workers := runtime.NumCPU()
	if workers > 8 {
		workers = 8
	}
	if workers < 1 {
		workers = 1
	}
	jobs := make(chan int, len(filtered))
	for i := range filtered {
		jobs <- i
	}
	close(jobs)

	var mu sync.Mutex
	var hits []hit
	var timedOut atomic.Bool
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for idx := range jobs {
				if ctx.Err() != nil {
					timedOut.Store(true)
					return
				}
				rel := filtered[idx]
				abs := filepath.Join(absRoot, filepath.FromSlash(rel))
				st, sErr := os.Stat(abs)
				if sErr != nil || st.Size() == 0 || st.Size() > maxFileBytes {
					continue
				}
				data, rErr := os.ReadFile(abs)
				if rErr != nil || len(data) == 0 {
					continue
				}
				dec, decErr := utf8cap.DecodeText(data)
				if decErr != nil {
					continue
				}
				lines, cnt, fTrunc := matchContentLines(dec.Data, q, matcher, perFileCap, contextLines)
				if cnt == 0 {
					continue
				}
				enc := ""
				if dec.Encoding != "" && dec.Encoding != "utf-8" {
					enc = dec.Encoding
				}
				mu.Lock()
				hits = append(hits, hit{
					idx:       idx,
					mtime:     st.ModTime().UnixNano(),
					fm:        FileMatch{File: rel, Count: cnt, Encoding: enc, Lines: lines},
					truncated: fTrunc,
				})
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	sort.Slice(hits, func(i, j int) bool {
		if q.Sort == SortMtime && hits[i].mtime != hits[j].mtime {
			return hits[i].mtime > hits[j].mtime
		}
		return hits[i].idx < hits[j].idx
	})

	summary := q.Output == OutputCount || q.Output == OutputFilesWithMatches
	res := Result{Engine: "cold-parallel", Truncated: walkRes.Truncated || timedOut.Load()}
	for _, h := range hits {
		if summary {
			if len(res.Files) >= maxResults {
				res.Truncated = true
				break
			}
			res.Files = append(res.Files, FileMatch{File: h.fm.File, Count: h.fm.Count})
			continue
		}
		if res.TotalMatches >= maxResults {
			res.Truncated = true
			break
		}
		remain := maxResults - res.TotalMatches
		fm := h.fm
		if fm.Count > remain {
			trimmed := make([]LineMatch, 0, len(fm.Lines))
			kept := 0
			for _, l := range fm.Lines {
				if l.IsMatch {
					if kept >= remain {
						res.Truncated = true
						continue
					}
					kept++
				}
				trimmed = append(trimmed, l)
			}
			fm.Lines = trimmed
			fm.Count = kept
		}
		if h.truncated {
			res.Truncated = true
		}
		res.Files = append(res.Files, fm)
		res.TotalMatches += fm.Count
	}
	return res, nil
}

func runPathQuery(files []index.FileRecord, subPrefix string, q Query, maxResults int, engine string) Result {
	if q.Kind == KindFuzzy {
		return rankFuzzyRecords(files, subPrefix, q, maxResults, engine)
	}
	res := Result{Engine: engine}
	pat := q.Pattern
	var matches []index.FileRecord
	for _, rec := range files {
		if rec.Size < 0 {
			continue
		}
		if q.DenySensitive && (rec.Sensitive || security.IsSensitivePath(rec.RelPosix)) {
			continue
		}
		if !matchesPathFilter(rec.RelPosix, subPrefix, q) {
			continue
		}
		matched := ignore.GlobMatch(pat, rec.RelPosix)
		if !matched && !strings.Contains(pat, "/") {
			matched = ignore.GlobMatch(pat, filepath.Base(rec.RelPosix))
		}
		if !matched {
			continue
		}
		matches = append(matches, rec)
	}
	if q.Sort == SortMtime {
		sort.Slice(matches, func(i, j int) bool {
			if matches[i].ModTime != matches[j].ModTime {
				return matches[i].ModTime > matches[j].ModTime
			}
			return matches[i].RelPosix < matches[j].RelPosix
		})
	}
	for _, rec := range matches {
		if len(res.Files) >= maxResults {
			res.Truncated = true
			break
		}
		res.Files = append(res.Files, FileMatch{File: rec.RelPosix, Count: 1})
	}
	res.TotalMatches = len(res.Files)
	return res
}

func lookupRegexCandidates(ws *index.Workspace, reStr string) ([]uint32, bool) {
	parsed, err := syntax.Parse(reStr, syntax.Perl)
	if err != nil {
		return nil, false
	}
	return evalRegexCandidates(ws, parsed)
}

func evalRegexCandidates(ws *index.Workspace, re *syntax.Regexp) ([]uint32, bool) {
	if re == nil {
		return nil, false
	}
	switch re.Op {
	case syntax.OpNoMatch:
		return []uint32{}, true
	case syntax.OpLiteral:
		lit := string(re.Rune)
		caseSensitive := (re.Flags & syntax.FoldCase) == 0
		if !strings.ContainsAny(lit, "\r\n") {
			return ws.LookupCandidates(lit, caseSensitive)
		}
		var acc []uint32
		hasConstraint := false
		for _, seg := range strings.FieldsFunc(lit, func(r rune) bool { return r == '\r' || r == '\n' }) {
			cands, ok := ws.LookupCandidates(seg, caseSensitive)
			if !ok {
				continue
			}
			if !hasConstraint {
				acc = cands
				hasConstraint = true
			} else {
				acc = intersectSortedU32(acc, cands)
			}
			if len(acc) == 0 {
				return []uint32{}, true
			}
		}
		return acc, hasConstraint
	case syntax.OpCapture, syntax.OpPlus:
		if len(re.Sub) == 1 {
			return evalRegexCandidates(ws, re.Sub[0])
		}
		return nil, false
	case syntax.OpRepeat:
		if re.Min >= 1 && len(re.Sub) == 1 {
			return evalRegexCandidates(ws, re.Sub[0])
		}
		return nil, false
	case syntax.OpConcat:
		var acc []uint32
		hasConstraint := false
		for _, sub := range re.Sub {
			cands, ok := evalRegexCandidates(ws, sub)
			if !ok {
				continue
			}
			if !hasConstraint {
				acc = cands
				hasConstraint = true
			} else {
				acc = intersectSortedU32(acc, cands)
			}
			if len(acc) == 0 {
				return []uint32{}, true
			}
		}
		return acc, hasConstraint
	case syntax.OpAlternate:
		if len(re.Sub) == 0 {
			return nil, false
		}
		var acc []uint32
		for i, sub := range re.Sub {
			cands, ok := evalRegexCandidates(ws, sub)
			if !ok {
				return nil, false
			}
			if i == 0 {
				acc = cands
			} else {
				acc = unionSortedU32(acc, cands)
			}
		}
		return acc, true
	default:
		return nil, false
	}
}

func intersectSortedU32(a, b []uint32) []uint32 {
	out := make([]uint32, 0, min(len(a), len(b)))
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		if a[i] == b[j] {
			out = append(out, a[i])
			i++
			j++
		} else if a[i] < b[j] {
			i++
		} else {
			j++
		}
	}
	return out
}

func unionSortedU32(a, b []uint32) []uint32 {
	out := make([]uint32, 0, len(a)+len(b))
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		if a[i] == b[j] {
			out = append(out, a[i])
			i++
			j++
		} else if a[i] < b[j] {
			out = append(out, a[i])
			i++
		} else {
			out = append(out, b[j])
			j++
		}
	}
	out = append(out, a[i:]...)
	out = append(out, b[j:]...)
	return out
}
