package outline

import (
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"

	"agy-dart/internal/utf8cap"
)

type Symbol struct {
	Name      string
	Kind      string
	Signature string
	StartLine int
	EndLine   int
	Children  []Symbol
}

// FlatSymbol pairs a Symbol with its 1-based nesting depth for enclosing lookups.
type FlatSymbol struct {
	Symbol
	Depth int
}

// Flatten flattens a hierarchical symbol slice while preserving nesting depth.
func Flatten(syms []Symbol) []FlatSymbol {
	var out []FlatSymbol
	var walk func(list []Symbol, depth int)
	walk = func(list []Symbol, depth int) {
		for _, s := range list {
			out = append(out, FlatSymbol{Symbol: s, Depth: depth})
			if len(s.Children) > 0 {
				walk(s.Children, depth+1)
			}
		}
	}
	walk(syms, 1)
	return out
}

func Symbols(relPath string, src []byte, maxDepth int) []Symbol {
	if len(src) == 0 {
		return nil
	}
	lines := splitLines(string(src))
	if len(lines) == 0 {
		return nil
	}
	ext := strings.ToLower(path.Ext(relPath))
	var syms []Symbol
	switch ext {
	case ".go":
		syms = extractGo(lines)
	case ".js", ".mjs", ".cjs", ".jsx", ".ts", ".mts", ".cts", ".tsx":
		syms = extractJS(lines)
	case ".py", ".pyi":
		syms = extractPython(lines)
	case ".rs":
		syms = extractRust(lines)
	case ".java", ".kt", ".kts":
		syms = extractJavaKotlin(lines)
	case ".c", ".h", ".cpp", ".cc", ".cxx", ".hpp", ".hh", ".cs":
		syms = extractCLike(lines)
	case ".dart":
		syms = extractDart(lines)
	case ".md", ".mdx":
		syms = extractMarkdown(lines)
	case ".json", ".jsonc":
		syms = extractJSON(lines)
	case ".yaml", ".yml":
		syms = extractYAML(lines)
	case ".patch", ".diff":
		syms = extractDiff(lines)
	default:
		return nil
	}
	if maxDepth > 0 {
		syms = pruneDepth(syms, 1, maxDepth)
	}
	return syms
}

func pruneDepth(syms []Symbol, cur, maxDepth int) []Symbol {
	if len(syms) == 0 {
		return nil
	}
	out := make([]Symbol, len(syms))
	for i, s := range syms {
		if cur >= maxDepth {
			s.Children = nil
		} else if len(s.Children) > 0 {
			s.Children = pruneDepth(s.Children, cur+1, maxDepth)
		}
		out[i] = s
	}
	return out
}

