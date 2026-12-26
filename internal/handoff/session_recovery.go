package handoff

import (
	"agy-dart/internal/checkid"
	"agy-dart/internal/identity"
	"agy-dart/internal/lazyre"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/store"
	"agy-dart/internal/transcript"
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
)

var preferredTranscriptCandidates = [][]string{
	{".system_generated", "logs", "transcript.jsonl"},
	{".system_generated", "transcript.jsonl"},
	{"transcript.jsonl"},
	{".system_generated", "logs", "transcript_full.jsonl"},
	{".system_generated", "transcript_full.jsonl"},
	{"transcript_full.jsonl"},
}

var reBatchFailedSummary = lazyre.New(`,\s*(\d+)\s+failed\b`)

// BrainDirInfo holds both the caller-supplied root and canonical real root for a conversation.
type BrainDirInfo struct {
	Root        pathutil.Abs
	RealRoot    pathutil.Abs
	ConvDir     pathutil.Abs
	RealConvDir pathutil.Abs
}

// ResolveConversationBrainDir resolves the conversation's brain directory under extraRoots
// and (optionally) default ~/.gemini/*/brain roots while guarding against symlink escapes.
func ResolveConversationBrainDir(convID identity.ConvID, extraRoots []pathutil.Abs, includeDefaultRoots bool) (BrainDirInfo, bool) {
	return ResolveConversationBrainDirWithEnv(convID, extraRoots, includeDefaultRoots, nil)
}

// ResolveConversationBrainDirWithEnv resolves the conversation's brain directory using lookupEnv
// (falling back to os.LookupEnv when nil) instead of reading process env directly.
func ResolveConversationBrainDirWithEnv(convID identity.ConvID, extraRoots []pathutil.Abs, includeDefaultRoots bool, lookupEnv func(string) (string, bool)) (BrainDirInfo, bool) {
	if lookupEnv == nil {
		lookupEnv = os.LookupEnv
	}
	safeID := identity.SanitizeConvID(string(convID))
	if safeID == "" || safeID.IsDefaultOrEmpty() {
		return BrainDirInfo{}, false
	}
	if strings.EqualFold(string(safeID), "all") || strings.EqualFold(string(safeID), "app") || strings.EqualFold(string(safeID), "lifetime") {
		return BrainDirInfo{}, false
	}

	var rawRoots []string
	for _, r := range extraRoots {
		if r != "" {
			rawRoots = append(rawRoots, string(r))
		}
	}
	disVal, _ := lookupEnv("AGY_DART_TEST_DISABLE_DEFAULT_BRAIN_ROOTS")
	if includeDefaultRoots && disVal != "1" {
		if envDir, _ := lookupEnv("ANTIGRAVITY_GEMINI_DIR"); strings.TrimSpace(envDir) != "" {
			for _, sub := range []string{"antigravity", "antigravity-ide", "antigravity-cli"} {
				rawRoots = append(rawRoots, filepath.Join(strings.TrimSpace(envDir), sub, "brain"))
			}
		}
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			for _, sub := range []string{"antigravity", "antigravity-ide", "antigravity-cli"} {
				rawRoots = append(rawRoots, filepath.Join(home, ".gemini", sub, "brain"))
			}
		}
	}

	seen := make(map[string]bool, len(rawRoots))
	for _, raw := range rawRoots {
		rootAbs, err := pathutil.Resolve("", raw)
		if err != nil {
			continue
		}
		realRoot, err := pathutil.Real(rootAbs)
		if err != nil {
			continue
		}
		k := pathutil.Key(realRoot)
		if seen[k] {
			continue
		}
		seen[k] = true

		convCand, err := pathutil.Resolve(string(realRoot), string(safeID))
		if err != nil || !pathutil.Contains(realRoot, convCand) {
			continue
		}
		realConv, err := pathutil.Real(convCand)
		if err != nil || !pathutil.Contains(realRoot, realConv) {
			continue
		}
		st, err := os.Stat(string(realConv))
		if err != nil || !st.IsDir() {
			continue
		}
		logicalConv := pathutil.Abs(filepath.Join(string(rootAbs), string(safeID)))
		return BrainDirInfo{
			Root:        rootAbs,
			RealRoot:    realRoot,
			ConvDir:     logicalConv,
			RealConvDir: realConv,
		}, true
	}
	return BrainDirInfo{}, false
}

// FindConversationTranscripts locates primary and optional sibling transcript_full.jsonl inside dir.
func FindConversationTranscripts(dir BrainDirInfo) (primary pathutil.Abs, full pathutil.Abs) {
	if dir.RealConvDir == "" {
		return "", ""
	}
	for _, segs := range preferredTranscriptCandidates {
		cand, err := pathutil.Resolve(string(dir.RealConvDir), filepath.Join(segs...))
		if err != nil || !pathutil.Contains(dir.RealConvDir, cand) {
			continue
		}
		realCand, err := pathutil.Real(cand)
		if err != nil || !pathutil.Contains(dir.RealConvDir, realCand) {
			continue
		}
		st, err := os.Stat(string(realCand))
		if err == nil && st.Mode().IsRegular() {
			primary = realCand
			break
		}
	}
	if primary == "" {
		return "", ""
	}
	if filepath.Base(string(primary)) == "transcript.jsonl" {
		relDir, err := filepath.Rel(string(dir.RealConvDir), filepath.Dir(string(primary)))
		if err == nil && relDir != ".." && !strings.HasPrefix(relDir, "..") {
			fullCand := filepath.Join(string(dir.RealConvDir), relDir, "transcript_full.jsonl")
			if realFull, rErr := pathutil.Real(pathutil.Abs(fullCand)); rErr == nil && pathutil.Contains(dir.RealConvDir, realFull) {
				if st, sErr := os.Stat(string(realFull)); sErr == nil && st.Mode().IsRegular() {
					full = realFull
				}
			}
		}
	}
	return primary, full
}

