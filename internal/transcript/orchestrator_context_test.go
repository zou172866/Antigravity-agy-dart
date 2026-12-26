package transcript

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agy-dart/internal/pathutil"
)

func orchNow() time.Time {
	return time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
}

func orchMain(tokens int, extra ...map[string]any) map[string]any {
	row := map[string]any{
		"type":              "PLANNER_RESPONSE",
		"model":             "gemini-pro-orchestrator",
		"input_tokens":      tokens,
		"cache_read_tokens": 0,
		"output_tokens":     12,
	}
	for _, ex := range extra {
		for k, v := range ex {
			row[k] = v
		}
	}
	return row
}

func orchWorker(tokens int, extra ...map[string]any) map[string]any {
	merged := []map[string]any{{"isSubagent": true, "model": "claude-sonnet-4-5"}}
	merged = append(merged, extra...)
	return orchMain(tokens, merged...)
}

func orchAnalyze(t *testing.T, rows ...map[string]any) Diagnosis {
	t.Helper()
	now := orchNow()
	raw := make([]json.RawMessage, 0, len(rows))
	for i, r := range rows {
		cp := make(map[string]any, len(r)+2)
		cp["step_index"] = i
		cp["created_at"] = now.Add(time.Duration(-60+i*10) * time.Second).Format(time.RFC3339)
		for k, v := range r {
			cp[k] = v
		}
		b, err := json.Marshal(cp)
		if err != nil {
			t.Fatalf("marshal row %d: %v", i, err)
		}
		raw = append(raw, b)
	}
	return AnalyzeSteps(raw, AnalyzeOptions{Now: now})
}

func TestOrchestratorWorkerUsageCountsWithoutReplacingActiveContext(t *testing.T) {
	root := orchMain(138000)
	child := orchWorker(8400)
	before := orchAnalyze(t, root)
	childOnly := orchAnalyze(t, child)
	mixed := orchAnalyze(t, root, child)

	if mixed.CurrentContextTokens != 138000 {
		t.Fatalf("CurrentContextTokens=%d, want 138000", mixed.CurrentContextTokens)
	}
	if mixed.CurrentModel != "gemini-pro-orchestrator" {
		t.Fatalf("CurrentModel=%q, want gemini-pro-orchestrator", mixed.CurrentModel)
	}
	if mixed.ModelProfile.WindowTokens != before.ModelProfile.WindowTokens {
		t.Fatalf("WindowTokens=%d, want %d", mixed.ModelProfile.WindowTokens, before.ModelProfile.WindowTokens)
	}
	if mixed.CompactionCount != 0 {
		t.Fatalf("CompactionCount=%d, want 0", mixed.CompactionCount)
	}
	if mixed.TurnsWithUsage != 2 {
		t.Fatalf("TurnsWithUsage=%d, want 2", mixed.TurnsWithUsage)
	}
	if mixed.UncachedInputTokensTotal != 146400 {
		t.Fatalf("UncachedInputTokensTotal=%d, want 146400", mixed.UncachedInputTokensTotal)
	}
	if mixed.OutputTokensTotal != 24 {
		t.Fatalf("OutputTokensTotal=%d, want 24", mixed.OutputTokensTotal)
	}
	if diff := math.Abs(mixed.EstimatedCostUSD - before.EstimatedCostUSD - childOnly.EstimatedCostUSD); diff >= 1e-6 {
		t.Fatalf("EstimatedCostUSD delta mismatch: mixed=%v before=%v child=%v diff=%v",
			mixed.EstimatedCostUSD, before.EstimatedCostUSD, childOnly.EstimatedCostUSD, diff)
	}

	afterRoot := orchAnalyze(t, root, orchMain(139000))
	if afterRoot.CurrentContextTokens != 139000 {
		t.Fatalf("afterRoot CurrentContextTokens=%d, want 139000", afterRoot.CurrentContextTokens)
	}
	mixedAfter := orchAnalyze(t, root, child, orchMain(139000))
	if mixedAfter.CurrentContextTokens != 139000 {
		t.Fatalf("mixedAfter CurrentContextTokens=%d, want 139000", mixedAfter.CurrentContextTokens)
	}
}

