import assert from "node:assert/strict";
import { createHash, generateKeyPairSync, sign as signBytes } from "node:crypto";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import test from "node:test";

import {
  estimateCalibratedTtl,
  parseTranscriptLines,
  readTranscriptStepsIncremental,
  resetIncrementalTranscriptCache,
  resolveModelProfile
} from "../context/lib/cache-analyzer.js";
import { ContextModeStore } from "../context/lib/store.js";
import {
  MAX_ARCHIVED_DISTILLED_ENTRIES,
  WATCHDOG_PHASES,
  WatchdogMonitor,
  readWatchdogLease,
  writeWatchdogLease
} from "../context/lib/watchdog.js";
import {
  ISLAND_BINARY_ASSET_NAME,
  ISLAND_BINARY_META_NAME,
  ISLAND_BINARY_OLD_NAME,
  ensureNativeIslandBinary,
  resetIslandBinaryEnsureState,
  resetNativeIslandCircuit,
  resolveVerifiedNativeIslandBinary
} from "../sidecars/dashboard/island-binary.mjs";
import { createUpdateCoordinator } from "../sidecars/dashboard/update-coordinator.mjs";
import {
  CN_MIRROR_PREFIXES,
  ISLAND_WIN_X64_ASSET_NAME,
  LATEST_MANIFEST_JSDELIVR_URL,
  LATEST_MANIFEST_RAW_URL,
  LATEST_RELEASE_API,
  RELEASE_MANIFEST_KEY_ID,
  RELEASE_MANIFEST_SIGNATURE_ALG,
  REPO,
  buildIslandBinarySigningPayload,
  buildReleaseManifestSigningPayload,
  buildVersionCheckCandidates,
  createVersionChecker
} from "../sidecars/dashboard/version-check.mjs";

function makeTempDir(prefix) {
  return fs.mkdtempSync(path.join(os.tmpdir(), prefix));
}

function sha256Hex(buf) {
  return createHash("sha256").update(buf).digest("hex");
}

function makeFakePe(label) {
  return Buffer.concat([Buffer.from([0x4d, 0x5a, 0x90, 0x00]), Buffer.from(`fake-island-pe:${label}`, "utf8")]);
}

function makeKeypair() {
  const { publicKey, privateKey } = generateKeyPairSync("ed25519");
  return {
    publicKeyPem: publicKey.export({ type: "spki", format: "pem" }),
    privateKey
  };
}

function signManifest(manifest, privateKey) {
  const payload = buildReleaseManifestSigningPayload(manifest);
  assert.ok(payload, "Test manifest must produce canonical payload");
  return {
    ...manifest,
    signatureAlg: RELEASE_MANIFEST_SIGNATURE_ALG,
    signatureKeyId: RELEASE_MANIFEST_KEY_ID,
    signature: signBytes(null, Buffer.from(payload, "utf8"), privateKey).toString("base64")
  };
}

function makeDualSignedManifest({ version, tgzSha, exeSha, privateKey }) {
  const tag = `v${version}`;
  const tgzName = `agy-dart-${version}.tgz`;
  const tgzUrl = `https://github.com/${REPO}/releases/download/${tag}/${tgzName}`;
  const rootManifest = signManifest(
    {
      version,
      tag,
      assetName: tgzName,
      assetUrl: tgzUrl,
      assetSha256: tgzSha,
      assetFormat: "tgz"
    },
    privateKey
  );
  const islandFields = {
    version,
    tag,
    platform: "win32-x64",
    assetName: ISLAND_WIN_X64_ASSET_NAME,
    assetUrl: `https://github.com/${REPO}/releases/download/${tag}/${ISLAND_WIN_X64_ASSET_NAME}`,
    assetSha256: exeSha
  };
  const islandPayload = buildIslandBinarySigningPayload(islandFields);
  assert.ok(islandPayload);
  return {
    ...rootManifest,
    islandWinX64: {
      ...islandFields,
      signatureAlg: RELEASE_MANIFEST_SIGNATURE_ALG,
      signatureKeyId: RELEASE_MANIFEST_KEY_ID,
      signature: signBytes(null, Buffer.from(islandPayload, "utf8"), privateKey).toString("base64")
    }
  };
}

function makeJsonRes(status, obj, url = "") {
  const buf = Buffer.from(JSON.stringify(obj), "utf8");
  return {
    ok: status >= 200 && status < 300,
    status,
    url,
    headers: new Map([["content-length", String(buf.byteLength)]]),
    arrayBuffer: async () => buf,
    json: async () => obj
  };
}

function makeBytesRes(status, buf, url = "") {
  return {
    ok: status >= 200 && status < 300,
    status,
    url,
    headers: new Map([["content-length", String(buf.byteLength)]]),
    arrayBuffer: async () => buf
  };
}

// ============================================================================
// 1. Watchdog hardening: markIdle CAS, _archivedDistilled LRU cap,
//    _tickWithScopedConfig Turn-0 backfill preservation, and b95395db contract
// ============================================================================

