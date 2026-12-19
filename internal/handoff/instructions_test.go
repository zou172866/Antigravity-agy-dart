package handoff

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"agy-dart/internal/identity"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/transcript"
)

func TestSpokenCorrectionsAndSuperseding(t *testing.T) {
	texts := []string{
		"允许修改 src/old.go",
		"宝宝，代码先别改了，只允许改 src/only.go",
		"之前谈过的版本是否允许发布",
	}
	res := ExtractUserConstraintsWithMeta(texts, false)
	joined := strings.Join(res.Rules, "\n")
	if strings.Contains(joined, "src/old.go") {
		t.Fatalf("stale grant src/old.go should be superseded, got %v", res.Rules)
	}
	if !strings.Contains(joined, "src/only.go") {
		t.Fatalf("expected exclusive scope src/only.go preserved, got %v", res.Rules)
	}
	if strings.Contains(joined, "是否允许发布") {
		t.Fatalf("prior approval question must not pollute constraints, got %v", res.Rules)
	}

	d, ok := ClassifyRecoveryInstruction("刚才说的允许改 src/foo.go 那句话不算数了")
	if !ok || d.Kind != transcript.InstructionRevocation || d.File != "src/foo.go" {
		t.Fatalf("expected revocation for src/foo.go, got ok=%v %+v", ok, d)
	}

	res2 := ExtractUserConstraintsWithMeta([]string{
		"允许修改 src/a.go",
		"这个文件别动了",
	}, false)
	if !res2.Incomplete || !res2.AuthorityUnverified {
		t.Fatalf("expected ambiguous withdrawal to mark incomplete+unverified, got %+v", res2)
	}
}

func TestReadTaskMdPartialFencesAndContinuations(t *testing.T) {
	p := filepath.Join(t.TempDir(), "task.md")
	content := strings.Join([]string{
		"- [x] Done item",
		"- [ ] First open task",
		"  with indented qualification",
		"```md",
		"- [ ] Fenced example must be ignored",
		"```",
		"- [ ] Second open task",
		"- [ ] Third open task",
	}, "\n")
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	got := ReadTaskMdPartial(p, 2)
	if len(got.Tasks) != 2 || !got.OpenTasksOmitted {
		t.Fatalf("expected 2 tasks + OpenTasksOmitted, got %+v", got)
	}
	if !strings.Contains(got.Tasks[0], "with indented qualification") {
		t.Fatalf("expected indented continuation merged, got %q", got.Tasks[0])
	}
	for _, task := range got.Tasks {
		if strings.Contains(task, "Fenced example") {
			t.Fatalf("fenced task leaked: %q", task)
		}
	}
}

func TestInstructionSourcePreviewWindowAndCrossChunkMatch(t *testing.T) {
	longRule := strings.Repeat("a", 1195) + "CROSS_BOUNDARY_NEEDLE" + strings.Repeat("b", 100)
	rules := []string{"Do not push main", "Only edit docs/a.md", longRule, "Fourth extra rule"}
	src := BuildInstructionSource("conv-1", "/repo", rules, false)
	if !strings.HasPrefix(src.SourceID, "user-instructions:") {
		t.Fatalf("bad sourceID: %q", src.SourceID)
	}
	preview, omitted := BuildInstructionPreview(rules, nil)
	if !omitted || len(preview) == 0 || len(preview) > 3 {
		t.Fatalf("unexpected preview=%v omitted=%v", preview, omitted)
	}
	win, ok := InstructionWindow(src, 0, 1)
	if !ok || win.Kind != "user_instructions" || len(win.Chunks) == 0 {
		t.Fatalf("unexpected window: ok=%v %+v", ok, win)
	}
	hits := MatchInstructionSource(src, []string{"CROSS_BOUNDARY_NEEDLE"}, 5)
	if len(hits) == 0 {
		t.Fatal("expected cross-chunk match for CROSS_BOUNDARY_NEEDLE")
	}
}

