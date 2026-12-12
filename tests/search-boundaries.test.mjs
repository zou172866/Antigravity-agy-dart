import test from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { ContextModeStore } from "../context/lib/store.js";

function fixture(t) {
  const worktree = fs.mkdtempSync(path.join(os.tmpdir(), "dart-search-boundaries-"));
  const store = new ContextModeStore({ dbPath: path.join(worktree, "test.db") });
  t.after(() => {
    store.close();
    fs.rmSync(worktree, { recursive: true, maxRetries: 5 });
  });
  const scope = { sessionId: "alpha", worktree };
  const index = (content, options) => store.indexContent({ ...scope, content, ...options });
  const search = (sourceId, term, options) => store.search({ ...scope, sourceId, queries: [term], ...options });
  return { store, index, search, worktree };
}

test("split identifiers survive LF and CRLF around an oversized line without joining unrelated records", t => {
  const { store, index, search } = fixture(t);
  const term = "UNITFAILREPRO23456789";
  const left = "q".repeat(4093) + term.slice(0, 3);
  const right = term.slice(3) + "v".repeat(4896);
  for (const eol of ["\n", "\r\n"]) {
    const full = index(left + right.slice(0, 4096) + eol + "END");
    assert.equal(search(full.sourceId, term).totalMatches, 1);
    assert.equal(search(full.sourceId, "vvvvEND").totalMatches, 0);
    for (const prefix of ["", "BOOT" + eol + "ready" + eol]) {
      const suffix = prefix ? eol + "DONE" + eol : eol;
      const { sourceId } = index(prefix + left + right + suffix);
      const result = search(sourceId, term);
      assert.equal(result.totalMatches, 1);
      assert.equal(result.hits[0].ord, prefix ? 1 : 0);
      assert.ok(result.hits[0].snippet.includes(term));
      const separate = index(prefix + left + eol + right + suffix);
      assert.equal(search(separate.sourceId, term).totalMatches, 0);
      store.db.prepare("UPDATE sources SET content_hash = NULL WHERE id = ?").run(sourceId);
      assert.equal(search(sourceId, term).totalMatches, 0);
    }
  }
});

test("short CJK terms cross only verified cuts within the same source and scope", t => {
  const { store, index, search, worktree } = fixture(t);
  const left = "文".repeat(1363) + "编译";
  const right = "失败原因未知" + "档".repeat(1610);
  const { sourceId, chunks } = index(left + right + "\r\n");
  assert.equal(chunks[0], left);
  const separate = index(left + "\n" + right);
  const docs = store.indexDocuments({ sessionId: "alpha", worktree, documents: [
    { relPath: "a", content: left }, { relPath: "b", content: right }
  ] });
  for (const term of ["译失", "编译失", "译失败", "编译失败", "编译失败原因"]) {
    const result = search(sourceId, term);
    assert.equal(result.totalMatches, 1, term);
    assert.ok(result.hits[0].snippet.includes(term));
    assert.equal(search(sourceId, term, { sessionId: "beta" }).totalMatches, 0);
    assert.equal(search(sourceId, term, { scope: "worktree", worktree: path.join(worktree, "other") }).totalMatches, 0);
    assert.equal(search(sourceId, term, { sinceTs: Date.now() + 60000 }).totalMatches, 0);
    assert.equal(search(sourceId, term, { offset: 1 }).hits.length, 0);
    assert.equal(search(separate.sourceId, term).totalMatches, 0);
    assert.equal(search(docs.sourceId, term).totalMatches, 0);
  }
});

test("scope filtering precedes the split word candidate limit", t => {
  const { index, search, worktree } = fixture(t);
  const term = "COMPILATIONFAILUREFLAG";
  const { sourceId } = index("q".repeat(4090) + term + "v".repeat(4896));
  assert.equal(search(sourceId, term).totalMatches, 1);
  const logs = Array.from({ length: 128 }, (_, i) => "COMPILATION " + i + " z".repeat(1050)).join("\n");
  const other = index(logs, { sessionId: "beta", worktree: path.join(worktree, "other") });
  assert.equal(other.chunkCount, 128);
  for (const options of [{}, { scope: "worktree" }]) {
    assert.equal(search(undefined, term, options).totalMatches, 1);
    assert.equal(search(sourceId, term, options).totalMatches, 1);
  }
  index(logs);
  assert.equal(search(sourceId, term).totalMatches, 1);
  assert.equal(search(sourceId, term, { scope: "all" }).totalMatches, 1);
});
