package hooks

import (
	"encoding/json"
	"strings"
	"time"

	"agy-dart/internal/identity"
	"agy-dart/internal/lazyre"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/store"
	"agy-dart/internal/transcript"
)

var (
	savingsToolRE           = lazyre.New(`^(?:mcp_+agy[-_]dart(?:_(?:fast|context|unified|agy[-_]dart))?_+)?(batch_search|read_slices|apply_edits|run_checks|ctx_execute|ctx_batch|ctx_index|ctx_search)$`)
	namespacedSavingsToolRE = lazyre.New(`^mcp_+agy[-_]dart(?:_(?:fast|context|unified|agy[-_]dart))?_+(batch_search|read_slices|apply_edits|run_checks|ctx_execute|ctx_batch|ctx_index|ctx_search)$`)
	executionReceiptHeadRE  = lazyre.New(`^\s*\{\s*"executionReceipt"\s*:\s*"([0-9a-f]{32})"\s*[,}]`)
)

func unquoteScalar(raw string) string {
	s := strings.TrimSpace(raw)
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		return strings.TrimSpace(s[1 : len(s)-1])
	}
	return s
}

func isReceiptTool(tool string) bool {
	return tool == "ctx_execute" || tool == "ctx_index" || tool == "ctx_batch"
}

func extractCompletedAtHeaderMs(text string) (int64, bool) {
	s := strings.ReplaceAll(text, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	var bestCompleted int64
	for {
		isCompleted := strings.HasPrefix(s, "Completed At:")
		isCreated := strings.HasPrefix(s, "Created At:")
		if !isCompleted && !isCreated {
			break
		}
		nl := strings.IndexByte(s, '\n')
		var line string
		if nl < 0 {
			line = s
			s = ""
		} else {
			line = s[:nl]
			s = s[nl+1:]
		}
		if isCompleted {
			rawTs := strings.TrimSpace(strings.TrimPrefix(line, "Completed At:"))
			if parsed, err := time.Parse(time.RFC3339Nano, rawTs); err == nil {
				if ms := parsed.UnixMilli(); ms > bestCompleted {
					bestCompleted = ms
				}
			}
		}
		if nl < 0 {
			break
		}
	}
	return bestCompleted, bestCompleted > 0
}

// executionReceiptFromText matches only an outer first-key executionReceipt in a
// context tool JSON reply (after stripping any host transcript timestamp header).
func executionReceiptFromText(text string) string {
	if text == "" {
		return ""
	}
	body := store.StripTimestampHeaders(text)
	m := executionReceiptHeadRE.FindStringSubmatch(body)
	if len(m) != 2 {
		return ""
	}
	return m[1]
}

func parseSavingsToolName(rawName string, rawArgs map[string]any, requireNamespace bool) (string, map[string]any, bool) {
	name := stripHostNamespace(rawName)
	args := rawArgs
	if name == "call_mcp_tool" {
		server := unquoteScalar(firstNonEmptyStr(args, "ServerName", "serverName"))
		tool := unquoteScalar(firstNonEmptyStr(args, "ToolName", "toolName"))
		if server == "" || tool == "" {
			return "", nil, false
		}
		name = "mcp_" + server + "_" + tool
		args = wrappedMCPArgs(args)
		if match := namespacedSavingsToolRE.FindStringSubmatch(name); match != nil {
			return match[1], args, true
		}
		return "", nil, false
	}
	re := savingsToolRE
	if requireNamespace {
		re = namespacedSavingsToolRE
	}
	if match := re.FindStringSubmatch(name); match != nil {
		return match[1], args, true
	}
	return "", nil, false
}

func savingsTool(c Call) (string, map[string]any, bool) {
	if c.Tool == nil || c.Result == nil || c.Result.Output == "" || c.ID.Direct.IsDefaultOrEmpty() {
		return "", nil, false
	}
	// On ClaudeCode dialect (or tool_name payloads without toolCall), require explicit agy-dart namespace
	// so bare third-party tool names cannot accidentally match.
	requireNS := c.Dialect != Antigravity
	return parseSavingsToolName(c.Tool.Name, c.Tool.Args, requireNS)
}

func collectVerifiedRealRoots(q store.Q, owner identity.ConvID, c Call, preBoundWorkspace string) []pathutil.Abs {
	seen := make(map[string]struct{}, 4)
	var roots []pathutil.Abs
	addDir := func(raw string) {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			return
		}
		abs, err := pathutil.Resolve("", raw)
		if err != nil {
			return
		}
		real, err := pathutil.Real(abs)
		if err != nil || pathutil.InsideInstalledPlugin(real) {
			return
		}
		k := pathutil.Key(real)
		if _, dup := seen[k]; dup {
			return
		}
		seen[k] = struct{}{}
		roots = append(roots, real)
	}
	if c.Cwd != "" {
		addDir(string(c.Cwd))
	}
	for _, ws := range c.Workspaces {
		addDir(string(ws))
	}
	if preBoundWorkspace != "" {
		addDir(preBoundWorkspace)
	} else if !owner.IsDefaultOrEmpty() {
		if sw, ok, err := store.GetMeta(q, store.KeySessionWorkspace(owner)); err == nil && ok {
			addDir(sw.Dir())
		}
	}
	return roots
}

