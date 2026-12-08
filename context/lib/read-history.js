import fs from "node:fs";
import path from "node:path";
import { createHash } from "node:crypto";
import { deduplicateTranscriptSteps, extractLatestCompactionEvent, extractStepTokenUsage, isSubagentStep, parseExplicitStepIndex } from "./cache-analyzer.js";
import { isSafeConversationId, resolveConversationBrainDir, resolveConversationOwnedFile } from "./cache/transcript-locator.js";
import { isWorkspacePathIgnored, loadAntigravityIgnore } from "./ignore-rules.js";
import { createOutputPemFilter } from "./output-pem-filter.js";
import { detectSensitiveFile, redactSecrets } from "./security.js";
import { extractMatchCenteredSnippetWithMeta, normalizeWorktreePathForMatch } from "./store/fts.js";

// A native read delivers at most 46 KB and Fast at most 8.8 KB. Allow JSON
// escaping and host metadata. An oversized/malformed record breaks call pairing.
const MAX_RECORD = 1024 * 1024;
async function* transcriptSteps(handle, size) {
  if (!size) return;
  const parts = [];
  let length = 0;
  let offset = 0;
  const parse = () => {
    if (length > MAX_RECORD) return null;
    try {
      const raw = Buffer.concat(parts, length);
      return { step: JSON.parse(raw.toString("utf8")), raw, offset };
    }
    catch { return null; }
  };
  for await (const buf of handle.createReadStream({ start: 0, end: size - 1, autoClose: false })) {
    for (let start = 0; start < buf.length;) {
      const newline = buf.indexOf(10, start);
      const end = newline === -1 ? buf.length : newline;
      length += end - start;
      if (length <= MAX_RECORD) parts.push(buf.subarray(start, end));
      if (newline === -1) break;
      yield parse();
      offset += length + 1;
      parts.length = 0;
      length = 0;
      start = end + 1;
    }
  }
  if (length) yield parse();
}

function objectArgs(value) {
  if (typeof value !== "string") return value || {};
  try { return JSON.parse(value) || {}; } catch { return {}; }
}

const fastReads = new Set(["read_slices", "mcp_agy-dart_fast_read_slices", "mcp__agy-dart_fast__read_slices"]);

function declaredTargets(call) {
  let name = call?.name;
  let args = objectArgs(call?.args ?? call?.arguments ?? call?.input);
  if (name === "call_mcp_tool") {
    if ((args.ServerName ?? args.serverName) !== "agy-dart_fast" ||
        (args.ToolName ?? args.toolName) !== "read_slices") return null;
    name = "read_slices";
    args = objectArgs(args.Arguments ?? args.arguments);
  }
  if (name === "read_file" || name === "view_file") {
    return { name, cwd: args.cwd, paths: [args.Path ?? args.AbsolutePath ?? args.path ?? args.filePath ?? args.absolutePath ?? args.file_path] };
  }
  if (!fastReads.has(name)) return null;
  const paths = [];
  for (const field of ["lineRanges", "outlines", "slices"]) {
    if (args[field] == null) continue;
    const raw = args[field];
    const list = typeof raw === "string" && raw.trimStart().startsWith("[") ? objectArgs(raw) : raw;
    for (const item of Array.isArray(list) ? list : [list]) {
      if (field === "lineRanges") paths.push(typeof item === "string" && /^(.*):\s*[Ll]?\d+(?:\s*[-,]\s*[Ll]?\d+)*\s*$/.exec(item)?.[1]);
      else paths.push(field === "slices" ? item?.path : item);
    }
  }
  return { name: "read_slices", cwd: args.cwd, paths };
}

