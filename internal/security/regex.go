package security

import (
	"fmt"
	"regexp"
	"regexp/syntax"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

const (
	// MaxCustomRegexLength caps user-supplied regex patterns in bytes.
	MaxCustomRegexLength = 256

	maxASTDepth  = 32
	maxRepeatMin = 100
	maxRepeatMax = 200
	maxProgInsts = 512
)

// CompileUserRegex validates and compiles a user-supplied regex for Go's RE2 engine.
// It enforces max length, rejects unsupported JS lookarounds and backreferences,
// translates JS \cX and \u escapes, and blocks nested/ambiguous repetitions or
// oversized compiled RE2 programs without false-positiving normal search patterns.
func CompileUserRegex(pattern string, caseSensitive, multiline bool) (*regexp.Regexp, error) {
	if pattern == "" || len(pattern) > MaxCustomRegexLength {
		return nil, fmt.Errorf("Unsafe regex: empty or exceeds maximum length")
	}

	translated, err := translateJSToRE2(pattern)
	if err != nil {
		return nil, err
	}

	flags := ""
	if !caseSensitive {
		flags += "i"
	}
	if multiline {
		flags += "ms"
	}
	fullPattern := translated
	if flags != "" {
		fullPattern = "(?" + flags + ")" + translated
	}

	parsed, err := syntax.Parse(fullPattern, syntax.Perl)
	if err != nil {
		return nil, fmt.Errorf("invalid regex: %w", err)
	}

	// Validate AST structure and quantifier bounds before Simplify() expands {m,n}.
	if err := validateAST(parsed, false, nil, 0); err != nil {
		return nil, err
	}

	prog, err := syntax.Compile(parsed.Simplify())
	if err != nil {
		return nil, fmt.Errorf("invalid regex: %w", err)
	}
	if len(prog.Inst) > maxProgInsts {
		return nil, fmt.Errorf("Unsafe regex: compiled pattern exceeds complexity budget (%d instructions)", len(prog.Inst))
	}

	re, err := regexp.Compile(fullPattern)
	if err != nil {
		return nil, fmt.Errorf("invalid regex: %w", err)
	}
	return re, nil
}

func translateJSToRE2(pattern string) (string, error) {
	var b strings.Builder
	b.Grow(len(pattern))
	inClass := false

	for i := 0; i < len(pattern); i++ {
		ch := pattern[i]
		if ch == '\\' {
			if i+1 >= len(pattern) {
				b.WriteByte('\\')
				continue
			}
			nx := pattern[i+1]
			if !inClass && nx == 'Q' {
				if end := strings.Index(pattern[i+2:], `\E`); end >= 0 {
					b.WriteString(pattern[i : i+4+end])
					i += 3 + end
					continue
				}
				b.WriteString(pattern[i:])
				break
			}
			if !inClass && (nx >= '1' && nx <= '9' || (nx == 'k' && i+2 < len(pattern) && pattern[i+2] == '<')) {
				return "", fmt.Errorf("unsupported syntax (backreference) in RE2: %q", pattern)
			}
			if nx == 'c' {
				if i+2 < len(pattern) {
					ctrl := pattern[i+2]
					if (ctrl >= 'A' && ctrl <= 'Z') || (ctrl >= 'a' && ctrl <= 'z') ||
						(inClass && ((ctrl >= '0' && ctrl <= '9') || ctrl == '_')) {
						fmt.Fprintf(&b, `\x%02x`, ctrl%32)
						i += 2
						continue
					}
				}
				return "", fmt.Errorf("invalid regex: invalid control escape in %q", pattern)
			}
			if nx == 'u' {
				n, err := writeUnicodeEscape(&b, pattern, i)
				if err != nil {
					return "", err
				}
				i += n - 1
				continue
			}
			if inClass && nx == 'b' {
				b.WriteString(`\x08`)
				i++
				continue
			}
			_, w := utf8.DecodeRuneInString(pattern[i+1:])
			b.WriteString(pattern[i : i+1+w])
			i += w
			continue
		}

		if !inClass {
			if ch == '[' {
				inClass = true
				b.WriteByte('[')
				if i+1 < len(pattern) && pattern[i+1] == '^' {
					b.WriteByte('^')
					i++
				}
				if i+1 < len(pattern) && pattern[i+1] == ']' {
					b.WriteByte(']')
					i++
				}
				continue
			}
			if ch == '(' && i+1 < len(pattern) && pattern[i+1] == '?' {
				if i+2 < len(pattern) && pattern[i+2] == ')' {
					return "", fmt.Errorf("invalid regex: empty inline flag directive in %q", pattern)
				}
				if (i+2 < len(pattern) && (pattern[i+2] == '=' || pattern[i+2] == '!')) ||
					(i+3 < len(pattern) && pattern[i+2] == '<' && (pattern[i+3] == '=' || pattern[i+3] == '!')) {
					return "", fmt.Errorf("unsupported syntax (lookaround) in RE2: %q", pattern)
				}
			}
		} else if ch == '[' && i+1 < len(pattern) && pattern[i+1] == ':' {
			if closeIdx := strings.Index(pattern[i+2:], ":]"); closeIdx >= 0 {
				b.WriteString(pattern[i : i+4+closeIdx])
				i += 3 + closeIdx
				continue
			}
		} else if ch == ']' {
			inClass = false
		}
		b.WriteByte(ch)
	}
	return b.String(), nil
}

func writeUnicodeEscape(b *strings.Builder, src string, pos int) (int, error) {
	if pos+2 < len(src) && src[pos+2] == '{' {
		closeRel := strings.IndexByte(src[pos+3:], '}')
		if closeRel <= 0 {
			return 0, fmt.Errorf("invalid regex: invalid unicode escape in %q", src)
		}
		cp, err := strconv.ParseUint(src[pos+3:pos+3+closeRel], 16, 32)
		if err != nil || cp > unicode.MaxRune {
			return 0, fmt.Errorf("invalid regex: invalid unicode escape in %q", src)
		}
		fmt.Fprintf(b, `\x{%x}`, cp)
		return 4 + closeRel, nil
	}
	if pos+5 < len(src) {
		if hi, err := strconv.ParseUint(src[pos+2:pos+6], 16, 16); err == nil {
			if hi >= 0xd800 && hi <= 0xdbff && pos+11 < len(src) && src[pos+6] == '\\' && src[pos+7] == 'u' {
				if lo, err := strconv.ParseUint(src[pos+8:pos+12], 16, 16); err == nil && lo >= 0xdc00 && lo <= 0xdfff {
					fmt.Fprintf(b, `\x{%x}`, utf16.DecodeRune(rune(hi), rune(lo)))
					return 12, nil
				}
			}
			fmt.Fprintf(b, `\x{%04x}`, hi)
			return 6, nil
		}
	}
	return 0, fmt.Errorf("invalid regex: invalid unicode escape in %q", src)
}

func validateAST(re *syntax.Regexp, inRepeat bool, loopFollow []rune, depth int) error {
	if depth > maxASTDepth {
		return fmt.Errorf("Unsafe regex: nesting exceeds maximum depth")
	}
	switch re.Op {
	case syntax.OpRepeat:
		if re.Min > maxRepeatMin || (re.Max >= 0 && re.Max > maxRepeatMax) {
			return fmt.Errorf("Unsafe regex: excessive quantifier bounds")
		}
		if re.Max == 0 {
			return nil
		}
		if re.Max == 1 {
			if re.Min == 0 && inRepeat && rangesOverlap(firstRanges(re.Sub[0]), loopFollow) {
				return fmt.Errorf("Unsafe regex: ambiguous optional inside repetition")
			}
			return validateAST(re.Sub[0], inRepeat, loopFollow, depth+1)
		}
		fallthrough
	case syntax.OpStar, syntax.OpPlus:
		if inRepeat {
			return fmt.Errorf("Unsafe regex: nested quantifier")
		}
		if canMatchEmpty(re.Sub[0]) {
			return fmt.Errorf("Unsafe regex: quantified nullable subexpression")
		}
		return validateAST(re.Sub[0], true, firstRanges(re.Sub[0]), depth+1)
	case syntax.OpQuest:
		if inRepeat && rangesOverlap(firstRanges(re.Sub[0]), loopFollow) {
			return fmt.Errorf("Unsafe regex: ambiguous optional inside repetition")
		}
		return validateAST(re.Sub[0], inRepeat, loopFollow, depth+1)
	case syntax.OpCapture:
		return validateAST(re.Sub[0], inRepeat, loopFollow, depth+1)
	case syntax.OpConcat:
		follow := loopFollow
		for i := len(re.Sub) - 1; i >= 0; i-- {
			sub := re.Sub[i]
			if err := validateAST(sub, inRepeat, follow, depth+1); err != nil {
				return err
			}
			if inRepeat {
				fr := firstRanges(sub)
				if canMatchEmpty(sub) {
					follow = unionRanges(fr, follow)
				} else {
					follow = fr
				}
			}
		}
	case syntax.OpAlternate:
		if inRepeat {
			var seen []rune
			hasEmpty := false
			for _, sub := range re.Sub {
				hasEmpty = hasEmpty || canMatchEmpty(sub)
				fr := firstRanges(sub)
				if rangesOverlap(seen, fr) {
					return fmt.Errorf("Unsafe regex: ambiguous alternation inside repetition")
				}
				seen = unionRanges(seen, fr)
			}
			if hasEmpty && rangesOverlap(seen, loopFollow) {
				return fmt.Errorf("Unsafe regex: ambiguous optional alternation inside repetition")
			}
		}
		for _, sub := range re.Sub {
			if err := validateAST(sub, inRepeat, loopFollow, depth+1); err != nil {
				return err
			}
		}
	}
	return nil
}

func canMatchEmpty(re *syntax.Regexp) bool {
	switch re.Op {
	case syntax.OpEmptyMatch, syntax.OpBeginLine, syntax.OpEndLine,
		syntax.OpBeginText, syntax.OpEndText, syntax.OpWordBoundary, syntax.OpNoWordBoundary,
		syntax.OpStar, syntax.OpQuest:
		return true
	case syntax.OpRepeat:
		return re.Min == 0 || canMatchEmpty(re.Sub[0])
	case syntax.OpPlus, syntax.OpCapture:
		return canMatchEmpty(re.Sub[0])
	case syntax.OpConcat:
		for _, sub := range re.Sub {
			if !canMatchEmpty(sub) {
				return false
			}
		}
		return true
	case syntax.OpAlternate:
		for _, sub := range re.Sub {
			if canMatchEmpty(sub) {
				return true
			}
		}
	case syntax.OpLiteral:
		return len(re.Rune) == 0
	}
	return false
}

func firstRanges(re *syntax.Regexp) []rune {
	switch re.Op {
	case syntax.OpLiteral:
		if len(re.Rune) == 0 {
			return nil
		}
		r := re.Rune[0]
		out := []rune{r, r}
		if re.Flags&syntax.FoldCase != 0 {
			for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
				out = unionRanges(out, []rune{f, f})
			}
		}
		return out
	case syntax.OpCharClass:
		return re.Rune
	case syntax.OpAnyChar:
		return []rune{0, unicode.MaxRune}
	case syntax.OpAnyCharNotNL:
		return []rune{0, '\n' - 1, '\n' + 1, unicode.MaxRune}
	case syntax.OpCapture, syntax.OpStar, syntax.OpPlus, syntax.OpQuest:
		return firstRanges(re.Sub[0])
	case syntax.OpRepeat:
		if re.Max == 0 {
			return nil
		}
		return firstRanges(re.Sub[0])
	case syntax.OpConcat:
		var out []rune
		for _, sub := range re.Sub {
			out = unionRanges(out, firstRanges(sub))
			if !canMatchEmpty(sub) {
				break
			}
		}
		return out
	case syntax.OpAlternate:
		var out []rune
		for _, sub := range re.Sub {
			out = unionRanges(out, firstRanges(sub))
		}
		return out
	}
	return nil
}

func rangesOverlap(a, b []rune) bool {
	for i, j := 0, 0; i < len(a) && j < len(b); {
		if a[i+1] < b[j] {
			i += 2
		} else if b[j+1] < a[i] {
			j += 2
		} else {
			return true
		}
	}
	return false
}

func unionRanges(a, b []rune) []rune {
	if len(a) == 0 {
		return b
	}
	if len(b) == 0 {
		return a
	}
	out := make([]rune, 0, len(a)+len(b))
	var lo, hi rune
	for i, j := 0, 0; i < len(a) || j < len(b); {
		if j >= len(b) || (i < len(a) && a[i] <= b[j]) {
			lo, hi, i = a[i], a[i+1], i+2
		} else {
			lo, hi, j = b[j], b[j+1], j+2
		}
		if n := len(out); n > 0 && lo <= out[n-1]+1 {
			if hi > out[n-1] {
				out[n-1] = hi
			}
		} else {
			out = append(out, lo, hi)
		}
	}
	return out
}
