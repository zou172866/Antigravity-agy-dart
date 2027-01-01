package transcript

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"strings"

	"agy-dart/internal/lazyre"
	"agy-dart/internal/pathutil"
)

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