func splitLines(s string) []string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	lines := strings.Split(s, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

func Render(relPath string, lineCount int, syms []Symbol, budget utf8cap.Budget) string {
	return RenderWithEncoding(relPath, "", lineCount, syms, budget)
}

func RenderWithEncoding(relPath, encoding string, lineCount int, syms []Symbol, budget utf8cap.Budget) string {
	limit := int(budget)
	if limit <= 0 {
		return ""
	}
	encSuffix := ""
	if tag := utf8cap.FormatReadOnlyEncodingTag(encoding); tag != "" {
		encSuffix = " " + tag
	}
	header := fmt.Sprintf("%s (%d lines)%s:", relPath, lineCount, encSuffix)
	if len(syms) == 0 {
		header = fmt.Sprintf("%s (%d lines)%s: (no symbols)", relPath, lineCount, encSuffix)
	}
	if utf8cap.EscapedLen(header) > limit {
		return utf8cap.TruncateEscaped(header, budget)
	}

	var b strings.Builder
	b.WriteString(header)
	used := utf8cap.EscapedLen(header)

	var appendSym func(s Symbol, depth int) bool
	appendSym = func(s Symbol, depth int) bool {
		indent := strings.Repeat("  ", depth)
		label := s.Name
		if s.Signature != "" {
			label = s.Signature
		}
		var line string
		if s.EndLine > s.StartLine {
			line = fmt.Sprintf("\n%sL%d-%d %s %s", indent, s.StartLine, s.EndLine, s.Kind, label)
		} else {
			line = fmt.Sprintf("\n%sL%d %s %s", indent, s.StartLine, s.Kind, label)
		}
		cost := utf8cap.EscapedLen(line)
		if used+cost > limit {
			return false
		}
		b.WriteString(line)
		used += cost
		for _, child := range s.Children {
			if !appendSym(child, depth+1) {
				return false
			}
		}
		return true
	}

	truncated := false
	for _, s := range syms {
		if !appendSym(s, 1) {
			truncated = true
			break
		}
	}
	if truncated {
		notice := "\n  ... (truncated)"
		if used+utf8cap.EscapedLen(notice) <= limit {
			b.WriteString(notice)
		}
	}
	return b.String()
}

func findBraceEnd(lines []string, startIdx int) int {
	depth := 0
	seenOpen := false
	inBlockComment := false
	maxScan := startIdx + 2000
	if maxScan > len(lines) {
		maxScan = len(lines)
	}
	for i := startIdx; i < maxScan; i++ {
		line := lines[i]
		inSingle := false
		inDouble := false
		inBacktick := false
		escape := false
		for j := 0; j < len(line); j++ {
			ch := line[j]
			var next byte
			if j+1 < len(line) {
				next = line[j+1]
			}
			if inBlockComment {
				if ch == '*' && next == '/' {
					inBlockComment = false
					j++
				}
				continue
			}
			if escape {
				escape = false
				continue
			}
			if inSingle {
				if ch == '\\' {
					escape = true
				} else if ch == '\'' {
					inSingle = false
				}
				continue
			}
			if inDouble {
				if ch == '\\' {
					escape = true
				} else if ch == '"' {
					inDouble = false
				}
				continue
			}
			if inBacktick {
				if ch == '`' {
					inBacktick = false
				}
				continue
			}
			if ch == '/' && next == '/' {
				break
			}
			if ch == '/' && next == '*' {
				inBlockComment = true
				j++
				continue
			}
			switch ch {
			case '\'':
				inSingle = true
			case '"':
				inDouble = true
			case '`':
				inBacktick = true
			case '{':
				depth++
				seenOpen = true
			case '}':
				depth--
				if seenOpen && depth <= 0 {
					return i + 1
				}
			}
		}
		if !seenOpen && i > startIdx+16 {
			return startIdx + 1
		}
	}
	if seenOpen {
		return maxScan
	}
	return startIdx + 1
}

func compactSig(name string, lines []string, startLine, endLine int) string {
	maxEnd := startLine + 6
	if endLine < maxEnd {
		maxEnd = endLine
	}
	var hdr strings.Builder
	for i := startLine - 1; i < maxEnd && i < len(lines); i++ {
		if i > startLine-1 {
			hdr.WriteByte(' ')
		}
		hdr.WriteString(strings.TrimSpace(lines[i]))
	}
	s := hdr.String()
	idx := strings.Index(s, name)
	if idx < 0 {
		return ""
	}
	rest := s[idx+len(name):]
	pStart := strings.IndexByte(rest, '(')
	if pStart < 0 {
		return ""
	}
	depth := 0
	pEnd := -1
	for i := pStart; i < len(rest); i++ {
		if rest[i] == '(' {
			depth++
		} else if rest[i] == ')' {
			depth--
			if depth == 0 {
				pEnd = i
				break
			}
		}
	}
	if pEnd < 0 {
		return ""
	}
	params := collapseSpaces(rest[pStart : pEnd+1])
	after := strings.TrimSpace(rest[pEnd+1:])
	ret := ""
	if strings.HasPrefix(after, "->") {
		ret = extractRetType(strings.TrimSpace(after[2:]))
		if ret != "" {
			ret = " -> " + ret
		}
	} else if strings.HasPrefix(after, ":") {
		ret = extractRetType(strings.TrimSpace(after[1:]))
		if ret != "" {
			ret = ": " + ret
		}
	} else if len(after) > 0 && after[0] != '{' && after[0] != '=' && after[0] != ';' {
		ret = extractRetType(after)
		if ret != "" {
			ret = " " + ret
		}
	}
	sig := name + params + ret
	if len(sig) > 96 {
		return sig[:93] + "..."
	}
	return sig
}

func extractRetType(s string) string {
	var b strings.Builder
	parens, angles := 0, 0
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if parens == 0 && angles == 0 && (ch == '{' || ch == ';' || ch == '=') {
			break
		}
		if ch == '(' {
			parens++
		} else if ch == ')' && parens > 0 {
			parens--
		} else if ch == '<' {
			angles++
		} else if ch == '>' && angles > 0 {
			angles--
		}
		b.WriteByte(ch)
	}
	return collapseSpaces(strings.TrimSpace(b.String()))
}

