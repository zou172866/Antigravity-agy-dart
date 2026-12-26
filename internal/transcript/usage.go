package transcript

import (
	"agy-dart/internal/lazyre"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
)

type StepUsage struct {
	InputTokens            int
	CacheReadTokens        int
	CacheReadReported      bool
	CacheCreationTokens    int
	CacheCreation1hTokens  int
	OutputTokens           int
	ThinkingTokens         int
	ContextTokens          int
	OutputIncludesThinking bool
}

var (
	reNonOpenAIModel  = lazyre.New(`(?i)(?:^|[-_/\s.(])(?:claude|anthropic|sonnet|opus|haiku|fable|gemini|neon|carbon|argon|hydrogen|helium|helix)(?:$|[-_/\s.\d[()])|claude[-_/\s]|gemini[-_/\s]`)
	reSwarmWorkerRole = lazyre.New(`(?i)^(?:swarm[-_ ]?)?worker$`)

	reSystemMsgPreamble = lazyre.New(`(?i)The following is a <SYSTEM_MESSAGE> not actually sent by the user\.[^\n]*`)
	reSystemMsgBlock    = lazyre.New(`(?is)<SYSTEM_MESSAGE>.*?</SYSTEM_MESSAGE>`)
	reT3InstrBlock      = lazyre.New(`(?is)<t3_code_instructions>.*?</t3_code_instructions>`)
	reT3InstrTrunc      = lazyre.New(`(?is)<t3_code_instructions>[\s\S]*$`)
	reUserReqBlock      = lazyre.New(`(?is)<USER_REQUEST>(.*?)</USER_REQUEST>`)
	reSlashCompact      = lazyre.New(`(?i)^\s*/compact(?:\s|$)`)
	reExplicitCompact   = lazyre.New(`(?i)(?:COMPACT|TRUNCAT|CHECKPOINT|CONTEXT_SUMMARY|CONVERSATION_SUMMARY|CONTEXT_RESET)`)
	reCompactionSystem  = lazyre.New(`(?i)(?:(?:^|\n)\s*(?:(?:checkpoint:\s*)?#\s*resuming\s+from\s+a\s+compaction\b|conversation\s+(?:was\s+|has\s+been\s+)?compacted|context\s+(?:was\s+|has\s+been\s+)?(?:compacted|summarized|truncated)|summary\s+of\s+(?:the\s+)?(?:previous|earlier)\s+conversation|earlier\s+conversation\s+summary|<conversation_summary>|<context_summary>|\[(?:conversation\s+)?compacted\b|\[conversation\s+summary\b)|this\s+session\s+is\s+being\s+continued\s+from\s+a\s+previous\s+conversation|the\s+conversation\s+history\s+(?:was|has\s+been)\s+(?:compacted|truncated|summarized))`)
)

func toNonNegInt(v any) (int, bool) {
	switch x := v.(type) {
	case float64:
		if !math.IsNaN(x) && !math.IsInf(x, 0) && x >= 0 {
			return int(math.Round(x)), true
		}
	case int:
		if x >= 0 {
			return x, true
		}
	case int64:
		if x >= 0 {
			return int(x), true
		}
	case json.Number:
		if f, err := x.Float64(); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) && f >= 0 {
			return int(math.Round(f)), true
		}
	case string:
		trimmed := strings.TrimSpace(x)
		if trimmed == "" {
			return 0, false
		}
		if f, err := strconv.ParseFloat(trimmed, 64); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) && f >= 0 {
			return int(math.Round(f)), true
		}
	}
	return 0, false
}

func fieldInt(m map[string]any, key string) (int, bool) {
	if m == nil {
		return 0, false
	}
	v, ok := m[key]
	if !ok || v == nil {
		return 0, false
	}
	return toNonNegInt(v)
}

func firstPosOrNonNeg(vals ...any) (int, bool) {
	hasZero := false
	for _, v := range vals {
		n, ok := toNonNegInt(v)
		if !ok {
			continue
		}
		if n > 0 {
			return n, true
		}
		hasZero = true
	}
	if hasZero {
		return 0, true
	}
	return 0, false
}

func mapField(m map[string]any, key string) map[string]any {
	if m == nil {
		return nil
	}
	sub, _ := m[key].(map[string]any)
	return sub
}

