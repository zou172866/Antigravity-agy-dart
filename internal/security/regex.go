package security

import (
	"agy-dart/internal/lazyre"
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
	braceQuantRE   = lazyre.New(`^\{(\d+)(?:,(\d*))?\}`)
	uBraceRE       = lazyre.New(`^\{([0-9a-fA-F]+)\}`)
	uPropRE        = lazyre.New(`^\{([A-Za-z0-9_=]+)\}`)
	modGroupRE     = lazyre.New(`^([ims]*)(?:-([ims]*))?:`)
	modDirectiveRE = lazyre.New(`^([ims]*)(?:-([ims]*))?\)`)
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