test("v1.21.14-1a: WatchdogMonitor.markIdle uses CAS so concurrent PreInvocation turn starts are never clobbered", (t) => {
  const tmpDir = makeTempDir("agy-v12114-markidle-");
  const dbPath = path.join(tmpDir, "ctx.db");
  const store = new ContextModeStore({ dbPath });
  store.open();
  t.after(() => {
    store.close();
    fs.rmSync(tmpDir, { recursive: true, force: true, maxRetries: 5, retryDelay: 50 });
  });

  const t0 = 1_800_000_000_000;
  writeWatchdogLease(store, {
    conversationId: "conv-cas-race",
    rootSessionId: "conv-cas-race",
    phase: WATCHDOG_PHASES.LLM_INFLIGHT,
    subphase: "high_ctx",
    startedTs: t0,
    phaseChangedTs: t0,
    updatedTs: t0,
    lastHeartbeatTs: t0,
    lastUserInput: "stale stuck turn"
  });

  const monitor = new WatchdogMonitor({
    getStore: () => store,
    getConfig: () => ({ stallWatchdog: true, ttlKeepalive: false, ttlDesktopNotify: false }),
    nowFn: () => t0 + 5_000,
    monoNsFn: () => 10_000_000_000n,
    findTranscriptFn: () => null,
    lookupSummaryFn: () => null
  });

  // 1. TOCTOU race: concurrent PreInvocation updates the lease right before markIdle's CAS tx commits
  const origWriteTx = store._withWriteTx.bind(store);
  let injectedRace = false;
  store._withWriteTx = (fn) => {
    if (!injectedRace) {
      injectedRace = true;
      origWriteTx(() => {
        writeWatchdogLease(store, {
          conversationId: "conv-cas-race",
          rootSessionId: "conv-cas-race",
          phase: WATCHDOG_PHASES.LLM_INFLIGHT,
          subphase: "high_ctx",
          startedTs: t0 + 1_000,
          phaseChangedTs: t0 + 1_000,
          updatedTs: t0 + 1_000,
          lastHeartbeatTs: t0 + 1_000,
          hookEvent: "PreInvocation",
          lastUserInput: "brand new concurrent turn"
        });
      });
    }
    return origWriteTx(fn);
  };

  const raceRes = monitor.markIdle("conv-cas-race", "user_marked_idle");
  store._withWriteTx = origWriteTx;

  assert.equal(injectedRace, true);
  assert.equal(raceRes.ok, false, "Stale markIdle must fail closed when lease changed concurrently");
  assert.equal(raceRes.phase, WATCHDOG_PHASES.LLM_INFLIGHT);
  const afterRace = readWatchdogLease(store, "conv-cas-race");
  assert.equal(afterRace.phase, WATCHDOG_PHASES.LLM_INFLIGHT, "Concurrent PreInvocation phase must stay intact");
  assert.equal(afterRace.updatedTs, t0 + 1_000);
  assert.equal(afterRace.lastUserInput, "brand new concurrent turn");

  // 2. Explicit stale expectedUpdatedTs CAS also rejects without clobbering
  const explicitStale = monitor.markIdle("conv-cas-race", "user_marked_idle", {
    expectedUpdatedTs: t0,
    expectedPhase: WATCHDOG_PHASES.LLM_INFLIGHT
  });
  assert.equal(explicitStale.ok, false);
  assert.equal(readWatchdogLease(store, "conv-cas-race").phase, WATCHDOG_PHASES.LLM_INFLIGHT);

  // 3. Uncontested markIdle succeeds cleanly
  const cleanRes = monitor.markIdle("conv-cas-race", "user_marked_idle");
  assert.equal(cleanRes.ok, true);
  assert.equal(cleanRes.phase, WATCHDOG_PHASES.IDLE);
  const afterClean = readWatchdogLease(store, "conv-cas-race");
  assert.equal(afterClean.phase, WATCHDOG_PHASES.IDLE);
  assert.equal(afterClean.subphase, "user_cleared");
});

test("v1.21.14-1b: WatchdogMonitor._archivedDistilled enforces bounded 2048-entry LRU cap", (t) => {
  const tmpDir = makeTempDir("agy-v12114-arch-lru-");
  const dbPath = path.join(tmpDir, "ctx.db");
  const store = new ContextModeStore({ dbPath });
  store.open();
  t.after(() => {
    store.close();
    fs.rmSync(tmpDir, { recursive: true, force: true, maxRetries: 5, retryDelay: 50 });
  });

  assert.equal(MAX_ARCHIVED_DISTILLED_ENTRIES, 2048);
  const monitor = new WatchdogMonitor({
    getStore: () => store,
    getConfig: () => ({ memoryBank: true, memoryAutoDistill: true }),
    findTranscriptFn: () => null,
    lookupSummaryFn: () => null
  });

  // Populate via _maybeDistillArchivedConversation (subagent/no-workspace marks in-memory without touching disk)
  const total = MAX_ARCHIVED_DISTILLED_ENTRIES + 52;
  for (let i = 0; i < total; i += 1) {
    const cid = `conv-archived-${i}`;
    // Touch conv-archived-0 right before cap fills so LRU promotes it past conv-archived-1
    if (i === MAX_ARCHIVED_DISTILLED_ENTRIES) {
      monitor._maybeDistillArchivedConversation(store, "conv-archived-0", {
        conversationId: "conv-archived-0",
        isSubagent: true
      });
    }
    monitor._maybeDistillArchivedConversation(store, cid, { conversationId: cid, isSubagent: true });
  }

  assert.equal(
    monitor._archivedDistilled.size,
    MAX_ARCHIVED_DISTILLED_ENTRIES,
    "Set size must stay strictly capped at 2048 entries"
  );
  assert.equal(
    monitor._archivedDistilled.has("conv-archived-0"),
    true,
    "Recently accessed entry must survive LRU eviction"
  );
  assert.equal(
    monitor._archivedDistilled.has("conv-archived-1"),
    false,
    "Oldest unaccessed entry must be evicted"
  );
  assert.equal(
    monitor._archivedDistilled.has(`conv-archived-${total - 1}`),
    true,
    "Newest entry must be retained"
  );
});