func TestOrchestratorWorkerLimitsAndWatermarksStayLocal(t *testing.T) {
	root := orchMain(6000, map[string]any{"maxTokenLimit": 512000, "maxOutputTokens": 8192})
	child := orchMain(477000, map[string]any{"source": "SUBAGENT", "maxTokenLimit": 1000000, "maxOutputTokens": 16384})

	mixed := orchAnalyze(t, root, child, orchWorker(0))
	if mixed.CurrentContextTokens != 6000 {
		t.Fatalf("CurrentContextTokens=%d, want 6000", mixed.CurrentContextTokens)
	}
	if mixed.ModelProfile.WindowTokens != 512000 {
		t.Fatalf("WindowTokens=%d, want 512000", mixed.ModelProfile.WindowTokens)
	}
	if mixed.ModelProfile.ReservedOutputTokens != 8192 {
		t.Fatalf("ReservedOutputTokens=%d, want 8192", mixed.ModelProfile.ReservedOutputTokens)
	}
	if mixed.Watermark != "ok" {
		t.Fatalf("Watermark=%q, want ok", mixed.Watermark)
	}

	workerFirst := orchAnalyze(t, child, orchMain(6000))
	if workerFirst.ModelProfile.WindowTokens != 512000 {
		t.Fatalf("workerFirst WindowTokens=%d, want 512000", workerFirst.ModelProfile.WindowTokens)
	}

	workerOnly := orchAnalyze(t, child)
	if workerOnly.CurrentContextTokens != 477000 {
		t.Fatalf("workerOnly CurrentContextTokens=%d, want 477000", workerOnly.CurrentContextTokens)
	}
	if workerOnly.ModelProfile.WindowTokens != 1000000 {
		t.Fatalf("workerOnly WindowTokens=%d, want 1000000", workerOnly.ModelProfile.WindowTokens)
	}
}

