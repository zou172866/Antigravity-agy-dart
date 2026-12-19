import assert from "node:assert/strict";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import test from "node:test";

import { buildSanitizedRemoteAlertPayload } from "../context/lib/remote-notify.js";
import { ContextModeStore } from "../context/lib/store.js";
import { WATCHDOG_PHASES, WatchdogMonitor, writeWatchdogLease } from "../context/lib/watchdog.js";

function makeTempStore(prefix = "agy-compact-before-expiry-") {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), prefix));
  const dbPath = path.join(dir, "context.db");
  const store = new ContextModeStore({ dbPath });
  store.open();
  return {
    dir,
    store,
    cleanup() {
      try {
        store.close();
      } catch {}
      fs.rmSync(dir, { recursive: true, force: true });
    }
  };
}

test("TTL expiring & keepalive-exhausted desktop popups advise /compact before expiry (EN & ZH)", () => {
  const { store, cleanup } = makeTempStore();
  try {
    const baseNow = 1_760_000_000_000;
    const idleAnchorTs = baseNow - 260_000; // 260s idle on 300s TTL -> ~40s remaining
    const baseCfg = {
      ttlDesktopNotify: true,
      ttlNotifyLeadSec: 60,
      ttlNotifyMinTokens: 60_000,
      ttlKeepalive: true,
      ttlKeepaliveMaxCount: 4
    };

    if (typeof store.setGlobalTtlKeepaliveEnabled === "function") {
      store.setGlobalTtlKeepaliveEnabled(true);
    }

    const runScenario = ({ conversationId, contextTokens, exhaustedInfo, uiLang }) => {
      const popups = [];
      const mon = new WatchdogMonitor({
        store,
        nowFn: () => baseNow,
        notifyFn: (payload) => {
          popups.push(payload);
          return { dispatched: true };
        }
      });
      if (typeof store.setTtlKeepaliveEnabled === "function") {
        store.setTtlKeepaliveEnabled(true, conversationId);
      }
      const lease = {
        conversationId,
        phase: WATCHDOG_PHASES.IDLE,
        subphase: "stopped",
        updatedTs: idleAnchorTs,
        phaseChangedTs: idleAnchorTs,
        idleAnchorTs,
        cacheOriginTs: idleAnchorTs,
        cacheTtlSec: 300,
        contextTokens,
        windowTokens: 512_000,
        model: "gemini-4-512k",
        cwd: "/tmp/demo"
      };
      writeWatchdogLease(store, lease);
      const exhaustedConvMap = new Map();
      if (exhaustedInfo) {
        exhaustedConvMap.set(conversationId, exhaustedInfo);
      }
      mon._evaluateIdleTtlNotifications(store, [lease], {
        nowWallMs: baseNow,
        cfg: baseCfg,
        ttlDesktopNotifyEnabled: true,
        uiLang,
        sleepJumpMs: 0,
        coveredConvIds: new Set(),
        exhaustedConvMap
      });
      return popups;
    };

    // 1. Keepalive exhausted with >=100k context (EN)
    const highExEn = runScenario({
      conversationId: "conv-high-ex-en",
      contextTokens: 140_000,
      exhaustedInfo: { usedCount: 4, maxCount: 4 },
      uiLang: "en"
    });
    assert.equal(highExEn.length, 1);
    assert.match(highExEn[0].title, /Auto-Keepalive Limit \(4\/4\)/);
    assert.match(highExEn[0].body, /Run \/compact before expiry to avoid a cold re-prefill/);
    assert.doesNotMatch(highExEn[0].body, /after expiry/i);

    // 2. Keepalive exhausted with >=100k context (ZH)
    const highExZh = runScenario({
      conversationId: "conv-high-ex-zh",
      contextTokens: 140_000,
      exhaustedInfo: { usedCount: 4, maxCount: 4 },
      uiLang: "zh"
    });
    assert.equal(highExZh.length, 1);
    assert.match(highExZh[0].title, /自动续温已满 \(4\/4\)/);
    assert.match(highExZh[0].body, /建议过期前执行 \/compact 避免冷重算/);
    assert.doesNotMatch(highExZh[0].body, /过期后/);

    // 3. Keepalive exhausted with <100k context (EN & ZH)
    const midExEn = runScenario({
      conversationId: "conv-mid-ex-en",
      contextTokens: 80_000,
      exhaustedInfo: { usedCount: 4, maxCount: 4 },
      uiLang: "en"
    });
    assert.equal(midExEn.length, 1);
    assert.match(midExEn[0].body, /\/compact before expiry/);
    assert.doesNotMatch(midExEn[0].body, /after expiry/i);

    const midExZh = runScenario({
      conversationId: "conv-mid-ex-zh",
      contextTokens: 80_000,
      exhaustedInfo: { usedCount: 4, maxCount: 4 },
      uiLang: "zh"
    });
    assert.equal(midExZh.length, 1);
    assert.match(midExZh[0].body, /过期前执行 \/compact/);
    assert.doesNotMatch(midExZh[0].body, /过期后/);

    // 4. Regular KV-Cache Expiring (non-exhausted, EN & ZH)
    const expEn = runScenario({
      conversationId: "conv-exp-en",
      contextTokens: 90_000,
      exhaustedInfo: null,
      uiLang: "en"
    });
    assert.equal(expEn.length, 1);
    assert.match(expEn[0].title, /KV-Cache Expiring/);
    assert.match(expEn[0].body, /\/compact before expiry/);
    assert.doesNotMatch(expEn[0].body, /after expiry/i);

    const expZh = runScenario({
      conversationId: "conv-exp-zh",
      contextTokens: 90_000,
      exhaustedInfo: null,
      uiLang: "zh"
    });
    assert.equal(expZh.length, 1);
    assert.match(expZh[0].title, /缓存即将过期/);
    assert.match(expZh[0].body, /过期前执行 \/compact/);
    assert.doesNotMatch(expZh[0].body, /过期后/);
  } finally {
    cleanup();
  }
});

