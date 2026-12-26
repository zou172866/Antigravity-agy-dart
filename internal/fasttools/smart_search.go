package fasttools

import (
	"agy-dart/internal/lazyre"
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
	"time"

	"agy-dart/internal/ignore"
	"agy-dart/internal/index"
	"agy-dart/internal/outline"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/proc"
	"agy-dart/internal/search"
	"agy-dart/internal/security"
	"agy-dart/internal/utf8cap"
)

const (
	symbolScanCap        = 200
	symbolCapNoDefsNote  = "[note: 200-match cap reached with 0 definitions found — narrow path/glob to locate definitions]"
	maxEnclosingFiles    = 20
	maxEnclosingLines    = 40
	maxEnclosingFileSize = 2 << 20
	maxEnclosingWorkers  = 6
)

type symbolBucket string

const (
	bucketDefinitions    symbolBucket = "definitions"
	bucketExportsImports symbolBucket = "exports/imports"
	bucketUsages         symbolBucket = "usages"
	bucketTestsComments  symbolBucket = "tests/comments"
)

var symbolBucketOrder = []symbolBucket{
	bucketDefinitions,
	bucketExportsImports,
	bucketUsages,
	bucketTestsComments,
}

func bucketRank(b symbolBucket) int {
	for i, k := range symbolBucketOrder {
		if k == b {
			return i
		}
	}
	return len(symbolBucketOrder)
}

var (
	testPathRE   = lazyre.New(`(?i)(?:^|/)(?:test|tests|__tests__|spec|specs)/|\.(?:test|spec)\.[^.]+$|(?:^|/)test_[^/]+\.py$|_test\.go$`)
	stmtKWRE     = lazyre.New(`^(?:return|throw|await|yield|new|delete|typeof|case|else|raise|assert|del|go|defer|package|import|from|export|if|for|while|switch|catch|with)\b`)
	ctrlKeywords = map[string]bool{
		"if": true, "for": true, "while": true, "switch": true, "catch": true, "with": true,
	}
	cLikeExts = map[string]bool{
		".java": true, ".kt": true, ".kts": true, ".cs": true,
		".c": true, ".cc": true, ".cpp": true, ".cxx": true,
		".h": true, ".hh": true, ".hpp": true, ".hxx": true,
		".m": true, ".mm": true, ".swift": true,
	}
)

func isCommentLine(trimmed string) bool {
	return strings.HasPrefix(trimmed, "//") ||
		strings.HasPrefix(trimmed, "/*") ||
		strings.HasPrefix(trimmed, "*") ||
		strings.HasPrefix(trimmed, "#")
}

func newSymbolClassifier(symbol string, caseSensitive bool) func(relPath, lineText string) symbolBucket {
	flag := ""
	if !caseSensitive {
		flag = "(?i)"
	}
	s := search.BuildSymbolRegexPattern(symbol)
	mod := `(?:public|private|protected|internal|static|final|abstract|sealed|partial|readonly|virtual|override|async|synchronized|inline|constexpr|explicit|extern|friend|get|set)`

	impExpRE := regexp.MustCompile(flag + `^(?:import\b|export\s+(?:type\s+)?\{|export\s+\*|export\s+default\s+` + s + `(?:[^A-Za-z0-9_$]|$)|from\s+\S+\s+import\b|(?:pub(?:\([^)]*\))?\s+)?use\s+|(?:module\.)?exports(?:\.[A-Za-z0-9_$]+)?\s*=)|\brequire\s*\(`)
	defPatterns := []string{
		`^(?:export\s+(?:default\s+)?)?(?:declare\s+)?(?:abstract\s+)?(?:async\s+)?(?:function\s*\*?|class|interface|type|(?:const\s+)?enum|namespace)\s+` + s + `(?:\s|[<(={:;]|$)`,
		`^(?:export\s+)?(?:declare\s+)?(?:const|let|var)\s+` + s + `\s*(?::[^=]+)?=(?:[^=]|$)`,
		`^(?:` + mod + `\s+)+\*?` + s + `\s*(?:<[^>]*>)?\s*\(`,
		`^(?:(?:async\s+)?def\s+` + s + `\s*\(|class\s+` + s + `\s*(?:\(|:))`,
		`^(?:func\s+(?:\([^)]*\)\s*)?` + s + `\s*(?:\[[^\]]*\])?\s*\(|type\s+` + s + `(?:\s|\[|$))`,
		`^(?:pub(?:\([^)]*\))?\s+)?(?:default\s+)?(?:const\s+)?(?:async\s+)?(?:unsafe\s+)?(?:extern(?:\s+"[^"]*")?\s+)?(?:fn|struct|enum|trait|type|mod|macro_rules!)\s+` + s + `(?:\s|[<({:;!]|$)`,
		`^(?:(?:` + mod + `|template\s*<[^>]*>)\s+)*(?:class|interface|struct|enum|record)\s+` + s + `(?:\s|[<:{;]|$)`,
		`^` + mod + `\s+[A-Za-z0-9_:<>,\s*&\[\]?~]+\s+(?:[A-Za-z_][A-Za-z0-9_:]*::)?` + s + `\s*(?:<[^>]*>)?\s*\(`,
	}
	defREs := make([]*regexp.Regexp, 0, len(defPatterns))
	for _, p := range defPatterns {
		defREs = append(defREs, regexp.MustCompile(flag+p))
	}
	bareMethodRE := regexp.MustCompile(flag + `^\*?` + s + `\s*(?:<[^>]*>)?\s*\([^)]*\)\s*(?::[^{;]+)?\s*\{`)
	cMethodRE := regexp.MustCompile(flag + `^[A-Za-z_~][A-Za-z0-9_:<>,\s*&\[\]?]*\s+(?:[A-Za-z_][A-Za-z0-9_:]*::)?` + s + `\s*(?:<[^>]*>)?\s*\(`)
	isCtrl := ctrlKeywords[strings.ToLower(symbol)]

	return func(relPath, lineText string) symbolBucket {
		t := strings.TrimSpace(lineText)
		if t == "" || isCommentLine(t) || testPathRE.MatchString(relPath) {
			return bucketTestsComments
		}
		if impExpRE.MatchString(t) {
			return bucketExportsImports
		}
		for _, re := range defREs {
			if re.MatchString(t) {
				return bucketDefinitions
			}
		}
		if !isCtrl && bareMethodRE.MatchString(t) {
			return bucketDefinitions
		}
		if cLikeExts[strings.ToLower(path.Ext(relPath))] && !stmtKWRE.MatchString(t) && cMethodRE.MatchString(t) {
			return bucketDefinitions
		}
		return bucketUsages
	}
}

