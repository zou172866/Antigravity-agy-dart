package islandwin

import (
	"strconv"
	"unicode/utf16"
	"unicode/utf8"
)

type parsedQuotaBucket struct {
	valid           bool
	disabled        bool
	hasRemainingPct bool
	remainingPct    float64
	resetAtMs       float64
	hasLevel        bool
	level           string
}

type parsedQuota struct {
	valid      bool
	available  bool
	refreshing bool
	stale      bool
	fetchedAt  float64
	gemValid   bool
	fiveHour   parsedQuotaBucket
	weekly     parsedQuotaBucket
}

type parsedKeepalive struct {
	valid       bool
	enabled     bool
	usedCount   float64
	hasMaxCount bool
	maxCount    float64
}

type parsedStatus struct {
	valid          bool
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
	paletteOK      bool
	palette        string
	themeOK        bool
	theme          string
	langOK         bool
	lang           string
}

type parsedSnapshot struct {
	ok                 bool
	status             parsedStatus
	hasActiveConvID    bool
	activeConvID       string
	hasActiveConvTitle bool
	activeConvTitle    string
	activePhaseOK      bool
	activePhase        string
	hasIsBusy          bool
	isBusy             bool
	keepalive          parsedKeepalive
	windowTokens       float64
	hasUsage           bool
	contextTokens      float64
	contextPct         float64
	watermarkOK        bool
	watermark          string
	ttlMaxSec          float64
	hasTTLRemainingSec bool
	ttlRemainingSec    float64
	hasQuota           bool
	quota              parsedQuota
}

type snapshotParser struct {
	raw     string
	pos     int
	depth   int
	scratch [128]byte
}

func parseSnapshotDirect(raw string) (parsedSnapshot, bool) {
	var out parsedSnapshot
	if len(raw) > maxSnapshotJSONBytes {
		return out, false
	}
	if len(raw) >= 3 && raw[0] == 0xEF && raw[1] == 0xBB && raw[2] == 0xBF {
		raw = raw[3:]
	}
	p := snapshotParser{raw: raw}
	p.skipWS()
	if p.pos >= len(p.raw) || p.raw[p.pos] != '{' {
		return out, false
	}
	ok := p.parseObject(func(key string) bool {
		switch key {
		case "ok":
			b, valid, ok := p.readBoolField()
			out.ok = valid && b
			return ok
		case "status":
			out.status = parsedStatus{}
			return p.parseStatus(&out.status)
		case "activeConversationId":
			out.hasActiveConvID = true
			s, valid, ok := p.readStringField()
			if valid {
				out.activeConvID = s
			} else {
				out.activeConvID = ""
			}
			return ok
		case "activeConversationTitle":
			out.hasActiveConvTitle = true
			s, valid, ok := p.readStringField()
			if valid {
				out.activeConvTitle = s
			} else {
				out.activeConvTitle = ""
			}
			return ok
		case "activePhase":
			s, valid, ok := p.readStringField()
			out.activePhaseOK = valid
			out.activePhase = s
			return ok
		case "isBusy":
			b, valid, ok := p.readBoolField()
			out.hasIsBusy = valid
			out.isBusy = b
			return ok
		case "keepalive":
			out.keepalive = parsedKeepalive{}
			return p.parseKeepalive(&out.keepalive)
		case "windowTokens":
			f, valid, ok := p.readNumberField()
			if valid {
				out.windowTokens = f
			} else {
				out.windowTokens = 0
			}
			return ok
		case "hasUsage":
			b, valid, ok := p.readBoolField()
			out.hasUsage = valid && b
			return ok
		case "contextTokens":
			f, valid, ok := p.readNumberField()
			if valid {
				out.contextTokens = f
			} else {
				out.contextTokens = 0
			}
			return ok
		case "contextPct":
			f, valid, ok := p.readNumberField()
			if valid {
				out.contextPct = f
			} else {
				out.contextPct = 0
			}
			return ok
		case "watermark":
			s, valid, ok := p.readStringField()
			out.watermarkOK = valid
			out.watermark = s
			return ok
		case "ttlMaxSec":
			f, valid, ok := p.readNumberField()
			if valid {
				out.ttlMaxSec = f
			} else {
				out.ttlMaxSec = 0
			}
			return ok
		case "ttlRemainingSec":
			f, valid, ok := p.readNumberField()
			out.hasTTLRemainingSec = valid
			out.ttlRemainingSec = f
			return ok
		case "quota":
			out.hasQuota = true
			out.quota = parsedQuota{}
			return p.parseQuota(&out.quota)
		default:
			return p.skipValue()
		}
	})
	if !ok {
		return parsedSnapshot{}, false
	}
	p.skipWS()
	if p.pos != len(p.raw) {
		return parsedSnapshot{}, false
	}
	return out, true
}

