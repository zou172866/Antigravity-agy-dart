package devtools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"agy-dart/internal/config"
)

func writeRetroFixtureTranscript(t *testing.T, brainRoot, convID string, steps []map[string]any, mtime time.Time) string {
	t.Helper()
	dir := filepath.Join(brainRoot, convID, ".system_generated", "logs")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, st := range steps {
		b, err := json.Marshal(st)
		if err != nil {
			t.Fatal(err)
		}
		lines = append(lines, string(b))
	}
	file := filepath.Join(dir, "transcript.jsonl")
	if err := os.WriteFile(file, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(file, mtime, mtime); err != nil {
		t.Fatal(err)
	}
	return file
}

func TestRetroAuditHA6_BidirectionalCandidatesCapRedactionAndOfflineHTML(t *testing.T) {
	tmp := t.TempDir()
	brainRoot := filepath.Join(tmp, "brain")
	ws := filepath.Join(tmp, "ws-app")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	nowTime := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	nowMs := nowTime.UnixMilli()
	fakeKey := "sk-ant-api03-EEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEE"

	// Outdated workspace rule file -> should appear in ablation_candidates
	if err := os.WriteFile(
		filepath.Join(ws, "AGENTS.md"),
		[]byte("# Old Workspace Rules\nIMPORTANT: Always double-check everything again before finishing.\nNever forget to verify your work ("+fakeKey+").\n"),
		0o644,
	); err != nil {
		t.Fatal(err)
	}

	// 2 clean multi-step human sessions with same proven tool chain -> skill_candidates
	for _, id := range []string{"clean-001", "clean-002"} {
		writeRetroFixtureTranscript(t, brainRoot, id, []map[string]any{
			{
				"step_index": 0,
				"type":       "USER_INPUT",
				"created_at": "2026-12-09T10:00:00Z",
				"cwd":        ws,
				"content":    "Migrate widget config and run checks (" + fakeKey + ")",
			},
			{
				"step_index":        1,
				"type":              "PLANNER_RESPONSE",
				"created_at":        "2026-12-09T10:00:10Z",
				"model":             "gemini-4-neon",
				"input_tokens":      30000,
				"cache_read_tokens": 27000,
				"output_tokens":     200,
				"tool_calls": []any{
					map[string]any{"name": "batch_search", "args": map[string]any{"cwd": ws, "queries": []any{map[string]any{"type": "text", "pattern": "widget"}}}},
					map[string]any{"name": "apply_edits", "args": map[string]any{"cwd": ws, "edits": []any{map[string]any{"path": "src/widget.js"}}}},
				},
			},
			{
				"step_index":        2,
				"type":              "PLANNER_RESPONSE",
				"created_at":        "2026-12-09T10:00:20Z",
				"model":             "gemini-4-neon",
				"input_tokens":      31000,
				"cache_read_tokens": 29000,
				"output_tokens":     150,
				"tool_calls": []any{
					map[string]any{"name": "run_checks", "args": map[string]any{"cwd": ws, "commands": []any{map[string]any{"name": "test", "command": "npm test"}}}},
				},
			},
			{
				"step_index": 3,
				"type":       "TOOL_RESULT",
				"created_at": "2026-12-09T10:00:25Z",
				"exitCode":   0,
				"content":    "PASS 12/12 (0 failed)",
			},
		}, nowTime.Add(-1000*time.Second))
	}

	// Subagent-only session with clean tools -> must NOT pollute skill_candidates
	writeRetroFixtureTranscript(t, brainRoot, "sub-001", []map[string]any{
		{
			"step_index": 0,
			"type":       "SYSTEM_MESSAGE",
			"created_at": "2026-12-09T11:00:00Z",
			"cwd":        ws,
			"content":    "[Message] timestamp=1 sender=12345678-aaaa-bbbb-cccc-1234567890ab",
		},
		{
			"step_index": 1,
			"type":       "PLANNER_RESPONSE",
			"created_at": "2026-12-09T11:00:10Z",
			"tool_calls": []any{
				map[string]any{"name": "read_file", "args": map[string]any{"Path": filepath.Join(ws, "a.js")}},
				map[string]any{"name": "read_file", "args": map[string]any{"Path": filepath.Join(ws, "b.js")}},
				map[string]any{"name": "grep_search", "args": map[string]any{"cwd": ws, "pattern": "x"}},
			},
		},
	}, nowTime.Add(-500*time.Second))

	env := config.MapEnv{HomeDir: tmp, CwdDir: ws}
	report := AuditRetro(RetroAuditOptions{
		Days:       14,
		Recent:     20,
		Workspace:  ws,
		BrainRoots: []string{brainRoot},
		NowMs:      nowMs,
		Env:        env,
	})

	if !report.OK {
		t.Fatal("expected report.OK=true")
	}
	if len(report.AblationCandidates) < 1 {
		t.Fatalf("expected ablation_candidates >= 1, got %+v", report.AblationCandidates)
	}
	foundAgents := false
	for _, a := range report.AblationCandidates {
		if a.Target == "AGENTS.md" {
			foundAgents = true
		}
	}
	if !foundAgents {
		t.Fatalf("expected AGENTS.md in ablation_candidates: %+v", report.AblationCandidates)
	}
	if len(report.SkillCandidates) != 1 {
		t.Fatalf("expected 1 skill candidate, got %+v", report.SkillCandidates)
	}
	sk := report.SkillCandidates[0]
	if sk.Workflow != "batch_search -> apply_edits -> run_checks" || sk.Sessions != 2 || sk.PassedSessions != 2 {
		t.Fatalf("unexpected skill candidate: %+v", sk)
	}

	jsonBytes, err := marshalCompactNoEscape(report)
	if err != nil {
		t.Fatal(err)
	}
	jsonText := string(jsonBytes)
	mdText := FormatRetroMarkdown(report)
	htmlText := RenderRetroHTML(report)

	if len(jsonText) > MaxRetroSummaryBytes {
		t.Fatalf("JSON exceeded 6KB cap: %d bytes", len(jsonText))
	}
	if len(mdText) > MaxRetroSummaryBytes {
		t.Fatalf("Markdown exceeded 6KB cap: %d bytes", len(mdText))
	}
	for _, want := range []string{"## Ablation Candidates", "## Proven Workflows", "## Stage B Synthesis Prompt"} {
		if !strings.Contains(mdText, want) {
			t.Fatalf("Markdown missing %q:\n%s", want, mdText)
		}
	}
	if !strings.Contains(htmlText, "可消融精简候选与可沉淀 Skill 轨迹") {
		t.Fatal("HTML missing section 6 heading")
	}
	if regexp.MustCompile(`(?i)https?://`).MatchString(htmlText) {
		t.Fatal("Offline HTML must not contain external URLs")
	}
	if !strings.Contains(htmlText, "'Source Han Sans CN', sans-serif") {
		t.Fatal("Offline HTML missing Source Han Sans CN font policy")
	}
	for name, txt := range map[string]string{"JSON": jsonText, "MD": mdText, "HTML": htmlText} {
		if strings.Contains(txt, fakeKey) {
			t.Fatalf("%s leaked fakeKey", name)
		}
	}
}

func TestRetroAuditHA7_LowSessionGuardAndControlCommandGoalFilter(t *testing.T) {
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "ws")
	brainRoot := filepath.Join(tmp, "brain")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	var lines []string
	lines = append(lines, "# Clean Rule")
	for i := 0; i < 85; i++ {
		lines = append(lines, "- Boundary note: keep module separation tidy.")
	}
	if err := os.WriteFile(filepath.Join(ws, "AGENTS.md"), []byte(strings.Join(lines, "\n")), 0o644); err != nil {
		t.Fatal(err)
	}

	nowTime := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	writeRetroFixtureTranscript(t, brainRoot, "ctrl-001", []map[string]any{
		{"step_index": 0, "type": "USER_INPUT", "created_at": "2026-12-10T10:00:00Z", "cwd": ws, "content": "/compact focus on widget migration"},
		{"step_index": 1, "type": "USER_INPUT", "created_at": "2026-12-10T10:00:05Z", "cwd": ws, "content": "Implement widget migration and verify."},
		{
			"step_index": 2,
			"type":       "PLANNER_RESPONSE",
			"created_at": "2026-12-10T10:00:10Z",
			"tool_calls": []any{
				map[string]any{"name": "batch_search", "args": map[string]any{"cwd": ws, "queries": []any{map[string]any{"type": "text", "pattern": "w"}}}},
				map[string]any{"name": "apply_edits", "args": map[string]any{"cwd": ws, "edits": []any{map[string]any{"path": "src/w.js"}}}},
				map[string]any{"name": "run_checks", "args": map[string]any{"cwd": ws, "commands": []any{map[string]any{"name": "t", "command": "npm test"}}}},
			},
		},
		{"step_index": 3, "type": "TOOL_RESULT", "created_at": "2026-12-10T10:00:15Z", "exitCode": 0, "content": "PASS 1/1"},
	}, nowTime.Add(-60*time.Second))

	env := config.MapEnv{HomeDir: tmp, CwdDir: ws}
	retro := AuditRetro(RetroAuditOptions{
		Days:       14,
		Recent:     10,
		Workspace:  ws,
		BrainRoots: []string{brainRoot},
		NowMs:      nowTime.UnixMilli(),
		Env:        env,
	})

	if retro.Overview.SessionsMatched != 1 {
		t.Fatalf("expected 1 session matched, got %d", retro.Overview.SessionsMatched)
	}
	for _, a := range retro.AblationCandidates {
		if strings.Contains(strings.ToLower(a.Signal), "0 related corrections") {
			t.Fatalf("must not emit '0 related corrections' heuristic when sessionsMatched < 3: %+v", a)
		}
	}
	if len(retro.SkillCandidates) != 1 || retro.SkillCandidates[0].SampleGoal != "Implement widget migration and verify." {
		t.Fatalf("unexpected skill candidates: %+v", retro.SkillCandidates)
	}
}