type smartRenderItem struct {
	bucket       symbolBucket
	file         string
	encoding     string
	body         string
	compactBody  string
	shrinkPrefix string
	shrinkText   string
	hitCount     int
}

type renderedSmartSection struct {
	text      string
	customFit func(budget int) string
}

func formatSmartFileHeader(file, encoding string) string {
	if tag := utf8cap.FormatReadOnlyEncodingTag(encoding); tag != "" {
		return file + " " + tag
	}
	return file
}

func shrinkSmartLine(prefix, text string, maxB int) (string, bool) {
	pLen := utf8cap.EscapedLen(prefix)
	ab := maxB - pLen
	if ab < 16 {
		return "", false
	}
	if utf8cap.EscapedLen(prefix+text) <= maxB {
		return prefix + text, true
	}
	if ab <= 3 {
		return "", false
	}
	truncated := utf8cap.TruncateEscaped(text, utf8cap.Budget(ab-3))
	if truncated == "" {
		return "", false
	}
	return prefix + truncated + "...", true
}

func capBucketedItems(items []smartRenderItem, maxHits int, unit string) ([]smartRenderItem, int, int) {
	kept := make([]smartRenderItem, 0, len(items))
	keptHits := 0
	omNonTest := 0
	omTest := 0
	for _, it := range items {
		if keptHits < maxHits {
			kept = append(kept, it)
			keptHits += it.hitCount
		} else if it.bucket == bucketTestsComments {
			omTest += it.hitCount
		} else if unit == "hits" {
			omNonTest += it.hitCount
		} else {
			omNonTest++
		}
	}
	return kept, omNonTest, omTest
}

func createBudgetedSmartRenderer(
	header string,
	items []smartRenderItem,
	bucketed bool,
	unit string,
	baseOmNonTest int,
	baseOmTest int,
	scanTruncated bool,
	leadNote string,
	extraFooterNote string,
) renderedSmartSection {
	if len(items) == 0 {
		msg := "(no matches)"
		if scanTruncated {
			msg = "(no matches before scan budget reached — narrow 'path' or 'glob')"
		}
		return renderedSmartSection{text: header + "\n" + msg}
	}

	makeFooter := func(omNonTest, omTest, shown int) string {
		if !bucketed {
			if omNonTest > 0 || scanTruncated || extraFooterNote != "" {
				var extras []string
				if extraFooterNote != "" {
					extras = append(extras, extraFooterNote)
				}
				plus := ""
				if scanTruncated {
					plus = "+"
				}
				suffix := ""
				if len(extras) > 0 {
					suffix = "; " + strings.Join(extras, "; ")
				}
				return fmt.Sprintf("\n... [truncated: showed %d of %d%s enclosing blocks%s]", shown, len(items), plus, suffix)
			}
			return ""
		}
		var parts []string
		plus := ""
		if scanTruncated {
			plus = "+"
		}
		if omNonTest > 0 {
			parts = append(parts, fmt.Sprintf("+%d%s more %s", omNonTest, plus, unit))
		}
		if omTest > 0 {
			testPlus := ""
			if scanTruncated && omNonTest == 0 {
				testPlus = "+"
			}
			parts = append(parts, fmt.Sprintf("+%d%s hits in tests/comments", omTest, testPlus))
		}
		if omNonTest == 0 && omTest == 0 && scanTruncated {
			parts = append(parts, fmt.Sprintf("truncated at %d matches", shown))
		}
		if extraFooterNote != "" {
			parts = append(parts, extraFooterNote)
		}
		if len(parts) == 0 {
			return ""
		}
		return "\n... (" + strings.Join(parts, "; ") + ")"
	}

	render := func(bb int) string {
		bounded := bb > 0
		fullHdr := header
		if leadNote != "" {
			fullHdr = header + "\n" + leadNote
		}
		hdr := fullHdr
		if leadNote != "" && bounded && utf8cap.EscapedLen(fullHdr)+24 >= bb {
			hdr = header
		}
		hdrB := utf8cap.EscapedLen(hdr)
		if bounded && hdrB+24 >= bb {
			return utf8cap.TruncateEscaped(hdr, utf8cap.Budget(bb))
		}

		totalItemHits := 0
		for _, it := range items {
			totalItemHits += it.hitCount
		}
		denom := len(items)
		if unit == "hits" {
			denom = totalItemHits
		}
		maxFtr := makeFooter(baseOmNonTest+denom, baseOmTest+totalItemHits, len(items))
		resB := 0
		if bounded {
			resB = utf8cap.EscapedLen(maxFtr)
		}

		var out strings.Builder
		out.WriteString(hdr)
		usedB := hdrB
		shown := 0
		omNonTest := baseOmNonTest
		omTest := baseOmTest
		stopped := false
		var lastBucket symbolBucket
		lastFile := ""

		for _, it := range items {
			if stopped {
				if bucketed && it.bucket == bucketTestsComments {
					omTest += it.hitCount
				} else if unit == "hits" {
					omNonTest += it.hitCount
				} else {
					omNonTest++
				}
				continue
			}

			needB := bucketed && it.bucket != "" && it.bucket != lastBucket
			var pfx strings.Builder
			if needB {
				pfx.WriteString("\n[")
				pfx.WriteString(string(it.bucket))
				pfx.WriteByte(']')
			}
			if needB || it.file != lastFile {
				pfx.WriteByte('\n')
				pfx.WriteString(formatSmartFileHeader(it.file, it.encoding))
			}
			pfxStr := pfx.String()
			pfxB := utf8cap.EscapedLen(pfxStr)
			chunk := "\n" + it.body
			chunkB := utf8cap.EscapedLen(chunk)

			if bounded && usedB+pfxB+chunkB+resB > bb {
				if shown > 0 {
					stopped = true
					if bucketed && it.bucket == bucketTestsComments {
						omTest += it.hitCount
					} else if unit == "hits" {
						omNonTest += it.hitCount
					} else {
						omNonTest++
					}
					continue
				}
				if it.compactBody != "" {
					comp := "\n" + it.compactBody
					compB := utf8cap.EscapedLen(comp)
					if usedB+pfxB+compB+resB <= bb {
						chunk = comp
						chunkB = compB
						goto appendChunk
					}
				}
				if s, ok := shrinkSmartLine(it.shrinkPrefix, fallbackText(it.shrinkText, it.body), bb-usedB-pfxB-resB-1); ok {
					chunk = "\n" + s
					chunkB = utf8cap.EscapedLen(chunk)
				} else {
					return utf8cap.TruncateEscaped(hdr, utf8cap.Budget(bb))
				}
				stopped = true
			}

		appendChunk:
			out.WriteString(pfxStr)
			out.WriteString(chunk)
			usedB += pfxB + chunkB
			shown++
			lastBucket = it.bucket
			lastFile = it.file
		}

		bodyStr := out.String()
		ftr := makeFooter(omNonTest, omTest, shown)
		if ftr == "" {
			return bodyStr
		}
		full := bodyStr + ftr
		if !bounded || utf8cap.EscapedLen(full) <= bb {
			return full
		}
		if omTest > 0 {
			sh := fmt.Sprintf("%s\n... (+%d hits in tests/comments)", bodyStr, omTest)
			if utf8cap.EscapedLen(sh) <= bb {
				return sh
			}
		}
		return bodyStr
	}

	return renderedSmartSection{
		text: render(0),
		customFit: func(budget int) string {
			return render(budget)
		},
	}
}

