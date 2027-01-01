package security

import (
	"bytes"
	"reflect"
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

// WrapperStripResult holds the outcome of stripping linear command wrappers
// (env, command, exec, nohup) from a stage's parsed args.
type WrapperStripResult struct {
	Args         []ShellWord
	ChdirDirs    []string
	HitCap       bool
	IsLookupOnly bool
}

var (
	bashLeadWords = map[string]bool{
		"time": true, "coproc": true, "env": true, "nohup": true,
		"command": true, "exec": true, "bash": true, "sh": true, "zsh": true, "dash": true,
	}
	psMarkers = []string{
		"get-content", "set-location", "select-object", "select-string",
		"foreach-object", "measure-object", "group-object", "where-object",
		"get-childitem", "write-output", "write-host", "out-null", "out-file",
		"set-content", "add-content", "invoke-expression",
		"$env:", "${env:", "@{", "$true", "$false", "$null", "$_",
		").count", ").length", ").lines", ").longlength",
		"-totalcount", "-literalpath", "-erroraction",
		" -head ", " -first ", " -last ", " -tail ", " -path ", " -path:", " -lp ",
	}
	psCtrlFlow = []string{"if (", "if(", "foreach (", "foreach(", "while ($", "while($", "switch (", "switch("}
	ansicEsc   = map[byte]byte{
		'a': '\a', 'b': '\b', 'e': 0x1b, 'E': 0x1b, 'f': '\f',
		'n': '\n', 'r': '\r', 't': '\t', 'v': '\v',
		'\\': '\\', '\'': '\'', '"': '"', '?': '?',
	}
	posixValFlags = map[string]bool{
		"-o": true, "+o": true, "-O": true, "+O": true, "--rcfile": true, "--init-file": true,
	}
	psValFlags = map[string]bool{
		"-executionpolicy": true, "-ep": true, "-windowstyle": true, "-w": true,
		"-outputformat": true, "-of": true, "-inputformat": true, "-if": true,
	}
)

// AnalyzeShell parses cmd using either mvdan.cc/sh/v3/syntax (Bash/POSIX) or
// the dedicated PowerShell lexer, keeping dialect rules strictly separated.
func AnalyzeShell(cmd string, hint Shell) ShellAnalysis {
	trimmed := strings.TrimSpace(cmd)
	if trimmed == "" {
		if hint == ShellAuto {
			hint = ShellPosix
		}
		return ShellAnalysis{Shell: hint, Inspectable: true}
	}
	chosen := hint
	if chosen == ShellAuto || chosen == ShellCmd {
		chosen = DetectShellKind(trimmed)
	}
	if chosen == ShellPowerShell {
		return ParsePowerShell(trimmed)
	}
	res := ParseBash(trimmed)
	if hint == ShellAuto && res.ParseError != "" && !isUnambiguousBash(trimmed) {
		if psRes := ParsePowerShell(trimmed); psRes.ParseError == "" && len(psRes.Stages) > 0 {
			return psRes
		}
	}
	return res
}

// DetectShellKind classifies a shell command as ShellPosix or ShellPowerShell.
func DetectShellKind(cmd string) Shell {
	bashOp, psQuote := scanDialectHints(cmd)
	if bashOp || hasLeadingBashSyntax(cmd) {
		return ShellPosix
	}
	if psQuote || hasPowerShellMarkers(cmd) {
		return ShellPowerShell
	}
	return ShellPosix
}

func isUnambiguousBash(cmd string) bool {
	bashOp, _ := scanDialectHints(cmd)
	return bashOp || hasLeadingBashSyntax(cmd)
}

func hasLeadingBashSyntax(cmd string) bool {
	s := strings.TrimLeft(cmd, " \t\r\n")
	if isLeadingPosixAssign(s) {
		return true
	}
	end := strings.IndexAny(s, " \t\r\n;")
	first := s
	if end >= 0 {
		first = s[:end]
	}
	return bashLeadWords[strings.ToLower(first)]
}

func hasPowerShellMarkers(cmd string) bool {
	lower := strings.ToLower(cmd)
	for _, m := range psMarkers {
		if strings.Contains(lower, m) {
			return true
		}
	}
	trimmed := strings.TrimLeft(cmd, " \t\r\n")
	if len(trimmed) >= 2 && ((trimmed[0] == '&' && trimmed[1] != '&') ||
		(trimmed[0] == '.' && strings.HasPrefix(strings.TrimLeft(trimmed[1:], " \t"), "{"))) {
		return true
	}
	if strings.HasPrefix(lower, "sl ") || strings.HasPrefix(lower, "sl\t") ||
		strings.HasPrefix(lower, "gc ") || strings.HasPrefix(lower, "gc\t") {
		return true
	}
	if strings.ContainsRune(cmd, '{') {
		for _, kw := range psCtrlFlow {
			if strings.Contains(lower, kw) {
				return true
			}
		}
	}
	return false
}

// scanDialectHints makes a single pass to detect unambiguous unquoted Bash operators
// ($', |&, <(, >(, \|, \>, \<, \&) and PowerShell-specific quoting (Windows trailing
// \" path quotes, double-quoted backtick escapes, or unpaired/space-escaping backticks).
func scanDialectHints(s string) (bashOp, psQuote bool) {
	var q byte
	qOpen, bt := -1, 0
	inDblBT := false
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if q == '\'' {
			if ch == '\'' {
				q = 0
			}
			continue
		}
		if q == '"' {
			if inDblBT {
				if ch == '\\' && i+1 < len(s) {
					i++
				} else if ch == '`' {
					inDblBT = false
				}
				continue
			}
			if ch == '\\' && i+1 < len(s) {
				if s[i+1] == '"' && isWinTrailingSlashQuote(s, qOpen, i) {
					psQuote, q, qOpen = true, 0, -1
				}
				i++
				continue
			}
			if ch == '`' && i+1 < len(s) {
				if hasBacktickBeforeQuote(s, i+1) {
					inDblBT = true
				} else if s[i+1] == '"' || s[i+1] == '`' || s[i+1] == '$' {
					psQuote = true
				}
				continue
			}
			if ch == '"' {
				q, qOpen = 0, -1
			}
			continue
		}
		switch ch {
		case '\'':
			q = ch
		case '"':
			q, qOpen = ch, i
		case '\\':
			if i+1 < len(s) {
				if strings.IndexByte("|><&", s[i+1]) >= 0 {
					bashOp = true
				}
				i++
			}
		case '$':
			if i+1 < len(s) && s[i+1] == '\'' {
				bashOp = true
			}
		case '|':
			if i+1 < len(s) && s[i+1] == '&' {
				bashOp = true
			}
		case '<', '>':
			if i+1 < len(s) && s[i+1] == '(' {
				bashOp = true
			}
		case '`':
			bt++
			if i+1 < len(s) && (s[i+1] == ' ' || s[i+1] == '\t') {
				psQuote = true
			}
		}
	}
	return bashOp, psQuote || bt%2 == 1
}