test("v1.21.14-1c: _tickWithScopedConfig preserves Turn-0 backfill in _lastEvaluated and tick().evaluated across mixed and all-idle paths, and honors b95395db ttlDesktopNotify warming gate", async (t) => {
  const tmpDir = makeTempDir("agy-v12114-turn0-");
  const dbPath = path.join(tmpDir, "ctx.db");
  const store = new ContextModeStore({ dbPath });
  store.open();
  t.after(() => {
    store.close();
    fs.rmSync(tmpDir, { recursive: true, force: true, maxRetries: 5, retryDelay: 50 });
  });

  const t0 = 1_800_100_000_000;
  const txIdlePath = path.join(tmpDir, "conv-turn0-idle.jsonl");
  fs.writeFileSync(
    txIdlePath,
    [
      JSON.stringify({ type: "USER_INPUT", step_index: 0, created_at: new Date(t0 - 15_000).toISOString(), content: "hi" }),
      JSON.stringify({
        type: "PLANNER_RESPONSE",
        step_index: 1,
        created_at: new Date(t0 - 2_000).toISOString(),
        model: "claude-sonnet-4-6",
        usage: { input_tokens: 92_000, cache_read_input_tokens: 0, output_tokens: 120 }
      })
    ].join("\n") + "\n",
    "utf8"
  );

  // Mixed path: 1 active lease + 1 idle lease with contextTokens=0 needing Turn-0 backfill
  writeWatchdogLease(store, {
    conversationId: "conv-active-peer",
    rootSessionId: "conv-active-peer",
    phase: WATCHDOG_PHASES.LLM_INFLIGHT,
    subphase: "normal",
    startedTs: t0 + 240_000,
    phaseChangedTs: t0 + 240_000,
    updatedTs: t0 + 240_000,
    lastHeartbeatTs: t0 + 240_000
  });
  writeWatchdogLease(store, {
    conversationId: "conv-turn0-idle",
    rootSessionId: "conv-turn0-idle",
    phase: WATCHDOG_PHASES.IDLE,
    subphase: "stopped",
    stopReason: "NO_TOOL_CALL",
    contextTokens: 0,
    cacheTtlSec: 300,
    transcriptPath: txIdlePath,
    cacheOriginTs: t0,
    idleAnchorTs: t0,
    phaseChangedTs: t0,
    updatedTs: t0,
    lastHeartbeatTs: t0
  });

  const sentKeepalives = [];
  const monMixed = new WatchdogMonitor({
    getStore: () => store,
    getConfig: () => ({
      stallWatchdog: true,
      ttlKeepalive: true,
      ttlKeepaliveMaxCount: 1,
      ttlKeepaliveLeadSec: 60,
      ttlKeepaliveMinContextPct: 15,
      ttlDesktopNotify: false
    }),
    nowFn: () => t0 + 250_000, // 50s left <= 60s lead
    monoNsFn: () => 50_000_000_000n,
    findTranscriptFn: () => null,
    lookupSummaryFn: () => null,
    keepaliveSendFn: async (p) => {
      sentKeepalives.push(p);
      return { ok: true };
    }
  });

  const mixedTick = monMixed.tick();
  await Promise.resolve();

  const mixedLast = monMixed._lastEvaluated.get("conv-turn0-idle");
  const mixedReturned = mixedTick.evaluated.find((e) => e.conversationId === "conv-turn0-idle");
  assert.equal(mixedLast?.contextTokens, 92_000, "Mixed path _lastEvaluated must retain Turn-0 backfilled contextTokens");
  assert.equal(mixedReturned?.contextTokens, 92_000, "Mixed path tick().evaluated must retain Turn-0 backfilled contextTokens");
  assert.equal(mixedLast?.model, "claude-sonnet-4-6");

  // All-idle fast path: fresh idle lease with contextTokens=0
  store.deleteMeta("watchdog_lease:conv-active-peer");
  store.deleteMeta("watchdog_lease:conv-turn0-idle");
  const txIdle2 = path.join(tmpDir, "conv-turn0-all-idle.jsonl");
  fs.writeFileSync(
    txIdle2,
    [
      JSON.stringify({ type: "USER_INPUT", step_index: 0, created_at: new Date(t0 - 10_000).toISOString(), content: "go" }),
      JSON.stringify({
        type: "PLANNER_RESPONSE",
        step_index: 1,
        created_at: new Date(t0 - 1_000).toISOString(),
        model: "claude-sonnet-4-6",
        usage: { input_tokens: 88_000, cache_read_input_tokens: 0, output_tokens: 100 }
      })
    ].join("\n") + "\n",
    "utf8"
  );
  writeWatchdogLease(store, {
    conversationId: "conv-turn0-all-idle",
    rootSessionId: "conv-turn0-all-idle",
    phase: WATCHDOG_PHASES.IDLE,
    subphase: "stopped",
    stopReason: "NO_TOOL_CALL",
    contextTokens: 0,
    cacheTtlSec: 300,
    transcriptPath: txIdle2,
    cacheOriginTs: t0,
    idleAnchorTs: t0,
    phaseChangedTs: t0,
    updatedTs: t0,
    lastHeartbeatTs: t0
  });

  const monAllIdle = new WatchdogMonitor({
    getStore: () => store,
    getConfig: () => ({
      stallWatchdog: true,
      ttlKeepalive: true,
      ttlKeepaliveMaxCount: 1,
      ttlKeepaliveLeadSec: 60,
      ttlKeepaliveMinContextPct: 15,
      ttlDesktopNotify: false
    }),
    nowFn: () => t0 + 250_000,
    monoNsFn: () => 60_000_000_000n,
    findTranscriptFn: () => null,
    lookupSummaryFn: () => null,
    keepaliveSendFn: async () => ({ ok: true })
  });
  const idleTick = monAllIdle.tick();
  const idleLast = monAllIdle._lastEvaluated.get("conv-turn0-all-idle");
  const idleReturned = idleTick.evaluated.find((e) => e.conversationId === "conv-turn0-all-idle");
  assert.equal(idleLast?.contextTokens, 88_000, "All-idle path _lastEvaluated must retain Turn-0 backfill");
  assert.equal(idleReturned?.contextTokens, 88_000, "All-idle path tick().evaluated must retain Turn-0 backfill");

  // Intentional b95395db contract: ttlDesktopNotify stays silent when session warming is OFF, fires when enabled
  store.deleteMeta("watchdog_lease:conv-turn0-all-idle");
  writeWatchdogLease(store, {
    conversationId: "conv-b95395db",
    rootSessionId: "conv-b95395db",
    phase: WATCHDOG_PHASES.IDLE,
    subphase: "stopped",
    stopReason: "NO_TOOL_CALL",
    contextTokens: 90_000,
    cacheTtlSec: 300,
    cacheOriginTs: t0,
    idleAnchorTs: t0,
    phaseChangedTs: t0,
    updatedTs: t0,
    lastHeartbeatTs: t0
  });
  const popups = [];
  let keepaliveOn = false;
  const monNotify = new WatchdogMonitor({
    getStore: () => store,
    getConfig: () => ({
      stallWatchdog: true,
      ttlKeepalive: keepaliveOn,
      ttlDesktopNotify: true,
      ttlNotifyLeadSec: 60,
      ttlNotifyMinTokens: 60_000
    }),
    nowFn: () => t0 + 255_000,
    monoNsFn: () => 70_000_000_000n,
    findTranscriptFn: () => null,
    lookupSummaryFn: () => null,
    notifyFn: (n) => {
      popups.push(n);
      return { dispatched: true };
    }
  });
  monNotify.tick();
  assert.equal(popups.length, 0, "b95395db: warming OFF must silence ttlDesktopNotify");
  keepaliveOn = true;
  monNotify.tick();
  assert.equal(popups.length, 1, "Enabling warming allows ttlDesktopNotify to fire once");
});

