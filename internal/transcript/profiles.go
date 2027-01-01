package transcript

import (
	"agy-dart/internal/lazyre"
	"math"
	"strings"
	"time"
)

const (
	DefaultCacheTTLSec            = 300
	ContextWarnTokens             = 130000
	ContextCriticalTokens         = 160000
	MinCacheableContextTokens     = 4000
	BustDropRatio                 = 0.70
	DefaultCacheDiscountRate      = 0.90
	DefaultInputPricePer1M        = 2.50
	DefaultCacheWriteMultiplier   = 1.0
	HighReasoningSoftCompactRatio = 0.50

	warnWindowRatio        = 0.65
	criticalWindowRatio    = 0.80
	coldCompactWindowRatio = 0.30
	delayHotWindowRatio    = 0.15
)

var gemini4CarbonPhase2Ms = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC).UnixMilli()

var (
	lowTierWordRE        = lazyre.New(`(?i)(?:^|[-_/\s(])low(?:$|[-_/\s)])`)
	lowOrMediumEffortRE  = lazyre.New(`(?i)(?:^|[-_/\s(])(?:low|medium|med|minimal)(?:$|[-_/\s)])`)
	highReasoningModelRE = lazyre.New(`(?i)(?:^|[-_/\s(])(?:high|xhigh)(?:$|[-_/\s)])|thinking|(?:^|[-_/\s(])o[134](?:$|[-_/\s.)])|deepseek[-_/\s]?r1|(?:^|[-_/\s(])(?:opus|fable)(?:$|[-_/\s).\d])|gemini[-_/\s]?4(?:[-_/\s.])?(?:carbon|argon|neon)(?:$|[-_/\s.\d[(])|orchestrator[-_/\s._]*neon`)

	reNeon             = lazyre.New(`(?i)(?:^|[-_/\s.])neon(?:$|[-_/\s.\d[(])`)
	reCarbonArgon      = lazyre.New(`(?i)(?:^|[-_/\s.])(?:carbon|argon)(?:$|[-_/\s.\d[(])|(?:^|[-_/\s.])gemini[-_/\s]?pro[-_/\s]?orchestrator(?:$|[-_/\s.\d[(])`)
	reHydrogen         = lazyre.New(`(?i)(?:^|[-_/\s.])hydrogen(?:$|[-_/\s.\d[(])|(?:^|[-_/\s.])gemini[-_/\s]?flash[-_/\s]?worker[-_/\s]?agy(?:$|[-_/\s.\d[(])`)
	reHelix            = lazyre.New(`(?i)(?:^|[-_/\s.])helix(?:$|[-_/\s.\d[(])`)
	reGemini3678Flash  = lazyre.New(`(?i)gemini[-_/\s]?3\.[678][-_/\s]?flash`)
	reGemini35FlashLt  = lazyre.New(`(?i)gemini[-_/\s]?3\.5[-_/\s]?flash[-_/\s]?lite`)
	reGemini35Flash    = lazyre.New(`(?i)gemini[-_/\s]?3\.5[-_/\s]?flash`)
	reGemini31Pro      = lazyre.New(`(?i)gemini[-_/\s]?3\.1[-_/\s]?pro|gemini[-_/\s]?pro[-_/\s]?(?:default|agent|b)\b`)
	reGemini25Pro      = lazyre.New(`(?i)gemini[-_/\s]?2\.5[-_/\s]?pro`)
	reGemini25FlashLt  = lazyre.New(`(?i)gemini[-_/\s]?2\.5[-_/\s]?flash[-_/\s]?lite`)
	reGemini25Flash    = lazyre.New(`(?i)gemini[-_/\s]?2\.5[-_/\s]?flash`)
	reGemini34         = lazyre.New(`(?i)gemini[-_/\s]?[34](?:\.\d+)?\b`)
	reGemini25         = lazyre.New(`(?i)gemini[-_/\s]?2\.5\b`)
	reClaudeFable52    = lazyre.New(`(?i)claude[-_/\s]?fable[-_/\s]?5[-_.]?2`)
	reClaudeOpus55     = lazyre.New(`(?i)(?:claude|orchestrator)[-_/\s]?opus[-_/\s]?5[-_.]?5`)
	reClaudeOpus45Plus = lazyre.New(`(?i)claude[-_/\s]?opus[-_/\s]?(?:4[-_.]?[5678]|5\b)`)
	reClaudeOpus4x     = lazyre.New(`(?i)(?:^|[^0-9])4[._-][5678](?:$|[^0-9])`)
	reClaudeSonnet55   = lazyre.New(`(?i)claude[-_/\s]?sonnet[-_/\s]?5[-_.]?5`)
	reClaudeHaiku55    = lazyre.New(`(?i)claude[-_/\s]?haiku[-_/\s]?5[-_.]?5`)
	reGPT54            = lazyre.New(`(?i)gpt[-_/\s]?5\.4\b`)
	reGPT5             = lazyre.New(`(?i)gpt[-_/\s]?5(?:\.\d+)?\b`)
	reGPT41            = lazyre.New(`(?i)gpt[-_/\s]?4\.1\b`)
	reGPT4o            = lazyre.New(`(?i)gpt[-_/\s]?4o\b`)

	reGemini4FlashWorker = lazyre.New(`(?i)flash[-_/\s]?worker[-_/\s]?agy(?:$|[-_/\s.\d[(])`)
	re1MTag              = lazyre.New(`(?i)(?:^|[-_/\s[(])(?:1m|1000k)\b`)
	reGemini4Codename    = lazyre.New(`(?i)(?:gemini[-_/\s]?4(?:\.\d+)?\b|(?:^|[-_/\s.])(?:neon|carbon|argon|hydrogen|helium|helix|gemini[-_/\s]?pro[-_/\s]?orchestrator|gemini[-_/\s]?flash[-_/\s]?worker[-_/\s]?agy)(?:$|[-_/\s.\d[(]))`)
	reOrchestratorOpus   = lazyre.New(`(?i)orchestrator[-_/\s]?opus`)
	reGemini3Profile     = lazyre.New(`(?i)gemini[-_/\s]?3(?:\.\d+)?\b`)
	reGemini2Profile     = lazyre.New(`(?i)gemini[-_/\s]?2(?:\.\d+)?\b`)
	reGemini15Profile    = lazyre.New(`(?i)gemini[-_/\s]?1\.5\b`)
	reOpenAIOProfile     = lazyre.New(`(?i)(?:^|[-_/\s])o[134](?:[-_/\s.]|$)`)
	reQwenLargeProfile   = lazyre.New(`(?i)qwen.*(?:coder|256k|3\b)`)
)

