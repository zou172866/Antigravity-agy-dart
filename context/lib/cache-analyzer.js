import { emptyHostIdleWakeups, idleWakeupMinutes } from "./idle-wakeup-guard.js";
import { computeStepCostUsd } from "./cache/profiles.js";
import {
  classifyCheckKind,
  clauseHasFilterStage,
  doesBatchPassResolveMissingFailure,
  doesPassResolveFailure,
  extractBatchCheckIdentities,
  extractCheckIdentity,
  extractCompoundPassIdentities,
  formatCheckDisplayName,
  getFailFastTrailingClauses,
  isAdhocInspectionRunCheckBlock,
  isConvergingVerifyCommand,
  isFilterTerminalCommand,
  isNonConvergingPassCommand,
  isPureSetupClause,
  isReadOnlyClause,
  isRealGitCommitCommand,
  isRealVerifyCommand,
  isSuccessfulGitCommitOutput,
  isZeroMatchFilterCommand,
  normalizeStageCommandHead,
  splitOutsideQuotes,
  splitShellClauses,
  stripCheckDurationSuffix,
  stripRunnerPrefix,
  unwrapQuotedWrapperArg
} from "./check-identity.js";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { sha256Hex, stableStringify } from "./stable-json.js";
import { redactSecrets } from "./security.js";
import {
  clearTranscriptScanCache,
  findPreferredTranscriptForConversation,
  findTranscriptForConversation,
  getAntigravityBrainRoots,
  isSafeConversationId,
  resolveConversationBrainDir,
  resolveConversationOwnedFile,
  resolveSiblingCompactTranscript
} from "./cache/transcript-locator.js";
import {
  deduplicateTranscriptSteps,
  estimateCalibratedTtl,
  extractStepMaxOutputTokens,
  extractStepMaxTokenLimit,
  extractStepTokenUsage,
  firstNonNeg,
  firstPosOrNonNeg,
  parseExplicitStepIndex,
  parsePositiveTokenLimit,
  parseTimeMs,
  parseTranscriptLines,
  toNonNegNum,
  TTL_CALIBRATION_MAX_AGE_MS,
  TTL_COLD_SAMPLE_MIN_SEC,
  TTL_SAMPLE_MAX_SEC,
  TTL_WARM_SAMPLE_MIN_SEC
} from "./cache/usage-normalizer.js";

import {
  DEFAULT_CACHE_TTL_SEC,
  CONTEXT_WARN_TOKENS,
  CONTEXT_CRITICAL_TOKENS,
  MIN_CACHEABLE_CONTEXT_TOKENS,
  BUST_DROP_RATIO,
  DEFAULT_CACHE_DISCOUNT_RATE,
  DEFAULT_INPUT_PRICE_PER_1M,
  DEFAULT_CACHE_WRITE_MULTIPLIER,
  DEFAULT_MEDIA_EST_TOKENS,
  HIGH_REASONING_SOFT_COMPACT_RATIO,
  MODEL_CACHE_PROFILES,
  resolveModelProfile,
  computeCacheWarmth,
  computeKeepalivePingTokenSplit,
  scheduleKeepAlivePings,
  isHighReasoningModel,
  roundUsd,
  estimateCostSavingsPct
} from "./cache/profiles.js";

export {
  DEFAULT_CACHE_TTL_SEC,
  CONTEXT_WARN_TOKENS,
  CONTEXT_CRITICAL_TOKENS,
  MIN_CACHEABLE_CONTEXT_TOKENS,
  BUST_DROP_RATIO,
  DEFAULT_CACHE_DISCOUNT_RATE,
  DEFAULT_INPUT_PRICE_PER_1M,
  DEFAULT_CACHE_WRITE_MULTIPLIER,
  DEFAULT_MEDIA_EST_TOKENS,
  HIGH_REASONING_SOFT_COMPACT_RATIO,
  MODEL_CACHE_PROFILES,
  resolveModelProfile,
  computeCacheWarmth,
  computeKeepalivePingTokenSplit,
  scheduleKeepAlivePings,
  isHighReasoningModel,
  estimateCostSavingsPct,
  clearTranscriptScanCache,
  findPreferredTranscriptForConversation,
  findTranscriptForConversation,
  getAntigravityBrainRoots,
  isSafeConversationId,
  resolveConversationBrainDir,
  resolveConversationOwnedFile,
  resolveSiblingCompactTranscript,
  deduplicateTranscriptSteps,
  estimateCalibratedTtl,
  extractStepMaxOutputTokens,
  extractStepMaxTokenLimit,
  extractStepTokenUsage,
  parseExplicitStepIndex,
  parseTranscriptLines,
  TTL_CALIBRATION_MAX_AGE_MS,
  stripCheckDurationSuffix,
  isAdhocInspectionRunCheckBlock,
  classifyCheckKind,
  formatCheckDisplayName,
  extractCheckIdentity,
  doesPassResolveFailure,
  extractCompoundPassIdentities,
  extractBatchCheckIdentities,
  doesBatchPassResolveMissingFailure,
  isRealVerifyCommand
};

const COMPOSITION_KEYS = Object.freeze([
  "user",
  "thinking",
  "assistant",
  "toolCalls",
  "fileReads",
  "toolResults",
  "media"
]);

const COMPOSITION_LABELS = Object.freeze({
  thinking: "Thinking",
  fileReads: "File Reads",
  toolResults: "Tool Outputs",
  assistant: "Assistant",
  user: "User",
  toolCalls: "Tool Calls",
  media: "Media"
});

const PRIMARY_AGENT_NAMES = new Set(["", "primary", "main", "antigravity", "default"]);

const WARN_WINDOW_RATIO = 0.65;
const CRITICAL_WINDOW_RATIO = 0.80;
const COLD_COMPACT_WINDOW_RATIO = 0.30;
const DELAY_HOT_WINDOW_RATIO = 0.15;
const TTL_PURE_COLD_MAX_CACHE_RATIO = 0.25;
const TTL_KEEPALIVE_STEP_RE = /\[agy-dart TTL(?:保活| Keepalive)(?:\s|\])/i;
const PRIOR_CONTEXT_MATCH_ENABLED_PROFILES = new Set(["gemini-4-512k"]);
const PRIOR_CONTEXT_MATCH_TAIL_SLACK = 2049;
const TAIL_TRUNCATED_STEP_ARRAYS = new WeakSet();
const SUBAGENT_STEP_TYPE_RE = /^SUBAGENT(?:_|$)/i;

/**
 * Fast bounded-memory tail reader for large transcript.jsonl files.
 * Reads maxBytes from the end of the file (automatically widening up to 2 MB if
 * the final JSONL step itself is larger than maxBytes, e.g. large tool dump or media).
 */
export function readTranscriptTail(filePath, maxBytes = 131072, options = {}) {
  if (!filePath) return [];
  const HARD_CAP_BYTES = 2 * 1024 * 1024;
  const minUsageSteps =
    Number.isFinite(Number(options?.minUsageSteps)) && Number(options.minUsageSteps) >= 1
      ? Math.floor(Number(options.minUsageSteps))
      : 1;
  let fd = null;
  try {
    const stat = fs.statSync(filePath);
    if (!stat.isFile() || stat.size === 0) return [];
    fd = fs.openSync(filePath, "r");

    let windowBytes = Math.min(stat.size, Math.max(4096, maxBytes));
    while (true) {
      const offset = stat.size - windowBytes;
      // Include the preceding byte so a record beginning exactly at offset survives.
      const start = Math.max(0, offset - 1);
      const buf = Buffer.allocUnsafe(stat.size - start);
      const bytesRead = fs.readSync(fd, buf, 0, buf.length, start);
      let text = buf.subarray(0, bytesRead).toString("utf8");
      if (offset > 0) {
        const firstNl = text.indexOf("\n");
        if (firstNl >= 0) {
          text = text.slice(firstNl + 1);
        } else {
          text = "";
        }
      }
      const steps = parseTranscriptLines(text, options);
      let primaryCtxSteps = 0;
      let totalUsageSteps = 0;
      for (const s of steps) {
        if (/^CHECKPOINT$/i.test(String(s?.type || ""))) continue;
        const u = extractStepTokenUsage(s);
        if (u.contextTokens > 0 || u.outputTokens > 0) {
          totalUsageSteps += 1;
          if (u.contextTokens > 0 && !isSubagentStep(s)) {
            primaryCtxSteps += 1;
          }
        }
      }
      const hasEnoughUsage =
        minUsageSteps <= 1
          ? totalUsageSteps >= 1
          : primaryCtxSteps >= minUsageSteps || (primaryCtxSteps === 0 && totalUsageSteps >= minUsageSteps);
      if (hasEnoughUsage || offset === 0 || windowBytes >= HARD_CAP_BYTES) {
        if (offset > 0) {
          TAIL_TRUNCATED_STEP_ARRAYS.add(steps);
        }
        return steps;
      }
      windowBytes = Math.min(stat.size, Math.min(HARD_CAP_BYTES, windowBytes * 4));
    }
  } catch {
    return [];
  } finally {
    if (fd !== null) {
      try {
        fs.closeSync(fd);
      } catch {}
    }
  }
}

function sliceUtf16HeadTail(str, maxChars = 4096) {
  if (typeof str !== "string" || str.length <= maxChars) return str;
  const half = Math.max(256, Math.floor(maxChars / 2));
  let headEnd = half;
  if (headEnd > 0 && headEnd < str.length) {
    const code = str.charCodeAt(headEnd - 1);
    if (code >= 0xd800 && code <= 0xdbff) headEnd -= 1;
  }
  let tailStart = str.length - half;
  if (tailStart > 0 && tailStart < str.length) {
    const code = str.charCodeAt(tailStart);
    if (code >= 0xdc00 && code <= 0xdfff) tailStart += 1;
  }
  return `${str.slice(0, headEnd)}\n...[truncated]...\n${str.slice(tailStart)}`;
}

function compactFieldPayloadForCache(val, maxFieldChars) {
  if (typeof val === "string") {
    if (val.length <= maxFieldChars) return { changed: false, value: val };
    return { changed: true, value: sliceUtf16HeadTail(val, maxFieldChars) };
  }
  if (Array.isArray(val)) {
    let anyChanged = false;
    const compacted = val.map((item) => {
      if (typeof item === "string" && item.length > maxFieldChars) {
        anyChanged = true;
        return sliceUtf16HeadTail(item, maxFieldChars);
      }
      if (item && typeof item === "object") {
        if (typeof item.text === "string" && item.text.length > maxFieldChars) {
          anyChanged = true;
          return { ...item, text: sliceUtf16HeadTail(item.text, maxFieldChars) };
        }
        if (typeof item.data === "string" && item.data.length > 1024) {
          anyChanged = true;
          const { data, ...rest } = item;
          return {
            ...rest,
            bytes: rest.bytes ?? rest.size ?? rest.byteSize ?? rest.byte_size ?? Buffer.byteLength(data, "utf8")
          };
        }
      }
      return item;
    });
    return anyChanged ? { changed: true, value: compacted } : { changed: false, value: val };
  }
  if (val && typeof val === "object") {
    if (typeof val.text === "string" && val.text.length > maxFieldChars) {
      return { changed: true, value: { ...val, text: sliceUtf16HeadTail(val.text, maxFieldChars) } };
    }
    try {
      const serialized = JSON.stringify(val);
      if (serialized.length > maxFieldChars) {
        return { changed: true, value: sliceUtf16HeadTail(serialized, maxFieldChars) };
      }
    } catch {}
  }
  return { changed: false, value: val };
}

function compactOversizedStepForCache(step, maxFieldChars = 4096) {
  if (!step || typeof step !== "object") return step;
  const typeUpper = String(step.type || "").trim().toUpperCase();
  let cloned = null;
  const ensureClone = () => {
    if (!cloned) cloned = { ...step };
    return cloned;
  };
  if (typeUpper === "GENERIC" || typeUpper === "TOOL_RESULT") {
    let anyPayloadCompacted = false;
    let origMeasure = null;
    let origContentBytes = null;
    for (const k of ["content", "output", "result"]) {
      if (step[k] === undefined || step[k] === null) continue;
      const res = compactFieldPayloadForCache(step[k], maxFieldChars);
      if (res.changed) {
        if (!origMeasure) {
          origMeasure = estimateTextTokens(extractStepText(step.content ?? step.output ?? step.result));
          origContentBytes =
            typeof step.content === "string"
              ? Buffer.byteLength(step.content, "utf8")
              : origMeasure.bytes;
        }
        ensureClone()[k] = res.value;
        anyPayloadCompacted = true;
      }
    }
    if (anyPayloadCompacted && origMeasure) {
      const dst = ensureClone();
      dst._origPayloadBytes = origMeasure.bytes;
      dst._origPayloadEstTokens = origMeasure.estTokens;
      dst._origContentBytes = origContentBytes;
    }
  }
  if (Array.isArray(step.media) && step.media.length > 0) {
    let anyHeavyMedia = false;
    const compactMedia = step.media.map((item) => {
      if (item && typeof item === "object" && typeof item.data === "string" && item.data.length > 1024) {
        anyHeavyMedia = true;
        const { data, ...rest } = item;
        return {
          ...rest,
          bytes: rest.bytes ?? rest.size ?? rest.byteSize ?? rest.byte_size ?? Buffer.byteLength(data, "utf8")
        };
      }
      return item;
    });
    if (anyHeavyMedia) {
      ensureClone().media = compactMedia;
    }
  }
  return cloned || step;
}

function buildOversizedToolResultStub(headBuf, totalLineBytes) {
  if (!headBuf || headBuf.length === 0 || totalLineBytes <= 0) return null;
  const headStr = headBuf.toString("utf8");
  const typeMatch = headStr.match(/"type"\s*:\s*"(GENERIC|TOOL_RESULT)"/i);
  if (!typeMatch) return null;
  const stub = {
    type: typeMatch[1].toUpperCase(),
    content: "",
    _origPayloadBytes: totalLineBytes,
    _origPayloadEstTokens: Math.max(1, Math.ceil(totalLineBytes / 4)),
    _origContentBytes: totalLineBytes,
    _oversizedStub: true
  };
  const idxMatch = headStr.match(/"(?:step_index|stepIndex|step_idx|stepIdx)"\s*:\s*(\d+)/);
  if (idxMatch) {
    const idxNum = Number(idxMatch[1]);
    if (Number.isSafeInteger(idxNum) && idxNum >= 0) stub.step_index = idxNum;
  }
  const callIdMatch = headStr.match(/"(?:tool_call_id|call_id|toolCallId)"\s*:\s*"([^"\\]{1,128})"/);
  if (callIdMatch) stub.tool_call_id = callIdMatch[1];
  const toolNameMatch = headStr.match(/"(?:tool_name|toolName|tool|name)"\s*:\s*"([^"\\]{1,128})"/);
  if (toolNameMatch) stub.tool_name = toolNameMatch[1];
  const createdMatch = headStr.match(/"created_at"\s*:\s*"([^"\\]{1,64})"/);
  if (createdMatch) stub.created_at = createdMatch[1];
  const subIdMatch = headStr.match(/"(?:subagent_id|subagentId)"\s*:\s*"([^"\\]{1,128})"/);
  if (subIdMatch) stub.subagent_id = subIdMatch[1];
  const agentNameMatch = headStr.match(/"agent_name"\s*:\s*"([^"\\]{1,128})"/);
  if (agentNameMatch) stub.agent_name = agentNameMatch[1];
  return stub;
}

/**
 * Bounded-memory chunked full-file JSONL reader for large (>2 MiB) transcripts when no
 * sibling compact `transcript.jsonl` is available. Scans raw 64 KiB Buffers along newline
 * boundaries (preserving multi-byte UTF-8), retains full fidelity on all PLANNER_RESPONSE /
 * control steps, and compacts oversized GENERIC/TOOL_RESULT bodies & media base64 payloads.
 */
export function readTranscriptFullLight(
  filePath,
  {
    maxFileBytes = 32 * 1024 * 1024,
    maxToolResultLineBytes = 32768,
    maxSingleLineBytes = 2 * 1024 * 1024,
    maxCompactedFieldChars = 4096
  } = {}
) {
  const empty = {
    ok: false,
    reason: "invalid_path",
    steps: [],
    fileSize: 0,
    linesRead: 0,
    compactedLines: 0,
    skippedOversizedLines: 0
  };
  if (!filePath || typeof filePath !== "string") return empty;
  const fileCap =
    Number.isFinite(Number(maxFileBytes)) && Number(maxFileBytes) >= 4096
      ? Math.floor(Number(maxFileBytes))
      : 32 * 1024 * 1024;
  const toolLineCap =
    Number.isFinite(Number(maxToolResultLineBytes)) && Number(maxToolResultLineBytes) >= 1024
      ? Math.floor(Number(maxToolResultLineBytes))
      : 32768;
  const singleLineCap =
    Number.isFinite(Number(maxSingleLineBytes)) && Number(maxSingleLineBytes) >= 8192
      ? Math.floor(Number(maxSingleLineBytes))
      : 2 * 1024 * 1024;
  const fieldCharsCap =
    Number.isFinite(Number(maxCompactedFieldChars)) && Number(maxCompactedFieldChars) >= 512
      ? Math.floor(Number(maxCompactedFieldChars))
      : 4096;

  let fd = null;
  try {
    const stat = fs.statSync(filePath);
    if (!stat.isFile()) return { ...empty, reason: "not_a_file" };
    if (stat.size === 0) {
      return {
        ok: true,
        reason: null,
        steps: [],
        fileSize: 0,
        linesRead: 0,
        compactedLines: 0,
        skippedOversizedLines: 0
      };
    }
    if (stat.size > fileCap) {
      return { ...empty, reason: "exceeds_cap", fileSize: stat.size };
    }

    fd = fs.openSync(filePath, "r");
    const CHUNK_SIZE = 65536;
    const OVERSIZED_HEAD_SAMPLE_BYTES = 4096;
    const chunkBuf = Buffer.allocUnsafe(CHUNK_SIZE);
    const steps = [];
    let linesRead = 0;
    let compactedLines = 0;
    let skippedOversizedLines = 0;
    let lineParts = [];
    let lineBytes = 0;
    let lineOversized = false;
    let oversizedHeadBuf = null;
    let oversizedTotalBytes = 0;

    const flushLine = () => {
      if (lineOversized) {
        linesRead += 1;
        skippedOversizedLines += 1;
        const stub = buildOversizedToolResultStub(oversizedHeadBuf, oversizedTotalBytes);
        if (stub) {
          compactedLines += 1;
          steps.push(stub);
        }
        lineParts = [];
        lineBytes = 0;
        lineOversized = false;
        oversizedHeadBuf = null;
        oversizedTotalBytes = 0;
        return;
      }
      if (lineBytes === 0) {
        lineParts = [];
        return;
      }
      linesRead += 1;
      const rawBuf = lineParts.length === 1 ? lineParts[0] : Buffer.concat(lineParts, lineBytes);
      lineParts = [];
      lineBytes = 0;
      let end = rawBuf.length;
      if (end > 0 && rawBuf[end - 1] === 0x0d) end -= 1;
      if (end === 0) return;
      const lineStr = rawBuf.subarray(0, end).toString("utf8").trim();
      if (!lineStr) return;
      try {
        const parsed = JSON.parse(lineStr);
        if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) return;
        if (end > toolLineCap) {
          const compacted = compactOversizedStepForCache(parsed, fieldCharsCap);
          if (compacted !== parsed) compactedLines += 1;
          steps.push(compacted);
        } else {
          steps.push(parsed);
        }
      } catch {
        // Ignore partial or malformed lines
      }
    };

    let bytesOffset = 0;
    while (bytesOffset < stat.size) {
      const n = fs.readSync(fd, chunkBuf, 0, Math.min(CHUNK_SIZE, stat.size - bytesOffset), bytesOffset);
      if (n <= 0) break;
      bytesOffset += n;
      let start = 0;
      while (start < n) {
        const nl = chunkBuf.indexOf(0x0a, start);
        const segEnd = nl >= 0 && nl < n ? nl : n;
        const segLen = segEnd - start;
        if (segLen > 0) {
          if (lineOversized) {
            oversizedTotalBytes += segLen;
          } else if (lineBytes + segLen > singleLineCap) {
            const headParts = [];
            let headRemain = OVERSIZED_HEAD_SAMPLE_BYTES;
            for (const p of lineParts) {
              if (headRemain <= 0) break;
              const take = Math.min(p.length, headRemain);
              headParts.push(p.subarray(0, take));
              headRemain -= take;
            }
            if (headRemain > 0) {
              const take = Math.min(segLen, headRemain);
              headParts.push(Buffer.from(chunkBuf.subarray(start, start + take)));
            }
            oversizedHeadBuf = headParts.length === 1 ? headParts[0] : Buffer.concat(headParts);
            oversizedTotalBytes = lineBytes + segLen;
            lineOversized = true;
            lineParts = [];
            lineBytes = 0;
          } else {
            lineParts.push(Buffer.from(chunkBuf.subarray(start, segEnd)));
            lineBytes += segLen;
          }
        }
        if (nl >= 0 && nl < n) {
          flushLine();
          start = nl + 1;
        } else {
          break;
        }
      }
    }
    flushLine();

    return {
      ok: true,
      reason: null,
      steps,
      fileSize: stat.size,
      linesRead,
      compactedLines,
      skippedOversizedLines
    };
  } catch {
    return { ...empty, reason: "read_error" };
  } finally {
    if (fd !== null) {
      try {
        fs.closeSync(fd);
      } catch {}
    }
  }
}

export const INCREMENTAL_TRANSCRIPT_CACHE_MAX_ENTRIES = 16;
const _incrementalTranscriptCache = new Map();

export function resetIncrementalTranscriptCache() {
  _incrementalTranscriptCache.clear();
}

export function getIncrementalTranscriptCacheStats() {
  return {
    size: _incrementalTranscriptCache.size,
    maxEntries: INCREMENTAL_TRANSCRIPT_CACHE_MAX_ENTRIES
  };
}

function canonicalTranscriptCachePath(filePath) {
  const resolved = path.resolve(filePath);
  return process.platform === "win32" ? resolved.toLowerCase() : resolved;
}

const INCREMENTAL_PREFIX_FINGERPRINT_BYTES = 256;

function readTranscriptPrefixFingerprint(fd, fileSize) {
  const len = Math.min(INCREMENTAL_PREFIX_FINGERPRINT_BYTES, Math.max(0, Math.floor(Number(fileSize) || 0)));
  if (len <= 0) return Buffer.alloc(0);
  const buf = Buffer.allocUnsafe(len);
  let offset = 0;
  while (offset < len) {
    const n = fs.readSync(fd, buf, offset, len - offset, offset);
    if (n <= 0) break;
    offset += n;
  }
  return offset === len ? buf : buf.subarray(0, offset);
}

function setIncrementalTranscriptCacheEntry(key, value, maxEntries = INCREMENTAL_TRANSCRIPT_CACHE_MAX_ENTRIES) {
  if (_incrementalTranscriptCache.has(key)) {
    _incrementalTranscriptCache.delete(key);
  } else {
    while (_incrementalTranscriptCache.size >= maxEntries) {
      const oldest = _incrementalTranscriptCache.keys().next().value;
      if (oldest === undefined) break;
      _incrementalTranscriptCache.delete(oldest);
    }
  }
  _incrementalTranscriptCache.set(key, value);
}

function parseJsonlFdRange(
  fd,
  startOffset,
  endOffset,
  {
    compactOversized = false,
    toolLineCap = 32768,
    singleLineCap = 2 * 1024 * 1024,
    fieldCharsCap = 4096
  } = {}
) {
  const CHUNK_SIZE = 65536;
  const OVERSIZED_HEAD_SAMPLE_BYTES = 4096;
  const toReadTotal = Math.max(0, endOffset - startOffset);
  const chunkBuf = Buffer.allocUnsafe(Math.min(CHUNK_SIZE, Math.max(4096, toReadTotal || 4096)));
  const committedSteps = [];
  const trailingSteps = [];
  let bytesRead = 0;
  let committedByteOffset = startOffset;
  let linesRead = 0;
  let compactedLines = 0;
  let skippedOversizedLines = 0;

  let lineParts = [];
  let lineBytes = 0;
  let lineOversized = false;
  let oversizedHeadBuf = null;
  let oversizedTotalBytes = 0;

  const parseLineBuf = (rawBuf, isFirstLineAtZero) => {
    let end = rawBuf.length;
    if (end > 0 && rawBuf[end - 1] === 0x0d) end -= 1;
    if (end === 0) return null;
    let lineStr = rawBuf.subarray(0, end).toString("utf8");
    if (isFirstLineAtZero && lineStr.charCodeAt(0) === 0xfeff) {
      lineStr = lineStr.slice(1);
    }
    lineStr = lineStr.trim();
    if (!lineStr) return null;
    try {
      const parsed = JSON.parse(lineStr);
      if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) return null;
      if (compactOversized && end > toolLineCap) {
        const compacted = compactOversizedStepForCache(parsed, fieldCharsCap);
        return { step: compacted, compacted: compacted !== parsed };
      }
      return { step: parsed, compacted: false };
    } catch {
      return null;
    }
  };

  let curOffset = startOffset;
  let sawAnyLine = false;

  const flushCompleteLine = (lineEndByteOffset) => {
    const isFirstAtZero = !sawAnyLine && startOffset === 0;
    sawAnyLine = true;
    committedByteOffset = lineEndByteOffset;
    if (lineOversized) {
      linesRead += 1;
      skippedOversizedLines += 1;
      const stub = buildOversizedToolResultStub(oversizedHeadBuf, oversizedTotalBytes);
      if (stub) {
        compactedLines += 1;
        committedSteps.push(stub);
      }
      lineParts = [];
      lineBytes = 0;
      lineOversized = false;
      oversizedHeadBuf = null;
      oversizedTotalBytes = 0;
      return;
    }
    if (lineBytes === 0) {
      lineParts = [];
      return;
    }
    linesRead += 1;
    const rawBuf = lineParts.length === 1 ? lineParts[0] : Buffer.concat(lineParts, lineBytes);
    lineParts = [];
    lineBytes = 0;
    const res = parseLineBuf(rawBuf, isFirstAtZero);
    if (res) {
      if (res.compacted) compactedLines += 1;
      committedSteps.push(res.step);
    }
  };

  while (curOffset < endOffset) {
    const reqBytes = Math.min(chunkBuf.length, endOffset - curOffset);
    const n = fs.readSync(fd, chunkBuf, 0, reqBytes, curOffset);
    if (n <= 0) break;
    const chunkBaseOffset = curOffset;
    curOffset += n;
    bytesRead += n;

    let start = 0;
    while (start < n) {
      const nl = chunkBuf.indexOf(0x0a, start);
      const segEnd = nl >= 0 && nl < n ? nl : n;
      const segLen = segEnd - start;
      if (segLen > 0) {
        if (lineOversized) {
          oversizedTotalBytes += segLen;
        } else if (compactOversized && lineBytes + segLen > singleLineCap) {
          const headParts = [];
          let headRemain = OVERSIZED_HEAD_SAMPLE_BYTES;
          for (const p of lineParts) {
            if (headRemain <= 0) break;
            const take = Math.min(p.length, headRemain);
            headParts.push(p.subarray(0, take));
            headRemain -= take;
          }
          if (headRemain > 0) {
            const take = Math.min(segLen, headRemain);
            headParts.push(Buffer.from(chunkBuf.subarray(start, start + take)));
          }
          oversizedHeadBuf = headParts.length === 1 ? headParts[0] : Buffer.concat(headParts);
          oversizedTotalBytes = lineBytes + segLen;
          lineOversized = true;
          lineParts = [];
          lineBytes = 0;
        } else {
          lineParts.push(Buffer.from(chunkBuf.subarray(start, segEnd)));
          lineBytes += segLen;
        }
      }
      if (nl >= 0 && nl < n) {
        flushCompleteLine(chunkBaseOffset + nl + 1);
        start = nl + 1;
      } else {
        break;
      }
    }
  }

  // Handle unterminated final line speculatively without advancing committedByteOffset
  // so subsequent appends or completions re-read and commit it cleanly without duplication.
  if (lineOversized) {
    linesRead += 1;
    skippedOversizedLines += 1;
    const stub = buildOversizedToolResultStub(oversizedHeadBuf, oversizedTotalBytes);
    if (stub) {
      compactedLines += 1;
      trailingSteps.push(stub);
    }
  } else if (lineBytes > 0) {
    const isFirstAtZero = !sawAnyLine && startOffset === 0;
    linesRead += 1;
    const rawBuf = lineParts.length === 1 ? lineParts[0] : Buffer.concat(lineParts, lineBytes);
    const res = parseLineBuf(rawBuf, isFirstAtZero);
    if (res) {
      if (res.compacted) compactedLines += 1;
      trailingSteps.push(res.step);
    }
  }

  return {
    committedSteps,
    trailingSteps,
    committedByteOffset,
    bytesRead,
    linesRead,
    compactedLines,
    skippedOversizedLines
  };
}

/**
 * Incremental JSONL tail-append transcript reader backed by a bounded LRU cache
 * keyed by `(transcriptPath, ino, byteOffset)`. Appending new lines only reads and
 * parses the appended byte delta; falls back cleanly to a full read if `ino` changes,
 * `size < byteOffset`, `size < prevSize`, or same-size `mtimeMs` changes.
 */
export function readTranscriptStepsIncremental(
  filePath,
  {
    maxFileBytes = 32 * 1024 * 1024,
    compactOversized = false,
    maxToolResultLineBytes = 32768,
    maxSingleLineBytes = 2 * 1024 * 1024,
    maxCompactedFieldChars = 4096,
    maxCacheEntries = INCREMENTAL_TRANSCRIPT_CACHE_MAX_ENTRIES,
    stat = null
  } = {}
) {
  const empty = {
    ok: false,
    reason: "invalid_path",
    steps: [],
    fileSize: 0,
    byteOffset: 0,
    ino: 0,
    bytesRead: 0,
    incremental: false,
    cacheHit: false,
    linesRead: 0,
    compactedLines: 0,
    skippedOversizedLines: 0
  };
  if (!filePath || typeof filePath !== "string") return empty;
  const fileCap =
    Number.isFinite(Number(maxFileBytes)) && Number(maxFileBytes) >= 4096
      ? Math.floor(Number(maxFileBytes))
      : 32 * 1024 * 1024;
  const toolLineCap =
    Number.isFinite(Number(maxToolResultLineBytes)) && Number(maxToolResultLineBytes) >= 1024
      ? Math.floor(Number(maxToolResultLineBytes))
      : 32768;
  const singleLineCap =
    Number.isFinite(Number(maxSingleLineBytes)) && Number(maxSingleLineBytes) >= 8192
      ? Math.floor(Number(maxSingleLineBytes))
      : 2 * 1024 * 1024;
  const fieldCharsCap =
    Number.isFinite(Number(maxCompactedFieldChars)) && Number(maxCompactedFieldChars) >= 512
      ? Math.floor(Number(maxCompactedFieldChars))
      : 4096;
  const cacheCap =
    Number.isFinite(Number(maxCacheEntries)) && Number(maxCacheEntries) >= 1
      ? Math.floor(Number(maxCacheEntries))
      : INCREMENTAL_TRANSCRIPT_CACHE_MAX_ENTRIES;

  const cacheKey = compactOversized
    ? `${canonicalTranscriptCachePath(filePath)}|compact:${toolLineCap}:${singleLineCap}:${fieldCharsCap}`
    : `${canonicalTranscriptCachePath(filePath)}|full`;

  let fd = null;
  try {
    let st = stat;
    if (!st) {
      st = fs.statSync(filePath);
    }
    if (!st || (typeof st.isFile === "function" && !st.isFile())) {
      _incrementalTranscriptCache.delete(cacheKey);
      return { ...empty, reason: "not_a_file" };
    }
    const liveSize = Number(st.size) || 0;
    const liveMtimeMs = Number(st.mtimeMs) || 0;
    const liveIno = Number.isFinite(Number(st.ino)) ? Number(st.ino) : 0;

    if (liveSize === 0) {
      _incrementalTranscriptCache.delete(cacheKey);
      return {
        ok: true,
        reason: null,
        steps: [],
        fileSize: 0,
        byteOffset: 0,
        ino: liveIno,
        bytesRead: 0,
        incremental: false,
        cacheHit: false,
        linesRead: 0,
        compactedLines: 0,
        skippedOversizedLines: 0
      };
    }
    if (liveSize > fileCap) {
      return { ...empty, reason: "exceeds_cap", fileSize: liveSize, ino: liveIno };
    }

    const cached = _incrementalTranscriptCache.get(cacheKey);
    const sameIno = Boolean(
      cached && (cached.ino === 0 || liveIno === 0 || cached.ino === liveIno)
    );

    // Exact cache hit (unchanged inode, size, mtimeMs) -> 0 disk reads
    if (cached && sameIno && cached.size === liveSize && cached.mtimeMs === liveMtimeMs) {
      setIncrementalTranscriptCacheEntry(cacheKey, cached, cacheCap);
      const stepsOut =
        cached.trailingSteps.length > 0
          ? [...cached.committedSteps, ...cached.trailingSteps]
          : cached.committedSteps.slice();
      return {
        ok: true,
        reason: null,
        steps: stepsOut,
        fileSize: liveSize,
        byteOffset: cached.byteOffset,
        ino: liveIno,
        bytesRead: 0,
        incremental: true,
        cacheHit: true,
        linesRead: cached.linesRead,
        compactedLines: cached.compactedLines,
        skippedOversizedLines: cached.skippedOversizedLines
      };
    }

    // Incremental append fast path: same inode and file strictly grew beyond previous size & byteOffset
    const canAppendDelta = Boolean(
      cached &&
        sameIno &&
        liveSize > cached.size &&
        liveSize >= cached.byteOffset &&
        cached.byteOffset >= 0
    );

    fd = fs.openSync(filePath, "r");
    // Refresh stat from open fd when available to guard against racing appends/truncations
    let actualSize = liveSize;
    let actualMtimeMs = liveMtimeMs;
    let actualIno = liveIno;
    if (typeof fs.fstatSync === "function") {
      try {
        const fst = fs.fstatSync(fd);
        if (fst && (typeof fst.isFile !== "function" || fst.isFile())) {
          if (Number.isFinite(fst.size) && fst.size >= 0) actualSize = fst.size;
          if (Number.isFinite(fst.mtimeMs)) actualMtimeMs = fst.mtimeMs;
          if (Number.isFinite(Number(fst.ino))) actualIno = Number(fst.ino);
        }
      } catch {}
    }

    if (actualSize === 0) {
      _incrementalTranscriptCache.delete(cacheKey);
      return {
        ok: true,
        reason: null,
        steps: [],
        fileSize: 0,
        byteOffset: 0,
        ino: actualIno,
        bytesRead: 0,
        incremental: false,
        cacheHit: false,
        linesRead: 0,
        compactedLines: 0,
        skippedOversizedLines: 0
      };
    }
    if (actualSize > fileCap) {
      return { ...empty, reason: "exceeds_cap", fileSize: actualSize, ino: actualIno };
    }

    const livePrefix = readTranscriptPrefixFingerprint(fd, actualSize);
    const fdSameIno = Boolean(
      cached && (cached.ino === 0 || actualIno === 0 || cached.ino === actualIno)
    );
    const prefixMatches = Boolean(
      cached?.prefixBuf &&
        cached.prefixBuf.length > 0 &&
        livePrefix.length >= cached.prefixBuf.length &&
        livePrefix.subarray(0, cached.prefixBuf.length).equals(cached.prefixBuf)
    );
    const useDelta = Boolean(
      canAppendDelta &&
        fdSameIno &&
        prefixMatches &&
        actualSize >= cached.byteOffset &&
        actualSize > cached.size
    );

    if (useDelta) {
      const delta = parseJsonlFdRange(fd, cached.byteOffset, actualSize, {
        compactOversized,
        toolLineCap,
        singleLineCap,
        fieldCharsCap
      });
      const nextCommitted =
        delta.committedSteps.length > 0
          ? cached.committedSteps.concat(delta.committedSteps)
          : cached.committedSteps;
      const nextEntry = {
        filePath,
        ino: actualIno,
        byteOffset: delta.committedByteOffset,
        size: actualSize,
        mtimeMs: actualMtimeMs,
        prefixBuf: livePrefix,
        committedSteps: nextCommitted,
        trailingSteps: delta.trailingSteps,
        linesRead: cached.linesRead + delta.linesRead,
        compactedLines: cached.compactedLines + delta.compactedLines,
        skippedOversizedLines: cached.skippedOversizedLines + delta.skippedOversizedLines
      };
      setIncrementalTranscriptCacheEntry(cacheKey, nextEntry, cacheCap);
      const stepsOut =
        nextEntry.trailingSteps.length > 0
          ? [...nextEntry.committedSteps, ...nextEntry.trailingSteps]
          : nextEntry.committedSteps.slice();
      return {
        ok: true,
        reason: null,
        steps: stepsOut,
        fileSize: actualSize,
        byteOffset: nextEntry.byteOffset,
        ino: actualIno,
        bytesRead: delta.bytesRead,
        incremental: true,
        cacheHit: false,
        linesRead: nextEntry.linesRead,
        compactedLines: nextEntry.compactedLines,
        skippedOversizedLines: nextEntry.skippedOversizedLines
      };
    }

    // Full read fallback (cold cache, inode changed, truncated, prefix changed, or same-size overwrite)
    const full = parseJsonlFdRange(fd, 0, actualSize, {
      compactOversized,
      toolLineCap,
      singleLineCap,
      fieldCharsCap
    });
    const nextEntry = {
      filePath,
      ino: actualIno,
      byteOffset: full.committedByteOffset,
      size: actualSize,
      mtimeMs: actualMtimeMs,
      prefixBuf: livePrefix,
      committedSteps: full.committedSteps,
      trailingSteps: full.trailingSteps,
      linesRead: full.linesRead,
      compactedLines: full.compactedLines,
      skippedOversizedLines: full.skippedOversizedLines
    };
    setIncrementalTranscriptCacheEntry(cacheKey, nextEntry, cacheCap);
    const stepsOut =
      nextEntry.trailingSteps.length > 0
        ? [...nextEntry.committedSteps, ...nextEntry.trailingSteps]
        : nextEntry.committedSteps.slice();
    return {
      ok: true,
      reason: null,
      steps: stepsOut,
      fileSize: actualSize,
      byteOffset: nextEntry.byteOffset,
      ino: actualIno,
      bytesRead: full.bytesRead,
      incremental: false,
      cacheHit: false,
      linesRead: nextEntry.linesRead,
      compactedLines: nextEntry.compactedLines,
      skippedOversizedLines: nextEntry.skippedOversizedLines
    };
  } catch {
    return { ...empty, reason: "read_error" };
  } finally {
    if (fd !== null) {
      try {
        fs.closeSync(fd);
      } catch {}
    }
  }
}

const UTF8_FATAL_DECODER = new TextDecoder("utf-8", { fatal: true });

