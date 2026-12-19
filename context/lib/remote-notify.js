/**
 * agy-dart Watchdog One-Way Remote Push Notifications (zero-dependency Node 22+ native fetch).
 *
 * Supported one-way channels:
 *   - webhook  (Generic HTTPS JSON webhook + optional HMAC-SHA256 signature)
 *   - telegram (Official https://api.telegram.org Bot API sendMessage)
 *   - feishu   (Feishu / Lark Custom Bot webhook + optional official HMAC-SHA256 sign)
 *   - dingtalk (DingTalk Custom Bot webhook + optional official timestamp/HMAC-SHA256 sign)
 *   - bark     (Bark JSON /push API keeping device_key in POST body)
 *   - ntfy     (ntfy JSON root publish supporting full UTF-8 / CJK titles)
 *
 * Security & reliability invariants:
 *   - Strictly one-way alert push (zero inbound command / remote control endpoints).
 *   - Default OFF; strictly metadata-only allowlisted payloads (project + short session title +
 *     alert status enum/counters; NEVER code snippets, chat content, lastUserInput, or secrets).
 *   - Mandatory HTTPS-only + validateFetchTarget(allowPrivate: false) SSRF guard + redirect:'error'.
 *   - Built-in per-(event,conversation) cooldown, 10-minute global burst cap, AbortSignal.timeout,
 *     in-flight cap, and 3-failure exponential-backoff circuit breaker.
 */
import { createHmac } from "node:crypto";
import https from "node:https";
import net from "node:net";
import path from "node:path";
import { getConfigSnapshot, parseRemoteNotifyChannel, parseRemoteNotifyEvents } from "./config.js";
import {
  isBlockedHostname,
  isPrivateOrReservedIp,
  redactSecrets,
  validateFetchTarget
} from "./security.js";
import { truncateUtf8Safe } from "./stable-json.js";
import { formatWorkspaceWindowLabel, sanitizeWatchdogText } from "./watchdog-lease-core.js";

export const REMOTE_NOTIFY_CHANNELS = Object.freeze([
  "webhook",
  "telegram",
  "feishu",
  "dingtalk",
  "bark",
  "ntfy"
]);

export const REMOTE_NOTIFY_EVENTS = Object.freeze([
  "stall",
  "safety_monitor",
  "watermark_critical",
  "keepalive_exhausted"
]);

export const REMOTE_NOTIFY_META_KEY = "remote_notify:config";
export const REMOTE_NOTIFY_DEFAULT_BARK_URL = "https://api.day.app";
export const REMOTE_NOTIFY_DEFAULT_NTFY_URL = "https://ntfy.sh";
export const TELEGRAM_API_ORIGIN = "https://api.telegram.org";

export const DEFAULT_REMOTE_COOLDOWN_SEC = 300;
export const DEFAULT_REMOTE_TIMEOUT_MS = 5000;
export const GLOBAL_BURST_WINDOW_MS = 10 * 60 * 1000;
export const GLOBAL_BURST_MAX = 6;
export const TEST_NOTIFY_COOLDOWN_MS = 5000;
export const CIRCUIT_FAILURE_THRESHOLD = 3;
export const CIRCUIT_BACKOFF_SCHEDULE_MS = Object.freeze([60_000, 300_000, 900_000]);

const TELEGRAM_TOKEN_RE = /^\d{5,16}:[A-Za-z0-9_-]{20,128}$/;
const TELEGRAM_CHAT_ID_RE = /^(?:-?\d{4,20}|@[A-Za-z0-9_]{5,64})$/;
const BARK_KEY_RE = /^[A-Za-z0-9_-]{6,128}$/;
const NTFY_TOPIC_RE = /^[A-Za-z0-9._-]{1,64}$/;
const MAX_URL_LENGTH = 512;
const MAX_TOKEN_LENGTH = 256;
const MAX_TARGET_LENGTH = 128;
const MAX_RESPONSE_BODY_BYTES = 4096;

function clampInt(raw, min, max, fallback) {
  const n = Number(raw);
  if (!Number.isFinite(n)) return fallback;
  return Math.min(max, Math.max(min, Math.floor(n)));
}

