package contexttools

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	"agy-dart/internal/stablejson"
	"agy-dart/internal/store"
	"agy-dart/internal/utf8cap"
)

func TestV1226CompactSlotCommandPreviewDistinguishable(t *testing.T) {
	prefix := "go test ./internal/" + strings.Repeat("alpha/", 6)
	suffix := "/pkg_test.go -count=1 -race -v"
	cmdA := prefix + "segment_one_unique_target" + suffix
	cmdB := prefix + "segment_two_other_target!" + suffix

	exitCode := 1
	slotA := &store.VerificationSlot{
		Command:  cmdA,
		CheckKey: "check:alpha",
		OK:       false,
		Outcome:  "failed",
		ExitCode: &exitCode,
		Summary:  "failed in segment one",
		At:       "2026-12-17T00:00:00Z",
	}
	slotB := &store.VerificationSlot{
		Command:  cmdB,
		CheckKey: "check:beta",
		OK:       false,
		Outcome:  "failed",
		ExitCode: &exitCode,
		Summary:  "failed in segment two",
		At:       "2026-12-17T00:00:00Z",
	}

	gotA := compactSlot(slotA, true)
	gotB := compactSlot(slotB, true)
	if gotA.Command == gotB.Command {
		t.Fatalf("expected distinct previews for differing middle commands, both got %q", gotA.Command)
	}
	for name, cmd := range map[string]string{"A": gotA.Command, "B": gotB.Command} {
		if len(cmd) > 64 {
			t.Fatalf("slot %s command exceeds 64 bytes: %d (%q)", name, len(cmd), cmd)
		}
		if !utf8.ValidString(cmd) {
			t.Fatalf("slot %s command is invalid UTF-8: %q", name, cmd)
		}
		if !strings.Contains(cmd, "…") {
			t.Fatalf("slot %s command should include hash discriminator ellipsis, got %q", name, cmd)
		}
		if !strings.HasPrefix(cmd, "go test ") || !strings.HasSuffix(cmd, "-v") {
			t.Fatalf("slot %s command should preserve head and tail, got %q", name, cmd)
		}
	}

	// Same long command text with different CheckKeys must also stay distinguishable.
	slotSameCmdB := *slotA
	slotSameCmdB.CheckKey = "check:gamma"
	gotSameCmdB := compactSlot(&slotSameCmdB, true)
	if gotA.Command == gotSameCmdB.Command {
		t.Fatalf("expected CheckKey to distinguish previews, both got %q", gotA.Command)
	}

	// Short command stays untouched.
	shortSlot := &store.VerificationSlot{Command: "go test ./...", CheckKey: "short"}
	if got := compactSlot(shortSlot, true).Command; got != "go test ./..." {
		t.Fatalf("expected short command unchanged, got %q", got)
	}

	// Multibyte UTF-8 long command remains valid UTF-8 and <= 64 bytes.
	utf8Slot := &store.VerificationSlot{
		Command:  "pytest 中文测试目录/" + strings.Repeat("模块", 25) + "/test_runner.py",
		CheckKey: "utf8:check",
	}
	gotUTF8 := compactSlot(utf8Slot, true)
	if len(gotUTF8.Command) > 64 || !utf8.ValidString(gotUTF8.Command) {
		t.Fatalf("invalid UTF-8 preview: len=%d valid=%v cmd=%q", len(gotUTF8.Command), utf8.ValidString(gotUTF8.Command), gotUTF8.Command)
	}
}

