package security

import (
	"agy-dart/internal/lazyre"
	"strconv"
	"strings"
)

var (
	psScalarOutputAfterRE     = lazyre.New(`(?i)^\s*\.(?:Count|Length|Lines|LongLength)\b`)
	psOuterLimitedPipeAfterRE = lazyre.New(`(?i)^\s*\|\s*(?:head|tail|Select-Object|select\b[^|;\r\n]*-(?:First|Last|Index)|Measure-Object|measure|Group-Object|group|Out-Null|Set-Content|Add-Content|Out-File)\b`)
	psOuterSummaryLimiterRE   = lazyre.New(`(?i)^\s*(?:Measure-Object|measure|Group-Object|group|Select-Object\s+[^|;\r\n]*-(?:First|Last|Index)|select\s+[^|;\r\n]*-(?:First|Last|Index)|Out-Null|Set-Content|Out-File)\b`)
	psBraceCaptureBeforeRE    = lazyre.New(`(?i)(?:^|[;{])\s*\$[A-Za-z_][A-Za-z0-9_]*\s*=\s*(?:\[[^\]]+\])?\s*@?\s*$`)
	psParenCaptureBeforeRE    = lazyre.New(`(?:^|[;{])\s*\$[A-Za-z_][A-Za-z0-9_]*\s*=\s*@?\s*$`)
	psMethodCallBeforeRE      = lazyre.New(`(?:::[A-Za-z_][A-Za-z0-9_]*|\.[A-Za-z_][A-Za-z0-9_]*)\s*\([^()]*$`)
	psMethodOrOpAfterRE       = lazyre.New(`(?i)^\s*(?:\.[A-Za-z_][A-Za-z0-9_]*\s*\(|\[|-(?:c|i)?(?:match|notmatch|like|notlike|eq|ne|contains|in)\b)`)
	psHashEqRE                = lazyre.New(`^\s*=`)
	psHashBareKeyRE           = lazyre.New(`^([A-Za-z0-9_.$:-]+)\s*=`)
	psHashDumpVerbRE          = lazyre.New(`(?i)^(?:cat|type|get-content|gc)$`)
	psHashValLeadRE           = lazyre.New(`(?i)^(?:['"$@({[\d]|-\d|-not\b)`)
	psHashKwLeadRE            = lazyre.New(`(?i)^(?:true|false|null|if|for|foreach|while|switch|try)\b`)
	psHashCmdletLeadRE        = lazyre.New(`^[A-Za-z]+-[A-Za-z]+\b`)
	psBacktickEsc             = map[byte]byte{
		'n': '\n', 'r': '\r', 't': '\t', '0': 0, 'a': '\a', 'b': '\b', 'f': '\f', 'v': '\v',
	}
	psKnownEnv = map[string]bool{
		"tmpdir": true, "temp": true, "tmp": true, "home": true,
		"userprofile": true, "localappdata": true, "appdata": true,
	}
)

// ParsePowerShell lexes and analyzes cmd strictly under PowerShell lexical rules:
// double quotes use backtick (`) escapes (never Bash \"), single quotes use ” escapes,
// unquoted backtick escapes the next char, and cd/Set-Location/sl preserve nested commands.
func ParsePowerShell(cmd string) ShellAnalysis {
	out := ShellAnalysis{Shell: ShellPowerShell, Inspectable: true}
	trimmed := strings.TrimSpace(cmd)
	if trimmed == "" {
		return out
	}

	stmtSc := psScanner{s: trimmed}
	stmts := stmtSc.splitStatements()
	if stmtSc.err != "" {
		out.ParseError, out.Inspectable = stmtSc.err, false
	}

	topSingle := len(stmts) == 1
	for stmtIdx, stmt := range stmts {
		pipeSc := psScanner{s: stmt}
		pipeStages := pipeSc.splitPipes()
		if pipeSc.err != "" && out.ParseError == "" {
			out.ParseError, out.Inspectable = pipeSc.err, false
		}
		n := len(pipeStages)
		for pipeIdx, rawStage := range pipeStages {
			var down []string
			hasDownSummary := false
			if pipeIdx+1 < n {
				down = pipeStages[pipeIdx+1:]
				for _, d := range down {
					if psOuterSummaryLimiterRE.MatchString(strings.TrimSpace(d)) {
						hasDownSummary = true
						break
					}
				}
			}
			stage, stErr := lexPSStage(rawStage, stmtIdx, pipeIdx, n > 1, down, hasDownSummary, topSingle && n == 1)
			if stErr != "" {
				if out.ParseError == "" {
					out.ParseError = stErr
				}
				stage.Inspectable = false
			}
			if !stage.Inspectable {
				out.Inspectable = false
			}
			out.HasDynSubst = out.HasDynSubst || stage.HasDynSubst
			out.Stages = append(out.Stages, stage)
		}
	}
	return out
}