func TestOrchestratorNamedPrimaryAndExplicitlyTaggedChild(t *testing.T) {
	root := orchMain(138000, map[string]any{"agent": "orchestrator"})
	child := orchWorker(8400, map[string]any{"agent_name": "orchestrator"})

	if IsSubagentStepMap(root) {
		t.Fatalf("expected PLANNER_RESPONSE with agent=orchestrator to be primary")
	}
	if !IsSubagentStepMap(child) {
		t.Fatalf("expected isSubagent=true with agent_name=orchestrator to be subagent")
	}
	if !IsSubagentStepMap(orchMain(1, map[string]any{"agent_name": "Orchestrator", "subagentId": "child"})) {
		t.Fatalf("expected subagentId to override agent_name=Orchestrator")
	}
	if !IsSubagentStepMap(map[string]any{"type": "USER_INPUT", "agent": "orchestrator"}) {
		t.Fatalf("expected non-planner USER_INPUT with agent=orchestrator to remain subagent")
	}

	mixed := orchAnalyze(t, root, child)
	if mixed.CurrentContextTokens != 138000 {
		t.Fatalf("mixed CurrentContextTokens=%d, want 138000", mixed.CurrentContextTokens)
	}
	if mixed.CompactionCount != 0 {
		t.Fatalf("mixed CompactionCount=%d, want 0", mixed.CompactionCount)
	}

	if (&rawStepLine{Type: "PLANNER_RESPONSE", Agent: "orchestrator"}).isSubagent() {
		t.Fatalf("rawStepLine PLANNER_RESPONSE agent=orchestrator should be primary")
	}
	if !(&rawStepLine{Type: "USER_INPUT", Agent: "orchestrator"}).isSubagent() {
		t.Fatalf("rawStepLine USER_INPUT agent=orchestrator should be subagent")
	}
	if !(&rawStepLine{Type: "PLANNER_RESPONSE", AgentName: "Orchestrator", SubIDC: "child"}).isSubagent() {
		t.Fatalf("rawStepLine subagentId should override agent_name=Orchestrator")
	}

	dir := t.TempDir()
	mixedPath := filepath.Join(dir, "mixed.jsonl")
	var sb strings.Builder
	for i, r := range []map[string]any{root, child} {
		cp := make(map[string]any, len(r)+1)
		cp["step_index"] = i
		for k, v := range r {
			cp[k] = v
		}
		b, _ := json.Marshal(cp)
		sb.Write(b)
		sb.WriteByte('\n')
	}
	if err := os.WriteFile(mixedPath, []byte(sb.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	tail, err := ReadTail(pathutil.Abs(mixedPath), 4096)
	if err != nil {
		t.Fatal(err)
	}
	if tail.Model != "gemini-pro-orchestrator" || tail.Usage.ContextTokens != 138000 {
		t.Fatalf("mixed ReadTail got model=%q ctx=%d, want gemini-pro-orchestrator / 138000",
			tail.Model, tail.Usage.ContextTokens)
	}

	workerPath := filepath.Join(dir, "worker.jsonl")
	wb, _ := json.Marshal(child)
	if err := os.WriteFile(workerPath, append(wb, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	wtail, err := ReadTail(pathutil.Abs(workerPath), 4096)
	if err != nil {
		t.Fatal(err)
	}
	if wtail.Model != "claude-sonnet-4-5" || wtail.Usage.ContextTokens != 8400 {
		t.Fatalf("worker-only ReadTail got model=%q ctx=%d, want claude-sonnet-4-5 / 8400",
			wtail.Model, wtail.Usage.ContextTokens)
	}
}

func TestOrchestratorWorkerCannotEndOrMaskPrimaryCompaction(t *testing.T) {
	root := orchMain(155000)
	child := orchWorker(8400)
	compact := map[string]any{"type": "USER_INPUT", "content": "/compact"}
	after := orchMain(4500)

	pending := orchAnalyze(t, root, compact, child)
	baseline := orchAnalyze(t, root, compact)
	if pending.CurrentContextTokens != baseline.CurrentContextTokens {
		t.Fatalf("pending CurrentContextTokens=%d, want %d", pending.CurrentContextTokens, baseline.CurrentContextTokens)
	}

	for _, tc := range []struct {
		name string
		rows []map[string]any
	}{
		{"slash_compact_then_worker_then_after", []map[string]any{root, compact, child, after, orchWorker(42000)}},
		{"drop_with_worker_between", []map[string]any{root, child, after, orchWorker(42000)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := orchAnalyze(t, tc.rows...)
			if res.CurrentContextTokens != 4500 {
				t.Fatalf("CurrentContextTokens=%d, want 4500", res.CurrentContextTokens)
			}
			if res.CompactionCount != 1 {
				t.Fatalf("CompactionCount=%d, want 1", res.CompactionCount)
			}
			if res.LatestCompaction == nil {
				t.Fatalf("LatestCompaction is nil")
			}
			if res.LatestCompaction.PrevCtxTokens != 155000 || res.LatestCompaction.CurrCtxTokens != 4500 {
				t.Fatalf("LatestCompaction=(%d->%d), want (155000->4500)",
					res.LatestCompaction.PrevCtxTokens, res.LatestCompaction.CurrCtxTokens)
			}
		})
	}
}

func TestOrchestratorPrimaryUsageMatchesBetweenAnalyzeAndTail(t *testing.T) {
	worker := orchWorker(50000)
	cases := []struct {
		name          string
		rows          []map[string]any
		wantDiagModel string
		wantDiagCtx   int
		wantTailModel string
		wantTailCtx   int
	}{
		{
			name: "zero_context_planner_output_only",
			rows: []map[string]any{
				orchMain(0, map[string]any{"output_tokens": 10}),
				worker,
			},
			// Upstream 693cef1 selectContextOwner: a primary planner owns context even without usage.
			wantDiagModel: "gemini-pro-orchestrator",
			wantDiagCtx:   0,
			wantTailModel: "claude-sonnet-4-5",
			wantTailCtx:   50000,
		},
		{
			name: "checkpoint_usage_excluded",
			rows: []map[string]any{
				{
					"type":          "CHECKPOINT",
					"model":         "gemini-pro-orchestrator",
					"input_tokens":  9999,
					"output_tokens": 50,
				},
				worker,
			},
			wantDiagModel: "claude-sonnet-4-5",
			wantDiagCtx:   50000,
			wantTailModel: "claude-sonnet-4-5",
			wantTailCtx:   50000,
		},
	}

	dir := t.TempDir()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			diag := orchAnalyze(t, tc.rows...)
			if diag.CurrentModel != tc.wantDiagModel || diag.CurrentContextTokens != tc.wantDiagCtx {
				t.Fatalf("AnalyzeSteps got model=%q ctx=%d, want %s / %d",
					diag.CurrentModel, diag.CurrentContextTokens, tc.wantDiagModel, tc.wantDiagCtx)
			}

			path := filepath.Join(dir, tc.name+".jsonl")
			var sb strings.Builder
			for i, r := range tc.rows {
				cp := make(map[string]any, len(r)+1)
				cp["step_index"] = i
				for k, v := range r {
					cp[k] = v
				}
				b, err := json.Marshal(cp)
				if err != nil {
					t.Fatalf("marshal row %d: %v", i, err)
				}
				sb.Write(b)
				sb.WriteByte('\n')
			}
			if err := os.WriteFile(path, []byte(sb.String()), 0o600); err != nil {
				t.Fatal(err)
			}

			tail, err := ReadTail(pathutil.Abs(path), 4096)
			if err != nil {
				t.Fatal(err)
			}
			if tail.Model != tc.wantTailModel || tail.Usage.ContextTokens != tc.wantTailCtx {
				t.Fatalf("ReadTail got model=%q ctx=%d out=%d, want %s / %d",
					tail.Model, tail.Usage.ContextTokens, tail.Usage.OutputTokens, tc.wantTailModel, tc.wantTailCtx)
			}
		})
	}
}

func TestNonPlannerStepsDoNotOverwriteModelOrUsage(t *testing.T) {
	cases := []struct {
		name      string
		rows      []map[string]any
		wantModel string
		wantCtx   int
	}{
		{
			name: "tool_result_after_primary",
			rows: []map[string]any{
				orchMain(6000, map[string]any{"maxTokenLimit": 512000}),
				{
					"type":          "TOOL_RESULT",
					"model":         "fake-tool-model",
					"input_tokens":  12000,
					"output_tokens": 5,
					"content":       strings.Repeat("x", 5000),
				},
			},
			wantModel: "gemini-pro-orchestrator",
			wantCtx:   6000,
		},
		{
			name: "trailing_tool_result_after_worker",
			rows: []map[string]any{
				orchWorker(50000),
				{
					"type":          "TOOL_RESULT",
					"model":         "bogus-tool-model",
					"input_tokens":  77777,
					"output_tokens": 11,
					"content":       "done",
				},
			},
			wantModel: "claude-sonnet-4-5",
			wantCtx:   50000,
		},
	}

	dir := t.TempDir()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			diag := orchAnalyze(t, tc.rows...)
			if diag.CurrentModel != tc.wantModel || diag.CurrentContextTokens != tc.wantCtx {
				t.Fatalf("AnalyzeSteps got model=%q ctx=%d, want %q / %d",
					diag.CurrentModel, diag.CurrentContextTokens, tc.wantModel, tc.wantCtx)
			}

			path := filepath.Join(dir, tc.name+".jsonl")
			var sb strings.Builder
			for i, r := range tc.rows {
				cp := make(map[string]any, len(r)+1)
				cp["step_index"] = i
				for k, v := range r {
					cp[k] = v
				}
				b, err := json.Marshal(cp)
				if err != nil {
					t.Fatalf("marshal row %d: %v", i, err)
				}
				sb.Write(b)
				sb.WriteByte('\n')
			}
			if err := os.WriteFile(path, []byte(sb.String()), 0o600); err != nil {
				t.Fatal(err)
			}
			tail, err := ReadTail(pathutil.Abs(path), 4096)
			if err != nil {
				t.Fatal(err)
			}
			if tail.Model != tc.wantModel || tail.Usage.ContextTokens != tc.wantCtx {
				t.Fatalf("ReadTail got model=%q ctx=%d, want %q / %d",
					tail.Model, tail.Usage.ContextTokens, tc.wantModel, tc.wantCtx)
			}
		})
	}
}

