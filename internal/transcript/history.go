package transcript

import (
	"agy-dart/internal/lazyre"
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"agy-dart/internal/ignore"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/security"
)

type ReadRecord struct {
	Path      string
	Ranges    []string
	Summary   string
	StepIndex int
	Subagent  bool
}

type ReadHistoryResult struct {
	Records      []ReadRecord
	FileIdentity pathutil.Abs
	Size         int64
}

var reDeliveryHeader = lazyre.New(`^\[Message\][ \t]+timestamp=(\S+)[ \t]+sender=([A-Za-z0-9._-]+)[ \t]+(?:priority=\S+[ \t]+)?content=([\s\S]+)$`)

func verifyHandleMatchesPath(f *os.File, realPath pathutil.Abs) (os.FileInfo, error) {
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, errors.New("transcript: not a regular file")
	}
	pathSt, err := os.Stat(string(realPath))
	if err != nil || !os.SameFile(st, pathSt) {
		return nil, errors.New("transcript: file identity mismatch")
	}
	return st, nil
}

func RecoverReadHistory(transcriptPath pathutil.Abs, workspaceRoot pathutil.Abs) (ReadHistoryResult, error) {
	if transcriptPath == "" {
		return ReadHistoryResult{}, errors.New("transcript: empty path")
	}
	realPath, err := pathutil.Real(transcriptPath)
	if err != nil {
		return ReadHistoryResult{}, err
	}
	f, err := os.Open(string(realPath))
	if err != nil {
		return ReadHistoryResult{}, err
	}
	defer f.Close()

	st, err := verifyHandleMatchesPath(f, realPath)
	if err != nil {
		return ReadHistoryResult{}, err
	}

	var ig *ignore.Matcher
	if workspaceRoot != "" {
		ig = ignore.Load(string(workspaceRoot), ignore.ProfileWalk)
	}

	type pendingRead struct {
		paths     []string
		ranges    []string
		stepIndex int
	}
	pending := make(map[string]pendingRead)
	pendingSubagentCalls := make(map[string]int)
	pendingSubagentDeliveries := make(map[string]bool)
	var records []ReadRecord

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 64*1024), 2*1024*1024)
	idx := 0
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || line[0] != '{' {
			continue
		}
		var m map[string]any
		if json.Unmarshal([]byte(line), &m) != nil || m == nil {
			continue
		}
		stepIdx := idx
		if ex, ok := parseExplicitStepIndex(m); ok {
			stepIdx = ex
		}
		idx++

		typeUpper := strings.ToUpper(strField(m, "type"))
		if stepCwd := strField(m, "cwd"); stepCwd != "" && workspaceRoot != "" {
			if absStepCwd, err := pathutil.Resolve("", stepCwd); err != nil || pathutil.Key(absStepCwd) != pathutil.Key(workspaceRoot) {
				continue
			}
		}
		if typeUpper == "SYSTEM_MESSAGE" && strings.ToUpper(strField(m, "source")) == "SYSTEM" && !isFailedStepMap(m) {
			if sender, body, ok := extractSubagentDelivery(extractStepText(m["content"])); ok && pendingSubagentDeliveries[sender] {
				redacted, _ := security.Redact(body)
				if strings.TrimSpace(redacted) != "" {
					records = append(records, ReadRecord{
						Summary:   redacted,
						StepIndex: stepIdx,
						Subagent:  true,
					})
				}
			}
			continue
		}

		if calls, ok := m["tool_calls"].([]any); ok && !isFailedStepMap(m) {
			for _, c := range calls {
				cm, _ := c.(map[string]any)
				if cm == nil || isFailedStepMap(cm) {
					continue
				}
				cid := firstNonEmptyStr(strField(cm, "id"), strField(cm, "tool_call_id"), strField(cm, "call_id"))
				if cid == "" {
					continue
				}
				callName := strings.ToLower(strings.TrimPrefix(strings.TrimPrefix(strField(cm, "name"), "default_api:"), "default_api."))
				if callName == "invoke_subagent" {
					pendingSubagentCalls[cid] = stepIdx
					continue
				}
				paths, ranges := extractReadTargets(cm, workspaceRoot, ig)
				if len(paths) > 0 {
					pending[cid] = pendingRead{paths: paths, ranges: ranges, stepIndex: stepIdx}
				}
			}
		}

		if typeUpper == "TOOL_RESULT" || typeUpper == "GENERIC" {
			cid := firstNonEmptyStr(strField(m, "tool_call_id"), strField(m, "call_id"), strField(m, "toolCallId"))
			if _, ok := pendingSubagentCalls[cid]; ok {
				delete(pendingSubagentCalls, cid)
				if !isFailedStepMap(m) {
					var env map[string]any
					for _, k := range []string{"tool_result", "toolResult", "result"} {
						if em, ok := m[k].(map[string]any); ok {
							env = em
							break
						}
					}
					if env != nil && !isFailedStepMap(env) {
						child := firstNonEmptyStr(strField(env, "conversationId"), strField(env, "conversation_id"))
						if child != "" && !reReservedChildSender.MatchString(child) {
							summary := strField(env, "summary")
							if strings.TrimSpace(summary) != "" {
								shown := firstNonEmptyStr(extractStepText(m["content"]), extractStepText(m["text"]))
								if shown == "" || strings.Contains(shown, summary) {
									redacted, _ := security.Redact(summary)
									if strings.TrimSpace(redacted) != "" {
										records = append(records, ReadRecord{
											Summary:   redacted,
											StepIndex: stepIdx,
											Subagent:  true,
										})
									}
								}
							} else {
								pendingSubagentDeliveries[child] = true
							}
						}
					}
				}
				continue
			}
			if pr, ok := pending[cid]; ok {
				delete(pending, cid)
				if !isFailedStepMap(m) {
					txt := firstNonEmptyStr(extractStepText(m["content"]), extractStepText(m["text"]))
					if txt != "" && !isFailedReadDeliveryText(txt) {
						redacted, _ := security.Redact(txt)
						if strings.TrimSpace(redacted) != "" {
							for _, p := range pr.paths {
								records = append(records, ReadRecord{
									Path:      p,
									Ranges:    pr.ranges,
									Summary:   redacted,
									StepIndex: pr.stepIndex,
								})
							}
						}
					}
				}
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return ReadHistoryResult{}, err
	}

	return ReadHistoryResult{
		Records:      records,
		FileIdentity: realPath,
		Size:         st.Size(),
	}, nil
}

