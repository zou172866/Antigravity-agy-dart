package devtools

import (
	"agy-dart/internal/config"
	"agy-dart/internal/transcript"
	"agy-dart/internal/utf8cap"
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

func collectWorkspaceAblationCandidates(
	resolvedWorkspace string,
	env config.Env,
	userCorrections []string,
	hotFiles []RetroHotFile,
	windowDays int,
	sessionsMatched int,
	deadline time.Time,
) []RetroAblationCandidate {
	out := []RetroAblationCandidate{}
	if resolvedWorkspace == "" || time.Now().After(deadline) || !isDirectoryPath(resolvedWorkspace) {
		return out
	}
	harness := AuditHarness(HarnessAuditOptions{
		Workspace:     resolvedWorkspace,
		WorkspaceOnly: true,
		Env:           env,
	})
	if !harness.OK {
		return out
	}

	seenKeys := make(map[string]struct{})
	seenTargets := make(map[string]struct{})
	var blobParts []string
	blobParts = append(blobParts, userCorrections...)
	for _, hf := range hotFiles {
		blobParts = append(blobParts, hf.Path)
	}
	frictionBlob := strings.ToLower(strings.Join(blobParts, " "))

	for _, f := range harness.Findings {
		if len(out) >= maxRetroAblationCandidates {
			break
		}
		flatTarget := redactAndFlatten(f.Target, 80)
		key := flatTarget + ":" + f.Code
		if _, dup := seenKeys[key]; dup {
			continue
		}
		seenKeys[key] = struct{}{}
		seenTargets[flatTarget] = struct{}{}
		out = append(out, RetroAblationCandidate{
			Target: flatTarget,
			Signal: redactAndFlatten(fmt.Sprintf("%s (%s)", f.Code, f.Metric), 110),
			Action: redactAndFlatten(f.Recommendation, 120),
		})
	}

	// Only emit zero-correction low-friction heuristics when >= 3 sessions were observed.
	if sessionsMatched >= 3 {
		for _, sf := range harness.ScannedFiles {
			if len(out) >= maxRetroAblationCandidates {
				break
			}
			if sf.Kind != "rule" && sf.Kind != "skill" {
				continue
			}
			minTok := 500
			if sf.Kind == "skill" {
				minTok = 1000
			}
			if sf.Tokens < minTok {
				continue
			}
			flatTarget := redactAndFlatten(sf.Path, 80)
			if _, dup := seenTargets[flatTarget]; dup {
				continue
			}
			ext := filepath.Ext(sf.Path)
			stem := strings.ToLower(strings.TrimSuffix(filepath.Base(sf.Path), ext))
			parentStem := strings.ToLower(filepath.Base(filepath.Dir(sf.Path)))
			touched := (stem != "" && stem != "agents" && stem != "skill" && strings.Contains(frictionBlob, stem)) ||
				(parentStem != "" && parentStem != "rules" && parentStem != "skills" && strings.Contains(frictionBlob, parentStem))
			if !touched {
				seenTargets[flatTarget] = struct{}{}
				out = append(out, RetroAblationCandidate{
					Target: flatTarget,
					Signal: redactAndFlatten(fmt.Sprintf("~%d tok %s, 0 related corrections across %d session(s) in %dd", sf.Tokens, sf.Kind, sessionsMatched, windowDays), 110),
					Action: "Candidate for ablation slimming; test removing stale rules against evals.",
				})
			}
		}
	}
	return out
}

func marshalCompactNoEscape(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte{'\n'}), nil
}