func collapseSpaces(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

var (
	goFuncRE   = regexp.MustCompile(`^func\s+(?:\([^)]+\)\s*)?([A-Za-z_]\w*)\s*(?:\[[^\]]*\])?\s*\(`)
	goTypeRE   = regexp.MustCompile(`^type\s+([A-Za-z_]\w*)\s+(struct|interface)\b`)
	goTypeAlRE = regexp.MustCompile(`^type\s+([A-Za-z_]\w*)\b`)
)

func extractGo(lines []string) []Symbol {
	var syms []Symbol
	for i := 0; i < len(lines); i++ {
		trimmed := strings.TrimSpace(lines[i])
		if trimmed == "" || strings.HasPrefix(trimmed, "//") {
			continue
		}
		if m := goFuncRE.FindStringSubmatch(lines[i]); m != nil {
			end := findBraceEnd(lines, i)
			kind := "function"
			if strings.HasPrefix(lines[i], "func (") {
				kind = "method"
			}
			syms = append(syms, Symbol{
				Name:      m[1],
				Kind:      kind,
				Signature: compactSig(m[1], lines, i+1, end),
				StartLine: i + 1,
				EndLine:   end,
			})
			i = end - 1
			continue
		}
		if m := goTypeRE.FindStringSubmatch(lines[i]); m != nil {
			end := findBraceEnd(lines, i)
			syms = append(syms, Symbol{
				Name:      m[1],
				Kind:      m[2],
				StartLine: i + 1,
				EndLine:   end,
			})
			i = end - 1
			continue
		}
		if m := goTypeAlRE.FindStringSubmatch(lines[i]); m != nil {
			syms = append(syms, Symbol{
				Name:      m[1],
				Kind:      "type",
				StartLine: i + 1,
				EndLine:   i + 1,
			})
		}
	}
	return syms
}

var (
	jsClassRE  = regexp.MustCompile(`^(?:export\s+(?:default\s+)?)?(?:declare\s+)?(?:abstract\s+)?class\s+([A-Za-z_$][\w$]*)`)
	jsIfaceRE  = regexp.MustCompile(`^(?:export\s+)?(?:declare\s+)?interface\s+([A-Za-z_$][\w$]*)`)
	jsTypeRE   = regexp.MustCompile(`^(?:export\s+)?(?:declare\s+)?type\s+([A-Za-z_$][\w$]*)\s*(?:<[^>]*>)?\s*=`)
	jsEnumRE   = regexp.MustCompile(`^(?:export\s+)?(?:declare\s+)?(?:const\s+)?enum\s+([A-Za-z_$][\w$]*)`)
	jsFuncRE   = regexp.MustCompile(`^(?:export\s+(?:default\s+)?)?(?:declare\s+)?(?:async\s+)?function\*?\s+([A-Za-z_$][\w$]*)`)
	jsVarFnRE  = regexp.MustCompile(`^(?:export\s+)?(?:const|let|var)\s+([A-Za-z_$][\w$]*)\s*(?::[^=]+)?=\s*(?:async\s+)?(?:function\b|\([^)]*\)\s*(?::[^=]+)?=>|[A-Za-z_$][\w$]*\s*=>)`)
	jsMethodRE = regexp.MustCompile(`^[ \t]{1,4}(?:(?:public|private|protected|static|readonly|override|abstract|async|get|set)\s+)*([A-Za-z_$][\w$]*)\s*(?:<[^>]*>)?\s*\(`)
)

var jsControlKW = map[string]bool{
	"if": true, "for": true, "while": true, "switch": true, "catch": true,
	"else": true, "try": true, "return": true, "new": true, "throw": true,
}

func extractJS(lines []string) []Symbol {
	var syms []Symbol
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		if m := jsClassRE.FindStringSubmatch(line); m != nil {
			end := findBraceEnd(lines, i)
			var children []Symbol
			for j := i + 1; j < end-1 && j < len(lines); j++ {
				if mm := jsMethodRE.FindStringSubmatch(lines[j]); mm != nil && !jsControlKW[mm[1]] {
					mEnd := findBraceEnd(lines, j)
					children = append(children, Symbol{
						Name:      mm[1],
						Kind:      "method",
						Signature: compactSig(mm[1], lines, j+1, mEnd),
						StartLine: j + 1,
						EndLine:   mEnd,
					})
					j = mEnd - 1
				}
			}
			syms = append(syms, Symbol{
				Name:      m[1],
				Kind:      "class",
				StartLine: i + 1,
				EndLine:   end,
				Children:  children,
			})
			i = end - 1
			continue
		}
		if m := jsIfaceRE.FindStringSubmatch(line); m != nil {
			end := findBraceEnd(lines, i)
			syms = append(syms, Symbol{Name: m[1], Kind: "interface", StartLine: i + 1, EndLine: end})
			i = end - 1
			continue
		}
		if m := jsEnumRE.FindStringSubmatch(line); m != nil {
			end := findBraceEnd(lines, i)
			syms = append(syms, Symbol{Name: m[1], Kind: "enum", StartLine: i + 1, EndLine: end})
			i = end - 1
			continue
		}
		if m := jsTypeRE.FindStringSubmatch(line); m != nil {
			end := findBraceEnd(lines, i)
			syms = append(syms, Symbol{Name: m[1], Kind: "type", StartLine: i + 1, EndLine: end})
			i = end - 1
			continue
		}
		if m := jsFuncRE.FindStringSubmatch(line); m != nil {
			end := findBraceEnd(lines, i)
			syms = append(syms, Symbol{
				Name:      m[1],
				Kind:      "function",
				Signature: compactSig(m[1], lines, i+1, end),
				StartLine: i + 1,
				EndLine:   end,
			})
			i = end - 1
			continue
		}
		if m := jsVarFnRE.FindStringSubmatch(line); m != nil {
			end := findBraceEnd(lines, i)
			syms = append(syms, Symbol{
				Name:      m[1],
				Kind:      "function",
				Signature: compactSig(m[1], lines, i+1, end),
				StartLine: i + 1,
				EndLine:   end,
			})
			i = end - 1
			continue
		}
	}
	return syms
}

