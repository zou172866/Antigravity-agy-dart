import test from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { spawnSync } from "node:child_process";
import { fileURLToPath } from "node:url";

import {
  GOLDILOCKS_CAVEAT,
  auditHarness,
  auditHookScript,
  auditMarkdownDocument,
  formatHarnessAuditMarkdown,
  parseCliArgs,
  stripFencedCodePreserveLines
} from "../scripts/harness-audit.mjs";
import {
  auditRetro,
  formatRetroMarkdown,
  renderRetroHtml
} from "../scripts/retro-audit.mjs";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const ROOT = path.resolve(__dirname, "..");

function makeTmpDir(prefix = "agy-harness-audit-") {
  return fs.mkdtempSync(path.join(os.tmpdir(), prefix));
}

function rmSafe(dir) {
  try {
    fs.rmSync(dir, { recursive: true, force: true });
  } catch {}
}

function writeTranscript(brainRoot, convId, steps, mtimeMs = Date.now()) {
  const dir = path.join(brainRoot, convId, ".system_generated", "logs");
  fs.mkdirSync(dir, { recursive: true });
  const file = path.join(dir, "transcript.jsonl");
  fs.writeFileSync(file, steps.map((s) => JSON.stringify(s)).join("\n") + "\n", "utf8");
  const sec = mtimeMs / 1000;
  fs.utimesSync(file, sec, sec);
  return file;
}

test("v1.21.18-HA-1: auditMarkdownDocument detects all 5 weak-model anti-pattern families accurately", () => {
  const doc = [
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
    "Always add detailed comments and thorough docstrings to every function."
  ].join("\n");

  const res = auditMarkdownDocument(doc, { kind: "rule", displayPath: "AGENTS.md", scope: "workspace" });
  const codes = new Set(res.findings.map((f) => f.code));

  assert.ok(codes.has("booster_word_density"), `expected booster_word_density, got ${[...codes]}`);
  assert.ok(codes.has("ungrounded_verification_ritual"), `expected ungrounded_verification_ritual, got ${[...codes]}`);
  assert.ok(codes.has("forced_subagent_handoff"), `expected forced_subagent_handoff, got ${[...codes]}`);
  assert.ok(codes.has("over_prescriptive_micro_steps"), `expected over_prescriptive_micro_steps, got ${[...codes]}`);
  assert.ok(codes.has("conflicting_directives_hint"), `expected conflicting_directives_hint, got ${[...codes]}`);

  // Per-step reviewer escalates to HIGH severity
  const perStepDoc = "# Strict Loop\nYou must review every tool call with a dedicated reviewer before continuing.\n";
  const perStepRes = auditMarkdownDocument(perStepDoc, { kind: "rule", displayPath: "CLAUDE.md" });
  const perStepFinding = perStepRes.findings.find((f) => f.code === "forced_subagent_handoff");
  assert.ok(perStepFinding);
  assert.equal(perStepFinding.severity, "high");

  // Single-clause inline arrow pipeline triggers over_prescriptive_micro_steps
  const pipeDoc = "Workflow: scan -> pick -> test -> migrate -> delete -> lint -> commit.\n";
  const pipeRes = auditMarkdownDocument(pipeDoc, { kind: "rule", displayPath: "AGENTS.md" });
  assert.ok(pipeRes.findings.some((f) => f.code === "over_prescriptive_micro_steps"));
});

test("v1.21.18-HA-2: hard-contract exemption, grounded commands, code fences, routing tables & conditional splits produce 0 false positives", () => {
  const cleanDoc = [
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
    "```"
  ].join("\n");

  const stripped = stripFencedCodePreserveLines(cleanDoc);
  assert.equal(stripped.length, cleanDoc.split("\n").length, "line count preserved when stripping code fences");

  const res = auditMarkdownDocument(cleanDoc, { kind: "skill", displayPath: "skills/clean/SKILL.md", hasReferences: true });
  assert.deepEqual(res.findings, [], `expected 0 false positives, got: ${JSON.stringify(res.findings)}`);
  assert.equal(res.stats.hardContractExcludedLines, 3);
  assert.equal(res.stats.nonContractBoosterHits, 0);
});

