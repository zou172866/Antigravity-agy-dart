package handoff

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"agy-dart/internal/identity"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/store"
	"agy-dart/internal/transcript"
)

var preferredTranscriptCandidates = [][]string{
	{".system_generated", "logs", "transcript.jsonl"},
	{".system_generated", "transcript.jsonl"},
	{"transcript.jsonl"},
	{".system_generated", "logs", "transcript_full.jsonl"},
	{".system_generated", "transcript_full.jsonl"},
	{"transcript_full.jsonl"},
}

var reKeepaliveBody = regexp.MustCompile(`(?i)\[agy-dart TTL(?:保活| Keepalive)(?:\s|\])|^Keepalive ping\s*\(ignore;\s*reply with a single dot\)\.?$`)
var reBatchFailedSummary = regexp.MustCompile(`,\s*(\d+)\s+failed\b`)

type BrainDirInfo struct {
	Root        pathutil.Abs
	RealRoot    pathutil.Abs
	ConvDir     pathutil.Abs
	RealConvDir pathutil.Abs
}

func ResolveConversationBrainDir(convID identity.ConvID, extraRoots []pathutil.Abs, includeDefaultRoots bool) (BrainDirInfo, bool) {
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
	if includeDefaultRoots && os.Getenv("AGY_DART_TEST_DISABLE_DEFAULT_BRAIN_ROOTS") != "1" {
		if envDir := strings.TrimSpace(os.Getenv("ANTIGRAVITY_GEMINI_DIR")); envDir != "" {
			for _, sub := range []string{"antigravity", "antigravity-ide", "antigravity-cli"} {
				rawRoots = append(rawRoots, filepath.Join(envDir, sub, "brain"))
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
					if stA, e1 := os.Stat(string(candAbs)); e1 == nil {
						if stB, e2 := os.Stat(string(viaRoot)); e2 == nil && os.SameFile(stA, stB) {
							return strings.EqualFold(filepath.ToSlash(filepath.Clean(rel)), filepath.ToSlash(filepath.Clean(rel)))
						}
					}
				}
			}
		}
		return false
	}
	return matchesFile(primary) || matchesFile(full)
}

func stepBelongsToConv(m map[string]any, convID string) bool {
	if isSubagentStepMap(m) {
		return false
	}
	if convID == "" {
		return true
	}
	checkMap := func(obj map[string]any) bool {
		if obj == nil {
			return true
		}
		for _, k := range []string{"conversation_id", "conversationId", "session_id", "sessionId"} {
			if s, ok := obj[k].(string); ok {
				if tr := strings.TrimSpace(s); tr != "" && tr != convID {
					return false
				}
			}
		}
		return true
	}
	if !checkMap(m) {
		return false
	}
	if meta, ok := m["metadata"].(map[string]any); ok {
		if !checkMap(meta) {
			return false
		}
	}
	return true
}

