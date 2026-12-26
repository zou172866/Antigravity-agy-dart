package memorybank

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agy-dart/internal/pathutil"
	"agy-dart/internal/store"
)

func intPtr(v int) *int { return &v }

func TestDistillMemoryUsesFailureIdentityBeforeAbbreviatingEqualErrorCommands(t *testing.T) {
	paymentCases := []string{"checkout_alpha", "checkout_bravo"}
	prefix := strings.Repeat("suite", 18)
	failures := make([]store.UnresolvedFailure, 0, len(paymentCases))
	for _, id := range paymentCases {
		cmd := `node --test --test-name-pattern="common|` + prefix + `|` + id + `" tests/pay.js`
		failures = append(failures, store.UnresolvedFailure{
			Kind:           "test",
			Name:           "payment",
			Command:        cmd,
			CheckKey:       `test:node-test:filter:common|` + prefix + `|` + id + `|tests/pay.js`,
			ExitCode:       intPtr(1),
			FailureExcerpt: "Error: payment",
			At:             "2026-12-17T01:00:00Z",
		})
	}

	cp := &store.SessionCheckpoint{
		LastTest: &store.VerificationSlot{
			Command:            "node --test tests/t1.test.js",
			OK:                 true,
			Outcome:            "passed",
			ExitCode:           intPtr(0),
			UnresolvedCount:    len(failures),
			UnresolvedFailures: failures,
			At:                 "2026-12-17T01:02:00Z",
		},
		UpdatedAt: "2026-12-17T01:02:00Z",
	}

	memDir := filepath.Join(t.TempDir(), "mem")
	bank, err := New(memDir, WithClock(func() time.Time {
		return time.Date(2026, 12, 17, 1, 5, 0, 0, time.UTC)
	}))
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	for i := 0; i < 2; i++ {
		res, err := bank.DistillSession(context.Background(), nil, DistillInput{
			ConversationID: "long-name",
			Checkpoint:     cp,
		})
		if err != nil {
			t.Fatalf("DistillSession #%d: %v", i+1, err)
		}
		if !res.OK {
			t.Fatalf("expected OK=true, got %+v", res)
		}
		raw, err := os.ReadFile(filepath.Join(memDir, TopicsDirname, "pitfalls.md"))
		if err != nil {
			t.Fatalf("ReadFile pitfalls.md: %v", err)
		}
		body := string(raw)
		if got := strings.Count(body, "\n### "); got != 2 {
			t.Fatalf("iteration %d: expected 2 pitfall headings, got %d:\n%s", i+1, got, body)
		}
		for _, id := range paymentCases {
			if !strings.Contains(body, id) {
				t.Fatalf("iteration %d: expected %q in pitfalls.md:\n%s", i+1, id, body)
			}
		}
	}
}

func TestDistillStoredPitfallsDistinguishCaseSensitiveSelectionsWithSameError(t *testing.T) {
	patterns := []string{"ADMIN", "admin"}
	failures := make([]store.UnresolvedFailure, 0, len(patterns))
	for _, pat := range patterns {
		cmd := "node --test --test-name-pattern=" + pat + " tests/payment.js"
		failures = append(failures, store.UnresolvedFailure{
			Kind:           "test",
			Command:        cmd,
			CheckKey:       "test:node-test:filter:" + pat + "|tests/payment.js",
			ExitCode:       intPtr(1),
			FailureExcerpt: "Error: payment",
			At:             "2026-12-17T02:00:00Z",
		})
	}

	for _, ok := range []bool{false, true} {
		label := "fail"
		if ok {
			label = "pass"
		}
		t.Run("lastTest_"+label, func(t *testing.T) {
			slot := &store.VerificationSlot{
				OK:                 ok,
				ExitCode:           intPtr(0),
				UnresolvedCount:    len(failures),
				UnresolvedFailures: failures,
				At:                 "2026-12-17T02:01:00Z",
			}
			if ok {
				slot.Command = "lint"
				slot.Outcome = "passed"
			} else {
				slot.Command = failures[0].Command
				slot.CheckKey = failures[0].CheckKey
				slot.ExitCode = failures[0].ExitCode
				slot.FailureExcerpt = failures[0].FailureExcerpt
				slot.Outcome = "failed"
			}

			memDir := filepath.Join(t.TempDir(), "mem-"+label)
			bank, err := New(memDir, WithClock(func() time.Time {
				return time.Date(2026, 12, 17, 2, 5, 0, 0, time.UTC)
			}))
			if err != nil {
				t.Fatalf("New: %v", err)
			}

			res, err := bank.DistillSession(context.Background(), nil, DistillInput{
				ConversationID: "case-sensitive",
				Checkpoint:     &store.SessionCheckpoint{LastTest: slot, UpdatedAt: slot.At},
			})
			if err != nil {
				t.Fatalf("DistillSession: %v", err)
			}
			if !res.OK || !res.Changed {
				t.Fatalf("expected OK=true Changed=true, got %+v", res)
			}

			raw, err := os.ReadFile(filepath.Join(memDir, TopicsDirname, "pitfalls.md"))
			if err != nil {
				t.Fatalf("ReadFile pitfalls.md: %v", err)
			}
			body := string(raw)
			if got := strings.Count(body, "\n### "); got != 2 {
				t.Fatalf("expected 2 distinct pitfall headings, got %d:\n%s", got, body)
			}
			for _, f := range failures {
				if !strings.Contains(body, f.Command) {
					t.Fatalf("expected command %q in pitfalls.md:\n%s", f.Command, body)
				}
			}
		})
	}
}

