import test from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import http from "node:http";
import os from "node:os";
import path from "node:path";
import { spawnSync } from "node:child_process";
import { fileURLToPath } from "node:url";

import { ContextModeStore } from "../context/lib/store.js";
import { createTools } from "../context/lib/tools.js";
import {
  buildCompactCommand,
  buildHandoffBrief,
  extractSessionRecoveryAnchors
} from "../context/lib/handoff.js";
import {
  findPreferredTranscriptForConversation,
  getAntigravityBrainRoots,
  resolveConversationBrainDir
} from "../context/lib/cache/transcript-locator.js";
import {
  analyzeTranscriptCache,
  computeCacheWarmth,
  extractLatestCompactionEvent,
  extractTranscriptReadState,
  HIGH_REASONING_SOFT_COMPACT_RATIO
} from "../context/lib/cache-analyzer.js";
import { formatEffectiveConfigLines, getConfigSnapshot } from "../context/lib/config.js";
import {
  normalizeWatchdogLease,
  readWatchdogLease,
  recordHookLeaseTransition
} from "../context/lib/watchdog-lease-core.js";
import { WatchdogMonitor } from "../context/lib/watchdog.js";
import { buildPostCompactAnchorText, evaluateCacheAlerts } from "../hooks/pre-invocation.mjs";
import { closeRuntimeStore, createStandaloneServer } from "../sidecars/dashboard/server.mjs";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const REPO_ROOT = path.resolve(__dirname, "..");
const PRE_INVOCATION_HOOK = path.join(REPO_ROOT, "hooks", "pre-invocation.mjs");

function safeRmDir(dir) {
  try {
    fs.rmSync(dir, { recursive: true, force: true, maxRetries: 5, retryDelay: 50 });
  } catch {}
}

function makeTempBrain(prefix = "agy-dart-v120-") {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), prefix));
  const brainRoot = path.join(root, "brain");
  fs.mkdirSync(brainRoot, { recursive: true });
  return { root, brainRoot };
}

function writeConvBrain(brainRoot, convId, { steps = [], taskMd = "" } = {}) {
  const convDir = path.join(brainRoot, convId);
  const logsDir = path.join(convDir, ".system_generated", "logs");
  fs.mkdirSync(logsDir, { recursive: true });
  const txPath = path.join(logsDir, "transcript.jsonl");
  const lines = steps.map((s) => JSON.stringify(s)).join("\n") + (steps.length ? "\n" : "");
  fs.writeFileSync(txPath, lines, "utf8");
  if (taskMd) {
    fs.writeFileSync(path.join(convDir, "task.md"), taskMd, "utf8");
  }
  return { convDir, txPath };
}

function listenEphemeral(server) {
  return new Promise((resolve, reject) => {
    server.once("error", reject);
    server.listen(0, "127.0.0.1", () => {
      const addr = server.address();
      resolve({ port: addr.port, baseUrl: `http://127.0.0.1:${addr.port}` });
    });
  });
}

function httpPostJson(baseUrl, reqPath, body, headers = {}) {
  return new Promise((resolve, reject) => {
    const u = new URL(reqPath, baseUrl);
    const data = JSON.stringify(body);
    const req = http.request(
      {
        hostname: u.hostname,
        port: u.port,
        path: u.pathname + u.search,
        method: "POST",
        headers: {
          "Content-Type": "application/json",
          "Content-Length": Buffer.byteLength(data, "utf8"),
          ...headers
        }
      },
      (res) => {
        const chunks = [];
        res.on("data", (c) => chunks.push(c));
        res.on("end", () => {
          const text = Buffer.concat(chunks).toString("utf8");
          resolve({ status: res.statusCode, text, json: JSON.parse(text) });
        });
      }
    );
    req.on("error", reject);
    req.write(data);
    req.end();
  });
}

