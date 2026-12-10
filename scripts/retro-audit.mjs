#!/usr/bin/env node
/**
 * agy-dart Cross-Session Friction Retrospective Engine (`agy-dart audit retro`).
 *
 * Two-stage Claude-Code `/insights`-inspired architecture (zero external dependencies):
 *  - Stage A (this script, 0 LLM tokens, <=3s wall-clock budget, <=6 KB UTF-8 summary):
 *    Strictly read-only scan of recent Antigravity App/IDE/CLI transcripts, workspace
 *    `topics/pitfalls.md`, and optional `safety-audit-state.json`. Produces redacted
 *    `overview`, `friction_signals`, `working_well`, and `rule_candidates_hint`.
 *  - Stage B (optional single LLM pass): feed the compact Markdown output + built-in
 *    4-section prompt skeleton into a session to synthesize durable `AGENTS.md` / `/learn` rules.
 *
 * Security & privacy invariants:
 *  - Strictly read-only on all local transcripts, memory files, and safety state files.
 *  - `user_corrections` are extracted EXCLUSIVELY from verified human `USER_INPUT` steps
 *    (never from assistant/planner responses, tool outputs, or subagent wrappers).
 *  - Every emitted user snippet, path, and error signature passes `redactSecrets(..., { force: true })`.
 *  - Optional offline `--html` uses zero external links/CDNs and strictly `'Source Han Sans CN', sans-serif`.
 */
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";
import {
  analyzeTranscriptCache,
  extractStepText,
  isSubagentStep,
  parseTranscriptLines
} from "../context/lib/cache-analyzer.js";
import {
  getAntigravityBrainRoots,
  isSafeConversationId
} from "../context/lib/cache/transcript-locator.js";
import { parseTimeMs } from "../context/lib/cache/usage-normalizer.js";
import { getEffectiveConfig } from "../context/lib/config.js";
import {
  readMemoryFileState,
  resolveMemoryRoot
} from "../context/lib/memory-bank.js";
import { detectSensitiveFile, redactSecrets } from "../context/lib/security.js";
import { stableSortObject, truncateUtf8Safe } from "../context/lib/stable-json.js";
import { isHeadlessWorkerPrompt, isTtlKeepalivePrompt } from "../context/lib/watchdog-lease.js";
import { auditHarness } from "./harness-audit.mjs";

const DEFAULT_DAYS = 14;
const DEFAULT_RECENT = 40;
const DEFAULT_MAX_BUDGET_MS = 2800;
const MAX_TRANSCRIPT_READ_BYTES = 2 * 1024 * 1024;
const MAX_SUMMARY_BYTES = 6144;
const MAX_CORRECTIONS = 12;
const MAX_CORRECTION_ITEM_BYTES = 140;
const MAX_HOT_FILES = 8;
const MAX_RECURRING_ERRORS = 8;
const MAX_ABLATION_CANDIDATES = 4;
const MAX_SKILL_CANDIDATES = 3;
const HIGH_CONTEXT_THRESHOLD = 130_000;

const PREFERRED_TRANSCRIPT_SUBPATHS = Object.freeze([
  [".system_generated", "logs", "transcript.jsonl"],
  [".system_generated", "transcript.jsonl"],
  ["transcript.jsonl"],
  [".system_generated", "logs", "transcript_full.jsonl"],
  [".system_generated", "transcript_full.jsonl"],
  ["transcript_full.jsonl"]
]);

const SUBAGENT_MSG_WRAPPER_RE =
  /\[Message\]\s+timestamp=\S+\s+sender=[0-9a-f-]{8,}|<original_task>|<subagent_reminder>|\brunning as a subagent,\s*invoked by a caller agent\b/i;
const CONTROL_COMMAND_RE =
  /^\/(?:compact|clear|reset|help|status|model|exit|quit|new|undo|redo|branch|effort|resume|stop|cancel|continue|keepalive|grill-me|plan|goal|boost|run-workflow|swarm|browser|generative_ui)(?:\s|$)/i;
const BARE_SLASH_CMD_RE = /^\/[a-z][a-z0-9_-]*$/i;

