import assert from "node:assert/strict";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import test from "node:test";
import { setTimeout as wait } from "node:timers/promises";
import { createExecutionSnapshot } from "../context/lib/execution-snapshot.js";
import { retainedOutputEdges, safeArchiveTail, safeLineBreak } from "../context/lib/large-output-archive.js";
import { ContextModeStore } from "../context/lib/store.js";
import { createTools } from "../context/lib/tools.js";

function fixture(t) {
  const cwd = fs.mkdtempSync(path.join(os.tmpdir(), "dart-retention-test-"));
  const dbPath = path.join(cwd, "ctx.db");
  const store = new ContextModeStore({ dbPath });
  const tools = createTools({ store, getCwd: () => cwd, getSessionId: () => "retain-alpha" });
  t.after(() => {
    store.close();
    fs.rmSync(cwd, { recursive: true, maxRetries: 5 });
  });
  return { cwd, dbPath, store, tools };
}

test("a 33 MiB line retains boundary markers with a truthful partial-archive notice", async t => {
  const { tools } = fixture(t);
  const result = await tools.ctx_execute({
    language: "nodejs", timeoutSec: 60,
    code: 'process.stdout.write("ALFAOPENQ " + "x".repeat(33*1024*1024-22) + " OMEGACLOSEZ");'
  });
  assert.equal(result.ok, true);
  assert.equal(result.rawBytes, 33 * 1024 * 1024);
  assert.equal(result.captureTruncated, true);
  assert.match(result.output, /only safely retained excerpts/);
  assert.doesNotMatch(result.output, /complete redacted stream|heads and tails are searchable/);
  for (const word of ["ALFAOPENQ", "OMEGACLOSEZ"]) {
    assert.ok(result.output.includes(word));
    const page = await tools.ctx_search({ sourceId: result.sourceId, queries: [word] });
    assert.ok(page.hits.some(hit => hit.snippet.includes(word)));
  }
});

test("an oversize token cannot expose a partial credential in either retained edge", () => {
  const start = "起点🌿 api_key=" + "a".repeat(34000);
  const end = "b".repeat(30000) + " client_secret=" + "z".repeat(50) + " 终点🌿";
  const text = retainedOutputEdges(start, end, " [gap] ");
  assert.match(text, /^起点🌿 .*终点🌿$/);
  assert.doesNotMatch(text, /a{12}|b{12}|z{12}|\ufffd/);
  assert.equal(retainedOutputEdges("a".repeat(512), "b".repeat(512), "gap"), "gap");
  const spaced = retainedOutputEdges("FIRST " + "ok ".repeat(1000), "ok ".repeat(1000) + "LAST\n", "gap");
  assert.match(spaced, /^FIRST .*LAST\n$/);
  const secret = "h".repeat(50);
  const split = retainedOutputEdges("FIRST ", "ization: Bearer " + secret + " LAST\n", "gap");
  assert.ok(!split.includes(secret));
  assert.ok(split.includes("LAST"));
});

test("interrupted snapshots survive reopening only for the original session and redact credentials", async t => {
  const { cwd, store, dbPath } = fixture(t);
  const first = createExecutionSnapshot(store, "retain-alpha", cwd);
  const second = createExecutionSnapshot(store, "retain-beta", cwd);
  const secret = "a".repeat(40);
  first.push("stdout", Buffer.from("FIRST\nError: PENDINGCRASHALPHA\nAuthorization:\nBearer\n"));
  first.push("stdout", Buffer.from(secret + "\n" + "progress\n".repeat(100000) + "TAILNOTE\nHALFWRITTENTOKEN"));
  for (const byte of Buffer.from("FIRSTERROR\n" + "x\n".repeat(40000) + "LASTERROR\n")) {
    first.push("stderr", Buffer.of(byte));
  }
  second.push("stderr", Buffer.from("SECONDPROCESS\n"));
  await wait(300);
  first.stop();
  second.stop();
  second.discard();
  store.close();
  const after = new ContextModeStore({ dbPath });
  try {
    const hits = (queries, sessionId = "retain-alpha") => after.search({ sessionId, worktree: cwd, queries }).hits;
    assert.equal(hits(["PENDINGCRASHALPHA"]).length, 1);
    assert.equal(hits(["TAILNOTE"]).length, 1);
    assert.equal(hits(["FIRSTERROR"]).length, 1);
    assert.equal(hits(["LASTERROR"]).length, 1);
    assert.equal(hits(["PENDINGCRASHALPHA"], "retain-beta").length, 0);
    assert.equal(hits(["SECONDPROCESS"], "retain-beta").length, 0);
    assert.equal(hits([secret]).length, 0);
    assert.equal(hits(["HALFWRITTENTOKEN"]).length, 0);
  } finally {
    after.close();
  }
});

test("normal completion and retries leave one final index and no partial sources", async t => {
  const { tools, store } = fixture(t);
  const run = () => tools.ctx_execute({
    language: "nodejs", code: 'console.log("BEFOREEND");setTimeout(() => console.error("AFTEREND"), 400)'
  });
  const first = await run();
  const second = await run();
  assert.equal(first.ok, true);
  assert.equal(second.sourceId, first.sourceId);
  assert.equal(second.deduplicated, true);
  assert.equal(store.db.prepare("SELECT COUNT(*) AS n FROM sources").get().n, 1);
  assert.equal(store.db.prepare("SELECT COUNT(*) AS n FROM chunks WHERE source_id != ?").get(first.sourceId).n, 0);
  assert.equal(store.db.prepare("SELECT COUNT(*) AS n FROM chunks_tri WHERE source_id != ?").get(first.sourceId).n, 0);
});

