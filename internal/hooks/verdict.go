package hooks

import (
	"encoding/json"
	"runtime"
	"strings"

	"agy-dart/internal/clifilter"
)

type Dialect uint8

const (
	Antigravity Dialect = iota
	ClaudeCode
)

type Event uint8

const (
	SessionStart Event = iota
	PreToolUse
	PostToolUse
	PreInvocation
	Stop
)

type verdict interface {
	render(d Dialect, c *Call) []byte
	neutral() bool
}

func failOpenBytes(ev Event) []byte {
	if ev == Stop {
		return []byte(`{"decision":"allow"}`)
	}
	return []byte(`{}`)
}

type SessionVerdict struct {
	context string
}

func SessionNoOp() SessionVerdict {
	return SessionVerdict{}
}

func SessionContext(text string) SessionVerdict {
	return SessionVerdict{context: text}
}

func (v SessionVerdict) neutral() bool { return v.context == "" }

func (v SessionVerdict) render(d Dialect, _ *Call) []byte {
	if v.context == "" {
		return []byte(`{}`)
	}
	if d == ClaudeCode {
		b, _ := json.Marshal(map[string]any{
			"hookSpecificOutput": map[string]any{
				"hookEventName":     "SessionStart",
				"additionalContext": v.context,
			},
		})
		return b
	}
	b, _ := json.Marshal(map[string]any{
		"injectSteps": []any{
			map[string]any{
				"systemMessage": map[string]any{
					"systemMessage": v.context,
				},
			},
		},
	})
	return b
}

type PreToolVerdict struct {
	decision            string
	reason              string
	overwrite           map[string]any
	permissionOverrides []string
}

func Allow() PreToolVerdict {
	return PreToolVerdict{decision: "allow"}
}

func Deny(reason string) PreToolVerdict {
	return PreToolVerdict{decision: "deny", reason: reason}
}

