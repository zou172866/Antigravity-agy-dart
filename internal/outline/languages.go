package outline

import (
	"agy-dart/internal/lazyre"
	"agy-dart/internal/utf8cap"
	"strings"
)

var nonRouteReceiverSegments = map[string]bool{
	"mock": true, "mocker": true, "responses": true, "respx": true, "httpretty": true,
}

var routeVerbMap = map[string]bool{
	"route": true, "api_route": true, "get": true, "post": true,
	"put": true, "delete": true, "patch": true, "options": true, "head": true,
}

type pyDecorator struct {
	name    string
	hasArgs bool
	args    string
}

func isPyIdentStart(ch byte) bool {
	return (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || ch == '_'
}

func isPyIdentPart(ch byte) bool {
	return isPyIdentStart(ch) || (ch >= '0' && ch <= '9')
}

func extractPythonStringLiteral(expr string) (string, bool) {
	s := strings.TrimSpace(expr)
	idx := 0
	if len(s) >= 2 && (s[0] == 'r' || s[0] == 'R' || s[0] == 'u' || s[0] == 'U') && (s[1] == '\'' || s[1] == '"') {
		idx = 1
	}
	if idx >= len(s) {
		return "", false
	}
	q := s[idx]
	if q != '\'' && q != '"' {
		return "", false
	}
	triple := string([]byte{q, q, q})
	if strings.HasPrefix(s[idx:], triple) {
		return "", false
	}
	idx++
	var out strings.Builder
	for idx < len(s) {
		ch := s[idx]
		if ch == '\\' && idx+1 < len(s) {
			nxt := s[idx+1]
			if nxt == '\n' || nxt == '\r' {
				return "", false
			}
			out.WriteByte(ch)
			out.WriteByte(nxt)
			idx += 2
			continue
		}
		if ch == q {
			if idx != len(s)-1 {
				return "", false
			}
			val := out.String()
			for i := 0; i < len(val); i++ {
				if val[i] < 0x20 || val[i] == 0x7f {
					return "", false
				}
			}
			return val, true
		}
		if ch == '\n' || ch == '\r' || ch == '\t' {
			return "", false
		}
		out.WriteByte(ch)
		idx++
	}
	return "", false
}

func splitTopLevelPythonArgs(argsText string) []string {
	var parts []string
	depth := 0
	start := 0
	var quote byte
	triple := false
	for k := 0; k < len(argsText); k++ {
		ch := argsText[k]
		if quote != 0 {
			if ch == '\\' && k+1 < len(argsText) {
				k++
				continue
			}
			if triple {
				if k+2 < len(argsText) && argsText[k] == quote && argsText[k+1] == quote && argsText[k+2] == quote {
					quote = 0
					triple = false
					k += 2
				}
			} else if ch == quote {
				quote = 0
			}
			continue
		}
		if ch == '#' {
			for k < len(argsText) && argsText[k] != '\n' {
				k++
			}
			continue
		}
		if ch == '\'' || ch == '"' {
			if k+2 < len(argsText) && argsText[k+1] == ch && argsText[k+2] == ch {
				quote = ch
				triple = true
				k += 2
			} else {
				quote = ch
				triple = false
			}
			continue
		}
		switch ch {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			if depth > 0 {
				depth--
			}
		case ',':
			if depth == 0 {
				seg := strings.TrimSpace(argsText[start:k])
				if seg != "" {
					parts = append(parts, seg)
				}
				start = k + 1
			}
		}
	}
	if tail := strings.TrimSpace(argsText[start:]); tail != "" {
		parts = append(parts, tail)
	}
	return parts
}

func parsePythonDecorators(rawBlock string) []pyDecorator {
	var parsed []pyDecorator
	i := 0
	atLineStart := true
	n := len(rawBlock)

	skipToEOL := func() {
		for i < n && rawBlock[i] != '\n' {
			i++
		}
		if i < n && rawBlock[i] == '\n' {
			i++
		}
		atLineStart = true
	}

	skipExpr := func() {
		depth := 0
		var q byte
		triple := false
		for i < n {
			ch := rawBlock[i]
			if q != 0 {
				if ch == '\\' && i+1 < n {
					i += 2
					continue
				}
				if triple {
					if i+2 < n && rawBlock[i] == q && rawBlock[i+1] == q && rawBlock[i+2] == q {
						q = 0
						triple = false
						i += 3
						continue
					}
				} else if ch == q || ch == '\n' {
					q = 0
				}
				i++
				continue
			}
			if ch == '\n' {
				i++
				if depth == 0 {
					atLineStart = true
					return
				}
				continue
			}
			if ch == '#' {
				for i < n && rawBlock[i] != '\n' {
					i++
				}
				continue
			}
			if ch == '\'' || ch == '"' {
				if i+2 < n && rawBlock[i+1] == ch && rawBlock[i+2] == ch {
					q = ch
					triple = true
					i += 3
				} else {
					q = ch
					triple = false
					i++
				}
				continue
			}
			switch ch {
			case '(', '[', '{':
				depth++
			case ')', ']', '}':
				if depth > 0 {
					depth--
				}
			}
			i++
		}
		atLineStart = true
	}

	for i < n {
		ch := rawBlock[i]
		if ch == '\n' || ch == '\r' {
			i++
			atLineStart = true
			continue
		}
		if ch == ' ' || ch == '\t' {
			i++
			continue
		}
		if ch == '#' {
			skipToEOL()
			continue
		}
		if !atLineStart || ch != '@' {
			atLineStart = false
			skipExpr()
			continue
		}
		i++ // '@'
		for i < n && (rawBlock[i] == ' ' || rawBlock[i] == '\t') {
			i++
		}
		nameStart := i
		for i < n && rawBlock[i] != '\n' && rawBlock[i] != '\r' && rawBlock[i] != '(' && rawBlock[i] != '#' {
			if !isPyIdentPart(rawBlock[i]) && rawBlock[i] != '.' && rawBlock[i] != ' ' && rawBlock[i] != '\t' {
				break
			}
			i++
		}
		compactName := strings.Join(strings.Fields(rawBlock[nameStart:i]), "")
		if !pyDottedIdentRE.MatchString(compactName) {
			skipExpr()
			continue
		}
		for i < n && (rawBlock[i] == ' ' || rawBlock[i] == '\t') {
			i++
		}
		if i >= n || rawBlock[i] != '(' {
			if i >= n || rawBlock[i] == '\n' || rawBlock[i] == '\r' || rawBlock[i] == '#' {
				parsed = append(parsed, pyDecorator{name: compactName})
			}
			skipExpr()
			continue
		}

		i++ // '('
		pDepth := 1
		var argBuf strings.Builder
		segStart := i
		closed := false
		var q byte
		triple := false
		for i < n && pDepth > 0 {
			cur := rawBlock[i]
			if q != 0 {
				if cur == '\\' && i+1 < n {
					i += 2
					continue
				}
				if triple {
					if i+2 < n && rawBlock[i] == q && rawBlock[i+1] == q && rawBlock[i+2] == q {
						q = 0
						triple = false
						i += 3
						continue
					}
				} else if cur == q || cur == '\n' {
					q = 0
				}
				i++
				continue
			}
			if cur == '#' {
				argBuf.WriteString(rawBlock[segStart:i])
				for i < n && rawBlock[i] != '\n' {
					i++
				}
				if i < n && rawBlock[i] == '\n' {
					argBuf.WriteByte('\n')
					i++
				}
				segStart = i
				continue
			}
			if cur == '\'' || cur == '"' {
				if i+2 < n && rawBlock[i+1] == cur && rawBlock[i+2] == cur {
					q = cur
					triple = true
					i += 3
				} else {
					q = cur
					triple = false
					i++
				}
				continue
			}
			if cur == '(' {
				pDepth++
			} else if cur == ')' {
				pDepth--
				if pDepth == 0 {
					argBuf.WriteString(rawBlock[segStart:i])
					i++
					closed = true
					break
				}
			}
			i++
		}
		if closed {
			parsed = append(parsed, pyDecorator{name: compactName, hasArgs: true, args: argBuf.String()})
		}
		skipExpr()
	}
	return parsed
}

var (
	pyDottedIdentRE = lazyre.New(`^[A-Za-z_]\w*(?:\.[A-Za-z_]\w*)*$`)
	pyPathKwRE      = lazyre.New(`^(?:path|rule)\s*=\s*([\s\S]+)$`)
	pyMethodsKwRE   = lazyre.New(`^methods\s*=\s*([\[\(\{][\s\S]*[\]\)\}])$`)
	pyKwArgPrefixRE = lazyre.New(`^[A-Za-z_]\w*\s*=`)
	pyAlphaRE       = lazyre.New(`^[A-Za-z]+$`)
)

func extractPythonDecoratorDetail(lines []string, fromIdx, toIdx int) string {
	if fromIdx >= toIdx || fromIdx < 0 || toIdx > len(lines) {
		return ""
	}
	decs := parsePythonDecorators(strings.Join(lines[fromIdx:toIdx], "\n"))
	if len(decs) == 0 {
		return ""
	}
	var tags []string
	for _, dec := range decs {
		dot := strings.LastIndexByte(dec.name, '.')
		if dot <= 0 || !dec.hasArgs {
			continue
		}
		receiver := dec.name[:dot]
		verb := dec.name[dot+1:]
		if !routeVerbMap[verb] {
			continue
		}
		if receiver == "cache" {
			continue
		}
		skipReceiver := false
		for _, seg := range strings.Split(receiver, ".") {
			if nonRouteReceiverSegments[seg] {
				skipReceiver = true
				break
			}
		}
		if skipReceiver {
			continue
		}

		topArgs := splitTopLevelPythonArgs(dec.args)
		routePath := ""
		hasRoutePath := false
		kwMethodsExpr := ""
		for _, arg := range topArgs {
			if !hasRoutePath {
				if pm := pyPathKwRE.FindStringSubmatch(arg); pm != nil {
					if lit, ok := extractPythonStringLiteral(pm[1]); ok {
						routePath = lit
						hasRoutePath = true
					}
				}
			}
			if kwMethodsExpr == "" {
				if mm := pyMethodsKwRE.FindStringSubmatch(arg); mm != nil {
					kwMethodsExpr = mm[1]
				}
			}
		}
		if !hasRoutePath && len(topArgs) > 0 && !pyKwArgPrefixRE.MatchString(topArgs[0]) {
			if lit, ok := extractPythonStringLiteral(topArgs[0]); ok {
				routePath = lit
				hasRoutePath = true
			}
		}
		if !hasRoutePath || !strings.HasPrefix(routePath, "/") {
			continue
		}
		displayPath := routePath
		if len(displayPath) > 100 {
			displayPath = utf8cap.Truncate(displayPath, 97) + "..."
		}
		methodLabel := ""
		if verb != "route" && verb != "api_route" {
			methodLabel = strings.ToUpper(verb)
		} else if kwMethodsExpr != "" && len(kwMethodsExpr) >= 2 {
			inner := kwMethodsExpr[1 : len(kwMethodsExpr)-1]
			var methods []string
			for _, item := range splitTopLevelPythonArgs(inner) {
				if val, ok := extractPythonStringLiteral(item); ok && pyAlphaRE.MatchString(val) {
					methods = append(methods, strings.ToUpper(val))
				}
			}
			if len(methods) > 0 {
				methodLabel = strings.Join(methods, "|")
			}
		}
		if methodLabel != "" {
			tags = append(tags, "route "+methodLabel+" "+displayPath)
		} else {
			tags = append(tags, "route "+displayPath)
		}
		if len(tags) >= 2 {
			break
		}
	}

	if len(tags) == 0 {
		for _, dec := range decs {
			if dec.name == "dataclass" || dec.name == "dataclasses.dataclass" {
				tags = append(tags, "@dataclass")
				break
			}
			if dec.name == "pytest.fixture" {
				tags = append(tags, "@pytest.fixture")
				break
			}
		}
	}
	if len(tags) == 0 {
		return ""
	}
	return "(" + strings.Join(tags, "; ") + ")"
}

const maxSQLHeaderLineChars = 512

func isSQLIdentChar(ch byte) bool {
	return (ch >= 'A' && ch <= 'Z') || (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') || ch == '_' || ch == '$'
}

func isSQLIdentStart(ch byte) bool {
	return (ch >= 'A' && ch <= 'Z') || (ch >= 'a' && ch <= 'z') || ch == '_'
}

func matchesSQLKeywordAt(line string, col int, kwUpper string) bool {
	if col+len(kwUpper) > len(line) {
		return false
	}
	for k := 0; k < len(kwUpper); k++ {
		c := line[col+k]
		if c >= 'a' && c <= 'z' {
			c -= 32
		}
		if c != kwUpper[k] {
			return false
		}
	}
	if col+len(kwUpper) < len(line) && isSQLIdentChar(line[col+len(kwUpper)]) {
		return false
	}
	return true
}

func stripSQLComments(raw string) string {
	var b strings.Builder
	var q byte
	for i := 0; i < len(raw); {
		ch := raw[i]
		var nxt byte
		if i+1 < len(raw) {
			nxt = raw[i+1]
		}
		if q != 0 {
			b.WriteByte(ch)
			if ch == q && nxt == q {
				b.WriteByte(nxt)
				i += 2
				continue
			}
			if ch == q {
				q = 0
			}
			i++
			continue
		}
		if ch == '-' && nxt == '-' {
			for i < len(raw) && raw[i] != '\n' {
				i++
			}
			b.WriteByte(' ')
			continue
		}
		if ch == '/' && nxt == '*' {
			i += 2
			for i < len(raw) && !(raw[i] == '*' && i+1 < len(raw) && raw[i+1] == '/') {
				i++
			}
			if i+1 < len(raw) {
				i += 2
			}
			b.WriteByte(' ')
			continue
		}
		if ch == '\'' || ch == '"' || ch == '`' {
			q = ch
		}
		b.WriteByte(ch)
		i++
	}
	return b.String()
}

func extractSQLQualifiedName(rest string) string {
	var parts []string
	i := 0
	n := len(rest)
	for i < n && len(parts) < 3 {
		for i < n && (rest[i] == ' ' || rest[i] == '\t' || rest[i] == '\n' || rest[i] == '\r') {
			i++
		}
		if i >= n {
			break
		}
		ch := rest[i]
		if ch == '"' || ch == '`' {
			q := ch
			i++
			var buf strings.Builder
			for i < n {
				if rest[i] == q && i+1 < n && rest[i+1] == q {
					buf.WriteByte(q)
					i += 2
					continue
				}
				if rest[i] == q {
					i++
					break
				}
				buf.WriteByte(rest[i])
				i++
			}
			if buf.Len() == 0 {
				break
			}
			parts = append(parts, buf.String())
		} else if ch == '[' {
			i++
			start := i
			for i < n && rest[i] != ']' {
				i++
			}
			buf := strings.TrimSpace(rest[start:i])
			if i < n && rest[i] == ']' {
				i++
			}
			if buf == "" {
				break
			}
			parts = append(parts, buf)
		} else if isSQLIdentStart(ch) {
			start := i
			i++
			for i < n && isSQLIdentChar(rest[i]) {
				i++
			}
			parts = append(parts, rest[start:i])
		} else {
			break
		}
		k := i
		for k < n && (rest[k] == ' ' || rest[k] == '\t') {
			k++
		}
		if k < n && rest[k] == '.' {
			i = k + 1
		} else {
			break
		}
	}
	return strings.Join(parts, ".")
}

var (
	sqlCreateRE       = lazyre.New(`(?i)^CREATE\s+(?:(?:OR\s+REPLACE|GLOBAL|LOCAL|TEMP(?:ORARY)?|UNLOGGED|EXTERNAL|VIRTUAL|MATERIALIZED|UNIQUE|FULLTEXT|SPATIAL|CLUSTERED|NONCLUSTERED|TRANSIENT|SECURE)\s+)*(TABLE|VIEW|INDEX|FUNCTION|PROCEDURE|TRIGGER|TYPE|SCHEMA|SEQUENCE)\b\s*(.*)$`)
	sqlAlterRE        = lazyre.New(`(?i)^ALTER\s+(?:FOREIGN\s+)?TABLE\b\s*(.*)$`)
	sqlConcRE         = lazyre.New(`(?i)^CONCURRENTLY\b\s*`)
	sqlIfNotExistsRE  = lazyre.New(`(?i)^IF\s+NOT\s+EXISTS\b\s*`)
	sqlIfExistsRE     = lazyre.New(`(?i)^IF\s+EXISTS\b\s*`)
	sqlOnlyRE         = lazyre.New(`(?i)^ONLY\b\s*`)
	sqlAuthRE         = lazyre.New(`(?i)^AUTHORIZATION\b\s*`)
	sqlOnPrefixRE     = lazyre.New(`(?i)^ON\b\s+`)
	sqlDollarTagRE    = lazyre.New(`^\$(?:[A-Za-z_]\w*)?\$`)
	sqlAfterGoRE      = lazyre.New(`^\s*(?:--.*)?$`)
	sqlBeginTxTailRE  = lazyre.New(`(?i)^\s*(?:TRANSACTION\b|WORK\b)?\s*;`)
	sqlEndCaseTailRE  = lazyre.New(`(?i)^\s+CASE\b`)
	sqlEndBlockTailRE = lazyre.New(`(?i)^\s+(?:IF|LOOP|WHILE|REPEAT)\b`)
)

func parseSQLDDLHeader(raw string) (kind, name string, ok bool) {
	cleaned := strings.TrimSpace(collapseSpaces(stripSQLComments(raw)))
	if m := sqlCreateRE.FindStringSubmatch(cleaned); m != nil {
		kind = strings.ToLower(m[1])
		rest := strings.TrimSpace(m[2])
		for pass := 0; pass < 3; pass++ {
			next := sqlConcRE.ReplaceAllString(rest, "")
			next = sqlIfNotExistsRE.ReplaceAllString(next, "")
			if kind == "schema" {
				next = sqlAuthRE.ReplaceAllString(next, "")
			}
			if next == rest {
				break
			}
			rest = next
		}
		if kind == "index" && sqlOnPrefixRE.MatchString(rest) {
			tbl := extractSQLQualifiedName(sqlOnPrefixRE.ReplaceAllString(rest, ""))
			if tbl == "" {
				return "", "", false
			}
			return kind, "on " + tbl, true
		}
		name = extractSQLQualifiedName(rest)
		if name == "" {
			return "", "", false
		}
		return kind, name, true
	}
	if m := sqlAlterRE.FindStringSubmatch(cleaned); m != nil {
		rest := strings.TrimSpace(m[1])
		for pass := 0; pass < 2; pass++ {
			next := sqlIfExistsRE.ReplaceAllString(rest, "")
			next = sqlOnlyRE.ReplaceAllString(next, "")
			if next == rest {
				break
			}
			rest = next
		}
		name = extractSQLQualifiedName(rest)
		if name == "" {
			return "", "", false
		}
		return "alter", name, true
	}
	return "", "", false
}

func extractSQL(lines []string) []Symbol {
	var syms []Symbol
	inBlockComment := false
	dollarTag := ""
	inSingleQuote := false
	singleQuoteBackslash := false
	inDoubleQuote := false
	inBacktick := false
	parenDepth := 0
	beginDepth := 0
	caseDepth := 0
	atStmtStart := true
	activeIdx := -1
	lastCodeLine := 1

	// Only DDL headers contribute text to the outline. Keyword lookahead is byte-bounded.
	sliceBounded := func(s string, maxBytes int) string { return s[:min(len(s), maxBytes)] }
	headerLine := func(s string) string {
		maxChars := maxSQLHeaderLineChars
		if len(s) <= maxChars {
			return s
		}
		for i := range s {
			if maxChars == 0 {
				return s[:i]
			}
			maxChars--
		}
		return s
	}

	for i, line := range lines {
		col := 0
		seenCode := false
		for col < len(line) {
			ch := line[col]
			var nxt byte
			if col+1 < len(line) {
				nxt = line[col+1]
			}
			if inBlockComment {
				if ch == '*' && nxt == '/' {
					inBlockComment = false
					col += 2
				} else {
					col++
				}
				continue
			}
			if dollarTag != "" {
				if ch == '$' && strings.HasPrefix(line[col:], dollarTag) {
					col += len(dollarTag)
					dollarTag = ""
					lastCodeLine = i + 1
					seenCode = true
				} else {
					col++
				}
				continue
			}
			if inSingleQuote {
				if singleQuoteBackslash && ch == '\\' {
					col += 2
					continue
				}
				if ch == '\'' && nxt == '\'' {
					col += 2
					continue
				}
				if ch == '\'' {
					inSingleQuote = false
					singleQuoteBackslash = false
					lastCodeLine = i + 1
				}
				col++
				continue
			}
			if inDoubleQuote {
				if ch == '"' && nxt == '"' {
					col += 2
					continue
				}
				if ch == '"' {
					inDoubleQuote = false
					lastCodeLine = i + 1
				}
				col++
				continue
			}
			if inBacktick {
				if ch == '`' && nxt == '`' {
					col += 2
					continue
				}
				if ch == '`' {
					inBacktick = false
					lastCodeLine = i + 1
				}
				col++
				continue
			}
			if ch == ' ' || ch == '\t' || ch == '\r' || ch == '\n' {
				col++
				continue
			}
			if ch == '-' && nxt == '-' {
				break
			}
			if ch == '/' && nxt == '*' {
				inBlockComment = true
				col += 2
				continue
			}
			if !seenCode && atStmtStart && ch == '\\' {
				break
			}
			if !seenCode && parenDepth == 0 && beginDepth == 0 && matchesSQLKeywordAt(line, col, "GO") {
				tail := sliceBounded(line[col+2:], 256)
				if sqlAfterGoRE.MatchString(tail) {
					if activeIdx >= 0 {
						if lastCodeLine > syms[activeIdx].StartLine {
							syms[activeIdx].EndLine = lastCodeLine
						}
						activeIdx = -1
					}
					atStmtStart = true
					break
				}
			}

			if atStmtStart || (!seenCode && parenDepth == 0 && beginDepth == 0) {
				if matchesSQLKeywordAt(line, col, "CREATE") || matchesSQLKeywordAt(line, col, "ALTER") {
					var win [4]string
					win[0] = headerLine(line[col:])
					for k := 1; k <= 3; k++ {
						if i+k < len(lines) {
							win[k] = headerLine(lines[i+k])
						}
					}
					if k, n, ok := parseSQLDDLHeader(strings.Join(win[:], "\n")); ok {
						if activeIdx >= 0 && lastCodeLine > syms[activeIdx].StartLine {
							syms[activeIdx].EndLine = lastCodeLine
						}
						syms = append(syms, Symbol{
							Kind:      k,
							Name:      n,
							StartLine: i + 1,
							EndLine:   i + 1,
						})
						activeIdx = len(syms) - 1
						parenDepth = 0
						beginDepth = 0
						caseDepth = 0
						atStmtStart = false
					} else if atStmtStart {
						atStmtStart = false
					}
				} else if atStmtStart {
					atStmtStart = false
				}
			}

			seenCode = true
			lastCodeLine = i + 1

			if ch == '$' && (col == 0 || !isSQLIdentChar(line[col-1])) {
				if dm := sqlDollarTagRE.FindString(sliceBounded(line[col:], 64)); dm != "" {
					dollarTag = dm
					col += len(dm)
					continue
				}
			}
			if (ch == 'E' || ch == 'e') && nxt == '\'' && (col == 0 || !isSQLIdentChar(line[col-1])) {
				inSingleQuote = true
				singleQuoteBackslash = true
				col += 2
				continue
			}
			if ch == '\'' {
				inSingleQuote = true
				singleQuoteBackslash = false
				col++
				continue
			}
			if ch == '"' {
				inDoubleQuote = true
				col++
				continue
			}
			if ch == '`' {
				inBacktick = true
				col++
				continue
			}
			if ch == '(' {
				parenDepth++
				col++
				continue
			}
			if ch == ')' {
				if parenDepth > 0 {
					parenDepth--
				}
				col++
				continue
			}

			if activeIdx >= 0 && parenDepth == 0 &&
				(syms[activeIdx].Kind == "function" || syms[activeIdx].Kind == "procedure" || syms[activeIdx].Kind == "trigger") &&
				isSQLIdentStart(ch) && (col == 0 || !isSQLIdentChar(line[col-1])) {
				wordEnd := col + 1
				for wordEnd < len(line) && isSQLIdentChar(line[wordEnd]) {
					wordEnd++
				}
				wLen := wordEnd - col
				if wLen >= 3 && wLen <= 5 {
					upper := strings.ToUpper(line[col:wordEnd])
					after := sliceBounded(line[wordEnd:], 32)
					switch upper {
					case "BEGIN":
						if !sqlBeginTxTailRE.MatchString(after) {
							beginDepth++
						}
						col = wordEnd
						continue
					case "CASE":
						caseDepth++
						col = wordEnd
						continue
					case "END":
						if m := sqlEndCaseTailRE.FindString(after); m != "" {
							if caseDepth > 0 {
								caseDepth--
							}
							col = wordEnd + len(m)
							continue
						}
						if !sqlEndBlockTailRE.MatchString(after) {
							if caseDepth > 0 {
								caseDepth--
							} else if beginDepth > 0 {
								beginDepth--
							}
						}
						col = wordEnd
						continue
					}
				}
				col = wordEnd
				continue
			}

			if ch == ';' && parenDepth == 0 && beginDepth == 0 {
				if activeIdx >= 0 {
					syms[activeIdx].EndLine = i + 1
					activeIdx = -1
				}
				caseDepth = 0
				atStmtStart = true
				col++
				continue
			}
			col++
		}
	}
	if activeIdx >= 0 && lastCodeLine > syms[activeIdx].StartLine {
		syms[activeIdx].EndLine = lastCodeLine
	}
	return syms
}

var (
	protoPkgRE   = lazyre.New(`^\s*package\s+([A-Za-z_][\w.]*)\s*;`)
	protoBlockRE = lazyre.New(`^\s*(message|service|enum|oneof|extend)\s+(\.?[A-Za-z_][\w.]*)(.*)$`)
	protoRPCRE   = lazyre.New(`^\s*rpc\s+([A-Za-z_]\w*)\s*\(`)
	protoCmtRE   = lazyre.New(`/\*[\s\S]*?\*/`)
	protoLineRE  = lazyre.New(`//.*$`)
)

func hasProtoOpenBraceSoon(lines []string, lineIdx int, rest string) bool {
	clean := func(s string) string {
		s = protoCmtRE.ReplaceAllString(s, " ")
		s = protoLineRE.ReplaceAllString(s, "")
		return strings.TrimSpace(s)
	}
	tail := clean(rest)
	if strings.HasPrefix(tail, "{") {
		return true
	}
	if tail != "" {
		return false
	}
	for k := lineIdx + 1; k < len(lines) && k < lineIdx+4; k++ {
		nt := clean(lines[k])
		if nt == "" {
			continue
		}
		return strings.HasPrefix(nt, "{")
	}
	return false
}

func extractProto(lines []string) []Symbol {
	var roots []Symbol
	type container struct {
		symPtr  *Symbol
		endLine int
	}
	var stack []container
	addSym := func(s Symbol, isContainer bool) {
		ln := s.StartLine
		for len(stack) > 0 && ln > stack[len(stack)-1].endLine {
			stack = stack[:len(stack)-1]
		}
		if len(stack) == 0 {
			roots = append(roots, s)
			if isContainer && s.EndLine > s.StartLine {
				stack = append(stack, container{symPtr: &roots[len(roots)-1], endLine: s.EndLine})
			}
		} else {
			parent := stack[len(stack)-1].symPtr
			parent.Children = append(parent.Children, s)
			if isContainer && s.EndLine > s.StartLine {
				stack = append(stack, container{symPtr: &parent.Children[len(parent.Children)-1], endLine: s.EndLine})
			}
		}
	}

	inBlockComment := false
	braceDepth := 0
	for i, line := range lines {
		wasInComment := inBlockComment
		depthBefore := braceDepth
		openB, closeB := scanCBraces(line, &inBlockComment)
		braceDepth += openB - closeB
		if braceDepth < 0 {
			braceDepth = 0
		}
		if wasInComment {
			continue
		}
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "//") || strings.HasPrefix(trimmed, "/*") || strings.HasPrefix(trimmed, "*") {
			continue
		}
		if depthBefore == 0 {
			if m := protoPkgRE.FindStringSubmatch(line); m != nil {
				addSym(Symbol{Kind: "package", Name: m[1], StartLine: i + 1, EndLine: i + 1}, false)
				continue
			}
		}
		if m := protoBlockRE.FindStringSubmatch(line); m != nil && hasProtoOpenBraceSoon(lines, i, m[3]) {
			end := findBraceEnd(lines, i)
			addSym(Symbol{Kind: m[1], Name: m[2], StartLine: i + 1, EndLine: end}, true)
			continue
		}
		if m := protoRPCRE.FindStringSubmatch(line); m != nil && depthBefore >= 1 {
			end := findBraceEnd(lines, i)
			if !strings.Contains(line, "{") {
				end = i + 1
			}
			addSym(Symbol{Kind: "rpc", Name: m[1], StartLine: i + 1, EndLine: end}, false)
		}
	}
	return roots
}

func scanCBraces(line string, inBlockComment *bool) (openB, closeB int) {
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
		if ch == '/' && nxt == '/' {
			break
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

var (
	gqlNamedTypeRE = lazyre.New(`^(?:extend\s+)?(type|input|interface|enum|union|scalar)\s+([A-Za-z_]\w*)\b`)
	gqlDirectiveRE = lazyre.New(`^directive\s+(@[A-Za-z_]\w*)\b`)
	gqlSchemaRE    = lazyre.New(`^(?:extend\s+)?schema\b(?:\s*@|\s*\{|\s*$)`)
	gqlFragmentRE  = lazyre.New(`^fragment\s+([A-Za-z_]\w*)\s+on\s+[A-Za-z_]\w*`)
	gqlOpRE        = lazyre.New(`^(query|mutation|subscription)\b(?:\s+([A-Za-z_]\w*))?\s*(?:[\({@]|$)`)
	gqlTopDefRE    = lazyre.New(`^(?:extend\s+)?(?:type|input|interface|enum|union|scalar|directive|schema|fragment|query|mutation|subscription)\b`)
)

func scanGraphQLLine(line string, inBlockStr *bool) (code string, openB, closeB, openP, closeP int, lastTok byte) {
	var b strings.Builder
	inStr := false
	for i := 0; i < len(line); {
		if *inBlockStr {
			if line[i] == '\\' && strings.HasPrefix(line[i+1:], `"""`) {
				i += 4
				continue
			}
			if strings.HasPrefix(line[i:], `"""`) {
				*inBlockStr = false
				i += 3
				continue
			}
			i++
			continue
		}
		if inStr {
			if line[i] == '\\' {
				i += 2
				continue
			}
			if line[i] == '"' {
				inStr = false
				lastTok = '"'
			}
			i++
			continue
		}
		if line[i] == '#' {
			break
		}
		if strings.HasPrefix(line[i:], `"""`) {
			*inBlockStr = true
			b.WriteByte(' ')
			i += 3
			continue
		}
		if line[i] == '"' {
			inStr = true
			b.WriteString(`""`)
			i++
			continue
		}
		ch := line[i]
		b.WriteByte(ch)
		switch ch {
		case '{':
			openB++
		case '}':
			closeB++
		case '(':
			openP++
		case ')':
			closeP++
		}
		if ch != ' ' && ch != '\t' && ch != '\r' && ch != '\n' {
			lastTok = ch
		}
		i++
	}
	return b.String(), openB, closeB, openP, closeP, lastTok
}

func findGraphQLDefEnd(lines []string, startIdx int, expectsBrace bool) int {
	inBlockStr := false
	braceDepth, parenDepth := 0, 0
	seenBrace := false
	endLineIdx := startIdx
	var prevLast byte
	maxScan := min(len(lines), startIdx+2000)

	for i := startIdx; i < maxScan; i++ {
		wasIn := inBlockStr
		code, oB, cB, oP, cP, lastTok := scanGraphQLLine(lines[i], &inBlockStr)
		tc := strings.TrimSpace(code)
		if i > startIdx && !seenBrace && parenDepth == 0 && !wasIn && !inBlockStr {
			if tc == "" {
				if !expectsBrace && prevLast != '=' && prevLast != '|' {
					return endLineIdx + 1
				}
				continue
			}
			if gqlTopDefRE.MatchString(tc) {
				return endLineIdx + 1
			}
			if !expectsBrace && prevLast != '=' && prevLast != '|' &&
				!strings.HasPrefix(tc, "|") && !strings.HasPrefix(tc, "@") && !strings.HasPrefix(tc, "=") &&
				!strings.HasPrefix(tc, "on ") && tc != "on" && !strings.HasPrefix(tc, "repeatable") {
				return endLineIdx + 1
			}
		}
		if oB > 0 {
			seenBrace = true
		}
		braceDepth += oB - cB
		parenDepth = max(0, parenDepth+oP-cP)
		if tc != "" || wasIn || inBlockStr {
			endLineIdx = i
		}
		if lastTok != 0 {
			prevLast = lastTok
		}
		if seenBrace && braceDepth <= 0 && parenDepth <= 0 {
			return i + 1
		}
	}
	return endLineIdx + 1
}

func extractGraphQL(lines []string) []Symbol {
	var syms []Symbol
	inBlockStr := false
	braceDepth, parenDepth := 0, 0
	for i, line := range lines {
		wasIn := inBlockStr
		bBefore, pBefore := braceDepth, parenDepth
		code, oB, cB, oP, cP, _ := scanGraphQLLine(line, &inBlockStr)
		braceDepth = max(0, braceDepth+oB-cB)
		parenDepth = max(0, parenDepth+oP-cP)
		if wasIn || bBefore > 0 || pBefore > 0 {
			continue
		}
		tc := strings.TrimSpace(code)
		if tc == "" {
			continue
		}
		if m := gqlNamedTypeRE.FindStringSubmatch(tc); m != nil {
			kind := m[1]
			expectsBrace := kind != "union" && kind != "scalar"
			syms = append(syms, Symbol{Kind: kind, Name: m[2], StartLine: i + 1, EndLine: findGraphQLDefEnd(lines, i, expectsBrace)})
			continue
		}
		if m := gqlDirectiveRE.FindStringSubmatch(tc); m != nil {
			syms = append(syms, Symbol{Kind: "directive", Name: m[1], StartLine: i + 1, EndLine: findGraphQLDefEnd(lines, i, false)})
			continue
		}
		if gqlSchemaRE.MatchString(tc) {
			syms = append(syms, Symbol{Kind: "schema", Name: "schema", StartLine: i + 1, EndLine: findGraphQLDefEnd(lines, i, true)})
			continue
		}
		if m := gqlFragmentRE.FindStringSubmatch(tc); m != nil {
			syms = append(syms, Symbol{Kind: "fragment", Name: m[1], StartLine: i + 1, EndLine: findGraphQLDefEnd(lines, i, true)})
			continue
		}
		if m := gqlOpRE.FindStringSubmatch(tc); m != nil {
			name := m[2]
			if name == "" {
				name = m[1]
			}
			syms = append(syms, Symbol{Kind: m[1], Name: name, StartLine: i + 1, EndLine: findGraphQLDefEnd(lines, i, true)})
		}
	}
	return syms
}

type hclState struct {
	inBlockComment   bool
	inString         bool
	interpBraceStack []int
	heredocDelim     string
	heredocIndented  bool
}

var (
	hclHeredocRE  = lazyre.New(`^<<(-?)([A-Za-z0-9_][A-Za-z0-9_-]*)(?:\s*(?:#|//|$))`)
	hclTwoLabelRE = lazyre.New(`^(resource|data)\s+(?:"([^"]+)"|([A-Za-z_][\w-]*))\s+(?:"([^"]+)"|([A-Za-z_][\w-]*))\s*\{`)
	hclOneLabelRE = lazyre.New(`^(variable|output|module|provider|check)\s+(?:"([^"]+)"|([A-Za-z_][\w-]*))\s*\{`)
	hclZeroLblRE  = lazyre.New(`^(locals|terraform|moved|import)\s*\{`)
	hclAssignRE   = lazyre.New(`^([A-Za-z_][\w-]*)\s*=`)
)

func scanHCLLine(line string, st *hclState) (code string, oB, cB, oBr, cBr, oP, cP int, lastCh byte) {
	if st.heredocDelim != "" {
		check := strings.TrimRight(line, " \t\r")
		if st.heredocIndented {
			check = strings.TrimSpace(line)
		}
		if check == st.heredocDelim {
			st.heredocDelim = ""
			if len(check) > 0 {
				lastCh = check[len(check)-1]
			}
		}
		return "", 0, 0, 0, 0, 0, 0, lastCh
	}
	var b strings.Builder
	for i := 0; i < len(line); {
		ch := line[i]
		var nxt byte
		if i+1 < len(line) {
			nxt = line[i+1]
		}
		if st.inBlockComment {
			if ch == '*' && nxt == '/' {
				st.inBlockComment = false
				i += 2
			} else {
				i++
			}
			continue
		}
		if st.inString {
			if ch == '\\' {
				i += 2
				continue
			}
			if ch == '$' && nxt == '{' {
				st.inString = false
				st.interpBraceStack = append(st.interpBraceStack, 0)
				i += 2
				continue
			}
			if ch == '"' {
				st.inString = false
				lastCh = '"'
			}
			i++
			continue
		}
		if ch == '#' || (ch == '/' && nxt == '/') {
			break
		}
		if ch == '/' && nxt == '*' {
			st.inBlockComment = true
			b.WriteByte(' ')
			i += 2
			continue
		}
		if ch == '"' {
			st.inString = true
			if len(st.interpBraceStack) == 0 {
				endQ := i + 1
				for endQ < len(line) {
					if line[endQ] == '\\' {
						endQ += 2
						continue
					}
					if line[endQ] == '$' && endQ+1 < len(line) && line[endQ+1] == '{' {
						break
					}
					if line[endQ] == '"' {
						break
					}
					endQ++
				}
				if endQ < len(line) && line[endQ] == '"' {
					b.WriteString(line[i : endQ+1])
					st.inString = false
					lastCh = '"'
					i = endQ + 1
					continue
				}
			}
			b.WriteString(`""`)
			i++
			continue
		}
		if len(st.interpBraceStack) > 0 {
			topIdx := len(st.interpBraceStack) - 1
			if ch == '{' {
				st.interpBraceStack[topIdx]++
			} else if ch == '}' {
				if st.interpBraceStack[topIdx] == 0 {
					st.interpBraceStack = st.interpBraceStack[:topIdx]
					st.inString = true
				} else {
					st.interpBraceStack[topIdx]--
				}
			}
			i++
			continue
		}
		if ch == '<' && nxt == '<' {
			if i+2 < len(line) && line[i+2] == '<' {
				for i < len(line) && line[i] == '<' {
					b.WriteByte('<')
					i++
				}
				lastCh = '<'
				continue
			}
			sliceEnd := min(len(line), i+128)
			if hm := hclHeredocRE.FindStringSubmatch(line[i:sliceEnd]); hm != nil {
				st.heredocDelim = hm[2]
				st.heredocIndented = hm[1] == "-"
				b.WriteString("<<")
				lastCh = '<'
				i += len(hm[0])
				continue
			}
		}
		b.WriteByte(ch)
		switch ch {
		case '{':
			oB++
		case '}':
			cB++
		case '[':
			oBr++
		case ']':
			cBr++
		case '(':
			oP++
		case ')':
			cP++
		}
		if ch != ' ' && ch != '\t' && ch != '\r' && ch != '\n' {
			lastCh = ch
		}
		i++
	}
	return b.String(), oB, cB, oBr, cBr, oP, cP, lastCh
}

func findHCLEndLine(lines []string, startIdx int, isAssign bool) int {
	var st hclState
	bD, brD, pD := 0, 0, 0
	seenOpen := false
	maxScan := min(len(lines), startIdx+2000)
	for i := startIdx; i < maxScan; i++ {
		_, oB, cB, oBr, cBr, oP, cP, lastCh := scanHCLLine(lines[i], &st)
		if oB > 0 {
			seenOpen = true
		}
		bD = max(0, bD+oB-cB)
		brD = max(0, brD+oBr-cBr)
		pD = max(0, pD+oP-cP)
		if isAssign {
			if i == startIdx && lastCh == '=' {
				continue
			}
			if bD == 0 && brD == 0 && pD == 0 && st.heredocDelim == "" && !st.inBlockComment && !st.inString && len(st.interpBraceStack) == 0 {
				return i + 1
			}
		} else if seenOpen && bD == 0 && brD == 0 && pD == 0 && st.heredocDelim == "" {
			return i + 1
		}
	}
	return maxScan
}

func extractTerraform(lines []string) []Symbol {
	var syms []Symbol
	var st hclState
	bD, brD, pD := 0, 0, 0
	for i, line := range lines {
		wasSpecial := st.inBlockComment || st.heredocDelim != "" || st.inString || len(st.interpBraceStack) > 0
		atTop := bD == 0 && brD == 0 && pD == 0
		code, oB, cB, oBr, cBr, oP, cP, _ := scanHCLLine(line, &st)
		bD = max(0, bD+oB-cB)
		brD = max(0, brD+oBr-cBr)
		pD = max(0, pD+oP-cP)
		if !atTop || wasSpecial {
			continue
		}
		tc := strings.TrimSpace(code)
		if tc == "" {
			continue
		}
		if m := hclTwoLabelRE.FindStringSubmatch(tc); m != nil {
			tn := m[2]
			if tn == "" {
				tn = m[3]
			}
			ln := m[4]
			if ln == "" {
				ln = m[5]
			}
			if tn != "" && ln != "" {
				syms = append(syms, Symbol{Kind: m[1], Name: tn + "." + ln, StartLine: i + 1, EndLine: findHCLEndLine(lines, i, false)})
				continue
			}
		}
		if m := hclOneLabelRE.FindStringSubmatch(tc); m != nil {
			lbl := m[2]
			if lbl == "" {
				lbl = m[3]
			}
			if lbl != "" {
				syms = append(syms, Symbol{Kind: m[1], Name: lbl, StartLine: i + 1, EndLine: findHCLEndLine(lines, i, false)})
				continue
			}
		}
		if m := hclZeroLblRE.FindStringSubmatch(tc); m != nil {
			syms = append(syms, Symbol{Kind: m[1], Name: m[1], StartLine: i + 1, EndLine: findHCLEndLine(lines, i, false)})
			continue
		}
		if m := hclAssignRE.FindStringSubmatch(tc); m != nil && !strings.HasPrefix(strings.TrimSpace(tc[len(m[0]):]), "=") {
			syms = append(syms, Symbol{Kind: "key", Name: m[1], StartLine: i + 1, EndLine: findHCLEndLine(lines, i, true)})
		}
	}
	return syms
}

var (
	dfEscapeRE  = lazyre.New(`(?i)^#\s*escape\s*=\s*([\\` + "`" + `])\s*$`)
	dfHeredocRE = lazyre.New(`^(-?)[ \t]*(?:'([A-Za-z0-9_][A-Za-z0-9_-]*)'|"([A-Za-z0-9_][A-Za-z0-9_-]*)"|([A-Za-z0-9_][A-Za-z0-9_-]*))(?:\s|$|;|&|\||>|<|\))`)
	dfInstrRE   = lazyre.New(`^([A-Za-z]+)\s+(.*)$`)
	dfFromRE    = lazyre.New(`(?i)^(\S+)(?:\s+AS\s+([A-Za-z0-9_.-]+))?`)
	dfArgIdent  = lazyre.New(`^[A-Za-z_]\w*$`)
)

func findDockerfileHeredocDelims(instr string) []struct {
	delim    string
	indented bool
} {
	var out []struct {
		delim    string
		indented bool
	}
	inSingle, inDouble := false, false
	for c := 0; c < len(instr); c++ {
		ch := instr[c]
		if inSingle {
			if ch == '\'' {
				inSingle = false
			}
			continue
		}
		if inDouble {
			if ch == '\\' {
				c++
				continue
			}
			if ch == '"' {
				inDouble = false
			}
			continue
		}
		if ch == '\\' {
			c++
			continue
		}
		if ch == '\'' {
			inSingle = true
			continue
		}
		if ch == '"' {
			inDouble = true
			continue
		}
		if ch == '#' && (c == 0 || instr[c-1] == ' ' || instr[c-1] == '\t') {
			break
		}
		if ch == '<' && c+1 < len(instr) && instr[c+1] == '<' {
			if c+2 < len(instr) && instr[c+2] == '<' {
				for c < len(instr) && instr[c] == '<' {
					c++
				}
				c--
				continue
			}
			end := min(len(instr), c+130)
			if hm := dfHeredocRE.FindStringSubmatch(instr[c+2 : end]); hm != nil {
				delim := hm[2]
				if delim == "" {
					delim = hm[3]
				}
				if delim == "" {
					delim = hm[4]
				}
				if delim != "" {
					out = append(out, struct {
						delim    string
						indented bool
					}{delim: delim, indented: hm[1] == "-"})
					c += 1 + len(hm[0])
				}
			}
		}
	}
	return out
}

func extractDockerfile(lines []string) []Symbol {
	var syms []Symbol
	var stageIndices []int
	escapeChar := byte('\\')
	for i := 0; i < len(lines) && i < 5; i++ {
		t := strings.TrimSpace(lines[i])
		if t == "" {
			continue
		}
		if !strings.HasPrefix(t, "#") {
			break
		}
		if m := dfEscapeRE.FindStringSubmatch(t); m != nil {
			escapeChar = m[1][0]
			break
		}
	}

	activeStageIdx := -1
	for i := 0; i < len(lines); {
		t := strings.TrimSpace(lines[i])
		if t == "" || strings.HasPrefix(t, "#") {
			i++
			continue
		}
		startIdx := i
		var parts []string
		endIdx := i
		for endIdx < len(lines) {
			cur := lines[endIdx]
			curTrim := strings.TrimSpace(cur)
			if endIdx > startIdx && strings.HasPrefix(curTrim, "#") {
				endIdx++
				continue
			}
			rt := strings.TrimRight(cur, " \t\r")
			hasCont := len(rt) > 0 && rt[len(rt)-1] == escapeChar && (len(rt) < 2 || rt[len(rt)-2] != escapeChar)
			if hasCont {
				if p := strings.TrimSpace(rt[:len(rt)-1]); p != "" {
					parts = append(parts, p)
				}
				endIdx++
				continue
			}
			if curTrim != "" {
				parts = append(parts, curTrim)
			}
			break
		}
		joined := strings.TrimSpace(collapseSpaces(strings.Join(parts, " ")))
		for _, hd := range findDockerfileHeredocDelims(joined) {
			endIdx++
			for endIdx < len(lines) {
				hdLine := strings.TrimRight(lines[endIdx], " \t\r")
				if hd.indented {
					hdLine = strings.TrimSpace(lines[endIdx])
				}
				if hdLine == hd.delim {
					break
				}
				endIdx++
			}
		}
		if m := dfInstrRE.FindStringSubmatch(joined); m != nil {
			kw := strings.ToUpper(m[1])
			rest := strings.TrimSpace(m[2])
			eLine := min(len(lines), endIdx+1)
			switch kw {
			case "FROM":
				for strings.HasPrefix(rest, "--") {
					sp := strings.IndexAny(rest, " \t")
					if sp < 0 {
						break
					}
					rest = strings.TrimSpace(rest[sp:])
				}
				stageName := rest
				if fm := dfFromRE.FindStringSubmatch(rest); fm != nil {
					stageName = fm[1]
					if fm[2] != "" {
						stageName += " AS " + fm[2]
					}
				}
				syms = append(syms, Symbol{
					Kind:      "stage",
					Name:      utf8cap.Truncate(stageName, 64),
					StartLine: startIdx + 1,
					EndLine:   eLine,
				})
				activeStageIdx = len(syms) - 1
				stageIndices = append(stageIndices, activeStageIdx)
			case "ARG":
				var names []string
				for _, tok := range strings.Fields(rest) {
					n := strings.TrimSpace(strings.SplitN(tok, "=", 2)[0])
					if dfArgIdent.MatchString(n) {
						names = append(names, n)
					}
				}
				label := strings.Join(names, ", ")
				if label == "" {
					label = utf8cap.Truncate(rest, 48)
				}
				if label != "" {
					argSym := Symbol{Kind: "arg", Name: label, StartLine: startIdx + 1, EndLine: eLine}
					if activeStageIdx >= 0 {
						syms[activeStageIdx].Children = append(syms[activeStageIdx].Children, argSym)
					} else {
						syms = append(syms, argSym)
					}
				}
			case "ENTRYPOINT", "CMD":
				cmdSym := Symbol{Kind: strings.ToLower(kw), Name: utf8cap.Truncate(rest, 60), StartLine: startIdx + 1, EndLine: eLine}
				if activeStageIdx >= 0 {
					syms[activeStageIdx].Children = append(syms[activeStageIdx].Children, cmdSym)
				} else {
					syms = append(syms, cmdSym)
				}
			}
		}
		i = max(startIdx+1, endIdx+1)
	}

	for idx, sIdx := range stageIndices {
		bound := len(lines)
		if idx+1 < len(stageIndices) {
			bound = syms[stageIndices[idx+1]].StartLine - 1
		}
		for bound > syms[sIdx].StartLine {
			lt := strings.TrimSpace(lines[bound-1])
			if lt != "" && !strings.HasPrefix(lt, "#") {
				break
			}
			bound--
		}
		if bound > syms[sIdx].StartLine {
			syms[sIdx].EndLine = bound
		}
	}
	return syms
}

type shellScanState struct {
	inSingle bool
	inDouble bool
	heredocs []struct {
		delim    string
		indented bool
	}
}

// Ignore separators inside variable and function references. Do not expand them.
func makeTargets(line string) []string {
	if strings.HasPrefix(line, "\t") || !strings.Contains(line, ":") {
		return nil
	}
	var names []string
	start, depth := 0, 0
	for i, ch := range line {
		switch ch {
		case '(', '{':
			depth++
		case ')', '}':
			depth--
		case ' ', '\t', ':', '=', '#':
			if depth != 0 {
				continue
			}
			if ch == '=' || ch == '#' {
				return nil
			}
			name := line[start:i]
			if ch == ':' {
				name = strings.TrimSuffix(name, "&") // Grouped targets use &:
			}
			if name != "" {
				names = append(names, name)
			}
			start = i + 1
			if ch == ':' {
				if len(names) == 0 || names[0] == ".PHONY" || strings.HasPrefix(strings.TrimLeft(line[start:], ":"), "=") {
					return nil
				}
				if len(names) > 1 {
					switch names[0] {
					case "vpath", "include", "-include", "sinclude":
						return nil
					}
				}
				return names
			}
		}
	}
	return nil
}

func extractMakefile(lines []string) []Symbol {
	// A continued prerequisite or recipe can span non-indented lines.
	afterLine := func(i int) int {
		for i+1 < len(lines) && strings.HasSuffix(lines[i], "\\") {
			i++
		}
		return i + 1
	}
	var syms []Symbol
	for i := 0; i < len(lines); {
		start := i
		i = afterLine(i)
		header := strings.ReplaceAll(strings.Join(lines[start:i], "\n"), "\\\n", " ")
		targets := makeTargets(header)
		if len(targets) == 0 {
			continue
		}
		end := i
		for i < len(lines) {
			line := lines[i]
			if strings.HasPrefix(line, "\t") {
				i = afterLine(i)
				end = i
			} else if s := strings.TrimSpace(line); s == "" || strings.HasPrefix(s, "#") {
				i++
			} else {
				break
			}
		}
		for _, name := range targets {
			syms = append(syms, Symbol{Name: name, Kind: "target", StartLine: start + 1, EndLine: end})
		}
	}
	return syms
}