func fallbackText(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func formatSnippetLine(text string) string {
	if len(text) <= 240 {
		return text
	}
	return utf8cap.Truncate(text, 240) + "..."
}

func buildSymbolSection(header string, res search.Result, symbol string, caseSensitive bool, maxResults int) renderedSmartSection {
	classify := newSymbolClassifier(symbol, caseSensitive)
	buckets := map[symbolBucket][]smartRenderItem{
		bucketDefinitions:    nil,
		bucketExportsImports: nil,
		bucketUsages:         nil,
		bucketTestsComments:  nil,
	}
	rawMatches := 0
	for _, fm := range res.Files {
		for _, lm := range fm.Lines {
			if !lm.IsMatch {
				continue
			}
			rawMatches++
			b := classify(fm.File, lm.Text)
			prefix := fmt.Sprintf("  %d: ", lm.LineNumber)
			buckets[b] = append(buckets[b], smartRenderItem{
				bucket:       b,
				file:         fm.File,
				encoding:     fm.Encoding,
				body:         prefix + formatSnippetLine(lm.Text),
				shrinkPrefix: prefix,
				shrinkText:   lm.Text,
				hitCount:     1,
			})
		}
	}
	ordered := make([]smartRenderItem, 0, rawMatches)
	for _, b := range symbolBucketOrder {
		ordered = append(ordered, buckets[b]...)
	}
	kept, omNonTest, omTest := capBucketedItems(ordered, maxResults, "hits")
	leadNote := ""
	if len(buckets[bucketDefinitions]) == 0 && rawMatches > 0 && (rawMatches >= symbolScanCap || res.Truncated) {
		leadNote = symbolCapNoDefsNote
	}
	return createBudgetedSmartRenderer(header, kept, true, "hits", omNonTest, omTest, res.Truncated, leadNote, "")
}

func findInnermostSymbol(flat []outline.FlatSymbol, ln int) *outline.FlatSymbol {
	var best *outline.FlatSymbol
	bestSpan := int(^uint(0) >> 1)
	for i := range flat {
		s := &flat[i]
		if s.StartLine > ln || ln > s.EndLine {
			continue
		}
		span := s.EndLine - s.StartLine
		if best == nil || span < bestSpan || (span == bestSpan && (s.Depth > best.Depth || (s.Depth == best.Depth && s.StartLine > best.StartLine))) {
			best = s
			bestSpan = span
		}
	}
	return best
}

func fmtCodeLine(lines []string, ln int, hit bool) string {
	raw := ""
	if ln >= 1 && ln <= len(lines) {
		raw = lines[ln-1]
	}
	mark := " "
	if hit {
		mark = ">"
	}
	if len(raw) > 240 {
		raw = utf8cap.Truncate(raw, 240) + "..."
	}
	return fmt.Sprintf("%s %d: %s", mark, ln, raw)
}

func renderEnclosingBlock(sym *outline.FlatSymbol, hits []int, lines []string, fallback string) (body, compactBody, lastHitLine string) {
	hitSet := make(map[int]bool, len(hits))
	sorted := make([]int, 0, len(hits))
	for _, h := range hits {
		if !hitSet[h] {
			hitSet[h] = true
			sorted = append(sorted, h)
		}
	}
	sort.Ints(sorted)

	if sym == nil {
		out := make([]string, 0, len(sorted))
		for _, ln := range sorted {
			if len(lines) > 0 {
				out = append(out, fmtCodeLine(lines, ln, true))
			} else {
				raw := fallback
				if len(raw) > 240 {
					raw = utf8cap.Truncate(raw, 240) + "..."
				}
				out = append(out, fmt.Sprintf("> %d: %s", ln, raw))
			}
		}
		first := ""
		if len(out) > 0 {
			first = out[0]
		}
		return strings.Join(out, "\n"), first, first
	}

	start := max(1, sym.StartLine)
	end := sym.EndLine
	if len(lines) > 0 && end > len(lines) {
		end = len(lines)
	}
	if end < start {
		end = start
	}
	loc := fmt.Sprintf("L%d", start)
	if end > start {
		loc = fmt.Sprintf("L%d-L%d", start, end)
	}
	hdr := fmt.Sprintf("  [%s %s %s]", sym.Kind, sym.Name, loc)
	h0 := sorted[0]
	h0Line := fmtCodeLine(lines, h0, true)

	compParts := []string{hdr, fmtCodeLine(lines, start, hitSet[start])}
	if h0 != start {
		if h0 > start+1 {
			compParts = append(compParts, "  ...")
		}
		compParts = append(compParts, h0Line)
	}
	compact := strings.Join(compParts, "\n")

	if end-start+1 <= maxEnclosingLines {
		out := make([]string, 0, end-start+2)
		out = append(out, hdr)
		for ln := start; ln <= end; ln++ {
			out = append(out, fmtCodeLine(lines, ln, hitSet[ln]))
		}
		return strings.Join(out, "\n"), compact, h0Line
	}

	type interval struct{ lo, hi int }
	ivs := []interval{{start, min(end, start+2)}}
	var omitted []int
	for _, h := range sorted {
		cand := append([]interval(nil), ivs...)
		cand = append(cand, interval{max(start, h-3), min(end, h+3)})
		sort.Slice(cand, func(i, j int) bool { return cand[i].lo < cand[j].lo })
		var merged []interval
		for _, iv := range cand {
			if len(merged) > 0 && iv.lo <= merged[len(merged)-1].hi+1 {
				if iv.hi > merged[len(merged)-1].hi {
					merged[len(merged)-1].hi = iv.hi
				}
			} else {
				merged = append(merged, iv)
			}
		}
		totalLines := 0
		for _, iv := range merged {
			totalLines += iv.hi - iv.lo + 1
		}
		if totalLines <= maxEnclosingLines {
			ivs = merged
		} else {
			omitted = append(omitted, h)
		}
	}

	out := []string{hdr}
	prevEnd := 0
	for _, iv := range ivs {
		if prevEnd > 0 && iv.lo > prevEnd+1 {
			out = append(out, "  ...")
		}
		for ln := iv.lo; ln <= iv.hi; ln++ {
			out = append(out, fmtCodeLine(lines, ln, hitSet[ln]))
		}
		prevEnd = iv.hi
	}
	if len(omitted) > 0 {
		var refs []string
		for i, l := range omitted {
			if i >= 4 {
				break
			}
			refs = append(refs, fmt.Sprintf("L%d", l))
		}
		more := ""
		if len(omitted) > 4 {
			more = ",..."
		}
		out = append(out, fmt.Sprintf("  ... (+%d more hits in symbol at %s%s)", len(omitted), strings.Join(refs, ","), more))
	} else if prevEnd < end {
		out = append(out, "  ...")
	}
	return strings.Join(out, "\n"), compact, h0Line
}

func buildEnclosingSection(
	header string,
	root pathutil.ConfirmedRoot,
	ws *index.Workspace,
	res search.Result,
	symbolMode *struct {
		symbol        string
		caseSensitive bool
		maxResults    int
	},
) renderedSmartSection {
	var classify func(string, string) symbolBucket
	if symbolMode != nil {
		classify = newSymbolClassifier(symbolMode.symbol, symbolMode.caseSensitive)
	}

	type fileRank struct {
		file     string
		encoding string
		bestRank int
		order    int
	}
	var uniqueFiles []fileRank
	seenFiles := make(map[string]bool)
	for _, fm := range res.Files {
		if seenFiles[fm.File] {
			continue
		}
		hasMatch := false
		bestR := len(symbolBucketOrder)
		for _, lm := range fm.Lines {
			if !lm.IsMatch {
				continue
			}
			hasMatch = true
			if classify != nil {
				r := bucketRank(classify(fm.File, lm.Text))
				if r < bestR {
					bestR = r
				}
			}
		}
		if !hasMatch {
			continue
		}
		seenFiles[fm.File] = true
		uniqueFiles = append(uniqueFiles, fileRank{
			file:     fm.File,
			encoding: fm.Encoding,
			bestRank: bestR,
			order:    len(uniqueFiles),
		})
	}
	if classify != nil {
		sort.Slice(uniqueFiles, func(i, j int) bool {
			if uniqueFiles[i].bestRank != uniqueFiles[j].bestRank {
				return uniqueFiles[i].bestRank < uniqueFiles[j].bestRank
			}
			return uniqueFiles[i].order < uniqueFiles[j].order
		})
	}
	cappedFiles := false
	if len(uniqueFiles) > maxEnclosingFiles {
		uniqueFiles = uniqueFiles[:maxEnclosingFiles]
		cappedFiles = true
	}

	type parsedFile struct {
		lines    []string
		symbols  []outline.FlatSymbol
		encoding string
	}
	fileData := make(map[string]parsedFile, len(uniqueFiles))
	var fdMu sync.Mutex
	jobs := make(chan fileRank, len(uniqueFiles))
	for _, fr := range uniqueFiles {
		jobs <- fr
	}
	close(jobs)

	workers := min(maxEnclosingWorkers, len(uniqueFiles))
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for fr := range jobs {
				var data []byte
				enc := fr.encoding
				if ws != nil {
					if fid, ok := ws.LookupByRel(fr.file); ok {
						if rec, fresh, freshOk := ws.ReadFreshContent(fid); freshOk {
							data = fresh
							if rec.Encoding != "" && rec.Encoding != "utf-8" {
								enc = rec.Encoding
							}
						}
					}
				}
				if data == nil {
					sp, sErr := root.ResolveSafe(fr.file)
					if sErr != nil {
						continue
					}
					st, stErr := os.Stat(string(sp.Real()))
					if stErr != nil || !st.Mode().IsRegular() || st.Size() > maxEnclosingFileSize {
						continue
					}
					raw, rErr := os.ReadFile(string(sp.Real()))
					if rErr != nil {
						continue
					}
					dec, decErr := utf8cap.DecodeText(raw)
					if decErr != nil {
						continue
					}
					data = dec.Data
					if dec.Encoding != "utf-8" {
						enc = dec.Encoding
					}
				}
				lines := splitLinesSlice(string(data))
				syms := outline.Flatten(outline.Symbols(fr.file, data, 0))
				fdMu.Lock()
				fileData[fr.file] = parsedFile{lines: lines, symbols: syms, encoding: enc}
				fdMu.Unlock()
			}
		}()
	}
	wg.Wait()

	type blockKey struct {
		file  string
		start int
		end   int
		raw   bool
	}
	type blockAgg struct {
		file     string
		encoding string
		sym      *outline.FlatSymbol
		hits     []int
		fallback string
		bucket   symbolBucket
	}
	var orderKeys []blockKey
	dedup := make(map[blockKey]*blockAgg)
	rawMatches := 0
	defMatches := 0

	for _, fm := range res.Files {
		fd, hasFD := fileData[fm.File]
		for _, lm := range fm.Lines {
			if !lm.IsMatch {
				continue
			}
			rawMatches++
			var sym *outline.FlatSymbol
			if hasFD {
				sym = findInnermostSymbol(fd.symbols, lm.LineNumber)
			}
			var key blockKey
			if sym != nil {
				key = blockKey{file: fm.File, start: sym.StartLine, end: sym.EndLine}
			} else {
				key = blockKey{file: fm.File, start: lm.LineNumber, end: lm.LineNumber, raw: true}
			}
			var b symbolBucket
			if classify != nil {
				b = classify(fm.File, lm.Text)
				if b == bucketDefinitions {
					defMatches++
				}
			}
			if ex, ok := dedup[key]; ok {
				ex.hits = append(ex.hits, lm.LineNumber)
				if b != "" && ex.bucket != "" && bucketRank(b) < bucketRank(ex.bucket) {
					ex.bucket = b
				}
			} else {
				enc := fm.Encoding
				if hasFD && fd.encoding != "" {
					enc = fd.encoding
				}
				orderKeys = append(orderKeys, key)
				dedup[key] = &blockAgg{
					file:     fm.File,
					encoding: enc,
					sym:      sym,
					hits:     []int{lm.LineNumber},
					fallback: lm.Text,
					bucket:   b,
				}
			}
		}
	}

	items := make([]smartRenderItem, 0, len(orderKeys))
	for _, k := range orderKeys {
		agg := dedup[k]
		var lines []string
		if fd, ok := fileData[agg.file]; ok {
			lines = fd.lines
		}
		body, compact, lastHit := renderEnclosingBlock(agg.sym, agg.hits, lines, agg.fallback)
		items = append(items, smartRenderItem{
			bucket:      agg.bucket,
			file:        agg.file,
			encoding:    agg.encoding,
			body:        body,
			compactBody: compact,
			shrinkText:  lastHit,
			hitCount:    len(agg.hits),
		})
	}

	omNonTest, omTest := 0, 0
	if symbolMode != nil {
		sort.SliceStable(items, func(i, j int) bool {
			return bucketRank(items[i].bucket) < bucketRank(items[j].bucket)
		})
		items, omNonTest, omTest = capBucketedItems(items, symbolMode.maxResults, "blocks")
	}

	leadNote := ""
	if symbolMode != nil && defMatches == 0 && rawMatches > 0 && (rawMatches >= symbolScanCap || res.Truncated) {
		leadNote = symbolCapNoDefsNote
	}
	extraNote := ""
	if cappedFiles {
		totalMatchedFiles := 0
		seenAll := make(map[string]bool)
		for _, fm := range res.Files {
			if !seenAll[fm.File] {
				for _, lm := range fm.Lines {
					if lm.IsMatch {
						seenAll[fm.File] = true
						totalMatchedFiles++
						break
					}
				}
			}
		}
		extraNote = fmt.Sprintf("enclosing expanded for %d of %d matched files", len(uniqueFiles), totalMatchedFiles)
	}
	return createBudgetedSmartRenderer(header, items, symbolMode != nil, "blocks", omNonTest, omTest, res.Truncated, leadNote, extraNote)
}

