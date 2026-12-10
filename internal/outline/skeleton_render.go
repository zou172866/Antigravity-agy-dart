package outline

import (
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"

	"agy-dart/internal/utf8cap"
)

type skeletonLang string

const (
	skelTS    skeletonLang = "ts"
	skelPy    skeletonLang = "py"
	skelGo    skeletonLang = "go"
	skelRust  skeletonLang = "rust"
	skelCLike skeletonLang = "clike"
)

var skeletonExtMap = map[string]skeletonLang{
	".ts":    skelTS,
	".tsx":   skelTS,
	".mts":   skelTS,
	".cts":   skelTS,
	".js":    skelTS,
	".jsx":   skelTS,
	".mjs":   skelTS,
	".cjs":   skelTS,
	".py":    skelPy,
	".pyi":   skelPy,
	".go":    skelGo,
	".rs":    skelRust,
	".java":  skelCLike,
	".kt":    skelCLike,
	".kts":   skelCLike,
	".cs":    skelCLike,
	".swift": skelCLike,
	".dart":  skelCLike,
	".c":     skelCLike,
	".cc":    skelCLike,
	".cpp":   skelCLike,
	".cxx":   skelCLike,
	".h":     skelCLike,
	".hpp":   skelCLike,
	".hh":    skelCLike,
	".hxx":   skelCLike,
}

var skeletonTypeKinds = map[string]bool{
	"interface": true, "type": true, "enum": true, "struct": true,
	"trait": true, "record": true, "protocol": true, "union": true,
}

var skeletonContainerKinds = map[string]bool{
	"class": true, "impl": true, "namespace": true, "mod": true,
	"module": true, "extension": true, "mixin": true, "actor": true,
}

// RenderSkeleton renders signatures/types without function bodies within budget.
func RenderSkeleton(relPath string, src []byte, syms []Symbol, budget utf8cap.Budget) string {
	return RenderSkeletonWithEncoding(relPath, "", src, syms, budget)
}

// RenderSkeletonWithEncoding renders a compact skeleton (signatures without bodies)
// for supported code files, falling back to standard outline rendering for other formats.
func RenderSkeletonWithEncoding(relPath, encoding string, src []byte, syms []Symbol, budget utf8cap.Budget) string {
	lines := splitLines(string(src))
	lineCount := len(lines)
	ext := strings.ToLower(path.Ext(relPath))
	lang, ok := skeletonExtMap[ext]
	if !ok {
		return RenderWithEncoding(relPath, encoding, lineCount, syms, budget)
	}
	if len(syms) == 0 {
		return RenderWithEncoding(relPath, encoding, lineCount, syms, budget)
	}

	limit := int(budget)
	if limit <= 0 {
		return ""
	}
	encSuffix := ""
	if tag := utf8cap.FormatReadOnlyEncodingTag(encoding); tag != "" {
		encSuffix = " " + tag
	}
	header := fmt.Sprintf("## Skeleton: %s (%d lines)%s", relPath, lineCount, encSuffix)
	if utf8cap.EscapedLen(header) > limit {
		return utf8cap.TruncateEscaped(header, budget)
	}

	blocks := buildSkeletonBlocks(lines, syms, lang)
	if len(blocks) == 0 {
		return RenderWithEncoding(relPath, encoding, lineCount, syms, budget)
	}

	return packSkeletonBlocks(header, blocks, limit)
}

type skeletonBlock struct {
	text string
}

var (
	skelTSImportRE    = regexp.MustCompile(`^import\b`)
	skelTSRequireRE   = regexp.MustCompile(`^(?:const|let|var)\s+[^=]+=\s*require\s*\(`)
	skelPyImportRE    = regexp.MustCompile(`^(?:import\s+\S|from\s+\S+\s+import\b)`)
	skelGoImportRE    = regexp.MustCompile(`^import\s+(?:[A-Za-z_.]\w*\s+)?"`)
	skelRustImportRE  = regexp.MustCompile(`^(?:pub(?:\([^)]*\))?\s+)?(?:use|extern\s+crate)\s+`)
	skelCLikeImportRE = regexp.MustCompile(`^(?:import\s+|using\s+[^\s(]|#include\s+[<"])`)
)

func capSkelLine(line string, maxLen int) string {
	if len(line) <= maxLen {
		return line
	}
	return utf8cap.Truncate(line, maxLen-3) + "..."
}

