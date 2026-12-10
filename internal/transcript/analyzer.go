package transcript

import (
	"encoding/json"
	"math"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"agy-dart/internal/pathutil"
)

type ContextComposition struct {
	SystemAndTools int
	UserPrompts    int
	AssistantText  int
	Thinking       int
	ToolCalls      int
	ToolResults    int
	Other          int
	TotalEstTokens int
}

type LoopWatch struct {
	Status               string
	WindowSize           int
	RepeatRate           float64
	MaxRepeatCount       int
	TopRepeatedCall      string
	EditFailOscillations int
	OscillatingFiles     []string
	Reason               string
}

type AnalyzeOptions struct {
	Model       string
	MaxBytes    int64
	IdleSeconds *float64
	Now         time.Time
}

type Diagnosis struct {
	TurnsWithUsage           int
	WarmTurns                int
	CacheableTurns           int
	CachedTokensTotal        int
	UncachedInputTokensTotal int
	CacheCreationTokensTotal int
	OutputTokensTotal        int
	ThinkingTokensTotal      int
	WeightedHitRate          float64
	CurrentContextTokens     int
	PeakContextTokens        int
	Watermark                string
	WarnTokens               int
	CriticalTokens           int
	ModelProfile             ModelProfile
	CurrentModel             string
	Warmth                   CacheWarmthResult
	LoopWatch                LoopWatch
	ThinkingBurnSharePct     float64
	CacheBusts               int
	CompactionCount          int
	LatestCompaction         *CompactionSignal
	ContextComposition       ContextComposition
	EstimatedCostUSD         float64
	EstimatedSavedUSD        float64
}

func estimateTextTokens(s string) int {
	if s == "" {
		return 0
	}
	return max(1, (len(s)+3)/4)
}

func Analyze(path pathutil.Abs, opts AnalyzeOptions) (Diagnosis, error) {
	maxBytes := opts.MaxBytes
	if maxBytes <= 0 {
		maxBytes = hardCapTailBytes
	}
	tail, err := ReadTail(path, maxBytes)
	if err != nil {
		return Diagnosis{}, err
	}
	return AnalyzeSteps(tail.Steps, opts), nil
}