func ExtractStepUsage(raw json.RawMessage, modelHint ...string) StepUsage {
	var step map[string]any
	if len(raw) == 0 || json.Unmarshal(raw, &step) != nil || step == nil {
		return StepUsage{}
	}
	hint := ""
	if len(modelHint) > 0 {
		hint = modelHint[0]
	}
	return extractStepUsageMap(step, hint)
}

// ExtractStepUsageMap extracts normalized token usage from a parsed transcript step map.
func ExtractStepUsageMap(step map[string]any, modelHint ...string) StepUsage {
	hint := ""
	if len(modelHint) > 0 {
		hint = modelHint[0]
	}
	return extractStepUsageMap(step, hint)
}

func extractStepUsageMap(step map[string]any, modelHint string) StepUsage {
	if step == nil {
		return StepUsage{}
	}
	msg := mapField(step, "message")
	usage := mapField(step, "usage")
	if usage == nil {
		usage = mapField(step, "usageMetadata")
	}
	if usage == nil {
		usage = mapField(step, "usage_metadata")
	}
	if usage == nil && msg != nil {
		usage = mapField(msg, "usage")
	}

	cacheCreationMap := mapField(usage, "cache_creation")
	inputDetails := mapField(usage, "input_tokens_details")
	promptDetails := mapField(usage, "prompt_tokens_details")
	compDetails := mapField(usage, "completion_tokens_details")
	outDetails := mapField(usage, "output_tokens_details")

	_, hasAnthStepRead := fieldInt(step, "cache_read_input_tokens")
	_, hasAnthUsageRead := fieldInt(usage, "cache_read_input_tokens")
	_, hasAnthStepCreate := fieldInt(step, "cache_creation_input_tokens")
	_, hasAnthUsageCreate := fieldInt(usage, "cache_creation_input_tokens")
	hasAnthropicCacheFields := hasAnthStepRead || hasAnthUsageRead || hasAnthStepCreate || hasAnthUsageCreate || cacheCreationMap != nil

	_, hasInDetailsCached := fieldInt(inputDetails, "cached_tokens")
	_, hasPromptDetailsCached := fieldInt(promptDetails, "cached_tokens")
	_, hasGeminiCachedCamel := fieldInt(usage, "cachedContentTokenCount")
	_, hasGeminiCachedSnake := fieldInt(usage, "cached_content_token_count")
	_, hasPromptCacheHit := fieldInt(usage, "prompt_cache_hit_tokens")

	hasInclusiveGatewayCacheDetails := !hasAnthropicCacheFields &&
		(hasInDetailsCached || hasPromptDetailsCached || hasGeminiCachedCamel || hasGeminiCachedSnake || hasPromptCacheHit)

	rawCacheRead, cacheReadReported := firstPosOrNonNeg(
		step["cache_read_tokens"],
		step["cache_read_input_tokens"],
		usage["cache_read_tokens"],
		usage["cache_read_input_tokens"],
		usage["cachedContentTokenCount"],
		usage["cached_content_token_count"],
		promptDetails["cached_tokens"],
		inputDetails["cached_tokens"],
		usage["prompt_cache_hit_tokens"],
	)
	cacheReadTokens := 0
	if cacheReadReported && rawCacheRead > 0 {
		cacheReadTokens = rawCacheRead
	}

	cacheCreate1h, _ := firstPosOrNonNeg(
		step["cache_creation_1h_tokens"],
		cacheCreationMap["ephemeral_1h_input_tokens"],
	)
	cacheCreate5m, _ := firstPosOrNonNeg(cacheCreationMap["ephemeral_5m_input_tokens"])
	rawCacheCreate, hasRawCreate := firstPosOrNonNeg(
		step["cache_creation_tokens"],
		step["cache_creation_input_tokens"],
		usage["cache_creation_tokens"],
		usage["cache_creation_input_tokens"],
	)
	cacheCreationTokens := cacheCreate5m + cacheCreate1h
	if hasRawCreate {
		cacheCreationTokens = rawCacheCreate
	}

	var disjointIn int
	var hasDisjointIn bool
	if hasInclusiveGatewayCacheDetails {
		disjointIn, hasDisjointIn = firstPosOrNonNeg(step["input_tokens"])
	} else {
		disjointIn, hasDisjointIn = firstPosOrNonNeg(step["input_tokens"], usage["input_tokens"])
	}

	var inclusivePromptVal any
	if hasInclusiveGatewayCacheDetails {
		inclusivePromptVal = usage["input_tokens"]
	}
	inclusivePrompt, hasInclusivePrompt := firstPosOrNonNeg(
		step["prompt_tokens"],
		step["promptTokenCount"],
		usage["prompt_tokens"],
		inclusivePromptVal,
		usage["promptTokenCount"],
		usage["prompt_token_count"],
	)

	inputTokens := 0
	if hasDisjointIn && (disjointIn > 0 || !hasInclusivePrompt) {
		inputTokens = disjointIn
	} else if hasInclusivePrompt {
		inputTokens = max(0, inclusivePrompt-cacheReadTokens-cacheCreationTokens)
	}

	topStepOut, hasTopStepOut := fieldInt(step, "output_tokens")
	usageOpenAIOut, hasUsageOpenAIOut := firstPosOrNonNeg(usage["output_tokens"], usage["completion_tokens"])
	outputFromUsageField := !(hasTopStepOut && topStepOut > 0) && hasUsageOpenAIOut && usageOpenAIOut > 0
	rawOutput, _ := firstPosOrNonNeg(
		step["output_tokens"],
		usage["output_tokens"],
		usage["completion_tokens"],
		usage["candidatesTokenCount"],
		usage["candidates_token_count"],
	)

	explicitThinking, hasExplicitThinking := firstPosOrNonNeg(
		step["thinking_tokens"],
		step["reasoning_tokens"],
		usage["thinking_tokens"],
		usage["thoughtsTokenCount"],
		usage["thoughts_token_count"],
		usage["reasoning_tokens"],
	)
	nestedOpenAIReasoning, hasNestedOpenAI := firstPosOrNonNeg(
		compDetails["reasoning_tokens"],
		outDetails["reasoning_tokens"],
	)
	thinkingFromOpenAIDetails := !(hasExplicitThinking && explicitThinking > 0) && hasNestedOpenAI && nestedOpenAIReasoning > 0
	thinkingTokens := explicitThinking
	if !(hasExplicitThinking && explicitThinking > 0) {
		if hasNestedOpenAI {
			thinkingTokens = nestedOpenAIReasoning
		}
	}

	rawStepModel := firstNonEmptyStr(
		strField(step, "model"),
		strField(step, "model_name"),
		strField(msg, "model"),
		modelHint,
	)
	isExplicitNonOpenAI := rawStepModel != "" && reNonOpenAIModel.MatchString(rawStepModel)

	_, gCand := fieldInt(usage, "candidatesTokenCount")
	_, gCandS := fieldInt(usage, "candidates_token_count")
	_, gThought := fieldInt(usage, "thoughtsTokenCount")
	_, gThoughtS := fieldInt(usage, "thoughts_token_count")
	_, gPrompt := fieldInt(usage, "promptTokenCount")
	_, gPromptS := fieldInt(usage, "prompt_token_count")
	hasGeminiFields := gCand || gCandS || gThought || gThoughtS || gPrompt || gPromptS || hasGeminiCachedCamel || hasGeminiCachedSnake

	isInclusiveOpenAI := thinkingFromOpenAIDetails &&
		outputFromUsageField &&
		!hasAnthropicCacheFields &&
		!hasGeminiFields &&
		!isExplicitNonOpenAI &&
		rawOutput >= thinkingTokens
	outputTokens := rawOutput
	if isInclusiveOpenAI {
		outputTokens = rawOutput - thinkingTokens
	}

	return StepUsage{
		InputTokens:           inputTokens,
		CacheReadTokens:       cacheReadTokens,
		CacheReadReported:     cacheReadReported,
		CacheCreationTokens:   cacheCreationTokens,
		CacheCreation1hTokens: cacheCreate1h,
		OutputTokens:          outputTokens,
		ThinkingTokens:        thinkingTokens,
		ContextTokens:         inputTokens + cacheReadTokens + cacheCreationTokens,
	}
}

