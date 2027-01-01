package security

import (
	"agy-dart/internal/lazyre"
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
)

// ParsePowerShell lexes and analyzes cmd strictly according to PowerShell lexical
// rules: double-quoted strings use backtick (`) escaping (NEVER Bash \" escaping),
// single-quoted strings use ” escaping, unquoted backtick escapes the next character,
// and cd/Set-Location/sl stages ALWAYS preserve and emit nested commands.
func ParsePowerShell(cmd string) ShellAnalysis {
	out := ShellAnalysis{
		Shell:       ShellPowerShell,
		Inspectable: true,
	}
	trimmed := strings.TrimSpace(cmd)
	if trimmed == "" {
		return out
	}

	stmts, parseErr := splitPSStatements(trimmed)
	if parseErr != "" {
		out.ParseError = parseErr
		out.Inspectable = false
	}

	topSingle := len(stmts) == 1
	for stmtIdx, stmt := range stmts {
		pipeStages, pipeErr := splitPSPipeStages(stmt)
		if pipeErr != "" && out.ParseError == "" {
			out.ParseError = pipeErr
			out.Inspectable = false
		}
		n := len(pipeStages)
		for pipeIdx, rawStage := range pipeStages {
			var down []string
			hasDownSummary := false
			if pipeIdx+1 < n {
				down = append(down, pipeStages[pipeIdx+1:]...)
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
			if stage.HasDynSubst {
				out.HasDynSubst = true
			}
			out.Stages = append(out.Stages, stage)
		}
	}

	return out
}

// scanPSDoubleQuoted scans a PowerShell double-quoted string starting at s[start] == '"'.
// ONLY backtick (`) escapes characters inside PowerShell double quotes — NEVER backslash (\).
// Returns end index (one past closing '"'), decoded string, nested commands from $(...),
// whether dynamic substitution or non-known-env variable expansion occurred, and whether closed.
func scanPSDoubleQuoted(s string, start int) (end int, decoded string, nested []NestedCmd, inspectable bool, hasDynSubst bool, hasParamExp bool, closed bool) {
	n := len(s)
	inspectable = true
	var b strings.Builder
	i := start + 1
	for i < n {
		ch := s[i]
		if ch == '`' {
			if i+1 < n {
				next := s[i+1]
				switch next {
				case 'n':
					b.WriteByte('\n')
				case 'r':
					b.WriteByte('\r')
				case 't':
					b.WriteByte('\t')
				case '0':
					b.WriteByte(0)
				case 'a':
					b.WriteByte('\a')
				case 'b':
					b.WriteByte('\b')
				case 'f':
					b.WriteByte('\f')
				case 'v':
					b.WriteByte('\v')
				default:
					b.WriteByte(next)
				}
				i += 2
				continue
			}
			b.WriteByte('`')
			i++
			continue
		}
		if ch == '"' {
			return i + 1, b.String(), nested, inspectable, hasDynSubst, hasParamExp, true
		}
		if ch == '$' && i+1 < n && s[i+1] == '(' {
			closeIdx := findPSBalancedEnd(s, i+1, '(', ')')
			if closeIdx != -1 {
				inner := strings.TrimSpace(s[i+2 : closeIdx-1])
				inspectable = false
				hasDynSubst = true
				if inner != "" {
					nested = append(nested, NestedCmd{
						Command:   inner,
						Shell:     ShellPowerShell,
						FromSubst: true,
					})
				}
				b.WriteString(s[i:closeIdx])
				i = closeIdx
				continue
			}
			inspectable = false
			hasDynSubst = true
		}
		if ch == '$' && i+1 < n && isPSVarStart(s[i+1]) {
			varEnd, varName, isKnownEnv := scanPSVarRef(s, i)
			hasParamExp = true
			if !isKnownEnv {
				inspectable = false
			}
			_ = varName
			b.WriteString(s[i:varEnd])
			i = varEnd
			continue
		}
		b.WriteByte(ch)
		i++
	}
	return n, b.String(), nested, false, hasDynSubst, hasParamExp, false
}

// scanPSSingleQuoted scans a PowerShell single-quoted string starting at s[start] == '\”.
// Only doubled single-quote (”) is an escape.
func scanPSSingleQuoted(s string, start int) (end int, decoded string, closed bool) {
	n := len(s)
	var b strings.Builder
	i := start + 1
	for i < n {
		if s[i] == '\'' {
			if i+1 < n && s[i+1] == '\'' {
				b.WriteByte('\'')
				i += 2
				continue
			}
			return i + 1, b.String(), true
		}
		b.WriteByte(s[i])
		i++
	}
	return n, b.String(), false
}

func isPSVarStart(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b == '_' || b == '{'
}

func scanPSVarRef(s string, start int) (end int, name string, isKnownEnv bool) {
	n := len(s)
	if start+1 >= n || s[start] != '$' {
		return start + 1, "", false
	}
	i := start + 1
	if s[i] == '{' {
		closeIdx := strings.IndexByte(s[i+1:], '}')
		if closeIdx < 0 {
			return n, s[i+1:], false
		}
		rawName := s[i+1 : i+1+closeIdx]
		return i + 1 + closeIdx + 1, rawName, isKnownPSEnvVar(rawName)
	}
	// Handle $env:NAME or $varName
	j := i
	for j < n && ((s[j] >= 'a' && s[j] <= 'z') || (s[j] >= 'A' && s[j] <= 'Z') || (s[j] >= '0' && s[j] <= '9') || s[j] == '_') {
		j++
	}
	if j < n && s[j] == ':' {
		k := j + 1
		for k < n && ((s[k] >= 'a' && s[k] <= 'z') || (s[k] >= 'A' && s[k] <= 'Z') || (s[k] >= '0' && s[k] <= '9') || s[k] == '_') {
			k++
		}
		rawName := s[i:k]
		return k, rawName, isKnownPSEnvVar(rawName)
	}
	rawName := s[i:j]
	return j, rawName, strings.EqualFold(rawName, "HOME")
}

func isKnownPSEnvVar(rawName string) bool {
	lower := strings.ToLower(rawName)
	varName := lower
	if strings.HasPrefix(lower, "env:") {
		varName = lower[4:]
	} else {
		return lower == "home"
	}
	switch varName {
	case "tmpdir", "temp", "tmp", "home", "userprofile", "localappdata", "appdata":
		return true
	}
	return false
}

func findPSBalancedEnd(s string, start int, open, close byte) int {
	depth := 0
	n := len(s)
	for i := start; i < n; {
		ch := s[i]
		if ch == '"' {
			end, _, _, _, _, _, _ := scanPSDoubleQuoted(s, i)
			i = end
			continue
		}
		if ch == '\'' {
			end, _, _ := scanPSSingleQuoted(s, i)
			i = end
			continue
		}
		if ch == '`' && i+1 < n {
			i += 2
			continue
		}
		if ch == open {
			depth++
		} else if ch == close {
			depth--
			if depth == 0 {
				return i + 1
			}
		}
		i++
	}
	return -1
}

func splitPSStatements(cmd string) ([]string, string) {
	var stmts []string
	var parseErr string
	start := 0
	n := len(cmd)
	for i := 0; i < n; {
		ch := cmd[i]
		if ch == '"' {
			end, _, _, _, _, _, closed := scanPSDoubleQuoted(cmd, i)
			if !closed && parseErr == "" {
				parseErr = "unterminated PowerShell double-quoted string"
			}
			i = end
			continue
		}
		if ch == '\'' {
			end, _, closed := scanPSSingleQuoted(cmd, i)
			if !closed && parseErr == "" {
				parseErr = "unterminated PowerShell single-quoted string"
			}
			i = end
			continue
		}
		if ch == '`' && i+1 < n {
			i += 2
			continue
		}
		if ch == '<' && i+1 < n && cmd[i+1] == '#' {
			if closeIdx := strings.Index(cmd[i+2:], "#>"); closeIdx >= 0 {
				i = i + 2 + closeIdx + 2
				continue
			}
			i = n
			continue
		}
		if ch == '#' && (i == 0 || cmd[i-1] == ' ' || cmd[i-1] == '\t' || cmd[i-1] == '\n' || cmd[i-1] == '\r' || cmd[i-1] == ';') {
			nl := strings.IndexAny(cmd[i:], "\r\n")
			if nl < 0 {
				if seg := strings.TrimSpace(cmd[start:i]); seg != "" {
					stmts = append(stmts, seg)
				}
				return stmts, parseErr
			}
			if seg := strings.TrimSpace(cmd[start:i]); seg != "" {
				stmts = append(stmts, seg)
			}
			i = i + nl + 1
			start = i
			continue
		}
		if ch == '(' {
			if closeIdx := findPSBalancedEnd(cmd, i, '(', ')'); closeIdx != -1 {
				i = closeIdx
				continue
			}
			if parseErr == "" {
				parseErr = "unbalanced '(' in PowerShell"
			}
			i++
			continue
		}
		if ch == '{' {
			if closeIdx := findPSBalancedEnd(cmd, i, '{', '}'); closeIdx != -1 {
				i = closeIdx
				continue
			}
			if parseErr == "" {
				parseErr = "unbalanced '{' in PowerShell"
			}
			i++
			continue
		}
		if ch == ';' || ch == '\n' || ch == '\r' {
			if seg := strings.TrimSpace(cmd[start:i]); seg != "" {
				stmts = append(stmts, seg)
			}
			if ch == '\r' && i+1 < n && cmd[i+1] == '\n' {
				i += 2
			} else {
				i++
			}
			start = i
			continue
		}
		if i+1 < n && ((ch == '&' && cmd[i+1] == '&') || (ch == '|' && cmd[i+1] == '|')) {
			if seg := strings.TrimSpace(cmd[start:i]); seg != "" {
				stmts = append(stmts, seg)
			}
			i += 2
			start = i
			continue
		}
		i++
	}
	if tail := strings.TrimSpace(cmd[start:]); tail != "" {
		stmts = append(stmts, tail)
	}
	return stmts, parseErr
}

func splitPSPipeStages(stmt string) ([]string, string) {
	var stages []string
	var parseErr string
	start := 0
	n := len(stmt)
	for i := 0; i < n; {
		ch := stmt[i]
		if ch == '"' {
			end, _, _, _, _, _, closed := scanPSDoubleQuoted(stmt, i)
			if !closed && parseErr == "" {
				parseErr = "unterminated PowerShell double-quoted string"
			}
			i = end
			continue
		}
		if ch == '\'' {
			end, _, closed := scanPSSingleQuoted(stmt, i)
			if !closed && parseErr == "" {
				parseErr = "unterminated PowerShell single-quoted string"
			}
			i = end
			continue
		}
		if ch == '`' && i+1 < n {
			i += 2
			continue
		}
		if ch == '(' {
			if closeIdx := findPSBalancedEnd(stmt, i, '(', ')'); closeIdx != -1 {
				i = closeIdx
				continue
			}
			i++
			continue
		}
		if ch == '{' {
			if closeIdx := findPSBalancedEnd(stmt, i, '{', '}'); closeIdx != -1 {
				i = closeIdx
				continue
			}
			i++
			continue
		}
		if ch == '|' {
			if i+1 < n && stmt[i+1] == '|' {
				i += 2
				continue
			}
			if st := strings.TrimSpace(stmt[start:i]); st != "" {
				stages = append(stages, st)
			}
			i++
			start = i
			continue
		}
		i++
	}
	if tail := strings.TrimSpace(stmt[start:]); tail != "" {
		stages = append(stages, tail)
	}
	return stages, parseErr
}

func lexPSStage(rawStage string, stmtIdx, pipeIdx int, inPipe bool, downstreamPipes []string, hasDownSummary bool, standalone bool) (ShellStage, string) {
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
	var parseErr string

	downstreamTail := ""
	if len(downstreamPipes) > 0 {
		downstreamTail = " | " + strings.Join(downstreamPipes, " | ")
	}

	s := strings.TrimSpace(rawStage)
	// Strip leading PowerShell call operator `&` or dot-source operator `.`
	if len(s) >= 2 && s[0] == '&' && s[1] != '&' {
		stage.HasCallOp = true
		s = strings.TrimLeft(s[1:], " \t\r\n")
	} else if len(s) >= 2 && s[0] == '.' && (s[1] == ' ' || s[1] == '\t' || s[1] == '{') {
		stage.HasCallOp = true
		s = strings.TrimLeft(s[1:], " \t\r\n")
	}

	n := len(s)
	i := 0
	for i < n {
		for i < n && (s[i] == ' ' || s[i] == '\t' || s[i] == '\r' || s[i] == '\n') {
			i++
		}
		if i >= n {
			break
		}

		// PowerShell comma separates array elements for arguments (e.g. `Get-Content med.txt,med2.txt`).
		if s[i] == ',' {
			i++
			continue
		}

		// Check PowerShell redirections: 2>&1, 2>file, 2>>file, >file, >>file, 1>file, *>file.
		if redir, redirNested, nextIdx, ok := tryScanPSRedir(s, i); ok {
			if !redir.Target.Inspectable {
				stage.Inspectable = false
			}
			if redir.Target.HasDynSubst {
				stage.HasDynSubst = true
			}
			if len(redirNested) > 0 {
				stage.Nested = append(stage.Nested, redirNested...)
			}
			stage.Redirs = append(stage.Redirs, redir)
			i = nextIdx
			continue
		}

		// Hashtable literal `@{ ... }`
		if s[i] == '@' && i+1 < n && s[i+1] == '{' {
			closeIdx := findPSBalancedEnd(s, i+1, '{', '}')
			if closeIdx != -1 {
				inner := strings.TrimSpace(s[i+2 : closeIdx-1])
				beforeBrace := s[:i]
				afterBrace := s[closeIdx:] + downstreamTail
				nestedCtx := psNestedContext(beforeBrace, afterBrace, false, hasDownSummary)
				if inner != "" {
					if values, valid := parsePSHashtableEntries(inner); valid {
						for _, rhs := range values {
							if trimmed := strings.TrimSpace(rhs); trimmed != "" {
								nc := nestedCtx
								nc.Command = trimmed
								stage.Nested = append(stage.Nested, nc)
							}
						}
					} else {
						nc := nestedCtx
						nc.Command = inner
						stage.Nested = append(stage.Nested, nc)
					}
				}
				i = closeIdx
				continue
			}
			stage.Inspectable = false
			if parseErr == "" {
				parseErr = "unbalanced '@{' in PowerShell"
			}
			i += 2
			continue
		}

		// Scriptblock `{ ... }`
		if s[i] == '{' {
			closeIdx := findPSBalancedEnd(s, i, '{', '}')
			if closeIdx != -1 {
				inner := strings.TrimSpace(s[i+1 : closeIdx-1])
				beforeBrace := s[:i]
				afterBrace := s[closeIdx:] + downstreamTail
				nestedCtx := psNestedContext(beforeBrace, afterBrace, false, hasDownSummary)
				if inner != "" {
					nc := nestedCtx
					nc.Command = inner
					stage.Nested = append(stage.Nested, nc)
				}
				i = closeIdx
				continue
			}
			stage.Inspectable = false
			if parseErr == "" {
				parseErr = "unbalanced '{' in PowerShell"
			}
			i++
			continue
		}

		// Array subexpression `@(...)` or subexpression `$(...)` or grouping `(...)`
		if (s[i] == '$' || s[i] == '@') && i+1 < n && s[i+1] == '(' {
			isDollar := s[i] == '$'
			closeIdx := findPSBalancedEnd(s, i+1, '(', ')')
			if closeIdx != -1 {
				inner := strings.TrimSpace(s[i+2 : closeIdx-1])
				beforeParen := s[:i]
				afterParen := s[closeIdx:] + downstreamTail
				nestedCtx := psNestedContext(beforeParen, afterParen, true, hasDownSummary)
				nestedCtx.FromSubst = isDollar
				if inner != "" {
					nc := nestedCtx
					nc.Command = inner
					stage.Nested = append(stage.Nested, nc)
				}
				word := ShellWord{
					Raw:         s[i:closeIdx],
					Value:       s[i:closeIdx],
					Inspectable: false,
					HasDynSubst: true,
				}
				stage.Args = append(stage.Args, word)
				stage.Inspectable = false
				stage.HasDynSubst = true
				i = closeIdx
				continue
			}
			stage.Inspectable = false
			stage.HasDynSubst = true
			if parseErr == "" {
				parseErr = "unbalanced '$(' in PowerShell"
			}
			i += 2
			continue
		}

		if s[i] == '(' {
			closeIdx := findPSBalancedEnd(s, i, '(', ')')
			if closeIdx != -1 {
				inner := strings.TrimSpace(s[i+1 : closeIdx-1])
				beforeParen := s[:i]
				afterParen := s[closeIdx:] + downstreamTail
				nestedCtx := psNestedContext(beforeParen, afterParen, true, hasDownSummary)
				if inner != "" {
					nc := nestedCtx
					nc.Command = inner
					stage.Nested = append(stage.Nested, nc)
				}
				// If `(...)` appears as an argument to a command (len(stage.Args) > 0),
				// it produces a dynamic runtime argument (e.g. `cd (Get-Content .env)` or `cat (Get-Content .env)`).
				if len(stage.Args) > 0 {
					stage.Args = append(stage.Args, ShellWord{
						Raw:         s[i:closeIdx],
						Value:       s[i:closeIdx],
						Inspectable: false,
						HasDynSubst: true,
					})
					stage.Inspectable = false
					stage.HasDynSubst = true
				}
				i = closeIdx
				continue
			}
			stage.Inspectable = false
			if parseErr == "" {
				parseErr = "unbalanced '(' in PowerShell"
			}
			i++
			continue
		}

		// Scan one PowerShell word token.
		tokStart := i
		word := ShellWord{Inspectable: true}
		if s[i] == '"' || s[i] == '\'' {
			word.StartsQuote = true
		}
		var b strings.Builder
		for i < n {
			ch := s[i]
			if ch == ' ' || ch == '\t' || ch == '\r' || ch == '\n' || ch == ',' || ch == '{' || ch == '}' || ch == '(' || ch == ')' {
				break
			}
			if ch == '>' || ((ch == '1' || ch == '2' || ch == '*') && i+1 < n && s[i+1] == '>' && i == tokStart) {
				break
			}
			if ch == '"' {
				word.Quoted = true
				end, dec, nested, insp, dyn, pexp, closed := scanPSDoubleQuoted(s, i)
				if !closed {
					if parseErr == "" {
						parseErr = "unterminated PowerShell double-quoted string"
					}
					insp = false
				}
				b.WriteString(dec)
				if !insp {
					word.Inspectable = false
				}
				if dyn {
					word.HasDynSubst = true
				}
				if pexp {
					word.HasParamExp = true
				}
				if len(nested) > 0 {
					stage.Nested = append(stage.Nested, nested...)
				}
				i = end
				continue
			}
			if ch == '\'' {
				word.Quoted = true
				end, dec, closed := scanPSSingleQuoted(s, i)
				if !closed {
					if parseErr == "" {
						parseErr = "unterminated PowerShell single-quoted string"
					}
					word.Inspectable = false
				}
				b.WriteString(dec)
				i = end
				continue
			}
			if ch == '`' {
				if i+1 < n {
					next := s[i+1]
					if next == '\r' || next == '\n' {
						// Line continuation
						i += 2
						if next == '\r' && i < n && s[i] == '\n' {
							i++
						}
						break
					}
					b.WriteByte(next)
					i += 2
					continue
				}
				b.WriteByte('`')
				i++
				continue
			}
			if ch == '$' && i+1 < n && s[i+1] == '(' {
				closeIdx := findPSBalancedEnd(s, i+1, '(', ')')
				if closeIdx != -1 {
					inner := strings.TrimSpace(s[i+2 : closeIdx-1])
					word.Inspectable = false
					word.HasDynSubst = true
					if inner != "" {
						stage.Nested = append(stage.Nested, NestedCmd{
							Command:   inner,
							Shell:     ShellPowerShell,
							FromSubst: true,
						})
					}
					b.WriteString(s[i:closeIdx])
					i = closeIdx
					continue
				}
				word.Inspectable = false
				word.HasDynSubst = true
				b.WriteByte(ch)
				i++
				continue
			}
			if ch == '$' && i+1 < n && isPSVarStart(s[i+1]) {
				varEnd, _, isKnownEnv := scanPSVarRef(s, i)
				word.HasParamExp = true
				if !isKnownEnv {
					word.Inspectable = false
				}
				b.WriteString(s[i:varEnd])
				i = varEnd
				continue
			}
			b.WriteByte(ch)
			i++
		}

		word.Raw = s[tokStart:i]
		word.Value = b.String()
		if !word.Inspectable {
			stage.Inspectable = false
		}
		if word.HasDynSubst {
			stage.HasDynSubst = true
		}
		if word.Raw != "" || word.Quoted {
			stage.Args = append(stage.Args, word)
		}
	}

	// PowerShell cd / Set-Location / sl handling:
	// ALWAYS preserve stage.Nested and stage.Inspectable (NEVER drop nested commands!).
	if len(stage.Args) > 0 {
		lowVerb := strings.ToLower(stage.Args[0].Value)
		if lowVerb == "cd" || lowVerb == "set-location" || lowVerb == "sl" {
			stage.IsCD = true
			for idx := 1; idx < len(stage.Args); idx++ {
				a := stage.Args[idx]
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
							stage.CDTarget = val
							stage.CDInspectable = true
						}
						break
					}
					if strings.HasPrefix(low, "-") {
						break
					}
				}
				if a.Inspectable && !strings.HasPrefix(a.Value, "-") {
					stage.CDTarget = a.Value
					stage.CDInspectable = true
				}
				break
			}
		}
	}

	return stage, parseErr
}

