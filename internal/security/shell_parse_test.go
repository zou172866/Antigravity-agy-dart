package security

import (
	"strings"
	"testing"

	"mvdan.cc/sh/v3/syntax"
)

func TestBashNilASTSafetyAndEmptyClauses(t *testing.T) {
	// P0 #1: bare time; and coproc; must never panic and must expose `cat .env`.
	for _, tc := range []struct {
		name string
		cmd  string
	}{
		{"time_empty_then_cat_env", "time; cat .env"},
		{"time_p_empty_then_cat_env", "time -p; cat .env"},
		{"coproc_empty_then_cat_env", "coproc; cat .env"},
		{"time_cat_env", "time cat .env"},
		{"coproc_cat_env", "coproc cat .env"},
		{"time_only", "time"},
		{"coproc_only", "coproc"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := AnalyzeShell(tc.cmd, ShellPosix)
			if strings.Contains(tc.cmd, "cat .env") {
				found := false
				for _, st := range res.Stages {
					if len(st.Args) >= 2 && st.Args[0].Value == "cat" && st.Args[1].Value == ".env" {
						found = true
						break
					}
				}
				if !found {
					t.Fatalf("AnalyzeShell(%q) failed to expose `cat .env`; stages=%+v parseErr=%q", tc.cmd, res.Stages, res.ParseError)
				}
			}
		})
	}

	// Directly invoke bashWalker with nil-populated AST nodes to verify every case guards nil pointers.
	out := ShellAnalysis{Shell: ShellPosix, Inspectable: true}
	w := &bashWalker{src: "", out: &out}
	nilNodes := []*syntax.Stmt{
		nil,
		{Cmd: nil},
		{Cmd: (*syntax.CallExpr)(nil)},
		{Cmd: (*syntax.BinaryCmd)(nil)},
		{Cmd: &syntax.BinaryCmd{Op: syntax.AndStmt, X: nil, Y: nil}},
		{Cmd: &syntax.BinaryCmd{Op: syntax.Pipe, X: nil, Y: nil}},
		{Cmd: (*syntax.Subshell)(nil)},
		{Cmd: &syntax.Subshell{Stmts: []*syntax.Stmt{nil}}},
		{Cmd: (*syntax.Block)(nil)},
		{Cmd: &syntax.Block{Stmts: []*syntax.Stmt{nil}}},
		{Cmd: (*syntax.IfClause)(nil)},
		{Cmd: &syntax.IfClause{Cond: []*syntax.Stmt{nil}, Then: []*syntax.Stmt{nil}, Else: nil}},
		{Cmd: (*syntax.WhileClause)(nil)},
		{Cmd: &syntax.WhileClause{Cond: []*syntax.Stmt{nil}, Do: []*syntax.Stmt{nil}}},
		{Cmd: (*syntax.ForClause)(nil)},
		{Cmd: &syntax.ForClause{Loop: (*syntax.WordIter)(nil), Do: []*syntax.Stmt{nil}}},
		{Cmd: &syntax.ForClause{Loop: (*syntax.CStyleLoop)(nil)}},
		{Cmd: (*syntax.CaseClause)(nil)},
		{Cmd: &syntax.CaseClause{Word: nil, Items: []*syntax.CaseItem{nil, {Patterns: []*syntax.Word{nil}, Stmts: []*syntax.Stmt{nil}}}}},
		{Cmd: (*syntax.DeclClause)(nil)},
		{Cmd: &syntax.DeclClause{Variant: nil, Args: []*syntax.Assign{nil}, Assigns: []*syntax.Assign{nil}}},
		{Cmd: (*syntax.TimeClause)(nil)},
		{Cmd: &syntax.TimeClause{Stmt: nil}},
		{Cmd: (*syntax.CoprocClause)(nil)},
		{Cmd: &syntax.CoprocClause{Name: nil, Stmt: nil}},
		{Cmd: (*syntax.FuncDecl)(nil)},
		{Cmd: &syntax.FuncDecl{Body: nil}},
		{Cmd: (*syntax.TestClause)(nil)},
		{Cmd: (*syntax.ArithmCmd)(nil)},
		{Cmd: (*syntax.LetClause)(nil)},
		{Cmd: (*syntax.TestDecl)(nil)},
		{Cmd: (*syntax.TryClause)(nil)},
		{Cmd: &syntax.TryClause{Try: nil, Always: nil}},
		{Cmd: (*syntax.RepeatClause)(nil)},
	}
	for _, st := range nilNodes {
		w.walkStmt(st, nil, false, 0)
	}
}