func extractSkeletonImports(lines []string, lang skeletonLang) []string {
	var imports []string
	inBlockCmt := false
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		if lang != skelPy {
			wasC := inBlockCmt
			scanCBraces(line, &inBlockCmt)
			if wasC {
				continue
			}
		}
		t := strings.TrimSpace(line)
		if t == "" {
			continue
		}
		indented := strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t")
		switch lang {
		case skelTS:
			if !indented {
				if skelTSImportRE.MatchString(t) && !strings.HasPrefix(t, "import(") && !strings.HasPrefix(t, "import (") {
					if strings.Contains(t, "{") && !strings.Contains(t, "}") && !strings.HasSuffix(t, ";") {
						parts := []string{t}
						j := i + 1
						for j < len(lines) && j < i+30 {
							pt := strings.TrimSpace(lines[j])
							if pt != "" {
								parts = append(parts, pt)
							}
							if strings.Contains(pt, " from ") || strings.HasSuffix(pt, ";") {
								break
							}
							j++
						}
						imports = append(imports, capSkelLine(collapseSpaces(strings.Join(parts, " ")), 140))
						i = min(j, len(lines)-1)
					} else {
						imports = append(imports, capSkelLine(t, 140))
					}
				} else if skelTSRequireRE.MatchString(t) {
					imports = append(imports, capSkelLine(t, 140))
				}
			}
		case skelPy:
			if !indented && skelPyImportRE.MatchString(t) {
				if strings.Contains(t, "(") && !strings.Contains(t, ")") {
					parts := []string{t}
					j := i + 1
					for j < len(lines) && j < i+20 {
						pt := strings.TrimSpace(lines[j])
						if pt != "" && !strings.HasPrefix(pt, "#") {
							parts = append(parts, pt)
						}
						if strings.Contains(pt, ")") {
							break
						}
						j++
					}
					imports = append(imports, capSkelLine(collapseSpaces(strings.Join(parts, " ")), 140))
					i = min(j, len(lines)-1)
				} else {
					imports = append(imports, capSkelLine(t, 140))
				}
			}
		case skelGo:
			if strings.HasPrefix(t, "import (") || strings.HasPrefix(t, "import(") {
				j := i + 1
				for j < len(lines) && !strings.HasPrefix(strings.TrimSpace(lines[j]), ")") {
					spec := strings.TrimSpace(strings.SplitN(lines[j], "//", 2)[0])
					if strings.Contains(spec, `"`) {
						imports = append(imports, capSkelLine("import "+spec, 140))
					}
					j++
				}
				i = min(j, len(lines)-1)
			} else if skelGoImportRE.MatchString(t) {
				imports = append(imports, capSkelLine(t, 140))
			}
		case skelRust:
			if !indented && skelRustImportRE.MatchString(t) {
				if !strings.HasSuffix(t, ";") {
					parts := []string{t}
					j := i + 1
					for j < len(lines) && j < i+20 {
						pt := strings.TrimSpace(lines[j])
						if pt != "" {
							parts = append(parts, pt)
						}
						if strings.HasSuffix(pt, ";") {
							break
						}
						j++
					}
					imports = append(imports, capSkelLine(collapseSpaces(strings.Join(parts, " ")), 140))
					i = min(j, len(lines)-1)
				} else {
					imports = append(imports, capSkelLine(t, 140))
				}
			}
		case skelCLike:
			if skelCLikeImportRE.MatchString(t) {
				imports = append(imports, capSkelLine(t, 140))
			}
		}
	}
	if len(imports) <= 6 {
		return imports
	}
	cmt := "//"
	if lang == skelPy {
		cmt = "#"
	}
	return append(imports[:6], fmt.Sprintf("%s ... (+%d more imports)", cmt, len(imports)-6))
}