test("remote keepalive_exhausted alert includes pre-expiry /compact guidance when contextTokens >= 100k", () => {
  const highEn = buildSanitizedRemoteAlertPayload({
    eventType: "keepalive_exhausted",
    workspaceLabel: "demo",
    convTitle: "Long session",
    metrics: { usedCount: 4, maxCount: 4, remSec: 45, contextTokens: 150_000 },
    uiLang: "en"
  });
  assert.match(highEn.summary, /Auto-keepalive exhausted \(4\/4\), warm cache expires in ~45s \(150k\); \/compact before expiry/);

  const highZh = buildSanitizedRemoteAlertPayload({
    eventType: "keepalive_exhausted",
    workspaceLabel: "demo",
    convTitle: "Long session",
    metrics: { usedCount: 4, maxCount: 4, remSec: 45, contextTokens: 150_000 },
    uiLang: "zh"
  });
  assert.match(highZh.summary, /自动续温已达上限（4\/4），热缓存约 45s 后过期（150k），建议过期前 \/compact/);

  const lowEn = buildSanitizedRemoteAlertPayload({
    eventType: "keepalive_exhausted",
    workspaceLabel: "demo",
    convTitle: "Short session",
    metrics: { usedCount: 4, maxCount: 4, remSec: 45, contextTokens: 70_000 },
    uiLang: "en"
  });
  assert.doesNotMatch(lowEn.summary, /\/compact/);

  const omittedEn = buildSanitizedRemoteAlertPayload({
    eventType: "keepalive_exhausted",
    workspaceLabel: "demo",
    convTitle: "Legacy metrics",
    metrics: { usedCount: 1, maxCount: 1, remSec: 30 },
    uiLang: "en"
  });
  assert.doesNotMatch(omittedEn.summary, /\/compact/);
});
