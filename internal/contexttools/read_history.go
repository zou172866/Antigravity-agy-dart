package contexttools

import (
	"agy-dart/internal/ignore"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/security"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const (
	readHistoryChunkBytes = 3200
	groupBatchIndex       = -1
)

var (
	reNativeReadHeader  = regexp.MustCompile(`^Created At: ([^\r\n]+)\r?\nCompleted At: ([^\r\n]+)\r?\n(?:Showing lines (\d+)-(\d+) of (\d+)|Partial read \(lines (\d+)-(\d+) of (\d+)\)\. Showing bytes [^\r\n]*)\r?\n\s*(\d+): `)
	reTruncatedGap      = regexp.MustCompile(`\r?\n<truncated ([1-9]\d*) bytes>\r?\n`)
	reRHDeliveryHeader  = regexp.MustCompile(`^\[Message\][ \t]+timestamp=(\S+)[ \t]+sender=([A-Za-z0-9._-]+)[ \t]+(?:priority=\S+[ \t]+)?content=([\s\S]+)$`)
	reCompactionStep    = regexp.MustCompile(`^(?:CHECKPOINT|CONTEXT_(?:COMPACTION|RESET|SUMMARY)|CONVERSATION_SUMMARY)$`)
	reRHFailedStatus    = regexp.MustCompile(`(?i)^(?:error|failed|failure|cancelled|canceled|aborted|denied|rejected|interrupted)$`)
	reRHFailedNative    = regexp.MustCompile(`(?i)^\s*(?:error(?:\s+in\b|:)|ENOENT\b|EACCES\b|permission denied\b|(?:tool|read|operation)\s+(?:was\s+)?(?:failed|cancelled|canceled|denied)\b)`)
	reRHSliceSection    = regexp.MustCompile(`(?m)^## (?:Slice|Outline): ([^\r\n]+?) \(\d+ lines\)(?: \[encoding: (?:utf-16le|utf-16be|gb18030), read-only\])?\r?$`)
	reRHSliceLineHead   = regexp.MustCompile(`^## (Slice|Outline): (.+?) \((\d+) lines\)(?: \[encoding: (?:utf-16le|utf-16be|gb18030), read-only\])?$`)
	reRHErrorLineHead   = regexp.MustCompile(`^## (Slice|Outline): (.+)$`)
	reRHRangeHeader     = regexp.MustCompile(`^--- L(\d+)-L(\d+) \(of (\d+)\) ---$`)
	reRHNumberedFirst   = regexp.MustCompile(`^\s*(\d+): `)
	reRHLineRange       = regexp.MustCompile(`^(.*):\s*[Ll]?\d+(?:\s*[-,]\s*[Ll]?\d+)*\s*$`)
	reRHSliceError      = regexp.MustCompile(`(?im)^## (?:Slice|Outline): [^\n]+\r?\nERROR:`)
	reRHSliceNumbered   = regexp.MustCompile(`(?m)^--- L(\d+)-L\d+ \(of \d+\) ---\r?\n[ \t]*\d+: `)
	reRHDotSecretDir    = regexp.MustCompile(`(?i)(?:^|/)\.(?:git|gemini|ssh|gnupg|aws)(?:/|$)`)
	reRHSubagentChildID = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
	reRHReservedChildID = regexp.MustCompile(`(?i)^(?:system|user|default|all|none|null|unknown|__unbound__)$`)
	reRHCatEnvelope     = regexp.MustCompile(`\n[ \t]*\[Message\][ \t]+timestamp=`)
)

type readHistoryMeta struct {
	V                   int                  `json:"v,omitempty"`
	Ws                  string               `json:"ws"`
	AmbiguousWorkspace  bool                 `json:"ambiguousWorkspace,omitempty"`
	FileIdentity        string               `json:"fileIdentity,omitempty"`
	HasUserInstructions bool                 `json:"hasUserInstructions,omitempty"`
	Logs                []readHistoryLogMeta `json:"logs"`
}

func decodeReadHistoryMeta(raw string) (readHistoryMeta, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return readHistoryMeta{}, false
	}
	var env struct {
		V  json.RawMessage `json:"v"`
		Ts int64           `json:"ts"`
	}
	if json.Unmarshal([]byte(trimmed), &env) == nil && len(env.V) > 0 && env.V[0] == '"' {
		var inner string
		if json.Unmarshal(env.V, &inner) == nil {
			var meta readHistoryMeta
			if json.Unmarshal([]byte(inner), &meta) == nil && meta.Ws != "" {
				return meta, true
			}
		}
	}
	var meta readHistoryMeta
	if json.Unmarshal([]byte(trimmed), &meta) == nil && meta.Ws != "" {
		return meta, true
	}
	return readHistoryMeta{}, false
}

