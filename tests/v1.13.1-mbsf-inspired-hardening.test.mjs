import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import fs from "node:fs";
import http from "node:http";
import os from "node:os";
import path from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";
import {
  apply as applyDshPlugin,
  detectSurfaceCompaction
} from "../dsh/plugin.mjs";
import {
  bumpSessionTurnSeq,
  invalidateSessionReadCache
} from "../hooks/pre-tool-use.mjs";
import {
  applyFilterRule,
  collapseRepetitiveLogTemplates,
  MAX_FILTERED_OUTPUT_BYTES
} from "../hooks/filter-rules.mjs";
import {
  applyConsolidatedMemory,
  consolidateMemoryBankDeterministic,
  distillSessionToMemory,
  formatMemoryFileWithHeader,
  normalizePitfallAnchor,
  resolveMemoryRoot,
  verifyConsolidatedTopicTransition
} from "../context/lib/memory-bank.js";
import {
  analyzeTranscriptCache,
  extractStepMaxOutputTokens,
  formatCacheDiagMarkdown,
  resolveModelProfile
} from "../context/lib/cache-analyzer.js";
import { buildHandoffBrief, extractValidUserMessage } from "../context/lib/handoff.js";
import { ContextModeStore } from "../context/lib/store.js";
import { createTools } from "../context/lib/tools.js";
import { auditRetro, extractAuthenticUserInput } from "../scripts/retro-audit.mjs";
import {
  closeRuntimeStore,
  createStandaloneServer,
  getSidecarEventLoopDiagnostics,
  markSidecarPhase
} from "../sidecars/dashboard/server.mjs";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const ROOT = path.resolve(__dirname, "..");
const BIN = path.join(ROOT, "bin", "agy-dart.mjs");

function makeTmpDir(prefix = "agy-v1131-") {
  return fs.mkdtempSync(path.join(os.tmpdir(), prefix));
}

function rmSafe(dir) {
  try {
    fs.rmSync(dir, { recursive: true, force: true, maxRetries: 6, retryDelay: 40 });
  } catch {}
}

function createMockCordisContext(cwd) {
  const listeners = new Map();
  const ctx = {
    on(event, fn) {
      if (!listeners.has(event)) listeners.set(event, []);
      listeners.get(event).push(fn);
    },
    inject() {},
    get(service) {
      if (service === "workingDirectory") {
        return { get: () => cwd };
      }
      return undefined;
    }
  };
  async function runWaterfall(event, arg, terminal) {
    const fns = listeners.get(event) || [];
    let i = 0;
    const next = () => (i < fns.length ? fns[i++](arg, next) : terminal());
    return next();
  }
  return { ctx, runWaterfall };
}

function httpRequestJson(port, reqPath, { method = "GET", token = "", body = null } = {}) {
  return new Promise((resolve, reject) => {
    const payload = body !== null ? JSON.stringify(body) : null;
    const headers = {};
    if (token) headers["x-agy-dart-token"] = token;
    if (payload !== null) {
      headers["content-type"] = "application/json";
      headers["content-length"] = Buffer.byteLength(payload, "utf8");
    }
    const req = http.request(
      { host: "127.0.0.1", port, path: reqPath, method, headers },
      (res) => {
        let raw = "";
        res.setEncoding("utf8");
        res.on("data", (chunk) => (raw += chunk));
        res.on("end", () => {
          try {
            resolve({ status: res.statusCode, json: JSON.parse(raw) });
          } catch (err) {
            reject(new Error(`Invalid JSON (${res.statusCode}): ${raw.slice(0, 200)}`));
          }
        });
      }
    );
    req.on("error", reject);
    if (payload !== null) req.write(payload);
    req.end();
  });
}

