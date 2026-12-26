package islandwin

import (
	"math"
	"strconv"
	"unicode/utf16"
	"unicode/utf8"
)

type parsedSnapshot struct {
	ok bool

	hasStatus bool
	status    parsedStatus

	hasActiveConvID    bool
	activeConvID       string
	hasActiveConvTitle bool
	activeConvTitle    string
	activePhase        string
	hasIsBusy          bool
	isBusy             bool

	hasKeepalive bool
	keepalive    parsedKeepalive

	hasWindowTokens bool
	windowTokens    float64

	hasUsage         bool
	hasContextTokens bool
	contextTokens    float64
	hasContextPct    bool
	contextPct       float64
	hasWatermark     bool
	watermark        string
	hasTTLMaxSec     bool
	ttlMaxSec        float64
	hasTTLRemSec     bool
	ttlRemSec        float64

	hasQuota bool
	quota    parsedQuota
}

type parsedStatus struct {
	hasAlwaysOnTop bool
	alwaysOnTop    bool
	hasPrefsSeq    bool
	prefsSeq       float64
	hasFocusSeq    bool
	focusSeq       float64
	hasShowQuota   bool
	showQuota      bool
	hasHostOnly    bool
	hostOnly       bool
	hasAutoLaunch  bool
	autoLaunch     bool
	palette        string
	theme          string
	lang           string
}

type parsedKeepalive struct {
	enabled      bool
	hasUsedCount bool
	usedCount    float64
	hasMaxCount  bool
	maxCount     float64
}

type parsedQuota struct {
	isObj      bool
	available  bool
	manualOnly bool
	refreshing bool
	stale      bool
	fetchedAt  float64
	hasGemini  bool
	fiveHour   parsedQuotaBucket
	weekly     parsedQuotaBucket
}

type parsedQuotaBucket struct {
	isObj           bool
	disabled        bool
	hasRemainingPct bool
	remainingPct    float64
	resetAtMs       float64
	level           string
}

type snapParser struct {
	s     string
	pos   int
	depth int
}

func parseSnapshotDirect(raw string) (parsedSnapshot, bool) {
	var ps parsedSnapshot
	if len(raw) > maxSnapshotJSONBytes {
		return ps, false
	}
	if len(raw) >= 3 && raw[0] == 0xEF && raw[1] == 0xBB && raw[2] == 0xBF {
		raw = raw[3:]
	}
	p := snapParser{s: raw}
	p.skipWS()
	if p.pos >= len(p.s) || p.s[p.pos] != '{' {
		return ps, false
	}
	if !p.parseRoot(&ps) {
		return ps, false
	}
	p.skipWS()
	if p.pos != len(p.s) {
		return ps, false
	}
	return ps, true
}

func (p *snapParser) skipWS() {
	s := p.s
	i := p.pos
	for i < len(s) {
		switch s[i] {
		case ' ', '\t', '\r', '\n':
			i++
		default:
			p.pos = i
			return
		}
	}
	p.pos = i
}

func (p *snapParser) enter() bool {
	p.depth++
	return p.depth <= maxSnapshotJSONDepth
}

func (p *snapParser) leave() {
	p.depth--
}

func (p *snapParser) parseRoot(ps *parsedSnapshot) bool {
	if !p.enter() {
		return false
	}
	p.pos++
	p.skipWS()
	if p.pos < len(p.s) && p.s[p.pos] == '}' {
		p.pos++
		p.leave()
		return true
	}
	for {
		key, ok := p.parseKey()
		if !ok {
			return false
		}
		p.skipWS()
		if p.pos >= len(p.s) || p.s[p.pos] != ':' {
			return false
		}
		p.pos++
		p.skipWS()
		if p.pos >= len(p.s) {
			return false
		}
		if !p.parseRootField(ps, key) {
			return false
		}
		p.skipWS()
		if p.pos >= len(p.s) {
			return false
		}
		switch p.s[p.pos] {
		case ',':
			p.pos++
			p.skipWS()
			continue
		case '}':
			p.pos++
			p.leave()
			return true
		default:
			return false
		}
	}
}

