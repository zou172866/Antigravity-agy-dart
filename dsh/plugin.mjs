/**
 * agy-dart native DeepSeek Harness (DSH) Cordis plugin.
 * Thin Go-backed Cordis adapter with zero local JS module dependencies —
 * uses only Node built-ins to bridge DSH `tools/pre-execute`, `tools/execute`,
 * `tools/result`, and `ctx.systemPrompt` to the `agy-dart` Go binary.
 */
import { execFile } from "node:child_process";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

export const name = "agy-dart";
export const inject = ["tools"];

export const DSH_ROUTING_PROMPT = [
  "# agy-dart tool routing",
  "Prefer agy-dart MCP tools when available:",
  "- `mcp__agy_dart_fast__*`: batch queries via `batch_search`; outline large files via `read_slices({ outlines })` before ranged `read`; multi-file edits + verify via `apply_edits`; short checks via `run_checks`.",
  "- `mcp__agy_dart_context__*`: filter >16 KB logs/JSON/CSV/API output via `ctx_execute`; index long docs/URLs once via `ctx_index` then query via `ctx_search`; restore checkpoints after compaction via `ctx_resume`."
].join("\n");

const PRE_GUARD_TOOLS = new Set(["read", "bash", "pwsh"]);
const POST_TRACK_RE =
  /^(?:edit|write|apply_patch|str_replace_editor|bash|pwsh|mcp_+agy[-_]dart_(?:fast|context)_+(?:apply_edits|run_checks|read_slices|batch_search|ctx_resume|ctx_execute|ctx_index|ctx_batch))$/i;
const MAX_SESSION_WATERMARKS = 256;
const SURFACE_PROBE_LIMIT = 4;
const COMPACT_KIND_RE = /compact[-_]?checkpoint/i;
const COMPACT_MARKER_RE = /<compacted-by-mbsf>|<compacted-summary>/i;
const HOOK_TIMEOUT_MS = 5000;

const PLUGIN_DIR = path.dirname(fileURLToPath(import.meta.url));

function resolveGoBinary() {
  const envBin = typeof process.env.AGY_DART_BIN === "string" ? process.env.AGY_DART_BIN.trim() : "";
  if (envBin) {
    if (fs.existsSync(envBin)) return envBin;
    if (!envBin.includes("/") && !envBin.includes("\\")) return envBin;
  }

  const exeName = process.platform === "win32" ? "agy-dart.exe" : "agy-dart";
  const localBin = path.resolve(PLUGIN_DIR, "..", "bin", exeName);
  if (fs.existsSync(localBin)) return localBin;

  const pathEnv = typeof process.env.PATH === "string" ? process.env.PATH : "";
  const candidates = process.platform === "win32" ? ["agy-dart.exe", "agy-dart"] : ["agy-dart"];
  for (const dir of pathEnv.split(path.delimiter)) {
    if (!dir) continue;
    for (const candidate of candidates) {
      const full = path.join(dir, candidate);
      try {
        if (fs.statSync(full).isFile()) return full;
      } catch {}
    }
  }

  return null;
}

function runGoHook(subcommand, payload) {
  const bin = resolveGoBinary();
  if (!bin) return Promise.resolve(null);

  return new Promise((resolve) => {
    try {
      const child = execFile(
        bin,
        ["hook", subcommand],
        {
          timeout: HOOK_TIMEOUT_MS,
          windowsHide: true,
          maxBuffer: 1024 * 1024
        },
        (err, stdout) => {
          if (err) {
            resolve(null);
            return;
          }
          const raw = String(stdout || "").trim();
          if (!raw) {
            resolve(null);
            return;
          }
          try {
            resolve(JSON.parse(raw));
          } catch {
            resolve(null);
          }
        }
      );
      child.on("error", () => resolve(null));
      if (child.stdin) {
        child.stdin.on("error", () => {});
        child.stdin.end(JSON.stringify(payload ?? {}));
      }
    } catch {
      resolve(null);
    }
  });
}