func psNestedContext(before, after string, isParen, hasDownSummary bool) NestedCmd {
	isScalar := psScalarOutputAfterRE.MatchString(after)
	// Do not mark unbounded `| head -n 999999` or `| Select-Object -Skip 0` as limited;
	// only mark IsOuterLimitedPipe when the regex matches AND the numeric limiter is bounded
	// (further validated by the caller via downstream pipe inspection).
	isOuterLimited := psOuterLimitedPipeAfterRE.MatchString(after) && psPipeTailIsBounded(after)
	isCaptured := isScalar || isOuterLimited
	if isParen {
		isCaptured = isCaptured ||
			psParenCaptureBeforeRE.MatchString(before) ||
			psMethodCallBeforeRE.MatchString(before) ||
			psMethodOrOpAfterRE.MatchString(after)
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
	// Extract the first pipe stage right after `|`.
	idx := strings.IndexByte(after, '|')
	if idx < 0 {
		return false
	}
	rest := strings.TrimSpace(after[idx+1:])
	if end := strings.IndexAny(rest, "|;\r\n"); end >= 0 {
		rest = strings.TrimSpace(rest[:end])
	}
	fields := strings.Fields(rest)
	if len(fields) == 0 {
		return false
	}
	verb := strings.ToLower(fields[0])
	switch verb {
	case "measure-object", "measure", "group-object", "group", "out-null", "set-content", "add-content", "out-file":
		return true
	case "select-object", "select":
		for i := 1; i < len(fields); i++ {
			low := strings.ToLower(fields[i])
			if low == "-first" || low == "-last" {
				if i+1 < len(fields) && isSmallNonNegInt(fields[i+1], 200) {
					return true
				}
				return false
			}
			if strings.HasPrefix(low, "-first:") || strings.HasPrefix(low, "-last:") {
				_, val, _ := strings.Cut(fields[i], ":")
				return isSmallNonNegInt(val, 200)
			}
		}
		return false
	case "head", "tail":
		if len(fields) == 1 {
			return true
		}
		for i := 1; i < len(fields); i++ {
			f := fields[i]
			if f == "-n" || f == "--lines" {
				if i+1 < len(fields) {
					return isSmallNonNegInt(fields[i+1], 200)
				}
				return false
			}
			if strings.HasPrefix(f, "--lines=") {
				return isSmallNonNegInt(strings.TrimPrefix(f, "--lines="), 200)
			}
			if len(f) >= 2 && f[0] == '-' && f[1] >= '0' && f[1] <= '9' {
				return isSmallNonNegInt(f[1:], 200)
			}
		}
		return false
	}
	return false
}

func isSmallNonNegInt(s string, maxVal int) bool {
	if s == "" {
		return false
	}
	n := 0
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
		n = n*10 + int(s[i]-'0')
		if n > maxVal {
			return false
		}
	}
	return true
}