// ============================================================================
// Batch 1 (P0): DSH surface compaction boundary & agent/pre-step turn advance
// ============================================================================
test("v1.13.1-P0: DSH O(1) surface compaction invalidates file_reads & file_snapshots, agent/pre-step advances conv_turn_seq, and missing/throwing surface stays fail-open", async (t) => {
  const dir = makeTmpDir("agy-v1131-p0-");
  t.after(() => rmSafe(dir));

  const prevCfg = process.env.AGY_DART_CONFIG_PATH;
  const prevDb = process.env.AGY_DART_DB_PATH;
  const dbPath = path.join(dir, "ctx.db");
  const cfgPath = path.join(dir, "cfg.json");
  process.env.AGY_DART_CONFIG_PATH = cfgPath;
  process.env.AGY_DART_DB_PATH = dbPath;
  t.after(() => {
    if (prevCfg === undefined) delete process.env.AGY_DART_CONFIG_PATH;
    else process.env.AGY_DART_CONFIG_PATH = prevCfg;
    if (prevDb === undefined) delete process.env.AGY_DART_DB_PATH;
    else process.env.AGY_DART_DB_PATH = prevDb;
  });

  // 1. 0-SQLite discipline: invalidateSessionReadCache & bumpSessionTurnSeq({ requireExistingDb: true }) MUST NOT create DB when absent
  assert.equal(fs.existsSync(dbPath), false);
  assert.equal(invalidateSessionReadCache("dsh-empty-sess"), 0);
  assert.equal(bumpSessionTurnSeq("dsh-empty-sess", { requireExistingDb: true }), 0);
  assert.equal(fs.existsSync(dbPath), false, "DSH maintenance helpers must preserve 0-SQLite discipline");

  // 2. Unit check: detectSurfaceCompaction strictly avoids snapshotEvents() and detects all 3 signals
  const eventMap = new Map([
    [0, { seq: 0, type: "system/message", role: "system", content: "sys" }],
    [1, { seq: 1, type: "user/message", role: "user", content: "turn 1" }],
    [2, { seq: 2, type: "assistant/message", role: "assistant", content: "reply 1" }],
    [3, { seq: 3, type: "tool/result", role: "user", content: "tool out" }],
    [10, { seq: 10, type: "message", role: "user", source: { kind: "compact-checkpoint" }, content: "<compacted-by-MBSF>summary</compacted-by-MBSF>" }],
    [20, { seq: 20, type: "message", role: "user", content: "<compacted-summary>second compact</compacted-summary>" }]
  ]);
  const makeSession = (id, nodeSeqs) => ({
    id,
    header: { cwd: dir },
    surface: { nodes: nodeSeqs.map((seq) => ({ seq })) },
    eventAt(seq) {
      return eventMap.get(seq) || null;
    },
    snapshotEvents() {
      throw new Error("FORBIDDEN: snapshotEvents() must never be called");
    }
  });

  const s0 = makeSession("s-unit", [0, 1, 2, 3]);
  const w0 = detectSurfaceCompaction(s0, null);
  assert.equal(w0.compacted, false);
  assert.deepEqual(w0.watermark, { firstNonSystemSeq: 1, lastCheckpointSeq: null, surfaceLen: 4 });

  // Normal growth -> no compaction
  const wGrow = detectSurfaceCompaction(makeSession("s-unit", [0, 1, 2, 3, 4]), w0.watermark);
  assert.equal(wGrow.compacted, false);

  // Signal A + B: MBSF checkpoint inserted and firstNonSystemSeq advanced
  const wCompact1 = detectSurfaceCompaction(makeSession("s-unit", [0, 10, 11]), wGrow.watermark);
  assert.equal(wCompact1.compacted, true);
  assert.equal(wCompact1.watermark.firstNonSystemSeq, 10);
  assert.equal(wCompact1.watermark.lastCheckpointSeq, 10);

  // Signal B alone: second <compacted-summary> checkpoint increases lastCheckpointSeq even without shrink
  const wCompact2 = detectSurfaceCompaction(makeSession("s-unit", [0, 10, 20, 21]), wCompact1.watermark);
  assert.equal(wCompact2.compacted, true);
  assert.equal(wCompact2.watermark.lastCheckpointSeq, 20);

  // Signal C alone: surfaceLen drops by >= 2 even with same firstNonSystemSeq
  const wShrink = detectSurfaceCompaction(
    {
      surface: { nodes: [{ seq: 0 }, { seq: 1 }] },
      eventAt: (seq) => eventMap.get(seq)
    },
    { firstNonSystemSeq: 1, lastCheckpointSeq: null, surfaceLen: 5 }
  );
  assert.equal(wShrink.compacted, true);
  assert.equal(wShrink.reason, "surface_shrunk");

  // Fail-open on null/broken/throwing surface
  assert.equal(detectSurfaceCompaction(null).compacted, false);
  assert.equal(
    detectSurfaceCompaction({
      get surface() {
        throw new Error("boom");
      }
    }).compacted,
    false
  );

  // 3. End-to-end DSH plugin test: read -> dedup denied -> surface compaction -> immediate allow + snapshots cleared
  fs.writeFileSync(cfgPath, JSON.stringify({ readDedup: true, diffRead: true }), "utf8");
  const sampleFile = path.join(dir, "module.js");
  fs.writeFileSync(sampleFile, "// top\n" + "export const value = '0123456789abcdef';\n".repeat(130), "utf8");

  const { ctx, runWaterfall } = createMockCordisContext(dir);
  applyDshPlugin(ctx);

  const liveSession = makeSession("dsh-compact-1", [0, 1, 2, 3]);
  const agent = { session: liveSession };

  // First read allowed -> records file_reads & file_snapshots
  const r1 = await runWaterfall(
    "tools/pre-execute",
    { name: "read", arguments: Object.freeze({ file_path: sampleFile }), agent },
    async () => ({ kind: "allow" })
  );
  assert.equal(r1.kind, "allow");

  // Second unchanged read -> dedup denied before compaction
  const r2 = await runWaterfall(
    "tools/pre-execute",
    { name: "read", arguments: Object.freeze({ file_path: sampleFile }), agent },
    async () => ({ kind: "allow" })
  );
  assert.equal(r2.kind, "deny");
  assert.match(r2.reason, /read-dedup/);

  // Verify snapshot exists in SQLite prior to compaction
  {
    const st = new ContextModeStore({ dbPath });
    try {
      st.open();
      const snapCount = st.db
        .prepare("SELECT COUNT(*) AS cnt FROM file_snapshots WHERE session_id = ?")
        .get("dsh-compact-1").cnt;
      assert.ok(snapCount >= 1, "Expected file_snapshots entry prior to compaction");
    } finally {
      st.close();
    }
  }

  // Simulate MBSF compaction advancing surface
  liveSession.surface.nodes = [{ seq: 0 }, { seq: 10 }];

  // Next read MUST succeed on first try (no Strike-1 dedup false positive) and snapshots must be cleared/re-seeded cleanly
  const r3 = await runWaterfall(
    "tools/pre-execute",
    { name: "read", arguments: Object.freeze({ file_path: sampleFile }), agent },
    async () => ({ kind: "allow" })
  );
  assert.equal(r3.kind, "allow", "Post-compaction read must pass immediately without read-dedup deny");

  // 4. agent/pre-step advances conv_turn_seq on step===1 / turn advance, skips mid-turn step>1, and stays fail-open
  const seqBefore = (() => {
    const st = new ContextModeStore({ dbPath });
    try {
      return st.getConversationTurnSeq("dsh-compact-1");
    } finally {
      st.close();
    }
  })();

  let nextCalled = 0;
  await runWaterfall("agent/pre-step", { agent, step: 1, turn: 1 }, async () => {
    nextCalled += 1;
    return "ok";
  });
  await runWaterfall("agent/pre-step", { agent, step: 2, turn: 1 }, async () => {
    nextCalled += 1;
    return "ok";
  });
  await runWaterfall("agent/pre-step", { agent, step: 1, turn: 2 }, async () => {
    nextCalled += 1;
    return "ok";
  });
  // Malformed throwing session in agent/pre-step MUST still call next()
  await runWaterfall(
    "agent/pre-step",
    {
      agent: {
        session: {
          id: "dsh-broken",
          get surface() {
            throw new Error("corrupt surface");
          }
        }
      },
      step: 1
    },
    async () => {
      nextCalled += 1;
      return "ok";
    }
  );
  assert.equal(nextCalled, 4);

  const seqAfter = (() => {
    const st = new ContextModeStore({ dbPath });
    try {
      return st.getConversationTurnSeq("dsh-compact-1");
    } finally {
      st.close();
    }
  })();
  assert.equal(seqAfter, seqBefore + 2, "conv_turn_seq must advance once per turn (turn 1 & turn 2, not step 2)");

  // Direct helper bumpSessionTurnSeq sanity
  assert.equal(bumpSessionTurnSeq("dsh-compact-1"), seqAfter + 1);
  assert.equal(bumpSessionTurnSeq(""), 0);

  // Bounded session watermark cache (256 FIFO cap) handles >260 sessions cleanly
  for (let i = 0; i < 265; i++) {
    const sess = makeSession(`dsh-fifo-${i}`, [0, 1, 2]);
    await runWaterfall("agent/pre-step", { agent: { session: sess }, step: 2 }, async () => "ok");
  }
});

