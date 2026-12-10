package transcript

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"agy-dart/internal/pathutil"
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

var (
	reDeliveryHeader = regexp.MustCompile(`^\[Message\][ \t]+timestamp=(\S+)[ \t]+sender=([A-Za-z0-9._-]+)[ \t]+(?:priority=\S+[ \t]+)?content=([\s\S]+)$`)
	reSliceHeader    = regexp.MustCompile(`(?m)^## (?:Slice|Outline): ([^\r\n]+?) \(\d+ lines\)\r?$`)
)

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

	type pendingRead struct {
		paths     []string
		ranges    []string
		stepIndex int
	}
	pending := make(map[string]pendingRead)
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
		if typeUpper == "SYSTEM_MESSAGE" && strField(m, "source") == "SYSTEM" && !isFailedStepMap(m) {
			if body, ok := extractSubagentDelivery(extractStepText(m["content"])); ok {
				records = append(records, ReadRecord{
					Summary:   body,
					StepIndex: stepIdx,
					Subagent:  true,
				})
			}
			continue
		}

		if calls, ok := m["tool_calls"].([]any); ok {
			for _, c := range calls {
				cm, _ := c.(map[string]any)
				if cm == nil {
					continue
				}
				cid := firstNonEmptyStr(strField(cm, "id"), strField(cm, "tool_call_id"), strField(cm, "call_id"))
				if cid == "" {
					continue
				}
				paths, ranges := extractReadTargets(cm, workspaceRoot)
				if len(paths) > 0 {
					pending[cid] = pendingRead{paths: paths, ranges: ranges, stepIndex: stepIdx}
				}
			}
		}

		if typeUpper == "TOOL_RESULT" || typeUpper == "GENERIC" {
			cid := firstNonEmptyStr(strField(m, "tool_call_id"), strField(m, "call_id"), strField(m, "toolCallId"))
			if pr, ok := pending[cid]; ok {
				delete(pending, cid)
				if !isFailedStepMap(m) {
					txt := firstNonEmptyStr(extractStepText(m["content"]), extractStepText(m["text"]))
					if txt != "" {
						for _, p := range pr.paths {
							records = append(records, ReadRecord{
								Path:      p,
								Ranges:    pr.ranges,
								Summary:   txt,
								StepIndex: pr.stepIndex,
							})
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

func extractSubagentDelivery(raw string) (string, bool) {
	body := strings.TrimSpace(raw)
	if body == "" {
		return "", false
	}
	if strings.HasPrefix(body, idleNoticePreamble) {
		if nl := strings.IndexByte(body, '\n'); nl >= 0 {
			body = strings.TrimSpace(body[nl+1:])
		}
	}
	if strings.HasPrefix(body, "<SYSTEM_MESSAGE>") && strings.HasSuffix(body, "</SYSTEM_MESSAGE>") {
		body = strings.TrimSpace(body[len("<SYSTEM_MESSAGE>") : len(body)-len("</SYSTEM_MESSAGE>")])
	}
	m := reDeliveryHeader.FindStringSubmatch(body)
	if len(m) < 4 {
		return "", false
	}
	sender := strings.ToLower(m[2])
	if sender == "system" || sender == "user" {
		return "", false
	}
	return strings.TrimSpace(m[3]), true
}

func extractReadTargets(cm map[string]any, workspaceRoot pathutil.Abs) ([]string, []string) {
	name := firstNonEmptyStr(strField(cm, "name"), strField(mapField(cm, "function"), "name"))
	args := mapField(cm, "arguments")
	if args == nil {
		args = mapField(cm, "args")
	}
	if args == nil {
		args = mapField(cm, "input")
	}
	if name == "call_mcp_tool" {
		if strField(args, "ServerName") == "agy-dart_fast" && strField(args, "ToolName") == "read_slices" {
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
	case "read_slices", "mcp_agy-dart_fast_read_slices", "mcp__agy-dart_fast__read_slices":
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
		if raw == "" || strings.Contains(raw, "..") {
			continue
		}
		if workspaceRoot != "" {
			abs, err := pathutil.Resolve(string(workspaceRoot), raw)
			if err == nil && pathutil.Contains(workspaceRoot, abs) {
				if rel, err := filepath.Rel(string(workspaceRoot), string(abs)); err == nil {
					out = append(out, filepath.ToSlash(rel))
					continue
				}
			}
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
	reRevocation  = regexp.MustCompile(`(?i)\b(?:no longer|revoke|cancel|stop allowing|do not allow|disallow|forbid)\b`)
	reRestriction = regexp.MustCompile(`(?i)\b(?:do not|don't|never|must not|only|avoid|without|forbid|prohibit)\b`)
	reCondition   = regexp.MustCompile(`(?i)\b(?:until|unless|before|after|when|only if|require|verify)\b`)
	reScope       = regexp.MustCompile(`(?i)\b(?:only in|inside|scope|limit to|restrict to|within)\b`)
	reGrant       = regexp.MustCompile(`(?i)\b(?:allow|permit|approved|you may|go ahead|authorized|grant)\b`)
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
		t := strings.ToUpper(strField(m, "type"))
		role := strings.ToLower(strField(m, "role"))
		if t == "USER_INPUT" || role == "user" {
			rawTxt := firstNonEmptyStr(extractStepText(m["content"]), extractStepText(m["user_input"]), extractStepText(m["text"]))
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
				At:        firstNonEmptyStr(strField(m, "created_at"), strField(m, "timestamp")),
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
