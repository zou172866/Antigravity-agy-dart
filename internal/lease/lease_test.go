package lease

import (
	"encoding/json"
	"strings"
	"testing"
)

func intPtr(v int) *int    { return &v }
func boolPtr(v bool) *bool { return &v }

func TestLeaseJSONParity(t *testing.T) {
	l := Lease{
		V:                1,
		ConversationID:   "conv-1",
		RootSessionID:    "conv-1",
		Phase:            ToolRunning,
		Subphase:         "sync_cmd",
		UpdatedTs:        1000,
		PhaseChangedTs:   900,
		StartedTs:        800,
		LastHeartbeatTs:  1000,
		ActiveTool:       "run_command",
		ActiveToolKind:   "sync_cmd",
		ActiveToolCallID: "tc-1",
		PendingSlowCalls: []SlowCall{},
		InvocationNum:    intPtr(2),
		InitialNumSteps:  intPtr(5),
		Model:            "gemini-4-neon",
		ContextTokens:    150_000,
		CacheTtlSec:      300,
		TtlSource:        "profile",
	}
	b, err := json.Marshal(l)
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("Unmarshal to map failed: %v", err)
	}
	for _, key := range []string{
		"v", "conversationId", "rootSessionId", "parentConversationId",
		"isSubagent", "phase", "subphase", "startedTs", "lastUserTurnTs",
		"lastTurnSynthetic", "phaseChangedTs", "updatedTs", "lastHeartbeatTs",
		"hookEvent", "invocationNum", "initialNumSteps", "activeTool",
		"activeToolKind", "activeToolSummary", "activeToolCallId", "pendingSlowCalls",
		"idleAnchorTs", "cacheOriginTs", "lastLlmStartTs", "stopReason", "ackedUntilTs",
		"model", "contextTokens",
	} {
		if _, ok := m[key]; !ok {
			t.Errorf("missing expected JSON key %q", key)
		}
	}
	if m["phase"] != "TOOL_RUNNING" {
		t.Errorf("phase = %v, want TOOL_RUNNING", m["phase"])
	}
	if _, hasBattle := m["battleWorkerConfirmed"]; hasBattle {
		t.Errorf("battleWorkerConfirmed should be omitted when false")
	}

	var roundTrip Lease
	if err := json.Unmarshal(b, &roundTrip); err != nil {
		t.Fatalf("Unmarshal round-trip failed: %v", err)
	}
	if roundTrip.Phase != ToolRunning || roundTrip.ConversationID != "conv-1" || *roundTrip.InvocationNum != 2 {
		t.Fatalf("round-trip mismatch: %+v", roundTrip)
	}
}

func TestEnumUnmarshalRejectsUnknown(t *testing.T) {
	var p Phase
	if err := json.Unmarshal([]byte(`"BOGUS"`), &p); err == nil {
		t.Fatalf("expected error for unknown Phase, got nil (phase=%v)", p)
	}
	if err := json.Unmarshal([]byte(`""`), &p); err == nil {
		t.Fatalf("expected error for empty Phase, got nil (phase=%v)", p)
	}
	if err := json.Unmarshal([]byte(`"TOOL_RUNNING"`), &p); err != nil || p != ToolRunning {
		t.Fatalf("expected valid Phase TOOL_RUNNING, got phase=%v err=%v", p, err)
	}

	var s Severity
	if err := json.Unmarshal([]byte(`"bogus"`), &s); err == nil {
		t.Fatalf("expected error for unknown Severity, got nil (severity=%v)", s)
	}
	if err := json.Unmarshal([]byte(`""`), &s); err == nil {
		t.Fatalf("expected error for empty Severity, got nil (severity=%v)", s)
	}
	if err := json.Unmarshal([]byte(`"stalled"`), &s); err != nil || s != SeverityStalled {
		t.Fatalf("expected valid Severity stalled, got severity=%v err=%v", s, err)
	}

	var omitted struct {
		Phase    Phase    `json:"phase"`
		Severity Severity `json:"severity"`
	}
	if err := json.Unmarshal([]byte(`{}`), &omitted); err != nil || omitted.Phase != Idle || omitted.Severity != SeverityIdle {
		t.Fatalf("expected omitted fields to remain zero values, got %+v err=%v", omitted, err)
	}
}

