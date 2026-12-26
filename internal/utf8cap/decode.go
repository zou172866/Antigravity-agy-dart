package utf8cap

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/unicode"
)

const binaryProbeBytes = 8192

var (
	// ErrBinaryFile is returned when raw bytes represent binary data or malformed UTF-16.
	ErrBinaryFile = errors.New("binary file refused")
	// ErrUnsupportedEncoding is returned when non-UTF-8 text cannot be strictly decoded.
	ErrUnsupportedEncoding = errors.New("unsupported non-UTF-8 text encoding")
)

// DecodedText holds read-only UTF-8 text decoded from raw file bytes.
type DecodedText struct {
	Text     string
	Data     []byte
	Encoding string
	HadBOM   bool
}

// IsLikelyBinary reports whether head contains NUL bytes or >30% non-whitespace control bytes.
func IsLikelyBinary(head []byte) bool {
	n := len(head)
	if n == 0 {
		return false
	}
	if n > binaryProbeBytes {
		n = binaryProbeBytes
	}
	probe := head[:n]
	if bytes.IndexByte(probe, 0) >= 0 {
		return true
	}
	ctrl := 0
	for _, b := range probe {
		if b < 0x20 && b != '\t' && b != '\n' && b != '\r' && b != '\f' {
			ctrl++
		}
	}
	return ctrl*10 > n*3
}

// FormatReadOnlyEncodingTag returns "[encoding: <enc>, read-only]" for non-UTF-8 encodings.
func FormatReadOnlyEncodingTag(encoding string) string {
	if encoding == "" || encoding == "utf-8" {
		return ""
	}
	return fmt.Sprintf("[encoding: %s, read-only]", encoding)
}

// DecodeText strictly decodes raw bytes for read-only consumption, supporting UTF-8 (with optional BOM),
// BOM-marked UTF-16 LE/BE, and strict GB18030 fallback. Binary and corrupt bytes are rejected.
func DecodeText(raw []byte) (DecodedText, error) {
	if len(raw) == 0 {
		return DecodedText{Encoding: "utf-8"}, nil
	}

	if enc, ok := detectUTF16BOM(raw); ok {
		out, err := decodeUTF16BOM(raw[2:], enc)
		if err != nil {
			return DecodedText{}, err
		}
		return DecodedText{
			Text:     string(out),
			Data:     out,
			Encoding: enc,
			HadBOM:   true,
		}, nil
	}

	if IsLikelyBinary(raw) {
		return DecodedText{}, ErrBinaryFile
	}

	hadBOM := bytes.HasPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
	payload := raw
	if hadBOM {
		payload = raw[3:]
	}
	if utf8.Valid(payload) {
		return DecodedText{
			Text:     string(payload),
			Data:     payload,
			Encoding: "utf-8",
			HadBOM:   hadBOM,
		}, nil
	}

	// Attempt strict GB18030 decoding on non-UTF-8 text without BOM-stripped corruption.
	decoded, err := simplifiedchinese.GB18030.NewDecoder().Bytes(raw)
	if err != nil || !utf8.Valid(decoded) || bytes.Contains(decoded, []byte("\uFFFD")) {
		return DecodedText{}, ErrUnsupportedEncoding
	}
	if bytes.IndexByte(decoded, 0) >= 0 || IsLikelyBinary(decoded) {
		return DecodedText{}, ErrBinaryFile
	}
	return DecodedText{
		Text:     string(decoded),
		Data:     decoded,
		Encoding: "gb18030",
	}, nil
}

func detectUTF16BOM(raw []byte) (string, bool) {
	if len(raw) < 2 {
		return "", false
	}
	if raw[0] == 0xFF && raw[1] == 0xFE {
		// Distinguish UTF-32 LE BOM (FF FE 00 00) from UTF-16 LE.
		if len(raw) >= 4 && raw[2] == 0x00 && raw[3] == 0x00 {
			return "", false
		}
		return "utf-16le", true
	}
	if raw[0] == 0xFE && raw[1] == 0xFF {
		return "utf-16be", true
	}
	return "", false
}

func decodeUTF16BOM(payload []byte, enc string) ([]byte, error) {
	if len(payload)%2 != 0 {
		return nil, ErrBinaryFile
	}
	bigEndian := enc == "utf-16be"
	for i := 0; i < len(payload); i += 2 {
		var u uint16
		if bigEndian {
			u = binary.BigEndian.Uint16(payload[i : i+2])
		} else {
			u = binary.LittleEndian.Uint16(payload[i : i+2])
		}
		if u == 0 {
			return nil, ErrBinaryFile
		}
		if u >= 0xD800 && u <= 0xDBFF {
			if i+2 >= len(payload) {
				return nil, ErrBinaryFile
			}
			var low uint16
			if bigEndian {
				low = binary.BigEndian.Uint16(payload[i+2 : i+4])
			} else {
				low = binary.LittleEndian.Uint16(payload[i+2 : i+4])
			}
			if low < 0xDC00 || low > 0xDFFF {
				return nil, ErrBinaryFile
			}
			i += 2
		} else if u >= 0xDC00 && u <= 0xDFFF {
			return nil, ErrBinaryFile
		}
	}

	endianness := unicode.LittleEndian
	if bigEndian {
		endianness = unicode.BigEndian
	}
	out, err := unicode.UTF16(endianness, unicode.IgnoreBOM).NewDecoder().Bytes(payload)
	if err != nil || !utf8.Valid(out) || bytes.Contains(out, []byte("\uFFFD")) || IsLikelyBinary(out) {
		return nil, ErrBinaryFile
	}
	return out, nil
}