func enforceRetroReportBudget(report RetroAuditReport, maxBytes int) RetroAuditReport {
	fits := func(r *RetroAuditReport) bool {
		b, err := marshalCompactNoEscape(r)
		return err == nil && len(b) <= maxBytes
	}
	if fits(&report) {
		return report
	}

	trimmed := report
	// Copy slices so we don't alias callers
	trimmed.AblationCandidates = append([]RetroAblationCandidate{}, report.AblationCandidates...)
	trimmed.SkillCandidates = append([]RetroSkillCandidate{}, report.SkillCandidates...)
	trimmed.RuleCandidatesHint = append([]RetroRuleCandidateHint{}, report.RuleCandidatesHint...)
	trimmed.FrictionSignals.UserCorrections = append([]string{}, report.FrictionSignals.UserCorrections...)
	trimmed.FrictionSignals.RecurringErrors = append([]RetroRecurringError{}, report.FrictionSignals.RecurringErrors...)
	trimmed.FrictionSignals.HotFiles = append([]RetroHotFile{}, report.FrictionSignals.HotFiles...)
	trimmed.FrictionSignals.MemoryPitfalls = append([]string{}, report.FrictionSignals.MemoryPitfalls...)
	trimmed.Overview.ProjectAreas = append([]RetroProjectArea{}, report.Overview.ProjectAreas...)
	trimmed.Overview.Models = append([]RetroModelStat{}, report.Overview.Models...)
	trimmed.WorkingWell = append([]RetroWorkingWell{}, report.WorkingWell...)

	trimOps := []func(minKeep int) bool{
		func(m int) bool {
			if len(trimmed.AblationCandidates) > m {
				trimmed.AblationCandidates = trimmed.AblationCandidates[:len(trimmed.AblationCandidates)-1]
				return true
			}
			return false
		},
		func(m int) bool {
			if len(trimmed.SkillCandidates) > m {
				trimmed.SkillCandidates = trimmed.SkillCandidates[:len(trimmed.SkillCandidates)-1]
				return true
			}
			return false
		},
		func(m int) bool {
			if len(trimmed.RuleCandidatesHint) > m {
				trimmed.RuleCandidatesHint = trimmed.RuleCandidatesHint[:len(trimmed.RuleCandidatesHint)-1]
				return true
			}
			return false
		},
		func(m int) bool {
			if len(trimmed.FrictionSignals.UserCorrections) > m {
				trimmed.FrictionSignals.UserCorrections = trimmed.FrictionSignals.UserCorrections[:len(trimmed.FrictionSignals.UserCorrections)-1]
				return true
			}
			return false
		},
		func(m int) bool {
			if len(trimmed.FrictionSignals.RecurringErrors) > m {
				trimmed.FrictionSignals.RecurringErrors = trimmed.FrictionSignals.RecurringErrors[:len(trimmed.FrictionSignals.RecurringErrors)-1]
				return true
			}
			return false
		},
		func(m int) bool {
			if len(trimmed.FrictionSignals.HotFiles) > m {
				trimmed.FrictionSignals.HotFiles = trimmed.FrictionSignals.HotFiles[:len(trimmed.FrictionSignals.HotFiles)-1]
				return true
			}
			return false
		},
		func(m int) bool {
			if len(trimmed.FrictionSignals.MemoryPitfalls) > m {
				trimmed.FrictionSignals.MemoryPitfalls = trimmed.FrictionSignals.MemoryPitfalls[:len(trimmed.FrictionSignals.MemoryPitfalls)-1]
				return true
			}
			return false
		},
		func(m int) bool {
			if len(trimmed.Overview.ProjectAreas) > m {
				trimmed.Overview.ProjectAreas = trimmed.Overview.ProjectAreas[:len(trimmed.Overview.ProjectAreas)-1]
				return true
			}
			return false
		},
		func(m int) bool {
			if len(trimmed.Overview.Models) > m {
				trimmed.Overview.Models = trimmed.Overview.Models[:len(trimmed.Overview.Models)-1]
				return true
			}
			return false
		},
		func(m int) bool {
			if len(trimmed.WorkingWell) > m {
				trimmed.WorkingWell = trimmed.WorkingWell[:len(trimmed.WorkingWell)-1]
				return true
			}
			return false
		},
	}

	for _, minRem := range []int{1, 0} {
		for round := 0; round < 32 && !fits(&trimmed); round++ {
			changed := false
			for _, op := range trimOps {
				if op(minRem) {
					changed = true
					if fits(&trimmed) {
						break
					}
				}
			}
			if !changed {
				break
			}
		}
		if fits(&trimmed) {
			break
		}
	}
	trimmed.Overview.SummaryCapped = true
	return trimmed
}

func resolveRetroBrainRoots(env config.Env, explicit []string) []string {
	if len(explicit) > 0 {
		out := make([]string, 0, len(explicit))
		for _, r := range explicit {
			if t := strings.TrimSpace(r); t != "" {
				abs, err := filepath.Abs(t)
				if err == nil {
					out = append(out, abs)
				}
			}
		}
		return out
	}
	var roots []string
	if env != nil {
		if envDir, ok := env.Lookup("ANTIGRAVITY_GEMINI_DIR"); ok && strings.TrimSpace(envDir) != "" {
			for _, sub := range []string{"antigravity", "antigravity-ide", "antigravity-cli"} {
				roots = append(roots, filepath.Join(strings.TrimSpace(envDir), sub, "brain"))
			}
		}
		if home := strings.TrimSpace(env.Home()); home != "" {
			for _, sub := range []string{"antigravity", "antigravity-ide", "antigravity-cli"} {
				roots = append(roots, filepath.Join(home, ".gemini", sub, "brain"))
			}
		}
	}
	return roots
}