func TestDistillEqualPrefixSuffixMiddleSelectorDistinct(t *testing.T) {
	midA := strings.Repeat("a", 80) + "ADMIN" + strings.Repeat("b", 80)
	midB := strings.Repeat("a", 80) + "admin" + strings.Repeat("b", 80)
	fA := store.UnresolvedFailure{
		Kind:           "test",
		Command:        "node --test --test-name-pattern=" + midA + " tests/pay.js",
		CheckKey:       "test:node-test:filter:" + midA + "|tests/pay.js",
		ExitCode:       intPtr(1),
		FailureExcerpt: "Error: boom",
	}
	fB := store.UnresolvedFailure{
		Kind:           "test",
		Command:        "node --test --test-name-pattern=" + midB + " tests/pay.js",
		CheckKey:       "test:node-test:filter:" + midB + "|tests/pay.js",
		ExitCode:       intPtr(1),
		FailureExcerpt: "Error: boom",
	}
	entries := NormalizeDistillEntries(DistillInput{
		ConversationID: "middle-diff",
		Checkpoint: &store.SessionCheckpoint{
			LastTest: &store.VerificationSlot{
				OK:                 true,
				Command:            "lint",
				UnresolvedFailures: []store.UnresolvedFailure{fA, fB},
			},
		},
		Now: time.Date(2026, 12, 17, 3, 0, 0, 0, time.UTC),
	})
	if len(entries.Pitfalls) != 2 {
		t.Fatalf("expected 2 pitfalls, got %d", len(entries.Pitfalls))
	}
	if entries.Pitfalls[0].FP == entries.Pitfalls[1].FP {
		t.Fatalf("expected distinct fingerprints, both got %s", entries.Pitfalls[0].FP)
	}
	if entries.Pitfalls[0].Slot == entries.Pitfalls[1].Slot {
		t.Fatalf("expected distinct slots, both got %s", entries.Pitfalls[0].Slot)
	}
}

func TestComputeDistillStateFingerprintChecksInvalidation(t *testing.T) {
	base := &store.SessionCheckpoint{
		UpdatedAt:         "2026-12-17T00:00:00Z",
		ModifiedFileCount: 1,
		LastTest: &store.VerificationSlot{
			At: "2026-12-17T00:01:00Z",
		},
	}
	fpNoChecks := ComputeDistillStateFingerprint("/mem", base, "sig1", "")

	withChecks := &store.SessionCheckpoint{
		UpdatedAt:         base.UpdatedAt,
		ModifiedFileCount: base.ModifiedFileCount,
		LastTest: &store.VerificationSlot{
			At: base.LastTest.At,
			UnresolvedFailures: []store.UnresolvedFailure{
				{CheckKey: "test:node-test:filter:ADMIN|tests/pay.js"},
			},
		},
	}
	fpWithChecks := ComputeDistillStateFingerprint("/mem", withChecks, "sig1", "")
	if fpNoChecks == fpWithChecks {
		t.Fatalf("expected fingerprint to change when unresolved checkKeys appear, both=%s", fpNoChecks)
	}

	withLowerKey := &store.SessionCheckpoint{
		UpdatedAt:         base.UpdatedAt,
		ModifiedFileCount: base.ModifiedFileCount,
		LastTest: &store.VerificationSlot{
			At: base.LastTest.At,
			UnresolvedFailures: []store.UnresolvedFailure{
				{CheckKey: "test:node-test:filter:admin|tests/pay.js"},
			},
		},
	}
	fpLower := ComputeDistillStateFingerprint("/mem", withLowerKey, "sig1", "")
	if fpWithChecks == fpLower {
		t.Fatalf("expected fingerprint to reflect case-sensitive checkKey change, both=%s", fpWithChecks)
	}
}

