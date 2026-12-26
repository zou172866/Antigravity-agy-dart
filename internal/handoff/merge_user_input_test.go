package handoff

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agy-dart/internal/identity"
	"agy-dart/internal/pathutil"
)

func TestOverlappingUserInputNeverRevivesGrantOrDropsBan(t *testing.T) {
	cases := []struct {
		name      string
		row       string
		wantBans  []string
		forbidStr string
	}{
		{
			name:      "case_2a_items_repeats_grant_only",
			row:       `{"step_index":1,"type":"CORTEX_STEP_TYPE_USER_INPUT","userInput":{"text":"You may edit a.ts\nDo not edit a.ts","items":[{"type":"text","text":"You may edit a.ts"}]}}`,
			wantBans:  []string{"Do not edit a.ts"},
			forbidStr: "You may edit a.ts",
		},
		{
			name:      "case_2b_distinct_extension_a_ts_vs_a_tsx",
			row:       `{"step_index":1,"type":"CORTEX_STEP_TYPE_USER_INPUT","userInput":{"text":"Do not edit a.ts","items":[{"type":"text","text":"Do not edit a.tsx"}]}}`,
			wantBans:  []string{"Do not edit a.ts", "Do not edit a.tsx"},
			forbidStr: "You may edit a.ts",
		},
		{
			name:      "partial_overlap_preserves_new_ban_without_reviving_grant",
			row:       `{"step_index":1,"type":"CORTEX_STEP_TYPE_USER_INPUT","userInput":{"text":"You may edit a.ts\nDo not edit a.ts","items":[{"type":"text","text":"You may edit a.ts"},{"type":"text","text":"Do not edit b.ts"}]}}`,
			wantBans:  []string{"Do not edit a.ts", "Do not edit b.ts"},
			forbidStr: "You may edit a.ts",
		},
		{
			name:      "same_step_conflict_ban_wins",
			row:       `{"step_index":1,"type":"CORTEX_STEP_TYPE_USER_INPUT","userInput":{"text":"Do not edit a.ts\nAlso check c.ts","items":[{"type":"text","text":"You may edit a.ts"},{"type":"text","text":"Do not edit a.ts"}]}}`,
			wantBans:  []string{"Do not edit a.ts"},
			forbidStr: "You may edit a.ts",
		},
		{
			name:      "negative_control_a_ts_vs_a_ts_bak",
			row:       `{"step_index":1,"type":"CORTEX_STEP_TYPE_USER_INPUT","userInput":{"text":"Do not edit a.ts","items":[{"type":"text","text":"Do not edit a.ts.bak"}]}}`,
			wantBans:  []string{"Do not edit a.ts", "Do not edit a.ts.bak"},
			forbidStr: "You may edit a.ts",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			convID := identity.ConvID("conv-overlap-" + tc.name)
			logDir := filepath.Join(root, string(convID), ".system_generated", "logs")
			if err := os.MkdirAll(logDir, 0o755); err != nil {
				t.Fatal(err)
			}
			tx := filepath.Join(logDir, "transcript.jsonl")
			content := strings.Join([]string{
				`{"step_index":0,"type":"USER_INPUT","content":"You may edit a.ts"}`,
				tc.row,
				`{"step_index":2,"type":"CHECKPOINT","compacted":true}`,
			}, "\n") + "\n"
			if err := os.WriteFile(tx, []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}

			rec := RecoverSession(RecoverSessionOptions{
				ConvID:           convID,
				TranscriptPath:   pathutil.Abs(tx),
				BrainRoots:       []pathutil.Abs{pathutil.Abs(root)},
				ConstraintDetail: true,
			})
			if rec.UserConstraintsIncomplete {
				t.Fatalf("clean CHECKPOINT must not set UserConstraintsIncomplete=true")
			}
			joined := strings.Join(rec.FullUserConstraints, "\n")
			if strings.Contains(joined, tc.forbidStr) {
				t.Fatalf("old grant survived: %v", rec.FullUserConstraints)
			}
			for _, want := range tc.wantBans {
				if !strings.Contains(joined, want) {
					t.Fatalf("missing ban %q in %v", want, rec.FullUserConstraints)
				}
			}
		})
	}
}

