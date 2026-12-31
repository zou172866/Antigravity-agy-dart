package handoff

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agy-dart/internal/pathutil"
	"agy-dart/internal/store"
)

func TestPlanReceiptsAtCompaction(t *testing.T) {
	const first = `{"type":"PLANNER_RESPONSE","status":"DONE","tool_calls":[{"id":"p1","name":"update_steps","args":{"steps":[{"title":"KEEP","status":"pending"}]}}]}
{"type":"TOOL_RESULT","tool_call_id":"p1","status":"DONE"}
`
	for _, tc := range []struct{ name, state, receipt, want string }{
		{"update rejected", "pending", `{"type":"TOOL_RESULT","tool_call_id":"p2","status":"ERROR","isError":true}`, "KEEP"},
		{"completion rejected", "completed", `{"type":"TOOL_RESULT","tool_call_id":"p2","isError":true}`, "KEEP"},
		{"update accepted", "pending", `{"type":"TOOL_RESULT","tool_call_id":"p2","status":"DONE"}`, "NEW"},
		{"completion accepted", "done", `{"type":"TOOL_RESULT","tool_call_id":"p2","status":"DONE"}`, ""},
		{"unrelated failure", "pending", `{"type":"TOOL_RESULT","tool_call_id":"other","status":"ERROR"}`, "NEW"},
		{"legacy without receipt", "pending", "", "NEW"},
		{"different episode", "pending", `{"type":"CHECKPOINT","compacted":true}
{"type":"TOOL_RESULT","tool_call_id":"p2","status":"ERROR"}`, "NEW"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			log := first + fmt.Sprintf(`{"type":"PLANNER_RESPONSE","status":"DONE","tool_calls":[{"id":"p2","name":"update_steps","args":{"steps":[{"title":"NEW","status":%q}]}}]}
%s
{"type":"CHECKPOINT","compacted":true}
`, tc.state, tc.receipt)
			p := filepath.Join(t.TempDir(), "transcript.jsonl")
			if err := os.WriteFile(p, []byte(log), 0600); err != nil {
				t.Fatal(err)
			}
			b := BuildBrief(context.Background(), store.Q{}, BriefOptions{SessionID: "plan-receipts", TranscriptPath: pathutil.Abs(p)})
			if tc.want == "" && len(b.OpenTasks) > 0 || tc.want != "" && (len(b.OpenTasks) != 1 || !strings.Contains(b.OpenTasks[0], tc.want)) {
				t.Fatalf("got %v, want %q", b.OpenTasks, tc.want)
			}
		})
	}
}

func TestPlanReceiptInOneMirror(t *testing.T) {
	dir := t.TempDir()
	primary, full := filepath.Join(dir, "transcript.jsonl"), filepath.Join(dir, "transcript_full.jsonl")
	live := `{"type":"PLANNER_RESPONSE","step_index":1,"tool_calls":[{"name":"update_steps","args":{"steps":[{"title":"KEEP","status":"pending"}]}}]}
{"type":"TOOL_RESULT","step_index":2,"status":"DONE"}
{"type":"PLANNER_RESPONSE","step_index":3,"tool_calls":[{"name":"read_file"},{"name":"update_steps","args":{"steps":[{"title":"NEW","status":"pending"}]}}]}
{"type":"TOOL_RESULT","step_index":4,"status":"DONE"}
`
	for path, body := range map[string]string{primary: live + `{"type":"TOOL_RESULT","step_index":5,"status":"ERROR"}`, full: live} {
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	data := reconcileMirroredTranscripts(pathutil.Abs(primary), pathutil.Abs(full), "plan-receipts")
	if len(data.plan.tasks) != 1 || !strings.Contains(data.plan.tasks[0], "KEEP") {
		t.Errorf("delayed mirror reintroduced rejected plan: %+v", data.plan)
	}
}

func TestPlanSnapshotsWithDifferentOpenCounts(t *testing.T) {
	// The first five open tasks are only a preview of each plan.
	a := nativePlanSnapshot{tasks: []string{"a", "b", "c", "d", "e"}, total: 6, partial: true, found: true}
	b := a
	b.total = 7
	if planSnapshotsEqual(&recoveryStep{plan: &a}, &recoveryStep{plan: &b}) {
		t.Fatal("equal previews with different totals cannot establish a shared plan")
	}
}

func TestHandoffPreviewOmissions(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "conv-preview")
	logs := filepath.Join(dir, ".system_generated", "logs")
	if err := os.MkdirAll(logs, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(logs, "transcript.jsonl")
	var log strings.Builder
	for i := 1; i <= 4; i++ {
		fmt.Fprintf(&log, "{\"type\":\"USER_INPUT\",\"content\":\"禁止修改 guard%d.ts。\"}\n", i)
	}
	if err := os.WriteFile(path, []byte(log.String()), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "task.md"), []byte("- [ ] one\n- [ ] two\n- [ ] three\n- [ ] four\n- [ ] five\n- [ ] six\n"), 0600); err != nil {
		t.Fatal(err)
	}
	b := BuildBrief(context.Background(), store.Q{}, BriefOptions{SessionID: "conv-preview", TranscriptPath: pathutil.Abs(path)})
	for _, s := range []string{"3 of 4", "ctx_resume", "task.md", "ctx_search"} {
		if !strings.Contains(b.Markdown, s) {
			t.Errorf("missing %s in brief", s)
		}
	}
	if strings.Contains(b.Markdown, "ctx_chunk_window") {
		t.Error("suggested nonexistent tool")
	}
}
