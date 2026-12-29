import assert from "node:assert/strict";
import { spawn, spawnSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import test from "node:test";
import { fileURLToPath, pathToFileURL } from "node:url";
import { CONFIG_DEFAULTS, getConfigSnapshot, resetConfigCache } from "../context/lib/config.js";
import {
  acquireMemoryLock,
  distillSessionToMemory,
  inspectMemoryBankStatus,
  MEMORY_INDEX_FILENAME,
  MEMORY_LOCK_FILENAME,
  parseMemoryFileHeader,
  resolveMemoryRoot,
  syncMemoryBankToFts,
  updateMemoryFileWithCas
} from "../context/lib/memory-bank.js";
import { ContextModeStore } from "../context/lib/store.js";
import { createTools } from "../context/lib/tools.js";
import { WatchdogMonitor } from "../context/lib/watchdog.js";
import { writeWatchdogLease, WATCHDOG_PHASES } from "../context/lib/watchdog-lease.js";
import { handleStopPayload } from "../hooks/stop.mjs";
import { closeRuntimeStore, createStandaloneServer } from "../sidecars/dashboard/server.mjs";
import http from "node:http";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const ROOT = path.resolve(__dirname, "..");

function makeTmpDir(prefix = "agy-v111-mem-") {
  return fs.mkdtempSync(path.join(os.tmpdir(), prefix));
}

function rmSafe(dir) {
  try {
    fs.rmSync(dir, { recursive: true, force: true, maxRetries: 5, retryDelay: 40 });
  } catch {}
}

test("Stage1-1: Config defaults, env precedence, and safe memoryDir path resolution", () => {
  assert.equal(CONFIG_DEFAULTS.memoryBank, false);
  assert.equal(CONFIG_DEFAULTS.memoryDir, null);
  assert.equal(CONFIG_DEFAULTS.memoryAutoDistill, true);
  assert.equal(CONFIG_DEFAULTS.memoryMaxIndexLines, 200);
  assert.equal(CONFIG_DEFAULTS.memoryMaxTopicBytes, 32768);

  const tmp = makeTmpDir("agy-v111-cfg-");
  const ws = path.join(tmp, "proj-alpha");
  const fakeHome = path.join(tmp, "home");
  fs.mkdirSync(ws, { recursive: true });
  fs.mkdirSync(fakeHome, { recursive: true });

  try {
    const cfgPath = path.join(tmp, "config.json");
    fs.writeFileSync(
      cfgPath,
      JSON.stringify({
        memoryBank: true,
        memoryDir: ".shared-memory",
        memoryAutoDistill: false,
        memoryMaxIndexLines: 120,
        memoryMaxTopicBytes: 16384
      }),
      "utf8"
    );
    resetConfigCache();
    const snap = getConfigSnapshot({ configPath: cfgPath, env: {} });
    assert.equal(snap.values.memoryBank, true);
    assert.equal(snap.sources.memoryBank, "config");
    assert.equal(snap.values.memoryDir, ".shared-memory");
    assert.equal(snap.values.memoryAutoDistill, false);
    assert.equal(snap.values.memoryMaxIndexLines, 120);
    assert.equal(snap.values.memoryMaxTopicBytes, 16384);

    // AGY_DART_DISABLE_MEMORY_BANK wins over config.json
    const envDisabled = getConfigSnapshot({
      configPath: cfgPath,
      env: { AGY_DART_DISABLE_MEMORY_BANK: "1" },
      fresh: true
    });
    assert.equal(envDisabled.values.memoryBank, false);
    assert.equal(envDisabled.sources.memoryBank, "env");

    // Default per-workspace isolation under fakeHome/.agy-dart/memory/<slug>-<hash12>
    const defaultRoot = resolveMemoryRoot(ws, { memoryBank: true, memoryDir: null }, { homeDir: fakeHome });
    assert.ok(defaultRoot);
    assert.ok(defaultRoot.memoryRoot.startsWith(path.join(fakeHome, ".agy-dart", "memory")));
    assert.equal(defaultRoot.isCustomDir, false);

    // Custom relative shared dir (Claude Code / Codex / DSH cross-tool sharing)
    const relRoot = resolveMemoryRoot(ws, { memoryBank: true, memoryDir: ".agy-memory" }, { homeDir: fakeHome });
    assert.ok(relRoot);
    assert.equal(relRoot.memoryRoot, path.join(fs.realpathSync.native(ws), ".agy-memory"));
    assert.equal(relRoot.isCustomDir, true);

    // Security rejections: traversal, UNC, home root, sensitive file path
    assert.equal(resolveMemoryRoot(ws, { memoryDir: "../../escape" }, { homeDir: fakeHome }), null);
    assert.equal(resolveMemoryRoot(ws, { memoryDir: "\\\\evil-host\\share\\mem" }, { homeDir: fakeHome }), null);
    assert.equal(resolveMemoryRoot(ws, { memoryDir: "~" }, { homeDir: fakeHome }), null);
    assert.equal(resolveMemoryRoot(ws, { memoryDir: path.join(ws, ".env") }, { homeDir: fakeHome }), null);
  } finally {
    resetConfigCache();
    rmSafe(tmp);
  }
});

test("Stage1-2: Zero-LLM distillation builds MEMORY.md + topics/* with mandatory redaction & idempotency", () => {
  const tmp = makeTmpDir("agy-v111-distill-");
  const ws = path.join(tmp, "repo");
  const brainRoot = path.join(tmp, "brain");
  const convId = "conv-alpha-1001";
  const convBrain = path.join(brainRoot, convId);
  const memDir = path.join(tmp, "shared-mem");
  fs.mkdirSync(ws, { recursive: true });
  fs.mkdirSync(convBrain, { recursive: true });

  const dbPath = path.join(tmp, "context.db");
  const store = new ContextModeStore({ dbPath });
  try {
    // Disabled by default -> zero files written
    const offRes = distillSessionToMemory({
      store,
      workspaceDir: ws,
      sessionId: convId,
      conversationId: convId,
      cfg: { memoryBank: false, memoryDir: memDir }
    });
    assert.equal(offRes.skipped, true);
    assert.equal(fs.existsSync(memDir), false);

    // Populate structured checkpoint + brain artifacts containing secrets to verify forced redaction
    const fakeKey = "sk-ant-api03-AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA";
    const fakeGh = "ghp_1234567890abcdefghijklmnopqrstuvwxyz1234";
    store.recordModifiedFiles(convId, [path.join(ws, "src", "auth.js"), path.join(ws, "src", "cache.js")], {
      worktree: ws,
      tool: "apply_edits"
    });
    store.recordVerificationResult(convId, {
      kind: "test",
      command: "npm test -- auth.test.mjs",
      exitCode: 1,
      passed: false,
      summary: "1 failed",
      failureExcerpt: `AssertionError: token mismatch using ${fakeKey}`,
      worktree: ws
    });
    store.recordVerificationResult(convId, {
      kind: "build",
      command: "npm run verify:pkg",
      exitCode: 0,
      passed: true,
      summary: "PASS",
      worktree: ws
    });

    fs.writeFileSync(
      path.join(convBrain, "implementation_plan.md"),
      [
        "# Cross-Window SQLite WAL Architecture",
        "",
        "## Architecture Decisions",
        "- Keep zero third-party npm dependencies and isolate FTS5 memory under kind='memory'.",
        `- Never persist raw secrets like ${fakeGh} into plain Markdown.`,
        "",
        "## Verification",
        "- Run npm test and prefix:budget."
      ].join("\n"),
      "utf8"
    );
    fs.writeFileSync(
      path.join(convBrain, "task.md"),
      "- [x] Design lock + CAS engine\n- [x] Wire FTS5 search\n- [ ] Ship release\n",
      "utf8"
    );

    const cfg = {
      memoryBank: true,
      memoryAutoDistill: true,
      memoryDir: memDir,
      memoryMaxIndexLines: 200,
      memoryMaxTopicBytes: 32768,
      secretRedaction: false // Verify memory bank STILL forces secret redaction!
    };
    const first = distillSessionToMemory({
      store,
      workspaceDir: ws,
      sessionId: convId,
      conversationId: convId,
      trigger: "handoff",
      brainRoots: [brainRoot],
      stallContext: {
        severity: "stalled",
        phase: "LLM_INFLIGHT",
        causeId: "llm_silent_timeout",
        causeLabel: "LLM stream silent timeout",
        silentSec: 185,
        lastUserInput: "SUPER_PRIVATE_USER_PROMPT_DO_NOT_SAVE"
      },
      gitInfo: { branch: "feat/memory-bank", headOid: "abc1234" },
      cfg
    });

    assert.equal(first.ok, true);
    assert.equal(first.changed, true);
    assert.ok(first.writtenTopics.length >= 3);

    const indexMd = fs.readFileSync(path.join(memDir, MEMORY_INDEX_FILENAME), "utf8");
    const decisionsMd = fs.readFileSync(path.join(memDir, "topics", "decisions.md"), "utf8");
    const pitfallsMd = fs.readFileSync(path.join(memDir, "topics", "pitfalls.md"), "utf8");
    const sessionsMd = fs.readFileSync(path.join(memDir, "topics", "sessions.md"), "utf8");

    assert.match(indexMd, /<!-- agy-dart-memory rev:1 /);
    assert.match(indexMd, /topics\/decisions\.md/);
    assert.match(indexMd, /topics\/pitfalls\.md/);
    assert.match(indexMd, /topics\/sessions\.md/);

    assert.match(decisionsMd, /Cross-Window SQLite WAL Architecture/);
    assert.match(decisionsMd, /\[REDACTED:GITHUB_TOKEN\]/);
    assert.equal(decisionsMd.includes(fakeGh), false);

    assert.match(pitfallsMd, /AssertionError: token mismatch/);
    assert.match(pitfallsMd, /\[REDACTED:ANTHROPIC_KEY\]/);
    assert.equal(pitfallsMd.includes(fakeKey), false);
    assert.match(pitfallsMd, /llm_silent_timeout/);
    assert.equal(pitfallsMd.includes("SUPER_PRIVATE_USER_PROMPT_DO_NOT_SAVE"), false);

    assert.match(sessionsMd, /src\/auth\.js/);
    assert.match(sessionsMd, /2\/3 done/);
    assert.match(sessionsMd, /feat\/memory-bank/);

    // Second run with identical state must be 100% idempotent (zero duplicate entries)
    const second = distillSessionToMemory({
      store,
      workspaceDir: ws,
      sessionId: convId,
      conversationId: convId,
      trigger: "handoff",
      brainRoots: [brainRoot],
      stallContext: {
        severity: "stalled",
        phase: "LLM_INFLIGHT",
        causeId: "llm_silent_timeout",
        causeLabel: "LLM stream silent timeout",
        silentSec: 185
      },
      gitInfo: { branch: "feat/memory-bank", headOid: "abc1234" },
      cfg
    });
    assert.equal(second.ok, true);
    assert.equal(second.changed, false);
    assert.equal(fs.readFileSync(path.join(memDir, "topics", "decisions.md"), "utf8"), decisionsMd);
  } finally {
    store.close();
    rmSafe(tmp);
  }
});

test("Stage1-3: File lock stale reclaim, revision CAS conflict/retry, and 4-process parallel swarm write safety", async () => {
  const tmp = makeTmpDir("agy-v111-conc-");
  const memRoot = path.join(tmp, "mem");
  const topicsDir = path.join(memRoot, "topics");
  fs.mkdirSync(topicsDir, { recursive: true });
  const topicFile = path.join(topicsDir, "decisions.md");

  try {
    // 1. Stale lock (dead PID beyond grace window) is atomically reclaimed
    const lockPath = path.join(memRoot, MEMORY_LOCK_FILENAME);
    fs.writeFileSync(
      lockPath,
      JSON.stringify({ pid: 99999999, token: "dead-owner", acquiredAt: Date.now() - 10_000 }),
      "utf8"
    );
    const lock = acquireMemoryLock(memRoot, {
      timeoutMs: 1000,
      staleLockMs: 60_000,
      stalePidGraceMs: 1000,
      isPidAliveFn: () => false
    });
    assert.ok(lock, "Must reclaim lock owned by dead PID");
    lock.release();
    assert.equal(fs.existsSync(lockPath), false, "Lock file removed cleanly after release");

    // 2. CAS retry when an external tool modifies the file between read and lock acquire
    const r1 = updateMemoryFileWithCas(
      topicFile,
      () => ({ changed: true, body: "# Decisions\n\n- base-rule\n" }),
      { memoryRoot: memRoot, workspaceSlug: "repo" }
    );
    assert.equal(r1.ok, true);
    assert.equal(r1.rev, 1);

    let injectedExternalEdit = false;
    const r2 = updateMemoryFileWithCas(
      topicFile,
      (body) => ({ changed: true, body: `${body.trimEnd()}\n- agy-dart-entry\n` }),
      {
        memoryRoot: memRoot,
        workspaceSlug: "repo",
        beforeLockHook: () => {
          if (!injectedExternalEdit) {
            injectedExternalEdit = true;
            // Simulate Claude Code / external editor modifying file without lock
            const raw = fs.readFileSync(topicFile, "utf8");
            fs.writeFileSync(topicFile, `${raw.trimEnd()}\n- claude-code-external-note\n`, "utf8");
          }
        }
      }
    );
    assert.equal(r2.ok, true);
    assert.equal(r2.changed, true);
    assert.equal(r2.rev, 2);
    const mergedText = fs.readFileSync(topicFile, "utf8");
    assert.ok(mergedText.includes("base-rule"));
    assert.ok(mergedText.includes("claude-code-external-note"), "External edit preserved on CAS retry");
    assert.ok(mergedText.includes("agy-dart-entry"), "Incoming edit merged on CAS retry");

    // 3. Explicit expectedRev mismatch fails cleanly with conflict
    const conflict = updateMemoryFileWithCas(
      topicFile,
      (body) => ({ changed: true, body: `${body}\n- should-not-write\n` }),
      { memoryRoot: memRoot, expectedRev: 1 }
    );
    assert.equal(conflict.ok, false);
    assert.equal(conflict.conflict, true);
    assert.equal(conflict.reason, "cas_revision_mismatch");
    assert.equal(conflict.actualRev, 2);

    // 4. Multi-process parallel swarm write stress test (4 child Node processes writing concurrently)
    const memBankUrl = pathToFileURL(path.join(ROOT, "context", "lib", "memory-bank.js")).href;
    const workerCode = `
      const { updateMemoryFileWithCas } = await import(${JSON.stringify(memBankUrl)});
      const workerId = process.argv[1];
      const target = process.argv[2];
      const root = process.argv[3];
      for (let i = 0; i < 3; i++) {
        const res = updateMemoryFileWithCas(
          target,
          (body) => ({ changed: true, body: body.trimEnd() + "\\n- worker-" + workerId + "-item-" + i + "\\n" }),
          { memoryRoot: root, workspaceSlug: "swarm-repo", maxRetries: 10, lockTimeoutMs: 5000 }
        );
        if (!res.ok) {
          console.error(JSON.stringify(res));
          process.exit(1);
        }
      }
    `;
    const runWorker = (id) =>
      new Promise((resolve, reject) => {
        const child = spawn(process.execPath, ["--input-type=module", "-e", workerCode, id, topicFile, memRoot], {
          stdio: ["ignore", "pipe", "pipe"],
          windowsHide: true
        });
        let stderr = "";
        child.stderr.on("data", (d) => (stderr += d.toString("utf8")));
        child.on("error", reject);
        child.on("close", (code) => {
          if (code === 0) resolve();
          else reject(new Error(`Worker ${id} exited ${code}: ${stderr}`));
        });
      });

    await Promise.all([runWorker("A"), runWorker("B"), runWorker("C"), runWorker("D")]);
    const finalRaw = fs.readFileSync(topicFile, "utf8");
    const parsed = parseMemoryFileHeader(finalRaw);
    assert.equal(parsed.rev, 2 + 12, "Every concurrent update must advance rev monotonically without lost writes");
    for (const w of ["A", "B", "C", "D"]) {
      for (let i = 0; i < 3; i++) {
        assert.ok(finalRaw.includes(`worker-${w}-item-${i}`), `Missing concurrent write worker-${w}-item-${i}`);
      }
    }
  } finally {
    rmSafe(tmp);
  }
});

test("Stage1-4: Cross-window ctx_search recall, TTL/LRU/session-purge protection, and Stop/Archive/SessionStart 0-Turn-0 overhead", async () => {
  const tmp = makeTmpDir("agy-v111-e2e-");
  const ws = path.join(tmp, "workspace");
  const memDir = path.join(tmp, "mem-bank");
  const brainRoot = path.join(tmp, "brain");
  const dbPath = path.join(tmp, "context.db");
  const cfgPath = path.join(tmp, "config.json");
  fs.mkdirSync(ws, { recursive: true });
  fs.mkdirSync(path.join(brainRoot, "conv-day1"), { recursive: true });
  fs.writeFileSync(
    cfgPath,
    JSON.stringify({ memoryBank: true, memoryDir: memDir, memoryAutoDistill: true }),
    "utf8"
  );

  const store = new ContextModeStore({ dbPath });
  try {
    // Day 1: Record checkpoint + plan, trigger Stop hook -> distills & indexes into FTS5
    store.recordModifiedFiles("conv-day1", [path.join(ws, "lib", "billing.js")], { worktree: ws, tool: "edit_file" });
    store.recordVerificationResult("conv-day1", {
      kind: "test",
      command: "npm test -- billing.test.mjs",
      exitCode: 1,
      passed: false,
      summary: "currency rounding fail",
      failureExcerpt: "TypeError: DecimalRoundingOverflow in billing.js",
      worktree: ws
    });
    fs.writeFileSync(
      path.join(brainRoot, "conv-day1", "implementation_plan.md"),
      "# Billing Idempotency Key Strategy\n\n## Decisions\n- Use deterministic SHA-256 invoice idempotency keys to avoid double charges.\n",
      "utf8"
    );

    writeWatchdogLease(store, {
      conversationId: "conv-day1",
      rootSessionId: "conv-day1",
      cwd: ws,
      phase: WATCHDOG_PHASES.LLM_INFLIGHT,
      startedTs: Date.now() - 2000,
      updatedTs: Date.now() - 1000
    });

    const stopRes = await handleStopPayload(
      { conversationId: "conv-day1", cwd: ws },
      {
        store,
        effectiveCfg: { stallWatchdog: true, memoryBank: true, memoryAutoDistill: true, memoryDir: memDir },
        brainRoots: [brainRoot]
      }
    );
    assert.equal(stopRes.updated, true);
    assert.equal(stopRes.memoryDistill?.ok, true);
    assert.equal(stopRes.memoryDistill?.changed, true);

    // External tool (e.g., Claude Code / Codex) adds a custom topic file on disk
    fs.writeFileSync(
      path.join(memDir, "topics", "codex-notes.md"),
      "# Codex Migration Note\n\n- Always pass `--strict` when validating Antigravity plugin manifests.\n",
      "utf8"
    );

    // Day 2: Brand-new window ("conv-day2") searches via existing ctx_search (default scope="session"!)
    const prevCfgEnv = process.env.AGY_DART_CONFIG_PATH;
    process.env.AGY_DART_CONFIG_PATH = cfgPath;
    resetConfigCache();
    try {
      const tools = createTools({
        store,
        getCwd: () => ws,
        getWorkspaceState: () => ({ cwd: ws, confirmed: true, located: true }),
        getSessionId: () => "conv-day2"
      });

      const hitDecision = await tools.ctx_search({ queries: ["invoice idempotency"], cwd: ws });
      assert.ok(hitDecision.returned >= 1, "Day-2 default ctx_search must recall Day-1 plan decision");
      assert.match(hitDecision.hits[0].snippet, /idempotency/i);

      const hitPitfall = await tools.ctx_search({ queries: ["DecimalRoundingOverflow"], cwd: ws });
      assert.ok(hitPitfall.returned >= 1, "Day-2 ctx_search must recall Day-1 pitfall root cause");

      const hitExternal = await tools.ctx_search({ queries: ["Codex Migration"], scope: "worktree", cwd: ws });
      assert.ok(hitExternal.returned >= 1, "External tool Markdown topic must be auto-synced & searchable");

      // Protection checks: session purge, TTL prune, and LRU prune must NOT evict kind='memory'
      store.purge({ scope: "session", sessionId: "conv-day2" });
      store.pruneByTtl({ maxAgeDays: 0, vacuum: false });
      store.pruneStaleSources({ maxSourcesPerSession: 1, maxTotalSources: 1 });
      const stillIndexed = store.db.prepare("SELECT COUNT(*) AS cnt FROM sources WHERE kind = 'memory'").get();
      assert.ok(stillIndexed.cnt >= 4, `Memory sources must survive TTL/LRU/session purge (got ${stillIndexed.cnt})`);

      // Deleting a topic on disk cleans up its orphaned FTS5 source on next sync
      fs.unlinkSync(path.join(memDir, "topics", "codex-notes.md"));
      const resync = syncMemoryBankToFts(store, { workspaceDir: ws, cfg: { memoryBank: true, memoryDir: memDir } });
      assert.equal(resync.removed, 1);

      // ctx_doctor reports compact memoryBank status within 8.8 KB wire cap
      const doc = await tools.ctx_doctor({ cwd: ws });
      assert.equal(doc.features.memoryBankEnabled, true);
      assert.equal(doc.memoryBank.enabled, true);
      assert.ok(doc.memoryBank.topicCount >= 3);
      assert.ok(Buffer.byteLength(JSON.stringify(doc, null, 2), "utf8") <= 8400);
    } finally {
      if (prevCfgEnv === undefined) delete process.env.AGY_DART_CONFIG_PATH;
      else process.env.AGY_DART_CONFIG_PATH = prevCfgEnv;
      resetConfigCache();
    }

    // Watchdog archive node triggers distillation once
    store.recordModifiedFiles("conv-arch", [path.join(ws, "lib", "archive-target.js")], {
      worktree: ws,
      tool: "edit_file"
    });
    writeWatchdogLease(store, {
      conversationId: "conv-arch",
      rootSessionId: "conv-arch",
      cwd: ws,
      phase: WATCHDOG_PHASES.IDLE,
      subphase: "stopped",
      updatedTs: Date.now()
    });
    const monitor = new WatchdogMonitor({
      getStore: () => store,
      getConfig: () => ({ stallWatchdog: true, memoryBank: true, memoryAutoDistill: true, memoryDir: memDir }),
      lookupSummaryFn: (id) => (id === "conv-arch" ? { archived: true } : null)
    });
    assert.equal(monitor._isConversationArchived(store, "conv-arch"), true);
    const sessionsAfterArchive = fs.readFileSync(path.join(memDir, "topics", "sessions.md"), "utf8");
    assert.match(sessionsAfterArchive, /archive-target\.js/);
    assert.match(sessionsAfterArchive, /trigger=archive/);

    // Turn-0 ZERO context inflation: SessionStart with memoryBank ON vs OFF produces byte-identical output & 0 stderr
    const runStartHook = (envExtra) => {
      const res = spawnSync(process.execPath, [path.join(ROOT, "hooks", "session-start.mjs")], {
        input: JSON.stringify({ cwd: ws, workspacePaths: [ws], hookEventName: "SessionStart" }),
        encoding: "utf8",
        timeout: 8000,
        windowsHide: true,
        env: {
          ...process.env,
          AGY_DART_DB_PATH: dbPath,
          AGY_DART_CONFIG_PATH: cfgPath,
          AGY_DART_STABLE_PREFIX_ONLY: "1",
          ...envExtra
        }
      });
      assert.equal(res.status, 0, res.stderr);
      assert.equal(res.stderr, "", "SessionStart must emit exact 0-byte stderr");
      return res.stdout;
    };
    const outOff = runStartHook({ AGY_DART_DISABLE_MEMORY_BANK: "1" });
    const outOn = runStartHook({ AGY_DART_MEMORY_BANK: "1" });
    assert.equal(outOn, outOff, "SessionStart output must be byte-identical with memoryBank ON vs OFF (0 Turn-0 inflation)");
  } finally {
    store.close();
    rmSafe(tmp);
  }
});

test("Stage1-5: Audit regressions — mem: sourceId drill-down, opt-out hiding, stats purity, timed FP TTL, BOM/fences/postamble, dedup & symlink chain", async () => {
  const tmp = makeTmpDir("agy-v111-s1-audit-");
  const ws = path.join(tmp, "proj-audit");
  const outside = path.join(tmp, "outside");
  const memDir = path.join(tmp, "mem-audit");
  const dbPath = path.join(tmp, "context.db");
  const cfgPath = path.join(tmp, "config.json");
  fs.mkdirSync(ws, { recursive: true });
  fs.mkdirSync(outside, { recursive: true });
  fs.mkdirSync(path.join(memDir, "topics"), { recursive: true });

  const store = new ContextModeStore({ dbPath });
  const prevCfgEnv = process.env.AGY_DART_CONFIG_PATH;
  try {
    // 1. H3 + L3: intermediate symlink/junction inside workspace-relative memoryDir is rejected; file:// URI decoded
    const linkInsideWs = path.join(ws, "escape-link");
    try {
      fs.symlinkSync(outside, linkInsideWs, process.platform === "win32" ? "junction" : "dir");
      const escapedRoot = resolveMemoryRoot(ws, { memoryBank: true, memoryDir: "escape-link/nested-mem" }, { homeDir: tmp });
      assert.equal(escapedRoot, null, "Intermediate symlink in relative memoryDir must be rejected");
    } catch {
      // Skip symlink sub-check only if OS denies symlink/junction creation
    }
    const fromFileUri = resolveMemoryRoot(pathToFileURL(ws).toString(), { memoryBank: true, memoryDir: memDir }, { homeDir: tmp });
    assert.ok(fromFileUri, "file:// workspace URI must decode cleanly");

    // 2. M2: BOM + fenced code containing markers/### + manual postamble + oversized preamble safety
    const decisionsPath = path.join(memDir, "topics", "decisions.md");
    const fencedManual = [
      "\uFEFF<!-- agy-dart-memory rev:2 sha256:000000000000 updated:2026-11-29T00:00:00.000Z workspace:proj-audit -->",
      "# Topic: decisions",
      "",
      "```markdown",
      "## Auto-Distilled Entries",
      "### Fake Heading Inside Code Fence",
      "```",
      "",
      "## Auto-Distilled Entries",
      "",
      "### 2026-11-29 · Earlier Entry",
      "<!-- entry:aaaaaaaaaaaa -->",
      "- Existing distilled bullet.",
      "",
      "## Manual Appendix",
      "",
      "- User manual note after auto section must never be evicted."
    ].join("\n");
    fs.writeFileSync(decisionsPath, fencedManual, "utf8");

    // 3. M3: Single failing test with exitCode=null creates ONE pitfall entry (no duplicate unresolved, no "(exit null)")
    const convId = "conv-audit-dedup-0001";
    store.recordVerificationResult(convId, {
      kind: "test",
      command: "npm test",
      exitCode: null,
      passed: false,
      failureExcerpt: "Error: MissingDetailsBoom"
    });
    const distRes = distillSessionToMemory({
      store,
      workspaceDir: ws,
      sessionId: convId,
      conversationId: convId,
      trigger: "stop",
      cfg: { memoryBank: true, memoryAutoDistill: true, memoryDir: memDir }
    });
    assert.equal(distRes.ok, true);
    const pitfallsMd = fs.readFileSync(path.join(memDir, "topics", "pitfalls.md"), "utf8");
    const h3Matches = pitfallsMd.match(/^### /gm) || [];
    assert.equal(h3Matches.length, 1, `Single failing test must produce 1 pitfall entry, got:\n${pitfallsMd}`);
    assert.equal(pitfallsMd.includes("(exit null)"), false, "exitCode=null must never render as (exit null)");
    assert.equal(pitfallsMd.includes("unresolved test:"), false, "Must not duplicate covered failing test");

    // Verify BOM + manual appendix survived sync & subsequent decision append
    const decisionsParsed = parseMemoryFileHeader(fs.readFileSync(decisionsPath, "utf8"));
    assert.equal(decisionsParsed.hasHeader, true, "BOM must not break memory file header parsing");
    assert.equal(decisionsParsed.rev, 2);

    // Oversized preamble (> memoryMaxTopicBytes) must NOT corrupt user Markdown
    const hugePath = path.join(memDir, "topics", "huge-manual.md");
    const hugePreamble = `# Huge Manual\n\n\`\`\`js\n${"const x = 1;\n".repeat(420)}\`\`\`\n`;
    fs.writeFileSync(hugePath, hugePreamble, "utf8");
    const hugeRes = distillSessionToMemory({
      store,
      workspaceDir: ws,
      sessionId: "conv-huge",
      conversationId: "conv-huge",
      trigger: "stop",
      checkpoint: {
        updatedAt: new Date().toISOString(),
        modifiedFiles: ["a.js"],
        modifiedFileCount: 1,
        lastTest: { ok: false, command: "npm test", exitCode: 1, failureExcerpt: "Err" }
      },
      cfg: { memoryBank: true, memoryAutoDistill: true, memoryDir: memDir, memoryMaxTopicBytes: 4096 }
    });
    assert.equal(hugeRes.ok, true);
    assert.equal(fs.readFileSync(hugePath, "utf8"), hugePreamble, "Manual huge topic file remains untouched");

    // 4. H4 + M5: ctx_search drill-down with explicit sourceId="mem:..." works in session & worktree scopes,
    //    opt-out (memoryBank: false) immediately hides memory chunks, and stats are NOT inflated by kind='memory'
    fs.writeFileSync(cfgPath, JSON.stringify({ memoryBank: true, memoryDir: memDir }), "utf8");
    process.env.AGY_DART_CONFIG_PATH = cfgPath;
    resetConfigCache();

    const tools = createTools({
      store,
      getCwd: () => ws,
      getWorkspaceState: () => ({ cwd: ws, confirmed: true, located: true }),
      getSessionId: () => "conv-fresh-window"
    });
    const broadHit = await tools.ctx_search({ queries: ["MissingDetailsBoom"], cwd: ws });
    assert.ok(broadHit.returned >= 1);
    const memSourceId = broadHit.hits[0].sourceId;
    assert.ok(memSourceId.startsWith("mem:"));

    const drillSession = await tools.ctx_search({ queries: ["MissingDetailsBoom"], sourceId: memSourceId, scope: "session", cwd: ws });
    assert.ok(drillSession.returned >= 1, "ctx_search(sourceId:'mem:...') must return hits in default scope='session'");

    const lowerDriveWs = process.platform === "win32" ? ws[0].toLowerCase() + ws.slice(1) : ws;
    const drillWorktree = await tools.ctx_search({ queries: ["MissingDetailsBoom"], sourceId: memSourceId, scope: "worktree", cwd: lowerDriveWs });
    assert.ok(drillWorktree.returned >= 1, "ctx_search(sourceId:'mem:...') must return hits in scope='worktree' across drive case");

    // Stats purity: memory sources must NOT inflate totalRawBytes/keptOutBytes or getDistinctSessionCount
    const statsAll = store.getStats("all");
    assert.equal(statsAll.totalRawBytes, 0, "Memory bank indexing must not inflate saved bytes");
    assert.equal(store.getDistinctSessionCount(), 0, "memory:<hash> must not count as a user session");

    // Opt-out immediately stops returning memory chunks even if still in SQLite
    fs.writeFileSync(cfgPath, JSON.stringify({ memoryBank: false, memoryDir: memDir }), "utf8");
    resetConfigCache();
    const hitWhenDisabled = await tools.ctx_search({ queries: ["MissingDetailsBoom"], cwd: ws });
    assert.equal(hitWhenDisabled.returned, 0, "Disabling memoryBank must immediately stop returning stale memory hits");

    // 5. M1: memory_distill_fp:* is stored as timed meta and pruned by pruneByTtl({ maxAgeDays: 0 })
    const fpBefore = store.db.prepare("SELECT COUNT(*) AS cnt FROM meta WHERE key LIKE 'memory_distill_fp:%'").get();
    assert.ok(fpBefore.cnt >= 1);
    store.pruneByTtl({ maxAgeDays: 0, vacuum: false });
    const fpAfter = store.db.prepare("SELECT COUNT(*) AS cnt FROM meta WHERE key LIKE 'memory_distill_fp:%'").get();
    assert.equal(fpAfter.cnt, 0, "memory_distill_fp:* must be pruned by pruneByTtl");
  } finally {
    store.close();
    if (prevCfgEnv === undefined) delete process.env.AGY_DART_CONFIG_PATH;
    else process.env.AGY_DART_CONFIG_PATH = prevCfgEnv;
    resetConfigCache();
    rmSafe(tmp);
  }
});

test("Stage1-6: Subagent isolation, archive retry after lock timeout, and GET /api/handoff read-only purity", async () => {
  const tmp = makeTmpDir("agy-v111-s1-iso-");
  const ws = path.join(tmp, "proj-iso");
  const memDir = path.join(tmp, "mem-iso");
  const dbPath = path.join(tmp, "context.db");
  const cfgPath = path.join(tmp, "config.json");
  fs.mkdirSync(ws, { recursive: true });
  fs.writeFileSync(cfgPath, JSON.stringify({ memoryBank: true, memoryAutoDistill: true, memoryDir: memDir }), "utf8");

  const prevDb = process.env.AGY_DART_DB_PATH;
  const prevCfg = process.env.AGY_DART_CONFIG_PATH;
  process.env.AGY_DART_DB_PATH = dbPath;
  process.env.AGY_DART_CONFIG_PATH = cfgPath;
  resetConfigCache();
  closeRuntimeStore();

  const store = new ContextModeStore({ dbPath });
  try {
    // 1. Archived subagent (summary.isSubagent: true) must NOT distill into memory bank
    store.recordModifiedFiles("sub-arch-1", [path.join(ws, "subagent-secret.js")], { worktree: ws, tool: "edit_file" });
    store.recordSessionWorkspace("sub-arch-1", ws);
    const monitor = new WatchdogMonitor({
      getStore: () => store,
      getConfig: () => ({ stallWatchdog: true, memoryBank: true, memoryAutoDistill: true, memoryDir: memDir }),
      lookupSummaryFn: (id) => {
        if (id === "sub-arch-1") return { archived: true, isSubagent: true, parentConversationId: "root-parent" };
        if (id === "root-arch-retry") return { archived: true };
        return null;
      }
    });
    assert.equal(monitor._isConversationArchived(store, "sub-arch-1"), true);
    assert.equal(fs.existsSync(path.join(memDir, "topics", "sessions.md")), false, "Subagent archive must not distill");

    // 2. M4: Archive distillation retries after transient lock contention & uses resolveSessionWorkspace fallback
    store.recordModifiedFiles("root-arch-retry", [path.join(ws, "retry-recovered.js")], { worktree: ws, tool: "edit_file" });
    store.recordSessionWorkspace("root-arch-retry", ws);
    fs.mkdirSync(memDir, { recursive: true });
    const held = acquireMemoryLock(memDir, { timeoutMs: 200 });
    assert.ok(held);
    try {
      // First attempt hits lock_timeout -> must NOT mark memory_archived:* permanently
      assert.equal(monitor._isConversationArchived(store, "root-arch-retry"), true);
      assert.equal(store.getTimedMeta("memory_archived:root-arch-retry", ""), "");
    } finally {
      held.release();
    }
    // Second attempt succeeds after lock release
    assert.equal(monitor._isConversationArchived(store, "root-arch-retry"), true);
    assert.equal(store.getTimedMeta("memory_archived:root-arch-retry", ""), "1");
    assert.match(fs.readFileSync(path.join(memDir, "topics", "sessions.md"), "utf8"), /retry-recovered\.js/);
  } finally {
    store.close();
  }

  // 3. M6: GET /api/handoff must NOT write to memory bank, while POST /api/handoff does (for non-subagent)
  const memDirHttp = path.join(tmp, "mem-http");
  fs.writeFileSync(cfgPath, JSON.stringify({ memoryBank: true, memoryAutoDistill: true, memoryDir: memDirHttp }), "utf8");
  resetConfigCache();
  closeRuntimeStore();
  const s2 = new ContextModeStore({ dbPath });
  s2.recordModifiedFiles("conv-http-1", [path.join(ws, "handoff-only.js")], { worktree: ws, tool: "edit_file" });
  writeWatchdogLease(s2, {
    conversationId: "conv-http-1",
    rootSessionId: "conv-http-1",
    cwd: ws,
    phase: WATCHDOG_PHASES.IDLE,
    subphase: "stopped",
    updatedTs: Date.now()
  });
  const nativeCopies = [
    { id: "conv-http-prompt", mode: "agent", includeHandoffPrompt: true },
    { id: "conv-http-brief", mode: "full" },
    { id: "conv-http-compact", mode: "agent" }
  ];
  for (const { id } of nativeCopies) {
    s2.recordModifiedFiles(id, [path.join(ws, id + ".js")], { worktree: ws, tool: "edit_file" });
    writeWatchdogLease(s2, {
      conversationId: id, rootSessionId: id, cwd: ws,
      phase: WATCHDOG_PHASES.IDLE, subphase: "stopped", updatedTs: Date.now()
    });
  }
  s2.close();

  const csrfToken = "handoff-mem-csrf";
  const srv = createStandaloneServer({ csrfToken });
  const reqJson = (port, urlPath, method, body) =>
    new Promise((resolve, reject) => {
      const payload = body ? JSON.stringify(body) : "";
      const req = http.request(
        {
          hostname: "127.0.0.1",
          port,
          path: urlPath,
          method,
          headers: {
            Host: `127.0.0.1:${port}`,
            "X-Agy-Dart-Token": csrfToken,
            ...(body ? { "Content-Type": "application/json", "Content-Length": Buffer.byteLength(payload) } : {})
          }
        },
        (res) => {
          const chunks = [];
          res.on("data", (c) => chunks.push(c));
          res.on("end", () => resolve({ status: res.statusCode, text: Buffer.concat(chunks).toString("utf8") }));
        }
      );
      req.on("error", reject);
      if (payload) req.write(payload);
      req.end();
    });

  try {
    await new Promise((resolve) => srv.listen(0, "127.0.0.1", resolve));
    const port = srv.address().port;
    const getRes = await reqJson(port, `/api/handoff?conversationId=conv-http-1`, "GET", null);
    assert.equal(getRes.status, 200);
    assert.equal(fs.existsSync(path.join(memDirHttp, "topics", "sessions.md")), false, "Read-only GET /api/handoff must not write memory bank");
    for (const { id, ...payload } of nativeCopies) {
      const copyRes = await reqJson(port, "/api/handoff", "POST", {
        scope: "conversation", conversationId: id,
        conversationConfirmed: true, forCopy: true, ...payload
      });
      assert.equal(copyRes.status, 200);
      assert.equal(fs.existsSync(path.join(memDirHttp, "topics", "sessions.md")), false, "marked copy must not distill");
      console.log("MARKED COPY " + id + " -> no sessions.md");
    }
    for (const { id, ...payload } of nativeCopies) {
      const copyRes = await reqJson(port, "/api/handoff", "POST", {
        scope: "conversation", conversationId: id,
        conversationConfirmed: true, ...payload
      });
      assert.equal(copyRes.status, 200);
      assert.ok(fs.readFileSync(path.join(memDirHttp, "topics", "sessions.md"), "utf8").includes(id + ".js"), "unmarked copy must reproduce distillation in isolated fixture");
      console.log("UNMARKED COPY " + id + " -> wrote synthetic file marker");
    }

    const postRes = await reqJson(port, "/api/handoff", "POST", {
      conversationId: "conv-http-1",
      conversationConfirmed: true
    });
    assert.equal(postRes.status, 200);
    assert.equal(fs.existsSync(path.join(memDirHttp, "topics", "sessions.md")), true, "POST /api/handoff must distill memory bank");
  } finally {
    await new Promise((resolve) => srv.close(resolve));
    closeRuntimeStore();
    if (prevDb === undefined) delete process.env.AGY_DART_DB_PATH;
    else process.env.AGY_DART_DB_PATH = prevDb;
    if (prevCfg === undefined) delete process.env.AGY_DART_CONFIG_PATH;
    else process.env.AGY_DART_CONFIG_PATH = prevCfg;
    resetConfigCache();
    rmSafe(tmp);
  }
});

test("B1: ensureSafeChildInRoot survives lock-file TOCTOU via canonical ancestor alias while rejecting real symlink escapes", async () => {
  const tmp = makeTmpDir("agy-b1-lock-toctou-");
  const realParent = path.join(tmp, "real-parent");
  const realMem = path.join(realParent, "mem");
  const realTopics = path.join(realMem, "topics");
  const aliasParent = path.join(tmp, "alias-parent");
  fs.mkdirSync(realTopics, { recursive: true });
  fs.symlinkSync(realParent, aliasParent, process.platform === "win32" ? "junction" : "dir");

  const aliasMem = path.join(aliasParent, "mem");
  const aliasLock = path.join(aliasMem, MEMORY_LOCK_FILENAME);
  const aliasTopicFile = path.join(aliasMem, "topics", "decisions.md");

  try {
    // 1. Deterministic TOCTOU: .memory.lock exists during existsSync/lstatSync then disappears right at realpathSync
    const origNative = fs.realpathSync.native;
    const origRealpath = fs.realpathSync;
    const lockNorm = process.platform === "win32" ? path.resolve(aliasLock).toLowerCase() : path.resolve(aliasLock);
    for (const errCode of process.platform === "win32" ? ["ENOENT", "EPERM"] : ["ENOENT"]) {
      fs.writeFileSync(
        aliasLock,
        JSON.stringify({ pid: 99999999, token: "vanishing-owner", acquiredAt: Date.now() - 10_000 }),
        "utf8"
      );
      let injected = false;
      const intercept = (origFn) =>
        function (p, ...rest) {
          const norm = process.platform === "win32" ? path.resolve(String(p)).toLowerCase() : path.resolve(String(p));
          if (!injected && norm === lockNorm) {
            injected = true;
            try {
              fs.unlinkSync(aliasLock);
            } catch {}
            const e = new Error(`Simulated ${errCode} race on lock file`);
            e.code = errCode;
            throw e;
          }
          return origFn.call(this, p, ...rest);
        };
      fs.realpathSync = intercept(origRealpath);
      if (typeof origNative === "function") {
        fs.realpathSync.native = intercept(origNative);
      }
      try {
        const lock = acquireMemoryLock(aliasMem, {
          timeoutMs: 1000,
          staleLockMs: 60_000,
          stalePidGraceMs: 1000,
          isPidAliveFn: () => false
        });
        assert.equal(injected, true, `TOCTOU fault (${errCode}) must have fired`);
        assert.ok(lock, `acquireMemoryLock must not fail with false unsafe_path on ${errCode} TOCTOU via alias ancestor`);
        lock.release();
      } finally {
        fs.realpathSync = origRealpath;
        if (typeof origNative === "function") {
          fs.realpathSync.native = origNative;
        }
        try {
          fs.unlinkSync(aliasLock);
        } catch {}
      }
    }

    // 2. Real 4-process concurrent writes through the alias ancestor path
    const seed = updateMemoryFileWithCas(
      aliasTopicFile,
      () => ({ changed: true, body: "# Decisions\n\n- base\n" }),
      { memoryRoot: aliasMem, workspaceSlug: "alias-repo" }
    );
    assert.equal(seed.ok, true);
    const memBankUrl = pathToFileURL(path.join(ROOT, "context", "lib", "memory-bank.js")).href;
    const workerCode = `
      const { updateMemoryFileWithCas } = await import(${JSON.stringify(memBankUrl)});
      const workerId = process.argv[1];
      const target = process.argv[2];
      const root = process.argv[3];
      for (let i = 0; i < 3; i++) {
        const res = updateMemoryFileWithCas(
          target,
          (body) => ({ changed: true, body: body.trimEnd() + "\\n- alias-" + workerId + "-" + i + "\\n" }),
          { memoryRoot: root, workspaceSlug: "alias-repo", maxRetries: 10, lockTimeoutMs: 5000 }
        );
        if (!res.ok) {
          console.error(JSON.stringify(res));
          process.exit(1);
        }
      }
    `;
    const runWorker = (id) =>
      new Promise((resolve, reject) => {
        const child = spawn(process.execPath, ["--input-type=module", "-e", workerCode, id, aliasTopicFile, aliasMem], {
          stdio: ["ignore", "pipe", "pipe"],
          windowsHide: true
        });
        let stderr = "";
        child.stderr.on("data", (d) => (stderr += d.toString("utf8")));
        child.on("error", reject);
        child.on("close", (code) => {
          if (code === 0) resolve();
          else reject(new Error(`Alias worker ${id} exited ${code}: ${stderr}`));
        });
      });
    await Promise.all([runWorker("A"), runWorker("B"), runWorker("C"), runWorker("D")]);
    const finalRaw = fs.readFileSync(aliasTopicFile, "utf8");
    assert.equal(parseMemoryFileHeader(finalRaw).rev, 1 + 12);

    // 3. Real symlink/junction escape inside memoryRoot MUST still be rejected
    const outsideDir = path.join(tmp, "outside");
    fs.mkdirSync(outsideDir, { recursive: true });
    const escapedTopicsSub = path.join(realTopics, "escaped");
    fs.symlinkSync(outsideDir, escapedTopicsSub, process.platform === "win32" ? "junction" : "dir");
    const escapedRes = updateMemoryFileWithCas(
      path.join(aliasMem, "topics", "escaped", "pwn.md"),
      () => ({ changed: true, body: "# pwn\n" }),
      { memoryRoot: aliasMem }
    );
    assert.equal(escapedRes.ok, false);
    assert.equal(escapedRes.reason, "unsafe_path");

    // 4. Direct symlink/junction at memoryRoot itself MUST still be rejected
    const directRootLink = path.join(tmp, "direct-mem-link");
    fs.symlinkSync(realMem, directRootLink, process.platform === "win32" ? "junction" : "dir");
    assert.equal(acquireMemoryLock(directRootLink, { timeoutMs: 200 }), null);
  } finally {
    rmSafe(tmp);
  }
});
