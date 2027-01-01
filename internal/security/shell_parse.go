package security

import (
	"bytes"
	"strconv"
	"strings"
	"unicode/utf8"

	"mvdan.cc/sh/v3/syntax"
)

const (
	maxASTWalkDepth = 64
	maxASTNodes     = 2048
)

// ShellWord represents a single word/argument in a parsed shell stage.
type ShellWord struct {
	Raw         string // Best-effort original source slice
	Value       string // Decoded literal value (best-effort when !Inspectable)
	Quoted      bool   // True if any part was quoted
	StartsQuote bool   // True if the word started with a quote delimiter
	Inspectable bool   // False if word contains CmdSubst, ProcSubst, ANSI-C, dynamic expansion, or parse error
	HasDynSubst bool   // True if word contains CmdSubst ($(...), `...`) or ProcSubst (<(...), >(...))
	HasANSIC    bool   // True if word contains Bash ANSI-C $'...' quoting
	HasParamExp bool   // True if word contains parameter expansion ($var, ${var})
}

// ShellRedir represents an I/O redirection attached to a shell stage.
type ShellRedir struct {
	Op          string
	Fd          string
	Target      ShellWord
	IsStdout    bool
	IsStderr    bool
	IsInputFile bool
}

// NestedCmd represents a nested command extracted from a subshell, scriptblock,
// command/process substitution, or subexpression.
type NestedCmd struct {
	Command                string
	Shell                  Shell
	IsScalarOutput         bool
	IsOuterLimitedPipe     bool
	IsCapturedExpr         bool
	HasOuterSummaryLimiter bool
	FromSubst              bool
}

// ShellStage represents one command invocation in a statement or pipeline.
type ShellStage struct {
	Raw                    string
	Shell                  Shell
	Args                   []ShellWord
	Assigns                []string
	Redirs                 []ShellRedir
	Inspectable            bool
	HasDynSubst            bool
	HasANSIC               bool
	HasCallOp              bool
	InPipeline             bool
	PipeIndex              int
	PipeStages             []string
	HasOuterSummaryLimiter bool
	Standalone             bool
	StatementIndex         int
	Nested                 []NestedCmd
	IsCD                   bool
	CDTarget               string
	CDInspectable          bool
}

// ShellAnalysis is the structured output of AnalyzeShell.
type ShellAnalysis struct {
	Shell       Shell
	Stages      []ShellStage
	Inspectable bool
	ParseError  string
	HasDynSubst bool
	HasANSIC    bool
}

// AnalyzeShell parses cmd using either mvdan.cc/sh/v3/syntax (Bash/POSIX) or
// the dedicated PowerShell lexer. When hint is ShellAuto, the dialect is
// detected cleanly so PowerShell and Bash lexical rules never bleed together.
func AnalyzeShell(cmd string, hint Shell) ShellAnalysis {
	trimmed := strings.TrimSpace(cmd)
	if trimmed == "" {
		sh := hint
		if sh == ShellAuto {
			sh = ShellPosix
		}
		return ShellAnalysis{Shell: sh, Inspectable: true}
	}

	chosen := hint
	if chosen == ShellAuto || chosen == ShellCmd {
		chosen = DetectShellKind(trimmed)
	}

	if chosen == ShellPowerShell {
		return ParsePowerShell(trimmed)
	}

	res := ParseBash(trimmed)
	// If auto-detected as POSIX and Bash syntax failed (without unambiguous Bash-only
	// syntax), retry with PowerShell only if PowerShell parses cleanly (e.g. Windows
	// backtick/trailing-backslash quotes).
	if hint == ShellAuto && res.ParseError != "" && !hasUnambiguousBashSyntax(trimmed) {
		psRes := ParsePowerShell(trimmed)
		if psRes.ParseError == "" && len(psRes.Stages) > 0 {
			return psRes
		}
	}
	return res
}

// DetectShellKind classifies a shell command as ShellPosix or ShellPowerShell.
func DetectShellKind(cmd string) Shell {
	if hasUnambiguousBashSyntax(cmd) {
		return ShellPosix
	}
	if hasPowerShellIndicators(cmd) {
		return ShellPowerShell
	}
	return ShellPosix
}

func hasUnambiguousBashSyntax(cmd string) bool {
	if hasUnquotedBashOperator(cmd) {
		return true
	}
	lower := strings.ToLower(strings.TrimLeft(cmd, " \t\r\n"))
	for _, pref := range []string{
		"time ", "time;", "time\t", "time\n",
		"coproc ", "coproc;", "coproc\t", "coproc\n",
		"env ", "nohup ", "command ", "exec ",
		"bash ", "sh ", "zsh ", "dash ",
	} {
		if strings.HasPrefix(lower, pref) {
			return true
		}
	}
	if lower == "time" || lower == "coproc" || lower == "nohup" {
		return true
	}
	// POSIX leading VAR=val assignment (not PowerShell $var = val).
	if isLeadingPosixAssign(cmd) {
		return true
	}
	return false
}

func isLeadingPosixAssign(s string) bool {
	s = strings.TrimLeft(s, " \t\r\n")
	if len(s) < 2 {
		return false
	}
	if !((s[0] >= 'a' && s[0] <= 'z') || (s[0] >= 'A' && s[0] <= 'Z') || s[0] == '_') {
		return false
	}
	i := 1
	for i < len(s) && ((s[i] >= 'a' && s[i] <= 'z') || (s[i] >= 'A' && s[i] <= 'Z') || (s[i] >= '0' && s[i] <= '9') || s[i] == '_') {
		i++
	}
	return i < len(s) && s[i] == '='
}

// hasUnquotedBashOperator checks for Bash-only constructs outside quotes:
// $'...' (ANSI-C), |& (PipeAll), <( / >( (process substitution), or backslash-escaped
// shell operators (\|, \>, \<).
func hasUnquotedBashOperator(s string) bool {
	n := len(s)
	var q byte
	openQuoteIdx := -1
	for i := 0; i < n; i++ {
		ch := s[i]
		if q == '\'' {
			if ch == '\'' {
				q = 0
			}
			continue
		}
		if q == '"' {
			if ch == '\\' && i+1 < n {
				// Windows drive path ending in \" followed by ;/|/space is PowerShell, not Bash.
				if s[i+1] == '"' && isWindowsTrailingSlashBeforeQuote(s, openQuoteIdx, i) {
					q = 0
					openQuoteIdx = -1
					i++
					continue
				}
				i++
				continue
			}
			if ch == '"' {
				q = 0
				openQuoteIdx = -1
			}
			continue
		}
		switch ch {
		case '\'':
			q = ch
		case '"':
			q = ch
			openQuoteIdx = i
		case '\\':
			if i+1 < n {
				next := s[i+1]
				if next == '|' || next == '>' || next == '<' || next == '&' {
					return true
				}
				i++
			}
		case '$':
			if i+1 < n && s[i+1] == '\'' {
				return true
			}
		case '|':
			if i+1 < n && s[i+1] == '&' {
				return true
			}
		case '<', '>':
			if i+1 < n && s[i+1] == '(' {
				return true
			}
		}
	}
	return false
}

