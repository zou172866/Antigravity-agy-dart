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
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"unicode"
	"unicode/utf8"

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

const maxContextLines = 20

func clampContext(v int) int {
	return min(max(v, 0), maxContextLines)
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

func isSymbolSeparator(r rune) bool {
	return r != '_' && !unicode.IsLetter(r) && !unicode.IsDigit(r)
}

// Match literal names at Unicode identifier boundaries, including qualified names.
func buildSymbolMatcher(sym string, re *regexp.Regexp) compiledMatcher {
	m := buildRegexMatcher(re, false)
	contains := m.lineBytesFn
	first, _ := utf8.DecodeRuneInString(sym)
	last, _ := utf8.DecodeLastRuneInString(sym)
	openLeft, openRight := isSymbolSeparator(first), isSymbolSeparator(last)
	m.lineBytesFn = func(line []byte) bool {
		if !contains(line) {
			return false
		}
		for off := 0; off < len(line); {
			hit := re.Find(line[off:])
			if hit == nil {
				return false
			}
			// Find returns the matched spelling without allocating an index pair.
			start := off + bytes.Index(line[off:], hit)
			end := start + len(hit)
			before, _ := utf8.DecodeLastRune(line[:start])
			after, _ := utf8.DecodeRune(line[end:])
			if (openLeft || isSymbolSeparator(before)) && (openRight || isSymbolSeparator(after)) {
				return true
			}
			// Skip the rejected word, keeping later parts of a qualified name eligible.
			sep := bytes.IndexFunc(line[start:], isSymbolSeparator)
			if sep < 0 {
				return false
			}
			_, width := utf8.DecodeRune(line[start+sep:])
			off = start + sep + width
		}
		return false
	}
	return m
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
	needle     []byte
	foldCase   bool
	needLongS  bool
	needKelvin bool
}

// Regex uses Unicode simple folding, while text queries compare lowercase strings.
func hasCaseVariants(s string) bool {
	for _, r := range s {
		if unicode.SimpleFold(r) != r || unicode.ToLower(r) != r {
			return true
		}
	}
	return false
}

func literalValue(re *syntax.Regexp) (string, bool) {
	lit := string(re.Rune)
	return lit, re.Flags&syntax.FoldCase != 0 && hasCaseVariants(lit)
}

func makeLiteralBranch(lit string, fold bool) literalBranch {
	b := literalBranch{foldCase: fold}
	if fold {
		lit = strings.ToLower(lit)
		b.needLongS = strings.IndexByte(lit, 's') >= 0
		b.needKelvin = strings.IndexByte(lit, 'k') >= 0
	}
	b.needle = []byte(lit)
	return b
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
		lit, fold := literalValue(re)
		if lit == "" || strings.ContainsAny(lit, "\r\n") || fold && !isASCIIBytes(lit) {
			return nil, false
		}
		return []literalBranch{makeLiteralBranch(lit, fold)}, true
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

// A file prefilter may admit a possible Unicode fold. A line match must confirm it.
func literalMatcher(branches []literalBranch, exact *regexp.Regexp) func([]byte) bool {
	return func(buf []byte) bool {
		for _, b := range branches {
			if !b.foldCase {
				if bytes.Contains(buf, b.needle) {
					return true
				}
				continue
			}
			if bytesContainsASCIIFold(buf, b.needle) {
				return true
			}
			if (b.needLongS && bytes.Contains(buf, utf8LongSBytes)) || (b.needKelvin && bytes.Contains(buf, utf8KelvinSignBytes)) {
				return exact == nil || exact.Match(buf)
			}
		}
		return false
	}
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
	case syntax.OpLiteral, syntax.OpConcat:
		var bestLit string
		var bestFold bool
		parts := re.Sub
		if re.Op == syntax.OpLiteral {
			parts = []*syntax.Regexp{re}
		}
		for _, sub := range parts {
			for sub.Op == syntax.OpCapture && len(sub.Sub) == 1 {
				sub = sub.Sub[0]
			}
			if sub.Op != syntax.OpLiteral {
				continue
			}
			lit, fold := literalValue(sub)
			if len(lit) <= len(bestLit) || strings.ContainsAny(lit, "\r\n") || fold && !isASCIIBytes(lit) {
				continue
			}
			bestLit, bestFold = lit, fold
		}
		if len(bestLit) < 2 {
			return nil
		}
		return literalMatcher([]literalBranch{makeLiteralBranch(bestLit, bestFold)}, nil)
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
	}
	parsed, err := syntax.Parse(re.String(), syntax.Perl)
	if err != nil {
		return m
	}
	if !multiline {
		if branches, ok := extractPureLiteralBranches(parsed); ok {
			m.mayMatchBuf = literalMatcher(branches, nil)
			m.lineBytesFn = literalMatcher(branches, re)
			return m
		}
	}
	if isASCIIBytes(re.String()) {
		if cre, err := coregex.Compile(re.String()); err == nil {
			m.cre = cre
			m.lineBytesFn = cre.Match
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
		re, err := security.CompileUserRegex(regexp.QuoteMeta(sym), q.CaseSensitive, false)
		if err != nil {
			return compiledMatcher{}, fmt.Errorf("ERROR: %w", err)
		}
		return buildSymbolMatcher(sym, re), nil
	}
	if q.Kind == KindRegex {
		re, err := security.CompileUserRegex(q.Pattern, q.CaseSensitive, q.Multiline)
		if err != nil {
			return compiledMatcher{}, fmt.Errorf("ERROR: %w", err)
		}
		return buildRegexMatcher(re, q.Multiline), nil
	}
	if q.CaseSensitive || !hasCaseVariants(q.Pattern) {
		needle := []byte(q.Pattern)
		fn := func(buf []byte) bool { return bytes.Contains(buf, needle) }
		return compiledMatcher{lineBytesFn: fn, mayMatchBuf: fn}, nil
	}
	lowNeedle := strings.ToLower(q.Pattern)
	if isASCIIBytes(q.Pattern) {
		lowerBytes := []byte(lowNeedle)
		needI := strings.IndexByte(lowNeedle, 'i') >= 0
		needK := strings.IndexByte(lowNeedle, 'k') >= 0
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
	if q.Multiline && q.Kind == KindRegex {
		if bytes.Contains(data, []byte("\r\n")) {
			data = bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
		}
		if q.Output == OutputFilesWithMatches {
			if m.lineBytesFn(data) {
				return nil, 1, false
			}
			return nil, 0, false
		}
		findAll := m.re.FindAllIndex
		if m.cre != nil {
			findAll = m.cre.FindAllIndex
		}
		limit := perFileCap + 1
		if summary {
			limit = -1
		}
		for {
			locs := findAll(data, limit)
			// A trailing newline doesn't create another result line.
			if n := len(locs); n > 0 && locs[n-1][0] == len(data) && data[len(data)-1] == '\n' {
				locs = locs[:n-1]
			}
			if len(locs) == 0 || summary {
				return nil, len(locs), false
			}
			lines, count, truncated := buildContextLineMatches(data, locs, perFileCap, contextLines)
			if truncated || len(locs) != limit {
				return lines, count, truncated
			}
			// Multiple matches on one line may leave room for more result lines.
			limit = -1
		}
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

	var previous [maxContextLines][]byte
	var lines []LineMatch
	count, through := 0, 0
	truncated := false
	for lineNo, pos := 1, 0; pos < len(data); lineNo++ {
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
		hit := !truncated && m.lineBytesFn(line)
		if hit && count == perFileCap {
			truncated, hit = true, false
		}
		if hit {
			// Only lines outside earlier windows can be missing before this hit.
			for i := max(through+1, lineNo-contextLines); i < lineNo; i++ {
				lines = append(lines, LineMatch{LineNumber: i, Text: string(previous[i%len(previous)])})
			}
			count++
			through = lineNo + contextLines
		}
		if lineNo <= through {
			lines = append(lines, LineMatch{LineNumber: lineNo, Text: string(line), IsMatch: hit})
		} else if truncated {
			break
		} else {
			previous[lineNo%len(previous)] = line
		}
	}
	return lines, count, truncated
}

func buildContextLineMatches(data []byte, locs [][]int, perFileCap, contextLines int) ([]LineMatch, int, bool) {
	lines := make([]LineMatch, 0, min(len(locs), perFileCap))
	count, through := 0, 0
	for lineNo, pos := 1, 0; pos < len(data); lineNo++ {
		if lineNo > through {
			if len(locs) == 0 || count == perFileCap {
				break
			}
			// Move back from the next hit to include its leading context, skipping lines already shown.
			start := locs[0][0]
			for range contextLines + 1 {
				start = pos + bytes.LastIndexByte(data[pos:start], '\n')
				if start < pos {
					break
				}
			}
			start++
			lineNo += bytes.Count(data[pos:start], []byte{'\n'})
			pos = start
			through = lineNo + contextLines
		}
		line, _, _ := bytes.Cut(data[pos:], []byte{'\n'})
		pos += len(line) + 1
		hit := count < perFileCap && len(locs) != 0 && locs[0][0] < pos
		if hit {
			for len(locs) != 0 && locs[0][0] < pos {
				locs = locs[1:]
			}
			count++
			through = lineNo + contextLines
		}
		lines = append(lines, LineMatch{LineNumber: lineNo, Text: string(line), IsMatch: hit})
	}
	return lines, count, len(locs) != 0
}

// ExplicitDist selects only a literal directory prefix, never a wildcard or
// a negative glob. The shared index intentionally excludes generated files.
func (q Query) ExplicitDist(root string) string {
	rel, _ := normalizeSubPath(root, q.SubPath)
	patterns := []string{rel, q.Glob}
	if q.Kind == KindGlob {
		patterns = append(patterns, q.Pattern)
	}
	for _, raw := range patterns {
		name := strings.TrimPrefix(filepath.ToSlash(raw), "./")
		if !strings.Contains(name, "dist") || strings.HasPrefix(name, "!") {
			continue
		}
		parts := strings.Split(name, "/")
		for i, part := range parts {
			if strings.ContainsAny(part, "*?[{") {
				break
			}
			if part == "dist" {
				return strings.Join(parts[:i+1], "/")
			}
		}
	}
	return ""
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
		if q.ExplicitDist(string(ws.Root())) != "" {
			return ColdSearchCtx(ctx, string(ws.Root()), q)
		}
		return RunIndexed(ws, q)
	}
	return ColdSearchCtx(ctx, string(root), q)
}

// Cross-file searches reserve room for later files. A symbol search in one
// specific file can use the full budget to find definitions after many uses.
func (q Query) resultLimits(targetsFile bool) (total, perFile int) {
	total = clampInt(q.MaxResults, 40, 1, 200)
	if targetsFile && q.Kind == KindSymbol {
		return total, total
	}
	return total, min(total, 50)
}

func RunIndexed(ws *index.Workspace, q Query) (Result, error) {
	ws.RecordHit()
	subPrefix, err := normalizeSubPath(string(ws.Root()), q.SubPath)
	if err != nil {
		return Result{}, err
	}
	engine := "index-" + string(ws.Mode())

	if q.Kind == KindGlob || q.Kind == KindFuzzy {
		maxResults, _ := q.resultLimits(false)
		return runPathQuery(ws.FilesSnapshot(), subPrefix, q, maxResults, engine), nil
	}

	matcher, err := compileQueryMatcher(q)
	if err != nil {
		return Result{}, err
	}

	generation := ws.Generation()
	var candFids []uint32
	if q.Kind == KindText {
		if cands, ok := ws.LookupCandidates(q.Pattern, q.CaseSensitive || !hasCaseVariants(q.Pattern)); ok {
			candFids = cands
		}
	} else if matcher.re != nil {
		if cands, ok := lookupRegexCandidates(ws, matcher.re.String()); ok {
			candFids = cands
		}
	}
	files, orderDirty := ws.CandidateFiles(candFids, generation, subPrefix)
	targetsFile := len(files) == 1 && files[0].RelPosix == subPrefix
	maxResults, perFileCap := q.resultLimits(targetsFile)
	noise := resolveNoiseExcludeFlags(q, targetsFile)
	contextLines := clampContext(q.ContextLines)
	var order []uint32
	if len(files) > 1 && (orderDirty || q.Sort == SortMtime) {
		// Reuse the owned ID buffer. Positions now refer to the snapshot.
		order = slices.Grow(candFids[:0], len(files))
		for i := range files {
			order = append(order, uint32(i))
		}
		sort.Slice(order, func(i, j int) bool {
			a, b := &files[order[i]], &files[order[j]]
			if q.Sort == SortMtime && a.ModTime != b.ModTime {
				return a.ModTime > b.ModTime
			}
			return a.RelPosix < b.RelPosix
		})
	}

	summary := q.Output == OutputCount || q.Output == OutputFilesWithMatches
	res := Result{Engine: engine}
	for i := range files {
		if order != nil {
			i = int(order[i])
		}
		rec := files[i]
		if q.DenySensitive && (rec.Sensitive || security.IsSensitivePath(rec.RelPosix)) {
			continue
		}
		if noise.excludes(rec.RelPosix) {
			continue
		}
		if !matchesPathFilter(rec.RelPosix, subPrefix, q) {
			continue
		}
		freshRec, data, ok := rec.ReadFreshContent()
		if !ok {
			continue
		}
		capForFile := min(perFileCap, maxResults-res.TotalMatches)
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
	maxResults, perFileCap := q.resultLimits(targetsFile)
	contextLines := clampContext(q.ContextLines)
	noise := resolveNoiseExcludeFlags(q, targetsFile)

	walkRes, err := index.WalkWorkspaceFilesCtx(ctx, pathutil.Abs(absRoot), false, index.WalkOptions{ExplicitDist: q.ExplicitDist(absRoot)})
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
			res.Files = append(res.Files, h.fm)
			continue
		}
		if res.TotalMatches >= maxResults {
			res.Truncated = true
			break
		}
		remain := maxResults - res.TotalMatches
		fm := h.fm
		if fm.Count > remain {
			res.Truncated = true
			fm.Count = remain
			end := 0
			for ; remain > 0; end++ {
				if fm.Lines[end].IsMatch {
					remain--
				}
			}
			// Keep the last hit's trailing context, including any further hits as context only.
			fm.Lines = fm.Lines[:min(len(fm.Lines), end+contextLines)]
			for i := end; i < len(fm.Lines); i++ {
				fm.Lines[i].IsMatch = false
			}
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
		lit, fold := literalValue(re)
		caseSensitive := !fold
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