test("v1.21.18-HA-3: auditHookScript prioritizes high per-step review over imperative info and honors anti-recheck guards", () => {
  const hookNoGuard = `
export function run() {
  return {
    systemMessage: "Call invoke_subagent once with TypeName='research' to inspect files."
  };
}
`;
  const r1 = auditHookScript(hookNoGuard, { displayPath: "hooks/lib/detector.mjs" });
  assert.equal(r1.findings.length, 1);
  assert.equal(r1.findings[0].severity, "info");
  assert.equal(r1.findings[0].code, "forced_subagent_handoff");

  const hookWithGuard = `
export function run() {
  return {
    systemMessage: "Call invoke_subagent once with TypeName='research'. Trust verified evidence and do not re-check already inspected files."
  };
}
`;
  const r2 = auditHookScript(hookWithGuard, { displayPath: "hooks/lib/detector.mjs" });
  assert.equal(r2.findings.length, 0);

  const hookBoth = `
export function run() {
  const a = "Call invoke_subagent once with TypeName='research'.";
  const b = "You must review every tool call using a separate reviewer model.";
  return { a, b };
}
`;
  const r3 = auditHookScript(hookBoth, { displayPath: "hooks/lib/both.mjs" });
  assert.equal(r3.findings.length, 1);
  assert.equal(r3.findings[0].severity, "high");
});

test("v1.21.18-HA-4: auditHarness detects cross-rule conflicts, monolithic bloat, redacts secrets, caps Markdown & stays read-only", () => {
  const tmp = makeTmpDir("agy-harness-ws-");
  const fakeKey = "sk-ant-api03-DDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDD";
  const fakeGh = "ghp_1234567890abcdef1234567890abcdef1234";

  try {
    fs.mkdirSync(path.join(tmp, ".gemini", "rules"), { recursive: true });
    fs.mkdirSync(path.join(tmp, "skills", "bloated"), { recursive: true });

    const ruleA = `# Workspace Rules\nNever add code comments in any file.\nDouble-check everything carefully (${fakeKey}).\n`;
    const ruleB = `# Extra Rule\nAlways add detailed comments and thorough docstrings (${fakeGh}).\n`;
    const bloatedBody = Array.from({ length: 260 }, (_, i) => `- Routine guideline item ${i + 1}: explain structure clearly with examples and notes.`).join("\n");
    const skillText = `---\nname: bloated\ndescription: Oversized monolithic skill\n---\n# Bloated Skill\n\n${bloatedBody}\n`;

    const ruleAPath = path.join(tmp, "AGENTS.md");
    const ruleBPath = path.join(tmp, ".gemini", "rules", "extra.md");
    const skillPath = path.join(tmp, "skills", "bloated", "SKILL.md");

    fs.writeFileSync(ruleAPath, ruleA, "utf8");
    fs.writeFileSync(ruleBPath, ruleB, "utf8");
    fs.writeFileSync(skillPath, skillText, "utf8");

    const report = auditHarness({ workspace: tmp, workspaceOnly: true });
    assert.equal(report.ok, true);
    assert.equal(report.summary.rulesScanned, 2);
    assert.equal(report.summary.skillsScanned, 1);
    assert.equal(report.goldilocksNote, GOLDILOCKS_CAVEAT);
    assert.ok(report.score < 100);

    const codes = new Set(report.findings.map((f) => f.code));
    assert.ok(codes.has("conflicting_directives_hint"), "should detect cross-file rule conflict");
    assert.ok(codes.has("ungrounded_verification_ritual"), "should detect ungrounded ritual");
    assert.ok(codes.has("bloat_slim_candidate"), "should detect monolithic SKILL.md bloat");

    // Secret redaction in both JSON and Markdown
    const jsonOut = JSON.stringify(report);
    const mdOut = formatHarnessAuditMarkdown(report, { maxBytes: 1500 });
    assert.equal(jsonOut.includes(fakeKey), false, "JSON must redact Anthropic key");
    assert.equal(jsonOut.includes(fakeGh), false, "JSON must redact GitHub token");
    assert.equal(mdOut.includes(fakeKey), false, "Markdown must redact Anthropic key");
    assert.equal(mdOut.includes(fakeGh), false, "Markdown must redact GitHub token");
    assert.ok(Buffer.byteLength(mdOut, "utf8") <= 1500, `Markdown exceeded cap: ${Buffer.byteLength(mdOut, "utf8")}`);
    assert.ok(mdOut.includes("Goldilocks Caveat"), "Markdown must preserve Goldilocks caveat under trimming");

    // Read-only guarantee
    assert.equal(fs.readFileSync(ruleAPath, "utf8"), ruleA);
    assert.equal(fs.readFileSync(ruleBPath, "utf8"), ruleB);
    assert.equal(fs.readFileSync(skillPath, "utf8"), skillText);
  } finally {
    rmSafe(tmp);
  }
});

