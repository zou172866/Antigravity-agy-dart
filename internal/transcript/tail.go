package transcript

import (
	"agy-dart/internal/lazyre"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"agy-dart/internal/identity"
	"agy-dart/internal/pathutil"
)

const (
	defaultTailBytes = 131072
	hardCapTailBytes = 2 * 1024 * 1024
)

var preferredTranscriptRelPaths = [][]string{
	{".system_generated", "logs", "transcript.jsonl"},
	{".system_generated", "transcript.jsonl"},
	{"transcript.jsonl"},
	{".system_generated", "logs", "transcript_full.jsonl"},
	{".system_generated", "transcript_full.jsonl"},
	{"transcript_full.jsonl"},
}

type Tail struct {
	Steps            []json.RawMessage
	Terminal         bool
	PendingToolCalls []string
	LastGrowth       time.Time
	Usage            StepUsage
	Model            string
	Truncated        bool
}

func LocateTranscript(convID identity.ConvID, extraRoots ...pathutil.Abs) (pathutil.Abs, error) {
	safeID := identity.SanitizeConvID(string(convID))
	if safeID == "" {
		return "", errors.New("transcript: invalid conversation id")
	}

	roots := buildBrainRoots(extraRoots)
	for _, root := range roots {
		realRoot, err := pathutil.Real(root)
		if err != nil {
			continue
		}
		convDir, err := pathutil.Resolve(string(realRoot), string(safeID))
		if err != nil || !pathutil.Contains(realRoot, convDir) {
			continue
		}
		realConv, err := pathutil.Real(convDir)
		if err != nil || !pathutil.Contains(realRoot, realConv) {
			continue
		}
		for _, segs := range preferredTranscriptRelPaths {
			rel := filepath.Join(segs...)
			cand, err := pathutil.Resolve(string(realConv), rel)
			if err != nil || !pathutil.Contains(realConv, cand) {
				continue
			}
			realCand, err := pathutil.Real(cand)
			if err != nil || !pathutil.Contains(realConv, realCand) {
				continue
			}
			st, err := os.Stat(string(realCand))
			if err == nil && st.Mode().IsRegular() {
				return realCand, nil
			}
		}
	}
	return "", os.ErrNotExist
}

func buildBrainRoots(extraRoots []pathutil.Abs) []pathutil.Abs {
	var raw []string
	for _, r := range extraRoots {
		if r != "" {
			raw = append(raw, string(r))
		}
	}
	if envDir := strings.TrimSpace(os.Getenv("ANTIGRAVITY_GEMINI_DIR")); envDir != "" {
		for _, sub := range []string{"antigravity", "antigravity-ide", "antigravity-cli"} {
			raw = append(raw, filepath.Join(envDir, sub, "brain"))
		}
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		for _, sub := range []string{"antigravity", "antigravity-ide", "antigravity-cli"} {
			raw = append(raw, filepath.Join(home, ".gemini", sub, "brain"))
		}
	}

	seen := make(map[string]struct{}, len(raw))
	out := make([]pathutil.Abs, 0, len(raw))
	for _, r := range raw {
		abs, err := pathutil.Resolve("", r)
		if err != nil {
			continue
		}
		k := pathutil.Key(abs)
		if _, ok := seen[k]; ok {
			continue
		}
		seen[k] = struct{}{}
		out = append(out, abs)
	}
	return out
}