func TestBashCmdSubstProcSubstAndANSICMarkUninspectable(t *testing.T) {
	cases := []struct {
		name        string
		cmd         string
		wantDyn     bool
		wantANSIC   bool
		wantNested  string
		wantDecoded string
	}{
		{
			name:       "cmd_subst_dollar_paren",
			cmd:        `cat $(printf .env)`,
			wantDyn:    true,
			wantNested: `printf .env`,
		},
		{
			name:       "cmd_subst_backtick",
			cmd:        "cat `printf .env`",
			wantDyn:    true,
			wantNested: `printf .env`,
		},
		{
			name:       "cmd_subst_in_double_quotes",
			cmd:        `cat "$(printf .env)"`,
			wantDyn:    true,
			wantNested: `printf .env`,
		},
		{
			name:       "proc_subst_in",
			cmd:        `cat <(cat .env)`,
			wantDyn:    true,
			wantNested: `cat .env`,
		},
		{
			name:       "proc_subst_out",
			cmd:        `tee >(cat .env)`,
			wantDyn:    true,
			wantNested: `cat .env`,
		},
		{
			name:        "ansi_c_big_log",
			cmd:         `cat $'big.log'`,
			wantANSIC:   true,
			wantDecoded: `big.log`,
		},
		{
			name:        "ansi_c_hex_env",
			cmd:         `cat $'\x2eenv'`,
			wantANSIC:   true,
			wantDecoded: `.env`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := AnalyzeShell(tc.cmd, ShellPosix)
			if res.Inspectable {
				t.Fatalf("AnalyzeShell(%q).Inspectable = true, want false", tc.cmd)
			}
			if len(res.Stages) == 0 {
				t.Fatalf("AnalyzeShell(%q) produced 0 stages", tc.cmd)
			}
			st := res.Stages[0]
			if st.Inspectable {
				t.Fatalf("stage.Inspectable = true, want false for %q", tc.cmd)
			}
			if len(st.Args) < 2 || st.Args[1].Inspectable {
				t.Fatalf("arg[1].Inspectable = true (or missing), want false for %q: args=%+v", tc.cmd, st.Args)
			}
			if tc.wantDyn && (!st.HasDynSubst || !st.Args[1].HasDynSubst) {
				t.Fatalf("expected HasDynSubst=true for %q: stage=%+v", tc.cmd, st)
			}
			if tc.wantANSIC && (!st.HasANSIC || !st.Args[1].HasANSIC) {
				t.Fatalf("expected HasANSIC=true for %q: stage=%+v", tc.cmd, st)
			}
			if tc.wantDecoded != "" && st.Args[1].Value != tc.wantDecoded {
				t.Fatalf("decoded arg[1].Value = %q, want %q", st.Args[1].Value, tc.wantDecoded)
			}
			if tc.wantNested != "" {
				foundNested := false
				for _, nc := range st.Nested {
					if nc.Command == tc.wantNested && nc.FromSubst {
						foundNested = true
						break
					}
				}
				if !foundNested {
					t.Fatalf("expected nested %q (FromSubst=true), got %+v", tc.wantNested, st.Nested)
				}
			}
		})
	}
}

