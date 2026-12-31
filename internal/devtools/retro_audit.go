package devtools

import (
	"agy-dart/internal/config"
	"agy-dart/internal/identity"
	"agy-dart/internal/lazyre"
	"agy-dart/internal/memorybank"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/security"
	"agy-dart/internal/transcript"
	"agy-dart/internal/utf8cap"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultRetroDays           = 14
	DefaultRetroRecent         = 40
	DefaultRetroMaxBudgetMs    = 2800
	maxRetroTranscriptBytes    = 2 * 1024 * 1024
	MaxRetroSummaryBytes       = 6144
	maxRetroCorrections        = 12
	maxRetroCorrectionItemByte = 140
	maxRetroHotFiles           = 8
	maxRetroRecurringErrors    = 8
	maxRetroAblationCandidates = 4
	maxRetroSkillCandidates    = 3
	retroHighContextThreshold  = 130000
)

var (
	retroPreferredSubpaths = [][]string{
		{".system_generated", "logs", "transcript.jsonl"},
		{".system_generated", "transcript.jsonl"},
		{"transcript.jsonl"},
		{".system_generated", "logs", "transcript_full.jsonl"},
		{".system_generated", "transcript_full.jsonl"},
		{"transcript_full.jsonl"},
	}

	retroSubagentMsgWrapperRE = lazyre.New(`(?i)\[Message\]\s+timestamp=\S+\s+sender=[0-9a-f-]{8,}|<original_task>|<subagent_reminder>|\brunning as a subagent,\s*invoked by a caller agent\b`)
	retroHeadlessWorkerRE     = lazyre.New(`(?i)\bWhen you are done,\s*call the finish tool with your result\.`)
	retroControlCommandRE     = lazyre.New(`(?i)^/(?:compact|clear|reset|help|status|model|exit|quit|new|undo|redo|branch|effort|resume|stop|cancel|continue|keepalive|grill-me|plan|goal|boost|run-workflow|swarm|browser|generative_ui)(?:\s|$)`)
	retroBareSlashCmdRE       = lazyre.New(`(?i)^/[a-z][a-z0-9_-]*$`)

	retroUserCorrectionRE = lazyre.New(`(?i)(?:不对|错了|不要这样|别改|别动|重来|撤回|回滚|为什么又|不是让你|搞错了|停一下|换回)|\b(?:instead|don't|do\s+not|wrong|revert|rollback|undo|not\s+what\s+i|why\s+did\s+you)\b|(?:^|[.!?,;:\s])(?:please\s+)?stop(?:\s+(?:doing|editing|changing|modifying|running|that|this|now|and\b)|[!.,]|$)`)

	retroReadOnlyToolOutputRE = lazyre.New(`^(?:Showing lines \d+-\d+ of \d+|## Query \d+ \[|## Outline:)`)
	retroPassingOrSourceRE    = lazyre.New(`^\s*(?:\d+:\s|[✔✓]\s|ok\s+\d+\b|ℹ\s+(?:tests|suites|pass|fail\s+0|cancelled|skipped|todo|duration_ms)\b)`)
	retroSpecificErrorLineRE  = lazyre.New(`(?m)(?:Encountered error in (?:tool|step) execution|Atomic edit aborted|Partial edit applied|Tool error \(|Verify \[FAIL|## \[FAIL|## \[ERROR|not ok\s+\d+|^\s*(?:FAIL|FAILED)\s+\S|ℹ\s+fail\s+[1-9]\d*\b|AssertionError|TypeError|SyntaxError|ReferenceError|RangeError|ModuleNotFoundError|ImportError|FileNotFoundError|PermissionError|RuntimeError|ValidationError|ZodError|\b(?:ENOENT|EPERM|EBUSY|EACCES)\s*:|Compilation failed|Build failed|error(?:\[E\d{4}\]|\s+(?:TS|CS)\d{4})\s*:|tool call denied|\bError:\s+\S)`)
	retroGenericExitFailRE    = lazyre.New(`(?i)^Command exited with code [1-9]\d*\.?$`)
	retroReadGuardDenialRE    = lazyre.New(`(?i)\[agy-dart protection\]`)
	retroPassResultRE         = lazyre.New(`(?i)\b(?:PASS|passed|0 failed|exit(?:ed with)? code 0)\b`)
	retroSubagentSenderRE     = lazyre.New(`(?i)\[Message\][^\n]*\bsender=`)

	retroSystemPreambleRE   = lazyre.New(`(?i)The following is a <SYSTEM_MESSAGE> not actually sent by the user\.[^\n]*`)
	retroSystemBlockRE      = lazyre.New(`(?is)<SYSTEM_MESSAGE>.*?</SYSTEM_MESSAGE>`)
	retroUserReqBlockRE     = lazyre.New(`(?is)<USER_REQUEST>(.*?)</USER_REQUEST>`)
	retroANSIRE             = lazyre.New(`\x1b\[[0-9;]*[A-Za-z]`)
	retroControlCharsRE     = lazyre.New(`[\r\n\t\x00-\x1f\x7f]+`)
	retroMultiSpaceRE       = lazyre.New(`\s{2,}`)
	retroUncPathRE          = lazyre.New(`^[\\/]{2}`)
	retroWinExtDriveRE      = lazyre.New(`^\\\\\?\\([a-zA-Z]:\\.*)$`)
	retroSnapWorkspaceRE    = lazyre.New(`(?i)\[agy-dart startup snapshot\]\s*Workspace:\s*([^\r\n]+)`)
	retroCmdCwdRE           = lazyre.New(`(?i)Command Working Directory:\s*([^\r\n]+)`)
	retroActiveWorkspacesRE = lazyre.New(`(?i)Active Workspaces:\r?\n((?:\s*-\s+[^\r\n]+\r?\n?)+)`)
	retroListBulletRE       = lazyre.New(`^\s*-\s+(.+)$`)
	retroToolPrefixRE       = lazyre.New(`^(?:default_api:|mcp_[^_]+_|agy-dart_(?:fast|context)[.:/_-])`)

	retroErrPrefixRE     = lazyre.New(`(?i)^Encountered error in (?:tool|step) execution:\s*`)
	retroErrWinPathRE    = lazyre.New(`[A-Za-z]:\\[^\s:'"` + "`" + `<>|]+`)
	retroErrPosixPathRE  = lazyre.New(`(?:^|[\s(])/(?:Users|home|tmp|var|opt|etc|mnt|private)/[^\s:'"` + "`" + `<>|]+`)
	retroErrFileURIRE    = lazyre.New(`(?i)\bfile:///?[^\s)'"` + "`" + `]+`)
	retroErrLineColRE    = lazyre.New(`:\d+(?::\d+)?\b`)
	retroErrParenLocRE   = lazyre.New(`\(\d+,\s*\d+\)`)
	retroErrTimestampRE  = lazyre.New(`\b20\d{2}-\d{2}-\d{2}[T\s]\d{2}:\d{2}:\d{2}(?:\.\d+)?Z?\b`)
	retroErrHexRE        = lazyre.New(`(?i)\b[0-9a-f]{8,}\b`)
	retroErrDurationRE   = lazyre.New(`(?i)\b\d+(?:\.\d+)?\s*(?:ms|sec|s)\b`)
	retroSensitiveHTMLRE = lazyre.New(`(?i)(?:^|/)\.(?:aws|ssh|kube|gnupg)(?:/|$)`)
)

