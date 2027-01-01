package transcript

import (
	"encoding/json"
	"math"
	"path/filepath"
	"sort"
	"strconv"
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
	FileReads      int
	ToolResults    int
	Other          int
	TotalEstTokens int
}

type TurnCacheMetric struct {
	CacheHitPct float64
	Busted      bool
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
	Model          string
	MaxBytes       int64
	IdleSeconds    *float64
	Now            time.Time
	ConversationID string
	IsTailSlice    bool
}

type Diagnosis struct {
	TurnsWithUsage           int
	ContextOwnedCacheTurns   int
	WarmTurns                int
	CacheableTurns           int
	CachedTokensTotal        int
	ReportedInputTokens      int // Context tokens on turns with cache-read telemetry.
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
	LastPlannerAtMs          int64
	Warmth                   CacheWarmthResult
	LoopWatch                LoopWatch
	ThinkingBurnSharePct     float64
	CacheBusts               int
	PrefixBusts              int // Cold cache misses without a context shrink on that turn.
	RePrefillWasteTokens     int
	LatestBustCause          string
	RecentTurns              []TurnCacheMetric
	CompactionCount          int
	LatestCompaction         *CompactionSignal
	ContextComposition       ContextComposition
	EstimatedCostUSD         float64
	EstimatedInputCostUSD    float64
	EstimatedSavedUSD        float64
}

func estimateTextTokens(byteCount int) int {
	return (byteCount + 3) / 4
}

// WeightedHitRate uses only input with a reported cache read, including explicit zeros.
// Round after summing tokens so the rate is independent of session boundaries.
func WeightedHitRate(cached, total int) float64 {
	if total <= 0 {
		return 0
	}
	return math.Round(float64(cached)/float64(total)*10000) / 10000
}

func Analyze(path pathutil.Abs, opts AnalyzeOptions) (Diagnosis, error) {
	maxBytes := opts.MaxBytes
	if maxBytes <= 0 {
		maxBytes = hardCapTailBytes
	}
	tail, err := ReadTailWindow(path, maxBytes)
	if err != nil {
		return Diagnosis{}, err
	}
	opts.IsTailSlice = opts.IsTailSlice || tail.Truncated
	return AnalyzeSteps(tail.Steps, opts), nil
}

// AnalyzeCacheDiag shares one decode across usage and verification. Only usage is deduplicated.
func (l LoadedTranscript) AnalyzeCacheDiag(opts AnalyzeOptions, cwd string) (Diagnosis, CheckStatus) {
	opts.IsTailSlice = opts.IsTailSlice || l.Sampling.IsTailSampled
	maps := parseStepMaps(l.Records)
	diag := analyzeSteps(l.RawSteps, maps, opts)
	checks := analyzeCheckStatusRecords(l.Records, maps, CheckStatusOptions{
		WorkspaceCwd: cwd, ConversationID: opts.ConversationID, IsTailSlice: opts.IsTailSlice,
	})
	return diag, checks
}

func AnalyzeSteps(steps []json.RawMessage, opts AnalyzeOptions) Diagnosis {
	return analyzeSteps(steps, nil, opts)
}