func TestClassifyTool(t *testing.T) {
	tests := []struct {
		name string
		tool string
		args ToolArgs
		kind string
		isBg bool
		tier int
		bare string
	}{
		{"sync run_command", "run_command", ToolArgs{"CommandLine": "go test ./...", "WaitMsBeforeAsync": 10000}, "sync_cmd", false, 3, "run_command"},
		{"async run_command", "run_command", ToolArgs{"CommandLine": "npm run dev", "WaitMsBeforeAsync": 500}, "async_cmd", true, 4, "run_command"},
		{"daemon run_command", "run_command", ToolArgs{"CommandLine": "server", "IsDaemon": true}, "async_cmd", true, 4, "run_command"},
		{"read_file", "read_file", ToolArgs{"Path": "/repo/a/b.go"}, "read", false, 1, "read_file"},
		{"invoke_subagent", "invoke_subagent", ToolArgs{"Prompt": "check"}, "subagent", true, 4, "invoke_subagent"},
		{"run_workflow", "run_workflow", ToolArgs{"Description": "fanout"}, "subagent", true, 4, "run_workflow"},
		{"schedule", "schedule", ToolArgs{"Prompt": "tick"}, "subagent", true, 4, "schedule"},
		{"manage_task", "manage_task", ToolArgs{"Action": "status", "TaskId": "t1"}, "subagent", true, 4, "manage_task"},
		{"swarm add is bg", "swarm", ToolArgs{"action": "add", "name": "w1"}, "subagent", true, 4, "swarm"},
		{"swarm status is host", "swarm", ToolArgs{"action": "status"}, "host", false, 1, "swarm"},
		{"apply_edits with verify is mcp_long", "mcp_agy-dart_fast_apply_edits", ToolArgs{"verify": "go test ./..."}, "mcp_long", false, 3, "apply_edits"},
		{"apply_edits without verify is mcp", "mcp_agy-dart_fast_apply_edits", ToolArgs{}, "mcp", false, 2, "apply_edits"},
		{"call_mcp_tool ctx_execute", "call_mcp_tool", ToolArgs{"ServerName": "agy-dart_context", "ToolName": "ctx_execute", "Arguments": `{"intent":"parse"}`}, "mcp_long", false, 3, "ctx_execute"},
		{"call_mcp_tool read_slices", "call_mcp_tool", ToolArgs{"ServerName": "agy-dart_fast", "ToolName": "read_slices", "Arguments": `{}`}, "mcp", false, 2, "read_slices"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ClassifyTool(tc.tool, tc.args)
			if got.Kind != tc.kind || got.IsBackground != tc.isBg || got.Tier != tc.tier || got.Name != tc.bare {
				t.Errorf("ClassifyTool(%q) = %+v, want kind=%q bg=%v tier=%d name=%q",
					tc.tool, got, tc.kind, tc.isBg, tc.tier, tc.bare)
			}
		})
	}
}

