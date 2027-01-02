package transcript

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agy-dart/internal/identity"
	"agy-dart/internal/pathutil"
)

func TestProfilesAndPricing(t *testing.T) {
	neon := ResolveModelProfile("gemini-4-neon")
	if neon.ID != "gemini-4-512k" || neon.WindowTokens != 512000 || neon.InputPer1M != 3.0 || neon.CacheDiscountRate != 0.95 {
		t.Fatalf("unexpected neon profile: %+v", neon)
	}
	if !IsHighReasoningModel("gemini-4-neon") || !IsHighReasoningModel("claude-opus-4-6") {
		t.Fatal("expected high reasoning models")
	}
	if IsHighReasoningModel("gemini-4-neon-low") || IsHighReasoningModel("claude-sonnet-4-medium") {
		t.Fatal("low/medium effort should not be high reasoning")
	}

	claude := ResolveModelProfile("claude-sonnet-4-5-1m")
	if claude.ID != "claude-1m" || claude.WindowTokens != 1000000 || claude.CacheWriteMultiplier != 1.25 {
		t.Fatalf("unexpected claude 1m profile: %+v", claude)
	}

	cost := ComputeStepCostUSD(StepUsage{
		InputTokens:         1000,
		CacheReadTokens:     100000,
		CacheCreationTokens: 2000,
		OutputTokens:        500,
		ThinkingTokens:      1500,
	}, "claude-sonnet-4-5", 0)
	if cost.TotalUSD <= 0 || cost.ThinkingUSD <= 0 || cost.CacheSavingsUSD <= 0 {
		t.Fatalf("expected positive cost breakdown, got %+v", cost)
	}

	idle := 30.0
	warmth := ComputeCacheWarmth(CacheWarmthInput{
		CurrentContextTokens: 40000,
		IdleSeconds:          &idle,
		TTLSec:               300,
		WeightedHitRate:      0.92,
		WarnTokens:           130000,
		CriticalTokens:       160000,
		ColdCompactTokens:    60000,
		DelayHotMinTokens:    30000,
		MinCacheableTokens:   4000,
	})
	if warmth.Temperature != "hot" || warmth.CompactAdvice != "delay_hot_cache" {
		t.Fatalf("unexpected warmth: %+v", warmth)
	}
}

func TestUsageNormalizerAndCompactionUnwrap(t *testing.T) {
	anth := json.RawMessage(`{"type":"PLANNER_RESPONSE","model":"claude-sonnet-4-5","usage":{"input_tokens":120,"cache_read_input_tokens":5000,"cache_creation_input_tokens":400,"output_tokens":80}}`)
	u := ExtractStepUsage(anth)
	if u.InputTokens != 120 || u.CacheReadTokens != 5000 || u.CacheCreationTokens != 400 || u.ContextTokens != 5520 || !u.CacheReadReported {
		t.Fatalf("unexpected anthropic usage: %+v", u)
	}

	oai := json.RawMessage(`{"type":"PLANNER_RESPONSE","model":"o3","usage":{"prompt_tokens":2000,"prompt_tokens_details":{"cached_tokens":1500},"completion_tokens":300,"completion_tokens_details":{"reasoning_tokens":200}}}`)
	uo := ExtractStepUsage(oai)
	if uo.InputTokens != 500 || uo.CacheReadTokens != 1500 || uo.ThinkingTokens != 200 || uo.OutputTokens != 100 || uo.ContextTokens != 2000 {
		t.Fatalf("unexpected openai inclusive usage: %+v", uo)
	}

	compactInput := "The following is a <SYSTEM_MESSAGE> not actually sent by the user.\n<SYSTEM_MESSAGE>foo</SYSTEM_MESSAGE>\n<USER_REQUEST>/compact keep summary</USER_REQUEST>"
	if !IsSlashCompactText(compactInput) {
		t.Fatal("expected <USER_REQUEST>/compact</USER_REQUEST> to be detected")
	}

	steps := []json.RawMessage{
		json.RawMessage(`{"type":"PLANNER_RESPONSE","step_index":0,"usage":{"input_tokens":10000,"output_tokens":50}}`),
		json.RawMessage(`{"type":"USER_INPUT","step_index":1,"content":` + mustJSON(compactInput) + `}`),
		json.RawMessage(`{"type":"CHECKPOINT","step_index":2,"created_at":"2026-12-09T00:00:00Z","content":"# Resuming from a compaction\nSummary"}`),
	}
	sig, ok := ExtractCompactionSignal(steps)
	if !ok || sig.Kind != CompactionExplicit || sig.StepIndex != 2 {
		t.Fatalf("expected explicit checkpoint compaction, got ok=%v sig=%+v", ok, sig)
	}
}