func extractPrecedingDoc(lines []string, startIdx, minIdx int, lang skeletonLang) []string {
	prevIdx := startIdx - 1
	if prevIdx < minIdx || prevIdx < 0 || prevIdx >= len(lines) {
		return nil
	}
	prevTrim := strings.TrimSpace(lines[prevIdx])
	if prevTrim == "" {
		return nil
	}
	linePfx := "//"
	if lang == skelPy {
		linePfx = "#"
	}
	if strings.HasPrefix(prevTrim, linePfx) {
		var block []string
		for k := prevIdx; k >= minIdx && prevIdx-k < 12; k-- {
			t := strings.TrimSpace(lines[k])
			if !strings.HasPrefix(t, linePfx) {
				break
			}
			body := strings.TrimLeft(t, "/# \t")
			body = strings.Trim(body, "-=*_")
			if body != "" {
				block = append([]string{lines[k]}, block...)
			}
		}
		if len(block) > 2 {
			block = block[:2]
		}
		return block
	}
	if lang != skelPy && strings.HasSuffix(prevTrim, "*/") {
		openIdx := prevIdx
		for openIdx >= minIdx && prevIdx-openIdx < 20 && !strings.Contains(lines[openIdx], "/*") {
			openIdx--
		}
		if openIdx < minIdx || !strings.HasPrefix(strings.TrimSpace(lines[openIdx]), "/*") {
			return nil
		}
		if prevIdx-openIdx+1 <= 2 {
			return append([]string(nil), lines[openIdx:prevIdx+1]...)
		}
		ind := leadingWS(lines[startIdx])
		var summary []string
		for k := openIdx; k <= prevIdx && len(summary) < 2; k++ {
			c := strings.TrimSpace(lines[k])
			c = strings.TrimLeft(c, "/* \t")
			c = strings.TrimRight(c, "/* \t")
			if c != "" && !strings.HasPrefix(c, "@") && strings.Trim(c, "-=*_") != "" {
				summary = append(summary, c)
			}
		}
		if len(summary) == 1 {
			return []string{fmt.Sprintf("%s/** %s */", ind, summary[0])}
		}
		if len(summary) == 2 {
			return []string{fmt.Sprintf("%s/** %s", ind, summary[0]), fmt.Sprintf("%s * %s */", ind, summary[1])}
		}
	}
	return nil
}

func leadingWS(s string) string {
	i := 0
	for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
		i++
	}
	return s[:i]
}

func collapseBraceCallable(lines []string, startLine, endLine int, isContainer bool) ([]string, int) {
	startIdx := max(0, startLine-1)
	endIdx := min(len(lines)-1, endLine-1)
	maxIdx := min(endIdx, startIdx+5)
	var sigLines []string
	inBlockCmt := false
	for i := startIdx; i <= maxIdx; i++ {
		line := lines[i]
		openIdx := findFirstTopBraceOnLine(line, &inBlockCmt)
		if openIdx >= 0 {
			before := strings.TrimRight(line[:openIdx], " \t\r")
			suffix := fmt.Sprintf("{ ... } // L%d-L%d", startLine, endLine)
			if isContainer {
				suffix = "{"
			}
			if strings.TrimSpace(before) != "" {
				sigLines = append(sigLines, before+" "+suffix)
			} else if len(sigLines) > 0 {
				sigLines[len(sigLines)-1] = strings.TrimRight(sigLines[len(sigLines)-1], " \t\r") + " " + suffix
			} else if isContainer {
				sigLines = append(sigLines, strings.TrimRight(line, " \t\r"))
			} else {
				sigLines = append(sigLines, leadingWS(line)+suffix)
			}
			return sigLines, i + 1
		}
		sigLines = append(sigLines, line)
		if i == endIdx || strings.HasSuffix(strings.TrimSpace(line), ";") {
			return sigLines, i + 1
		}
	}
	if len(sigLines) > 0 {
		last := strings.TrimRight(sigLines[len(sigLines)-1], " \t\r")
		if isContainer {
			if !strings.HasSuffix(last, "{") {
				sigLines[len(sigLines)-1] = last + " ... {"
			}
		} else if endLine > startLine {
			if maxIdx < endIdx {
				sigLines[len(sigLines)-1] = fmt.Sprintf("%s ... { ... } // L%d-L%d", last, startLine, endLine)
			} else {
				sigLines[len(sigLines)-1] = fmt.Sprintf("%s // L%d-L%d", last, startLine, endLine)
			}
		}
	}
	return sigLines, maxIdx + 1
}

func findFirstTopBraceOnLine(line string, inBlockCmt *bool) int {
	var q byte
	for j := 0; j < len(line); j++ {
		ch := line[j]
		var nxt byte
		if j+1 < len(line) {
			nxt = line[j+1]
		}
		if *inBlockCmt {
			if ch == '*' && nxt == '/' {
				*inBlockCmt = false
				j++
			}
			continue
		}
		if q != 0 {
			if ch == '\\' {
				j++
				continue
			}
			if ch == q {
				q = 0
			}
			continue
		}
		if ch == '/' && nxt == '/' {
			break
		}
		if ch == '/' && nxt == '*' {
			*inBlockCmt = true
			j++
			continue
		}
		if ch == '\'' || ch == '"' || ch == '`' {
			q = ch
			continue
		}
		if ch == '{' {
			return j
		}
	}
	return -1
}