func TestOrchestratorAssistantRoleAndCortexPrefixIsolation(t *testing.T) {
	worker := map[string]any{
		"type":          "PLANNER_RESPONSE",
		"source":        "SUBAGENT",
		"agent_name":    "worker",
		"model":         "claude-sonnet-4-5",
		"input_tokens":  180000,
		"output_tokens": 30,
	}
	cases := []struct {
		name    string
		primary map[string]any
	}{
		{
			name: "role_assistant",
			primary: map[string]any{
				"role":          "assistant",
				"model":         "gemini-pro-orchestrator",
				"maxTokenLimit": 512000,
				"input_tokens":  6000,
				"output_tokens": 20,
			},
		},
		{
			name: "type_assistant",
			primary: map[string]any{
				"type":          "ASSISTANT",
				"model":         "gemini-pro-orchestrator",
				"maxTokenLimit": 512000,
				"input_tokens":  6000,
				"output_tokens": 20,
			},
		},
		{
			name: "cortex_step_type_planner_response",
			primary: map[string]any{
				"type":          "CORTEX_STEP_TYPE_PLANNER_RESPONSE",
				"agent":         "orchestrator",
				"model":         "gemini-pro-orchestrator",
				"maxTokenLimit": 512000,
				"input_tokens":  6000,
				"output_tokens": 20,
			},
		},
	}

	if IsSubagentStepMap(cases[2].primary) {
		t.Fatal("IsSubagentStepMap misclassified orchestrator CORTEX_STEP_TYPE_PLANNER_RESPONSE as subagent")
	}
	if (&rawStepLine{Type: "CORTEX_STEP_TYPE_PLANNER_RESPONSE", Agent: "orchestrator"}).isSubagent() {
		t.Fatal("rawStepLine.isSubagent misclassified orchestrator CORTEX_STEP_TYPE_PLANNER_RESPONSE as subagent")
	}

	dir := t.TempDir()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rows := []map[string]any{tc.primary, worker}
			diag := orchAnalyze(t, rows...)
			if diag.CurrentModel != "gemini-pro-orchestrator" || diag.CurrentContextTokens != 6000 || diag.ModelProfile.WindowTokens != 512000 {
				t.Fatalf("AnalyzeSteps got model=%q ctx=%d win=%d, want gemini-pro-orchestrator/6000/512000",
					diag.CurrentModel, diag.CurrentContextTokens, diag.ModelProfile.WindowTokens)
			}
			path := filepath.Join(dir, tc.name+".jsonl")
			var sb strings.Builder
			for i, r := range rows {
				cp := make(map[string]any, len(r)+1)
				cp["step_index"] = i
				for k, v := range r {
					cp[k] = v
				}
				b, _ := json.Marshal(cp)
				sb.Write(b)
				sb.WriteByte('\n')
			}
			if err := os.WriteFile(path, []byte(sb.String()), 0o600); err != nil {
				t.Fatal(err)
			}
			tail, err := ReadTail(pathutil.Abs(path), 4096)
			if err != nil {
				t.Fatal(err)
			}
			if tail.Model != "gemini-pro-orchestrator" || tail.Usage.ContextTokens != 6000 {
				t.Fatalf("ReadTail got model=%q ctx=%d, want gemini-pro-orchestrator/6000",
					tail.Model, tail.Usage.ContextTokens)
			}
		})
	}
}

