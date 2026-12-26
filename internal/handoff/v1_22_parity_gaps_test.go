package handoff

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agy-dart/internal/checkid"
	"agy-dart/internal/identity"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/store"
	"agy-dart/internal/utf8cap"
)

func TestLegacyCheckEvidenceExitCodeParity(t *testing.T) {
	writeLegacyTranscript := func(t *testing.T, exitLabel string) (identity.ConvID, string, string, string, checkid.Identity, string) {
		t.Helper()
		convID := identity.ConvID("11111111-2222-3333-4444-555555555555")
		ws := t.TempDir()
		brainRoot := t.TempDir()
		convDir := filepath.Join(brainRoot, string(convID), ".system_generated", "logs")
		if err := os.MkdirAll(convDir, 0o755); err != nil {
			t.Fatal(err)
		}
		longCmd := "go test ./internal/" + strings.Repeat("parity_segment/", 35) + "target_test.go -run TestParityTarget"
		if len(longCmd) < 520 {
			t.Fatalf("expected long command >= 520 bytes, got %d", len(longCmd))
		}
		cwdKey := checkid.CheckDirectoryKey(ws, ws)
		legacyID := checkid.ExtractCheckIdentityWithOptions("test", "parity-check", longCmd, checkid.ExtractOptions{
			CwdKey:          cwdKey,
			LegacySelection: true,
			LegacyScope:     true,
		})
		preview := utf8cap.Truncate(longCmd, 512)
		startAt := time.Date(2026, 12, 17, 1, 0, 0, 0, time.UTC)
		resultAt := startAt.Add(2 * time.Second)
		header := "Checks: 0/1 passed, 1 failed\n"
		block := "## [FAIL" + exitLabel + "] parity-check\n$ " + longCmd + "\nBOOM: parity assertion failed\n"
		lines := []map[string]any{
			{
				"type":      "CORTEX_STEP_TYPE_PLANNER_RESPONSE",
				"createdAt": startAt.Format(time.RFC3339Nano),
				"tool_calls": []map[string]any{
					{
						"id":   "call-1",
						"name": "run_checks",
						"arguments": map[string]any{
							"cwd": ws,
							"commands": []map[string]any{
								{"name": "parity-check", "command": longCmd},
							},
						},
					},
				},
			},
			{
				"type":      "CORTEX_STEP_TYPE_TOOL_RESULT",
				"call_id":   "call-1",
				"content":   header + block,
				"createdAt": resultAt.Format(time.RFC3339Nano),
			},
		}
		var b strings.Builder
		for _, ln := range lines {
			raw, err := json.Marshal(ln)
			if err != nil {
				t.Fatal(err)
			}
			b.Write(raw)
			b.WriteByte('\n')
		}
		trPath := filepath.Join(convDir, "transcript.jsonl")
		if err := os.WriteFile(trPath, []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
		return convID, ws, brainRoot, trPath, legacyID, preview
	}

	t.Run("rejects_non_nil_item_exit_code_when_receipt_exit_code_is_nil", func(t *testing.T) {
		convID, ws, brainRoot, trPath, legacyID, preview := writeLegacyTranscript(t, "")
		exitTwo := 2
		cp := store.SessionCheckpoint{
			Worktree: ws,
			LastTest: &store.VerificationSlot{
				UnresolvedFailures: []store.UnresolvedFailure{
					{
						Kind:           "test",
						Name:           "parity-check",
						Command:        preview,
						CheckKey:       legacyID.CheckKey,
						ExitCode:       &exitTwo,
						FailureExcerpt: "BOOM: parity assertion failed",
						At:             "2026-12-17T01:00:01Z",
					},
				},
			},
		}
		restore := LegacyCheckEvidence(convID, cp, LegacyCheckEvidenceOptions{
			BrainRoots:          []pathutil.Abs{pathutil.Abs(brainRoot)},
			IncludeDefaultRoots: false,
			TranscriptPath:      pathutil.Abs(trPath),
		})
		if restore == nil {
			t.Fatalf("expected non-nil restore function")
		}
		got, _ := restore(cp.LastTest.UnresolvedFailures[0])
		if got.CheckKey != legacyID.CheckKey || got.Command != preview {
			t.Fatalf("expected non-nil item.ExitCode with nil receipt exitCode to be rejected, got checkKey=%q cmdLen=%d", got.CheckKey, len(got.Command))
		}
	})

	t.Run("rejects_mismatched_exit_codes", func(t *testing.T) {
		convID, ws, brainRoot, trPath, legacyID, preview := writeLegacyTranscript(t, " exit 1")
		exitTwo := 2
		item := store.UnresolvedFailure{
			Kind:           "test",
			Name:           "parity-check",
			Command:        preview,
			CheckKey:       legacyID.CheckKey,
			ExitCode:       &exitTwo,
			FailureExcerpt: "BOOM: parity assertion failed",
			At:             "2026-12-17T01:00:01Z",
		}
		cp := store.SessionCheckpoint{
			Worktree: ws,
			LastTest: &store.VerificationSlot{UnresolvedFailures: []store.UnresolvedFailure{item}},
		}
		restore := LegacyCheckEvidence(convID, cp, LegacyCheckEvidenceOptions{
			BrainRoots:          []pathutil.Abs{pathutil.Abs(brainRoot)},
			IncludeDefaultRoots: false,
			TranscriptPath:      pathutil.Abs(trPath),
		})
		if restore == nil {
			t.Fatalf("expected non-nil restore function")
		}
		got, _ := restore(item)
		if got.CheckKey != legacyID.CheckKey || got.Command != preview {
			t.Fatalf("expected mismatched exit code to be rejected, got checkKey=%q", got.CheckKey)
		}
	})

	t.Run("accepts_nil_item_exit_code_with_non_nil_receipt_exit_code", func(t *testing.T) {
		convID, ws, brainRoot, trPath, legacyID, preview := writeLegacyTranscript(t, " exit 1")
		item := store.UnresolvedFailure{
			Kind:           "test",
			Name:           "parity-check",
			Command:        preview,
			CheckKey:       legacyID.CheckKey,
			ExitCode:       nil,
			FailureExcerpt: "BOOM: parity assertion failed",
			At:             "2026-12-17T01:00:01Z",
		}
		cp := store.SessionCheckpoint{
			Worktree: ws,
			LastTest: &store.VerificationSlot{UnresolvedFailures: []store.UnresolvedFailure{item}},
		}
		restore := LegacyCheckEvidence(convID, cp, LegacyCheckEvidenceOptions{
			BrainRoots:          []pathutil.Abs{pathutil.Abs(brainRoot)},
			IncludeDefaultRoots: false,
			TranscriptPath:      pathutil.Abs(trPath),
		})
		if restore == nil {
			t.Fatalf("expected non-nil restore function")
		}
		got, _ := restore(item)
		if got.CheckKey == legacyID.CheckKey {
			t.Fatalf("expected nil item.ExitCode with matching transcript to be accepted and restored, still got legacy checkKey=%q", got.CheckKey)
		}
	})

	t.Run("accepts_matching_exit_codes", func(t *testing.T) {
		convID, ws, brainRoot, trPath, legacyID, preview := writeLegacyTranscript(t, " exit 1")
		exitOne := 1
		item := store.UnresolvedFailure{
			Kind:           "test",
			Name:           "parity-check",
			Command:        preview,
			CheckKey:       legacyID.CheckKey,
			ExitCode:       &exitOne,
			FailureExcerpt: "BOOM: parity assertion failed",
			At:             "2026-12-17T01:00:01Z",
		}
		cp := store.SessionCheckpoint{
			Worktree: ws,
			LastTest: &store.VerificationSlot{UnresolvedFailures: []store.UnresolvedFailure{item}},
		}
		restore := LegacyCheckEvidence(convID, cp, LegacyCheckEvidenceOptions{
			BrainRoots:          []pathutil.Abs{pathutil.Abs(brainRoot)},
			IncludeDefaultRoots: false,
			TranscriptPath:      pathutil.Abs(trPath),
		})
		if restore == nil {
			t.Fatalf("expected non-nil restore function")
		}
		got, _ := restore(item)
		if got.CheckKey == legacyID.CheckKey {
			t.Fatalf("expected matching exit code to be accepted and restored, still got legacy checkKey=%q", got.CheckKey)
		}
	})
}
