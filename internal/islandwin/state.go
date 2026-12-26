package islandwin

// state.go is a 1:1 port of the C++ island's state.{h,cpp} lines 1-588:
// the island view-model, the sidecar snapshot reducer (ApplySnapshotJSON),
// quota bookkeeping and the legacy /api/status + /api/watchdog merge. It is
// platform independent; JSON values follow encoding/json's generic decoding
// (map[string]any, []any, float64, string, bool, nil).

import (
	"encoding/json"
	"math"
	"time"
)

// FlashButtonID names the copy button that currently shows feedback.
type FlashButtonID int

const (
	FlashButtonNone FlashButtonID = iota
	FlashButtonCopyPrompt
	FlashButtonCopyBrief
	FlashButtonCopyCompact
)

// SingleFlightBoolPersist serializes writes of one boolean preference: at
// most one request is in flight and only the latest queued value survives.
type SingleFlightBoolPersist struct {
	LocalTouched bool
	InFlight     bool
	PendingValue *bool
}

// RequestPersist records a local change. It returns (val, true) when the
// caller must start a request now, or (false, false) when val was queued
// behind the in-flight request.
func (p *SingleFlightBoolPersist) RequestPersist(val bool) (bool, bool) {
	p.LocalTouched = true
	if p.InFlight {
		v := val
		p.PendingValue = &v
		return false, false
	}
	p.InFlight = true
	return val, true
}

// CompleteAndNext marks the in-flight request done and returns the queued
// value to send next, if any.
func (p *SingleFlightBoolPersist) CompleteAndNext() (bool, bool) {
	p.InFlight = false
	if p.PendingValue != nil {
		next := *p.PendingValue
		p.PendingValue = nil
		p.InFlight = true
		return next, true
	}
	return false, false
}

// HasPendingOrInFlight reports whether a request is running or queued.
func (p *SingleFlightBoolPersist) HasPendingOrInFlight() bool {
	return p.InFlight || p.PendingValue != nil
}

// SnapshotApplyOutcome tells the host what ApplySnapshotJSON changed.
type SnapshotApplyOutcome struct {
	Applied           bool
	TopmostChanged    bool
	ShowQuotaChanged  bool
	HostOnlyChanged   bool
	AutoLaunchChanged bool
	ThemeChanged      bool
	LangChanged       bool
	TargetConvChanged bool
	TitleChanged      bool
	FocusRequested    bool
	NudgeImpulse      float64
}

// WatchdogPickResult is the conversation chosen from legacy watchdog data.
type WatchdogPickResult struct {
	BestID      string
	BestTitle   string
	ActivePhase string
}