var retroEditToolNames = map[string]struct{}{
	"edit_file":                  {},
	"write_file":                 {},
	"write_to_file":              {},
	"replace_file_content":       {},
	"multi_replace_file_content": {},
	"apply_edits":                {},
}

var retroBatchToolNames = map[string]struct{}{
	"batch_search": {},
	"read_slices":  {},
	"apply_edits":  {},
	"run_checks":   {},
	"ctx_execute":  {},
	"ctx_batch":    {},
}

type RetroAuditOptions struct {
	Days            int
	Recent          int
	Workspace       string
	Format          string
	JSON            bool
	HTMLPath        string
	BrainRoots      []string
	MemoryDir       string
	SafetyStatePath string
	NowMs           int64
	MaxBudgetMs     int
	Env             config.Env
}

type RetroTimeRange struct {
	From string `json:"from"`
	To   string `json:"to"`
}

type RetroProjectArea struct {
	Area     string  `json:"area"`
	Sessions int     `json:"sessions"`
	Pct      float64 `json:"pct"`
}

type RetroModelStat struct {
	Model    string `json:"model"`
	Sessions int    `json:"sessions"`
	Turns    int    `json:"turns"`
}

type RetroOverview struct {
	WindowDays          int                `json:"windowDays"`
	RecentLimit         int                `json:"recentLimit"`
	WorkspaceFilter     *string            `json:"workspaceFilter"`
	SessionsDiscovered  int                `json:"sessionsDiscovered"`
	SessionsScanned     int                `json:"sessionsScanned"`
	SessionsMatched     int                `json:"sessionsMatched"`
	SubagentSessions    int                `json:"subagentSessions"`
	TimeRange           RetroTimeRange     `json:"timeRange"`
	ProjectAreas        []RetroProjectArea `json:"project_areas"`
	Models              []RetroModelStat   `json:"models"`
	AvgCacheHitRate     float64            `json:"avgCacheHitRate"`
	HighContextSessions int                `json:"highContextSessions"`
	HighContextPct      float64            `json:"highContextPct"`
	ElapsedMs           int64              `json:"elapsedMs"`
	BudgetTruncated     bool               `json:"budgetTruncated"`
	SummaryCapped       bool               `json:"summaryCapped"`
}

type RetroHotFile struct {
	Path       string `json:"path"`
	FailCycles int    `json:"failCycles"`
	Edits      int    `json:"edits"`
	Sessions   int    `json:"sessions"`
}

type RetroRecurringError struct {
	Signature string `json:"signature"`
	Count     int    `json:"count"`
	Sessions  int    `json:"sessions"`
}

type RetroCacheBustCause struct {
	Cause string `json:"cause"`
	Count int    `json:"count"`
}

type RetroSafetyReason struct {
	Reason string `json:"reason"`
	Count  int    `json:"count"`
}

type RetroSafetyMonitor struct {
	Available           bool                `json:"available"`
	PrecheckCalls       int                 `json:"precheckCalls,omitempty"`
	HeavyCalls          int                 `json:"heavyCalls,omitempty"`
	RateLimit429Count   int                 `json:"rateLimit429Count,omitempty"`
	FallbackEscalations int                 `json:"fallbackEscalations,omitempty"`
	TopReasons          []RetroSafetyReason `json:"topReasons,omitempty"`
}

type RetroSafetyAndCacheDrags struct {
	LowCacheHitSessions int                   `json:"lowCacheHitSessions"`
	TopCacheBustCauses  []RetroCacheBustCause `json:"topCacheBustCauses"`
	SafetyMonitor       RetroSafetyMonitor    `json:"safetyMonitor"`
}

type RetroFrictionSignals struct {
	HotFiles            []RetroHotFile           `json:"hot_files"`
	UserCorrections     []string                 `json:"user_corrections"`
	RecurringErrors     []RetroRecurringError    `json:"recurring_errors"`
	SafetyAndCacheDrags RetroSafetyAndCacheDrags `json:"safety_and_cache_drags"`
	MemoryPitfalls      []string                 `json:"memory_pitfalls"`
}

type RetroWorkingWell struct {
	Pattern  string `json:"pattern"`
	Sessions int    `json:"sessions"`
	Detail   string `json:"detail"`
}

type RetroRuleCandidateHint struct {
	Source string `json:"source"`
	Signal string `json:"signal"`
	Focus  string `json:"focus"`
}

type RetroAblationCandidate struct {
	Target string `json:"target"`
	Signal string `json:"signal"`
	Action string `json:"action"`
}

type RetroSkillCandidate struct {
	Workflow       string  `json:"workflow"`
	Sessions       int     `json:"sessions"`
	AvgTools       float64 `json:"avgTools"`
	PassedSessions int     `json:"passedSessions"`
	SampleGoal     string  `json:"sampleGoal"`
}