// isWindowsTrailingSlashBeforeQuote reports whether s[bsIdx] is a trailing
// backslash before a closing quote in a standalone Windows path literal like
// "C:\dir\" (where openQuoteIdx is the matching opening quote of this string).
func isWindowsTrailingSlashBeforeQuote(s string, openQuoteIdx, bsIdx int) bool {
	if openQuoteIdx < 0 || bsIdx <= openQuoteIdx+2 || bsIdx+1 >= len(s) || s[bsIdx] != '\\' || s[bsIdx+1] != '"' {
		return false
	}
	// Check what follows the quote: delimiter or EOF strongly indicates closing quote.
	after := bsIdx + 2
	if after < len(s) {
		c := s[after]
		if c != ' ' && c != '\t' && c != ';' && c != '|' && c != '&' && c != '\r' && c != '\n' && c != ')' && c != '}' {
			return false
		}
	}
	inner := s[openQuoteIdx+1 : bsIdx+1]
	return isWinDrivePathPrefix(inner) || strings.HasPrefix(inner, `\\`)
}

func hasPowerShellIndicators(cmd string) bool {
	lower := strings.ToLower(cmd)
	// Explicit PowerShell cmdlets & constructs.
	for _, marker := range []string{
		"get-content", "set-location", "select-object", "select-string",
		"foreach-object", "measure-object", "group-object", "where-object",
		"get-childitem", "write-output", "write-host", "out-null", "out-file",
		"set-content", "add-content", "invoke-expression",
		"$env:", "${env:", "@{", "$true", "$false", "$null", "$_",
		").count", ").length", ").lines", ").longlength",
		"-totalcount", "-literalpath", "-erroraction",
	} {
		if strings.Contains(lower, marker) {
			return true
		}
	}

	// Leading `&` or `.` call operator: `& { ... }`, `. { ... }`, `& gc ...`, `& "C:\..."`.
	trimmed := strings.TrimLeft(cmd, " \t\r\n")
	if len(trimmed) >= 2 && (trimmed[0] == '&' || trimmed[0] == '.') {
		rest := strings.TrimLeft(trimmed[1:], " \t")
		if rest != "" {
			if trimmed[0] == '&' && trimmed[1] != '&' {
				return true
			}
			if trimmed[0] == '.' && (rest[0] == '{' || (trimmed[1] == ' ' && strings.HasPrefix(rest, "{"))) {
				return true
			}
		}
	}

	// Leading `sl ` (PowerShell Set-Location alias).
	if strings.HasPrefix(lower, "sl ") || strings.HasPrefix(lower, "sl\t") {
		return true
	}

	// PowerShell control flow: `if ($...) {`, `foreach ($...) {`, `while ($...) {`, `switch (...) {`.
	for _, kw := range []string{"if (", "if(", "foreach (", "foreach(", "while ($", "while($", "switch (", "switch("} {
		if strings.Contains(lower, kw) && strings.ContainsRune(cmd, '{') {
			return true
		}
	}

	// PowerShell parameter flags on cat/gc/type (e.g. -Head 20, -First 10, -Last 10, -Tail 10, -Path).
	for _, flag := range []string{" -head ", " -first ", " -last ", " -tail ", " -path ", " -path:", " -lp "} {
		if strings.Contains(lower, flag) {
			return true
		}
	}

	// PowerShell backtick escapes (`" inside double quotes, or odd/unpaired unquoted backtick like `my` file.txt`).
	if hasPowerShellBacktickOrWinQuote(cmd) {
		return true
	}

	// PowerShell array comma in `cat a,b` or `gc a,b`.
	if strings.HasPrefix(lower, "gc ") || strings.HasPrefix(lower, "gc\t") {
		return true
	}

	return false
}

func hasPowerShellBacktickOrWinQuote(cmd string) bool {
	n := len(cmd)
	var q byte
	openQuoteIdx := -1
	inDblBacktick := false
	unquotedBackticks := 0
	for i := 0; i < n; i++ {
		ch := cmd[i]
		if q == '\'' {
			if ch == '\'' {
				if i+1 < n && cmd[i+1] == '\'' {
					i++
					continue
				}
				q = 0
			}
			continue
		}
		if q == '"' {
			if inDblBacktick {
				if ch == '\\' && i+1 < n {
					i++
					continue
				}
				if ch == '`' {
					inDblBacktick = false
				}
				continue
			}
			if ch == '\\' && i+1 < n {
				if cmd[i+1] == '"' && isWindowsTrailingSlashBeforeQuote(cmd, openQuoteIdx, i) {
					return true
				}
				i++
				continue
			}
			if ch == '`' && i+1 < n {
				// If another backtick closes before the end of this double-quoted string,
				// treat it as a paired Bash command substitution (e.g. "`cat .env`"),
				// NOT a PowerShell backtick escape.
				if hasClosingBacktickBeforeDblQuote(cmd, i+1) {
					inDblBacktick = true
					continue
				}
				if cmd[i+1] == '"' || cmd[i+1] == '`' || cmd[i+1] == '$' {
					return true
				}
			}
			if ch == '"' {
				q = 0
				openQuoteIdx = -1
			}
			continue
		}
		switch ch {
		case '\'':
			q = ch
		case '"':
			q = ch
			openQuoteIdx = i
		case '\\':
			if i+1 < n {
				i++
			}
		case '`':
			unquotedBackticks++
			if i+1 < n && (cmd[i+1] == ' ' || cmd[i+1] == '\t') {
				return true
			}
		}
	}
	return unquotedBackticks%2 == 1
}

func hasClosingBacktickBeforeDblQuote(s string, start int) bool {
	for k := start; k < len(s); k++ {
		if s[k] == '\\' && k+1 < len(s) {
			k++
			continue
		}
		if s[k] == '`' {
			return true
		}
		if s[k] == '"' {
			return false
		}
	}
	return false
}

// ParseBash parses cmd as Bash/POSIX using mvdan.cc/sh/v3/syntax.
// Every AST pointer is nil-checked so bare `time;`, `coproc;`, or error-recovered
// trees never panic.
func ParseBash(cmd string) ShellAnalysis {
	out := ShellAnalysis{
		Shell:       ShellPosix,
		Inspectable: true,
	}
	trimmed := strings.TrimSpace(cmd)
	if trimmed == "" {
		return out
	}

	p := syntax.NewParser(syntax.Variant(syntax.LangBash))
	file, err := p.Parse(strings.NewReader(trimmed), "")
	if err != nil {
		out.ParseError = err.Error()
		out.Inspectable = false
		recP := syntax.NewParser(syntax.Variant(syntax.LangBash), syntax.RecoverErrors(16))
		if recFile, _ := recP.Parse(strings.NewReader(trimmed), ""); recFile != nil && len(recFile.Stmts) > 0 {
			file = recFile
		}
	}

	w := &bashWalker{
		src: trimmed,
		out: &out,
	}
	if file != nil {
		topSingle := len(file.Stmts) == 1
		for _, st := range file.Stmts {
			if st == nil {
				continue
			}
			w.walkStmt(st, nil, topSingle, 0)
			w.stmtSeq++
		}
	}

	// If Bash errored on a leading construct (e.g. `coproc; cat .env`) and
	// RecoverErrors dropped trailing statements, salvage semicolon/newline-separated
	// chunks so subsequent commands like `cat .env` are still exposed.
	if out.ParseError != "" {
		w.salvageOnParseError(trimmed)
	}

	return out
}

type bashWalker struct {
	src     string
	out     *ShellAnalysis
	stmtSeq int
	nodes   int
}

func (w *bashWalker) markUninspectable() {
	w.out.Inspectable = false
}

func (w *bashWalker) rawNode(n syntax.Node) (res string) {
	if n == nil {
		return ""
	}
	defer func() {
		if recover() != nil {
			res = ""
		}
	}()
	start := n.Pos()
	end := n.End()
	if start.IsValid() && end.IsValid() {
		so := start.Offset()
		eo := end.Offset()
		if so <= eo && int(eo) <= len(w.src) {
			return strings.TrimSpace(w.src[so:eo])
		}
	}
	var buf bytes.Buffer
	if err := syntax.NewPrinter(syntax.SingleLine(true)).Print(&buf, n); err == nil {
		return strings.TrimSpace(buf.String())
	}
	return ""
}

