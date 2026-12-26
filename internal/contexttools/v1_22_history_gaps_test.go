package contexttools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agy-dart/internal/config"
	"agy-dart/internal/identity"
	"agy-dart/internal/mcp"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/store"
	"agy-dart/internal/utf8cap"
)

func TestRHDeliveredBodyRangeStartBackreference(t *testing.T) {
	cwd := t.TempDir()
	east := filepath.Join(cwd, "east.md")

	cases := []struct {
		name string
		text string
		want bool
	}{
		{
			name: "error with mismatched start line rejected",
			text: "## Slice: east.md (10 lines)\nERROR: range 1 invalid\n--- L5-L6 (of 10) ---\n1: mismatched\n",
			want: false,
		},
		{
			name: "error with matching start line accepted",
			text: "## Slice: east.md (10 lines)\nERROR: range 1 invalid\n--- L5-L6 (of 10) ---\n5: valid line\n",
			want: true,
		},
		{
			name: "error with indented matching start line accepted",
			text: "## Slice: east.md (10 lines)\nERROR: range 1 invalid\n--- L5-L6 (of 10) ---\n  \t5: valid line\n",
			want: true,
		},
		{
			name: "error with encoding header and mismatched start line rejected",
			text: "## Slice: east.md (10 lines) [encoding: utf-16le, read-only]\nERROR: range 1 invalid\n--- L5-L6 (of 10) ---\n1: mismatched\n",
			want: false,
		},
		{
			name: "error with encoding header and matching start line accepted",
			text: "## Slice: east.md (10 lines) [encoding: utf-16le, read-only]\nERROR: range 1 invalid\n--- L5-L6 (of 10) ---\n5: valid line\n",
			want: true,
		},
		{
			name: "multi-range where second range matches accepted",
			text: "## Slice: east.md (10 lines)\nERROR: range 1 invalid\n--- L1-L2 (of 10) ---\n9: mismatched\n--- L5-L6 (of 10) ---\n5: valid line\n",
			want: true,
		},
		{
			name: "blank line between header and matching number rejected",
			text: "## Slice: east.md (10 lines)\nERROR: range 1 invalid\n--- L5-L6 (of 10) ---\n\n5: too late\n",
			want: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			target := &rhTarget{name: "read_slices", paths: []string{east}}
			step := map[string]any{"content": tc.text}
			got := rhDeliveredBody(step, target, cwd, false)
			if tc.want && got == "" {
				t.Fatalf("expected non-empty delivered body for %q, got empty", tc.name)
			}
			if !tc.want && got != "" {
				t.Fatalf("expected empty delivered body for %q, got %q", tc.name, got)
			}
		})
	}
}