type RetroAuditReport struct {
	OK                 bool                     `json:"ok"`
	Reason             string                   `json:"reason,omitempty"`
	Overview           RetroOverview            `json:"overview"`
	FrictionSignals    RetroFrictionSignals     `json:"friction_signals"`
	WorkingWell        []RetroWorkingWell       `json:"working_well"`
	RuleCandidatesHint []RetroRuleCandidateHint `json:"rule_candidates_hint"`
	AblationCandidates []RetroAblationCandidate `json:"ablation_candidates"`
	SkillCandidates    []RetroSkillCandidate    `json:"skill_candidates"`
}

func roundFloat(val float64, digits int) float64 {
	if math.IsNaN(val) || math.IsInf(val, 0) {
		return 0
	}
	f := math.Pow10(digits)
	return math.Round(val*f) / f
}

func isUNCPath(p string) bool {
	return retroUncPathRE.MatchString(strings.TrimSpace(p))
}

func resolveCanonicalLocal(p string) (string, error) {
	resolved, err := pathutil.Resolve("", p)
	if err != nil {
		return "", err
	}
	real, err := pathutil.Real(resolved)
	if err != nil {
		return "", err
	}
	out := string(real)
	if runtime.GOOS == "windows" {
		if m := retroWinExtDriveRE.FindStringSubmatch(out); m != nil {
			return m[1], nil
		}
	}
	return out, nil
}

func isStrictPathInside(childPath, parentPath string) bool {
	if childPath == "" || parentPath == "" {
		return false
	}
	nc, np := childPath, parentPath
	if runtime.GOOS == "windows" {
		nc = strings.ToLower(nc)
		np = strings.ToLower(np)
	}
	rel, err := filepath.Rel(np, nc)
	if err != nil {
		return false
	}
	return rel != "" && rel != "." && rel != ".." &&
		!strings.HasPrefix(rel, ".."+string(filepath.Separator)) &&
		!strings.HasPrefix(rel, "../") &&
		!filepath.IsAbs(rel)
}

func isPathInsideOrEqual(candidatePath, rootPath string) bool {
	if candidatePath == "" || rootPath == "" {
		return false
	}
	ac, err1 := filepath.Abs(candidatePath)
	ar, err2 := filepath.Abs(rootPath)
	if err1 != nil || err2 != nil {
		return false
	}
	if runtime.GOOS == "windows" {
		ac = strings.ToLower(ac)
		ar = strings.ToLower(ar)
	}
	rel, err := filepath.Rel(ar, ac)
	if err != nil {
		return false
	}
	return rel == "" || rel == "." ||
		(rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !strings.HasPrefix(rel, "../") && !filepath.IsAbs(rel))
}

func redactAndFlatten(val string, maxBytes int) string {
	if val == "" {
		return ""
	}
	if maxBytes <= 0 {
		maxBytes = 140
	}
	redacted, _ := security.Redact(val)
	clean := retroANSIRE.ReplaceAllString(redacted, "")
	clean = retroControlCharsRE.ReplaceAllString(clean, " ")
	clean = strings.TrimSpace(retroMultiSpaceRE.ReplaceAllString(clean, " "))
	if clean == "" {
		return ""
	}
	if len(clean) <= maxBytes {
		return clean
	}
	suffix := ""
	if maxBytes >= 16 {
		suffix = "..."
	}
	capBytes := maxBytes - len(suffix)
	if capBytes < 0 {
		capBytes = 0
	}
	return strings.TrimRight(utf8cap.Truncate(clean, capBytes), " ") + suffix
}

func normalizeRetroDisplayPath(rawPath, workspaceHint string) string {
	s := strings.Trim(strings.TrimSpace(rawPath), `"'`)
	if s == "" {
		return ""
	}
	s, _ = security.Redact(s)
	if workspaceHint != "" && filepath.IsAbs(s) {
		if isPathInsideOrEqual(s, workspaceHint) {
			if rel, err := filepath.Rel(workspaceHint, s); err == nil {
				rel = filepath.ToSlash(rel)
				if rel != "" && !strings.HasPrefix(rel, "..") {
					return utf8cap.Truncate(rel, 96)
				}
			}
		}
	}
	posix := strings.TrimPrefix(filepath.ToSlash(s), "./")
	parts := strings.FieldsFunc(posix, func(r rune) bool { return r == '/' })
	if len(parts) <= 3 {
		return utf8cap.Truncate(posix, 96)
	}
	return utf8cap.Truncate(strings.Join(parts[len(parts)-3:], "/"), 96)
}

func normalizeRetroWorkspaceKey(rawPath string) string {
	trimmed := strings.Trim(strings.TrimSpace(rawPath), `"'`)
	if trimmed == "" || strings.ContainsRune(trimmed, 0) || isUNCPath(trimmed) {
		return ""
	}
	abs, err := filepath.Abs(trimmed)
	if err != nil {
		return ""
	}
	norm := strings.TrimRight(filepath.ToSlash(abs), "/")
	if runtime.GOOS == "windows" {
		return strings.ToLower(norm)
	}
	return norm
}

func shortRetroWorkspaceLabel(rawPath string) string {
	if rawPath == "" {
		return "(unknown)"
	}
	clean, _ := security.Redact(rawPath)
	clean = strings.TrimRight(filepath.ToSlash(clean), "/")
	parts := strings.FieldsFunc(clean, func(r rune) bool { return r == '/' })
	if len(parts) <= 2 {
		return utf8cap.Truncate(clean, 64)
	}
	return utf8cap.Truncate(strings.Join(parts[len(parts)-2:], "/"), 64)
}

func parseMaybeJSONMap(v any) map[string]any {
	if v == nil {
		return map[string]any{}
	}
	switch x := v.(type) {
	case map[string]any:
		return x
	case string:
		var m map[string]any
		if json.Unmarshal([]byte(x), &m) == nil && m != nil {
			return m
		}
	}
	return map[string]any{}
}

