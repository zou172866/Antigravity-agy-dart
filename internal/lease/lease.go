package lease

import (
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"

	"agy-dart/internal/identity"
)

const (
	MaxPendingSlowCalls  = 8
	preToolSlowWindowMs  = 60_000
	postToolSlowWindowMs = 600_000
	causalFloorMaxAgeMs  = 30 * 60 * 1000
)

type Phase uint8

const (
	Idle Phase = iota
	LLMInflight
	ToolRunning
	SubagentBG
)

func (p Phase) String() string {
	switch p {
	case Idle:
		return "IDLE"
	case LLMInflight:
		return "LLM_INFLIGHT"
	case ToolRunning:
		return "TOOL_RUNNING"
	case SubagentBG:
		return "SUBAGENT_BG"
	default:
		return "IDLE"
	}
}

func ParsePhase(s string) (Phase, bool) {
	switch strings.TrimSpace(s) {
	case "IDLE":
		return Idle, true
	case "LLM_INFLIGHT":
		return LLMInflight, true
	case "TOOL_RUNNING":
		return ToolRunning, true
	case "SUBAGENT_BG":
		return SubagentBG, true
	default:
		return Idle, false
	}
}

func (p Phase) MarshalJSON() ([]byte, error) {
	return json.Marshal(p.String())
}

func (p *Phase) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err != nil {
		return err
	}
	parsed, ok := ParsePhase(s)
	if !ok {
		*p = Idle
		return nil
	}
	*p = parsed
	return nil
}

type SlowCall struct {
	ID                string `json:"id"`
	ActiveTool        string `json:"activeTool"`
	ActiveToolKind    string `json:"activeToolKind"`
	ActiveToolSummary string `json:"activeToolSummary"`
	Subphase          string `json:"subphase"`
	PhaseChangedTs    int64  `json:"phaseChangedTs"`
}

type Lease struct {
	V                     int             `json:"v"`
	ConversationID        identity.ConvID `json:"conversationId"`
	RootSessionID         identity.ConvID `json:"rootSessionId"`
	ParentConversationID  identity.ConvID `json:"parentConversationId"`
	IsSubagent            bool            `json:"isSubagent"`
	BattleWorkerConfirmed bool            `json:"battleWorkerConfirmed,omitempty"`
	Phase                 Phase           `json:"phase"`
	Subphase              string          `json:"subphase"`
	StartedTs             int64           `json:"startedTs"`
	LastUserTurnTs        int64           `json:"lastUserTurnTs"`
	LastTurnSynthetic     bool            `json:"lastTurnSynthetic"`
	PhaseChangedTs        int64           `json:"phaseChangedTs"`
	UpdatedTs             int64           `json:"updatedTs"`
	LastHeartbeatTs       int64           `json:"lastHeartbeatTs"`
	HookEvent             string          `json:"hookEvent"`
	InvocationNum         *int            `json:"invocationNum"`
	InitialNumSteps       *int            `json:"initialNumSteps"`
	LastUserInput         string          `json:"lastUserInput"`
	IsCompactCmd          bool            `json:"isCompactCmd"`
	ActiveTool            string          `json:"activeTool"`
	ActiveToolKind        string          `json:"activeToolKind"`
	ActiveToolSummary     string          `json:"activeToolSummary"`
	ActiveToolCallID      string          `json:"activeToolCallId"`
	PendingSlowCalls      []SlowCall      `json:"pendingSlowCalls"`
	LastCompletedTool     string          `json:"lastCompletedTool"`
	LastCompletedToolTs   int64           `json:"lastCompletedToolTs"`
	Cwd                   string          `json:"cwd"`
	WorkspaceLabel        string          `json:"workspaceLabel"`
	ConvTitle             string          `json:"convTitle"`
	TranscriptPath        string          `json:"transcriptPath"`
	TranscriptMtimeMs     int64           `json:"transcriptMtimeMs"`
	TranscriptSize        int64           `json:"transcriptSize"`
	ContextTokens         int             `json:"contextTokens"`
	WindowTokens          int             `json:"windowTokens"`
	WarnTokens            int             `json:"warnTokens"`
	CriticalTokens        int             `json:"criticalTokens"`
	Watermark             string          `json:"watermark"`
	CompactAdvice         string          `json:"compactAdvice"`
	MediaCount            int             `json:"mediaCount"`
	Model                 string          `json:"model"`
	CacheTtlSec           int             `json:"cacheTtlSec"`
	TtlSource             string          `json:"ttlSource"`
	IdleAnchorTs          int64           `json:"idleAnchorTs"`
	CacheOriginTs         int64           `json:"cacheOriginTs"`
	LastLlmStartTs        int64           `json:"lastLlmStartTs"`
	StopReason            string          `json:"stopReason"`
	AckedUntilTs          int64           `json:"ackedUntilTs"`
}

type ToolArgs map[string]any

type ToolClass struct {
	Name         string
	Kind         string
	IsBackground bool
	Summary      string
	Tier         int
}

type Event interface{ isEvent() }

type PreInvocation struct {
	InvocationNum *int
	InitialSteps  *int
	UserInput     string
	IsCompactCmd  bool
	Synthetic     bool
	Subphase      string
	CacheOriginTs int64
	Model         string
	ContextTokens int
	MediaCount    int
}

type PreToolUse struct {
	Allowed    bool
	ToolCallID string
	Tool       ToolClass
}