func (w *bashWalker) walkStmt(stmt *syntax.Stmt, downstreamPipes []string, standalone bool, depth int) {
	if stmt == nil {
		return
	}
	if depth >= maxASTWalkDepth || w.nodes >= maxASTNodes {
		w.markUninspectable()
		return
	}
	w.nodes++

	// Handle bare redirects with no command (e.g., `< .env` or `$(cat .env) > out`).
	if stmt.Cmd == nil {
		if len(stmt.Redirs) > 0 {
			stage := ShellStage{
				Raw:            w.rawNode(stmt),
				Shell:          ShellPosix,
				Inspectable:    true,
				Standalone:     standalone,
				StatementIndex: w.stmtSeq,
				PipeStages:     downstreamPipes,
			}
			w.collectRedirs(stmt.Redirs, &stage, depth+1)
			w.appendStage(stage)
		}
		return
	}

	switch c := stmt.Cmd.(type) {
	case *syntax.BinaryCmd:
		if c == nil {
			return
		}
		if c.Op == syntax.Pipe || c.Op == syntax.PipeAll {
			stages := flattenBashPipeline(stmt)
			n := len(stages)
			rawStages := make([]string, n)
			for i, ps := range stages {
				rawStages[i] = w.rawNode(ps)
			}
			for i, ps := range stages {
				if ps == nil {
					continue
				}
				var down []string
				if i+1 < n {
					down = append(down, rawStages[i+1:]...)
				}
				if len(downstreamPipes) > 0 {
					down = append(down, downstreamPipes...)
				}
				w.walkPipeStage(ps, i, n > 1, down, standalone && n == 1, depth+1)
			}
			return
		}
		// AndStmt (&&) or OrStmt (||): walk left then right sequentially.
		if c.X != nil {
			w.walkStmt(c.X, nil, false, depth+1)
			w.stmtSeq++
		}
		if c.Y != nil {
			w.walkStmt(c.Y, downstreamPipes, false, depth+1)
		}
		// Also inspect any redirects on the outer BinaryCmd statement.
		if len(stmt.Redirs) > 0 {
			w.emitRedirOnlyStage(stmt, downstreamPipes, depth+1)
		}

	case *syntax.CallExpr:
		w.walkPipeStage(stmt, 0, len(downstreamPipes) > 0, downstreamPipes, standalone, depth+1)

	case *syntax.TimeClause:
		if c == nil {
			return
		}
		if c.Stmt != nil {
			w.walkStmt(c.Stmt, downstreamPipes, standalone, depth+1)
		}
		if len(stmt.Redirs) > 0 {
			w.emitRedirOnlyStage(stmt, downstreamPipes, depth+1)
		}

	case *syntax.CoprocClause:
		if c == nil {
			return
		}
		if c.Name != nil {
			w.inspectStandaloneWord(c.Name, depth+1)
		}
		if c.Stmt != nil {
			w.walkStmt(c.Stmt, downstreamPipes, false, depth+1)
		}
		if len(stmt.Redirs) > 0 {
			w.emitRedirOnlyStage(stmt, downstreamPipes, depth+1)
		}

	case *syntax.Subshell:
		if c == nil {
			return
		}
		for _, sub := range c.Stmts {
			if sub == nil {
				continue
			}
			w.walkStmt(sub, downstreamPipes, false, depth+1)
			w.stmtSeq++
		}
		if len(stmt.Redirs) > 0 {
			w.emitRedirOnlyStage(stmt, downstreamPipes, depth+1)
		}

	case *syntax.Block:
		if c == nil {
			return
		}
		for _, sub := range c.Stmts {
			if sub == nil {
				continue
			}
			w.walkStmt(sub, downstreamPipes, false, depth+1)
			w.stmtSeq++
		}
		if len(stmt.Redirs) > 0 {
			w.emitRedirOnlyStage(stmt, downstreamPipes, depth+1)
		}

	case *syntax.IfClause:
		w.walkIfClause(c, downstreamPipes, depth+1)
		if len(stmt.Redirs) > 0 {
			w.emitRedirOnlyStage(stmt, downstreamPipes, depth+1)
		}

	case *syntax.WhileClause:
		if c == nil {
			return
		}
		for _, s := range c.Cond {
			if s != nil {
				w.walkStmt(s, nil, false, depth+1)
				w.stmtSeq++
			}
		}
		for _, s := range c.Do {
			if s != nil {
				w.walkStmt(s, downstreamPipes, false, depth+1)
				w.stmtSeq++
			}
		}
		if len(stmt.Redirs) > 0 {
			w.emitRedirOnlyStage(stmt, downstreamPipes, depth+1)
		}

	case *syntax.ForClause:
		if c == nil {
			return
		}
		if c.Loop != nil {
			switch loop := c.Loop.(type) {
			case *syntax.WordIter:
				if loop != nil {
					for _, item := range loop.Items {
						w.inspectStandaloneWord(item, depth+1)
					}
				}
			case *syntax.CStyleLoop:
				if loop != nil {
					w.walkSyntaxSubtreeForSubst(loop, depth+1)
				}
			}
		}
		for _, s := range c.Do {
			if s != nil {
				w.walkStmt(s, downstreamPipes, false, depth+1)
				w.stmtSeq++
			}
		}
		if len(stmt.Redirs) > 0 {
			w.emitRedirOnlyStage(stmt, downstreamPipes, depth+1)
		}

	case *syntax.CaseClause:
		if c == nil {
			return
		}
		if c.Word != nil {
			w.inspectStandaloneWord(c.Word, depth+1)
		}
		for _, item := range c.Items {
			if item == nil {
				continue
			}
			for _, pat := range item.Patterns {
				w.inspectStandaloneWord(pat, depth+1)
			}
			for _, s := range item.Stmts {
				if s != nil {
					w.walkStmt(s, downstreamPipes, false, depth+1)
					w.stmtSeq++
				}
			}
		}
		if len(stmt.Redirs) > 0 {
			w.emitRedirOnlyStage(stmt, downstreamPipes, depth+1)
		}

	case *syntax.DeclClause:
		if c == nil {
			return
		}
		stage := ShellStage{
			Raw:            w.rawNode(stmt),
			Shell:          ShellPosix,
			Inspectable:    true,
			StatementIndex: w.stmtSeq,
			PipeStages:     downstreamPipes,
		}
		if c.Variant != nil {
			stage.Args = append(stage.Args, ShellWord{Raw: c.Variant.Value, Value: c.Variant.Value, Inspectable: true})
		}
		for _, a := range c.Assigns {
			w.inspectAssign(a, &stage, depth+1)
		}
		for _, a := range c.Args {
			w.inspectAssign(a, &stage, depth+1)
		}
		w.collectRedirs(stmt.Redirs, &stage, depth+1)
		w.appendStage(stage)

	case *syntax.FuncDecl:
		if c == nil {
			return
		}
		for _, arg := range c.Args {
			w.inspectStandaloneWord(arg, depth+1)
		}
		if c.Body != nil {
			w.walkStmt(c.Body, downstreamPipes, false, depth+1)
		}
		if len(stmt.Redirs) > 0 {
			w.emitRedirOnlyStage(stmt, downstreamPipes, depth+1)
		}

	case *syntax.TestClause:
		if c == nil {
			return
		}
		if c.X != nil {
			w.walkSyntaxSubtreeForSubst(c.X, depth+1)
		}
		if len(stmt.Redirs) > 0 {
			w.emitRedirOnlyStage(stmt, downstreamPipes, depth+1)
		}

	case *syntax.ArithmCmd:
		if c == nil {
			return
		}
		if c.X != nil {
			w.walkSyntaxSubtreeForSubst(c.X, depth+1)
		}
		if len(stmt.Redirs) > 0 {
			w.emitRedirOnlyStage(stmt, downstreamPipes, depth+1)
		}

	case *syntax.LetClause:
		if c == nil {
			return
		}
		for _, expr := range c.Exprs {
			if expr != nil {
				w.walkSyntaxSubtreeForSubst(expr, depth+1)
			}
		}
		if len(stmt.Redirs) > 0 {
			w.emitRedirOnlyStage(stmt, downstreamPipes, depth+1)
		}

	case *syntax.TestDecl:
		if c == nil {
			return
		}
		if c.Description != nil {
			w.inspectStandaloneWord(c.Description, depth+1)
		}
		if c.Body != nil {
			w.walkStmt(c.Body, downstreamPipes, false, depth+1)
		}

	case *syntax.TryClause:
		if c == nil {
			return
		}
		if c.Try != nil {
			for _, s := range c.Try.Stmts {
				if s != nil {
					w.walkStmt(s, downstreamPipes, false, depth+1)
					w.stmtSeq++
				}
			}
		}
		if c.Always != nil {
			for _, s := range c.Always.Stmts {
				if s != nil {
					w.walkStmt(s, downstreamPipes, false, depth+1)
					w.stmtSeq++
				}
			}
		}

	case *syntax.RepeatClause:
		if c == nil {
			return
		}
		if c.Count != nil {
			w.inspectStandaloneWord(c.Count, depth+1)
		}
		for _, s := range c.Do {
			if s != nil {
				w.walkStmt(s, downstreamPipes, false, depth+1)
				w.stmtSeq++
			}
		}

	default:
		w.markUninspectable()
	}
}