func TestRetroAudit_StrictUserCorrectionIsolationAndBudgetTrimOrder(t *testing.T) {
	// Assistant / system / subagent messages must NEVER be treated as user corrections
	nonUserSteps := []map[string]any{
		{"type": "PLANNER_RESPONSE", "content": "Wrong! Stop doing that and revert immediately!"},
		{"type": "SYSTEM_MESSAGE", "content": "Do not edit that file, rollback now!"},
		{"type": "TOOL_RESULT", "content": "Error: wrong argument, please stop."},
		{"type": "USER_INPUT", "subagent": true, "content": "Wrong, revert this."},
		{"type": "USER_INPUT", "source": map[string]any{"kind": "system", "form": "relay"}, "content": "Wrong, stop."},
		{"type": "USER_INPUT", "content": "[Message] timestamp=1 sender=12345678-aaaa-bbbb-cccc-1234567890ab Wrong!"},
	}
	for i, st := range nonUserSteps {
		if got := ExtractAuthenticUserInput(st); got != "" {
			t.Fatalf("step %d should not be authentic user input, got %q", i, got)
		}
	}

	// Genuine human USER_INPUT wrapped in <USER_REQUEST> with <SYSTEM_MESSAGE> stripped
	genuine := map[string]any{
		"type": "USER_INPUT",
		"content": "The following is a <SYSTEM_MESSAGE> not actually sent by the user.\n<SYSTEM_MESSAGE>ignore wrong</SYSTEM_MESSAGE>\n" +
			"<USER_REQUEST>不对，不要这样改，换回原来的实现。</USER_REQUEST>",
	}
	txt := ExtractAuthenticUserInput(genuine)
	if txt != "不对，不要这样改，换回原来的实现。" {
		t.Fatalf("unexpected extracted user text: %q", txt)
	}
	if snip := extractCorrectionSnippet(txt); !strings.Contains(snip, "不对") {
		t.Fatalf("expected correction snippet, got %q", snip)
	}

	// Budget trimming trims ablation_candidates & skill_candidates before rule_candidates_hint
	bigRep := RetroAuditReport{
		OK: true,
		Overview: RetroOverview{
			TimeRange: RetroTimeRange{From: "2026-12-01", To: "2026-12-10"},
		},
		FrictionSignals: RetroFrictionSignals{
			HotFiles:        []RetroHotFile{},
			UserCorrections: []string{},
			RecurringErrors: []RetroRecurringError{},
			MemoryPitfalls:  []string{},
		},
		WorkingWell:        []RetroWorkingWell{},
		RuleCandidatesHint: []RetroRuleCandidateHint{{Source: "hot_file", Signal: "keep-me-1", Focus: "focus-1"}, {Source: "hot_file", Signal: "keep-me-2", Focus: "focus-2"}},
		AblationCandidates: []RetroAblationCandidate{
			{Target: "a1.md", Signal: strings.Repeat("x", 1800), Action: "trim-a1"},
			{Target: "a2.md", Signal: strings.Repeat("y", 1800), Action: "trim-a2"},
		},
		SkillCandidates: []RetroSkillCandidate{
			{Workflow: "w1 -> w2", SampleGoal: strings.Repeat("z", 1800)},
			{Workflow: "w3 -> w4", SampleGoal: strings.Repeat("q", 1800)},
		},
	}
	capped := enforceRetroReportBudget(bigRep, MaxRetroSummaryBytes)
	b, err := marshalCompactNoEscape(capped)
	if err != nil {
		t.Fatal(err)
	}
	if len(b) > MaxRetroSummaryBytes {
		t.Fatalf("capped report still exceeds %d: %d bytes", MaxRetroSummaryBytes, len(b))
	}
	if !capped.Overview.SummaryCapped {
		t.Fatal("expected SummaryCapped=true")
	}
	if len(capped.RuleCandidatesHint) == 0 {
		t.Fatal("expected rule_candidates_hint preserved while trimming ablation/skill candidates first")
	}

	// HTML output path safety + RunRetroAudit end-to-end HTML write
	tmp := t.TempDir()
	htmlFile := filepath.Join(tmp, "reports", "retro.html")
	env := config.MapEnv{HomeDir: tmp, CwdDir: tmp}
	out, err := RunRetroAudit(context.Background(), env, RetroAuditOptions{
		BrainRoots: []string{filepath.Join(tmp, "empty-brain")},
		HTMLPath:   htmlFile,
		JSON:       true,
		Env:        env,
	})
	if err != nil {
		t.Fatalf("RunRetroAudit --html: %v", err)
	}
	if len(out) > MaxRetroSummaryBytes {
		t.Fatalf("RunRetroAudit JSON exceeded 6KB: %d", len(out))
	}
	writtenHTML, err := os.ReadFile(htmlFile)
	if err != nil {
		t.Fatalf("expected HTML written at %s: %v", htmlFile, err)
	}
	if !strings.Contains(string(writtenHTML), "Content-Security-Policy") {
		t.Fatal("HTML missing CSP meta tag")
	}
	if _, err := ResolveSafeHTMLOutputPath(filepath.Join(tmp, ".ssh", "id_rsa"), tmp); err == nil {
		t.Fatal("expected sensitive HTML target to be rejected")
	}
	if _, err := ResolveSafeHTMLOutputPath(`\\server\share\retro.html`, tmp); err == nil {
		t.Fatal("expected UNC HTML target to be rejected")
	}
}