func hasBacktickBeforeQuote(s string, start int) bool {
	for k := start; k < len(s); k++ {
		if s[k] == '\\' && k+1 < len(s) {
			k++
		} else if s[k] == '`' {
			return true
		} else if s[k] == '"' {
			return false
		}
	}
	return false
}

func isWinTrailingSlashQuote(s string, qOpen, bsIdx int) bool {
	if qOpen < 0 || bsIdx <= qOpen+2 || bsIdx+1 >= len(s) || s[bsIdx] != '\\' || s[bsIdx+1] != '"' {
		return false
	}
	if after := bsIdx + 2; after < len(s) && strings.IndexByte(" \t;|&)\r\n}", s[after]) < 0 {
		return false
	}
	inner := s[qOpen+1 : bsIdx+1]
	return isWinDrivePathPrefix(inner) || strings.HasPrefix(inner, `\\`)
}

func isLeadingPosixAssign(s string) bool {
	s = strings.TrimLeft(s, " \t\r\n")
	if len(s) < 2 || !isIdentChar(s[0], true) {
		return false
	}
	i := 1
	for i < len(s) && isIdentChar(s[i], false) {
		i++
	}
	return i < len(s) && s[i] == '='
}

func isIdentChar(b byte, first bool) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b == '_' || (!first && b >= '0' && b <= '9')
}