func strField(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	s, _ := m[key].(string)
	return strings.TrimSpace(s)
}

func firstNonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

type CompactionKind string

const (
	CompactionBust     CompactionKind = "compaction_bust"
	CompactionShrink   CompactionKind = "context_shrink"
	CompactionSlash    CompactionKind = "slash_compact"
	CompactionExplicit CompactionKind = "explicit_compaction_step"
)

type CompactionSignal struct {
	Kind                           CompactionKind
	StepIndex                      int
	HasExplicitStepIndex           bool
	At                             string
	PrevCtxTokens                  int
	CurrCtxTokens                  int
	Stamp                          string
	CompactionEpisodeStale         bool
	CtxResumeDeliveredAfterCompact bool
}

func UnwrapUserRequestText(text string) string {
	if text == "" {
		return ""
	}
	cleaned := reT3InstrBlock.ReplaceAllString(text, "")
	cleaned = reT3InstrTrunc.ReplaceAllString(cleaned, "")
	if !strings.Contains(strings.ToLower(cleaned), "<user_request>") {
		return strings.TrimSpace(cleaned)
	}
	withoutSystem := reSystemMsgPreamble.ReplaceAllString(cleaned, "")
	withoutSystem = reSystemMsgBlock.ReplaceAllString(withoutSystem, "")
	matches := reUserReqBlock.FindAllStringSubmatch(withoutSystem, -1)
	if len(matches) == 0 {
		stripped := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(withoutSystem, "<USER_REQUEST>", ""), "</USER_REQUEST>", ""))
		return stripped
	}
	parts := make([]string, 0, len(matches))
	for _, m := range matches {
		if len(m) > 1 {
			inner := strings.TrimSpace(m[1])
			if strings.Contains(strings.ToLower(inner), "<user_request>") {
				inner = UnwrapUserRequestText(inner)
			}
			if inner != "" {
				parts = append(parts, inner)
			}
		}
	}
	return strings.Join(parts, "\n")
}

