package identity

import (
	"crypto/sha256"
	"encoding/hex"
	"math"
	"regexp"
	"strconv"
	"strings"
)

type ConvID string

func (c ConvID) IsDefaultOrEmpty() bool {
	s := strings.TrimSpace(string(c))
	return s == "" || strings.EqualFold(s, "default")
}

type SessionID string

type Role uint8

const (
	Primary Role = iota
	Subagent
	BattleBranch
)

func (r Role) String() string {
	switch r {
	case Primary:
		return "primary"
	case Subagent:
		return "subagent"
	case BattleBranch:
		return "battle_branch"
	default:
		return "unknown"
	}
}

type Identity struct {
	Direct    ConvID
	Root      ConvID
	Parent    ConvID
	Session   SessionID
	Role      Role
	Anonymous bool
}

type Bag struct {
	ConversationID       string
	SessionID            string
	RootConversationID   string
	ParentConversationID string
	ParentSessionID      string

	IsBattleMode    bool
	Subagent        bool
	SubagentID      string
	WorkerName      string
	SwarmRole       string
	SwarmWorkerName string
	HasSubagentSpec bool
	NestingDepth    int
	RoleCandidates  []string

	EnvSubagent     bool
	EnvSwarmWorker  bool
	EnvParentConvID string
	EnvRootConvID   string
}

var (
	convIDValidRE = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

	SubagentRoleRE = regexp.MustCompile(
		`(?i)(?:^|[-_\s/])(?:sub[-_]?agent|worker|monitor|swarm|research(?:er)?|verifier|review(?:er)?|explor(?:er|e)|audit(?:or)?|investigat(?:or)?|browser|image[-_]?generator)(?:$|[-_\s/])|^(?:DeepCoder|DeepInvestigator)[A-Za-z0-9_-]*$`,
	)
	PrimaryHostAgentNameRE = regexp.MustCompile(
		`(?i)^(?:antigravity|main|default|primary|chat|user|assistant|cascade|coordinator)$`,
	)
)

func SanitizeConvID(raw string) ConvID {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || len(trimmed) > 128 {
		return ""
	}
	if trimmed == "." || trimmed == ".." || strings.Contains(trimmed, "..") {
		return ""
	}
	if !convIDValidRE.MatchString(trimmed) {
		return ""
	}
	switch strings.ToLower(trimmed) {
	case "default", "all", "lifetime", "app":
		return ""
	}
	return ConvID(trimmed)
}

func AnonymousSession(realCwd string) SessionID {
	sum := sha256.Sum256([]byte(realCwd))
	return SessionID("workspace:" + hex.EncodeToString(sum[:]))
}

func ExtractBag(raw map[string]any) Bag {
	var b Bag
	if raw == nil {
		return b
	}
	common, _ := raw["common"].(map[string]any)
	meta, _ := raw["metadata"].(map[string]any)
	bags := []map[string]any{raw, common, meta}

	b.ConversationID = firstStrFromBags([]map[string]any{raw, common}, "conversationId", "conversation_id")
	b.SessionID = firstStrFromBags([]map[string]any{raw, common}, "sessionId", "session_id")
	b.RootConversationID = firstStrFromBags(bags, "rootConversationId", "root_conversation_id")
	b.ParentConversationID = firstStrFromBags(bags, "parentConversationId", "parent_conversation_id")
	b.ParentSessionID = firstStrFromBags(bags, "parentSessionId", "parent_session_id")

	for _, bag := range bags {
		if bag == nil {
			continue
		}
		if anyTruthyFlag(bag, "isBattleMode", "is_battle_mode", "isBattleModeFork", "is_battle_mode_fork") {
			b.IsBattleMode = true
		}
		if anyStrictBoolTrue(bag, "subagent", "isSubagent", "is_subagent", "swarmWorker", "isSwarmWorker", "is_swarm_worker") {
			b.Subagent = true
		}
		if b.SubagentID == "" {
			b.SubagentID = firstStr(bag, "subagentId", "subagent_id")
		}
		if b.WorkerName == "" {
			b.WorkerName = firstStr(bag, "workerName", "worker_name", "rosterName", "roster_name")
		}
		if swarm, ok := bag["swarm"].(map[string]any); ok && swarm != nil {
			if anyStrictBoolTrue(swarm, "isWorker", "is_worker") {
				b.Subagent = true
			}
			if b.SwarmRole == "" {
				b.SwarmRole = firstStr(swarm, "role")
			}
			if b.SwarmWorkerName == "" {
				b.SwarmWorkerName = firstStr(swarm, "workerName", "worker_name", "name")
			}
		}
		for _, specKey := range []string{"subagentSpec", "subagent_spec"} {
			if spec, ok := bag[specKey].(map[string]any); ok && len(spec) > 0 {
				b.HasSubagentSpec = true
			}
		}
		if d, ok := parseDepth(bag["nestingDepth"]); ok && d > b.NestingDepth {
			b.NestingDepth = d
		}
		if d, ok := parseDepth(bag["nesting_depth"]); ok && d > b.NestingDepth {
			b.NestingDepth = d
		}
	}

	candidateKeys := []string{
		"role", "agentRole", "agent_role", "agentType", "agent_type",
		"agentName", "agent_name", "swarmRole", "swarm_role",
		"sessionType", "session_type", "sessionKind", "session_kind",
	}
	for _, bag := range bags {
		if bag == nil {
			continue
		}
		for _, k := range candidateKeys {
			if s, ok := bag[k].(string); ok && strings.TrimSpace(s) != "" {
				b.RoleCandidates = append(b.RoleCandidates, strings.TrimSpace(s))
			}
		}
	}
	return b
}

