package utf8cap

import (
	"bytes"
	"encoding/binary"
	"errors"
	"testing"
	"unicode/utf16"

	"golang.org/x/text/encoding/simplifiedchinese"
)

func encodeUTF16(s string, bigEndian bool) []byte {
	units := utf16.Encode([]rune(s))
	out := make([]byte, 2+len(units)*2)
	if bigEndian {
		out[0], out[1] = 0xFE, 0xFF
		for i, u := range units {
			binary.BigEndian.PutUint16(out[2+i*2:], u)
		}
	} else {
		out[0], out[1] = 0xFF, 0xFE
		for i, u := range units {
			binary.LittleEndian.PutUint16(out[2+i*2:], u)
		}
	}
	return out
}

func TestDecodeTextUTF8AndBOM(t *testing.T) {
	dec, err := DecodeText([]byte("\xEF\xBB\xBFhello 世界\n"))
	if err != nil {
		t.Fatalf("DecodeText UTF-8 BOM failed: %v", err)
	}
	if dec.Encoding != "utf-8" || !dec.HadBOM || dec.Text != "hello 世界\n" {
		t.Fatalf("unexpected UTF-8 BOM decode: %+v", dec)
	}

	plain := []byte("plain utf8 中文")
	dec2, err := DecodeText(plain)
	if err != nil {
		t.Fatalf("DecodeText plain UTF-8 failed: %v", err)
	}
	if dec2.Encoding != "utf-8" || dec2.HadBOM || !bytes.Equal(dec2.Data, plain) {
		t.Fatalf("unexpected plain UTF-8 decode: %+v", dec2)
	}
}

func TestDecodeTextUTF16LEAndBE(t *testing.T) {
	sample := "func Hello() {\n\t// 中文注释 🚀\n}\n"

	for _, tc := range []struct {
		name      string
		bigEndian bool
		wantEnc   string
	}{
		{"utf-16le", false, "utf-16le"},
		{"utf-16be", true, "utf-16be"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := encodeUTF16(sample, tc.bigEndian)
			dec, err := DecodeText(raw)
			if err != nil {
				t.Fatalf("DecodeText(%s) failed: %v", tc.name, err)
			}
			if dec.Encoding != tc.wantEnc || !dec.HadBOM || dec.Text != sample {
				t.Fatalf("unexpected %s decode: enc=%q bom=%v text=%q", tc.name, dec.Encoding, dec.HadBOM, dec.Text)
			}
		})
	}

	// Reject odd length, embedded NUL code points, lone surrogates, and UTF-32 LE BOM as binary.
	badCases := [][]byte{
		{0xFF, 0xFE, 'a', 0x00, 'b'},              // odd payload length
		{0xFF, 0xFE, 'a', 0x00, 0x00, 0x00},       // embedded NUL code point
		{0xFE, 0xFF, 0x00, 'a', 0x00, 0x00},       // BE embedded NUL code point
		{0xFF, 0xFE, 0x00, 0xD8, 'a', 0x00},       // lone high surrogate
		{0xFF, 0xFE, 0x00, 0xDC, 'a', 0x00},       // lone low surrogate
		{0xFF, 0xFE, 0x00, 0xD8},                  // trailing high surrogate
		{0xFF, 0xFE, 0x00, 0x00, 'a', 0x00, 0, 0}, // UTF-32 LE BOM
	}
	for i, bad := range badCases {
		if _, err := DecodeText(bad); !errors.Is(err, ErrBinaryFile) {
			t.Errorf("case %d: expected ErrBinaryFile, got %v", i, err)
		}
	}
}

func TestDecodeTextGB18030AndRejectsInvalid(t *testing.T) {
	src := "你好，世界！GB18030 测试 €\n"
	gbBytes, err := simplifiedchinese.GB18030.NewEncoder().Bytes([]byte(src))
	if err != nil {
		t.Fatalf("encode GB18030: %v", err)
	}
	dec, err := DecodeText(gbBytes)
	if err != nil {
		t.Fatalf("DecodeText GB18030 failed: %v", err)
	}
	if dec.Encoding != "gb18030" || dec.HadBOM || dec.Text != src {
		t.Fatalf("unexpected GB18030 decode: %+v", dec)
	}

	// Single-byte 0x80 is valid GB18030 ('€').
	decEuro, err := DecodeText([]byte{0x80})
	if err != nil || decEuro.Encoding != "gb18030" || decEuro.Text != "€" {
		t.Fatalf("expected 0x80 to decode as GB18030 '€', got %+v err=%v", decEuro, err)
	}

	// Corrupt non-UTF-8 / non-GB18030 bytes must return ErrUnsupportedEncoding, not mojibake.
	for i, corrupt := range [][]byte{
		{0xFF, 0x80, 0xFE},
		{0x81, 0x20, 0x81},
		{0xFF},
		{0x81},
	} {
		if _, err := DecodeText(corrupt); !errors.Is(err, ErrUnsupportedEncoding) {
			t.Errorf("corrupt case %d: expected ErrUnsupportedEncoding, got %v", i, err)
		}
	}

	// Binary data with NUL must return ErrBinaryFile.
	if _, err := DecodeText([]byte("abc\x00def")); !errors.Is(err, ErrBinaryFile) {
		t.Fatalf("expected ErrBinaryFile for NUL payload, got %v", err)
	}
}