type PostToolUse struct {
	ToolCallID   string
	Tool         ToolClass
	LaunchedBG   bool
	ResponseText string
	EventTs      int64
}

type Stop struct {
	Reason        string
	Error         string
	FullyIdle     *bool
	CacheOriginTs int64
}

type SidecarHeal struct {
	ExpectUpdatedTs int64
	ExpectPhase     Phase
	Subphase        string
	StopReason      string
	CacheOriginTs   int64
	TranscriptPath  string
	TranscriptMtime int64
	TranscriptSize  int64
}

type StaleRetire struct {
	ExpectUpdatedTs int64
	ExpectPhase     Phase
	Cause           string
}

type UserClear struct {
	Disabled bool
}

func (PreInvocation) isEvent() {}
func (PreToolUse) isEvent()    {}
func (PostToolUse) isEvent()   {}
func (Stop) isEvent()          {}
func (SidecarHeal) isEvent()   {}
func (StaleRetire) isEvent()   {}
func (UserClear) isEvent()     {}

var (
	subagentToolRE = regexp.MustCompile(
		`(?i)^(?:subagent|task|agent|delegate|call_subagent|invoke_subagent|run_workflow|schedule|manage_task|send_message|browser_subagent|spawn_subagent|run_subagent)$`,
	)
	subagentSuffixRE = regexp.MustCompile(`(?i)(?:^|_)(?:subagent|delegate|schedule|manage_task)$`)
	longMcpToolRE    = regexp.MustCompile(`(?i)^(?:ctx_execute|ctx_batch|run_checks)$`)
	slowGenToolRE    = regexp.MustCompile(`(?i)^(?:generate_image|image_generator)$`)
	knownMcpToolRE   = regexp.MustCompile(
		`(?i)^(?:ctx_execute|ctx_batch|ctx_index|ctx_search|ctx_resume|ctx_stats|ctx_doctor|ctx_purge|batch_search|apply_edits|read_slices|run_checks|list_resources|read_resource)$`,
	)
	hostNamespaceRE = regexp.MustCompile(`(?i)^(?:default_api|builtin|host|antigravity|core|native)$`)
	bgCapableToolRE = regexp.MustCompile(`(?i)^(?:run_command|schedule|manage_task|invoke_subagent|run_workflow|swarm)$`)
	bgResponseRE    = regexp.MustCompile(
		`(?i)\b(?:tool is running as a background task|running as a background task|background task with task id|running in the background as (?:a )?task|running in the background|background task id\s*:|task id\s*:\s*[A-Za-z0-9._-]+)\b`,
	)
	mcpPrefixRE     = regexp.MustCompile(`^mcp_+[^_]+_+(.+)$`)
	knownMcpTailRE  = regexp.MustCompile(`(?:^|_)(ctx_execute|ctx_batch|ctx_index|ctx_search|ctx_resume|ctx_stats|ctx_doctor|ctx_purge|batch_search|apply_edits|read_slices|run_checks)$`)
	swarmBgActionRE = regexp.MustCompile(`(?i)^(?:add|wait|spawn|start)$`)

	lowOrMedEffortRE     = regexp.MustCompile(`(?i)(?:^|[-_/\s(])(?:low|medium|med|minimal)(?:$|[-_/\s)])`)
	highReasoningModelRE = regexp.MustCompile(
		`(?i)(?:^|[-_/\s(])(?:high|xhigh)(?:$|[-_/\s)])|thinking|(?:^|[-_/\s(])o[134](?:$|[-_/\s.)])|deepseek[-_/\s]?r1|(?:^|[-_/\s(])(?:opus|fable)(?:$|[-_/\s).\d])|gemini[-_/\s]?4(?:[-_/\s.])?(?:carbon|argon|neon)(?:$|[-_/\s.\d])|orchestrator[-_/\s._]*neon`,
	)
)

func IsHighReasoningModel(model string) bool {
	trimmed := strings.TrimSpace(model)
	if trimmed == "" {
		return false
	}
	if lowOrMedEffortRE.MatchString(trimmed) {
		return false
	}
	return highReasoningModelRE.MatchString(trimmed)
}

func DeriveLLMSubphase(contextTokens, mediaCount int, isCompactCmd bool, model string) string {
	highReasoning := IsHighReasoningModel(model)
	if contextTokens >= 500_000 || (highReasoning && (contextTokens >= 250_000 || (contextTokens >= 100_000 && mediaCount > 0))) {
		return "reasoning_compound"
	}
	if highReasoning {
		return "reasoning"
	}
	if contextTokens >= 250_000 {
		return "ultra_high_ctx"
	}
	if (contextTokens >= 150_000 && mediaCount > 0) || (contextTokens >= 100_000 && mediaCount >= 3) {
		return "multimodal_high_ctx"
	}
	if isCompactCmd {
		return "compact"
	}
	if contextTokens >= 120_000 {
		return "high_ctx"
	}
	return "normal"
}

func ToolTimeoutTier(toolKind string, phase Phase) int {
	if phase == SubagentBG || toolKind == "subagent" || toolKind == "async_cmd" {
		return 4
	}
	if toolKind == "sync_cmd" || toolKind == "mcp_long" {
		return 3
	}
	if toolKind == "mcp" {
		return 2
	}
	if toolKind == "read" || toolKind == "host" {
		return 1
	}
	return 0
}