var (
	reReservedChildSender = lazyre.New(`(?i)^(?:system|user|default|all|none|null|unknown|__unbound__)$`)
	reCatDeliveryEnvelope = lazyre.New(`\n[ \t]*\[Message\][ \t]+timestamp=`)
)

func extractSubagentDelivery(raw string) (string, string, bool) {
	body := strings.TrimSpace(raw)
	if body == "" {
		return "", "", false
	}
	if strings.HasPrefix(body, idleNoticePreamble) {
		if nl := strings.IndexByte(body, '\n'); nl >= 0 {
			body = strings.TrimSpace(body[nl+1:])
		}
	}
	if strings.HasPrefix(body, "<SYSTEM_MESSAGE>") {
		if !strings.HasSuffix(body, "</SYSTEM_MESSAGE>") {
			return "", "", false
		}
		body = strings.TrimSpace(body[len("<SYSTEM_MESSAGE>") : len(body)-len("</SYSTEM_MESSAGE>")])
	}
	m := reDeliveryHeader.FindStringSubmatch(body)
	if len(m) < 4 {
		return "", "", false
	}
	if _, err := time.Parse(time.RFC3339Nano, m[1]); err != nil {
		return "", "", false
	}
	sender := m[2]
	if reReservedChildSender.MatchString(sender) || reCatDeliveryEnvelope.MatchString(m[3]) {
		return "", "", false
	}
	return sender, strings.TrimSpace(m[3]), true
}

var reFailedReadDelivery = lazyre.New(`(?i)^\s*(?:error(?:\s+in\b|:)|ENOENT\b|EACCES\b|permission denied\b|no such file\b|(?:tool|read|operation)\s+(?:was\s+)?(?:failed|cancelled|canceled|denied)\b)`)

func isFailedReadDeliveryText(txt string) bool {
	trimmed := strings.TrimSpace(txt)
	if trimmed == "" {
		return true
	}
	if reFailedReadDelivery.MatchString(trimmed) {
		return true
	}
	low := strings.ToLower(trimmed)
	return strings.HasPrefix(low, "enoent:") || strings.HasPrefix(low, "eacces:")
}