// ============================================================================
// 2. Claude 5m -> 1h empirical TTL promotion tightening (usage-normalizer.js)
// ============================================================================

test("v1.21.14-2: Claude 5m -> 1h promotion requires distinctWarmConvs >= 2 in borderline (330, 480] grace zone while snapping immediately when L > 480", () => {
  const claudeProfile = resolveModelProfile("claude-sonnet-4-6");
  const nowMs = Date.parse("2026-12-09T10:00:00Z");

  // 1. Single warm sample inside borderline grace zone (330 < L <= 480) MUST NOT promote to 3600s
  for (const gapSec of [335, 360, 420, 480]) {
    const single = estimateCalibratedTtl(claudeProfile, {
      sessionWarmSamples: [{ gapSec, atMs: nowMs - 10_000, conv: "conv-a" }],
      nowMs,
      convId: "conv-a"
    });
    assert.equal(single.ttlSec, 300, `Single sample at ${gapSec}s must stay on 300s 5m profile`);
    assert.equal(single.ttlSource, "profile");
  }

  // 2. Single warm sample in grace zone WITH a cold sample (U=600) also stays on 300s profile
  const singleWithCold = estimateCalibratedTtl(claudeProfile, {
    historyRecord: {
      v: 1,
      profileId: claudeProfile.id,
      warm: [{ gapSec: 380, atMs: nowMs - 120_000, conv: "conv-a" }],
      cold: [{ gapSec: 600, atMs: nowMs - 60_000, conv: "conv-b" }],
      updatedTs: nowMs
    },
    nowMs
  });
  assert.equal(singleWithCold.ttlSec, 300);
  assert.equal(singleWithCold.ttlSource, "profile");

  // 3. Multiple warm samples in the SAME conversation inside (330, 480] still have distinctWarmConvs = 1 -> stay 300s
  const sameConvTwo = estimateCalibratedTtl(claudeProfile, {
    historyRecord: {
      v: 1,
      profileId: claudeProfile.id,
      warm: [
        { gapSec: 360, atMs: nowMs - 600_000, conv: "conv-same" },
        { gapSec: 450, atMs: nowMs - 60_000, conv: "conv-same" }
      ],
      cold: [],
      updatedTs: nowMs
    },
    nowMs
  });
  assert.equal(sameConvTwo.ttlSec, 300);
  assert.equal(sameConvTwo.ttlSource, "profile");

  // 4. One borderline hit (>330s) + one sub-trigger hit (<=330s) in another conv still has distinctWarmConvs = 1 -> stay 300s
  const mixedSubTrigger = estimateCalibratedTtl(claudeProfile, {
    historyRecord: {
      v: 1,
      profileId: claudeProfile.id,
      warm: [
        { gapSec: 420, atMs: nowMs - 120_000, conv: "conv-1" },
        { gapSec: 260, atMs: nowMs - 60_000, conv: "conv-2" }
      ],
      cold: [],
      updatedTs: nowMs
    },
    nowMs
  });
  assert.equal(mixedSubTrigger.ttlSec, 300);
  assert.equal(mixedSubTrigger.ttlSource, "profile");

  // 5. Two distinct conversations both > 330s inside (330, 480] promote cleanly to 3600s
  const twoConvsBorderline = estimateCalibratedTtl(claudeProfile, {
    historyRecord: {
      v: 1,
      profileId: claudeProfile.id,
      warm: [
        { gapSec: 360, atMs: nowMs - 600_000, conv: "conv-1" },
        { gapSec: 420, atMs: nowMs - 60_000, conv: "conv-2" }
      ],
      cold: [],
      updatedTs: nowMs
    },
    nowMs
  });
  assert.equal(twoConvsBorderline.ttlSec, 3600);
  assert.equal(twoConvsBorderline.ttlSource, "empirical");

  // 6. Single sample strictly > 480s (e.g. 481s, 600s, 840s) snaps immediately to 3600s
  for (const gapSec of [481, 600, 840]) {
    const clear1h = estimateCalibratedTtl(claudeProfile, {
      sessionWarmSamples: [{ gapSec, atMs: nowMs - 10_000, conv: "conv-1h" }],
      nowMs,
      convId: "conv-1h"
    });
    assert.equal(clear1h.ttlSec, 3600, `Single sample at ${gapSec}s (>480s) must snap to 3600s`);
    assert.equal(clear1h.ttlSource, "empirical");
  }
});

// ============================================================================
// 3. cache-analyzer.js incremental reader prefix fingerprint guard
// ============================================================================