func (p *snapParser) parseRootField(ps *parsedSnapshot, key string) bool {
	switch key {
	case "ok":
		b, isBool, ok := p.readBoolOrSkip()
		if !ok {
			return false
		}
		ps.ok = isBool && b
		return true
	case "status":
		if p.s[p.pos] == '{' {
			ps.status = parsedStatus{}
			ps.hasStatus = true
			return p.parseStatus(&ps.status)
		}
		ps.hasStatus = false
		return p.skipValue()
	case "activeConversationId":
		ps.hasActiveConvID = true
		str, isStr, ok := p.readStringOrSkip()
		if !ok {
			return false
		}
		if isStr {
			ps.activeConvID = str
		} else {
			ps.activeConvID = ""
		}
		return true
	case "activeConversationTitle":
		ps.hasActiveConvTitle = true
		str, isStr, ok := p.readStringOrSkip()
		if !ok {
			return false
		}
		if isStr {
			ps.activeConvTitle = str
		} else {
			ps.activeConvTitle = ""
		}
		return true
	case "activePhase":
		str, isStr, ok := p.readStringOrSkip()
		if !ok {
			return false
		}
		if isStr {
			ps.activePhase = str
		} else {
			ps.activePhase = ""
		}
		return true
	case "isBusy":
		b, isBool, ok := p.readBoolOrSkip()
		if !ok {
			return false
		}
		ps.hasIsBusy = isBool
		ps.isBusy = b
		return true
	case "keepalive":
		if p.s[p.pos] == '{' {
			ps.keepalive = parsedKeepalive{}
			ps.hasKeepalive = true
			return p.parseKeepalive(&ps.keepalive)
		}
		ps.hasKeepalive = false
		return p.skipValue()
	case "windowTokens":
		f, isNum, ok := p.readNumberOrSkip()
		if !ok {
			return false
		}
		ps.hasWindowTokens = isNum
		ps.windowTokens = f
		return true
	case "hasUsage":
		b, isBool, ok := p.readBoolOrSkip()
		if !ok {
			return false
		}
		ps.hasUsage = isBool && b
		return true
	case "contextTokens":
		f, isNum, ok := p.readNumberOrSkip()
		if !ok {
			return false
		}
		ps.hasContextTokens = isNum
		ps.contextTokens = f
		return true
	case "contextPct":
		f, isNum, ok := p.readNumberOrSkip()
		if !ok {
			return false
		}
		ps.hasContextPct = isNum
		ps.contextPct = f
		return true
	case "watermark":
		str, isStr, ok := p.readStringOrSkip()
		if !ok {
			return false
		}
		ps.hasWatermark = isStr
		ps.watermark = str
		return true
	case "ttlMaxSec":
		f, isNum, ok := p.readNumberOrSkip()
		if !ok {
			return false
		}
		ps.hasTTLMaxSec = isNum
		ps.ttlMaxSec = f
		return true
	case "ttlRemainingSec":
		f, isNum, ok := p.readNumberOrSkip()
		if !ok {
			return false
		}
		ps.hasTTLRemSec = isNum
		ps.ttlRemSec = f
		return true
	case "quota":
		ps.hasQuota = true
		ps.quota = parsedQuota{}
		if p.s[p.pos] == '{' {
			ps.quota.isObj = true
			return p.parseQuota(&ps.quota)
		}
		return p.skipValue()
	default:
		return p.skipValue()
	}
}