func encodeReadHistoryMeta(meta readHistoryMeta, nowMs int64) (string, error) {
	inner, err := json.Marshal(meta)
	if err != nil {
		return "", err
	}
	env := struct {
		V  string `json:"v"`
		Ts int64  `json:"ts"`
	}{
		V:  string(inner),
		Ts: nowMs,
	}
	b, err := json.Marshal(env)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

type readHistoryLogMeta struct {
	Location    int        `json:"location"`
	Dev         *uint64    `json:"dev,omitempty"`
	Ino         *uint64    `json:"ino,omitempty"`
	BirthtimeMs float64    `json:"birthtimeMs,omitempty"`
	Size        int64      `json:"size"`
	MtimeMs     float64    `json:"mtimeMs"`
	Order       [][]any    `json:"order,omitempty"`
	Handles     [][]string `json:"handles,omitempty"`
	Preferred   []string   `json:"preferred,omitempty"`
	Refs        [][]any    `json:"refs"`
	Occurrences []string   `json:"occurrences,omitempty"`
}

type rhTarget struct {
	name     string
	paths    []string
	identity []string
	relative bool
	grouped  bool
	child    string
	call     string
}

type rhReadAnchor struct {
	group string
	time  *int64
	step  *int
}

type rhReceipt struct {
	body  string
	paths []string
	base  string
	time  *int64
	step  *int
	read  *rhReadAnchor
	name  string
	child string
	rel   bool
	group bool
}

type rhPair struct {
	base       string
	read       *rhReadAnchor
	occurrence string
	preferred  *rhPair
	timeMs     int64
	hasTime    bool
	step       *int
	relative   bool
	ref        []any
}

type rhMirrorEntry struct {
	pair  *rhPair
	head  int
	tail  int
	gap   int
	proof string
}

type rhDeliveredItem struct {
	sourceId     string
	legacyId     string
	groupId      string
	label        string
	contentLabel string
	kind         string
	body         string
	paths        []string
	noOccurrence bool
	timeMs       int64
	step         int
	hasStep      bool
}

func rhSha256Hex(parts ...[]byte) string {
	h := sha256.New()
	for _, p := range parts {
		h.Write(p)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func rhDigestJSON(v any) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	b := bytes.TrimSuffix(buf.Bytes(), []byte("\n"))
	return rhSha256Hex(b)
}

func rhSourceID(v any) string {
	return "read-history:" + rhDigestJSON(v)
}

func rhHashWorkspaceKey(cwd string, evalSymlinks bool) string {
	resolved, err := filepath.Abs(cwd)
	if err != nil {
		resolved = cwd
	}
	if evalSymlinks {
		if realP, err := filepath.EvalSymlinks(resolved); err == nil {
			resolved = realP
		}
	}
	norm := filepath.ToSlash(filepath.Clean(resolved))
	if runtime.GOOS == "windows" {
		norm = strings.ToLower(norm)
	}
	return rhSha256Hex([]byte(norm))
}

func rhRawWorkspaceKey(cwd string) string {
	return rhHashWorkspaceKey(cwd, false)
}

func rhWorkspaceKey(cwd string) string {
	return rhHashWorkspaceKey(cwd, true)
}

func rhStripDefaultAPI(name string) string {
	return strings.TrimPrefix(strings.TrimSpace(name), "default_api:")
}

func rhNormalizeCallName(call map[string]any) string {
	name := strMapStr(call, "name")
	if name == "" {
		if fn, ok := call["function"].(map[string]any); ok {
			name = strMapStr(fn, "name")
		}
	}
	return rhStripDefaultAPI(name)
}

func rhIsNativeReadName(name string) bool {
	return name == "read_file" || name == "view_file"
}

func rhIsFastReadName(name string) bool {
	switch name {
	case "read_slices", "mcp_agy-dart_fast_read_slices", "mcp__agy-dart_fast__read_slices":
		return true
	}
	return false
}

func strMapStr(m map[string]any, k string) string {
	if m == nil {
		return ""
	}
	s, _ := m[k].(string)
	return strings.TrimSpace(s)
}

func rhObjectArgs(v any) map[string]any {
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

func rhDecodeJSONString(raw string) (string, bool) {
	var s string
	if json.Unmarshal([]byte(raw), &s) == nil {
		return s, true
	}
	return "", false
}

type rhDeclaredTarget struct {
	name    string
	cwd     string
	paths   []string
	encoded string
}

func rhFastPath(raw string) (string, bool) {
	value := strings.TrimSpace(raw)
	if len(value) < 7 || !strings.EqualFold(value[:7], "file://") {
		return value, true
	}
	u, err := url.Parse(value)
	if err != nil || !strings.EqualFold(u.Scheme, "file") || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", false
	}
	if u.Host != "" && !(runtime.GOOS == "windows" && strings.EqualFold(u.Host, "localhost")) {
		return "", false
	}
	esc := strings.ToLower(u.EscapedPath())
	if strings.Contains(esc, "%2f") || strings.Contains(esc, "%5c") {
		return "", false
	}
	p := u.Path
	if runtime.GOOS == "windows" && len(p) >= 3 && p[0] == '/' &&
		((p[1] >= 'A' && p[1] <= 'Z') || (p[1] >= 'a' && p[1] <= 'z')) && p[2] == ':' {
		p = p[1:]
	}
	if p == "" || strings.ContainsRune(p, 0) {
		return "", false
	}
	return filepath.FromSlash(p), true
}

func rhSliceArg(v any) []any {
	if v == nil {
		return nil
	}
	if arr, ok := v.([]any); ok {
		return arr
	}
	if s, ok := v.(string); ok {
		trimmed := strings.TrimSpace(s)
		if strings.HasPrefix(trimmed, "[") {
			var arr []any
			if json.Unmarshal([]byte(trimmed), &arr) == nil {
				return arr
			}
			return nil
		}
		return []any{s}
	}
	return []any{v}
}

func rhDeclaredTargets(call map[string]any) *rhDeclaredTarget {
	name := rhNormalizeCallName(call)
	args := rhObjectArgs(call["args"])
	if args == nil {
		args = rhObjectArgs(call["arguments"])
	}
	if args == nil {
		args = rhObjectArgs(call["input"])
	}
	if args == nil {
		if fn, ok := call["function"].(map[string]any); ok {
			args = rhObjectArgs(fn["arguments"])
		}
	}
	if name == "call_mcp_tool" {
		name = rhStripDefaultAPI(firstNonEmptyRH(strMapStr(args, "ToolName"), strMapStr(args, "toolName")))
		if inner := rhObjectArgs(args["Arguments"]); inner != nil {
			args = inner
		} else if inner := rhObjectArgs(args["arguments"]); inner != nil {
			args = inner
		}
	}
	if rhIsNativeReadName(name) {
		var raw string
		for _, k := range []string{"Path", "AbsolutePath", "path", "filePath", "absolutePath", "file_path"} {
			if s, ok := args[k].(string); ok && strings.TrimSpace(s) != "" {
				raw = s
				break
			}
		}
		if raw == "" {
			return nil
		}
		var encoded string
		file := raw
		if strings.HasPrefix(raw, `"`) {
			encoded = raw
			decoded, ok := rhDecodeJSONString(raw)
			if !ok || strings.HasPrefix(decoded, `"`) {
				return nil
			}
			file = decoded
		}
		return &rhDeclaredTarget{
			name:    name,
			cwd:     strMapStr(args, "cwd"),
			paths:   []string{file},
			encoded: encoded,
		}
	}
	if !rhIsFastReadName(name) {
		return nil
	}
	var paths []string
	for _, it := range rhSliceArg(args["lineRanges"]) {
		if s, ok := it.(string); ok {
			if m := reRHLineRange.FindStringSubmatch(s); len(m) == 2 {
				if fp, fpOk := rhFastPath(m[1]); fpOk {
					paths = append(paths, fp)
				} else {
					paths = append(paths, "")
				}
			} else {
				paths = append(paths, "")
			}
		} else {
			paths = append(paths, "")
		}
	}
	for _, it := range rhSliceArg(args["outlines"]) {
		if s, ok := it.(string); ok && strings.TrimSpace(s) != "" {
			if fp, fpOk := rhFastPath(s); fpOk {
				paths = append(paths, fp)
			} else {
				paths = append(paths, "")
			}
		} else {
			paths = append(paths, "")
		}
	}
	for _, it := range rhSliceArg(args["slices"]) {
		if sm, ok := it.(map[string]any); ok {
			rawP := strMapStr(sm, "path")
			if fp, fpOk := rhFastPath(rawP); fpOk {
				paths = append(paths, fp)
			} else {
				paths = append(paths, "")
			}
		} else {
			paths = append(paths, "")
		}
	}
	if len(paths) == 0 {
		return nil
	}
	rawCwd := strMapStr(args, "cwd")
	cwd := rawCwd
	if rawCwd != "" {
		var ok bool
		cwd, ok = rhFastPath(rawCwd)
		if !ok || cwd == "" {
			return nil
		}
	}
	return &rhDeclaredTarget{
		name:  "read_slices",
		cwd:   cwd,
		paths: paths,
	}
}

func firstNonEmptyRH(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func rhExtractText(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case []any:
		var parts []string
		for _, item := range x {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			if t, _ := m["type"].(string); t != "text" {
				continue
			}
			if s, ok := m["text"].(string); ok {
				parts = append(parts, s)
			}
		}
		return strings.Join(parts, "\n")
	case map[string]any:
		if t, hasType := x["type"].(string); hasType && t != "text" {
			return ""
		}
		if s, ok := x["text"].(string); ok && s != "" {
			return s
		}
	}
	return ""
}

func rhCallID(call map[string]any) (string, bool) {
	for _, k := range []string{"id", "tool_call_id", "toolCallId", "call_id"} {
		if v := call[k]; v != nil {
			if s := strings.TrimSpace(fmt.Sprint(v)); s != "" && s != "<nil>" {
				return s, true
			}
		}
	}
	return "", false
}

func rhResultID(step map[string]any) (string, bool) {
	for _, k := range []string{"tool_call_id", "call_id", "toolCallId", "id"} {
		if v := step[k]; v != nil {
			if s := strings.TrimSpace(fmt.Sprint(v)); s != "" && s != "<nil>" {
				return s, true
			}
		}
	}
	return "", false
}

func rhStepIndex(step map[string]any) (int, bool) {
	for _, k := range []string{"step_index", "stepIndex", "step_idx", "stepIdx"} {
		if raw, ok := step[k]; ok && raw != nil {
			switch v := raw.(type) {
			case float64:
				return int(v), true
			case int:
				return v, true
			case json.Number:
				if n, err := v.Int64(); err == nil {
					return int(n), true
				}
			}
		}
	}
	return 0, false
}

func rhStepTimeMs(step map[string]any) (int64, bool) {
	for _, k := range []string{"created_at", "createdAt", "timestamp"} {
		if s := strMapStr(step, k); s != "" {
			if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
				return t.UnixMilli(), true
			}
			if t, err := time.Parse(time.RFC3339, s); err == nil {
				return t.UnixMilli(), true
			}
		}
	}
	return 0, false
}

func rhOwnedStep(step map[string]any, convID string) bool {
	if step == nil {
		return false
	}
	for _, k := range []string{"subagent", "is_subagent", "isSubagent", "isSidechain"} {
		if b, ok := step[k].(bool); ok && b {
			return false
		}
	}
	if strMapStr(step, "subagent_id") != "" || strMapStr(step, "subagentId") != "" {
		return false
	}
	src := strings.ToUpper(strMapStr(step, "source"))
	role := strings.ToLower(strMapStr(step, "role"))
	if src == "SUBAGENT" || src == "SUB_AGENT" || role == "subagent" || role == "sub_agent" {
		return false
	}
	for _, k := range []string{"agent_name", "agent"} {
		name := strings.ToLower(strMapStr(step, k))
		if name != "" && name != "primary" && name != "main" && name != "antigravity" && name != "default" {
			return false
		}
	}
	if convID != "" {
		for _, k := range []string{"conversation_id", "conversationId", "session_id", "sessionId"} {
			if s := strMapStr(step, k); s != "" && s != convID {
				return false
			}
		}
	}
	return true
}

func rhFailedStep(step map[string]any) bool {
	if step == nil {
		return false
	}
	for _, k := range []string{
		"error", "isError", "is_error", "failed", "aborted", "cancelled", "canceled",
		"is_interrupt", "isCancelled", "isCanceled", "is_cancelled", "is_canceled",
		"rejected", "denied", "interrupted",
	} {
		if b, ok := step[k].(bool); ok && b {
			return true
		}
		if k == "error" {
			if s, ok := step[k].(string); ok && strings.TrimSpace(s) != "" {
				return true
			}
			if m, ok := step[k].(map[string]any); ok && len(m) > 0 {
				return true
			}
		}
	}
	if b, ok := step["success"].(bool); ok && !b {
		return true
	}
	for _, k := range []string{"status", "stop_reason", "state", "outcome", "reason", "code"} {
		if st := strMapStr(step, k); st != "" && reRHFailedStatus.MatchString(st) {
			return true
		}
	}
	if ec, ok := step["exit_code"].(float64); ok && ec != 0 {
		return true
	}
	if ec, ok := step["exitCode"].(float64); ok && ec != 0 {
		return true
	}
	return false
}

func rhFailedDelivery(step map[string]any) bool {
	if rhFailedStep(step) {
		return true
	}
	for _, k := range []string{"result", "content", "toolResult", "tool_result", "toolResponse", "tool_response"} {
		if m, ok := step[k].(map[string]any); ok && rhFailedStep(m) {
			return true
		}
	}
	return false
}

func rhIsNativeReadReply(step map[string]any) bool {
	if strings.ToUpper(strMapStr(step, "type")) != "GENERIC" ||
		strings.ToUpper(strMapStr(step, "source")) != "MODEL" ||
		strings.ToUpper(strMapStr(step, "status")) != "DONE" {
		return false
	}
	content, ok := step["content"].(string)
	if !ok {
		return false
	}
	m := reNativeReadHeader.FindStringSubmatch(content)
	if len(m) != 10 {
		return false
	}
	startStr, endStr, totalStr := m[3], m[4], m[5]
	if startStr == "" {
		startStr, endStr, totalStr = m[6], m[7], m[8]
	}
	firstStr := m[9]
	if startStr == "" || startStr != firstStr {
		return false
	}
	start, e1 := strconv.Atoi(startStr)
	end, e2 := strconv.Atoi(endStr)
	total, e3 := strconv.Atoi(totalStr)
	return e1 == nil && e2 == nil && e3 == nil && start > 0 && start <= end && end <= total
}

func rhHasUnsafeRawPath(raw string) bool {
	if raw == "" || strings.HasPrefix(raw, "~") || strings.HasPrefix(raw, "//") || strings.HasPrefix(raw, `\\`) {
		return true
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] < 0x20 {
			return true
		}
	}
	for _, seg := range strings.FieldsFunc(raw, func(r rune) bool { return r == '/' || r == '\\' }) {
		if seg == ".." {
			return true
		}
	}
	return false
}

