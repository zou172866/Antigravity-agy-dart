package security

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

const MaxCustomRegexLength = 256

const maxNonDetChoiceBits = 12

type regexQuantifier struct {
	end              int
	min              int
	max              int
	isRepeating      bool
	isUnbounded      bool
	isVariableRepeat bool
	minZero          bool
	invalid          bool
}

type charSet struct {
	ascii         [4]uint32
	nonASCIISpace bool
	nonASCIIWild  bool
	nonASCIICodes map[rune]struct{}
}

func csEmpty() charSet {
	return charSet{}
}

func csClone(c charSet) charSet {
	out := c
	if c.nonASCIICodes != nil {
		out.nonASCIICodes = make(map[rune]struct{}, len(c.nonASCIICodes))
		for k := range c.nonASCIICodes {
			out.nonASCIICodes[k] = struct{}{}
		}
	}
	return out
}

func makeCsAll() charSet {
	return charSet{
		ascii:         [4]uint32{0xffffffff, 0xffffffff, 0xffffffff, 0xffffffff},
		nonASCIISpace: true,
		nonASCIIWild:  true,
	}
}

func (c *charSet) addBitRaw(code int) {
	c.ascii[uint(code)>>5] |= 1 << (uint(code) & 31)
}

func (c *charSet) addNonASCIICode(r rune) {
	if c.nonASCIIWild {
		return
	}
	if c.nonASCIICodes == nil {
		c.nonASCIICodes = make(map[rune]struct{})
	}
	c.nonASCIICodes[r] = struct{}{}
	if len(c.nonASCIICodes) > 32 {
		c.nonASCIIWild = true
		c.nonASCIICodes = nil
	}
}

func (c *charSet) addCode(code rune, ignoreCase, inUnicode bool) {
	if code >= 0 && code < 128 {
		c.addBitRaw(int(code))
		if ignoreCase {
			if code >= 'A' && code <= 'Z' {
				c.addBitRaw(int(code + 32))
			} else if code >= 'a' && code <= 'z' {
				c.addBitRaw(int(code - 32))
			}
			if inUnicode {
				if code == 'S' || code == 's' {
					c.addNonASCIICode(0x017f)
				} else if code == 'K' || code == 'k' {
					c.addNonASCIICode(0x212a)
				}
			}
		}
		return
	}
	if code >= 128 {
		if unicode.IsSpace(code) {
			c.nonASCIISpace = true
			return
		}
		c.addNonASCIICode(code)
		if ignoreCase {
			hi := unicode.ToUpper(code)
			if hi >= 128 {
				c.addNonASCIICode(hi)
			} else if inUnicode {
				c.addBitRaw(int(hi))
				if hi >= 'A' && hi <= 'Z' {
					c.addBitRaw(int(hi + 32))
				} else if hi >= 'a' && hi <= 'z' {
					c.addBitRaw(int(hi - 32))
				}
			}
			lo := unicode.ToLower(code)
			if inUnicode {
				if lo >= 128 {
					c.addNonASCIICode(lo)
				} else {
					c.addBitRaw(int(lo))
					if lo >= 'A' && lo <= 'Z' {
						c.addBitRaw(int(lo + 32))
					} else if lo >= 'a' && lo <= 'z' {
						c.addBitRaw(int(lo - 32))
					}
				}
			} else if lo >= 128 && unicode.ToUpper(lo) == hi {
				c.addNonASCIICode(lo)
			}
		}
	}
}

func csFromCode(code rune, ignoreCase, inUnicode bool) charSet {
	var c charSet
	c.addCode(code, ignoreCase, inUnicode)
	return c
}

func (c charSet) hasNonASCII() bool {
	return c.nonASCIISpace || c.nonASCIIWild || len(c.nonASCIICodes) > 0
}

func (c *charSet) unionInto(src charSet) {
	c.ascii[0] |= src.ascii[0]
	c.ascii[1] |= src.ascii[1]
	c.ascii[2] |= src.ascii[2]
	c.ascii[3] |= src.ascii[3]
	if src.nonASCIISpace {
		c.nonASCIISpace = true
	}
	if src.nonASCIIWild {
		c.nonASCIIWild = true
		c.nonASCIICodes = nil
	} else if !c.nonASCIIWild && len(src.nonASCIICodes) > 0 {
		for cp := range src.nonASCIICodes {
			c.addNonASCIICode(cp)
			if c.nonASCIIWild {
				break
			}
		}
	}
}

func csOverlaps(a, b charSet) bool {
	if (a.ascii[0]&b.ascii[0]) != 0 ||
		(a.ascii[1]&b.ascii[1]) != 0 ||
		(a.ascii[2]&b.ascii[2]) != 0 ||
		(a.ascii[3]&b.ascii[3]) != 0 ||
		(a.nonASCIISpace && b.nonASCIISpace) ||
		(a.nonASCIIWild && b.nonASCIIWild) {
		return true
	}
	if a.nonASCIIWild && len(b.nonASCIICodes) > 0 {
		return true
	}
	if b.nonASCIIWild && len(a.nonASCIICodes) > 0 {
		return true
	}
	for cp := range a.nonASCIICodes {
		if _, ok := b.nonASCIICodes[cp]; ok {
			return true
		}
	}
	return false
}

func csEquals(a, b charSet) bool {
	if a.ascii != b.ascii || a.nonASCIISpace != b.nonASCIISpace || a.nonASCIIWild != b.nonASCIIWild {
		return false
	}
	if len(a.nonASCIICodes) != len(b.nonASCIICodes) {
		return false
	}
	for cp := range a.nonASCIICodes {
		if _, ok := b.nonASCIICodes[cp]; !ok {
			return false
		}
	}
	return true
}

func (c charSet) isEmpty() bool {
	return (c.ascii[0]|c.ascii[1]|c.ascii[2]|c.ascii[3]) == 0 &&
		!c.nonASCIISpace && !c.nonASCIIWild && len(c.nonASCIICodes) == 0
}

func buildRangeCs(ranges [][2]rune, nonASCIISpace, nonASCIIWild bool) charSet {
	var c charSet
	for _, r := range ranges {
		for code := r[0]; code <= r[1]; code++ {
			c.addCode(code, true, false)
		}
	}
	c.nonASCIISpace = nonASCIISpace
	c.nonASCIIWild = nonASCIIWild
	if nonASCIIWild {
		c.nonASCIICodes = nil
	}
	return c
}

func invertCs(c charSet, nonASCIISpace, nonASCIIWild bool) charSet {
	return charSet{
		ascii:         [4]uint32{^c.ascii[0], ^c.ascii[1], ^c.ascii[2], ^c.ascii[3]},
		nonASCIISpace: nonASCIISpace,
		nonASCIIWild:  nonASCIIWild,
	}
}

var (
	csDigit    = buildRangeCs([][2]rune{{'0', '9'}}, false, false)
	csNonDigit = invertCs(csDigit, true, true)
	csWord     = buildRangeCs([][2]rune{{'0', '9'}, {'A', 'Z'}, {'_', '_'}, {'a', 'z'}}, false, false)
	csWordIU   = func() charSet {
		c := csClone(csWord)
		c.addNonASCIICode(0x017f)
		c.addNonASCIICode(0x212a)
		return c
	}()
	csNonWord  = invertCs(csWord, true, true)
	csSpace    = buildRangeCs([][2]rune{{9, 13}, {32, 32}}, true, false)
	csNonSpace = invertCs(csSpace, false, true)
	csAll      = makeCsAll()
	csDot      = func() charSet {
		c := makeCsAll()
		c.ascii[0] &^= (1 << 10) | (1 << 13)
		return c
	}()
)