func (p *snapshotParser) parseStatus(st *parsedStatus) bool {
	p.skipWS()
	if p.pos >= len(p.raw) {
		return false
	}
	if p.raw[p.pos] != '{' {
		return p.skipValue()
	}
	st.valid = true
	return p.parseObject(func(key string) bool {
		switch key {
		case "alwaysOnTop":
			b, valid, ok := p.readBoolField()
			st.hasAlwaysOnTop = valid
			st.alwaysOnTop = b
			return ok
		case "prefsSeq":
			f, valid, ok := p.readNumberField()
			st.hasPrefsSeq = valid
			st.prefsSeq = f
			return ok
		case "focusSeq":
			f, valid, ok := p.readNumberField()
			st.hasFocusSeq = valid
			st.focusSeq = f
			return ok
		case "showQuota":
			b, valid, ok := p.readBoolField()
			st.hasShowQuota = valid
			st.showQuota = b
			return ok
		case "hostOnly":
			b, valid, ok := p.readBoolField()
			st.hasHostOnly = valid
			st.hostOnly = b
			return ok
		case "autoLaunch":
			b, valid, ok := p.readBoolField()
			st.hasAutoLaunch = valid
			st.autoLaunch = b
			return ok
		case "palette":
			s, valid, ok := p.readStringField()
			st.paletteOK = valid
			st.palette = s
			return ok
		case "theme":
			s, valid, ok := p.readStringField()
			st.themeOK = valid
			st.theme = s
			return ok
		case "lang":
			s, valid, ok := p.readStringField()
			st.langOK = valid
			st.lang = s
			return ok
		default:
			return p.skipValue()
		}
	})
}

func (p *snapshotParser) parseKeepalive(ka *parsedKeepalive) bool {
	p.skipWS()
	if p.pos >= len(p.raw) {
		return false
	}
	if p.raw[p.pos] != '{' {
		return p.skipValue()
	}
	ka.valid = true
	return p.parseObject(func(key string) bool {
		switch key {
		case "enabled":
			b, valid, ok := p.readBoolField()
			ka.enabled = valid && b
			return ok
		case "usedCount":
			f, valid, ok := p.readNumberField()
			if valid {
				ka.usedCount = f
			} else {
				ka.usedCount = 0
			}
			return ok
		case "maxCount":
			f, valid, ok := p.readNumberField()
			ka.hasMaxCount = valid
			ka.maxCount = f
			return ok
		default:
			return p.skipValue()
		}
	})
}

func (p *snapshotParser) parseQuota(q *parsedQuota) bool {
	p.skipWS()
	if p.pos >= len(p.raw) {
		return false
	}
	if p.raw[p.pos] != '{' {
		return p.skipValue()
	}
	q.valid = true
	return p.parseObject(func(key string) bool {
		switch key {
		case "available":
			b, valid, ok := p.readBoolField()
			q.available = valid && b
			return ok
		case "refreshing":
			b, valid, ok := p.readBoolField()
			q.refreshing = valid && b
			return ok
		case "stale":
			b, valid, ok := p.readBoolField()
			q.stale = valid && b
			return ok
		case "fetchedAt":
			f, valid, ok := p.readNumberField()
			if valid {
				q.fetchedAt = f
			} else {
				q.fetchedAt = 0
			}
			return ok
		case "gemini":
			q.gemValid = false
			q.fiveHour = parsedQuotaBucket{}
			q.weekly = parsedQuotaBucket{}
			return p.parseGemini(q)
		default:
			return p.skipValue()
		}
	})
}

func (p *snapshotParser) parseGemini(q *parsedQuota) bool {
	p.skipWS()
	if p.pos >= len(p.raw) {
		return false
	}
	if p.raw[p.pos] != '{' {
		return p.skipValue()
	}
	q.gemValid = true
	return p.parseObject(func(key string) bool {
		switch key {
		case "fiveHour":
			q.fiveHour = parsedQuotaBucket{}
			return p.parseQuotaBucket(&q.fiveHour)
		case "weekly":
			q.weekly = parsedQuotaBucket{}
			return p.parseQuotaBucket(&q.weekly)
		default:
			return p.skipValue()
		}
	})
}