test("v1.21.14-3: readTranscriptStepsIncremental detects in-place truncate+regrow on same inode via 256-byte prefix fingerprint", (t) => {
  const tmpDir = makeTempDir("agy-v12114-inc-prefix-");
  resetIncrementalTranscriptCache();
  t.after(() => {
    resetIncrementalTranscriptCache();
    fs.rmSync(tmpDir, { recursive: true, force: true, maxRetries: 5, retryDelay: 50 });
  });

  // Case A: Initial file > 256 bytes, normal append stays incremental, then in-place truncate+regrow past old size falls back to full read
  const txPath = path.join(tmpDir, "transcript-large.jsonl");
  const initialLines = [
    JSON.stringify({ type: "USER_INPUT", step_index: 1, content: "original-prefix-" + "A".repeat(180) }),
    JSON.stringify({ type: "PLANNER_RESPONSE", step_index: 2, input_tokens: 1200, output_tokens: 80 })
  ].join("\n") + "\n";
  fs.writeFileSync(txPath, initialLines, "utf8");
  const inoBefore = Number(fs.statSync(txPath).ino);

  const r1 = readTranscriptStepsIncremental(txPath);
  assert.equal(r1.ok, true);
  assert.equal(r1.incremental, false);
  assert.equal(r1.steps.length, 2);

  const appendedLine = JSON.stringify({ type: "GENERIC", step_index: 3, content: "appended-line" }) + "\n";
  fs.appendFileSync(txPath, appendedLine, "utf8");
  const rAppend = readTranscriptStepsIncremental(txPath);
  assert.equal(rAppend.ok, true);
  assert.equal(rAppend.incremental, true, "Normal append must stay on delta fast path");
  assert.equal(rAppend.bytesRead, Buffer.byteLength(appendedLine, "utf8"));
  assert.equal(rAppend.steps.length, 3);

  const oldSize = fs.statSync(txPath).size;

  // Truncate & rewrite IN PLACE (O_TRUNC preserves inode) with DIFFERENT prefix and LARGER total size
  // misaligned with previous byteOffset so a naive delta seek would read mid-line and corrupt output.
  const rewrittenLines = [
    JSON.stringify({ type: "USER_INPUT", step_index: 100, content: "rewritten-session-start-" + "B".repeat(220) }),
    JSON.stringify({ type: "PLANNER_RESPONSE", step_index: 101, input_tokens: 9000, content: "C".repeat(220) }),
    JSON.stringify({ type: "GENERIC", step_index: 102, content: "rewritten-tail" })
  ].join("\n") + "\n";
  fs.writeFileSync(txPath, rewrittenLines, "utf8");
  const stAfter = fs.statSync(txPath);
  assert.ok(stAfter.size > oldSize, "Rewritten file must exceed previous cached size");
  assert.equal(Number(stAfter.ino), inoBefore, "In-place O_TRUNC rewrite preserves inode");

  const rRewritten = readTranscriptStepsIncremental(txPath);
  assert.equal(rRewritten.ok, true);
  assert.equal(rRewritten.incremental, false, "Changed prefix on truncate+regrow MUST fall back to full re-read");
  assert.equal(rRewritten.cacheHit, false);
  assert.deepEqual(
    rRewritten.steps.map((s) => s.step_index),
    [100, 101, 102],
    "Must contain exact rewritten steps without stale steps or mid-line corruption"
  );
  assert.deepEqual(rRewritten.steps, parseTranscriptLines(rewrittenLines));

  // Case B: Initial file < 256 bytes grows across 256-byte boundary via append (incremental), then in-place truncate+regrow (full read)
  const smallPath = path.join(tmpDir, "transcript-small.jsonl");
  const smallInit = JSON.stringify({ type: "USER_INPUT", step_index: 1, content: "tiny" }) + "\n";
  assert.ok(Buffer.byteLength(smallInit, "utf8") < 256);
  fs.writeFileSync(smallPath, smallInit, "utf8");
  assert.equal(readTranscriptStepsIncremental(smallPath).steps.length, 1);

  const growLine = JSON.stringify({ type: "GENERIC", step_index: 2, content: "X".repeat(300) }) + "\n";
  fs.appendFileSync(smallPath, growLine, "utf8");
  const rGrow = readTranscriptStepsIncremental(smallPath);
  assert.equal(rGrow.incremental, true, "Append crossing 256B boundary must still take delta fast path");
  assert.equal(rGrow.steps.length, 2);

  const smallRewritten = [
    JSON.stringify({ type: "USER_INPUT", step_index: 50, content: "replaced-tiny" }),
    JSON.stringify({ type: "GENERIC", step_index: 51, content: "Y".repeat(400) })
  ].join("\n") + "\n";
  fs.writeFileSync(smallPath, smallRewritten, "utf8");
  const rSmallRewrite = readTranscriptStepsIncremental(smallPath);
  assert.equal(rSmallRewrite.incremental, false);
  assert.deepEqual(rSmallRewrite.steps.map((s) => s.step_index), [50, 51]);
});

// ============================================================================
// 4. Self-updater hardening: CN mirrors staleProne & manual requireVerifiedAsset
// ============================================================================