func (w *bashWalker) walkIfClause(c *syntax.IfClause, downstreamPipes []string, depth int) {
	if c == nil || depth >= maxASTWalkDepth {
		if depth >= maxASTWalkDepth {
			w.markUninspectable()
		}
		return
	}
	for _, s := range c.Cond {
		if s != nil {
			w.walkStmt(s, nil, false, depth+1)
			w.stmtSeq++
		}
	}
	for _, s := range c.Then {
		if s != nil {
			w.walkStmt(s, downstreamPipes, false, depth+1)
			w.stmtSeq++
		}
	}
	if c.Else != nil {
		w.walkIfClause(c.Else, downstreamPipes, depth+1)
	}
}

func flattenBashPipeline(stmt *syntax.Stmt) []*syntax.Stmt {
	if stmt == nil {
		return nil
	}
	if bc, ok := stmt.Cmd.(*syntax.BinaryCmd); ok && bc != nil && (bc.Op == syntax.Pipe || bc.Op == syntax.PipeAll) {
		var out []*syntax.Stmt
		if bc.X != nil {
			out = append(out, flattenBashPipeline(bc.X)...)
		}
		if bc.Y != nil {
			out = append(out, flattenBashPipeline(bc.Y)...)
		}
		return out
	}
	return []*syntax.Stmt{stmt}
}

func (w *bashWalker) walkPipeStage(stmt *syntax.Stmt, pipeIdx int, inPipe bool, downstreamPipes []string, standalone bool, depth int) {
	if stmt == nil {
		return
	}
	call, ok := stmt.Cmd.(*syntax.CallExpr)
	if !ok || call == nil {
		w.walkStmt(stmt, downstreamPipes, standalone, depth+1)
		return
	}

	stage := ShellStage{
		Raw:            w.rawNode(stmt),
		Shell:          ShellPosix,
		Inspectable:    true,
		InPipeline:     inPipe,
		PipeIndex:      pipeIdx,
		PipeStages:     downstreamPipes,
		Standalone:     standalone,
		StatementIndex: w.stmtSeq,
	}

	for _, a := range call.Assigns {
		w.inspectAssign(a, &stage, depth+1)
	}

	for _, word := range call.Args {
		if word == nil {
			continue
		}
		sw, nested := w.evalWord(word, depth+1)
		stage.Args = append(stage.Args, sw)
		if !sw.Inspectable {
			stage.Inspectable = false
		}
		if sw.HasDynSubst {
			stage.HasDynSubst = true
		}
		if sw.HasANSIC {
			stage.HasANSIC = true
		}
		if len(nested) > 0 {
			stage.Nested = append(stage.Nested, nested...)
		}
	}

	w.collectRedirs(stmt.Redirs, &stage, depth+1)

	// Mark cd stage (still keeping all Nested commands and Inspectable flags!).
	if len(stage.Args) > 0 && strings.EqualFold(stage.Args[0].Value, "cd") {
		stage.IsCD = true
		for i := 1; i < len(stage.Args); i++ {
			a := stage.Args[i]
			if a.Value == "" {
				continue
			}
			if !a.StartsQuote && (a.Value == "--" || a.Value == "-L" || a.Value == "-P" || strings.EqualFold(a.Value, "/d")) {
				continue
			}
			if !a.StartsQuote && strings.HasPrefix(a.Value, "-") {
				break
			}
			if a.Inspectable {
				stage.CDTarget = a.Value
				stage.CDInspectable = true
			}
			break
		}
	}

	w.appendStage(stage)
}

func (w *bashWalker) emitRedirOnlyStage(stmt *syntax.Stmt, downstreamPipes []string, depth int) {
	if stmt == nil || len(stmt.Redirs) == 0 {
		return
	}
	stage := ShellStage{
		Raw:            w.rawNode(stmt),
		Shell:          ShellPosix,
		Inspectable:    true,
		PipeStages:     downstreamPipes,
		StatementIndex: w.stmtSeq,
	}
	w.collectRedirs(stmt.Redirs, &stage, depth+1)
	if !stage.Inspectable || len(stage.Nested) > 0 || len(stage.Redirs) > 0 {
		w.appendStage(stage)
	}
}

func (w *bashWalker) inspectAssign(a *syntax.Assign, stage *ShellStage, depth int) {
	if a == nil {
		return
	}
	raw := w.rawNode(a)
	if raw != "" {
		stage.Assigns = append(stage.Assigns, raw)
	}
	if a.Index != nil {
		w.walkSyntaxSubtreeForSubstInto(a.Index, stage, depth+1)
	}
	if a.Value != nil {
		sw, nested := w.evalWord(a.Value, depth+1)
		if !sw.Inspectable {
			stage.Inspectable = false
		}
		if sw.HasDynSubst {
			stage.HasDynSubst = true
		}
		if sw.HasANSIC {
			stage.HasANSIC = true
		}
		if len(nested) > 0 {
			stage.Nested = append(stage.Nested, nested...)
		}
	}
	if a.Array != nil {
		for _, elem := range a.Array.Elems {
			if elem == nil {
				continue
			}
			if elem.Index != nil {
				w.walkSyntaxSubtreeForSubstInto(elem.Index, stage, depth+1)
			}
			if elem.Value != nil {
				sw, nested := w.evalWord(elem.Value, depth+1)
				if !sw.Inspectable {
					stage.Inspectable = false
				}
				if sw.HasDynSubst {
					stage.HasDynSubst = true
				}
				if sw.HasANSIC {
					stage.HasANSIC = true
				}
				if len(nested) > 0 {
					stage.Nested = append(stage.Nested, nested...)
				}
			}
		}
	}
}