// ParseBash parses cmd as Bash/POSIX using mvdan.cc/sh/v3/syntax.
// Every AST pointer is nil-checked so bare `time;`, `coproc;`, or error-recovered
// trees never panic.
func ParseBash(cmd string) ShellAnalysis {
	out := ShellAnalysis{Shell: ShellPosix, Inspectable: true}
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

	w := &bashWalker{src: trimmed, out: &out}
	if file != nil {
		topSingle := len(file.Stmts) == 1
		for _, st := range file.Stmts {
			if st != nil {
				w.walkStmt(st, nil, topSingle, 0)
				w.stmtSeq++
			}
		}
	}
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

func isNilNode(n syntax.Node) bool {
	if n == nil {
		return true
	}
	v := reflect.ValueOf(n)
	return v.Kind() == reflect.Ptr && v.IsNil()
}

func (w *bashWalker) safeWalk(root syntax.Node, fn func(syntax.Node) bool) {
	if isNilNode(root) {
		return
	}
	defer func() {
		if recover() != nil {
			w.out.Inspectable = false
		}
	}()
	syntax.Walk(root, func(n syntax.Node) bool {
		if isNilNode(n) {
			return false
		}
		return fn(n)
	})
}

func (w *bashWalker) rawNode(n syntax.Node) (res string) {
	if isNilNode(n) {
		return ""
	}
	defer func() {
		if recover() != nil {
			res = ""
		}
	}()
	start, end := n.Pos(), n.End()
	if start.IsValid() && end.IsValid() && start.Offset() <= end.Offset() && int(end.Offset()) <= len(w.src) {
		return strings.TrimSpace(w.src[start.Offset():end.Offset()])
	}
	var buf bytes.Buffer
	if err := syntax.NewPrinter(syntax.SingleLine(true)).Print(&buf, n); err == nil {
		return strings.TrimSpace(buf.String())
	}
	return ""
}

func (w *bashWalker) walkStmts(stmts []*syntax.Stmt, downstreamPipes []string, depth int) {
	for _, s := range stmts {
		if s != nil {
			w.walkStmt(s, downstreamPipes, false, depth)
			w.stmtSeq++
		}
	}
}

func (w *bashWalker) walkStmt(stmt *syntax.Stmt, downstreamPipes []string, standalone bool, depth int) {
	if stmt == nil {
		return
	}
	if depth >= maxASTWalkDepth || w.nodes >= maxASTNodes {
		w.out.Inspectable = false
		return
	}
	w.nodes++

	if stmt.Cmd == nil {
		if len(stmt.Redirs) > 0 {
			w.emitRedirOnlyStage(stmt, downstreamPipes, standalone, depth+1)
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
			rawStages := make([]string, len(stages))
			for i, ps := range stages {
				rawStages[i] = w.rawNode(ps)
			}
			for i, ps := range stages {
				if ps == nil {
					continue
				}
				var down []string
				if i+1 < len(stages) {
					down = append(down, rawStages[i+1:]...)
				}
				down = append(down, downstreamPipes...)
				if call, ok := ps.Cmd.(*syntax.CallExpr); ok && call != nil {
					w.walkCallStage(ps, call, i, len(stages) > 1, down, standalone && len(stages) == 1, depth+1)
				} else {
					w.walkStmt(ps, down, standalone && len(stages) == 1, depth+1)
				}
			}
			return
		}
		if c.X != nil {
			w.walkStmt(c.X, nil, false, depth+1)
			w.stmtSeq++
		}
		if c.Y != nil {
			w.walkStmt(c.Y, downstreamPipes, false, depth+1)
		}

	case *syntax.CallExpr:
		if c != nil {
			w.walkCallStage(stmt, c, 0, len(downstreamPipes) > 0, downstreamPipes, standalone, depth+1)
		}
		return

	case *syntax.TimeClause:
		if c != nil && c.Stmt != nil {
			w.walkStmt(c.Stmt, downstreamPipes, standalone, depth+1)
		}

	case *syntax.IfClause:
		for ic, d := c, depth+1; ic != nil; ic, d = ic.Else, d+1 {
			if d >= maxASTWalkDepth {
				w.out.Inspectable = false
				break
			}
			w.walkStmts(ic.Cond, nil, d)
			w.walkStmts(ic.Then, downstreamPipes, d)
		}

	case *syntax.WhileClause:
		if c != nil {
			w.walkStmts(c.Cond, nil, depth+1)
			w.walkStmts(c.Do, downstreamPipes, depth+1)
		}

	default:
		w.safeWalk(stmt.Cmd, func(n syntax.Node) bool {
			if n == stmt.Cmd {
				return true
			}
			switch x := n.(type) {
			case *syntax.Stmt:
				w.walkStmt(x, downstreamPipes, false, depth+1)
				w.stmtSeq++
				return false
			case *syntax.Word:
				w.inspectStandaloneWord(x, depth+1)
				return false
			case *syntax.CmdSubst:
				w.emitSubstStage(x.Stmts, x)
				return false
			case *syntax.ProcSubst:
				w.emitSubstStage(x.Stmts, x)
				return false
			case *syntax.SglQuoted:
				if x.Dollar {
					w.appendStage(ShellStage{Raw: w.rawNode(x), Shell: ShellPosix, HasANSIC: true, StatementIndex: w.stmtSeq})
				}
				return false
			}
			return true
		})
	}

	if len(stmt.Redirs) > 0 {
		w.emitRedirOnlyStage(stmt, downstreamPipes, false, depth+1)
	}
}

func flattenBashPipeline(stmt *syntax.Stmt) []*syntax.Stmt {
	if stmt == nil {
		return nil
	}
	if bc, ok := stmt.Cmd.(*syntax.BinaryCmd); ok && bc != nil && (bc.Op == syntax.Pipe || bc.Op == syntax.PipeAll) {
		return append(flattenBashPipeline(bc.X), flattenBashPipeline(bc.Y)...)
	}
	return []*syntax.Stmt{stmt}
}

func (w *bashWalker) walkCallStage(stmt *syntax.Stmt, call *syntax.CallExpr, pipeIdx int, inPipe bool, downstreamPipes []string, standalone bool, depth int) {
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
		if a == nil {
			continue
		}
		if raw := w.rawNode(a); raw != "" {
			stage.Assigns = append(stage.Assigns, raw)
		}
		w.scanNodeIntoStage(a, &stage, depth+1)
	}

	for _, word := range call.Args {
		if word == nil {
			continue
		}
		sw, nested := w.evalWord(word, depth+1)
		stage.Args = append(stage.Args, sw)
		mergeWordIntoStage(&stage, sw, nested)
	}

	w.collectRedirs(stmt.Redirs, &stage, depth+1)

	if len(stage.Args) > 0 && strings.EqualFold(stage.Args[0].Value, "cd") {
		stage.IsCD = true
		for _, a := range stage.Args[1:] {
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
				stage.CDTarget, stage.CDInspectable = a.Value, true
			}
			break
		}
	}

	w.appendStage(stage)
}