test("D1: includeDefaultRoots isolation, first/last turn constraints capture, and ctx_resume wire-budget trimming priority", async () => {
  assert.deepEqual(
    getAntigravityBrainRoots([], { includeDefaultRoots: false }),
    [],
    "includeDefaultRoots: false with no extraRoots must return empty list (never touch ~/.gemini)"
  );

  const { root, brainRoot } = makeTempBrain("agy-dart-v120-d1-");
  const store = new ContextModeStore(path.join(root, "context.db"));
  try {
    const convId = "conv-v120-d1-test";
    // Constraints appear ONLY in Turn 1 (initialRequest) and the latest turn (recentMessages)
    // to verify allUserConstraints never drops them due to Markdown display deduplication!
    const steps = [
      {
        type: "USER_INPUT",
        step_index: 1,
        created_at: "2026-12-05T10:00:00.000Z",
        content: "实现恢复模块，注意绝对禁止修改 ~/.gemini/config/ 目录下的配置文件。"
      },
      {
        type: "PLANNER_RESPONSE",
        step_index: 2,
        created_at: "2026-12-05T10:00:05.000Z",
        content: "收到，开始检查代码。"
      },
      {
        type: "USER_INPUT",
        step_index: 3,
        created_at: "2026-12-05T10:01:00.000Z",
        content: "请确保不要修改 package.json 或锁文件，保持零依赖 ESM 模块。"
      }
    ];
    const taskMd = [
      "# Tasks",
      "- [x] Completed setup item",
      "- [/] Wire ctx_resume recovery anchors",
      "- [ ] Add compact command button",
      "- [ ] Verify wire budget cap"
    ].join("\n");
    writeConvBrain(brainRoot, convId, { steps, taskMd });

    assert.ok(
      resolveConversationBrainDir(convId, [brainRoot], { includeDefaultRoots: false }),
      "isolated brain root must resolve confirmed conversation"
    );
    assert.equal(
      resolveConversationBrainDir(convId, [], { includeDefaultRoots: false }),
      null,
      "without extra root and includeDefaultRoots=false must return null"
    );
    assert.ok(
      findPreferredTranscriptForConversation(convId, [brainRoot], { includeDefaultRoots: false }),
      "findPreferredTranscriptForConversation must accept array extraRoots + includeDefaultRoots option"
    );

    const anchors = extractSessionRecoveryAnchors(convId, {
      brainRoots: [brainRoot],
      includeDefaultRoots: false
    });
    assert.equal(anchors.userConstraints.length, 2, `must capture Turn 1 & latest turn constraints: ${JSON.stringify(anchors.userConstraints)}`);
    assert.ok(anchors.userConstraints.some((c) => c.includes("~/.gemini/config/")));
    assert.ok(anchors.userConstraints.some((c) => c.includes("package.json")));
    assert.deepEqual(anchors.openTasks, [
      "[/] Wire ctx_resume recovery anchors",
      "[ ] Add compact command button",
      "[ ] Verify wire budget cap"
    ]);
    assert.ok(Buffer.byteLength(anchors.userConstraints.join(""), "utf8") <= 320);
    assert.ok(Buffer.byteLength(anchors.openTasks.join(""), "utf8") <= 400);

    // Reserved/invalid conversation IDs fail-open cleanly
    assert.deepEqual(extractSessionRecoveryAnchors("default", { brainRoots: [brainRoot], includeDefaultRoots: false }), {
      userConstraints: [],
      openTasks: []
    });
    assert.deepEqual(extractSessionRecoveryAnchors("../escape", { brainRoots: [brainRoot], includeDefaultRoots: false }), {
      userConstraints: [],
      openTasks: []
    });

    // ctx_resume integration with isolated brain root
    store.open();
    store.recordModifiedFiles(convId, ["context/lib/handoff.js"]);
    const tools = createTools({
      store,
      getSessionId: () => convId,
      getDirectConversationId: () => convId,
      recoveryBrainRoots: [brainRoot],
      includeDefaultBrainRoots: false
    });
    const res = await tools.ctx_resume({});
    assert.equal(res.userConstraints.length, 2);
    assert.equal(res.openTasks.length, 3);

    // Anonymous/reserved session skips brain lookup
    const anonTools = createTools({
      store,
      getSessionId: () => "default",
      getDirectConversationId: () => "",
      recoveryBrainRoots: [brainRoot],
      includeDefaultBrainRoots: false
    });
    const anonRes = await anonTools.ctx_resume({});
    assert.equal(anonRes.userConstraints, undefined);
    assert.equal(anonRes.openTasks, undefined);

    // Wire-budget trimming priority: fill store with big events & sources so budget overflows,
    // verify recentEvents/recentSources/trailing openTasks trim FIRST while userConstraints stay intact!
    for (let i = 0; i < 6; i++) {
      store.indexContent({
        sessionId: convId,
        label: `large-source-${i}-${"x".repeat(120)}`,
        content: `Chunk body ${i} ${"y".repeat(600)}`,
        kind: "exec"
      });
      store.recordEvent({
        sessionId: convId,
        kind: "test_event",
        summary: `Event summary ${i} ${"z".repeat(400)}`,
        body: "b".repeat(1800)
      });
    }
    const heavyRes = await tools.ctx_resume({});
    const wireBytes = Buffer.byteLength(
      JSON.stringify({
        jsonrpc: "2.0",
        id: "0".repeat(80),
        result: { content: [{ type: "text", text: JSON.stringify(heavyRes) }], isError: false }
      }) + "\n",
      "utf8"
    );
    assert.ok(wireBytes <= 8800, `ctx_resume wire envelope must stay <= 8800 B (got ${wireBytes})`);
    assert.ok(
      Buffer.byteLength(JSON.stringify(heavyRes, null, 2), "utf8") <= 8500,
      "ctx_resume pretty JSON must stay <= 8500 B"
    );
    assert.equal(heavyRes.userConstraints.length, 2, "userConstraints must survive high-load budget trimming");
  } finally {
    store.close();
    safeRmDir(root);
  }
});