// IsValidTargetConvID accepts 1-160 chars of [A-Za-z0-9._-] after trimming,
// rejecting ".." and the reserved pseudo ids.
func IsValidTargetConvID(raw string) bool {
	s := trimASCII(raw)
	if s == "" || len(s) > 160 {
		return false
	}
	for i := 0; i+1 < len(s); i++ {
		if s[i] == '.' && s[i+1] == '.' {
			return false
		}
	}
	switch toLowerASCII(s) {
	case "default", "app", "all", "global", "lifetime", "session", "__unbound__", "null", "undefined":
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		ok := (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') ||
			(c >= '0' && c <= '9') || c == '.' || c == '_' || c == '-'
		if !ok {
			return false
		}
	}
	return true
}

// NowUTCMs returns the Unix time in milliseconds, never negative.
func NowUTCMs() int64 {
	ms := time.Now().UnixMilli()
	if ms < 0 {
		return 0
	}
	return ms
}

var monotonicBase = time.Now()

// NowMonotonicSec returns seconds on a monotonic clock. Only differences
// between two readings are meaningful.
func NowMonotonicSec() float64 {
	return time.Since(monotonicBase).Seconds()
}

// IslandState is the island view-model shared by the host and renderer.
type IslandState struct {
	IsDemoMode bool
	ThemeKey   string
	Lang       string
	Expanded   bool
	Peeking    bool
	LockedOpen bool
	PillOnly   bool
	Topmost    bool

	AutoFollow      bool
	ActiveConvID    string
	ActiveConvTitle string
	LockedConvID    string
	ActivePhase     string
	IsBusy          bool

	LastPrefsSeq int64
	LastFocusSeq int64

	KeepaliveOn   bool
	KeepaliveUsed int
	KeepaliveMax  int

	HasUsage      bool
	ContextTokens int
	WindowTokens  int
	ContextPct    int
	Watermark     string

	TTLRem        int
	TTLMax        int
	TTLSyncedAtMs int64

	QuotaAvailable   bool
	QuotaRefreshing  bool
	QuotaStale       bool
	QuotaFetchedAt   int64
	Quota5hPct       int
	Quota5hResetAtMs int64
	Quota5hLevel     string
	QuotaWkPct       int
	QuotaWkResetAtMs int64
	QuotaWkLevel     string

	ShowQuota        bool
	ShowQuotaPersist SingleFlightBoolPersist

	HostOnly        bool
	HostHidden      bool
	IsDragging      bool
	HostOnlyPersist SingleFlightBoolPersist

	AutoLaunch        bool
	AutoLaunchPersist SingleFlightBoolPersist

	LastQuotaResetTriggerMs int64
	ContextOpen             bool
	FocusHoldUntilMs        int64

	ConsecutiveErrors int
	CloseReason       string
	ParentDeadStreak  int
	HasGaugeRendered  bool

	FlashedBtn FlashButtonID
	FlashText  string
}

// NewIslandState returns a state with the same defaults as the C++ struct.
func NewIslandState() *IslandState {
	return &IslandState{
		ThemeKey:     "macaron:light",
		Lang:         "zh",
		Topmost:      true,
		AutoFollow:   true,
		ActivePhase:  "IDLE",
		LastPrefsSeq: -1,
		LastFocusSeq: -1,
		KeepaliveMax: 1,
		WindowTokens: 200000,
		Watermark:    "ok",
		TTLRem:       -1,
		TTLMax:       300,
		Quota5hPct:   -1,
		Quota5hLevel: "ok",
		QuotaWkPct:   -1,
		QuotaWkLevel: "ok",
		ShowQuota:    true,
		HostOnly:     true,
		CloseReason:  "user",
	}
}

// IsZh reports whether the UI language is Chinese (anything but "en").
func (s *IslandState) IsZh() bool { return s.Lang != "en" }

// CurrentTheme returns the active theme definition.
func (s *IslandState) CurrentTheme() ThemeDef { return FindThemeByKey(s.ThemeKey) }

// InitFromConfig applies the validated launch configuration.
func (s *IslandState) InitFromConfig(cfg IslandConfig, nowMs int64) {
	s.IsDemoMode = cfg.IsDemoMode
	key := cfg.InitPalette + ":" + cfg.InitTheme
	if HasThemeKey(key) {
		s.ThemeKey = key
	} else {
		s.ThemeKey = "macaron:light"
	}
	if cfg.InitLang == "en" {
		s.Lang = "en"
	} else {
		s.Lang = "zh"
	}
	s.Topmost = cfg.InitPin
	s.ShowQuota = cfg.InitShowQuota
	s.HostOnly = cfg.InitHostOnly
	s.AutoLaunch = cfg.InitAutoLaunch
	if IsValidTargetConvID(cfg.InitConvID) {
		s.ActiveConvID = trimASCII(cfg.InitConvID)
	} else {
		s.ActiveConvID = ""
	}
	s.TTLSyncedAtMs = nowMs
	if s.IsDemoMode {
		s.ApplyDemoSeed(nowMs)
	}
}

// ApplyDemoSeed fills the state with the fixed demo telemetry.
func (s *IslandState) ApplyDemoSeed(nowMs int64) {
	s.HasUsage = true
	s.ContextTokens = 86400
	s.WindowTokens = 200000
	s.ContextPct = 43
	s.Watermark = "ok"
	s.ActivePhase = "LLM_INFLIGHT"
	s.IsBusy = true
	s.TTLRem = 222
	s.TTLMax = 300
	s.TTLSyncedAtMs = nowMs
	s.KeepaliveOn = true
	s.KeepaliveUsed = 1
	s.KeepaliveMax = 3
	s.QuotaAvailable = true
	s.QuotaRefreshing = false
	s.QuotaStale = false
	s.QuotaFetchedAt = nowMs
	s.Quota5hPct = 94
	s.Quota5hResetAtMs = nowMs + int64((3*3600+6*60)*1000)
	s.Quota5hLevel = "ok"
	s.QuotaWkPct = 52
	s.QuotaWkResetAtMs = nowMs + int64((2*86400+19*3600)*1000)
	s.QuotaWkLevel = "ok"
}

// ResolveTargetConvID returns the locked conversation when auto-follow is
// off, otherwise the active one; "" when neither is valid.
func (s *IslandState) ResolveTargetConvID() string {
	if !s.AutoFollow && IsValidTargetConvID(s.LockedConvID) {
		return trimASCII(s.LockedConvID)
	}
	if IsValidTargetConvID(s.ActiveConvID) {
		return trimASCII(s.ActiveConvID)
	}
	return ""
}

// ComputeLiveTTL counts the cache TTL down from the last sync (frozen in demo).
func (s *IslandState) ComputeLiveTTL(nowMs int64) int {
	live := s.TTLRem
	if live > 0 && !s.IsDemoMode {
		if diffMs := nowMs - s.TTLSyncedAtMs; diffMs > 0 {
			live = max(0, live-int(diffMs/1000))
		}
	}
	return live
}

// ShouldShowQuotaRow reports whether the quota row is visible.
func (s *IslandState) ShouldShowQuotaRow() bool {
	return s.ShowQuota && s.QuotaAvailable && (s.Quota5hPct >= 0 || s.QuotaWkPct >= 0)
}

// SanitizedConvTitle collapses each CR/LF run into one space and trims.
func (s *IslandState) SanitizedConvTitle() string {
	if s.ActiveConvTitle == "" {
		return ""
	}
	out := make([]byte, 0, len(s.ActiveConvTitle))
	prevSpace := false
	for i := 0; i < len(s.ActiveConvTitle); i++ {
		c := s.ActiveConvTitle[i]
		if c == '\r' || c == '\n' {
			if !prevSpace {
				out = append(out, ' ')
				prevSpace = true
			}
		} else {
			out = append(out, c)
			prevSpace = false
		}
	}
	return trimASCII(string(out))
}

// HasVisibleSubtitle reports whether a conversation title is shown.
func (s *IslandState) HasVisibleSubtitle() bool {
	return s.SanitizedConvTitle() != ""
}

// FormatSubtitleText prefixes the title with the follow/locked label.
func (s *IslandState) FormatSubtitleText() string {
	title := s.SanitizedConvTitle()
	if title == "" {
		return ""
	}
	key := "lockedPrefix"
	if s.AutoFollow {
		key = "followPrefix"
	}
	return GetUIText(key, s.IsZh()) + title
}

// FormatConvTipLabel returns the title, or the first 8 bytes of the target
// conversation id when there is no title.
func (s *IslandState) FormatConvTipLabel() string {
	if title := s.SanitizedConvTitle(); title != "" {
		return title
	}
	cid := s.ResolveTargetConvID()
	if len(cid) > 8 {
		cid = cid[:8]
	}
	return cid
}

// ApplyQuotaJSON replaces the quota fields from a sidecar quota object; a
// nil or unavailable object resets them.
func (s *IslandState) ApplyQuotaJSON(q map[string]any) {
	gem, gemOK := jsonObject(q["gemini"])
	if q != nil && jAsBool(q["available"], false) && gemOK {
		s.QuotaAvailable = true
		s.QuotaRefreshing = jAsBool(q["refreshing"], false)
		s.QuotaStale = jAsBool(q["stale"], false)
		s.QuotaFetchedAt = jAsInt64(q["fetchedAt"], 0)
		s.Quota5hPct, s.Quota5hResetAtMs, s.Quota5hLevel = quotaBucket(gem["fiveHour"])
		s.QuotaWkPct, s.QuotaWkResetAtMs, s.QuotaWkLevel = quotaBucket(gem["weekly"])
		return
	}
	s.QuotaAvailable = false
	s.QuotaRefreshing = jAsBool(q["refreshing"], false)
	s.QuotaStale = false
	s.QuotaFetchedAt = 0
	s.Quota5hPct, s.Quota5hResetAtMs, s.Quota5hLevel = -1, 0, "ok"
	s.QuotaWkPct, s.QuotaWkResetAtMs, s.QuotaWkLevel = -1, 0, "ok"
}

func clampFloatToInt(val float64, lo, hi int) int {
	if math.IsNaN(val) || val <= float64(lo) {
		return lo
	}
	if val >= float64(hi) {
		return hi
	}
	return int(val)
}

func quotaBucket(v any) (pct int, resetAtMs int64, level string) {
	b, ok := jsonObject(v)
	if !ok || jAsBool(b["disabled"], false) {
		return -1, 0, "ok"
	}
	rp, ok := jsonNumber(b["remainingPct"])
	if !ok {
		return -1, 0, "ok"
	}
	pct = clampFloatToInt(math.Round(rp), 0, 100)
	resetAtMs = jAsInt64(b["resetAtMs"], 0)
	level = "ok"
	if l, present := b["level"]; present {
		str, _ := jsonString(l)
		level = normalizeWatermark(str)
	}
	return pct, resetAtMs, level
}

// CheckQuotaResetCrossed reports (at most once per 3 minutes) that a quota
// reset time passed since the quota was fetched, so the host refreshes it.
func (s *IslandState) CheckQuotaResetCrossed(nowMs int64) bool {
	if s.IsDemoMode || !s.ShouldShowQuotaRow() || s.QuotaRefreshing {
		return false
	}
	crossed := (s.Quota5hResetAtMs > 0 && nowMs >= s.Quota5hResetAtMs && s.QuotaFetchedAt > 0 && s.QuotaFetchedAt < s.Quota5hResetAtMs) ||
		(s.QuotaWkResetAtMs > 0 && nowMs >= s.QuotaWkResetAtMs && s.QuotaFetchedAt > 0 && s.QuotaFetchedAt < s.QuotaWkResetAtMs)
	if !crossed {
		return false
	}
	if s.LastQuotaResetTriggerMs > 0 && nowMs-s.LastQuotaResetTriggerMs < 180000 {
		return false
	}
	s.LastQuotaResetTriggerMs = nowMs
	return true
}

// ApplySnapshotJSON folds one sidecar snapshot into the state. Snapshots
// that are empty, malformed, over the native parser limits (1 MiB, depth
// 32) or not {"ok":true,...} are ignored with Applied=false.
func (s *IslandState) ApplySnapshotJSON(rawJSON string, nowMs int64) SnapshotApplyOutcome {
	var out SnapshotApplyOutcome
	snap, ok := parseSnapshotDirect(rawJSON)
	if !ok || !snap.ok {
		return out
	}

	out.Applied = true
	s.ConsecutiveErrors = 0

	if snap.status.valid {
		s.applyParsedStatusPrefs(snap.status, &out)
	}

	prevWatermark := s.Watermark
	prevKeepUsed := s.KeepaliveUsed
	prevTargetConv := s.ResolveTargetConvID()
	prevTitle := s.ActiveConvTitle

	snapConvID := ""
	hasSnapConvField := snap.hasActiveConvID
	if hasSnapConvField {
		snapConvID = trimASCII(snap.activeConvID)
	}
	invalidSnapConv := hasSnapConvField && !IsValidTargetConvID(snapConvID)
	if hasSnapConvField && s.AutoFollow {
		if IsValidTargetConvID(snapConvID) {
			s.ActiveConvID = snapConvID
		} else {
			s.ActiveConvID = ""
			s.ActiveConvTitle = ""
		}
	}
	if snap.hasActiveConvTitle && !invalidSnapConv {
		if s.AutoFollow || s.LockedConvID == "" || snapConvID == s.LockedConvID {
			s.ActiveConvTitle = trimASCII(snap.activeConvTitle)
		}
	} else if invalidSnapConv && (s.AutoFollow || s.LockedConvID == "") {
		s.ActiveConvTitle = ""
	} else if hasSnapConvField && s.AutoFollow && s.ActiveConvID == "" {
		s.ActiveConvTitle = ""
	}
	out.TargetConvChanged = s.ResolveTargetConvID() != prevTargetConv
	out.TitleChanged = s.ActiveConvTitle != prevTitle
	if snap.activePhaseOK && snap.activePhase != "" {
		s.ActivePhase = snap.activePhase
	}
	if snap.hasIsBusy {
		s.IsBusy = snap.isBusy
	} else {
		s.IsBusy = isBusyPhase(s.ActivePhase)
	}

	if snap.keepalive.valid {
		s.KeepaliveOn = snap.keepalive.enabled
		s.KeepaliveUsed = int(int32(int64(snap.keepalive.usedCount)))
		kaMax := 1
		if snap.keepalive.hasMaxCount {
			kaMax = int(int32(int64(snap.keepalive.maxCount)))
		}
		s.KeepaliveMax = min(max(kaMax, 1), 20)
	}

	winTok := 200000
	if wt := int(int32(int64(snap.windowTokens))); wt > 0 {
		winTok = wt
	}
	s.WindowTokens = winTok

	if snap.hasUsage {
		s.HasUsage = true
		s.ContextTokens = max(0, int(int32(int64(snap.contextTokens))))
		s.ContextPct = min(max(int(int32(int64(snap.contextPct))), 0), 100)
		if snap.watermarkOK {
			s.Watermark = normalizeWatermark(snap.watermark)
		} else {
			s.Watermark = "ok"
		}
		s.TTLMax = 300
		if tm := int(int32(int64(snap.ttlMaxSec))); tm >= 30 {
			s.TTLMax = tm
		}
		if snap.hasTTLRemainingSec {
			if tr := int(int32(int64(snap.ttlRemainingSec))); tr >= 0 {
				s.TTLRem = tr
				s.TTLSyncedAtMs = nowMs
			} else {
				s.TTLRem = -1
			}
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

	if snap.hasQuota {
		s.applyParsedQuota(snap.quota)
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

func (s *IslandState) applyParsedQuota(q parsedQuota) {
	if q.valid && q.available && q.gemValid {
		s.QuotaAvailable = true
		s.QuotaRefreshing = q.refreshing
		s.QuotaStale = q.stale
		s.QuotaFetchedAt = int64(q.fetchedAt)
		s.Quota5hPct, s.Quota5hResetAtMs, s.Quota5hLevel = parsedQuotaBucketValues(q.fiveHour)
		s.QuotaWkPct, s.QuotaWkResetAtMs, s.QuotaWkLevel = parsedQuotaBucketValues(q.weekly)
		return
	}
	s.QuotaAvailable = false
	s.QuotaRefreshing = q.valid && q.refreshing
	s.QuotaStale = false
	s.QuotaFetchedAt = 0
	s.Quota5hPct, s.Quota5hResetAtMs, s.Quota5hLevel = -1, 0, "ok"
	s.QuotaWkPct, s.QuotaWkResetAtMs, s.QuotaWkLevel = -1, 0, "ok"
}

func parsedQuotaBucketValues(b parsedQuotaBucket) (pct int, resetAtMs int64, level string) {
	if !b.valid || b.disabled || !b.hasRemainingPct {
		return -1, 0, "ok"
	}
	pct = clampFloatToInt(math.Round(b.remainingPct), 0, 100)
	resetAtMs = int64(b.resetAtMs)
	level = "ok"
	if b.hasLevel {
		level = normalizeWatermark(b.level)
	}
	return pct, resetAtMs, level
}

func (s *IslandState) applyParsedStatusPrefs(st parsedStatus, out *SnapshotApplyOutcome) {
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
			if st.paletteOK && st.palette != "" {
				sPal = toLowerASCII(trimASCII(st.palette))
			}
			sThm := cur.Theme
			if st.themeOK && st.theme != "" {
				sThm = toLowerASCII(trimASCII(st.theme))
			}
			if k := sPal + ":" + sThm; HasThemeKey(k) && s.ThemeKey != k {
				s.ThemeKey = k
				out.ThemeChanged = true
			}
			if st.langOK && st.lang != "" {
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

// PickConversationFromWatchdog chooses the conversation to follow from the
// legacy /api/watchdog payload (host focus first, then the newest real user
// turn) and reads its phase and title.
func (s *IslandState) PickConversationFromWatchdog(wd, status map[string]any) WatchdogPickResult {
	res := WatchdogPickResult{BestID: s.ResolveTargetConvID(), ActivePhase: "IDLE"}

	if wd != nil && s.AutoFollow {
		candID := ""
		var bestTs int64
		hf, hfOK := jsonObject(wd["lastHostFocused"])
		if !hfOK && status != nil {
			hf, hfOK = jsonObject(status["lastHostFocused"])
		}
		if hfOK {
			if cid, ok := jsonString(hf["conversationId"]); ok && cid != "" {
				hfTs := jAsInt64(hf["ts"], 0)
				if hfTs >= bestTs {
					bestTs = hfTs
					candID = cid
					if t, ok := jsonString(hf["title"]); ok {
						res.BestTitle = t
					}
				}
			}
		}

		if sessions, ok := wd["sessions"].([]any); ok {
			for _, item := range sessions {
				sess, ok := jsonObject(item)
				if !ok || jAsBool(sess["isSubagent"], false) || jAsBool(sess["isCliSession"], false) {
					continue
				}
				cid, ok := jsonString(sess["conversationId"])
				if !ok || cid == "" {
					continue
				}
				if sp, ok := jsonString(sess["subphase"]); ok && (sp == "stale_cleanup" || sp == "disabled") {
					continue
				}
				var turnTs int64
				if lut := sess["lastUserTurnTs"]; jAsInt64(lut, 0) > 0 {
					turnTs = jAsInt64(lut, 0)
				} else if !jAsBool(sess["lastTurnSynthetic"], false) {
					if st := sess["startedTs"]; jAsInt64(st, 0) > 0 {
						turnTs = jAsInt64(st, 0)
					} else if la := sess["lastActivityTs"]; jsonIsNumber(la) {
						turnTs = jAsInt64(la, 0)
					}
				}
				if turnTs > bestTs {
					bestTs = turnTs
					candID = cid
					res.BestTitle = sessionTitle(sess)
				}
			}
		}
		if candID != "" {
			res.BestID = candID
		}
	}

	if wd != nil && res.BestID != "" {
		if sessions, ok := wd["sessions"].([]any); ok {
			for _, item := range sessions {
				sess, ok := jsonObject(item)
				if !ok || jAsBool(sess["isSubagent"], false) {
					continue
				}
				if cid, ok := jsonString(sess["conversationId"]); !ok || cid != res.BestID {
					continue
				}
				if ph, ok := jsonString(sess["phase"]); ok && ph != "" {
					res.ActivePhase = ph
				}
				if res.BestTitle == "" {
					res.BestTitle = sessionTitle(sess)
				}
				break
			}
		}
	}
	return res
}

func sessionTitle(sess map[string]any) string {
	if ct, ok := jsonString(sess["convTitle"]); ok && ct != "" {
		return ct
	}
	if wl, ok := jsonString(sess["workspaceLabel"]); ok && wl != "" {
		return wl
	}
	return ""
}

// BuildLegacyMergedSnapshot synthesizes a /api/snapshot-shaped object from
// the legacy /api/status payload, a watchdog pick and the /api/kv-cache
// payload, so old sidecars feed the same ApplySnapshotJSON path.
func (s *IslandState) BuildLegacyMergedSnapshot(status map[string]any, pick WatchdogPickResult, kv map[string]any) map[string]any {
	winTok := 200000
	if mp, ok := jsonObject(kv["modelProfile"]); ok {
		if wt := mp["windowTokens"]; jAsInt(wt, 0) > 0 {
			winTok = jAsInt(wt, 200000)
		}
	}
	hasU := false
	if kv != nil && jAsBool(kv["transcriptFound"], false) {
		twu := kv["turnsWithUsage"]
		hasU = jAsInt(twu, 0) > 0 || jAsBool(twu, false)
	}
	curTok := 0
	if ct := kv["currentContextTokens"]; hasU && jsonIsNumber(ct) {
		curTok = max(0, jAsInt(ct, 0))
	}
	pctVal := 0
	if hasU {
		pctVal = clampFloatToInt(math.Round(float64(curTok)*100.0/float64(winTok)), 0, 100)
	}
	wmVal := "ok"
	if wm, ok := jsonString(kv["watermark"]); hasU && ok {
		wmVal = normalizeWatermark(wm)
	}
	ttlMaxVal := 300
	if ct := kv["cacheTtlSec"]; jAsInt(ct, 0) > 0 {
		ttlMaxVal = jAsInt(ct, 300)
	} else if et := kv["estimatedTtlSec"]; jAsInt(et, 0) > 0 {
		ttlMaxVal = jAsInt(et, 300)
	}
	ttlRemVal := -1
	if tr := kv["ttlRemainingSec"]; hasU && jsonIsNumber(tr) {
		ttlRemVal = clampFloatToInt(math.Floor(jAsDouble(tr, 0)), 0, math.MaxInt32)
	}

	tk, tkOK := jsonObject(kv["ttlKeepalive"])
	ka := map[string]any{
		"enabled":   tkOK && jAsBool(tk["enabled"], false),
		"usedCount": 0,
		"maxCount":  1,
	}
	if tkOK {
		if v, present := tk["usedCount"]; present {
			ka["usedCount"] = jAsInt(v, 0)
		}
		if v, present := tk["maxCount"]; present {
			ka["maxCount"] = jAsInt(v, 1)
		}
	}

	merged := map[string]any{"ok": true}
	if status != nil {
		merged["status"] = status
	}
	merged["autoFollow"] = s.AutoFollow
	merged["activeConversationId"] = pick.BestID
	merged["activeConversationTitle"] = pick.BestTitle
	merged["activePhase"] = pick.ActivePhase
	merged["isBusy"] = isBusyPhase(pick.ActivePhase)
	merged["hasUsage"] = hasU
	merged["contextTokens"] = curTok
	merged["windowTokens"] = winTok
	merged["contextPct"] = pctVal
	merged["watermark"] = wmVal
	merged["ttlRemainingSec"] = ttlRemVal
	merged["ttlMaxSec"] = max(30, ttlMaxVal)
	merged["keepalive"] = ka
	return merged
}

func isBusyPhase(phase string) bool {
	return phase == "LLM_INFLIGHT" || phase == "TOOL_RUNNING" || phase == "THINKING"
}

func watermarkRank(wm string) int {
	switch wm {
	case "critical":
		return 2
	case "warn":
		return 1
	}
	return 0
}

func normalizeWatermark(raw string) string {
	low := toLowerASCII(trimASCII(raw))
	if low == "critical" || low == "warn" {
		return low
	}
	return "ok"
}

// Native JSON parser limits (the C++ island's json.h).
const (
	maxSnapshotJSONBytes = 1 << 20
	maxSnapshotJSONDepth = 32
)

// parseSnapshotObject decodes a root JSON object with the native parser's
// limits: optional UTF-8 BOM, at most 1 MiB and 32 nested containers.
func parseSnapshotObject(raw string) (map[string]any, bool) {
	if len(raw) > maxSnapshotJSONBytes {
		return nil, false
	}
	if len(raw) >= 3 && raw[0] == 0xEF && raw[1] == 0xBB && raw[2] == 0xBF {
		raw = raw[3:]
	}
	if jsonDepthExceeds(raw, maxSnapshotJSONDepth) {
		return nil, false
	}
	var snap map[string]any
	if err := json.Unmarshal([]byte(raw), &snap); err != nil || snap == nil {
		return nil, false
	}
	return snap, true
}

// jsonDepthExceeds reports whether raw nests more than limit objects/arrays.
// Malformed input is left for json.Unmarshal to reject.
func jsonDepthExceeds(raw string, limit int) bool {
	depth := 0
	inStr := false
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if inStr {
			if c == '\\' {
				i++
			} else if c == '"' {
				inStr = false
			}
			continue
		}
		switch c {
		case '"':
			inStr = true
		case '{', '[':
			depth++
			if depth > limit {
				return true
			}
		case '}', ']':
			depth--
		}
	}
	return false
}

// JSON accessors mirroring the native JsonValue::As* helpers: a value of the
// wrong type yields def, numbers truncate toward zero and AsInt keeps the
// low 32 bits like static_cast<int>.

func jsonIsNumber(v any) bool {
	_, ok := jsonNumber(v)
	return ok
}

func jAsBool(v any, def bool) bool {
	if b, ok := v.(bool); ok {
		return b
	}
	return def
}

func jAsDouble(v any, def float64) float64 {
	if f, ok := jsonNumber(v); ok {
		return f
	}
	return def
}

func jAsInt64(v any, def int64) int64 {
	switch n := v.(type) {
	case int:
		return int64(n)
	case int64:
		return n
	}
	if f, ok := jsonNumber(v); ok {
		return int64(f)
	}
	return def
}

func jAsInt(v any, def int) int {
	return int(int32(jAsInt64(v, int64(def))))
}