function cleanSingleLine(raw, maxBytes = 80) {
  if (typeof raw !== "string") return "";
  const stripped = raw
    .replace(/`{3,}/g, "")
    .replace(/[\r\n\t\x00-\x1f\x7f-\x9f]+/g, " ")
    .replace(/\s{2,}/g, " ")
    .trim();
  if (!stripped) return "";
  const redacted = redactSecrets(stripped, { force: true }).text;
  return truncateUtf8Safe(sanitizeWatchdogText(redacted, maxBytes), maxBytes).trim();
}

function maskUrlPreview(rawUrl) {
  if (typeof rawUrl !== "string" || !rawUrl.trim()) return "";
  try {
    const u = new URL(rawUrl.trim());
    const hasPath = Boolean(u.pathname && u.pathname !== "/");
    const hasQuery = Boolean(u.search);
    if (hasPath || hasQuery) {
      return `${u.origin}/***`;
    }
    return u.origin;
  } catch {
    return "[invalid-url]";
  }
}

function maskTargetPreview(channel, target) {
  if (typeof target !== "string" || !target.trim()) return "";
  const s = target.trim();
  if (channel === "telegram") {
    if (s.length <= 5) return "***";
    return `${s.slice(0, 3)}***${s.slice(-2)}`;
  }
  return s.length > 24 ? `${s.slice(0, 12)}***` : s;
}

function parseStoredRemoteConfig(store) {
  if (!store || typeof store.getMeta !== "function") return null;
  try {
    const raw = store.getMeta(REMOTE_NOTIFY_META_KEY, "");
    if (!raw || typeof raw !== "string") return null;
    const parsed = JSON.parse(raw);
    if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) return null;
    return parsed;
  } catch {
    return null;
  }
}

function isChannelConfigComplete(cfg) {
  const ch = cfg?.channel || "webhook";
  const url = String(cfg?.url || "").trim();
  const token = String(cfg?.token || "").trim();
  const target = String(cfg?.target || "").trim();
  if (ch === "webhook" || ch === "feishu" || ch === "dingtalk") {
    return Boolean(url);
  }
  if (ch === "telegram") {
    return Boolean(token && target);
  }
  if (ch === "bark") {
    return Boolean(token);
  }
  if (ch === "ntfy") {
    return Boolean(target);
  }
  return false;
}

/**
 * Resolve effective remote notification config with provenance:
 *   AGY_DART_REMOTE_NOTIFY* env > SQLite meta override > config.json > defaults (OFF).
 */
export function resolveRemoteNotifyConfig(store = null, options = {}) {
  const snap = options.cfgSnapshot || getConfigSnapshot(options.env ? { env: options.env } : {});
  const vals = options.cfgOverride || snap.values || {};
  const srcs = snap.sources || {};
  const stored = parseStoredRemoteConfig(store);

  const resolveField = (cfgKey, storedKey, fallback) => {
    if (srcs[cfgKey] === "env") {
      return { value: vals[cfgKey], source: "env" };
    }
    if (stored && Object.prototype.hasOwnProperty.call(stored, storedKey) && stored[storedKey] !== undefined) {
      return { value: stored[storedKey], source: "sqlite" };
    }
    if (srcs[cfgKey] === "config" || (options.cfgOverride && vals[cfgKey] !== undefined)) {
      return { value: vals[cfgKey], source: srcs[cfgKey] === "config" ? "config" : "override" };
    }
    return { value: fallback, source: "default" };
  };

  const enabledRec = resolveField("remoteNotifyEnabled", "enabled", false);
  const channelRec = resolveField("remoteNotifyChannel", "channel", "webhook");
  const channel = parseRemoteNotifyChannel(channelRec.value) || "webhook";
  const configChannel = parseRemoteNotifyChannel(vals.remoteNotifyChannel) || "webhook";
  const channelSwitchedFromConfig = channelRec.source === "sqlite" && channel !== configChannel;

  const resolveChannelCredential = (cfgKey, storedKey, fallback) => {
    if (srcs[cfgKey] === "env") {
      return { value: vals[cfgKey], source: "env" };
    }
    if (stored && Object.prototype.hasOwnProperty.call(stored, storedKey) && stored[storedKey] !== undefined) {
      return { value: stored[storedKey], source: "sqlite" };
    }
    if (channelSwitchedFromConfig) {
      return { value: fallback, source: "default" };
    }
    if (srcs[cfgKey] === "config" || (options.cfgOverride && vals[cfgKey] !== undefined)) {
      return { value: vals[cfgKey], source: srcs[cfgKey] === "config" ? "config" : "override" };
    }
    return { value: fallback, source: "default" };
  };

  const urlRec = resolveChannelCredential("remoteNotifyUrl", "url", "");
  const tokenRec = resolveChannelCredential("remoteNotifyToken", "token", "");
  const targetRec = resolveChannelCredential("remoteNotifyTarget", "target", "");
  const eventsRec = resolveField("remoteNotifyEvents", "events", [...REMOTE_NOTIFY_EVENTS]);
  const cooldownRec = resolveField("remoteNotifyCooldownSec", "cooldownSec", DEFAULT_REMOTE_COOLDOWN_SEC);
  const timeoutRec = resolveField("remoteNotifyTimeoutMs", "timeoutMs", DEFAULT_REMOTE_TIMEOUT_MS);

  const events = parseRemoteNotifyEvents(eventsRec.value) ?? [...REMOTE_NOTIFY_EVENTS];
  const enabled = Boolean(enabledRec.value);
  const url = typeof urlRec.value === "string" ? urlRec.value.trim() : "";
  const token = typeof tokenRec.value === "string" ? tokenRec.value.trim() : "";
  const target = typeof targetRec.value === "string" ? targetRec.value.trim() : "";
  const cooldownSec = clampInt(cooldownRec.value, 30, 3600, DEFAULT_REMOTE_COOLDOWN_SEC);
  const timeoutMs = clampInt(timeoutRec.value, 1000, 15000, DEFAULT_REMOTE_TIMEOUT_MS);

  const fieldSources = {
    enabled: enabledRec.source,
    channel: channelRec.source,
    url: urlRec.source,
    token: tokenRec.source,
    target: targetRec.source,
    events: eventsRec.source,
    cooldownSec: cooldownRec.source,
    timeoutMs: timeoutRec.source
  };

  const envLocked = Object.values(fieldSources).includes("env");

  const source = envLocked
    ? "env"
    : Object.values(fieldSources).includes("sqlite")
      ? "sqlite"
      : Object.values(fieldSources).includes("config")
        ? "config"
        : "default";

  const config = {
    enabled,
    channel,
    url,
    token,
    target,
    events,
    cooldownSec,
    timeoutMs,
    source,
    envLocked,
    fieldSources
  };
  config.configured = isChannelConfigComplete(config);
  return config;
}

/**
 * Produce a UI/doctor-safe projection that NEVER leaks raw tokens or secret webhook URLs.
 */
export function maskRemoteNotifyConfigForUi(resolved, circuit = null) {
  const cfg = resolved || resolveRemoteNotifyConfig(null);
  return {
    enabled: Boolean(cfg.enabled),
    channel: cfg.channel || "webhook",
    events: Array.isArray(cfg.events) ? [...cfg.events] : [...REMOTE_NOTIFY_EVENTS],
    cooldownSec: cfg.cooldownSec || DEFAULT_REMOTE_COOLDOWN_SEC,
    timeoutMs: cfg.timeoutMs || DEFAULT_REMOTE_TIMEOUT_MS,
    urlPreview: maskUrlPreview(cfg.url),
    hasUrl: Boolean(cfg.url),
    hasToken: Boolean(cfg.token),
    targetPreview: maskTargetPreview(cfg.channel, cfg.target),
    hasTarget: Boolean(cfg.target),
    configured: Boolean(cfg.configured),
    source: cfg.source || "default",
    envLocked: Boolean(cfg.envLocked),
    ...(circuit ? { circuit } : {})
  };
}

/**
 * Fast synchronous pre-validation for HTTPS URL syntax & literal private/loopback/blocked hostnames.
 */
export function validateHttpsUrlSyntax(rawUrl) {
  if (typeof rawUrl !== "string" || !rawUrl.trim()) {
    return { ok: false, error: "Remote URL is required" };
  }
  const trimmed = rawUrl.trim();
  if (trimmed.length > MAX_URL_LENGTH || /[\x00-\x1f\x7f\s]/.test(trimmed)) {
    return { ok: false, error: "Remote URL contains invalid characters or exceeds length limit" };
  }
  let parsed;
  try {
    parsed = new URL(trimmed);
  } catch {
    return { ok: false, error: "Invalid remote URL syntax" };
  }
  if (parsed.protocol !== "https:") {
    return { ok: false, error: `Blocked non-HTTPS protocol '${parsed.protocol}': only https: is allowed` };
  }
  if (parsed.username || parsed.password) {
    return { ok: false, error: "Blocked URL with embedded userinfo credentials" };
  }
  const rawHost = parsed.hostname || "";
  const bareHost = rawHost.startsWith("[") && rawHost.endsWith("]") ? rawHost.slice(1, -1) : rawHost;
  if (!bareHost) {
    return { ok: false, error: "Invalid remote URL hostname" };
  }
  const ipFamily = net.isIP(bareHost);
  if (ipFamily === 4 || ipFamily === 6) {
    if (isPrivateOrReservedIp(bareHost)) {
      return { ok: false, error: `Blocked SSRF target IP '${bareHost}'` };
    }
  } else if (isBlockedHostname(bareHost)) {
    return { ok: false, error: `Blocked SSRF target hostname '${bareHost}'` };
  }
  return { ok: true, parsed };
}

/**
 * Full async SSRF + HTTPS validation (checks DNS A/AAAA resolution via context/lib/security.js).
 */
export async function validateRemoteNotifyUrl(rawUrl, options = {}) {
  const syn = validateHttpsUrlSyntax(rawUrl);
  if (!syn.ok) {
    throw new Error(syn.error);
  }
  const timeoutMs = clampInt(options.timeoutMs, 500, 15000, DEFAULT_REMOTE_TIMEOUT_MS);
  const res = await validateFetchTarget(syn.parsed.toString(), {
    allowPrivate: false,
    lookupFn: options.lookupFn,
    timeoutMs
  });
  if (res.parsed.protocol !== "https:") {
    throw new Error("Only https: remote notification targets are allowed");
  }
  return res;
}

const SAVE_ALLOWED_KEYS = new Set([
  "action",
  "enabled",
  "channel",
  "url",
  "clearUrl",
  "token",
  "clearToken",
  "target",
  "clearTarget",
  "events",
  "cooldownSec",
  "timeoutMs"
]);

/**
 * Validate and persist user remote notification settings into SQLite `meta`.
 * Blank `token` / `url` inputs preserve previously saved secrets unless `clearToken` / `clearUrl` is true.
 */
export function saveRemoteNotifyConfigToStore(store, data = {}, options = {}) {
  if (!store || typeof store.setMeta !== "function") {
    return { ok: false, status: 500, error: "Runtime store unavailable" };
  }
  if (!data || typeof data !== "object" || Array.isArray(data)) {
    return { ok: false, status: 400, error: "Request body must be a JSON object" };
  }
  for (const key of Object.keys(data)) {
    if (!SAVE_ALLOWED_KEYS.has(key)) {
      return { ok: false, status: 400, error: `Unexpected field '${key}' in request body` };
    }
  }

  const prev = parseStoredRemoteConfig(store) || {};
  const prevEffective = resolveRemoteNotifyConfig(store, options);
  const next = { ...prev };

  if (data.enabled !== undefined) {
    if (typeof data.enabled !== "boolean") {
      return { ok: false, status: 400, error: "Field 'enabled' must be a boolean" };
    }
    next.enabled = data.enabled;
  }

  let channelChanged = false;
  if (data.channel !== undefined) {
    if (typeof data.channel !== "string") {
      return { ok: false, status: 400, error: "Field 'channel' must be a string" };
    }
    const ch = parseRemoteNotifyChannel(data.channel);
    if (!ch) {
      return {
        ok: false,
        status: 400,
        error: `Invalid 'channel': expected one of ${REMOTE_NOTIFY_CHANNELS.join(", ")}`
      };
    }
    if (ch !== prevEffective.channel) {
      channelChanged = true;
      // Clear previous channel's url/token/target so credentials can never leak across channels
      next.url = "";
      next.token = "";
      next.target = "";
    }
    next.channel = ch;
  }
  const effectiveChannel = parseRemoteNotifyChannel(next.channel) || prevEffective.channel || "webhook";
  if (channelChanged && !Object.prototype.hasOwnProperty.call(next, "url")) next.url = "";

  if (data.clearUrl === true) {
    next.url = "";
  } else if (data.url !== undefined) {
    if (typeof data.url !== "string") {
      return { ok: false, status: 400, error: "Field 'url' must be a string" };
    }
    const trimmed = data.url.trim();
    if (trimmed) {
      const check = validateHttpsUrlSyntax(trimmed);
      if (!check.ok) {
        return { ok: false, status: 400, error: check.error };
      }
      next.url = trimmed;
    }
  }

  if (data.clearToken === true) {
    next.token = "";
  } else if (data.token !== undefined) {
    if (typeof data.token !== "string") {
      return { ok: false, status: 400, error: "Field 'token' must be a string" };
    }
    const trimmed = data.token.trim();
    if (trimmed) {
      if (trimmed.length > MAX_TOKEN_LENGTH || /[\x00-\x1f\x7f]/.test(trimmed)) {
        return { ok: false, status: 400, error: "Field 'token' contains invalid characters or exceeds limit" };
      }
      if (effectiveChannel === "telegram" && !TELEGRAM_TOKEN_RE.test(trimmed)) {
        return { ok: false, status: 400, error: "Invalid Telegram bot token format" };
      }
      if (effectiveChannel === "bark" && !BARK_KEY_RE.test(trimmed)) {
        return { ok: false, status: 400, error: "Invalid Bark device key format" };
      }
      next.token = trimmed;
    }
  }

  if (data.clearTarget === true) {
    next.target = "";
  } else if (data.target !== undefined) {
    if (typeof data.target !== "string") {
      return { ok: false, status: 400, error: "Field 'target' must be a string" };
    }
    const trimmed = data.target.trim();
    if (trimmed) {
      if (trimmed.length > MAX_TARGET_LENGTH || /[\x00-\x1f\x7f]/.test(trimmed)) {
        return { ok: false, status: 400, error: "Field 'target' contains invalid characters or exceeds limit" };
      }
      if (effectiveChannel === "telegram" && !TELEGRAM_CHAT_ID_RE.test(trimmed)) {
        return { ok: false, status: 400, error: "Invalid Telegram chat_id format" };
      }
      if (effectiveChannel === "ntfy" && !NTFY_TOPIC_RE.test(trimmed)) {
        return { ok: false, status: 400, error: "Invalid ntfy topic format (expected A-Z, 0-9, ., _, -)" };
      }
      next.target = trimmed;
    }
  }

  if (data.events !== undefined) {
    if (!Array.isArray(data.events)) {
      return { ok: false, status: 400, error: "Field 'events' must be an array of event names" };
    }
    const parsedEvents = parseRemoteNotifyEvents(data.events);
    if (!parsedEvents || parsedEvents.length !== data.events.length) {
      return {
        ok: false,
        status: 400,
        error: `Invalid 'events': expected subset of ${REMOTE_NOTIFY_EVENTS.join(", ")}`
      };
    }
    next.events = parsedEvents;
  }

  if (data.cooldownSec !== undefined) {
    const n = Number(data.cooldownSec);
    if (!Number.isInteger(n) || n < 30 || n > 3600) {
      return { ok: false, status: 400, error: "Field 'cooldownSec' must be an integer between 30 and 3600" };
    }
    next.cooldownSec = n;
  }

  if (data.timeoutMs !== undefined) {
    const n = Number(data.timeoutMs);
    if (!Number.isInteger(n) || n < 1000 || n > 15000) {
      return { ok: false, status: 400, error: "Field 'timeoutMs' must be an integer between 1000 and 15000" };
    }
    next.timeoutMs = n;
  }

  store.setMeta(REMOTE_NOTIFY_META_KEY, JSON.stringify(next));
  const resolved = resolveRemoteNotifyConfig(store, options);
  return {
    ok: true,
    config: resolved,
    masked: maskRemoteNotifyConfigForUi(resolved)
  };
}

function extractSafeProjectName({ workspaceLabel = "", cwd = "" } = {}) {
  const rawWs =
    (typeof workspaceLabel === "string" && workspaceLabel.trim()) ||
    (typeof cwd === "string" && cwd.trim() ? formatWorkspaceWindowLabel(cwd) : "");
  if (!rawWs) return "workspace";
  const normalized = rawWs.replace(/\\/g, "/");
  const leaf = normalized.includes("/") ? normalized.split("/").filter(Boolean).slice(-2).join("/") : normalized;
  return cleanSingleLine(leaf || path.basename(cwd || "") || "workspace", 48) || "workspace";
}

function extractSafeSessionTitle({ convTitle = "", conversationId = "" } = {}) {
  const cleanTitle = cleanSingleLine(convTitle, 48);
  if (cleanTitle) return cleanTitle;
  const safeId = cleanSingleLine(String(conversationId || "").replace(/[^A-Za-z0-9_-]/g, ""), 8);
  return safeId ? `#${safeId.slice(0, 4)}` : "session";
}

/**
 * Build a strictly metadata-only remote push payload (allowlist only: project + short session title +
 * fixed alert status enum & numeric counters). NEVER includes code snippets, chat text, prompts, or secrets.
 */
export function buildSanitizedRemoteAlertPayload({
  eventType = "stall",
  severity = "warn",
  workspaceLabel = "",
  cwd = "",
  convTitle = "",
  conversationId = "",
  metrics = {},
  uiLang = "en",
  nowMs = Date.now()
} = {}) {
  const isZh = uiLang === "zh";
  const safeEvent =
    eventType === "test" || REMOTE_NOTIFY_EVENTS.includes(eventType) ? eventType : "stall";
  const safeSeverity = severity === "critical" || severity === "info" ? severity : "warn";
  const project = extractSafeProjectName({ workspaceLabel, cwd });
  const sessionTitle = extractSafeSessionTitle({ convTitle, conversationId });
  const m = metrics && typeof metrics === "object" ? metrics : {};

  let title = "";
  let statusText = "";

  if (safeEvent === "test") {
    title = isZh ? `agy-dart [${project}] 测试通知` : `agy-dart [${project}] Test Alert`;
    statusText = isZh
      ? "单向远程推送通道连通正常（仅元数据摘要模式）。"
      : "One-way remote alert channel verified (metadata-only mode).";
  } else if (safeEvent === "stall") {
    const silentSec = Math.max(0, Math.floor(Number(m.silentSec || 0)));
    const phase = cleanSingleLine(String(m.phase || "ACTIVE").replace(/[^A-Za-z0-9_]/g, ""), 24) || "ACTIVE";
    const causeId = cleanSingleLine(String(m.causeId || "silent_timeout").replace(/[^A-Za-z0-9_-]/g, ""), 32);
    title = isZh ? `agy-dart [${project}] 会话疑似卡死` : `agy-dart [${project}] Session Stalled`;
    statusText = isZh
      ? `状态: 卡死超时（无响应 ${silentSec}s · ${phase}${causeId ? ` / ${causeId}` : ""}）`
      : `Status: Stalled (silent ${silentSec}s · ${phase}${causeId ? ` / ${causeId}` : ""})`;
  } else if (safeEvent === "safety_monitor") {
    const st = cleanSingleLine(String(m.status || "alert").replace(/[^A-Za-z0-9_-]/g, ""), 32);
    const heavy = Math.max(0, Math.floor(Number(m.heavyReviewCount || 0)));
    const burst5m = Math.max(0, Math.floor(Number(m.recentHeavyBurst5m || 0)));
    const winH = Math.max(1, Math.floor(Number(m.windowHours || 5)));
    title = isZh ? `agy-dart [${project}] 后台安检/429告警` : `agy-dart [${project}] Safety/429 Alert`;
    statusText =
      st === "429_avalanche"
        ? isZh
          ? `状态: 后台安检触发 429 限流（近 ${winH}h 重审 ${heavy} 次）`
          : `Status: Safety monitor HTTP 429 avalanche (${heavy} heavy reviews in ${winH}h)`
        : isZh
          ? `状态: 后台安检高频偷烧（近 5m ${burst5m} 次 · 近 ${winH}h 共 ${heavy} 次）`
          : `Status: Heavy safety burst (${burst5m} in 5m, ${heavy} in ${winH}h)`;
  } else if (safeEvent === "watermark_critical") {
    const ctxK = Math.max(0, Math.round(Number(m.contextTokens || 0) / 1000));
    const winTok = Math.max(0, Number(m.windowTokens || 0));
    const pct = winTok > 0 ? Math.min(100, Math.round((Number(m.contextTokens || 0) / winTok) * 100)) : 0;
    const winLabel = winTok > 0 ? `/${Math.round(winTok / 1000)}k (${pct}%)` : "";
    title = isZh ? `agy-dart [${project}] 上下文临近上限` : `agy-dart [${project}] Context Near Limit`;
    statusText = isZh
      ? `状态: 上下文水位告警（${ctxK}k${winLabel}），建议阶段收尾后 /compact`
      : `Status: Context critical (${ctxK}k${winLabel}); recommend /compact at milestone`;
  } else if (safeEvent === "keepalive_exhausted") {
    const used = Math.max(0, Math.floor(Number(m.usedCount || 0)));
    const max = Math.max(1, Math.floor(Number(m.maxCount || 1)));
    const remSec = Math.max(0, Math.floor(Number(m.remSec || 0)));
    const ctxTokens = Math.max(0, Math.floor(Number(m.contextTokens || 0)));
    const ctxK = ctxTokens >= 1000 ? Math.round(ctxTokens / 1000) : 0;
    const compactTail =
      ctxTokens >= 100_000
        ? isZh
          ? `（${ctxK}k），建议过期前 /compact`
          : ` (${ctxK}k); /compact before expiry`
        : "";
    title = isZh ? `agy-dart [${project}] 自动续温已耗尽` : `agy-dart [${project}] Auto-Keepalive Exhausted`;
    statusText = isZh
      ? `状态: 自动续温已达上限（${used}/${max}），热缓存约 ${remSec}s 后过期${compactTail}`
      : `Status: Auto-keepalive exhausted (${used}/${max}), warm cache expires in ~${remSec}s${compactTail}`;
  }

  const finalTitle = cleanSingleLine(title, 80);
  const summary = cleanSingleLine(
    isZh ? `会话: ${sessionTitle} · ${statusText}` : `Session: ${sessionTitle} · ${statusText}`,
    220
  );
  const text = cleanSingleLine(`${finalTitle} | ${summary}`, 300);

  return {
    source: "agy-dart",
    event: safeEvent,
    severity: safeSeverity,
    project,
    sessionTitle,
    title: finalTitle,
    summary,
    text,
    lang: isZh ? "zh" : "en",
    timestamp: new Date(Number.isFinite(Number(nowMs)) ? Number(nowMs) : Date.now()).toISOString()
  };
}

/**
 * Build an outbound HTTPS request specification for the chosen channel.
 */
export function buildChannelRequest(channel, config, payload, { nowMs = Date.now() } = {}) {
  const ch = parseRemoteNotifyChannel(channel || config?.channel) || "webhook";
  const urlRaw = String(config?.url || "").trim();
  const token = String(config?.token || "").trim();
  const target = String(config?.target || "").trim();
  const baseHeaders = {
    "Content-Type": "application/json; charset=utf-8",
    "User-Agent": "agy-dart-notify/1.0"
  };

  if (ch === "webhook") {
    if (!urlRaw) throw new Error("Webhook URL is required");
    const body = JSON.stringify({
      source: payload.source,
      event: payload.event,
      severity: payload.severity,
      project: payload.project,
      sessionTitle: payload.sessionTitle,
      title: payload.title,
      summary: payload.summary,
      timestamp: payload.timestamp
    });
    const headers = { ...baseHeaders };
    if (token) {
      const tsSec = String(Math.floor(nowMs / 1000));
      const sig = createHmac("sha256", token).update(`${tsSec}.${body}`).digest("hex");
      headers["X-Agy-Dart-Timestamp"] = tsSec;
      headers["X-Agy-Dart-Signature"] = `sha256=${sig}`;
    }
    return { channel: ch, url: urlRaw, method: "POST", headers, body };
  }

  if (ch === "telegram") {
    if (!TELEGRAM_TOKEN_RE.test(token)) throw new Error("Valid Telegram bot token is required");
    if (!TELEGRAM_CHAT_ID_RE.test(target)) throw new Error("Valid Telegram chat_id is required");
    const url = `${TELEGRAM_API_ORIGIN}/bot${token}/sendMessage`;
    const body = JSON.stringify({
      chat_id: target,
      text: payload.text,
      disable_web_page_preview: true
    });
    return { channel: ch, url, method: "POST", headers: baseHeaders, body };
  }

  if (ch === "feishu") {
    if (!urlRaw) throw new Error("Feishu webhook URL is required");
    const bodyObj = {
      msg_type: "text",
      content: { text: payload.text }
    };
    if (token) {
      const tsSec = String(Math.floor(nowMs / 1000));
      const sign = createHmac("sha256", `${tsSec}\n${token}`).update("").digest("base64");
      bodyObj.timestamp = tsSec;
      bodyObj.sign = sign;
    }
    return { channel: ch, url: urlRaw, method: "POST", headers: baseHeaders, body: JSON.stringify(bodyObj) };
  }

  if (ch === "dingtalk") {
    if (!urlRaw) throw new Error("DingTalk webhook URL is required");
    const parsed = new URL(urlRaw);
    if (token) {
      const tsMs = String(Math.floor(nowMs));
      const sign = createHmac("sha256", token).update(`${tsMs}\n${token}`).digest("base64");
      parsed.searchParams.set("timestamp", tsMs);
      parsed.searchParams.set("sign", sign);
    }
    const body = JSON.stringify({
      msgtype: "text",
      text: { content: payload.text }
    });
    return { channel: ch, url: parsed.toString(), method: "POST", headers: baseHeaders, body };
  }

  if (ch === "bark") {
    if (!BARK_KEY_RE.test(token)) throw new Error("Valid Bark device_key is required");
    const serverUrl = urlRaw || REMOTE_NOTIFY_DEFAULT_BARK_URL;
    const parsed = new URL(serverUrl);
    const basePath = (parsed.pathname || "").replace(/\/+$/, "");
    const baseUrl = `${parsed.origin}${basePath}`;
    const endpoint = /\/push$/i.test(basePath) ? baseUrl : `${baseUrl}/push`;
    const body = JSON.stringify({
      device_key: token,
      title: payload.title,
      body: payload.summary,
      group: "agy-dart",
      level: payload.severity === "critical" ? "timeSensitive" : "active"
    });
    return { channel: ch, url: endpoint, method: "POST", headers: baseHeaders, body };
  }

  if (ch === "ntfy") {
    if (!NTFY_TOPIC_RE.test(target)) throw new Error("Valid ntfy topic is required");
    const serverUrl = urlRaw || REMOTE_NOTIFY_DEFAULT_NTFY_URL;
    const parsed = new URL(serverUrl);
    const basePath = (parsed.pathname || "").replace(/\/+$/, "");
    const endpoint = `${parsed.origin}${basePath}`;
    const headers = { ...baseHeaders };
    if (token) {
      headers.Authorization = `Bearer ${token}`;
    }
    // Use ntfy JSON publish root so UTF-8 / CJK titles never violate HTTP header ISO-8859-1 limits
    const body = JSON.stringify({
      topic: target,
      title: payload.title,
      message: payload.summary,
      priority: payload.severity === "critical" ? 4 : 3,
      tags: ["warning"]
    });
    return { channel: ch, url: endpoint, method: "POST", headers, body };
  }

  throw new Error(`Unsupported remote notification channel '${ch}'`);
}

function maskUrlForError(rawUrl) {
  try {
    const u = new URL(rawUrl);
    return `${u.protocol}//${u.host}/***`;
  } catch {
    return "[REDACTED_URL]";
  }
}

function sanitizeRemoteError(err) {
  const raw = err instanceof Error ? err.message : String(err || "request_failed");
  const urlCleaned = raw.replace(/https?:\/\/[^\s'"]+/gi, (u) => maskUrlForError(u));
  const botMasked = urlCleaned.replace(/\/bot\d+:[A-Za-z0-9_-]+/gi, "/bot[REDACTED]");
  return cleanSingleLine(botMasked, 140) || "request_failed";
}

function isDnsOrNetworkLookupError(err) {
  const msg = String(err?.message || "");
  const code = String(err?.code || "");
  return (
    /DNS lookup (failed|timed out)/i.test(msg) ||
    code === "ENOTFOUND" ||
    code === "EAI_AGAIN" ||
    code === "ETIMEDOUT" ||
    code === "ECONNREFUSED" ||
    code === "ENETUNREACH"
  );
}

function validateChannelResponseBody(channel, statusCode, bodyText) {
  if (!bodyText || typeof bodyText !== "string") return { ok: true };
  const trimmed = bodyText.trim();
  if (!trimmed.startsWith("{")) return { ok: true };
  let parsed;
  try {
    parsed = JSON.parse(trimmed);
  } catch {
    return { ok: true };
  }
  if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) return { ok: true };

  if (channel === "feishu") {
    const code = typeof parsed.code === "number" ? parsed.code : null;
    const status = typeof parsed.StatusCode === "number" ? parsed.StatusCode : null;
    if ((code !== null && code !== 0) || (status !== null && status !== 0)) {
      const errCode = code !== null && code !== 0 ? code : status;
      const errDetail = sanitizeRemoteError(parsed.msg || parsed.StatusMessage || "rejected");
      return { ok: false, error: `Feishu error (${errCode}): ${errDetail}` };
    }
  } else if (channel === "dingtalk") {
    if (typeof parsed.errcode === "number" && parsed.errcode !== 0) {
      const errDetail = sanitizeRemoteError(parsed.errmsg || "rejected");
      return { ok: false, error: `DingTalk error (${parsed.errcode}): ${errDetail}` };
    }
  } else if (channel === "telegram") {
    if (parsed.ok === false) {
      const errCode = parsed.error_code ?? statusCode;
      const errDetail = sanitizeRemoteError(parsed.description || "rejected");
      return { ok: false, error: `Telegram error (${errCode}): ${errDetail}` };
    }
  } else if (channel === "bark") {
    if (typeof parsed.code === "number" && parsed.code !== 200) {
      const errDetail = sanitizeRemoteError(parsed.message || "rejected");
      return { ok: false, error: `Bark error (${parsed.code}): ${errDetail}` };
    }
  }
  return { ok: true };
}

async function readBoundedFetchText(response, maxBytes = MAX_RESPONSE_BODY_BYTES) {
  if (!response) return "";
  try {
    if (response.body && typeof response.body.getReader === "function") {
      const reader = response.body.getReader();
      const chunks = [];
      let total = 0;
      try {
        while (total < maxBytes) {
          const { done, value } = await reader.read();
          if (done) break;
          if (!value) continue;
          const buf = Buffer.from(value.buffer, value.byteOffset, value.byteLength);
          const remaining = maxBytes - total;
          if (buf.length > remaining) {
            chunks.push(buf.subarray(0, remaining));
            total += remaining;
            break;
          }
          chunks.push(buf);
          total += buf.length;
        }
      } finally {
        try {
          await reader.cancel();
        } catch {}
      }
      return Buffer.concat(chunks).toString("utf8");
    }
    if (typeof response.text === "function") {
      const txt = await response.text();
      return typeof txt === "string" ? truncateUtf8Safe(txt, maxBytes) : "";
    }
    await response?.body?.cancel?.();
  } catch {}
  return "";
}

/**
 * DNS-pinned zero-dependency HTTPS transport eliminating DNS-rebinding TOCTOU between
 * validateFetchTarget() and outbound socket connection.
 */
function sendPinnedHttpsRequest(validatedTarget, reqSpec, { timeoutMs = DEFAULT_REMOTE_TIMEOUT_MS } = {}) {
  const { parsed, pinned, pinnedRecords } = validatedTarget;
  const validated = Array.isArray(pinnedRecords) && pinnedRecords.length > 0 ? pinnedRecords : [pinned];
  const pinnedLookup = (_hostname, lookupOpts, cb) => {
    const callback = typeof lookupOpts === "function" ? lookupOpts : cb;
    const wantAll = typeof lookupOpts === "object" && lookupOpts && lookupOpts.all;
    const reqFamily = typeof lookupOpts === "object" && lookupOpts ? lookupOpts.family : 0;
    const filtered =
      reqFamily === 4 || reqFamily === 6 ? validated.filter((r) => r.family === reqFamily) : validated;
    const chosen = filtered.length > 0 ? filtered : validated;
    if (wantAll) {
      callback(
        null,
        chosen.map((r) => ({ address: r.address, family: r.family }))
      );
    } else {
      callback(null, chosen[0].address, chosen[0].family);
    }
  };

  const bodyBuf = Buffer.from(String(reqSpec.body || ""), "utf8");
  return new Promise((resolve, reject) => {
    let settled = false;
    let req = null;
    const finishResolve = (val) => {
      if (settled) return;
      settled = true;
      clearTimeout(timer);
      resolve(val);
    };
    const finishReject = (err) => {
      if (settled) return;
      settled = true;
      clearTimeout(timer);
      reject(err);
    };

    const timer = setTimeout(() => {
      const err = new Error(`Request timed out (${timeoutMs}ms)`);
      err.name = "TimeoutError";
      finishReject(err);
      if (req) req.destroy();
    }, timeoutMs);
    timer.unref?.();

    req = https.request(
      {
        protocol: "https:",
        hostname: parsed.hostname,
        port: parsed.port ? Number(parsed.port) : 443,
        path: `${parsed.pathname}${parsed.search}`,
        method: reqSpec.method || "POST",
        servername: parsed.hostname,
        lookup: pinnedLookup,
        timeout: timeoutMs,
        headers: {
          ...reqSpec.headers,
          "Content-Length": String(bodyBuf.length)
        }
      },
      (res) => {
        const statusCode = Number(res.statusCode || 0);
        if (statusCode >= 300 && statusCode < 400) {
          res.destroy();
          req.destroy();
          finishReject(new Error(`Blocked HTTP ${statusCode} redirect`));
          return;
        }
        const chunks = [];
        let received = 0;
        res.on("data", (chunk) => {
          if (received >= MAX_RESPONSE_BODY_BYTES) return;
          const buf = Buffer.isBuffer(chunk) ? chunk : Buffer.from(chunk);
          const rem = MAX_RESPONSE_BODY_BYTES - received;
          if (buf.length > rem) {
            chunks.push(buf.subarray(0, rem));
            received += rem;
            finishResolve({
              ok: statusCode >= 200 && statusCode < 300,
              status: statusCode,
              bodyText: Buffer.concat(chunks).toString("utf8")
            });
            res.destroy();
          } else {
            chunks.push(buf);
            received += buf.length;
          }
        });
        res.on("end", () => {
          finishResolve({
            ok: statusCode >= 200 && statusCode < 300,
            status: statusCode,
            bodyText: Buffer.concat(chunks).toString("utf8")
          });
        });
        res.on("close", () => {
          if (!settled && received >= MAX_RESPONSE_BODY_BYTES) {
            finishResolve({
              ok: statusCode >= 200 && statusCode < 300,
              status: statusCode,
              bodyText: Buffer.concat(chunks).toString("utf8")
            });
          }
        });
        res.on("error", (err) => finishReject(err));
      }
    );

    req.on("timeout", () => {
      const err = new Error(`Request timed out (${timeoutMs}ms)`);
      err.name = "TimeoutError";
      finishReject(err);
      req.destroy();
    });
    req.on("error", (err) => finishReject(err));
    req.end(bodyBuf);
  });
}

/**
 * Stateful rate-limited, circuit-breaking remote push dispatcher with DNS-pinned HTTPS transport.
 */
export class RemoteAlertDispatcher {
  constructor(options = {}) {
    this._hasCustomFetch = typeof options.fetchFn === "function";
    this.fetchFn = this._hasCustomFetch ? options.fetchFn : null;
    this.lookupFn = typeof options.lookupFn === "function" ? options.lookupFn : undefined;
    this.nowFn = typeof options.nowFn === "function" ? options.nowFn : Date.now;
    this.maxInFlight = clampInt(options.maxInFlight, 1, 8, 2);

    this._cooldowns = new Map();
    this._pendingEvents = new Set();
    this._burstTs = [];
    this._inFlight = 0;
    this._halfOpenProbeInFlight = false;
    this._lastTestTs = 0;

    this._consecutiveFailures = 0;
    this._circuitOpenUntilTs = 0;
    this._lastError = "";
    this._lastSuccessTs = 0;
    this.sentCount = 0;
    this.droppedCount = 0;
    this.failureCount = 0;
  }

  getCircuitStatus(nowMs = this.nowFn()) {
    let state = "closed";
    if (this._circuitOpenUntilTs > 0) {
      state = nowMs < this._circuitOpenUntilTs ? "open" : "half_open";
    }
    return {
      state,
      consecutiveFailures: this._consecutiveFailures,
      openUntilTs: this._circuitOpenUntilTs,
      retryInSec: state === "open" ? Math.max(1, Math.ceil((this._circuitOpenUntilTs - nowMs) / 1000)) : 0,
      lastError: this._lastError,
      lastSuccessTs: this._lastSuccessTs,
      sentCount: this.sentCount,
      droppedCount: this.droppedCount,
      failureCount: this.failureCount
    };
  }

  canSendNow(alertInput = {}, resolvedCfg = null, nowMs = this.nowFn()) {
    if (!resolvedCfg || !resolvedCfg.enabled || !resolvedCfg.configured) return false;
    const evType = alertInput.eventType || "stall";
    if (!Array.isArray(resolvedCfg.events) || !resolvedCfg.events.includes(evType)) return false;
    if (this._circuitOpenUntilTs > 0 && nowMs < this._circuitOpenUntilTs) return false;
    if (this._circuitOpenUntilTs > 0 && nowMs >= this._circuitOpenUntilTs && this._halfOpenProbeInFlight) return false;
    const cooldownMs = Math.max(30, Number(resolvedCfg.cooldownSec) || DEFAULT_REMOTE_COOLDOWN_SEC) * 1000;
    const convKey = String(alertInput.conversationId || "global").slice(0, 64);
    const cdKey = `${evType}:${convKey}`;
    if (this._isEventCoolingDown(cdKey, nowMs, cooldownMs)) return false;
    const recentBurst = this._burstTs.filter((ts) => nowMs - ts < GLOBAL_BURST_WINDOW_MS);
    if (recentBurst.length >= GLOBAL_BURST_MAX) return false;
    if (this._inFlight >= this.maxInFlight) return false;
    return true;
  }

  resetCircuit() {
    this._consecutiveFailures = 0;
    this._circuitOpenUntilTs = 0;
    this._halfOpenProbeInFlight = false;
    this._lastError = "";
  }

  _isEventCoolingDown(key, nowMs, cooldownMs) {
    const lastSent = this._cooldowns.get(key);
    return this._pendingEvents.has(key) || (lastSent !== undefined && nowMs - lastSent < cooldownMs);
  }

  _recordFailure(errMsg, nowMs) {
    this.failureCount += 1;
    this._consecutiveFailures += 1;
    this._lastError = errMsg;
    if (this._consecutiveFailures >= CIRCUIT_FAILURE_THRESHOLD) {
      const idx = Math.min(
        CIRCUIT_BACKOFF_SCHEDULE_MS.length - 1,
        this._consecutiveFailures - CIRCUIT_FAILURE_THRESHOLD
      );
      this._circuitOpenUntilTs = nowMs + CIRCUIT_BACKOFF_SCHEDULE_MS[idx];
    }
  }

  _recordSuccess(nowMs) {
    this.sentCount += 1;
    this._consecutiveFailures = 0;
    this._circuitOpenUntilTs = 0;
    this._lastError = "";
    this._lastSuccessTs = nowMs;
  }

  async send(alertInput = {}, options = {}) {
    const hasExplicitNow = Number.isFinite(Number(options.nowMs));
    const nowMs = hasExplicitNow ? Math.floor(Number(options.nowMs)) : this.nowFn();
    const resolveFinishNow = () => (hasExplicitNow ? nowMs : this.nowFn());
    const isTest = options.isTest === true || alertInput.eventType === "test";
    const resolvedCfg =
      options.config ||
      resolveRemoteNotifyConfig(options.store || null, {
        ...(options.cfgSnapshot ? { cfgSnapshot: options.cfgSnapshot } : {}),
        ...(options.cfgOverride ? { cfgOverride: options.cfgOverride } : {}),
        ...(options.env ? { env: options.env } : {})
      });

    if (!isTest) {
      if (!resolvedCfg.enabled) {
        return { ok: false, skipped: true, reason: "disabled" };
      }
      const evType = alertInput.eventType || "stall";
      if (!Array.isArray(resolvedCfg.events) || !resolvedCfg.events.includes(evType)) {
        return { ok: false, skipped: true, reason: "event_unsubscribed" };
      }
    }

    if (!resolvedCfg.configured) {
      return { ok: false, skipped: !isTest, reason: "not_configured", error: "Remote notification channel is incomplete" };
    }

    const convKey = String(alertInput.conversationId || "global").slice(0, 64);
    const cdKey = `${alertInput.eventType || "stall"}:${convKey}`;
    const cooldownMs = Math.max(30, Number(resolvedCfg.cooldownSec) || DEFAULT_REMOTE_COOLDOWN_SEC) * 1000;

    let isHalfOpenProbe = false;
    if (isTest) {
      if (this._lastTestTs > 0 && nowMs - this._lastTestTs < TEST_NOTIFY_COOLDOWN_MS && options.bypassTestCooldown !== true) {
        const waitSec = Math.max(1, Math.ceil((TEST_NOTIFY_COOLDOWN_MS - (nowMs - this._lastTestTs)) / 1000));
        return {
          ok: false,
          skipped: true,
          reason: "test_cooldown",
          error: `Please wait ${waitSec}s before sending another test notification`
        };
      }
    } else {
      // Circuit breaker check (including half-open single-probe guard)
      if (this._circuitOpenUntilTs > 0 && nowMs < this._circuitOpenUntilTs) {
        this.droppedCount += 1;
        return { ok: false, skipped: true, reason: "circuit_open", circuit: this.getCircuitStatus(nowMs) };
      }
      if (this._circuitOpenUntilTs > 0 && nowMs >= this._circuitOpenUntilTs) {
        if (this._halfOpenProbeInFlight) {
          this.droppedCount += 1;
          return { ok: false, skipped: true, reason: "circuit_half_open_busy", circuit: this.getCircuitStatus(nowMs) };
        }
        isHalfOpenProbe = true;
      }

      // Per-(eventType, conversationId) cooldown check (do not reserve before request/SSRF validation)
      if (this._isEventCoolingDown(cdKey, nowMs, cooldownMs)) {
        this.droppedCount += 1;
        return { ok: false, skipped: true, reason: "cooldown" };
      }

      // Global burst cap check (max 6 alerts / 10m)
      this._burstTs = this._burstTs.filter((ts) => nowMs - ts < GLOBAL_BURST_WINDOW_MS);
      if (this._burstTs.length >= GLOBAL_BURST_MAX) {
        this.droppedCount += 1;
        return { ok: false, skipped: true, reason: "burst_limit" };
      }

      // Concurrency cap
      if (this._inFlight >= this.maxInFlight) {
        this.droppedCount += 1;
        return { ok: false, skipped: true, reason: "in_flight_cap" };
      }
    }

    const payload = buildSanitizedRemoteAlertPayload({
      eventType: isTest ? "test" : alertInput.eventType,
      severity: alertInput.severity,
      workspaceLabel: alertInput.workspaceLabel,
      cwd: alertInput.cwd,
      convTitle: alertInput.convTitle,
      conversationId: alertInput.conversationId,
      metrics: alertInput.metrics,
      uiLang: alertInput.uiLang,
      nowMs
    });

    let reqSpec;
    try {
      reqSpec = buildChannelRequest(resolvedCfg.channel, resolvedCfg, payload, { nowMs });
    } catch (err) {
      const msg = sanitizeRemoteError(err);
      return { ok: false, channel: resolvedCfg.channel, reason: "invalid_config", error: msg };
    }

    if (isHalfOpenProbe) {
      this._halfOpenProbeInFlight = true;
    }

    const timeoutMs = clampInt(resolvedCfg.timeoutMs, 1000, 15000, DEFAULT_REMOTE_TIMEOUT_MS);
    let validatedTarget;
    try {
      validatedTarget = await validateRemoteNotifyUrl(reqSpec.url, {
        lookupFn: options.lookupFn || this.lookupFn,
        timeoutMs
      });
    } catch (err) {
      if (isHalfOpenProbe) this._halfOpenProbeInFlight = false;
      const msg = sanitizeRemoteError(err);
      if (isDnsOrNetworkLookupError(err)) {
        const doneTs = resolveFinishNow();
        this._recordFailure(msg, doneTs);
        return {
          ok: false,
          channel: reqSpec.channel,
          reason: "dns_error",
          error: msg,
          circuit: this.getCircuitStatus(doneTs)
        };
      }
      return { ok: false, channel: reqSpec.channel, reason: "ssrf_or_protocol_blocked", error: msg };
    }

    // Re-check and reserve rate-limit quotas AFTER config & SSRF/DNS validation succeeded
    if (isTest) {
      this._lastTestTs = nowMs;
    } else {
      if (this._isEventCoolingDown(cdKey, nowMs, cooldownMs)) {
        if (isHalfOpenProbe) this._halfOpenProbeInFlight = false;
        this.droppedCount += 1;
        return { ok: false, skipped: true, reason: "cooldown" };
      }
      this._burstTs = this._burstTs.filter((ts) => nowMs - ts < GLOBAL_BURST_WINDOW_MS);
      if (this._burstTs.length >= GLOBAL_BURST_MAX) {
        if (isHalfOpenProbe) this._halfOpenProbeInFlight = false;
        this.droppedCount += 1;
        return { ok: false, skipped: true, reason: "burst_limit" };
      }
      if (this._inFlight >= this.maxInFlight) {
        if (isHalfOpenProbe) this._halfOpenProbeInFlight = false;
        this.droppedCount += 1;
        return { ok: false, skipped: true, reason: "in_flight_cap" };
      }
      this._pendingEvents.add(cdKey);
      this._burstTs.push(nowMs);
    }

    const startMs = Date.now();
    this._inFlight += 1;
    try {
      const injectedFetch = typeof options.fetchFn === "function" ? options.fetchFn : this.fetchFn;
      let statusCode = 0;
      let httpOk = false;
      let bodyText = "";
      if (typeof injectedFetch === "function") {
        const response = await injectedFetch(reqSpec.url, {
          method: reqSpec.method,
          headers: reqSpec.headers,
          body: reqSpec.body,
          redirect: "error",
          signal: AbortSignal.timeout(timeoutMs)
        });
        statusCode = Number(response?.status || 0);
        httpOk = Boolean(response?.ok || (statusCode >= 200 && statusCode < 300));
        bodyText = await readBoundedFetchText(response, MAX_RESPONSE_BODY_BYTES);
      } else {
        const pinnedRes = await sendPinnedHttpsRequest(validatedTarget, reqSpec, { timeoutMs });
        statusCode = pinnedRes.status;
        httpOk = pinnedRes.ok;
        bodyText = pinnedRes.bodyText;
      }

      const latencyMs = Math.max(0, Date.now() - startMs);
      const doneTs = resolveFinishNow();
      if (httpOk) {
        const appCheck = validateChannelResponseBody(reqSpec.channel, statusCode, bodyText);
        if (!appCheck.ok) {
          this._recordFailure(appCheck.error, doneTs);
          return {
            ok: false,
            channel: reqSpec.channel,
            statusCode,
            latencyMs,
            reason: "channel_error",
            error: appCheck.error,
            circuit: this.getCircuitStatus(doneTs)
          };
        }
        if (!isTest) {
          this._cooldowns.delete(cdKey);
          this._cooldowns.set(cdKey, doneTs);
          if (this._cooldowns.size > 128) this._cooldowns.delete(this._cooldowns.keys().next().value);
        }
        this._recordSuccess(doneTs);
        return {
          ok: true,
          channel: reqSpec.channel,
          statusCode,
          latencyMs,
          circuit: this.getCircuitStatus(doneTs)
        };
      }
      const errMsg = `HTTP ${statusCode || "error"}`;
      this._recordFailure(errMsg, doneTs);
      return {
        ok: false,
        channel: reqSpec.channel,
        statusCode,
        latencyMs,
        reason: "http_error",
        error: errMsg,
        circuit: this.getCircuitStatus(doneTs)
      };
    } catch (err) {
      const latencyMs = Math.max(0, Date.now() - startMs);
      const doneTs = resolveFinishNow();
      const isTimeout = err?.name === "TimeoutError" || err?.name === "AbortError" || /timed out/i.test(String(err?.message || ""));
      const errMsg = isTimeout ? `Request timed out (${timeoutMs}ms)` : sanitizeRemoteError(err);
      this._recordFailure(errMsg, doneTs);
      return {
        ok: false,
        channel: reqSpec.channel,
        latencyMs,
        reason: isTimeout ? "timeout" : "network_error",
        error: errMsg,
        circuit: this.getCircuitStatus(doneTs)
      };
    } finally {
      if (!isTest) this._pendingEvents.delete(cdKey);
      this._inFlight = Math.max(0, this._inFlight - 1);
      if (isHalfOpenProbe) {
        this._halfOpenProbeInFlight = false;
      }
    }
  }
}

export function createRemoteAlertDispatcher(options = {}) {
  return new RemoteAlertDispatcher(options);
}

export async function sendRemoteNotification(alertInput = {}, options = {}) {
  const dispatcher = options.dispatcher || createRemoteAlertDispatcher(options);
  return dispatcher.send(alertInput, options);
}