func (p *snapParser) parseStatus(st *parsedStatus) bool {
	if !p.enter() {
		return false
	}
	p.pos++
	p.skipWS()
	if p.pos < len(p.s) && p.s[p.pos] == '}' {
		p.pos++
		p.leave()
		return true
	}
	for {
		key, ok := p.parseKey()
		if !ok {
			return false
		}
		p.skipWS()
		if p.pos >= len(p.s) || p.s[p.pos] != ':' {
			return false
		}
		p.pos++
		p.skipWS()
		if p.pos >= len(p.s) {
			return false
		}
		switch key {
		case "alwaysOnTop":
			b, isBool, ok := p.readBoolOrSkip()
			if !ok {
				return false
			}
			st.hasAlwaysOnTop = isBool
			st.alwaysOnTop = b
		case "prefsSeq":
			f, isNum, ok := p.readNumberOrSkip()
			if !ok {
				return false
			}
			st.hasPrefsSeq = isNum
			st.prefsSeq = f
		case "focusSeq":
			f, isNum, ok := p.readNumberOrSkip()
			if !ok {
				return false
			}
			st.hasFocusSeq = isNum
			st.focusSeq = f
		case "showQuota":
			b, isBool, ok := p.readBoolOrSkip()
			if !ok {
				return false
			}
			st.hasShowQuota = isBool
			st.showQuota = b
		case "hostOnly":
			b, isBool, ok := p.readBoolOrSkip()
			if !ok {
				return false
			}
			st.hasHostOnly = isBool
			st.hostOnly = b
		case "autoLaunch":
			b, isBool, ok := p.readBoolOrSkip()
			if !ok {
				return false
			}
			st.hasAutoLaunch = isBool
			st.autoLaunch = b
		case "palette":
			str, isStr, ok := p.readStringOrSkip()
			if !ok {
				return false
			}
			if isStr {
				st.palette = str
			} else {
				st.palette = ""
			}
		case "theme":
			str, isStr, ok := p.readStringOrSkip()
			if !ok {
				return false
			}
			if isStr {
				st.theme = str
			} else {
				st.theme = ""
			}
		case "lang":
			str, isStr, ok := p.readStringOrSkip()
			if !ok {
				return false
			}
			if isStr {
				st.lang = str
			} else {
				st.lang = ""
			}
		default:
			if !p.skipValue() {
				return false
			}
		}
		p.skipWS()
		if p.pos >= len(p.s) {
			return false
		}
		switch p.s[p.pos] {
		case ',':
			p.pos++
			p.skipWS()
			continue
		case '}':
			p.pos++
			p.leave()
			return true
		default:
			return false
		}
	}
}

func (p *snapParser) parseKeepalive(ka *parsedKeepalive) bool {
	if !p.enter() {
		return false
	}
	p.pos++
	p.skipWS()
	if p.pos < len(p.s) && p.s[p.pos] == '}' {
		p.pos++
		p.leave()
		return true
	}
	for {
		key, ok := p.parseKey()
		if !ok {
			return false
		}
		p.skipWS()
		if p.pos >= len(p.s) || p.s[p.pos] != ':' {
			return false
		}
		p.pos++
		p.skipWS()
		if p.pos >= len(p.s) {
			return false
		}
		switch key {
		case "enabled":
			b, isBool, ok := p.readBoolOrSkip()
			if !ok {
				return false
			}
			ka.enabled = isBool && b
		case "usedCount":
			f, isNum, ok := p.readNumberOrSkip()
			if !ok {
				return false
			}
			ka.hasUsedCount = isNum
			ka.usedCount = f
		case "maxCount":
			f, isNum, ok := p.readNumberOrSkip()
			if !ok {
				return false
			}
			ka.hasMaxCount = isNum
			ka.maxCount = f
		default:
			if !p.skipValue() {
				return false
			}
		}
		p.skipWS()
		if p.pos >= len(p.s) {
			return false
		}
		switch p.s[p.pos] {
		case ',':
			p.pos++
			p.skipWS()
			continue
		case '}':
			p.pos++
			p.leave()
			return true
		default:
			return false
		}
	}
}

func (p *snapParser) parseQuota(q *parsedQuota) bool {
	if !p.enter() {
		return false
	}
	p.pos++
	p.skipWS()
	if p.pos < len(p.s) && p.s[p.pos] == '}' {
		p.pos++
		p.leave()
		return true
	}
	for {
		key, ok := p.parseKey()
		if !ok {
			return false
		}
		p.skipWS()
		if p.pos >= len(p.s) || p.s[p.pos] != ':' {
			return false
		}
		p.pos++
		p.skipWS()
		if p.pos >= len(p.s) {
			return false
		}
		switch key {
		case "available":
			b, isBool, ok := p.readBoolOrSkip()
			if !ok {
				return false
			}
			q.available = isBool && b
		case "manualOnly":
			b, isBool, ok := p.readBoolOrSkip()
			if !ok {
				return false
			}
			q.manualOnly = isBool && b
		case "refreshing":
			b, isBool, ok := p.readBoolOrSkip()
			if !ok {
				return false
			}
			q.refreshing = isBool && b
		case "stale":
			b, isBool, ok := p.readBoolOrSkip()
			if !ok {
				return false
			}
			q.stale = isBool && b
		case "fetchedAt":
			f, isNum, ok := p.readNumberOrSkip()
			if !ok {
				return false
			}
			if isNum {
				q.fetchedAt = f
			} else {
				q.fetchedAt = 0
			}
		case "gemini":
			q.fiveHour = parsedQuotaBucket{}
			q.weekly = parsedQuotaBucket{}
			if p.s[p.pos] == '{' {
				q.hasGemini = true
				if !p.parseGemini(q) {
					return false
				}
			} else {
				q.hasGemini = false
				if !p.skipValue() {
					return false
				}
			}
		default:
			if !p.skipValue() {
				return false
			}
		}
		p.skipWS()
		if p.pos >= len(p.s) {
			return false
		}
		switch p.s[p.pos] {
		case ',':
			p.pos++
			p.skipWS()
			continue
		case '}':
			p.pos++
			p.leave()
			return true
		default:
			return false
		}
	}
}

