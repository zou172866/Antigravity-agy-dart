#!/usr/bin/env node
/**
 * agy-dart PreInvocation hook:
 * Fast (<5ms) tail scan of transcript.jsonl for server-side KV-cache protection.
 * Mid-session alerts strictly use Antigravity's zero-prefix-pollution UI-only
 * `metadata.user_markdown` (with empty `systemMessage: ""`) so alerts never mutate
 * the active prompt prefix. Inline `metadata.user_markdown` step emission is opt-in
 * (`cacheWatchInlineAlerts`, default `false`) to avoid Antigravity host
 * `utils.ScrubInternalFields` panics on `map<string, string>` metadata (upstream
 * google-antigravity/antigravity-cli#1394 & #1845), while keeping all non-banner
 * bookkeeping (compaction invalidation, TTL calibration, receipt claims, turn
 * sequence, and Sidecar/desktop watchdog leases) active.
 *
 * v1.20 cold-boundary post-compact exception (D5 `postCompactAutoInject`, aligned
 * with F-16): on the first post-compact invocation (`invocationNum === 0` or a
 * fresh mid-turn continuation `invocationNum >= 1`) immediately following a
 * compaction episode (where the KV-cache prefix is already cold/rebuilt) and before
 * `ctx_resume` runs or the compacted turn finishes, may emit a one-shot,
 * episode-deduplicated (`compact_anchor_injected:<convId>`), bounded model-facing
 * `systemMessage` (strictly omitting `metadata`) re-anchoring user redlines,
 * modified files, failing checks, and open tasks.
 */
import { hasLegacyBattleRoot } from "../context/lib/conversation-identity.js";
import { checkCommandPreview } from "../context/lib/failure-anchors.js";
import { executionReceiptsFromSteps, fastToolClaimsFromSteps } from "../context/lib/execution-receipts.js";
import { matchesIdleWakeupAtEntry, recheckTranscriptAfterFlushGap } from "../context/lib/idle-wakeup-guard.js";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";
import {
  enableVersionedCompileCache,
  isSameFilePath,
  readStdin,
  resolveDirectConversationId,
  resolveSessionId
} from "./compile-cache.mjs";
import { getConfigSnapshot } from "../context/lib/config.js";
import { computeStepCostUsd, isHighReasoningModel } from "../context/lib/cache/profiles.js";

const CONTEXT_WARN_TOKENS = 130000;
const CONTEXT_CRITICAL_TOKENS = 160000;
const DEFAULT_THINKING_BURN_MIN_TOKENS = 30000;
const DEFAULT_THINKING_BURN_MIN_COST_SHARE_PCT = 60;

function extractPreInvocationPayloadCwd(payload = {}) {
  if (!payload || typeof payload !== "object") return "";
  if (typeof payload.cwd === "string" && payload.cwd.trim()) return payload.cwd.trim();
  const lists = [payload.workspacePaths, payload.workspace_paths, payload.workspaceRoots, payload.workspace_roots];
  for (const list of lists) {
    if (Array.isArray(list)) {
      for (const item of list) {
        const raw = typeof item === "string" ? item : item?.uri || item?.path || "";
        if (typeof raw === "string" && raw.trim()) return raw.trim();
      }
    }
  }
  return "";
}

function inferBrainRootsFromTranscriptPath(transcriptPath, convId) {
  const roots = [];
  const envRaw =
    typeof process.env.AGY_DART_TEST_BRAIN_ROOTS === "string"
      ? process.env.AGY_DART_TEST_BRAIN_ROOTS.trim()
      : "";
  if (envRaw) {
    for (const part of envRaw.split(path.delimiter)) {
      const t = part.trim();
      if (t) roots.push(t);
    }
  }
  if (typeof transcriptPath === "string" && transcriptPath.trim() && typeof convId === "string" && convId.trim()) {
    try {
      const targetName = convId.trim().toLowerCase();
      let cur = path.dirname(path.resolve(transcriptPath.trim()));
      for (let depth = 0; depth < 5 && cur; depth++) {
        if (path.basename(cur).toLowerCase() === targetName) {
          const parentRoot = path.dirname(cur);
          if (parentRoot && parentRoot !== cur) {
            roots.push(parentRoot);
          }
          break;
        }
        const up = path.dirname(cur);
        if (up === cur) break;
        cur = up;
      }
    } catch {}
  }
  return roots;
}

function sliceUtf16Safe(str, maxLen) {
  const limit = Math.max(0, Math.floor(Number(maxLen) || 0));
  if (!str || limit === 0) return "";
  if (str.length <= limit) return str;
  let end = limit;
  const code = str.charCodeAt(end - 1);
  if (code >= 0xd800 && code <= 0xdbff) {
    end -= 1;
  }
  return str.slice(0, end);
}

function sliceUtf8BytesSafe(str, maxBytes) {
  const limit = Math.max(0, Math.floor(Number(maxBytes) || 0));
  if (!str || limit === 0) return "";
  if (Buffer.byteLength(str, "utf8") <= limit) return str;
  let lo = 0;
  let hi = Math.min(str.length, limit);
  while (lo < hi) {
    const mid = (lo + hi + 1) >> 1;
    const cand = sliceUtf16Safe(str, mid);
    if (Buffer.byteLength(cand, "utf8") <= limit) {
      lo = mid;
    } else {
      hi = mid - 1;
    }
  }
  return sliceUtf16Safe(str, lo);
}

const RESERVED_ANCHOR_SESSION_SENTINELS = new Set(["default", "all", "app", "lifetime", "__unbound__"]);

function resolveSafeAnchorResumeSessionId(rawSessionId, redactFn = (s) => s) {
  if (typeof rawSessionId !== "string") return "";
  const trimmed = rawSessionId.trim();
  if (!trimmed || trimmed.length > 128) return "";
  if (RESERVED_ANCHOR_SESSION_SENTINELS.has(trimmed.toLowerCase())) return "";
  if (/^workspace:/i.test(trimmed)) return "";
  if (trimmed === "." || trimmed === ".." || trimmed.includes("..")) return "";
  if (!/^[A-Za-z0-9._-]+$/.test(trimmed)) return "";
  if (typeof redactFn === "function") {
    try {
      if (String(redactFn(trimmed) || "") !== trimmed) return "";
    } catch {
      return "";
    }
  }
  return trimmed;
}

export function buildPostCompactAnchorText({
  sessionId = "",
  userConstraints = [],
  userConstraintsOmitted = false,
  hasUserDecision = false,
  openTasks = [],
  openTasksOmitted = false,
  checkpoint = null,
  maxBytes = 1500,
  redactFn = (s) => s,
  truncateUtf8Fn = (s, cap) => sliceUtf8BytesSafe(s, cap)
} = {}) {
  const safeMax = Number.isFinite(Number(maxBytes)) ? Math.min(3000, Math.max(400, Math.floor(Number(maxBytes)))) : 1500;
  const flatten = (raw, capChars = 180, literal = false) => {
    if (typeof raw !== "string" || !raw) return "";
    const line = raw.replace(/[\x00-\x08\x0a-\x1f\x7f-\x9f]+/g, " ").trim();
    const flat = literal ? line : line.replace(/\s+/g, " ");
    if (!flat) return "";
    if (flat.length <= capChars) return flat;
    if (capChars <= 1) return "…";
    return `${sliceUtf16Safe(flat, capChars - 1).trimEnd()}…`;
  };

  const bodyLines = [];
  const rules = Array.isArray(userConstraints) ? userConstraints : [];
  const constraints = rules.slice(0, 3)
    .map(c => flatten(typeof c === "string" ? c : String(c?.text || ""), Infinity, true))
    .filter(line => line && line.length <= 160);
  const label = hasUserDecision || constraints.some(line => /^(?:(?:[-*+•]|\d+[.)])\s+)?(?:(?:现在|现已)?(?:允许|可以)|you (?:may|can|are (?:now )?(?:allowed|authorized) to)\b)/i.test(line))
    ? "User instructions" : "Redlines";

  const modFiles = Array.isArray(checkpoint?.modifiedFiles)
    ? checkpoint.modifiedFiles.map((f) => flatten(String(f || ""), 96)).filter(Boolean)
    : [];
  if (modFiles.length > 0) {
    const shown = modFiles.slice(0, 8);
    const totalMod = Math.max(
      modFiles.length,
      Number.isFinite(Number(checkpoint?.modifiedFileCount)) ? Number(checkpoint.modifiedFileCount) : 0
    );
    const extra = totalMod > shown.length ? ` (+${totalMod - shown.length} more)` : "";
    bodyLines.push(`- Modified files: ${shown.join(", ")}${extra}`);
  }

  const failingLines = [];
  let unresolved = 0;
  const seenFailLineKeys = new Set();
  const pushFailingRec = (label, item) => {
    if (!item || typeof item !== "object") return;
    const detail = Array.isArray(item.unresolvedFailures) &&
      item.unresolvedFailures.find(f => f?.checkKey && f.checkKey === item.checkKey);
    if (detail?.failureExcerpt && !detail.summary) item = detail;
    const name = item.name || detail?.name;
    const command = detail?.command || item.command;
    const text = flatten(name && command && name !== command
      ? `${name}: ${command}` : String(command || name || label), Infinity);
    // Preserve the original character allowance. The final anchor has its own byte budget.
    const cmd = text.length <= 80 ? text : checkCommandPreview(text, 80, item.checkKey);
    const dedupeKey = `${label}:${item.checkKey || cmd}`;
    if (seenFailLineKeys.has(dedupeKey)) return;
    seenFailLineKeys.add(dedupeKey);
    const rawErr =
      typeof item.summary === "string" && item.summary.trim()
        ? item.summary
        : typeof item.failureExcerpt === "string" && item.failureExcerpt.trim()
          ? item.failureExcerpt
          : typeof item.errorExcerpt === "string"
            ? item.errorExcerpt
            : "";
    const firstLine = flatten(rawErr.split(/\r?\n/).find((l) => l.trim()) || "", 140);
    failingLines.push(firstLine ? `${label} (${cmd}): ${firstLine}` : `${label} (${cmd})`);
  };
  for (const [label, rec] of [
    ["test", checkpoint?.lastTest],
    ["build", checkpoint?.lastBuild]
  ]) {
    if (!rec || typeof rec !== "object") continue;
    unresolved += Math.max(rec.ok === false ? 1 : 0, Number(rec.unresolvedCount) || 0,
      Array.isArray(rec.unresolvedFailures) ? rec.unresolvedFailures.length : 0);
    if (rec.ok === false) {
      pushFailingRec(label, rec);
    }
    if (Array.isArray(rec.unresolvedFailures) && rec.unresolvedFailures.length > 0) {
      for (const uf of rec.unresolvedFailures.slice(0, 2)) {
        pushFailingRec(uf?.kind === "build" ? "build" : label, uf);
      }
    }
  }
  const tasks = Array.isArray(openTasks)
    ? openTasks.map((t) => flatten(typeof t === "string" ? t : String(t?.text || ""), 120)).filter(Boolean).slice(0, 3)
    : [];
  if (tasks.length > 0) {
    bodyLines.push(`- Open tasks: ${tasks.join(" | ")}`);
  }
  const partialTasks = openTasksOmitted || (Array.isArray(openTasks) && openTasks.length > tasks.length)
    || tasks.some(t => t.endsWith("…"));
  if (partialTasks) bodyLines.unshift("- Partial task list. Check task.md or the current conversation plan for remaining items.");

  const safeResumeSessionId = resolveSafeAnchorResumeSessionId(sessionId, redactFn);
  const resumeCall = safeResumeSessionId
    ? `ctx_resume({ sessionId: ${JSON.stringify(safeResumeSessionId)} })`
    : "ctx_resume({})";

  const header = "[agy-dart post-compact anchor]";
  const footer = `Call ${resumeCall} if full checkpoint/FTS5 handles are needed.`;
  // Reserve the unresolved total ahead of optional excerpts. Neither a long
  // filename nor a passing partial retry should hide a pending failure.
  const failureNotice = unresolved ? `- Failing checks: ${unresolved} unresolved.` : "";
  if (failureNotice) bodyLines.unshift([failureNotice, failingLines.join(" | ")].join(" ").trimEnd());
  const bodyBudget = safeMax - Buffer.byteLength(`${header}\n\n${footer}`);
  const budget = bodyBudget - (failureNotice ? Buffer.byteLength(failureNotice) + 5 : 0);
  const redact = text => String(redactFn(text) || "").trim();
  // A filename, condition or revocation is indivisible. Reserve space for
  // the actual resume handle before selecting any instructions.
  const warning = `- Some user constraints were omitted from this preview. Call ${resumeCall} for the remaining instructions. Verify permissions before acting. If unclear, ask the user.`;
  const shortWarning = "- Some user constraints were omitted. Call ctx_resume before acting.";
  let instructions = "";
  for (let count = constraints.length; count >= 0; count--) {
    const omitted = userConstraintsOmitted || count < rules.length;
    const line = count ? `- ${label}: ${constraints.slice(0, count).join(" | ")}` : "";
    instructions = redact([omitted && warning, line].filter(Boolean).join("\n"));
    if (omitted && Buffer.byteLength(instructions) > budget) {
      instructions = redact([shortWarning, line].filter(Boolean).join("\n"));
    }
    if (Buffer.byteLength(instructions) <= budget) break;
  }
  const remaining = bodyBudget - Buffer.byteLength(instructions) - (instructions ? 1 : 0);
  let details = redact(bodyLines.join("\n"));
  if (Buffer.byteLength(details) > remaining) {
    details = remaining > 3 ? String(truncateUtf8Fn(details, remaining - 3) || "").trimEnd() + "…" : "";
  }
  const body = [instructions, details].filter(Boolean).join("\n");
  return body ? `${header}\n${body}\n${footer}` : "";
}