type psScanner struct {
	s   string
	i   int
	err string
}

func (sc *psScanner) setErr(msg string) {
	if sc.err == "" {
		sc.err = msg
	}
}

func (sc *psScanner) skipWS() {
	for sc.i < len(sc.s) && strings.IndexByte(" \t\r\n", sc.s[sc.i]) >= 0 {
		sc.i++
	}
}

// readDblQuote scans a PowerShell double-quoted string starting at sc.s[sc.i] == '"'.
// Only backtick (`) escapes inside double quotes — never backslash (\).
func (sc *psScanner) readDblQuote() (decoded string, nested []NestedCmd, insp, dyn, pexp bool) {
	insp = true
	sc.i++ // opening '"'
	var b strings.Builder
	for sc.i < len(sc.s) {
		ch := sc.s[sc.i]
		if ch == '`' {
			if sc.i+1 < len(sc.s) {
				next := sc.s[sc.i+1]
				if rep, ok := psBacktickEsc[next]; ok {
					b.WriteByte(rep)
				} else {
					b.WriteByte(next)
				}
				sc.i += 2
				continue
			}
			b.WriteByte('`')
			sc.i++
			continue
		}
		if ch == '"' {
			sc.i++
			return b.String(), nested, insp, dyn, pexp
		}
		if ch == '$' && sc.i+1 < len(sc.s) && sc.s[sc.i+1] == '(' {
			start := sc.i
			sc.i++
			if inner, ok := sc.readBalanced('(', ')'); ok {
				insp, dyn = false, true
				if inner != "" {
					nested = append(nested, NestedCmd{Command: inner, Shell: ShellPowerShell, FromSubst: true})
				}
				b.WriteString(sc.s[start:sc.i])
				continue
			}
			insp, dyn = false, true
			b.WriteString("$(")
			sc.i++
			continue
		}
		if ch == '$' && sc.i+1 < len(sc.s) && (isIdentChar(sc.s[sc.i+1], true) || sc.s[sc.i+1] == '{') {
			raw, known := sc.readVarRef()
			pexp = true
			if !known {
				insp = false
			}
			b.WriteString(raw)
			continue
		}
		b.WriteByte(ch)
		sc.i++
	}
	sc.setErr("unterminated PowerShell double-quoted string")
	return b.String(), nested, false, dyn, pexp
}

// readSglQuote scans a PowerShell single-quoted string starting at sc.s[sc.i] == '\”.
func (sc *psScanner) readSglQuote() (decoded string, closed bool) {
	sc.i++ // opening '\''
	var b strings.Builder
	for sc.i < len(sc.s) {
		if sc.s[sc.i] == '\'' {
			if sc.i+1 < len(sc.s) && sc.s[sc.i+1] == '\'' {
				b.WriteByte('\'')
				sc.i += 2
				continue
			}
			sc.i++
			return b.String(), true
		}
		b.WriteByte(sc.s[sc.i])
		sc.i++
	}
	sc.setErr("unterminated PowerShell single-quoted string")
	return b.String(), false
}

