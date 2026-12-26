package keepalive

import (
	"agy-dart/internal/lazyre"
	"math"
	"strings"

	"agy-dart/internal/lease"
)

const (
	ManualCooldownMs    int64 = 15_000
	AutoCooldownMs      int64 = 25_000
	PendingAckWindowMs  int64 = 60_000
	MaxCacheOriginAgeMs int64 = 30 * 60 * 1000
)

var IneligibleStopReasonRE = lazyre.New(
	`(?i)^(?:EXECUTOR_TERMINATION_REASON_)?(?:USER_CANCELED|USER_CANCELLED|CANCELED|CANCELLED|ABORTED|ERROR|watchdog_disabled|stale_|orphan_)`,
)

type Policy struct {
	Enabled  bool
	MaxCount int
	Explicit bool
}

type Sources struct {
	IsSubagent        bool
	EnvEnabled        *bool
	EnvMaxCount       *int
	ConvEnabled       *bool
	ConvMax           *int
	GlobalMax         int
	GlobalMaxExplicit bool
	ConfigEnabled     bool
	ConfigMaxCount    int
	ConfigExplicit    bool
}

func Resolve(s Sources) Policy {
	if s.IsSubagent {
		return Policy{}
	}
	if s.EnvEnabled != nil && !*s.EnvEnabled {
		return Policy{}
	}

	var maxCount int
	switch {
	case s.ConvMax != nil && *s.ConvMax >= 0:
		maxCount = *s.ConvMax
	case s.EnvMaxCount != nil:
		maxCount = *s.EnvMaxCount
	case s.GlobalMaxExplicit:
		maxCount = s.GlobalMax
	case s.ConfigMaxCount > 0:
		maxCount = s.ConfigMaxCount
	default:
		maxCount = 1
	}
	if maxCount < 0 {
		maxCount = 0
	}

	var explicit bool
	switch {
	case s.ConvEnabled != nil:
		explicit = *s.ConvEnabled
	case s.ConvMax != nil && *s.ConvMax >= 0:
		explicit = *s.ConvMax >= 1
	case s.EnvMaxCount != nil:
		explicit = *s.EnvMaxCount >= 1
	case s.EnvEnabled != nil:
		explicit = *s.EnvEnabled
	case s.GlobalMaxExplicit:
		explicit = s.GlobalMax >= 1
	case s.ConfigExplicit:
		cfgMax := s.ConfigMaxCount
		if cfgMax == 0 {
			cfgMax = 1
		}
		explicit = s.ConfigEnabled && cfgMax >= 1
	}

	return Policy{
		Enabled:  explicit,
		MaxCount: maxCount,
		Explicit: explicit,
	}
}

type State struct {
	UsedCount        int
	LastIdleAnchorTs int64
	LastSentTs       int64
	LastAttemptTs    int64
	PendingAck       bool
	ColdMissTripped  bool
	InFlight         bool
}

type Inputs struct {
	Lease             lease.Lease
	Policy            Policy
	Manual            bool
	SleepJump         bool
	ShortCliffBlocked bool
	EffectiveTTLSec   int
	LeadSec           int
	MinRemainSec      int
	DeliveryCompSec   int
	IntervalSec       int
	MinTokens         int
	Killed            bool
	Archived          bool
}

type DecisionKind uint8

const (
	Skip DecisionKind = iota
	Fire
	PauseShortCliff
	TripColdMiss
	Exhausted
	NarrowMargin
)

func (k DecisionKind) String() string {
	switch k {
	case Skip:
		return "skip"
	case Fire:
		return "fire"
	case PauseShortCliff:
		return "pause_short_cliff"
	case TripColdMiss:
		return "trip_cold_miss"
	case Exhausted:
		return "exhausted"
	case NarrowMargin:
		return "narrow_margin"
	default:
		return "unknown"
	}
}

type Timing struct {
	Valid             bool
	IdleAnchorTs      int64
	OriginTs          int64
	EffectiveTTLSec   int
	EstimatedExpireTs int64
	IdleSec           int
	RemSec            int
}

type Decision struct {
	Kind   DecisionKind
	Reason string
	Timing Timing
}

func ResolveCacheOriginTs(l lease.Lease, idleAnchorTs int64) int64 {
	if idleAnchorTs <= 0 {
		return 0
	}
	if l.CacheOriginTs > 0 && l.CacheOriginTs <= idleAnchorTs && idleAnchorTs-l.CacheOriginTs <= MaxCacheOriginAgeMs {
		return l.CacheOriginTs
	}
	return idleAnchorTs
}

func ComputeTiming(l lease.Lease, effectiveTTLSec int, nowMs int64) Timing {
	anchor := l.IdleAnchorTs
	if anchor <= 0 {
		anchor = l.PhaseChangedTs
	}
	if anchor <= 0 {
		anchor = l.UpdatedTs
	}
	if anchor <= 0 || nowMs < anchor || effectiveTTLSec <= 0 {
		return Timing{
			Valid:           false,
			IdleAnchorTs:    anchor,
			EffectiveTTLSec: maxInt(0, effectiveTTLSec),
		}
	}
	originTs := ResolveCacheOriginTs(l, anchor)
	idleSec := int((nowMs - originTs) / 1000)
	remSec := effectiveTTLSec - idleSec
	return Timing{
		Valid:             true,
		IdleAnchorTs:      anchor,
		OriginTs:          originTs,
		EffectiveTTLSec:   effectiveTTLSec,
		EstimatedExpireTs: originTs + int64(effectiveTTLSec)*1000,
		IdleSec:           idleSec,
		RemSec:            remSec,
	}
}