test("v1.21.14-4a: CN mirror candidates are staleProne so manual check continues past stale CN mirrors to upstream", async () => {
  const cnCandidates = buildVersionCheckCandidates({ source: "cn", lang: "zh", useStaticManifest: true });
  assert.equal(cnCandidates[0].url, `${CN_MIRROR_PREFIXES[0]}${LATEST_MANIFEST_RAW_URL}`);
  assert.equal(cnCandidates[0].staleProne, true, "Primary CN mirror must be staleProne");
  assert.equal(cnCandidates[1].url, `${CN_MIRROR_PREFIXES[1]}${LATEST_MANIFEST_RAW_URL}`);
  assert.equal(cnCandidates[1].staleProne, true, "Secondary CN mirror must be staleProne");

  const kp = makeKeypair();
  const shaOld = sha256Hex(Buffer.from("old-1.21.13"));
  const shaNew = sha256Hex(Buffer.from("new-1.21.14"));
  const staleManifest = signManifest(
    {
      version: "1.21.13",
      tag: "v1.21.13",
      assetName: "agy-dart-1.21.13.tgz",
      assetUrl: `https://github.com/${REPO}/releases/download/v1.21.13/agy-dart-1.21.13.tgz`,
      assetSha256: shaOld,
      assetFormat: "tgz"
    },
    kp.privateKey
  );
  const freshManifest = signManifest(
    {
      version: "1.21.14",
      tag: "v1.21.14",
      assetName: "agy-dart-1.21.14.tgz",
      assetUrl: `https://github.com/${REPO}/releases/download/v1.21.14/agy-dart-1.21.14.tgz`,
      assetSha256: shaNew,
      assetFormat: "tgz"
    },
    kp.privateKey
  );

  // Manual mode: both CN mirrors + jsDelivr serve stale 1.21.13 -> continues to raw.githubusercontent.com and discovers 1.21.14
  const seenManual = [];
  const manualChecker = createVersionChecker({
    getCurrentVersion: () => "1.21.13",
    useStaticManifest: true,
    manifestPublicKeyPem: kp.publicKeyPem,
    fetchImpl: async (url) => {
      seenManual.push(url);
      if (url === LATEST_MANIFEST_RAW_URL) return makeJsonRes(200, freshManifest, url);
      return makeJsonRes(200, staleManifest, url);
    }
  });
  const manualRes = await manualChecker("manual", { fresh: true, source: "cn", lang: "zh" });
  assert.equal(manualRes.status, "update");
  assert.equal(manualRes.latestVersion, "1.21.14");
  assert.deepEqual(seenManual, [
    `${CN_MIRROR_PREFIXES[0]}${LATEST_MANIFEST_RAW_URL}`,
    `${CN_MIRROR_PREFIXES[1]}${LATEST_MANIFEST_RAW_URL}`,
    LATEST_MANIFEST_JSDELIVR_URL,
    LATEST_MANIFEST_RAW_URL
  ]);

  // Manual mode fallback: when CN mirror serves valid current and all downstream endpoints fail, return current fallback
  const seenFallback = [];
  const fallbackChecker = createVersionChecker({
    getCurrentVersion: () => "1.21.13",
    useStaticManifest: true,
    manifestPublicKeyPem: kp.publicKeyPem,
    fetchImpl: async (url) => {
      seenFallback.push(url);
      if (url === `${CN_MIRROR_PREFIXES[0]}${LATEST_MANIFEST_RAW_URL}`) {
        return makeJsonRes(200, staleManifest, url);
      }
      throw new Error("downstream unreachable");
    }
  });
  const fbRes = await fallbackChecker("manual", { fresh: true, source: "cn", lang: "zh" });
  assert.equal(fbRes.ok, true);
  assert.equal(fbRes.status, "current");
  assert.equal(fbRes.latestVersion, "1.21.13");
  assert.equal(seenFallback[seenFallback.length - 1], LATEST_RELEASE_API);

  // Auto mode: still short-circuits on primary CN mirror returning current (does not spam upstream)
  const seenAuto = [];
  const autoChecker = createVersionChecker({
    getCurrentVersion: () => "1.21.13",
    useStaticManifest: true,
    manifestPublicKeyPem: kp.publicKeyPem,
    fetchImpl: async (url) => {
      seenAuto.push(url);
      return makeJsonRes(200, staleManifest, url);
    }
  });
  const autoRes = await autoChecker("auto", { source: "cn", lang: "zh" });
  assert.equal(autoRes.status, "current");
  assert.deepEqual(seenAuto, [`${CN_MIRROR_PREFIXES[0]}${LATEST_MANIFEST_RAW_URL}`]);
});

test("v1.21.14-4b: default manual handlePluginUpdate enforces requireVerifiedAsset and rejects unverified release with zero downloads", async (t) => {
  const bridgeFeeds = [LATEST_MANIFEST_RAW_URL, LATEST_MANIFEST_JSDELIVR_URL].map(
    url => url.replace("/latest.json", "/go-v2/latest.json")
  );
  const tmpDir = makeTempDir("agy-v12114-coord-verify-");
  const installedRoot = path.join(tmpDir, "plugins", "agy-dart");
  const sidecarDir = path.join(installedRoot, "sidecars", "dashboard");
  fs.mkdirSync(sidecarDir, { recursive: true });
  fs.writeFileSync(path.join(installedRoot, "plugin.json"), JSON.stringify({ name: "agy-dart", version: "1.22.18" }));
  fs.writeFileSync(path.join(sidecarDir, "sidecar.json"), JSON.stringify({ name: "dashboard" }));

  const origFetch = globalThis.fetch;
  const origCfgEnv = process.env.AGY_DART_CONFIG_PATH;
  process.env.AGY_DART_CONFIG_PATH = path.join(tmpDir, "config.json");

  const fetchedUrls = [];
  globalThis.fetch = async (url) => {
    const s = String(url);
    fetchedUrls.push(s);
    if (bridgeFeeds.includes(s)) {
      return makeJsonRes(404, { message: "Not Found" }, s);
    }
    if (s === LATEST_RELEASE_API) {
      // GitHub release API WITHOUT verified digested .tgz asset (would previously fall back to unverified GitHub tarball!)
      return makeJsonRes(
        200,
        {
          tag_name: "v9.9.9",
          published_at: "2026-12-09T10:00:00Z",
          assets: []
        },
        s
      );
    }
    throw new Error(`Unexpected download/network URL: ${s}`);
  };

  t.after(() => {
    globalThis.fetch = origFetch;
    if (origCfgEnv === undefined) delete process.env.AGY_DART_CONFIG_PATH;
    else process.env.AGY_DART_CONFIG_PATH = origCfgEnv;
    fs.rmSync(tmpDir, { recursive: true, force: true, maxRetries: 5, retryDelay: 50 });
  });

  const coord = createUpdateCoordinator({
    sidecarDirectory: sidecarDir,
    getRuntimeStore: () => null,
    getExistingRuntimeStore: () => null,
    getPackageVersion: () => "1.22.18",
    invalidateVersionCache: () => {}
  });

  const res = await coord.handlePluginUpdate({ version: "9.9.9", source: "official", lang: "en" });
  assert.equal(res.ok, false);
  assert.equal(res.status, "error");
  assert.equal(res.reason, "noVerifiedAsset", "Manual /api/update must reject releases without verified SHA-256 asset");
  assert.deepEqual(
    fetchedUrls,
    [...bridgeFeeds, LATEST_RELEASE_API],
    "Zero archive/tarball download requests may occur when asset is unverified"
  );
});

// ============================================================================
// 5. island-binary.mjs hardening: dir-scoped flightKey serialization,
//    .meta.json rollback, and orphaned .exe.old.* cleanup
// ============================================================================

