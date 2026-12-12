import { randomBytes } from "node:crypto";
import { safeArchiveTail, safeLineBreak } from "./large-output-archive.js";
import { redactSecrets } from "./security.js";

const EDGE_BYTES = 32768;
const LF = Buffer.from("\n");

// A single fixed-size allocation per active stream. The first half is a
// prefix, the second half a ring, even when stdout arrives byte by byte.
function append(window, chunk) {
  window.bytes ??= Buffer.alloc(2 * EDGE_BYTES);
  const first = Math.min(chunk.length, Math.max(0, EDGE_BYTES - window.total));
  if (first) chunk.copy(window.bytes, window.total, 0, first);
  window.total += chunk.length;
  if (window.total <= EDGE_BYTES) return;
  const tail = chunk.subarray(Math.max(first, chunk.length - EDGE_BYTES));
  const cursor = (window.total - tail.length) % EDGE_BYTES;
  const copied = tail.copy(window.bytes, EDGE_BYTES + cursor);
  if (copied < tail.length) tail.copy(window.bytes, EDGE_BYTES, copied);
}

// Only complete lines from the PEM-filtered stream can become searchable
// before EOF. Drop any truncated token or possible credential continuation.
function excerpt(window) {
  const { bytes, total } = window;
  if (!total) return "";
  const first = bytes.toString("utf8", 0, total > bytes.length ? EDGE_BYTES : total);
  let text = first.slice(0, safeLineBreak(first));
  if (total > bytes.length) {
    const cursor = EDGE_BYTES + total % EDGE_BYTES;
    const tail = Buffer.concat([bytes.subarray(cursor), bytes.subarray(EDGE_BYTES, cursor)]);
    const last = safeArchiveTail(tail.toString("utf8"));
    const end = safeLineBreak(last);
    if (end) text += "\n[partial output]\n" + last.slice(0, end);
  }
  return text;
}

// A short-lived source in the normal session index survives an unexpected
// process exit, respects existing purge/retention rules and needs no raw log.
export function createExecutionSnapshot(store, sessionId, cwd) {
  if (!sessionId || typeof store?._withWriteTx !== "function") return null;
  const streams = { stdout: { total: 0 }, stderr: { total: 0 } };
  const id = "partial_" + randomBytes(16).toString("hex");
  let timer;
  let saved = false;
  function flush() {
    timer = null;
    try {
      const raw = excerpt(streams.stdout) + "\n" + excerpt(streams.stderr);
      if (!raw.trim()) return;
      const content = redactSecrets(raw, { force: true }).text;
      store.indexContent({
        sessionId, worktree: cwd, sourceId: id, kind: "execution-snapshot",
        label: "Incomplete command output (snapshot)",
        content: "[Incomplete snapshot " + id + "]\n" + content
      });
      saved = true;
    } catch {
      // Busy/full storage must not stop the running command.
    }
  }
  return {
    push(name, chunk) {
      append(streams[name], chunk);
      streams[name].openLine = chunk.at(-1) !== 10;
      timer ??= setTimeout(flush, saved ? 1000 : 150).unref();
    },
    endCommand() {
      // EOF completes an unterminated line. Keep both streams separate across
      // commands while retaining batch-wide redaction and the same byte caps.
      for (const [name, stream] of Object.entries(streams)) {
        if (stream.openLine) this.push(name, LF);
      }
    },
    stop() {
      clearTimeout(timer);
    },
    discard() {
      if (!saved) return;
      try {
        store._withWriteTx(() => {
          store.db.prepare("DELETE FROM chunks WHERE source_id = ?").run(id);
          store.db.prepare("DELETE FROM chunks_tri WHERE source_id = ?").run(id);
          store.db.prepare("DELETE FROM sources WHERE id = ?").run(id);
          store.db.prepare("INSERT OR REPLACE INTO meta(key, value) VALUES ('fts_dirty', '1')").run();
        });
      } catch {
        // A leftover partial source is explicitly labelled and expires normally.
      }
    }
  };
}