func (sc *psScanner) readVarRef() (raw string, isKnownEnv bool) {
	start := sc.i
	i := start + 1
	if i >= len(sc.s) {
		sc.i = len(sc.s)
		return sc.s[start:], false
	}
	var name string
	if sc.s[i] == '{' {
		if closeRel := strings.IndexByte(sc.s[i+1:], '}'); closeRel >= 0 {
			name = sc.s[i+1 : i+1+closeRel]
			sc.i = i + 2 + closeRel
		} else {
			name = sc.s[i+1:]
			sc.i = len(sc.s)
		}
	} else {
		j := i
		for j < len(sc.s) && isIdentChar(sc.s[j], false) {
			j++
		}
		if j < len(sc.s) && sc.s[j] == ':' {
			j++
			for j < len(sc.s) && isIdentChar(sc.s[j], false) {
				j++
			}
		}
		name = sc.s[i:j]
		sc.i = j
	}
	low := strings.ToLower(name)
	if strings.HasPrefix(low, "env:") {
		return sc.s[start:sc.i], psKnownEnv[low[4:]]
	}
	return sc.s[start:sc.i], low == "home"
}

// readBalanced scans a balanced open/close group starting at sc.s[sc.i] == open,
// advancing sc.i past the matching close delimiter and returning trimmed inner text.
func (sc *psScanner) readBalanced(open, close byte) (string, bool) {
	start := sc.i
	depth := 0
	for sc.i < len(sc.s) {
		ch := sc.s[sc.i]
		if ch == '"' {
			sc.readDblQuote()
			continue
		}
		if ch == '\'' {
			sc.readSglQuote()
			continue
		}
		if ch == '`' && sc.i+1 < len(sc.s) {
			sc.i += 2
			continue
		}
		if ch == open {
			depth++
		} else if ch == close {
			depth--
			if depth == 0 {
				inner := strings.TrimSpace(sc.s[start+1 : sc.i])
				sc.i++
				return inner, true
			}
		}
		sc.i++
	}
	sc.i = start
	return "", false
}

// skipAtom advances past one quoted string, backtick escape, or balanced ()/{} group.
func (sc *psScanner) skipAtom(reportUnbalanced bool) bool {
	ch := sc.s[sc.i]
	switch ch {
	case '"':
		sc.readDblQuote()
		return true
	case '\'':
		sc.readSglQuote()
		return true
	case '`':
		sc.i += min(2, len(sc.s)-sc.i)
		return true
	case '(', '{':
		closeCh := byte(')')
		if ch == '{' {
			closeCh = '}'
		}
		if _, ok := sc.readBalanced(ch, closeCh); !ok {
			if reportUnbalanced {
				sc.setErr("unbalanced '" + string(ch) + "' in PowerShell")
			}
			sc.i++
		}
		return true
	}
	return false
}

func (sc *psScanner) splitStatements() []string {
	var out []string
	start := 0
	emit := func(end int) {
		if seg := strings.TrimSpace(sc.s[start:end]); seg != "" {
			out = append(out, seg)
		}
	}
	for sc.i < len(sc.s) {
		if sc.skipAtom(true) {
			continue
		}
		ch := sc.s[sc.i]
		if ch == '<' && sc.i+1 < len(sc.s) && sc.s[sc.i+1] == '#' {
			if rel := strings.Index(sc.s[sc.i+2:], "#>"); rel >= 0 {
				sc.i += rel + 4
			} else {
				sc.i = len(sc.s)
			}
			continue
		}
		if ch == '#' && (sc.i == 0 || strings.IndexByte(" \t\r\n;", sc.s[sc.i-1]) >= 0) {
			emit(sc.i)
			if nl := strings.IndexAny(sc.s[sc.i:], "\r\n"); nl >= 0 {
				sc.i += nl + 1
				start = sc.i
				continue
			}
			return out
		}
		if ch == ';' || ch == '\n' || ch == '\r' {
			emit(sc.i)
			if ch == '\r' && sc.i+1 < len(sc.s) && sc.s[sc.i+1] == '\n' {
				sc.i += 2
			} else {
				sc.i++
			}
			start = sc.i
			continue
		}
		if sc.i+1 < len(sc.s) && ((ch == '&' && sc.s[sc.i+1] == '&') || (ch == '|' && sc.s[sc.i+1] == '|')) {
			emit(sc.i)
			sc.i += 2
			start = sc.i
			continue
		}
		sc.i++
	}
	emit(len(sc.s))
	return out
}