var (
	braceQuantRE = regexp.MustCompile(`^\{(\d+)(?:,(\d*))?\}`)
	uBraceRE     = regexp.MustCompile(`^\{([0-9a-fA-F]+)\}`)
	uPropRE      = regexp.MustCompile(`^\{([A-Za-z0-9_=]+)\}`)
	modGroupRE   = regexp.MustCompile(`^([ims]*)(?:-([ims]*))?:`)
)

func readQuantifier(src string, pos int) *regexQuantifier {
	if pos >= len(src) {
		return nil
	}
	ch := src[pos]
	if ch == '+' || ch == '*' {
		lazy := 0
		if pos+1 < len(src) && src[pos+1] == '?' {
			lazy = 1
		}
		return &regexQuantifier{
			end:              pos + 1 + lazy,
			isRepeating:      true,
			isUnbounded:      true,
			isVariableRepeat: true,
			minZero:          ch == '*',
		}
	}
	if ch == '?' {
		lazy := 0
		if pos+1 < len(src) && src[pos+1] == '?' {
			lazy = 1
		}
		return &regexQuantifier{
			end:     pos + 1 + lazy,
			minZero: true,
		}
	}
	if ch == '{' {
		m := braceQuantRE.FindStringSubmatch(src[pos:])
		if m == nil {
			return nil
		}
		minVal, err := strconv.Atoi(m[1])
		if err != nil {
			return &regexQuantifier{invalid: true}
		}
		hasComma := strings.Contains(m[0], ",")
		isUnbounded := false
		maxVal := minVal
		if m[2] != "" {
			maxVal, err = strconv.Atoi(m[2])
			if err != nil {
				return &regexQuantifier{invalid: true}
			}
		} else if hasComma {
			isUnbounded = true
			maxVal = 1<<30 - 1
		}
		if minVal > 100 || (!isUnbounded && (maxVal > 200 || maxVal < minVal)) {
			return &regexQuantifier{invalid: true}
		}
		nextPos := pos + len(m[0])
		lazy := 0
		if nextPos < len(src) && src[nextPos] == '?' {
			lazy = 1
		}
		return &regexQuantifier{
			end:              nextPos + lazy,
			min:              minVal,
			max:              maxVal,
			isRepeating:      isUnbounded || maxVal > 1,
			isUnbounded:      isUnbounded,
			isVariableRepeat: isUnbounded || (maxVal > 1 && maxVal > minVal),
			minZero:          minVal == 0,
		}
	}
	return nil
}

type parsedEscape struct {
	end            int
	isChar         bool
	isZeroWidth    bool
	code           rune
	cs             charSet
	coversSpace    bool
	coversNonSpace bool
	approx         bool
}

func isHexDigit(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'a' && b <= 'f') || (b >= 'A' && b <= 'F')
}

func parseEscape(src string, pos int, inClass, ignoreCase, inUnicode, inUnicodeSets bool) (parsedEscape, bool) {
	if pos+1 >= len(src) {
		return parsedEscape{}, false
	}
	c := src[pos+1]
	if !inClass && ((c >= '1' && c <= '9') || (c == 'k' && pos+2 < len(src) && src[pos+2] == '<')) {
		return parsedEscape{}, false
	}
	if inUnicodeSets && inClass && c == 'q' {
		return parsedEscape{}, false
	}
	if !inClass && (c == 'b' || c == 'B') {
		return parsedEscape{end: pos + 2, isZeroWidth: true}, true
	}
	switch c {
	case 'd':
		return parsedEscape{end: pos + 2, cs: csDigit}, true
	case 'D':
		return parsedEscape{end: pos + 2, cs: csNonDigit, coversSpace: true, coversNonSpace: true}, true
	case 'w':
		cs := csWord
		if ignoreCase && inUnicode {
			cs = csWordIU
		}
		return parsedEscape{end: pos + 2, cs: cs}, true
	case 'W':
		return parsedEscape{end: pos + 2, cs: csNonWord, coversSpace: true, coversNonSpace: true}, true
	case 's':
		return parsedEscape{end: pos + 2, cs: csSpace, coversSpace: true}, true
	case 'S':
		return parsedEscape{end: pos + 2, cs: csNonSpace, coversNonSpace: true}, true
	case 'n':
		return parsedEscape{end: pos + 2, isChar: true, code: 10, cs: csFromCode(10, ignoreCase, inUnicode)}, true
	case 'r':
		return parsedEscape{end: pos + 2, isChar: true, code: 13, cs: csFromCode(13, ignoreCase, inUnicode)}, true
	case 't':
		return parsedEscape{end: pos + 2, isChar: true, code: 9, cs: csFromCode(9, ignoreCase, inUnicode)}, true
	case 'f':
		return parsedEscape{end: pos + 2, isChar: true, code: 12, cs: csFromCode(12, ignoreCase, inUnicode)}, true
	case 'v':
		return parsedEscape{end: pos + 2, isChar: true, code: 11, cs: csFromCode(11, ignoreCase, inUnicode)}, true
	case 'b':
		if inClass {
			return parsedEscape{end: pos + 2, isChar: true, code: 8, cs: csFromCode(8, ignoreCase, inUnicode)}, true
		}
	}

	if c == 'x' && pos+3 < len(src) && isHexDigit(src[pos+2]) && isHexDigit(src[pos+3]) {
		v, _ := strconv.ParseInt(src[pos+2:pos+4], 16, 32)
		code := rune(v)
		return parsedEscape{end: pos + 4, isChar: true, code: code, cs: csFromCode(code, ignoreCase, inUnicode)}, true
	}
	if inUnicode && c == 'u' && pos+2 < len(src) && src[pos+2] == '{' {
		m := uBraceRE.FindStringSubmatch(src[pos+2:])
		if m == nil {
			return parsedEscape{}, false
		}
		v, err := strconv.ParseInt(m[1], 16, 32)
		if err != nil || v < 0 || v > 0x10ffff {
			return parsedEscape{}, false
		}
		code := rune(v)
		return parsedEscape{end: pos + 2 + len(m[0]), isChar: true, code: code, cs: csFromCode(code, ignoreCase, inUnicode)}, true
	}
	if c == 'u' && pos+5 < len(src) && isHexDigit(src[pos+2]) && isHexDigit(src[pos+3]) && isHexDigit(src[pos+4]) && isHexDigit(src[pos+5]) {
		v, _ := strconv.ParseInt(src[pos+2:pos+6], 16, 32)
		code := rune(v)
		end := pos + 6
		if inUnicode && code >= 0xd800 && code <= 0xdbff && pos+11 < len(src) &&
			src[pos+6] == '\\' && src[pos+7] == 'u' &&
			isHexDigit(src[pos+8]) && isHexDigit(src[pos+9]) && isHexDigit(src[pos+10]) && isHexDigit(src[pos+11]) {
			lo, _ := strconv.ParseInt(src[pos+8:pos+12], 16, 32)
			if lo >= 0xdc00 && lo <= 0xdfff {
				code = utf16.DecodeRune(code, rune(lo))
				end = pos + 12
			}
		}
		return parsedEscape{end: end, isChar: true, code: code, cs: csFromCode(code, ignoreCase, inUnicode)}, true
	}
	if inUnicode && c == 'u' {
		return parsedEscape{}, false
	}
	if inUnicode && (c == 'p' || c == 'P') {
		m := uPropRE.FindStringSubmatch(src[pos+2:])
		if m == nil {
			return parsedEscape{}, false
		}
		return parsedEscape{end: pos + 2 + len(m[0]), cs: csAll, approx: true}, true
	}
	if c == 'c' {
		if pos+2 < len(src) {
			nx := src[pos+2]
			okASCII := (nx >= 'A' && nx <= 'Z') || (nx >= 'a' && nx <= 'z') || (inClass && ((nx >= '0' && nx <= '9') || nx == '_'))
			if okASCII {
				code := rune(nx % 32)
				return parsedEscape{end: pos + 3, isChar: true, code: code, cs: csFromCode(code, ignoreCase, inUnicode)}, true
			}
		}
		return parsedEscape{}, false
	}
	if c == '0' || (inClass && c >= '1' && c <= '7') {
		val := int(c - '0')
		end := pos + 2
		for end < len(src) && end < pos+4 && src[end] >= '0' && src[end] <= '7' {
			nextVal := val*8 + int(src[end]-'0')
			if nextVal > 255 {
				break
			}
			val = nextVal
			end++
		}
		code := rune(val)
		return parsedEscape{end: end, isChar: true, code: code, cs: csFromCode(code, ignoreCase, inUnicode)}, true
	}
	code := rune(c)
	return parsedEscape{end: pos + 2, isChar: true, code: code, cs: csFromCode(code, ignoreCase, inUnicode)}, true
}