func resolveClaimDirs(allowedRoots []pathutil.Abs, baseCwd pathutil.Abs, args map[string]any) []string {
	if len(allowedRoots) == 0 {
		return nil
	}
	if p := firstNonEmptyStr(args, "cwd"); p != "" {
		base := string(baseCwd)
		if base == "" {
			base = string(allowedRoots[0])
		}
		abs, err := pathutil.Resolve(base, p)
		if err != nil {
			return nil
		}
		dir, err := pathutil.Real(abs)
		if err != nil {
			return nil
		}
		for _, root := range allowedRoots {
			if pathutil.Contains(root, dir) {
				return []string{string(dir)}
			}
		}
		return nil
	}
	out := make([]string, len(allowedRoots))
	for i, r := range allowedRoots {
		out[i] = string(r)
	}
	return out
}

func claimToolSavings(q store.Q, c Call, tool string, args map[string]any, now int64) {
	owner := c.ID.Direct
	if owner.IsDefaultOrEmpty() {
		return
	}
	allowedRoots := collectVerifiedRealRoots(q, owner, c, "")
	targetDirs := resolveClaimDirs(allowedRoots, c.Cwd, args)
	if len(targetDirs) == 0 {
		return
	}
	if isReceiptTool(tool) {
		if receipt := executionReceiptFromText(c.Result.Output); receipt != "" {
			_ = q.ClaimExecutionReceiptStats(owner, targetDirs, receipt)
		}
	}
	_ = q.ClaimReplyStatsInDirs(owner, targetDirs, tool, c.Result.Output, now)
}

type pendingTranscriptSavingsCall struct {
	tool string
	args map[string]any
}