function formatDuration(sec) {
  const sAll = Math.max(0, Math.round(Number(sec || 0)));
  if (sAll < 60) return `${sAll}s`;
  if (sAll >= 3600) {
    const h = Math.floor(sAll / 3600);
    const m = Math.floor((sAll % 3600) / 60);
    return m > 0 ? `${h}h ${m}m` : `${h}h`;
  }
  const m = Math.floor(sAll / 60);
  const s = sAll % 60;
  return s > 0 ? `${m}m ${s}s` : `${m}m`;
}

function formatK(tokens) {
  return `${Math.round(tokens / 1000)}k`;
}

function formatUsdShort(usd) {
  const n = Number(usd);
  if (!Number.isFinite(n) || Math.abs(n) < 0.005) return "";
  return n < 0 ? `-$${Math.abs(n).toFixed(2)}` : `$${n.toFixed(2)}`;
}

function estimateColdReprefillHint(diag, isZh = false) {
  const pricePer1M = diag.inputPricePer1M ?? diag.modelProfile?.inputPer1M;
  const writeMult =
    Number.isFinite(diag.cacheWriteMultiplier) && diag.cacheWriteMultiplier >= 1
      ? diag.cacheWriteMultiplier
      : 1;
  const estColdUsd =
    Number.isFinite(pricePer1M) && pricePer1M > 0 && diag.currentContextTokens > 0
      ? (diag.currentContextTokens / 1e6) * pricePer1M * writeMult
      : 0;
  const coldUsdStr = formatUsdShort(estColdUsd);
  if (!coldUsdStr) return "";
  return isZh ? `（冷重算预计约 ${coldUsdStr}）` : ` (~${coldUsdStr} cold re-prefill)`;
}

function collectSessionSubprojectPaths(store, targetConvId, rootSessionId) {
  if (!store) return { worktree: "", paths: [] };
  let worktree = "";
  const modifiedPaths = [];
  const candidateSids = [targetConvId];
  if (rootSessionId && rootSessionId !== "default" && rootSessionId !== targetConvId) {
    candidateSids.push(rootSessionId);
  }
  try {
    if (typeof store.getSessionCheckpoint === "function") {
      for (const sid of candidateSids) {
        if (!sid || sid === "default") continue;
        const cp = store.getSessionCheckpoint(sid);
        if (cp) {
          if (!worktree && typeof cp.worktree === "string" && cp.worktree.trim()) {
            worktree = cp.worktree.trim();
          }
          if (Array.isArray(cp.modifiedFiles) && cp.modifiedFiles.length > 0) {
            for (const f of cp.modifiedFiles) {
              const p = typeof f === "string" ? f : f?.path;
              if (typeof p === "string" && p.trim()) modifiedPaths.push(p.trim());
            }
            if (modifiedPaths.length > 0) break;
          }
        }
      }
    }
  } catch {}
  if (modifiedPaths.length > 0) {
    return { worktree, paths: modifiedPaths };
  }

  const readPaths = [];
  try {
    if (store.db && targetConvId && targetConvId !== "default") {
      const rows = store.db
        .prepare("SELECT DISTINCT file_path FROM file_reads WHERE session_id = ? ORDER BY read_ts DESC LIMIT 12")
        .all(targetConvId);
      for (const r of rows || []) {
        if (r && typeof r.file_path === "string" && r.file_path.trim()) {
          readPaths.push(r.file_path.trim());
        }
      }
    }
  } catch {}
  return { worktree, paths: readPaths };
}

