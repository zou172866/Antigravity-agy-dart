package search

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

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

func normalizeSubPath(root, sub string) string {
	if strings.TrimSpace(sub) == "" {
		return ""
	}
	abs := sub
	if !filepath.IsAbs(abs) {
		abs = filepath.Join(root, sub)
	}
	rel, err := filepath.Rel(root, abs)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return ""
	}
	return strings.TrimSuffix(filepath.ToSlash(rel), "/")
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
	globTargetsLockRE       = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])lock(?:file|b|(?:$|[^a-z0-9/\\]))|go\.sum|\.sum\b`)
	globTargetsMinRE        = regexp.MustCompile(`(?i)\.min(?:\.|[*?[{}]|,|$)|\.\{(?:[^}]*,)?min(?:\.|[*?[{]|[,}])`)
	globTargetsMapRE        = regexp.MustCompile(`(?i)\.map(?:[^a-z0-9]|$)|\.\{(?:[^}]*,)?map(?:[*?[{]|[,}])`)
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
	re      *regexp.Regexp
	lineFn  func(string) bool
	isRegex bool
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
		return compiledMatcher{re: re, lineFn: re.MatchString, isRegex: true}, nil
	}
	if q.Kind == KindRegex {
		re, err := security.CompileUserRegex(q.Pattern, q.CaseSensitive, q.Multiline)
		if err != nil {
			return compiledMatcher{}, fmt.Errorf("ERROR: %w", err)
		}
		return compiledMatcher{re: re, lineFn: re.MatchString, isRegex: true}, nil
	}
	if q.CaseSensitive {
		needle := q.Pattern
		return compiledMatcher{lineFn: func(line string) bool { return strings.Contains(line, needle) }}, nil
	}
	lowNeedle := strings.ToLower(q.Pattern)
	return compiledMatcher{lineFn: func(line string) bool { return strings.Contains(strings.ToLower(line), lowNeedle) }}, nil
}

func matchContentLines(data []byte, q Query, m compiledMatcher, perFileCap int, contextLines int) ([]LineMatch, int, bool) {
	if q.Kind == KindText && q.CaseSensitive {
		if !bytes.Contains(data, []byte(q.Pattern)) {
			return nil, 0, false
		}
	}
	content := strings.ReplaceAll(string(data), "\r\n", "\n")
	rawLines := strings.Split(content, "\n")
	if len(rawLines) > 0 && rawLines[len(rawLines)-1] == "" {
		rawLines = rawLines[:len(rawLines)-1]
	}

	summary := q.Output == OutputCount || q.Output == OutputFilesWithMatches
	count := 0
	truncated := false
	matchedIndices := make([]int, 0, 8)

	if q.Multiline && m.isRegex {
		if q.Output == OutputFilesWithMatches {
			if m.re.MatchString(content) {
				return nil, 1, false
			}
			return nil, 0, false
		}
		locs := m.re.FindAllStringIndex(content, -1)
		if len(locs) == 0 {
			return nil, 0, false
		}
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
	} else {
		for i, line := range rawLines {
			if !m.lineFn(line) {
				continue
			}
			count++
			if q.Output == OutputFilesWithMatches {
				return nil, 1, false
			}
			if summary {
				continue
			}
			if len(matchedIndices) == perFileCap {
				truncated = true
				break
			}
			matchedIndices = append(matchedIndices, i)
		}
	}

	if count == 0 || summary {
		return nil, count, truncated
	}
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
	return lines, len(matchedIndices), truncated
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
		return RunGit(ctx, r, args, q.MaxResults)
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
	subPrefix := normalizeSubPath(string(ws.Root()), q.SubPath)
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
	subPrefix := normalizeSubPath(absRoot, q.SubPath)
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