func TestTransitionsAndTLAInvariants(t *testing.T) {
	t.Run("PreInvocation Turn0 and mid-turn", func(t *testing.T) {
		var l Lease
		l, changed := Transition(l, PreInvocation{InvocationNum: intPtr(0), UserInput: "hello", Model: "gemini-4-neon"}, 1000)
		if !changed || l.Phase != LLMInflight || l.Subphase != "reasoning" || l.StartedTs != 1000 || l.LastUserTurnTs != 1000 {
			t.Fatalf("unexpected Turn0 state: changed=%v %+v", changed, l)
		}
		l, changed = Transition(l, PreInvocation{InvocationNum: intPtr(1), ContextTokens: 300_000}, 2000)
		if !changed || l.StartedTs != 1000 || l.Subphase != "reasoning_compound" || l.UpdatedTs != 2000 {
			t.Fatalf("unexpected mid-turn state: changed=%v %+v", changed, l)
		}
	})

	t.Run("Slow-tool preservation across concurrent fast read", func(t *testing.T) {
		l := Lease{Phase: LLMInflight, StartedTs: 1000, UpdatedTs: 1000}
		slow := ClassifyTool("run_command", ToolArgs{"CommandLine": "go test ./...", "WaitMsBeforeAsync": 10000})
		l, _ = Transition(l, PreToolUse{Allowed: true, ToolCallID: "slow-1", Tool: slow}, 2000)
		if l.Phase != ToolRunning || len(l.PendingSlowCalls) != 1 {
			t.Fatalf("expected ToolRunning with 1 pending slow call, got %+v", l)
		}

		fast := ClassifyTool("read_file", ToolArgs{"Path": "a.go"})
		l, changed := Transition(l, PreToolUse{Allowed: true, ToolCallID: "fast-1", Tool: fast}, 3000)
		if !changed || l.Phase != ToolRunning || l.ActiveTool != "run_command" || l.ActiveToolCallID != "slow-1" {
			t.Fatalf("expected slow tool preserved on fast PreToolUse, got %+v", l)
		}

		l, changed = Transition(l, PostToolUse{ToolCallID: "fast-1", Tool: fast}, 4000)
		if !changed || l.Phase != ToolRunning || l.ActiveTool != "run_command" {
			t.Fatalf("expected slow tool preserved on fast PostToolUse, got %+v", l)
		}

		l, changed = Transition(l, PostToolUse{ToolCallID: "slow-1", Tool: slow}, 5000)
		if !changed || l.Phase != LLMInflight || l.ActiveTool != "" || len(l.PendingSlowCalls) != 0 {
			t.Fatalf("expected transition to LLMInflight when slow-1 finishes, got %+v", l)
		}
	})

	t.Run("PendingSlowCalls capped at MaxPendingSlowCalls (8)", func(t *testing.T) {
		l := Lease{Phase: LLMInflight, StartedTs: 1000, UpdatedTs: 1000}
		slow := ClassifyTool("run_command", ToolArgs{"CommandLine": "sleep 1", "WaitMsBeforeAsync": 10000})
		for i := 1; i <= 10; i++ {
			id := "slow-" + string(rune('a'+i))
			l, _ = Transition(l, PreToolUse{Allowed: true, ToolCallID: id, Tool: slow}, int64(1000+i*100))
		}
		if len(l.PendingSlowCalls) != MaxPendingSlowCalls {
			t.Fatalf("PendingSlowCalls len = %d, want %d", len(l.PendingSlowCalls), MaxPendingSlowCalls)
		}
	})

	t.Run("PreToolUse deny transitions to LLMInflight or falls back to other slow call", func(t *testing.T) {
		l := Lease{Phase: LLMInflight, StartedTs: 1000, UpdatedTs: 1000}
		slow1 := ClassifyTool("run_command", ToolArgs{"CommandLine": "cmd1", "WaitMsBeforeAsync": 10000})
		slow2 := ClassifyTool("run_command", ToolArgs{"CommandLine": "cmd2", "WaitMsBeforeAsync": 10000})
		l, _ = Transition(l, PreToolUse{Allowed: true, ToolCallID: "s1", Tool: slow1}, 2000)
		l, _ = Transition(l, PreToolUse{Allowed: true, ToolCallID: "s2", Tool: slow2}, 2500)

		l, changed := Transition(l, PreToolUse{Allowed: false, ToolCallID: "s2", Tool: slow2}, 3000)
		if !changed || l.Phase != ToolRunning || l.ActiveToolCallID != "s1" {
			t.Fatalf("expected fallback to s1 on deny of s2, got %+v", l)
		}

		l, changed = Transition(l, PreToolUse{Allowed: false, ToolCallID: "s1", Tool: slow1}, 4000)
		if !changed || l.Phase != LLMInflight || len(l.PendingSlowCalls) != 0 {
			t.Fatalf("expected LLMInflight on deny of last slow call, got %+v", l)
		}
	})

	t.Run("Stop subphases: stopped vs stopped_bg_pending vs abort", func(t *testing.T) {
		l := Lease{Phase: LLMInflight, StartedTs: 1000, LastLlmStartTs: 1200, UpdatedTs: 1200}
		l1, _ := Transition(l, Stop{Reason: "end_turn", FullyIdle: boolPtr(false)}, 2000)
		if l1.Phase != Idle || l1.Subphase != "stopped_bg_pending" || l1.CacheOriginTs != 1200 {
			t.Fatalf("expected stopped_bg_pending with causal origin 1200, got %+v", l1)
		}

		l2, _ := Transition(l, Stop{Reason: "EXECUTOR_TERMINATION_REASON_USER_CANCELED", FullyIdle: boolPtr(false)}, 2000)
		if l2.Phase != Idle || l2.Subphase != "stopped" {
			t.Fatalf("abort must force subphase=stopped, got %+v", l2)
		}
	})

	t.Run("TLA NoLatePostWakeIdle: late PostToolUse vetoed when IDLE and updatedTs >= eventTs", func(t *testing.T) {
		stopped := Lease{
			Phase:        Idle,
			Subphase:     "stopped",
			HookEvent:    "Stop",
			UpdatedTs:    5000,
			IdleAnchorTs: 5000,
		}
		readTool := ClassifyTool("read_file", ToolArgs{"Path": "x.go"})
		next, changed := Transition(stopped, PostToolUse{ToolCallID: "r1", Tool: readTool, EventTs: 4500}, 5100)
		if changed || next.Phase != Idle {
			t.Fatalf("late PostToolUse must be vetoed (changed=false, phase=IDLE), got changed=%v phase=%v", changed, next.Phase)
		}
	})

	t.Run("TLA NoStaleCasOverwrite: SidecarHeal and StaleRetire CAS", func(t *testing.T) {
		active := Lease{Phase: LLMInflight, UpdatedTs: 3000, LastLlmStartTs: 2800}

		if _, changed := Transition(active, SidecarHeal{ExpectUpdatedTs: 2999, ExpectPhase: LLMInflight}, 4000); changed {
			t.Fatal("SidecarHeal with stale updatedTs must return changed=false")
		}
		if _, changed := Transition(active, SidecarHeal{ExpectUpdatedTs: 3000, ExpectPhase: ToolRunning}, 4000); changed {
			t.Fatal("SidecarHeal with mismatched phase must return changed=false")
		}
		if _, changed := Transition(active, StaleRetire{ExpectUpdatedTs: 2999, ExpectPhase: LLMInflight}, 4000); changed {
			t.Fatal("StaleRetire with stale updatedTs must return changed=false")
		}

		healed, changed := Transition(active, SidecarHeal{ExpectUpdatedTs: 3000, ExpectPhase: LLMInflight}, 4000)
		if !changed || healed.Phase != Idle || healed.Subphase != "self_healed" || healed.CacheOriginTs != 2800 {
			t.Fatalf("SidecarHeal CAS match failed: changed=%v %+v", changed, healed)
		}

		retired, changed := Transition(active, StaleRetire{ExpectUpdatedTs: 3000, ExpectPhase: LLMInflight, Cause: "orphan_turn0_abandoned"}, 4000)
		if !changed || retired.Phase != Idle || retired.Subphase != "stale_cleanup" || retired.StopReason != "orphan_turn0_abandoned" {
			t.Fatalf("StaleRetire CAS match failed: changed=%v %+v", changed, retired)
		}
	})

	t.Run("UserClear", func(t *testing.T) {
		active := Lease{Phase: ToolRunning, ActiveTool: "run_command", UpdatedTs: 3000}
		cleared, changed := Transition(active, UserClear{Disabled: true}, 4000)
		if !changed || cleared.Phase != Idle || cleared.StopReason != "watchdog_disabled" {
			t.Fatalf("UserClear failed: %+v", cleared)
		}
	})
}

