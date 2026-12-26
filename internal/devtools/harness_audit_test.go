package devtools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agy-dart/internal/config"
)

func TestHarnessAuditHA1_DetectsAllWeakModelFamilies(t *testing.T) {
	doc := strings.Join([]string{
		"# Legacy Prompt Rules",
		"",
		"IMPORTANT: Always be extra careful when formatting prose.",
		"CRITICAL: You MUST NEVER ignore this styling note.",
		"ALWAYS pay very close attention and 务必注意 格外小心 绝对禁止 任何草率写法。",
		"",
		"After finishing, always double-check and verify your work carefully.",
		"写完后再检查一遍，反复确认没问题。",
		"",
		"You must delegate every research lookup to a specialist subagent.",
		"",
		"1. Open the repo.",
		"2. Inspect folder names.",
		"3. Read package file.",
		"4. Draft outline notes.",
		"5. Pick variable style.",
		"6. Write draft response.",
		"7. Polish wording.",
		"",
		"Never add code comments in your changes.",
		"Always add detailed comments and thorough docstrings to every function.",
	}, "\n")

	res := AuditMarkdownDocument(doc, HarnessDocMeta{Kind: "rule", DisplayPath: "AGENTS.md", Scope: "workspace"})
	codes := make(map[string]HarnessFinding)
	for _, f := range res.Findings {
		codes[f.Code] = f
	}

	for _, want := range []string{
		"booster_word_density",
		"ungrounded_verification_ritual",
		"forced_subagent_handoff",
		"over_prescriptive_micro_steps",
		"conflicting_directives_hint",
	} {
		if _, ok := codes[want]; !ok {
			t.Fatalf("expected finding %q, got %+v", want, res.Findings)
		}
	}

	// Per-step reviewer escalates to HIGH severity
	perStepDoc := "# Strict Loop\nYou must review every tool call with a dedicated reviewer before continuing.\n"
	perStepRes := AuditMarkdownDocument(perStepDoc, HarnessDocMeta{Kind: "rule", DisplayPath: "CLAUDE.md"})
	var foundHigh bool
	for _, f := range perStepRes.Findings {
		if f.Code == "forced_subagent_handoff" && f.Severity == "high" {
			foundHigh = true
		}
	}
	if !foundHigh {
		t.Fatalf("expected HIGH forced_subagent_handoff, got %+v", perStepRes.Findings)
	}

	// Single-clause inline arrow pipeline triggers over_prescriptive_micro_steps
	pipeDoc := "Workflow: scan -> pick -> test -> migrate -> delete -> lint -> commit.\n"
	pipeRes := AuditMarkdownDocument(pipeDoc, HarnessDocMeta{Kind: "rule", DisplayPath: "AGENTS.md"})
	var foundPipe bool
	for _, f := range pipeRes.Findings {
		if f.Code == "over_prescriptive_micro_steps" {
			foundPipe = true
		}
	}
	if !foundPipe {
		t.Fatalf("expected over_prescriptive_micro_steps for arrow pipeline, got %+v", pipeRes.Findings)
	}
}