func parseCharClass(src string, startPos int, ignoreCase, inUnicode, inUnicodeSets bool) (int, charSet, bool) {
	p := startPos + 1
	if p >= len(src) {
		return 0, charSet{}, false
	}
	negated := false
	if src[p] == '^' {
		negated = true
		p++
	}
	var cs charSet
	coversSpace := false
	coversNonSpace := false
	hasApprox := false

	readItem := func(idx int) (parsedEscape, bool) {
		if src[idx] == '\\' {
			return parseEscape(src, idx, true, ignoreCase, inUnicode, inUnicodeSets)
		}
		r, w := utf8.DecodeRuneInString(src[idx:])
		return parsedEscape{end: idx + w, isChar: true, code: r, cs: csFromCode(r, ignoreCase, inUnicode)}, true
	}

	merge := func(item parsedEscape) {
		cs.unionInto(item.cs)
		if item.coversSpace {
			coversSpace = true
		}
		if item.coversNonSpace {
			coversNonSpace = true
		}
		if item.approx {
			hasApprox = true
		}
	}

	for p < len(src) && src[p] != ']' {
		if inUnicodeSets && (src[p] == '[' || (p+1 < len(src) && ((src[p] == '&' && src[p+1] == '&') || (src[p] == '-' && src[p+1] == '-')))) {
			return 0, charSet{}, false
		}
		first, ok := readItem(p)
		if !ok {
			return 0, charSet{}, false
		}
		p = first.end
		if first.isChar && p < len(src) && src[p] == '-' && p+1 < len(src) && src[p+1] != ']' {
			if inUnicodeSets && src[p+1] == '-' {
				return 0, charSet{}, false
			}
			second, ok := readItem(p + 1)
			if !ok {
				return 0, charSet{}, false
			}
			if second.isChar {
				if second.code < first.code {
					return 0, charSet{}, false
				}
				asciiEnd := second.code
				if asciiEnd > 127 {
					asciiEnd = 127
				}
				for code := first.code; code <= asciiEnd; code++ {
					cs.addCode(code, ignoreCase, inUnicode)
				}
				if second.code >= 128 {
					cs.nonASCIISpace = true
					cs.nonASCIIWild = true
					cs.nonASCIICodes = nil
					if ignoreCase && inUnicode {
						if first.code <= 0x017f && second.code >= 0x017f {
							cs.addCode(0x017f, true, true)
						}
						if first.code <= 0x212a && second.code >= 0x212a {
							cs.addCode(0x212a, true, true)
						}
					}
				}
				p = second.end
				continue
			}
			merge(first)
			cs.addCode('-', ignoreCase, inUnicode)
			merge(second)
			p = second.end
			continue
		}
		merge(first)
	}

	if p >= len(src) || src[p] != ']' {
		return 0, charSet{}, false
	}
	if negated {
		if hasApprox {
			return p + 1, csAll, true
		}
		return p + 1, invertCs(cs, !coversSpace, !coversNonSpace), true
	}
	return p + 1, cs, true
}

type prevEntry struct {
	cs   charSet
	seps []charSet
}

func clonePrevEntry(e prevEntry) prevEntry {
	var seps []charSet
	if len(e.seps) > 0 {
		seps = make([]charSet, len(e.seps))
		copy(seps, e.seps)
	}
	return prevEntry{cs: csClone(e.cs), seps: seps}
}

func sepsEqual(a, b []charSet) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !csEquals(a[i], b[i]) {
			return false
		}
	}
	return true
}

func addPrevEntry(list *[]prevEntry, entry prevEntry) {
	if entry.cs.isEmpty() {
		return
	}
	l := *list
	if len(l) == 1 && csEquals(l[0].cs, csAll) && len(l[0].seps) == 0 {
		return
	}
	if (csEquals(entry.cs, csAll) && len(entry.seps) == 0) || len(l) >= 16 {
		*list = []prevEntry{{cs: csAll}}
		return
	}
	for idx := range l {
		if !csEquals(l[idx].cs, entry.cs) {
			continue
		}
		if len(l[idx].seps) == 0 {
			return
		}
		if len(entry.seps) == 0 {
			l[idx] = prevEntry{cs: entry.cs}
			return
		}
		if sepsEqual(l[idx].seps, entry.seps) {
			return
		}
	}
	*list = append(l, clonePrevEntry(entry))
}

func clonePrevList(list []prevEntry) []prevEntry {
	if len(list) == 0 {
		return nil
	}
	out := make([]prevEntry, len(list))
	for i, e := range list {
		out[i] = clonePrevEntry(e)
	}
	return out
}

func unionPrevLists(a, b []prevEntry) []prevEntry {
	if len(a) == 0 {
		return clonePrevList(b)
	}
	if len(b) == 0 {
		return clonePrevList(a)
	}
	out := clonePrevList(a)
	for _, it := range b {
		addPrevEntry(&out, it)
	}
	return out
}

func entryConflictsWithCs(e prevEntry, cs charSet) bool {
	if !csOverlaps(e.cs, cs) {
		return false
	}
	for _, sep := range e.seps {
		if !csOverlaps(sep, cs) {
			return false
		}
	}
	return true
}

func prevOverlapsCs(list []prevEntry, cs charSet) bool {
	if len(list) == 0 || cs.isEmpty() {
		return false
	}
	for _, p := range list {
		if entryConflictsWithCs(p, cs) {
			return true
		}
	}
	return false
}