func (p *snapParser) parseGemini(q *parsedQuota) bool {
	if !p.enter() {
		return false
	}
	p.pos++
	p.skipWS()
	if p.pos < len(p.s) && p.s[p.pos] == '}' {
		p.pos++
		p.leave()
		return true
	}
	for {
		key, ok := p.parseKey()
		if !ok {
			return false
		}
		p.skipWS()
		if p.pos >= len(p.s) || p.s[p.pos] != ':' {
			return false
		}
		p.pos++
		p.skipWS()
		if p.pos >= len(p.s) {
			return false
		}
		switch key {
		case "fiveHour":
			q.fiveHour = parsedQuotaBucket{}
			if p.s[p.pos] == '{' {
				q.fiveHour.isObj = true
				if !p.parseQuotaBucket(&q.fiveHour) {
					return false
				}
			} else if !p.skipValue() {
				return false
			}
		case "weekly":
			q.weekly = parsedQuotaBucket{}
			if p.s[p.pos] == '{' {
				q.weekly.isObj = true
				if !p.parseQuotaBucket(&q.weekly) {
					return false
				}
			} else if !p.skipValue() {
				return false
			}
		default:
			if !p.skipValue() {
				return false
			}
		}
		p.skipWS()
		if p.pos >= len(p.s) {
			return false
		}
		switch p.s[p.pos] {
		case ',':
			p.pos++
			p.skipWS()
			continue
		case '}':
			p.pos++
			p.leave()
			return true
		default:
			return false
		}
	}
}

func (p *snapParser) parseQuotaBucket(b *parsedQuotaBucket) bool {
	if !p.enter() {
		return false
	}
	p.pos++
	p.skipWS()
	if p.pos < len(p.s) && p.s[p.pos] == '}' {
		p.pos++
		p.leave()
		return true
	}
	for {
		key, ok := p.parseKey()
		if !ok {
			return false
		}
		p.skipWS()
		if p.pos >= len(p.s) || p.s[p.pos] != ':' {
			return false
		}
		p.pos++
		p.skipWS()
		if p.pos >= len(p.s) {
			return false
		}
		switch key {
		case "disabled":
			val, isBool, ok := p.readBoolOrSkip()
			if !ok {
				return false
			}
			b.disabled = isBool && val
		case "remainingPct":
			f, isNum, ok := p.readNumberOrSkip()
			if !ok {
				return false
			}
			b.hasRemainingPct = isNum
			b.remainingPct = f
		case "resetAtMs":
			f, isNum, ok := p.readNumberOrSkip()
			if !ok {
				return false
			}
			if isNum {
				b.resetAtMs = f
			} else {
				b.resetAtMs = 0
			}
		case "level":
			str, isStr, ok := p.readStringOrSkip()
			if !ok {
				return false
			}
			if isStr {
				b.level = str
			} else {
				b.level = ""
			}
		default:
			if !p.skipValue() {
				return false
			}
		}
		p.skipWS()
		if p.pos >= len(p.s) {
			return false
		}
		switch p.s[p.pos] {
		case ',':
			p.pos++
			p.skipWS()
			continue
		case '}':
			p.pos++
			p.leave()
			return true
		default:
			return false
		}
	}
}

func (p *snapParser) parseKey() (string, bool) {
	p.skipWS()
	return p.parseString()
}

func (p *snapParser) readBoolOrSkip() (val bool, isBool bool, ok bool) {
	switch p.s[p.pos] {
	case 't':
		if p.pos+4 <= len(p.s) && p.s[p.pos:p.pos+4] == "true" {
			p.pos += 4
			return true, true, true
		}
		return false, false, false
	case 'f':
		if p.pos+5 <= len(p.s) && p.s[p.pos:p.pos+5] == "false" {
			p.pos += 5
			return false, true, true
		}
		return false, false, false
	default:
		return false, false, p.skipValue()
	}
}