func unquoteArg(v any) string {
	s, ok := v.(string)
	if !ok {
		return ""
	}
	s = strings.TrimSpace(s)
	for i := 0; i < 2; i++ {
		if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
			var decoded string
			if json.Unmarshal([]byte(s), &decoded) == nil {
				s = strings.TrimSpace(decoded)
				continue
			}
			s = strings.TrimSpace(s[1 : len(s)-1])
		} else if len(s) >= 2 && s[0] == '\'' && s[len(s)-1] == '\'' {
			s = strings.TrimSpace(s[1 : len(s)-1])
		}
		break
	}
	return s
}

func extractRetroStepText(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case []any:
		var parts []string
		for _, item := range x {
			if t := extractRetroStepText(item); t != "" {
				parts = append(parts, t)
			}
		}
		return strings.Join(parts, "\n")
	case map[string]any:
		for _, key := range []string{"text", "content", "message", "output", "result"} {
			if t := extractRetroStepText(x[key]); t != "" {
				return t
			}
		}
		if items, ok := x["items"]; ok {
			return extractRetroStepText(items)
		}
	}
	return ""
}

type retroToolCall struct {
	bare string
	args map[string]any
}

// Discovery preserves shell quoting and retro accepts looser wrappers.
// Only the inner tool name needs the caller's decoder.
func parseAuditToolCall(call map[string]any, decodeName func(any) string) (string, map[string]any, bool) {
	name, _ := call["name"].(string)
	name = strings.TrimSpace(name)
	var raw any
	if name == "" {
		fn, _ := call["function"].(map[string]any)
		name, _ = fn["name"].(string)
		name = strings.TrimSpace(name)
		if name == "" {
			return "", nil, false
		}
		if v, ok := fn["arguments"]; ok {
			raw = v
		} else {
			raw = fn["args"]
		}
	} else if v, ok := call["args"]; ok {
		raw = v
	} else if v, ok := call["arguments"]; ok {
		raw = v
	} else {
		raw = call["input"]
	}

	args := parseMaybeJSONMap(raw)
	if name == "call_mcp_tool" {
		if inner := decodeName(firstNonNil(args["ToolName"], args["toolName"], args["tool_name"])); inner != "" {
			name = inner
			args = parseMaybeJSONMap(firstNonNil(args["Arguments"], args["arguments"]))
		}
	}
	bare := strings.ToLower(name)
	for {
		prefix := retroToolPrefixRE.FindString(bare)
		if prefix == "" {
			return bare, args, true
		}
		bare = bare[len(prefix):]
	}
}

func extractRetroToolCalls(step map[string]any) []retroToolCall {
	raw, ok := step["tool_calls"].([]any)
	if !ok {
		raw, _ = step["toolCalls"].([]any)
	}
	if len(raw) == 0 {
		return nil
	}
	out := make([]retroToolCall, 0, len(raw))
	for _, item := range raw {
		call, _ := item.(map[string]any)
		bare, args, ok := parseAuditToolCall(call, unquoteArg)
		if !ok {
			continue
		}
		out = append(out, retroToolCall{bare: bare, args: args})
	}
	return out
}

func firstNonNil(vals ...any) any {
	for _, v := range vals {
		if v != nil {
			return v
		}
	}
	return nil
}

func extractEditedPathsFromRetroCall(tc retroToolCall) []string {
	if _, ok := retroEditToolNames[tc.bare]; !ok {
		return nil
	}
	args := tc.args
	if tc.bare == "apply_edits" {
		edits, _ := args["edits"].([]any)
		cwd := unquoteArg(args["cwd"])
		var out []string
		for _, item := range edits {
			m, _ := item.(map[string]any)
			if m == nil {
				continue
			}
			p := unquoteArg(firstNonNil(m["path"], m["Path"]))
			if p == "" {
				continue
			}
			if cwd != "" && !filepath.IsAbs(p) {
				out = append(out, filepath.Join(cwd, p))
			} else {
				out = append(out, p)
			}
		}
		return out
	}
	single := unquoteArg(firstNonNil(
		args["Path"], args["path"], args["TargetFile"], args["targetFile"], args["filePath"], args["AbsolutePath"],
	))
	if single != "" {
		return []string{single}
	}
	return nil
}

func isNonHumanSourceStep(step map[string]any) bool {
	src, ok := step["source"].(map[string]any)
	if !ok || src == nil {
		return false
	}
	if kind, ok := src["kind"].(string); ok && strings.TrimSpace(kind) != "" {
		if !strings.EqualFold(strings.TrimSpace(kind), "user") {
			return true
		}
	}
	if form, ok := src["form"].(string); ok && strings.TrimSpace(form) != "" {
		f := strings.ToLower(strings.TrimSpace(form))
		if f == "notice" || f == "relay" {
			return true
		}
	}
	return false
}

func isSubagentTranscriptStep(step map[string]any) bool {
	if step == nil {
		return false
	}
	for _, key := range []string{"subagent", "is_subagent", "isSubagent"} {
		if b, ok := step[key].(bool); ok && b {
			return true
		}
	}
	for _, key := range []string{"parent_conversation_id", "parentConversationId", "subagent_id", "subagentId"} {
		if s, ok := step[key].(string); ok && strings.TrimSpace(s) != "" {
			return true
		}
	}
	if rawType, ok := step["type"].(string); ok && strings.HasPrefix(strings.ToUpper(strings.TrimSpace(rawType)), "SUBAGENT") {
		return true
	}
	return false
}

