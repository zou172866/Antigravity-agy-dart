/**
 * agy-dart Cache-Friendly Session Handoff Brief Generator
 * Clean-room zero-dependency ESM implementation inspired by
 * lennartschoch/opencode-cache-compact & the-cybersapien/claude-cache.
 *
 * Produces a strictly byte-bounded, UTF-8/CJK-safe Markdown handoff brief
 * capturing workspace git state, structured session checkpoint, recent FTS5
 * source handles, live KV-cache snapshot, and a post-compaction resume cue.
 */
import { spawnSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import {
  extractStepText,
  findPreferredTranscriptForConversation,
  isSafeConversationId,
  isSubagentStep,
  readTranscriptHeadTailFixed,
  resolveConversationBrainDir,
  resolveConversationOwnedFile
} from "./cache-analyzer.js";
import { isSecretRedactionEnabled, redactSecrets } from "./security.js";
import { truncateUtf8Safe } from "./stable-json.js";
import { isHeadlessWorkerPrompt, isTtlKeepalivePrompt } from "./watchdog-lease.js";
export { truncateUtf8Safe };
import { isFailureAnchorLine } from "./failure-anchors.js";
import {
  inferWorkspaceFromStore,
  isExistingDirectory,
  isSafeWorkspaceDir,
  isUncPath,
  isUnsafeBroadRoot
} from "./workspace-infer.js";
export { inferWorkspaceFromStore, isSafeWorkspaceDir };

const DEFAULT_MAX_BYTES = 5800;
const GIT_TIMEOUT_MS = 500;
const GIT_TOTAL_BUDGET_MS = 1200;
const MAX_DIFF_STAT_LINES = 16;
const MAX_DIFF_STAT_BYTES = 1200;
const MAX_UNTRACKED_ITEMS = 10;
const MAX_UNTRACKED_BYTES = 400;
const MAX_RECENT_COMMITS = 3;
const MAX_RECENT_COMMITS_BYTES = 320;
const MAX_INITIAL_USER_BYTES = 280;
const MAX_RECENT_USER_BYTES = 220;
const MAX_USER_CONSTRAINTS = 3;
const MAX_USER_CONSTRAINT_ITEM_BYTES = 140;
const MAX_USER_CONSTRAINT_TOTAL_BYTES = 320;
const MAX_RECOVERY_LINE_BYTES = 256 * 1024;
const TASK_MD_MAX_READ_BYTES = 24 * 1024;
const MAX_TASK_ITEMS = 8;
const MAX_TASK_ITEM_BYTES = 140;
const MAX_FAILURE_EXCERPT_LINES = 5;
const MAX_FAILURE_EXCERPT_BYTES = 500;
const NEXT_STEP_LINE = "Call ctx_resume({}) after /compact or paste this brief into a fresh session.";

const RESERVED_CONVERSATION_IDS = new Set([
  "",
  "default",
  "all",
  "lifetime",
  "app",
  "__unbound__",
  "unknown",
  "none",
  "null",
  "undefined"
]);
const SUBAGENT_MSG_WRAPPER_RE =
  /\[Message\]\s+timestamp=\S+\s+sender=[0-9a-f-]{8,}|<original_task>|<subagent_reminder>|\brunning as a subagent,\s*invoked by a caller agent\b/i;
const CONTROL_COMMAND_RE =
  /^\/(?:compact|clear|reset|help|status|model|exit|quit|new|undo|redo|branch|effort|resume|stop|cancel|continue|keepalive|grill-me|plan|goal|boost|run-workflow|swarm|browser|generative_ui)(?:\s|$)/i;
const BARE_SLASH_CMD_RE = /^\/[a-z][a-z0-9_-]*$/i;
const CONSTRAINT_PROHIBITION_ZH_RE =
  /(?:不要动|不要(?!紧)|(?<![特分区识级类性告个差辨判甄鉴离永临送辞作])别(?![人的处家样名称字号墅针致扭具开离])|禁止|严禁|切勿|不得(?!不)|不可(?![思或避用])|保留原)/;
const CONSTRAINT_PROHIBITION_EN_RE =
  /\b(?:must\s+not|mustn't|(?:do\s+not|don't)(?!\s+(?:know|think|see|remember|understand|worry|mind|care|believe|mean)\b)|never|forbid(?:s|ding)?|prohibit(?:s|ed|ing)?|without\s+modifying|keep\s+\S+(?:\s+\S+){0,4}\s+untouched)\b/i;
const CONSTRAINT_OBJECT_CLUE_RE =
  /`[^`\r\n]{1,120}`|(?<![A-Za-z0-9_.-])(?:\.{0,2}[\\/]|[A-Za-z0-9_.-]+[\\/])[A-Za-z0-9_./\\-]*|(?<![A-Za-z0-9_.-])\.[a-z][a-z0-9_.-]{1,32}\b|(?<![A-Za-z0-9_-])[A-Za-z0-9_-]{1,64}\.(?:js|mjs|cjs|ts|tsx|jsx|json|jsonc|md|yml|yaml|toml|ini|env|sql|py|go|rs|java|sh|ps1|css|html|xml|lock|prod|cfg|conf|txt|log)\b|\b(?:git|push|force[\s-]?push|rebase|reset|checkout|branch|main|master|delete|rm|drop|truncate|prod|production|secret|secrets|token|tokens|key|keys|password|credential|credentials|api|schema|migration|migrations|database|db|table|test|tests|config|env|lockfile|public|interface|contract|hook|hooks|rule|rules|budget|default|defaults|path|file|dir|directory|folder|repo)\b|(?:分支|推送|强推|删除|删库|生产|线上|密钥|凭据|密码|接口|表结构|迁移|数据库|测试|配置|环境变量|锁文件|目录|文件|源码|默认值|预算|规则|公共|路径)/i;
const ASCII_WORD_CHAR_RE = /[A-Za-z0-9_]/;
const QUOTE_CLOSE_MAP = new Map([
  ["「", { close: "」", bit: 1 }],
  ["『", { close: "』", bit: 2 }],
  ["“", { close: "”", bit: 4 }],
  ['"', { close: '"', bit: 8 }],
  ["`", { close: "`", bit: 16 }],
  ["'", { close: "'", bit: 32 }],
  ["‘", { close: "’", bit: 64 }]
]);
const PURE_QUESTION_END_RE = /[?？]\s*["'”’」』）)\]]*$/;
const CONSTRAINT_LIST_ITEM_RE =
  /^(?:[-*+•▪◦]\s+|\d{1,2}[.)]\s+|(?:\d{1,2}、|[（(]\d{1,2}[）)]|[①-⑩])\s*)(.+)$/;
const CONSTRAINT_LIST_HEADER_ZH_RE =
  /(?:硬性?约束|约束条件|约束|硬性?规则|规则|红线|底线|禁止事项|不可违背)/;
const CONSTRAINT_LIST_HEADER_EN_RE =
  /\b(?:hard\s+)?(?:constraints?|rules?|invariants?|guardrails?|red\s+lines?|non-negotiables?)\b/i;
const CONSTRAINT_LIST_HEADER_ERROR_GUARD_RE =
  /(?:报错|错误日志|异常堆栈|error\s+log|stack\s*trace)/i;
const CONSTRAINT_LIST_HEADER_NEGATION_GUARD_RE =
  /(?:不是|并非|不算|不属于|没有|无|取消|撤销|解除|移除|删掉|删除)(?:以下|这些|任何)?(?:硬性?)?(?:约束|规则|红线|底线)|\b(?:no|not|without|cancel(?:led|ed)?|remove(?:d)?|drop(?:ped)?|lift(?:ed)?|clear(?:ed)?)\s+(?:(?:the|these|following|any)\s+){0,2}(?:hard\s+)?(?:constraints?|rules?|invariants?|guardrails?|red\s+lines?|non-negotiables?)\b/i;
const EMPTY_CONSTRAINT_SHELL_RE =
  /^(?:无|暂无|没有|空|待定|待补充|略|none|n\/a|na|tbd|todo|null|nil|-+|\.{2,}|_{2,}|\[[\sxX]?\]|[:：]+)?$/i;
const EMPTY_KEY_VALUE_SHELL_RE =
  /^[^:：]{1,32}[:：]\s*(?:无|暂无|没有|空|待定|待补充|none|n\/a|na|tbd|todo|null|nil|-+)?$/i;
const MEANINGFUL_CONSTRAINT_CHAR_RE = /[A-Za-z0-9\u3400-\u9fff]/;
const BRAIN_ARTIFACT_NAMES = Object.freeze(["task.md", "implementation_plan.md", "walkthrough.md"]);

function formatBytesCompact(bytes) {
  const b = Number(bytes || 0);
  if (!Number.isFinite(b) || b <= 0) return "0 B";
  if (b < 1024) return `${Math.round(b)} B`;
  if (b < 1024 * 1024) return `${(b / 1024).toFixed(1)} KB`;
  return `${(b / (1024 * 1024)).toFixed(2)} MB`;
}

function formatTokensK(tokens) {
  const n = Number(tokens || 0);
  if (!Number.isFinite(n) || n <= 0) return "0";
  if (n < 1000) return String(Math.round(n));
  return `${Math.round(n / 1000)}k`;
}

function toFiniteNumber(val) {
  if (val === null || val === undefined || typeof val === "boolean") return null;
  if (typeof val === "string" && val.trim() === "") return null;
  const n = Number(val);
  return Number.isFinite(n) ? n : null;
}

function formatUsdCompact(val) {
  const n = toFiniteNumber(val);
  if (n === null) return null;
  if (n === 0) return "$0.00";
  const abs = Math.abs(n);
  const sign = n < 0 ? "-" : "";
  if (abs < 0.01) return `${sign}$${abs.toFixed(4)}`;
  return `${sign}$${abs.toFixed(2)}`;
}

function formatDurationCompact(sec) {
  const s = Math.max(0, Math.round(Number(sec || 0)));
  if (s < 60) return `${s}s`;
  if (s >= 3600) {
    const h = Math.floor(s / 3600);
    const m = Math.floor((s % 3600) / 60);
    return m > 0 ? `${h}h ${m}m` : `${h}h`;
  }
  const m = Math.floor(s / 60);
  const r = s % 60;
  return r > 0 ? `${m}m ${r}s` : `${m}m`;
}

function sanitizeInline(val, maxBytes = 240) {
  if (val === null || val === undefined) return "";
  let s = String(val);
  if (typeof s.toWellFormed === "function") {
    s = s.toWellFormed();
  }
  const flat = s.replace(/[\r\n\t]+/g, " ").replace(/\s{2,}/g, " ").trim();
  return Buffer.byteLength(flat, "utf8") > maxBytes ? `${truncateUtf8Safe(flat, Math.max(8, maxBytes - 3))}...` : flat;
}

function flattenPreRedacted(val, maxBytes = 240) {
  if (val === null || val === undefined) return "";
  let s = String(val);
  if (typeof s.toWellFormed === "function") {
    s = s.toWellFormed();
  }
  const flat = s
    .replace(/[\r\n\t\x00-\x1f\x7f-\x9f]+/g, " ")
    .replace(/\s{2,}/g, " ")
    .trim();
  if (!flat) return "";
  if (Buffer.byteLength(flat, "utf8") <= maxBytes) return flat;
  const suffix = maxBytes >= 16 ? "..." : "";
  const bodyCap = Math.max(0, maxBytes - Buffer.byteLength(suffix, "utf8"));
  return `${truncateUtf8Safe(flat, bodyCap)}${suffix}`;
}

function redactAndFlatten(val, maxBytes = 240) {
  if (val === null || val === undefined) return "";
  let s = String(val);
  if (typeof s.toWellFormed === "function") {
    s = s.toWellFormed();
  }
  const normalized = s.replace(/[\x00-\x1f\x7f-\x9f]+/g, " ");
  const redacted = redactSecrets(normalized).text;
  return flattenPreRedacted(redacted, maxBytes);
}

function wrapInlineCode(text) {
  const s = String(text ?? "");
  const runs = s.match(/`+/g) || [];
  const maxRun = runs.reduce((m, r) => Math.max(m, r.length), 0);
  const delim = "`".repeat(maxRun + 1);
  const needsPad = s.startsWith("`") || s.endsWith("`") || (s.startsWith(" ") && s.endsWith(" ") && s.trim().length > 0);
  return needsPad ? `${delim} ${s} ${delim}` : `${delim}${s}${delim}`;
}

/**
 * Wrap multiline content in a dynamically sized backtick fence that cannot be broken by
 * any backtick sequence occurring inside the content.
 */