func AnalyzeSteps(steps []json.RawMessage, opts AnalyzeOptions) Diagnosis {
	deduped := deduplicateSteps(steps)
	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}

	var diag Diagnosis
	diag.CurrentModel = strings.TrimSpace(opts.Model)
	var lastPlannerMs int64

	type callSig struct {
		sig      string
		isEdit   bool
		filePath string
	}
	pendingCalls := make(map[string]callSig)
	var recentCallSigs []string
	type fileOsc = fileOscStateAlias
	fileOscMap := make(map[string]*fileOsc)

	var totalUSD, thinkingUSD, savedUSD float64
	var prevCtx int
	var comp ContextComposition

	for i, raw := range deduped {
		var m map[string]any
		if json.Unmarshal(raw, &m) != nil || m == nil {
			continue
		}
		if model := firstNonEmptyStr(strField(m, "model"), strField(m, "model_name"), strField(mapField(m, "message"), "model")); model != "" {
			diag.CurrentModel = model
		}
		typeUpper := strings.ToUpper(strField(m, "type"))
		role := strings.ToLower(strField(m, "role"))

		if typeUpper == "USER_INPUT" || role == "user" {
			txt := UnwrapUserRequestText(firstNonEmptyStr(extractStepText(m["content"]), extractStepText(m["user_input"]), extractStepText(m["text"])))
			comp.UserPrompts += estimateTextTokens(txt)
			if IsSlashCompactText(txt) {
				sig := buildCompactionSignal(CompactionSlash, m, i, prevCtx, 0, txt)
				diag.LatestCompaction = &sig
				diag.CompactionCount++
				prevCtx = 0
			}
			continue
		}

		if typeUpper == "SYSTEM_MESSAGE" {
			txt := firstNonEmptyStr(extractStepText(m["content"]), extractStepText(m["text"]))
			comp.SystemAndTools += estimateTextTokens(txt)
			if detectExplicitCompactionStep(m) {
				sig := buildCompactionSignal(CompactionExplicit, m, i, prevCtx, 0, txt)
				diag.LatestCompaction = &sig
				diag.CompactionCount++
				prevCtx = 0
			}
			continue
		}

		if detectExplicitCompactionStep(m) {
			u := extractStepUsageMap(m, diag.CurrentModel)
			sig := buildCompactionSignal(CompactionExplicit, m, i, prevCtx, u.ContextTokens, extractStepText(m["content"]))
			diag.LatestCompaction = &sig
			diag.CompactionCount++
			prevCtx = u.ContextTokens
			continue
		}

		if typeUpper == "TOOL_RESULT" || typeUpper == "GENERIC" {
			txt := firstNonEmptyStr(extractStepText(m["content"]), extractStepText(m["text"]))
			comp.ToolResults += estimateTextTokens(txt)
			cid := firstNonEmptyStr(strField(m, "tool_call_id"), strField(m, "call_id"), strField(m, "toolCallId"))
			if cs, ok := pendingCalls[cid]; ok {
				delete(pendingCalls, cid)
				if cs.isEdit && cs.filePath != "" {
					st := fileOscMap[cs.filePath]
					if st == nil {
						st = &fileOsc{label: filepath.Base(cs.filePath)}
						fileOscMap[cs.filePath] = st
					}
					if isFailedStepMap(m) {
						if st.sawEdit {
							st.sawFail = true
							st.failCycles++
						}
					} else if st.sawFail {
						st.oscCount++
						st.sawFail = false
					}
				}
			}
			continue
		}

		if isPrimaryTurnStep(m) {
			if tsStr := strField(m, "created_at"); tsStr != "" {
				if parsed, err := time.Parse(time.RFC3339Nano, tsStr); err == nil {
					lastPlannerMs = parsed.UnixMilli()
				}
			}
			if txt := firstNonEmptyStr(extractStepText(m["content"]), extractStepText(m["text"])); txt != "" {
				comp.AssistantText += estimateTextTokens(txt)
			}
			if calls, ok := m["tool_calls"].([]any); ok {
				for _, c := range calls {
					cm, _ := c.(map[string]any)
					if cm == nil {
						continue
					}
					name := firstNonEmptyStr(strField(cm, "name"), strField(mapField(cm, "function"), "name"))
					rawArgs, _ := json.Marshal(cm["arguments"])
					if len(rawArgs) <= 2 {
						rawArgs, _ = json.Marshal(cm["args"])
					}
					comp.ToolCalls += estimateTextTokens(name) + estimateTextTokens(string(rawArgs))
					sig := name + ":" + string(rawArgs)
					recentCallSigs = append(recentCallSigs, sig)

					cid := firstNonEmptyStr(strField(cm, "id"), strField(cm, "tool_call_id"), strField(cm, "call_id"))
					fp := extractEditTargetPath(name, cm)
					isEd := isEditToolName(name)
					if isEd && fp != "" {
						st := fileOscMap[fp]
						if st == nil {
							st = &fileOsc{label: filepath.Base(fp)}
							fileOscMap[fp] = st
						}
						if st.sawFail {
							st.oscCount++
							st.sawFail = false
						}
						st.sawEdit = true
					}
					if cid != "" {
						pendingCalls[cid] = callSig{sig: sig, isEdit: isEd, filePath: fp}
					}
				}
			}

			u := extractStepUsageMap(m, diag.CurrentModel)
			if u.ThinkingTokens > 0 {
				comp.Thinking += u.ThinkingTokens
			}
			if u.ContextTokens > 0 || u.OutputTokens > 0 {
				diag.TurnsWithUsage++
				diag.CachedTokensTotal += u.CacheReadTokens
				diag.UncachedInputTokensTotal += u.InputTokens
				diag.CacheCreationTokensTotal += u.CacheCreationTokens
				diag.OutputTokensTotal += u.OutputTokens
				diag.ThinkingTokensTotal += u.ThinkingTokens

				cost := ComputeStepCostUSD(u, diag.CurrentModel, now.UnixMilli())
				totalUSD += cost.TotalUSD
				thinkingUSD += cost.ThinkingUSD
				savedUSD += cost.CacheSavingsUSD

				if u.ContextTokens > 0 {
					if u.ContextTokens > diag.PeakContextTokens {
						diag.PeakContextTokens = u.ContextTokens
					}
					prof := ResolveModelProfile(diag.CurrentModel, ModelProfileOptions{AtMs: now.UnixMilli()})
					if u.ContextTokens >= prof.MinCacheableTokens {
						diag.CacheableTurns++
						if u.CacheReadTokens > 0 {
							diag.WarmTurns++
						} else if prevCtx >= prof.MinCacheableTokens {
							diag.CacheBusts++
						}
					}
					if prevCtx > 0 {
						severe := prevCtx >= MinCacheableContextTokens && float64(u.ContextTokens) < float64(prevCtx)*BustDropRatio
						mild := prevCtx >= 12000 && float64(u.ContextTokens) < float64(prevCtx)*0.85 && (prevCtx-u.ContextTokens) >= 8000
						if severe {
							sig := buildCompactionSignal(CompactionBust, m, i, prevCtx, u.ContextTokens, "")
							diag.LatestCompaction = &sig
							diag.CompactionCount++
							diag.CacheBusts++
						} else if mild {
							sig := buildCompactionSignal(CompactionShrink, m, i, prevCtx, u.ContextTokens, "")
							diag.LatestCompaction = &sig
							diag.CompactionCount++
						}
					}
					diag.CurrentContextTokens = u.ContextTokens
					prevCtx = u.ContextTokens
				}
			}
			continue
		}

		comp.Other += estimateTextTokens(string(raw))
	}

	comp.TotalEstTokens = comp.SystemAndTools + comp.UserPrompts + comp.AssistantText +
		comp.Thinking + comp.ToolCalls + comp.ToolResults + comp.Other
	diag.ContextComposition = comp
	diag.EstimatedCostUSD = totalUSD
	diag.EstimatedSavedUSD = savedUSD
	if totalUSD > 0 {
		diag.ThinkingBurnSharePct = math.Min(100, math.Max(0, math.Round((thinkingUSD/totalUSD)*1000)/10))
	}

	denom := diag.CachedTokensTotal + diag.UncachedInputTokensTotal + diag.CacheCreationTokensTotal
	if denom > 0 {
		diag.WeightedHitRate = math.Round((float64(diag.CachedTokensTotal)/float64(denom))*10000) / 10000
	}

	prof := ResolveModelProfile(diag.CurrentModel, ModelProfileOptions{AtMs: now.UnixMilli()})
	diag.ModelProfile = prof
	diag.WarnTokens = prof.WarnTokens
	diag.CriticalTokens = prof.CriticalTokens
	switch {
	case diag.CurrentContextTokens >= prof.CriticalTokens:
		diag.Watermark = "critical"
	case diag.CurrentContextTokens >= prof.WarnTokens:
		diag.Watermark = "warn"
	default:
		diag.Watermark = "ok"
	}

	diag.LoopWatch = computeLoopWatch(recentCallSigs, fileOscMap)

	idlePtr := opts.IdleSeconds
	if idlePtr == nil && lastPlannerMs > 0 {
		s := math.Max(0, float64(now.UnixMilli()-lastPlannerMs)/1000.0)
		idlePtr = &s
	}
	diag.Warmth = ComputeCacheWarmth(CacheWarmthInput{
		CurrentContextTokens:       diag.CurrentContextTokens,
		IdleSeconds:                idlePtr,
		TTLSec:                     prof.TTLSec,
		WeightedHitRate:            diag.WeightedHitRate,
		WarnTokens:                 prof.WarnTokens,
		CriticalTokens:             prof.CriticalTokens,
		ColdCompactTokens:          prof.ColdCompactTokens,
		DelayHotMinTokens:          prof.DelayHotMinTokens,
		MinCacheableTokens:         prof.MinCacheableTokens,
		CompactionCount:            diag.CompactionCount,
		LoopCritical:               diag.LoopWatch.Status == "critical",
		HighReasoning:              IsHighReasoningModel(diag.CurrentModel),
		ThinkingCostSharePct:       diag.ThinkingBurnSharePct,
		EffectiveInputWindowTokens: prof.EffectiveInputWindow,
	})

	return diag
}