test("D2: buildCompactCommand single-line redaction, /api/handoff agent & full modes, and UI 3-button layout regression", async () => {
  const { root, brainRoot } = makeTempBrain("agy-dart-v120-d2-");
  const dbPath = path.join(root, "context.db");
  const prevDb = process.env.AGY_DART_DB_PATH;
  const store = new ContextModeStore(dbPath);
  let server = null;

  try {
    // Pure buildCompactCommand tests
    const zhCmd = buildCompactCommand(
      {
        confirmed: true,
        userConstraints: ["严禁修改 ~/.gemini/config/\n不能泄露 sk-1234567890abcdefghijklmnop123456"],
        modifiedFiles: ["a.js", "b.js", "c.js", "d.js", "e.js", "f.js", "g.js"],
        modifiedFileCount: 8,
        failingChecks: [{ kind: "test", command: "npm test", firstErrorLine: "AssertionError: expected 1 === 2\nstack" }],
        nextTasks: ["[/] Finish D2 UI", "[ ] Run gates"]
      },
      { lang: "zh" }
    );
    assert.ok(zhCmd.startsWith("/compact "), zhCmd);
    assert.equal(/[\r\n]/.test(zhCmd), false, "compactCommand must be strict single line");
    assert.ok(zhCmd.length <= 600, `must be <= 600 chars (got ${zhCmd.length})`);
    assert.equal(zhCmd.includes("sk-1234567890abcdefghijklmnop123456"), false, "secrets must be redacted");
    assert.ok(zhCmd.includes("(+2 more)"), `must include (+2 more): ${zhCmd}`);
    assert.ok(zhCmd.includes("ctx_resume({})"), `must end with ctx_resume({}): ${zhCmd}`);

    const enCmd = buildCompactCommand(
      {
        confirmed: true,
        userConstraints: ["Never touch ~/.gemini/config/"],
        modifiedFiles: ["hooks/pre-invocation.mjs"],
        modifiedFileCount: 1,
        failingChecks: [],
        nextTasks: ["[/] Verify tests"]
      },
      { lang: "en" }
    );
    assert.ok(enCmd.startsWith("/compact "));
    assert.equal(/[\r\n]/.test(enCmd), false);
    assert.ok(enCmd.includes("call ctx_resume({}) after compacting and continue."));

    const fallbackZh = buildCompactCommand({ confirmed: false }, { lang: "zh" });
    assert.ok(fallbackZh.startsWith("/compact ") && fallbackZh.includes("ctx_resume({})"));

    // buildHandoffBrief returns compactCommand in BOTH agent and full modes
    const convId = "conv-v120-d2-handoff";
    writeConvBrain(brainRoot, convId, {
      steps: [
        {
          type: "USER_INPUT",
          step_index: 1,
          created_at: "2026-12-05T10:10:00.000Z",
          content: "请修改 handoff.js，绝对不要改动 rules/AGENTS.md。"
        }
      ],
      taskMd: "- [/] Add /compact copy button\n"
    });
    store.open();
    store.recordModifiedFiles(convId, ["context/lib/handoff.js"]);

    const agentBrief = buildHandoffBrief({
      store,
      mode: "agent",
      conversationId: convId,
      conversationConfirmed: true,
      sessionId: convId,
      brainRoots: [brainRoot],
      includeDefaultRoots: false
    });
    assert.ok(agentBrief.anchors.userConstraints.length >= 1, "agent anchors must include userConstraints");
    assert.ok(agentBrief.compactCommand?.zh?.includes("handoff.js"));
    assert.ok(agentBrief.compactCommand?.en?.includes("ctx_resume({})"));

    const fullBrief = buildHandoffBrief({
      store,
      mode: "full",
      conversationId: convId,
      conversationConfirmed: true,
      sessionId: convId
    });
    assert.ok(fullBrief.compactCommand?.zh?.includes("handoff.js"));
    assert.ok(fullBrief.compactCommand?.en?.includes("ctx_resume({})"));

    // Live /api/handoff HTTP route returns compactCommand in both agent & full modes
    store.close();
    closeRuntimeStore();
    process.env.AGY_DART_DB_PATH = dbPath;
    server = createStandaloneServer({ safetyRemotePollMs: 0 });
    const { baseUrl } = await listenEphemeral(server);
    const csrfHeaders = { "X-Agy-Dart-Token": server._agyDartCsrfToken };

    const agentResp = await httpPostJson(
      baseUrl,
      "/api/handoff",
      { scope: "conversation", mode: "agent", conversationId: convId, conversationConfirmed: true },
      csrfHeaders
    );
    assert.equal(agentResp.status, 200);
    assert.ok(agentResp.json.compactCommand?.zh?.startsWith("/compact "));
    assert.ok(agentResp.json.compactCommand?.en?.startsWith("/compact "));

    const fullResp = await httpPostJson(
      baseUrl,
      "/api/handoff",
      { scope: "conversation", mode: "full", conversationId: convId, conversationConfirmed: true },
      csrfHeaders
    );
    assert.equal(fullResp.status, 200);
    assert.ok(fullResp.json.compactCommand?.zh?.startsWith("/compact "));
    assert.ok(fullResp.json.compactCommand?.en?.startsWith("/compact "));

    // UI layout & regression locks (preserving .handoff-dual-actions flex-direction: column!)
    const html = fs.readFileSync(path.join(REPO_ROOT, "sidecars", "dashboard", "index.html"), "utf8");
    const css = fs.readFileSync(path.join(REPO_ROOT, "sidecars", "dashboard", "ui", "styles.css"), "utf8");
    const appJs = fs.readFileSync(path.join(REPO_ROOT, "sidecars", "dashboard", "ui", "app.js"), "utf8");
    const winPs1 = fs.readFileSync(path.join(REPO_ROOT, "sidecars", "dashboard", "popout-island-win.ps1"), "utf8");

    assert.ok(html.includes('id="kv-handoff-compact-btn"') && html.includes("copyCompactCommand()"));
    assert.ok(html.includes('id="popout-copy-compact-btn"') && html.includes("quickCopyPopoutHandoff('compact')"));
    assert.match(css, /\.handoff-dual-actions\s*\{[^}]*flex-direction:\s*column;/);
    assert.match(css, /\[data-popout="1"\]\s*\.popout-handoff-actions\s*\{[^}]*grid-template-columns:\s*repeat\(3,\s*minmax\(0,\s*1fr\)\);/);
    assert.ok(appJs.includes("handoffCompactCopyResetTimer") && appJs.includes("popoutQuickCompactResetTimer"));
    assert.ok(winPs1.includes('x:Name="CopyCompactBtn"') && winPs1.includes('mode = "agent"') && winPs1.includes("compactCommand"));
  } finally {
    if (server?.listening) {
      server.closeAllConnections?.();
      await new Promise((resolve) => server.close(resolve));
    }
    closeRuntimeStore();
    if (prevDb === undefined) delete process.env.AGY_DART_DB_PATH;
    else process.env.AGY_DART_DB_PATH = prevDb;
    safeRmDir(root);
  }
});

