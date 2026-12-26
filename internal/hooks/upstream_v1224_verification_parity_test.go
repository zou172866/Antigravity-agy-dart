package hooks

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"agy-dart/internal/checkid"
	"agy-dart/internal/config"
	"agy-dart/internal/contexttools"
	"agy-dart/internal/fasttools"
	"agy-dart/internal/handoff"
	"agy-dart/internal/identity"
	"agy-dart/internal/index"
	"agy-dart/internal/mcp"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/sqlite"
	"agy-dart/internal/store"
	"agy-dart/internal/transcript"
	"agy-dart/internal/utf8cap"
	"agy-dart/internal/workspace"
)

func TestUpstreamV1224VerificationRecovery(t *testing.T) {
	const testCmd = "node --test tests/payments.test.js"
	const multiCmd = testCmd + "\nnode --test tests/payment-2.test.js"

	type checkDef struct {
		Name    string
		Command string
		Cwd     string
	}
	checkA := checkDef{Name: "suite-a", Command: testCmd, Cwd: "A"}
	checkB := checkDef{Name: "suite-b", Command: testCmd, Cwd: "B"}
	checkSuite := checkDef{Name: "suite", Command: multiCmd}
	checkOther := checkDef{Name: "other", Command: "node --test tests/other.test.js"}

	type replayCall struct {
		name    string
		args    map[string]any
		content string
	}

	makeRun := func(commands []checkDef, failed *checkDef, header string) replayCall {
		total := len(commands)
		summary := header
		if summary == "" {
			if failed != nil {
				summary = fmt.Sprintf("Checks: %d/%d passed, 1 failed", total-1, total)
			} else {
				summary = fmt.Sprintf("Checks: %d/%d passed", total, total)
			}
		}
		var blocks []string
		var rawCmds []any
		for _, c := range commands {
			isFail := failed != nil && *failed == c
			badge := "PASS"
			body := "ok"
			if isFail {
				badge = "FAIL (exit 1)"
				body = "AssertionError"
			}
			blocks = append(blocks, fmt.Sprintf("## [%s] %s\n$ %s\n%s", badge, c.Name, c.Command, body))
			m := map[string]any{"name": c.Name, "command": c.Command}
			if c.Cwd != "" {
				m["cwd"] = c.Cwd
			}
			rawCmds = append(rawCmds, m)
		}
		return replayCall{
			name:    "run_checks",
			args:    map[string]any{"commands": rawCmds},
			content: strings.Join(append([]string{summary}, blocks...), "\n\n"),
		}
	}

	makeVerify := func(cwd string, fail bool) replayCall {
		badge := "PASS"
		body := "ok"
		if fail {
			badge = "FAIL (exit 1)"
			body = "AssertionError"
		}
		return replayCall{
			name:    "apply_edits",
			args:    map[string]any{"verify": map[string]any{"command": testCmd, "cwd": cwd}},
			content: fmt.Sprintf("Verify [%s in 42ms] `%s`:\n%s", badge, testCmd, body),
		}
	}

	replay := func(t *testing.T, calls []replayCall, remaining int) []store.UnresolvedFailure {
		t.Helper()
		ws := t.TempDir()
		dbPath := filepath.Join(ws, "state.sqlite")
		db, err := store.Open(pathutil.Abs(dbPath), store.CreateIfMissing, store.HookProfile)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = db.Close() }()

		sid := identity.SessionID("verification-recovery")
		var rows []json.RawMessage
		for _, rc := range calls {
			n := len(rows) + 1
			id := fmt.Sprintf("call-%d", n)
			bare := stripHostNamespace(rc.name)
			recordToolVerification(db, Call{
				ID:     identity.Identity{Session: sid, Direct: identity.ConvID(sid)},
				CwdRaw: ws,
				Tool: &ToolCall{
					Name:    rc.name,
					RawName: rc.name,
					Args:    rc.args,
				},
				Result: &ToolResult{
					Output: rc.content,
				},
			}, bare)

			pRow, _ := json.Marshal(map[string]any{
				"type":       "PLANNER_RESPONSE",
				"step_index": n,
				"tool_calls": []any{map[string]any{"id": id, "name": rc.name, "args": rc.args}},
			})
			rRow, _ := json.Marshal(map[string]any{
				"type":         "TOOL_RESULT",
				"step_index":   n + 1,
				"tool_call_id": id,
				"content":      rc.content,
			})
			rows = append(rows, pRow, rRow)
		}

		cp, err := db.Checkpoint(sid)
		if err != nil {
			t.Fatal(err)
		}
		var ledger []store.UnresolvedFailure
		if cp.LastTest != nil {
			ledger = cp.LastTest.UnresolvedFailures
		}
		live := transcript.AnalyzeCheckStatus(rows, ws).UnresolvedFailures
		anchor := buildAnchorForSession(db, Call{
			ID:     identity.Identity{Session: sid, Direct: identity.ConvID(sid)},
			CwdRaw: ws,
		}, "", 2000, 0, nil)

		if len(ledger) != remaining || len(live) != remaining || strings.Contains(anchor, "Failing checks") != (remaining > 0) {
			t.Fatalf("mismatch: ledger=%d live=%d hasFailingAnchor=%v want=%d\nanchor=%s",
				len(ledger), len(live), strings.Contains(anchor, "Failing checks"), remaining, anchor)
		}
		for i := range live {
			if live[i].CheckKey != ledger[i].CheckKey {
				t.Fatalf("checkKey[%d] live=%q ledger=%q", i, live[i].CheckKey, ledger[i].CheckKey)
			}
		}
		return ledger
	}

	t.Run("inline_verify_matches_a_check_in_the_same_directory_in_either_order", func(t *testing.T) {
		replay(t, []replayCall{makeRun([]checkDef{checkA}, &checkA, ""), makeVerify("A", false)}, 0)
		replay(t, []replayCall{makeVerify("A", true), makeRun([]checkDef{checkA}, nil, "")}, 0)
	})

	t.Run("compact_multiline_pass_in_mixed_receipt_only_resolves_that_command", func(t *testing.T) {
		checks := replayCall{
			name: "run_checks",
			args: map[string]any{
				"commands": []any{
					map[string]any{"name": checkSuite.Name, "command": checkSuite.Command},
					map[string]any{"name": checkOther.Name, "command": checkOther.Command},
				},
			},
			content: strings.ReplaceAll(strings.Join([]string{
				"Checks: 1/2 passed, 1 failed",
				"- [PASS 17ms] suite (`" + multiCmd + "`): ok",
				"## [FAIL (exit 1)] other\n$ " + checkOther.Command + "\nAssertionError",
			}, "\n\n"), "\n", "\r\n"),
		}
		open := replay(t, []replayCall{makeRun([]checkDef{checkSuite}, &checkSuite, ""), checks}, 1)
		if open[0].Command != checkOther.Command {
			t.Fatalf("expected open command %q, got %q", checkOther.Command, open[0].Command)
		}
	})

	t.Run("cut_off_multiline_echo_cannot_be_assigned_to_another_named_check", func(t *testing.T) {
		failed := checkA
		failed.Command = multiCmd
		partial := makeRun([]checkDef{failed, checkB}, &failed, "")
		partial.content = strings.ReplaceAll(partial.content, "\nnode --test tests/payment-2.test.js", "")
		open := replay(t, []replayCall{partial, makeRun([]checkDef{checkB}, nil, "")}, 1)
		if !open[0].MissingDetails {
			t.Fatalf("expected MissingDetails=true, got %+v", open[0])
		}
	})

	t.Run("inline_verification_resolves_cwd_relative_to_apply_edits_including_wrapped_calls", func(t *testing.T) {
		v := makeVerify("A", false)
		innerArgs := map[string]any{}
		for k, val := range v.args {
			innerArgs[k] = val
		}
		innerArgs["cwd"] = "packages"
		rawInner, _ := json.Marshal(innerArgs)
		indirect := replayCall{
			name:    "call_mcp_tool",
			args:    map[string]any{"ToolName": v.name, "Arguments": string(rawInner)},
			content: v.content,
		}
		target := checkA
		target.Cwd = filepath.Join("packages", "A")
		replay(t, []replayCall{makeRun([]checkDef{checkA}, &checkA, ""), indirect}, 1)
		replay(t, []replayCall{makeRun([]checkDef{target}, &target, ""), indirect}, 0)
	})

	t.Run("inline_verify_in_another_package_cannot_resolve_root_failure", func(t *testing.T) {
		root := checkDef{Name: "root", Command: testCmd}
		replay(t, []replayCall{makeRun([]checkDef{root}, &root, ""), makeVerify("B", false)}, 1)
	})

	t.Run("successful_retry_of_full_multiline_check_resolves_its_failure", func(t *testing.T) {
		replay(t, []replayCall{
			makeRun([]checkDef{checkSuite, checkOther}, &checkSuite, ""),
			makeRun([]checkDef{checkSuite}, nil, ""),
		}, 0)
	})

	t.Run("first_line_lookalike_in_another_directory_cannot_replace_multiline_check", func(t *testing.T) {
		failed := checkA
		failed.Command = multiCmd
		open := replay(t, []replayCall{
			makeRun([]checkDef{failed, checkB}, &failed, ""),
			makeRun([]checkDef{checkB}, nil, ""),
		}, 1)
		if open[0].Command != multiCmd {
			t.Fatalf("expected open command %q, got %q", multiCmd, open[0].Command)
		}
	})

	fastFixture := func(t *testing.T) (string, func(toolName string, args map[string]any) store.VerificationSlot) {
		t.Helper()
		ws := t.TempDir()
		dbPath := filepath.Join(ws, "db.sqlite")
		sid := identity.SessionID("fast-verification-isolation")
		callTool := func(toolName string, args map[string]any) store.VerificationSlot {
			db, err := store.Open(pathutil.Abs(dbPath), store.CreateIfMissing, store.ServerProfile)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = db.Close() }()

			env := &config.MapEnv{
				Vars:    map[string]string{"AGY_DART_DB_PATH": dbPath},
				HomeDir: ws,
				CwdDir:  ws,
			}
			cfg := config.NewProvider(env)
			tools := fasttools.Tools(fasttools.Deps{
				Config:    cfg,
				Pool:      index.NewPool(2, index.DefaultFullBudgetBytes),
				Workspace: workspace.NewResolver(cfg, nil),
				Store:     func() (*store.DB, error) { return db, nil },
				Cache:     fasttools.NewSearchCache(),
			})
			var target mcp.Tool
			found := false
			for _, tl := range tools {
				if tl.Name == toolName {
					target = tl
					found = true
					break
				}
			}
			if !found {
				t.Fatalf("missing fast tool %q", toolName)
			}
			callArgs := map[string]any{"cwd": ws}
			for k, v := range args {
				callArgs[k] = v
			}
			rawArgs, _ := json.Marshal(callArgs)
			res := target.Call(context.Background(), mcp.Call{
				Args: rawArgs,
				Meta: mcp.Meta{ConversationID: string(sid)},
			}).Fit(utf8cap.Budget(8800))
			if res.IsError {
				t.Fatalf("%s returned error: %s", toolName, res.Text)
			}
			cp, err := db.Checkpoint(sid)
			if err != nil {
				t.Fatal(err)
			}
			if cp.LastTest == nil {
				t.Fatalf("expected non-nil LastTest after %s", toolName)
			}
			rawSlot, _ := json.Marshal(cp.LastTest)
			if strings.Contains(string(rawSlot), "package-private") {
				t.Fatalf("checkpoint leaked private directory name: %s", string(rawSlot))
			}
			return *cp.LastTest
		}
		return ws, callTool
	}

	t.Run("fast_mcp_alone_preserves_scoped_verification_keys_and_redacts_checkpoint_across_restarts", func(t *testing.T) {
		ws, callTool := fastFixture(t)
		const goTestCmd = "go test ."
		const testFile = "payments_test.go"
		packages := []string{"package-private-a", "package-private-b"}
		var commands []any
		for idx, dir := range packages {
			pkgDir := filepath.Join(ws, dir)
			if err := os.MkdirAll(pkgDir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(pkgDir, "go.mod"), []byte("module example.com/pkg\n\ngo 1.22\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			body := "package pkg\nimport \"testing\"\nfunc TestPay(t *testing.T) {\n\t// ok\n}\n"
			if idx == 0 {
				body = "package pkg\nimport \"testing\"\nfunc TestPay(t *testing.T) {\n\tt.Fatal(\"fail\")\n}\n"
			}
			if err := os.WriteFile(filepath.Join(pkgDir, testFile), []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
			commands = append(commands, map[string]any{"name": "same", "command": goTestCmd, "cwd": dir})
		}
		first := callTool("run_checks", map[string]any{"commands": commands})
		if first.UnresolvedCount != 1 || len(first.UnresolvedFailures) != 1 || first.UnresolvedFailures[0].Command != goTestCmd {
			t.Fatalf("expected 1 unresolved failure for %q, got %+v", goTestCmd, first)
		}
		partial := callTool("run_checks", map[string]any{"commands": []any{commands[1]}})
		if !partial.OK || partial.UnresolvedCount != 1 {
			t.Fatalf("expected partial pass with 1 unresolved failure, got %+v", partial)
		}
		fixed := callTool("apply_edits", map[string]any{
			"edits": []any{map[string]any{
				"path":  packages[0] + "/" + testFile,
				"hunks": []any{map[string]any{"target": `t.Fatal("fail")`, "replacement": "// ok"}},
			}},
			"verify": map[string]any{"cwd": packages[0], "command": goTestCmd},
		})
		if !fixed.OK || fixed.UnresolvedCount != 0 {
			t.Fatalf("expected fixed.OK=true and UnresolvedCount=0, got %+v", fixed)
		}
	})

	t.Run("green_summary_cannot_hide_a_failed_block", func(t *testing.T) {
		conflict := makeRun([]checkDef{checkSuite, checkOther}, &checkOther, "Checks: 2/2 passed")
		open := replay(t, []replayCall{makeRun([]checkDef{checkOther}, &checkOther, ""), conflict}, 1)
		if open[0].Command != checkOther.Command {
			t.Fatalf("expected open command %q, got %q", checkOther.Command, open[0].Command)
		}
	})

	t.Run("real_fast_mcp_compact_and_full_receipts_preserve_separate_errors_through_restarts", func(t *testing.T) {
		ws, callTool := fastFixture(t)
		ext := ""
		if runtime.GOOS == "windows" {
			ext = ".exe"
		}
		buildProg := func(name, errMsg string, code int) string {
			src := filepath.Join(ws, name+".go")
			bin := filepath.Join(ws, name+ext)
			codeText := fmt.Sprintf("package main\nimport (\n\t\"fmt\"\n\t\"os\"\n)\nfunc main() {\n\tfmt.Fprintln(os.Stderr, %q)\n\tos.Exit(%d)\n}\n", errMsg, code)
			if err := os.WriteFile(src, []byte(codeText), 0o644); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("go", "build", "-o", bin, src)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("go build %s failed: %v\n%s", name, err, string(out))
			}
			return "./" + name + ext
		}

		for _, outputMode := range []string{"compact", "full"} {
			cmdA := buildProg("chk_a", "Error: "+outputMode+"_a", 2)
			cmdB := buildProg("chk_b", "Error: "+outputMode+"_b", 3)
			cmds := []any{
				map[string]any{"name": "a", "command": cmdA},
				map[string]any{"name": "b", "command": cmdB},
			}
			failed := callTool("run_checks", map[string]any{"commands": cmds, "outputMode": outputMode})
			if len(failed.UnresolvedFailures) != 2 {
				t.Fatalf("%s expected 2 failures, got %+v", outputMode, failed.UnresolvedFailures)
			}
			f0, f1 := failed.UnresolvedFailures[0], failed.UnresolvedFailures[1]
			if f0.ExitCode == nil || *f0.ExitCode != 2 || f0.FailureExcerpt != "Error: "+outputMode+"_a" ||
				f1.ExitCode == nil || *f1.ExitCode != 3 || f1.FailureExcerpt != "Error: "+outputMode+"_b" {
				t.Fatalf("%s unexpected failure details: f0=%+v f1=%+v", outputMode, f0, f1)
			}

			// Fix a to exit 0 and re-run only a.
			okSrc := filepath.Join(ws, "chk_a.go")
			if err := os.WriteFile(okSrc, []byte("package main\nfunc main() {}\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			if out, err := exec.Command("go", "build", "-o", filepath.Join(ws, "chk_a"+ext), okSrc).CombinedOutput(); err != nil {
				t.Fatalf("rebuild a failed: %v\n%s", err, string(out))
			}
			remaining := callTool("run_checks", map[string]any{"commands": cmds[:1], "outputMode": outputMode})
			if remaining.UnresolvedCount != 1 || len(remaining.UnresolvedFailures) != 1 {
				t.Fatalf("%s expected 1 remaining failure, got %+v", outputMode, remaining)
			}
			rem := remaining.UnresolvedFailures[0]
			if rem.FailureExcerpt != "Error: "+outputMode+"_b" || rem.ExitCode == nil || *rem.ExitCode != 3 {
				t.Fatalf("%s unexpected remaining failure: %+v", outputMode, rem)
			}
		}
	})

	type failureReplayHarness struct {
		record func(commands []checkDef, results [][2]string) store.SessionCheckpoint
		resume func() store.SessionCheckpoint
		cwd    string
	}

	newFailureReplay := func(t *testing.T) failureReplayHarness {
		t.Helper()
		cwd := t.TempDir()
		sid := identity.SessionID("failure-replay")
		dbPath := filepath.Join(cwd, "state.sqlite")
		db, err := store.Open(pathutil.Abs(dbPath), store.CreateIfMissing, store.ServerProfile)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Close() })

		record := func(commands []checkDef, results [][2]string) store.SessionCheckpoint {
			passed := 0
			for _, r := range results {
				if r[0] == "PASS" {
					passed++
				}
			}
			parts := []string{fmt.Sprintf("Checks: %d/%d passed, %d failed (wall: 67ms)", passed, len(commands), len(commands)-passed)}
			var rawCmds []any
			for i, c := range commands {
				m := map[string]any{"name": c.Name, "command": c.Command}
				if c.Cwd != "" {
					m["cwd"] = c.Cwd
				}
				rawCmds = append(rawCmds, m)
				if i < len(results) {
					parts = append(parts, fmt.Sprintf("## [%s] %s (31ms)\n$ %s\n%s", results[i][0], c.Name, c.Command, results[i][1]))
				}
			}
			recordToolVerification(db, Call{
				ID:     identity.Identity{Session: sid, Direct: identity.ConvID(sid)},
				CwdRaw: cwd,
				Tool: &ToolCall{
					Name:    "run_checks",
					RawName: "run_checks",
					Args:    map[string]any{"commands": rawCmds, "cwd": cwd},
				},
				Result: &ToolResult{
					Output: strings.Join(parts, "\n\n"),
				},
			}, "run_checks")
			cp, err := db.Checkpoint(sid)
			if err != nil {
				t.Fatal(err)
			}
			return cp
		}

		resume := func() store.SessionCheckpoint {
			_ = db.Close()
			var err error
			db, err = store.Open(pathutil.Abs(dbPath), store.MustExist, store.ServerProfile)
			if err != nil {
				t.Fatal(err)
			}
			d := contexttools.Deps{
				Store:                    func() (*store.DB, error) { return db, nil },
				Env:                      &config.MapEnv{Vars: map[string]string{"AGY_DART_DB_PATH": dbPath}, HomeDir: cwd, CwdDir: cwd},
				DisableDefaultBrainRoots: true,
			}
			var resumeTool mcp.Tool
			for _, tl := range contexttools.Tools(d) {
				if tl.Name == "ctx_resume" {
					resumeTool = tl
					break
				}
			}
			argsJSON, _ := json.Marshal(map[string]any{"cwd": cwd, "sessionId": string(sid)})
			pay := resumeTool.Call(context.Background(), mcp.Call{
				Args: argsJSON,
				Meta: mcp.Meta{ConversationID: string(sid)},
			}).Fit(utf8cap.Budget(8800))
			var out struct {
				SessionCheckpoint store.SessionCheckpoint `json:"sessionCheckpoint"`
			}
			if err := json.Unmarshal([]byte(pay.Text), &out); err != nil {
				t.Fatalf("unmarshal ctx_resume: %v (%s)", err, pay.Text)
			}
			return out.SessionCheckpoint
		}

		return failureReplayHarness{record: record, resume: resume, cwd: cwd}
	}

	failA := [2]string{"FAIL (exit 1)", "Error: FAIL_A"}
	failB := [2]string{"FAIL (exit 2)", "Error: FAIL_B"}
	okRes := [2]string{"PASS", "ok"}

	t.Run("same_command_in_two_directories_retains_only_surviving_error_after_retry_and_restart", func(t *testing.T) {
		h := newFailureReplay(t)
		bSameName := checkB
		bSameName.Name = checkA.Name
		first := h.record([]checkDef{checkA, bSameName}, [][2]string{failA, failB})
		if len(first.LastTest.UnresolvedFailures) != 2 ||
			*first.LastTest.UnresolvedFailures[0].ExitCode != 1 || first.LastTest.UnresolvedFailures[0].FailureExcerpt != failA[1] ||
			*first.LastTest.UnresolvedFailures[1].ExitCode != 2 || first.LastTest.UnresolvedFailures[1].FailureExcerpt != failB[1] {
			t.Fatalf("unexpected first unresolved failures: %+v", first.LastTest)
		}
		h.record([]checkDef{checkA}, [][2]string{okRes})
		cp := h.resume()
		if !cp.LastTest.OK || cp.LastTest.UnresolvedCount != 1 || len(cp.LastTest.UnresolvedFailures) != 1 {
			t.Fatalf("expected OK=true, UnresolvedCount=1, got %+v", cp.LastTest)
		}
		rem := cp.LastTest.UnresolvedFailures[0]
		if rem.ExitCode == nil || *rem.ExitCode != 2 || rem.FailureExcerpt != failB[1] {
			t.Fatalf("unexpected remaining failure: %+v", rem)
		}
		rawCP, _ := json.Marshal(cp)
		if strings.Contains(string(rawCP), "FAIL_A") {
			t.Fatalf("checkpoint leaked FAIL_A: %s", string(rawCP))
		}
		db, err := store.Open(pathutil.Abs(filepath.Join(h.cwd, "state.sqlite")), store.MustExist, store.HookProfile)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = db.Close() }()
		anchor := buildAnchorForSession(db, Call{ID: identity.Identity{Session: "failure-replay", Direct: "failure-replay"}, CwdRaw: h.cwd}, "", 2000, 0, nil)
		if !strings.Contains(anchor, "FAIL_B") {
			t.Fatalf("expected anchor to mention FAIL_B, got %s", anchor)
		}
	})

	t.Run("mixed_test_and_build_failures_keep_independent_reasons_across_slots", func(t *testing.T) {
		h := newFailureReplay(t)
		lint := checkDef{Name: "lint", Command: "npm run lint"}
		unit := checkDef{Name: "test", Command: "npm test"}
		first := h.record([]checkDef{unit, lint}, [][2]string{failA, failB})
		rawTest, _ := json.Marshal(first.LastTest)
		rawBuild, _ := json.Marshal(first.LastBuild)
		if strings.Contains(string(rawTest), "FAIL_B") || strings.Contains(string(rawBuild), "FAIL_A") {
			t.Fatalf("cross-slot leak: test=%s build=%s", string(rawTest), string(rawBuild))
		}
		if first.LastBuild.ExitCode == nil || *first.LastBuild.ExitCode != 2 || first.LastBuild.FailureExcerpt != failB[1] {
			t.Fatalf("unexpected lastBuild: %+v", first.LastBuild)
		}
		h.record([]checkDef{unit}, [][2]string{okRes})
		cp := h.resume()
		if cp.LastBuild == nil || cp.LastBuild.UnresolvedCount != 1 {
			t.Fatalf("expected lastBuild unresolvedCount=1, got %+v", cp.LastBuild)
		}
		rawCP, _ := json.Marshal(cp)
		if strings.Contains(string(rawCP), "FAIL_A") {
			t.Fatalf("checkpoint leaked FAIL_A: %s", string(rawCP))
		}
		db, err := store.Open(pathutil.Abs(filepath.Join(h.cwd, "state.sqlite")), store.MustExist, store.HookProfile)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = db.Close() }()
		anchor := buildAnchorForSession(db, Call{ID: identity.Identity{Session: "failure-replay", Direct: "failure-replay"}, CwdRaw: h.cwd}, "", 2000, 0, nil)
		if !strings.Contains(anchor, "FAIL_B") {
			t.Fatalf("expected anchor to mention FAIL_B, got %s", anchor)
		}
	})

	t.Run("mixed_test_pass_and_lint_fail_keep_own_check_identity_across_restart_resume_and_brief", func(t *testing.T) {
		h := newFailureReplay(t)
		subTest := filepath.Join(h.cwd, "pkg-test")
		subLint := filepath.Join(h.cwd, "pkg-lint")
		unit := checkDef{Name: "test", Command: "npm test", Cwd: subTest}
		lint := checkDef{Name: "lint", Command: "npm run lint", Cwd: subLint}
		first := h.record([]checkDef{unit, lint}, [][2]string{okRes, {"FAIL (exit 2)", "ERR_LINT"}})
		if first.LastTest == nil || !first.LastTest.OK || first.LastTest.Command != "npm test" || first.LastTest.Name != "test" || first.LastTest.ExitCode == nil || *first.LastTest.ExitCode != 0 || first.LastTest.FailureExcerpt != "" {
			t.Fatalf("expected lastTest to reflect passing npm test, got %+v", first.LastTest)
		}
		if first.LastBuild == nil || first.LastBuild.OK || first.LastBuild.Command != "npm run lint" || first.LastBuild.Name != "lint" || first.LastBuild.ExitCode == nil || *first.LastBuild.ExitCode != 2 || first.LastBuild.FailureExcerpt != "ERR_LINT" {
			t.Fatalf("expected lastBuild to reflect failing npm run lint, got %+v", first.LastBuild)
		}
		wantTestKey := store.ExtractCheckIdentityWithCwd("test", "run_checks", "npm test", checkid.CheckDirectoryKey(subTest, h.cwd)).CheckKey
		wantBuildKey := store.ExtractCheckIdentityWithCwd("build", "run_checks", "npm run lint", checkid.CheckDirectoryKey(subLint, h.cwd)).CheckKey
		if first.LastTest.CheckKey != wantTestKey || first.LastBuild.CheckKey != wantBuildKey {
			t.Fatalf("expected exact cwd-scoped checkKeys test=%q build=%q, got test=%q build=%q", wantTestKey, wantBuildKey, first.LastTest.CheckKey, first.LastBuild.CheckKey)
		}

		cp := h.resume()
		if cp.LastTest == nil || !cp.LastTest.OK || cp.LastTest.Command != "npm test" || cp.LastTest.Name != "test" || cp.LastTest.CheckKey != first.LastTest.CheckKey {
			t.Fatalf("resume lastTest drifted: %+v", cp.LastTest)
		}
		if cp.LastBuild == nil || cp.LastBuild.OK || cp.LastBuild.Command != "npm run lint" || cp.LastBuild.Name != "lint" || cp.LastBuild.ExitCode == nil || *cp.LastBuild.ExitCode != 2 || cp.LastBuild.FailureExcerpt != "ERR_LINT" || cp.LastBuild.CheckKey != first.LastBuild.CheckKey {
			t.Fatalf("resume lastBuild drifted: %+v", cp.LastBuild)
		}

		db, err := store.Open(pathutil.Abs(filepath.Join(h.cwd, "state.sqlite")), store.MustExist, store.HookProfile)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = db.Close() }()
		brief := handoff.BuildBrief(context.Background(), db.Q, handoff.BriefOptions{
			SessionID: "failure-replay",
			Workspace: h.cwd,
		})
		if !strings.Contains(brief.Markdown, "**Last Test**: PASS (exit 0) `npm test`") {
			t.Fatalf("expected Last Test PASS npm test in brief markdown, got:\n%s", brief.Markdown)
		}
		if !strings.Contains(brief.Markdown, "**Last Build**: FAIL (exit 2) `npm run lint`") || !strings.Contains(brief.Markdown, "ERR_LINT") {
			t.Fatalf("expected Last Build FAIL npm run lint + ERR_LINT in brief markdown, got:\n%s", brief.Markdown)
		}
	})

	t.Run("mixed_test_fail_and_build_pass_keep_own_check_identity_across_restart_resume_and_brief", func(t *testing.T) {
		h := newFailureReplay(t)
		subTest := filepath.Join(h.cwd, "pkg-unit")
		subBuild := filepath.Join(h.cwd, "pkg-build")
		unit := checkDef{Name: "test", Command: "npm test", Cwd: subTest}
		bld := checkDef{Name: "build", Command: "npm run build", Cwd: subBuild}
		first := h.record([]checkDef{unit, bld}, [][2]string{{"FAIL (exit 1)", "ERR_TEST"}, okRes})
		if first.LastTest == nil || first.LastTest.OK || first.LastTest.Command != "npm test" || first.LastTest.Name != "test" || first.LastTest.ExitCode == nil || *first.LastTest.ExitCode != 1 || first.LastTest.FailureExcerpt != "ERR_TEST" {
			t.Fatalf("expected lastTest to reflect failing npm test, got %+v", first.LastTest)
		}
		if first.LastBuild == nil || !first.LastBuild.OK || first.LastBuild.Command != "npm run build" || first.LastBuild.Name != "build" || first.LastBuild.ExitCode == nil || *first.LastBuild.ExitCode != 0 || first.LastBuild.FailureExcerpt != "" {
			t.Fatalf("expected lastBuild to reflect passing npm run build, got %+v", first.LastBuild)
		}
		wantTestKey := store.ExtractCheckIdentityWithCwd("test", "run_checks", "npm test", checkid.CheckDirectoryKey(subTest, h.cwd)).CheckKey
		wantBuildKey := store.ExtractCheckIdentityWithCwd("build", "run_checks", "npm run build", checkid.CheckDirectoryKey(subBuild, h.cwd)).CheckKey
		if first.LastTest.CheckKey != wantTestKey || first.LastBuild.CheckKey != wantBuildKey {
			t.Fatalf("expected exact cwd-scoped checkKeys test=%q build=%q, got test=%q build=%q", wantTestKey, wantBuildKey, first.LastTest.CheckKey, first.LastBuild.CheckKey)
		}

		cp := h.resume()
		if cp.LastTest == nil || cp.LastTest.OK || cp.LastTest.Command != "npm test" || cp.LastTest.CheckKey != first.LastTest.CheckKey {
			t.Fatalf("resume lastTest drifted: %+v", cp.LastTest)
		}
		if cp.LastBuild == nil || !cp.LastBuild.OK || cp.LastBuild.Command != "npm run build" || cp.LastBuild.CheckKey != first.LastBuild.CheckKey {
			t.Fatalf("resume lastBuild drifted: %+v", cp.LastBuild)
		}

		db, err := store.Open(pathutil.Abs(filepath.Join(h.cwd, "state.sqlite")), store.MustExist, store.HookProfile)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = db.Close() }()
		brief := handoff.BuildBrief(context.Background(), db.Q, handoff.BriefOptions{
			SessionID: "failure-replay",
			Workspace: h.cwd,
		})
		if !strings.Contains(brief.Markdown, "**Last Test**: FAIL (exit 1) `npm test`") || !strings.Contains(brief.Markdown, "ERR_TEST") {
			t.Fatalf("expected Last Test FAIL npm test + ERR_TEST in brief markdown, got:\n%s", brief.Markdown)
		}
		if !strings.Contains(brief.Markdown, "**Last Build**: PASS (exit 0) `npm run build`") {
			t.Fatalf("expected Last Build PASS npm run build in brief markdown, got:\n%s", brief.Markdown)
		}
	})

	t.Run("missing_output_unreported_exit_codes_and_omitted_checks_cannot_borrow_another_error", func(t *testing.T) {
		h := newFailureReplay(t)
		var checks []checkDef
		for i := 0; i < 5; i++ {
			checks = append(checks, checkDef{Name: fmt.Sprintf("unit%d", i), Command: fmt.Sprintf("node --test t%d.js", i)})
		}
		h.record(checks, [][2]string{
			{"PASS", "ok"},
			{"ERROR", "spawn error: unavailable"},
			{"FAIL (exit 4)", ""},
			{"FAIL (exit 7)", "Error: visible_B\nAPI_KEY=shouldNotEscape123456789"},
		})
		cp := h.resume()
		lt := cp.LastTest
		if lt == nil || lt.UnresolvedCount != 4 {
			t.Fatalf("expected unresolvedCount=4, got %+v", lt)
		}
		rawLT, _ := json.Marshal(lt)
		if strings.Contains(string(rawLT), "shouldNotEscape") {
			t.Fatalf("secret leaked in lastTest: %s", string(rawLT))
		}
		byName := map[string]store.UnresolvedFailure{}
		hasEmptyMissing := false
		for _, f := range lt.UnresolvedFailures {
			byName[f.Name] = f
			if f.MissingDetails && f.FailureExcerpt == "" {
				hasEmptyMissing = true
			}
		}
		if u1 := byName["unit1"]; u1.ExitCode != nil || strings.Contains(u1.FailureExcerpt, "visible_B") {
			t.Fatalf("unexpected unit1: %+v", u1)
		}
		if u2 := byName["unit2"]; u2.ExitCode == nil || *u2.ExitCode != 4 || u2.FailureExcerpt != "" {
			t.Fatalf("unexpected unit2: %+v", u2)
		}
		if u3 := byName["unit3"]; u3.ExitCode == nil || *u3.ExitCode != 7 || !strings.Contains(u3.FailureExcerpt, "visible_B") {
			t.Fatalf("unexpected unit3: %+v", u3)
		}
		if !hasEmptyMissing {
			t.Fatalf("expected an unresolved failure with MissingDetails=true and empty FailureExcerpt: %+v", lt.UnresolvedFailures)
		}
	})

	t.Run("timed_out_check_does_not_shift_failure_details_and_later_retries_keep_correct_build_at_top", func(t *testing.T) {
		h := newFailureReplay(t)
		build := checkDef{Name: "build", Command: "npm run build"}
		lint := checkDef{Name: "lint", Command: "npm run lint"}
		unit := checkDef{Name: "test", Command: "npm test"}
		h.record([]checkDef{unit, build, lint}, [][2]string{{"TIMEOUT", "timed out"}, failA, failB})
		h.record([]checkDef{unit, build}, [][2]string{okRes, okRes})
		cp := h.resume()
		lb := cp.LastBuild
		if lb == nil || lb.UnresolvedCount != 1 || lb.Command != lint.Command || lb.ExitCode == nil || *lb.ExitCode != 2 || lb.FailureExcerpt != failB[1] {
			t.Fatalf("unexpected lastBuild: %+v", lb)
		}
		rawLB, _ := json.Marshal(lb)
		if strings.Contains(string(rawLB), "FAIL_A") {
			t.Fatalf("lastBuild leaked FAIL_A: %s", string(rawLB))
		}
	})

	t.Run("live_transcript_distinguishes_spawn_failure_without_code_from_explicit_exit", func(t *testing.T) {
		args := map[string]any{
			"commands": []any{
				map[string]any{"name": checkA.Name, "command": checkA.Command, "cwd": checkA.Cwd},
				map[string]any{"name": checkOther.Name, "command": checkOther.Command},
			},
		}
		content := strings.Join([]string{
			"Checks: 0/2 passed, 2 failed",
			"## [ERROR 2ms] suite-a\n$ " + checkA.Command + "\nspawn error: unavailable",
			"## [FAIL (exit 7) 5ms] other\n$ " + checkOther.Command + "\nError: FAIL_B",
		}, "\n\n")
		pRow, _ := json.Marshal(map[string]any{
			"type":       "PLANNER_RESPONSE",
			"step_index": 1,
			"tool_calls": []any{map[string]any{"id": "batch", "name": "run_checks", "args": args}},
		})
		rRow, _ := json.Marshal(map[string]any{
			"type":         "TOOL_RESULT",
			"step_index":   2,
			"tool_call_id": "batch",
			"content":      content,
		})
		st := transcript.AnalyzeCheckStatus([]json.RawMessage{pRow, rRow}, t.TempDir())
		var recA, recOther *transcript.TranscriptCheckRecord
		for i := range st.UnresolvedFailures {
			r := &st.UnresolvedFailures[i]
			if r.Command == checkA.Command {
				recA = r
			} else if r.Command == checkOther.Command {
				recOther = r
			}
		}
		if recA == nil || recA.ExitCode != nil {
			t.Fatalf("expected suite-a exitCode=nil, got %+v", recA)
		}
		if recOther == nil || recOther.ExitCode == nil || *recOther.ExitCode != 7 {
			t.Fatalf("expected other exitCode=7, got %+v", recOther)
		}
	})

	t.Run("old_batch_excerpt_is_not_promoted_to_cause_of_individual_failure", func(t *testing.T) {
		ws := t.TempDir()
		dbPath := filepath.Join(ws, "legacy.sqlite")
		db, err := store.Open(pathutil.Abs(dbPath), store.CreateIfMissing, store.HookProfile)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = db.Close() }()

		oldJSON := map[string]any{
			"command":        "node b.mjs",
			"checkKey":       "test:node:b",
			"summary":        "Checks: 0/2 passed, 2 failed",
			"failureExcerpt": "Error: FAIL_A\nError: FAIL_B",
			"exitCode":       1,
		}
		cases := []map[string]any{
			{"ok": true, "unresolvedFailures": []any{oldJSON}},
			{"command": "node b.mjs", "checkKey": "test:node:b", "summary": "Checks: 0/2 passed, 2 failed", "failureExcerpt": "Error: FAIL_A\nError: FAIL_B", "exitCode": 1, "ok": false, "unresolvedFailures": []any{nil, oldJSON}},
			{"command": "node b.mjs", "checkKey": "test:node:b", "summary": "Checks: 0/2 passed, 2 failed", "failureExcerpt": "Error: FAIL_A\nError: FAIL_B", "exitCode": 1, "ok": false, "unresolvedFailures": map[string]any{}},
		}
		for i, lastTest := range cases {
			rawLT, _ := json.Marshal(lastTest)
			_ = db.Close()
			rawDB, sqlErr := sqlite.Open(dbPath, sqlite.Options{})
			if sqlErr != nil {
				t.Fatal(sqlErr)
			}
			if _, err := rawDB.Exec(`
				INSERT OR REPLACE INTO session_checkpoints (session_id, worktree, modified_files_json, last_test_json, last_build_json, updated_ts, updated_at)
				VALUES ('legacy', ?, '[]', ?, NULL, 1000, '2026-01-01T00:00:00Z')
			`, ws, string(rawLT)); err != nil {
				_ = rawDB.Close()
				t.Fatal(err)
			}
			_ = rawDB.Close()
			db, err = store.Open(pathutil.Abs(dbPath), store.MustExist, store.HookProfile)
			if err != nil {
				t.Fatal(err)
			}
			anchor := buildAnchorForSession(db, Call{ID: identity.Identity{Session: "legacy", Direct: "legacy"}, CwdRaw: ws}, "", 2000, 0, nil)
			if !regexp.MustCompile(`node b\.mjs`).MatchString(anchor) {
				t.Fatalf("case %d expected node b.mjs in anchor: %s", i, anchor)
			}
			if strings.Contains(anchor, "FAIL_A") {
				t.Fatalf("case %d leaked FAIL_A into anchor: %s", i, anchor)
			}
		}
	})

	t.Run("cross_slot_retries_never_move_resolved_command_summary_or_source_onto_earlier_failure", func(t *testing.T) {
		ws := t.TempDir()
		db, err := store.Open(pathutil.Abs(filepath.Join(ws, "cross.sqlite")), store.CreateIfMissing, store.HookProfile)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = db.Close() }()

		sid := identity.SessionID("previous-build")
		build := store.BatchCheckItem{Name: "build", Command: "npm run build"}
		lint := store.BatchCheckItem{Name: "lint", Command: "npm run lint"}
		two := 2
		passedFalse := false
		for _, tc := range []struct {
			chk    store.BatchCheckItem
			marker string
		}{
			{lint, "FAIL_B"},
			{build, "FAIL_A"},
		} {
			if _, err := db.RecordVerification(sid, store.Verification{
				Kind:           "build",
				Name:           tc.chk.Name,
				Command:        tc.chk.Command,
				Passed:         &passedFalse,
				Outcome:        "fail",
				ExitCode:       &two,
				SourceID:       tc.marker,
				Summary:        "Error: " + tc.marker,
				FailureExcerpt: "Error: " + tc.marker,
				Worktree:       ws,
				Cwd:            ws,
			}); err != nil {
				t.Fatal(err)
			}
		}
		passedTrue := true
		cp, err := db.RecordVerification(sid, store.Verification{
			Kind:           "test",
			RuleID:         "run_checks",
			Summary:        "Checks: 1/1 passed",
			Passed:         &passedTrue,
			Outcome:        "pass",
			Command:        build.Command,
			PassedCommands: []store.BatchCheckItem{build},
			BatchCommands:  []store.BatchCheckItem{build},
			Worktree:       ws,
			Cwd:            ws,
		})
		if err != nil {
			t.Fatal(err)
		}
		lb := cp.LastBuild
		if lb == nil || lb.Command != lint.Command || lb.Summary != "Error: FAIL_B" || lb.SourceID != "FAIL_B" {
			t.Fatalf("unexpected lastBuild: %+v", lb)
		}
		rawLB, _ := json.Marshal(lb)
		if strings.Contains(string(rawLB), "FAIL_A") {
			t.Fatalf("lastBuild leaked FAIL_A: %s", string(rawLB))
		}
	})
}
