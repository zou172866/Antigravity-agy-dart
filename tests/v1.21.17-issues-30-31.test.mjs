import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { createHash } from "node:crypto";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";

import { analyzeTranscriptCache } from "../context/lib/cache-analyzer.js";
import {
  doesPassResolveFailure,
  extractCheckIdentity,
  isRealGitCommitCommand,
  isSuccessfulGitCommitOutput
} from "../context/lib/check-identity.js";
import { ContextModeStore } from "../context/lib/store.js";
import { createTools } from "../context/lib/tools.js";
import { buildPostCompactAnchorText } from "../hooks/pre-invocation.mjs";
import { inspectHookSource } from "../scripts/cache-audit.mjs";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const ROOT = path.resolve(__dirname, "..");
const PRE_INVOCATION_HOOK = path.join(ROOT, "hooks", "pre-invocation.mjs");
const POST_TOOL_USE_HOOK = path.join(ROOT, "hooks", "post-tool-use.mjs");

function makeTmpDir(t, prefix) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), prefix));
  t.after(() => {
    try {
      fs.rmSync(dir, { recursive: true, force: true, maxRetries: 4, retryDelay: 50 });
    } catch {}
  });
  return dir;
}

function writeConvBrain(brainRoot, convId, { steps = [], taskMd = "" } = {}) {
  const convDir = path.join(brainRoot, convId);
  const logsDir = path.join(convDir, ".system_generated", "logs");
  fs.mkdirSync(logsDir, { recursive: true });
  const txPath = path.join(logsDir, "transcript.jsonl");
  fs.writeFileSync(txPath, steps.map((s) => JSON.stringify(s)).join("\n") + "\n", "utf8");
  if (taskMd) {
    fs.writeFileSync(path.join(convDir, "task.md"), taskMd, "utf8");
  }
  return { convDir, txPath };
}

function runHook(scriptPath, payload, env = {}) {
  const res = spawnSync(process.execPath, [scriptPath], {
    input: JSON.stringify(payload),
    encoding: "utf8",
    windowsHide: true,
    timeout: 15000,
    env: {
      ...process.env,
      AGY_DART_DISABLE_COMPILE_CACHE: "1",
      AGY_DART_TEST_DISABLE_DEFAULT_BRAIN_ROOTS: "1",
      AGY_DART_CACHE_WATCH_INLINE_ALERTS: "0",
      ...env
    }
  });
  assert.equal(res.status, 0, `${path.basename(scriptPath)} exited ${res.status}: ${res.stderr}`);
  assert.equal(res.stderr, "", `${path.basename(scriptPath)} must emit 0 bytes stderr`);
  const out = (res.stdout || "").trim();
  return out ? JSON.parse(out) : {};
}

const T0_MS = Date.parse("2026-12-10T10:00:00.000Z");
const iso = (offsetSec) => new Date(T0_MS + offsetSec * 1000).toISOString();

function hotPlannerTurn(stepIndex, offsetSec, toolCalls = [], extra = {}) {
  return {
    type: "PLANNER_RESPONSE",
    step_index: stepIndex,
    created_at: iso(offsetSec),
    model: "claude-sonnet-4-6",
    input_tokens: 7000,
    cache_read_tokens: 133000,
    output_tokens: 200,
    ...(toolCalls.length > 0 ? { tool_calls: toolCalls } : {}),
    ...extra
  };
}

function toolResult(stepIndex, callId, content, extra = {}) {
  return {
    type: "TOOL_RESULT",
    step_index: stepIndex,
    tool_call_id: callId,
    content,
    ...extra
  };
}

// =============================================================================
// Issue #30: Post-compact anchor renders explicit sessionId & E2E ctx_resume
// =============================================================================

