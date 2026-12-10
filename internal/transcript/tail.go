package transcript

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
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
		buf := make([]byte, st.Size()-start)
		n, err := io.ReadFull(f, buf)
		if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
			if _, serr := f.Seek(start, io.SeekStart); serr != nil {
				return Tail{}, err
			}
			n, err = io.ReadFull(f, buf)
			if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
				return Tail{}, err
			}
		}
		_, _ = f.Seek(0, io.SeekStart)

		chunk := buf[:n]
		if offset > 0 {
			if nl := bytes.IndexByte(chunk, '\n'); nl >= 0 {
				chunk = chunk[nl+1:]
			} else {
				chunk = nil
			}
		}

		steps = parseJSONLLines(chunk)
		hasUsage := false
		for _, s := range steps {
			var m map[string]any
			if json.Unmarshal(s, &m) != nil || m == nil {
				continue
			}
			if strings.EqualFold(strField(m, "type"), "CHECKPOINT") {
				continue
			}
			u := extractStepUsageMap(m, "")
			if u.ContextTokens > 0 || u.OutputTokens > 0 {
				hasUsage = true
				break
			}
		}
		if hasUsage || offset == 0 || window >= hardCapTailBytes {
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

func populateTailSummary(t *Tail) {
	pending := make(map[string]struct{})
	var order []string
	for _, raw := range t.Steps {
		var m map[string]any
		if json.Unmarshal(raw, &m) != nil || m == nil {
			continue
		}
		if model := firstNonEmptyStr(strField(m, "model"), strField(m, "model_name"), strField(mapField(m, "message"), "model")); model != "" {
			t.Model = model
		}
		u := extractStepUsageMap(m, t.Model)
		if u.ContextTokens > 0 || u.OutputTokens > 0 {
			t.Usage = u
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
		typeUpper := strings.ToUpper(strField(m, "type"))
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
		t := strings.ToUpper(strField(m, "type"))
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
	reIdleHeader      = regexp.MustCompile(`^\[Message\]\s+timestamp=\S+\s+sender=system\s+(?:priority=\S+\s+)?content=`)
	reIdleNotice      = regexp.MustCompile(`^\[Notice\]\s+The conversation has been idle for (\d+)m with background tasks or subagents still running\.(?: You can check their status or stop anything that is stuck or no longer needed\.)?$`)
	reUUID            = regexp.MustCompile(`^[0-9a-fA-F]{8}(?:-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$`)
	reKeepalivePrompt = regexp.MustCompile(`(?i)\[agy-dart TTL(?:保活| Keepalive)(?:\s|\])|^Keepalive ping\s*\(ignore;\s*reply with a single dot\)\.?$`)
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

func extractTrailingStepText(st map[string]any) string {
	for _, key := range []string{"user_input", "content", "text"} {
		if s := strings.TrimSpace(extractStepText(st[key])); s != "" {
			return s
		}
	}
	if ui := mapField(st, "userInput"); ui != nil {
		if items, ok := ui["items"]; ok {
			if s := strings.TrimSpace(extractStepText(items)); s != "" {
				return s
			}
		}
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