function formatChatWindowBadge(workspaceLabel = "", convTitle = "", isZh = false) {
  const safeWs = typeof workspaceLabel === "string" ? workspaceLabel.replace(/[`\r\n]/g, "").trim() : "";
  const safeTitle = typeof convTitle === "string" ? convTitle.replace(/[\r\n]/g, "").trim() : "";
  if (safeWs && safeTitle) {
    return isZh ? ` · **窗口 \`${safeWs}\`（${safeTitle}）**` : ` · **Window \`${safeWs}\` (${safeTitle})**`;
  }
  if (safeWs) {
    return isZh ? ` · **窗口 \`${safeWs}\`**` : ` · **Window \`${safeWs}\`**`;
  }
  if (safeTitle) {
    return isZh ? ` · **（${safeTitle}）**` : ` · **(${safeTitle})**`;
  }
  return "";
}

export function evaluateCacheAlerts(
  diag,
  {
    sessionId,
    store,
    invocationNum = null,
    lang = null,
    isBackgroundWakeup = false,
    thinkingBurnAlert = true,
    thinkingBurnMinTokens = DEFAULT_THINKING_BURN_MIN_TOKENS,
    thinkingBurnMinCostSharePct = DEFAULT_THINKING_BURN_MIN_COST_SHARE_PCT,
    nowMs = Date.now()
  }
) {
  const alerts = [];
  if (!diag || diag.turnsWithUsage === 0) return alerts;
  const resolvedLang =
    lang === "zh" || lang === "en"
      ? lang
      : typeof store?.getUiLang === "function"
        ? store.getUiLang()
        : "en";
  const isZh = resolvedLang === "zh";

  const parsedInvNum =
    invocationNum !== undefined && invocationNum !== null && invocationNum !== "" && typeof invocationNum !== "boolean"
      ? Number(invocationNum)
      : NaN;
  const isMidTurnContinuation =
    Number.isFinite(parsedInvNum) && parsedInvNum >= 1 && diag.inToolLoop !== false;

  const wmKey = `cache_alert:${sessionId}:watermark`;
  const ttlKey = `cache_alert:${sessionId}:ttl_turn`;
  const ttlExpiringKey = `cache_alert:${sessionId}:ttl_expiring_turn`;
  const mediaKey = `cache_alert:${sessionId}:media`;
  const loopKey = `cache_alert:${sessionId}:loop`;
  const thinkingBurnKey = `cache_alert:${sessionId}:thinking_burn`;
  const getAlertMeta = (k, def = "") =>
    typeof store.getTimedMeta === "function" ? store.getTimedMeta(k, def) : store.getMeta(k, def);
  const setAlertMeta = (k, v) =>
    typeof store.setTimedMeta === "function" ? store.setTimedMeta(k, v) : store.setMeta(k, v);

  const prevWm = getAlertMeta(wmKey, "");
  const effectiveWarn = diag.warnTokens || CONTEXT_WARN_TOKENS;
  const effectiveCrit = diag.criticalTokens || CONTEXT_CRITICAL_TOKENS;
  const winSource = diag.windowSource || diag.modelProfile?.windowSource;
  const winSourceTag = winSource === "transcript" || winSource === "explicit" ? ` [${winSource}]` : "";
  const pctUsed = diag.modelProfile?.windowTokens
    ? Math.round((diag.contextUtilization || diag.currentContextTokens / diag.modelProfile.windowTokens) * 100)
    : 0;
  const windowLabel = diag.modelProfile?.windowTokens
    ? isZh
      ? `，占 ${formatK(diag.modelProfile.windowTokens)} 窗口 ${pctUsed}%${winSourceTag}`
      : `, ${pctUsed}% of ${formatK(diag.modelProfile.windowTokens)}${winSourceTag}`
    : "";
  const savedUsdStr = diag.estimatedSavedUsd >= 0.01 ? formatUsdShort(diag.estimatedSavedUsd) : "";
  const wastedUsdStr = diag.estimatedWastedUsd >= 0.01 ? formatUsdShort(diag.estimatedWastedUsd) : "";
  const needsHandoffCue =
    diag.compactAdvice === "critical_compact" ||
    diag.compactAdvice === "opportunistic_cold_compact" ||
    diag.compactAdvice === "handoff_fresh_window";
  const purifyKey = `cache_alert:${sessionId}:purify`;
  const compactCount = Number.isFinite(Number(diag.compactionCount)) ? Math.max(0, Math.floor(Number(diag.compactionCount))) : 0;
  const retentionPct =
    diag.postCompactRetentionRatio !== null &&
    diag.postCompactRetentionRatio !== undefined &&
    Number.isFinite(Number(diag.postCompactRetentionRatio))
      ? Math.round(Number(diag.postCompactRetentionRatio) * 100)
      : null;
  const freshWinReasonZh =
    compactCount >= 2
      ? `本会话已连续压缩 ×${compactCount}`
      : retentionPct !== null && retentionPct >= 45
        ? `上次压缩后上下文残留达 ${retentionPct}%`
        : "当前会话已出现多次重试振荡";
  const freshWinReasonEn =
    compactCount >= 2
      ? `compacted ×${compactCount} already`
      : retentionPct !== null && retentionPct >= 45
        ? `post-compact retention stayed at ${retentionPct}%`
        : "repeated failure/loop detected";

  const checkStatus = diag.checkStatus && typeof diag.checkStatus === "object" ? diag.checkStatus : null;
  const latestCheck = checkStatus?.latestCheck || null;
  const latestRealFailure = checkStatus?.latestRealFailure || null;
  const unresolvedFailures = Array.isArray(checkStatus?.unresolvedFailures) ? checkStatus.unresolvedFailures : [];
  const latestIsTimeout = latestCheck?.outcome === "timeout";
  const hasActiveCheckFailure = Boolean(
    latestCheck?.outcome === "fail" ||
      unresolvedFailures.length > 0 ||
      (diag.loopWatch?.editFailOscillations || 0) >= 2
  );
  const suppressDelayHotCache = Boolean(latestIsTimeout || hasActiveCheckFailure);
  const timeoutKey = `cache_alert:${sessionId}:check_timeout`;
  let emittedCriticalWatermark = false;

  // 1. Context Watermark alert (fires once per threshold crossing: ok -> warn -> critical)
  if (diag.watermark === "critical" && prevWm !== "critical") {
    emittedCriticalWatermark = true;
    setAlertMeta(wmKey, "critical");
    const hitPct = (diag.weightedHitRate * 100).toFixed(0);
    if (diag.compactAdvice === "handoff_fresh_window") {
      if (isZh) {
        alerts.push(
          `这段对话快满了（当前 **${formatK(diag.currentContextTokens)} tokens**，告急水位 >= ${formatK(effectiveCrit)}${windowLabel}），且${freshWinReasonZh}。建议直接复制右侧面板「**交接简报**」并**新开对话窗口**继续，避免继续 \`/compact\` 导致上下文失真。`
        );
      } else {
        alerts.push(
          `This conversation is nearly full (**${formatK(diag.currentContextTokens)} tokens**, critical >= ${formatK(effectiveCrit)}${windowLabel}, ${freshWinReasonEn}). Copy Sidecar **Handoff Brief** and open a **fresh window** instead of compacting again.`
        );
      }
    } else if (isZh) {
      const wasteHint = wastedUsdStr ? `，重填浪费约 ${wastedUsdStr}` : "";
      const handoffHint = needsHandoffCue ? "先复制右侧面板「**交接简报**」，记下做到哪儿，再执行 `/compact <focus>`" : "建议在当前任务阶段收尾后执行 `/compact <focus>`";
      alerts.push(
        `这段对话快满了（当前 **${formatK(diag.currentContextTokens)} tokens**，告急水位 >= ${formatK(effectiveCrit)}${windowLabel}，缓存命中率 ${hitPct}%${wasteHint}）。${handoffHint}，随后调用 \`ctx_resume\`。`
      );
    } else {
      const wasteHint = wastedUsdStr ? `, ~${wastedUsdStr} wasted` : "";
      const handoffHint = needsHandoffCue ? "Copy Sidecar **Handoff Brief** first before `/compact <focus>`" : "Consider `/compact <focus>` at the next milestone";
      alerts.push(
        `This conversation is nearly full (**${formatK(diag.currentContextTokens)} tokens**, critical watermark >= ${formatK(effectiveCrit)}${windowLabel}, cache hit ${hitPct}%${wasteHint}). ${handoffHint}, then call \`ctx_resume\`.`
      );
    }
  } else if (diag.watermark === "warn" && prevWm !== "warn" && prevWm !== "critical") {
    if (
      (diag.compactAdvice === "opportunistic_cold_compact" || diag.compactAdvice === "high_reasoning_purify") &&
      (isMidTurnContinuation || isBackgroundWakeup)
    ) {
      // Suppress soft-compact handoff banner during mid-turn tool execution loops or background subagent wakeups
    } else if (diag.compactAdvice === "delay_hot_cache" && suppressDelayHotCache) {
      // Never emit "delay /compact, keep going" alongside a failing or timed-out check even when hit rate is high
    } else {
      setAlertMeta(wmKey, "warn");
      const hitPct = (diag.weightedHitRate * 100).toFixed(0);
      if (diag.compactAdvice === "handoff_fresh_window") {
        alerts.push(
          isZh
            ? `当前上下文已达 **${formatK(diag.currentContextTokens)} tokens**（偏高水位 >= ${formatK(effectiveWarn)}${windowLabel}），且${freshWinReasonZh}。建议直接复制右侧面板「**交接简报**」并**新开对话窗口**继续。`
            : `Context reached **${formatK(diag.currentContextTokens)} tokens** (high >= ${formatK(effectiveWarn)}${windowLabel}, ${freshWinReasonEn}). Copy Sidecar **Handoff Brief** and continue in a **fresh window**.`
        );
      } else if (diag.compactAdvice === "high_reasoning_purify") {
        alerts.push(
          isZh
            ? `高推理模型当前上下文已达 **${formatK(diag.currentContextTokens)} tokens**（${windowLabel.replace(/^，/, "") || `>= ${formatK(effectiveWarn)}`}）。建议在阶段收尾后复制面板 \`/compact\` 焦点指令提纯上下文，随后调用 \`ctx_resume\`。`
            : `High-reasoning context reached **${formatK(diag.currentContextTokens)} tokens** (${windowLabel.replace(/^,\s*/, "") || `>= ${formatK(effectiveWarn)}`}). Copy the Sidecar \`/compact\` command at the next milestone to purify context, then call \`ctx_resume\`.`
        );
      } else if (diag.compactAdvice === "delay_hot_cache" && !suppressDelayHotCache) {
        const tempRaw = String(diag.cacheTemperature || "warm").toLowerCase();
        if (isZh) {
          const tempZh = tempRaw === "hot" ? "热缓存" : "温缓存";
          const savedHint = savedUsdStr ? `，已省约 ${savedUsdStr}` : "";
          alerts.push(
            `当前上下文已达 **${formatK(diag.currentContextTokens)} tokens**（**${tempZh}**，命中率 ${hitPct}%${savedHint}${windowLabel}）。缓存正热时建议**暂缓 \`/compact\`** 以免触发全量冷重算；请继续通过 \`agy-dart_fast\` / \`ctx_execute\` 控制单次工具输出体积。`
          );
        } else {
          const tempLabel = tempRaw.toUpperCase();
          const savedHint = savedUsdStr ? `, ~${savedUsdStr} saved` : "";
          alerts.push(
            `Context reached **${formatK(diag.currentContextTokens)} tokens** (cache **${tempLabel}**, hit ${hitPct}%${savedHint}${windowLabel}). **Delay \`/compact\`** while cache is hot to avoid re-prefill; keep tool outputs compact via \`agy-dart_fast\` / \`ctx_execute\`.`
          );
        }
      } else if (diag.compactAdvice === "opportunistic_cold_compact") {
        alerts.push(
          isZh
            ? `当前上下文已达 **${formatK(diag.currentContextTokens)} tokens**（偏高水位 >= ${formatK(effectiveWarn)}${windowLabel}，缓存已冷）。当前适合复制右侧面板「**交接简报**」后执行 \`/compact <focus>\`，再调用 \`ctx_resume\`（旁支查询可用 \`/btw\` 隔离）。`
            : `Context reached **${formatK(diag.currentContextTokens)} tokens** (high watermark >= ${formatK(effectiveWarn)}${windowLabel}, cache cold). Good moment for Sidecar **Handoff Brief** + \`/compact <focus>\`, then \`ctx_resume\` (use \`/btw\` for quick side questions).`
        );
      } else {
        alerts.push(
          isZh
            ? `当前上下文已达 **${formatK(diag.currentContextTokens)} tokens**（偏高水位 >= ${formatK(effectiveWarn)}${windowLabel}，缓存命中率 ${hitPct}%）。请继续通过 \`agy-dart_fast\` / \`ctx_execute\` 保持输出精简。`
            : `Context reached **${formatK(diag.currentContextTokens)} tokens** (high watermark >= ${formatK(effectiveWarn)}${windowLabel}, cache hit ${hitPct}%). Keep outputs compact via \`agy-dart_fast\` / \`ctx_execute\`.`
        );
      }
    }
  } else if (diag.watermark === "ok") {
    if (prevWm) {
      // Reset watermark state after compaction
      store.deleteMeta(wmKey);
    }
    const wmDesktopKey = `cache_alert:${sessionId}:wm_desktop`;
    if (getAlertMeta(wmDesktopKey, "")) {
      store.deleteMeta(wmDesktopKey);
    }
    // Bridge the 50%-65% blind spot for high-reasoning purify / fresh-window advice while watermark is still "ok"
    if (
      !isMidTurnContinuation &&
      !isBackgroundWakeup &&
      (diag.compactAdvice === "high_reasoning_purify" || diag.compactAdvice === "handoff_fresh_window")
    ) {
      const purifySig = `${diag.compactAdvice}:${diag.compactionEpisodeKey || "0"}`;
      if (getAlertMeta(purifyKey, "") !== purifySig) {
        setAlertMeta(purifyKey, purifySig);
        if (diag.compactAdvice === "handoff_fresh_window") {
          alerts.push(
            isZh
              ? `当前上下文已达 **${formatK(diag.currentContextTokens)} tokens**（${windowLabel.replace(/^，/, "") || "高推理软阈值"}），且${freshWinReasonZh}。建议直接复制右侧面板「**交接简报**」并**新开对话窗口**继续。`
              : `Context reached **${formatK(diag.currentContextTokens)} tokens** (${windowLabel.replace(/^,\s*/, "") || "high-reasoning soft threshold"}, ${freshWinReasonEn}). Copy Sidecar **Handoff Brief** and continue in a **fresh window**.`
          );
        } else {
          alerts.push(
            isZh
              ? `高推理模型当前上下文已达 **${formatK(diag.currentContextTokens)} tokens**（${windowLabel.replace(/^，/, "") || "已过软阈值"}）。建议在阶段收尾后复制面板 \`/compact\` 焦点指令提纯上下文，随后调用 \`ctx_resume\`。`
              : `High-reasoning context reached **${formatK(diag.currentContextTokens)} tokens** (${windowLabel.replace(/^,\s*/, "") || "soft threshold reached"}). Copy the Sidecar \`/compact\` command at the next milestone to purify context, then call \`ctx_resume\`.`
          );
        }
      }
    } else if (
      (diag.compactAdvice === "none" || diag.compactAdvice === "delay_hot_cache") &&
      getAlertMeta(purifyKey, "")
    ) {
      store.deleteMeta(purifyKey);
    }
  }

  // 2. Idle Prompt-Cache TTL expiry & proactive expiring alerts (once per idle episode, human turn entry only)
  const ttlMinContext = Math.max(60000, diag.coldCompactTokens || 60000);
  if (!isMidTurnContinuation && !isBackgroundWakeup) {
    if (diag.ttlStatus === "expired" && diag.currentContextTokens >= ttlMinContext && diag.lastPlannerAt) {
      const lastAlertedTurn = getAlertMeta(ttlKey, "");
      if (lastAlertedTurn !== diag.lastPlannerAt) {
        setAlertMeta(ttlKey, diag.lastPlannerAt);
        const costHint = estimateColdReprefillHint(diag, isZh);
        if (isZh) {
          const ttlSourceZh =
            diag.ttlSource === "empirical"
              ? "实证校准 "
              : diag.ttlSource === "explicit"
                ? "自定义 "
                : "";
          const compactTailZh = needsHandoffCue
            ? "若准备压缩，建议先复制右侧面板「**交接简报**」再执行 `/compact <focus>`，随后调用 `ctx_resume`。"
            : "若准备切换任务，适合顺手执行 `/compact <focus>`。";
          alerts.push(
            `已空闲 **${formatDuration(diag.idleSeconds)}**（超过 ${ttlSourceZh}${formatDuration(diag.cacheTtlSec)} 缓存 TTL），当前上下文 **${formatK(diag.currentContextTokens)} tokens**${costHint}——下一轮将触发冷重填。${compactTailZh}`
          );
        } else {
          const ttlSourceTag =
            diag.ttlSource === "empirical"
              ? " calibrated"
              : diag.ttlSource === "explicit"
                ? " configured"
                : "";
          const compactTail = needsHandoffCue
            ? "Good moment to copy Sidecar **Handoff Brief** + `/compact <focus>`, then `ctx_resume`."
            : "Good moment to `/compact <focus>` if switching tasks.";
          alerts.push(
            `Idle **${formatDuration(diag.idleSeconds)}** (>${formatDuration(diag.cacheTtlSec)}${ttlSourceTag} KV-cache TTL) at **${formatK(diag.currentContextTokens)} tokens**${costHint} — next turn will re-prefill cold. ${compactTail}`
          );
        }
      }
    } else if (diag.ttlStatus === "expiring" && diag.currentContextTokens >= ttlMinContext && diag.lastPlannerAt) {
      const lastAlertedExpiring = getAlertMeta(ttlExpiringKey, "");
      if (lastAlertedExpiring !== diag.lastPlannerAt) {
        setAlertMeta(ttlExpiringKey, diag.lastPlannerAt);
        const remSec = Math.max(0, Math.round(Number(diag.ttlRemainingSec ?? 0)));
        const remLabel = remSec <= 60 ? `${remSec}s` : formatDuration(remSec);
        const costHint = estimateColdReprefillHint(diag, isZh);
        alerts.push(
          isZh
            ? `**${formatK(diag.currentContextTokens)} tokens** 热缓存将在 **${remLabel}** 后过期${costHint}——尽快发送下一句可续热，或在过期前复制右侧面板「**交接简报**」执行 \`/compact <focus>\`。`
            : `KV-cache expiring in **${remLabel}** at **${formatK(diag.currentContextTokens)} tokens**${costHint} — send your next turn soon to stay warm, or copy Sidecar **Handoff Brief** before \`/compact <focus>\`.`
        );
      }
    }
  }

  // 3. Multimodal high-context TTFT cliff warning (once per session)
  if (diag.totalMediaCount > 0 && diag.currentContextTokens >= 150000) {
    const alreadyAlerted = getAlertMeta(mediaKey, "");
    if (!alreadyAlerted) {
      setAlertMeta(mediaKey, "1");
      alerts.push(
        isZh
          ? `当前 **${formatK(diag.currentContextTokens)} tokens** 会话中包含 **${diag.totalMediaCount} 个图片/多模态附件**（首字延迟可能放大 3–7 倍）。建议将截图检查委派给纯文本子代理或执行 \`/compact <focus>\`。`
          : `${diag.totalMediaCount} media/image item(s) active in a **${formatK(diag.currentContextTokens)}-token** session (3–7x TTFT cliff risk). Delegate screenshot checks to a text-only subagent or \`/compact <focus>\`.`
      );
    }
  }

  // 4. Latest check timeout notice (aligned with dashboard guidance; never inflates oscillation)
  if (latestIsTimeout) {
    if (!emittedCriticalWatermark && diag.watermark !== "critical") {
      const timeoutStamp = `${latestCheck.stepIndex ?? ""}:${latestCheck.name || ""}:${latestCheck.at || ""}`;
      if (getAlertMeta(timeoutKey, "") !== timeoutStamp) {
        setAlertMeta(timeoutKey, timeoutStamp);
        if (isZh) {
          const priorHint = latestRealFailure?.name
            ? `（上一次未解决报错：\`${latestRealFailure.name}\`）`
            : "";
          alerts.push(`检查超时，结果还不知道。可以重跑这项检查。${priorHint}`);
        } else {
          const priorHint = latestRealFailure?.name
            ? ` (Previous unresolved failure: \`${latestRealFailure.name}\`)`
            : "";
          alerts.push(`Check timed out — outcome is still unknown. You can re-run this check.${priorHint}`);
        }
      }
    }
  } else if (getAlertMeta(timeoutKey, "")) {
    store.deleteMeta(timeoutKey);
  }

  // 5. Doom-loop / edit<->fail oscillation convergence alert (fires once per escalation level, resets on convergence)
  const lw = diag.loopWatch;
  if (lw && (lw.status === "warn" || lw.status === "critical")) {
    const suppressOscForTimeoutOrCritical =
      emittedCriticalWatermark ||
      diag.watermark === "critical" ||
      (latestIsTimeout && lw.reason === "edit_fail_oscillation");
    if (!suppressOscForTimeoutOrCritical) {
      const prevLoop = getAlertMeta(loopKey, "");
      const shouldEmit =
        (lw.status === "critical" && prevLoop !== "critical") ||
        (lw.status === "warn" && prevLoop !== "warn" && prevLoop !== "critical");
      if (shouldEmit) {
        setAlertMeta(loopKey, lw.status);
        const details = [];
        if (lw.editFailOscillations >= 2) {
          const hasFiles = Array.isArray(lw.oscillatingFiles) && lw.oscillatingFiles.length > 0;
          if (isZh) {
            const filesPartZh = hasFiles ? `（\`${lw.oscillatingFiles.join("`, `")}\`）` : "";
            const roundsZh = lw.editFailOscillations === 2 ? "两轮" : `${lw.editFailOscillations} 轮`;
            details.push(`这个文件${filesPartZh}改了${roundsZh}，检查都没过`);
          } else {
            const filesPart = hasFiles ? ` on \`${lw.oscillatingFiles.join("`, `")}\`` : "";
            details.push(`**${lw.editFailOscillations}x edit↔fail oscillation**${filesPart}`);
          }
        }
        const hasRepeat = lw.reason === "repeat_loop" || lw.reason === "repeat_and_oscillation";
        if (hasRepeat && lw.maxRepeatCount >= 3) {
          if (isZh) {
            const callPartZh = lw.topRepeatedCall ? `（\`${lw.topRepeatedCall}\` ×${lw.maxRepeatCount}）` : `（×${lw.maxRepeatCount}）`;
            details.push(`**${Math.round((lw.repeatRate || 0) * 100)}% 重复工具调用**${callPartZh}`);
          } else {
            const callPart = lw.topRepeatedCall ? ` (\`${lw.topRepeatedCall}\` ×${lw.maxRepeatCount})` : ` (×${lw.maxRepeatCount})`;
            details.push(`**${Math.round((lw.repeatRate || 0) * 100)}% tool repeat rate**${callPart}`);
          }
        }
        if (isZh) {
          const zhText =
            lw.editFailOscillations >= 2 && !hasRepeat
              ? `${details.join(" + ")}。先看最近一次报错。`
              : `死循环收敛监控（${lw.status.toUpperCase()}）：${details.join(" + ")}。先看最近一次报错，暂停重复打补丁。`;
          alerts.push(zhText);
        } else {
          alerts.push(
            `Convergence watch (${lw.status.toUpperCase()}): ${details.join(" + ")}. Inspect the latest error first before editing again.`
          );
        }
      }
    }
  } else if (lw && lw.status === "ok" && getAlertMeta(loopKey, "")) {
    store.deleteMeta(loopKey);
  }

  // 6. High-reasoning thinking token burn alert (once per session)
  if (thinkingBurnAlert !== false && !isBackgroundWakeup && !getAlertMeta(thinkingBurnKey, "")) {
    const minTokens =
      Number.isFinite(Number(thinkingBurnMinTokens)) && Number(thinkingBurnMinTokens) > 0
        ? Math.floor(Number(thinkingBurnMinTokens))
        : DEFAULT_THINKING_BURN_MIN_TOKENS;
    const minSharePct =
      Number.isFinite(Number(thinkingBurnMinCostSharePct)) && Number(thinkingBurnMinCostSharePct) > 0
        ? Math.min(100, Math.max(1, Number(thinkingBurnMinCostSharePct)))
        : DEFAULT_THINKING_BURN_MIN_COST_SHARE_PCT;
    const thinkingTokens = Number(diag.thinkingTokensTotal || 0);
    const modelName = typeof diag.currentModel === "string" ? diag.currentModel.trim() : "";
    if (thinkingTokens >= minTokens && isHighReasoningModel(modelName)) {
      const uncachedIn = Math.max(0, Number(diag.uncachedInputTokensTotal || 0));
      const cachedIn = Math.max(0, Number(diag.cachedTokensTotal || 0));
      const createIn = Math.max(0, Number(diag.cacheCreationTokensTotal || 0));
      const visibleOut = Math.max(0, Number(diag.outputTokensTotal || 0));
      const stepCost = computeStepCostUsd(
        {
          inputTokens: uncachedIn,
          cacheReadTokens: cachedIn,
          cacheCreationTokens: createIn,
          outputTokens: visibleOut,
          thinkingTokens
        },
        modelName,
        nowMs
      );
      const thinkingUsd = stepCost.thinkingUsd;
      let totalUsd = stepCost.totalUsd;
      if (uncachedIn === 0 && cachedIn === 0 && createIn === 0 && Number(diag.estimatedInputCostUsd || 0) > 0) {
        totalUsd += Number(diag.estimatedInputCostUsd);
      }
      const rawSharePct = totalUsd > 0 ? (thinkingUsd / totalUsd) * 100 : 0;
      if (totalUsd > 0 && rawSharePct >= minSharePct) {
        setAlertMeta(thinkingBurnKey, "1");
        const sharePct = Math.min(100, Math.round(rawSharePct));
        const thinkingUsdStr = formatUsdShort(thinkingUsd);
        const safeModel = modelName.replace(/[`\r\n]/g, "").trim() || "unknown";
        const usdPartZh = thinkingUsdStr ? `约 ${thinkingUsdStr}，` : "";
        const usdPartEn = thinkingUsdStr ? `~${thinkingUsdStr}, ` : "";
        alerts.push(
          isZh
            ? `思考 Token 已累计 **${formatK(thinkingTokens)} tokens**（${usdPartZh}占本会话估算账单 **${sharePct}%**，当前模型 \`${safeModel}\`）。若已完成方案设计进入常规改码，建议切至 \`High\`/轻量模型或开启 \`agy-cmd\` 轻执行以节省额度。`
            : `Thinking tokens reached **${formatK(thinkingTokens)}** (${usdPartEn}**${sharePct}%** of estimated session cost on \`${safeModel}\`). Once past planning into routine coding, consider switching to \`High\` / a lighter model or enabling \`agy-cmd\` light execution to save quota.`
        );
      }
    }
  }

  return alerts;
}

async function main() {
  const cfgSnapshot = getConfigSnapshot();
  const effectiveCfg = cfgSnapshot.values;
  const resolvedDbPath = effectiveCfg.dbPath || path.join(os.homedir(), ".agy-dart", "context.db");
  const watchdogExplicit = effectiveCfg.stallWatchdog && cfgSnapshot.sources.stallWatchdog !== "default";
  const ttlNotifyExplicit = effectiveCfg.ttlDesktopNotify && cfgSnapshot.sources.ttlDesktopNotify !== "default";
  const ttlKeepaliveCfgExplicit =
    !(cfgSnapshot.sources.ttlKeepalive === "env" && effectiveCfg.ttlKeepalive === false) &&
    (cfgSnapshot.sources.ttlKeepaliveMaxCount === "env"
      ? Number(effectiveCfg.ttlKeepaliveMaxCount) >= 1
      : cfgSnapshot.sources.ttlKeepalive === "env"
        ? Boolean(effectiveCfg.ttlKeepalive)
        : (cfgSnapshot.sources.ttlKeepalive !== "default" ||
            cfgSnapshot.sources.ttlKeepaliveMaxCount !== "default") &&
          Boolean(effectiveCfg.ttlKeepalive) &&
          Number(effectiveCfg.ttlKeepaliveMaxCount ?? 1) >= 1);
  const watermarkNotifyExplicit =
    effectiveCfg.watermarkDesktopNotify === true && cfgSnapshot.sources.watermarkDesktopNotify !== "default";
  const postCompactAutoInjectEnabled = effectiveCfg.postCompactAutoInject !== false;
  const dbExists = fs.existsSync(resolvedDbPath);
  const needExistingDbWork =
    !effectiveCfg.cacheWatch &&
    !effectiveCfg.diffRead &&
    (effectiveCfg.readDedup ||
      effectiveCfg.stallWatchdog ||
      effectiveCfg.postCompactAutoInject ||
      effectiveCfg.ttlDesktopNotify ||
      effectiveCfg.ttlKeepalive ||
      effectiveCfg.watermarkDesktopNotify === true) &&
    dbExists;
  const guardOnly =
    !effectiveCfg.cacheWatch &&
    !effectiveCfg.diffRead &&
    !watchdogExplicit &&
    !ttlNotifyExplicit &&
    !ttlKeepaliveCfgExplicit &&
    !watermarkNotifyExplicit &&
    !needExistingDbWork;
  if (guardOnly && effectiveCfg.idleWakeupGuard === "off" && !postCompactAutoInjectEnabled) {
    process.stdout.write("{}\n");
    return;
  }

  const raw = (await readStdin(1000)).trim();
  if (!raw) {
    process.stdout.write("{}\n");
    return;
  }

  let payload;
  try {
    payload = JSON.parse(raw);
  } catch {
    process.stdout.write("{}\n");
    return;
  }

  const inv = payload.invocationNum ?? payload.invocation_num;
  if (guardOnly && !postCompactAutoInjectEnabled && inv !== 0 && inv !== "0") { process.stdout.write("{}\n"); return; }
  const sessionId = resolveSessionId(payload);
  const directConvId = resolveDirectConversationId(payload);
  enableVersionedCompileCache();

  let store = null;
  let anchorOutputStarted = false;

  try {
    const [storeMod, cacheAnalyzerMod, watchdogLeaseMod] = await Promise.all([
      !guardOnly ? import("../context/lib/store.js") : Promise.resolve(null),
      import("../context/lib/cache-analyzer.js"),
      effectiveCfg.idleWakeupGuard !== "off" ||
      postCompactAutoInjectEnabled ||
      effectiveCfg.cacheWatch ||
      effectiveCfg.stallWatchdog ||
      effectiveCfg.ttlDesktopNotify ||
      effectiveCfg.ttlKeepalive ||
      ttlKeepaliveCfgExplicit ||
      effectiveCfg.watermarkDesktopNotify === true ||
      dbExists
        ? import("../context/lib/watchdog-lease.js")
        : Promise.resolve(null)
    ]);
    const ensureStore = async () => {
      if (store) return store;
      const mod = storeMod || (await import("../context/lib/store.js"));
      // Hook mode: bounded SQLite busy timeout & deadline so external write locks fail-open in <1s
      store = new mod.ContextModeStore({ hookMode: true, maxBusyRetries: 4, maxRetryDeadlineMs: 800 });
      return store;
    };
    if (!guardOnly) {
      await ensureStore();
    }

    const {
      analyzeTranscriptCache,
      extractStepText,
      extractTranscriptReadState,
      findTranscriptForConversation,
      isSlashCompactText,
      readTranscriptTail
    } = cacheAnalyzerMod;

    const targetConvId = directConvId && directConvId !== "default" ? directConvId : sessionId;
    const isWorkspaceBucketSession = /^workspace:/i.test(String(sessionId || ""));
    const isSubagentConv = Boolean(
      directConvId &&
        directConvId !== "default" &&
        sessionId &&
        sessionId !== "default" &&
        !isWorkspaceBucketSession &&
        directConvId !== sessionId
    );

    // The custom Stop belongs to the previous block only until another invocation starts.
    if (store && dbExists && directConvId && directConvId !== "default") {
      const blockedTurnKey = `idle_wakeup_guard:${directConvId}:blocked_turn`;
      if (store.getMeta(blockedTurnKey) === "1") store.deleteMeta(blockedTurnKey);
    }

    // Advance per-conversation turn sequence on genuine LLM turns when readDedup or diffRead is active
    // (deferred past auto-keepalive detection so background TTL keepalives never age readDedup/diffRead windows).
    let currentTurnSeq = 0;
    let bumpedTurnSeq = false;
    const ensureTurnSeqBumped = () => {
      if (bumpedTurnSeq) return currentTurnSeq;
      if ((effectiveCfg.diffRead || effectiveCfg.readDedup) && directConvId && directConvId !== "default") {
        try {
          currentTurnSeq = store.bumpConversationTurnSeq(directConvId);
          bumpedTurnSeq = true;
        } catch {}
      }
      return currentTurnSeq;
    };

    // Parse initialNumSteps & invocationNum for rollback detection and idempotent `/compact` invalidation
    const rawInitialSteps = payload.initialNumSteps ?? payload.initial_num_steps;
    const initialNumSteps =
      rawInitialSteps !== undefined &&
      rawInitialSteps !== null &&
      rawInitialSteps !== "" &&
      typeof rawInitialSteps !== "boolean" &&
      Number.isFinite(Number(rawInitialSteps)) &&
      Number(rawInitialSteps) >= 0
        ? Math.floor(Number(rawInitialSteps))
        : null;
    const rawInvNum = payload?.invocationNum ?? payload?.invocation_num ?? null;
    const parsedInvNum =
      rawInvNum !== undefined && rawInvNum !== null && rawInvNum !== "" && typeof rawInvNum !== "boolean"
        ? Number(rawInvNum)
        : NaN;
    const isMidTurnContinuation = Number.isFinite(parsedInvNum) && parsedInvNum >= 1;
    const isExplicitTurnEntry = Number.isFinite(parsedInvNum) && parsedInvNum === 0;
    const isValidAnchorInvocation = isExplicitTurnEntry || isMidTurnContinuation;

    // 1. Detect initialNumSteps rollback (trajectory rewind/reset -> immediate invalidation)
    if (!guardOnly && initialNumSteps !== null && targetConvId && targetConvId !== "default") {
      try {
        const stepsKey = `compact_invalidated:steps:${targetConvId}`;
        const rawPrevSteps = store.getTimedMeta(stepsKey, "");
        const prevSteps = rawPrevSteps !== "" && Number.isFinite(Number(rawPrevSteps)) ? Math.floor(Number(rawPrevSteps)) : null;
        if (prevSteps !== null && initialNumSteps < prevSteps) {
          store.invalidateFileReads(targetConvId, null);
          store.deleteMeta(`compact_invalidated:tx_stat:${targetConvId}`);
          store.deleteMeta(`compact_invalidated:cmd:${targetConvId}`);
        }
        if (prevSteps !== initialNumSteps) {
          store.setTimedMeta(stepsKey, String(initialNumSteps));
        }
      } catch {}
    }

    const rawLastUserInput =
      payload.lastUserInput ??
      payload.last_user_input ??
      payload.common?.lastUserInput ??
      payload.common?.last_user_input ??
      "";

    let transcriptPath =
      (typeof payload.transcriptPath === "string" && payload.transcriptPath.trim()) ||
      (typeof payload.transcript_path === "string" && payload.transcript_path.trim()) ||
      (typeof payload.common?.transcriptPath === "string" && payload.common.transcriptPath.trim()) ||
      (typeof payload.common?.transcript_path === "string" && payload.common.transcript_path.trim()) ||
      "";
    if (!transcriptPath || !fs.existsSync(transcriptPath)) {
      if (targetConvId && targetConvId !== "default") {
        transcriptPath =
          watchdogLeaseMod?.resolveCandidateTranscriptPath?.(targetConvId, {
            allowDefaultDb: Boolean(process.env.AGY_DART_SUMMARY_DB_PATH) || cfgSnapshot.sources.dbPath === "default"
          }) ||
          findTranscriptForConversation(targetConvId, { exactOnly: true }) ||
          "";
      }
    }

    let preReadExistingLease = null;
    let didPreReadExistingLease = false;
    const resolvePreDiagWorkspaceCwd = () => {
      try {
        const directPayloadCwd = watchdogLeaseMod?.extractPayloadWorkspaceRoot
          ? watchdogLeaseMod.extractPayloadWorkspaceRoot(payload)
          : typeof payload.cwd === "string"
            ? payload.cwd.trim()
            : "";
        if (directPayloadCwd) return directPayloadCwd;
      } catch {}
      if (targetConvId && targetConvId !== "default") {
        if (store && (dbExists || store.db) && typeof watchdogLeaseMod?.readWatchdogLease === "function") {
          try {
            didPreReadExistingLease = true;
            preReadExistingLease = watchdogLeaseMod.readWatchdogLease(store, targetConvId);
            if (preReadExistingLease?.cwd) return preReadExistingLease.cwd;
          } catch {}
        }
        if (store && (dbExists || store.db) && typeof store.getSessionCheckpoint === "function") {
          try {
            const candidateSids = [targetConvId];
            if (sessionId && sessionId !== "default" && !isWorkspaceBucketSession && sessionId !== targetConvId) {
              candidateSids.push(sessionId);
            }
            for (const sid of candidateSids) {
              const cp = store.getSessionCheckpoint(sid);
              if (cp && typeof cp.worktree === "string" && cp.worktree.trim()) {
                return cp.worktree.trim();
              }
            }
          } catch {}
        }
        if (typeof watchdogLeaseMod?.lookupConversationSummary === "function") {
          try {
            const allowDefaultSummaryDb =
              Boolean(process.env.AGY_DART_SUMMARY_DB_PATH) || cfgSnapshot.sources.dbPath === "default";
            const quickSummary = watchdogLeaseMod.lookupConversationSummary(targetConvId, {
              payload,
              transcriptPath,
              allowDefaultDb: allowDefaultSummaryDb,
              checkSubagent: false
            });
            if (quickSummary?.cwd) return quickSummary.cwd;
          } catch {}
        }
      }
      return "";
    };

    let diag = null;
    let compactEvent = null;
    let compactionEpisodeKey = "";
    let compactionEpisodeStale = false;
    let ctxResumeDeliveredAfterCompact = false;
    let loadedSteps = [];
    let idleCandidate = false;
    let postCompactLatestCtxTokens = 0;
    let txStatMtimeMs = 0;
    let txStatSize = 0;
    let txStatIno = 0;
    let txStatDev = 0;
    if (transcriptPath && fs.existsSync(transcriptPath)) {
      let txStatSig = "";
      try {
        const txStat = fs.statSync(transcriptPath);
        if (txStat.isFile() && txStat.size > 0) {
          txStatMtimeMs = txStat.mtimeMs;
          txStatSize = txStat.size;
          txStatIno = txStat.ino;
          txStatDev = txStat.dev;
          txStatSig = `${txStat.size}:${Math.round(txStat.mtimeMs)}:${transcriptPath}`;
        }
      } catch {}

      const inspectIdle = effectiveCfg.idleWakeupGuard !== "off" && (inv === 0 || inv === "0") && !isSubagentConv;
      const readSteps = () => readTranscriptTail(transcriptPath, 131072, { minUsageSteps: 2, preserveMalformed: inspectIdle });
      let steps = readSteps();
      if (inspectIdle) {
        const checked = recheckTranscriptAfterFlushGap(steps, initialNumSteps, readSteps);
        steps = checked.steps;
        idleCandidate = matchesIdleWakeupAtEntry(checked, initialNumSteps, transcriptPath, directConvId);
        // Check rawLastUserInput BEFORE opening SQLite or running heavy analysis in guardOnly mode
        // so new human prompts preserve the 0-SQLite fast path (invariant #7).
        if (guardOnly && idleCandidate) {
          const rawInputTrimmed = typeof rawLastUserInput === "string" ? rawLastUserInput.trim() : "";
          if (
            !directConvId ||
            directConvId === "default" ||
            typeof rawLastUserInput !== "string" ||
            watchdogLeaseMod?.isTtlKeepalivePrompt?.(rawLastUserInput)
          ) {
            idleCandidate = false;
          } else if (rawInputTrimmed) {
            const priorStep = steps.findLast((step) => step.type === "USER_INPUT");
            const priorText = extractStepText(priorStep?.user_input ?? priorStep?.content ?? priorStep?.text).trim();
            const priorInput = (priorText.match(/<USER_REQUEST>([\s\S]*?)<\/USER_REQUEST>/i)?.[1] ?? priorText).trim();
            if (!priorInput || priorInput !== rawInputTrimmed) {
              idleCandidate = false;
            }
          }
        }
      }
      if (guardOnly && !idleCandidate && !postCompactAutoInjectEnabled) { store?.close(); process.stdout.write("{}\n"); return; }
      loadedSteps = steps;
      if (steps.length > 0) {
        const preDiagWorkspaceCwd = resolvePreDiagWorkspaceCwd();
        const diagOpts = {
          conversationId: targetConvId && targetConvId !== "default" ? targetConvId : ""
        };
        if (preDiagWorkspaceCwd) diagOpts.workspaceCwd = preDiagWorkspaceCwd;
        if (effectiveCfg.cacheTtlSec !== null) diagOpts.ttlSec = effectiveCfg.cacheTtlSec;
        if (effectiveCfg.windowTokens !== null) diagOpts.windowTokens = effectiveCfg.windowTokens;
        if (effectiveCfg.warnTokens !== null) diagOpts.warnTokens = effectiveCfg.warnTokens;
        if (effectiveCfg.criticalTokens !== null) diagOpts.criticalTokens = effectiveCfg.criticalTokens;
        if (effectiveCfg.highReasoningSoftCompactRatio !== undefined) {
          diagOpts.highReasoningSoftCompactRatio = effectiveCfg.highReasoningSoftCompactRatio;
        }
        if (store && (dbExists || store.db)) {
          try {
            diagOpts.historicalTtlByProfile = store.getAllModelTtlCalibrations();
          } catch {}
        }
        diag = analyzeTranscriptCache(steps, diagOpts);
        compactEvent = diag.latestCompactionEvent || null;
        compactionEpisodeKey = typeof diag.compactionEpisodeKey === "string" ? diag.compactionEpisodeKey : "";
        compactionEpisodeStale = Boolean(diag.compactionEpisodeStale);
        ctxResumeDeliveredAfterCompact = Boolean(diag.ctxResumeDeliveredAfterCompact);
        const txReadState =
          typeof extractTranscriptReadState === "function" ? extractTranscriptReadState(steps) : null;
        postCompactLatestCtxTokens =
          txReadState && Number.isFinite(txReadState.latestContextTokens) && txReadState.latestContextTokens > 0
            ? Math.floor(txReadState.latestContextTokens)
            : 0;

        if (!guardOnly) {
          if (
            diag.ttlObservations &&
            Object.keys(diag.ttlObservations).length > 0 &&
            targetConvId &&
            targetConvId !== "default"
          ) {
            try {
              const prevTxSig = store.getTimedMeta(`compact_invalidated:tx_stat:${targetConvId}`, "");
              if (!txStatSig || prevTxSig !== txStatSig) {
                store.recordModelTtlObservations(diag.ttlObservations, targetConvId);
              }
            } catch {}
          }

          // Auto-invalidate file_reads & file_snapshots on any compaction/pruning event even when cacheWatch is off or paused.
          // Uses unified latestCompactionEvent (compaction bust, decoupled shrink / mild prune, explicit compact step, `/compact`)
          // and preserves any post-compaction reads when explicit stepIndex is known.
          if (compactEvent && compactEvent.stamp) {
            const lastCompactKey = `compact_invalidated:${targetConvId}`;
            if (store.getTimedMeta(lastCompactKey, "") !== compactEvent.stamp) {
              if (compactEvent.hasExplicitStepIndex && Number.isFinite(compactEvent.stepIndex)) {
                store.invalidateFileReadsBefore(targetConvId, { maxStep: compactEvent.stepIndex });
                if (postCompactLatestCtxTokens === 0) {
                  store.deleteMeta(`conv_ctx_tokens:${targetConvId}`);
                }
              } else {
                store.invalidateFileReads(targetConvId, null);
              }
              store.setTimedMeta(lastCompactKey, compactEvent.stamp);
            }
          }
          if (txStatSig && targetConvId && targetConvId !== "default") {
            try {
              store.setTimedMeta(`compact_invalidated:tx_stat:${targetConvId}`, txStatSig);
            } catch {}
          }
        }
      }
    }

    const needsGuardOnlyPostCompact = Boolean(
      postCompactAutoInjectEnabled &&
        !isSubagentConv &&
        isValidAnchorInvocation &&
        compactionEpisodeKey &&
        !compactionEpisodeStale &&
        !ctxResumeDeliveredAfterCompact &&
        targetConvId &&
        targetConvId !== "default" &&
        !(!isMidTurnContinuation && typeof rawLastUserInput === "string" && rawLastUserInput.trim() && isSlashCompactText(rawLastUserInput))
    );
    if (guardOnly && !idleCandidate && !needsGuardOnlyPostCompact) { store?.close(); process.stdout.write("{}\n"); return; }

    // Resolve window/subproject identity, official short conversation title & authoritative subagent status once per PreInvocation
    let resolvedWorkspaceLabel = "";
    let resolvedConvTitle = "";
    let resolvedCwd = "";
    let resolvedParentConvId = "";
    let detectedSubagent = isSubagentConv;
    let subprojectPaths = [];
    let existingLease = null;
    if (watchdogLeaseMod) {
      if (
        !detectedSubagent &&
        (watchdogLeaseMod.isSubagentLeasePayload?.(payload) ||
          (typeof rawLastUserInput === "string" && watchdogLeaseMod.isHeadlessWorkerPrompt?.(rawLastUserInput)))
      ) {
        detectedSubagent = true;
      }
      if (targetConvId && targetConvId !== "default") {
        try {
          existingLease = didPreReadExistingLease
            ? preReadExistingLease
            : store && (dbExists || store.db) && typeof watchdogLeaseMod.readWatchdogLease === "function"
              ? watchdogLeaseMod.readWatchdogLease(store, targetConvId)
              : null;
          if (existingLease?.isSubagent && !hasLegacyBattleRoot(existingLease, payload, targetConvId)) {
            detectedSubagent = true;
          }
          if (existingLease?.parentConversationId && existingLease.parentConversationId !== targetConvId) {
            resolvedParentConvId = existingLease.parentConversationId;
            detectedSubagent = true;
          }
          const allowDefaultSummaryDb =
            Boolean(process.env.AGY_DART_SUMMARY_DB_PATH) || cfgSnapshot.sources.dbPath === "default";
          const hasGenuineTurn0HumanInput = Boolean(
            !isMidTurnContinuation &&
              !existingLease &&
              typeof rawLastUserInput === "string" &&
              rawLastUserInput.trim() &&
              !watchdogLeaseMod.isHeadlessWorkerPrompt?.(rawLastUserInput) &&
              !watchdogLeaseMod.isTtlKeepalivePrompt?.(rawLastUserInput)
          );
          const summary = watchdogLeaseMod.lookupConversationSummary
            ? watchdogLeaseMod.lookupConversationSummary(targetConvId, {
                payload,
                transcriptPath,
                allowDefaultDb: allowDefaultSummaryDb,
                checkSubagent: !detectedSubagent && !existingLease?.convTitle,
                allowUntitledCustomAgent: !hasGenuineTurn0HumanInput
              })
            : { title: "", cwd: "", isSubagent: false, parentConversationId: "" };
          resolvedConvTitle = summary.title || existingLease?.convTitle || "";
          if (summary.isSubagent) {
            detectedSubagent = true;
          }
          if (summary.parentConversationId && summary.parentConversationId !== targetConvId) {
            resolvedParentConvId = summary.parentConversationId;
            detectedSubagent = true;
          }
          if (!detectedSubagent && !resolvedConvTitle) {
            if (
              loadedSteps.length > 0 &&
              watchdogLeaseMod.detectSubagentFromTranscriptSteps?.(loadedSteps, {
                isFromStart: txStatSize > 0 && txStatSize <= 131072
              })
            ) {
              detectedSubagent = true;
            } else if (
              transcriptPath &&
              (!existingLease || txStatSize > 131072) &&
              watchdogLeaseMod.detectSubagentFromTranscriptFile?.(transcriptPath)
            ) {
              detectedSubagent = true;
            }
          }
          const payloadCwd = watchdogLeaseMod.extractPayloadWorkspaceRoot
            ? watchdogLeaseMod.extractPayloadWorkspaceRoot(payload)
            : payload.cwd || "";
          resolvedCwd = payloadCwd || summary.cwd || existingLease?.cwd || "";

          if (store && (dbExists || store.db)) {
            const activity = collectSessionSubprojectPaths(store, targetConvId, sessionId);
            subprojectPaths = activity.paths;
            if (!resolvedCwd && activity.worktree) {
              resolvedCwd = activity.worktree;
            }
          }
          if (resolvedCwd && watchdogLeaseMod.formatWorkspaceWindowLabel) {
            const computedWs = watchdogLeaseMod.formatWorkspaceWindowLabel(resolvedCwd, subprojectPaths);
            const sameWs = watchdogLeaseMod.isSameWorkspacePath
              ? watchdogLeaseMod.isSameWorkspacePath(existingLease?.cwd || "", resolvedCwd)
              : existingLease?.cwd === resolvedCwd;
            if (
              existingLease?.workspaceLabel &&
              sameWs &&
              computedWs &&
              existingLease.workspaceLabel.toLowerCase().startsWith(`${computedWs.toLowerCase()}/`)
            ) {
              resolvedWorkspaceLabel = existingLease.workspaceLabel;
            } else {
              resolvedWorkspaceLabel = computedWs || existingLease?.workspaceLabel || "";
            }
          } else if (existingLease?.workspaceLabel) {
            resolvedWorkspaceLabel = existingLease.workspaceLabel;
          }
        } catch {}
      }
    }

    // Claim context receipts (ctx_execute/ctx_index/ctx_batch) & agy-dart_fast savings under unified rootSessionId
    if (idleCandidate && !detectedSubagent && directConvId && directConvId !== "default" &&
        typeof rawLastUserInput === "string" && !watchdogLeaseMod.isTtlKeepalivePrompt(rawLastUserInput)) {
      const prior = loadedSteps.findLast(step => step.type === "USER_INPUT");
      const text = extractStepText(prior?.user_input ?? prior?.content ?? prior?.text).trim();
      const priorInput = (text.match(/<USER_REQUEST>([\s\S]*?)<\/USER_REQUEST>/i)?.[1] ?? text).trim();
      const rawInput = rawLastUserInput.trim();
      // A host may carry the previous prompt into a background turn. A new or ambiguous prompt always wins.
      const carryOver = priorInput ? priorInput === rawInput :
        rawInput.length < 240 && existingLease?.lastUserInput === rawInput;
      if (!rawInput || carryOver) {
        const tokens = diag?.currentContextTokens || 0;
        const usd = tokens * (diag?.inputPricePer1M || 0) / 1e6;
        const activeStore = await ensureStore();
        const action = activeStore.recordIdleWakeupAction(directConvId, effectiveCfg.idleWakeupGuard,
          { cooldownSec: effectiveCfg.idleWakeupSpinCooldownSec, tokens, usd });
        if (action === "block" && effectiveCfg.idleWakeupDesktopNotify) {
          try {
            const { sendDesktopNotification } = await import("../context/lib/watchdog-notify.js");
            sendDesktopNotification({ title: "agy-dart", body: effectiveCfg.uiLang === "zh" ?
              "已拦截后台空闲唤醒" : "Blocked a background idle wake-up", conversationId: directConvId });
          } catch {}
        }
        activeStore.close();
        store = null;
        process.stdout.write(action === "block" ? '{"terminationBehavior":"terminate"}\n' : "{}\n");
        return;
      }
    }
    if (guardOnly && !needsGuardOnlyPostCompact) { store?.close(); process.stdout.write("{}\n"); return; }

    if (!guardOnly && store && (dbExists || store.db) && loadedSteps.length > 0) {
      try {
        const rawRootCandidate =
          sessionId && sessionId !== "default" && sessionId !== targetConvId
            ? sessionId
            : resolvedParentConvId || targetConvId;
        const claimOwner =
          typeof store.resolveRootSessionId === "function"
            ? store.resolveRootSessionId(rawRootCandidate)
            : rawRootCandidate;
        store.claimExecutionReceipts(claimOwner, executionReceiptsFromSteps(loadedSteps));
        const fastClaims = fastToolClaimsFromSteps(loadedSteps);
        if (fastClaims.length > 0 && typeof store.claimFastToolClaims === "function") {
          const isFullTranscript = txStatSize > 0 && txStatSize <= 131072;
          let windowStartIso = "";
          if (!isFullTranscript) {
            let earliestMs = Infinity;
            for (const c of fastClaims) {
              if (Number.isFinite(c.completedAtMs) && c.completedAtMs < earliestMs) {
                earliestMs = c.completedAtMs;
              }
            }
            if (Number.isFinite(earliestMs)) {
              windowStartIso = new Date(earliestMs - 120000).toISOString();
            }
          }
          store.claimFastToolClaims(claimOwner, fastClaims, {
            directConvId: targetConvId,
            windowStartIso,
            isFullTranscript
          });
        }
      } catch {} // A busy database can be retried on the next invocation.
    }

    // Record Sidecar Stall Watchdog / Idle TTL / Watermark execution lease (isolated by direct conversationId)
    const watchdogActive = Boolean(
      !guardOnly &&
        store &&
        effectiveCfg.stallWatchdog &&
        (typeof store.isWatchdogEnabled !== "function" || store.isWatchdogEnabled())
    );
    const desktopStallNotifyActive = Boolean(
      watchdogActive &&
        (effectiveCfg.watchdogDesktopNotify ||
          ((dbExists || store?.db) &&
            typeof store?.isWatchdogDesktopNotifyEnabled === "function" &&
            store.isWatchdogDesktopNotifyEnabled()))
    );
    const ttlNotifyActive = Boolean(
      !guardOnly &&
        (effectiveCfg.ttlDesktopNotify ||
          (store &&
            (dbExists || store.db) &&
            typeof store.isTtlDesktopNotifyEnabled === "function" &&
            store.isTtlDesktopNotifyEnabled()))
    );
    // Migrate any pending empty-tab (`__unbound__`) keepalive setting onto a brand-new Turn-0 primary conversation
    if (
      !guardOnly &&
      store &&
      (dbExists || store.db) &&
      !detectedSubagent &&
      !isMidTurnContinuation &&
      !existingLease &&
      targetConvId &&
      targetConvId !== "default" &&
      typeof store.claimPendingUnboundTtlKeepalive === "function" &&
      !loadedSteps.some((s) => String(s?.type || "").toUpperCase() === "PLANNER_RESPONSE")
    ) {
      try {
        store.claimPendingUnboundTtlKeepalive(targetConvId);
      } catch {}
    }

    let ttlKeepaliveExplicit = false;
    if (!guardOnly && !detectedSubagent) {
      if (cfgSnapshot.sources.ttlKeepalive === "env" && effectiveCfg.ttlKeepalive === false) {
        ttlKeepaliveExplicit = false;
      } else {
        const convKaState =
          (dbExists || store.db) &&
          targetConvId &&
          targetConvId !== "default" &&
          typeof store.getTtlKeepaliveState === "function"
            ? store.getTtlKeepaliveState(targetConvId)
            : null;
        if (convKaState && typeof convKaState.enabled === "boolean") {
          ttlKeepaliveExplicit = convKaState.enabled;
        } else if (convKaState && typeof convKaState.maxCount === "number" && convKaState.maxCount >= 1) {
          ttlKeepaliveExplicit = true;
        } else if (cfgSnapshot.sources.ttlKeepaliveMaxCount === "env") {
          ttlKeepaliveExplicit = Number(effectiveCfg.ttlKeepaliveMaxCount) >= 1;
        } else if (cfgSnapshot.sources.ttlKeepalive === "env") {
          ttlKeepaliveExplicit = Boolean(effectiveCfg.ttlKeepalive);
        } else if (
          (dbExists || store.db) &&
          typeof store.hasExplicitGlobalTtlKeepaliveMaxCount === "function" &&
          store.hasExplicitGlobalTtlKeepaliveMaxCount()
        ) {
          ttlKeepaliveExplicit = store.getGlobalTtlKeepaliveMaxCount() >= 1;
        } else if (
          cfgSnapshot.sources.ttlKeepalive !== "default" ||
          cfgSnapshot.sources.ttlKeepaliveMaxCount !== "default"
        ) {
          ttlKeepaliveExplicit =
            Boolean(effectiveCfg.ttlKeepalive) && Number(effectiveCfg.ttlKeepaliveMaxCount ?? 1) >= 1;
        }
      }
    }
    const watermarkNotifyActive =
      effectiveCfg.watermarkDesktopNotify === true ||
      (effectiveCfg.watermarkDesktopNotify === null && (ttlNotifyActive || desktopStallNotifyActive));

    // Detect auto-keepalive & background subagent/task wakeup vs genuine user turn so real user messages reset keepalive count -> 0/N.
    // Note: `agentapi send-message` and subagent `send_message` inject a SYSTEM_MESSAGE step without clearing/replacing `payload.lastUserInput`
    // (which still holds the PREVIOUS turn's user prompt), so we MUST always scan trailing steps after the last
    // PLANNER_RESPONSE first rather than skipping transcript inspection when `rawLastUserInput` is non-empty.
    let isKeepaliveTurn = false;
    let isBackgroundWakeup = false;
    if (!detectedSubagent && targetConvId && targetConvId !== "default" && watchdogLeaseMod) {
      try {
        const checkKeepalive = watchdogLeaseMod.isTtlKeepalivePrompt;
        const trimmedRawInput = typeof rawLastUserInput === "string" ? rawLastUserInput.trim() : "";
        const matchedDirectKeepalive = Boolean(checkKeepalive && checkKeepalive(trimmedRawInput));
        let matchedKeepaliveInTrailingSteps = false;
        let sawUserStepAfterPlanner = false;
        let sawSystemStepAfterPlanner = false;
        let priorCompletedUserText = "";
        if (loadedSteps.length > 0) {
          // Inspect steps after the last PLANNER_RESPONSE without breaking early so a real USER_INPUT
          // alongside a SYSTEM_MESSAGE keepalive is NEVER misclassified as a pure keepalive turn;
          // also capture the latest pre-PLANNER_RESPONSE USER_INPUT for un-flushed stale-input fallback.
          let passedLastPlanner = false;
          for (let idx = loadedSteps.length - 1; idx >= 0; idx--) {
            const stp = loadedSteps[idx];
            if (!stp || typeof stp !== "object") continue;
            const stType = String(stp.type || "").toUpperCase();
            if (stType === "PLANNER_RESPONSE") {
              passedLastPlanner = true;
              continue;
            }
            if (!passedLastPlanner) {
              if (!matchedDirectKeepalive && (stType === "USER_INPUT" || stType === "SYSTEM_MESSAGE")) {
                const sysObj = stp.systemMessage || stp.system_message;
                const isUiOnlySys = Boolean(
                  sysObj && typeof sysObj === "object" && sysObj.systemMessage === "" && sysObj.metadata?.user_markdown
                );
                if (isUiOnlySys) continue;
                const extracted = String(
                  extractStepText ? extractStepText(stp.user_input ?? stp.content ?? stp.text) : (stp.user_input ?? stp.content ?? "")
                ).trim();
                if (!extracted) continue;
                if (checkKeepalive && checkKeepalive(extracted)) {
                  matchedKeepaliveInTrailingSteps = true;
                } else if (stType === "USER_INPUT") {
                  sawUserStepAfterPlanner = true;
                } else if (stType === "SYSTEM_MESSAGE") {
                  sawSystemStepAfterPlanner = true;
                }
              }
            } else if (stType === "USER_INPUT") {
              const rawPrior = String(
                extractStepText ? extractStepText(stp.user_input ?? stp.content ?? stp.text) : (stp.user_input ?? stp.content ?? "")
              ).trim();
              if (rawPrior && !(checkKeepalive && checkKeepalive(rawPrior))) {
                const reqMatch = rawPrior.match(/<USER_REQUEST>([\s\S]*?)<\/USER_REQUEST>/i);
                priorCompletedUserText = (reqMatch ? reqMatch[1] : rawPrior).trim();
                break;
              }
            }
          }
        }
        const kaState =
          !guardOnly && store && (dbExists || store.db) && typeof store.getTtlKeepaliveState === "function"
            ? store.getTtlKeepaliveState(targetConvId)
            : null;
        const sanitizedRawInput =
          trimmedRawInput && typeof watchdogLeaseMod.sanitizeWatchdogText === "function"
            ? watchdogLeaseMod.sanitizeWatchdogText(rawLastUserInput, 240)
            : trimmedRawInput;
        const sanitizedPriorTxInput =
          priorCompletedUserText && typeof watchdogLeaseMod.sanitizeWatchdogText === "function"
            ? watchdogLeaseMod.sanitizeWatchdogText(priorCompletedUserText, 240)
            : priorCompletedUserText;
        const isStaleCarryOverInput =
          !trimmedRawInput ||
          Boolean(existingLease?.lastUserInput && sanitizedRawInput === existingLease.lastUserInput) ||
          Boolean(!existingLease?.lastUserInput && sanitizedPriorTxInput && sanitizedRawInput === sanitizedPriorTxInput);

        if (matchedDirectKeepalive || (matchedKeepaliveInTrailingSteps && !sawUserStepAfterPlanner)) {
          isKeepaliveTurn = true;
          if (!guardOnly && store && !isMidTurnContinuation && typeof store.setTtlKeepaliveState === "function") {
            const nowAckMs = Date.now();
            const ackDelayMs = kaState?.lastSentTs > 0 ? nowAckMs - kaState.lastSentTs : 0;
            if (
              kaState?.pendingAck &&
              ackDelayMs > 0 &&
              ackDelayMs <= 30_000 &&
              typeof store.recordTtlKeepaliveDeliveryMs === "function"
            ) {
              store.recordTtlKeepaliveDeliveryMs(ackDelayMs);
            }
            if (kaState?.pendingAck || !kaState?.inKeepaliveTurn) {
              store.setTtlKeepaliveState(targetConvId, {
                pendingAck: false,
                inKeepaliveTurn: true,
                updatedTs: nowAckMs
              });
            }
          }
        } else if (
          !isMidTurnContinuation &&
          !sawUserStepAfterPlanner &&
          isStaleCarryOverInput &&
          kaState?.pendingAck &&
          Date.now() - (kaState.lastSentTs || 0) <= 90_000
        ) {
          isKeepaliveTurn = true;
          if (typeof store.setTtlKeepaliveState === "function") {
            const nowAckMs = Date.now();
            const ackDelayMs = kaState.lastSentTs > 0 ? nowAckMs - kaState.lastSentTs : 0;
            if (ackDelayMs > 0 && ackDelayMs <= 30_000 && typeof store.recordTtlKeepaliveDeliveryMs === "function") {
              store.recordTtlKeepaliveDeliveryMs(ackDelayMs);
            }
            store.setTtlKeepaliveState(targetConvId, {
              pendingAck: false,
              inKeepaliveTurn: true,
              updatedTs: nowAckMs
            });
          }
        }

        if (
          !isMidTurnContinuation &&
          !isKeepaliveTurn &&
          !sawUserStepAfterPlanner &&
          isStaleCarryOverInput &&
          (sawSystemStepAfterPlanner || existingLease?.subphase === "stopped_bg_pending")
        ) {
          isBackgroundWakeup = true;
        }

        if (
          !isKeepaliveTurn &&
          !isMidTurnContinuation &&
          isBackgroundWakeup &&
          kaState?.inKeepaliveTurn &&
          typeof store.setTtlKeepaliveState === "function"
        ) {
          store.setTtlKeepaliveState(targetConvId, { inKeepaliveTurn: false, updatedTs: Date.now() });
        } else if (
          !isKeepaliveTurn &&
          !isBackgroundWakeup &&
          !isMidTurnContinuation &&
          kaState &&
          (kaState.usedCount > 0 ||
            kaState.pendingAck ||
            kaState.coldMissTripped ||
            kaState.inKeepaliveTurn ||
            Boolean(kaState.lastDispatchId) ||
            Boolean(kaState.pendingColdCheckId) ||
            kaState.lastIdleAnchorTs > 0 ||
            kaState.lastSentTs > 0 ||
            kaState.lastAttemptTs > 0 ||
            Boolean(kaState.lastError)) &&
          typeof store.resetTtlKeepaliveState === "function"
        ) {
          store.resetTtlKeepaliveState(targetConvId);
        } else if (
          !isKeepaliveTurn &&
          !isMidTurnContinuation &&
          kaState &&
          (typeof kaState.enabled === "boolean" || typeof kaState.maxCount === "number") &&
          Date.now() - (kaState.updatedTs || 0) > 3600_000 &&
          typeof store.setTtlKeepaliveState === "function"
        ) {
          store.setTtlKeepaliveState(targetConvId, { updatedTs: Date.now() });
        }
      } catch {}
    }

    // 2. Immediate `/compact` command detection via lastUserInput (idempotent via initialNumSteps;
    //    skipped on SYSTEM_MESSAGE keepalive / background wakeup turns where `lastUserInput` may still hold a prior `/compact`).
    if (
      !guardOnly &&
      store &&
      !isKeepaliveTurn &&
      !isBackgroundWakeup &&
      typeof rawLastUserInput === "string" &&
      rawLastUserInput.trim() &&
      targetConvId &&
      targetConvId !== "default"
    ) {
      try {
        const cmdKey = `compact_invalidated:cmd:${targetConvId}`;
        if (isSlashCompactText(rawLastUserInput)) {
          if (!isMidTurnContinuation) {
            const cmdText = sliceUtf16Safe(rawLastUserInput.trim(), 128);
            let prevCmd = null;
            const rawPrevCmd = store.getTimedMeta(cmdKey, "");
            if (rawPrevCmd) {
              try {
                prevCmd = JSON.parse(rawPrevCmd);
              } catch {}
            }
            const alreadyStamped = Boolean(
              prevCmd &&
                prevCmd.text === cmdText &&
                (initialNumSteps !== null ? prevCmd.initialNumSteps === initialNumSteps : !isExplicitTurnEntry)
            );
            if (!alreadyStamped) {
              ensureTurnSeqBumped();
              store.invalidateFileReads(targetConvId, null);
              store.setTimedMeta(
                cmdKey,
                JSON.stringify({
                  text: cmdText,
                  initialNumSteps,
                  stepIdx: null,
                  turnSeq: currentTurnSeq,
                  ts: Date.now()
                })
              );
            }
          }
        } else {
          // Non-compact user turn resets cmd stamp so a subsequent `/compact` always triggers cleanly
          if (store.getTimedMeta(cmdKey, "")) {
            store.deleteMeta(cmdKey);
          }
        }
      } catch {}
    }

    const isPendingSlashCompact = Boolean(
      !isKeepaliveTurn &&
        !isBackgroundWakeup &&
        !isMidTurnContinuation &&
        typeof rawLastUserInput === "string" &&
        rawLastUserInput.trim() &&
        isSlashCompactText(rawLastUserInput)
    );

    if (!guardOnly && store && !isKeepaliveTurn) {
      ensureTurnSeqBumped();
      if (
        !isPendingSlashCompact &&
        effectiveCfg.readDedup &&
        Number(effectiveCfg.readDedupMaxDeltaTokens ?? 50000) > 0 &&
        directConvId &&
        directConvId !== "default" &&
        (dbExists || store.db) &&
        postCompactLatestCtxTokens > 0 &&
        typeof store.setConversationContextTokens === "function"
      ) {
        try {
          store.setConversationContextTokens(directConvId, postCompactLatestCtxTokens, {
            backfillMinTurnSeq: Math.max(0, currentTurnSeq - 1)
          });
        } catch {}
      }
    }

    const preInvWorkspaceCwd = resolvedCwd || extractPreInvocationPayloadCwd(payload);
    if (
      !guardOnly &&
      store &&
      !isKeepaliveTurn &&
      preInvWorkspaceCwd &&
      targetConvId &&
      targetConvId !== "default" &&
      typeof store.recordSessionWorkspace === "function"
    ) {
      try {
        store.recordSessionWorkspace(targetConvId, preInvWorkspaceCwd, {
          rootSessionId:
            sessionId && sessionId !== targetConvId
              ? sessionId
              : resolvedParentConvId || sessionId,
          active: true,
          isSubagent: detectedSubagent,
          source: "PreInvocation"
        });
      } catch {}
    }

    if (
      !guardOnly &&
      store &&
      !detectedSubagent &&
      !isKeepaliveTurn &&
      !isBackgroundWakeup &&
      !isMidTurnContinuation &&
      !(transcriptPath && watchdogLeaseMod?.isCliTranscriptPath?.(transcriptPath)) &&
      targetConvId &&
      targetConvId !== "default" &&
      typeof store.recordLastPrimaryTurn === "function"
    ) {
      try {
        store.recordLastPrimaryTurn(targetConvId, {
          source: "PreInvocation",
          cwd: preInvWorkspaceCwd || "",
          title: resolvedConvTitle || ""
        });
      } catch {}
    }

    if (
      !guardOnly &&
      store &&
      (watchdogActive || ttlNotifyActive || ttlKeepaliveExplicit || watermarkNotifyActive || isKeepaliveTurn) &&
      targetConvId &&
      targetConvId !== "default" &&
      watchdogLeaseMod?.recordHookLeaseTransition
    ) {
      try {
        watchdogLeaseMod.recordHookLeaseTransition(store, "PreInvocation", payload, {
          directConvId: targetConvId,
          rootSessionId:
            sessionId && sessionId !== targetConvId
              ? sessionId
              : resolvedParentConvId || sessionId,
          parentConversationId: resolvedParentConvId,
          isSubagent: detectedSubagent,
          isKeepaliveTurn,
          isBackgroundWakeup,
          cwd: resolvedCwd || payload.cwd || "",
          workspaceLabel: resolvedWorkspaceLabel,
          convTitle: resolvedConvTitle,
          modifiedOrReadPaths: subprojectPaths,
          transcriptPath,
          transcriptMtimeMs: txStatMtimeMs,
          transcriptSize: txStatSize,
          contextTokens: diag?.currentContextTokens || 0,
          windowTokens: diag?.modelProfile?.windowTokens || 0,
          warnTokens: diag?.warnTokens || 0,
          criticalTokens: diag?.criticalTokens || 0,
          watermark: diag?.watermark || "",
          compactAdvice: diag?.compactAdvice || "",
          mediaCount: diag?.totalMediaCount || 0,
          model: diag?.currentModel || "",
          cacheTtlSec: diag?.cacheTtlSec || 0,
          ttlSource: diag?.ttlSource || ""
        });
      } catch {}
    }

    // Preserve dual-side desktop watermark reset after /compact even when inline chat banners are disabled
    if (
      !guardOnly &&
      store &&
      diag &&
      diag.watermark === "ok" &&
      targetConvId &&
      targetConvId !== "default" &&
      (dbExists || store.db)
    ) {
      try {
        const wmDesktopKey = `cache_alert:${targetConvId}:wm_desktop`;
        const prevWmDesktop =
          typeof store.getTimedMeta === "function"
            ? store.getTimedMeta(wmDesktopKey, "")
            : store.getMeta(wmDesktopKey, "");
        if (prevWmDesktop) {
          store.deleteMeta(wmDesktopKey);
        }
      } catch {}
    }

    const injectSteps = [];
    let pendingAnchor = null;

    // D5: One-shot post-compact hard-anchor re-injection (independent of cacheWatchInlineAlerts, strictly NO `metadata` key)
    if (
      effectiveCfg.postCompactAutoInject !== false &&
      !detectedSubagent &&
      !isKeepaliveTurn &&
      !isBackgroundWakeup &&
      !isPendingSlashCompact &&
      isValidAnchorInvocation &&
      targetConvId &&
      targetConvId !== "default" &&
      Boolean(compactionEpisodeKey) &&
      (!(store && (dbExists || store.db)) || (!store.isPaused(sessionId) && !store.isPaused(targetConvId)))
    ) {
      try {
        const anchorDedupKey = `compact_anchor_injected:${targetConvId}`;
        const prevInjectedEpisode = store && (dbExists || store.db) ? store.getTimedMeta(anchorDedupKey, "") : "";
        if (prevInjectedEpisode !== compactionEpisodeKey) {
          if (ctxResumeDeliveredAfterCompact || compactionEpisodeStale) {
            if (store && (dbExists || store.db)) pendingAnchor = { key: anchorDedupKey, text: "" };
          } else {
            const [{ recoverSession }, { redactSecrets }, { truncateUtf8Safe }] = await Promise.all([
              import("../context/lib/session-recovery.js"),
              import("../context/lib/security.js"),
              import("../context/lib/stable-json.js")
            ]);
            const inferredRoots = inferBrainRootsFromTranscriptPath(transcriptPath, targetConvId);
            const includeDefaultRoots =
              process.env.AGY_DART_TEST_DISABLE_DEFAULT_BRAIN_ROOTS !== "1" && !process.env.NODE_TEST_CONTEXT;
            // Never fall back to shared `workspace:<hash>` buckets when targetConvId is known (multi-window isolation)
            let cp = null, checkpointSessionId;
            if (
              store &&
              (dbExists || store.db) &&
              typeof store.getSessionCheckpoint === "function" &&
              !/^workspace:/i.test(targetConvId)
            ) {
              const candidateSids = [targetConvId];
              if (sessionId && sessionId !== "default" && !isWorkspaceBucketSession && sessionId !== targetConvId) {
                candidateSids.push(sessionId);
              }
              for (const sid of candidateSids) {
                try {
                  const cand = store.getSessionCheckpoint(sid);
                  if (
                    cand &&
                    ((Array.isArray(cand.modifiedFiles) && cand.modifiedFiles.length > 0) ||
                      (cand.lastTest && (cand.lastTest.ok === false || (Array.isArray(cand.lastTest.unresolvedFailures) && cand.lastTest.unresolvedFailures.length > 0))) ||
                      (cand.lastBuild && (cand.lastBuild.ok === false || (Array.isArray(cand.lastBuild.unresolvedFailures) && cand.lastBuild.unresolvedFailures.length > 0))))
                  ) {
                    cp = cand;
                    checkpointSessionId = sid;
                    break;
                  }
                } catch {}
              }
            }

            const { userConstraints, userConstraintsOmitted, hasUserDecision, openTasks, openTasksOmitted, checkpoint } =
              recoverSession(targetConvId, {
                store, checkpoint: cp, checkpointSessionId, transcriptPath,
                brainRoots: inferredRoots, includeDefaultRoots
              });
            const anchorText = buildPostCompactAnchorText({
              sessionId: targetConvId, userConstraints, userConstraintsOmitted,
              hasUserDecision, openTasks, openTasksOmitted, checkpoint,
              maxBytes: effectiveCfg.postCompactAnchorMaxBytes ?? 1500,
              redactFn: (s) => redactSecrets(s).text,
              truncateUtf8Fn: truncateUtf8Safe
            });
            if (anchorText) {
              pendingAnchor = { key: anchorDedupKey, text: anchorText };
            }
          }
        }
      } catch {}
    }

    // Inherit parent pause state for subagents, while isolating alert suppression keys per direct conversation.
    // Inline `metadata.user_markdown` step emission is gated behind explicit opt-in (`cacheWatchInlineAlerts`)
    // to prevent host-side `proto_utils.go:34` panics on Antigravity builds affected by upstream #1394/#1845.
    const allowInlineCacheAlerts = Boolean(
      !guardOnly &&
        store &&
        !isKeepaliveTurn &&
        effectiveCfg.cacheWatch &&
        effectiveCfg.cacheWatchInlineAlerts &&
        !store.isPaused(sessionId) &&
        !(isSubagentConv && store.isPaused(targetConvId)) &&
        diag
    );

    if (allowInlineCacheAlerts) {
      const uiLang =
        typeof store.getUiLang === "function" ? store.getUiLang() : effectiveCfg.uiLang || "en";
      const alerts = evaluateCacheAlerts(diag, {
        sessionId: targetConvId,
        store,
        invocationNum: payload?.invocationNum ?? payload?.invocation_num ?? null,
        lang: uiLang,
        isBackgroundWakeup,
        thinkingBurnAlert: effectiveCfg.thinkingBurnAlert,
        thinkingBurnMinTokens: effectiveCfg.thinkingBurnMinTokens,
        thinkingBurnMinCostSharePct: effectiveCfg.thinkingBurnMinCostSharePct
      });
      if (alerts.length > 0) {
        const isZhUi = uiLang === "zh";
        const prefixBadge = isZhUi ? "[agy-dart 缓存守卫]" : "[agy-dart KV-Cache Watch]";
        const windowBadge = formatChatWindowBadge(resolvedWorkspaceLabel, resolvedConvTitle, isZhUi);
        const markdown = alerts.map((a) => `> **${prefixBadge}**${windowBadge} ${a}`).join("\n");
        // Zero-prefix-pollution UI-only step: systemMessage is "" so the model receives 0 tokens!
        injectSteps.push({
          systemMessage: {
            systemMessage: "",
            metadata: {
              user_markdown: markdown
            }
          }
        });
      }
    }

    if (pendingAnchor) {
      const activeStore = await ensureStore();
      activeStore.open();
      // Serialize the final check and delivery. The marker stays uncommitted
      // until the bounded stdout frame is written, so interruption before the
      // write leaves the next process free to deliver it.
      activeStore._withWriteTx(() => {
        const previous = activeStore.getTimedMeta(pendingAnchor.key, "");
        if (previous === compactionEpisodeKey) return;
        if (previous && transcriptPath) {
          const current = fs.statSync(transcriptPath);
          const sameFile = (!txStatIno || current.ino === txStatIno) && (!txStatDev || current.dev === txStatDev);
          if (!sameFile || current.size < txStatSize) return;
        }
        activeStore.setTimedMeta(pendingAnchor.key, compactionEpisodeKey);
        if (pendingAnchor.text && !anchorOutputStarted) {
          const step = { systemMessage: { systemMessage: pendingAnchor.text } };
          const frame = Buffer.from(JSON.stringify({ injectSteps: [step] }) + "\n");
          anchorOutputStarted = true;
          for (let offset = 0; offset < frame.length;) {
            const bytes = fs.writeSync(1, frame, offset, frame.length - offset);
            if (!bytes) throw new Error("Anchor stdout write made no progress");
            offset += bytes;
          }
        }
      });
    }
    if (store) {
      store.close();
      store = null;
    }

    if (anchorOutputStarted) return;
    if (injectSteps.length === 0) {
      process.stdout.write("{}\n");
      return;
    }

    process.stdout.write(JSON.stringify({ injectSteps }) + "\n");
  } catch {
    if (store) {
      try {
        store.close();
      } catch {}
    }
    if (!anchorOutputStarted) process.stdout.write("{}\n");
  }
}

const __selfPath = path.resolve(fileURLToPath(import.meta.url));
const isDirectRun = Boolean(process.argv[1] && isSameFilePath(process.argv[1], __selfPath));
if (isDirectRun) {
  main().catch(() => {
    process.stdout.write("{}\n");
  });
}