func (w *bashWalker) inspectStandaloneWord(word *syntax.Word, depth int) {
	if word == nil {
		return
	}
	sw, nested := w.evalWord(word, depth+1)
	if !sw.Inspectable || len(nested) > 0 {
		stage := ShellStage{
			Raw:            sw.Raw,
			Shell:          ShellPosix,
			Args:           []ShellWord{sw},
			Inspectable:    sw.Inspectable,
			HasDynSubst:    sw.HasDynSubst,
			HasANSIC:       sw.HasANSIC,
			Nested:         nested,
			StatementIndex: w.stmtSeq,
		}
		w.appendStage(stage)
	}
}

func (w *bashWalker) walkSyntaxSubtreeForSubst(node syntax.Node, depth int) {
	if node == nil || depth >= maxASTWalkDepth {
		return
	}
	stage := ShellStage{
		Raw:            w.rawNode(node),
		Shell:          ShellPosix,
		Inspectable:    true,
		StatementIndex: w.stmtSeq,
	}
	w.walkSyntaxSubtreeForSubstInto(node, &stage, depth+1)
	if !stage.Inspectable || len(stage.Nested) > 0 {
		w.appendStage(stage)
	}
}

func (w *bashWalker) walkSyntaxSubtreeForSubstInto(node syntax.Node, stage *ShellStage, depth int) {
	if node == nil || depth >= maxASTWalkDepth {
		return
	}
	defer func() {
		if recover() != nil {
			stage.Inspectable = false
		}
	}()
	syntax.Walk(node, func(n syntax.Node) bool {
		if n == nil {
			return false
		}
		switch x := n.(type) {
		case *syntax.CmdSubst:
			stage.Inspectable = false
			stage.HasDynSubst = true
			if inner := w.formatStmts(x.Stmts); inner != "" {
				stage.Nested = append(stage.Nested, NestedCmd{Command: inner, Shell: ShellPosix, FromSubst: true})
			}
			return false
		case *syntax.ProcSubst:
			stage.Inspectable = false
			stage.HasDynSubst = true
			if inner := w.formatStmts(x.Stmts); inner != "" {
				stage.Nested = append(stage.Nested, NestedCmd{Command: inner, Shell: ShellPosix, FromSubst: true})
			}
			return false
		case *syntax.SglQuoted:
			if x.Dollar {
				stage.Inspectable = false
				stage.HasANSIC = true
			}
			return false
		}
		return true
	})
}

func (w *bashWalker) collectRedirs(redirs []*syntax.Redirect, stage *ShellStage, depth int) {
	for _, r := range redirs {
		if r == nil {
			continue
		}
		sr := ShellRedir{
			Op: r.Op.String(),
		}
		if r.N != nil {
			sr.Fd = r.N.Value
		}
		if r.Word != nil {
			sw, nested := w.evalWord(r.Word, depth+1)
			sr.Target = sw
			if !sw.Inspectable {
				stage.Inspectable = false
			}
			if sw.HasDynSubst {
				stage.HasDynSubst = true
			}
			if sw.HasANSIC {
				stage.HasANSIC = true
			}
			if len(nested) > 0 {
				stage.Nested = append(stage.Nested, nested...)
			}
		}
		if r.Hdoc != nil {
			sw, nested := w.evalWord(r.Hdoc, depth+1)
			if sw.HasDynSubst {
				stage.Inspectable = false
				stage.HasDynSubst = true
			}
			if len(nested) > 0 {
				stage.Nested = append(stage.Nested, nested...)
			}
		}

		switch r.Op {
		case syntax.RdrIn, syntax.RdrInOut:
			sr.IsInputFile = true
		case syntax.RdrOut, syntax.AppOut, syntax.RdrClob:
			if sr.Fd == "2" {
				sr.IsStderr = true
			} else if sr.Fd == "" || sr.Fd == "1" {
				sr.IsStdout = true
			}
		case syntax.DplOut:
			if sr.Fd == "2" {
				sr.IsStderr = true
			}
		case syntax.RdrAll, syntax.AppAll, syntax.RdrAllClob, syntax.AppAllClob:
			sr.IsStdout = true
		}

		stage.Redirs = append(stage.Redirs, sr)
	}
}

func (w *bashWalker) appendStage(stage ShellStage) {
	if !stage.Inspectable {
		w.out.Inspectable = false
	}
	if stage.HasDynSubst {
		w.out.HasDynSubst = true
	}
	if stage.HasANSIC {
		w.out.HasANSIC = true
	}
	w.out.Stages = append(w.out.Stages, stage)
}

func (w *bashWalker) formatStmts(stmts []*syntax.Stmt) string {
	var parts []string
	for _, s := range stmts {
		if s == nil {
			continue
		}
		if raw := w.rawNode(s); raw != "" {
			parts = append(parts, raw)
		}
	}
	return strings.TrimSpace(strings.Join(parts, "; "))
}

func (w *bashWalker) evalWord(word *syntax.Word, depth int) (ShellWord, []NestedCmd) {
	if word == nil {
		return ShellWord{Inspectable: true}, nil
	}
	sw := ShellWord{
		Raw:         w.rawNode(word),
		Inspectable: true,
	}
	if len(word.Parts) > 0 {
		switch word.Parts[0].(type) {
		case *syntax.SglQuoted, *syntax.DblQuoted:
			sw.StartsQuote = true
		}
	}
	var b strings.Builder
	var nested []NestedCmd

	for _, part := range word.Parts {
		if part == nil {
			continue
		}
		w.evalWordPart(part, false, &b, &sw, &nested, depth)
	}
	sw.Value = b.String()
	return sw, nested
}

