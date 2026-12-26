package contexttools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agy-dart/internal/handoff"
	"agy-dart/internal/mcp"
	"agy-dart/internal/utf8cap"
)

func TestReview5InstructionHandleNodeParityAndStaleReject(t *testing.T) {
	base := t.TempDir()
	ws := filepath.Join(base, "ws")
	brain := filepath.Join(base, "brain")
	convID := "conv-r5-f4-b4"
	logDir := filepath.Join(brain, convID, ".system_generated", "logs")
	for _, p := range []string{ws, logDir} {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	tx := filepath.Join(logDir, "transcript.jsonl")
	initial := strings.Join([]string{
		`{"step_index":0,"type":"USER_INPUT","content":"Do not edit PLUM746.ts"}`,
		`{"step_index":1,"type":"CHECKPOINT","compacted":true}`,
	}, "\n") + "\n"
	if err := os.WriteFile(tx, []byte(initial), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ANTIGRAVITY_CONVERSATION_ID", convID)
	t.Setenv("AGY_DART_TEST_DISABLE_DEFAULT_BRAIN_ROOTS", "1")
	d, db := newReview4Deps(t, base, ws, brain)

	resArgs, _ := json.Marshal(map[string]any{"sessionId": convID, "cwd": ws})
	resumeRep := d.callResume(context.Background(), mcp.Call{Args: resArgs, Meta: mcp.Meta{ConversationID: convID}}).Fit(utf8cap.Budget(8800))
	if resumeRep.IsError {
		t.Fatalf("ctx_resume error: %s", resumeRep.Text)
	}
	var resumeObj map[string]any
	if err := json.Unmarshal([]byte(resumeRep.Text), &resumeObj); err != nil {
		t.Fatal(err)
	}
	lookup := resumeObj["userConstraintLookup"].(map[string]any)
	wantNodeSrc := handoff.BuildInstructionSource(convID, rhWorkspaceKey(ws), []string{"Do not edit PLUM746.ts"}, false)
	if lookup["sourceId"] != wantNodeSrc.SourceID {
		t.Fatalf("sourceId mismatch: got %v, want %v", lookup["sourceId"], wantNodeSrc.SourceID)
	}
	rawMeta, ok := db.Q.GetReadHistoryMeta(convID)
	if !ok {
		t.Fatal("expected read_history meta persisted")
	}
	meta, decOK := decodeReadHistoryMeta(rawMeta)
	if !decOK || !meta.HasUserInstructions || meta.Ws != rhWorkspaceKey(ws) {
		t.Fatalf("unexpected read_history meta: ok=%v meta=%+v", decOK, meta)
	}

	expArgs, _ := json.Marshal(map[string]any{
		"sessionId": convID,
		"cwd":       ws,
		"sourceId":  wantNodeSrc.SourceID,
		"ord":       0,
	})
	expRep := d.callSearch(context.Background(), mcp.Call{Args: expArgs, Meta: mcp.Meta{ConversationID: convID}}).Fit(utf8cap.Budget(8800))
	if expRep.IsError || !strings.Contains(expRep.Text, `"found":true`) || !strings.Contains(expRep.Text, "PLUM746.ts") {
		t.Fatalf("node-format handle expand failed: %s", expRep.Text)
	}

	legacySrc := handoff.BuildInstructionSource(convID, ws, []string{"Do not edit PLUM746.ts"}, false)
	legArgs, _ := json.Marshal(map[string]any{
		"sessionId": convID,
		"cwd":       ws,
		"sourceId":  legacySrc.SourceID,
		"ord":       0,
	})
	legRep := d.callSearch(context.Background(), mcp.Call{Args: legArgs, Meta: mcp.Meta{ConversationID: convID}}).Fit(utf8cap.Budget(8800))
	if legRep.IsError || !strings.Contains(legRep.Text, `"found":true`) {
		t.Fatalf("legacy Go handle expand failed: %s", legRep.Text)
	}

	if err := os.WriteFile(tx, []byte(initial+`{"step_index":2,"type":"USER_INPUT","content":"Do not edit OTHER999.ts"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	staleRep := d.callSearch(context.Background(), mcp.Call{Args: expArgs, Meta: mcp.Meta{ConversationID: convID}}).Fit(utf8cap.Budget(8800))
	if staleRep.IsError || !strings.Contains(staleRep.Text, `"found":false`) {
		t.Fatalf("expected stale handle rejected, got: %s", staleRep.Text)
	}
}
