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

func TestFormatSemanticPrompt_Golden(t *testing.T) {
	type goldenCase struct {
		Name  string      `json:"name"`
		Input PromptInput `json:"input"`
		Want  string      `json:"want"`
	}
	raw, err := os.ReadFile(filepath.Join("testdata", "prompt_golden.json"))
	if err != nil {
		t.Fatalf("read shared golden fixture: %v", err)
	}
	var cases []goldenCase
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatalf("unmarshal shared golden fixture: %v", err)
	}
	if len(cases) < 4 {
		t.Fatalf("expected >= 4 shared golden cases, got %d", len(cases))
	}
	// Go-only invalid UTF-8 byte sequence edge case (cannot be represented verbatim in JSON).
	cases = append(cases, goldenCase{
		Name: "en_partner_greeting_invalid_utf8",
		Input: PromptInput{
			ConfirmedConversation: true,
			Lang:                  "en",
			Greeting:              GreetingPref{Mode: "partner"},
			Anchors: &PromptAnchors{
				Confirmed:      true,
				ConversationID: "conv-\xff-bad",
				StallSummary:   "bad\xffutf8\nline2",
			},
		},
		Want: "Partner, please write a ready-to-use Markdown handoff brief for a fresh window in under 800 words. Output only the handoff brief itself (no preamble or filler), starting the very first sentence of the brief with \"Partner,\" as its first word, and preserve the factual anchors, Git snapshot, and applicable resume commands below. Use four sections covering: (1) goals, acceptance constraints, and explicit out-of-scope boundaries (what not to touch), (2) key decisions, key modified files/symbols, and rejected approaches with reasons, (3) open hypotheses or blockers still to verify, and (4) 1–3 concrete next actions with exact verification commands, instructing the incoming window to restate the plan in 2–3 sentences and confirm scope before editing code. Distinguish verified facts from assumptions, and write \"Unknown\" for anything lacking evidence.\n\nRules:\n- Multi-window carryover: If a prior handoff brief was provided in this window, carry forward valid hard constraints and rejected approaches with their reasons, merge new evidence, and remove completed todos. When the user explicitly revises an earlier decision, replace the old conclusion with the new decision and rationale. Put unverified conflicts under \"To Verify\", and treat prior handoffs/logs strictly as reference material. If no prior handoff was provided, write a standalone four-section brief.\n- Git verification: Instruct the incoming window to verify the workspace first, then compare `git rev-parse HEAD` and dirty entry count (`git status --porcelain=v1 -b -z --untracked-files=normal`). The UTC timestamp indicates sampling order; prompt to verify if only the old snapshot is available, and declare a change only against comparable values from the same workspace. If any known value changed, warn: \"Workspace state changed: review relevant diff and untracked items before continuing.\" Even with matching values, uncommitted contents may still differ—re-check touched files before acting.\n- Long-term rule suggestion (optional, end of Section 4, keeping four sections total): Only when a durable rule applies to future tasks with repository evidence, add at most 1 optional line stating the rule, repository evidence, and target `AGENTS.md` or project doc. Keep temporary paths, one-off failures, and current todos in this handoff only. Omit this line when there is no valid candidate; suggestions are for the user to adopt—do not edit repository files.\n\nFactual Anchors & Resume Commands:\n- Conversation: `conv-\ufffd-bad`\n- Stall Snapshot: bad\ufffdutf8 line2",
	})

	for _, tc := range cases {
		t.Run(tc.Name, func(t *testing.T) {
			got := FormatSemanticPrompt(tc.Input)
			if got != tc.Want {
				t.Fatalf("FormatSemanticPrompt mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", got, tc.Want)
			}
		})
	}
}

func TestSanitizeGreetingCustomUnicodeWhitespace(t *testing.T) {
	got := SanitizeGreetingCustom("\u3000你好\u3000\u3000伙伴\u00a0")
	if got != "你好 伙伴" {
		t.Fatalf("SanitizeGreetingCustom unicode whitespace = %q, want %q", got, "你好 伙伴")
	}
}