test("D3 & D4: computeCacheWarmth priority ladder, cluster-deduped compactionCount, 50-65% alert, and watchdog fresh-window notify", () => {
  // 1. Legacy call 100% backward-compatible
  assert.equal(
    computeCacheWarmth({
      currentContextTokens: 170000,
      idleSeconds: 10,
      ttlSec: 300,
      weightedHitRate: 0.9,
      criticalTokens: 160000
    }).compactAdvice,
    "critical_compact"
  );
  assert.equal(
    computeCacheWarmth({
      currentContextTokens: 80000,
      idleSeconds: 400,
      ttlSec: 300,
      weightedHitRate: 0.5,
      criticalTokens: 160000,
      coldCompactTokens: 60000
    }).compactAdvice,
    "opportunistic_cold_compact"
  );
  assert.equal(
    computeCacheWarmth({
      currentContextTokens: 80000,
      idleSeconds: 20,
      ttlSec: 300,
      weightedHitRate: 0.92,
      criticalTokens: 160000,
      delayHotMinTokens: 30000
    }).compactAdvice,
    "delay_hot_cache"
  );

  // 2. High-reasoning soft zone (51% of 512k = 260k) -> high_reasoning_purify (overrides both cold & hot-thinking)
  assert.equal(HIGH_REASONING_SOFT_COMPACT_RATIO, 0.5);
  assert.equal(
    computeCacheWarmth({
      currentContextTokens: 260000,
      idleSeconds: 400,
      ttlSec: 300,
      weightedHitRate: 0.5,
      warnTokens: 332800,
      criticalTokens: 409600,
      coldCompactTokens: 153600,
      highReasoning: true,
      thinkingCostSharePct: 20,
      effectiveInputWindowTokens: 512000
    }).compactAdvice,
    "high_reasoning_purify"
  );
  assert.equal(
    computeCacheWarmth({
      currentContextTokens: 260000,
      idleSeconds: 15,
      ttlSec: 300,
      weightedHitRate: 0.95,
      warnTokens: 332800,
      criticalTokens: 409600,
      delayHotMinTokens: 76800,
      highReasoning: true,
      thinkingCostSharePct: 68,
      effectiveInputWindowTokens: 512000
    }).compactAdvice,
    "high_reasoning_purify"
  );
  // Disabled via ratio=0 falls back to delay_hot_cache
  assert.equal(
    computeCacheWarmth({
      currentContextTokens: 260000,
      idleSeconds: 15,
      ttlSec: 300,
      weightedHitRate: 0.95,
      warnTokens: 332800,
      criticalTokens: 409600,
      delayHotMinTokens: 76800,
      highReasoning: true,
      thinkingCostSharePct: 68,
      effectiveInputWindowTokens: 512000,
      highReasoningSoftCompactRatio: 0
    }).compactAdvice,
    "delay_hot_cache"
  );

  // 3. handoff_fresh_window priority (compactionCount>=2, retention>=0.45 with count>=1, or loopCritical)
  assert.equal(
    computeCacheWarmth({
      currentContextTokens: 420000,
      idleSeconds: 15,
      ttlSec: 300,
      weightedHitRate: 0.9,
      warnTokens: 332800,
      criticalTokens: 409600,
      compactionCount: 2
    }).compactAdvice,
    "handoff_fresh_window"
  );
  assert.equal(
    computeCacheWarmth({
      currentContextTokens: 260000,
      idleSeconds: 400,
      ttlSec: 300,
      weightedHitRate: 0.5,
      warnTokens: 332800,
      criticalTokens: 409600,
      compactionCount: 1,
      postCompactRetentionRatio: 0.48,
      highReasoning: true,
      effectiveInputWindowTokens: 512000
    }).compactAdvice,
    "handoff_fresh_window"
  );
  assert.equal(
    computeCacheWarmth({
      currentContextTokens: 340000,
      idleSeconds: 400,
      ttlSec: 300,
      weightedHitRate: 0.5,
      warnTokens: 332800,
      criticalTokens: 409600,
      loopCritical: true
    }).compactAdvice,
    "handoff_fresh_window"
  );

  // 4. analyzeTranscriptCache cluster dedup: slash_compact + immediate compaction_bust = 1 episode & stable episode key!
  const baseSteps = [
    {
      type: "PLANNER_RESPONSE",
      step_index: 1,
      created_at: "2026-12-05T10:00:00.000Z",
      model: "gemini-4-neon",
      usage: { input_tokens: 30000, cache_read_input_tokens: 150000, output_tokens: 800, thinking_tokens: 12000 }
    },
    {
      type: "USER_INPUT",
      step_index: 2,
      created_at: "2026-12-05T10:01:00.000Z",
      content: "/compact keep constraints"
    }
  ];
  const diagAtCmd = analyzeTranscriptCache(baseSteps, { nowMs: Date.parse("2026-12-05T10:01:05.000Z") });
  assert.equal(diagAtCmd.compactionCount, 1);
  assert.ok(diagAtCmd.compactionEpisodeKey);
  assert.equal(diagAtCmd.postCompactRetentionRatio, null);
  assert.equal(diagAtCmd.ctxResumeCalledAfterCompact, false);

  const afterBustSteps = [
    ...baseSteps,
    {
      type: "PLANNER_RESPONSE",
      step_index: 3,
      created_at: "2026-12-05T10:01:30.000Z",
      model: "gemini-4-neon",
      usage: { input_tokens: 90000, cache_read_input_tokens: 0, output_tokens: 500, thinking_tokens: 8000 }
    }
  ];
  const diagAfterBust = analyzeTranscriptCache(afterBustSteps, { nowMs: Date.parse("2026-12-05T10:01:35.000Z") });
  assert.equal(diagAfterBust.compactionCount, 1, "slash_compact + immediate compaction_bust must cluster as 1 episode");
  assert.equal(
    diagAfterBust.compactionEpisodeKey,
    diagAtCmd.compactionEpisodeKey,
    "compactionEpisodeKey must stay identical across clustered slash_compact + compaction_bust"
  );
  assert.equal(diagAfterBust.postCompactRetentionRatio, 0.5, "90k/180k retention must be 0.5");

  // Calling ctx_resume after compaction sets ctxResumeCalledAfterCompact = true
  const afterResumeSteps = [
    ...afterBustSteps,
    {
      type: "PLANNER_RESPONSE",
      step_index: 4,
      created_at: "2026-12-05T10:02:00.000Z",
      model: "gemini-4-neon",
      tool_calls: [{ id: "tc-1", name: "mcp_agy-dart_context_ctx_resume", arguments: "{}" }],
      usage: { input_tokens: 92000, cache_read_input_tokens: 88000, output_tokens: 300, thinking_tokens: 2000 }
    }
  ];
  const diagAfterResume = analyzeTranscriptCache(afterResumeSteps, { nowMs: Date.parse("2026-12-05T10:02:05.000Z") });
  assert.equal(diagAfterResume.ctxResumeCalledAfterCompact, true);
  assert.ok(diagAfterResume.thinkingCostSharePct > 0);

  // 5. 50%-65% ok-watermark alert emission + dedupe + reset
  const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), "agy-dart-v120-alerts-"));
  const store = new ContextModeStore(path.join(tmpDir, "context.db"));
  try {
    store.open();
    const okPurifyDiag = {
      turnsWithUsage: 5,
      currentContextTokens: 270000,
      warnTokens: 332800,
      criticalTokens: 409600,
      watermark: "ok",
      compactAdvice: "high_reasoning_purify",
      compactionCount: 0,
      compactionEpisodeKey: "",
      weightedHitRate: 0.4,
      cacheTemperature: "cold",
      ttlStatus: "warm",
      cacheTtlSec: 300,
      idleSeconds: 10,
      modelProfile: { windowTokens: 512000 },
      bustCount: 0,
      recentBusts: []
    };
    const alerts1 = evaluateCacheAlerts(okPurifyDiag, { sessionId: "s-purify", store, invocationNum: 0, lang: "zh" });
    assert.equal(alerts1.length, 1, `must emit 50%-65% purify alert while watermark=ok: ${JSON.stringify(alerts1)}`);
    assert.ok(alerts1[0].includes("/compact"));
    const alerts2 = evaluateCacheAlerts(okPurifyDiag, { sessionId: "s-purify", store, invocationNum: 0, lang: "zh" });
    assert.equal(alerts2.length, 0, "purify alert must dedupe on repeat call");
    evaluateCacheAlerts({ ...okPurifyDiag, compactAdvice: "none" }, { sessionId: "s-purify", store, invocationNum: 0, lang: "zh" });
    const alerts3 = evaluateCacheAlerts(okPurifyDiag, { sessionId: "s-purify", store, invocationNum: 0, lang: "zh" });
    assert.equal(alerts3.length, 1, "purify alert must reset after compactAdvice returns to none");

    // 6. watchdog_lease compactAdvice persistence + fresh-window desktop notification copy
    recordHookLeaseTransition(
      store,
      "PreInvocation",
      { conversationId: "conv-fresh-wd", invocationNum: 0 },
      {
        directConvId: "conv-fresh-wd",
        contextTokens: 420000,
        windowTokens: 512000,
        warnTokens: 332800,
        criticalTokens: 409600,
        watermark: "critical",
        compactAdvice: "handoff_fresh_window"
      }
    );
    const lease = readWatchdogLease(store, "conv-fresh-wd");
    assert.equal(lease.compactAdvice, "handoff_fresh_window");
    assert.equal(normalizeWatchdogLease({ conversationId: "x", compactAdvice: "invalid_val" }).compactAdvice, "");

    const notifications = [];
    const mon = new WatchdogMonitor({
      getStore: () => store,
      notifyFn: (n) => {
        notifications.push(n);
        return { dispatched: true };
      }
    });
    mon._evaluateWatermarkNotifications(store, [lease], {
      nowWallMs: Date.now() + 1000,
      watermarkDesktopNotifyEnabled: true,
      uiLang: "zh",
      sleepJumpMs: 0
    });
    assert.equal(notifications.length, 1);
    assert.ok(notifications[0].body.includes("新开对话"), `expected fresh-window notify copy: ${notifications[0].body}`);
  } finally {
    store.close();
    safeRmDir(tmpDir);
  }
});

