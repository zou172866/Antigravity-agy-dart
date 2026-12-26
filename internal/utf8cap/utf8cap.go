package utf8cap

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"unicode/utf8"
)

const MaxWireBytes = 8800

var invalidByteEscapedLen = detectInvalidByteEscapedLen()

func detectInvalidByteEscapedLen() int {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode("\xff"); err != nil {
		return 6
	}
	raw := strings.TrimSuffix(buf.String(), "\n")
	if len(raw) >= 2 {
		return len(raw) - 2
	}
	return 6
}

type Budget int

func runeEscapedLen(r rune, size int) int {
	if r < utf8.RuneSelf {
		switch byte(r) {
		case '\\', '"', '\b', '\f', '\n', '\r', '\t':
			return 2
		default:
			if r < 0x20 {
				return 6
			}
			return 1
		}
	}
	if r == utf8.RuneError && size == 1 {
		// Go 1.26 encoding/json escapes invalid UTF-8 bytes as 6-byte \ufffd; Go 1.27 emits raw 3-byte U+FFFD.
		return invalidByteEscapedLen
	}
	if r == '\u2028' || r == '\u2029' {
		return 6
	}
	return size
}

func EscapedLen(s string) int {
	n := 0
	for i := 0; i < len(s); {
		b := s[i]
		if b < utf8.RuneSelf {
			n += runeEscapedLen(rune(b), 1)
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		n += runeEscapedLen(r, size)
		i += size
	}
	return n
}

func WellFormed(s string) string {
	if utf8.ValidString(s) {
		return s
	}
	return strings.ToValidUTF8(s, "\uFFFD")
}

func Truncate(s string, maxBytes int) string {
	if maxBytes <= 0 || s == "" {
		return ""
	}
	s = WellFormed(s)
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

// TruncateTail returns strictly the last <= maxBytes UTF-8 bytes of s without
// splitting a leading multi-byte rune.
func TruncateTail(s string, maxBytes int) string {
	if maxBytes <= 0 || s == "" {
		return ""
	}
	s = WellFormed(s)
	if len(s) <= maxBytes {
		return s
	}
	start := len(s) - maxBytes
	for start < len(s) && !utf8.RuneStart(s[start]) {
		start++
	}
	return s[start:]
}

// CheckCommandPreview returns a display-only UTF-8 bounded preview of command.
// When command exceeds budget bytes, it keeps both head and tail separated by a
// short SHA-256 discriminator derived from key (or command when key is empty)
// so commands differing only in the middle stay distinguishable.
func CheckCommandPreview(command string, budget int, key string) string {
	if budget <= 0 || command == "" {
		return ""
	}
	s := WellFormed(command)
	if len(s) <= budget {
		return s
	}
	hashInput := key
	if hashInput == "" {
		hashInput = command
	}
	sum := sha256.Sum256([]byte(hashInput))
	gap := "…" + hex.EncodeToString(sum[:4]) + "…"
	available := budget - len(gap)
	if available <= 0 {
		return Truncate(gap, budget)
	}
	head := available / 2
	tail := available - head
	return Truncate(s, head) + gap + TruncateTail(s, tail)
}

func TruncateEscaped(s string, b Budget) string {
	limit := int(b)
	if limit <= 0 || s == "" {
		return ""
	}
	used := 0
	for i := 0; i < len(s); {
		var r rune
		var size int
		if s[i] < utf8.RuneSelf {
			r = rune(s[i])
			size = 1
		} else {
			r, size = utf8.DecodeRuneInString(s[i:])
		}
		cost := runeEscapedLen(r, size)
		if used+cost > limit {
			return s[:i]
		}
		used += cost
		i += size
	}
	return s
}

func TrimIncompleteTail(b []byte) (valid []byte, remainder []byte) {
	n := len(b)
	if n == 0 {
		return b, nil
	}
	i := n - 1
	for i >= 0 && n-i <= 4 && (b[i]&0xc0) == 0x80 {
		i--
	}
	if i < 0 || n-i > 4 {
		return b, nil
	}
	if b[i] < utf8.RuneSelf || utf8.FullRune(b[i:]) {
		return b, nil
	}
	return b[:i], b[i:]
}

func WaterFill(want []int, total int) []int {
	alloc := make([]int, len(want))
	if len(want) == 0 || total <= 0 {
		return alloc
	}

	type item struct {
		idx  int
		want int
	}
	items := make([]item, len(want))
	for i, w := range want {
		if w < 0 {
			w = 0
		}
		items[i] = item{idx: i, want: w}
	}

	for i := 1; i < len(items); i++ {
		cur := items[i]
		j := i - 1
		for j >= 0 && items[j].want > cur.want {
			items[j+1] = items[j]
			j--
		}
		items[j+1] = cur
	}

	remTotal := total
	remCount := len(items)
	splitAt := len(items)
	for k, it := range items {
		share := remTotal / remCount
		if it.want <= share {
			alloc[it.idx] = it.want
			remTotal -= it.want
			remCount--
		} else {
			splitAt = k
			break
		}
	}

	if splitAt < len(items) {
		share := remTotal / remCount
		extra := remTotal % remCount
		capped := make([]bool, len(want))
		for _, it := range items[splitAt:] {
			capped[it.idx] = true
		}
		for i := range want {
			if !capped[i] {
				continue
			}
			alloc[i] = share
			if extra > 0 {
				alloc[i]++
				extra--
			}
		}
	}

	return alloc
}
