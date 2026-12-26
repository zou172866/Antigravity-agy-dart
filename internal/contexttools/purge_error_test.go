package contexttools

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"agy-dart/internal/mcp"
	"agy-dart/internal/sqlite"
	"agy-dart/internal/stablejson"
	"agy-dart/internal/store"
	"agy-dart/internal/utf8cap"
)

func TestShedReplyPreservesIsErrorWithMaintainError(t *testing.T) {
	reply := newShedReply(stablejson.Ordered{
		{Key: "ok", Value: false},
		{Key: "purged", Value: "stale"},
		{Key: "deletedRows", Value: 0},
		{Key: "vacuumed", Value: false},
		{Key: "checkpointStatus", Value: ""},
		{Key: "maintainError", Value: "vacuum failed"},
	})
	reply.isError = true
	payload := reply.Fit(utf8cap.Budget(utf8cap.MaxWireBytes))
	if !payload.IsError {
		t.Fatalf("expected IsError=true, got false (text=%s)", payload.Text)
	}
	if !strings.Contains(payload.Text, `"ok":false`) || !strings.Contains(payload.Text, `"maintainError":"vacuum failed"`) {
		t.Fatalf("expected ok:false and maintainError preserved, got: %s", payload.Text)
	}
}

func TestCallPurgeMarksErrorOnNonVacuumMaintainFailure(t *testing.T) {
	h := newTestHarness(t, mcp.Compact, nil)
	db, err := h.deps.openStore()
	if err != nil {
		t.Fatal(err)
	}
	missingFile := filepath.Join(h.wsDir, "does-not-exist.txt")
	if _, err := db.IndexContent(store.IndexInput{
		Kind:    "file",
		Label:   missingFile,
		Content: "stale missing file content",
	}); err != nil {
		t.Fatal(err)
	}

	rawSQL, err := sqlite.Open(db.DBPath(), sqlite.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer rawSQL.Close()
	if _, err := rawSQL.ExecContext(t.Context(), `
		CREATE TRIGGER fail_source_delete
		BEFORE DELETE ON sources
		BEGIN
			SELECT RAISE(ABORT, 'forced maintain delete failure');
		END;
	`); err != nil {
		t.Fatal(err)
	}

	argsJSON, err := json.Marshal(map[string]any{
		"scope":  "stale",
		"vacuum": false,
	})
	if err != nil {
		t.Fatal(err)
	}
	reply := h.deps.callPurge(t.Context(), mcp.Call{Args: argsJSON})
	payload := reply.Fit(utf8cap.Budget(utf8cap.MaxWireBytes))
	if !payload.IsError {
		t.Fatalf("expected IsError=true on non-vacuum maintain failure, got false (text=%s)", payload.Text)
	}
	var body map[string]any
	if err := json.Unmarshal([]byte(payload.Text), &body); err != nil {
		t.Fatalf("decode reply JSON: %v (text=%s)", err, payload.Text)
	}
	if ok, _ := body["ok"].(bool); ok {
		t.Fatalf("expected ok=false on non-vacuum maintain failure, got %v (text=%s)", body["ok"], payload.Text)
	}
	if mErr, _ := body["maintainError"].(string); !strings.Contains(mErr, "forced maintain delete failure") {
		t.Fatalf("expected maintainError containing trigger message, got %q (text=%s)", mErr, payload.Text)
	}
	if got, _ := body["purged"].(string); got != "stale" {
		t.Fatalf("expected purged=stale preserved, got %q (text=%s)", got, payload.Text)
	}
}