func (sc *psScanner) splitPipes() []string {
	var out []string
	start := 0
	for sc.i < len(sc.s) {
		if sc.skipAtom(false) {
			continue
		}
		if sc.s[sc.i] == '|' {
			if sc.i+1 < len(sc.s) && sc.s[sc.i+1] == '|' {
				sc.i += 2
				continue
			}
			if seg := strings.TrimSpace(sc.s[start:sc.i]); seg != "" {
				out = append(out, seg)
			}
			sc.i++
			start = sc.i
			continue
		}
		sc.i++
	}
	if tail := strings.TrimSpace(sc.s[start:]); tail != "" {
		out = append(out, tail)
	}
	return out
}

// readWord scans one PowerShell token until any byte in stopChars (or a redirection at token start).
func (sc *psScanner) readWord(stopChars string, stopRedir bool) (ShellWord, []NestedCmd) {
	tokStart := sc.i
	word := ShellWord{Inspectable: true}
	if sc.i < len(sc.s) && (sc.s[sc.i] == '"' || sc.s[sc.i] == '\'') {
		word.StartsQuote = true
	}
	var b strings.Builder
	var nested []NestedCmd
	for sc.i < len(sc.s) {
		ch := sc.s[sc.i]
		if strings.IndexByte(stopChars, ch) >= 0 {
			break
		}
		if stopRedir && (ch == '>' || (sc.i == tokStart && strings.IndexByte("12*", ch) >= 0 && sc.i+1 < len(sc.s) && sc.s[sc.i+1] == '>')) {
			break
		}
		switch {
		case ch == '"':
			word.Quoted = true
			dec, subN, insp, dyn, pexp := sc.readDblQuote()
			b.WriteString(dec)
			if !insp {
				word.Inspectable = false
			}
			word.HasDynSubst = word.HasDynSubst || dyn
			word.HasParamExp = word.HasParamExp || pexp
			nested = append(nested, subN...)
		case ch == '\'':
			word.Quoted = true
			dec, closed := sc.readSglQuote()
			if !closed {
				word.Inspectable = false
			}
			b.WriteString(dec)
		case ch == '`':
			if sc.i+1 < len(sc.s) {
				next := sc.s[sc.i+1]
				if next == '\r' || next == '\n' {
					sc.i += 2
					if next == '\r' && sc.i < len(sc.s) && sc.s[sc.i] == '\n' {
						sc.i++
					}
					word.Raw, word.Value = sc.s[tokStart:sc.i], b.String()
					return word, nested
				}
				b.WriteByte(next)
				sc.i += 2
			} else {
				b.WriteByte('`')
				sc.i++
			}
		case ch == '$' && sc.i+1 < len(sc.s) && sc.s[sc.i+1] == '(':
			subStart := sc.i
			sc.i++
			if inner, ok := sc.readBalanced('(', ')'); ok {
				word.Inspectable, word.HasDynSubst = false, true
				if inner != "" {
					nested = append(nested, NestedCmd{Command: inner, Shell: ShellPowerShell, FromSubst: true})
				}
				b.WriteString(sc.s[subStart:sc.i])
			} else {
				word.Inspectable, word.HasDynSubst = false, true
				b.WriteByte(ch)
			}
		case ch == '$' && sc.i+1 < len(sc.s) && (isIdentChar(sc.s[sc.i+1], true) || sc.s[sc.i+1] == '{'):
			raw, known := sc.readVarRef()
			word.HasParamExp = true
			if !known {
				word.Inspectable = false
			}
			b.WriteString(raw)
		default:
			b.WriteByte(ch)
			sc.i++
		}
	}
	word.Raw, word.Value = sc.s[tokStart:sc.i], b.String()
	return word, nested
}