func TestMergePitfallBlocksOccurrenceCounting(t *testing.T) {
	slot := ComputePitfallSlot("test", "go test ./...", "fail foo.go:12", "")
	existing := strings.Join([]string{
		"### 2026-12-10 · test failure: go test ./...",
		"<!-- entry:111111111111 slot:" + slot + " -->",
		"- **Check**: TEST FAIL (exit 1) `go test ./...`",
		"- **Root Cause Anchor**: fail foo.go:12",
	}, "\n")
	incoming := strings.Join([]string{
		"### 2026-12-17 · test failure: go test ./...",
		"<!-- entry:222222222222 slot:" + slot + " -->",
		"- **Check**: TEST FAIL (exit 1) `go test ./...`",
		"- **Root Cause Anchor**: fail foo.go:99",
	}, "\n")

	merged := MergePitfallBlocks(existing, incoming, slot)
	if !strings.Contains(merged, "- **Occurrences**: ×2 (first 2026-12-10, last 2026-12-17)") {
		t.Fatalf("expected ×2 occurrence range, got:\n%s", merged)
	}
	if !strings.Contains(merged, "<!-- entry:222222222222 slot:"+slot+" -->") {
		t.Fatalf("expected preserved entry meta comment, got:\n%s", merged)
	}

	incoming3 := strings.Join([]string{
		"### 2026-12-18 · test failure: go test ./...",
		"<!-- entry:333333333333 slot:" + slot + " -->",
		"- **Check**: TEST FAIL (exit 1) `go test ./...`",
	}, "\n")
	merged3 := MergePitfallBlocks(merged, incoming3, slot)
	if !strings.Contains(merged3, "- **Occurrences**: ×3 (first 2026-12-10, last 2026-12-18)") {
		t.Fatalf("expected ×3 occurrence range, got:\n%s", merged3)
	}
}