const USER_CORRECTION_RE =
  /(?:不对|错了|不要这样|别改|别动|重来|撤回|回滚|为什么又|不是让你|搞错了|停一下|换回)|\b(?:instead|don't|do\s+not|wrong|revert|rollback|undo|not\s+what\s+i|why\s+did\s+you)\b|(?:^|[.!?,;:\s])(?:please\s+)?stop(?:\s+(?:doing|editing|changing|modifying|running|that|this|now|and\b)|[!.,]|$)/i;

const READ_ONLY_TOOL_OUTPUT_RE = /^(?:Showing lines \d+-\d+ of \d+|## Query \d+ \[|## Outline:)/;
const PASSING_OR_SOURCE_LINE_RE =
  /^\s*(?:\d+:\s|[✔✓]\s|ok\s+\d+\b|ℹ\s+(?:tests|suites|pass|fail\s+0|cancelled|skipped|todo|duration_ms)\b)/;
const SPECIFIC_ERROR_LINE_RE =
  /(?:Encountered error in (?:tool|step) execution|Atomic edit aborted|Partial edit applied|Tool error \(|Verify \[FAIL|## \[FAIL|## \[ERROR|not ok\s+\d+|^\s*(?:FAIL|FAILED)\s+\S|ℹ\s+fail\s+[1-9]\d*\b|AssertionError|TypeError|SyntaxError|ReferenceError|RangeError|ModuleNotFoundError|ImportError|FileNotFoundError|PermissionError|RuntimeError|ValidationError|ZodError|\b(?:ENOENT|EPERM|EBUSY|EACCES)\s*:|Compilation failed|Build failed|error(?:\[E\d{4}\]|\s+(?:TS|CS)\d{4})\s*:|tool call denied|\bError:\s+\S)/m;
const GENERIC_EXIT_FAIL_RE = /^Command exited with code [1-9]\d*\.?$/i;
const READ_GUARD_DENIAL_RE = /\[agy-dart protection\]/i;

const EDIT_TOOL_NAMES = new Set([
  "edit_file",
  "write_file",
  "write_to_file",
  "replace_file_content",
  "multi_replace_file_content",
  "apply_edits"
]);

const BATCH_TOOL_NAMES = new Set([
  "batch_search",
  "read_slices",
  "apply_edits",
  "run_checks",
  "ctx_execute",
  "ctx_batch"
]);

function compareAscii(a, b) {
  const sa = String(a ?? "");
  const sb = String(b ?? "");
  return sa < sb ? -1 : sa > sb ? 1 : 0;
}

function roundNum(val, digits = 3) {
  const n = Number(val);
  if (!Number.isFinite(n)) return 0;
  const f = 10 ** digits;
  return Math.round(n * f) / f;
}

function isUncPath(p) {
  return typeof p === "string" && /^[\\/]{2}/.test(p.trim());
}

function resolveCanonicalLocal(p) {
  const real =
    typeof fs.realpathSync.native === "function" ? fs.realpathSync.native(p) : fs.realpathSync(p);
  if (process.platform === "win32") {
    const m = real.match(/^\\\\\?\\([a-zA-Z]:\\.*)$/);
    if (m) return m[1];
  }
  return real;
}

function isStrictPathInside(childPath, parentPath) {
  if (!childPath || !parentPath) return false;
  const nc = process.platform === "win32" ? childPath.toLowerCase() : childPath;
  const np = process.platform === "win32" ? parentPath.toLowerCase() : parentPath;
  const rel = path.relative(np, nc);
  return Boolean(
    rel &&
      rel !== "." &&
      rel !== ".." &&
      !rel.startsWith(`..${path.sep}`) &&
      !rel.startsWith("../") &&
      !path.isAbsolute(rel)
  );
}

function isPathInsideOrEqual(candidatePath, rootPath) {
  if (!candidatePath || !rootPath) return false;
  const nc = process.platform === "win32" ? path.resolve(candidatePath).toLowerCase() : path.resolve(candidatePath);
  const np = process.platform === "win32" ? path.resolve(rootPath).toLowerCase() : path.resolve(rootPath);
  const rel = path.relative(np, nc);
  return (
    rel === "" ||
    (rel !== ".." && !rel.startsWith(`..${path.sep}`) && !rel.startsWith("../") && !path.isAbsolute(rel))
  );
}

function redactAndFlatten(val, maxBytes = 140) {
  if (val === null || val === undefined) return "";
  const redacted = redactSecrets(String(val), { force: true }).text;
  const flat = redacted
    .replace(/\x1b\[[0-9;]*[A-Za-z]/g, "")
    .replace(/[\r\n\t\x00-\x1f\x7f-\x9f]+/g, " ")
    .replace(/\s{2,}/g, " ")
    .trim();
  if (!flat) return "";
  if (Buffer.byteLength(flat, "utf8") <= maxBytes) return flat;
  const suffix = maxBytes >= 16 ? "..." : "";
  const cap = Math.max(0, maxBytes - Buffer.byteLength(suffix, "utf8"));
  return `${truncateUtf8Safe(flat, cap).trimEnd()}${suffix}`;
}

function normalizeDisplayPath(rawPath, workspaceHint = "") {
  if (typeof rawPath !== "string" || !rawPath.trim()) return "";
  let s = rawPath.trim().replace(/^["']|["']$/g, "");
  if (!s) return "";
  s = redactSecrets(s, { force: true }).text;
  if (workspaceHint && path.isAbsolute(s)) {
    try {
      if (isPathInsideOrEqual(s, workspaceHint)) {
        const rel = path.relative(workspaceHint, s).replace(/\\/g, "/");
        if (rel && !rel.startsWith("..")) return truncateUtf8Safe(rel, 96);
      }
    } catch {}
  }
  const posix = s.replace(/\\/g, "/").replace(/^\.\//, "");
  const parts = posix.split("/").filter(Boolean);
  if (parts.length <= 3) return truncateUtf8Safe(posix, 96);
  return truncateUtf8Safe(parts.slice(-3).join("/"), 96);
}

function normalizeWorkspaceKey(rawPath) {
  if (typeof rawPath !== "string" || !rawPath.trim()) return "";
  const trimmed = rawPath.trim().replace(/^["']|["']$/g, "");
  if (!trimmed || trimmed.includes("\0") || isUncPath(trimmed)) return "";
  const abs = path.resolve(trimmed);
  const norm = abs.replace(/\\/g, "/").replace(/\/+$/, "");
  return process.platform === "win32" ? norm.toLowerCase() : norm;
}

function shortWorkspaceLabel(rawPath) {
  if (!rawPath) return "(unknown)";
  const clean = redactSecrets(String(rawPath), { force: true }).text.replace(/\\/g, "/").replace(/\/+$/, "");
  const parts = clean.split("/").filter(Boolean);
  if (parts.length <= 2) return truncateUtf8Safe(clean, 64);
  return truncateUtf8Safe(parts.slice(-2).join("/"), 64);
}

function parseMaybeJsonObject(val) {
  if (!val) return {};
  if (typeof val === "object" && !Array.isArray(val)) return val;
  if (typeof val === "string") {
    try {
      const parsed = JSON.parse(val);
      if (parsed && typeof parsed === "object" && !Array.isArray(parsed)) return parsed;
    } catch {}
  }
  return {};
}

function unquoteArgValue(raw) {
  if (typeof raw !== "string") return "";
  let s = raw.trim();
  for (let i = 0; i < 2; i++) {
    if (s.length >= 2 && s[0] === '"' && s[s.length - 1] === '"') {
      try {
        const parsed = JSON.parse(s);
        if (typeof parsed === "string") {
          s = parsed.trim();
          continue;
        }
      } catch {
        s = s.slice(1, -1).trim();
      }
    } else if (s.length >= 2 && s[0] === "'" && s[s.length - 1] === "'") {
      s = s.slice(1, -1).trim();
    }
    break;
  }
  return s;
}

function extractToolCallsFromStep(step) {
  if (!step || typeof step !== "object") return [];
  const raw = Array.isArray(step.tool_calls)
    ? step.tool_calls
    : Array.isArray(step.toolCalls)
      ? step.toolCalls
      : [];
  const out = [];
  for (const call of raw) {
    if (!call || typeof call !== "object") continue;
    let name = typeof call.name === "string" ? call.name.trim() : "";
    let args = parseMaybeJsonObject(call.args ?? call.arguments ?? call.input);
    if (!name && call.function && typeof call.function === "object") {
      name = typeof call.function.name === "string" ? call.function.name.trim() : "";
      args = parseMaybeJsonObject(call.function.arguments ?? call.function.args);
    }
    if (!name) continue;
    if (name === "call_mcp_tool") {
      const innerName = unquoteArgValue(args.ToolName ?? args.toolName ?? args.tool_name ?? "");
      if (innerName) {
        name = innerName;
        args = parseMaybeJsonObject(args.Arguments ?? args.arguments ?? {});
      }
    }
    const bare = name
      .toLowerCase()
      .replace(/^default_api:/, "")
      .replace(/^mcp_[^_]+_/, "")
      .replace(/^agy-dart_(?:fast|context)[.:/_-]/, "");
    out.push({ name, bare, args });
  }
  return out;
}

function extractEditedPathsFromToolCall(tc) {
  if (!tc || !EDIT_TOOL_NAMES.has(tc.bare)) return [];
  const args = tc.args || {};
  const out = [];
  if (tc.bare === "apply_edits") {
    const edits = Array.isArray(args.edits) ? args.edits : [];
    const cwd = unquoteArgValue(args.cwd ?? "");
    for (const item of edits) {
      const p = unquoteArgValue(item?.path ?? item?.Path ?? "");
      if (!p) continue;
      out.push(cwd && !path.isAbsolute(p) ? path.join(cwd, p) : p);
    }
    return out;
  }
  const single = unquoteArgValue(
    args.Path ?? args.path ?? args.TargetFile ?? args.targetFile ?? args.filePath ?? args.AbsolutePath ?? ""
  );
  if (single) out.push(single);
  return out;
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

/**
 * Strictly validate that a transcript step is genuine human USER_INPUT (never assistant,
 * planner response, tool result, system message, or subagent wrapper).
 */
export function extractAuthenticUserInput(step) {
  if (!step || typeof step !== "object") return "";
  if (isNonHumanSourceStep(step)) return "";
  const rawType = typeof step.type === "string" ? step.type.trim().toUpperCase() : "";
  const rawRole = typeof step.role === "string" ? step.role.trim().toLowerCase() : "";

  if (rawRole && rawRole !== "user") return "";
  if (
    rawType === "PLANNER_RESPONSE" ||
    rawType === "ASSISTANT" ||
    rawType === "ASSISTANT_MESSAGE" ||
    rawType === "SYSTEM_MESSAGE" ||
    rawType === "TOOL_RESULT" ||
    rawType === "TOOL_CALL" ||
    rawType === "GENERIC" ||
    rawType === "RUN_COMMAND" ||
    rawType === "ERROR_MESSAGE" ||
    rawType === "CHECKPOINT" ||
    rawType.startsWith("SUBAGENT")
  ) {
    return "";
  }
  if (rawType && rawType !== "USER_INPUT" && rawType !== "USER" && rawType !== "USER_MESSAGE") {
    return "";
  }
  if (!rawType && rawRole !== "user") {
    return "";
  }
  if (isSubagentStep(step)) return "";

  const rawText =
    extractStepText(step.user_input) ||
    extractStepText(step.userInput) ||
    extractStepText(step.content) ||
    extractStepText(step.text);
  if (!rawText || !rawText.trim()) return "";
  if (
    isHeadlessWorkerPrompt(rawText) ||
    isTtlKeepalivePrompt(rawText) ||
    SUBAGENT_MSG_WRAPPER_RE.test(rawText)
  ) {
    return "";
  }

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
  if (!trimmed) return "";
  if (
    isHeadlessWorkerPrompt(trimmed) ||
    isTtlKeepalivePrompt(trimmed) ||
    SUBAGENT_MSG_WRAPPER_RE.test(trimmed)
  ) {
    return "";
  }
  if (!trimmed.includes("\n") && (CONTROL_COMMAND_RE.test(trimmed) || BARE_SLASH_CMD_RE.test(trimmed))) {
    return "";
  }
  return trimmed;
}

function extractCorrectionSnippet(userText) {
  if (!userText || !USER_CORRECTION_RE.test(userText)) return "";
  const clauses = userText
    .split(/[\r\n]+|(?<=[。！？!?.;；])\s*/)
    .map((s) => s.trim())
    .filter(Boolean);
  const hit = clauses.find((c) => USER_CORRECTION_RE.test(c)) || userText;
  return redactAndFlatten(hit, MAX_CORRECTION_ITEM_BYTES);
}

function isToolResultOrErrorStep(step) {
  if (!step || typeof step !== "object") return false;
  const rawType = typeof step.type === "string" ? step.type.trim().toUpperCase() : "";
  if (
    rawType === "USER_INPUT" ||
    rawType === "USER" ||
    rawType === "USER_MESSAGE" ||
    rawType === "PLANNER_RESPONSE" ||
    rawType === "ASSISTANT" ||
    rawType === "SYSTEM_MESSAGE"
  ) {
    return false;
  }
  const rawRole = typeof step.role === "string" ? step.role.trim().toLowerCase() : "";
  if (rawRole === "user" || rawRole === "assistant") return false;
  return Boolean(
    rawType === "TOOL_RESULT" ||
      rawType === "GENERIC" ||
      rawType === "RUN_COMMAND" ||
      rawType === "ERROR_MESSAGE" ||
      step.tool_result !== undefined ||
      step.output !== undefined ||
      step.error !== undefined ||
      step.exitCode !== undefined ||
      step.exit_code !== undefined
  );
}

function normalizeErrorSignature(rawLine) {
  const redacted = redactSecrets(String(rawLine || ""), { force: true }).text;
  const clean = redacted
    .replace(/\x1b\[[0-9;]*[A-Za-z]/g, "")
    .replace(/^Encountered error in (?:tool|step) execution:\s*/i, "")
    .replace(/[A-Za-z]:\\[^\s:'"`<>|]+/g, "<PATH>")
    .replace(/(?:^|[\s(])\/(?:Users|home|tmp|var|opt|etc|mnt|private)\/[^\s:'"`<>|]+/g, " <PATH>")
    .replace(/(?:\bfile:\/\/\/?)[^\s)'"`]+/gi, "<URI>")
    .replace(/:\d+(?::\d+)?\b/g, ":<N>")
    .replace(/\(\d+,\s*\d+\)/g, "(<N>)")
    .replace(/\b20\d{2}-\d{2}-\d{2}[T\s]\d{2}:\d{2}:\d{2}(?:\.\d+)?Z?\b/g, "<TS>")
    .replace(/\b[0-9a-f]{8,}\b/gi, "<HEX>")
    .replace(/\b\d+(?:\.\d+)?\s*(?:ms|sec|s)\b/gi, "<T>")
    .replace(/\s+/g, " ")
    .trim();
  return truncateUtf8Safe(clean, 120).trim();
}

function extractErrorInfoFromStep(step) {
  const empty = { signatures: [], isReadGuardDenial: false };
  if (!isToolResultOrErrorStep(step)) return empty;
  const exitCode = Number(step.exitCode ?? step.exit_code ?? 0);
  const parts = [];
  if (typeof step.error === "string" && step.error.trim()) parts.push(step.error);
  if (step.tool_result !== undefined) parts.push(extractStepText(step.tool_result));
  if (step.output !== undefined) parts.push(extractStepText(step.output));
  if (step.content !== undefined) parts.push(extractStepText(step.content));
  const combined = parts.filter(Boolean).join("\n").trim();
  if (!combined && !(Number.isFinite(exitCode) && exitCode > 0)) return empty;

  // Skip read-only source dumps / search listings unless an explicit tool error occurred
  if (
    !(Number.isFinite(exitCode) && exitCode > 0) &&
    READ_ONLY_TOOL_OUTPUT_RE.test(combined) &&
    !/^(?:Encountered error|tool call denied)/i.test(combined)
  ) {
    return empty;
  }

  const isReadGuardDenial = READ_GUARD_DENIAL_RE.test(combined) && !(Number.isFinite(exitCode) && exitCode > 0);
  const lines = combined
    .split(/\r?\n/)
    .map((l) => l.trim())
    .filter(Boolean);
  let primarySpecificSig = "";
  let genericExitSig = "";

  for (const line of lines) {
    if (PASSING_OR_SOURCE_LINE_RE.test(line)) continue;
    if (GENERIC_EXIT_FAIL_RE.test(line)) {
      if (!genericExitSig) genericExitSig = normalizeErrorSignature(line);
      continue;
    }
    if (SPECIFIC_ERROR_LINE_RE.test(line)) {
      const sig = normalizeErrorSignature(line);
      if (sig && sig.length >= 6) {
        primarySpecificSig = sig;
        break;
      }
    }
  }

  if (primarySpecificSig) {
    return { signatures: [primarySpecificSig], isReadGuardDenial };
  }
  if (genericExitSig) {
    return { signatures: [genericExitSig], isReadGuardDenial };
  }
  if (Number.isFinite(exitCode) && exitCode > 0) {
    const fallback = lines.find((l) => l.length >= 6 && !PASSING_OR_SOURCE_LINE_RE.test(l)) || `exit code ${exitCode}`;
    const sig = normalizeErrorSignature(fallback);
    if (sig) return { signatures: [sig], isReadGuardDenial };
  }
  return empty;
}

function inferSessionWorkspaces(steps) {
  const explicitCounts = new Map();
  const toolCwdCounts = new Map();
  const touchedPaths = [];
  const seenTouched = new Set();

  const bump = (map, raw, weight = 1) => {
    const key = normalizeWorkspaceKey(raw);
    if (!key) return;
    const prev = map.get(key) || { raw: path.resolve(raw.trim()), weight: 0 };
    prev.weight += weight;
    map.set(key, prev);
  };
  const addTouched = (raw) => {
    const key = normalizeWorkspaceKey(raw);
    if (!key || seenTouched.has(key)) return;
    seenTouched.add(key);
    touchedPaths.push(path.resolve(raw.trim()));
  };

  for (const step of steps) {
    if (!step || typeof step !== "object") continue;
    if (typeof step.cwd === "string" && step.cwd.trim()) bump(explicitCounts, step.cwd, 5);
    if (typeof step.workspace === "string" && step.workspace.trim()) bump(explicitCounts, step.workspace, 6);
    if (Array.isArray(step.workspacePaths)) {
      for (const wp of step.workspacePaths) {
        if (typeof wp === "string" && wp.trim()) bump(explicitCounts, wp, 6);
      }
    }
    const rawType = typeof step.type === "string" ? step.type.trim().toUpperCase() : "";
    if (rawType === "SYSTEM_MESSAGE" || rawType === "USER_INPUT") {
      const text = extractStepText(step.content ?? step.text);
      const snapMatch = text.match(/\[agy-dart startup snapshot\]\s*Workspace:\s*([^\r\n]+)/i);
      if (snapMatch && snapMatch[1]) bump(explicitCounts, snapMatch[1].trim(), 8);
      const cwdMatch = text.match(/Command Working Directory:\s*([^\r\n]+)/i);
      if (cwdMatch && cwdMatch[1]) bump(explicitCounts, cwdMatch[1].trim(), 7);
      const activeWsBlock = text.match(/Active Workspaces:\r?\n((?:\s*-\s+[^\r\n]+\r?\n?)+)/i);
      if (activeWsBlock && activeWsBlock[1]) {
        for (const line of activeWsBlock[1].split(/\r?\n/)) {
          const m = line.match(/^\s*-\s+(.+)$/);
          if (m && m[1]) bump(explicitCounts, m[1].trim(), 7);
        }
      }
    }
    for (const tc of extractToolCallsFromStep(step)) {
      const cwd = unquoteArgValue(tc.args?.cwd ?? "");
      if (cwd && path.isAbsolute(cwd)) {
        bump(toolCwdCounts, cwd, 4);
        addTouched(cwd);
      }
      for (const ep of extractEditedPathsFromToolCall(tc)) {
        if (path.isAbsolute(ep)) addTouched(ep);
      }
      const readPath = unquoteArgValue(
        tc.args?.Path ?? tc.args?.path ?? tc.args?.AbsolutePath ?? ""
      );
      if (readPath && path.isAbsolute(readPath)) addTouched(readPath);
    }
  }

  const rankMap = (m) => Array.from(m.entries()).sort((a, b) => b[1].weight - a[1].weight);
  const rankedExplicit = rankMap(explicitCounts);
  const rankedToolCwd = rankMap(toolCwdCounts);
  const primary =
    rankedExplicit[0]?.[1]?.raw ||
    rankedToolCwd[0]?.[1]?.raw ||
    (touchedPaths[0] ? path.dirname(touchedPaths[0]) : "");

  return {
    primary,
    explicitRaw: rankedExplicit.map(([, v]) => v.raw),
    toolCwdRaw: rankedToolCwd.map(([, v]) => v.raw),
    touchedPaths
  };
}

function findSafeTranscriptInConvDir(realRoot, convId) {
  if (!isSafeConversationId(convId)) return null;
  const convDir = path.join(realRoot, convId);
  let realConvDir;
  try {
    const lst = fs.lstatSync(convDir);
    if (lst.isSymbolicLink() || !lst.isDirectory()) return null;
    realConvDir = resolveCanonicalLocal(convDir);
    if (isUncPath(realConvDir) || !isStrictPathInside(realConvDir, realRoot)) return null;
  } catch {
    return null;
  }

  for (const segs of PREFERRED_TRANSCRIPT_SUBPATHS) {
    const cand = path.join(realConvDir, ...segs);
    try {
      const lst = fs.lstatSync(cand);
      if (lst.isSymbolicLink() || !lst.isFile() || lst.size === 0) continue;
      const realCand = resolveCanonicalLocal(cand);
      if (isUncPath(realCand) || !isStrictPathInside(realCand, realConvDir)) continue;
      const st = fs.statSync(realCand);
      if (!st.isFile() || st.size === 0) continue;
      return { path: realCand, mtimeMs: st.mtimeMs, size: st.size };
    } catch {}
  }
  return null;
}

function discoverRecentTranscripts(brainRoots, { windowStartMs, recent, deadlineMs, extraBuffer = 0 }) {
  const candidates = [];
  const seenConvIds = new Set();
  const mtimeSlackMs = 120_000;
  let budgetHit = false;

  for (const root of brainRoots) {
    if (Date.now() >= deadlineMs) {
      budgetHit = true;
      break;
    }
    let realRoot;
    try {
      const st = fs.statSync(root);
      if (!st.isDirectory()) continue;
      realRoot = resolveCanonicalLocal(root);
      if (isUncPath(realRoot)) continue;
    } catch {
      continue;
    }

    let dir = null;
    try {
      dir = fs.opendirSync(realRoot);
    } catch {
      continue;
    }
    try {
      let ent;
      while ((ent = dir.readSync()) !== null) {
        if (Date.now() >= deadlineMs) {
          budgetHit = true;
          break;
        }
        if (!ent.isDirectory() || ent.name.startsWith(".")) continue;
        const convId = ent.name;
        if (seenConvIds.has(convId)) continue;
        const found = findSafeTranscriptInConvDir(realRoot, convId);
        if (!found) continue;
        if (windowStartMs > 0 && found.mtimeMs < windowStartMs - mtimeSlackMs) continue;
        seenConvIds.add(convId);
        candidates.push({
          convId,
          filePath: found.path,
          mtimeMs: found.mtimeMs,
          size: found.size,
          root: realRoot
        });
      }
    } finally {
      try {
        dir.closeSync();
      } catch {}
    }
  }

  candidates.sort((a, b) => b.mtimeMs - a.mtimeMs || compareAscii(a.convId, b.convId));
  const limit = Math.max(1, recent + extraBuffer);
  return {
    candidates: candidates.slice(0, limit),
    totalDiscovered: candidates.length,
    budgetHit
  };
}

function readTranscriptStepsBounded(filePath, maxBytes = MAX_TRANSCRIPT_READ_BYTES) {
  let fd = null;
  try {
    const st = fs.statSync(filePath);
    if (!st.isFile() || st.size === 0) return { steps: [], truncated: false };
    if (st.size <= maxBytes) {
      return { steps: parseTranscriptLines(fs.readFileSync(filePath, "utf8")), truncated: false };
    }
    const start = st.size - maxBytes - 1;
    const buf = Buffer.allocUnsafe(maxBytes + 1);
    fd = fs.openSync(filePath, "r");
    const nRead = fs.readSync(fd, buf, 0, buf.length, start);
    let text = buf.subarray(0, nRead).toString("utf8");
    const nl = text.indexOf("\n");
    text = nl >= 0 ? text.slice(nl + 1) : "";
    return { steps: parseTranscriptLines(text), truncated: true };
  } catch {
    return { steps: [], truncated: false };
  } finally {
    if (fd !== null) {
      try {
        fs.closeSync(fd);
      } catch {}
    }
  }
}

function readSafetyAuditStateReadOnly({ safetyStatePath = null, cfg = null, homeDir = os.homedir(), windowStartMs = 0 } = {}) {
  const resolved =
    typeof safetyStatePath === "string" && safetyStatePath.trim()
      ? path.resolve(safetyStatePath.trim())
      : typeof cfg?.safetyStatePath === "string" && cfg.safetyStatePath.trim()
        ? path.resolve(cfg.safetyStatePath.trim())
        : path.join(homeDir, ".agy-dart", "safety-audit-state.json");

  try {
    const lst = fs.lstatSync(resolved);
    if (lst.isSymbolicLink() || !lst.isFile() || lst.size === 0 || lst.size > 4 * 1024 * 1024) {
      return { available: false };
    }
    const raw = fs.readFileSync(resolved, "utf8").replace(/^\uFEFF/, "");
    const parsed = JSON.parse(raw);
    if (!parsed || typeof parsed !== "object" || !parsed.buckets || typeof parsed.buckets !== "object") {
      return { available: false };
    }
    const minMinute = windowStartMs > 0 ? Math.floor(windowStartMs / 60_000) : 0;
    let precheckCalls = 0;
    let heavyCalls = 0;
    let rateLimit429Count = 0;
    let fallbackEscalations = 0;
    const reasonsMap = new Map();

    for (const [k, b] of Object.entries(parsed.buckets)) {
      const minute = Number(k);
      if (!Number.isFinite(minute) || minute < minMinute || !b || typeof b !== "object") continue;
      precheckCalls += Number(b.precheckCalls) || 0;
      heavyCalls += Number(b.heavyCalls) || 0;
      rateLimit429Count += Number(b.rateLimit429Count) || 0;
      fallbackEscalations += Number(b.fallbackEscalationCount) || 0;
      if (b.reasons && typeof b.reasons === "object") {
        for (const [rk, rv] of Object.entries(b.reasons)) {
          const cnt = Number(rv) || 0;
          if (cnt > 0) reasonsMap.set(rk, (reasonsMap.get(rk) || 0) + cnt);
        }
      }
    }

    const topReasons = Array.from(reasonsMap.entries())
      .sort((a, b) => b[1] - a[1] || compareAscii(a[0], b[0]))
      .slice(0, 4)
      .map(([reason, count]) => ({
        reason: redactAndFlatten(reason, 64),
        count
      }));

    return {
      available: true,
      precheckCalls,
      heavyCalls,
      rateLimit429Count,
      fallbackEscalations,
      topReasons
    };
  } catch {
    return { available: false };
  }
}

function readWorkspacePitfallAnchors({ workspace = "", cfg = null, homeDir = os.homedir(), memoryDir = null } = {}) {
  if (!workspace) return [];
  const root = resolveMemoryRoot(workspace, cfg, {
    homeDir,
    ...(memoryDir ? { memoryDir } : {})
  });
  if (!root) return [];
  const pitfallsPath = path.join(root.topicsDir, "pitfalls.md");
  const state = readMemoryFileState(pitfallsPath);
  if (!state.exists || state.invalid || !state.body) return [];

  const anchors = [];
  const lines = state.body.split("\n");
  for (const line of lines) {
    const t = line.trim();
    if (t.startsWith("### ")) {
      const clean = redactAndFlatten(t.slice(4), 100);
      if (clean) anchors.push(clean);
    }
  }
  return anchors.slice(-4).reverse();
}

function collectWorkspaceAblationCandidates(
  resolvedWorkspace,
  userCorrections,
  hotFiles,
  windowDays,
  sessionsMatched = 0,
  deadlineMs = Infinity
) {
  if (!resolvedWorkspace || Date.now() >= deadlineMs) return [];
  try {
    if (!fs.existsSync(resolvedWorkspace) || !fs.statSync(resolvedWorkspace).isDirectory()) return [];
    const harness = auditHarness({ workspace: resolvedWorkspace, workspaceOnly: true });
    if (!harness?.ok) return [];

    const out = [];
    const seenKeys = new Set();
    const seenTargets = new Set();
    const frictionBlob = [
      ...(Array.isArray(userCorrections) ? userCorrections : []),
      ...(Array.isArray(hotFiles) ? hotFiles.map((h) => h.path || "") : [])
    ]
      .join(" ")
      .toLowerCase();

    for (const f of harness.findings || []) {
      if (out.length >= MAX_ABLATION_CANDIDATES) break;
      const flatTarget = redactAndFlatten(f.target, 80);
      const key = `${flatTarget}:${f.code}`;
      if (seenKeys.has(key)) continue;
      seenKeys.add(key);
      seenTargets.add(flatTarget);
      out.push({
        target: flatTarget,
        signal: redactAndFlatten(`${f.code} (${f.metric})`, 110),
        action: redactAndFlatten(f.recommendation, 120)
      });
    }

    // Only emit zero-correction low-friction heuristics when enough sessions were observed in the window.
    if (sessionsMatched >= 3) {
      for (const sf of harness.scannedFiles || []) {
        if (out.length >= MAX_ABLATION_CANDIDATES) break;
        if (sf.kind !== "rule" && sf.kind !== "skill") continue;
        const minTok = sf.kind === "rule" ? 500 : 1000;
        if ((sf.tokens || 0) < minTok) continue;
        const flatTarget = redactAndFlatten(sf.path, 80);
        if (seenTargets.has(flatTarget)) continue;
        const stem = path.basename(sf.path, path.extname(sf.path)).toLowerCase();
        const parentStem = path.basename(path.dirname(sf.path)).toLowerCase();
        const touched =
          (stem && stem !== "agents" && stem !== "skill" && frictionBlob.includes(stem)) ||
          (parentStem && parentStem !== "rules" && parentStem !== "skills" && frictionBlob.includes(parentStem));
        if (!touched) {
          seenTargets.add(flatTarget);
          out.push({
            target: flatTarget,
            signal: redactAndFlatten(`~${sf.tokens} tok ${sf.kind}, 0 related corrections across ${sessionsMatched} session(s) in ${windowDays}d`, 110),
            action: "Candidate for ablation slimming; test removing stale rules against evals."
          });
        }
      }
    }
    return out;
  } catch {
    return [];
  }
}

function enforceRetroReportBudget(report, maxBytes = MAX_SUMMARY_BYTES) {
  const fits = (obj) => Buffer.byteLength(JSON.stringify(obj), "utf8") <= maxBytes;
  if (fits(report)) return report;

  const trimmed = structuredClone(report);
  const trimLists = [
    () => trimmed.ablation_candidates,
    () => trimmed.skill_candidates,
    () => trimmed.rule_candidates_hint,
    () => trimmed.friction_signals.user_corrections,
    () => trimmed.friction_signals.recurring_errors,
    () => trimmed.friction_signals.hot_files,
    () => trimmed.friction_signals.memory_pitfalls,
    () => trimmed.overview.project_areas,
    () => trimmed.overview.models,
    () => trimmed.working_well
  ];

  for (const minRemaining of [1, 0]) {
    for (let round = 0; round < 32 && !fits(trimmed); round++) {
      let changed = false;
      for (const getter of trimLists) {
        const arr = getter();
        if (Array.isArray(arr) && arr.length > minRemaining) {
          arr.pop();
          changed = true;
          if (fits(trimmed)) break;
        }
      }
      if (!changed) break;
    }
    if (fits(trimmed)) break;
  }
  trimmed.overview.summaryCapped = true;
  return trimmed;
}

/**
 * Stage A cross-session friction & efficiency audit (read-only, 0 LLM tokens, <=3s, <=6 KB JSON).
 */
export function auditRetro({
  days = DEFAULT_DAYS,
  recent = DEFAULT_RECENT,
  workspace = "",
  brainRoots = null,
  memoryDir = null,
  safetyStatePath = null,
  cfg = null,
  homeDir = os.homedir(),
  nowMs = Date.now(),
  maxBudgetMs = DEFAULT_MAX_BUDGET_MS
} = {}) {
  const startMs = Date.now();
  const safeDays = Number.isFinite(Number(days)) && Number(days) >= 1 ? Math.min(365, Math.floor(Number(days))) : DEFAULT_DAYS;
  const safeRecent = Number.isFinite(Number(recent)) && Number(recent) >= 1 ? Math.min(200, Math.floor(Number(recent))) : DEFAULT_RECENT;
  const safeBudgetMs =
    Number.isFinite(Number(maxBudgetMs)) && Number(maxBudgetMs) >= 100
      ? Math.min(10_000, Math.floor(Number(maxBudgetMs)))
      : DEFAULT_MAX_BUDGET_MS;
  const deadlineMs = startMs + safeBudgetMs;
  const windowStartMs = nowMs - safeDays * 86_400_000;
  const effectiveCfg = cfg || getEffectiveConfig();

  const resolvedWorkspace = typeof workspace === "string" && workspace.trim() ? path.resolve(workspace.trim()) : "";
  const workspaceFilterKey = resolvedWorkspace ? normalizeWorkspaceKey(resolvedWorkspace) : "";

  const roots =
    Array.isArray(brainRoots) && brainRoots.length > 0
      ? brainRoots.map((r) => path.resolve(r))
      : getAntigravityBrainRoots();

  const discovery = discoverRecentTranscripts(roots, {
    windowStartMs,
    recent: safeRecent,
    deadlineMs,
    extraBuffer: workspaceFilterKey ? safeRecent : 0
  });

  const projectAreaCounts = new Map();
  const modelStats = new Map();
  const hotFileMap = new Map(); // normPath -> { path, edits, failCycles, sessions: Set }
  const errorMap = new Map(); // sig -> { signature, count, sessions: Set }
  const bustTotals = new Map();
  const userCorrections = [];
  const seenCorrectionKeys = new Set();
  const cleanWorkflowMap = new Map(); // workflowSig -> { workflow, sessions, totalTools, passedSessions, sampleGoal }

  let sessionsScanned = 0;
  let sessionsMatched = 0;
  let subagentSessions = 0;
  let hitRateSum = 0;
  let hitRateSessions = 0;
  let highContextSessions = 0;
  let lowCacheHitSessions = 0;
  let highCacheHitSessions = 0;
  let highCacheHitSum = 0;
  let cleanConvergeSessions = 0;
  let batchToolSessions = 0;
  let totalBatchToolCalls = 0;
  let earliestMs = null;
  let latestMs = null;
  let budgetTruncated = discovery.budgetHit;

  for (const cand of discovery.candidates) {
    if (sessionsMatched >= safeRecent) break;
    if (Date.now() >= deadlineMs) {
      budgetTruncated = true;
      break;
    }

    const { steps } = readTranscriptStepsBounded(cand.filePath);
    if (steps.length === 0) continue;
    sessionsScanned += 1;

    const wsInfo = inferSessionWorkspaces(steps);
    const areaLabel = shortWorkspaceLabel(wsInfo.primary || "(unknown)");
    projectAreaCounts.set(areaLabel, (projectAreaCounts.get(areaLabel) || 0) + 1);

    if (workspaceFilterKey) {
      const matchesWs =
        wsInfo.explicitRaw.some((p) => isPathInsideOrEqual(p, resolvedWorkspace)) ||
        wsInfo.toolCwdRaw.some((p) => isPathInsideOrEqual(p, resolvedWorkspace)) ||
        wsInfo.touchedPaths.some((p) => isPathInsideOrEqual(p, resolvedWorkspace));
      if (!matchesWs) continue;
    }

    sessionsMatched += 1;

    // Identify pure subagent sessions (no human USER_INPUT + sender wrapper)
    let hasHumanUserInput = false;
    let hasSubagentSender = false;
    let sessionBatchCalls = 0;
    let sessionFailedChecks = 0;
    let sessionCorrectionCount = 0;
    let sessionToolCalls = 0;
    let sessionSawPass = false;
    let sessionFirstGoal = "";
    const sessionToolChain = [];
    const seenSessionTools = new Set();
    let recentEditedInSession = new Set();
    const sessionFileEdits = new Map(); // normPath -> edit count
    const sessionFileFails = new Map(); // normPath -> fail count
    const sessionErrors = new Set();

    const workspaceHint = resolvedWorkspace || wsInfo.primary || "";

    for (const step of steps) {
      if (!step || typeof step !== "object") continue;
      const ts = parseTimeMs(step.created_at ?? step.timestamp ?? step.ts) ?? cand.mtimeMs;
      if (ts > 0) {
        if (earliestMs === null || ts < earliestMs) earliestMs = ts;
        if (latestMs === null || ts > latestMs) latestMs = ts;
      }

      const rawType = typeof step.type === "string" ? step.type.trim().toUpperCase() : "";
      if (rawType === "SYSTEM_MESSAGE") {
        const stxt = extractStepText(step.content ?? step.text);
        if (/\[Message\][^\n]*\bsender=/i.test(stxt)) hasSubagentSender = true;
      }

      // 1. Authentic USER_INPUT only -> correction extraction
      const userText = extractAuthenticUserInput(step);
      if (userText) {
        hasHumanUserInput = true;
        if (!sessionFirstGoal) {
          const goalCand = redactAndFlatten(userText, 80);
          if (goalCand && !BARE_SLASH_CMD_RE.test(goalCand) && !CONTROL_COMMAND_RE.test(goalCand)) {
            sessionFirstGoal = goalCand;
          }
        }
        const snippet = extractCorrectionSnippet(userText);
        if (snippet) {
          sessionCorrectionCount += 1;
          if (userCorrections.length < MAX_CORRECTIONS) {
            const dedupKey = snippet.toLowerCase();
            if (!seenCorrectionKeys.has(dedupKey)) {
              seenCorrectionKeys.add(dedupKey);
              userCorrections.push(snippet);
            }
          }
        }
      }

      // 2. Tool calls -> edit tracking + batch tool usage
      for (const tc of extractToolCallsFromStep(step)) {
        sessionToolCalls += 1;
        if (tc.bare && !seenSessionTools.has(tc.bare) && sessionToolChain.length < 6) {
          seenSessionTools.add(tc.bare);
          sessionToolChain.push(tc.bare);
        }
        if (BATCH_TOOL_NAMES.has(tc.bare)) {
          sessionBatchCalls += 1;
        }
        const edited = extractEditedPathsFromToolCall(tc);
        for (const rawPath of edited) {
          const norm = normalizeDisplayPath(rawPath, workspaceHint);
          if (!norm) continue;
          sessionFileEdits.set(norm, (sessionFileEdits.get(norm) || 0) + 1);
          recentEditedInSession.add(norm);
        }
      }

      // 3. Tool results / check failures -> recurring errors + hot file attribution
      const errInfo = extractErrorInfoFromStep(step);
      if (errInfo.signatures.length > 0) {
        for (const sig of errInfo.signatures) {
          sessionErrors.add(sig);
          const rec = errorMap.get(sig) || { signature: sig, count: 0, sessions: new Set() };
          rec.count += 1;
          rec.sessions.add(cand.convId);
          errorMap.set(sig, rec);
        }
        // Read-guard nudges are not code-edit failures; do not blame previously edited hot files
        if (!errInfo.isReadGuardDenial) {
          sessionFailedChecks += 1;
          for (const f of recentEditedInSession) {
            sessionFileFails.set(f, (sessionFileFails.get(f) || 0) + 1);
          }
        }
      } else if (isToolResultOrErrorStep(step)) {
        const resText = extractStepText(step.tool_result ?? step.output ?? step.content);
        if (/\b(?:PASS|passed|0 failed|exit(?:ed with)? code 0)\b/i.test(resText)) {
          recentEditedInSession.clear();
          sessionSawPass = true;
        }
      }
    }

    if (!hasHumanUserInput && hasSubagentSender) {
      subagentSessions += 1;
    }

    // Reuse cache-analyzer for cache hit rate, model, context peak, busts, and loopWatch
    const diag = analyzeTranscriptCache(steps, { nowMs, conversationId: cand.convId });
    const modelName = redactAndFlatten(diag.currentModel || "unknown", 48) || "unknown";
    const mStat = modelStats.get(modelName) || { model: modelName, sessions: 0, turns: 0 };
    mStat.sessions += 1;
    mStat.turns += diag.turnsWithUsage || 0;
    modelStats.set(modelName, mStat);

    if (diag.cacheableTurns >= 1) {
      hitRateSum += diag.weightedHitRate;
      hitRateSessions += 1;
      if (diag.cacheableTurns >= 2 && diag.weightedHitRate < 0.5) {
        lowCacheHitSessions += 1;
      }
      if (diag.cacheableTurns >= 2 && diag.weightedHitRate >= 0.85) {
        highCacheHitSessions += 1;
        highCacheHitSum += diag.weightedHitRate;
      }
    }
    if ((diag.peakContextTokens || 0) > HIGH_CONTEXT_THRESHOLD) {
      highContextSessions += 1;
    }

    for (const [cause, cnt] of Object.entries(diag.bustsByCause || {})) {
      if (cnt > 0) bustTotals.set(cause, (bustTotals.get(cause) || 0) + cnt);
    }

    // Fold oscillating files from cache-analyzer into hot files
    for (const oscLabel of diag.loopWatch?.oscillatingFiles || []) {
      const norm = normalizeDisplayPath(oscLabel, workspaceHint);
      if (!norm) continue;
      if (!sessionFileFails.has(norm)) {
        sessionFileFails.set(norm, 1);
      }
      if (!sessionFileEdits.has(norm)) {
        sessionFileEdits.set(norm, 2);
      }
    }

    for (const [norm, fails] of sessionFileFails.entries()) {
      const edits = sessionFileEdits.get(norm) || 1;
      const rec = hotFileMap.get(norm) || { path: norm, edits: 0, failCycles: 0, sessions: new Set() };
      rec.edits += edits;
      rec.failCycles += fails;
      rec.sessions.add(cand.convId);
      hotFileMap.set(norm, rec);
    }

    if ((diag.turnsWithUsage || 0) >= 2 && (diag.loopWatch?.editFailOscillations || 0) === 0 && sessionFailedChecks === 0) {
      cleanConvergeSessions += 1;
    }
    if (
      hasHumanUserInput &&
      sessionCorrectionCount === 0 &&
      sessionFailedChecks === 0 &&
      (diag.loopWatch?.editFailOscillations || 0) === 0 &&
      sessionToolCalls >= 3 &&
      sessionToolChain.length >= 2
    ) {
      const wfSig = sessionToolChain.join(" -> ");
      const wfRec = cleanWorkflowMap.get(wfSig) || {
        workflow: wfSig,
        sessions: 0,
        totalTools: 0,
        passedSessions: 0,
        sampleGoal: ""
      };
      wfRec.sessions += 1;
      wfRec.totalTools += sessionToolCalls;
      if (sessionSawPass) wfRec.passedSessions += 1;
      if (!wfRec.sampleGoal && sessionFirstGoal) wfRec.sampleGoal = sessionFirstGoal;
      cleanWorkflowMap.set(wfSig, wfRec);
    }
    if (sessionBatchCalls >= 2) {
      batchToolSessions += 1;
      totalBatchToolCalls += sessionBatchCalls;
    }
  }

  const hot_files = Array.from(hotFileMap.values())
    .sort((a, b) => b.failCycles - a.failCycles || b.sessions.size - a.sessions.size || b.edits - a.edits || compareAscii(a.path, b.path))
    .slice(0, MAX_HOT_FILES)
    .map((r) => ({
      path: r.path,
      failCycles: r.failCycles,
      edits: r.edits,
      sessions: r.sessions.size
    }));

  const recurring_errors = Array.from(errorMap.values())
    .sort((a, b) => b.count - a.count || b.sessions.size - a.sessions.size || compareAscii(a.signature, b.signature))
    .slice(0, MAX_RECURRING_ERRORS)
    .map((r) => ({
      signature: r.signature,
      count: r.count,
      sessions: r.sessions.size
    }));

  const topCacheBustCauses = Array.from(bustTotals.entries())
    .sort((a, b) => b[1] - a[1] || compareAscii(a[0], b[0]))
    .slice(0, 5)
    .map(([cause, count]) => ({ cause, count }));

  const safetyMonitor = readSafetyAuditStateReadOnly({
    safetyStatePath,
    cfg: effectiveCfg,
    homeDir,
    windowStartMs
  });

  const memory_pitfalls = readWorkspacePitfallAnchors({
    workspace: resolvedWorkspace,
    cfg: effectiveCfg,
    homeDir,
    memoryDir
  });

  const project_areas = Array.from(projectAreaCounts.entries())
    .sort((a, b) => b[1] - a[1] || compareAscii(a[0], b[0]))
    .slice(0, 6)
    .map(([area, count]) => ({
      area,
      sessions: count,
      pct: sessionsScanned > 0 ? roundNum((count / sessionsScanned) * 100, 1) : 0
    }));

  const models = Array.from(modelStats.values())
    .sort((a, b) => b.sessions - a.sessions || b.turns - a.turns || compareAscii(a.model, b.model))
    .slice(0, 6);

  const working_well = [];
  if (highCacheHitSessions > 0) {
    working_well.push({
      pattern: "high_kv_cache_efficiency",
      sessions: highCacheHitSessions,
      detail: `${highCacheHitSessions}/${sessionsMatched} session(s) sustained >=85% KV-cache hit rate (avg ${roundNum((highCacheHitSum / highCacheHitSessions) * 100, 1)}%).`
    });
  }
  if (batchToolSessions > 0) {
    working_well.push({
      pattern: "batched_tool_execution",
      sessions: batchToolSessions,
      detail: `${batchToolSessions}/${sessionsMatched} session(s) leveraged batch tools (${totalBatchToolCalls} calls) to cut round-trips.`
    });
  }
  if (cleanConvergeSessions > 0) {
    working_well.push({
      pattern: "low_retry_convergence",
      sessions: cleanConvergeSessions,
      detail: `${cleanConvergeSessions}/${sessionsMatched} session(s) converged with zero edit-fail oscillations.`
    });
  }

  const rule_candidates_hint = [];
  for (const hf of hot_files.slice(0, 2)) {
    rule_candidates_hint.push({
      source: "hot_file",
      signal: `${hf.path} (${hf.failCycles} fail cycles across ${hf.sessions} session(s))`,
      focus: `Document invariants & required verification before editing ${hf.path}.`
    });
  }
  for (const uc of userCorrections.slice(0, 2)) {
    rule_candidates_hint.push({
      source: "user_correction",
      signal: uc,
      focus: "Encode explicit preference/guardrail in AGENTS.md to prevent repeated user interruption."
    });
  }
  for (const re of recurring_errors.slice(0, 2)) {
    rule_candidates_hint.push({
      source: "recurring_error",
      signal: `${re.signature} (x${re.count})`,
      focus: "Add pre-check or troubleshooting anchor for this recurring failure signature."
    });
  }

  const skill_candidates = Array.from(cleanWorkflowMap.values())
    .sort(
      (a, b) =>
        b.sessions - a.sessions ||
        b.passedSessions - a.passedSessions ||
        b.totalTools - a.totalTools ||
        compareAscii(a.workflow, b.workflow)
    )
    .slice(0, MAX_SKILL_CANDIDATES)
    .map((w) => ({
      workflow: redactAndFlatten(w.workflow, 96),
      sessions: w.sessions,
      avgTools: roundNum(w.totalTools / Math.max(1, w.sessions), 1),
      passedSessions: w.passedSessions,
      sampleGoal: redactAndFlatten(w.sampleGoal || "", 80)
    }));

  const ablation_candidates = collectWorkspaceAblationCandidates(
    resolvedWorkspace,
    userCorrections,
    hot_files,
    safeDays,
    sessionsMatched,
    deadlineMs
  );

  const avgCacheHitRate = hitRateSessions > 0 ? roundNum(hitRateSum / hitRateSessions, 4) : 0;
  const highContextPct = sessionsMatched > 0 ? roundNum((highContextSessions / sessionsMatched) * 100, 1) : 0;

  const rawReport = stableSortObject({
    ok: true,
    overview: {
      windowDays: safeDays,
      recentLimit: safeRecent,
      workspaceFilter: resolvedWorkspace ? shortWorkspaceLabel(resolvedWorkspace) : null,
      sessionsDiscovered: discovery.totalDiscovered,
      sessionsScanned,
      sessionsMatched,
      subagentSessions,
      timeRange: {
        from: earliestMs ? new Date(earliestMs).toISOString().slice(0, 10) : new Date(windowStartMs).toISOString().slice(0, 10),
        to: latestMs ? new Date(latestMs).toISOString().slice(0, 10) : new Date(nowMs).toISOString().slice(0, 10)
      },
      project_areas,
      models,
      avgCacheHitRate,
      highContextSessions,
      highContextPct,
      elapsedMs: Date.now() - startMs,
      budgetTruncated,
      summaryCapped: false
    },
    friction_signals: {
      hot_files,
      user_corrections: userCorrections,
      recurring_errors,
      safety_and_cache_drags: {
        lowCacheHitSessions,
        topCacheBustCauses,
        safetyMonitor
      },
      memory_pitfalls
    },
    working_well: working_well.slice(0, 3),
    rule_candidates_hint: rule_candidates_hint.slice(0, 6),
    ablation_candidates,
    skill_candidates
  });

  return enforceRetroReportBudget(rawReport, MAX_SUMMARY_BYTES);
}

export function formatRetroMarkdown(report) {
  if (!report || !report.ok) {
    return `Retro audit failed: ${report?.reason || "unknown_error"}`;
  }
  const ov = report.overview;
  const fr = report.friction_signals;
  const hitPct = `${roundNum((ov.avgCacheHitRate || 0) * 100, 1)}%`;

  const promptSkeleton = [
    "## Stage B Synthesis Prompt (Paste into Main Session)",
    "",
    "Based ONLY on the hard facts above, produce a concise 4-section retrospective:",
    "1. **What's Working** — highlight proven habits to keep.",
    "2. **Friction Analysis** — diagnose root causes behind hot files, corrections, and recurring errors.",
    "3. **Rule Diff (`AGENTS.md` / `/learn`)** — <=5 rules to ADD for repeated friction + stale/over-scaffolded rules to PRUNE via ablation.",
    "4. **Skill Distillation & Quick Wins** — turn proven zero-correction workflows into concise Skills + 2-3 immediate config tweaks."
  ].join("\n");

  const headerLines = [
    `# agy-dart Cross-Session Retro Audit (${ov.timeRange.from} .. ${ov.timeRange.to})`,
    "",
    `- **Sessions**: ${ov.sessionsMatched} matched (${ov.sessionsScanned} scanned, ${ov.subagentSessions} subagent) | **Window**: ${ov.windowDays}d`,
    `- **Cache Hit Avg**: ${hitPct} | **High Context (>130k)**: ${ov.highContextSessions} (${ov.highContextPct}%) | **Elapsed**: ${ov.elapsedMs}ms`,
    ...(ov.workspaceFilter ? [`- **Workspace Filter**: \`${ov.workspaceFilter}\``] : [])
  ];

  if (ov.project_areas?.length > 0) {
    headerLines.push(
      `- **Project Areas**: ${ov.project_areas.map((p) => `${p.area} (${p.sessions}, ${p.pct}%)`).join("; ")}`
    );
  }
  if (ov.models?.length > 0) {
    headerLines.push(
      `- **Models**: ${ov.models.map((m) => `${m.model} (${m.sessions}s/${m.turns}t)`).join("; ")}`
    );
  }

  const bodyLines = [];
  bodyLines.push("", "## Working Well");
  if (!report.working_well?.length) {
    bodyLines.push("- No benchmark efficiency patterns observed yet.");
  } else {
    for (const w of report.working_well) bodyLines.push(`- **${w.pattern}**: ${w.detail}`);
  }

  bodyLines.push("", "## Friction Signals");
  if (fr.hot_files?.length) {
    bodyLines.push("### Hot Files (Edit -> Fail Churn)");
    for (const f of fr.hot_files) {
      bodyLines.push(`- \`${f.path}\` — ${f.failCycles} fail cycle(s), ${f.edits} edit(s), ${f.sessions} session(s)`);
    }
  }
  if (fr.user_corrections?.length) {
    bodyLines.push("### User Corrections (USER_INPUT Only)");
    for (const c of fr.user_corrections) bodyLines.push(`- ${c}`);
  }
  if (fr.recurring_errors?.length) {
    bodyLines.push("### Recurring Errors");
    for (const e of fr.recurring_errors) {
      bodyLines.push(`- \`${e.signature}\` — x${e.count} (${e.sessions} session(s))`);
    }
  }
  const drags = fr.safety_and_cache_drags || {};
  const bustNote = drags.topCacheBustCauses?.length
    ? drags.topCacheBustCauses.map((b) => `${b.cause}=${b.count}`).join(", ")
    : "none";
  const sm = drags.safetyMonitor || {};
  const safetyNote = sm.available
    ? `prechecks=${sm.precheckCalls}, heavy=${sm.heavyCalls}, 429=${sm.rateLimit429Count}`
    : "state unavailable";
  bodyLines.push(
    "### Cache & Safety Drags",
    `- Low cache hit (<50%): ${drags.lowCacheHitSessions || 0} session(s) | Bust causes: ${bustNote}`,
    `- Safety Monitor: ${safetyNote}`
  );
  if (fr.memory_pitfalls?.length) {
    bodyLines.push("### Memory Pitfall Anchors");
    for (const p of fr.memory_pitfalls) bodyLines.push(`- ${p}`);
  }

  if (report.rule_candidates_hint?.length) {
    bodyLines.push("", "## Rule Candidate Seeds");
    for (const r of report.rule_candidates_hint) {
      bodyLines.push(`- [${r.source}] ${r.signal} -> ${r.focus}`);
    }
  }
  if (report.ablation_candidates?.length) {
    bodyLines.push("", "## Ablation Candidates (Prune Stale / Over-Scaffolded Rules)");
    for (const a of report.ablation_candidates) {
      bodyLines.push(`- \`${a.target}\` — ${a.signal} -> ${a.action}`);
    }
  }
  if (report.skill_candidates?.length) {
    bodyLines.push("", "## Proven Workflows (Skill Distillation Candidates)");
    for (const sk of report.skill_candidates) {
      const goalNote = sk.sampleGoal ? ` | sample: "${sk.sampleGoal}"` : "";
      bodyLines.push(`- \`${sk.workflow}\` (${sk.sessions} clean session(s), avg ${sk.avgTools} tools${goalNote})`);
    }
  }

  const fixedTail = `\n\n${promptSkeleton}`;
  const headText = headerLines.join("\n");
  const fullBody = `\n${bodyLines.join("\n")}`;
  const fullCombined = `${headText}${fullBody}${fixedTail}`;
  if (Buffer.byteLength(fullCombined, "utf8") <= MAX_SUMMARY_BYTES) {
    return fullCombined;
  }

  // Trim whole lines from bodyLines so Markdown inline code/headings stay intact and Stage B prompt is preserved.
  const trimNote = "\n- ...(trimmed)";
  const fixedBytes = Buffer.byteLength(headText, "utf8") + Buffer.byteLength(fixedTail, "utf8");
  const budgetForBody = MAX_SUMMARY_BYTES - fixedBytes - Buffer.byteLength(trimNote, "utf8");
  const kept = [];
  let usedBytes = 0;
  for (const line of bodyLines) {
    const piece = `\n${line}`;
    const b = Buffer.byteLength(piece, "utf8");
    if (usedBytes + b > budgetForBody) break;
    kept.push(line);
    usedBytes += b;
  }
  const trimmedBody = kept.length > 0 ? `\n${kept.join("\n")}${trimNote}` : trimNote;
  const combined = `${headText}${trimmedBody}${fixedTail}`;
  return Buffer.byteLength(combined, "utf8") <= MAX_SUMMARY_BYTES
    ? combined
    : truncateUtf8Safe(combined, MAX_SUMMARY_BYTES);
}

function escapeHtml(raw) {
  return String(raw ?? "")
    .replace(/&/g, "&amp;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;")
    .replace(/"/g, "&quot;")
    .replace(/'/g, "&#39;");
}

/**
 * Render a zero-external-link, single-file offline HTML retrospective report card.
 * Strictly complies with open-source font policy: `'Source Han Sans CN', sans-serif` only.
 */
export function renderRetroHtml(report) {
  const ov = report?.overview || {};
  const fr = report?.friction_signals || {};
  const drags = fr.safety_and_cache_drags || {};
  const sm = drags.safetyMonitor || {};
  const hitPct = `${roundNum((ov.avgCacheHitRate || 0) * 100, 1)}%`;

  const renderList = (items, emptyText, renderItem) => {
    if (!Array.isArray(items) || items.length === 0) {
      return `<p class="muted">${escapeHtml(emptyText)}</p>`;
    }
    return `<ul>${items.map((it) => `<li>${renderItem(it)}</li>`).join("")}</ul>`;
  };

  return `<!DOCTYPE html>
<html lang="zh-CN">
<head>
<meta charset="utf-8" />
<meta name="viewport" content="width=device-width, initial-scale=1" />
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'; img-src data:;">
<title>agy-dart 跨会话复盘报告 (${escapeHtml(ov.timeRange?.from || "")} .. ${escapeHtml(ov.timeRange?.to || "")})</title>
<style>
  :root {
    --bg: #0f172a;
    --card: #1e293b;
    --border: #334155;
    --text: #f1f5f9;
    --muted: #94a3b8;
    --accent: #38bdf8;
    --ok: #34d399;
    --warn: #fbbf24;
    --bad: #f87171;
  }
  * { box-sizing: border-box; }
  body {
    margin: 0;
    padding: 24px;
    background: var(--bg);
    color: var(--text);
    font-family: 'Source Han Sans CN', sans-serif;
    font-variant-numeric: lining-nums tabular-nums;
    font-synthesis-weight: none;
    line-height: 1.55;
  }
  .wrap { max-width: 960px; margin: 0 auto; }
  h1 { margin: 0 0 6px; font-size: 22px; font-weight: 700; }
  h2 { margin: 0 0 10px; font-size: 16px; font-weight: 700; color: var(--accent); }
  .sub { color: var(--muted); font-size: 13px; margin-bottom: 18px; }
  .grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(180px, 1fr)); gap: 12px; margin-bottom: 18px; }
  .kpi { background: var(--card); border: 1px solid var(--border); border-radius: 10px; padding: 14px; }
  .kpi-label { font-size: 12px; color: var(--muted); }
  .kpi-val { font-size: 22px; font-weight: 700; margin-top: 4px; }
  .card { background: var(--card); border: 1px solid var(--border); border-radius: 10px; padding: 16px; margin-bottom: 14px; }
  table { width: 100%; border-collapse: collapse; font-size: 13px; }
  th, td { text-align: left; padding: 8px 10px; border-bottom: 1px solid var(--border); }
  th { color: var(--muted); font-weight: 500; }
  ul { margin: 0; padding-left: 18px; font-size: 13px; }
  li { margin-bottom: 6px; }
  code { background: #0b1220; padding: 2px 6px; border-radius: 4px; font-family: 'Source Han Sans CN', sans-serif; font-size: 12px; }
  .muted { color: var(--muted); font-size: 13px; margin: 0; }
  .ok { color: var(--ok); }
  .warn { color: var(--warn); }
  .bad { color: var(--bad); }
</style>
</head>
<body>
<div class="wrap">
  <h1>agy-dart 跨会话摩擦复盘报告</h1>
  <div class="sub">区间：${escapeHtml(ov.timeRange?.from || "-")} ~ ${escapeHtml(ov.timeRange?.to || "-")} · 近 ${escapeHtml(ov.windowDays)} 天 · 本地只读零外链生成</div>

  <div class="grid">
    <div class="kpi"><div class="kpi-label">匹配会话 / 已扫描</div><div class="kpi-val">${escapeHtml(ov.sessionsMatched ?? 0)} / ${escapeHtml(ov.sessionsScanned ?? 0)}</div></div>
    <div class="kpi"><div class="kpi-label">平均缓存命中率</div><div class="kpi-val ok">${escapeHtml(hitPct)}</div></div>
    <div class="kpi"><div class="kpi-label">高上下文 (&gt;130k)</div><div class="kpi-val warn">${escapeHtml(ov.highContextSessions ?? 0)} (${escapeHtml(ov.highContextPct ?? 0)}%)</div></div>
    <div class="kpi"><div class="kpi-label">低命中会话 (&lt;50%)</div><div class="kpi-val bad">${escapeHtml(drags.lowCacheHitSessions ?? 0)}</div></div>
  </div>

  <div class="card">
    <h2>1. 标杆高效模式 (Working Well)</h2>
    ${renderList(report?.working_well, "暂无显著标杆会话样本。", (w) => `<strong>${escapeHtml(w.pattern)}</strong>：${escapeHtml(w.detail)}`)}
  </div>

  <div class="card">
    <h2>2. 热点震荡文件 (Hot Files)</h2>
    ${
      fr.hot_files?.length
        ? `<table><thead><tr><th>文件路径</th><th>失败轮次</th><th>编辑次数</th><th>涉及会话</th></tr></thead><tbody>${fr.hot_files
            .map(
              (f) =>
                `<tr><td><code>${escapeHtml(f.path)}</code></td><td>${escapeHtml(f.failCycles)}</td><td>${escapeHtml(f.edits)}</td><td>${escapeHtml(f.sessions)}</td></tr>`
            )
            .join("")}</tbody></table>`
        : '<p class="muted">未检测到跨会话重复编辑失败热点。</p>'
    }
  </div>

  <div class="card">
    <h2>3. 用户纠偏信号 (仅 USER_INPUT 脱敏短句)</h2>
    ${renderList(fr.user_corrections, "窗口内未检测到显著纠偏/打断短句。", (c) => escapeHtml(c))}
  </div>

  <div class="card">
    <h2>4. 高频报错签名与缓存/安检拖累</h2>
    ${renderList(fr.recurring_errors, "未检测到重复失败签名。", (e) => `<code>${escapeHtml(e.signature)}</code> — ${escapeHtml(e.count)} 次（${escapeHtml(e.sessions)} 会话）`)}
    <p class="muted" style="margin-top:10px;">Safety Monitor：${
      sm.available
        ? `预检 ${escapeHtml(sm.precheckCalls)} 次 · 重审 ${escapeHtml(sm.heavyCalls)} 次 · 429 ${escapeHtml(sm.rateLimit429Count)} 次`
        : "本机未检测到 safety-audit-state.json"
    }</p>
  </div>

  <div class="card">
    <h2>5. 规则补丁候选种子 (AGENTS.md / /learn)</h2>
    ${renderList(report?.rule_candidates_hint, "暂无自动提取的规则补丁种子。", (r) => `<code>${escapeHtml(r.source)}</code> ${escapeHtml(r.signal)} → ${escapeHtml(r.focus)}`)}
  </div>

  <div class="card">
    <h2>6. 可消融精简候选与可沉淀 Skill 轨迹</h2>
    ${renderList(report?.ablation_candidates, "暂未检测到需消融精简的工作区规则或技能。", (a) => `<code>${escapeHtml(a.target)}</code> — ${escapeHtml(a.signal)} → ${escapeHtml(a.action)}`)}
    <h3 style="margin:12px 0 6px;font-size:14px;color:var(--muted);">零纠偏成功轨迹（可反推精简 Skill）</h3>
    ${renderList(report?.skill_candidates, "窗口内暂无满足多步零纠偏条件的成功轨迹。", (sk) => `<code>${escapeHtml(sk.workflow)}</code>（${escapeHtml(sk.sessions)} 场，均 ${escapeHtml(sk.avgTools)} 次工具）${sk.sampleGoal ? ` · ${escapeHtml(sk.sampleGoal)}` : ""}`)}
  </div>
</div>
</body>
</html>
`;
}

function parseCliArgs(argv) {
  const args = Array.isArray(argv) ? [...argv] : [];
  const opts = {
    days: DEFAULT_DAYS,
    recent: DEFAULT_RECENT,
    workspace: "",
    brainRoots: [],
    memoryDir: null,
    safetyStatePath: null,
    format: "md",
    asJson: false,
    htmlPath: "",
    help: false
  };

  let i = 0;
  const readVal = (flag, inlineVal) => {
    if (inlineVal !== undefined) {
      if (!inlineVal.trim()) {
        throw new Error(`Option '${flag}' requires a non-empty value.`);
      }
      return inlineVal;
    }
    const next = args[++i];
    if (next === undefined || next.startsWith("-") || !next.trim()) {
      throw new Error(`Option '${flag}' requires a value.`);
    }
    return next;
  };

  for (; i < args.length; i++) {
    const raw = args[i];
    if (raw === "-h" || raw === "--help") {
      opts.help = true;
      continue;
    }
    if (raw === "--json") {
      opts.asJson = true;
      opts.format = "json";
      continue;
    }
    const eqIdx = raw.indexOf("=");
    const flag = eqIdx > 0 ? raw.slice(0, eqIdx) : raw;
    const inlineVal = eqIdx > 0 ? raw.slice(eqIdx + 1) : undefined;

    if (flag === "--days") {
      const n = Number(readVal(flag, inlineVal));
      if (!Number.isFinite(n) || n < 1) throw new Error("--days must be >= 1.");
      opts.days = Math.floor(n);
    } else if (flag === "--recent") {
      const n = Number(readVal(flag, inlineVal));
      if (!Number.isFinite(n) || n < 1) throw new Error("--recent must be >= 1.");
      opts.recent = Math.floor(n);
    } else if (flag === "--workspace" || flag === "-w") {
      opts.workspace = path.resolve(readVal(flag, inlineVal));
    } else if (flag === "--brain-root") {
      opts.brainRoots.push(path.resolve(readVal(flag, inlineVal)));
    } else if (flag === "--memory-dir") {
      opts.memoryDir = readVal(flag, inlineVal);
    } else if (flag === "--safety-state") {
      opts.safetyStatePath = path.resolve(readVal(flag, inlineVal));
    } else if (flag === "--format") {
      const fmt = readVal(flag, inlineVal).toLowerCase();
      if (fmt !== "md" && fmt !== "json") throw new Error("--format must be 'md' or 'json'.");
      opts.format = fmt;
      opts.asJson = fmt === "json";
    } else if (flag === "--html") {
      const rawHtml = readVal(flag, inlineVal);
      if (isUncPath(rawHtml)) {
        throw new Error(`Refusing to write HTML report to UNC path: ${rawHtml}`);
      }
      opts.htmlPath = path.resolve(rawHtml);
    } else {
      throw new Error(`Unknown option '${raw}'. Run with --help for usage.`);
    }
  }

  return opts;
}

function printHelp() {
  console.log(
    [
      "Usage: agy-dart audit retro [options]",
      "",
      "Options:",
      "  --days <N>            Lookback window in days (default: 14)",
      "  --recent <N>          Max recent sessions to aggregate (default: 40)",
      "  --workspace <dir>     Filter sessions by workspace & read topics/pitfalls.md",
      "  --format <md|json>    Output format (default: md)",
      "  --json                Shorthand for --format json",
      "  --html <path>         Write single-file offline HTML report card",
      "  --brain-root <dir>    Override brain root directory (repeatable, for testing)"
    ].join("\n")
  );
}

const SENSITIVE_HTML_DIR_RE = /(?:^|\/)\.(?:aws|ssh|kube|gnupg)(?:\/|$)/i;

function isSensitiveHtmlTarget(p) {
  if (!p) return false;
  if (detectSensitiveFile(p).sensitive) return true;
  return SENSITIVE_HTML_DIR_RE.test(String(p).replace(/\\/g, "/"));
}

function collectSystemAncestorKeys() {
  const keys = new Set();
  const addAncestors = (p) => {
    if (!p) return;
    let cur = path.resolve(p);
    for (let i = 0; i < 32 && cur; i++) {
      keys.add(process.platform === "win32" ? cur.toLowerCase() : cur);
      const next = path.dirname(cur);
      if (!next || next === cur) break;
      cur = next;
    }
  };
  addAncestors(os.tmpdir());
  addAncestors(os.homedir());
  return keys;
}

export function resolveSafeHtmlOutputPath(rawHtmlPath) {
  if (typeof rawHtmlPath !== "string" || !rawHtmlPath.trim()) {
    throw new Error("HTML output path must be a non-empty string.");
  }
  const trimmed = rawHtmlPath.trim();
  if (trimmed.includes("\0")) {
    throw new Error("Refusing HTML output path containing NUL byte.");
  }
  if (isUncPath(trimmed)) {
    throw new Error(`Refusing to write HTML report to UNC path: ${trimmed}`);
  }
  const absTarget = path.resolve(trimmed);
  if (isUncPath(absTarget)) {
    throw new Error(`Refusing to write HTML report to UNC path: ${absTarget}`);
  }
  if (isSensitiveHtmlTarget(absTarget)) {
    throw new Error(`Refusing to write HTML report to sensitive path: ${absTarget}`);
  }
  try {
    const lst = fs.lstatSync(absTarget);
    if (lst.isSymbolicLink() || !lst.isFile()) {
      throw new Error(`Refusing to overwrite symlink or non-regular file: ${absTarget}`);
    }
  } catch (err) {
    if (err?.code !== "ENOENT") throw err;
  }

  // Locate nearest existing ancestor of parentDir and reject symlinks along the ancestor chain
  const systemAncestors = collectSystemAncestorKeys();
  const parentDir = path.dirname(absTarget);
  const missingTail = [];
  let cur = parentDir;
  let existingAncestor = "";
  for (let depth = 0; depth < 64; depth++) {
    try {
      const lst = fs.lstatSync(cur);
      const curKey = process.platform === "win32" ? cur.toLowerCase() : cur;
      if (lst.isSymbolicLink() && !systemAncestors.has(curKey)) {
        throw new Error(`Refusing to write HTML report through symlinked parent directory: ${cur}`);
      }
      const st = lst.isSymbolicLink() ? fs.statSync(cur) : lst;
      if (!st.isDirectory()) {
        throw new Error(`Refusing to write HTML report: parent path is not a directory: ${cur}`);
      }
      existingAncestor = cur;
      break;
    } catch (err) {
      if (err?.code !== "ENOENT") throw err;
      const next = path.dirname(cur);
      if (!next || next === cur) {
        throw new Error(`Refusing to write HTML report: no existing parent directory for ${absTarget}`);
      }
      missingTail.unshift(path.basename(cur));
      cur = next;
    }
  }
  if (!existingAncestor) {
    throw new Error(`Refusing to write HTML report: parent directory resolution exceeded depth limit for ${absTarget}`);
  }

  let walk = existingAncestor;
  for (let depth = 0; depth < 64; depth++) {
    const walkKey = process.platform === "win32" ? walk.toLowerCase() : walk;
    if (!systemAncestors.has(walkKey)) {
      const lst = fs.lstatSync(walk);
      if (lst.isSymbolicLink()) {
        throw new Error(`Refusing to write HTML report through symlinked parent directory: ${walk}`);
      }
    }
    const next = path.dirname(walk);
    if (!next || next === walk) break;
    walk = next;
  }

  const realAncestor = resolveCanonicalLocal(existingAncestor);
  if (isUncPath(realAncestor)) {
    throw new Error(`Refusing to write HTML report to UNC realpath: ${realAncestor}`);
  }
  const canonicalParent = missingTail.length > 0 ? path.join(realAncestor, ...missingTail) : realAncestor;
  const canonicalTarget = path.join(canonicalParent, path.basename(absTarget));
  if (isUncPath(canonicalTarget)) {
    throw new Error(`Refusing to write HTML report to UNC realpath: ${canonicalTarget}`);
  }
  if (isSensitiveHtmlTarget(canonicalTarget)) {
    throw new Error(`Refusing to write HTML report to sensitive canonical path: ${canonicalTarget}`);
  }

  return { absTarget, canonicalTarget, parentDir: canonicalParent };
}

export function runRetroAuditCli(argv = process.argv.slice(2)) {
  const opts = parseCliArgs(argv);
  if (opts.help) {
    printHelp();
    return { exitCode: 0 };
  }

  const report = auditRetro({
    days: opts.days,
    recent: opts.recent,
    workspace: opts.workspace,
    brainRoots: opts.brainRoots.length > 0 ? opts.brainRoots : null,
    memoryDir: opts.memoryDir,
    safetyStatePath: opts.safetyStatePath
  });

  if (opts.htmlPath) {
    const safeHtml = resolveSafeHtmlOutputPath(opts.htmlPath);
    const html = renderRetroHtml(report);
    fs.mkdirSync(safeHtml.parentDir, { recursive: true });
    // Re-verify canonical target & parent after mkdir to close TOCTOU window
    const finalRealParent = resolveCanonicalLocal(safeHtml.parentDir);
    const norm = (p) => (process.platform === "win32" ? p.toLowerCase() : p);
    if (isUncPath(finalRealParent) || norm(finalRealParent) !== norm(safeHtml.parentDir)) {
      throw new Error(`Refusing to write HTML report: parent directory changed to symlink/unexpected realpath: ${finalRealParent}`);
    }
    const finalTarget = path.join(finalRealParent, path.basename(safeHtml.canonicalTarget));
    if (isSensitiveHtmlTarget(finalTarget)) {
      throw new Error(`Refusing to write HTML report to sensitive path: ${finalTarget}`);
    }
    try {
      const lst = fs.lstatSync(finalTarget);
      if (lst.isSymbolicLink() || !lst.isFile()) {
        throw new Error(`Refusing to overwrite symlink or non-regular file: ${finalTarget}`);
      }
    } catch (err) {
      if (err?.code !== "ENOENT") throw err;
    }
    fs.writeFileSync(finalTarget, html, "utf8");
  }

  if (opts.asJson) {
    process.stdout.write(`${JSON.stringify(report, null, 2)}\n`);
  } else {
    process.stdout.write(`${formatRetroMarkdown(report)}\n`);
    if (opts.htmlPath) {
      process.stdout.write(`\nOffline HTML report written to: ${opts.htmlPath}\n`);
    }
  }
  return { exitCode: report.ok ? 0 : 1, report };
}

const selfPath = path.resolve(fileURLToPath(import.meta.url));
const isDirectRun = Boolean(
  process.argv[1] &&
    (process.platform === "win32"
      ? path.resolve(process.argv[1]).toLowerCase() === selfPath.toLowerCase()
      : path.resolve(process.argv[1]) === selfPath)
);

if (isDirectRun) {
  try {
    const res = runRetroAuditCli(process.argv.slice(2));
    process.exitCode = res?.exitCode ?? 0;
  } catch (err) {
    console.error(`retro-audit error: ${err instanceof Error ? err.message : String(err)}`);
    process.exitCode = 1;
  }
}