func TestHeliumWindowAndGemini4BracketBoundaries(t *testing.T) {
	for _, effort := range []string{"medium", "high", "xhigh"} {
		root := orchMain(255488, map[string]any{"model": "gemini-helium-" + effort})
		worker := orchWorker(375069, map[string]any{"model": "gemini-neon-high", "maxTokenLimit": 1000000})
		for _, diag := range []Diagnosis{orchAnalyze(t, root), orchAnalyze(t, root, worker)} {
			if diag.ModelProfile.WindowTokens != 512000 || diag.CurrentContextTokens != 255488 || diag.Watermark != "ok" || diag.CompactionCount != 0 {
				t.Fatalf("helium %s mismatch: %+v", effort, diag)
			}
		}
	}
	if got := orchAnalyze(t, orchMain(10000, map[string]any{"model": "gemini-helium-high", "maxTokenLimit": 320000})).ModelProfile.WindowTokens; got != 320000 {
		t.Fatalf("expected explicit maxTokenLimit 320000, got %d", got)
	}
	if got := orchAnalyze(t, orchMain(10000, map[string]any{"model": "gemini-helium-1m"})).ModelProfile.WindowTokens; got != 1000000 {
		t.Fatalf("expected gemini-helium-1m window 1000000, got %d", got)
	}
	if got := orchAnalyze(t, orchMain(10000, map[string]any{"model": "gemini-heliumx"})).ModelProfile.WindowTokens; got != 200000 {
		t.Fatalf("expected gemini-heliumx default window 200000, got %d", got)
	}
	for _, tc := range []struct {
		model  string
		wantID string
		wantW  int
	}{
		{"google/carbon[1m]", "gemini-4-1m", 1000000},
		{"gemini-helium[1m]", "gemini-4-1m", 1000000},
		{"gemini-helium(high)", "gemini-4-512k", 512000},
	} {
		prof := ResolveModelProfile(tc.model)
		if prof.ID != tc.wantID || prof.WindowTokens != tc.wantW {
			t.Fatalf("ResolveModelProfile(%q) = (%s, %d), want (%s, %d)", tc.model, prof.ID, prof.WindowTokens, tc.wantID, tc.wantW)
		}
	}
}