func mergeWordIntoStage(stage *ShellStage, sw ShellWord, nested []NestedCmd) {
	if !sw.Inspectable {
		stage.Inspectable = false
	}
	stage.HasDynSubst = stage.HasDynSubst || sw.HasDynSubst
	stage.HasANSIC = stage.HasANSIC || sw.HasANSIC
	stage.Nested = append(stage.Nested, nested...)
}

func (w *bashWalker) emitRedirOnlyStage(stmt *syntax.Stmt, downstreamPipes []string, standalone bool, depth int) {
	stage := ShellStage{
		Raw:            w.rawNode(stmt),
		Shell:          ShellPosix,
		Inspectable:    true,
		Standalone:     standalone,
		PipeStages:     downstreamPipes,
		StatementIndex: w.stmtSeq,
	}
	w.collectRedirs(stmt.Redirs, &stage, depth+1)
	if !stage.Inspectable || len(stage.Nested) > 0 || len(stage.Redirs) > 0 {
		w.appendStage(stage)
	}
}

func (w *bashWalker) emitSubstStage(stmts []*syntax.Stmt, node syntax.Node) {
	stage := ShellStage{Raw: w.rawNode(node), Shell: ShellPosix, HasDynSubst: true, StatementIndex: w.stmtSeq}
	if inner := w.formatStmts(stmts); inner != "" {
		stage.Nested = []NestedCmd{{Command: inner, Shell: ShellPosix, FromSubst: true}}
	}
	w.appendStage(stage)
}

func (w *bashWalker) inspectStandaloneWord(word *syntax.Word, depth int) {
	if word == nil {
		return
	}
	sw, nested := w.evalWord(word, depth+1)
	if !sw.Inspectable || len(nested) > 0 {
		w.appendStage(ShellStage{
			Raw:            sw.Raw,
			Shell:          ShellPosix,
			Args:           []ShellWord{sw},
			Inspectable:    sw.Inspectable,
			HasDynSubst:    sw.HasDynSubst,
			HasANSIC:       sw.HasANSIC,
			Nested:         nested,
			StatementIndex: w.stmtSeq,
		})
	}
}