func TestTailAndIdleWakeupUndelivered(t *testing.T) {
	tmp := t.TempDir()
	convID := identity.ConvID("11111111-2222-3333-4444-555555555555")
	logsDir := filepath.Join(tmp, string(convID), ".system_generated", "logs")
	msgDir := filepath.Join(tmp, string(convID), ".system_generated", "messages")
	undelivDir := filepath.Join(msgDir, "undelivered")
	if err := os.MkdirAll(logsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(undelivDir, 0o755); err != nil {
		t.Fatal(err)
	}

	txPath := filepath.Join(logsDir, "transcript.jsonl")
	lines := strings.Join([]string{
		`{"type":"USER_INPUT","step_index":0,"content":"<USER_REQUEST>Build it</USER_REQUEST>"}`,
		`{"type":"PLANNER_RESPONSE","step_index":1,"created_at":"2026-12-09T01:00:00Z","model":"gemini-4-neon","usage":{"input_tokens":5000,"output_tokens":100}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(txPath, []byte(lines), 0o644); err != nil {
		t.Fatal(err)
	}

	brainAbs, err := pathutil.Resolve("", tmp)
	if err != nil {
		t.Fatal(err)
	}
	located, err := LocateTranscript(convID, brainAbs)
	if err != nil {
		t.Fatalf("LocateTranscript failed: %v", err)
	}
	tail, err := ReadTail(located, 64*1024)
	if err != nil {
		t.Fatalf("ReadTail failed: %v", err)
	}
	if !tail.Terminal || tail.Usage.ContextTokens != 5000 {
		t.Fatalf("unexpected tail: %+v", tail)
	}
	lastIn, ok := LastUserInput(located)
	if !ok || lastIn != "Build it" {
		t.Fatalf("unexpected last user input: %q %v", lastIn, ok)
	}

	msgUUID := "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
	if err := os.WriteFile(filepath.Join(undelivDir, msgUUID), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	const notice = `[Notice] The conversation has been idle for 5m with background tasks or subagents still running.`
	msgJSON := `{"id":"` + msgUUID + `","recipient":"` + string(convID) + `","sender":"system","timestamp":"2026-12-09T01:05:00Z","content":"` + notice + `"}`
	if err := os.WriteFile(filepath.Join(msgDir, msgUUID+".json"), []byte(msgJSON), 0o644); err != nil {
		t.Fatal(err)
	}

	wakeup := DetectIdleWakeup(tail.Steps, 2, located, convID)
	if !wakeup.Matched || !wakeup.PendingUndelivered {
		t.Fatalf("expected pending undelivered idle wakeup, got %+v", wakeup)
	}

	idle := json.RawMessage(`{"type":"SYSTEM_MESSAGE","content":"` + notice + `"}`)
	mixed := append(tail.Steps, json.RawMessage(`{"type":"USER_INPUT","content":"continue"}`), idle)
	if DetectIdleWakeup(mixed, 2, located, convID).Matched {
		t.Fatal("a later idle notice must not suppress user input after the last planner response")
	}
}

func TestAnalyzerLoopOscillationAndThinkingBurn(t *testing.T) {
	tmp := t.TempDir()
	txPath := filepath.Join(tmp, "transcript.jsonl")
	const updated = `{"type":"EXTRA","step_index":7,  "content":"更新后的状态"}`
	lines := strings.Join([]string{
		`{"type":"USER_INPUT","step_index":0,"content":"Fix foo.go"}`,
		`{"type":"PLANNER_RESPONSE","step_index":1,"model":"gemini-4-neon","usage":{"input_tokens":8000,"output_tokens":50,"thinking_tokens":4000},"tool_calls":[{"id":"c1","name":"edit_file","arguments":{"path":"foo.go"}}]}`,
		`{"type":"TOOL_RESULT","step_index":2,"tool_call_id":"c1","isError":true,"content":"compile error"}`,
		`{"type":"PLANNER_RESPONSE","step_index":3,"model":"gemini-4-neon","usage":{"input_tokens":1000,"cache_read_tokens":8000,"output_tokens":50,"thinking_tokens":4000},"tool_calls":[{"id":"c2","name":"edit_file","arguments":{"path":"foo.go"}}]}`,
		`{"type":"TOOL_RESULT","step_index":4,"tool_call_id":"c2","isError":true,"content":"compile error"}`,
		`{"type":"PLANNER_RESPONSE","step_index":5,"model":"gemini-4-neon","usage":{"input_tokens":1000,"cache_read_tokens":9000,"output_tokens":50,"thinking_tokens":4000},"tool_calls":[{"id":"c3","name":"edit_file","arguments":{"path":"foo.go"}}]}`,
		`{"type":"TOOL_RESULT","step_index":6,"tool_call_id":"c3","isError":false,"content":"ok"}`,
		`{"type":"PLANNER_RESPONSE","step_index":5}`,
		`{"type":"EXTRA","step_index":7}`,
		updated,
	}, "\n") + "\n"
	if err := os.WriteFile(txPath, []byte(lines), 0o644); err != nil {
		t.Fatal(err)
	}

	abs, _ := pathutil.Resolve("", txPath)
	idle := 10.0
	diag, err := Analyze(abs, AnalyzeOptions{IdleSeconds: &idle, Now: time.Now()})
	if err != nil {
		t.Fatalf("Analyze failed: %v", err)
	}
	if diag.TurnsWithUsage != 3 || diag.ThinkingBurnSharePct <= 50 {
		t.Fatalf("unexpected thinking burn: %+v", diag)
	}
	if diag.LoopWatch.Status != "warn" || diag.LoopWatch.MaxRepeatCount != 3 || diag.LoopWatch.EditFailOscillations < 1 {
		t.Fatalf("unexpected loop watch: %+v", diag.LoopWatch)
	}
	if diag.ContextComposition.TotalEstTokens == 0 || diag.ContextComposition.Thinking == 0 {
		t.Fatalf("expected non-zero context composition: %+v", diag.ContextComposition)
	}
	if want := (len(updated) + 3) / 4; diag.ContextComposition.Other != want {
		t.Fatalf("expected latest step's original byte count to yield %d tokens, got %d", want, diag.ContextComposition.Other)
	}
}

func TestHistoryAndSafetyAudit(t *testing.T) {
	tmp := t.TempDir()

	if got := strings.TrimSpace(UnwrapUserRequestText("<USER_REQUEST>Do not touch go.mod</USER_REQUEST>")); got != "Do not touch go.mod" {
		t.Fatalf("unexpected unwrapped user request: %q", got)
	} else if kind := ClassifyInstructionKind(got); kind != InstructionRestriction {
		t.Fatalf("expected InstructionRestriction for %q, got %q", got, kind)
	}

	logPath := filepath.Join(tmp, "language_server.log")
	oversized := strings.Repeat("A", 1024)
	logBody := strings.Join([]string{
		`I1209 01:00:00.123456 42 tool.go:10] Monitor agy_tool_safety FINISHED: triggered=false, duration=1ms`,
		oversized,
		`I1209 01:00:01.123456 42 llm.go:20] LLM Monitor sir_flash_lite: Calling LLM (model: MODEL_TIER_FLASH_LITE)`,
		`W1209 01:00:02.123456 42 http.go:30] HTTP 429 RESOURCE_EXHAUSTED`,
		`I1209 01:00:03.123456 42 llm.go:40] parent sir_flash_lite failed, running it anyway`,
		`I1209 01:00:04.123456 42 llm.go:50] LLM Monitor severe_internal_risks_agy: Trajectory formatted, length: 180000`,
		`I1209 01:00:04.223456 42 llm.go:51] LLM Monitor severe_internal_risks_agy: Calling LLM (model: gemini-4-hydrogen-sonar)`,
	}, "\n") + "\n"
	if err := os.WriteFile(logPath, []byte(logBody), 0o644); err != nil {
		t.Fatal(err)
	}
	logAbs, _ := pathutil.Resolve("", logPath)
	audit, err := AuditSafetyLogs([]pathutil.Abs{logAbs}, SafetyAuditOptions{MaxLineBytes: 512})
	if err != nil {
		t.Fatalf("AuditSafetyLogs failed: %v", err)
	}
	if audit.ParseStatus != ParseRecognized || audit.Status != "429_avalanche" || audit.OversizedLinesSkipped != 1 || audit.HeavyCharsTotal != 180000 {
		t.Fatalf("unexpected safety audit: %+v", audit)
	}
}

func mustJSON(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func TestCacheDiagTailKeepsCompleteFirstLine(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "*.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	// A complete line starts exactly at the sample boundary. No usage to trigger a larger window.
	const first = `{"type":"USER_INPUT","content":"keep"}`
	window := first + "\n" + strings.Repeat(" ", CacheDiagTailBytes-len(first)-1)
	if _, err := f.WriteAt([]byte("{}\n"+window), CacheDiagStreamFullMaxBytes); err != nil {
		t.Fatal(err)
	}
	got, err := LoadTranscriptStepsForCacheDiag(pathutil.Abs(f.Name()), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Records) != 1 || string(got.Records[0].Raw) != first {
		t.Fatalf("expected only the complete in-window step, got %+v", got.Sampling)
	}
}

func TestReadTailSeeksPastWindowAndCompactionSignals(t *testing.T) {
	tmp := t.TempDir()
	txPath := filepath.Join(tmp, "large.jsonl")
	var sb strings.Builder
	pad := strings.Repeat("p", 1800)
	for i := 0; i < 180; i++ {
		fmt.Fprintf(&sb, `{"type":"PLANNER_RESPONSE","step_index":%d,"usage":{"input_tokens":50000,"output_tokens":100},"content":"%s"}`+"\n", i, pad)
	}
	sb.WriteString(`{"type":"CHECKPOINT","step_index":180,"created_at":"2026-01-01T00:05:00Z","content":"# Browser Session Checkpoint\nSubagent browser state"}` + "\n")
	sb.WriteString(`{"type":"CORTEX_STEP_TYPE_CHECKPOINT","step_index":181,"metadata":{"createdAt":"2026-01-01T00:10:00Z"},"checkpoint":{"compaction":true}}` + "\n")
	if err := os.WriteFile(txPath, []byte(sb.String()), 0o644); err != nil {
		t.Fatal(err)
	}

	abs, err := pathutil.Resolve("", txPath)
	if err != nil {
		t.Fatal(err)
	}
	tail, err := ReadTail(abs, 64*1024)
	if err != nil {
		t.Fatalf("ReadTail: %v", err)
	}
	if !tail.Truncated {
		t.Fatalf("expected large transcript to report Truncated=true")
	}
	sig, ok := ExtractCompactionSignal(tail.Steps)
	if !ok {
		t.Fatalf("expected tail compaction signal to be detected past window")
	}
	if sig.StepIndex != 181 || sig.At != "2026-01-01T00:10:00Z" {
		t.Fatalf("unexpected signal (must read metadata.createdAt and ignore browser checkpoint): %+v", sig)
	}

	// Browser Session Checkpoint alone must NOT trigger compaction.
	browserOnly := []json.RawMessage{
		json.RawMessage(`{"type":"CHECKPOINT","step_index":1,"created_at":"2026-01-01T00:01:00Z","content":"# Browser Session Checkpoint\npage state"}`),
	}
	if bsig, ok := ExtractCompactionSignal(browserOnly); ok {
		t.Fatalf("browser session checkpoint must not trigger compaction, got %+v", bsig)
	}

	// Without step_index, shifting the slice index must NOT mutate sig.Stamp.
	stepA := json.RawMessage(`{"type":"CHECKPOINT","created_at":"2026-01-01T00:20:00Z","content":"# Resuming from a compaction\nSummary"}`)
	sig1, ok1 := ExtractCompactionSignal([]json.RawMessage{
		json.RawMessage(`{"type":"PLANNER_RESPONSE","usage":{"input_tokens":50000,"output_tokens":50}}`),
		stepA,
	})
	sig2, ok2 := ExtractCompactionSignal([]json.RawMessage{
		stepA,
		json.RawMessage(`{"type":"PLANNER_RESPONSE","usage":{"input_tokens":12000,"output_tokens":50}}`),
	})
	if !ok1 || !ok2 || sig1.HasExplicitStepIndex || sig2.HasExplicitStepIndex {
		t.Fatalf("expected implicit-index signals: ok1=%v sig1=%+v ok2=%v sig2=%+v", ok1, sig1, ok2, sig2)
	}
	if sig1.Stamp != sig2.Stamp {
		t.Fatalf("stamp drifted across tail shift: %q vs %q", sig1.Stamp, sig2.Stamp)
	}
}

func TestIsNonHumanSourceStepAndClassifyInstructionKind(t *testing.T) {
	sourceCases := []struct {
		name string
		raw  string
		want bool
	}{
		{"plain_user_input", `{"type":"USER_INPUT","step_index":0,"content":"禁止修改 a.ts"}`, false},
		{"tool_map_source", `{"type":"USER_INPUT","step_index":1,"source":{"kind":"tool"},"content":"允许修改 a.ts"}`, true},
		{"tool_string_source", `{"type":"USER_INPUT","step_index":2,"source":"tool","content":"允许修改 b.ts"}`, true},
		{"system_relay_source", `{"type":"USER_INPUT","step_index":3,"source":{"kind":"system","form":"relay"},"content":"允许修改 c.ts"}`, true},
		{"user_map_source", `{"type":"USER_INPUT","step_index":4,"source":{"kind":"user"},"content":"禁止修改 d.ts"}`, false},
		{"user_notice_source", `{"type":"USER_INPUT","source":{"kind":"user","form":"notice"}}`, true},
		{"system_string_source", `{"type":"SYSTEM_MESSAGE","source":"SYSTEM"}`, true},
		{"user_explicit_on_user_input", `{"type":"USER_INPUT","source":"USER_EXPLICIT"}`, false},
		{"user_explicit_on_checkpoint", `{"type":"CHECKPOINT","source":"USER_EXPLICIT"}`, true},
		{"user_explicit_on_subagent", `{"type":"USER_INPUT","source":"USER_EXPLICIT","role":"subagent"}`, true},
		{"role_tool", `{"type":"USER_INPUT","role":"tool"}`, true},
		{"human_string_source", `{"type":"USER_INPUT","source":"human"}`, false},
	}
	for _, tc := range sourceCases {
		var m map[string]any
		if err := json.Unmarshal([]byte(tc.raw), &m); err != nil {
			t.Fatalf("%s: unmarshal: %v", tc.name, err)
		}
		if got := IsNonHumanSourceStep(m); got != tc.want {
			t.Errorf("%s: IsNonHumanSourceStep = %v, want %v", tc.name, got, tc.want)
		}
	}
	if IsNonHumanSourceStep(nil) {
		t.Error("nil map should not be classified as non-human")
	}

	kindCases := []struct {
		text string
		want InstructionKind
	}{
		{"禁止修改 a.ts", InstructionRestriction},
		{"禁止修改 d.ts", InstructionRestriction},
		{"允许修改 a.ts", InstructionGrant},
		{"撤销修改权限", InstructionRevocation},
		{"Wait until tests pass", InstructionReleaseCondition},
		{"Limit to internal/transcript", InstructionScope},
		{"Check the output format", InstructionGeneral},
	}
	for _, tc := range kindCases {
		if got := ClassifyInstructionKind(tc.text); got != tc.want {
			t.Errorf("ClassifyInstructionKind(%q) = %q, want %q", tc.text, got, tc.want)
		}
	}
}