var pyHeaderKeywordRE = regexp.MustCompile(`^[ \t]*(?:async\s+def|def|class)\b`)
var pyDataclassFieldRE = regexp.MustCompile(`^[A-Za-z_]\w*\s*:`)

type pyMemberChunk struct {
	line int
	text string
}

func pyBracketDelta(line string) int {
	delta := 0
	var q byte
	for j := 0; j < len(line); j++ {
		ch := line[j]
		if q != 0 {
			if ch == '\\' {
				j++
				continue
			}
			if ch == q {
				q = 0
			}
			continue
		}
		if ch == '#' {
			break
		}
		if ch == '\'' || ch == '"' {
			q = ch
			continue
		}
		switch ch {
		case '(', '[', '{':
			delta++
		case ')', ']', '}':
			delta--
		}
	}
	return delta
}

func extractDataclassFields(lines []string, sym Symbol, hdrEnd int) []pyMemberChunk {
	if !strings.Contains(sym.Detail, "@dataclass") {
		return nil
	}
	classIdx := max(0, hdrEnd-1)
	for k := max(0, sym.StartLine-1); k < min(len(lines), sym.EndLine); k++ {
		if pyHeaderKeywordRE.MatchString(lines[k]) {
			classIdx = k
			break
		}
	}
	classInd := leadingIndentCols(lines[classIdx])
	inChild := func(line1 int) bool {
		for _, c := range sym.Children {
			if line1 >= c.StartLine && line1 <= c.EndLine {
				return true
			}
		}
		return false
	}

	var out []pyMemberChunk
	var docQuote string
	maxLine := min(len(lines), sym.EndLine)
	for i := hdrEnd; i < maxLine && len(out) < 20; i++ {
		if inChild(i + 1) {
			continue
		}
		line := lines[i]
		t := strings.TrimSpace(line)
		if docQuote != "" {
			if strings.Contains(t, docQuote) {
				docQuote = ""
			}
			continue
		}
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		if strings.HasPrefix(t, `"""`) || strings.HasPrefix(t, `'''`) {
			q := t[:3]
			if strings.Count(t, q) < 2 {
				docQuote = q
			}
			continue
		}
		if leadingIndentCols(line) <= classInd {
			break
		}
		if !pyDataclassFieldRE.MatchString(t) {
			continue
		}
		startLine := i + 1
		fieldLines := []string{line}
		depth := pyBracketDelta(line)
		for depth > 0 && i+1 < maxLine && len(fieldLines) < 3 {
			if inChild(i + 2) {
				break
			}
			i++
			fieldLines = append(fieldLines, lines[i])
			depth += pyBracketDelta(lines[i])
		}
		if depth > 0 {
			fieldLines[len(fieldLines)-1] = strings.TrimRight(fieldLines[len(fieldLines)-1], " \t\r") + " ..."
		}
		out = append(out, pyMemberChunk{line: startLine, text: strings.Join(fieldLines, "\n")})
	}
	return out
}

func collapsePythonCallable(lines []string, startLine, endLine int, isClass bool) ([]string, int) {
	startIdx := max(0, startLine-1)
	endIdx := min(len(lines)-1, endLine-1)
	defIdx := startIdx
	for k := startIdx; k <= min(endIdx, startIdx+12); k++ {
		if pyHeaderKeywordRE.MatchString(lines[k]) {
			defIdx = k
			break
		}
	}
	var out []string
	for k := startIdx; k < defIdx && len(out) < 2; k++ {
		if strings.HasPrefix(strings.TrimSpace(lines[k]), "@") {
			out = append(out, lines[k])
		}
	}
	brDepth := 0
	var q byte
	maxIdx := min(endIdx, defIdx+5)
	for i := defIdx; i <= maxIdx; i++ {
		line := lines[i]
		colonPos := -1
		for j := 0; j < len(line); j++ {
			ch := line[j]
			if q != 0 {
				if ch == '\\' {
					j++
					continue
				}
				if ch == q {
					q = 0
				}
				continue
			}
			if ch == '#' {
				break
			}
			if ch == '\'' || ch == '"' {
				q = ch
				continue
			}
			switch ch {
			case '(', '[', '{':
				brDepth++
			case ')', ']', '}':
				if brDepth > 0 {
					brDepth--
				}
			case ':':
				if brDepth == 0 {
					colonPos = j
				}
			}
			if colonPos >= 0 {
				break
			}
		}
		q = 0
		if colonPos >= 0 {
			prefix := strings.TrimRight(line[:colonPos+1], " \t\r")
			if isClass {
				out = append(out, prefix)
			} else if endLine == startLine && len(line) <= 120 {
				out = append(out, line)
			} else {
				out = append(out, fmt.Sprintf("%s ... # L%d-L%d", prefix, startLine, endLine))
			}
			return out, i + 1
		}
		out = append(out, line)
	}
	if len(out) > 0 {
		last := strings.TrimRight(out[len(out)-1], " \t\r")
		if isClass {
			out[len(out)-1] = last + " ...:"
		} else {
			out[len(out)-1] = fmt.Sprintf("%s ... # L%d-L%d", last, startLine, endLine)
		}
	}
	return out, maxIdx + 1
}