// VerifyTranscriptAlias reports whether candidate matches primary, full, or their
// verified brain-root alias spelling (e.g. a junction or short Windows path above the conversation).
func VerifyTranscriptAlias(dir BrainDirInfo, primary, full, candidate pathutil.Abs) bool {
	if candidate == "" {
		return true
	}
	if primary == "" {
		return false
	}
	candAbs, err := pathutil.Resolve("", string(candidate))
	if err != nil {
		return false
	}
	matchesFile := func(file pathutil.Abs) bool {
		if file == "" {
			return false
		}
		if pathutil.Key(candAbs) == pathutil.Key(file) {
			return true
		}
		if dir.Root != "" && dir.RealRoot != "" {
			if rel, rErr := filepath.Rel(string(dir.RealRoot), string(file)); rErr == nil && rel != ".." && !strings.HasPrefix(rel, "..") {
				viaRoot := pathutil.Abs(filepath.Join(string(dir.Root), rel))
				if pathutil.Key(candAbs) == pathutil.Key(viaRoot) {
					return true
				}
				if runtime.GOOS == "windows" {
					// Handle 8.3 short paths on the same root when suffix matches.
					if stA, e1 := os.Stat(string(candAbs)); e1 == nil {
						if stB, e2 := os.Stat(string(viaRoot)); e2 == nil && os.SameFile(stA, stB) {
							return matchesWindowsAliasSuffix(string(candAbs), rel)
						}
					}
				}
			}
		}
		return false
	}
	return matchesFile(primary) || matchesFile(full)
}

func matchesWindowsAliasSuffix(candAbs, rel string) bool {
	relSlash := strings.TrimPrefix(strings.ReplaceAll(rel, "\\", "/"), "/")
	candSlash := strings.ReplaceAll(candAbs, "\\", "/")
	for strings.HasSuffix(candSlash, "/") && len(candSlash) > 1 {
		candSlash = candSlash[:len(candSlash)-1]
	}
	if relSlash == "" || len(candSlash) <= len(relSlash) {
		return false
	}
	idx := len(candSlash) - len(relSlash)
	return candSlash[idx-1] == '/' && strings.EqualFold(candSlash[idx:], relSlash)
}

type agedProbeProof struct {
	Name     string
	Command  string
	Launched int64
	Before   int64
}

func parseJSONStepMap(raw json.RawMessage) (map[string]any, bool) {
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil || m == nil {
		return nil, false
	}
	return m, true
}

func stepBelongsToConv(m map[string]any, convID string) bool {
	if isSubagentStepMap(m) {
		return false
	}
	if convID == "" {
		return true
	}
	for _, k := range []string{"conversation_id", "conversationId", "session_id", "sessionId"} {
		if s, ok := m[k].(string); ok {
			if tr := strings.TrimSpace(s); tr != "" && tr != convID {
				return false
			}
		}
	}
	return true
}

func parseStepTimeMs(m map[string]any) (int64, bool) {
	for _, k := range []string{"created_at", "createdAt", "timestamp", "at"} {
		if s, ok := m[k].(string); ok {
			if tr := strings.TrimSpace(s); tr != "" {
				if t, err := time.Parse(time.RFC3339Nano, tr); err == nil {
					return t.UnixMilli(), true
				}
				if t, err := time.Parse(time.RFC3339, tr); err == nil {
					return t.UnixMilli(), true
				}
			}
		}
	}
	return 0, false
}

func probeStepTail(txPath pathutil.Abs, convID string) (map[string]agedProbeProof, bool) {
	f, err := os.Open(string(txPath))
	if err != nil {
		return nil, false
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return nil, false
	}
	const tailMax = 131072
	start := int64(0)
	if st.Size() > tailMax {
		start = st.Size() - tailMax
	}
	if _, err := f.Seek(start, 0); err != nil {
		return nil, false
	}
	chunk, err := io.ReadAll(io.LimitReader(f, tailMax))
	if err != nil {
		return nil, false
	}
	if start > 0 {
		if nl := bytes.IndexByte(chunk, '\n'); nl >= 0 {
			chunk = chunk[nl+1:]
		} else {
			return nil, false
		}
	}

	type pendingProbe struct {
		checkKey string
		name     string
		command  string
		launched int64
		turns    int
		lastTurn int64
		awaiting bool
		retired  bool
	}

	var probes []*pendingProbe
	byKey := make(map[string]*pendingProbe)
	lines := strings.Split(strings.ReplaceAll(string(chunk), "\r\n", "\n"), "\n")
	for _, line := range lines {
		tr := strings.TrimSpace(line)
		if tr == "" {
			continue
		}
		if tr[0] != '{' {
			return nil, false
		}
		var m map[string]any
		if json.Unmarshal([]byte(tr), &m) != nil || m == nil {
			return nil, false
		}
		if !stepBelongsToConv(m, convID) {
			continue
		}
		tUpper := strings.TrimPrefix(strings.ToUpper(strAny(m["type"])), "CORTEX_STEP_TYPE_")
		role := strings.ToLower(strAny(m["role"]))
		stepTime, hasTime := parseStepTimeMs(m)

		if !transcript.IsNonHumanSourceStep(m) && (tUpper == "USER_INPUT" || (tUpper == "" && role == "user")) {
			txt := extractUserMessageRawText(m, convID)
			unwrapped := strings.TrimSpace(transcript.UnwrapUserRequestText(txt))
			if unwrapped == "" || transcript.IsKeepalivePrompt(unwrapped) || transcript.IsSlashCompactText(unwrapped) || !hasTime {
				continue
			}
			for _, p := range probes {
				if p.retired {
					continue
				}
				if stepTime > p.lastTurn && stepTime > p.launched {
					p.awaiting = true
					p.lastTurn = stepTime
				}
			}
			continue
		}

		if tUpper == "PLANNER_RESPONSE" || (tUpper == "" && role == "assistant") {
			status := strings.ToUpper(strAny(m["status"]))
			if status == "" || (status != "ERROR" && status != "FAILED" && status != "CANCELED" && status != "CANCELLED") {
				for _, p := range probes {
					if p.awaiting && !p.retired {
						p.turns++
						p.awaiting = false
						if p.turns >= 2 {
							p.retired = true
						}
					}
				}
			}
			if calls, ok := m["tool_calls"].([]any); ok && hasTime {
				for _, c := range calls {
					cm, _ := c.(map[string]any)
					if cm == nil {
						continue
					}
					for _, item := range extractProbeCommands(cm) {
						id := store.ExtractCheckIdentity(checkid.ClassifyCheckKind(item.Name, item.Command), item.Name, item.Command)
						if id.CheckKey == "" {
							continue
						}
						p := &pendingProbe{
							checkKey: id.CheckKey,
							name:     item.Name,
							command:  item.Command,
							launched: stepTime,
							lastTurn: stepTime,
						}
						probes = append(probes, p)
						byKey[id.CheckKey] = p
					}
				}
			}
		}
	}

	out := make(map[string]agedProbeProof)
	for k, p := range byKey {
		if p.retired && p.turns >= 2 {
			out[k] = agedProbeProof{
				Name:     p.name,
				Command:  p.command,
				Launched: p.launched,
				Before:   p.lastTurn,
			}
		}
	}
	return out, true
}

