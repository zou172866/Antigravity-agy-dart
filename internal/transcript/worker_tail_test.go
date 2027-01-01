package transcript

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"
)

func TestTailWorkerCannotFinishOrClaimPrimaryTools(t *testing.T) {
	call := json.RawMessage(`{"type":"PLANNER_RESPONSE","tool_calls":[{"id":"main"}]}`)
	for _, flag := range []string{"isSwarmWorker", "isContextWorker", "isSubagent"} {
		t.Run(flag, func(t *testing.T) {
			result := json.RawMessage(fmt.Sprintf(`{"type":"TOOL_RESULT","%s":true,"tool_call_id":"main"}`, flag))
			done := json.RawMessage(fmt.Sprintf(`{"type":"PLANNER_RESPONSE","%s":true}`, flag))
			var raw rawStepLine
			if err := json.Unmarshal(done, &raw); err != nil || !raw.isContextWorker() {
				t.Errorf("streaming reader missed worker marker %q: %v", flag, err)
			}
			workerCall := json.RawMessage(fmt.Sprintf(`{"type":"PLANNER_RESPONSE","%s":true,"tool_calls":[{"id":"child"}]}`, flag))
			tail := Tail{Steps: []json.RawMessage{call, result, done}}
			tail.SummarizeInvocation()
			if tail.Terminal || len(tail.PendingToolCalls) != 1 || tail.PendingToolCalls[0] != "main" {
				t.Errorf("worker result/terminal mutated primary: terminal=%v pending=%v", tail.Terminal, tail.PendingToolCalls)
			}
			finished := Tail{Steps: []json.RawMessage{
				call, json.RawMessage(`{"type":"TOOL_RESULT","tool_call_id":"main"}`),
				json.RawMessage(`{"type":"PLANNER_RESPONSE"}`), workerCall,
			}}
			finished.SummarizeInvocation()
			if !finished.Terminal || len(finished.PendingToolCalls) != 0 {
				t.Errorf("worker tool claimed primary: terminal=%v pending=%v", finished.Terminal, finished.PendingToolCalls)
			}
			if !InspectLatestTurn([]json.RawMessage{call, json.RawMessage(`{"type":"CHECKPOINT"}`), done}).HasCompactionAfterLastPlanner {
				t.Error("worker response hid primary compaction")
			}
		})
	}
}

func TestInputCostExcludesOutputAndCountsBothCacheWriteRates(t *testing.T) {
	const model = "claude-sonnet-4-5"
	now := orchNow().UnixMilli()
	p := ResolveModelProfile(model, ModelProfileOptions{AtMs: now})
	u := StepUsage{
		InputTokens: 1000, CacheReadTokens: 4000, CacheCreationTokens: 3000, CacheCreation1hTokens: 1000,
		OutputTokens: 120, ThinkingTokens: 100,
	}
	wantInput := (p.InputPer1M*(1000+2000*p.CacheWriteMultiplier+1000*p.CacheWrite1hMultiplier) + 4000*p.CacheReadPer1M) / 1e6
	for _, included := range []bool{false, true} {
		u.OutputIncludesThinking = included
		cost := ComputeStepCostUSD(u, model, now)
		out := u.OutputTokens
		if !included {
			out += u.ThinkingTokens
		}
		wantTotal := wantInput + float64(out)*p.OutputPer1M/1e6
		if math.Abs(cost.InputUSD-wantInput) > 1e-10 || math.Abs(cost.TotalUSD-wantTotal) > 1e-10 {
			t.Errorf("included=%v: input=%g total=%g, want %g/%g", included, cost.InputUSD, cost.TotalUSD, wantInput, wantTotal)
		}
	}
	d := orchAnalyze(t, orchMain(1200, map[string]any{"model": model}), orchWorker(800))
	want := 2000 * p.InputPer1M / 1e6
	if math.Abs(d.EstimatedInputCostUSD-want) > 1e-10 || math.Abs(d.EstimatedCostUSD-want-24*p.OutputPer1M/1e6) > 1e-10 {
		t.Errorf("aggregated primary and worker input=%g total=%g", d.EstimatedInputCostUSD, d.EstimatedCostUSD)
	}
}