func renderTypeBlock(lines []string, sym Symbol, lang skeletonLang) []string {
	s := max(0, sym.StartLine-1)
	e := min(len(lines)-1, sym.EndLine-1)
	if e < s {
		return nil
	}
	if e-s+1 <= 15 {
		return append([]string(nil), lines[s:e+1]...)
	}
	cmt := "//"
	if lang == skelPy {
		cmt = "#"
	}
	lastTrim := strings.TrimSpace(lines[e])
	if lastTrim == "}" || lastTrim == "};" {
		out := append([]string(nil), lines[s:s+13]...)
		out = append(out, fmt.Sprintf("  %s ... (L%d-L%d)", cmt, sym.StartLine+13, sym.EndLine-1))
		out = append(out, lines[e])
		return out
	}
	out := append([]string(nil), lines[s:s+14]...)
	out = append(out, fmt.Sprintf("  %s ... (L%d-L%d)", cmt, sym.StartLine+14, sym.EndLine))
	return out
}

func buildSkeletonBlocks(lines []string, syms []Symbol, lang skeletonLang) []skeletonBlock {
	var blocks []skeletonBlock
	if imports := extractSkeletonImports(lines, lang); len(imports) > 0 {
		blocks = append(blocks, skeletonBlock{text: strings.Join(imports, "\n")})
	}
	prevEnd := 0
	for _, sym := range syms {
		docLines := extractPrecedingDoc(lines, max(0, sym.StartLine-1), prevEnd, lang)
		switch {
		case skeletonTypeKinds[sym.Kind]:
			rendered := renderTypeBlock(lines, sym, lang)
			all := append(docLines, rendered...)
			blocks = append(blocks, skeletonBlock{text: strings.Join(all, "\n")})
		case skeletonContainerKinds[sym.Kind]:
			var hdrLines []string
			var hdrEnd int
			if lang == skelPy {
				hdrLines, hdrEnd = collapsePythonCallable(lines, sym.StartLine, sym.EndLine, true)
			} else {
				hdrLines, hdrEnd = collapseBraceCallable(lines, sym.StartLine, sym.EndLine, true)
			}
			ind := leadingWS(lines[max(0, min(len(lines)-1, sym.StartLine-1))])
			hasClosing := lang != skelPy && sym.EndLine > hdrEnd
			var orderedMembers []pyMemberChunk
			mPrev := hdrEnd
			for _, c := range sym.Children {
				cDoc := extractPrecedingDoc(lines, max(0, c.StartLine-1), mPrev, lang)
				var cBody []string
				if skeletonTypeKinds[c.Kind] {
					cBody = renderTypeBlock(lines, c, lang)
				} else if lang == skelPy {
					cBody, _ = collapsePythonCallable(lines, c.StartLine, c.EndLine, false)
				} else {
					cBody, _ = collapseBraceCallable(lines, c.StartLine, c.EndLine, false)
				}
				orderedMembers = append(orderedMembers, pyMemberChunk{
					line: c.StartLine,
					text: strings.Join(append(cDoc, cBody...), "\n"),
				})
				if c.EndLine > mPrev {
					mPrev = c.EndLine
				}
			}
			if lang == skelPy {
				if fields := extractDataclassFields(lines, sym, hdrEnd); len(fields) > 0 {
					orderedMembers = append(orderedMembers, fields...)
					sort.SliceStable(orderedMembers, func(i, j int) bool {
						return orderedMembers[i].line < orderedMembers[j].line
					})
				}
			}
			memberChunks := make([]string, len(orderedMembers))
			for idx, m := range orderedMembers {
				memberChunks[idx] = m.text
			}
			var chunkLines []string
			chunkLines = append(chunkLines, docLines...)
			chunkLines = append(chunkLines, hdrLines...)
			if len(memberChunks) == 0 && sym.EndLine > hdrEnd {
				if lang == skelPy {
					chunkLines = append(chunkLines, fmt.Sprintf("%s    ... # L%d-L%d", ind, sym.StartLine, sym.EndLine))
				} else {
					chunkLines = append(chunkLines, fmt.Sprintf("%s  // ... (L%d-L%d)", ind, sym.StartLine, sym.EndLine), ind+"}")
				}
			} else {
				chunkLines = append(chunkLines, memberChunks...)
				if hasClosing {
					chunkLines = append(chunkLines, ind+"}")
				}
			}
			blocks = append(blocks, skeletonBlock{text: strings.Join(chunkLines, "\n")})
		default:
			var body []string
			if lang == skelPy {
				body, _ = collapsePythonCallable(lines, sym.StartLine, sym.EndLine, false)
			} else {
				body, _ = collapseBraceCallable(lines, sym.StartLine, sym.EndLine, false)
			}
			blocks = append(blocks, skeletonBlock{text: strings.Join(append(docLines, body...), "\n")})
		}
		if sym.EndLine > prevEnd {
			prevEnd = sym.EndLine
		}
	}
	return blocks
}

