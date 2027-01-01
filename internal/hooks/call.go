package hooks

import (
	"encoding/json"
	"path/filepath"
	"strconv"
	"strings"

	"agy-dart/internal/config"
	"agy-dart/internal/identity"
	"agy-dart/internal/pathutil"
)

type ToolCall struct {
	Name        string
	RawName     string
	Args        map[string]any
	BridgeInput map[string]any
	ToolUseID   string
}

type ToolResult struct {
	Output   string
	IsError  bool
	ExitCode *int
}

type TurnInfo struct {
	InvocationNum    int
	HasInvocationNum bool
	StepIdx          int
	HasStepIdx       bool
	ContextTokens    int64
	HasContextTokens bool
	LastUserInput    string
	Model            string
}

type Call struct {
	Dialect    Dialect
	ID         identity.Identity
	Cwd        pathutil.Abs
	CwdRaw     string
	Workspaces []pathutil.Abs
	Tool       *ToolCall
	Result     *ToolResult
	Turn       TurnInfo
	Transcript pathutil.Abs
	StopReason string
	FullyIdle  *bool
	Raw        map[string]any
}

func parseCall(ev Event, raw []byte, env config.Env) (Call, bool) {
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil || m == nil {
		return Call{}, false
	}

	c := Call{Raw: m}
	if _, hasHookEvent := m["hook_event_name"]; hasHookEvent {
		c.Dialect = ClaudeCode
	} else if proto, ok := env.Lookup("AGY_DART_HOOK_PROTOCOL"); ok && strings.EqualFold(strings.TrimSpace(proto), "claude-code") {
		c.Dialect = ClaudeCode
	} else if ev == PreToolUse && m["toolCall"] == nil && m["tool_name"] != nil {
		c.Dialect = ClaudeCode
	} else if ev == PostToolUse && m["toolCall"] == nil && m["tool_name"] != nil {
		c.Dialect = ClaudeCode
	}

	bag := identity.ExtractBag(m)
	if env != nil {
		if v, ok := env.Lookup("ANTIGRAVITY_SUBAGENT"); ok && (v == "1" || strings.EqualFold(v, "true")) {
			bag.EnvSubagent = true
		}
		if v, ok := env.Lookup("ANTIGRAVITY_SWARM_WORKER"); ok && (v == "1" || strings.EqualFold(v, "true")) {
			bag.EnvSwarmWorker = true
		}
		if v, ok := env.Lookup("ANTIGRAVITY_PARENT_CONVERSATION_ID"); ok && strings.TrimSpace(v) != "" {
			bag.EnvParentConvID = strings.TrimSpace(v)
		}
		if v, ok := env.Lookup("ANTIGRAVITY_ROOT_CONVERSATION_ID"); ok && strings.TrimSpace(v) != "" {
			bag.EnvRootConvID = strings.TrimSpace(v)
		}
		if bag.ConversationID == "" {
			if v, ok := env.Lookup("ANTIGRAVITY_CONVERSATION_ID"); ok && strings.TrimSpace(v) != "" {
				bag.ConversationID = strings.TrimSpace(v)
			}
		}
	}
	c.ID = identity.Classify(bag)

	c.CwdRaw = extractCwd(m, env)
	if c.CwdRaw != "" {
		if abs, err := pathutil.Resolve("", c.CwdRaw); err == nil {
			c.Cwd = abs
		}
	}
	c.Workspaces = extractWorkspaces(m)

	if c.ID.Session == "" || c.ID.Session == "default" {
		if c.Cwd != "" {
			realCwd := string(c.Cwd)
			if r, err := pathutil.Real(c.Cwd); err == nil {
				realCwd = string(r)
			}
			c.ID.Session = identity.AnonymousSession(realCwd)
			c.ID.Anonymous = true
		}
	}

	c.Tool = extractToolCall(m, c.CwdRaw, c.Dialect)
	if c.Tool != nil && c.Dialect == ClaudeCode && c.Tool.BridgeInput != nil {
		if wd, ok := strVal(c.Tool.BridgeInput["workdir"]); ok && wd != "" {
			resolved := wd
			if !filepath.IsAbs(resolved) && c.CwdRaw != "" {
				resolved = filepath.Join(c.CwdRaw, resolved)
			}
			c.CwdRaw = resolved
			if abs, err := pathutil.Resolve("", resolved); err == nil {
				c.Cwd = abs
			}
		}
	}

	c.Result = extractToolResult(m)
	c.Turn = extractTurnInfo(m)

	if tp := firstNonEmptyStr(m, "transcriptPath", "transcript_path"); tp != "" {
		if abs, err := pathutil.Resolve(c.CwdRaw, tp); err == nil {
			c.Transcript = abs
		}
	} else if common, ok := mapVal(m["common"]); ok {
		if tp := firstNonEmptyStr(common, "transcriptPath", "transcript_path"); tp != "" {
			if abs, err := pathutil.Resolve(c.CwdRaw, tp); err == nil {
				c.Transcript = abs
			}
		}
	}

	c.StopReason = firstNonEmptyStr(m, "terminationReason", "termination_reason", "stopReason", "stop_reason", "endReason", "end_reason", "reason")
	for _, key := range []string{"fullyIdle", "fully_idle"} {
		if idle, ok := m[key].(bool); ok {
			c.FullyIdle = &idle
			break
		}
	}
	return c, true
}