func extractTranscriptStepText(m map[string]any) string {
	for _, k := range []string{"content", "text"} {
		if s, ok := m[k].(string); ok && strings.TrimSpace(s) != "" {
			return s
		}
		if s := extractMCPContentText(m[k]); strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}

func extractTranscriptStepTimeMs(m map[string]any) (int64, bool) {
	for _, k := range []string{"created_at", "createdAt", "timestamp"} {
		if s, ok := strVal(m[k]); ok && s != "" {
			if parsed, err := time.Parse(time.RFC3339Nano, s); err == nil {
				if ms := parsed.UnixMilli(); ms > 0 {
					return ms, true
				}
			}
		}
	}
	return 0, false
}

func extractTranscriptCallArgs(cm map[string]any) map[string]any {
	for _, k := range []string{"args", "arguments", "input"} {
		if parsed := parseMaybeJSONMap(cm[k]); parsed != nil {
			return parsed
		}
	}
	if fn, ok := mapVal(cm["function"]); ok {
		return extractTranscriptCallArgs(fn)
	}
	return nil
}

type transcriptReplyCandidate struct {
	tool       string
	fp         string
	targetDirs []string
	anchorMs   int64
}

// claimTranscriptSavings reconciles anonymous MCP savings events from the already-loaded
// transcript tail when the host omitted tool output in PostToolUse or raced with DB flush.
// Only stats attribution (claimed_conv) is updated; session_id and private content stay isolated.
func claimTranscriptSavings(q store.Q, c Call, steps []json.RawMessage, preBoundWorkspace string) {
	owner := c.ID.Direct
	if owner.IsDefaultOrEmpty() || len(steps) == 0 {
		return
	}
	allowedRoots := collectVerifiedRealRoots(q, owner, c, preBoundWorkspace)
	if len(allowedRoots) == 0 {
		return
	}

	byID := make(map[string]pendingTranscriptSavingsCall)
	byStep := make(map[int]pendingTranscriptSavingsCall)
	var candidates []transcriptReplyCandidate

	for _, raw := range steps {
		if len(raw) == 0 {
			continue
		}
		var m map[string]any
		if json.Unmarshal(raw, &m) != nil || m == nil {
			continue
		}
		stepConv := firstNonEmptyStr(m, "conversationId", "conversation_id")
		if transcript.IsContextWorker(m) {
			if stepConv != string(owner) {
				continue
			}
		} else if stepConv != "" && stepConv != string(owner) {
			continue
		}
		tUpper := strings.TrimPrefix(strings.ToUpper(strings.TrimSpace(firstNonEmptyStr(m, "type"))), "CORTEX_STEP_TYPE_")
		role := strings.ToLower(strings.TrimSpace(firstNonEmptyStr(m, "role")))
		if tUpper == "PLANNER_RESPONSE" || role == "assistant" || tUpper == "ASSISTANT" {
			clear(byStep)
			calls, ok := m["tool_calls"].([]any)
			if !ok || len(calls) == 0 {
				continue
			}
			plannerIdx, hasPlannerIdx := firstIntVal(m, "step_index", "stepIndex")
			for offset, item := range calls {
				cm, ok := item.(map[string]any)
				if !ok || cm == nil {
					continue
				}
				rawName := firstNonEmptyStr(cm, "name")
				if rawName == "" {
					if fn, ok := mapVal(cm["function"]); ok {
						rawName = firstNonEmptyStr(fn, "name")
					}
				}
				if rawName == "" {
					continue
				}
				callArgs := extractTranscriptCallArgs(cm)
				tool, innerArgs, matched := parseSavingsToolName(rawName, callArgs, false)
				if !matched {
					continue
				}
				rec := pendingTranscriptSavingsCall{tool: tool, args: innerArgs}
				if cid := firstNonEmptyStr(cm, "id", "tool_call_id", "call_id", "toolCallId"); cid != "" {
					byID[cid] = rec
				}
				if hasPlannerIdx {
					byStep[plannerIdx+offset+1] = rec
				}
			}
			continue
		}

		if tUpper != "GENERIC" && tUpper != "TOOL_RESULT" {
			continue
		}
		var matched pendingTranscriptSavingsCall
		var found bool
		if cid := firstNonEmptyStr(m, "tool_call_id", "call_id", "toolCallId"); cid != "" {
			if rec, ok := byID[cid]; ok {
				matched = rec
				found = true
				delete(byID, cid)
			}
		} else if stepIdx, hasIdx := firstIntVal(m, "step_index", "stepIndex"); hasIdx {
			if rec, ok := byStep[stepIdx]; ok {
				matched = rec
				found = true
				delete(byStep, stepIdx)
			}
		}
		if !found {
			continue
		}
		content := extractTranscriptStepText(m)
		if content == "" {
			continue
		}
		targetDirs := resolveClaimDirs(allowedRoots, c.Cwd, matched.args)
		if len(targetDirs) == 0 {
			continue
		}
		if isReceiptTool(matched.tool) {
			if receipt := executionReceiptFromText(content); receipt != "" {
				_ = q.ClaimExecutionReceiptStats(owner, targetDirs, receipt)
			}
		}
		// Only claim by reply fingerprint when a reliable completion timestamp is present;
		// never guess with nowMs for undated historical steps.
		anchorMs, hasTs := extractCompletedAtHeaderMs(content)
		if !hasTs {
			anchorMs, hasTs = extractTranscriptStepTimeMs(m)
		}
		if hasTs {
			if fp := store.ReplyFingerprint(content); fp != "" {
				candidates = append(candidates, transcriptReplyCandidate{
					tool:       matched.tool,
					fp:         fp,
					targetDirs: targetDirs,
					anchorMs:   anchorMs,
				})
			}
		}
	}

	for _, cand := range candidates {
		candSec := cand.anchorMs / 1000
		expectedCount := 0
		for _, other := range candidates {
			if other.tool != cand.tool || other.fp != cand.fp {
				continue
			}
			otherSec := other.anchorMs / 1000
			if otherSec < candSec-60 || otherSec > candSec+1 {
				continue
			}
			expectedCount++
		}
		if expectedCount > 0 {
			_ = q.ClaimReplayFingerprintStatsInDirs(owner, cand.targetDirs, cand.tool, cand.fp, cand.anchorMs, expectedCount)
		}
	}
}