type profileSpec struct {
	id                       string
	match                    func(string) bool
	windowTokens             int
	reservedOutputTokens     int
	ttlSec                   int
	cacheDiscountRate        float64
	inputPer1M               float64
	minCacheableTokens       int
	minTurnDeltaForFullCache int
	cacheWriteMultiplier     float64
	cacheWrite1hMultiplier   float64
}

var modelCacheProfiles = []profileSpec{
	{
		id: "claude-1m",
		match: func(s string) bool {
			return (strings.Contains(s, "claude") || reOrchestratorOpus.MatchString(s)) && re1MTag.MatchString(s)
		},
		windowTokens:           1000000,
		ttlSec:                 300,
		cacheDiscountRate:      0.90,
		inputPer1M:             3.00,
		cacheWriteMultiplier:   1.25,
		cacheWrite1hMultiplier: 2.0,
	},
	{
		id: "claude-200k",
		match: func(s string) bool {
			return strings.Contains(s, "claude") || reOrchestratorOpus.MatchString(s)
		},
		windowTokens:           200000,
		ttlSec:                 300,
		cacheDiscountRate:      0.90,
		inputPer1M:             3.00,
		cacheWriteMultiplier:   1.25,
		cacheWrite1hMultiplier: 2.0,
	},
	{
		id: "gemini-flash-1m",
		match: func(s string) bool {
			return strings.Contains(s, "gemini") && strings.Contains(s, "flash") && !reGemini4FlashWorker.MatchString(s)
		},
		windowTokens:           1000000,
		ttlSec:                 300,
		cacheDiscountRate:      0.90,
		inputPer1M:             0.30,
		cacheWriteMultiplier:   1.0,
		cacheWrite1hMultiplier: 1.0,
	},
	{
		id:                       "gemini-4-1m",
		match:                    func(s string) bool { return reGemini4Codename.MatchString(s) && re1MTag.MatchString(s) },
		windowTokens:             1000000,
		ttlSec:                   300,
		cacheDiscountRate:        0.95,
		inputPer1M:               2.00,
		minCacheableTokens:       4096,
		minTurnDeltaForFullCache: 2050,
		cacheWriteMultiplier:     1.0,
		cacheWrite1hMultiplier:   1.0,
	},
	{
		id:                       "gemini-4-512k",
		match:                    func(s string) bool { return reGemini4Codename.MatchString(s) },
		windowTokens:             512000,
		ttlSec:                   300,
		cacheDiscountRate:        0.95,
		inputPer1M:               2.00,
		minCacheableTokens:       4096,
		minTurnDeltaForFullCache: 2050,
		cacheWriteMultiplier:     1.0,
		cacheWrite1hMultiplier:   1.0,
	},
	{
		id:                     "gemini-3-1m",
		match:                  func(s string) bool { return reGemini3Profile.MatchString(s) },
		windowTokens:           1000000,
		ttlSec:                 300,
		cacheDiscountRate:      0.90,
		inputPer1M:             2.00,
		minCacheableTokens:     4096,
		cacheWriteMultiplier:   1.0,
		cacheWrite1hMultiplier: 1.0,
	},
	{
		id:                     "gemini-2.5-1m",
		match:                  func(s string) bool { return reGemini2Profile.MatchString(s) },
		windowTokens:           1000000,
		ttlSec:                 300,
		cacheDiscountRate:      0.75,
		inputPer1M:             1.25,
		minCacheableTokens:     2048,
		cacheWriteMultiplier:   1.0,
		cacheWrite1hMultiplier: 1.0,
	},
	{
		id:                     "gemini-1.5-1m",
		match:                  func(s string) bool { return reGemini15Profile.MatchString(s) },
		windowTokens:           1000000,
		ttlSec:                 300,
		cacheDiscountRate:      0.75,
		inputPer1M:             1.25,
		cacheWriteMultiplier:   1.0,
		cacheWrite1hMultiplier: 1.0,
	},
	{
		id:                     "gemini-1m",
		match:                  func(s string) bool { return strings.Contains(s, "gemini") && re1MTag.MatchString(s) },
		windowTokens:           1000000,
		ttlSec:                 300,
		cacheDiscountRate:      0.90,
		inputPer1M:             2.00,
		cacheWriteMultiplier:   1.0,
		cacheWrite1hMultiplier: 1.0,
	},
	{
		id:                     "gpt-4.1-1m",
		match:                  func(s string) bool { return reGPT41.MatchString(s) },
		windowTokens:           1000000,
		ttlSec:                 300,
		cacheDiscountRate:      0.75,
		inputPer1M:             2.00,
		cacheWriteMultiplier:   1.0,
		cacheWrite1hMultiplier: 1.0,
	},
	{
		id:                     "gpt-5-400k",
		match:                  func(s string) bool { return reGPT5.MatchString(s) },
		windowTokens:           400000,
		ttlSec:                 300,
		cacheDiscountRate:      0.90,
		inputPer1M:             1.25,
		cacheWriteMultiplier:   1.0,
		cacheWrite1hMultiplier: 1.0,
	},
	{
		id:                     "gpt-4o-128k",
		match:                  func(s string) bool { return reGPT4o.MatchString(s) },
		windowTokens:           128000,
		ttlSec:                 300,
		cacheDiscountRate:      0.50,
		inputPer1M:             2.50,
		cacheWriteMultiplier:   1.0,
		cacheWrite1hMultiplier: 1.0,
	},
	{
		id:                     "openai-o-200k",
		match:                  func(s string) bool { return reOpenAIOProfile.MatchString(s) },
		windowTokens:           200000,
		ttlSec:                 300,
		cacheDiscountRate:      0.75,
		inputPer1M:             2.00,
		cacheWriteMultiplier:   1.0,
		cacheWrite1hMultiplier: 1.0,
	},
	{
		id:                     "deepseek-1m",
		match:                  func(s string) bool { return strings.Contains(s, "deepseek") && re1MTag.MatchString(s) },
		windowTokens:           1000000,
		reservedOutputTokens:   256000,
		ttlSec:                 600,
		cacheDiscountRate:      0.90,
		inputPer1M:             0.28,
		cacheWriteMultiplier:   1.0,
		cacheWrite1hMultiplier: 1.0,
	},
	{
		id:                     "deepseek-128k",
		match:                  func(s string) bool { return strings.Contains(s, "deepseek") },
		windowTokens:           128000,
		ttlSec:                 600,
		cacheDiscountRate:      0.90,
		inputPer1M:             0.28,
		cacheWriteMultiplier:   1.0,
		cacheWrite1hMultiplier: 1.0,
	},
	{
		id:                     "qwen-256k",
		match:                  func(s string) bool { return reQwenLargeProfile.MatchString(s) },
		windowTokens:           256000,
		ttlSec:                 300,
		cacheDiscountRate:      0.80,
		inputPer1M:             0.80,
		cacheWriteMultiplier:   1.0,
		cacheWrite1hMultiplier: 1.0,
	},
	{
		id:                     "qwen-128k",
		match:                  func(s string) bool { return strings.Contains(s, "qwen") },
		windowTokens:           128000,
		ttlSec:                 300,
		cacheDiscountRate:      0.80,
		inputPer1M:             0.40,
		cacheWriteMultiplier:   1.0,
		cacheWrite1hMultiplier: 1.0,
	},
}