// ExtractAuthenticUserInput strictly validates that a transcript step is genuine human USER_INPUT.
func ExtractAuthenticUserInput(step map[string]any) string {
	if step == nil || isNonHumanSourceStep(step) {
		return ""
	}
	rawType := ""
	if s, ok := step["type"].(string); ok {
		rawType = strings.ToUpper(strings.TrimSpace(s))
	}
	rawRole := ""
	if s, ok := step["role"].(string); ok {
		rawRole = strings.ToLower(strings.TrimSpace(s))
	}
	if rawRole != "" && rawRole != "user" {
		return ""
	}
	switch rawType {
	case "PLANNER_RESPONSE", "ASSISTANT", "ASSISTANT_MESSAGE", "SYSTEM_MESSAGE",
		"TOOL_RESULT", "TOOL_CALL", "GENERIC", "RUN_COMMAND", "ERROR_MESSAGE", "CHECKPOINT":
		return ""
	}
	if strings.HasPrefix(rawType, "SUBAGENT") {
		return ""
	}
	if rawType != "" && rawType != "USER_INPUT" && rawType != "USER" && rawType != "USER_MESSAGE" {
		return ""
	}
	if rawType == "" && rawRole != "user" {
		return ""
	}
	if isSubagentTranscriptStep(step) {
		return ""
	}

	rawText := extractRetroStepText(step["user_input"])
	if rawText == "" {
		rawText = extractRetroStepText(step["userInput"])
	}
	if rawText == "" {
		rawText = extractRetroStepText(step["content"])
	}
	if rawText == "" {
		rawText = extractRetroStepText(step["text"])
	}
	if strings.TrimSpace(rawText) == "" {
		return ""
	}
	if retroHeadlessWorkerRE.MatchString(rawText) ||
		transcript.IsKeepalivePrompt(rawText) ||
		retroSubagentMsgWrapperRE.MatchString(rawText) {
		return ""
	}

	withoutSystem := retroSystemPreambleRE.ReplaceAllString(rawText, " ")
	withoutSystem = retroSystemBlockRE.ReplaceAllString(withoutSystem, " ")

	unwrapped := withoutSystem
	if reqMatches := retroUserReqBlockRE.FindAllStringSubmatch(withoutSystem, -1); len(reqMatches) > 0 {
		var parts []string
		for _, m := range reqMatches {
			if len(m) > 1 {
				if t := strings.TrimSpace(m[1]); t != "" {
					parts = append(parts, t)
				}
			}
		}
		unwrapped = strings.Join(parts, "\n")
	}
	trimmed := strings.TrimSpace(unwrapped)
	if trimmed == "" {
		return ""
	}
	if retroHeadlessWorkerRE.MatchString(trimmed) ||
		transcript.IsKeepalivePrompt(trimmed) ||
		retroSubagentMsgWrapperRE.MatchString(trimmed) {
		return ""
	}
	if !strings.ContainsRune(trimmed, '\n') && (retroControlCommandRE.MatchString(trimmed) || retroBareSlashCmdRE.MatchString(trimmed)) {
		return ""
	}
	return trimmed
}

// splitCorrectionClauses splits text on line breaks and sentence delimiters without regex lookbehind.
func splitCorrectionClauses(s string) []string {
	var clauses []string
	var cur strings.Builder
	flush := func() {
		t := strings.TrimSpace(cur.String())
		if t != "" {
			clauses = append(clauses, t)
		}
		cur.Reset()
	}
	for _, r := range s {
		if r == '\r' || r == '\n' {
			flush()
			continue
		}
		cur.WriteRune(r)
		switch r {
		case '。', '！', '？', '!', '?', '.', ';', '；':
			flush()
		}
	}
	flush()
	return clauses
}

func extractCorrectionSnippet(userText string) string {
	if userText == "" || !retroUserCorrectionRE.MatchString(userText) {
		return ""
	}
	hit := userText
	for _, clause := range splitCorrectionClauses(userText) {
		if retroUserCorrectionRE.MatchString(clause) {
			hit = clause
			break
		}
	}
	return redactAndFlatten(hit, maxRetroCorrectionItemByte)
}

func isRetroToolResultOrErrorStep(step map[string]any) bool {
	if step == nil {
		return false
	}
	rawType := ""
	if s, ok := step["type"].(string); ok {
		rawType = strings.ToUpper(strings.TrimSpace(s))
	}
	switch rawType {
	case "USER_INPUT", "USER", "USER_MESSAGE", "PLANNER_RESPONSE", "ASSISTANT", "SYSTEM_MESSAGE":
		return false
	}
	if role, ok := step["role"].(string); ok {
		r := strings.ToLower(strings.TrimSpace(role))
		if r == "user" || r == "assistant" {
			return false
		}
	}
	if rawType == "TOOL_RESULT" || rawType == "GENERIC" || rawType == "RUN_COMMAND" || rawType == "ERROR_MESSAGE" {
		return true
	}
	for _, k := range []string{"tool_result", "output", "error", "exitCode", "exit_code"} {
		if _, exists := step[k]; exists {
			return true
		}
	}
	return false
}

func normalizeRetroErrorSignature(rawLine string) string {
	redacted, _ := security.Redact(rawLine)
	clean := retroANSIRE.ReplaceAllString(redacted, "")
	clean = retroErrPrefixRE.ReplaceAllString(clean, "")
	clean = retroErrWinPathRE.ReplaceAllString(clean, "<PATH>")
	clean = retroErrPosixPathRE.ReplaceAllString(clean, " <PATH>")
	clean = retroErrFileURIRE.ReplaceAllString(clean, "<URI>")
	clean = retroErrLineColRE.ReplaceAllString(clean, ":<N>")
	clean = retroErrParenLocRE.ReplaceAllString(clean, "(<N>)")
	clean = retroErrTimestampRE.ReplaceAllString(clean, "<TS>")
	clean = retroErrHexRE.ReplaceAllString(clean, "<HEX>")
	clean = retroErrDurationRE.ReplaceAllString(clean, "<T>")
	clean = strings.TrimSpace(harnessCollapseWhitespaceRE.ReplaceAllString(clean, " "))
	return strings.TrimSpace(utf8cap.Truncate(clean, 120))
}

func stepExitCode(step map[string]any) (int, bool) {
	for _, k := range []string{"exitCode", "exit_code"} {
		v, ok := step[k]
		if !ok || v == nil {
			continue
		}
		switch x := v.(type) {
		case float64:
			return int(x), true
		case int:
			return x, true
		case json.Number:
			if n, err := x.Int64(); err == nil {
				return int(n), true
			}
		case string:
			if n, err := strconv.Atoi(strings.TrimSpace(x)); err == nil {
				return n, true
			}
		}
	}
	return 0, false
}

type retroStepErrorInfo struct {
	signatures        []string
	isReadGuardDenial bool
}