// AuditRetro runs the Stage A read-only cross-session friction & bidirectional retro audit.
func AuditRetro(opts RetroAuditOptions) RetroAuditReport {
	start := time.Now()
	env := opts.Env
	if env == nil {
		env = config.OSEnv()
	}
	snap := config.Load(env)

	safeDays := opts.Days
	if safeDays < 1 {
		safeDays = DefaultRetroDays
	} else if safeDays > 365 {
		safeDays = 365
	}
	safeRecent := opts.Recent
	if safeRecent < 1 {
		safeRecent = DefaultRetroRecent
	} else if safeRecent > 200 {
		safeRecent = 200
	}
	safeBudgetMs := opts.MaxBudgetMs
	if safeBudgetMs < 100 {
		safeBudgetMs = DefaultRetroMaxBudgetMs
	} else if safeBudgetMs > 10000 {
		safeBudgetMs = 10000
	}
	deadline := start.Add(time.Duration(safeBudgetMs) * time.Millisecond)

	nowMs := opts.NowMs
	if nowMs <= 0 {
		nowMs = time.Now().UnixMilli()
	}
	nowTime := time.UnixMilli(nowMs).UTC()
	windowStartMs := nowMs - int64(safeDays)*86400000

	resolvedWorkspace := ""
	if ws := strings.TrimSpace(opts.Workspace); ws != "" {
		if abs, err := filepath.Abs(ws); err == nil {
			resolvedWorkspace = abs
		}
	}
	workspaceFilterKey := ""
	if resolvedWorkspace != "" {
		workspaceFilterKey = normalizeRetroWorkspaceKey(resolvedWorkspace)
	}

	roots := resolveRetroBrainRoots(env, opts.BrainRoots)
	extraBuf := 0
	if workspaceFilterKey != "" {
		extraBuf = safeRecent
	}
	candidates, totalDiscovered, budgetHit := discoverRetroTranscripts(roots, windowStartMs, safeRecent, deadline, extraBuf)

	projectAreaCounts := make(map[string]int)
	modelStats := make(map[string]*RetroModelStat)
	type hotFileAcc struct {
		path       string
		edits      int
		failCycles int
		sessions   map[string]struct{}
	}
	hotFileMap := make(map[string]*hotFileAcc)
	type errAcc struct {
		signature string
		count     int
		sessions  map[string]struct{}
	}
	errorMap := make(map[string]*errAcc)
	bustTotals := make(map[string]int)
	userCorrections := []string{}
	seenCorrectionKeys := make(map[string]struct{})
	type workflowAcc struct {
		workflow       string
		sessions       int
		totalTools     int
		passedSessions int
		sampleGoal     string
	}
	cleanWorkflowMap := make(map[string]*workflowAcc)

	sessionsScanned := 0
	sessionsMatched := 0
	subagentSessions := 0
	hitRateSum := 0.0
	hitRateSessions := 0
	highContextSessions := 0
	lowCacheHitSessions := 0
	highCacheHitSessions := 0
	highCacheHitSum := 0.0
	cleanConvergeSessions := 0
	batchToolSessions := 0
	totalBatchToolCalls := 0
	var earliestMs, latestMs int64
	budgetTruncated := budgetHit

	for _, cand := range candidates {
		if sessionsMatched >= safeRecent {
			break
		}
		if time.Now().After(deadline) {
			budgetTruncated = true
			break
		}

		rawSteps, steps := readRetroTranscriptStepsBounded(cand.filePath, maxRetroTranscriptBytes)
		if len(steps) == 0 {
			continue
		}
		sessionsScanned++

		wsInfo := inferRetroSessionWorkspaces(steps)
		areaLabel := shortRetroWorkspaceLabel(wsInfo.primary)
		projectAreaCounts[areaLabel]++

		if workspaceFilterKey != "" {
			matchesWs := false
			for _, p := range wsInfo.explicitRaw {
				if isPathInsideOrEqual(p, resolvedWorkspace) {
					matchesWs = true
					break
				}
			}
			if !matchesWs {
				for _, p := range wsInfo.toolCwdRaw {
					if isPathInsideOrEqual(p, resolvedWorkspace) {
						matchesWs = true
						break
					}
				}
			}
			if !matchesWs {
				for _, p := range wsInfo.touchedPaths {
					if isPathInsideOrEqual(p, resolvedWorkspace) {
						matchesWs = true
						break
					}
				}
			}
			if !matchesWs {
				continue
			}
		}

		sessionsMatched++

		hasHumanUserInput := false
		hasSubagentSender := false
		sessionBatchCalls := 0
		sessionFailedChecks := 0
		sessionCorrectionCount := 0
		sessionToolCalls := 0
		sessionSawPass := false
		sessionFirstGoal := ""
		var sessionToolChain []string
		seenSessionTools := make(map[string]struct{})
		recentEditedInSession := make(map[string]struct{})
		sessionFileEdits := make(map[string]int)
		sessionFileFails := make(map[string]int)

		workspaceHint := resolvedWorkspace
		if workspaceHint == "" {
			workspaceHint = wsInfo.primary
		}

		for _, step := range steps {
			if step == nil {
				continue
			}
			ts, ok := parseRetroTimeMs(firstNonNil(step["created_at"], step["timestamp"], step["ts"]))
			if !ok {
				ts = cand.mtimeMs
			}
			if ts > 0 {
				if earliestMs == 0 || ts < earliestMs {
					earliestMs = ts
				}
				if latestMs == 0 || ts > latestMs {
					latestMs = ts
				}
			}

			rawType := ""
			if s, ok := step["type"].(string); ok {
				rawType = strings.ToUpper(strings.TrimSpace(s))
			}
			if rawType == "SYSTEM_MESSAGE" {
				stxt := extractRetroStepText(firstNonNil(step["content"], step["text"]))
				if retroSubagentSenderRE.MatchString(stxt) {
					hasSubagentSender = true
				}
			}

			// 1. Authentic USER_INPUT only -> correction extraction
			if userText := ExtractAuthenticUserInput(step); userText != "" {
				hasHumanUserInput = true
				if sessionFirstGoal == "" {
					goalCand := redactAndFlatten(userText, 80)
					if goalCand != "" && !retroBareSlashCmdRE.MatchString(goalCand) && !retroControlCommandRE.MatchString(goalCand) {
						sessionFirstGoal = goalCand
					}
				}
				if snippet := extractCorrectionSnippet(userText); snippet != "" {
					sessionCorrectionCount++
					if len(userCorrections) < maxRetroCorrections {
						dedupKey := strings.ToLower(snippet)
						if _, dup := seenCorrectionKeys[dedupKey]; !dup {
							seenCorrectionKeys[dedupKey] = struct{}{}
							userCorrections = append(userCorrections, snippet)
						}
					}
				}
			}

			// 2. Tool calls -> edit tracking + batch tool usage
			for _, tc := range extractRetroToolCalls(step) {
				sessionToolCalls++
				if tc.bare != "" && len(sessionToolChain) < 6 {
					if _, seen := seenSessionTools[tc.bare]; !seen {
						seenSessionTools[tc.bare] = struct{}{}
						sessionToolChain = append(sessionToolChain, tc.bare)
					}
				}
				if _, isBatch := retroBatchToolNames[tc.bare]; isBatch {
					sessionBatchCalls++
				}
				for _, rawPath := range extractEditedPathsFromRetroCall(tc) {
					norm := normalizeRetroDisplayPath(rawPath, workspaceHint)
					if norm == "" {
						continue
					}
					sessionFileEdits[norm]++
					recentEditedInSession[norm] = struct{}{}
				}
			}

			// 3. Tool results / check failures
			errInfo := extractRetroErrorInfo(step)
			if len(errInfo.signatures) > 0 {
				for _, sig := range errInfo.signatures {
					rec := errorMap[sig]
					if rec == nil {
						rec = &errAcc{signature: sig, sessions: make(map[string]struct{})}
						errorMap[sig] = rec
					}
					rec.count++
					rec.sessions[cand.convID] = struct{}{}
				}
				if !errInfo.isReadGuardDenial {
					sessionFailedChecks++
					for f := range recentEditedInSession {
						sessionFileFails[f]++
					}
				}
			} else if isRetroToolResultOrErrorStep(step) {
				resText := extractRetroStepText(firstNonNil(step["tool_result"], step["output"], step["content"]))
				if retroPassResultRE.MatchString(resText) {
					clear(recentEditedInSession)
					sessionSawPass = true
				}
			}
		}

		if !hasHumanUserInput && hasSubagentSender {
			subagentSessions++
		}

		diag := transcript.AnalyzeSteps(rawSteps, transcript.AnalyzeOptions{Now: nowTime})
		modelName := redactAndFlatten(diag.CurrentModel, 48)
		if modelName == "" {
			modelName = "unknown"
		}
		mStat := modelStats[modelName]
		if mStat == nil {
			mStat = &RetroModelStat{Model: modelName}
			modelStats[modelName] = mStat
		}
		mStat.Sessions++
		mStat.Turns += diag.TurnsWithUsage

		if diag.CacheableTurns >= 1 {
			hitRateSum += diag.WeightedHitRate
			hitRateSessions++
			if diag.CacheableTurns >= 2 && diag.WeightedHitRate < 0.5 {
				lowCacheHitSessions++
			}
			if diag.CacheableTurns >= 2 && diag.WeightedHitRate >= 0.85 {
				highCacheHitSessions++
				highCacheHitSum += diag.WeightedHitRate
			}
		}
		if diag.PeakContextTokens > retroHighContextThreshold {
			highContextSessions++
		}

		if diag.CompactionCount > 0 {
			bustTotals["compaction"] += diag.CompactionCount
		}
		if diag.CacheBusts > diag.CompactionCount {
			bustTotals["prefix_bust"] += diag.CacheBusts - diag.CompactionCount
		}

		for _, oscLabel := range diag.LoopWatch.OscillatingFiles {
			norm := normalizeRetroDisplayPath(oscLabel, workspaceHint)
			if norm == "" {
				continue
			}
			if _, ok := sessionFileFails[norm]; !ok {
				sessionFileFails[norm] = 1
			}
			if _, ok := sessionFileEdits[norm]; !ok {
				sessionFileEdits[norm] = 2
			}
		}

		for norm, fails := range sessionFileFails {
			edits := sessionFileEdits[norm]
			if edits == 0 {
				edits = 1
			}
			rec := hotFileMap[norm]
			if rec == nil {
				rec = &hotFileAcc{path: norm, sessions: make(map[string]struct{})}
				hotFileMap[norm] = rec
			}
			rec.edits += edits
			rec.failCycles += fails
			rec.sessions[cand.convID] = struct{}{}
		}

		if diag.TurnsWithUsage >= 2 && diag.LoopWatch.EditFailOscillations == 0 && sessionFailedChecks == 0 {
			cleanConvergeSessions++
		}

		if hasHumanUserInput &&
			sessionCorrectionCount == 0 &&
			sessionFailedChecks == 0 &&
			diag.LoopWatch.EditFailOscillations == 0 &&
			sessionToolCalls >= 3 &&
			len(sessionToolChain) >= 2 {
			wfSig := strings.Join(sessionToolChain, " -> ")
			wfRec := cleanWorkflowMap[wfSig]
			if wfRec == nil {
				wfRec = &workflowAcc{workflow: wfSig}
				cleanWorkflowMap[wfSig] = wfRec
			}
			wfRec.sessions++
			wfRec.totalTools += sessionToolCalls
			if sessionSawPass {
				wfRec.passedSessions++
			}
			if wfRec.sampleGoal == "" && sessionFirstGoal != "" {
				wfRec.sampleGoal = sessionFirstGoal
			}
		}

		if sessionBatchCalls >= 2 {
			batchToolSessions++
			totalBatchToolCalls += sessionBatchCalls
		}
	}

	// Build sorted slices
	hotFiles := make([]RetroHotFile, 0, len(hotFileMap))
	for _, r := range hotFileMap {
		hotFiles = append(hotFiles, RetroHotFile{
			Path:       r.path,
			FailCycles: r.failCycles,
			Edits:      r.edits,
			Sessions:   len(r.sessions),
		})
	}
	sort.Slice(hotFiles, func(i, j int) bool {
		if hotFiles[i].FailCycles != hotFiles[j].FailCycles {
			return hotFiles[i].FailCycles > hotFiles[j].FailCycles
		}
		if hotFiles[i].Sessions != hotFiles[j].Sessions {
			return hotFiles[i].Sessions > hotFiles[j].Sessions
		}
		if hotFiles[i].Edits != hotFiles[j].Edits {
			return hotFiles[i].Edits > hotFiles[j].Edits
		}
		return hotFiles[i].Path < hotFiles[j].Path
	})
	if len(hotFiles) > maxRetroHotFiles {
		hotFiles = hotFiles[:maxRetroHotFiles]
	}

	recurringErrors := make([]RetroRecurringError, 0, len(errorMap))
	for _, r := range errorMap {
		recurringErrors = append(recurringErrors, RetroRecurringError{
			Signature: r.signature,
			Count:     r.count,
			Sessions:  len(r.sessions),
		})
	}
	sort.Slice(recurringErrors, func(i, j int) bool {
		if recurringErrors[i].Count != recurringErrors[j].Count {
			return recurringErrors[i].Count > recurringErrors[j].Count
		}
		if recurringErrors[i].Sessions != recurringErrors[j].Sessions {
			return recurringErrors[i].Sessions > recurringErrors[j].Sessions
		}
		return recurringErrors[i].Signature < recurringErrors[j].Signature
	})
	if len(recurringErrors) > maxRetroRecurringErrors {
		recurringErrors = recurringErrors[:maxRetroRecurringErrors]
	}

	topBustCauses := make([]RetroCacheBustCause, 0, len(bustTotals))
	for cause, cnt := range bustTotals {
		topBustCauses = append(topBustCauses, RetroCacheBustCause{Cause: cause, Count: cnt})
	}
	sort.Slice(topBustCauses, func(i, j int) bool {
		if topBustCauses[i].Count != topBustCauses[j].Count {
			return topBustCauses[i].Count > topBustCauses[j].Count
		}
		return topBustCauses[i].Cause < topBustCauses[j].Cause
	})
	if len(topBustCauses) > 5 {
		topBustCauses = topBustCauses[:5]
	}

	safetyMonitor := readSafetyAuditStateReadOnly(opts.SafetyStatePath, env.Home(), windowStartMs)
	memoryPitfalls := readWorkspacePitfallAnchors(resolvedWorkspace, opts.MemoryDir, snap)

	projectAreas := make([]RetroProjectArea, 0, len(projectAreaCounts))
	for area, cnt := range projectAreaCounts {
		pct := 0.0
		if sessionsScanned > 0 {
			pct = roundFloat((float64(cnt)/float64(sessionsScanned))*100, 1)
		}
		projectAreas = append(projectAreas, RetroProjectArea{Area: area, Sessions: cnt, Pct: pct})
	}
	sort.Slice(projectAreas, func(i, j int) bool {
		if projectAreas[i].Sessions != projectAreas[j].Sessions {
			return projectAreas[i].Sessions > projectAreas[j].Sessions
		}
		return projectAreas[i].Area < projectAreas[j].Area
	})
	if len(projectAreas) > 6 {
		projectAreas = projectAreas[:6]
	}

	models := make([]RetroModelStat, 0, len(modelStats))
	for _, m := range modelStats {
		models = append(models, *m)
	}
	sort.Slice(models, func(i, j int) bool {
		if models[i].Sessions != models[j].Sessions {
			return models[i].Sessions > models[j].Sessions
		}
		if models[i].Turns != models[j].Turns {
			return models[i].Turns > models[j].Turns
		}
		return models[i].Model < models[j].Model
	})
	if len(models) > 6 {
		models = models[:6]
	}

	workingWell := []RetroWorkingWell{}
	if highCacheHitSessions > 0 {
		workingWell = append(workingWell, RetroWorkingWell{
			Pattern:  "high_kv_cache_efficiency",
			Sessions: highCacheHitSessions,
			Detail:   fmt.Sprintf("%d/%d session(s) sustained >=85%% KV-cache hit rate (avg %s%%).", highCacheHitSessions, sessionsMatched, strconv.FormatFloat(roundFloat((highCacheHitSum/float64(highCacheHitSessions))*100, 1), 'f', -1, 64)),
		})
	}
	if batchToolSessions > 0 {
		workingWell = append(workingWell, RetroWorkingWell{
			Pattern:  "batched_tool_execution",
			Sessions: batchToolSessions,
			Detail:   fmt.Sprintf("%d/%d session(s) leveraged batch tools (%d calls) to cut round-trips.", batchToolSessions, sessionsMatched, totalBatchToolCalls),
		})
	}
	if cleanConvergeSessions > 0 {
		workingWell = append(workingWell, RetroWorkingWell{
			Pattern:  "low_retry_convergence",
			Sessions: cleanConvergeSessions,
			Detail:   fmt.Sprintf("%d/%d session(s) converged with zero edit-fail oscillations.", cleanConvergeSessions, sessionsMatched),
		})
	}
	if len(workingWell) > 3 {
		workingWell = workingWell[:3]
	}

	ruleHints := []RetroRuleCandidateHint{}
	for i := 0; i < len(hotFiles) && i < 2; i++ {
		hf := hotFiles[i]
		ruleHints = append(ruleHints, RetroRuleCandidateHint{
			Source: "hot_file",
			Signal: fmt.Sprintf("%s (%d fail cycles across %d session(s))", hf.Path, hf.FailCycles, hf.Sessions),
			Focus:  fmt.Sprintf("Document invariants & required verification before editing %s.", hf.Path),
		})
	}
	for i := 0; i < len(userCorrections) && i < 2; i++ {
		ruleHints = append(ruleHints, RetroRuleCandidateHint{
			Source: "user_correction",
			Signal: userCorrections[i],
			Focus:  "Encode explicit preference/guardrail in AGENTS.md to prevent repeated user interruption.",
		})
	}
	for i := 0; i < len(recurringErrors) && i < 2; i++ {
		re := recurringErrors[i]
		ruleHints = append(ruleHints, RetroRuleCandidateHint{
			Source: "recurring_error",
			Signal: fmt.Sprintf("%s (x%d)", re.Signature, re.Count),
			Focus:  "Add pre-check or troubleshooting anchor for this recurring failure signature.",
		})
	}
	if len(ruleHints) > 6 {
		ruleHints = ruleHints[:6]
	}

	wfList := make([]*workflowAcc, 0, len(cleanWorkflowMap))
	for _, w := range cleanWorkflowMap {
		wfList = append(wfList, w)
	}
	sort.Slice(wfList, func(i, j int) bool {
		if wfList[i].sessions != wfList[j].sessions {
			return wfList[i].sessions > wfList[j].sessions
		}
		if wfList[i].passedSessions != wfList[j].passedSessions {
			return wfList[i].passedSessions > wfList[j].passedSessions
		}
		if wfList[i].totalTools != wfList[j].totalTools {
			return wfList[i].totalTools > wfList[j].totalTools
		}
		return wfList[i].workflow < wfList[j].workflow
	})
	if len(wfList) > maxRetroSkillCandidates {
		wfList = wfList[:maxRetroSkillCandidates]
	}
	skillCandidates := make([]RetroSkillCandidate, 0, len(wfList))
	for _, w := range wfList {
		denom := w.sessions
		if denom < 1 {
			denom = 1
		}
		skillCandidates = append(skillCandidates, RetroSkillCandidate{
			Workflow:       redactAndFlatten(w.workflow, 96),
			Sessions:       w.sessions,
			AvgTools:       roundFloat(float64(w.totalTools)/float64(denom), 1),
			PassedSessions: w.passedSessions,
			SampleGoal:     redactAndFlatten(w.sampleGoal, 80),
		})
	}

	ablationCandidates := collectWorkspaceAblationCandidates(
		resolvedWorkspace,
		env,
		userCorrections,
		hotFiles,
		safeDays,
		sessionsMatched,
		deadline,
	)

	avgCacheHitRate := 0.0
	if hitRateSessions > 0 {
		avgCacheHitRate = roundFloat(hitRateSum/float64(hitRateSessions), 4)
	}
	highContextPct := 0.0
	if sessionsMatched > 0 {
		highContextPct = roundFloat((float64(highContextSessions)/float64(sessionsMatched))*100, 1)
	}

	fromDate := time.UnixMilli(windowStartMs).UTC().Format("2006-01-02")
	if earliestMs > 0 {
		fromDate = time.UnixMilli(earliestMs).UTC().Format("2006-01-02")
	}
	toDate := time.UnixMilli(nowMs).UTC().Format("2006-01-02")
	if latestMs > 0 {
		toDate = time.UnixMilli(latestMs).UTC().Format("2006-01-02")
	}

	var wsFilterPtr *string
	if resolvedWorkspace != "" {
		lbl := shortRetroWorkspaceLabel(resolvedWorkspace)
		wsFilterPtr = &lbl
	}

	rawReport := RetroAuditReport{
		OK: true,
		Overview: RetroOverview{
			WindowDays:          safeDays,
			RecentLimit:         safeRecent,
			WorkspaceFilter:     wsFilterPtr,
			SessionsDiscovered:  totalDiscovered,
			SessionsScanned:     sessionsScanned,
			SessionsMatched:     sessionsMatched,
			SubagentSessions:    subagentSessions,
			TimeRange:           RetroTimeRange{From: fromDate, To: toDate},
			ProjectAreas:        projectAreas,
			Models:              models,
			AvgCacheHitRate:     avgCacheHitRate,
			HighContextSessions: highContextSessions,
			HighContextPct:      highContextPct,
			ElapsedMs:           time.Since(start).Milliseconds(),
			BudgetTruncated:     budgetTruncated,
			SummaryCapped:       false,
		},
		FrictionSignals: RetroFrictionSignals{
			HotFiles:        hotFiles,
			UserCorrections: userCorrections,
			RecurringErrors: recurringErrors,
			SafetyAndCacheDrags: RetroSafetyAndCacheDrags{
				LowCacheHitSessions: lowCacheHitSessions,
				TopCacheBustCauses:  topBustCauses,
				SafetyMonitor:       safetyMonitor,
			},
			MemoryPitfalls: memoryPitfalls,
		},
		WorkingWell:        workingWell,
		RuleCandidatesHint: ruleHints,
		AblationCandidates: ablationCandidates,
		SkillCandidates:    skillCandidates,
	}

	return enforceRetroReportBudget(rawReport, MaxRetroSummaryBytes)
}