func (sc *psScanner) tryReadRedir() (ShellRedir, []NestedCmd, bool) {
	start := sc.i
	fd := ""
	if sc.i+1 < len(sc.s) && strings.IndexByte("12*", sc.s[sc.i]) >= 0 && sc.s[sc.i+1] == '>' {
		fd = sc.s[sc.i : sc.i+1]
		sc.i++
	}
	if sc.i >= len(sc.s) || sc.s[sc.i] != '>' {
		sc.i = start
		return ShellRedir{}, nil, false
	}
	opStart := sc.i
	sc.i++
	if sc.i < len(sc.s) && (sc.s[sc.i] == '>' || sc.s[sc.i] == '&') {
		sc.i++
	}
	op := sc.s[opStart:sc.i]
	for sc.i < len(sc.s) && (sc.s[sc.i] == ' ' || sc.s[sc.i] == '\t') {
		sc.i++
	}
	tw, nested := sc.readWord(" \t\r\n;|", false)
	sr := ShellRedir{
		Op:       op,
		Fd:       fd,
		Target:   tw,
		IsStderr: fd == "2",
		IsStdout: fd != "2" && (op == ">" || op == ">>"),
	}
	return sr, nested, true
}

func lexPSStage(rawStage string, stmtIdx, pipeIdx int, inPipe bool, downstreamPipes []string, hasDownSummary, standalone bool) (ShellStage, string) {
	stage := ShellStage{
		Raw:                    rawStage,
		Shell:                  ShellPowerShell,
		Inspectable:            true,
		InPipeline:             inPipe,
		PipeIndex:              pipeIdx,
		PipeStages:             downstreamPipes,
		HasOuterSummaryLimiter: hasDownSummary,
		Standalone:             standalone,
		StatementIndex:         stmtIdx,
	}
	downstreamTail := ""
	if len(downstreamPipes) > 0 {
		downstreamTail = " | " + strings.Join(downstreamPipes, " | ")
	}

	s := strings.TrimSpace(rawStage)
	if len(s) >= 2 && ((s[0] == '&' && s[1] != '&') || (s[0] == '.' && strings.IndexByte(" \t{", s[1]) >= 0)) {
		stage.HasCallOp = true
		s = strings.TrimLeft(s[1:], " \t\r\n")
	}

	sc := psScanner{s: s}
	for sc.i < len(sc.s) {
		sc.skipWS()
		if sc.i >= len(sc.s) {
			break
		}
		if sc.s[sc.i] == ',' {
			sc.i++
			continue
		}
		if redir, rNested, ok := sc.tryReadRedir(); ok {
			mergeWordIntoStage(&stage, redir.Target, rNested)
			stage.Redirs = append(stage.Redirs, redir)
			continue
		}

		ch := sc.s[sc.i]
		if ch == ')' || ch == '}' {
			stage.Inspectable = false
			sc.setErr("unexpected '" + string(ch) + "' in PowerShell")
			sc.i++
			continue
		}
		// Hashtable `@{...}` or scriptblock `{...}`
		if ch == '{' || (ch == '@' && sc.i+1 < len(sc.s) && sc.s[sc.i+1] == '{') {
			isHash, start := ch == '@', sc.i
			if isHash {
				sc.i++
			}
			if inner, ok := sc.readBalanced('{', '}'); ok {
				ctx := psNestedContext(sc.s[:start], sc.s[sc.i:]+downstreamTail, false, hasDownSummary)
				if inner != "" {
					if isHash {
						if vals, valid := parsePSHashtableEntries(inner); valid {
							for _, rhs := range vals {
								if t := strings.TrimSpace(rhs); t != "" {
									nc := ctx
									nc.Command = t
									stage.Nested = append(stage.Nested, nc)
								}
							}
							continue
						}
					}
					ctx.Command = inner
					stage.Nested = append(stage.Nested, ctx)
				}
				continue
			}
			stage.Inspectable = false
			sc.setErr("unbalanced '{' in PowerShell")
			sc.i = start + 1
			if isHash {
				sc.i++
			}
			continue
		}

		// Subexpression `$(...)`, array subexpression `@(...)`, or grouping `(...)`
		if ch == '(' || ((ch == '$' || ch == '@') && sc.i+1 < len(sc.s) && sc.s[sc.i+1] == '(') {
			pref, start := ch, sc.i
			if pref != '(' {
				sc.i++
			}
			if inner, ok := sc.readBalanced('(', ')'); ok {
				ctx := psNestedContext(sc.s[:start], sc.s[sc.i:]+downstreamTail, true, hasDownSummary)
				ctx.FromSubst = pref == '$'
				if inner != "" {
					ctx.Command = inner
					stage.Nested = append(stage.Nested, ctx)
				}
				if pref != '(' || len(stage.Args) > 0 {
					raw := sc.s[start:sc.i]
					stage.Args = append(stage.Args, ShellWord{Raw: raw, Value: raw, HasDynSubst: true})
					stage.Inspectable, stage.HasDynSubst = false, true
				}
				continue
			}
			stage.Inspectable = false
			if pref != '(' {
				stage.HasDynSubst = true
			}
			sc.setErr("unbalanced '(' in PowerShell")
			sc.i = start + 1
			if pref != '(' {
				sc.i++
			}
			continue
		}

		beforeWord := sc.i
		word, nested := sc.readWord(" \t\r\n,{}()", true)
		if sc.i == beforeWord {
			sc.i++
			continue
		}
		mergeWordIntoStage(&stage, word, nested)
		if word.Raw != "" || word.Quoted {
			stage.Args = append(stage.Args, word)
		}
	}

	// PowerShell cd / Set-Location / sl: always preserve stage.Nested and stage.Inspectable.
	if len(stage.Args) > 0 {
		switch strings.ToLower(stage.Args[0].Value) {
		case "cd", "set-location", "sl":
			stage.IsCD = true
			for _, a := range stage.Args[1:] {
				if a.Value == "" {
					continue
				}
				if !a.StartsQuote {
					low := strings.ToLower(a.Value)
					if low == "/d" || low == "-path" || low == "-literalpath" || low == "-lp" || low == "--" {
						continue
					}
					if strings.HasPrefix(low, "-path:") || strings.HasPrefix(low, "-literalpath:") || strings.HasPrefix(low, "-lp:") {
						if _, val, ok := strings.Cut(a.Value, ":"); ok && val != "" && a.Inspectable {
							stage.CDTarget, stage.CDInspectable = val, true
						}
						break
					}
					if strings.HasPrefix(low, "-") {
						break
					}
				}
				if a.Inspectable && !strings.HasPrefix(a.Value, "-") {
					stage.CDTarget, stage.CDInspectable = a.Value, true
				}
				break
			}
		}
	}
	return stage, sc.err
}