func (p *snapParser) readStringOrSkip() (val string, isStr bool, ok bool) {
	if p.s[p.pos] == '"' {
		str, ok := p.parseString()
		return str, ok, ok
	}
	return "", false, p.skipValue()
}

func (p *snapParser) readNumberOrSkip() (val float64, isNum bool, ok bool) {
	c := p.s[p.pos]
	if c == '-' || (c >= '0' && c <= '9') {
		f, ok := p.parseNumber()
		return f, ok, ok
	}
	return 0, false, p.skipValue()
}

func (p *snapParser) parseString() (string, bool) {
	s := p.s
	if p.pos >= len(s) || s[p.pos] != '"' {
		return "", false
	}
	start := p.pos + 1
	i := start
	hasEscape := false
	hasHighByte := false
	for i < len(s) {
		c := s[i]
		if c == '"' {
			p.pos = i + 1
			if !hasEscape && (!hasHighByte || utf8.ValidString(s[start:i])) {
				return s[start:i], true
			}
			return unescapeJSONString(s, start, i)
		}
		if c == '\\' {
			hasEscape = true
			i++
			if i >= len(s) {
				return "", false
			}
			if !skipValidEscape(s, &i) {
				return "", false
			}
			continue
		}
		if c < 0x20 {
			return "", false
		}
		if c >= 0x80 {
			hasHighByte = true
		}
		i++
	}
	return "", false
}

func skipValidEscape(s string, i *int) bool {
	c := s[*i]
	switch c {
	case '"', '\\', '/', 'b', 'f', 'n', 'r', 't':
		*i++
		return true
	case 'u':
		if *i+5 > len(s) {
			return false
		}
		for k := 1; k <= 4; k++ {
			if !isHexDigit(s[*i+k]) {
				return false
			}
		}
		*i += 5
		return true
	default:
		return false
	}
}

func isHexDigit(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'a' && b <= 'f') || (b >= 'A' && b <= 'F')
}

func parseHex4(s string, off int) rune {
	var v rune
	for k := 0; k < 4; k++ {
		b := s[off+k]
		var d rune
		switch {
		case b >= '0' && b <= '9':
			d = rune(b - '0')
		case b >= 'a' && b <= 'f':
			d = rune(b-'a') + 10
		default:
			d = rune(b-'A') + 10
		}
		v = (v << 4) | d
	}
	return v
}

func unescapeJSONString(s string, start, end int) (string, bool) {
	var stack [128]byte
	var buf []byte
	useStack := end-start <= len(stack)
	if useStack {
		buf = stack[:0]
	} else {
		buf = make([]byte, 0, end-start)
	}
	var utf8Tmp [utf8.UTFMax]byte

	appendBytes := func(b ...byte) {
		buf = append(buf, b...)
	}
	appendRune := func(r rune) {
		n := utf8.EncodeRune(utf8Tmp[:], r)
		buf = append(buf, utf8Tmp[:n]...)
	}

	for i := start; i < end; {
		c := s[i]
		if c == '\\' {
			i++
			switch s[i] {
			case '"':
				appendBytes('"')
				i++
			case '\\':
				appendBytes('\\')
				i++
			case '/':
				appendBytes('/')
				i++
			case 'b':
				appendBytes('\b')
				i++
			case 'f':
				appendBytes('\f')
				i++
			case 'n':
				appendBytes('\n')
				i++
			case 'r':
				appendBytes('\r')
				i++
			case 't':
				appendBytes('\t')
				i++
			case 'u':
				r1 := parseHex4(s, i+1)
				i += 5
				if utf16.IsSurrogate(r1) {
					if r1 <= 0xDBFF && i+6 <= end && s[i] == '\\' && s[i+1] == 'u' {
						r2 := parseHex4(s, i+2)
						if decoded := utf16.DecodeRune(r1, r2); decoded != utf8.RuneError {
							appendRune(decoded)
							i += 6
							continue
						}
					}
					appendRune(utf8.RuneError)
					continue
				}
				appendRune(r1)
			default:
				return "", false
			}
			continue
		}
		if c < 0x80 {
			appendBytes(c)
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:end])
		if r == utf8.RuneError && size == 1 {
			appendRune(utf8.RuneError)
		} else {
			buf = append(buf, s[i:i+size]...)
		}
		i += size
	}
	return string(buf), true
}

