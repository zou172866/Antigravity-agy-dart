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
	Steps             []json.RawMessage
	HasAssistantSteps bool
	LastAssistantAt   time.Time // A worker append cannot date a preceding primary response.
	Terminal          bool
	PendingToolCalls  []string
	LastGrowth        time.Time
	Usage             StepUsage
	Model             string
	PrimaryModel      string
	PrimaryUsage      StepUsage
	PrimaryPlannerAt  time.Time // Explicit created_at from the latest primary planner step only.
	Truncated         bool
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
	t, err := ReadTailWindow(path, maxBytes)
	if err == nil {
		populateTailSummary(&t, nil)
	}
	return t, err
}

// SummarizeInvocation completes a fresh tail window once the idle guard lets the turn proceed.
// It returns the latest compaction, or a zero signal when there was none.
func (t *Tail) SummarizeInvocation() CompactionSignal {
	var scan compactionScan
	populateTailSummary(t, &scan)
	return scan.latest
}

// ReadTailWindow reads only Steps, LastGrowth and Truncated. Use ReadTail for a full summary.
func ReadTailWindow(path pathutil.Abs, maxBytes int64) (Tail, error) {
	return readTailWithLimit(path, maxBytes, hardCapTailBytes)
}

// Use the same initial size and growth limit for a fixed diagnostic sample.
func readTailWithLimit(path pathutil.Abs, maxBytes, growthLimit int64) (Tail, error) {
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

		steps := parseJSONLLines(chunk)
		if offset == 0 || window >= growthLimit || hasPrimaryUsage(steps) {
			return Tail{Steps: steps, LastGrowth: st.ModTime(), Truncated: offset > 0}, nil
		}
		window = min(st.Size(), growthLimit, window*4)
	}
}

func parseJSONLLines(data []byte) []json.RawMessage {
	var out []json.RawMessage
	for line := range bytes.SplitSeq(data, []byte{'\n'}) {
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) == 0 || trimmed[0] != '{' {
			continue
		}
		if !json.Valid(trimmed) {
			continue
		}
		// The read buffer is private. Cap each line so appending cannot change the next one.
		out = append(out, trimmed[:len(trimmed):len(trimmed)])
	}
	return out
}

func hasPrimaryUsage(steps []json.RawMessage) bool {
	for _, raw := range steps {
		var m map[string]any
		if json.Unmarshal(raw, &m) == nil && isPrimaryTurnStep(m) && extractStepUsageMap(m, "").ContextTokens > 0 {
			return true
		}
	}
	return false
}

