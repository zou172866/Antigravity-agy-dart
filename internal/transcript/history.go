package transcript

import (
	"strings"

	"agy-dart/internal/lazyre"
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