func rawPrevOverlapsCs(list []prevEntry, cs charSet) bool {
	if len(list) == 0 || cs.isEmpty() {
		return false
	}
	for _, p := range list {
		if csOverlaps(p.cs, cs) {
			return true
		}
	}
	return false
}

func retainOverlappingPrev(list []prevEntry, cs charSet) []prevEntry {
	if len(list) == 0 || cs.isEmpty() {
		return nil
	}
	var kept []prevEntry
	for _, p := range list {
		if csOverlaps(p.cs, cs) {
			addPrevEntry(&kept, p)
		}
	}
	return kept
}

func filterOverlappingPrev(list []prevEntry, cs charSet) []prevEntry {
	if len(list) == 0 || cs.isEmpty() {
		return nil
	}
	var kept []prevEntry
	for _, p := range list {
		if csOverlaps(p.cs, cs) {
			var nextSeps []charSet
			if len(p.seps) > 0 {
				nextSeps = append(nextSeps, p.seps...)
			}
			if len(nextSeps) < 4 {
				has := false
				for _, s := range nextSeps {
					if csEquals(s, cs) {
						has = true
						break
					}
				}
				if !has {
					nextSeps = append(nextSeps, cs)
				}
			}
			addPrevEntry(&kept, prevEntry{cs: p.cs, seps: nextSeps})
		}
	}
	return kept
}

func foldAltBranch(raw string, ignoreCase, inUnicode bool) string {
	if !ignoreCase {
		return raw
	}
	var b strings.Builder
	b.Grow(len(raw))
	for _, r := range raw {
		if !inUnicode {
			hi := unicode.ToUpper(r)
			if !(r >= 128 && hi < 128) {
				b.WriteRune(hi)
			} else {
				b.WriteRune(r)
			}
			continue
		}
		switch r {
		case 0x017f:
			b.WriteRune('s')
		case 0x212a:
			b.WriteRune('k')
		default:
			b.WriteRune(unicode.ToLower(unicode.ToUpper(r)))
		}
	}
	return b.String()
}

func hasAmbiguousAlternation(branches []string, ignoreCase, inUnicode bool) bool {
	if len(branches) < 2 {
		return false
	}
	seen := make([]string, 0, len(branches))
	seenSet := make(map[string]bool, len(branches))
	seenFirst := make([]charSet, 0, len(branches))

	for _, raw := range branches {
		if raw == "" {
			return true
		}
		if strings.ContainsAny(raw, `.[\\+*?{(^$`) {
			return true
		}
		b := foldAltBranch(raw, ignoreCase, inUnicode)
		if seenSet[b] {
			return true
		}
		for _, prev := range seen {
			if strings.HasPrefix(prev, b) || strings.HasPrefix(b, prev) {
				return true
			}
		}
		firstCode, _ := utf8.DecodeRuneInString(raw)
		firstCs := csFromCode(firstCode, ignoreCase, inUnicode)
		for _, prevCs := range seenFirst {
			if csOverlaps(prevCs, firstCs) {
				return true
			}
		}
		seenSet[b] = true
		seen = append(seen, b)
		seenFirst = append(seenFirst, firstCs)
	}
	return false
}

type preOptEntry struct {
	cs         charSet
	bits       int
	unanchored bool
	upgraded   bool
}

func clonePreOpt(list []preOptEntry) []preOptEntry {
	if len(list) == 0 {
		return nil
	}
	out := make([]preOptEntry, len(list))
	for i, e := range list {
		out[i] = preOptEntry{cs: csClone(e.cs), bits: e.bits, unanchored: e.unanchored, upgraded: e.upgraded}
	}
	return out
}

func mergePreOptionalInto(target *[]preOptEntry, src []preOptEntry) {
	for _, item := range src {
		dup := false
		for _, t := range *target {
			if t.bits == item.bits && t.unanchored == item.unanchored && csEquals(t.cs, item.cs) {
				dup = true
				break
			}
		}
		if dup {
			continue
		}
		if len(*target) >= 16 {
			last := &(*target)[len(*target)-1]
			last.cs.unionInto(item.cs)
			last.bits += item.bits
			if last.bits > maxNonDetChoiceBits {
				last.bits = maxNonDetChoiceBits
			}
			last.unanchored = last.unanchored || item.unanchored
			last.upgraded = false
		} else {
			*target = append(*target, preOptEntry{cs: csClone(item.cs), bits: item.bits, unanchored: item.unanchored})
		}
	}
}

type regexFrame struct {
	isLookaround                  bool
	inMultiline                   bool
	inDotAll                      bool
	inIgnoreCase                  bool
	inUnicode                     bool
	incomingAnchoredStart         bool
	curAnchoredStart              bool
	allBranchesAnchored           bool
	lookaroundVarPrevs            []prevEntry
	incomingPrev                  []prevEntry
	curPrev                       []prevEntry
	curEmpty                      bool
	branchEndPrevs                [][]prevEntry
	canMatchEmpty                 bool
	allChars                      charSet
	startCs                       charSet
	hasAtoms                      bool
	hasQuantifier                 bool
	hasOptionalQuantifier         bool
	hasNestedGroup                bool
	usedSpaceWildcard             bool
	hasAlternation                bool
	hasAmbiguousAlt               bool
	branches                      []string
	curBranch                     string
	incomingNonDetBits            int
	branchMaxNonDetBits           int
	incomingUnanchoredCharged     bool
	branchAnyUnanchoredCharged    bool
	incomingAnchoredOverlap       bool
	branchAnyAnchoredOverlap      bool
	incomingBarrierBypass         int
	branchMaxBarrierBypass        int
	incomingSpaceWildcard         bool
	branchAnySpaceWildcard        bool
	incomingPreOptionalChoices    []preOptEntry
	branchMergedPreOptionalChoice []preOptEntry
}

func IsSafeRegex(pattern string) (bool, string) {
	return IsSafeRegexWithFlags(pattern, "i")
}

