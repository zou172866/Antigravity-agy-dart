package edit

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"agy-dart/internal/pathutil"
)

func TestAutoShiftRecoveryAndRejections(t *testing.T) {
	ws := t.TempDir()
	root, err := pathutil.ConfirmRoot(ws)
	if err != nil {
		t.Fatal(err)
	}

	// Build a 120-line file with a unique marker at line 35 and another at line 95.
	var sb strings.Builder
	for i := 1; i <= 120; i++ {
		switch i {
		case 35:
			sb.WriteString("func targetWithin50() { return 1 }\n")
		case 95:
			sb.WriteString("func targetBeyond50() { return 2 }\n")
		case 105:
			sb.WriteString("duplicateLine()\n")
		case 110:
			sb.WriteString("duplicateLine()\n")
		default:
			sb.WriteString("// filler line\n")
		}
	}
	filePath := filepath.Join(ws, "code.go")
	if err := os.WriteFile(filePath, []byte(sb.String()), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. Unique drift <= 50 lines (requested L1-L5, actual L35 => gap 30 <= 50) -> auto-shifted!
	plan, errs := Prepare(root, []Edit{{
		Path: "code.go",
		Hunks: []Hunk{{
			Target:      "func targetWithin50() { return 1 }",
			Replacement: "func targetWithin50() { return 99 }",
			StartLine:   1,
			EndLine:     5,
		}},
	}})
	if len(errs) > 0 {
		t.Fatalf("expected auto-shift within 50 lines to succeed, got %v", errs)
	}
	rec := Commit(plan, ModeAtomic)
	if len(rec.Errors) > 0 || len(rec.Applied) != 1 {
		t.Fatalf("unexpected receipt: %+v", rec)
	}
	if len(rec.Applied[0].ShiftedHunks) != 1 || !strings.Contains(rec.Applied[0].ShiftedHunks[0], "L1-5->L35") {
		t.Fatalf("expected auto-shifted L1-5->L35 annotation, got %+v", rec.Applied[0].ShiftedHunks)
	}
	md := rec.Markdown()
	if !strings.Contains(md, "auto-shifted L1-5->L35") {
		t.Fatalf("missing auto-shifted receipt line in:\n%s", md)
	}
	parsed, ok := ParseReceipt(md)
	if !ok || !reflect.DeepEqual(parsed, rec) {
		t.Fatalf("ParseReceipt round-trip mismatch:\ngot:  %+v\nwant: %+v", parsed, rec)
	}

	// 2. Drift > 50 lines (requested L1-L10, actual L95 => gap 85 > 50) -> rejected!
	if _, errs := Prepare(root, []Edit{{
		Path: "code.go",
		Hunks: []Hunk{{
			Target:      "func targetBeyond50() { return 2 }",
			Replacement: "func targetBeyond50() { return 3 }",
			StartLine:   1,
			EndLine:     10,
		}},
	}}); len(errs) == 0 || !strings.Contains(errs[0].Message, "exceeds") && !strings.Contains(errs[0].Message, "auto-shift limit") {
		t.Fatalf("expected >50-line drift to be rejected with drift note, got %v", errs)
	}

	// 3. Ambiguous global duplicate within 50 lines (L80-85 -> L105 & L110) -> rejected with non-unique reason, NOT drift > 50!
	if _, errs := Prepare(root, []Edit{{
		Path: "code.go",
		Hunks: []Hunk{{
			Target:      "duplicateLine()",
			Replacement: "fixed()",
			StartLine:   80,
			EndLine:     85,
		}},
	}}); len(errs) == 0 {
		t.Fatal("expected ambiguous global match to be rejected")
	} else if strings.Contains(errs[0].Message, "auto-shift limit") || !strings.Contains(errs[0].Message, "not unique") {
		t.Fatalf("expected non-unique rejection reason without auto-shift limit noise, got: %s", errs[0].Message)
	}

	// 4. replaceAll: true missing its range -> strictly rejected with replaceAll reason, NOT drift > 50!
	if _, errs := Prepare(root, []Edit{{
		Path: "code.go",
		Hunks: []Hunk{{
			Target:      "func targetBeyond50() { return 2 }",
			Replacement: "x",
			StartLine:   80,
			EndLine:     85,
			ReplaceAll:  true,
		}},
	}}); len(errs) == 0 {
		t.Fatal("expected replaceAll outside range to stay rejected")
	} else if strings.Contains(errs[0].Message, "auto-shift limit") || !strings.Contains(errs[0].Message, "replaceAll") {
		t.Fatalf("expected replaceAll rejection reason without auto-shift limit noise, got: %s", errs[0].Message)
	}
}

func TestWhitespaceAndTabMismatchDiagnosticsAndDiff(t *testing.T) {
	ws := t.TempDir()
	root, err := pathutil.ConfirmRoot(ws)
	if err != nil {
		t.Fatal(err)
	}
	content := "package p\n\nfunc f() {\n\tif true {\n\t\treturn\n\t}\n}\n"
	if err := os.WriteFile(filepath.Join(ws, "tabs.go"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	// Spaces instead of tabs -> diagnostic shows → tab markers + legend.
	_, errs := Prepare(root, []Edit{{
		Path: "tabs.go",
		Hunks: []Hunk{{
			Target:      "    if true {\n        return\n    }",
			Replacement: "x",
		}},
	}})
	if len(errs) == 0 {
		t.Fatal("expected tab vs space mismatch error")
	}
	msg := errs[0].Message
	if !strings.Contains(msg, "tab (\\t) indentation") || !strings.Contains(msg, "→if true") || !strings.Contains(msg, "→ = \\t tab") {
		t.Fatalf("expected tab/indent hint with → legend, got:\n%s", msg)
	}

	// BuildUnifiedDiff on valid edit & newly created file.
	plan, errs := Prepare(root, []Edit{
		{
			Path: "tabs.go",
			Hunks: []Hunk{{
				Target:      "\tif true {\n\t\treturn\n\t}",
				Replacement: "\tif false {\n\t\treturn\n\t}",
			}},
		},
		{
			Path:   "new.txt",
			Create: strPtr("alpha\nbeta\n"),
		},
	})
	if len(errs) > 0 {
		t.Fatalf("unexpected Prepare errors: %v", errs)
	}
	diff0 := BuildUnifiedDiff(plan.Files[0])
	if !strings.Contains(diff0, "--- a/tabs.go") || !strings.Contains(diff0, "-\tif true {") || !strings.Contains(diff0, "+\tif false {") {
		t.Fatalf("unexpected BuildUnifiedDiff for modified file:\n%s", diff0)
	}
	diff1 := BuildUnifiedDiff(plan.Files[1])
	if !strings.Contains(diff1, "--- /dev/null") || !strings.Contains(diff1, "+++ b/new.txt") || !strings.Contains(diff1, "+alpha") {
		t.Fatalf("unexpected BuildUnifiedDiff for new file:\n%s", diff1)
	}
}
