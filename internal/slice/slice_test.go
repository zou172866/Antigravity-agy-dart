package slice

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"unicode/utf16"

	"golang.org/x/text/encoding/simplifiedchinese"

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

func TestReadNonUTF8EncodingsAndCorruptRejection(t *testing.T) {
	dir := t.TempDir()

	encodeUTF16 := func(s string, be bool) []byte {
		u := utf16.Encode([]rune(s))
		b := make([]byte, 2+len(u)*2)
		if be {
			b[0], b[1] = 0xFE, 0xFF
			for i, v := range u {
				binary.BigEndian.PutUint16(b[2+i*2:], v)
			}
		} else {
			b[0], b[1] = 0xFF, 0xFE
			for i, v := range u {
				binary.LittleEndian.PutUint16(b[2+i*2:], v)
			}
		}
		return b
	}

	if err := os.WriteFile(filepath.Join(dir, "bom.txt"), []byte("\xEF\xBB\xBFfirst\nsecond\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "le.txt"), encodeUTF16("alpha UTF16LE\n中文行\n", false), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "be.txt"), encodeUTF16("alpha UTF16BE\n第二行\n", true), 0o644); err != nil {
		t.Fatal(err)
	}
	gbData, err := simplifiedchinese.GB18030.NewEncoder().Bytes([]byte("你好GB18030\n第二行\n"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "gb.txt"), gbData, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "corrupt.txt"), []byte{0xFF, 0x80, 0xFE, '\n'}, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bad_utf16.txt"), []byte{0xFF, 0xFE, 'a', 0x00, 0x00, 0xD8}, 0o644); err != nil {
		t.Fatal(err)
	}

	root, err := pathutil.ConfirmRoot(dir)
	if err != nil {
		t.Fatal(err)
	}

	rBOM, err := Read(nil, Request{Root: root, Path: "bom.txt", Ranges: []Range{{1, 2}}})
	if err != nil || rBOM.Encoding != "utf-8" || rBOM.Segments[0].Lines[0] != "first" {
		t.Fatalf("unexpected UTF-8 BOM slice: resp=%+v err=%v", rBOM, err)
	}
	rLE, err := Read(nil, Request{Root: root, Path: "le.txt", Ranges: []Range{{1, 2}}})
	if err != nil || rLE.Encoding != "utf-16le" || rLE.Segments[0].Lines[1] != "中文行" {
		t.Fatalf("unexpected UTF-16LE slice: resp=%+v err=%v", rLE, err)
	}
	rBE, err := Read(nil, Request{Root: root, Path: "be.txt", Ranges: []Range{{1, 2}}})
	if err != nil || rBE.Encoding != "utf-16be" || rBE.Segments[0].Lines[1] != "第二行" {
		t.Fatalf("unexpected UTF-16BE slice: resp=%+v err=%v", rBE, err)
	}
	rGB, err := Read(nil, Request{Root: root, Path: "gb.txt", Ranges: []Range{{1, 2}}})
	if err != nil || rGB.Encoding != "gb18030" || rGB.Segments[0].Lines[0] != "你好GB18030" {
		t.Fatalf("unexpected GB18030 slice: resp=%+v err=%v", rGB, err)
	}
	if _, err := Read(nil, Request{Root: root, Path: "corrupt.txt", Ranges: []Range{{1, 1}}}); err == nil || !strings.Contains(err.Error(), "unsupported non-UTF-8 text encoding") {
		t.Fatalf("expected unsupported non-UTF-8 text encoding error, got %v", err)
	}
	if _, err := Read(nil, Request{Root: root, Path: "bad_utf16.txt", Ranges: []Range{{1, 1}}}); err == nil || !strings.Contains(err.Error(), "binary") {
		t.Fatalf("expected binary refusal for malformed UTF-16, got %v", err)
	}
}

func TestReadOutOfRangeSegmentNotInverted(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "ten.txt"), []byte(strings.Repeat("line\n", 10)), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "empty.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	root, err := pathutil.ConfirmRoot(dir)
	if err != nil {
		t.Fatal(err)
	}

	resp, err := Read(nil, Request{Root: root, Path: "ten.txt", Ranges: []Range{{15, 20}}})
	if err != nil {
		t.Fatalf("Read failed: %v", err)
	}
	if len(resp.Segments) != 1 {
		t.Fatalf("expected 1 segment, got %+v", resp.Segments)
	}
	seg := resp.Segments[0]
	if seg.Start > seg.End || len(seg.Lines) != 0 {
		t.Fatalf("expected non-inverted empty segment for Start>TotalLines, got %+v", seg)
	}

	respEmpty, err := Read(nil, Request{Root: root, Path: "empty.txt", Ranges: []Range{{1, 5}}})
	if err != nil {
		t.Fatalf("Read empty failed: %v", err)
	}
	segEmpty := respEmpty.Segments[0]
	if segEmpty.Start > segEmpty.End || len(segEmpty.Lines) != 0 {
		t.Fatalf("expected non-inverted empty segment for empty file, got %+v", segEmpty)
	}
}