func IsSafeRegexWithFlags(pattern, flags string) (bool, string) {
	if pattern == "" || len(pattern) > MaxCustomRegexLength {
		return false, "Unsafe regex: empty or exceeds maximum length"
	}
	var flagSeen [128]bool
	for i := 0; i < len(flags); i++ {
		ch := flags[i]
		if ch >= 128 || !strings.ContainsRune("dgimsuvy", rune(ch)) || flagSeen[ch] {
			return false, "Unsafe regex: invalid or duplicate flags"
		}
		flagSeen[ch] = true
	}
	if flagSeen['u'] && flagSeen['v'] {
		return false, "Unsafe regex: conflicting u and v flags"
	}

	rootIgnoreCase := flagSeen['i']
	rootMultiline := flagSeen['m']
	rootDotAll := flagSeen['s']
	rootUnicode := flagSeen['u'] || flagSeen['v']
	inUnicodeSets := flagSeen['v']

	nonDetChoiceBits := 0
	unanchoredVarRepeatCharged := false
	anchoredOverlapPenaltyCharged := false
	barrierBypassCount := 0
	var preOptionalChoices []preOptEntry
	spaceWildcardUsed := false

	makeFrame := func(incomingPrev []prevEntry, isLook, inM, inS, inAnchor, inI, inU bool) *regexFrame {
		return &regexFrame{
			isLookaround:                  isLook,
			inMultiline:                   inM,
			inDotAll:                      inS,
			inIgnoreCase:                  inI,
			inUnicode:                     inU,
			incomingAnchoredStart:         inAnchor,
			curAnchoredStart:              inAnchor,
			allBranchesAnchored:           true,
			incomingPrev:                  clonePrevList(incomingPrev),
			curPrev:                       clonePrevList(incomingPrev),
			curEmpty:                      true,
			incomingNonDetBits:            nonDetChoiceBits,
			branchMaxNonDetBits:           nonDetChoiceBits,
			incomingUnanchoredCharged:     unanchoredVarRepeatCharged,
			branchAnyUnanchoredCharged:    unanchoredVarRepeatCharged,
			incomingAnchoredOverlap:       anchoredOverlapPenaltyCharged,
			branchAnyAnchoredOverlap:      anchoredOverlapPenaltyCharged,
			incomingBarrierBypass:         barrierBypassCount,
			branchMaxBarrierBypass:        barrierBypassCount,
			incomingSpaceWildcard:         spaceWildcardUsed,
			branchAnySpaceWildcard:        spaceWildcardUsed,
			incomingPreOptionalChoices:    clonePreOpt(preOptionalChoices),
			branchMergedPreOptionalChoice: clonePreOpt(preOptionalChoices),
		}
	}

	stack := []*regexFrame{makeFrame(nil, false, rootMultiline, rootDotAll, false, rootIgnoreCase, rootUnicode)}

	consumeNonDetBits := func(bits int) bool {
		nonDetChoiceBits += bits
		return nonDetChoiceBits <= maxNonDetChoiceBits
	}

	recordPreOptionalChoice := func(cs charSet, bits int, unanchored bool) {
		if cs.isEmpty() || bits <= 0 {
			return
		}
		if len(preOptionalChoices) >= 16 {
			last := &preOptionalChoices[len(preOptionalChoices)-1]
			last.cs.unionInto(cs)
			last.bits += bits
			if last.bits > maxNonDetChoiceBits {
				last.bits = maxNonDetChoiceBits
			}
			last.unanchored = last.unanchored || unanchored
			last.upgraded = false
			return
		}
		preOptionalChoices = append(preOptionalChoices, preOptEntry{cs: csClone(cs), bits: bits, unanchored: unanchored})
	}

	chargeVarRepeatInteraction := func(repeatCs charSet, isAnchored bool) bool {
		if !isAnchored {
			if !unanchoredVarRepeatCharged {
				unanchoredVarRepeatCharged = true
				if !consumeNonDetBits(8) {
					return false
				}
			}
			for idx := range preOptionalChoices {
				if !preOptionalChoices[idx].upgraded && csOverlaps(preOptionalChoices[idx].cs, repeatCs) {
					preOptionalChoices[idx].upgraded = true
					if !consumeNonDetBits(preOptionalChoices[idx].bits) {
						return false
					}
				}
			}
		} else if !spaceWildcardUsed && !anchoredOverlapPenaltyCharged {
			for _, e := range preOptionalChoices {
				if csOverlaps(e.cs, repeatCs) {
					anchoredOverlapPenaltyCharged = true
					if !consumeNonDetBits(4) {
						return false
					}
					break
				}
			}
		}
		return true
	}

	chargeBarrierBypass := func(activePrev []prevEntry, repeatCs charSet, isAnchored bool) bool {
		if !isAnchored && repeatCs.nonASCIIWild && len(activePrev) > 0 {
			broad := 0
			for _, p := range activePrev {
				if p.cs.nonASCIIWild && csOverlaps(p.cs, repeatCs) {
					broad++
				}
			}
			if broad >= 2 {
				return false
			}
		}
		barrierBypassCount++
		return barrierBypassCount <= 3
	}

	chargeOptionalChoice := func(choiceCs charSet, baseBits int, activePrev []prevEntry, isAnchored bool) bool {
		overlapsPrev := rawPrevOverlapsCs(activePrev, choiceCs)
		if !isAnchored {
			if overlapsPrev {
				mult := 2
				if barrierBypassCount >= 3 && prevOverlapsCs(activePrev, choiceCs) {
					mult = 3
				}
				return consumeNonDetBits(baseBits * mult)
			}
			recordPreOptionalChoice(choiceCs, baseBits, true)
			return consumeNonDetBits(baseBits)
		}
		if spaceWildcardUsed && prevOverlapsCs(activePrev, choiceCs) {
			return consumeNonDetBits(baseBits * 2)
		}
		if overlapsPrev && !spaceWildcardUsed && !anchoredOverlapPenaltyCharged {
			anchoredOverlapPenaltyCharged = true
			if !consumeNonDetBits(4) {
				return false
			}
		} else if !overlapsPrev {
			recordPreOptionalChoice(choiceCs, baseBits, false)
		}
		return consumeNonDetBits(baseBits)
	}

	recordLookaroundVarRepeat := func(nextList []prevEntry) {
		if len(nextList) == 0 {
			return
		}
		for k := len(stack) - 1; k >= 1; k-- {
			if stack[k].isLookaround {
				stack[k].lookaroundVarPrevs = unionPrevLists(stack[k].lookaroundVarPrevs, nextList)
				break
			}
		}
	}

	anyLookaround := func() bool {
		for _, f := range stack {
			if f.isLookaround {
				return true
			}
		}
		return false
	}

	consumeAtom := func(atomCs charSet, q *regexQuantifier, isZeroWidth bool) bool {
		top := stack[len(stack)-1]
		if isZeroWidth {
			return !(q != nil && q.isRepeating)
		}
		if top.curEmpty {
			top.startCs.unionInto(atomCs)
		}
		top.hasAtoms = true
		top.allChars.unionInto(atomCs)
		if q != nil {
			if readQuantifier(pattern, q.end) != nil {
				return false
			}
			top.hasQuantifier = true
			if q.minZero {
				top.hasOptionalQuantifier = true
			}
			if q.isVariableRepeat {
				if !chargeVarRepeatInteraction(atomCs, top.curAnchoredStart) {
					return false
				}
				if prevOverlapsCs(top.curPrev, atomCs) {
					allSpace := len(top.curPrev) > 0
					for _, p := range top.curPrev {
						if !csEquals(p.cs, csSpace) {
							allSpace = false
							break
						}
					}
					isSingleSpaceWildcard := !spaceWildcardUsed &&
						top.curAnchoredStart && !top.inMultiline && !top.inDotAll &&
						csEquals(atomCs, csDot) && !anyLookaround() && allSpace
					if !isSingleSpaceWildcard {
						return false
					}
					spaceCost := 9
					if anchoredOverlapPenaltyCharged {
						spaceCost = 5
					}
					if !consumeNonDetBits(spaceCost) {
						return false
					}
					for idx := range preOptionalChoices {
						if !preOptionalChoices[idx].upgraded && (csOverlaps(preOptionalChoices[idx].cs, atomCs) || csOverlaps(preOptionalChoices[idx].cs, csSpace)) {
							preOptionalChoices[idx].upgraded = true
							if !consumeNonDetBits(preOptionalChoices[idx].bits) {
								return false
							}
						}
					}
					spaceWildcardUsed = true
					top.usedSpaceWildcard = true
				} else if rawPrevOverlapsCs(top.curPrev, atomCs) {
					if !chargeBarrierBypass(top.curPrev, atomCs, top.curAnchoredStart) {
						return false
					}
				}
				var nextList []prevEntry
				if !atomCs.isEmpty() {
					nextList = []prevEntry{{cs: atomCs}}
				}
				recordLookaroundVarRepeat(nextList)
				retained := retainOverlappingPrev(top.curPrev, atomCs)
				if q.minZero {
					top.curPrev = unionPrevLists(top.curPrev, nextList)
				} else {
					top.curPrev = unionPrevLists(retained, nextList)
					top.curEmpty = false
				}
			} else if !q.minZero {
				top.curPrev = filterOverlappingPrev(top.curPrev, atomCs)
				top.curEmpty = false
			} else if !chargeOptionalChoice(atomCs, 1, top.curPrev, top.curAnchoredStart) {
				return false
			}
		} else {
			top.curPrev = filterOverlappingPrev(top.curPrev, atomCs)
			top.curEmpty = false
		}
		return true
	}

	for i := 0; i < len(pattern); i++ {
		ch := pattern[i]
		top := stack[len(stack)-1]

		if ch == '\\' {
			esc, ok := parseEscape(pattern, i, false, top.inIgnoreCase, top.inUnicode, inUnicodeSets)
			if !ok {
				return false, "Unsafe regex: unsupported escape or backreference"
			}
			q := readQuantifier(pattern, esc.end)
			if q != nil && q.invalid {
				return false, "Unsafe regex: invalid or excessive quantifier bounds"
			}
			endPos := esc.end
			if q != nil {
				endPos = q.end
			}
			if len(stack) > 1 {
				top.curBranch += pattern[i:endPos]
			}
			if !consumeAtom(esc.cs, q, esc.isZeroWidth) {
				return false, "Unsafe regex: overlapping or nested quantifier"
			}
			i = endPos - 1
			continue
		}

		if ch == '[' {
			ccEnd, ccCs, ok := parseCharClass(pattern, i, top.inIgnoreCase, top.inUnicode, inUnicodeSets)
			if !ok {
				return false, "Unsafe regex: invalid character class"
			}
			q := readQuantifier(pattern, ccEnd)
			if q != nil && q.invalid {
				return false, "Unsafe regex: invalid or excessive quantifier bounds"
			}
			endPos := ccEnd
			if q != nil {
				endPos = q.end
			}
			if len(stack) > 1 {
				top.curBranch += "["
				if q != nil {
					top.curBranch += pattern[ccEnd:q.end]
				}
			}
			if !consumeAtom(ccCs, q, false) {
				return false, "Unsafe regex: overlapping or nested quantifier"
			}
			i = endPos - 1
			continue
		}

		if ch == '(' {
			if len(stack) >= 7 {
				return false, "Unsafe regex: group nesting exceeds maximum depth"
			}
			isLook := false
			childM := top.inMultiline
			childS := top.inDotAll
			childI := top.inIgnoreCase
			if i+1 < len(pattern) && pattern[i+1] == '?' {
				if i+2 < len(pattern) && pattern[i+2] == ':' {
					i += 2
				} else if i+2 < len(pattern) && (pattern[i+2] == '=' || pattern[i+2] == '!') {
					isLook = true
					i += 2
				} else if i+3 < len(pattern) && pattern[i+2] == '<' && (pattern[i+3] == '=' || pattern[i+3] == '!') {
					isLook = true
					i += 3
				} else if i+2 < len(pattern) && pattern[i+2] == '<' {
					closeAngle := strings.IndexByte(pattern[i+3:], '>')
					if closeAngle == -1 {
						return false, "Unsafe regex: unterminated group name"
					}
					i = i + 3 + closeAngle
				} else {
					m := modGroupRE.FindStringSubmatch(pattern[i+2:])
					if m == nil {
						return false, "Unsafe regex: unsupported group syntax"
					}
					if strings.ContainsRune(m[1], 'i') {
						childI = true
					}
					if strings.ContainsRune(m[2], 'i') {
						childI = false
					}
					if strings.ContainsRune(m[1], 'm') {
						childM = true
					}
					if strings.ContainsRune(m[2], 'm') {
						childM = false
					}
					if strings.ContainsRune(m[1], 's') {
						childS = true
					}
					if strings.ContainsRune(m[2], 's') {
						childS = false
					}
					i += 1 + len(m[0])
				}
			}
			if isLook && anyLookaround() {
				return false, "Unsafe regex: nested lookaround"
			}
			stack = append(stack, makeFrame(top.curPrev, isLook, childM, childS, top.curAnchoredStart, childI, top.inUnicode))
			continue
		}

		if ch == '|' {
			top.hasAlternation = true
			top.branches = append(top.branches, top.curBranch)
			top.curBranch = ""
			top.branchEndPrevs = append(top.branchEndPrevs, top.curPrev)
			if top.curEmpty {
				top.canMatchEmpty = true
			}
			top.allBranchesAnchored = top.allBranchesAnchored && top.curAnchoredStart
			top.curAnchoredStart = top.incomingAnchoredStart
			top.curPrev = clonePrevList(top.incomingPrev)
			top.curEmpty = true
			if nonDetChoiceBits > top.branchMaxNonDetBits {
				top.branchMaxNonDetBits = nonDetChoiceBits
			}
			top.branchAnyUnanchoredCharged = top.branchAnyUnanchoredCharged || unanchoredVarRepeatCharged
			top.branchAnyAnchoredOverlap = top.branchAnyAnchoredOverlap || anchoredOverlapPenaltyCharged
			if barrierBypassCount > top.branchMaxBarrierBypass {
				top.branchMaxBarrierBypass = barrierBypassCount
			}
			top.branchAnySpaceWildcard = top.branchAnySpaceWildcard || spaceWildcardUsed
			mergePreOptionalInto(&top.branchMergedPreOptionalChoice, preOptionalChoices)
			nonDetChoiceBits = top.incomingNonDetBits
			unanchoredVarRepeatCharged = top.incomingUnanchoredCharged
			anchoredOverlapPenaltyCharged = top.incomingAnchoredOverlap
			barrierBypassCount = top.incomingBarrierBypass
			spaceWildcardUsed = top.incomingSpaceWildcard
			preOptionalChoices = clonePreOpt(top.incomingPreOptionalChoices)
			continue
		}

		if ch == ')' {
			if len(stack) <= 1 {
				return false, "Unsafe regex: unmatched closing parenthesis"
			}
			frame := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			parent := stack[len(stack)-1]
			frame.branches = append(frame.branches, frame.curBranch)
			frame.branchEndPrevs = append(frame.branchEndPrevs, frame.curPrev)
			if frame.curEmpty {
				frame.canMatchEmpty = true
			}
			frame.allBranchesAnchored = frame.allBranchesAnchored && frame.curAnchoredStart

			if frame.hasAlternation {
				if frame.branchMaxNonDetBits > nonDetChoiceBits {
					nonDetChoiceBits = frame.branchMaxNonDetBits
				}
				unanchoredVarRepeatCharged = frame.branchAnyUnanchoredCharged || unanchoredVarRepeatCharged
				anchoredOverlapPenaltyCharged = frame.branchAnyAnchoredOverlap || anchoredOverlapPenaltyCharged
				if frame.branchMaxBarrierBypass > barrierBypassCount {
					barrierBypassCount = frame.branchMaxBarrierBypass
				}
				spaceWildcardUsed = frame.branchAnySpaceWildcard || spaceWildcardUsed
				mergePreOptionalInto(&frame.branchMergedPreOptionalChoice, preOptionalChoices)
				preOptionalChoices = frame.branchMergedPreOptionalChoice
			}

			selfAmbiguous := frame.hasAlternation && hasAmbiguousAlternation(frame.branches, frame.inIgnoreCase, frame.inUnicode)
			groupHasAmbiguousAlt := frame.hasAmbiguousAlt || selfAmbiguous

			var outgoingPrev []prevEntry
			for _, bp := range frame.branchEndPrevs {
				outgoingPrev = unionPrevLists(outgoingPrev, bp)
			}

			q := readQuantifier(pattern, i+1)
			if q != nil && q.invalid {
				return false, "Unsafe regex: invalid or excessive quantifier bounds"
			}
			if q != nil && readQuantifier(pattern, q.end) != nil {
				return false, "Unsafe regex: chained quantifiers"
			}

			safeBoundedGroup := false
			if q != nil && q.isRepeating {
				if frame.isLookaround {
					return false, "Unsafe regex: quantified lookaround"
				}
				if groupHasAmbiguousAlt {
					return false, "Unsafe regex: quantified ambiguous alternation"
				}
				if frame.hasAlternation {
					hasNonASCIIBranch := frame.allChars.hasNonASCII()
					for _, br := range frame.branches {
						for j := 0; j < len(br); j++ {
							if br[j] >= 0x80 {
								hasNonASCIIBranch = true
								break
							}
						}
					}
					if hasNonASCIIBranch {
						return false, "Unsafe regex: quantified non-ASCII alternation"
					}
				}
				if frame.canMatchEmpty {
					return false, "Unsafe regex: quantified nullable group"
				}
				if frame.hasQuantifier {
					safeBoundedGroup = !q.isUnbounded &&
						q.max <= 8 &&
						!frame.hasAlternation &&
						!frame.hasNestedGroup &&
						!frame.hasOptionalQuantifier &&
						!frame.usedSpaceWildcard &&
						!frame.startCs.isEmpty() &&
						!rawPrevOverlapsCs(outgoingPrev, frame.startCs)
					if !safeBoundedGroup {
						return false, "Unsafe regex: nested quantifier in group"
					}
				}
			}

			parent.hasNestedGroup = true
			if frame.hasQuantifier || q != nil {
				parent.hasQuantifier = true
			}
			if frame.hasOptionalQuantifier || (q != nil && q.minZero) {
				parent.hasOptionalQuantifier = true
			}
			if frame.usedSpaceWildcard {
				parent.usedSpaceWildcard = true
			}
			if groupHasAmbiguousAlt {
				parent.hasAmbiguousAlt = true
			}
			if len(stack) > 1 {
				parent.curBranch += "(" + strings.Join(frame.branches, "|") + ")"
				if q != nil {
					parent.curBranch += pattern[i+1 : q.end]
				}
			}

			if frame.isLookaround {
				if q != nil && q.minZero {
					return false, "Unsafe regex: optional lookaround"
				}
				if frame.hasAlternation && (selfAmbiguous || frame.canMatchEmpty) {
					altBits := ceilLog2(len(frame.branches))
					if !chargeOptionalChoice(frame.allChars, altBits, frame.incomingPrev, parent.curAnchoredStart) {
						return false, "Unsafe regex: nondeterministic branching budget exceeded"
					}
				}
				if len(frame.lookaroundVarPrevs) > 0 {
					parent.curPrev = unionPrevLists(parent.curPrev, frame.lookaroundVarPrevs)
				}
			} else {
				if frame.hasAtoms {
					if parent.curEmpty {
						parent.startCs.unionInto(frame.startCs)
					}
					parent.hasAtoms = true
					parent.allChars.unionInto(frame.allChars)
				}
				if q != nil && q.isVariableRepeat {
					groupCs := csAll
					if frame.hasAtoms {
						groupCs = csClone(frame.allChars)
					}
					canUseStart := frame.hasAtoms &&
						!frame.canMatchEmpty &&
						!frame.hasAlternation &&
						!frame.hasNestedGroup &&
						!frame.hasOptionalQuantifier &&
						!frame.usedSpaceWildcard &&
						!frame.startCs.isEmpty() &&
						(!frame.hasQuantifier || safeBoundedGroup) &&
						!rawPrevOverlapsCs(frame.incomingPrev, frame.startCs)
					entryCs := groupCs
					if canUseStart {
						entryCs = frame.startCs
					}
					if !chargeVarRepeatInteraction(groupCs, parent.curAnchoredStart) {
						return false, "Unsafe regex: nondeterministic branching budget exceeded"
					}
					if prevOverlapsCs(frame.incomingPrev, entryCs) {
						return false, "Unsafe regex: overlapping repeated group"
					}
					if rawPrevOverlapsCs(frame.incomingPrev, entryCs) {
						if !chargeBarrierBypass(frame.incomingPrev, entryCs, parent.curAnchoredStart) {
							return false, "Unsafe regex: barrier bypass limit exceeded"
						}
					}
					var nextList []prevEntry
					if !groupCs.isEmpty() {
						nextList = []prevEntry{{cs: groupCs}}
					}
					recordLookaroundVarRepeat(nextList)
					retained := retainOverlappingPrev(frame.incomingPrev, groupCs)
					if q.minZero {
						parent.curPrev = unionPrevLists(frame.incomingPrev, nextList)
					} else {
						parent.curPrev = unionPrevLists(retained, nextList)
						if !frame.canMatchEmpty {
							parent.curEmpty = false
						}
					}
				} else {
					if frame.hasAlternation && (selfAmbiguous || frame.canMatchEmpty) {
						altBits := ceilLog2(len(frame.branches))
						if !chargeOptionalChoice(frame.allChars, altBits, frame.incomingPrev, parent.curAnchoredStart) {
							return false, "Unsafe regex: nondeterministic branching budget exceeded"
						}
					}
					mergedPrev := outgoingPrev
					if q != nil && q.minZero {
						var optCs charSet
						if frame.hasAtoms {
							optCs = frame.allChars
						}
						if !chargeOptionalChoice(optCs, 1, frame.incomingPrev, parent.curAnchoredStart) {
							return false, "Unsafe regex: nondeterministic branching budget exceeded"
						}
						mergedPrev = unionPrevLists(mergedPrev, frame.incomingPrev)
					} else {
						if frame.allBranchesAnchored {
							parent.curAnchoredStart = true
						}
						if !frame.canMatchEmpty {
							parent.curEmpty = false
						}
					}
					parent.curPrev = mergedPrev
				}
			}

			if q != nil {
				i = q.end - 1
			}
			continue
		}

		if ch == '.' {
			q := readQuantifier(pattern, i+1)
			if q != nil && q.invalid {
				return false, "Unsafe regex: invalid or excessive quantifier bounds"
			}
			dotCs := csDot
			if top.inDotAll {
				dotCs = csAll
			}
			if !consumeAtom(dotCs, q, false) {
				return false, "Unsafe regex: overlapping or nested wildcard quantifier"
			}
			endPos := i + 1
			if q != nil {
				endPos = q.end
			}
			if len(stack) > 1 {
				top.curBranch += "."
				if q != nil {
					top.curBranch += pattern[i+1 : q.end]
				}
			}
			if q != nil {
				i = q.end - 1
			}
			_ = endPos
			continue
		}

		if ch == '+' || ch == '*' || ch == '?' || ch == '{' {
			q := readQuantifier(pattern, i)
			if q != nil && q.invalid {
				return false, "Unsafe regex: invalid or excessive quantifier bounds"
			}
			if q != nil {
				top.hasQuantifier = true
				if readQuantifier(pattern, q.end) != nil {
					return false, "Unsafe regex: chained quantifiers"
				}
				if len(stack) > 1 {
					top.curBranch += pattern[i:q.end]
				}
				i = q.end - 1
				continue
			}
		}

		if ch == '^' || ch == '$' {
			aq := readQuantifier(pattern, i+1)
			if aq != nil && (aq.invalid || aq.isRepeating) {
				return false, "Unsafe regex: quantified anchor"
			}
			if len(stack) > 1 {
				top.curBranch += string(ch)
			}
			insideLook := top.isLookaround || anyLookaround()
			if !top.inMultiline && !insideLook {
				top.curPrev = nil
				if ch == '^' && top.curEmpty {
					top.curAnchoredStart = true
				}
			}
			if aq != nil {
				i = aq.end - 1
			}
			continue
		}

		litRune, litLen := utf8.DecodeRuneInString(pattern[i:])
		if len(stack) > 1 {
			top.curBranch += pattern[i : i+litLen]
		}
		litQ := readQuantifier(pattern, i+litLen)
		if litQ != nil && litQ.invalid {
			return false, "Unsafe regex: invalid or excessive quantifier bounds"
		}
		if !consumeAtom(csFromCode(litRune, top.inIgnoreCase, top.inUnicode), litQ, false) {
			return false, "Unsafe regex: overlapping literal quantifier"
		}
		if litQ != nil {
			if len(stack) > 1 {
				top.curBranch += pattern[i+litLen : litQ.end]
			}
			i = litQ.end - 1
		} else if litLen > 1 {
			i += litLen - 1
		}
	}

	if len(stack) != 1 {
		return false, "Unsafe regex: unclosed group"
	}
	return true, ""
}

