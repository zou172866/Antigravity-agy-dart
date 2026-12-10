package slice

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"agy-dart/internal/index"
	"agy-dart/internal/pathutil"
)

func TestParseLineRangeSpec(t *testing.T) {
	p, ranges, err := ParseLineRangeSpec("src/app.go:1-5,9-12,20")
	if err != nil {
		t.Fatalf("ParseLineRangeSpec failed: %v", err)
	}
	if p != "src/app.go" || len(ranges) != 3 {
		t.Fatalf("unexpected parse result: %q %+v", p, ranges)
	}
	if ranges[0] != (Range{1, 5}) || ranges[1] != (Range{9, 12}) || ranges[2] != (Range{20, 20}) {
		t.Fatalf("unexpected ranges: %+v", ranges)
	}

	wp, wr, err := ParseLineRangeSpec(`C:\repo\main.go:2-4`)
	if err != nil || wp != `C:\repo\main.go` || len(wr) != 1 || wr[0] != (Range{2, 4}) {
		t.Fatalf("Windows path spec failed: path=%q ranges=%+v err=%v", wp, wr, err)
	}

	for _, bad := range []string{"", "src/app.go", `C:\repo\main.go`, "a.go:5-2", "a.go:0-3", "a.go:abc"} {
		if _, _, err := ParseLineRangeSpec(bad); err == nil {
			t.Fatalf("expected error for %q", bad)
		}
	}
}

func TestReadBoundarySensitiveBinaryAndSize(t *testing.T) {
	dir := t.TempDir()
	outside := t.TempDir()

	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("line1\r\nline2\r\nline3\r\nline4\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("SECRET=1234567890\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bin.dat"), []byte("ab\x00cd"), 0o644); err != nil {
		t.Fatal(err)
	}
	big := make([]byte, maxFileBytes+1)
	for i := range big {
		big[i] = 'a'
	}
	if err := os.WriteFile(filepath.Join(dir, "big.txt"), big, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("outside\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	root, err := pathutil.ConfirmRoot(dir)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := Read(nil, Request{Path: "notes.txt", Ranges: []Range{{1, 2}}}); err == nil {
		t.Fatal("expected unconfirmed root to fail")
	}

	if _, err := Read(nil, Request{Root: root, Path: "../outside.txt", Ranges: []Range{{1, 1}}}); err == nil {
		t.Fatal("expected traversal outside root to fail")
	}

	linkPath := filepath.Join(dir, "escape.txt")
	if symErr := os.Symlink(filepath.Join(outside, "secret.txt"), linkPath); symErr == nil {
		if _, err := Read(nil, Request{Root: root, Path: "escape.txt", Ranges: []Range{{1, 1}}}); err == nil {
			t.Fatal("expected symlink escape to fail")
		}
	} else if runtime.GOOS != "windows" {
		t.Fatalf("symlink failed unexpectedly: %v", symErr)
	}

	if _, err := Read(nil, Request{Root: root, Path: ".env", Ranges: []Range{{1, 1}}, DenySensitive: true}); err == nil {
		t.Fatal("expected sensitive .env to be denied")
	}

	if _, err := Read(nil, Request{Root: root, Path: "bin.dat", Ranges: []Range{{1, 1}}}); err == nil || !strings.Contains(err.Error(), "binary") {
		t.Fatalf("expected binary file error, got %v", err)
	}

	if _, err := Read(nil, Request{Root: root, Path: "big.txt", Ranges: []Range{{1, 1}}}); err == nil || !strings.Contains(err.Error(), "2 MiB") {
		t.Fatalf("expected 2 MiB limit error, got %v", err)
	}

	resp, err := Read(nil, Request{Root: root, Path: "notes.txt", Ranges: []Range{{2, 3}, {4, 10}}})
	if err != nil {
		t.Fatalf("Read failed: %v", err)
	}
	if resp.TotalLines != 4 || resp.FromIndex || len(resp.Segments) != 2 {
		t.Fatalf("unexpected response: %+v", resp)
	}
	if strings.Join(resp.Segments[0].Lines, ",") != "line2,line3" {
		t.Fatalf("unexpected seg 0: %+v", resp.Segments[0])
	}
	if strings.Join(resp.Segments[1].Lines, ",") != "line4" {
		t.Fatalf("unexpected seg 1: %+v", resp.Segments[1])
	}

	ws, err := index.BuildWorkspace(root.Real(), 32<<20)
	if err != nil {
		t.Fatal(err)
	}
	respIdx, err := Read(ws, Request{Root: root, Path: "notes.txt", Ranges: []Range{{1, 2}}})
	if err != nil {
		t.Fatalf("indexed Read failed: %v", err)
	}
	if !respIdx.FromIndex || strings.Join(respIdx.Segments[0].Lines, ",") != "line1,line2" {
		t.Fatalf("unexpected indexed response: %+v", respIdx)
	}
}