// ============================================================================
// Batch 2 (P1): Memory Bank slot upsert, pitfall folding, deterministic prune & semantic gate
// ============================================================================
test("v1.13.1-P1-Memory: slot upsert (sessions/decisions), pitfall ×N folding, deterministic prune, semantic gate & CLI memory prune", (t) => {
  const tmp = makeTmpDir("agy-v1131-mem-");
  t.after(() => rmSafe(tmp));

  const ws = path.join(tmp, "repo");
  const memDir = path.join(ws, "memory");
  const brainRoot = path.join(tmp, "brain");
  const dbPath = path.join(tmp, "context.db");
  fs.mkdirSync(path.join(ws, "src"), { recursive: true });
  fs.mkdirSync(path.join(brainRoot, "conv-upsert-1"), { recursive: true });
  fs.writeFileSync(path.join(ws, "src", "alive.js"), "export const alive = true;\n", "utf8");
  fs.writeFileSync(path.join(ws, "src", "other.js"), "export const other = true;\n", "utf8");

  const cfg = { memoryBank: true, memoryAutoDistill: true, memoryDir: memDir };

  // Verify normalizePitfallAnchor strips volatile line numbers, timestamps, durations, UUIDs, temp dirs
  const a1 = normalizePitfallAnchor(
    "AssertionError at src/auth.js:42:9 after 123.5ms [550e8400-e29b-41d4-a716-446655440000] in C:\\Users\\Admin\\AppData\\Local\\Temp\\run-1\\a.json at 2026-11-28T10:00:00Z"
  );
  const a2 = normalizePitfallAnchor(
    "AssertionError at src/auth.js:99:1 after 980ms [123e4567-e89b-12d3-a456-426614174000] in C:\\Users\\Admin\\AppData\\Local\\Temp\\run-9\\b.json at 2026-11-30T22:15:30Z"
  );
  assert.equal(a1, a2);

  // 1. Multi-round Stop/handoff on SAME conversation supersedes sessions.md & decisions.md in-place
  fs.writeFileSync(
    path.join(brainRoot, "conv-upsert-1", "implementation_plan.md"),
    "# Draft Plan V1\n\n## Decisions\n- Draft decision alpha one two three.\n",
    "utf8"
  );
  const d1 = distillSessionToMemory({
    workspaceDir: ws,
    sessionId: "conv-upsert-1",
    conversationId: "conv-upsert-1",
    trigger: "stop",
    brainRoots: [brainRoot],
    checkpoint: {
      modifiedFiles: ["src/alive.js"],
      lastTest: {
        ok: false,
        command: "npm test -- auth.test.mjs",
        exitCode: 1,
        failureExcerpt: "AssertionError: token expired at src/alive.js:12:4 after 45ms [550e8400-e29b-41d4-a716-446655440000]"
      }
    },
    cfg,
    syncFts: false,
    nowFn: () => Date.parse("2026-11-28T10:00:00Z")
  });
  assert.equal(d1.ok, true);
  assert.equal(d1.changed, true);

  // Another session written in between so we verify conv-upsert-1 moves to tail on supersede
  const dOther = distillSessionToMemory({
    workspaceDir: ws,
    sessionId: "conv-other-2",
    conversationId: "conv-other-2",
    trigger: "stop",
    checkpoint: { modifiedFiles: ["src/other.js"] },
    cfg,
    syncFts: false,
    nowFn: () => Date.parse("2026-11-29T10:00:00Z")
  });
  assert.equal(dOther.ok, true);

  // Revise plan + second Stop on conv-upsert-1 + same pitfall error on different line/date -> supersedes & folds ×2
  fs.writeFileSync(
    path.join(brainRoot, "conv-upsert-1", "implementation_plan.md"),
    "# Revised Plan V2\n\n## Decisions\n- Final approved decision beta four five six.\n",
    "utf8"
  );
  const d2 = distillSessionToMemory({
    workspaceDir: ws,
    sessionId: "conv-upsert-1",
    conversationId: "conv-upsert-1",
    trigger: "handoff",
    brainRoots: [brainRoot],
    checkpoint: {
      modifiedFiles: ["src/alive.js", "src/other.js"],
      lastTest: {
        ok: false,
        command: "npm test -- auth.test.mjs",
        exitCode: 1,
        failureExcerpt: "AssertionError: token expired at src/alive.js:88:9 after 310ms [123e4567-e89b-12d3-a456-426614174000]"
      }
    },
    cfg,
    syncFts: false,
    nowFn: () => Date.parse("2026-11-30T10:00:00Z")
  });
  assert.equal(d2.ok, true);
  assert.equal(d2.changed, true);

  const sessionsMd = fs.readFileSync(path.join(memDir, "topics", "sessions.md"), "utf8");
  const decisionsMd = fs.readFileSync(path.join(memDir, "topics", "decisions.md"), "utf8");
  const pitfallsMd = fs.readFileSync(path.join(memDir, "topics", "pitfalls.md"), "utf8");

  // sessions.md: only 1 entry for conv-upsert-1 (not stacked), moved AFTER conv-other-2
  const upsertMatches = sessionsMd.match(/conv=conv-ups/g) || [];
  assert.equal(upsertMatches.length, 1, "Same conversation must overwrite in-place instead of stacking");
  assert.ok(
    sessionsMd.indexOf("conv=conv-oth") < sessionsMd.indexOf("conv=conv-ups"),
    "Updated session slot must move to tail"
  );

  // decisions.md: Revised Plan V2 overwrote Draft Plan V1 in-place
  assert.equal(decisionsMd.includes("Draft Plan V1"), false);
  assert.ok(decisionsMd.includes("Revised Plan V2"));

  // pitfalls.md: folded into 1 entry with preserved first date 2026-11-28 and Occurrences ×2
  assert.equal((pitfallsMd.match(/^### /gm) || []).length, 1, "Recurring pitfall must fold in-place");
  assert.match(pitfallsMd, /^### 2026-11-28 · /m);
  assert.match(pitfallsMd, /- \*\*Occurrences\*\*: ×2 \(first 2026-11-28, last 2026-11-30\)/);

  // Exact same re-run remains strictly idempotent (changed: false)
  const d2Repeat = distillSessionToMemory({
    workspaceDir: ws,
    sessionId: "conv-upsert-1",
    conversationId: "conv-upsert-1",
    trigger: "handoff",
    brainRoots: [brainRoot],
    checkpoint: {
      modifiedFiles: ["src/alive.js", "src/other.js"],
      lastTest: {
        ok: false,
        command: "npm test -- auth.test.mjs",
        exitCode: 1,
        failureExcerpt: "AssertionError: token expired at src/alive.js:88:9 after 310ms [123e4567-e89b-12d3-a456-426614174000]"
      }
    },
    cfg,
    syncFts: false,
    nowFn: () => Date.parse("2026-11-30T10:00:00Z")
  });
  assert.equal(d2Repeat.changed, false);

  // 2. verifyConsolidatedTopicTransition fail-closed semantic gate tests
  const beforeSample = [
    "# Topic: sessions",
    "",
    "User handwritten preamble MUST NOT CHANGE.",
    "",
    "<!-- agy-dart:auto-entries -->",
    "",
    "### 2026-11-29 · keep me",
    "<!-- entry:aaaaaaaaaaaa -->",
    "- **Context**: trigger=stop | conv=keep0001",
    "",
    "## User Postamble",
    "- Keep my manual footer verbatim."
  ].join("\n");

  // Rejects preamble tampering
  const badPreamble = verifyConsolidatedTopicTransition(
    beforeSample,
    beforeSample.replace("MUST NOT CHANGE", "TAMPERED")
  );
  assert.equal(badPreamble.ok, false);
  assert.ok(badPreamble.violations.includes("preamble_modified"));

  // Rejects postamble tampering
  const badPostamble = verifyConsolidatedTopicTransition(
    beforeSample,
    beforeSample.replace("Keep my manual footer verbatim.", "Deleted.")
  );
  assert.equal(badPostamble.ok, false);
  assert.ok(badPostamble.violations.includes("postamble_modified"));

  // Rejects hollowed ### entry
  const hollowed = [
    "# Topic: sessions",
    "",
    "User handwritten preamble MUST NOT CHANGE.",
    "",
    "<!-- agy-dart:auto-entries -->",
    "",
    "### 2026-11-29 · keep me",
    "<!-- entry:aaaaaaaaaaaa -->",
    "",
    "## User Postamble",
    "- Keep my manual footer verbatim."
  ].join("\n");
  const badHollow = verifyConsolidatedTopicTransition(beforeSample, hollowed);
  assert.equal(badHollow.ok, false);
  assert.ok(badHollow.violations.includes("hollow_entry"));

  // Rejects unredacted secret
  const withSecret = beforeSample.replace(
    "conv=keep0001",
    "sk-ant-api03-DDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDD"
  );
  const badSecret = verifyConsolidatedTopicTransition(beforeSample, withSecret, { allowGrowthBytes: 200 });
  assert.equal(badSecret.ok, false);
  assert.ok(badSecret.violations.includes("unredacted_secret"));

  // applyConsolidatedMemory also blocks hollowed content with semantic_gate_failed
  const applyHollow = applyConsolidatedMemory({
    workspaceDir: ws,
    topic: "decisions",
    content: "# Topic: decisions\n\n### 2026-11-30 · Empty\n<!-- entry:1234567890ab -->\n",
    cfg
  });
  assert.equal(applyHollow.ok, false);
  assert.equal(applyHollow.reason, "semantic_gate_failed");

  // 3. consolidateMemoryBankDeterministic: dryRun + live write + user preamble/postamble byte-exact + partial live path kept + >30d evicted + dead paths evicted
  // The CLI uses the real clock. Give both paths the same session ages.
  const pruneNow = Date.now();
  const daysAgo = (days) => new Date(pruneNow - days * 86_400_000).toISOString().slice(0, 10);
  const customSessions = [
    "# Topic: sessions",
    "",
    "USER PREAMBLE: exact bytes preserved 100%.",
    "",
    "<!-- agy-dart:auto-entries -->",
    "",
    `### ${daysAgo(60)} · old milestone beyond 30d`,
    "<!-- entry:111111111111 -->",
    "- **Context**: trigger=stop | conv=old00001",
    "- **Modified (1)**: `src/alive.js`",
    "",
    `### ${daysAgo(5)} · legacy conv dup 1`,
    "<!-- entry:222222222222 -->",
    "- **Context**: trigger=stop | conv=dup99999",
    "- **Modified (1)**: `src/alive.js`",
    "",
    `### ${daysAgo(1)} · legacy conv dup 2 (latest)`,
    "<!-- entry:333333333333 -->",
    "- **Context**: trigger=handoff | conv=dup99999",
    "- **Modified (2)**: `src/alive.js`, `src/missing-one.js`",
    "",
    `### ${daysAgo(1)} · all referenced files deleted`,
    "<!-- entry:444444444444 -->",
    "- **Context**: trigger=stop | conv=dead1111",
    "- **Modified (2)**: `src/gone-a.js`, `src/gone-b.js`",
    "",
    "## Manual Notes",
    "- Hand-authored postamble stays byte-for-byte identical."
  ].join("\n");
  const sessionsFilePath = path.join(memDir, "topics", "sessions.md");
  fs.writeFileSync(
    sessionsFilePath,
    formatMemoryFileWithHeader(customSessions, { rev: 5, workspaceSlug: "repo" }),
    "utf8"
  );
  const beforeDisk = fs.readFileSync(sessionsFilePath, "utf8");

  const dryRes = consolidateMemoryBankDeterministic({
    workspaceDir: ws,
    cfg,
    staleDays: 30,
    dryRun: true,
    nowFn: () => pruneNow
  });
  assert.equal(dryRes.ok, true);
  assert.equal(dryRes.dryRun, true);
  assert.equal(dryRes.changed, true);
  assert.ok(dryRes.savedBytes > 0);
  assert.equal(fs.readFileSync(sessionsFilePath, "utf8"), beforeDisk, "dryRun must not mutate disk");

  // Live CLI `memory prune --dry-run --json` and live `memory prune --json` (and alias `auto`)
  const cliDry = spawnSync(
    process.execPath,
    [BIN, "memory", "prune", "--workspace", ws, "--memory-dir", memDir, "--dry-run", "--json"],
    { encoding: "utf8", windowsHide: true }
  );
  assert.equal(cliDry.status, 0, cliDry.stderr);
  assert.equal(cliDry.stderr, "", "CLI memory prune must emit 0 bytes stderr");
  const cliDryJson = JSON.parse(cliDry.stdout);
  assert.equal(cliDryJson.ok, true);
  assert.equal(cliDryJson.dryRun, true);
  assert.equal(cliDryJson.changed, true);
  assert.equal(fs.readFileSync(sessionsFilePath, "utf8"), beforeDisk);

  const cliApply = spawnSync(
    process.execPath,
    [BIN, "memory", "auto", "--workspace", ws, "--memory-dir", memDir, "--db", dbPath, "--json"],
    { encoding: "utf8", windowsHide: true }
  );
  assert.equal(cliApply.status, 0, cliApply.stderr);
  assert.equal(cliApply.stderr, "");
  const cliApplyJson = JSON.parse(cliApply.stdout);
  assert.equal(cliApplyJson.ok, true);
  assert.equal(cliApplyJson.changed, true);
  assert.ok(cliApplyJson.savedBytes > 0);

  const afterDisk = fs.readFileSync(sessionsFilePath, "utf8");
  assert.ok(afterDisk.includes("USER PREAMBLE: exact bytes preserved 100%."));
  assert.ok(afterDisk.includes("## Manual Notes\n- Hand-authored postamble stays byte-for-byte identical."));
  assert.equal(afterDisk.includes("old milestone beyond 30d"), false, ">30d session must be evicted");
  assert.equal(afterDisk.includes("legacy conv dup 1"), false, "Older duplicate conv= must be pruned");
  assert.ok(afterDisk.includes("legacy conv dup 2 (latest)"), "Entry with 1 surviving + 1 missing file must be conservatively kept");
  assert.equal(afterDisk.includes("all referenced files deleted"), false, "Entry whose all referenced files vanished must be removed");

  // Legacy pitfalls without `slot:` sharing normalized anchor also fold via consolidateMemoryBankDeterministic
  const legacyPitfalls = [
    "# Topic: pitfalls",
    "",
    "<!-- agy-dart:auto-entries -->",
    "",
    "### 2026-11-20 · test failure: npm test",
    "<!-- entry:aaaa11111111 -->",
    "- **Check**: TEST FAIL (exit 1) `npm test`",
    "- **Root Cause Anchor**: ETIMEDOUT connecting to db at src/db.js:12:4 after 50ms",
    "",
    "### 2026-11-28 · test failure: npm test",
    "<!-- entry:bbbb22222222 -->",
    "- **Check**: TEST FAIL (exit 1) `npm test`",
    "- **Root Cause Anchor**: ETIMEDOUT connecting to db at src/db.js:99:1 after 120ms"
  ].join("\n");
  const pitfallsPath = path.join(memDir, "topics", "pitfalls.md");
  fs.writeFileSync(pitfallsPath, formatMemoryFileWithHeader(legacyPitfalls, { rev: 2, workspaceSlug: "repo" }), "utf8");
  const pitPrune = consolidateMemoryBankDeterministic({
    workspaceDir: ws,
    cfg,
    dryRun: false,
    syncFts: false,
    nowFn: () => Date.parse("2026-11-30T12:00:00Z")
  });
  assert.equal(pitPrune.ok, true);
  assert.ok(pitPrune.mergedCount >= 1);
  const prunedPit = fs.readFileSync(pitfallsPath, "utf8");
  assert.equal((prunedPit.match(/^### /gm) || []).length, 1);
  assert.match(prunedPit, /- \*\*Occurrences\*\*: ×2 \(first 2026-11-20, last 2026-11-28\)/);

  // Mixed pre-upgrade (slot-less) + post-upgrade (slotted) pitfall entries fold seamlessly on prune
  const mixedPitfalls = [
    "# Topic: pitfalls",
    "",
    "## Auto-Distilled Entries",
    "",
    "### 2026-11-25 · test failure: npm test -- auth.test.mjs",
    "<!-- entry:cccc11111111 -->",
    "- **Check**: TEST FAIL (exit 1) `npm test -- auth.test.mjs`",
    "- **Root Cause Anchor**: AssertionError: token expired at src/auth.js:12:4 after 45ms"
  ].join("\n");
  fs.writeFileSync(pitfallsPath, formatMemoryFileWithHeader(mixedPitfalls, {
    rev: 1, workspaceSlug: "repo", workspaceHash: resolveMemoryRoot(ws, cfg).workspaceHash
  }), "utf8");
  distillSessionToMemory({
    workspaceDir: ws,
    sessionId: "conv-post-upgrade",
    conversationId: "conv-post-upgrade",
    trigger: "stop",
    checkpoint: {
      lastTest: {
        ok: false,
        command: "npm test -- auth.test.mjs",
        exitCode: 1,
        failureExcerpt: "AssertionError: token expired at src/auth.js:88:9 after 310ms"
      }
    },
    cfg,
    syncFts: false,
    nowFn: () => Date.parse("2026-11-30T12:00:00Z")
  });
  const mixedPrune = consolidateMemoryBankDeterministic({
    workspaceDir: ws,
    cfg,
    dryRun: false,
    syncFts: false,
    nowFn: () => Date.parse("2026-11-30T12:00:00Z")
  });
  assert.equal(mixedPrune.ok, true);
  assert.equal(mixedPrune.mergedCount, 1);
  const mixedAfter = fs.readFileSync(pitfallsPath, "utf8");
  assert.equal((mixedAfter.match(/^### /gm) || []).length, 1);
  assert.match(mixedAfter, /- \*\*Occurrences\*\*: ×2 \(first 2026-11-25, last 2026-11-30\)/);

  // Dateless pitfall 3x merge increments cleanly to ×3 without duplicating Occurrences lines
  const datelessPit = [
    "# Topic: pitfalls",
    "",
    "<!-- agy-dart:auto-entries -->",
    "",
    "### flaky timeout",
    "<!-- entry:dddd11111111 slot:pitfall:abcdef012345 -->",
    "- **Error**: ETIMEDOUT at db.js:1",
    "",
    "### flaky timeout",
    "<!-- entry:dddd22222222 slot:pitfall:abcdef012345 -->",
    "- **Error**: ETIMEDOUT at db.js:2",
    "",
    "### flaky timeout",
    "<!-- entry:dddd33333333 slot:pitfall:abcdef012345 -->",
    "- **Error**: ETIMEDOUT at db.js:3"
  ].join("\n");
  fs.writeFileSync(pitfallsPath, formatMemoryFileWithHeader(datelessPit, { rev: 1, workspaceSlug: "repo" }), "utf8");
  const datelessPrune = consolidateMemoryBankDeterministic({
    workspaceDir: ws,
    cfg,
    dryRun: false,
    syncFts: false
  });
  assert.equal(datelessPrune.ok, true);
  assert.equal(datelessPrune.mergedCount, 2);
  const datelessAfter = fs.readFileSync(pitfallsPath, "utf8");
  assert.match(datelessAfter, /- \*\*Occurrences\*\*: ×3 \(first unknown, last unknown\)/);
  assert.equal((datelessAfter.match(/\*\*Occurrences\*\*/g) || []).length, 1);
});

// ============================================================================
// Batch 3 (P1): CLI non-contiguous template clustering + multi-line block folding
// ============================================================================
test("v1.13.1-P1-CLI: collapseRepetitiveLogTemplates folds interleaved lines & multi-line stack blocks, protects anchors, exempts git-diff, prevents bloat & caps <= 8.8 KB", () => {
  // 1. Interleaved single-line templates + multi-line stack blocks + protected error anchor & test summary
  const uniqueLabels = ["alpha", "bravo", "charlie", "delta", "echo", "foxtrot"];
  const logLines = ["Starting build verification..."];
  for (let i = 1; i <= 6; i++) {
    logLines.push(`INFO stage-${uniqueLabels[i - 1]}-begin`);
    logLines.push(`2026-11-30T10:00:0${i}Z WARN retry pool connection #${i} took ${100 + i * 17}ms (req 550e8400-e29b-41d4-a716-44665544000${i})`);
    logLines.push(`    at acquireConnection (src/db/pool.js:${10 + i}:5) [0x7fff000${i}]`);
    logLines.push(`    at executeQuery (src/db/query.js:${40 + i}:9)`);
    logLines.push(`INFO stage-${uniqueLabels[i - 1]}-mid`);
    logLines.push(`INFO worker-${i} heartbeat processed ${i * 10} records in ${5 + i}ms`);
    logLines.push(`INFO stage-${uniqueLabels[i - 1]}-end`);
  }
  logLines.push("TypeError: UNIQUE_ROOT_CAUSE_ANCHOR cannot read property 'id' of undefined");
  logLines.push("ℹ tests 42");
  logLines.push("ℹ fail 1");

  const folded = collapseRepetitiveLogTemplates(logLines.join("\n"));
  assert.equal(folded.folded, true);
  assert.ok(folded.foldedBytes < folded.rawBytes);
  assert.ok(folded.blockGroupsFolded >= 1, "Must fold repeating 3-line stack block");
  assert.ok(folded.lineGroupsFolded >= 1, "Must fold interleaved heartbeat single-line template");
  assert.match(folded.text, /\.\.\. \[similar block repeated ×6 total/);
  assert.match(folded.text, /\.\.\. \[×4 similar lines folded\]/);
  assert.ok(folded.text.includes("UNIQUE_ROOT_CAUSE_ANCHOR"), "Must protect unique failure anchor");
  assert.ok(folded.text.includes("ℹ tests 42"), "Must protect TEST_TOTAL_LINE");
  assert.ok(folded.text.includes("ℹ fail 1"), "Must protect TEST_TOTAL_LINE");

  // 2. Anti-bloat guard: short text where folding would NOT shrink enough stays verbatim
  const tiny = ["ping 1", "ping 2", "ping 3", "ping 4"].join("\n");
  const tinyRes = collapseRepetitiveLogTemplates(tiny);
  assert.equal(tinyRes.folded, false);
  assert.equal(tinyRes.text, tiny);

  // 3. applyFilterRule integrates template-folded cleanly & stays strictly <= 8.8 KB UTF-8
  const hugeFailLog = [
    ...Array.from(
      { length: 140 },
      (_, i) =>
        `2026-11-30T11:00:00Z WARN retrying upstream socket attempt=${i} latency=${200 + i}ms id=550e8400-e29b-41d4-a716-44665544${String(i).padStart(4, "0")}\n` +
        `    at dialSocket (src/net/client.js:${100 + i}:7)\n` +
        `    at sendRpc (src/net/rpc.js:${200 + i}:11)`
    ),
    "AssertionError: CRITICAL_MIDDLE_ERROR_TOKEN expected 200 got 503",
    "ℹ tests 10",
    "ℹ fail 1"
  ].join("\n");
  const applied = applyFilterRule("test-runner", hugeFailLog, "", 1);
  assert.equal(applied.wasFiltered, true);
  assert.ok(applied.filteredBytes <= MAX_FILTERED_OUTPUT_BYTES);
  assert.ok(Buffer.byteLength(applied.filteredText, "utf8") <= 8800);
  assert.ok(applied.filteredText.includes("template-folded"), "Footer must record template-folded");
  assert.match(applied.filteredText, /\.\.\. \[similar block repeated ×140 total/, "Contiguous 3-line stack repeats must fold at exact minimal period ×140 without partial-period slicing");
  assert.ok(applied.filteredText.includes("CRITICAL_MIDDLE_ERROR_TOKEN"));

  // 4. git-diff is explicitly exempted from template folding
  const hugeDiff = [
    "diff --git a/src/repetitive.js b/src/repetitive.js",
    "--- a/src/repetitive.js",
    "+++ b/src/repetitive.js",
    "@@ -1,120 +1,120 @@",
    ...Array.from({ length: 120 }, (_, i) => `+const row_${i} = computeValue(${i}, "payload_${"x".repeat(50)}");`)
  ].join("\n");
  const diffRes = applyFilterRule("git-diff", hugeDiff, "", 0, { command: "git diff" });
  assert.equal(diffRes.filteredText.includes("template-folded"), false, "git-diff must bypass template folding");
  assert.equal(diffRes.filteredText.includes("similar lines folded"), false);

  // git-status is also exempted from template folding
  const hugeStatus = Array.from({ length: 240 }, (_, i) => ` M src/modules/generated_file_${i}_with_long_name_for_budget.js`).join("\n");
  const statusRes = applyFilterRule("git-status", hugeStatus, "", 0, { command: "git status --short" });
  assert.equal(statusRes.filteredText.includes("template-folded"), false, "git-status must bypass template folding");

  // Short passing test log keeps zero-overhead fast path untouched
  const shortPass = "✔ suite passed in 12ms\nℹ tests 4\nℹ pass 4\nℹ fail 0\n";
  const shortRes = applyFilterRule("test-runner", shortPass, "", 0);
  assert.equal(shortRes.wasFiltered, false);
  assert.equal(shortRes.filteredText, shortPass);
});

// ============================================================================
// Batch 4 (P1): Effective input window deducting maxOutputTokens & deepseek-1m
// ============================================================================
test("v1.13.1-P1-Window: deepseek-1m deducts 256k reserved output, extractStepMaxOutputTokens & analyzeTranscriptCache adjust watermarks, and existing profiles stay zero-drift", () => {
  // 1. deepseek-1m defaults to 1M window, 256k reserved output, 744k effective input window
  const ds1m = resolveModelProfile("deepseek-v4-1m");
  assert.equal(ds1m.id, "deepseek-1m");
  assert.equal(ds1m.windowTokens, 1000000);
  assert.equal(ds1m.reservedOutputTokens, 256000);
  assert.equal(ds1m.effectiveInputWindowTokens, 744000);
  assert.equal(ds1m.warnTokens, Math.round(744000 * 0.65));
  assert.equal(ds1m.criticalTokens, Math.round(744000 * 0.80));
  assert.equal(ds1m.ttlSec, 600);

  // 2. Existing profiles retain zero drift (reservedOutputTokens === 0)
  const gpt4o = resolveModelProfile("gpt-4o");
  assert.equal(gpt4o.windowTokens, 128000);
  assert.equal(gpt4o.reservedOutputTokens, 0);
  assert.equal(gpt4o.effectiveInputWindowTokens, 128000);
  assert.equal(gpt4o.warnTokens, Math.round(128000 * 0.65));

  const claude1m = resolveModelProfile("claude-sonnet-4-5-1m");
  assert.equal(claude1m.windowTokens, 1000000);
  assert.equal(claude1m.reservedOutputTokens, 0);
  assert.equal(claude1m.effectiveInputWindowTokens, 1000000);

  const gem4 = resolveModelProfile("gemini-4-neon-xhigh");
  assert.equal(gem4.windowTokens, 512000);
  assert.equal(gem4.reservedOutputTokens, 0);
  assert.equal(gem4.effectiveInputWindowTokens, 512000);

  const ds128 = resolveModelProfile("deepseek-chat");
  assert.equal(ds128.id, "deepseek-128k");
  assert.equal(ds128.windowTokens, 128000);
  assert.equal(ds128.reservedOutputTokens, 0);
  assert.equal(ds128.effectiveInputWindowTokens, 128000);

  // Explicit maxOutputTokens override honored when > 0 and < 50% window, ignored when >= 50%
  const gpt4oCustom = resolveModelProfile("gpt-4o", { maxOutputTokens: 16384 });
  assert.equal(gpt4oCustom.reservedOutputTokens, 16384);
  assert.equal(gpt4oCustom.effectiveInputWindowTokens, 128000 - 16384);
  const gpt4oInvalid = resolveModelProfile("gpt-4o", { maxOutputTokens: 70000 });
  assert.equal(gpt4oInvalid.reservedOutputTokens, 0);

  // 3. extractStepMaxOutputTokens covers top-level & nested config containers
  assert.equal(extractStepMaxOutputTokens({ max_output_tokens: 32768 }), 32768);
  assert.equal(extractStepMaxOutputTokens({ model_config: { default_max_tokens: 64000 } }), 64000);
  assert.equal(extractStepMaxOutputTokens({ modelConfig: { maxOutputTokens: 16384 } }), 16384);
  assert.equal(extractStepMaxOutputTokens({ metadata: { defaultMaxTokens: 8192 } }), 8192);
  assert.equal(extractStepMaxOutputTokens({ config: { max_output_tokens: 0 } }), null);

  // 4. analyzeTranscriptCache triggers warn/critical against effectiveInputWindowTokens & annotates Markdown
  const diagWarn = analyzeTranscriptCache([
    {
      step_index: 1,
      type: "PLANNER_RESPONSE",
      created_at: "2026-11-30T10:00:00Z",
      model: "deepseek-v4-1m",
      input_tokens: 500000,
      cache_read_tokens: 0,
      output_tokens: 500
    }
  ]);
  // 500k < 650k (65% of 1M), BUT 500k >= 483.6k (65% of 744k effective input window) -> MUST be "warn"!
  assert.equal(diagWarn.modelProfile.id, "deepseek-1m");
  assert.equal(diagWarn.modelProfile.reservedOutputTokens, 256000);
  assert.equal(diagWarn.modelProfile.effectiveInputWindowTokens, 744000);
  assert.equal(diagWarn.watermark, "warn");
  assert.equal(diagWarn.contextUtilization, Number((500000 / 744000).toFixed(4)));
  const md = formatCacheDiagMarkdown(diagWarn);
  assert.match(md, /eff 744k \/ -256k out/);

  // Transcript step max_output_tokens triggers critical earlier on 200k model (200k - 64k = 136k -> critical @ 108.8k)
  const diagCrit = analyzeTranscriptCache([
    {
      step_index: 1,
      type: "PLANNER_RESPONSE",
      created_at: "2026-11-30T10:00:00Z",
      model: "claude-sonnet-4-5",
      model_config: { max_output_tokens: 64000 },
      input_tokens: 112000,
      cache_read_tokens: 0,
      output_tokens: 400
    }
  ]);
  assert.equal(diagCrit.modelProfile.reservedOutputTokens, 64000);
  assert.equal(diagCrit.modelProfile.effectiveInputWindowTokens, 136000);
  assert.equal(diagCrit.watermark, "critical");
});

// ============================================================================
// Batch 5 (P2): DSH positive user-source whitelist + Sidecar/ctx_doctor event loop diagnostics
// ============================================================================
test("v1.13.1-P2: DSH source.kind positive whitelist blocks all 23 non-human wrappers & notice/relay while allowing kind:'user' and legacy transcripts", () => {
  const nonHumanKinds = [
    "tool-jobs",
    "subagent-settled",
    "agent-message",
    "user-approval",
    "tool-goal",
    "compact-checkpoint",
    "skill-catalog",
    "runtime-context",
    "session-resume",
    "cron-trigger",
    "file-watcher",
    "memory-inject",
    "hook-notice",
    "system-reminder",
    "permission-prompt",
    "plan-approval",
    "background-task",
    "mcp-notification",
    "ide-selection",
    "workspace-sync",
    "auto-retry",
    "telemetry-ping",
    "tool-output-relay"
  ];
  assert.equal(nonHumanKinds.length, 23);

  for (const kind of nonHumanKinds) {
    const step = {
      role: "user",
      source: { kind },
      content: "不对，不要改这个接口，立即回退！"
    };
    assert.equal(extractValidUserMessage(step, "tail", 0), null, `handoff must reject source.kind=${kind}`);
    assert.equal(extractAuthenticUserInput(step), "", `retro-audit must reject source.kind=${kind}`);
  }

  // Reject form === "notice" or "relay" even if kind === "user"
  for (const form of ["notice", "relay", "NOTICE", "Relay"]) {
    const step = {
      role: "user",
      source: { kind: "user", form },
      content: "Stop and revert that change"
    };
    assert.equal(extractValidUserMessage(step, "tail", 0), null);
    assert.equal(extractAuthenticUserInput(step), "");
  }

  // Allow genuine DSH human user input (`source.kind === "user"`)
  const realDshStep = {
    role: "user",
    source: { kind: "user", form: "message" },
    content: "Please keep backward compatibility for memory-bank."
  };
  const handoffMsg = extractValidUserMessage(realDshStep, "head", 0);
  assert.ok(handoffMsg);
  assert.match(handoffMsg.rawRedacted, /backward compatibility/);
  assert.match(extractAuthenticUserInput(realDshStep), /backward compatibility/);

  // Zero impact on Antigravity / Claude / Codex transcripts without `step.source`
  const legacyStep = {
    type: "USER_INPUT",
    content: "Refactor cache profiles cleanly"
  };
  assert.ok(extractValidUserMessage(legacyStep, "head", 0));
  assert.equal(extractAuthenticUserInput(legacyStep), "Refactor cache profiles cleanly");

  // End-to-end retro-audit ignores DSH non-human correction-like wrappers
  const tmp = makeTmpDir("agy-v1131-retro-");
  try {
    const ws = path.join(tmp, "ws");
    const brainRoot = path.join(tmp, "brain");
    const logDir = path.join(brainRoot, "dsh-conv-1", ".system_generated", "logs");
    fs.mkdirSync(ws, { recursive: true });
    fs.mkdirSync(logDir, { recursive: true });
    const steps = [
      { step_index: 0, type: "SYSTEM_MESSAGE", content: `[agy-dart startup snapshot] Workspace: ${ws}` },
      { step_index: 1, role: "user", source: { kind: "tool-jobs" }, content: "wrong! don't do that, revert immediately!" },
      { step_index: 2, role: "user", source: { kind: "user", form: "notice" }, content: "不对，不要这样改，马上回退！" },
      { step_index: 3, role: "user", source: { kind: "user" }, content: "继续完成文档更新即可。" }
    ];
    fs.writeFileSync(path.join(logDir, "transcript.jsonl"), steps.map((s) => JSON.stringify(s)).join("\n") + "\n", "utf8");
    const retro = auditRetro({
      workspaceDir: ws,
      brainRoots: [brainRoot],
      days: 7,
      nowFn: () => Date.now()
    });
    assert.equal(retro.ok, true);
    assert.equal(
      retro.friction_signals.user_corrections.length,
      0,
      "Non-human DSH wrappers must never be counted as human corrections"
    );

    const handoff = buildHandoffBrief({
      cwd: ws,
      conversationId: "dsh-conv-1",
      brainRoots: [brainRoot]
    });
    assert.equal(handoff.markdown.includes("revert immediately"), false);
  } finally {
    rmSafe(tmp);
  }
});

test("v1.13.1-P2: Sidecar /api/stats & /api/doctor expose compact eventLoop diagnostics and ctx_doctor respects <= 8.4 KB invariant", async (t) => {
  const tmp = makeTmpDir("agy-v1131-el-");
  t.after(() => {
    closeRuntimeStore();
    rmSafe(tmp);
  });

  const dbPath = path.join(tmp, "ctx.db");
  const prevDb = process.env.AGY_DART_DB_PATH;
  process.env.AGY_DART_DB_PATH = dbPath;
  t.after(() => {
    if (prevDb === undefined) delete process.env.AGY_DART_DB_PATH;
    else process.env.AGY_DART_DB_PATH = prevDb;
  });

  // 1. markSidecarPhase records > 100ms slow phases and ignores <= 100ms phases
  markSidecarPhase("slow-sync-phase", 145.6);
  markSidecarPhase("fast-op", 12.4);
  markSidecarPhase("boundary-op", 100);
  const elDiag = getSidecarEventLoopDiagnostics();
  assert.equal(typeof elDiag.p50Ms, "number");
  assert.equal(typeof elDiag.p95Ms, "number");
  assert.equal(typeof elDiag.maxMs, "number");
  assert.equal(elDiag.lastSlowPhase, "slow-sync-phase");
  assert.equal(elDiag.lastSlowMs, 145.6);
  assert.ok(typeof elDiag.lastSlowAt === "string" && elDiag.lastSlowAt.length > 0);

  // 2. Standalone Sidecar /api/stats & /api/doctor expose diagnostics.eventLoop and eventLoop
  const authToken = "tok-v1131-test";
  const server = createStandaloneServer({ csrfToken: authToken });
  await new Promise((resolve) => server.listen(0, "127.0.0.1", resolve));
  t.after(async () => {
    await new Promise((resolve) => server.close(resolve));
    closeRuntimeStore();
  });
  const port = server.address().port;

  // Brief wait so event loop monitor collects samples cleanly
  await new Promise((r) => setTimeout(r, 40));

  const statsRes = await httpRequestJson(port, "/api/stats", { token: authToken });
  assert.equal(statsRes.status, 200);
  assert.ok(statsRes.json?.diagnostics?.eventLoop, "/api/stats must expose diagnostics.eventLoop");
  assert.equal(typeof statsRes.json.diagnostics.eventLoop.p50Ms, "number");
  assert.equal(typeof statsRes.json.diagnostics.eventLoop.p95Ms, "number");
  assert.equal(typeof statsRes.json.diagnostics.eventLoop.maxMs, "number");
  assert.equal(statsRes.json.diagnostics.eventLoop.lastSlowPhase, "slow-sync-phase");
  assert.equal(statsRes.json.diagnostics.eventLoop.lastSlowMs, elDiag.lastSlowMs);
  assert.equal(statsRes.json.diagnostics.eventLoop.lastSlowAt, elDiag.lastSlowAt);

  // /api/stats finishes markSidecarPhase("api:stats") in finally before responding,
  // so a >100ms stats call legitimately updates the latest slow-phase snapshot seen by /api/doctor.
  const postStatsElDiag = getSidecarEventLoopDiagnostics();
  if (postStatsElDiag.lastSlowPhase === "api:stats") {
    assert.ok(
      Number.isFinite(postStatsElDiag.lastSlowMs) && postStatsElDiag.lastSlowMs >= 100,
      "api:stats slow phase must record >= 100ms after 1-decimal rounding"
    );
    assert.ok(typeof postStatsElDiag.lastSlowAt === "string" && postStatsElDiag.lastSlowAt.length > 0);
  } else {
    assert.equal(postStatsElDiag.lastSlowPhase, elDiag.lastSlowPhase);
    assert.equal(postStatsElDiag.lastSlowMs, elDiag.lastSlowMs);
    assert.equal(postStatsElDiag.lastSlowAt, elDiag.lastSlowAt);
  }

  const docRes = await httpRequestJson(port, "/api/doctor", { token: authToken });
  assert.equal(docRes.status, 200);
  assert.ok(docRes.json?.eventLoop, "/api/doctor must expose eventLoop");
  assert.equal(typeof docRes.json.eventLoop.p50Ms, "number");
  assert.equal(typeof docRes.json.eventLoop.p95Ms, "number");
  assert.equal(typeof docRes.json.eventLoop.maxMs, "number");
  assert.equal(docRes.json.eventLoop.lastSlowPhase, postStatsElDiag.lastSlowPhase);
  assert.equal(docRes.json.eventLoop.lastSlowMs, postStatsElDiag.lastSlowMs);
  assert.equal(docRes.json.eventLoop.lastSlowAt, postStatsElDiag.lastSlowAt);

  // 3. ctx_doctor exposes compact runtimes.eventLoop and strictly honors <= 8400 B JSON cap
  const store = new ContextModeStore({ dbPath });
  try {
    const tools = createTools({
      store,
      getCwd: () => tmp,
      getWorkspaceState: () => ({ cwd: tmp, confirmed: true }),
      getSessionId: () => "sess-el-test"
    });
    const doctorOut = await tools.ctx_doctor({ cwd: tmp });
    assert.ok(doctorOut?.runtimes?.eventLoop, "ctx_doctor must expose runtimes.eventLoop");
    assert.equal(typeof doctorOut.runtimes.eventLoop.p50Ms, "number");
    assert.equal(typeof doctorOut.runtimes.eventLoop.p95Ms, "number");
    assert.equal(typeof doctorOut.runtimes.eventLoop.maxMs, "number");
    const serializedBytes = Buffer.byteLength(JSON.stringify(doctorOut, null, 2), "utf8");
    assert.ok(serializedBytes <= 8400, `ctx_doctor JSON (${serializedBytes} B) must stay <= 8400 B`);
  } finally {
    store.close();
  }
});