func hasUnsafePathSegment(raw string) bool {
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

func extractReadTargets(cm map[string]any, workspaceRoot pathutil.Abs, ig *ignore.Matcher) ([]string, []string) {
	name := firstNonEmptyStr(strField(cm, "name"), strField(mapField(cm, "function"), "name"))
	args := mapField(cm, "arguments")
	if args == nil {
		args = mapField(cm, "args")
	}
	if args == nil {
		args = mapField(cm, "input")
	}
	if name == "call_mcp_tool" {
		srv := strField(args, "ServerName")
		if (srv == "agy-dart_fast" || srv == "agy-dart" || srv == "agy-dart_unified" || srv == "agy-dart_agy-dart") && strField(args, "ToolName") == "read_slices" {
			name = "read_slices"
			if inner := mapField(args, "Arguments"); inner != nil {
				args = inner
			}
		}
	}
	var rawPaths []string
	var ranges []string
	switch name {
	case "read_file", "view_file":
		for _, k := range []string{"Path", "AbsolutePath", "path", "filePath", "absolutePath", "file_path"} {
			if p := strField(args, k); p != "" {
				rawPaths = append(rawPaths, p)
				break
			}
		}
	case "read_slices",
		"mcp_agy-dart_fast_read_slices",
		"mcp__agy-dart_fast__read_slices",
		"mcp_agy-dart_unified_read_slices",
		"mcp__agy-dart_unified__read_slices",
		"mcp_agy-dart_agy-dart_read_slices",
		"mcp__agy-dart_agy-dart__read_slices",
		"mcp_agy-dart_read_slices",
		"mcp__agy-dart__read_slices":
		if lr, ok := args["lineRanges"].([]any); ok {
			for _, item := range lr {
				if s, ok := item.(string); ok {
					if idx := strings.LastIndex(s, ":"); idx > 0 {
						rawPaths = append(rawPaths, strings.TrimSpace(s[:idx]))
						ranges = append(ranges, strings.TrimSpace(s[idx+1:]))
					}
				}
			}
		}
		if ol, ok := args["outlines"].([]any); ok {
			for _, item := range ol {
				if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
					rawPaths = append(rawPaths, strings.TrimSpace(s))
				}
			}
		}
		if sl, ok := args["slices"].([]any); ok {
			for _, item := range sl {
				if sm, ok := item.(map[string]any); ok {
					if p := strField(sm, "path"); p != "" {
						rawPaths = append(rawPaths, p)
					}
				}
			}
		}
	default:
		return nil, nil
	}

	var out []string
	for _, raw := range rawPaths {
		raw = strings.TrimSpace(raw)
		if hasUnsafePathSegment(raw) {
			continue
		}
		if sens, _ := security.DetectSensitiveFile(raw); sens {
			continue
		}
		if workspaceRoot != "" {
			abs, err := pathutil.Resolve(string(workspaceRoot), raw)
			if err != nil || !pathutil.Contains(workspaceRoot, abs) {
				continue
			}
			if realP, err := pathutil.Real(abs); err == nil && !pathutil.Contains(workspaceRoot, realP) {
				continue
			}
			if sens, _ := security.DetectSensitiveFile(string(abs)); sens {
				continue
			}
			rel, err := filepath.Rel(string(workspaceRoot), string(abs))
			if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || strings.HasPrefix(rel, "../") {
				continue
			}
			relPosix := filepath.ToSlash(rel)
			if relPosix == "" || relPosix == "." {
				continue
			}
			if ig != nil && ig.Ignored(relPosix, false) {
				continue
			}
			out = append(out, relPosix)
			continue
		}
		out = append(out, filepath.ToSlash(raw))
	}
	return out, ranges
}

type InstructionKind string

const (
	InstructionRestriction      InstructionKind = "restriction"
	InstructionReleaseCondition InstructionKind = "release-condition"
	InstructionRevocation       InstructionKind = "revocation"
	InstructionScope            InstructionKind = "scope"
	InstructionGrant            InstructionKind = "grant"
	InstructionGeneral          InstructionKind = "general"
)

type UserInstruction struct {
	Text      string
	Kind      InstructionKind
	StepIndex int
	At        string
}

type InstructionRecoveryResult struct {
	Instructions []UserInstruction
	Incomplete   bool
	SourceDigest string
}

var (
	reRevocation  = lazyre.New(`(?i)\b(?:no longer|revoke|cancel|stop allowing|do not allow|disallow|forbid)\b|撤销|撤回|收回|取消|不再允许`)
	reRestriction = lazyre.New(`(?i)\b(?:do not|don't|never|must not|not allowed|only|avoid|without|forbid|prohibit)\b|禁止|严禁|不要|不得|不能|请勿|切勿|不允许|不可以|不可|只读`)
	reCondition   = lazyre.New(`(?i)\b(?:until|unless|before|after|when|only if|require|verify)\b`)
	reScope       = lazyre.New(`(?i)\b(?:only in|inside|scope|limit to|restrict to|within)\b`)
	reGrant       = lazyre.New(`(?i)\b(?:allow|permit|approved|you may|you can|you\s+are\s+(?:now\s+)?(?:allowed|authorized|permitted)\s+to|you['’]re\s+(?:now\s+)?(?:allowed|authorized|permitted)\s+to|go ahead|authorized|grant)\b|(?:允许|可以|请(?:你)?)(?:编辑|修改|改动|改|读取|查看)`)
)

