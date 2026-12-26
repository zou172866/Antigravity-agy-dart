package contexttools

import (
	"fmt"
	"strings"
	"testing"

	"agy-dart/internal/mcp"
)

func TestExecutionPreviewForIntentPreservesBuriedErrors(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 600; i++ {
		if i == 120 || i == 340 || i == 510 {
			fmt.Fprintf(&b, "ERROR: critical failure in worker #%d exit=1\n", i)
		} else {
			fmt.Fprintf(&b, "INFO [2026-12-14T00:00:00Z] routine heartbeat payload line number %d status=ok padding=abcdefghijklmno\n", i)
		}
	}
	preview := executionPreviewForIntent(b.String(), "ERROR critical failure", 3600)
	if len(preview) > 3600 {
		t.Fatalf("preview exceeded cap: %d > 3600", len(preview))
	}
	for _, want := range []string{"#120", "#340", "#510"} {
		if !strings.Contains(preview, want) {
			t.Fatalf("preview missed buried error %s:\n%s", want, preview)
		}
	}
	if strings.Index(preview, "#120") > strings.Index(preview, "#340") ||
		strings.Index(preview, "#340") > strings.Index(preview, "#510") {
		t.Fatalf("preview did not preserve reading order:\n%s", preview)
	}
}

func TestIndexAndSearchExplicitSessionIDSymmetry(t *testing.T) {
	h := newTestHarness(t, mcp.Compact, nil)
	pc := startPipeServer(t, h, "1.0.0")
	pc.call("initialize", map[string]any{
		"protocolVersion": "2025-03-26",
		"capabilities":    map[string]any{},
	})

	idx, _, idxRaw := pc.callTool("ctx_index", map[string]any{
		"cwd":       h.wsDir,
		"sessionId": "standalone-sess-42",
		"label":     "symmetry-doc",
		"content":   "# Symmetry Test\n\nUnique token xylophone_quantum_42 appears here.\n",
	}, nil)
	if idx["sourceId"] == nil || idx["sourceId"] == "" {
		t.Fatalf("ctx_index failed: %s", idxRaw)
	}

	_, _, raw := pc.callTool("ctx_search", map[string]any{
		"cwd":       h.wsDir,
		"sessionId": "standalone-sess-42",
		"queries":   []string{"xylophone_quantum_42"},
	}, nil)
	if !strings.Contains(raw, "xylophone_quantum_42") {
		t.Fatalf("expected ctx_search with matching explicit sessionId to hit indexed doc, got: %s", raw)
	}
}
