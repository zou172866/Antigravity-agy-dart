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
	for p.pos < len(p.s) {
		switch p.s[p.pos] {
		case ' ', '\t', '\r', '\n':
			p.pos++
		default:
			return
		}
	}
}

func (p *snapParser) enterContainer(closeByte byte) (empty, ok bool) {
	if p.depth++; p.depth > maxSnapshotJSONDepth {
		return false, false
	}
	p.pos++
	p.skipWS()
	if p.pos < len(p.s) && p.s[p.pos] == closeByte {
		p.pos++
		p.depth--
		return true, true
	}
	return false, true
}

func (p *snapParser) nextContainerItem(closeByte byte) (more, ok bool) {
	p.skipWS()
	if p.pos < len(p.s) {
		switch p.s[p.pos] {
		case ',':
			p.pos++
			return true, true
		case closeByte:
			p.pos++
			p.depth--
			return false, true
		}
	}
	return false, false
}

func (p *snapParser) parseRoot(ps *parsedSnapshot) bool {
	if empty, ok := p.enterContainer('}'); !ok || empty {
		return ok
	}
	for {
		key, ok := p.parseKey()
		if !ok {
			return false
		}
		switch key {
		case "ok":
			ok = p.readBoolInto(&ps.ok, nil)
		case "status":
			if p.s[p.pos] == '{' {
				ps.status = parsedStatus{}
				ps.hasStatus = true
				ok = p.parseStatus(&ps.status)
			} else {
				ps.hasStatus = false
				ok = p.skipValue()
			}
		case "activeConversationId":
			ps.hasActiveConvID = true
			ok = p.readStrInto(&ps.activeConvID, nil)
		case "activeConversationTitle":
			ps.hasActiveConvTitle = true
			ok = p.readStrInto(&ps.activeConvTitle, nil)
		case "activePhase":
			ok = p.readStrInto(&ps.activePhase, nil)
		case "isBusy":
			ok = p.readBoolInto(&ps.isBusy, &ps.hasIsBusy)
		case "keepalive":
			if p.s[p.pos] == '{' {
				ps.keepalive = parsedKeepalive{}
				ps.hasKeepalive = true
				ok = p.parseKeepalive(&ps.keepalive)
			} else {
				ps.hasKeepalive = false
				ok = p.skipValue()
			}
		case "windowTokens":
			ok = p.readNumInto(&ps.windowTokens, &ps.hasWindowTokens)
		case "hasUsage":
			ok = p.readBoolInto(&ps.hasUsage, nil)
		case "contextTokens":
			ok = p.readNumInto(&ps.contextTokens, &ps.hasContextTokens)
		case "contextPct":
			ok = p.readNumInto(&ps.contextPct, &ps.hasContextPct)
		case "watermark":
			ok = p.readStrInto(&ps.watermark, &ps.hasWatermark)
		case "ttlMaxSec":
			ok = p.readNumInto(&ps.ttlMaxSec, &ps.hasTTLMaxSec)
		case "ttlRemainingSec":
			ok = p.readNumInto(&ps.ttlRemSec, &ps.hasTTLRemSec)
		case "quota":
			ps.hasQuota = true
			ps.quota = parsedQuota{}
			if p.s[p.pos] == '{' {
				ps.quota.isObj = true
				ok = p.parseQuota(&ps.quota)
			} else {
				ok = p.skipValue()
			}
		default:
			ok = p.skipValue()
		}
		if !ok {
			return false
		}
		if more, ok := p.nextContainerItem('}'); !more {
			return ok
		}
	}
}

func (p *snapParser) parseStatus(st *parsedStatus) bool {
	if empty, ok := p.enterContainer('}'); !ok || empty {
		return ok
	}
	for {
		key, ok := p.parseKey()
		if !ok {
			return false
		}
		switch key {
		case "alwaysOnTop":
			ok = p.readBoolInto(&st.alwaysOnTop, &st.hasAlwaysOnTop)
		case "prefsSeq":
			ok = p.readNumInto(&st.prefsSeq, &st.hasPrefsSeq)
		case "focusSeq":
			ok = p.readNumInto(&st.focusSeq, &st.hasFocusSeq)
		case "showQuota":
			ok = p.readBoolInto(&st.showQuota, &st.hasShowQuota)
		case "hostOnly":
			ok = p.readBoolInto(&st.hostOnly, &st.hasHostOnly)
		case "autoLaunch":
			ok = p.readBoolInto(&st.autoLaunch, &st.hasAutoLaunch)
		case "palette":
			ok = p.readStrInto(&st.palette, nil)
		case "theme":
			ok = p.readStrInto(&st.theme, nil)
		case "lang":
			ok = p.readStrInto(&st.lang, nil)
		default:
			ok = p.skipValue()
		}
		if !ok {
			return false
		}
		if more, ok := p.nextContainerItem('}'); !more {
			return ok
		}
	}
}

func (p *snapParser) parseKeepalive(ka *parsedKeepalive) bool {
	if empty, ok := p.enterContainer('}'); !ok || empty {
		return ok
	}
	for {
		key, ok := p.parseKey()
		if !ok {
			return false
		}
		switch key {
		case "enabled":
			ok = p.readBoolInto(&ka.enabled, nil)
		case "usedCount":
			ok = p.readNumInto(&ka.usedCount, &ka.hasUsedCount)
		case "maxCount":
			ok = p.readNumInto(&ka.maxCount, &ka.hasMaxCount)
		default:
			ok = p.skipValue()
		}
		if !ok {
			return false
		}
		if more, ok := p.nextContainerItem('}'); !more {
			return ok
		}
	}
}

