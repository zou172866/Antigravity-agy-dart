/**
 * agy-dart native DeepSeek Harness (DSH) Cordis plugin.
 * Zero external dependencies — loaded directly from cordis.patch.yml by absolute path.
 * Bridges DSH native `tools/pre-execute`, `tools/execute`, `tools/result`, and
 * `ctx.systemPrompt` to the installed pure-Go `agy-dart hook` binary over stdin/stdout JSON.
 * Fails open on any missing binary, timeout, or parse error.
 */
import { execFile } from "node:child_process";
import { existsSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

export const name = "agy-dart";
export const inject = ["tools"];

const MODULE_DIR = path.dirname(fileURLToPath(import.meta.url));
const HOOK_TIMEOUT_MS = 5000;
const MAX_HOOK_STDOUT_BYTES = 1024 * 1024;

function resolveBinaryPath(config = {}) {
  if (typeof config?.binaryPath === "string" && config.binaryPath.trim()) {
    return config.binaryPath.trim();
  }
  const envBin = process.env.AGY_DART_BIN;
  if (typeof envBin === "string" && envBin.trim()) {
    return envBin.trim();
  }
  const exeName = process.platform === "win32" ? "agy-dart.exe" : "agy-dart";
  const bundledBin = path.resolve(MODULE_DIR, "..", "bin", exeName);
  if (existsSync(bundledBin)) {
    return bundledBin;
  }
  return exeName;
}

function invokeGo(bin, args, payload, timeoutMs = HOOK_TIMEOUT_MS) {
  return new Promise((resolve) => {
    let settled = false;
    const finish = (value) => {
      if (!settled) {
        settled = true;
        resolve(value);
      }
    };
    let child;
    try {
      child = execFile(
        bin,
        args,
        {
          timeout: timeoutMs,
          maxBuffer: MAX_HOOK_STDOUT_BYTES,
          windowsHide: true
        },
        (err, stdout) => {
          if (err || typeof stdout !== "string") {
            finish(null);
            return;
          }
          const trimmed = stdout.trim();
          if (!trimmed) {
            finish({});
            return;
          }
          try {
            const parsed = JSON.parse(trimmed);
            finish(parsed && typeof parsed === "object" ? parsed : null);
          } catch {
            finish(null);
          }
        }
      );
      child.on("error", () => finish(null));
      if (child.stdin) {
        child.stdin.on("error", () => {});
        child.stdin.end(JSON.stringify(payload));
      }
    } catch {
      finish(null);
    }
  });
}

export const DSH_ROUTING_PROMPT = [
  "# agy-dart tool routing",
  "Prefer agy-dart MCP tools when available:",
  "- `mcp__agy_dart_fast__*`: batch queries via `batch_search`; outline large files via `read_slices({ outlines })` before ranged `read`; multi-file edits + verify via `apply_edits`; short checks via `run_checks`.",
  "- `mcp__agy_dart_context__*`: filter >16 KB logs/JSON/CSV/API output via `ctx_execute`; index long docs/URLs once via `ctx_index` then query via `ctx_search`; restore checkpoints after compaction via `ctx_resume`."
].join("\n");

const PRE_GUARD_TOOLS = new Set(["read", "bash", "pwsh"]);
const POST_TRACK_RE =
  /^(?:edit|write|apply_patch|str_replace_editor|bash|pwsh|mcp_+agy[-_]dart_(?:fast|context)_+(?:apply_edits|run_checks|read_slices|batch_search|ctx_resume|ctx_execute|ctx_index|ctx_batch))$/i;
const SURFACE_PROBE_LIMIT = 4;
const COMPACT_KIND_RE = /compact[-_]?checkpoint/i;
const COMPACT_MARKER_RE = /<compacted-by-mbsf>|<compacted-summary>/i;

function hostSessionId(exec) {
  return exec?.agent?.session?.id || exec?.session?.id || exec?.agent?.sessionId || exec?.sessionId;
}

function resolveSessionId(exec) {
  return hostSessionId(exec) || exec?.agent?.id || "dsh-default";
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
  // DSH NEXT keeps the producer on the message inside the event, even
  // when the message itself has role "user".
  if (ev?.type === "user/message" && ev.data) return ev.data.source?.kind === "compact-checkpoint";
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

function resolveCwd(ctx, exec) {
  const session = exec?.agent?.session || exec?.session;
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

// Only direct user events belong to this session. Re-read them for each page
// so edits invalidate old lookups without persisting a copy of the chat.
function nativeMessages(session) {
  const start = session.inheritedEventCount ?? 0;
  const end = session.seq;
  if (!Number.isSafeInteger(start) || start < 0 || !Number.isSafeInteger(end) ||
      end < start || typeof session.eventAt !== "function") return null;
  const messages = [];
  let remaining = 256 * 1024;
  let i = end;
  while (i > start && end - i < 8192) {
    const event = session.eventAt(i - 1);
    if (!event) break;
    const msg = event.data;
    if (event.type === "user/message" && msg?.role === "user" && msg.source?.kind === "user") {
      const blocks = typeof msg.content === "string" ? [{ type: "text", text: msg.content }] : msg.content;
      if (!Array.isArray(blocks) || blocks.length > 256) break;
      const parts = [];
      for (const block of blocks) {
        if (block?.type !== "text") continue;
        if (typeof block.text !== "string") return null;
        remaining -= Buffer.byteLength(block.text) + 1;
        if (remaining < 0) break;
        parts.push(block.text);
      }
      if (remaining < 0) break;
      if (parts.length) messages.push(parts.join("\n"));
    }
    i--;
  }
  return { messages: messages.reverse(), incomplete: i > start };
}

async function recoverNative(bin, session, args, result, timeout) {
  try {
    const history = nativeMessages(session);
    if (!history) return result;
    let resume;
    if (result) {
      const content = result.value?.content ?? result.content;
      if (result.isError || content?.length !== 1 || content[0].type !== "text") return result;
      resume = JSON.parse(content[0].text);
      if (resume.sessionId !== session.id || resume.userConstraintLookup) return result;
    }
    if (typeof args.ord === "string" && /^\d+$/.test(args.ord)) args = { ...args, ord: Number(args.ord) };
    const data = await invokeGo(bin, ["--dsh-instructions"], { ...history, args, resume }, timeout);
    if (!data) return result;
    const content = [{ type: "text", text: JSON.stringify(data) }];
    const value = { ...result?.value, content };
    if (value.structuredContent) value.structuredContent = data;
    if (Buffer.byteLength(JSON.stringify(value)) > 8500) return result;
    return { ...result, isError: false, value, content };
  } catch {
    return result;
  }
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
  const binPath = resolveBinaryPath(config);
  const hookTimeoutMs =
    typeof config?.hookTimeoutMs === "number" && config.hookTimeoutMs > 0
      ? Math.floor(config.hookTimeoutMs)
      : HOOK_TIMEOUT_MS;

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
      const out = await invokeGo(
        binPath,
        ["hook", "pre-tool-use"],
        {
          hook_event_name: "PreToolUse",
          session_id: sessionId,
          cwd: resolveCwd(ctx, exec),
          tool_name: toolName,
          tool_input: exec.arguments || {}
        },
        hookTimeoutMs
      );
      const hso = out?.hookSpecificOutput;
      if (hso?.permissionDecision === "deny" || out?.decision === "deny") {
        return {
          kind: "deny",
          reason: hso?.permissionDecisionReason || out?.reason || "[agy-dart] tool call denied"
        };
      }
      const updatedCommand = hso?.updatedInput?.command ?? out?.overwrite?.command;
      if (typeof updatedCommand === "string" && updatedCommand !== exec?.arguments?.command) {
        pendingCommandRewrites.set(exec, updatedCommand);
      }
    } catch {
      // Fail-open: never block DSH tools on internal guard error
    }
    return next();
  });

  ctx.on("tools/execute", async (exec, next) => {
    const rewrittenCommand = pendingCommandRewrites.get(exec);
    const contextTool = /^mcp__agy_dart_context__(ctx_(?:resume|index|batch|search|execute|stats|purge))$/.exec(exec?.name)?.[1];
    if (rewrittenCommand === undefined && !contextTool) return next();
    pendingCommandRewrites.delete(exec);
    const originalArgs = exec.arguments;
    const ownRead = contextTool === "ctx_resume" ||
      (contextTool === "ctx_search" && originalArgs?.scope !== "all");
    const sessionId = hostSessionId(exec);
    if (contextTool && !sessionId && !ownRead) return next();
    try {
      if (contextTool) {
        await pendingPostWork;
        const args = { ...originalArgs };
        if (ownRead || !args.cwd) args.cwd = resolveCwd(ctx, exec);
        // The bundled MCP client forwards only name and arguments, without
        // session metadata. Bind reads and writes to the same ID as tools/result.
        if (ownRead || !args.sessionId || ["ctx_execute", "ctx_index", "ctx_batch"].includes(contextTool)) {
          if (sessionId) args.sessionId = sessionId;
          else delete args.sessionId;
        }
        exec.arguments = Object.freeze(args);
      } else {
        exec.arguments = Object.freeze({ ...originalArgs, command: rewrittenCommand });
      }
    } catch {
      return next();
    }
    try {
      const session = exec?.agent?.session || exec?.session;
      const args = exec.arguments;
      if (session?.id && contextTool === "ctx_search" && args.sourceId?.startsWith?.("user-instructions:dsh-") &&
          (!args.scope || args.scope === "session")) {
        const page = await recoverNative(binPath, session, args, null, hookTimeoutMs);
        if (page) return page;
      }
      const result = await next();
      if (session?.id && contextTool === "ctx_resume" && args.seq == null && result) {
        return await recoverNative(binPath, session, args, result, hookTimeoutMs);
      }
      return result;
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
    const isError = Boolean(result?.isError || result?.cancelled || result?.aborted);
    const exitCode = parseOptionalInt(result?.exitCode ?? result?.exit_code);
    const toolResponse = {
      output: toolOutput,
      is_error: isError
    };
    if (exitCode !== null) {
      toolResponse.exit_code = exitCode;
    }
    pendingPostWork = pendingPostWork
      .then(() =>
        invokeGo(
          binPath,
          ["hook", "post-tool-use"],
          {
            hook_event_name: "PostToolUse",
            session_id: sessionId,
            cwd,
            tool_name: toolName,
            tool_input: snapshotArgs,
            tool_response: toolResponse
          },
          hookTimeoutMs
        )
      )
      .catch(() => {});
  });
}