func TestSwarmWorkerIsolationAndCheckOwnership(t *testing.T) {
	root := orchMain(260000, map[string]any{"agent": "orchestrator", "maxTokenLimit": 512000})
	next := orchMain(262000)
	markers := []map[string]any{
		{"isSwarmWorker": true},
		{"common": map[string]any{"swarmWorker": true}},
		{"metadata": map[string]any{"is_swarm_worker": true}},
		{"swarm": map[string]any{"isWorker": true}},
		{"swarm": map[string]any{"role": "worker"}},
		{"role": "swarm-worker"},
		{"swarmRole": "worker"},
		{"agentName": "worker"},
	}
	for _, marker := range markers {
		for _, tok := range []int{8100, 470000} {
			child := orchMain(tok, map[string]any{"model": "gemini-4-helium"}, marker)
			during := orchAnalyze(t, root, child)
			if during.CurrentContextTokens != 260000 || during.Watermark != "ok" || during.CurrentModel != "gemini-pro-orchestrator" || during.UncachedInputTokensTotal != 260000+tok {
				t.Fatalf("swarm isolation failed for %v/%d: ctx=%d wm=%s model=%s uncached=%d", marker, tok, during.CurrentContextTokens, during.Watermark, during.CurrentModel, during.UncachedInputTokensTotal)
			}
			after := orchAnalyze(t, root, child, next)
			if after.CompactionCount != 0 {
				t.Fatalf("swarm worker invented compaction for %v/%d: count=%d", marker, tok, after.CompactionCount)
			}
		}
	}

	// Equal step numbers preserve both coordinator and worker; solo worker keeps own context.
	parent := orchMain(260000, map[string]any{"step_index": 1, "swarm": map[string]any{"role": "coordinator"}})
	child := orchMain(470000, map[string]any{"step_index": 1, "isSwarmWorker": true})
	for _, rows := range [][]map[string]any{{parent, child}, {child, parent}} {
		raws := make([]json.RawMessage, len(rows))
		for i, r := range rows {
			b, _ := json.Marshal(r)
			raws[i] = b
		}
		diag := AnalyzeSteps(raws, AnalyzeOptions{Now: orchNow()})
		if diag.CurrentContextTokens != 260000 || diag.UncachedInputTokensTotal != 730000 || diag.TurnsWithUsage != 2 {
			t.Fatalf("equal step_index collision failed: ctx=%d uncached=%d turns=%d", diag.CurrentContextTokens, diag.UncachedInputTokensTotal, diag.TurnsWithUsage)
		}
	}
	if solo := orchAnalyze(t, child); solo.CurrentContextTokens != 470000 {
		t.Fatalf("solo swarm worker must keep its context, got %d", solo.CurrentContextTokens)
	}
	if IsContextWorker(orchMain(1, map[string]any{"model": "gemini-flash-worker-agy", "content": "isSwarmWorker"})) {
		t.Fatalf("model name and message content must not trigger IsContextWorker")
	}

	// Sampled worker tail requires matching ConversationID for compaction/check ownership.
	mkRaw := func(m map[string]any) json.RawMessage { b, _ := json.Marshal(m); return b }
	workerMarker := map[string]any{"isSwarmWorker": true, "conversationId": "job-a"}
	sampled := []json.RawMessage{
		mkRaw(orchMain(30000, workerMarker)),
		mkRaw(map[string]any{"type": "CHECKPOINT", "isSwarmWorker": true, "conversationId": "job-a"}),
		mkRaw(orchMain(5000, workerMarker, map[string]any{"tool_calls": []any{map[string]any{"id": "a", "name": "run_command", "args": map[string]any{"CommandLine": "go test ./..."}}}})),
		mkRaw(map[string]any{"type": "TOOL_RESULT", "tool_call_id": "a", "exit_code": 1, "content": "FAIL", "isSwarmWorker": true, "conversationId": "job-a"}),
	}
	selfDiag := AnalyzeSteps(sampled, AnalyzeOptions{Now: orchNow(), IsTailSlice: true, ConversationID: "job-a"})
	if selfDiag.CurrentContextTokens != 5000 || selfDiag.CompactionCount != 1 {
		t.Fatalf("matching sampled worker failed: ctx=%d comp=%d", selfDiag.CurrentContextTokens, selfDiag.CompactionCount)
	}
	otherDiag := AnalyzeSteps(sampled, AnalyzeOptions{Now: orchNow(), IsTailSlice: true, ConversationID: "job-b"})
	if otherDiag.CompactionCount != 0 {
		t.Fatalf("non-matching sampled worker must not record compaction, got %d", otherDiag.CompactionCount)
	}
	selfCheck := AnalyzeCheckStatusWithOptions(sampled, CheckStatusOptions{IsTailSlice: true, ConversationID: "job-a"})
	if selfCheck.LatestCheck == nil || selfCheck.LatestCheck.Outcome != "fail" {
		t.Fatalf("matching sampled worker check failed: %+v", selfCheck.LatestCheck)
	}
	otherCheck := AnalyzeCheckStatusWithOptions(sampled, CheckStatusOptions{IsTailSlice: true, ConversationID: "job-b"})
	if otherCheck.LatestCheck != nil {
		t.Fatalf("non-matching sampled worker must not leak check status, got %+v", otherCheck.LatestCheck)
	}
}