var defaultProfileSpec = profileSpec{
	id:                     "default-200k",
	windowTokens:           200000,
	ttlSec:                 DefaultCacheTTLSec,
	cacheDiscountRate:      DefaultCacheDiscountRate,
	inputPer1M:             DefaultInputPricePer1M,
	minCacheableTokens:     MinCacheableContextTokens,
	cacheWriteMultiplier:   DefaultCacheWriteMultiplier,
	cacheWrite1hMultiplier: DefaultCacheWriteMultiplier,
}

type ModelProfile struct {
	ID                       string
	WindowTokens             int
	ReservedOutputTokens     int
	EffectiveInputWindow     int
	TTLSec                   int
	CacheDiscountRate        float64
	InputPer1M               float64
	CacheReadPer1M           float64
	OutputPer1M              float64
	MinCacheableTokens       int
	MinTurnDeltaForFullCache int
	CacheWriteMultiplier     float64
	CacheWrite1hMultiplier   float64
	WarnTokens               int
	CriticalTokens           int
	ColdCompactTokens        int
	DelayHotMinTokens        int
}

type ModelProfileOptions struct {
	WindowTokens    int
	MaxOutputTokens int
	AtMs            int64
}

func matchProfileSpec(raw string) profileSpec {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return defaultProfileSpec
	}
	lower := strings.ToLower(trimmed)
	for _, p := range modelCacheProfiles {
		if p.match(lower) {
			return p
		}
	}
	return defaultProfileSpec
}