var (
	pyClassRE = regexp.MustCompile(`^([ \t]*)class\s+([A-Za-z_]\w*)`)
	pyDefRE   = regexp.MustCompile(`^([ \t]*)(?:async\s+)?def\s+([A-Za-z_]\w*)\s*\(`)
)

func indentWidth(ws string) int {
	n := 0
	for i := 0; i < len(ws); i++ {
		if ws[i] == '\t' {
			n += 4
		} else {
			n++
		}
	}
	return n
}

func findIndentEnd(lines []string, startIdx, baseIndent int) int {
	end := startIdx + 1
	for i := startIdx + 1; i < len(lines); i++ {
		trimmed := strings.TrimSpace(lines[i])
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		lead := len(lines[i]) - len(strings.TrimLeft(lines[i], " \t"))
		if indentWidth(lines[i][:lead]) <= baseIndent {
			break
		}
		end = i + 1
	}
	return end
}

func extractPython(lines []string) []Symbol {
	var syms []Symbol
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		if m := pyClassRE.FindStringSubmatch(line); m != nil {
			ind := indentWidth(m[1])
			end := findIndentEnd(lines, i, ind)
			var children []Symbol
			for j := i + 1; j < end; j++ {
				if dm := pyDefRE.FindStringSubmatch(lines[j]); dm != nil && indentWidth(dm[1]) > ind {
					dEnd := findIndentEnd(lines, j, indentWidth(dm[1]))
					children = append(children, Symbol{
						Name:      dm[2],
						Kind:      "method",
						Signature: compactSig(dm[2], lines, j+1, dEnd),
						StartLine: j + 1,
						EndLine:   dEnd,
					})
					j = dEnd - 1
				}
			}
			syms = append(syms, Symbol{
				Name:      m[2],
				Kind:      "class",
				StartLine: i + 1,
				EndLine:   end,
				Children:  children,
			})
			i = end - 1
			continue
		}
		if m := pyDefRE.FindStringSubmatch(line); m != nil && indentWidth(m[1]) == 0 {
			end := findIndentEnd(lines, i, 0)
			syms = append(syms, Symbol{
				Name:      m[2],
				Kind:      "function",
				Signature: compactSig(m[2], lines, i+1, end),
				StartLine: i + 1,
				EndLine:   end,
			})
			i = end - 1
		}
	}
	return syms
}