func extractRetroErrorInfo(step map[string]any) retroStepErrorInfo {
	if !isRetroToolResultOrErrorStep(step) {
		return retroStepErrorInfo{}
	}
	exitCode, _ := stepExitCode(step)
	var parts []string
	if s, ok := step["error"].(string); ok && strings.TrimSpace(s) != "" {
		parts = append(parts, s)
	}
	for _, k := range []string{"tool_result", "output", "content"} {
		if v, exists := step[k]; exists && v != nil {
			if t := extractRetroStepText(v); t != "" {
				parts = append(parts, t)
			}
		}
	}
	combined := strings.TrimSpace(strings.Join(parts, "\n"))
	if combined == "" && exitCode <= 0 {
		return retroStepErrorInfo{}
	}
	if exitCode <= 0 && retroReadOnlyToolOutputRE.MatchString(combined) &&
		!strings.HasPrefix(strings.ToLower(combined), "encountered error") &&
		!strings.HasPrefix(strings.ToLower(combined), "tool call denied") {
		return retroStepErrorInfo{}
	}

	isReadGuard := retroReadGuardDenialRE.MatchString(combined) && exitCode <= 0
	rawLines := splitLinesCRLF(combined)
	var lines []string
	for _, l := range rawLines {
		if t := strings.TrimSpace(l); t != "" {
			lines = append(lines, t)
		}
	}
	primarySig := ""
	genericExitSig := ""
	for _, line := range lines {
		if retroPassingOrSourceRE.MatchString(line) {
			continue
		}
		if retroGenericExitFailRE.MatchString(line) {
			if genericExitSig == "" {
				genericExitSig = normalizeRetroErrorSignature(line)
			}
			continue
		}
		if retroSpecificErrorLineRE.MatchString(line) {
			sig := normalizeRetroErrorSignature(line)
			if len(sig) >= 6 {
				primarySig = sig
				break
			}
		}
	}
	if primarySig != "" {
		return retroStepErrorInfo{signatures: []string{primarySig}, isReadGuardDenial: isReadGuard}
	}
	if genericExitSig != "" {
		return retroStepErrorInfo{signatures: []string{genericExitSig}, isReadGuardDenial: isReadGuard}
	}
	if exitCode > 0 {
		fallback := fmt.Sprintf("exit code %d", exitCode)
		for _, l := range lines {
			if len(l) >= 6 && !retroPassingOrSourceRE.MatchString(l) {
				fallback = l
				break
			}
		}
		if sig := normalizeRetroErrorSignature(fallback); sig != "" {
			return retroStepErrorInfo{signatures: []string{sig}, isReadGuardDenial: isReadGuard}
		}
	}
	return retroStepErrorInfo{}
}

type retroWorkspaceInfo struct {
	primary      string
	explicitRaw  []string
	toolCwdRaw   []string
	touchedPaths []string
}

func retroWorkspaceMatches(wsInfo retroWorkspaceInfo, resolvedWorkspace string) bool {
	for _, paths := range [][]string{wsInfo.explicitRaw, wsInfo.toolCwdRaw, wsInfo.touchedPaths} {
		for _, p := range paths {
			if isPathInsideOrEqual(p, resolvedWorkspace) {
				return true
			}
		}
	}
	return false
}

func inferRetroSessionWorkspaces(steps []map[string]any) retroWorkspaceInfo {
	type weightedWS struct {
		raw    string
		weight int
	}
	explicitCounts := make(map[string]*weightedWS)
	toolCwdCounts := make(map[string]*weightedWS)
	var touchedPaths []string
	seenTouched := make(map[string]struct{})

	bump := func(m map[string]*weightedWS, raw string, weight int) {
		key := normalizeRetroWorkspaceKey(raw)
		if key == "" {
			return
		}
		rec := m[key]
		if rec == nil {
			abs, _ := filepath.Abs(strings.TrimSpace(raw))
			rec = &weightedWS{raw: abs}
			m[key] = rec
		}
		rec.weight += weight
	}
	addTouched := func(raw string) {
		key := normalizeRetroWorkspaceKey(raw)
		if key == "" {
			return
		}
		if _, dup := seenTouched[key]; dup {
			return
		}
		seenTouched[key] = struct{}{}
		abs, _ := filepath.Abs(strings.TrimSpace(raw))
		touchedPaths = append(touchedPaths, abs)
	}

	for _, step := range steps {
		if step == nil {
			continue
		}
		if cwd, ok := step["cwd"].(string); ok && strings.TrimSpace(cwd) != "" {
			bump(explicitCounts, cwd, 5)
		}
		if ws, ok := step["workspace"].(string); ok && strings.TrimSpace(ws) != "" {
			bump(explicitCounts, ws, 6)
		}
		if wps, ok := step["workspacePaths"].([]any); ok {
			for _, wp := range wps {
				if s, ok := wp.(string); ok && strings.TrimSpace(s) != "" {
					bump(explicitCounts, s, 6)
				}
			}
		}
		rawType := ""
		if s, ok := step["type"].(string); ok {
			rawType = strings.ToUpper(strings.TrimSpace(s))
		}
		if rawType == "SYSTEM_MESSAGE" || rawType == "USER_INPUT" {
			txt := extractRetroStepText(firstNonNil(step["content"], step["text"]))
			if m := retroSnapWorkspaceRE.FindStringSubmatch(txt); len(m) > 1 {
				bump(explicitCounts, strings.TrimSpace(m[1]), 8)
			}
			if m := retroCmdCwdRE.FindStringSubmatch(txt); len(m) > 1 {
				bump(explicitCounts, strings.TrimSpace(m[1]), 7)
			}
			if m := retroActiveWorkspacesRE.FindStringSubmatch(txt); len(m) > 1 {
				for _, l := range splitLinesCRLF(m[1]) {
					if bm := retroListBulletRE.FindStringSubmatch(l); len(bm) > 1 {
						bump(explicitCounts, strings.TrimSpace(bm[1]), 7)
					}
				}
			}
		}
		for _, tc := range extractRetroToolCalls(step) {
			cwd := unquoteArg(firstNonNil(tc.args["Cwd"], tc.args["cwd"]))
			if cwd != "" && filepath.IsAbs(cwd) {
				bump(toolCwdCounts, cwd, 4)
				addTouched(cwd)
			}
			for _, ep := range extractEditedPathsFromRetroCall(tc) {
				if filepath.IsAbs(ep) {
					addTouched(ep)
				}
			}
			readPath := unquoteArg(firstNonNil(tc.args["Path"], tc.args["path"], tc.args["AbsolutePath"]))
			if readPath != "" && filepath.IsAbs(readPath) {
				addTouched(readPath)
			}
		}
	}

	rank := func(m map[string]*weightedWS) []string {
		type entry struct {
			key string
			val *weightedWS
		}
		arr := make([]entry, 0, len(m))
		for k, v := range m {
			arr = append(arr, entry{key: k, val: v})
		}
		sort.Slice(arr, func(i, j int) bool {
			if arr[i].val.weight != arr[j].val.weight {
				return arr[i].val.weight > arr[j].val.weight
			}
			return arr[i].key < arr[j].key
		})
		out := make([]string, len(arr))
		for i, e := range arr {
			out[i] = e.val.raw
		}
		return out
	}

	explicitRaw := rank(explicitCounts)
	toolCwdRaw := rank(toolCwdCounts)
	primary := ""
	switch {
	case len(explicitRaw) > 0:
		primary = explicitRaw[0]
	case len(toolCwdRaw) > 0:
		primary = toolCwdRaw[0]
	case len(touchedPaths) > 0:
		primary = filepath.Dir(touchedPaths[0])
	}
	return retroWorkspaceInfo{
		primary:      primary,
		explicitRaw:  explicitRaw,
		toolCwdRaw:   toolCwdRaw,
		touchedPaths: touchedPaths,
	}
}