func extractProbeCommands(cm map[string]any) []store.BatchCheckItem {
	name := strAny(cm["name"])
	if fn, ok := cm["function"].(map[string]any); ok && name == "" {
		name = strAny(fn["name"])
	}
	name = strings.TrimPrefix(name, "default_api:")
	args := mapAny(cm["args"])
	if args == nil {
		args = mapAny(cm["arguments"])
	}
	if args == nil {
		args = mapAny(cm["input"])
	}
	if name == "call_mcp_tool" {
		if inner := mapAny(args["Arguments"]); inner != nil {
			name = strAny(args["ToolName"])
			args = inner
		}
	}
	if name == "run_checks" || strings.HasSuffix(name, "_run_checks") {
		var arr []any
		switch v := args["commands"].(type) {
		case []any:
			arr = v
		case string:
			_ = json.Unmarshal([]byte(v), &arr)
		}
		var items []store.BatchCheckItem
		for _, it := range arr {
			im, _ := it.(map[string]any)
			if im == nil {
				continue
			}
			cn := strAny(im["name"])
			cc := strAny(im["command"])
			if cn != "" || cc != "" {
				items = append(items, store.BatchCheckItem{Name: cn, Command: cc})
			}
		}
		return items
	}
	if name == "run_command" || name == "bash" || name == "shell" {
		for _, k := range []string{"CommandLine", "commandLine", "command", "cmd"} {
			if cmd := strAny(args[k]); cmd != "" {
				return []store.BatchCheckItem{{Name: name, Command: cmd}}
			}
		}
	}
	return nil
}

func strAny(v any) string {
	s, _ := v.(string)
	return strings.TrimSpace(s)
}

func mapAny(v any) map[string]any {
	switch x := v.(type) {
	case map[string]any:
		return x
	case string:
		var m map[string]any
		if json.Unmarshal([]byte(x), &m) == nil {
			return m
		}
	}
	return nil
}

// VisibleCheckpoint filters aged ad-hoc probes from cp.LastTest in memory when all
// confirmed transcript copies agree on the exact probe launch and two subsequent human turns.
// It never mutates persisted SQLite records.
func VisibleCheckpoint(q store.Q, convID identity.ConvID, cp store.SessionCheckpoint, checkpointSessionID string, files []pathutil.Abs) store.SessionCheckpoint {
	slot := cp.LastTest
	if slot == nil || len(slot.UnresolvedFailures) == 0 {
		return cp
	}
	hasProbe := false
	for _, f := range slot.UnresolvedFailures {
		if store.IsAdhocProbe(f, false) {
			hasProbe = true
			break
		}
	}
	if !hasProbe || slot.TimedOut || slot.MissingDetails || slot.PreviousFailure != nil ||
		(slot.UnresolvedCount > 0 && slot.UnresolvedCount > len(slot.UnresolvedFailures)) ||
		checkpointSessionID != string(convID) {
		return cp
	}
	if q != (store.Q{}) {
		if root := store.ResolveRootSessionID(q, convID); root != "" && root != convID {
			return cp
		}
	}
	if len(files) == 0 {
		return cp
	}

	var evidence []map[string]agedProbeProof
	for _, f := range files {
		if f == "" {
			continue
		}
		ev, ok := probeStepTail(f, string(convID))
		if !ok || len(ev) == 0 {
			return cp
		}
		evidence = append(evidence, ev)
	}
	if len(evidence) == 0 {
		return cp
	}

	var remaining []store.UnresolvedFailure
	for _, f := range slot.UnresolvedFailures {
		if !store.IsAdhocProbe(f, false) {
			remaining = append(remaining, f)
			continue
		}
		atTime, err := time.Parse(time.RFC3339Nano, f.At)
		if err != nil {
			atTime, err = time.Parse(time.RFC3339, f.At)
		}
		if err != nil {
			remaining = append(remaining, f)
			continue
		}
		atMs := atTime.UnixMilli()
		first, ok := evidence[0][f.CheckKey]
		if !ok || first.Name != f.Name || first.Command != f.Command || !(first.Launched <= atMs && atMs < first.Before) {
			remaining = append(remaining, f)
			continue
		}
		agreed := true
		for _, ev := range evidence[1:] {
			proof, exists := ev[f.CheckKey]
			if !exists || proof.Name != first.Name || proof.Command != first.Command ||
				proof.Launched != first.Launched || proof.Before != first.Before {
				agreed = false
				break
			}
		}
		if !agreed {
			remaining = append(remaining, f)
		}
	}

	if len(remaining) == len(slot.UnresolvedFailures) {
		return cp
	}

	cpCopy := cp
	slotCopy := *slot
	if !slot.OK {
		anySameAt := false
		for _, r := range remaining {
			if r.At == slot.At {
				anySameAt = true
				break
			}
		}
		if !anySameAt {
			wantCount := 1
			if m := reBatchFailedSummary.FindStringSubmatch(slot.Summary); len(m) == 2 {
				if n, err := strconv.Atoi(m[1]); err == nil && n > 0 {
					wantCount = n
				}
			}
			sameAt := 0
			for _, f := range slot.UnresolvedFailures {
				if f.At == slot.At {
					sameAt++
				}
			}
			if sameAt < wantCount {
				return cp
			}
			if len(remaining) == 0 {
				cpCopy.LastTest = nil
				return cpCopy
			}
			firstRem := remaining[0]
			slotCopy = store.VerificationSlot{
				Command:  firstRem.Command,
				Name:     firstRem.Name,
				CheckKey: firstRem.CheckKey,
				OK:       false,
				Outcome:  "fail",
				ExitCode: firstRem.ExitCode,
				At:       firstRem.At,
			}
		}
	}
	slotCopy.UnresolvedFailures = remaining
	slotCopy.UnresolvedCount = len(remaining)
	cpCopy.LastTest = &slotCopy
	return cpCopy
}