func extractCwd(m map[string]any, env config.Env) string {
	if s := firstNonEmptyStr(m, "cwd"); s != "" {
		return s
	}
	if common, ok := mapVal(m["common"]); ok {
		if s := firstNonEmptyStr(common, "cwd"); s != "" {
			return s
		}
	}
	for _, key := range []string{"workspacePaths", "workspace_paths", "workspaceRoots", "workspace_roots"} {
		if arr, ok := m[key].([]any); ok {
			for _, item := range arr {
				if s, ok := strVal(item); ok && s != "" {
					return s
				}
				if obj, ok := mapVal(item); ok {
					if s := firstNonEmptyStr(obj, "path", "uri"); s != "" {
						return s
					}
				}
			}
		}
	}
	if env != nil {
		return env.Cwd()
	}
	return ""
}

func extractWorkspaces(m map[string]any) []pathutil.Abs {
	var out []pathutil.Abs
	seen := make(map[string]bool)
	for _, key := range []string{"workspacePaths", "workspace_paths", "workspaceRoots", "workspace_roots"} {
		arr, ok := m[key].([]any)
		if !ok {
			continue
		}
		for _, item := range arr {
			var raw string
			if s, ok := strVal(item); ok {
				raw = s
			} else if obj, ok := mapVal(item); ok {
				raw = firstNonEmptyStr(obj, "path", "uri")
			}
			if raw == "" {
				continue
			}
			if abs, err := pathutil.Resolve("", raw); err == nil {
				k := pathutil.Key(abs)
				if !seen[k] {
					seen[k] = true
					out = append(out, abs)
				}
			}
		}
	}
	return out
}

func extractToolCall(m map[string]any, cwd string, dialect Dialect) *ToolCall {
	if tc, ok := mapVal(m["toolCall"]); ok {
		name, _ := strVal(tc["name"])
		args, _ := mapVal(tc["args"])
		if args == nil {
			args = map[string]any{}
		}
		id, _ := strVal(tc["id"])
		if id == "" {
			id = firstNonEmptyStr(m, "tool_use_id", "toolUseId")
		}
		return &ToolCall{
			Name:      name,
			RawName:   name,
			Args:      args,
			ToolUseID: id,
		}
	}

	rawTool, _ := strVal(m["tool_name"])
	if rawTool == "" {
		return nil
	}
	input, _ := mapVal(m["tool_input"])
	if input == nil {
		input = map[string]any{}
	}
	toolUseID := firstNonEmptyStr(m, "tool_use_id", "toolUseId")

	lower := strings.ToLower(rawTool)
	switch lower {
	case "read":
		args := map[string]any{
			"Path": firstNonEmptyStr(input, "file_path", "path"),
		}
		offset, hasOffset := intVal(input["offset"])
		limit, hasLimit := intVal(input["limit"])
		start := 1
		if hasOffset && offset > 0 {
			start = offset
		}
		if hasOffset || hasLimit {
			args["StartLine"] = start
		}
		if hasLimit && limit > 0 {
			args["EndLine"] = start + limit - 1
		}
		return &ToolCall{
			Name:        "read_file",
			RawName:     rawTool,
			Args:        args,
			BridgeInput: input,
			ToolUseID:   toolUseID,
		}
	case "bash", "pwsh":
		return &ToolCall{
			Name:        "run_command",
			RawName:     rawTool,
			Args:        input,
			BridgeInput: input,
			ToolUseID:   toolUseID,
		}
	default:
		_ = cwd
		_ = dialect
		return &ToolCall{
			Name:        rawTool,
			RawName:     rawTool,
			Args:        input,
			BridgeInput: input,
			ToolUseID:   toolUseID,
		}
	}
}

func extractMCPContentText(v any) string {
	arr, ok := v.([]any)
	if !ok {
		return ""
	}
	var parts []string
	for _, item := range arr {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if t, ok := m["text"].(string); ok && t != "" {
			parts = append(parts, t)
		}
	}
	return strings.Join(parts, "\n")
}