func psNestedContext(before, after string, isParen, hasDownSummary bool) NestedCmd {
	isScalar := psScalarOutputAfterRE.MatchString(after)
	isOuterLimited := psOuterLimitedPipeAfterRE.MatchString(after) && psPipeTailIsBounded(after)
	isCaptured := isScalar || isOuterLimited
	if isParen {
		isCaptured = isCaptured || psParenCaptureBeforeRE.MatchString(before) ||
			psMethodCallBeforeRE.MatchString(before) || psMethodOrOpAfterRE.MatchString(after)
	} else {
		isCaptured = isCaptured || psBraceCaptureBeforeRE.MatchString(before)
	}
	return NestedCmd{
		Shell:                  ShellPowerShell,
		IsScalarOutput:         isScalar,
		IsOuterLimitedPipe:     isOuterLimited,
		IsCapturedExpr:         isCaptured,
		HasOuterSummaryLimiter: hasDownSummary || isOuterLimited,
	}
}

func psPipeTailIsBounded(after string) bool {
	_, rest, ok := strings.Cut(after, "|")
	if !ok {
		return false
	}
	if end := strings.IndexAny(rest, "|;\r\n"); end >= 0 {
		rest = rest[:end]
	}
	fields := strings.Fields(rest)
	if len(fields) == 0 {
		return false
	}
	smallInt := func(v string) bool { n, err := strconv.Atoi(v); return err == nil && n >= 0 && n <= 200 }
	switch strings.ToLower(fields[0]) {
	case "measure-object", "measure", "group-object", "group", "out-null", "set-content", "add-content", "out-file":
		return true
	case "select-object", "select":
		for i := 1; i < len(fields); i++ {
			low := strings.ToLower(fields[i])
			if low == "-first" || low == "-last" {
				return i+1 < len(fields) && smallInt(fields[i+1])
			}
			if strings.HasPrefix(low, "-first:") || strings.HasPrefix(low, "-last:") {
				_, val, _ := strings.Cut(fields[i], ":")
				return smallInt(val)
			}
		}
	case "head", "tail":
		if len(fields) == 1 {
			return true
		}
		for i := 1; i < len(fields); i++ {
			f := fields[i]
			if f == "-n" || f == "--lines" {
				return i+1 < len(fields) && smallInt(fields[i+1])
			}
			if val, ok := strings.CutPrefix(f, "--lines="); ok {
				return smallInt(val)
			}
			if len(f) >= 2 && f[0] == '-' && f[1] >= '0' && f[1] <= '9' {
				return smallInt(f[1:])
			}
		}
	}
	return false
}

