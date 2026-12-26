package fasttools_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"agy-dart/internal/fasttools"
	"agy-dart/internal/mcp"
	"agy-dart/internal/utf8cap"
)

func TestReadSlicesBoundedWideRangeAndGiantUnicodeLine(t *testing.T) {
	wsDir := t.TempDir()
	giant := `START_` + strings.Repeat(`中😀"\`, 30000) + `_END`
	lines := make([]string, 0, 50002)
	lines = append(lines, "FIRST")
	for i := 0; i < 49998; i++ {
		lines = append(lines, "a row")
	}
	lines = append(lines, "LAST", "SHORT", giant)
	if err := os.WriteFile(filepath.Join(wsDir, "wide.txt"), []byte(strings.Join(lines, "\r\n")), 0o644); err != nil {
		t.Fatal(err)
	}

	var rows []string
	for i := 1; i <= 600; i++ {
		rows = append(rows, fmt.Sprintf("row %d", i))
	}
	if err := os.WriteFile(filepath.Join(wsDir, "fits.txt"), []byte(strings.Join(rows, "\n")), 0o644); err != nil {
		t.Fatal(err)
	}

	pc := startTestMCP(t, mcp.Compact, fasttools.Deps{
		Cache: fasttools.NewSearchCache(),
	})

	txt, isErr, wire := pc.callTool("read_slices", map[string]any{
		"cwd":         wsDir,
		"toolSummary": "Read wide range and giant line",
		"lineRanges":  []string{"wide.txt:1-50000,50001,50002"},
		"maxChars":    8800,
	})
	if isErr {
		t.Fatalf("read_slices failed: %s", txt)
	}
	if wire > utf8cap.MaxWireBytes {
		t.Fatalf("wire size %d exceeded %d", wire, utf8cap.MaxWireBytes)
	}
	if !utf8.ValidString(txt) {
		t.Fatalf("read_slices returned invalid UTF-8")
	}
	for _, want := range []string{
		"--- L1-L50000 (of 50002) ---\n    1: FIRST",
		"50000: LAST\n\n--- L50001-L50001 (of 50002) ---\n50001: SHORT",
		"50002: START_中😀",
		"_END",
	} {
		if !strings.Contains(txt, want) {
			t.Fatalf("missing %q in:\n%s", want, txt)
		}
	}
	if got := strings.Count(txt, "[truncated]"); got != 2 {
		t.Fatalf("expected 2 [truncated] markers, got %d:\n%s", got, txt)
	}

	// Exact fit across midpoint: every row emitted once with zero truncation.
	fitTxt, isErr, _ := pc.callTool("read_slices", map[string]any{
		"cwd":         wsDir,
		"toolSummary": "Read exact fitting range",
		"lineRanges":  []string{"fits.txt:1-600"},
		"maxChars":    8800,
	})
	if isErr {
		t.Fatalf("fits read_slices failed: %s", fitTxt)
	}
	wantLines := []string{
		"## Slice: fits.txt (600 lines)",
		"--- L1-L600 (of 600) ---",
	}
	for i, r := range rows {
		wantLines = append(wantLines, fmt.Sprintf("%3d: %s", i+1, r))
	}
	if fitTxt != strings.Join(wantLines, "\n") {
		t.Fatalf("fits output mismatch (len=%d vs want=%d)", len(fitTxt), len(strings.Join(wantLines, "\n")))
	}
}
