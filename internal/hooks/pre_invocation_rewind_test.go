package hooks

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agy-dart/internal/config"
	"agy-dart/internal/identity"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/store"
	"agy-dart/internal/transcript"
)

func TestPreInvocationRewindPreservesTimedEpisodeHistory(t *testing.T) {
	ws := t.TempDir()
	dbPath := filepath.Join(ws, "context.db")
	txPath := filepath.Join(ws, "transcript.jsonl")

	ep1Lines := strings.Join([]string{
		`{"type":"USER_INPUT","step_index":0,"created_at":"2026-01-01T00:00:00Z","content":"Never break invariants"}`,
		`{"type":"CHECKPOINT","step_index":2,"created_at":"2026-01-01T00:02:00Z","content":"# Resuming from a compaction\nep1"}`,
	}, "\n") + "\n"
	ep2Lines := ep1Lines + strings.Join([]string{
		`{"type":"USER_INPUT","step_index":5,"created_at":"2026-01-01T00:05:00Z","content":"continue"}`,
		`{"type":"CHECKPOINT","step_index":8,"created_at":"2026-01-01T00:08:00Z","content":"# Resuming from a compaction\nep2"}`,
	}, "\n") + "\n"
	epLaggingLines := strings.Join([]string{
		`{"type":"USER_INPUT","step_index":0,"created_at":"2026-01-01T00:00:00Z","content":"Never break invariants"}`,
		`{"type":"CHECKPOINT","step_index":4,"created_at":"2026-01-01T00:04:00Z","content":"# Resuming from a compaction\nlagging"}`,
	}, "\n") + "\n"

	convID := "conv-rewind-timed-history"
	env := config.MapEnv{
		Vars: map[string]string{
			"AGY_DART_DB_PATH": dbPath,
		},
		HomeDir: ws,
		CwdDir:  ws,
	}
	run := func(lines string) string {
		t.Helper()
		if err := os.WriteFile(txPath, []byte(lines), 0o644); err != nil {
			t.Fatal(err)
		}
		code, out, errStr := runHookJSON(t, PreInvocation, map[string]any{
			"conversationId": convID,
			"cwd":            ws,
			"transcriptPath": txPath,
			"invocationNum":  0,
		}, env)
		assertSingleJSONLineZeroStderr(t, code, out, errStr)
		return strings.TrimSpace(out)
	}

	if out := run(ep1Lines); !strings.Contains(out, "[agy-dart post-compact anchor]") {
		t.Fatalf("ep1 expected anchor, got %s", out)
	}
	if out := run(ep2Lines); !strings.Contains(out, "[agy-dart post-compact anchor]") {
		t.Fatalf("ep2 expected anchor, got %s", out)
	}

	db, err := store.Open(pathutil.Abs(dbPath), store.MustExist, store.HookProfile)
	if err != nil {
		t.Fatal(err)
	}
	rawMeta, ok, err := store.GetMeta(db.Q, store.KeyCompactAnchorInjected(identity.ConvID(convID)))
	_ = db.Close()
	if err != nil || !ok {
		t.Fatalf("expected compact_anchor_injected meta, ok=%v err=%v", ok, err)
	}

	var envCheck struct {
		V          string   `json:"v"`
		Ts         int64    `json:"ts"`
		Seen       []string `json:"seen"`
		MaxStep    int      `json:"maxStep"`
		HasMaxStep bool     `json:"hasMaxStep"`
		MaxAt      string   `json:"maxAt"`
	}
	if err := json.Unmarshal([]byte(rawMeta), &envCheck); err != nil {
		t.Fatalf("invalid compact_anchor_injected JSON %q: %v", rawMeta, err)
	}
	if envCheck.V == "" || envCheck.Ts <= 0 {
		t.Fatalf("expected Node-compatible v/ts envelope, got %q", rawMeta)
	}
	if len(envCheck.Seen) != 2 || !envCheck.HasMaxStep || envCheck.MaxStep != 8 || envCheck.MaxAt != "2026-01-01T00:08:00Z" {
		t.Fatalf("expected preserved monotonic history in timed envelope, got %q", rawMeta)
	}

	if out := run(ep1Lines); out != "{}" {
		t.Fatalf("rewind to ep1 re-injected anchor: %s", out)
	}
	if out := run(epLaggingLines); out != "{}" {
		t.Fatalf("lagging unseen ep0 at step 4 re-injected anchor: %s", out)
	}
	if out := run(ep2Lines); out != "{}" {
		t.Fatalf("returning to ep2 after rewind re-injected anchor: %s", out)
	}
}

func TestParseCompactEpisodeHistoryFormats(t *testing.T) {
	combined := `{"v":"exp:at:2026-01-01T00:08:00Z:bbb","ts":1734400000000,"seen":["exp:2:exp:at:2026-01-01T00:02:00Z:aaa","exp:8:exp:at:2026-01-01T00:08:00Z:bbb"],"maxStep":8,"hasMaxStep":true,"maxAt":"2026-01-01T00:08:00Z"}`
	h := parseCompactEpisodeHistory(combined, true)
	if len(h.Seen) != 2 {
		t.Fatalf("expected 2 seen entries without duplicating v, got %v", h.Seen)
	}
	if !h.HasMaxStep || h.MaxStep != 8 || h.MaxAt != "2026-01-01T00:08:00Z" {
		t.Fatalf("expected high-water fields preserved, got %+v", h)
	}
	ep1 := transcript.CompactionSignal{Kind: transcript.CompactionExplicit, StepIndex: 2, HasExplicitStepIndex: true, At: "2026-01-01T00:02:00Z", Stamp: "exp:at:2026-01-01T00:02:00Z:aaa"}
	if !h.isSeenOrStale(computeEpisodeKey(ep1), ep1) {
		t.Fatalf("expected ep1 to be rejected by combined timed history")
	}

	nodeScalar := `{"v":"exp:at:2","ts":1734400000000}`
	hn := parseCompactEpisodeHistory(nodeScalar, true)
	if len(hn.Seen) != 1 || hn.Seen[0] != "exp:at:2" || hn.HasMaxStep || hn.MaxAt != "" {
		t.Fatalf("unexpected Node scalar decode: %+v", hn)
	}
	if !hn.isSeenOrStale(computeEpisodeKey(ep1), ep1) {
		t.Fatalf("expected Node scalar exp:at:2 to match step 2")
	}

	legacyGo := `{"v":1,"seen":["exp:2:exp:at:2026-01-01T00:02:00Z:aaa"],"maxStep":2,"hasMaxStep":true,"maxAt":"2026-01-01T00:02:00Z"}`
	hg := parseCompactEpisodeHistory(legacyGo, true)
	if len(hg.Seen) != 1 || !hg.HasMaxStep || hg.MaxStep != 2 || hg.MaxAt != "2026-01-01T00:02:00Z" {
		t.Fatalf("unexpected legacy Go decode: %+v", hg)
	}

	syntheticExtra := `{"v":"exp:at:2026-01-01T00:09:00Z:ccc","ts":1734400000000,"seen":["exp:2:exp:at:2026-01-01T00:02:00Z:aaa"],"maxStep":2,"hasMaxStep":true,"maxAt":"2026-01-01T00:02:00Z"}`
	hs := parseCompactEpisodeHistory(syntheticExtra, true)
	if !hs.hasSeen("exp:at:2026-01-01T00:09:00Z:ccc") || len(hs.Seen) != 2 {
		t.Fatalf("expected uncovered string v to be preserved alongside seen, got %+v", hs)
	}
}