func (p *snapParser) scanNumber() (start, end int, isSimpleInt bool, neg bool, ok bool) {
	s := p.s
	start = p.pos
	i := start
	if i >= len(s) {
		return 0, 0, false, false, false
	}
	if s[i] == '-' {
		neg = true
		i++
		if i >= len(s) {
			return 0, 0, false, false, false
		}
	}
	if s[i] == '0' {
		i++
		if i < len(s) && s[i] >= '0' && s[i] <= '9' {
			return 0, 0, false, false, false
		}
	} else if s[i] >= '1' && s[i] <= '9' {
		i++
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
	} else {
		return 0, 0, false, false, false
	}
	simple := true
	if i < len(s) && s[i] == '.' {
		simple = false
		i++
		if i >= len(s) || s[i] < '0' || s[i] > '9' {
			return 0, 0, false, false, false
		}
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
	}
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		simple = false
		i++
		if i < len(s) && (s[i] == '+' || s[i] == '-') {
			i++
		}
		if i >= len(s) || s[i] < '0' || s[i] > '9' {
			return 0, 0, false, false, false
		}
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
	}
	p.pos = i
	return start, i, simple, neg, true
}

func (p *snapParser) parseNumber() (float64, bool) {
	start, end, simple, neg, ok := p.scanNumber()
	if !ok {
		return 0, false
	}
	numStr := p.s[start:end]
	if simple {
		dStart := start
		if neg {
			dStart++
		}
		digits := end - dStart
		// Up to 15 decimal digits are always represented exactly in IEEE 754 float64.
		if digits <= 15 {
			var u uint64
			for i := dStart; i < end; i++ {
				u = u*10 + uint64(p.s[i]-'0')
			}
			f := float64(u)
			if neg {
				f = -f
			}
			return f, true
		}
	}
	f, err := strconv.ParseFloat(numStr, 64)
	if err != nil || math.IsInf(f, 0) || math.IsNaN(f) {
		return 0, false
	}
	return f, true
}

func (p *snapParser) skipValue() bool {
	if p.pos >= len(p.s) {
		return false
	}
	switch p.s[p.pos] {
	case '"':
		return p.skipString()
	case '{':
		return p.skipObject()
	case '[':
		return p.skipArray()
	case 't':
		if p.pos+4 <= len(p.s) && p.s[p.pos:p.pos+4] == "true" {
			p.pos += 4
			return true
		}
		return false
	case 'f':
		if p.pos+5 <= len(p.s) && p.s[p.pos:p.pos+5] == "false" {
			p.pos += 5
			return true
		}
		return false
	case 'n':
		if p.pos+4 <= len(p.s) && p.s[p.pos:p.pos+4] == "null" {
			p.pos += 4
			return true
		}
		return false
	case '-', '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
		_, _, _, _, ok := p.scanNumber()
		return ok
	default:
		return false
	}
}

func (p *snapParser) skipString() bool {
	s := p.s
	if p.pos >= len(s) || s[p.pos] != '"' {
		return false
	}
	i := p.pos + 1
	for i < len(s) {
		c := s[i]
		if c == '"' {
			p.pos = i + 1
			return true
		}
		if c == '\\' {
			i++
			if i >= len(s) || !skipValidEscape(s, &i) {
				return false
			}
			continue
		}
		if c < 0x20 {
			return false
		}
		i++
	}
	return false
}

func (p *snapParser) skipObject() bool {
	if !p.enter() {
		return false
	}
	p.pos++
	p.skipWS()
	if p.pos < len(p.s) && p.s[p.pos] == '}' {
		p.pos++
		p.leave()
		return true
	}
	for {
		p.skipWS()
		if !p.skipString() {
			return false
		}
		p.skipWS()
		if p.pos >= len(p.s) || p.s[p.pos] != ':' {
			return false
		}
		p.pos++
		p.skipWS()
		if !p.skipValue() {
			return false
		}
		p.skipWS()
		if p.pos >= len(p.s) {
			return false
		}
		switch p.s[p.pos] {
		case ',':
			p.pos++
			continue
		case '}':
			p.pos++
			p.leave()
			return true
		default:
			return false
		}
	}
}

func (p *snapParser) skipArray() bool {
	if !p.enter() {
		return false
	}
	p.pos++
	p.skipWS()
	if p.pos < len(p.s) && p.s[p.pos] == ']' {
		p.pos++
		p.leave()
		return true
	}
	for {
		p.skipWS()
		if !p.skipValue() {
			return false
		}
		p.skipWS()
		if p.pos >= len(p.s) {
			return false
		}
		switch p.s[p.pos] {
		case ',':
			p.pos++
			continue
		case ']':
			p.pos++
			p.leave()
			return true
		default:
			return false
		}
	}
}