func ExtractBareToolName(rawName string) string {
	name := unwrapQuoted(rawName)
	if name == "" {
		return ""
	}
	afterColon := name
	if idx := strings.LastIndex(name, ":"); idx >= 0 {
		afterColon = name[idx+1:]
	}
	if m := mcpPrefixRE.FindStringSubmatch(afterColon); len(m) == 2 {
		tail := m[1]
		if km := knownMcpTailRE.FindStringSubmatch(tail); len(km) == 2 {
			return km[1]
		}
		return tail
	}
	return afterColon
}

func ClassifyTool(name string, args ToolArgs) ToolClass {
	return ClassifyToolWithBypass(name, args, 2000)
}

func ClassifyToolWithBypass(name string, args ToolArgs, asyncBypassMs int) ToolClass {
	effectiveName := strings.TrimSpace(name)
	effectiveArgs := args
	if effectiveArgs == nil {
		effectiveArgs = ToolArgs{}
	}

	rawBare := ExtractBareToolName(effectiveName)
	wasCallMcpTool := rawBare == "call_mcp_tool"
	if wasCallMcpTool {
		mcpTool := unwrapQuoted(argStr(effectiveArgs, "ToolName", "toolName"))
		mcpServer := unwrapQuoted(argStr(effectiveArgs, "ServerName", "serverName"))
		effectiveArgs = parseArgsObj(effectiveArgs["Arguments"], effectiveArgs["arguments"])
		switch {
		case mcpTool != "":
			effectiveName = mcpTool
		case mcpServer != "":
			effectiveName = "mcp:" + mcpServer
		default:
			effectiveName = "call_mcp_tool"
		}
	}

	colonIdx := strings.LastIndex(effectiveName, ":")
	colonPrefix := ""
	if colonIdx > 0 {
		colonPrefix = strings.TrimSpace(effectiveName[:colonIdx])
	}
	isNamespacedMcp := wasCallMcpTool ||
		strings.HasPrefix(strings.ToLower(effectiveName), "mcp_") ||
		(colonIdx > 0 && !hostNamespaceRE.MatchString(colonPrefix))

	bare := ExtractBareToolName(effectiveName)

	if !isNamespacedMcp && bare == "run_command" {
		cmd := argStr(effectiveArgs, "CommandLine", "commandLine", "command")
		isDaemon := argBool(effectiveArgs, "IsDaemon", "isDaemon")
		waitMs, hasWait := argInt(effectiveArgs, "WaitMsBeforeAsync", "waitMsBeforeAsync")
		isAsync := asyncBypassMs > 0 && hasWait && waitMs >= 0 && waitMs <= asyncBypassMs
		isBg := isDaemon || isAsync
		kind := "sync_cmd"
		if isBg {
			kind = "async_cmd"
		}
		return makeToolClass("run_command", kind, isBg, flattenText(cmd, 180))
	}

	if !isNamespacedMcp && (bare == "read_file" || bare == "view_file") {
		p := argStr(effectiveArgs, "Path", "path", "filePath", "AbsolutePath", "absolutePath")
		base := p
		if p != "" {
			clean := strings.TrimRight(strings.ReplaceAll(p, "\\", "/"), "/")
			if clean != "" {
				base = path.Base(clean)
			}
		}
		return makeToolClass(bare, "read", false, flattenText(base, 120))
	}

	action := argStr(effectiveArgs, "action", "Action")
	isSwarmBg := strings.EqualFold(bare, "swarm") && swarmBgActionRE.MatchString(action)
	if isSwarmBg || subagentToolRE.MatchString(bare) || subagentSuffixRE.MatchString(bare) {
		desc := argStr(effectiveArgs, "TaskId", "taskId", "Prompt", "prompt", "description", "workflow", "name", "code", "Action", "action")
		outName := bare
		if outName == "" {
			outName = effectiveName
		}
		if outName == "" {
			outName = "subagent"
		}
		return makeToolClass(outName, "subagent", true, flattenText(desc, 140))
	}

	if bare == "apply_edits" {
		if v := argStr(effectiveArgs, "verify"); v != "" {
			return makeToolClass("apply_edits", "mcp_long", false, flattenText(v, 160))
		}
	}

	if slowGenToolRE.MatchString(bare) {
		desc := argStr(effectiveArgs, "ImageName", "imageName", "Prompt", "prompt")
		return makeToolClass(bare, "mcp_long", false, flattenText(desc, 160))
	}

	if longMcpToolRE.MatchString(bare) {
		var desc string
		if bare == "ctx_execute" {
			desc = argStr(effectiveArgs, "intent", "summary", "description")
		} else {
			desc = argStr(effectiveArgs, "intent")
		}
		if desc == "" {
			desc = argStr(effectiveArgs, "file")
		}
		if desc == "" {
			desc = formatCommandsSummary(effectiveArgs["commands"])
		}
		if desc == "" {
			desc = argStr(effectiveArgs, "language")
		}
		return makeToolClass(bare, "mcp_long", false, flattenText(desc, 160))
	}

	fallbackDesc := argStr(effectiveArgs, "Path", "path", "TargetFile", "targetFile", "SearchPath", "DirectoryPath", "query", "url", "command")
	isMcpTool := isNamespacedMcp || knownMcpToolRE.MatchString(bare)
	kind := "host"
	if isMcpTool {
		kind = "mcp"
	}
	outName := bare
	if outName == "" {
		outName = effectiveName
	}
	if outName == "" {
		outName = "tool"
	}
	return makeToolClass(outName, kind, false, flattenText(fallbackDesc, 140))
}