func (w *bashWalker) evalWordPart(part syntax.WordPart, inDblQuote bool, b *strings.Builder, sw *ShellWord, nested *[]NestedCmd, depth int) {
	if part == nil {
		return
	}
	switch p := part.(type) {
	case *syntax.Lit:
		if p == nil {
			return
		}
		if inDblQuote {
			b.WriteString(decodePOSIXDblQuoteLit(p.Value))
		} else {
			b.WriteString(decodePOSIXUnquotedLit(p.Value, b.String()))
		}

	case *syntax.SglQuoted:
		if p == nil {
			return
		}
		sw.Quoted = true
		if p.Dollar {
			// ANSI-C quoting $'...' is always uninspectable (fail-closed in deny/warn),
			// while Value holds the decoded text for conservative dump/sensitive inspection.
			sw.Inspectable = false
			sw.HasANSIC = true
			b.WriteString(DecodeANSIC(p.Value))
		} else {
			b.WriteString(p.Value)
		}

	case *syntax.DblQuoted:
		if p == nil {
			return
		}
		sw.Quoted = true
		if p.Dollar {
			sw.Inspectable = false
		}
		for _, dp := range p.Parts {
			w.evalWordPart(dp, true, b, sw, nested, depth)
		}

	case *syntax.ParamExp:
		if p == nil {
			return
		}
		sw.HasParamExp = true
		rawPE := w.rawNode(p)
		b.WriteString(rawPE)
		if !isSimpleKnownEnvParamExp(p) {
			sw.Inspectable = false
		}
		// Inspect any embedded expansions (e.g. ${x:-$(cat .env)}) for substitutions.
		var subStage ShellStage
		subStage.Inspectable = true
		w.walkSyntaxSubtreeForSubstInto(p, &subStage, depth+1)
		if subStage.HasDynSubst {
			sw.Inspectable = false
			sw.HasDynSubst = true
		}
		if subStage.HasANSIC {
			sw.Inspectable = false
			sw.HasANSIC = true
		}
		if len(subStage.Nested) > 0 {
			*nested = append(*nested, subStage.Nested...)
		}

	case *syntax.CmdSubst:
		if p == nil {
			return
		}
		// P0 #3: CmdSubst ALWAYS marks word/stage Inspectable=false, NEVER silently stripped!
		sw.Inspectable = false
		sw.HasDynSubst = true
		b.WriteString(w.rawNode(p))
		if inner := w.formatStmts(p.Stmts); inner != "" {
			*nested = append(*nested, NestedCmd{
				Command:   inner,
				Shell:     ShellPosix,
				FromSubst: true,
			})
		}

	case *syntax.ProcSubst:
		if p == nil {
			return
		}
		// P0 #3: ProcSubst ALWAYS marks word/stage Inspectable=false, NEVER silently stripped!
		sw.Inspectable = false
		sw.HasDynSubst = true
		b.WriteString(w.rawNode(p))
		if inner := w.formatStmts(p.Stmts); inner != "" {
			*nested = append(*nested, NestedCmd{
				Command:   inner,
				Shell:     ShellPosix,
				FromSubst: true,
			})
		}

	case *syntax.ArithmExp:
		if p == nil {
			return
		}
		sw.Inspectable = false
		b.WriteString(w.rawNode(p))
		var subStage ShellStage
		subStage.Inspectable = true
		w.walkSyntaxSubtreeForSubstInto(p, &subStage, depth+1)
		if subStage.HasDynSubst {
			sw.HasDynSubst = true
		}
		if len(subStage.Nested) > 0 {
			*nested = append(*nested, subStage.Nested...)
		}

	case *syntax.ExtGlob:
		if p == nil {
			return
		}
		sw.Inspectable = false
		b.WriteString(w.rawNode(p))

	case *syntax.BraceExp:
		if p == nil {
			return
		}
		sw.Inspectable = false
		b.WriteString(w.rawNode(p))

	default:
		sw.Inspectable = false
		b.WriteString(w.rawNode(part))
	}
}

func isSimpleKnownEnvParamExp(p *syntax.ParamExp) bool {
	if p == nil || p.Param == nil {
		return false
	}
	if p.Excl || p.Length || p.Width || p.IsSet || p.Index != nil || len(p.Subscripts) > 0 ||
		len(p.Modifiers) > 0 || p.Slice != nil || p.Repl != nil || p.Names != 0 || p.Exp != nil || p.NestedParam != nil {
		return false
	}
	switch strings.ToUpper(p.Param.Value) {
	case "HOME", "TMPDIR", "TEMP", "TMP", "USERPROFILE", "LOCALAPPDATA", "APPDATA":
		return true
	}
	return false
}

