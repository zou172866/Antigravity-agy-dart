package transcript

import (
	"encoding/json"
	"testing"
)

func TestInspectLatestTurnCompactionAfterLastPlanner(t *testing.T) {
	planner445k := json.RawMessage(`{"type":"PLANNER_RESPONSE","created_at":"2026-12-20T15:01:52Z","model":"gemini-4-neon-medium","input_tokens":4464,"cache_read_tokens":440771,"output_tokens":1346}`)
	compactUser := json.RawMessage(`{"type":"USER_INPUT","created_at":"2026-12-20T15:02:00Z","content":"<USER_REQUEST> /compact </USER_REQUEST>"}`)
	checkpoint := json.RawMessage(`{"type":"CHECKPOINT","created_at":"2026-12-20T15:02:03Z","input_tokens":2256,"cache_read_tokens":445236,"output_tokens":4917}`)

	r1 := InspectLatestTurn([]json.RawMessage{planner445k, compactUser, checkpoint})
	if !r1.HasCompactionAfterLastPlanner || !r1.HasPromptAfterLastPlanner {
		t.Fatalf("expected compaction + prompt after planner, got %+v", r1)
	}

	r2 := InspectLatestTurn([]json.RawMessage{
		planner445k,
		json.RawMessage(`{"type":"SYSTEM_MESSAGE","content":"[Notice] Background task finished."}`),
		checkpoint,
	})
	if !r2.HasCompactionAfterLastPlanner || !r2.HasPromptAfterLastPlanner {
		t.Fatalf("expected SYSTEM_MESSAGE + CHECKPOINT to detect compaction, got %+v", r2)
	}

	r3 := InspectLatestTurn([]json.RawMessage{checkpoint})
	if !r3.HasCompactionAfterLastPlanner || !r3.HasPromptAfterLastPlanner {
		t.Fatalf("expected checkpoint-only tail to detect compaction, got %+v", r3)
	}
	if !InspectLatestTurn([]json.RawMessage{compactUser}).HasCompactionAfterLastPlanner {
		t.Fatalf("expected /compact-only tail to detect compaction")
	}
	if InspectLatestTurn([]json.RawMessage{
		json.RawMessage(`{"role":"user","type":"TOOL_RESULT","content":"/compact"}`),
	}).HasCompactionAfterLastPlanner {
		t.Fatalf("TOOL_RESULT containing /compact must not count as compaction")
	}

	r4 := InspectLatestTurn([]json.RawMessage{
		planner445k,
		compactUser,
		checkpoint,
		json.RawMessage(`{"type":"USER_INPUT","content":"continue work"}`),
		json.RawMessage(`{"type":"PLANNER_RESPONSE","created_at":"2026-12-20T15:10:00Z","input_tokens":90000,"output_tokens":500}`),
	})
	if r4.HasCompactionAfterLastPlanner || r4.HasPromptAfterLastPlanner {
		t.Fatalf("subsequent planner turn must clear post-compact flags, got %+v", r4)
	}
}