// FormatRetroMarkdown renders the Stage A retro audit report as Markdown strictly <= 6144 UTF-8 bytes.
func FormatRetroMarkdown(report RetroAuditReport) string {
	if !report.OK {
		reason := report.Reason
		if reason == "" {
			reason = "unknown_error"
		}
		return "Retro audit failed: " + reason
	}
	ov := report.Overview
	fr := report.FrictionSignals
	hitPct := strconv.FormatFloat(roundFloat(ov.AvgCacheHitRate*100, 1), 'f', -1, 64) + "%"

	promptSkeleton := strings.Join([]string{
		"## Stage B Synthesis Prompt (Paste into Main Session)",
		"",
		"Based ONLY on the hard facts above, produce a concise 4-section retrospective:",
		"1. **What's Working** — highlight proven habits to keep.",
		"2. **Friction Analysis** — diagnose root causes behind hot files, corrections, and recurring errors.",
		"3. **Rule Diff (`AGENTS.md` / `/learn`)** — <=5 rules to ADD for repeated friction + stale/over-scaffolded rules to PRUNE via ablation.",
		"4. **Skill Distillation & Quick Wins** — turn proven zero-correction workflows into concise Skills + 2-3 immediate config tweaks.",
	}, "\n")

	headerLines := []string{
		fmt.Sprintf("# agy-dart Cross-Session Retro Audit (%s .. %s)", ov.TimeRange.From, ov.TimeRange.To),
		"",
		fmt.Sprintf("- **Sessions**: %d matched (%d scanned, %d subagent) | **Window**: %dd", ov.SessionsMatched, ov.SessionsScanned, ov.SubagentSessions, ov.WindowDays),
		fmt.Sprintf("- **Cache Hit Avg**: %s | **High Context (>130k)**: %d (%s%%) | **Elapsed**: %dms", hitPct, ov.HighContextSessions, strconv.FormatFloat(ov.HighContextPct, 'f', -1, 64), ov.ElapsedMs),
	}
	if ov.WorkspaceFilter != nil && *ov.WorkspaceFilter != "" {
		headerLines = append(headerLines, fmt.Sprintf("- **Workspace Filter**: `%s`", *ov.WorkspaceFilter))
	}
	if len(ov.ProjectAreas) > 0 {
		parts := make([]string, len(ov.ProjectAreas))
		for i, p := range ov.ProjectAreas {
			parts[i] = fmt.Sprintf("%s (%d, %s%%)", p.Area, p.Sessions, strconv.FormatFloat(p.Pct, 'f', -1, 64))
		}
		headerLines = append(headerLines, "- **Project Areas**: "+strings.Join(parts, "; "))
	}
	if len(ov.Models) > 0 {
		parts := make([]string, len(ov.Models))
		for i, m := range ov.Models {
			parts[i] = fmt.Sprintf("%s (%ds/%dt)", m.Model, m.Sessions, m.Turns)
		}
		headerLines = append(headerLines, "- **Models**: "+strings.Join(parts, "; "))
	}

	var bodyLines []string
	bodyLines = append(bodyLines, "", "## Working Well")
	if len(report.WorkingWell) == 0 {
		bodyLines = append(bodyLines, "- No benchmark efficiency patterns observed yet.")
	} else {
		for _, w := range report.WorkingWell {
			bodyLines = append(bodyLines, fmt.Sprintf("- **%s**: %s", w.Pattern, w.Detail))
		}
	}

	bodyLines = append(bodyLines, "", "## Friction Signals")
	if len(fr.HotFiles) > 0 {
		bodyLines = append(bodyLines, "### Hot Files (Edit -> Fail Churn)")
		for _, f := range fr.HotFiles {
			bodyLines = append(bodyLines, fmt.Sprintf("- `%s` — %d fail cycle(s), %d edit(s), %d session(s)", f.Path, f.FailCycles, f.Edits, f.Sessions))
		}
	}
	if len(fr.UserCorrections) > 0 {
		bodyLines = append(bodyLines, "### User Corrections (USER_INPUT Only)")
		for _, c := range fr.UserCorrections {
			bodyLines = append(bodyLines, "- "+c)
		}
	}
	if len(fr.RecurringErrors) > 0 {
		bodyLines = append(bodyLines, "### Recurring Errors")
		for _, e := range fr.RecurringErrors {
			bodyLines = append(bodyLines, fmt.Sprintf("- `%s` — x%d (%d session(s))", e.Signature, e.Count, e.Sessions))
		}
	}

	drags := fr.SafetyAndCacheDrags
	bustNote := "none"
	if len(drags.TopCacheBustCauses) > 0 {
		parts := make([]string, len(drags.TopCacheBustCauses))
		for i, b := range drags.TopCacheBustCauses {
			parts[i] = fmt.Sprintf("%s=%d", b.Cause, b.Count)
		}
		bustNote = strings.Join(parts, ", ")
	}
	safetyNote := "state unavailable"
	if drags.SafetyMonitor.Available {
		safetyNote = fmt.Sprintf("prechecks=%d, heavy=%d, 429=%d", drags.SafetyMonitor.PrecheckCalls, drags.SafetyMonitor.HeavyCalls, drags.SafetyMonitor.RateLimit429Count)
	}
	bodyLines = append(bodyLines,
		"### Cache & Safety Drags",
		fmt.Sprintf("- Low cache hit (<50%%): %d session(s) | Bust causes: %s", drags.LowCacheHitSessions, bustNote),
		"- Safety Monitor: "+safetyNote,
	)
	if len(fr.MemoryPitfalls) > 0 {
		bodyLines = append(bodyLines, "### Memory Pitfall Anchors")
		for _, p := range fr.MemoryPitfalls {
			bodyLines = append(bodyLines, "- "+p)
		}
	}

	if len(report.RuleCandidatesHint) > 0 {
		bodyLines = append(bodyLines, "", "## Rule Candidate Seeds")
		for _, r := range report.RuleCandidatesHint {
			bodyLines = append(bodyLines, fmt.Sprintf("- [%s] %s -> %s", r.Source, r.Signal, r.Focus))
		}
	}
	if len(report.AblationCandidates) > 0 {
		bodyLines = append(bodyLines, "", "## Ablation Candidates (Prune Stale / Over-Scaffolded Rules)")
		for _, a := range report.AblationCandidates {
			bodyLines = append(bodyLines, fmt.Sprintf("- `%s` — %s -> %s", a.Target, a.Signal, a.Action))
		}
	}
	if len(report.SkillCandidates) > 0 {
		bodyLines = append(bodyLines, "", "## Proven Workflows (Skill Distillation Candidates)")
		for _, sk := range report.SkillCandidates {
			goalNote := ""
			if sk.SampleGoal != "" {
				goalNote = fmt.Sprintf(` | sample: "%s"`, sk.SampleGoal)
			}
			bodyLines = append(bodyLines, fmt.Sprintf("- `%s` (%d clean session(s), avg %s tools%s)", sk.Workflow, sk.Sessions, strconv.FormatFloat(sk.AvgTools, 'f', -1, 64), goalNote))
		}
	}

	fixedTail := "\n\n" + promptSkeleton
	headText := strings.Join(headerLines, "\n")
	fullBody := "\n" + strings.Join(bodyLines, "\n")
	fullCombined := headText + fullBody + fixedTail
	if len(fullCombined) <= MaxRetroSummaryBytes {
		return fullCombined
	}

	const trimNote = "\n- ...(trimmed)"
	fixedBytes := len(headText) + len(fixedTail)
	budgetForBody := MaxRetroSummaryBytes - fixedBytes - len(trimNote)
	var kept []string
	usedBytes := 0
	for _, line := range bodyLines {
		piece := "\n" + line
		if usedBytes+len(piece) > budgetForBody {
			break
		}
		kept = append(kept, line)
		usedBytes += len(piece)
	}
	trimmedBody := trimNote
	if len(kept) > 0 {
		trimmedBody = "\n" + strings.Join(kept, "\n") + trimNote
	}
	combined := headText + trimmedBody + fixedTail
	if len(combined) <= MaxRetroSummaryBytes {
		return combined
	}
	return utf8cap.Truncate(combined, MaxRetroSummaryBytes)
}