func applyParsedSnapshot(s *IslandState, ps *parsedSnapshot, nowMs int64) SnapshotApplyOutcome {
	var out SnapshotApplyOutcome
	if !ps.ok {
		return out
	}

	out.Applied = true
	s.ConsecutiveErrors = 0

	if ps.hasStatus {
		s.applyParsedStatusPrefs(&ps.status, &out)
	}

	prevWatermark := s.Watermark
	prevKeepUsed := s.KeepaliveUsed
	prevTargetConv := s.ResolveTargetConvID()
	prevTitle := s.ActiveConvTitle

	snapConvID := ""
	if ps.hasActiveConvID && ps.activeConvID != "" {
		snapConvID = trimASCII(ps.activeConvID)
	}
	if ps.hasActiveConvID && s.AutoFollow {
		if IsValidTargetConvID(snapConvID) {
			s.ActiveConvID = snapConvID
		} else {
			s.ActiveConvID = ""
		}
	}
	if ps.hasActiveConvID && s.AutoFollow && s.ActiveConvID == "" {
		s.ActiveConvTitle = ""
	} else if ps.hasActiveConvTitle {
		if s.AutoFollow || s.LockedConvID == "" || snapConvID == s.LockedConvID {
			s.ActiveConvTitle = trimASCII(ps.activeConvTitle)
		}
	}
	out.TargetConvChanged = s.ResolveTargetConvID() != prevTargetConv
	out.TitleChanged = s.ActiveConvTitle != prevTitle
	if ps.activePhase != "" {
		s.ActivePhase = ps.activePhase
	}
	if ps.hasIsBusy {
		s.IsBusy = ps.isBusy
	} else {
		s.IsBusy = isBusyPhase(s.ActivePhase)
	}

	if ps.hasKeepalive {
		s.KeepaliveOn = ps.keepalive.enabled
		if ps.keepalive.hasUsedCount {
			s.KeepaliveUsed = int(int32(int64(ps.keepalive.usedCount)))
		} else {
			s.KeepaliveUsed = 0
		}
		maxC := 1
		if ps.keepalive.hasMaxCount {
			maxC = int(int32(int64(ps.keepalive.maxCount)))
		}
		s.KeepaliveMax = min(max(maxC, 1), 20)
	}

	winTok := 200000
	if ps.hasWindowTokens && clampFloatToInt(ps.windowTokens, 0, math.MaxInt32) > 0 {
		winTok = clampFloatToInt(ps.windowTokens, 1, math.MaxInt32)
	}
	s.WindowTokens = winTok

	if ps.hasUsage {
		s.HasUsage = true
		if ps.hasContextTokens {
			s.ContextTokens = clampFloatToInt(ps.contextTokens, 0, math.MaxInt32)
		} else {
			s.ContextTokens = 0
		}
		if ps.hasContextPct {
			s.ContextPct = clampFloatToInt(ps.contextPct, 0, 100)
		} else {
			s.ContextPct = 0
		}
		if ps.hasWatermark {
			s.Watermark = normalizeWatermark(ps.watermark)
		} else {
			s.Watermark = "ok"
		}
		s.TTLMax = 300
		if ps.hasTTLMaxSec && clampFloatToInt(ps.ttlMaxSec, 0, math.MaxInt32) >= 30 {
			s.TTLMax = clampFloatToInt(ps.ttlMaxSec, 30, math.MaxInt32)
		}
		if ps.hasTTLRemSec && ps.ttlRemSec >= 0 {
			s.TTLRem = clampFloatToInt(ps.ttlRemSec, 0, math.MaxInt32)
			s.TTLSyncedAtMs = nowMs
		} else {
			s.TTLRem = -1
		}
	} else {
		s.HasUsage = false
		s.ContextTokens = 0
		s.ContextPct = 0
		s.Watermark = "ok"
		s.TTLRem = -1
	}

	if ps.hasQuota {
		s.applyParsedQuota(&ps.quota)
	}

	if s.HasGaugeRendered && !s.HostHidden {
		if watermarkRank(s.Watermark) > watermarkRank(prevWatermark) {
			out.NudgeImpulse = 260.0
			if s.Expanded {
				out.NudgeImpulse = 170.0
			}
		} else if s.KeepaliveUsed > prevKeepUsed {
			out.NudgeImpulse = 220.0
			if s.Expanded {
				out.NudgeImpulse = 140.0
			}
		}
	}
	return out
}