func ReadTail(path pathutil.Abs, maxBytes int64) (Tail, error) {
	if path == "" {
		return Tail{}, errors.New("transcript: empty path")
	}
	if maxBytes <= 0 {
		maxBytes = defaultTailBytes
	}
	f, err := os.Open(string(path))
	if err != nil {
		return Tail{}, err
	}
	defer f.Close()

	st, err := f.Stat()
	if err != nil {
		return Tail{}, err
	}
	if !st.Mode().IsRegular() {
		return Tail{}, errors.New("transcript: not a regular file")
	}
	if st.Size() == 0 {
		return Tail{LastGrowth: st.ModTime()}, nil
	}

	window := min(st.Size(), max(int64(4096), maxBytes))
	var steps []json.RawMessage
	var truncated bool
	for {
		offset := st.Size() - window
		start := max(int64(0), offset-1)
		if _, err := f.Seek(start, io.SeekStart); err != nil {
			return Tail{}, err
		}
		buf := make([]byte, st.Size()-start)
		n, err := io.ReadFull(f, buf)
		if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
			return Tail{}, err
		}

		chunk := buf[:n]
		if offset > 0 {
			if nl := bytes.IndexByte(chunk, '\n'); nl >= 0 {
				chunk = chunk[nl+1:]
			} else {
				chunk = nil
			}
		}

		steps = parseJSONLLines(chunk)
		hasPrimaryUsage := false
		for _, s := range steps {
			var m map[string]any
			if json.Unmarshal(s, &m) != nil || m == nil {
				continue
			}
			if hasPrimaryPlannerUsageMap(m) {
				hasPrimaryUsage = true
				break
			}
		}
		if hasPrimaryUsage || offset == 0 || window >= hardCapTailBytes {
			truncated = offset > 0
			break
		}
		window = min(st.Size(), min(int64(hardCapTailBytes), window*4))
	}

	t := Tail{
		Steps:      steps,
		LastGrowth: st.ModTime(),
		Truncated:  truncated,
	}
	populateTailSummary(&t)
	return t, nil
}

func parseJSONLLines(data []byte) []json.RawMessage {
	var out []json.RawMessage
	for _, line := range bytes.Split(data, []byte{'\n'}) {
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) == 0 || trimmed[0] != '{' {
			continue
		}
		if !json.Valid(trimmed) {
			continue
		}
		cp := make([]byte, len(trimmed))
		copy(cp, trimmed)
		out = append(out, json.RawMessage(cp))
	}
	return out
}

func hasPrimaryPlannerUsageMap(m map[string]any) bool {
	return isPrimaryTurnStep(m) && extractStepUsageMap(m, "").ContextTokens > 0
}

func populateTailSummary(t *Tail) {
	hasPrimaryUsage := false
	for _, raw := range t.Steps {
		var m map[string]any
		if json.Unmarshal(raw, &m) != nil || m == nil {
			continue
		}
		if hasPrimaryPlannerUsageMap(m) {
			hasPrimaryUsage = true
			break
		}
	}

	pending := make(map[string]struct{})
	var order []string
	for _, raw := range t.Steps {
		var m map[string]any
		if json.Unmarshal(raw, &m) != nil || m == nil {
			continue
		}
		ownsContext := !IsContextWorker(m) || !hasPrimaryUsage
		typeUpper := normalizeStepType(strField(m, "type"))
		role := strings.ToLower(strField(m, "role"))
		isPlanner := typeUpper == "PLANNER_RESPONSE" || role == "assistant" || typeUpper == "ASSISTANT"
		stepModel := firstNonEmptyStr(strField(m, "model"), strField(m, "model_name"), strField(mapField(m, "message"), "model"))
		if ownsContext && isPlanner && stepModel != "" {
			t.Model = stepModel
		}
		if ownsContext && isPlanner {
			u := extractStepUsageMap(m, firstNonEmptyStr(stepModel, t.Model))
			if u.ContextTokens > 0 || u.OutputTokens > 0 {
				t.Usage = u
			}
		}
		if calls, ok := m["tool_calls"].([]any); ok {
			for _, c := range calls {
				cm, _ := c.(map[string]any)
				if cm == nil {
					continue
				}
				id := firstNonEmptyStr(strField(cm, "id"), strField(cm, "tool_call_id"), strField(cm, "call_id"))
				if id != "" {
					if _, exists := pending[id]; !exists {
						order = append(order, id)
					}
					pending[id] = struct{}{}
				}
			}
		}
		if typeUpper == "TOOL_RESULT" || typeUpper == "GENERIC" {
			id := firstNonEmptyStr(strField(m, "tool_call_id"), strField(m, "call_id"), strField(m, "toolCallId"))
			if id != "" {
				delete(pending, id)
			}
		}
		if typeUpper == "PLANNER_RESPONSE" && len(pending) == 0 {
			t.Terminal = true
		} else if typeUpper == "USER_INPUT" || len(pending) > 0 {
			t.Terminal = false
		}
	}
	for _, id := range order {
		if _, ok := pending[id]; ok {
			t.PendingToolCalls = append(t.PendingToolCalls, id)
		}
	}
}