func parseStepTimeMs(m map[string]any) (int64, bool) {
	checkMap := func(obj map[string]any) (int64, bool) {
		if obj == nil {
			return 0, false
		}
		for _, k := range []string{"created_at", "createdAt", "timestamp", "at"} {
			if s, ok := obj[k].(string); ok {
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
	if ms, ok := checkMap(m); ok {
		return ms, true
	}
	if meta, ok := m["metadata"].(map[string]any); ok {
		if ms, ok := checkMap(meta); ok {
			return ms, true
		}
	}
	return 0, false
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

func ExtractNativePlan(txPath pathutil.Abs, convID string) (tasks []string, partial bool, found bool) {
	if txPath == "" {
		return nil, false, false
	}
	raw, err := os.ReadFile(string(txPath))
	if err != nil {
		return nil, false, false
	}
	lines := strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n")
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

const maxRecoveryStreamLineBytes = 32 * 1024 * 1024

func readRecoveryLine(r *bufio.Reader, maxBytes int) (line string, tooLong bool, eof bool, err error) {
	var buf []byte
	for {
		frag, rErr := r.ReadSlice('\n')
		if rErr == nil {
			if !tooLong {
				if len(buf)+len(frag) > maxBytes {
					tooLong = true
					buf = nil
				} else {
					buf = append(buf, frag...)
				}
			}
			break
		}
		if rErr == bufio.ErrBufferFull {
			if !tooLong {
				if len(buf)+len(frag) > maxBytes {
					tooLong = true
					buf = nil
				} else {
					buf = append(buf, frag...)
				}
			}
			continue
		}
		if rErr == io.EOF {
			eof = true
			if !tooLong && len(frag) > 0 {
				if len(buf)+len(frag) > maxBytes {
					tooLong = true
					buf = nil
				} else {
					buf = append(buf, frag...)
				}
			}
			break
		}
		return "", false, false, rErr
	}
	if tooLong {
		return "", true, eof, nil
	}
	return string(bytes.TrimSpace(buf)), false, eof, nil
}

func isNonHumanSourceMap(m map[string]any) bool {
	if m == nil {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(strAny(m["role"]))) {
	case "assistant", "model", "system", "tool":
		return true
	}
	return transcript.IsNonHumanSourceStep(m)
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

func extractUserInputText(input any, convID string) string {
	m, ok := input.(map[string]any)
	if !ok {
		return extractStepAnyText(input)
	}
	items, hasItems := m["items"].([]any)
	if !hasItems {
		return extractStepAnyText(m)
	}
	if !stepBelongsToConv(m, convID) || isNonHumanSourceMap(m) {
		return ""
	}
	topText := ""
	if t, ok := m["text"].(string); ok && strings.TrimSpace(t) != "" {
		topText = t
	}
	var parts []string
	for _, item := range items {
		switch it := item.(type) {
		case string:
			if strings.TrimSpace(it) != "" {
				parts = append(parts, it)
			}
		case map[string]any:
			t, ok := it["text"].(string)
			if !ok || strings.TrimSpace(t) == "" {
				continue
			}
			itemType := strings.TrimSpace(strAny(it["type"]))
			if itemType != "" && !strings.EqualFold(itemType, "text") && !strings.EqualFold(itemType, "input_text") {
				continue
			}
			if !stepBelongsToConv(it, convID) || isNonHumanSourceMap(it) {
				continue
			}
			parts = append(parts, t)
		}
	}
	itemsJoined := joinUserInputFragments(parts)
	return transcript.MergeUserInputText(topText, itemsJoined)
}

func readRecoveryStepsFromFile(txPath pathutil.Abs, convID string) (steps []recoveryStep, incomplete bool, corrupt bool) {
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
		tr, tooLong, eof, rErr := readRecoveryLine(reader, maxRecoveryStreamLineBytes)
		if rErr != nil {
			incomplete = true
			corrupt = true
			break
		}
		if tooLong {
			incomplete = true
			corrupt = true
			if eof {
				break
			}
			continue
		}
		if tr == "" {
			if eof {
				break
			}
			continue
		}
		if tr[0] != '{' {
			incomplete = true
			corrupt = true
			if eof {
				break
			}
			continue
		}
		var m map[string]any
		if json.Unmarshal([]byte(tr), &m) != nil || m == nil {
			incomplete = true
			corrupt = true
			if eof {
				break
			}
			continue
		}
		if !stepBelongsToConv(m, convID) {
			if eof {
				break
			}
			continue
		}
		tUpper := strings.TrimPrefix(strings.ToUpper(strings.TrimSpace(strAny(m["type"]))), "CORTEX_STEP_TYPE_")
		role := strings.ToLower(strings.TrimSpace(strAny(m["role"])))
		tsMs, hasTs := parseStepTimeMs(m)
		stepIdx, hasIdx := parseStepIndexAny(m)
		isCompact := detectExplicitCompactionMap(m)

		var hasUser bool
		var userText, normKey string
		if !isNonHumanSourceMap(m) &&
			(tUpper == "USER_INPUT" || tUpper == "USER" || tUpper == "USER_MESSAGE" || (tUpper == "" && role == "user")) {
			rawTxt := ""
			for _, cand := range []string{
				extractUserInputText(m["user_input"], convID),
				extractUserInputText(m["userInput"], convID),
				extractStepAnyText(m["content"]),
				extractStepAnyText(m["text"]),
			} {
				if strings.TrimSpace(cand) != "" {
					rawTxt = cand
					break
				}
			}
			unwrapped := strings.TrimSpace(transcript.UnwrapUserRequestText(rawTxt))
			if transcript.IsSlashCompactText(unwrapped) {
				isCompact = true
			} else if unwrapped != "" && !reKeepaliveBody.MatchString(unwrapped) {
				hasUser = true
				userText = unwrapped
				normKey = normalizeConstraintDedupKey(unwrapped)
			}
		}

		var plan *nativePlanSnapshot
		if tasks, partial, isPlan := parseUpdateStepsFromStepMap(m); isPlan {
			plan = &nativePlanSnapshot{tasks: tasks, partial: partial, found: true}
		}

		steps = append(steps, recoveryStep{
			raw:       tr,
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
		if eof {
			break
		}
	}
	return steps, incomplete, corrupt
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
	texts      []string
	incomplete bool
	corrupt    bool
	disputed   bool
	plan       nativePlanSnapshot
}

func reconcileMirroredTranscripts(primary, full pathutil.Abs, convID string) reconciledRecoveryData {
	live, incLive, corruptLive := readRecoveryStepsFromFile(primary, convID)
	var archive []recoveryStep
	var incArchive, corruptArchive bool
	if full != "" && full != primary {
		archive, incArchive, corruptArchive = readRecoveryStepsFromFile(full, convID)
	}

	out := reconciledRecoveryData{
		incomplete: incLive || incArchive,
		corrupt:    corruptLive || corruptArchive,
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
		if liveLatestPlan != nil && archiveLatestPlan != nil {
			if cmp, ok := compare(*liveLatestPlan, *archiveLatestPlan); ok {
				if cmp < 0 {
					resolvedPlan = archiveLatestPlan.plan
				} else {
					resolvedPlan = liveLatestPlan.plan
				}
			} else if liveLatestPlan.hasIdx && archiveLatestPlan.hasIdx && !sharedTail && liveLatestPlan.stepIdx != archiveLatestPlan.stepIdx {
				if liveLatestPlan.stepIdx < archiveLatestPlan.stepIdx {
					resolvedPlan = archiveLatestPlan.plan
				} else {
					resolvedPlan = liveLatestPlan.plan
				}
			} else if planSnapshotsEqual(liveLatestPlan, archiveLatestPlan) {
				resolvedPlan = liveLatestPlan.plan
			}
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
			if cmp, ok := compare(*liveLatestPlan, *archiveLatestPlan); ok {
				if cmp < 0 {
					resolvedPlan = archiveLatestPlan.plan
				} else {
					resolvedPlan = liveLatestPlan.plan
				}
			} else if liveLatestPlan.hasIdx && archiveLatestPlan.hasIdx && !out.disputed && liveLatestPlan.stepIdx != archiveLatestPlan.stepIdx {
				if liveLatestPlan.stepIdx < archiveLatestPlan.stepIdx {
					resolvedPlan = archiveLatestPlan.plan
				} else {
					resolvedPlan = liveLatestPlan.plan
				}
			} else {
				resolvedPlan = &nativePlanSnapshot{partial: true, found: true}
			}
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

type RecoverSessionOptions struct {
	ConvID              identity.ConvID
	Store               store.Q
	Checkpoint          store.SessionCheckpoint
	CheckpointSessionID string
	TranscriptPath      pathutil.Abs
	BrainRoots          []pathutil.Abs
	IncludeDefaultRoots bool
	ConstraintDetail    bool
}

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
}

func RecoverSession(opts RecoverSessionOptions) RecoverSessionResult {
	res := RecoverSessionResult{Checkpoint: opts.Checkpoint}
	safeID := identity.SanitizeConvID(string(opts.ConvID))
	if safeID == "" || safeID.IsDefaultOrEmpty() ||
		strings.EqualFold(string(safeID), "all") ||
		strings.EqualFold(string(safeID), "app") ||
		strings.EqualFold(string(safeID), "lifetime") {
		return res
	}

	dir, hasDir := ResolveConversationBrainDir(safeID, opts.BrainRoots, opts.IncludeDefaultRoots)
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
	} else if opts.TranscriptPath != "" {
		reconciled = reconcileMirroredTranscripts(opts.TranscriptPath, "", string(safeID))
	}

	cRes := extractUserConstraints(reconciled.texts, opts.ConstraintDetail, reconciled.disputed || reconciled.corrupt)
	if !opts.ConstraintDetail {
		cFull := extractUserConstraints(reconciled.texts, true, reconciled.disputed || reconciled.corrupt)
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
	res.AuthorityUnverified = reconciled.disputed || reconciled.corrupt || cRes.AuthorityUnverified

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

	return res
}
