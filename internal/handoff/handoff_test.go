package handoff

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"agy-dart/internal/identity"
	"agy-dart/internal/pathutil"
	"agy-dart/internal/store"
)

func runGitTestCmd(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
	}
}

func TestBuildBrief_GitStoreRedactionAndCap(t *testing.T) {
	dir := t.TempDir()
	runGitTestCmd(t, dir, "init", "-b", "feat/handoff-test")
	runGitTestCmd(t, dir, "config", "user.email", "test@example.com")
	runGitTestCmd(t, dir, "config", "user.name", "Test User")

	mainFile := filepath.Join(dir, "main.go")
	if err := os.WriteFile(mainFile, []byte("package main\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTestCmd(t, dir, "add", "main.go")
	runGitTestCmd(t, dir, "commit", "-m", "init")

	if err := os.WriteFile(mainFile, []byte("package main\nfunc main() {\n\tprintln(\"hi\")\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	dbPath := pathutil.Abs(filepath.Join(dir, "context.db"))
	db, err := store.Open(dbPath, store.CreateIfMissing, store.ServerProfile)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer db.Close()

	sess := identity.SessionID("sess-w2-1")
	if _, err := db.RecordModifiedFile(sess, []string{"main.go", "internal/handoff/handoff.go"}, dir, "edit_file"); err != nil {
		t.Fatalf("RecordModifiedFile: %v", err)
	}
	failExit := 1
	passed := false
	secretToken := "sk-ant-api03-abcdefghijklmnopqrstuvwxyz123456"
	if _, err := db.RecordVerification(sess, store.Verification{
		Kind:     "test",
		Command:  "go test ./...",
		ExitCode: &failExit,
		Passed:   &passed,
		Summary:  "failed with token " + secretToken,
		Worktree: dir,
	}); err != nil {
		t.Fatalf("RecordVerification: %v", err)
	}
	if _, err := db.IndexContent(store.IndexInput{
		SessionID: sess,
		Worktree:  dir,
		Kind:      "doc",
		Label:     "handoff-spec.md",
		Content:   "# Handoff Spec\n\nDetailed specification content for FTS5 indexing.",
	}); err != nil {
		t.Fatalf("IndexContent: %v", err)
	}

	txPath := filepath.Join(dir, "transcript.jsonl")
	txLines := []string{
		`{"type":"USER_INPUT","content":"Constraints:\n- Do not touch go.mod\n- 禁止推送到 main 分支","created_at":"2026-12-09T01:00:00Z"}`,
		`{"type":"USER_INPUT","content":"1. Never skip tests 2) Avoid regex backtracking in ` + "`handoff.go`" + `","created_at":"2026-12-09T01:05:00Z"}`,
	}
	if err := os.WriteFile(txPath, []byte(strings.Join(txLines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	brief := BuildBrief(context.Background(), db.Q, BriefOptions{
		SessionID:      sess,
		Workspace:      dir,
		TranscriptPath: pathutil.Abs(txPath),
		StallContext: &StallContext{
			Severity:          "stalled",
			Phase:             "running_tool",
			Subphase:          "go test",
			SilentSec:         125,
			ThresholdSec:      90,
			ContextTokens:     42000,
			Model:             "gemini-4-hydrogen",
			CauseID:           "tool_hang",
			CauseLabel:        "Subprocess waiting on stdin",
			ActiveTool:        "run_command",
			ActiveToolSummary: "go test ./...",
			LastUserInput:     "Please finish the handoff package",
			Tips:              []string{"Check child process stdin", "Use ctx_search for logs"},
		},
		OpenTasks: []string{"Run go vet", "Verify golden parity"},
		MaxBytes:  DefaultMaxBytes,
	})

	if brief.Branch != "feat/handoff-test" {
		t.Fatalf("Branch = %q, want feat/handoff-test", brief.Branch)
	}
	if !strings.Contains(brief.GitDiffStat, "main.go") {
		t.Fatalf("GitDiffStat missing main.go: %q", brief.GitDiffStat)
	}
	if brief.Checkpoint.ModifiedFileCount != 2 {
		t.Fatalf("ModifiedFileCount = %d, want 2", brief.Checkpoint.ModifiedFileCount)
	}
	if len(brief.RecentSources) != 1 || brief.RecentSources[0].Label != "handoff-spec.md" {
		t.Fatalf("RecentSources = %+v", brief.RecentSources)
	}
	if len(brief.UserConstraints) < 3 {
		t.Fatalf("expected >= 3 UserConstraints, got %v", brief.UserConstraints)
	}
	if brief.RedactedSecrets == 0 {
		t.Fatalf("expected RedactedSecrets > 0")
	}
	if strings.Contains(brief.Markdown, secretToken) || strings.Contains(brief.Summary, secretToken) {
		t.Fatalf("secret leaked into brief output")
	}
	if !strings.Contains(brief.Markdown, "## Stall Rescue Snapshot") {
		t.Fatalf("missing Stall Rescue Snapshot section")
	}
	if !strings.Contains(brief.Markdown, "## Git Diff Stat") {
		t.Fatalf("missing Git Diff Stat section")
	}
	if !strings.Contains(brief.Markdown, "## Indexed FTS5 Handles") {
		t.Fatalf("missing Indexed FTS5 Handles section")
	}

	capped := BuildBrief(context.Background(), db.Q, BriefOptions{
		SessionID:      sess,
		Workspace:      dir,
		TranscriptPath: pathutil.Abs(txPath),
		MaxBytes:       450,
	})
	if !capped.Truncated {
		t.Fatalf("expected Truncated = true for 450B budget")
	}
	if len(capped.Markdown) > 450 {
		t.Fatalf("Markdown byte length = %d, exceeds 450", len(capped.Markdown))
	}
	if !utf8.ValidString(capped.Markdown) {
		t.Fatalf("capped Markdown is not valid UTF-8")
	}
	if hasUnclosedFence(capped.Markdown) {
		t.Fatalf("capped Markdown has unclosed code fence:\n%s", capped.Markdown)
	}
}

func TestBuildBrief_NonGitFailOpen(t *testing.T) {
	dir := t.TempDir()
	b := BuildBrief(context.Background(), store.Q{}, BriefOptions{
		SessionID: "s-nogit",
		Workspace: dir,
	})
	if b.Branch != "" || b.GitDiffStat != "" {
		t.Fatalf("expected empty git fields for non-git dir, got branch=%q diff=%q", b.Branch, b.GitDiffStat)
	}
	if !strings.Contains(b.Markdown, "# agy-dart Handoff Brief") {
		t.Fatalf("unexpected markdown: %q", b.Markdown)
	}
	if !strings.Contains(b.Markdown, "## Next Step") {
		t.Fatalf("missing Next Step section")
	}
}

func TestExtractUserConstraints_MultiBacktickAndMixedBullets(t *testing.T) {
	texts := []string{
		"Use ``do not touch `go.mod` `` as an example string.",
		"Rules:\n- Do not modify `arch_test.go`\n* 禁止使用 `--no-verify`",
		"1. Never commit secrets 2) Avoid `exec.Command` directly",
		"```go\n// Do not extract from code fence\n```",
	}
	got := ExtractUserConstraints(texts)
	joined := strings.Join(got, "\n")

	if strings.Contains(joined, "example string only") {
		t.Fatalf("backtick-masked example should not be extracted as constraint: %v", got)
	}
	if strings.Contains(joined, "code fence") {
		t.Fatalf("fenced code block should not be extracted: %v", got)
	}
	for _, want := range []string{"arch_test.go", "--no-verify", "Never commit secrets", "exec.Command"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing expected constraint %q in %v", want, got)
		}
	}

	huge := strings.Repeat("`a` ", 4000) + "Do not break linear time."
	start := time.Now()
	_ = ExtractUserConstraints([]string{huge})
	if elapsed := time.Since(start); elapsed > 200*time.Millisecond {
		t.Fatalf("ExtractUserConstraints took too long (%v) on large input", elapsed)
	}
}

func intPtr(v int) *int    { return &v }
func boolPtr(v bool) *bool { return &v }

func TestFormatSemanticPrompt_GoldenParityWithJS(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not installed; skipping golden parity test")
	}
	jsPath, err := filepath.Abs(filepath.Join("..", "..", "sidecars", "dashboard", "ui", "handoff-prompt.js"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(jsPath); err != nil {
		t.Fatalf("handoff-prompt.js not found at %s: %v", jsPath, err)
	}

	cases := []struct {
		name  string
		input PromptInput
	}{
		{
			name: "unconfirmed_returns_empty",
			input: PromptInput{
				ConfirmedConversation: false,
				Lang:                  "en",
				Anchors:               &PromptAnchors{Confirmed: true, ConversationID: "conv-1"},
			},
		},
		{
			name: "en_full_baby_greeting",
			input: PromptInput{
				ConfirmedConversation: true,
				Lang:                  "en",
				Greeting:              GreetingPref{Mode: "baby"},
				Anchors: &PromptAnchors{
					Confirmed:         true,
					ConversationID:    "conv-abc-123",
					SessionID:         "sess-xyz-999",
					Workspace:         "D:/Claude/oranpeel-skills/projects/agy-dart",
					Branch:            "swarm/w2-handoff",
					SampledAt:         "2026-12-09T07:00:00Z",
					GitHeadStatus:     "commit",
					GitHead:           "deadbeef1234",
					GitDirtyEntries:   intPtr(3),
					Artifacts:         []PromptArtifact{{Name: "design.md", Path: "docs/design.md"}},
					NextTasks:         []string{"Run go vet", "Commit ```code``` cleanly"},
					ModifiedFiles:     []string{"internal/handoff/handoff.go", "internal/handoff/prompt.go"},
					ModifiedFileCount: intPtr(5),
					FailingChecks: []PromptCheck{
						{Kind: "test", Command: "go test ./...", FirstErrorLine: "FAIL internal/handoff", SourceID: "src-1"},
					},
					PassingChecks: []PromptCheck{
						{Kind: "build", Command: "go build ./...", Summary: "ok", SourceID: "src-2"},
					},
					RecentSources:     []PromptSource{{ID: "src-1", Label: "test output"}},
					StallSummary:      "silent 120s in run_command",
					ResumeSameWindow:  "ctx_resume(sessionId='sess-xyz-999')",
					ResumeCrossWindow: "agy-dart resume sess-xyz-999",
				},
			},
		},
		{
			name: "zh_custom_greeting_redaction_and_unborn",
			input: PromptInput{
				ConfirmedConversation:  true,
				SecretRedactionEnabled: boolPtr(true),
				Lang:                   "zh",
				Greeting:               GreetingPref{Mode: "custom", Custom: "「你好，我的超长自定义称呼测试超过二十四个字符会被截断！」"},
				Anchors: &PromptAnchors{
					Confirmed:       true,
					ConversationID:  "conv-sk-ant-1234567890123456789012345",
					SessionID:       "conv-sk-ant-1234567890123456789012345",
					Workspace:       "/tmp/repo",
					Branch:          "main",
					SampledAt:       "2026-12-09T07:00:00Z",
					GitHeadStatus:   "unborn",
					GitDirtyEntries: intPtr(0),
					PassingChecks: []PromptCheck{
						{Kind: "test", Command: "TOKEN=ghp_123456789012345678901234567890123456", Summary: "ok"},
					},
					ResumeCrossWindow: "resume ghp_123456789012345678901234567890123456",
				},
			},
		},
		{
			name: "none_greeting_wingman_and_partner",
			input: PromptInput{
				ConfirmedConversation: true,
				Lang:                  "zh",
				Greeting:              GreetingPref{Mode: "none"},
				Anchors: &PromptAnchors{
					Confirmed:      true,
					ConversationID: "conv-none",
				},
			},
		},
		{
			name: "en_partner_greeting_invalid_utf8",
			input: PromptInput{
				ConfirmedConversation: true,
				Lang:                  "en",
				Greeting:              GreetingPref{Mode: "partner"},
				Anchors: &PromptAnchors{
					Confirmed:      true,
					ConversationID: "conv-\xff-bad",
					StallSummary:   "bad\xffutf8\nline2",
				},
			},
		},
	}

	type jsCase struct {
		Name         string         `json:"name"`
		Snapshot     map[string]any `json:"snapshot"`
		Lang         string         `json:"lang"`
		GreetingPref map[string]any `json:"greetingPref"`
	}
	payload := make([]jsCase, 0, len(cases))
	for _, tc := range cases {
		var snap map[string]any
		raw, err := json.Marshal(tc.input)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, &snap); err != nil {
			t.Fatal(err)
		}
		payload = append(payload, jsCase{
			Name:     tc.name,
			Snapshot: snap,
			Lang:     tc.input.Lang,
			GreetingPref: map[string]any{
				"mode":   tc.input.Greeting.Mode,
				"custom": tc.input.Greeting.Custom,
			},
		})
	}
	payloadJSON, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}

	nodeScript := `
const mod = require(process.argv[1]);
const api = mod && typeof mod.formatSemanticHandoffPrompt === 'function'
  ? mod
  : globalThis.__AGY_DART_HANDOFF_PROMPT__;
const cases = JSON.parse(process.argv[2]);
const out = {};
for (const c of cases) {
  out[c.name] = api.formatSemanticHandoffPrompt(c.snapshot, c.lang, c.greetingPref);
}
process.stdout.write(JSON.stringify(out));
`
	cmd := exec.Command("node", "-e", nodeScript, jsPath, string(payloadJSON))
	outBytes, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("node golden runner failed: %v\n%s", err, string(outBytes))
	}

	var jsOut map[string]string
	if err := json.Unmarshal(outBytes, &jsOut); err != nil {
		t.Fatalf("unmarshal node output: %v\nraw=%s", err, string(outBytes))
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := FormatSemanticPrompt(tc.input)
			want, ok := jsOut[tc.name]
			if !ok {
				t.Fatalf("missing JS output for case %s", tc.name)
			}
			if got != want {
				t.Fatalf("FormatSemanticPrompt mismatch with JS:\n--- GOT ---\n%s\n--- WANT ---\n%s", got, want)
			}
		})
	}
}