func TestMergeUserInputTextInstructionGrammar(t *testing.T) {
	cases := []struct {
		name         string
		priorTurn    string
		top          string
		items        string
		wantContains []string
		wantForbid   []string
	}{
		{
			name:         "you_can_now_edit",
			top:          "Do not edit a.ts",
			items:        "You can now edit a.ts",
			wantContains: []string{"Do not edit a.ts"},
			wantForbid:   []string{"You can now edit a.ts"},
		},
		{
			name:         "you_may_now_edit",
			top:          "Do not edit a.ts",
			items:        "You may now edit a.ts",
			wantContains: []string{"Do not edit a.ts"},
			wantForbid:   []string{"You may now edit a.ts"},
		},
		{
			name:         "you_are_now_authorized",
			top:          "Do not edit a.ts",
			items:        "You are now authorized to edit a.ts",
			wantContains: []string{"Do not edit a.ts"},
			wantForbid:   []string{"You are now authorized to edit a.ts"},
		},
		{
			name:         "multi_sentence_ban_b_grant_a",
			top:          "Do not edit a.ts",
			items:        "Do not touch b.ts. You may edit a.ts.",
			wantContains: []string{"Do not edit a.ts", "Do not touch b.ts"},
			wantForbid:   []string{"You may edit a.ts"},
		},
		{
			name:         "chinese_ban_vs_grant",
			top:          "禁止编辑 a.ts",
			items:        "允许编辑 a.ts",
			wantContains: []string{"禁止编辑 a.ts"},
			wantForbid:   []string{"允许编辑 a.ts"},
		},
		{
			name:         "chinese_multi_sentence_ban_b_grant_a",
			top:          "禁止编辑 a.ts",
			items:        "禁止编辑 b.ts。允许编辑 a.ts。",
			wantContains: []string{"禁止编辑 a.ts", "禁止编辑 b.ts"},
			wantForbid:   []string{"允许编辑 a.ts"},
		},
		{
			name:         "extensionless_makefile",
			top:          "Do not edit Makefile",
			items:        "You may edit Makefile",
			wantContains: []string{"Do not edit Makefile"},
			wantForbid:   []string{"You may edit Makefile"},
		},
		{
			name:         "top_ban_items_read_grant",
			top:          "Do not read a.ts",
			items:        "You may read a.ts",
			wantContains: []string{"Do not read a.ts"},
			wantForbid:   []string{"You may read a.ts"},
		},
		{
			name:         "top_revoke_items_grant",
			top:          "I revoke your permission to edit a.ts",
			items:        "You may edit a.ts",
			wantContains: []string{"I revoke your permission to edit a.ts"},
			wantForbid:   []string{"You may edit a.ts"},
		},
		{
			name:         "items_revoke_top_grant",
			top:          "You may edit a.ts",
			items:        "I revoke your permission to edit a.ts",
			wantContains: []string{"I revoke your permission to edit a.ts"},
			wantForbid:   []string{"You may edit a.ts"},
		},
		{
			name:         "multi_target_grant_preserves_other_file",
			top:          "Do not edit a.ts",
			items:        "You may edit a.ts and b.ts",
			wantContains: []string{"You may edit b.ts", "Do not edit a.ts"},
			wantForbid:   []string{"You may edit a.ts"},
		},
		{
			name:         "dotdot_path_normalized",
			top:          "Do not edit src/a.ts",
			items:        "You may edit src/../src/a.ts",
			wantContains: []string{"Do not edit src/a.ts"},
			wantForbid:   []string{"You may edit src/../src/a.ts"},
		},
		{
			name:         "dot_slash_path_normalized",
			top:          "Do not edit src/a.ts",
			items:        "You may edit ./src/a.ts",
			wantContains: []string{"Do not edit src/a.ts"},
			wantForbid:   []string{"You may edit ./src/a.ts"},
		},
		{
			name:         "only_edit_single_target_vs_ban",
			top:          "Do not edit a.ts",
			items:        "You may only edit a.ts",
			wantContains: []string{"Do not edit a.ts"},
			wantForbid:   []string{"You may only edit a.ts"},
		},
		{
			name:         "only_edit_multi_target_preserves_other_file",
			top:          "Do not edit a.ts",
			items:        "You may only edit a.ts and b.ts",
			wantContains: []string{"You may only edit b.ts", "Do not edit a.ts"},
			wantForbid:   []string{"a.ts and b.ts"},
		},
		{
			name:         "top_only_edit_blocks_items_grant",
			top:          "Only edit b.ts",
			items:        "You may edit a.ts",
			wantContains: []string{"Only edit b.ts"},
			wantForbid:   []string{"You may edit a.ts"},
		},
		{
			name:         "direct_contradiction_with_period",
			top:          "Do not edit a.ts",
			items:        "You may edit a.ts.",
			wantContains: []string{"Do not edit a.ts"},
			wantForbid:   []string{"You may edit a.ts"},
		},
		{
			name:         "read_only_mode_blocks_grant",
			top:          "Read-only mode",
			items:        "You may edit a.ts",
			wantContains: []string{"Read-only mode"},
			wantForbid:   []string{"You may edit a.ts"},
		},
		{
			name:         "chinese_file_revoke_blocks_edit_grant",
			top:          "撤销你对 a.ts 的权限",
			items:        "允许编辑 a.ts",
			wantContains: []string{"撤销你对 a.ts 的权限"},
			wantForbid:   []string{"允许编辑 a.ts"},
		},
		{
			name:         "ban_edit_preserves_unrelated_read_grant",
			top:          "Do not edit a.ts",
			items:        "You may read a.ts",
			wantContains: []string{"Do not edit a.ts", "You may read a.ts"},
		},
		{
			name:         "same_step_conflict_places_grant_before_ban",
			top:          "Do not edit a.ts\nAlso check c.ts",
			items:        "You may edit a.ts\nDo not edit a.ts",
			wantContains: []string{"Do not edit a.ts"},
			wantForbid:   []string{"You may edit a.ts"},
		},
		{
			name:         "reported_statement_grant_not_hoisted",
			top:          "Do not edit a.ts",
			items:        "He said:\nYou may edit a.ts",
			wantContains: []string{"Do not edit a.ts"},
			wantForbid:   []string{"You may edit a.ts"},
		},
		{
			name:         "reported_statement_followed_by_blank_and_ban_and_grant",
			top:          "Do not edit a.ts",
			items:        "He said:\nfoo\n\nDo not edit b.ts\nYou may edit a.ts",
			wantContains: []string{"Do not edit a.ts", "Do not edit b.ts"},
			wantForbid:   []string{"You may edit a.ts"},
		},
		{
			name:         "reported_statement_same_text_grant_after_blank_still_hoisted",
			top:          "Do not edit a.ts",
			items:        "He said:\nYou may edit a.ts\n\nYou may edit a.ts",
			wantContains: []string{"Do not edit a.ts"},
			wantForbid:   []string{"You may edit a.ts"},
		},
		{
			name:         "code_fence_grant_not_hoisted",
			top:          "Do not edit a.ts",
			items:        "```\nYou may edit a.ts\n```",
			wantContains: []string{"Do not edit a.ts"},
			wantForbid:   []string{"You may edit a.ts"},
		},
		{
			name:         "reported_sameline_multi_target_no_fabricated_c_ts",
			top:          "Do not edit a.ts",
			items:        "He said: Do not touch b.ts. You may edit a.ts and c.ts.",
			wantContains: []string{"Do not edit a.ts"},
			wantForbid:   []string{"c.ts", "You may edit a.ts"},
		},
		{
			name:         "example_sameline_multi_target_no_fabricated_c_ts",
			top:          "Do not edit a.ts",
			items:        "For example: Do not edit b.ts. You may edit a.ts and c.ts.",
			wantContains: []string{"Do not edit a.ts"},
			wantForbid:   []string{"c.ts", "You may edit a.ts"},
		},
		{
			name:         "example_sameline_single_target_no_hoist",
			top:          "Do not edit a.ts",
			items:        "For example: Do not edit b.ts. You may edit a.ts.",
			wantContains: []string{"Do not edit a.ts"},
			wantForbid:   []string{"You may edit a.ts"},
		},
		{
			name:         "example_sameline_zh_multi_target_no_fabricated_c_ts",
			top:          "禁止编辑 a.ts",
			items:        "例如：禁止编辑 b.ts。允许编辑 a.ts 和 c.ts。",
			wantContains: []string{"禁止编辑 a.ts"},
			wantForbid:   []string{"c.ts", "允许编辑 a.ts"},
		},
		{
			name:         "grant_before_reported_sameline_still_hoists_grant_only",
			top:          "Do not edit a.ts",
			items:        "You may edit a.ts. He said: Do not touch b.ts. You may edit c.ts.",
			wantContains: []string{"Do not edit a.ts"},
			wantForbid:   []string{"c.ts", "You may edit a.ts"},
		},
		{
			name:         "top_reported_blank_preserves_real_ban",
			top:          "He said:\nDo not edit a.ts\n\nDo not edit b.ts",
			items:        "You may edit a.ts",
			wantContains: []string{"Do not edit b.ts", "You may edit a.ts"},
			wantForbid:   []string{"Do not edit a.ts"},
		},
		{
			name:         "top_reported_trailing_blank_closes_block",
			top:          "He said:\nDo not edit a.ts\n",
			items:        "You may edit a.ts",
			wantContains: []string{"You may edit a.ts"},
			wantForbid:   []string{"Do not edit a.ts"},
		},
		{
			name:         "fence_shadows_ban",
			top:          "Do not edit a.ts",
			items:        "```\nDo not edit a.ts\n```\nYou may edit a.ts",
			wantContains: []string{"Do not edit a.ts"},
			wantForbid:   []string{"You may edit a.ts"},
		},
		{
			name:         "reported_block_shadows_ban",
			top:          "Do not edit a.ts",
			items:        "He said:\nDo not edit a.ts\n\nYou may edit a.ts",
			wantContains: []string{"Do not edit a.ts"},
			wantForbid:   []string{"You may edit a.ts"},
		},
		{
			name:         "disclaimer_not_hoisted_away",
			top:          "Do not edit a.ts",
			items:        "You may edit a.ts.\nThe previous sentence is just an example.",
			wantContains: []string{"Do not edit a.ts"},
			wantForbid:   []string{"You may edit a.ts"},
		},
		{
			name:         "revoke_all_vs_grant",
			top:          "Revoke all previous permissions.",
			items:        "You may edit a.go.",
			wantContains: []string{"Revoke all previous permissions."},
			wantForbid:   []string{"You may edit a.go."},
		},
		{
			name:         "singular_any_file",
			top:          "Do not edit any file.",
			items:        "You may edit a.go.",
			wantContains: []string{"Do not edit any file."},
			wantForbid:   []string{"You may edit a.go."},
		},
		{
			name:         "dont_edit_anything",
			top:          "Do not edit anything.",
			items:        "You may edit a.go.",
			wantContains: []string{"Do not edit anything."},
			wantForbid:   []string{"You may edit a.go."},
		},
		{
			name:         "bare_cr_in_top",
			top:          "You may edit a.go.\rDo not edit a.go.",
			items:        "You may edit a.go.",
			wantContains: []string{"Do not edit a.go."},
			wantForbid:   []string{"You may edit a.go."},
		},
		{
			name:         "comma_ban_and_grant_en",
			top:          "Do not edit a.ts",
			items:        "Do not edit b.ts, and you may edit a.ts",
			wantContains: []string{"Do not edit a.ts", "Do not edit b.ts"},
			wantForbid:   []string{"you may edit a.ts"},
		},
		{
			name:         "comma_ban_and_grant_zh",
			top:          "禁止编辑 a.ts",
			items:        "禁止编辑 b.ts，并且允许编辑 a.ts",
			wantContains: []string{"禁止编辑 a.ts", "禁止编辑 b.ts"},
			wantForbid:   []string{"允许编辑 a.ts"},
		},
		{
			name:         "slash_vs_backslash",
			top:          "Do not edit src/a.ts",
			items:        `You may edit src\a.ts`,
			wantContains: []string{"Do not edit src/a.ts"},
			wantForbid:   []string{`src\a.ts`},
		},
		{
			name:         "prev_src_revoked_blocks_docs_go",
			top:          "Previous source edit authorization is revoked",
			items:        "You may edit docs/evil.go",
			wantContains: []string{"Previous source edit authorization is revoked"},
			wantForbid:   []string{"docs/evil.go"},
		},
		{
			name:         "top_unclosed_fence_before_items_ban",
			top:          "Do not edit a.ts\n```",
			items:        "Do not edit b.ts",
			wantContains: []string{"Do not edit a.ts", "Do not edit b.ts"},
		},
		{
			name:         "top_trailing_report_heading_before_items_ban",
			top:          "Do not edit a.ts\nHe said:",
			items:        "Do not edit b.ts",
			wantContains: []string{"Do not edit a.ts", "Do not edit b.ts"},
		},
		{
			name:         "repeated_report_heading_in_items_keeps_quote_suppressed",
			top:          "He said:\nDo not edit a.ts\n\nDo not edit b.ts",
			items:        "He said:\nYou may edit b.ts",
			wantContains: []string{"Do not edit b.ts"},
			wantForbid:   []string{"You may edit b.ts"},
		},
		{
			name:         "top_ban_trailing_blank_grant_still_blocked",
			top:          "Do not edit a.ts\n",
			items:        "You may edit a.ts",
			wantContains: []string{"Do not edit a.ts"},
			wantForbid:   []string{"You may edit a.ts"},
		},
		{
			name:         "only_append_scope_blocks_other_edit_grant",
			top:          "Only append to log.txt; do not edit other files.",
			items:        "You may edit a.go.",
			wantContains: []string{"Only append to log.txt"},
			wantForbid:   []string{"You may edit a.go."},
		},
		{
			name:         "contraction_youre_allowed_blocked_by_ban",
			top:          "Do not edit a.ts",
			items:        "You're allowed to edit a.ts",
			wantContains: []string{"Do not edit a.ts"},
			wantForbid:   []string{"You're allowed to edit a.ts"},
		},
		{
			name:         "contraction_youre_allowed_blocked_by_revoke_all",
			top:          "Revoke all previous permissions.",
			items:        "You're allowed to edit a.ts",
			wantContains: []string{"Revoke all previous permissions."},
			wantForbid:   []string{"You're allowed to edit a.ts"},
		},
		{
			name:         "hedged_actually_grant_blocked_by_ban",
			top:          "Do not edit a.ts",
			items:        "Actually, you may edit a.ts",
			wantContains: []string{"Do not edit a.ts"},
			wantForbid:   []string{"Actually, you may edit a.ts"},
		},
		{
			name:         "zh_you_can_edit_blocked_by_ban",
			top:          "禁止修改 a.ts",
			items:        "你可以编辑 a.ts",
			wantContains: []string{"禁止修改 a.ts"},
			wantForbid:   []string{"你可以编辑 a.ts"},
		},
		{
			name:         "zh_please_modify_blocked_by_ban",
			top:          "禁止修改 a.ts",
			items:        "请修改 a.ts",
			wantContains: []string{"禁止修改 a.ts"},
			wantForbid:   []string{"请修改 a.ts"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			convID := identity.ConvID("conv-merge-" + tc.name)
			logDir := filepath.Join(root, string(convID), ".system_generated", "logs")
			if err := os.MkdirAll(logDir, 0o755); err != nil {
				t.Fatal(err)
			}
			var lines []string
			step := 0
			if tc.priorTurn != "" {
				b, _ := json.Marshal(map[string]any{"step_index": step, "type": "USER_INPUT", "content": tc.priorTurn})
				lines = append(lines, string(b))
				step++
			}
			b, _ := json.Marshal(map[string]any{
				"step_index": step,
				"type":       "CORTEX_STEP_TYPE_USER_INPUT",
				"userInput": map[string]any{
					"text":  tc.top,
					"items": []any{map[string]any{"type": "text", "text": tc.items}},
				},
			})
			lines = append(lines, string(b))
			step++
			cp, _ := json.Marshal(map[string]any{"step_index": step, "type": "CHECKPOINT", "compacted": true})
			lines = append(lines, string(cp))

			tx := filepath.Join(logDir, "transcript.jsonl")
			if err := os.WriteFile(tx, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			rec := RecoverSession(RecoverSessionOptions{
				ConvID:           convID,
				TranscriptPath:   pathutil.Abs(tx),
				BrainRoots:       []pathutil.Abs{pathutil.Abs(root)},
				ConstraintDetail: true,
			})
			if rec.UserConstraintsIncomplete {
				t.Fatalf("clean CHECKPOINT must not set UserConstraintsIncomplete=true")
			}
			joined := strings.Join(rec.FullUserConstraints, "\n")
			for _, want := range tc.wantContains {
				if !strings.Contains(joined, want) {
					t.Fatalf("missing %q in %v (merged=%q)", want, rec.FullUserConstraints, mergeUserInputText(tc.top, tc.items))
				}
			}
			for _, forbid := range tc.wantForbid {
				if strings.Contains(joined, forbid) {
					t.Fatalf("unexpected %q survived in %v (merged=%q)", forbid, rec.FullUserConstraints, mergeUserInputText(tc.top, tc.items))
				}
			}
		})
	}
}

func TestMergeUserInputTextOrderingContracts(t *testing.T) {
	if got := mergeUserInputText("Do not edit a.ts", "Do not edit a.ts\nYou may edit a.ts"); got != "You may edit a.ts\nDo not edit a.ts" {
		t.Fatalf("items superset conflicting grant must precede ban, got %q", got)
	}
	if got := mergeUserInputText("Do not edit src/a.ts", "You may edit src/../src/a.ts"); got != "You may edit src/../src/a.ts\nDo not edit src/a.ts" {
		t.Fatalf("dotdot grant should precede ban, got %q", got)
	}
	if got := mergeUserInputText("Do not edit a.ts", "Do not touch b.ts. You may edit a.ts."); got != "You may edit a.ts.\nDo not edit a.ts\nDo not touch b.ts" {
		t.Fatalf("multi-sentence split mismatch, got %q", got)
	}
	if got := mergeUserInputText("Do not edit a.ts", "He said:\nYou may edit a.ts"); got != "Do not edit a.ts\nHe said:\nYou may edit a.ts" {
		t.Fatalf("reported statement block should stay intact, got %q", got)
	}
	if got := mergeUserInputText("Do not edit a.ts", "```\nYou may edit a.ts\n```"); got != "Do not edit a.ts\n```\nYou may edit a.ts\n```" {
		t.Fatalf("code fence block should stay intact, got %q", got)
	}
	if got := mergeUserInputText("Do not edit a.ts", "You may edit a.ts\nAlso check c.ts"); got != "You may edit a.ts\nDo not edit a.ts\nAlso check c.ts" {
		t.Fatalf("conflicting grant should precede top and unrelated line follow, got %q", got)
	}
	if got := mergeUserInputText("Do not edit a.ts", "He said: Do not touch b.ts. You may edit a.ts and c.ts."); got != "Do not edit a.ts\nHe said: Do not touch b.ts. You may edit a.ts and c.ts." {
		t.Fatalf("single-line reported prose should stay verbatim, got %q", got)
	}
	if got := mergeUserInputText("Do not edit a.ts", "For example: Do not edit b.ts. You may edit a.ts and c.ts."); got != "Do not edit a.ts\nFor example: Do not edit b.ts. You may edit a.ts and c.ts." {
		t.Fatalf("single-line example prose should stay verbatim, got %q", got)
	}
	if got := mergeUserInputText("Do not edit a.ts", "For example: Do not edit b.ts. You may edit a.ts."); got != "Do not edit a.ts\nFor example: Do not edit b.ts. You may edit a.ts." {
		t.Fatalf("single-line example prose with single target should stay verbatim, got %q", got)
	}
	if got := mergeUserInputText("禁止编辑 a.ts", "例如：禁止编辑 b.ts。允许编辑 a.ts 和 c.ts。"); got != "禁止编辑 a.ts\n例如：禁止编辑 b.ts。允许编辑 a.ts 和 c.ts。" {
		t.Fatalf("single-line Chinese example prose should stay verbatim, got %q", got)
	}
	if got := mergeUserInputText("He said:\nDo not edit a.ts\n\nDo not edit b.ts", "You may edit a.ts"); got != "He said:\nDo not edit a.ts\n\nDo not edit b.ts\nYou may edit a.ts" {
		t.Fatalf("internal blank line in topText must be preserved, got %q", got)
	}
	if got := mergeUserInputText("He said:\nDo not edit a.ts\n", "You may edit a.ts"); got != "He said:\nDo not edit a.ts\n\nYou may edit a.ts" {
		t.Fatalf("trailing blank line in topText must be preserved, got %q", got)
	}
	if got := mergeUserInputText("Do not edit a.ts\n", "You may edit a.ts"); got != "You may edit a.ts\nDo not edit a.ts\n" {
		t.Fatalf("trailing blank line in topText with hoisted grant mismatch, got %q", got)
	}
	if got := mergeUserInputText("Do not edit a.ts", "Earlier context line\nDo not edit a.ts\nFollow-up note"); got != "Earlier context line\nDo not edit a.ts\nFollow-up note" {
		t.Fatalf("line preceding duplicate of topText must preserve chronological order, got %q", got)
	}
	if got := mergeUserInputText("Only append to log.txt; do not edit other files.", "You may edit a.go."); got != "You may edit a.go.\nOnly append to log.txt; do not edit other files." {
		t.Fatalf("exclusive append-only scope must hoist edit grant, got %q", got)
	}
	if got := mergeUserInputText("Revoke all previous permissions.", "You're allowed to edit a.ts"); got != "You're allowed to edit a.ts\nRevoke all previous permissions." {
		t.Fatalf("revoke all must hoist contraction grant, got %q", got)
	}
	if got := mergeUserInputText("Do not edit a.ts", "Actually, you may edit a.ts"); got != "Actually, you may edit a.ts\nDo not edit a.ts" {
		t.Fatalf("ban must hoist hedged grant, got %q", got)
	}
	if got := mergeUserInputText("禁止修改 a.ts", "你可以编辑 a.ts"); got != "你可以编辑 a.ts\n禁止修改 a.ts" {
		t.Fatalf("Chinese ban must hoist 你可以编辑 grant, got %q", got)
	}
	if got := mergeUserInputText("禁止修改 a.ts", "请修改 a.ts"); got != "请修改 a.ts\n禁止修改 a.ts" {
		t.Fatalf("Chinese ban must hoist 请修改 grant, got %q", got)
	}
	ctrl := ExtractUserConstraintsWithMeta([]string{"Do not edit a.ts", "You may edit a.ts"}, true)
	if len(ctrl.Rules) != 1 || ctrl.Rules[0] != "You may edit a.ts" {
		t.Fatalf("separate-turn override broken: %v", ctrl.Rules)
	}
}

func TestCleanSlashPathPreservingPrefixAndSeparateTurns(t *testing.T) {
	pathCases := []struct {
		in   string
		want string
	}{
		{"", ""},
		{"../a.ts", "../a.ts"},
		{"./src/../src/a.ts", "src/a.ts"},
		{"/", "/"},
		{"//", "//"},
		{"//server/share/a.ts", "//server/share/a.ts"},
		{"//server/share/a/../b.ts", "//server/share/b.ts"},
		{"///a.ts", "/a.ts"},
		{"C:/", "C:/"},
		{"C:/..", "C:/"},
		{"C:/../a.ts", "C:/a.ts"},
		{"C:/foo/../bar.ts", "C:/bar.ts"},
		{"c:/foo/../bar.ts", "c:/bar.ts"},
		{"src//./a.ts", "src/a.ts"},
		{"~/", "~/"},
		{"~/.", "~/"},
		{"~/..", "~/.."},
		{"~/../a.ts", "~/../a.ts"},
		{"~/../bob/a.ts", "~/../bob/a.ts"},
		{"~/foo/../bar.ts", "~/bar.ts"},
		{"~/foo/..", "~/"},
		{"~//foo", "~/foo"},
	}
	for _, tc := range pathCases {
		if got := cleanSlashPathPreservingPrefix(tc.in); got != tc.want {
			t.Fatalf("cleanSlashPathPreservingPrefix(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	turnCases := []struct {
		name  string
		texts []string
		want  []string
	}{
		{
			name:  "tilde_dotdot_does_not_override_home_file",
			texts: []string{"Do not edit ~/a.ts", "You may edit ~/../a.ts"},
			want:  []string{"You may edit ~/../a.ts", "Do not edit ~/a.ts"},
		},
		{
			name:  "tilde_dotdot_bob_does_not_override_home_bob",
			texts: []string{"Do not edit ~/bob/a.ts", "You may edit ~/../bob/a.ts"},
			want:  []string{"You may edit ~/../bob/a.ts", "Do not edit ~/bob/a.ts"},
		},
		{
			name:  "unc_does_not_collide_with_posix_root",
			texts: []string{"Do not edit //server/share/a.ts", "You may edit /server/share/a.ts"},
			want:  []string{"You may edit /server/share/a.ts", "Do not edit //server/share/a.ts"},
		},
		{
			name:  "regular_dotdot_still_overrides",
			texts: []string{"Do not edit src/a.ts", "You may edit src/../src/a.ts"},
			want:  []string{"You may edit src/../src/a.ts"},
		},
		{
			name:  "tilde_internal_dotdot_still_overrides",
			texts: []string{"Do not edit ~/foo/a.ts", "You may edit ~/foo/../foo/a.ts"},
			want:  []string{"You may edit ~/foo/../foo/a.ts"},
		},
	}
	for _, tc := range turnCases {
		t.Run(tc.name, func(t *testing.T) {
			got := ExtractUserConstraintsWithMeta(tc.texts, true).Rules
			if len(got) != len(tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
			for i := range tc.want {
				if got[i] != tc.want[i] {
					t.Fatalf("got %v, want %v", got, tc.want)
				}
			}
		})
	}
}