function visibleTargets(targets, cwd, ignore) {
  if (!targets?.paths.length || (targets.cwd && (typeof targets.cwd !== "string" || path.relative(cwd, targets.cwd)))) return null;
  const relative = [];
  for (const raw of targets.paths) {
    if (typeof raw !== "string" || !raw.trim() || /[\x00-\x1f]/.test(raw) || /^[\\/]{2}/.test(raw) ||
        /(?:^|[\\/])\.\.(?:[\\/]|$)/.test(raw) || (!path.isAbsolute(raw) && path.win32.isAbsolute(raw)) ||
        raw.startsWith("~") || detectSensitiveFile(raw).sensitive) return null;
    const resolved = path.resolve(cwd, raw);
    const rel = path.relative(cwd, resolved);
    if (!rel || rel === ".." || rel.startsWith(".." + path.sep) || path.isAbsolute(rel) ||
        /(?:^|[\\/])\.(?:git|gemini|ssh|gnupg|aws)(?:[\\/]|$)/i.test(rel) ||
        detectSensitiveFile(resolved).sensitive || isWorkspacePathIgnored(ignore, cwd, resolved)) return null;
    // Never read the named file. Reject redirects, including a symlinked
    // ancestor of a since-deleted file. Only the tool's returned range is used.
    let check = resolved;
    while (path.relative(cwd, check)) {
      try {
        if (fs.lstatSync(check, { throwIfNoEntry: false })?.isSymbolicLink()) return null;
      } catch { return null; }
      const parent = path.dirname(check);
      if (parent === check) return null;
      check = parent;
    }
    relative.push(rel);
  }
  return relative;
}

function failed(result) {
  if (!result || typeof result !== "object") return false;
  return result.error || result.success === false || Number(result.exit_code ?? result.exitCode ?? 0) !== 0 ||
    ["isError", "is_error", "aborted", "cancelled", "canceled", "is_interrupt", "isCancelled", "isCanceled",
      "is_cancelled", "is_canceled", "rejected", "denied", "interrupted", "failed"].some((key) => result[key] === true) ||
    [result.status, result.stop_reason, result.state, result.outcome, result.reason, result.code]
      .some((s) => /^(?:error|failed|failure|cancelled|canceled|aborted|denied|rejected|interrupted)$/i.test(s || ""));
}

function responseText(value) {
  return typeof value === "string" ? value : Array.isArray(value) ?
    value.filter((item) => item?.type === "text" && typeof item.text === "string").map((item) => item.text).join("\n") : value?.text;
}