func Classify(b Bag) Identity {
	direct := SanitizeConvID(b.ConversationID)
	if direct == "" {
		direct = SanitizeConvID(b.SessionID)
	}
	parent := SanitizeConvID(firstNonEmpty(b.ParentConversationID, b.ParentSessionID, b.EnvParentConvID))
	rawRoot := SanitizeConvID(firstNonEmpty(b.RootConversationID, b.EnvRootConvID))

	explicitSubagent := isExplicitSubagent(b, direct, parent)

	var role Role
	switch {
	case explicitSubagent:
		role = Subagent
	case b.IsBattleMode && direct != "" && rawRoot != "" && rawRoot != direct:
		role = BattleBranch
	case !b.IsBattleMode && direct != "" && rawRoot != "" && rawRoot != direct:
		role = Subagent
	default:
		role = Primary
	}

	root := rawRoot
	if root == "" || role == BattleBranch {
		if role != BattleBranch {
			root = direct
		}
	}
	if role == Subagent && root == "" && parent != "" {
		root = parent
	}

	var sess SessionID
	var anon bool
	trimmedSess := strings.TrimSpace(b.SessionID)
	if strings.HasPrefix(strings.ToLower(trimmedSess), "workspace:") {
		sess = SessionID(trimmedSess)
		anon = true
	} else if direct != "" {
		sess = SessionID(direct)
	} else {
		sess = "default"
	}

	return Identity{
		Direct:    direct,
		Root:      root,
		Parent:    parent,
		Session:   sess,
		Role:      role,
		Anonymous: anon,
	}
}

func isExplicitSubagent(b Bag, direct, parent ConvID) bool {
	if b.EnvSubagent || b.EnvSwarmWorker || strings.TrimSpace(b.EnvParentConvID) != "" {
		return true
	}
	if b.Subagent || strings.TrimSpace(b.SubagentID) != "" || b.HasSubagentSpec || b.NestingDepth > 0 {
		return true
	}
	if w := strings.TrimSpace(b.WorkerName); w != "" && !PrimaryHostAgentNameRE.MatchString(w) {
		return true
	}
	swRole := strings.TrimSpace(b.SwarmRole)
	if swRole != "" && !PrimaryHostAgentNameRE.MatchString(swRole) && SubagentRoleRE.MatchString(swRole) {
		return true
	}
	if swName := strings.TrimSpace(b.SwarmWorkerName); swName != "" &&
		!PrimaryHostAgentNameRE.MatchString(swName) &&
		!strings.EqualFold(swRole, "coordinator") {
		return true
	}
	if parent != "" && parent != direct {
		return true
	}
	for _, cand := range b.RoleCandidates {
		clean := strings.TrimSpace(cand)
		if clean == "" || PrimaryHostAgentNameRE.MatchString(clean) {
			continue
		}
		if strings.EqualFold(clean, "self") || SubagentRoleRE.MatchString(clean) {
			return true
		}
	}
	return false
}

func firstStrFromBags(bags []map[string]any, keys ...string) string {
	for _, bag := range bags {
		if bag == nil {
			continue
		}
		if v := firstStr(bag, keys...); v != "" {
			return v
		}
	}
	return ""
}

func firstStr(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k].(string); ok {
			if t := strings.TrimSpace(v); t != "" {
				return t
			}
		}
	}
	return ""
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}

func anyStrictBoolTrue(m map[string]any, keys ...string) bool {
	for _, k := range keys {
		if b, ok := m[k].(bool); ok && b {
			return true
		}
	}
	return false
}

func anyTruthyFlag(m map[string]any, keys ...string) bool {
	for _, k := range keys {
		v, exists := m[k]
		if !exists || v == nil {
			continue
		}
		switch tv := v.(type) {
		case bool:
			if tv {
				return true
			}
		case int:
			if tv == 1 {
				return true
			}
		case int64:
			if tv == 1 {
				return true
			}
		case float64:
			if tv == 1 {
				return true
			}
		case string:
			if tv == "true" {
				return true
			}
		}
	}
	return false
}

func parseDepth(v any) (int, bool) {
	switch tv := v.(type) {
	case int:
		return tv, true
	case int64:
		return int(tv), true
	case float64:
		if !math.IsNaN(tv) && !math.IsInf(tv, 0) {
			return int(tv), true
		}
	case string:
		if n, err := strconv.Atoi(strings.TrimSpace(tv)); err == nil {
			return n, true
		}
	}
	return 0, false
}