function resolveSessionId(exec) {
  return (
    exec?.agent?.session?.id ||
    exec?.session?.id ||
    exec?.agent?.sessionId ||
    exec?.agent?.id ||
    exec?.sessionId ||
    "dsh-default"
  );
}

function parseOptionalInt(val) {
  if (val === undefined || val === null || val === "" || typeof val === "boolean") return null;
  const n = Number(val);
  return Number.isFinite(n) ? Math.floor(n) : null;
}

function extractCompactTextHead(val) {
  if (!val) return "";
  if (typeof val === "string") return val.slice(0, 256);
  if (Array.isArray(val)) {
    for (let i = 0; i < Math.min(2, val.length); i++) {
      const part = val[i];
      if (typeof part === "string" && part) return part.slice(0, 256);
      if (part && typeof part === "object") {
        const t = part.text ?? part.content;
        if (typeof t === "string" && t) return t.slice(0, 256);
      }
    }
    return "";
  }
  if (typeof val === "object") {
    const t = val.text ?? val.content;
    if (typeof t === "string") return t.slice(0, 256);
  }
  return "";
}

function isSystemSurfaceNode(node, ev) {
  const candidates = [ev, node];
  for (const obj of candidates) {
    if (!obj || typeof obj !== "object") continue;
    const type = typeof obj.type === "string" ? obj.type.trim().toLowerCase() : "";
    const kind = typeof obj.kind === "string" ? obj.kind.trim().toLowerCase() : "";
    const role = typeof obj.role === "string" ? obj.role.trim().toLowerCase() : "";
    const srcKind = typeof obj.source?.kind === "string" ? obj.source.kind.trim().toLowerCase() : "";
    if (
      type === "system/message" ||
      kind === "system/message" ||
      role === "system" ||
      srcKind === "system" ||
      srcKind === "system/message"
    ) {
      return true;
    }
  }
  return false;
}

function isCompactCheckpointNode(node, ev) {
  const candidates = [ev, node];
  for (const obj of candidates) {
    if (!obj || typeof obj !== "object") continue;
    for (const tag of [obj.type, obj.kind, obj.tag, obj.source?.kind, obj.source?.type]) {
      if (typeof tag === "string" && COMPACT_KIND_RE.test(tag)) {
        return true;
      }
    }
    for (const field of [obj.content, obj.text, obj.message?.content, obj.payload?.content, obj.payload?.text]) {
      const head = extractCompactTextHead(field);
      if (head && COMPACT_MARKER_RE.test(head)) {
        return true;
      }
    }
  }
  return false;
}

/**
 * Pure O(1) DSH surface compaction watermark sampler (strictly avoids `snapshotEvents()`).
 * Inspects at most the first 4 surface nodes via `session.surface.nodes` and `session.eventAt(seq)`.
 */