func TestDistillSessionIdempotentFingerprintSkipAndRedaction(t *testing.T) {
	tmp := t.TempDir()
	memDir := filepath.Join(tmp, "mem")
	dbPath := pathutil.Abs(filepath.Join(tmp, "context.db"))

	db, err := store.Open(dbPath, store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer db.Close()

	now := time.Date(2026, 12, 17, 4, 0, 0, 0, time.UTC)
	bank, err := New(memDir, WithClock(func() time.Time { return now }))
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	fakeSecret := "sk-ant-api03-abcdefghijklmnopqrstuvwxyz0123456789"
	cp := &store.SessionCheckpoint{
		UpdatedAt: "2026-12-17T03:59:00Z",
		LastTest: &store.VerificationSlot{
			Command:        "go test ./...",
			CheckKey:       "test:go:pkg:./...",
			OK:             false,
			Outcome:        "failed",
			ExitCode:       intPtr(1),
			FailureExcerpt: "panic auth=" + fakeSecret + "\nsecond line",
			At:             "2026-12-17T03:59:00Z",
		},
	}

	ctx := context.Background()
	r1, err := bank.DistillSession(ctx, db, DistillInput{
		Trigger:        "stop",
		ConversationID: "conv-fp-1",
		Checkpoint:     cp,
		Now:            now,
	})
	if err != nil {
		t.Fatalf("DistillSession #1: %v", err)
	}
	if !r1.OK || r1.Skipped || !r1.Changed {
		t.Fatalf("expected first distill to write, got %+v", r1)
	}

	raw, err := os.ReadFile(filepath.Join(memDir, TopicsDirname, "pitfalls.md"))
	if err != nil {
		t.Fatalf("ReadFile pitfalls.md: %v", err)
	}
	if strings.Contains(string(raw), fakeSecret) {
		t.Fatalf("secret leaked into pitfalls.md: %s", string(raw))
	}
	if !strings.Contains(string(raw), "[REDACTED:ANTHROPIC_KEY]") {
		t.Fatalf("expected redaction marker in pitfalls.md: %s", string(raw))
	}

	r2, err := bank.DistillSession(ctx, db, DistillInput{
		Trigger:        "stop",
		ConversationID: "conv-fp-1",
		Checkpoint:     cp,
		Now:            now,
	})
	if err != nil {
		t.Fatalf("DistillSession #2: %v", err)
	}
	if !r2.OK || !r2.Skipped || r2.Changed || r2.Reason != "unchanged_fingerprint" {
		t.Fatalf("expected unchanged_fingerprint skip, got %+v", r2)
	}

	// Adding an unresolved failure checkKey triggers re-distillation once.
	cpUpdated := *cp
	slotCopy := *cp.LastTest
	slotCopy.UnresolvedFailures = []store.UnresolvedFailure{
		{
			Kind:           "test",
			Command:        "go test ./pkg/a",
			CheckKey:       "test:go:pkg:./pkg/a",
			ExitCode:       intPtr(1),
			FailureExcerpt: "Error: pkg a failed",
		},
	}
	cpUpdated.LastTest = &slotCopy

	r3, err := bank.DistillSession(ctx, db, DistillInput{
		Trigger:        "handoff",
		ConversationID: "conv-fp-1",
		Checkpoint:     &cpUpdated,
		Now:            now,
	})
	if err != nil {
		t.Fatalf("DistillSession #3: %v", err)
	}
	if !r3.OK || r3.Skipped || !r3.Changed || r3.StateFP == r1.StateFP {
		t.Fatalf("expected checkKey change to invalidate fingerprint and re-distill, got %+v (prev fp=%s)", r3, r1.StateFP)
	}
}

func TestNormalizePitfallAnchorVolatileTokens(t *testing.T) {
	a := NormalizePitfallAnchor(`2026-12-17T03:04:05.123Z 550e8400-e29b-41d4-a716-446655440000 /tmp/run-1/foo.go:42:9 took 123ms at 0xdeadbeef`)
	b := NormalizePitfallAnchor(`2026-12-18T11:22:33Z 123e4567-e89b-12d3-a456-426614174000 /tmp/other-9/foo.go:88:1 took 999ms at 0x1234abcd`)
	if a != b {
		t.Fatalf("expected normalized anchors to match:\na=%q\nb=%q", a, b)
	}
}

func TestNormalizeDistillEntriesPreservesHeadingTailAndHash(t *testing.T) {
	longCmd := "go test ./internal/super/long/package/path/" + strings.Repeat("segment/", 12) + "pkg_alpha_unique_tail"
	longUnres := "go test ./internal/super/long/package/path/" + strings.Repeat("module/", 12) + "pkg_beta_unique_tail"
	entries := NormalizeDistillEntries(DistillInput{
		Trigger:        "stop",
		ConversationID: "conv-heading-tail",
		Now:            time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC),
		Checkpoint: &store.SessionCheckpoint{
			LastTest: &store.VerificationSlot{
				Command:        longCmd,
				CheckKey:       "test:go:pkg:alpha",
				OK:             false,
				ExitCode:       intPtr(1),
				FailureExcerpt: "FAIL: alpha",
				UnresolvedFailures: []store.UnresolvedFailure{
					{
						Kind:           "test",
						Command:        longUnres,
						CheckKey:       "test:go:pkg:beta",
						ExitCode:       intPtr(1),
						FailureExcerpt: "FAIL: beta",
					},
				},
			},
		},
	})
	if len(entries.Pitfalls) != 2 {
		t.Fatalf("expected 2 pitfall entries, got %d", len(entries.Pitfalls))
	}
	failHeading := strings.SplitN(entries.Pitfalls[0].Block, "\n", 2)[0]
	unresHeading := strings.SplitN(entries.Pitfalls[1].Block, "\n", 2)[0]
	if !strings.HasSuffix(failHeading, "pkg_alpha_unique_tail") {
		t.Fatalf("primary failure heading lost preserved tail: %q", failHeading)
	}
	if !strings.HasSuffix(unresHeading, "pkg_beta_unique_tail") {
		t.Fatalf("unresolved heading lost preserved tail: %q", unresHeading)
	}
}