func computeLoopWatch(recentCallSigs []string, fileOscMap map[string]*fileOscStateAlias) LoopWatch {
	const maxWindow = 20
	window := recentCallSigs
	if len(window) > maxWindow {
		window = window[len(window)-maxWindow:]
	}
	counts := make(map[string]int)
	maxRepeat := 0
	topCall := ""
	repeats := 0
	for _, s := range window {
		counts[s]++
		if counts[s] > 1 {
			repeats++
		}
		if counts[s] > maxRepeat {
			maxRepeat = counts[s]
			topCall = s
		}
	}
	var repeatRate float64
	if len(window) > 0 {
		repeatRate = math.Round((float64(repeats)/float64(len(window)))*100) / 100
	}

	totalOsc := 0
	type oscItem struct {
		label string
		osc   int
	}
	var oscItems []oscItem
	for _, st := range fileOscMap {
		totalOsc += st.oscCount
		if st.oscCount >= 2 {
			oscItems = append(oscItems, oscItem{label: st.label, osc: st.oscCount})
		}
	}
	sort.Slice(oscItems, func(i, j int) bool { return oscItems[i].osc > oscItems[j].osc })
	var oscFiles []string
	for i := 0; i < len(oscItems) && i < 3; i++ {
		oscFiles = append(oscFiles, oscItems[i].label)
	}

	hasRepeatCrit := maxRepeat >= 5 || (len(window) >= 8 && repeatRate >= 0.5)
	hasRepeatWarn := !hasRepeatCrit && (maxRepeat >= 3 || (len(window) >= 6 && repeatRate >= 0.35))
	hasOscCrit := totalOsc >= 3
	hasOscWarn := !hasOscCrit && totalOsc >= 2

	status := "ok"
	if hasRepeatCrit || hasOscCrit {
		status = "critical"
	} else if hasRepeatWarn || hasOscWarn {
		status = "warn"
	}

	hasRepeat := hasRepeatCrit || hasRepeatWarn
	hasOsc := hasOscCrit || hasOscWarn
	reason := ""
	switch {
	case hasRepeat && hasOsc:
		reason = "repeat_and_oscillation"
	case hasOsc:
		reason = "edit_fail_oscillation"
	case hasRepeat:
		reason = "repeat_loop"
	}

	if maxRepeat < 2 {
		topCall = ""
	}
	return LoopWatch{
		Status:               status,
		WindowSize:           len(window),
		RepeatRate:           repeatRate,
		MaxRepeatCount:       maxRepeat,
		TopRepeatedCall:      topCall,
		EditFailOscillations: totalOsc,
		OscillatingFiles:     oscFiles,
		Reason:               reason,
	}
}