func makeToolClass(name, kind string, isBg bool, summary string) ToolClass {
	phase := ToolRunning
	if isBg {
		phase = SubagentBG
	}
	return ToolClass{
		Name:         name,
		Kind:         kind,
		IsBackground: isBg,
		Summary:      summary,
		Tier:         ToolTimeoutTier(kind, phase),
	}
}

func Transition(old Lease, ev Event, nowMs int64) (Lease, bool) {
	next := cloneLease(old)
	if next.V == 0 {
		next.V = 1
	}

	switch e := ev.(type) {
	case PreInvocation:
		return transitionPreInvocation(old, next, e, nowMs)
	case PreToolUse:
		return transitionPreToolUse(old, next, e, nowMs)
	case PostToolUse:
		return transitionPostToolUse(old, next, e, nowMs)
	case Stop:
		return transitionStop(old, next, e, nowMs)
	case SidecarHeal:
		return transitionSidecarHeal(old, next, e, nowMs)
	case StaleRetire:
		return transitionStaleRetire(old, next, e, nowMs)
	case UserClear:
		return transitionUserClear(next, e, nowMs)
	default:
		return old, false
	}
}

func transitionPreInvocation(old, next Lease, ev PreInvocation, nowMs int64) (Lease, bool) {
	if ev.ContextTokens > 0 {
		next.ContextTokens = ev.ContextTokens
	}
	if ev.MediaCount > 0 {
		next.MediaCount = ev.MediaCount
	}
	if m := strings.TrimSpace(ev.Model); m != "" {
		next.Model = truncStr(m, 96)
	}
	if ev.InvocationNum != nil {
		v := *ev.InvocationNum
		next.InvocationNum = &v
	}
	if ev.InitialSteps != nil {
		v := *ev.InitialSteps
		next.InitialNumSteps = &v
	}
	isMidTurn := ev.InvocationNum != nil && *ev.InvocationNum >= 1
	if strings.TrimSpace(ev.UserInput) != "" && !ev.Synthetic {
		next.LastUserInput = flattenText(ev.UserInput, 240)
		next.IsCompactCmd = ev.IsCompactCmd
	} else if !isMidTurn || ev.Synthetic {
		next.IsCompactCmd = false
	}

	next.Phase = LLMInflight
	if ev.Subphase != "" {
		next.Subphase = truncStr(ev.Subphase, 48)
	} else {
		next.Subphase = DeriveLLMSubphase(next.ContextTokens, next.MediaCount, next.IsCompactCmd, next.Model)
	}

	if !isMidTurn || old.StartedTs == 0 || old.Phase == Idle {
		next.StartedTs = nowMs
		if ev.Synthetic {
			next.LastTurnSynthetic = true
		} else {
			next.LastTurnSynthetic = false
			next.LastUserTurnTs = nowMs
		}
	} else if !ev.Synthetic && next.LastUserTurnTs == 0 && !next.LastTurnSynthetic {
		if next.StartedTs > 0 {
			next.LastUserTurnTs = next.StartedTs
		} else {
			next.LastUserTurnTs = nowMs
		}
	}

	next.PhaseChangedTs = nowMs
	next.IdleAnchorTs = nowMs
	next.LastLlmStartTs = nowMs
	if ev.CacheOriginTs > 0 {
		next.CacheOriginTs = ev.CacheOriginTs
	} else {
		next.CacheOriginTs = nowMs
	}
	clearActiveTool(&next)
	next.StopReason = ""
	stampHeartbeat(&next, old.LastHeartbeatTs, nowMs, "PreInvocation")
	return next, true
}