func parsePSHashtableEntries(inner string) ([]string, bool) {
	if strings.TrimSpace(inner) == "" {
		return nil, true
	}
	sc := psScanner{s: inner}
	var values []string
	for _, raw := range sc.splitStatements() {
		entry := strings.TrimSpace(raw)
		if entry == "" || strings.HasPrefix(entry, "#") {
			continue
		}
		var keyRaw string
		var eqIdx int
		keyQuoted := entry[0] == '\'' || entry[0] == '"'
		if keyQuoted {
			ks := psScanner{s: entry}
			if entry[0] == '\'' {
				var closed bool
				keyRaw, closed = ks.readSglQuote()
				if !closed {
					return nil, false
				}
			} else {
				keyRaw, _, _, _, _ = ks.readDblQuote()
				if ks.err != "" {
					return nil, false
				}
			}
			rest := entry[ks.i:]
			loc := psHashEqRE.FindStringIndex(rest)
			if loc == nil || (loc[1] < len(rest) && rest[loc[1]] == '=') {
				return nil, false
			}
			eqIdx = ks.i + loc[1]
		} else {
			m := psHashBareKeyRE.FindStringSubmatchIndex(entry)
			if m == nil || (m[1] < len(entry) && entry[m[1]] == '=') {
				return nil, false
			}
			keyRaw, eqIdx = entry[m[2]:m[3]], m[1]
		}
		rhs := strings.TrimSpace(entry[eqIdx:])
		if rhs == "" || (!keyQuoted && psHashDumpVerbRE.MatchString(keyRaw) &&
			!psHashValLeadRE.MatchString(rhs) && !psHashKwLeadRE.MatchString(rhs) && !psHashCmdletLeadRE.MatchString(rhs)) {
			return nil, false
		}
		values = append(values, rhs)
	}
	return values, true
}
