package transcript

import (
	"fmt"
	"testing"
)

func TestUnifiedMCPPrefixNormalization(t *testing.T) {
	checkCases := []struct {
		in   string
		want string
	}{
		{"mcp_agy-dart_fast_run_checks", "run_checks"},
		{"mcp_agy-dart_unified_run_checks", "run_checks"},
		{"mcp_agy-dart_agy-dart_run_checks", "run_checks"},
		{"mcp_agy-dart_run_checks", "run_checks"},
		{"mcp__agy-dart__apply_edits", "apply_edits"},
		{"mcp_agy-dart_agy-dart_apply_edits", "apply_edits"},
	}
	for _, tc := range checkCases {
		if got := unprefixFastCheckTool(tc.in); got != tc.want {
			t.Fatalf("unprefixFastCheckTool(%q) = %q, want %q", tc.in, got, tc.want)
		}
		if got := stripTXHostNamespace(tc.in); got != tc.want {
			t.Fatalf("stripTXHostNamespace(%q) = %q, want %q", tc.in, got, tc.want)
		}
		if got := normalizeToolName(tc.in); got != tc.want {
			t.Fatalf("normalizeToolName(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	if got := stripTXHostNamespace("mcp_agy-dart_agy-dart_ctx_execute"); got != "ctx_execute" {
		t.Fatalf("stripTXHostNamespace unified ctx_execute = %q", got)
	}

	ws := t.TempDir()
	for _, srv := range []string{"agy-dart_fast", "agy-dart", "agy-dart_unified", "agy-dart_agy-dart"} {
		tx := writeTempTranscript(t, []string{
			fmt.Sprintf(`{"type":"PLANNER_RESPONSE","step_index":0,"tool_calls":[{"id":"c1","name":"call_mcp_tool","arguments":{"ServerName":%q,"ToolName":"read_slices","Arguments":{"outlines":["foo.go"]}}}]}`, srv),
			`{"type":"TOOL_RESULT","step_index":1,"tool_call_id":"c1","content":"ok"}`,
			`{"type":"CHECKPOINT","step_index":2,"created_at":"2026-01-01T00:05:00Z","content":"# Resuming from a compaction"}`,
		})
		rep, err := ScanActiveSegment(tx, SegmentScanOptions{WorkspaceRoot: ws, Cwd: ws})
		if err != nil {
			t.Fatalf("ScanActiveSegment for ServerName=%q failed: %v", srv, err)
		}
		if len(rep.HotFiles) != 1 || rep.HotFiles[0].Path != "foo.go" {
			t.Fatalf("ScanActiveSegment for ServerName=%q got %+v, want [foo.go]", srv, rep.HotFiles)
		}
	}
}