func (w *bashWalker) scanNodeIntoStage(node syntax.Node, stage *ShellStage, depth int) {
	if depth >= maxASTWalkDepth {
		stage.Inspectable = false
		return
	}
	w.safeWalk(node, func(n syntax.Node) bool {
		switch x := n.(type) {
		case *syntax.Word:
			sw, nested := w.evalWord(x, depth+1)
			mergeWordIntoStage(stage, sw, nested)
			return false
		case *syntax.CmdSubst:
			w.recordSubstIntoStage(stage, x.Stmts)
			return false
		case *syntax.ProcSubst:
			w.recordSubstIntoStage(stage, x.Stmts)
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

func (w *bashWalker) scanSubtreeSubst(node syntax.Node, sw *ShellWord, nested *[]NestedCmd) {
	w.safeWalk(node, func(n syntax.Node) bool {
		switch x := n.(type) {
		case *syntax.CmdSubst:
			sw.Inspectable, sw.HasDynSubst = false, true
			if inner := w.formatStmts(x.Stmts); inner != "" {
				*nested = append(*nested, NestedCmd{Command: inner, Shell: ShellPosix, FromSubst: true})
			}
			return false
		case *syntax.ProcSubst:
			sw.Inspectable, sw.HasDynSubst = false, true
			if inner := w.formatStmts(x.Stmts); inner != "" {
				*nested = append(*nested, NestedCmd{Command: inner, Shell: ShellPosix, FromSubst: true})
			}
			return false
		case *syntax.SglQuoted:
			if x.Dollar {
				sw.Inspectable, sw.HasANSIC = false, true
			}
			return false
		}
		return true
	})
}

func (w *bashWalker) recordSubstIntoStage(stage *ShellStage, stmts []*syntax.Stmt) {
	stage.Inspectable = false
	stage.HasDynSubst = true
	if inner := w.formatStmts(stmts); inner != "" {
		stage.Nested = append(stage.Nested, NestedCmd{Command: inner, Shell: ShellPosix, FromSubst: true})
	}
}

func (w *bashWalker) collectRedirs(redirs []*syntax.Redirect, stage *ShellStage, depth int) {
	for _, r := range redirs {
		if r == nil {
			continue
		}
		sr := ShellRedir{Op: r.Op.String()}
		if r.N != nil {
			sr.Fd = r.N.Value
		}
		if r.Word != nil {
			sw, nested := w.evalWord(r.Word, depth+1)
			sr.Target = sw
			mergeWordIntoStage(stage, sw, nested)
		}
		if r.Hdoc != nil {
			sw, nested := w.evalWord(r.Hdoc, depth+1)
			if sw.HasDynSubst {
				stage.Inspectable, stage.HasDynSubst = false, true
			}
			stage.Nested = append(stage.Nested, nested...)
		}
		switch r.Op {
		case syntax.RdrIn, syntax.RdrInOut:
			sr.IsInputFile = true
		case syntax.RdrOut, syntax.AppOut, syntax.RdrClob:
			sr.IsStderr = sr.Fd == "2"
			sr.IsStdout = sr.Fd == "" || sr.Fd == "1"
		case syntax.DplOut:
			sr.IsStderr = sr.Fd == "2"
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
	w.out.HasDynSubst = w.out.HasDynSubst || stage.HasDynSubst
	w.out.HasANSIC = w.out.HasANSIC || stage.HasANSIC
	w.out.Stages = append(w.out.Stages, stage)
}

func (w *bashWalker) formatStmts(stmts []*syntax.Stmt) string {
	var parts []string
	for _, s := range stmts {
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
	sw := ShellWord{Raw: w.rawNode(word), Inspectable: true}
	if len(word.Parts) > 0 {
		switch word.Parts[0].(type) {
		case *syntax.SglQuoted, *syntax.DblQuoted:
			sw.StartsQuote = true
		}
	}
	var b strings.Builder
	var nested []NestedCmd
	for _, part := range word.Parts {
		w.evalWordPart(part, false, &b, &sw, &nested, depth)
	}
	sw.Value = b.String()
	return sw, nested
}

func (w *bashWalker) evalWordPart(part syntax.WordPart, inDblQuote bool, b *strings.Builder, sw *ShellWord, nested *[]NestedCmd, depth int) {
	if isNilNode(part) {
		return
	}
	addSubst := func(stmts []*syntax.Stmt) {
		sw.Inspectable, sw.HasDynSubst = false, true
		b.WriteString(w.rawNode(part))
		if inner := w.formatStmts(stmts); inner != "" {
			*nested = append(*nested, NestedCmd{Command: inner, Shell: ShellPosix, FromSubst: true})
		}
	}
	switch p := part.(type) {
	case *syntax.Lit:
		if inDblQuote {
			b.WriteString(decodePOSIXDblQuoteLit(p.Value))
		} else {
			b.WriteString(decodePOSIXUnquotedLit(p.Value, b.String()))
		}
	case *syntax.SglQuoted:
		sw.Quoted = true
		if p.Dollar {
			sw.Inspectable, sw.HasANSIC = false, true
			b.WriteString(DecodeANSIC(p.Value))
		} else {
			b.WriteString(p.Value)
		}
	case *syntax.DblQuoted:
		sw.Quoted = true
		if p.Dollar {
			sw.Inspectable = false
		}
		for _, dp := range p.Parts {
			w.evalWordPart(dp, true, b, sw, nested, depth)
		}
	case *syntax.ParamExp:
		sw.HasParamExp = true
		b.WriteString(w.rawNode(p))
		if !isSimpleKnownEnvParamExp(p) {
			sw.Inspectable = false
		}
		w.scanSubtreeSubst(p, sw, nested)
	case *syntax.CmdSubst:
		addSubst(p.Stmts)
	case *syntax.ProcSubst:
		addSubst(p.Stmts)
	case *syntax.ArithmExp:
		sw.Inspectable = false
		b.WriteString(w.rawNode(p))
		w.scanSubtreeSubst(p, sw, nested)
	default:
		sw.Inspectable = false
		b.WriteString(w.rawNode(part))
	}
}

func isSimpleKnownEnvParamExp(p *syntax.ParamExp) bool {
	if p == nil || p.Param == nil || p.Excl || p.Length || p.Width || p.IsSet || p.Index != nil ||
		len(p.Subscripts) > 0 || len(p.Modifiers) > 0 || p.Slice != nil || p.Repl != nil ||
		p.Names != 0 || p.Exp != nil || p.NestedParam != nil {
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
		if s[i] == '\\' && i+1 < len(s) && strings.IndexByte("\"`$\\\n", s[i+1]) >= 0 {
			if s[i+1] != '\n' {
				b.WriteByte(s[i+1])
			}
			i++
			continue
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
			if strings.IndexByte(" \t\r\n", next) < 0 && isWinPathBackslashContext(prefix+b.String()) {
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
	if len(s) < 2 || s[1] != ':' || !((s[0] >= 'a' && s[0] <= 'z') || (s[0] >= 'A' && s[0] <= 'Z')) {
		return false
	}
	return len(s) == 2 || s[2] == '\\' || s[2] == '/'
}

func isWinPathBackslashContext(prefix string) bool {
	if isWinDrivePathPrefix(prefix) || (len(prefix) >= 5 && strings.EqualFold(prefix[:5], "$env:")) {
		return true
	}
	if len(prefix) >= 3 && prefix[0] == '%' && strings.IndexByte(prefix[1:], '%') >= 0 {
		return true
	}
	if _, val, ok := strings.Cut(prefix, "="); ok && isWinDrivePathPrefix(val) {
		return true
	}
	if len(prefix) >= 4 && prefix[0] == '-' && prefix[1] != '-' {
		if idx := strings.IndexByte(prefix[1:], 'C'); idx >= 0 && isWinDrivePathPrefix(prefix[idx+2:]) {
			return true
		}
	}
	return false
}

// salvageOnParseError splits a malformed Bash command on top-level `;`, `\n`, `&&`, `||`
// and parses valid trailing segments not already captured (e.g. `coproc; cat .env`).
func (w *bashWalker) salvageOnParseError(cmd string) {
	seen := make(map[string]bool, len(w.out.Stages))
	for _, st := range w.out.Stages {
		if st.Raw != "" {
			seen[st.Raw] = true
		}
	}
	parts := splitRoughTopLevelSegments(cmd)
	if len(parts) <= 1 {
		return
	}
	for _, part := range parts {
		if part == "" || seen[part] {
			continue
		}
		subFile, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(part), "")
		if err != nil || subFile == nil {
			continue
		}
		subW := &bashWalker{src: part, out: w.out, stmtSeq: w.stmtSeq + 1, nodes: w.nodes}
		for _, st := range subFile.Stmts {
			raw := subW.rawNode(st)
			if st == nil || (raw != "" && seen[raw]) {
				continue
			}
			subW.walkStmt(st, nil, false, 0)
			subW.stmtSeq++
			if raw != "" {
				seen[raw] = true
			}
		}
		w.stmtSeq, w.nodes = subW.stmtSeq, subW.nodes
	}
}

func splitRoughTopLevelSegments(s string) []string {
	var out []string
	start, q := 0, byte(0)
	emit := func(end int) {
		if seg := strings.TrimSpace(s[start:end]); seg != "" {
			out = append(out, seg)
		}
	}
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if q != 0 {
			if q == '"' && ch == '\\' && i+1 < len(s) {
				i++
			} else if ch == q {
				q = 0
			}
			continue
		}
		if ch == '\\' && i+1 < len(s) {
			i++
		} else if ch == '\'' || ch == '"' {
			q = ch
		} else if ch == ';' || ch == '\n' || ch == '\r' {
			emit(i)
			start = i + 1
		} else if i+1 < len(s) && ((ch == '&' && s[i+1] == '&') || (ch == '|' && s[i+1] == '|')) {
			emit(i)
			i++
			start = i + 1
		}
	}
	emit(len(s))
	return out
}

// DecodeANSIC decodes Bash ANSI-C ($'...') escape sequences into a string.
func DecodeANSIC(s string) string {
	if !strings.ContainsRune(s, '\\') {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' || i+1 >= len(s) {
			b.WriteByte(s[i])
			continue
		}
		i++
		ch := s[i]
		if rep, ok := ansicEsc[ch]; ok {
			b.WriteByte(rep)
			continue
		}
		switch ch {
		case 'x', 'u', 'U':
			maxD := map[byte]int{'x': 2, 'u': 4, 'U': 8}[ch]
			end := i + 1
			for end < len(s) && end < i+1+maxD && strings.IndexByte("0123456789abcdefABCDEF", s[end]) >= 0 {
				end++
			}
			if end > i+1 {
				if v, err := strconv.ParseUint(s[i+1:end], 16, 32); err == nil {
					if ch == 'x' {
						b.WriteByte(byte(v))
						i = end - 1
						continue
					}
					if utf8.ValidRune(rune(v)) {
						b.WriteRune(rune(v))
						i = end - 1
						continue
					}
				}
			}
			b.WriteByte('\\')
			b.WriteByte(ch)
		case '0', '1', '2', '3', '4', '5', '6', '7':
			end := i
			for end < len(s) && end < i+3 && s[end] >= '0' && s[end] <= '7' {
				end++
			}
			if v, err := strconv.ParseUint(s[i:end], 8, 8); err == nil {
				b.WriteByte(byte(v))
				i = end - 1
			} else {
				b.WriteByte(ch)
			}
		default:
			b.WriteByte('\\')
			b.WriteByte(ch)
		}
	}
	return b.String()
}

// ExtractConservativeTokens extracts candidate file/path tokens from raw command text
// when structured parsing is incomplete, uninspectable, or degraded via panic recovery.
func ExtractConservativeTokens(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	decoded := decodeInlineANSICLiterals(raw)
	var out []string
	seen := make(map[string]bool)
	add := func(tok string) {
		if tok = strings.TrimSpace(tok); tok != "" && !seen[tok] {
			seen[tok] = true
			out = append(out, tok)
		}
	}
	emit := func(cand string) {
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
				var u strings.Builder
				for j := 0; j < len(trimmed); j++ {
					if trimmed[j] == '\\' && j+1 < len(trimmed) {
						j++
					}
					u.WriteByte(trimmed[j])
				}
				if s := u.String(); s != trimmed {
					add(s)
				}
			}
		}
	}

	const delims = " \t\r\n;|&(){}<>`,"
	for i := 0; i < len(decoded); {
		for i < len(decoded) && strings.IndexByte(delims, decoded[i]) >= 0 {
			i++
		}
		if i >= len(decoded) {
			break
		}
		var tok strings.Builder
		for i < len(decoded) && strings.IndexByte(delims, decoded[i]) < 0 {
			if ch := decoded[i]; ch == '\'' || ch == '"' {
				q, qOpen := ch, i
				i++
				for i < len(decoded) && decoded[i] != q {
					if q == '"' && (decoded[i] == '\\' || decoded[i] == '`') && i+1 < len(decoded) {
						if decoded[i] == '\\' && isWinTrailingSlashQuote(decoded, qOpen, i) {
							tok.WriteByte('\\')
							i++
							break
						}
						if strings.IndexByte("\"`$\\", decoded[i+1]) >= 0 {
							tok.WriteByte(decoded[i+1])
							i += 2
							continue
						}
					}
					tok.WriteByte(decoded[i])
					i++
				}
				if i < len(decoded) && decoded[i] == q {
					i++
				}
				continue
			}
			tok.WriteByte(decoded[i])
			i++
		}
		s := tok.String()
		if s == "" {
			continue
		}
		emit(s)
		if strings.HasPrefix(s, "-") {
			if _, rhs, ok := strings.Cut(s, "="); ok && rhs != "" {
				emit(rhs)
				s = rhs
			}
		}
		if strings.ContainsAny(s, " \t\r\n") {
			for _, f := range strings.Fields(s) {
				emit(f)
			}
		}
	}
	return out
}

func decodeInlineANSICLiterals(s string) string {
	if !strings.Contains(s, "$'") {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		if s[i] == '$' && i+1 < len(s) && s[i+1] == '\'' {
			j := i + 2
			for j < len(s) && s[j] != '\'' {
				if s[j] == '\\' && j+1 < len(s) {
					j += 2
					continue
				}
				j++
			}
			b.WriteString(DecodeANSIC(s[i+2 : j]))
			if j < len(s) {
				j++
			}
			i = j
			continue
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

// ShellTokenBase returns the last path segment of a shell command token.
func ShellTokenBase(tok string) string {
	if idx := strings.LastIndexAny(tok, `/\`); idx >= 0 {
		return tok[idx+1:]
	}
	return tok
}

// StripShellWrappers strips leading env/command/exec/nohup wrappers from args,
// accumulating GNU env -C/--chdir directories and enforcing maxSteps.
func StripShellWrappers(args []ShellWord, maxSteps int) WrapperStripResult {
	res := WrapperStripResult{Args: args}
	if maxSteps <= 0 {
		maxSteps = 16
	}
	cur := args
	for steps := 0; len(cur) > 0; {
		if steps >= maxSteps {
			res.HitCap, res.Args = true, cur
			return res
		}
		switch strings.ToLower(ShellTokenBase(cur[0].Value)) {
		case "env", "env.exe":
			steps++
			next, chdir, hitCap, stop := stripEnvWrapper(cur, maxSteps)
			if chdir != "" {
				res.ChdirDirs = append(res.ChdirDirs, chdir)
			}
			if hitCap || stop {
				res.HitCap, res.Args = hitCap, next
				return res
			}
			cur = next
		case "command":
			steps++
			idx := 1
			for idx < len(cur) {
				if cur[idx].Value == "-v" || cur[idx].Value == "-V" {
					res.IsLookupOnly, res.Args = true, cur
					return res
				}
				if cur[idx].Value == "--" {
					idx++
					break
				}
				if cur[idx].Value != "-p" {
					break
				}
				idx++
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
				} else if tok == "-c" || tok == "-l" || tok == "-cl" || tok == "-lc" {
					idx++
				} else {
					break
				}
			}
			cur = cur[idx:]
		case "nohup":
			steps++
			idx := 1
			if idx < len(cur) && cur[idx].Value == "--" {
				idx++
			}
			cur = cur[idx:]
		default:
			res.Args = cur
			return res
		}
	}
	res.Args = nil
	return res
}

func stripEnvWrapper(cur []ShellWord, maxSteps int) (rest []ShellWord, lastChdir string, hitCap, stop bool) {
	idx, endOfOpts := 1, false
	for optSteps := 0; idx < len(cur); optSteps++ {
		if optSteps >= maxSteps {
			return cur[idx:], lastChdir, true, true
		}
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
					return cur[idx:], lastChdir, true, true
				}
				idx++
			case "unset", "chdir":
				if hasEq {
					if optName == "chdir" && val != "" {
						lastChdir = val
					}
					idx++
					continue
				}
				if idx+1 >= len(cur) {
					return cur, lastChdir, false, true
				}
				if optName == "chdir" && cur[idx+1].Value != "" {
					lastChdir = cur[idx+1].Value
				}
				idx += 2
			default:
				return cur[idx:], lastChdir, true, true
			}
			continue
		}
		if !endOfOpts && strings.HasPrefix(tok, "-") && len(tok) > 1 {
			chars := tok[1:]
			step := 1
			for j := 0; j < len(chars); j++ {
				switch chars[j] {
				case 'i':
					continue
				case 'u', 'C':
					if j == len(chars)-1 {
						if idx+1 >= len(cur) {
							return cur, lastChdir, false, true
						}
						if chars[j] == 'C' && cur[idx+1].Value != "" {
							lastChdir = cur[idx+1].Value
						}
						step = 2
					} else if chars[j] == 'C' {
						lastChdir = chars[j+1:]
					}
					j = len(chars)
				default:
					return cur[idx:], lastChdir, true, true
				}
			}
			idx += step
			continue
		}
		if isLeadingPosixAssign(tok) {
			idx++
			continue
		}
		break
	}
	return cur[idx:], lastChdir, false, false
}

// ExtractSubshellCommand extracts a nested script command from `bash -c ...`,
// `sh -lc ...`, `powershell -Command ...`, `pwsh -c ...`, or `cmd /c ...`.
func ExtractSubshellCommand(args []ShellWord) (NestedCmd, bool) {
	if len(args) < 2 {
		return NestedCmd{}, false
	}
	base := strings.TrimSuffix(strings.ToLower(ShellTokenBase(args[0].Value)), ".exe")
	joinTail := func(from int) string {
		var parts []string
		for _, a := range args[from:] {
			if a.Value != "" {
				parts = append(parts, a.Value)
			}
		}
		return strings.TrimSpace(strings.Join(parts, " "))
	}

	switch base {
	case "bash", "sh", "zsh", "dash":
		for i := 1; i < len(args); i++ {
			tok := args[i].Value
			if tok == "-c" || (strings.HasPrefix(tok, "-") && !strings.HasPrefix(tok, "--") && strings.ContainsRune(tok[1:], 'c')) {
				next := i + 1
				if next < len(args) && !args[next].StartsQuote && args[next].Value == "--" {
					next++
				}
				if next < len(args) {
					if cmd := strings.TrimSpace(args[next].Value); cmd != "" {
						return NestedCmd{Command: cmd, Shell: ShellPosix}, true
					}
				}
				return NestedCmd{}, false
			}
			if posixValFlags[tok] {
				i++
			} else if !strings.HasPrefix(tok, "-") && !strings.HasPrefix(tok, "+") {
				break
			}
		}
	case "powershell", "pwsh":
		for i := 1; i < len(args); i++ {
			low := strings.ToLower(args[i].Value)
			if low == "-command" || low == "-c" {
				if cmd := joinTail(i + 1); cmd != "" {
					return NestedCmd{Command: cmd, Shell: ShellPowerShell}, true
				}
				return NestedCmd{}, false
			}
			if psValFlags[low] {
				i++
			} else if !strings.HasPrefix(low, "-") {
				break
			}
		}
	case "cmd":
		for i := 1; i < len(args); i++ {
			low := strings.ToLower(args[i].Value)
			if low == "/c" || low == "/k" {
				if cmd := joinTail(i + 1); cmd != "" {
					return NestedCmd{Command: cmd, Shell: ShellAuto}, true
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