func analyzeSteps(steps []json.RawMessage, maps []map[string]any, opts AnalyzeOptions) Diagnosis {
	deduped, sizes := deduplicateSteps(steps, maps)
	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}

	var diag Diagnosis
	diag.CurrentModel = strings.TrimSpace(opts.Model)
	var lastPlannerMs int64
	var prevOwnedTurnMs int64

	var recentCallSigs []string
	var recentTurns []TurnCacheMetric
	pendingEdits := make(map[string]*fileOsc)
	pendingReadCalls := make(map[string]bool)
	fileOscMap := make(map[string]*fileOsc)

	var thinkingUSD float64
	var prevCtx int
	var comp ContextComposition
	awaitingPostCompactPlanner := false
	windowOverrides := make(map[string]int)
	maxOutputOverrides := make(map[string]int)
	// Prices and cache thresholds are stable within a diagnosis. Window
	// overrides only affect the final model's capacity and watermarks.
	profiles := make(map[string]ModelProfile)

	ownsStep := selectContextOwnerMaps(deduped, opts.IsTailSlice, strings.TrimSpace(opts.ConversationID))

	for i, m := range deduped {
		ownsContext := ownsStep(m, IsContextWorker(m))
		typeUpper := normalizeStepType(strField(m, "type"))
		role := strings.ToLower(strField(m, "role"))
		isPlanner := typeUpper == "PLANNER_RESPONSE" || role == "assistant" || typeUpper == "ASSISTANT"
		stepModel := firstNonEmptyStr(strField(m, "model"), strField(m, "model_name"), strField(mapField(m, "message"), "model"))
		if ownsContext && isPlanner {
			if stepModel != "" {
				diag.CurrentModel = stepModel
			}
			if diag.CurrentModel != "" {
				key := strings.ToLower(diag.CurrentModel)
				if limit := ExtractStepMaxTokenLimit(m); limit > 0 {
					windowOverrides[key] = limit
				}
				if limit := ExtractStepMaxOutputTokens(m); limit > 0 {
					maxOutputOverrides[key] = limit
				}
			}
		}

		if typeUpper == "USER_INPUT" || role == "user" {
			txt := UnwrapUserRequestText(firstNonEmptyStr(extractStepText(m["content"]), extractStepText(m["user_input"]), extractStepText(m["text"])))
			comp.UserPrompts += estimateTextTokens(len(txt))
			if ownsContext && IsSlashCompactText(txt) {
				sig := buildCompactionSignal(CompactionSlash, m, i, prevCtx, 0, txt)
				diag.LatestCompaction = &sig
				diag.CompactionCount++
				prevCtx = 0
				awaitingPostCompactPlanner = true
			}
			continue
		}

		if typeUpper == "SYSTEM_MESSAGE" {
			txt := firstNonEmptyStr(extractStepText(m["content"]), extractStepText(m["text"]))
			comp.SystemAndTools += estimateTextTokens(len(txt))
			if ownsContext && detectExplicitCompactionStep(m) {
				sig := buildCompactionSignal(CompactionExplicit, m, i, prevCtx, 0, txt)
				diag.LatestCompaction = &sig
				diag.CompactionCount++
				prevCtx = 0
				awaitingPostCompactPlanner = true
			}
			continue
		}

		if detectExplicitCompactionStep(m) {
			if ownsContext {
				u := extractStepUsageMap(m, diag.CurrentModel)
				sig := buildCompactionSignal(CompactionExplicit, m, i, prevCtx, u.ContextTokens, extractStepText(m["content"]))
				diag.LatestCompaction = &sig
				diag.CompactionCount++
				prevCtx = u.ContextTokens
				awaitingPostCompactPlanner = true
			}
			continue
		}

		if typeUpper == "TOOL_RESULT" || typeUpper == "GENERIC" {
			txt := firstNonEmptyStr(extractStepText(m["content"]), extractStepText(m["text"]))
			cid := firstNonEmptyStr(strField(m, "tool_call_id"), strField(m, "call_id"), strField(m, "toolCallId"))
			est := estimateTextTokens(len(txt))
			if cid != "" && pendingReadCalls[cid] {
				comp.FileReads += est
				delete(pendingReadCalls, cid)
			} else {
				comp.ToolResults += est
			}
			if ownsContext {
				st := pendingEdits[cid]
				delete(pendingEdits, cid)
				if st != nil {
					if isFailedStepMap(m) {
						st.sawFail = true
					} else if st.sawFail {
						st.oscCount++
						st.sawFail = false
					}
				}
			}
			continue
		}

		if isPlanner {
			var stepMs int64
			if parsedMs, ok := parseStepCreatedAtMs(m); ok {
				stepMs = parsedMs
				if ownsContext {
					lastPlannerMs = parsedMs
				}
			}
			txt := firstNonEmptyStr(extractStepText(m["content"]), extractStepText(m["text"]))
			comp.AssistantText += estimateTextTokens(len(txt))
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
					comp.ToolCalls += estimateTextTokens(len(name)) + estimateTextTokens(len(rawArgs))
					cid := firstNonEmptyStr(strField(cm, "id"), strField(cm, "tool_call_id"), strField(cm, "call_id"))
					if cid != "" {
						_, effBare, _ := unwrapEffectiveCall(cm)
						if isFileReadToolName(name) || isFileReadToolName(effBare) {
							pendingReadCalls[cid] = true
						} else {
							delete(pendingReadCalls, cid)
						}
					}
					if ownsContext {
						recentCallSigs = append(recentCallSigs, name+":"+string(rawArgs))

						var st *fileOsc
						if fp := extractEditTargetPath(cm); fp != "" && isEditToolName(name) {
							st = fileOscMap[fp]
							if st == nil {
								st = &fileOsc{label: filepath.Base(fp)}
								fileOscMap[fp] = st
							}
							if st.sawFail {
								st.oscCount++
								st.sawFail = false
							}
						}
						if cid != "" {
							// A non-edit can also reuse a pending call ID.
							pendingEdits[cid] = st
						}
					}
				}
			}

			turnModel := firstNonEmptyStr(stepModel, diag.CurrentModel)
			u := extractStepUsageMap(m, turnModel)
			if u.ThinkingTokens > 0 {
				comp.Thinking += u.ThinkingTokens
			}
			if u.ContextTokens <= 0 && u.OutputTokens <= 0 {
				continue
			}
			diag.TurnsWithUsage++
			if u.CacheReadReported {
				diag.CachedTokensTotal += u.CacheReadTokens
				diag.ReportedInputTokens += u.ContextTokens
			}
			diag.UncachedInputTokensTotal += u.InputTokens
			diag.CacheCreationTokensTotal += u.CacheCreationTokens
			diag.OutputTokensTotal += u.OutputTokens
			diag.ThinkingTokensTotal += u.ThinkingTokens

			prof, ok := profiles[turnModel]
			if !ok {
				prof = ResolveModelProfile(turnModel, ModelProfileOptions{AtMs: now.UnixMilli()})
				profiles[turnModel] = prof
			}
			cost := prof.stepCostUSD(u)
			diag.EstimatedCostUSD += cost.TotalUSD
			diag.EstimatedInputCostUSD += cost.InputUSD
			thinkingUSD += cost.ThinkingUSD
			diag.EstimatedSavedUSD += cost.CacheSavingsUSD

			if !ownsContext || u.ContextTokens <= 0 {
				continue
			}
			diag.PeakContextTokens = max(diag.PeakContextTokens, u.ContextTokens)
			if awaitingPostCompactPlanner && diag.LatestCompaction != nil && diag.LatestCompaction.CurrCtxTokens == 0 {
				diag.LatestCompaction.CurrCtxTokens = u.ContextTokens
			}
			awaitingPostCompactPlanner = false

			cacheable := u.CacheReadReported && u.ContextTokens >= prof.MinCacheableTokens
			if cacheable {
				diag.CacheableTurns++
				if u.CacheReadTokens > 0 {
					diag.WarmTurns++
				}
			}
			shrunk, severe := DetectContextShrink(prevCtx, u.ContextTokens)
			coldMiss := cacheable && prevCtx >= prof.MinCacheableTokens && u.CacheReadTokens == 0
			busted := coldMiss || (severe && u.CacheReadReported)
			if busted {
				diag.CacheBusts++
				expectedReusable := min(prevCtx, u.ContextTokens)
				if expectedReusable > u.CacheReadTokens {
					diag.RePrefillWasteTokens += expectedReusable - u.CacheReadTokens
				}
				switch {
				case shrunk:
					diag.LatestBustCause = "compaction"
				case prevOwnedTurnMs > 0 && stepMs > prevOwnedTurnMs && (stepMs-prevOwnedTurnMs)/1000 >= int64(prof.TTLSec):
					diag.LatestBustCause = "ttl_idle_expiry"
				default:
					diag.LatestBustCause = "prefix_bust"
				}
			}
			if u.CacheReadReported {
				diag.ContextOwnedCacheTurns++
				hitPct := math.Round(math.Min(100, math.Max(0, float64(u.CacheReadTokens)/float64(u.ContextTokens)*100))*10) / 10
				recentTurns = append(recentTurns, TurnCacheMetric{
					CacheHitPct: hitPct,
					Busted:      busted,
				})
			}
			if shrunk {
				kind := CompactionShrink
				if severe {
					kind = CompactionBust
				}
				sig := buildCompactionSignal(kind, m, i, prevCtx, u.ContextTokens, "")
				diag.LatestCompaction = &sig
				diag.CompactionCount++
			} else if coldMiss {
				diag.PrefixBusts++
			}
			diag.CurrentContextTokens = u.ContextTokens
			prevCtx = u.ContextTokens
			if stepMs > 0 {
				prevOwnedTurnMs = stepMs
			}
			continue
		}

		comp.Other += estimateTextTokens(sizes[i])
	}

	comp.TotalEstTokens = comp.SystemAndTools + comp.UserPrompts + comp.AssistantText +
		comp.Thinking + comp.ToolCalls + comp.FileReads + comp.ToolResults + comp.Other
	diag.ContextComposition = comp
	diag.LastPlannerAtMs = lastPlannerMs
	if len(recentTurns) > 24 {
		recentTurns = recentTurns[len(recentTurns)-24:]
	}
	diag.RecentTurns = recentTurns
	if diag.EstimatedCostUSD > 0 {
		diag.ThinkingBurnSharePct = math.Min(100, math.Max(0, math.Round((thinkingUSD/diag.EstimatedCostUSD)*1000)/10))
	}

	diag.WeightedHitRate = WeightedHitRate(diag.CachedTokensTotal, diag.ReportedInputTokens)

	curModelKey := strings.ToLower(diag.CurrentModel)
	prof := ResolveModelProfile(diag.CurrentModel, ModelProfileOptions{
		WindowTokens:    windowOverrides[curModelKey],
		MaxOutputTokens: maxOutputOverrides[curModelKey],
		AtMs:            now.UnixMilli(),
	})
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

