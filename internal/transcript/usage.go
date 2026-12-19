package transcript

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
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
	reNonOpenAIModel = regexp.MustCompile(`(?i)\b(?:claude|anthropic|sonnet|opus|haiku|fable|gemini|neon|carbon|argon|hydrogen|helix)\b|claude[-_/\s]|gemini[-_/\s]`)

	reSystemMsgPreamble = regexp.MustCompile(`(?i)The following is a <SYSTEM_MESSAGE> not actually sent by the user\.[^\n]*`)
	reSystemMsgBlock    = regexp.MustCompile(`(?is)<SYSTEM_MESSAGE>.*?</SYSTEM_MESSAGE>`)
	reUserReqBlock      = regexp.MustCompile(`(?is)<USER_REQUEST>(.*?)</USER_REQUEST>`)
	reSlashCompact      = regexp.MustCompile(`(?i)^\s*/compact(?:\s|$)`)
	reExplicitCompact   = regexp.MustCompile(`(?i)(?:COMPACT|TRUNCAT|CHECKPOINT|CONTEXT_SUMMARY|CONVERSATION_SUMMARY|CONTEXT_RESET)`)
	reCompactionSystem  = regexp.MustCompile(`(?i)(?:(?:^|\n)\s*(?:(?:checkpoint:\s*)?#\s*resuming\s+from\s+a\s+compaction\b|conversation\s+(?:was\s+|has\s+been\s+)?compacted|context\s+(?:was\s+|has\s+been\s+)?(?:compacted|summarized|truncated)|summary\s+of\s+(?:the\s+)?(?:previous|earlier)\s+conversation|earlier\s+conversation\s+summary|<conversation_summary>|<context_summary>|\[(?:conversation\s+)?compacted\b|\[conversation\s+summary\b)|this\s+session\s+is\s+being\s+continued\s+from\s+a\s+previous\s+conversation|the\s+conversation\s+history\s+(?:was|has\s+been)\s+(?:compacted|truncated|summarized))`)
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
	Kind                 CompactionKind
	StepIndex            int
	HasExplicitStepIndex bool
	At                   string
	PrevCtxTokens        int
	CurrCtxTokens        int
	Stamp                string
}

func UnwrapUserRequestText(text string) string {
	if text == "" {
		return ""
	}
	if !strings.Contains(strings.ToLower(text), "<user_request>") {
		return text
	}
	withoutSystem := reSystemMsgPreamble.ReplaceAllString(text, "")
	withoutSystem = reSystemMsgBlock.ReplaceAllString(withoutSystem, "")
	matches := reUserReqBlock.FindAllStringSubmatch(withoutSystem, -1)
	if len(matches) == 0 {
		return withoutSystem
	}
	parts := make([]string, 0, len(matches))
	for _, m := range matches {
		if len(m) > 1 {
			if t := strings.TrimSpace(m[1]); t != "" {
				parts = append(parts, t)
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

func detectExplicitCompactionStep(step map[string]any) bool {
	if step == nil {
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

func buildCompactionSignal(kind CompactionKind, step map[string]any, idx int, prevCtx, currCtx int, detail string) CompactionSignal {
	explicitIdx, hasExplicit := parseExplicitStepIndex(step)
	stepIdx := idx
	if hasExplicit {
		stepIdx = explicitIdx
	}
	at := strField(step, "created_at")
	if at == "" {
		at = strField(step, "timestamp")
	}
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
			stamp = fmt.Sprintf("%s:sig:%d:%s", tag, prevCtx, detailHash)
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
		typeUpper := strings.ToUpper(strField(step, "type"))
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
		if isPrimaryTurnStep(step) {
			u := extractStepUsageMap(step, "")
			if u.ContextTokens > 0 {
				if prevCtx > 0 {
					severe := prevCtx >= MinCacheableContextTokens && float64(u.ContextTokens) < float64(prevCtx)*BustDropRatio
					mild := prevCtx >= 12000 && float64(u.ContextTokens) < float64(prevCtx)*0.85 && (prevCtx-u.ContextTokens) >= 8000
					if severe {
						latest = buildCompactionSignal(CompactionBust, step, i, prevCtx, u.ContextTokens, "")
						found = true
					} else if mild {
						latest = buildCompactionSignal(CompactionShrink, step, i, prevCtx, u.ContextTokens, "")
						found = true
					}
				}
				prevCtx = u.ContextTokens
			}
		}
	}
	return latest, found
}

func isPrimaryTurnStep(step map[string]any) bool {
	if isSubagentStepMap(step) {
		return false
	}
	t := strings.ToUpper(strField(step, "type"))
	if t == "PLANNER_RESPONSE" {
		return true
	}
	if strings.EqualFold(strField(step, "role"), "assistant") || strings.EqualFold(t, "ASSISTANT") {
		return true
	}
	return false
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
	for _, k := range []string{"agent_name", "agent"} {
		name := strings.ToLower(strField(step, k))
		if name != "" && name != "primary" && name != "main" && name != "antigravity" && name != "default" {
			return true
		}
	}
	return false
}