test("Issue #30-1 & #30-2: buildPostCompactAnchorText renders explicit sessionId and safely falls back on missing/sentinel/workspace/redacted values", () => {
  const validId = "conv-uuid-30-a1b2c3d4";
  const withValidId = buildPostCompactAnchorText({
    sessionId: validId,
    userConstraints: ["禁止修改 config/prod.json"],
    userConstraintsOmitted: true,
    openTasks: ["Ship issue 30 fix"]
  });
  const expectedCall = `ctx_resume({ sessionId: ${JSON.stringify(validId)} })`;
  assert.ok(
    withValidId.includes(`Some user constraints were omitted from this preview. Call ${expectedCall} for the remaining instructions.`),
    `omitted hint must include explicit sessionId: ${withValidId}`
  );
  assert.ok(
    withValidId.includes(`Call ${expectedCall} if full checkpoint/FTS5 handles are needed.`),
    `footer must include explicit sessionId: ${withValidId}`
  );
  assert.equal(withValidId.includes("ctx_resume({})"), false, "valid sessionId must never emit bare ctx_resume({})");

  // Missing, sentinel, workspace bucket, traversal, invalid chars, over-long, or secret-redacted values fall back safely
  const invalidIds = [
    undefined,
    "",
    "   ",
    "default",
    "DEFAULT",
    "all",
    "app",
    "lifetime",
    "__unbound__",
    "workspace:deadbeef1234",
    "WORKSPACE:abcdef",
    ".",
    "..",
    "../escape",
    "bad id with space",
    "bad\nid",
    "x".repeat(129)
  ];
  for (const badId of invalidIds) {
    const out = buildPostCompactAnchorText({
      sessionId: badId,
      userConstraints: ["禁止修改 config/prod.json"],
      userConstraintsOmitted: true
    });
    assert.ok(
      out.includes("Some user constraints were omitted from this preview. Call ctx_resume({}) for the remaining instructions."),
      `invalid sessionId ${JSON.stringify(badId)} must fall back to ctx_resume({}) in omitted line`
    );
    assert.ok(
      out.includes("Call ctx_resume({}) if full checkpoint/FTS5 handles are needed."),
      `invalid sessionId ${JSON.stringify(badId)} must fall back to ctx_resume({}) in footer`
    );
  }

  // Redaction guard: if redactFn mutates the sessionId, fall back to ctx_resume({})
  const redactedOut = buildPostCompactAnchorText({
    sessionId: "sk_live_secret_token_12345",
    userConstraints: ["禁止修改 config/prod.json"],
    userConstraintsOmitted: true,
    redactFn: (s) => s.replace(/sk_live_\S+/g, "[REDACTED]")
  });
  assert.equal(redactedOut.includes("sk_live_secret_token_12345"), false);
  assert.ok(redactedOut.includes("Call ctx_resume({}) if full checkpoint/FTS5 handles are needed."));

  // Length budget still holds with explicit sessionId
  const bounded = buildPostCompactAnchorText({
    sessionId: validId,
    userConstraints: ["禁止修改 " + "a".repeat(200), "禁止删除 " + "b".repeat(200)],
    userConstraintsOmitted: true,
    openTasks: ["task " + "c".repeat(200)],
    maxBytes: 420
  });
  assert.ok(Buffer.byteLength(bounded, "utf8") <= 420, `anchor must respect maxBytes=420, got ${Buffer.byteLength(bounded, "utf8")}`);
});