func computeLoopWatch(recentCallSigs []string, fileOscMap map[string]*fileOsc) LoopWatch {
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
	var oscItems []*fileOsc
	for _, st := range fileOscMap {
		totalOsc += st.oscCount
		if st.oscCount >= 2 {
			oscItems = append(oscItems, st)
		}
	}
	sort.Slice(oscItems, func(i, j int) bool { return oscItems[i].oscCount > oscItems[j].oscCount })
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

type fileOsc struct {
	label    string
	sawFail  bool
	oscCount int
}

func isEditToolName(name string) bool {
	lower := strings.ToLower(name)
	return strings.Contains(lower, "edit") || strings.Contains(lower, "write") || strings.Contains(lower, "replace")
}

func isFileReadToolName(name string) bool {
	bare := strings.ToLower(stripTXHostNamespace(name))
	return bare == "read_file" || bare == "view_file" || bare == "read_slices" || bare == "read" ||
		strings.HasSuffix(bare, "_read_slices") || strings.HasSuffix(bare, "_read_file")
}

func extractEditTargetPath(cm map[string]any) string {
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
	if hasExplicitToolError(m, "") {
		return true
	}
	failed, _ := m["failed"].(bool)
	success, hasSuccess := m["success"].(bool)
	if failed || (hasSuccess && !success) {
		return true
	}
	if code, ok := toNonNegInt(m["exit_code"]); ok && code != 0 {
		return true
	}
	code, ok := toNonNegInt(m["exitCode"])
	return ok && code != 0
}

func stepConversationID(step map[string]any) string {
	return firstNonEmptyStr(strField(step, "conversationId"), strField(step, "conversation_id"))
}

// Select once for the whole window. A primary planner owns its checks even without
// usage; a truncated tail needs positive session-id evidence of worker ownership.
func selectContextOwnerMaps(steps []map[string]any, truncated bool, conversationID string) func(map[string]any, bool) bool {
	primaryOnly := func(_ map[string]any, worker bool) bool { return !worker }
	owner := conversationID
	for _, step := range steps {
		tUpper := normalizeStepType(strField(step, "type"))
		rLower := strings.ToLower(strField(step, "role"))
		if !isAssistantStep(tUpper, rLower) {
			continue
		}
		if !IsContextWorker(step) {
			return primaryOnly
		}
		id := stepConversationID(step)
		if conversationID == "" && owner != "" && id != "" && id != owner {
			return primaryOnly
		}
		if owner == "" {
			owner = id
		}
	}
	return func(step map[string]any, worker bool) bool {
		if !worker {
			return true
		}
		id := stepConversationID(step)
		if truncated {
			return conversationID != "" && id == conversationID
		}
		return id == "" || id == owner
	}
}

// Keep the original byte counts for unclassified steps. Re-encoding their
// maps would change the cost of whitespace and escapes.
func deduplicateSteps(steps []json.RawMessage, maps []map[string]any) ([]map[string]any, []int) {
	out := make([]map[string]any, 0, len(steps))
	sizes := make([]int, 0, len(steps))
	seen := make(map[string]int, len(steps))
	for i, raw := range steps {
		var m map[string]any
		if maps == nil {
			m = parseStepMap(StepRecord{Raw: raw})
		} else {
			m = maps[i]
		}
		if m == nil {
			continue
		}
		t := strings.ToUpper(strField(m, "type"))
		key := stepDedupKey(m, t)
		if pos, exists := seen[key]; exists {
			if t == "PLANNER_RESPONSE" && extractStepUsageMap(out[pos], "").ContextTokens > 0 &&
				extractStepUsageMap(m, "").ContextTokens == 0 {
				continue
			}
			out[pos], sizes[pos] = m, len(raw)
			continue
		}
		if key != "" {
			seen[key] = len(out)
		}
		out = append(out, m)
		sizes = append(sizes, len(raw))
	}
	return out, sizes
}

func stepDedupKey(m map[string]any, t string) string {
	idx, ok := parseExplicitStepIndex(m)
	if !ok || t == "" || IsContextWorker(m) {
		return ""
	}
	key := t + ":" + strconv.Itoa(idx)
	if t == "GENERIC" || t == "TOOL_RESULT" {
		cid := firstNonEmptyStr(strField(m, "tool_call_id"), strField(m, "call_id"), strField(m, "toolCallId"))
		if cid == "" {
			return ""
		}
		key += ":" + cid
	}
	return key
}