test("D5: config parseRatioOrZero(0), doctor output, and PreInvocation one-shot zero-metadata post-compact anchor", () => {
  // 1. config.js parsing including 0 disable and clamps
  const snapZero = getConfigSnapshot({
    env: {
      AGY_DART_HIGH_REASONING_SOFT_COMPACT_RATIO: "0",
      AGY_DART_POST_COMPACT_ANCHOR_MAX_BYTES: "2400",
      AGY_DART_DISABLE_POST_COMPACT_AUTO_INJECT: "1"
    },
    useCache: false
  });
  assert.equal(snapZero.values.highReasoningSoftCompactRatio, 0, "parseRatioOrZero('0') must return 0");
  assert.equal(snapZero.values.postCompactAnchorMaxBytes, 2400);
  assert.equal(snapZero.values.postCompactAutoInject, false);

  const snapClamped = getConfigSnapshot({
    env: {
      AGY_DART_HIGH_REASONING_SOFT_COMPACT_RATIO: "0.95",
      AGY_DART_POST_COMPACT_ANCHOR_MAX_BYTES: "100"
    },
    useCache: false
  });
  assert.equal(snapClamped.values.highReasoningSoftCompactRatio, 0.75);
  assert.equal(snapClamped.values.postCompactAnchorMaxBytes, 400);
  const doctorLines = formatEffectiveConfigLines(snapZero).join("\n");
  assert.ok(doctorLines.includes("Post-compact") && doctorLines.includes("highReasoningSoftRatio=off"));

  // Pure buildPostCompactAnchorText empty check
  assert.equal(buildPostCompactAnchorText({ userConstraints: [], openTasks: [], checkpoint: null }), "");

  // 2. Live PreInvocation subprocess tests: slash_compact -> compaction_bust zero double-inject, ctx_resume skip, disable flag, NO metadata key
  const { root, brainRoot } = makeTempBrain("agy-dart-v120-d5-");
  const dbPath = path.join(root, "context.db");
  const store = new ContextModeStore(dbPath);
  const convId = "conv-v120-d5-hook";
  try {
    store.open();
    store.recordModifiedFiles(convId, ["context/lib/handoff.js"]);
    store.recordVerificationResult(convId, {
      kind: "test",
      command: "npm test",
      passed: false,
      exitCode: 1,
      summary: "FAIL tests/demo.test.mjs: expected true"
    });
    store.close();

    const step1 = {
      type: "USER_INPUT",
      step_index: 1,
      created_at: "2026-12-05T11:00:00.000Z",
      content: "不要修改 ~/.gemini/config/，仅修改 e:\\work\\agy-dart。"
    };
    const step2 = {
      type: "PLANNER_RESPONSE",
      step_index: 2,
      created_at: "2026-12-05T11:00:10.000Z",
      model: "gemini-4-neon",
      usage: { input_tokens: 180000, cache_read_input_tokens: 150000, output_tokens: 500 }
    };
    const step3Compact = {
      type: "USER_INPUT",
      step_index: 3,
      created_at: "2026-12-05T11:01:00.000Z",
      content: "/compact keep redlines"
    };
    const taskMd = "- [/] Ship post-compact anchor\n- [ ] Run release gates\n";
    const { txPath } = writeConvBrain(brainRoot, convId, { steps: [step1, step2, step3Compact], taskMd });

    const runPreInv = (payload, extraEnv = {}) => {
      const res = spawnSync(process.execPath, [PRE_INVOCATION_HOOK], {
        input: JSON.stringify(payload),
        encoding: "utf8",
        windowsHide: true,
        env: {
          ...process.env,
          AGY_DART_DB_PATH: dbPath,
          AGY_DART_CONFIG_PATH: path.join(root, "nonexistent-config.json"),
          AGY_DART_TEST_BRAIN_ROOTS: brainRoot,
          AGY_DART_TEST_DISABLE_DEFAULT_BRAIN_ROOTS: "1",
          AGY_DART_CACHE_WATCH_INLINE_ALERTS: "0",
          ...extraEnv
        }
      });
      assert.equal(res.status, 0, `pre-invocation exited ${res.status}: ${res.stderr}`);
      return JSON.parse((res.stdout || "{}").trim() || "{}");
    };

    // Pending /compact turn itself must NOT inject anchor yet
    const onCompactTurn = runPreInv({
      conversationId: convId,
      transcriptPath: txPath,
      invocationNum: 0,
      lastUserInput: "/compact keep redlines"
    });
    assert.deepEqual(onCompactTurn, {}, "pending /compact turn must not inject post-compact anchor");

    // First post-compact human turn (invocationNum=0): MUST inject once, strictly NO `metadata` key!
    const firstAfter = runPreInv({
      conversationId: convId,
      transcriptPath: txPath,
      invocationNum: 0,
      lastUserInput: "继续"
    });
    assert.ok(Array.isArray(firstAfter.injectSteps) && firstAfter.injectSteps.length === 1, `expected 1 injectStep: ${JSON.stringify(firstAfter)}`);
    const sysMsg = firstAfter.injectSteps[0].systemMessage;
    assert.equal("metadata" in sysMsg, false, "model-facing post-compact systemMessage MUST omit metadata key");
    assert.ok(sysMsg.systemMessage.startsWith("[agy-dart post-compact anchor]"));
    assert.ok(sysMsg.systemMessage.includes("~/.gemini/config/"));
    assert.ok(sysMsg.systemMessage.includes("handoff.js"));
    assert.ok(sysMsg.systemMessage.includes("npm test"));
    assert.ok(sysMsg.systemMessage.includes("Ship post-compact anchor"));
    assert.ok(
      sysMsg.systemMessage.includes(`Call ctx_resume({ sessionId: ${JSON.stringify(convId)} }) if full checkpoint/FTS5 handles are needed.`)
    );
    assert.equal(sysMsg.systemMessage.includes("ctx_resume({})"), false, "valid sessionId anchor must not emit bare ctx_resume({})");

    // Next turn arrives with clustered compaction_bust PLANNER_RESPONSE -> MUST NOT double-inject!
    const step4Bust = {
      type: "PLANNER_RESPONSE",
      step_index: 4,
      created_at: "2026-12-05T11:01:30.000Z",
      model: "gemini-4-neon",
      usage: { input_tokens: 45000, cache_read_input_tokens: 0, output_tokens: 400 }
    };
    writeConvBrain(brainRoot, convId, { steps: [step1, step2, step3Compact, step4Bust], taskMd });
    const secondAfter = runPreInv({
      conversationId: convId,
      transcriptPath: txPath,
      invocationNum: 0,
      lastUserInput: "下一步"
    });
    assert.deepEqual(secondAfter, {}, "clustered compaction_bust after slash_compact must NOT double-inject");

    // Separate conversation where ctx_resume was already called -> skips injection cleanly
    const convResumed = "conv-v120-d5-resumed";
    const { txPath: txResumed } = writeConvBrain(brainRoot, convResumed, {
      steps: [
        step1,
        step2,
        step3Compact,
        {
          ...step4Bust,
          tool_calls: [{ id: "tc-res", name: "ctx_resume", arguments: "{}" }]
        },
        {
          type: "GENERIC", tool_call_id: "tc-res",
          content: JSON.stringify({ sessionId: convResumed, stats: {}, sessionCheckpoint: null, recentEvents: [], recentSources: [] })
        }
      ],
      taskMd
    });
    const skippedResumed = runPreInv({
      conversationId: convResumed,
      transcriptPath: txResumed,
      invocationNum: 0,
      lastUserInput: "继续"
    });
    assert.deepEqual(skippedResumed, {}, "must skip post-compact anchor when ctx_resume already called");

    // Disabled via env flag -> skips injection
    const convDisabled = "conv-v120-d5-disabled";
    const { txPath: txDisabled } = writeConvBrain(brainRoot, convDisabled, {
      steps: [step1, step2, step3Compact],
      taskMd
    });
    const skippedDisabled = runPreInv(
      {
        conversationId: convDisabled,
        transcriptPath: txDisabled,
        invocationNum: 0,
        lastUserInput: "继续"
      },
      { AGY_DART_DISABLE_POST_COMPACT_AUTO_INJECT: "1" }
    );
    assert.deepEqual(skippedDisabled, {}, "AGY_DART_DISABLE_POST_COMPACT_AUTO_INJECT=1 must suppress anchor");
  } finally {
    safeRmDir(root);
  }
});