func populateTailSummary(t *Tail, scan *compactionScan) {
	includeWorkerUsage := !t.Truncated && !hasPrimaryUsage(t.Steps)
	pending := make(map[string]struct{})
	var order []string
	var lastAssistantAt string
	for i, raw := range t.Steps {
		var m map[string]any
		if json.Unmarshal(raw, &m) != nil || m == nil {
			continue
		}
		worker := IsContextWorker(m)
		typeUpper := normalizeStepType(strField(m, "type"))
		role := strings.ToLower(strField(m, "role"))
		isPlanner := isAssistantStep(typeUpper, role)
		// A complete standalone worker transcript may still supply usage. Worker
		// steps never own the primary lease or its pending tool IDs.
		if isPlanner && (!worker || includeWorkerUsage) {
			t.Model = firstNonEmptyStr(strField(m, "model"), strField(m, "model_name"), strField(mapField(m, "message"), "model"), t.Model)
			u := extractStepUsageMap(m, t.Model)
			if u.ContextTokens > 0 || u.OutputTokens > 0 {
				t.Usage = u
			}
		}
		if worker {
			t.LastAssistantAt = time.Time{} // File mtime now belongs to the worker.
			continue
		}
		if scan != nil {
			scan.observe(m, i, typeUpper)
		}
		if isPlanner {
			t.HasAssistantSteps = true
			t.LastAssistantAt = t.LastGrowth
			lastAssistantAt = extractStepCreatedAt(m)
			if pm := firstNonEmptyStr(strField(m, "model"), strField(m, "model_name"), strField(mapField(m, "message"), "model")); pm != "" {
				t.PrimaryModel = pm
			}
			if pu := extractStepUsageMap(m, t.PrimaryModel); pu.ContextTokens > 0 || pu.OutputTokens > 0 {
				t.PrimaryUsage = pu
			}
			t.PrimaryPlannerAt = time.Time{}
			if lastAssistantAt != "" {
				if parsed, err := time.Parse(time.RFC3339Nano, lastAssistantAt); err == nil {
					t.PrimaryPlannerAt = parsed
				}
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
		isUser := typeUpper == "USER_INPUT" || (role == "user" && typeUpper != "TOOL_RESULT" && typeUpper != "GENERIC")
		if isUser {
			t.HasAssistantSteps = false
			t.LastAssistantAt = time.Time{}
			lastAssistantAt = ""
		}
		if typeUpper == "PLANNER_RESPONSE" && len(pending) == 0 {
			t.Terminal = true
		} else if isUser || len(pending) > 0 {
			t.Terminal = false
		}
	}
	if lastAssistantAt != "" {
		t.LastAssistantAt, _ = time.Parse(time.RFC3339Nano, lastAssistantAt)
	}
	for _, id := range order {
		if _, ok := pending[id]; ok {
			t.PendingToolCalls = append(t.PendingToolCalls, id)
		}
	}
}

func LastUserInput(path pathutil.Abs) (string, bool) {
	tail, err := ReadTailWindow(path, hardCapTailBytes)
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
	reSystemMsgHeader = lazyre.New(`^\[Message\]\s+timestamp=\S+\s+sender=\S+\s+(?:priority=\S+\s+)?content=`)
	reIdleNotice      = lazyre.New(`^\[Notice\]\s+The conversation has been idle for (\d+)m with background tasks or subagents still running\.(?: You can check their status or stop anything that is stuck or no longer needed\.)?$`)
	reUUID            = lazyre.New(`^[0-9a-fA-F]{8}(?:-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$`)
	reKeepalivePrompt = lazyre.New(`(?i)\[agy-dart TTL(?:保活| Keepalive)(?:\s|\])|^Keepalive ping\s*\(ignore;\s*reply with a single dot\)\.?$`)
)

func stripSystemMessageEnvelope(text string) string {
	body := strings.TrimSpace(text)
	if body == "" {
		return ""
	}
	if strings.HasPrefix(body, idleNoticePreamble) {
		body = strings.TrimSpace(strings.TrimPrefix(body, idleNoticePreamble))
	}
	if strings.HasPrefix(body, "<SYSTEM_MESSAGE>") && strings.HasSuffix(body, "</SYSTEM_MESSAGE>") {
		body = strings.TrimSpace(body[len("<SYSTEM_MESSAGE>") : len(body)-len("</SYSTEM_MESSAGE>")])
	}
	return strings.TrimSpace(reSystemMsgHeader.ReplaceAllString(body, ""))
}

// IsKeepalivePrompt reports whether text matches an agy-dart Node or Go TTL keepalive prompt.
func IsKeepalivePrompt(text string) bool {
	body := stripSystemMessageEnvelope(UnwrapUserRequestText(text))
	if body == "" {
		return false
	}
	return reKeepalivePrompt.MatchString(body)
}

// ClassifyTrailingTurn inspects lastUserInput and trailing non-worker steps
// after the last PLANNER_RESPONSE in a single pass.
func ClassifyTrailingTurn(steps []json.RawMessage, lastUserInput string) (isKeepalive, sawUserInput, sawSystemMessage bool) {
	directKeepalive := IsKeepalivePrompt(lastUserInput)
	matchedKeepalive := directKeepalive
	for i := len(steps) - 1; i >= 0; i-- {
		var st map[string]any
		if json.Unmarshal(steps[i], &st) != nil || st == nil || IsContextWorker(st) {
			continue
		}
		t := normalizeStepType(strField(st, "type"))
		if isAssistantStep(t, strField(st, "role")) {
			break
		}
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
			sawUserInput = true
		} else {
			sawSystemMessage = true
		}
	}
	isKeepalive = directKeepalive || (matchedKeepalive && !sawUserInput)
	return isKeepalive, sawUserInput, sawSystemMessage
}

// DetectKeepaliveTurn mirrors hooks/pre-invocation.mjs keepalive detection across lastUserInput
// and trailing transcript steps after the last PLANNER_RESPONSE.
func DetectKeepaliveTurn(steps []json.RawMessage, lastUserInput string) bool {
	isKeepalive, _, _ := ClassifyTrailingTurn(steps, lastUserInput)
	return isKeepalive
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
outer:
	for i := 0; i <= len(haystack)-len(needle); i++ {
		for j, want := range needle {
			if haystack[i+j] != want {
				continue outer
			}
		}
		return true
	}
	return false
}

// PrepareUserInputMerge splits topText and itemsText into non-empty trimmed lines
// and returns earlyResult with done=true when no merge is needed.
func PrepareUserInputMerge(topText, itemsText string) (topLines, itemLines []string, earlyResult string, done bool) {
	topLines = splitNonEmptyTrimmedLines(topText)
	itemLines = splitNonEmptyTrimmedLines(itemsText)
	if len(topLines) == 0 {
		return nil, nil, itemsText, true
	}
	if len(itemLines) == 0 || isContiguousSubsequence(itemLines, topLines) {
		return nil, nil, topText, true
	}
	return topLines, itemLines, "", false
}

func MergeUserInputText(topText, itemsText string) string {
	topLines, itemLines, direct, done := PrepareUserInputMerge(topText, itemsText)
	if done {
		return direct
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
	idleMinutes, noticeIdx := -1, -1
	var plannerTs, noticeCreatedAt string
	var nextIdx int
	var hasNextIdx bool

	// Only consecutive idle notices after the last planner can trigger a wakeup.
	for i := len(steps) - 1; i >= 0; i-- {
		var step map[string]any
		if json.Unmarshal(steps[i], &step) != nil {
			return IdleWakeupResult{}
		}
		idx, hasIdx := parseExplicitStepIndex(step)
		if hasIdx && hasNextIdx && nextIdx != idx+1 {
			return IdleWakeupResult{}
		}
		nextIdx, hasNextIdx = idx, hasIdx

		kind := strField(step, "type")
		if strings.EqualFold(kind, "PLANNER_RESPONSE") {
			if i == len(steps)-1 && (!hasIdx || initialNumSteps != idx+1) {
				return IdleWakeupResult{}
			}
			plannerTs = strField(step, "created_at")
			break
		}
		// Without a planner the window must start at step zero.
		if i == 0 && (!hasIdx || idx != 0) {
			return IdleWakeupResult{}
		}
		src := strField(step, "source")
		if !strings.EqualFold(kind, "SYSTEM_MESSAGE") || (src != "" && src != "SYSTEM") {
			return IdleWakeupResult{}
		}
		txt := extractStepText(step["content"])
		if txt == "" {
			txt = extractStepText(step["text"])
		}
		mins, ok := matchIdleNoticeText(txt)
		if !ok {
			return IdleWakeupResult{}
		}
		if i == len(steps)-1 {
			idleMinutes = mins
			noticeCreatedAt = strField(step, "created_at")
		}
		if noticeIdx < 0 && hasIdx {
			noticeIdx = idx
		}
	}

	pendingState := inspectPendingIdleMessages(transcriptPath, convID, plannerTs)
	if pendingState == "unknown" || (idleMinutes < 0 && pendingState != "idle") {
		return IdleWakeupResult{}
	}
	return IdleWakeupResult{
		Matched:            true,
		IdleMinutes:        max(0, idleMinutes),
		NoticeStepIndex:    noticeIdx,
		NoticeCreatedAt:    noticeCreatedAt,
		PendingUndelivered: pendingState == "idle",
	}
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
	KeepaliveCacheRead            *int
	KeepalivePlannerAt            time.Time
}

// InspectLatestTurn checks the last primary response for an explicit keepalive
// cache read and detects newer CHECKPOINT or /compact markers.
func InspectLatestTurn(steps []json.RawMessage) LatestTurnInfo {
	var info LatestTurnInfo
	for i := len(steps) - 1; i >= 0; i-- {
		var m map[string]any
		if json.Unmarshal(steps[i], &m) != nil || m == nil || IsContextWorker(m) {
			continue
		}
		tUpper := normalizeStepType(strField(m, "type"))
		rLower := strings.ToLower(strField(m, "role"))
		if isAssistantStep(tUpper, rLower) {
			if !info.HasPromptAfterLastPlanner && !stepHasToolCalls(m) && !isAbortedStepMap(m) && DetectKeepaliveTurn(steps[:i], "") {
				u := extractStepUsageMap(m, "")
				if u.CacheReadReported {
					info.KeepaliveCacheRead = &u.CacheReadTokens
					info.KeepalivePlannerAt, _ = time.Parse(time.RFC3339Nano, extractStepCreatedAt(m))
				}
			}
			break
		}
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