func RewriteCommand(inv clifilter.Invocation, bin string, permOverrides []string, isClaudeBash bool) PreToolVerdict {
	if isClaudeBash && runtime.GOOS == "windows" {
		bin = strings.ReplaceAll(bin, `\`, "/")
	}
	argv := inv.Argv(bin)
	quoted := quoteArgvForShell(argv, runtime.GOOS == "windows" && !isClaudeBash)
	field := "CommandLine"
	if isClaudeBash {
		field = "command"
	}
	return PreToolVerdict{
		decision:            "allow",
		overwrite:           map[string]any{field: quoted},
		permissionOverrides: permOverrides,
	}
}

func RewriteReadRange(startLine, endLine int, _ bool, isClaudeRead bool) PreToolVerdict {
	if isClaudeRead {
		limit := endLine - startLine + 1
		if limit < 1 {
			limit = 1
		}
		return PreToolVerdict{
			decision: "allow",
			overwrite: map[string]any{
				"offset": startLine,
				"limit":  limit,
			},
		}
	}
	return PreToolVerdict{
		decision: "allow",
		overwrite: map[string]any{
			"StartLine": startLine,
			"EndLine":   endLine,
		},
	}
}

func RewriteDaemon() PreToolVerdict {
	return PreToolVerdict{
		decision:  "allow",
		overwrite: map[string]any{"WaitMsBeforeAsync": 500},
	}
}

func RewriteRunCommandFields(fields map[string]any) PreToolVerdict {
	return PreToolVerdict{
		decision:  "allow",
		overwrite: fields,
	}
}

func (v PreToolVerdict) neutral() bool {
	return (v.decision == "" || v.decision == "allow") && len(v.overwrite) == 0 && len(v.permissionOverrides) == 0
}

func (v PreToolVerdict) render(d Dialect, c *Call) []byte {
	if d == ClaudeCode {
		if v.decision == "deny" {
			b, _ := json.Marshal(map[string]any{
				"hookSpecificOutput": map[string]any{
					"hookEventName":            "PreToolUse",
					"permissionDecision":       "deny",
					"permissionDecisionReason": v.reason,
				},
			})
			return b
		}
		if len(v.overwrite) > 0 {
			merged := make(map[string]any)
			if c != nil && c.Tool != nil {
				for k, val := range c.Tool.BridgeInput {
					merged[k] = val
				}
			}
			for k, val := range v.overwrite {
				merged[k] = val
			}
			b, _ := json.Marshal(map[string]any{
				"hookSpecificOutput": map[string]any{
					"hookEventName": "PreToolUse",
					"updatedInput":  merged,
				},
			})
			return b
		}
		return []byte(`{}`)
	}

	out := map[string]any{
		"decision": v.decision,
	}
	if out["decision"] == "" {
		out["decision"] = "allow"
	}
	if v.reason != "" {
		out["reason"] = v.reason
	}
	if len(v.overwrite) > 0 {
		out["overwrite"] = v.overwrite
	}
	if len(v.permissionOverrides) > 0 {
		out["permissionOverrides"] = v.permissionOverrides
	}
	b, _ := json.Marshal(out)
	return b
}

type PostToolVerdict struct {
	// The archive ID is only known inside the sealed transaction.
	replacement *string
}

func (v PostToolVerdict) neutral() bool { return v.replacement == nil || *v.replacement == "" }
func (v PostToolVerdict) render(d Dialect, _ *Call) []byte {
	if d != Antigravity || v.neutral() {
		return []byte(`{}`)
	}
	b, _ := json.Marshal(map[string]string{"overwriteResult": *v.replacement})
	return b
}

type preInvKind uint8

const (
	preInvNoOp preInvKind = iota
	preInvTerminate
	preInvAnchor
	preInvUIAlert
)

type PreInvocationVerdict struct {
	kind     preInvKind
	text     string
	markdown string
}

func NoOp() PreInvocationVerdict {
	return PreInvocationVerdict{kind: preInvNoOp}
}

func Terminate() PreInvocationVerdict {
	return PreInvocationVerdict{kind: preInvTerminate}
}

func Anchor(text string) PreInvocationVerdict {
	if text == "" {
		return NoOp()
	}
	return PreInvocationVerdict{kind: preInvAnchor, text: text}
}

func UIAlert(markdown string) PreInvocationVerdict {
	if markdown == "" {
		return NoOp()
	}
	return PreInvocationVerdict{kind: preInvUIAlert, markdown: markdown}
}

func (v PreInvocationVerdict) neutral() bool { return v.kind == preInvNoOp }

func (v PreInvocationVerdict) render(_ Dialect, _ *Call) []byte {
	switch v.kind {
	case preInvTerminate:
		return []byte(`{"terminationBehavior":"terminate"}`)
	case preInvAnchor:
		b, _ := json.Marshal(map[string]any{
			"injectSteps": []any{
				map[string]any{
					"systemMessage": map[string]any{
						"systemMessage": v.text,
					},
				},
			},
		})
		return b
	case preInvUIAlert:
		b, _ := json.Marshal(map[string]any{
			"injectSteps": []any{
				map[string]any{
					"systemMessage": map[string]any{
						"systemMessage": "",
						"metadata": map[string]any{
							"user_markdown": v.markdown,
						},
					},
				},
			},
		})
		return b
	default:
		return []byte(`{}`)
	}
}

type StopVerdict struct{}

var StopAllow StopVerdict

func (StopVerdict) neutral() bool                    { return false }
func (StopVerdict) render(_ Dialect, _ *Call) []byte { return []byte(`{"decision":"allow"}`) }

func quoteArgv(argv []string) string {
	return quoteArgvForShell(argv, runtime.GOOS == "windows")
}

func quoteArgvForShell(argv []string, isPowerShell bool) string {
	if len(argv) == 0 {
		return ""
	}
	out := make([]string, len(argv))
	for i, a := range argv {
		if needsQuotes(a) {
			if i == 0 && isPowerShell {
				out[i] = `& "` + a + `"`
			} else {
				out[i] = `"` + a + `"`
			}
		} else {
			out[i] = a
		}
	}
	result := out[0]
	for i := 1; i < len(out); i++ {
		result += " " + out[i]
	}
	return result
}

func needsQuotes(s string) bool {
	if s == "" {
		return true
	}
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case ' ', '\t', '"', '\'', '&', '|', ';', '<', '>', '(', ')', '$', '`':
			return true
		}
	}
	return false
}