test("D5 hotfix: buildPostCompactAnchorText falls back to checkpoint failureExcerpt when summary is empty", () => {
  const text = buildPostCompactAnchorText({
    checkpoint: {
      lastTest: {
        ok: false,
        command: "npm test",
        summary: "",
        failureExcerpt: "AssertionError: expected 2 to equal 1\n    at test.mjs:10:5"
      },
      lastBuild: {
        ok: false,
        command: "npm run build",
        summary: "",
        failureExcerpt: "TS2322: Type 'string' is not assignable to type 'number'"
      }
    }
  });
  assert.ok(text.startsWith("[agy-dart post-compact anchor]"));
  assert.ok(text.includes("AssertionError: expected 2 to equal 1"), "must include lastTest.failureExcerpt first line");
  assert.ok(text.includes("TS2322: Type 'string' is not assignable to type 'number'"), "must include lastBuild.failureExcerpt first line");
});

test("Antigravity 2.0 compaction: <USER_REQUEST>/compact</USER_REQUEST>, type=CHECKPOINT, and pre-PLANNER_RESPONSE currentContextTokens drop", () => {
  const stepsTurn0ToPreCompact = [
    {
      step_index: 0,
      type: "USER_INPUT",
      created_at: "2026-12-07T12:36:33Z",
      content: "<USER_REQUEST>\n审阅代码库\n</USER_REQUEST>\n<ADDITIONAL_METADATA>\nThe current local time is: 2026-12-07T04:36:33-08:00.\n</ADDITIONAL_METADATA>"
    },
    {
      step_index: 1,
      type: "SYSTEM_MESSAGE",
      created_at: "2026-12-07T12:36:34Z",
      content: "The following is a <SYSTEM_MESSAGE> not actually sent by the user.\n\n<SYSTEM_MESSAGE>\nagy-dart active\n</SYSTEM_MESSAGE>"
    },
    {
      step_index: 2,
      type: "PLANNER_RESPONSE",
      created_at: "2026-12-07T12:36:40Z",
      model: "gemini-4-carbon-high",
      input_tokens: 18273,
      cache_read_tokens: 0,
      output_tokens: 1347
    },
    {
      step_index: 260,
      type: "PLANNER_RESPONSE",
      created_at: "2026-12-07T13:17:00Z",
      model: "gemini-4-carbon-high",
      input_tokens: 3353,
      cache_read_tokens: 486508,
      output_tokens: 764
    }
  ];

  const preDiag = analyzeTranscriptCache(stepsTurn0ToPreCompact, {
    nowMs: Date.parse("2026-12-07T13:17:10Z")
  });
  assert.equal(preDiag.currentContextTokens, 489861);
  assert.equal(preDiag.watermark, "critical");
  assert.equal(preDiag.compactionCount, 0);

  // 1) Host-wrapped <USER_REQUEST>\n/compact \n</USER_REQUEST> must match isSlashCompactText (and ignore <SYSTEM_MESSAGE> spoofing)
  const wrappedCompact =
    "<USER_REQUEST>\n/compact \n</USER_REQUEST>\n<ADDITIONAL_METADATA>\nThe current local time is: 2026-12-07T05:17:46-08:00.\n</ADDITIONAL_METADATA>";
  assert.equal(
    analyzeTranscriptCache([{ type: "USER_INPUT", step_index: 1, content: wrappedCompact }]).compactionCount,
    1
  );
  assert.equal(
    analyzeTranscriptCache([
      {
        type: "USER_INPUT",
        step_index: 1,
        content: "<SYSTEM_MESSAGE><USER_REQUEST>/compact</USER_REQUEST></SYSTEM_MESSAGE><USER_REQUEST>normal question</USER_REQUEST>"
      }
    ]).compactionCount,
    0,
    "SYSTEM_MESSAGE quoting <USER_REQUEST>/compact</USER_REQUEST> must not spoof slash_compact"
  );

  // 2) Right after /compact + CHECKPOINT (before next PLANNER_RESPONSE), currentContextTokens & watermark must drop immediately
  const stepsAfterCheckpoint = [
    ...stepsTurn0ToPreCompact,
    {
      step_index: 262,
      source: "USER_EXPLICIT",
      type: "USER_INPUT",
      created_at: "2026-12-07T13:17:46Z",
      content: wrappedCompact
    },
    {
      step_index: 263,
      source: "SYSTEM",
      type: "CHECKPOINT",
      status: "DONE",
      created_at: "2026-12-07T13:17:46Z",
      input_tokens: 2946,
      cache_read_tokens: 488645,
      output_tokens: 9159,
      content: "# Resuming from a compaction\n\nYou are continuing work on the task described above..."
    }
  ];
  const cpDiag = analyzeTranscriptCache(stepsAfterCheckpoint, {
    nowMs: Date.parse("2026-12-07T13:17:50Z")
  });
  assert.equal(cpDiag.compactionCount, 1, "wrapped /compact + CHECKPOINT must count as 1 clustered compaction");
  assert.equal(cpDiag.latestCompactionEvent?.kind, "explicit_compaction_step");
  assert.equal(
    cpDiag.latestCompactionEvent?.stamp,
    extractLatestCompactionEvent(stepsAfterCheckpoint)?.stamp,
    "extractLatestCompactionEvent must stay in exact parity on CHECKPOINT"
  );
  assert.ok(
    cpDiag.currentContextTokens > 20000 && cpDiag.currentContextTokens < 35000,
    `currentContextTokens must immediately drop to ~27k (base prefix + checkpoint output_tokens), got ${cpDiag.currentContextTokens}`
  );
  assert.equal(cpDiag.watermark, "ok", "watermark must drop from critical to ok immediately after CHECKPOINT");
  assert.equal(cpDiag.ttlStatus, "cold", "ttlStatus must be cold before first post-compaction PLANNER_RESPONSE");
  assert.equal(
    extractTranscriptReadState(stepsAfterCheckpoint).latestContextTokens,
    0,
    "read-dedup latestContextTokens must stay 0 until real post-compaction PLANNER_RESPONSE"
  );

  // 3) Back-to-back /compact retries before any PLANNER_RESPONSE stay 1 episode and compute retention against original 489,861
  const stepsWithRetryAndPlanner = [
    ...stepsAfterCheckpoint,
    {
      step_index: 264,
      type: "USER_INPUT",
      created_at: "2026-12-07T13:19:51Z",
      content: wrappedCompact
    },
    {
      step_index: 265,
      type: "CHECKPOINT",
      created_at: "2026-12-07T13:20:57Z",
      input_tokens: 28458,
      cache_read_tokens: 0,
      output_tokens: 9309,
      content: "# Resuming from a compaction\n\nUpdated summary..."
    },
    {
      step_index: 266,
      type: "PLANNER_RESPONSE",
      created_at: "2026-12-07T13:26:10Z",
      model: "gemini-4-carbon-high",
      input_tokens: 28027,
      cache_read_tokens: 0,
      output_tokens: 345
    }
  ];
  const postPlannerDiag = analyzeTranscriptCache(stepsWithRetryAndPlanner, {
    nowMs: Date.parse("2026-12-07T13:26:15Z")
  });
  assert.equal(postPlannerDiag.compactionCount, 1, "back-to-back /compact retries without intervening PLANNER_RESPONSE must stay 1 episode");
  assert.equal(postPlannerDiag.currentContextTokens, 28027);
  assert.equal(postPlannerDiag.postCompactRetentionRatio, Number((28027 / 489861).toFixed(4)));

  // 4) Auto-compaction CHECKPOINT without preceding /compact USER_INPUT also increments compactionCount & drops tokens
  const autoCpSteps = [
    ...stepsTurn0ToPreCompact,
    {
      step_index: 261,
      type: "CHECKPOINT",
      created_at: "2026-12-07T13:18:00Z",
      input_tokens: 2946,
      cache_read_tokens: 488645,
      output_tokens: 8500,
      content: "# Resuming from a compaction\n\nAuto checkpoint summary"
    }
  ];
  const autoCpDiag = analyzeTranscriptCache(autoCpSteps, {
    nowMs: Date.parse("2026-12-07T13:18:05Z")
  });
  assert.equal(autoCpDiag.compactionCount, 1);
  assert.ok(autoCpDiag.currentContextTokens > 20000 && autoCpDiag.currentContextTokens < 35000);
  assert.equal(autoCpDiag.watermark, "ok");
});