func TestHarnessAuditHA2_HardContractsAndCleanDocZeroFalsePositives(t *testing.T) {
	cleanDoc := strings.Join([]string{
		"---",
		"name: clean-skill",
		"description: Clean grounded skill",
		"---",
		"# Clean Engineering Rules",
		"",
		"IMPORTANT: NEVER expose secrets, API keys, tokens, or credentials; MUST redact PII and enforce SSRF/XSS/ReDoS safety.",
		"CRITICAL: STRICTLY output valid NDJSON within <= 8800 UTF-8 bytes and ONLY use 'Source Han Sans CN', sans-serif font-family.",
		"严禁强制推送 (--force) 或破坏性删除，必须遵守只读沙盒与配额红线。",
		"",
		"Verify your work by running `npm test` and `npm run verify:pkg` before finishing.",
		"完成后通过 `node scripts/audit.mjs --verify` 核对输出。",
		"",
		"Optional: only when stuck after repeated failures, delegate to a read-only subagent and do not re-check verified evidence.",
		"",
		"Routing: small files -> read; live code -> batch_search; docs -> ctx_index; logs -> ctx_execute; git -> diff; tests -> run_checks.",
		"",
		"小改用 1~3 句直接回答；复杂多文件排错才详细展开。",
		"",
		"```markdown",
		"IMPORTANT: CRITICAL MUST NEVER ALWAYS be extra careful.",
		"Double-check everything again and review every tool call!",
		"Never add code comments.",
		"Always add detailed comments.",
		"```",
	}, "\n")

	stripped := StripFencedCodePreserveLines(cleanDoc)
	if len(stripped) != len(strings.Split(cleanDoc, "\n")) {
		t.Fatalf("expected line count %d, got %d", len(strings.Split(cleanDoc, "\n")), len(stripped))
	}

	res := AuditMarkdownDocument(cleanDoc, HarnessDocMeta{
		Kind:          "skill",
		DisplayPath:   "skills/clean/SKILL.md",
		HasReferences: true,
	})
	if len(res.Findings) != 0 {
		t.Fatalf("expected 0 false positives, got: %+v", res.Findings)
	}
	if res.Stats.HardContractExcludedLines != 3 || res.Stats.NonContractBoosterHits != 0 {
		t.Fatalf("unexpected booster stats: %+v", res.Stats)
	}
}

func TestHarnessAuditHA3_HookScriptPriorityAndAntiRecheckGuard(t *testing.T) {
	hookNoGuard := `
export function run() {
  return {
    systemMessage: "Call invoke_subagent once with TypeName='research' to inspect files."
  };
}
`
	r1 := AuditHookScript(hookNoGuard, HarnessHookMeta{DisplayPath: "hooks/lib/detector.mjs"})
	if len(r1.Findings) != 1 || r1.Findings[0].Severity != "info" || r1.Findings[0].Code != "forced_subagent_handoff" {
		t.Fatalf("unexpected r1 findings: %+v", r1.Findings)
	}

	hookWithGuard := `
export function run() {
  return {
    systemMessage: "Call invoke_subagent once with TypeName='research'. Trust verified evidence and do not re-check already inspected files."
  };
}
`
	r2 := AuditHookScript(hookWithGuard, HarnessHookMeta{DisplayPath: "hooks/lib/detector.mjs"})
	if len(r2.Findings) != 0 {
		t.Fatalf("expected 0 findings with anti-recheck guard, got %+v", r2.Findings)
	}

	hookBoth := `
export function run() {
  const a = "Call invoke_subagent once with TypeName='research'.";
  const b = "You must review every tool call using a separate reviewer model.";
  return { a, b };
}
`
	r3 := AuditHookScript(hookBoth, HarnessHookMeta{DisplayPath: "hooks/lib/both.mjs"})
	if len(r3.Findings) != 1 || r3.Findings[0].Severity != "high" {
		t.Fatalf("expected single high finding, got %+v", r3.Findings)
	}
}