func TestWorkerContextPeakAndSampledCacheBusts(t *testing.T) {
	unreported := orchMain(103000)
	delete(unreported, "cache_read_tokens")
	if got := orchAnalyze(t, orchMain(100000), unreported); got.CacheBusts != 0 || got.CacheableTurns != 1 {
		t.Errorf("unreported cache read counted as a miss: busts=%d cacheable=%d", got.CacheBusts, got.CacheableTurns)
	}

	// A cold read and a large context drop on the same turn are one cache bust.
	drop := orchAnalyze(t, orchMain(100000), orchMain(40000))
	if drop.CacheBusts != 1 || drop.CompactionCount != 1 || drop.RePrefillWasteTokens != 40000 || drop.LatestBustCause != "compaction" || drop.ContextOwnedCacheTurns != 2 || len(drop.RecentTurns) != 2 || !drop.RecentTurns[1].Busted {
		t.Errorf("one cold compaction mismatch: busts=%d compactions=%d waste=%d cause=%q owned=%d turns=%+v", drop.CacheBusts, drop.CompactionCount, drop.RePrefillWasteTokens, drop.LatestBustCause, drop.ContextOwnedCacheTurns, drop.RecentTurns)
	}

	// TTL idle expiry cause and mutually exclusive FileReads vs ToolResults accounting.
	t0 := orchNow().Add(-15 * time.Minute).Format(time.RFC3339)
	t1 := orchNow().Add(-1 * time.Minute).Format(time.RFC3339)
	ttlDiag := orchAnalyze(t,
		orchMain(50000, map[string]any{
			"created_at": t0,
			"tool_calls": []any{
				map[string]any{"id": "c-read", "name": "read_file", "args": map[string]any{"Path": "a.go"}},
				map[string]any{"id": "c-cmd", "name": "run_command", "args": map[string]any{"CommandLine": "echo hi"}},
			},
		}),
		map[string]any{"type": "TOOL_RESULT", "tool_call_id": "c-read", "content": strings.Repeat("r", 400)},
		map[string]any{"type": "TOOL_RESULT", "tool_call_id": "c-cmd", "content": strings.Repeat("c", 200)},
		orchMain(52000, map[string]any{"created_at": t1}),
	)
	if ttlDiag.CacheBusts != 1 || ttlDiag.LatestBustCause != "ttl_idle_expiry" || ttlDiag.RePrefillWasteTokens != 50000 {
		t.Errorf("ttl bust mismatch: busts=%d cause=%q waste=%d", ttlDiag.CacheBusts, ttlDiag.LatestBustCause, ttlDiag.RePrefillWasteTokens)
	}
	if ttlDiag.ContextComposition.FileReads != 100 || ttlDiag.ContextComposition.ToolResults != 50 {
		t.Errorf("file_reads/tool_results split mismatch: %+v", ttlDiag.ContextComposition)
	}

	marker := map[string]any{"isSwarmWorker": true, "conversationId": "worker"}
	d := orchAnalyze(t, orchMain(30000), orchMain(140000, marker), orchMain(28000))
	if d.PeakContextTokens != 30000 || d.UncachedInputTokensTotal != 198000 {
		t.Errorf("peak=%d, all input=%d, want 30000 and 198000", d.PeakContextTokens, d.UncachedInputTokensTotal)
	}
	var rows []json.RawMessage
	for _, tokens := range []int{140000, 135000} {
		row, err := json.Marshal(orchMain(tokens, marker))
		if err != nil {
			t.Fatal(err)
		}
		rows = append(rows, row)
	}
	for _, cid := range []string{"", "primary", "worker"} {
		d := AnalyzeSteps(rows, AnalyzeOptions{Now: orchNow(), IsTailSlice: true, ConversationID: cid})
		if d.TurnsWithUsage != 2 || d.UncachedInputTokensTotal != 275000 {
			t.Errorf("%q lost usage: turns=%d, input=%d", cid, d.TurnsWithUsage, d.UncachedInputTokensTotal)
		}
		if cid == "worker" {
			if d.PeakContextTokens != 140000 || d.CurrentContextTokens != 135000 || d.CacheBusts != 1 || d.ContextOwnedCacheTurns != 2 {
				t.Errorf("matching worker lost owned context: peak=%d current=%d busts=%d owned=%d", d.PeakContextTokens, d.CurrentContextTokens, d.CacheBusts, d.ContextOwnedCacheTurns)
			}
		} else if d.PeakContextTokens != 0 || d.CurrentContextTokens != 0 || d.CacheBusts != 0 || d.CacheableTurns != 0 || d.ContextOwnedCacheTurns != 0 || len(d.RecentTurns) != 0 {
			t.Errorf("unowned tail %q: peak=%d current=%d busts=%d cacheable=%d owned=%d turns=%d", cid, d.PeakContextTokens, d.CurrentContextTokens, d.CacheBusts, d.CacheableTurns, d.ContextOwnedCacheTurns, len(d.RecentTurns))
		}
	}
}