// --- Related files discovery (type: "related") ---

var (
	relExtCands = []string{".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs", ".mts", ".cts", ".py", ".go", ".rs", ".dart", ".json"}
	relIdxCands = []string{"index.ts", "index.tsx", "index.js", "index.jsx", "index.mjs", "index.cjs", "__init__.py"}
	relESMMap   = map[string][]string{
		".js":  {".ts", ".tsx", ".mts", ".cts"},
		".jsx": {".tsx", ".ts"},
		".mjs": {".mts", ".ts"},
		".cjs": {".cts", ".ts"},
	}
	relImportLineRE = lazyre.New(`(?:^\s*(?:import|export|from|(?:pub(?:\([^)]*\))?\s+)?(?:use|mod)|#include)\b|\bfrom\s+['"]|\brequire\s*\(|\bimport\s*\()`)
	relFromRE       = lazyre.New(`\bfrom\s+['"](\.[^'"]+)['"]`)
	relSideImportRE = lazyre.New(`(?m)^[ \t]*import\s+['"](\.[^'"]+)['"]`)
	relCallImportRE = lazyre.New(`\b(?:import|require)\s*\(\s*['"](\.[^'"]+)['"]\s*\)`)
	relAtImportRE   = lazyre.New(`(?m)^[ \t]*@import\s+['"](\.[^'"]+)['"]`)
	relIncludeRE    = lazyre.New(`(?m)^[ \t]*#include\s+"([^"]+)"`)
	relPyRelFromRE  = lazyre.New(`(?m)^[ \t]*from\s+(\.+)([A-Za-z0-9_.]*)\s+import\s+([^\n#]+)`)
	relGoImportRE   = lazyre.New(`"([^"\s]+)"`)
	relQuotedRE     = lazyre.New(`['"]([^'"]+)['"]`)
	coChangeLock    = map[string]bool{
		"package-lock.json": true, "pnpm-lock.yaml": true, "yarn.lock": true,
		"bun.lock": true, "bun.lockb": true, "cargo.lock": true, "go.sum": true,
		"uv.lock": true, "poetry.lock": true, "composer.lock": true,
		"gemfile.lock": true, "podfile.lock": true,
	}
)