func (p *snapshotParser) parseQuotaBucket(b *parsedQuotaBucket) bool {
	p.skipWS()
	if p.pos >= len(p.raw) {
		return false
	}
	if p.raw[p.pos] != '{' {
		return p.skipValue()
	}
	b.valid = true
	return p.parseObject(func(key string) bool {
		switch key {
		case "disabled":
			v, valid, ok := p.readBoolField()
			b.disabled = valid && v
			return ok
		case "remainingPct":
			f, valid, ok := p.readNumberField()
			b.hasRemainingPct = valid
			b.remainingPct = f
			return ok
		case "resetAtMs":
			f, valid, ok := p.readNumberField()
			if valid {
				b.resetAtMs = f
			} else {
				b.resetAtMs = 0
			}
			return ok
		case "level":
			b.hasLevel = true
			s, valid, ok := p.readStringField()
			if valid {
				b.level = s
			} else {
				b.level = ""
			}
			return ok
		default:
			return p.skipValue()
		}
	})
}

func (p *snapshotParser) skipWS() {
	raw := p.raw
	i := p.pos
	for i < len(raw) {
		switch raw[i] {
		case ' ', '\t', '\r', '\n':
			i++
		default:
			p.pos = i
			return
		}
	}
	p.pos = i
}

func (p *snapshotParser) parseObject(onField func(key string) bool) bool {
	if p.pos >= len(p.raw) || p.raw[p.pos] != '{' {
		return false
	}
	p.depth++
	if p.depth > maxSnapshotJSONDepth {
		return false
	}
	p.pos++
	p.skipWS()
	if p.pos >= len(p.raw) {
		return false
	}
	if p.raw[p.pos] == '}' {
		p.pos++
		p.depth--
		return true
	}
	for {
		if p.pos >= len(p.raw) || p.raw[p.pos] != '"' {
			return false
		}
		key, ok := p.parseString()
		if !ok {
			return false
		}
		p.skipWS()
		if p.pos >= len(p.raw) || p.raw[p.pos] != ':' {
			return false
		}
		p.pos++
		p.skipWS()
		if !onField(key) {
			return false
		}
		p.skipWS()
		if p.pos >= len(p.raw) {
			return false
		}
		c := p.raw[p.pos]
		if c == '}' {
			p.pos++
			p.depth--
			return true
		}
		if c != ',' {
			return false
		}
		p.pos++
		p.skipWS()
	}
}

func (p *snapshotParser) readBoolField() (val bool, valid bool, ok bool) {
	if p.pos >= len(p.raw) {
		return false, false, false
	}
	switch p.raw[p.pos] {
	case 't':
		if p.pos+4 <= len(p.raw) && p.raw[p.pos:p.pos+4] == "true" {
			p.pos += 4
			return true, true, true
		}
		return false, false, false
	case 'f':
		if p.pos+5 <= len(p.raw) && p.raw[p.pos:p.pos+5] == "false" {
			p.pos += 5
			return false, true, true
		}
		return false, false, false
	default:
		return false, false, p.skipValue()
	}
}

func (p *snapshotParser) readStringField() (val string, valid bool, ok bool) {
	if p.pos >= len(p.raw) {
		return "", false, false
	}
	if p.raw[p.pos] == '"' {
		s, ok := p.parseString()
		return s, ok, ok
	}
	return "", false, p.skipValue()
}

func (p *snapshotParser) readNumberField() (val float64, valid bool, ok bool) {
	if p.pos >= len(p.raw) {
		return 0, false, false
	}
	c := p.raw[p.pos]
	if c == '-' || (c >= '0' && c <= '9') {
		f, ok := p.parseNumber()
		return f, ok, ok
	}
	return 0, false, p.skipValue()
}

func (p *snapshotParser) parseString() (string, bool) {
	raw := p.raw
	i := p.pos
	if i >= len(raw) || raw[i] != '"' {
		return "", false
	}
	i++
	start := i
	for i < len(raw) {
		c := raw[i]
		if c == '"' {
			p.pos = i + 1
			return raw[start:i], true
		}
		if c == '\\' || c >= 0x80 {
			return p.parseStringSlow(start, i)
		}
		if c < 0x20 {
			return "", false
		}
		i++
	}
	return "", false
}