type retroTranscriptCandidate struct {
	convID   string
	filePath string
	mtimeMs  int64
}

func findSafeTranscriptInConvDirWithSubpaths(realRoot, convID string, preferredSubpaths [][]string) (filePath string, mtimeMs int64, ok bool) {
	if identity.SanitizeConvID(convID) == "" {
		return "", 0, false
	}
	convDir := filepath.Join(realRoot, convID)
	lst, err := os.Lstat(convDir)
	if err != nil || lst.Mode()&os.ModeSymlink != 0 || !lst.IsDir() {
		return "", 0, false
	}
	realConvDir, err := resolveCanonicalLocal(convDir)
	if err != nil || isUNCPath(realConvDir) || !isStrictPathInside(realConvDir, realRoot) {
		return "", 0, false
	}
	for _, segs := range preferredSubpaths {
		cand := filepath.Join(append([]string{realConvDir}, segs...)...)
		clst, cErr := os.Lstat(cand)
		if cErr != nil || clst.Mode()&os.ModeSymlink != 0 || !clst.Mode().IsRegular() || clst.Size() == 0 {
			continue
		}
		realCand, rErr := resolveCanonicalLocal(cand)
		if rErr != nil || isUNCPath(realCand) || !isStrictPathInside(realCand, realConvDir) {
			continue
		}
		st, sErr := os.Stat(realCand)
		if sErr != nil || !st.Mode().IsRegular() || st.Size() == 0 {
			continue
		}
		return realCand, st.ModTime().UnixMilli(), true
	}
	return "", 0, false
}

func auditScanLimits(days, recent, budgetMs int) (int, int, int) {
	if days < 1 {
		days = DefaultRetroDays
	}
	if recent < 1 {
		recent = DefaultRetroRecent
	}
	if budgetMs < 100 {
		budgetMs = DefaultRetroMaxBudgetMs
	}
	return min(days, 365), min(recent, 200), min(budgetMs, 10000)
}

func discoverTranscriptsWithSubpaths(brainRoots []string, windowStartMs int64, recent int, deadline time.Time, filterByWorkspace bool, preferredSubpaths [][]string) ([]retroTranscriptCandidate, int, bool) {
	var candidates []retroTranscriptCandidate
	seenConvIDs := make(map[string]struct{})
	const mtimeSlackMs = int64(120000)
	budgetHit := false

	for _, root := range brainRoots {
		if time.Now().After(deadline) {
			budgetHit = true
			break
		}
		st, err := os.Stat(root)
		if err != nil || !st.IsDir() {
			continue
		}
		realRoot, err := resolveCanonicalLocal(root)
		if err != nil || isUNCPath(realRoot) {
			continue
		}
		entries, err := os.ReadDir(realRoot)
		if err != nil {
			continue
		}
		for _, ent := range entries {
			if time.Now().After(deadline) {
				budgetHit = true
				break
			}
			name := ent.Name()
			if !ent.IsDir() || strings.HasPrefix(name, ".") {
				continue
			}
			if _, dup := seenConvIDs[name]; dup {
				continue
			}
			fp, mtimeMs, found := findSafeTranscriptInConvDirWithSubpaths(realRoot, name, preferredSubpaths)
			if !found {
				continue
			}
			if windowStartMs > 0 && mtimeMs < windowStartMs-mtimeSlackMs {
				continue
			}
			seenConvIDs[name] = struct{}{}
			candidates = append(candidates, retroTranscriptCandidate{
				convID:   name,
				filePath: fp,
				mtimeMs:  mtimeMs,
			})
		}
	}

	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].mtimeMs != candidates[j].mtimeMs {
			return candidates[i].mtimeMs > candidates[j].mtimeMs
		}
		return candidates[i].convID < candidates[j].convID
	})

	totalDiscovered := len(candidates)
	// Scan extra candidates when unrelated workspaces can be filtered out.
	if filterByWorkspace {
		recent *= 2
	}
	if limit := max(1, recent); len(candidates) > limit {
		candidates = candidates[:limit]
	}
	return candidates, totalDiscovered, budgetHit
}

// readAuditTranscriptLines returns the raw lines and whether the file exceeded
// the window. A failed or empty input has no lines.
func readAuditTranscriptLines(filePath string, maxBytes int64) ([][]byte, bool) {
	f, err := os.Open(filePath)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() == 0 {
		return nil, false
	}
	if st.Size() <= maxBytes {
		data, err := io.ReadAll(f)
		if err != nil {
			return nil, false
		}
		return bytes.Split(data, []byte{'\n'}), false
	}

	// Include the byte before the window so a line starting exactly at the
	// limit survives. Without a newline the tail has no complete record.
	if _, err := f.Seek(st.Size()-maxBytes-1, io.SeekStart); err != nil {
		return nil, true
	}
	buf := make([]byte, maxBytes+1)
	n, err := io.ReadFull(f, buf)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return nil, true
	}
	_, tail, _ := bytes.Cut(buf[:n], []byte{'\n'})
	return bytes.Split(tail, []byte{'\n'}), true
}