var (
	rsStructRE = regexp.MustCompile(`^(?:pub(?:\([^)]*\))?\s+)?struct\s+([A-Za-z_]\w*)`)
	rsEnumRE   = regexp.MustCompile(`^(?:pub(?:\([^)]*\))?\s+)?enum\s+([A-Za-z_]\w*)`)
	rsTraitRE  = regexp.MustCompile(`^(?:pub(?:\([^)]*\))?\s+)?(?:unsafe\s+)?trait\s+([A-Za-z_]\w*)`)
	rsImplRE   = regexp.MustCompile(`^(?:unsafe\s+)?impl(?:<[^>]*>)?\s+(?:[A-Za-z_]\w*(?:::\w+)*(?:<[^>]*>)?\s+for\s+)?([A-Za-z_]\w*)`)
	rsFnRE     = regexp.MustCompile(`^[ \t]*(?:pub(?:\([^)]*\))?\s+)?(?:async\s+)?(?:unsafe\s+)?(?:const\s+)?fn\s+([A-Za-z_]\w*)\s*(?:<[^>]*>)?\s*\(`)
	rsModRE    = regexp.MustCompile(`^(?:pub(?:\([^)]*\))?\s+)?mod\s+([A-Za-z_]\w*)\s*\{`)
)

func extractRust(lines []string) []Symbol {
	var syms []Symbol
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		for _, spec := range []struct {
			re   *regexp.Regexp
			kind string
		}{
			{rsStructRE, "struct"},
			{rsEnumRE, "enum"},
			{rsTraitRE, "trait"},
			{rsModRE, "module"},
		} {
			if m := spec.re.FindStringSubmatch(line); m != nil {
				end := findBraceEnd(lines, i)
				syms = append(syms, Symbol{Name: m[1], Kind: spec.kind, StartLine: i + 1, EndLine: end})
				i = end - 1
				goto nextLine
			}
		}
		if m := rsImplRE.FindStringSubmatch(line); m != nil {
			end := findBraceEnd(lines, i)
			var children []Symbol
			for j := i + 1; j < end-1; j++ {
				if fm := rsFnRE.FindStringSubmatch(lines[j]); fm != nil {
					fEnd := findBraceEnd(lines, j)
					children = append(children, Symbol{
						Name:      fm[1],
						Kind:      "method",
						Signature: compactSig(fm[1], lines, j+1, fEnd),
						StartLine: j + 1,
						EndLine:   fEnd,
					})
					j = fEnd - 1
				}
			}
			syms = append(syms, Symbol{Name: m[1], Kind: "impl", StartLine: i + 1, EndLine: end, Children: children})
			i = end - 1
			continue
		}
		if m := rsFnRE.FindStringSubmatch(line); m != nil && !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "\t") {
			end := findBraceEnd(lines, i)
			syms = append(syms, Symbol{
				Name:      m[1],
				Kind:      "function",
				Signature: compactSig(m[1], lines, i+1, end),
				StartLine: i + 1,
				EndLine:   end,
			})
			i = end - 1
		}
	nextLine:
	}
	return syms
}