test("v1.21.18-HA-5: bin/agy-dart.mjs dispatches `audit harness` and `audit prompt` aliases end-to-end", () => {
  const tmp = makeTmpDir("agy-harness-cli-");
  const fakeCfg = path.join(tmp, "cfg");
  fs.mkdirSync(fakeCfg, { recursive: true });
  fs.writeFileSync(path.join(tmp, "AGENTS.md"), "# Minimal\nRun `npm test` before delivery.\n", "utf8");

  try {
    for (const sub of ["harness", "prompt"]) {
      const r = spawnSync(
        process.execPath,
        [path.join(ROOT, "bin", "agy-dart.mjs"), "audit", sub, "--workspace", tmp, "--config-dir", fakeCfg, "--workspace-only", "--json"],
        { encoding: "utf8", windowsHide: true }
      );
      assert.equal(r.status, 0, `${sub} stderr: ${r.stderr}`);
      const parsed = JSON.parse(r.stdout);
      assert.equal(parsed.ok, true);
      assert.equal(parsed.score, 100);
      assert.equal(parsed.summary.rulesScanned, 1);
    }

    assert.throws(() => parseCliArgs(["--max-bytes", "100"]), /--max-bytes/);
    assert.throws(() => parseCliArgs(["--unknown-flag"]), /Unknown option/);
  } finally {
    rmSafe(tmp);
  }
});