func EffectiveMinRemainSec(minRemainSec, deliveryCompSec, effectiveTriggerLeadSec int) int {
	baseMin := clampInt(minRemainSec, 0, 120)
	if baseMin <= 0 {
		return 0
	}
	safeDelivery := clampInt(deliveryCompSec, 0, 20)
	safeLead := maxInt(0, effectiveTriggerLeadSec)
	v := baseMin + safeDelivery
	if halfLead := safeLead / 2; halfLead < v {
		v = halfLead
	}
	if safeDelivery > v {
		return safeDelivery
	}
	return v
}

func IsPendingAckActive(st State, nowMs int64) bool {
	if !st.PendingAck || st.LastSentTs <= 0 {
		return false
	}
	return nowMs-st.LastSentTs < PendingAckWindowMs
}

func Decide(st State, in Inputs, nowMs int64) Decision {
	if in.SleepJump {
		return Decision{Kind: Skip, Reason: "sleep_jump"}
	}
	if in.Lease.Phase != lease.Idle {
		return Decision{Kind: Skip, Reason: "not_idle"}
	}
	if in.Lease.IsSubagent {
		return Decision{Kind: Skip, Reason: "subagent"}
	}
	if in.Lease.Subphase != "stopped" {
		return Decision{Kind: Skip, Reason: "subphase_not_stopped"}
	}
	if IneligibleStopReasonRE.MatchString(strings.TrimSpace(in.Lease.StopReason)) {
		return Decision{Kind: Skip, Reason: "ineligible_stop_reason"}
	}
	if !in.Policy.Enabled {
		return Decision{Kind: Skip, Reason: "disabled"}
	}
	if in.Killed || in.Archived {
		return Decision{Kind: Skip, Reason: "killed_or_archived"}
	}
	if in.MinTokens > 0 && in.Lease.ContextTokens < in.MinTokens {
		return Decision{Kind: Skip, Reason: "min_tokens"}
	}
	if st.ColdMissTripped {
		return Decision{Kind: TripColdMiss, Reason: "cold_miss_tripped"}
	}

	timing := ComputeTiming(in.Lease, in.EffectiveTTLSec, nowMs)
	if !timing.Valid {
		return Decision{Kind: Skip, Reason: "invalid_timing", Timing: timing}
	}

	leadSec := in.LeadSec
	if leadSec == 0 {
		leadSec = 60
	}
	leadSec = clampInt(leadSec, 10, 180)
	deliveryCompSec := clampInt(in.DeliveryCompSec, 0, 20)
	isFixed := in.IntervalSec > 0

	var effectiveTriggerLeadSec int
	var fixedTriggerAtSec int
	if isFixed {
		fixedMaxWindow := int(math.Round(float64(in.IntervalSec) * 1.5))
		if in.IntervalSec+120 > fixedMaxWindow {
			fixedMaxWindow = in.IntervalSec + 120
		}
		if timing.IdleSec > fixedMaxWindow {
			return Decision{Kind: Skip, Reason: "expired", Timing: timing}
		}
		fixedTriggerAtSec = maxInt(30, in.IntervalSec-deliveryCompSec)
	} else {
		effectiveLeadSec := minInt(leadSec, maxInt(5, in.EffectiveTTLSec/2))
		if !(in.EffectiveTTLSec > effectiveLeadSec) {
			return Decision{Kind: Skip, Reason: "ttl_too_short", Timing: timing}
		}
		if timing.RemSec <= 0 {
			return Decision{Kind: Skip, Reason: "expired", Timing: timing}
		}
		effectiveTriggerLeadSec = minInt(maxInt(5, (in.EffectiveTTLSec*3)/4), effectiveLeadSec+deliveryCompSec)
	}

	if st.LastIdleAnchorTs == timing.IdleAnchorTs {
		return Decision{Kind: Skip, Reason: "single_flight", Timing: timing}
	}
	if st.InFlight {
		return Decision{Kind: Skip, Reason: "in_flight", Timing: timing}
	}
	if IsPendingAckActive(st, nowMs) {
		return Decision{Kind: Skip, Reason: "pending_ack", Timing: timing}
	}

	if st.UsedCount >= in.Policy.MaxCount {
		return Decision{Kind: Exhausted, Reason: "exhausted", Timing: timing}
	}

	if isFixed {
		if timing.IdleSec < fixedTriggerAtSec {
			return Decision{Kind: Skip, Reason: "not_due", Timing: timing}
		}
	} else {
		if timing.RemSec > effectiveTriggerLeadSec {
			return Decision{Kind: Skip, Reason: "not_due", Timing: timing}
		}
	}

	cooldownMs := AutoCooldownMs
	if in.Manual {
		cooldownMs = ManualCooldownMs
	}
	lastCooldownTs := st.LastSentTs
	if st.LastAttemptTs > lastCooldownTs {
		lastCooldownTs = st.LastAttemptTs
	}
	if lastCooldownTs > 0 && nowMs-lastCooldownTs < cooldownMs {
		return Decision{Kind: Skip, Reason: "cooldown", Timing: timing}
	}

	if in.ShortCliffBlocked {
		return Decision{Kind: PauseShortCliff, Reason: "short_cliff_churn", Timing: timing}
	}

	if !isFixed {
		effMinRem := EffectiveMinRemainSec(in.MinRemainSec, deliveryCompSec, effectiveTriggerLeadSec)
		if effMinRem > 0 && timing.RemSec <= effMinRem {
			return Decision{Kind: NarrowMargin, Reason: "narrow_margin", Timing: timing}
		}
	}

	return Decision{Kind: Fire, Reason: "fire", Timing: timing}
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