func (p *snapshotParser) parseStringSlow(start, i int) (string, bool) {
	raw := p.raw
	buf := p.scratch[:0]
	buf = append(buf, raw[start:i]...)
	for i < len(raw) {
		c := raw[i]
		if c == '"' {
			p.pos = i + 1
			return string(buf), true
		}
		if c < 0x20 {
			return "", false
		}
		if c == '\\' {
			i++
			if i >= len(raw) {
				return "", false
			}
			switch raw[i] {
			case '"', '\\', '/':
				buf = append(buf, raw[i])
				i++
			case 'b':
				buf = append(buf, '\b')
				i++
			case 'f':
				buf = append(buf, '\f')
				i++
			case 'n':
				buf = append(buf, '\n')
				i++
			case 'r':
				buf = append(buf, '\r')
				i++
			case 't':
				buf = append(buf, '\t')
				i++
			case 'u':
				r, next, ok := decodeUnicodeEscape(raw, i+1)
				if !ok {
					return "", false
				}
				i = next
				buf = utf8.AppendRune(buf, r)
			default:
				return "", false
			}
			continue
		}
		if c >= 0x80 {
			r, size := utf8.DecodeRuneInString(raw[i:])
			if r == utf8.RuneError && size == 1 {
				buf = append(buf, 0xEF, 0xBF, 0xBD)
				i++
			} else {
				buf = append(buf, raw[i:i+size]...)
				i += size
			}
			continue
		}
		buf = append(buf, c)
		i++
	}
	return "", false
}

func (p *snapshotParser) skipString() bool {
	raw := p.raw
	i := p.pos
	if i >= len(raw) || raw[i] != '"' {
		return false
	}
	i++
	for i < len(raw) {
		c := raw[i]
		if c == '"' {
			p.pos = i + 1
			return true
		}
		if c < 0x20 {
			return false
		}
		if c == '\\' {
			i++
			if i >= len(raw) {
				return false
			}
			switch raw[i] {
			case '"', '\\', '/', 'b', 'f', 'n', 'r', 't':
				i++
			case 'u':
				if !validHex4(raw, i+1) {
					return false
				}
				i += 5
			default:
				return false
			}
			continue
		}
		i++
	}
	return false
}

func validHex4(raw string, pos int) bool {
	if pos+4 > len(raw) {
		return false
	}
	for j := 0; j < 4; j++ {
		if hexVal(raw[pos+j]) < 0 {
			return false
		}
	}
	return true
}

func hexVal(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'f':
		return int(c - 'a' + 10)
	case c >= 'A' && c <= 'F':
		return int(c - 'A' + 10)
	default:
		return -1
	}
}

func parseHex4(raw string, pos int) (rune, bool) {
	if pos+4 > len(raw) {
		return 0, false
	}
	var v rune
	for j := 0; j < 4; j++ {
		d := hexVal(raw[pos+j])
		if d < 0 {
			return 0, false
		}
		v = (v << 4) | rune(d)
	}
	return v, true
}

func decodeUnicodeEscape(raw string, pos int) (rune, int, bool) {
	r1, ok := parseHex4(raw, pos)
	if !ok {
		return 0, 0, false
	}
	pos += 4
	if utf16.IsSurrogate(r1) {
		if r1 >= 0xD800 && r1 <= 0xDBFF && pos+6 <= len(raw) && raw[pos] == '\\' && raw[pos+1] == 'u' {
			if r2, ok := parseHex4(raw, pos+2); ok && r2 >= 0xDC00 && r2 <= 0xDFFF {
				return utf16.DecodeRune(r1, r2), pos + 6, true
			}
		}
		return utf8.RuneError, pos, true
	}
	return r1, pos, true
}