func resolveLocalImportPath(spec, fromDirAbs, rootAbs string) string {
	cleaned := strings.TrimSpace(spec)
	if idx := strings.IndexAny(cleaned, "?#"); idx >= 0 {
		cleaned = cleaned[:idx]
	}
	if cleaned == "" {
		return ""
	}
	base := filepath.Clean(filepath.Join(fromDirAbs, filepath.FromSlash(cleaned)))
	if !isWithinDir(rootAbs, base) {
		return ""
	}
	cands := []string{base}
	ext := strings.ToLower(filepath.Ext(base))
	if alts, ok := relESMMap[ext]; ok {
		noExt := strings.TrimSuffix(base, filepath.Ext(base))
		for _, alt := range alts {
			cands = append(cands, noExt+alt)
		}
	}
	hasKnownExt := false
	for _, e := range relExtCands {
		if ext == e {
			hasKnownExt = true
			break
		}
	}
	if !hasKnownExt {
		for _, s := range relExtCands {
			cands = append(cands, base+s)
		}
	}
	for _, idxName := range relIdxCands {
		cands = append(cands, filepath.Join(base, idxName))
	}
	for _, c := range cands {
		if !isWithinDir(rootAbs, c) {
			continue
		}
		if st, err := os.Stat(c); err == nil && st.Mode().IsRegular() {
			return c
		}
	}
	return ""
}

