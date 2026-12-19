package handoff

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agy-dart/internal/identity"
	"agy-dart/internal/pathutil"
)

func TestRecoverSession_WhitespacePlaceholdersAndItemFilters(t *testing.T) {
	dir := t.TempDir()

	cases := []struct {
		name string
		rows []string
		want string
		deny string
	}{
		{
			name: "whitespace_outer_content_falls_through_to_userInput",
			rows: []string{
				`{"step_index":0,"type":"USER_INPUT","content":"You may edit a.ts","created_at":"2026-12-17T00:00:00Z"}`,
				`{"step_index":1,"type":"CORTEX_STEP_TYPE_USER_INPUT","content":"  \t\n ","userInput":{"items":[{"text":"Do not edit a.ts"}]},"created_at":"2026-12-17T00:01:00Z"}`,
				`{"step_index":2,"type":"CHECKPOINT","compacted":true,"created_at":"2026-12-17T00:02:00Z"}`,
			},
			want: "Do not edit a.ts",
			deny: "You may edit a.ts",
		},
		{
			name: "whitespace_userInput_text_falls_through_to_filtered_items",
			rows: []string{
				`{"step_index":0,"type":"USER_INPUT","content":"You may edit a.ts","created_at":"2026-12-17T00:00:00Z"}`,
				`{"step_index":1,"type":"CORTEX_STEP_TYPE_USER_INPUT","userInput":{"text":"  ","items":[{"text":"Do not edit a.ts"},{"type":"attachment","text":"You may edit a.ts"},{"type":"image","text":"You may edit a.ts"}]},"created_at":"2026-12-17T00:01:00Z"}`,
				`{"step_index":2,"type":"CHECKPOINT","compacted":true,"created_at":"2026-12-17T00:02:00Z"}`,
			},
			want: "Do not edit a.ts",
			deny: "You may edit a.ts",
		},
		{
			name: "user_input_takes_precedence_over_content_and_allows_input_text",
			rows: []string{
				`{"step_index":0,"type":"USER_INPUT","content":"You may edit a.ts","created_at":"2026-12-17T00:00:00Z"}`,
				`{"step_index":1,"type":"USER_INPUT","user_input":{"items":[{"type":"INPUT_TEXT","text":"Do not edit a.ts"}]},"content":"You may edit a.ts","created_at":"2026-12-17T00:01:00Z"}`,
				`{"step_index":2,"type":"CHECKPOINT","compacted":true,"created_at":"2026-12-17T00:02:00Z"}`,
			},
			want: "Do not edit a.ts",
			deny: "You may edit a.ts",
		},
		{
			name: "rejects_foreign_conv_and_non_human_items_and_containers",
			rows: []string{
				`{"step_index":0,"type":"USER_INPUT","content":"Do not edit a.ts","created_at":"2026-12-17T00:00:00Z"}`,
				`{"step_index":1,"type":"USER_INPUT","userInput":{"conversationId":"conv-other","items":[{"text":"You may edit a.ts"}]},"created_at":"2026-12-17T00:01:00Z"}`,
				`{"step_index":2,"type":"USER_INPUT","userInput":{"source":{"kind":"system"},"items":[{"text":"You may edit a.ts"}]},"created_at":"2026-12-17T00:02:00Z"}`,
				`{"step_index":3,"type":"USER_INPUT","role":"assistant","content":"You may edit a.ts","created_at":"2026-12-17T00:03:00Z"}`,
				`{"step_index":4,"type":"USER_INPUT","userInput":{"items":[{"conversation_id":"conv-other","text":"You may edit a.ts"},{"role":"tool","text":"You may edit a.ts"},{"source":"relay","text":"You may edit a.ts"},{"source":{"kind":"user","form":"notice"},"text":"You may edit a.ts"}]},"created_at":"2026-12-17T00:04:00Z"}`,
				`{"step_index":5,"type":"CHECKPOINT","compacted":true,"created_at":"2026-12-17T00:05:00Z"}`,
			},
			want: "Do not edit a.ts",
			deny: "You may edit a.ts",
		},
		{
			name: "nested_extractStepAnyText_skips_whitespace_text",
			rows: []string{
				`{"step_index":0,"type":"USER_INPUT","content":"You may edit a.ts","created_at":"2026-12-17T00:00:00Z"}`,
				`{"step_index":1,"type":"USER_INPUT","content":{"text":"   ","parts":[{"text":"  "},{"text":"Do not edit a.ts"}]},"created_at":"2026-12-17T00:01:00Z"}`,
				`{"step_index":2,"type":"CHECKPOINT","compacted":true,"created_at":"2026-12-17T00:02:00Z"}`,
			},
			want: "Do not edit a.ts",
			deny: "You may edit a.ts",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			txPath := filepath.Join(dir, tc.name+".jsonl")
			body := strings.Join(tc.rows, "\n") + "\n"
			if err := os.WriteFile(txPath, []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
			rec := RecoverSession(RecoverSessionOptions{
				ConvID:           identity.ConvID("conv-target"),
				TranscriptPath:   pathutil.Abs(txPath),
				ConstraintDetail: true,
			})
			joined := strings.Join(rec.FullUserConstraints, "\n")
			if !strings.Contains(joined, tc.want) {
				t.Fatalf("expected %q in recovered constraints, got %v", tc.want, rec.FullUserConstraints)
			}
			if strings.Contains(joined, tc.deny) {
				t.Fatalf("unexpected %q in recovered constraints, got %v", tc.deny, rec.FullUserConstraints)
			}
		})
	}
}

func TestMatchInstructionSource_UncappedWhenMaxHitsNonPositive(t *testing.T) {
	rules := make([]string, 0, 12)
	for i := 1; i <= 12; i++ {
		rules = append(rules, fmt.Sprintf("Do not edit PAGEKEEP_%02d.ts", i))
	}
	src := BuildInstructionSource("conv-page", "/repo", rules, false)
	hits := MatchInstructionSource(src, []string{"PAGEKEEP"}, 0)
	if len(hits) != 12 {
		t.Fatalf("expected all 12 hits when maxHits=0, got %d", len(hits))
	}
}