func LastUserInput(path pathutil.Abs) (string, bool) {
	tail, err := ReadTail(path, hardCapTailBytes)
	if err != nil {
		return "", false
	}
	for i := len(tail.Steps) - 1; i >= 0; i-- {
		var m map[string]any
		if json.Unmarshal(tail.Steps[i], &m) != nil || m == nil {
			continue
		}
		t := normalizeStepType(strField(m, "type"))
		role := strings.ToLower(strField(m, "role"))
		if t == "USER_INPUT" || role == "user" {
			txt := extractStepText(m["content"])
			if txt == "" {
				txt = extractStepText(m["user_input"])
			}
			if txt == "" {
				txt = extractStepText(m["text"])
			}
			unwrapped := strings.TrimSpace(UnwrapUserRequestText(txt))
			if unwrapped != "" {
				return unwrapped, true
			}
		}
	}
	return "", false
}

const idleNoticePreamble = "The following is a <SYSTEM_MESSAGE> not actually sent by the user. It is provided by the system as important information to pay attention to."

var (
	reIdleHeader      = lazyre.New(`^\[Message\]\s+timestamp=\S+\s+sender=system\s+(?:priority=\S+\s+)?content=`)
	reIdleNotice      = lazyre.New(`^\[Notice\]\s+The conversation has been idle for (\d+)m with background tasks or subagents still running\.(?: You can check their status or stop anything that is stuck or no longer needed\.)?$`)
	reUUID            = lazyre.New(`^[0-9a-fA-F]{8}(?:-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$`)
	reKeepalivePrompt = lazyre.New(`(?i)\[agy-dart TTL(?:保活| Keepalive)(?:\s|\])|^Keepalive ping\s*\(ignore;\s*reply with a single dot\)\.?$`)
)

// IsKeepalivePrompt reports whether text matches an agy-dart Node or Go TTL keepalive prompt.
func IsKeepalivePrompt(text string) bool {
	body := strings.TrimSpace(UnwrapUserRequestText(text))
	if body == "" {
		return false
	}
	return reKeepalivePrompt.MatchString(body)
}

// DetectKeepaliveTurn mirrors hooks/pre-invocation.mjs keepalive detection across lastUserInput
// and trailing transcript steps after the last PLANNER_RESPONSE.
func DetectKeepaliveTurn(steps []json.RawMessage, lastUserInput string) bool {
	if IsKeepalivePrompt(lastUserInput) {
		return true
	}
	if len(steps) == 0 {
		return false
	}
	lastPlanner := -1
	parsed := make([]map[string]any, len(steps))
	for i, raw := range steps {
		var m map[string]any
		if json.Unmarshal(raw, &m) == nil && m != nil {
			parsed[i] = m
			t := strings.TrimPrefix(strings.ToUpper(strField(m, "type")), "CORTEX_STEP_TYPE_")
			if t == "PLANNER_RESPONSE" {
				lastPlanner = i
			}
		}
	}
	matchedKeepalive := false
	sawUserStep := false
	for i := lastPlanner + 1; i < len(parsed); i++ {
		st := parsed[i]
		if st == nil {
			continue
		}
		t := strings.TrimPrefix(strings.ToUpper(strField(st, "type")), "CORTEX_STEP_TYPE_")
		if t != "USER_INPUT" && t != "SYSTEM_MESSAGE" {
			continue
		}
		if t == "SYSTEM_MESSAGE" && isUIOnlySystemStep(st) {
			continue
		}
		txt := extractTrailingStepText(st)
		if txt == "" {
			continue
		}
		if IsKeepalivePrompt(txt) {
			matchedKeepalive = true
		} else if t == "USER_INPUT" {
			sawUserStep = true
		}
	}
	return matchedKeepalive && !sawUserStep
}

func isUIOnlySystemStep(st map[string]any) bool {
	sysObj := mapField(st, "systemMessage")
	if sysObj == nil {
		sysObj = mapField(st, "system_message")
	}
	if sysObj == nil {
		return false
	}
	msgStr, hasMsg := sysObj["systemMessage"].(string)
	if !hasMsg || msgStr != "" {
		return false
	}
	meta := mapField(sysObj, "metadata")
	if meta == nil {
		return false
	}
	md, _ := meta["user_markdown"].(string)
	return md != ""
}