func IsSlashCompactText(text string) bool {
	if text == "" {
		return false
	}
	return reSlashCompact.MatchString(UnwrapUserRequestText(text))
}

func extractStepText(val any) string {
	switch x := val.(type) {
	case string:
		return x
	case []any:
		var sb strings.Builder
		for _, item := range x {
			switch it := item.(type) {
			case string:
				if sb.Len() > 0 {
					sb.WriteByte('\n')
				}
				sb.WriteString(it)
			case map[string]any:
				if t, _ := it["text"].(string); t != "" {
					if sb.Len() > 0 {
						sb.WriteByte('\n')
					}
					sb.WriteString(t)
				} else if c, _ := it["content"].(string); c != "" {
					if sb.Len() > 0 {
						sb.WriteByte('\n')
					}
					sb.WriteString(c)
				}
			}
		}
		return sb.String()
	case map[string]any:
		if t, _ := x["text"].(string); t != "" {
			return t
		}
		if c, _ := x["content"].(string); c != "" {
			return c
		}
	}
	return ""
}

func isBrowserSessionCheckpoint(step map[string]any) bool {
	if step == nil {
		return false
	}
	txt := firstNonEmptyStr(extractStepText(step["content"]), extractStepText(step["text"]))
	if txt == "" {
		return false
	}
	trimmed := strings.TrimSpace(txt)
	return strings.HasPrefix(trimmed, "# Browser Session Checkpoint") ||
		strings.Contains(trimmed, "\n# Browser Session Checkpoint")
}

func detectExplicitCompactionStep(step map[string]any) bool {
	if step == nil {
		return false
	}
	if isBrowserSessionCheckpoint(step) {
		return false
	}
	typeStr := strField(step, "type")
	if reExplicitCompact.MatchString(typeStr) {
		return true
	}
	for _, k := range []string{"compacted", "isCompaction", "is_compaction"} {
		if b, _ := step[k].(bool); b {
			return true
		}
	}
	if meta := mapField(step, "metadata"); meta != nil {
		for _, k := range []string{"compacted", "isCompaction", "is_compaction"} {
			if b, _ := meta[k].(bool); b {
				return true
			}
		}
	}
	if strings.EqualFold(typeStr, "SYSTEM_MESSAGE") {
		text := extractStepText(step["content"])
		if text == "" {
			text = extractStepText(step["text"])
		}
		if text != "" && reCompactionSystem.MatchString(text) {
			return true
		}
	}
	return false
}