func TestV1226CompactCheckpointForBudgetCommandPreviewAndWireCap(t *testing.T) {
	prefix := "node --test tests/" + strings.Repeat("nested/", 10)
	suffix := "/suite.test.mjs --test-concurrency=1"
	cmdA := prefix + "case_one_only" + suffix
	cmdB := prefix + "case_two_only" + suffix
	slotCmdA := "go test ./internal/" + strings.Repeat("very_long_pkg/", 8) + "target_a_test.go"
	slotCmdB := "go test ./internal/" + strings.Repeat("very_long_pkg/", 8) + "target_b_test.go"

	exitCode := 1
	buildCP := func(slotCmd, slotKey string) *store.SessionCheckpoint {
		return &store.SessionCheckpoint{
			ModifiedFiles: []string{"a.go", "b.go"},
			LastTest: &store.VerificationSlot{
				Command:         slotCmd,
				CheckKey:        slotKey,
				OK:              false,
				Outcome:         "failed",
				ExitCode:        &exitCode,
				Summary:         strings.Repeat("S", 200),
				FailureExcerpt:  strings.Repeat("E", 300),
				UnresolvedCount: 2,
				UnresolvedFailures: []store.UnresolvedFailure{
					{
						Name:           "case-one",
						Command:        cmdA,
						CheckKey:       "uf:one",
						Summary:        strings.Repeat("A", 180),
						FailureExcerpt: strings.Repeat("X", 260),
					},
					{
						Name:           "case-two",
						Command:        cmdB,
						CheckKey:       "uf:two",
						Summary:        strings.Repeat("B", 180),
						FailureExcerpt: strings.Repeat("Y", 260),
					},
				},
			},
		}
	}

	cpA := buildCP(slotCmdA, "slot:a")
	cpB := buildCP(slotCmdB, "slot:b")

	// Stop right after item commands shrink to 96 bytes (before they get cleared to "").
	compactCheckpointForBudget(cpA, func() bool {
		return len(cpA.LastTest.UnresolvedFailures[0].Command) > 96
	})
	compactCheckpointForBudget(cpB, func() bool {
		return len(cpB.LastTest.UnresolvedFailures[0].Command) > 96
	})
	if got0, got1 := cpA.LastTest.UnresolvedFailures[0].Command, cpA.LastTest.UnresolvedFailures[1].Command; got0 == got1 || len(got0) > 96 || len(got1) > 96 {
		t.Fatalf("expected distinct <=96B unresolved failure previews, got %q and %q", got0, got1)
	}
	if !strings.Contains(cpA.LastTest.UnresolvedFailures[0].Command, "…") || !strings.Contains(cpA.LastTest.UnresolvedFailures[1].Command, "…") {
		t.Fatalf("expected hash discriminators on compacted unresolved failure commands")
	}
	if cpA.LastTest.UnresolvedFailures[0].Command != utf8cap.CheckCommandPreview(cmdA, 96, "uf:one") {
		t.Fatalf("unexpected preview for cmdA: %q", cpA.LastTest.UnresolvedFailures[0].Command)
	}

	// Stop once slot.Command shrinks to 64 bytes.
	cpSlotA := buildCP(slotCmdA, "slot:a")
	cpSlotB := buildCP(slotCmdB, "slot:b")
	compactCheckpointForBudget(cpSlotA, func() bool {
		return len(cpSlotA.LastTest.Command) > 64
	})
	compactCheckpointForBudget(cpSlotB, func() bool {
		return len(cpSlotB.LastTest.Command) > 64
	})
	if cpSlotA.LastTest.Command == cpSlotB.LastTest.Command {
		t.Fatalf("expected distinct compacted slot.Command previews, both got %q", cpSlotA.LastTest.Command)
	}
	if want := utf8cap.CheckCommandPreview(slotCmdA, 64, "slot:a"); cpSlotA.LastTest.Command != want {
		t.Fatalf("expected slot.Command=%q, got %q", want, cpSlotA.LastTest.Command)
	}
	if want := utf8cap.CheckCommandPreview(slotCmdB, 64, "slot:b"); cpSlotB.LastTest.Command != want {
		t.Fatalf("expected slot.Command=%q, got %q", want, cpSlotB.LastTest.Command)
	}

	// Full shedReply.Fit stays strictly <= 8800 UTF-8 wire bytes even with huge payload.
	bigCP := &store.SessionCheckpoint{
		ModifiedFiles: make([]string, 0, 20),
		LastTest: &store.VerificationSlot{
			Command:         strings.Repeat("go test ./pkg/", 40) + "middle_a" + "/end_test.go",
			CheckKey:        "big:test",
			OK:              false,
			Outcome:         "failed",
			ExitCode:        &exitCode,
			Summary:         strings.Repeat("summary ", 120),
			FailureExcerpt:  strings.Repeat("excerpt ", 160),
			UnresolvedCount: 10,
			At:              "2026-12-17T00:00:00Z",
		},
	}
	for i := 0; i < 20; i++ {
		bigCP.ModifiedFiles = append(bigCP.ModifiedFiles, strings.Repeat("dir/", 15)+"file.go")
	}
	for i := 0; i < 10; i++ {
		bigCP.LastTest.UnresolvedFailures = append(bigCP.LastTest.UnresolvedFailures, store.UnresolvedFailure{
			Name:           "failure-" + strings.Repeat("x", 40),
			Command:        prefix + string(rune('a'+i)) + suffix,
			CheckKey:       "big:uf:" + string(rune('0'+i)),
			Summary:        strings.Repeat("detail ", 100),
			FailureExcerpt: strings.Repeat("trace ", 150),
		})
	}
	reply := newShedReply(stablejson.Ordered{
		{Key: "sessionCheckpoint", Value: bigCP},
		{Key: "recentEvents", Value: []string{strings.Repeat("event", 400), strings.Repeat("event", 400)}},
		{Key: "hint", Value: strings.Repeat("h", 400)},
	})
	pay := reply.Fit(utf8cap.Budget(utf8cap.MaxWireBytes))
	if utf8cap.EscapedLen(pay.Text) > utf8cap.MaxWireBytes {
		t.Fatalf("wire response exceeded %d bytes: %d", utf8cap.MaxWireBytes, utf8cap.EscapedLen(pay.Text))
	}
	if !json.Valid([]byte(pay.Text)) {
		t.Fatalf("wire response is not valid JSON")
	}
}

