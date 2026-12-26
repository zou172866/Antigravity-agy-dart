package contexttools

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agy-dart/internal/mcp"
	"agy-dart/internal/utf8cap"
)

func TestDoctorGlobalAndProjectFiltersDiagnosticsAndSameAsProject(t *testing.T) {
	h := newTestHarness(t, mcp.Compact, nil)
	if err := os.MkdirAll(filepath.Join(h.wsDir, ".agy-dart"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(h.tmpDir, ".agy-dart"), 0o755); err != nil {
		t.Fatal(err)
	}
	projJSON := `{"rules":[{"id":"p1","match":"^ptool\\b"},{"id":"pbad","match":"[unclosed"}]}`
	globJSON := `{"rules":[{"id":"g1","match":"^gtool\\b"},{"id":"g2","match":"^gtool2\\b"},{"id":"gbad","match":"^(a+)+$"}]}`
	if err := os.WriteFile(filepath.Join(h.wsDir, ".agy-dart", "filters.json"), []byte(projJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h.tmpDir, ".agy-dart", "filters.json"), []byte(globJSON), 0o644); err != nil {
		t.Fatal(err)
	}

	pc := startPipeServer(t, h, "1.0.0")
	pc.call("initialize", map[string]any{
		"protocolVersion": "2025-03-26",
		"capabilities": map[string]any{
			"extensions": map[string]any{
				mcp.MCPAppExtensionID: map[string]any{
					"mimeTypes": []string{mcp.MCPAppMIMEType},
				},
			},
		},
	})

	parsed, rawRes, rawText := pc.callTool("ctx_doctor", map[string]any{"cwd": h.wsDir}, nil)
	if utf8cap.EscapedLen(rawText) > utf8cap.MaxWireBytes {
		t.Fatalf("ctx_doctor exceeded wire cap: %d", utf8cap.EscapedLen(rawText))
	}
	if int(parsed["projectFiltersLoaded"].(float64)) != 1 || int(parsed["projectFiltersRejected"].(float64)) != 1 {
		t.Fatalf("unexpected UI summary project filters: %v", parsed)
	}
	if int(parsed["globalFiltersLoaded"].(float64)) != 2 || int(parsed["globalFiltersRejected"].(float64)) != 1 {
		t.Fatalf("unexpected UI summary global filters: %v", parsed)
	}

	sc := rawRes["structuredContent"].(map[string]any)
	pf := sc["projectFilters"].(map[string]any)
	gf := sc["globalFilters"].(map[string]any)
	if pf["exists"] != true || pf["error"] != "" {
		t.Fatalf("unexpected projectFilters: %v", pf)
	}
	if gf["exists"] != true || gf["error"] != "" || int(gf["loadedCount"].(float64)) != 2 || int(gf["rejectedCount"].(float64)) != 1 {
		t.Fatalf("unexpected globalFilters: %v", gf)
	}
	if _, hasSame := gf["sameAsProject"]; hasSame {
		t.Fatalf("expected sameAsProject omitted when paths differ, got %v", gf)
	}

	// When cwd == HOME, globalFilters.sameAsProject must be true.
	_, rawHomeRes, _ := pc.callTool("ctx_doctor", map[string]any{"cwd": h.tmpDir}, nil)
	scHome := rawHomeRes["structuredContent"].(map[string]any)
	gfHome := scHome["globalFilters"].(map[string]any)
	if gfHome["sameAsProject"] != true {
		t.Fatalf("expected sameAsProject=true when cwd == HOME, got %v", gfHome)
	}
}

func TestDoctorAlternatingFilterRejectionTrimming(t *testing.T) {
	h := newTestHarness(t, mcp.Compact, nil)
	if err := os.MkdirAll(filepath.Join(h.wsDir, ".agy-dart"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(h.tmpDir, ".agy-dart"), 0o755); err != nil {
		t.Fatal(err)
	}

	// Create 20 rejected rules with very long patterns in BOTH project and global filters
	// to force ctx_doctor JSON > 7800B and trigger alternating trimming.
	makeHeavyRules := func(prefix string, n int) string {
		var rules []string
		longPat := strings.Repeat("a", 300) + "[unclosed"
		for i := 0; i < n; i++ {
			rules = append(rules, fmt.Sprintf(`{"id":"%s-%02d","match":"%s"}`, prefix, i, longPat))
		}
		return `{"rules":[` + strings.Join(rules, ",") + `]}`
	}
	if err := os.WriteFile(filepath.Join(h.wsDir, ".agy-dart", "filters.json"), []byte(makeHeavyRules("proj", 18)), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h.tmpDir, ".agy-dart", "filters.json"), []byte(makeHeavyRules("glob", 20)), 0o644); err != nil {
		t.Fatal(err)
	}

	// Non-UI client receives full doctor JSON directly, subject to 7800B cap.
	pc := startPipeServer(t, h, "1.0.0")
	pc.call("initialize", map[string]any{
		"protocolVersion": "2025-03-26",
		"capabilities":    map[string]any{},
	})
	parsed, _, rawText := pc.callTool("ctx_doctor", map[string]any{"cwd": h.wsDir}, nil)
	if utf8cap.EscapedLen(rawText) > utf8cap.MaxWireBytes {
		t.Fatalf("ctx_doctor exceeded 8800B wire cap: %d", utf8cap.EscapedLen(rawText))
	}
	pf := parsed["projectFilters"].(map[string]any)
	gf := parsed["globalFilters"].(map[string]any)
	if gf["rejectedTruncated"] != true {
		t.Fatalf("expected globalFilters.rejectedTruncated=true, got %v", gf)
	}
	if pf["rejectedTruncated"] != true {
		t.Fatalf("expected projectFilters.rejectedTruncated=true under heavy overflow, got %v", pf)
	}
}
