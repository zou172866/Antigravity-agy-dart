package contexttools

import (
	"encoding/json"
	"strings"
	"testing"

	"agy-dart/internal/store"
	"agy-dart/internal/utf8cap"
)

func TestChunkWindowTightBudgetDoesNotClampUpTo512(t *testing.T) {
	rep := buildChunkWindowReply(&store.ChunkWindowResult{
		SourceID:   "src-tight",
		Label:      "tight-label",
		Kind:       "text",
		ChunkCount: 1,
		Chunks: []store.Chunk{
			{Ord: 0, Title: "T", Body: "hello world body content"},
		},
	}, 0, nil)
	pay := rep.Fit(utf8cap.Budget(200))
	if !pay.IsError && utf8cap.EscapedLen(pay.Text) > 200 {
		t.Fatalf("expected tight budget (200 B) not clamped up to 512, got len=%d: %s", len(pay.Text), pay.Text)
	}
}

func TestContextToolsAnnotationsAndCompactSchemaDerived(t *testing.T) {
	for _, tl := range Tools(Deps{}) {
		if strings.Contains(string(tl.Schema.Compact), `"description"`) ||
			strings.Contains(string(tl.Schema.Compact), `"minimum"`) ||
			strings.Contains(string(tl.Schema.Compact), `"maximum"`) {
			t.Fatalf("tool %s compact schema leaked stripped metadata: %s", tl.Name, tl.Schema.Compact)
		}
		if tl.Name == "ctx_search" {
			var ann struct {
				ReadOnlyHint  bool `json:"readOnlyHint"`
				OpenWorldHint bool `json:"openWorldHint"`
			}
			if err := json.Unmarshal(tl.Schema.Annotations, &ann); err != nil {
				t.Fatalf("unmarshal ctx_search annotations: %v", err)
			}
			if ann.ReadOnlyHint || !ann.OpenWorldHint {
				t.Fatalf("expected ctx_search readOnlyHint=false openWorldHint=true, got %+v", ann)
			}
		}
	}
}
