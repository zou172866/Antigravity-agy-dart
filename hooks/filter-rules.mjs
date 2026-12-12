/**
 * Declarative CLI output filter rules for agy-dart PreToolUse.overwrite.
 * Clean-room zero-dependency implementation inspired by MIT-licensed tokf patterns.
 */
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { truncateUtf8Safe } from "../context/lib/stable-json.js";
export { truncateUtf8Safe };
import { isSafeRegex } from "../context/lib/regex-safety.js";
import {
  FAIL_ERROR_LINE_RE,
  compactFailureWithErrorAnchors,
  isFailureAnchorLine,
  truncateTailUtf8Safe
} from "../context/lib/failure-anchors.js";
export { isSafeRegex, compactFailureWithErrorAnchors, isFailureAnchorLine, truncateTailUtf8Safe };

let smartCrushJsonFn = null;
let isJsonLikeFn = null;
try {
  const crusher = await import("../context/lib/json-crusher.js");
  smartCrushJsonFn = crusher.smartCrushJson;
  isJsonLikeFn = crusher.isJsonLike;
} catch {
  // Fail-open when running from partial isolated copies without json-crusher.js
}

export const MAX_FILTERED_OUTPUT_BYTES = 7900; // Leaves ~900 B headroom for Antigravity overwrite notice (<= 8.8 KB total)