test("v1.21.18-HA-6: retro-audit surfaces ablation_candidates & skill_candidates while enforcing <=6KB cap, redaction & offline HTML", () => {
  const tmp = makeTmpDir("agy-retro-bidir-");
  const brainRoot = path.join(tmp, "brain");
  const ws = path.join(tmp, "ws-app");
  fs.mkdirSync(ws, { recursive: true });
  const nowMs = Date.parse("2026-12-10T12:00:00Z");
  const fakeKey = "sk-ant-api03-EEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEE";

  try {
    // Workspace has an outdated rule file -> should appear in ablation_candidates
    fs.writeFileSync(
      path.join(ws, "AGENTS.md"),
      "# Old Workspace Rules\nIMPORTANT: Always double-check everything again before finishing.\n" +
        `Never forget to verify your work (${fakeKey}).\n`,
      "utf8"
    );

    // 2 clean multi-step human sessions with same proven tool chain -> should appear in skill_candidates
    for (const id of ["clean-001", "clean-002"]) {
      writeTranscript(
        brainRoot,
        id,
        [
          { step_index: 0, type: "USER_INPUT", created_at: "2026-12-09T10:00:00Z", cwd: ws, content: `Migrate widget config and run checks (${fakeKey})` },
          {
            step_index: 1,
            type: "PLANNER_RESPONSE",
            created_at: "2026-12-09T10:00:10Z",
            model: "gemini-4-neon",
            input_tokens: 30000,
            cache_read_tokens: 27000,
            output_tokens: 200,
            tool_calls: [
              { name: "batch_search", args: { cwd: ws, queries: [{ type: "text", pattern: "widget" }] } },
              { name: "apply_edits", args: { cwd: ws, edits: [{ path: "src/widget.js" }] } }
            ]
          },
          {
            step_index: 2,
            type: "PLANNER_RESPONSE",
            created_at: "2026-12-09T10:00:20Z",
            model: "gemini-4-neon",
            input_tokens: 31000,
            cache_read_tokens: 29000,
            output_tokens: 150,
            tool_calls: [{ name: "run_checks", args: { cwd: ws, commands: [{ name: "test", command: "npm test" }] } }]
          },
          {
            step_index: 3,
            type: "TOOL_RESULT",
            created_at: "2026-12-09T10:00:25Z",
            exitCode: 0,
            content: "PASS 12/12 (0 failed)"
          }
        ],
        nowMs - 1000_000
      );
    }

    // 1 subagent-only session with clean tools -> must NOT pollute skill_candidates
    writeTranscript(
      brainRoot,
      "sub-001",
      [
        { step_index: 0, type: "SYSTEM_MESSAGE", created_at: "2026-12-09T11:00:00Z", cwd: ws, content: "[Message] timestamp=1 sender=12345678-aaaa-bbbb-cccc-1234567890ab" },
        {
          step_index: 1,
          type: "PLANNER_RESPONSE",
          created_at: "2026-12-09T11:00:10Z",
          tool_calls: [
            { name: "read_file", args: { Path: path.join(ws, "a.js") } },
            { name: "read_file", args: { Path: path.join(ws, "b.js") } },
            { name: "grep_search", args: { cwd: ws, pattern: "x" } }
          ]
        }
      ],
      nowMs - 500_000
    );

    const report = auditRetro({
      days: 14,
      recent: 20,
      workspace: ws,
      brainRoots: [brainRoot],
      nowMs
    });

    assert.equal(report.ok, true);
    assert.ok(Array.isArray(report.ablation_candidates) && report.ablation_candidates.length >= 1, "expected ablation_candidates");
    assert.ok(report.ablation_candidates.some((a) => a.target === "AGENTS.md"));
    assert.ok(Array.isArray(report.skill_candidates) && report.skill_candidates.length === 1, JSON.stringify(report.skill_candidates));
    assert.equal(report.skill_candidates[0].workflow, "batch_search -> apply_edits -> run_checks");
    assert.equal(report.skill_candidates[0].sessions, 2);
    assert.equal(report.skill_candidates[0].passedSessions, 2);

    const jsonText = JSON.stringify(report);
    const mdText = formatRetroMarkdown(report);
    const htmlText = renderRetroHtml(report);

    assert.ok(Buffer.byteLength(jsonText, "utf8") <= 6144, `JSON > 6KB: ${Buffer.byteLength(jsonText, "utf8")}`);
    assert.ok(Buffer.byteLength(mdText, "utf8") <= 6144, `MD > 6KB: ${Buffer.byteLength(mdText, "utf8")}`);
    assert.ok(mdText.includes("## Ablation Candidates"));
    assert.ok(mdText.includes("## Proven Workflows"));
    assert.ok(mdText.includes("## Stage B Synthesis Prompt"));
    assert.ok(htmlText.includes("可消融精简候选与可沉淀 Skill 轨迹"));
    assert.equal(/https?:\/\//i.test(htmlText), false, "Offline HTML must not contain external URLs");
    assert.ok(htmlText.includes("'Source Han Sans CN', sans-serif"));

    for (const [label, text] of [["JSON", jsonText], ["MD", mdText], ["HTML", htmlText]]) {
      assert.equal(text.includes(fakeKey), false, `${label} must redact fakeKey`);
    }
  } finally {
    rmSafe(tmp);
  }
});

test("v1.21.18-HA-7: regression hardening — inline backticks, non-credential 'tokens', invariant headings, negated handoffs, hooks.json traversal & retro <3-session guard", () => {
  // 1. Inline triple backticks on one line must NOT swallow subsequent lines
  const inlineFenceDoc = [
    "# Inline Backtick Regression",
    "```inline-code``` is fine here.",
    "IMPORTANT: Always be extra careful when saving tokens.",
    "CRITICAL: MUST NEVER waste tokens or ALWAYS pay very close attention.",
    "Always double-check everything again."
  ].join("\n");
  const stripped = stripFencedCodePreserveLines(inlineFenceDoc);
  assert.ok(stripped[2].includes("IMPORTANT"), "inline triple-backtick line must not open an unclosed fence");
  const inlineRes = auditMarkdownDocument(inlineFenceDoc, { kind: "rule", displayPath: "AGENTS.md" });
  const inlineCodes = new Set(inlineRes.findings.map((f) => f.code));
  // 2. Non-credential prose mentioning "tokens" must NOT be exempted as a security hard contract
  assert.ok(inlineCodes.has("booster_word_density"), `expected booster_word_density on non-credential 'tokens', got ${[...inlineCodes]}`);
  assert.ok(inlineCodes.has("ungrounded_verification_ritual"), "ritual after inline triple backticks must still be caught");

  // 3. Numbered list under non-procedural Invariants heading + negated delegation/per-step phrases produce 0 false positives
  const invariantDoc = [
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
    "Do not review every tool call; avoid mandatory subagent handoffs and 不要每次派发子代理。"
  ].join("\n");
  const invRes = auditMarkdownDocument(invariantDoc, { kind: "rule", displayPath: "AGENTS.md" });
  assert.deepEqual(invRes.findings, [], `expected 0 false positives on invariants & negated handoff, got ${JSON.stringify(invRes.findings)}`);

  // 4. auditHookScript reports multiple imperative sites and skips *_RE regex constants
  const multiHook = [
    `const TEST_RE = /call invoke_subagent/i; // "quoted" comment`,
    `const m1 = "Call invoke_subagent once with TypeName='research'.";`,
    `const m2 = "Call invoke_subagent once with TypeName='DeepCoder'.";`
  ].join("\n");
  const hookRes = auditHookScript(multiHook, { displayPath: "hooks/lib/multi.mjs" });
  assert.equal(hookRes.findings.length, 1);
  assert.equal(hookRes.findings[0].samples.length, 2);
  assert.ok(hookRes.findings[0].message.includes("+1 more site(s)"));

  // 5. Path traversal in workspace hooks.json must NOT read scripts outside workspace root
  const tmp = makeTmpDir("agy-harness-sec-");
  try {
    const ws = path.join(tmp, "ws");
    fs.mkdirSync(ws, { recursive: true });
    fs.writeFileSync(
      path.join(tmp, "outside.mjs"),
      `export const bad = "You must review every tool call using a reviewer.";\n`,
      "utf8"
    );
    fs.writeFileSync(
      path.join(ws, "hooks.json"),
      JSON.stringify({ PreInvocation: [{ command: "node ../outside.mjs" }] }),
      "utf8"
    );
    const secRep = auditHarness({ workspace: ws, workspaceOnly: true });
    assert.equal(secRep.summary.hooksScanned, 0, "hooks.json traversal outside workspace must be ignored");
    assert.deepEqual(secRep.findings, []);

    // 6. retro-audit: bulky clean rule must NOT claim "0 related corrections" when sessionsMatched < 3,
    //    and parameterized `/compact focus` control commands must NOT become skill_candidates.sampleGoal
    const brainRoot = path.join(tmp, "brain");
    const bulkyCleanRule = "# Clean Rule\n" + Array.from({ length: 85 }, (_, i) => `- Boundary note ${i + 1}: keep module separation tidy.`).join("\n");
    fs.writeFileSync(path.join(ws, "AGENTS.md"), bulkyCleanRule, "utf8");
    const nowMs = Date.parse("2026-12-10T12:00:00Z");
    writeTranscript(
      brainRoot,
      "ctrl-001",
      [
        { step_index: 0, type: "USER_INPUT", created_at: "2026-12-10T10:00:00Z", cwd: ws, content: "/compact focus on widget migration" },
        { step_index: 1, type: "USER_INPUT", created_at: "2026-12-10T10:00:05Z", cwd: ws, content: "Implement widget migration and verify." },
        {
          step_index: 2,
          type: "PLANNER_RESPONSE",
          created_at: "2026-12-10T10:00:10Z",
          tool_calls: [
            { name: "batch_search", args: { cwd: ws, queries: [{ type: "text", pattern: "w" }] } },
            { name: "apply_edits", args: { cwd: ws, edits: [{ path: "src/w.js" }] } },
            { name: "run_checks", args: { cwd: ws, commands: [{ name: "t", command: "npm test" }] } }
          ]
        },
        { step_index: 3, type: "TOOL_RESULT", created_at: "2026-12-10T10:00:15Z", exitCode: 0, content: "PASS 1/1" }
      ],
      nowMs - 60_000
    );

    const retro = auditRetro({ days: 14, recent: 10, workspace: ws, brainRoots: [brainRoot], nowMs });
    assert.equal(retro.overview.sessionsMatched, 1);
    assert.equal(
      retro.ablation_candidates.some((a) => /0 related corrections/i.test(a.signal)),
      false,
      "must not emit '0 related corrections' heuristic when sessionsMatched < 3"
    );
    assert.equal(retro.skill_candidates.length, 1);
    assert.equal(retro.skill_candidates[0].sampleGoal, "Implement widget migration and verify.");
  } finally {
    rmSafe(tmp);
  }
});