test("v1.21.14-5a: ensureNativeIslandBinary serializes concurrent installs of different versions in the same managedBinDir", async (t) => {
  resetNativeIslandCircuit();
  resetIslandBinaryEnsureState();
  const tmpDir = makeTempDir("agy-v12114-island-serial-");
  const binDir = path.join(tmpDir, "home", ".agy-dart", "bin");
  t.after(() => {
    resetIslandBinaryEnsureState();
    fs.rmSync(tmpDir, { recursive: true, force: true, maxRetries: 5, retryDelay: 50 });
  });

  const kp = makeKeypair();
  const exeV1 = makeFakePe("1.21.13");
  const exeV2 = makeFakePe("1.21.14");
  const manifestV1 = makeDualSignedManifest({
    version: "1.21.13",
    tgzSha: sha256Hex(Buffer.from("tgz-1")),
    exeSha: sha256Hex(exeV1),
    privateKey: kp.privateKey
  });
  const manifestV2 = makeDualSignedManifest({
    version: "1.21.14",
    tgzSha: sha256Hex(Buffer.from("tgz-2")),
    exeSha: sha256Hex(exeV2),
    privateKey: kp.privateKey
  });

  const events = [];
  let releaseV1Download;
  const v1DownloadGate = new Promise((resolve) => {
    releaseV1Download = resolve;
  });

  const fetchV1 = async (url) => {
    if (url.endsWith("/latest.json")) {
      events.push("v1:manifest");
      return makeJsonRes(200, manifestV1, url);
    }
    events.push("v1:download:start");
    await v1DownloadGate;
    events.push("v1:download:end");
    return makeBytesRes(200, exeV1, url);
  };
  const fetchV2 = async (url) => {
    if (url.endsWith("/latest.json")) {
      events.push("v2:manifest");
      return makeJsonRes(200, manifestV2, url);
    }
    events.push("v2:download");
    return makeBytesRes(200, exeV2, url);
  };

  const p1 = ensureNativeIslandBinary({
    currentVersion: "1.21.13",
    source: "official",
    lang: "en",
    platform: "win32",
    arch: "x64",
    binDir,
    pathMod: path,
    fetchImpl: fetchV1,
    publicKeyPem: kp.publicKeyPem
  });

  // Yield until v1 is mid-download, then fire v2 concurrently against the SAME binDir
  await new Promise((r) => setTimeout(r, 20));
  const p2 = ensureNativeIslandBinary({
    currentVersion: "1.21.14",
    source: "official",
    lang: "en",
    platform: "win32",
    arch: "x64",
    binDir,
    pathMod: path,
    fetchImpl: fetchV2,
    publicKeyPem: kp.publicKeyPem
  });

  await new Promise((r) => setTimeout(r, 20));
  assert.equal(
    events.includes("v2:manifest"),
    false,
    "Concurrent different-version install in same binDir must wait until active flight settles"
  );

  releaseV1Download();
  const [res1, res2] = await Promise.all([p1, p2]);
  assert.equal(res1.ok, true);
  assert.equal(res1.version, "1.21.13");
  assert.equal(res2.ok, true);
  assert.equal(res2.version, "1.21.14");
  assert.deepEqual(events, ["v1:manifest", "v1:download:start", "v1:download:end", "v2:manifest", "v2:download"]);

  const verified = resolveVerifiedNativeIslandBinary({
    expectedVersion: "1.21.14",
    platform: "win32",
    arch: "x64",
    binDir,
    pathMod: path,
    publicKeyPem: kp.publicKeyPem
  });
  assert.ok(verified);
  assert.equal(verified.version, "1.21.14");
  assert.deepEqual(fs.readFileSync(path.join(binDir, ISLAND_BINARY_ASSET_NAME)), exeV2);
});