func (p *snapParser) parseQuota(q *parsedQuota) bool {
	if empty, ok := p.enterContainer('}'); !ok || empty {
		return ok
	}
	for {
		key, ok := p.parseKey()
		if !ok {
			return false
		}
		switch key {
		case "available":
			ok = p.readBoolInto(&q.available, nil)
		case "manualOnly":
			ok = p.readBoolInto(&q.manualOnly, nil)
		case "refreshing":
			ok = p.readBoolInto(&q.refreshing, nil)
		case "stale":
			ok = p.readBoolInto(&q.stale, nil)
		case "fetchedAt":
			ok = p.readNumInto(&q.fetchedAt, nil)
		case "gemini":
			q.fiveHour = parsedQuotaBucket{}
			q.weekly = parsedQuotaBucket{}
			if p.s[p.pos] == '{' {
				q.hasGemini = true
				ok = p.parseGemini(q)
			} else {
				q.hasGemini = false
				ok = p.skipValue()
			}
		default:
			ok = p.skipValue()
		}
		if !ok {
			return false
		}
		if more, ok := p.nextContainerItem('}'); !more {
			return ok
		}
	}
}

func (p *snapParser) parseGemini(q *parsedQuota) bool {
	if empty, ok := p.enterContainer('}'); !ok || empty {
		return ok
	}
	for {
		key, ok := p.parseKey()
		if !ok {
			return false
		}
		switch key {
		case "fiveHour":
			ok = p.parseBucketField(&q.fiveHour)
		case "weekly":
			ok = p.parseBucketField(&q.weekly)
		default:
			ok = p.skipValue()
		}
		if !ok {
			return false
		}
		if more, ok := p.nextContainerItem('}'); !more {
			return ok
		}
	}
}

func (p *snapParser) parseBucketField(b *parsedQuotaBucket) bool {
	*b = parsedQuotaBucket{}
	if p.s[p.pos] == '{' {
		b.isObj = true
		return p.parseQuotaBucket(b)
	}
	return p.skipValue()
}

func (p *snapParser) parseQuotaBucket(b *parsedQuotaBucket) bool {
	if empty, ok := p.enterContainer('}'); !ok || empty {
		return ok
	}
	for {
		key, ok := p.parseKey()
		if !ok {
			return false
		}
		switch key {
		case "disabled":
			ok = p.readBoolInto(&b.disabled, nil)
		case "remainingPct":
			ok = p.readNumInto(&b.remainingPct, &b.hasRemainingPct)
		case "resetAtMs":
			ok = p.readNumInto(&b.resetAtMs, nil)
		case "level":
			ok = p.readStrInto(&b.level, nil)
		default:
			ok = p.skipValue()
		}
		if !ok {
			return false
		}
		if more, ok := p.nextContainerItem('}'); !more {
			return ok
		}
	}
}

func (p *snapParser) parseKey() (string, bool) {
	p.skipWS()
	key, ok := p.parseString()
	if !ok {
		return "", false
	}
	p.skipWS()
	if p.pos >= len(p.s) || p.s[p.pos] != ':' {
		return "", false
	}
	p.pos++
	p.skipWS()
	return key, p.pos < len(p.s)
}

func (p *snapParser) readBoolInto(dst, has *bool) bool {
	val, isBool := false, true
	switch p.s[p.pos] {
	case 't':
		if p.pos+4 > len(p.s) || p.s[p.pos:p.pos+4] != "true" {
			return false
		}
		p.pos += 4
		val = true
	case 'f':
		if p.pos+5 > len(p.s) || p.s[p.pos:p.pos+5] != "false" {
			return false
		}
		p.pos += 5
	default:
		isBool = false
		if !p.skipValue() {
			return false
		}
	}
	*dst = val
	if has != nil {
		*has = isBool
	}
	return true
}

func (p *snapParser) readStrInto(dst *string, has *bool) bool {
	var str string
	isStr := p.s[p.pos] == '"'
	if isStr {
		var ok bool
		if str, ok = p.parseString(); !ok {
			return false
		}
	} else if !p.skipValue() {
		return false
	}
	*dst = str
	if has != nil {
		*has = isStr
	}
	return true
}

func (p *snapParser) readNumInto(dst *float64, has *bool) bool {
	var f float64
	c := p.s[p.pos]
	isNum := c == '-' || (c >= '0' && c <= '9')
	if isNum {
		var ok bool
		if f, ok = p.parseNumber(); !ok {
			return false
		}
	} else if !p.skipValue() {
		return false
	}
	*dst = f
	if has != nil {
		*has = isNum
	}
	return true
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
	if empty, ok := p.enterContainer('}'); !ok || empty {
		return ok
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
		if more, ok := p.nextContainerItem('}'); !more {
			return ok
		}
	}
}

func (p *snapParser) skipArray() bool {
	if empty, ok := p.enterContainer(']'); !ok || empty {
		return ok
	}
	for {
		p.skipWS()
		if !p.skipValue() {
			return false
		}
		if more, ok := p.nextContainerItem(']'); !more {
			return ok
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