// ExtractNativePlan reads txPath for the newest update_steps tool call owned by convID.
func ExtractNativePlan(txPath pathutil.Abs, convID string) (tasks []string, partial bool, found bool) {
	if txPath == "" {
		return nil, false, false
	}
	raw, err := os.ReadFile(string(txPath))
	if err != nil {
		return nil, false, false
	}
	lines := strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n")
	// Walk from newest to oldest so the latest plan snapshot wins.
	for i := len(lines) - 1; i >= 0; i-- {
		tr := strings.TrimSpace(lines[i])
		if tr == "" {
			continue
		}
		var m map[string]any
		if json.Unmarshal([]byte(tr), &m) != nil || m == nil {
			return nil, true, true
		}
		if !stepBelongsToConv(m, convID) {
			continue
		}
		if tasks, partial, isPlan := parseUpdateStepsFromStepMap(m); isPlan {
			return tasks, partial, true
		}
	}
	return nil, false, false
}

func parseUpdateStepsFromStepMap(m map[string]any) (tasks []string, partial bool, isPlan bool) {
	tUpper := strings.TrimPrefix(strings.ToUpper(strAny(m["type"])), "CORTEX_STEP_TYPE_")
	src := strings.ToUpper(strAny(m["source"]))
	if tUpper != "PLANNER_RESPONSE" || (src != "" && src != "MODEL") {
		return nil, false, false
	}
	calls, ok := m["tool_calls"].([]any)
	if !ok {
		return nil, false, false
	}
	for cIdx := len(calls) - 1; cIdx >= 0; cIdx-- {
		cm, _ := calls[cIdx].(map[string]any)
		if cm == nil {
			continue
		}
		cName := strings.TrimPrefix(strAny(cm["name"]), "default_api:")
		if cName != "update_steps" {
			continue
		}
		status := strings.ToUpper(strAny(m["status"]))
		if (status != "" && status != "DONE") || cm["error"] != nil {
			return nil, true, true
		}
		args := mapAny(cm["args"])
		if args == nil {
			args = mapAny(cm["arguments"])
		}
		if args == nil {
			return nil, true, true
		}
		var stepsArr []any
		switch sv := args["steps"].(type) {
		case []any:
			stepsArr = sv
		case string:
			if len(sv) > MaxRecoveryLineBytes || json.Unmarshal([]byte(sv), &stepsArr) != nil {
				return nil, true, true
			}
		default:
			return nil, true, true
		}
		const maxOpenTasks = 5
		var openTasks []string
		isPartial := false
		for _, rowRaw := range stepsArr {
			rm, _ := rowRaw.(map[string]any)
			if rm == nil {
				isPartial = true
				continue
			}
			st := strAny(rm["status"])
			if st == "done" || st == "completed" {
				continue
			}
			title := InstructionLine(strAny(rm["title"]), 140)
			if (st != "pending" && st != "in_progress") || title == "" {
				isPartial = true
				continue
			}
			marker := " "
			if st == "in_progress" {
				marker = "/"
			}
			if len(openTasks) < maxOpenTasks {
				openTasks = append(openTasks, "["+marker+"] "+title)
			} else {
				isPartial = true
			}
		}
		return openTasks, isPartial, true
	}
	return nil, false, false
}

type nativePlanSnapshot struct {
	tasks   []string
	partial bool
	found   bool
}

type recoveryStep struct {
	raw       string
	stepType  string
	tsMs      int64
	hasTs     bool
	stepIdx   int
	hasIdx    bool
	normKey   string
	userText  string
	hasUser   bool
	isCompact bool
	plan      *nativePlanSnapshot
}

func parseStepIndexAny(m map[string]any) (int, bool) {
	for _, k := range []string{"step_index", "stepIndex", "step_idx", "stepIdx"} {
		if v, ok := m[k].(float64); ok {
			return int(v), true
		}
	}
	return 0, false
}

func detectExplicitCompactionMap(m map[string]any) bool {
	for _, k := range []string{"compacted", "isCompaction", "is_compaction"} {
		if b, ok := m[k].(bool); ok && b {
			return true
		}
	}
	tUpper := strings.TrimPrefix(strings.ToUpper(strAny(m["type"])), "CORTEX_STEP_TYPE_")
	return tUpper == "CHECKPOINT" || tUpper == "COMPACTION" || tUpper == "COMPACT"
}

func joinUserInputFragments(parts []string) string {
	if len(parts) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(parts[0])
	for i := 1; i < len(parts); i++ {
		prev := parts[i-1]
		cur := parts[i]
		if prev != "" && cur != "" {
			lp := prev[len(prev)-1]
			rc := cur[0]
			if lp == ' ' || lp == '\t' || rc == ' ' || rc == '\t' {
				b.WriteString(cur)
				continue
			}
		}
		b.WriteByte('\n')
		b.WriteString(cur)
	}
	return b.String()
}

