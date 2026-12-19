package handoff

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agy-dart/internal/identity"
	"agy-dart/internal/pathutil"
)

func TestReview5UserInputTextAndSplitItems(t *testing.T) {
	cases := []struct {
		name string
		row  string
	}{
		{
			name: "text_plus_items_correction",
			row:  `{"step_index":1,"type":"CORTEX_STEP_TYPE_USER_INPUT","userInput":{"text":"Continue with diagnostics","items":[{"type":"text","text":"Continue with diagnostics"},{"type":"text","text":"Do not edit a.ts"}]}}`,
		},
		{
			name: "text_distinct_from_items",
			row:  `{"step_index":1,"type":"CORTEX_STEP_TYPE_USER_INPUT","userInput":{"text":"Continue with diagnostics","items":[{"type":"text","text":"Do not edit a.ts"}]}}`,
		},
		{
			name: "split_items_trailing_space",
			row:  `{"step_index":1,"type":"CORTEX_STEP_TYPE_USER_INPUT","userInput":{"items":[{"type":"text","text":"Do not "},{"type":"text","text":"edit a.ts"}]}}`,
		},
		{
			name: "split_items_leading_space",
			row:  `{"step_index":1,"type":"CORTEX_STEP_TYPE_USER_INPUT","userInput":{"items":[{"type":"text","text":"Do not"},{"type":"text","text":" edit a.ts"}]}}`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			convID := identity.ConvID("conv-r5-f5-" + tc.name)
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
			if strings.Contains(joined, "You may edit a.ts") {
				t.Fatalf("old grant survived: %v", rec.FullUserConstraints)
			}
			if !strings.Contains(joined, "Do not edit a.ts") {
				t.Fatalf("missing correction: %v", rec.FullUserConstraints)
			}
			for _, r := range rec.FullUserConstraints {
				if strings.TrimSpace(r) == "Do not" {
					t.Fatalf("detached fragment survived: %v", rec.FullUserConstraints)
				}
			}
		})
	}

	nonText := extractUserInputText(map[string]any{
		"text": "Continue with diagnostics",
		"items": []any{
			map[string]any{"type": "attachment", "text": "Do not edit b.ts"},
			map[string]any{"type": "text", "source": "tool", "text": "Do not edit c.ts"},
			map[string]any{"type": "text", "conversationId": "other", "text": "Do not edit d.ts"},
		},
	}, "conv-a")
	if strings.Contains(nonText, "b.ts") || strings.Contains(nonText, "c.ts") || strings.Contains(nonText, "d.ts") {
		t.Fatalf("filtered item leaked: %q", nonText)
	}
}

func TestBuildInstructionSourceNoHTMLEscape(t *testing.T) {
	a := BuildInstructionSource("conv-1", "wskey", []string{"Prefer a < b && c > d"}, false)
	b := BuildInstructionSource("conv-1", "wskey", []string{"Prefer a \\u003c b \\u0026\\u0026 c \\u003e d"}, false)
	if a.SourceID == b.SourceID {
		t.Fatalf("expected unescaped JSON hashing, got colliding ID %q", a.SourceID)
	}
}

func TestReview5TabSplitSupersedesOldGrant(t *testing.T) {
	tx := filepath.Join(t.TempDir(), "tab-split.jsonl")
	body := strings.Join([]string{
		`{"step_index":0,"type":"USER_INPUT","content":"You may edit z.ts","created_at":"2026-12-17T00:00:00Z"}`,
		`{"step_index":1,"type":"CORTEX_STEP_TYPE_USER_INPUT","userInput":{"items":[{"type":"text","text":"Do not\t"},{"type":"text","text":"edit z.ts"}]},"metadata":{"createdAt":"2026-12-17T00:01:00Z"}}`,
		`{"step_index":2,"type":"CHECKPOINT","compacted":true,"created_at":"2026-12-17T00:02:00Z"}`,
	}, "\n") + "\n"
	if err := os.WriteFile(tx, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	rec := RecoverSession(RecoverSessionOptions{
		ConvID:           identity.ConvID("conv-tab-split"),
		TranscriptPath:   pathutil.Abs(tx),
		ConstraintDetail: true,
	})
	joined := strings.Join(rec.FullUserConstraints, "\n")
	if strings.Contains(joined, "You may edit z.ts") {
		t.Fatalf("old grant survived tab-split ban: %v", rec.FullUserConstraints)
	}
	if !strings.Contains(joined, "edit z.ts") {
		t.Fatalf("tab-split ban missing: %v", rec.FullUserConstraints)
	}
}
