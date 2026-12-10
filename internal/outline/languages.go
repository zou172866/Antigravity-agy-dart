package outline

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"agy-dart/internal/utf8cap"
)

// --- Python decorator metadata ---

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

func isPyFStringPrefix(line string, quoteIdx int) bool {
	k := quoteIdx - 1
	for k >= 0 && ((line[k] >= 'a' && line[k] <= 'z') || (line[k] >= 'A' && line[k] <= 'Z')) {
		k--
	}
	if k >= 0 && ((line[k] >= '0' && line[k] <= '9') || line[k] == '_') {
		return false
	}
	p := strings.ToLower(line[k+1 : quoteIdx])
	return p == "f" || p == "fr" || p == "rf"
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
	pyDottedIdentRE = regexp.MustCompile(`^[A-Za-z_]\w*(?:\.[A-Za-z_]\w*)*$`)
	pyPathKwRE      = regexp.MustCompile(`^(?:path|rule)\s*=\s*([\s\S]+)$`)
	pyMethodsKwRE   = regexp.MustCompile(`^methods\s*=\s*([\[\(\{][\s\S]*[\]\)\}])$`)
	pyKwArgPrefixRE = regexp.MustCompile(`^[A-Za-z_]\w*\s*=`)
	pyAlphaRE       = regexp.MustCompile(`^[A-Za-z]+$`)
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

// --- SQL (.sql) ---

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
	sqlCreateRE       = regexp.MustCompile(`(?i)^CREATE\s+(?:(?:OR\s+REPLACE|GLOBAL|LOCAL|TEMP(?:ORARY)?|UNLOGGED|EXTERNAL|VIRTUAL|MATERIALIZED|UNIQUE|FULLTEXT|SPATIAL|CLUSTERED|NONCLUSTERED|TRANSIENT|SECURE)\s+)*(TABLE|VIEW|INDEX|FUNCTION|PROCEDURE|TRIGGER|TYPE|SCHEMA|SEQUENCE)\b\s*(.*)$`)
	sqlAlterRE        = regexp.MustCompile(`(?i)^ALTER\s+(?:FOREIGN\s+)?TABLE\b\s*(.*)$`)
	sqlConcRE         = regexp.MustCompile(`(?i)^CONCURRENTLY\b\s*`)
	sqlIfNotExistsRE  = regexp.MustCompile(`(?i)^IF\s+NOT\s+EXISTS\b\s*`)
	sqlIfExistsRE     = regexp.MustCompile(`(?i)^IF\s+EXISTS\b\s*`)
	sqlOnlyRE         = regexp.MustCompile(`(?i)^ONLY\b\s*`)
	sqlAuthRE         = regexp.MustCompile(`(?i)^AUTHORIZATION\b\s*`)
	sqlOnPrefixRE     = regexp.MustCompile(`(?i)^ON\b\s+`)
	sqlDollarTagRE    = regexp.MustCompile(`^\$(?:[A-Za-z_]\w*)?\$`)
	sqlAfterGoRE      = regexp.MustCompile(`^\s*(?:--.*)?$`)
	sqlBeginTxTailRE  = regexp.MustCompile(`(?i)^\s*(?:TRANSACTION\b|WORK\b)?\s*;`)
	sqlEndCaseTailRE  = regexp.MustCompile(`(?i)^\s+CASE\b`)
	sqlEndBlockTailRE = regexp.MustCompile(`(?i)^\s+(?:IF|LOOP|WHILE|REPEAT)\b`)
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

	sliceBounded := func(s string, maxChars int) string {
		if len(s) <= maxChars {
			return s
		}
		return s[:maxChars]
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
					win[0] = sliceBounded(line[col:], maxSQLHeaderLineChars)
					for k := 1; k <= 3; k++ {
						if i+k < len(lines) {
							win[k] = sliceBounded(lines[i+k], maxSQLHeaderLineChars)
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

// --- Protocol Buffers (.proto) ---

var (
	protoPkgRE   = regexp.MustCompile(`^\s*package\s+([A-Za-z_][\w.]*)\s*;`)
	protoBlockRE = regexp.MustCompile(`^\s*(message|service|enum|oneof|extend)\s+(\.?[A-Za-z_][\w.]*)(.*)$`)
	protoRPCRE   = regexp.MustCompile(`^\s*rpc\s+([A-Za-z_]\w*)\s*\(`)
	protoCmtRE   = regexp.MustCompile(`/\*[\s\S]*?\*/`)
	protoLineRE  = regexp.MustCompile(`//.*$`)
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

// --- GraphQL (.graphql, .gql, .graphqls) ---

var (
	gqlNamedTypeRE = regexp.MustCompile(`^(?:extend\s+)?(type|input|interface|enum|union|scalar)\s+([A-Za-z_]\w*)\b`)
	gqlDirectiveRE = regexp.MustCompile(`^directive\s+(@[A-Za-z_]\w*)\b`)
	gqlSchemaRE    = regexp.MustCompile(`^(?:extend\s+)?schema\b(?:\s*@|\s*\{|\s*$)`)
	gqlFragmentRE  = regexp.MustCompile(`^fragment\s+([A-Za-z_]\w*)\s+on\s+[A-Za-z_]\w*`)
	gqlOpRE        = regexp.MustCompile(`^(query|mutation|subscription)\b(?:\s+([A-Za-z_]\w*))?\s*(?:[\({@]|$)`)
	gqlTopDefRE    = regexp.MustCompile(`^(?:extend\s+)?(?:type|input|interface|enum|union|scalar|directive|schema|fragment|query|mutation|subscription)\b`)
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

// --- Terraform / HCL (.tf, .tfvars, .hcl) ---

type hclState struct {
	inBlockComment   bool
	inString         bool
	interpBraceStack []int
	heredocDelim     string
	heredocIndented  bool
}

var (
	hclHeredocRE  = regexp.MustCompile(`^<<(-?)([A-Za-z0-9_][A-Za-z0-9_-]*)(?:\s*(?:#|//|$))`)
	hclTwoLabelRE = regexp.MustCompile(`^(resource|data)\s+(?:"([^"]+)"|([A-Za-z_][\w-]*))\s+(?:"([^"]+)"|([A-Za-z_][\w-]*))\s*\{`)
	hclOneLabelRE = regexp.MustCompile(`^(variable|output|module|provider|check)\s+(?:"([^"]+)"|([A-Za-z_][\w-]*))\s*\{`)
	hclZeroLblRE  = regexp.MustCompile(`^(locals|terraform|moved|import)\s*\{`)
	hclAssignRE   = regexp.MustCompile(`^([A-Za-z_][\w-]*)\s*=`)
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

// --- Dockerfile / Containerfile ---

var (
	dfEscapeRE  = regexp.MustCompile(`(?i)^#\s*escape\s*=\s*([\\` + "`" + `])\s*$`)
	dfHeredocRE = regexp.MustCompile(`^(-?)[ \t]*(?:'([A-Za-z0-9_][A-Za-z0-9_-]*)'|"([A-Za-z0-9_][A-Za-z0-9_-]*)"|([A-Za-z0-9_][A-Za-z0-9_-]*))(?:\s|$|;|&|\||>|<|\))`)
	dfInstrRE   = regexp.MustCompile(`^([A-Za-z]+)\s+(.*)$`)
	dfFromRE    = regexp.MustCompile(`(?i)^(\S+)(?:\s+AS\s+([A-Za-z0-9_.-]+))?`)
	dfArgIdent  = regexp.MustCompile(`^[A-Za-z_]\w*$`)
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

// --- Shell (.sh, .bash, .zsh) ---

type shellScanState struct {
	inSingle bool
	inDouble bool
	heredocs []struct {
		delim    string
		indented bool
	}
}

var (
	shellHeredocRE  = regexp.MustCompile(`^<<(-?)\s*(?:'([^']+)'|"([^"]+)"|\\?([A-Za-z_][\w-]*))`)
	shellSameFnRE   = regexp.MustCompile(`^[ \t]*(?:function\s+([A-Za-z_][\w.:-]*)(?:\s*\(\s*\))?|([A-Za-z_][\w.:-]*)\s*\(\s*\))\s*([{(])`)
	shellHeaderFnRE = regexp.MustCompile(`^[ \t]*(?:function\s+([A-Za-z_][\w.:-]*)(?:\s*\(\s*\))?|([A-Za-z_][\w.:-]*)\s*\(\s*\))\s*$`)
	shellSigParenRE = regexp.MustCompile(`\(\s*\)`)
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
				delim := hm[2]
				if delim == "" {
					delim = hm[3]
				}
				if delim == "" {
					delim = hm[4]
				}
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
			fnName := m[1]
			if fnName == "" {
				fnName = m[2]
			}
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
			fnName := m[1]
			if fnName == "" {
				fnName = m[2]
			}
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

// --- CSS / SCSS / Less / PostCSS ---

var (
	cssAtRuleRE      = regexp.MustCompile(`(?i)^@(layer|media|keyframes|supports|container|font-face|theme|mixin)\b([^{;]*)`)
	cssTokenBlockRE  = regexp.MustCompile(`^(:root\b|html(?:\[[^\]]+\]|\.[A-Za-z_-][\w-]*)?(?:\s|[,{])|\[data-theme[^\]]*\]|body\b)[^{;]*\{`)
	cssSectionCmtRE  = regexp.MustCompile(`^/\*\s*[=\-*#]*\s*([^*/=][^*/]{1,70}?)\s*[=\-*#]*\s*\*/$`)
	cssSectionTextRE = regexp.MustCompile(`[A-Za-z0-9\x{4e00}-\x{9fff}]`)
	cssRuleLeadRE    = regexp.MustCompile(`^[.#\[a-zA-Z*:]`)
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

// --- HTML / Vue / Svelte / Astro ---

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
	componentLandmarkRE = regexp.MustCompile(`^(?:[A-Z][A-Za-z0-9]*\.)?(?:[A-Z][A-Za-z0-9]*)?(?:Modal|Drawer|Dialog|Panel|Tabs?|View|Page|Form)$`)
	htmlSkipDirectiveRE = regexp.MustCompile(`(?i)^(?:eslint|prettier|istanbul|c8|v8|@ts-)`)
	htmlLandmarkTextRE  = regexp.MustCompile(`[A-Za-z0-9\x{4e00}-\x{9fff}]`)
	astroFenceRE        = regexp.MustCompile(`^---\s*$`)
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

// --- Swift (.swift) ---

var (
	swiftTypeRE = regexp.MustCompile(`^\s*(?:(?:public|private|internal|fileprivate|open|final|indirect|nonisolated|distributed)\s+)*(class|struct|enum|protocol|actor|extension)\s+([A-Za-z_]\w*)`)
	swiftFuncRE = regexp.MustCompile(`^[ \t]*(?:(?:public|private|internal|fileprivate|open|static|class|final|override|mutating|nonmutating|nonisolated|convenience|required|dynamic|@objc|@MainActor)\s+)*(?:func\s+([A-Za-z_]\w*)|(init|deinit|subscript)\b)`)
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
					name := fm[1]
					if name == "" {
						name = fm[2]
					}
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
			name := m[1]
			if name == "" {
				name = m[2]
			}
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
