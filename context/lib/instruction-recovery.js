import { createHash } from "node:crypto";
import { extractMatchCenteredSnippetWithMeta } from "./store/fts.js";

// The digest binds ordinals to this set of resolved human statements, session and
// workspace. An old handle cannot turn into a different edit grant after a new turn.
export function instructionSource(sessionId, cwdKey, anchors) {
  const rules = anchors.fullUserConstraints || [];
  if (!rules.length) return null;
  const incomplete = Boolean(anchors.userConstraintsIncomplete);
  const digest = createHash("sha256").update(JSON.stringify([sessionId, cwdKey, incomplete, rules])).digest("hex");
  const chunks = [];
  for (const [i, rule] of rules.entries()) {
    const title = "User instruction " + (i + 1) + (incomplete ? " (partial evidence)" : "");
    const start = chunks.length;
    // Preserve every character. Small windows fit even with double JSON escaping.
    let body = "", bytes = 0, startChar = 0;
    const push = () => {
      chunks.push({ ord: chunks.length, title, body, rule: i, startChar });
      startChar += body.length;
      body = ""; bytes = 0;
    };
    for (const cp of rule) {
      const size = Buffer.byteLength(cp);
      if (bytes + size > 1200) push();
      body += cp;
      bytes += size;
    }
    if (body) push();
    const count = chunks.length - start;
    if (count > 1) {
      for (let j = start; j < chunks.length; j++) chunks[j].title += " (part " + (j - start + 1) + "/" + count + ")";
    }
  }
  return { sourceId: "user-instructions:" + digest, rules, chunks, incomplete };
}

// A bounded preview must never cut a filename or a condition in half. If
// independent restrictions fill it, reserve room for the most recent scope or
// grant as well. All omitted statements remain accessible through the handle.
export function instructionPreview(rules, kindOf) {
  const selected = new Set();
  let bytes = 0;
  const take = (i) => {
    if (i < 0 || i >= rules.length || selected.has(i) || selected.size >= 3) return;
    const size = Buffer.byteLength(rules[i]);
    if (size + bytes <= 320) { selected.add(i); bytes += size; }
  };
  const kinds = rules.map(kindOf);
  take(0);
  take(kinds.findIndex(k => k === "restriction" || k === "release-condition" || k === "revocation"));
  take(kinds.findIndex(k => k === "scope"));
  take(kinds.findIndex(k => k === "grant"));
  for (let i = 1; i < rules.length && selected.size < 3; i++) take(i);
  return Array.from(selected).sort((a, b) => a - b).map(i => rules[i]);
}

export function instructionWindow(source, ord, contextChunks) {
  if (!source || ord >= source.chunks.length) return null;
  const radius = Math.min(3, Math.max(0, Math.trunc(Number(contextChunks)) || 0));
  const startOrd = Math.max(0, ord - radius), endOrd = Math.min(source.chunks.length - 1, ord + radius);
  return { sourceId: source.sourceId, label: source.incomplete ? "User instructions (partial evidence)" : "User instructions",
    kind: "user_instructions", ord, startOrd, endOrd, chunkCount: source.chunks.length, hasPrev: startOrd > 0,
    hasNext: endOrd + 1 < source.chunks.length, chunks: source.chunks.slice(startOrd, endOrd + 1) };
}

export function appendInstructionMatches(result, source, queries) {
  if (!source) return;
  result.truncatedHits ??= [];
  const terms = [...new Set(queries.map(q => q.trim().toLowerCase()).filter(Boolean))];
  const skip = Math.max(0, result.offset - result.totalMatches);
  let seen = 0;
  const longest = terms.reduce((max, term) => Math.max(max, term.length), 1);
  for (const { ord, title, body, rule, startChar } of source.chunks) {
    const lower = body.toLowerCase();
    // Look beyond a split so a path or other literal crossing it still has
    // a definite first ordinal. Matches beginning in the next chunk belong there.
    const suffix = source.rules[rule].slice(startChar + body.length, startChar + body.length + longest - 1);
    const searchable = lower + suffix.toLowerCase();
    let matches = 0, end = body.length;
    for (const term of terms) {
      const at = searchable.indexOf(term);
      if (at >= 0 && at < lower.length) { matches++; end = Math.max(end, at + term.length); }
    }
    if (!matches) continue;
    if (++seen <= skip || result.hits.length >= result.limit) continue;
    const { snippet, truncated } = extractMatchCenteredSnippetWithMeta((body + suffix).slice(0, end), terms);
    result.hits.push({ sourceId: source.sourceId, ord, title, rrfScore: 0, matches, snippet });
    result.truncatedHits.push(truncated);
  }
  result.totalMatches += seen;
}