func isWithinDir(rootAbs, candAbs string) bool {
	rel, err := filepath.Rel(rootAbs, candAbs)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return false
	}
	return true
}

func extractRelativeSpecs(content, ext, goModName string) []string {
	seen := make(map[string]bool)
	var out []string
	add := func(s string) {
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}

	if ext == ".py" || ext == ".pyi" {
		for _, m := range relPyRelFromRE.FindAllStringSubmatch(content, -1) {
			dots := len(m[1])
			pfx := "."
			if dots > 1 {
				pfx = strings.Repeat("../", dots-1)
				pfx = strings.TrimSuffix(pfx, "/")
			}
			if m[2] != "" {
				add(pfx + "/" + strings.ReplaceAll(m[2], ".", "/"))
			} else {
				cleaned := strings.NewReplacer("(", "", ")", "").Replace(m[3])
				for _, part := range strings.Split(cleaned, ",") {
					id := strings.TrimSpace(strings.Split(part, " as ")[0])
					if isIdent(id) {
						add(pfx + "/" + id)
					}
				}
			}
		}
		return out
	}

	if ext == ".go" {
		inBlock := false
		for _, line := range strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n") {
			t := strings.TrimSpace(line)
			if strings.HasPrefix(t, "//") {
				continue
			}
			if strings.HasPrefix(t, "import (") {
				inBlock = true
				continue
			}
			if inBlock {
				if t == ")" {
					inBlock = false
					continue
				}
				if m := relGoImportRE.FindStringSubmatch(t); m != nil {
					add(resolveGoSpecToMarker(m[1], goModName))
				}
				continue
			}
			if strings.HasPrefix(t, "import ") {
				if m := relGoImportRE.FindStringSubmatch(t); m != nil {
					add(resolveGoSpecToMarker(m[1], goModName))
				}
			}
		}
		return out
	}

	for _, re := range []*lazyre.Regexp{relFromRE, relSideImportRE, relCallImportRE, relAtImportRE} {
		for _, m := range re.FindAllStringSubmatch(content, -1) {
			add(m[1])
		}
	}
	if cLikeExts[ext] {
		for _, m := range relIncludeRE.FindAllStringSubmatch(content, -1) {
			if strings.HasPrefix(m[1], ".") {
				add(m[1])
			} else {
				add("./" + m[1])
			}
		}
	}
	return out
}

func resolveGoSpecToMarker(spec, goModName string) string {
	if strings.HasPrefix(spec, ".") {
		return spec
	}
	if goModName != "" && strings.HasPrefix(spec, goModName+"/") {
		return "gomod:" + strings.TrimPrefix(spec, goModName+"/")
	}
	return ""
}

func isIdent(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		isAlpha := (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || c == '_'
		isDigit := c >= '0' && c <= '9'
		if i == 0 && !isAlpha {
			return false
		}
		if !isAlpha && !isDigit {
			return false
		}
	}
	return true
}

func readGoModModule(rootAbs string) string {
	raw, err := os.ReadFile(filepath.Join(rootAbs, "go.mod"))
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(raw), "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "module ") {
			return strings.TrimSpace(strings.TrimPrefix(t, "module "))
		}
	}
	return ""
}

func findLocalImports(targetAbs, rootAbs string) []string {
	st, err := os.Stat(targetAbs)
	if err != nil || !st.Mode().IsRegular() || st.Size() > maxEnclosingFileSize {
		return nil
	}
	raw, err := os.ReadFile(targetAbs)
	if err != nil {
		return nil
	}
	dec, err := utf8cap.DecodeText(raw)
	if err != nil {
		return nil
	}
	ext := strings.ToLower(filepath.Ext(targetAbs))
	goMod := ""
	if ext == ".go" {
		goMod = readGoModModule(rootAbs)
	}
	specs := extractRelativeSpecs(dec.Text, ext, goMod)
	if len(specs) == 0 {
		return nil
	}
	fromDir := filepath.Dir(targetAbs)
	seen := make(map[string]bool)
	var out []string
	for _, sp := range specs {
		if strings.HasPrefix(sp, "gomod:") {
			relDir := strings.TrimPrefix(sp, "gomod:")
			pkgDir := filepath.Join(rootAbs, filepath.FromSlash(relDir))
			entries, rErr := os.ReadDir(pkgDir)
			if rErr != nil {
				continue
			}
			for _, e := range entries {
				if !e.IsDir() && strings.HasSuffix(e.Name(), ".go") && !strings.HasSuffix(e.Name(), "_test.go") {
					cand := filepath.Join(pkgDir, e.Name())
					if cand == targetAbs {
						continue
					}
					rel, _ := filepath.Rel(rootAbs, cand)
					relPosix := filepath.ToSlash(rel)
					if !seen[relPosix] {
						seen[relPosix] = true
						out = append(out, relPosix)
					}
					break
				}
			}
			continue
		}
		resolved := resolveLocalImportPath(sp, fromDir, rootAbs)
		if resolved == "" || sameFileAbs(resolved, targetAbs) {
			continue
		}
		rel, err := filepath.Rel(rootAbs, resolved)
		if err != nil {
			continue
		}
		relPosix := filepath.ToSlash(rel)
		if !seen[relPosix] {
			seen[relPosix] = true
			out = append(out, relPosix)
		}
	}
	sort.Strings(out)
	return out
}

func sameFileAbs(a, b string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
	}
	return filepath.Clean(a) == filepath.Clean(b)
}