func ClassifyInstructionKind(text string) InstructionKind {
	switch {
	case reRevocation.MatchString(text):
		return InstructionRevocation
	case reRestriction.MatchString(text):
		return InstructionRestriction
	case reCondition.MatchString(text):
		return InstructionReleaseCondition
	case reScope.MatchString(text):
		return InstructionScope
	case reGrant.MatchString(text):
		return InstructionGrant
	default:
		return InstructionGeneral
	}
}

// IsNonHumanSourceStep reports whether a transcript step's source metadata
// indicates a non-human origin (e.g., tool, system, notice, or relay).
func IsNonHumanSourceStep(m map[string]any) bool {
	if m == nil {
		return false
	}
	if r, ok := m["role"].(string); ok {
		switch strings.ToLower(strings.TrimSpace(r)) {
		case "assistant", "model", "system", "tool":
			return true
		}
	}
	switch src := m["source"].(type) {
	case string:
		low := strings.ToLower(strings.TrimSpace(src))
		// Desktop marks direct user turns with this source, not nested text fragments.
		if low == "user_explicit" {
			return normalizeStepType(strField(m, "type")) != "USER_INPUT" || isSubagentStepMap(m)
		}
		if low != "" && low != "user" && low != "human" {
			return true
		}
	case map[string]any:
		if k, ok := src["kind"].(string); ok {
			low := strings.ToLower(strings.TrimSpace(k))
			if low != "" && low != "user" {
				return true
			}
		}
		if f, ok := src["form"].(string); ok {
			low := strings.ToLower(strings.TrimSpace(f))
			if low == "notice" || low == "relay" {
				return true
			}
		}
	}
	return false
}

func RecoverUserInstructions(transcriptPath pathutil.Abs) (InstructionRecoveryResult, error) {
	if transcriptPath == "" {
		return InstructionRecoveryResult{}, errors.New("transcript: empty path")
	}
	f, err := os.Open(string(transcriptPath))
	if err != nil {
		return InstructionRecoveryResult{}, err
	}
	defer f.Close()

	var instructions []UserInstruction
	incomplete := false
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 64*1024), 2*1024*1024)
	idx := 0
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || line[0] != '{' {
			continue
		}
		var m map[string]any
		if json.Unmarshal([]byte(line), &m) != nil || m == nil {
			continue
		}
		stepIdx := idx
		if ex, ok := parseExplicitStepIndex(m); ok {
			stepIdx = ex
		}
		idx++

		if detectExplicitCompactionStep(m) {
			incomplete = true
			continue
		}
		if isSubagentStepMap(m) || IsNonHumanSourceStep(m) {
			continue
		}
		t := strings.TrimPrefix(strings.ToUpper(strField(m, "type")), "CORTEX_STEP_TYPE_")
		role := strings.ToLower(strField(m, "role"))
		if t == "USER_INPUT" || t == "USER" || t == "USER_MESSAGE" || (t == "" && role == "user") {
			rawTxt := firstNonEmptyStr(extractStepText(m["content"]), extractStepText(m["user_input"]), extractStepText(m["text"]), extractTrailingStepText(m))
			txt := strings.TrimSpace(UnwrapUserRequestText(rawTxt))
			if txt == "" || IsSlashCompactText(txt) {
				if IsSlashCompactText(txt) {
					incomplete = true
				}
				continue
			}
			instructions = append(instructions, UserInstruction{
				Text:      txt,
				Kind:      ClassifyInstructionKind(txt),
				StepIndex: stepIdx,
				At:        extractStepCreatedAt(m),
			})
		}
	}
	if err := scanner.Err(); err != nil {
		return InstructionRecoveryResult{}, err
	}

	h := sha256.New()
	for _, ins := range instructions {
		h.Write([]byte(ins.Text))
		h.Write([]byte{0})
	}
	return InstructionRecoveryResult{
		Instructions: instructions,
		Incomplete:   incomplete,
		SourceDigest: hex.EncodeToString(h.Sum(nil)),
	}, nil
}
