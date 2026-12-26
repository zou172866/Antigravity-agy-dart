package lease

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
)

type Severity uint8

const (
	SeverityIdle Severity = iota
	SeverityActive
	SeveritySuspect
	SeverityStalled
	SeveritySnoozed
)

func (s Severity) String() string {
	switch s {
	case SeverityIdle:
		return "idle"
	case SeverityActive:
		return "active"
	case SeveritySuspect:
		return "suspect"
	case SeverityStalled:
		return "stalled"
	case SeveritySnoozed:
		return "snoozed"
	default:
		return "unknown"
	}
}

func ParseSeverity(s string) (Severity, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "idle":
		return SeverityIdle, true
	case "active":
		return SeverityActive, true
	case "suspect":
		return SeveritySuspect, true
	case "stalled":
		return SeverityStalled, true
	case "snoozed":
		return SeveritySnoozed, true
	default:
		return SeverityIdle, false
	}
}

func (s Severity) MarshalJSON() ([]byte, error) {
	return json.Marshal(s.String())
}

func (s *Severity) UnmarshalJSON(data []byte) error {
	var str string
	if err := json.Unmarshal(data, &str); err != nil {
		return err
	}
	parsed, ok := ParseSeverity(str)
	if !ok {
		return fmt.Errorf("lease: invalid severity %q", str)
	}
	*s = parsed
	return nil
}

type ThresholdConfig struct {
	SuspectRatio     float64
	SubagentSec      int
	ToolCmdSec       int
	ToolFastSec      int
	LlmCompoundSec   int
	LlmReasoningSec  int
	LlmMultimodalSec int
	LlmHighSec       int
	LlmLowSec        int
}

type Observation struct {
	TranscriptGrowthTs int64
	ChildHeartbeatTs   int64
	StoreActivityTs    int64
	SleepGraceMs       int64
	Platform           string
}

type Assessment struct {
	Severity    Severity
	Raw         Severity
	Bucket      string
	CauseID     string
	SilentMs    int64
	SilentSec   int
	StalledSec  int
	SuspectSec  int
	ProgressPct float64
	IncidentKey string
}

func Thresholds(l Lease, _ Observation, cfg ThresholdConfig) (stalledSec, suspectSec int) {
	stalledSec, suspectSec, _ = thresholdsWithBucket(l, cfg)
	return stalledSec, suspectSec
}