export function wrapSafeFence(content, lang = "text") {
  const normalized = String(content ?? "").replace(/\r\n/g, "\n").replace(/\r/g, "\n");
  const runs = normalized.match(/`+/g) || [];
  const maxRun = runs.reduce((m, r) => Math.max(m, r.length), 0);
  const fence = "`".repeat(Math.max(3, maxRun + 1));
  return `${fence}${lang}\n${normalized}\n${fence}`;
}

function stepFenceState(openFence, rawLine) {
  // Strip optional blockquote prefixes and up to 3 leading spaces
  const stripped = rawLine.replace(/^(?:\s{0,3}>\s?)*\s{0,3}/, "");
  if (!openFence) {
    const m = stripped.match(/^(`{3,}|~{3,})(.*)$/);
    if (m) {
      const ch = m[1][0];
      const len = m[1].length;
      const info = m[2] || "";
      // In CommonMark, backtick fence info strings cannot contain backticks
      if (ch === "`" && info.includes("`")) {
        return { open: null, isFenceBoundary: false };
      }
      return { open: { char: ch, len }, isFenceBoundary: true };
    }
    return { open: null, isFenceBoundary: false };
  }
  const ch = openFence.char;
  let run = 0;
  while (run < stripped.length && stripped[run] === ch) run += 1;
  if (run >= openFence.len && stripped.slice(run).trim() === "") {
    return { open: null, isFenceBoundary: true };
  }
  return { open: openFence, isFenceBoundary: false };
}

function detectOpenFence(markdown) {
  if (!markdown || typeof markdown !== "string") return null;
  const lines = markdown.replace(/\r\n/g, "\n").split("\n");
  let open = null;
  for (const rawLine of lines) {
    open = stepFenceState(open, rawLine).open;
  }
  return open;
}

/** Returns true if Markdown contains an unclosed backtick or tilde fenced code block. */
export function hasUnclosedFence(markdown) {
  return detectOpenFence(markdown) !== null;
}

function ensureClosedFencesWithinBudget(markdown, budget) {
  let out = markdown;
  if (Buffer.byteLength(out, "utf8") > budget) {
    out = truncateUtf8Safe(out, budget);
  }
  for (let pass = 0; pass < 6; pass += 1) {
    const open = detectOpenFence(out);
    if (!open) return out;
    const closeFence = `\n${open.char.repeat(open.len)}`;
    const closeBytes = Buffer.byteLength(closeFence, "utf8");
    if (budget <= closeBytes) {
      const lines = out.split("\n");
      while (lines.length > 0 && detectOpenFence(lines.join("\n")) !== null) {
        lines.pop();
      }
      return truncateUtf8Safe(lines.join("\n"), budget);
    }
    if (Buffer.byteLength(out, "utf8") + closeBytes <= budget) {
      return `${out}${closeFence}`;
    }
    const nextTrimmed = truncateUtf8Safe(out, budget - closeBytes);
    const nextOpen = detectOpenFence(nextTrimmed);
    if (!nextOpen) return nextTrimmed;
    const nextClose = `\n${nextOpen.char.repeat(nextOpen.len)}`;
    const nextCloseBytes = Buffer.byteLength(nextClose, "utf8");
    if (Buffer.byteLength(nextTrimmed, "utf8") + nextCloseBytes <= budget) {
      return `${nextTrimmed}${nextClose}`;
    }
    if (nextTrimmed === out) break;
    out = nextTrimmed;
  }
  // Fallback: drop trailing lines until no fence remains open
  const lines = out.split("\n");
  while (lines.length > 0 && detectOpenFence(lines.join("\n")) !== null) {
    lines.pop();
  }
  return truncateUtf8Safe(lines.join("\n"), budget);
}

function isReservedOrAggregateId(id) {
  if (typeof id !== "string") return true;
  return RESERVED_CONVERSATION_IDS.has(id.trim().toLowerCase());
}

function isConfirmedSpecificId(id) {
  if (typeof id !== "string") return false;
  const trimmed = id.trim();
  return Boolean(trimmed && !isReservedOrAggregateId(trimmed) && isSafeConversationId(trimmed));
}

const SAFE_GIT_BASE_ARGS = Object.freeze([
  "--no-optional-locks",
  "-c",
  "core.fsmonitor=false",
  "-c",
  "core.hooksPath=",
  "-c",
  "diff.external=",
  "-c",
  "gpg.program=false",
  "-c",
  "gpg.openpgp.program=false",
  "-c",
  "gpg.ssh.program=false",
  "-c",
  "gpg.x509.program=false"
]);

function createGitDeadline(totalMs = GIT_TOTAL_BUDGET_MS, monoNsFn = process.hrtime.bigint) {
  const budgetMs = Number.isFinite(Number(totalMs)) && Number(totalMs) >= 0 ? Math.floor(Number(totalMs)) : GIT_TOTAL_BUDGET_MS;
  const startNs = monoNsFn();
  const deadlineNs = startNs + BigInt(budgetMs) * 1_000_000n;
  return {
    budgetMs,
    remainingMs() {
      const diffNs = deadlineNs - monoNsFn();
      if (diffNs <= 0n) return 0;
      return Math.floor(Number(diffNs) / 1_000_000);
    },
    isExpired() {
      return monoNsFn() > deadlineNs;
    },
    elapsedMs() {
      const diffNs = monoNsFn() - startNs;
      return diffNs > 0n ? Math.floor(Number(diffNs) / 1_000_000) : 0;
    }
  };
}

const GIT_LOCALE_ENV_KEYS = new Set(["LC_ALL", "LANG", "LANGUAGE", "LC_MESSAGES"]);
const GIT_REPO_OVERRIDE_ENV_KEYS = new Set([
  "GIT_DIR",
  "GIT_WORK_TREE",
  "GIT_INDEX_FILE",
  "GIT_COMMON_DIR",
  "GIT_OBJECT_DIRECTORY",
  "GIT_ALTERNATE_OBJECT_DIRECTORIES",
  "GIT_SUPER_PREFIX",
  "GIT_PREFIX",
  "GIT_NAMESPACE",
  "GIT_IMPLICIT_WORK_TREE",
  "GIT_CEILING_DIRECTORIES",
  "GIT_DISCOVERY_ACROSS_FILESYSTEM",
  "GIT_QUARANTINE_PATH",
  "GIT_SHALLOW_FILE",
  "GIT_GRAFT_FILE",
  "GIT_REPLACE_REF_BASE",
  "GIT_NO_REPLACE_OBJECTS",
  "GIT_CONFIG",
  "GIT_CONFIG_PARAMETERS",
  "GIT_CONFIG_COUNT",
  "GIT_EXTERNAL_DIFF",
  "GIT_LITERAL_PATHSPECS",
  "GIT_GLOB_PATHSPECS",
  "GIT_NOGLOB_PATHSPECS",
  "GIT_ICASE_PATHSPECS"
]);
const GIT_CONFIG_INDEXED_ENV_RE = /^GIT_CONFIG_(?:KEY|VALUE)_\d+$/;

export function buildGitReadOnlyEnv(baseEnv = process.env) {
  const env = {};
  for (const [key, val] of Object.entries(baseEnv || {})) {
    if (val === undefined) continue;
    const upper = key.toUpperCase();
    if (
      GIT_LOCALE_ENV_KEYS.has(upper) ||
      GIT_REPO_OVERRIDE_ENV_KEYS.has(upper) ||
      GIT_CONFIG_INDEXED_ENV_RE.test(upper)
    ) {
      continue;
    }
    env[key] = val;
  }
  env.LC_ALL = "C";
  env.LANG = "C";
  env.LANGUAGE = "C";
  return Object.freeze(env);
}

function runGitReadOnly(args, workDir, { deadline = null, gitExecFn = null } = {}) {
  let timeoutMs = GIT_TIMEOUT_MS;
  if (deadline) {
    const rem = deadline.remainingMs();
    if (rem <= 0) {
      return { ok: false, timedOut: true, stdout: "", stderr: "git budget exhausted" };
    }
    timeoutMs = Math.min(GIT_TIMEOUT_MS, rem);
  }
  try {
    const fullArgs = [...SAFE_GIT_BASE_ARGS, ...args];
    const res =
      typeof gitExecFn === "function"
        ? gitExecFn(fullArgs, { cwd: workDir, timeout: timeoutMs })
        : spawnSync("git", fullArgs, {
            cwd: workDir,
            encoding: "utf8",
            timeout: timeoutMs,
            windowsHide: true,
            maxBuffer: 1024 * 1024,
            env: buildGitReadOnlyEnv(process.env)
          });
    const expired = Boolean(deadline && deadline.isExpired());
    const timedOut = Boolean(
      res?.timedOut ||
        res?.error?.code === "ETIMEDOUT" ||
        res?.signal === "SIGTERM" ||
        res?.signal === "SIGKILL" ||
        expired
    );
    if (timedOut) {
      return {
        ok: false,
        timedOut: true,
        stdout: "",
        stderr: String(res?.stderr || res?.error?.message || (expired ? "git budget exhausted" : ""))
      };
    }
    if (!res || res.error || res.status !== 0) {
      return {
        ok: false,
        timedOut: false,
        stdout: "",
        stderr: String(res?.stderr || res?.error?.message || "")
      };
    }
    return { ok: true, timedOut: false, stdout: String(res.stdout || ""), stderr: String(res.stderr || "") };
  } catch {
    return { ok: false, timedOut: Boolean(deadline && deadline.isExpired()), stdout: "", stderr: "" };
  }
}

function boundDiffStat(rawStat) {
  if (!rawStat || typeof rawStat !== "string") return "";
  const lines = rawStat
    .replace(/\r\n/g, "\n")
    .split("\n")
    .map((l) => l.trimEnd())
    .filter((l) => l.trim().length > 0);
  if (lines.length === 0) return "";

  const joined = lines.join("\n");
  if (lines.length <= MAX_DIFF_STAT_LINES && Buffer.byteLength(joined, "utf8") <= MAX_DIFF_STAT_BYTES) return joined;

  const total = lines.pop();
  for (let count = Math.min(lines.length - 1, MAX_DIFF_STAT_LINES - 2); count >= 0; count--) {
    const notice = `... (+${lines.length - count} more file(s))`;
    const excerpt = [...lines.slice(0, count), notice, total].join("\n");
    if (Buffer.byteLength(excerpt, "utf8") <= MAX_DIFF_STAT_BYTES) return excerpt;
  }
  return truncateUtf8Safe(total, MAX_DIFF_STAT_BYTES);
}

const VALID_PORCELAIN_STATUS_CODES = new Set([" ", "M", "T", "A", "D", "R", "C", "U", "?", "!"]);
const VISIBLE_PATH_CHAR_RE = /[^\s\x00-\x1f\x7f-\x9f]/;

function defaultFormatUntrackedPath(entryPath) {
  return redactAndFlatten(entryPath.replace(/\\/g, "/"), 160);
}

export function parseStatusPorcelainBZ(stdout, { formatUntrackedPath } = {}) {
  const result = {
    hasBranchHeader: false,
    isComplete: false,
    branch: "",
    isUnborn: false,
    isDetached: false,
    hasTrackedChanges: false,
    hasStagedChanges: false,
    dirtyEntryCount: 0,
    untracked: [],
    untrackedTotalCount: 0
  };
  if (!stdout || typeof stdout !== "string") return result;

  const formatPath =
    typeof formatUntrackedPath === "function" ? formatUntrackedPath : defaultFormatUntrackedPath;
  const endsWithNul = stdout.endsWith("\0");
  const tokens = stdout.split("\0");
  const tokenCount = endsWithNul ? tokens.length - 1 : tokens.length;
  const items = [];
  let usedBytes = 0;
  let itemsBudgetFull = false;
  let untrackedTotalCount = 0;
  let hasMalformedRecord = false;
  for (let i = 0; i < tokenCount; i++) {
    const tok = tokens[i];
    if (!tok) {
      hasMalformedRecord = true;
      continue;
    }
    if (i === 0 && tok.startsWith("## ")) {
      result.hasBranchHeader = true;
      const header = tok.slice(3).trim();
      if (/^HEAD\s+\(no branch\)$/i.test(header)) {
        result.isDetached = true;
      } else {
        const unbornMatch = header.match(/^(?:No commits yet on|Initial commit on)\s+(\S+)$/i);
        if (unbornMatch) {
          result.isUnborn = true;
          result.branch = unbornMatch[1];
        } else {
          const beforeRemote = header.split("...")[0].trim();
          result.branch = beforeRemote.split(/\s+/)[0] || "";
        }
      }
      continue;
    }
    if (tok.length < 4) {
      hasMalformedRecord = true;
      continue;
    }
    const x = tok[0];
    const y = tok[1];
    const sep = tok[2];
    const invalidSpecialPair =
      ((x === "?" || y === "?") && !(x === "?" && y === "?")) ||
      ((x === "!" || y === "!") && !(x === "!" && y === "!"));
    if (
      sep !== " " ||
      !VALID_PORCELAIN_STATUS_CODES.has(x) ||
      !VALID_PORCELAIN_STATUS_CODES.has(y) ||
      (x === " " && y === " ") ||
      invalidSpecialPair
    ) {
      hasMalformedRecord = true;
      continue;
    }
    const entryPath = tok.slice(3);
    if (x === "?" && y === "?") {
      result.dirtyEntryCount += 1;
      if (!VISIBLE_PATH_CHAR_RE.test(entryPath)) {
        continue;
      }
      if (!itemsBudgetFull && items.length < MAX_UNTRACKED_ITEMS) {
        const cleaned = formatPath(entryPath);
        if (cleaned) {
          untrackedTotalCount += 1;
          const itemBytes = Buffer.byteLength(cleaned, "utf8") + (items.length > 0 ? 2 : 0);
          if (usedBytes + itemBytes > MAX_UNTRACKED_BYTES) {
            if (items.length === 0) {
              items.push(truncateUtf8Safe(cleaned, MAX_UNTRACKED_BYTES));
            }
            itemsBudgetFull = true;
          } else {
            items.push(cleaned);
            usedBytes += itemBytes;
            if (items.length >= MAX_UNTRACKED_ITEMS) {
              itemsBudgetFull = true;
            }
          }
        }
      } else {
        untrackedTotalCount += 1;
      }
      continue;
    }
    if (x === "!" && y === "!") continue;
    // Tracked entry: staged+unstaged on same path (e.g. MM) is one record; rename/copy consumes second NUL path
    result.dirtyEntryCount += 1;
    result.hasTrackedChanges = true;
    if (x !== " ") result.hasStagedChanges = true;
    // Porcelain v1 -z emits a second NUL-terminated source path for renames/copies
    if (x === "R" || x === "C" || y === "R" || y === "C") {
      if (i + 1 >= tokens.length - (endsWithNul ? 1 : 0) || !tokens[i + 1]) {
        hasMalformedRecord = true;
      } else {
        i += 1;
      }
    }
  }

  result.isComplete = Boolean(result.hasBranchHeader && endsWithNul && !hasMalformedRecord);
  result.untracked = items;
  result.untrackedTotalCount = untrackedTotalCount;
  return result;
}

const FULL_GIT_OID_RE = /^[0-9a-f]{40,64}$/i;

function parseRecentCommitsWithHead(stdout) {
  if (!stdout || typeof stdout !== "string") return { headOid: "", recentCommits: [] };
  const redacted = redactSecrets(stdout).text;
  const rawLines = redacted
    .replace(/\r\n/g, "\n")
    .split("\n")
    .filter((l) => l.trim().length > 0);
  let headOid = "";
  const formattedLines = [];
  for (const rawLine of rawLines) {
    if (formattedLines.length >= MAX_RECENT_COMMITS) break;
    const tabIdx = rawLine.indexOf("\t");
    if (tabIdx > 0) {
      const candOid = rawLine.slice(0, tabIdx).trim();
      const subject = rawLine.slice(tabIdx + 1);
      if (FULL_GIT_OID_RE.test(candOid)) {
        const lowerOid = candOid.toLowerCase();
        if (!headOid) headOid = lowerOid;
        const display = flattenPreRedacted(`${lowerOid.slice(0, 7)} ${subject}`, 140);
        if (display) formattedLines.push(display);
        continue;
      }
    }
    const fallback = flattenPreRedacted(rawLine, 140);
    if (fallback) formattedLines.push(fallback);
  }
  const out = [];
  let usedBytes = 0;
  for (const line of formattedLines) {
    const sepBytes = out.length > 0 ? 1 : 0;
    const rem = MAX_RECENT_COMMITS_BYTES - usedBytes - sepBytes;
    if (rem <= 0) break;
    if (Buffer.byteLength(line, "utf8") <= rem) {
      out.push(line);
      usedBytes += sepBytes + Buffer.byteLength(line, "utf8");
    } else if (rem >= 20) {
      const cut = `${truncateUtf8Safe(line, rem - 3)}...`;
      out.push(cut);
      usedBytes += sepBytes + Buffer.byteLength(cut, "utf8");
      break;
    } else {
      break;
    }
  }
  return { headOid, recentCommits: out };
}

function inspectGitWorkspace(
  cwd,
  { includeExtended = false, gitBudgetMs = GIT_TOTAL_BUDGET_MS, gitExecFn = null, monoNsFn = process.hrtime.bigint } = {}
) {
  const empty = {
    validDir: false,
    isGit: false,
    branch: "",
    headOid: "",
    headState: "unknown",
    dirtyEntryCount: null,
    diffStat: "",
    untracked: [],
    untrackedTotalCount: 0,
    recentCommits: [],
    timedOut: false
  };
  if (!isExistingDirectory(cwd)) {
    return empty;
  }
  const resolved = path.resolve(cwd.trim());
  const deadline = createGitDeadline(gitBudgetMs, monoNsFn);
  const runOpts = { deadline, gitExecFn };

  let isGit = false;
  let branch = "";
  let headOid = "";
  let headState = "unknown";
  let dirtyEntryCount = null;
  let timedOut = false;
  let untracked = [];
  let untrackedTotalCount = 0;
  let recentCommits = [];
  let statusUsedForHeader = false;
  let statusHasTrackedChanges = true;
  let statusHasStagedChanges = true;
  let statusIsUnborn = false;
  let statusIsDetached = false;

  if (includeExtended) {
    // Fast path for `agent` mode: single `status --porcelain=v1 -b -z --untracked-files=normal`
    // obtains branch, unborn/detached state, dirty entry count, and untracked files in one spawn
    // (saving 1-3 git spawns on Windows).
    const statusRes = runGitReadOnly(
      ["-c", "core.quotepath=false", "status", "--porcelain=v1", "-b", "-z", "--untracked-files=normal"],
      resolved,
      runOpts
    );
    if (statusRes.timedOut) timedOut = true;
    if (statusRes.ok) {
      const parsed = parseStatusPorcelainBZ(statusRes.stdout);
      untracked = parsed.untracked;
      untrackedTotalCount = parsed.untrackedTotalCount;
      if (parsed.isComplete && !statusRes.timedOut) {
        dirtyEntryCount = parsed.dirtyEntryCount;
      }
      if (parsed.hasBranchHeader) {
        isGit = true;
        statusUsedForHeader = true;
        statusHasTrackedChanges = parsed.isComplete ? parsed.hasTrackedChanges : true;
        statusHasStagedChanges = parsed.isComplete ? parsed.hasStagedChanges : true;
        statusIsUnborn = parsed.isUnborn;
        statusIsDetached = parsed.isDetached;
        if (parsed.isUnborn) {
          headState = "unborn";
          branch = parsed.branch || "HEAD";
        } else if (parsed.isDetached) {
          // Defer short-OID branch formatting until `git log` returns the full HEAD OID (avoids an extra spawn)
          branch = "HEAD";
        } else {
          branch = parsed.branch || "HEAD";
        }
      }
    } else if (!timedOut && /not a git repository/i.test(statusRes.stderr)) {
      return { ...empty, validDir: true, isGit: false, timedOut: false };
    }
  }

  if (!statusUsedForHeader && !timedOut) {
    const sym = runGitReadOnly(["symbolic-ref", "--short", "HEAD"], resolved, runOpts);
    if (sym.timedOut) timedOut = true;
    if (sym.ok && sym.stdout.trim()) {
      isGit = true;
      branch = sym.stdout.trim();
    } else if (!timedOut && !/not a git repository/i.test(sym.stderr)) {
      const rev = runGitReadOnly(["rev-parse", "--short", "HEAD"], resolved, runOpts);
      if (rev.timedOut) timedOut = true;
      if (rev.ok && rev.stdout.trim()) {
        isGit = true;
        branch = `detached@${rev.stdout.trim()}`;
      } else if (!timedOut) {
        const inside = runGitReadOnly(["rev-parse", "--is-inside-work-tree"], resolved, runOpts);
        if (inside.timedOut) timedOut = true;
        if (inside.ok && inside.stdout.trim() === "true") {
          isGit = true;
          branch = "HEAD";
        }
      }
    }
  }

  if (!isGit) {
    return { ...empty, validDir: true, isGit: false, timedOut };
  }

  // Prefer diff against HEAD (captures both staged & unstaged working-tree edits); fall back cleanly for unborn repos
  const diffBaseFlags = ["-c", "core.quotepath=false", "diff", "--no-ext-diff", "--no-textconv", "--stat", "--stat-width=80"];
  let diffRes = { ok: false, stdout: "", timedOut: false };
  if (!timedOut) {
    if (statusUsedForHeader && statusIsUnborn) {
      if (statusHasStagedChanges) {
        diffRes = runGitReadOnly([...diffBaseFlags, "--cached"], resolved, runOpts);
        if (diffRes.timedOut) timedOut = true;
      }
    } else if (!statusUsedForHeader || statusHasTrackedChanges) {
      diffRes = runGitReadOnly([...diffBaseFlags, "HEAD"], resolved, runOpts);
      if (diffRes.timedOut) timedOut = true;
      if (!diffRes.ok && !timedOut) {
        diffRes = runGitReadOnly([...diffBaseFlags, "--cached"], resolved, runOpts);
        if (diffRes.timedOut) timedOut = true;
        if ((!diffRes.ok || !diffRes.stdout.trim()) && !timedOut) {
          diffRes = runGitReadOnly(diffBaseFlags, resolved, runOpts);
          if (diffRes.timedOut) timedOut = true;
        }
      }
    }
  }

  if (includeExtended && !timedOut && !statusIsUnborn) {
    const logRes = runGitReadOnly(
      ["log", "-n", String(MAX_RECENT_COMMITS), "--format=%H%x09%s", "--no-decorate"],
      resolved,
      runOpts
    );
    if (logRes.timedOut) timedOut = true;
    if (logRes.ok && logRes.stdout) {
      const parsedLog = parseRecentCommitsWithHead(logRes.stdout);
      recentCommits = parsedLog.recentCommits;
      if (parsedLog.headOid) {
        headOid = parsedLog.headOid;
        headState = "commit";
      }
    }
  }

  if (statusIsDetached) {
    if (headOid) {
      branch = `detached@${headOid.slice(0, 7)}`;
    } else if (!timedOut) {
      const rev = runGitReadOnly(["rev-parse", "--short", "HEAD"], resolved, runOpts);
      if (rev.timedOut) timedOut = true;
      if (rev.ok && rev.stdout.trim()) {
        branch = `detached@${rev.stdout.trim()}`;
      }
    }
  }

  return {
    validDir: true,
    isGit: true,
    branch,
    headOid,
    headState,
    dirtyEntryCount,
    diffStat: diffRes.ok ? boundDiffStat(redactSecrets(diffRes.stdout).text) : "",
    untracked,
    untrackedTotalCount,
    recentCommits,
    timedOut
  };
}

function formatStructuredVerificationSummary(rec) {
  if (!rec || typeof rec !== "object") return "";
  const exitNum = toFiniteNumber(rec.exitCode);
  if (rec.ok) {
    return exitNum !== null ? `passed (exit ${exitNum})` : "passed";
  }
  return exitNum !== null ? `failed (exit ${exitNum})` : "failed";
}

function formatVerificationLine(label, rec, { allowRawSummary = true } = {}) {
  if (!rec || typeof rec !== "object") return "";
  const status = rec.ok ? "PASS" : "FAIL";
  const exitNum = toFiniteNumber(rec.exitCode);
  const exitPart = exitNum !== null ? ` (exit ${exitNum})` : "";
  const cmdPart = rec.command ? ` \`${sanitizeInline(rec.command, 120)}\`` : "";
  const rawSummary = allowRawSummary ? rec.summary : formatStructuredVerificationSummary(rec);
  const summaryPart = rawSummary ? ` — ${sanitizeInline(rawSummary, 180)}` : "";
  const srcPart = rec.sourceId ? ` [sourceId: \`${sanitizeInline(rec.sourceId, 64)}\`]` : "";
  return `- **${label}**: ${status}${exitPart}${cmdPart}${summaryPart}${srcPart}`;
}

function hasCacheSnapshot(cacheDiag) {
  if (!cacheDiag || typeof cacheDiag !== "object") return false;
  if (cacheDiag.transcriptFound === false) return false;
  return Boolean(
    cacheDiag.turnsWithUsage > 0 ||
      cacheDiag.currentContextTokens > 0 ||
      cacheDiag.currentModel ||
      (cacheDiag.compactAdvice && cacheDiag.compactAdvice !== "none") ||
      (cacheDiag.cacheTemperature && cacheDiag.cacheTemperature !== "cold") ||
      Number(cacheDiag.weightedHitRate || 0) > 0 ||
      Number(cacheDiag.estimatedSavedUsd || 0) !== 0
  );
}

function parseIsoTimeMs(val) {
  if (!val || typeof val !== "string") return null;
  const ms = Date.parse(val);
  return Number.isFinite(ms) ? ms : null;
}

function isNonHumanSourceStep(step) {
  const src = step?.source;
  if (!src || typeof src !== "object" || Array.isArray(src)) return false;
  if (typeof src.kind === "string" && src.kind.trim()) {
    if (src.kind.trim().toLowerCase() !== "user") {
      return true;
    }
  }
  if (typeof src.form === "string" && src.form.trim()) {
    const form = src.form.trim().toLowerCase();
    if (form === "notice" || form === "relay") {
      return true;
    }
  }
  return false;
}

export function extractValidUserMessage(step, windowTag, orderIdx, conversationId = null, recoveryScan = null) {
  if (!step || typeof step !== "object") return null;
  if (conversationId && [step.conversation_id, step.conversationId, step.session_id, step.sessionId]
    .some(id => typeof id === "string" && id.trim() && id !== conversationId)) return null;
  if (isNonHumanSourceStep(step)) return null;
  const rawType = typeof step.type === "string" ? step.type.trim().toUpperCase() : "";
  if (
    rawType === "PLANNER_RESPONSE" ||
    rawType === "SYSTEM_MESSAGE" ||
    rawType === "TOOL_RESULT" ||
    rawType === "TOOL_CALL" ||
    rawType === "ERROR_MESSAGE" ||
    rawType.startsWith("SUBAGENT")
  ) {
    return null;
  }
  if (rawType && rawType !== "USER_INPUT" && rawType !== "USER" && rawType !== "USER_MESSAGE") {
    return null;
  }
  if (!rawType) {
    const role = typeof step.role === "string" ? step.role.trim().toLowerCase() : "";
    if (role !== "user") return null;
  }
  if (isSubagentStep(step)) return null;

  const rawText =
    extractStepText(step.user_input) ||
    extractStepText(step.userInput) ||
    extractStepText(step.content) ||
    extractStepText(step.text);
  if (!rawText || !rawText.trim()) return null;
  // JSONL puts an entire pasted document in one record. Bound the size of a
  // logical line fed to the instruction parser, not the size of that envelope.
  // If a line cannot be inspected, earlier grants may already be obsolete.
  if (recoveryScan && Buffer.byteLength(rawText) > MAX_RECOVERY_LINE_BYTES) {
    let start = 0;
    while (start < rawText.length) {
      const newline = rawText.indexOf("\n", start);
      const end = newline < 0 ? rawText.length : newline;
      if (Buffer.byteLength(rawText.slice(start, end)) > MAX_RECOVERY_LINE_BYTES) {
        recoveryScan.gap();
        return null;
      }
      start = end + 1;
    }
  }
  if (
    isHeadlessWorkerPrompt(rawText) ||
    isTtlKeepalivePrompt(rawText) ||
    SUBAGENT_MSG_WRAPPER_RE.test(rawText)
  ) {
    return null;
  }

  // Strip Antigravity system-message preamble & <SYSTEM_MESSAGE> blocks BEFORE checking for <USER_REQUEST>
  // so hook/wakeup notices never leak partial preamble text ("The following is a") or internal tags as user intent.
  const withoutSystem = rawText
    .replace(/The following is a <SYSTEM_MESSAGE> not actually sent by the user\.[^\n]*/gi, " ")
    .replace(/<SYSTEM_MESSAGE>[\s\S]*?<\/SYSTEM_MESSAGE>/gi, " ");
  let unwrapped = withoutSystem;
  const reqMatches = [...withoutSystem.matchAll(/<USER_REQUEST>([\s\S]*?)<\/USER_REQUEST>/gi)];
  if (reqMatches.length > 0) {
    unwrapped = reqMatches
      .map((m) => (m[1] || "").trim())
      .filter(Boolean)
      .join("\n");
  }
  const trimmed = unwrapped.trim();
  if (!trimmed) return null;
  if (
    isHeadlessWorkerPrompt(trimmed) ||
    isTtlKeepalivePrompt(trimmed) ||
    SUBAGENT_MSG_WRAPPER_RE.test(trimmed)
  ) {
    return null;
  }
  if (!trimmed.includes("\n") && (CONTROL_COMMAND_RE.test(trimmed) || BARE_SLASH_CMD_RE.test(trimmed))) {
    return null;
  }

  const redactedFull = redactSecrets(trimmed).text;
  const normKey = redactedFull.replace(/\s+/g, " ").trim();
  if (!normKey) return null;

  return {
    rawRedacted: redactedFull,
    normKey,
    tsMs: parseIsoTimeMs(step.created_at ?? step.timestamp ?? step.createdAt),
    stepIndex: toFiniteNumber(step.step_index ?? step.stepIndex),
    windowTag,
    orderIdx
  };
}

function maskQuotedSpansForLine(line) {
  if (!line || typeof line !== "string") {
    return {
      masked: "",
      toTriggerText: (seg) => seg,
      toOriginalText: (seg) => seg
    };
  }
  const saved = [];
  let tokenPrefix = "\uE000Q";
  if (line.includes(tokenPrefix)) {
    const usedSalts = new Set();
    let pos = 0;
    while ((pos = line.indexOf("\uE000Q", pos)) !== -1) {
      pos += 2;
      const maxEnd = Math.min(line.length, pos + 13);
      let end = -1;
      for (let k = pos; k < maxEnd; k += 1) {
        if (line.charCodeAt(k) === 95 /* '_' */) {
          end = k;
          break;
        }
      }
      if (end > pos) {
        usedSalts.add(line.slice(pos, end));
      }
    }
    let salt = 0;
    while (usedSalts.has(String(salt))) salt += 1;
    tokenPrefix = `\uE000Q${salt}_`;
  }
  const tokenSuffix = "\uE001";

  // Strictly O(N) single-pass scanner: once any quote delimiter has no remaining close
  // delimiter on this line, its bit is set in missingCloseMask and skipped in O(1).
  let out = "";
  let chunkStart = 0;
  let missingCloseMask = 0;
  let missingBacktickLenMask = 0;
  const len = line.length;
  let i = 0;

  while (i < len) {
    const ch = line[i];
    if (ch === "`") {
      let runEnd = i + 1;
      while (runEnd < len && line.charCodeAt(runEnd) === 96 /* '`' */) {
        runEnd += 1;
      }
      const tickLen = runEnd - i;
      if (tickLen <= 16 && (missingBacktickLenMask & (1 << (tickLen - 1))) !== 0) {
        i = runEnd;
        continue;
      }
      let searchPos = runEnd;
      let closeStart = -1;
      while (searchPos < len) {
        const nextTick = line.indexOf("`", searchPos);
        if (nextTick < 0) break;
        let nextEnd = nextTick + 1;
        while (nextEnd < len && line.charCodeAt(nextEnd) === 96) {
          nextEnd += 1;
        }
        if (nextEnd - nextTick === tickLen) {
          closeStart = nextTick;
          break;
        }
        searchPos = nextEnd;
      }
      if (closeStart < 0) {
        if (tickLen <= 16) {
          missingBacktickLenMask |= 1 << (tickLen - 1);
        }
        i = runEnd;
        continue;
      }
      if (i > chunkStart) {
        out += line.slice(chunkStart, i);
      }
      const idx = saved.length;
      const ticks = line.slice(i, runEnd);
      saved.push({
        raw: line.slice(i, closeStart + tickLen),
        shell: `${ticks}${ticks}`
      });
      out += `${tokenPrefix}${idx}${tokenSuffix}`;
      i = closeStart + tickLen;
      chunkStart = i;
      continue;
    }
    const spec = QUOTE_CLOSE_MAP.get(ch);
    if (!spec || (missingCloseMask & spec.bit) !== 0) {
      i += 1;
      continue;
    }
    if (ch === "'" && i > 0 && ASCII_WORD_CHAR_RE.test(line[i - 1])) {
      i += 1;
      continue;
    }

    let closeIdx = -1;
    if (ch === "'" || ch === "‘") {
      let searchFrom = i + 1;
      while (searchFrom < len) {
        const cand = line.indexOf(spec.close, searchFrom);
        if (cand < 0) break;
        if (cand + 1 >= len || !ASCII_WORD_CHAR_RE.test(line[cand + 1])) {
          closeIdx = cand;
          break;
        }
        searchFrom = cand + 1;
      }
    } else {
      closeIdx = line.indexOf(spec.close, i + 1);
    }

    if (closeIdx < 0) {
      missingCloseMask |= spec.bit;
      i += 1;
      continue;
    }

    if (i > chunkStart) {
      out += line.slice(chunkStart, i);
    }
    const idx = saved.length;
    saved.push({
      raw: line.slice(i, closeIdx + 1),
      shell: `${ch}${spec.close}`
    });
    out += `${tokenPrefix}${idx}${tokenSuffix}`;
    i = closeIdx + 1;
    chunkStart = i;
  }

  if (saved.length === 0) {
    return {
      masked: line,
      toTriggerText: (seg) => seg,
      toOriginalText: (seg) => seg
    };
  }
  if (chunkStart < len) {
    out += line.slice(chunkStart);
  }
  const tokenRe = new RegExp(`${tokenPrefix}(\\d+)${tokenSuffix}`, "g");
  return {
    masked: out,
    toTriggerText(seg) {
      return seg.replace(tokenRe, (match, idx) => saved[Number(idx)]?.shell ?? match);
    },
    toOriginalText(seg) {
      return seg.replace(tokenRe, (match, idx) => saved[Number(idx)]?.raw ?? match);
    }
  };
}

function isPureQuestionText(text) {
  if (!text || typeof text !== "string") return false;
  return PURE_QUESTION_END_RE.test(text.trim());
}

function isEmptyConstraintShell(text) {
  const clean = String(text || "").trim();
  if (!clean) return true;
  if (EMPTY_CONSTRAINT_SHELL_RE.test(clean)) return true;
  if (EMPTY_KEY_VALUE_SHELL_RE.test(clean)) return true;
  if (!MEANINGFUL_CONSTRAINT_CHAR_RE.test(clean)) return true;
  return false;
}

function isConstraintListHeader(trimmedLine, precomputedMask = null) {
  if (!trimmedLine) return false;
  const q = precomputedMask || maskQuotedSpansForLine(trimmedLine);
  const triggerLine = q.toTriggerText(q.masked).trim();
  if (!triggerLine || triggerLine.length > 120 || isPureQuestionText(triggerLine)) return false;
  if (
    CONSTRAINT_LIST_HEADER_ERROR_GUARD_RE.test(triggerLine) ||
    CONSTRAINT_LIST_HEADER_NEGATION_GUARD_RE.test(triggerLine)
  ) {
    return false;
  }
  const isHeadingShape = /^#{1,6}\s+/.test(triggerLine) || /[:：]\s*\*{0,2}\s*$/.test(triggerLine);
  if (!isHeadingShape) return false;
  return (
    CONSTRAINT_LIST_HEADER_ZH_RE.test(triggerLine) ||
    CONSTRAINT_LIST_HEADER_EN_RE.test(triggerLine)
  );
}

function hasExplicitProhibition(triggerText, originalText) {
  if (!triggerText || !originalText) return false;
  if (!CONSTRAINT_PROHIBITION_ZH_RE.test(triggerText) && !CONSTRAINT_PROHIBITION_EN_RE.test(triggerText)) {
    return false;
  }
  return CONSTRAINT_OBJECT_CLUE_RE.test(originalText);
}

function splitMaskedLineSentences(maskedLine) {
  const out = [];
  const trimmed = maskedLine.trim();
  if (!trimmed) return out;
  // Match CJK/semicolon chunks while retaining trailing delimiter to skip pure '？' questions
  const zhParts = trimmed.match(/[^。！？；;]+[。！？；;]*/g) || [];
  for (const rawChunk of zhParts) {
    const delimMatch = rawChunk.match(/[。！？；;]+$/);
    const delim = delimMatch ? delimMatch[0] : "";
    if (delim.includes("？")) continue;
    const trimmedChunk = (delim ? rawChunk.slice(0, -delim.length) : rawChunk).trim();
    if (!trimmedChunk) continue;
    // Split on sentence-ending ASCII ./!/? (avoiding dotfiles/extensions/abbrevs) while capturing delimiter
    const asciiParts = trimmedChunk.split(/((?:(?<!\b[A-Za-z])\.|[!?]))(?=\s+\S)/);
    for (let i = 0; i < asciiParts.length; i += 2) {
      const clean = (asciiParts[i] || "").trim();
      const asciiDelim = asciiParts[i + 1] || "";
      if (!clean) continue;
      if (asciiDelim === "?" || isPureQuestionText(clean)) continue;
      out.push(clean);
    }
  }
  return out;
}

function expandFileDecision(sentence, { allowGrants = true } = {}) {
  const scopePrefix = "(?:(?:这次交接|这次|此次|本次|本轮|这一轮|这轮)(?:先)?[，,：:\\s]*|(?:for|in) (?:this|the current) (?:round|turn|task)[,:]?\\s+)?";
  const banRe = new RegExp(
    `^(${scopePrefix}(?:(?:现在|请)?(?:禁止|严禁|不要|不得|切勿|不能|不再允许|不允许|不可以|不可)(?:再)?(?:编辑|修改|改动|改|动|读取|查看)\\s*|(?:(?:please|now)\\s+)?(?:you )?(?:do not|don't|never|must not|may no longer|are no longer (?:allowed|authorized) to|are not allowed to) (?:edit|modify|touch|read|view)\\s+|(?:I (?:now )?)?(?:revoke|withdraw|rescind) (?:your |the )?(?:permission|authorization) to (?:edit|modify|read|view)\\s+))(.+)$`,
    "i"
  );
  const grantRe = new RegExp(
    `^(${scopePrefix}(?:(?:现在|现已)?(?:允许|可以)(?:编辑|修改|改动|改|读取|查看)\\s*|(?:you (?:may|can) (?:now )?|you are (?:now )?(?:allowed|authorized) to )(?:edit|modify|read|view)\\s+))(.+)$`,
    "i"
  );
  const parts = sentence.match(banRe) || (allowGrants ? sentence.match(grantRe) : null);
  if (!parts) return [sentence];
  const rest = normalizeConstraintDedupKey(parts[2]);
  const targets = rest.split(/(?:\s*,\s*(?:and|or)\s+|\s+(?:and|or|和|与|及)\s+|\s*[、,]\s*)/i).map(t => t.trim()).filter(Boolean);
  const isTargetToken = p => /^`[^`\r\n]+`$|^"[^"\r\n]+"$|^'[^'\r\n]+'$|^[\p{L}\p{M}\p{N}_.+@/\\\[\]-]+$/u.test(p);
  if (targets.length < 2 || targets.some(p => !isTargetToken(p) || !explicitFileDecision(parts[1] + p)?.file)) return [sentence];
  return targets.map(p => parts[1] + p);
}

function normalizeDecisionFilePath(rawFile) {
  let p = process.platform === "win32" ? rawFile.replace(/\\/g, "/") : rawFile;
  p = p.replace(/\/{2,}/g, "/");
  p = p.replace(/\/(?:\.\/)+/g, "/");
  p = p.replace(/^(?:\.\/)+/, "");
  return p;
}

function isReportedStatementHeader(trimmed) {
  if (/^(?:(?:正如|就像|如|按|照)?我(?:们)?(?:刚才|刚刚|之前|此前|前面|先前|上面|已经|曾)?(?:所)?(?:说过|曾说|说道|写道|说)|(?:(?:as|like)\s+)?(?:i|we)(?:\s+(?:already|previously|earlier|just|have|had))?\s+(?:said|say|wrote|stated|state))\s*[:：]/i.test(trimmed)) {
    return false;
  }
  return /^(?:(?:示例|举例|原文|引用|转述|会议纪要|文档(?:记载|写道)|[^。！？：:\n]{1,40}(?:曾说|说道|写道|说))|(?:example|quotation|quote|meeting notes|[^.!?:\n]{1,60}\b(?:said|says?|wrote)|(?:the\s+|this\s+|that\s+|a\s+|an\s+|our\s+|their\s+|his\s+|her\s+)?(?:doc(?:ument)?s?|spec(?:ification)?s?|polic(?:y|ies)|reports?|notes?|memos?|emails?|mail|messages?|comments?|tickets?|issues?|prs?|rfcs?|manuals?|guides?|readmes?|wikis?|articles?|posts?|minutes|guidelines?|logs?|records?|contracts?|teammates?|colleagues?|managers?|reviewers?|clients?|customers?|authors?|he|she|it|they|someone|somebody)\s+states?))\s*[:：]/i.test(trimmed);
}

function extractCandidatesFromRawText(rawText) {
  const tier1Prohibitions = [];
  const tier2ListItems = [];
  if (!rawText || typeof rawText !== "string") {
    return { tier1Prohibitions, tier2ListItems };
  }

  const lines = rawText.split(/\r?\n/);
  // Do not turn a quoted example, a conditional offer or a question into a standing grant.
  const conditionalOnly = rawText.includes("只有") && rawText.split(/[。！？；;\r\n]/).some(sentence =>
    sentence.includes("只有") && !/^(?:现在|目前|本轮|这次)?只有[^，,；;]{1,4096}(?:是|为)[^，,；;才]{0,120}(?:例外|唯一目标|可编辑文件|可修改文件)\s*$/.test(sentence.trim()));
  const allowEditGrants = !conditionalOnly && !/(?:如果|假如|前提|仅当|除非|须先|(?:示例|举例|原文|引用)(?:如下)?[：:]|\b(?:if|unless|provided|conditional)\b|\b(?:example|quotation):)/i.test(rawText);
  let openFence = null;
  let inConstraintList = false;
  let inReportedBlock = false;
  let conditionalScopeStart = Infinity;

  const shouldCollectDecision = (decision, triggerText) => {
    if (!decision) return false;
    if (decision.kind === "grant") return allowEditGrants;
    if (decision.kind === "release-condition") {
      return allowEditGrants || /禁止|不得|不能|must not|do not|don't|until/i.test(triggerText);
    }
    return true;
  };

  const collectProhibitionSentences = (lineText, precomputedMask = null) => {
    const q = precomputedMask || maskQuotedSpansForLine(lineText);
    const maskedSentences = splitMaskedLineSentences(q.masked);
    for (const maskedSeg of maskedSentences) {
      const triggerSeg = q.toTriggerText(maskedSeg).trim();
      if (!triggerSeg || isPureQuestionText(triggerSeg)) continue;
      const originalSeg = q.toOriginalText(maskedSeg).trim();
      if (!originalSeg) continue;
      const expanded = expandFileDecision(originalSeg, { allowGrants: allowEditGrants });
      if (expanded.length > 1) { tier1Prohibitions.push(...expanded); continue; }
      const decision = classifyRecoveryInstruction(originalSeg);
      if (hasExplicitProhibition(triggerSeg, originalSeg) || shouldCollectDecision(decision, triggerSeg)) {
        tier1Prohibitions.push(originalSeg);
      }
    }
  };

  for (const rawLine of lines) {
    const fenceStep = stepFenceState(openFence, rawLine);
    if (fenceStep.isFenceBoundary) {
      openFence = fenceStep.open;
      inConstraintList = false;
      continue;
    }
    if (openFence) continue;
    const trimmed = rawLine.trim();
    if (!trimmed) {
      inConstraintList = false;
      inReportedBlock = false;
      continue;
    }
    // A quoted policy or another person's statement may itself contain perfectly
    // formed commands. Attribute the paragraph to its speaker, not to the user.
    const reportHeader = isReportedStatementHeader(trimmed);
    if (reportHeader) {
      inReportedBlock = true;
      inConstraintList = false;
    }
    if (inReportedBlock) continue;

    // A prerequisite may introduce the next line or a list. It must not
    // qualify an earlier scope ("Only edit X. If it fails, tell me.").
    const header = trimmed.match(CONSTRAINT_LIST_ITEM_RE)?.[1] || trimmed;
    if (/^(?:如果|假如|若是|倘若|if\b)/i.test(restrictionBody(header)) && !/[。！？.!?]$/.test(header)) {
      conditionalScopeStart = Math.min(conditionalScopeStart, tier1Prohibitions.length);
    }

    if (inConstraintList) {
      const itemMatch = trimmed.match(CONSTRAINT_LIST_ITEM_RE);
      if (itemMatch) {
        const itemBody = itemMatch[1].trim();
        if (!itemBody || isEmptyConstraintShell(itemBody)) {
          continue;
        }
        const q = maskQuotedSpansForLine(itemBody);
        const triggerBody = q.toTriggerText(q.masked).trim();
        if (!triggerBody) {
          continue;
        }
        if (isPureQuestionText(triggerBody)) {
          const maskedSentences = splitMaskedLineSentences(q.masked);
          for (const maskedSeg of maskedSentences) {
            const triggerSeg = q.toTriggerText(maskedSeg).trim();
            if (!triggerSeg || isPureQuestionText(triggerSeg)) continue;
            const origSeg = q.toOriginalText(maskedSeg).trim();
            if (!origSeg || isEmptyConstraintShell(origSeg)) continue;
            if (hasExplicitProhibition(triggerSeg, origSeg)) {
              tier1Prohibitions.push(origSeg);
            } else {
              tier2ListItems.push(origSeg);
            }
          }
          continue;
        }
        const expanded = expandFileDecision(itemBody, { allowGrants: allowEditGrants });
        if (expanded.length > 1) {
          tier1Prohibitions.push(...expanded);
        } else if (hasExplicitProhibition(triggerBody, itemBody) || shouldCollectDecision(classifyRecoveryInstruction(itemBody), triggerBody)) {
          tier1Prohibitions.push(itemBody);
        } else {
          tier2ListItems.push(itemBody);
        }
        continue;
      }
      inConstraintList = false;
    }

    const lineMask = maskQuotedSpansForLine(trimmed);
    if (isConstraintListHeader(trimmed, lineMask)) {
      inConstraintList = true;
      collectProhibitionSentences(trimmed, lineMask);
      continue;
    }

    collectProhibitionSentences(trimmed, lineMask);
  }

  // "If anything fails, tell me" does not qualify an editing scope. Explicit
  // prerequisites, however, must never be stripped from a permission.
  if (conditionalOnly || /前提|仅当|除非|须先|\b(?:only if|unless|provided that|conditional on)\b/i.test(rawText))
    conditionalScopeStart = 0;
  return { tier1Prohibitions, tier2ListItems, conditionalScopeStart };
}

const CONSTRAINT_TRAILING_PUNCT_CHARS = new Set(["。", "！", "？", "；", ";", ".", "!", "?"]);

function normalizeConstraintDedupKey(text) {
  const s = String(text || "").trim();
  if (!s) return "";
  let end = s.length;
  while (end > 0 && CONSTRAINT_TRAILING_PUNCT_CHARS.has(s[end - 1])) {
    end -= 1;
  }
  return end === s.length ? s : s.slice(0, end).trimEnd();
}

// Use this view only for restrictions. Keep the user's wording for display and
// never strip arbitrary introductory clauses (they may express a condition).
function restrictionBody(text) {
  return text.replace(/^(?:宝宝|宝贝|亲|你好|麻烦你)(?:[，,]\s*|\s+|(?=请|先|别|撤销|撤回|收回|取消|暂时|不要|禁止))/u, "")
    .replace(/^(?:这次交接|这次|此次|本次|本轮|这一轮|这轮)[，,：:\s]*/u, "");
}

const CODE_PAUSE_RE = /^(?:(?:源码|源代码|代码)也?(?:先|暂时)?(?:别|不要)(?:再)?(?:改动|修改|改|动)|(?:请)?(?:先|暂时)?(?:别|不要)(?:再)?(?:改动|修改|改|动)(?:源码|源代码|代码))了?(?=$|[，,])/u;

// Keep decisions scoped to their operation and path unless the user explicitly
// withdraws all access to that file or puts editing on hold altogether.
function explicitFileDecision(text) {
  const trimmed = normalizeConstraintDedupKey(text);
  const clean = (trimmed.match(CONSTRAINT_LIST_ITEM_RE)?.[1]?.trim() || trimmed)
    .replace(/^(?:(?:这次交接|这次|此次|本次|本轮|这一轮|这轮)(?:先)?[，,：:\s]*|(?:for|in) (?:this|the current) (?:round|turn|task)[,:]?\s+)/i, "");
  if (!clean || clean.length > 4608 || /[\r\n?？]/u.test(text) || /(?:吗|么|呢)$/u.test(clean)) return null;
  const grant = /^(?:现在|现已)?(?:允许|可以)(?:编辑|修改|改动|改|读取|查看)\s*|^(?:you (?:may|can) (?:now )?|you are (?:now )?(?:allowed|authorized) to )(?:edit|modify|read|view)\s+/i;
  const only = /^(?:(?:现在|目前)?(?:只|仅)(?:允许|可以|能|可)?(?:编辑|修改|改动|改)\s*|(?:you (?:may|can) )?(?:only (?:edit|modify)|(?:edit|modify) only)\s+)/i;
  const ban = /^(?:现在|请)?(?:禁止|严禁|不要|不得|切勿|不能|不再允许|不允许|不可以|不可)(?:再)?(?:编辑|修改|改动|改|动|读取|查看)\s*|^(?:(?:please|now)\s+)?(?:you )?(?:do not|don't|never|must not|may no longer|are no longer (?:allowed|authorized) to|are not allowed to) (?:edit|modify|touch|read|view)\s+/i;
  const body = restrictionBody(clean);
  const codePause = body.match(CODE_PAUSE_RE);
  const scope = codePause ? body.slice(codePause[0].length).replace(/^[，,]\s*/u, "") : body;
  const exclusive = only.test(scope);
  // Only a scope may follow a code pause. Ordinary grants must still match the
  // original sentence, not a fragment extracted after an introductory clause.
  const permitted = exclusive || grant.test(clean);
  const directive = exclusive ? scope : permitted ? clean : body;
  const prefix = directive.match(exclusive ? only : permitted ? grant : ban);
  const zhWithdraw = body.match(/^(?:请)?(?:我(?:现在|已)?|现在)?(?:撤销|撤回|收回|取消)(?:刚才|刚刚|之前|此前|先前)?(?:你)?(?:对)?\s*(\S(?:.*\S)?)\s*的(编辑|修改|读取|查看|读|写)?(?:权限|许可|授权)$/u) ||
    body.match(/^(\S(?:.*\S)?)\s*的(编辑|修改|读取|查看|读|写)?(?:权限|许可|授权)(?:现已|已|已经)(?:撤销|撤回|收回|取消)$/u);
  const enWithdraw = clean.match(/^(?:I (?:now )?|please )?(?:revoke|withdraw|rescind) (?:your |the )?(?:permission|authorization) to (edit|modify|read|view) (.+)$/i) ||
    clean.match(/^(edit|read|view) (?:access|permission|authorization) (?:to|for) (.+?) (?:is|has been) (?:revoked|withdrawn)$/i);
  const pausedFile = !permitted && !codePause && (
    body.match(/^(.+?)(?:[，,]\s*)?也?(?:先|暂时)?(?:别|不要)(?:再)?(?:修改|改动|改|动|碰)了?$/u) ||
    body.match(/^(?:请)?(?:先|暂时)?(?:别|不要)(?:再)?(?:修改|改动|改|动|碰)\s*(.+?)了?$/u)
  );
  if (!prefix && !zhWithdraw && !enWithdraw && !pausedFile) return null;
  const operation = zhWithdraw ? zhWithdraw[2] : enWithdraw?.[1] ?? (pausedFile ? "edit" : prefix[0]);
  const action = !operation ? "file" : /读|查看|\b(?:read|view)\b/i.test(operation) ? "read" : "edit";
  const kind = zhWithdraw || enWithdraw ? "revocation" : exclusive ? "scope" : permitted ? "grant" : "restriction";
  // A follow-up test request does not qualify the grant; an arbitrary trailing condition might.
  const target = (zhWithdraw?.[1] ?? enWithdraw?.[2] ?? pausedFile?.[1] ?? directive.slice(prefix[0].length)).trim()
    .replace(/(?:，|,)\s*(?:(?:改完|完成后|然后|再)\s*(?:请)?(?:跑|运行)(?:一下)?测试|then run (?:the )?tests)$/i, "");
  const wrapper = QUOTE_CLOSE_MAP.get(target[0]);
  const quoted = Boolean(wrapper && target.endsWith(wrapper.close));
  const file = quoted ? target.slice(1, -1) : target;
  if ((zhWithdraw || pausedFile) && !quoted && /^(?:[这那][个份些]|该|此)(?:文件|路径)$/.test(file)) {
    return { kind, action, unresolved: true };
  }
  // Multiple files comprise one exclusive scope. Splitting them into
  // independent exclusive decisions would make the last cancel the first.
  if (exclusive && !quoted) {
    const files = target.split(/\s*[、,，]\s*|\s+(?:和|与|及|and|or)\s+/i);
    if (files.length > 1 && files.every(p => p && explicitFileDecision("允许修改 " + p)?.file)) {
      return { kind, action, file: null, grant: true, exclusive };
    }
  }
  if (exclusive && /^(?:测试(?:文件|代码)?|(?:the )?tests?|test files?)$/i.test(file)) {
    return { kind, action, file: null, grant: true, exclusive };
  }
  if (!file || file.length > 4096 || (!quoted && /\s/.test(file)) ||
      !/^(?:[A-Za-z]:[\\/]|~[\\/])?[\p{L}\p{M}\p{N}_.+@ /\\\[\]-]+$/u.test(file)) return null;
  const normalizedFile = normalizeDecisionFilePath(file);
  const name = normalizedFile.split(/[\\/]/).at(-1);
  if (!normalizedFile || !name || name === "." || name === ".." ||
      (!/[.]/.test(name) && !/[\\/]/.test(normalizedFile) && !/^(?:Dockerfile|Makefile|LICENSE|README|Gemfile|Rakefile|Procfile)$/i.test(name))) return null;
  return { kind, action, file: normalizedFile, grant: permitted, exclusive };
}

// Match a withdrawal against the permission it refers to. Never replay the
// embedded permission as an instruction, even if the target is ambiguous.
function spokenWithdrawal(clause) {
  const recall = clause.match(/^(?:我)?(?:刚才|刚刚|之前|前面|此前|上次)(?:我)?(?:说过|说的|说|给的)?(.*?)(?:那句(?:话|授权)?|那条(?:指令|授权)?|的话|的授权|的许可)(?:先)?(?:不算数?|作废|撤回|取消)了?$/u);
  if (!recall) return null;
  const phrase = recall[1].trim();
  const wrapper = QUOTE_CLOSE_MAP.get(phrase[0]);
  const subject = wrapper && phrase.endsWith(wrapper.close) ? phrase.slice(1, -1).trim() : phrase;
  const grant = explicitFileDecision(subject);
  if (grant?.kind === "grant" && grant.file)
    return { kind: "revocation", action: grant.action, file: grant.file };
  const release = subject.match(/^(?:我)?(?:允许|同意|批准|可以)?(?:发布|发版)(?:版本)?(?:\s*([\w.+-]{1,128}))?$/u);
  if (release) return { kind: "revocation", action: "release", target: release[1] ? "named:" + release[1] : "" };
  return { kind: "revocation", action: "all", unresolved: true };
}

// Keep positive authorization anchored to a complete first-person instruction.
// A test confirmation and a release precondition are independently recoverable facts.
function classifyRecoveryInstruction(text) {
  const file = explicitFileDecision(text);
  if (file) return file;
  const s = normalizeConstraintDedupKey(text);
  if (!s || /[?？]/.test(text) || /(?:吗|么|呢)$/u.test(s)) return null;
  const body = restrictionBody(s);
  // An explicit stop stands even when the user adds an explanation or a
  // waiting condition. Keep the entire sentence, and never extract a grant
  // from just its first clause.
  const comma = body.search(/[，,]/u);
  const lead = comma < 0 ? body : body.slice(0, comma).trimEnd();
  if (comma >= 0) {
    const stop = explicitFileDecision(lead);
    if (stop && !stop.grant) return stop;
    // The first comma can separate a file name from the stop itself.
    const nextComma = body.slice(comma + 1).search(/[，,]/u);
    if (nextComma > 0) {
      const namedStop = explicitFileDecision(body.slice(0, comma + 1 + nextComma));
      if (namedStop && !namedStop.grant) return namedStop;
    }
  }
  if (lead.length <= 4608) {
    const withdrawn = spokenWithdrawal(lead);
    if (withdrawn) return withdrawn;
  }
  // Bare 发 can also mean sending a message. Require a version in that form.
  const pauseRelease = lead.match(/^(?:请)?(?:先|暂时|现在|目前)?(?:不要|别|取消|暂停|不)(?:发布|发版|发(?=\s*[vV]?\d+\.\d))(?:(候选版本|版本)\s+([\w.+-]{1,128})|\s*([vV]?\d+\.\d[\w.+-]{0,120}))?(?:\s*了)?$/u);
  if (pauseRelease) {
    const [, type, label, version] = pauseRelease;
    const id = label || version;
    return { kind: "revocation", action: "release", target: id ? "named:" + id : "",
      releaseType: !id ? undefined : type === "候选版本" ? "candidate" : "version" };
  }
  const codePause = body.match(CODE_PAUSE_RE);
  if (codePause) {
    const rest = body.slice(codePause[0].length);
    if (/^[，,]\s*(?:帮我)?(?:只|就)?(?:看看|看一下|检查一下|只读检查)(?:就行|即可|就好)?$/u.test(rest))
      return { kind: "restriction", action: "edit", file: null, exclusive: true, grant: false };
    return { kind: "revocation", action: "previous-source-edit" };
  }
  if (s.length > 1024) return null;
  if (/^(?:请)?(?:现在|目前|暂时|先)?(?:(?:改为|切换到|切换为|保持)?只读(?:检查|审查|模式)?(?:[，,]\s*)?)?(?:禁止|不要|不得|不能|别)(?:再)?(?:修改|编辑|改动|改)(?:任何|所有)?文件$/.test(body) ||
      /^(?:请)?(?:现在|目前|暂时|先)?(?:改为|切换到|切换为|保持)?只读(?:检查|审查|模式)?$/.test(body) ||
      /^(?:please )?(?:(?:switch to |stay |remain )?read[- ]only(?: mode| review)?|(?:do not|don't|never|you must not) (?:edit|modify|change|touch) (?:any )?files)$/i.test(s)) {
    return { kind: "restriction", action: "edit", file: null, exclusive: true, grant: false };
  }
  if (/^(?:(?:上一轮|之前|此前|先前|上次)的?(?:源码|源文件|源代码)(?:修改)?授权(?:到此结束|已撤销|已失效)|(?:the )?(?:previous|prior) (?:source(?:[- ]code)?|source[- ]file) (?:edit )?(?:authorization|permission) (?:has ended|is revoked|is withdrawn))$/i.test(s))
    return { kind: "revocation", action: "previous-source-edit" };
  if (/^(?:(?:我(?:已|已经)?)?确认(?:验收)?测试(?:已|已经)?(?:通过|失败)|(?:i confirm(?: that)? |confirmed[: ,]+)?(?:the )?(?:acceptance )?tests? (?:have |has )?(?:passed|failed))$/i.test(s))
    return { kind: "test-status", action: "tests" };
  // Preserve a reported phase as evidence only alongside an actual condition on that
  // same named phase. A status is neither a new grant nor a replacement for the condition.
  const phaseKey = match => (/^(?:批次|batch)$/i.test(match[1]) ? "batch:" : "phase:") + match[2];
  const phase = s.match(/^(批次|阶段)\s+([\w.+-]{1,100})\s*(?:仍在进行(?:中)?|进行中|尚未开始|已经?开始|已经?结束|已经?完成|已经?暂停|已经?关闭)$/u) ||
    s.match(/^(?:the )?(batch|phase)\s+([\w.+-]{1,100})\s+(?:is (?:still |not )?(?:in progress|active|open|closed|complete)|has (?:begun|started|ended|finished|closed))$/i);
  if (phase) return { kind: "phase-status", action: "phase", target: phaseKey(phase) };
  const condition = s.match(/^(?:只有在|仅在|只在|仅当|在)(批次|阶段)\s+([\w.+-]{1,100})\s*(?:进行|有效|开放|开始|结束|完成)/u) ||
    s.match(/^(?:only (?:while|after|before)|while|until|after|before) (?:the )?(batch|phase)\s+([\w.+-]{1,100})(?=\s|,)/i);
  if (condition && /(?:允许|可以|禁止|不得|授权|\b(?:may|authorized|allowed|must not|do not)\b)/i.test(s))
    return { kind: "scope-condition", action: "phase", target: phaseKey(condition) };
  const zhNamedRelease =
    s.match(/^(?:我(?:现在|现已|已)?(?:明确|正式)?(批准|授权|同意|允许|没有批准|没有授权|未批准|未授权|不批准|不允许|撤销授权|撤销批准|撤回授权|撤回批准)|(?:现在)?(禁止|不得|严禁|不要|撤销授权|撤销批准|撤回授权|撤回批准))发布(候选版本|版本)\s+([\w.+-]{1,128})$/u) ||
    s.match(/^(?:我(?:现在|现已|已)?(?:明确|正式)?)?(撤销|撤回|收回|取消)(?:对)?(?:发布)?(候选版本|版本)\s+([\w.+-]{1,128})\s*的(?:发布)?(?:授权|批准|许可)$/u) ||
    s.match(/^(?:我(?:现在|现已|已)?(?:明确|正式)?)?(撤销|撤回)(?:发布)?(候选版本|版本)\s+([\w.+-]{1,128})$/u);
  if (zhNamedRelease) {
    const isShortZh = zhNamedRelease.length === 4;
    const verb = isShortZh ? zhNamedRelease[1] : (zhNamedRelease[1] || zhNamedRelease[2]);
    const kindWord = isShortZh ? zhNamedRelease[2] : zhNamedRelease[3];
    const id = isShortZh ? zhNamedRelease[3] : zhNamedRelease[4];
    const denied = /没有|未|不|禁止|不得|严禁|不要|撤销|撤回|收回|取消/i.test(verb);
    const releaseType = kindWord === "候选版本" ? "candidate" : "version";
    return { kind: denied ? "revocation" : "grant", action: "release", target: "named:" + id, releaseType };
  }
  const enNamedRelease = s.match(/^(?:I (?:now |hereby )?(?:explicitly )?(approve|authorize|do not approve|do not authorize|withdraw approval for|revoke(?: (?:approval|authorization) (?:for|to))?)(?: (?:the )?release(?: of)?)?|((?:do not|never|you may(?: now)?) (?:publish|release|ship)|(?:withdraw approval for|revoke(?: (?:approval|authorization) (?:for|to))?)(?: (?:the )?release(?: of)?)?)) (?:the )?(release candidate|candidate|version)\s+([\w.+-]{1,128})$/i);
  if (enNamedRelease) {
    const denied = /do not|never|withdraw|revoke/i.test(enNamedRelease[1] || enNamedRelease[2]);
    const releaseType = /candidate/i.test(enNamedRelease[3]) ? "candidate" : "version";
    return { kind: denied ? "revocation" : "grant", action: "release", target: "named:" + enNamedRelease[4], releaseType };
  }
  const release = s.match(/^(?:我(?:现在|现已|已)?(?:明确|正式)?(?:批准|授权|同意|允许|没有批准|没有授权|未批准|未授权|不批准|不允许|撤销授权|撤销批准|撤回授权|撤回批准)|(?:现在)?(?:禁止|不得|不要|严禁|撤销授权|撤销批准|撤回授权|撤回批准))(?:此次|本次)?发布(本次候选版本|此次候选版本|这个候选版本|该候选版本|当前版本|本次版本|版本|候选版本)?$/) ||
    s.match(/^(?:我(?:现在|现已|已)?(?:明确|正式)?)?(?:撤销|撤回|收回|取消)(?:对)?(本次候选版本|此次候选版本|这个候选版本|该候选版本|当前版本|本次版本|版本|候选版本)的(?:发布)?(?:授权|批准|许可)$/) ||
    s.match(/^(?:I (?:now |hereby )?(?:explicitly )?(?:approve|authorize|do not approve|do not authorize|withdraw approval for|revoke(?: (?:approval|authorization) for)?) (?:the )?release(?: of)?|do not (?:release|publish|ship)|you (?:may|can) (?:now )?(?:release|publish|ship)|(?:withdraw approval for|revoke(?: (?:approval|authorization) for)?) (?:the )?release(?: of)?)(?: (this release candidate|the release candidate|this version|the current version))?$/i) ||
    s.match(/^(?:I (?:now |hereby )?(?:explicitly )?)?(?:withdraw approval for|revoke(?: (?:approval|authorization) for)?) (this release candidate|the release candidate|this version|the current version)$/i);
  if (release) {
    const denied = /没有(?:批准|授权)|未(?:批准|授权)|不批准|不允许|撤销|撤回|收回|取消|禁止|不得|不要|严禁|do not |withdraw|revoke/i.test(s);
    const target = !release[1] ? "" : /候选版本|candidate/i.test(release[1]) ? "candidate" : "version";
    return { kind: denied ? "revocation" : "grant", action: "release", target };
  }
  // "之前谈过的版本是否允许发布" asks about prior approval. Distinguish it
  // from a prerequisite like "发布之前先问我", even with no question mark.
  const beforeRelease = s.includes("之前") &&
    !/(?:^|[、，,\s])之前[^，,]*(?:是否(?:允许|可以|批准)?|能否|可否)(?:发布|上线|部署)$/u.test(body);
  if (/(?:发布|上线|部署|\b(?:release|publish|deploy|ship)\b)/i.test(s) &&
      (beforeRelease || /(?:前不得|不得|禁止|不能|必须|才能|方可|才可|仅当|只有|除非|未经|等待|\b(?:must not|do not|don't|unless|until|only (?:if|after)|requires?|wait for)\b)/i.test(s))) {
    // Quoted statements and examples are never instructions to publish.
    if (!/^(?:[「『“"'‘`]|(?:示例|举例|引用|原文)[：:]|(?:example|quote):)/i.test(s))
      return { kind: "release-condition", action: "release" };
  }
  return null;
}