function deliveredBody(step, target, cwd) {
  if ([step, step.result, step.content, step.toolResult, step.tool_result, step.toolResponse, step.tool_response].some(failed)) return "";
  const text = responseText(target.child ? target.summary : step.content ?? step.result?.content ?? step.text);
  if (typeof text !== "string" || !text.trim() ||
      /^(?:\s*(?:error(?:\s+in\b|:)|ENOENT\b|EACCES\b|permission denied\b|(?:tool|read|operation) (?:was )?(?:failed|cancelled|canceled|denied)\b))|(?:^## (?:Slice|Outline):[^\n]*\nERROR:)/im.test(text)) return "";
  const namedPaths = [step.file_path, step.filePath, step.absolutePath].filter((p) => typeof p === "string");
  if (target.name === "read_slices") {
    const headers = [...text.matchAll(/^## (?:Slice|Outline): ([^\r\n]+?) \(\d+ lines\)\r?$/gm)];
    if (!headers.length) return "";
    namedPaths.push(...headers.map((m) => m[1]));
  }
  if (namedPaths.some((p) => !target.paths.some((expected) => !path.relative(path.resolve(cwd, expected), path.resolve(cwd, p))))) return "";
  return redactSecrets(createOutputPemFilter().push(text, true), { force: true }).text;
}

// Without correlation IDs, a heading in arbitrary stdout or file content
// proves nothing. Require a host-typed result from Fast (or a Fast-only batch)
// and the actual top-level renderer framing. Match against every original call,
// including consumed or excluded calls, so elimination cannot fabricate a link.
function anonymousFastCall(step, calls, cwd) {
  const typedFast = fastReads.has(step.tool_name);
  if (!typedFast && step.type !== "TOOL_RESULT") return -1;
  const targets = calls.map(declaredTargets);
  if (!typedFast && targets.some(t => t?.name !== "read_slices")) return -1;
  const text = responseText(step.content ?? step.result?.content ?? step.text);
  if (typeof text !== "string" || !text.startsWith("## ")) return -1;
  const lines = text.split(/\r?\n/);
  const reported = new Set();
  for (let i = 0; i < lines.length; i++) {
    if (i && !/^## (?:Slice|Outline):/.test(lines[i])) continue;
    const head = /^## (Slice|Outline): (.+) \((\d+) lines\)$/.exec(lines[i]);
    if (!head) return -1;
    const shown = head[2];
    if (/[\x00-\x1f\\]/.test(shown) || path.isAbsolute(shown) || path.win32.isAbsolute(shown) ||
        shown.split("/").some(part => !part || part === "." || part === "..")) return -1;
    if (head[1] === "Slice") {
      const range = /^--- L(\d+)-L(\d+) \(of (\d+)\) ---$/.exec(lines[i + 1] || "");
      const first = /^\s*(\d+): /.exec(lines[i + 2] || "");
      if (!range || !first || first[1] !== range[1] || range[3] !== head[3]) return -1;
    }
    reported.add(normalizeWorktreePathForMatch(path.resolve(cwd, shown)));
  }
  if (!reported.size) return -1;
  let match = -1;
  for (const [i,target] of targets.entries()) {
    if (target?.name !== "read_slices" || !target.paths.every(p => typeof p === "string" && p)) continue;
    const declared = new Set(target.paths.map(p => normalizeWorktreePathForMatch(path.resolve(cwd, p))));
    if (![...reported].every(p => declared.has(p))) continue;
    if (match !== -1 || declared.size !== reported.size) return -1;
    match = i;
  }
  return match;
}

const locations = [".system_generated/logs", ".system_generated", ""].flatMap((parent) =>
  ["transcript.jsonl", "transcript_full.jsonl"].map((name) => [...(parent ? parent.split("/") : []), name]));
const key = (id) => "read_history:" + id;
const digest = (...buffers) => {
  const hash = createHash("sha256");
  for (const buf of buffers) hash.update(buf);
  return hash.digest("hex");
};
export const workspaceKey = (cwd) => digest(normalizeWorktreePathForMatch(cwd));
const callId = (call) => call?.id ?? call?.tool_call_id ?? call?.toolCallId ?? call?.call_id;
const resultId = (step) => step.tool_call_id ?? step.call_id ?? step.toolCallId;
const ownedStep = (step, id) => step && !isSubagentStep(step) &&
  ![step.conversation_id, step.conversationId, step.session_id, step.sessionId].some((sid) => sid && sid !== id);

function ownedLog(dir, location) {
  if (!dir || !locations[location]) return null;
  const parts = locations[location];
  const file = resolveConversationOwnedFile(dir, parts);
  return file && !path.relative(path.join(dir.dir, ...parts), file.path) ? file : null;
}

// Resolve ownership on both sides of open. Some Windows path-based stat
// implementations report dev=0 while the handle returns the volume serial.
// Both the indexed identity and every byte read come from the verified handle.
async function* openedLogs(dir, entries) {
  for (const entry of entries) {
    const file = ownedLog(dir, entry.location);
    if (!file) continue;
    let handle;
    try {
      handle = await fs.promises.open(file.path, fs.constants.O_RDONLY | (fs.constants.O_NOFOLLOW || 0));
      const stat = await handle.stat();
      const verified = ownedLog(dir, entry.location);
      if (!stat.isFile() || verified?.path !== file.path || file.stat.dev !== verified.stat.dev ||
          [file.stat, verified.stat].some(s => s.ino !== stat.ino || s.birthtimeMs !== stat.birthtimeMs ||
            (s.dev !== stat.dev && !(process.platform === "win32" && s.dev === 0)))) continue;
      yield { entry, handle, stat, pathStat: verified.stat };
    } catch { /* A rotated or inaccessible host artifact supplies no evidence. */ }
    finally { if (handle) await handle.close(); }
  }
}

function matchesSnapshot(log, stat) {
  return stat.dev === log.dev && stat.ino === log.ino && stat.birthtimeMs === log.birthtimeMs &&
    (stat.size > log.size || (stat.size === log.size && stat.mtimeMs === log.mtimeMs));
}

function launchedChild(call, result, conversationId) {
  const name = call?.name ?? call?.function?.name;
  if (!["invoke_subagent", "default_api:invoke_subagent", "default_api.invoke_subagent"].includes(name)) return null;
  if (callId(call) == null || resultId(result) !== callId(call) ||
      (result.tool_name && ![name, "invoke_subagent"].includes(result.tool_name))) return null;
  const envelope = result.tool_result ?? result.toolResult ?? result.result;
  const child = envelope?.conversationId ?? envelope?.conversation_id;
  if (!isSafeConversationId(child) || child !== child.trim() || child === conversationId || failed(call) || failed(result) || failed(envelope) ||
      /^(?:system|default|all|none|null|unknown|__unbound__)$/i.test(child)) return null;
  if ([envelope.parentConversationId, envelope.parent_conversation_id].some((p) => p && p !== conversationId)) return null;
  return child;
}

function hostDelivery(step, conversationId) {
  if (step?.type !== "SYSTEM_MESSAGE" || step.source !== "SYSTEM" || failed(step) || !ownedStep(step, conversationId) ||
      typeof step.content !== "string") return null;
  // Only a host message with its actual routing header can complete a launch.
  // USER_INPUT wrappers, arbitrary SYSTEM text and background-task IDs are excluded.
  let text = step.content.trim();
  if (text.startsWith("The following is a <SYSTEM_MESSAGE> not actually sent by the user.")) {
    const line = text.indexOf("\n");
    if (line < 0) return null;
    text = text.slice(line + 1).trim();
  }
  if (text.startsWith("<SYSTEM_MESSAGE>")) {
    if (!text.endsWith("</SYSTEM_MESSAGE>")) return null;
    text = text.slice("<SYSTEM_MESSAGE>".length, -"</SYSTEM_MESSAGE>".length).trim();
  }
  const header = /^\[Message\][ \t]+timestamp=(\S+)[ \t]+sender=([A-Za-z0-9._-]+)[ \t]+(?:priority=\S+[ \t]+)?content=([\s\S]+)$/.exec(text);
  // A concatenated envelope has no authenticated delimiter between a host
  // header and identical text quoted by a child. Do not assign it to one child.
  if (!header || !Number.isFinite(Date.parse(header[1])) || /\n[ \t]*\[Message\][ \t]+timestamp=/.test(header[3])) return null;
  return { child: header[2], summary: header[3] };
}

function deliveredReport(call, result, conversationId, message) {
  const child = launchedChild(call, result, conversationId);
  if (!child) return null;
  if (message) {
    const report = hostDelivery(message, conversationId);
    if (report?.child !== child) return null;
    return { name: "subagent report", ...report, paths: [], call: callId(call) };
  }
  const summary = (result.tool_result ?? result.toolResult ?? result.result)?.summary;
  if (typeof summary !== "string" || !summary.trim()) return null;
  // A rendered reply is authoritative about what reached the parent. A
  // structured TOOL_RESULT can also deliver a summary without a text mirror.
  const shown = result.content ?? result.text;
  if (shown == null && result.type !== "TOOL_RESULT") return null;
  if (shown != null) {
    const text = Array.isArray(shown) ? shown.filter((v) => v?.type === "text").map((v) => v.text).join("\n") :
      typeof shown === "string" ? shown : shown?.text;
    if (typeof text !== "string" || !text.includes(summary)) return null;
  }
  return { name: "subagent report", child, summary, paths: [], call: callId(call) };
}

function visibleCall(planner, call, result, options, message = null) {
  if (failed(planner) || failed(call) || failed(result)) return null;
  if ([planner.cwd, result.cwd, message?.cwd].some((p) => p && (typeof p !== "string" || path.relative(options.cwd, p)))) return null;
  const report = deliveredReport(call, result, options.conversationId, message);
  if (report) return { ...report, relative: !planner.cwd && !result.cwd && !message?.cwd };
  if (message) return null;
  const targets = declaredTargets(call);
  if (!targets || (result.tool_name && ![call.name, targets.name].includes(result.tool_name))) return null;
  if ([planner.cwd, result.cwd, targets.cwd].some((p) => p && (typeof p !== "string" || path.relative(options.cwd, p)))) return null;
  const paths = visibleTargets(targets, options.cwd, options.ignore);
  if (!paths) return null;
  return { name: targets.name, paths, relative: !targets.cwd && !planner.cwd && !result.cwd && targets.paths.some((p) => !path.isAbsolute(p)) };
}

// Only retain usage measurements while streaming. The diagnostic normalizer
// coalesces draft/final copies of the same planner turn before detecting a drop.
function measuredTurn(step, offset) {
  if (step.type !== "PLANNER_RESPONSE" || failed(step)) return null;
  const u = extractStepTokenUsage(step);
  if (!u.contextTokens) return null;
  return { type: step.type, step_index: parseExplicitStepIndex(step), created_at: step.created_at, model: step.model,
    input_tokens: u.inputTokens, cache_creation_tokens: u.cacheCreationTokens, offset,
    ...(u.cacheReadReported ? { cache_read_tokens: u.cacheReadTokens } : {}) };
}

function latestMeasuredBoundary(turns) {
  const first = new Map();
  for (const turn of turns) {
    if (turn.step_index != null && !first.has(turn.step_index)) first.set(turn.step_index, turn);
  }
  const normalized = deduplicateTranscriptSteps(turns).steps;
  let prev = null, activeModel = "", boundary = null;
  for (const turn of normalized) {
    if (prev && !(activeModel && turn.model && turn.model !== activeModel)) {
      const event = extractLatestCompactionEvent([prev, turn]);
      if (event?.kind === "compaction_bust" || event?.kind === "context_shrink") boundary = first.get(turn.step_index) || turn;
    }
    if (turn.model) activeModel = turn.model;
    prev = turn;
  }
  return boundary;
}

function readOccurrence(call, result, target, body) {
  const id = callId(call) ?? resultId(result);
  const timestamp = Date.parse(result.created_at);
  const time = Number.isFinite(timestamp) ? timestamp : null;
  const step = parseExplicitStepIndex(result);
  const anchor = id != null ? ["call", id] : time !== null ? ["time", time] : ["step", step];
  return { group: digest(JSON.stringify([target.name, target.paths, body, anchor])), time, step };
}

// Select identities before traversing either copy. In particular, the first
// occurrence of A in a shortened log may be the *second* A in the full log.
// A unique call ID or timestamp survives host renumbering. When that anchor
// recurs, use the most complete log's coordinates, never a partial copy's rank.
function reconcileOccurrences(files) {
  const groups = new Map();
  for (const file of files) {
    const local = new Map();
    for (const pair of file.pairs) {
      if (!pair.read) continue;
      const key = pair.read.group;
      if (!local.has(key)) local.set(key, []);
      local.get(key).push(pair);
    }
    for (const [key, entries] of local) {
      if (!groups.has(key)) groups.set(key, []);
      groups.get(key).push({ entries, full: locations[file.location].at(-1) === "transcript_full.jsonl" });
    }
  }
  for (const [key, copies] of groups) {
    const primary = copies.reduce((a, b) =>
      b.entries.length > a.entries.length || (b.entries.length === a.entries.length && b.full && !a.full) ? b : a).entries;
    const times = new Set();
    for (const {entries} of copies) for (const { read } of entries) {
      if (read.time !== null) times.add(read.time);
    }
    if (primary.length === 1 && times.size <= 1) {
      for (const {entries} of copies) entries[0].occurrence = key;
      continue;
    }
    const coordinates = new Map();
    const timeSlots = new Map();
    const primaryDated = primary.every(p => p.read.time !== null);
    for (const pair of primary) {
      const { time, step } = pair.read;
      const coordinate = JSON.stringify([key, time, step]);
      pair.occurrence = time === null && step === null ? key : digest(coordinate);
      coordinates.set(coordinate, pair.occurrence);
      if (time !== null) timeSlots.set(time, timeSlots.has(time) ? null : pair.occurrence);
    }
    for (const {entries:copy} of copies) {
      if (copy === primary) continue;
      for (const pair of copy) {
        const { time, step } = pair.read;
        const coordinate = JSON.stringify([key, time, step]);
        // The primary already proves every repeated equal-time occurrence.
        // Do not assign a sparse, possibly renumbered copy to any one of them.
        if (time !== null && timeSlots.has(time)) pair.occurrence = timeSlots.get(time);
        else if (coordinates.has(coordinate)) pair.occurrence = coordinates.get(coordinate);
        else if (time !== null && primaryDated) {
          pair.occurrence = digest(coordinate);
          timeSlots.set(time, pair.occurrence);
        } else pair.occurrence = null;
      }
    }
  }
}

// ctx_resume creates an offset index. It stores no path, tool arguments, returned text or query.
// A checkpoint in a compact sibling bounds the full log only when both supply host timestamps.
export async function prepareReadHistory(store, { conversationId, cwd, brainRoots, includeDefaultRoots, hasUserInstructions = false }) {
  const dir = resolveConversationBrainDir(conversationId, brainRoots, { includeDefaultRoots });
  const markerKey = key(conversationId);
  const previous = store.getTimedMeta(markerKey, null);
  const ws = workspaceKey(cwd);
  let old = null;
  try { old = previous ? JSON.parse(previous) : null; } catch {}
  let ambiguousWorkspace = Boolean(old?.ambiguousWorkspace || (old && old.ws !== ws));
  const files = [];
  let latestCheckpointTime = 0;
  const ignore = loadAntigravityIgnore(cwd);
  const entries = locations.map((_, location) => ({ location }));
  for await (const { entry: { location }, handle, stat } of openedLogs(dir, entries)) {
    const { dev, ino, birthtimeMs, size, mtimeMs } = stat;
    const log = { location, dev, ino, birthtimeMs, size, mtimeMs, boundary: -1, boundaryTime: 0, pairs: [] };
    const turns = [];
    const launches = new Map();
    let planner = null;
    let pending = [];
    let fileCheckpointTime = 0;
    for await (const record of transcriptSteps(handle, size)) {
      const step = record?.step;
      if (!ownedStep(step, conversationId)) { pending = []; continue; }
      if (typeof step.cwd === "string" && path.isAbsolute(step.cwd) && path.relative(cwd, step.cwd)) ambiguousWorkspace = true;
      const delivery = hostDelivery(step, conversationId);
      if (delivery) {
        const launch = launches.get(delivery.child);
        if (launch && (!step.cwd || (typeof step.cwd === "string" && !path.relative(cwd, step.cwd)))) {
          log.pairs.push({ time: Date.parse(step.created_at) || 0, relative: launch.relative && !step.cwd,
            ref: [...launch.ref, record.offset, record.raw.length, digest(record.raw)] });
        }
        pending = [];
        continue;
      }
      if (/^(?:CHECKPOINT|CONTEXT_(?:COMPACTION|RESET|SUMMARY)|CONVERSATION_SUMMARY)$/i.test(step.type)) {
        turns.length = 0;
        log.boundary = record.offset;
        log.boundaryTime = Date.parse(step.created_at) || 0;
        fileCheckpointTime = Math.max(fileCheckpointTime, log.boundaryTime);
      }
      if (step.type === "PLANNER_RESPONSE") {
        const turn = measuredTurn(step, record.offset);
        if (turn) turns.push(turn);
        planner = record;
        pending = Array.isArray(step.tool_calls) ? [...step.tool_calls.keys()] : [];
        continue;
      }
      if (!pending.length || !["GENERIC", "TOOL_RESULT"].includes(step.type)) { pending = []; continue; }
      const calls = planner.step.tool_calls;
      const id = resultId(step);
      const isUnnamedResult = step.type === "TOOL_RESULT" || Boolean(step.tool_name);
      let matches;
      if (id == null && calls.length > 1) {
        const index = anonymousFastCall(step, calls, cwd);
        if (!pending.includes(index)) continue;
        matches = [index];
      } else {
        matches = id == null
          ? (isUnnamedResult && callId(calls[0]) == null ? pending : [])
          : pending.filter((i) => callId(calls[i]) === id);
      }
      if (matches.length !== 1) { pending = []; continue; }
      const i = matches[0];
      pending = pending.filter((other) => other !== i);
      const declared = declaredTargets(calls[i]);
      if (typeof declared?.cwd === "string" && path.isAbsolute(declared.cwd) && path.relative(cwd, declared.cwd)) ambiguousWorkspace = true;
      const child = launchedChild(calls[i], step, conversationId);
      const launchOwned = child && !failed(planner.step) && [planner.step.cwd, step.cwd].every((p) => !p || (typeof p === "string" && !path.relative(cwd, p)));
      const target = visibleCall(planner.step, calls[i], step, { cwd, ignore, conversationId });
      if (!target && !launchOwned) continue;
      const ref = [planner.offset, planner.raw.length, record.offset, record.raw.length, i, digest(planner.raw, record.raw)];
      if (launchOwned) {
        // A child ID reported by two distinct parent calls cannot authenticate an asynchronous sender.
        const previous = launches.get(child);
        launches.set(child, previous === null || (previous && (previous.ref[0] !== ref[0] || previous.ref[4] !== i)) ? null :
          { ref, relative: !planner.step.cwd && !step.cwd });
      }
      const body = target && deliveredBody(step, target, cwd);
      if (body) {
        const read = target.child ? null : readOccurrence(calls[i], step, target, body);
        log.pairs.push({ time: Date.parse(step.created_at) || 0, relative: target.relative, read, ref });
      }
    }
    const measured = latestMeasuredBoundary(turns);
    if (measured) {
      log.boundary = measured.offset;
      log.boundaryTime = Date.parse(measured.created_at) || 0;
      fileCheckpointTime = Math.max(fileCheckpointTime, log.boundaryTime);
    }
    if (!matchesSnapshot(log, await handle.stat())) continue;
    latestCheckpointTime = Math.max(latestCheckpointTime, fileCheckpointTime);
    files.push(log);
  }
  for (const log of files) {
    const { boundary, boundaryTime } = log;
    log.pairs = log.pairs.filter(({ ref, time, relative }) => {
      if (ambiguousWorkspace && relative) return false;
      if ((ref[6] ?? ref[2]) < boundary) return true;
      return time > 0 && time < latestCheckpointTime &&
        (boundary < 0 || (boundaryTime > 0 && boundaryTime < latestCheckpointTime && time >= boundaryTime));
    });
  }
  reconcileOccurrences(files);
  const logs = files.filter(f => f.pairs.length).map(({ boundary, boundaryTime, pairs, ...identity }) => ({
    ...identity, refs: pairs.map(p => p.ref), occurrences: pairs.map(p => p.occurrence ?? null)
  }));
  if (!logs.length && !old && !hasUserInstructions) return false;
  store.setTimedMeta(markerKey, JSON.stringify({ ws, ambiguousWorkspace, fileIdentity: "fstat", logs, hasUserInstructions }));
  return logs.length > 0;
}

function readRecord(fd, offset, length) {
  if (!Number.isSafeInteger(offset) || offset < 0 || !Number.isSafeInteger(length) || length <= 0 || length > MAX_RECORD) return null;
  const buf = Buffer.allocUnsafe(length);
  return fs.readSync(fd, buf, 0, length, offset) === length ? buf : null;
}

async function* deliveredReads({ conversationId, cwd, brainRoots, includeDefaultRoots, marker }) {
  if (marker.ws !== workspaceKey(cwd)) return;
  const dir = resolveConversationBrainDir(conversationId, brainRoots, { includeDefaultRoots });
  const ignore = loadAntigravityIgnore(cwd);
  const seen = new Set();
  for await (const { entry: log, handle, stat, pathStat } of openedLogs(dir, marker.logs)) {
    try {
      if (!matchesSnapshot(log, stat)) {
        // Older Windows markers recorded a path-based dev of zero. Require
        // that both the old marker and the newly verified path still agree;
        // the open descriptor must independently match its size and timestamp.
        if (process.platform !== "win32" || Object.hasOwn(marker, "fileIdentity") ||
            log.dev !== 0 || pathStat.dev !== 0 || !matchesSnapshot(log, pathStat) ||
            stat.size !== pathStat.size || stat.mtimeMs !== pathStat.mtimeMs) continue;
      }
      const fd = handle.fd;
      for (const [n, ref] of log.refs.entries()) {
        const [startCall, lenCall, startReply, lenReply, i, proof, atMessage, lenMessage, messageProof] = ref;
        const a = readRecord(fd, startCall, lenCall);
        const b = readRecord(fd, startReply, lenReply);
        if (!a || !b || digest(a, b) !== proof) continue;
        const planner = JSON.parse(a.toString("utf8"));
        const result = JSON.parse(b.toString("utf8"));
        let delivery = result;
        if (atMessage !== undefined) {
          const msg = readRecord(fd, atMessage, lenMessage);
          if (!msg || digest(msg) !== messageProof) continue;
          delivery = JSON.parse(msg.toString("utf8"));
        }
        const target = visibleCall(planner, planner.tool_calls[i], result, { cwd, ignore, conversationId },
          delivery === result ? null : delivery);
        if (!target) continue;
        const body = deliveredBody(delivery, target, cwd);
        if (!body) continue;
        const origin = target.child ? { child: target.child, call: target.call } : target.paths;
        const legacySourceId = "read-history:" + digest(JSON.stringify([conversationId, marker.ws, origin, body]));
        const at = Date.parse(delivery.created_at);
        const stepIndex = parseExplicitStepIndex(delivery);
        let sourceId = legacySourceId;
        let groupSourceId = null;
        if (!target.child && log.occurrences) {
          const occurrence = log.occurrences[n];
          if (!occurrence) continue;
          const group = readOccurrence(planner.tool_calls[i], delivery, target, body).group;
          groupSourceId = "read-history:" + digest(JSON.stringify([legacySourceId, group]));
          sourceId = "read-history:" + digest(JSON.stringify([legacySourceId, occurrence]));
        }
        if (seen.has(sourceId)) continue;
        seen.add(sourceId);
        const when = Number.isFinite(at) ? new Date(at).toISOString() : "";
        const position = stepIndex !== null ? "step " + stepIndex : "";
        const source = target.child || redactSecrets(target.paths.join(", "), { force: true }).text;
        const contentLabel = "Pre-compaction " + target.name + " · " + source + " · historical content (occurrence unspecified)";
        const noOccurrence = !target.child && (!log.occurrences ||
          (!when && !position && callId(planner.tool_calls[i]) == null && resultId(result) == null));
        yield { sourceId, legacySourceId, groupSourceId, contentLabel, body, kind: target.child ? "subagent_report" : "read_history",
          label: noOccurrence ? contentLabel : ["Pre-compaction " + target.name, source, when, position].filter(Boolean).join(" · ") };
      }
    } catch { /* A rotated or incomplete host artifact is unavailable. */ }
  }
}

export async function searchReadHistory(options, { store, sourceId, queries, res, ord, contextChunks }) {
  const terms = (queries || []).map((q) => q.trim().toLowerCase());
  const skip = res ? Math.max(0, res.offset - res.totalMatches) : 0;
  let matchesSeen = 0;
  for await (const read of deliveredReads(options)) {
    const occurrenceAlias = sourceId && sourceId !== read.sourceId &&
      (sourceId === read.legacySourceId || sourceId === read.groupSourceId);
    if (sourceId && read.sourceId !== sourceId && !occurrenceAlias) continue;
    const label = occurrenceAlias ? read.contentLabel : read.label;
    const chunks = store.chunkContent(read.body, 3200);
    if (ord !== undefined) {
      if (ord >= chunks.length) return null;
      const radius = Math.min(3, Math.max(0, Math.trunc(Number(contextChunks)) || 0));
      const startOrd = Math.max(0, ord - radius);
      const endOrd = Math.min(chunks.length - 1, ord + radius);
      return { sourceId, label, kind: read.kind, ord, startOrd, endOrd, chunkCount: chunks.length,
        hasPrev: startOrd > 0, hasNext: endOrd + 1 < chunks.length,
        chunks: chunks.slice(startOrd, endOrd + 1).map((body, i) => ({ body, title: label, ord: startOrd + i })) };
    }
    for (const [i, body] of chunks.entries()) {
      const lower = body.toLowerCase();
      const matches = terms.filter((q) => lower.includes(q)).length;
      if (!matches) continue;
      matchesSeen++;
      if (matchesSeen <= skip || res.hits.length >= res.limit) continue;
      const { snippet, truncated } = extractMatchCenteredSnippetWithMeta(body, terms);
      res.hits.push({ sourceId: sourceId || read.sourceId, ord: i, title: label, rrfScore: 0, matches, snippet });
      res.truncatedHits.push(truncated);
    }
    if (sourceId) break;
  }
  if (res) res.totalMatches += matchesSeen;
  return null;
}