func (s *IslandState) applyParsedStatusPrefs(st *parsedStatus, out *SnapshotApplyOutcome) {
	if st.hasAlwaysOnTop && s.Topmost != st.alwaysOnTop {
		s.Topmost = st.alwaysOnTop
		out.TopmostChanged = true
	}

	if st.hasPrefsSeq {
		pSeq := int64(st.prefsSeq)
		newer := s.LastPrefsSeq >= 0 && pSeq > s.LastPrefsSeq
		canSync := func(p *SingleFlightBoolPersist) bool {
			return !p.HasPendingOrInFlight() && ((s.LastPrefsSeq < 0 && !p.LocalTouched) || newer)
		}
		if st.hasShowQuota && canSync(&s.ShowQuotaPersist) && s.ShowQuota != st.showQuota {
			s.ShowQuota = st.showQuota
			out.ShowQuotaChanged = true
		}
		if st.hasHostOnly && canSync(&s.HostOnlyPersist) && s.HostOnly != st.hostOnly {
			s.HostOnly = st.hostOnly
			out.HostOnlyChanged = true
		}
		if st.hasAutoLaunch && canSync(&s.AutoLaunchPersist) && s.AutoLaunch != st.autoLaunch {
			s.AutoLaunch = st.autoLaunch
			out.AutoLaunchChanged = true
		}

		if newer {
			cur := s.CurrentTheme()
			sPal := cur.Palette
			if st.palette != "" {
				sPal = toLowerASCII(trimASCII(st.palette))
			}
			sThm := cur.Theme
			if st.theme != "" {
				sThm = toLowerASCII(trimASCII(st.theme))
			}
			if k := sPal + ":" + sThm; HasThemeKey(k) && s.ThemeKey != k {
				s.ThemeKey = k
				out.ThemeChanged = true
			}
			if st.lang != "" {
				sLang := toLowerASCII(trimASCII(st.lang))
				if (sLang == "zh" || sLang == "en") && s.Lang != sLang {
					s.Lang = sLang
					out.LangChanged = true
				}
			}
		}
		if pSeq > s.LastPrefsSeq {
			s.LastPrefsSeq = pSeq
		}
	}

	if st.hasFocusSeq {
		fSeq := int64(st.focusSeq)
		if s.LastFocusSeq >= 0 && fSeq > s.LastFocusSeq {
			out.FocusRequested = true
		}
		if fSeq > s.LastFocusSeq {
			s.LastFocusSeq = fSeq
		}
	}
}

func (s *IslandState) applyParsedQuota(q *parsedQuota) {
	if q.isObj && q.available && q.hasGemini {
		s.QuotaAvailable = true
		s.QuotaManualOnly = q.manualOnly
		s.QuotaRefreshing = q.refreshing
		s.QuotaStale = q.stale
		s.QuotaFetchedAt = int64(q.fetchedAt)
		s.Quota5hPct, s.Quota5hResetAtMs, s.Quota5hLevel = parsedQuotaBucketValue(&q.fiveHour)
		s.QuotaWkPct, s.QuotaWkResetAtMs, s.QuotaWkLevel = parsedQuotaBucketValue(&q.weekly)
		return
	}
	s.QuotaAvailable = false
	s.QuotaManualOnly = q.isObj && q.manualOnly
	s.QuotaRefreshing = q.isObj && q.refreshing
	s.QuotaStale = false
	s.QuotaFetchedAt = 0
	s.Quota5hPct, s.Quota5hResetAtMs, s.Quota5hLevel = -1, 0, "ok"
	s.QuotaWkPct, s.QuotaWkResetAtMs, s.QuotaWkLevel = -1, 0, "ok"
}

func parsedQuotaBucketValue(b *parsedQuotaBucket) (pct int, resetAtMs int64, level string) {
	if !b.isObj || b.disabled || !b.hasRemainingPct {
		return -1, 0, "ok"
	}
	pct = clampFloatToInt(math.Round(b.remainingPct), 0, 100)
	resetAtMs = int64(b.resetAtMs)
	level = normalizeWatermark(b.level)
	return pct, resetAtMs, level
}
