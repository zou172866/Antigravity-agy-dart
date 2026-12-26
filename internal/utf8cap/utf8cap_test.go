package utf8cap

import (
	"bytes"
	"encoding/json"
	"math/rand"
	"strings"
	"testing"
	"unicode/utf8"
)

func actualJSONEscapedLen(s string) int {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(s); err != nil {
		panic(err)
	}
	b := bytes.TrimSuffix(buf.Bytes(), []byte("\n"))
	return len(b) - 2
}

func TestEscapedLenMatchesEncodingJSON(t *testing.T) {
	cases := []string{
		"",
		"hello",
		`quote"and\slash`,
		"ctrl:\x00\x01\x08\x09\x0a\x0c\x0d\x1f\x7f",
		"html:<>&",
		"cjk:中文測試日本語",
		"emoji:😀🚀👨‍👩‍👧‍👦",
		"separators:\u2028\u2029",
		"valid_fffd:\uFFFD",
		"invalid:\xff\xfe\x80",
		"surrogate_bytes:\xed\xa0\x80\xed\xb0\x80",
	}
	for _, tc := range cases {
		got := EscapedLen(tc)
		want := actualJSONEscapedLen(tc)
		if got != want {
			t.Errorf("EscapedLen(%q) = %d, want %d", tc, got, want)
		}
	}

	for b := 0; b < 0x80; b++ {
		s := string([]byte{byte(b)})
		if got, want := EscapedLen(s), actualJSONEscapedLen(s); got != want {
			t.Errorf("EscapedLen(0x%02x) = %d, want %d", b, got, want)
		}
	}
}

func TestTruncate(t *testing.T) {
	if got := Truncate("hello", 0); got != "" {
		t.Fatalf("Truncate(hello, 0) = %q", got)
	}
	if got := Truncate("hello", -5); got != "" {
		t.Fatalf("Truncate(hello, -5) = %q", got)
	}
	if got := Truncate("a😀b", 4); got != "a" {
		t.Fatalf("Truncate(a😀b, 4) = %q, want %q", got, "a")
	}
	if got := Truncate("a😀b", 5); got != "a😀" {
		t.Fatalf("Truncate(a😀b, 5) = %q, want %q", got, "a😀")
	}
	if got := Truncate("中文", 5); got != "中" {
		t.Fatalf("Truncate(中文, 5) = %q, want %q", got, "中")
	}
	if got := Truncate("a\xffb", 10); !utf8.ValidString(got) || got != "a\uFFFDb" {
		t.Fatalf("Truncate invalid = %q", got)
	}
}

func TestTruncateTail(t *testing.T) {
	if got := TruncateTail("hello", 0); got != "" {
		t.Fatalf("TruncateTail(hello, 0) = %q", got)
	}
	if got := TruncateTail("hello", -3); got != "" {
		t.Fatalf("TruncateTail(hello, -3) = %q", got)
	}
	if got := TruncateTail("hello", 10); got != "hello" {
		t.Fatalf("TruncateTail(hello, 10) = %q", got)
	}
	if got := TruncateTail("a😀b", 4); got != "b" {
		t.Fatalf("TruncateTail(a😀b, 4) = %q, want %q", got, "b")
	}
	if got := TruncateTail("a😀b", 5); got != "😀b" {
		t.Fatalf("TruncateTail(a😀b, 5) = %q, want %q", got, "😀b")
	}
	if got := TruncateTail("中文", 5); got != "文" {
		t.Fatalf("TruncateTail(中文, 5) = %q, want %q", got, "文")
	}
	if got := TruncateTail("a\xffb", 10); !utf8.ValidString(got) || got != "a\uFFFDb" {
		t.Fatalf("TruncateTail invalid = %q", got)
	}
}