func decodePOSIXDblQuoteLit(s string) string {
	if !strings.ContainsRune(s, '\\') {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			next := s[i+1]
			if next == '"' || next == '\\' || next == '`' || next == '$' || next == '\n' {
				if next != '\n' {
					b.WriteByte(next)
				}
				i++
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func decodePOSIXUnquotedLit(s, prefix string) string {
	if !strings.ContainsRune(s, '\\') {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			next := s[i+1]
			if next != ' ' && next != '\t' && next != '\r' && next != '\n' && isWinPathBackslashContext(prefix+b.String()) {
				b.WriteByte('\\')
				continue
			}
			if next != '\n' {
				b.WriteByte(next)
			}
			i++
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func isWinDrivePathPrefix(s string) bool {
	if len(s) < 2 {
		return false
	}
	c := s[0]
	if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')) || s[1] != ':' {
		return false
	}
	return len(s) == 2 || s[2] == '\\' || s[2] == '/'
}

func isWinPathBackslashContext(prefix string) bool {
	if isWinDrivePathPrefix(prefix) {
		return true
	}
	if len(prefix) >= 5 && strings.EqualFold(prefix[:5], "$env:") {
		return true
	}
	if len(prefix) >= 3 && prefix[0] == '%' && strings.IndexByte(prefix[1:], '%') >= 0 {
		return true
	}
	if _, val, ok := strings.Cut(prefix, "="); ok && isWinDrivePathPrefix(val) {
		return true
	}
	if len(prefix) >= 4 && prefix[0] == '-' && prefix[1] != '-' {
		if idx := strings.IndexByte(prefix[1:], 'C'); idx >= 0 {
			if isWinDrivePathPrefix(prefix[1+idx+1:]) {
				return true
			}
		}
	}
	return false
}

// salvageOnParseError splits a syntactically malformed Bash command on top-level
// `;`, `\n`, `&&`, `||` and parses any valid trailing segments that were not already
// captured (e.g. `coproc; cat .env`).
func (w *bashWalker) salvageOnParseError(cmd string) {
	seenRaw := make(map[string]bool, len(w.out.Stages))
	for _, st := range w.out.Stages {
		if st.Raw != "" {
			seenRaw[st.Raw] = true
		}
	}
	parts := splitRoughTopLevelSegments(cmd)
	if len(parts) <= 1 {
		return
	}
	for _, part := range parts {
		if part == "" || seenRaw[part] {
			continue
		}
		p := syntax.NewParser(syntax.Variant(syntax.LangBash))
		subFile, err := p.Parse(strings.NewReader(part), "")
		if err != nil || subFile == nil {
			continue
		}
		subW := &bashWalker{
			src:     part,
			out:     w.out,
			stmtSeq: w.stmtSeq + 1,
			nodes:   w.nodes,
		}
		for _, st := range subFile.Stmts {
			if st == nil {
				continue
			}
			raw := subW.rawNode(st)
			if raw != "" && seenRaw[raw] {
				continue
			}
			subW.walkStmt(st, nil, false, 0)
			subW.stmtSeq++
			if raw != "" {
				seenRaw[raw] = true
			}
		}
		w.stmtSeq = subW.stmtSeq
		w.nodes = subW.nodes
	}
}

func splitRoughTopLevelSegments(s string) []string {
	var out []string
	start := 0
	var q byte
	n := len(s)
	for i := 0; i < n; i++ {
		ch := s[i]
		if q != 0 {
			if q == '"' && ch == '\\' && i+1 < n {
				i++
				continue
			}
			if ch == q {
				q = 0
			}
			continue
		}
		if ch == '\\' && i+1 < n {
			i++
			continue
		}
		if ch == '\'' || ch == '"' {
			q = ch
			continue
		}
		if ch == ';' || ch == '\n' || ch == '\r' {
			if seg := strings.TrimSpace(s[start:i]); seg != "" {
				out = append(out, seg)
			}
			start = i + 1
			continue
		}
		if i+1 < n && ((ch == '&' && s[i+1] == '&') || (ch == '|' && s[i+1] == '|')) {
			if seg := strings.TrimSpace(s[start:i]); seg != "" {
				out = append(out, seg)
			}
			i++
			start = i + 1
		}
	}
	if tail := strings.TrimSpace(s[start:]); tail != "" {
		out = append(out, tail)
	}
	return out
}

// DecodeANSIC decodes Bash ANSI-C ($'...') escape sequences into a string.
func DecodeANSIC(s string) string {
	if !strings.ContainsRune(s, '\\') {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	n := len(s)
	for i := 0; i < n; i++ {
		if s[i] != '\\' || i+1 >= n {
			b.WriteByte(s[i])
			continue
		}
		i++
		switch s[i] {
		case 'a':
			b.WriteByte('\a')
		case 'b':
			b.WriteByte('\b')
		case 'e', 'E':
			b.WriteByte(0x1b)
		case 'f':
			b.WriteByte('\f')
		case 'n':
			b.WriteByte('\n')
		case 'r':
			b.WriteByte('\r')
		case 't':
			b.WriteByte('\t')
		case 'v':
			b.WriteByte('\v')
		case '\\', '\'', '"', '?':
			b.WriteByte(s[i])
		case 'x':
			end := i + 1
			for end < n && end < i+3 && isHexDigit(s[end]) {
				end++
			}
			if end > i+1 {
				if v, err := strconv.ParseUint(s[i+1:end], 16, 8); err == nil {
					b.WriteByte(byte(v))
					i = end - 1
					continue
				}
			}
			b.WriteString(`\x`)
		case 'u', 'U':
			maxDigits := 4
			if s[i] == 'U' {
				maxDigits = 8
			}
			end := i + 1
			for end < n && end < i+1+maxDigits && isHexDigit(s[end]) {
				end++
			}
			if end > i+1 {
				if v, err := strconv.ParseUint(s[i+1:end], 16, 32); err == nil && utf8.ValidRune(rune(v)) {
					b.WriteRune(rune(v))
					i = end - 1
					continue
				}
			}
			b.WriteByte('\\')
			b.WriteByte(s[i])
		case '0', '1', '2', '3', '4', '5', '6', '7':
			end := i
			for end < n && end < i+3 && s[end] >= '0' && s[end] <= '7' {
				end++
			}
			if v, err := strconv.ParseUint(s[i:end], 8, 8); err == nil {
				b.WriteByte(byte(v))
				i = end - 1
				continue
			}
			b.WriteByte(s[i])
		default:
			b.WriteByte('\\')
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

func isHexDigit(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'a' && b <= 'f') || (b >= 'A' && b <= 'F')
}

// ExtractConservativeTokens extracts candidate file/path tokens from raw command text
// when structured parsing is incomplete, uninspectable, or degraded via panic recovery.
// It decodes ANSI-C escapes ($'...'), strips quoting/punctuation wrappers, and preserves
// Windows/POSIX path fragments without running full shell evaluation.
func ExtractConservativeTokens(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	// Replace ANSI-C literals $'...' with their decoded content first so tokens
	// like $'big.log' or $'\x2eenv' become directly visible.
	decoded := decodeInlineANSICLiterals(raw)

	var out []string
	seen := make(map[string]bool)
	add := func(tok string) {
		tok = strings.TrimSpace(tok)
		if tok == "" {
			return
		}
		if !seen[tok] {
			seen[tok] = true
			out = append(out, tok)
		}
	}

	// Split on shell structural delimiters while preserving path characters and spaces inside quotes.
	n := len(decoded)
	i := 0
	for i < n {
		for i < n && isConservativeDelim(decoded[i]) {
			i++
		}
		if i >= n {
			break
		}
		var tok strings.Builder
		for i < n && !isConservativeDelim(decoded[i]) {
			ch := decoded[i]
			if ch == '\'' || ch == '"' {
				q := ch
				openIdx := i
				i++
				for i < n && decoded[i] != q {
					if q == '"' && (decoded[i] == '\\' || decoded[i] == '`') && i+1 < n {
						next := decoded[i+1]
						if decoded[i] == '\\' && isWindowsTrailingSlashBeforeQuote(decoded, openIdx, i) {
							tok.WriteByte('\\')
							i++
							break
						}
						if next == '"' || next == '\\' || next == '`' || next == '$' {
							tok.WriteByte(next)
							i += 2
							continue
						}
					}
					tok.WriteByte(decoded[i])
					i++
				}
				if i < n && decoded[i] == q {
					i++
				}
				continue
			}
			tok.WriteByte(ch)
			i++
		}
		s := tok.String()
		if s == "" {
			continue
		}
		emitCandidate := func(cand string) {
			add(cand)
			trimmed := strings.Trim(cand, "`$(){}[]<>\"',;")
			if trimmed != "" && trimmed != cand {
				add(trimmed)
			}
			if strings.ContainsRune(trimmed, '\\') {
				if dec := DecodeANSIC(trimmed); dec != trimmed {
					add(dec)
				}
				if !isWinPathBackslashContext(trimmed) {
					var unesc strings.Builder
					for j := 0; j < len(trimmed); j++ {
						if trimmed[j] == '\\' && j+1 < len(trimmed) {
							unesc.WriteByte(trimmed[j+1])
							j++
							continue
						}
						unesc.WriteByte(trimmed[j])
					}
					if u := unesc.String(); u != trimmed {
						add(u)
					}
				}
			}
		}
		emitCandidate(s)
		// For `--flag=value` (e.g. `env --split-string='cat big.log'`), also inspect the RHS value.
		if strings.HasPrefix(s, "-") {
			if _, rhs, ok := strings.Cut(s, "="); ok && rhs != "" {
				emitCandidate(rhs)
				s = rhs
			}
		}
		// If a quoted token contains embedded whitespace (e.g. `env -S 'cat big.log'` or
		// `bash -c "cat .env"`), also emit its whitespace-delimited sub-tokens so both
		// spaced filenames ("my file.txt") and nested script tokens ("cat", "big.log") are visible.
		if strings.ContainsAny(s, " \t\r\n") {
			for _, field := range strings.Fields(s) {
				emitCandidate(field)
			}
		}
	}
	return out
}

func isConservativeDelim(b byte) bool {
	switch b {
	case ' ', '\t', '\r', '\n', ';', '|', '&', '(', ')', '{', '}', '<', '>', '`', ',':
		return true
	}
	return false
}

func decodeInlineANSICLiterals(s string) string {
	if !strings.Contains(s, "$'") {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	n := len(s)
	for i := 0; i < n; {
		if s[i] == '$' && i+1 < n && s[i+1] == '\'' {
			j := i + 2
			for j < n {
				if s[j] == '\\' && j+1 < n {
					j += 2
					continue
				}
				if s[j] == '\'' {
					break
				}
				j++
			}
			inner := s[i+2 : j]
			b.WriteString(DecodeANSIC(inner))
			if j < n && s[j] == '\'' {
				i = j + 1
			} else {
				i = j
			}
			continue
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

// ShellTokenBase returns the last path segment of a shell command token.
func ShellTokenBase(tok string) string {
	idx := strings.LastIndexAny(tok, `/\`)
	if idx >= 0 {
		return tok[idx+1:]
	}
	return tok
}

// WrapperStripResult holds the outcome of stripping linear command wrappers
// (env, command, exec, nohup, time) from a stage's parsed args.
type WrapperStripResult struct {
	Args         []ShellWord
	ChdirDirs    []string
	HitCap       bool
	IsLookupOnly bool
}

// StripShellWrappers strips leading env/command/exec/nohup/time wrappers from args,
// accumulating GNU env -C/--chdir directories and enforcing maxSteps.
func StripShellWrappers(args []ShellWord, maxSteps int) WrapperStripResult {
	res := WrapperStripResult{Args: args}
	if maxSteps <= 0 {
		maxSteps = 16
	}
	cur := args
	steps := 0
	for len(cur) > 0 {
		if steps >= maxSteps {
			res.HitCap = true
			res.Args = cur
			return res
		}
		base := strings.ToLower(ShellTokenBase(cur[0].Value))
		switch base {
		case "env", "env.exe":
			steps++
			idx := 1
			lastChdir := ""
			endOfOpts := false
			optSteps := 0
			for idx < len(cur) {
				if optSteps >= maxSteps {
					res.HitCap = true
					if lastChdir != "" {
						res.ChdirDirs = append(res.ChdirDirs, lastChdir)
					}
					res.Args = cur[idx:]
					return res
				}
				optSteps++
				tok := cur[idx].Value
				if !endOfOpts && tok == "--" {
					idx++
					break
				}
				if !endOfOpts && tok == "-" {
					endOfOpts = true
					idx++
					continue
				}
				if !endOfOpts && strings.HasPrefix(tok, "--") && len(tok) > 2 {
					optName, val, hasEq := strings.Cut(tok[2:], "=")
					switch optName {
					case "ignore-environment":
						if hasEq {
							res.HitCap = true
							if lastChdir != "" {
								res.ChdirDirs = append(res.ChdirDirs, lastChdir)
							}
							res.Args = cur[idx:]
							return res
						}
						idx++
						continue
					case "unset", "chdir":
						isChdir := optName == "chdir"
						if hasEq {
							if isChdir && val != "" {
								lastChdir = val
							}
							idx++
							continue
						}
						if idx+1 >= len(cur) {
							if lastChdir != "" {
								res.ChdirDirs = append(res.ChdirDirs, lastChdir)
							}
							res.Args = cur
							return res
						}
						if isChdir && cur[idx+1].Value != "" {
							lastChdir = cur[idx+1].Value
						}
						idx += 2
						continue
					default:
						res.HitCap = true
						if lastChdir != "" {
							res.ChdirDirs = append(res.ChdirDirs, lastChdir)
						}
						res.Args = cur[idx:]
						return res
					}
				}
				if !endOfOpts && strings.HasPrefix(tok, "-") && len(tok) > 1 {
					chars := tok[1:]
					consumedNext := false
					for j := 0; j < len(chars); j++ {
						ch := chars[j]
						if ch == 'i' {
							continue
						}
						if ch == 'u' || ch == 'C' {
							if j == len(chars)-1 {
								if idx+1 >= len(cur) {
									if lastChdir != "" {
										res.ChdirDirs = append(res.ChdirDirs, lastChdir)
									}
									res.Args = cur
									return res
								}
								if ch == 'C' && cur[idx+1].Value != "" {
									lastChdir = cur[idx+1].Value
								}
								idx += 2
								consumedNext = true
							} else if ch == 'C' {
								lastChdir = chars[j+1:]
							}
							break
						}
						res.HitCap = true
						if lastChdir != "" {
							res.ChdirDirs = append(res.ChdirDirs, lastChdir)
						}
						res.Args = cur[idx:]
						return res
					}
					if !consumedNext {
						idx++
					}
					continue
				}
				if isLeadingPosixAssign(tok) {
					idx++
					continue
				}
				break
			}
			if lastChdir != "" {
				res.ChdirDirs = append(res.ChdirDirs, lastChdir)
			}
			if idx >= len(cur) {
				res.Args = nil
				return res
			}
			cur = cur[idx:]

		case "command":
			steps++
			idx := 1
			for idx < len(cur) {
				tok := cur[idx].Value
				if tok == "-v" || tok == "-V" {
					res.IsLookupOnly = true
					res.Args = cur
					return res
				}
				if tok == "--" {
					idx++
					break
				}
				if tok == "-p" {
					idx++
					continue
				}
				break
			}
			if idx >= len(cur) {
				res.Args = nil
				return res
			}
			cur = cur[idx:]

		case "exec":
			steps++
			idx := 1
			for idx < len(cur) {
				tok := cur[idx].Value
				if tok == "--" {
					idx++
					break
				}
				if tok == "-a" {
					if idx+1 >= len(cur) {
						res.Args = cur
						return res
					}
					idx += 2
					continue
				}
				if tok == "-c" || tok == "-l" || tok == "-cl" || tok == "-lc" {
					idx++
					continue
				}
				break
			}
			if idx >= len(cur) {
				res.Args = nil
				return res
			}
			cur = cur[idx:]

		case "nohup":
			steps++
			idx := 1
			if idx < len(cur) && cur[idx].Value == "--" {
				idx++
			}
			if idx >= len(cur) {
				res.Args = nil
				return res
			}
			cur = cur[idx:]

		default:
			res.Args = cur
			return res
		}
	}
	res.Args = cur
	return res
}

// ExtractSubshellCommand extracts a nested script command from `bash -c ...`,
// `sh -lc ...`, `powershell -Command ...`, `pwsh -c ...`, or `cmd /c ...`.
func ExtractSubshellCommand(args []ShellWord) (NestedCmd, bool) {
	if len(args) < 2 {
		return NestedCmd{}, false
	}
	base := strings.ToLower(ShellTokenBase(args[0].Value))
	base = strings.TrimSuffix(base, ".exe")

	switch base {
	case "bash", "sh", "zsh", "dash":
		posixValFlags := map[string]bool{
			"-o": true, "+o": true, "-O": true, "+O": true, "--rcfile": true, "--init-file": true,
		}
		for i := 1; i < len(args); i++ {
			tok := args[i].Value
			if isPosixShellCFlag(tok) {
				next := i + 1
				if next < len(args) && !args[next].StartsQuote && args[next].Value == "--" {
					next++
				}
				if next < len(args) && strings.TrimSpace(args[next].Value) != "" {
					return NestedCmd{
						Command: strings.TrimSpace(args[next].Value),
						Shell:   ShellPosix,
					}, true
				}
				return NestedCmd{}, false
			}
			if posixValFlags[tok] {
				i++
				continue
			}
			if !strings.HasPrefix(tok, "-") && !strings.HasPrefix(tok, "+") {
				break
			}
		}

	case "powershell", "pwsh":
		psValFlags := map[string]bool{
			"-executionpolicy": true, "-ep": true, "-windowstyle": true, "-w": true,
			"-outputformat": true, "-of": true, "-inputformat": true, "-if": true,
		}
		for i := 1; i < len(args); i++ {
			low := strings.ToLower(args[i].Value)
			if low == "-command" || low == "-c" {
				if i+1 >= len(args) {
					return NestedCmd{}, false
				}
				var parts []string
				for j := i + 1; j < len(args); j++ {
					if args[j].Value != "" {
						parts = append(parts, args[j].Value)
					}
				}
				joined := strings.TrimSpace(strings.Join(parts, " "))
				if joined != "" {
					return NestedCmd{
						Command: joined,
						Shell:   ShellPowerShell,
					}, true
				}
				return NestedCmd{}, false
			}
			if psValFlags[low] {
				i++
				continue
			}
			if !strings.HasPrefix(low, "-") {
				break
			}
		}

	case "cmd":
		for i := 1; i < len(args); i++ {
			low := strings.ToLower(args[i].Value)
			if low == "/c" || low == "/k" {
				if i+1 >= len(args) {
					return NestedCmd{}, false
				}
				var parts []string
				for j := i + 1; j < len(args); j++ {
					if args[j].Value != "" {
						parts = append(parts, args[j].Value)
					}
				}
				joined := strings.TrimSpace(strings.Join(parts, " "))
				if joined != "" {
					return NestedCmd{
						Command: joined,
						Shell:   ShellAuto,
					}, true
				}
				return NestedCmd{}, false
			}
			if !strings.HasPrefix(low, "/") {
				break
			}
		}
	}

	return NestedCmd{}, false
}

func isPosixShellCFlag(tok string) bool {
	return tok == "-c" || (strings.HasPrefix(tok, "-") && !strings.HasPrefix(tok, "--") && strings.ContainsRune(tok[1:], 'c'))
}