func extractUserInputText(v any, convID string) string {
	m, ok := v.(map[string]any)
	if !ok {
		return extractStepAnyText(v)
	}
	items, hasItems := m["items"].([]any)
	if !hasItems {
		return extractStepAnyText(v)
	}
	if !stepBelongsToConv(m, convID) || transcript.IsNonHumanSourceStep(m) {
		return ""
	}
	topText := ""
	if s, ok := m["text"].(string); ok && strings.TrimSpace(s) != "" {
		topText = s
	}
	var parts []string
	for _, item := range items {
		switch it := item.(type) {
		case string:
			if strings.TrimSpace(it) != "" {
				parts = append(parts, it)
			}
		case map[string]any:
			s, ok := it["text"].(string)
			if !ok || strings.TrimSpace(s) == "" {
				continue
			}
			if rawType, hasType := it["type"]; hasType && rawType != nil {
				ts, isStr := rawType.(string)
				if !isStr {
					continue
				}
				t := strings.ToLower(strings.TrimSpace(ts))
				if t != "" && t != "text" && t != "input_text" {
					continue
				}
			}
			if !stepBelongsToConv(it, convID) || transcript.IsNonHumanSourceStep(it) {
				continue
			}
			parts = append(parts, s)
		}
	}
	itemsJoined := joinUserInputFragments(parts)
	return mergeUserInputText(topText, itemsJoined)
}

func extractUserMessageRawText(m map[string]any, convID string) string {
	if s := extractUserInputText(m["user_input"], convID); strings.TrimSpace(s) != "" {
		return s
	}
	if s := extractUserInputText(m["userInput"], convID); strings.TrimSpace(s) != "" {
		return s
	}
	if s := extractStepAnyText(m["content"]); strings.TrimSpace(s) != "" {
		return s
	}
	if s := extractStepAnyText(m["text"]); strings.TrimSpace(s) != "" {
		return s
	}
	return ""
}

func readRecoveryStepsFromFile(txPath pathutil.Abs, convID string) (steps []recoveryStep, incomplete bool, scanTruncated bool) {
	if txPath == "" {
		return nil, false, false
	}
	f, err := os.Open(string(txPath))
	if err != nil {
		return nil, false, false
	}
	defer f.Close()

	reader := bufio.NewReaderSize(f, 64*1024)
	for {
		lineBytes, readErr := reader.ReadBytes('\n')
		if len(lineBytes) > 0 {
			trimmed := bytes.TrimSpace(lineBytes)
			if len(trimmed) > 0 {
				if trimmed[0] != '{' {
					incomplete = true
					scanTruncated = true
				} else {
					var m map[string]any
					if json.Unmarshal(trimmed, &m) != nil || m == nil {
						incomplete = true
						scanTruncated = true
					} else if stepBelongsToConv(m, convID) {
						tUpper := strings.TrimPrefix(strings.ToUpper(strAny(m["type"])), "CORTEX_STEP_TYPE_")
						role := strings.ToLower(strAny(m["role"]))
						tsMs, hasTs := parseStepTimeMs(m)
						stepIdx, hasIdx := parseStepIndexAny(m)
						isCompact := detectExplicitCompactionMap(m)

						var hasUser bool
						var userText, normKey string
						if !transcript.IsNonHumanSourceStep(m) &&
							(tUpper == "USER_INPUT" || tUpper == "USER" || tUpper == "USER_MESSAGE" || (tUpper == "" && role == "user")) {
							rawTxt := extractUserMessageRawText(m, convID)
							unwrapped := strings.TrimSpace(transcript.UnwrapUserRequestText(rawTxt))
							if transcript.IsSlashCompactText(unwrapped) {
								isCompact = true
							} else if unwrapped != "" && !transcript.IsKeepalivePrompt(unwrapped) {
								hasUser = true
								userText = unwrapped
								normKey = normalizeConstraintDedupKey(unwrapped)
							}
						}

						var plan *nativePlanSnapshot
						if tasks, partial, isPlan := parseUpdateStepsFromStepMap(m); isPlan {
							plan = &nativePlanSnapshot{tasks: tasks, partial: partial, found: true}
						}

						rawStr := ""
						if hasUser || isCompact || plan != nil || len(trimmed) <= 64*1024 {
							rawStr = string(trimmed)
						}
						steps = append(steps, recoveryStep{
							raw:       rawStr,
							stepType:  tUpper,
							tsMs:      tsMs,
							hasTs:     hasTs,
							stepIdx:   stepIdx,
							hasIdx:    hasIdx,
							normKey:   normKey,
							userText:  userText,
							hasUser:   hasUser,
							isCompact: isCompact,
							plan:      plan,
						})
					}
				}
			}
		}
		if readErr != nil {
			if readErr != io.EOF {
				incomplete = true
				scanTruncated = true
			}
			break
		}
	}
	return steps, incomplete, scanTruncated
}

func planSnapshotsEqual(a, b *recoveryStep) bool {
	if a == nil || b == nil || a.plan == nil || b.plan == nil {
		return false
	}
	if a.plan.partial != b.plan.partial || len(a.plan.tasks) != len(b.plan.tasks) {
		return false
	}
	for i := range a.plan.tasks {
		if a.plan.tasks[i] != b.plan.tasks[i] {
			return false
		}
	}
	if a.hasTs != b.hasTs || (a.hasTs && a.tsMs != b.tsMs) {
		return false
	}
	if a.hasIdx != b.hasIdx || (a.hasIdx && a.stepIdx != b.stepIdx) {
		return false
	}
	return true
}

type reconciledRecoveryData struct {
	texts         []string
	incomplete    bool
	scanTruncated bool
	disputed      bool
	plan          nativePlanSnapshot
}