func findReverseImporters(ctx context.Context, ws *index.Workspace, root pathutil.ConfirmedRoot, targetAbs, relTarget string, denySensitive bool) []string {
	ext := path.Ext(relTarget)
	stem := strings.TrimSuffix(path.Base(relTarget), ext)
	parent := path.Base(path.Dir(relTarget))
	needle := stem
	if (stem == "index" || stem == "__init__" || ext == ".go") && parent != "" && parent != "." {
		needle = parent
	}
	if needle == "" {
		return nil
	}
	res, err := search.Run(ctx, ws, root.Real(), search.Query{
		Kind:          search.KindText,
		Pattern:       needle,
		MaxResults:    200,
		DenySensitive: denySensitive,
	})
	if err != nil {
		return nil
	}
	rootAbs := string(root.Real())
	segRE := regexp.MustCompile(`(?:^|[./:'"\\\s(])` + regexp.QuoteMeta(needle) + `(?:$|[./:'"\\\s;,)])`)
	goMod := ""
	if ext == ".go" {
		goMod = readGoModModule(rootAbs)
	}
	targetDirPosix := path.Dir(relTarget)
	if targetDirPosix == "." {
		targetDirPosix = ""
	}
	var importers []string
	for _, fm := range res.Files {
		if fm.File == relTarget {
			continue
		}
		fromDir := filepath.Dir(filepath.Join(rootAbs, filepath.FromSlash(fm.File)))
		matched := false
		for _, lm := range fm.Lines {
			if !lm.IsMatch {
				continue
			}
			t := strings.TrimSpace(lm.Text)
			if t == "" || isCommentLine(t) || !relImportLineRE.MatchString(t) {
				if ext != ".go" || !strings.HasPrefix(t, `"`) {
					continue
				}
			}
			if ext == ".go" && goMod != "" && targetDirPosix != "" {
				if strings.Contains(t, `"`+goMod+"/"+targetDirPosix+`"`) {
					matched = true
					break
				}
			}
			var relSpecs []string
			for _, m := range relQuotedRE.FindAllStringSubmatch(t, -1) {
				if strings.HasPrefix(m[1], ".") {
					relSpecs = append(relSpecs, m[1])
				}
			}
			if len(relSpecs) > 0 {
				for _, sp := range relSpecs {
					if r := resolveLocalImportPath(sp, fromDir, rootAbs); r != "" && sameFileAbs(r, targetAbs) {
						matched = true
						break
					}
				}
				if matched {
					break
				}
				continue
			}
			if strings.HasPrefix(t, "from ") && strings.Contains(t, " import ") {
				for _, sp := range extractRelativeSpecs(t, ".py", "") {
					if r := resolveLocalImportPath(sp, fromDir, rootAbs); r != "" && sameFileAbs(r, targetAbs) {
						matched = true
						break
					}
				}
				if matched {
					break
				}
				continue
			}
			quoted := relQuotedRE.FindAllStringSubmatch(t, -1)
			if len(quoted) > 0 {
				for _, q := range quoted {
					if segRE.MatchString(q[1]) {
						matched = true
						break
					}
				}
				if matched {
					break
				}
				continue
			}
			if segRE.MatchString(t) {
				matched = true
				break
			}
		}
		if matched {
			importers = append(importers, fm.File)
		}
	}
	sort.Strings(importers)
	return importers
}

func findMatchingTests(relTarget, rootAbs string) []string {
	dir := path.Dir(relTarget)
	if dir == "." {
		dir = ""
	}
	stem := strings.TrimSuffix(path.Base(relTarget), path.Ext(relTarget))
	if stem == "" {
		return nil
	}
	esc := regexp.QuoteMeta(stem)
	stdRE := regexp.MustCompile(`(?i)^(?:` + esc + `\.(?:test|spec)\.[^.]+|test_` + esc + `\.py|` + esc + `_test\.go)$`)
	dunderRE := regexp.MustCompile(`(?i)^` + esc + `(?:\.(?:test|spec))?\.[^.]+$`)

	stripped := dir
	for _, pfx := range []string{"src/", "lib/", "app/", "pkg/"} {
		if strings.HasPrefix(stripped, pfx) {
			stripped = strings.TrimPrefix(stripped, pfx)
			break
		}
	}

	dirs := make(map[string]*regexp.Regexp)
	addDir := func(d string, re *regexp.Regexp) {
		c := strings.Trim(d, "/")
		if _, ok := dirs[c]; !ok {
			dirs[c] = re
		}
	}
	addDir(dir, stdRE)
	if dir != "" {
		addDir(dir+"/__tests__", dunderRE)
	} else {
		addDir("__tests__", dunderRE)
	}
	for _, r := range []string{"test", "tests", "__tests__", "spec", "specs"} {
		re := stdRE
		if r == "__tests__" {
			re = dunderRE
		}
		addDir(r, re)
		if stripped != "" && stripped != dir {
			addDir(r+"/"+stripped, re)
		}
		if dir != "" {
			addDir(r+"/"+dir, re)
		}
	}

	found := make(map[string]bool)
	scan := func(relDir string, re *regexp.Regexp) []string {
		absDir := rootAbs
		if relDir != "" {
			absDir = filepath.Join(rootAbs, filepath.FromSlash(relDir))
		}
		entries, err := os.ReadDir(absDir)
		if err != nil {
			return nil
		}
		var subs []string
		for _, e := range entries {
			if !e.IsDir() && re.MatchString(e.Name()) {
				rf := e.Name()
				if relDir != "" {
					rf = relDir + "/" + e.Name()
				}
				if rf != relTarget {
					found[rf] = true
				}
			} else if e.IsDir() && (relDir == "test" || relDir == "tests") && !strings.HasPrefix(e.Name(), ".") {
				subs = append(subs, relDir+"/"+e.Name())
			}
		}
		return subs
	}

	var extra []string
	for d, re := range dirs {
		for _, sub := range scan(d, re) {
			if _, exists := dirs[sub]; !exists {
				extra = append(extra, sub)
			}
		}
	}
	sort.Strings(extra)
	if len(extra) > 12 {
		extra = extra[:12]
	}
	for _, sub := range extra {
		scan(sub, stdRE)
	}

	out := make([]string, 0, len(found))
	for f := range found {
		out = append(out, f)
	}
	sort.Strings(out)
	return out
}