func packSkeletonBlocks(header string, blocks []skeletonBlock, limit int) string {
	fullParts := make([]string, len(blocks))
	for i, b := range blocks {
		fullParts[i] = b.text
	}
	full := header + "\n" + strings.Join(fullParts, "\n\n")
	if utf8cap.EscapedLen(full) <= limit {
		return full
	}

	var b strings.Builder
	b.WriteString(header)
	used := utf8cap.EscapedLen(header)
	picked := 0

	pickFooter := func(omitted, avail int) string {
		if omitted <= 0 {
			return ""
		}
		cands := []string{
			fmt.Sprintf("\n... (+%d more skeleton items omitted; use read_file)", omitted),
			fmt.Sprintf("\n... (+%d more items omitted)", omitted),
			fmt.Sprintf("\n... (+%d omitted)", omitted),
		}
		for _, cand := range cands {
			if utf8cap.EscapedLen(cand) <= avail {
				return cand
			}
		}
		return ""
	}

	outerFooter := ""
	for i, blk := range blocks {
		sep := "\n\n"
		if picked == 0 {
			sep = "\n"
		}
		cost := utf8cap.EscapedLen(sep) + utf8cap.EscapedLen(blk.text)
		rem := len(blocks) - (i + 1)
		if rem == 0 {
			if used+cost <= limit {
				b.WriteString(sep)
				b.WriteString(blk.text)
				picked++
				outerFooter = ""
				break
			}
		} else {
			candFtr := pickFooter(rem, limit-(used+cost))
			if candFtr != "" {
				b.WriteString(sep)
				b.WriteString(blk.text)
				used += cost
				picked++
				outerFooter = candFtr
				continue
			}
		}
		// Partial line-prefix fallback on the first overflowing block if nothing picked yet
		if picked == 0 {
			avail := limit - used - utf8cap.EscapedLen(sep)
			ftr := pickFooter(rem, avail)
			if rem == 0 {
				ftr = ""
			}
			lineBudget := avail - utf8cap.EscapedLen(ftr) - utf8cap.EscapedLen("\n... (truncated)")
			if lineBudget > 24 {
				var kept []string
				kUsed := 0
				for _, ln := range strings.Split(blk.text, "\n") {
					lCost := utf8cap.EscapedLen(ln) + 1
					if kUsed+lCost > lineBudget {
						break
					}
					kept = append(kept, ln)
					kUsed += lCost
				}
				if len(kept) > 0 {
					b.WriteString(sep)
					b.WriteString(strings.Join(kept, "\n"))
					b.WriteString("\n... (truncated)")
					b.WriteString(ftr)
					return b.String()
				}
			}
		}
		if outerFooter == "" {
			outerFooter = pickFooter(len(blocks)-picked, limit-used)
		}
		break
	}
	b.WriteString(outerFooter)
	res := b.String()
	if utf8cap.EscapedLen(res) > limit {
		return utf8cap.TruncateEscaped(res, utf8cap.Budget(limit))
	}
	return res
}