func rhIsSymlinkOrJunction(p string) bool {
	fi, err := os.Lstat(p)
	if err == nil {
		return fi.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 || rhIsReparsePoint(p)
	}
	if !errors.Is(err, os.ErrNotExist) {
		return true
	}
	return rhIsReparsePoint(p)
}

func rhHasSymlinkAncestor(root pathutil.Abs, abs pathutil.Abs) bool {
	cur := string(abs)
	cleanRoot := filepath.Clean(string(root))
	for {
		rel, err := filepath.Rel(cleanRoot, cur)
		if err != nil || rel == "." || rel == "" {
			break
		}
		if rhIsSymlinkOrJunction(cur) {
			return true
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return false
}

func rhVisibleTargets(paths []string, cwd string, ig *ignore.Matcher) []string {
	if len(paths) == 0 || cwd == "" {
		return nil
	}
	logicalRoot, err := pathutil.Resolve("", cwd)
	if err != nil {
		return nil
	}
	realRoot, realRootErr := pathutil.Real(logicalRoot)
	seen := make(map[string]bool, len(paths))
	var out []string
	for _, raw := range paths {
		tr := strings.TrimSpace(raw)
		if rhHasUnsafeRawPath(tr) {
			return nil
		}
		if sens, _ := security.DetectSensitiveFile(tr); sens {
			return nil
		}
		abs, err := pathutil.Resolve(string(logicalRoot), tr)
		if err != nil {
			return nil
		}
		if !pathutil.Contains(logicalRoot, abs) {
			return nil
		}
		if rhHasSymlinkAncestor(logicalRoot, abs) {
			return nil
		}
		if realP, err := pathutil.Real(abs); err == nil {
			if realRootErr != nil || !pathutil.Contains(realRoot, realP) {
				return nil
			}
		} else if realRootErr == nil && !rhIsSymlinkOrJunction(string(logicalRoot)) {
			if !errors.Is(err, os.ErrNotExist) {
				return nil
			}
			if _, lerr := os.Lstat(string(abs)); lerr == nil || !errors.Is(lerr, os.ErrNotExist) {
				return nil
			}
		}
		rel, err := filepath.Rel(string(logicalRoot), string(abs))
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || strings.HasPrefix(rel, "../") {
			return nil
		}
		relPosix := filepath.ToSlash(rel)
		if relPosix == "." || relPosix == "" {
			return nil
		}
		if reRHDotSecretDir.MatchString(relPosix) {
			return nil
		}
		if sens, _ := security.DetectSensitiveFile(string(abs)); sens {
			return nil
		}
		if ig != nil && ig.Ignored(relPosix, false) {
			return nil
		}
		if !seen[relPosix] {
			seen[relPosix] = true
			out = append(out, relPosix)
		}
	}
	return out
}

func rhSameCwd(cwd, candidate string) bool {
	if strings.TrimSpace(candidate) == "" {
		return true
	}
	absCand, err := pathutil.Resolve("", candidate)
	if err != nil {
		return false
	}
	absCwd, err := pathutil.Resolve("", cwd)
	if err != nil {
		return false
	}
	return pathutil.Key(absCand) == pathutil.Key(absCwd)
}

func rhResultEnvelope(step map[string]any) map[string]any {
	for _, k := range []string{"tool_result", "toolResult", "result"} {
		if m, ok := step[k].(map[string]any); ok {
			return m
		}
	}
	return nil
}

func rhLaunchedChild(call, result map[string]any, convID string) (string, map[string]any, bool) {
	name := rhNormalizeCallName(call)
	if name != "invoke_subagent" {
		return "", nil, false
	}
	cid, hasCID := rhCallID(call)
	rid, hasRID := rhResultID(result)
	if !hasCID || !hasRID || cid != rid {
		return "", nil, false
	}
	if resToolName := strMapStr(result, "tool_name"); resToolName != "" {
		stripped := rhStripDefaultAPI(resToolName)
		if resToolName != strMapStr(call, "name") && stripped != "invoke_subagent" {
			return "", nil, false
		}
	}
	env := rhResultEnvelope(result)
	if env == nil {
		return "", nil, false
	}
	child := firstNonEmptyRH(strMapStr(env, "conversationId"), strMapStr(env, "conversation_id"))
	if child == "" || child != strings.TrimSpace(child) || !reRHSubagentChildID.MatchString(child) ||
		reRHReservedChildID.MatchString(child) || child == convID {
		return "", nil, false
	}
	if rhFailedStep(call) || rhFailedStep(result) || rhFailedStep(env) {
		return "", nil, false
	}
	if parent := firstNonEmptyRH(strMapStr(env, "parentConversationId"), strMapStr(env, "parent_conversation_id")); parent != "" && parent != convID {
		return "", nil, false
	}
	return child, env, true
}

func rhHostDelivery(step map[string]any, convID string) (child, summary string, ok bool) {
	if step == nil {
		return "", "", false
	}
	tUpper := strings.TrimPrefix(strings.ToUpper(strMapStr(step, "type")), "CORTEX_STEP_TYPE_")
	if tUpper != "SYSTEM_MESSAGE" || strings.ToUpper(strMapStr(step, "source")) != "SYSTEM" ||
		rhFailedStep(step) || !rhOwnedStep(step, convID) {
		return "", "", false
	}
	raw, isStr := step["content"].(string)
	if !isStr {
		return "", "", false
	}
	text := strings.TrimSpace(raw)
	if strings.HasPrefix(text, "The following is a <SYSTEM_MESSAGE> not actually sent by the user.") {
		nl := strings.IndexByte(text, '\n')
		if nl < 0 {
			return "", "", false
		}
		text = strings.TrimSpace(text[nl+1:])
	}
	if strings.HasPrefix(text, "<SYSTEM_MESSAGE>") {
		if !strings.HasSuffix(text, "</SYSTEM_MESSAGE>") {
			return "", "", false
		}
		text = strings.TrimSpace(text[len("<SYSTEM_MESSAGE>") : len(text)-len("</SYSTEM_MESSAGE>")])
	}
	m := reRHDeliveryHeader.FindStringSubmatch(text)
	if len(m) != 4 {
		return "", "", false
	}
	if _, err := time.Parse(time.RFC3339Nano, m[1]); err != nil {
		return "", "", false
	}
	if reRHCatEnvelope.MatchString(m[3]) {
		return "", "", false
	}
	return m[2], m[3], true
}

func rhDeliveredReport(call, result map[string]any, convID string, message map[string]any) (*rhTarget, string, bool) {
	child, env, ok := rhLaunchedChild(call, result, convID)
	if !ok {
		return nil, "", false
	}
	cid, _ := rhCallID(call)
	if message != nil {
		dChild, dSummary, dOk := rhHostDelivery(message, convID)
		if !dOk || dChild != child {
			return nil, "", false
		}
		return &rhTarget{name: "subagent report", child: child, call: cid}, dSummary, true
	}
	summary := strMapStr(env, "summary")
	if strings.TrimSpace(summary) == "" {
		return nil, "", false
	}
	shown, hasShown := result["content"]
	if !hasShown || shown == nil {
		shown, hasShown = result["text"]
	}
	tUpper := strings.TrimPrefix(strings.ToUpper(strMapStr(result, "type")), "CORTEX_STEP_TYPE_")
	if (!hasShown || shown == nil) && tUpper != "TOOL_RESULT" {
		return nil, "", false
	}
	if hasShown && shown != nil {
		if !strings.Contains(rhExtractText(shown), summary) {
			return nil, "", false
		}
	}
	return &rhTarget{name: "subagent report", child: child, call: cid}, summary, true
}

func rhVisibleCall(planner, call, result map[string]any, cwd string, ig *ignore.Matcher, convID string, message map[string]any) (*rhTarget, string) {
	if rhFailedStep(planner) || rhFailedStep(call) || rhFailedStep(result) {
		return nil, ""
	}
	if !rhSameCwd(cwd, strMapStr(planner, "cwd")) || !rhSameCwd(cwd, strMapStr(result, "cwd")) ||
		(message != nil && !rhSameCwd(cwd, strMapStr(message, "cwd"))) {
		return nil, ""
	}
	if report, summary, ok := rhDeliveredReport(call, result, convID, message); ok {
		report.relative = strMapStr(planner, "cwd") == "" && strMapStr(result, "cwd") == "" && (message == nil || strMapStr(message, "cwd") == "")
		return report, summary
	}
	if message != nil {
		return nil, ""
	}
	dt := rhDeclaredTargets(call)
	if dt == nil {
		return nil, ""
	}
	if !rhSameCwd(cwd, dt.cwd) {
		return nil, ""
	}
	paths := rhVisibleTargets(dt.paths, cwd, ig)
	if len(paths) == 0 {
		return nil, ""
	}
	var encID []string
	if dt.encoded != "" {
		if resolvedEnc, err := pathutil.Resolve(cwd, dt.encoded); err == nil {
			if rel, rErr := filepath.Rel(cwd, string(resolvedEnc)); rErr == nil {
				encID = []string{filepath.ToSlash(rel)}
			}
		}
	}
	isRel := dt.cwd == "" && strMapStr(planner, "cwd") == "" && strMapStr(result, "cwd") == ""
	if isRel {
		anyRel := false
		for _, p := range dt.paths {
			if !filepath.IsAbs(p) {
				anyRel = true
				break
			}
		}
		isRel = anyRel
	}
	return &rhTarget{
		name:     dt.name,
		paths:    paths,
		identity: encID,
		relative: isRel,
	}, ""
}

func rhGroupTarget(planner, result map[string]any, cwd string, ig *ignore.Matcher) *rhTarget {
	if !rhIsNativeReadReply(result) || rhFailedStep(planner) || rhFailedStep(result) {
		return nil
	}
	if _, hasID := rhResultID(result); hasID {
		return nil
	}
	if strMapStr(result, "file_path") != "" {
		return nil
	}
	if tn := rhStripDefaultAPI(strMapStr(result, "tool_name")); tn != "" && !rhIsNativeReadName(tn) {
		return nil
	}
	if !rhSameCwd(cwd, strMapStr(result, "cwd")) {
		return nil
	}
	calls, _ := planner["tool_calls"].([]any)
	if len(calls) < 2 {
		return nil
	}
	var allPaths []string
	anyRel := false
	for _, cRaw := range calls {
		cm, _ := cRaw.(map[string]any)
		if cm == nil {
			return nil
		}
		if !rhIsNativeReadName(rhNormalizeCallName(cm)) {
			return nil
		}
		if _, hasID := rhCallID(cm); hasID {
			return nil
		}
		t, _ := rhVisibleCall(planner, cm, map[string]any{}, cwd, ig, "", nil)
		if t == nil {
			return nil
		}
		allPaths = append(allPaths, t.paths...)
		if t.relative {
			anyRel = true
		}
	}
	return &rhTarget{
		name:     "parallel native read",
		paths:    allPaths,
		relative: anyRel,
		grouped:  true,
	}
}

func rhSplitSliceSections(text string) []string {
	var sections []string
	lines := strings.Split(text, "\n")
	var cur []string
	for _, line := range lines {
		if strings.HasPrefix(line, "## Slice: ") || strings.HasPrefix(line, "## Outline: ") {
			if len(cur) > 0 {
				sections = append(sections, strings.Join(cur, "\n"))
				cur = nil
			}
		}
		cur = append(cur, line)
	}
	if len(cur) > 0 {
		sections = append(sections, strings.Join(cur, "\n"))
	}
	return sections
}

func rhDeliveredBody(step map[string]any, target *rhTarget, cwd string) string {
	if rhFailedDelivery(step) {
		return ""
	}
	txt := firstNonEmptyRH(rhExtractText(step["content"]), rhExtractText(step["text"]))
	if txt == "" {
		if resMap, ok := step["result"].(map[string]any); ok {
			txt = rhExtractText(resMap["content"])
		}
	}
	if strings.TrimSpace(txt) == "" {
		return ""
	}
	if target != nil {
		for _, k := range []string{"file_path", "filePath", "absolutePath"} {
			if named := strMapStr(step, k); named != "" {
				absNamed, err := pathutil.Resolve(cwd, named)
				if err != nil {
					return ""
				}
				matched := false
				for _, exp := range target.paths {
					if absExp, eErr := pathutil.Resolve(cwd, exp); eErr == nil && pathutil.Key(absExp) == pathutil.Key(absNamed) {
						matched = true
						break
					}
				}
				if !matched {
					return ""
				}
			}
		}
		if target.name == "read_slices" {
			sections := rhSplitSliceSections(strings.ReplaceAll(txt, "\r\n", "\n"))
			var successful []string
			var okPaths []string
			seenPath := make(map[string]bool)
			for _, sec := range sections {
				head := reRHSliceSection.FindStringSubmatch(sec)
				if len(head) < 2 {
					continue
				}
				if reRHSliceError.MatchString(sec) && !reRHSliceNumbered.MatchString(sec) {
					continue
				}
				shownAbs, err := pathutil.Resolve(cwd, head[1])
				if err != nil {
					return ""
				}
				var matchedExp string
				for _, exp := range target.paths {
					if expAbs, eErr := pathutil.Resolve(cwd, exp); eErr == nil && pathutil.Key(expAbs) == pathutil.Key(shownAbs) {
						matchedExp = exp
						break
					}
				}
				if matchedExp == "" {
					return ""
				}
				if !seenPath[matchedExp] {
					seenPath[matchedExp] = true
					okPaths = append(okPaths, matchedExp)
				}
				successful = append(successful, strings.TrimRight(sec, "\r\n\t "))
			}
			if len(successful) == 0 {
				return ""
			}
			target.paths = okPaths
			if len(successful) != len(sections) {
				txt = strings.Join(successful, "\n\n")
			}
		} else {
			if reRHFailedNative.MatchString(txt) {
				return ""
			}
		}
	}
	pf := security.NewPEMStreamFilter()
	cleaned := string(pf.Write([]byte(txt))) + string(pf.Flush())
	redacted, _ := security.Redact(cleaned)
	return redacted
}

type rhBatch struct {
	plannerOffset int64
	plannerLen    int
	plannerRaw    []byte
	planner       map[string]any
	calls         []map[string]any
	pending       map[int]bool
	grouped       bool
	requireID     bool
	receipts      []*rhPair
	stepsSeen     map[int]bool
}

func newRHBatch(offset int64, raw []byte, planner map[string]any) *rhBatch {
	rawCalls, _ := planner["tool_calls"].([]any)
	if len(rawCalls) == 0 {
		return nil
	}
	calls := make([]map[string]any, 0, len(rawCalls))
	allUnidentifiedNative := len(rawCalls) > 1
	pending := make(map[int]bool, len(rawCalls))
	for i, c := range rawCalls {
		cm, _ := c.(map[string]any)
		if cm == nil {
			return nil
		}
		calls = append(calls, cm)
		pending[i] = true
		if _, hasID := rhCallID(cm); hasID || !rhIsNativeReadName(rhNormalizeCallName(cm)) {
			allUnidentifiedNative = false
		}
	}
	return &rhBatch{
		plannerOffset: offset,
		plannerLen:    len(raw),
		plannerRaw:    raw,
		planner:       planner,
		calls:         calls,
		pending:       pending,
		grouped:       allUnidentifiedNative,
		stepsSeen:     make(map[int]bool),
	}
}

func rhHasControlOrBackslash(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == '\\' {
			return true
		}
	}
	return false
}

func rhAnonymousFastCall(step map[string]any, calls []map[string]any, cwd string) int {
	typedFast := rhIsFastReadName(rhStripDefaultAPI(strMapStr(step, "tool_name")))
	stType := strings.TrimPrefix(strings.ToUpper(strMapStr(step, "type")), "CORTEX_STEP_TYPE_")
	if !typedFast && stType != "TOOL_RESULT" {
		return -1
	}
	targets := make([]*rhDeclaredTarget, len(calls))
	for i, c := range calls {
		targets[i] = rhDeclaredTargets(c)
		if !typedFast && (targets[i] == nil || targets[i].name != "read_slices") {
			return -1
		}
	}
	var resContent any
	if resMap, ok := step["result"].(map[string]any); ok {
		resContent = resMap["content"]
	}
	text := firstNonEmptyRH(rhExtractText(step["content"]), rhExtractText(resContent), rhExtractText(step["text"]))
	if !strings.HasPrefix(text, "## ") {
		return -1
	}
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	reported := make(map[string]bool)
	for i := 0; i < len(lines); i++ {
		if i > 0 && !strings.HasPrefix(lines[i], "## Slice:") && !strings.HasPrefix(lines[i], "## Outline:") {
			continue
		}
		errorHead := reRHErrorLineHead.FindStringSubmatch(lines[i])
		errorSection := errorHead != nil && i+1 < len(lines) && strings.HasPrefix(lines[i+1], "ERROR:")
		head := errorHead
		if !errorSection {
			head = reRHSliceLineHead.FindStringSubmatch(lines[i])
		}
		if head == nil {
			return -1
		}
		shown := head[2]
		if rhHasControlOrBackslash(shown) || filepath.IsAbs(shown) || (len(shown) >= 2 && shown[1] == ':') {
			return -1
		}
		for _, part := range strings.Split(shown, "/") {
			if part == "" || part == "." || part == ".." {
				return -1
			}
		}
		if !errorSection && head[1] == "Slice" {
			if i+2 >= len(lines) {
				return -1
			}
			rng := reRHRangeHeader.FindStringSubmatch(lines[i+1])
			first := reRHNumberedFirst.FindStringSubmatch(lines[i+2])
			if rng == nil || first == nil || first[1] != rng[1] || rng[3] != head[3] {
				return -1
			}
		}
		resolved, err := pathutil.Resolve(cwd, shown)
		if err != nil {
			return -1
		}
		reported[pathutil.Key(resolved)] = true
	}
	if len(reported) == 0 {
		return -1
	}
	match := -1
	for i, target := range targets {
		if target == nil || target.name != "read_slices" || len(target.paths) == 0 {
			continue
		}
		declared := make(map[string]bool, len(target.paths))
		valid := true
		for _, p := range target.paths {
			if p == "" {
				valid = false
				break
			}
			resolved, err := pathutil.Resolve(cwd, p)
			if err != nil {
				valid = false
				break
			}
			declared[pathutil.Key(resolved)] = true
		}
		if !valid {
			continue
		}
		allReported := true
		for rp := range reported {
			if !declared[rp] {
				allReported = false
				break
			}
		}
		if !allReported {
			continue
		}
		if match != -1 || len(declared) != len(reported) {
			return -1
		}
		match = i
	}
	return match
}

func rhUniqueCallIndex(calls []map[string]any, id string) (idx int, unique bool, exists bool) {
	first := -1
	for i, c := range calls {
		if c == nil {
			continue
		}
		if cid, ok := rhCallID(c); ok && cid == id {
			if first >= 0 {
				return 0, false, true
			}
			first = i
		}
	}
	if first < 0 {
		return 0, false, false
	}
	return first, true, true
}

func rhMatchReply(b *rhBatch, step map[string]any, cwd string) (idx int, matched bool, clearBatch bool) {
	rid, hasID := rhResultID(step)
	if b.requireID && !hasID {
		return 0, false, false
	}
	if b.grouped {
		if sIdx, ok := rhStepIndex(step); ok {
			if b.stepsSeen[sIdx] {
				return 0, false, true
			}
			b.stepsSeen[sIdx] = true
		}
		return groupBatchIndex, true, false
	}
	if hasID {
		i, unique, exists := rhUniqueCallIndex(b.calls, rid)
		if !exists {
			return 0, false, true
		}
		if !unique || !b.pending[i] {
			return 0, false, false
		}
		return i, true, false
	}
	if len(b.calls) > 1 {
		if i := rhAnonymousFastCall(step, b.calls, cwd); i >= 0 && b.pending[i] {
			return i, true, false
		}
		return 0, false, false
	}
	stType := strings.ToUpper(strMapStr(step, "type"))
	typed := stType == "TOOL_RESULT" || strMapStr(step, "tool_name") != "" || (rhIsNativeReadName(rhNormalizeCallName(b.calls[0])) && rhIsNativeReadReply(step))
	if _, hasCallID := rhCallID(b.calls[0]); !hasCallID && typed {
		return 0, true, false
	}
	return 0, false, true
}

func buildReadReceipt(planner map[string]any, callIdx int, result map[string]any, convID, wsKey, cwd string, ig *ignore.Matcher, message map[string]any) *rhReceipt {
	var target *rhTarget
	var reportSummary string
	if callIdx == groupBatchIndex {
		target = rhGroupTarget(planner, result, cwd, ig)
	} else if callIdx >= 0 {
		calls, _ := planner["tool_calls"].([]any)
		if callIdx < len(calls) {
			if cm, _ := calls[callIdx].(map[string]any); cm != nil {
				target, reportSummary = rhVisibleCall(planner, cm, result, cwd, ig, convID, message)
			}
		}
	}
	if target == nil {
		return nil
	}
	var body string
	if target.child != "" {
		pf := security.NewPEMStreamFilter()
		cleaned := string(pf.Write([]byte(reportSummary))) + string(pf.Flush())
		body, _ = security.Redact(cleaned)
		if strings.TrimSpace(body) == "" {
			return nil
		}
	} else {
		body = rhDeliveredBody(result, target, cwd)
		if body == "" {
			return nil
		}
	}
	anchorStep := result
	if message != nil {
		anchorStep = message
	}
	var timePtr *int64
	if t, ok := rhStepTimeMs(anchorStep); ok {
		timePtr = &t
	}
	var stepPtr *int
	if s, ok := rhStepIndex(anchorStep); ok {
		stepPtr = &s
	}

	type rhSubagentOrigin struct {
		Child string `json:"child"`
		Call  string `json:"call"`
	}
	origin := any(target.paths)
	if len(target.identity) > 0 {
		origin = target.identity
	} else if target.child != "" {
		origin = rhSubagentOrigin{Child: target.child, Call: target.call}
	}
	base := rhSourceID([]any{convID, wsKey, origin, body})

	var read *rhReadAnchor
	if target.child == "" {
		var anchor []any
		var callIDStr string
		if callIdx >= 0 {
			calls, _ := planner["tool_calls"].([]any)
			if callIdx < len(calls) {
				if cm, _ := calls[callIdx].(map[string]any); cm != nil {
					if cid, ok := rhCallID(cm); ok {
						callIDStr = cid
					}
				}
			}
		}
		if callIDStr == "" {
			if rid, ok := rhResultID(result); ok {
				callIDStr = rid
			}
		}
		switch {
		case callIDStr != "":
			anchor = []any{"call", callIDStr}
		case timePtr != nil:
			anchor = []any{"time", *timePtr}
		case stepPtr != nil:
			anchor = []any{"step", *stepPtr}
		default:
			anchor = []any{"step", nil}
		}

		group := rhDigestJSON([]any{target.name, origin, body, anchor})
		read = &rhReadAnchor{
			group: group,
			time:  timePtr,
			step:  stepPtr,
		}
	}
	return &rhReceipt{
		body:  body,
		paths: target.paths,
		base:  base,
		time:  timePtr,
		step:  stepPtr,
		read:  read,
		name:  target.name,
		child: target.child,
		rel:   target.relative,
		group: target.grouped,
	}
}

func registerRHMirror(mirrors map[string]*rhMirrorEntry, location int, pair *rhPair, rec *rhReceipt, result map[string]any, isCompact bool) {
	if !pair.hasTime || (!rec.group && !rhIsNativeReadName(rec.name)) {
		return
	}
	if pair.step == nil && !rhIsNativeReadReply(result) {
		return
	}
	content, ok := result["content"].(string)
	if !ok {
		return
	}
	var ridVal any
	if rid, ok := rhResultID(result); ok {
		ridVal = rid
	}
	var stepVal any
	if pair.step != nil {
		stepVal = *pair.step
	}
	key := rhDigestJSON([]any{location / 2, pair.timeMs, stepVal, rec.name, rec.paths, ridVal})
	if isCompact {
		gapMatch := reTruncatedGap.FindStringSubmatchIndex(content)
		if pair.step == nil && gapMatch != nil {
			return
		}
		if gapMatch == nil && len(rec.paths) == 0 {
			return
		}
		head := content
		tail := ""
		gapBytes := 0
		if gapMatch != nil {
			head = content[:gapMatch[0]]
			tail = content[gapMatch[1]:]
			gapBytes, _ = strconv.Atoi(content[gapMatch[2]:gapMatch[3]])
		}
		if head == "" || (gapMatch != nil && tail == "") {
			return
		}
		if _, exists := mirrors[key]; exists {
			mirrors[key] = nil
			return
		}
		mirrors[key] = &rhMirrorEntry{
			pair:  pair,
			head:  len(head),
			tail:  len(tail),
			gap:   gapBytes,
			proof: rhSha256Hex([]byte(head), []byte(tail)),
		}
		return
	}

	compact := mirrors[key]
	if compact == nil {
		return
	}
	rawBytes := []byte(content)
	if len(rawBytes) != compact.head+compact.gap+compact.tail {
		return
	}
	if rhSha256Hex(rawBytes[:compact.head], rawBytes[len(rawBytes)-compact.tail:]) != compact.proof {
		return
	}
	if compact.pair.preferred != nil {
		compact.pair.preferred = nil
		mirrors[key] = nil
	} else {
		compact.pair.preferred = pair
	}
}