const (
	MildPruneMinPrevTokens = 12000
	MildPruneKeepRatio     = 0.85
	MildPruneMinDropTokens = 8000
)

// DetectContextShrink reports whether context tokens dropped sharply enough to indicate
// automatic compaction (severe) or mild pruning (shrunk without severe).
func DetectContextShrink(prevTokens, currTokens int) (shrunk bool, severe bool) {
	if prevTokens <= 0 || currTokens <= 0 {
		return false, false
	}
	severe = prevTokens >= MinCacheableContextTokens && float64(currTokens) < float64(prevTokens)*BustDropRatio
	mild := prevTokens >= MildPruneMinPrevTokens &&
		float64(currTokens) < float64(prevTokens)*MildPruneKeepRatio &&
		(prevTokens-currTokens) >= MildPruneMinDropTokens
	return severe || mild, severe
}

// ParseExplicitStepIndex extracts a non-negative explicit step index from a parsed step map.
func ParseExplicitStepIndex(step map[string]any) (int, bool) {
	return parseExplicitStepIndex(step)
}

func parseExplicitStepIndex(step map[string]any) (int, bool) {
	if step == nil {
		return 0, false
	}
	for _, k := range []string{"step_index", "stepIndex", "step_idx", "stepIdx"} {
		if v, ok := step[k]; ok && v != nil {
			if n, ok := toNonNegInt(v); ok {
				return n, true
			}
		}
	}
	return 0, false
}

func extractStepCreatedAt(step map[string]any) string {
	if step == nil {
		return ""
	}
	if at := firstNonEmptyStr(strField(step, "created_at"), strField(step, "createdAt"), strField(step, "timestamp")); at != "" {
		return at
	}
	if meta := mapField(step, "metadata"); meta != nil {
		return firstNonEmptyStr(strField(meta, "createdAt"), strField(meta, "created_at"), strField(meta, "timestamp"))
	}
	return ""
}

func buildCompactionSignal(kind CompactionKind, step map[string]any, idx int, prevCtx, currCtx int, detail string) CompactionSignal {
	explicitIdx, hasExplicit := parseExplicitStepIndex(step)
	stepIdx := idx
	if hasExplicit {
		stepIdx = explicitIdx
	}
	at := extractStepCreatedAt(step)
	typeStr := strField(step, "type")
	d := strings.TrimSpace(detail)
	if len(d) > 160 {
		d = d[:160]
	}
	sum := sha256.Sum256([]byte(typeStr + ":" + d))
	detailHash := hex.EncodeToString(sum[:])[:10]

	var stamp string
	if kind == CompactionBust || kind == CompactionShrink {
		switch {
		case at != "":
			stamp = fmt.Sprintf("at:%s:%d:%d", at, prevCtx, currCtx)
		case hasExplicit:
			stamp = fmt.Sprintf("step:%d:%d:%d", stepIdx, prevCtx, currCtx)
		default:
			stamp = fmt.Sprintf("sig:shrink:%d:%d", prevCtx, currCtx)
		}
	} else {
		tag := "exp"
		if kind == CompactionSlash {
			tag = "cmd"
		}
		switch {
		case at != "":
			stamp = fmt.Sprintf("%s:at:%s:%s", tag, at, detailHash)
		case hasExplicit:
			stamp = fmt.Sprintf("%s:step:%d:%s", tag, stepIdx, detailHash)
		default:
			stamp = fmt.Sprintf("%s:sig:%d:%s", tag, currCtx, detailHash)
		}
	}

	return CompactionSignal{
		Kind:                 kind,
		StepIndex:            stepIdx,
		HasExplicitStepIndex: hasExplicit,
		At:                   at,
		PrevCtxTokens:        prevCtx,
		CurrCtxTokens:        currCtx,
		Stamp:                stamp,
	}
}

func normalizeStepType(raw string) string {
	return strings.TrimPrefix(strings.ToUpper(strings.TrimSpace(raw)), "CORTEX_STEP_TYPE_")
}