func splitNonEmptyTrimmedLines(s string) []string {
	norm := strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	raw := strings.Split(norm, "\n")
	out := make([]string, 0, len(raw))
	for _, line := range raw {
		if t := strings.TrimSpace(line); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func isContiguousSubsequence(needle, haystack []string) bool {
	if len(needle) == 0 || len(needle) > len(haystack) {
		return false
	}
	for i := 0; i <= len(haystack)-len(needle); i++ {
		matched := true
		for j := range needle {
			if haystack[i+j] != needle[j] {
				matched = false
				break
			}
		}
		if matched {
			return true
		}
	}
	return false
}

func MergeUserInputText(topText, itemsText string) string {
	topLines := splitNonEmptyTrimmedLines(topText)
	itemLines := splitNonEmptyTrimmedLines(itemsText)
	if len(topLines) == 0 {
		return itemsText
	}
	if len(itemLines) == 0 {
		return topText
	}
	if len(topLines) == len(itemLines) && isContiguousSubsequence(topLines, itemLines) {
		return topText
	}
	if isContiguousSubsequence(itemLines, topLines) {
		return topText
	}

	topHasRestrict := false
	seen := make(map[string]bool, len(topLines)+len(itemLines))
	for _, line := range topLines {
		seen[line] = true
		k := ClassifyInstructionKind(line)
		if k == InstructionRestriction || k == InstructionRevocation {
			topHasRestrict = true
		}
	}
	firstTopIdx := -1
	for i, line := range itemLines {
		if seen[line] {
			firstTopIdx = i
			break
		}
	}
	var preGrants []string
	var extraLines []string
	for i, line := range itemLines {
		if seen[line] {
			continue
		}
		seen[line] = true
		if (firstTopIdx >= 0 && i < firstTopIdx) || (topHasRestrict && ClassifyInstructionKind(line) == InstructionGrant) {
			preGrants = append(preGrants, line)
		} else {
			extraLines = append(extraLines, line)
		}
	}
	if len(preGrants) == 0 && len(extraLines) == 0 {
		return topText
	}
	merged := make([]string, 0, len(preGrants)+len(topLines)+len(extraLines))
	merged = append(merged, preGrants...)
	merged = append(merged, topLines...)
	merged = append(merged, extraLines...)
	return strings.Join(merged, "\n")
}

func extractTrailingStepText(st map[string]any) string {
	for _, key := range []string{"user_input", "content", "text"} {
		if s := strings.TrimSpace(extractStepText(st[key])); s != "" {
			return s
		}
	}
	if ui := mapField(st, "userInput"); ui != nil {
		topText := strings.TrimSpace(extractStepText(ui["text"]))
		itemsText := ""
		if items, ok := ui["items"]; ok {
			itemsText = strings.TrimSpace(extractStepText(items))
		}
		return MergeUserInputText(topText, itemsText)
	}
	return ""
}

func matchIdleNoticeText(text string) (int, bool) {
	body := strings.TrimSpace(text)
	if body == "" {
		return 0, false
	}
	if strings.HasPrefix(body, idleNoticePreamble) {
		body = strings.TrimSpace(strings.TrimPrefix(body, idleNoticePreamble))
	}
	if strings.HasPrefix(body, "<SYSTEM_MESSAGE>") && strings.HasSuffix(body, "</SYSTEM_MESSAGE>") {
		body = strings.TrimSpace(body[len("<SYSTEM_MESSAGE>") : len(body)-len("</SYSTEM_MESSAGE>")])
	}
	body = reIdleHeader.ReplaceAllString(body, "")
	m := reIdleNotice.FindStringSubmatch(body)
	if len(m) < 2 {
		return 0, false
	}
	mins, err := toNonNegInt(m[1])
	if !err {
		return 0, false
	}
	return mins, true
}

type IdleWakeupResult struct {
	Matched            bool
	IdleMinutes        int
	NoticeStepIndex    int
	NoticeCreatedAt    string
	PendingUndelivered bool
}

func DetectIdleWakeup(steps []json.RawMessage, initialNumSteps int, transcriptPath pathutil.Abs, convID identity.ConvID) IdleWakeupResult {
	if len(steps) == 0 {
		return IdleWakeupResult{}
	}
	parsed := make([]map[string]any, len(steps))
	boundary := -1
	for i, raw := range steps {
		var m map[string]any
		if json.Unmarshal(raw, &m) == nil && m != nil {
			parsed[i] = m
			if strings.EqualFold(strField(m, "type"), "PLANNER_RESPONSE") {
				boundary = i
			}
		}
	}

	hasOtherTraffic := false
	idleMinutes := -1
	noticeIdx := -1
	noticeCreatedAt := ""
	var prevIdx *int
	if boundary >= 0 {
		if idx, ok := parseExplicitStepIndex(parsed[boundary]); ok {
			prevIdx = &idx
		}
	}

	for i := boundary + 1; i < len(parsed); i++ {
		st := parsed[i]
		if st == nil {
			hasOtherTraffic = true
			continue
		}
		idx, hasIdx := parseExplicitStepIndex(st)
		if prevIdx != nil && hasIdx && idx != *prevIdx+1 {
			hasOtherTraffic = true
		}
		if hasIdx {
			c := idx
			prevIdx = &c
		} else {
			prevIdx = nil
		}

		mins := -1
		if strings.EqualFold(strField(st, "type"), "SYSTEM_MESSAGE") {
			src := strField(st, "source")
			if src == "" || src == "SYSTEM" {
				txt := extractStepText(st["content"])
				if txt == "" {
					txt = extractStepText(st["text"])
				}
				if m, ok := matchIdleNoticeText(txt); ok {
					mins = m
				}
			}
		}
		if mins < 0 {
			hasOtherTraffic = true
		} else {
			idleMinutes = mins
			if hasIdx {
				noticeIdx = idx
			}
			noticeCreatedAt = strField(st, "created_at")
		}
	}

	_, firstIsZero := parseExplicitStepIndex(parsed[0])
	knownStart := boundary >= 0 || (firstIsZero && func() bool { n, _ := parseExplicitStepIndex(parsed[0]); return n == 0 }())
	matched := knownStart && idleMinutes >= 0 && !hasOtherTraffic

	last := parsed[len(parsed)-1]
	lastIdx, hasLastIdx := parseExplicitStepIndex(last)
	atPlanner := last != nil && strings.EqualFold(strField(last, "type"), "PLANNER_RESPONSE") && hasLastIdx && initialNumSteps == lastIdx+1
	if !matched && !atPlanner {
		return IdleWakeupResult{}
	}

	var plannerTs string
	if atPlanner {
		plannerTs = strField(last, "created_at")
	} else if boundary >= 0 && parsed[boundary] != nil {
		plannerTs = strField(parsed[boundary], "created_at")
	}

	pendingState := inspectPendingIdleMessages(transcriptPath, convID, plannerTs)
	if pendingState == "unknown" {
		return IdleWakeupResult{}
	}

	if matched || pendingState == "idle" {
		res := IdleWakeupResult{
			Matched:            true,
			IdleMinutes:        max(0, idleMinutes),
			NoticeStepIndex:    noticeIdx,
			NoticeCreatedAt:    noticeCreatedAt,
			PendingUndelivered: pendingState == "idle",
		}
		return res
	}
	return IdleWakeupResult{}
}

func inspectPendingIdleMessages(transcriptPath pathutil.Abs, convID identity.ConvID, plannerTimestamp string) string {
	if transcriptPath == "" {
		return "empty"
	}
	p := string(transcriptPath)
	base := filepath.Base(p)
	if base != "transcript.jsonl" && base != "transcript_full.jsonl" {
		return "empty"
	}
	logsDir := filepath.Dir(p)
	genDir := filepath.Dir(logsDir)
	if filepath.Base(logsDir) != "logs" || filepath.Base(genDir) != ".system_generated" {
		return "empty"
	}
	if convID != "" && filepath.Base(filepath.Dir(genDir)) != string(convID) {
		return "unknown"
	}

	messagesDir := filepath.Join(genDir, "messages")
	undeliveredDir := filepath.Join(messagesDir, "undelivered")
	for _, d := range []string{messagesDir, undeliveredDir} {
		st, err := os.Lstat(d)
		if err != nil {
			if os.IsNotExist(err) {
				return "empty"
			}
			return "unknown"
		}
		if !st.IsDir() {
			return "unknown"
		}
	}

	entries, err := os.ReadDir(undeliveredDir)
	if err != nil {
		return "unknown"
	}
	var ids []string
	for _, e := range entries {
		if len(ids) >= 32 || !e.Type().IsRegular() || !reUUID.MatchString(e.Name()) {
			return "unknown"
		}
		info, err := e.Info()
		if err != nil || info.Size() != 0 {
			return "unknown"
		}
		ids = append(ids, e.Name())
	}
	if len(ids) == 0 {
		return "empty"
	}

	plannerTime, err := time.Parse(time.RFC3339Nano, plannerTimestamp)
	if err != nil {
		return "unknown"
	}

	for _, id := range ids {
		msgPath := filepath.Join(messagesDir, id+".json")
		st, err := os.Lstat(msgPath)
		if err != nil || !st.Mode().IsRegular() || st.Size() == 0 || st.Size() > 16384 {
			return "unknown"
		}
		data, err := os.ReadFile(msgPath)
		if err != nil {
			return "unknown"
		}
		var msg struct {
			ID        string `json:"id"`
			Recipient string `json:"recipient"`
			Sender    string `json:"sender"`
			Timestamp string `json:"timestamp"`
			Content   string `json:"content"`
		}
		if json.Unmarshal(data, &msg) != nil {
			return "unknown"
		}
		msgTime, err := time.Parse(time.RFC3339Nano, msg.Timestamp)
		if err != nil || !msgTime.After(plannerTime) {
			return "unknown"
		}
		if msg.ID != id || (convID != "" && msg.Recipient != string(convID)) || msg.Sender != "system" {
			return "unknown"
		}
		if !reIdleNotice.MatchString(strings.TrimSpace(msg.Content)) {
			return "unknown"
		}
	}
	return "idle"
}

type LatestTurnInfo struct {
	HasPromptAfterLastPlanner     bool
	HasCompactionAfterLastPlanner bool
}

// InspectLatestTurn scans the tail after the last PLANNER_RESPONSE (or from step 0 when
// the tail contains no planner step) to detect standalone CHECKPOINT or /compact markers
// that invalidate a pre-compaction IDLE lease.
func InspectLatestTurn(steps []json.RawMessage) LatestTurnInfo {
	if len(steps) == 0 {
		return LatestTurnInfo{}
	}
	parsed := make([]map[string]any, len(steps))
	lastPlannerIdx := -1
	for i, raw := range steps {
		var m map[string]any
		if json.Unmarshal(raw, &m) != nil || m == nil {
			continue
		}
		parsed[i] = m
	}
	for i := len(parsed) - 1; i >= 0; i-- {
		m := parsed[i]
		if m == nil {
			continue
		}
		tUpper := normalizeStepType(strField(m, "type"))
		rLower := strings.ToLower(strField(m, "role"))
		if tUpper == "PLANNER_RESPONSE" || rLower == "assistant" || tUpper == "ASSISTANT" {
			lastPlannerIdx = i
			break
		}
	}

	var info LatestTurnInfo
	for i := lastPlannerIdx + 1; i < len(parsed); i++ {
		m := parsed[i]
		if m == nil {
			continue
		}
		tUpper := normalizeStepType(strField(m, "type"))
		rLower := strings.ToLower(strField(m, "role"))
		isToolResult := tUpper == "TOOL_RESULT" || tUpper == "GENERIC" ||
			m["tool_call_id"] != nil || m["toolCallId"] != nil || m["call_id"] != nil
		if isToolResult {
			continue
		}
		if detectExplicitCompactionStep(m) {
			info.HasPromptAfterLastPlanner = true
			info.HasCompactionAfterLastPlanner = true
			break
		}
		if tUpper == "USER_INPUT" || rLower == "user" || tUpper == "SYSTEM_MESSAGE" {
			txt := strings.TrimSpace(extractTrailingStepText(m))
			if txt != "" {
				info.HasPromptAfterLastPlanner = true
				if IsSlashCompactText(txt) {
					info.HasCompactionAfterLastPlanner = true
					break
				}
			}
		}
	}
	return info
}