func thresholdsWithBucket(l Lease, cfg ThresholdConfig) (stalledSec, suspectSec int, bucket string) {
	if l.Phase == Idle {
		return 0, 0, "idle"
	}

	ratio := cfg.SuspectRatio
	if ratio <= 0 || math.IsNaN(ratio) || math.IsInf(ratio, 0) {
		ratio = 0.6
	}
	if ratio < 0.25 {
		ratio = 0.25
	} else if ratio > 0.95 {
		ratio = 0.95
	}

	var rawStalled int
	switch l.Phase {
	case SubagentBG:
		rawStalled = posOrDefault(cfg.SubagentSec, 1200)
		bucket = "subagent_bg"
	case ToolRunning:
		isSlowCmd := l.ActiveToolKind == "sync_cmd" ||
			l.ActiveToolKind == "mcp_long" ||
			l.ActiveTool == "run_command" ||
			longMcpToolRE.MatchString(l.ActiveTool) ||
			slowGenToolRE.MatchString(l.ActiveTool)
		if isSlowCmd {
			rawStalled = posOrDefault(cfg.ToolCmdSec, 300)
			if l.ActiveToolKind == "mcp_long" {
				bucket = "tool_mcp_long"
			} else {
				bucket = "tool_sync_cmd"
			}
		} else {
			rawStalled = posOrDefault(cfg.ToolFastSec, 90)
			switch l.ActiveToolKind {
			case "read":
				bucket = "tool_read"
			case "host":
				bucket = "tool_host"
			default:
				bucket = "tool_mcp_fast"
			}
		}
	default:
		ctx := l.ContextTokens
		media := l.MediaCount
		highReasoning := IsHighReasoningModel(l.Model) ||
			l.Subphase == "reasoning" ||
			l.Subphase == "reasoning_compound"

		switch {
		case ctx >= 500_000 ||
			(highReasoning && (ctx >= 250_000 || (ctx >= 100_000 && media > 0))) ||
			l.Subphase == "reasoning_compound":
			rawStalled = posOrDefault(cfg.LlmCompoundSec, 900)
			bucket = "llm_reasoning_compound"
		case highReasoning:
			rawStalled = posOrDefault(cfg.LlmReasoningSec, 600)
			bucket = "llm_reasoning"
		case ctx >= 250_000 || l.Subphase == "ultra_high_ctx":
			rawStalled = posOrDefault(cfg.LlmReasoningSec, 600)
			bucket = "llm_ultra_high_ctx"
		case (ctx >= 150_000 && media > 0) ||
			(ctx >= 100_000 && media >= 3) ||
			l.Subphase == "multimodal_high_ctx":
			rawStalled = posOrDefault(cfg.LlmMultimodalSec, 360)
			bucket = "llm_multimodal_high_ctx"
		case ctx >= 120_000 ||
			l.IsCompactCmd ||
			l.Subphase == "high_ctx" ||
			l.Subphase == "compact":
			rawStalled = posOrDefault(cfg.LlmHighSec, 240)
			if l.IsCompactCmd || l.Subphase == "compact" {
				bucket = "llm_compact"
			} else {
				bucket = "llm_high_ctx"
			}
		default:
			rawStalled = posOrDefault(cfg.LlmLowSec, 120)
			bucket = "llm_low_ctx"
		}

		if l.IsSubagent {
			subFloor := posOrDefault(cfg.SubagentSec, 1200)
			if subFloor > rawStalled {
				rawStalled = subFloor
			}
			bucket = "subagent_llm"
		}
	}

	safeStalled := rawStalled
	if safeStalled < 10 {
		safeStalled = 10
	}
	suspectSec = int(math.Round(float64(safeStalled) * ratio))
	if suspectSec > safeStalled-1 {
		suspectSec = safeStalled - 1
	}
	if suspectSec < 5 {
		suspectSec = 5
	}
	return safeStalled, suspectSec, bucket
}

func Assess(l Lease, o Observation, cfg ThresholdConfig, nowMs int64) Assessment {
	if l.Phase == Idle {
		return Assessment{
			Severity: SeverityIdle,
			Raw:      SeverityIdle,
			Bucket:   "idle",
		}
	}

	stalledSec, suspectSec, bucket := thresholdsWithBucket(l, cfg)
	leaseAnchorTs := l.LastHeartbeatTs
	if leaseAnchorTs <= 0 {
		leaseAnchorTs = l.UpdatedTs
	}
	if leaseAnchorTs <= 0 {
		leaseAnchorTs = nowMs
	}

	childHb := o.ChildHeartbeatTs
	if childHb > nowMs {
		childHb = nowMs
	}
	nonHookTs := max64(o.TranscriptGrowthTs, childHb, o.StoreActivityTs)

	leaseSilentMs := nowMs - leaseAnchorTs - o.SleepGraceMs
	if leaseSilentMs < 0 {
		leaseSilentMs = 0
	}

	silentMs := leaseSilentMs
	if nonHookTs > 0 {
		nonHookSilentMs := nowMs - nonHookTs
		if nonHookSilentMs < 0 {
			nonHookSilentMs = 0
		}
		if o.SleepGraceMs == 0 && leaseAnchorTs > nowMs {
			silentMs = nonHookSilentMs
		} else if nonHookSilentMs < leaseSilentMs {
			silentMs = nonHookSilentMs
		}
	}

	silentSec := int(math.Max(0, math.Round(float64(silentMs)/1000.0)))
	var progressPct float64
	if stalledSec > 0 {
		pct := (float64(silentSec) / float64(stalledSec)) * 100.0
		if pct > 100 {
			pct = 100
		}
		progressPct = math.Round(pct*10) / 10
	}

	raw := SeverityActive
	if silentSec >= stalledSec {
		raw = SeverityStalled
	} else if silentSec >= suspectSec {
		raw = SeveritySuspect
	}

	sev := raw
	if raw != SeverityActive && l.AckedUntilTs > nowMs {
		sev = SeveritySnoozed
	}

	var causeID string
	var incidentKey string
	if raw == SeveritySuspect || raw == SeverityStalled {
		causeID = DiagnoseStallCause(l)
		anchor := l.PhaseChangedTs
		if anchor <= 0 {
			anchor = l.UpdatedTs
		}
		incidentKey = fmt.Sprintf("%s:%d:%s:%s:%s", l.ConversationID, anchor, l.Phase, raw, causeID)
	}

	return Assessment{
		Severity:    sev,
		Raw:         raw,
		Bucket:      bucket,
		CauseID:     causeID,
		SilentMs:    silentMs,
		SilentSec:   silentSec,
		StalledSec:  stalledSec,
		SuspectSec:  suspectSec,
		ProgressPct: progressPct,
		IncidentKey: incidentKey,
	}
}