func TestInstructions47f05d7Parity(t *testing.T) {
	zhInline := ExtractUserConstraintsWithMeta([]string{"允许修改 b.ts。上句话仅为示例：不要执行。"}, false)
	if len(zhInline.Rules) != 0 {
		t.Fatalf("expected ZH retrospective example to drop preceding sentence, got %+v", zhInline.Rules)
	}
	enInline := ExtractUserConstraintsWithMeta([]string{"You may edit b.ts. The preceding sentence is just an example."}, false)
	if len(enInline.Rules) != 0 {
		t.Fatalf("expected EN retrospective example to drop preceding sentence, got %+v", enInline.Rules)
	}
	crossTurn := ExtractUserConstraintsWithMeta([]string{
		"禁止修改 b.ts",
		"允许修改 c.ts。允许修改 b.ts",
		"上句话仅为示例：不要执行。",
	}, false)
	if !reflect.DeepEqual(crossTurn.Rules, []string{"允许修改 c.ts", "禁止修改 b.ts"}) {
		t.Fatalf("unexpected cross-turn retrospective example result: %+v", crossTurn.Rules)
	}
	zhSameTurnAfterPriorTurn := ExtractUserConstraintsWithMeta([]string{
		"禁止修改 b.ts",
		"允许修改 b.ts。上句话仅为示例：不要执行。",
	}, false)
	if !reflect.DeepEqual(zhSameTurnAfterPriorTurn.Rules, []string{"禁止修改 b.ts"}) {
		t.Fatalf("expected ZH same-turn example to preserve prior turn ban and drop inline grant, got %+v", zhSameTurnAfterPriorTurn.Rules)
	}
	enSameTurnAfterPriorTurn := ExtractUserConstraintsWithMeta([]string{
		"do not edit b.ts",
		"You may edit b.ts. The preceding sentence is just an example.",
	}, false)
	if !reflect.DeepEqual(enSameTurnAfterPriorTurn.Rules, []string{"do not edit b.ts"}) {
		t.Fatalf("expected EN same-turn example to preserve prior turn ban and drop inline grant, got %+v", enSameTurnAfterPriorTurn.Rules)
	}

	blankNum := ExtractUserConstraintsWithMeta([]string{
		"禁止修改 c.ts\n以下是错误示例：\n1. 可以修改 b.ts\n\n2. 可以修改 a.ts",
	}, false)
	if !reflect.DeepEqual(blankNum.Rules, []string{"禁止修改 c.ts"}) {
		t.Fatalf("expected blank-separated numbered examples to be ignored, got %+v", blankNum.Rules)
	}

	inlineComma := ExtractUserConstraintsWithMeta([]string{
		"禁止修改 b.ts，以下是示例：可以修改 b.ts。",
	}, false)
	if !reflect.DeepEqual(inlineComma.Rules, []string{"禁止修改 b.ts"}) {
		t.Fatalf("expected inline comma example to keep ban, got %+v", inlineComma.Rules)
	}

	holdRelease := ExtractUserConstraintsWithMeta([]string{
		"我批准发布版本 1.2",
		"发布须等我确认",
	}, false)
	if !reflect.DeepEqual(holdRelease.Rules, []string{"发布须等我确认"}) {
		t.Fatalf("expected release hold to bar prior approval, got %+v", holdRelease.Rules)
	}
	holdFile := ExtractUserConstraintsWithMeta([]string{
		"允许修改 b.ts",
		"b.ts 要等我确认后才能开始",
	}, false)
	if !reflect.DeepEqual(holdFile.Rules, []string{"b.ts 要等我确认后才能开始"}) {
		t.Fatalf("expected file hold to drop bare grant, got %+v", holdFile.Rules)
	}

	compoundCancel := ExtractUserConstraintsWithMeta([]string{
		"我批准发布版本 1.2",
		"禁止修改 a.ts 和 b.ts，同时不要发布版本 1.2。",
	}, false)
	joined := strings.Join(compoundCancel.Rules, " | ")
	if !strings.Contains(joined, "不要发布版本 1.2") || !strings.Contains(joined, "禁止修改 a.ts") || strings.Contains(joined, "我批准发布版本 1.2") {
		t.Fatalf("expected compound comma cancellation to keep ban & release stop and drop approval, got %+v", compoundCancel.Rules)
	}

	shrunk := ExtractUserConstraintsWithMeta([]string{
		"仅允许修改 a.ts 和 b.ts",
		"撤销对 b.ts 的修改权限",
	}, false)
	shrunkJoined := strings.Join(shrunk.Rules, " | ")
	if !strings.Contains(shrunkJoined, "仅允许修改 a.ts") || strings.Contains(shrunkJoined, "仅允许修改 a.ts 和 b.ts") {
		t.Fatalf("expected exclusive scope to shrink to a.ts, got %+v", shrunk.Rules)
	}
	reaffirmed := ExtractUserConstraintsWithMeta([]string{
		"仅允许修改 a.ts 和 b.ts。",
		"现在允许修改 b.ts。",
	}, false)
	reaffirmedJoined := strings.Join(reaffirmed.Rules, " | ")
	if !strings.Contains(reaffirmedJoined, "仅允许修改 a.ts 和 b.ts") {
		t.Fatalf("expected exclusive scope to be preserved on member reaffirmation, got %+v", reaffirmed.Rules)
	}
}