type canonicalRates struct {
	inputPer1M             float64
	cacheDiscountRate      float64
	cacheReadPer1M         float64
	outputPer1M            float64
	cacheWriteMultiplier   float64
	cacheWrite1hMultiplier float64
}

func resolveCanonicalRates(rawModel string, matched profileSpec, atMs int64) canonicalRates {
	phase2 := true
	if atMs > 0 {
		phase2 = atMs >= gemini4CarbonPhase2Ms
	}
	r := canonicalRates{
		inputPer1M:             matched.inputPer1M,
		cacheDiscountRate:      matched.cacheDiscountRate,
		cacheWriteMultiplier:   matched.cacheWriteMultiplier,
		cacheWrite1hMultiplier: matched.cacheWrite1hMultiplier,
	}
	r.cacheReadPer1M = math.Round(r.inputPer1M*(1-r.cacheDiscountRate)*1e6) / 1e6
	r.outputPer1M = math.Round(r.inputPer1M*5*1e6) / 1e6

	lower := strings.ToLower(strings.TrimSpace(rawModel))
	if lower == "" {
		return r
	}
	switch {
	case reNeon.MatchString(lower):
		r.inputPer1M, r.cacheDiscountRate, r.cacheReadPer1M, r.outputPer1M = 3.0, 0.95, 0.15, 15.0
		r.cacheWriteMultiplier, r.cacheWrite1hMultiplier = 1.0, 1.0
	case reCarbonArgon.MatchString(lower):
		if phase2 {
			r.inputPer1M, r.cacheReadPer1M, r.outputPer1M = 4.0, 0.2, 20.0
		} else {
			r.inputPer1M, r.cacheReadPer1M, r.outputPer1M = 2.0, 0.1, 10.0
		}
		r.cacheDiscountRate = 0.95
		r.cacheWriteMultiplier, r.cacheWrite1hMultiplier = 1.0, 1.0
	case reHydrogen.MatchString(lower):
		r.inputPer1M, r.cacheDiscountRate, r.cacheReadPer1M, r.outputPer1M = 1.5, 0.95, 0.075, 7.5
		r.cacheWriteMultiplier, r.cacheWrite1hMultiplier = 1.0, 1.0
	case reHelix.MatchString(lower):
		r.inputPer1M, r.cacheDiscountRate, r.cacheReadPer1M, r.outputPer1M = 0.3, 0.95, 0.015, 2.5
		r.cacheWriteMultiplier, r.cacheWrite1hMultiplier = 1.0, 1.0
	case reGemini3678Flash.MatchString(lower):
		r.cacheDiscountRate = 0.90
		if lowTierWordRE.MatchString(lower) {
			r.inputPer1M, r.cacheReadPer1M, r.outputPer1M = 0.3, 0.03, 2.5
		} else {
			r.inputPer1M, r.cacheReadPer1M, r.outputPer1M = 0.75, 0.075, 3.75
		}
		r.cacheWriteMultiplier, r.cacheWrite1hMultiplier = 1.0, 1.0
	case reGemini35FlashLt.MatchString(lower):
		r.inputPer1M, r.cacheDiscountRate, r.cacheReadPer1M, r.outputPer1M = 0.3, 0.90, 0.03, 2.5
		r.cacheWriteMultiplier, r.cacheWrite1hMultiplier = 1.0, 1.0
	case reGemini35Flash.MatchString(lower):
		r.inputPer1M, r.cacheDiscountRate, r.cacheReadPer1M, r.outputPer1M = 1.5, 0.90, 0.15, 9.0
		r.cacheWriteMultiplier, r.cacheWrite1hMultiplier = 1.0, 1.0
	case reGemini31Pro.MatchString(lower):
		r.inputPer1M, r.cacheDiscountRate, r.cacheReadPer1M, r.outputPer1M = 2.0, 0.90, 0.2, 12.0
		r.cacheWriteMultiplier, r.cacheWrite1hMultiplier = 1.0, 1.0
	case reGemini25Pro.MatchString(lower):
		r.inputPer1M, r.cacheDiscountRate, r.cacheReadPer1M, r.outputPer1M = 1.25, 0.75, 0.3125, 10.0
		r.cacheWriteMultiplier, r.cacheWrite1hMultiplier = 1.0, 1.0
	case reGemini25FlashLt.MatchString(lower):
		r.inputPer1M, r.cacheDiscountRate, r.cacheReadPer1M, r.outputPer1M = 0.1, 0.90, 0.01, 0.4
		r.cacheWriteMultiplier, r.cacheWrite1hMultiplier = 1.0, 1.0
	case reGemini25Flash.MatchString(lower):
		r.inputPer1M, r.cacheDiscountRate, r.cacheReadPer1M, r.outputPer1M = 0.3, 0.90, 0.03, 2.5
		r.cacheWriteMultiplier, r.cacheWrite1hMultiplier = 1.0, 1.0
	case reClaudeFable52.MatchString(lower):
		r.inputPer1M, r.cacheDiscountRate, r.cacheReadPer1M, r.outputPer1M = 8.0, 0.975, 0.2, 40.0
		r.cacheWriteMultiplier, r.cacheWrite1hMultiplier = 1.25, 2.0
	case reClaudeOpus55.MatchString(lower):
		r.inputPer1M, r.cacheDiscountRate, r.cacheReadPer1M, r.outputPer1M = 4.0, 0.95, 0.2, 20.0
		r.cacheWriteMultiplier, r.cacheWrite1hMultiplier = 1.25, 2.0
	case reClaudeOpus45Plus.MatchString(lower) || (strings.Contains(lower, "claude") && strings.Contains(lower, "opus") && reClaudeOpus4x.MatchString(lower)):
		r.inputPer1M, r.cacheDiscountRate, r.cacheReadPer1M, r.outputPer1M = 5.0, 0.90, 0.5, 25.0
		r.cacheWriteMultiplier, r.cacheWrite1hMultiplier = 1.25, 2.0
	case reClaudeSonnet55.MatchString(lower):
		r.inputPer1M, r.cacheDiscountRate, r.cacheReadPer1M, r.outputPer1M = 2.0, 0.95, 0.1, 10.0
		r.cacheWriteMultiplier, r.cacheWrite1hMultiplier = 1.25, 2.0
	case reClaudeHaiku55.MatchString(lower):
		r.inputPer1M, r.cacheDiscountRate, r.cacheReadPer1M, r.outputPer1M = 0.1, 0.90, 0.01, 0.5
		r.cacheWriteMultiplier, r.cacheWrite1hMultiplier = 1.25, 2.0
	case strings.Contains(lower, "claude") && strings.Contains(lower, "haiku"):
		r.inputPer1M, r.cacheDiscountRate, r.cacheReadPer1M, r.outputPer1M = 1.0, 0.90, 0.1, 5.0
		r.cacheWriteMultiplier, r.cacheWrite1hMultiplier = 1.25, 2.0
	case strings.Contains(lower, "claude") && strings.Contains(lower, "sonnet"):
		r.inputPer1M, r.cacheDiscountRate, r.cacheReadPer1M, r.outputPer1M = 3.0, 0.90, 0.3, 15.0
		r.cacheWriteMultiplier, r.cacheWrite1hMultiplier = 1.25, 2.0
	case (strings.Contains(lower, "claude") || strings.Contains(lower, "orchestrator")) && strings.Contains(lower, "opus"):
		r.inputPer1M, r.cacheDiscountRate, r.cacheReadPer1M, r.outputPer1M = 15.0, 0.90, 1.5, 75.0
		r.cacheWriteMultiplier, r.cacheWrite1hMultiplier = 1.25, 2.0
	case reGPT54.MatchString(lower):
		r.inputPer1M, r.cacheDiscountRate, r.cacheReadPer1M, r.outputPer1M = 2.5, 0.90, 0.25, 15.0
		r.cacheWriteMultiplier, r.cacheWrite1hMultiplier = 1.0, 1.0
	case reGPT5.MatchString(lower):
		r.inputPer1M, r.cacheDiscountRate, r.cacheReadPer1M, r.outputPer1M = 1.25, 0.90, 0.125, 10.0
		r.cacheWriteMultiplier, r.cacheWrite1hMultiplier = 1.0, 1.0
	case reGPT41.MatchString(lower):
		r.inputPer1M, r.cacheDiscountRate, r.cacheReadPer1M, r.outputPer1M = 2.0, 0.75, 0.5, 8.0
		r.cacheWriteMultiplier, r.cacheWrite1hMultiplier = 1.0, 1.0
	case reGPT4o.MatchString(lower):
		r.inputPer1M, r.cacheDiscountRate, r.cacheReadPer1M, r.outputPer1M = 2.5, 0.50, 1.25, 10.0
		r.cacheWriteMultiplier, r.cacheWrite1hMultiplier = 1.0, 1.0
	}
	return r
}

