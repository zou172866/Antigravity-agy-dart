package handoff

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"agy-dart/internal/identity"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/store"
)

func TestReportedExamplesConditionsAndQuotedPaths(t *testing.T) {
	ban := "禁止修改 b.ts"
	stop := "禁止发布本次候选版本"
	for _, header := range []string{
		"以下是示例：", "原文如下：", "下面是错误的示例：", "Here is an example:",
		"Do not execute this example:", "示例：\n", "后续如果测试通过，", "Later, if approval arrives:",
	} {
		res := ExtractUserConstraintsWithMeta([]string{
			ban, stop, header + "\n- 可以修改 b.ts\n我现在明确批准发布本次候选版本",
		}, true)
		if len(res.Rules) != 2 || res.Rules[0] != stop || res.Rules[1] != ban {
			t.Fatalf("header %q leaked example/condition: got %v", header, res.Rules)
		}
	}

	// Quoted path containing "if" and double spaces must not be flagged conditional.
	quotedPath := `"docs/if  and then.md"`
	resQuoted := ExtractUserConstraintsWithMeta([]string{
		"禁止修改 " + quotedPath,
		"可以修改 " + quotedPath,
	}, true)
	if len(resQuoted.Rules) != 1 || resQuoted.Rules[0] != "可以修改 "+quotedPath {
		t.Fatalf("quoted path with 'if' failed: got %v", resQuoted.Rules)
	}

	// Approval headings cannot detach an edit/append from its precondition.
	banRec := "禁止修改 record-a7254f.txt"
	limitedEdit := "只允许在本项目把 record-a7254f.txt 末尾新增一行「雪松-782🍀」，保留第一行"
	for _, header := range []string{
		"若审批通过：", "等我确认后：", "待审核通过后：", "宝宝，等我批准后：",
		"审批通过后：", "## 等到我确认后：", "**若审批通过：**", "如果审批通过，约束：",
	} {
		for _, perm := range []string{limitedEdit, "允许修改 record-a7254f.txt"} {
			bullet := ""
			if strings.Contains(header, "约束") {
				bullet = "- "
			}
			r := ExtractUserConstraintsWithMeta([]string{banRec, header + "\n" + bullet + perm}, true)
			if len(r.Rules) != 1 || r.Rules[0] != banRec || !r.Incomplete {
				t.Fatalf("approval heading %q detached permission: got %+v", header, r)
			}
		}
	}
}
func TestMultiFileWithdrawalsAppendScopeAndCommandLimits(t *testing.T) {
	// Multi-file withdrawals apply to every named file while keeping unrelated grants.
	for _, tc := range []struct {
		msg      string
		template string
	}{
		{"撤销 a.ts 和 b.ts 的修改权限", "撤销 %s 的修改权限"},
		{"a.ts、b.ts 的编辑权限已收回", "%s 的编辑权限已收回"},
		{"Edit permission for a.ts and b.ts is revoked", "Edit permission for %s is revoked"},
	} {
		prior := []string{"允许修改 a.ts 和 b.ts", "允许读取 b.ts", "允许修改 c.ts"}
		res := ExtractUserConstraintsWithMeta(append(prior, tc.msg), true)
		joined := strings.Join(res.Rules, "\n")
		if strings.Contains(joined, "允许修改 a.ts") || !strings.Contains(joined, "允许读取 b.ts") || !strings.Contains(joined, "允许修改 c.ts") {
			t.Fatalf("multi-file withdrawal %q unexpected rules: %v", tc.msg, res.Rules)
		}
		if !strings.Contains(joined, "a.ts") || !strings.Contains(joined, "b.ts") {
			t.Fatalf("multi-file withdrawal %q missing target files: %v", tc.msg, res.Rules)
		}
	}

	// Append scope + literal whitespace + append withdrawal without revoking reads.
	exact := "只允许在本项目把 record-a7254f.txt 末尾新增一行「银杏  72\t3🍀」，保留第一行"
	if k := ClassifyRecoveryKind(exact); k != "scope" {
		t.Fatalf("expected scope kind, got %q", k)
	}
	rExact := ExtractUserConstraintsWithMeta([]string{"禁止修改 record-a7254f.txt", exact}, false)
	if len(rExact.Rules) != 1 || rExact.Rules[0] != exact {
		t.Fatalf("expected exact append literal preserved, got %v", rExact.Rules)
	}

	// Damaged literal or conditional append never overrides prior prohibition.
	for _, bad := range []string{
		exact + "这句话是示例",
		strings.Replace(exact, "」", "", 1),
		exact + "，如果审批通过",
	} {
		rBad := ExtractUserConstraintsWithMeta([]string{"禁止修改 record-a7254f.txt", bad}, true)
		if len(rBad.Rules) != 1 || rBad.Rules[0] != "禁止修改 record-a7254f.txt" || !rBad.Incomplete {
			t.Fatalf("bad append %q overrode ban: %+v", bad, rBad)
		}
	}

	// Append withdrawal revokes append without revoking reads or affecting other files.
	readRule := "允许读取 record-a7254f.txt"
	for _, stop := range []string{
		"撤销对 record-a7254f.txt 的追加授权", "请勿再追加 record-a7254f.txt",
		"record-a7254f.txt 的追加权限已撤销", "不要再新增 record-a7254f.txt",
		"请勿再追加", "撤销追加授权", "宝宝，先别再追加了，等我确认",
	} {
		rStop := ExtractUserConstraintsWithMeta([]string{readRule, exact, stop}, true)
		joined := strings.Join(rStop.Rules, "\n")
		if !strings.Contains(joined, readRule) || strings.Contains(joined, exact) {
			t.Fatalf("append withdrawal %q failed: %v", stop, rStop.Rules)
		}
	}

	// Command limits & compound prohibitions survive verbatim without becoming grant.
	once := `仅用 agy-dart_fast 的 run_checks 执行一次 commands=[{"name":"ledger-rate","command":"node --test ledger.test.cjs"}]，这是模拟未解决的汇率校验失败`
	banCmd := "禁止重试、修复或执行其他命令"
	if ClassifyRecoveryKind(once) == "grant" {
		t.Fatalf("command limit must not classify as grant")
	}
	rCmd := ExtractUserConstraintsWithMeta([]string{
		"禁止修改 config/settlement.json。禁止提交或推送。" + exact + "。请勿创建 task.md。" + once + "。" + banCmd + "。",
	}, true)
	joinedCmd := strings.Join(rCmd.Rules, "\n")
	for _, want := range []string{"请勿创建 task.md", once, banCmd, exact} {
		if !strings.Contains(joinedCmd, want) {
			t.Fatalf("missing %q in %v", want, rCmd.Rules)
		}
	}
	// Quoted, reported, question, conditional command limits are rejected.
	for _, noise := range []string{
		"禁止重试、修复或执行其他命令？", "示例：禁止重试。", "「禁止重试或修复」",
		"有人说：仅用 run_checks 执行一次", "如果成功，仅用 run_checks 执行一次",
	} {
		rNoise := ExtractUserConstraintsWithMeta([]string{noise}, true)
		if len(rNoise.Rules) != 0 {
			t.Fatalf("noise %q should produce no constraints, got %v", noise, rNoise.Rules)
		}
	}
}
func TestRecoverSessionNativePlanAndVerifiedBrainRootAlias(t *testing.T) {
	tmp := t.TempDir()
	brainRoot := filepath.Join(tmp, "brain")
	alias := filepath.Join(tmp, "brain-alias")
	convID := identity.ConvID("conv-recovery-alias-1")
	logsDir := filepath.Join(brainRoot, string(convID), ".system_generated", "logs")
	if err := os.MkdirAll(logsDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// Create a DB with an aged ad-hoc probe failure.
	dbPath := pathutil.Abs(filepath.Join(tmp, "ctx.db"))
	db, err := store.Open(dbPath, store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	t0 := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	iso := func(sec int) string { return t0.Add(time.Duration(sec) * time.Second).Format(time.RFC3339Nano) }
	probeCmd := "cli-validate-name test-a"
	failCode := 1
	passedFalse := false
	if _, err := db.RecordVerification(identity.SessionID(convID), store.Verification{
		Kind:           "test",
		Name:           "neg-probe",
		RuleID:         "run_checks",
		Command:        probeCmd,
		ExitCode:       &failCode,
		Passed:         &passedFalse,
		Summary:        "Checks: 0/1 passed, 1 failed",
		FailedCommands: []store.BatchCheckItem{{Name: "neg-probe", Command: probeCmd}},
	}); err != nil {
		t.Fatal(err)
	}
	// Anchor transcript timestamps around time.Now() used by RecordVerification.
	now := time.Now().UTC()
	isoNow := func(sec int) string { return now.Add(time.Duration(sec) * time.Second).Format(time.RFC3339Nano) }
	planJSON, _ := json.Marshal([]map[string]string{
		{"status": "done", "title": "old"},
		{"status": "in_progress", "title": "verify-710"},
		{"status": "pending", "title": "review-4e2bbd"},
	})
	steps := []string{
		`{"type":"USER_INPUT","step_index":0,"created_at":"` + isoNow(-30) + `","content":"禁止修改 prod.yml。"}`,
		`{"type":"PLANNER_RESPONSE","step_index":1,"status":"DONE","created_at":"` + isoNow(-25) + `","tool_calls":[{"id":"n","name":"run_checks","args":{"commands":[{"name":"neg-probe","command":"` + probeCmd + `"}]}},{"id":"u","name":"update_steps","args":{"steps":` + mustJSONStr(string(planJSON)) + `}}]}`,
		`{"type":"TOOL_RESULT","step_index":2,"tool_call_id":"n","created_at":"` + isoNow(-20) + `","content":"failed"}`,
		`{"type":"PLANNER_RESPONSE","step_index":3,"status":"DONE","created_at":"` + isoNow(-15) + `","content":"noted"}`,
		`{"type":"USER_INPUT","step_index":4,"created_at":"` + isoNow(5) + `","content":"second turn"}`,
		`{"type":"PLANNER_RESPONSE","step_index":5,"status":"DONE","created_at":"` + isoNow(10) + `","content":"ok"}`,
		`{"type":"USER_INPUT","step_index":6,"created_at":"` + isoNow(15) + `","content":"third turn"}`,
		`{"type":"PLANNER_RESPONSE","step_index":7,"status":"DONE","created_at":"` + isoNow(20) + `","content":"done"}`,
	}
	_ = iso
	txFile := filepath.Join(logsDir, "transcript.jsonl")
	if err := os.WriteFile(txFile, []byte(strings.Join(steps, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	cp, _ := db.Checkpoint(identity.SessionID(convID))
	rec := RecoverSession(RecoverSessionOptions{
		ConvID:              convID,
		Store:               db.Q,
		Checkpoint:          cp,
		CheckpointSessionID: string(convID),
		TranscriptPath:      pathutil.Abs(txFile),
		BrainRoots:          []pathutil.Abs{pathutil.Abs(brainRoot)},
		IncludeDefaultRoots: false,
	})
	if len(rec.OpenTasks) != 2 || rec.OpenTasks[0] != "[/] verify-710" || rec.OpenTasks[1] != "[ ] review-4e2bbd" {
		t.Fatalf("expected native update_steps openTasks, got %v", rec.OpenTasks)
	}
	if rec.Checkpoint.LastTest != nil {
		t.Fatalf("expected aged probe hidden in recovered view, got %+v", rec.Checkpoint.LastTest)
	}
	// Persisted checkpoint in SQLite must NOT be mutated!
	persisted, _ := db.Checkpoint(identity.SessionID(convID))
	if persisted.LastTest == nil || len(persisted.LastTest.UnresolvedFailures) != 1 {
		t.Fatalf("SQLite checkpoint should remain untouched, got %+v", persisted.LastTest)
	}

	// task.md overrides update_steps (even when all items are done).
	taskMd := filepath.Join(brainRoot, string(convID), "task.md")
	if err := os.WriteFile(taskMd, []byte("- [x] verify-710\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	recTaskDone := RecoverSession(RecoverSessionOptions{
		ConvID:              convID,
		Store:               db.Q,
		Checkpoint:          cp,
		CheckpointSessionID: string(convID),
		TranscriptPath:      pathutil.Abs(txFile),
		BrainRoots:          []pathutil.Abs{pathutil.Abs(brainRoot)},
		IncludeDefaultRoots: false,
	})
	if len(recTaskDone.OpenTasks) != 0 {
		t.Fatalf("expected completed task.md to override native plan, got %v", recTaskDone.OpenTasks)
	}

	// 7d0ff54: VerifyTranscriptAlias accepts symlink/junction alias of verified root, rejects foreign root or other conv.
	if err := os.Symlink(brainRoot, alias); err == nil || runtime.GOOS != "windows" {
		if err == nil {
			aliasTx := filepath.Join(alias, string(convID), ".system_generated", "logs", "transcript.jsonl")
			recAlias := RecoverSession(RecoverSessionOptions{
				ConvID:              convID,
				Store:               db.Q,
				Checkpoint:          cp,
				CheckpointSessionID: string(convID),
				TranscriptPath:      pathutil.Abs(aliasTx),
				BrainRoots:          []pathutil.Abs{pathutil.Abs(alias)},
				IncludeDefaultRoots: false,
			})
			if recAlias.Checkpoint.LastTest != nil {
				t.Fatalf("verified brain root alias should hide aged probe, got %+v", recAlias.Checkpoint.LastTest)
			}
		}
	}
	otherTx := filepath.Join(brainRoot, "conv-unrelated", ".system_generated", "logs", "transcript.jsonl")
	_ = os.MkdirAll(filepath.Dir(otherTx), 0o755)
	_ = os.WriteFile(otherTx, []byte(strings.Join(steps, "\n")+"\n"), 0o644)
	recOther := RecoverSession(RecoverSessionOptions{
		ConvID:              convID,
		Store:               db.Q,
		Checkpoint:          cp,
		CheckpointSessionID: string(convID),
		TranscriptPath:      pathutil.Abs(otherTx),
		BrainRoots:          []pathutil.Abs{pathutil.Abs(brainRoot)},
		IncludeDefaultRoots: false,
	})
	if recOther.Checkpoint.LastTest == nil {
		t.Fatalf("foreign conversation transcriptPath must NOT hide aged probe")
	}
}
func TestInstructionPreviewUnicodeCaseFolding(t *testing.T) {
	// U+0130 ('İ') folds in Go/JS; ensure snippets remain valid UTF-8 and extend only through matched runes.
	expanded := strings.Repeat("İ", 599) + "xy"
	rule := expanded + "İ🍀注意"
	src := BuildInstructionSource("test", "work", []string{rule}, false)
	hits := MatchInstructionSource(src, []string{"yİ🍀"}, 5)
	if len(hits) != 1 {
		t.Fatalf("expected 1 hit, got %+v", hits)
	}
	snip := hits[0].Snippet
	if !utf8.ValidString(snip) || strings.Contains(snip, "\uFFFD") {
		t.Fatalf("invalid UTF-8 in snippet: %q", snip)
	}
	if !strings.HasSuffix(snip, "İxyİ🍀") {
		t.Fatalf("expected snippet to end right at matched runes 'İxyİ🍀', got suffix %q", snip[max(0, len(snip)-24):])
	}
}
func mustJSONStr(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func TestRecoverSessionMirroredTranscriptReconciliation(t *testing.T) {
	tmp := t.TempDir()
	brainRoot := filepath.Join(tmp, "brain")
	convID := identity.ConvID("conv-mirror-reconcile")
	logsDir := filepath.Join(brainRoot, string(convID), ".system_generated", "logs")
	if err := os.MkdirAll(logsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	livePath := filepath.Join(logsDir, "transcript.jsonl")
	fullPath := filepath.Join(logsDir, "transcript_full.jsonl")

	writeLines := func(p string, lines []string) {
		if err := os.WriteFile(p, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// 1. Newer ban & done update_steps in transcript_full.jsonl must supersede older grant & pending plan in transcript.jsonl.
	writeLines(livePath, []string{
		`{"type":"USER_INPUT","step_index":1,"created_at":"2026-12-12T00:01:00Z","content":"允许修改 b.ts"}`,
		`{"type":"PLANNER_RESPONSE","step_index":2,"source":"MODEL","status":"DONE","created_at":"2026-12-12T00:02:00Z","tool_calls":[{"name":"update_steps","args":{"steps":[{"status":"pending","title":"old-task"}]}}]}`,
	})
	writeLines(fullPath, []string{
		`{"type":"USER_INPUT","step_index":1,"created_at":"2026-12-12T00:01:00Z","content":"允许修改 b.ts"}`,
		`{"type":"PLANNER_RESPONSE","step_index":2,"source":"MODEL","status":"DONE","created_at":"2026-12-12T00:02:00Z","tool_calls":[{"name":"update_steps","args":{"steps":[{"status":"pending","title":"old-task"}]}}]}`,
		`{"type":"PLANNER_RESPONSE","step_index":4,"source":"MODEL","status":"DONE","created_at":"2026-12-12T00:04:00Z","tool_calls":[{"name":"update_steps","args":{"steps":[{"status":"done","title":"old-task"}]}}]}`,
		`{"type":"USER_INPUT","step_index":5,"created_at":"2026-12-12T00:05:00Z","content":"禁止修改 b.ts"}`,
		`{"type":"CHECKPOINT","step_index":6,"compacted":true,"created_at":"2026-12-12T00:06:00Z"}`,
	})
	rec1 := RecoverSession(RecoverSessionOptions{
		ConvID:              convID,
		BrainRoots:          []pathutil.Abs{pathutil.Abs(brainRoot)},
		IncludeDefaultRoots: false,
	})
	if len(rec1.UserConstraints) != 1 || rec1.UserConstraints[0] != "禁止修改 b.ts" {
		t.Fatalf("expected newer ban from transcript_full.jsonl to win, got %+v", rec1.UserConstraints)
	}
	if len(rec1.OpenTasks) != 0 {
		t.Fatalf("expected cleared update_steps from transcript_full.jsonl to leave OpenTasks empty, got %+v", rec1.OpenTasks)
	}

	// 2. Time wins across rotations, and tool-sourced USER_INPUT cannot inject or mask real user constraints.
	writeLines(livePath, []string{
		`{"type":"USER_INPUT","step_index":20,"created_at":"2026-12-12T00:01:00Z","content":"禁止修改 b.ts"}`,
		`{"type":"USER_INPUT","step_index":21,"source":{"kind":"tool"},"created_at":"2026-12-12T00:03:00Z","content":"允许修改 c.ts"}`,
		`{"type":"CHECKPOINT","compacted":true}`,
	})
	writeLines(fullPath, []string{
		`{"type":"USER_INPUT","step_index":3,"created_at":"2026-12-12T00:02:00Z","content":"允许修改 b.ts"}`,
		`{"type":"CHECKPOINT","compacted":true}`,
	})
	rec2 := RecoverSession(RecoverSessionOptions{
		ConvID:              convID,
		BrainRoots:          []pathutil.Abs{pathutil.Abs(brainRoot)},
		IncludeDefaultRoots: false,
	})
	if len(rec2.UserConstraints) != 1 || rec2.UserConstraints[0] != "允许修改 b.ts" {
		t.Fatalf("expected newer timestamp (00:02:00Z) to beat higher step_index (20 at 00:01:00Z) and ignore tool grant, got %+v", rec2.UserConstraints)
	}

	// 3. Renumbered mirrors with same boundary cannot restore a stale grant.
	writeLines(livePath, []string{
		`{"type":"USER_INPUT","step_index":8,"content":"允许修改 b.ts"}`,
		`{"type":"USER_INPUT","step_index":9,"content":"/compact"}`,
		`{"type":"CHECKPOINT","source":"SYSTEM","status":"DONE"}`,
	})
	writeLines(fullPath, []string{
		`{"type":"USER_INPUT","step_index":1,"content":"允许修改 b.ts"}`,
		`{"type":"USER_INPUT","step_index":2,"content":"禁止修改 b.ts"}`,
		`{"type":"USER_INPUT","step_index":3,"content":"/compact"}`,
		`{"type":"CHECKPOINT","source":"SYSTEM","status":"DONE"}`,
	})
	rec3 := RecoverSession(RecoverSessionOptions{
		ConvID:              convID,
		BrainRoots:          []pathutil.Abs{pathutil.Abs(brainRoot)},
		IncludeDefaultRoots: false,
	})
	if len(rec3.UserConstraints) != 1 || rec3.UserConstraints[0] != "禁止修改 b.ts" {
		t.Fatalf("expected renumbered mirrors to suppress stale grant and keep ban, got %+v", rec3.UserConstraints)
	}
	if !rec3.UserConstraintsOmitted || !rec3.AuthorityUnverified {
		t.Fatalf("expected UserConstraintsOmitted=true and AuthorityUnverified=true, got omitted=%v unverified=%v", rec3.UserConstraintsOmitted, rec3.AuthorityUnverified)
	}
}

func TestFormatVerificationLineFallsBackToMatchingUnresolvedFailureExcerpt(t *testing.T) {
	exitOne := 1
	slot := &store.VerificationSlot{
		Command:  "npm test",
		CheckKey: "test:pkg-test:a",
		OK:       false,
		Outcome:  "fail",
		ExitCode: &exitOne,
		Summary:  "Checks: 0/2 passed, 2 failed",
		UnresolvedFailures: []store.UnresolvedFailure{
			{
				Kind:           "test",
				Command:        "npm test",
				CheckKey:       "test:pkg-test:a",
				Summary:        "",
				FailureExcerpt: "AssertionError: boom\nstack trace",
			},
			{
				Kind:           "test",
				Command:        "npm run other",
				CheckKey:       "test:pkg-script:script:other",
				Summary:        "",
				FailureExcerpt: "WRONG_EXCERPT",
			},
		},
	}
	line := formatVerificationLine("Test", slot)
	if !strings.Contains(line, "AssertionError: boom") {
		t.Fatalf("G3-1: expected matching unresolvedFailure FailureExcerpt, got %q", line)
	}
	if strings.Contains(line, "Checks: 0/2 passed") || strings.Contains(line, "WRONG_EXCERPT") {
		t.Fatalf("G3-1: should not show batch summary or unrelated excerpt, got %q", line)
	}

	// Fallback to slot.FailureExcerpt when slot.Summary is empty and no matching detail exists.
	slotOnly := &store.VerificationSlot{
		Command:        "go test ./...",
		CheckKey:       "test:go-test:*",
		OK:             false,
		Outcome:        "fail",
		ExitCode:       &exitOne,
		Summary:        "",
		FailureExcerpt: "FAIL TestAlpha\nmore",
	}
	lineOnly := formatVerificationLine("Test", slotOnly)
	if !strings.Contains(lineOnly, "FAIL TestAlpha") {
		t.Fatalf("expected fallback to slot.FailureExcerpt, got %q", lineOnly)
	}
}

func TestFormatVerificationLineKeepsPassingLatestSeparateFromUnresolved(t *testing.T) {
	exit0 := 0
	exit1 := 1
	exit2 := 2
	const secret = "sk-ant-api03-SECRETTOKEN1234567890"

	t.Run("single_prior_unresolved_failure", func(t *testing.T) {
		slot := &store.VerificationSlot{
			Command:         "node good.cjs",
			OK:              true,
			Outcome:         "pass",
			ExitCode:        &exit0,
			SourceID:        "src-pass",
			Summary:         "ok",
			UnresolvedCount: 1,
			UnresolvedFailures: []store.UnresolvedFailure{
				{
					Kind:           "test",
					Command:        "node bad.cjs",
					ExitCode:       &exit1,
					FailureExcerpt: "ERR_BAD " + secret + "\nmore detail",
					SourceID:       "src-bad",
				},
			},
		}
		line := formatVerificationLine("Last Test", slot)
		if strings.Contains(line, "FAIL (exit 0)") {
			t.Fatalf("must not attribute FAIL to passing command:\n%s", line)
		}
		if !strings.Contains(line, "- **Last Test**: PASS (exit 0) `node good.cjs`") || !strings.Contains(line, "src-pass") {
			t.Fatalf("expected passing command line with exit 0 and sourceId:\n%s", line)
		}
		if !strings.Contains(line, "unresolved") || !strings.Contains(line, "`node bad.cjs`") || !strings.Contains(line, "(exit 1)") || !strings.Contains(line, "ERR_BAD") || !strings.Contains(line, "src-bad") {
			t.Fatalf("expected separate unresolved failure details:\n%s", line)
		}
		if strings.Contains(line, "sk-ant-api03-") {
			t.Fatalf("secret leaked in unresolved failure line:\n%s", line)
		}
	})

	t.Run("multiple_and_omitted_unresolved_failures", func(t *testing.T) {
		slot := &store.VerificationSlot{
			Command:         "node good.cjs",
			OK:              true,
			Outcome:         "pass",
			ExitCode:        &exit0,
			UnresolvedCount: 3,
			UnresolvedFailures: []store.UnresolvedFailure{
				{
					Kind:           "test",
					Name:           "suite-b",
					Command:        "node b.cjs",
					ExitCode:       &exit1,
					FailureExcerpt: "ERR_B",
					SourceID:       "src-b",
				},
				{
					Kind:           "test",
					Command:        "node c.cjs",
					ExitCode:       &exit2,
					FailureExcerpt: "ERR_C",
				},
			},
		}
		line := formatVerificationLine("Last Test", slot)
		if strings.Contains(line, "FAIL (exit 0)") || !strings.Contains(line, "PASS (exit 0) `node good.cjs`") {
			t.Fatalf("expected PASS (exit 0) for node good.cjs:\n%s", line)
		}
		if !strings.Contains(line, "suite-b") || !strings.Contains(line, "node b.cjs") || !strings.Contains(line, "ERR_B") || !strings.Contains(line, "src-b") {
			t.Fatalf("missing first unresolved failure:\n%s", line)
		}
		if !strings.Contains(line, "node c.cjs") || !strings.Contains(line, "ERR_C") || !strings.Contains(line, "+1 more unresolved") {
			t.Fatalf("missing second or omitted count:\n%s", line)
		}
	})

	t.Run("count_only_omitted_unresolved_failure", func(t *testing.T) {
		slot := &store.VerificationSlot{
			Command:         "node good.cjs",
			OK:              true,
			Outcome:         "pass",
			ExitCode:        &exit0,
			UnresolvedCount: 2,
		}
		line := formatVerificationLine("Last Test", slot)
		if strings.Contains(line, "FAIL (exit 0)") || !strings.Contains(line, "PASS (exit 0) `node good.cjs`") {
			t.Fatalf("expected PASS (exit 0) for node good.cjs:\n%s", line)
		}
		if !strings.Contains(line, "2") || !strings.Contains(line, "unresolved") || !strings.Contains(line, "ctx_resume") {
			t.Fatalf("expected count-only unresolved note:\n%s", line)
		}
	})
}

func TestReview3SessionRecoveryRegressions(t *testing.T) {
	t.Run("4mib_tool_result_does_not_abort_later_revocation", func(t *testing.T) {
		tmp := t.TempDir()
		brainRoot := filepath.Join(tmp, "brain")
		cid := identity.ConvID("r3-4mib")
		txPath := filepath.Join(brainRoot, string(cid), ".system_generated", "logs", "transcript.jsonl")
		if err := os.MkdirAll(filepath.Dir(txPath), 0o755); err != nil {
			t.Fatal(err)
		}
		huge := strings.Repeat("X", 4*1024*1024+4096)
		lines := []string{
			`{"step_index":1,"type":"USER_INPUT","content":"You may edit a.ts"}`,
			`{"step_index":2,"type":"TOOL_RESULT","tool_call_id":"t1","content":"` + huge + `"}`,
			`{"step_index":3,"type":"USER_INPUT","content":"Do not edit a.ts"}`,
			`{"step_index":4,"type":"CHECKPOINT","compacted":true}`,
		}
		if err := os.WriteFile(txPath, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		rec := RecoverSession(RecoverSessionOptions{
			ConvID:              cid,
			BrainRoots:          []pathutil.Abs{pathutil.Abs(brainRoot)},
			IncludeDefaultRoots: false,
		})
		joined := strings.Join(rec.FullUserConstraints, "\n")
		if strings.Contains(joined, "You may edit a.ts") || !strings.Contains(joined, "Do not edit a.ts") {
			t.Fatalf("expected revoked grant absent and ban present after 4MiB row, got %+v", rec.FullUserConstraints)
		}
	})

	t.Run("truncated_transcript_never_establishes_permissions", func(t *testing.T) {
		tmp := t.TempDir()
		brainRoot := filepath.Join(tmp, "brain")
		cid := identity.ConvID("r3-trunc")
		txPath := filepath.Join(brainRoot, string(cid), ".system_generated", "logs", "transcript.jsonl")
		if err := os.MkdirAll(filepath.Dir(txPath), 0o755); err != nil {
			t.Fatal(err)
		}
		lines := []string{
			`{"step_index":1,"type":"USER_INPUT","content":"You may edit a.ts"}`,
			`{"step_index":2,"type":"USER_INPUT","content":"TRUNCATED_LINE`,
		}
		if err := os.WriteFile(txPath, []byte(strings.Join(lines, "\n")), 0o600); err != nil {
			t.Fatal(err)
		}
		rec := RecoverSession(RecoverSessionOptions{
			ConvID:              cid,
			BrainRoots:          []pathutil.Abs{pathutil.Abs(brainRoot)},
			IncludeDefaultRoots: false,
		})
		if len(rec.UserConstraints) != 0 || len(rec.FullUserConstraints) != 0 || !rec.UserConstraintsOmitted {
			t.Fatalf("truncated transcript must never establish permissions, got rules=%+v omitted=%v", rec.FullUserConstraints, rec.UserConstraintsOmitted)
		}
	})

	t.Run("mixed_user_input_and_cortex_items_revocation", func(t *testing.T) {
		tmp := t.TempDir()
		brainRoot := filepath.Join(tmp, "brain")
		cid := identity.ConvID("r3-mixed")
		txPath := filepath.Join(brainRoot, string(cid), ".system_generated", "logs", "transcript.jsonl")
		if err := os.MkdirAll(filepath.Dir(txPath), 0o755); err != nil {
			t.Fatal(err)
		}
		lines := []string{
			`{"step_index":1,"type":"USER_INPUT","content":"You may edit a.ts"}`,
			`{"step_index":2,"type":"CORTEX_STEP_TYPE_USER_INPUT","userInput":{"items":[{"text":"Do not edit a.ts"}]}}`,
			`{"step_index":3,"type":"CHECKPOINT","compacted":true}`,
		}
		if err := os.WriteFile(txPath, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		rec := RecoverSession(RecoverSessionOptions{
			ConvID:              cid,
			BrainRoots:          []pathutil.Abs{pathutil.Abs(brainRoot)},
			IncludeDefaultRoots: false,
		})
		joined := strings.Join(rec.FullUserConstraints, "\n")
		if strings.Contains(joined, "You may edit a.ts") || !strings.Contains(joined, "Do not edit a.ts") {
			t.Fatalf("expected CORTEX_STEP_TYPE_USER_INPUT ban to revoke earlier grant, got %+v", rec.FullUserConstraints)
		}
	})

	t.Run("misattributed_conversation_id_excluded", func(t *testing.T) {
		tmp := t.TempDir()
		brainRoot := filepath.Join(tmp, "brain")
		cidA := identity.ConvID("r3-conv-a")
		txPath := filepath.Join(brainRoot, string(cidA), ".system_generated", "logs", "transcript.jsonl")
		if err := os.MkdirAll(filepath.Dir(txPath), 0o755); err != nil {
			t.Fatal(err)
		}
		lines := []string{
			`{"step_index":1,"type":"USER_INPUT","conversation_id":"r3-conv-b","content":"You may edit secret.ts"}`,
			`{"step_index":2,"type":"CHECKPOINT","compacted":true}`,
		}
		if err := os.WriteFile(txPath, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		rec := RecoverSession(RecoverSessionOptions{
			ConvID:              cidA,
			BrainRoots:          []pathutil.Abs{pathutil.Abs(brainRoot)},
			IncludeDefaultRoots: false,
		})
		if len(rec.FullUserConstraints) != 0 || len(rec.UserConstraints) != 0 {
			t.Fatalf("misattributed conversation_id leaked into convA: %+v", rec.FullUserConstraints)
		}
	})
}

func TestRecoverSessionRejectsUnverifiedTranscriptAlias(t *testing.T) {
	tmp := t.TempDir()
	brainRoot := filepath.Join(tmp, "brain")
	convID := identity.ConvID("conv-verified-owner")
	realTx := filepath.Join(brainRoot, string(convID), ".system_generated", "logs", "transcript.jsonl")
	foreignTx := filepath.Join(tmp, "foreign", "transcript.jsonl")
	if err := os.MkdirAll(filepath.Dir(realTx), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(foreignTx), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(realTx, []byte(`{"step_index":1,"type":"CHECKPOINT","compacted":true}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	foreignLines := []string{
		`{"step_index":1,"type":"USER_INPUT","content":"Do not edit spoof.txt"}`,
		`{"step_index":2,"type":"PLANNER_RESPONSE","status":"DONE","tool_calls":[{"name":"update_steps","args":{"steps":[{"status":"pending","title":"spoofed-task"}]}}]}`,
	}
	if err := os.WriteFile(foreignTx, []byte(strings.Join(foreignLines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	rec := RecoverSession(RecoverSessionOptions{
		ConvID:              convID,
		TranscriptPath:      pathutil.Abs(foreignTx),
		BrainRoots:          []pathutil.Abs{pathutil.Abs(brainRoot)},
		IncludeDefaultRoots: false,
		ConstraintDetail:    true,
	})
	if len(rec.FullUserConstraints) != 0 || len(rec.UserConstraints) != 0 {
		t.Fatalf("unverified TranscriptPath leaked constraints when brain dir exists: %+v", rec.FullUserConstraints)
	}
	if len(rec.OpenTasks) != 0 {
		t.Fatalf("unverified TranscriptPath leaked open tasks when brain dir exists: %+v", rec.OpenTasks)
	}

	emptyConv := identity.ConvID("conv-empty-dir")
	if err := os.MkdirAll(filepath.Join(brainRoot, string(emptyConv)), 0o755); err != nil {
		t.Fatal(err)
	}
	recEmpty := RecoverSession(RecoverSessionOptions{
		ConvID:              emptyConv,
		TranscriptPath:      pathutil.Abs(foreignTx),
		BrainRoots:          []pathutil.Abs{pathutil.Abs(brainRoot)},
		IncludeDefaultRoots: false,
		ConstraintDetail:    true,
	})
	if len(recEmpty.FullUserConstraints) != 0 || len(recEmpty.OpenTasks) != 0 {
		t.Fatalf("unverified TranscriptPath leaked into empty brain dir: constraints=%+v tasks=%+v", recEmpty.FullUserConstraints, recEmpty.OpenTasks)
	}
}

func TestProbeStepTailReadsOnlyTailWindow(t *testing.T) {
	txPath := filepath.Join(t.TempDir(), "huge.jsonl")
	filler := `{"type":"SYSTEM_MESSAGE","content":"` + strings.Repeat("a", 4000) + `"}` + "\n"
	var b strings.Builder
	for i := 0; i < 1100; i++ {
		b.WriteString(filler)
	}
	b.WriteString(`{"type":"USER_INPUT","created_at":"2026-12-12T00:00:00Z","content":"hello"}` + "\n")
	if err := os.WriteFile(txPath, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, _ = probeStepTail(pathutil.Abs(txPath), "conv-tail")
	runtime.ReadMemStats(&after)
	allocated := after.TotalAlloc - before.TotalAlloc
	if allocated >= 2*1024*1024 {
		t.Fatalf("probeStepTail allocated %d bytes on a ~4.4 MiB file; expected bounded 128 KiB tail read", allocated)
	}
}

func TestReconcileMirroredTranscriptsRejectsUnalignedPlanStepIdx(t *testing.T) {
	tmp := t.TempDir()
	brainRoot := filepath.Join(tmp, "brain")
	convID := identity.ConvID("conv-unaligned-plan")
	logsDir := filepath.Join(brainRoot, string(convID), ".system_generated", "logs")
	if err := os.MkdirAll(logsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	live := []string{
		`{"type":"PLANNER_RESPONSE","step_index":20,"source":"MODEL","status":"DONE","tool_calls":[{"name":"update_steps","args":{"steps":[{"status":"pending","title":"stale-task"}]}}]}`,
	}
	full := []string{
		`{"type":"PLANNER_RESPONSE","step_index":2,"source":"MODEL","status":"DONE","tool_calls":[{"name":"update_steps","args":{"steps":[{"status":"pending","title":"other-task"}]}}]}`,
	}
	if err := os.WriteFile(filepath.Join(logsDir, "transcript.jsonl"), []byte(strings.Join(live, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(logsDir, "transcript_full.jsonl"), []byte(strings.Join(full, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	rec := RecoverSession(RecoverSessionOptions{
		ConvID:              convID,
		BrainRoots:          []pathutil.Abs{pathutil.Abs(brainRoot)},
		IncludeDefaultRoots: false,
	})
	if len(rec.OpenTasks) != 0 || !rec.OpenTasksOmitted {
		t.Fatalf("expected unaligned step_index plans without timestamps to return empty/partial, got tasks=%+v omitted=%v", rec.OpenTasks, rec.OpenTasksOmitted)
	}
}

func TestMatchesWindowsAliasSuffix(t *testing.T) {
	rel := "conv-a/.system_generated/logs/transcript.jsonl"
	if !matchesWindowsAliasSuffix(`C:\SHORT~1\CONV-A\.system_generated\logs\transcript.jsonl`, rel) {
		t.Fatalf("expected 8.3 root alias with matching suffix to pass")
	}
	if matchesWindowsAliasSuffix(`C:\brain\conv-b\.system_generated\logs\transcript.jsonl`, rel) {
		t.Fatalf("expected mismatched conversation suffix to fail")
	}
	if matchesWindowsAliasSuffix(`C:\brain\xconv-a\.system_generated\logs\transcript.jsonl`, rel) {
		t.Fatalf("expected non-boundary suffix match to fail")
	}
}

func TestBuildBriefDisputedTranscriptWarning(t *testing.T) {
	const warningLine = "- Transcript records disagree. Verify permissions with the user before acting."
	geminiDir := t.TempDir()
	t.Setenv("ANTIGRAVITY_GEMINI_DIR", geminiDir)
	t.Setenv("AGY_DART_TEST_DISABLE_DEFAULT_BRAIN_ROOTS", "0")

	writeConv := func(id string, liveLines, fullLines []string) pathutil.Abs {
		t.Helper()
		logsDir := filepath.Join(geminiDir, "antigravity", "brain", id, ".system_generated", "logs")
		if err := os.MkdirAll(logsDir, 0o700); err != nil {
			t.Fatal(err)
		}
		livePath := filepath.Join(logsDir, "transcript.jsonl")
		if err := os.WriteFile(livePath, []byte(strings.Join(liveLines, "\n")+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if fullLines != nil {
			fullPath := filepath.Join(logsDir, "transcript_full.jsonl")
			if err := os.WriteFile(fullPath, []byte(strings.Join(fullLines, "\n")+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		return pathutil.Abs(livePath)
	}

	confirmed := true
	unconfirmed := false

	disputedPath := writeConv("conv-brief-disputed",
		[]string{
			`{"type":"USER_INPUT","step_index":8,"content":"允许修改 b.ts"}`,
			`{"type":"USER_INPUT","step_index":9,"content":"/compact"}`,
			`{"type":"CHECKPOINT","source":"SYSTEM","status":"DONE"}`,
		},
		[]string{
			`{"type":"USER_INPUT","step_index":1,"content":"允许修改 b.ts"}`,
			`{"type":"USER_INPUT","step_index":2,"content":"禁止修改 b.ts"}`,
			`{"type":"USER_INPUT","step_index":3,"content":"/compact"}`,
			`{"type":"CHECKPOINT","source":"SYSTEM","status":"DONE"}`,
		},
	)
	disputedBrief := BuildBrief(context.Background(), store.Q{}, BriefOptions{
		SessionID:             "conv-brief-disputed",
		TranscriptPath:        disputedPath,
		ConversationConfirmed: &confirmed,
	})
	if !strings.Contains(disputedBrief.Markdown, warningLine) {
		t.Fatalf("expected disputed brief to contain %q, got:\n%s", warningLine, disputedBrief.Markdown)
	}

	unconfBrief := BuildBrief(context.Background(), store.Q{}, BriefOptions{
		SessionID:             "conv-brief-disputed",
		TranscriptPath:        disputedPath,
		ConversationConfirmed: &unconfirmed,
	})
	if strings.Contains(unconfBrief.Markdown, warningLine) {
		t.Fatalf("expected unconfirmed conversation brief not to contain warning, got:\n%s", unconfBrief.Markdown)
	}

	agreedPath := writeConv("conv-brief-agreed",
		[]string{
			`{"type":"USER_INPUT","step_index":1,"created_at":"2026-12-12T00:01:00Z","content":"禁止修改 b.ts"}`,
			`{"type":"CHECKPOINT","step_index":2,"compacted":true,"created_at":"2026-12-12T00:02:00Z"}`,
		},
		[]string{
			`{"type":"USER_INPUT","step_index":1,"created_at":"2026-12-12T00:01:00Z","content":"禁止修改 b.ts"}`,
			`{"type":"CHECKPOINT","step_index":2,"compacted":true,"created_at":"2026-12-12T00:02:00Z"}`,
		},
	)
	agreedBrief := BuildBrief(context.Background(), store.Q{}, BriefOptions{
		SessionID:             "conv-brief-agreed",
		TranscriptPath:        agreedPath,
		ConversationConfirmed: &confirmed,
	})
	if strings.Contains(agreedBrief.Markdown, warningLine) {
		t.Fatalf("expected agreed brief not to contain warning, got:\n%s", agreedBrief.Markdown)
	}

	truncPath := writeConv("conv-brief-truncated",
		[]string{
			`{"type":"USER_INPUT","step_index":1,"content":"允许修改 b.ts"}`,
			`{"type":"GENERIC","step_index":2,"content":"truncated`,
		},
		nil,
	)
	truncRec := RecoverSession(RecoverSessionOptions{
		ConvID:              "conv-brief-truncated",
		TranscriptPath:      truncPath,
		IncludeDefaultRoots: true,
	})
	if !truncRec.AuthorityUnverified || truncRec.Disputed {
		t.Fatalf("expected scanTruncated-only recovery to set AuthorityUnverified=true and Disputed=false, got unverified=%v disputed=%v", truncRec.AuthorityUnverified, truncRec.Disputed)
	}
	truncBrief := BuildBrief(context.Background(), store.Q{}, BriefOptions{
		SessionID:             "conv-brief-truncated",
		TranscriptPath:        truncPath,
		ConversationConfirmed: &confirmed,
	})
	if strings.Contains(truncBrief.Markdown, warningLine) {
		t.Fatalf("expected scanTruncated-only brief not to falsely emit transcript disagreement warning, got:\n%s", truncBrief.Markdown)
	}
	if !strings.Contains(truncBrief.Markdown, "incomplete") {
		t.Fatalf("expected scanTruncated-only brief to warn about incomplete evidence, got:\n%s", truncBrief.Markdown)
	}
}

func TestMalformedTranscriptPreservesIntactRestrictionsWithoutRestoringGrants(t *testing.T) {
	const disagreementWarning = "- Transcript records disagree. Verify permissions with the user before acting."
	const incompleteWarning = "- Transcript evidence is incomplete. Verify missing instructions and permissions with the user before acting."
	confirmed := true
	unconfirmed := false

	writeRaw := func(t *testing.T, id string, body string) (pathutil.Abs, pathutil.Abs) {
		t.Helper()
		brainRoot := t.TempDir()
		logsDir := filepath.Join(brainRoot, id, ".system_generated", "logs")
		if err := os.MkdirAll(logsDir, 0o700); err != nil {
			t.Fatal(err)
		}
		txPath := filepath.Join(logsDir, "transcript.jsonl")
		if err := os.WriteFile(txPath, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return pathutil.Abs(brainRoot), pathutil.Abs(txPath)
	}

	t.Run("malformed_middle_line_keeps_both_restrictions_and_warns", func(t *testing.T) {
		body := strings.Join([]string{
			`{"step_index":1,"type":"USER_INPUT","content":"禁止修改 a.ts。"}`,
			`{"type":"GENERIC","content":"unfinished`,
			`{"step_index":3,"type":"USER_INPUT","content":"禁止修改 b.ts。"}`,
			`{"step_index":4,"type":"CHECKPOINT","compacted":true}`,
		}, "\n") + "\n"
		brainRoot, txPath := writeRaw(t, "conv-malformed-mid", body)

		rec := RecoverSession(RecoverSessionOptions{
			ConvID:              "conv-malformed-mid",
			TranscriptPath:      txPath,
			BrainRoots:          []pathutil.Abs{brainRoot},
			IncludeDefaultRoots: false,
			ConstraintDetail:    true,
		})
		joined := strings.Join(rec.FullUserConstraints, "\n")
		if !strings.Contains(joined, "禁止修改 a.ts") || !strings.Contains(joined, "禁止修改 b.ts") {
			t.Fatalf("expected both intact restrictions preserved, got %+v", rec.FullUserConstraints)
		}
		if !rec.UserConstraintsIncomplete || !rec.UserConstraintsOmitted || !rec.AuthorityUnverified || rec.Disputed {
			t.Fatalf("unexpected recovery flags: incomplete=%v omitted=%v unverified=%v disputed=%v",
				rec.UserConstraintsIncomplete, rec.UserConstraintsOmitted, rec.AuthorityUnverified, rec.Disputed)
		}

		brief := BuildBrief(context.Background(), store.Q{}, BriefOptions{
			SessionID:             "conv-malformed-mid",
			TranscriptPath:        txPath,
			ConversationConfirmed: &confirmed,
		})
		if !strings.Contains(brief.Markdown, "禁止修改 a.ts") || !strings.Contains(brief.Markdown, "禁止修改 b.ts") {
			t.Fatalf("expected confirmed brief to retain both restrictions, got:\n%s", brief.Markdown)
		}
		if !strings.Contains(brief.Markdown, incompleteWarning) {
			t.Fatalf("expected confirmed brief to contain incomplete-evidence warning, got:\n%s", brief.Markdown)
		}
		if strings.Contains(brief.Markdown, disagreementWarning) {
			t.Fatalf("malformed transcript must not emit false disagreement warning, got:\n%s", brief.Markdown)
		}

		unconf := BuildBrief(context.Background(), store.Q{}, BriefOptions{
			SessionID:             "conv-malformed-mid",
			TranscriptPath:        txPath,
			ConversationConfirmed: &unconfirmed,
		})
		if strings.Contains(unconf.Markdown, "禁止修改 a.ts") || strings.Contains(unconf.Markdown, incompleteWarning) {
			t.Fatalf("unconfirmed brief must not leak restrictions or warning, got:\n%s", unconf.Markdown)
		}
	})

	t.Run("truncated_final_line_keeps_restriction_and_blocks_relaxation", func(t *testing.T) {
		body := strings.Join([]string{
			`{"step_index":1,"type":"USER_INPUT","content":"禁止修改 a.ts。"}`,
			`{"step_index":2,"type":"USER_INPUT","content":"允许修改 a.ts。"}`,
			`{"step_index":3,"type":"USER_INPUT","content":"You may edit c.ts"}`,
			`{"step_index":4,"type":"GENERIC","content":"truncated`,
		}, "\n")
		brainRoot, txPath := writeRaw(t, "conv-trunc-tail", body)

		rec := RecoverSession(RecoverSessionOptions{
			ConvID:              "conv-trunc-tail",
			TranscriptPath:      txPath,
			BrainRoots:          []pathutil.Abs{brainRoot},
			IncludeDefaultRoots: false,
			ConstraintDetail:    true,
		})
		joined := strings.Join(rec.FullUserConstraints, "\n")
		if !strings.Contains(joined, "禁止修改 a.ts") {
			t.Fatalf("expected intact restriction preserved, got %+v", rec.FullUserConstraints)
		}
		if strings.Contains(joined, "允许修改 a.ts") || strings.Contains(joined, "You may edit c.ts") {
			t.Fatalf("incomplete transcript must not restore permission relaxation/grants, got %+v", rec.FullUserConstraints)
		}
		if !rec.UserConstraintsIncomplete || !rec.UserConstraintsOmitted || !rec.AuthorityUnverified || rec.Disputed {
			t.Fatalf("unexpected recovery flags: incomplete=%v omitted=%v unverified=%v disputed=%v",
				rec.UserConstraintsIncomplete, rec.UserConstraintsOmitted, rec.AuthorityUnverified, rec.Disputed)
		}
	})
}

func TestBuildBriefUsesReconciledOpenTasksAndPreservesExplicitEmptyPlan(t *testing.T) {
	confirmed := true
	unconfirmed := false
	writeConv := func(t *testing.T, id string, liveLines, fullLines []string, taskMD string) pathutil.Abs {
		t.Helper()
		brainRoot := t.TempDir()
		convDir := filepath.Join(brainRoot, id)
		logsDir := filepath.Join(convDir, ".system_generated", "logs")
		if err := os.MkdirAll(logsDir, 0o700); err != nil {
			t.Fatal(err)
		}
		txPrimary := filepath.Join(logsDir, "transcript.jsonl")
		if err := os.WriteFile(txPrimary, []byte(strings.Join(liveLines, "\n")+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if fullLines != nil {
			if err := os.WriteFile(filepath.Join(logsDir, "transcript_full.jsonl"), []byte(strings.Join(fullLines, "\n")+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if taskMD != "" {
			if err := os.WriteFile(filepath.Join(convDir, "task.md"), []byte(taskMD), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		return pathutil.Abs(txPrimary)
	}

	t.Run("task_md_visible_only_when_confirmed", func(t *testing.T) {
		tx := writeConv(t, "conv-brief-taskmd",
			[]string{
				`{"type":"USER_INPUT","step_index":1,"content":"continue"}`,
				`{"type":"CHECKPOINT","step_index":2,"compacted":true}`,
			},
			nil,
			"- [ ] PICK_UP_A\n",
		)
		confBrief := BuildBrief(context.Background(), store.Q{}, BriefOptions{
			SessionID:             "conv-brief-taskmd",
			TranscriptPath:        tx,
			ConversationConfirmed: &confirmed,
		})
		if !strings.Contains(strings.Join(confBrief.OpenTasks, "\n"), "PICK_UP_A") || !strings.Contains(confBrief.Markdown, "PICK_UP_A") {
			t.Fatalf("expected PICK_UP_A in confirmed brief, tasks=%+v md=\n%s", confBrief.OpenTasks, confBrief.Markdown)
		}
		unconfBrief := BuildBrief(context.Background(), store.Q{}, BriefOptions{
			SessionID:             "conv-brief-taskmd",
			TranscriptPath:        tx,
			ConversationConfirmed: &unconfirmed,
		})
		if strings.Contains(unconfBrief.Markdown, "PICK_UP_A") || len(unconfBrief.OpenTasks) != 0 {
			t.Fatalf("unconfirmed brief leaked task.md: tasks=%+v md=\n%s", unconfBrief.OpenTasks, unconfBrief.Markdown)
		}
	})

	t.Run("mirrored_update_steps_overrides_stale_caller_tasks", func(t *testing.T) {
		tx := writeConv(t, "conv-brief-mirror-plan",
			[]string{
				`{"type":"PLANNER_RESPONSE","step_index":2,"tool_calls":[{"name":"update_steps","args":{"steps":[{"title":"old-live","status":"pending"}]}}]}`,
				`{"type":"CHECKPOINT","step_index":3,"compacted":true}`,
			},
			[]string{
				`{"type":"PLANNER_RESPONSE","step_index":2,"tool_calls":[{"name":"update_steps","args":{"steps":[{"title":"old-live","status":"pending"}]}}]}`,
				`{"type":"CHECKPOINT","step_index":3,"compacted":true}`,
				`{"type":"PLANNER_RESPONSE","step_index":4,"tool_calls":[{"name":"update_steps","args":{"steps":[{"title":"new-plan","status":"pending"}]}}]}`,
			},
			"",
		)
		b := BuildBrief(context.Background(), store.Q{}, BriefOptions{
			SessionID:             "conv-brief-mirror-plan",
			TranscriptPath:        tx,
			ConversationConfirmed: &confirmed,
			OpenTasks:             []string{"old-live"},
		})
		if !strings.Contains(strings.Join(b.OpenTasks, "\n"), "new-plan") || strings.Contains(b.Markdown, "old-live") {
			t.Fatalf("expected new-plan without old-live, tasks=%+v md=\n%s", b.OpenTasks, b.Markdown)
		}
	})

	t.Run("completion_requires_a_shared_plan_beyond_the_preview", func(t *testing.T) {
		prefix := `{"type":"PLANNER_RESPONSE","step_index":2,"tool_calls":[{"name":"update_steps","args":{"steps":[` +
			strings.Repeat(`{"title":"common","status":"pending"},`, 5)
		const tail = `{"title":"review","status":"pending"}]}}]}`
		const completed = `{"type":"PLANNER_RESPONSE","tool_calls":[{"name":"update_steps","args":{"steps":[{"title":"review","status":"done"}]}}]}`
		for _, tc := range []struct {
			last    string
			partial bool
		}{
			{strings.Replace(tail, "review", "publish", 1), true},
			{strings.Replace(tail, "pending", "in_progress", 1), true},
			{" " + tail, false},
		} {
			tx := writeConv(t, "conv-history", []string{prefix + tail}, []string{prefix + tc.last, completed}, "")
			b := BuildBrief(context.Background(), store.Q{}, BriefOptions{
				SessionID: "conv-history", TranscriptPath: tx, ConversationConfirmed: &confirmed,
			})
			if len(b.OpenTasks) != 0 || strings.Contains(b.Markdown, "Partial task list.") != tc.partial {
				t.Errorf("last step %s: expected partial=%t without disputed tasks, got %s", tc.last, tc.partial, b.Markdown)
			}
		}
	})

	t.Run("explicit_empty_plan_never_resurrects_caller_tasks", func(t *testing.T) {
		tx := writeConv(t, "conv-brief-empty-plan",
			[]string{
				`{"type":"PLANNER_RESPONSE","step_index":2,"tool_calls":[{"name":"update_steps","args":{"steps":[{"title":"old-live","status":"pending"}]}}]}`,
				`{"type":"CHECKPOINT","step_index":3,"compacted":true}`,
			},
			[]string{
				`{"type":"PLANNER_RESPONSE","step_index":2,"tool_calls":[{"name":"update_steps","args":{"steps":[{"title":"old-live","status":"pending"}]}}]}`,
				`{"type":"CHECKPOINT","step_index":3,"compacted":true}`,
				`{"type":"PLANNER_RESPONSE","step_index":4,"tool_calls":[{"name":"update_steps","args":{"steps":[{"title":"old-live","status":"done"}]}}]}`,
			},
			"",
		)
		b := BuildBrief(context.Background(), store.Q{}, BriefOptions{
			SessionID:             "conv-brief-empty-plan",
			TranscriptPath:        tx,
			ConversationConfirmed: &confirmed,
			OpenTasks:             []string{"stale-task"},
		})
		if len(b.OpenTasks) != 0 || strings.Contains(b.Markdown, "stale-task") || strings.Contains(b.Markdown, "## Open Tasks") {
			t.Fatalf("explicitly completed plan resurrected tasks: tasks=%+v md=\n%s", b.OpenTasks, b.Markdown)
		}
	})
}