func ExtractCompactionSignal(steps []json.RawMessage) (CompactionSignal, bool) {
	if len(steps) == 0 {
		return CompactionSignal{}, false
	}
	var latest CompactionSignal
	found := false
	prevCtx := 0

	for i, raw := range steps {
		var step map[string]any
		if json.Unmarshal(raw, &step) != nil || step == nil {
			continue
		}
		if IsContextWorker(step) {
			continue
		}
		typeUpper := normalizeStepType(strField(step, "type"))
		if typeUpper == "USER_INPUT" || strField(step, "role") == "user" {
			txt := extractStepText(step["content"])
			if txt == "" {
				txt = extractStepText(step["user_input"])
			}
			if txt == "" {
				txt = extractStepText(step["text"])
			}
			if IsSlashCompactText(txt) {
				latest = buildCompactionSignal(CompactionSlash, step, i, prevCtx, 0, txt)
				found = true
				prevCtx = 0
				continue
			}
		}
		if detectExplicitCompactionStep(step) {
			u := extractStepUsageMap(step, "")
			curr := u.ContextTokens
			latest = buildCompactionSignal(CompactionExplicit, step, i, prevCtx, curr, extractStepText(step["content"]))
			found = true
			if curr > 0 {
				prevCtx = curr
			} else {
				prevCtx = 0
			}
			continue
		}
		if found && isCtxResumeSuccessStep(step) {
			latest.CtxResumeDeliveredAfterCompact = true
		}
		if isPrimaryTurnStep(step) {
			u := extractStepUsageMap(step, "")
			triggeredNow := false
			if u.ContextTokens > 0 {
				if prevCtx > 0 {
					shrunk, severe := DetectContextShrink(prevCtx, u.ContextTokens)
					if severe {
						latest = buildCompactionSignal(CompactionBust, step, i, prevCtx, u.ContextTokens, "")
						found = true
						triggeredNow = true
					} else if shrunk {
						latest = buildCompactionSignal(CompactionShrink, step, i, prevCtx, u.ContextTokens, "")
						found = true
						triggeredNow = true
					}
				}
				prevCtx = u.ContextTokens
			}
			if found && !triggeredNow && !isAbortedStepMap(step) && !stepHasToolCalls(step) {
				latest.CompactionEpisodeStale = true
			}
		}
	}
	return latest, found
}

func isAbortedStepMap(step map[string]any) bool {
	if step == nil {
		return false
	}
	if b, _ := step["aborted"].(bool); b {
		return true
	}
	status := strings.ToUpper(strField(step, "status"))
	return status == "ABORTED" || status == "CANCELLED" || status == "CANCELED" || status == "ERROR"
}

func stepHasToolCalls(step map[string]any) bool {
	if step == nil {
		return false
	}
	for _, k := range []string{"tool_calls", "toolCalls"} {
		if arr, ok := step[k].([]any); ok && len(arr) > 0 {
			return true
		}
	}
	if pr := mapField(step, "plannerResponse"); pr != nil {
		for _, k := range []string{"toolCalls", "tool_calls"} {
			if arr, ok := pr[k].([]any); ok && len(arr) > 0 {
				return true
			}
		}
	}
	if msg := mapField(step, "message"); msg != nil {
		if arr, ok := msg["tool_calls"].([]any); ok && len(arr) > 0 {
			return true
		}
	}
	return false
}

func isCtxResumeSuccessStep(step map[string]any) bool {
	if step == nil || isSubagentStepMap(step) || isAbortedStepMap(step) {
		return false
	}
	if b, _ := step["is_error"].(bool); b {
		return false
	}
	if b, _ := step["isError"].(bool); b {
		return false
	}
	t := normalizeStepType(strField(step, "type"))
	if t != "TOOL_RESULT" && t != "GENERIC" && !strings.Contains(t, "TOOL_RESULT") {
		return false
	}
	name := strings.ToLower(firstNonEmptyStr(
		strField(step, "tool_name"),
		strField(step, "toolName"),
		strField(step, "name"),
	))
	if strings.Contains(name, "ctx_resume") {
		return true
	}
	if tr := mapField(step, "tool_result"); tr != nil {
		if strings.Contains(strings.ToLower(firstNonEmptyStr(strField(tr, "tool_name"), strField(tr, "name"))), "ctx_resume") {
			return true
		}
	}
	return false
}