var (
	jkTypeRE = regexp.MustCompile(`^(?:(?:public|private|protected|internal|open|abstract|final|sealed|data|static)\s+)*(class|interface|enum|object|record)\s+([A-Za-z_]\w*)`)
	jkFunRE  = regexp.MustCompile(`^[ \t]*(?:(?:public|private|protected|internal|open|override|suspend|static|final|synchronized)\s+)*(?:fun\s+([A-Za-z_]\w*)|(?:[A-Za-z_][\w<>\[\], ?]*\s+)([A-Za-z_]\w*))\s*\(`)
)

func extractJavaKotlin(lines []string) []Symbol {
	var syms []Symbol
	for i := 0; i < len(lines); i++ {
		if m := jkTypeRE.FindStringSubmatch(lines[i]); m != nil {
			end := findBraceEnd(lines, i)
			var children []Symbol
			for j := i + 1; j < end-1; j++ {
				if fm := jkFunRE.FindStringSubmatch(lines[j]); fm != nil {
					name := fm[1]
					if name == "" {
						name = fm[2]
					}
					if name == "" || jsControlKW[name] {
						continue
					}
					fEnd := findBraceEnd(lines, j)
					children = append(children, Symbol{
						Name:      name,
						Kind:      "method",
						Signature: compactSig(name, lines, j+1, fEnd),
						StartLine: j + 1,
						EndLine:   fEnd,
					})
					j = fEnd - 1
				}
			}
			syms = append(syms, Symbol{Name: m[2], Kind: m[1], StartLine: i + 1, EndLine: end, Children: children})
			i = end - 1
			continue
		}
		if m := jkFunRE.FindStringSubmatch(lines[i]); m != nil && m[1] != "" {
			end := findBraceEnd(lines, i)
			syms = append(syms, Symbol{
				Name:      m[1],
				Kind:      "function",
				Signature: compactSig(m[1], lines, i+1, end),
				StartLine: i + 1,
				EndLine:   end,
			})
			i = end - 1
		}
	}
	return syms
}

var (
	cTypeRE = regexp.MustCompile(`^(?:(?:public|private|protected|internal|abstract|sealed|static|partial)\s+)*(class|struct|interface|enum|namespace)\s+([A-Za-z_]\w*)`)
	cFuncRE = regexp.MustCompile(`^(?:[A-Za-z_][\w:*&<>, \t]*?\s+)?([A-Za-z_]\w*(?:::[A-Za-z_]\w*)?)\s*\([^;]*\)\s*(?:const\s*)?(?:\{|$)`)
)

func extractCLike(lines []string) []Symbol {
	var syms []Symbol
	for i := 0; i < len(lines); i++ {
		trimmed := strings.TrimSpace(lines[i])
		if trimmed == "" || strings.HasPrefix(trimmed, "//") || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if m := cTypeRE.FindStringSubmatch(lines[i]); m != nil {
			end := findBraceEnd(lines, i)
			syms = append(syms, Symbol{Name: m[2], Kind: m[1], StartLine: i + 1, EndLine: end})
			i = end - 1
			continue
		}
		if m := cFuncRE.FindStringSubmatch(lines[i]); m != nil && !jsControlKW[m[1]] {
			end := findBraceEnd(lines, i)
			syms = append(syms, Symbol{
				Name:      m[1],
				Kind:      "function",
				Signature: compactSig(m[1], lines, i+1, end),
				StartLine: i + 1,
				EndLine:   end,
			})
			i = end - 1
		}
	}
	return syms
}