func extractToolResult(m map[string]any) *ToolResult {
	var respLayers []map[string]any
	addLayer := func(obj map[string]any) {
		if obj == nil {
			return
		}
		respLayers = append(respLayers, obj)
		if nested, ok := mapVal(obj["result"]); ok {
			respLayers = append(respLayers, nested)
		}
	}
	for _, k := range []string{"tool_response", "toolResponse", "toolResult", "toolOutput", "tool_output", "response"} {
		if obj, ok := mapVal(m[k]); ok {
			addLayer(obj)
		}
	}
	var toolCallStr string
	if tc, ok := mapVal(m["toolCall"]); ok {
		for _, k := range []string{"result", "output"} {
			if obj, ok := mapVal(tc[k]); ok {
				addLayer(obj)
			} else if toolCallStr == "" {
				if s, ok := strVal(tc[k]); ok && s != "" {
					toolCallStr = s
				}
			}
		}
	}

	tr := ToolResult{
		Output: firstNonEmptyStr(m, "tool_response", "toolResponse", "toolResult", "toolOutput", "tool_output", "response", "output", "result"),
	}
	for _, layer := range respLayers {
		if tr.Output != "" {
			break
		}
		tr.Output = firstNonEmptyStr(layer, "output", "stdout", "text", "content", "markdown")
		if tr.Output == "" {
			tr.Output = extractMCPContentText(layer["content"])
		}
	}
	if tr.Output == "" {
		tr.Output = toolCallStr
	}

	// A transport success cannot cancel a failure reported by another layer.
	found := tr.Output != ""
	checkErrLayers := make([]map[string]any, 0, 1+len(respLayers))
	checkErrLayers = append(checkErrLayers, m)
	checkErrLayers = append(checkErrLayers, respLayers...)
	for _, layer := range checkErrLayers {
		if b, ok := firstBoolVal(layer, "is_error", "isError"); ok {
			tr.IsError = tr.IsError || b
			found = true
		}
		if ec, ok := firstIntVal(layer, "exit_code", "exitCode"); ok && (tr.ExitCode == nil || *tr.ExitCode == 0) {
			tr.ExitCode = &ec
			found = true
		}
	}
	if !found {
		return nil
	}
	return &tr
}

func extractTurnInfo(m map[string]any) TurnInfo {
	var ti TurnInfo
	if n, ok := firstIntVal(m, "invocationNum", "invocation_num"); ok {
		ti.InvocationNum = n
		ti.HasInvocationNum = true
	}
	if n, ok := firstIntVal(m, "stepIdx", "step_idx", "stepIndex", "step_index"); ok {
		ti.StepIdx = n
		ti.HasStepIdx = true
	}
	if n, ok := firstInt64Val(m, "contextTokens", "context_tokens"); ok {
		ti.ContextTokens = n
		ti.HasContextTokens = true
	}
	ti.LastUserInput = firstNonEmptyStr(m, "lastUserInput", "last_user_input")
	ti.Model = firstNonEmptyStr(m, "model", "modelName", "model_name")

	if common, ok := mapVal(m["common"]); ok {
		if !ti.HasInvocationNum {
			if n, ok := firstIntVal(common, "invocationNum", "invocation_num"); ok {
				ti.InvocationNum = n
				ti.HasInvocationNum = true
			}
		}
		if !ti.HasStepIdx {
			if n, ok := firstIntVal(common, "stepIdx", "step_idx", "stepIndex", "step_index"); ok {
				ti.StepIdx = n
				ti.HasStepIdx = true
			}
		}
		if !ti.HasContextTokens {
			if n, ok := firstInt64Val(common, "contextTokens", "context_tokens"); ok {
				ti.ContextTokens = n
				ti.HasContextTokens = true
			}
		}
		if ti.LastUserInput == "" {
			ti.LastUserInput = firstNonEmptyStr(common, "lastUserInput", "last_user_input")
		}
		if ti.Model == "" {
			ti.Model = firstNonEmptyStr(common, "model", "modelName", "model_name")
		}
	}
	return ti
}

func strVal(v any) (string, bool) {
	s, ok := v.(string)
	if !ok {
		return "", false
	}
	return strings.TrimSpace(s), true
}

func mapVal(v any) (map[string]any, bool) {
	m, ok := v.(map[string]any)
	return m, ok && m != nil
}

func firstNonEmptyStr(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if s, ok := strVal(m[k]); ok && s != "" {
			return s
		}
	}
	return ""
}

func intVal(v any) (int, bool) {
	switch n := v.(type) {
	case float64:
		return int(n), true
	case int:
		return n, true
	case int64:
		return int(n), true
	case string:
		p, err := strconv.Atoi(strings.TrimSpace(n))
		return p, err == nil
	default:
		return 0, false
	}
}

func int64Val(v any) (int64, bool) {
	switch n := v.(type) {
	case float64:
		return int64(n), true
	case int:
		return int64(n), true
	case int64:
		return n, true
	case string:
		p, err := strconv.ParseInt(strings.TrimSpace(n), 10, 64)
		return p, err == nil
	default:
		return 0, false
	}
}

func firstIntVal(m map[string]any, keys ...string) (int, bool) {
	for _, k := range keys {
		if n, ok := intVal(m[k]); ok {
			return n, true
		}
	}
	return 0, false
}

func firstInt64Val(m map[string]any, keys ...string) (int64, bool) {
	for _, k := range keys {
		if n, ok := int64Val(m[k]); ok {
			return n, true
		}
	}
	return 0, false
}

func firstBoolVal(m map[string]any, keys ...string) (bool, bool) {
	for _, k := range keys {
		raw, exists := m[k]
		if !exists || raw == nil {
			continue
		}
		switch v := raw.(type) {
		case bool:
			return v, true
		case string:
			switch strings.ToLower(strings.TrimSpace(v)) {
			case "true":
				return true, true
			case "false":
				return false, true
			}
		}
	}
	return false, false
}