// reconcileMirroredTranscripts merges primary (transcript.jsonl) and optional archive
// (transcript_full.jsonl) chronologically by timestamp / aligned step_index, matching
// Node be62a66's reconcileRecoverySteps semantics for both user instructions and update_steps.
func reconcileMirroredTranscripts(primary, full pathutil.Abs, convID string) reconciledRecoveryData {
	live, incLive, truncLive := readRecoveryStepsFromFile(primary, convID)
	var archive []recoveryStep
	var incArchive, truncArchive bool
	if full != "" && full != primary {
		archive, incArchive, truncArchive = readRecoveryStepsFromFile(full, convID)
	}

	out := reconciledRecoveryData{
		incomplete:    incLive || incArchive,
		scanTruncated: truncLive || truncArchive,
	}

	if full == "" || full == primary {
		for _, st := range live {
			if st.hasUser {
				out.texts = append(out.texts, st.userText)
			}
		}
		for i := len(live) - 1; i >= 0; i-- {
			if live[i].plan != nil {
				out.plan = *live[i].plan
				break
			}
		}
		return out
	}

	sharedTail := false
	aligned := false
	compare := func(left, right recoveryStep) (cmp int, ok bool) {
		if left.hasTs && right.hasTs && left.tsMs != right.tsMs {
			if left.tsMs < right.tsMs {
				return -1, true
			}
			return 1, true
		}
		if aligned && left.hasIdx && right.hasIdx && left.stepIdx != right.stepIdx {
			if left.stepIdx < right.stepIdx {
				return -1, true
			}
			return 1, true
		}
		return 0, false
	}

	var liveLatestPlan, archiveLatestPlan *recoveryStep
	var resolvedPlan *nativePlanSnapshot

	resolvePlans := func(final bool) *nativePlanSnapshot {
		if liveLatestPlan == nil || archiveLatestPlan == nil {
			return nil
		}
		if cmp, ok := compare(*liveLatestPlan, *archiveLatestPlan); ok {
			if cmp < 0 {
				return archiveLatestPlan.plan
			}
			return liveLatestPlan.plan
		}
		if planSnapshotsEqual(liveLatestPlan, archiveLatestPlan) {
			return liveLatestPlan.plan
		}
		if final {
			return &nativePlanSnapshot{partial: true, found: true}
		}
		return nil
	}

	trackPlan := func(st recoveryStep, isLive bool) {
		if resolvedPlan != nil || st.plan == nil {
			return
		}
		if isLive {
			if liveLatestPlan == nil {
				cp := st
				liveLatestPlan = &cp
			} else if archiveLatestPlan != nil && (st.hasIdx || st.hasTs) && planSnapshotsEqual(&st, archiveLatestPlan) {
				resolvedPlan = liveLatestPlan.plan
				return
			}
		} else {
			if archiveLatestPlan == nil {
				cp := st
				archiveLatestPlan = &cp
			} else if liveLatestPlan != nil && (st.hasIdx || st.hasTs) && planSnapshotsEqual(&st, liveLatestPlan) {
				resolvedPlan = archiveLatestPlan.plan
				return
			}
		}
		if p := resolvePlans(false); p != nil {
			resolvedPlan = p
		}
	}

	var revTexts []string
	emitStep := func(st recoveryStep) {
		if st.hasUser {
			revTexts = append(revTexts, st.userText)
		}
	}

	i := len(live) - 1
	j := len(archive) - 1
	if i >= 0 {
		trackPlan(live[i], true)
	}
	if j >= 0 {
		trackPlan(archive[j], false)
	}

	stepLive := func() {
		i--
		if i >= 0 {
			trackPlan(live[i], true)
		}
	}
	stepArchive := func() {
		j--
		if j >= 0 {
			trackPlan(archive[j], false)
		}
	}

	for i >= 0 && j >= 0 {
		a := live[i]
		b := archive[j]
		identical := a.raw == b.raw
		sameTurn := a.hasUser && b.hasUser && a.normKey == b.normKey
		sameBoundary := !a.hasUser && !b.hasUser && a.stepType != "" && a.stepType == b.stepType &&
			(a.stepType == "CHECKPOINT" || (a.stepType == "USER_INPUT" && a.isCompact && b.isCompact))
		if identical || sameTurn || sameBoundary {
			sameTime := !a.hasTs || !b.hasTs || a.tsMs == b.tsMs
			if identical || sameTime {
				if (sameTurn || sameBoundary) && a.hasIdx && b.hasIdx {
					aligned = a.stepIdx == b.stepIdx
				}
				sharedTail = true
				chosen := a
				if len(b.raw) > len(a.raw) {
					chosen = b
				}
				emitStep(chosen)
				stepLive()
				stepArchive()
				continue
			}
		}
		if !a.hasUser || !b.hasUser {
			if !a.hasUser {
				emitStep(a)
				stepLive()
			}
			if !b.hasUser {
				emitStep(b)
				stepArchive()
			}
			continue
		}
		cmp, ok := compare(a, b)
		if !ok && (sharedTail || (a.hasTs && b.hasTs) || (a.hasIdx && b.hasIdx)) {
			out.disputed = true
			out.incomplete = true
		}
		if ok && cmp < 0 {
			emitStep(b)
			stepArchive()
		} else {
			emitStep(a)
			stepLive()
		}
	}
	for i >= 0 {
		emitStep(live[i])
		stepLive()
	}
	for j >= 0 {
		emitStep(archive[j])
		stepArchive()
	}

	if resolvedPlan == nil {
		if liveLatestPlan != nil && archiveLatestPlan != nil {
			resolvedPlan = resolvePlans(true)
		} else if liveLatestPlan != nil {
			resolvedPlan = liveLatestPlan.plan
		} else if archiveLatestPlan != nil {
			resolvedPlan = archiveLatestPlan.plan
		}
	}
	if resolvedPlan != nil {
		out.plan = *resolvedPlan
	}

	slices.Reverse(revTexts)
	out.texts = revTexts
	return out
}

// RecoverSessionOptions configures cold-path session recovery across PostCompact and ctx_resume.
type RecoverSessionOptions struct {
	ConvID              identity.ConvID
	Store               store.Q
	Checkpoint          store.SessionCheckpoint
	CheckpointSessionID string
	TranscriptPath      pathutil.Abs
	BrainRoots          []pathutil.Abs
	IncludeDefaultRoots bool
	ConstraintDetail    bool
	LookupEnv           func(string) (string, bool)
}