func ceilLog2(n int) int {
	if n <= 2 {
		return 1
	}
	bits := 0
	v := n - 1
	for v > 0 {
		bits++
		v >>= 1
	}
	return bits
}

func isRE2EscapeLetter(c byte) bool {
	switch c {
	case 'a', 'b', 'B', 'd', 'D', 'f', 'n', 'r', 's', 'S', 't', 'v', 'w', 'W', 'x', 'p', 'P', 'A', 'z', 'Q', 'E', 'C':
		return true
	}
	return false
}

func isRegexMetaChar(c byte) bool {
	switch c {
	case '\\', '.', '+', '*', '?', '(', ')', '|', '[', ']', '{', '}', '^', '$':
		return true
	}
	return false
}

func translateJSToRE2(pattern string) (string, error) {
	var b strings.Builder
	b.Grow(len(pattern))
	inClass := false

	for i := 0; i < len(pattern); i++ {
		ch := pattern[i]
		if ch == '\\' {
			if i+1 >= len(pattern) {
				b.WriteByte(ch)
				continue
			}
			nx := pattern[i+1]
			if nx == 'u' {
				if i+2 < len(pattern) && pattern[i+2] == '{' {
					if m := uBraceRE.FindStringSubmatch(pattern[i+2:]); m != nil {
						b.WriteString(`\x{`)
						b.WriteString(m[1])
						b.WriteByte('}')
						i += 1 + len(m[0])
						continue
					}
				}
				if i+5 < len(pattern) && isHexDigit(pattern[i+2]) && isHexDigit(pattern[i+3]) && isHexDigit(pattern[i+4]) && isHexDigit(pattern[i+5]) {
					hi, _ := strconv.ParseInt(pattern[i+2:i+6], 16, 32)
					if hi >= 0xd800 && hi <= 0xdbff && i+11 < len(pattern) && pattern[i+6] == '\\' && pattern[i+7] == 'u' &&
						isHexDigit(pattern[i+8]) && isHexDigit(pattern[i+9]) && isHexDigit(pattern[i+10]) && isHexDigit(pattern[i+11]) {
						lo, _ := strconv.ParseInt(pattern[i+8:i+12], 16, 32)
						if lo >= 0xdc00 && lo <= 0xdfff {
							cp := utf16.DecodeRune(rune(hi), rune(lo))
							fmt.Fprintf(&b, `\x{%x}`, cp)
							i += 11
							continue
						}
					}
					fmt.Fprintf(&b, `\x{%s}`, pattern[i+2:i+6])
					i += 5
					continue
				}
			}
			if inClass {
				if nx == '/' || (!isRE2EscapeLetter(nx) && nx != '\\' && nx != ']' && nx != '^' && nx != '-') {
					b.WriteByte(nx)
					i++
					continue
				}
				b.WriteByte('\\')
				b.WriteByte(nx)
				i++
				continue
			}
			if !isRE2EscapeLetter(nx) && !isRegexMetaChar(nx) {
				b.WriteByte(nx)
				i++
				continue
			}
			b.WriteByte('\\')
			b.WriteByte(nx)
			i++
			continue
		}

		if ch == '[' && !inClass {
			inClass = true
			b.WriteByte(ch)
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
		if ch == ']' && inClass {
			inClass = false
			b.WriteByte(ch)
			continue
		}
		if !inClass && ch == '(' && i+1 < len(pattern) && pattern[i+1] == '?' {
			if i+2 < len(pattern) && (pattern[i+2] == '=' || pattern[i+2] == '!') {
				return "", fmt.Errorf("unsupported syntax (lookaround) in RE2: %q", pattern)
			}
			if i+3 < len(pattern) && pattern[i+2] == '<' && (pattern[i+3] == '=' || pattern[i+3] == '!') {
				return "", fmt.Errorf("unsupported syntax (lookaround) in RE2: %q", pattern)
			}
		}
		b.WriteByte(ch)
	}
	return b.String(), nil
}

func CompileUserRegex(pattern string, caseSensitive, multiline bool) (*regexp.Regexp, error) {
	flags := "u"
	if !caseSensitive {
		flags += "i"
	}
	if multiline {
		flags += "ms"
	}
	if safe, reason := IsSafeRegexWithFlags(pattern, flags); !safe {
		return nil, fmt.Errorf("%s", reason)
	}
	translated, err := translateJSToRE2(pattern)
	if err != nil {
		return nil, err
	}
	var prefix strings.Builder
	if !caseSensitive || multiline {
		prefix.WriteString("(?")
		if !caseSensitive {
			prefix.WriteByte('i')
		}
		if multiline {
			prefix.WriteString("ms")
		}
		prefix.WriteByte(')')
	}
	re, err := regexp.Compile(prefix.String() + translated)
	if err != nil {
		return nil, fmt.Errorf("invalid regex: %w", err)
	}
	return re, nil
}