func findGitCoChanges(ctx context.Context, relTarget, rootAbs string, denySensitive bool) []string {
	safeArgs, err := security.ValidateReadOnlyGitArgs([]string{
		"log", "--relative", "--full-diff", "-n", "50", "--name-only", "--format=%x1e", "--", relTarget,
	})
	if err != nil {
		return nil
	}
	gitCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	out, err := proc.Run(gitCtx, proc.Spec{
		Path: "git",
		Args: append([]string{"-c", "core.quotePath=false"}, safeArgs...),
		Dir:  rootAbs,
		Env:  []string{"GIT_TERMINAL_PROMPT=0"},
	})
	stdout := out.Stdout.String()
	if err != nil || out.TimedOut || out.ExitCode != 0 || stdout == "" {
		return nil
	}
	chunks := strings.Split(stdout, "\x1e")
	if len(chunks) <= 1 {
		return nil
	}
	commits := chunks[1:]

	pruned := ignore.Pruned(ignore.ProfileWalk)
	targetSegs := strings.Split(relTarget, "/")
	targetIsLock := coChangeLock[strings.ToLower(targetSegs[len(targetSegs)-1])]
	targetIgnored := make(map[string]bool)
	for _, seg := range targetSegs[:len(targetSegs)-1] {
		low := strings.ToLower(seg)
		if _, ok := pruned[seg]; ok {
			targetIgnored[low] = true
		} else if _, ok := pruned[low]; ok {
			targetIgnored[low] = true
		}
	}

	isIgnoredCoChange := func(relFile string) bool {
		segs := strings.Split(relFile, "/")
		base := strings.ToLower(segs[len(segs)-1])
		if !targetIsLock && coChangeLock[base] {
			return true
		}
		for _, seg := range segs[:len(segs)-1] {
			low := strings.ToLower(seg)
			if !targetIgnored[low] {
				if _, ok := pruned[seg]; ok {
					return true
				}
				if _, ok := pruned[low]; ok {
					return true
				}
			}
		}
		return false
	}

	counts := make(map[string]int)
	for _, chunk := range commits {
		seen := make(map[string]bool)
		for _, raw := range strings.Split(chunk, "\n") {
			f := strings.TrimSuffix(raw, "\r")
			if f == "" || f == relTarget || seen[f] || isIgnoredCoChange(f) {
				continue
			}
			if denySensitive && security.IsSensitivePath(f) {
				continue
			}
			seen[f] = true
			counts[f]++
		}
	}

	type kv struct {
		file string
		cnt  int
	}
	ranked := make([]kv, 0, len(counts))
	for f, c := range counts {
		ranked = append(ranked, kv{file: f, cnt: c})
	}
	sort.Slice(ranked, func(i, j int) bool {
		if ranked[i].cnt != ranked[j].cnt {
			return ranked[i].cnt > ranked[j].cnt
		}
		return ranked[i].file < ranked[j].file
	})

	var results []string
	for _, item := range ranked {
		if len(results) >= 5 {
			break
		}
		abs := filepath.Join(rootAbs, filepath.FromSlash(item.file))
		if !isWithinDir(rootAbs, abs) {
			continue
		}
		if denySensitive {
			resolved, rErr := pathutil.Real(pathutil.Abs(abs))
			if rErr != nil {
				continue
			}
			realAbs := string(resolved)
			if security.IsSensitivePath(abs) || security.IsSensitivePath(realAbs) {
				continue
			}
		}
		if st, sErr := os.Stat(abs); sErr == nil && st.Mode().IsRegular() {
			results = append(results, fmt.Sprintf("%s (%d/%d)", item.file, item.cnt, len(commits)))
		}
	}
	return results
}

func runRelatedQuery(ctx context.Context, header string, pattern string, root pathutil.ConfirmedRoot, ws *index.Workspace, denySensitive bool) (renderedSmartSection, error) {
	trimmed := strings.TrimSpace(pattern)
	if trimmed == "" {
		return renderedSmartSection{}, fmt.Errorf("related query 'pattern' must be a non-empty file path")
	}
	sp, err := root.ResolveSafe(trimmed)
	if err != nil {
		return renderedSmartSection{}, err
	}
	relTarget := sp.Rel()
	if denySensitive && (security.IsSensitivePath(relTarget) || security.IsSensitivePath(string(sp.Real()))) {
		return renderedSmartSection{}, fmt.Errorf("sensitive file denied")
	}
	st, err := os.Stat(string(sp.Real()))
	if err != nil {
		return renderedSmartSection{}, fmt.Errorf("target file does not exist: %s", trimmed)
	}
	if !st.Mode().IsRegular() {
		return renderedSmartSection{}, fmt.Errorf("target path is not a regular file: %s", trimmed)
	}

	rootAbs := string(root.Real())
	targetAbs := string(sp.Real())

	var imports, importedBy, tests, coChanges []string
	var wg sync.WaitGroup
	wg.Add(4)
	go func() {
		defer wg.Done()
		imports = findLocalImports(targetAbs, rootAbs)
	}()
	go func() {
		defer wg.Done()
		importedBy = findReverseImporters(ctx, ws, root, targetAbs, relTarget, denySensitive)
	}()
	go func() {
		defer wg.Done()
		tests = findMatchingTests(relTarget, rootAbs)
	}()
	go func() {
		defer wg.Done()
		coChanges = findGitCoChanges(ctx, relTarget, rootAbs, denySensitive)
	}()
	wg.Wait()

	type sec struct {
		label string
		items []string
	}
	secs := []sec{
		{label: "Imports:", items: imports},
		{label: "Imported by:", items: importedBy},
		{label: "Tests:", items: tests},
		{label: "Git co-change:", items: coChanges},
	}

	render := func(bb int) string {
		bounded := bb > 0
		fmtCounts := func(cnts []int) string {
			var b strings.Builder
			b.WriteString(header)
			for i, s := range secs {
				b.WriteByte('\n')
				if len(s.items) == 0 {
					b.WriteString(s.label)
					b.WriteString(" (none)")
					continue
				}
				b.WriteString(s.label)
				for j := 0; j < cnts[i]; j++ {
					b.WriteString("\n  ")
					b.WriteString(s.items[j])
				}
				if len(s.items) > cnts[i] {
					fmt.Fprintf(&b, "\n  ... (+%d more)", len(s.items)-cnts[i])
				}
			}
			return b.String()
		}

		fullCounts := make([]int, len(secs))
		for i, s := range secs {
			fullCounts[i] = len(s.items)
		}
		full := fmtCounts(fullCounts)
		if !bounded || utf8cap.EscapedLen(full) <= bb {
			return full
		}
		cnts := make([]int, len(secs))
		best := fmtCounts(cnts)
		if utf8cap.EscapedLen(best) > bb {
			return utf8cap.TruncateEscaped(best, utf8cap.Budget(bb))
		}
		for moved := true; moved; {
			moved = false
			for i := range secs {
				if cnts[i] >= len(secs[i].items) {
					continue
				}
				cnts[i]++
				cand := fmtCounts(cnts)
				if utf8cap.EscapedLen(cand) <= bb {
					best = cand
					moved = true
				} else {
					cnts[i]--
				}
			}
		}
		return best
	}

	return renderedSmartSection{
		text: render(0),
		customFit: func(budget int) string {
			return render(budget)
		},
	}, nil
}