export function detectSurfaceCompaction(session, prevWatermark = null) {
  try {
    const nodes = session?.surface?.nodes;
    if (!nodes || typeof nodes.length !== "number" || nodes.length < 0) {
      return { compacted: false, watermark: null, reason: null };
    }
    const surfaceLen = nodes.length;
    const limit = Math.min(SURFACE_PROBE_LIMIT, surfaceLen);
    const hasEventAt = typeof session?.eventAt === "function";

    let firstNonSystemSeq = null;
    let lastCheckpointSeq = null;

    for (let i = 0; i < limit; i++) {
      const node = nodes[i];
      let seq =
        typeof node === "number"
          ? parseOptionalInt(node)
          : parseOptionalInt(node?.seq ?? node?.eventSeq ?? node?.id);
      let ev = null;
      if (hasEventAt && seq !== null) {
        try {
          ev = session.eventAt(seq);
        } catch {
          ev = null;
        }
      }
      if (!ev && node && typeof node === "object" && node.event && typeof node.event === "object") {
        ev = node.event;
      }
      if (seq === null && ev && typeof ev === "object") {
        seq = parseOptionalInt(ev.seq ?? ev.eventSeq ?? ev.id);
      }

      if (firstNonSystemSeq === null && !isSystemSurfaceNode(node, ev)) {
        firstNonSystemSeq = seq;
      }
      if (isCompactCheckpointNode(node, ev)) {
        const cpSeq = seq !== null ? seq : i;
        if (lastCheckpointSeq === null || cpSeq > lastCheckpointSeq) {
          lastCheckpointSeq = cpSeq;
        }
      }
    }

    const watermark = { firstNonSystemSeq, lastCheckpointSeq, surfaceLen };
    if (!prevWatermark || typeof prevWatermark !== "object") {
      return { compacted: false, watermark, reason: null };
    }

    if (
      watermark.firstNonSystemSeq !== null &&
      prevWatermark.firstNonSystemSeq !== null &&
      watermark.firstNonSystemSeq > prevWatermark.firstNonSystemSeq
    ) {
      return { compacted: true, watermark, reason: "first_non_system_advanced" };
    }
    if (
      watermark.lastCheckpointSeq !== null &&
      (prevWatermark.lastCheckpointSeq === null || watermark.lastCheckpointSeq > prevWatermark.lastCheckpointSeq)
    ) {
      return { compacted: true, watermark, reason: "checkpoint_advanced" };
    }
    if (
      typeof prevWatermark.surfaceLen === "number" &&
      prevWatermark.surfaceLen - watermark.surfaceLen >= 2
    ) {
      return { compacted: true, watermark, reason: "surface_shrunk" };
    }

    return { compacted: false, watermark, reason: null };
  } catch {
    return { compacted: false, watermark: null, reason: null };
  }
}

function getOrCreateSessionState(cache, sessionId) {
  let state = cache.get(sessionId);
  if (!state) {
    if (cache.size >= MAX_SESSION_WATERMARKS) {
      const oldestKey = cache.keys().next().value;
      if (oldestKey !== undefined) cache.delete(oldestKey);
    }
    state = { watermark: null, lastTurn: null, lastStep: null };
    cache.set(sessionId, state);
  }
  return state;
}

function resolveCwd(ctx, exec) {
  const session = exec?.agent?.session;
  try {
    const wd = typeof ctx.get === "function" ? ctx.get("workingDirectory") : ctx.workingDirectory;
    if (wd && session && typeof wd.get === "function") {
      const dir = wd.get(session);
      if (typeof dir === "string" && dir.trim()) return dir;
    }
  } catch {}
  const headerCwd = session?.header?.cwd || exec?.agent?.cwd || exec?.cwd;
  return typeof headerCwd === "string" && headerCwd.trim() ? headerCwd : process.cwd();
}

function extractResultText(result) {
  if (!result) return "";
  if (typeof result === "string") return result;
  if (Array.isArray(result.content)) {
    return result.content
      .map((block) => (block && typeof block.text === "string" ? block.text : ""))
      .filter(Boolean)
      .join("\n");
  }
  if (typeof result.error?.message === "string") return result.error.message;
  return "";
}