func ResolveModelProfile(modelName string, opts ...ModelProfileOptions) ModelProfile {
	var opt ModelProfileOptions
	if len(opts) > 0 {
		opt = opts[0]
	}
	raw := strings.TrimSpace(modelName)
	matched := matchProfileSpec(raw)
	rates := resolveCanonicalRates(raw, matched, opt.AtMs)

	minCacheable := matched.minCacheableTokens
	if matched.id == "gemini-flash-1m" && raw != "" {
		if reGemini34.MatchString(raw) {
			minCacheable = 4096
		} else if reGemini25.MatchString(raw) {
			minCacheable = 2048
		}
	}
	minCacheable = positiveOr(minCacheable, MinCacheableContextTokens)

	windowTokens := positiveOr(opt.WindowTokens, matched.windowTokens)
	reserved := 0
	if matched.reservedOutputTokens > 0 && float64(matched.reservedOutputTokens) < float64(windowTokens)*0.5 {
		reserved = matched.reservedOutputTokens
	}
	if opt.MaxOutputTokens > 0 && float64(opt.MaxOutputTokens) < float64(windowTokens)*0.5 {
		reserved = opt.MaxOutputTokens
	}
	effective := max(4096, windowTokens-reserved)

	return ModelProfile{
		ID:                       matched.id,
		WindowTokens:             windowTokens,
		ReservedOutputTokens:     reserved,
		EffectiveInputWindow:     effective,
		TTLSec:                   matched.ttlSec,
		CacheDiscountRate:        rates.cacheDiscountRate,
		InputPer1M:               rates.inputPer1M,
		CacheReadPer1M:           rates.cacheReadPer1M,
		OutputPer1M:              rates.outputPer1M,
		MinCacheableTokens:       minCacheable,
		MinTurnDeltaForFullCache: matched.minTurnDeltaForFullCache,
		CacheWriteMultiplier:     rates.cacheWriteMultiplier,
		CacheWrite1hMultiplier:   rates.cacheWrite1hMultiplier,
		WarnTokens:               int(math.Round(float64(effective) * warnWindowRatio)),
		CriticalTokens:           int(math.Round(float64(effective) * criticalWindowRatio)),
		ColdCompactTokens:        int(math.Round(float64(effective) * coldCompactWindowRatio)),
		DelayHotMinTokens:        int(math.Round(float64(effective) * delayHotWindowRatio)),
	}
}