func transitionPreToolUse(old, next Lease, ev PreToolUse, nowMs int64) (Lease, bool) {
	toolCallID := truncStr(strings.TrimSpace(ev.ToolCallID), 80)
	incomingPhase := ToolRunning
	if ev.Tool.IsBackground {
		incomingPhase = SubagentBG
	}
	incomingTier := ToolTimeoutTier(ev.Tool.Kind, incomingPhase)
	existingTier := ToolTimeoutTier(old.ActiveToolKind, old.Phase)
	recentPendingSlow := extractLivePendingSlowCalls(old, nowMs, preToolSlowWindowMs)

	existingSlowRunning := (old.Phase == ToolRunning || old.Phase == SubagentBG) &&
		existingTier >= 3 &&
		old.PhaseChangedTs > 0 &&
		nowMs-old.PhaseChangedTs < preToolSlowWindowMs

	preserveLowerTierParallel := !ev.Tool.IsBackground &&
		existingSlowRunning &&
		incomingTier < existingTier &&
		ev.Tool.Name != old.ActiveTool

	var otherSlowOnDeny []SlowCall
	if !ev.Allowed && toolCallID != "" {
		otherSlowOnDeny = filterSlowCallsExcluding(recentPendingSlow, toolCallID)
	}

	switch {
	case preserveLowerTierParallel:
		next.Phase = old.Phase
		next.Subphase = old.Subphase
		next.ActiveTool = old.ActiveTool
		next.ActiveToolKind = old.ActiveToolKind
		next.ActiveToolSummary = old.ActiveToolSummary
		next.ActiveToolCallID = old.ActiveToolCallID
		next.PendingSlowCalls = recentPendingSlow
		next.PhaseChangedTs = old.PhaseChangedTs
	case len(otherSlowOnDeny) > 0:
		keep := pickSlowCall(otherSlowOnDeny, old.ActiveToolCallID)
		next.Phase = ToolRunning
		next.Subphase = orDefault(keep.Subphase, "sync_cmd")
		next.ActiveTool = keep.ActiveTool
		next.ActiveToolKind = keep.ActiveToolKind
		next.ActiveToolSummary = keep.ActiveToolSummary
		next.ActiveToolCallID = keep.ID
		next.PendingSlowCalls = otherSlowOnDeny
		if keep.PhaseChangedTs > 0 {
			next.PhaseChangedTs = keep.PhaseChangedTs
		} else {
			next.PhaseChangedTs = old.PhaseChangedTs
		}
	case !ev.Allowed:
		next.Phase = LLMInflight
		next.Subphase = DeriveLLMSubphase(next.ContextTokens, next.MediaCount, next.IsCompactCmd, next.Model)
		clearActiveTool(&next)
		next.PhaseChangedTs = nowMs
		next.LastLlmStartTs = nowMs
		next.CacheOriginTs = nowMs
	default:
		if ev.Tool.IsBackground {
			next.Phase = SubagentBG
			next.Subphase = truncStr(ev.Tool.Kind, 48)
			next.PendingSlowCalls = []SlowCall{}
		} else {
			next.Phase = ToolRunning
			if ev.Tool.Kind == "sync_cmd" || ev.Tool.Kind == "mcp_long" {
				next.Subphase = "sync_cmd"
			} else {
				next.Subphase = "read_or_mcp"
			}
			if incomingTier >= 3 && toolCallID != "" {
				filtered := filterSlowCallsExcluding(recentPendingSlow, toolCallID)
				filtered = append(filtered, SlowCall{
					ID:                toolCallID,
					ActiveTool:        truncStr(ev.Tool.Name, 80),
					ActiveToolKind:    truncStr(ev.Tool.Kind, 32),
					ActiveToolSummary: flattenText(ev.Tool.Summary, 180),
					Subphase:          next.Subphase,
					PhaseChangedTs:    nowMs,
				})
				if len(filtered) > MaxPendingSlowCalls {
					filtered = filtered[len(filtered)-MaxPendingSlowCalls:]
				}
				next.PendingSlowCalls = filtered
			} else {
				next.PendingSlowCalls = []SlowCall{}
			}
		}
		if old.StartedTs == 0 || old.Phase == Idle {
			next.StartedTs = nowMs
			if old.StartedTs == 0 && !next.IsSubagent {
				next.LastTurnSynthetic = false
				next.LastUserTurnTs = nowMs
			}
		}
		next.ActiveTool = truncStr(ev.Tool.Name, 80)
		next.ActiveToolKind = truncStr(ev.Tool.Kind, 32)
		next.ActiveToolSummary = flattenText(ev.Tool.Summary, 180)
		next.ActiveToolCallID = toolCallID
		next.PhaseChangedTs = nowMs
	}

	next.StopReason = ""
	stampHeartbeat(&next, old.LastHeartbeatTs, nowMs, "PreToolUse")
	return next, true
}

func isLatePostToolOnIdle(old Lease, eventTs int64) bool {
	if old.Phase != Idle {
		return false
	}
	existingStopTs := max64(old.UpdatedTs, old.PhaseChangedTs, old.IdleAnchorTs)
	return old.UpdatedTs >= eventTs || (old.HookEvent == "Stop" && existingStopTs >= eventTs)
}