const MAX_PROJECT_RULES_FILE_BYTES = 64 * 1024;
const MAX_PROJECT_RULES_COUNT = 20;
const MAX_PROJECT_RULES_CACHE_ENTRIES = 32;
const MAX_CUSTOM_REGEX_LINE_CHARS = 4096;
const MAX_CUSTOM_MATCH_CMD_CHARS = 2048;
const MAX_CUSTOM_FILTER_MS = 150;
const CUSTOM_RULE_ID_RE = /^[a-zA-Z0-9][a-zA-Z0-9._-]{0,47}$/;
const TEST_TOTAL_LINE = /^\s*(?:[#ℹ]\s*)?(?:(?:tests?|suites?|pass|fail|cancelled|skipped|todo|duration_ms)\s+\d|(?:Tests|Test Suites|test result):|\d+ passed\b|Ran \d+ tests?\b)/i;

const FAILURE_EXCERPT_PASS_NOISE_RE =
  /^\s*(?:PASS\b|---\s*PASS\b|ok(?:\s+\d+\b|\s+-)|[✓✔](?:\s|$)|-\s*\[PASS\b|##\s*\[PASS\b|\[PASS\b|\$\s+)/i;
const FAILURE_EXCERPT_PASS_LINE_TAIL_RE = /(?:\bPASSED\b(?:\s*\[[^\]]*\])?|\.\.\.\s*ok)\s*$/i;
const FAILURE_EXCERPT_NON_ANCHOR_RE = /^\s*#\s*Subtest\s*:/i;
const FAILURE_EXCERPT_SUITE_START_RE = /^\s*▶(?:\s|$)/;
const FAILURE_EXCERPT_TAP_META_NOISE_RE =
  /^\s*(?:---|\.\.\.|duration_ms\s*:.*|type\s*:\s*['"]?(?:test|suite)['"]?|location\s*:.*|failureType\s*:.*|operator\s*:.*|stack\s*:\s*(?:[|>][+-]?\d*|[|>]\d*[+-]?)?)\s*$/i;
const TAP_NOT_OK_RE = /^\s*not\s+ok\b/i;
const TAP_OK_RE = /^\s*ok(?:\s+\d+\b|\s+-|\s*#\s*(?:SKIP|TODO)\b|\s*$)/i;
const TAP_DIRECTIVE_PREFIX_RE = /^\s*(?:not\s+ok(?=\s|#)|ok(?=\s+(?:\d+\b|-(?:\s|$)|[^:=,\s])|\s*#))/i;
const TAP_DIRECTIVE_TAG_RE = /^#\s*(?:TODO|SKIP)\b/i;
const TAP_STRUCTURAL_BOUNDARY_RE =
  /^(?:(?:not\s+)?ok(?:\s|#|$)|\d+\.\.\d+$|#\s*Subtest\s*:|TAP\s+version\s+\d+$|Bail\s+out!)/i;
const TAP_YAML_BLOCK_SCALAR_RE = /^(?:[|>][+-]?\d*|[|>]\d*[+-]?)$/;
const TAP_YAML_SKIP_KEYS = new Set(["duration_ms", "type", "location", "failuretype", "operator"]);
const TAP_YAML_SUPPLEMENT_KEYS = new Set(["code", "name", "expected", "actual"]);

export function isTapDirectiveResultLine(line) {
  if (typeof line !== "string" || !line.includes("#")) return false;
  const prefixMatch = line.match(TAP_DIRECTIVE_PREFIX_RE);
  if (!prefixMatch) return false;
  const rest = line.slice(prefixMatch[0].length);
  for (let i = 0; i < rest.length; i++) {
    if (rest[i] !== "#") continue;
    let backslashes = 0;
    for (let p = i - 1; p >= 0 && rest[p] === "\\"; p--) {
      backslashes += 1;
    }
    if (backslashes % 2 === 1) continue; // Escaped literal `\#` in TAP description
    if (TAP_DIRECTIVE_TAG_RE.test(rest.slice(i))) {
      return true;
    }
  }
  return false;
}

function skipTapYamlBlock(entries, resultIdx) {
  const result = entries[resultIdx];
  if (!result) return resultIdx;
  const yamlStartIdx = resultIdx + 1;
  if (yamlStartIdx >= entries.length) return resultIdx;
  const yamlStart = entries[yamlStartIdx];
  if (yamlStart.text !== "---" || yamlStart.indent < result.indent) {
    return resultIdx;
  }
  const yamlIndent = yamlStart.indent;
  let j = yamlStartIdx + 1;
  while (j < entries.length) {
    const entry = entries[j];
    if (entry.indent < yamlIndent) {
      return j - 1;
    }
    if (entry.text === "..." && entry.indent <= yamlIndent) {
      return j;
    }
    if (entry.indent === yamlIndent && TAP_STRUCTURAL_BOUNDARY_RE.test(entry.text)) {
      return j - 1;
    }
    j += 1;
  }
  return entries.length - 1;
}

function collectSkippedTapEntries(entries, raw) {
  const skipped = new Set();
  if (!/#\s*(?:TODO|SKIP)\b/i.test(raw)) return skipped;
  const openSubtests = [];
  const ranges = [];
  for (let i = 0; i < entries.length; i++) {
    const { text, indent } = entries[i];
    if (FAILURE_EXCERPT_NON_ANCHOR_RE.test(text)) {
      while (openSubtests.length && openSubtests.at(-1).indent >= indent) openSubtests.pop();
      openSubtests.push({ indent, start: i });
      continue;
    }
    if (!/^(?:not\s+)?ok(?:\s|#|$)/i.test(text)) continue;
    while (openSubtests.length && openSubtests.at(-1).indent > indent) openSubtests.pop();
    const start = openSubtests.at(-1)?.indent === indent ? openSubtests.pop().start : i;
    if (!isTapDirectiveResultLine(text)) continue;
    // Node may print every child result before the parent's trailing TODO/SKIP.
    // Collapse contained ranges so nested suites still take linear time to mark.
    while (ranges.length && ranges.at(-1).start >= start) ranges.pop();
    i = skipTapYamlBlock(entries, i);
    ranges.push({ start, end: i });
  }
  for (const { start, end } of ranges) {
    for (let i = start; i <= end; i++) skipped.add(i);
  }
  return skipped;
}

export function stripTapDirectiveBlocks(text) {
  if (!text || typeof text !== "string") return "";
  const rawLines = text.split(/\r?\n/);
  const entries = [];
  for (const rawLine of rawLines) {
    const leadMatch = rawLine.match(/^([ \t]*)/);
    const indent = leadMatch ? leadMatch[1].replace(/\t/g, "  ").length : 0;
    const trimmed = rawLine.trim();
    if (!trimmed) continue;
    entries.push({ text: trimmed, raw: rawLine, indent });
  }
  if (entries.length === 0) return "";
  const skipped = collectSkippedTapEntries(entries, text);
  return entries.filter((_, i) => !skipped.has(i)).map((entry) => entry.raw).join("\n");
}

function unquoteSimpleYamlScalar(val) {
  const s = typeof val === "string" ? val.trim() : "";
  if (s.length >= 2 && s.startsWith("'") && s.endsWith("'")) {
    return s.slice(1, -1).replace(/''/g, "'");
  }
  if (s.length >= 2 && s.startsWith('"') && s.endsWith('"')) {
    return s.slice(1, -1).replace(/\\"/g, '"');
  }
  return s;
}

function extractTapYamlDiagnosticLines(entries, anchorIdx, lineCap) {
  const anchor = entries[anchorIdx];
  if (!anchor || !TAP_NOT_OK_RE.test(anchor.text) || isTapDirectiveResultLine(anchor.text)) return null;
  const yamlStartIdx = anchorIdx + 1;
  if (yamlStartIdx >= entries.length || entries[yamlStartIdx].text !== "---") return null;
  const yamlIndent = entries[yamlStartIdx].indent;
  if (yamlIndent < anchor.indent) return null;

  const diagLines = [];
  const supplementLines = [];
  const fallbackStackLines = [];
  const otherLines = [];

  for (let j = yamlStartIdx + 1; j < entries.length; j++) {
    const entry = entries[j];
    if (entry.indent < yamlIndent) break;
    if (entry.text === "..." && entry.indent <= yamlIndent) break;
    if (entry.indent === yamlIndent && TAP_STRUCTURAL_BOUNDARY_RE.test(entry.text)) break;
    if (entry.indent !== yamlIndent) continue;

    const kvMatch = entry.text.match(/^([A-Za-z0-9_.-]+)\s*:\s*(.*)$/);
    if (!kvMatch) {
      otherLines.push(entry.text);
      continue;
    }
    const rawKey = kvMatch[1];
    const key = rawKey.toLowerCase();
    const val = kvMatch[2].trim();

    if (TAP_YAML_BLOCK_SCALAR_RE.test(val)) {
      const blockLines = [];
      let k = j + 1;
      while (k < entries.length && entries[k].indent > yamlIndent) {
        blockLines.push(entries[k].text);
        k += 1;
      }
      j = k - 1;
      if (blockLines.length === 0) continue;
      if (key === "error" || key === "message") {
        diagLines.push(`${rawKey}: ${blockLines[0]}`);
        for (let b = 1; b < blockLines.length; b++) {
          diagLines.push(blockLines[b]);
        }
      } else if (TAP_YAML_SUPPLEMENT_KEYS.has(key)) {
        supplementLines.push(`${rawKey}: ${blockLines[0]}`);
      } else if (key === "stack") {
        const userFrame = blockLines.find((l) => !/\(node:/.test(l)) || blockLines[0];
        if (userFrame) fallbackStackLines.push(userFrame);
      }
      continue;
    }

    if (TAP_YAML_SKIP_KEYS.has(key)) {
      continue;
    }
    if (key === "stack") {
      const cleanedStack = unquoteSimpleYamlScalar(val);
      if (cleanedStack) {
        if (!/\(node:/.test(cleanedStack)) {
          fallbackStackLines.unshift(cleanedStack);
        } else {
          fallbackStackLines.push(cleanedStack);
        }
      }
      continue;
    }
    if (key === "error" || key === "message") {
      const quoteChar = val.startsWith("'") ? "'" : val.startsWith('"') ? '"' : "";
      const isClosedQuote = (seg, isFirst) => {
        const body = isFirst ? seg.slice(1) : seg;
        if (!body.endsWith(quoteChar)) return false;
        if (quoteChar === "'") {
          let trailing = 0;
          for (let p = body.length - 1; p >= 0 && body[p] === "'"; p--) trailing += 1;
          return trailing % 2 === 1;
        }
        let bs = 0;
        for (let p = body.length - 2; p >= 0 && body[p] === "\\"; p--) bs += 1;
        return bs % 2 === 0;
      };
      if (quoteChar && !isClosedQuote(val, true)) {
        const quotedLines = [val.slice(1)];
        let k = j + 1;
        while (k < entries.length && entries[k].indent > yamlIndent) {
          const seg = entries[k].text;
          quotedLines.push(seg);
          k += 1;
          if (isClosedQuote(seg, false)) {
            break;
          }
        }
        j = k - 1;
        const lastIdx = quotedLines.length - 1;
        if (lastIdx >= 0 && quotedLines[lastIdx].endsWith(quoteChar)) {
          quotedLines[lastIdx] = quotedLines[lastIdx].slice(0, -1);
        }
        const cleanedQuoted = quotedLines
          .map((l) => (quoteChar === "'" ? l.replace(/''/g, "'") : l.replace(/\\"/g, '"')).trim())
          .filter(Boolean);
        if (cleanedQuoted.length > 0) {
          diagLines.push(`${rawKey}: ${cleanedQuoted[0]}`);
          for (let q = 1; q < cleanedQuoted.length; q++) {
            diagLines.push(cleanedQuoted[q]);
          }
        }
        continue;
      }
      const cleanedVal = unquoteSimpleYamlScalar(val);
      if (cleanedVal) {
        diagLines.push(`${rawKey}: ${cleanedVal}`);
      }
    } else if (TAP_YAML_SUPPLEMENT_KEYS.has(key)) {
      if (val) {
        supplementLines.push(`${rawKey}: ${val}`);
      }
    } else if (val) {
      otherLines.push(entry.text);
    }
  }

  const chosen = [anchor.text];
  const pushUnique = (list) => {
    for (const line of list) {
      if (chosen.length >= lineCap) break;
      if (!line || chosen.includes(line)) continue;
      chosen.push(line);
    }
  };
  pushUnique(diagLines);
  pushUnique(supplementLines);
  if (chosen.length === 1) {
    pushUnique(otherLines);
    pushUnique(fallbackStackLines);
  }
  return chosen;
}
const FAILURE_EXCERPT_CASE_HEADER_RE =
  /^\s*(?:●|❯|▶|×|✖|---\s*FAIL\b|FAIL(?:ED)?\b|not ok\b|File\s+"|In file\b|Test\s+\S|Suite\s+\S)/i;
const FAILURE_EXCERPT_DETAIL_ANCHOR_RE =
  /^\s*(?:AssertionError|TypeError|SyntaxError|ReferenceError|RangeError|Error\s*:|Expected\s*:|Actual\s*:|E\s{2,})/i;

export function isPassingNoiseLine(line) {
  if (!line) return false;
  if (isTapDirectiveResultLine(line)) return true;
  if (TAP_NOT_OK_RE.test(line)) return false;
  if (TAP_OK_RE.test(line)) return true;
  return FAILURE_EXCERPT_PASS_NOISE_RE.test(line) || FAILURE_EXCERPT_PASS_LINE_TAIL_RE.test(line);
}

/**
 * Extract a concise, bounded failure excerpt (case name, first real error, and immediate context)
 * from failed test/build output. Reuses `isFailureAnchorLine()` (so `0 failed` / `0 errors` are
 * ignored), skips passing-test lines (e.g. `✔ handles error cases`, `PASS ...`, `... PASSED`,
 * `--- PASS:`, `... ok`), and returns `""` when no real error anchor exists so callers clear
 * stale excerpts.
 */
export function extractFailureExcerpt(text, { maxLines = 5, maxBytes = 500 } = {}) {
  if (!text || typeof text !== "string") return "";
  const lineCap = Number.isFinite(Number(maxLines)) && Number(maxLines) > 0 ? Math.floor(Number(maxLines)) : 5;
  const byteCap = Number.isFinite(Number(maxBytes)) && Number(maxBytes) > 0 ? Math.floor(Number(maxBytes)) : 500;
  const cleanedText = stripAnsiAndProgress(text);
  const rawLines = cleanedText.split("\n");
  const entries = [];
  for (const rawLine of rawLines) {
    const cleanedRaw = rawLine.replace(/[\x00-\x08\x0b-\x1f\x7f-\x9f]/g, " ");
    const leadMatch = cleanedRaw.match(/^([ \t]*)/);
    const indent = leadMatch ? leadMatch[1].replace(/\t/g, "  ").length : 0;
    let line = cleanedRaw.replace(/\t+/g, " ").trim();
    if (typeof line.toWellFormed === "function") {
      line = line.toWellFormed();
    }
    if (!line) continue;
    if (line.startsWith("[agy-dart cli-filter:")) continue;
    entries.push({ text: line, indent });
  }
  if (entries.length === 0) return "";
  const lines = entries.map((e) => e.text);

  const skippedTapIndices = collectSkippedTapEntries(entries, cleanedText);
  let firstAnchorIdx = -1;
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i];
    if (skippedTapIndices.has(i)) continue;
    if (
      isPassingNoiseLine(line) ||
      FAILURE_EXCERPT_NON_ANCHOR_RE.test(line) ||
      FAILURE_EXCERPT_SUITE_START_RE.test(line)
    ) {
      continue;
    }
    if (isFailureAnchorLine(line, { includeTimeout: true })) {
      firstAnchorIdx = i;
      break;
    }
  }
  if (firstAnchorIdx < 0) return "";

  let selectedLines = extractTapYamlDiagnosticLines(entries, firstAnchorIdx, lineCap);
  let anchorPosInSelected = 0;

  if (!selectedLines) {
    const chosenIndices = [];
    const prevIdx = firstAnchorIdx - 1;
    const prevLine = prevIdx >= 0 ? lines[prevIdx] : "";
    const shouldIncludePrev =
      prevIdx >= 0 &&
      !skippedTapIndices.has(prevIdx) &&
      !isPassingNoiseLine(prevLine) &&
      !FAILURE_EXCERPT_NON_ANCHOR_RE.test(prevLine) &&
      !FAILURE_EXCERPT_TAP_META_NOISE_RE.test(prevLine) &&
      (FAILURE_EXCERPT_CASE_HEADER_RE.test(prevLine) ||
        FAILURE_EXCERPT_DETAIL_ANCHOR_RE.test(lines[firstAnchorIdx]) ||
        firstAnchorIdx === lines.length - 1);

    if (shouldIncludePrev && lineCap > 1) {
      chosenIndices.push(prevIdx);
      anchorPosInSelected = 1;
    }
    chosenIndices.push(firstAnchorIdx);
    const seenLineTexts = new Set(chosenIndices.map((idx) => lines[idx]));
    const specSummaryCounterRe = /^ℹ\s+(?:tests|suites|pass|fail|cancelled|skipped|todo|duration_ms)\b/i;
    for (let i = firstAnchorIdx + 1; i < lines.length && chosenIndices.length < lineCap; i++) {
      if (skippedTapIndices.has(i)) continue;
      if (
        isPassingNoiseLine(lines[i]) ||
        specSummaryCounterRe.test(lines[i]) ||
        FAILURE_EXCERPT_NON_ANCHOR_RE.test(lines[i]) ||
        FAILURE_EXCERPT_TAP_META_NOISE_RE.test(lines[i])
      ) {
        continue;
      }
      if (seenLineTexts.has(lines[i])) {
        continue;
      }
      seenLineTexts.add(lines[i]);
      chosenIndices.push(i);
    }
    selectedLines = chosenIndices.map((idx) => lines[idx]);
  }

  const clipSafe = (str, cap) => {
    if (cap <= 0) return "";
    if (Buffer.byteLength(str, "utf8") <= cap) return str;
    const suffix = cap >= 24 ? "..." : "";
    const innerCap = Math.max(0, cap - Buffer.byteLength(suffix, "utf8"));
    let cut = truncateUtf8Safe(str, innerCap);
    if (cut.length > 0) {
      const lastCode = cut.charCodeAt(cut.length - 1);
      if (lastCode >= 0xd800 && lastCode <= 0xdbff) {
        cut = cut.slice(0, -1);
      }
    }
    return suffix && cut ? `${cut}${suffix}` : cut;
  };

  const fullJoined = selectedLines.join("\n");
  if (Buffer.byteLength(fullJoined, "utf8") <= byteCap) {
    return fullJoined;
  }

  const out = [];
  let usedBytes = 0;
  const perLineSoftCap =
    selectedLines.length > 1 ? Math.min(byteCap, Math.max(120, Math.floor(byteCap * 0.6))) : byteCap;

  for (let i = 0; i < selectedLines.length; i++) {
    const sepBytes = out.length > 0 ? 1 : 0;
    const rem = byteCap - usedBytes - sepBytes;
    if (rem <= 0) break;
    const isAnchorPos = i === anchorPosInSelected;
    const lineBudget = Math.min(rem, isAnchorPos && out.length === 0 ? Math.max(perLineSoftCap, Math.floor(byteCap * 0.7)) : perLineSoftCap);
    const rawLine = selectedLines[i];
    if (Buffer.byteLength(rawLine, "utf8") <= lineBudget) {
      out.push(rawLine);
      usedBytes += sepBytes + Buffer.byteLength(rawLine, "utf8");
    } else if (rem >= 24 || out.length === 0) {
      const clipped = clipSafe(rawLine, Math.min(rem, lineBudget));
      if (!clipped) break;
      out.push(clipped);
      usedBytes += sepBytes + Buffer.byteLength(clipped, "utf8");
    } else {
      break;
    }
  }

  let result = out.join("\n");
  if (Buffer.byteLength(result, "utf8") > byteCap) {
    result = clipSafe(result, byteCap);
  }
  return result;
}

const projectRulesCache = new Map();

export function resolveCdTargetCwd(baseCwd, cdPath) {
  if (!cdPath || typeof cdPath !== "string") return baseCwd || process.cwd();
  let expanded = cdPath;
  if (expanded === "~") expanded = os.homedir();
  else if (expanded.startsWith("~/") || expanded.startsWith("~\\")) {
    expanded = path.join(os.homedir(), expanded.slice(2));
  }
  return path.resolve(baseCwd || process.cwd(), expanded);
}

function boundedTail(text, maxBytes, maxChars) {
  if (maxChars <= 0) return "";
  return truncateTailUtf8Safe(text.slice(-maxChars).replace(/^[\uDC00-\uDFFF]/, ""), maxBytes);
}

function joinUtf8Ends(text, contentBytes, contentChars, marker, headShare) {
  const headBytes = Math.floor(contentBytes * headShare);
  const headChars = Math.floor(contentChars * headShare);
  const head = truncateUtf8Safe(text.slice(0, headChars).replace(/[\uD800-\uDBFF]$/, ""), headBytes).trimEnd();
  const tail = boundedTail(text, contentBytes - headBytes, contentChars - headChars).trimStart();
  return head + marker + tail;
}

/** Preserve both head context (~35%) and failure tail/summary (~65%) within <= maxBytes UTF-8 */
export function truncateHeadTailUtf8Safe(
  text, maxBytes,
  marker = "\n... [middle omitted to stay <=8.8KB; tail failure/summary preserved] ...\n",
  maxChars = Number.MAX_SAFE_INTEGER
) {
  if (!text || maxBytes <= 0 || maxChars <= 0) return "";
  if (text.length <= maxChars && Buffer.byteLength(text, "utf8") <= maxBytes) return text;
  const markerBytes = Buffer.byteLength(marker, "utf8");
  const avail = maxBytes - markerBytes;
  const availChars = maxChars - marker.length;
  if (avail < 200 || availChars < 64) return boundedTail(text, maxBytes, maxChars);
  return joinUtf8Ends(text, avail, availChars, marker, 0.35);
}

const TEMPLATE_ISO_TS_RE = /\b\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:?\d{2})?\b/g;
const TEMPLATE_CLOCK_TS_RE = /\b\d{2}:\d{2}:\d{2}(?:\.\d+)?\b/g;
const TEMPLATE_UUID_RE = /\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b/gi;
const TEMPLATE_HEX_ADDR_RE = /\b0x[0-9a-f]+\b/gi;
const TEMPLATE_DURATION_RE = /\b\d+(?:\.\d+)?\s*(?:ms|µs|us|ns|s)\b/gi;
const TEMPLATE_NUMBER_RE = /\b\d+(?:\.\d+)?\b/g;

function normalizeLogTemplateLine(line, isAnchor = false) {
  if (typeof line !== "string") return "";
  const trimmed = line.trim();
  if (!trimmed) return "";
  let s = trimmed
    .replace(TEMPLATE_ISO_TS_RE, "<TS>")
    .replace(TEMPLATE_CLOCK_TS_RE, "<TIME>")
    .replace(TEMPLATE_UUID_RE, "<UUID>")
    .replace(TEMPLATE_HEX_ADDR_RE, "<HEX>")
    .replace(TEMPLATE_DURATION_RE, "<DUR>");
  if (!isAnchor) {
    s = s.replace(TEMPLATE_NUMBER_RE, "<NUM>");
  }
  return s.replace(/\s+/g, " ");
}

function isRedundantPeriodicSlice(arr, start, len) {
  const half = Math.floor(len / 2);
  for (let p = 1; p < len; p++) {
    let matchesPeriod = true;
    for (let j = p; j < len; j++) {
      if (arr[start + j] !== arr[start + (j % p)]) {
        matchesPeriod = false;
        break;
      }
    }
    if (!matchesPeriod) continue;
    // Full repeat inside window (p <= len / 2), OR truncated prefix of a repeating p-line cycle
    // whose very next line continues the exact same period.
    if (p <= half) return true;
    if (start + len < arr.length && arr[start + len] === arr[start + (len % p)]) {
      return true;
    }
  }
  return false;
}

/**
 * Linear-time, zero-dependency log template clustering & multi-line self-repeat folding.
 *   1. Multi-line block folding (2..10 lines, contiguous or interleaved, occurrences >= 3):
 *      keeps first block verbatim and folds repeats into `... [similar block repeated ×N total]`.
 *   2. Non-contiguous single-line template clustering (occurrences >= 4):
 *      keeps first verbatim + last verbatim (if distinct) + `... [×N similar lines folded]`.
 *   3. Protects unique failure anchor lines (`isFailureAnchorLine` first hits), test totals and TAP directives.
 *   4. Anti-bloat guard: only applies when UTF-8 byte size strictly decreases AND saves >= 128 B
 *      (or folds >= 3 redundant items); otherwise returns the input verbatim.
 */
export function collapseRepetitiveLogTemplates(
  text,
  {
    minBlockLines = 2,
    maxBlockLines = 10,
    minBlockCount = 3,
    minLineCount = 4,
    minSavedBytes = 128,
    minFoldedItems = 3
  } = {}
) {
  if (!text || typeof text !== "string") {
    return {
      folded: false,
      text: typeof text === "string" ? text : "",
      rawBytes: 0,
      foldedBytes: 0,
      savedBytes: 0,
      blockGroupsFolded: 0,
      lineGroupsFolded: 0,
      foldedLines: 0
    };
  }
  const normalized = text.includes("\r") ? text.replace(/\r\n/g, "\n").replace(/\r/g, "\n") : text;
  const rawBytes = Buffer.byteLength(normalized, "utf8");
  const rawLines = normalized.split("\n");
  const n = rawLines.length;
  const safeMinBlock = Math.max(2, Math.min(10, Math.floor(minBlockLines)));
  const safeMaxBlock = Math.max(safeMinBlock, Math.min(10, Math.floor(maxBlockLines)));
  const safeMinBlockCount = Math.max(2, Math.floor(minBlockCount));
  const safeMinLineCount = Math.max(3, Math.floor(minLineCount));
  const safeMinSavedBytes = Math.max(1, Math.floor(minSavedBytes));
  const safeMinFoldedItems = Math.max(1, Math.floor(minFoldedItems));

  const emptyResult = {
    folded: false,
    text,
    rawBytes,
    foldedBytes: rawBytes,
    savedBytes: 0,
    blockGroupsFolded: 0,
    lineGroupsFolded: 0,
    foldedLines: 0
  };
  if (n < Math.min(safeMinLineCount, safeMinBlock * safeMinBlockCount)) {
    return emptyResult;
  }

  const isAnchor = new Uint8Array(n);
  const isTotal = new Uint8Array(n);
  const normLines = new Array(n);
  const lineFreq = new Map();

  for (let i = 0; i < n; i++) {
    const raw = rawLines[i];
    const total = TEST_TOTAL_LINE.test(raw) || isTapDirectiveResultLine(raw);
    const anchor = !total && isFailureAnchorLine(raw, { includeTimeout: true });
    isTotal[i] = total ? 1 : 0;
    isAnchor[i] = anchor ? 1 : 0;
    const norm = normalizeLogTemplateLine(raw, anchor);
    normLines[i] = norm;
    if (norm && !total) {
      lineFreq.set(norm, (lineFreq.get(norm) || 0) + 1);
    }
  }

  // Pass 1: Multi-line block self-repeat folding (longest non-periodic 2..10 line blocks first)
  const blockAction = new Uint8Array(n); // 0 = normal, 1 = kept first block, 2 = suppressed repeat
  const blockMarkerAfter = new Map(); // endIdx -> marker string
  let blockGroupsFolded = 0;
  let blockSuppressedOccurrences = 0;
  let blockSuppressedLines = 0;

  for (let L = safeMaxBlock; L >= safeMinBlock; L--) {
    const buckets = new Map(); // sig -> { starts: number[], lastEnd: number }
    for (let i = 0; i <= n - L; i++) {
      if (blockAction[i] !== 0) continue;
      const headNorm = normLines[i];
      if (!headNorm || (lineFreq.get(headNorm) || 0) < safeMinBlockCount) continue;
      if (!normLines[i + L - 1]) continue;

      let valid = true;
      let nonEmptyCount = 0;
      for (let j = 0; j < L; j++) {
        const idx = i + j;
        if (blockAction[idx] !== 0 || isTotal[idx] === 1) {
          valid = false;
          break;
        }
        if (normLines[idx]) nonEmptyCount += 1;
      }
      if (!valid || nonEmptyCount < 2) continue;
      if (isRedundantPeriodicSlice(normLines, i, L)) continue;

      let sig = normLines[i];
      for (let j = 1; j < L; j++) {
        sig += "\n" + normLines[i + j];
      }
      let bucket = buckets.get(sig);
      if (!bucket) {
        bucket = { starts: [i], lastEnd: i + L };
        buckets.set(sig, bucket);
      } else if (i >= bucket.lastEnd) {
        bucket.starts.push(i);
        bucket.lastEnd = i + L;
      }
    }

    const winners = [];
    for (const bucket of buckets.values()) {
      if (bucket.starts.length >= safeMinBlockCount) {
        winners.push(bucket.starts);
      }
    }
    if (winners.length === 0) continue;

    winners.sort((a, b) => b.length - a.length || a[0] - b[0]);

    for (const starts of winners) {
      const validStarts = [];
      for (const s of starts) {
        let free = true;
        for (let j = 0; j < L; j++) {
          if (blockAction[s + j] !== 0) {
            free = false;
            break;
          }
        }
        if (free) validStarts.push(s);
      }
      if (validStarts.length < safeMinBlockCount) continue;

      const firstStart = validStarts[0];
      const lastStart = validStarts[validStarts.length - 1];
      for (let j = 0; j < L; j++) {
        blockAction[firstStart + j] = 1;
      }
      for (let k = 1; k < validStarts.length; k++) {
        const st = validStarts[k];
        for (let j = 0; j < L; j++) {
          blockAction[st + j] = 2;
        }
      }

      let lastDiffHint = "";
      for (let j = 0; j < L; j++) {
        const aLine = rawLines[firstStart + j];
        const bLine = rawLines[lastStart + j];
        if (aLine !== bLine) {
          const cleanDiff = bLine.trim().replace(/\s+/g, " ");
          lastDiffHint = cleanDiff.length > 110 ? `${cleanDiff.slice(0, 107)}...` : cleanDiff;
          break;
        }
      }
      const marker = lastDiffHint
        ? `... [similar block repeated ×${validStarts.length} total; last: ${lastDiffHint}]`
        : `... [similar block repeated ×${validStarts.length} total]`;
      blockMarkerAfter.set(firstStart + L - 1, marker);
      blockGroupsFolded += 1;
      blockSuppressedOccurrences += validStarts.length - 1;
      blockSuppressedLines += (validStarts.length - 1) * L;
    }
  }

  // Materialize Pass 1 lines (preserving first-hit blocks + markers; collapsing blank holes from suppressed blocks)
  const stage1 = [];
  let prevSuppressed = false;
  for (let i = 0; i < n; i++) {
    const act = blockAction[i];
    if (act === 2) {
      prevSuppressed = true;
      continue;
    }
    if (prevSuppressed && !rawLines[i].trim()) {
      prevSuppressed = false;
      continue;
    }
    prevSuppressed = false;
    stage1.push({
      raw: rawLines[i],
      norm: normLines[i],
      isTotal: isTotal[i] === 1,
      isAnchor: isAnchor[i] === 1,
      locked: act === 1
    });
    const marker = blockMarkerAfter.get(i);
    if (marker) {
      stage1.push({
        raw: marker,
        norm: "",
        isTotal: false,
        isAnchor: false,
        locked: true
      });
    }
  }

  // Pass 2: Non-contiguous single-line template clustering (occurrences >= minLineCount)
  const tplBuckets = new Map();
  for (let i = 0; i < stage1.length; i++) {
    const item = stage1[i];
    if (item.locked || item.isTotal || !item.norm) continue;
    let idxs = tplBuckets.get(item.norm);
    if (!idxs) {
      idxs = [i];
      tplBuckets.set(item.norm, idxs);
    } else {
      idxs.push(i);
    }
  }

  const suppressIdx = new Uint8Array(stage1.length);
  const insertAfter = new Map();
  const insertBefore = new Map();
  let lineGroupsFolded = 0;
  let singleLinesSuppressed = 0;

  for (const idxs of tplBuckets.values()) {
    if (idxs.length < safeMinLineCount) continue;
    const firstIdx = idxs[0];
    const lastIdx = idxs[idxs.length - 1];
    const keepLast = stage1[lastIdx].raw !== stage1[firstIdx].raw;
    const keptCount = keepLast ? 2 : 1;
    const foldedInGroup = idxs.length - keptCount;
    if (foldedInGroup <= 0) continue;

    for (let k = 1; k < idxs.length; k++) {
      const idx = idxs[k];
      if (keepLast && idx === lastIdx) continue;
      suppressIdx[idx] = 1;
    }
    const marker = `... [×${foldedInGroup} similar lines folded]`;
    if (keepLast) {
      if (!insertBefore.has(lastIdx)) insertBefore.set(lastIdx, []);
      insertBefore.get(lastIdx).push(marker);
    } else {
      if (!insertAfter.has(firstIdx)) insertAfter.set(firstIdx, []);
      insertAfter.get(firstIdx).push(marker);
    }
    lineGroupsFolded += 1;
    singleLinesSuppressed += foldedInGroup;
  }

  const totalFoldedItems = blockSuppressedOccurrences + singleLinesSuppressed;
  const totalFoldedLines = blockSuppressedLines + singleLinesSuppressed;
  if (totalFoldedItems === 0) {
    return emptyResult;
  }

  const outLines = [];
  for (let i = 0; i < stage1.length; i++) {
    if (suppressIdx[i] === 1) continue;
    const pre = insertBefore.get(i);
    if (pre) {
      for (const m of pre) outLines.push(m);
    }
    outLines.push(stage1[i].raw);
    const post = insertAfter.get(i);
    if (post) {
      for (const m of post) outLines.push(m);
    }
  }

  const candidate = outLines.join("\n");
  const foldedBytes = Buffer.byteLength(candidate, "utf8");
  const savedBytes = rawBytes - foldedBytes;
  const meetsGuard =
    foldedBytes < rawBytes && (savedBytes >= safeMinSavedBytes || totalFoldedItems >= safeMinFoldedItems);
  if (!meetsGuard) {
    return emptyResult;
  }

  return {
    folded: true,
    text: candidate,
    rawBytes,
    foldedBytes,
    savedBytes,
    blockGroupsFolded,
    lineGroupsFolded,
    foldedLines: totalFoldedLines
  };
}

/** Strip ANSI CSI/OSC sequences and collapse carriage-return progress spinner overwrites */
export function stripAnsiAndProgress(text) {
  if (!text) return "";
  // Strip ANSI OSC and CSI escape sequences
  let clean = text
    .replace(/\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)/g, "")
    .replace(/\x1b\[[0-9;?]*[ -/]*[@-~]/g, "")
    .replace(/\x1b[@-Z\\-_]/g, "");

  // Normalize CRLF -> LF first, then resolve standalone \r progress bar overwrites
  clean = clean.replace(/\r\n/g, "\n");
  if (clean.includes("\r")) {
    clean = clean
      .split("\n")
      .map((line) => {
        if (!line.includes("\r")) return line;
        const parts = line.split("\r").filter((p) => p.length > 0);
        return parts.length > 0 ? parts[parts.length - 1] : "";
      })
      .join("\n");
  }
  return clean;
}

/** Sanitize diagnostic strings (rule IDs/patterns) against ANSI/control injection and UTF-16 surrogate splits */
function sanitizeDiagText(val, maxBytes = 80) {
  if (val === undefined || val === null) return "";
  let clean = stripAnsiAndProgress(String(val));
  if (typeof clean.toWellFormed === "function") {
    clean = clean.toWellFormed();
  }
  clean = clean.replace(/[\x00-\x1f\x7f-\x9f]/g, " ").replace(/\s+/g, " ").trim();
  return truncateUtf8Safe(clean, maxBytes);
}

function sanitizeWindowsSystemRoot(rawRoot) {
  if (typeof rawRoot !== "string") return "";
  const trimmed = rawRoot.trim().replace(/[\\/]+$/, "");
  if (!trimmed || trimmed.length > 260) return "";
  if (/[\x00-\x1f\x7f]/.test(trimmed)) return "";
  if (trimmed.startsWith("\\\\") || trimmed.includes("..")) return "";
  if (!/^[A-Za-z]:\\/.test(trimmed)) return "";
  return trimmed;
}

/**
 * Resolve a trusted Windows system binary under %SystemRoot% / %WINDIR% / C:\Windows,
 * preventing CWD executable/script planting when spawning system shells or utilities.
 */
export function resolveWindowsSystemExecutable(
  relPath,
  fallbackName,
  { env = process.env, existsSync = null } = {}
) {
  const roots = [];
  const pushRoot = (r) => {
    const clean = sanitizeWindowsSystemRoot(r);
    if (clean && !roots.some((x) => x.toLowerCase() === clean.toLowerCase())) {
      roots.push(clean);
    }
  };
  pushRoot(env?.SystemRoot);
  pushRoot(env?.SYSTEMROOT);
  pushRoot(env?.WINDIR);
  pushRoot(env?.windir);
  pushRoot(process.env.SystemRoot);
  pushRoot(process.env.WINDIR);
  pushRoot("C:\\Windows");

  const cleanRel = typeof relPath === "string" ? relPath.trim().replace(/^[\\/]+/, "") : "";
  if (!cleanRel) return fallbackName;

  for (const root of roots) {
    const candidate = path.win32.join(root, cleanRel);
    if (typeof existsSync === "function") {
      try {
        if (existsSync(candidate)) return candidate;
      } catch {}
    } else {
      return candidate;
    }
  }
  return fallbackName;
}

/**
 * Resolve a command name on Windows honoring per-directory PATHEXT precedence.
 * Returns the full path ONLY when the highest-priority match is a native `.exe`;
 * immediately returns `null` if an earlier PATH directory or extension matches a `.cmd`/`.bat`/`.ps1` shim
 * (preventing stale global `.exe` binaries later in PATH from hijacking local project shims).
 */
export function resolveWindowsExeOnPath(cmdName, cwd = process.cwd(), env = process.env) {
  if (!cmdName || typeof cmdName !== "string" || /[\r\n\0]/.test(cmdName)) return null;
  const hasSep = cmdName.includes("/") || cmdName.includes("\\");
  const tryFile = (p) => {
    try {
      return fs.existsSync(p) && fs.statSync(p).isFile() ? p : null;
    } catch {
      return null;
    }
  };

  const baseName = path.win32.basename(cmdName);
  const explicitExt = path.win32.extname(baseName).toLowerCase();
  const pathextRaw =
    env?.PATHEXT || env?.Pathext || ".COM;.EXE;.BAT;.CMD;.VBS;.VBE;.JS;.JSE;.WSF;.WSH;.MSC;.PS1";
  const exts = [];
  for (const rawExt of pathextRaw.split(";")) {
    const cleanExt = rawExt.trim().toLowerCase();
    if (!cleanExt) continue;
    const normExt = cleanExt.startsWith(".") ? cleanExt : `.${cleanExt}`;
    if (!exts.includes(normExt)) exts.push(normExt);
  }
  for (const mustExt of [".com", ".exe", ".bat", ".cmd", ".ps1"]) {
    if (!exts.includes(mustExt)) exts.push(mustExt);
  }

  const checkDirCandidate = (dirPath, name) => {
    const targetBase = path.join(dirPath, name);
    if (explicitExt && exts.includes(explicitExt)) {
      const exactHit = tryFile(targetBase);
      if (exactHit) {
        return { matched: true, exePath: explicitExt === ".exe" ? exactHit : null };
      }
      return { matched: false, exePath: null };
    }
    for (const ext of exts) {
      const hit = tryFile(`${targetBase}${ext}`);
      if (hit) {
        return { matched: true, exePath: ext === ".exe" ? hit : null };
      }
    }
    if (explicitExt) {
      const rawHit = tryFile(targetBase);
      if (rawHit) {
        return { matched: true, exePath: explicitExt === ".exe" ? rawHit : null };
      }
    }
    return { matched: false, exePath: null };
  };

  if (hasSep) {
    const resolved = path.resolve(cwd || process.cwd(), cmdName);
    const res = checkDirCandidate(path.dirname(resolved), path.basename(resolved));
    return res.matched ? res.exePath : null;
  }

  const pathEnv = env?.PATH || env?.Path || "";
  const searchDirs = [];
  const nodeBinDirs = ["node_modules/.bin"];
  void nodeBinDirs;
  for (const dir of pathEnv.split(";")) {
    const cleanDir = dir.trim().replace(/^"|"$/g, "");
    if (cleanDir) searchDirs.push(cleanDir);
  }
  for (const cleanDir of searchDirs) {
    const res = checkDirCandidate(cleanDir, cmdName);
    if (res.matched) {
      return res.exePath;
    }
  }
  return null;
}

/**
 * Parse a simple single command line into `{ bin, args }` for direct `shell: false` execution on Windows.
 * Handles PowerShell `''` escaped single quotes inside `'...'`, preserves UNC `\\server\share` inside `"..."`,
 * and resolves trailing backslash `"E:\repo\"` vs C-style `\"` accurately.
 */
export function tryParseSimpleCommand(cmd) {
  if (!cmd || typeof cmd !== "string") return null;
  const tokens = [];
  let i = 0;
  const len = cmd.length;
  while (i < len) {
    while (i < len && /\s/.test(cmd[i])) i++;
    if (i >= len) break;
    let tok = "";
    let hasContent = false;
    while (i < len && !/\s/.test(cmd[i])) {
      const ch = cmd[i];
      if (ch === "'") {
        hasContent = true;
        const openIdx = i;
        i++;
        let closed = false;
        while (i < len) {
          if (cmd[i] === "'") {
            if (i + 1 < len && cmd[i + 1] === "'") {
              // Empty `''` standalone token vs PowerShell escaped `''` inside `'don''t'` or `''''`
              if (i === openIdx + 1 && (i + 2 >= len || /\s/.test(cmd[i + 2]))) {
                i += 2;
                closed = true;
                break;
              }
              tok += "'";
              i += 2;
              continue;
            }
            i++;
            closed = true;
            break;
          }
          tok += cmd[i];
          i++;
        }
        if (!closed) return null;
      } else if (ch === '"') {
        hasContent = true;
        i++;
        let closed = false;
        while (i < len) {
          if (cmd[i] === '"') {
            // PowerShell doubled double-quotes (`"foo""bar"`) embed a literal `"` in PowerShell
            // but concatenate adjacent strings in POSIX shells; reject rather than silently dropping `"`.
            if (i + 1 < len && cmd[i + 1] === '"') {
              return null;
            }
            i++;
            closed = true;
            break;
          }
          tok += cmd[i];
          i++;
        }
        if (!closed) return null;
      } else {
        if (/[|;&<>`$()%!{}#\r\n\0]/.test(ch)) return null;
        tok += ch;
        hasContent = true;
        i++;
      }
    }
    if (hasContent) tokens.push(tok);
  }
  if (tokens.length === 0) return null;
  return { bin: tokens[0], args: tokens.slice(1) };
}

function hasSiblingPs1Script(exePath) {
  if (!exePath || typeof exePath !== "string") return false;
  const dir = path.dirname(exePath);
  const stem = path.basename(exePath, path.extname(exePath));
  if (!dir || !stem) return false;
  const ps1Path = path.join(dir, `${stem}.ps1`);
  try {
    return fs.existsSync(ps1Path) && fs.statSync(ps1Path).isFile();
  } catch {
    return false;
  }
}

function hasWindowsCrossShellHazard(innerCmd, targetCwd, env = process.env) {
  if (!innerCmd || typeof innerCmd !== "string") return false;
  let hasUnquotedComma = false;
  let hasStandaloneDoubleDash = false;
  let hasSingleQuotedDoubleQuote = false;
  let hasDoubledDoubleQuote = false;

  let i = 0;
  const len = innerCmd.length;
  while (i < len) {
    while (i < len && /\s/.test(innerCmd[i])) i++;
    if (i >= len) break;
    const tokStart = i;
    let tokHasQuote = false;
    while (i < len && !/\s/.test(innerCmd[i])) {
      const ch = innerCmd[i];
      if (ch === "'") {
        tokHasQuote = true;
        i++;
        while (i < len) {
          if (innerCmd[i] === "'") {
            if (i + 1 < len && innerCmd[i + 1] === "'") {
              i += 2;
              continue;
            }
            i++;
            break;
          }
          if (innerCmd[i] === '"') hasSingleQuotedDoubleQuote = true;
          i++;
        }
      } else if (ch === '"') {
        tokHasQuote = true;
        i++;
        while (i < len) {
          if (innerCmd[i] === '"') {
            if (i + 1 < len && innerCmd[i + 1] === '"') {
              hasDoubledDoubleQuote = true;
              i += 2;
              continue;
            }
            i++;
            break;
          }
          i++;
        }
      } else {
        if (ch === ",") hasUnquotedComma = true;
        i++;
      }
    }
    const rawTok = innerCmd.slice(tokStart, i);
    if (!tokHasQuote && rawTok === "--") {
      hasStandaloneDoubleDash = true;
    }
  }

  if (hasUnquotedComma || hasDoubledDoubleQuote) {
    return true;
  }
  if (hasStandaloneDoubleDash || hasSingleQuotedDoubleQuote) {
    const parsed = tryParseSimpleCommand(innerCmd);
    const exePath = parsed ? resolveWindowsExeOnPath(parsed.bin, targetCwd, env) : null;
    if (!parsed || !exePath) {
      return true;
    }
    if (hasStandaloneDoubleDash && !/\.exe$/i.test(parsed.bin) && hasSiblingPs1Script(exePath)) {
      return true;
    }
  }
  return false;
}

/**
 * Linear O(N) tokenizer for `git` / `git.exe` invocations with safe leading global options.
 * Supports `-C <path>`, `-C<path>`, `--no-pager`, `-P`, `--git-dir <path>` / `--git-dir=<path>`,
 * and `--work-tree <path>` / `--work-tree=<path>`.
 * Rejects unclosed quotes, unknown/unsafe leading flags (e.g. `-c`, `--exec-path`, `--paginate`,
 * `--help`, `--version`), and unquoted shell operators before the subcommand.
 */
export function parseGitSubcommand(cmd) {
  if (typeof cmd !== "string" || !cmd.trim()) return null;
  const len = cmd.length;
  let i = 0;

  const readToken = () => {
    while (i < len && /\s/.test(cmd[i])) i++;
    if (i >= len) return null;
    const start = i;
    let unquoted = "";
    let hasQuote = false;
    while (i < len && !/\s/.test(cmd[i])) {
      const ch = cmd[i];
      if (ch === '"' || ch === "'") {
        hasQuote = true;
        const quote = ch;
        i++;
        let closed = false;
        while (i < len) {
          if (quote === '"' && cmd[i] === "\\" && i + 1 < len) {
            const nxt = cmd[i + 1];
            if (nxt === '"' || nxt === "\\") {
              unquoted += nxt;
              i += 2;
              continue;
            }
          }
          if (cmd[i] === quote) {
            i++;
            closed = true;
            break;
          }
          unquoted += cmd[i];
          i++;
        }
        if (!closed) return { invalid: true };
      } else {
        if (/[|;&<>`$()\r\n\0]/.test(ch)) {
          if (i === start) return { operator: true };
          break;
        }
        unquoted += ch;
        i++;
      }
    }
    return {
      raw: cmd.slice(start, i),
      value: unquoted,
      hasQuote,
      start,
      end: i
    };
  };

  const first = readToken();
  if (!first || first.invalid || first.operator || first.hasQuote) return null;
  if (!/^git(?:\.exe)?$/i.test(first.value)) return null;

  const MAX_GLOBAL_OPTS = 16;
  for (let optionCount = 0; optionCount <= MAX_GLOBAL_OPTS; optionCount++) {
    const tok = readToken();
    if (!tok || tok.invalid || tok.operator) return null;

    if (!tok.hasQuote && (tok.value === "--no-pager" || tok.value === "-P")) {
      continue;
    }
    if (!tok.hasQuote && (tok.value === "-C" || tok.value === "--git-dir" || tok.value === "--work-tree")) {
      const arg = readToken();
      if (!arg || arg.invalid || arg.operator || !arg.value) return null;
      continue;
    }
    const startsQuoted = tok.raw.startsWith('"') || tok.raw.startsWith("'");
    if (
      !startsQuoted &&
      (/^--(?:git-dir|work-tree)=.+/.test(tok.value) || /^-C.+/.test(tok.value))
    ) {
      continue;
    }

    if (tok.hasQuote || tok.value.startsWith("-")) {
      return null;
    }

    if (!/^[a-z][a-z0-9-]*$/i.test(tok.value)) {
      return null;
    }

    return {
      subcommand: tok.value.toLowerCase(),
      subcommandStart: tok.start,
      subcommandEnd: tok.end,
      rest: cmd.slice(tok.end)
    };
  }

  return null;
}

const PKG_MANAGER_VALUE_FLAGS = new Set([
  "--prefix",
  "--cwd",
  "--dir",
  "--workspace",
  "--filter",
  "--loglevel"
]);
const PKG_MANAGER_BOOL_FLAGS = new Set([
  "--silent",
  "--workspaces",
  "--ws",
  "--workspace-root",
  "--recursive",
  "-r",
  "--if-present",
  "--no-audit",
  "--no-fund"
]);

/**
 * Linear O(N) tokenizer for `npm`/`pnpm`/`yarn`/`bun` invocations with safe leading options
 * (e.g. `--prefix <dir>`, `-C <dir>`, `--cwd <dir>`, `--dir <dir>`, `--workspace <pkg>`, `--filter <pkg>`).
 * Rejects unclosed quotes, unknown leading flags, missing option values, and shell operators before the subcommand.
 */
export function parsePkgManagerCommand(cmd) {
  if (typeof cmd !== "string" || !cmd.trim()) return null;
  const len = cmd.length;
  let i = 0;

  const readToken = () => {
    while (i < len && /\s/.test(cmd[i])) i++;
    if (i >= len) return null;
    const start = i;
    let unquoted = "";
    let hasQuote = false;
    while (i < len && !/\s/.test(cmd[i])) {
      const ch = cmd[i];
      if (ch === '"' || ch === "'") {
        hasQuote = true;
        const quote = ch;
        i++;
        let closed = false;
        while (i < len) {
          if (quote === "'" && cmd[i] === "'" && i + 1 < len && cmd[i + 1] === "'") {
            unquoted += "'";
            i += 2;
            continue;
          }
          if (quote === '"' && cmd[i] === "\\" && i + 1 < len) {
            if (cmd[i + 1] === "\\" && i + 2 < len && cmd[i + 2] === '"') {
              unquoted += "\\";
              i += 3;
              closed = true;
              break;
            }
            if (cmd[i + 1] === '"') {
              if (cmd.indexOf('"', i + 2) !== -1) {
                unquoted += '"';
                i += 2;
                continue;
              }
              unquoted += "\\";
              i += 2;
              closed = true;
              break;
            }
          }
          if (cmd[i] === quote) {
            i++;
            closed = true;
            break;
          }
          unquoted += cmd[i];
          i++;
        }
        if (!closed) return { invalid: true };
      } else {
        if (/[|;&<>`$()\r\n\0]/.test(ch)) {
          if (i === start) return { operator: true };
          break;
        }
        unquoted += ch;
        i++;
      }
    }
    return {
      raw: cmd.slice(start, i),
      value: unquoted,
      hasQuote,
      start,
      end: i
    };
  };

  const first = readToken();
  if (!first || first.invalid || first.operator || first.hasQuote) return null;
  const binMatch = /^(npm|pnpm|yarn|bun)(?:\.cmd|\.exe)?$/i.exec(first.value);
  if (!binMatch) return null;
  const manager = binMatch[1].toLowerCase();

  const consumeSafeLeadingOpts = (maxOpts = 16) => {
    for (let optCount = 0; optCount <= maxOpts; optCount++) {
      const tok = readToken();
      if (!tok || tok.invalid || tok.operator) return null;
      if (!tok.hasQuote && PKG_MANAGER_BOOL_FLAGS.has(tok.value)) {
        continue;
      }
      if (
        !tok.hasQuote &&
        (PKG_MANAGER_VALUE_FLAGS.has(tok.value) ||
          tok.value === "-C" ||
          ((manager === "pnpm" || manager === "bun") && tok.value === "-F"))
      ) {
        const arg = readToken();
        if (!arg || arg.invalid || arg.operator || !arg.value) return null;
        continue;
      }
      const startsQuoted = tok.raw.startsWith('"') || tok.raw.startsWith("'");
      if (
        !startsQuoted &&
        (/^--(?:prefix|cwd|dir|workspace|filter|loglevel)=.+/.test(tok.value) ||
          /^-C.+/.test(tok.value) ||
          ((manager === "pnpm" || manager === "bun") && /^-F.+/.test(tok.value)))
      ) {
        continue;
      }
      if (tok.hasQuote || tok.value.startsWith("-")) {
        return null;
      }
      return tok;
    }
    return null;
  };

  let tok = consumeSafeLeadingOpts(16);
  if (!tok) return null;

  // Support `yarn [--cwd dir] workspace <pkg> [run] <script>`
  if (manager === "yarn" && tok.value.toLowerCase() === "workspace") {
    const pkgTok = readToken();
    if (!pkgTok || pkgTok.invalid || pkgTok.operator || !pkgTok.value || pkgTok.value.startsWith("-")) {
      return null;
    }
    tok = consumeSafeLeadingOpts(8);
    if (!tok) return null;
  }

  const action = tok.value.toLowerCase();
  if (action === "run" || action === "run-script") {
    const scriptTok = consumeSafeLeadingOpts(8);
    if (!scriptTok || !/^[a-z0-9][a-z0-9:._-]*$/i.test(scriptTok.value)) return null;
    return {
      manager,
      action: "run",
      subcommand: scriptTok.value.toLowerCase(),
      subcommandStart: scriptTok.start,
      subcommandEnd: scriptTok.end,
      rest: cmd.slice(scriptTok.end)
    };
  }

  if (!/^[a-z0-9][a-z0-9:._-]*$/i.test(tok.value)) return null;
  return {
    manager,
    action,
    subcommand: action,
    subcommandStart: tok.start,
    subcommandEnd: tok.end,
    rest: cmd.slice(tok.end)
  };
}

/**
 * Returns true if the command contains shell pipelines, redirections, chaining,
 * subshells, newlines, NUL bytes, cmd.exe expansion/escape characters (`%`, `!`,
 * non-git-rev `^`), or PowerShell script blocks/splatting (`{`, `}`, leading `@` / `@(` / `@{`).
 * Prevents both shell injection and cross-shell semantic drift when rewriting via cli-filter.mjs.
 */
export function hasUnsafeShellSyntax(cmd) {
  if (!cmd || typeof cmd !== "string") return true;
  if (/[\r\n\0|;&<>`$()%!{}]/.test(cmd)) return true;
  // PowerShell splatting (`@var`), array/hash/here-string (`@(`, `@{`, `@"`, `@'`), or cmd `@echo`
  if (/(?:^|\s)@|@[({"']/.test(cmd)) return true;
  // Reject unquoted `#` (PowerShell / POSIX shell comment truncates subsequent arguments).
  // Do NOT treat `\` as escaping `"` inside double quotes: on Windows (PowerShell / cmd.exe),
  // `"C:\dir\"` closes the string at `\"`, so a trailing `#` is an unquoted comment.
  {
    let q = null;
    for (let i = 0; i < cmd.length; i++) {
      const ch = cmd[i];
      if (q) {
        if (ch === q) q = null;
      } else if (ch === "'" || ch === '"') {
        q = ch;
      } else if (ch === "#") {
        return true;
      }
    }
    if (q !== null) return true;
  }
  // Caret `^`: cmd.exe escape char. Only allow benign git parent-revspec suffixes (e.g. `git diff HEAD^`, `HEAD^1..HEAD`).
  if (cmd.includes("^")) {
    const gitParsed = parseGitSubcommand(cmd);
    if (!gitParsed || !["diff", "log", "show"].includes(gitParsed.subcommand)) return true;
    // Never allow `^` inside leading git global option arguments (e.g. `-C bad^dir`), only in revspecs after subcommand.
    if (cmd.slice(0, gitParsed.subcommandEnd).includes("^")) return true;
    const strippedGitRefs = gitParsed.rest.replace(/(?<=[A-Za-z0-9_.-])\^+(?:\d+)?(?=\s|\.\.|$)/g, "");
    if (strippedGitRefs.includes("^")) return true;
  }
  return false;
}

const LEADING_SAFE_CD_RE =
  /^(cd(?:\s+\/d)?\s+)("(?:[^"`$%()|;&<>!^{}@\0\r\n]+)"|'(?:[^'`$%()|;&<>!^{}@\0\r\n]+)'|[^\s"'`$%()|;&<>!^{}@#\0\r\n]+)(\s+&&\s+)([\s\S]+)$/i;
const TRAILING_STDERR_REDIRECT_RE = /^([\s\S]+?)\s+(2>&1)$/;

/**
 * Safely unwrap optional single leading `cd [/d] <safe_path> && ` and optional
 * single trailing `2>&1`. Rejects subshells, extra chaining, pipes, file redirects,
 * backticks, `$()`, NUL bytes, and unsafe cd targets.
 * Returns { cdPrefix, cdPath, innerCommand, hasStderrRedirect, trailingRedirect } or null.
 */
export function unwrapSafeCompoundCommand(commandLine) {
  if (!commandLine || typeof commandLine !== "string") return null;
  if (/[\r\n\0]/.test(commandLine)) return null;
  const trimmed = commandLine.trim();
  if (!trimmed) return null;

  let cdPrefix = "";
  let cdPath = null;
  let rest = trimmed;

  const cdMatch = LEADING_SAFE_CD_RE.exec(trimmed);
  if (cdMatch) {
    const rawTarget = cdMatch[2];
    let unquoted = rawTarget;
    if (
      (rawTarget.startsWith('"') && rawTarget.endsWith('"')) ||
      (rawTarget.startsWith("'") && rawTarget.endsWith("'"))
    ) {
      unquoted = rawTarget.slice(1, -1);
    }
    if (!unquoted.trim()) return null;
    // Reject `cd -` / `cd "-"` (depends on shell OLDPWD) or unknown cd flags
    if (unquoted.startsWith("-")) return null;
    // Reject `cd ~otheruser` (only `~`, `~/...`, `~\...` are safely expanded)
    if (unquoted.startsWith("~") && unquoted !== "~" && !unquoted.startsWith("~/") && !unquoted.startsWith("~\\")) {
      return null;
    }
    // Reject bare `cd /d && ...` (backtracked flag with no target) or Windows glued `cd /dC:\x` / `cd /d\foo`
    if (
      unquoted.toLowerCase() === "/d" ||
      /^\/d(?:[A-Za-z]:|\\)/i.test(unquoted) ||
      (process.platform === "win32" && /^\/d[^/]/i.test(unquoted))
    ) {
      return null;
    }
    cdPrefix = `${cdMatch[1]}${rawTarget}${cdMatch[3]}`;
    cdPath = unquoted;
    rest = cdMatch[4].trim();
  }

  let innerCommand = rest;
  let hasStderrRedirect = false;
  let trailingRedirect = "";

  const redirMatch = TRAILING_STDERR_REDIRECT_RE.exec(rest);
  if (redirMatch) {
    innerCommand = redirMatch[1].trim();
    hasStderrRedirect = true;
    trailingRedirect = " 2>&1";
  }

  if (!innerCommand || hasUnsafeShellSyntax(innerCommand)) {
    return null;
  }

  return {
    cdPrefix,
    cdPath,
    innerCommand,
    hasStderrRedirect,
    trailingRedirect
  };
}

const SKIP_FLAGS_RE =
  /(?:^|\s)(?:--help|-h|--version|-V|--watch|-w|--ui|--interactive|-i|--json|--porcelain(?:=\S+)?|--short|-s|--stat|--numstat|--shortstat|--name-only|--name-status|--format(?:=\S+)?|--pretty(?:=\S+)?|--reporter(?:=|\s+)json|(?:--output|-o)(?:=|\s+)(?:json|yaml|jsonpath\S*|go-template\S*)|-o(?:json|yaml))(?=\s|$)/;

/** Rule 1: git status */
function filterGitStatus(combined, exitCode) {
  if (exitCode !== 0) return combined;
  const lines = combined.split("\n");
  const keep = [];
  for (const raw of lines) {
    const t = raw.trim();
    if (!t) continue;
    // Drop verbose git hint lines
    if (/^\(use "git /i.test(t)) continue;
    if (/^no changes added to commit/i.test(t)) continue;
    if (/^nothing added to commit but untracked/i.test(t)) continue;
    keep.push(raw.trimEnd());
  }
  return keep.join("\n");
}

function parseGitDiffPath(line) {
  if (!line || line.length > 1024) return "";
  const rest = line.slice(11).trim();
  if (!rest) return "";
  const readToken = (str, start, isSecond = false) => {
    let i = start;
    while (i < str.length && str[i] === " ") i++;
    if (i >= str.length) return null;
    if (str[i] === '"') {
      let j = i + 1;
      let val = "";
      while (j < str.length) {
        if (str[j] === "\\" && j + 1 < str.length) {
          val += str[j] + str[j + 1];
          j += 2;
          continue;
        }
        if (str[j] === '"') {
          return { val, next: j + 1 };
        }
        val += str[j];
        j++;
      }
      return { val, next: j };
    }
    if (isSecond) {
      return { val: str.slice(i), next: str.length };
    }
    const nextQuoteB = str.indexOf(' "b/', i);
    if (nextQuoteB !== -1) return { val: str.slice(i, nextQuoteB), next: nextQuoteB + 1 };
    const nextPlainB = str.indexOf(" b/", i);
    if (nextPlainB !== -1) return { val: str.slice(i, nextPlainB), next: nextPlainB + 1 };
    const sp = str.indexOf(" ", i);
    if (sp === -1) return { val: str.slice(i), next: str.length };
    return { val: str.slice(i, sp), next: sp + 1 };
  };
  const first = readToken(rest, 0, false);
  if (!first) return rest;
  const second = readToken(rest, first.next, true);
  const chosen = second && second.val ? second.val : first.val;
  return chosen.replace(/^[ab]\//, "").trim();
}

function isLikelyGitDiffHeaderFollowup(nextLine) {
  if (typeof nextLine !== "string") return false;
  return (
    nextLine.startsWith("index ") ||
    nextLine.startsWith("new file mode ") ||
    nextLine.startsWith("deleted file mode ") ||
    nextLine.startsWith("old mode ") ||
    nextLine.startsWith("new mode ") ||
    nextLine.startsWith("rename from ") ||
    nextLine.startsWith("copy from ") ||
    nextLine.startsWith("Binary files ") ||
    nextLine.startsWith("similarity index ") ||
    nextLine.startsWith("--- ")
  );
}

/** Rule 2: git diff (3-stage context-preserving filter: lossless within budget -> 1-line ctx -> compact +/-; honors -U/--unified/-W/--word-diff & mailbox patches) */
function filterGitDiff(combined, exitCode, ctx = {}) {
  if (exitCode !== 0) return combined;
  const cmdStr = String(ctx?.command || "");
  const hasExplicitContextFlag =
    /(?:^|\s)(?:-U\s*\d+|--unified(?:=\d+)?|-W|--function-context|--word-diff(?:=\S+)?)(?=\s|$)/.test(cmdStr);
  const isWordDiffCmd = /(?:^|\s)--word-diff(?:=\S+)?(?=\s|$)/.test(cmdStr);

  const lines = combined.replace(/\r\n/g, "\n").split("\n");
  const files = [];
  const mailboxSubjects = [];
  let curFile = null;
  let inHunk = false;
  let inCommitMsg = false;
  let pendingFromSha = "";
  const entries = [];

  for (let idx = 0; idx < lines.length; idx++) {
    const line = lines[idx];
    // Git can warn about line endings or a missing object even on a successful diff.
    if ((!isWordDiffCmd || !inHunk) && /^(?:warning|error|fatal):/i.test(line)) {
      entries.push({ text: line, kind: "meta" });
      continue;
    }
    const fromMatch = /^From ([0-9a-f]{40})\s/.exec(line);
    if (fromMatch) {
      inHunk = false;
      inCommitMsg = true;
      pendingFromSha = fromMatch[1].slice(0, 8);
      continue;
    }
    if (inCommitMsg) {
      if (line === "---") {
        inCommitMsg = false;
        continue;
      }
      const subjMatch = /^Subject:\s*(.+)$/i.exec(line);
      if (subjMatch && mailboxSubjects.length < 10) {
        mailboxSubjects.push(`${pendingFromSha || "commit"} ${subjMatch[1].trim().slice(0, 100)}`);
        continue;
      }
      if (!line.startsWith("diff --git ") || !isLikelyGitDiffHeaderFollowup(lines[idx + 1])) {
        continue;
      }
      inCommitMsg = false;
    }

    if (line.startsWith("diff --git ")) {
      inHunk = false;
      const name = parseGitDiffPath(line) || line.slice(11);
      curFile = { name, added: 0, removed: 0 };
      files.push(curFile);
      entries.push({ text: `=== ${name}`, kind: "file" });
      continue;
    }
    if (!inHunk && (line.startsWith("index ") || line.startsWith("--- ") || line.startsWith("+++ "))) {
      continue;
    }
    if (line.startsWith("@@ ")) {
      inHunk = true;
      entries.push({ text: line, kind: "hunk" });
      continue;
    }
    if (!inHunk) {
      if (
        line.startsWith("new file mode ") ||
        line.startsWith("deleted file mode ") ||
        line.startsWith("old mode ") ||
        line.startsWith("new mode ") ||
        line.startsWith("Binary files ") ||
        line.startsWith("rename from ") ||
        line.startsWith("rename to ") ||
        line.startsWith("copy from ") ||
        line.startsWith("copy to ")
      ) {
        entries.push({ text: line, kind: "meta" });
      }
      continue;
    }

    // Inside hunk
    if (line === "-- " && (lines[idx + 1] === undefined || /^\d+\.\d+/.test(lines[idx + 1].trim()))) {
      inHunk = false;
      continue;
    }
    const openAdd = line.indexOf("{+");
    const hasWordAdd = openAdd !== -1 && line.indexOf("+}", openAdd + 2) !== -1;
    const openDel = line.indexOf("[-");
    const hasWordDel = openDel !== -1 && line.indexOf("-]", openDel + 2) !== -1;
    if (hasWordAdd || hasWordDel) {
      if (curFile && hasWordAdd) curFile.added += 1;
      if (curFile && hasWordDel) curFile.removed += 1;
      entries.push({ text: line, kind: "change" });
      continue;
    }
    if (!isWordDiffCmd) {
      if (line.startsWith("+")) {
        if (curFile) curFile.added += 1;
        entries.push({ text: line, kind: "change" });
        continue;
      }
      if (line.startsWith("-")) {
        if (curFile) curFile.removed += 1;
        entries.push({ text: line, kind: "change" });
        continue;
      }
    }
    if (line.startsWith(" ") || line === "" || line.startsWith("\\ No newline") || isWordDiffCmd) {
      entries.push({ text: line, kind: "context" });
    }
  }

  if (files.length === 0) return combined;

  const headerLines = [];
  if (mailboxSubjects.length > 0) {
    headerLines.push(`Patches: ${mailboxSubjects.length}`);
    for (const s of mailboxSubjects) headerLines.push(`  ${s}`);
  }
  headerLines.push(
    `Files changed: ${files.length}`,
    ...files.slice(0, 40).map((f) => `  ${f.name} (+${f.added} / -${f.removed})`),
    ...(files.length > 40 ? [`  ... (+${files.length - 40} more files)`] : []),
    ""
  );
  const summaryHeader = headerLines.join("\n");

  const effectiveMaxBytes =
    Number.isFinite(ctx?.maxBytes) && ctx.maxBytes > 0 ? ctx.maxBytes : MAX_FILTERED_OUTPUT_BYTES;
  const headerBytes = Buffer.byteLength(summaryHeader, "utf8");
  const hunkBudget = Math.max(800, effectiveMaxBytes - headerBytes - 180);
  const ctxHint = ctx?.sourceId ? `ctx_search(sourceId:"${ctx.sourceId}")` : "ctx_search";
  const omitted = `\n... [middle diff lines omitted; narrow with 'git diff -- <file>' or ${ctxHint}] ...\n`;

  // Stage 1: Lossless within budget (100% of context lines preserved)
  const allLines = entries.map((e) => e.text);
  const allText = allLines.join("\n");
  if (Buffer.byteLength(allText, "utf8") <= hunkBudget) {
    return `${summaryHeader}${allText}`;
  }

  // Stage 2: Over budget + explicit context flag (-U/--unified/-W/--word-diff) -> preserve context, cap to budget
  if (hasExplicitContextFlag) {
    if (Array.isArray(ctx?.notes)) ctx.notes.push("context-preserved, capped");
    return summaryHeader + truncateHeadTailUtf8Safe(allText, hunkBudget, omitted);
  }

  // Stage 3a: Ordinary over-budget diff -> keep 1 line of context before/after every changed line
  const keepCtx1 = new Array(entries.length).fill(false);
  for (let i = 0; i < entries.length; i++) {
    if (entries[i].kind !== "context") {
      keepCtx1[i] = true;
    }
    if (entries[i].kind === "change") {
      if (i > 0 && entries[i - 1].kind === "context") keepCtx1[i - 1] = true;
      if (i + 1 < entries.length && entries[i + 1].kind === "context") keepCtx1[i + 1] = true;
    }
  }
  const ctx1Lines = [];
  let droppedForCtx1 = 0;
  for (let i = 0; i < entries.length; i++) {
    if (keepCtx1[i]) ctx1Lines.push(entries[i].text);
    else droppedForCtx1 += 1;
  }
  const ctx1Text = ctx1Lines.join("\n");
  if (Buffer.byteLength(ctx1Text, "utf8") <= hunkBudget) {
    if (droppedForCtx1 > 0 && Array.isArray(ctx?.notes)) ctx.notes.push("context trimmed to 1 line");
    return `${summaryHeader}${ctx1Text}`;
  }

  // Stage 3b: Still over budget -> compact +/- hunks only
  const compactLines = entries.filter((e) => e.kind !== "context").map((e) => e.text);
  if (Array.isArray(ctx?.notes)) ctx.notes.push("context compacted");
  return summaryHeader + truncateHeadTailUtf8Safe(compactLines.join("\n"), hunkBudget, omitted);
}

/** Rule 3: git log */
function filterGitLog(combined, exitCode, ctx) {
  if (exitCode !== 0) return combined;
  if (Buffer.byteLength(combined, "utf8") <= ctx.inputBudget) return combined;
  const lines = combined.split("\n").map((l) => l.trimEnd()).filter(Boolean);
  // Compact full multi-line commit blocks into concise single-line entries when default format was used
  const commits = [];
  let commitIndex = -1;
  let curHash = "";
  let curAuthor = "";
  let curDate = "";
  let curMsg = "";
  const flush = () => {
    if (!curHash) return;
    commits[commitIndex] = `${curHash.slice(0, 8)} ${curDate ? `[${curDate}] ` : ""}${curAuthor ? `<${curAuthor}> ` : ""}${curMsg}`.trim();
    curHash = "";
    curAuthor = "";
    curDate = "";
    curMsg = "";
  };
  let sawCommitHeader = false;
  for (const line of lines) {
    if (/^(?:warning|error|fatal):/i.test(line)) {
      commits.push(line);
      continue;
    }
    const cm = /^commit\s+([0-9a-f]{7,40})/i.exec(line);
    if (cm) {
      sawCommitHeader = true;
      flush();
      curHash = cm[1];
      // A Git diagnostic can arrive between the SHA and any metadata line.
      // Reserve the summary's position so later warnings stay in stream order.
      commitIndex = commits.length;
      commits.push("");
      continue;
    }
    if (sawCommitHeader) {
      if (line.startsWith("Author:")) {
        curAuthor = line.slice(7).replace(/<[^>]+>/, "").trim().slice(0, 24);
      } else if (line.startsWith("Date:")) {
        curDate = line.slice(5).trim().slice(0, 16);
      } else if (!curMsg && line.trim()) {
        curMsg = line.trim().slice(0, 100);
      }
    }
  }
  flush();
  return sawCommitHeader ? commits.join("\n") : combined;
}

// Find a run of identical lines, or lines with one consecutive numeric counter.
// Any other value change ends the run so that the exceptional line remains visible.
function repeatedRunEnd(lines, start) {
  const first = lines[start];
  const second = lines[start + 1];
  let end = start + 1;
  if (second === undefined) return end;
  if (first === second) {
    while (lines[end] === first) end++;
    return end;
  }
  const left = first.split(/(\d+)/);
  const right = second.split(/(\d+)/);
  if (left.length !== right.length) return end;
  const counter = left.findIndex((part, i) => part !== right[i]);
  if (counter < 0 || counter % 2 === 0) return end;
  const initial = Number(left[counter]);
  if (!Number.isSafeInteger(initial)) return end;
  const prefix = left.slice(0, counter).join("");
  const suffix = left.slice(counter + 1).join("");
  const width = left[counter].length;
  while (end < lines.length) {
    const value = String(initial + (end - start)).padStart(width, "0");
    if (lines[end] !== prefix + value + suffix) break;
    end++;
  }
  return end;
}

const PASS_REPORTER_LINE = /^\s*(?:TAP version \d+$|# Subtest: |ok \d+(?:\s+-\s|$)|[✔✓]\s+.*\([\d.]+\s*(?:ms|s)\)\s*$|--- PASS: |PASS\s+\S+\.(?:[cm]?[jt]sx?|py)\b|test \S+ \.\.\. ok$|---$|\.\.\.$|\d+\.\.\d+$)/;
const TAP_TEST_METADATA = /^\s+(?:duration_ms:\s+[\d.]+|type:\s+['"]?(?:test|suite)['"]?)\s*$/;

export function compactPassingTestOutput(text, maxBytes, maxChars = maxBytes) {
  const fits = value => value.length <= maxChars && Buffer.byteLength(value, "utf8") <= maxBytes;
  if (fits(text)) return text;
  const lines = text.split(/\r?\n/).filter(line => line.trim());
  const header = `PASS (exit 0) — ${lines.length} raw lines compacted:\n`;
  if (!fits(header)) return truncateUtf8Safe(header.slice(0, maxChars), maxBytes);
  const withoutReporter = lines.filter(line =>
    !(PASS_REPORTER_LINE.test(line) || TAP_TEST_METADATA.test(line)) ||
    isTapDirectiveResultLine(line) || /\bwarn(?:ing)?\b/i.test(line) || isFailureAnchorLine(line)
  );
  const diagnostics = withoutReporter.length ? withoutReporter : lines;
  let body = diagnostics.join("\n");
  if (fits(header + body)) return header + body;

  const kept = [];
  for (let start = 0; start < diagnostics.length;) {
    const end = isTapDirectiveResultLine(diagnostics[start]) ? start + 1 : repeatedRunEnd(diagnostics, start);
    if (end - start >= 4) {
      kept.push(diagnostics[start], `... [${end - start - 2} repeated lines omitted] ...`, diagnostics[end - 1]);
    } else {
      kept.push(...diagnostics.slice(start, end));
    }
    start = end;
  }
  body = kept.join("\n");
  if (fits(header + body)) return header + body;

  // Keep TAP reasons, warnings and final counts visible even when unique diagnostics overflow.
  const summaries = [];
  const other = [];
  for (const line of kept) {
    if (TEST_TOTAL_LINE.test(line) || isTapDirectiveResultLine(line) || /\bwarn(?:ing)?\b/i.test(line) || isFailureAnchorLine(line)) summaries.push(line);
    else other.push(line);
  }
  const marker = "\n... [middle output omitted] ...\n";
  const availableBytes = maxBytes - Buffer.byteLength(header, "utf8");
  const availableChars = maxChars - header.length;
  const otherText = other.join("\n");
  const summary = truncateHeadTailUtf8Safe(
    summaries.join("\n"),
    Math.max(Math.floor(availableBytes / 2), availableBytes - Buffer.byteLength(otherText, "utf8") - (other.length ? 1 : 0)),
    marker,
    Math.max(Math.floor(availableChars / 2), availableChars - otherText.length - (other.length ? 1 : 0))
  );
  const tail = summary && other.length ? "\n" + summary : summary;
  body = truncateHeadTailUtf8Safe(otherText, availableBytes - Buffer.byteLength(tail, "utf8"), marker, availableChars - tail.length);
  return header + body + tail;
}

/** Rule 4: test runners (node --test, npm/pnpm/yarn test, vitest, jest, pytest, go test, cargo test) */
function filterTestRunner(combined, exitCode, ctx) {
  if (exitCode === 0) return compactPassingTestOutput(combined, ctx.maxBytes);
  const lines = combined.split("\n").map((l) => l.trimEnd());

  // Failing run: strip pure passing check lines, keep all failure blocks, assertions, stacks & summary
  const passNoiseRe = /^\s*(?:✔|✓|ok\s+\d+|PASS\s+|test\s+\S+\s+\.\.\.\s+ok\s*$|---\s+PASS:|passed\b.*\[100%\]|\.\s*$)/i;
  const kept = [];
  for (const line of lines) {
    if (passNoiseRe.test(line) && !isTapDirectiveResultLine(line)) continue;
    kept.push(line);
  }
  const collapsed = kept.join("\n").replace(/\n{3,}/g, "\n\n").trim();
  return collapsed || combined;
}

const BUILD_MILESTONE = /built in|compiled|finished|done in|succeeded|bundle|dist\//i;
const BUILD_OMISSION = "\n... [middle build output omitted] ...\n";

function isCommandDiagnostic(line) {
  return /\b(?:warn(?:ing)?s?|deprecated|fallback|falling back|vulnerabilit(?:y|ies)|CrashLoopBackOff|OOMKilled|ImagePullBackOff|Unhealthy)\b/i.test(line) ||
    isFailureAnchorLine(line, { includeTimeout: true });
}

// An exit-zero command can still report operational problems. Keep both ends,
// the diagnostic's following detail, and tool-specific summaries in their original order.
function selectCommandEvidence(text, exitCode, ctx, summaryLine) {
  if (exitCode !== 0 || Buffer.byteLength(text, "utf8") <= ctx.inputBudget) return text;
  const lines = text.split("\n").filter(line => line.trim());
  const diagnostics = lines.map(isCommandDiagnostic);
  const essential = (line, i) => i === 0 || i === lines.length - 1 || diagnostics[i] || diagnostics[i - 1];
  const highlights = lines.filter((line, i) => essential(line, i) || summaryLine.test(line)).join("\n");
  if (highlights === [lines[0], lines.at(-1)].join("\n")) return text;
  if (Buffer.byteLength(highlights, "utf8") <= ctx.maxBytes) return highlights;
  return diagnostics.includes(true) ? lines.filter(essential).join("\n") : highlights;
}

function selectPassingBuildOutput(text, maxBytes, maxChars = maxBytes) {
  const fits = value => value.length <= maxChars && Buffer.byteLength(value, "utf8") <= maxBytes;
  if (fits(text)) return text;

  const lines = text.split("\n").filter(line => line.trim());
  const last = lines.length - 1;
  const lastMilestone = lines.findLastIndex(line => BUILD_MILESTONE.test(line));
  const diagnostic = lines.map(isCommandDiagnostic);
  const keepDetail = i => diagnostic[i] || diagnostic[i - 1];
  const highlights = lines.filter((line, i) => keepDetail(i) || BUILD_MILESTONE.test(line) || i === last);
  const header = `OK (exit 0) — ${lines.length} raw lines compacted:\n`;
  const summary = header + highlights.join("\n");
  if (highlights.length > 1 && fits(summary)) return summary;

  // A flood of compiled assets must not crowd out a warning. Keep the build
  // verdict even when stderr warnings are appended after the final stdout line.
  if (!diagnostic.includes(true)) return lastMilestone >= 0 ? highlights.join("\n") : text;
  const diagnostics = lines.filter((line, i) => keepDetail(i) || i === lastMilestone || i === last);
  const body = diagnostics.join("\n");
  return fits(header + body) ? header + body : body;
}

function fitBuildOutputEnds(text, maxBytes, maxChars = maxBytes) {
  if (maxBytes <= 0 || maxChars <= 0) return "";
  if (text.length <= maxChars && Buffer.byteLength(text, "utf8") <= maxBytes) return text;
  // In a batch, a successful check may have only a single line's worth of space.
  // Spend it on the first diagnostic and the verdict, including a visible gap.
  const marker = Math.min(maxBytes, maxChars) >= 240 ? BUILD_OMISSION : "...";
  if (Math.min(maxBytes, maxChars) < marker.length + 2) {
    return truncateUtf8Safe(text.slice(0, maxChars).replace(/[\uD800-\uDBFF]$/, ""), maxBytes);
  }
  return joinUtf8Ends(text, maxBytes - marker.length, maxChars - marker.length, marker, 0.5);
}

export function compactPassingBuildOutput(text, maxBytes, maxChars = maxBytes) {
  const selected = selectPassingBuildOutput(text, maxBytes, maxChars);
  return fitBuildOutputEnds(selected, maxBytes, maxChars);
}

/** Rule 5: build / lint / typecheck */
function filterBuildLint(combined, exitCode, ctx) {
  if (exitCode === 0) return selectPassingBuildOutput(combined, ctx.maxBytes);
  if (Buffer.byteLength(combined, "utf8") <= ctx.inputBudget) return combined;
  const lines = combined.split("\n").map((l) => l.trimEnd()).filter((l) => l.trim().length > 0);

  // On failure: deduplicate repeated lines & strip progress noise while preserving all errors + context
  const progressRe = /^\s*(?:Compiling\s+|Downloading\s+|Updating\s+|Checking\s+|Fetching\s+|transforming\s*\(|rendering chunks|computing gzip)/i;
  const kept = [];
  for (const l of lines) {
    if (progressRe.test(l) && !isCommandDiagnostic(l)) continue;
    if (kept[kept.length - 1] === l) continue;
    kept.push(l);
  }
  return kept.join("\n");
}

/** Rule 6: package install */
function filterPkgInstall(combined, exitCode, ctx) {
  const withoutFunding = combined.split("\n").filter(line => !/^\s*\d+ packages? (?:are|is) looking for funding\s*$/i.test(line)).join("\n");
  return selectCommandEvidence(withoutFunding, exitCode, ctx, /added|removed|changed|audited|up to date|done in|installed|successfully|resolved|packages/i);
}

/** Rule 7: docker build */
function filterDockerBuild(combined, exitCode, ctx) {
  return selectCommandEvidence(combined, exitCode, ctx, /^#\d+\s+\[|naming to|exporting to image|FINISHED|Successfully built|Successfully tagged/i);
}

/** Rule 8: GitHub CLI (gh pr view/diff/checks, gh run view, gh issue view) */
function filterGhCli(combined, exitCode, ctx = {}) {
  if (exitCode !== 0) return combined;
  const rawCmdStr = String(ctx?.command || "").trim();
  const unwrapped = rawCmdStr ? unwrapSafeCompoundCommand(rawCmdStr) : null;
  const cmdStr = unwrapped ? unwrapped.innerCommand : rawCmdStr;
  const isPrDiffCmd = /^gh(?:\.exe)?\s+pr\s+diff(?:\s|$)/i.test(cmdStr);
  const head512 = combined.replace(/\r\n/g, "\n").slice(0, 512).trimStart();
  const startsLikeDiff =
    /^diff --git /.test(head512) || /^From [0-9a-f]{40}\s/.test(head512);
  if (isPrDiffCmd || startsLikeDiff) {
    return filterGitDiff(combined, exitCode, ctx);
  }
  const importantRe =
    /(?:^(?:title|state|author|labels|assignees|reviewers|projects|milestone|number|url|branch|head|base|status|conclusion|workflow|job|step|checks?):|\b(?:FAIL|FAILED|ERROR|WARN|WARNING|CANCELLED|TIMED_OUT|SKIPPED|PENDING|PASS|PASSED|SUCCESS)\b|[✓✔✘×✗])/i;
  return selectCommandEvidence(combined, exitCode, ctx, importantRe);
}

/** Rule 9: Kubernetes CLI (kubectl logs/describe/get) */
function filterKubectl(combined, exitCode, ctx) {
  if (Buffer.byteLength(combined, "utf8") <= ctx.inputBudget) return combined;
  const lines = combined.split("\n").map((l) => l.trimEnd());
  const nonEmpty = lines.filter((l) => l.trim().length > 0);

  // Collapse consecutive identical lines first
  const deduped = [];
  let repeatCount = 0;
  for (let i = 0; i < nonEmpty.length; i++) {
    const line = nonEmpty[i];
    if (deduped.length > 0 && deduped[deduped.length - 1] === line) {
      repeatCount += 1;
      continue;
    }
    if (repeatCount > 0) {
      deduped.push(`  ... [repeated ${repeatCount}x]`);
      repeatCount = 0;
    }
    deduped.push(line);
  }
  if (repeatCount > 0) deduped.push(`  ... [repeated ${repeatCount}x]`);

  if (exitCode !== 0) {
    return deduped.join("\n");
  }

  const probeNoiseRe = /(?:kube-probe|GET\s+\/(?:healthz|livez|readyz|metrics)\b).*\s200\b/i;
  const cleaned = deduped.filter(l => !probeNoiseRe.test(l) || isCommandDiagnostic(l));
  return selectCommandEvidence(cleaned.join("\n"), 0, ctx, /(?:kube-probe|ErrImagePull|Evicted|BackOff|Pending|Terminating|Events:|Conditions:|Status:|State:|Restart Count:)/i);
}

/** Rule 10: Terraform (terraform plan/apply/validate) */
function filterTerraform(combined, exitCode, ctx) {
  const lines = combined.split("\n").map((l) => l.trimEnd());
  const refreshNoiseRe =
    /^\s*\S+:\s+(?:Refreshing state|Reading\.\.\.|Read complete after|Still reading|Still creating|Still modifying|Still destroying)\b/i;

  const withoutRefresh = lines.filter(l => !refreshNoiseRe.test(l) || isCommandDiagnostic(l)).join("\n");
  const keepRe =
    /(?:^\s*#\s+\S+\s+(?:will be|must be|has changed|is tainted)|^\s*[+\-~!]\s+(?:resource|module|data)|^Plan:|^Apply complete!|^Destroy complete!|^No changes\.|^Success!|^Outputs:|^(?:│\s*)?(?:Error|Warning):|^[╷╵])/i;
  return selectCommandEvidence(withoutRefresh, exitCode, ctx, keepRe);
}

/** Rule 11: Playwright test runner */
function filterPlaywright(combined, exitCode, ctx) {
  const lines = combined.split("\n").map((l) => l.trimEnd());
  const passLineRe = /^\s*(?:✓|✔|ok\s+\d+)\s+\d+\s+\[[^\]]+\]/i;
  const kept = lines.filter((line) => !passLineRe.test(line) || isTapDirectiveResultLine(line));
  const collapsed = kept.join("\n").replace(/\n{3,}/g, "\n\n").trim();
  if (exitCode === 0) return compactPassingTestOutput(collapsed || combined, ctx.maxBytes);
  return collapsed || combined;
}

/** Apply a declarative project rule from .agy-dart/filters.json */
function filterDeclarativeRule(ruleDef, combined, exitCode, ctx = {}) {
  const rawLines = combined.split("\n").map((l) => l.trimEnd());
  const nonEmpty = rawLines.filter((l) => l.trim().length > 0);
  if (nonEmpty.length === 0) return combined;

  const testLine = (re, line) =>
    re.test(line.length > MAX_CUSTOM_REGEX_LINE_CHARS ? line.slice(0, MAX_CUSTOM_REGEX_LINE_CHARS) : line);

  const isFail = exitCode !== 0;
  let stderrLineSet = null;
  if (isFail && typeof ctx?.cleanedStderr === "string" && ctx.cleanedStderr.trim()) {
    stderrLineSet = new Set(
      ctx.cleanedStderr
        .split("\n")
        .map((l) => l.trimEnd())
        .filter((l) => l.trim().length > 0)
    );
  }
  const isProtectedErrorLine = (line) =>
    isFail && ((stderrLineSet && stderrLineSet.has(line)) || FAIL_ERROR_LINE_RE.test(line));

  const t0 = performance.now();
  let timedOut = false;
  const survived = [];
  const keepMatchedLines = [];
  const protectedErrorLines = [];

  for (let idx = 0; idx < nonEmpty.length; idx++) {
    const l = nonEmpty[idx];
    if ((l.length >= 256 || (idx & 15) === 15) && performance.now() - t0 > MAX_CUSTOM_FILTER_MS) {
      timedOut = true;
      break;
    }
    const protectedErr = isProtectedErrorLine(l);
    // Single-pass evaluation: test `keep` at most once per line and skip `drop` when `keep` or failure-protection applies
    const keepHit = ruleDef.keep ? testLine(ruleDef.keep, l) : false;
    if (protectedErr) {
      survived.push(l);
      protectedErrorLines.push(l);
      if (keepHit) keepMatchedLines.push(l);
      continue;
    }
    if (keepHit) {
      survived.push(l);
      keepMatchedLines.push(l);
      continue;
    }
    if (ruleDef.drop) {
      if (l.length >= 256 && performance.now() - t0 > MAX_CUSTOM_FILTER_MS) {
        timedOut = true;
        break;
      }
      if (testLine(ruleDef.drop, l)) {
        continue;
      }
    }
    survived.push(l);
  }

  const protectedErrorSet = isFail && protectedErrorLines.length > 0 ? new Set(protectedErrorLines) : null;
  let kept;
  if (timedOut) {
    // Fail-open to bounded head/tail snapshot if a custom regex approaches wall-clock budget across many lines
    kept = nonEmpty;
  } else if (ruleDef.keep) {
    if (keepMatchedLines.length > 0) {
      if (protectedErrorSet) {
        // Never allow untrusted custom `keep`/`drop` rules to silently swallow crash/error diagnostics on failure
        const keepSet = new Set(keepMatchedLines);
        kept = survived.filter((l) => keepSet.has(l) || protectedErrorSet.has(l));
      } else {
        kept = keepMatchedLines;
      }
    } else if (isFail) {
      // Never swallow an unexpected crash/error if keep pattern didn't match; let head + protectedErrors + tail apply below
      kept = survived;
    } else {
      kept = survived.slice(-Math.min(20, ruleDef.maxLines));
    }
  } else {
    kept = survived;
  }

  const maxLines = ruleDef.maxLines;
  if (kept.length > maxLines) {
    if ((isFail && (ruleDef.preserveTailOnFail || ruleDef.custom || protectedErrorLines.length > 0)) || timedOut) {
      const headCount = Math.max(1, Math.floor(maxLines * 0.35));
      const tailCount = Math.max(1, maxLines - headCount);
      const headSlice = kept.slice(0, headCount);
      const tailSlice = kept.slice(-tailCount);
      let extraErrors = [];
      if (protectedErrorSet) {
        const shown = new Set([...headSlice, ...tailSlice]);
        const missingErrors = Array.from(new Set(protectedErrorLines.filter((l) => !shown.has(l))));
        if (missingErrors.length > 0 && !tailSlice.some((l) => protectedErrorSet.has(l))) {
          extraErrors = missingErrors.slice(-Math.min(5, Math.max(1, tailCount)));
        }
      }
      const omitted = Math.max(0, kept.length - headSlice.length - tailSlice.length - extraErrors.length);
      kept =
        omitted > 0 || extraErrors.length > 0
          ? [
              ...headSlice,
              ...(omitted > 0 ? [`... [+${omitted} lines omitted; ${timedOut ? "filter budget exceeded, " : ""}tail preserved]`] : []),
              ...extraErrors,
              ...tailSlice
            ]
          : [...headSlice, ...tailSlice];
    } else {
      const omitted = kept.length - maxLines;
      kept = [...kept.slice(0, maxLines), `... [+${omitted} lines omitted]`];
    }
  }

  return kept.join("\n");
}

function parseProjectFilterFile(absPath) {
  let stat;
  try {
    stat = fs.statSync(absPath);
  } catch {
    return { exists: false, stat: null, error: null, compiled: [], rejected: [] };
  }

  if (!stat.isFile()) {
    return { exists: true, stat, error: "not_a_file", compiled: [], rejected: [] };
  }
  if (stat.size <= 0) {
    return { exists: true, stat, error: "empty_file", compiled: [], rejected: [] };
  }
  if (stat.size > MAX_PROJECT_RULES_FILE_BYTES) {
    return { exists: true, stat, error: "file_too_large", compiled: [], rejected: [] };
  }

  let parsed;
  try {
    const raw = fs.readFileSync(absPath, "utf8").replace(/^\uFEFF/, "");
    parsed = JSON.parse(raw);
  } catch {
    return { exists: true, stat, error: "invalid_json", compiled: [], rejected: [] };
  }

  if (!parsed || typeof parsed !== "object" || !Array.isArray(parsed.rules)) {
    return { exists: true, stat, error: "invalid_schema", compiled: [], rejected: [] };
  }
  if (parsed.rules.length > MAX_PROJECT_RULES_COUNT) {
    return { exists: true, stat, error: "too_many_rules", compiled: [], rejected: [] };
  }

  const seenIds = new Set();
  const compiled = [];
  const rejected = [];

  for (let idx = 0; idx < parsed.rules.length; idx++) {
    const item = parsed.rules[idx];
    if (!item || typeof item !== "object") {
      rejected.push({ id: `#${idx}`, field: "entry", reason: "invalid_entry" });
      continue;
    }
    const rawId = typeof item.id === "string" ? item.id.trim() : "";
    if (!CUSTOM_RULE_ID_RE.test(rawId)) {
      rejected.push({ id: sanitizeDiagText(rawId, 48) || `#${idx}`, field: "id", reason: "invalid_id" });
      continue;
    }
    if (seenIds.has(rawId)) {
      rejected.push({ id: rawId, field: "id", reason: "duplicate_id" });
      continue;
    }

    if (typeof item.match !== "string" || !isSafeRegex(item.match)) {
      rejected.push({
        id: rawId,
        field: "match",
        reason: typeof item.match === "string" ? "unsafe_or_invalid_regex" : "missing_match",
        pattern: typeof item.match === "string" ? sanitizeDiagText(item.match, 80) : undefined
      });
      continue;
    }
    let matchRe;
    try {
      matchRe = new RegExp(item.match, "i");
    } catch {
      rejected.push({ id: rawId, field: "match", reason: "invalid_regex", pattern: sanitizeDiagText(item.match, 80) });
      continue;
    }

    let keepRe = null;
    if (item.keep !== undefined && item.keep !== null && item.keep !== "") {
      if (typeof item.keep !== "string" || !isSafeRegex(item.keep)) {
        rejected.push({
          id: rawId,
          field: "keep",
          reason: typeof item.keep === "string" ? "unsafe_or_invalid_regex" : "invalid_keep",
          pattern: typeof item.keep === "string" ? sanitizeDiagText(item.keep, 80) : undefined
        });
        continue;
      }
      try {
        keepRe = new RegExp(item.keep, "i");
      } catch {
        rejected.push({ id: rawId, field: "keep", reason: "invalid_regex", pattern: sanitizeDiagText(item.keep, 80) });
        continue;
      }
    }

    let dropRe = null;
    if (item.drop !== undefined && item.drop !== null && item.drop !== "") {
      if (typeof item.drop !== "string" || !isSafeRegex(item.drop)) {
        rejected.push({
          id: rawId,
          field: "drop",
          reason: typeof item.drop === "string" ? "unsafe_or_invalid_regex" : "invalid_drop",
          pattern: typeof item.drop === "string" ? sanitizeDiagText(item.drop, 80) : undefined
        });
        continue;
      }
      try {
        dropRe = new RegExp(item.drop, "i");
      } catch {
        rejected.push({ id: rawId, field: "drop", reason: "invalid_regex", pattern: sanitizeDiagText(item.drop, 80) });
        continue;
      }
    }

    const rawMaxLines = Number(item.maxLines);
    const maxLines =
      Number.isInteger(rawMaxLines) && rawMaxLines >= 1
        ? Math.min(500, rawMaxLines)
        : 80;
    const preserveTailOnFail =
      typeof item.preserveTailOnFail === "boolean" ? item.preserveTailOnFail : true;

    const ruleDef = {
      id: `custom:${rawId}`,
      rawId,
      custom: true,
      pattern: matchRe,
      keep: keepRe,
      drop: dropRe,
      maxLines,
      preserveTailOnFail,
      filter: null
    };
    ruleDef.filter = (combined, exitCode, ctx) => filterDeclarativeRule(ruleDef, combined, exitCode, ctx);

    seenIds.add(rawId);
    compiled.push(ruleDef);
  }

  return { exists: true, stat, error: null, compiled, rejected };
}

/**
 * Inspect `<cwd>/.agy-dart/filters.json` for diagnostics (`doctor` / `ctx_doctor`),
 * surfacing file-level parse/size errors and individual rules rejected by `isSafeRegex` or ID validation.
 */
export function inspectProjectFilterRules(cwd = process.cwd()) {
  if (!cwd || typeof cwd !== "string") {
    return { path: "", exists: false, error: null, loadedCount: 0, loadedIds: [], rejectedCount: 0, rejected: [] };
  }
  const absPath = path.join(path.resolve(cwd), ".agy-dart", "filters.json");
  const parsed = parseProjectFilterFile(absPath);
  return {
    path: absPath,
    exists: parsed.exists,
    error: parsed.error,
    loadedCount: parsed.compiled.length,
    loadedIds: parsed.compiled.map((r) => r.id),
    rejectedCount: parsed.rejected.length,
    rejected: parsed.rejected
  };
}

/**
 * Load declarative project-level filter rules from `<cwd>/.agy-dart/filters.json`.
 * Cached by `absPath + mtimeMs + size`, max 64 KB, max 20 rules, strictly fail-open
 * on missing/malformed files or ReDoS-prone/invalid regexes.
 */
export function loadProjectFilterRules(cwd = process.cwd()) {
  if (!cwd || typeof cwd !== "string") return [];
  const absPath = path.join(path.resolve(cwd), ".agy-dart", "filters.json");

  let stat;
  try {
    stat = fs.statSync(absPath);
  } catch {
    projectRulesCache.delete(absPath);
    return [];
  }

  if (!stat.isFile() || stat.size <= 0 || stat.size > MAX_PROJECT_RULES_FILE_BYTES) {
    projectRulesCache.delete(absPath);
    return [];
  }

  const cached = projectRulesCache.get(absPath);
  if (cached && cached.mtimeMs === stat.mtimeMs && cached.size === stat.size) {
    return cached.rules;
  }

  const parsed = parseProjectFilterFile(absPath);
  if (parsed.error) {
    projectRulesCache.delete(absPath);
    return [];
  }

  if (projectRulesCache.size >= MAX_PROJECT_RULES_CACHE_ENTRIES) {
    const oldestKey = projectRulesCache.keys().next().value;
    if (oldestKey !== undefined) projectRulesCache.delete(oldestKey);
  }
  projectRulesCache.set(absPath, {
    mtimeMs: stat.mtimeMs,
    size: stat.size,
    rules: parsed.compiled
  });

  return parsed.compiled;
}

export const FILTER_RULES = [
  {
    id: "git-status",
    pattern: /^git(?:\.exe)?\s+status(?:\s|$)/i,
    match(cmd) {
      const parsed = parseGitSubcommand(cmd);
      return parsed && parsed.subcommand === "status" ? { matched: true, skipTarget: parsed.rest } : false;
    },
    filter: filterGitStatus
  },
  {
    id: "git-diff",
    pattern: /^git(?:\.exe)?\s+diff(?:\s|$)/i,
    match(cmd) {
      const parsed = parseGitSubcommand(cmd);
      if (parsed?.subcommand !== "diff") return false;
      // Git encodes old/new words only in ANSI colors here. Let it render the
      // requested regex and pathspecs unchanged, before the filter strips ANSI.
      if (parsed.rest.includes("--color-words")) {
        const tokens = tryParseSimpleCommand(`diff${parsed.rest}`);
        if (!tokens) return false;
        for (const arg of tokens.args) {
          if (arg === "--") break;
          if (arg === "--color-words" || arg.startsWith("--color-words=")) return false;
        }
      }
      return { matched: true, skipTarget: parsed.rest };
    },
    prepareCommand(cmd) {
      if (!cmd || typeof cmd !== "string" || !/--word-diff=color/i.test(cmd)) {
        return { effectiveCommand: cmd, note: null };
      }
      const parsed = parseGitSubcommand(cmd);
      const startOffset = parsed && parsed.subcommand === "diff" ? parsed.subcommandEnd : 0;
      let i = startOffset;
      const len = cmd.length;
      let out = cmd.slice(0, startOffset);
      let lastEmit = startOffset;
      let replaced = false;
      let skipNextValue = false;

      while (i < len) {
        while (i < len && /\s/.test(cmd[i])) i++;
        if (i >= len) break;
        const tokStart = i;
        let hasQuote = false;
        while (i < len && !/\s/.test(cmd[i])) {
          const ch = cmd[i];
          if (ch === "'" || ch === '"') {
            hasQuote = true;
            const q = ch;
            i++;
            while (i < len) {
              if (cmd[i] === q) {
                if (i + 1 < len && cmd[i + 1] === q) {
                  i += 2;
                  continue;
                }
                i++;
                break;
              }
              i++;
            }
          } else {
            i++;
          }
        }
        const rawTok = cmd.slice(tokStart, i);
        if (skipNextValue) {
          skipNextValue = false;
          continue;
        }
        if (!hasQuote && rawTok === "--") {
          break;
        }
        if (!hasQuote && (rawTok === "-S" || rawTok === "-G" || rawTok === "-O" || rawTok === "--output")) {
          skipNextValue = true;
          continue;
        }
        if (!hasQuote && /^--word-diff=color$/i.test(rawTok)) {
          out += cmd.slice(lastEmit, tokStart) + "--word-diff=plain";
          lastEmit = i;
          replaced = true;
        }
      }
      if (!replaced) {
        return { effectiveCommand: cmd, note: null };
      }
      out += cmd.slice(lastEmit);
      return {
        effectiveCommand: out,
        note: "normalized --word-diff=color to plain"
      };
    },
    filter: filterGitDiff
  },
  {
    id: "git-log",
    pattern: /^git(?:\.exe)?\s+log(?:\s|$)/i,
    match(cmd) {
      const parsed = parseGitSubcommand(cmd);
      return parsed && parsed.subcommand === "log" ? { matched: true, skipTarget: parsed.rest } : false;
    },
    // Never strip diff hunks or custom graph/raw views when user explicitly asks for patches
    skipFlags: /(?:^|\s)(?:-p|--patch|-u|--raw|--graph|--cc)(?=\s|$)/,
    filter: filterGitLog,
    prepareCommand(cmd) {
      const parsed = parseGitSubcommand(cmd);
      const rest = parsed && parsed.subcommand === "log" ? parsed.rest : cmd;
      const hasBound =
        /(?:^|\s)(?:-n\s*\d+|-\d+|--max-count(?:=|\s)\d+|--since(?:=|\s)\S+|--after(?:=|\s)\S+|\S+\.\.\S+)(?=\s|$)/i.test(
          rest
        );
      if (hasBound) return { effectiveCommand: cmd, note: null };
      const bounded =
        parsed && parsed.subcommand === "log"
          ? `${cmd.slice(0, parsed.subcommandEnd)} -n 30${cmd.slice(parsed.subcommandEnd)}`
          : cmd.replace(/^git(?:\.exe)?\s+log\b/i, "$& -n 30");
      return { effectiveCommand: bounded, note: "bounded unbounded git log to -n 30" };
    }
  },
  {
    id: "test-runner",
    preserveTailOnFail: true,
    pattern:
      /^(?:(?:npm|pnpm|yarn|bun)(?:\.cmd|\.exe)?\s+(?:run\s+)?test(?:\s|$)|node(?:\.exe)?\s+--test(?:\s|$)|(?:npx(?:\.cmd)?\s+)?(?:vitest|jest|mocha|ava)(?:\s|$)|pytest(?:\s|$)|python(?:3)?(?:\.exe)?\s+-m\s+(?:pytest|unittest)(?:\s|$)|go(?:\.exe)?\s+test(?:\s|$)|cargo(?:\.exe)?\s+test(?:\s|$)|dotnet(?:\.exe)?\s+test(?:\s|$))/i,
    match(cmd) {
      const pm = parsePkgManagerCommand(cmd);
      if (pm) {
        return pm.subcommand === "test" ? { matched: true, skipTarget: pm.rest } : false;
      }
      return this.pattern.test(cmd);
    },
    filter: filterTestRunner
  },
  {
    id: "build-lint",
    preserveTailOnFail: true,
    pattern:
      /^(?:(?:npm|pnpm|yarn|bun)(?:\.cmd|\.exe)?\s+(?:run\s+)?(?:build|lint|typecheck|check)(?:\s|$)|(?:npx(?:\.cmd)?\s+)?(?:tsc|eslint|biome|vite\s+build|next\s+build|webpack)(?:\s|$)|ruff\s+check(?:\s|$)|mypy(?:\s|$)|flake8(?:\s|$)|cargo(?:\.exe)?\s+(?:build|check|clippy)(?:\s|$)|go(?:\.exe)?\s+(?:build|vet)(?:\s|$)|dotnet(?:\.exe)?\s+build(?:\s|$))/i,
    match(cmd) {
      const pm = parsePkgManagerCommand(cmd);
      if (pm) {
        return ["build", "lint", "typecheck", "check"].includes(pm.subcommand)
          ? { matched: true, skipTarget: pm.rest }
          : false;
      }
      return this.pattern.test(cmd);
    },
    filter: filterBuildLint
  },
  {
    id: "pkg-install",
    preserveTailOnFail: true,
    pattern:
      /^(?:(?:npm|pnpm|yarn|bun)(?:\.cmd|\.exe)?\s+(?:install|i|ci|add|update)(?:\s|$)|(?:pip|pip3|uv\s+pip)(?:\.exe)?\s+install(?:\s|$))/i,
    match(cmd) {
      const pm = parsePkgManagerCommand(cmd);
      if (pm) {
        return pm.action !== "run" && ["install", "i", "ci", "add", "update"].includes(pm.subcommand)
          ? { matched: true, skipTarget: pm.rest }
          : false;
      }
      return this.pattern.test(cmd);
    },
    filter: filterPkgInstall
  },
  {
    id: "docker-build",
    preserveTailOnFail: true,
    pattern: /^docker(?:\.exe)?\s+(?:compose\s+)?build(?:\s|$)/i,
    filter: filterDockerBuild
  },
  {
    id: "gh-cli",
    preserveTailOnFail: true,
    pattern: /^gh(?:\.exe)?\s+(?:pr\s+(?:view|diff|checks)|run\s+view|issue\s+view)(?:\s|$)/i,
    skipFlags: /(?:^|\s)(?:--web|--jq(?:=|\s)\S+|--template(?:=|\s)\S+)(?=\s|$)/,
    filter: filterGhCli
  },
  {
    id: "kubectl",
    preserveTailOnFail: true,
    pattern: /^kubectl(?:\.exe)?\s+(?:logs|describe|get)(?:\s|$)/i,
    skipFlags: /(?:^|\s)(?:-f|--follow)(?=\s|$)/,
    filter: filterKubectl
  },
  {
    id: "terraform",
    preserveTailOnFail: true,
    pattern: /^terraform(?:\.exe)?\s+(?:plan|apply|validate)(?:\s|$)/i,
    skipFlags: /(?:^|\s)-json(?=\s|$)/,
    filter: filterTerraform
  },
  {
    id: "playwright",
    preserveTailOnFail: true,
    pattern: /^(?:(?:npx|pnpm|yarn|bunx)(?:\.cmd|\.exe)?\s+)?playwright(?:\.cmd|\.exe)?\s+test(?:\s|$)/i,
    match(cmd) {
      if (this.pattern.test(cmd)) return true;
      const pm = parsePkgManagerCommand(cmd);
      if (!pm) return false;
      if (
        pm.action !== "run" &&
        pm.manager !== "npm" &&
        pm.subcommand === "playwright" &&
        /^\s+test(?:\s|$)/i.test(pm.rest)
      ) {
        return { matched: true, skipTarget: pm.rest };
      }
      if (pm.action === "exec" && /^\s+playwright(?:\.cmd|\.exe)?\s+test(?:\s|$)/i.test(pm.rest)) {
        return { matched: true, skipTarget: pm.rest };
      }
      return false;
    },
    filter: filterPlaywright
  }
];

function rewrapCompound(unwrapped, effectiveInner) {
  return `${unwrapped.cdPrefix}${effectiveInner}${unwrapped.trailingRedirect}`;
}

/**
 * Determine whether a CommandLine should be transparently rewritten through cli-filter.mjs.
 * Supports optional safe single leading `cd [/d] <path> &&` and trailing `2>&1`.
 * Checks built-in rules first, then valid repo-level `.agy-dart/filters.json` rules.
 * Returns { rule, effectiveCommand, note } or null if command should run untouched.
 */
export function matchFilterRule(commandLine, options = {}) {
  if (!commandLine || typeof commandLine !== "string") return null;
  const trimmed = commandLine.trim();
  if (!trimmed) return null;
  if (trimmed.includes("cli-filter.mjs")) return null;

  const unwrapped = unwrapSafeCompoundCommand(trimmed);
  if (!unwrapped) return null;
  const inner = unwrapped.innerCommand;
  if (SKIP_FLAGS_RE.test(inner)) return null;

  const baseCwd = options?.cwd || process.cwd();
  const effectiveTargetCwd = unwrapped.cdPath ? resolveCdTargetCwd(baseCwd, unwrapped.cdPath) : baseCwd;
  const activePlatform = options?.platform || process.platform;
  if (activePlatform === "win32" && hasWindowsCrossShellHazard(inner, effectiveTargetCwd, options?.env || process.env)) {
    return null;
  }

  if (!options.customOnly) {
    for (const rule of FILTER_RULES) {
      const matchResult = typeof rule.match === "function" ? rule.match(inner) : rule.pattern.test(inner);
      if (matchResult) {
        const skipTarget =
          typeof matchResult === "object" && typeof matchResult.skipTarget === "string"
            ? matchResult.skipTarget
            : inner;
        if (rule.skipFlags && rule.skipFlags.test(skipTarget)) {
          return null;
        }
        if (typeof rule.prepareCommand === "function") {
          const prep = rule.prepareCommand(inner);
          return {
            rule,
            effectiveCommand: rewrapCompound(unwrapped, prep.effectiveCommand),
            note: prep.note || null
          };
        }
        return {
          rule,
          effectiveCommand: rewrapCompound(unwrapped, inner),
          note: null
        };
      }
    }
  }

  if (options.builtinOnly) return null;

  // Enforce command-line length budget before matching custom project regexes
  if (inner.length > MAX_CUSTOM_MATCH_CMD_CHARS) return null;

  // Fallback to project-level declarative rules (.agy-dart/filters.json)
  // Prefer the unwrapped `cd <path>` target directory first, then fall back to caller cwd.
  const searchCwds = [];
  if (unwrapped.cdPath) {
    const targetCwd = resolveCdTargetCwd(baseCwd, unwrapped.cdPath);
    if (targetCwd) searchCwds.push(targetCwd);
  }
  const resolvedBase = path.resolve(baseCwd);
  if (!searchCwds.some((d) => path.resolve(d) === resolvedBase)) {
    searchCwds.push(resolvedBase);
  }
  const matchDeadline = Date.now() + 25;
  for (const dir of searchCwds) {
    const projectRules = loadProjectFilterRules(dir);
    for (const rule of projectRules) {
      if (Date.now() > matchDeadline) return null;
      if (rule.pattern.test(inner)) {
        return {
          rule,
          effectiveCommand: rewrapCompound(unwrapped, inner),
          note: null
        };
      }
    }
  }

  return null;
}

/**
 * Apply the matched filter rule to raw stdout/stderr and enforce the <= 7900 B UTF-8 cap.
 * Automatically runs structural JSON/JSONL SmartCrusher when output is large JSON/JSONL.
 */
export function applyFilterRule(ruleId, rawStdout, rawStderr, exitCode = 0, options = {}) {
  const maxBytes = options.maxBytes ?? MAX_FILTERED_OUTPUT_BYTES;
  const rawCombined =
    (rawStdout || "") +
    (rawStderr ? (rawStdout && !rawStdout.endsWith("\n") ? "\n" : "") + rawStderr : "");
  const rawBytes = Buffer.byteLength(rawCombined, "utf8");
  const cleaned = stripAnsiAndProgress(rawCombined);
  // A complete passing log needs no footer. Don't withhold its last few hundred bytes to reserve one.
  const completePassingLog = ruleId === "build-lint"
    ? Buffer.byteLength(cleaned, "utf8") <= maxBytes
    : ruleId === "test-runner" && rawBytes <= maxBytes && !isJsonLikeFn?.(cleaned);
  if (exitCode === 0 && !options.note && completePassingLog) {
    return {
      filteredText: cleaned,
      rawBytes,
      filteredBytes: Buffer.byteLength(cleaned, "utf8"),
      wasFiltered: false,
      truncated: false,
      crushedJson: false
    };
  }

  let rule = FILTER_RULES.find((r) => r.id === ruleId);
  if (!rule && typeof ruleId === "string" && ruleId.startsWith("custom:")) {
    const cwd = options.cwd || process.cwd();
    const rawCmd = typeof options.command === "string" ? options.command.trim() : "";
    const unwrappedCmd = rawCmd ? unwrapSafeCompoundCommand(rawCmd) : null;
    const innerCmd = unwrappedCmd ? unwrappedCmd.innerCommand : rawCmd;
    const searchDirs = [];
    if (unwrappedCmd?.cdPath) {
      const targetCwd = resolveCdTargetCwd(cwd, unwrappedCmd.cdPath);
      if (targetCwd) searchDirs.push(targetCwd);
    }
    if (!searchDirs.some((d) => path.resolve(d) === path.resolve(cwd))) {
      searchDirs.push(cwd);
    }
    if (options.fallbackCwd && !searchDirs.some((d) => path.resolve(d) === path.resolve(options.fallbackCwd))) {
      searchDirs.push(options.fallbackCwd);
    }
    if (innerCmd && innerCmd.length <= MAX_CUSTOM_MATCH_CMD_CHARS) {
      for (const dir of searchDirs) {
        const candidate = loadProjectFilterRules(dir).find((r) => r.id === ruleId && r.pattern.test(innerCmd));
        if (candidate) {
          rule = candidate;
          break;
        }
      }
    }
    if (!rule) {
      for (const dir of searchDirs) {
        const candidate = loadProjectFilterRules(dir).find((r) => r.id === ruleId);
        if (candidate) {
          rule = candidate;
          break;
        }
      }
    }
  }

  const noteParts = [];
  if (options.note) noteParts.push(options.note);
  const passingTest = exitCode === 0 && (ruleId === "test-runner" || ruleId === "playwright");
  const queryHint = passingTest ? "use ctx_search for details missing from this preview" : "query via agy-dart_context ctx_search";
  const indexLabel = options.missingTail ? "partial output indexed" : options.truncatedCapture ? "head+tail output indexed" : "full output indexed";
  const sourceHint = options.sourceId
    ? ` ${indexLabel} as ${options.sourceId} (${queryHint})`
    : "";

  const reserveFooter = Math.max(
    240,
    160 +
      Buffer.byteLength(String(ruleId || ""), "utf8") +
      Buffer.byteLength(noteParts.join(", "), "utf8") +
      Buffer.byteLength(sourceHint, "utf8")
  );
  const jsonCrushThreshold = Math.max(512, maxBytes - 300);
  const crushBudget = Math.max(256, maxBytes - reserveFooter);

  let filtered = "";
  let crushedJson = false;
  let truncated = false;

  // For large JSON/JSONL payloads without explicit line keep/drop overrides, crush structurally
  // instead of mangling JSON lines or blindly byte-truncating mid-object.
  const hasExplicitLineFilters = Boolean(rule?.custom && (rule.keep || rule.drop));
  if (
    !hasExplicitLineFilters &&
    smartCrushJsonFn &&
    isJsonLikeFn &&
    Buffer.byteLength(cleaned, "utf8") > jsonCrushThreshold &&
    isJsonLikeFn(cleaned)
  ) {
    const crushed = smartCrushJsonFn(cleaned, {
      maxBytes: crushBudget,
      sourceId: options.sourceId || null
    });
    if (crushed.crushed) {
      filtered = crushed.text;
      crushedJson = true;
      noteParts.push("json-crushed");
    }
  }

  const ruleNotes = [];
  if (!crushedJson) {
    const stderrForGuard = rawStderr || (typeof options.capturedStderr === "string" ? options.capturedStderr : "");
    const cleanedStderr = stderrForGuard ? stripAnsiAndProgress(stderrForGuard) : "";
    filtered = rule
      ? rule.filter(cleaned, exitCode, {
          cleanedStderr,
          command: typeof options.command === "string" ? options.command : "",
          maxBytes: crushBudget,
          inputBudget: options.note ? crushBudget : maxBytes,
          sourceId: options.sourceId || null,
          notes: ruleNotes
        })
      : cleaned;
    if (!filtered && cleaned) filtered = cleaned;
    for (const rn of ruleNotes) {
      if (typeof rn === "string" && rn.trim()) noteParts.push(rn.trim());
    }

    // Also structurally crush if post-rule output is STILL large JSON/JSONL
    if (
      smartCrushJsonFn &&
      isJsonLikeFn &&
      Buffer.byteLength(filtered, "utf8") > jsonCrushThreshold &&
      isJsonLikeFn(filtered)
    ) {
      const crushed = smartCrushJsonFn(filtered, {
        maxBytes: crushBudget,
        sourceId: options.sourceId || null
      });
      if (crushed.crushed) {
        filtered = crushed.text;
        crushedJson = true;
        noteParts.push("json-crushed");
      }
    }
  }

  // When a rule preserves its complete input, the preview itself needs no footer.
  if (!options.note && !noteParts.length && !crushedJson && filtered === cleaned && Buffer.byteLength(cleaned, "utf8") <= maxBytes) {
    return { filteredText: cleaned, rawBytes, filteredBytes: Buffer.byteLength(cleaned, "utf8"), wasFiltered: false, truncated: false, crushedJson: false };
  }
  const keepTail = exitCode !== 0 && Boolean(rule);
  const computeBodyBudget = () => {
    const reserve = Math.max(
      reserveFooter,
      (exitCode !== 0 ? 200 : 180) +
        Buffer.byteLength(String(ruleId || ""), "utf8") +
        Buffer.byteLength(noteParts.join(", "), "utf8") +
        Buffer.byteLength(sourceHint, "utf8")
    );
    return Math.max(0, maxBytes - reserve);
  };
  let bodyBudget = computeBodyBudget();
  let templateFolded = false;
  const skipTemplateFold = ruleId === "git-diff" || ruleId === "git-status";
  if (
    !crushedJson &&
    !skipTemplateFold &&
    Buffer.byteLength(filtered, "utf8") > bodyBudget &&
    !(isJsonLikeFn && isJsonLikeFn(filtered))
  ) {
    const tpl = collapseRepetitiveLogTemplates(filtered);
    if (tpl.folded) {
      filtered = tpl.text;
      templateFolded = true;
      truncated = true;
      noteParts.push("template-folded");
      bodyBudget = computeBodyBudget();
    }
  }
  if (Buffer.byteLength(filtered, "utf8") > bodyBudget) {
    if (exitCode !== 0) {
      // A skipped case can be far from every failure window. Keep a small allowance
      // for its reason without treating SKIP/TODO as errors or displacing the root cause.
      const directives = (ruleId === "test-runner" || ruleId === "playwright") && /#\s*(?:TODO|SKIP)\b/i.test(filtered)
        ? filtered.split("\n").filter(isTapDirectiveResultLine)
        : [];
      // A TODO may itself contain "not ok", an error and a stack. Select real
      // failures separately, then spend spare space on whole directive lines.
      const directiveText = directives.join("\n");
      const directiveBytes = Buffer.byteLength(directiveText);
      if (directives.length) filtered = stripTapDirectiveBlocks(filtered);
      const reserve = directives.length
        ? Math.max(0, Math.min(bodyBudget - 450, Math.floor(bodyBudget / 5), directiveBytes + 1))
        : 0;
      const failureBudget = bodyBudget - reserve;
      const anchored = compactFailureWithErrorAnchors(filtered, failureBudget);
      if (anchored !== null) {
        filtered = anchored;
        noteParts.push("error-anchors");
      } else {
        filtered = keepTail
          ? truncateHeadTailUtf8Safe(filtered, failureBudget)
          : truncateUtf8Safe(filtered, failureBudget);
      }
      if (directives.length) {
        const available = bodyBudget - Buffer.byteLength(filtered) - 1;
        const marker = "... [TAP directives omitted] ...";
        let extra = directiveText;
        if (directiveBytes > available) {
          let remaining = available - marker.length;
          const sample = [];
          for (const line of directives) {
            const size = Buffer.byteLength(line) + 1;
            if (size > remaining) continue;
            sample.push(line);
            remaining -= size;
          }
          extra = available >= marker.length ? [...sample, marker].join("\n") : "";
        }
        if (extra) filtered = filtered ? filtered + "\n" + extra : extra;
      }
    } else if (ruleId === "build-lint" && !crushedJson) {
      filtered = fitBuildOutputEnds(filtered, bodyBudget);
    } else if (rule && !rule.custom && !crushedJson) {
      filtered = truncateHeadTailUtf8Safe(filtered, bodyBudget, "\n... [middle output omitted] ...\n");
    } else {
      filtered = truncateUtf8Safe(filtered, bodyBudget);
    }
    truncated = true;
  }

  const hasRuleNotes = ruleNotes.length > 0;
  let filteredBodyBytes = Buffer.byteLength(filtered, "utf8");
  // Never inflate tiny already-compact outputs when no truncation, JSON crush, or rewrite/rule note occurred
  if (
    !truncated &&
    !crushedJson &&
    !templateFolded &&
    !options.note &&
    !hasRuleNotes &&
    filteredBodyBytes >= rawBytes &&
    Buffer.byteLength(cleaned, "utf8") <= maxBytes
  ) {
    filtered = cleaned;
    filteredBodyBytes = Buffer.byteLength(filtered, "utf8");
  }

  const savedBytes = Math.max(0, rawBytes - filteredBodyBytes);
  const wasFiltered =
    truncated || crushedJson || templateFolded || savedBytes >= 256 || Boolean(options.note) || hasRuleNotes;

  if (wasFiltered) {
    const pct = rawBytes > 0 ? ((savedBytes / rawBytes) * 100).toFixed(0) : "0";
    const meta = [
      `rule=${ruleId}`,
      `${rawBytes}B -> ${filteredBodyBytes}B (-${pct}%)`,
      ...noteParts
    ].join(", ");
    const footer = `\n[agy-dart cli-filter: ${meta}${truncated ? ", capped <=8.8KB" : ""}${sourceHint ? `;${sourceHint}` : ""}]`;
    const combinedWithFooter = filtered + footer;
    filtered =
      Buffer.byteLength(combinedWithFooter, "utf8") <= maxBytes
        ? combinedWithFooter
        : (keepTail
            ? truncateHeadTailUtf8Safe(filtered, maxBytes - Buffer.byteLength(footer, "utf8"))
            : truncateUtf8Safe(filtered, maxBytes - Buffer.byteLength(footer, "utf8"))) + footer;
  }

  const finalBytes = Buffer.byteLength(filtered, "utf8");
  return {
    filteredText: filtered,
    rawBytes,
    filteredBytes: finalBytes,
    wasFiltered,
    truncated,
    crushedJson
  };
}