func tryScanPSRedir(s string, start int) (ShellRedir, []NestedCmd, int, bool) {
	n := len(s)
	i := start
	fd := ""
	if i < n && (s[i] == '1' || s[i] == '2' || s[i] == '*') && i+1 < n && s[i+1] == '>' {
		fd = s[i : i+1]
		i++
	}
	if i >= n || s[i] != '>' {
		return ShellRedir{}, nil, start, false
	}
	opStart := i
	i++
	if i < n && (s[i] == '>' || s[i] == '&') {
		i++
	}
	op := s[opStart:i]
	sr := ShellRedir{Op: op, Fd: fd}

	// Skip whitespace before target.
	for i < n && (s[i] == ' ' || s[i] == '\t') {
		i++
	}
	targetStart := i
	var b strings.Builder
	var nested []NestedCmd
	tw := ShellWord{Inspectable: true}
	if i < n && (s[i] == '"' || s[i] == '\'') {
		tw.StartsQuote = true
	}
	for i < n && s[i] != ' ' && s[i] != '\t' && s[i] != '\r' && s[i] != '\n' && s[i] != ';' && s[i] != '|' {
		if s[i] == '"' {
			tw.Quoted = true
			end, dec, subNested, insp, dyn, pexp, closed := scanPSDoubleQuoted(s, i)
			b.WriteString(dec)
			if !insp || !closed {
				tw.Inspectable = false
			}
			if dyn {
				tw.HasDynSubst = true
			}
			if pexp {
				tw.HasParamExp = true
			}
			if len(subNested) > 0 {
				nested = append(nested, subNested...)
			}
			i = end
			continue
		}
		if s[i] == '\'' {
			tw.Quoted = true
			end, dec, closed := scanPSSingleQuoted(s, i)
			b.WriteString(dec)
			if !closed {
				tw.Inspectable = false
			}
			i = end
			continue
		}
		if s[i] == '`' && i+1 < n {
			b.WriteByte(s[i+1])
			i += 2
			continue
		}
		b.WriteByte(s[i])
		i++
	}
	tw.Raw = s[targetStart:i]
	tw.Value = b.String()
	sr.Target = tw

	if fd == "2" {
		sr.IsStderr = true
	} else if op == ">" || op == ">>" {
		sr.IsStdout = true
	}
	return sr, nested, i, true
}

