package contexttools

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"agy-dart/internal/config"
	"agy-dart/internal/identity"
	"agy-dart/internal/mcp"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/store"
	"agy-dart/internal/utf8cap"
)

func toFileURLForTest(p string) string {
	slash := filepath.ToSlash(p)
	parts := strings.Split(slash, "/")
	for i, part := range parts {
		if runtime.GOOS == "windows" && i == 0 && len(part) == 2 && part[1] == ':' {
			continue
		}
		parts[i] = url.PathEscape(part)
	}
	encoded := strings.Join(parts, "/")
	if strings.HasPrefix(encoded, "/") {
		return "file://" + encoded
	}
	return "file:///" + encoded
}

func newReview4Deps(t *testing.T, base, ws, brain string) (Deps, *store.DB) {
	t.Helper()
	dbPath := pathutil.Abs(filepath.Join(base, "state.sqlite"))
	db, err := store.Open(dbPath, store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return Deps{
		Store:                    func() (*store.DB, error) { return db, nil },
		Env:                      &config.MapEnv{Vars: map[string]string{"AGY_DART_DB_PATH": string(dbPath)}, HomeDir: base, CwdDir: ws},
		BrainRoots:               []pathutil.Abs{pathutil.Abs(brain)},
		DisableDefaultBrainRoots: true,
	}, db
}

func TestReview4DuplicateToolResultAndAmbiguousReopen(t *testing.T) {
	t.Run("duplicate_result_for_matched_id_preserves_batch", func(t *testing.T) {
		base := t.TempDir()
		ws := filepath.Join(base, "ws")
		brain := filepath.Join(base, "brain")
		if err := os.MkdirAll(ws, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(ws, "a.txt"), []byte("DISK_A\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(ws, "b.txt"), []byte("DISK_B\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		sid := identity.ConvID("r4-p3a")
		logsDir := filepath.Join(brain, string(sid), ".system_generated", "logs")
		writeTranscriptJSONL(t, logsDir, "transcript.jsonl", []map[string]any{
			{
				"type":       "PLANNER_RESPONSE",
				"step_index": 1,
				"created_at": "2026-12-10T01:00:00Z",
				"tool_calls": []any{
					map[string]any{"id": "a", "name": "read_file", "args": map[string]any{"Path": filepath.Join(ws, "a.txt")}},
					map[string]any{"id": "b", "name": "read_file", "args": map[string]any{"Path": filepath.Join(ws, "b.txt")}},
				},
			},
			{"type": "TOOL_RESULT", "step_index": 2, "tool_call_id": "a", "status": "DONE", "created_at": "2026-12-10T01:00:01Z", "content": "OLD_A77"},
			{"type": "TOOL_RESULT", "step_index": 3, "tool_call_id": "a", "status": "DONE", "created_at": "2026-12-10T01:00:02Z", "content": "OLD_A77"},
			{"type": "TOOL_RESULT", "step_index": 4, "tool_call_id": "b", "status": "DONE", "created_at": "2026-12-10T01:00:03Z", "content": "OLD_B98"},
			{"type": "CHECKPOINT", "step_index": 5, "compacted": true, "created_at": "2026-12-10T01:01:00Z"},
		})

		d, _ := newReview4Deps(t, base, ws, brain)
		resArgs, _ := json.Marshal(map[string]any{"cwd": ws, "sessionId": string(sid)})
		d.callResume(context.Background(), mcp.Call{Args: resArgs, Meta: mcp.Meta{ConversationID: string(sid)}}).Fit(utf8cap.Budget(8800))

		for _, marker := range []string{"OLD_A77", "OLD_B98"} {
			sArgs, _ := json.Marshal(map[string]any{"cwd": ws, "sessionId": string(sid), "scope": "session", "queries": []string{marker}})
			sPay := d.callSearch(context.Background(), mcp.Call{Args: sArgs, Meta: mcp.Meta{ConversationID: string(sid)}}).Fit(utf8cap.Budget(8800))
			var sr struct {
				TotalMatches int `json:"totalMatches"`
				Hits         []struct {
					SourceID string `json:"sourceId"`
					Ord      int    `json:"ord"`
				} `json:"hits"`
			}
			if err := json.Unmarshal([]byte(sPay.Text), &sr); err != nil {
				t.Fatalf("unmarshal search %s: %v", marker, err)
			}
			if sr.TotalMatches != 1 || len(sr.Hits) != 1 {
				t.Fatalf("%s: expected 1 hit, got %s", marker, sPay.Text)
			}
			expArgs, _ := json.Marshal(map[string]any{"cwd": ws, "sessionId": string(sid), "sourceId": sr.Hits[0].SourceID, "ord": sr.Hits[0].Ord})
			expPay := d.callSearch(context.Background(), mcp.Call{Args: expArgs, Meta: mcp.Meta{ConversationID: string(sid)}}).Fit(utf8cap.Budget(8800))
			if !strings.Contains(expPay.Text, `"found":true`) || !strings.Contains(expPay.Text, marker) {
				t.Fatalf("%s: expand failed: %s", marker, expPay.Text)
			}
		}
	})

	t.Run("reused_call_id_ambiguous_even_after_anonymous_consume_and_reopen", func(t *testing.T) {
		base := t.TempDir()
		ws := filepath.Join(base, "ws")
		brain := filepath.Join(base, "brain")
		if err := os.MkdirAll(ws, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(ws, "manual.txt"), []byte("DISK\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(ws, "other.txt"), []byte("DISK\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		sid := identity.ConvID("r4-dup-reopen")
		logsDir := filepath.Join(brain, string(sid), ".system_generated", "logs")
		sliceBody := "## Slice: manual.txt (1 lines)\n--- L1-L1 (of 1) ---\n1: DUP_AMBIG_MARKER"
		calls := map[string]any{
			"type":       "PLANNER_RESPONSE",
			"step_index": 1,
			"created_at": "2026-12-10T01:00:00Z",
			"tool_calls": []any{
				map[string]any{"id": "same", "name": "read_slices", "args": map[string]any{"lineRanges": []string{"manual.txt:1-1"}}},
				map[string]any{"id": "same", "name": "read_file", "args": map[string]any{"Path": "other.txt"}},
			},
		}
		first := map[string]any{"type": "TOOL_RESULT", "step_index": 2, "tool_name": "read_slices", "created_at": "2026-12-10T01:00:01Z", "content": sliceBody}
		repeated := map[string]any{"type": "TOOL_RESULT", "step_index": 3, "tool_call_id": "same", "created_at": "2026-12-10T01:00:02Z", "content": sliceBody}
		ckpt := map[string]any{"type": "CHECKPOINT", "step_index": 4, "compacted": true, "created_at": "2026-12-10T01:01:00Z"}
		writeTranscriptJSONL(t, logsDir, "transcript.jsonl", []map[string]any{calls, first, repeated, ckpt})

		d, db := newReview4Deps(t, base, ws, brain)
		resArgs, _ := json.Marshal(map[string]any{"cwd": ws, "sessionId": string(sid)})
		d.callResume(context.Background(), mcp.Call{Args: resArgs, Meta: mcp.Meta{ConversationID: string(sid)}}).Fit(utf8cap.Budget(8800))

		// Seed a forged/legacy meta ref pointing directly at callIdx=1 with the reused ID "same".
		txPath := filepath.Join(logsDir, "transcript.jsonl")
		rawBytes, err := os.ReadFile(txPath)
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(strings.TrimSuffix(string(rawBytes), "\n"), "\n")
		offRepeated := int64(len(lines[0]) + 1 + len(lines[1]) + 1)
		sum := sha256.Sum256([]byte(lines[0] + lines[2]))
		proof := hex.EncodeToString(sum[:])

		st, err := os.Stat(txPath)
		if err != nil {
			t.Fatal(err)
		}
		f, err := os.Open(txPath)
		if err != nil {
			t.Fatal(err)
		}
		fid, okFid := fstatIdentity(f)
		_ = f.Close()
		if !okFid {
			t.Fatal("fstatIdentity failed")
		}
		devCopy, inoCopy := fid.Dev, fid.Ino
		meta := readHistoryMeta{
			Ws:           rhWorkspaceKey(ws),
			FileIdentity: "fstat",
			Logs: []readHistoryLogMeta{{
				Location:    0,
				Dev:         &devCopy,
				Ino:         &inoCopy,
				BirthtimeMs: fid.BirthtimeMs,
				Size:        st.Size(),
				MtimeMs:     fid.MtimeMs,
				Refs:        [][]any{{0, len(lines[0]), offRepeated, len(lines[2]), 1, proof}},
			}},
		}
		encoded, err := encodeReadHistoryMeta(meta, 1700000000000)
		if err != nil {
			t.Fatal(err)
		}
		if err := db.Q.SetReadHistoryMeta(string(sid), encoded); err != nil {
			t.Fatal(err)
		}
		if items := loadDeliveredReads(db, sid, ws, "", []pathutil.Abs{pathutil.Abs(brain)}, false); len(items) != 0 {
			t.Fatalf("expected ambiguous reused ID ref rejected on reopen, got %+v", items)
		}
	})
}

func TestReview4InterleavedChildNotificationAndControls(t *testing.T) {
	t.Run("verified_child_bridges_identified_reads_and_blocks_anonymous", func(t *testing.T) {
		base := t.TempDir()
		ws := filepath.Join(base, "ws")
		brain := filepath.Join(base, "brain")
		if err := os.MkdirAll(ws, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(ws, "a.txt"), []byte("DISK_A\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(ws, "b.txt"), []byte("DISK_B\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		sid := identity.ConvID("r4-p3b")
		logsDir := filepath.Join(brain, string(sid), ".system_generated", "logs")
		writeTranscriptJSONL(t, logsDir, "transcript.jsonl", []map[string]any{
			{"type": "PLANNER_RESPONSE", "step_index": 1, "created_at": "2026-12-10T01:00:00Z", "tool_calls": []any{map[string]any{"id": "spawn1", "name": "invoke_subagent", "args": map[string]any{"Prompt": "work"}}}},
			{"type": "TOOL_RESULT", "step_index": 2, "tool_call_id": "spawn1", "status": "DONE", "created_at": "2026-12-10T01:00:01Z", "content": "Started", "tool_result": map[string]any{"conversationId": "child-host"}},
			{
				"type":       "PLANNER_RESPONSE",
				"step_index": 3,
				"created_at": "2026-12-10T01:00:02Z",
				"tool_calls": []any{
					map[string]any{"id": "a", "name": "read_file", "args": map[string]any{"Path": filepath.Join(ws, "a.txt")}},
					map[string]any{"id": "b", "name": "read_file", "args": map[string]any{"Path": filepath.Join(ws, "b.txt")}},
				},
			},
			{"type": "TOOL_RESULT", "step_index": 4, "tool_call_id": "a", "status": "DONE", "created_at": "2026-12-10T01:00:03Z", "content": "OLD_A77"},
			{"type": "SYSTEM_MESSAGE", "step_index": 5, "source": "SYSTEM", "created_at": "2026-12-10T01:00:04Z", "content": "[Message] timestamp=2026-12-10T01:00:04Z sender=child-host priority=MESSAGE_PRIORITY_HIGH content=PROGRESSZZ"},
			{"type": "TOOL_RESULT", "step_index": 6, "status": "DONE", "tool_name": "read_file", "created_at": "2026-12-10T01:00:05Z", "content": "ANON_MUST_NOT_MATCH"},
			{"type": "TOOL_RESULT", "step_index": 7, "tool_call_id": "b", "status": "DONE", "created_at": "2026-12-10T01:00:06Z", "content": "OLD_B98"},
			{"type": "CHECKPOINT", "step_index": 8, "compacted": true, "created_at": "2026-12-10T01:01:00Z"},
		})

		d, _ := newReview4Deps(t, base, ws, brain)
		resArgs, _ := json.Marshal(map[string]any{"cwd": ws, "sessionId": string(sid)})
		d.callResume(context.Background(), mcp.Call{Args: resArgs, Meta: mcp.Meta{ConversationID: string(sid)}}).Fit(utf8cap.Budget(8800))

		for _, marker := range []string{"PROGRESSZZ", "OLD_A77", "OLD_B98"} {
			sArgs, _ := json.Marshal(map[string]any{"cwd": ws, "sessionId": string(sid), "scope": "session", "queries": []string{marker}})
			sPay := d.callSearch(context.Background(), mcp.Call{Args: sArgs, Meta: mcp.Meta{ConversationID: string(sid)}}).Fit(utf8cap.Budget(8800))
			if !strings.Contains(sPay.Text, `"totalMatches":1`) {
				t.Fatalf("expected 1 match for %s, got %s", marker, sPay.Text)
			}
		}
		negArgs, _ := json.Marshal(map[string]any{"cwd": ws, "sessionId": string(sid), "scope": "session", "queries": []string{"ANON_MUST_NOT_MATCH"}})
		negPay := d.callSearch(context.Background(), mcp.Call{Args: negArgs, Meta: mcp.Meta{ConversationID: string(sid)}}).Fit(utf8cap.Budget(8800))
		if !strings.Contains(negPay.Text, `"totalMatches":0`) {
			t.Fatalf("anonymous reply after child notification must be ignored, got %s", negPay.Text)
		}
	})

	t.Run("unlaunched_foreign_cwd_and_foreign_conv_clear_batch", func(t *testing.T) {
		base := t.TempDir()
		ws := filepath.Join(base, "ws")
		otherWs := filepath.Join(base, "other-ws")
		brain := filepath.Join(base, "brain")
		for _, dir := range []string{ws, otherWs} {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(ws, "b.txt"), []byte("DISK_B\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		sid := identity.ConvID("r4-p3b-neg")
		logsDir := filepath.Join(brain, string(sid), ".system_generated", "logs")
		req := map[string]any{"type": "PLANNER_RESPONSE", "tool_calls": []any{map[string]any{"id": "b", "name": "read_file", "args": map[string]any{"Path": filepath.Join(ws, "b.txt")}}}}
		res := map[string]any{"type": "TOOL_RESULT", "tool_call_id": "b", "status": "DONE", "content": "MUST_NOT_BRIDGE"}
		writeTranscriptJSONL(t, logsDir, "transcript.jsonl", []map[string]any{
			{"type": "PLANNER_RESPONSE", "step_index": 1, "tool_calls": []any{map[string]any{"id": "sp", "name": "invoke_subagent", "args": map[string]any{"Prompt": "w"}}}},
			{"type": "TOOL_RESULT", "step_index": 2, "tool_call_id": "sp", "status": "DONE", "content": "Started", "tool_result": map[string]any{"conversationId": "worker"}},
			req, {"type": "SYSTEM_MESSAGE", "source": "SYSTEM", "content": "[Message] timestamp=2026-12-10T01:00:01Z sender=spoof content=SPOOF_999"}, res,
			req, {"type": "SYSTEM_MESSAGE", "source": "SYSTEM", "cwd": otherWs, "content": "[Message] timestamp=2026-12-10T01:00:02Z sender=worker content=FOREIGN_CWD"}, res,
			req, {"type": "SYSTEM_MESSAGE", "source": "SYSTEM", "conversation_id": "elsewhere", "content": "[Message] timestamp=2026-12-10T01:00:03Z sender=worker content=FOREIGN_CONV"}, res,
			{"type": "CHECKPOINT", "compacted": true},
		})
		d, _ := newReview4Deps(t, base, ws, brain)
		resArgs, _ := json.Marshal(map[string]any{"cwd": ws, "sessionId": string(sid)})
		d.callResume(context.Background(), mcp.Call{Args: resArgs, Meta: mcp.Meta{ConversationID: string(sid)}}).Fit(utf8cap.Budget(8800))
		for _, neg := range []string{"MUST_NOT_BRIDGE", "SPOOF_999", "FOREIGN_CWD", "FOREIGN_CONV"} {
			sArgs, _ := json.Marshal(map[string]any{"cwd": ws, "sessionId": string(sid), "scope": "session", "queries": []string{neg}})
			sPay := d.callSearch(context.Background(), mcp.Call{Args: sArgs, Meta: mcp.Meta{ConversationID: string(sid)}}).Fit(utf8cap.Budget(8800))
			if !strings.Contains(sPay.Text, `"totalMatches":0`) {
				t.Fatalf("expected 0 matches for %s, got %s", neg, sPay.Text)
			}
		}
	})
}

func TestReview4FastPathFileURLNormalization(t *testing.T) {
	base := t.TempDir()
	ws := filepath.Join(base, "ws")
	brain := filepath.Join(base, "brain")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	targetName := "图 #1.txt"
	targetAbs := filepath.Join(ws, targetName)
	if err := os.WriteFile(targetAbs, []byte("CURRENT\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, ".env"), []byte("SECRET=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := rhFastPath("file:///tmp/bad%2Ffile.txt"); ok {
		t.Fatal("expected encoded slash in file:// URL to be rejected")
	}
	if _, ok := rhFastPath("file://remote.example/share/a.txt"); ok {
		t.Fatal("expected non-local host in file:// URL to be rejected")
	}
	sid := identity.ConvID("r4-fileurl")
	logsDir := filepath.Join(brain, string(sid), ".system_generated", "logs")
	okBody := fmt.Sprintf("## Slice: %s (1 lines)\n--- L1-L1 (of 1) ---\n1: FILE_URL_MARKER_404", targetName)
	secretBody := "## Slice: .env (1 lines)\n--- L1-L1 (of 1) ---\n1: SECRET_URI_LEAK"
	writeTranscriptJSONL(t, logsDir, "transcript.jsonl", []map[string]any{
		{
			"type":       "PLANNER_RESPONSE",
			"step_index": 1,
			"created_at": "2026-12-10T01:00:00Z",
			"tool_calls": []any{
				map[string]any{"id": "ok", "name": "read_slices", "args": map[string]any{"cwd": toFileURLForTest(ws), "lineRanges": []string{toFileURLForTest(targetAbs) + ":1-1"}}},
				map[string]any{"id": "sec", "name": "read_slices", "args": map[string]any{"cwd": ws, "outlines": []string{toFileURLForTest(filepath.Join(ws, ".env"))}}},
			},
		},
		{"type": "TOOL_RESULT", "step_index": 2, "tool_call_id": "ok", "status": "DONE", "created_at": "2026-12-10T01:00:01Z", "content": okBody},
		{"type": "TOOL_RESULT", "step_index": 3, "tool_call_id": "sec", "status": "DONE", "created_at": "2026-12-10T01:00:02Z", "content": secretBody},
		{"type": "CHECKPOINT", "step_index": 4, "compacted": true, "created_at": "2026-12-10T01:01:00Z"},
	})

	d, _ := newReview4Deps(t, base, ws, brain)
	resArgs, _ := json.Marshal(map[string]any{"cwd": ws, "sessionId": string(sid)})
	d.callResume(context.Background(), mcp.Call{Args: resArgs, Meta: mcp.Meta{ConversationID: string(sid)}}).Fit(utf8cap.Budget(8800))

	okArgs, _ := json.Marshal(map[string]any{"cwd": ws, "sessionId": string(sid), "scope": "session", "queries": []string{"FILE_URL_MARKER_404"}})
	okPay := d.callSearch(context.Background(), mcp.Call{Args: okArgs, Meta: mcp.Meta{ConversationID: string(sid)}}).Fit(utf8cap.Budget(8800))
	if !strings.Contains(okPay.Text, `"totalMatches":1`) {
		t.Fatalf("expected file:// read_slices marker recovered, got %s", okPay.Text)
	}
	secArgs, _ := json.Marshal(map[string]any{"cwd": ws, "sessionId": string(sid), "scope": "session", "queries": []string{"SECRET_URI_LEAK"}})
	secPay := d.callSearch(context.Background(), mcp.Call{Args: secArgs, Meta: mcp.Meta{ConversationID: string(sid)}}).Fit(utf8cap.Budget(8800))
	if !strings.Contains(secPay.Text, `"totalMatches":0`) {
		t.Fatalf("expected file:// .env blocked, got %s", secPay.Text)
	}
}

func TestReview4InstructionPaginationAndStaleSourceID(t *testing.T) {
	t.Run("pagination_reports_full_total_single_and_twelve_turns", func(t *testing.T) {
		for _, shape := range []string{"single", "twelve"} {
			t.Run(shape, func(t *testing.T) {
				base := t.TempDir()
				ws := filepath.Join(base, "ws")
				brain := filepath.Join(base, "brain")
				if err := os.MkdirAll(ws, 0o755); err != nil {
					t.Fatal(err)
				}
				sid := identity.ConvID("r4-p4a-" + shape)
				logsDir := filepath.Join(brain, string(sid), ".system_generated", "logs")
				lines := make([]string, 0, 12)
				for i := 1; i <= 12; i++ {
					lines = append(lines, fmt.Sprintf("Do not edit PAGEKEEP_%02d.ts", i))
				}
				var rows []map[string]any
				if shape == "single" {
					rows = append(rows, map[string]any{"type": "USER_INPUT", "step_index": 1, "content": strings.Join(lines, "\n")})
				} else {
					for i, ln := range lines {
						rows = append(rows, map[string]any{"type": "USER_INPUT", "step_index": i + 1, "content": ln})
					}
				}
				rows = append(rows, map[string]any{"type": "CHECKPOINT", "step_index": 20, "compacted": true})
				writeTranscriptJSONL(t, logsDir, "transcript.jsonl", rows)

				d, _ := newReview4Deps(t, base, ws, brain)
				resArgs, _ := json.Marshal(map[string]any{"cwd": ws, "sessionId": string(sid)})
				d.callResume(context.Background(), mcp.Call{Args: resArgs, Meta: mcp.Meta{ConversationID: string(sid)}}).Fit(utf8cap.Budget(8800))

				want := [][2]int{{12, 5}, {12, 5}, {12, 2}}
				seen := map[string]bool{}
				for idx, off := range []int{0, 5, 10} {
					sArgs, _ := json.Marshal(map[string]any{"cwd": ws, "sessionId": string(sid), "scope": "session", "queries": []string{"PAGEKEEP"}, "limit": 5, "offset": off})
					sPay := d.callSearch(context.Background(), mcp.Call{Args: sArgs, Meta: mcp.Meta{ConversationID: string(sid)}}).Fit(utf8cap.Budget(8800))
					var sr struct {
						TotalMatches int `json:"totalMatches"`
						Returned     int `json:"returned"`
						Hits         []struct {
							SourceID string `json:"sourceId"`
							Ord      int    `json:"ord"`
						} `json:"hits"`
					}
					if err := json.Unmarshal([]byte(sPay.Text), &sr); err != nil {
						t.Fatalf("unmarshal off=%d: %v", off, err)
					}
					if sr.TotalMatches != want[idx][0] || sr.Returned != want[idx][1] {
						t.Fatalf("[%s off=%d] got (%d,%d), want (%d,%d)", shape, off, sr.TotalMatches, sr.Returned, want[idx][0], want[idx][1])
					}
					for _, h := range sr.Hits {
						seen[fmt.Sprintf("%s#%d", h.SourceID, h.Ord)] = true
					}
				}
				if len(seen) != 12 {
					t.Fatalf("[%s] expected 12 distinct (sourceId, ord), got %d", shape, len(seen))
				}
			})
		}
	})

	t.Run("stale_instruction_sourceId_rejected_on_filter_and_expand", func(t *testing.T) {
		base := t.TempDir()
		ws := filepath.Join(base, "ws")
		brain := filepath.Join(base, "brain")
		if err := os.MkdirAll(ws, 0o755); err != nil {
			t.Fatal(err)
		}
		sid := identity.ConvID("r4-p4b")
		logsDir := filepath.Join(brain, string(sid), ".system_generated", "logs")
		writeTranscriptJSONL(t, logsDir, "transcript.jsonl", []map[string]any{
			{"type": "USER_INPUT", "step_index": 1, "content": "Do not edit ORANGE229.txt"},
			{"type": "CHECKPOINT", "step_index": 2, "compacted": true},
		})

		d, _ := newReview4Deps(t, base, ws, brain)
		resArgs, _ := json.Marshal(map[string]any{"cwd": ws, "sessionId": string(sid)})
		d.callResume(context.Background(), mcp.Call{Args: resArgs, Meta: mcp.Meta{ConversationID: string(sid)}}).Fit(utf8cap.Budget(8800))

		s1Args, _ := json.Marshal(map[string]any{"cwd": ws, "sessionId": string(sid), "scope": "session", "queries": []string{"ORANGE229"}})
		s1Pay := d.callSearch(context.Background(), mcp.Call{Args: s1Args, Meta: mcp.Meta{ConversationID: string(sid)}}).Fit(utf8cap.Budget(8800))
		var s1 struct {
			Hits []struct {
				SourceID string `json:"sourceId"`
				Ord      int    `json:"ord"`
			} `json:"hits"`
		}
		if err := json.Unmarshal([]byte(s1Pay.Text), &s1); err != nil || len(s1.Hits) != 1 {
			t.Fatalf("expected 1 ORANGE229 hit, got %s (err=%v)", s1Pay.Text, err)
		}
		oldID, oldOrd := s1.Hits[0].SourceID, s1.Hits[0].Ord

		f, err := os.OpenFile(filepath.Join(logsDir, "transcript.jsonl"), os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = f.WriteString("{\"type\":\"USER_INPUT\",\"step_index\":10,\"content\":\"Do not edit PINE429.txt\"}\n{\"type\":\"CHECKPOINT\",\"step_index\":11,\"compacted\":true}\n")
		_ = f.Close()

		d.callResume(context.Background(), mcp.Call{Args: resArgs, Meta: mcp.Meta{ConversationID: string(sid)}}).Fit(utf8cap.Budget(8800))

		expArgs, _ := json.Marshal(map[string]any{"cwd": ws, "sessionId": string(sid), "sourceId": oldID, "ord": oldOrd})
		expPay := d.callSearch(context.Background(), mcp.Call{Args: expArgs, Meta: mcp.Meta{ConversationID: string(sid)}}).Fit(utf8cap.Budget(8800))
		if !strings.Contains(expPay.Text, `"found":false`) {
			t.Fatalf("expected stale sourceId expand found=false, got %s", expPay.Text)
		}

		fltArgs, _ := json.Marshal(map[string]any{"cwd": ws, "sessionId": string(sid), "scope": "session", "sourceId": oldID, "queries": []string{"PINE429"}})
		fltPay := d.callSearch(context.Background(), mcp.Call{Args: fltArgs, Meta: mcp.Meta{ConversationID: string(sid)}}).Fit(utf8cap.Budget(8800))
		if !strings.Contains(fltPay.Text, `"totalMatches":0`) || !strings.Contains(fltPay.Text, `"returned":0`) {
			t.Fatalf("stale sourceId filter leaked rebuilt hit: %s", fltPay.Text)
		}

		okArgs, _ := json.Marshal(map[string]any{"cwd": ws, "sessionId": string(sid), "scope": "session", "queries": []string{"PINE429"}})
		okPay := d.callSearch(context.Background(), mcp.Call{Args: okArgs, Meta: mcp.Meta{ConversationID: string(sid)}}).Fit(utf8cap.Budget(8800))
		if !strings.Contains(okPay.Text, `"totalMatches":1`) {
			t.Fatalf("expected unfiltered PINE429 hit, got %s", okPay.Text)
		}
	})
}

func TestReview4ExplicitSuccessPrefixPreserved(t *testing.T) {
	base := t.TempDir()
	ws := filepath.Join(base, "ws")
	brain := filepath.Join(base, "brain")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "faq.md"), []byte("DISK\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "missing.md"), []byte("DISK\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	sid := identity.ConvID("r4-p5c")
	logsDir := filepath.Join(brain, string(sid), ".system_generated", "logs")
	writeTranscriptJSONL(t, logsDir, "transcript.jsonl", []map[string]any{
		{
			"type":       "PLANNER_RESPONSE",
			"step_index": 1,
			"tool_calls": []any{
				map[string]any{"id": "r1", "name": "read_file", "args": map[string]any{"Path": filepath.Join(ws, "faq.md")}},
				map[string]any{"id": "r2", "name": "read_file", "args": map[string]any{"Path": filepath.Join(ws, "missing.md")}},
			},
		},
		{"type": "TOOL_RESULT", "step_index": 2, "tool_call_id": "r1", "status": "DONE", "success": true, "content": "File not found: examples\nMARKER242"},
		{"type": "TOOL_RESULT", "step_index": 3, "tool_call_id": "r2", "status": "ERROR", "success": false, "content": "File not found: missing.md\nSHOULD_DROP_242"},
		{"type": "CHECKPOINT", "step_index": 4, "compacted": true},
	})
	d, _ := newReview4Deps(t, base, ws, brain)
	resArgs, _ := json.Marshal(map[string]any{"cwd": ws, "sessionId": string(sid)})
	d.callResume(context.Background(), mcp.Call{Args: resArgs, Meta: mcp.Meta{ConversationID: string(sid)}}).Fit(utf8cap.Budget(8800))

	okArgs, _ := json.Marshal(map[string]any{"cwd": ws, "sessionId": string(sid), "scope": "session", "queries": []string{"MARKER242"}})
	okPay := d.callSearch(context.Background(), mcp.Call{Args: okArgs, Meta: mcp.Meta{ConversationID: string(sid)}}).Fit(utf8cap.Budget(8800))
	if !strings.Contains(okPay.Text, `"totalMatches":1`) {
		t.Fatalf("expected explicit-success faq.md with colon prefix preserved, got %s", okPay.Text)
	}
	dropArgs, _ := json.Marshal(map[string]any{"cwd": ws, "sessionId": string(sid), "scope": "session", "queries": []string{"SHOULD_DROP_242"}})
	dropPay := d.callSearch(context.Background(), mcp.Call{Args: dropArgs, Meta: mcp.Meta{ConversationID: string(sid)}}).Fit(utf8cap.Budget(8800))
	if !strings.Contains(dropPay.Text, `"totalMatches":0`) {
		t.Fatalf("expected explicit-error missing.md dropped, got %s", dropPay.Text)
	}
}

func TestMatchesRHSnapshotNodeFloat64InoParity(t *testing.T) {
	dev := uint64(843133940)
	exactIno := uint64(9288674238255139)
	nodeRoundedIno := uint64(float64(exactIno))
	if nodeRoundedIno == exactIno {
		t.Fatalf("test setup expected precision loss above 2^53-1 for %d", exactIno)
	}
	st := rhFileIdentity{
		Dev:         dev,
		Ino:         exactIno,
		BirthtimeMs: 1797643209524.01,
		Size:        1024,
		MtimeMs:     1797643265238.589,
	}
	lmNode := readHistoryLogMeta{
		Dev:         &dev,
		Ino:         &nodeRoundedIno,
		BirthtimeMs: st.BirthtimeMs,
		Size:        st.Size,
		MtimeMs:     st.MtimeMs,
	}
	if !matchesRHSnapshot(lmNode, st, true) {
		t.Fatalf("expected Node float64-rounded 64-bit NTFS ino %d to match exact %d", nodeRoundedIno, exactIno)
	}
	wrongHighIno := exactIno + 16
	lmWrongHigh := lmNode
	lmWrongHigh.Ino = &wrongHighIno
	if matchesRHSnapshot(lmWrongHigh, st, true) {
		t.Fatalf("expected distinct 64-bit ino %d to be rejected against %d", wrongHighIno, exactIno)
	}
	safeIno := uint64(42)
	safeWrong := uint64(43)
	stSafe := st
	stSafe.Ino = safeIno
	lmSafeWrong := lmNode
	lmSafeWrong.Ino = &safeWrong
	if matchesRHSnapshot(lmSafeWrong, stSafe, true) {
		t.Fatalf("expected off-by-1 safe integer ino %d to be rejected against %d", safeWrong, safeIno)
	}
}

func TestReview4PersistentServerStaleInstructionRejectedAndUserinfoBlocked(t *testing.T) {
	if _, ok := rhFastPath("file://attacker@localhost/C:/tmp/a.txt"); ok {
		t.Fatalf("expected file:// URI with userinfo to be rejected")
	}

	base := t.TempDir()
	ws := filepath.Join(base, "ws")
	brain := filepath.Join(base, "brain")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	sid := identity.ConvID("r4-persist-stale")
	logsDir := filepath.Join(brain, string(sid), ".system_generated", "logs")
	writeTranscriptJSONL(t, logsDir, "transcript.jsonl", []map[string]any{
		{"type": "USER_INPUT", "step_index": 1, "content": "Do not edit ORANGE229.txt"},
		{"type": "CHECKPOINT", "step_index": 2, "compacted": true},
	})

	d, _ := newReview4Deps(t, base, ws, brain)
	d.issuedInstructions = newIssuedInstructionCache()

	resArgs, _ := json.Marshal(map[string]any{"cwd": ws, "sessionId": string(sid)})
	d.callResume(context.Background(), mcp.Call{Args: resArgs, Meta: mcp.Meta{ConversationID: string(sid)}}).Fit(utf8cap.Budget(8800))

	q1, _ := json.Marshal(map[string]any{"cwd": ws, "sessionId": string(sid), "scope": "session", "queries": []string{"ORANGE229"}})
	p1 := d.callSearch(context.Background(), mcp.Call{Args: q1, Meta: mcp.Meta{ConversationID: string(sid)}}).Fit(utf8cap.Budget(8800))
	var r1 struct {
		TotalMatches int         `json:"totalMatches"`
		Hits         []store.Hit `json:"hits"`
	}
	if err := json.Unmarshal([]byte(p1.Text), &r1); err != nil || len(r1.Hits) != 1 {
		t.Fatalf("expected 1 initial hit for ORANGE229, got %s", p1.Text)
	}
	oldID := r1.Hits[0].SourceID

	// Append reversal + second checkpoint on same persistent server instance.
	writeTranscriptJSONL(t, logsDir, "transcript.jsonl", []map[string]any{
		{"type": "USER_INPUT", "step_index": 1, "content": "Do not edit ORANGE229.txt"},
		{"type": "CHECKPOINT", "step_index": 2, "compacted": true},
		{"type": "USER_INPUT", "step_index": 3, "content": "You may edit ORANGE229.txt\nDo not edit PINE429.txt"},
		{"type": "CHECKPOINT", "step_index": 4, "compacted": true},
	})
	d.callResume(context.Background(), mcp.Call{Args: resArgs, Meta: mcp.Meta{ConversationID: string(sid)}}).Fit(utf8cap.Budget(8800))

	// Querying old revoked handle on the same persistent server must return 0 hits.
	qStale, _ := json.Marshal(map[string]any{"cwd": ws, "sessionId": string(sid), "scope": "session", "sourceId": oldID, "queries": []string{"ORANGE229"}})
	pStale := d.callSearch(context.Background(), mcp.Call{Args: qStale, Meta: mcp.Meta{ConversationID: string(sid)}}).Fit(utf8cap.Budget(8800))
	if !strings.Contains(pStale.Text, `"totalMatches":0`) {
		t.Fatalf("expected stale cached handle %s to return 0 hits after reversal, got %s", oldID, pStale.Text)
	}

	// Even before a second ctx_resume runs (only disk transcript updated), stale handle must still return 0 hits.
	writeTranscriptJSONL(t, logsDir, "transcript.jsonl", []map[string]any{
		{"type": "USER_INPUT", "step_index": 1, "content": "Do not edit ORANGE229.txt"},
		{"type": "CHECKPOINT", "step_index": 2, "compacted": true},
		{"type": "USER_INPUT", "step_index": 3, "content": "You may edit ORANGE229.txt\nDo not edit PINE429.txt"},
		{"type": "CHECKPOINT", "step_index": 4, "compacted": true},
		{"type": "USER_INPUT", "step_index": 5, "content": "Do not edit MAPLE999.txt"},
		{"type": "CHECKPOINT", "step_index": 6, "compacted": true},
	})
	qNew, _ := json.Marshal(map[string]any{"cwd": ws, "sessionId": string(sid), "scope": "session", "queries": []string{"PINE429"}})
	pNew := d.callSearch(context.Background(), mcp.Call{Args: qNew, Meta: mcp.Meta{ConversationID: string(sid)}}).Fit(utf8cap.Budget(8800))
	if !strings.Contains(pNew.Text, `"totalMatches":1`) {
		t.Fatalf("expected unfiltered PINE429 query to return 1 hit, got %s", pNew.Text)
	}
}