func TestPowerShellLexerHygiene(t *testing.T) {
	t.Run("double_quote_trailing_backslash_not_bash_escape", func(t *testing.T) {
		cmd := `Set-Location "C:\dir\"; Get-Content .env`
		res := AnalyzeShell(cmd, ShellAuto)
		if res.Shell != ShellPowerShell {
			t.Fatalf("expected ShellPowerShell, got %v", res.Shell)
		}
		if res.ParseError != "" {
			t.Fatalf("unexpected parse error: %q", res.ParseError)
		}
		if len(res.Stages) != 2 {
			t.Fatalf("expected 2 stages, got %d: %+v", len(res.Stages), res.Stages)
		}
		if !res.Stages[0].IsCD || res.Stages[0].CDTarget != `C:\dir\` {
			t.Fatalf("stage 0 expected CDTarget `C:\\dir\\`, got %+v", res.Stages[0])
		}
		if len(res.Stages[1].Args) < 2 || res.Stages[1].Args[0].Value != "Get-Content" || res.Stages[1].Args[1].Value != ".env" {
			t.Fatalf("stage 1 expected Get-Content .env, got %+v", res.Stages[1].Args)
		}
	})

	t.Run("double_quote_backtick_escape", func(t *testing.T) {
		cmd := "Get-Content \"foo`\"bar\"; Get-Content .env"
		res := AnalyzeShell(cmd, ShellPowerShell)
		if res.ParseError != "" || len(res.Stages) != 2 {
			t.Fatalf("expected 2 clean stages, err=%q stages=%+v", res.ParseError, res.Stages)
		}
		if len(res.Stages[0].Args) < 2 || res.Stages[0].Args[1].Value != `foo"bar` {
			t.Fatalf("expected decoded arg `foo\"bar`, got %+v", res.Stages[0].Args)
		}
		if len(res.Stages[1].Args) < 2 || res.Stages[1].Args[1].Value != ".env" {
			t.Fatalf("expected stage 1 target .env, got %+v", res.Stages[1].Args)
		}
	})

	t.Run("unquoted_backtick_space_escape", func(t *testing.T) {
		cmd := "cat my` file.txt"
		res := AnalyzeShell(cmd, ShellAuto)
		if res.Shell != ShellPowerShell {
			t.Fatalf("expected ShellPowerShell, got %v", res.Shell)
		}
		if len(res.Stages) != 1 || len(res.Stages[0].Args) != 2 || res.Stages[0].Args[1].Value != "my file.txt" {
			t.Fatalf("expected arg `my file.txt`, got %+v", res.Stages)
		}
	})

	t.Run("cd_and_set_location_emit_nested_commands", func(t *testing.T) {
		for _, cmd := range []string{
			`Set-Location $(Get-Content .env)`,
			`Set-Location (Get-Content .env)`,
			`cd $(Get-Content .env)`,
			`cd "$(Get-Content .env)"`,
		} {
			res := AnalyzeShell(cmd, ShellPowerShell)
			if len(res.Stages) == 0 {
				t.Fatalf("%q: expected stage", cmd)
			}
			st := res.Stages[0]
			if !st.IsCD {
				t.Fatalf("%q: expected IsCD=true", cmd)
			}
			if st.Inspectable {
				t.Fatalf("%q: expected Inspectable=false", cmd)
			}
			found := false
			for _, nc := range st.Nested {
				if nc.Command == "Get-Content .env" {
					found = true
					break
				}
			}
			if !found {
				t.Fatalf("%q: expected nested `Get-Content .env`, got %+v", cmd, st.Nested)
			}
		}
	})
}

func TestConservativeTokenExtraction(t *testing.T) {
	toks := ExtractConservativeTokens(`cat $'big.log' $(printf .env) $'\x2eenv'`)
	has := func(want string) bool {
		for _, tok := range toks {
			if tok == want {
				return true
			}
		}
		return false
	}
	for _, want := range []string{"cat", "big.log", ".env"} {
		if !has(want) {
			t.Fatalf("ExtractConservativeTokens missing %q in %#v", want, toks)
		}
	}
}