func newHistoryGapFixture(t *testing.T, convID string) (cwd string, brainRoot string, db *store.DB, d Deps, writeLog func(name string, rows []map[string]any)) {
	t.Helper()
	cwd = t.TempDir()
	brainRoot = filepath.Join(t.TempDir(), "brain")
	logsDir := filepath.Join(brainRoot, convID, ".system_generated", "logs")
	if err := os.MkdirAll(logsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(t.TempDir(), "ctx.db")
	var err error
	db, err = store.Open(pathutil.Abs(dbPath), store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	d = Deps{
		Store: func() (*store.DB, error) { return db, nil },
		Env: &config.MapEnv{
			Vars:    map[string]string{"AGY_DART_DB_PATH": dbPath},
			HomeDir: cwd,
			CwdDir:  cwd,
		},
		BrainRoots:               []pathutil.Abs{pathutil.Abs(brainRoot)},
		DisableDefaultBrainRoots: true,
	}
	writeLog = func(name string, rows []map[string]any) {
		t.Helper()
		var b strings.Builder
		for _, row := range rows {
			raw, mErr := json.Marshal(row)
			if mErr != nil {
				t.Fatal(mErr)
			}
			b.Write(raw)
			b.WriteByte('\n')
		}
		if wErr := os.WriteFile(filepath.Join(logsDir, name), []byte(b.String()), 0o600); wErr != nil {
			t.Fatal(wErr)
		}
	}
	return cwd, brainRoot, db, d, writeLog
}

func rhTestNativeReply(stepIndex int, body string) map[string]any {
	return map[string]any{
		"type":       "GENERIC",
		"source":     "MODEL",
		"status":     "DONE",
		"step_index": stepIndex,
		"content":    "Created At: 2026-12-16T00:00:00Z\nCompleted At: 2026-12-16T00:00:01Z\nShowing lines 1-1 of 1\n1: " + body,
	}
}

func TestReadHistoryUnfinishedParallelGroupMarksIncomplete(t *testing.T) {
	const convID = "conv-rh-unfinished-group"
	cwd, _, _, d, writeLog := newHistoryGapFixture(t, convID)
	east := filepath.Join(cwd, "east.md")
	west := filepath.Join(cwd, "west.md")
	if err := os.WriteFile(east, []byte("rotation-policy unsafe\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(west, []byte("rotation-policy unsafe\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	callA := map[string]any{"name": "read_file", "args": map[string]any{"Path": east}}
	callB := map[string]any{"name": "read_file", "args": map[string]any{"Path": west}}
	planner := func(calls []map[string]any) map[string]any {
		return map[string]any{"type": "PLANNER_RESPONSE", "source": "MODEL", "status": "DONE", "tool_calls": calls}
	}
	r := rhTestNativeReply(1, "rotation-policy unsafe")
	sDup := rhTestNativeReply(1, "rotation-policy unsafe")
	sNext := rhTestNativeReply(2, "rotation-policy unsafe")
	checkpoint := map[string]any{"type": "CHECKPOINT", "source": "SYSTEM", "status": "DONE", "compacted": true}

	writeLog("transcript.jsonl", []map[string]any{
		planner([]map[string]any{callA, callB}),
		r,
		sDup,
		planner([]map[string]any{callA, callB}),
		r,
		checkpoint,
		sNext,
	})

	argsJSON, _ := json.Marshal(map[string]any{"cwd": cwd, "sessionId": convID})
	pay := d.callResume(context.Background(), mcp.Call{
		Args: argsJSON,
		Meta: mcp.Meta{ConversationID: convID},
	}).Fit(utf8cap.Budget(8800))
	if pay.IsError {
		t.Fatalf("ctx_resume returned error: %s", pay.Text)
	}
	var doc struct {
		Hint string `json:"hint"`
	}
	if err := json.Unmarshal([]byte(pay.Text), &doc); err != nil {
		t.Fatalf("invalid ctx_resume JSON: %v\n%s", err, pay.Text)
	}
	if !strings.Contains(strings.ToLower(doc.Hint), "incomplete") {
		t.Fatalf("expected incomplete hint for unfinished parallel native read group, got hint=%q", doc.Hint)
	}

	writeLog("transcript.jsonl", []map[string]any{
		planner([]map[string]any{callA, callB}),
		r,
		sNext,
		checkpoint,
	})
	payOK := d.callResume(context.Background(), mcp.Call{
		Args: argsJSON,
		Meta: mcp.Meta{ConversationID: convID},
	}).Fit(utf8cap.Budget(8800))
	var docOK struct {
		Hint string `json:"hint"`
	}
	if err := json.Unmarshal([]byte(payOK.Text), &docOK); err != nil {
		t.Fatalf("invalid ctx_resume JSON: %v\n%s", err, payOK.Text)
	}
	if strings.Contains(strings.ToLower(docOK.Hint), "incomplete") {
		t.Fatalf("expected complete parallel native read group not to emit incomplete hint, got hint=%q", docOK.Hint)
	}
}

func TestReadHistorySnapshotMismatchMarksIncomplete(t *testing.T) {
	const convID = "conv-rh-snapshot-mismatch"
	cwd, _, db, d, writeLog := newHistoryGapFixture(t, convID)
	east := filepath.Join(cwd, "east.md")
	if err := os.WriteFile(east, []byte("snapshot-check-body\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	writeLog("transcript.jsonl", []map[string]any{
		{
			"type":       "PLANNER_RESPONSE",
			"source":     "MODEL",
			"status":     "DONE",
			"tool_calls": []map[string]any{{"name": "read_file", "args": map[string]any{"Path": east}}},
		},
		rhTestNativeReply(1, "snapshot-check-body"),
		{"type": "CHECKPOINT", "source": "SYSTEM", "status": "DONE", "compacted": true},
	})

	prev := rhSnapshotMatches
	rhSnapshotMatches = func(readHistoryLogMeta, rhFileIdentity, bool) bool { return false }
	t.Cleanup(func() { rhSnapshotMatches = prev })

	argsJSON, _ := json.Marshal(map[string]any{"cwd": cwd, "sessionId": convID})
	pay := d.callResume(context.Background(), mcp.Call{
		Args: argsJSON,
		Meta: mcp.Meta{ConversationID: convID},
	}).Fit(utf8cap.Budget(8800))
	if pay.IsError {
		t.Fatalf("ctx_resume returned error: %s", pay.Text)
	}
	var doc struct {
		Hint string `json:"hint"`
	}
	if err := json.Unmarshal([]byte(pay.Text), &doc); err != nil {
		t.Fatalf("invalid ctx_resume JSON: %v\n%s", err, pay.Text)
	}
	if !strings.Contains(strings.ToLower(doc.Hint), "incomplete") {
		t.Fatalf("expected incomplete hint when snapshot identity check fails, got hint=%q", doc.Hint)
	}
	if _, ok := db.Q.GetReadHistoryMeta(string(identity.ConvID(convID))); ok {
		t.Fatalf("expected skipped snapshot not to persist read_history meta")
	}
}

func TestReadHistoryCrossFileUnfinishedGroupBeforeLaterCheckpoint(t *testing.T) {
	const convID = "conv-rh-crossfile-unfinished"
	cwd, _, db, d, writeLog := newHistoryGapFixture(t, convID)
	east := filepath.Join(cwd, "east.md")
	west := filepath.Join(cwd, "west.md")
	if err := os.WriteFile(east, []byte("crossfile-policy\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(west, []byte("crossfile-policy\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	callA := map[string]any{"name": "read_file", "args": map[string]any{"Path": east}}
	callB := map[string]any{"name": "read_file", "args": map[string]any{"Path": west}}
	writeLog("transcript.jsonl", []map[string]any{
		{
			"type":       "PLANNER_RESPONSE",
			"source":     "MODEL",
			"status":     "DONE",
			"step_index": 1,
			"timestamp":  "2026-12-16T00:00:00Z",
			"tool_calls": []map[string]any{callA, callB},
		},
		rhTestNativeReply(2, "crossfile-policy"),
		{
			"type":       "PLANNER_RESPONSE",
			"source":     "MODEL",
			"status":     "DONE",
			"step_index": 3,
			"timestamp":  "2026-12-16T00:00:02Z",
		},
	})
	writeLog("transcript_full.jsonl", []map[string]any{
		{
			"type":         "PLANNER_RESPONSE",
			"source":       "MODEL",
			"status":       "DONE",
			"step_index":   10,
			"timestamp":    "2026-12-16T00:01:00Z",
			"model":        "same",
			"input_tokens": 120000,
		},
		{
			"type":         "PLANNER_RESPONSE",
			"source":       "MODEL",
			"status":       "DONE",
			"step_index":   11,
			"timestamp":    "2026-12-16T00:02:00Z",
			"model":        "same",
			"input_tokens": 5000,
		},
	})

	argsJSON, _ := json.Marshal(map[string]any{"cwd": cwd, "sessionId": convID})
	pay := d.callResume(context.Background(), mcp.Call{
		Args: argsJSON,
		Meta: mcp.Meta{ConversationID: convID},
	}).Fit(utf8cap.Budget(8800))
	if pay.IsError {
		t.Fatalf("ctx_resume returned error: %s", pay.Text)
	}
	var doc struct {
		Hint string `json:"hint"`
	}
	if err := json.Unmarshal([]byte(pay.Text), &doc); err != nil {
		t.Fatalf("invalid ctx_resume JSON: %v\n%s", err, pay.Text)
	}
	if !strings.Contains(doc.Hint, "Pre-compaction read history is incomplete") {
		t.Fatalf("expected incomplete hint for cross-file unfinished group before later checkpoint, got hint=%q", doc.Hint)
	}
	_, incomplete := indexReadHistory(db, identity.ConvID(convID), cwd, d.BrainRoots, !d.DisableDefaultBrainRoots, false)
	if !incomplete {
		t.Fatalf("expected indexReadHistory incomplete=true, got false")
	}
}