/**
 * Fixed-window head + tail reader for handoff brief intent extraction.
 * Strictly reads at most `headBytes` (default 64 KiB) from the start and `tailBytes`
 * (default 128 KiB) from the end without ever widening up to 2 MiB.
 * Drops partial boundary lines on raw Buffers before UTF-8 decoding so only complete
 * JSONL records are parsed and split multi-byte characters never corrupt output.
 */
export function readTranscriptHeadTailFixed(filePath, { headBytes = 65536, tailBytes = 131072 } = {}) {
  const empty = {
    headSteps: [],
    tailSteps: [],
    headBytesRead: 0,
    tailBytesRead: 0,
    totalBytesRead: 0,
    fileSize: 0,
    overlapped: true
  };
  if (!filePath || typeof filePath !== "string") return empty;
  const headCap = Number.isFinite(Number(headBytes)) && Number(headBytes) >= 0 ? Math.floor(Number(headBytes)) : 65536;
  const tailCap = Number.isFinite(Number(tailBytes)) && Number(tailBytes) >= 0 ? Math.floor(Number(tailBytes)) : 131072;
  if (headCap === 0 && tailCap === 0) return empty;

  let fd = null;
  try {
    fd = fs.openSync(filePath, "r");
    const stat = fs.fstatSync(fd);
    if (!stat.isFile() || stat.size <= 0) return empty;

    const readChunkExact = (length, position) => {
      if (length <= 0) return Buffer.alloc(0);
      const buf = Buffer.allocUnsafe(length);
      let total = 0;
      while (total < length) {
        const n = fs.readSync(fd, buf, total, length - total, position + total);
        if (n <= 0) break;
        total += n;
      }
      return total === length ? buf : buf.subarray(0, total);
    };

    const parseStrictUtf8JsonlLine = (lineBuf, { requireBraces = false } = {}) => {
      if (!lineBuf || lineBuf.length === 0) return null;
      let end = lineBuf.length;
      if (end > 0 && lineBuf[end - 1] === 0x0d) {
        end -= 1;
      }
      if (end === 0) return null;
      const slice = end === lineBuf.length ? lineBuf : lineBuf.subarray(0, end);
      if ((slice[0] & 0xc0) === 0x80) return null;
      try {
        const decoded = UTF8_FATAL_DECODER.decode(slice);
        const trimmed = decoded.trim();
        if (!trimmed) return null;
        if (requireBraces && !(trimmed.startsWith("{") && trimmed.endsWith("}"))) {
          return null;
        }
        const parsed = JSON.parse(trimmed);
        if (parsed && typeof parsed === "object" && !Array.isArray(parsed)) {
          return parsed;
        }
      } catch {
        // Invalid UTF-8 bytes or malformed JSON -> drop ONLY this line
      }
      return null;
    };

    const parseStrictUtf8JsonlBuffer = (buf) => {
      if (!buf || buf.length === 0) return [];
      const steps = [];
      let lineStart = 0;
      while (lineStart < buf.length) {
        const nlIdx = buf.indexOf(0x0a, lineStart);
        const lineEnd = nlIdx >= 0 ? nlIdx : buf.length;
        if (lineEnd > lineStart) {
          const parsed = parseStrictUtf8JsonlLine(buf.subarray(lineStart, lineEnd));
          if (parsed) steps.push(parsed);
        }
        if (nlIdx < 0) break;
        lineStart = nlIdx + 1;
      }
      return steps;
    };

    const parseHeadSlice = (buf, reachedEof) => {
      if (!buf || buf.length === 0) return [];
      if (reachedEof) {
        return parseStrictUtf8JsonlBuffer(buf);
      }
      // Drop trailing incomplete line at raw byte boundary before strict per-line UTF-8 decode
      const lastNl = buf.lastIndexOf(0x0a);
      if (lastNl < 0) return [];
      return parseStrictUtf8JsonlBuffer(buf.subarray(0, lastNl + 1));
    };

    const parseTailSliceExact = (buf, offset, prevByte) => {
      if (!buf || buf.length === 0) return [];
      if (offset === 0 || prevByte === 0x0a) {
        return parseStrictUtf8JsonlBuffer(buf);
      }
      // Drop leading incomplete line at raw byte boundary before strict per-line UTF-8 decode
      const firstNl = buf.indexOf(0x0a);
      if (firstNl < 0 || firstNl + 1 >= buf.length) return [];
      return parseStrictUtf8JsonlBuffer(buf.subarray(firstNl + 1));
    };

    const parseTailSliceLarge = (buf, offset) => {
      if (!buf || buf.length === 0) return [];
      if (offset === 0) {
        return parseStrictUtf8JsonlBuffer(buf);
      }
      const firstNl = buf.indexOf(0x0a);
      const firstLineBuf = firstNl >= 0 ? buf.subarray(0, firstNl) : buf;
      const restBuf = firstNl >= 0 && firstNl + 1 < buf.length ? buf.subarray(firstNl + 1) : null;
      const steps = [];
      // Verify whether the tail window begins cleanly on a complete JSONL object line without
      // performing any extra probe read before `tailOffset`. Any strict proper suffix of a valid
      // JSON object carries unmatched outer closing braces and fails `JSON.parse`.
      const parsedFirst = parseStrictUtf8JsonlLine(firstLineBuf, { requireBraces: true });
      if (parsedFirst) {
        steps.push(parsedFirst);
      }
      if (restBuf && restBuf.length > 0) {
        steps.push(...parseStrictUtf8JsonlBuffer(restBuf));
      }
      return steps;
    };

    const fileSize = stat.size;
    // Overlapping fast path: read once without duplicate I/O, but still parse head <= headCap
    // and tail <= tailCap strictly along their raw byte boundaries.
    if (fileSize <= headCap + tailCap) {
      const fullBuf = readChunkExact(fileSize, 0);
      const bytesRead = fullBuf.length;
      const headLen = Math.min(headCap, bytesRead);
      const headSteps = headLen > 0 ? parseHeadSlice(fullBuf.subarray(0, headLen), headLen === bytesRead) : [];

      let tailSteps = [];
      let tailLen = 0;
      if (tailCap > 0) {
        tailLen = Math.min(tailCap, bytesRead);
        const tailOffset = Math.max(0, bytesRead - tailLen);
        const prevByte = tailOffset > 0 ? fullBuf[tailOffset - 1] : 0x0a;
        tailSteps = parseTailSliceExact(fullBuf.subarray(tailOffset, bytesRead), tailOffset, prevByte);
      }

      return {
        headSteps,
        tailSteps,
        headBytesRead: headLen,
        tailBytesRead: tailLen,
        totalBytesRead: bytesRead,
        fileSize,
        overlapped: true
      };
    }

    // Large file path: strictly <= headCap head read + strictly <= tailCap tail read (no extra probe byte)
    let headSteps = [];
    let headBytesRead = 0;
    if (headCap > 0) {
      const headBuf = readChunkExact(Math.min(headCap, fileSize), 0);
      headBytesRead = headBuf.length;
      headSteps = parseHeadSlice(headBuf, headBytesRead === fileSize);
    }

    let tailSteps = [];
    let tailBytesRead = 0;
    if (tailCap > 0) {
      const tailLen = Math.min(tailCap, fileSize);
      const tailOffset = Math.max(0, fileSize - tailLen);
      const tailBuf = readChunkExact(tailLen, tailOffset);
      tailBytesRead = tailBuf.length;
      tailSteps = parseTailSliceLarge(tailBuf, tailOffset);
    }

    return {
      headSteps,
      tailSteps,
      headBytesRead,
      tailBytesRead,
      totalBytesRead: headBytesRead + tailBytesRead,
      fileSize,
      overlapped: false
    };
  } catch {
    return empty;
  } finally {
    if (fd !== null) {
      try {
        fs.closeSync(fd);
      } catch {}
    }
  }
}

function getCallArgs(call) {
  if (!call || typeof call !== "object") return null;
  const raw = call.args ?? call.arguments ?? call.input;
  if (!raw) return null;
  if (typeof raw === "object") return raw;
  if (typeof raw === "string") {
    try {
      const parsed = JSON.parse(raw);
      return parsed && typeof parsed === "object" ? parsed : null;
    } catch {
      return null;
    }
  }
  return null;
}

function normPath(raw, baseCwd = "") {
  if (!raw) return "";
  let p = String(raw).trim().replace(/^["']|["']$/g, "");
  if (!p) return "";
  if (baseCwd && !path.isAbsolute(p) && !/^[a-zA-Z]:[\\/]/.test(p)) {
    p = path.posix.join(String(baseCwd).replace(/\\/g, "/"), p.replace(/\\/g, "/"));
  }
  return p.replace(/\\/g, "/").replace(/\/+/g, "/").toLowerCase();
}

export function shortTargetLabel(rawPath, maxLen = 42) {
  if (!rawPath) return "";
  const cleaned = String(rawPath).trim().replace(/\\/g, "/");
  if (!cleaned) return "";
  if (cleaned.length <= maxLen) return cleaned;
  const parts = cleaned.split("/").filter(Boolean);
  const looksLikePath =
    parts.length >= 2 &&
    (!/\s/.test(cleaned) || /^(?:[a-zA-Z]:\/|\/|\.\.?\/)/.test(cleaned));
  if (looksLikePath) {
    const tail = `${parts[parts.length - 2]}/${parts[parts.length - 1]}`;
    if (tail.length <= maxLen) return tail;
    const base = parts[parts.length - 1];
    if (base.length <= maxLen) return base;
    return maxLen > 3 ? `...${base.slice(-(maxLen - 3))}` : base.slice(-Math.max(1, maxLen));
  }
  return maxLen > 3 ? cleaned.slice(0, maxLen - 3) + "..." : cleaned.slice(0, Math.max(1, maxLen));
}

function unwrapEffectiveTool(call) {
  const rawName = unwrapQuotedWrapperArg(String(call?.name || ""));
  const args = getCallArgs(call) || {};
  if (rawName === "call_mcp_tool") {
    const mcpTool = unwrapQuotedWrapperArg(String(args.ToolName ?? args.toolName ?? ""));
    let mcpArgs = args.Arguments ?? args.arguments;
    if (typeof mcpArgs === "string") {
      try {
        mcpArgs = JSON.parse(mcpArgs);
      } catch {
        mcpArgs = {};
      }
    }
    return {
      rawName,
      tool: mcpTool ? `mcp:${mcpTool}` : "call_mcp_tool",
      bareTool: mcpTool || "call_mcp_tool",
      args: mcpArgs && typeof mcpArgs === "object" ? mcpArgs : {}
    };
  }
  return { rawName, tool: rawName || "unknown", bareTool: rawName || "unknown", args };
}

// A planned resume or a single-event lookup is not evidence that the host
// delivered the conversation's recovery summary. Only accept a paired,
// successful reply from this Context service with the public summary shape.
function deliveredResume(step, call, args, result, conversationId) {
  if (!result || !conversationId || args?.seq != null || (args?.sessionId && args.sessionId !== conversationId)) return false;
  const resumeName = /^(?:mcp_{1,2}agy[-_]dart_context_{1,2})?ctx_resume$/;
  if (call.name === "call_mcp_tool") {
    const outer = getCallArgs(call);
    if (!/^agy[-_]dart_context$/.test(outer?.ServerName ?? outer?.serverName ?? "") ||
        (outer?.ToolName ?? outer?.toolName) !== "ctx_resume") return false;
  } else if (!resumeName.test(call.name)) return false;
  const resultName = result.tool_name ?? result.toolName ?? result.tool;
  if (resultName && resultName !== call.name && !resumeName.test(resultName)) return false;
  if (isSubagentStep(result) || result.isError || result.is_error || result.error ||
      /^(error|failed|failure|cancelled|canceled|aborted|interrupted)$/i.test(result.status || "")) return false;
  for (const row of [step, result]) {
    for (const owner of [row.conversation_id, row.conversationId, row.session_id, row.sessionId]) {
      if (owner && owner !== conversationId) return false;
    }
  }
  try {
    let payload = result.content ?? result.result ?? result.output;
    if (typeof payload === "string") payload = JSON.parse(payload);
    // Native result content can be either the tool's JSON text or the MCP
    // content-block envelope (including a JSON-RPC result wrapper).
    if (payload?.jsonrpc && !payload.error) payload = payload.result;
    if (payload?.isError || payload?.error) return false;
    if (Array.isArray(payload?.content)) payload = payload.content;
    if (Array.isArray(payload)) payload = JSON.parse(extractStepText(payload));
    if (payload?.userConstraintsOmitted || payload?.userConstraintsIncomplete) {
      const lookup = payload.userConstraintLookup;
      if (typeof lookup?.sourceId !== "string" || !lookup.sourceId.trim() ||
          !Number.isSafeInteger(lookup.ord) || lookup.ord < 0) return false;
    }
    return payload?.sessionId === conversationId && Object.hasOwn(payload, "sessionCheckpoint") &&
      Array.isArray(payload.recentEvents) && Array.isArray(payload.recentSources) && Boolean(payload.stats);
  } catch { return false; }
}

const TRANSIENT_CALL_KEYS = new Set(["toolSummary", "WaitMsBeforeAsync", "timeoutSec", "verifyTimeoutSec"]);

function cleanArgsForFingerprint(value, depth = 0) {
  if (depth > 4 || value === null || value === undefined) return value;
  if (typeof value === "string") {
    return value.replace(/\\/g, "/").trim().slice(0, 240);
  }
  if (typeof value !== "object") return value;
  if (Array.isArray(value)) {
    return value.slice(0, 12).map((v) => cleanArgsForFingerprint(v, depth + 1));
  }
  const out = {};
  for (const [k, v] of Object.entries(value)) {
    if (TRANSIENT_CALL_KEYS.has(k)) continue;
    out[k] = cleanArgsForFingerprint(v, depth + 1);
  }
  return out;
}

/** Compute normalized canonical fingerprint and short display descriptor for a tool call */
export function describeToolCall(call) {
  const { tool, bareTool, args } = unwrapEffectiveTool(call);
  let target = "";

  if (bareTool === "read_file" || bareTool === "view_file") {
    const p = args.Path ?? args.path ?? args.filePath ?? args.AbsolutePath ?? args.absolutePath ?? "";
    const s = args.StartLine ?? args.startLine ?? args.start_line;
    const e = args.EndLine ?? args.endLine ?? args.end_line;
    target = shortTargetLabel(p) + (s || e ? `:L${s || 1}-${e || "eof"}` : "");
  } else if (
    bareTool === "edit_file" ||
    bareTool === "write_file" ||
    bareTool === "write_to_file" ||
    bareTool === "replace_file_content" ||
    bareTool === "multi_replace_file_content"
  ) {
    target = shortTargetLabel(
      args.Path ?? args.path ?? args.TargetFile ?? args.targetFile ?? args.filePath ?? args.AbsolutePath ?? ""
    );
  } else if (bareTool === "apply_edits" || /(?:^|_)apply_edits$/.test(bareTool)) {
    const edits = Array.isArray(args.edits) ? args.edits : [];
    if (edits.length === 1 && edits[0]?.path) {
      target = shortTargetLabel(edits[0].path);
    } else if (edits.length > 1) {
      target = `${edits.length} files`;
    }
  } else if (bareTool === "run_command") {
    target = shortTargetLabel(args.CommandLine ?? args.commandLine ?? args.command ?? "", 44);
  } else if (bareTool === "run_checks" || /(?:^|_)run_checks$/.test(bareTool)) {
    const cmds = Array.isArray(args.commands) ? args.commands : [];
    const first = cmds[0];
    const firstLabel = typeof first === "string" ? first : first?.name || first?.command || "";
    target = cmds.length > 1 ? `${shortTargetLabel(firstLabel, 24)} +${cmds.length - 1}` : shortTargetLabel(firstLabel, 40);
  } else if (bareTool === "batch_search" || /(?:^|_)batch_search$/.test(bareTool)) {
    const qs = Array.isArray(args.queries) ? args.queries : [];
    target = qs.length > 0 ? `${qs.length}q:${shortTargetLabel(qs[0]?.pattern || "", 26)}` : "";
  } else if (bareTool === "read_slices" || /(?:^|_)read_slices$/.test(bareTool)) {
    const o = Array.isArray(args.outlines) ? args.outlines.length : 0;
    const s = Array.isArray(args.slices) ? args.slices.length : 0;
    target = [o ? `${o} outlines` : "", s ? `${s} slices` : ""].filter(Boolean).join(", ");
  } else if (bareTool === "ctx_execute" || /(?:^|_)ctx_execute$/.test(bareTool)) {
    const intentLabel = [args.intent, args.summary, args.description].find(
      (v) => typeof v === "string" && v.trim()
    );
    target = shortTargetLabel(intentLabel || args.file || args.language || "shell", 36);
  } else if (bareTool === "ctx_index" || /(?:^|_)ctx_index$/.test(bareTool)) {
    target = shortTargetLabel(args.url || args.path || args.label || "text", 36);
  } else if (bareTool === "ctx_search" || /(?:^|_)ctx_search$/.test(bareTool)) {
    const qs = Array.isArray(args.queries) ? args.queries.join(",") : "";
    target = shortTargetLabel(qs, 36);
  } else if (args.Path || args.path || args.url || args.query) {
    target = shortTargetLabel(args.Path || args.path || args.url || args.query, 36);
  }

  const normalizedArgs = cleanArgsForFingerprint(args);
  const serialized = `${tool}:${stableStringify(normalizedArgs)}`;
  const fingerprint = serialized.length > 256 ? `${tool}:${sha256Hex(serialized).slice(0, 24)}` : serialized;
  const label = target ? `${tool}(${target})` : tool;

  return { tool, bareTool, target, label, fingerprint };
}

const IGNORED_LOOP_TOOLS = new Set(["finish", "notify_user", "task_boundary"]);
const READ_ONLY_INSPECT_TOOLS = new Set([
  "read_file",
  "view_file",
  "read_slices",
  "batch_search",
  "ctx_search",
  "ctx_stats",
  "ctx_doctor",
  "ctx_resume",
  "find_by_name",
  "grep_search",
  "list_dir"
]);

const STEP_CANCELED_TEXT_RE =
  /(?:tool execution was cancel(?:ed|led)|user cancel(?:ed|led)|operation (?:was )?cancel(?:ed|led)|command (?:was )?cancel(?:ed|led)|request (?:was )?(?:cancel(?:ed|led)|aborted)|execution (?:was )?(?:cancel(?:ed|led)|aborted))/i;

const HARNESS_CANCELED_LINE_RE =
  /^\s*(?:(?:the\s+)?(?:tool\s+execution|operation|command|request|execution)\s+(?:was\s+)?(?:cancel(?:ed|led)|aborted)|user\s+cancel(?:ed|led))\b/i;

const STEP_PURE_TIMEOUT_TEXT_RE =
  /(?:^|\n)\s*(?:(?:error:\s*)?(?:(?:command|execution|operation|process|request|task)\s+)?timed\s*out\b|(?:error:\s*)?(?:context\s+)?deadline\s+exceeded\b|TIMED\s*OUT\b|Status:\s*(?:TIMED_OUT|TIMEOUT)\b|(?:(?:命令|执行|操作|进程|任务|检查)(?:已|在\s*\d+\s*[秒sS]后)?超时|(?:\d+\s*(?:秒|s|ms)\s*)?超时(?:\s*[（(][^)\n]*[）)])?)\s*[.。!！]?\s*(?:\n|$))/i;

const HARNESS_TIMEOUT_LINE_RE =
  /^\s*(?:(?:error:\s*)?(?:(?:command|execution|operation|process|request|task)\s+timed\s*out\b|timed\s*out\s+after\b)|(?:error:\s*)?(?:context\s+)?deadline\s+exceeded\b|TIMED\s*OUT\b|Status:\s*(?:TIMED_OUT|TIMEOUT)\b|(?:命令|执行|操作|进程|任务|检查)(?:已|在\s*\d+\s*[秒sS]后)?超时|\d+\s*(?:秒|s|ms)\s*超时|Verify\s*\[TIMEOUT\b|##\s*\[TIMEOUT\b)/i;

const BG_TASK_ID_FROM_LAUNCH_RE = /\btask\s+id\s*[:=]\s*["']?([^\s"'<>]+)["']?/i;
const BG_TASK_SYSTEM_FINISH_RE = /Task\s+id\s+"([^"]+)"\s+(finished with result|failed with error|was cancel(?:ed|led) with result)\s*:/i;
const BG_TASK_SENDER_RE = /\bsender=([^\s\]]+\/task-[^\s\]]+)/i;