func TestCapUnresolvedPreviewPromotesMissingDetails(t *testing.T) {
	t.Run("six_failures_missing_details_at_index_5", func(t *testing.T) {
		orig := []store.UnresolvedFailure{
			{Name: "f0", Command: "go test ./pkg0"},
			{Name: "f1", Command: "go test ./pkg1"},
			{Name: "f2", Command: "go test ./pkg2"},
			{Name: "f3", Command: "go test ./pkg3"},
			{Name: "f4", Command: "go test ./pkg4"},
			{Name: "f5-missing", Command: "run_checks", MissingDetails: true},
		}
		origCopy := append([]store.UnresolvedFailure(nil), orig...)
		cp := &store.SessionCheckpoint{
			LastTest: &store.VerificationSlot{
				UnresolvedCount:    len(orig),
				UnresolvedFailures: orig,
			},
		}
		if !capUnresolvedPreview(cp, 5) {
			t.Fatalf("expected capUnresolvedPreview to report change")
		}
		got := cp.LastTest.UnresolvedFailures
		if len(got) != 5 {
			t.Fatalf("expected 5 preview items, got %d", len(got))
		}
		wantOrder := []string{"f5-missing", "f0", "f1", "f2", "f3"}
		for i, want := range wantOrder {
			if got[i].Name != want {
				t.Fatalf("index %d: expected %q, got %q (full=%+v)", i, want, got[i].Name, got)
			}
		}
		if cp.LastTest.UnresolvedCount != 6 {
			t.Fatalf("expected UnresolvedCount=6, got %d", cp.LastTest.UnresolvedCount)
		}
		if cp.LastTest.UnresolvedFailuresOmitted != 1 {
			t.Fatalf("expected UnresolvedFailuresOmitted=1, got %d", cp.LastTest.UnresolvedFailuresOmitted)
		}
		for i := range origCopy {
			if orig[i].Name != origCopy[i].Name {
				t.Fatalf("caller slice mutated at index %d: got %q, want %q", i, orig[i].Name, origCopy[i].Name)
			}
		}
	})

	t.Run("limit_one_missing_details_at_index_2", func(t *testing.T) {
		cp := &store.SessionCheckpoint{
			LastTest: &store.VerificationSlot{
				UnresolvedCount: 3,
				UnresolvedFailures: []store.UnresolvedFailure{
					{Name: "f0", Command: "go test ./pkg0"},
					{Name: "f1", Command: "go test ./pkg1"},
					{Name: "f2-missing", Command: "run_checks", MissingDetails: true},
				},
			},
		}
		if !capUnresolvedPreview(cp, 1) {
			t.Fatalf("expected capUnresolvedPreview to report change")
		}
		if len(cp.LastTest.UnresolvedFailures) != 1 || cp.LastTest.UnresolvedFailures[0].Name != "f2-missing" {
			t.Fatalf("expected single promoted missing-details item, got %+v", cp.LastTest.UnresolvedFailures)
		}
		if cp.LastTest.UnresolvedCount != 3 || cp.LastTest.UnresolvedFailuresOmitted != 2 {
			t.Fatalf("unexpected counts: unresolved=%d omitted=%d", cp.LastTest.UnresolvedCount, cp.LastTest.UnresolvedFailuresOmitted)
		}
	})

	t.Run("missing_details_already_in_preview_preserves_order", func(t *testing.T) {
		cp := &store.SessionCheckpoint{
			LastTest: &store.VerificationSlot{
				UnresolvedCount: 6,
				UnresolvedFailures: []store.UnresolvedFailure{
					{Name: "f0", Command: "go test ./pkg0"},
					{Name: "f1-missing", Command: "run_checks", MissingDetails: true},
					{Name: "f2", Command: "go test ./pkg2"},
					{Name: "f3", Command: "go test ./pkg3"},
					{Name: "f4", Command: "go test ./pkg4"},
					{Name: "f5", Command: "go test ./pkg5"},
				},
			},
		}
		if !capUnresolvedPreview(cp, 5) {
			t.Fatalf("expected capUnresolvedPreview to report change")
		}
		wantOrder := []string{"f0", "f1-missing", "f2", "f3", "f4"}
		for i, want := range wantOrder {
			if cp.LastTest.UnresolvedFailures[i].Name != want {
				t.Fatalf("index %d: expected %q, got %q", i, want, cp.LastTest.UnresolvedFailures[i].Name)
			}
		}
		if cp.LastTest.UnresolvedCount != 6 || cp.LastTest.UnresolvedFailuresOmitted != 1 {
			t.Fatalf("unexpected counts: unresolved=%d omitted=%d", cp.LastTest.UnresolvedCount, cp.LastTest.UnresolvedFailuresOmitted)
		}
	})

	t.Run("limit_zero_drops_preview_without_panic", func(t *testing.T) {
		cp := &store.SessionCheckpoint{
			LastTest: &store.VerificationSlot{
				UnresolvedCount: 2,
				UnresolvedFailures: []store.UnresolvedFailure{
					{Name: "f0", Command: "go test ./pkg0"},
					{Name: "f1-missing", Command: "run_checks", MissingDetails: true},
				},
			},
		}
		if !capUnresolvedPreview(cp, 0) {
			t.Fatalf("expected capUnresolvedPreview to report change")
		}
		if cp.LastTest.UnresolvedFailures != nil {
			t.Fatalf("expected nil preview at limit=0, got %+v", cp.LastTest.UnresolvedFailures)
		}
		if cp.LastTest.UnresolvedCount != 2 || cp.LastTest.UnresolvedFailuresOmitted != 2 {
			t.Fatalf("unexpected counts: unresolved=%d omitted=%d", cp.LastTest.UnresolvedCount, cp.LastTest.UnresolvedFailuresOmitted)
		}
	})
}