func DiagnoseStallCause(l Lease) string {
	if l.Phase == ToolRunning && (l.ActiveToolKind == "sync_cmd" || l.ActiveTool == "run_command") {
		return "terminal_eof_or_interactive"
	}

	bare := ExtractBareToolName(l.ActiveTool)
	isSlowGen := slowGenToolRE.MatchString(bare)
	isExplicitNonMcp := l.ActiveToolKind == "read" ||
		l.ActiveToolKind == "host" ||
		l.ActiveToolKind == "sync_cmd" ||
		isSlowGen
	colonIdx := strings.LastIndex(l.ActiveTool, ":")
	colonPrefix := ""
	if colonIdx > 0 {
		colonPrefix = strings.TrimSpace(l.ActiveTool[:colonIdx])
	}
	lowerActive := strings.ToLower(l.ActiveTool)
	hasMcpName := strings.HasPrefix(lowerActive, "call_mcp_tool") ||
		strings.HasPrefix(lowerActive, "mcp_") ||
		strings.HasPrefix(lowerActive, "ctx_") ||
		(colonIdx > 0 && !hostNamespaceRE.MatchString(colonPrefix)) ||
		knownMcpToolRE.MatchString(bare)

	if l.Phase == ToolRunning && (((l.ActiveToolKind == "mcp" || l.ActiveToolKind == "mcp_long") && !isSlowGen) ||
		(!isExplicitNonMcp && hasMcpName)) {
		return "mcp_tool_blocked"
	}
	if l.Phase == ToolRunning {
		return "host_tool_blocked"
	}
	if l.Phase == SubagentBG || (l.IsSubagent && l.Phase == LLMInflight) {
		return "subagent_or_bg_stalled"
	}

	highReasoning := IsHighReasoningModel(l.Model) || l.Subphase == "reasoning" || l.Subphase == "reasoning_compound"
	isCompound := l.ContextTokens >= 500_000 ||
		l.Subphase == "reasoning_compound" ||
		(highReasoning && (l.ContextTokens >= 250_000 || (l.ContextTokens >= 100_000 && l.MediaCount > 0)))
	if l.Phase == LLMInflight && isCompound {
		return "auto_compact_deadlock"
	}
	if l.Phase == LLMInflight && (highReasoning || l.ContextTokens >= 120_000 || l.IsCompactCmd || l.Subphase == "high_ctx" || l.Subphase == "ultra_high_ctx" || l.Subphase == "multimodal_high_ctx" || l.Subphase == "compact") {
		return "llm_high_ctx_or_reasoning"
	}
	return "llm_upstream_stall"
}

func posOrDefault(v, def int) int {
	if v > 0 {
		return v
	}
	return def
}
