package contexttools

import (
	"agy-dart/internal/config"
	"agy-dart/internal/fasttools"
	"agy-dart/internal/identity"
	"agy-dart/internal/mcp"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/store"
	"agy-dart/internal/utf8cap"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAutoCompactionTokenDropRecoveryAndControls(t *testing.T) {
	base := t.TempDir()
	ws := filepath.Join(base, "work")
	brain := filepath.Join(base, "brain")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, fn := range []string{"alpha.txt", "beta.txt", "post.txt"} {
		if err := os.WriteFile(filepath.Join(ws, fn), []byte("placeholder"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	buildPreBoundaryRows := func(prefix string) []map[string]any {
		return []map[string]any{
			{
				"type":       "PLANNER_RESPONSE",
				"step_index": 0,
				"tool_calls": []any{map[string]any{"id": "read-1", "name": "read_file", "args": map[string]any{"Path": "alpha.txt"}}},
			},
			{
				"type":         "TOOL_RESULT",
				"step_index":   1,
				"tool_call_id": "read-1",
				"content":      prefix + " FILE_ALPHA_NEEDLE",
			},
			{
				"type":       "PLANNER_RESPONSE",
				"step_index": 2,
				"tool_calls": []any{map[string]any{"id": "read-2", "name": "read_file", "args": map[string]any{"Path": "beta.txt"}}},
			},
			{
				"type":         "TOOL_RESULT",
				"step_index":   3,
				"tool_call_id": "read-2",
				"content":      prefix + " FILE_BETA_NEEDLE",
			},
			{
				"type":       "PLANNER_RESPONSE",
				"step_index": 4,
				"tool_calls": []any{map[string]any{"id": "sub-direct", "name": "invoke_subagent", "args": map[string]any{"TypeName": "research"}}},
			},
			{
				"type":         "TOOL_RESULT",
				"step_index":   5,
				"tool_call_id": "sub-direct",
				"tool_name":    "invoke_subagent",
				"content":      prefix + " DIRECT_REPORT_NEEDLE",
				"tool_result":  map[string]any{"conversationId": "child-direct", "summary": prefix + " DIRECT_REPORT_NEEDLE"},
			},
			{
				"type":       "PLANNER_RESPONSE",
				"step_index": 6,
				"tool_calls": []any{map[string]any{"id": "sub-async", "name": "default_api:invoke_subagent", "args": map[string]any{"TypeName": "research"}}},
			},
			{
				"type":         "TOOL_RESULT",
				"step_index":   7,
				"tool_call_id": "sub-async",
				"tool_name":    "invoke_subagent",
				"content":      "Child started.",
				"tool_result":  map[string]any{"conversationId": "child-host"},
			},
			{
				"type":       "SYSTEM_MESSAGE",
				"step_index": 8,
				"source":     "SYSTEM",
				"content":    "[Message] timestamp=2026-12-10T01:00:00Z sender=child-host priority=MESSAGE_PRIORITY_HIGH content=" + prefix + " HOST_REPORT_NEEDLE",
			},
		}
	}

	postBoundaryRows := func(prefix string, startStep int) []map[string]any {
		return []map[string]any{
			{
				"type":       "PLANNER_RESPONSE",
				"step_index": startStep,
				"tool_calls": []any{map[string]any{"id": "read-post", "name": "read_file", "args": map[string]any{"Path": "post.txt"}}},
			},
			{
				"type":         "TOOL_RESULT",
				"step_index":   startStep + 1,
				"tool_call_id": "read-post",
				"content":      prefix + " POST_DROP_EXCLUDED",
			},
		}
	}

	// Verify both explicit CHECKPOINT and measured token-drop without CHECKPOINT.
	cases := []struct {
		name         string
		sid          identity.ConvID
		prefix       string
		boundaryRows []map[string]any
	}{
		{
			name:   "explicit_checkpoint",
			sid:    identity.ConvID("conv-explicit-cp"),
			prefix: "explicit-route",
			boundaryRows: []map[string]any{
				{"type": "CHECKPOINT", "step_index": 20, "compacted": true, "content": "compacted"},
			},
		},
		{
			name:   "measured_token_drop_no_checkpoint",
			sid:    identity.ConvID("conv-token-drop"),
			prefix: "tokendrop-route",
			boundaryRows: []map[string]any{
				{"type": "PLANNER_RESPONSE", "step_index": 20, "model": "same", "input_tokens": 155000, "cache_read_tokens": 70000, "output_tokens": 90},
				{"type": "PLANNER_RESPONSE", "step_index": 21, "model": "same", "input_tokens": 4500, "cache_read_tokens": 80, "output_tokens": 90},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			logsDir := filepath.Join(brain, string(tc.sid), ".system_generated", "logs")
			rows := append(buildPreBoundaryRows(tc.prefix), tc.boundaryRows...)
			rows = append(rows, postBoundaryRows(tc.prefix, 22)...)
			writeTranscriptJSONL(t, logsDir, "transcript.jsonl", rows)

			dbPath := pathutil.Abs(filepath.Join(base, tc.name+".sqlite"))
			db1, err := store.Open(dbPath, store.CreateIfMissing, store.ServerProfile)
			if err != nil {
				t.Fatal(err)
			}
			d1 := Deps{
				Store:                    func() (*store.DB, error) { return db1, nil },
				Env:                      &config.MapEnv{Vars: map[string]string{"AGY_DART_DB_PATH": string(dbPath)}, HomeDir: base, CwdDir: ws},
				BrainRoots:               []pathutil.Abs{pathutil.Abs(brain)},
				DisableDefaultBrainRoots: true,
			}

			resArgs, _ := json.Marshal(map[string]any{"cwd": ws, "sessionId": string(tc.sid)})
			resPay := d1.callResume(context.Background(), mcp.Call{Args: resArgs, Meta: mcp.Meta{ConversationID: string(tc.sid)}}).Fit(utf8cap.Budget(8800))
			if resPay.IsError {
				_ = db1.Close()
				t.Fatalf("ctx_resume error: %s", resPay.Text)
			}

			allArgs, _ := json.Marshal(map[string]any{"cwd": ws, "queries": []string{tc.prefix}, "limit": 20})
			allPay := d1.callSearch(context.Background(), mcp.Call{Args: allArgs, Meta: mcp.Meta{ConversationID: string(tc.sid)}}).Fit(utf8cap.Budget(8800))
			var allRes struct {
				TotalMatches int         `json:"totalMatches"`
				Hits         []store.Hit `json:"hits"`
			}
			if err := json.Unmarshal([]byte(allPay.Text), &allRes); err != nil {
				_ = db1.Close()
				t.Fatalf("unmarshal all search: %v (%s)", err, allPay.Text)
			}
			if allRes.TotalMatches != 4 || len(allRes.Hits) != 4 {
				_ = db1.Close()
				t.Fatalf("expected 4 historical hits (2 reads + 2 reports), got %d (%s)", allRes.TotalMatches, allPay.Text)
			}
			if strings.Contains(allPay.Text, "POST_DROP_EXCLUDED") {
				_ = db1.Close()
				t.Fatalf("post-drop read must be excluded from pre-compaction history: %s", allPay.Text)
			}

			needles := []string{"FILE_ALPHA_NEEDLE", "FILE_BETA_NEEDLE", "DIRECT_REPORT_NEEDLE", "HOST_REPORT_NEEDLE"}
			hitsByNeedle := make(map[string]store.Hit, len(needles))
			for _, needle := range needles {
				sArgs, _ := json.Marshal(map[string]any{"cwd": ws, "queries": []string{needle}})
				sPay := d1.callSearch(context.Background(), mcp.Call{Args: sArgs, Meta: mcp.Meta{ConversationID: string(tc.sid)}}).Fit(utf8cap.Budget(8800))
				var sr struct {
					TotalMatches int         `json:"totalMatches"`
					Hits         []store.Hit `json:"hits"`
				}
				if err := json.Unmarshal([]byte(sPay.Text), &sr); err != nil {
					_ = db1.Close()
					t.Fatal(err)
				}
				if sr.TotalMatches != 1 || len(sr.Hits) != 1 {
					_ = db1.Close()
					t.Fatalf("expected 1 hit for %s, got %s", needle, sPay.Text)
				}
				hitsByNeedle[needle] = sr.Hits[0]
			}
			if err := db1.Close(); err != nil {
				t.Fatal(err)
			}

			// Reopen DB and verify every handle expands via sourceId + ord.
			db2, err := store.Open(dbPath, store.MustExist, store.ServerProfile)
			if err != nil {
				t.Fatal(err)
			}
			defer db2.Close()
			d2 := Deps{
				Store:                    func() (*store.DB, error) { return db2, nil },
				Env:                      &config.MapEnv{Vars: map[string]string{"AGY_DART_DB_PATH": string(dbPath)}, HomeDir: base, CwdDir: ws},
				BrainRoots:               []pathutil.Abs{pathutil.Abs(brain)},
				DisableDefaultBrainRoots: true,
			}
			for _, needle := range needles {
				hit := hitsByNeedle[needle]
				eArgs, _ := json.Marshal(map[string]any{"cwd": ws, "sourceId": hit.SourceID, "ord": hit.Ord})
				ePay := d2.callSearch(context.Background(), mcp.Call{Args: eArgs, Meta: mcp.Meta{ConversationID: string(tc.sid)}}).Fit(utf8cap.Budget(8800))
				var win store.ChunkWindowResult
				if err := json.Unmarshal([]byte(ePay.Text), &win); err != nil {
					t.Fatalf("unmarshal expand for %s: %v (%s)", needle, err, ePay.Text)
				}
				if !strings.Contains(ePay.Text, `"found":true`) || len(win.Chunks) == 0 || !strings.Contains(win.Chunks[0].Body, needle) {
					t.Fatalf("expected expanded chunk containing %s after DB reopen, got %s", needle, ePay.Text)
				}
			}
		})
	}

	// Negative controls: no CHECKPOINT and no valid same-model token drop => 0 historical matches.
	controls := []struct {
		name string
		rows []map[string]any
	}{
		{
			name: "model_changed",
			rows: []map[string]any{
				{"type": "PLANNER_RESPONSE", "step_index": 20, "model": "same", "input_tokens": 155000, "cache_read_tokens": 70000, "output_tokens": 90},
				{"type": "PLANNER_RESPONSE", "step_index": 21, "model": "other", "input_tokens": 4500, "cache_read_tokens": 80, "output_tokens": 90},
			},
		},
		{
			name: "flat_usage",
			rows: []map[string]any{
				{"type": "PLANNER_RESPONSE", "step_index": 20, "model": "same", "input_tokens": 155000, "cache_read_tokens": 70000, "output_tokens": 90},
				{"type": "PLANNER_RESPONSE", "step_index": 21, "model": "same", "input_tokens": 152000, "cache_read_tokens": 69000, "output_tokens": 90},
			},
		},
		{
			name: "subagent_step",
			rows: []map[string]any{
				{"type": "PLANNER_RESPONSE", "step_index": 20, "model": "same", "input_tokens": 155000, "cache_read_tokens": 70000, "output_tokens": 90},
				{"type": "PLANNER_RESPONSE", "step_index": 21, "model": "same", "subagent": true, "input_tokens": 4500, "cache_read_tokens": 80, "output_tokens": 90},
			},
		},
		{
			name: "failed_step",
			rows: []map[string]any{
				{"type": "PLANNER_RESPONSE", "step_index": 20, "model": "same", "input_tokens": 155000, "cache_read_tokens": 70000, "output_tokens": 90},
				{"type": "PLANNER_RESPONSE", "step_index": 21, "model": "same", "status": "FAILED", "input_tokens": 4500, "cache_read_tokens": 80, "output_tokens": 90},
			},
		},
		{
			name: "same_step_index_coalesced",
			rows: []map[string]any{
				{"type": "PLANNER_RESPONSE", "step_index": 9, "model": "same", "input_tokens": 155000, "cache_read_tokens": 70000, "output_tokens": 90},
				{"type": "PLANNER_RESPONSE", "step_index": 9, "model": "same", "input_tokens": 4500, "cache_read_tokens": 80, "output_tokens": 90},
			},
		},
	}

	for _, ctrl := range controls {
		t.Run("control_"+ctrl.name, func(t *testing.T) {
			sid := identity.ConvID("conv-ctrl-" + ctrl.name)
			logsDir := filepath.Join(brain, string(sid), ".system_generated", "logs")
			prefix := "ctrl-" + ctrl.name
			rows := append(buildPreBoundaryRows(prefix), ctrl.rows...)
			writeTranscriptJSONL(t, logsDir, "transcript.jsonl", rows)

			dbPath := pathutil.Abs(filepath.Join(base, "ctrl-"+ctrl.name+".sqlite"))
			db, err := store.Open(dbPath, store.CreateIfMissing, store.ServerProfile)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			d := Deps{
				Store:                    func() (*store.DB, error) { return db, nil },
				Env:                      &config.MapEnv{Vars: map[string]string{"AGY_DART_DB_PATH": string(dbPath)}, HomeDir: base, CwdDir: ws},
				BrainRoots:               []pathutil.Abs{pathutil.Abs(brain)},
				DisableDefaultBrainRoots: true,
			}

			resArgs, _ := json.Marshal(map[string]any{"cwd": ws, "sessionId": string(sid)})
			d.callResume(context.Background(), mcp.Call{Args: resArgs, Meta: mcp.Meta{ConversationID: string(sid)}}).Fit(utf8cap.Budget(8800))

			sArgs, _ := json.Marshal(map[string]any{"cwd": ws, "queries": []string{prefix}})
			sPay := d.callSearch(context.Background(), mcp.Call{Args: sArgs, Meta: mcp.Meta{ConversationID: string(sid)}}).Fit(utf8cap.Budget(8800))
			var sr struct {
				TotalMatches int `json:"totalMatches"`
			}
			if err := json.Unmarshal([]byte(sPay.Text), &sr); err != nil {
				t.Fatalf("unmarshal control search: %v (%s)", err, sPay.Text)
			}
			if sr.TotalMatches != 0 {
				t.Fatalf("negative control %s expected 0 matches, got %d (%s)", ctrl.name, sr.TotalMatches, sPay.Text)
			}
		})
	}
}

func TestSubagentMultipleDeliveriesAndMetadataRejection(t *testing.T) {
	base := t.TempDir()
	ws := filepath.Join(base, "ws")
	brain := filepath.Join(base, "brain")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	sid := identity.ConvID("conv-subagent-multi")
	logsDir := filepath.Join(brain, string(sid), ".system_generated", "logs")

	rows := []map[string]any{
		{
			"type":       "PLANNER_RESPONSE",
			"step_index": 1,
			"created_at": "2026-06-01T10:00:00Z",
			"tool_calls": []any{
				map[string]any{"id": "call-2", "name": "invoke_subagent", "args": map[string]any{"Prompt": "do work"}},
				map[string]any{"id": "call-3", "name": "invoke_subagent", "args": map[string]any{"Prompt": "do meta"}},
			},
		},
		{
			"type":         "TOOL_RESULT",
			"step_index":   2,
			"tool_call_id": "call-2",
			"created_at":   "2026-06-01T10:00:01Z",
			"content":      "Launched child-2",
			"tool_result":  map[string]any{"conversationId": "child-2"},
		},
		{
			"type":         "TOOL_RESULT",
			"step_index":   3,
			"tool_call_id": "call-3",
			"created_at":   "2026-06-01T10:00:02Z",
			"content": []any{
				map[string]any{"type": "text", "text": "Launched child-3"},
				map[string]any{"type": "metadata", "text": "UNDELIVERED_TEXT"},
				map[string]any{"type": "thought", "text": "SECRET_THOUGHT"},
			},
			"tool_result": map[string]any{"conversationId": "child-3", "summary": "UNDELIVERED_TEXT"},
		},
		{
			"type":       "SYSTEM_MESSAGE",
			"source":     "SYSTEM",
			"step_index": 4,
			"created_at": "2026-06-01T10:00:03Z",
			"content":    "[Message] timestamp=2026-06-01T10:00:03Z sender=child-2 priority=HIGH content=PROGRESSBETA",
		},
		{
			"type":       "SYSTEM_MESSAGE",
			"source":     "SYSTEM",
			"step_index": 5,
			"created_at": "2026-06-01T10:00:04Z",
			"content":    "[Message] timestamp=2026-06-01T10:00:04Z sender=child-2 priority=HIGH content=FINALBETA",
		},
		{
			"type":       "SYSTEM_MESSAGE",
			"source":     "SYSTEM",
			"step_index": 6,
			"created_at": "2026-06-01T10:00:05Z",
			"content":    "[Message] timestamp=2026-06-01T10:00:05Z sender=child-unknown priority=HIGH content=UNKNOWN_SENDER_PAYLOAD",
		},
		{
			"type":       "CHECKPOINT",
			"step_index": 7,
			"created_at": "2026-06-01T10:01:00Z",
		},
	}
	writeTranscriptJSONL(t, logsDir, "transcript.jsonl", rows)

	dbPath := pathutil.Abs(filepath.Join(base, "state.sqlite"))
	db, err := store.Open(dbPath, store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	d := Deps{
		Store:                    func() (*store.DB, error) { return db, nil },
		Env:                      &config.MapEnv{Vars: map[string]string{"AGY_DART_DB_PATH": string(dbPath)}, HomeDir: base, CwdDir: ws},
		BrainRoots:               []pathutil.Abs{pathutil.Abs(brain)},
		DisableDefaultBrainRoots: true,
	}

	resArgs, _ := json.Marshal(map[string]any{"cwd": ws, "sessionId": string(sid)})
	d.callResume(context.Background(), mcp.Call{Args: resArgs, Meta: mcp.Meta{ConversationID: string(sid)}}).Fit(utf8cap.Budget(8800))

	for _, needle := range []string{"PROGRESSBETA", "FINALBETA"} {
		sArgs, _ := json.Marshal(map[string]any{"cwd": ws, "queries": []string{needle}})
		sPay := d.callSearch(context.Background(), mcp.Call{Args: sArgs, Meta: mcp.Meta{ConversationID: string(sid)}}).Fit(utf8cap.Budget(8800))
		var sr struct {
			TotalMatches int `json:"totalMatches"`
		}
		if err := json.Unmarshal([]byte(sPay.Text), &sr); err != nil {
			t.Fatalf("unmarshal search %s: %v (%s)", needle, err, sPay.Text)
		}
		if sr.TotalMatches != 1 {
			t.Fatalf("expected 1 match for %s, got %d (%s)", needle, sr.TotalMatches, sPay.Text)
		}
	}

	for _, bad := range []string{"UNDELIVERED_TEXT", "SECRET_THOUGHT", "UNKNOWN_SENDER_PAYLOAD"} {
		sArgs, _ := json.Marshal(map[string]any{"cwd": ws, "queries": []string{bad}})
		sPay := d.callSearch(context.Background(), mcp.Call{Args: sArgs, Meta: mcp.Meta{ConversationID: string(sid)}}).Fit(utf8cap.Budget(8800))
		var sr struct {
			TotalMatches int `json:"totalMatches"`
		}
		if err := json.Unmarshal([]byte(sPay.Text), &sr); err != nil {
			t.Fatalf("unmarshal search %s: %v (%s)", bad, err, sPay.Text)
		}
		if sr.TotalMatches != 0 {
			t.Fatalf("expected 0 matches for rejected %s, got %d (%s)", bad, sr.TotalMatches, sPay.Text)
		}
	}
}

func TestValidFileNotFoundPrefixWithSuccessTrue(t *testing.T) {
	base := t.TempDir()
	ws := filepath.Join(base, "ws")
	brain := filepath.Join(base, "brain")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	sid := identity.ConvID("conv-fnf-prefix")
	logsDir := filepath.Join(brain, string(sid), ".system_generated", "logs")

	rows := []map[string]any{
		{
			"type":       "PLANNER_RESPONSE",
			"step_index": 1,
			"created_at": "2026-06-01T10:00:00Z",
			"tool_calls": []any{
				map[string]any{"id": "c_ok", "name": "read_file", "args": map[string]any{"Path": "notes.txt"}},
				map[string]any{"id": "c_err1", "name": "read_file", "args": map[string]any{"Path": "missing1.txt"}},
				map[string]any{"id": "c_err2", "name": "read_file", "args": map[string]any{"Path": "missing2.txt"}},
			},
		},
		{
			"type":         "TOOL_RESULT",
			"step_index":   2,
			"tool_call_id": "c_ok",
			"success":      true,
			"created_at":   "2026-06-01T10:00:01Z",
			"content":      "File not found examples\nFILEBRAVO24",
		},
		{
			"type":         "TOOL_RESULT",
			"step_index":   3,
			"tool_call_id": "c_err1",
			"is_error":     true,
			"created_at":   "2026-06-01T10:00:02Z",
			"content":      "FAILED_READ_CONTROL_1",
		},
		{
			"type":         "TOOL_RESULT",
			"step_index":   4,
			"tool_call_id": "c_err2",
			"created_at":   "2026-06-01T10:00:03Z",
			"content":      "File not found: missing2.txt FAILED_READ_CONTROL_2",
		},
		{
			"type":       "CHECKPOINT",
			"step_index": 5,
			"created_at": "2026-06-01T10:01:00Z",
		},
	}
	writeTranscriptJSONL(t, logsDir, "transcript.jsonl", rows)

	dbPath := pathutil.Abs(filepath.Join(base, "state.sqlite"))
	db, err := store.Open(dbPath, store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	d := Deps{
		Store:                    func() (*store.DB, error) { return db, nil },
		Env:                      &config.MapEnv{Vars: map[string]string{"AGY_DART_DB_PATH": string(dbPath)}, HomeDir: base, CwdDir: ws},
		BrainRoots:               []pathutil.Abs{pathutil.Abs(brain)},
		DisableDefaultBrainRoots: true,
	}

	resArgs, _ := json.Marshal(map[string]any{"cwd": ws, "sessionId": string(sid)})
	d.callResume(context.Background(), mcp.Call{Args: resArgs, Meta: mcp.Meta{ConversationID: string(sid)}}).Fit(utf8cap.Budget(8800))

	sArgs, _ := json.Marshal(map[string]any{"cwd": ws, "queries": []string{"FILEBRAVO24"}})
	sPay := d.callSearch(context.Background(), mcp.Call{Args: sArgs, Meta: mcp.Meta{ConversationID: string(sid)}}).Fit(utf8cap.Budget(8800))
	var sr struct {
		TotalMatches int `json:"totalMatches"`
	}
	if err := json.Unmarshal([]byte(sPay.Text), &sr); err != nil {
		t.Fatalf("unmarshal search: %v (%s)", err, sPay.Text)
	}
	if sr.TotalMatches != 1 {
		t.Fatalf("expected 1 match for FILEBRAVO24, got %d (%s)", sr.TotalMatches, sPay.Text)
	}

	for _, ctrl := range []string{"FAILED_READ_CONTROL_1", "FAILED_READ_CONTROL_2"} {
		cArgs, _ := json.Marshal(map[string]any{"cwd": ws, "queries": []string{ctrl}})
		cPay := d.callSearch(context.Background(), mcp.Call{Args: cArgs, Meta: mcp.Meta{ConversationID: string(sid)}}).Fit(utf8cap.Budget(8800))
		var csr struct {
			TotalMatches int `json:"totalMatches"`
		}
		if err := json.Unmarshal([]byte(cPay.Text), &csr); err != nil {
			t.Fatalf("unmarshal search %s: %v", ctrl, err)
		}
		if csr.TotalMatches != 0 {
			t.Fatalf("expected 0 matches for %s, got %d (%s)", ctrl, csr.TotalMatches, cPay.Text)
		}
	}
}

func TestParallelIDLessReadSlicesReverseOrderAndStringifiedRanges(t *testing.T) {
	base := t.TempDir()
	ws := filepath.Join(base, "ws")
	brain := filepath.Join(base, "brain")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	sid := identity.ConvID("conv-idless-reverse")
	logsDir := filepath.Join(brain, string(sid), ".system_generated", "logs")

	rows := []map[string]any{
		{
			"type":       "PLANNER_RESPONSE",
			"step_index": 1,
			"created_at": "2026-06-01T10:00:00Z",
			"tool_calls": []any{
				map[string]any{"name": "read_slices", "args": map[string]any{"lineRanges": []any{"a.txt:1-1"}}},
				map[string]any{"name": "read_slices", "args": map[string]any{"lineRanges": []any{"b.txt:1-1"}}},
			},
		},
		{
			"type":       "TOOL_RESULT",
			"step_index": 2,
			"created_at": "2026-06-01T10:00:01Z",
			"content":    "## Slice: b.txt (1 lines)\n--- L1-L1 (of 1) ---\n1: NEEDLE_B_REVERSE",
		},
		{
			"type":       "TOOL_RESULT",
			"step_index": 3,
			"created_at": "2026-06-01T10:00:02Z",
			"content":    "## Slice: a.txt (1 lines)\n--- L1-L1 (of 1) ---\n1: NEEDLE_A_REVERSE",
		},
		{
			"type":       "PLANNER_RESPONSE",
			"step_index": 4,
			"created_at": "2026-06-01T10:00:03Z",
			"tool_calls": []any{
				map[string]any{"name": "read_slices", "args": map[string]any{"lineRanges": []any{"dup.txt:1-1"}}},
				map[string]any{"name": "read_slices", "args": map[string]any{"lineRanges": []any{"dup.txt:1-1"}}},
			},
		},
		{
			"type":       "TOOL_RESULT",
			"step_index": 5,
			"created_at": "2026-06-01T10:00:04Z",
			"content":    "## Slice: dup.txt (1 lines)\n--- L1-L1 (of 1) ---\n1: AMBIGUOUS_DUP_NEEDLE",
		},
		{
			"type":       "PLANNER_RESPONSE",
			"step_index": 6,
			"created_at": "2026-06-01T10:00:05Z",
			"tool_calls": []any{
				map[string]any{"name": "read_slices", "args": map[string]any{"lineRanges": `["c.txt:1-1"]`}},
			},
		},
		{
			"type":       "TOOL_RESULT",
			"step_index": 7,
			"created_at": "2026-06-01T10:00:06Z",
			"content":    "## Slice: c.txt (1 lines)\n--- L1-L1 (of 1) ---\n1: STRINGIFIED_RANGE_NEEDLE",
		},
		{
			"type":       "CHECKPOINT",
			"step_index": 8,
			"created_at": "2026-06-01T10:01:00Z",
		},
	}
	writeTranscriptJSONL(t, logsDir, "transcript.jsonl", rows)

	dbPath := pathutil.Abs(filepath.Join(base, "state.sqlite"))
	db, err := store.Open(dbPath, store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	d := Deps{
		Store:                    func() (*store.DB, error) { return db, nil },
		Env:                      &config.MapEnv{Vars: map[string]string{"AGY_DART_DB_PATH": string(dbPath)}, HomeDir: base, CwdDir: ws},
		BrainRoots:               []pathutil.Abs{pathutil.Abs(brain)},
		DisableDefaultBrainRoots: true,
	}

	resArgs, _ := json.Marshal(map[string]any{"cwd": ws, "sessionId": string(sid)})
	d.callResume(context.Background(), mcp.Call{Args: resArgs, Meta: mcp.Meta{ConversationID: string(sid)}}).Fit(utf8cap.Budget(8800))

	for _, needle := range []string{"NEEDLE_A_REVERSE", "NEEDLE_B_REVERSE", "STRINGIFIED_RANGE_NEEDLE"} {
		sArgs, _ := json.Marshal(map[string]any{"cwd": ws, "queries": []string{needle}})
		sPay := d.callSearch(context.Background(), mcp.Call{Args: sArgs, Meta: mcp.Meta{ConversationID: string(sid)}}).Fit(utf8cap.Budget(8800))
		var sr struct {
			TotalMatches int `json:"totalMatches"`
		}
		if err := json.Unmarshal([]byte(sPay.Text), &sr); err != nil {
			t.Fatalf("unmarshal search %s: %v", needle, err)
		}
		if sr.TotalMatches != 1 {
			t.Fatalf("expected 1 match for %s, got %d (%s)", needle, sr.TotalMatches, sPay.Text)
		}
	}

	ambArgs, _ := json.Marshal(map[string]any{"cwd": ws, "queries": []string{"AMBIGUOUS_DUP_NEEDLE"}})
	ambPay := d.callSearch(context.Background(), mcp.Call{Args: ambArgs, Meta: mcp.Meta{ConversationID: string(sid)}}).Fit(utf8cap.Budget(8800))
	var ambSR struct {
		TotalMatches int `json:"totalMatches"`
	}
	if err := json.Unmarshal([]byte(ambPay.Text), &ambSR); err != nil {
		t.Fatalf("unmarshal search ambiguous: %v", err)
	}
	if ambSR.TotalMatches != 0 {
		t.Fatalf("expected 0 matches for ambiguous duplicate, got %d (%s)", ambSR.TotalMatches, ambPay.Text)
	}
}

func TestUTF16ReadSlicesEncodingSuffixRecovery(t *testing.T) {
	base := t.TempDir()
	ws := filepath.Join(base, "ws")
	brain := filepath.Join(base, "brain")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}

	// Write a real UTF-16LE BOM file and render it through fasttools read_slices.
	text := "line one\nUTF16_RECOVERY_TOKEN\n"
	var u16 []byte
	u16 = append(u16, 0xFF, 0xFE)
	for _, r := range text {
		u16 = append(u16, byte(r), byte(r>>8))
	}
	if err := os.WriteFile(filepath.Join(ws, "utf16.txt"), u16, 0o644); err != nil {
		t.Fatal(err)
	}

	var readSlicesTool mcp.Tool
	for _, tl := range fasttools.Tools(fasttools.Deps{}) {
		if tl.Name == "read_slices" {
			readSlicesTool = tl
			break
		}
	}
	if readSlicesTool.Call == nil {
		t.Fatal("read_slices tool not found")
	}
	rsArgs, _ := json.Marshal(map[string]any{"cwd": ws, "lineRanges": []string{"utf16.txt:1-2"}})
	rsRes := readSlicesTool.Call(context.Background(), mcp.Call{Args: rsArgs}).Fit(utf8cap.Budget(8800))
	if rsRes.IsError || !strings.Contains(rsRes.Text, "[encoding: utf-16le, read-only]") {
		t.Fatalf("unexpected fasttools read_slices output: isErr=%v text=%s", rsRes.IsError, rsRes.Text)
	}

	sid := identity.ConvID("conv-utf16-recover")
	logsDir := filepath.Join(brain, string(sid), ".system_generated", "logs")
	rows := []map[string]any{
		{
			"type":       "PLANNER_RESPONSE",
			"step_index": 1,
			"created_at": "2026-06-01T10:00:00Z",
			"tool_calls": []any{
				map[string]any{"id": "c_u16", "name": "read_slices", "args": map[string]any{"lineRanges": []any{"utf16.txt:1-2"}}},
			},
		},
		{
			"type":         "TOOL_RESULT",
			"step_index":   2,
			"tool_call_id": "c_u16",
			"created_at":   "2026-06-01T10:00:01Z",
			"content":      rsRes.Text,
		},
		{
			"type":       "CHECKPOINT",
			"step_index": 3,
			"created_at": "2026-06-01T10:01:00Z",
		},
	}
	writeTranscriptJSONL(t, logsDir, "transcript.jsonl", rows)

	dbPath := pathutil.Abs(filepath.Join(base, "state.sqlite"))
	db1, err := store.Open(dbPath, store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	d1 := Deps{
		Store:                    func() (*store.DB, error) { return db1, nil },
		Env:                      &config.MapEnv{Vars: map[string]string{"AGY_DART_DB_PATH": string(dbPath)}, HomeDir: base, CwdDir: ws},
		BrainRoots:               []pathutil.Abs{pathutil.Abs(brain)},
		DisableDefaultBrainRoots: true,
	}
	resArgs, _ := json.Marshal(map[string]any{"cwd": ws, "sessionId": string(sid)})
	d1.callResume(context.Background(), mcp.Call{Args: resArgs, Meta: mcp.Meta{ConversationID: string(sid)}}).Fit(utf8cap.Budget(8800))

	sArgs, _ := json.Marshal(map[string]any{"cwd": ws, "queries": []string{"UTF16_RECOVERY_TOKEN"}})
	sPay := d1.callSearch(context.Background(), mcp.Call{Args: sArgs, Meta: mcp.Meta{ConversationID: string(sid)}}).Fit(utf8cap.Budget(8800))
	var sr struct {
		TotalMatches int `json:"totalMatches"`
		Hits         []struct {
			SourceID string `json:"sourceId"`
			Ord      int    `json:"ord"`
		} `json:"hits"`
	}
	if err := json.Unmarshal([]byte(sPay.Text), &sr); err != nil {
		t.Fatalf("unmarshal search: %v (%s)", err, sPay.Text)
	}
	if sr.TotalMatches != 1 || len(sr.Hits) != 1 {
		t.Fatalf("expected 1 hit for UTF16_RECOVERY_TOKEN, got %s", sPay.Text)
	}
	_ = db1.Close()

	// Reopen DB and expand handle.
	db2, err := store.Open(dbPath, store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer db2.Close()
	d2 := Deps{
		Store:                    func() (*store.DB, error) { return db2, nil },
		Env:                      &config.MapEnv{Vars: map[string]string{"AGY_DART_DB_PATH": string(dbPath)}, HomeDir: base, CwdDir: ws},
		BrainRoots:               []pathutil.Abs{pathutil.Abs(brain)},
		DisableDefaultBrainRoots: true,
	}
	expArgs, _ := json.Marshal(map[string]any{"cwd": ws, "sourceId": sr.Hits[0].SourceID, "ord": sr.Hits[0].Ord})
	expPay := d2.callSearch(context.Background(), mcp.Call{Args: expArgs, Meta: mcp.Meta{ConversationID: string(sid)}}).Fit(utf8cap.Budget(8800))
	var er struct {
		Found  bool `json:"found"`
		Chunks []struct {
			Body string `json:"body"`
		} `json:"chunks"`
	}
	if err := json.Unmarshal([]byte(expPay.Text), &er); err != nil {
		t.Fatalf("unmarshal expand: %v (%s)", err, expPay.Text)
	}
	if !er.Found || len(er.Chunks) == 0 || !strings.Contains(er.Chunks[0].Body, "UTF16_RECOVERY_TOKEN") {
		t.Fatalf("expected expanded UTF-16LE chunk, got %s", expPay.Text)
	}
}

func TestNodeV1224ReportHandleUpgradeCompat(t *testing.T) {
	base := t.TempDir()
	ws := filepath.Join(base, "ws")
	brain := filepath.Join(base, "brain")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	sid := identity.ConvID("conv-node-upgrade")
	logsDir := filepath.Join(brain, string(sid), ".system_generated", "logs")
	reportBody := "Report <alpha> & omega NODE_COMPAT_BODY"

	rows := []map[string]any{
		{
			"type":       "PLANNER_RESPONSE",
			"step_index": 1,
			"created_at": "2026-06-01T10:00:00Z",
			"tool_calls": []any{
				map[string]any{"id": "call-node-1", "name": "invoke_subagent", "args": map[string]any{"Prompt": "run"}},
			},
		},
		{
			"type":         "TOOL_RESULT",
			"step_index":   2,
			"tool_call_id": "call-node-1",
			"created_at":   "2026-06-01T10:00:01Z",
			"content":      "Launched child-node",
			"tool_result":  map[string]any{"conversationId": "child-node"},
		},
		{
			"type":       "SYSTEM_MESSAGE",
			"source":     "SYSTEM",
			"step_index": 3,
			"created_at": "2026-06-01T10:00:02Z",
			"content":    "[Message] timestamp=2026-06-01T10:00:02Z sender=child-node priority=HIGH content=" + reportBody,
		},
		{
			"type":       "CHECKPOINT",
			"step_index": 4,
			"created_at": "2026-06-01T10:01:00Z",
		},
	}
	writeTranscriptJSONL(t, logsDir, "transcript.jsonl", rows)

	// Compute the exact Node e78b37d2 sourceId:
	// sourceIdOf([conversationId, wsKey, { child, call }, body])
	wsKey := rhWorkspaceKey(ws)
	rawNodeJSON := fmt.Sprintf(`[%q,%q,{"child":%q,"call":%q},%q]`, string(sid), wsKey, "child-node", "call-node-1", reportBody)
	sum := sha256.Sum256([]byte(rawNodeJSON))
	nodeSourceID := "read-history:" + hex.EncodeToString(sum[:])

	dbPath := pathutil.Abs(filepath.Join(base, "state.sqlite"))
	db, err := store.Open(dbPath, store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	d := Deps{
		Store:                    func() (*store.DB, error) { return db, nil },
		Env:                      &config.MapEnv{Vars: map[string]string{"AGY_DART_DB_PATH": string(dbPath)}, HomeDir: base, CwdDir: ws},
		BrainRoots:               []pathutil.Abs{pathutil.Abs(brain)},
		DisableDefaultBrainRoots: true,
	}

	// Rebuild index in Go, then expand the pre-computed Node v1.22.4 handle.
	resArgs, _ := json.Marshal(map[string]any{"cwd": ws, "sessionId": string(sid)})
	d.callResume(context.Background(), mcp.Call{Args: resArgs, Meta: mcp.Meta{ConversationID: string(sid)}}).Fit(utf8cap.Budget(8800))

	expArgs, _ := json.Marshal(map[string]any{"cwd": ws, "sourceId": nodeSourceID, "ord": 0})
	expPay := d.callSearch(context.Background(), mcp.Call{Args: expArgs, Meta: mcp.Meta{ConversationID: string(sid)}}).Fit(utf8cap.Budget(8800))
	var er struct {
		Found  bool `json:"found"`
		Chunks []struct {
			Body string `json:"body"`
		} `json:"chunks"`
	}
	if err := json.Unmarshal([]byte(expPay.Text), &er); err != nil {
		t.Fatalf("unmarshal expand: %v (%s)", err, expPay.Text)
	}
	if !er.Found || len(er.Chunks) == 0 || er.Chunks[0].Body != reportBody {
		t.Fatalf("expected Node v1.22.4 handle %s to expand to %q, got %s", nodeSourceID, reportBody, expPay.Text)
	}
}

func TestSubagentConflictingParentInvalidatesEvenWithDirectSummary(t *testing.T) {
	base := t.TempDir()
	ws := filepath.Join(base, "ws")
	brain := filepath.Join(base, "brain")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	sid := identity.ConvID("conv-conflict-direct")
	logsDir := filepath.Join(brain, string(sid), ".system_generated", "logs")

	rows := []map[string]any{
		{
			"type":       "PLANNER_RESPONSE",
			"step_index": 1,
			"created_at": "2026-06-01T10:00:00Z",
			"tool_calls": []any{
				map[string]any{"id": "call-1", "name": "invoke_subagent", "args": map[string]any{"Prompt": "first"}},
			},
		},
		{
			"type":         "TOOL_RESULT",
			"step_index":   2,
			"tool_call_id": "call-1",
			"created_at":   "2026-06-01T10:00:01Z",
			"content":      "Launched c-dup asynchronously",
			"tool_result":  map[string]any{"conversationId": "c-dup"},
		},
		{
			"type":       "PLANNER_RESPONSE",
			"step_index": 3,
			"created_at": "2026-06-01T10:00:02Z",
			"tool_calls": []any{
				map[string]any{"id": "call-2", "name": "invoke_subagent", "args": map[string]any{"Prompt": "second"}},
			},
		},
		{
			"type":         "TOOL_RESULT",
			"step_index":   4,
			"tool_call_id": "call-2",
			"created_at":   "2026-06-01T10:00:03Z",
			"content":      "Direct summary from call-2: DIRECT_DUP_SUMMARY",
			"tool_result":  map[string]any{"conversationId": "c-dup", "summary": "DIRECT_DUP_SUMMARY"},
		},
		{
			"type":       "SYSTEM_MESSAGE",
			"source":     "SYSTEM",
			"step_index": 5,
			"created_at": "2026-06-01T10:00:04Z",
			"content":    "[Message] timestamp=2026-06-01T10:00:04Z sender=c-dup priority=HIGH content=CONFLICT_SPOOF_MSG",
		},
		{
			"type":       "CHECKPOINT",
			"step_index": 6,
			"created_at": "2026-06-01T10:01:00Z",
		},
	}
	writeTranscriptJSONL(t, logsDir, "transcript.jsonl", rows)

	dbPath := pathutil.Abs(filepath.Join(base, "state.sqlite"))
	db, err := store.Open(dbPath, store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	d := Deps{
		Store:                    func() (*store.DB, error) { return db, nil },
		Env:                      &config.MapEnv{Vars: map[string]string{"AGY_DART_DB_PATH": string(dbPath)}, HomeDir: base, CwdDir: ws},
		BrainRoots:               []pathutil.Abs{pathutil.Abs(brain)},
		DisableDefaultBrainRoots: true,
	}

	resArgs, _ := json.Marshal(map[string]any{"cwd": ws, "sessionId": string(sid)})
	d.callResume(context.Background(), mcp.Call{Args: resArgs, Meta: mcp.Meta{ConversationID: string(sid)}}).Fit(utf8cap.Budget(8800))

	spoofArgs, _ := json.Marshal(map[string]any{"cwd": ws, "queries": []string{"CONFLICT_SPOOF_MSG"}})
	spoofPay := d.callSearch(context.Background(), mcp.Call{Args: spoofArgs, Meta: mcp.Meta{ConversationID: string(sid)}}).Fit(utf8cap.Budget(8800))
	var spoofRes struct {
		TotalMatches int `json:"totalMatches"`
		Hits         []any
	}
	if err := json.Unmarshal([]byte(spoofPay.Text), &spoofRes); err != nil {
		t.Fatalf("unmarshal spoof search: %v (%s)", err, spoofPay.Text)
	}
	if spoofRes.TotalMatches != 0 || len(spoofRes.Hits) != 0 {
		t.Fatalf("expected 0 hits for CONFLICT_SPOOF_MSG after conflicting parent launch, got %s", spoofPay.Text)
	}
}

func TestSubagentDirectSummaryPlusHostFollowupBothRecovered(t *testing.T) {
	base := t.TempDir()
	ws := filepath.Join(base, "ws")
	brain := filepath.Join(base, "brain")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	sid := identity.ConvID("conv-direct-plus-followup")
	logsDir := filepath.Join(brain, string(sid), ".system_generated", "logs")

	rows := []map[string]any{
		{
			"type":       "PLANNER_RESPONSE",
			"step_index": 1,
			"created_at": "2026-06-01T10:00:00Z",
			"tool_calls": []any{
				map[string]any{"id": "call-sub-1", "name": "invoke_subagent", "args": map[string]any{"Prompt": "run"}},
			},
		},
		{
			"type":         "TOOL_RESULT",
			"step_index":   2,
			"tool_call_id": "call-sub-1",
			"created_at":   "2026-06-01T10:00:01Z",
			"content":      "Returned direct summary: DIRECT_A",
			"tool_result":  map[string]any{"conversationId": "child-follow", "summary": "DIRECT_A"},
		},
		{
			"type":       "SYSTEM_MESSAGE",
			"source":     "SYSTEM",
			"step_index": 3,
			"created_at": "2026-06-01T10:00:02Z",
			"content":    "[Message] timestamp=2026-06-01T10:00:02Z sender=child-follow priority=HIGH content=HOST_FOLLOWUP_B",
		},
		{
			"type":       "SYSTEM_MESSAGE",
			"source":     "SYSTEM",
			"step_index": 4,
			"created_at": "2026-06-01T10:00:03Z",
			"content":    "[Message] timestamp=2026-06-01T10:00:03Z sender=child-follow priority=HIGH content=PROGRESSBETA",
		},
		{
			"type":       "SYSTEM_MESSAGE",
			"source":     "SYSTEM",
			"step_index": 5,
			"created_at": "2026-06-01T10:00:04Z",
			"content":    "[Message] timestamp=2026-06-01T10:00:04Z sender=child-follow priority=HIGH content=FINALBETA",
		},
		{
			"type":       "CHECKPOINT",
			"step_index": 6,
			"created_at": "2026-06-01T10:01:00Z",
		},
	}
	writeTranscriptJSONL(t, logsDir, "transcript.jsonl", rows)
	writeTranscriptJSONL(t, logsDir, "transcript_full.jsonl", rows)

	dbPath := pathutil.Abs(filepath.Join(base, "state.sqlite"))
	db, err := store.Open(dbPath, store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	d := Deps{
		Store:                    func() (*store.DB, error) { return db, nil },
		Env:                      &config.MapEnv{Vars: map[string]string{"AGY_DART_DB_PATH": string(dbPath)}, HomeDir: base, CwdDir: ws},
		BrainRoots:               []pathutil.Abs{pathutil.Abs(brain)},
		DisableDefaultBrainRoots: true,
	}

	resArgs, _ := json.Marshal(map[string]any{"cwd": ws, "sessionId": string(sid)})
	d.callResume(context.Background(), mcp.Call{Args: resArgs, Meta: mcp.Meta{ConversationID: string(sid)}}).Fit(utf8cap.Budget(8800))

	for _, tok := range []string{"DIRECT_A", "HOST_FOLLOWUP_B", "PROGRESSBETA", "FINALBETA"} {
		sArgs, _ := json.Marshal(map[string]any{"cwd": ws, "queries": []string{tok}})
		sPay := d.callSearch(context.Background(), mcp.Call{Args: sArgs, Meta: mcp.Meta{ConversationID: string(sid)}}).Fit(utf8cap.Budget(8800))
		var sr struct {
			TotalMatches int `json:"totalMatches"`
			Hits         []struct {
				SourceID string `json:"sourceId"`
			} `json:"hits"`
		}
		if err := json.Unmarshal([]byte(sPay.Text), &sr); err != nil {
			t.Fatalf("unmarshal search %s: %v (%s)", tok, err, sPay.Text)
		}
		if sr.TotalMatches != 1 || len(sr.Hits) != 1 {
			t.Fatalf("expected 1 deduplicated hit for %s, got %s", tok, sPay.Text)
		}
	}
}