func isPrimaryTurnStep(step map[string]any) bool {
	if IsContextWorker(step) {
		return false
	}
	t := normalizeStepType(strField(step, "type"))
	if t == "PLANNER_RESPONSE" {
		return true
	}
	if strings.EqualFold(strField(step, "role"), "assistant") || t == "ASSISTANT" {
		return true
	}
	return false
}

// IsSubagentStepMap reports whether a parsed transcript step belongs to a subagent.
func IsSubagentStepMap(step map[string]any) bool {
	return isSubagentStepMap(step)
}

func hasSwarmWorkerMarker(bag map[string]any) bool {
	if bag == nil {
		return false
	}
	for _, k := range []string{"isSwarmWorker", "is_swarm_worker", "swarmWorker"} {
		if b, _ := bag[k].(bool); b {
			return true
		}
	}
	swarm := mapField(bag, "swarm")
	if swarm != nil {
		for _, k := range []string{"isWorker", "is_worker"} {
			if b, _ := swarm[k].(bool); b {
				return true
			}
		}
	}
	for _, val := range []string{
		strField(swarm, "role"),
		strField(bag, "swarmRole"),
		strField(bag, "swarm_role"),
		strField(bag, "role"),
		strField(bag, "agentName"),
	} {
		if val != "" && reSwarmWorkerRole.MatchString(val) {
			return true
		}
	}
	return false
}

// IsContextWorker separates Swarm worker and subagent usage/step numbers from primary
// context state without relying on process env, model names, or message content.
func IsContextWorker(step map[string]any) bool {
	if isSubagentStepMap(step) {
		return true
	}
	return hasSwarmWorkerMarker(step) ||
		hasSwarmWorkerMarker(mapField(step, "common")) ||
		hasSwarmWorkerMarker(mapField(step, "metadata"))
}

func isSubagentStepMap(step map[string]any) bool {
	if step == nil {
		return false
	}
	if b, _ := step["subagent"].(bool); b {
		return true
	}
	if b, _ := step["is_subagent"].(bool); b {
		return true
	}
	if b, _ := step["isSubagent"].(bool); b {
		return true
	}
	if b, _ := step["isSidechain"].(bool); b {
		return true
	}
	if strField(step, "subagent_id") != "" || strField(step, "subagentId") != "" {
		return true
	}
	src := strings.ToUpper(strField(step, "source"))
	role := strings.ToLower(strField(step, "role"))
	if src == "SUBAGENT" || src == "SUB_AGENT" || role == "subagent" || role == "sub_agent" {
		return true
	}
	planner := normalizeStepType(strField(step, "type")) == "PLANNER_RESPONSE"
	for _, k := range []string{"agent_name", "agent"} {
		name := strings.ToLower(strField(step, k))
		if name != "" && name != "primary" && name != "main" && name != "antigravity" && name != "default" && !(planner && name == "orchestrator") {
			return true
		}
	}
	return false
}

func parsePositiveTokenLimit(v any) int {
	n, ok := toNonNegInt(v)
	if !ok || n <= 0 {
		return 0
	}
	return n
}

func extractStepTokenLimit(step map[string]any, keys []string) int {
	if step == nil {
		return 0
	}
	sources := []map[string]any{
		step,
		mapField(step, "model_config"),
		mapField(step, "modelConfig"),
		mapField(step, "config"),
		mapField(step, "metadata"),
	}
	for _, src := range sources {
		if src == nil {
			continue
		}
		for _, k := range keys {
			if n := parsePositiveTokenLimit(src[k]); n > 0 {
				return n
			}
		}
	}
	return 0
}

func ExtractStepMaxTokenLimit(step map[string]any) int {
	return extractStepTokenLimit(step, []string{"max_token_limit", "maxTokenLimit"})
}

func ExtractStepMaxOutputTokens(step map[string]any) int {
	return extractStepTokenLimit(step, []string{"max_output_tokens", "maxOutputTokens", "defaultMaxTokens", "default_max_tokens"})
}
