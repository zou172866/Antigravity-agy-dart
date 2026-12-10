#!/usr/bin/env node
/**
 * agy-dart PostToolUse hook:
 * Invalidates session-level `file_reads` entries whenever a file is edited/written
 * (edit_file, write_file, replace_file_content, apply_edits) while keeping
 * `file_snapshots` intact as the diff baseline for State-3 compact diff-read.
 * When `ctx_resume` is called after conversation compaction, invalidates BOTH
 * `file_reads` and `file_snapshots` for the session.
 */
import fs from "node:fs";
import { createRequire } from "node:module";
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
import { getEffectiveConfig } from "../context/lib/config.js";
import {
  executionReceiptFromText,
  extractFastSavingsToolName,
  fastToolFingerprint,
  isContextExecution
} from "../context/lib/execution-receipts.js";

// Lazy-loaded ONLY when toolName actually needs verification receipt checks
// (run_checks / apply_edits with verify / call_mcp_tool wrapping them), avoiding
// parsing 1,400+ lines of regexes on read_file/view_file/edit_file fast paths.
let checkIdentityMod = null;
let checkIdentityRequire = null;

async function ensureCheckIdentityAsync() {
  if (!checkIdentityMod) {
    checkIdentityMod = await import("../context/lib/check-identity.js");
  }
  return checkIdentityMod;
}

function ensureCheckIdentitySync() {
  if (!checkIdentityMod) {
    if (!checkIdentityRequire) {
      checkIdentityRequire = createRequire(import.meta.url);
    }
    checkIdentityMod = checkIdentityRequire("../context/lib/check-identity.js");
  }
  return checkIdentityMod;
}

function toolNeedsVerificationCheck(toolName, args = {}) {
  const bareTool = stripHostNamespace(toolName);
  if (bareTool === "run_checks" || /(?:^|_)run_checks$/.test(bareTool)) return true;
  if (bareTool === "apply_edits" || /(?:^|_)apply_edits$/.test(bareTool)) {
    return Boolean(typeof args.verify === "string" ? args.verify : args.verify?.command);
  }
  if (bareTool === "call_mcp_tool") {
    const mcpTool = stripHostNamespace(cleanPath(args.ToolName || args.toolName || ""));
    if (mcpTool === "run_checks" || /(?:^|_)run_checks$/.test(mcpTool)) return true;
    if (mcpTool === "apply_edits" || /(?:^|_)apply_edits$/.test(mcpTool)) {
      const mcpArgs = parseMaybeJson(args.Arguments ?? args.arguments) || {};
      return Boolean(typeof mcpArgs.verify === "string" ? mcpArgs.verify : mcpArgs.verify?.command);
    }
  }
  return false;
}