// RecoverSessionResult holds recovered user decisions, open tasks, and filtered checkpoint view.
type RecoverSessionResult struct {
	UserConstraints           []string
	FullUserConstraints       []string
	UserConstraintsOmitted    bool
	UserConstraintsIncomplete bool
	HasUserDecision           bool
	OpenTasks                 []string
	OpenTasksOmitted          bool
	OpenTasksResolved         bool
	Checkpoint                store.SessionCheckpoint
	AuthorityUnverified       bool
	Disputed                  bool
}

// RecoverSession performs cold-path session recovery for a confirmed conversation.
func RecoverSession(opts RecoverSessionOptions) RecoverSessionResult {
	res := RecoverSessionResult{Checkpoint: opts.Checkpoint}
	safeID := identity.SanitizeConvID(string(opts.ConvID))
	if safeID == "" || safeID.IsDefaultOrEmpty() ||
		strings.EqualFold(string(safeID), "all") ||
		strings.EqualFold(string(safeID), "app") ||
		strings.EqualFold(string(safeID), "lifetime") {
		return res
	}

	dir, hasDir := ResolveConversationBrainDirWithEnv(safeID, opts.BrainRoots, opts.IncludeDefaultRoots, opts.LookupEnv)
	var primary, full pathutil.Abs
	var verifiedFiles []pathutil.Abs
	if hasDir {
		primary, full = FindConversationTranscripts(dir)
		if VerifyTranscriptAlias(dir, primary, full, opts.TranscriptPath) {
			if primary != "" {
				verifiedFiles = append(verifiedFiles, primary)
			}
			if full != "" {
				verifiedFiles = append(verifiedFiles, full)
			}
		}
	}

	var reconciled reconciledRecoveryData
	if len(verifiedFiles) > 0 {
		reconciled = reconcileMirroredTranscripts(primary, full, string(safeID))
	} else if !hasDir && opts.TranscriptPath != "" {
		reconciled = reconcileMirroredTranscripts(opts.TranscriptPath, "", string(safeID))
	}

	cRes := extractUserConstraints(reconciled.texts, opts.ConstraintDetail, reconciled.disputed || reconciled.scanTruncated)
	if !opts.ConstraintDetail {
		cFull := extractUserConstraints(reconciled.texts, true, reconciled.disputed || reconciled.scanTruncated)
		res.FullUserConstraints = cFull.Rules
	} else {
		res.FullUserConstraints = cRes.Rules
	}
	preview, previewOmitted := BuildInstructionPreview(cRes.Rules, nil)
	if len(cRes.Rules) > 0 {
		if len(preview) > 0 {
			res.UserConstraints = preview
		} else {
			res.UserConstraints = cRes.Rules
		}
	}
	res.UserConstraintsIncomplete = reconciled.incomplete || cRes.Incomplete
	res.UserConstraintsOmitted = res.UserConstraintsIncomplete || previewOmitted || len(res.FullUserConstraints) > len(res.UserConstraints)
	res.HasUserDecision = cRes.HasUserDecision
	res.AuthorityUnverified = reconciled.disputed || cRes.AuthorityUnverified
	res.Disputed = reconciled.disputed

	if hasDir {
		taskFile := filepath.Join(string(dir.RealConvDir), "task.md")
		if _, err := os.Stat(taskFile); err == nil {
			tm := ReadTaskMdPartial(taskFile, 5)
			res.OpenTasks = tm.Tasks
			res.OpenTasksOmitted = tm.OpenTasksOmitted
			res.OpenTasksResolved = true
		} else if reconciled.plan.found {
			res.OpenTasks = reconciled.plan.tasks
			res.OpenTasksOmitted = reconciled.plan.partial
			res.OpenTasksResolved = true
		}
	} else if opts.TranscriptPath != "" && reconciled.plan.found {
		res.OpenTasks = reconciled.plan.tasks
		res.OpenTasksOmitted = reconciled.plan.partial
		res.OpenTasksResolved = true
	}

	if len(verifiedFiles) > 0 {
		res.Checkpoint = VisibleCheckpoint(opts.Store, safeID, opts.Checkpoint, opts.CheckpointSessionID, verifiedFiles)
		res.Checkpoint = RestoreLegacyCheckpoint(safeID, res.Checkpoint, LegacyCheckEvidenceOptions{
			ForRetry:            false,
			CheckpointSessionID: opts.CheckpointSessionID,
			TranscriptPath:      opts.TranscriptPath,
			BrainRoots:          opts.BrainRoots,
			IncludeDefaultRoots: opts.IncludeDefaultRoots,
			LookupEnv:           opts.LookupEnv,
		})
	}
	stripPrivateCheckpointMarkers(&res.Checkpoint)
	return res
}

func stripPrivateCheckpointMarkers(cp *store.SessionCheckpoint) {
	if cp == nil {
		return
	}
	for _, slot := range []*store.VerificationSlot{cp.LastTest, cp.LastBuild} {
		if slot == nil {
			continue
		}
		if slot.PreviousFailure != nil {
			slot.PreviousFailure.FileScope = ""
			slot.PreviousFailure.ScopedBatch = false
		}
		for i := range slot.UnresolvedFailures {
			slot.UnresolvedFailures[i].FileScope = ""
			slot.UnresolvedFailures[i].ScopedBatch = false
		}
	}
}

const maxLegacyTranscriptTailBytes = 2 * 1024 * 1024

var (
	reLegacyApplyVerifyBanner = lazyre.New(`(?i)Verify\s+\[(PASS|FAIL|TIMEOUT)[^\]]*\]\s*[^\n]*:`)
	reLegacyChecksHeader      = lazyre.New(`^Checks:\s*(\d+)/(\d+)\s+passed(?:,\s*(\d+)\s+failed)?`)
	reLegacyWordToken         = lazyre.New(`[\p{L}\p{N}_-]+`)
	reLegacyHiddenFlag        = lazyre.New(`(?i)(?:^|\s)--?[a-z]`)
)

// LegacyCheckEvidenceOptions configures historical transcript lookup for legacy check rows.
type LegacyCheckEvidenceOptions struct {
	ForRetry            bool
	RetryCallID         string
	CheckpointSessionID string
	TranscriptPath      pathutil.Abs
	BrainRoots          []pathutil.Abs
	IncludeDefaultRoots bool
	LookupEnv           func(string) (string, bool)
}