const REAL_CODE_ERROR_TEXT_RE =
  /(?:Encountered error in step execution|Atomic edit aborted|Partial edit applied|Tool error \(|Verify \[FAIL|## \[FAIL|## \[ERROR|(?:^|\n)\s*(?:AssertionError|TypeError|SyntaxError|ReferenceError|RangeError|ImportError|ModuleNotFoundError|ValueError|NameError|AttributeError|KeyError|IndexError|FileNotFoundError|RuntimeError|IndentationError|ZeroDivisionError|ZodError|ValidationError|CompileError|ParseError|✖\s+(?!0\s+problems?\b)|✘\s*\[ERROR\]|not ok\s+\d+|FAIL(?:ED)?\s+\S|E\s+assert\b|Assertion\s+failed\b|Traceback \(most recent call last\):|FATAL ERROR:|Compilation failed\b|Build failed\b|Transform failed\b|error(?:\[E\d{4}\]|\s+(?:TS|CS)\d{4})\s*:|Syntax error\b|ℹ\s+fail\s+[1-9]\d*\b)|(?:^|\n)\s*[^\n]+?(?:\(\d+,\d+\)|:\d+(?::\d+)?)\s*[-:]\s*error(?:\s+[A-Z]+\d+)?\s*:|(?:^|\n)\s*Error:\s+(?!.*(?:timed?\s*out\b|deadline\s+exceeded\b|超时)))/m;

const SPECIFIC_ERROR_KIND_RE =
  /\b(ModuleNotFoundError|ImportError|SyntaxError|IndentationError|NameError|AttributeError|TypeError|ValueError|KeyError|IndexError|ReferenceError|RangeError|AssertionError|FileNotFoundError|PermissionError|ZeroDivisionError|RuntimeError|ZodError|ValidationError|TS\d{4}|error\[E\d{4}\])\b/i;

const STATIC_CHECK_DIRECT_RE =
  /^(?:(?:tsc|vue-tsc|svelte-check|typecheck|type-check|eslint|oxlint|biome|ruff|flake8|mypy|pyright|basedpyright|pylint|stylelint|shellcheck)(?:\.(?:exe|cmd|bat))?(?:\s|$)|prettier(?:\.(?:exe|cmd))?\s+(?:.*\s)?--check(?:\s|$)|cargo(?:\.exe)?\s+(?:clippy|check)(?:\s|$)|go(?:\.exe)?\s+vet(?:\s|$)|deno(?:\.exe)?\s+(?:lint|check)(?:\s|$))/i;

const PM_SCRIPT_CALL_RE =
  /^(?:npm(?:\.cmd)?\s+(?:(?:--(?:prefix|cwd|dir|filter|workspace)(?:=|\s+)\S+|-(?:w|C)\s+\S+)\s+)*run(?:-script)?\s+|(?:pnpm|yarn|bun)(?:\.cmd)?\s+(?:(?:--(?:prefix|cwd|dir|filter|workspace)(?:=|\s+)\S+|-w|-(?:C|F)\s+\S+)\s+)*(?:run\s+)?)([a-z0-9_.:/-]+)(?:\s|$)/i;

const STATIC_PM_SCRIPT_NAME_RE =
  /^(?:[a-z0-9_.:-]+[:_-])?(?:typecheck|type-check|tsc|lint|eslint|oxlint|biome|ruff|mypy|pyright|stylelint|check:types|check-types|types:check)(?:[:_-][a-z0-9_.:-]+)?$/i;

const NON_STATIC_SCRIPT_TOKEN_RE =
  /(?:^|[:_-])(?:test|tests|spec|e2e|smoke|build|bundle|dist|compile|all)(?:$|[:_-])/i;

const STATIC_CHECK_NAME_RE =
  /^(?:tsc|vue-tsc|svelte-check|typecheck|type-check|eslint|oxlint|biome|ruff|flake8|mypy|pyright|basedpyright|pylint|stylelint|lint)(?:[:_\s-][a-z0-9_.-]*)?$/i;

const STATIC_CHECK_CRASH_RE =
  /(?:Encountered error in step execution|Atomic edit aborted|Partial edit applied|Tool error \(|Verify \[FAIL|## \[FAIL|## \[ERROR|(?:^|\n)\s*(?:AssertionError|TypeError|SyntaxError|ReferenceError|ImportError|ModuleNotFoundError|ValueError|NameError|AttributeError|KeyError|IndexError|FileNotFoundError|RuntimeError|IndentationError|ZeroDivisionError|ZodError|RangeError|not ok\s+\d+|FAIL\s+\S)|(?:^|\n)\s*✖\s+(?!\d+\s+problems?\b)|(?:^|\n)\s*at\s+(?:[^\n]+\s+\([^)\n]+:\d+:\d+\)|(?:file:\/\/)?[^\s()]+:\d+:\d+)\s*(?:\n|$))/m;

const STATIC_CHECK_CRASH_BANNER_RE =
  /(?:FATAL ERROR:|Oops!\s+Something went wrong|Traceback \(most recent call last\):|UnhandledPromiseRejection|ERR_UNHANDLED_REJECTION|ERR_MODULE_NOT_FOUND|ERR_REQUIRE_ESM|(?:^|\n)\s*Error:\s+(?:Cannot find module|ENOENT\b|Failed to load)|Segmentation fault|thread '[^']+' panicked at|(?:^|\n)\s*panic:)/im;

const TEST_RUNNER_CMD_RE =
  /\b(?:vitest|jest|pytest|mocha|ava|playwright|cypress|unittest|rspec|phpunit|ctest|node\s+--test|cargo\s+test|go\s+test|dotnet\s+test|bun\s+test|npm\s+(?:t|test|run\s+[a-z0-9_.:/-]*test[a-z0-9_.:/-]*)|pnpm\s+(?:run\s+)?[a-z0-9_.:/-]*test[a-z0-9_.:/-]*|yarn\s+(?:run\s+)?[a-z0-9_.:/-]*test[a-z0-9_.:/-]*)\b/i;

const STRONG_VERIFY_STAGE_RE =
  /^(?:(?:vitest|jest|pytest|mocha|ava|playwright|cypress|unittest|rspec|phpunit|ctest|webpack|rollup|tsup|esbuild|gradle|gradlew|mvn|mvnw|make|cmake)(?:\.(?:exe|cmd|bat|ps1|sh))?(?:\s|$)|node(?:\.exe)?\s+(?:--[a-z0-9-]+(?:=\S+)?\s+)*--test(?:\s|$)|deno(?:\.exe)?\s+test(?:\s|$)|(?:cargo|go|dotnet)(?:\.exe)?\s+(?:test|build)(?:\s|$)|(?:electron-)?vite(?:\.(?:exe|cmd))?\s+build(?:\s|$)|(?:next|nuxt|astro|svelte-kit|remix|rsbuild|parcel|turbo|nx)(?:\.(?:exe|cmd))?\s+(?:build|test)(?:\s|$)|npm(?:\.cmd)?\s+(?:(?:--(?:prefix|cwd|dir|filter|workspace)(?:=|\s+)\S+|-(?:w|C)\s+\S+)\s+)*(?:t|test|run(?:-script)?\s+[a-z0-9_.:/-]*(?:test|build|e2e|smoke)[a-z0-9_.:/-]*)(?:\s|$)|(?:pnpm|yarn|bun)(?:\.cmd)?\s+(?:(?:--(?:prefix|cwd|dir|filter|workspace)(?:=|\s+)\S+|-w|-(?:C|F)\s+\S+)\s+)*(?:t|test|(?:run\s+)?[a-z0-9_.:/-]*(?:test|build|e2e|smoke)[a-z0-9_.:/-]*)(?:\s|$))/i;

const STRONG_VERIFY_NAME_RE =
  /\b(?:vitest|jest|pytest|mocha|ava|playwright|cypress|unit|e2e|smoke|integration|build|test|tests)\b/i;

const EPHEMERAL_BRAIN_PATH_RE =
  /(?:^|\/)(?:\.gemini\/antigravity(?:-[a-z0-9._-]+)?\/brain\/[^/]+\/|brain\/[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\/)/i;

const EPHEMERAL_OS_TEMP_PATH_RE =
  /^(?:(?:\/private)?\/tmp\/|\/var\/tmp\/|(?:\/private)?\/var\/folders\/[^/]+\/[^/]+\/t\/|[a-z]:\/users\/[^/]+\/appdata\/local\/temp\/|[a-z]:\/windows\/temp\/)/i;

const RUNTIME_OS_TMPDIR_NORM = (() => {
  try {
    const raw = os.tmpdir();
    if (!raw) return "";
    const n = normPath(raw).replace(/\/+$/, "");
    return n ? `${n}/` : "";
  } catch {
    return "";
  }
})();

const DIAG_SOURCE_EXT_RE = /\.(?:[cm]?[tj]sx?|vue|svelte|py|pyi|rs|go|java|kt|cs|rb|php|css|scss|less|html)$/i;
const DIAG_LOCATED_FILE_RE =
  /^(?:"([^"\r\n<>|?*]+)"|'([^'\r\n<>|?*]+)'|((?:[a-zA-Z]:[\\/]|(?:\.\.?[\\/])?|\/)?[^:\r\n<>|?*]+?\.[a-zA-Z0-9]+))\s*(?:\(\d+,\d+\)(?:\s*[-:]|\s*$)|:\d+(?::\d+)?(?:\s*[-:]|\s*$))/;
const DIAG_STANDALONE_FILE_RE =
  /^(?:"([^"\r\n<>|?*]+)"|'([^'\r\n<>|?*]+)'|((?:[a-zA-Z]:[\\/]|(?:\.\.?[\\/])?|\/)?[^:\r\n<>|?*]+?\.[a-zA-Z0-9]+))$/;
const DIAG_PROSE_PREFIX_RE =
  /^(?:error|warning|info|note|help|found|failed|cannot|unable|see|in|at|from|the|type|property|argument|did\s+you)\s+/i;
const DIAG_UNATTRIBUTED_TOP_ERROR_RE =
  /^(?:error\s+TS\d{4}\s*:|[^\s].*?(?:\(\d+,\d+\)|:\d+(?::\d+)?)\s*[-:]?\s*error\b)/i;

const ERROR_SCAN_MAX_CHARS = 8192;

function getStepErrorScanText(step, maxChars = ERROR_SCAN_MAX_CHARS) {
  if (!step || typeof step !== "object") return "";
  const text = typeof step.content === "string" ? step.content : "";
  if (!text) return "";
  if (text.length <= maxChars) return text;
  const typeUpper = String(step.type || "").trim().toUpperCase();
  if (!typeUpper || typeUpper === "GENERIC" || typeUpper === "TOOL_RESULT") {
    return sliceUtf16HeadTail(text, maxChars);
  }
  return text;
}

const HARNESS_EXIT_CODE_RE =
  /(?:^|\n)\s*(?:Command\s+)?exited with code\s+(\d+)\.?(?:\s*(?:<\/SYSTEM_MESSAGE>)?\s*(?:\n|$))/i;

function extractHarnessExitCodeFromHeader(headerPart) {
  if (!headerPart || typeof headerPart !== "string") return null;
  const m = headerPart.match(HARNESS_EXIT_CODE_RE);
  if (m && m[1] !== undefined) {
    const code = Number(m[1]);
    return Number.isFinite(code) ? code : null;
  }
  return null;
}

function createStepScanContext(step) {
  let scanTextComputed = false;
  let scanText = "";
  let splitHeaderBody = null;
  let trustedSplit = null;
  let bodyHasRealError = null;
  let headerHasRealError = null;
  let headerExitCode = undefined;
  let trustedHeaderExitCode = undefined;

  return {
    getScanText() {
      if (!scanTextComputed) {
        scanText = getStepErrorScanText(step);
        scanTextComputed = true;
      }
      return scanText;
    },
    getSplitHeaderBody() {
      if (!splitHeaderBody) {
        splitHeaderBody = splitHarnessHeaderAndOutput(this.getScanText());
      }
      return splitHeaderBody;
    },
    getTrustedSplit() {
      if (!trustedSplit) {
        const s = this.getSplitHeaderBody();
        trustedSplit = splitTrustedHarnessMetadataAndBody(
          this.getScanText(),
          s.hasOutputSection,
          s.headerPart,
          s.outputPart
        );
      }
      return trustedSplit;
    },
    getHeaderExitCode() {
      if (headerExitCode === undefined) {
        headerExitCode = extractHarnessExitCodeFromHeader(this.getSplitHeaderBody().headerPart);
      }
      return headerExitCode;
    },
    getTrustedHeaderExitCode() {
      if (trustedHeaderExitCode === undefined) {
        trustedHeaderExitCode = extractHarnessExitCodeFromHeader(this.getTrustedSplit().trustedHeader);
      }
      return trustedHeaderExitCode;
    },
    getBodyHasRealError() {
      if (bodyHasRealError === null) {
        bodyHasRealError = hasRealCodeErrorInCleanedText(this.getTrustedSplit().bodyText);
      }
      return bodyHasRealError;
    },
    getHeaderHasRealError() {
      if (headerHasRealError === null) {
        headerHasRealError = hasRealCodeErrorOutput(this.getTrustedSplit().trustedHeader);
      }
      return headerHasRealError;
    }
  };
}

export function isStepCanceledResult(step, bareTool = "", scanCtx = null) {
  if (!step || typeof step !== "object") return false;
  if (step.aborted === true || step.cancelled === true || step.canceled === true) return true;
  if (
    /^(?:cancelled|canceled|aborted|interrupted)$/i.test(
      String(step.status ?? step.stop_reason ?? step.stopReason ?? "")
    )
  ) {
    return true;
  }
  if (bareTool && READ_ONLY_INSPECT_TOOLS.has(bareTool)) return false;
  const rawCode = step.exit_code ?? step.exitCode;
  if (typeof rawCode === "number" && Number.isFinite(rawCode) && rawCode !== 0) return false;
  const ctx = scanCtx || createStepScanContext(step);
  const text = ctx.getScanText();
  if (!text) return false;
  const { trustedHeader } = ctx.getTrustedSplit();
  const headerExitCode = ctx.getTrustedHeaderExitCode();
  if (typeof headerExitCode === "number" && headerExitCode !== 0) return false;
  if (ctx.getBodyHasRealError() || ctx.getHeaderHasRealError()) return false;
  return Boolean(trustedHeader && STEP_CANCELED_TEXT_RE.test(trustedHeader));
}

const BG_TASK_LAUNCH_LINE_RE =
  /^\s*(?:tool is running as a background task|command is still running in the background|running as a background task|background task with task id)\b/i;

function splitHarnessHeaderAndOutput(text) {
  const normalized = String(text || "").replace(/\r\n/g, "\n").replace(/\r/g, "\n");
  const idxMatch = normalized.match(/(?:^|\n)(?:Log output|Command output):\s*(?:\n|$)/i);
  if (!idxMatch) {
    return { headerPart: normalized, outputPart: normalized, hasOutputSection: false };
  }
  return {
    headerPart: normalized.slice(0, idxMatch.index),
    outputPart: normalized.slice(idxMatch.index + idxMatch[0].length),
    hasOutputSection: true
  };
}

function isStepBackgroundLaunchResult(step, bareTool = "", scanCtx = null) {
  if (!step || typeof step !== "object") return false;
  if (bareTool !== "run_command") return false;
  if (step.status === "ERROR" || step.is_error === true || step.isError === true) return false;
  const code = step.exit_code ?? step.exitCode;
  if (typeof code === "number") return false;
  const ctx = scanCtx || createStepScanContext(step);
  const text = ctx.getScanText();
  if (!text) return false;
  const { headerPart } = ctx.getSplitHeaderBody();
  if (ctx.getHeaderExitCode() !== null) return false;
  for (const rawLine of headerPart.split("\n").slice(0, 6)) {
    const line = rawLine.trim();
    if (!line || /^(?:Created At|Completed At):\s+/i.test(line)) continue;
    if (BG_TASK_LAUNCH_LINE_RE.test(line)) return true;
  }
  return false;
}

function extractBackgroundTaskIdFromLaunch(step) {
  const text = typeof step?.content === "string" ? step.content : "";
  if (!text) return "";
  const { headerPart } = splitHarnessHeaderAndOutput(text);
  const m = headerPart.match(BG_TASK_ID_FROM_LAUNCH_RE);
  return m && m[1] ? m[1].trim().replace(/[.,;)\]]+$/, "") : "";
}

function hasTruthyArtifactMetadata(callArgs) {
  if (!callArgs || typeof callArgs !== "object") return false;
  const raw = callArgs.ArtifactMetadata ?? callArgs.artifactMetadata;
  if (!raw) return false;
  if (typeof raw === "object") return Object.keys(raw).length > 0;
  if (typeof raw === "string") {
    const unwrapped = unwrapQuotedWrapperArg(raw).trim().toLowerCase();
    return Boolean(unwrapped && unwrapped !== "false" && unwrapped !== "null" && unwrapped !== "undefined" && unwrapped !== "{}");
  }
  return Boolean(raw);
}

function isTruthyBooleanArg(raw) {
  if (raw === true) return true;
  if (typeof raw === "string") {
    return unwrapQuotedWrapperArg(raw).trim().toLowerCase() === "true";
  }
  return false;
}

function isEphemeralNonProjectPath(normFilePath, callArgs = null, options = {}) {
  if (hasTruthyArtifactMetadata(callArgs)) {
    return true;
  }
  if (!normFilePath) return false;
  const p = String(normFilePath).replace(/\\/g, "/").replace(/\/+/g, "/").toLowerCase();
  const wsNorm = options?.workspaceCwd ? normPath(options.workspaceCwd).replace(/\/+$/, "") : "";
  if (wsNorm) {
    const stripPrivate = (s) => s.replace(/^\/private(?=\/(?:var|tmp)(?:\/|$))/, "");
    const pCmp = stripPrivate(p);
    const wsCmp = stripPrivate(wsNorm);
    if (p === wsNorm || p.startsWith(`${wsNorm}/`) || pCmp === wsCmp || pCmp.startsWith(`${wsCmp}/`)) {
      return false;
    }
  }
  if (EPHEMERAL_BRAIN_PATH_RE.test(p)) return true;
  if (EPHEMERAL_OS_TEMP_PATH_RE.test(p)) return true;
  if (RUNTIME_OS_TMPDIR_NORM && p.startsWith(RUNTIME_OS_TMPDIR_NORM)) return true;
  return false;
}

function isZeroMatchMetaLine(line) {
  if (!line) return true;
  if (/^(?:Created At|Completed At):\s+/i.test(line)) return true;
  if (/^A pre-tool hook changed the arguments of this tool call before it ran\.(?:\s+Changed:\s+.+)?$/i.test(line)) {
    return true;
  }
  if (/^\$\s+/.test(line)) return true;
  if (/^(?:Command\s+)?exited with code\s+1\.?$/i.test(line)) return true;
  if (/^(?:Command|Log)\s+output:\s*$/i.test(line)) return true;
  if (/^(?:\(no output\)|No output from the command\.?)$/i.test(line)) return true;
  if (/^Log:\s+(?:file:\/\/\/?\S.*|\[[^\]]+\]\(file:\/\/[^)]+\)|(?:[a-zA-Z]:[\\/]|\/)[^\n]*\.(?:log|txt))$/i.test(line)) {
    return true;
  }
  return false;
}

function hasNonMetaZeroMatchOutput(outputText) {
  if (!outputText || typeof outputText !== "string") return false;
  let pos = 0;
  const len = outputText.length;
  while (pos < len) {
    let nl = outputText.indexOf("\n", pos);
    if (nl < 0) nl = len;
    let end = nl;
    if (end > pos && outputText.charCodeAt(end - 1) === 13) end -= 1;
    const rawLine = outputText.slice(pos, end);
    pos = nl + 1;
    const line = rawLine
      .trim()
      .replace(/^<\/?SYSTEM_MESSAGE>\s*/i, "")
      .replace(/\s*<\/?SYSTEM_MESSAGE>$/i, "")
      .trim();
    if (!isZeroMatchMetaLine(line)) return true;
  }
  return false;
}

function extractHarnessExitCode(text) {
  if (!text || typeof text !== "string") return null;
  const scanText = text.length > ERROR_SCAN_MAX_CHARS ? sliceUtf16HeadTail(text, ERROR_SCAN_MAX_CHARS) : text;
  const { headerPart } = splitHarnessHeaderAndOutput(scanText);
  return extractHarnessExitCodeFromHeader(headerPart);
}

function isZeroMatchFilterExit(commandText, outputText, explicitExitCode = null) {
  const effectiveCode =
    typeof explicitExitCode === "number" ? explicitExitCode : extractHarnessExitCode(outputText);
  if (effectiveCode !== 1) return false;
  if (!isZeroMatchFilterCommand(commandText)) return false;
  return !hasNonMetaZeroMatchOutput(outputText);
}

function analyzeDiagnosticFilePaths(bodyText) {
  if (!bodyText || typeof bodyText !== "string") {
    return { paths: [], hasUnattributedDiagnostic: false };
  }
  const out = [];
  const seen = new Set();
  let hasUnattributedDiagnostic = false;
  const lines = bodyText
    .replace(/\x1b\[[0-9;]*m/g, "")
    .replace(/\r\n/g, "\n")
    .replace(/\r/g, "\n")
    .split("\n");
  for (const rawLine of lines) {
    const trimmed = rawLine.trim();
    if (!trimmed) continue;
    if (/^error\s+TS\d{4}\s*:/i.test(trimmed)) {
      hasUnattributedDiagnostic = true;
      continue;
    }
    if (/^(?:https?:\/\/|file:\/\/|\$\s+|error\s+|warning\s+|found\s+\d+|✖|✔|- )/i.test(trimmed)) {
      continue;
    }
    const isIndented = /^\s/.test(rawLine);
    let candidateLine = trimmed;
    const pointerPrefix = candidateLine.match(/^(?:-->|┌─|╭─\[)\s*(.+)$/);
    if (pointerPrefix) {
      candidateLine = pointerPrefix[1].trim();
      if (trimmed.startsWith("╭─[") && candidateLine.endsWith("]")) {
        candidateLine = candidateLine.slice(0, -1).trim();
      }
    }
    let m = candidateLine.match(DIAG_LOCATED_FILE_RE);
    if (!m && !isIndented && !DIAG_PROSE_PREFIX_RE.test(candidateLine)) {
      m = candidateLine.match(DIAG_STANDALONE_FILE_RE);
    }
    const rawCandidate = m ? (m[1] || m[2] || m[3] || "").trim() : "";
    if (!rawCandidate || !DIAG_SOURCE_EXT_RE.test(rawCandidate)) {
      if (!isIndented && DIAG_UNATTRIBUTED_TOP_ERROR_RE.test(trimmed)) {
        hasUnattributedDiagnostic = true;
      }
      continue;
    }
    const rawNorm = normPath(rawCandidate);
    if (!rawNorm) {
      if (!isIndented && DIAG_UNATTRIBUTED_TOP_ERROR_RE.test(trimmed)) {
        hasUnattributedDiagnostic = true;
      }
      continue;
    }
    const norm = path.posix.normalize(rawNorm).replace(/^(?:\.\.?\/)+/, "");
    if (!norm || norm === "." || norm === "..") {
      if (!isIndented && DIAG_UNATTRIBUTED_TOP_ERROR_RE.test(trimmed)) {
        hasUnattributedDiagnostic = true;
      }
      continue;
    }
    if (/(?:^|\/)(?:node_modules|site-packages)\//i.test(norm)) continue;
    if (!seen.has(norm)) {
      seen.add(norm);
      out.push(norm);
    }
  }
  return { paths: out, hasUnattributedDiagnostic };
}

function normalizedPathsOverlap(diagPath, candidatePath) {
  if (!diagPath || !candidatePath) return false;
  const a = path.posix.normalize(String(diagPath)).replace(/^(?:\.\.?\/)+/, "");
  const b = path.posix.normalize(String(candidatePath)).replace(/^(?:\.\.?\/)+/, "");
  if (!a || !b || a === "." || b === ".") return false;
  if (a === b) return true;
  if (a.endsWith(`/${b}`) || b.endsWith(`/${a}`)) return true;
  return false;
}

function hasAnyPathOverlap(diagPaths, candidateFilesSet) {
  if (!candidateFilesSet || candidateFilesSet.size === 0) return false;
  for (const dp of diagPaths) {
    for (const cf of candidateFilesSet) {
      if (normalizedPathsOverlap(dp, cf)) return true;
    }
  }
  return false;
}

function isStaticTypeOrLintCheck(name = "", cmd = "") {
  const cleanedCmd = unwrapQuotedWrapperArg(String(cmd || "")).trim();
  if (cleanedCmd) {
    if (isFilterTerminalCommand(cleanedCmd)) return false;
    const { clauses, operators } = splitShellClauses(cleanedCmd);
    if (clauses.length === 0 || operators.includes("||")) return false;
    const nonSetup = clauses.filter((c) => !isPureSetupClause(c));
    if (nonSetup.length !== 1) return false;
    const singleClause = nonSetup[0];
    if (isReadOnlyClause(singleClause) || clauseHasFilterStage(singleClause)) return false;
    const stages = splitOutsideQuotes(singleClause, (s, i) => (s[i] === "|" ? 1 : 0));
    if (stages.length === 0) return false;
    const head = normalizeStageCommandHead(stages[0]);
    const stripped = stripRunnerPrefix(head);
    if (STATIC_CHECK_DIRECT_RE.test(stripped)) return true;
    const pmMatch = stripped.match(PM_SCRIPT_CALL_RE);
    if (pmMatch && pmMatch[1]) {
      const scriptName = pmMatch[1];
      return STATIC_PM_SCRIPT_NAME_RE.test(scriptName) && !NON_STATIC_SCRIPT_TOKEN_RE.test(scriptName);
    }
    return false;
  }
  const trimmedName = String(name || "").trim();
  if (!trimmedName) return false;
  if (TEST_RUNNER_CMD_RE.test(trimmedName) || NON_STATIC_SCRIPT_TOKEN_RE.test(trimmedName)) return false;
  return STATIC_CHECK_NAME_RE.test(trimmedName);
}

function isStrongVerifyPassBlock(block) {
  if (!block) return false;
  const cmd = unwrapQuotedWrapperArg(String(block.cmd || "")).trim();
  if (cmd) {
    if (isNonConvergingPassCommand(cmd)) return false;
    const { clauses } = getFailFastTrailingClauses(cmd);
    for (const clause of clauses) {
      if (isPureSetupClause(clause) || isReadOnlyClause(clause) || clauseHasFilterStage(clause)) continue;
      const stages = splitOutsideQuotes(clause, (s, i) => (s[i] === "|" ? 1 : 0));
      if (stages.length === 0) continue;
      const stripped = stripRunnerPrefix(normalizeStageCommandHead(stages[0]));
      if (STRONG_VERIFY_STAGE_RE.test(stripped)) return true;
    }
  }
  const isPureStaticCmd = Boolean(cmd && isStaticTypeOrLintCheck("", cmd));
  if (!isPureStaticCmd && block.name && STRONG_VERIFY_NAME_RE.test(String(block.name))) {
    return true;
  }
  if (
    !isPureStaticCmd &&
    block.body &&
    (/\b[1-9]\d*\s+passed\b/i.test(block.body) || /(?:^|\n)\s*(?:ℹ\s+)?pass\s+[1-9]\d*\b/im.test(block.body))
  ) {
    return true;
  }
  return false;
}

function evaluateRunChecksResult(text, activeCandidateFiles = null) {
  if (!text || typeof text !== "string") {
    return { recognized: false, outcome: "pass", profileContent: "" };
  }
  const normalized = text.replace(/\r\n/g, "\n").replace(/\r/g, "\n");
  const lines = normalized.split("\n");
  const blocks = [];
  let current = null;
  const headerMatch = normalized.match(/^Checks:\s*(\d+)\/(\d+)\s+passed(?:,\s*(\d+)\s+failed)?/m);
  const sawHeader = Boolean(headerMatch);
  const headerPassedCount = headerMatch ? Number(headerMatch[1]) : 0;
  const headerTotalCount = headerMatch ? Number(headerMatch[2]) : 0;
  const headerFailedCount = headerMatch
    ? headerMatch[3] !== undefined
      ? Number(headerMatch[3])
      : Math.max(0, headerTotalCount - headerPassedCount)
    : 0;

  const flush = () => {
    if (!current) return;
    current.body = current.bodyLines.join("\n").trim();
    delete current.bodyLines;
    blocks.push(current);
    current = null;
  };

  for (const line of lines) {
    const compactPass = line.match(/^- \[PASS[^\]]*\]\s+(.+?)(?:\s+\(`(.+?)`\))?:\s*(.*)$/);
    if (compactPass) {
      flush();
      blocks.push({
        kind: "pass",
        name: stripCheckDurationSuffix(compactPass[1] || ""),
        cmd: (compactPass[2] || "").trim(),
        body: (compactPass[3] || "").trim(),
        exitCode: 0,
        rawLine: line
      });
      continue;
    }
    const heading = line.match(/^## \[(PASS|FAIL|TIMEOUT|ERROR|SKIPPED)([^\]]*)\]\s*(.*)$/i);
    if (heading) {
      flush();
      const tag = heading[1].toUpperCase();
      const meta = heading[2] || "";
      const name = stripCheckDurationSuffix(heading[3] || "");
      const exitMatch = meta.match(/exit\s+(\d+)/i);
      const exitCode = exitMatch ? Number(exitMatch[1]) : tag === "PASS" ? 0 : null;
      current = {
        kind: tag.toLowerCase(),
        name,
        cmd: "",
        exitCode,
        bodyLines: [],
        sawCmdLine: false,
        rawLine: line
      };
      continue;
    }
    if (current) {
      if (!current.sawCmdLine && /^\$\s+/.test(line.trim())) {
        current.cmd = line.trim().replace(/^\$\s+/, "").trim();
        current.sawCmdLine = true;
      } else {
        current.bodyLines.push(line);
      }
    }
  }
  flush();

  if (!sawHeader && blocks.length === 0) {
    return { recognized: false, outcome: "pass", profileContent: "" };
  }

  const passBlocks = blocks.filter((b) => b.kind === "pass");
  const convergingPassBlocks = passBlocks.filter((b) => !b.cmd || !isNonConvergingPassCommand(b.cmd));
  const timeoutOrSkippedBlocks = [];
  const hasStrongPass = convergingPassBlocks.some((b) => isStrongVerifyPassBlock(b));

  const realFailBlocks = [];
  const benignBlocks = [];
  for (const b of blocks) {
    if (b.kind === "error") {
      realFailBlocks.push(b);
      continue;
    }
    if (b.kind === "timeout") {
      if (hasRealCodeErrorOutput(b.body || "")) {
        realFailBlocks.push(b);
      } else {
        timeoutOrSkippedBlocks.push(b);
      }
      continue;
    }
    if (b.kind === "skipped") {
      timeoutOrSkippedBlocks.push(b);
      continue;
    }
    if (b.kind !== "fail") continue;
    if (isZeroMatchFilterExit(b.cmd, b.body, b.exitCode)) {
      benignBlocks.push({ ...b, benignReason: "zero_match_filter" });
      continue;
    }
    if (isAdhocInspectionRunCheckBlock(b.name, b.cmd)) {
      benignBlocks.push({ ...b, benignReason: "adhoc_inspection" });
      continue;
    }
    if (
      hasStrongPass &&
      activeCandidateFiles &&
      activeCandidateFiles.size > 0 &&
      isStaticTypeOrLintCheck(b.name, b.cmd) &&
      !STATIC_CHECK_CRASH_RE.test(b.body || "") &&
      !STATIC_CHECK_CRASH_BANNER_RE.test(b.body || "")
    ) {
      const { paths: diagPaths, hasUnattributedDiagnostic } = analyzeDiagnosticFilePaths(b.body);
      if (!hasUnattributedDiagnostic && diagPaths.length > 0 && !hasAnyPathOverlap(diagPaths, activeCandidateFiles)) {
        benignBlocks.push({ ...b, benignReason: "unrelated_static_noise" });
        continue;
      }
    }
    realFailBlocks.push(b);
  }

  const blockResults = [
    ...convergingPassBlocks.map((b) => ({
      name: b.name || formatCheckDisplayName("", b.cmd),
      cmd: b.cmd || "",
      kind: classifyCheckKind(b.name, b.cmd),
      outcome: "pass",
      exitCode: 0,
      body: b.body || ""
    })),
    ...timeoutOrSkippedBlocks
      .filter((b) => b.kind === "timeout")
      .map((b) => ({
        name: b.name || formatCheckDisplayName("", b.cmd),
        cmd: b.cmd || "",
        kind: classifyCheckKind(b.name, b.cmd),
        outcome: "timeout",
        exitCode: b.exitCode === 124 ? 124 : null,
        body: b.body || ""
      })),
    ...realFailBlocks.map((b) => ({
      name: b.name || formatCheckDisplayName("", b.cmd),
      cmd: b.cmd || "",
      kind: classifyCheckKind(b.name, b.cmd),
      outcome: "fail",
      exitCode: typeof b.exitCode === "number" && b.exitCode > 0 ? b.exitCode : 1,
      body: b.body || ""
    }))
  ];

  const accountedNonPass = realFailBlocks.length + timeoutOrSkippedBlocks.length + benignBlocks.length;
  const missingFailureCount =
    headerFailedCount > 0 && accountedNonPass < headerFailedCount
      ? headerFailedCount - accountedNonPass
      : 0;
  if (missingFailureCount > 0) {
    blockResults.push({
      name: "",
      cmd: "",
      kind: "check",
      outcome: "fail",
      exitCode: null,
      body: "",
      missingDetails: true,
      missingFailureCount,
      summaryHeader: headerMatch ? headerMatch[0].trim() : `Checks: ${headerPassedCount}/${headerTotalCount} passed, ${headerFailedCount} failed`
    });
  }
  if (realFailBlocks.length > 0 || missingFailureCount > 0) {
    const profileParts = [
      ...passBlocks.map((b) => `${b.rawLine}\n${b.body || ""}`),
      ...realFailBlocks.map((b) => `${b.rawLine}\n${b.body || ""}`)
    ];
    return {
      recognized: true,
      outcome: "fail",
      profileContent: profileParts.length > 0 ? profileParts.join("\n\n") : normalized,
      blockResults,
      headerTotalCount,
      headerFailedCount,
      missingFailureCount
    };
  }
  if (timeoutOrSkippedBlocks.length > 0) {
    return { recognized: true, outcome: "timeout_only", profileContent: "", blockResults, headerTotalCount, headerFailedCount, missingFailureCount: 0 };
  }
  if (
    convergingPassBlocks.length > 0 ||
    (passBlocks.length === 0 && sawHeader && headerFailedCount === 0 && headerPassedCount > 0)
  ) {
    return { recognized: true, outcome: "pass", profileContent: "", blockResults, headerTotalCount, headerFailedCount, missingFailureCount: 0 };
  }
  if (benignBlocks.length > 0) {
    return { recognized: true, outcome: "neutral", profileContent: "", blockResults, headerTotalCount, headerFailedCount, missingFailureCount: 0 };
  }
  return { recognized: true, outcome: "neutral", profileContent: "", blockResults, headerTotalCount, headerFailedCount, missingFailureCount: 0 };
}

function stripHarnessMetaLinesForErrorScan(rawText) {
  if (!rawText || typeof rawText !== "string") return "";
  const lines = rawText
    .replace(/\x1b\[[0-9;]*m/g, "")
    .replace(/\r\n/g, "\n")
    .replace(/\r/g, "\n")
    .split("\n");
  const kept = [];
  for (const rawLine of lines) {
    const trimmed = rawLine.trim();
    if (!trimmed) continue;
    if (/^(?:Created At|Completed At|Task|Status|Task Description):\s+/i.test(trimmed)) continue;
    if (/^\[Message\]\s+(?:timestamp|sender|priority|content)=/i.test(trimmed)) continue;
    if (/^A pre-tool hook changed the arguments of this tool call before it ran\b/i.test(trimmed)) continue;
    if (/^(?:The tool's output was truncated|Here is a preview with the middle of the output truncated)/i.test(trimmed)) {
      continue;
    }
    if (/^(?:Command\s+)?exited with code\s+\d+\.?$/i.test(trimmed)) continue;
    if (/^(?:Command output|Log output):\s*$/i.test(trimmed)) continue;
    if (/^No output from the command\.?$/i.test(trimmed)) continue;
    if (/^Log:\s+(?:file:\/\/\/?\S.*|\[[^\]]+\]\(file:\/\/[^)]+\)|(?:[a-zA-Z]:[\\/]|\/)[^\n]*\.(?:log|txt))$/i.test(trimmed)) {
      continue;
    }
    kept.push(rawLine);
  }
  return kept.join("\n").trim();
}

function splitTrustedHarnessMetadataAndBody(rawText, hasOutputSection, headerPart, outputPart) {
  if (hasOutputSection === undefined) {
    const split = splitHarnessHeaderAndOutput(rawText);
    hasOutputSection = split.hasOutputSection;
    headerPart = split.headerPart;
    outputPart = split.outputPart;
  }
  if (hasOutputSection) {
    return {
      trustedHeader: String(headerPart || ""),
      bodyText: stripHarnessMetaLinesForErrorScan(outputPart || "")
    };
  }
  const lines = String(rawText || "").replace(/\r\n/g, "\n").replace(/\r/g, "\n").split("\n");
  const headerLines = [];
  const bodyLines = [];
  let inHeader = true;
  for (const rawLine of lines) {
    const trimmed = rawLine.trim();
    if (inHeader) {
      if (!trimmed) continue;
      if (
        /^(?:Created At|Completed At|Task|Status|Task Description):/i.test(trimmed) ||
        /^\[Message\]/i.test(trimmed) ||
        /^A pre-tool hook changed/i.test(trimmed) ||
        /^The tool's output was truncated/i.test(trimmed) ||
        /^Here is a preview/i.test(trimmed) ||
        /^No output from the command\.?$/i.test(trimmed) ||
        /^(?:Command\s+)?exited with code\s+\d+\.?$/i.test(trimmed) ||
        /^Log:\s+(?:file:\/\/\/?\S.*|\[[^\]]+\]\(file:\/\/[^)]+\)|(?:[a-zA-Z]:[\\/]|\/)[^\n]*\.(?:log|txt))$/i.test(trimmed) ||
        HARNESS_TIMEOUT_LINE_RE.test(trimmed) ||
        HARNESS_CANCELED_LINE_RE.test(trimmed) ||
        /\b(?:was killed|killed by user|terminated by user)\b/i.test(trimmed)
      ) {
        headerLines.push(trimmed);
        continue;
      }
      inHeader = false;
    }
    bodyLines.push(rawLine);
  }
  return {
    trustedHeader: headerLines.join("\n"),
    bodyText: stripHarnessMetaLinesForErrorScan(bodyLines.join("\n"))
  };
}

function hasRealCodeErrorInCleanedText(cleaned) {
  if (!cleaned) return false;
  if (REAL_CODE_ERROR_TEXT_RE.test(cleaned)) return true;
  if (/\b([1-9]\d*)\s+failed\b/i.test(cleaned)) return true;
  return false;
}

function hasRealCodeErrorOutput(rawBody) {
  if (!rawBody || typeof rawBody !== "string") return false;
  const scanBody = rawBody.length > ERROR_SCAN_MAX_CHARS ? sliceUtf16HeadTail(rawBody, ERROR_SCAN_MAX_CHARS) : rawBody;
  const cleaned = stripHarnessMetaLinesForErrorScan(scanBody);
  return hasRealCodeErrorInCleanedText(cleaned);
}

function extractCheckErrorDetails(rawBody) {
  const cappedBody =
    typeof rawBody === "string" && rawBody.length > ERROR_SCAN_MAX_CHARS * 2
      ? sliceUtf16HeadTail(rawBody, ERROR_SCAN_MAX_CHARS * 2)
      : rawBody;
  const cleaned = stripHarnessMetaLinesForErrorScan(cappedBody);
  if (!cleaned) return { firstErrorLine: "", errorExcerpt: "" };
  let redacted = cleaned;
  try {
    redacted = redactSecrets(cleaned).text;
  } catch {}
  const lines = redacted
    .split("\n")
    .map((l) => l.replace(/\s+$/g, ""))
    .filter((l) => l.trim().length > 0);
  if (lines.length === 0) return { firstErrorLine: "", errorExcerpt: "" };

  let anchorIdx = -1;
  for (let idx = 0; idx < lines.length; idx++) {
    if (REAL_CODE_ERROR_TEXT_RE.test(lines[idx])) {
      anchorIdx = idx;
      break;
    }
  }
  if (anchorIdx < 0) {
    for (let idx = 0; idx < lines.length; idx++) {
      if (/\b(?:error|fail(?:ed|ure)?|exception|assert|panic|fatal)\b/i.test(lines[idx]) && !/\b0\s+(?:errors?|failed)\b/i.test(lines[idx])) {
        anchorIdx = idx;
        break;
      }
    }
  }
  const firstIdx = anchorIdx >= 0 ? anchorIdx : 0;
  const firstErrorLine = lines[firstIdx].trim().slice(0, 220);

  const startIdx = Math.max(0, firstIdx - 1);
  const selected = [];
  let charBudget = 0;
  for (let idx = startIdx; idx < lines.length && selected.length < 10; idx++) {
    const line = lines[idx].slice(0, 260);
    if (charBudget + line.length + 1 > 1000 && selected.length > 0) break;
    selected.push(line);
    charBudget += line.length + 1;
  }
  return {
    firstErrorLine,
    errorExcerpt: selected.join("\n")
  };
}

function classifyCheckCompletionOutcome({
  verb = "",
  rawText = "",
  headerPart = "",
  outputPart = "",
  hasOutputSection = false,
  explicitExitCode = null,
  precomputedTrusted = null,
  precomputedBodyHasRealErr = null,
  precomputedHeaderExitCode = undefined
} = {}) {
  const { trustedHeader, bodyText } = precomputedTrusted
    ? precomputedTrusted
    : splitTrustedHarnessMetadataAndBody(
        rawText,
        hasOutputSection,
        headerPart,
        outputPart
      );
  const lowerVerb = String(verb || "").toLowerCase();
  if (
    lowerVerb.includes("cancel") ||
    STEP_CANCELED_TEXT_RE.test(trustedHeader) ||
    /^\s*Status:\s*(?:CANCELED|CANCELLED|KILLED|ABORTED)\b/im.test(trustedHeader) ||
    /\b(?:was killed|killed by user|terminated by user)\b/i.test(trustedHeader)
  ) {
    return { outcome: "canceled", exitCode: null, body: bodyText };
  }

  const exitCode =
    typeof explicitExitCode === "number" && Number.isFinite(explicitExitCode)
      ? explicitExitCode
      : precomputedHeaderExitCode !== undefined
        ? precomputedHeaderExitCode
        : extractHarnessExitCodeFromHeader(trustedHeader);
  const hasTrustedTimeout = hasOutputSection
    ? STEP_PURE_TIMEOUT_TEXT_RE.test(trustedHeader) || HARNESS_TIMEOUT_LINE_RE.test(trustedHeader)
    : HARNESS_TIMEOUT_LINE_RE.test(trustedHeader);
  const hasRealErr =
    typeof precomputedBodyHasRealErr === "boolean"
      ? precomputedBodyHasRealErr
      : hasRealCodeErrorInCleanedText(bodyText);

  if (hasTrustedTimeout) {
    if (hasRealErr) {
      return {
        outcome: "fail",
        exitCode: typeof exitCode === "number" && exitCode > 0 ? exitCode : 1,
        body: bodyText
      };
    }
    if (exitCode === null || exitCode === 124) {
      return {
        outcome: "timeout",
        exitCode: exitCode === 124 ? 124 : null,
        body: bodyText
      };
    }
  }

  if (lowerVerb.includes("failed with error")) {
    return {
      outcome: "fail",
      exitCode: typeof exitCode === "number" && exitCode > 0 ? exitCode : 1,
      body: bodyText
    };
  }
  if (exitCode === 0) {
    return { outcome: "pass", exitCode: 0, body: bodyText };
  }
  if (typeof exitCode === "number" && exitCode > 0) {
    return { outcome: "fail", exitCode, body: bodyText };
  }
  return null;
}

function parseSingleBackgroundTaskCompletion(segmentText) {
  if (!segmentText || typeof segmentText !== "string") return null;
  const finishMatch = segmentText.match(BG_TASK_SYSTEM_FINISH_RE);
  let taskId = finishMatch && finishMatch[1] ? finishMatch[1].trim() : "";
  let verb = finishMatch && finishMatch[2] ? finishMatch[2].toLowerCase() : "";
  let afterBanner = finishMatch ? segmentText.slice((finishMatch.index || 0) + finishMatch[0].length) : "";
  if (!taskId) {
    const senderMatch = segmentText.match(BG_TASK_SENDER_RE);
    if (!senderMatch || !senderMatch[1]) return null;
    taskId = senderMatch[1].trim();
    afterBanner = segmentText;
  }
  const { headerPart: harnessHeader, outputPart: rawCmdOutput, hasOutputSection } = splitHarnessHeaderAndOutput(afterBanner);
  const cmdOutput =
    hasOutputSection || finishMatch
      ? rawCmdOutput
      : rawCmdOutput.replace(/^\s*\[Message\][^\n]*(?:\n|$)/i, "");

  const classified = classifyCheckCompletionOutcome({
    verb,
    rawText: afterBanner,
    headerPart: harnessHeader,
    outputPart: cmdOutput,
    hasOutputSection
  });
  if (!classified) return null;
  return {
    taskId,
    outcome: classified.outcome,
    exitCode: classified.exitCode,
    body: classified.body
  };
}

function parseBackgroundTaskCompletions(msgText) {
  if (!msgText || typeof msgText !== "string") return [];
  const stripped = msgText
    .replace(/\r\n/g, "\n")
    .replace(/\r/g, "\n")
    .replace(/<\/?SYSTEM_MESSAGE>/gi, "\n");
  const segments = stripped.split(
    /(?=(?:^|\n)\s*(?:\[Message\]\s+(?:timestamp|sender|priority|content)=|Task\s+id\s+"[^"]+"\s+(?:finished|failed|was cancel(?:ed|led))\b))/i
  );
  const out = [];
  for (const seg of segments) {
    const parsed = parseSingleBackgroundTaskCompletion(seg.trim());
    if (parsed) out.push(parsed);
  }
  return out;
}

function isStepTimeoutOnlyResult(step, bareTool = "", scanCtx = null, precomputedBgLaunch = null) {
  if (!step || typeof step !== "object") return false;
  const ctx = scanCtx || createStepScanContext(step);
  const isBgLaunch =
    typeof precomputedBgLaunch === "boolean"
      ? precomputedBgLaunch
      : isStepBackgroundLaunchResult(step, bareTool, ctx);
  if (isBgLaunch) return false;
  const text = ctx.getScanText();
  // Never mask atomic/edit errors or explicit FAIL/ERROR banners as timeout-only
  if (
    text &&
    (text.includes("Atomic edit aborted") ||
      text.includes("Partial edit applied") ||
      text.includes("Tool error (") ||
      text.includes("Verify [FAIL") ||
      text.includes("## [FAIL") ||
      text.includes("## [ERROR"))
  ) {
    return false;
  }
  if (text && (text.includes("Verify [TIMEOUT") || text.includes("Verify [NOT RUN:"))) {
    const idx = text.indexOf("Verify [TIMEOUT");
    const afterVerify = idx >= 0 ? text.slice(idx).replace(/^Verify \[TIMEOUT[^\]]*\][^\n]*(?:\n|$)/i, "") : "";
    return !hasRealCodeErrorOutput(afterVerify);
  }
  if (text && (text.includes("## [TIMEOUT") || text.includes("## [SKIPPED]"))) {
    return !hasRealCodeErrorOutput(text);
  }
  const rawCode = step.exit_code ?? step.exitCode;
  const explicitCode = typeof rawCode === "number" && Number.isFinite(rawCode) ? rawCode : null;
  if (step.timed_out === true || step.timedOut === true) {
    return !hasRealCodeErrorOutput(text) && (explicitCode === null || explicitCode === 124);
  }
  if (text && (!bareTool || !READ_ONLY_INSPECT_TOOLS.has(bareTool))) {
    const { headerPart, outputPart, hasOutputSection } = ctx.getSplitHeaderBody();
    const classified = classifyCheckCompletionOutcome({
      rawText: text,
      headerPart,
      outputPart,
      hasOutputSection,
      explicitExitCode: explicitCode,
      precomputedTrusted: ctx.getTrustedSplit(),
      precomputedBodyHasRealErr: ctx.getBodyHasRealError(),
      precomputedHeaderExitCode: ctx.getTrustedHeaderExitCode()
    });
    if (classified && classified.outcome === "timeout") {
      return true;
    }
  }
  return false;
}

function extractFailureProfile(failedResults) {
  let errorKind = "generic";
  let passedCount = null;
  for (const r of failedResults) {
    const text = typeof r?.content === "string" ? r.content : "";
    if (!text) continue;
    const passMatches = [
      ...text.matchAll(/\b(\d+)\s+passed\b/gi),
      ...text.matchAll(/(?:^|\n)\s*pass\s+(\d+)\b/gim)
    ];
    for (const m of passMatches) {
      const n = Number(m[1]);
      if (Number.isFinite(n) && n >= 0 && (passedCount === null || n > passedCount)) {
        passedCount = n;
      }
    }
    if (errorKind === "generic") {
      if (text.includes("Atomic edit aborted") || text.includes("Partial edit applied")) {
        errorKind = "edit_error";
      } else {
        const m = text.match(SPECIFIC_ERROR_KIND_RE);
        if (m && m[1]) {
          errorKind = m[1].toLowerCase().replace(/^error\[|\]$/g, "");
        } else if (/(?:^|\n)\s*E\s+assert\b/m.test(text) || /\bAssertionError\b/i.test(text)) {
          errorKind = "assertionerror";
        }
      }
    }
  }
  return { errorKind, passedCount };
}

function isStepFailureResult(step, bareTool = "", scanCtx = null, precomputed = null) {
  if (!step || typeof step !== "object") return false;
  const ctx = scanCtx || createStepScanContext(step);
  const canceled =
    typeof precomputed?.canceled === "boolean"
      ? precomputed.canceled
      : isStepCanceledResult(step, bareTool, ctx);
  if (canceled) return false;
  const bgLaunch =
    typeof precomputed?.bgLaunch === "boolean"
      ? precomputed.bgLaunch
      : isStepBackgroundLaunchResult(step, bareTool, ctx);
  if (bgLaunch) return false;
  const timeoutOnly =
    typeof precomputed?.timeoutOnly === "boolean"
      ? precomputed.timeoutOnly
      : isStepTimeoutOnlyResult(step, bareTool, ctx, bgLaunch);
  if (timeoutOnly) return false;
  if (step.status === "ERROR" || step.is_error === true || step.isError === true) return true;
  const code = step.exit_code ?? step.exitCode;
  if (typeof code === "number" && code !== 0) return true;
  const text = ctx.getScanText();
  if (!text) return false;
  if (
    text.includes("Encountered error in step execution") ||
    text.includes("Atomic edit aborted") ||
    text.includes("Partial edit applied") ||
    text.includes("Tool error (") ||
    text.includes("Verify [FAIL") ||
    text.includes("## [FAIL") ||
    text.includes("## [ERROR")
  ) {
    return true;
  }
  // Explicit zero exit code or SUCCESS status without harness failure banners means command succeeded
  if (code === 0 || step.status === "SUCCESS") return false;
  // Never infer command failure from source code contents returned by read/search tools
  if (bareTool && READ_ONLY_INSPECT_TOOLS.has(bareTool)) return false;
  if (/(?:exit(?:ed)?(?:\s+with)?\s+code|FAIL\s*\(exit)\s*:?\s*[1-9]\d*/i.test(text)) {
    return true;
  }
  if (
    /(?:^|\n)\s*(?:AssertionError|TypeError|SyntaxError|ReferenceError|ImportError|ModuleNotFoundError|ValueError|NameError|AttributeError|KeyError|IndexError|FileNotFoundError|RuntimeError|IndentationError|ZeroDivisionError|ZodError|✖\s+|not ok\s+\d+|FAIL\s+\S)/m.test(
      text
    )
  ) {
    return true;
  }
  const failCountMatch = text.match(/\b(\d+)\s+failed\b/i);
  if (failCountMatch && Number(failCountMatch[1]) > 0) {
    return true;
  }
  return false;
}

function extractApplyEditsVerifyCommand(args) {
  if (!args || typeof args !== "object" || !args.verify) return "";
  return unwrapQuotedWrapperArg(
    typeof args.verify === "string" ? args.verify : String(args.verify?.command ?? "")
  ).trim();
}

function parseApplyEditsList(rawEdits) {
  if (Array.isArray(rawEdits)) return rawEdits;
  if (typeof rawEdits === "string") {
    const trimmed = rawEdits.trim();
    if (trimmed.startsWith("[")) {
      try {
        const parsed = JSON.parse(trimmed);
        if (Array.isArray(parsed)) return parsed;
      } catch {}
    }
  }
  return [];
}

const APPLY_EDITS_ABORT_NO_WRITE_RE =
  /^\s*(?:(?:Atomic edit aborted|Edit aborted|Validation failed)\s*\(0 files modified\)|Write failed \(changes rolled back\)|(?:Dry run validated|Partial dry-run)\b|Encountered error in step execution|Tool error \(|Error(?:\s*\[[A-Z0-9_]+\])?:)/i;
const APPLY_EDITS_PARTIAL_ROLLBACK_RE =
  /^\s*(?:Partial rollback\b|Write failed \(partial rollback failed for:)/i;
const APPLY_EDITS_PARTIAL_APPLIED_RE = /^\s*Partial edit applied\b/i;
const SINGLE_FILE_EDIT_PLAIN_ERROR_RE =
  /^\s*(?:Error(?:\s*\[[A-Z0-9_]+\])?:|Failed to\s+(?:edit|write|replace|update|create)\b|no edits were applied\b|no replacement was performed\b|target(?:\s+(?:text|content|string))?\s+(?:was\s+)?not found\b)/i;

function stripLeadingHarnessMeta(rawText) {
  if (!rawText || typeof rawText !== "string") return "";
  const lines = rawText.replace(/\r\n/g, "\n").replace(/\r/g, "\n").split("\n");
  let idx = 0;
  while (idx < lines.length) {
    const trimmed = lines[idx].trim();
    if (
      !trimmed ||
      /^(?:Created At|Completed At):\s+/i.test(trimmed) ||
      /^A pre-tool hook changed the arguments of this tool call before it ran\b/i.test(trimmed)
    ) {
      idx += 1;
      continue;
    }
    break;
  }
  return lines.slice(idx).join("\n");
}

function extractApplyEditsPartialAppliedPaths(rawText, effArgs, candidateEditedPaths, options) {
  if (!rawText) {
    return candidateEditedPaths;
  }
  const appliedBlockMatch = rawText.match(/(?:^|\n)Applied:\r?\n([\s\S]*?)(\r?\n\s*Failed\b|\r?\n\s*Verify\b|$)/i);
  if (!appliedBlockMatch) {
    return candidateEditedPaths;
  }
  const appliedBody = appliedBlockMatch[1];
  const reachedNextSection = Boolean(appliedBlockMatch[2]);
  if (
    /\.\.\.\s*\[truncated/i.test(appliedBody) ||
    (!reachedNextSection &&
      (/\.\.\.\s*\[truncated/i.test(rawText) || /The tool's output was truncated/i.test(rawText)))
  ) {
    return candidateEditedPaths;
  }
  const baseCwd = effArgs?.cwd || "";
  const wsCwd = options?.workspaceCwd || "";
  const candidateSet = new Set(candidateEditedPaths);
  const out = [];
  const seen = new Set();
  for (const line of appliedBody.split(/\r?\n/)) {
    const m = line.match(/^\s*-\s+(.+?):\s+(?:created|updated\b)/i);
    if (!m) continue;
    const rawRel = m[1];
    let resolved = normPath(rawRel, baseCwd);
    if (resolved && !candidateSet.has(resolved)) {
      const wsResolved = wsCwd && !baseCwd ? normPath(rawRel, wsCwd) : "";
      if (wsResolved && candidateSet.has(wsResolved)) {
        resolved = wsResolved;
      } else {
        const overlapping = candidateEditedPaths.filter((cand) => normalizedPathsOverlap(resolved, cand));
        if (overlapping.length === 1) {
          resolved = overlapping[0];
        }
      }
    }
    if (resolved && !seen.has(resolved) && !isEphemeralNonProjectPath(resolved, null, options)) {
      seen.add(resolved);
      out.push(resolved);
    }
  }
  return out;
}

function extractApplyEditsPartialRollbackPaths(rawText, effArgs, options) {
  const firstLine = String(rawText || "").trimStart().split(/\r?\n/, 1)[0];
  if (!/^Partial rollback\s+\{/i.test(firstLine)) return [];
  let receipt = null;
  try {
    receipt = JSON.parse(firstLine.slice("Partial rollback ".length));
  } catch {
    return [];
  }
  const edits = parseApplyEditsList(effArgs?.edits);
  if (!receipt || !Array.isArray(receipt.changed) || edits.length === 0) return [];
  const baseCwd = typeof receipt.cwd === "string" && receipt.cwd ? receipt.cwd : effArgs?.cwd || "";
  const out = [];
  const seen = new Set();
  for (const idx of receipt.changed) {
    if (!Number.isInteger(idx) || idx < 0 || idx >= edits.length) continue;
    const rawPath = edits[idx]?.path;
    if (!rawPath) continue;
    const p = normPath(rawPath, baseCwd);
    if (p && !seen.has(p) && !isEphemeralNonProjectPath(p, null, options)) {
      seen.add(p);
      out.push(p);
    }
  }
  return out;
}

function extractApplyEditsVerifyBody(bodyText, verifyMatch) {
  if (!verifyMatch) return null;
  const afterBracket = bodyText.slice((verifyMatch.index || 0) + verifyMatch[0].length);
  const nlIdx = afterBracket.indexOf("\n");
  const bannerRest = nlIdx >= 0 ? afterBracket.slice(0, nlIdx) : afterBracket;
  const afterNewline = nlIdx >= 0 ? afterBracket.slice(nlIdx + 1) : "";
  let inlineAfterColon = "";
  const backtickColon = bannerRest.match(/^\s*`[^`]*`\s*:\s*(.*)$/);
  if (backtickColon) {
    inlineAfterColon = backtickColon[1].trim();
  } else if (/^\s*:/.test(bannerRest)) {
    inlineAfterColon = bannerRest.replace(/^\s*:\s*/, "").trim();
  }
  return [inlineAfterColon, afterNewline].filter(Boolean).join("\n").trim();
}

function evaluateApplyEditsResult({
  resultStep,
  effArgs = null,
  candidateEditedPaths = [],
  options = {},
  hasVerify = false,
  isFailed = false,
  isTimeoutOnly = false
}) {
  if (!resultStep || typeof resultStep !== "object") {
    return {
      appliedPaths: candidateEditedPaths,
      editApplied: candidateEditedPaths.length > 0,
      editPhaseFailed: false,
      verifyRan: false,
      verifyStatus: "none",
      verifyExitCode: null,
      verifyBody: null
    };
  }
  const rawText = typeof resultStep.content === "string" ? resultStep.content : "";
  const bodyText = stripLeadingHarnessMeta(rawText);
  const explicitRawCode = resultStep.exit_code ?? resultStep.exitCode;
  const explicitCode =
    typeof explicitRawCode === "number" && Number.isFinite(explicitRawCode) ? explicitRawCode : null;

  // Complete edit-phase abort, host/validation error, or dry-run (0 files modified) -> never ran verify
  if (APPLY_EDITS_ABORT_NO_WRITE_RE.test(bodyText)) {
    const isDryRunBanner = /^\s*Dry run validated\b/i.test(bodyText);
    return {
      appliedPaths: [],
      editApplied: false,
      editPhaseFailed: !isDryRunBanner,
      verifyRan: false,
      verifyStatus: "not_run",
      verifyExitCode: null,
      verifyBody: null
    };
  }

  // Commit rollback failure -> verify never ran
  if (APPLY_EDITS_PARTIAL_ROLLBACK_RE.test(bodyText)) {
    const changed = extractApplyEditsPartialRollbackPaths(bodyText, effArgs, options);
    return {
      appliedPaths: changed,
      editApplied: changed.length > 0,
      editPhaseFailed: true,
      verifyRan: false,
      verifyStatus: "not_run",
      verifyExitCode: null,
      verifyBody: null
    };
  }

  const isPartialApplied = APPLY_EDITS_PARTIAL_APPLIED_RE.test(bodyText);
  const appliedPaths = isPartialApplied
    ? extractApplyEditsPartialAppliedPaths(bodyText, effArgs, candidateEditedPaths, options)
    : candidateEditedPaths;
  const verifySkippedBanner =
    isPartialApplied && /(?:^|\n)Verify skipped because failed file\(s\) remain\b/i.test(bodyText);

  // Match the FIRST Verify [...] banner so echoed stdout (e.g. test fixtures quoting "Verify [FAIL") cannot override Verify [PASS]
  const firstVerifyMatch = verifySkippedBanner
    ? null
    : bodyText.match(/(?:^|\n)Verify\s*\[(NOT RUN:|PASS\b|FAIL\b|TIMEOUT\b)([^\]]*)\]/i);
  const verifyTag = firstVerifyMatch ? firstVerifyMatch[1].toUpperCase() : "";
  const verifyMeta = firstVerifyMatch ? firstVerifyMatch[2] || "" : "";
  const hasExplicitVerifyResult = verifyTag === "PASS" || verifyTag === "FAIL" || verifyTag === "TIMEOUT";

  if (isPartialApplied && (!hasVerify || verifySkippedBanner || !hasExplicitVerifyResult)) {
    return {
      appliedPaths,
      editApplied: appliedPaths.length > 0,
      editPhaseFailed: true,
      verifyRan: false,
      verifyStatus: "not_run",
      verifyExitCode: null,
      verifyBody: null
    };
  }

  if (verifyTag === "NOT RUN:") {
    const hasAppliedBanner = /(?:^|\n)Applied edits to\b/i.test(bodyText);
    const stepExplicitError =
      resultStep.status === "ERROR" || resultStep.is_error === true || resultStep.isError === true;
    const didApply = hasAppliedBanner || (!stepExplicitError && !isFailed);
    return {
      appliedPaths: didApply ? appliedPaths : [],
      editApplied: didApply && appliedPaths.length > 0,
      editPhaseFailed: !didApply,
      verifyRan: false,
      verifyStatus: "not_run",
      verifyExitCode: null,
      verifyBody: null
    };
  }

  if (verifyTag === "FAIL") {
    const codeMatch = verifyMeta.match(/\bexit\s+(\d+)/i);
    const parsedCode = codeMatch ? Number(codeMatch[1]) : null;
    const verifyExitCode =
      typeof parsedCode === "number" && parsedCode > 0
        ? parsedCode
        : typeof explicitCode === "number" && explicitCode > 0
          ? explicitCode
          : 1;
    const verifyBody = extractApplyEditsVerifyBody(bodyText, firstVerifyMatch);
    const verifyCmd = hasVerify ? extractApplyEditsVerifyCommand(effArgs) : "";
    if (hasVerify && verifyCmd && isZeroMatchFilterExit(verifyCmd, verifyBody || "", verifyExitCode)) {
      return {
        appliedPaths,
        editApplied: appliedPaths.length > 0,
        editPhaseFailed: isPartialApplied,
        verifyRan: false,
        verifyStatus: "neutral",
        verifyExitCode: null,
        verifyBody: null
      };
    }
    return {
      appliedPaths,
      editApplied: appliedPaths.length > 0,
      editPhaseFailed: isPartialApplied,
      verifyRan: hasVerify,
      verifyStatus: hasVerify ? "fail" : "none",
      verifyExitCode: hasVerify ? verifyExitCode : null,
      verifyBody
    };
  }

  if (verifyTag === "TIMEOUT") {
    const verifyBody = extractApplyEditsVerifyBody(bodyText, firstVerifyMatch);
    const hasRealErr = hasRealCodeErrorOutput(verifyBody || "");
    return {
      appliedPaths,
      editApplied: appliedPaths.length > 0,
      editPhaseFailed: isPartialApplied,
      verifyRan: hasVerify,
      verifyStatus: hasVerify ? (hasRealErr ? "fail" : "timeout") : "none",
      verifyExitCode: hasVerify
        ? hasRealErr
          ? typeof explicitCode === "number" && explicitCode > 0
            ? explicitCode
            : 1
          : explicitCode === 124
            ? 124
            : null
        : null,
      verifyBody
    };
  }

  if (verifyTag === "PASS") {
    return {
      appliedPaths,
      editApplied: appliedPaths.length > 0,
      editPhaseFailed: isPartialApplied,
      verifyRan: hasVerify,
      verifyStatus: hasVerify ? "pass" : "none",
      verifyExitCode: hasVerify ? 0 : null,
      verifyBody: extractApplyEditsVerifyBody(bodyText, firstVerifyMatch)
    };
  }

  const hasAppliedBanner = /(?:^|\n)Applied edits to\b/i.test(bodyText);
  if (!hasAppliedBanner && isFailed) {
    return {
      appliedPaths: [],
      editApplied: false,
      editPhaseFailed: true,
      verifyRan: false,
      verifyStatus: "not_run",
      verifyExitCode: null,
      verifyBody: null
    };
  }

  if (!hasVerify) {
    if (!hasAppliedBanner && isTimeoutOnly) {
      return {
        appliedPaths: [],
        editApplied: false,
        editPhaseFailed: true,
        verifyRan: false,
        verifyStatus: "none",
        verifyExitCode: null,
        verifyBody: null
      };
    }
    return {
      appliedPaths,
      editApplied: appliedPaths.length > 0,
      editPhaseFailed: false,
      verifyRan: false,
      verifyStatus: "none",
      verifyExitCode: null,
      verifyBody: null
    };
  }

  if (isFailed) {
    return {
      appliedPaths,
      editApplied: appliedPaths.length > 0,
      editPhaseFailed: false,
      verifyRan: true,
      verifyStatus: "fail",
      verifyExitCode: typeof explicitCode === "number" && explicitCode > 0 ? explicitCode : 1,
      verifyBody: null
    };
  }
  if (isTimeoutOnly) {
    return {
      appliedPaths,
      editApplied: appliedPaths.length > 0,
      editPhaseFailed: false,
      verifyRan: true,
      verifyStatus: "timeout",
      verifyExitCode: explicitCode === 124 ? 124 : null,
      verifyBody: null
    };
  }
  return {
    appliedPaths,
    editApplied: appliedPaths.length > 0,
    editPhaseFailed: false,
    verifyRan: true,
    verifyStatus: "pass",
    verifyExitCode: 0,
    verifyBody: null
  };
}

function extractCallEditPaths(call, options = {}) {
  const { bareTool, args } = unwrapEffectiveTool(call);
  const paths = [];
  if (
    bareTool === "edit_file" ||
    bareTool === "write_file" ||
    bareTool === "write_to_file" ||
    bareTool === "replace_file_content" ||
    bareTool === "multi_replace_file_content"
  ) {
    const p = normPath(args.Path ?? args.path ?? args.TargetFile ?? args.targetFile ?? args.filePath ?? args.AbsolutePath);
    if (p && !isEphemeralNonProjectPath(p, args, options)) paths.push(p);
  } else if ((bareTool === "apply_edits" || /(?:^|_)apply_edits$/.test(bareTool)) && !isTruthyBooleanArg(args.dryRun)) {
    const baseCwd = args.cwd || "";
    const edits = parseApplyEditsList(args.edits);
    for (const e of edits) {
      if (e && e.path) {
        const p = normPath(e.path, baseCwd);
        if (p && !isEphemeralNonProjectPath(p, null, options)) paths.push(p);
      }
    }
  }
  return paths;
}

function isCheckOrVerifyCall(call) {
  const { bareTool, args } = unwrapEffectiveTool(call);
  if (bareTool === "run_checks" || /(?:^|_)run_checks$/.test(bareTool)) {
    return true;
  }
  if (bareTool === "run_command" && args && typeof args === "object") {
    const cmdStr = unwrapQuotedWrapperArg(String(args.CommandLine ?? args.commandLine ?? args.command ?? ""));
    return isRealVerifyCommand(cmdStr);
  }
  if (
    (bareTool === "apply_edits" || /(?:^|_)apply_edits$/.test(bareTool)) &&
    args &&
    !isTruthyBooleanArg(args.dryRun) &&
    Boolean(extractApplyEditsVerifyCommand(args))
  ) {
    return true;
  }
  return false;
}

/**
 * CJK/UTF-8-aware byte & token estimator (never returns NaN or negative values).
 * Pure ASCII uses ~4 bytes/token; CJK ideographs/kana/hangul count ~1.0 token/char,
 * astral symbols (e.g. emoji) ~1.5 tokens/char, other multi-byte scripts ~0.5 tokens/char.
 */
export function estimateTextTokens(text) {
  if (typeof text !== "string" || text.length === 0) {
    return { bytes: 0, estTokens: 0 };
  }
  const bytes = Buffer.byteLength(text, "utf8");
  if (bytes === 0) return { bytes: 0, estTokens: 0 };
  if (bytes === text.length) {
    return { bytes, estTokens: Math.ceil(bytes / 4) };
  }
  let asciiCount = 0;
  let cjkCount = 0;
  let otherNonAscii = 0;
  let astralCount = 0;
  for (let i = 0; i < text.length; i++) {
    const c = text.charCodeAt(i);
    if (c < 0x80) {
      asciiCount += 1;
    } else if (c >= 0xd800 && c <= 0xdbff) {
      astralCount += 1;
      const next = text.charCodeAt(i + 1);
      if (next >= 0xdc00 && next <= 0xdfff) i += 1;
    } else if (
      (c >= 0x3000 && c <= 0x9fff) ||
      (c >= 0xac00 && c <= 0xd7af) ||
      (c >= 0xf900 && c <= 0xfaff) ||
      (c >= 0xff00 && c <= 0xffef)
    ) {
      cjkCount += 1;
    } else {
      otherNonAscii += 1;
    }
  }
  const rawTokens = asciiCount / 4 + cjkCount * 1.0 + otherNonAscii * 0.5 + astralCount * 1.5;
  const estTokens = Number.isFinite(rawTokens) && rawTokens > 0 ? Math.max(1, Math.ceil(rawTokens)) : 0;
  return { bytes, estTokens };
}

export function extractStepText(val) {
  if (typeof val === "string") return val;
  if (val === null || val === undefined) return "";
  if (Array.isArray(val)) {
    const parts = [];
    for (const item of val) {
      if (typeof item === "string") {
        parts.push(item);
      } else if (item && typeof item === "object") {
        if (typeof item.text === "string") {
          parts.push(item.text);
        } else if (item.type !== "image" && item.type !== "image_url" && item.type !== "media") {
          try {
            parts.push(JSON.stringify(item));
          } catch {}
        }
      }
    }
    return parts.join("\n");
  }
  if (typeof val === "object") {
    if (typeof val.text === "string") return val.text;
    try {
      return JSON.stringify(val);
    } catch {
      return "";
    }
  }
  return "";
}

function serializeToolCallPayload(call) {
  if (!call || typeof call !== "object") return "";
  const name = typeof call.name === "string" ? call.name.trim() : "";
  const raw = call.args ?? call.arguments ?? call.input;
  let argsStr = "";
  if (typeof raw === "string") {
    argsStr = raw;
  } else if (raw !== undefined && raw !== null) {
    try {
      argsStr = JSON.stringify(raw);
    } catch {
      argsStr = String(raw);
    }
  }
  if (name && argsStr) return `${name} ${argsStr}`;
  return name || argsStr;
}

function isFileReadToolName(rawToolName) {
  if (typeof rawToolName !== "string") return false;
  const name = rawToolName.trim().toLowerCase();
  if (!name) return false;
  if (name === "read_file" || name === "view_file" || name === "read_slices") return true;
  return /(?:^|[:_/.])(read_file|view_file|read_slices)$/.test(name);
}

function isSubagentDelegationToolName(rawToolName) {
  if (typeof rawToolName !== "string") return false;
  const name = rawToolName.trim().toLowerCase();
  if (!name) return false;
  return name === "invoke_subagent" || /(?:^|[:_/.])invoke_subagent$/.test(name);
}

function isSubagentDelegationCall(call) {
  if (!call || typeof call !== "object") return false;
  const { bareTool, args } = unwrapEffectiveTool(call);
  const lower = bareTool.toLowerCase();
  if (isSubagentDelegationToolName(lower)) return true;
  if (lower === "swarm" || /(?:^|[:_/.])swarm$/.test(lower)) {
    const action = typeof args?.action === "string" ? args.action.trim().toLowerCase() : "";
    return action === "add";
  }
  return false;
}

export function isSubagentStep(step) {
  if (!step || typeof step !== "object") return false;
  if (
    step.subagent === true ||
    step.is_subagent === true ||
    step.isSubagent === true ||
    step.isSidechain === true
  ) {
    return true;
  }
  const source = typeof step.source === "string" ? step.source.trim().toUpperCase() : "";
  if (source === "SUBAGENT" || source === "SUB_AGENT") return true;
  const role = typeof step.role === "string" ? step.role.trim().toLowerCase() : "";
  if (role === "subagent" || role === "sub_agent") return true;
  if (typeof step.agent === "string") {
    const agentNorm = step.agent.trim().toLowerCase();
    if (agentNorm && !PRIMARY_AGENT_NAMES.has(agentNorm)) return true;
  }
  if (typeof step.agent_name === "string") {
    const agentNorm = step.agent_name.trim().toLowerCase();
    if (agentNorm && !PRIMARY_AGENT_NAMES.has(agentNorm)) return true;
  }
  if (typeof step.subagent_id === "string" && step.subagent_id.trim()) return true;
  if (typeof step.subagentId === "string" && step.subagentId.trim()) return true;
  return false;
}

function createRawCompositionBuckets() {
  return {
    user: { bytes: 0, estTokens: 0 },
    thinking: { bytes: 0, estTokens: 0 },
    assistant: { bytes: 0, estTokens: 0 },
    toolCalls: { bytes: 0, estTokens: 0 },
    fileReads: { bytes: 0, estTokens: 0 },
    toolResults: { bytes: 0, estTokens: 0 },
    media: { bytes: 0, estTokens: 0, mediaCount: 0 }
  };
}

function finalizeContextComposition(rawBuckets) {
  let totalBytes = 0;
  let totalEstTokens = 0;
  for (const key of COMPOSITION_KEYS) {
    const b = rawBuckets[key];
    b.bytes = Number.isFinite(b.bytes) && b.bytes > 0 ? Math.round(b.bytes) : 0;
    b.estTokens = Number.isFinite(b.estTokens) && b.estTokens > 0 ? Math.round(b.estTokens) : 0;
    totalBytes += b.bytes;
    totalEstTokens += b.estTokens;
  }
  let dominantCategory = null;
  let maxTok = 0;
  let maxBytes = -1;
  const out = {};
  for (const key of COMPOSITION_KEYS) {
    const b = rawBuckets[key];
    const pctRaw = totalEstTokens > 0 ? Number(((b.estTokens / totalEstTokens) * 100).toFixed(1)) : 0;
    const pct = Object.is(pctRaw, -0) || !Number.isFinite(pctRaw) ? 0 : pctRaw;
    if (key === "media") {
      const mc = Number.isFinite(b.mediaCount) && b.mediaCount > 0 ? Math.round(b.mediaCount) : 0;
      out.media = { bytes: b.bytes, estTokens: b.estTokens, pct, mediaCount: mc };
    } else {
      out[key] = { bytes: b.bytes, estTokens: b.estTokens, pct };
    }
    if (
      totalEstTokens > 0 &&
      (b.estTokens > maxTok || (b.estTokens === maxTok && b.estTokens > 0 && b.bytes > maxBytes))
    ) {
      maxTok = b.estTokens;
      maxBytes = b.bytes;
      dominantCategory = key;
    }
  }
  out.mediaCount = out.media.mediaCount;
  out.totalBytes = totalBytes;
  out.totalEstTokens = totalEstTokens;
  out.dominantCategory = dominantCategory;
  return out;
}

/** Return a clean zero-initialized contextComposition structure */
export function createEmptyContextComposition() {
  return finalizeContextComposition(createRawCompositionBuckets());
}

function createRawSubagentCounters() {
  return {
    primaryTurns: 0,
    subagentTurns: 0,
    primaryToolCalls: 0,
    subagentToolCalls: 0,
    subagentDelegations: 0,
    subagentResultBytes: 0,
    subagentResultEstTokens: 0,
    subagentTrafficEstTokens: 0
  };
}

function finalizeSubagentBreakdown(raw, totalEstTokens) {
  const safeInt = (v) => (Number.isFinite(v) && v > 0 ? Math.round(v) : 0);
  const primaryTurns = safeInt(raw.primaryTurns);
  const subagentTurns = safeInt(raw.subagentTurns);
  const primaryToolCalls = safeInt(raw.primaryToolCalls);
  const subagentToolCalls = safeInt(raw.subagentToolCalls);
  const subagentDelegations = safeInt(raw.subagentDelegations);
  const subagentResultBytes = safeInt(raw.subagentResultBytes);
  const subagentResultEstTokens = safeInt(raw.subagentResultEstTokens);
  const subagentTrafficEstTokens = safeInt(raw.subagentTrafficEstTokens);
  const safeTotal = Number.isFinite(totalEstTokens) && totalEstTokens > 0 ? totalEstTokens : 0;
  const rawShare = safeTotal > 0 ? Math.min(100, (subagentTrafficEstTokens / safeTotal) * 100) : 0;
  const roundedShare = Number(rawShare.toFixed(1));
  const subagentSharePct = Object.is(roundedShare, -0) || !Number.isFinite(roundedShare) ? 0 : roundedShare;
  return {
    primaryTurns,
    subagentTurns,
    primaryToolCalls,
    subagentToolCalls,
    subagentDelegations,
    subagentResultBytes,
    subagentResultEstTokens,
    subagentTrafficEstTokens,
    subagentSharePct
  };
}

/** Return a clean zero-initialized subagentBreakdown structure */
export function createEmptySubagentBreakdown() {
  return finalizeSubagentBreakdown(createRawSubagentCounters(), 0);
}

/** Return a clean zero-initialized driftBreakdown structure for prefix_drift read states */
export function createEmptyDriftBreakdown() {
  return {
    zeroRead: 0,
    partialRead: 0,
    unreportedRead: 0
  };
}

export const SHORT_GAP_MIN_SEC = 20;
export const SHORT_GAP_WINDOW_TURNS = 5;
export const SHORT_GAP_RECENT_MS = 30 * 60 * 1000;
export const SHORT_GAP_RELEASE_HOT_GAP_SEC = 60;

/** Return a clean zero-initialized shortGapColdSummary structure (#1665/#1720) */
export function createEmptyShortGapColdSummary() {
  return {
    count: 0,
    under60sCount: 0,
    minGapSec: null,
    maxGapSec: null,
    recentQualifyingCount: 0,
    lastQualifyingAtMs: null,
    hotReleaseStreak: 0,
    shortGapHotCount: 0,
    recentChurn: false,
    attribution: "none"
  };
}

const MILD_PRUNE_MIN_PREV_TOKENS = 12000;
const MILD_PRUNE_KEEP_RATIO = 0.85;
const MILD_PRUNE_MIN_DROP_TOKENS = 8000;
const SLASH_COMPACT_RE = /^\s*\/compact(?:\s|$)/i;
const EXPLICIT_COMPACT_TYPE_RE = /(?:COMPACT|TRUNCAT|CHECKPOINT|CONTEXT_SUMMARY|CONVERSATION_SUMMARY|CONTEXT_RESET)/i;
const COMPACTION_SUMMARY_SYSTEM_RE =
  /(?:(?:^|\n)\s*(?:(?:checkpoint:\s*)?#\s*resuming\s+from\s+a\s+compaction\b|conversation\s+(?:was\s+|has\s+been\s+)?compacted|context\s+(?:was\s+|has\s+been\s+)?(?:compacted|summarized|truncated)|summary\s+of\s+(?:the\s+)?(?:previous|earlier)\s+conversation|earlier\s+conversation\s+summary|<conversation_summary>|<context_summary>|\[(?:conversation\s+)?compacted\b|\[conversation\s+summary\b)|this\s+session\s+is\s+being\s+continued\s+from\s+a\s+previous\s+conversation|the\s+conversation\s+history\s+(?:was|has\s+been)\s+(?:compacted|truncated|summarized))/i;

/** Strip Antigravity `<SYSTEM_MESSAGE>` blocks and unwrap `<USER_REQUEST>...</USER_REQUEST>` tags when present */
export function unwrapUserRequestText(text) {
  if (typeof text !== "string" || !text) return "";
  if (!/<user_request>/i.test(text)) return text;
  const withoutSystem = text
    .replace(/The following is a <SYSTEM_MESSAGE> not actually sent by the user\.[^\n]*/gi, "")
    .replace(/<SYSTEM_MESSAGE>[\s\S]*?<\/SYSTEM_MESSAGE>/gi, "");
  const reqMatches = [...withoutSystem.matchAll(/<USER_REQUEST>([\s\S]*?)<\/USER_REQUEST>/gi)];
  if (reqMatches.length === 0) return withoutSystem;
  return reqMatches
    .map((m) => (m[1] || "").trim())
    .filter(Boolean)
    .join("\n");
}

/** Check whether a user input string is an explicit `/compact` command */
export function isSlashCompactText(text) {
  if (typeof text !== "string" || !text) return false;
  return SLASH_COMPACT_RE.test(unwrapUserRequestText(text));
}

function detectExplicitCompactionStep(step) {
  if (!step || typeof step !== "object") return false;
  const typeStr = String(step.type || "");
  if (EXPLICIT_COMPACT_TYPE_RE.test(typeStr)) return true;
  if (
    step.compacted === true ||
    step.isCompaction === true ||
    step.is_compaction === true ||
    step.metadata?.compacted === true ||
    step.metadata?.isCompaction === true ||
    step.metadata?.is_compaction === true
  ) {
    return true;
  }
  if (typeStr === "SYSTEM_MESSAGE") {
    const text = extractStepText(step.content ?? step.text);
    if (text && COMPACTION_SUMMARY_SYSTEM_RE.test(text)) return true;
  }
  return false;
}

function detectContextShrink(prevTokens, currTokens) {
  if (!Number.isFinite(prevTokens) || !Number.isFinite(currTokens) || prevTokens <= 0 || currTokens <= 0) {
    return { shrunk: false, severe: false };
  }
  const severe = prevTokens >= MIN_CACHEABLE_CONTEXT_TOKENS && currTokens < prevTokens * BUST_DROP_RATIO;
  const mild =
    prevTokens >= MILD_PRUNE_MIN_PREV_TOKENS &&
    currTokens < prevTokens * MILD_PRUNE_KEEP_RATIO &&
    prevTokens - currTokens >= MILD_PRUNE_MIN_DROP_TOKENS;
  return { shrunk: severe || mild, severe };
}

function buildCompactionEvent({
  kind,
  step,
  index,
  prevCtxTokens = null,
  currCtxTokens = null,
  detailText = ""
}) {
  const explicitStep = parseExplicitStepIndex(step);
  const hasExplicitStepIndex = explicitStep !== null;
  const stepIndex = hasExplicitStepIndex ? explicitStep : index;
  const at = typeof step?.created_at === "string" && step.created_at.trim() ? step.created_at.trim() : null;
  const safePrev = Number.isFinite(prevCtxTokens) && prevCtxTokens > 0 ? Math.round(prevCtxTokens) : null;
  const safeCurr = Number.isFinite(currCtxTokens) && currCtxTokens > 0 ? Math.round(currCtxTokens) : null;
  const detailHash = sha256Hex(`${String(step?.type || "")}:${String(detailText || "").trim().slice(0, 160)}`).slice(0, 10);

  let stamp;
  if (kind === "compaction_bust" || kind === "context_shrink") {
    stamp = at
      ? `at:${at}:${safePrev ?? 0}:${safeCurr ?? 0}`
      : hasExplicitStepIndex
        ? `step:${stepIndex}:${safePrev ?? 0}:${safeCurr ?? 0}`
        : `sig:shrink:${safePrev ?? 0}:${safeCurr ?? 0}`;
  } else {
    const tag = kind === "slash_compact" ? "cmd" : "exp";
    stamp = at
      ? `${tag}:at:${at}:${detailHash}`
      : hasExplicitStepIndex
        ? `${tag}:step:${stepIndex}:${detailHash}`
        : `${tag}:sig:${safePrev ?? 0}:${detailHash}`;
  }

  return {
    stamp,
    kind,
    stepIndex,
    hasExplicitStepIndex,
    at,
    prevCtxTokens: safePrev,
    currCtxTokens: safeCurr
  };
}

/**
 * Single-pass linear scan over transcript steps extracting both:
 * - `compactionEvent`: latest compaction/pruning event across all 4 signals
 *   (matching `analyzeTranscriptCache().latestCompactionEvent`), and
 * - `latestContextTokens`: latest post-compaction positive context token count
 *   across Antigravity `PLANNER_RESPONSE` and Claude Code `assistant` turns
 *   (reset on `slash_compact` and usage-less `explicit_compaction_step` so stale
 *   pre-compaction token totals never cross a compaction boundary).
 */
export function extractTranscriptReadState(steps) {
  if (!Array.isArray(steps) || steps.length === 0) {
    return { compactionEvent: null, latestContextTokens: 0 };
  }
  const { steps: normalizedSteps } = deduplicateTranscriptSteps(steps);
  let latest = null;
  let prevPrimaryCtx = 0;
  let prevSubCtx = 0;
  let seenPrimaryTurn = false;
  let prevModel = "";
  let hasAnyPrimaryCtx = false;
  let latestPrimaryCtxTokens = 0;
  let latestSubCtxTokens = 0;

  for (let i = 0; i < normalizedSteps.length; i++) {
    const step = normalizedSteps[i];
    if (!step || typeof step !== "object") continue;

    const stepIsSubagent = isSubagentStep(step);
    const refPrevCtx = stepIsSubagent
      ? (!seenPrimaryTurn ? prevSubCtx : 0)
      : prevPrimaryCtx;

    if (step.type === "USER_INPUT") {
      const userText = extractStepText(step.content ?? step.text);
      if ((!stepIsSubagent || !seenPrimaryTurn) && isSlashCompactText(userText)) {
        latest = buildCompactionEvent({
          kind: "slash_compact",
          step,
          index: i,
          prevCtxTokens: refPrevCtx,
          detailText: userText
        });
        if (!stepIsSubagent) {
          latestPrimaryCtxTokens = 0;
          latestSubCtxTokens = 0;
        } else if (!hasAnyPrimaryCtx) {
          latestSubCtxTokens = 0;
        }
      }
      continue;
    }

    const isExplicitCompact = detectExplicitCompactionStep(step);
    if (isExplicitCompact && (!stepIsSubagent || !seenPrimaryTurn)) {
      const isPlannerCompact = step.type === "PLANNER_RESPONSE";
      const rawExplicitUsage = extractStepTokenUsage(step);
      const explicitUsage = isPlannerCompact ? rawExplicitUsage : null;
      const isCheckpointStep = /^CHECKPOINT$/i.test(String(step.type || ""));
      const effectiveRefPrevCtx =
        refPrevCtx > 0
          ? refPrevCtx
          : isCheckpointStep && rawExplicitUsage.contextTokens > (rawExplicitUsage.outputTokens || 0)
            ? rawExplicitUsage.contextTokens
            : 0;
      const explicitCurrCtx = explicitUsage && explicitUsage.contextTokens > 0 ? explicitUsage.contextTokens : null;
      latest = buildCompactionEvent({
        kind: "explicit_compaction_step",
        step,
        index: i,
        prevCtxTokens: effectiveRefPrevCtx,
        currCtxTokens: explicitCurrCtx,
        detailText: extractStepText(step.content ?? step.text ?? step.summary)
      });
      if (!explicitCurrCtx) {
        if (!stepIsSubagent) {
          latestPrimaryCtxTokens = 0;
          latestSubCtxTokens = 0;
        } else if (!hasAnyPrimaryCtx) {
          latestSubCtxTokens = 0;
        }
      }
    }

    if (step.type === "assistant") {
      const assistantUsage = extractStepTokenUsage(step);
      const assistantCtxTok = assistantUsage.contextTokens;
      if (assistantCtxTok > 0) {
        if (!stepIsSubagent) {
          hasAnyPrimaryCtx = true;
          latestPrimaryCtxTokens = assistantCtxTok;
        } else if (!hasAnyPrimaryCtx) {
          latestSubCtxTokens = assistantCtxTok;
        }
      }
      continue;
    }

    if (step.type !== "PLANNER_RESPONSE") continue;

    const usage = extractStepTokenUsage(step);
    const ctxTok = usage.contextTokens;
    const model = typeof step.model === "string" ? step.model : "";
    if (ctxTok > 0) {
      if (!stepIsSubagent) {
        hasAnyPrimaryCtx = true;
        latestPrimaryCtxTokens = ctxTok;
      } else if (!hasAnyPrimaryCtx) {
        latestSubCtxTokens = ctxTok;
      }
      if (!stepIsSubagent || !seenPrimaryTurn) {
        if (refPrevCtx > 0) {
          const shrink = detectContextShrink(refPrevCtx, ctxTok);
          if (shrink.shrunk) {
            const isModelSwitch = Boolean(prevModel && model && model !== prevModel);
            const retainedRatio = refPrevCtx > 0 ? usage.cacheReadTokens / refPrevCtx : 1;
            const isBust =
              Boolean(usage.cacheReadReported) &&
              (retainedRatio < BUST_DROP_RATIO || (refPrevCtx >= 10000 && usage.cacheReadTokens === 0));
            const kind = shrink.severe && isBust && !isModelSwitch ? "compaction_bust" : "context_shrink";
            latest = buildCompactionEvent({
              kind,
              step,
              index: i,
              prevCtxTokens: refPrevCtx,
              currCtxTokens: ctxTok
            });
          }
        }
        if (!stepIsSubagent) {
          prevPrimaryCtx = ctxTok;
          seenPrimaryTurn = true;
        } else {
          prevSubCtx = ctxTok;
        }
      }
      if (model && (!stepIsSubagent || !seenPrimaryTurn)) prevModel = model;
    }
  }

  return {
    compactionEvent: latest,
    latestContextTokens: hasAnyPrimaryCtx ? latestPrimaryCtxTokens : latestSubCtxTokens
  };
}

/**
 * Lightweight linear scan over transcript steps extracting the latest compaction/pruning event
 * across all 4 signals (compaction bust, decoupled context shrink / mild prune, explicit
 * compaction/summary step, and `/compact` user input). Matches `analyzeTranscriptCache().latestCompactionEvent`.
 */
export function extractLatestCompactionEvent(steps) {
  return extractTranscriptReadState(steps).compactionEvent;
}

/**
 * Fast tail-only compaction & post-compaction context-token scanner for transcript.jsonl
 * (shared by PreInvocation & PreToolUse).
 */
export function inspectTranscriptReadState(transcriptPath, options = {}) {
  const maxBytes = Number.isFinite(options.maxBytes) && options.maxBytes > 0 ? options.maxBytes : 131072;
  const minUsageSteps =
    Number.isFinite(Number(options.minUsageSteps)) && Number(options.minUsageSteps) >= 1
      ? Math.floor(Number(options.minUsageSteps))
      : 2;
  if (!transcriptPath || typeof transcriptPath !== "string") {
    return { compactionEvent: null, latestContextTokens: 0 };
  }
  const steps = readTranscriptTail(transcriptPath, maxBytes, { minUsageSteps });
  if (steps.length === 0) {
    return { compactionEvent: null, latestContextTokens: 0 };
  }
  return extractTranscriptReadState(steps);
}

/**
 * Fast tail-only compaction scanner for transcript.jsonl (shared by PreInvocation & PreToolUse).
 */
export function inspectTranscriptCompaction(transcriptPath, options = {}) {
  return inspectTranscriptReadState(transcriptPath, options).compactionEvent;
}

/**
 * Analyze a single transcript session's steps for server-side KV-cache / Prompt Cache
 * hit rates, model-aware dynamic watermarks & TTL, cache-bust attribution, wasted re-prefill
 * tokens, doom-loop / oscillation monitoring, recent 15-turn hit trend, and top-3 context deltas.
 */
export function analyzeTranscriptCache(steps, options = {}) {
  const explicitTtlSec =
    Number.isFinite(options.ttlSec) && options.ttlSec > 0 ? options.ttlSec : null;
  const nowMs = Number.isFinite(options.nowMs) ? options.nowMs : Date.now();
  const explicitWindowTokens =
    Number.isFinite(options.windowTokens) && options.windowTokens > 0 ? options.windowTokens : null;
  const explicitMaxTokenLimit =
    parsePositiveTokenLimit(options.maxTokenLimit);
  const rawExplicitMaxOutput = toNonNegNum(options.maxOutputTokens);
  const explicitMaxOutputTokens =
    rawExplicitMaxOutput !== null && rawExplicitMaxOutput > 0 ? Math.round(rawExplicitMaxOutput) : null;
  const explicitWarnTokens =
    Number.isFinite(options.warnTokens) && options.warnTokens > 0 ? options.warnTokens : null;
  const explicitCriticalTokens =
    Number.isFinite(options.criticalTokens) && options.criticalTokens > 0 ? options.criticalTokens : null;
  const explicitColdCompactTokens =
    Number.isFinite(options.coldCompactTokens) && options.coldCompactTokens > 0 ? options.coldCompactTokens : null;
  const explicitDelayHotTokens =
    Number.isFinite(options.delayHotMinTokens) && options.delayHotMinTokens > 0 ? options.delayHotMinTokens : null;
  const explicitDiscountRate =
    Number.isFinite(options.cacheDiscountRate) && options.cacheDiscountRate > 0 && options.cacheDiscountRate <= 1
      ? options.cacheDiscountRate
      : null;
  const explicitWriteMultiplier =
    Number.isFinite(options.cacheWriteMultiplier) && options.cacheWriteMultiplier >= 1
      ? options.cacheWriteMultiplier
      : null;
  const explicitInputPricePer1M =
    Number.isFinite(options.inputPricePer1M) && options.inputPricePer1M > 0
      ? options.inputPricePer1M
      : null;
  const explicitHighReasoningSoftCompactRatio =
    options.highReasoningSoftCompactRatio !== undefined &&
    options.highReasoningSoftCompactRatio !== null &&
    typeof options.highReasoningSoftCompactRatio !== "boolean" &&
    Number.isFinite(Number(options.highReasoningSoftCompactRatio)) &&
    Number(options.highReasoningSoftCompactRatio) >= 0
      ? Number(options.highReasoningSoftCompactRatio)
      : HIGH_REASONING_SOFT_COMPACT_RATIO;
  const historicalTtlByProfile =
    options.historicalTtlByProfile && typeof options.historicalTtlByProfile === "object"
      ? options.historicalTtlByProfile
      : null;
  const optionConvId = typeof options.conversationId === "string" ? options.conversationId.trim() : "";

  const hostIdleWakeups = emptyHostIdleWakeups();
  const bustsByCause = {
    ttl_idle_expiry: 0,
    model_switch: 0,
    compaction_or_truncation: 0,
    system_injection: 0,
    multimodal_media: 0,
    prefix_drift: 0
  };
  const driftBreakdown = createEmptyDriftBreakdown();
  const shortGapColdSummary = createEmptyShortGapColdSummary();
  const eligibleWindow = [];
  const pushShortGapWindow = (entry) => {
    eligibleWindow.push(entry);
    if (eligibleWindow.length > SHORT_GAP_WINDOW_TURNS) {
      eligibleWindow.shift();
    }
  };
  const recentBusts = [];
  const allTurns = [];
  const turnMeta = [];
  const turnBillingItems = [];
  const stepCostItems = [];
  const deltaAttributions = [];

  let turnsWithUsage = 0;
  let reportedCacheTurns = 0;
  let unreportedCacheTurns = 0;
  let unreportedCacheInputTokensTotal = 0;
  let unreportedCacheCreationTokensTotal = 0;
  let warmTurns = 0;
  let cachedTokensTotal = 0;
  let uncachedInputTokensTotal = 0;
  let cacheCreationTokensTotal = 0;
  let cacheCreation1hTokensTotal = 0;
  let outputTokensTotal = 0;
  let thinkingTokensTotal = 0;
  let wastedTokensTotal = 0;
  let wastedRewrittenTokens = 0;
  let hitRateSum = 0;
  let hitRateCount = 0;
  let peakContextTokens = 0;
  let currentContextTokens = 0;
  let currentModel = "";
  const normalizeModelConfigKey = (m) => (typeof m === "string" ? m.trim().toLowerCase() : "");
  const extractStepModel = (step) => {
    if (!step || typeof step !== "object") return "";
    for (const cand of [
      step.model,
      step.model_config?.model,
      step.modelConfig?.model,
      step.config?.model,
      step.metadata?.model
    ]) {
      if (typeof cand === "string" && cand.trim()) return cand.trim();
    }
    return "";
  };
  const transcriptMaxTokenLimitByModel = new Map();
  const transcriptMaxOutputTokensByModel = new Map();
  let pendingTranscriptMaxTokenLimit = null;
  let pendingTranscriptMaxOutputTokens = null;
  let seenAnyModelKey = false;
  let activeConfigModel = "";
  let lastPlannerMs = null;
  let totalMediaCount = 0;
  let multimodalHighCtxTurns = 0;
  let duplicateReadCount = 0;
  let maxWarmHitGapSec = null;
  const maxWarmGapByProfile = new Map();
  const seen1hWriteByProfile = new Map();
  const warmObsByProfile = new Map();
  const coldObsByProfile = new Map();

  const pushProfileObservation = (map, profileId, entry) => {
    let arr = map.get(profileId);
    if (!arr) {
      arr = [];
      map.set(profileId, arr);
    }
    arr.push(entry);
  };

  let prevCtxTokens = 0;
  let prevModel = "";
  let prevPlannerMs = null;
  let mediaLoadedSincePrev = false;
  let hostIdleWakeupSincePrev = false;
  let mixedIdleTraffic = false;
  let systemMsgSincePrev = false;
  let subagentSincePrevUsage = false;
  let missingUsagePlannerSincePrev = false;
  let compactionSincePrevUsage = false;
  let hasSeenPlanner = false;
  let inToolLoop = false;
  let prevTurnTools = [];
  const isTailTruncated =
    Boolean(options.isTailSlice) || (Array.isArray(steps) && TAIL_TRUNCATED_STEP_ARRAYS.has(steps));
  let preFirstPrimaryEstTokens = 0;
  let initialPrimaryPrefixTokens = 0;
  let capturedInitialPrimaryPrefix = false;
  let awaitingPostCompactPlanner = false;
  let latestCompactionEvent = null;
  let compactionCount = 0;
  let compactionEpisodeKey = "";
  let episodeOpenedAtStepIndex = -1;
  let postCompactHasCompletedTurn = false;
  let pendingCompactEpisodeOpen = false;
  let pendingCompactPreCtx = 0;
  let postCompactRetentionRatio = null;
  let ctxResumeCalledAfterCompact = false;
  let ctxResumeDeliveredAfterCompact = false;
  let prevCompactPrimaryCtx = 0;
  let prevCompactSubCtx = 0;
  let prevCompactModel = "";
  let seenPrimaryCompactTurn = false;
  let primaryUserTurnIdx = 0;
  let primaryCompletedTurnCount = 0;

  const seenReadSignatures = new Set();

  // Doom-loop & edit<->fail oscillation tracking
  const LOOP_WINDOW_SIZE = 12;
  const recentCallWindow = []; // { fingerprint, label }
  let editEpoch = 0;
  const lastPassCheckEpoch = new Map();
  let pendingEditFiles = new Set();
  const sessionEditedFiles = new Set();
  const fileLastEditEpoch = new Map(); // normPath -> editEpoch
  const fileOscState = new Map(); // normPath -> { label, failCycles, oscCount, seenErrorKinds, bestPassedCount, lastFailEditEpoch, lastFailStep }
  const pendingBgChecks = new Map(); // taskId -> { cmdStr, launchEditEpoch, launchStep, canConverge, filesAtLaunch: Set<string> }
  const deferredBgPasses = new Map(); // launchEditEpoch -> max launchStep of passed checks waiting for same-epoch siblings
  const epochBgFailedStep = new Map(); // launchEditEpoch -> max settlement step index of a real check failure in that epoch
  let checkSeq = 0;
  let latestBroadPassSeq = 0;
  let latestCheck = null;
  const checkSlots = new Map(); // checkKey -> latest confirmed pass/fail record for that specific check identity
  const checkHistory = []; // bounded chronological check settlements (including stale late background notices)
  const MAX_CHECK_HISTORY = 20;

  const pushCheckHistory = (entry) => {
    if (!entry) return;
    checkHistory.push(entry);
    if (checkHistory.length > MAX_CHECK_HISTORY) {
      checkHistory.splice(0, checkHistory.length - MAX_CHECK_HISTORY);
    }
  };

  const resolveMissingRunChecksFailures = (passEpoch, passStepIndex, passBatchIds = [], passTotalCount = 0) => {
    for (const [k, slot] of Array.from(checkSlots.entries())) {
      if (slot && slot.outcome === "fail" && slot.missingDetails) {
        if ((slot.editEpoch ?? 0) > passEpoch) continue;
        if (slot.editEpoch === passEpoch && (slot.stepIndex ?? -1) >= passStepIndex && passStepIndex >= 0) {
          continue;
        }
        if (!doesBatchPassResolveMissingFailure(passBatchIds, slot, { passTotalCount })) {
          continue;
        }
        checkSlots.delete(k);
      }
    }
  };

  const recordCheckOutcome = ({
    outcome,
    kind = "",
    name = "",
    command = "",
    exitCode = null,
    body = "",
    files = [],
    editEpoch: recEpoch = editEpoch,
    stepIndex = -1,
    launchStep = -1,
    at = null,
    missingDetails = false,
    missingFailureCount = 0,
    summaryHeader = "",
    batchKeys = null,
    batchIdentities = null,
    batchCommands = null,
    batchTotalCount = 0,
    batchNames = null
  }) => {
    if (outcome !== "pass" && outcome !== "fail" && outcome !== "timeout") return;
    checkSeq += 1;
    const safeKind = kind || classifyCheckKind(name, command);
    const safeName = missingDetails && !name && !command
      ? (summaryHeader || "run_checks")
      : formatCheckDisplayName(name, command);
    const cleanCmd = String(command || "").trim().slice(0, 140);
    const cleanFiles = Array.from(new Set(files || []))
      .filter(Boolean)
      .map((f) => shortTargetLabel(f, 48))
      .slice(0, 3);
    const effectiveLaunchStep = launchStep >= 0 ? launchStep : stepIndex;
    const fullCmdForId = String(command || "").trim() || cleanCmd;
    const identity = extractCheckIdentity(safeKind, name, fullCmdForId, { missingDetails, batchKeys });
    const cleanBatchNames = Array.isArray(batchNames)
      ? Array.from(new Set(batchNames.map((n) => stripCheckDurationSuffix(n)).filter(Boolean))).slice(0, 4)
      : [];

    if (outcome === "timeout") {
      const rec = {
        outcome: "timeout",
        kind: safeKind,
        checkKey: identity.checkKey,
        name: safeName,
        command: cleanCmd,
        exitCode: exitCode === 124 ? 124 : null,
        firstErrorLine: "",
        errorExcerpt: "",
        missingDetails: false,
        missingFailureCount: 0,
        summaryHeader: "",
        files: cleanFiles,
        editEpoch: recEpoch,
        launchStep: effectiveLaunchStep,
        stepIndex,
        seq: checkSeq,
        at: at || null
      };
      latestCheck = rec;
      pushCheckHistory({ ...rec, stale: false, staleReason: null });
      return;
    }
    if (outcome === "fail") {
      const { firstErrorLine, errorExcerpt } = missingDetails
        ? { firstErrorLine: "", errorExcerpt: "" }
        : extractCheckErrorDetails(body);
      const rec = {
        outcome: "fail",
        kind: safeKind,
        checkKey: identity.checkKey,
        _identity: identity,
        ...(missingDetails && Array.isArray(batchIdentities) && batchIdentities.length > 0
          ? { _batchIdentities: batchIdentities }
          : {}),
        name: safeName,
        command: cleanCmd,
        exitCode: missingDetails
          ? null
          : typeof exitCode === "number" && exitCode > 0
            ? exitCode
            : 1,
        firstErrorLine,
        errorExcerpt,
        missingDetails: Boolean(missingDetails),
        missingFailureCount: missingDetails ? Math.max(1, Number(missingFailureCount) || 1) : 0,
        ...(missingDetails && Array.isArray(identity.batchKeys) && identity.batchKeys.length > 0
          ? { batchKeys: identity.batchKeys.slice(0, 12) }
          : {}),
        ...(missingDetails && Array.isArray(batchCommands) && batchCommands.length > 0
          ? { batchCommands: batchCommands.slice(0, 10) }
          : {}),
        ...(missingDetails && Number(batchTotalCount || 0) > 0
          ? { batchTotalCount: Number(batchTotalCount) }
          : {}),
        summaryHeader: typeof summaryHeader === "string" ? summaryHeader.trim().slice(0, 140) : "",
        files: cleanFiles,
        editEpoch: recEpoch,
        launchStep: effectiveLaunchStep,
        stepIndex,
        seq: checkSeq,
        _userTurnIdx: primaryUserTurnIdx,
        _completedTurnsAtRecord: primaryCompletedTurnCount,
        at: at || null
      };
      checkSlots.set(identity.checkKey, rec);
      latestCheck = rec;
      pushCheckHistory({ ...rec, _identity: undefined, _batchIdentities: undefined, stale: false, staleReason: null });
      return;
    }
    // outcome === "pass"
    const passIdentities = extractCompoundPassIdentities(safeKind, name, command || cleanCmd);
    if (passIdentities.length === 0) return;
    const effectivePassIds = passIdentities;
    const prevSameSlot = checkSlots.get(identity.checkKey);
    if (prevSameSlot && prevSameSlot.outcome === "fail") {
      if ((prevSameSlot.editEpoch ?? 0) > recEpoch) return;
      if (prevSameSlot.editEpoch === recEpoch && (prevSameSlot.stepIndex ?? -1) >= stepIndex && stepIndex >= 0) {
        return;
      }
    }
    for (const [slotKey, slot] of Array.from(checkSlots.entries())) {
      if (!slot || slot.outcome !== "fail") continue;
      const failId = slot._identity || extractCheckIdentity(slot.kind, slot.name, slot.command, { missingDetails: slot.missingDetails });
      if (!effectivePassIds.some((pid) => doesPassResolveFailure(pid, failId))) continue;
      if ((slot.editEpoch ?? 0) > recEpoch) continue;
      if (slot.editEpoch === recEpoch && (slot.stepIndex ?? -1) >= stepIndex && stepIndex >= 0) {
        continue;
      }
      checkSlots.delete(slotKey);
    }
    if (effectivePassIds.some((pid) => pid && pid.isBroad)) {
      latestBroadPassSeq = checkSeq;
    }
    const rec = {
      outcome: "pass",
      kind: safeKind,
      checkKey: identity.checkKey,
      _identity: identity,
      name: safeName,
      command: cleanCmd,
      ...(cleanBatchNames.length > 1 ? { batchNames: cleanBatchNames } : {}),
      exitCode: 0,
      firstErrorLine: "",
      errorExcerpt: "",
      missingDetails: false,
      missingFailureCount: 0,
      summaryHeader: "",
      files: cleanFiles,
      editEpoch: recEpoch,
      launchStep: effectiveLaunchStep,
      stepIndex,
      seq: checkSeq,
      at: at || null
    };
    checkSlots.set(identity.checkKey, rec);
    if (
      !(latestCheck && latestCheck.outcome === "fail" && latestCheck.stepIndex === stepIndex && stepIndex >= 0) &&
      !(latestCheck && (latestCheck.editEpoch ?? 0) > recEpoch)
    ) {
      latestCheck = rec;
    }
    pushCheckHistory({ ...rec, _identity: undefined, _batchIdentities: undefined, stale: false, staleReason: null });
  };

  const recordFileFailureCycle = (filesIterable, failedResults, failEditEpoch = editEpoch, failStep = -1) => {
    const uniqueFiles = Array.from(new Set(filesIterable)).filter(Boolean);
    if (uniqueFiles.length === 0) return;
    if (failStep >= 0) {
      epochBgFailedStep.set(failEditEpoch, Math.max(epochBgFailedStep.get(failEditEpoch) ?? -1, failStep));
      deferredBgPasses.delete(failEditEpoch);
    }
    const { errorKind, passedCount } = extractFailureProfile(failedResults);
    for (const f of uniqueFiles) {
      let st = fileOscState.get(f);
      if (!st) {
        st = {
          label: shortTargetLabel(f, 36),
          failCycles: 1,
          oscCount: 1,
          seenErrorKinds: new Set(errorKind !== "generic" ? [errorKind] : []),
          bestPassedCount: passedCount !== null ? passedCount : 0,
          lastFailEditEpoch: failEditEpoch,
          lastFailStep: failStep
        };
        fileOscState.set(f, st);
        continue;
      }
      st.failCycles += 1;
      st.lastFailEditEpoch = Math.max(st.lastFailEditEpoch ?? 0, failEditEpoch);
      st.lastFailStep = Math.max(st.lastFailStep ?? -1, failStep);
      const passedImproved = passedCount !== null && passedCount > st.bestPassedCount;
      const isNewSpecificError = errorKind !== "generic" && !st.seenErrorKinds.has(errorKind);
      if (passedCount !== null && passedCount > st.bestPassedCount) {
        st.bestPassedCount = passedCount;
      }
      if (errorKind !== "generic") {
        st.seenErrorKinds.add(errorKind);
      }
      if (passedImproved) {
        // Test pass count strictly improved -> forward convergence
      } else if (isNewSpecificError && st.failCycles < 4) {
        // Progressed past prior error class into a distinct new failure stage
      } else {
        st.oscCount += 1;
      }
    }
  };

  const hasSiblingBgCheckForEpoch = (epoch) => {
    const failMark = epochBgFailedStep.get(epoch) ?? -1;
    for (const other of pendingBgChecks.values()) {
      if (other.canConverge && other.launchEditEpoch === epoch && other.launchStep > failMark) {
        return true;
      }
    }
    return false;
  };

  const applyBgPassToState = (launchEditEpoch, launchStep) => {
    if (launchStep <= (epochBgFailedStep.get(launchEditEpoch) ?? -1)) return;
    for (const [f, st] of Array.from(fileOscState.entries())) {
      if (
        (st.lastFailEditEpoch ?? 0) <= launchEditEpoch &&
        (st.lastFailStep ?? -1) < launchStep
      ) {
        fileOscState.delete(f);
      }
    }
    for (const f of Array.from(pendingEditFiles)) {
      if ((fileLastEditEpoch.get(f) ?? 0) <= launchEditEpoch) {
        pendingEditFiles.delete(f);
      }
    }
  };

  const flushDeferredBgPassIfReady = (epoch) => {
    if (hasSiblingBgCheckForEpoch(epoch)) return;
    if (!deferredBgPasses.has(epoch)) return;
    const passLaunchStep = deferredBgPasses.get(epoch);
    deferredBgPasses.delete(epoch);
    applyBgPassToState(epoch, passLaunchStep);
  };

  const findCoveringNewerSlot = (taskIdentity, launchEditEpoch, launchStep) => {
    let broaderReason = null;
    for (const slot of checkSlots.values()) {
      if (!slot) continue;
      const slotEpoch = slot.editEpoch ?? 0;
      const slotLaunchStep = slot.launchStep ?? slot.stepIndex ?? -1;
      const isNewer =
        slotEpoch > launchEditEpoch ||
        (slotEpoch === launchEditEpoch && slotLaunchStep > launchStep);
      if (!isNewer) continue;
      if (slot.checkKey === taskIdentity.checkKey) {
        return "superseded_same_check";
      }
      if (slot.outcome === "pass") {
        const slotId =
          slot._identity ||
          extractCheckIdentity(slot.kind, slot.name, slot.command, { missingDetails: slot.missingDetails });
        if (doesPassResolveFailure(slotId, taskIdentity)) {
          broaderReason = "superseded_by_newer_check";
        }
      }
    }
    return broaderReason;
  };

  const settleBackgroundCheck = (taskId, outcome, exitCode, bodyText, currentStepIdx = -1, stepAt = null) => {
    if (!taskId || !pendingBgChecks.has(taskId)) return;
    const task = pendingBgChecks.get(taskId);
    pendingBgChecks.delete(taskId);
    const taskKind = classifyCheckKind("", task.cmdStr);
    const taskName = formatCheckDisplayName("", task.cmdStr);
    const taskIdentity = extractCheckIdentity(taskKind, taskName, task.cmdStr);
    const cleanTaskFiles = Array.from(new Set(task.filesAtLaunch || []))
      .filter(Boolean)
      .map((f) => shortTargetLabel(f, 48))
      .slice(0, 3);
    const settleStepMark = currentStepIdx >= 0 ? currentStepIdx : task.launchStep;

    const coveringStaleReason = findCoveringNewerSlot(taskIdentity, task.launchEditEpoch, task.launchStep);
    const isOlderEpochThanLatestCheck = Boolean(
      latestCheck && task.launchEditEpoch < (latestCheck.editEpoch ?? 0)
    );
    const timeoutStaleReason =
      coveringStaleReason ||
      (isOlderEpochThanLatestCheck && latestCheck?.outcome === "fail" ? "superseded_by_newer_check" : null);

    if (outcome === "canceled") {
      if (task.canConverge) {
        flushDeferredBgPassIfReady(task.launchEditEpoch);
      }
      return;
    }
    if (outcome === "timeout") {
      if (timeoutStaleReason) {
        checkSeq += 1;
        pushCheckHistory({
          outcome: "timeout",
          kind: taskKind,
          checkKey: taskIdentity.checkKey,
          name: taskName,
          command: String(task.cmdStr || "").trim().slice(0, 140),
          exitCode: exitCode === 124 ? 124 : null,
          firstErrorLine: "",
          errorExcerpt: "",
          missingDetails: false,
          missingFailureCount: 0,
          summaryHeader: "",
          files: cleanTaskFiles,
          editEpoch: task.launchEditEpoch,
          launchStep: task.launchStep,
          stepIndex: settleStepMark,
          seq: checkSeq,
          at: stepAt || null,
          stale: true,
          staleReason: timeoutStaleReason
        });
        if (task.canConverge) {
          flushDeferredBgPassIfReady(task.launchEditEpoch);
        }
        return;
      }
      recordCheckOutcome({
        outcome: "timeout",
        kind: taskKind,
        name: taskName,
        command: task.cmdStr,
        exitCode,
        body: bodyText,
        files: task.filesAtLaunch,
        editEpoch: task.launchEditEpoch,
        launchStep: task.launchStep,
        stepIndex: settleStepMark,
        at: stepAt
      });
      return;
    }
    if (outcome === "pass") {
      if (!task.canConverge) return;
      if (coveringStaleReason) {
        checkSeq += 1;
        pushCheckHistory({
          outcome: "pass",
          kind: taskKind,
          checkKey: taskIdentity.checkKey,
          name: taskName,
          command: String(task.cmdStr || "").trim().slice(0, 140),
          exitCode: 0,
          firstErrorLine: "",
          errorExcerpt: "",
          missingDetails: false,
          missingFailureCount: 0,
          summaryHeader: "",
          files: cleanTaskFiles,
          editEpoch: task.launchEditEpoch,
          launchStep: task.launchStep,
          stepIndex: settleStepMark,
          seq: checkSeq,
          at: stepAt || null,
          stale: true,
          staleReason: coveringStaleReason
        });
        flushDeferredBgPassIfReady(task.launchEditEpoch);
        return;
      }
      recordCheckOutcome({
        outcome: "pass",
        kind: taskKind,
        name: taskName,
        command: task.cmdStr,
        exitCode: 0,
        body: bodyText,
        files: task.filesAtLaunch,
        editEpoch: task.launchEditEpoch,
        launchStep: task.launchStep,
        stepIndex: task.launchStep,
        at: stepAt
      });
      if (task.launchStep <= (epochBgFailedStep.get(task.launchEditEpoch) ?? -1)) {
        flushDeferredBgPassIfReady(task.launchEditEpoch);
        return;
      }
      if (hasSiblingBgCheckForEpoch(task.launchEditEpoch)) {
        const prev = deferredBgPasses.get(task.launchEditEpoch) ?? -1;
        deferredBgPasses.set(task.launchEditEpoch, Math.max(prev, task.launchStep));
        return;
      }
      const prevDeferred = deferredBgPasses.get(task.launchEditEpoch) ?? -1;
      deferredBgPasses.delete(task.launchEditEpoch);
      applyBgPassToState(task.launchEditEpoch, Math.max(task.launchStep, prevDeferred));
      return;
    }
    if (outcome === "fail") {
      if (isZeroMatchFilterExit(task.cmdStr, bodyText, exitCode)) {
        if (task.canConverge) {
          flushDeferredBgPassIfReady(task.launchEditEpoch);
        }
        return;
      }
      // A real failure for this snapshot poisons any concurrent sibling pass for the same editEpoch
      const failStepMark = settleStepMark;
      if (coveringStaleReason) {
        const { firstErrorLine, errorExcerpt } = extractCheckErrorDetails(bodyText);
        checkSeq += 1;
        pushCheckHistory({
          outcome: "fail",
          kind: taskKind,
          checkKey: taskIdentity.checkKey,
          name: taskName,
          command: String(task.cmdStr || "").trim().slice(0, 140),
          exitCode: typeof exitCode === "number" && exitCode > 0 ? exitCode : 1,
          firstErrorLine,
          errorExcerpt,
          missingDetails: false,
          missingFailureCount: 0,
          summaryHeader: "",
          files: cleanTaskFiles,
          editEpoch: task.launchEditEpoch,
          launchStep: task.launchStep,
          stepIndex: failStepMark,
          seq: checkSeq,
          at: stepAt || null,
          stale: true,
          staleReason: coveringStaleReason
        });
        if (task.canConverge) {
          flushDeferredBgPassIfReady(task.launchEditEpoch);
        }
        return;
      }
      recordCheckOutcome({
        outcome: "fail",
        kind: taskKind,
        name: taskName,
        command: task.cmdStr,
        exitCode,
        body: bodyText,
        files: task.filesAtLaunch,
        editEpoch: task.launchEditEpoch,
        launchStep: task.launchStep,
        stepIndex: failStepMark,
        at: stepAt
      });
      epochBgFailedStep.set(
        task.launchEditEpoch,
        Math.max(epochBgFailedStep.get(task.launchEditEpoch) ?? -1, failStepMark)
      );
      deferredBgPasses.delete(task.launchEditEpoch);
      const stillTracked = Array.from(task.filesAtLaunch).filter(
        (f) => pendingEditFiles.has(f) && (fileLastEditEpoch.get(f) ?? 0) <= task.launchEditEpoch
      );
      if (stillTracked.length > 0) {
        recordFileFailureCycle(
          stillTracked,
          [{ content: bodyText || "", exit_code: exitCode ?? 1, status: "ERROR" }],
          task.launchEditEpoch,
          failStepMark
        );
        for (const f of stillTracked) {
          if ((fileLastEditEpoch.get(f) ?? 0) <= task.launchEditEpoch) {
            pendingEditFiles.delete(f);
          }
        }
      }
    }
  };

  // Context composition & primary vs subagent attribution accumulators
  const compRaw = createRawCompositionBuckets();
  const subRaw = createRawSubagentCounters();
  let pendingToolCalls = [];
  let pendingCallCursor = 0;
  const pendingCallsById = new Map();

  const { steps: normalizedSteps, duplicateStepCount } = deduplicateTranscriptSteps(steps);

  // Per-call and per-step memoization caches scoped to this analyzeTranscriptCache pass
  const callDescCache = new WeakMap();
  const getCallDesc = (call) => {
    if (!call || typeof call !== "object") return describeToolCall(call);
    let cached = callDescCache.get(call);
    if (!cached) {
      cached = describeToolCall(call);
      callDescCache.set(call, cached);
    }
    return cached;
  };

  const stepScanCtxCache = new WeakMap();
  const getStepScanCtx = (stepObj) => {
    if (!stepObj || typeof stepObj !== "object") return createStepScanContext(stepObj);
    let ctx = stepScanCtxCache.get(stepObj);
    if (!ctx) {
      ctx = createStepScanContext(stepObj);
      stepScanCtxCache.set(stepObj, ctx);
    }
    return ctx;
  };

  const stepClassCache = new WeakMap();
  const getStepClassSlot = (stepObj, bareTool = "") => {
    const key = bareTool || "";
    const ctx = getStepScanCtx(stepObj);
    if (!stepObj || typeof stepObj !== "object") {
      return { bareTool: key, ctx, canceled: undefined, bgLaunch: undefined, timeoutOnly: undefined, failed: undefined };
    }
    let byTool = stepClassCache.get(stepObj);
    if (!byTool) {
      byTool = new Map();
      stepClassCache.set(stepObj, byTool);
    }
    let slot = byTool.get(key);
    if (!slot) {
      slot = { bareTool: key, ctx, canceled: undefined, bgLaunch: undefined, timeoutOnly: undefined, failed: undefined };
      byTool.set(key, slot);
    }
    return slot;
  };

  const memoIsStepCanceled = (stepObj, bareTool = "") => {
    const slot = getStepClassSlot(stepObj, bareTool);
    if (slot.canceled === undefined) {
      slot.canceled = isStepCanceledResult(stepObj, slot.bareTool, slot.ctx);
    }
    return slot.canceled;
  };

  const memoIsStepBgLaunch = (stepObj, bareTool = "") => {
    const slot = getStepClassSlot(stepObj, bareTool);
    if (slot.bgLaunch === undefined) {
      slot.bgLaunch = isStepBackgroundLaunchResult(stepObj, slot.bareTool, slot.ctx);
    }
    return slot.bgLaunch;
  };

  const memoIsStepTimeoutOnly = (stepObj, bareTool = "") => {
    const slot = getStepClassSlot(stepObj, bareTool);
    if (slot.timeoutOnly === undefined) {
      const bgLaunch = memoIsStepBgLaunch(stepObj, slot.bareTool);
      slot.timeoutOnly = isStepTimeoutOnlyResult(stepObj, slot.bareTool, slot.ctx, bgLaunch);
    }
    return slot.timeoutOnly;
  };

  const memoIsStepFailure = (stepObj, bareTool = "") => {
    const slot = getStepClassSlot(stepObj, bareTool);
    if (slot.failed === undefined) {
      const canceled = memoIsStepCanceled(stepObj, slot.bareTool);
      const bgLaunch = canceled ? false : memoIsStepBgLaunch(stepObj, slot.bareTool);
      const timeoutOnly = canceled || bgLaunch ? false : memoIsStepTimeoutOnly(stepObj, slot.bareTool);
      slot.failed = isStepFailureResult(stepObj, slot.bareTool, slot.ctx, {
        canceled,
        bgLaunch,
        timeoutOnly
      });
    }
    return slot.failed;
  };

  for (let i = 0; i < normalizedSteps.length; i++) {
    const step = normalizedSteps[i];
    if (!step || typeof step !== "object") continue;

    const stepIsSubagent = isSubagentStep(step);
    const stepModel = extractStepModel(step);
    const stepModelKey = normalizeModelConfigKey(stepModel);
    if (stepModelKey) {
      if (!seenAnyModelKey) {
        seenAnyModelKey = true;
        if (pendingTranscriptMaxTokenLimit !== null && !transcriptMaxTokenLimitByModel.has(stepModelKey)) {
          transcriptMaxTokenLimitByModel.set(stepModelKey, pendingTranscriptMaxTokenLimit);
        }
        if (pendingTranscriptMaxOutputTokens !== null && !transcriptMaxOutputTokensByModel.has(stepModelKey)) {
          transcriptMaxOutputTokensByModel.set(stepModelKey, pendingTranscriptMaxOutputTokens);
        }
        pendingTranscriptMaxTokenLimit = null;
        pendingTranscriptMaxOutputTokens = null;
      }
      if (!stepIsSubagent) {
        activeConfigModel = stepModel;
      }
    }

    const stepLimit = extractStepMaxTokenLimit(step);
    const stepMaxOut = extractStepMaxOutputTokens(step);
    if (stepLimit !== null || stepMaxOut !== null) {
      const targetModelKey = stepModelKey || (!stepIsSubagent ? normalizeModelConfigKey(activeConfigModel) : "");
      if (targetModelKey) {
        if (stepLimit !== null) transcriptMaxTokenLimitByModel.set(targetModelKey, stepLimit);
        if (stepMaxOut !== null) transcriptMaxOutputTokensByModel.set(targetModelKey, stepMaxOut);
      } else if (!seenAnyModelKey) {
        if (stepLimit !== null) pendingTranscriptMaxTokenLimit = stepLimit;
        if (stepMaxOut !== null) pendingTranscriptMaxOutputTokens = stepMaxOut;
      }
    }

    const stepIsSubagentType = SUBAGENT_STEP_TYPE_RE.test(String(step.type || ""));
    if ((stepIsSubagent || stepIsSubagentType) && turnMeta.length > 0 && step.type !== "PLANNER_RESPONSE") {
      subagentSincePrevUsage = true;
    }

    let stepMediaBytes = 0;
    let stepMediaEstTokens = 0;
    if (Array.isArray(step.media) && step.media.length > 0) {
      totalMediaCount += step.media.length;
      if (hasSeenPlanner) mediaLoadedSincePrev = true;
      for (const item of step.media) {
        const explicitTok =
          item && typeof item === "object"
            ? firstNonNeg(item.tokens, item.estTokens, item.est_tokens, item.token_count, item.tokenCount)
            : null;
        const explicitBytes =
          item && typeof item === "object"
            ? firstNonNeg(item.bytes, item.size, item.byteSize, item.byte_size)
            : null;
        const itemEstTok = explicitTok !== null ? Math.round(explicitTok) : DEFAULT_MEDIA_EST_TOKENS;
        const itemBytes =
          explicitBytes !== null
            ? Math.round(explicitBytes)
            : item && typeof item === "object" && typeof item.data === "string"
              ? Buffer.byteLength(item.data, "utf8")
              : 0;
        stepMediaBytes += itemBytes;
        stepMediaEstTokens += itemEstTok;
        compRaw.media.bytes += itemBytes;
        compRaw.media.estTokens += itemEstTok;
        compRaw.media.mediaCount += 1;
      }
      if (stepIsSubagent) {
        subRaw.subagentResultBytes += stepMediaBytes;
        subRaw.subagentResultEstTokens += stepMediaEstTokens;
        subRaw.subagentTrafficEstTokens += stepMediaEstTokens;
      }
    }

    if (step.type !== "PLANNER_RESPONSE") {
      if (!stepIsSubagent && idleWakeupMinutes(step) !== null) hostIdleWakeupSincePrev = true;
      else mixedIdleTraffic = true;
    }
    if (step.type === "USER_INPUT") {
      const userText = extractStepText(step.content ?? step.text);
      const userMeasure = estimateTextTokens(userText);
      compRaw.user.bytes += userMeasure.bytes;
      compRaw.user.estTokens += userMeasure.estTokens;
      if (!capturedInitialPrimaryPrefix && !stepIsSubagent) {
        preFirstPrimaryEstTokens += userMeasure.estTokens + stepMediaEstTokens;
      }
      if (stepIsSubagent) {
        subRaw.subagentResultBytes += userMeasure.bytes;
        subRaw.subagentResultEstTokens += userMeasure.estTokens;
        subRaw.subagentTrafficEstTokens += userMeasure.estTokens;
      }
      // New user turn starts: clear previous turn's tool attribution so user prompt growth isn't misattributed
      if (!stepIsSubagent) {
        inToolLoop = false;
        if (!isSlashCompactText(userText)) {
          primaryUserTurnIdx += 1;
        }
      }
      if (turnMeta.length > 0 && isSlashCompactText(userText)) {
        compactionSincePrevUsage = true;
      }
      if ((!stepIsSubagent || !seenPrimaryCompactTurn) && isSlashCompactText(userText)) {
        const refPrevUserCompact = stepIsSubagent ? prevCompactSubCtx : prevCompactPrimaryCtx;
        seenReadSignatures.clear();
        latestCompactionEvent = buildCompactionEvent({
          kind: "slash_compact",
          step,
          index: i,
          prevCtxTokens: refPrevUserCompact,
          detailText: userText
        });
        if (!pendingCompactEpisodeOpen) {
          compactionCount += 1;
          compactionEpisodeKey = latestCompactionEvent.stamp || `ep:${compactionCount}`;
          pendingCompactEpisodeOpen = true;
          pendingCompactPreCtx = refPrevUserCompact > 0 ? refPrevUserCompact : 0;
        } else if (!(pendingCompactPreCtx > 0) && refPrevUserCompact > 0) {
          pendingCompactPreCtx = refPrevUserCompact;
        }
        episodeOpenedAtStepIndex = i;
        postCompactHasCompletedTurn = false;
        postCompactRetentionRatio = null;
        ctxResumeCalledAfterCompact = false;
        ctxResumeDeliveredAfterCompact = false;
        currentContextTokens =
          !stepIsSubagent && initialPrimaryPrefixTokens > 0 && initialPrimaryPrefixTokens < currentContextTokens
            ? initialPrimaryPrefixTokens
            : 0;
        awaitingPostCompactPlanner = true;
      }
      prevTurnTools = [];
      pendingToolCalls = [];
      pendingCallCursor = 0;
      pendingCallsById.clear();
      continue;
    }

    const isExplicitCompactStep = detectExplicitCompactionStep(step);
    let countedExplicitCompactOnThisStep = false;
    if (turnMeta.length > 0 && isExplicitCompactStep) {
      compactionSincePrevUsage = true;
    }
    if (isExplicitCompactStep && (!stepIsSubagent || !seenPrimaryCompactTurn)) {
      const isPlannerCompactStep = step.type === "PLANNER_RESPONSE";
      const rawExplicitUsage = extractStepTokenUsage(step);
      const explicitUsage = isPlannerCompactStep ? rawExplicitUsage : null;
      const isCheckpointStep = /^CHECKPOINT$/i.test(String(step.type || ""));
      const refPrevCompactCtxRaw = stepIsSubagent ? prevCompactSubCtx : prevCompactPrimaryCtx;
      const refPrevCompactCtx =
        refPrevCompactCtxRaw > 0
          ? refPrevCompactCtxRaw
          : isCheckpointStep && rawExplicitUsage.contextTokens > (rawExplicitUsage.outputTokens || 0)
            ? rawExplicitUsage.contextTokens
            : 0;
      const compactDetailText = extractStepText(step.content ?? step.text ?? step.summary);
      seenReadSignatures.clear();
      latestCompactionEvent = buildCompactionEvent({
        kind: "explicit_compaction_step",
        step,
        index: i,
        prevCtxTokens: refPrevCompactCtx,
        currCtxTokens: explicitUsage && explicitUsage.contextTokens > 0 ? explicitUsage.contextTokens : null,
        detailText: compactDetailText
      });
      if (!(explicitUsage && explicitUsage.contextTokens > 0)) {
        const summaryTextEst = compactDetailText ? estimateTextTokens(compactDetailText).estTokens : 0;
        const summaryTokens = Math.max(rawExplicitUsage.outputTokens || 0, summaryTextEst);
        const basePrefix = !stepIsSubagent && initialPrimaryPrefixTokens > 0 ? initialPrimaryPrefixTokens : 0;
        let estimatedCompactedCtx = basePrefix + summaryTokens;
        if (refPrevCompactCtx > 0 && estimatedCompactedCtx >= refPrevCompactCtx) {
          estimatedCompactedCtx = summaryTokens > 0 && summaryTokens < refPrevCompactCtx ? summaryTokens : 0;
        }
        currentContextTokens = estimatedCompactedCtx;
        awaitingPostCompactPlanner = true;
      }
      if (pendingCompactEpisodeOpen) {
        if (explicitUsage && explicitUsage.contextTokens > 0) {
          pendingCompactEpisodeOpen = false;
          countedExplicitCompactOnThisStep = true;
          const preCtx = pendingCompactPreCtx > 0 ? pendingCompactPreCtx : refPrevCompactCtx;
          postCompactRetentionRatio = preCtx > 0 ? Number((explicitUsage.contextTokens / preCtx).toFixed(4)) : null;
        } else if (!(pendingCompactPreCtx > 0) && refPrevCompactCtx > 0) {
          pendingCompactPreCtx = refPrevCompactCtx;
        }
        episodeOpenedAtStepIndex = i;
        postCompactHasCompletedTurn = false;
      } else {
        compactionCount += 1;
        countedExplicitCompactOnThisStep = true;
        compactionEpisodeKey = latestCompactionEvent.stamp || `ep:${compactionCount}`;
        episodeOpenedAtStepIndex = i;
        postCompactHasCompletedTurn = false;
        pendingCompactPreCtx = refPrevCompactCtx > 0 ? refPrevCompactCtx : 0;
        ctxResumeCalledAfterCompact = false;
        ctxResumeDeliveredAfterCompact = false;
        if (explicitUsage && explicitUsage.contextTokens > 0) {
          pendingCompactEpisodeOpen = false;
          postCompactRetentionRatio =
            pendingCompactPreCtx > 0 ? Number((explicitUsage.contextTokens / pendingCompactPreCtx).toFixed(4)) : null;
        } else {
          pendingCompactEpisodeOpen = true;
          postCompactRetentionRatio = null;
        }
      }
    }

    if (step.type === "SYSTEM_MESSAGE") {
      const msgText = extractStepText(step.content ?? step.text).trim();
      if (!capturedInitialPrimaryPrefix && !stepIsSubagent) {
        preFirstPrimaryEstTokens += estimateTextTokens(msgText).estTokens + stepMediaEstTokens;
      }
      if (hasSeenPlanner) {
        if (msgText.length > 0 && !TTL_KEEPALIVE_STEP_RE.test(msgText)) {
          systemMsgSincePrev = true;
        }
      }
      if (!stepIsSubagent && msgText.length > 0 && pendingBgChecks.size > 0) {
        const bgCompletions = parseBackgroundTaskCompletions(msgText);
        for (const bgDone of bgCompletions) {
          if (bgDone && pendingBgChecks.has(bgDone.taskId)) {
            settleBackgroundCheck(bgDone.taskId, bgDone.outcome, bgDone.exitCode, bgDone.body, i, step.created_at || null);
          }
        }
      }
      if (stepIsSubagent) {
        const subSysMeasure = estimateTextTokens(extractStepText(step.content ?? step.text));
        compRaw.toolResults.bytes += subSysMeasure.bytes;
        compRaw.toolResults.estTokens += subSysMeasure.estTokens;
        subRaw.subagentResultBytes += subSysMeasure.bytes;
        subRaw.subagentResultEstTokens += subSysMeasure.estTokens;
        subRaw.subagentTrafficEstTokens += subSysMeasure.estTokens;
      }
      continue;
    }

    if (step.type === "GENERIC" || step.type === "TOOL_RESULT") {
      let matchedCallMeta = null;
      const stepCallId = step.tool_call_id ?? step.call_id ?? null;
      if (stepCallId !== null && pendingCallsById.has(String(stepCallId))) {
        matchedCallMeta = pendingCallsById.get(String(stepCallId));
        matchedCallMeta.consumed = true;
      } else {
        while (pendingCallCursor < pendingToolCalls.length && pendingToolCalls[pendingCallCursor].consumed) {
          pendingCallCursor += 1;
        }
        if (pendingCallCursor < pendingToolCalls.length) {
          matchedCallMeta = pendingToolCalls[pendingCallCursor++];
          matchedCallMeta.consumed = true;
        }
      }
      const explicitToolName = String(step.tool_name ?? step.toolName ?? step.tool ?? step.name ?? "").trim();
      const effectiveToolName =
        explicitToolName && explicitToolName !== "call_mcp_tool"
          ? explicitToolName
          : matchedCallMeta?.bareTool || explicitToolName || "";
      const isFromDelegation =
        Boolean(matchedCallMeta?.isDelegation) || isSubagentDelegationToolName(explicitToolName);

      const resMeasure =
        Number.isFinite(step._origPayloadBytes) &&
        step._origPayloadBytes >= 0 &&
        Number.isFinite(step._origPayloadEstTokens) &&
        step._origPayloadEstTokens >= 0
          ? { bytes: step._origPayloadBytes, estTokens: step._origPayloadEstTokens }
          : estimateTextTokens(extractStepText(step.content ?? step.output ?? step.result));
      if (isFileReadToolName(effectiveToolName)) {
        compRaw.fileReads.bytes += resMeasure.bytes;
        compRaw.fileReads.estTokens += resMeasure.estTokens;
      } else {
        compRaw.toolResults.bytes += resMeasure.bytes;
        compRaw.toolResults.estTokens += resMeasure.estTokens;
      }
      if (!capturedInitialPrimaryPrefix && !stepIsSubagent) {
        preFirstPrimaryEstTokens += resMeasure.estTokens + stepMediaEstTokens;
      }
      if (stepIsSubagent || isFromDelegation) {
        subRaw.subagentResultBytes += resMeasure.bytes;
        subRaw.subagentResultEstTokens += resMeasure.estTokens;
        subRaw.subagentTrafficEstTokens += resMeasure.estTokens;
        if (isFromDelegation && !stepIsSubagent && (stepMediaBytes > 0 || stepMediaEstTokens > 0)) {
          subRaw.subagentResultBytes += stepMediaBytes;
          subRaw.subagentResultEstTokens += stepMediaEstTokens;
          subRaw.subagentTrafficEstTokens += stepMediaEstTokens;
        }
      }
      continue;
    }

    if (step.type !== "PLANNER_RESPONSE") {
      if (
        !stepIsSubagent &&
        (step.aborted === true ||
          step.cancelled === true ||
          step.canceled === true ||
          /^(?:CANCELLED|CANCELED|ABORTED|TURN_ABORTED|TURN_END|USER_CANCEL)$/i.test(String(step.type || "")))
      ) {
        inToolLoop = false;
      }
      if (stepIsSubagent) {
        const isSubResponse =
          step.type === "SUBAGENT_RESPONSE" || step.type === "SUBAGENT_TURN" || step.type === "ASSISTANT";
        if (isSubResponse) {
          subRaw.subagentTurns += 1;
        }
        const subTextMeasure = estimateTextTokens(
          extractStepText(step.content ?? step.text ?? step.output ?? step.result)
        );
        if (isSubResponse) {
          compRaw.assistant.bytes += subTextMeasure.bytes;
          compRaw.assistant.estTokens += subTextMeasure.estTokens;
        } else {
          compRaw.toolResults.bytes += subTextMeasure.bytes;
          compRaw.toolResults.estTokens += subTextMeasure.estTokens;
        }
        subRaw.subagentResultBytes += subTextMeasure.bytes;
        subRaw.subagentResultEstTokens += subTextMeasure.estTokens;
        subRaw.subagentTrafficEstTokens += subTextMeasure.estTokens;

        if (Array.isArray(step.tool_calls) && step.tool_calls.length > 0) {
          subRaw.subagentToolCalls += step.tool_calls.length;
          for (const call of step.tool_calls) {
            const callMeasure = estimateTextTokens(serializeToolCallPayload(call));
            compRaw.toolCalls.bytes += callMeasure.bytes;
            compRaw.toolCalls.estTokens += callMeasure.estTokens;
            subRaw.subagentResultBytes += callMeasure.bytes;
            subRaw.subagentResultEstTokens += callMeasure.estTokens;
            subRaw.subagentTrafficEstTokens += callMeasure.estTokens;
            if (isSubagentDelegationCall(call)) {
              subRaw.subagentDelegations += 1;
            }
          }
        }
      }
      continue;
    }

    // Track primary vs subagent planner turn & reset pending tool calls for following results
    if (stepIsSubagent) {
      subRaw.subagentTurns += 1;
    } else {
      subRaw.primaryTurns += 1;
    }
    const turnUsage = extractStepTokenUsage(step, { model: stepModel || (!stepIsSubagent ? activeConfigModel : "") });
    if (hostIdleWakeupSincePrev && !mixedIdleTraffic && !stepIsSubagent) {
      hostIdleWakeups.count++;
      if (turnUsage.cacheReadReported && turnUsage.contextTokens > 0 && turnUsage.cacheReadTokens === 0) {
        hostIdleWakeups.coldMissCount++;
      }
      hostIdleWakeups.estimatedInputTokens += turnUsage.contextTokens;
      const inputUsage = { ...turnUsage, outputTokens: 0, thinkingTokens: 0 };
      hostIdleWakeups.estimatedCostUsd += computeStepCostUsd(inputUsage, stepModel || activeConfigModel,
        parseTimeMs(step.created_at) ?? nowMs).totalUsd;
      hostIdleWakeups.latestAt = step.created_at ?? hostIdleWakeups.latestAt;
    }
    hostIdleWakeupSincePrev = false;
    mixedIdleTraffic = false;
    const refPrevCompactCtx = stepIsSubagent
      ? (!seenPrimaryCompactTurn ? prevCompactSubCtx : 0)
      : prevCompactPrimaryCtx;
    const turnShrink =
      (!stepIsSubagent || !seenPrimaryCompactTurn) && refPrevCompactCtx > 0 && turnUsage.contextTokens > 0
        ? detectContextShrink(refPrevCompactCtx, turnUsage.contextTokens)
        : { shrunk: false, severe: false };
    if (turnShrink.shrunk) {
      seenReadSignatures.clear();
    }
    pendingToolCalls = [];
    pendingCallCursor = 0;
    pendingCallsById.clear();

    // Collect immediately following tool result steps (GENERIC / TOOL_RESULT) before next PLANNER_RESPONSE / USER_INPUT
    const followingResults = [];
    for (let j = i + 1; j < normalizedSteps.length; j++) {
      const nxt = normalizedSteps[j];
      if (!nxt || typeof nxt !== "object") continue;
      if (nxt.type === "PLANNER_RESPONSE" || nxt.type === "USER_INPUT") break;
      if (nxt.type === "GENERIC" || nxt.type === "TOOL_RESULT") {
        followingResults.push(nxt);
      }
    }

    const currTurnTools = [];
    const turnEditedFiles = [];
    let turnRanSyncCheck = false;
    const callBareTools = [];
    const callInfoList = [];
    const callInfoById = new Map();
    const turnLaunchedBgChecks = [];
    const resultByCallId = new Map();
    const bareToolByCallId = new Map();
    let ambiguousCallIds;
    const precomputedBareTools = [];
    for (const r of followingResults) {
      const rid = r?.tool_call_id ?? r?.call_id ?? r?.toolCallId ?? null;
      if (rid !== null && rid !== undefined && String(rid).trim() !== "") {
        if (resultByCallId.has(String(rid))) (ambiguousCallIds ??= new Set()).add(String(rid));
        resultByCallId.set(String(rid), r);
      }
    }
    if (Array.isArray(step.tool_calls)) {
      for (let callIdx = 0; callIdx < step.tool_calls.length; callIdx++) {
        const call = step.tool_calls[callIdx];
        const desc = getCallDesc(call);
        precomputedBareTools.push(desc.bareTool);
        const callId = call?.id ?? call?.tool_call_id ?? call?.call_id ?? null;
        if (callId !== null && callId !== undefined && String(callId).trim() !== "") {
          if (bareToolByCallId.has(String(callId))) (ambiguousCallIds ??= new Set()).add(String(callId));
          bareToolByCallId.set(String(callId), desc.bareTool);
        }
      }
    }
    const isStepLevelAborted =
      step.aborted === true ||
      step.cancelled === true ||
      step.canceled === true ||
      /^(?:cancelled|canceled|aborted|interrupted)$/i.test(
        String(step.stop_reason ?? step.stopReason ?? step.status ?? "")
      );
    const allFollowingCanceled =
      followingResults.length > 0 &&
      followingResults.every((r, rIdx) => {
        const rid = r?.tool_call_id ?? r?.call_id ?? r?.toolCallId ?? null;
        const rBareTool =
          (rid !== null && rid !== undefined && bareToolByCallId.get(String(rid))) ||
          precomputedBareTools[rIdx] ||
          "";
        return memoIsStepCanceled(r, rBareTool);
      });
    const isTurnAborted = isStepLevelAborted || allFollowingCanceled;

    // Pre-collect non-canceled edited project paths & metadata for this turn so parallel tool_calls
    // (e.g. run_checks ordered before edit_file) share one consistent candidate set and editEpoch.
    const preparedCalls = [];
    let turnCalledCtxResume = false;
    let turnDeliveredCtxResume = false;
    if (Array.isArray(step.tool_calls)) {
      for (let callIdx = 0; callIdx < step.tool_calls.length; callIdx++) {
        const call = step.tool_calls[callIdx];
        const name = call?.name || "";
        const args = getCallArgs(call);
        const eff = unwrapEffectiveTool(call);
        const desc = getCallDesc(call);
        const callId = call?.id ?? call?.tool_call_id ?? call?.call_id ?? null;
        const callIdKey = callId !== null && callId !== undefined && String(callId).trim() !== "" ? String(callId) : null;
        const isCheckCall = isCheckOrVerifyCall(call);
        const isRunChecks = desc.bareTool === "run_checks" || /(?:^|_)run_checks$/.test(desc.bareTool);
        const isManageTask = desc.bareTool === "manage_task" || /(?:^|_)manage_task$/.test(desc.bareTool);
        const cmdStr =
          desc.bareTool === "run_command"
            ? unwrapQuotedWrapperArg(String(eff.args?.CommandLine ?? eff.args?.commandLine ?? eff.args?.command ?? ""))
            : "";
        const isApplyEditsCall =
          desc.bareTool === "apply_edits" || /(?:^|_)apply_edits$/.test(desc.bareTool);
        const verifyCmdStr = isApplyEditsCall ? extractApplyEditsVerifyCommand(eff.args) : "";
        const isDaemon = isTruthyBooleanArg(eff.args?.IsDaemon ?? eff.args?.isDaemon);
        const matchedResult = (callIdKey && resultByCallId.get(callIdKey)) || followingResults[callIdx];
        const callCanceled = matchedResult ? memoIsStepCanceled(matchedResult, desc.bareTool) : false;
        if (
          !stepIsSubagent &&
          !isTurnAborted &&
          !callCanceled &&
          (desc.bareTool === "ctx_resume" || /(?:^|_)ctx_resume$/.test(desc.bareTool))
        ) {
          turnCalledCtxResume = true;
          const resultId = matchedResult?.tool_call_id ?? matchedResult?.call_id ?? matchedResult?.toolCallId;
          const paired = callIdKey ? !ambiguousCallIds?.has(callIdKey) && resultId != null && String(resultId) === callIdKey :
            resultId == null && step.tool_calls.length === 1 && followingResults.length === 1 &&
              (matchedResult?.type === "TOOL_RESULT" || matchedResult?.tool_name || matchedResult?.toolName);
          if (paired && deliveredResume(step, call, eff.args, matchedResult, optionConvId)) turnDeliveredCtxResume = true;
        }
        const callIsBgLaunch = matchedResult ? memoIsStepBgLaunch(matchedResult, desc.bareTool) : false;
        const callIsZeroMatchFilter =
          !callIsBgLaunch &&
          desc.bareTool === "run_command" &&
          Boolean(matchedResult) &&
          isZeroMatchFilterExit(
            cmdStr,
            typeof matchedResult.content === "string" ? matchedResult.content : "",
            matchedResult.exit_code ?? matchedResult.exitCode
          );
        const edited = extractCallEditPaths(call, options);
        const applyEditsEval =
          isApplyEditsCall && matchedResult && !callCanceled && !callIsBgLaunch
            ? evaluateApplyEditsResult({
                resultStep: matchedResult,
                effArgs: eff.args,
                candidateEditedPaths: edited,
                options,
                hasVerify: isCheckCall,
                isFailed: memoIsStepFailure(matchedResult, desc.bareTool),
                isTimeoutOnly: memoIsStepTimeoutOnly(matchedResult, desc.bareTool)
              })
            : null;
        if (!stepIsSubagent && !isTurnAborted && !callCanceled && edited.length > 0) {
          if (isApplyEditsCall && applyEditsEval) {
            if (applyEditsEval.appliedPaths.length > 0) {
              for (const ep of applyEditsEval.appliedPaths) {
                turnEditedFiles.push(ep);
                sessionEditedFiles.add(ep);
              }
              if (applyEditsEval.editApplied) editEpoch += 1;
            }
          } else {
            const editCallFailed =
              !matchedResult || callIsBgLaunch
                ? false
                : memoIsStepFailure(matchedResult, desc.bareTool) ||
                  memoIsStepTimeoutOnly(matchedResult, desc.bareTool) ||
                  SINGLE_FILE_EDIT_PLAIN_ERROR_RE.test(
                    stripLeadingHarnessMeta(typeof matchedResult.content === "string" ? matchedResult.content : "")
                  );
            if (!editCallFailed) {
              for (const ep of edited) {
                turnEditedFiles.push(ep);
                sessionEditedFiles.add(ep);
              }
              editEpoch += 1;
            }
          }
        }
        preparedCalls.push({
          call,
          name,
          args,
          eff,
          desc,
          callIdKey,
          isCheckCall,
          isRunChecks,
          isApplyEditsCall,
          applyEditsEval,
          isManageTask,
          cmdStr,
          verifyCmdStr,
          isDaemon,
          matchedResult,
          callCanceled,
          callIsBgLaunch,
          callIsZeroMatchFilter,
          edited
        });
      }
      if (!stepIsSubagent && !isTurnAborted && turnEditedFiles.length > 0) {
        for (const ep of turnEditedFiles) {
          fileLastEditEpoch.set(ep, editEpoch);
        }
      }
    }

    const staticCandidateFiles = !stepIsSubagent && !isTurnAborted
      ? new Set([...turnEditedFiles, ...pendingEditFiles, ...fileOscState.keys(), ...sessionEditedFiles])
      : null;

    // Track duplicate read_file / view_file calls, edit invalidations, loop fingerprints & edit<->fail oscillations
    if (preparedCalls.length > 0) {
      const invalidatePath = (pNorm) => {
        if (!pNorm) return;
        const base = path.posix.basename(pNorm);
        for (const sig of Array.from(seenReadSignatures)) {
          const sigPath = sig.slice(0, sig.lastIndexOf(":", sig.lastIndexOf(":") - 1));
          if (
            sigPath === pNorm ||
            sigPath.endsWith(`/${pNorm}`) ||
            pNorm.endsWith(`/${sigPath}`) ||
            (pNorm === base && path.posix.basename(sigPath) === base)
          ) {
            seenReadSignatures.delete(sig);
          }
        }
      };

      if (stepIsSubagent) {
        subRaw.subagentToolCalls += preparedCalls.length;
      } else {
        subRaw.primaryToolCalls += preparedCalls.length;
      }

      for (let callIdx = 0; callIdx < preparedCalls.length; callIdx++) {
        const {
          call,
          name,
          args,
          eff,
          desc,
          callIdKey,
          isCheckCall,
          isRunChecks,
          isApplyEditsCall,
          applyEditsEval,
          isManageTask,
          cmdStr,
          verifyCmdStr,
          isDaemon,
          matchedResult,
          callCanceled,
          callIsBgLaunch,
          callIsZeroMatchFilter
        } = preparedCalls[callIdx];
        callBareTools.push(desc.bareTool);

        const callMeasure = estimateTextTokens(serializeToolCallPayload(call));
        compRaw.toolCalls.bytes += callMeasure.bytes;
        compRaw.toolCalls.estTokens += callMeasure.estTokens;
        const isDelegation = isSubagentDelegationCall(call);
        if (isDelegation) {
          subRaw.subagentDelegations += 1;
          if (!stepIsSubagent) {
            subRaw.subagentTrafficEstTokens += callMeasure.estTokens;
          }
        }
        if (stepIsSubagent) {
          subRaw.subagentResultBytes += callMeasure.bytes;
          subRaw.subagentResultEstTokens += callMeasure.estTokens;
          subRaw.subagentTrafficEstTokens += callMeasure.estTokens;
        }
        const callMeta = {
          bareTool: desc.bareTool,
          tool: desc.tool,
          isDelegation,
          consumed: false
        };
        pendingToolCalls.push(callMeta);
        const runChecksEval =
          isRunChecks && matchedResult && !callCanceled && !callIsBgLaunch
            ? evaluateRunChecksResult(
                typeof matchedResult.content === "string" ? matchedResult.content : "",
                staticCandidateFiles
              )
            : null;
        const callInfo = {
          bareTool: desc.bareTool,
          args: eff.args,
          cmdStr,
          verifyCmdStr,
          isDaemon,
          isCheckCall,
          isRunChecks,
          isApplyEditsCall,
          applyEditsEval,
          isManageTask,
          matchedResult,
          runChecksEval,
          callIsZeroMatchFilter
        };
        callInfoList.push(callInfo);
        if (callIdKey) {
          pendingCallsById.set(callIdKey, callMeta);
          bareToolByCallId.set(callIdKey, desc.bareTool);
          callInfoById.set(callIdKey, callInfo);
        }
        const callFailed =
          !matchedResult || callCanceled || callIsBgLaunch || callIsZeroMatchFilter
            ? false
            : runChecksEval && runChecksEval.recognized
              ? runChecksEval.outcome === "fail"
              : applyEditsEval
                ? applyEditsEval.editPhaseFailed || applyEditsEval.verifyStatus === "fail"
                : memoIsStepFailure(matchedResult, desc.bareTool);
        const resultBytes =
          matchedResult &&
          Number.isFinite(matchedResult._origContentBytes) &&
          matchedResult._origContentBytes >= 0
            ? matchedResult._origContentBytes
            : matchedResult && typeof matchedResult.content === "string"
              ? Buffer.byteLength(matchedResult.content, "utf8")
              : 0;

        if (desc.bareTool !== "finish") {
          currTurnTools.push({
            tool: desc.tool,
            target: desc.target,
            label: desc.label,
            resultBytes
          });
        }

        if (!stepIsSubagent && !isTurnAborted && !callCanceled) {
          if (isCheckCall) {
            if (callIsBgLaunch) {
              if (!isDaemon) {
                const bgTaskId = extractBackgroundTaskIdFromLaunch(matchedResult);
                if (bgTaskId) {
                  turnLaunchedBgChecks.push({ taskId: bgTaskId, cmdStr });
                }
              }
            } else if (
              !callIsZeroMatchFilter &&
              !(runChecksEval && runChecksEval.recognized && runChecksEval.outcome === "neutral") &&
              !(applyEditsEval && !applyEditsEval.verifyRan)
            ) {
              turnRanSyncCheck = true;
            }
          }
          if (isManageTask && matchedResult) {
            const mtAction = unwrapQuotedWrapperArg(String(eff.args?.Action ?? eff.args?.action ?? "")).toLowerCase();
            const mtTaskId = unwrapQuotedWrapperArg(String(eff.args?.TaskId ?? eff.args?.taskId ?? ""));
            if (mtAction === "kill" && mtTaskId) {
              settleBackgroundCheck(mtTaskId, "canceled", null, "", i, step.created_at || null);
            } else if (mtAction === "status" && mtTaskId && pendingBgChecks.has(mtTaskId)) {
              const mtCtx = getStepScanCtx(matchedResult);
              const mtText = mtCtx.getScanText();
              const { headerPart: mtHeader, outputPart: mtRawBody, hasOutputSection } = mtCtx.getSplitHeaderBody();
              const mtClassified = classifyCheckCompletionOutcome({
                rawText: mtText,
                headerPart: mtHeader,
                outputPart: mtRawBody,
                hasOutputSection,
                precomputedTrusted: mtCtx.getTrustedSplit(),
                precomputedBodyHasRealErr: mtCtx.getBodyHasRealError(),
                precomputedHeaderExitCode: mtCtx.getTrustedHeaderExitCode()
              });
              if (mtClassified) {
                settleBackgroundCheck(
                  mtTaskId,
                  mtClassified.outcome,
                  mtClassified.exitCode,
                  mtClassified.body,
                  i,
                  step.created_at || null
                );
              }
            }
          }
        }

        if (!stepIsSubagent && !isTurnAborted && !callCanceled && !IGNORED_LOOP_TOOLS.has(desc.bareTool)) {
          let effectiveFp = desc.fingerprint;
          // Passing verification (or benign 0-match filter check) after a fresh edit is healthy TDD progress, not a doom loop
          if (
            isCheckCall &&
            Boolean(matchedResult) &&
            !callFailed &&
            !callIsBgLaunch &&
            (!applyEditsEval || applyEditsEval.verifyStatus === "pass") &&
            editEpoch > 0 &&
            editEpoch > (lastPassCheckEpoch.get(desc.fingerprint) ?? 0)
          ) {
            lastPassCheckEpoch.set(desc.fingerprint, editEpoch);
            effectiveFp = `${desc.fingerprint}#pass_e${editEpoch}`;
          }
          recentCallWindow.push({ fingerprint: effectiveFp, label: desc.label });
          if (recentCallWindow.length > LOOP_WINDOW_SIZE) {
            recentCallWindow.shift();
          }
        }

        if ((name === "read_file" || name === "view_file") && args) {
          const p = normPath(args.Path ?? args.path ?? args.filePath ?? args.AbsolutePath ?? args.absolutePath);
          const sLine = args.StartLine ?? args.startLine ?? args.start_line ?? 1;
          const eLine = args.EndLine ?? args.endLine ?? args.end_line ?? "eof";
          if (p) {
            const sig = `${p}:${sLine}:${eLine}`;
            if (seenReadSignatures.has(sig)) {
              duplicateReadCount += 1;
            } else {
              seenReadSignatures.add(sig);
            }
          }
        } else if (
          (name === "edit_file" ||
            name === "write_file" ||
            name === "write_to_file" ||
            name === "replace_file_content" ||
            name === "multi_replace_file_content") &&
          args
        ) {
          invalidatePath(
            normPath(args.Path ?? args.path ?? args.TargetFile ?? args.targetFile ?? args.filePath ?? args.AbsolutePath)
          );
        } else if ((name === "apply_edits" || /(?:^|_)apply_edits$/.test(name)) && args && !args.dryRun && Array.isArray(args.edits)) {
          const baseCwd = args.cwd || "";
          for (const e of args.edits) {
            if (e && e.path) invalidatePath(normPath(e.path, baseCwd));
          }
        } else if (name === "call_mcp_tool" && args) {
          const mcpTool = unwrapQuotedWrapperArg(String(args.ToolName ?? args.toolName ?? ""));
          let mcpArgs = args.Arguments ?? args.arguments;
          if (typeof mcpArgs === "string") {
            try {
              mcpArgs = JSON.parse(mcpArgs);
            } catch {
              mcpArgs = null;
            }
          }
          if (mcpTool === "apply_edits" && mcpArgs && !mcpArgs.dryRun && Array.isArray(mcpArgs.edits)) {
            const baseCwd = mcpArgs.cwd || "";
            for (const e of mcpArgs.edits) {
              if (e && e.path) invalidatePath(normPath(e.path, baseCwd));
            }
          } else if (mcpTool === "ctx_resume") {
            seenReadSignatures.clear();
          }
        } else if (name === "ctx_resume" || /(?:^|_)ctx_resume$/.test(name)) {
          seenReadSignatures.clear();
        }
      }
    }

    // Update edit<->fail oscillation state and active tool-loop state from primary conversation turns only
    if (!stepIsSubagent) {
      const hasActiveToolCalls = callBareTools.some((t) => t && t !== "finish");
      inToolLoop = !isTurnAborted && (hasActiveToolCalls || followingResults.length > 0);
      if (!isTurnAborted) {
        const checkFailedResults = [];
        const turnCheckEvents = [];
        let turnCheckTimedOutOnly = false;
        let turnHasConvergingPass = false;
        for (let rIdx = 0; rIdx < followingResults.length; rIdx++) {
          const r = followingResults[rIdx];
          const rid = r?.tool_call_id ?? r?.call_id ?? r?.toolCallId ?? null;
          const info =
            (rid !== null && rid !== undefined && callInfoById.get(String(rid))) || callInfoList[rIdx] || null;
          const bareTool =
            (rid !== null && rid !== undefined && bareToolByCallId.get(String(rid))) ||
            info?.bareTool ||
            callBareTools[rIdx] ||
            "";
          if (memoIsStepCanceled(r, bareTool) || memoIsStepBgLaunch(r, bareTool)) {
            continue;
          }
          const rText = typeof r?.content === "string" ? r.content : "";
          if (info?.isRunChecks) {
            const rc =
              info.runChecksEval && info.matchedResult === r
                ? info.runChecksEval
                : evaluateRunChecksResult(rText, staticCandidateFiles);
            if (rc.recognized) {
              const batchMeta = extractBatchCheckIdentities(info.args?.commands, rc.blockResults || []);
              const batchTotalCount = Number(rc.headerTotalCount || batchMeta.identities.length || 0);
              const passedBatchNames =
                rc.outcome === "pass" && Array.isArray(rc.blockResults)
                  ? rc.blockResults
                      .filter((b) => b && b.outcome === "pass")
                      .map((b) => b.name || formatCheckDisplayName("", b.cmd))
                      .filter(Boolean)
                  : [];
              if (Array.isArray(rc.blockResults)) {
                for (let bIdx = 0; bIdx < rc.blockResults.length; bIdx++) {
                  const blk = rc.blockResults[bIdx];
                  const isLastCleanPass =
                    rc.outcome === "pass" &&
                    blk.outcome === "pass" &&
                    passedBatchNames.length > 1 &&
                    bIdx === rc.blockResults.length - 1;
                  turnCheckEvents.push({
                    outcome: blk.outcome,
                    kind: blk.kind,
                    name: blk.name,
                    command: blk.cmd,
                    exitCode: blk.exitCode,
                    body: blk.body,
                    missingDetails: Boolean(blk.missingDetails),
                    missingFailureCount: Number(blk.missingFailureCount || 0),
                    summaryHeader: blk.summaryHeader || "",
                    ...(blk.missingDetails
                      ? {
                          batchKeys: batchMeta.batchKeys,
                          batchIdentities: batchMeta.identities,
                          batchCommands: batchMeta.batchCommands,
                          batchTotalCount
                        }
                      : {}),
                    ...(isLastCleanPass ? { batchNames: passedBatchNames } : {})
                  });
                }
              }
              if (rc.outcome === "fail") {
                checkFailedResults.push({ ...r, content: rc.profileContent || rText });
              } else if (rc.outcome === "timeout_only") {
                turnCheckTimedOutOnly = true;
              } else if (rc.outcome === "pass") {
                turnHasConvergingPass = true;
                if ((rc.headerFailedCount ?? 0) === 0) {
                  resolveMissingRunChecksFailures(editEpoch, i, batchMeta.identities, batchTotalCount);
                }
              }
              continue;
            }
          }
          if (bareTool === "run_command" && info?.cmdStr) {
            const isZeroMatch =
              info.matchedResult === r
                ? Boolean(info.callIsZeroMatchFilter)
                : isZeroMatchFilterExit(info.cmdStr, rText, r?.exit_code ?? r?.exitCode);
            if (isZeroMatch) {
              continue;
            }
          }
          const isApplyEditsCall =
            Boolean(info?.isApplyEditsCall) ||
            bareTool === "apply_edits" ||
            /(?:^|_)apply_edits$/.test(bareTool);
          if (isApplyEditsCall) {
            if (!info?.isCheckCall) {
              continue;
            }
            const ae =
              info.applyEditsEval && info.matchedResult === r
                ? info.applyEditsEval
                : evaluateApplyEditsResult({
                    resultStep: r,
                    effArgs: info.args,
                    candidateEditedPaths: [],
                    options,
                    hasVerify: true,
                    isFailed: memoIsStepFailure(r, bareTool),
                    isTimeoutOnly: memoIsStepTimeoutOnly(r, bareTool)
                  });
            if (!ae.verifyRan) {
              continue;
            }
            const verifyCmd = info.verifyCmdStr || "";
            const effectiveVerifyBody = ae.verifyBody !== null && ae.verifyBody !== undefined ? ae.verifyBody : rText;
            if (ae.verifyStatus === "fail") {
              checkFailedResults.push(
                effectiveVerifyBody === rText ? r : { ...r, content: effectiveVerifyBody }
              );
              turnCheckEvents.push({
                outcome: "fail",
                kind: classifyCheckKind("", verifyCmd),
                name: formatCheckDisplayName("", verifyCmd),
                command: verifyCmd,
                exitCode: typeof ae.verifyExitCode === "number" && ae.verifyExitCode > 0 ? ae.verifyExitCode : 1,
                body: effectiveVerifyBody
              });
            } else if (ae.verifyStatus === "timeout") {
              turnCheckTimedOutOnly = true;
              turnCheckEvents.push({
                outcome: "timeout",
                kind: classifyCheckKind("", verifyCmd),
                name: formatCheckDisplayName("", verifyCmd),
                command: verifyCmd,
                exitCode: ae.verifyExitCode === 124 ? 124 : null,
                body: effectiveVerifyBody
              });
            } else if (ae.verifyStatus === "pass") {
              if (!verifyCmd || !isNonConvergingPassCommand(verifyCmd)) {
                turnHasConvergingPass = true;
                if (verifyCmd) {
                  turnCheckEvents.push({
                    outcome: "pass",
                    kind: classifyCheckKind("", verifyCmd),
                    name: formatCheckDisplayName("", verifyCmd),
                    command: verifyCmd,
                    exitCode: 0,
                    body: effectiveVerifyBody
                  });
                }
              }
            }
            continue;
          }
          if (
            bareTool === "run_command" &&
            isRealGitCommitCommand(info?.cmdStr || "") &&
            !memoIsStepFailure(r, bareTool) &&
            !memoIsStepTimeoutOnly(r, bareTool) &&
            isSuccessfulGitCommitOutput(rText)
          ) {
            for (const [slotKey, slot] of Array.from(checkSlots.entries())) {
              if (slot && slot.outcome === "fail" && (slot.stepIndex ?? -1) < i) {
                checkSlots.delete(slotKey);
              }
            }
            if (latestCheck && latestCheck.outcome === "fail" && (latestCheck.stepIndex ?? -1) < i) {
              latestCheck = null;
            }
          }
          if (!info?.isCheckCall) {
            continue;
          }
          const checkCmdForEvent = bareTool === "run_command" ? info?.cmdStr || "" : "";
          const checkCode =
            typeof (r?.exit_code ?? r?.exitCode) === "number"
              ? (r?.exit_code ?? r?.exitCode)
              : getStepScanCtx(r).getHeaderExitCode();
          if (memoIsStepFailure(r, bareTool)) {
            checkFailedResults.push(r);
            turnCheckEvents.push({
              outcome: "fail",
              kind: classifyCheckKind("", checkCmdForEvent),
              name: formatCheckDisplayName("", checkCmdForEvent),
              command: checkCmdForEvent,
              exitCode: typeof checkCode === "number" && checkCode > 0 ? checkCode : 1,
              body: rText
            });
          } else if (memoIsStepTimeoutOnly(r, bareTool)) {
            turnCheckTimedOutOnly = true;
            turnCheckEvents.push({
              outcome: "timeout",
              kind: classifyCheckKind("", checkCmdForEvent),
              name: formatCheckDisplayName("", checkCmdForEvent),
              command: checkCmdForEvent,
              exitCode: checkCode === 124 ? 124 : null,
              body: rText
            });
          } else if (bareTool === "run_command") {
            if (isConvergingVerifyCommand(info.cmdStr)) {
              turnHasConvergingPass = true;
              turnCheckEvents.push({
                outcome: "pass",
                kind: classifyCheckKind("", info.cmdStr),
                name: formatCheckDisplayName("", info.cmdStr),
                command: info.cmdStr,
                exitCode: 0,
                body: rText
              });
            }
          } else {
            turnHasConvergingPass = true;
          }
        }
        if (turnCheckEvents.length > 0) {
          const eventOrder = { pass: 0, timeout: 1, fail: 2 };
          turnCheckEvents.sort((a, b) => (eventOrder[a.outcome] ?? 0) - (eventOrder[b.outcome] ?? 0));
          const eventFiles = turnEditedFiles.length > 0 ? turnEditedFiles : Array.from(pendingEditFiles);
          for (const ev of turnCheckEvents) {
            recordCheckOutcome({
              outcome: ev.outcome,
              kind: ev.kind,
              name: ev.name,
              command: ev.command,
              exitCode: ev.exitCode,
              body: ev.body,
              files: eventFiles,
              editEpoch,
              launchStep: i,
              stepIndex: i,
              at: step.created_at || null,
              missingDetails: Boolean(ev.missingDetails),
              missingFailureCount: Number(ev.missingFailureCount || 0),
              summaryHeader: ev.summaryHeader || "",
              batchKeys: ev.batchKeys || null,
              batchIdentities: ev.batchIdentities || null,
              batchCommands: ev.batchCommands || null,
              batchTotalCount: Number(ev.batchTotalCount || 0),
              batchNames: ev.batchNames || null
            });
          }
        }
        const turnCheckFailed = checkFailedResults.length > 0;
        const turnPassLeavesSameKindFailure =
          turnHasConvergingPass &&
          !turnCheckFailed &&
          !turnCheckTimedOutOnly &&
          turnCheckEvents.length > 0 &&
          turnCheckEvents.every((ev) => ev.outcome === "pass") &&
          Array.from(checkSlots.values()).some((slot) => {
            if (!slot || slot.outcome !== "fail") return false;
            const failId =
              slot._identity ||
              extractCheckIdentity(slot.kind, slot.name, slot.command, { missingDetails: slot.missingDetails });
            if (failId.isBroad) return false;
            return turnCheckEvents.some((ev) => {
              const passId = extractCheckIdentity(ev.kind, ev.name, ev.command);
              return (
                !passId.isBroad &&
                passId.kind === slot.kind &&
                (passId.tool !== "pkg-test" || (Array.isArray(passId.filters) && passId.filters.length > 0))
              );
            });
          });
        if (turnLaunchedBgChecks.length > 0) {
          const filesAtLaunch = new Set([...pendingEditFiles, ...turnEditedFiles]);
          for (const bg of turnLaunchedBgChecks) {
            pendingBgChecks.set(bg.taskId, {
              cmdStr: bg.cmdStr,
              launchEditEpoch: editEpoch,
              launchStep: i,
              canConverge: isConvergingVerifyCommand(bg.cmdStr),
              filesAtLaunch: new Set(filesAtLaunch)
            });
          }
        }
        if (turnEditedFiles.length > 0 && turnCheckFailed) {
          recordFileFailureCycle(turnEditedFiles, checkFailedResults, editEpoch, i);
          pendingEditFiles.clear();
        } else if (
          turnEditedFiles.length > 0 &&
          turnHasConvergingPass &&
          !turnCheckFailed &&
          !turnCheckTimedOutOnly &&
          !turnPassLeavesSameKindFailure &&
          followingResults.length > 0
        ) {
          if (hasSiblingBgCheckForEpoch(editEpoch)) {
            for (const f of turnEditedFiles) {
              pendingEditFiles.add(f);
              fileLastEditEpoch.set(f, editEpoch);
            }
            deferredBgPasses.set(editEpoch, Math.max(deferredBgPasses.get(editEpoch) ?? -1, i));
          } else {
            fileOscState.clear();
            pendingEditFiles.clear();
            deferredBgPasses.clear();
          }
        } else if (turnEditedFiles.length > 0) {
          for (const f of turnEditedFiles) {
            pendingEditFiles.add(f);
            fileLastEditEpoch.set(f, editEpoch);
          }
        } else if (turnRanSyncCheck && turnCheckFailed) {
          epochBgFailedStep.set(editEpoch, Math.max(epochBgFailedStep.get(editEpoch) ?? -1, i));
          deferredBgPasses.delete(editEpoch);
          if (pendingEditFiles.size > 0) {
            recordFileFailureCycle(pendingEditFiles, checkFailedResults, editEpoch, i);
            pendingEditFiles.clear();
          }
        } else if (
          turnHasConvergingPass &&
          !turnCheckFailed &&
          !turnCheckTimedOutOnly &&
          !turnPassLeavesSameKindFailure &&
          followingResults.length > 0
        ) {
          if (hasSiblingBgCheckForEpoch(editEpoch)) {
            deferredBgPasses.set(editEpoch, Math.max(deferredBgPasses.get(editEpoch) ?? -1, i));
          } else {
            fileOscState.clear();
            pendingEditFiles.clear();
            deferredBgPasses.clear();
          }
        }
      }
    }

    const safeIn = turnUsage.inputTokens;
    const safeCache = turnUsage.cacheReadTokens;
    const safeCacheCreate = turnUsage.cacheCreationTokens;
    const safeCacheCreate1h = turnUsage.cacheCreation1hTokens;
    const safeOut = turnUsage.outputTokens;
    const safeThinking = turnUsage.thinkingTokens;
    const ctxTok = turnUsage.contextTokens;
    const tMs = parseTimeMs(step.created_at);
    const model = stepModel || (!stepIsSubagent ? activeConfigModel : "");

    if (safeOut > 0) outputTokensTotal += safeOut;
    if (safeThinking > 0) thinkingTokensTotal += safeThinking;
    if (ctxTok > 0 || safeOut > 0 || safeThinking > 0) {
      stepCostItems.push({
        usage: {
          inputTokens: safeIn,
          cacheReadTokens: safeCache,
          cacheCreationTokens: safeCacheCreate,
          cacheCreation1hTokens: safeCacheCreate1h,
          outputTokens: safeOut,
          thinkingTokens: safeThinking
        },
        model: model || prevModel || "",
        atMs: tMs ?? lastPlannerMs ?? nowMs
      });
    }

    // Context composition for thinking & assistant visible output (no double-counting thinking vs thinking_tokens)
    const thinkingText = extractStepText(step.thinking ?? step.reasoning_content ?? step.reasoning);
    const thinkingMeasure = estimateTextTokens(thinkingText);
    const turnThinkingBytes = thinkingMeasure.bytes;
    const turnThinkingEstTokens = safeThinking > 0 ? safeThinking : thinkingMeasure.estTokens;
    compRaw.thinking.bytes += turnThinkingBytes;
    compRaw.thinking.estTokens += turnThinkingEstTokens;

    const assistantMeasure = estimateTextTokens(extractStepText(step.content));
    compRaw.assistant.bytes += assistantMeasure.bytes;
    compRaw.assistant.estTokens += assistantMeasure.estTokens;

    if (stepIsSubagent) {
      subRaw.subagentResultBytes += turnThinkingBytes + assistantMeasure.bytes;
      subRaw.subagentResultEstTokens += turnThinkingEstTokens + assistantMeasure.estTokens;
      subRaw.subagentTrafficEstTokens += turnThinkingEstTokens + assistantMeasure.estTokens;
    }

    if (ctxTok > 0) {
      if (!capturedInitialPrimaryPrefix && !stepIsSubagent) {
        capturedInitialPrimaryPrefix = true;
        const firstExplicitIdx = parseExplicitStepIndex(step);
        if (
          !isTailTruncated &&
          compactionCount === 0 &&
          ctxTok <= 64000 &&
          (firstExplicitIdx === null || firstExplicitIdx <= 6)
        ) {
          initialPrimaryPrefixTokens = Math.max(0, ctxTok - preFirstPrimaryEstTokens);
        }
      }
      if (!stepIsSubagent || !seenPrimaryCompactTurn) {
        awaitingPostCompactPlanner = false;
      }
      turnsWithUsage += 1;
      cachedTokensTotal += safeCache;
      uncachedInputTokensTotal += safeIn;
      cacheCreationTokensTotal += safeCacheCreate;
      cacheCreation1hTokensTotal += safeCacheCreate1h;
      currentContextTokens = ctxTok;
      if (ctxTok > peakContextTokens) peakContextTokens = ctxTok;
      if (model) currentModel = model;
      if (tMs !== null) lastPlannerMs = tMs;

      const activeTurnProfile = resolveModelProfile(model || prevModel || currentModel, {
        atMs: tMs ?? lastPlannerMs ?? nowMs
      });
      const activeMinCacheable = activeTurnProfile.minCacheableTokens ?? MIN_CACHEABLE_CONTEXT_TOKENS;
      if (safeCacheCreate1h > 0) {
        seen1hWriteByProfile.set(activeTurnProfile.id, true);
      }

      if (totalMediaCount > 0 && ctxTok >= 150000) {
        multimodalHighCtxTurns += 1;
      }

      const isCacheReported = Boolean(turnUsage.cacheReadReported);
      let turnHitRate = null;
      if (isCacheReported) {
        reportedCacheTurns += 1;
        turnHitRate = Number((safeCache / ctxTok).toFixed(4));
        if (ctxTok >= activeMinCacheable) {
          hitRateSum += safeCache / ctxTok;
          hitRateCount += 1;
        }
      } else {
        unreportedCacheTurns += 1;
        unreportedCacheInputTokensTotal += ctxTok;
        unreportedCacheCreationTokensTotal += safeCacheCreate;
      }

      const deltaTokens = hasSeenPlanner ? ctxTok - prevCtxTokens : 0;
      let dominantTrigger = null;
      let triggerDisplayLabel = null;
      if (prevTurnTools.length > 0) {
        dominantTrigger = prevTurnTools[0];
        let totalTurnResultBytes = 0;
        for (const item of prevTurnTools) {
          totalTurnResultBytes += item.resultBytes || 0;
          if (item.resultBytes > dominantTrigger.resultBytes) {
            dominantTrigger = item;
          }
        }
        const toolCount = prevTurnTools.length;
        triggerDisplayLabel =
          toolCount > 1 ? `${dominantTrigger.label} +${toolCount - 1}` : dominantTrigger.label;
        if (deltaTokens > 0) {
          const entry = {
            stepIndex: step.step_index ?? i,
            turn: turnsWithUsage,
            deltaTokens,
            ctxTokens: ctxTok,
            tool: dominantTrigger.tool,
            target: dominantTrigger.target,
            label: triggerDisplayLabel,
            toolCount
          };
          if (toolCount > 1) {
            entry.parallelTools = prevTurnTools
              .slice()
              .sort((a, b) => (b.resultBytes || 0) - (a.resultBytes || 0))
              .slice(0, 6)
              .map((item) => ({
                tool: item.tool,
                target: item.target,
                label: item.label,
                resultBytes: item.resultBytes || 0,
                sharePct:
                  totalTurnResultBytes > 0
                    ? Math.round(((item.resultBytes || 0) / totalTurnResultBytes) * 100)
                    : Math.round(100 / toolCount)
              }));
          }
          deltaAttributions.push(entry);
        }
      }

      let turnWasBust = false;
      let turnBustCause = null;
      let turnBustReadState = null;
      let turnBustEntry = null;
      let turnWasWarmHit = false;
      let turnWastedTokens = 0;
      let turnWastedRewritten = 0;

      // Check for cache bust relative to previous warm turn's prefix size.
      // Turns whose upstream omitted cache-read telemetry (`cacheReadReported === false`)
      // are surfaced separately rather than being misclassified as 0% cache busts.
      if (hasSeenPlanner && prevCtxTokens >= activeMinCacheable && isCacheReported) {
        warmTurns += 1;
        const retainedRatio = prevCtxTokens > 0 ? safeCache / prevCtxTokens : 1;
        const gapSec =
          tMs !== null && prevPlannerMs !== null && tMs >= prevPlannerMs
            ? Math.round((tMs - prevPlannerMs) / 1000)
            : null;
        const sameModel = !prevModel || !model || prevModel === model;
        // Gemini 4 implicit caching only caches the full previous request when the new turn adds
        // >= 2,050 tokens; for smaller turns it re-processes the trailing 2,050 tokens at standard rate.
        const tailReprocessThreshold = activeTurnProfile.minTurnDeltaForFullCache || 0;
        const isExpectedSmallDeltaTailReprocess =
          tailReprocessThreshold > 0 &&
          sameModel &&
          !mediaLoadedSincePrev &&
          !systemMsgSincePrev &&
          ctxTok >= prevCtxTokens &&
          deltaTokens > 0 &&
          deltaTokens < tailReprocessThreshold &&
          safeCache > 0 &&
          prevCtxTokens - safeCache <= tailReprocessThreshold + 256;
        const upperSec =
          explicitTtlSec !== null && explicitTtlSec > 0
            ? explicitTtlSec
            : activeTurnProfile.ttlSec || DEFAULT_CACHE_TTL_SEC;
        const isBust =
          !isExpectedSmallDeltaTailReprocess &&
          (retainedRatio < BUST_DROP_RATIO || (prevCtxTokens >= 10000 && safeCache === 0));

        if (!isBust) {
          if (safeCache > 0) turnWasWarmHit = true;
          if (turnUsage.cacheReadReported && safeCache > 0 && sameModel && gapSec !== null) {
            if (gapSec < SHORT_GAP_MIN_SEC) {
              shortGapColdSummary.shortGapHotCount += 1;
            } else if (gapSec < upperSec) {
              pushShortGapWindow({ qualifying: false, hot: true, gapSec, atMs: tMs ?? nowMs });
              if (gapSec >= SHORT_GAP_RELEASE_HOT_GAP_SEC) {
                shortGapColdSummary.hotReleaseStreak += 1;
              }
            }
          }
          if (retainedRatio >= BUST_DROP_RATIO && safeCache > 0 && gapSec !== null && sameModel) {
            if (maxWarmHitGapSec === null || gapSec > maxWarmHitGapSec) {
              maxWarmHitGapSec = gapSec;
            }
            const prevProfileMax = maxWarmGapByProfile.get(activeTurnProfile.id);
            if (prevProfileMax === undefined || gapSec > prevProfileMax) {
              maxWarmGapByProfile.set(activeTurnProfile.id, gapSec);
            }
            if (gapSec >= TTL_WARM_SAMPLE_MIN_SEC && gapSec <= TTL_SAMPLE_MAX_SEC) {
              pushProfileObservation(warmObsByProfile, activeTurnProfile.id, {
                gapSec,
                atMs: tMs ?? nowMs
              });
            }
          }
        } else {
          turnWasBust = true;
          const turnCal = estimateCalibratedTtl(activeTurnProfile, {
            explicitTtlSec,
            sessionMaxWarmGapSec: maxWarmGapByProfile.get(activeTurnProfile.id) ?? null,
            sessionHas1hWrite: Boolean(seen1hWriteByProfile.get(activeTurnProfile.id)),
            sessionWarmSamples: warmObsByProfile.get(activeTurnProfile.id) || [],
            sessionColdSamples: coldObsByProfile.get(activeTurnProfile.id) || [],
            historyRecord: historicalTtlByProfile ? historicalTtlByProfile[activeTurnProfile.id] : null,
            nowMs: tMs ?? nowMs,
            convId: optionConvId
          });
          const turnTtlSec = turnCal.ttlSec;

          // Record pure-idle cold miss candidate INDEPENDENT of `turnTtlSec` / `cause === "ttl_idle_expiry"`
          // to prevent upward-only calibration lock-in when server TTL shrinks, while filtering out sub-baseline
          // (< profile.ttlSec) replica-routing/prefix-drift misses so they never evict genuine >= profile.ttlSec cold samples.
          const minColdSampleSec =
            explicitTtlSec !== null && explicitTtlSec > 0
              ? Math.max(60, Math.min(TTL_COLD_SAMPLE_MIN_SEC, explicitTtlSec))
              : Math.max(TTL_COLD_SAMPLE_MIN_SEC, activeTurnProfile.ttlSec || DEFAULT_CACHE_TTL_SEC);
          if (
            sameModel &&
            ctxTok >= prevCtxTokens * BUST_DROP_RATIO &&
            !mediaLoadedSincePrev &&
            !systemMsgSincePrev &&
            safeCache / prevCtxTokens < TTL_PURE_COLD_MAX_CACHE_RATIO &&
            gapSec !== null &&
            gapSec >= minColdSampleSec &&
            gapSec <= TTL_SAMPLE_MAX_SEC
          ) {
            pushProfileObservation(coldObsByProfile, activeTurnProfile.id, {
              gapSec,
              atMs: tMs ?? nowMs
            });
          }

          let cause = "prefix_drift";
          if (prevModel && model && model !== prevModel) {
            cause = "model_switch";
          } else if (ctxTok < prevCtxTokens * BUST_DROP_RATIO) {
            cause = "compaction_or_truncation";
            // Reset seen read signatures after compaction
            seenReadSignatures.clear();
          } else if (gapSec !== null && gapSec >= turnTtlSec) {
            cause = "ttl_idle_expiry";
          } else if (mediaLoadedSincePrev) {
            cause = "multimodal_media";
          } else if (systemMsgSincePrev) {
            cause = "system_injection";
          }

          turnBustCause = cause;
          if (cause === "prefix_drift") {
            if (safeCache === 0) {
              turnBustReadState = "zero";
              driftBreakdown.zeroRead += 1;
            } else {
              turnBustReadState = "partial";
              driftBreakdown.partialRead += 1;
            }
            if (
              turnUsage.cacheReadReported &&
              safeCache === 0 &&
              sameModel &&
              !mediaLoadedSincePrev &&
              !systemMsgSincePrev &&
              ctxTok >= prevCtxTokens * BUST_DROP_RATIO &&
              gapSec !== null &&
              gapSec >= SHORT_GAP_MIN_SEC &&
              gapSec < upperSec
            ) {
              const sampleAtMs = tMs ?? nowMs;
              shortGapColdSummary.count += 1;
              if (gapSec <= 60) {
                shortGapColdSummary.under60sCount += 1;
              }
              if (shortGapColdSummary.minGapSec === null || gapSec < shortGapColdSummary.minGapSec) {
                shortGapColdSummary.minGapSec = gapSec;
              }
              if (shortGapColdSummary.maxGapSec === null || gapSec > shortGapColdSummary.maxGapSec) {
                shortGapColdSummary.maxGapSec = gapSec;
              }
              if (
                shortGapColdSummary.lastQualifyingAtMs === null ||
                sampleAtMs > shortGapColdSummary.lastQualifyingAtMs
              ) {
                shortGapColdSummary.lastQualifyingAtMs = sampleAtMs;
              }
              shortGapColdSummary.hotReleaseStreak = 0;
              pushShortGapWindow({ qualifying: true, hot: false, gapSec, atMs: sampleAtMs });
            }
          }
          const expectedReusable = Math.min(prevCtxTokens, ctxTok);
          const wastedTokens = Math.max(0, expectedReusable - safeCache);
          turnWastedTokens = wastedTokens;
          turnWastedRewritten = Math.min(wastedTokens, safeCacheCreate);
          bustsByCause[cause] += 1;
          wastedTokensTotal += wastedTokens;
          wastedRewrittenTokens += turnWastedRewritten;

          turnBustEntry = {
            stepIndex: step.step_index ?? i,
            hasExplicitStepIndex: step.step_index !== undefined && step.step_index !== null,
            at: step.created_at || null,
            cause,
            bustReadState: turnBustReadState,
            prevCtxTokens,
            currCtxTokens: ctxTok,
            cacheReadTokens: safeCache,
            wastedTokens,
            gapSec,
            model: model || prevModel || null
          };
          recentBusts.push(turnBustEntry);
        }
      }

      turnBillingItems.push({
        profile: activeTurnProfile,
        cacheReadReported: isCacheReported,
        safeIn,
        safeCache,
        safeCacheCreate,
        safeCacheCreate1h,
        turnWastedTokens,
        turnWastedRewritten
      });

      allTurns.push({
        turn: turnsWithUsage,
        stepIndex: step.step_index ?? i,
        at: step.created_at || null,
        ctxTokens: ctxTok,
        cacheReadTokens: safeCache,
        cacheReadReported: isCacheReported,
        cacheCreationTokens: safeCacheCreate,
        uncachedTokens: safeIn,
        thinkingTokens: safeThinking,
        hitRate: turnHitRate,
        deltaTokens,
        isBust: turnWasBust,
        bustCause: turnBustCause,
        bustReadState: turnBustReadState,
        triggerTool: triggerDisplayLabel
      });

      const hadCompactionOrShrink =
        compactionSincePrevUsage ||
        turnShrink.shrunk ||
        (hasSeenPlanner && prevCtxTokens > 0 && ctxTok < prevCtxTokens * BUST_DROP_RATIO);
      turnMeta.push({
        turnIndex: allTurns.length - 1,
        stepIndex: step.step_index ?? i,
        // A cross-turn cache match requires the actual model reported on every turn.
        rawModel: typeof step.model === "string" ? step.model.trim() : "",
        ctxTokens: ctxTok,
        cacheReadTokens: safeCache,
        cacheReadReported: turnUsage.cacheReadReported,
        isBust: turnWasBust,
        bustCause: turnBustCause,
        wasWarmHit: turnWasWarmHit,
        isSubagent: stepIsSubagent,
        subagentSincePrev: subagentSincePrevUsage,
        missingUsagePlannerSincePrev,
        compactionInSegment: hadCompactionOrShrink,
        mediaInSegment: mediaLoadedSincePrev,
        systemMsgInSegment: systemMsgSincePrev,
        bustEntry: turnBustEntry
      });

      if (turnShrink.shrunk) {
        seenReadSignatures.clear();
        const isCompactModelSwitch = Boolean(prevCompactModel && model && model !== prevCompactModel);
        const compactRetainedRatio = refPrevCompactCtx > 0 ? safeCache / refPrevCompactCtx : 1;
        const isCompactBust =
          isCacheReported && (compactRetainedRatio < BUST_DROP_RATIO || (refPrevCompactCtx >= 10000 && safeCache === 0));
        const compactKind =
          turnShrink.severe && isCompactBust && !isCompactModelSwitch ? "compaction_bust" : "context_shrink";
        latestCompactionEvent = buildCompactionEvent({
          kind: compactKind,
          step,
          index: i,
          prevCtxTokens: refPrevCompactCtx,
          currCtxTokens: ctxTok
        });
        if (countedExplicitCompactOnThisStep) {
          // Same-step explicit compaction + context shrink already counted above; keep compactionCount & episodeKey intact.
          pendingCompactEpisodeOpen = false;
          const preCtx = pendingCompactPreCtx > 0 ? pendingCompactPreCtx : refPrevCompactCtx;
          postCompactRetentionRatio = preCtx > 0 ? Number((ctxTok / preCtx).toFixed(4)) : null;
        } else if (pendingCompactEpisodeOpen) {
          // Cluster the immediate post-/compact shrink with its triggering episode (zero double count / double inject)
          pendingCompactEpisodeOpen = false;
          const preCtx = pendingCompactPreCtx > 0 ? pendingCompactPreCtx : refPrevCompactCtx;
          postCompactRetentionRatio = preCtx > 0 ? Number((ctxTok / preCtx).toFixed(4)) : null;
        } else {
          compactionCount += 1;
          compactionEpisodeKey = latestCompactionEvent.stamp || `ep:${compactionCount}`;
          episodeOpenedAtStepIndex = i;
          postCompactHasCompletedTurn = false;
          pendingCompactEpisodeOpen = false;
          pendingCompactPreCtx = refPrevCompactCtx > 0 ? refPrevCompactCtx : 0;
          postCompactRetentionRatio = pendingCompactPreCtx > 0 ? Number((ctxTok / pendingCompactPreCtx).toFixed(4)) : null;
          ctxResumeCalledAfterCompact = false;
          ctxResumeDeliveredAfterCompact = false;
        }
      } else if (pendingCompactEpisodeOpen && (!stepIsSubagent || !seenPrimaryCompactTurn)) {
        pendingCompactEpisodeOpen = false;
        postCompactRetentionRatio = pendingCompactPreCtx > 0 ? Number((ctxTok / pendingCompactPreCtx).toFixed(4)) : null;
      }

      if (compactionCount > 0 && turnCalledCtxResume) {
        ctxResumeCalledAfterCompact = true;
        if (turnDeliveredCtxResume) ctxResumeDeliveredAfterCompact = true;
      }

      if (!stepIsSubagent) {
        prevCompactPrimaryCtx = ctxTok;
        seenPrimaryCompactTurn = true;
      } else if (!seenPrimaryCompactTurn) {
        prevCompactSubCtx = ctxTok;
      }
      if (model && (!stepIsSubagent || !seenPrimaryCompactTurn)) {
        prevCompactModel = model;
      }

      prevCtxTokens = ctxTok;
      if (model) prevModel = model;
      if (tMs !== null) prevPlannerMs = tMs;
      hasSeenPlanner = true;
      mediaLoadedSincePrev = false;
      systemMsgSincePrev = false;
      subagentSincePrevUsage = false;
      missingUsagePlannerSincePrev = false;
      compactionSincePrevUsage = false;
    } else {
      if (turnMeta.length > 0) {
        missingUsagePlannerSincePrev = true;
        if (stepIsSubagent) subagentSincePrevUsage = true;
      }
      if (tMs !== null) {
        lastPlannerMs = tMs;
        if (!hasSeenPlanner) hasSeenPlanner = true;
      }
      if (compactionCount > 0 && turnCalledCtxResume) {
        ctxResumeCalledAfterCompact = true;
        if (turnDeliveredCtxResume) ctxResumeDeliveredAfterCompact = true;
      }
    }

    const hasStepToolCalls = Array.isArray(step.tool_calls) && step.tool_calls.length > 0;
    if (!stepIsSubagent && !isTurnAborted && !isExplicitCompactStep && !hasStepToolCalls) {
      primaryCompletedTurnCount += 1;
      if (compactionEpisodeKey && i > episodeOpenedAtStepIndex) {
        postCompactHasCompletedTurn = true;
      }
    }

    prevTurnTools = currTurnTools;
  }

  // Optional cross-turn observation (display-only; never alters primary causes, waste, or TTL calibration).
  // Enabled only on validated gemini-4-512k profile in v1; basic read-state breakdown applies to all backends.
  const isEligiblePriorMatchCold = (m) =>
    Boolean(
      m &&
      !m.isSubagent &&
      m.isBust &&
      m.cacheReadReported &&
      m.cacheReadTokens === 0 &&
      (m.bustCause === "prefix_drift" || m.bustCause === "ttl_idle_expiry")
    );
  const isPriorMatchSegmentClean = (m) =>
    Boolean(
      m &&
      !m.isSubagent &&
      !m.subagentSincePrev &&
      !m.missingUsagePlannerSincePrev &&
      !m.compactionInSegment &&
      !m.mediaInSegment &&
      !m.systemMsgInSegment
    );
  for (let idx = 0; idx < turnMeta.length; ) {
    if (!isEligiblePriorMatchCold(turnMeta[idx])) {
      idx += 1;
      continue;
    }
    let runEnd = idx;
    while (runEnd + 1 < turnMeta.length && isEligiblePriorMatchCold(turnMeta[runEnd + 1])) {
      runEnd += 1;
    }
    const runLen = runEnd - idx + 1;
    const refIdx = idx - 1;
    const recIdx = runEnd + 1;
    if (runLen >= 1 && runLen <= 2 && refIdx >= 0 && recIdx < turnMeta.length) {
      const ref = turnMeta[refIdx];
      const colds = runLen === 1 ? [turnMeta[idx]] : [turnMeta[idx], turnMeta[idx + 1]];
      const rec = turnMeta[recIdx];
      const refModel = ref.rawModel;
      const isEnabledProfile =
        Boolean(refModel) && PRIOR_CONTEXT_MATCH_ENABLED_PROFILES.has(resolveModelProfile(refModel).id);
      const refIsValid =
        !ref.isSubagent &&
        Boolean(ref.cacheReadReported) &&
        !(isTailTruncated && refIdx === 0 && ref.cacheReadTokens === 0);
      if (
        isEnabledProfile &&
        refIsValid &&
        colds.every((c) => isPriorMatchSegmentClean(c) && c.rawModel === refModel) &&
        isPriorMatchSegmentClean(rec) &&
        rec.rawModel === refModel &&
        rec.cacheReadReported &&
        rec.cacheReadTokens > 0 &&
        rec.wasWarmHit
      ) {
        const P = ref.ctxTokens;
        const R = rec.cacheReadTokens;
        if (
          (R === P || R === P + 1) &&
          colds.every((c) => R < c.ctxTokens - PRIOR_CONTEXT_MATCH_TAIL_SLACK)
        ) {
          const match = {
            referenceStepIndex: ref.stepIndex,
            recoveryStepIndex: rec.stepIndex
          };
          const firstCold = turnMeta[idx];
          allTurns[firstCold.turnIndex].priorContextMatch = match;
          if (firstCold.bustEntry) {
            firstCold.bustEntry.priorContextMatch = { ...match };
          }
        }
      }
    }
    idx = runEnd + 1;
  }

  // Resolve model-aware profile, per-conversation maxTokenLimit, empirical TTL, and API cost model
  const matchedProfile = resolveModelProfile(currentModel, { atMs: lastPlannerMs ?? nowMs });
  const currentModelKey = normalizeModelConfigKey(currentModel);
  const resolvedTranscriptMaxTokenLimit = currentModelKey
    ? (transcriptMaxTokenLimitByModel.get(currentModelKey) ?? null)
    : pendingTranscriptMaxTokenLimit;
  const resolvedTranscriptMaxOutputTokens = currentModelKey
    ? (transcriptMaxOutputTokensByModel.get(currentModelKey) ?? null)
    : pendingTranscriptMaxOutputTokens;
  let windowTokens;
  let windowSource;
  if (explicitWindowTokens !== null) {
    windowTokens = explicitWindowTokens;
    windowSource = "explicit";
  } else if (explicitMaxTokenLimit !== null) {
    windowTokens = explicitMaxTokenLimit;
    windowSource = "explicit";
  } else if (resolvedTranscriptMaxTokenLimit !== null) {
    windowTokens = resolvedTranscriptMaxTokenLimit;
    windowSource = "transcript";
  } else {
    windowTokens = matchedProfile.windowTokens;
    windowSource = "profile";
  }

  const activeProfileMaxWarmGap = maxWarmGapByProfile.get(matchedProfile.id) ?? null;
  const activeHas1hWrite = Boolean(seen1hWriteByProfile.get(matchedProfile.id));
  const ttlEstResult = estimateCalibratedTtl(matchedProfile, {
    explicitTtlSec,
    sessionMaxWarmGapSec: activeProfileMaxWarmGap,
    sessionHas1hWrite: activeHas1hWrite,
    sessionWarmSamples: warmObsByProfile.get(matchedProfile.id) || [],
    sessionColdSamples: coldObsByProfile.get(matchedProfile.id) || [],
    historyRecord: historicalTtlByProfile ? historicalTtlByProfile[matchedProfile.id] : null,
    nowMs,
    convId: optionConvId
  });
  const ttlSec = ttlEstResult.ttlSec;
  const ttlSource = ttlEstResult.ttlSource;
  const ttlCalibration = ttlEstResult.ttlCalibration;

  const ttlObservations = {};
  const observedProfileIds = new Set([
    ...warmObsByProfile.keys(),
    ...coldObsByProfile.keys(),
    ...seen1hWriteByProfile.keys()
  ]);
  for (const pid of observedProfileIds) {
    const w = warmObsByProfile.get(pid) || [];
    const c = coldObsByProfile.get(pid) || [];
    const s1h = Boolean(seen1hWriteByProfile.get(pid));
    if (w.length > 0 || c.length > 0 || s1h) {
      ttlObservations[pid] = {
        profileId: pid,
        warm: w.slice(-20),
        cold: c.slice(-20),
        seen1hWrite: s1h
      };
    }
  }

  const cacheDiscountRate = explicitDiscountRate ?? matchedProfile.cacheDiscountRate;
  const baseWriteMult = matchedProfile.cacheWriteMultiplier ?? DEFAULT_CACHE_WRITE_MULTIPLIER;
  const longWriteMult = matchedProfile.cacheWrite1hMultiplier ?? baseWriteMult;
  let cacheWriteMultiplier;
  if (explicitWriteMultiplier !== null) {
    cacheWriteMultiplier = explicitWriteMultiplier;
  } else if (cacheCreation1hTokensTotal > 0 && cacheCreationTokensTotal > 0) {
    const tokens1h = Math.min(cacheCreation1hTokensTotal, cacheCreationTokensTotal);
    const tokens5m = cacheCreationTokensTotal - tokens1h;
    cacheWriteMultiplier = Number(
      ((tokens5m * baseWriteMult + tokens1h * longWriteMult) / cacheCreationTokensTotal).toFixed(4)
    );
  } else if (ttlSec >= 3600) {
    cacheWriteMultiplier = longWriteMult;
  } else {
    cacheWriteMultiplier = baseWriteMult;
  }

  const inputPricePer1M = explicitInputPricePer1M ?? matchedProfile.inputPer1M ?? DEFAULT_INPUT_PRICE_PER_1M;
  const rawReservedOutput =
    explicitMaxOutputTokens ??
    resolvedTranscriptMaxOutputTokens ??
    (Number.isFinite(matchedProfile.reservedOutputTokens) && matchedProfile.reservedOutputTokens > 0
      ? matchedProfile.reservedOutputTokens
      : 0);
  const maxAllowedReserved = Math.max(0, Math.floor(windowTokens * 0.5) - 1);
  const effectiveReservedOutputTokens =
    Number.isFinite(rawReservedOutput) && rawReservedOutput > 0
      ? Math.min(Math.round(rawReservedOutput), maxAllowedReserved)
      : 0;
  const effectiveInputWindowTokens = Math.max(4096, windowTokens - effectiveReservedOutputTokens);

  const warnTokens = explicitWarnTokens ?? Math.round(effectiveInputWindowTokens * WARN_WINDOW_RATIO);
  const criticalTokens = explicitCriticalTokens ?? Math.round(effectiveInputWindowTokens * CRITICAL_WINDOW_RATIO);
  const coldCompactTokens = explicitColdCompactTokens ?? Math.round(effectiveInputWindowTokens * COLD_COMPACT_WINDOW_RATIO);
  const delayHotMinTokens = explicitDelayHotTokens ?? Math.round(effectiveInputWindowTokens * DELAY_HOT_WINDOW_RATIO);
  const contextUtilization =
    effectiveInputWindowTokens > 0
      ? Number((currentContextTokens / effectiveInputWindowTokens).toFixed(4))
      : 0;

  const matchedMinCacheable = matchedProfile.minCacheableTokens ?? MIN_CACHEABLE_CONTEXT_TOKENS;
  const modelProfile = {
    id: matchedProfile.id,
    windowTokens,
    reservedOutputTokens: effectiveReservedOutputTokens,
    effectiveInputWindowTokens,
    windowSource,
    defaultTtlSec: matchedProfile.ttlSec,
    cacheDiscountRate,
    inputPer1M: inputPricePer1M,
    minCacheableTokens: matchedMinCacheable,
    minTurnDeltaForFullCache: matchedProfile.minTurnDeltaForFullCache ?? 0,
    cacheWriteMultiplier: baseWriteMult,
    cacheWrite1hMultiplier: longWriteMult
  };

  const totalInputAll = cachedTokensTotal + uncachedInputTokensTotal + cacheCreationTokensTotal;
  const reportedInputTokensTotal = Math.max(0, totalInputAll - unreportedCacheInputTokensTotal);
  const weightedHitRate = reportedInputTokensTotal > 0 ? cachedTokensTotal / reportedInputTokensTotal : 0;
  const avgTurnHitRate = hitRateCount > 0 ? hitRateSum / hitRateCount : 0;
  const bustCount = Object.values(bustsByCause).reduce((a, b) => a + b, 0);

  const idleSeconds =
    lastPlannerMs !== null ? Math.max(0, Math.round((nowMs - lastPlannerMs) / 1000)) : null;
  const ttlRemainingSec =
    idleSeconds !== null ? Math.max(0, ttlSec - idleSeconds) : null;

  let ttlStatus = "cold";
  if (!awaitingPostCompactPlanner && currentContextTokens >= matchedMinCacheable && idleSeconds !== null) {
    if (idleSeconds >= ttlSec) ttlStatus = "expired";
    else if (ttlRemainingSec <= 60) ttlStatus = "expiring";
    else ttlStatus = "warm";
  }

  let watermark = "ok";
  if (currentContextTokens >= criticalTokens) watermark = "critical";
  else if (currentContextTokens >= warnTokens) watermark = "warn";

  // Sum USD costs per-turn using each turn's active model profile (prevents 10x-50x skew across model_switch)
  let actualUsdRaw = 0;
  let baselineUncachedUsdRaw = 0;
  let reportedActualUsdRaw = 0;
  let reportedBaselineUncachedUsdRaw = 0;
  let wastedUsdRaw = 0;
  for (const item of turnBillingItems) {
    const p = item.profile;
    const tDiscount = explicitDiscountRate ?? p.cacheDiscountRate;
    const tBaseWrite = p.cacheWriteMultiplier ?? DEFAULT_CACHE_WRITE_MULTIPLIER;
    const tLongWrite = p.cacheWrite1hMultiplier ?? tBaseWrite;
    const pMaxGap = maxWarmGapByProfile.get(p.id) ?? null;
    const pHas1h = Boolean(seen1hWriteByProfile.get(p.id));
    const pCal = estimateCalibratedTtl(p, {
      explicitTtlSec,
      sessionMaxWarmGapSec: pMaxGap,
      sessionHas1hWrite: pHas1h,
      sessionWarmSamples: warmObsByProfile.get(p.id) || [],
      sessionColdSamples: coldObsByProfile.get(p.id) || [],
      historyRecord: historicalTtlByProfile ? historicalTtlByProfile[p.id] : null,
      nowMs,
      convId: optionConvId
    });
    const pTtlSec = pCal.ttlSec;
    let tWriteMult;
    if (explicitWriteMultiplier !== null) {
      tWriteMult = explicitWriteMultiplier;
    } else if (item.safeCacheCreate1h > 0 && item.safeCacheCreate > 0) {
      const c1h = Math.min(item.safeCacheCreate1h, item.safeCacheCreate);
      const c5m = item.safeCacheCreate - c1h;
      tWriteMult = (c5m * tBaseWrite + c1h * tLongWrite) / item.safeCacheCreate;
    } else if (pTtlSec >= 3600) {
      tWriteMult = tLongWrite;
    } else {
      tWriteMult = tBaseWrite;
    }
    const tPricePerToken = (explicitInputPricePer1M ?? p.inputPer1M ?? DEFAULT_INPUT_PRICE_PER_1M) / 1e6;
    const tAll = item.safeIn + item.safeCache + item.safeCacheCreate;
    const tEquiv = item.safeIn + (1 - tDiscount) * item.safeCache + tWriteMult * item.safeCacheCreate;
    actualUsdRaw += tEquiv * tPricePerToken;
    baselineUncachedUsdRaw += tAll * tPricePerToken;
    if (item.cacheReadReported !== false) {
      reportedActualUsdRaw += tEquiv * tPricePerToken;
      reportedBaselineUncachedUsdRaw += tAll * tPricePerToken;
    }
    if (item.turnWastedTokens > 0) {
      const tUncachedWaste = Math.max(0, item.turnWastedTokens - item.turnWastedRewritten);
      wastedUsdRaw +=
        (tUncachedWaste * tDiscount + item.turnWastedRewritten * (tWriteMult - (1 - tDiscount))) * tPricePerToken;
    }
  }

  const estimatedCostSavingsPct =
    reportedBaselineUncachedUsdRaw > 0
      ? Number((((reportedBaselineUncachedUsdRaw - reportedActualUsdRaw) / reportedBaselineUncachedUsdRaw) * 100).toFixed(1))
      : unreportedCacheTurns > 0 && reportedCacheTurns === 0
        ? 0
        : estimateCostSavingsPct(
            cachedTokensTotal,
            Math.max(0, uncachedInputTokensTotal - unreportedCacheInputTokensTotal),
            cacheDiscountRate,
            Math.max(0, cacheCreationTokensTotal - unreportedCacheCreationTokensTotal),
            cacheWriteMultiplier
          );

  const estimatedInputCostUsd = roundUsd(actualUsdRaw);
  const estimatedSavedUsd = roundUsd(reportedBaselineUncachedUsdRaw - reportedActualUsdRaw);
  const estimatedWastedUsd = roundUsd(wastedUsdRaw);

  // Evaluate doom-loop / oscillation watch from trailing tool window
  const windowSize = recentCallWindow.length;
  const fpCounts = new Map();
  const fpLabel = new Map();
  for (const item of recentCallWindow) {
    fpCounts.set(item.fingerprint, (fpCounts.get(item.fingerprint) || 0) + 1);
    if (!fpLabel.has(item.fingerprint)) fpLabel.set(item.fingerprint, item.label);
  }
  let maxRepeatCount = 0;
  let topRepeatedCall = null;
  for (const [fp, cnt] of fpCounts.entries()) {
    if (cnt > maxRepeatCount) {
      maxRepeatCount = cnt;
      topRepeatedCall = fpLabel.get(fp) || null;
    }
  }
  const repeatRate = windowSize > 0 ? Number(((windowSize - fpCounts.size) / windowSize).toFixed(4)) : 0;
  const repeatCritical = maxRepeatCount >= 4 || (windowSize >= 6 && repeatRate >= 0.5 && maxRepeatCount >= 3);
  const repeatWarn = !repeatCritical && maxRepeatCount >= 3;
  let editFailOscillations = 0;
  for (const st of fileOscState.values()) {
    if (st.oscCount > editFailOscillations) editFailOscillations = st.oscCount;
  }
  const oscCritical = editFailOscillations >= 3;
  const oscWarn = !oscCritical && editFailOscillations >= 2;
  const hasRepeat = repeatCritical || repeatWarn;
  const hasOsc = oscCritical || oscWarn;
  const loopStatus = repeatCritical || oscCritical ? "critical" : repeatWarn || oscWarn ? "warn" : "ok";
  const loopReason =
    hasRepeat && hasOsc
      ? "repeat_and_oscillation"
      : hasOsc
        ? "edit_fail_oscillation"
        : hasRepeat
          ? "repeat_loop"
          : null;
  const oscillatingFiles = Array.from(fileOscState.values())
    .filter((st) => st.oscCount >= 2)
    .sort((a, b) => b.oscCount - a.oscCount || b.failCycles - a.failCycles)
    .slice(0, 3)
    .map((st) => st.label);

  const loopWatch = {
    status: loopStatus,
    windowSize,
    repeatRate,
    maxRepeatCount,
    topRepeatedCall: maxRepeatCount >= 2 ? topRepeatedCall : null,
    editFailOscillations,
    oscillatingFiles,
    reason: loopReason
  };

  let sessionTotalUsdRaw = 0;
  let sessionThinkingUsdRaw = 0;
  for (const sc of stepCostItems) {
    const stepCost = computeStepCostUsd(sc.usage, sc.model || currentModel || modelProfile.id, sc.atMs);
    sessionTotalUsdRaw += stepCost.totalUsd;
    sessionThinkingUsdRaw += stepCost.thinkingUsd;
  }
  const thinkingCostSharePct =
    sessionTotalUsdRaw > 0
      ? Number(
          Math.min(100, Math.max(0, (sessionThinkingUsdRaw / sessionTotalUsdRaw) * 100)).toFixed(1)
        )
      : 0;
  const highReasoning = isHighReasoningModel(currentModel || modelProfile.id || "");
  const { cacheTemperature, compactAdvice } = computeCacheWarmth({
    currentContextTokens,
    idleSeconds,
    ttlSec,
    weightedHitRate,
    warnTokens,
    criticalTokens,
    coldCompactTokens,
    delayHotMinTokens,
    minCacheableTokens: matchedMinCacheable,
    compactionCount,
    postCompactRetentionRatio,
    loopCritical: loopWatch.status === "critical",
    highReasoning,
    thinkingCostSharePct,
    effectiveInputWindowTokens,
    highReasoningSoftCompactRatio: explicitHighReasoningSoftCompactRatio
  });

  const stripInternalCheckFields = (rec) => {
    if (!rec || typeof rec !== "object") return null;
    const { _identity, _batchIdentities, _userTurnIdx, _completedTurnsAtRecord, ...clean } = rec;
    return clean;
  };
  const isAgedZombieFailure = (rec) => {
    if (!rec || rec.outcome !== "fail") return false;
    const isAdhocCheck =
      rec.kind !== "build" && !rec.missingDetails && !isRealVerifyCommand(rec.command || "");
    if (!isAdhocCheck) return false;
    if (latestBroadPassSeq > (rec.seq || 0)) {
      return true;
    }
    const turnsElapsed = primaryUserTurnIdx - (rec._userTurnIdx ?? 0);
    const completedElapsed = primaryCompletedTurnCount - (rec._completedTurnsAtRecord ?? 0);
    return turnsElapsed >= 2 && completedElapsed >= 2;
  };
  const unresolvedFailures = Array.from(checkSlots.values())
    .filter((r) => r && r.outcome === "fail" && !isAgedZombieFailure(r))
    .sort((a, b) => (b.seq || 0) - (a.seq || 0))
    .map((r) => stripInternalCheckFields(r));
  const latestRealFailure = unresolvedFailures[0] || null;
  const checksByKind = {};
  for (const rec of checkSlots.values()) {
    if (!rec || isAgedZombieFailure(rec)) continue;
    const k = rec.kind || "check";
    const cur = checksByKind[k];
    if (!cur) {
      checksByKind[k] = stripInternalCheckFields(rec);
    } else if (rec.outcome === "fail" && cur.outcome !== "fail") {
      checksByKind[k] = stripInternalCheckFields(rec);
    } else if (rec.outcome === cur.outcome && (rec.seq || 0) > (cur.seq || 0)) {
      checksByKind[k] = stripInternalCheckFields(rec);
    }
  }
  const effectiveLatestCheck =
    latestCheck && isAgedZombieFailure(latestCheck) ? null : stripInternalCheckFields(latestCheck);
  const checkStatus = {
    latestCheck: effectiveLatestCheck,
    latestRealFailure: latestRealFailure ? { ...latestRealFailure } : null,
    unresolvedFailures,
    checksByKind,
    history: checkHistory.map((h) => stripInternalCheckFields(h)).filter(Boolean),
    hasConfirmedResult: Boolean(effectiveLatestCheck)
  };
  const hasActiveCheckIssue = Boolean(
    checkStatus.latestCheck?.outcome === "timeout" ||
      checkStatus.latestCheck?.outcome === "fail" ||
      checkStatus.unresolvedFailures.length > 0 ||
      editFailOscillations >= 2
  );
  const effectiveCompactAdvice =
    compactAdvice === "delay_hot_cache" && hasActiveCheckIssue ? "none" : compactAdvice;

  const recentTurns = allTurns.slice(-15);
  const topContextDeltas = deltaAttributions
    .sort((a, b) => b.deltaTokens - a.deltaTokens || a.stepIndex - b.stepIndex)
    .slice(0, 3);
  const contextComposition = finalizeContextComposition(compRaw);
  const subagentBreakdown = finalizeSubagentBreakdown(subRaw, contextComposition.totalEstTokens);

  return {
    turnsWithUsage,
    reportedCacheTurns,
    unreportedCacheTurns,
    unreportedCacheInputTokensTotal,
    unreportedCacheCreationTokensTotal,
    reportedInputTokensTotal,
    duplicateStepCount,
    inToolLoop,
    warmTurns,
    cacheableTurns: hitRateCount,
    cachedTokensTotal,
    uncachedInputTokensTotal,
    cacheCreationTokensTotal,
    outputTokensTotal,
    thinkingTokensTotal,
    weightedHitRate: Number(weightedHitRate.toFixed(4)),
    avgTurnHitRate: Number(avgTurnHitRate.toFixed(4)),
    currentContextTokens,
    peakContextTokens,
    watermark,
    warnTokens,
    criticalTokens,
    coldCompactTokens,
    delayHotMinTokens,
    contextUtilization,
    windowSource,
    modelProfile,
    cacheDiscountRate,
    cacheWriteMultiplier,
    inputPricePer1M,
    currentModel: currentModel || null,
    lastPlannerAt: lastPlannerMs ? new Date(lastPlannerMs).toISOString() : null,
    idleSeconds,
    cacheTtlSec: ttlSec,
    ttlSource,
    ttlCalibration,
    ttlObservations,
    maxWarmHitGapSec,
    ttlRemainingSec,
    ttlStatus,
    cacheTemperature,
    compactAdvice: effectiveCompactAdvice,
    estimatedCostSavingsPct,
    estimatedInputCostUsd,
    estimatedSavedUsd,
    estimatedWastedUsd,
    bustCount,
    hostIdleWakeups,
    bustsByCause,
    driftBreakdown,
    shortGapColdSummary: (() => {
      shortGapColdSummary.recentQualifyingCount = eligibleWindow.filter((e) => e.qualifying).length;
      const fresh =
        shortGapColdSummary.lastQualifyingAtMs !== null &&
        nowMs - shortGapColdSummary.lastQualifyingAtMs <= SHORT_GAP_RECENT_MS;
      shortGapColdSummary.recentChurn = Boolean(
        fresh &&
          shortGapColdSummary.recentQualifyingCount >= 2 &&
          shortGapColdSummary.hotReleaseStreak < 2
      );
      shortGapColdSummary.attribution =
        shortGapColdSummary.count === 0
          ? "none"
          : shortGapColdSummary.shortGapHotCount >= 1 && shortGapColdSummary.under60sCount >= 1
            ? "server_cliff_likely"
            : "unknown";
      return shortGapColdSummary;
    })(),
    wastedTokensTotal,
    totalMediaCount,
    multimodalHighCtxTurns,
    duplicateReadCount,
    loopWatch,
    checkStatus,
    contextComposition,
    subagentBreakdown,
    recentTurns,
    topContextDeltas,
    recentBusts: recentBusts.slice(-10),
    latestCompactionEvent,
    compactionCount,
    compactionEpisodeKey,
    compactionEpisodeStale: Boolean(compactionEpisodeKey && postCompactHasCompletedTurn),
    postCompactRetentionRatio,
    thinkingCostSharePct,
    ctxResumeCalledAfterCompact,
    ctxResumeDeliveredAfterCompact
  };
}

/** Aggregate KV-cache diagnostics across multiple transcript step arrays */
export function analyzeMultipleSessionsCache(sessions, options = {}) {
  const hostIdleWakeups = emptyHostIdleWakeups();
  const bustsByCause = {
    ttl_idle_expiry: 0,
    model_switch: 0,
    compaction_or_truncation: 0,
    system_injection: 0,
    multimodal_media: 0,
    prefix_drift: 0
  };
  const driftBreakdown = createEmptyDriftBreakdown();
  const shortGapColdSummary = createEmptyShortGapColdSummary();
  let anyShortGapServerCliff = false;
  let anyShortGapUnknown = false;
  let sessionCount = 0;
  let turnsWithUsage = 0;
  let reportedCacheTurns = 0;
  let unreportedCacheTurns = 0;
  let unreportedCacheInputTokensTotal = 0;
  let unreportedCacheCreationTokensTotal = 0;
  let duplicateStepCount = 0;
  let warmTurns = 0;
  let cachedTokensTotal = 0;
  let uncachedInputTokensTotal = 0;
  let cacheCreationTokensTotal = 0;
  let outputTokensTotal = 0;
  let thinkingTokensTotal = 0;
  let wastedTokensTotal = 0;
  let estimatedInputCostUsdSum = 0;
  let estimatedSavedUsdSum = 0;
  let estimatedWastedUsdSum = 0;
  let peakContextTokens = 0;
  let duplicateReadCount = 0;
  let multimodalHighCtxTurns = 0;
  let hitRateWeightedSum = 0;
  let hitRateTurnWeight = 0;
  let discountWeightedSum = 0;
  let discountTokenWeight = 0;
  let writeMultWeightedByCreateSum = 0;
  let writeMultCreateWeight = 0;
  let writeMultWeightedByAllSum = 0;
  let writeMultAllWeight = 0;
  let loopAlertSessions = 0;
  let maxEditFailOscillations = 0;
  let maxWarmHitGapSec = null;
  let anyEmpiricalTtl = false;
  let anyTranscriptWindow = false;
  const allRecentBusts = [];
  const allRecentTurns = [];
  const allTopDeltas = [];
  const aggCompRaw = createRawCompositionBuckets();
  const aggSubRaw = createRawSubagentCounters();

  for (const rawSess of sessions || []) {
    const steps = Array.isArray(rawSess) ? rawSess : Array.isArray(rawSess?.steps) ? rawSess.steps : null;
    if (!steps || steps.length === 0) continue;
    const res = analyzeTranscriptCache(steps, options);
    for (const key of ["count", "coldMissCount", "estimatedInputTokens", "estimatedCostUsd"]) {
      hostIdleWakeups[key] += res.hostIdleWakeups[key];
    }
    const latestAt = res.hostIdleWakeups.latestAt;
    if (latestAt && (!hostIdleWakeups.latestAt || Date.parse(latestAt) > Date.parse(hostIdleWakeups.latestAt))) {
      hostIdleWakeups.latestAt = latestAt;
    }
    if (res.contextComposition) {
      for (const key of COMPOSITION_KEYS) {
        const b = res.contextComposition[key];
        if (!b) continue;
        aggCompRaw[key].bytes += b.bytes || 0;
        aggCompRaw[key].estTokens += b.estTokens || 0;
        if (key === "media") {
          aggCompRaw.media.mediaCount += b.mediaCount || 0;
        }
      }
    }
    if (res.subagentBreakdown) {
      aggSubRaw.primaryTurns += res.subagentBreakdown.primaryTurns || 0;
      aggSubRaw.subagentTurns += res.subagentBreakdown.subagentTurns || 0;
      aggSubRaw.primaryToolCalls += res.subagentBreakdown.primaryToolCalls || 0;
      aggSubRaw.subagentToolCalls += res.subagentBreakdown.subagentToolCalls || 0;
      aggSubRaw.subagentDelegations += res.subagentBreakdown.subagentDelegations || 0;
      aggSubRaw.subagentResultBytes += res.subagentBreakdown.subagentResultBytes || 0;
      aggSubRaw.subagentResultEstTokens += res.subagentBreakdown.subagentResultEstTokens || 0;
      aggSubRaw.subagentTrafficEstTokens +=
        res.subagentBreakdown.subagentTrafficEstTokens ?? res.subagentBreakdown.subagentResultEstTokens ?? 0;
    }
    if (res.turnsWithUsage === 0) continue;
    sessionCount += 1;
    turnsWithUsage += res.turnsWithUsage;
    reportedCacheTurns += Number.isFinite(res.reportedCacheTurns) ? res.reportedCacheTurns : res.turnsWithUsage;
    unreportedCacheTurns += res.unreportedCacheTurns || 0;
    unreportedCacheInputTokensTotal += res.unreportedCacheInputTokensTotal || 0;
    unreportedCacheCreationTokensTotal += res.unreportedCacheCreationTokensTotal || 0;
    duplicateStepCount += res.duplicateStepCount || 0;
    warmTurns += res.warmTurns;
    cachedTokensTotal += res.cachedTokensTotal;
    uncachedInputTokensTotal += res.uncachedInputTokensTotal;
    cacheCreationTokensTotal += res.cacheCreationTokensTotal || 0;
    outputTokensTotal += res.outputTokensTotal;
    thinkingTokensTotal += res.thinkingTokensTotal || 0;
    wastedTokensTotal += res.wastedTokensTotal;
    estimatedInputCostUsdSum += res.estimatedInputCostUsd || 0;
    estimatedSavedUsdSum += res.estimatedSavedUsd || 0;
    estimatedWastedUsdSum += res.estimatedWastedUsd || 0;
    if (res.peakContextTokens > peakContextTokens) peakContextTokens = res.peakContextTokens;
    duplicateReadCount += res.duplicateReadCount;
    multimodalHighCtxTurns += res.multimodalHighCtxTurns;
    const hitWeight = Number.isFinite(res.cacheableTurns) ? res.cacheableTurns : res.turnsWithUsage;
    if (hitWeight > 0) {
      hitRateWeightedSum += res.avgTurnHitRate * hitWeight;
      hitRateTurnWeight += hitWeight;
    }
    const sessTokens =
      res.cachedTokensTotal + res.uncachedInputTokensTotal + (res.cacheCreationTokensTotal || 0);
    const sessReportedTokens = Number.isFinite(res.reportedInputTokensTotal)
      ? res.reportedInputTokensTotal
      : Math.max(0, sessTokens - (res.unreportedCacheInputTokensTotal || 0));
    if (sessReportedTokens > 0) {
      discountWeightedSum += (res.cacheDiscountRate ?? DEFAULT_CACHE_DISCOUNT_RATE) * sessReportedTokens;
      discountTokenWeight += sessReportedTokens;
    }
    const sessWriteMult = res.cacheWriteMultiplier ?? DEFAULT_CACHE_WRITE_MULTIPLIER;
    const sessReportedCreate = Math.max(
      0,
      (res.cacheCreationTokensTotal || 0) - (res.unreportedCacheCreationTokensTotal || 0)
    );
    if (sessReportedCreate > 0) {
      writeMultWeightedByCreateSum += sessWriteMult * sessReportedCreate;
      writeMultCreateWeight += sessReportedCreate;
    }
    if (sessReportedTokens > 0) {
      writeMultWeightedByAllSum += sessWriteMult * sessReportedTokens;
      writeMultAllWeight += sessReportedTokens;
    }
    if (res.ttlSource === "empirical") anyEmpiricalTtl = true;
    if (res.windowSource === "transcript") anyTranscriptWindow = true;
    if (res.maxWarmHitGapSec !== null && res.maxWarmHitGapSec !== undefined) {
      maxWarmHitGapSec =
        maxWarmHitGapSec === null ? res.maxWarmHitGapSec : Math.max(maxWarmHitGapSec, res.maxWarmHitGapSec);
    }
    if (res.loopWatch && res.loopWatch.status !== "ok") {
      loopAlertSessions += 1;
    }
    if ((res.loopWatch?.editFailOscillations || 0) > maxEditFailOscillations) {
      maxEditFailOscillations = res.loopWatch.editFailOscillations;
    }
    for (const k of Object.keys(bustsByCause)) {
      bustsByCause[k] += res.bustsByCause[k] || 0;
    }
    if (res.driftBreakdown) {
      driftBreakdown.zeroRead += res.driftBreakdown.zeroRead || 0;
      driftBreakdown.partialRead += res.driftBreakdown.partialRead || 0;
      driftBreakdown.unreportedRead += res.driftBreakdown.unreportedRead || 0;
    }
    if (res.shortGapColdSummary) {
      const sg = res.shortGapColdSummary;
      shortGapColdSummary.count += sg.count || 0;
      shortGapColdSummary.under60sCount += sg.under60sCount || 0;
      shortGapColdSummary.shortGapHotCount += sg.shortGapHotCount || 0;
      shortGapColdSummary.recentQualifyingCount += sg.recentQualifyingCount || 0;
      if (sg.minGapSec !== null && sg.minGapSec !== undefined) {
        shortGapColdSummary.minGapSec =
          shortGapColdSummary.minGapSec === null
            ? sg.minGapSec
            : Math.min(shortGapColdSummary.minGapSec, sg.minGapSec);
      }
      if (sg.maxGapSec !== null && sg.maxGapSec !== undefined) {
        shortGapColdSummary.maxGapSec =
          shortGapColdSummary.maxGapSec === null
            ? sg.maxGapSec
            : Math.max(shortGapColdSummary.maxGapSec, sg.maxGapSec);
      }
      if (sg.lastQualifyingAtMs !== null && sg.lastQualifyingAtMs !== undefined) {
        shortGapColdSummary.lastQualifyingAtMs =
          shortGapColdSummary.lastQualifyingAtMs === null
            ? sg.lastQualifyingAtMs
            : Math.max(shortGapColdSummary.lastQualifyingAtMs, sg.lastQualifyingAtMs);
      }
      if (sg.recentChurn) {
        shortGapColdSummary.recentChurn = true;
      }
      if (sg.attribution === "server_cliff_likely") {
        anyShortGapServerCliff = true;
      } else if (sg.attribution === "unknown") {
        anyShortGapUnknown = true;
      }
    }
    for (const b of res.recentBusts) {
      allRecentBusts.push({ item: b, ts: parseTimeMs(b?.at), ord: allRecentBusts.length });
    }
    for (const t of res.recentTurns || []) {
      allRecentTurns.push({ item: t, ts: parseTimeMs(t?.at), ord: allRecentTurns.length });
    }
    for (const d of res.topContextDeltas || []) {
      allTopDeltas.push(d);
    }
  }

  const sortChronologically = (entries) => {
    const hasAnyTs = entries.some((e) => e.ts !== null);
    if (!hasAnyTs) return entries.map((e) => e.item);
    return entries
      .slice()
      .sort((a, b) => {
        if (a.ts !== null && b.ts !== null && a.ts !== b.ts) return a.ts - b.ts;
        if (a.ts !== null && b.ts === null) return 1;
        if (a.ts === null && b.ts !== null) return -1;
        return a.ord - b.ord;
      })
      .map((e) => e.item);
  };

  const totalInputAll = cachedTokensTotal + uncachedInputTokensTotal + cacheCreationTokensTotal;
  const reportedInputTokensTotal = Math.max(0, totalInputAll - unreportedCacheInputTokensTotal);
  const bustCount = Object.values(bustsByCause).reduce((a, b) => a + b, 0);
  const effectiveDiscountRate =
    discountTokenWeight > 0 ? Number((discountWeightedSum / discountTokenWeight).toFixed(4)) : DEFAULT_CACHE_DISCOUNT_RATE;
  const effectiveWriteMultiplier =
    writeMultCreateWeight > 0
      ? Number((writeMultWeightedByCreateSum / writeMultCreateWeight).toFixed(4))
      : writeMultAllWeight > 0
        ? Number((writeMultWeightedByAllSum / writeMultAllWeight).toFixed(4))
        : DEFAULT_CACHE_WRITE_MULTIPLIER;
  const reportedCacheCreationTokensTotal = Math.max(
    0,
    cacheCreationTokensTotal - unreportedCacheCreationTokensTotal
  );
  const unreportedUncachedInputTokensTotal = Math.max(
    0,
    unreportedCacheInputTokensTotal - unreportedCacheCreationTokensTotal
  );
  const reportedUncachedInputTokensTotal = Math.max(
    0,
    uncachedInputTokensTotal - unreportedUncachedInputTokensTotal
  );
  const estimatedCostSavingsPct =
    reportedInputTokensTotal > 0
      ? estimateCostSavingsPct(
          cachedTokensTotal,
          reportedUncachedInputTokensTotal,
          effectiveDiscountRate,
          reportedCacheCreationTokensTotal,
          effectiveWriteMultiplier
        )
      : 0;
  const hasExplicitWindow =
    (Number.isFinite(options.windowTokens) && options.windowTokens > 0) ||
    parsePositiveTokenLimit(options.maxTokenLimit) !== null;
  const hasExplicitTtl = Number.isFinite(options.ttlSec) && options.ttlSec > 0;
  const windowSource = hasExplicitWindow ? "explicit" : anyTranscriptWindow ? "transcript" : "profile";
  const ttlSource = hasExplicitTtl ? "explicit" : anyEmpiricalTtl ? "empirical" : "profile";
  const topContextDeltas = allTopDeltas
    .sort((a, b) => b.deltaTokens - a.deltaTokens || a.stepIndex - b.stepIndex)
    .slice(0, 3);
  const sortedTurns = sortChronologically(allRecentTurns);
  const sortedBusts = sortChronologically(allRecentBusts);
  const contextComposition = finalizeContextComposition(aggCompRaw);
  const subagentBreakdown = finalizeSubagentBreakdown(aggSubRaw, contextComposition.totalEstTokens);

  shortGapColdSummary.attribution = anyShortGapServerCliff
    ? "server_cliff_likely"
    : anyShortGapUnknown
      ? "unknown"
      : "none";

  return {
    sessions: sessionCount,
    turnsWithUsage,
    reportedCacheTurns,
    unreportedCacheTurns,
    unreportedCacheInputTokensTotal,
    reportedInputTokensTotal,
    duplicateStepCount,
    warmTurns,
    cachedTokensTotal,
    uncachedInputTokensTotal,
    cacheCreationTokensTotal,
    outputTokensTotal,
    thinkingTokensTotal,
    weightedHitRate: reportedInputTokensTotal > 0 ? Number((cachedTokensTotal / reportedInputTokensTotal).toFixed(4)) : 0,
    avgTurnHitRate: hitRateTurnWeight > 0 ? Number((hitRateWeightedSum / hitRateTurnWeight).toFixed(4)) : 0,
    cacheDiscountRate: effectiveDiscountRate,
    cacheWriteMultiplier: effectiveWriteMultiplier,
    estimatedCostSavingsPct,
    estimatedInputCostUsd: roundUsd(estimatedInputCostUsdSum),
    estimatedSavedUsd: roundUsd(estimatedSavedUsdSum),
    estimatedWastedUsd: roundUsd(estimatedWastedUsdSum),
    windowSource,
    ttlSource,
    maxWarmHitGapSec,
    peakContextTokens,
    bustCount,
    hostIdleWakeups,
    bustsByCause,
    driftBreakdown,
    shortGapColdSummary,
    wastedTokensTotal,
    multimodalHighCtxTurns,
    duplicateReadCount,
    loopAlertSessions,
    maxEditFailOscillations,
    contextComposition,
    subagentBreakdown,
    recentTurns: sortedTurns.slice(-15),
    topContextDeltas,
    recentBusts: sortedBusts.slice(-15)
  };
}

/** Render a pure 7-bit ASCII hit-rate trend strip for the most recent turns */
export function renderHitRateAsciiTrend(recentTurns = []) {
  if (!Array.isArray(recentTurns) || recentTurns.length === 0) {
    return null;
  }
  const chars = [];
  let minRate = Infinity;
  let lastReportedRate = null;
  let bustCount = 0;
  let hasUnreported = false;
  for (const t of recentTurns) {
    if (t?.cacheReadReported === false || t?.hitRate === null) {
      hasUnreported = true;
      chars.push("?");
      continue;
    }
    const rate = Math.max(0, Math.min(1, Number(t?.hitRate || 0)));
    if (rate < minRate) minRate = rate;
    lastReportedRate = rate;
    if (t?.isBust) {
      bustCount += 1;
      chars.push("!");
    } else if (rate >= 0.90) {
      chars.push("#");
    } else if (rate >= 0.75) {
      chars.push("*");
    } else if (rate >= 0.50) {
      chars.push("=");
    } else if (rate >= 0.20) {
      chars.push("-");
    } else {
      chars.push(".");
    }
  }
  const lastStr = lastReportedRate !== null ? `${(lastReportedRate * 100).toFixed(1)}%` : "N/A";
  const minStr = Number.isFinite(minRate) ? `${(minRate * 100).toFixed(1)}%` : "N/A";
  const strip = `[${chars.join("")}]`;
  return {
    strip,
    line: `Trend (last ${recentTurns.length} turns): ${strip} (last: ${lastStr}, min: ${minStr}, busts: ${bustCount})`,
    legend: hasUnreported
      ? "Legend: # >=90% | * 75-89% | = 50-74% | - 20-49% | . <20% | ! cache bust | ? unreported"
      : "Legend: # >=90% | * 75-89% | = 50-74% | - 20-49% | . <20% | ! cache bust"
  };
}

function formatUsdReport(val) {
  const n = Number(val || 0);
  if (!Number.isFinite(n) || n === 0) return "$0.00";
  const abs = Math.abs(n);
  const sign = n < 0 ? "-" : "";
  if (abs < 0.01) return `${sign}$${abs.toFixed(4)}`;
  return `${sign}$${abs.toFixed(2)}`;
}

/** Render a concise Markdown table + ASCII trend strip + Top-3 context growth attribution */
export function formatCacheDiagMarkdown(diag, options = {}) {
  const pct = (r) => `${(Number(r || 0) * 100).toFixed(1)}%`;
  const discountRate =
    Number.isFinite(diag.cacheDiscountRate) && diag.cacheDiscountRate > 0 && diag.cacheDiscountRate <= 1
      ? diag.cacheDiscountRate
      : DEFAULT_CACHE_DISCOUNT_RATE;
  const discountPct = Math.round(discountRate * 100);
  const writeMult =
    Number.isFinite(diag.cacheWriteMultiplier) && diag.cacheWriteMultiplier >= 1
      ? diag.cacheWriteMultiplier
      : DEFAULT_CACHE_WRITE_MULTIPLIER;
  const unreportedTurns = Number.isFinite(Number(diag.unreportedCacheTurns))
    ? Math.max(0, Math.floor(Number(diag.unreportedCacheTurns)))
    : 0;
  const unreportedTokens = Number.isFinite(Number(diag.unreportedCacheInputTokensTotal))
    ? Math.max(0, Math.floor(Number(diag.unreportedCacheInputTokensTotal)))
    : 0;
  const unreportedCreateTokens = Number.isFinite(Number(diag.unreportedCacheCreationTokensTotal))
    ? Math.max(0, Math.floor(Number(diag.unreportedCacheCreationTokensTotal)))
    : 0;
  const reportedTurns = Number.isFinite(Number(diag.reportedCacheTurns))
    ? Math.max(0, Math.floor(Number(diag.reportedCacheTurns)))
    : Math.max(0, (Number(diag.turnsWithUsage) || 0) - unreportedTurns);
  const allUnreported = unreportedTurns > 0 && reportedTurns === 0;
  const savingsPct =
    diag.estimatedCostSavingsPct !== undefined
      ? Number(diag.estimatedCostSavingsPct || 0)
      : allUnreported
        ? 0
        : estimateCostSavingsPct(
            diag.cachedTokensTotal || 0,
            Math.max(0, (diag.uncachedInputTokensTotal || 0) - unreportedTokens),
            discountRate,
            Math.max(0, (diag.cacheCreationTokensTotal || 0) - unreportedCreateTokens),
            writeMult
          );
  const savingsDetail =
    diag.estimatedSavedUsd !== undefined
      ? `${savingsPct.toFixed(1)}% (${formatUsdReport(diag.estimatedSavedUsd)} ${diag.estimatedSavedUsd >= 0 ? "saved" : "net"})`
      : `${savingsPct.toFixed(1)}%`;
  const c = diag.bustsByCause || {};
  const lines = [
    "# agy-dart Prompt Cache (KV-Cache) Attribution Report",
    "",
    "| Metric | Value |",
    "| :--- | ---: |",
    `| Sessions analyzed | ${diag.sessions ?? 1} |`,
    `| Turns with token usage | ${diag.turnsWithUsage} (warm: ${diag.warmTurns}) |`,
    `| Weighted Prompt Cache hit rate | ${allUnreported ? "N/A (unreported)" : pct(diag.weightedHitRate)} |`,
    `| Average turn hit rate | ${allUnreported ? "N/A (unreported)" : pct(diag.avgTurnHitRate)} |`,
    `| Est. input cost savings (at ${discountPct}% cache discount) | ${savingsDetail} |`,
    `| Peak context size (tokens) | ${(diag.peakContextTokens || 0).toLocaleString("en-US")} |`
  ];
  if (unreportedTurns > 0) {
    lines.push(
      `| Unreported cache-read turns (excluded from hit rate) | ${unreportedTurns} (${unreportedTokens.toLocaleString("en-US")} tokens) |`
    );
  }
  if (diag.estimatedInputCostUsd !== undefined) {
    lines.push(
      `| Est. API-equivalent input cost | ${formatUsdReport(diag.estimatedInputCostUsd)} (wasted: ${formatUsdReport(diag.estimatedWastedUsd || 0)}) |`
    );
  }
  if ((diag.cacheCreationTokensTotal || 0) > 0) {
    lines.push(
      `| Cache write (creation) tokens | ${diag.cacheCreationTokensTotal.toLocaleString("en-US")} (${writeMult.toFixed(2)}x write) |`
    );
  }
  if ((diag.thinkingTokensTotal || 0) > 0) {
    lines.push(
      `| Thinking / reasoning tokens | ${diag.thinkingTokensTotal.toLocaleString("en-US")} |`
    );
  }
  if (diag.modelProfile?.id) {
    const winSrc = diag.windowSource || diag.modelProfile.windowSource;
    const ttlSrc = diag.ttlSource;
    const winTag = winSrc ? `, ${winSrc}` : "";
    const ttlTag = ttlSrc ? ` [${ttlSrc}]` : "";
    const reservedOut = Number(diag.modelProfile.reservedOutputTokens || 0);
    const effInput = Number(diag.modelProfile.effectiveInputWindowTokens || diag.modelProfile.windowTokens || 0);
    const effTag =
      reservedOut > 0
        ? `, eff ${Math.round(effInput / 1000)}k / -${Math.round(reservedOut / 1000)}k out`
        : "";
    lines.push(
      `| Model profile / window | ${diag.modelProfile.id} (${Math.round(diag.modelProfile.windowTokens / 1000)}k${effTag}${winTag}, TTL ${diag.cacheTtlSec ?? diag.modelProfile.defaultTtlSec}s${ttlTag}) |`
    );
  } else if (diag.windowSource || diag.ttlSource) {
    const srcParts = [];
    if (diag.windowSource) srcParts.push(`window: ${diag.windowSource}`);
    if (diag.ttlSource) {
      const gapPart = diag.maxWarmHitGapSec ? `, max warm gap ${diag.maxWarmHitGapSec}s` : "";
      srcParts.push(`TTL: ${diag.ttlSource}${gapPart}`);
    }
    lines.push(`| Calibration sources | ${srcParts.join(" / ")} |`);
  }
  const wastedTokensStr =
    diag.estimatedWastedUsd > 0
      ? `${(diag.wastedTokensTotal || 0).toLocaleString("en-US")} (~${formatUsdReport(diag.estimatedWastedUsd)})`
      : `${(diag.wastedTokensTotal || 0).toLocaleString("en-US")}`;
  const driftCount = c.prefix_drift || 0;
  const db = diag.driftBreakdown && typeof diag.driftBreakdown === "object" ? diag.driftBreakdown : null;
  const isNonNegFinite = (v) => typeof v === "number" && Number.isFinite(v) && v >= 0;
  const hasDriftBreakdown = Boolean(
    db &&
    isNonNegFinite(db.zeroRead) &&
    isNonNegFinite(db.partialRead) &&
    isNonNegFinite(db.unreportedRead) &&
    db.zeroRead + db.partialRead + db.unreportedRead === driftCount
  );
  const driftDetailVal =
    driftCount > 0 && hasDriftBreakdown
      ? `${driftCount} (zero-read: ${db.zeroRead}, partial hit: ${db.partialRead}, unreported: ${db.unreportedRead})`
      : `${driftCount}`;
  lines.push(
    `| Total cache busts detected | ${diag.bustCount} |`,
    `| Wasted re-prefill tokens | ${wastedTokensStr} |`,
    `| Bust cause: Idle TTL expiry | ${c.ttl_idle_expiry || 0} |`,
    `| Bust cause: Compaction / truncation | ${c.compaction_or_truncation || 0} |`,
    `| Bust cause: Model switch | ${c.model_switch || 0} |`,
    `| Bust cause: System injection | ${c.system_injection || 0} |`,
    `| Bust cause: Multimodal media | ${c.multimodal_media || 0} |`,
    `| Bust cause: Unattributed | ${driftDetailVal} |`,
    `| Duplicate identical read_file calls | ${diag.duplicateReadCount || 0} |`
  );
  const isValidPriorMatchItem = (b) =>
    Boolean(
      b?.priorContextMatch &&
      typeof b.priorContextMatch === "object" &&
      isNonNegFinite(b.priorContextMatch.referenceStepIndex) &&
      isNonNegFinite(b.priorContextMatch.recoveryStepIndex)
    );
  const priorKeyOf = (b) =>
    `${b.at ?? ""}|${isNonNegFinite(b.stepIndex) ? b.stepIndex : "?"}|${b.priorContextMatch.referenceStepIndex}|${b.priorContextMatch.recoveryStepIndex}`;
  const bustPriors = Array.isArray(diag.recentBusts) ? diag.recentBusts.filter(isValidPriorMatchItem) : [];
  const bustPriorCounts = new Map();
  for (const b of bustPriors) {
    const k = priorKeyOf(b);
    bustPriorCounts.set(k, (bustPriorCounts.get(k) || 0) + 1);
  }
  const extraTurnPriors = [];
  if (Array.isArray(diag.recentTurns)) {
    for (const t of diag.recentTurns) {
      if (!isValidPriorMatchItem(t)) continue;
      const k = priorKeyOf(t);
      const rem = bustPriorCounts.get(k) || 0;
      if (rem > 0) {
        bustPriorCounts.set(k, rem - 1);
      } else {
        extraTurnPriors.push(t);
      }
    }
  }
  const priorMatches = [...extraTurnPriors, ...bustPriors];
  if (priorMatches.length > 0) {
    const notes = priorMatches.map(
      (b) =>
        `step ${isNonNegFinite(b.stepIndex) ? b.stepIndex : "?"}: subsequent cache read near step ${b.priorContextMatch.referenceStepIndex} (recovered at step ${b.priorContextMatch.recoveryStepIndex})`
    );
    lines.push(`| Prior-context read match (observation) | ${priorMatches.length} (${notes.join("; ")}) |`);
  }
  const sg =
    diag.shortGapColdSummary && typeof diag.shortGapColdSummary === "object"
      ? diag.shortGapColdSummary
      : null;
  const sgCount = sg && isNonNegFinite(sg.count) ? Math.floor(sg.count) : 0;
  if (sgCount > 0) {
    const sgMinVal = isNonNegFinite(sg.minGapSec) ? Math.round(sg.minGapSec) : null;
    const sgMinStr = sgMinVal !== null ? `${sgMinVal}s` : "--";
    const mdLang = options?.lang === "zh" || diag?.uiLang === "zh" ? "zh" : "en";
    if (mdLang === "zh") {
      const sgDesc =
        sg.attribution === "server_cliff_likely"
          ? `检测到 ${sgCount} 次短间隔（最短 ${sgMinStr}）全零冷未命中；短间隔轮次仍有热命中，疑似服务端缓存悬崖/路由抖动（#1665/#1720）`
          : `检测到 ${sgCount} 次短间隔（最短 ${sgMinStr}）全零冷未命中（原因未定：可能是服务端抖动，也可能是本地开头前缀变化）`;
      lines.push(`| 短间隔冷未命中（观察） | ${sgDesc} |`);
    } else {
      const sgDesc =
        sg.attribution === "server_cliff_likely"
          ? `Detected ${sgCount} short-gap (min ${sgMinStr}) zero-read cold misses; shorter-gap turns still hit warm, suspected server-side cache cliff / routing churn (#1665/#1720)`
          : `Detected ${sgCount} short-gap (min ${sgMinStr}) zero-read cold misses (unattributed: may be server-side churn or local leading prefix change)`;
      lines.push(`| Short-gap cold misses (observation) | ${sgDesc} |`);
    }
  }
  if (diag.loopWatch && diag.loopWatch.status !== "ok") {
    lines.push(
      `| Convergence watch | ${diag.loopWatch.status.toUpperCase()} (${diag.loopWatch.reason}, osc=${diag.loopWatch.editFailOscillations}, maxRepeat=${diag.loopWatch.maxRepeatCount}) |`
    );
  } else if (diag.loopAlertSessions > 0) {
    lines.push(
      `| Sessions with loop/oscillation alerts | ${diag.loopAlertSessions} (max edit<->fail cycles: ${diag.maxEditFailOscillations || 0}) |`
    );
  }

  const trend = renderHitRateAsciiTrend(diag.recentTurns);
  if (trend) {
    lines.push("", "### Recent Turns Hit-Rate Trend (ASCII)", "", `\`${trend.line}\``, trend.legend);
  }

  if (Array.isArray(diag.topContextDeltas) && diag.topContextDeltas.length > 0) {
    lines.push(
      "",
      "### Top-3 Context Growth Steps (Tool Attribution)",
      "",
      "| Rank | Turn | Delta Tokens | Context | Tool Call |",
      "| ---: | ---: | ---: | ---: | :--- |"
    );
    diag.topContextDeltas.forEach((d, idx) => {
      const safeLabel = String(d.label || d.tool || "unknown").replace(/\|/g, "\\|");
      lines.push(
        `| ${idx + 1} | #${d.turn} | +${(d.deltaTokens || 0).toLocaleString("en-US")} | ${(d.ctxTokens || 0).toLocaleString("en-US")} | \`${safeLabel}\` |`
      );
    });
  }

  const comp = diag.contextComposition;
  if (comp && Number(comp.totalEstTokens || 0) > 0) {
    const activeRows = COMPOSITION_KEYS.map((key) => ({
      key,
      label: COMPOSITION_LABELS[key] || key,
      bucket: comp[key] || { bytes: 0, estTokens: 0, pct: 0 }
    }))
      .filter((item) => (item.bucket.estTokens || 0) > 0 || (item.bucket.bytes || 0) > 0)
      .sort((a, b) => (b.bucket.estTokens || 0) - (a.bucket.estTokens || 0));

    lines.push(
      "",
      "### Context Composition",
      "",
      "| Category | Est. Tokens | Share | Bytes |",
      "| :--- | ---: | ---: | ---: |"
    );
    for (const row of activeRows) {
      const mCnt = row.bucket.mediaCount || comp.mediaCount || 0;
      const mediaSuffix =
        row.key === "media" && mCnt > 0
          ? ` (${mCnt} ${mCnt === 1 ? "item" : "items"})`
          : "";
      lines.push(
        `| ${row.label}${mediaSuffix} | ${(row.bucket.estTokens || 0).toLocaleString("en-US")} | ${Number(row.bucket.pct || 0).toFixed(1)}% | ${(row.bucket.bytes || 0).toLocaleString("en-US")} |`
      );
    }
    const domLabel = comp.dominantCategory ? COMPOSITION_LABELS[comp.dominantCategory] || comp.dominantCategory : null;
    lines.push(
      `| **Total**${domLabel ? ` (dominant: ${domLabel})` : ""} | **${(comp.totalEstTokens || 0).toLocaleString("en-US")}** | **100.0%** | **${(comp.totalBytes || 0).toLocaleString("en-US")}** |`
    );
  }

  const sub = diag.subagentBreakdown;
  const subTrafficTok = sub ? (sub.subagentTrafficEstTokens ?? sub.subagentResultEstTokens ?? 0) : 0;
  if (
    sub &&
    ((sub.subagentDelegations || 0) > 0 ||
      (sub.subagentTurns || 0) > 0 ||
      subTrafficTok > 0)
  ) {
    lines.push(
      "",
      `**Subagent Attribution:** ${sub.subagentDelegations || 0} delegation(s) | Turns: ${sub.primaryTurns || 0} primary / ${sub.subagentTurns || 0} subagent | Tool calls: ${sub.primaryToolCalls || 0} primary / ${sub.subagentToolCalls || 0} subagent | Subagent traffic: ~${subTrafficTok.toLocaleString("en-US")} est. tokens (${Number(sub.subagentSharePct || 0).toFixed(1)}% of context)`
    );
  }

  return lines.join("\n");
}