func transitionPostToolUse(old, next Lease, ev PostToolUse, nowMs int64) (Lease, bool) {
	eventTs := ev.EventTs
	if eventTs <= 0 {
		eventTs = nowMs
	}
	if isLatePostToolOnIdle(old, eventTs) {
		return old, false
	}

	toolCallID := truncStr(strings.TrimSpace(ev.ToolCallID), 80)
	canCheckBgResp := !ev.Tool.IsBackground && ev.Tool.Kind != "mcp" && bgCapableToolRE.MatchString(ev.Tool.Name)
	launchedBg := ev.Tool.IsBackground || ev.LaunchedBG ||
		(canCheckBgResp && ev.ResponseText != "" && bgResponseRE.MatchString(ev.ResponseText))

	existingTier := ToolTimeoutTier(old.ActiveToolKind, old.Phase)
	completedTier := ToolTimeoutTier(ev.Tool.Kind, ToolRunning)
	livePendingSlow := extractLivePendingSlowCalls(old, nowMs, postToolSlowWindowMs)
	remainingPendingSlow := livePendingSlow
	if toolCallID != "" {
		remainingPendingSlow = filterSlowCallsExcluding(livePendingSlow, toolCallID)
	}
	matchedActiveByID := toolCallID != "" && old.ActiveToolCallID != "" && toolCallID == old.ActiveToolCallID

	preserveByPendingID := !launchedBg &&
		strings.TrimSpace(ev.Tool.Name) != "" &&
		toolCallID != "" &&
		old.Phase == ToolRunning &&
		existingTier >= 3 &&
		len(remainingPendingSlow) > 0

	preserveExistingSlowTool := !launchedBg &&
		!matchedActiveByID &&
		strings.TrimSpace(ev.Tool.Name) != "" &&
		(old.Phase == ToolRunning || old.Phase == SubagentBG) &&
		existingTier >= 3 &&
		completedTier < existingTier &&
		ev.Tool.Name != old.ActiveTool &&
		old.PhaseChangedTs > 0 &&
		nowMs-old.PhaseChangedTs < postToolSlowWindowMs

	completedTool := ev.Tool.Name
	if completedTool == "" {
		completedTool = old.ActiveTool
	}
	next.LastCompletedTool = truncStr(completedTool, 80)
	next.LastCompletedToolTs = nowMs
	next.IdleAnchorTs = nowMs

	switch {
	case launchedBg:
		next.Phase = SubagentBG
		if ev.Tool.Kind == "subagent" {
			next.Subphase = "subagent_bg"
		} else {
			next.Subphase = "bg_task"
		}
		next.ActiveTool = truncStr(ev.Tool.Name, 80)
		if ev.Tool.IsBackground {
			next.ActiveToolKind = truncStr(ev.Tool.Kind, 32)
		} else {
			next.ActiveToolKind = "async_cmd"
		}
		if ev.Tool.Summary != "" {
			next.ActiveToolSummary = flattenText(ev.Tool.Summary, 180)
		}
		next.ActiveToolCallID = toolCallID
		next.PendingSlowCalls = []SlowCall{}
		next.PhaseChangedTs = nowMs
	case preserveByPendingID:
		keep := pickSlowCall(remainingPendingSlow, old.ActiveToolCallID)
		next.Phase = ToolRunning
		next.Subphase = orDefault(keep.Subphase, orDefault(old.Subphase, "sync_cmd"))
		next.ActiveTool = keep.ActiveTool
		next.ActiveToolKind = keep.ActiveToolKind
		next.ActiveToolSummary = keep.ActiveToolSummary
		next.ActiveToolCallID = keep.ID
		next.PendingSlowCalls = remainingPendingSlow
		if keep.PhaseChangedTs > 0 {
			next.PhaseChangedTs = keep.PhaseChangedTs
		} else {
			next.PhaseChangedTs = old.PhaseChangedTs
		}
	case preserveExistingSlowTool:
		next.Phase = old.Phase
		next.Subphase = old.Subphase
		next.ActiveTool = old.ActiveTool
		next.ActiveToolKind = old.ActiveToolKind
		next.ActiveToolSummary = old.ActiveToolSummary
		next.ActiveToolCallID = old.ActiveToolCallID
		next.PendingSlowCalls = remainingPendingSlow
		next.PhaseChangedTs = old.PhaseChangedTs
	default:
		next.Phase = LLMInflight
		next.Subphase = DeriveLLMSubphase(next.ContextTokens, next.MediaCount, next.IsCompactCmd, next.Model)
		clearActiveTool(&next)
		next.PhaseChangedTs = nowMs
		next.LastLlmStartTs = nowMs
		next.CacheOriginTs = nowMs
	}

	if old.StartedTs == 0 || old.Phase == Idle {
		next.StartedTs = nowMs
	}
	next.StopReason = ""
	stampHeartbeat(&next, old.LastHeartbeatTs, nowMs, "PostToolUse")
	return next, true
}

func transitionStop(old, next Lease, ev Stop, nowMs int64) (Lease, bool) {
	rawReason := strings.TrimSpace(ev.Reason)
	rawErr := strings.TrimSpace(ev.Error)
	if rawReason == "" {
		if rawErr != "" {
			rawReason = "ERROR"
		} else {
			rawReason = "stop_hook"
		}
	}
	upper := strings.TrimPrefix(strings.ToUpper(rawReason), "EXECUTOR_TERMINATION_REASON_")
	isAbortOrError := upper == "USER_CANCELED" || upper == "USER_CANCELLED" || upper == "ERROR"

	formattedReason := rawReason
	if upper == "ERROR" && rawErr != "" {
		formattedReason = upper + ": " + rawErr
	}

	var turnFloorTs int64
	if old.StartedTs > 0 && old.StartedTs <= nowMs {
		turnFloorTs = old.StartedTs
	}
	causalFloorTs := ComputeCausalTurnLLMFloorTs(old, nowMs)
	resolvedOrigin := nowMs
	if ev.CacheOriginTs > 0 &&
		ev.CacheOriginTs <= nowMs+5_000 &&
		(turnFloorTs == 0 || ev.CacheOriginTs >= turnFloorTs-5_000) &&
		(causalFloorTs == 0 || ev.CacheOriginTs >= causalFloorTs-5_000) &&
		nowMs-ev.CacheOriginTs <= causalFloorMaxAgeMs {
		if ev.CacheOriginTs < nowMs {
			resolvedOrigin = ev.CacheOriginTs
		}
	} else if causalFloorTs > 0 {
		resolvedOrigin = causalFloorTs
	}

	next.Phase = Idle
	if ev.FullyIdle != nil && !*ev.FullyIdle && !isAbortOrError {
		next.Subphase = "stopped_bg_pending"
	} else {
		next.Subphase = "stopped"
	}
	clearActiveTool(&next)
	next.TranscriptSize = 0
	next.TranscriptMtimeMs = 0
	next.PhaseChangedTs = nowMs
	next.IdleAnchorTs = nowMs
	next.CacheOriginTs = resolvedOrigin
	next.LastLlmStartTs = 0
	next.StopReason = flattenText(formattedReason, 120)
	stampHeartbeat(&next, old.LastHeartbeatTs, nowMs, "Stop")
	return next, true
}