func TestHarnessAuditHA4_CrossRuleConflictsBloatRedactionCapAndReadOnly(t *testing.T) {
	tmp := t.TempDir()
	fakeKey := "sk-ant-api03-DDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDD"
	fakeGh := "ghp_1234567890abcdef1234567890abcdef1234"

	if err := os.MkdirAll(filepath.Join(tmp, ".gemini", "rules"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(tmp, "skills", "bloated"), 0o755); err != nil {
		t.Fatal(err)
	}

	ruleA := "# Workspace Rules\nNever add code comments in any file.\nDouble-check everything carefully (" + fakeKey + ").\n"
	ruleB := "# Extra Rule\nAlways add detailed comments and thorough docstrings (" + fakeGh + ").\n"
	var bloatLines []string
	for i := 0; i < 260; i++ {
		bloatLines = append(bloatLines, "- Routine guideline item: explain structure clearly with examples and notes.")
	}
	skillText := "---\nname: bloated\ndescription: Oversized monolithic skill\n---\n# Bloated Skill\n\n" + strings.Join(bloatLines, "\n") + "\n"

	ruleAPath := filepath.Join(tmp, "AGENTS.md")
	ruleBPath := filepath.Join(tmp, ".gemini", "rules", "extra.md")
	skillPath := filepath.Join(tmp, "skills", "bloated", "SKILL.md")

	if err := os.WriteFile(ruleAPath, []byte(ruleA), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ruleBPath, []byte(ruleB), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(skillPath, []byte(skillText), 0o644); err != nil {
		t.Fatal(err)
	}

	env := config.MapEnv{HomeDir: tmp, CwdDir: tmp}
	rep := AuditHarness(HarnessAuditOptions{Workspace: tmp, WorkspaceOnly: true, Env: env})
	if !rep.OK {
		t.Fatal("expected rep.OK=true")
	}
	if rep.Summary.RulesScanned != 2 || rep.Summary.SkillsScanned != 1 {
		t.Fatalf("unexpected scan counts: %+v", rep.Summary)
	}
	if rep.GoldilocksNote != GoldilocksCaveat {
		t.Fatalf("goldilocksNote mismatch: %q", rep.GoldilocksNote)
	}
	if rep.Score >= 100 {
		t.Fatalf("expected score < 100, got %d", rep.Score)
	}

	codes := make(map[string]bool)
	for _, f := range rep.Findings {
		codes[f.Code] = true
	}
	for _, want := range []string{"conflicting_directives_hint", "ungrounded_verification_ritual", "bloat_slim_candidate"} {
		if !codes[want] {
			t.Fatalf("missing finding code %q in %+v", want, rep.Findings)
		}
	}

	jsonBytes, err := json.Marshal(rep)
	if err != nil {
		t.Fatal(err)
	}
	jsonOut := string(jsonBytes)
	mdOut := FormatHarnessAuditMarkdown(rep, 1500)

	for _, secret := range []string{fakeKey, fakeGh} {
		if strings.Contains(jsonOut, secret) {
			t.Fatalf("JSON leaked secret %q", secret)
		}
		if strings.Contains(mdOut, secret) {
			t.Fatalf("Markdown leaked secret %q", secret)
		}
	}
	if len(mdOut) > 1500 {
		t.Fatalf("Markdown exceeded cap 1500: got %d bytes", len(mdOut))
	}
	if !strings.Contains(mdOut, "Goldilocks Caveat") {
		t.Fatalf("Markdown dropped Goldilocks Caveat under trimming:\n%s", mdOut)
	}

	// Verify read-only guarantee
	for p, want := range map[string]string{ruleAPath: ruleA, ruleBPath: ruleB, skillPath: skillText} {
		got, err := os.ReadFile(p)
		if err != nil || string(got) != want {
			t.Fatalf("file %s modified unexpectedly", p)
		}
	}
}

func TestHarnessAuditHA7_RegressionHardening(t *testing.T) {
	// 1. Inline triple backticks on one line must NOT swallow subsequent lines
	inlineFenceDoc := strings.Join([]string{
		"# Inline Backtick Regression",
		"```inline-code``` is fine here.",
		"IMPORTANT: Always be extra careful when saving tokens.",
		"CRITICAL: MUST NEVER waste tokens or ALWAYS pay very close attention.",
		"Always double-check everything again.",
	}, "\n")
	stripped := StripFencedCodePreserveLines(inlineFenceDoc)
	if !strings.Contains(stripped[2], "IMPORTANT") {
		t.Fatalf("inline triple-backtick line swallowed next line: %+v", stripped)
	}
	inlineRes := AuditMarkdownDocument(inlineFenceDoc, HarnessDocMeta{Kind: "rule", DisplayPath: "AGENTS.md"})
	inlineCodes := make(map[string]bool)
	for _, f := range inlineRes.Findings {
		inlineCodes[f.Code] = true
	}
	if !inlineCodes["booster_word_density"] || !inlineCodes["ungrounded_verification_ritual"] {
		t.Fatalf("expected booster_word_density + ungrounded_verification_ritual, got %+v", inlineRes.Findings)
	}

	// 2. Numbered list under non-procedural Invariants heading + negated delegation/per-step phrases -> 0 false positives
	invariantDoc := strings.Join([]string{
		"## Hard Invariants",
		"1. Zero runtime dependencies.",
		"2. MIT clean-room code.",
		"3. Fail-open hook execution.",
		"4. Deterministic JSON output.",
		"5. Strict UTF-8 truncation.",
		"6. Cross-platform path handling.",
		"7. Read-only audit scripts.",
		"8. Bounded memory footprint.",
		"",
		"Do not review every tool call; avoid mandatory subagent handoffs and 不要每次派发子代理。",
	}, "\n")
	invRes := AuditMarkdownDocument(invariantDoc, HarnessDocMeta{Kind: "rule", DisplayPath: "AGENTS.md"})
	if len(invRes.Findings) != 0 {
		t.Fatalf("expected 0 false positives on invariants & negated handoff, got %+v", invRes.Findings)
	}

	// 3. AuditHookScript reports multiple imperative sites and skips *_RE regex constants
	multiHook := strings.Join([]string{
		`const TEST_RE = /call invoke_subagent/i; // "quoted" comment`,
		`const m1 = "Call invoke_subagent once with TypeName='research'.";`,
		`const m2 = "Call invoke_subagent once with TypeName='DeepCoder'.";`,
	}, "\n")
	hookRes := AuditHookScript(multiHook, HarnessHookMeta{DisplayPath: "hooks/lib/multi.mjs"})
	if len(hookRes.Findings) != 1 || len(hookRes.Findings[0].Samples) != 2 || !strings.Contains(hookRes.Findings[0].Message, "+1 more site(s)") {
		t.Fatalf("unexpected multiHook result: %+v", hookRes.Findings)
	}

	// 4. Path traversal in workspace hooks.json must NOT read scripts outside workspace root
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "outside.mjs"), []byte(`export const bad = "You must review every tool call using a reviewer.";`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "hooks.json"), []byte(`{"PreInvocation":[{"command":"node ../outside.mjs"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	secRep := AuditHarness(HarnessAuditOptions{
		Workspace:     ws,
		WorkspaceOnly: true,
		Env:           config.MapEnv{HomeDir: tmp, CwdDir: ws},
	})
	if secRep.Summary.HooksScanned != 0 || len(secRep.Findings) != 0 {
		t.Fatalf("hooks.json traversal outside workspace should be ignored: %+v", secRep)
	}

	// 5. Binary file (NUL byte) skipped cleanly and RunHarnessAudit JSON returns valid JSON
	if err := os.WriteFile(filepath.Join(ws, "AGENTS.md"), []byte("binary\x00content IMPORTANT CRITICAL MUST NEVER ALWAYS"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := RunHarnessAudit(context.Background(), config.MapEnv{HomeDir: tmp, CwdDir: ws}, HarnessAuditOptions{
		Workspace:     ws,
		WorkspaceOnly: true,
		JSON:          true,
	})
	if err != nil {
		t.Fatalf("RunHarnessAudit: %v", err)
	}
	var parsed HarnessAuditReport
	if err := json.Unmarshal([]byte(out), &parsed); err != nil {
		t.Fatalf("unmarshal RunHarnessAudit JSON: %v", err)
	}
	if parsed.Summary.RulesScanned != 0 {
		t.Fatalf("expected binary AGENTS.md to be skipped, got rulesScanned=%d", parsed.Summary.RulesScanned)
	}
}