test("v1.21.14-5b: .meta.json failure after replacing exePath rolls back exePath (EBUSY & direct paths) and cleans up orphaned .exe.old.* files", async (t) => {
  resetNativeIslandCircuit();
  resetIslandBinaryEnsureState();
  const tmpDir = makeTempDir("agy-v12114-island-rb-");
  const binDir = path.join(tmpDir, "home", ".agy-dart", "bin");
  t.after(() => {
    resetIslandBinaryEnsureState();
    fs.rmSync(tmpDir, { recursive: true, force: true, maxRetries: 5, retryDelay: 50 });
  });

  const kp = makeKeypair();
  const exeV1 = makeFakePe("1.21.10");
  const exeV2 = makeFakePe("1.21.11");
  const exeV3 = makeFakePe("1.21.12");
  const m1 = makeDualSignedManifest({
    version: "1.21.10",
    tgzSha: sha256Hex(Buffer.from("t1")),
    exeSha: sha256Hex(exeV1),
    privateKey: kp.privateKey
  });
  const m2 = makeDualSignedManifest({
    version: "1.21.11",
    tgzSha: sha256Hex(Buffer.from("t2")),
    exeSha: sha256Hex(exeV2),
    privateKey: kp.privateKey
  });
  const m3 = makeDualSignedManifest({
    version: "1.21.12",
    tgzSha: sha256Hex(Buffer.from("t3")),
    exeSha: sha256Hex(exeV3),
    privateKey: kp.privateKey
  });

  // Seed verified 1.21.10 on disk
  const initRes = await ensureNativeIslandBinary({
    currentVersion: "1.21.10",
    source: "official",
    lang: "en",
    platform: "win32",
    arch: "x64",
    binDir,
    pathMod: path,
    fetchImpl: async (url) => (url.endsWith("/latest.json") ? makeJsonRes(200, m1, url) : makeBytesRes(200, exeV1, url)),
    publicKeyPem: kp.publicKeyPem
  });
  assert.equal(initRes.ok, true);

  const exePath = path.join(binDir, ISLAND_BINARY_ASSET_NAME);
  const metaPath = path.join(binDir, ISLAND_BINARY_META_NAME);

  // 1. EBUSY swap succeeds replacing exePath, then .meta.json rename fails -> activeOldPath MUST restore -> exePath
  let injectedExeEbusy = false;
  let metaFailed = false;
  const ebusyMetaFailFs = {
    ...fs,
    renameSync(src, dst) {
      if (!injectedExeEbusy && path.basename(dst) === ISLAND_BINARY_ASSET_NAME && path.basename(src).endsWith(".tmp")) {
        injectedExeEbusy = true;
        const err = new Error("EBUSY on running exe");
        err.code = "EBUSY";
        throw err;
      }
      if (path.basename(dst) === ISLAND_BINARY_META_NAME) {
        metaFailed = true;
        const err = new Error("ENOSPC writing meta");
        err.code = "ENOSPC";
        throw err;
      }
      return fs.renameSync(src, dst);
    }
  };
  const rbEbusy = await ensureNativeIslandBinary({
    currentVersion: "1.21.11",
    source: "official",
    lang: "en",
    platform: "win32",
    arch: "x64",
    binDir,
    fsMod: ebusyMetaFailFs,
    pathMod: path,
    fetchImpl: async (url) => (url.endsWith("/latest.json") ? makeJsonRes(200, m2, url) : makeBytesRes(200, exeV2, url)),
    publicKeyPem: kp.publicKeyPem
  });
  assert.equal(rbEbusy.ok, false);
  assert.equal(injectedExeEbusy, true);
  assert.equal(metaFailed, true);
  assert.deepEqual(fs.readFileSync(exePath), exeV1, "EBUSY swap + meta failure must restore activeOldPath -> exePath");
  assert.equal(JSON.parse(fs.readFileSync(metaPath, "utf8")).version, "1.21.10");
  assert.ok(
    resolveVerifiedNativeIslandBinary({
      expectedVersion: "1.21.10",
      platform: "win32",
      arch: "x64",
      binDir,
      pathMod: path,
      publicKeyPem: kp.publicKeyPem
    }),
    "Restored 1.21.10 binary + meta must still verify cleanly"
  );

  // 2. Non-EBUSY direct overwrite replaces exePath, then .meta.json rename fails -> previous exe MUST still be restored
  const directMetaFailFs = {
    ...fs,
    renameSync(src, dst) {
      if (path.basename(dst) === ISLAND_BINARY_META_NAME) {
        const err = new Error("EACCES meta");
        err.code = "EACCES";
        throw err;
      }
      return fs.renameSync(src, dst);
    }
  };
  const rbDirect = await ensureNativeIslandBinary({
    currentVersion: "1.21.11",
    source: "official",
    lang: "en",
    platform: "win32",
    arch: "x64",
    binDir,
    fsMod: directMetaFailFs,
    pathMod: path,
    bypassCooldown: true,
    fetchImpl: async (url) => (url.endsWith("/latest.json") ? makeJsonRes(200, m2, url) : makeBytesRes(200, exeV2, url)),
    publicKeyPem: kp.publicKeyPem
  });
  assert.equal(rbDirect.ok, false);
  assert.deepEqual(fs.readFileSync(exePath), exeV1, "Direct overwrite + meta failure must restore previous exe");
  assert.equal(JSON.parse(fs.readFileSync(metaPath, "utf8")).version, "1.21.10");

  // 3. Orphaned .exe.old.* cleanup: unlocked orphans removed, locked orphan skipped best-effort, unrelated files preserved
  const orphan1 = path.join(binDir, `${ISLAND_BINARY_OLD_NAME}.1111.aaaa`);
  const orphan2 = path.join(binDir, `${ISLAND_BINARY_OLD_NAME}.2222.bbbb`);
  const lockedOrphan = path.join(binDir, `${ISLAND_BINARY_OLD_NAME}.locked`);
  const unrelated = path.join(binDir, "keep-me.txt");
  fs.writeFileSync(orphan1, makeFakePe("old1"));
  fs.writeFileSync(orphan2, makeFakePe("old2"));
  fs.writeFileSync(lockedOrphan, makeFakePe("locked"));
  fs.writeFileSync(unrelated, "preserve", "utf8");

  const cleanupFs = {
    ...fs,
    unlinkSync(p) {
      if (path.resolve(p) === path.resolve(lockedOrphan)) {
        const err = new Error("EBUSY locked old binary");
        err.code = "EBUSY";
        throw err;
      }
      return fs.unlinkSync(p);
    }
  };

  const upgradeRes = await ensureNativeIslandBinary({
    currentVersion: "1.21.12",
    source: "official",
    lang: "en",
    platform: "win32",
    arch: "x64",
    binDir,
    fsMod: cleanupFs,
    pathMod: path,
    fetchImpl: async (url) => (url.endsWith("/latest.json") ? makeJsonRes(200, m3, url) : makeBytesRes(200, exeV3, url)),
    publicKeyPem: kp.publicKeyPem
  });
  assert.equal(upgradeRes.ok, true);
  assert.equal(upgradeRes.version, "1.21.12");
  assert.equal(fs.existsSync(orphan1), false, "Unlocked orphan .exe.old.<nonce> must be cleaned up");
  assert.equal(fs.existsSync(orphan2), false, "All unlocked orphan .exe.old.<nonce> files must be cleaned up");
  assert.equal(fs.existsSync(lockedOrphan), true, "Locked orphan must be skipped best-effort without failing upgrade");
  assert.equal(fs.existsSync(unrelated), true, "Unrelated files in binDir must never be touched");

  // Once unlocked, even a cached ensureNativeIslandBinary cleans up remaining orphan .exe.old.* best-effort
  const cachedCleanupRes = await ensureNativeIslandBinary({
    currentVersion: "1.21.12",
    source: "official",
    lang: "en",
    platform: "win32",
    arch: "x64",
    binDir,
    pathMod: path,
    fetchImpl: async () => {
      throw new Error("cached must not fetch");
    },
    publicKeyPem: kp.publicKeyPem
  });
  assert.equal(cachedCleanupRes.ok, true);
  assert.equal(cachedCleanupRes.status, "cached");
  assert.equal(fs.existsSync(lockedOrphan), false, "Previously locked orphan should be cleaned once unlocked");
});
