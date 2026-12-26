package transcript

import "testing"

func TestMergeUserInputTextSubsequenceAndDedup(t *testing.T) {
	cases := []struct {
		name  string
		top   string
		items string
		want  string
	}{
		{
			name:  "case_2a_items_subsequence_of_top_keeps_ban_last",
			top:   "You may edit a.ts\nDo not edit a.ts",
			items: "You may edit a.ts",
			want:  "You may edit a.ts\nDo not edit a.ts",
		},
		{
			name:  "case_2b_distinct_extension_preserves_both",
			top:   "Do not edit a.ts",
			items: "Do not edit a.tsx",
			want:  "Do not edit a.ts\nDo not edit a.tsx",
		},
		{
			name:  "top_subsequence_of_items",
			top:   "Continue with diagnostics",
			items: "Continue with diagnostics\nDo not edit a.ts",
			want:  "Continue with diagnostics\nDo not edit a.ts",
		},
		{
			name:  "partial_overlap_deduplicates_exact_lines",
			top:   "You may edit a.ts\nDo not edit a.ts",
			items: "You may edit a.ts\nDo not edit b.ts",
			want:  "You may edit a.ts\nDo not edit a.ts\nDo not edit b.ts",
		},
		{
			name:  "exact_equality_returns_top",
			top:   "Line one\nLine two",
			items: "  Line one  \nLine two\n",
			want:  "Line one\nLine two",
		},
		{
			name:  "negative_control_empty_items",
			top:   "You may edit a.ts\nDo not edit a.ts",
			items: "",
			want:  "You may edit a.ts\nDo not edit a.ts",
		},
		{
			name:  "negative_control_empty_top",
			top:   "",
			items: "Do not edit a.ts",
			want:  "Do not edit a.ts",
		},
		{
			name:  "negative_control_bak_suffix_keeps_both",
			top:   "Do not edit a.ts",
			items: "Do not edit a.ts.bak",
			want:  "Do not edit a.ts\nDo not edit a.ts.bak",
		},
		{
			name:  "crlf_line_endings_normalized",
			top:   "You may edit a.ts\r\nDo not edit a.ts\r\n",
			items: "You may edit a.ts\r\n",
			want:  "You may edit a.ts\r\nDo not edit a.ts\r\n",
		},
		{
			name:  "top_ban_hoists_overlapping_item_grant",
			top:   "Do not edit a.ts",
			items: "You may edit a.ts\nAlso check c.ts",
			want:  "You may edit a.ts\nDo not edit a.ts\nAlso check c.ts",
		},
		{
			name:  "items_superset_hoists_trailing_grant",
			top:   "Do not edit a.ts",
			items: "Do not edit a.ts\nYou may edit a.ts",
			want:  "You may edit a.ts\nDo not edit a.ts",
		},
		{
			name:  "contraction_youre_allowed_hoisted",
			top:   "Do not edit a.ts",
			items: "You're allowed to edit a.ts",
			want:  "You're allowed to edit a.ts\nDo not edit a.ts",
		},
		{
			name:  "you_are_allowed_hoisted",
			top:   "Do not edit a.ts",
			items: "You are allowed to edit a.ts",
			want:  "You are allowed to edit a.ts\nDo not edit a.ts",
		},
		{
			name:  "hedged_actually_grant_hoisted",
			top:   "Do not edit a.ts",
			items: "Actually, you may edit a.ts",
			want:  "Actually, you may edit a.ts\nDo not edit a.ts",
		},
		{
			name:  "zh_you_can_edit_hoisted",
			top:   "禁止修改 a.ts",
			items: "你可以编辑 a.ts",
			want:  "你可以编辑 a.ts\n禁止修改 a.ts",
		},
		{
			name:  "zh_please_modify_hoisted",
			top:   "禁止修改 a.ts",
			items: "请修改 a.ts",
			want:  "请修改 a.ts\n禁止修改 a.ts",
		},
		{
			name:  "zh_allow_modify_hoisted",
			top:   "禁止修改 a.ts",
			items: "允许修改 a.ts",
			want:  "允许修改 a.ts\n禁止修改 a.ts",
		},
		{
			name:  "items_superset_youre_allowed_hoisted",
			top:   "Do not edit a.ts",
			items: "Do not edit a.ts\nYou're allowed to edit a.ts",
			want:  "You're allowed to edit a.ts\nDo not edit a.ts",
		},
		{
			name:  "items_superset_zh_hoisted",
			top:   "禁止修改 a.ts",
			items: "禁止修改 a.ts\n你可以编辑 a.ts",
			want:  "你可以编辑 a.ts\n禁止修改 a.ts",
		},
		{
			name:  "line_preceding_top_duplicate_stays_before_top",
			top:   "Do not edit a.ts",
			items: "Earlier note\nDo not edit a.ts\nLater note",
			want:  "Earlier note\nDo not edit a.ts\nLater note",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := MergeUserInputText(tc.top, tc.items)
			if got != tc.want {
				t.Fatalf("MergeUserInputText(%q, %q) = %q, want %q", tc.top, tc.items, got, tc.want)
			}
		})
	}
	if k := ClassifyInstructionKind("You are not allowed to edit a.ts"); k != InstructionRestriction {
		t.Fatalf("expected InstructionRestriction for 'not allowed', got %q", k)
	}
	if k := ClassifyInstructionKind("请不要修改 a.ts"); k != InstructionRestriction {
		t.Fatalf("expected InstructionRestriction for Chinese negation, got %q", k)
	}
}