func TestThresholdsAndAssess(t *testing.T) {
	cfg := ThresholdConfig{}
	obs := Observation{}

	cases := []struct {
		name        string
		lease       Lease
		wantStalled int
		wantSuspect int
	}{
		{"idle", Lease{Phase: Idle}, 0, 0},
		{"subagent_bg", Lease{Phase: SubagentBG}, 1200, 720},
		{"tool_sync_cmd", Lease{Phase: ToolRunning, ActiveToolKind: "sync_cmd", ActiveTool: "run_command"}, 300, 180},
		{"tool_read", Lease{Phase: ToolRunning, ActiveToolKind: "read", ActiveTool: "read_file"}, 90, 54},
		{"llm_low", Lease{Phase: LLMInflight, ContextTokens: 10_000}, 120, 72},
		{"llm_high_ctx", Lease{Phase: LLMInflight, ContextTokens: 130_000}, 240, 144},
		{"llm_compact", Lease{Phase: LLMInflight, IsCompactCmd: true}, 240, 144},
		{"llm_multimodal", Lease{Phase: LLMInflight, ContextTokens: 160_000, MediaCount: 1}, 360, 216},
		{"llm_ultra_high", Lease{Phase: LLMInflight, ContextTokens: 260_000}, 600, 360},
		{"llm_reasoning", Lease{Phase: LLMInflight, Model: "gemini-4-neon"}, 600, 360},
		{"llm_compound", Lease{Phase: LLMInflight, Model: "gemini-4-neon", ContextTokens: 260_000}, 900, 540},
		{"llm_500k", Lease{Phase: LLMInflight, ContextTokens: 500_000}, 900, 540},
		{"llm_subagent_floor", Lease{Phase: LLMInflight, IsSubagent: true, ContextTokens: 10_000}, 1200, 720},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stalled, suspect := Thresholds(tc.lease, obs, cfg)
			if stalled != tc.wantStalled || suspect != tc.wantSuspect {
				t.Errorf("Thresholds = (%d, %d), want (%d, %d)", stalled, suspect, tc.wantStalled, tc.wantSuspect)
			}
		})
	}

	t.Run("Assess severity, snooze, sleep grace, non-hook progress", func(t *testing.T) {
		l := Lease{
			ConversationID:  "c1",
			Phase:           LLMInflight,
			PhaseChangedTs:  1000,
			LastHeartbeatTs: 1000,
			ContextTokens:   10_000,
		}

		a := Assess(l, Observation{}, cfg, 51_000)
		if a.Severity != SeverityActive || a.SilentSec != 50 {
			t.Fatalf("expected Active at 50s, got %+v", a)
		}

		a = Assess(l, Observation{}, cfg, 81_000)
		if a.Severity != SeveritySuspect || a.Raw != SeveritySuspect || !strings.Contains(a.IncidentKey, "c1:1000:LLM_INFLIGHT:suspect:") {
			t.Fatalf("expected Suspect at 80s, got %+v", a)
		}

		a = Assess(l, Observation{}, cfg, 126_000)
		if a.Severity != SeverityStalled || a.Raw != SeverityStalled {
			t.Fatalf("expected Stalled at 125s, got %+v", a)
		}

		snoozed := l
		snoozed.AckedUntilTs = 200_000
		a = Assess(snoozed, Observation{}, cfg, 126_000)
		if a.Severity != SeveritySnoozed || a.Raw != SeverityStalled {
			t.Fatalf("expected Snoozed (raw Stalled), got %+v", a)
		}

		a = Assess(l, Observation{SleepGraceMs: 100_000}, cfg, 126_000)
		if a.Severity != SeverityActive || a.SilentSec != 25 {
			t.Fatalf("expected Active (25s) with SleepGraceMs, got %+v", a)
		}

		a = Assess(l, Observation{TranscriptGrowthTs: 120_000}, cfg, 126_000)
		if a.Severity != SeverityActive || a.SilentSec != 6 {
			t.Fatalf("expected Active (6s) with TranscriptGrowthTs, got %+v", a)
		}
	})
}