func (p *snapshotParser) scanNumber() (start, end int, intVal uint64, neg, fastInt, hasExp bool, ok bool) {
	raw := p.raw
	i := p.pos
	start = i
	if i < len(raw) && raw[i] == '-' {
		neg = true
		i++
	}
	if i >= len(raw) {
		return 0, 0, 0, false, false, false, false
	}
	digits := 0
	if raw[i] == '0' {
		i++
		digits = 1
		if i < len(raw) && raw[i] >= '0' && raw[i] <= '9' {
			return 0, 0, 0, false, false, false, false
		}
	} else if raw[i] >= '1' && raw[i] <= '9' {
		for i < len(raw) && raw[i] >= '0' && raw[i] <= '9' {
			if digits < 15 {
				intVal = intVal*10 + uint64(raw[i]-'0')
			}
			digits++
			i++
		}
	} else {
		return 0, 0, 0, false, false, false, false
	}
	hasFrac := false
	if i < len(raw) && raw[i] == '.' {
		hasFrac = true
		i++
		if i >= len(raw) || raw[i] < '0' || raw[i] > '9' {
			return 0, 0, 0, false, false, false, false
		}
		for i < len(raw) && raw[i] >= '0' && raw[i] <= '9' {
			i++
		}
	}
	if i < len(raw) && (raw[i] == 'e' || raw[i] == 'E') {
		hasExp = true
		i++
		if i < len(raw) && (raw[i] == '+' || raw[i] == '-') {
			i++
		}
		if i >= len(raw) || raw[i] < '0' || raw[i] > '9' {
			return 0, 0, 0, false, false, false, false
		}
		for i < len(raw) && raw[i] >= '0' && raw[i] <= '9' {
			i++
		}
	}
	p.pos = i
	fastInt = !hasFrac && !hasExp && digits <= 15
	return start, i, intVal, neg, fastInt, hasExp, true
}

func (p *snapshotParser) parseNumber() (float64, bool) {
	start, end, intVal, neg, fastInt, _, ok := p.scanNumber()
	if !ok {
		return 0, false
	}
	if fastInt {
		f := float64(intVal)
		if neg {
			f = -f
		}
		return f, true
	}
	f, err := strconv.ParseFloat(p.raw[start:end], 64)
	if err != nil {
		if numErr, isNum := err.(*strconv.NumError); isNum && numErr.Err == strconv.ErrRange && f == 0 {
			return 0, true
		}
		return 0, false
	}
	return f, true
}

func (p *snapshotParser) skipNumber() bool {
	start, end, _, _, fastInt, hasExp, ok := p.scanNumber()
	if !ok {
		return false
	}
	if fastInt || (!hasExp && end-start <= 308) {
		return true
	}
	f, err := strconv.ParseFloat(p.raw[start:end], 64)
	if err != nil {
		if numErr, isNum := err.(*strconv.NumError); isNum && numErr.Err == strconv.ErrRange && f == 0 {
			return true
		}
		return false
	}
	return true
}

func (p *snapshotParser) skipValue() bool {
	if p.pos >= len(p.raw) {
		return false
	}
	switch p.raw[p.pos] {
	case '"':
		return p.skipString()
	case '{':
		p.depth++
		if p.depth > maxSnapshotJSONDepth {
			return false
		}
		p.pos++
		p.skipWS()
		if p.pos >= len(p.raw) {
			return false
		}
		if p.raw[p.pos] == '}' {
			p.pos++
			p.depth--
			return true
		}
		for {
			if !p.skipString() {
				return false
			}
			p.skipWS()
			if p.pos >= len(p.raw) || p.raw[p.pos] != ':' {
				return false
			}
			p.pos++
			p.skipWS()
			if !p.skipValue() {
				return false
			}
			p.skipWS()
			if p.pos >= len(p.raw) {
				return false
			}
			c := p.raw[p.pos]
			if c == '}' {
				p.pos++
				p.depth--
				return true
			}
			if c != ',' {
				return false
			}
			p.pos++
			p.skipWS()
		}
	case '[':
		p.depth++
		if p.depth > maxSnapshotJSONDepth {
			return false
		}
		p.pos++
		p.skipWS()
		if p.pos >= len(p.raw) {
			return false
		}
		if p.raw[p.pos] == ']' {
			p.pos++
			p.depth--
			return true
		}
		for {
			if !p.skipValue() {
				return false
			}
			p.skipWS()
			if p.pos >= len(p.raw) {
				return false
			}
			c := p.raw[p.pos]
			if c == ']' {
				p.pos++
				p.depth--
				return true
			}
			if c != ',' {
				return false
			}
			p.pos++
			p.skipWS()
		}
	case 't':
		if p.pos+4 <= len(p.raw) && p.raw[p.pos:p.pos+4] == "true" {
			p.pos += 4
			return true
		}
		return false
	case 'f':
		if p.pos+5 <= len(p.raw) && p.raw[p.pos:p.pos+5] == "false" {
			p.pos += 5
			return true
		}
		return false
	case 'n':
		if p.pos+4 <= len(p.raw) && p.raw[p.pos:p.pos+4] == "null" {
			p.pos += 4
			return true
		}
		return false
	case '-', '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
		return p.skipNumber()
	default:
		return false
	}
}