func parsePSHashtableEntries(inner string) ([]string, bool) {
	if strings.TrimSpace(inner) == "" {
		return nil, true
	}
	rawEntries, _ := splitPSStatements(inner)
	var values []string
	for _, rawEntry := range rawEntries {
		entry := strings.TrimSpace(rawEntry)
		if entry == "" || strings.HasPrefix(entry, "#") {
			continue
		}
		eqIdx := -1
		keyWasQuoted := false
		keyRaw := ""
		switch entry[0] {
		case '\'':
			endQ, dec, closed := scanPSSingleQuoted(entry, 0)
			if !closed {
				return nil, false
			}
			keyWasQuoted = true
			keyRaw = dec
			rest := entry[endQ:]
			loc := psHashEqRE.FindStringIndex(rest)
			if loc == nil || (loc[1] < len(rest) && rest[loc[1]] == '=') {
				return nil, false
			}
			eqIdx = endQ + loc[1]
		case '"':
			endQ, dec, _, _, _, _, closed := scanPSDoubleQuoted(entry, 0)
			if !closed {
				return nil, false
			}
			keyWasQuoted = true
			keyRaw = dec
			rest := entry[endQ:]
			loc := psHashEqRE.FindStringIndex(rest)
			if loc == nil || (loc[1] < len(rest) && rest[loc[1]] == '=') {
				return nil, false
			}
			eqIdx = endQ + loc[1]
		default:
			m := psHashBareKeyRE.FindStringSubmatchIndex(entry)
			if m == nil || (m[1] < len(entry) && entry[m[1]] == '=') {
				return nil, false
			}
			keyRaw = entry[m[2]:m[3]]
			eqIdx = m[1]
		}
		rhs := strings.TrimSpace(entry[eqIdx:])
		if rhs == "" {
			return nil, false
		}
		if !keyWasQuoted &&
			psHashDumpVerbRE.MatchString(keyRaw) &&
			!psHashValLeadRE.MatchString(rhs) &&
			!psHashKwLeadRE.MatchString(rhs) &&
			!psHashCmdletLeadRE.MatchString(rhs) {
			return nil, false
		}
		values = append(values, rhs)
	}
	return values, true
}