type legacyFailureRec struct {
	kind                string
	name                string
	command             string
	checkKey            string
	exitCode            *int
	errorExcerpt        string
	atMs                int64
	hasAt               bool
	missingDetails      bool
	batchTotalCount     int
	missingFailureCount int
	seq                 int
}

type legacyReceiptInfo struct {
	commands   []checkid.BatchCommandRef
	atMs       int64
	hasAt      bool
	nextTurnAt int64
	hasNext    bool
}

type legacyCandidateEntry struct {
	key             string
	scope           string
	batchIdentities []checkid.Identity
	hiddenOption    bool
}

type legacyProofResult struct {
	resultAt    int64
	hasResultAt bool
	exitCode    *int
	excerpt     string
}

type legacyProof struct {
	legacyCandidateEntry
	start   float64
	end     float64
	results []legacyProofResult
}

func jsonCompactNoEscapeLocal(v any) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return ""
	}
	return strings.TrimSuffix(buf.String(), "\n")
}

func isConfirmedConvID(id identity.ConvID) bool {
	s := strings.TrimSpace(string(id))
	if s == "" {
		return false
	}
	low := strings.ToLower(s)
	return low != "default" && low != "all" && low != "app" && low != "lifetime" &&
		!strings.HasPrefix(low, "workspace:")
}

func legacyEvidenceFiles(id identity.ConvID, opts LegacyCheckEvidenceOptions) []pathutil.Abs {
	lookup := opts.LookupEnv
	if lookup == nil {
		lookup = os.LookupEnv
	}
	roots := opts.BrainRoots
	includeDefault := opts.IncludeDefaultRoots
	if opts.ForRetry && len(roots) == 0 {
		if envRoots, _ := lookup("AGY_DART_TEST_BRAIN_ROOTS"); strings.TrimSpace(envRoots) != "" {
			for _, part := range strings.Split(strings.TrimSpace(envRoots), string(os.PathListSeparator)) {
				if tr := strings.TrimSpace(part); tr != "" {
					roots = append(roots, pathutil.Abs(tr))
				}
			}
		}
		if !includeDefault {
			disVal, _ := lookup("AGY_DART_TEST_DISABLE_DEFAULT_BRAIN_ROOTS")
			includeDefault = disVal != "1"
		}
	}
	dir, ok := ResolveConversationBrainDirWithEnv(id, roots, includeDefault, lookup)
	if !ok {
		return nil
	}
	primary, full := FindConversationTranscripts(dir)
	if primary == "" {
		return nil
	}
	if opts.TranscriptPath != "" && !VerifyTranscriptAlias(dir, primary, full, opts.TranscriptPath) {
		return nil
	}
	files := []pathutil.Abs{primary}
	if full != "" && full != primary {
		files = append(files, full)
	}
	return files
}

func readLegacyTranscriptSteps(file pathutil.Abs) ([]map[string]any, bool) {
	f, err := os.Open(string(file))
	if err != nil {
		return nil, false
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return nil, false
	}
	start := int64(0)
	if st.Size() > maxLegacyTranscriptTailBytes {
		start = st.Size() - maxLegacyTranscriptTailBytes
	}
	if _, err := f.Seek(start, io.SeekStart); err != nil {
		return nil, false
	}
	raw, err := io.ReadAll(f)
	if err != nil {
		return nil, false
	}
	if start > 0 {
		nl := bytes.IndexByte(raw, '\n')
		if nl < 0 {
			return nil, false
		}
		raw = raw[nl+1:]
	}
	lines := strings.Split(strings.ReplaceAll(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\r", "\n"), "\n")
	steps := make([]map[string]any, 0, len(lines))
	for _, line := range lines {
		tr := strings.TrimSpace(line)
		if tr == "" {
			continue
		}
		if tr[0] != '{' {
			return nil, false
		}
		var m map[string]any
		if json.Unmarshal([]byte(tr), &m) != nil || m == nil {
			return nil, false
		}
		steps = append(steps, m)
	}
	return steps, true
}

func stepCallID(m map[string]any) string {
	for _, k := range []string{"tool_call_id", "call_id", "toolCallId"} {
		switch v := m[k].(type) {
		case string:
			if tr := strings.TrimSpace(v); tr != "" {
				return tr
			}
		case float64:
			return strconv.FormatFloat(v, 'f', -1, 64)
		}
	}
	return ""
}

func toolCallID(cm map[string]any) string {
	for _, k := range []string{"id", "tool_call_id", "call_id", "toolCallId"} {
		switch v := cm[k].(type) {
		case string:
			if tr := strings.TrimSpace(v); tr != "" {
				return tr
			}
		case float64:
			return strconv.FormatFloat(v, 'f', -1, 64)
		}
	}
	return ""
}

func unwrapLegacyToolCall(cm map[string]any) (bare string, args map[string]any) {
	name := strAny(cm["name"])
	if name == "" {
		if fn, ok := cm["function"].(map[string]any); ok {
			name = strAny(fn["name"])
		}
	}
	bare = stripLegacyToolNS(name)
	args = mapAny(cm["args"])
	if args == nil {
		args = mapAny(cm["arguments"])
	}
	if args == nil {
		args = mapAny(cm["input"])
	}
	if bare == "call_mcp_tool" && args != nil {
		tn := strAny(args["ToolName"])
		if tn == "" {
			tn = strAny(args["toolName"])
		}
		if tn != "" {
			bare = stripLegacyToolNS(tn)
		}
		if inner := mapAny(args["Arguments"]); inner != nil {
			args = inner
		} else if inner := mapAny(args["arguments"]); inner != nil {
			args = inner
		}
	}
	return bare, args
}

func stripLegacyToolNS(name string) string {
	n := strings.TrimSpace(name)
	for _, p := range []string{"default_api:", "default_api.", "mcp_agy-dart_fast_", "mcp_agy-dart_context_"} {
		n = strings.TrimPrefix(n, p)
	}
	return n
}