export function apply(ctx, config = {}) {
  const pendingCommandRewrites = new WeakMap();
  const sessionStates = new Map();

  function checkAndHandleCompaction(sessionId, session) {
    try {
      if (!sessionId || !session) return false;
      const state = getOrCreateSessionState(sessionStates, sessionId);
      const { compacted, watermark } = detectSurfaceCompaction(session, state.watermark);
      if (watermark) {
        state.watermark = watermark;
      }
      return compacted;
    } catch {
      return false;
    }
  }

  if (config?.injectRoutingPrompt !== false && typeof ctx.inject === "function") {
    ctx.inject(["systemPrompt"], (inner) => {
      if (typeof inner?.systemPrompt?.section !== "function") return;
      inner.systemPrompt.section({
        name: "agy-dart:routing",
        order: 950,
        interpolate: false,
        text: DSH_ROUTING_PROMPT
      });
    });
  }

  ctx.on("agent/pre-step", async (stepCtx, next) => {
    try {
      const session = stepCtx?.agent?.session || stepCtx?.session || null;
      const sessionId = resolveSessionId(stepCtx);
      const state = getOrCreateSessionState(sessionStates, sessionId);
      const step = parseOptionalInt(stepCtx?.step ?? stepCtx?.stepIndex ?? stepCtx?.stepNumber);
      const turn = parseOptionalInt(
        stepCtx?.turn ?? stepCtx?.turnIndex ?? stepCtx?.turnNumber ?? stepCtx?.agent?.turn
      );

      checkAndHandleCompaction(sessionId, session);

      if (turn !== null) state.lastTurn = turn;
      if (step !== null) state.lastStep = step;
    } catch {
      // Fail-open: never interfere with DSH step execution
    }
    return typeof next === "function" ? next() : undefined;
  });

  let pendingPostWork = Promise.resolve();

  ctx.on("tools/pre-execute", async (exec, next) => {
    try {
      await pendingPostWork;
    } catch {}
    const toolName = String(exec?.name || "");
    if (!PRE_GUARD_TOOLS.has(toolName.toLowerCase())) {
      return next();
    }
    try {
      const sessionId = resolveSessionId(exec);
      checkAndHandleCompaction(sessionId, exec?.agent?.session || exec?.session || null);
      const verdict = await runGoHook("pre-tool-use", {
        hook_event_name: "PreToolUse",
        session_id: sessionId,
        cwd: resolveCwd(ctx, exec),
        tool_name: toolName,
        tool_input: exec.arguments || {}
      });
      const hookOut = verdict?.hookSpecificOutput;
      if (hookOut?.permissionDecision === "deny" || verdict?.decision === "deny") {
        return {
          kind: "deny",
          reason: hookOut?.permissionDecisionReason || verdict?.reason || "[agy-dart] tool call denied"
        };
      }
      const updated = hookOut?.updatedInput || verdict?.overwrite;
      const rewritten =
        typeof updated?.command === "string"
          ? updated.command
          : typeof updated?.CommandLine === "string"
            ? updated.CommandLine
            : null;
      if (rewritten !== null) {
        pendingCommandRewrites.set(exec, rewritten);
      }
    } catch {
      // Fail-open: never block DSH tools on internal guard error
    }
    return next();
  });

  ctx.on("tools/execute", async (exec, next) => {
    const rewrittenCommand = pendingCommandRewrites.get(exec);
    if (rewrittenCommand === undefined) {
      return next();
    }
    pendingCommandRewrites.delete(exec);
    const originalArgs = exec.arguments;
    try {
      exec.arguments = Object.freeze({ ...originalArgs, command: rewrittenCommand });
      return await next();
    } finally {
      exec.arguments = originalArgs;
    }
  });

  ctx.on("tools/result", (exec, result) => {
    const toolName = String(exec?.name || "");
    const isFailedRead =
      toolName.toLowerCase() === "read" &&
      Boolean(result?.isError || result?.cancelled || result?.aborted);
    if (!POST_TRACK_RE.test(toolName) && !isFailedRead) return;
    const sessionId = resolveSessionId(exec);
    const cwd = resolveCwd(ctx, exec);
    const snapshotArgs =
      exec?.arguments && typeof exec.arguments === "object" ? { ...exec.arguments } : {};
    const toolOutput = extractResultText(result);
    const isError = Boolean(result?.isError);
    const cancelled = Boolean(result?.cancelled || result?.aborted);
    pendingPostWork = pendingPostWork
      .then(() =>
        runGoHook("post-tool-use", {
          hook_event_name: "PostToolUse",
          session_id: sessionId,
          cwd,
          tool_name: toolName,
          tool_input: snapshotArgs,
          tool_output: toolOutput,
          is_error: isError,
          cancelled
        })
      )
      .catch(() => {});
  });
}