type ContextPolicyInput struct {
	Model                string
	ContextTokens        int
	ConfigWindowTokens   int
	ConfigWarnTokens     int
	ConfigCriticalTokens int
	FallbackWindowTokens int // Used only when Model is empty and ConfigWindowTokens <= 0.
	MaxOutputTokens      int
	AtMs                 int64
}

type ContextPolicyResult struct {
	Profile        ModelProfile
	WindowTokens   int
	WarnTokens     int
	CriticalTokens int
	ContextPct     int
	Watermark      string
}

// ResolveContextPolicy computes the effective window, thresholds, utilization
// percentage, and watermark from one shared precedence rule across hooks,
// sidecar snapshots, and cache diagnostics.
func ResolveContextPolicy(in ContextPolicyInput) ContextPolicyResult {
	winOverride := in.ConfigWindowTokens
	if winOverride <= 0 && strings.TrimSpace(in.Model) == "" && in.FallbackWindowTokens > 0 {
		winOverride = in.FallbackWindowTokens
	}
	prof := ResolveModelProfile(in.Model, ModelProfileOptions{
		WindowTokens:    winOverride,
		MaxOutputTokens: in.MaxOutputTokens,
		AtMs:            in.AtMs,
	})
	warnTok := prof.WarnTokens
	if in.ConfigWarnTokens > 0 {
		warnTok = in.ConfigWarnTokens
	}
	critTok := prof.CriticalTokens
	if in.ConfigCriticalTokens > 0 {
		critTok = in.ConfigCriticalTokens
	}
	ctxTok := max(0, in.ContextTokens)
	pct := 0
	wm := "ok"
	if ctxTok > 0 {
		if prof.WindowTokens > 0 {
			pct = int(math.Round(float64(ctxTok*100) / float64(prof.WindowTokens)))
			pct = max(0, min(100, pct))
		}
		switch {
		case ctxTok >= critTok:
			wm = "critical"
		case ctxTok >= warnTok:
			wm = "warn"
		}
	}
	return ContextPolicyResult{
		Profile:        prof,
		WindowTokens:   prof.WindowTokens,
		WarnTokens:     warnTok,
		CriticalTokens: critTok,
		ContextPct:     pct,
		Watermark:      wm,
	}
}