type fileOscStateAlias struct {
	label      string
	sawEdit    bool
	sawFail    bool
	oscCount   int
	failCycles int
}

func isEditToolName(name string) bool {
	lower := strings.ToLower(name)
	return strings.Contains(lower, "edit") || strings.Contains(lower, "write") || strings.Contains(lower, "replace")
}

func extractEditTargetPath(name string, cm map[string]any) string {
	for _, k := range []string{"arguments", "args", "input"} {
		if m, ok := cm[k].(map[string]any); ok {
			for _, pk := range []string{"Path", "path", "TargetFile", "target_file", "file_path", "filePath"} {
				if p := strField(m, pk); p != "" {
					return p
				}
			}
		}
	}
	return ""
}

func isFailedStepMap(m map[string]any) bool {
	if m == nil {
		return false
	}
	if b, _ := m["isError"].(bool); b {
		return true
	}
	if b, _ := m["is_error"].(bool); b {
		return true
	}
	if b, _ := m["failed"].(bool); b {
		return true
	}
	if s, ok := m["success"].(bool); ok && !s {
		return true
	}
	if code, ok := toNonNegInt(m["exit_code"]); ok && code != 0 {
		return true
	}
	if code, ok := toNonNegInt(m["exitCode"]); ok && code != 0 {
		return true
	}
	return false
}

func deduplicateSteps(steps []json.RawMessage) []json.RawMessage {
	if len(steps) == 0 {
		return nil
	}
	out := make([]json.RawMessage, 0, len(steps))
	seen := make(map[string]int, len(steps))
	for _, raw := range steps {
		var m map[string]any
		if json.Unmarshal(raw, &m) != nil || m == nil {
			continue
		}
		idx, ok := parseExplicitStepIndex(m)
		t := strings.ToUpper(strField(m, "type"))
		if !ok || t == "" || isSubagentStepMap(m) {
			out = append(out, raw)
			continue
		}
		key := t + ":" + string(rune(idx))
		if t == "GENERIC" || t == "TOOL_RESULT" {
			cid := firstNonEmptyStr(strField(m, "tool_call_id"), strField(m, "call_id"), strField(m, "toolCallId"))
			if cid == "" {
				out = append(out, raw)
				continue
			}
			key += ":" + cid
		}
		if pos, exists := seen[key]; exists {
			if t == "PLANNER_RESPONSE" {
				var prev map[string]any
				_ = json.Unmarshal(out[pos], &prev)
				pu := extractStepUsageMap(prev, "")
				nu := extractStepUsageMap(m, "")
				if pu.ContextTokens > 0 && nu.ContextTokens == 0 {
					continue
				}
			}
			out[pos] = raw
			continue
		}
		seen[key] = len(out)
		out = append(out, raw)
	}
	return out
}