var (
	dartTypeRE = regexp.MustCompile(`^(?:abstract\s+|base\s+|sealed\s+|final\s+|interface\s+)*(class|mixin|enum|extension)\s+([A-Za-z_]\w*)`)
	dartFuncRE = regexp.MustCompile(`^[ \t]*(?:static\s+|Future<[^>]+>\s+|Stream<[^>]+>\s+|void\s+|bool\s+|int\s+|double\s+|String\s+|[A-Za-z_]\w*(?:<[^>]+>)?\??\s+)?([A-Za-z_]\w*)\s*\([^;]*\)\s*(?:async\s*)?(?:\{|=>)`)
)

func extractDart(lines []string) []Symbol {
	var syms []Symbol
	for i := 0; i < len(lines); i++ {
		if m := dartTypeRE.FindStringSubmatch(lines[i]); m != nil {
			end := findBraceEnd(lines, i)
			var children []Symbol
			for j := i + 1; j < end-1; j++ {
				if fm := dartFuncRE.FindStringSubmatch(lines[j]); fm != nil && !jsControlKW[fm[1]] {
					fEnd := findBraceEnd(lines, j)
					children = append(children, Symbol{
						Name:      fm[1],
						Kind:      "method",
						Signature: compactSig(fm[1], lines, j+1, fEnd),
						StartLine: j + 1,
						EndLine:   fEnd,
					})
					j = fEnd - 1
				}
			}
			syms = append(syms, Symbol{Name: m[2], Kind: m[1], StartLine: i + 1, EndLine: end, Children: children})
			i = end - 1
			continue
		}
		if m := dartFuncRE.FindStringSubmatch(lines[i]); m != nil && !jsControlKW[m[1]] {
			end := findBraceEnd(lines, i)
			syms = append(syms, Symbol{
				Name:      m[1],
				Kind:      "function",
				Signature: compactSig(m[1], lines, i+1, end),
				StartLine: i + 1,
				EndLine:   end,
			})
			i = end - 1
		}
	}
	return syms
}

var mdHeadingRE = regexp.MustCompile(`^(#{1,6})\s+(.+?)\s*#*$`)

func extractMarkdown(lines []string) []Symbol {
	type node struct {
		level int
		sym   Symbol
	}
	var roots []Symbol
	var stack []node
	inFence := false
	fenceChar := byte(0)

	flushToLevel := func(level int, endLine int) {
		for len(stack) > 0 && stack[len(stack)-1].level >= level {
			top := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			top.sym.EndLine = endLine
			if len(stack) == 0 {
				roots = append(roots, top.sym)
			} else {
				stack[len(stack)-1].sym.Children = append(stack[len(stack)-1].sym.Children, top.sym)
			}
		}
	}

	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			ch := trimmed[0]
			if !inFence {
				inFence = true
				fenceChar = ch
			} else if ch == fenceChar {
				inFence = false
			}
			continue
		}
		if inFence {
			continue
		}
		if m := mdHeadingRE.FindStringSubmatch(line); m != nil {
			lvl := len(m[1])
			flushToLevel(lvl, i)
			stack = append(stack, node{
				level: lvl,
				sym: Symbol{
					Name:      strings.TrimSpace(m[2]),
					Kind:      fmt.Sprintf("h%d", lvl),
					StartLine: i + 1,
					EndLine:   len(lines),
				},
			})
		}
	}
	flushToLevel(0, len(lines))
	return roots
}

var jsonKeyRE = regexp.MustCompile(`^([ \t]*)"([^"\\]*(?:\\.[^"\\]*)*)"\s*:`)