func IsHighReasoningModel(model string) bool {
	trimmed := strings.TrimSpace(model)
	if trimmed == "" {
		return false
	}
	if lowOrMediumEffortRE.MatchString(trimmed) {
		return false
	}
	return highReasoningModelRE.MatchString(trimmed)
}

type StepCost struct {
	InputUSD        float64 // Uncached input plus cache reads and writes.
	TotalUSD        float64
	ThinkingUSD     float64
	CacheSavingsUSD float64
	InputPer1M      float64
	CacheReadPer1M  float64
	OutputPer1M     float64
}

func ComputeStepCostUSD(usage StepUsage, modelName string, atMs int64) StepCost {
	return ResolveModelProfile(modelName, ModelProfileOptions{AtMs: atMs}).stepCostUSD(usage)
}

func (p ModelProfile) stepCostUSD(usage StepUsage) StepCost {
	inTok := float64(max(0, usage.InputTokens))
	readTok := float64(max(0, usage.CacheReadTokens))
	createTok := float64(max(0, usage.CacheCreationTokens))
	create1h := float64(min(max(0, usage.CacheCreationTokens), max(0, usage.CacheCreation1hTokens)))
	create5m := math.Max(0, createTok-create1h)
	thinkTok := float64(max(0, usage.ThinkingTokens))
	outTok := float64(max(0, usage.OutputTokens))

	uncachedUSD := (inTok / 1e6) * p.InputPer1M
	cacheReadUSD := (readTok / 1e6) * p.CacheReadPer1M
	cacheWriteUSD := (create5m/1e6)*p.InputPer1M*p.CacheWriteMultiplier +
		(create1h/1e6)*p.InputPer1M*p.CacheWrite1hMultiplier
	thinkingUSD := (thinkTok / 1e6) * p.OutputPer1M
	totalOut := outTok + thinkTok
	if usage.OutputIncludesThinking {
		totalOut = math.Max(outTok, thinkTok)
	}
	outputUSD := (totalOut / 1e6) * p.OutputPer1M
	inputUSD := uncachedUSD + cacheReadUSD + cacheWriteUSD
	savingsUSD := math.Max(0, (readTok/1e6)*(p.InputPer1M-p.CacheReadPer1M))

	return StepCost{
		InputUSD:        inputUSD,
		TotalUSD:        inputUSD + outputUSD,
		ThinkingUSD:     thinkingUSD,
		CacheSavingsUSD: savingsUSD,
		InputPer1M:      p.InputPer1M,
		CacheReadPer1M:  p.CacheReadPer1M,
		OutputPer1M:     p.OutputPer1M,
	}
}