func TestCheckCommandPreview(t *testing.T) {
	if got := CheckCommandPreview("go test ./...", 64, "k"); got != "go test ./..." {
		t.Fatalf("short command mutated: %q", got)
	}
	if got := CheckCommandPreview("", 64, "k"); got != "" {
		t.Fatalf("empty command = %q", got)
	}
	if got := CheckCommandPreview("go test ./...", 0, "k"); got != "" {
		t.Fatalf("zero budget = %q", got)
	}

	prefix := "npx vitest run tests/feature/" + strings.Repeat("segment/", 10)
	suffix := "/suite.test.ts --reporter=verbose"
	cmdA := prefix + "alpha_case" + suffix
	cmdB := prefix + "beta__case" + suffix

	prevA := CheckCommandPreview(cmdA, 80, "")
	prevB := CheckCommandPreview(cmdB, 80, "")
	if len(prevA) > 80 || len(prevB) > 80 {
		t.Fatalf("preview exceeded 80B budget: lenA=%d lenB=%d", len(prevA), len(prevB))
	}
	if !utf8.ValidString(prevA) || !utf8.ValidString(prevB) {
		t.Fatalf("invalid UTF-8 preview: %q / %q", prevA, prevB)
	}
	if prevA == prevB {
		t.Fatalf("same prefix/suffix commands collapsed: %q", prevA)
	}
	if !strings.HasPrefix(prevA, "npx vitest run ") || !strings.HasSuffix(prevA, "--reporter=verbose") {
		t.Fatalf("preview lost head or tail: %q", prevA)
	}

	// Explicit key overrides command hash so identical preview strings with distinct checkKeys stay distinct.
	keyA := CheckCommandPreview(cmdA, 64, "test:vitest:cwd:selection:aaa")
	keyB := CheckCommandPreview(cmdA, 64, "test:vitest:cwd:selection:bbb")
	if keyA == keyB {
		t.Fatalf("distinct checkKeys collapsed: %q", keyA)
	}
	if len(keyA) > 64 || len(keyB) > 64 {
		t.Fatalf("keyed preview exceeded 64B: %d / %d", len(keyA), len(keyB))
	}

	// Multibyte CJK + emoji command respects exact UTF-8 byte budget.
	uniCmd := "npx vitest run -t \"" + strings.Repeat("測試用例😀", 20) + "\" tests/i18n.test.ts"
	uniPrev := CheckCommandPreview(uniCmd, 80, "test:vitest:uni")
	if len(uniPrev) > 80 || !utf8.ValidString(uniPrev) {
		t.Fatalf("unicode preview invalid or over budget (len=%d): %q", len(uniPrev), uniPrev)
	}
	// Tiny budget below 14-byte gap stays within budget.
	tiny := CheckCommandPreview(cmdA, 8, "k")
	if len(tiny) > 8 || !utf8.ValidString(tiny) {
		t.Fatalf("tiny budget preview invalid (len=%d): %q", len(tiny), tiny)
	}
}

func TestTruncateEscapedProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(42))
	alphabet := []string{
		"a", "b", `"`, `\`, "\n", "\t", "\x00", "\x1f", "<", ">", "&",
		"中", "文", "😀", "🚀", "\u2028", "\u2029", "\uFFFD", "\xff",
	}
	for iter := 0; iter < 500; iter++ {
		var sb strings.Builder
		n := rng.Intn(40)
		for i := 0; i < n; i++ {
			sb.WriteString(alphabet[rng.Intn(len(alphabet))])
		}
		s := sb.String()
		maxB := EscapedLen(s) + 5
		for b := 0; b <= maxB; b++ {
			got := TruncateEscaped(s, Budget(b))
			if !strings.HasPrefix(s, got) {
				t.Fatalf("not a prefix: s=%q got=%q", s, got)
			}
			if el := EscapedLen(got); el > b {
				t.Fatalf("budget exceeded: b=%d EscapedLen(%q)=%d", b, got, el)
			}
			if el := actualJSONEscapedLen(got); el > b {
				t.Fatalf("actual json budget exceeded: b=%d actual=%d", b, el)
			}
		}
	}
}

func TestTrimIncompleteTail(t *testing.T) {
	full := []byte("hi😀")
	for cut := 1; cut < 4; cut++ {
		chunk := full[:2+cut]
		v, rem := TrimIncompleteTail(chunk)
		if string(v) != "hi" || !bytes.Equal(rem, chunk[2:]) {
			t.Fatalf("cut=%d: got (%q, %x), want (hi, %x)", cut, v, rem, chunk[2:])
		}
	}
	v, rem := TrimIncompleteTail(full)
	if !bytes.Equal(v, full) || len(rem) != 0 {
		t.Fatalf("full: got (%q, %x)", v, rem)
	}
	bad := []byte("hi\xff")
	v, rem = TrimIncompleteTail(bad)
	if !bytes.Equal(v, bad) || len(rem) != 0 {
		t.Fatalf("invalid: got (%x, %x)", v, rem)
	}
}

func TestWaterFill(t *testing.T) {
	got := WaterFill([]int{10, 100, 100}, 100)
	want := []int{10, 45, 45}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("WaterFill = %v, want %v", got, want)
		}
	}
	got2 := WaterFill([]int{10, 100, 100}, 101)
	want2 := []int{10, 46, 45}
	for i := range want2 {
		if got2[i] != want2[i] {
			t.Fatalf("WaterFill(101) = %v, want %v", got2, want2)
		}
	}
	got3 := WaterFill([]int{5, 5}, 100)
	if got3[0] != 5 || got3[1] != 5 {
		t.Fatalf("WaterFill surplus = %v", got3)
	}
}