func transitionSidecarHeal(old, next Lease, ev SidecarHeal, nowMs int64) (Lease, bool) {
	if old.UpdatedTs != ev.ExpectUpdatedTs || old.Phase != ev.ExpectPhase {
		return old, false
	}
	next.Phase = Idle
	next.Subphase = orDefault(ev.Subphase, "self_healed")
	clearActiveTool(&next)
	next.StopReason = flattenText(orDefault(ev.StopReason, "transcript_terminal_self_heal"), 120)
	if ev.TranscriptPath != "" {
		next.TranscriptPath = truncStr(ev.TranscriptPath, 512)
	}
	if ev.TranscriptMtime > 0 {
		next.TranscriptMtimeMs = ev.TranscriptMtime
	}
	if ev.TranscriptSize > 0 {
		next.TranscriptSize = ev.TranscriptSize
	}
	next.PhaseChangedTs = nowMs
	next.IdleAnchorTs = nowMs
	switch {
	case ev.CacheOriginTs > 0 && ev.CacheOriginTs <= nowMs+5_000:
		if ev.CacheOriginTs < nowMs {
			next.CacheOriginTs = ev.CacheOriginTs
		} else {
			next.CacheOriginTs = nowMs
		}
	case old.LastLlmStartTs > 0 && old.LastLlmStartTs <= nowMs:
		next.CacheOriginTs = old.LastLlmStartTs
	default:
		next.CacheOriginTs = nowMs
	}
	next.LastLlmStartTs = 0
	next.UpdatedTs = nowMs
	next.LastHeartbeatTs = nowMs
	next.HookEvent = "SidecarHeal"
	next.AckedUntilTs = 0
	return next, true
}

func transitionStaleRetire(old, next Lease, ev StaleRetire, nowMs int64) (Lease, bool) {
	if old.UpdatedTs != ev.ExpectUpdatedTs || old.Phase != ev.ExpectPhase {
		return old, false
	}
	next.Phase = Idle
	next.Subphase = "stale_cleanup"
	clearActiveTool(&next)
	next.TranscriptSize = 0
	next.TranscriptMtimeMs = 0
	next.StopReason = flattenText(orDefault(ev.Cause, "stale_lease_expired"), 120)
	next.PhaseChangedTs = nowMs
	next.UpdatedTs = nowMs
	next.LastHeartbeatTs = nowMs
	next.HookEvent = "SidecarHeal"
	next.AckedUntilTs = 0
	return next, true
}

func transitionUserClear(next Lease, ev UserClear, nowMs int64) (Lease, bool) {
	next.Phase = Idle
	next.Subphase = "user_cleared"
	clearActiveTool(&next)
	if ev.Disabled {
		next.StopReason = "watchdog_disabled"
	} else {
		next.StopReason = "user_cleared"
	}
	next.PhaseChangedTs = nowMs
	next.IdleAnchorTs = nowMs
	next.LastLlmStartTs = 0
	next.UpdatedTs = nowMs
	next.LastHeartbeatTs = nowMs
	next.HookEvent = "UserClear"
	next.AckedUntilTs = 0
	return next, true
}

func ComputeCausalTurnLLMFloorTs(l Lease, nowMs int64) int64 {
	var turnFloor int64
	if l.StartedTs > 0 && l.StartedTs <= nowMs {
		turnFloor = l.StartedTs
	}
	var floor int64
	consider := func(ts int64) {
		if ts > 0 && ts <= nowMs && (turnFloor == 0 || ts >= turnFloor-1_000) && nowMs-ts <= causalFloorMaxAgeMs {
			if ts > floor {
				floor = ts
			}
		}
	}
	consider(l.LastLlmStartTs)
	consider(l.LastCompletedToolTs)
	if l.Phase == ToolRunning || l.Phase == SubagentBG {
		consider(l.PhaseChangedTs)
	}
	return floor
}

func extractLivePendingSlowCalls(l Lease, nowMs, maxAgeMs int64) []SlowCall {
	if l.Phase != ToolRunning {
		return []SlowCall{}
	}
	byID := make(map[string]SlowCall)
	order := make([]string, 0, MaxPendingSlowCalls)
	upsert := func(c SlowCall) {
		if c.ID == "" || ToolTimeoutTier(c.ActiveToolKind, ToolRunning) < 3 || c.ActiveTool == "" {
			return
		}
		if c.PhaseChangedTs <= 0 || nowMs-c.PhaseChangedTs >= maxAgeMs {
			return
		}
		if _, exists := byID[c.ID]; !exists {
			order = append(order, c.ID)
		}
		byID[c.ID] = c
	}
	for _, c := range l.PendingSlowCalls {
		upsert(c)
	}
	if l.ActiveToolCallID != "" && ToolTimeoutTier(l.ActiveToolKind, l.Phase) >= 3 &&
		l.PhaseChangedTs > 0 && nowMs-l.PhaseChangedTs < maxAgeMs {
		if _, exists := byID[l.ActiveToolCallID]; !exists {
			upsert(SlowCall{
				ID:                l.ActiveToolCallID,
				ActiveTool:        orDefault(l.ActiveTool, "run_command"),
				ActiveToolKind:    l.ActiveToolKind,
				ActiveToolSummary: l.ActiveToolSummary,
				Subphase:          orDefault(l.Subphase, "sync_cmd"),
				PhaseChangedTs:    l.PhaseChangedTs,
			})
		}
	}
	out := make([]SlowCall, 0, len(order))
	for _, id := range order {
		out = append(out, byID[id])
	}
	if len(out) > MaxPendingSlowCalls {
		out = out[len(out)-MaxPendingSlowCalls:]
	}
	return out
}