test("Issue #30-3: MCP E2E ctx_resume recovers conversation constraints & checkpoint in shared host when ANTIGRAVITY_CONVERSATION_ID is unset", async (t) => {
  const root = makeTmpDir(t, "agy-issue30-e2e-");
  const wsDir = path.join(root, "monorepo");
  const brainRoot = path.join(root, "brain");
  fs.mkdirSync(wsDir, { recursive: true });

  const convId = "conv-shared-host-uuid-30";
  const wsBucket = "workspace:" + createHash("sha256").update(wsDir).digest("hex");
  const dbPath = path.join(root, "context.db");
  const store = new ContextModeStore({ dbPath });
  t.after(() => store.close());
  store.open();

  // Seed Window B pollution into workspace:<hash> shared bucket
  store.recordModifiedFiles(wsBucket, [path.join(wsDir, "other-window.ts")], { worktree: wsDir, tool: "edit_file" });
  store.recordVerificationResult(wsBucket, {
    kind: "test",
    command: "cli-validate-name test-a",
    passed: false,
    exitCode: 1,
    summary: "Window B negative test failure",
    worktree: wsDir
  });

  // Seed Window A's own checkpoint and brain transcript with user constraints
  store.recordModifiedFiles(convId, [path.join(wsDir, "src/target.ts")], { worktree: wsDir, tool: "edit_file" });
  writeConvBrain(brainRoot, convId, {
    steps: [
      { type: "USER_INPUT", step_index: 1, content: "禁止修改 deploy/prod.yaml。" },
      { type: "USER_INPUT", step_index: 2, content: "严禁删除 legacy/audit.log。" },
      { type: "USER_INPUT", step_index: 3, content: "只允许修改 src/target.ts。" },
      { type: "USER_INPUT", step_index: 4, content: "不要触碰 scripts/release.mjs。" }
    ],
    taskMd: "- [/] Verify issue 30 session recovery\n"
  });

  const anchor = buildPostCompactAnchorText({
    sessionId: convId,
    userConstraints: ["禁止修改 deploy/prod.yaml"],
    userConstraintsOmitted: true
  });
  const callMatch = anchor.match(/ctx_resume\(\{\s*sessionId:\s*("[^"]+")\s*\}\)/);
  assert.ok(callMatch, `anchor must render structured ctx_resume({ sessionId }) call: ${anchor}`);
  const parsedSid = JSON.parse(callMatch[1]);
  assert.equal(parsedSid, convId);

  const prevEnvConv = process.env.ANTIGRAVITY_CONVERSATION_ID;
  delete process.env.ANTIGRAVITY_CONVERSATION_ID;
  t.after(() => {
    if (prevEnvConv !== undefined) process.env.ANTIGRAVITY_CONVERSATION_ID = prevEnvConv;
    else delete process.env.ANTIGRAVITY_CONVERSATION_ID;
  });

  const tools = createTools({
    store,
    getCwd: () => wsDir,
    getSessionId: () => wsBucket,
    getDirectConversationId: () => "",
    recoveryBrainRoots: [brainRoot],
    includeDefaultBrainRoots: false
  });

  // Control: bare ctx_resume({}) falls back to workspace bucket and drops constraints
  const bare = await tools.ctx_resume({});
  assert.equal(bare.sessionId, wsBucket);
  assert.equal(bare.userConstraints, undefined);
  assert.ok(bare.sessionCheckpoint?.modifiedFiles?.some((f) => f.includes("other-window.ts")));

  // Fixed path: calling ctx_resume with the sessionId rendered by buildPostCompactAnchorText
  const recovered = await tools.ctx_resume({ sessionId: parsedSid });
  assert.equal(recovered.sessionId, convId);
  assert.ok(Array.isArray(recovered.userConstraints) && recovered.userConstraints.length > 0, "must recover userConstraints");
  assert.ok(recovered.userConstraints.some((c) => c.includes("deploy/prod.yaml")));
  assert.ok(Array.isArray(recovered.openTasks) && recovered.openTasks.some((item) => item.includes("issue 30")));
  assert.ok(recovered.sessionCheckpoint?.modifiedFiles?.some((f) => f.includes("src/target.ts")));
  assert.equal(
    recovered.sessionCheckpoint?.modifiedFiles?.some((f) => f.includes("other-window.ts")),
    false,
    "must not leak workspace bucket files into recovered conversation"
  );
  assert.equal(recovered.sessionCheckpoint?.lastTest, null, "must not leak workspace bucket failing checks");
});

// =============================================================================
// Issue #31-A: Mid-turn auto-compaction immediate first-hop inject + staleness
// =============================================================================

test("Issue #31-A: Mid-turn auto-compaction injects once on invocationNum>=1, stays silent on subsequent turns, and expires stale episodes after DONE", (t) => {
  const root = makeTmpDir(t, "agy-issue31-a-");
  const brainRoot = path.join(root, "brain");
  const dbPath = path.join(root, "context.db");
  const baseEnv = {
    AGY_DART_DB_PATH: dbPath,
    AGY_DART_CONFIG_PATH: path.join(root, "nonexistent.json"),
    AGY_DART_TEST_BRAIN_ROOTS: brainRoot
  };

  // Case 1: Immediate mid-turn injection on invocationNum === 1 -> 0 double-inject on inv 2 & next Turn-0
  const convMid = "conv-issue31-midturn";
  const store = new ContextModeStore({ dbPath });
  store.open();
  store.recordModifiedFiles(convMid, ["src/feature.ts"]);
  store.close();

  const preSteps = [
    { type: "USER_INPUT", step_index: 1, created_at: iso(0), content: "禁止修改 config/secrets.json。" },
    hotPlannerTurn(2, 10, [{ id: "e1", name: "edit_file", args: { Path: "src/feature.ts" } }], {
      input_tokens: 180000,
      cache_read_tokens: 150000
    }),
    toolResult(3, "e1", "Edited src/feature.ts"),
    {
      type: "CHECKPOINT",
      step_index: 4,
      source: "SYSTEM",
      status: "DONE",
      created_at: iso(20),
      input_tokens: 3000,
      cache_read_tokens: 180000,
      output_tokens: 6000,
      content: "# Resuming from a compaction\n\nAuto mid-turn compaction"
    }
  ];
  const { txPath: midTx } = writeConvBrain(brainRoot, convMid, {
    steps: preSteps,
    taskMd: "- [/] Finish mid-turn refactor\n"
  });

  // First hop right after mid-turn compaction (invocationNum: 1) MUST inject once with NO metadata
  const hop1 = runHook(
    PRE_INVOCATION_HOOK,
    {
      conversationId: convMid,
      transcriptPath: midTx,
      invocationNum: 1,
      lastUserInput: "禁止修改 config/secrets.json。"
    },
    baseEnv
  );
  assert.ok(Array.isArray(hop1.injectSteps) && hop1.injectSteps.length === 1, `expected immediate mid-turn anchor: ${JSON.stringify(hop1)}`);
  const msg1 = hop1.injectSteps[0].systemMessage;
  assert.equal("metadata" in msg1, false, "mid-turn anchor must omit metadata key");
  assert.ok(msg1.systemMessage.includes("config/secrets.json"));
  assert.ok(msg1.systemMessage.includes(`ctx_resume({ sessionId: ${JSON.stringify(convMid)} })`));

  // Subsequent mid-turn hop (invocationNum: 2) MUST stay 0-injection (KV-cache hot!)
  const hop2 = runHook(
    PRE_INVOCATION_HOOK,
    {
      conversationId: convMid,
      transcriptPath: midTx,
      invocationNum: 2,
      lastUserInput: "禁止修改 config/secrets.json。"
    },
    baseEnv
  );
  assert.deepEqual(hop2, {}, "subsequent mid-turn hop must not double-inject");

  // Turn completes cleanly (PLANNER_RESPONSE with no tool calls) -> new Turn-0 must stay silent
  writeConvBrain(brainRoot, convMid, {
    steps: [
      ...preSteps,
      {
        type: "PLANNER_RESPONSE",
        step_index: 5,
        created_at: iso(40),
        model: "claude-sonnet-4-6",
        input_tokens: 25000,
        cache_read_tokens: 0,
        output_tokens: 300,
        content: "All done and committed."
      }
    ],
    taskMd: "- [x] Finish mid-turn refactor\n"
  });
  const nextTurn0 = runHook(
    PRE_INVOCATION_HOOK,
    {
      conversationId: convMid,
      transcriptPath: midTx,
      invocationNum: 0,
      lastUserInput: "顺便问个问题"
    },
    baseEnv
  );
  assert.deepEqual(nextTurn0, {}, "next Turn-0 after completed turn must not replay stale snapshot");

  // Case 2 (A2 staleness expiry): Even if mid-turn injection never happened, a completed DONE turn expires the episode
  const convStale = "conv-issue31-stale-done";
  const store2 = new ContextModeStore({ dbPath });
  store2.open();
  store2.recordModifiedFiles(convStale, Array.from({ length: 22 }, (_, i) => `src/old-${i}.ts`));
  store2.close();

  const staleSteps = [
    { type: "USER_INPUT", step_index: 1, created_at: iso(0), content: "禁止修改 prod.env。" },
    hotPlannerTurn(2, 10, [{ id: "e1", name: "edit_file", args: { Path: "src/old-0.ts" } }], {
      input_tokens: 180000,
      cache_read_tokens: 150000
    }),
    toolResult(3, "e1", "Edited"),
    {
      type: "CHECKPOINT",
      step_index: 4,
      source: "SYSTEM",
      status: "DONE",
      created_at: iso(20),
      input_tokens: 3000,
      cache_read_tokens: 180000,
      output_tokens: 5000,
      content: "# Resuming from a compaction\n\nAuto mid-turn compaction"
    },
    hotPlannerTurn(5, 30, [{ id: "c1", name: "run_command", args: { CommandLine: "npm test" } }], {
      input_tokens: 22000,
      cache_read_tokens: 0
    }),
    toolResult(6, "c1", "Command exited with code 0.\n12 passed", { exit_code: 0 }),
    {
      type: "PLANNER_RESPONSE",
      step_index: 7,
      created_at: iso(60),
      model: "claude-sonnet-4-6",
      input_tokens: 3000,
      cache_read_tokens: 23000,
      output_tokens: 250,
      content: "Task complete and clean."
    }
  ];
  const staleDiag = analyzeTranscriptCache(staleSteps, { nowMs: T0_MS + 120_000 });
  assert.ok(staleDiag.compactionEpisodeKey, "episode key must still be parsed");
  assert.equal(staleDiag.compactionEpisodeStale, true, "completed DONE turn after compaction must mark episode stale");

  const { txPath: staleTx } = writeConvBrain(brainRoot, convStale, { steps: staleSteps });
  const lateTurn0 = runHook(
    PRE_INVOCATION_HOOK,
    {
      conversationId: convStale,
      transcriptPath: staleTx,
      invocationNum: 0,
      lastUserInput: "闲聊一句"
    },
    baseEnv
  );
  assert.deepEqual(lateTurn0, {}, "must not replay stale pre-DONE snapshot on later unrelated Turn-0");

  // Case 3: guardOnly mode keeps 0-SQLite fast path on normal uncompacted invocationNum === 1
  const guardDb = path.join(root, "guard-only-inv1.db");
  const { txPath: normalTx } = writeConvBrain(brainRoot, "conv-guard-inv1", {
    steps: [
      { type: "USER_INPUT", step_index: 0, created_at: iso(0), content: "normal work" },
      hotPlannerTurn(1, 5, [{ id: "r1", name: "read_file", args: { Path: "README.md" } }])
    ]
  });
  const guardOut = runHook(
    PRE_INVOCATION_HOOK,
    {
      conversationId: "conv-guard-inv1",
      transcriptPath: normalTx,
      invocationNum: 1,
      lastUserInput: "normal work"
    },
    {
      AGY_DART_DB_PATH: guardDb,
      AGY_DART_CONFIG_PATH: path.join(root, "nonexistent.json"),
      AGY_DART_DISABLE_CACHE_WATCH: "1",
      AGY_DART_DISABLE_DIFF_READ: "1",
      AGY_DART_IDLE_WAKEUP_GUARD: "off",
      AGY_DART_TEST_BRAIN_ROOTS: brainRoot
    }
  );
  assert.deepEqual(guardOut, {});
  assert.equal(fs.existsSync(guardDb), false, "uncompacted mid-turn invocation in guardOnly must stay 0-SQLite");
});

// =============================================================================
// Issue #31-B1: Multi-window workspace:<hash> isolation in post-compact anchor
// =============================================================================

test("Issue #31-B1: Window A post-compact anchor never leaks Window B workspace:<hash> failing checks or modified files", (t) => {
  const root = makeTmpDir(t, "agy-issue31-b1-");
  const wsDir = path.join(root, "monorepo");
  const brainRoot = path.join(root, "brain");
  fs.mkdirSync(wsDir, { recursive: true });
  const dbPath = path.join(root, "context.db");
  const wsBucket = "workspace:" + createHash("sha256").update(wsDir).digest("hex");

  const store = new ContextModeStore({ dbPath });
  store.open();
  store.recordModifiedFiles(wsBucket, [path.join(wsDir, "window-b-only.ts")], { worktree: wsDir, tool: "edit_file" });
  store.recordVerificationResult(wsBucket, {
    kind: "test",
    command: "cli-validate-name test-a",
    passed: false,
    exitCode: 1,
    summary: "Window B negative test fail",
    worktree: wsDir
  });
  store.close();

  const convA = "conv-window-a-clean";
  const { txPath: txA } = writeConvBrain(brainRoot, convA, {
    steps: [
      { type: "USER_INPUT", step_index: 1, created_at: iso(0), content: "禁止修改 window-a-redline.yml。" },
      hotPlannerTurn(2, 10, [], { input_tokens: 180000, cache_read_tokens: 150000 }),
      { type: "USER_INPUT", step_index: 3, created_at: iso(20), content: "/compact" }
    ],
    taskMd: "- [/] Continue Window A task\n"
  });

  // Even if rootConversationId/sessionId carries the shared workspace bucket, Window A has valid conversationId
  const outA = runHook(
    PRE_INVOCATION_HOOK,
    {
      conversationId: convA,
      rootConversationId: wsBucket,
      cwd: wsDir,
      transcriptPath: txA,
      invocationNum: 0,
      lastUserInput: "继续"
    },
    {
      AGY_DART_DB_PATH: dbPath,
      AGY_DART_CONFIG_PATH: path.join(root, "nonexistent.json"),
      AGY_DART_TEST_BRAIN_ROOTS: brainRoot
    }
  );
  assert.ok(Array.isArray(outA.injectSteps) && outA.injectSteps.length === 1, `expected Window A anchor: ${JSON.stringify(outA)}`);
  const textA = outA.injectSteps[0].systemMessage.systemMessage;
  assert.ok(textA.includes("window-a-redline.yml"));
  assert.ok(textA.includes("Continue Window A task"));
  assert.ok(textA.includes(`ctx_resume({ sessionId: ${JSON.stringify(convA)} })`));
  assert.equal(textA.includes("Failing checks"), false, `Window A must not inherit Window B failing checks: ${textA}`);
  assert.equal(textA.includes("cli-validate-name"), false);
  assert.equal(textA.includes("window-b-only.ts"), false, `Window A must not inherit Window B modified files: ${textA}`);
});

// =============================================================================
// Issue #31-B2: Zombie unresolvedFailures decay & unblocking delay_hot_cache
// =============================================================================

test("Issue #31-B2: Flag-changed CLI pass, broad suite after ad-hoc negative test, git commit, and multi-turn aging unblock delay_hot_cache without weakening real test isolation", (t) => {
  // 1. Check-identity parity: `cli-check --flag old` -> `cli-check --flag new` resolves, while distinct file targets stay isolated
  const idOld = extractCheckIdentity("check", "cli-check", "cli-check --flag old");
  const idNew = extractCheckIdentity("check", "cli-check", "cli-check --flag new");
  assert.equal(doesPassResolveFailure(idNew, idOld), true, "changed CLI flag value must resolve prior same-tool failure");

  const idFileA = extractCheckIdentity("check", "cli-check", "cli-check --flag old src/a.ts");
  const idFileB = extractCheckIdentity("check", "cli-check", "cli-check --flag new src/b.ts");
  assert.equal(doesPassResolveFailure(idFileB, idFileA), false, "distinct file targets must still stay isolated");

  const idNodeOld = extractCheckIdentity("check", "", "node scripts/check.mjs --flag old");
  const idNodeNew = extractCheckIdentity("check", "", "node scripts/check.mjs --flag new");
  assert.equal(doesPassResolveFailure(idNodeNew, idNodeOld), true);

  assert.equal(isRealGitCommitCommand('git commit -m "fix bug"'), true);
  assert.equal(isRealGitCommitCommand('git add -A && git commit -m "fix"'), true);
  assert.equal(isRealGitCommitCommand('git commit --dry-run -m "test"'), false);
  assert.equal(isRealGitCommitCommand('git commit -m "fix" || true'), false);
  assert.equal(isSuccessfulGitCommitOutput("[main 1a2b3c4] fix bug\n 1 file changed"), true);
  assert.equal(isSuccessfulGitCommitOutput("On branch main\nnothing to commit, working tree clean"), false);

  // 2. Transcript: failing `cli-check --flag old` -> passing `cli-check --flag new` clears unresolvedFailures & allows delay_hot_cache
  const flagSteps = [
    hotPlannerTurn(1, 0, [
      { id: "c1", name: "mcp_agy-dart_fast_run_checks", args: { commands: [{ name: "cli-check", command: "cli-check --flag old" }] } }
    ]),
    toolResult(2, "c1", "Checks: 0/1 passed, 1 failed (wall: 50ms)\n\n## [FAIL (exit 1)] cli-check (45ms)\n$ cli-check --flag old\nUnknown flag value: old"),
    hotPlannerTurn(3, 10, [
      { id: "c2", name: "mcp_agy-dart_fast_run_checks", args: { commands: [{ name: "cli-check", command: "cli-check --flag new" }] } }
    ]),
    toolResult(4, "c2", "Checks: 1/1 passed (wall: 45ms)\n\n- [PASS 40ms] cli-check (`cli-check --flag new`): ok")
  ];
  const diagFlag = analyzeTranscriptCache(flagSteps, { ttlSec: 300, nowMs: T0_MS + 20_000 });
  assert.equal(diagFlag.checkStatus.unresolvedFailures.length, 0);
  assert.equal(diagFlag.compactAdvice, "delay_hot_cache", "corrected CLI flag pass must restore delay_hot_cache");

  // 3. Transcript: intentional negative test `cli-validate-name test-a` -> broad suite `npx vitest run` clears zombie & restores delay_hot_cache
  const negThenSuiteSteps = [
    hotPlannerTurn(1, 0, [
      { id: "n1", name: "mcp_agy-dart_fast_run_checks", args: { commands: [{ name: "validate-name", command: "cli-validate-name test-a" }] } }
    ]),
    toolResult(2, "n1", "Checks: 0/1 passed, 1 failed (wall: 30ms)\n\n## [FAIL (exit 1)] validate-name (28ms)\n$ cli-validate-name test-a\nRejected invalid name: test-a"),
    hotPlannerTurn(3, 10, [{ id: "s1", name: "run_command", args: { CommandLine: "npx vitest run" } }]),
    toolResult(4, "s1", "Command exited with code 0.\n\nCommand output:\n42 passed", { exit_code: 0 })
  ];
  const diagNegSuite = analyzeTranscriptCache(negThenSuiteSteps, { ttlSec: 300, nowMs: T0_MS + 20_000 });
  assert.equal(diagNegSuite.checkStatus.unresolvedFailures.length, 0);
  assert.equal(diagNegSuite.compactAdvice, "delay_hot_cache", "broad test suite pass must clear ad-hoc negative test zombie");

  // 4. Transcript: clean `git commit` clears pre-commit failures & restores delay_hot_cache
  const commitSteps = [
    hotPlannerTurn(1, 0, [{ id: "f1", name: "run_command", args: { CommandLine: "npx vitest run tests/payment.test.ts" } }]),
    toolResult(2, "f1", "Command exited with code 1.\nAssertionError: boom", { status: "ERROR", exit_code: 1 }),
    hotPlannerTurn(3, 10, [{ id: "g1", name: "run_command", args: { CommandLine: 'git commit -m "fix payment"' } }]),
    toolResult(4, "g1", "Command exited with code 0.\n[main abc1234] fix payment\n 1 file changed", { exit_code: 0 })
  ];
  const diagCommit = analyzeTranscriptCache(commitSteps, { ttlSec: 300, nowMs: T0_MS + 20_000 });
  assert.equal(diagCommit.checkStatus.unresolvedFailures.length, 0);
  assert.equal(diagCommit.compactAdvice, "delay_hot_cache", "successful git commit must clear pre-commit failure");

  // 5. Transcript: multi-turn natural aging without recurrence unblocks delay_hot_cache
  const agedSteps = [
    { type: "USER_INPUT", step_index: 0, created_at: iso(0), content: "turn 1" },
    hotPlannerTurn(1, 5, [
      { id: "n1", name: "mcp_agy-dart_fast_run_checks", args: { commands: [{ name: "neg-probe", command: "cli-validate-name test-a" }] } }
    ]),
    toolResult(2, "n1", "Checks: 0/1 passed, 1 failed (wall: 30ms)\n\n## [FAIL (exit 1)] neg-probe (28ms)\n$ cli-validate-name test-a\nRejected"),
    hotPlannerTurn(3, 10, []),
    { type: "USER_INPUT", step_index: 4, created_at: iso(15), content: "turn 2" },
    hotPlannerTurn(5, 20, []),
    { type: "USER_INPUT", step_index: 6, created_at: iso(25), content: "turn 3" },
    hotPlannerTurn(7, 30, [])
  ];
  const diagAged = analyzeTranscriptCache(agedSteps, { ttlSec: 300, nowMs: T0_MS + 40_000 });
  assert.equal(diagAged.checkStatus.unresolvedFailures.length, 0);
  assert.equal(diagAged.compactAdvice, "delay_hot_cache", "aged ad-hoc failure across >=2 completed turns must not freeze delay_hot_cache");

  // 6. SQLite checkpoint parity: broad test pass & PostToolUse git commit clear zombie failures cleanly
  const root = makeTmpDir(t, "agy-issue31-b2-db-");
  const wsDir = path.join(root, "repo");
  fs.mkdirSync(wsDir, { recursive: true });
  const dbPath = path.join(root, "context.db");
  const convId = "conv-issue31-b2";

  const store = new ContextModeStore({ dbPath });
  store.open();
  store.recordVerificationResult(convId, {
    kind: "test",
    ruleId: "run_checks",
    command: "cli-validate-name test-a",
    passed: false,
    exitCode: 1,
    failedCommands: [{ name: "validate-name", command: "cli-validate-name test-a" }],
    summary: "Checks: 0/1 passed, 1 failed",
    worktree: wsDir
  });
  store.recordVerificationResult(convId, {
    kind: "test",
    ruleId: "test-runner",
    command: "npx vitest run",
    passed: true,
    exitCode: 0,
    summary: "42 passed",
    worktree: wsDir
  });
  let cp = store.getSessionCheckpoint(convId);
  assert.equal(cp.lastTest?.unresolvedFailures, undefined, "broad test pass must clear ad-hoc CLI failure in SQLite checkpoint");

  // Seed a real failure, then trigger PostToolUse for dry-run commit (must NOT clear) vs real commit (MUST clear)
  store.recordVerificationResult(convId, {
    kind: "test",
    command: "npx vitest run tests/payment.test.ts",
    passed: false,
    exitCode: 1,
    summary: "payment failed",
    worktree: wsDir
  });
  store.close();

  const postEnv = {
    AGY_DART_DB_PATH: dbPath,
    AGY_DART_CONFIG_PATH: path.join(root, "nonexistent.json")
  };
  runHook(
    POST_TOOL_USE_HOOK,
    {
      conversationId: convId,
      cwd: wsDir,
      toolCall: { name: "run_command", args: { CommandLine: 'git commit --dry-run -m "dry"' } },
      toolResponse: { content: "Command exited with code 0.\nChanges to be committed:" }
    },
    postEnv
  );
  const storeAfterDry = new ContextModeStore({ dbPath });
  storeAfterDry.open();
  assert.equal(storeAfterDry.getSessionCheckpoint(convId).lastTest?.ok, false, "dry-run commit must not clear failure");
  storeAfterDry.close();

  runHook(
    POST_TOOL_USE_HOOK,
    {
      conversationId: convId,
      cwd: wsDir,
      toolCall: { name: "run_command", args: { CommandLine: 'git commit -m "fix payment"' } },
      toolResponse: { content: "Command exited with code 0.\n[main deadbee] fix payment\n 1 file changed" }
    },
    postEnv
  );
  const storeAfterCommit = new ContextModeStore({ dbPath });
  t.after(() => storeAfterCommit.close());
  storeAfterCommit.open();
  cp = storeAfterCommit.getSessionCheckpoint(convId);
  assert.equal(cp.lastTest?.ok, true, "real git commit must mark prior failure resolved in SQLite checkpoint");
  assert.equal(cp.lastTest?.unresolvedFailures, undefined);
});

test("Structural cache-audit gate: hooks/pre-invocation.mjs remains cold-boundary safe with zero mid-session dynamic systemMessage", () => {
  const src = fs.readFileSync(PRE_INVOCATION_HOOK, "utf8");
  const res = inspectHookSource(src, ".mjs");
  assert.equal(res.writesNonEmptySystemMessage, false);
  assert.equal(res.uiOnlySafe, true);
  assert.equal(res.postCompactColdBoundarySafe, true);
  assert.equal(res.injectsDynamicSystemMessage, false);
});