func extractJSON(lines []string) []Symbol {
	var syms []Symbol
	depth := 0
	for i, line := range lines {
		if depth == 1 {
			if m := jsonKeyRE.FindStringSubmatch(line); m != nil {
				syms = append(syms, Symbol{
					Name:      m[2],
					Kind:      "key",
					StartLine: i + 1,
					EndLine:   i + 1,
				})
			}
		}
		inStr := false
		esc := false
		for j := 0; j < len(line); j++ {
			c := line[j]
			if esc {
				esc = false
				continue
			}
			if inStr {
				if c == '\\' {
					esc = true
				} else if c == '"' {
					inStr = false
				}
				continue
			}
			switch c {
			case '"':
				inStr = true
			case '{':
				depth++
			case '}':
				if depth > 0 {
					depth--
				}
			}
		}
	}
	return syms
}

var yamlKeyRE = regexp.MustCompile(`^([ ]*)([A-Za-z0-9_.-]+)\s*:`)

func extractYAML(lines []string) []Symbol {
	var syms []Symbol
	for i := 0; i < len(lines); i++ {
		trimmed := strings.TrimSpace(lines[i])
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "---") {
			continue
		}
		if m := yamlKeyRE.FindStringSubmatch(lines[i]); m != nil && len(m[1]) == 0 {
			end := findIndentEnd(lines, i, 0)
			var children []Symbol
			for j := i + 1; j < end; j++ {
				if cm := yamlKeyRE.FindStringSubmatch(lines[j]); cm != nil && len(cm[1]) > 0 && len(cm[1]) <= 2 {
					children = append(children, Symbol{
						Name:      cm[2],
						Kind:      "key",
						StartLine: j + 1,
						EndLine:   j + 1,
					})
				}
			}
			syms = append(syms, Symbol{
				Name:      m[2],
				Kind:      "key",
				StartLine: i + 1,
				EndLine:   end,
				Children:  children,
			})
			i = end - 1
		}
	}
	return syms
}

var (
	diffGitRE  = regexp.MustCompile(`^diff --git a/(.+?) b/(.+)$`)
	diffPlusRE = regexp.MustCompile(`^\+\+\+ (?:b/)?(.+)$`)
	diffHunkRE = regexp.MustCompile(`^@@ -\d+(?:,\d+)? \+(\d+)(?:,\d+)? @@(.*)$`)
)

func extractDiff(lines []string) []Symbol {
	var files []Symbol
	curIdx := -1
	flushFile := func(endLine int) {
		if curIdx >= 0 {
			files[curIdx].EndLine = endLine
		}
	}
	for i, line := range lines {
		if m := diffGitRE.FindStringSubmatch(line); m != nil {
			flushFile(i)
			files = append(files, Symbol{
				Name:      m[2],
				Kind:      "file",
				StartLine: i + 1,
				EndLine:   len(lines),
			})
			curIdx = len(files) - 1
			continue
		}
		if curIdx < 0 {
			if m := diffPlusRE.FindStringSubmatch(line); m != nil && m[1] != "/dev/null" {
				files = append(files, Symbol{
					Name:      m[1],
					Kind:      "file",
					StartLine: i + 1,
					EndLine:   len(lines),
				})
				curIdx = len(files) - 1
				continue
			}
		}
		if m := diffHunkRE.FindStringSubmatch(line); m != nil && curIdx >= 0 {
			newStart, _ := strconv.Atoi(m[1])
			ctx := strings.TrimSpace(m[2])
			name := fmt.Sprintf("@@ +%d", newStart)
			if ctx != "" {
				name += " " + ctx
			}
			hEnd := i + 1
			for j := i + 1; j < len(lines); j++ {
				if strings.HasPrefix(lines[j], "diff --git ") || strings.HasPrefix(lines[j], "@@ ") {
					break
				}
				hEnd = j + 1
			}
			files[curIdx].Children = append(files[curIdx].Children, Symbol{
				Name:      name,
				Kind:      "hunk",
				StartLine: i + 1,
				EndLine:   hEnd,
			})
		}
	}
	flushFile(len(lines))
	return files
}