func filterSlowCallsExcluding(calls []SlowCall, excludeID string) []SlowCall {
	out := make([]SlowCall, 0, len(calls))
	for _, c := range calls {
		if c.ID != excludeID {
			out = append(out, c)
		}
	}
	return out
}

func pickSlowCall(calls []SlowCall, preferID string) SlowCall {
	for _, c := range calls {
		if c.ID == preferID {
			return c
		}
	}
	return calls[len(calls)-1]
}

func clearActiveTool(l *Lease) {
	l.ActiveTool = ""
	l.ActiveToolKind = ""
	l.ActiveToolSummary = ""
	l.ActiveToolCallID = ""
	l.PendingSlowCalls = []SlowCall{}
}

func stampHeartbeat(l *Lease, prevHb, nowMs int64, hookEvent string) {
	l.UpdatedTs = nowMs
	if prevHb > nowMs {
		l.LastHeartbeatTs = prevHb
	} else {
		l.LastHeartbeatTs = nowMs
	}
	l.HookEvent = hookEvent
	l.AckedUntilTs = 0
}

func cloneLease(l Lease) Lease {
	cp := l
	if l.InvocationNum != nil {
		v := *l.InvocationNum
		cp.InvocationNum = &v
	}
	if l.InitialNumSteps != nil {
		v := *l.InitialNumSteps
		cp.InitialNumSteps = &v
	}
	if l.PendingSlowCalls != nil {
		cp.PendingSlowCalls = make([]SlowCall, len(l.PendingSlowCalls))
		copy(cp.PendingSlowCalls, l.PendingSlowCalls)
	} else {
		cp.PendingSlowCalls = []SlowCall{}
	}
	return cp
}

func unwrapQuoted(s string) string {
	t := strings.TrimSpace(s)
	if len(t) >= 2 && strings.HasPrefix(t, `"`) && strings.HasSuffix(t, `"`) {
		var u string
		if err := json.Unmarshal([]byte(t), &u); err == nil {
			return strings.TrimSpace(u)
		}
		return strings.TrimSpace(t[1 : len(t)-1])
	}
	return t
}

func parseArgsObj(vals ...any) ToolArgs {
	for _, v := range vals {
		if v == nil {
			continue
		}
		if m, ok := v.(ToolArgs); ok && m != nil {
			return m
		}
		if m, ok := v.(map[string]any); ok && m != nil {
			return ToolArgs(m)
		}
		if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
			var parsed map[string]any
			if err := json.Unmarshal([]byte(s), &parsed); err == nil && parsed != nil {
				return ToolArgs(parsed)
			}
		}
	}
	return ToolArgs{}
}

func argStr(args ToolArgs, keys ...string) string {
	for _, k := range keys {
		if v, ok := args[k]; ok && v != nil {
			if s, ok := v.(string); ok {
				if t := strings.TrimSpace(s); t != "" {
					return t
				}
			}
		}
	}
	return ""
}

func argBool(args ToolArgs, keys ...string) bool {
	for _, k := range keys {
		if b, ok := args[k].(bool); ok && b {
			return true
		}
	}
	return false
}

func argInt(args ToolArgs, keys ...string) (int, bool) {
	for _, k := range keys {
		v, exists := args[k]
		if !exists || v == nil {
			continue
		}
		switch tv := v.(type) {
		case int:
			return tv, true
		case int64:
			return int(tv), true
		case float64:
			return int(tv), true
		case string:
			if n, err := strconv.Atoi(strings.TrimSpace(tv)); err == nil {
				return n, true
			}
		}
	}
	return 0, false
}

func formatCommandsSummary(v any) string {
	list, ok := v.([]any)
	if !ok || len(list) == 0 {
		return ""
	}
	parts := make([]string, 0, 3)
	for _, item := range list {
		if len(parts) >= 3 {
			break
		}
		switch tv := item.(type) {
		case string:
			if strings.TrimSpace(tv) != "" {
				parts = append(parts, strings.TrimSpace(tv))
			}
		case map[string]any:
			if s := argStr(ToolArgs(tv), "name", "command"); s != "" {
				parts = append(parts, s)
			}
		}
	}
	return strings.Join(parts, ", ")
}

func flattenText(raw string, maxBytes int) string {
	if raw == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(raw))
	prevSpace := false
	for _, r := range raw {
		if r < 0x20 || r == 0x7f {
			if !prevSpace {
				b.WriteByte(' ')
				prevSpace = true
			}
			continue
		}
		if r == ' ' {
			if !prevSpace {
				b.WriteByte(' ')
				prevSpace = true
			}
			continue
		}
		prevSpace = false
		b.WriteRune(r)
	}
	flat := strings.TrimSpace(b.String())
	if flat == "" || len(flat) <= maxBytes {
		return flat
	}
	if maxBytes <= 3 {
		return truncStr(flat, maxBytes)
	}
	return truncStr(flat, maxBytes-3) + "..."
}

func truncStr(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	cut := 0
	for i := range s {
		if i > maxBytes {
			break
		}
		cut = i
	}
	return s[:cut]
}

func orDefault(s, def string) string {
	if s != "" {
		return s
	}
	return def
}

func max64(vals ...int64) int64 {
	var m int64
	for _, v := range vals {
		if v > m {
			m = v
		}
	}
	return m
}

func (s SlowCall) String() string {
	return fmt.Sprintf("%s(%s)", s.ActiveTool, s.ID)
}
