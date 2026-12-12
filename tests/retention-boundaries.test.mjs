import test from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { redactSecrets } from "../context/lib/security.js";
import { ContextModeStore } from "../context/lib/store.js";

function fixture(t) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "dart-boundaries-"));
  const store = new ContextModeStore({ dbPath: path.join(dir, "context.db") });
  t.after(() => {
    store.close();
    fs.rmSync(dir, { recursive: true, maxRetries: 4 });
  });
  return store;
}

test("an empty field keeps a separate diagnostic while multiline credentials stay masked", () => {
  for (const sample of [
    "api_key:\nBUILD_VALIDATION_FAILED in deploy.ts:401\nEND_RESULT",
    "api_key:\nFAIL_VALIDATION_FOR_WORKSPACE\nEND_RESULT",
    "api_key:\r\nWORKSPACE_BUILD_ERROR at lib/index.js:35:9"
  ]) {
    const result = redactSecrets(sample, { force: true });
    assert.equal(result.text, sample);
    assert.equal(result.redactedCount, 0);
  }
  for (const sample of [
    "api_key:\nsynthetic_live_value_123456",
    "db_pass:\nsynthetic_live_value_123456",
    "redis_pass=synthetic_live_value_123456",
    "root_pass:\nsynthetic_live_value_123456",
    "api_key:\n  FAIL_VALIDATION_FOR_WORKSPACE\nEND_RESULT",
    "api_key:\nFAIL_VALIDATION_FOR_WORKSPACE",
    "api_key:\nERROR_SECRET_12345678 in deploy.ts:401",
    "api_key:\nERROR_SECRET_VALUE in deploy.ts:401",
    "api_key:\nBUILD_TEST_TOKEN_FAILED\nEND_RESULT",
    "api_key: BUILD_VALIDATION_FAILED in deploy.ts:401",
    'api_key:\n"BUILD_VALIDATION_FAILED" in deploy.ts:401',
    '{"api_key":\n"synthetic_live_value_123456"}',
    "api_key:\nSYNTHETIC_LIVE_VALUE\nEND_RESULT"
  ]) {
    const result = redactSecrets(sample, { force: true });
    assert.equal(result.redactedCount, 1);
    assert.match(result.text, /\[REDACTED:SECRET\]/);
  }
});

test("split oversized lines before identifiers without modifying archived bytes or ordinals", t => {
  const store = fixture(t);
  const term = "UNIQUECAUSE123456789";
  for (const [label, head] of [["task.log", "X".repeat(4090) + " "], ["task.md", "🪴".repeat(1022) + "="]]) {
    const content = head + term + " " + "y".repeat(5120);
    const { sourceId, chunks } = store.indexContent({ label, sessionId: "alpha", content });
    assert.equal(chunks.join(""), content);
    assert.ok(chunks.every(c => Buffer.byteLength(c) <= 4096));
    assert.ok(chunks.some(c => c.includes(term)));
    const result = store.search({ queries: [term], sessionId: "alpha", sourceId });
    assert.equal(result.totalMatches, 1);
    assert.ok(result.hits[0].snippet.includes(term));
    assert.ok(chunks[result.hits[0].ord].includes(term));
  }
});

test("old cuts and continuous long tokens remain searchable within their original source and session", t => {
  const store = fixture(t);
  const term = "UNIQUECAUSE123456789";
  const sessionId = "alpha";
  const worktree = os.tmpdir();
  const opts = { sessionId, worktree, queries: [term] };
  const oldSplitter = store._splitOversizedLine;
  store._splitOversizedLine = line => line.match(/.{1,4096}/g);
  const old = store.indexContent({ sessionId, worktree, content: "X".repeat(4090) + " " + term + " " + "y".repeat(5120) });
  store._splitOversizedLine = oldSplitter;
  const dense = store.indexContent({ sessionId, worktree, content: "A".repeat(4093) + term + "b".repeat(5100) });
  for (const sourceId of [old.sourceId, dense.sourceId]) {
    const scoped = { ...opts, sourceId };
    const result = store.search(scoped);
    assert.equal(result.totalMatches, 1);
    assert.equal(result.hits[0].ord, 0);
    assert.ok(result.hits[0].snippet.includes(term));
    assert.equal(store.search({ ...scoped, sessionId: "beta" }).totalMatches, 0);
    assert.equal(store.search({ ...scoped, sessionId: "default" }).totalMatches, 0);
    assert.equal(store.search({ ...scoped, scope: "worktree" }).totalMatches, 1);
    assert.equal(store.search({ ...scoped, scope: "worktree", worktree: path.join(worktree, "other") }).totalMatches, 0);
    assert.equal(store.search({ ...scoped, scope: "all", includeMemory: false }).totalMatches, 1);
    assert.equal(store.search({ ...scoped, sinceTs: Date.now() + 60000 }).totalMatches, 0);
    assert.equal(store.search({ ...scoped, offset: 1 }).hits.length, 0);
  }
  const prefix = "A".repeat(4091) + term.slice(0, 5);
  const suffix = term.slice(5) + "b".repeat(100);
  const separate = store.indexContent({ sessionId, content: prefix + "\n" + suffix });
  const docs = store.indexDocuments({ sessionId, documents: [
    { relPath: "a", content: prefix }, { relPath: "b", content: suffix }
  ] });
  for (const sourceId of [separate.sourceId, docs.sourceId]) {
    assert.equal(store.search({ ...opts, sourceId }).totalMatches, 0);
  }
  assert.equal(store.search({ ...opts, limit: 1 }).totalMatches, 2);
  assert.notEqual(store.search({ ...opts, limit: 1 }).hits[0].sourceId,
    store.search({ ...opts, limit: 1, offset: 1 }).hits[0].sourceId);
  const direct = store.indexContent({ sessionId, worktree, content: term });
  const result = store.search(opts);
  assert.equal(result.totalMatches, 1);
  assert.equal(result.hits[0].sourceId, direct.sourceId);
});