function cleanPath(val) {
  if (!val) return "";
  let p = String(val).trim();
  while ((p.startsWith('"') && p.endsWith('"')) || (p.startsWith("'") && p.endsWith("'"))) {
    p = p.slice(1, -1).trim();
  }
  p = p.replace(/#L\d+(-L\d+)?$/i, "");
  if (/^file:\/\//i.test(p)) {
    try {
      p = fileURLToPath(p);
    } catch {
      let rest = p.replace(/^file:\/\//i, "");
      try {
        rest = decodeURIComponent(rest);
      } catch {}
      if (/^\/[A-Za-z]:[\\/]/.test(rest)) {
        rest = rest.slice(1);
      }
      p = rest;
    }
  }
  return p.trim();
}

function expandHookPath(val) {
  const p = cleanPath(val);
  if (!p) return "";
  const joinExpandedTail = (base, rawTail) => {
    const segs = String(rawTail || "").split(/[\\/]+/).filter(Boolean);
    return segs.length > 0 ? path.join(base, ...segs) : base;
  };
  if (p === "~") return os.homedir();
  if (p.startsWith("~/") || p.startsWith("~\\")) {
    return joinExpandedTail(os.homedir(), p.slice(2));
  }
  const tmpMatch = p.match(
    /^(?:\$\{(?:env:)?(?:TMPDIR|TEMP|TMP)\}|\$(?:env:)?(?:TMPDIR|TEMP|TMP)|%(?:TEMP|TMP)%)(?=$|[\\/])(.*)$/i
  );
  if (tmpMatch) {
    return joinExpandedTail(os.tmpdir(), tmpMatch[1]);
  }
  const homeMatch = p.match(
    /^(?:\$\{(?:env:)?(?:HOME|USERPROFILE)\}|\$(?:env:)?(?:HOME|USERPROFILE)|%(?:HOME|USERPROFILE)%)(?=$|[\\/])(.*)$/i
  );
  if (homeMatch) {
    return joinExpandedTail(os.homedir(), homeMatch[1]);
  }
  const localAppMatch = p.match(
    /^(?:\$\{(?:env:)?LOCALAPPDATA\}|\$(?:env:)?LOCALAPPDATA|%LOCALAPPDATA%)(?=$|[\\/])(.*)$/i
  );
  if (localAppMatch) {
    const base = process.env.LOCALAPPDATA || path.join(os.homedir(), "AppData", "Local");
    return joinExpandedTail(base, localAppMatch[1]);
  }
  return p;
}

function stripHostNamespace(rawToolName) {
  const s = String(rawToolName || "").trim();
  const colonIdx = s.lastIndexOf(":");
  return colonIdx >= 0 ? s.slice(colonIdx + 1) : s;
}

function parseMaybeJson(val) {
  if (!val) return null;
  if (typeof val === "object") return val;
  if (typeof val === "string") {
    try {
      return JSON.parse(val);
    } catch {
      return null;
    }
  }
  return null;
}

export function extractInvalidationTargets(toolName, args = {}, cwd = process.cwd()) {
  const paths = [];
  let clearAllSession = false;
  const bareTool = stripHostNamespace(toolName);

  const addPath = (raw, baseDir = cwd) => {
    const cleaned = expandHookPath(raw);
    if (!cleaned) return;
    paths.push(path.isAbsolute(cleaned) ? path.normalize(cleaned) : path.resolve(baseDir || cwd, cleaned));
  };

  const resolveBaseCwd = (rawCwd) => {
    const cleaned = expandHookPath(rawCwd);
    if (!cleaned) return cwd;
    return path.isAbsolute(cleaned) ? path.normalize(cleaned) : path.resolve(cwd, cleaned);
  };

  const lowerBare = bareTool.toLowerCase();
  if (
    bareTool === "edit_file" ||
    bareTool === "write_file" ||
    bareTool === "replace_file_content" ||
    bareTool === "multi_replace_file_content" ||
    bareTool === "write_to_file" ||
    lowerBare === "edit" ||
    lowerBare === "write" ||
    (lowerBare === "str_replace_editor" && String(args.command || "").toLowerCase() !== "view")
  ) {
    addPath(
      args.Path ||
        args.path ||
        args.file_path ||
        args.TargetFile ||
        args.targetFile ||
        args.filePath ||
        args.AbsolutePath ||
        args.absolutePath
    );
  } else if (lowerBare === "apply_patch") {
    const patchText = typeof args.input === "string" ? args.input : "";
    for (const m of patchText.matchAll(/^\*\*\*\s+(?:(?:Add|Update|Delete)\s+File|Move\s+to):\s*(.+)$/gim)) {
      if (m[1]) addPath(m[1]);
    }
  } else if (bareTool === "apply_edits" || /(?:^|_)apply_edits$/.test(bareTool)) {
    if (!args.dryRun) {
      const editCwd = resolveBaseCwd(args.cwd);
      const editsList = Array.isArray(args.edits) ? args.edits : parseMaybeJson(args.edits);
      if (Array.isArray(editsList)) {
        for (const e of editsList) {
          if (e && e.path) addPath(e.path, editCwd);
        }
      }
    }
  } else if (bareTool === "call_mcp_tool") {
    const mcpTool = stripHostNamespace(cleanPath(args.ToolName || args.toolName || ""));
    const mcpArgs = parseMaybeJson(args.Arguments ?? args.arguments) || {};
    if (mcpTool === "apply_edits" || /(?:^|_)apply_edits$/.test(mcpTool)) {
      if (!mcpArgs.dryRun) {
        const editCwd = resolveBaseCwd(mcpArgs.cwd);
        const editsList = Array.isArray(mcpArgs.edits) ? mcpArgs.edits : parseMaybeJson(mcpArgs.edits);
        if (Array.isArray(editsList)) {
          for (const e of editsList) {
            if (e && e.path) addPath(e.path, editCwd);
          }
        }
      }
    } else if (mcpTool === "ctx_resume" || /(?:^|_)ctx_resume$/.test(mcpTool)) {
      if (mcpArgs.seq === undefined || mcpArgs.seq === null) {
        clearAllSession = true;
      }
    }
  } else if (bareTool === "ctx_resume" || /(?:^|_)ctx_resume$/.test(bareTool)) {
    if (args.seq === undefined || args.seq === null) {
      clearAllSession = true;
    }
  }

  return { paths, clearAllSession };
}

export function isInPlaceEditTool(toolName, args = {}) {
  const bareTool = stripHostNamespace(toolName);
  const lowerBare = bareTool.toLowerCase();
  if (
    bareTool === "edit_file" ||
    bareTool === "replace_file_content" ||
    bareTool === "multi_replace_file_content" ||
    lowerBare === "edit" ||
    lowerBare === "apply_patch" ||
    (lowerBare === "str_replace_editor" && String(args.command || "").toLowerCase() !== "view")
  ) {
    return true;
  }
  if (bareTool === "apply_edits" || /(?:^|_)apply_edits$/.test(bareTool)) {
    return !args.dryRun;
  }
  if (bareTool === "call_mcp_tool") {
    const mcpTool = stripHostNamespace(cleanPath(args.ToolName || args.toolName || ""));
    const mcpArgs = parseMaybeJson(args.Arguments ?? args.arguments) || {};
    if (mcpTool === "apply_edits" || /(?:^|_)apply_edits$/.test(mcpTool)) {
      return !mcpArgs.dryRun;
    }
  }
  return false;
}

const UUID_SEGMENT_RE = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
const GENERIC_NON_CONV_SEGMENTS = new Set([
  "default",
  "all",
  "app",
  "lifetime",
  "main",
  "master",
  "test",
  "tests",
  "core",
  "util",
  "utils",
  "src",
  "lib",
  "dist",
  "build",
  "docs",
  "scripts"
]);
const SOURCE_TREE_PARENT_SEGMENTS = new Set([
  "src",
  "lib",
  "app",
  "packages",
  "modules",
  "components",
  "services",
  "server",
  "client",
  "node_modules",
  "vendor",
  "test",
  "tests"
]);

function resolveRealPathBestEffort(resolvedPath) {
  try {
    return fs.realpathSync(resolvedPath);
  } catch {
    let cur = path.dirname(resolvedPath);
    const tail = [path.basename(resolvedPath)];
    for (let i = 0; i < 16 && cur; i += 1) {
      try {
        const realCur = fs.realpathSync(cur);
        return path.join(realCur, ...tail.reverse());
      } catch {
        const parent = path.dirname(cur);
        if (!parent || parent === cur) break;
        tail.push(path.basename(cur));
        cur = parent;
      }
    }
    return null;
  }
}

function isWinDriveLike(p) {
  return typeof p === "string" && /^\/?[A-Za-z]:(?:$|[\\/])/.test(p);
}

function normalizeWinDriveToSyntheticPosix(rawWinPath) {
  const s = rawWinPath.startsWith("/") ? rawWinPath.slice(1) : rawWinPath;
  const drive = s[0].toLowerCase();
  const rest = s.slice(2).replace(/\\/g, "/");
  const normRest = path.posix.normalize("/" + rest).toLowerCase();
  return normRest === "/" ? `/${drive}:` : `/${drive}:${normRest.replace(/\/+$/, "")}`;
}

function resolvePathBundle(rawPath, baseDir = "", { platform = process.platform } = {}) {
  const cleaned = expandHookPath(rawPath);
  if (!cleaned) return null;
  const effPlatform = platform || process.platform;

  if (effPlatform !== "win32" && isWinDriveLike(cleaned)) {
    const winPosix = normalizeWinDriveToSyntheticPosix(cleaned);
    return { logical: winPosix, real: winPosix, allForms: [winPosix] };
  }

  if (effPlatform !== process.platform) {
    const cleanedBase = expandHookPath(baseDir);
    if (effPlatform !== "win32") {
      const candPosix = cleaned.replace(/\\/g, "/");
      const basePosix = cleanedBase && !isWinDriveLike(cleanedBase) ? cleanedBase.replace(/\\/g, "/") : "";
      const resolved =
        !path.posix.isAbsolute(candPosix) && basePosix
          ? path.posix.resolve(basePosix, candPosix)
          : path.posix.resolve("/", candPosix);
      return { logical: resolved, real: resolved, allForms: [resolved] };
    }
    const resolvedWin = (
      !path.win32.isAbsolute(cleaned) && cleanedBase
        ? path.win32.resolve(cleanedBase, cleaned)
        : path.win32.resolve(cleaned)
    ).toLowerCase();
    return { logical: resolvedWin, real: resolvedWin, allForms: [resolvedWin] };
  }

  const cleanedBase = expandHookPath(baseDir);
  const resolved =
    !path.isAbsolute(cleaned) && cleanedBase ? path.resolve(cleanedBase, cleaned) : path.resolve(cleaned);
  const normCase = (p) => (process.platform === "win32" ? p.toLowerCase() : p);
  const logical = normCase(resolved);
  const realRaw = resolveRealPathBestEffort(resolved);
  const real = realRaw ? normCase(realRaw) : logical;
  const allForms = real !== logical ? [logical, real] : [logical];
  return { logical, real, allForms };
}

function relativeBetweenForms(dirForm, candForm) {
  if (dirForm.startsWith("/") && candForm.startsWith("/")) {
    return path.posix.relative(dirForm, candForm);
  }
  if (/^[a-zA-Z]:[\\/]/.test(dirForm) && /^[a-zA-Z]:[\\/]/.test(candForm)) {
    return path.win32.relative(dirForm, candForm);
  }
  return path.relative(dirForm, candForm);
}

function isSameOrInsideAnyDir(candForms, dirForms, { strictChild = false } = {}) {
  for (const c of candForms) {
    for (const d of dirForms) {
      if (!c || !d) continue;
      const rel = relativeBetweenForms(d, c);
      if (rel === "") {
        if (!strictChild) return true;
        continue;
      }
      if (
        rel !== ".." &&
        !rel.startsWith(`..${path.sep}`) &&
        !rel.startsWith("../") &&
        !rel.startsWith("..\\") &&
        !path.posix.isAbsolute(rel) &&
        !path.win32.isAbsolute(rel)
      ) {
        return true;
      }
    }
  }
  return false;
}

function isInsideBrainConversationSubdir(candForms, brainDirForms) {
  for (const c of candForms) {
    for (const d of brainDirForms) {
      if (!c || !d) continue;
      const rel = relativeBetweenForms(d, c);
      if (
        !rel ||
        rel === ".." ||
        rel.startsWith(`..${path.sep}`) ||
        rel.startsWith("../") ||
        rel.startsWith("..\\") ||
        path.posix.isAbsolute(rel) ||
        path.win32.isAbsolute(rel)
      ) {
        continue;
      }
      const parts = rel.split(/[\\/]+/).filter(Boolean);
      if (parts.length >= 2 && parts[0] !== "." && parts[0] !== "..") {
        return true;
      }
    }
  }
  return false;
}

function isAbsoluteForAnyOs(p) {
  return Boolean(p && (path.isAbsolute(p) || path.posix.isAbsolute(p) || /^[A-Za-z]:[\\/]/.test(p)));
}

function pathModFor(p) {
  return /^[A-Za-z]:[\\/]/.test(p) ? path.win32 : path.posix.isAbsolute(p) && process.platform === "win32" && !p.startsWith("\\\\") ? path.posix : path;
}

export function isEphemeralOsTempPathOutsideWorkspace(absPath, workspaceCwd = "", options = {}) {
  const effPlatform = options?.platform || process.platform;
  const candBundle = resolvePathBundle(absPath, workspaceCwd, { platform: effPlatform });
  if (!candBundle) return false;
  if (workspaceCwd && typeof workspaceCwd === "string" && workspaceCwd.trim()) {
    const wsBundle = resolvePathBundle(workspaceCwd, "", { platform: effPlatform });
    if (wsBundle && isSameOrInsideAnyDir(candBundle.allForms, wsBundle.allForms)) {
      return false;
    }
  }
  const rawTmpCandidates = [
    os.tmpdir(),
    process.env.TMPDIR,
    process.env.TEMP,
    process.env.TMP,
    ...(effPlatform !== "win32" ? ["/tmp", "/private/tmp", "/var/tmp"] : [])
  ];
  // Require the canonical real target (`candBundle.real`) to reside inside an OS temp dir so a
  // symlink/junction inside %TEMP% or /tmp pointing to an external repo file is never excluded.
  for (const tmpCand of rawTmpCandidates) {
    if (!tmpCand || typeof tmpCand !== "string" || !tmpCand.trim() || !isAbsoluteForAnyOs(tmpCand.trim())) {
      continue;
    }
    const tmpBundle = resolvePathBundle(tmpCand, "", { platform: effPlatform });
    if (tmpBundle && isSameOrInsideAnyDir([candBundle.real], tmpBundle.allForms, { strictChild: true })) {
      return true;
    }
  }
  return false;
}

export function isAntigravityBrainPathOutsideWorkspace(absPath, workspaceCwd = "", options = {}) {
  const effPlatform = options?.platform || process.platform;
  const candBundle = resolvePathBundle(absPath, workspaceCwd, { platform: effPlatform });
  if (!candBundle) return false;
  if (workspaceCwd && typeof workspaceCwd === "string" && workspaceCwd.trim()) {
    const wsBundle = resolvePathBundle(workspaceCwd, "", { platform: effPlatform });
    if (wsBundle && isSameOrInsideAnyDir(candBundle.allForms, wsBundle.allForms)) {
      return false;
    }
  }

  const knownBrainDirCandidates = [];
  const pushBrainDir = (rawDir) => {
    const cleaned = expandHookPath(rawDir);
    if (cleaned && isAbsoluteForAnyOs(cleaned)) {
      knownBrainDirCandidates.push(cleaned);
    }
  };

  for (const appDir of [
    options?.appDataDir,
    process.env.ANTIGRAVITY_APP_DATA_DIR,
    process.env.ANTIGRAVITY_EXECUTABLE_DATA_DIR,
    process.env.ANTIGRAVITY_DATA_DIR,
    process.env.AGY_APP_DATA_DIR
  ]) {
    const cleanedApp = expandHookPath(appDir);
    if (cleanedApp && isAbsoluteForAnyOs(cleanedApp)) {
      pushBrainDir(pathModFor(cleanedApp).join(cleanedApp, "brain"));
    }
  }
  const summaryDbEnv = expandHookPath(options?.summaryDbPath || process.env.AGY_DART_SUMMARY_DB_PATH);
  if (summaryDbEnv && isAbsoluteForAnyOs(summaryDbEnv)) {
    const pm = pathModFor(summaryDbEnv);
    pushBrainDir(pm.join(pm.dirname(summaryDbEnv), "brain"));
  }
  const txPath = expandHookPath(options?.transcriptPath);
  if (txPath && isAbsoluteForAnyOs(txPath)) {
    const pm = pathModFor(txPath);
    let cur = pm.dirname(txPath);
    for (let depth = 0; depth < 7 && cur; depth += 1) {
      if (pm.basename(cur).toLowerCase() === "brain") {
        pushBrainDir(cur);
        break;
      }
      const next = pm.dirname(cur);
      if (!next || next === cur) break;
      cur = next;
    }
  }
  const cleanedGeminiDir = expandHookPath(process.env.ANTIGRAVITY_GEMINI_DIR);
  if (
    cleanedGeminiDir &&
    !cleanedGeminiDir.includes("\0") &&
    !/^[\\/]{2}/.test(cleanedGeminiDir) &&
    (path.posix.isAbsolute(cleanedGeminiDir) || /^[A-Za-z]:[\\/]/.test(cleanedGeminiDir))
  ) {
    const pm = pathModFor(cleanedGeminiDir);
    pushBrainDir(pm.join(cleanedGeminiDir, "antigravity", "brain"));
    pushBrainDir(pm.join(cleanedGeminiDir, "antigravity-ide", "brain"));
    pushBrainDir(pm.join(cleanedGeminiDir, "antigravity-cli", "brain"));
  }
  for (const homeCand of [os.homedir(), process.env.USERPROFILE, process.env.HOME]) {
    const cleanedHome = expandHookPath(homeCand);
    if (cleanedHome && isAbsoluteForAnyOs(cleanedHome)) {
      const pm = pathModFor(cleanedHome);
      pushBrainDir(pm.join(cleanedHome, ".gemini", "antigravity", "brain"));
      pushBrainDir(pm.join(cleanedHome, ".gemini", "antigravity-ide", "brain"));
      pushBrainDir(pm.join(cleanedHome, ".gemini", "antigravity-cli", "brain"));
    }
  }

  // Require the canonical target (`candBundle.real`) to remain inside `<brain>/<convId>/...` so
  // symlinks/junctions inside `brain/<convId>/scratch/` pointing to external repos are not excluded.
  for (const brainCand of knownBrainDirCandidates) {
    const brainBundle = resolvePathBundle(brainCand, "", { platform: effPlatform });
    if (brainBundle && isInsideBrainConversationSubdir([candBundle.real], brainBundle.allForms)) {
      return true;
    }
  }

  const activeConvIds = new Set();
  const rawConvList = Array.isArray(options?.conversationIds) ? options.conversationIds : [];
  for (const rawId of rawConvList) {
    if (typeof rawId !== "string") continue;
    const trimmed = rawId.trim();
    if (!trimmed || trimmed.length < 4 || trimmed.length > 128 || /[\x00-\x1f\x7f\\/]/.test(trimmed)) continue;
    const lower = trimmed.toLowerCase();
    if (GENERIC_NON_CONV_SEGMENTS.has(lower)) continue;
    activeConvIds.add(effPlatform === "win32" ? lower : trimmed);
    activeConvIds.add(lower);
  }

  const isAntigravityHostSeg = (seg) => seg === "antigravity" || /^antigravity-[a-z0-9._-]+$/i.test(seg);

  for (const cand of candBundle.allForms) {
    const segs = cand.replace(/\\/g, "/").split("/");
    for (let i = 0; i < segs.length; i += 1) {
      if (segs[i].toLowerCase() !== "brain") continue;
      const convSeg = segs[i + 1] || "";
      if (!convSeg || convSeg === "." || convSeg === ".." || convSeg.length > 128) continue;
      const hasChildFile = segs.slice(i + 2).some(Boolean);
      if (!hasChildFile) continue;

      const prev1 = (segs[i - 1] || "").toLowerCase();
      const prev2 = (segs[i - 2] || "").toLowerCase();
      const hasAgAncestry =
        prev1 === ".gemini" || isAntigravityHostSeg(prev1) || isAntigravityHostSeg(prev2);
      const isUuidConv = UUID_SEGMENT_RE.test(convSeg);
      const isActiveConv =
        !SOURCE_TREE_PARENT_SEGMENTS.has(prev1) &&
        (activeConvIds.has(convSeg) || activeConvIds.has(convSeg.toLowerCase()));
      if (!hasAgAncestry && !isUuidConv && !isActiveConv) continue;

      const matchedBrainPrefix = segs.slice(0, i + 1).join("/") || "/";
      const matchedBrainBundle = resolvePathBundle(matchedBrainPrefix, "", { platform: effPlatform });
      if (matchedBrainBundle && isInsideBrainConversationSubdir([candBundle.real], matchedBrainBundle.allForms)) {
        return true;
      }
    }
  }

  return false;
}

export function isEphemeralScratchOrTempPathOutsideWorkspace(absPath, workspaceCwd = "", options = {}) {
  return (
    isEphemeralOsTempPathOutsideWorkspace(absPath, workspaceCwd, options) ||
    isAntigravityBrainPathOutsideWorkspace(absPath, workspaceCwd, options)
  );
}

const CANCELLED_OR_FAILED_STATUS_RE =
  /^(?:cancell?ed|user_cancell?ed|aborted|error|failed|rejected|denied|interrupted)$/i;

function getResponseContainers(payload = {}) {
  return [
    payload,
    payload.toolResponse,
    payload.tool_response,
    payload.response,
    payload.result,
    payload.toolOutput,
    payload.tool_output,
    payload.toolCall,
    payload.toolCall?.result,
    payload.toolCall?.output,
    payload.toolResponse?.result,
    payload.tool_response?.result,
    payload.response?.result
  ].filter((c) => c && typeof c === "object");
}

function extractResponseIsError(payload = {}) {
  for (const c of getResponseContainers(payload)) {
    if (c.isError === true || c.is_error === true || Boolean(c.error)) return true;
  }
  return false;
}

function hasCancelledOrFailedSignal(payload = {}) {
  for (const c of getResponseContainers(payload)) {
    if (
      c.cancelled === true ||
      c.canceled === true ||
      c.aborted === true ||
      c.isCancelled === true ||
      c.is_cancelled === true ||
      c.isCanceled === true ||
      c.is_canceled === true ||
      c.rejected === true ||
      c.denied === true ||
      c.interrupted === true ||
      c.failed === true
    ) {
      return true;
    }
    for (const rawStatus of [c.status, c.state, c.outcome, c.reason, c.code]) {
      if (typeof rawStatus === "string" && CANCELLED_OR_FAILED_STATUS_RE.test(rawStatus.trim())) {
        return true;
      }
    }
  }
  return false;
}

function parsePositiveLineNumber(raw) {
  if (raw === null || raw === undefined || typeof raw === "boolean") return null;
  if (typeof raw === "number") {
    return Number.isInteger(raw) && raw > 0 ? raw : null;
  }
  if (typeof raw === "string") {
    const trimmed = raw.trim();
    if (!/^\d+$/.test(trimmed)) return null;
    const n = Number(trimmed);
    return Number.isSafeInteger(n) && n > 0 ? n : null;
  }
  return null;
}

function readRollbackReceipt(responseText, paths, editArgs) {
  const firstLine = responseText.trimStart().split(/\r?\n/, 1)[0];
  if (!/^(?:Partial rollback\b|Write failed \(partial rollback failed for:)/i.test(firstLine)) return null;
  const receipt = parseMaybeJson(firstLine.slice("Partial rollback ".length));
  const cwd = typeof receipt?.cwd === "string" && path.isAbsolute(receipt.cwd) ? receipt.cwd : null;
  // An omitted tool cwd can resolve to a different MCP workspace than the host hook cwd.
  if (cwd) paths = extractInvalidationTargets("apply_edits", { ...editArgs, cwd }, cwd).paths;
  const validIndexes = indexes => Array.isArray(indexes) &&
    indexes.every(i => Number.isInteger(i) && i >= 0 && i < paths.length);
  if (!validIndexes(receipt?.changed) || !validIndexes(receipt?.unknown)) {
    // Older servers and clipped receipts cannot identify which files survived.
    return { invalidate: paths, changed: [] };
  }
  const changed = receipt.changed.map(i => paths[i]);
  return { cwd, invalidate: [...new Set([...changed, ...receipt.unknown.map(i => paths[i])])], changed };
}

function extractPartialAppliedPaths(responseText, toolName, args = {}, cwd = process.cwd(), candidatePaths = []) {
  if (!responseText || !/Partial edit applied\b/i.test(responseText)) return null;
  // If the MCP output was truncated to <=8.8 KB, the `Applied:` section may have clipped trailing edited files;
  // fall back conservatively to invalidating all candidate input paths so no modified file stays stale in `file_reads`.
  if (/\.\.\.\s*\[truncated/i.test(responseText) && Array.isArray(candidatePaths) && candidatePaths.length > 0) {
    return candidatePaths;
  }
  const appliedBlockMatch = responseText.match(/Applied:\r?\n([\s\S]*?)(?:\r?\n\r?\nFailed\b|$)/i);
  if (!appliedBlockMatch) return candidatePaths.length > 0 ? candidatePaths : [];

  let baseCwd = cwd;
  const resolveBase = (rawCwd) => {
    const cleaned = expandHookPath(rawCwd);
    if (!cleaned) return cwd;
    return path.isAbsolute(cleaned) ? path.normalize(cleaned) : path.resolve(cwd, cleaned);
  };
  const bareTool = stripHostNamespace(toolName);
  if (bareTool === "apply_edits" || /(?:^|_)apply_edits$/.test(bareTool)) {
    baseCwd = resolveBase(args.cwd);
  } else if (bareTool === "call_mcp_tool") {
    const mcpArgs = parseMaybeJson(args.Arguments ?? args.arguments) || {};
    baseCwd = resolveBase(mcpArgs.cwd);
  }

  const out = [];
  for (const line of appliedBlockMatch[1].split(/\r?\n/)) {
    const m = line.match(/^\s*-\s+(.+?):\s+(?:created|updated\b)/i);
    if (!m) continue;
    const cleaned = expandHookPath(m[1]);
    if (!cleaned) continue;
    out.push(path.isAbsolute(cleaned) ? path.normalize(cleaned) : path.resolve(baseCwd, cleaned));
  }
  return out;
}

const EDIT_CANCEL_OR_POLICY_STATUS_RE =
  /^(?:cancell?ed|user_cancell?ed|rejected|denied|interrupted|permission_denied|eacces|eperm|erofs)$/i;
const EDIT_CANCEL_OR_POLICY_TEXT_RE =
  /(?:\b(?:denied by pre-tool hook|tool call denied|user_cancell?ed|cancell?ed by user|rejected by user|operation interrupted|EACCES|EPERM|EROFS)\b|target path escapes workspace root|target path must stay within workspace root|writes to protected\b|blocked sensitive file|permission denied)/i;
const EDIT_NON_MISMATCH_ABORT_RE =
  /^\s*(?:Dry run validated\b|Validation failed\s*\(0 files modified\)|Write failed \(changes rolled back\)|Edit aborted \(0 files modified\):\s*could not lock edit targets)/i;
const EDIT_MATCH_FAILURE_RE =
  /(?:target(?:[\s_-]*(?:text|content|string))?\s+(?:(?:was\s+)?not found|did not match|does not match|matched\s+\d+\s+times)|(?:old_?str(?:ing)?|search\s+block|string\s+to\s+replace|expected\s+lines?|context)\s+(?:(?:was\s+)?not found|did not match|does not match|matched|found\s+\d+\s+times)|not found(?:\s+verbatim)?\s+in\s+(?:file|range|lines)|no\s+match(?:es)?\s+found|multiple\s+(?:matches|occurrences)|found\s+\d+\s+matches|not\s+unique|appears\s+multiple\s+times|ambiguous\s+match|(?:hunk\s+#\d+.*?\boverlap(?:s|ping)?\b|\boverlapping\s+(?:hunks?|edits?|spans?|ranges?)\b)|(?:content|line|target)\s+mismatch|\bmismatch\b|(?:startLine|endLine)\b[^.\n]*(?:exceeds|out of range|past end of file|beyond\s+(?:end|file|last))|file\s+has\s+been\s+(?:unexpectedly\s+)?modified|edit\s+target\s+changed|(?:(?:failed|unable)\s+to|could\s+not)\s+find\s+(?:the\s+)?(?:expected|context|target|match)|no\s+replacement\s+was\s+performed|patch\s+(?:failed|does not apply|could not be applied))/i;
const APPLY_EDITS_HINT_LINE_RE =
  /^\s{2,}(?:Closest match near line\s+\d+|Nearby lines\s*\(\d+-\d+\):|\d+:\s|\d+:$|\.\.\.\s*\(\d+\s+more lines\b)/;

function stripApplyEditsCodeHintLines(text) {
  return String(text || "")
    .split(/\r?\n/)
    .filter((line) => !APPLY_EDITS_HINT_LINE_RE.test(line))
    .join("\n");
}

function extractEditFailureText(payload = {}, responseText = "") {
  const parts = [];
  if (typeof responseText === "string" && responseText.trim()) {
    parts.push(responseText.trim());
  }
  for (const c of getResponseContainers(payload)) {
    if (typeof c.error === "string" && c.error.trim()) {
      parts.push(c.error.trim());
    } else if (c.error && typeof c.error.message === "string" && c.error.message.trim()) {
      parts.push(c.error.message.trim());
    } else if (typeof c.message === "string" && c.message.trim() && (c.isError || c.is_error || c.failed)) {
      parts.push(c.message.trim());
    }
  }
  return parts.join("\n");
}

function isPayloadUserCancelledOrPolicyDenied(payload = {}) {
  for (const c of getResponseContainers(payload)) {
    if (
      c.cancelled === true ||
      c.canceled === true ||
      c.isCancelled === true ||
      c.is_cancelled === true ||
      c.isCanceled === true ||
      c.is_canceled === true ||
      c.rejected === true ||
      c.denied === true ||
      c.interrupted === true ||
      c.is_interrupt === true
    ) {
      return true;
    }
    for (const rawStatus of [c.status, c.state, c.outcome, c.reason, c.code]) {
      if (typeof rawStatus === "string" && EDIT_CANCEL_OR_POLICY_STATUS_RE.test(rawStatus.trim())) {
        return true;
      }
    }
    if (typeof c.error === "string" && EDIT_CANCEL_OR_POLICY_TEXT_RE.test(c.error)) {
      return true;
    }
    if (c.error && typeof c.error === "object") {
      for (const rawErrStatus of [c.error.code, c.error.status, c.error.reason]) {
        if (typeof rawErrStatus === "string" && EDIT_CANCEL_OR_POLICY_STATUS_RE.test(rawErrStatus.trim())) {
          return true;
        }
      }
      if (typeof c.error.message === "string" && EDIT_CANCEL_OR_POLICY_TEXT_RE.test(c.error.message)) {
        return true;
      }
    }
  }
  return false;
}

function isUserCancelledOrPolicyDeniedEdit(payload = {}, responseText = "") {
  if (isPayloadUserCancelledOrPolicyDenied(payload)) return true;
  return typeof responseText === "string" && EDIT_CANCEL_OR_POLICY_TEXT_RE.test(responseText);
}

function normalizePathSetKey(p) {
  const norm = path.normalize(String(p || ""));
  return process.platform === "win32" ? norm.toLowerCase() : norm;
}

function resolveEditBaseCwd(toolName, args = {}, cwd = process.cwd()) {
  const resolveBase = (rawCwd) => {
    const cleaned = expandHookPath(rawCwd);
    if (!cleaned) return cwd;
    return path.isAbsolute(cleaned) ? path.normalize(cleaned) : path.resolve(cwd, cleaned);
  };
  const bareTool = stripHostNamespace(toolName);
  if (bareTool === "apply_edits" || /(?:^|_)apply_edits$/.test(bareTool)) {
    return resolveBase(args.cwd);
  }
  if (bareTool === "call_mcp_tool") {
    const mcpArgs = parseMaybeJson(args.Arguments ?? args.arguments) || {};
    return resolveBase(mcpArgs.cwd);
  }
  return cwd;
}

export function extractFailedEditUnlockPaths({
  toolName,
  args = {},
  cwd = process.cwd(),
  payload = {},
  responseText = "",
  candidatePaths = [],
  partialApplied = null,
  abortedNoWrite = false,
  invalidationPaths = []
}) {
  if (!Array.isArray(candidatePaths) || candidatePaths.length === 0) return [];
  if (!isInPlaceEditTool(toolName, args)) return [];
  if (isPayloadUserCancelledOrPolicyDenied(payload)) return [];

  const effectiveErrorText = extractEditFailureText(payload, responseText);
  if (!effectiveErrorText) return [];
  const sanitizedErrorText = stripApplyEditsCodeHintLines(effectiveErrorText);
  const isTruncatedOutput = /\.\.\.\s*\[truncated/i.test(effectiveErrorText);

  const invalidatedSet = new Set();
  for (const p of invalidationPaths) {
    invalidatedSet.add(normalizePathSetKey(p));
    const rp = resolveRealPathBestEffort(p);
    if (rp) invalidatedSet.add(normalizePathSetKey(rp));
  }

  const eligible = [];
  const seenEligible = new Set();
  for (const p of candidatePaths) {
    const key = normalizePathSetKey(p);
    if (seenEligible.has(key) || invalidatedSet.has(key)) continue;
    const rp = resolveRealPathBestEffort(p);
    if (rp && invalidatedSet.has(normalizePathSetKey(rp))) continue;
    seenEligible.add(key);
    eligible.push(p);
  }
  if (eligible.length === 0) return [];

  const keyToCandidate = new Map();
  for (const p of eligible) {
    keyToCandidate.set(normalizePathSetKey(p), p);
    const rp = resolveRealPathBestEffort(p);
    if (rp) keyToCandidate.set(normalizePathSetKey(rp), p);
  }

  const baseCwd = resolveEditBaseCwd(toolName, args, cwd);
  const parseFailedBulletSection = (sectionText) => {
    const unlocked = [];
    const unlockedKeys = new Set();
    let sawAnyCandidatePath = false;
    for (const line of String(sectionText || "").split(/\r?\n/)) {
      const m = line.match(/^\s*-\s+(.+)$/);
      if (!m) continue;
      const body = m[1].trim();
      const hunkMatch = body.match(/^(.+?)\s+hunk\s+#\d+\s*:(.*)$/i);
      const colonMatch = !hunkMatch ? body.match(/^([A-Za-z]:[\\/][^:]+|[^:]+?)\s*:(.*)$/) : null;
      const rawPathPart = hunkMatch ? hunkMatch[1] : colonMatch ? colonMatch[1] : "";
      const errDetail = hunkMatch ? hunkMatch[2] : colonMatch ? colonMatch[2] : body;
      if (!rawPathPart) continue;
      const cleaned = expandHookPath(rawPathPart);
      if (!cleaned) continue;
      const absCand = path.isAbsolute(cleaned) ? path.normalize(cleaned) : path.resolve(baseCwd, cleaned);
      const realCand = resolveRealPathBestEffort(absCand);
      const matched =
        keyToCandidate.get(normalizePathSetKey(absCand)) ||
        (realCand ? keyToCandidate.get(normalizePathSetKey(realCand)) : null);
      if (!matched) continue;
      sawAnyCandidatePath = true;
      if (EDIT_CANCEL_OR_POLICY_TEXT_RE.test(errDetail) || !EDIT_MATCH_FAILURE_RE.test(errDetail)) continue;
      const mk = normalizePathSetKey(matched);
      if (!unlockedKeys.has(mk)) {
        unlockedKeys.add(mk);
        unlocked.push(matched);
      }
    }
    return { unlocked, sawAnyCandidatePath };
  };

  if (partialApplied !== null) {
    const failedSectionMatch = sanitizedErrorText.match(/Failed(?:\s*\([^)]*\))?:\r?\n([\s\S]*)$/i);
    if (failedSectionMatch && !isTruncatedOutput) {
      const { unlocked, sawAnyCandidatePath } = parseFailedBulletSection(failedSectionMatch[1]);
      if (sawAnyCandidatePath) return unlocked;
    }
    if (isUserCancelledOrPolicyDeniedEdit(payload, sanitizedErrorText)) return [];
    return EDIT_MATCH_FAILURE_RE.test(sanitizedErrorText) ? eligible : [];
  }

  if (!abortedNoWrite) return [];
  if (EDIT_NON_MISMATCH_ABORT_RE.test(sanitizedErrorText)) return [];

  if (!isTruncatedOutput) {
    const { unlocked, sawAnyCandidatePath } = parseFailedBulletSection(sanitizedErrorText);
    if (sawAnyCandidatePath) return unlocked;
  }
  if (isUserCancelledOrPolicyDeniedEdit(payload, sanitizedErrorText)) return [];
  return EDIT_MATCH_FAILURE_RE.test(sanitizedErrorText) ? eligible : [];
}

function extractToolResponseText(payload = {}) {
  const candidates = [
    payload.toolResponse,
    payload.tool_response,
    payload.toolOutput,
    payload.tool_output,
    payload.response,
    payload.result,
    payload.output,
    payload.toolCall?.result,
    payload.toolCall?.output
  ];
  for (const c of candidates) {
    if (typeof c === "string" && c.trim()) return c;
    if (c && typeof c === "object") {
      if (typeof c.text === "string" && c.text.trim()) return c.text;
      if (Array.isArray(c.content)) {
        const joined = c.content
          .map((item) => (typeof item?.text === "string" ? item.text : ""))
          .filter(Boolean)
          .join("\n");
        if (joined.trim()) return joined;
      }
      if (typeof c.output === "string" && c.output.trim()) return c.output;
      if (c.result && typeof c.result === "object") {
        if (typeof c.result.text === "string" && c.result.text.trim()) return c.result.text;
        if (Array.isArray(c.result.content)) {
          const joined = c.result.content
            .map((item) => (typeof item?.text === "string" ? item.text : ""))
            .filter(Boolean)
            .join("\n");
          if (joined.trim()) return joined;
        }
      }
    }
  }
  return "";
}

function isZeroMatchFilterRunCheckBlock(tag, exitCode, cmd, bodyLines, checkIdentity = ensureCheckIdentitySync()) {
  if (tag !== "FAIL" || exitCode !== 1 || !cmd) return false;
  if (!checkIdentity.isZeroMatchFilterCommand(cmd)) return false;
  for (const rawLine of bodyLines) {
    const line = rawLine.trim();
    if (!line) continue;
    if (/^(?:Command\s+)?exited with code\s+1\.?$/i.test(line)) continue;
    if (/^(?:\(no output\)|No output from the command\.?)$/i.test(line)) continue;
    return false;
  }
  return true;
}

const REAL_CODE_ERROR_CHECK_RE =
  /(?:^|\n)\s*(?:AssertionError|TypeError|SyntaxError|ReferenceError|RangeError|ImportError|ModuleNotFoundError|ValueError|NameError|AttributeError|KeyError|IndexError|FileNotFoundError|RuntimeError|IndentationError|ZeroDivisionError|ZodError|Error:|FAIL\s+\S|✖\s+|not ok\s+\d+|E\s+assert\b|error(?:\[E\d+\]|\s+TS\d{4})?:|panic:|fatal error:|Traceback \(most recent call last\)|Cannot find module\b|Module not found\b)/m;

function hasRealCodeErrorInBlock(text = "") {
  if (!text || typeof text !== "string") return false;
  const cleaned = text
    .replace(/\x1b\[[0-9;]*m/g, "")
    .replace(/\r\n/g, "\n")
    .replace(/\r/g, "\n")
    .split("\n")
    .filter((line) => {
      const t = line.trim();
      if (!t) return false;
      if (/^(?:TIMED OUT|Command timed out|Exited with code\s+\d+|Command exited with code\s+\d+|No output from the command)\b/i.test(t)) {
        return false;
      }
      return true;
    })
    .join("\n")
    .trim();
  if (!cleaned) return false;
  if (REAL_CODE_ERROR_CHECK_RE.test(cleaned)) return true;
  if (/\b([1-9]\d*)\s+failed\b/i.test(cleaned)) return true;
  return false;
}

function parseRunChecksBlocks(responseText, checkIdentity = ensureCheckIdentitySync()) {
  if (!responseText || typeof responseText !== "string") {
    return {
      failureSection: "",
      realFailBlocks: 0,
      timeoutBlocks: 0,
      skippedBlocks: 0,
      benignZeroMatchBlocks: 0,
      passCmds: [],
      passedEntries: [],
      failedEntries: []
    };
  }
  const normalized = responseText.replace(/\r\n/g, "\n").replace(/\r/g, "\n");
  const lines = normalized.split("\n");
  const failingLines = [];
  const passCmds = [];
  const passedEntries = [];
  const failedEntries = [];
  let realFailBlocks = 0;
  let timeoutBlocks = 0;
  let skippedBlocks = 0;
  let benignZeroMatchBlocks = 0;
  let benignAdhocBlocks = 0;
  let current = null;

  const flush = () => {
    if (!current) return;
    if (current.tag === "PASS") {
      passCmds.push(current.cmd || "");
      if (!current.cmd || !checkIdentity.isNonConvergingPassCommand(current.cmd)) {
        passedEntries.push({ name: current.name || "", command: current.cmd || "" });
      }
    } else if (current.tag === "TIMEOUT") {
      const bodyStr = current.bodyLines.join("\n");
      if (hasRealCodeErrorInBlock(bodyStr)) {
        realFailBlocks += 1;
        failedEntries.push({ name: current.name || "", command: current.cmd || "" });
        for (const l of current.bodyLines) failingLines.push(l);
      } else {
        timeoutBlocks += 1;
      }
    } else if (current.tag === "SKIPPED") {
      skippedBlocks += 1;
    } else if (
      isZeroMatchFilterRunCheckBlock(current.tag, current.exitCode, current.cmd, current.bodyLines, checkIdentity)
    ) {
      benignZeroMatchBlocks += 1;
    } else if (current.tag === "FAIL" && checkIdentity.isAdhocInspectionRunCheckBlock(current.name, current.cmd)) {
      benignAdhocBlocks += 1;
    } else {
      realFailBlocks += 1;
      failedEntries.push({ name: current.name || "", command: current.cmd || "" });
      for (const l of current.bodyLines) failingLines.push(l);
    }
    current = null;
  };

  for (const line of lines) {
    const compactPass = line.match(/^- \[PASS[^\]]*\]\s+(.+?)(?:\s+\(`(.+?)`\))?:\s*(.*)$/);
    if (compactPass) {
      flush();
      const cName = checkIdentity.stripCheckDurationSuffix(compactPass[1] || "");
      const cCmd = (compactPass[2] || "").trim();
      passCmds.push(cCmd);
      if (!cCmd || !checkIdentity.isNonConvergingPassCommand(cCmd)) {
        passedEntries.push({ name: cName, command: cCmd });
      }
      continue;
    }
    const heading = line.match(/^## \[(PASS|FAIL|TIMEOUT|ERROR|SKIPPED)([^\]]*)\]\s*(.*)$/i);
    if (heading) {
      flush();
      const tag = heading[1].toUpperCase();
      const exitMatch = (heading[2] || "").match(/exit\s+(\d+)/i);
      current = {
        tag,
        name: checkIdentity.stripCheckDurationSuffix(heading[3] || ""),
        exitCode: exitMatch ? Number(exitMatch[1]) : tag === "PASS" ? 0 : null,
        cmd: "",
        justEntered: true,
        bodyLines: []
      };
      continue;
    }
    if (!current) continue;
    // Skip echoed `$ <command>` line immediately under a check heading so command args never create false error anchors
    if (current.justEntered && /^\$\s+/.test(line.trim())) {
      current.cmd = line.trim().replace(/^\$\s+/, "").trim();
      current.justEntered = false;
      continue;
    }
    current.justEntered = false;
    if (current.tag !== "PASS") {
      current.bodyLines.push(line);
    }
  }
  flush();

  return {
    failureSection: failingLines.join("\n").trim(),
    realFailBlocks,
    timeoutBlocks,
    skippedBlocks,
    benignZeroMatchBlocks,
    benignAdhocBlocks,
    passCmds,
    passedEntries,
    failedEntries
  };
}

export function extractVerificationSignal(toolName, args = {}, responseText = "") {
  if (!responseText || typeof responseText !== "string") return null;

  // Case 1: apply_edits with inline verify command
  let verifyCmd = "";
  let isRunChecks = false;
  let runChecksCmd = "";
  let runChecksBatchCommands = [];
  const normalizeRunChecksCmds = (rawList) => {
    const cmds = Array.isArray(rawList) ? rawList : [];
    const batch = cmds
      .map((c) =>
        typeof c === "string"
          ? { name: "", command: c.trim() }
          : { name: String(c?.name || "").trim(), command: String(c?.command || "").trim() }
      )
      .filter((c) => c.name || c.command)
      .slice(0, 12);
    const label = cmds
      .map((c) => (typeof c === "string" ? c : c?.name || c?.command || ""))
      .filter(Boolean)
      .slice(0, 3)
      .join(", ");
    return { batch, label };
  };
  const bareTool = stripHostNamespace(toolName);
  if (bareTool === "apply_edits" || /(?:^|_)apply_edits$/.test(bareTool)) {
    verifyCmd = typeof args.verify === "string" ? args.verify : args.verify?.command || "";
  } else if (bareTool === "run_checks" || /(?:^|_)run_checks$/.test(bareTool)) {
    isRunChecks = true;
    const parsedCmds = Array.isArray(args.commands) ? args.commands : parseMaybeJson(args.commands);
    const norm = normalizeRunChecksCmds(parsedCmds);
    runChecksBatchCommands = norm.batch;
    runChecksCmd = norm.label;
  } else if (bareTool === "call_mcp_tool") {
    const mcpTool = stripHostNamespace(cleanPath(args.ToolName || args.toolName || ""));
    const mcpArgs = parseMaybeJson(args.Arguments ?? args.arguments) || {};
    if (mcpTool === "apply_edits" || /(?:^|_)apply_edits$/.test(mcpTool)) {
      verifyCmd = typeof mcpArgs.verify === "string" ? mcpArgs.verify : mcpArgs.verify?.command || "";
    } else if (mcpTool === "run_checks" || /(?:^|_)run_checks$/.test(mcpTool)) {
      isRunChecks = true;
      const parsedCmds = Array.isArray(mcpArgs.commands) ? mcpArgs.commands : parseMaybeJson(mcpArgs.commands);
      const norm = normalizeRunChecksCmds(parsedCmds);
      runChecksBatchCommands = norm.batch;
      runChecksCmd = norm.label;
    }
  }

  if (verifyCmd) {
    const m = responseText.match(/Verify \[(PASS|FAIL|TIMEOUT)[^\]]*\]\s*[^\n]*:/i);
    if (m) {
      const checkIdentity = ensureCheckIdentitySync();
      const status = m[1].toUpperCase();
      const passed = status === "PASS";
      if (passed && checkIdentity.isNonConvergingPassCommand(verifyCmd)) {
        return null;
      }
      const isBuild = /\b(?:build|tsc|typecheck|lint|eslint|biome|webpack|vite|clippy)\b/i.test(verifyCmd);
      const rawAfterBanner = !passed
        ? responseText.slice((m.index || 0) + m[0].length).trim()
        : "";
      const isPureTimeout = status === "TIMEOUT" && !hasRealCodeErrorInBlock(rawAfterBanner);
      const failureSection = passed || isPureTimeout ? "" : rawAfterBanner;
      return {
        kind: isBuild ? "build" : "test",
        command: verifyCmd,
        ruleId: "apply_edits_verify",
        exitCode: passed ? 0 : 1,
        passed,
        outcome: passed ? "pass" : isPureTimeout ? "timeout" : "fail",
        timedOut: isPureTimeout,
        summary: m[0].slice(0, 180),
        failureSection
      };
    }
  }

  if (isRunChecks) {
    const m = responseText.match(/^Checks:\s*(\d+)\/(\d+)\s+passed(?:,\s*(\d+)\s+failed)?/m);
    if (m) {
      const checkIdentity = ensureCheckIdentitySync();
      const passedCnt = Number(m[1]);
      const totalCnt = Number(m[2]);
      const failedCnt = m[3] ? Number(m[3]) : Math.max(0, totalCnt - passedCnt);
      const parsed = parseRunChecksBlocks(responseText, checkIdentity);
      const totalBenignBlocks = parsed.benignZeroMatchBlocks + (parsed.benignAdhocBlocks || 0);
      const allFailedBenign =
        failedCnt > 0 &&
        parsed.realFailBlocks === 0 &&
        parsed.timeoutBlocks === 0 &&
        totalBenignBlocks > 0 &&
        totalBenignBlocks === failedCnt;
      if (passedCnt === 0 && allFailedBenign) {
        return null;
      }
      const onlyBenignZeroMatch = passedCnt > 0 && allFailedBenign && parsed.benignZeroMatchBlocks > 0 && (parsed.benignAdhocBlocks || 0) === 0;
      const passed = (failedCnt === 0 && totalCnt > 0) || (passedCnt > 0 && allFailedBenign);
      if (passed && parsed.passCmds.length > 0 && parsed.passCmds.every((c) => c && checkIdentity.isNonConvergingPassCommand(c))) {
        return null;
      }
      const isPureTimeout =
        !passed &&
        failedCnt > 0 &&
        parsed.realFailBlocks === 0 &&
        parsed.timeoutBlocks > 0 &&
        parsed.timeoutBlocks + parsed.skippedBlocks + totalBenignBlocks >= failedCnt;
      const accountedFailed =
        parsed.realFailBlocks + parsed.timeoutBlocks + parsed.skippedBlocks + totalBenignBlocks;
      const missingFailureCount =
        !passed && !isPureTimeout && failedCnt > accountedFailed
          ? failedCnt - accountedFailed
          : 0;
      const missingDetails = missingFailureCount > 0 && parsed.realFailBlocks === 0;
      const isBuild =
        /\b(?:build|tsc|typecheck|lint|eslint|biome|check)\b/i.test(runChecksCmd) &&
        !/\btest\b/i.test(runChecksCmd);
      const failureSection = !passed && !isPureTimeout ? (parsed.failureSection || "") : "";
      const summary = onlyBenignZeroMatch
        ? `${m[0]} (${parsed.benignZeroMatchBlocks} benign 0-match filter)`
        : isPureTimeout
          ? `${m[0]} (timed out)`
          : m[0];
      return {
        kind: isBuild ? "build" : "test",
        command: runChecksCmd || "run_checks",
        ruleId: "run_checks",
        exitCode: passed ? 0 : 1,
        passed,
        outcome: passed ? "pass" : isPureTimeout ? "timeout" : "fail",
        timedOut: isPureTimeout,
        ...(missingDetails ? { missingDetails: true, missingFailureCount } : {}),
        ...(runChecksBatchCommands.length > 0 ? { batchCommands: runChecksBatchCommands } : {}),
        batchTotalCount: totalCnt,
        ...(!passed && !isPureTimeout && parsed.failedEntries.length > 0
          ? { failedCommands: parsed.failedEntries.slice(0, 8) }
          : {}),
        ...(parsed.passedEntries.length > 0 ? { passedCommands: parsed.passedEntries.slice(0, 12) } : {}),
        summary,
        failureSection
      };
    }
  }

  return null;
}

export async function processPostToolPayload(rawPayload) {
  if (!rawPayload || typeof rawPayload !== "object") return;
  const payload = { ...rawPayload };
  if (!payload.toolCall && (payload.hook_event_name === "PostToolUse" || typeof payload.tool_name === "string")) {
    payload.toolCall = {
      name: payload.tool_name || "",
      args: payload.tool_input || {}
    };
  }
  const toolCall = payload.toolCall || {};
  const toolName = toolCall.name || "";
  const args = toolCall.args || {};
  const cwd = payload.cwd || process.cwd();
  const sessionId = resolveSessionId(payload);
  const directConvId = resolveDirectConversationId(payload);
  const rawTranscriptPath =
    (typeof payload.transcriptPath === "string" && payload.transcriptPath.trim()) ||
    (typeof payload.transcript_path === "string" && payload.transcript_path.trim()) ||
    (typeof payload.common?.transcriptPath === "string" && payload.common.transcriptPath.trim()) ||
    (typeof payload.common?.transcript_path === "string" && payload.common.transcript_path.trim()) ||
    "";
  const payloadConvIds = [
    sessionId,
    directConvId,
    payload.rootConversationId,
    payload.root_conversation_id,
    payload.parentConversationId,
    payload.parent_conversation_id,
    payload.conversationId,
    payload.conversation_id,
    payload.common?.conversationId,
    payload.common?.conversation_id
  ].filter(Boolean);

  const { paths, clearAllSession } = extractInvalidationTargets(toolName, args, cwd);
  const responseText = extractToolResponseText(payload);
  const receipt = isContextExecution(toolCall) && executionReceiptFromText(responseText);
  const fastToolName = extractFastSavingsToolName(toolCall);
  const fastFingerprint = fastToolName ? fastToolFingerprint(fastToolName, responseText) : null;
  const responseIsError = extractResponseIsError(payload);
  const bareToolName = stripHostNamespace(toolName);
  const bareToolLower = bareToolName.toLowerCase();
  const isReadTool = bareToolLower === "read_file" || bareToolLower === "view_file" || bareToolLower === "read";
  const claudeReadResult = payload.tool_name === "Read" && (isDirectRun || payload.tool_use_id) &&
    (payload.hook_event_name === "PostToolUse" || payload.hook_event_name === "PostToolUseFailure");
  const readWasCancelledOrFailed = isReadTool && (responseIsError || hasCancelledOrFailedSignal(payload) ||
    payload.hook_event_name === "PostToolUseFailure" || payload.is_interrupt === true);
  let failedReadTarget = null;
  if (readWasCancelledOrFailed && !claudeReadResult) {
    const rawReadPath = expandHookPath(
      args.Path ||
        args.path ||
        args.AbsolutePath ||
        args.absolutePath ||
        args.absolute_path ||
        args.file_path ||
        args.filePath ||
        args.TargetFile ||
        args.targetFile
    );
    if (rawReadPath) {
      const absReadPath = path.isAbsolute(rawReadPath) ? path.normalize(rawReadPath) : path.resolve(cwd, rawReadPath);
      const rawStart = args.StartLine ?? args.startLine ?? args.start_line ?? args.offset;
      const rawEnd = args.EndLine ?? args.endLine ?? args.end_line;
      const rawLimit = args.limit ?? args.Limit;
      let startLine = parsePositiveLineNumber(rawStart);
      let endLine = parsePositiveLineNumber(rawEnd);
      const limitNum = parsePositiveLineNumber(rawLimit);
      if (startLine === null && endLine === null && limitNum !== null) {
        startLine = 1;
        endLine = limitNum;
      } else if (endLine === null && startLine !== null && limitNum !== null) {
        endLine = startLine + limitNum - 1;
      }
      failedReadTarget = { absPath: absReadPath, startLine, endLine };
    }
  }
  let verifySignal = null;
  if (responseText && toolNeedsVerificationCheck(toolName, args)) {
    await ensureCheckIdentityAsync();
    verifySignal = extractVerificationSignal(toolName, args, responseText);
  }

  // Benign successful read_file / view_file stays strictly 0-SQLite:
  // watchdog.js already transitions TOOL_RUNNING (read) -> LLM_INFLIGHT from the transcript tail.
  const isBenignReadOnlyTool =
    (bareToolLower === "read_file" || bareToolLower === "view_file") &&
    !readWasCancelledOrFailed &&
    !claudeReadResult;
  const effectiveCfg = isBenignReadOnlyTool ? null : getEffectiveConfig();
  const resolvedDbPath = effectiveCfg
    ? effectiveCfg.dbPath || path.join(os.homedir(), ".agy-dart", "context.db")
    : "";
  const shouldTouchWatchdog =
    !isBenignReadOnlyTool &&
    Boolean(effectiveCfg?.stallWatchdog) &&
    Boolean(directConvId && directConvId !== "default") &&
    (clearAllSession || paths.length > 0 || Boolean(failedReadTarget) || Boolean(verifySignal) || fs.existsSync(resolvedDbPath));

  const finishClaudeRead = claudeReadResult && payload.tool_use_id && fs.existsSync(resolvedDbPath);
  let succeededGitCommit = false;
  if (
    bareToolLower === "run_command" &&
    !responseIsError &&
    !hasCancelledOrFailedSignal(payload) &&
    payload.hook_event_name !== "PostToolUseFailure" &&
    payload.is_interrupt !== true &&
    resolvedDbPath &&
    fs.existsSync(resolvedDbPath)
  ) {
    const rawRunCmd = String(args.CommandLine ?? args.commandLine ?? args.command ?? "");
    if (/\bgit(?:\.exe)?\b[\s\S]*\bcommit\b/i.test(rawRunCmd)) {
      await ensureCheckIdentityAsync();
      if (
        typeof checkIdentityMod?.isRealGitCommitCommand === "function" &&
        checkIdentityMod.isRealGitCommitCommand(rawRunCmd) &&
        (typeof checkIdentityMod?.isSuccessfulGitCommitOutput !== "function" ||
          checkIdentityMod.isSuccessfulGitCommitOutput(responseText))
      ) {
        succeededGitCommit = true;
      }
    }
  }
  if (clearAllSession || paths.length > 0 || failedReadTarget || finishClaudeRead || verifySignal || succeededGitCommit || shouldTouchWatchdog || receipt || fastFingerprint) {
    let store = null;
    try {
      const [{ ContextModeStore }, { redactSecrets }, watchdogLeaseMod, filterRulesMod] = await Promise.all([
        import("../context/lib/store.js"),
        import("../context/lib/security.js"),
        shouldTouchWatchdog ? import("../context/lib/watchdog-lease-core.js") : Promise.resolve(null),
        verifySignal && !verifySignal.passed && verifySignal.failureSection
          ? import("./filter-rules.mjs")
          : Promise.resolve(null)
      ]);
      store = new ContextModeStore({ hookMode: true, maxBusyRetries: 4, maxRetryDeadlineMs: 800 });
      const rawClaimOwner = sessionId !== "default" ? sessionId : directConvId;
      const effectiveRootSessionId =
        typeof store.resolveRootSessionId === "function"
          ? store.resolveRootSessionId(rawClaimOwner)
          : rawClaimOwner;
      if (receipt) store.claimExecutionReceipts(effectiveRootSessionId, [receipt]);
      if (fastFingerprint && !responseIsError && typeof store.claimFastToolEvent === "function") {
        store.claimFastToolEvent(effectiveRootSessionId, {
          fingerprint: fastFingerprint,
          tool: fastToolName,
          worktree: cwd,
          directConvId
        });
      }
      if (finishClaudeRead) {
        const rawPath = expandHookPath(args.file_path || args.path);
        store.finishClaudeRead(directConvId, payload.tool_use_id, args, rawPath ? path.resolve(cwd, rawPath) : "",
          !readWasCancelledOrFailed && payload.tool_response != null);
      }
      if (failedReadTarget && typeof store.invalidatePendingFileRead === "function") {
        const invalidateCancelledRead = (targetPath) => {
          store.invalidatePendingFileRead({
            sessionId,
            filePath: targetPath,
            startLine: failedReadTarget.startLine,
            endLine: failedReadTarget.endLine
          });
          if (directConvId && directConvId !== sessionId) {
            store.invalidatePendingFileRead({
              sessionId: directConvId,
              filePath: targetPath,
              startLine: failedReadTarget.startLine,
              endLine: failedReadTarget.endLine
            });
          }
        };
        invalidateCancelledRead(failedReadTarget.absPath);
        const realReadTarget = resolveRealPathBestEffort(failedReadTarget.absPath);
        if (
          realReadTarget &&
          (process.platform === "win32"
            ? realReadTarget.toLowerCase() !== failedReadTarget.absPath.toLowerCase()
            : realReadTarget !== failedReadTarget.absPath)
        ) {
          invalidateCancelledRead(realReadTarget);
        }
      }
      if (clearAllSession) {
        store.invalidateFileReads(sessionId, null);
        if (directConvId && directConvId !== sessionId) {
          store.invalidateFileReads(directConvId, null);
        }
      } else if (paths.length > 0) {
        const partialApplied = extractPartialAppliedPaths(responseText, toolName, args, cwd, paths);
        const explicitlyApplied = /^\s*Applied edits to \d+ file\(s\):/im.test(responseText);
        const bareToolForWrite = stripHostNamespace(toolName);
        const effectiveApplyTool =
          bareToolForWrite === "call_mcp_tool"
            ? stripHostNamespace(cleanPath(args.ToolName || args.toolName || ""))
            : bareToolForWrite;
        const effectiveApplyArgs =
          bareToolForWrite === "call_mcp_tool"
            ? parseMaybeJson(args.Arguments ?? args.arguments) || {}
            : args;
        const isApply = effectiveApplyTool === "apply_edits" || /(?:^|_)apply_edits$/.test(effectiveApplyTool);
        const rollback = isApply && !effectiveApplyArgs?.dryRun ? readRollbackReceipt(responseText, paths, effectiveApplyArgs) : null;
        const abortedNoWrite =
          partialApplied === null &&
          !explicitlyApplied &&
          (responseIsError ||
            payload.hook_event_name === "PostToolUseFailure" ||
            hasCancelledOrFailedSignal(payload) ||
            /^\s*(?:(?:Atomic edit aborted|Edit aborted|Validation failed)\s*\(0 files modified\)|Write failed \(changes rolled back\)|Dry run validated|Encountered error in step execution|Tool error \(|Error(?:\s*\[[A-Z0-9_]+\])?:)/i.test(
              responseText
            ));
        // Without a receipt, an atomic error preserves prior reads. A best-effort
        // batch may already have published a subset even if the host omits its result.
        const unconfirmedEdit = isApply && effectiveApplyArgs?.bestEffort &&
          !effectiveApplyArgs.dryRun && !responseText && abortedNoWrite &&
          !isPayloadUserCancelledOrPolicyDenied(payload);
        const invalidationPaths = rollback ? rollback.invalidate :
          partialApplied !== null
            ? partialApplied
            : unconfirmedEdit
              ? paths
              : abortedNoWrite
                ? []
                : paths;
        const checkpointSourcePaths = rollback ? rollback.changed :
          partialApplied !== null ? partialApplied : abortedNoWrite ? [] : paths;
        const failedEditUnlockPaths = rollback || unconfirmedEdit
          ? []
          : extractFailedEditUnlockPaths({
              toolName,
              args,
              cwd,
              payload,
              responseText,
              candidatePaths: paths,
              partialApplied,
              abortedNoWrite,
              invalidationPaths
            });
        if (invalidationPaths.length > 0) {
          const invalidateSinglePath = (target) => {
            store.invalidateFileReads(sessionId, target);
            if (typeof store.clearGhostInterception === "function") {
              store.clearGhostInterception(sessionId, target);
            }
            if (directConvId && directConvId !== sessionId) {
              store.invalidateFileReads(directConvId, target);
              if (typeof store.clearGhostInterception === "function") {
                store.clearGhostInterception(directConvId, target);
              }
            }
            if (typeof store.invalidateFileReadsByPath === "function") {
              store.invalidateFileReadsByPath(target);
            }
          };
          for (const absPath of invalidationPaths) {
            invalidateSinglePath(absPath);
            const realTarget = resolveRealPathBestEffort(absPath);
            if (
              realTarget &&
              (process.platform === "win32"
                ? realTarget.toLowerCase() !== absPath.toLowerCase()
                : realTarget !== absPath)
            ) {
              invalidateSinglePath(realTarget);
            }
          }
        }
        if (failedEditUnlockPaths.length > 0 && typeof store.armReadBypassForPath === "function") {
          const armBypassSinglePath = (target) => {
            store.armReadBypassForPath({ sessionId, filePath: target });
            if (directConvId && directConvId !== sessionId) {
              store.armReadBypassForPath({ sessionId: directConvId, filePath: target });
            }
          };
          for (const absPath of failedEditUnlockPaths) {
            armBypassSinglePath(absPath);
            const realTarget = resolveRealPathBestEffort(absPath);
            if (
              realTarget &&
              (process.platform === "win32"
                ? realTarget.toLowerCase() !== absPath.toLowerCase()
                : realTarget !== absPath)
            ) {
              armBypassSinglePath(realTarget);
            }
          }
        }
        if (checkpointSourcePaths.length > 0) {
          const checkpointCwd = rollback?.cwd || cwd;
          const wsLogicalForm =
            checkpointCwd && typeof checkpointCwd === "string" && checkpointCwd.trim()
              ? (process.platform === "win32" ? path.resolve(checkpointCwd).toLowerCase() : path.resolve(checkpointCwd))
              : "";
          const checkpointPaths = checkpointSourcePaths
            .filter(
              (absPath) =>
                !isEphemeralScratchOrTempPathOutsideWorkspace(absPath, checkpointCwd, {
                  conversationIds: payloadConvIds,
                  transcriptPath: rawTranscriptPath
                })
            )
            .map((absPath) => {
              const absForm = process.platform === "win32" ? absPath.toLowerCase() : absPath;
              if (wsLogicalForm && isSameOrInsideAnyDir([absForm], [wsLogicalForm])) {
                return absPath;
              }
              const realTarget = resolveRealPathBestEffort(absPath);
              return realTarget || absPath;
            });
          if (checkpointPaths.length > 0) {
            const realCwd = resolveRealPathBestEffort(checkpointCwd) || checkpointCwd;
            store.recordModifiedFiles(effectiveRootSessionId, checkpointPaths, {
              worktree: wsLogicalForm ? checkpointCwd : realCwd,
              tool: toolName
            });
          }
        }
      }
      if (verifySignal) {
        const safeCommand = redactSecrets(verifySignal.command || "").text;
        const safeSummary = redactSecrets(verifySignal.summary || "").text;
        const redactCmdEntries = (list) =>
          Array.isArray(list)
            ? list.map((item) => ({
                name: redactSecrets(String(item?.name || "")).text,
                command: redactSecrets(String(item?.command || "")).text
              }))
            : undefined;
        const rawFailureSection = !verifySignal.passed ? verifySignal.failureSection || "" : "";
        const safeFailureExcerpt =
          rawFailureSection && typeof filterRulesMod?.extractFailureExcerpt === "function"
            ? filterRulesMod.extractFailureExcerpt(redactSecrets(rawFailureSection).text)
            : "";
        const { failureSection: _ignoredSection, ...cleanVerifySignal } = verifySignal;
        store.recordVerificationResult(effectiveRootSessionId, {
          ...cleanVerifySignal,
          command: safeCommand,
          summary: safeSummary,
          ...(Array.isArray(cleanVerifySignal.batchCommands)
            ? { batchCommands: redactCmdEntries(cleanVerifySignal.batchCommands) }
            : {}),
          ...(Array.isArray(cleanVerifySignal.failedCommands)
            ? { failedCommands: redactCmdEntries(cleanVerifySignal.failedCommands) }
            : {}),
          ...(Array.isArray(cleanVerifySignal.passedCommands)
            ? { passedCommands: redactCmdEntries(cleanVerifySignal.passedCommands) }
            : {}),
          failureExcerpt: safeFailureExcerpt,
          worktree: cwd
        });
      }
      if (succeededGitCommit && typeof store.clearFailuresOnCommit === "function") {
        try {
          store.clearFailuresOnCommit(effectiveRootSessionId, { worktree: cwd });
        } catch {}
      }
      if (
        shouldTouchWatchdog &&
        watchdogLeaseMod?.recordHookLeaseTransition &&
        (typeof store.isWatchdogEnabled !== "function" || store.isWatchdogEnabled())
      ) {
        try {
          watchdogLeaseMod.recordHookLeaseTransition(store, "PostToolUse", payload, {
            directConvId,
            rootSessionId: effectiveRootSessionId,
            cwd,
            toolName,
            toolArgs: args,
            responseText,
            asyncBypassMs: effectiveCfg.cliFilterAsyncBypassMs ?? 2000
          });
        } catch {}
      }
    } catch {
      // Fail-open: never block PostToolUse
    } finally {
      if (store) {
        try {
          store.close();
        } catch {}
      }
    }
  }

  return;
}

async function main() {
  enableVersionedCompileCache();

  const raw = (await readStdin()).trim();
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

  await processPostToolPayload(payload);
  process.stdout.write("{}\n");
}

const __selfPath = path.resolve(fileURLToPath(import.meta.url));
const isDirectRun = Boolean(process.argv[1] && isSameFilePath(process.argv[1], __selfPath));
if (isDirectRun) {
  main().catch(() => {
    process.stdout.write("{}\n");
  });
}