test("snapshot boundaries drop multiline passwords without treating ordinary words as secrets", async t => {
  const { store, cwd } = fixture(t);
  const secret = "g".repeat(49);
  for (const key of ["db_pass", "redis_pass", "root_pass", "DBPASS", "postgresql_passwd", "ApiKey", "webhooksecret"]) {
    assert.equal(safeLineBreak(key + ":\n"), 0);
    assert.equal(safeArchiveTail("partial\n" + key + ":\n" + secret + "\nEND\n"), "END\n");
  }
  assert.equal(safeLineBreak("monkey\n"), 7);
  const snapshot = createExecutionSnapshot(store, "retain-alpha", cwd);
  const last = "\ndb_pass:\n" + secret + "\nENDNOTE\n";
  snapshot.push("stdout", Buffer.from("prefix\n" + "x".repeat(65536 - last.length) + last));
  await wait(300);
  snapshot.stop();
  assert.equal(store.search({ sessionId: "retain-alpha", queries: [secret] }).hits.length, 0);
  assert.equal(store.search({ sessionId: "retain-alpha", queries: ["ENDNOTE"] }).hits.length, 1);
});

test("in-flight captures never displace the 50 existing session sources on redelivery", async t => {
  const { cwd, tools, store } = fixture(t);
  const source = i => store.indexContent({
    sessionId: "retain-alpha", worktree: cwd, kind: "execution", content: "RESULT" + i + "\n"
  }).sourceId;
  const ids = new Set(Array.from({ length: 50 }, (_, i) => source(i)));
  const input = async number => tools.ctx_execute({
    language: "nodejs", code: 'console.log("RESULT' + number + '");setTimeout(()=>{}, 400)'
  });
  const repeated = await input(0);
  assert.ok(ids.has(repeated.sourceId));
  assert.equal(repeated.deduplicated, true);
  assert.deepEqual(new Set(store.db.prepare("SELECT id FROM sources").all().map(r => r.id)), ids);
  const fresh = await input(50);
  assert.equal(fresh.deduplicated, false);
  assert.equal(store.db.prepare("SELECT COUNT(*) AS n FROM sources").get().n, 50);
  const interrupted = Array.from({ length: 35 }, () => createExecutionSnapshot(store, "retain-alpha", cwd));
  for (const it of interrupted) it.push("stdout", Buffer.from("ORPHANEDOUTPUT\n"));
  await wait(350);
  for (const it of interrupted) it.stop();
  const counts = store.db.prepare("SELECT kind, count(*) AS n FROM sources GROUP BY kind").all();
  assert.equal(counts.find(row => row.kind === "execution").n, 50);
  assert.equal(counts.find(row => row.kind === "execution-snapshot").n, 32);
});

test("batch snapshots complete unterminated lines at command EOF on both streams", async t => {
  const { store, cwd } = fixture(t);
  const sessionId = "retain-alpha";
  const snap = createExecutionSnapshot(store, sessionId, cwd);
  snap.push("stdout", Buffer.from("OLDPREFIX"));
  snap.push("stderr", Buffer.from("OLDDIAG"));
  snap.endCommand();
  snap.push("stdout", Buffer.from("NEWFAILURE\n"));
  snap.push("stderr", Buffer.from("NEWDIAG\nPENDINGFRAGMENT"));
  await wait(350);
  snap.stop();
  const count = term => store.search({ queries: [term], worktree: cwd, sessionId }).totalMatches;
  for (const term of ["OLDPREFIX", "NEWFAILURE", "OLDDIAG", "NEWDIAG"]) assert.equal(count(term), 1, term);
  for (const term of ["OLDPREFIXNEWFAILURE", "OLDDIAGNEWDIAG", "PENDINGFRAGMENT"]) assert.equal(count(term), 0, term);
  snap.discard();
});

test("batch queries report the first unshown hit, even when ten short hits fit", async t => {
  const { tools, cwd } = fixture(t);
  fs.writeFileSync(path.join(cwd, "series.cjs"), [
    "for (let i = 1; i <= 12; i++) {",
    "  console.log('BUILDFAIL MODULE' + i);",
    "  console.log('x'.repeat(4098));",
    "}"
  ].join("\n"));
  const queries = ["BUILDFAIL"];
  const batch = await tools.ctx_batch({ commands: ["node series.cjs", ""], queries });
  assert.equal(batch.commandsRun, 1);
  assert.equal(batch.returnedBytes, Buffer.byteLength(batch.content));
  assert.match(batch.content, /Showing 10 of 12 matches/);
  assert.match(batch.content, /ctx_search\(.*offset: 10\)/);
  const shown = [...batch.content.matchAll(/\[ord (\d+)\]/g)].map(m => Number(m[1]));
  assert.equal(shown.length, 10);
  const rest = await tools.ctx_search({ queries, sourceId: batch.sourceId, offset: shown.length });
  assert.equal(rest.returned, 2);
  assert.equal(new Set([...shown, ...rest.hits.map(h => h.ord)]).size, 12);
});

test("a batch filter with zero hits still reports the failed command", async t => {
  const { tools, cwd } = fixture(t);
  fs.writeFileSync(path.join(cwd, "failed.cjs"), "console.log('NORESULT'); process.exitCode = 2;");
  const batch = await tools.ctx_batch({ commands: ["node failed.cjs"], queries: ["ABSENT_SEARCH_TERM"] });
  assert.match(batch.content, /1 failed.*command 1 \(exit: 2\)/);
  assert.doesNotMatch(batch.content, /NORESULT/);
});
