package contexttools

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"agy-dart/internal/stablejson"
	"agy-dart/internal/store"
	"agy-dart/internal/utf8cap"
)

func TestReview5ShedReplyBounds18UnresolvedFailuresValidJSON(t *testing.T) {
	wsPath := "C:/Users/example/AppData/Local/Temp/agy-dart-repro-case-dir/workspace"
	failures := make([]store.UnresolvedFailure, 0, 18)
	for i := 0; i < 18; i++ {
		code := 1
		name := fmt.Sprintf("CASE%02d", i)
		failures = append(failures, store.UnresolvedFailure{
			Kind:           "test",
			Name:           name,
			Command:        fmt.Sprintf("node case%02d.cjs", i),
			CheckKey:       fmt.Sprintf("test|%s|node case%02d.cjs", wsPath, i),
			ExitCode:       &code,
			FailureExcerpt: fmt.Sprintf("Error: %s_ERR%s", name, strings.Repeat("X", 210)),
			At:             "2026-12-19T07:00:00Z",
		})
	}
	cp := &store.SessionCheckpoint{
		Worktree:          wsPath,
		ModifiedFiles:     []string{},
		ModifiedFileCount: 0,
		LastTest: &store.VerificationSlot{
			Command:            "node case00.cjs",
			Name:               "CASE00",
			RuleID:             "run_checks",
			OK:                 false,
			Outcome:            "fail",
			FailureExcerpt:     failures[0].FailureExcerpt,
			UnresolvedCount:    18,
			UnresolvedFailures: failures,
			At:                 "2026-12-19T07:00:00Z",
		},
	}

	sr := newShedReply(stablejson.Ordered{
		{Key: "sessionId", Value: "conv-r5-shed"},
		{Key: "stats", Value: map[string]any{"calls": 3, "savedBytes": "1 KB", "savingsPercent": "50%", "tokensSaved": 200}},
		{Key: "sessionCheckpoint", Value: cp},
		{Key: "recentSources", Value: []string{"s1", "s2", "s3"}},
		{Key: "recentEvents", Value: []string{"e1", "e2", "e3"}},
		{Key: "userConstraints", Value: []string{"Do not edit KEEPTHIS.ts"}},
		{Key: "userConstraintCount", Value: 1},
		{Key: "openTasks", Value: []string{"[ ] FIX_NEXT_2"}},
	})

	pay := sr.Fit(utf8cap.Budget(8800))
	if got := utf8cap.EscapedLen(pay.Text); got > 8800 {
		t.Fatalf("exceeded 8800 escaped budget: %d", got)
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(pay.Text), &obj); err != nil {
		t.Fatalf("ctx_resume payload is not valid JSON (%v):\n%s", err, pay.Text)
	}
	if obj["wireTruncated"] != true {
		t.Fatalf("expected wireTruncated=true, got %v", obj["wireTruncated"])
	}
	sc, ok := obj["sessionCheckpoint"].(map[string]any)
	if !ok {
		t.Fatalf("missing sessionCheckpoint: %v", obj)
	}
	lt, ok := sc["lastTest"].(map[string]any)
	if !ok {
		t.Fatalf("missing lastTest: %v", sc)
	}
	if int(lt["unresolvedCount"].(float64)) != 18 {
		t.Fatalf("expected unresolvedCount=18, got %v", lt["unresolvedCount"])
	}
	preview, _ := lt["unresolvedFailures"].([]any)
	if len(preview) > 5 {
		t.Fatalf("expected bounded preview <= 5, got %d", len(preview))
	}
	omitted, _ := lt["unresolvedFailuresOmitted"].(float64)
	if int(omitted) != 18-len(preview) || omitted <= 0 {
		t.Fatalf("expected unresolvedFailuresOmitted=%d, got %v", 18-len(preview), lt["unresolvedFailuresOmitted"])
	}
	ucJSON, _ := json.Marshal(obj["userConstraints"])
	if !strings.Contains(string(ucJSON), "KEEPTHIS.ts") {
		t.Fatalf("expected KEEPTHIS.ts preserved, got %s", string(ucJSON))
	}
	otJSON, _ := json.Marshal(obj["openTasks"])
	if !strings.Contains(string(otJSON), "FIX_NEXT_2") {
		t.Fatalf("expected FIX_NEXT_2 preserved, got %s", string(otJSON))
	}
	if len(cp.LastTest.UnresolvedFailures) != 18 {
		t.Fatalf("Fit mutated caller UnresolvedFailures: len=%d", len(cp.LastTest.UnresolvedFailures))
	}
}