type CacheWarmthInput struct {
	CurrentContextTokens       int
	IdleSeconds                *float64
	TTLSec                     int
	WeightedHitRate            float64
	WarnTokens                 int
	CriticalTokens             int
	ColdCompactTokens          int
	DelayHotMinTokens          int
	MinCacheableTokens         int
	CompactionCount            int
	PostCompactRetentionRatio  *float64
	LoopCritical               bool
	HighReasoning              bool
	ThinkingCostSharePct       float64
	EffectiveInputWindowTokens int
}

type CacheWarmthResult struct {
	Temperature   string
	CompactAdvice string
}

func positiveOr(value, fallback int) int {
	if value > 0 {
		return value
	}
	return fallback
}

func ComputeCacheWarmth(in CacheWarmthInput) CacheWarmthResult {
	ctxTok := max(0, in.CurrentContextTokens)
	ttl := positiveOr(in.TTLSec, DefaultCacheTTLSec)
	warnTok := positiveOr(in.WarnTokens, ContextWarnTokens)
	critTok := positiveOr(in.CriticalTokens, ContextCriticalTokens)
	coldMin := positiveOr(in.ColdCompactTokens, 60000)
	delayMin := positiveOr(in.DelayHotMinTokens, 30000)
	minCacheable := positiveOr(in.MinCacheableTokens, MinCacheableContextTokens)

	temp := "cold"
	if ctxTok >= minCacheable && in.IdleSeconds != nil && !math.IsNaN(*in.IdleSeconds) && !math.IsInf(*in.IdleSeconds, 0) {
		idle := *in.IdleSeconds
		if idle < float64(min(60, ttl)) {
			temp = "hot"
		} else if idle < float64(ttl) {
			temp = "warm"
		}
	}

	isSoftZone := false
	if in.HighReasoning && in.EffectiveInputWindowTokens > 0 {
		softThresh := int(math.Round(float64(in.EffectiveInputWindowTokens) * HighReasoningSoftCompactRatio))
		isSoftZone = ctxTok >= softThresh && (temp == "cold" || in.ThinkingCostSharePct >= 60)
	}

	preferFresh := in.CompactionCount >= 2 ||
		(in.PostCompactRetentionRatio != nil && *in.PostCompactRetentionRatio >= 0.45 && in.CompactionCount >= 1) ||
		in.LoopCritical

	advice := "none"
	switch {
	case (ctxTok >= critTok || (ctxTok >= warnTok && temp == "cold") || isSoftZone) && preferFresh:
		advice = "handoff_fresh_window"
	case ctxTok >= critTok:
		advice = "critical_compact"
	case isSoftZone:
		advice = "high_reasoning_purify"
	case temp == "cold" && ctxTok >= coldMin:
		advice = "opportunistic_cold_compact"
	case temp != "cold" && in.WeightedHitRate >= 0.85 && ctxTok >= delayMin:
		advice = "delay_hot_cache"
	}

	return CacheWarmthResult{
		Temperature:   temp,
		CompactAdvice: advice,
	}
}