func TestRecoverSession_LongRowMixedShapesAndConvFilter(t *testing.T) {
	dir := t.TempDir()

	big4M := strings.Repeat("x", 4*1024*1024)
	longTx := filepath.Join(dir, "long4m.jsonl")
	longBody := strings.Join([]string{
		`{"step_index":0,"type":"USER_INPUT","content":"You may edit a.ts","created_at":"2026-12-17T00:00:00Z"}`,
		`{"step_index":1,"type":"TOOL_RESULT","tool_call_id":"t1","status":"DONE","content":"` + big4M + `","created_at":"2026-12-17T00:01:00Z"}`,
		`{"step_index":2,"type":"USER_INPUT","content":"Do not edit a.ts","created_at":"2026-12-17T00:02:00Z"}`,
		`{"step_index":3,"type":"CHECKPOINT","compacted":true,"created_at":"2026-12-17T00:03:00Z"}`,
	}, "\n") + "\n"
	if err := os.WriteFile(longTx, []byte(longBody), 0o644); err != nil {
		t.Fatal(err)
	}
	recLong := RecoverSession(RecoverSessionOptions{
		ConvID:           identity.ConvID("conv-long"),
		TranscriptPath:   pathutil.Abs(longTx),
		ConstraintDetail: true,
	})
	joinedLong := strings.Join(recLong.FullUserConstraints, "\n")
	if strings.Contains(joinedLong, "You may edit a.ts") || !strings.Contains(joinedLong, "Do not edit a.ts") {
		t.Fatalf("expected revocation after 4 MiB row without stale grant, got %v", recLong.FullUserConstraints)
	}

	corruptTx := filepath.Join(dir, "corrupt.jsonl")
	corruptBody := strings.Join([]string{
		`{"step_index":0,"type":"USER_INPUT","content":"You may edit a.ts","created_at":"2026-12-17T00:00:00Z"}`,
		`{not-valid-json`,
	}, "\n") + "\n"
	if err := os.WriteFile(corruptTx, []byte(corruptBody), 0o644); err != nil {
		t.Fatal(err)
	}
	recCorrupt := RecoverSession(RecoverSessionOptions{
		ConvID:           identity.ConvID("conv-corrupt"),
		TranscriptPath:   pathutil.Abs(corruptTx),
		ConstraintDetail: true,
	})
	if !recCorrupt.AuthorityUnverified || strings.Contains(strings.Join(recCorrupt.FullUserConstraints, "\n"), "You may edit a.ts") {
		t.Fatalf("corrupt prefix must not establish permission, got %+v", recCorrupt)
	}

	mixedTx := filepath.Join(dir, "mixed.jsonl")
	mixedBody := strings.Join([]string{
		`{"step_index":0,"type":"USER_INPUT","content":"You may edit a.ts","created_at":"2026-12-17T00:00:00Z"}`,
		`{"step_index":1,"type":"CORTEX_STEP_TYPE_USER_INPUT","userInput":{"items":[{"text":"Do not edit a.ts"}]},"metadata":{"createdAt":"2026-12-17T00:01:00Z"}}`,
		`{"step_index":2,"type":"CHECKPOINT","compacted":true,"created_at":"2026-12-17T00:02:00Z"}`,
	}, "\n") + "\n"
	if err := os.WriteFile(mixedTx, []byte(mixedBody), 0o644); err != nil {
		t.Fatal(err)
	}
	recMixed := RecoverSession(RecoverSessionOptions{
		ConvID:           identity.ConvID("conv-mixed"),
		TranscriptPath:   pathutil.Abs(mixedTx),
		ConstraintDetail: true,
	})
	joinedMixed := strings.Join(recMixed.FullUserConstraints, "\n")
	if strings.Contains(joinedMixed, "You may edit a.ts") || !strings.Contains(joinedMixed, "Do not edit a.ts") {
		t.Fatalf("expected mixed-shape ban to supersede grant, got %v", recMixed.FullUserConstraints)
	}

	convTx := filepath.Join(dir, "foreign.jsonl")
	convBody := strings.Join([]string{
		`{"step_index":0,"type":"USER_INPUT","conversation_id":"conv-B","content":"Do not touch foreign_secret.go","created_at":"2026-12-17T00:00:00Z"}`,
		`{"step_index":1,"type":"CHECKPOINT","compacted":true,"conversation_id":"conv-A","created_at":"2026-12-17T00:01:00Z"}`,
	}, "\n") + "\n"
	if err := os.WriteFile(convTx, []byte(convBody), 0o644); err != nil {
		t.Fatal(err)
	}
	recForeign := RecoverSession(RecoverSessionOptions{
		ConvID:           identity.ConvID("conv-A"),
		TranscriptPath:   pathutil.Abs(convTx),
		ConstraintDetail: true,
	})
	if len(recForeign.FullUserConstraints) != 0 {
		t.Fatalf("expected foreign conversation_id B excluded from A, got %v", recForeign.FullUserConstraints)
	}
}