func readRetroTranscriptStepsBounded(filePath string, maxBytes int64) ([]json.RawMessage, []map[string]any) {
	lines, _ := readAuditTranscriptLines(filePath, maxBytes)
	var raws []json.RawMessage
	var parsed []map[string]any
	for _, line := range lines {
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) == 0 || trimmed[0] != '{' {
			continue
		}
		var m map[string]any
		if json.Unmarshal(trimmed, &m) != nil || m == nil {
			continue
		}
		raws = append(raws, bytes.Clone(trimmed))
		parsed = append(parsed, m)
	}
	return raws, parsed
}

func parseRetroTimeMs(v any) (int64, bool) {
	switch x := v.(type) {
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) || x <= 0 {
			return 0, false
		}
		if x < 1e12 {
			return int64(x * 1000), true
		}
		return int64(x), true
	case int64:
		if x <= 0 {
			return 0, false
		}
		if x < 1e12 {
			return x * 1000, true
		}
		return x, true
	case string:
		s := strings.TrimSpace(x)
		if s == "" {
			return 0, false
		}
		if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
			return t.UnixMilli(), true
		}
		if t, err := time.Parse(time.RFC3339, s); err == nil {
			return t.UnixMilli(), true
		}
	}
	return 0, false
}

func readSafetyAuditStateReadOnly(safetyStatePath, homeDir string, windowStartMs int64) RetroSafetyMonitor {
	resolved := strings.TrimSpace(safetyStatePath)
	if resolved == "" && homeDir != "" {
		resolved = filepath.Join(homeDir, ".agy-dart", "safety-audit-state.json")
	}
	if resolved == "" {
		return RetroSafetyMonitor{Available: false}
	}
	abs, err := filepath.Abs(resolved)
	if err != nil {
		return RetroSafetyMonitor{Available: false}
	}
	lst, err := os.Lstat(abs)
	if err != nil || lst.Mode()&os.ModeSymlink != 0 || !lst.Mode().IsRegular() || lst.Size() == 0 || lst.Size() > 4*1024*1024 {
		return RetroSafetyMonitor{Available: false}
	}
	raw, err := os.ReadFile(abs)
	if err != nil {
		return RetroSafetyMonitor{Available: false}
	}
	raw = bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
	var doc struct {
		Buckets map[string]struct {
			PrecheckCalls           int            `json:"precheckCalls"`
			HeavyCalls              int            `json:"heavyCalls"`
			RateLimit429Count       int            `json:"rateLimit429Count"`
			FallbackEscalationCount int            `json:"fallbackEscalationCount"`
			Reasons                 map[string]int `json:"reasons"`
		} `json:"buckets"`
	}
	if json.Unmarshal(raw, &doc) != nil || doc.Buckets == nil {
		return RetroSafetyMonitor{Available: false}
	}

	minMinute := int64(0)
	if windowStartMs > 0 {
		minMinute = windowStartMs / 60000
	}
	res := RetroSafetyMonitor{Available: true}
	reasonsMap := make(map[string]int)
	for k, b := range doc.Buckets {
		minute, err := strconv.ParseInt(k, 10, 64)
		if err != nil || minute < minMinute {
			continue
		}
		res.PrecheckCalls += b.PrecheckCalls
		res.HeavyCalls += b.HeavyCalls
		res.RateLimit429Count += b.RateLimit429Count
		res.FallbackEscalations += b.FallbackEscalationCount
		for rk, rv := range b.Reasons {
			if rv > 0 {
				reasonsMap[rk] += rv
			}
		}
	}
	topReasons := make([]RetroSafetyReason, 0, len(reasonsMap))
	for rk, rv := range reasonsMap {
		topReasons = append(topReasons, RetroSafetyReason{
			Reason: redactAndFlatten(rk, 64),
			Count:  rv,
		})
	}
	sort.Slice(topReasons, func(i, j int) bool {
		if topReasons[i].Count != topReasons[j].Count {
			return topReasons[i].Count > topReasons[j].Count
		}
		return topReasons[i].Reason < topReasons[j].Reason
	})
	if len(topReasons) > 4 {
		topReasons = topReasons[:4]
	}
	res.TopReasons = topReasons
	return res
}

func readWorkspacePitfallAnchors(workspace, home, memoryDir string, snap config.Snapshot) []string {
	memRoot := strings.TrimSpace(memoryDir)
	if memRoot == "" {
		memRoot = strings.TrimSpace(snap.MemoryDir)
	}
	bank, err := memorybank.ForWorkspace(workspace, home, memRoot)
	if err != nil {
		return []string{}
	}
	pitfallsPath := filepath.Join(string(bank.Root()), memorybank.TopicsDirname, "pitfalls.md")
	lst, err := os.Lstat(pitfallsPath)
	if err != nil || lst.Mode()&os.ModeSymlink != 0 || !lst.Mode().IsRegular() || lst.Size() > 512*1024 {
		return []string{}
	}
	raw, err := os.ReadFile(pitfallsPath)
	if err != nil {
		return []string{}
	}
	state := memorybank.ParseHeader(string(raw))
	if state.Body == "" {
		return []string{}
	}
	var anchors []string
	for _, line := range splitLinesCRLF(state.Body) {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "### ") {
			if clean := redactAndFlatten(strings.TrimPrefix(t, "### "), 100); clean != "" {
				anchors = append(anchors, clean)
			}
		}
	}
	if len(anchors) > 4 {
		anchors = anchors[len(anchors)-4:]
	}
	for i, j := 0, len(anchors)-1; i < j; i, j = i+1, j-1 {
		anchors[i], anchors[j] = anchors[j], anchors[i]
	}
	if anchors == nil {
		return []string{}
	}
	return anchors
}
