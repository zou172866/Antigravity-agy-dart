package outline

import (
	"agy-dart/internal/lazyre"
	"agy-dart/internal/utf8cap"
	"cmp"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

var (
	shellHeredocRE  = lazyre.New(`^<<(-?)\s*(?:'([^']+)'|"([^"]+)"|\\?([A-Za-z_][\w-]*))`)
	shellSameFnRE   = lazyre.New(`^[ \t]*(?:function\s+([A-Za-z_][\w.:-]*)(?:\s*\(\s*\))?|([A-Za-z_][\w.:-]*)\s*\(\s*\))\s*([{(])`)
	shellHeaderFnRE = lazyre.New(`^[ \t]*(?:function\s+([A-Za-z_][\w.:-]*)(?:\s*\(\s*\))?|([A-Za-z_][\w.:-]*)\s*\(\s*\))\s*$`)
	shellSigParenRE = lazyre.New(`\(\s*\)`)
	shellReserved   = map[string]bool{
		"if": true, "for": true, "while": true, "until": true,
		"case": true, "select": true, "function": true, "time": true, "coproc": true,
	}
)

func scanShellLine(line string, st *shellScanState) (code string, oB, cB, oP, cP int, wasInQuoteOrHD bool) {
	if len(st.heredocs) > 0 {
		cur := st.heredocs[0]
		cand := strings.TrimRight(line, " \t\r")
		if cur.indented {
			cand = strings.TrimSpace(line)
		}
		if cand == cur.delim {
			st.heredocs = st.heredocs[1:]
		}
		return "", 0, 0, 0, 0, true
	}
	wasIn := st.inSingle || st.inDouble
	arithDepth := 0
	var b strings.Builder
	for i := 0; i < len(line); {
		ch := line[i]
		var nxt byte
		if i+1 < len(line) {
			nxt = line[i+1]
		}
		if st.inSingle {
			if ch == '\'' {
				st.inSingle = false
			}
			i++
			continue
		}
		if st.inDouble {
			if ch == '\\' {
				i += 2
				continue
			}
			if ch == '"' {
				st.inDouble = false
			}
			i++
			continue
		}
		if ch == '\\' {
			i += 2
			continue
		}
		if ch == '#' && (i == 0 || strings.ContainsRune(" \t;&|()", rune(line[i-1]))) {
			break
		}
		if ch == '\'' {
			st.inSingle = true
			b.WriteString("''")
			i++
			continue
		}
		if ch == '"' {
			st.inDouble = true
			b.WriteString(`""`)
			i++
			continue
		}
		if ch == '(' && nxt == '(' {
			arithDepth++
			oP += 2
			b.WriteString("((")
			i += 2
			continue
		}
		if ch == ')' && nxt == ')' && arithDepth > 0 {
			arithDepth--
			cP += 2
			b.WriteString("))")
			i += 2
			continue
		}
		if arithDepth == 0 && ch == '<' && nxt == '<' {
			if i+2 < len(line) && line[i+2] == '<' {
				for i < len(line) && line[i] == '<' {
					b.WriteByte('<')
					i++
				}
				continue
			}
			end := min(len(line), i+128)
			if hm := shellHeredocRE.FindStringSubmatch(line[i:end]); hm != nil {
				delim := cmp.Or(hm[2], hm[3], hm[4])
				if delim != "" {
					st.heredocs = append(st.heredocs, struct {
						delim    string
						indented bool
					}{delim: delim, indented: hm[1] == "-"})
					b.WriteString("<<")
					i += len(hm[0])
					continue
				}
			}
		}
		b.WriteByte(ch)
		switch ch {
		case '{':
			oB++
		case '}':
			cB++
		case '(':
			oP++
		case ')':
			cP++
		}
		i++
	}
	return b.String(), oB, cB, oP, cP, wasIn
}

func findShellFunctionEnd(lines []string, startIdx int, bodyKind byte, openLineIdx int) int {
	var st shellScanState
	depth := 0
	seenOpen := false
	maxScan := min(len(lines), startIdx+2000)
	for i := startIdx; i < maxScan; i++ {
		code, oB, cB, oP, cP, _ := scanShellLine(lines[i], &st)
		if i < openLineIdx {
			continue
		}
		if bodyKind == '{' {
			if oB > 0 {
				seenOpen = true
			}
			depth += oB - cB
		} else {
			if i == startIdx && openLineIdx == startIdx && shellSigParenRE.MatchString(code) {
				oP = max(0, oP-1)
				cP = max(0, cP-1)
			}
			if oP > 0 {
				seenOpen = true
			}
			depth += oP - cP
		}
		if seenOpen && depth <= 0 && len(st.heredocs) == 0 {
			return i + 1
		}
	}
	if seenOpen {
		return maxScan
	}
	return startIdx + 1
}

func extractShell(lines []string) []Symbol {
	var syms []Symbol
	var st shellScanState
	for i, line := range lines {
		code, _, _, _, _, wasIn := scanShellLine(line, &st)
		if wasIn || strings.TrimSpace(code) == "" {
			continue
		}
		if m := shellSameFnRE.FindStringSubmatch(code); m != nil {
			fnName := cmp.Or(m[1], m[2])
			if fnName != "" && !shellReserved[fnName] {
				syms = append(syms, Symbol{
					Kind:      "function",
					Name:      fnName,
					StartLine: i + 1,
					EndLine:   findShellFunctionEnd(lines, i, m[3][0], i),
				})
				continue
			}
		}
		if m := shellHeaderFnRE.FindStringSubmatch(code); m != nil {
			fnName := cmp.Or(m[1], m[2])
			if fnName != "" && !shellReserved[fnName] {
				for k := i + 1; k < len(lines) && k < i+5; k++ {
					nt := strings.TrimSpace(lines[k])
					if nt == "" || strings.HasPrefix(nt, "#") {
						continue
					}
					if strings.HasPrefix(nt, "{") || strings.HasPrefix(nt, "(") {
						syms = append(syms, Symbol{
							Kind:      "function",
							Name:      fnName,
							StartLine: i + 1,
							EndLine:   findShellFunctionEnd(lines, i, nt[0], k),
						})
					}
					break
				}
			}
		}
	}
	return syms
}

var (
	objcContainerRE = lazyre.New(`^@(interface|implementation|protocol)\s+([A-Za-z_]\w*)\b[^;{]*(?:\{|$)`)
	objcMethodRE    = lazyre.New(`^\s*[-+]\s*\([^)]+\)\s*([A-Za-z_]\w*)`)
	objcSelectorRE  = lazyre.New(`([A-Za-z_]\w*)\s*:\s*\(`)
)

// Keep C and C++ definitions outside Objective-C containers.
func extractObjC(lines []string) []Symbol {
	var syms []Symbol
	prev := 0
	appendC := func(to int) {
		for _, s := range extractCLike(lines[prev:to]) {
			syms = append(syms, shiftSymbolLines(s, prev))
		}
	}
	var obj Symbol
	block := false
	for i, line := range lines {
		was := block
		scanCBraces(line, &block)
		t := strings.TrimSpace(line)
		if was || !strings.HasPrefix(t, "@") {
			continue
		}
		if m := objcContainerRE.FindStringSubmatch(t); m != nil {
			obj = Symbol{Name: m[2], Kind: m[1], StartLine: i + 1}
		}
		if obj.Name != "" && strings.HasPrefix(t, "@end") {
			appendC(obj.StartLine - 1)
			obj.EndLine = i + 1
			obj.Children = objcMethods(lines[:i], obj.StartLine)
			syms = append(syms, obj)
			obj = Symbol{}
			prev = i + 1
		}
	}
	if len(syms) != 0 {
		appendC(len(lines))
	}
	return syms
}

func objcMethods(lines []string, start int) []Symbol {
	var out []Symbol
	block := false
	end := start
	for i := start; i < len(lines); i++ {
		was := block
		scanCBraces(lines[i], &block)
		t := strings.TrimSpace(lines[i])
		if i < end || was || t == "" || t[0] != '+' && t[0] != '-' {
			continue
		}
		hdr, last := cHeader(lines, i)
		k := strings.IndexAny(hdr, ";{")
		if k < 0 {
			continue
		}
		m := objcMethodRE.FindStringSubmatch(hdr[:k])
		if m == nil {
			continue
		}
		var name strings.Builder
		for _, p := range objcSelectorRE.FindAllStringSubmatch(hdr[:k], -1) {
			name.WriteString(p[1])
			name.WriteByte(':')
		}
		if name.Len() == 0 {
			name.WriteString(m[1])
		}
		end = last + 1
		if hdr[k] == '{' {
			end = findBraceEnd(lines, last)
		}
		out = append(out, Symbol{Kind: "method", Name: name.String(), StartLine: i + 1, EndLine: end})
	}
	return out
}

var (
	cssAtRuleRE      = lazyre.New(`(?i)^@(layer|media|keyframes|supports|container|font-face|theme|mixin)\b([^{;]*)`)
	cssTokenBlockRE  = lazyre.New(`^(:root\b|html(?:\[[^\]]+\]|\.[A-Za-z_-][\w-]*)?(?:\s|[,{])|\[data-theme[^\]]*\]|body\b)[^{;]*\{`)
	cssSectionCmtRE  = lazyre.New(`^/\*\s*[=\-*#]*\s*([^*/=][^*/]{1,70}?)\s*[=\-*#]*\s*\*/$`)
	cssSectionTextRE = lazyre.New(`[A-Za-z0-9\x{4e00}-\x{9fff}]`)
	cssRuleLeadRE    = lazyre.New(`^[.#\[a-zA-Z*:]`)
)

func scanCSSBraces(line string, inBlockComment *bool) (openB, closeB int) {
	var q byte
	for j := 0; j < len(line); j++ {
		ch := line[j]
		var nxt byte
		if j+1 < len(line) {
			nxt = line[j+1]
		}
		if *inBlockComment {
			if ch == '*' && nxt == '/' {
				*inBlockComment = false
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
		if ch == '/' && nxt == '*' {
			*inBlockComment = true
			j++
			continue
		}
		if ch == '\'' || ch == '"' {
			q = ch
			continue
		}
		if ch == '{' {
			openB++
		} else if ch == '}' {
			closeB++
		}
	}
	return openB, closeB
}

func extractCSS(lines []string, compactOnly bool) []Symbol {
	var syms []Symbol
	inComment := false
	depth := 0
	for i, line := range lines {
		t := strings.TrimSpace(line)
		wasIn := inComment
		if !wasIn && depth == 0 && t != "" {
			if cm := cssSectionCmtRE.FindStringSubmatch(t); cm != nil && cssSectionTextRE.MatchString(cm[1]) {
				syms = append(syms, Symbol{Kind: "section", Name: utf8cap.Truncate(strings.TrimSpace(cm[1]), 64), StartLine: i + 1, EndLine: i + 1})
			} else if am := cssAtRuleRE.FindStringSubmatch(t); am != nil {
				endLine := i + 1
				if strings.Contains(t, "{") {
					endLine = findBraceEnd(lines, i)
				}
				rest := utf8cap.Truncate(collapseSpaces(strings.TrimSpace(am[2])), 56)
				kind := "@" + strings.ToLower(am[1])
				if rest == "" {
					rest = kind
				}
				syms = append(syms, Symbol{Kind: kind, Name: rest, StartLine: i + 1, EndLine: endLine})
			} else if tm := cssTokenBlockRE.FindStringSubmatch(t); tm != nil {
				endLine := findBraceEnd(lines, i)
				hdr := t
				if idx := strings.IndexByte(t, '{'); idx >= 0 {
					hdr = utf8cap.Truncate(collapseSpaces(strings.TrimSpace(t[:idx])), 60)
				}
				if hdr == "" {
					hdr = tm[1]
				}
				syms = append(syms, Symbol{Kind: "tokens", Name: hdr, StartLine: i + 1, EndLine: endLine})
			}
		}
		oB, cB := scanCSSBraces(line, &inComment)
		depth = max(0, depth+oB-cB)
	}

	if !compactOnly && len(syms) < 10 {
		seen := make(map[int]bool, len(syms))
		for _, s := range syms {
			seen[s.StartLine] = true
		}
		fbComment := false
		d := 0
		lastAdded := -999
		for i, line := range lines {
			if len(syms) >= 40 {
				break
			}
			t := strings.TrimSpace(line)
			wasIn := fbComment
			if !wasIn && d == 0 && !seen[i+1] && i-lastAdded >= 10 && cssRuleLeadRE.MatchString(t) && strings.Contains(t, "{") && !strings.HasPrefix(t, "@") {
				if idx := strings.IndexByte(t, '{'); idx > 0 {
					sel := utf8cap.Truncate(collapseSpaces(strings.TrimSpace(t[:idx])), 60)
					if sel != "" {
						syms = append(syms, Symbol{Kind: "rule", Name: sel, StartLine: i + 1, EndLine: findBraceEnd(lines, i)})
						lastAdded = i
					}
				}
			}
			oB, cB := scanCSSBraces(line, &fbComment)
			d = max(0, d+oB-cB)
		}
		sort.Slice(syms, func(i, j int) bool { return syms[i].StartLine < syms[j].StartLine })
	}
	return syms
}

var (
	htmlVoidTags = map[string]bool{
		"area": true, "base": true, "br": true, "col": true, "embed": true,
		"hr": true, "img": true, "input": true, "link": true, "meta": true,
		"param": true, "source": true, "track": true, "wbr": true,
	}
	htmlRawSkipTags = map[string]bool{
		"textarea": true, "title": true, "xmp": true, "noembed": true, "noframes": true,
	}
	htmlSemanticTags = map[string]bool{
		"head": true, "body": true, "header": true, "nav": true, "main": true,
		"aside": true, "section": true, "article": true, "footer": true,
		"form": true, "dialog": true, "template": true,
	}
	htmlContainerTags = map[string]bool{
		"div": true, "ul": true, "ol": true, "table": true, "fieldset": true, "details": true,
	}
	componentLandmarkRE = lazyre.New(`^(?:[A-Z][A-Za-z0-9]*\.)?(?:[A-Z][A-Za-z0-9]*)?(?:Modal|Drawer|Dialog|Panel|Tabs?|View|Page|Form)$`)
	htmlSkipDirectiveRE = lazyre.New(`(?i)^(?:eslint|prettier|istanbul|c8|v8|@ts-)`)
	htmlLandmarkTextRE  = lazyre.New(`[A-Za-z0-9\x{4e00}-\x{9fff}]`)
	astroFenceRE        = lazyre.New(`^---\s*$`)
)

func extractHTML(lines []string) []Symbol {
	return extractTemplateSymbols(lines, "html")
}

func extractSFC(lines []string, mode string) []Symbol {
	syms := extractTemplateSymbols(lines, mode)
	if len(syms) > 0 {
		return syms
	}
	return extractJS(lines)
}

func extractAstro(rawLines []string) []Symbol {
	if len(rawLines) == 0 {
		return nil
	}
	lines := append([]string(nil), rawLines...)
	lines[0] = strings.TrimPrefix(lines[0], "\uFEFF")
	firstNonEmpty := -1
	for i, l := range lines {
		if strings.TrimSpace(l) != "" {
			firstNonEmpty = i
			break
		}
	}
	if firstNonEmpty >= 0 && astroFenceRE.MatchString(lines[firstNonEmpty]) {
		inCmt := false
		inBt := false
		closeFence := -1
		for k := firstNonEmpty + 1; k < len(lines); k++ {
			wasC := inCmt
			wasB := inBt
			scanJSFrontmatterLine(lines[k], &inCmt, &inBt)
			if !wasC && !wasB && astroFenceRE.MatchString(lines[k]) {
				closeFence = k
				break
			}
		}
		if closeFence > firstNonEmpty {
			fmSym := Symbol{
				Kind:      "frontmatter",
				Name:      "---",
				StartLine: firstNonEmpty + 1,
				EndLine:   closeFence + 1,
			}
			fmInner := lines[firstNonEmpty+1 : closeFence]
			dedented := dedentBlockLines(fmInner, false)
			for _, cs := range extractJS(dedented) {
				fmSym.Children = append(fmSym.Children, shiftSymbolLines(cs, firstNonEmpty+1))
			}
			syms := []Symbol{fmSym}
			bodyLines := make([]string, len(lines))
			copy(bodyLines, lines)
			for k := 0; k <= closeFence; k++ {
				bodyLines[k] = ""
			}
			syms = append(syms, extractTemplateSymbols(bodyLines, "astro")...)
			return syms
		}
	}
	return extractTemplateSymbols(lines, "astro")
}

func scanJSFrontmatterLine(line string, inBlockComment, inBacktick *bool) {
	var q byte
	for i := 0; i < len(line); i++ {
		ch := line[i]
		var nxt byte
		if i+1 < len(line) {
			nxt = line[i+1]
		}
		if *inBlockComment {
			if ch == '*' && nxt == '/' {
				*inBlockComment = false
				i++
			}
			continue
		}
		if *inBacktick {
			if ch == '\\' {
				i++
				continue
			}
			if ch == '`' {
				*inBacktick = false
			}
			continue
		}
		if q != 0 {
			if ch == '\\' {
				i++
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
			*inBlockComment = true
			i++
			continue
		}
		if ch == '`' {
			*inBacktick = true
		} else if ch == '\'' || ch == '"' {
			q = ch
		}
	}
}

func shiftSymbolLines(s Symbol, offset int) Symbol {
	s.StartLine += offset
	s.EndLine += offset
	if s.EndLine < s.StartLine {
		s.EndLine = s.StartLine
	}
	for i := range s.Children {
		s.Children[i] = shiftSymbolLines(s.Children[i], offset)
	}
	return s
}

func dedentBlockLines(lines []string, skipFirst bool) []string {
	startIdx := 0
	if skipFirst {
		startIdx = 1
	}
	minCols := -1
	firstIndent := -1
	for i := startIdx; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "" {
			continue
		}
		cols := leadingWSCols(lines[i])
		if firstIndent == -1 {
			firstIndent = cols
		}
		if cols > 0 && (minCols == -1 || cols < minCols) {
			minCols = cols
		}
	}
	if firstIndent <= 0 || minCols <= 0 {
		return lines
	}
	out := make([]string, len(lines))
	for i, l := range lines {
		if i < startIdx || strings.TrimSpace(l) == "" {
			out[i] = l
			continue
		}
		out[i] = stripLeadingWSCols(l, minCols)
	}
	return out
}

func leadingWSCols(line string) int {
	cols := 0
	for i := 0; i < len(line); i++ {
		if line[i] == ' ' {
			cols++
		} else if line[i] == '\t' {
			cols += 4
		} else {
			break
		}
	}
	return cols
}

func stripLeadingWSCols(line string, strip int) string {
	cols := 0
	idx := 0
	for idx < len(line) && cols < strip {
		if line[idx] == ' ' {
			cols++
			idx++
		} else if line[idx] == '\t' {
			cols += 4
			idx++
		} else {
			break
		}
	}
	if cols > strip {
		return strings.Repeat(" ", cols-strip) + line[idx:]
	}
	return line[idx:]
}

func extractCommentLandmark(inner string) string {
	isDecor := func(b byte) bool {
		return strings.ContainsRune("=-*#:~ \t\r\n", rune(b))
	}
	s, e := 0, len(inner)
	for s < e && isDecor(inner[s]) {
		s++
	}
	for e > s && isDecor(inner[e-1]) {
		e--
	}
	cleaned := inner[s:e]
	if len(cleaned) < 2 || len(cleaned) > 60 {
		return ""
	}
	if strings.ContainsAny(cleaned, "<>") || htmlSkipDirectiveRE.MatchString(cleaned) {
		return ""
	}
	if !htmlLandmarkTextRE.MatchString(cleaned) {
		return ""
	}
	return cleaned
}

func parseHTMLAttrs(attrText string) (attrs map[string]string, vueSlot string) {
	attrs = make(map[string]string)
	i, n := 0, len(attrText)
	for i < n {
		for i < n && (attrText[i] == ' ' || attrText[i] == '\t' || attrText[i] == '\r' || attrText[i] == '\n' || attrText[i] == '/') {
			i++
		}
		if i >= n {
			break
		}
		nameStart := i
		for i < n && !strings.ContainsRune(" \t\r\n=/>\"'`", rune(attrText[i])) {
			i++
		}
		rawName := attrText[nameStart:i]
		if rawName == "" {
			i++
			continue
		}
		lowerName := strings.ToLower(rawName)
		if vueSlot == "" {
			if strings.HasPrefix(rawName, "#") && len(rawName) > 1 {
				vueSlot = rawName[1:]
			} else if strings.HasPrefix(lowerName, "v-slot:") && len(rawName) > 7 {
				vueSlot = rawName[7:]
			}
		}
		for i < n && (attrText[i] == ' ' || attrText[i] == '\t' || attrText[i] == '\r' || attrText[i] == '\n') {
			i++
		}
		val := ""
		if i < n && attrText[i] == '=' {
			i++
			for i < n && (attrText[i] == ' ' || attrText[i] == '\t' || attrText[i] == '\r' || attrText[i] == '\n') {
				i++
			}
			if i < n {
				ch := attrText[i]
				if ch == '"' || ch == '\'' {
					i++
					vs := i
					for i < n && attrText[i] != ch {
						i++
					}
					val = attrText[vs:i]
					if i < n {
						i++
					}
				} else if ch == '{' {
					eb := findMatchingBrace(attrText, i, 2000)
					if eb >= 0 {
						val = attrText[i : eb+1]
						i = eb + 1
					} else {
						vs := i
						for i < n && !strings.ContainsRune(" \t\r\n/>", rune(attrText[i])) {
							i++
						}
						val = attrText[vs:i]
					}
				} else {
					vs := i
					for i < n && !strings.ContainsRune(" \t\r\n/>", rune(attrText[i])) {
						i++
					}
					val = attrText[vs:i]
				}
			}
		}
		if _, exists := attrs[lowerName]; !exists {
			attrs[lowerName] = val
		}
	}
	return attrs, vueSlot
}

func findMatchingBrace(text string, start, maxLookahead int) int {
	lim := min(len(text), start+maxLookahead)
	depth := 0
	var q byte
	esc := false
	for i := start; i < lim; i++ {
		ch := text[i]
		if esc {
			esc = false
			continue
		}
		if q != 0 {
			if ch == '\\' {
				esc = true
			} else if ch == q {
				q = 0
			}
			continue
		}
		if ch == '"' || ch == '\'' || ch == '`' {
			q = ch
		} else if ch == '{' {
			depth++
		} else if ch == '}' {
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

func findClosingMustache(text string, start, maxLookahead int) int {
	lim := min(len(text), start+maxLookahead)
	var q byte
	esc := false
	for i := start + 2; i+1 < lim; i++ {
		ch := text[i]
		if esc {
			esc = false
			continue
		}
		if q != 0 {
			if ch == '\\' {
				esc = true
			} else if ch == q {
				q = 0
			}
			continue
		}
		if ch == '"' || ch == '\'' || ch == '`' {
			q = ch
		} else if ch == '}' && text[i+1] == '}' {
			return i
		}
	}
	return -1
}

func formatHTMLTagLabel(displayTag, lowerTag, rawAttrs string, attrs map[string]string, vueSlot string) string {
	normAttr := func(v string, maxB int) string {
		c := strings.TrimSpace(collapseSpaces(v))
		if c == "" {
			return ""
		}
		return utf8cap.Truncate(c, maxB)
	}
	if lowerTag == "script" || lowerTag == "style" {
		if c := normAttr(rawAttrs, 40); c != "" {
			return "<" + lowerTag + " " + c + ">"
		}
		return "<" + lowerTag + ">"
	}
	if idVal := normAttr(attrs["id"], 36); idVal != "" {
		return "<" + displayTag + " #" + idVal + ">"
	}
	if testID := normAttr(attrs["data-testid"], 36); testID != "" {
		return fmt.Sprintf(`<%s data-testid="%s">`, displayTag, testID)
	}
	if role := normAttr(attrs["role"], 36); role != "" {
		return fmt.Sprintf(`<%s role="%s">`, displayTag, role)
	}
	if lowerTag == "template" {
		if sv := normAttr(vueSlot, 36); sv != "" {
			return "<template #" + sv + ">"
		}
	}
	return "<" + displayTag + ">"
}

func isJSScriptType(t string, hasType bool) bool {
	if !hasType {
		return true
	}
	mime := strings.TrimSpace(strings.SplitN(strings.ToLower(t), ";", 2)[0])
	switch mime {
	case "", "module", "text/javascript", "application/javascript", "text/ecmascript", "application/ecmascript", "text/typescript", "ts", "tsx", "jsx":
		return true
	}
	return false
}

func findRawBlockCloseTag(text string, contentStart int, lowerTag string, allowLineCmt bool) (idx, closeEnd int, ok bool) {
	n := len(text)
	pos := contentStart
	inBlockCmt := false
	var q byte
	inTpl := false
	var tplBraces []int

	for pos < n {
		ch := text[pos]
		var nxt byte
		if pos+1 < n {
			nxt = text[pos+1]
		}
		if ch == '\n' {
			q = 0
			pos++
			continue
		}
		if inBlockCmt {
			if ch == '*' && nxt == '/' {
				inBlockCmt = false
				pos += 2
			} else {
				pos++
			}
			continue
		}
		if q != 0 {
			if ch == '\\' {
				pos += 2
				continue
			}
			if ch == q {
				q = 0
			}
			pos++
			continue
		}
		if inTpl {
			if ch == '\\' {
				pos += 2
				continue
			}
			if ch == '`' {
				inTpl = false
				pos++
				continue
			}
			if ch == '$' && nxt == '{' {
				inTpl = false
				tplBraces = append(tplBraces, 0)
				pos += 2
				continue
			}
			pos++
			continue
		}
		if ch == '<' && nxt == '/' && len(tplBraces) == 0 {
			tagEnd := pos + 2 + len(lowerTag)
			if tagEnd < n && strings.EqualFold(text[pos+2:tagEnd], lowerTag) {
				k := tagEnd
				for k < n && (text[k] == ' ' || text[k] == '\t' || text[k] == '\r' || text[k] == '\n') {
					k++
				}
				if k < n && text[k] == '>' {
					return pos, k + 1, true
				}
			}
		}
		if ch == '/' && nxt == '*' {
			inBlockCmt = true
			pos += 2
			continue
		}
		if allowLineCmt && ch == '/' && nxt == '/' && (lowerTag == "script" || pos == contentStart || strings.ContainsRune(" \t\n\r;{}", rune(text[pos-1]))) {
			nl := strings.IndexByte(text[pos+2:], '\n')
			if nl < 0 {
				return 0, 0, false
			}
			pos = pos + 2 + nl + 1
			continue
		}
		if ch == '"' || ch == '\'' {
			q = ch
			pos++
			continue
		}
		if lowerTag == "script" && ch == '`' {
			inTpl = true
			pos++
			continue
		}
		if len(tplBraces) > 0 {
			top := len(tplBraces) - 1
			if ch == '{' {
				tplBraces[top]++
			} else if ch == '}' {
				if tplBraces[top] == 0 {
					tplBraces = tplBraces[:top]
					inTpl = true
				} else {
					tplBraces[top]--
				}
			}
		}
		pos++
	}
	return 0, 0, false
}

func isHTMLTagNameChar(b byte) bool {
	return (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9') || b == ':' || b == '.' || b == '_' || b == '-'
}

func isASCIIAlphaByte(b byte) bool {
	return (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z')
}

func extractTemplateSymbols(rawLines []string, mode string) []Symbol {
	if len(rawLines) == 0 {
		return nil
	}
	lines := append([]string(nil), rawLines...)
	lines[0] = strings.TrimPrefix(lines[0], "\uFEFF")
	text := strings.Join(lines, "\n")
	lineStarts := computeLineStartsTemplate(lines)

	offsetToLineIdx := func(pos int) int {
		idx := sort.Search(len(lineStarts), func(i int) bool { return lineStarts[i] > pos })
		if idx == 0 {
			return 0
		}
		return idx - 1
	}

	type openFrame struct {
		lowerTag  string
		startLine int
		emitted   bool
		symPtr    *Symbol
	}

	var roots []Symbol
	var stack []openFrame
	tagCounts := make(map[string]int)

	// Append helper that attaches to the nearest emitted ancestor on stack,
	// tracking index paths to keep pointers valid across slice growth.
	type symPath struct {
		rootIdx  int
		childIdx []int
	}
	var emittedPaths []symPath
	resolvePtr := func(sp symPath) *Symbol {
		p := &roots[sp.rootIdx]
		for _, ci := range sp.childIdx {
			p = &p.Children[ci]
		}
		return p
	}
	addSymbol := func(s Symbol) symPath {
		if len(emittedPaths) == 0 {
			roots = append(roots, s)
			return symPath{rootIdx: len(roots) - 1}
		}
		parentPath := emittedPaths[len(emittedPaths)-1]
		parent := resolvePtr(parentPath)
		parent.Children = append(parent.Children, s)
		cp := append([]int(nil), parentPath.childIdx...)
		cp = append(cp, len(parent.Children)-1)
		return symPath{rootIdx: parentPath.rootIdx, childIdx: cp}
	}

	type framePath struct {
		lowerTag  string
		startLine int
		emitted   bool
		path      symPath
		hasPath   bool
	}
	var fStack []framePath
	_ = stack

	pushF := func(f framePath) {
		fStack = append(fStack, f)
		tagCounts[f.lowerTag]++
		if f.emitted && f.hasPath {
			emittedPaths = append(emittedPaths, f.path)
		}
	}
	popF := func() framePath {
		f := fStack[len(fStack)-1]
		fStack = fStack[:len(fStack)-1]
		if tagCounts[f.lowerTag] <= 1 {
			delete(tagCounts, f.lowerTag)
		} else {
			tagCounts[f.lowerTag]--
		}
		if f.emitted && f.hasPath && len(emittedPaths) > 0 {
			emittedPaths = emittedPaths[:len(emittedPaths)-1]
		}
		return f
	}

	noCloseSingle, noCloseDouble := false, false
	noCloseScript, noCloseStyle := false, false
	noCloseBrace, noCloseMustache := false, false
	noCloseRawSkip := make(map[string]bool)

	i := 0
	n := len(text)
	for i < n {
		relLT := strings.IndexByte(text[i:], '<')
		if relLT < 0 {
			break
		}
		lt := i + relLT

		if mode == "svelte" && !noCloseBrace {
			if relBr := strings.IndexByte(text[i:lt], '{'); relBr >= 0 {
				bp := i + relBr
				if endBr := findMatchingBrace(text, bp, 2000); endBr >= 0 {
					i = endBr + 1
					continue
				}
				if strings.IndexByte(text[bp:], '}') < 0 {
					noCloseBrace = true
				} else {
					i = bp + 1
					continue
				}
			}
		} else if mode == "vue" && !noCloseMustache {
			if relM := strings.Index(text[i:lt], "{{"); relM >= 0 {
				mp := i + relM
				if endM := findClosingMustache(text, mp, 2000); endM >= 0 {
					i = endM + 2
					continue
				}
				if !strings.Contains(text[mp+2:], "}}") {
					noCloseMustache = true
				} else {
					i = mp + 2
					continue
				}
			}
		}

		i = lt
		if strings.HasPrefix(text[i:], "<!--") {
			if strings.HasPrefix(text[i:], "<!-->") {
				i += 5
				continue
			}
			if strings.HasPrefix(text[i:], "<!--->") {
				i += 6
				continue
			}
			startLI := offsetToLineIdx(i)
			stdRel := strings.Index(text[i+4:], "-->")
			bangRel := strings.Index(text[i+4:], "--!>")
			closePos := -1
			closeLen := 3
			if stdRel >= 0 && (bangRel < 0 || stdRel <= bangRel) {
				closePos = i + 4 + stdRel
			} else if bangRel >= 0 {
				closePos = i + 4 + bangRel
				closeLen = 4
			}
			if closePos < 0 {
				break
			}
			endLI := offsetToLineIdx(closePos + closeLen - 1)
			if startLI == endLI && closeLen == 3 {
				ltTrim := strings.TrimSpace(lines[startLI])
				if strings.HasPrefix(ltTrim, "<!--") && strings.HasSuffix(ltTrim, "-->") && strings.Index(ltTrim[4:], "-->") == len(ltTrim)-7 {
					if lm := extractCommentLandmark(text[i+4 : closePos]); lm != "" {
						ln := startLI + 1
						addSymbol(Symbol{Kind: "section", Name: lm, StartLine: ln, EndLine: ln})
					}
				}
			}
			i = closePos + closeLen
			continue
		}
		if strings.HasPrefix(text[i:], "<![CDATA[") {
			if relEnd := strings.Index(text[i+9:], "]]>"); relEnd >= 0 {
				i = i + 9 + relEnd + 3
			} else {
				i = n
			}
			continue
		}
		if i+1 >= n {
			break
		}
		nextCh := text[i+1]
		if nextCh == '?' {
			if relEnd := strings.Index(text[i+2:], "?>"); relEnd >= 0 {
				i = i + 2 + relEnd + 2
			} else if relGt := strings.IndexByte(text[i+2:], '>'); relGt >= 0 {
				i = i + 2 + relGt + 1
			} else {
				i = n
			}
			continue
		}
		if nextCh == '!' {
			var q byte
			j := i + 2
			for j < n {
				c := text[j]
				if q != 0 {
					if c == q || c == '\n' {
						q = 0
					}
				} else if c == '"' || c == '\'' {
					q = c
				} else if c == '>' {
					j++
					break
				}
				j++
			}
			i = j
			continue
		}
		if nextCh == '/' {
			ns := i + 2
			if ns >= n || !isASCIIAlphaByte(text[ns]) {
				i += 2
				continue
			}
			j := ns + 1
			for j < n && isHTMLTagNameChar(text[j]) {
				j++
			}
			closeLower := strings.ToLower(text[ns:j])
			for j < n && text[j] != '>' {
				j++
			}
			if j < n && text[j] == '>' {
				j++
			}
			closeLine := offsetToLineIdx(max(i, j-1)) + 1
			if tagCounts[closeLower] > 0 {
				matchIdx := -1
				for s := len(fStack) - 1; s >= 0; s-- {
					if fStack[s].lowerTag == closeLower {
						matchIdx = s
						break
					}
				}
				if matchIdx >= 0 {
					for s := len(fStack) - 1; s > matchIdx; s-- {
						unc := popF()
						if unc.emitted && unc.hasPath {
							p := resolvePtr(unc.path)
							end := unc.startLine
							if closeLine > unc.startLine {
								end = closeLine - 1
							}
							if end > p.EndLine {
								p.EndLine = end
							}
						}
					}
					matched := popF()
					if matched.emitted && matched.hasPath {
						p := resolvePtr(matched.path)
						if closeLine > p.EndLine {
							p.EndLine = closeLine
						}
					}
				}
			}
			i = j
			continue
		}

		if !isASCIIAlphaByte(nextCh) {
			i++
			continue
		}
		tagStart := i
		nameEnd := i + 1
		for nameEnd < n && isHTMLTagNameChar(text[nameEnd]) {
			nameEnd++
		}
		if nameEnd < n && !strings.ContainsRune(" \t\r\n/>", rune(text[nameEnd])) {
			i = nameEnd
			continue
		}
		rawTag := text[i+1 : nameEnd]
		lowerTag := strings.ToLower(rawTag)

		headerLim := min(n, nameEnd+8192)
		j := nameEnd
		var q byte
		brDepth := 0
		var brQ byte
		brEsc := false
		var lastUnq byte
		foundGt := false
		for j < headerLim {
			c := text[j]
			if brDepth > 0 {
				if brEsc {
					brEsc = false
				} else if brQ != 0 {
					if c == '\\' {
						brEsc = true
					} else if c == brQ {
						brQ = 0
					}
				} else if c == '"' || c == '\'' || c == '`' {
					brQ = c
				} else if c == '{' {
					brDepth++
				} else if c == '}' {
					brDepth--
					if brDepth == 0 {
						lastUnq = '}'
					}
				}
				j++
				continue
			}
			if q != 0 {
				if c == q {
					q = 0
				}
				j++
				continue
			}
			if (c == '"' || c == '\'') && lastUnq == '=' {
				if (c == '"' && !noCloseDouble) || (c == '\'' && !noCloseSingle) {
					q = c
				}
				lastUnq = c
				j++
				continue
			}
			if c == '{' {
				relR := strings.IndexByte(text[j:headerLim], '}')
				if relR < 0 {
					foundGt = false
					break
				}
				brDepth = 1
				brQ = 0
				brEsc = false
				j++
				continue
			}
			if c == '<' || (j+1 < n && ((c == '&' && text[j+1] == '&') || (c == '|' && text[j+1] == '|') || (c == '=' && text[j+1] == '>'))) {
				foundGt = false
				break
			}
			if c == '>' {
				foundGt = true
				break
			}
			if c != ' ' && c != '\t' && c != '\r' && c != '\n' {
				lastUnq = c
			}
			j++
		}
		if !foundGt {
			if j == n {
				if q == '"' {
					noCloseDouble = true
				} else if q == '\'' {
					noCloseSingle = true
				}
			}
			i = tagStart + 1
			continue
		}

		gtPos := j
		selfClosing := lastUnq == '/'
		attrEnd := gtPos
		if selfClosing {
			if sl := strings.LastIndexByte(text[:gtPos], '/'); sl >= nameEnd {
				attrEnd = sl
			}
		}
		rawAttrs := text[nameEnd:attrEnd]
		startLI := offsetToLineIdx(tagStart)
		openEndLI := offsetToLineIdx(gtPos)
		startLine := startLI + 1
		openEndLine := openEndLI + 1

		if htmlRawSkipTags[lowerTag] {
			if selfClosing || noCloseRawSkip[lowerTag] {
				i = gtPos + 1
				continue
			}
			closeTagRe := regexp.MustCompile(`(?i)</` + regexp.QuoteMeta(lowerTag) + `\s*>`)
			if loc := closeTagRe.FindStringIndex(text[gtPos+1:]); loc != nil {
				i = gtPos + 1 + loc[1]
			} else {
				noCloseRawSkip[lowerTag] = true
				i = gtPos + 1
			}
			continue
		}

		if lowerTag == "script" || lowerTag == "style" {
			attrs, vueSlot := parseHTMLAttrs(rawAttrs)
			label := formatHTMLTagLabel(lowerTag, lowerTag, rawAttrs, attrs, vueSlot)
			if selfClosing {
				addSymbol(Symbol{Kind: lowerTag, Name: label, StartLine: startLine, EndLine: openEndLine})
				i = gtPos + 1
				continue
			}
			noCloseLatch := noCloseStyle
			if lowerTag == "script" {
				noCloseLatch = noCloseScript
			}
			var closeStart, closeEndPos int
			var foundClose bool
			if !noCloseLatch {
				styleLang := strings.TrimSpace(strings.ToLower(attrs["lang"]))
				allowLine := lowerTag == "script" || styleLang == "scss" || styleLang == "sass" || styleLang == "less" || styleLang == "stylus" || styleLang == "styl"
				closeStart, closeEndPos, foundClose = findRawBlockCloseTag(text, gtPos+1, lowerTag, allowLine)
				if !foundClose {
					if lowerTag == "script" {
						noCloseScript = true
					} else {
						noCloseStyle = true
					}
				}
			}
			var endLine, nextPos int
			if foundClose {
				endLine = max(startLine, offsetToLineIdx(closeEndPos-1)+1)
				nextPos = closeEndPos
			} else if _, hasSrc := attrs["src"]; lowerTag == "script" && hasSrc {
				closeStart = gtPos + 1
				endLine = openEndLine
				nextPos = gtPos + 1
			} else {
				closeStart = n
				endLine = max(startLine, len(lines))
				nextPos = n
			}
			sp := addSymbol(Symbol{Kind: lowerTag, Name: label, StartLine: startLine, EndLine: endLine})

			_, hasSrc := attrs["src"]
			typeVal, hasType := attrs["type"]
			shouldRecurse := closeStart > gtPos+1 && (lowerTag == "style" || (!hasSrc && isJSScriptType(typeVal, hasType)))
			if shouldRecurse {
				closeLI := offsetToLineIdx(min(closeStart, max(0, n-1)))
				var innerLines []string
				var baseLI int
				hasFirstRest := false
				if openEndLI == closeLI {
					baseLI = openEndLI
					if si := text[gtPos+1 : closeStart]; strings.TrimSpace(si) != "" {
						innerLines = append(innerLines, si)
					}
				} else {
					openLineEnd := n
					if openEndLI+1 < len(lineStarts) {
						openLineEnd = lineStarts[openEndLI+1] - 1
					}
					firstRest := text[gtPos+1 : openLineEnd]
					if strings.TrimSpace(firstRest) != "" {
						baseLI = openEndLI
						innerLines = append(innerLines, strings.TrimLeft(firstRest, " \t"))
						hasFirstRest = true
					} else {
						baseLI = openEndLI + 1
					}
					for li := openEndLI + 1; li < closeLI; li++ {
						innerLines = append(innerLines, lines[li])
					}
					if closeStart < n {
						if lp := text[lineStarts[closeLI]:closeStart]; strings.TrimSpace(lp) != "" {
							innerLines = append(innerLines, lp)
						}
					} else if closeLI >= openEndLI+1 {
						innerLines = append(innerLines, lines[closeLI])
					}
				}
				if len(innerLines) > 0 {
					dedented := dedentBlockLines(innerLines, hasFirstRest)
					var innerSyms []Symbol
					if lowerTag == "script" {
						innerSyms = extractJS(dedented)
					} else {
						innerSyms = extractCSS(dedented, true)
					}
					parent := resolvePtr(sp)
					for _, s := range innerSyms {
						parent.Children = append(parent.Children, shiftSymbolLines(s, baseLI))
					}
				}
			}
			i = nextPos
			continue
		}

		isVoid := htmlVoidTags[lowerTag]
		isComp := componentLandmarkRE.MatchString(rawTag)
		isSem := htmlSemanticTags[lowerTag]
		isCont := htmlContainerTags[lowerTag]
		shouldEmit := false
		var sp symPath
		if isComp || isSem || isCont {
			attrs, vueSlot := parseHTMLAttrs(rawAttrs)
			hasID := strings.TrimSpace(attrs["id"]) != "" || strings.TrimSpace(attrs["data-testid"]) != "" || strings.TrimSpace(attrs["role"]) != ""
			keepTpl := lowerTag != "template" || len(emittedPaths) == 0 || vueSlot != "" || hasID
			if keepTpl && (isComp || isSem || (isCont && hasID)) {
				shouldEmit = true
				displayTag := lowerTag
				if isComp {
					displayTag = rawTag
				}
				kind := "block"
				if lowerTag == "template" {
					kind = "template"
				} else if isComp {
					kind = "component"
				}
				sp = addSymbol(Symbol{
					Kind:      kind,
					Name:      formatHTMLTagLabel(displayTag, lowerTag, rawAttrs, attrs, vueSlot),
					StartLine: startLine,
					EndLine:   openEndLine,
				})
			}
		}
		if !selfClosing && !isVoid {
			pushF(framePath{
				lowerTag:  lowerTag,
				startLine: startLine,
				emitted:   shouldEmit,
				path:      sp,
				hasPath:   shouldEmit,
			})
		}
		i = gtPos + 1
	}

	eofLine := len(lines)
	for len(fStack) > 0 {
		f := popF()
		if f.emitted && f.hasPath {
			p := resolvePtr(f.path)
			if eofLine > p.EndLine {
				p.EndLine = eofLine
			}
		}
	}
	return roots
}

func computeLineStartsTemplate(lines []string) []int {
	starts := make([]int, len(lines))
	acc := 0
	for i, l := range lines {
		starts[i] = acc
		acc += len(l) + 1
	}
	return starts
}

var (
	swiftTypeRE = lazyre.New(`^\s*(?:(?:public|private|internal|fileprivate|open|final|indirect|nonisolated|distributed)\s+)*(class|struct|enum|protocol|actor|extension)\s+([A-Za-z_]\w*)`)
	swiftFuncRE = lazyre.New(`^[ \t]*(?:(?:public|private|internal|fileprivate|open|static|class|final|override|mutating|nonmutating|nonisolated|convenience|required|dynamic|@objc|@MainActor)\s+)*(?:func\s+([A-Za-z_]\w*)|(init|deinit|subscript)\b)`)
)

func extractSwift(lines []string) []Symbol {
	var syms []Symbol
	inBlockCmt := false
	for i := 0; i < len(lines); i++ {
		wasIn := inBlockCmt
		scanCBraces(lines[i], &inBlockCmt)
		if wasIn {
			continue
		}
		t := strings.TrimSpace(lines[i])
		if t == "" || strings.HasPrefix(t, "//") || strings.HasPrefix(t, "/*") || strings.HasPrefix(t, "#") {
			continue
		}
		// Strip leading @attr prefixes on the same line
		code := stripSwiftAttrs(lines[i])
		if m := swiftTypeRE.FindStringSubmatch(code); m != nil {
			end := findBraceEnd(lines, i)
			var children []Symbol
			innerCmt := false
			for j := i + 1; j < end-1 && j < len(lines); j++ {
				wIn := innerCmt
				scanCBraces(lines[j], &innerCmt)
				if wIn {
					continue
				}
				cCode := stripSwiftAttrs(lines[j])
				if fm := swiftFuncRE.FindStringSubmatch(cCode); fm != nil {
					name := cmp.Or(fm[1], fm[2])
					fEnd := findBraceEnd(lines, j)
					if !hasBraceSoon(lines, j) {
						fEnd = j + 1
					}
					children = append(children, Symbol{
						Name:      name,
						Kind:      "method",
						Signature: compactSig(name, lines, j+1, fEnd),
						StartLine: j + 1,
						EndLine:   fEnd,
					})
					if fEnd > j+1 {
						j = fEnd - 1
					}
				} else if tm := swiftTypeRE.FindStringSubmatch(cCode); tm != nil {
					tEnd := findBraceEnd(lines, j)
					children = append(children, Symbol{
						Name:      tm[2],
						Kind:      tm[1],
						StartLine: j + 1,
						EndLine:   tEnd,
					})
					if tEnd > j+1 {
						j = tEnd - 1
					}
				}
			}
			syms = append(syms, Symbol{
				Name:      m[2],
				Kind:      m[1],
				StartLine: i + 1,
				EndLine:   end,
				Children:  children,
			})
			i = end - 1
			continue
		}
		if m := swiftFuncRE.FindStringSubmatch(code); m != nil {
			name := cmp.Or(m[1], m[2])
			end := findBraceEnd(lines, i)
			if !hasBraceSoon(lines, i) {
				end = i + 1
			}
			syms = append(syms, Symbol{
				Name:      name,
				Kind:      "function",
				Signature: compactSig(name, lines, i+1, end),
				StartLine: i + 1,
				EndLine:   end,
			})
			if end > i+1 {
				i = end - 1
			}
		}
	}
	return syms
}

func stripSwiftAttrs(line string) string {
	s := strings.TrimLeft(line, " \t")
	for strings.HasPrefix(s, "@") {
		k := 1
		for k < len(s) && (utf8.RuneCountInString(s[k:k+1]) > 0) && (isPyIdentPart(s[k]) || s[k] == '.') {
			k++
		}
		for k < len(s) && (s[k] == ' ' || s[k] == '\t') {
			k++
		}
		if k < len(s) && s[k] == '(' {
			d := 1
			k++
			for k < len(s) && d > 0 {
				if s[k] == '(' {
					d++
				} else if s[k] == ')' {
					d--
				}
				k++
			}
		}
		s = strings.TrimLeft(s[k:], " \t")
	}
	return s
}

func hasBraceSoon(lines []string, startIdx int) bool {
	lim := min(len(lines), startIdx+8)
	for i := startIdx; i < lim; i++ {
		if strings.Contains(lines[i], "{") {
			return true
		}
	}
	return false
}

var luaTokenRE = lazyre.New(`(?:--)?\[=*\[|--|['"]|\b(?:if|do|end|function(?:\s+([A-Za-z_][\w.:]*))?|([A-Za-z_][\w.]*)\s*=\s*function)\b`)

func extractLua(lines []string) []Symbol {
	var syms []Symbol
	var blocks []int
	var closing string
	for i, line := range lines {
		for len(line) > 0 {
			if closing != "" {
				before, rest, found := strings.Cut(line, closing)
				if !found {
					break
				}
				// Only short quotes can be escaped by an odd run of backslashes.
				if len(closing) > 1 || (len(before)-len(strings.TrimRight(before, "\\")))%2 == 0 {
					closing = ""
				}
				line = rest
				continue
			}
			m := luaTokenRE.FindStringSubmatchIndex(line)
			if m == nil || line[m[0]:m[1]] == "--" {
				break
			}
			token := line[m[0]:m[1]]
			switch {
			case token == "'" || token == "\"":
				closing = token
			case strings.HasSuffix(token, "["):
				open := strings.TrimPrefix(token, "--")
				closing = "]" + open[1:len(open)-1] + "]"
			case token == "end":
				if n := len(blocks); n > 0 {
					if id := blocks[n-1]; id >= 0 {
						syms[id].EndLine = i + 1
					}
					blocks = blocks[:n-1]
				}
			default:
				// if, do (including for/while) and anonymous functions also consume an end.
				id := -1
				if start := max(m[2], m[4]); start >= 0 {
					name := line[start:max(m[3], m[5])]
					id = len(syms)
					syms = append(syms, Symbol{Name: name, Kind: "function", StartLine: i + 1, EndLine: len(lines)})
				}
				blocks = append(blocks, id)
			}
			line = line[m[1]:]
		}
	}
	return syms
}