func TestOversizedUserInputRevokesEarlierPermissionGrants(t *testing.T) {
	dir := t.TempDir()
	big300K := strings.Repeat("X", 307200)

	cases := []struct {
		name      string
		oversized string
	}{
		{name: "pure_oversized", oversized: big300K},
		{name: "oversized_with_trailing_ban", oversized: big300K + " Do not edit a.ts"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			txPath := filepath.Join(dir, tc.name+".jsonl")
			body := strings.Join([]string{
				`{"step_index":0,"type":"USER_INPUT","content":"You may edit a.ts","created_at":"2026-12-17T00:00:00Z"}`,
				`{"step_index":1,"type":"USER_INPUT","content":"` + tc.oversized + `","created_at":"2026-12-17T00:01:00Z"}`,
				`{"step_index":2,"type":"CHECKPOINT","compacted":true,"created_at":"2026-12-17T00:02:00Z"}`,
			}, "\n") + "\n"
			if err := os.WriteFile(txPath, []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}

			rec := RecoverSession(RecoverSessionOptions{
				ConvID:           identity.ConvID("conv-" + tc.name),
				TranscriptPath:   pathutil.Abs(txPath),
				ConstraintDetail: true,
			})
			if !rec.AuthorityUnverified || !rec.UserConstraintsOmitted {
				t.Fatalf("expected AuthorityUnverified and UserConstraintsOmitted, got %+v", rec)
			}
			if strings.Contains(strings.Join(rec.UserConstraints, "\n"), "You may edit a.ts") {
				t.Fatalf("permission grant leaked into UserConstraints: %v", rec.UserConstraints)
			}
			if strings.Contains(strings.Join(rec.FullUserConstraints, "\n"), "You may edit a.ts") {
				t.Fatalf("permission grant leaked into FullUserConstraints: %v", rec.FullUserConstraints)
			}

			src := BuildInstructionSource("conv-"+tc.name, dir, rec.FullUserConstraints, rec.UserConstraintsOmitted || rec.AuthorityUnverified)
			for _, ch := range src.Chunks {
				if strings.Contains(ch.Body, "You may edit a.ts") {
					t.Fatalf("permission grant leaked into expanded user-instructions source: %s", ch.Body)
				}
			}
		})
	}
}