func TestSwarmWorkerCannotRewindOrTriggerCompactionSignal(t *testing.T) {
	markers := []string{
		`"isSwarmWorker":true`,
		`"is_swarm_worker":true`,
		`"metadata":{"isSwarmWorker":true}`,
		`"common":{"isSwarmWorker":true}`,
		`"swarm":{"isWorker":true}`,
		`"swarmRole":"worker"`,
		`"swarm_role":"worker"`,
		`"agentName":"worker"`,
	}
	dir := t.TempDir()
	for i, marker := range markers {
		t.Run(fmt.Sprintf("marker_%d", i), func(t *testing.T) {
			txPath := filepath.Join(dir, fmt.Sprintf("tx-%d.jsonl", i))
			content := strings.Join([]string{
				`{"type":"CHECKPOINT","step_index":10}`,
				`{"type":"PLANNER_RESPONSE","step_index":11,"input_tokens":50000}`,
				`{"type":"USER_INPUT","step_index":1,"content":"/compact",` + marker + `}`,
				`{"type":"CHECKPOINT","step_index":1,` + marker + `}`,
			}, "\n") + "\n"
			if err := os.WriteFile(txPath, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			absPath, err := pathutil.Resolve("", txPath)
			if err != nil {
				t.Fatal(err)
			}
			rep, err := ScanActiveSegment(absPath, SegmentScanOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if !rep.HasCompaction || rep.LatestCompactionStep != 10 {
				t.Fatalf("worker marker %s corrupted primary compaction recovery: %+v", marker, rep)
			}

			steps := []json.RawMessage{
				json.RawMessage(`{"type":"PLANNER_RESPONSE","step_index":1,"input_tokens":50000}`),
				json.RawMessage(`{"type":"USER_INPUT","step_index":2,"content":"/compact",` + marker + `}`),
				json.RawMessage(`{"type":"CHECKPOINT","step_index":3,` + marker + `}`),
			}
			if sig, ok := ExtractCompactionSignal(steps); ok {
				t.Fatalf("worker marker %s triggered false primary compaction signal: %+v", marker, sig)
			}
		})
	}
}