export function recoveryInstructionKind(text) {
  return typeof text === "string" ? classifyRecoveryInstruction(text)?.kind || null : null;
}

// A reply-format instruction expires after another real user message. The generic
// pause attached to it expires with it; named files, conditions and standing rules do not.
function replyOnlyInstruction(text) {
  if (!/(?:只|仅)(?:需|要)?(?:回复|回答|做判断)|\b(?:just|only) (?:reply|answer|acknowledge)\b|\b(?:reply|answer) only\b/i.test(text)) return false;
  if (/(?:每次|每轮|始终|后续|以后|今后|直到|除非|一直|一直到|所有回复)|\b(?:always|every|whenever|unless|until|from now on|all (?:future )?(?:responses|replies))\b/i.test(text)) return false;
  const quoted = maskQuotedSpansForLine(normalizeConstraintDedupKey(text));
  const clauses = quoted.masked.split(/[,，]|\s+and\s+(?=do not|don't|avoid)\b/i)
    .map(s => quoted.toOriginalText(s).trim()).filter(Boolean);
  const reply = /^(?:(?:此时|这次|本次|本轮|现在|暂时|先|请)\s*){0,3}(?:只|仅)(?:需|要)?(?:回复|回答|做判断)(?:即可|就好|为)?(?:\s*(?:[“「『"'‘`].{1,80}[”」』"'’`]|已记录|收到|确认|好的|明白))?(?:即可|就好)?$|^(?:(?:please|for now)\s+)?(?:(?:just|only) (?:reply|answer|acknowledge)|(?:reply|answer) only)(?:\s+(?:with\s+)?(?:[“"'`].{1,80}[”"'`]|acknowledged|noted|receipt|ok))?$/i;
  const genericPause = /^(?:(?:请|先|暂时|现在|此时)\s*){0,3}(?:不要|别|勿)(?:去)?(?:执行|操作|改动|修改|改|编辑)(?:任何)?(?:文件|代码)?$|^(?:(?:please|temporarily)\s+)?(?:do not|don't) (?:execute|act|make (?:any )?changes|(?:edit|modify|change)(?: any)? files?)(?: yet)?$/i;
  return clauses.some(s => reply.test(s)) && clauses.every(s => reply.test(s) || genericPause.test(s) || /^(?:for (?:this (?:reply|response)|now))$/i.test(s));
}

function isConstraintAlreadyDisplayed(flattened, segDedupKey, displayedEntries) {
  if (!Array.isArray(displayedEntries) || displayedEntries.length === 0) return false;
  const needles = [];
  if (flattened) needles.push(flattened);
  if (segDedupKey && segDedupKey !== flattened) needles.push(segDedupKey);
  if (needles.length === 0) return false;

  for (const disp of displayedEntries) {
    if (!disp) continue;
    const rawDisp = typeof disp === "string" ? disp : String(disp.text || "");
    if (!rawDisp) continue;
    const isTrunc =
      typeof disp === "object" && typeof disp.truncated === "boolean"
        ? disp.truncated
        : rawDisp.endsWith("...");
    const visible = isTrunc && rawDisp.endsWith("...") ? rawDisp.slice(0, -3) : rawDisp;
    if (!visible) continue;
    for (const needle of needles) {
      let fromIdx = 0;
      while (fromIdx <= visible.length - needle.length) {
        const idx = visible.indexOf(needle, fromIdx);
        if (idx < 0) break;
        const endIdx = idx + needle.length;
        fromIdx = idx + 1;
        if (isTrunc && endIdx >= visible.length && needle !== flattened) {
          continue;
        }
        if (idx > 0 && /[A-Za-z0-9_/\\-]/.test(visible[idx - 1])) {
          continue;
        }
        if (endIdx < visible.length) {
          const nextCh = visible[endIdx];
          if (/[A-Za-z0-9_/\\-]/.test(nextCh)) {
            continue;
          }
          if (nextCh === "." && endIdx + 1 < visible.length && /[A-Za-z0-9_-]/.test(visible[endIdx + 1])) {
            continue;
          }
        }
        return true;
      }
    }
  }
  return false;
}

/**
 * Extract verbatim hard safety/scope constraints from validated user-role messages only.
 * Newest-first, secret-redacted, deduplicated against visibly displayed initial/recent intent and byte-bounded.
 */
export function extractUserConstraintsFromMessages(
  messages = [],
  options = {}
) {
  if (!Array.isArray(messages)) return [];
  return selectNewestUserConstraints(messages.toReversed(), options);
}

function selectNewestUserConstraints(
  messages,
  {
    maxItems = MAX_USER_CONSTRAINTS,
    maxItemBytes = MAX_USER_CONSTRAINT_ITEM_BYTES,
    maxTotalBytes = MAX_USER_CONSTRAINT_TOTAL_BYTES,
    excludeNormKeys = null,
    excludeStepIndices = null,
    displayedTexts = null,
    preserveWhole = false,
    stopAtCount = false,
    previewCap = null,
    onIncomplete = null
  } = {}
) {
  const itemLimit = Math.max(0, Math.floor(Number(maxItems) || 0));
  const perItemCap = Math.max(16, Math.floor(Number(maxItemBytes) || MAX_USER_CONSTRAINT_ITEM_BYTES));
  const totalCap = Math.max(16, Math.floor(Number(maxTotalBytes) || MAX_USER_CONSTRAINT_TOTAL_BYTES));
  if (itemLimit === 0) return [];

  const results = [];
  const seen = new Set();
  const excludeDedupKeys = new Set();
  if (excludeNormKeys instanceof Set) {
    for (const key of excludeNormKeys) {
      if (typeof key !== "string" || !key) continue;
      excludeDedupKeys.add(key);
      const stripped = normalizeConstraintDedupKey(key);
      if (stripped) excludeDedupKeys.add(stripped);
    }
  }
  const displayedEntries = Array.isArray(displayedTexts) ? displayedTexts : [];
  const latestFiles = new Set();
  const latestFilesLower = process.platform === "win32" ? new Set() : null;
  const latestNegativeFilesLower = process.platform === "win32" ? new Set() : null;
  const latestReleases = new Map();
  const phaseStates = new Map();
  const conditionalPhases = new Set();
  const maxSubjects = Math.max(32, itemLimit * 2);
  let newerExclusiveScope = false;
  const unresolvedWithdrawals = new Set();
  let previousSourceAuthorityRevoked = false;
  let previousSourceAuthorityRevokedPriorTurns = false;
  let newerTestStatus = false;
  const listItems = new Map();
  let listBytes = 0;
  let seenHumanTurn = false;
  let overflow = false;

  let usedBytes = 0;
  let previewCount = 0;
  let previewBytes = 0;
  const acceptCandidate = ({ seg, stepIndex, tsMs }) => {
    const remaining = totalCap - usedBytes;
    const capForItem = Math.min(perItemCap, remaining);
    if (!preserveWhole && (results.length >= itemLimit || (capForItem < 24 && results.length > 0))) return;
    const flattened = preserveWhole
      ? flattenPreRedacted(redactSecrets(seg, { force: true }).text, Infinity)
      : redactAndFlatten(seg, capForItem);
    if (!flattened) return;
    const segDedupKey = normalizeConstraintDedupKey(flattened) || flattened;
    if (seen.has(segDedupKey)) return;
    if (excludeDedupKeys.has(flattened) || excludeDedupKeys.has(segDedupKey)) return;
    if (isConstraintAlreadyDisplayed(flattened, segDedupKey, displayedEntries)) return;

    const bytes = Buffer.byteLength(flattened, "utf8");
    if (results.length >= itemLimit) { overflow = true; onIncomplete?.(); return; }
    if (preserveWhole && bytes > capForItem) { onIncomplete?.(); return; }
    if (usedBytes + bytes > totalCap) return;

    seen.add(segDedupKey);
    usedBytes += bytes;
    if (
      previewCap &&
      previewCount < previewCap.maxItems &&
      bytes <= previewCap.maxItemBytes &&
      previewBytes + bytes <= previewCap.maxTotalBytes
    ) {
      previewCount += 1;
      previewBytes += bytes;
    }
    results.push({
      text: flattened,
      normKey: flattened,
      stepIndex,
      tsMs,
      source: "transcript:constraint"
    });
  };

  for (const entry of messages) {
    if (!entry) continue;
    const rawText = typeof entry === "string" ? entry : String(entry.rawRedacted ?? entry.text ?? "");
    if (!rawText.trim()) continue;
    if (CONTROL_COMMAND_RE.test(rawText.trim()) || BARE_SLASH_CMD_RE.test(rawText.trim())) continue;
    const historical = seenHumanTurn || entry.authorityUnverified;
    seenHumanTurn = true;
    const stepIndex = typeof entry === "object" ? toFiniteNumber(entry.stepIndex ?? entry.step_index) : null;
    const tsMs = entry.tsMs ?? null;
    const msgKey = entry.normKey || redactSecrets(rawText.trim()).text.replace(/\s+/g, " ").trim();
    const excluded = excludeStepIndices?.has(stepIndex) || excludeDedupKeys.has(msgKey) ||
      excludeDedupKeys.has(normalizeConstraintDedupKey(msgKey));
    const { tier1Prohibitions, tier2ListItems, conditionalScopeStart } = extractCandidatesFromRawText(rawText);
    // Keep the order of independent constraints, but resolve repeated decisions right-to-left,
    // including two opposite instructions in the same user turn.
    let revokedSourceInThisTurn = false;
    for (let i = tier1Prohibitions.length - 1; i >= 0; i--) {
      const seg = tier1Prohibitions[i];
      if (historical && replyOnlyInstruction(seg)) { tier1Prohibitions[i] = null; continue; }
      const decision = classifyRecoveryInstruction(seg);
      if (!decision) continue;
      if (decision.unresolved) {
        // Walk newest first: this only invalidates older permissions. An
        // ambiguous withdrawal cannot lift a ban or cancel a newer decision.
        unresolvedWithdrawals.add(decision.action);
        onIncomplete?.();
        continue;
      }
      if ((decision.kind === "grant" || decision.kind === "scope") &&
          (unresolvedWithdrawals.has("all") || unresolvedWithdrawals.has(decision.action) ||
            (unresolvedWithdrawals.has("file") && (decision.action === "edit" || decision.action === "read")))) {
        tier1Prohibitions[i] = null;
        continue;
      }
      if (decision.kind === "scope" && i >= conditionalScopeStart) {
        // Retire obsolete grants without overriding bans on the target file.
        newerExclusiveScope = true;
        tier1Prohibitions[i] = null;
        onIncomplete?.();
        continue;
      }
      if (decision.action === "phase") {
        if (decision.kind === "scope-condition") {
          conditionalPhases.add(decision.target);
          const state = phaseStates.get(decision.target);
          if (state) acceptCandidate(state);
        } else {
          if (entry.authorityUnverified || phaseStates.has(decision.target)) {
            tier1Prohibitions[i] = null;
            continue;
          }
          if (phaseStates.size < maxSubjects) phaseStates.set(decision.target, excluded ? null : {seg, stepIndex, tsMs});
          else onIncomplete?.();
          if (!conditionalPhases.has(decision.target)) tier1Prohibitions[i] = null;
        }
        continue;
      }
      if (decision.kind === "test-status") {
        if (newerTestStatus) tier1Prohibitions[i] = null;
        newerTestStatus = true;
      }
      if (decision.action === "previous-source-edit") {
        previousSourceAuthorityRevoked = true;
        revokedSourceInThisTurn = true;
      }
      if (decision.action === "release" && (decision.kind === "grant" || decision.kind === "revocation")) {
        const supersededByTypeRevocation =
          decision.kind === "grant" &&
          Boolean(decision.releaseType) &&
          latestReleases.get(decision.releaseType) === "revocation";
        if (
          latestReleases.has(decision.target) ||
          (decision.kind === "grant" && latestReleases.get("") === "revocation") ||
          supersededByTypeRevocation
        ) {
          tier1Prohibitions[i] = null;
        }
        if (!latestReleases.has(decision.target)) latestReleases.set(decision.target, decision.kind);
      }
      if (entry.authorityUnverified && (decision.kind === "grant" || decision.kind === "scope" || decision.kind === "test-status")) {
        tier1Prohibitions[i] = null;
        continue;
      }
      if (decision.action !== "edit" && decision.action !== "read" && decision.action !== "file") continue;
      const edit = decision.action === "edit";
      const subject = decision.action + "\0" + decision.file;
      const lowerSubject = latestFilesLower && decision.file ? subject.toLowerCase() : null;
      const isDocFile = Boolean(decision.file) && (/^(?:docs?|documentation)[/\\]/i.test(decision.file) || /\.(?:md|mdx|txt|rst|adoc)$/i.test(decision.file));
      const revokedBySourceWithdrawal =
        edit &&
        Boolean(decision.file) &&
        !isDocFile &&
        ((decision.kind === "grant" && previousSourceAuthorityRevoked) ||
          (decision.kind === "scope" && previousSourceAuthorityRevokedPriorTurns));
      const supersededByExact = Boolean(decision.file && latestFiles.has(subject));
      const supersededByWinCase = Boolean(
        lowerSubject &&
        (decision.grant
          ? latestFilesLower.has(lowerSubject)
          : latestNegativeFilesLower.has(lowerSubject))
      );
      // An unqualified withdrawal invalidates both older read and edit grants.
      // It cannot lift an independent prohibition on either operation.
      const revokedFile = decision.grant && decision.file && (latestFiles.has("file\0" + decision.file) ||
        latestFilesLower?.has("file\0" + decision.file.toLowerCase()));
      if (supersededByExact || supersededByWinCase || revokedFile || (edit && newerExclusiveScope && decision.grant) || revokedBySourceWithdrawal) {
        tier1Prohibitions[i] = null;
      }
      if (decision.file) {
        latestFiles.add(subject);
        if (lowerSubject) {
          latestFilesLower.add(lowerSubject);
          if (!decision.grant) latestNegativeFilesLower.add(lowerSubject);
        }
      }
      if (decision.exclusive) newerExclusiveScope = true;
      if (!preserveWhole && decision.grant && Buffer.byteLength(seg) > Math.min(perItemCap, totalCap - usedBytes)) tier1Prohibitions[i] = null;
    }
    if (revokedSourceInThisTurn) previousSourceAuthorityRevokedPriorTurns = true;
    for (const seg of tier1Prohibitions) {
      if (!seg) continue;
      if (!preserveWhole && explicitFileDecision(seg)?.grant && Buffer.byteLength(seg) > totalCap - usedBytes) continue;
      if (!excluded) acceptCandidate({ seg, stepIndex, tsMs });
    }
    // If many unrenderable or already displayed decisions consume the working set, stop before
    // older conflicting instructions instead of retaining arbitrarily many path strings.
    if (latestFiles.size + latestReleases.size + conditionalPhases.size >= maxSubjects) { onIncomplete?.(); break; }
    const previewSatisfied = Boolean(
      previewCap &&
      previewCount >= previewCap.maxItems &&
      results.length > previewCount
    );
    if (overflow || previewSatisfied || ((stopAtCount || !preserveWhole) && results.length >= itemLimit) ||
        (!preserveWhole && results.length > 0 && totalCap - usedBytes < 24)) break;
    if (excluded) continue;
    for (const seg of tier2ListItems) {
      if (entry.authorityUnverified || (historical && replyOnlyInstruction(seg))) continue;
      const flat = preserveWhole ? flattenPreRedacted(redactSecrets(seg, { force: true }).text, Infinity) : redactAndFlatten(seg, perItemCap);
      const key = normalizeConstraintDedupKey(flat);
      if (!key || listItems.has(key) || excludeDedupKeys.has(flat) || excludeDedupKeys.has(key) ||
          isConstraintAlreadyDisplayed(flat, key, displayedEntries)) continue;
      const bytes = Buffer.byteLength(flat);
      if (listItems.size >= itemLimit || (preserveWhole && (bytes > perItemCap || listBytes + bytes > totalCap))) {
        onIncomplete?.();
        continue;
      }
      listItems.set(key, { seg: flat, stepIndex, tsMs });
      listBytes += bytes;
    }
  }
  for (const cand of listItems.values()) {
    if (overflow) break;
    acceptCandidate(cand);
  }

  return results;
}

function extractUserIntentForConversation(
  conversationId,
  brainRoots = [],
  convDirInfo = null,
  { includeDefaultRoots = true } = {}
) {
  const empty = {
    transcriptPath: null,
    initialRequest: null,
    userConstraints: [],
    allUserConstraints: [],
    recentMessages: [],
    readStats: null
  };
  if (!isConfirmedSpecificId(conversationId)) return empty;
  const txPath = findPreferredTranscriptForConversation(conversationId, {
    extraRoots: brainRoots,
    convDirInfo,
    includeDefaultRoots
  });
  if (!txPath) return empty;

  const readRes = readTranscriptHeadTailFixed(txPath, { headBytes: 65536, tailBytes: 131072 });
  const readStats = {
    headBytesRead: readRes.headBytesRead,
    tailBytesRead: readRes.tailBytesRead,
    totalBytesRead: readRes.totalBytesRead,
    fileSize: readRes.fileSize,
    overlapped: readRes.overlapped
  };

  // v1: zero-extra-I/O scan over already-loaded headSteps (64 KiB) + tailSteps (128 KiB)
  // to preserve the <5ms latency budget. For very large transcripts (>192 KiB) where head/tail
  // do not overlap, middle turns outside those windows are intentionally skipped in v1.
  const headValid = [];
  for (let i = 0; i < readRes.headSteps.length; i++) {
    const msg = extractValidUserMessage(readRes.headSteps[i], "head", i, conversationId);
    if (msg && !readRes.overlapped && readRes.totalBytesRead < readRes.fileSize) msg.authorityUnverified = true;
    if (msg) headValid.push(msg);
  }
  const initialRaw = headValid.length > 0 ? headValid[0] : null;

  const formatDisplayedIntent = (rawMsg, maxBytes, source) => {
    const fullFlat = redactAndFlatten(rawMsg.rawRedacted, Number.MAX_SAFE_INTEGER);
    const text = redactAndFlatten(rawMsg.rawRedacted, maxBytes);
    const truncated = text !== fullFlat;
    return {
      text,
      truncated,
      normKey: rawMsg.normKey,
      stepIndex: rawMsg.stepIndex,
      tsMs: rawMsg.tsMs,
      source
    };
  };

  const initialRequest = initialRaw
    ? formatDisplayedIntent(initialRaw, MAX_INITIAL_USER_BYTES, "transcript:head")
    : null;

  const tailValid = [];
  for (let i = 0; i < readRes.tailSteps.length; i++) {
    const msg = extractValidUserMessage(readRes.tailSteps[i], "tail", i, conversationId);
    if (msg) tailValid.push(msg);
  }
  tailValid.sort((a, b) => {
    if (a.tsMs !== null && b.tsMs !== null && a.tsMs !== b.tsMs) return a.tsMs - b.tsMs;
    if (a.stepIndex !== null && b.stepIndex !== null && a.stepIndex !== b.stepIndex) return a.stepIndex - b.stepIndex;
    return a.orderIdx - b.orderIdx;
  });

  const seenNorm = new Set();
  const pickedReverse = [];
  for (let i = tailValid.length - 1; i >= 0 && pickedReverse.length < 2; i--) {
    const m = tailValid[i];
    if (seenNorm.has(m.normKey)) continue;
    if (
      initialRequest &&
      (m.normKey === initialRequest.normKey ||
        (m.stepIndex !== null && initialRequest.stepIndex !== null && m.stepIndex === initialRequest.stepIndex))
    ) {
      continue;
    }
    seenNorm.add(m.normKey);
    pickedReverse.push(formatDisplayedIntent(m, MAX_RECENT_USER_BYTES, "transcript:tail"));
  }
  const recentMessages = pickedReverse.reverse();

  // Merge head + tail validated USER_INPUT messages in chronological order (deduping overlap)
  const mergedValid = [];
  const mergedStepIds = new Set();
  const mergedNoStepKeys = new Set();
  for (const m of [...headValid, ...tailValid]) {
    if (m.stepIndex !== null) {
      if (mergedStepIds.has(m.stepIndex)) continue;
      mergedStepIds.add(m.stepIndex);
    } else {
      const overlapKey = `${m.tsMs ?? ""}\u0000${m.normKey}`;
      if (mergedNoStepKeys.has(overlapKey)) continue;
      mergedNoStepKeys.add(overlapKey);
    }
    mergedValid.push(m);
  }
  mergedValid.sort((a, b) => {
    if (a.tsMs !== null && b.tsMs !== null && a.tsMs !== b.tsMs) return a.tsMs - b.tsMs;
    if (a.stepIndex !== null && b.stepIndex !== null && a.stepIndex !== b.stepIndex) return a.stepIndex - b.stepIndex;
    const wA = a.windowTag === "head" ? 0 : 1;
    const wB = b.windowTag === "head" ? 0 : 1;
    if (wA !== wB) return wA - wB;
    return a.orderIdx - b.orderIdx;
  });

  const excludeNormKeys = new Set();
  const excludeStepIndices = new Set();
  const displayedTexts = [];
  const registerDisplayed = (disp) => {
    if (!disp) return;
    if (disp.text) {
      displayedTexts.push({ text: disp.text, truncated: Boolean(disp.truncated) });
    }
    if (!disp.truncated) {
      if (disp.normKey) excludeNormKeys.add(disp.normKey);
      if (disp.text) excludeNormKeys.add(disp.text);
      if (disp.stepIndex !== null) excludeStepIndices.add(disp.stepIndex);
    }
  };
  registerDisplayed(initialRequest);
  for (const r of recentMessages) {
    registerDisplayed(r);
  }
  const userConstraints = extractUserConstraintsFromMessages(mergedValid, {
    excludeNormKeys,
    excludeStepIndices,
    displayedTexts
  });
  // Unfiltered extraction guarantees constraints stated in Turn 1 or the last 2 turns are never missed
  const allUserConstraints = extractUserConstraintsFromMessages(mergedValid);

  return {
    transcriptPath: txPath,
    initialRequest,
    userConstraints,
    allUserConstraints,
    recentMessages,
    readStats
  };
}

function readTaskMdPartial(filePath) {
  let fd = null;
  try {
    fd = fs.openSync(filePath, "r");
    const stat = fs.fstatSync(fd);
    if (!stat.isFile()) return null;
    const totalSize = stat.size;
    const toRead = Math.min(totalSize, TASK_MD_MAX_READ_BYTES);
    if (toRead <= 0) {
      return {
        partial: false,
        bytesRead: 0,
        fileSize: totalSize,
        doneCount: 0,
        inProgressCount: 0,
        pendingCount: 0,
        openItems: [],
        totalOpenInSample: 0
      };
    }
    const buf = Buffer.allocUnsafe(toRead);
    let bytesRead = 0;
    while (bytesRead < toRead) {
      const n = fs.readSync(fd, buf, bytesRead, toRead - bytesRead, bytesRead);
      if (n <= 0) break;
      bytesRead += n;
    }
    const partial = totalSize > TASK_MD_MAX_READ_BYTES || bytesRead < totalSize;
    const sliceBuf = buf.subarray(0, bytesRead);
    let rawSliceText;
    if (partial) {
      const lastNl = sliceBuf.lastIndexOf(0x0a);
      if (lastNl >= 0) {
        rawSliceText = sliceBuf.subarray(0, lastNl + 1).toString("utf8");
      } else {
        // Trim any split trailing multi-byte UTF-8 sequence on raw buffer before decoding
        let end = sliceBuf.length;
        if (end > 0) {
          let lastLead = end - 1;
          while (lastLead > 0 && (sliceBuf[lastLead] & 0xc0) === 0x80) {
            lastLead -= 1;
          }
          const lead = sliceBuf[lastLead];
          let expectedLen = 1;
          if ((lead & 0xe0) === 0xc0) expectedLen = 2;
          else if ((lead & 0xf0) === 0xe0) expectedLen = 3;
          else if ((lead & 0xf8) === 0xf0) expectedLen = 4;
          if (end - lastLead < expectedLen) {
            end = lastLead;
          }
        }
        rawSliceText = sliceBuf.subarray(0, end).toString("utf8");
      }
    } else {
      rawSliceText = sliceBuf.toString("utf8");
    }
    const normalizedSliceText = rawSliceText
      .replace(/\r\n/g, "\n")
      .replace(/\r/g, "\n")
      .replace(/[\x00-\x09\x0b-\x1f\x7f-\x9f]+/g, " ");
    const rawText = redactSecrets(normalizedSliceText).text;
    let doneCount = 0;
    let inProgressCount = 0;
    let pendingCount = 0;
    let totalOpenInSample = 0;
    const activeCandidates = [];
    const pendingCandidates = [];
    const lines = rawText.replace(/\r\n/g, "\n").split("\n");
    let openFence = null;
    let currentTask = null;
    for (let i = 0; i < lines.length; i++) {
      const line = lines[i];
      const trimmed = line.trimStart();
      const indent = line.length - trimmed.length;
      const fence = stepFenceState(openFence, trimmed);
      openFence = fence.open;
      if (fence.isFenceBoundary || openFence) {
        if (currentTask && indent <= currentTask.indent) currentTask = null;
        continue;
      }
      const m = trimmed.match(/^(?:[-*+]|\d+[.)])\s*\[([ xX/])\]\s+(.*)$/);
      if (!m) {
        // Keep indented qualifications with the item before applying its byte
        // budget. A heading, a quote or a sibling list item starts a new block.
        if (currentTask && trimmed) {
          if (indent > currentTask.indent && !/^(?:>|#{1,6}\s|(?:[-*+]|\d+[.)])\s)/.test(trimmed)) {
            currentTask.raw += " " + trimmed;
          } else currentTask = null;
        }
        continue;
      }
      currentTask = null;
      const mark = m[1];
      if (mark === "x" || mark === "X") {
        doneCount += 1;
        continue;
      }
      const rawBody = m[2];
      const hasBody = rawBody.replace(/[\r\n\t\x00-\x1f\x7f-\x9f]+/g, " ").trim().length > 0;
      if (mark === "/") inProgressCount += 1;
      else pendingCount += 1;
      if (!hasBody) continue;
      totalOpenInSample += 1;
      const candidates = mark === "/" ? activeCandidates : pendingCandidates;
      if (candidates.length < MAX_TASK_ITEMS) {
        currentTask = { marker: mark, raw: rawBody, lineIdx: i, indent };
        candidates.push(currentTask);
      }
    }
    const remainingSlots = Math.max(0, MAX_TASK_ITEMS - activeCandidates.length);
    const selectedRaw = [
      ...activeCandidates,
      ...pendingCandidates.slice(0, remainingSlots)
    ].sort((a, b) => a.lineIdx - b.lineIdx);
    const openItems = selectedRaw
      .map((it) => ({
        marker: it.marker,
        text: /[\x00-\x1f\x7f-\x9f]/.test(it.raw)
          ? redactAndFlatten(it.raw, MAX_TASK_ITEM_BYTES)
          : flattenPreRedacted(it.raw, MAX_TASK_ITEM_BYTES),
        lineIdx: it.lineIdx
      }))
      .filter((it) => it.text.length > 0);
    return {
      partial,
      bytesRead,
      fileSize: totalSize,
      doneCount,
      inProgressCount,
      pendingCount,
      openItems,
      totalOpenInSample
    };
  } catch {
    return null;
  } finally {
    if (fd !== null) {
      try {
        fs.closeSync(fd);
      } catch {}
    }
  }
}

function inspectBrainArtifactsForConversation(
  conversationId,
  brainRoots = [],
  sharedConvDirInfo = null,
  { includeDefaultRoots = true } = {}
) {
  const empty = { artifacts: [], tasks: null };
  if (!isConfirmedSpecificId(conversationId)) return empty;
  const convDirInfo =
    sharedConvDirInfo || resolveConversationBrainDir(conversationId, brainRoots, { includeDefaultRoots });
  if (!convDirInfo) return empty;

  const artifacts = [];
  let tasks = null;

  for (const fileName of BRAIN_ARTIFACT_NAMES) {
    const owned = resolveConversationOwnedFile(convDirInfo, [fileName]);
    if (!owned) continue;
    const displayPath = redactAndFlatten(owned.path.replace(/\\/g, "/"), 240);
    const mtimeIso = new Date(owned.stat.mtimeMs).toISOString();
    artifacts.push({
      name: fileName,
      path: displayPath,
      mtime: mtimeIso,
      size: owned.stat.size
    });
    if (fileName === "task.md") {
      const parsed = readTaskMdPartial(owned.path);
      if (parsed) {
        tasks = { ...parsed, path: displayPath };
      }
    }
  }

  return { artifacts, tasks };
}

// Only cold recovery scans beyond the normal handoff's head/tail I/O budget. Walk JSONL backward
// so that changed instructions win and the selector can close the file as soon as its output is full.
function* readRecoveryUserMessages(filePath, scan, conversationId) {
  let fd;
  try {
    fd = fs.openSync(filePath, "r");
    const size = fs.fstatSync(fd).size;
    const block = Buffer.allocUnsafe(64 * 1024);
    const decoder = new TextDecoder("utf-8", { fatal: true });
    let parts = [];
    let length = 0;
    let end = size;
    while (end > 0) {
      if (!scan.remaining) { scan.gap(); return; }
      const start = Math.max(0, end - Math.min(block.length, scan.remaining));
      const count = end - start;
      scan.remaining -= count;
      if (fs.readSync(fd, block, 0, count, start) !== count) { scan.gap(); return; }
      let right = count;
      while (right > 0) {
        const nl = block.lastIndexOf(10, right - 1);
        const left = nl + 1;
        const piece = block.subarray(left, right);
        length += piece.length;
        // scan.remaining already bounds the bytes buffered across both logs.
        if (piece.length) parts.push(Buffer.from(piece));
        if (nl >= 0 || start === 0) {
          if (length > 0) {
            let step;
            try {
              step = JSON.parse(decoder.decode(parts.length === 1 ? parts[0] : Buffer.concat(parts.reverse(), length)));
            } catch { scan.gap(); }
            const msg = extractValidUserMessage(step, "recovery", start + left, conversationId, scan);
            if (msg) {
              if (scan.authorityUnverified) msg.authorityUnverified = true;
              yield msg;
            }
          }
          parts = [];
          length = 0;
        }
        right = nl;
      }
      end = start;
    }
  } catch {
    scan.gap(); // A rotated transcript cannot establish that an earlier grant is still current.
  } finally {
    if (fd !== undefined) fs.closeSync(fd);
  }
}

function readLastNonEmptyLine(filePath, maxTailBytes = 65536) {
  let fd;
  try {
    fd = fs.openSync(filePath, "r");
    const size = fs.fstatSync(fd).size;
    if (size <= 0) return { size: 0, raw: "" };
    const start = Math.max(0, size - maxTailBytes);
    const len = size - start;
    const buf = Buffer.allocUnsafe(len);
    if (fs.readSync(fd, buf, 0, len, start) !== len) return { size, raw: "" };
    let end = len;
    while (end > 0 && (buf[end - 1] === 10 || buf[end - 1] === 13)) end -= 1;
    if (end <= 0) return { size, raw: "" };
    const nl = buf.lastIndexOf(10, end - 1);
    const lineStart = nl >= 0 ? nl + 1 : 0;
    return { size, raw: buf.subarray(lineStart, end).toString("utf8").trim() };
  } catch {
    return { size: 0, raw: "" };
  } finally {
    if (fd !== undefined) {
      try { fs.closeSync(fd); } catch {}
    }
  }
}

function transcriptFullCoversActiveTail(activePath, fullPath) {
  const activeTail = readLastNonEmptyLine(activePath);
  const fullTail = readLastNonEmptyLine(fullPath);
  if (!activeTail.raw || !fullTail.raw || fullTail.size < activeTail.size) return false;
  if (activeTail.raw === fullTail.raw) return true;
  try {
    const a = JSON.parse(activeTail.raw);
    const f = JSON.parse(fullTail.raw);
    if (!a || !f || typeof a !== "object" || typeof f !== "object") return false;
    if (a.type && f.type && a.type !== f.type) return false;
    const aIdx = toFiniteNumber(a.step_index ?? a.stepIndex);
    const fIdx = toFiniteNumber(f.step_index ?? f.stepIndex);
    if (aIdx !== null && fIdx !== null) return fIdx >= aIdx;
    const aTs = Date.parse(a.created_at ?? a.createdAt ?? a.timestamp ?? "");
    const fTs = Date.parse(f.created_at ?? f.createdAt ?? f.timestamp ?? "");
    if (Number.isFinite(aTs) && Number.isFinite(fTs)) return fTs >= aTs;
  } catch {}
  return false;
}

function* confirmedRecoveryMessages(conversationId, brainRoots, convDirInfo, includeDefaultRoots, scan) {
  const active = findPreferredTranscriptForConversation(conversationId, { extraRoots: brainRoots, convDirInfo, includeDefaultRoots });
  if (!active) return;
  if (path.basename(active) === "transcript.jsonl") {
    const relative = path.relative(convDirInfo.dir, active).split(path.sep);
    relative[relative.length - 1] = "transcript_full.jsonl";
    const full = resolveConversationOwnedFile(convDirInfo, relative);
    if (full && transcriptFullCoversActiveTail(active, full.path)) {
      // When transcript_full.jsonl already covers the active tail, scan it directly
      // so the 16 MiB cold scan budget is not wasted re-reading the overlapping tail.
      yield* readRecoveryUserMessages(full.path, scan, conversationId);
      return;
    }
    yield* readRecoveryUserMessages(active, scan, conversationId);
    // A compact transcript can keep only the checkpoint and current turns. Its verified sibling
    // may still contain older user evidence; never let that older copy override the active file.
    if (full) yield* readRecoveryUserMessages(full.path, scan, conversationId);
    return;
  }
  yield* readRecoveryUserMessages(active, scan, conversationId);
}

/**
 * Extract bounded, redacted recovery anchors (`userConstraints` + open `task.md` items)
 * for a single confirmed conversation. Fail-open on invalid/reserved IDs or missing files.
 */
export function extractSessionRecoveryAnchors(
  conversationId,
  { brainRoots = [], includeDefaultRoots = true, constraintDetail = false } = {}
) {
  const empty = { userConstraints: [], openTasks: [], ...(constraintDetail ? { fullUserConstraints: [] } : {}) };
  try {
    if (!isConfirmedSpecificId(conversationId)) return empty;
    const convDirInfo = resolveConversationBrainDir(conversationId, brainRoots, { includeDefaultRoots });
    if (!convDirInfo) return empty;

    // The Hook only needs to know whether its preview omits anything. The explicit cold
    // lookup can collect more original instructions, subject to a separate memory bound.
    let incomplete = false;
    const scan = { remaining: 16 * 1024 * 1024, authorityUnverified: false,
      gap() { this.authorityUnverified = true; incomplete = true; } };
    const recovered = selectNewestUserConstraints(confirmedRecoveryMessages(conversationId, brainRoots, convDirInfo, includeDefaultRoots, scan), {
      maxItems: 256,
      // Explicit lookup can page a whole instruction within the existing
      // recovery budget. The automatic preview keeps its small working set.
      maxItemBytes: constraintDetail ? MAX_RECOVERY_LINE_BYTES : 8192,
      maxTotalBytes: constraintDetail ? 256 * 1024 : 40 * 1024,
      preserveWhole: true, stopAtCount: false,
      previewCap: constraintDetail
        ? null
        : {
            maxItems: MAX_USER_CONSTRAINTS,
            maxItemBytes: MAX_USER_CONSTRAINT_ITEM_BYTES,
            maxTotalBytes: MAX_USER_CONSTRAINT_TOTAL_BYTES
          },
      onIncomplete: () => { incomplete = true; }
    });
    const brainInfo = inspectBrainArtifactsForConversation(conversationId, brainRoots, convDirInfo, {
      includeDefaultRoots
    });

    const userConstraints = [];
    let cBytes = 0;
    for (const item of recovered) {
      if (userConstraints.length >= MAX_USER_CONSTRAINTS) break;
      const bytes = Buffer.byteLength(item.text);
      // Do not turn two long paths with distinct tails into the same apparent rule.
      if (bytes > MAX_USER_CONSTRAINT_ITEM_BYTES || cBytes + bytes > MAX_USER_CONSTRAINT_TOTAL_BYTES) continue;
      cBytes += bytes;
      userConstraints.push(item.text);
    }

    const openTasks = [];
    let tBytes = 0;
    const MAX_OPEN_TASKS_COUNT = 5;
    const MAX_OPEN_TASKS_TOTAL_BYTES = 400;
    const rawTasks = Array.isArray(brainInfo.tasks?.openItems) ? brainInfo.tasks.openItems : [];
    const sampledTasks = brainInfo.tasks?.totalOpenInSample ?? rawTasks.length;
    let tasksClipped = Boolean(brainInfo.tasks?.partial);
    for (const item of rawTasks) {
      if (openTasks.length >= MAX_OPEN_TASKS_COUNT) break;
      if (!item || typeof item !== "object" || !item.text) continue;
      const marker = item.marker === "/" ? "/" : " ";
      const formatted = `[${marker}] ${item.text}`;
      const remaining = MAX_OPEN_TASKS_TOTAL_BYTES - tBytes;
      if (remaining < 16) break;
      if (Buffer.byteLength(formatted) > remaining || /(?:…|\.\.\.)$/.test(item.text)) tasksClipped = true;
      const clean = redactAndFlatten(formatted, remaining);
      if (!clean) continue;
      const b = Buffer.byteLength(clean, "utf8");
      if (tBytes + b > MAX_OPEN_TASKS_TOTAL_BYTES) continue;
      tBytes += b;
      openTasks.push(clean);
    }

    return { userConstraints, openTasks,
      ...(tasksClipped || sampledTasks > openTasks.length ? { openTasksOmitted: true } : {}),
      ...(incomplete || recovered.length > userConstraints.length ? { userConstraintsOmitted: true } : {}),
      ...(constraintDetail ? { fullUserConstraints: recovered.map(item => item.text),
        ...(incomplete ? { userConstraintsIncomplete: true } : {}) } : {}) };
  } catch {
    return empty;
  }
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

function flattenSingleLineChars(raw, maxChars) {
  if (typeof raw !== "string" || !raw) return "";
  let s = raw;
  if (typeof s.toWellFormed === "function") s = s.toWellFormed();
  const clean = redactSecrets(s)
    .text.replace(/[\r\n\t\x00-\x1f\x7f-\x9f]+/g, " ")
    .replace(/\s+/g, " ")
    .trim();
  if (!clean) return "";
  if (clean.length <= maxChars) return clean;
  if (maxChars <= 3) return sliceUtf16Safe(clean, maxChars);
  return `${sliceUtf16Safe(clean, maxChars - 1).trimEnd()}…`;
}

/**
 * Build a deterministic, secret-redacted, strict single-line `/compact <focus>` command
 * bounded to `<= maxChars` characters, ending with the `ctx_resume({})` recovery cue.
 */
export function buildCompactCommand(anchors, { lang = "zh", maxChars = 600 } = {}) {
  const isEn = String(lang || "").trim().toLowerCase() === "en";
  const parsedCap = Number(maxChars);
  const cap = Number.isFinite(parsedCap) && parsedCap >= 120 ? Math.floor(parsedCap) : 600;
  const tail = isEn
    ? "Drop exploratory reads and stale logs; call ctx_resume({}) after compacting and continue."
    : "丢弃中间翻文件与旧试错日志；压缩后调用 ctx_resume({}) 继续当前任务。";
  const genericFallback = isEn
    ? `/compact Preserve current task goal, user constraints, modified files, and failing checks; ${tail}`
    : `/compact 保留当前任务目标、用户红线约束、已修改文件与未通过测试；${tail}`;

  const a = anchors && typeof anchors === "object" ? anchors : null;
  if (!a || a.confirmed === false) {
    return flattenSingleLineChars(genericFallback, cap);
  }

  const sep = isEn ? "; " : "；";
  const itemSep = isEn ? " | " : "；";
  const prefix = isEn ? "/compact Preserve: " : "/compact 保留：";
  const suffix = `${sep}${tail}`;
  const bodyBudget = cap - prefix.length - suffix.length;
  if (bodyBudget < 24) {
    return flattenSingleLineChars(genericFallback, cap);
  }

  const segments = [];

  const rawConstraints = Array.isArray(a.userConstraints) ? a.userConstraints : [];
  const cleanConstraints = rawConstraints
    .map((c) => flattenSingleLineChars(typeof c === "string" ? c : String(c?.text || ""), 88))
    .filter(Boolean)
    .slice(0, 3);
  if (cleanConstraints.length > 0) {
    segments.push(
      isEn
        ? `Constraints: ${cleanConstraints.join(itemSep)}`
        : `硬约束：${cleanConstraints.join(itemSep)}`
    );
  }

  const rawFiles = Array.isArray(a.modifiedFiles) ? a.modifiedFiles : [];
  const cleanFiles = rawFiles
    .map((f) => flattenSingleLineChars(String(f || ""), 64))
    .filter(Boolean);
  if (cleanFiles.length > 0) {
    const shown = cleanFiles.slice(0, 6);
    const totalCount = Math.max(
      cleanFiles.length,
      Number.isFinite(Number(a.modifiedFileCount)) ? Number(a.modifiedFileCount) : 0
    );
    const extra = totalCount > shown.length ? ` (+${totalCount - shown.length} more)` : "";
    segments.push(
      isEn
        ? `Modified: ${shown.join(", ")}${extra}`
        : `已改文件：${shown.join(", ")}${extra}`
    );
  }

  const rawFailing = Array.isArray(a.failingChecks) ? a.failingChecks : [];
  const cleanFailing = rawFailing
    .map((fc) => {
      if (typeof fc === "string") return flattenSingleLineChars(fc, 96);
      if (!fc || typeof fc !== "object") return "";
      const cmd = flattenSingleLineChars(String(fc.command || fc.kind || "check"), 48);
      const err = flattenSingleLineChars(String(fc.firstErrorLine || fc.summary || ""), 72);
      return err ? `${cmd}: ${err}` : cmd;
    })
    .filter(Boolean)
    .slice(0, 2);
  if (cleanFailing.length > 0) {
    segments.push(
      isEn
        ? `Failing: ${cleanFailing.join(itemSep)}`
        : `未通过检查：${cleanFailing.join(itemSep)}`
    );
  }

  const rawTasks = Array.isArray(a.nextTasks) ? a.nextTasks : [];
  const cleanTasks = rawTasks
    .map((t) => flattenSingleLineChars(typeof t === "string" ? t : String(t?.text || ""), 72))
    .filter(Boolean)
    .slice(0, 3);
  if (cleanTasks.length > 0) {
    segments.push(
      isEn
        ? `Next: ${cleanTasks.join(itemSep)}`
        : `当前待办：${cleanTasks.join(itemSep)}`
    );
  }

  if (segments.length === 0) {
    return flattenSingleLineChars(genericFallback, cap);
  }

  const kept = [];
  let usedLen = 0;
  for (const seg of segments) {
    const joinCost = kept.length > 0 ? sep.length : 0;
    const rem = bodyBudget - usedLen - joinCost;
    if (rem <= 0) break;
    if (seg.length <= rem) {
      kept.push(seg);
      usedLen += joinCost + seg.length;
    } else if (rem >= 18) {
      const clipped = flattenSingleLineChars(seg, rem);
      if (clipped) {
        kept.push(clipped);
        usedLen += joinCost + clipped.length;
      }
      break;
    } else {
      break;
    }
  }

  if (kept.length === 0) {
    return flattenSingleLineChars(genericFallback, cap);
  }
  const combined = `${prefix}${kept.join(sep)}${suffix}`;
  return flattenSingleLineChars(combined, cap);
}

function normalizeFailureExcerptForBrief(rawExcerpt) {
  if (typeof rawExcerpt !== "string" || !rawExcerpt.trim()) return "";
  let s = rawExcerpt;
  if (typeof s.toWellFormed === "function") {
    s = s.toWellFormed();
  }
  const cleaned = s
    .replace(/\r\n/g, "\n")
    .replace(/\r/g, "\n")
    .replace(/[\x00-\x09\x0b-\x1f\x7f-\x9f]+/g, " ");
  const redacted = redactSecrets(cleaned).text;
  const lines = redacted
    .split("\n")
    .map((l) => l.trim())
    .filter(Boolean)
    .slice(0, MAX_FAILURE_EXCERPT_LINES);
  if (lines.length === 0) return "";
  const joined = lines.join("\n");
  if (Buffer.byteLength(joined, "utf8") <= MAX_FAILURE_EXCERPT_BYTES) return joined;
  return truncateUtf8Safe(joined, MAX_FAILURE_EXCERPT_BYTES).trimEnd();
}

function pickFirstErrorLineFromExcerpt(excerpt) {
  if (typeof excerpt !== "string" || !excerpt.trim()) return "";
  const lines = excerpt
    .split("\n")
    .map((l) => l.trim())
    .filter(Boolean);
  if (lines.length === 0) return "";
  if (/^not\s+ok\b/i.test(lines[0]) && lines.length > 1) {
    const diagLine =
      lines.slice(1).find((l) => /^(?:error|message)\s*:/i.test(l)) ||
      lines.slice(1).find((l) => isFailureAnchorLine(l, { includeTimeout: true })) ||
      lines[1];
    if (diagLine) {
      const joined = `${lines[0]} — ${diagLine}`;
      if (Buffer.byteLength(joined, "utf8") <= 160) {
        return redactAndFlatten(joined, 160);
      }
      const casePart = redactAndFlatten(lines[0], 72);
      const sep = " — ";
      const rem = Math.max(24, 160 - Buffer.byteLength(casePart + sep, "utf8"));
      return redactAndFlatten(`${casePart}${sep}${redactAndFlatten(diagLine, rem)}`, 160);
    }
  }
  for (const line of lines) {
    if (isFailureAnchorLine(line, { includeTimeout: true })) {
      return redactAndFlatten(line, 160);
    }
  }
  return redactAndFlatten(lines[0], 160);
}

function extractUnresolvedFailureEntries(rec, defaultKind = "test") {
  if (!rec || typeof rec !== "object" || !Array.isArray(rec.unresolvedFailures) || rec.unresolvedFailures.length === 0) {
    return [];
  }
  const out = [];
  const seen = new Set();
  for (const item of rec.unresolvedFailures) {
    if (!item || typeof item !== "object") continue;
    const kind = typeof item.kind === "string" && item.kind.trim() ? item.kind.trim() : defaultKind;
    const command =
      typeof item.command === "string" && item.command.trim()
        ? item.command.trim()
        : typeof item.name === "string" && item.name.trim()
          ? item.name.trim()
          : kind;
    const key = (typeof item.checkKey === "string" && item.checkKey.trim()) || `${kind}:${command}`;
    if (seen.has(key)) continue;
    seen.add(key);
    out.push({
      kind,
      command,
      name: typeof item.name === "string" ? item.name.trim() : "",
      checkKey: typeof item.checkKey === "string" ? item.checkKey.trim() : "",
      exitCode: item.exitCode ?? null,
      summary: typeof item.summary === "string" ? item.summary.trim() : "",
      failureExcerpt: typeof item.failureExcerpt === "string" ? item.failureExcerpt : "",
      errorExcerpt: typeof item.errorExcerpt === "string" ? item.errorExcerpt : "",
      sourceId: typeof item.sourceId === "string" ? item.sourceId.trim() : ""
    });
  }
  return out;
}

function pickVerificationErrorLine(rec) {
  if (!rec || typeof rec !== "object") return "";
  const rawSummary = typeof rec.summary === "string" ? rec.summary.trim() : "";
  if (rawSummary) return rawSummary;
  const rawExcerpt =
    (typeof rec.failureExcerpt === "string" && rec.failureExcerpt.trim()) ||
    (typeof rec.errorExcerpt === "string" && rec.errorExcerpt.trim()) ||
    "";
  if (!rawExcerpt) return "";
  return pickFirstErrorLineFromExcerpt(normalizeFailureExcerptForBrief(rawExcerpt));
}

function hasPersistedCheckpointRecord(checkpoint) {
  if (!checkpoint || typeof checkpoint !== "object") return false;
  if (typeof checkpoint.updatedAt === "string" && checkpoint.updatedAt.trim().length > 0) {
    return true;
  }
  if (typeof checkpoint.updated_at === "string" && checkpoint.updated_at.trim().length > 0) {
    return true;
  }
  if (Number.isFinite(Number(checkpoint.updatedTs)) && Number(checkpoint.updatedTs) > 0) {
    return true;
  }
  if (Array.isArray(checkpoint.modifiedFiles) && checkpoint.modifiedFiles.filter(Boolean).length > 0) {
    return true;
  }
  if (toFiniteNumber(checkpoint.modifiedFileCount) > 0) {
    return true;
  }
  if (checkpoint.lastTest && typeof checkpoint.lastTest === "object") {
    return true;
  }
  if (checkpoint.lastBuild && typeof checkpoint.lastBuild === "object") {
    return true;
  }
  return false;
}

function formatVerificationLineSafe(label, rec, { allowRawSummary = true } = {}) {
  if (!rec || typeof rec !== "object") return "";
  const status = rec.ok ? "PASS" : "FAIL";
  const exitNum = toFiniteNumber(rec.exitCode);
  const exitPart = exitNum !== null ? ` (exit ${exitNum})` : "";
  const cmdClean = rec.command ? redactAndFlatten(rec.command, 120) : "";
  const cmdPart = cmdClean ? ` ${wrapInlineCode(cmdClean)}` : "";
  const rawSummary = allowRawSummary ? rec.summary : formatStructuredVerificationSummary(rec);
  const sumClean = rawSummary ? redactAndFlatten(rawSummary, 180) : "";
  const summaryPart = sumClean ? ` — ${sumClean}` : "";
  const srcClean = rec.sourceId ? redactAndFlatten(rec.sourceId, 64) : "";
  const srcPart = srcClean ? ` [sourceId: ${wrapInlineCode(srcClean)}]` : "";
  return `- **${label}**: ${status}${exitPart}${cmdPart}${summaryPart}${srcPart}`;
}

function isAlertingSafetyContext(safetyContext) {
  if (!safetyContext || typeof safetyContext !== "object") return false;
  const st = String(safetyContext.status || "").toLowerCase();
  const sev = String(safetyContext.severity || "").toLowerCase();
  return (
    st === "429_avalanche" ||
    st === "heavy_burst_or_sticky" ||
    st === "approaching_quota" ||
    sev === "warn" ||
    sev === "critical"
  );
}

function buildSafetyAdvisoryLines(safetyContext) {
  if (!isAlertingSafetyContext(safetyContext)) return [];
  const status = redactAndFlatten(String(safetyContext.status || "alert"), 32);
  const sev = redactAndFlatten(String(safetyContext.severity || "warn").toUpperCase(), 16);
  const w = safetyContext.window || safetyContext;
  const precheck = toFiniteNumber(w.precheckCount) ?? 0;
  const limit = toFiniteNumber(w.precheckLimit) ?? 4400;
  const heavy = toFiniteNumber(w.heavyReviewCount) ?? 0;
  const heavyAvg = toFiniteNumber(w.heavyAvgChars) ?? 0;
  const falseAlarms = toFiniteNumber(w.heavyTriggeredFalse ?? w.heavyFalseAlarmCount) ?? 0;
  const rate429 = toFiniteNumber(w.rateLimit429Count) ?? 0;
  const fallbacks = toFiniteNumber(w.fallbackEscalationCount) ?? 0;
  const hiddenPct = toFiniteNumber(safetyContext.streamRequests?.hiddenSharePct ?? safetyContext.hiddenStreamSharePct);
  const metrics = [`5h prechecks: ${precheck}/${limit}`];
  if (rate429 > 0 || fallbacks > 0) metrics.push(`429/fallback: ${rate429}/${fallbacks}`);
  if (heavy > 0) {
    metrics.push(
      `heavy reviews: ${heavy} (avg ${Math.round(heavyAvg / 1000)}K chars${falseAlarms > 0 ? `, ${falseAlarms} false alarms` : ""})`
    );
  }
  if (hiddenPct !== null) metrics.push(`hidden stream share: ${hiddenPct}%`);
  const lines = [
    `- **Alert**: \`${status}\` (${sev}) — ${metrics.join(" | ")}`
  ];
  const diag = redactAndFlatten(safetyContext.summaryEn || safetyContext.diagnosis || "", 200);
  if (diag) {
    lines.push(`- **Diagnosis**: ${diag}`);
  }
  lines.push(
    "- **Mitigation**: Start in a fresh conversation window to break long-trajectory / sticky re-review chains; keep outside-workspace reads on native `read_file` (`allowed_tool`, 0 cloud review)."
  );
  return lines;
}

function buildAgentHandoffBrief({
  store = null,
  sessionId = "default",
  cwd = "",
  maxBytes = DEFAULT_MAX_BYTES,
  sinceTs = null,
  stallContext = null,
  safetyContext = null,
  conversationId = "",
  conversationConfirmed = false,
  scope = "conversation",
  brainRoots = [],
  includeDefaultRoots = true,
  gitExecFn = null,
  gitBudgetMs = GIT_TOTAL_BUDGET_MS,
  monoNsFn = process.hrtime.bigint,
  nowFn = Date.now
} = {}) {
  const rawScope = typeof scope === "string" && scope.trim() ? scope.trim() : "conversation";
  const parsedMax = Number(maxBytes);
  const budget = Number.isFinite(parsedMax) && parsedMax > 0 ? Math.floor(parsedMax) : DEFAULT_MAX_BYTES;
  const rawCwd = typeof cwd === "string" ? cwd.trim() : "";

  const confirmedConversation = Boolean(
    rawScope === "conversation" && conversationConfirmed === true && isConfirmedSpecificId(conversationId)
  );
  const confirmedConvId = confirmedConversation ? conversationId.trim() : "";
  const rawNow = typeof nowFn === "function" ? nowFn() : Date.now();
  const sampledAtMs = Number.isFinite(Number(rawNow)) ? Number(rawNow) : Date.now();
  const sampledAt = confirmedConversation ? new Date(sampledAtMs).toISOString() : "";

  const rawSid = typeof sessionId === "string" && sessionId.trim() ? sessionId.trim() : "default";
  const effectiveSid = confirmedConversation
    ? isConfirmedSpecificId(rawSid)
      ? rawSid
      : confirmedConvId
    : rawSid;
  const confirmedCheckpointSessionId =
    confirmedConversation && isConfirmedSpecificId(effectiveSid) ? effectiveSid : "";
  const secretRedactionEnabled = isSecretRedactionEnabled();

  const gitInfo = inspectGitWorkspace(rawCwd, {
    includeExtended: true,
    gitBudgetMs,
    gitExecFn,
    monoNsFn
  });
  const gitHeadStatus = confirmedConversation
    ? gitInfo.isGit && gitInfo.headState === "commit" && gitInfo.headOid
      ? "commit"
      : gitInfo.isGit && gitInfo.headState === "unborn"
        ? "unborn"
        : "unknown"
    : "";
  const gitHead = gitHeadStatus === "commit" ? gitInfo.headOid : "";
  const gitDirtyEntries =
    confirmedConversation &&
    gitInfo.isGit &&
    typeof gitInfo.dirtyEntryCount === "number" &&
    Number.isFinite(gitInfo.dirtyEntryCount)
      ? gitInfo.dirtyEntryCount
      : null;

  let checkpoint = null;
  let resumeState = null;

  if (store && typeof store.getSessionCheckpoint === "function") {
    try {
      const cpSince = toFiniteNumber(sinceTs);
      checkpoint =
        cpSince !== null && cpSince > 0
          ? store.getSessionCheckpoint(effectiveSid, { sinceTs: cpSince })
          : store.getSessionCheckpoint(effectiveSid);
    } catch {
      checkpoint = null;
    }
  }
  if (store && typeof store.getResumeState === "function") {
    try {
      const resumeSince = toFiniteNumber(sinceTs);
      const resumeOpts = resumeSince !== null ? { sinceTs: resumeSince } : {};
      resumeState = store.getResumeState(effectiveSid, 5, resumeOpts);
    } catch {
      resumeState = null;
    }
  }
  if (!hasPersistedCheckpointRecord(checkpoint) && hasPersistedCheckpointRecord(resumeState?.sessionCheckpoint)) {
    checkpoint = resumeState.sessionCheckpoint;
  }
  const hasPersistedCheckpoint = Boolean(
    confirmedConversation && confirmedCheckpointSessionId && hasPersistedCheckpointRecord(checkpoint)
  );

  // Strictly gate transcript user intent & brain artifacts to confirmed conversations only;
  // resolve brain dir ONCE so transcript and artifacts always share the exact same root.
  const sharedConvDirInfo = confirmedConversation
    ? resolveConversationBrainDir(confirmedConvId, brainRoots, { includeDefaultRoots })
    : null;
  const userIntent =
    confirmedConversation && sharedConvDirInfo
      ? extractUserIntentForConversation(confirmedConvId, brainRoots, sharedConvDirInfo, { includeDefaultRoots })
      : {
          transcriptPath: null,
          initialRequest: null,
          userConstraints: [],
          allUserConstraints: [],
          recentMessages: [],
          readStats: null
        };
  const brainInfo =
    confirmedConversation && sharedConvDirInfo
      ? inspectBrainArtifactsForConversation(confirmedConvId, brainRoots, sharedConvDirInfo, { includeDefaultRoots })
      : { artifacts: [], tasks: null };

  const modifiedFiles = Array.isArray(checkpoint?.modifiedFiles) ? checkpoint.modifiedFiles.filter(Boolean) : [];
  const cpModCount = toFiniteNumber(checkpoint?.modifiedFileCount);
  const modifiedFileCount = cpModCount !== null ? Math.max(modifiedFiles.length, cpModCount) : modifiedFiles.length;
  const lastTest = checkpoint?.lastTest || null;
  const lastBuild = checkpoint?.lastBuild || null;
  const recentSources = Array.isArray(resumeState?.recentSources) ? resumeState.recentSources.slice(0, 5) : [];

  const summaryParts = [];
  const safeWorkspace = rawCwd ? redactAndFlatten(rawCwd.replace(/\\/g, "/"), 220) : "";
  const safeBranch = gitInfo.isGit && gitInfo.branch ? redactAndFlatten(gitInfo.branch, 120) : "";
  if (safeBranch) summaryParts.push(`branch=${redactAndFlatten(safeBranch, 48)}`);

  // Core Header
  const headerLines = ["# agy-dart Handoff Brief"];
  if (confirmedConversation) {
    headerLines.push(`- **Conversation**: ${wrapInlineCode(redactAndFlatten(confirmedConvId, 96))}`);
    if (hasPersistedCheckpoint && confirmedCheckpointSessionId !== confirmedConvId) {
      headerLines.push(`- **Checkpoint Session**: ${wrapInlineCode(redactAndFlatten(confirmedCheckpointSessionId, 96))}`);
    }
  } else {
    headerLines.push(`- **Scope**: ${wrapInlineCode(redactAndFlatten(rawScope, 32))} (overview)`);
  }
  if (safeWorkspace) {
    headerLines.push(`- **Workspace**: ${wrapInlineCode(safeWorkspace)}`);
  }
  if (safeBranch) {
    headerLines.push(`- **Git Branch**: ${wrapInlineCode(safeBranch)}`);
  }
  if (confirmedConversation) {
    const headDisplay =
      gitHeadStatus === "commit"
        ? wrapInlineCode(gitHead)
        : gitHeadStatus === "unborn"
          ? "`No commits yet / 尚无提交`"
          : "`Unknown / 未知`";
    const dirtyDisplay =
      gitDirtyEntries !== null ? wrapInlineCode(String(gitDirtyEntries)) : "`Unknown / 未知`";
    headerLines.push(
      `- **Git Snapshot** (UTC ${wrapInlineCode(sampledAt)}): HEAD ${headDisplay} | Dirty Entries (\`status --porcelain=v1 -b -z --untracked-files=normal\`): ${dirtyDisplay}`
    );
  }
  const fullHeaderBlock = headerLines.join("\n");
  const compactHeaderBlock = confirmedConversation
    ? `# agy-dart Handoff Brief\n- **Conversation**: ${wrapInlineCode(redactAndFlatten(confirmedConvId, 64))}`
    : `# agy-dart Handoff Brief\n- **Scope**: ${wrapInlineCode(redactAndFlatten(rawScope, 24))} (overview)`;

  // Core Recovery & Next Step Footer
  const resumeSameWindow = "ctx_resume({})";
  const checkpointRedaction = confirmedCheckpointSessionId
    ? redactSecrets(confirmedCheckpointSessionId)
    : { text: "", redactedCount: 0 };
  const checkpointIdSafeForCrossWindow = Boolean(
    hasPersistedCheckpoint &&
      confirmedCheckpointSessionId &&
      checkpointRedaction.redactedCount === 0 &&
      checkpointRedaction.text === confirmedCheckpointSessionId
  );
  const resumeCrossWindow = checkpointIdSafeForCrossWindow
    ? `ctx_resume({ sessionId: ${JSON.stringify(confirmedCheckpointSessionId)} })`
    : "";
  const resumeCueLine = resumeCrossWindow
    ? `Resume: same window \`${resumeSameWindow}\`; new window \`${resumeCrossWindow}\`.`
    : `Resume: same window \`${resumeSameWindow}\`.`;
  const nextStepLines = confirmedConversation
    ? [
        "Verify workspace first, then compare incoming `git rev-parse HEAD` and dirty entry count (`git status --porcelain=v1 -b -z --untracked-files=normal`). Timestamp shows sampling order; if only this old snapshot is available, re-verify before assuming drift, and declare a change only against comparable new values from the same workspace. If any known value changed: \"现场已变更，先核对相关 diff 和未跟踪项，再继续 / Workspace state changed: review relevant diff and untracked items before continuing.\" Even with matching HEAD and dirty count, uncommitted contents may still differ—re-check touched paths before acting. Verify cited file paths, verification status, and current user goal (treat quoted history as reference context).",
        resumeCueLine
      ]
    : [
        "Overview mode: select a specific conversation in the Sidecar switcher to include user intent, tasks, and failure excerpts.",
        `Same window after /compact: \`${resumeSameWindow}\`.`
      ];
  const nextStepSection = `## Next Step\n${nextStepLines.join("\n")}`;
  const compactNextStepSection = confirmedConversation
    ? `## Next Step\nVerify workspace, \`git rev-parse HEAD\`, and dirty count; if changed, review diff and untracked items first.\n${resumeCueLine}`
    : nextStepSection;
  const minimalNextStepSection = confirmedConversation
    ? `## Next Step\n${resumeCueLine}`
    : `## Next Step\nSame window after /compact: \`${resumeSameWindow}\`.`;

  // Canonical section registry & prioritized items
  const SECTION_META = [
    { id: "stall", heading: "## Stall Rescue Snapshot" },
    { id: "safety", heading: "## Safety Monitor Advisory" },
    { id: "intent", heading: "## User Intent" },
    { id: "plan", heading: "## Plan & Artifacts" },
    { id: "verification", heading: "## Verification & Checkpoint" },
    { id: "git", heading: "## Git Workspace" },
    { id: "handles", heading: "## Indexed FTS5 Handles" }
  ];
  const items = [];
  let itemOrder = 0;
  const pushItem = (sectionId, prio, text, { shrinkFenced = null } = {}) => {
    if (!text) return;
    items.push({ sectionId, prio, order: itemOrder++, text, shrinkFenced });
  };

  // 1. Stall Rescue Snapshot (highest priority when stalled/suspect)
  let stallAnchorSummary = "";
  if (stallContext && typeof stallContext === "object" && (stallContext.phase || stallContext.severity || stallContext.causeId)) {
    const sevLabel = redactAndFlatten(String(stallContext.severity || "stalled").toUpperCase(), 24);
    const silentSec = toFiniteNumber(stallContext.silentSec);
    const threshSec = toFiniteNumber(stallContext.stalledThresholdSec ?? stallContext.thresholdSec);
    const silentPart =
      silentSec !== null
        ? threshSec !== null
          ? `silent ${formatDurationCompact(silentSec)} / threshold ${formatDurationCompact(threshSec)}`
          : `silent ${formatDurationCompact(silentSec)}`
        : "";
    pushItem("stall", 1, `- **Status**: ${sevLabel}${silentPart ? ` (${silentPart})` : ""} *(source: \`watchdog\`)*`);
    if (stallContext.phase) {
      const subPart = stallContext.subphase ? ` (${redactAndFlatten(stallContext.subphase, 48)})` : "";
      const ctxTok = toFiniteNumber(stallContext.contextTokens);
      const ctxPart = ctxTok !== null && ctxTok > 0 ? ` · ${formatTokensK(ctxTok)} tok` : "";
      const modelPart = stallContext.model ? ` · ${wrapInlineCode(redactAndFlatten(stallContext.model, 64))}` : "";
      pushItem("stall", 2, `- **Phase**: ${wrapInlineCode(redactAndFlatten(stallContext.phase, 32))}${subPart}${ctxPart}${modelPart}`);
    }
    if (stallContext.causeLabel || stallContext.causeId) {
      const cLabel = redactAndFlatten(stallContext.causeLabel || stallContext.causeId, 120);
      const cIdPart =
        stallContext.causeId && stallContext.causeLabel
          ? ` (${wrapInlineCode(redactAndFlatten(stallContext.causeId, 48))})`
          : "";
      pushItem("stall", 3, `- **Suspected Cause**: ${cLabel}${cIdPart}`);
      stallAnchorSummary = `${sevLabel}: ${cLabel}${silentPart ? ` (${silentPart})` : ""}`;
    } else {
      stallAnchorSummary = `${sevLabel}${silentPart ? ` (${silentPart})` : ""}`;
    }
    const toolName = stallContext.activeTool || stallContext.lastCompletedTool || "";
    const toolSummary = stallContext.activeToolSummary || "";
    if (toolName || toolSummary) {
      const toolLabel = toolName ? wrapInlineCode(redactAndFlatten(toolName, 64)) : "`tool`";
      const sumPart = toolSummary ? ` — ${wrapInlineCode(redactAndFlatten(toolSummary, 160))}` : "";
      pushItem("stall", 4, `- **Last Tool / Command**: ${toolLabel}${sumPart}`);
    }
    // Never include lastUserInput in unconfirmed/aggregate overview
    if (confirmedConversation && stallContext.lastUserInput) {
      pushItem("stall", 5, `- **Last User Input**: > [watchdog] ${redactAndFlatten(stallContext.lastUserInput, 220)}`);
    }
    if (Array.isArray(stallContext.tips) && stallContext.tips.length > 0) {
      const cleanTips = stallContext.tips
        .filter((tip) => typeof tip === "string" && tip.trim())
        .slice(0, 2)
        .map((tip, i) => `  ${i + 1}. ${redactAndFlatten(tip, 220)}`);
      if (cleanTips.length > 0) {
        pushItem("stall", 6, `- **Troubleshooting**:\n${cleanTips.join("\n")}`);
      }
    }
    summaryParts.unshift(`stall=${redactAndFlatten(String(stallContext.severity || "stalled").toLowerCase(), 16)}`);
  }

  // 1b. Optional Safety Monitor Advisory (Issue #1886 — only when actively alerting)
  if (isAlertingSafetyContext(safetyContext)) {
    const safetyLines = buildSafetyAdvisoryLines(safetyContext);
    for (let i = 0; i < safetyLines.length; i++) {
      pushItem("safety", 20 + i, safetyLines[i]);
    }
    summaryParts.push(`safety=${redactAndFlatten(String(safetyContext.status || "alert"), 24)}`);
  }

  // 2. User Intent (confirmed conversation only)
  if (confirmedConversation) {
    const recents = userIntent.recentMessages || [];
    const constraints = userIntent.userConstraints || [];
    if (userIntent.initialRequest) {
      const prio = recents.length === 0 ? 10 : 28;
      pushItem("intent", prio, `> [transcript:head] **Initial Request**: ${userIntent.initialRequest.text}`);
    }
    if (constraints.length > 0) {
      const constraintLines = constraints.map((c) => `> [transcript:constraint] ${c.text}`);
      const prio = recents.length === 0 ? 11 : 27;
      const label = constraints.some(c => ["grant", "scope", "revocation", "test-status"].includes(recoveryInstructionKind(c.text))) ? "User Instructions" : "User Constraints";
      pushItem("intent", prio, `- **${label} (Verbatim)**:\n${constraintLines.join("\n")}`);
    }
    for (let i = 0; i < recents.length; i++) {
      const isLatest = i === recents.length - 1;
      const prio = isLatest ? 10 : 34;
      const label = isLatest ? "**Latest User Message**" : "**Recent User Message**";
      pushItem("intent", prio, `> [transcript:tail] ${label}: ${recents[i].text}`);
    }
  }

  // 3. Plan & Artifacts (confirmed conversation only)
  const openTasks = brainInfo.tasks?.openItems || [];
  if (confirmedConversation && (brainInfo.artifacts.length > 0 || brainInfo.tasks)) {
    if (brainInfo.tasks) {
      const tInfo = brainInfo.tasks;
      const partialTag = tInfo.partial ? "partial read / 已读部分 (first 24 KB)" : "full read";
      pushItem(
        "plan",
        24,
        `- **Tasks** (${partialTag}; in-progress: ${tInfo.inProgressCount}, pending: ${tInfo.pendingCount}, done: ${tInfo.doneCount}) *(source: \`brain:task.md\`)*`
      );
      for (let i = 0; i < openTasks.length; i++) {
        const item = openTasks[i];
        const prio = i === 0 ? 15 : 38 + i;
        pushItem("plan", prio, `> [brain:task.md] - [${item.marker}] ${item.text}`);
      }
      if (openTasks.length > 0) {
        summaryParts.push(`${tInfo.inProgressCount + tInfo.pendingCount} open tasks${tInfo.partial ? " (partial)" : ""}`);
      }
    }
    if (brainInfo.artifacts.length > 0) {
      const artLines = brainInfo.artifacts.map(
        (a) => `- ${wrapInlineCode(a.name)}: ${wrapInlineCode(a.path)} (mtime: ${a.mtime})`
      );
      pushItem("plan", 52, artLines.join("\n"));
    }
  }

  // 4. Verification & Checkpoint (NEVER calls store.getSourceChunks())
  const failingAnchors = [];
  const passingAnchors = [];
  const seenAgentFailKeys = new Set();
  const pushVerification = (label, rec, isTest) => {
    const line = formatVerificationLineSafe(label, rec, { allowRawSummary: confirmedConversation });
    if (!line) return;
    const isFail = !rec.ok;
    const prio = isFail ? (isTest ? 12 : 14) : isTest ? 46 : 48;
    pushItem("verification", prio, line);
    summaryParts.push(`${isTest ? "test" : "build"}=${rec.ok ? "PASS" : "FAIL"}`);
    if (confirmedConversation && isFail) {
      const excerpt = normalizeFailureExcerptForBrief(rec.failureExcerpt || rec.errorExcerpt || "");
      const srcTag = isTest ? "checkpoint:lastTest" : "checkpoint:lastBuild";
      const srcIdClean = rec.sourceId ? redactAndFlatten(rec.sourceId, 64) : "";
      if (excerpt) {
        const prefix = `> [${srcTag}${srcIdClean ? ` · sourceId:${srcIdClean}` : ""}]`;
        const fullBlock = `${prefix}\n${wrapSafeFence(excerpt, "text")}`;
        pushItem("verification", prio + 1, fullBlock, {
          shrinkFenced: { prefix, content: excerpt, lang: "text" }
        });
      }
      const primaryKey = `${isTest ? "test" : "build"}:${rec.checkKey || rec.command || ""}`;
      seenAgentFailKeys.add(primaryKey);
      failingAnchors.push({
        kind: isTest ? "test" : "build",
        command: redactAndFlatten(rec.command || "", 120),
        summary: redactAndFlatten(rec.summary || "", 160),
        sourceId: srcIdClean,
        firstErrorLine: pickFirstErrorLineFromExcerpt(excerpt)
      });
    } else if (confirmedConversation && !isFail) {
      passingAnchors.push({
        kind: isTest ? "test" : "build",
        command: redactAndFlatten(rec.command || "", 120),
        summary: redactAndFlatten(rec.summary || "", 160),
        sourceId: rec.sourceId ? redactAndFlatten(rec.sourceId, 64) : ""
      });
    }

    // Surface any still-unresolved prior failures even when the latest command passed (rec.ok === true)
    const defaultKind = isTest ? "test" : "build";
    const unresolved = extractUnresolvedFailureEntries(rec, defaultKind);
    if (unresolved.length > 0) {
      const extras = unresolved.filter((u, idx) => {
        if (!isFail) return true;
        if (idx === 0 && rec.checkKey && u.checkKey && u.checkKey === rec.checkKey) return false;
        if (rec.command && u.command === rec.command) return false;
        return true;
      });
      if (extras.length > 0 && !isFail) {
        summaryParts.push(`${defaultKind}-unresolved=${extras.length}`);
      }
      const unresolvedLabel = isTest ? "Unresolved Test Failure" : "Unresolved Build Failure";
      const basePrio = isTest ? 13 : 15;
      for (const u of extras.slice(0, 3)) {
        const uLine = formatVerificationLineSafe(unresolvedLabel, { ...u, ok: false }, { allowRawSummary: confirmedConversation });
        if (uLine) {
          pushItem("verification", basePrio, uLine);
        }
        if (confirmedConversation) {
          const uExcerpt = normalizeFailureExcerptForBrief(u.failureExcerpt || u.errorExcerpt || "");
          const uSrcIdClean = u.sourceId ? redactAndFlatten(u.sourceId, 64) : "";
          if (uExcerpt) {
            const prefix = `> [checkpoint:unresolvedFailures${uSrcIdClean ? ` · sourceId:${uSrcIdClean}` : ""}]`;
            const fullBlock = `${prefix}\n${wrapSafeFence(uExcerpt, "text")}`;
            pushItem("verification", basePrio + 1, fullBlock, {
              shrinkFenced: { prefix, content: uExcerpt, lang: "text" }
            });
          }
          const uKind = u.kind || defaultKind;
          const uKey = `${uKind}:${u.checkKey || u.command}`;
          if (!seenAgentFailKeys.has(uKey)) {
            seenAgentFailKeys.add(uKey);
            failingAnchors.push({
              kind: uKind,
              command: redactAndFlatten(u.command || u.name || uKind, 120),
              summary: redactAndFlatten(u.summary || "", 160),
              sourceId: uSrcIdClean,
              firstErrorLine: pickFirstErrorLineFromExcerpt(uExcerpt)
            });
          }
        }
      }
    }
  };
  pushVerification("Last Test", lastTest, true);
  pushVerification("Last Build", lastBuild, false);

  const modifiedFileAnchors = confirmedConversation
    ? modifiedFiles.slice(0, 8).map((f) => redactAndFlatten(f, 160)).filter(Boolean)
    : [];
  if (modifiedFiles.length > 0) {
    const shown = modifiedFiles.slice(0, 12).map((f) => wrapInlineCode(redactAndFlatten(f, 160)));
    const extra = modifiedFileCount > shown.length ? ` (+${modifiedFileCount - shown.length} more)` : "";
    pushItem("verification", 50, `- **Modified Files (${modifiedFileCount})**: ${shown.join(", ")}${extra}`);
    summaryParts.push(`${modifiedFileCount} modified`);
  }

  // 5. Git Workspace (diff stat, untracked, branch history)
  if (gitInfo.timedOut) {
    pushItem("git", 56, `- **Git Status**: timed out after ${gitBudgetMs}ms budget (partial workspace state)`);
  }
  if (gitInfo.isGit && gitInfo.diffStat) {
    const diffFence = wrapSafeFence(gitInfo.diffStat, "text");
    pushItem("git", 58, `- **Diff Stat**:\n${diffFence}`, {
      shrinkFenced: { prefix: "- **Diff Stat**:", content: gitInfo.diffStat, lang: "text" }
    });
  }
  if (gitInfo.isGit && gitInfo.untracked.length > 0) {
    const extraUntracked =
      gitInfo.untrackedTotalCount > gitInfo.untracked.length
        ? ` (+${gitInfo.untrackedTotalCount - gitInfo.untracked.length} more)`
        : "";
    const listStr = gitInfo.untracked.map((u) => wrapInlineCode(u)).join(", ");
    pushItem("git", 62, `- **Untracked (${gitInfo.untrackedTotalCount})**: ${listStr}${extraUntracked}`);
  }
  if (gitInfo.isGit && gitInfo.recentCommits.length > 0) {
    const commitLines = gitInfo.recentCommits.map((c) => `> [git:branch-history] ${c}`);
    pushItem("git", 66, `- **Branch History (recent commits / 分支历史)**:\n${commitLines.join("\n")}`);
  }

  // 6. Indexed FTS5 Handles
  for (let i = 0; i < recentSources.length; i++) {
    const src = recentSources[i];
    const id = redactAndFlatten(src?.id ?? src?.sourceId ?? "", 80);
    const label = redactAndFlatten(src?.label || "untitled", 160);
    const sz = formatBytesCompact(src?.bytes_total ?? src?.bytesTotal ?? 0);
    const chunks = Number(src?.chunk_count ?? src?.chunkCount ?? 0);
    const chunkNote = chunks > 0 ? `, ${chunks} ${chunks === 1 ? "chunk" : "chunks"}` : "";
    pushItem("handles", 72 + i, `- ${wrapInlineCode(id)} — ${label} (${sz}${chunkNote})`);
  }
  if (recentSources.length > 0) {
    summaryParts.push(`${recentSources.length} FTS5 ${recentSources.length === 1 ? "source" : "sources"}`);
  }

  const assembleDocument = (headerStr, selectedMap, truncNoticeStr, footerStr) => {
    const parts = [headerStr];
    for (const sec of SECTION_META) {
      const list = selectedMap.get(sec.id);
      if (!list || list.length === 0) continue;
      // Preserve logical order within each section
      const ordered = list.slice().sort((a, b) => a.order - b.order);
      parts.push(`${sec.heading}\n${ordered.map((x) => x.text).join("\n")}`);
    }
    if (truncNoticeStr) parts.push(truncNoticeStr);
    if (footerStr) parts.push(footerStr);
    return parts.join("\n\n");
  };

  // Fast path: full document fits within budget
  const allBySection = new Map();
  for (const it of items) {
    if (!allBySection.has(it.sectionId)) allBySection.set(it.sectionId, []);
    allBySection.get(it.sectionId).push(it);
  }
  const fullMarkdown = assembleDocument(fullHeaderBlock, allBySection, "", nextStepSection);

  let markdown = fullMarkdown;
  let truncated = false;

  if (Buffer.byteLength(fullMarkdown, "utf8") > budget) {
    truncated = true;
    const truncNotice = `... [truncated to <=${budget} B]`;

    // Choose header & footer tier that guarantees room for complete recovery commands whenever possible
    let chosenHeader = fullHeaderBlock;
    let chosenFooter = nextStepSection;
    let chosenNotice = truncNotice;

    const minReserve = (h, n, f) => Buffer.byteLength([h, n, f].filter(Boolean).join("\n\n"), "utf8");
    const minContentHeadroom = budget >= 1000 ? 180 : budget >= 500 ? 120 : 0;

    if (minReserve(chosenHeader, chosenNotice, chosenFooter) + minContentHeadroom > budget) {
      if (minReserve(fullHeaderBlock, chosenNotice, compactNextStepSection) + minContentHeadroom <= budget) {
        chosenHeader = fullHeaderBlock;
        chosenFooter = compactNextStepSection;
      } else if (minReserve(compactHeaderBlock, chosenNotice, nextStepSection) + minContentHeadroom <= budget) {
        chosenHeader = compactHeaderBlock;
        chosenFooter = nextStepSection;
      } else if (minReserve(compactHeaderBlock, chosenNotice, compactNextStepSection) <= budget) {
        chosenHeader = compactHeaderBlock;
        chosenFooter = compactNextStepSection;
      } else if (minReserve(compactHeaderBlock, chosenNotice, minimalNextStepSection) <= budget) {
        chosenHeader = compactHeaderBlock;
        chosenFooter = minimalNextStepSection;
      } else if (minReserve("# agy-dart Handoff Brief", "", minimalNextStepSection) <= budget) {
        chosenHeader = "# agy-dart Handoff Brief";
        chosenNotice = "";
        chosenFooter = minimalNextStepSection;
      } else {
        // Extreme tiny budget (e.g. 90 B or 320 B with long sessionId): minimal safe fragment
        const tinyResume = resumeCrossWindow ? `Resume: \`${resumeCrossWindow}\`` : `Resume: \`${resumeSameWindow}\``;
        const tinyCandidate =
          Buffer.byteLength(`# agy-dart Handoff Brief\n${tinyResume}`, "utf8") <= budget
            ? `# agy-dart Handoff Brief\n${tinyResume}`
            : Buffer.byteLength(`# agy-dart Handoff Brief\n\`${resumeSameWindow}\``, "utf8") <= budget
              ? `# agy-dart Handoff Brief\n\`${resumeSameWindow}\``
              : fullMarkdown;
        markdown = ensureClosedFencesWithinBudget(tinyCandidate, budget);
        chosenHeader = "";
      }
    }

    if (chosenHeader) {
      const selectedBySection = new Map();
      const sortedItems = items.slice().sort((a, b) => (a.prio !== b.prio ? a.prio - b.prio : a.order - b.order));

      const tryMeasureWith = (sectionId, order, text) => {
        const list = selectedBySection.get(sectionId) || [];
        const nextList = [...list, { order, text }];
        const nextMap = new Map(selectedBySection);
        nextMap.set(sectionId, nextList);
        const doc = assembleDocument(chosenHeader, nextMap, chosenNotice, chosenFooter);
        return { bytes: Buffer.byteLength(doc, "utf8"), doc, nextList };
      };

      for (const it of sortedItems) {
        const fullTry = tryMeasureWith(it.sectionId, it.order, it.text);
        if (fullTry.bytes <= budget) {
          selectedBySection.set(it.sectionId, fullTry.nextList);
          continue;
        }
        // Try line-by-line shrinking for fenced blocks (failure excerpts / diff stat) keeping fence closed
        if (it.shrinkFenced) {
          const rawLines = it.shrinkFenced.content.split("\n");
          let fitted = null;
          for (let keep = rawLines.length - 1; keep >= 1; keep--) {
            // git diff --stat ends with the change totals; keep that line in every smaller sample.
            const subContent = (it.sectionId === "git"
              ? [...rawLines.slice(0, keep - 1), rawLines.at(-1)]
              : rawLines.slice(0, keep)).join("\n");
            const cand = `${it.shrinkFenced.prefix}\n${wrapSafeFence(subContent, it.shrinkFenced.lang)}`;
            const attempt = tryMeasureWith(it.sectionId, it.order, cand);
            if (attempt.bytes <= budget) {
              fitted = attempt.nextList;
              break;
            }
          }
          if (!fitted && rawLines.length > 0) {
            // Measure the actual line that will remain inside the closed fence.
            const retainedLine = it.sectionId === "git" ? rawLines.at(-1) : rawLines[0];
            const lineRuns = retainedLine.match(/`+/g) || [];
            const maxFenceLen = Math.max(3, lineRuns.reduce((m, r) => Math.max(m, r.length), 0) + 1);
            const dummyFence = "`".repeat(maxFenceLen);
            const emptyTemplate = `${it.shrinkFenced.prefix}\n${dummyFence}${it.shrinkFenced.lang}\n\n${dummyFence}`;
            const baseEmpty = tryMeasureWith(it.sectionId, it.order, emptyTemplate);
            const availForLine = budget - baseEmpty.bytes;
            if (availForLine >= 16) {
              const clippedLine = truncateUtf8Safe(retainedLine, availForLine);
              if (clippedLine) {
                const cand = `${it.shrinkFenced.prefix}\n${wrapSafeFence(clippedLine, it.shrinkFenced.lang)}`;
                const attempt = tryMeasureWith(it.sectionId, it.order, cand);
                if (attempt.bytes <= budget) {
                  fitted = attempt.nextList;
                }
              }
            }
          }
          if (fitted) {
            selectedBySection.set(it.sectionId, fitted);
          }
        }
      }

      markdown = assembleDocument(chosenHeader, selectedBySection, chosenNotice, chosenFooter);
      markdown = ensureClosedFencesWithinBudget(markdown, budget);
    }
  }

  // Final whole-document secret redaction backstop before final budget/fence guard
  markdown = redactSecrets(markdown).text;

  // Final hard guard: strict <= budget, valid UTF-8, closed fences
  if (Buffer.byteLength(markdown, "utf8") > budget || hasUnclosedFence(markdown)) {
    if (Buffer.byteLength(markdown, "utf8") > budget) {
      truncated = true;
    }
    markdown = ensureClosedFencesWithinBudget(markdown, budget);
  }

  const bytes = Buffer.byteLength(markdown, "utf8");
  const rawSummary =
    summaryParts.length > 0
      ? summaryParts.join(" | ")
      : confirmedConversation
        ? `conv=${redactAndFlatten(confirmedConvId, 48)}`
        : `scope=${redactAndFlatten(rawScope, 32)}`;
  const summary = redactAndFlatten(rawSummary, 240);

  // Sanitized structured anchors for Sidecar secondary button ("Copy Handoff Prompt")
  const anchors = confirmedConversation
    ? {
        confirmed: true,
        conversationId: redactAndFlatten(confirmedConvId, 96),
        sessionId: hasPersistedCheckpoint ? redactAndFlatten(confirmedCheckpointSessionId, 96) : "",
        sampledAt,
        workspace: safeWorkspace,
        branch: safeBranch,
        gitHead,
        gitHeadStatus,
        gitDirtyEntries,
        artifacts: brainInfo.artifacts.map((a) => ({
          name: a.name,
          path: a.path,
          mtime: a.mtime
        })),
        userConstraints: (userIntent.allUserConstraints || []).slice(0, 3).map((c) => c.text),
        nextTasks: openTasks.slice(0, 3).map((t) => `[${t.marker}] ${t.text}`),
        modifiedFiles: modifiedFileAnchors,
        modifiedFileCount: modifiedFileAnchors.length > 0 ? Math.max(modifiedFileCount, modifiedFileAnchors.length) : 0,
        failingChecks: failingAnchors,
        passingChecks: passingAnchors,
        recentSources: recentSources.slice(0, 3).map((s) => ({
          id: redactAndFlatten(s?.id ?? s?.sourceId ?? "", 80),
          label: redactAndFlatten(s?.label || "untitled", 120)
        })),
        stallSummary: stallAnchorSummary,
        resumeSameWindow,
        resumeCrossWindow
      }
    : {
        confirmed: false,
        conversationId: "",
        sessionId: "",
        sampledAt: "",
        workspace: "",
        branch: "",
        gitHead: "",
        gitHeadStatus: "",
        gitDirtyEntries: null,
        artifacts: [],
        userConstraints: [],
        nextTasks: [],
        modifiedFiles: [],
        modifiedFileCount: 0,
        failingChecks: [],
        passingChecks: [],
        recentSources: [],
        stallSummary: "",
        resumeSameWindow,
        resumeCrossWindow: ""
      };

  const compactCommand = {
    zh: buildCompactCommand(anchors, { lang: "zh" }),
    en: buildCompactCommand(anchors, { lang: "en" })
  };

  return {
    mode: "agent",
    scope: rawScope,
    confirmedConversation,
    conversationId: confirmedConvId,
    secretRedactionEnabled,
    sampledAt,
    markdown,
    summary,
    bytes,
    truncated,
    anchors,
    compactCommand,
    resumeCommand: resumeCrossWindow || resumeSameWindow,
    readStats: userIntent.readStats,
    gitTimedOut: gitInfo.timedOut
  };
}

/**
 * Build a compact, cache-friendly Markdown handoff brief for `/compact` or session switches.
 * Strictly bounded to `<= maxBytes` UTF-8 bytes without broken multi-byte characters.
 */
export function buildHandoffBrief({
  store = null,
  sessionId = "default",
  cwd = "",
  cacheDiag = null,
  maxBytes = DEFAULT_MAX_BYTES,
  sinceTs = null,
  stallContext = null,
  safetyContext = null,
  mode = "full",
  conversationId = "",
  conversationConfirmed = undefined,
  scope = "conversation",
  brainRoots = [],
  includeDefaultRoots = true,
  gitExecFn = null,
  gitBudgetMs = GIT_TOTAL_BUDGET_MS,
  monoNsFn = process.hrtime.bigint,
  nowFn = Date.now
} = {}) {
  if (mode === "agent") {
    return buildAgentHandoffBrief({
      store,
      sessionId,
      cwd,
      maxBytes,
      sinceTs,
      stallContext,
      safetyContext,
      conversationId,
      conversationConfirmed: conversationConfirmed === true,
      scope,
      brainRoots,
      includeDefaultRoots,
      gitExecFn,
      gitBudgetMs,
      monoNsFn,
      nowFn
    });
  }

  const rawScope = typeof scope === "string" && scope.trim() ? scope.trim() : "conversation";
  const isOverviewFull = rawScope !== "conversation" || conversationConfirmed === false;

  const sid = typeof sessionId === "string" && sessionId.trim() ? sessionId.trim() : "default";
  const parsedMax = Number(maxBytes);
  const budget = Number.isFinite(parsedMax) && parsedMax > 0 ? Math.floor(parsedMax) : DEFAULT_MAX_BYTES;
  const rawCwd = typeof cwd === "string" ? cwd.trim() : "";

  const gitInfo = inspectGitWorkspace(rawCwd, {
    includeExtended: false,
    gitBudgetMs,
    gitExecFn,
    monoNsFn
  });

  let checkpoint = null;
  let resumeState = null;

  if (store && typeof store.getSessionCheckpoint === "function") {
    try {
      const cpSince = toFiniteNumber(sinceTs);
      checkpoint =
        cpSince !== null && cpSince > 0
          ? store.getSessionCheckpoint(sid, { sinceTs: cpSince })
          : store.getSessionCheckpoint(sid);
    } catch {
      checkpoint = null;
    }
  }
  if (store && typeof store.getResumeState === "function") {
    try {
      const resumeSince = toFiniteNumber(sinceTs);
      const resumeOpts = resumeSince !== null ? { sinceTs: resumeSince } : {};
      resumeState = store.getResumeState(sid, 5, resumeOpts);
    } catch {
      resumeState = null;
    }
  }
  if (!checkpoint && resumeState?.sessionCheckpoint) {
    checkpoint = resumeState.sessionCheckpoint;
  }

  const modifiedFiles = Array.isArray(checkpoint?.modifiedFiles) ? checkpoint.modifiedFiles.filter(Boolean) : [];
  const cpModCount = toFiniteNumber(checkpoint?.modifiedFileCount);
  const modifiedFileCount = cpModCount !== null ? Math.max(modifiedFiles.length, cpModCount) : modifiedFiles.length;
  const lastTest = checkpoint?.lastTest || null;
  const lastBuild = checkpoint?.lastBuild || null;
  const recentSources = Array.isArray(resumeState?.recentSources) ? resumeState.recentSources.slice(0, 5) : [];

  const sections = [];
  const summaryParts = [];

  // 1. Header & workspace metadata
  const headerLines = ["# agy-dart Handoff Brief", `- **Session**: \`${sanitizeInline(sid, 96)}\``];
  if (rawCwd) {
    headerLines.push(`- **Workspace**: \`${sanitizeInline(rawCwd.replace(/\\/g, "/"), 220)}\``);
  }
  if (gitInfo.isGit && gitInfo.branch) {
    headerLines.push(`- **Git Branch**: \`${sanitizeInline(gitInfo.branch, 120)}\``);
    summaryParts.push(`branch=${sanitizeInline(gitInfo.branch, 48)}`);
  }
  sections.push(headerLines.join("\n"));

  // 1b. Optional Stall Rescue Snapshot (pre-generated by Sidecar Stall Watchdog when stalled/suspect)
  if (stallContext && typeof stallContext === "object" && (stallContext.phase || stallContext.severity || stallContext.causeId)) {
    const stallLines = [];
    const sevLabel = String(stallContext.severity || "stalled").toUpperCase();
    const silentSec = toFiniteNumber(stallContext.silentSec);
    const threshSec = toFiniteNumber(stallContext.stalledThresholdSec ?? stallContext.thresholdSec);
    const silentPart = silentSec !== null
      ? (threshSec !== null ? `silent ${formatDurationCompact(silentSec)} / threshold ${formatDurationCompact(threshSec)}` : `silent ${formatDurationCompact(silentSec)}`)
      : "";
    stallLines.push(`- **Status**: ${sanitizeInline(sevLabel, 24)}${silentPart ? ` (${silentPart})` : ""}`);
    if (stallContext.phase) {
      const subPart = stallContext.subphase ? ` (${sanitizeInline(stallContext.subphase, 48)})` : "";
      const ctxTok = toFiniteNumber(stallContext.contextTokens);
      const ctxPart = ctxTok !== null && ctxTok > 0 ? ` · ${formatTokensK(ctxTok)} tok` : "";
      const modelPart = stallContext.model ? ` · \`${sanitizeInline(stallContext.model, 64)}\`` : "";
      stallLines.push(`- **Phase**: \`${sanitizeInline(stallContext.phase, 32)}\`${subPart}${ctxPart}${modelPart}`);
    }
    if (stallContext.causeLabel || stallContext.causeId) {
      const cLabel = sanitizeInline(stallContext.causeLabel || stallContext.causeId, 120);
      const cIdPart = stallContext.causeId && stallContext.causeLabel ? ` (\`${sanitizeInline(stallContext.causeId, 48)}\`)` : "";
      stallLines.push(`- **Suspected Cause**: ${cLabel}${cIdPart}`);
    }
    const toolName = stallContext.activeTool || stallContext.lastCompletedTool || "";
    const toolSummary = stallContext.activeToolSummary || "";
    if (toolName || toolSummary) {
      const toolLabel = toolName ? `\`${sanitizeInline(toolName, 64)}\`` : "`tool`";
      const sumPart = toolSummary ? ` — \`${sanitizeInline(toolSummary, 160)}\`` : "";
      stallLines.push(`- **Last Tool / Command**: ${toolLabel}${sumPart}`);
    }
    if (!isOverviewFull && stallContext.lastUserInput) {
      stallLines.push(`- **Last User Input**: ${sanitizeInline(stallContext.lastUserInput, 220)}`);
    }
    if (Array.isArray(stallContext.tips) && stallContext.tips.length > 0) {
      const cleanTips = stallContext.tips
        .filter((tip) => typeof tip === "string" && tip.trim())
        .slice(0, 2)
        .map((tip, i) => `  ${i + 1}. ${sanitizeInline(tip, 220)}`);
      if (cleanTips.length > 0) {
        stallLines.push(`- **Troubleshooting**:\n${cleanTips.join("\n")}`);
      }
    }
    if (stallLines.length > 0) {
      sections.push(`## Stall Rescue Snapshot\n${stallLines.join("\n")}`);
      summaryParts.unshift(`stall=${sanitizeInline(String(stallContext.severity || "stalled").toLowerCase(), 16)}`);
    }
  }

  // 1c. Optional Safety Monitor Advisory (only when alerting)
  if (isAlertingSafetyContext(safetyContext)) {
    const safetyLines = buildSafetyAdvisoryLines(safetyContext);
    if (safetyLines.length > 0) {
      sections.push(`## Safety Monitor Advisory\n${safetyLines.join("\n")}`);
      summaryParts.push(`safety=${sanitizeInline(String(safetyContext.status || "alert"), 24)}`);
    }
  }

  // 2. Bounded git diff --stat
  if (gitInfo.isGit && gitInfo.diffStat) {
    sections.push(`## Git Diff Stat\n\`\`\`text\n${gitInfo.diffStat}\n\`\`\``);
  }

  // 3. Structured session checkpoint (modified files, last test, last build)
  const cpLines = [];
  if (modifiedFiles.length > 0) {
    const shown = modifiedFiles.slice(0, 12).map((f) => `\`${sanitizeInline(f, 160)}\``);
    const extra = modifiedFileCount > shown.length ? ` (+${modifiedFileCount - shown.length} more)` : "";
    cpLines.push(`- **Modified Files (${modifiedFileCount})**: ${shown.join(", ")}${extra}`);
    summaryParts.push(`${modifiedFileCount} modified`);
  }
  const testLine = formatVerificationLine("Last Test", lastTest, { allowRawSummary: !isOverviewFull });
  if (testLine) {
    cpLines.push(testLine);
    summaryParts.push(`test=${lastTest.ok ? "PASS" : "FAIL"}`);
  }
  const buildLine = formatVerificationLine("Last Build", lastBuild, { allowRawSummary: !isOverviewFull });
  if (buildLine) {
    cpLines.push(buildLine);
    summaryParts.push(`build=${lastBuild.ok ? "PASS" : "FAIL"}`);
  }
  const unresolvedFullLines = [];
  for (const [kindLabel, rec] of [
    ["test", lastTest],
    ["build", lastBuild]
  ]) {
    if (!rec || typeof rec !== "object") continue;
    const entries = extractUnresolvedFailureEntries(rec, kindLabel);
    if (entries.length === 0) continue;
    const extras = rec.ok
      ? entries
      : entries.filter((u, idx) => {
          if (idx === 0 && rec.checkKey && u.checkKey && u.checkKey === rec.checkKey) return false;
          if (rec.command && u.command === rec.command) return false;
          return true;
        });
    if (rec.ok && extras.length > 0) {
      summaryParts.push(`${kindLabel}-unresolved=${extras.length}`);
    }
    const uLabel = kindLabel === "build" ? "Unresolved Build Failure" : "Unresolved Test Failure";
    for (const u of extras.slice(0, 3)) {
      const uLine = formatVerificationLine(uLabel, { ...u, ok: false }, { allowRawSummary: !isOverviewFull });
      if (uLine) {
        cpLines.push(uLine);
        unresolvedFullLines.push(uLine);
      }
    }
  }
  const checkpointSection = `## Session Checkpoint\n${cpLines.join("\n")}`;
  if (cpLines.length > 0) sections.push(checkpointSection);

  // 4. Recent indexed FTS5 handles
  if (recentSources.length > 0) {
    const srcLines = recentSources.map((src) => {
      const id = sanitizeInline(src?.id ?? src?.sourceId ?? "", 80);
      const label = sanitizeInline(src?.label || "untitled", 160);
      const sz = formatBytesCompact(src?.bytes_total ?? src?.bytesTotal ?? 0);
      const chunks = Number(src?.chunk_count ?? src?.chunkCount ?? 0);
      const chunkNote = chunks > 0 ? `, ${chunks} ${chunks === 1 ? "chunk" : "chunks"}` : "";
      return `- \`${id}\` — ${label} (${sz}${chunkNote})`;
    });
    sections.push(`## Indexed FTS5 Handles\n${srcLines.join("\n")}`);
    summaryParts.push(`${recentSources.length} FTS5 ${recentSources.length === 1 ? "source" : "sources"}`);
  }

  // 5. Live KV-cache snapshot
  if (hasCacheSnapshot(cacheDiag)) {
    const kvLines = [];
    const model = sanitizeInline(cacheDiag.currentModel || cacheDiag.modelProfile?.id || "", 96);
    const ctxTok = Number(cacheDiag.currentContextTokens || 0);
    const winTok = Number(cacheDiag.modelProfile?.windowTokens || 0);
    const temp = sanitizeInline(cacheDiag.cacheTemperature || "cold", 32);
    const advice = sanitizeInline(cacheDiag.compactAdvice || "none", 48);
    const hitRate = toFiniteNumber(cacheDiag.weightedHitRate);
    const savedUsd = formatUsdCompact(cacheDiag.estimatedSavedUsd);

    const row1 = [];
    if (model) row1.push(`**Model**: \`${model}\``);
    if (ctxTok > 0) {
      const ctxStr = winTok > 0
        ? `${formatTokensK(ctxTok)} / ${formatTokensK(winTok)} (${Math.round((ctxTok / winTok) * 100)}%)`
        : `${formatTokensK(ctxTok)} tok`;
      row1.push(`**Context**: ${ctxStr}`);
    }
    if (row1.length > 0) kvLines.push(`- ${row1.join(" | ")}`);

    const row2 = [];
    if (temp) row2.push(`**Cache**: ${temp.toUpperCase()}`);
    if (hitRate !== null) row2.push(`**Hit Rate**: ${(hitRate * 100).toFixed(1)}%`);
    if (advice) row2.push(`**Advice**: \`${advice}\``);
    if (savedUsd !== null) {
      row2.push(`**Est. Saved**: ${savedUsd}`);
    }
    if (cacheDiag.ttlStatus && cacheDiag.ttlStatus !== "cold") {
      const ttlRem = toFiniteNumber(cacheDiag.ttlRemainingSec);
      const ttlDetail =
        cacheDiag.ttlStatus === "expired"
          ? "expired"
          : ttlRem !== null
            ? `${formatDurationCompact(ttlRem)} left`
            : cacheDiag.ttlStatus;
      row2.push(`**TTL**: ${ttlDetail}`);
    }
    if (row2.length > 0) kvLines.push(`- ${row2.join(" | ")}`);

    if (kvLines.length > 0) {
      sections.push(`## KV-Cache Snapshot\n${kvLines.join("\n")}`);
      const ctxPart = ctxTok > 0 ? `ctx=${formatTokensK(ctxTok)}` : "";
      const tempPart = temp ? temp : "";
      if (ctxPart || tempPart) {
        summaryParts.push([ctxPart, tempPart ? `(${tempPart})` : ""].filter(Boolean).join(" "));
      }
    }
  }

  // 6. Actionable next step
  const nextStepSection = `## Next Step\n${NEXT_STEP_LINE}`;

  const rawBody = sections.join("\n\n");
  const redactedBody = redactSecrets(rawBody).text;
  const fullMarkdown = `${redactedBody}\n\n${nextStepSection}`;

  let markdown = fullMarkdown;
  let truncated = false;

  if (Buffer.byteLength(fullMarkdown, "utf8") > budget) {
    truncated = true;
    const footerBlock = `\n\n... [truncated to <=${budget} B]\n\n${nextStepSection}`;
    const footerBytes = Buffer.byteLength(footerBlock, "utf8");

    if (budget > footerBytes + 32) {
      const bodyBudget = budget - footerBytes;
      let body = redactedBody;
      const failedChecks = [!lastTest?.ok && testLine, !lastBuild?.ok && buildLine, ...unresolvedFullLines].filter(Boolean);
      if (failedChecks.length) {
        // The detailed file list can fill the preview before the actionable failure is reached.
        const rest = cpLines.filter(line => !failedChecks.includes(line));
        const remainingSections = sections.slice(1).map(section =>
          section === checkpointSection ? (rest.length ? `## Session Checkpoint\n${rest.join("\n")}` : "") : section
        );
        body = redactSecrets([sections[0], `## Failing Checks\n${failedChecks.join("\n")}`, ...remainingSections]
          .filter(Boolean).join("\n\n")).text;
      }
      let cutBody = truncateUtf8Safe(body, bodyBudget);
      // Prefer breaking cleanly on a newline if it preserves at least 60% of available body budget
      const lastNl = cutBody.lastIndexOf("\n");
      if (lastNl > 0 && Buffer.byteLength(cutBody.slice(0, lastNl), "utf8") >= Math.floor(bodyBudget * 0.6)) {
        cutBody = cutBody.slice(0, lastNl).trimEnd();
      }
      // Close an unclosed fenced code block if truncation happened mid-fence
      const fenceCount = (cutBody.match(/^```/gm) || []).length;
      if (fenceCount % 2 === 1) {
        const closeFence = "\n```";
        const closeBytes = Buffer.byteLength(closeFence, "utf8");
        if (Buffer.byteLength(cutBody, "utf8") + closeBytes <= bodyBudget) {
          cutBody += closeFence;
        } else {
          cutBody = `${truncateUtf8Safe(cutBody, Math.max(0, bodyBudget - closeBytes))}${closeFence}`;
        }
      }
      markdown = `${cutBody}${footerBlock}`;
    } else {
      // Extreme tiny maxBytes budget: hard UTF-8 safe cap
      markdown = truncateUtf8Safe(fullMarkdown, budget);
    }

    // Final hard invariant guard
    if (Buffer.byteLength(markdown, "utf8") > budget || hasUnclosedFence(markdown)) {
      markdown = ensureClosedFencesWithinBudget(markdown, budget);
    }
  }

  const bytes = Buffer.byteLength(markdown, "utf8");
  const rawSummary = summaryParts.length > 0 ? summaryParts.join(" | ") : `session=${sanitizeInline(sid, 48)}`;
  const summary = redactSecrets(rawSummary).text;

  const fullFailingChecks = [];
  const seenFullFailKeys = new Set();
  const pushFullFailingCheck = (kind, rec) => {
    if (!rec || typeof rec !== "object") return;
    const cmd = rec.command || rec.name || kind;
    const dedupeKey = `${kind}:${rec.checkKey || cmd}`;
    if (seenFullFailKeys.has(dedupeKey)) return;
    seenFullFailKeys.add(dedupeKey);
    fullFailingChecks.push({
      kind,
      command: cmd,
      firstErrorLine: pickVerificationErrorLine(rec)
    });
  };
  if (lastTest && lastTest.ok === false) {
    pushFullFailingCheck("test", lastTest);
  }
  for (const u of extractUnresolvedFailureEntries(lastTest, "test")) {
    pushFullFailingCheck(u.kind || "test", u);
  }
  if (lastBuild && lastBuild.ok === false) {
    pushFullFailingCheck("build", lastBuild);
  }
  for (const u of extractUnresolvedFailureEntries(lastBuild, "build")) {
    pushFullFailingCheck(u.kind || "build", u);
  }
  const fullCompactAnchors = {
    confirmed: !isOverviewFull,
    userConstraints: [],
    modifiedFiles: modifiedFiles.slice(0, 6),
    modifiedFileCount,
    failingChecks: fullFailingChecks,
    nextTasks: []
  };
  const compactCommand = {
    zh: buildCompactCommand(fullCompactAnchors, { lang: "zh" }),
    en: buildCompactCommand(fullCompactAnchors, { lang: "en" })
  };

  return {
    markdown,
    summary,
    bytes,
    truncated,
    compactCommand
  };
}
