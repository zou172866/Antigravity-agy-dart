import assert from "node:assert/strict";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import test from "node:test";
import { ContextModeStore } from "../context/lib/store.js";
import { createTools, enforceToolCallWireBudget } from "../context/lib/tools.js";
import { executeCode } from "../context/lib/executor.js";
import { LargeOutputArchive, safeArchiveTail } from "../context/lib/large-output-archive.js";

function fixture(t) {
  const cwd = fs.mkdtempSync(path.join(os.tmpdir(), "dart-context-evidence-"));
  const store = new ContextModeStore({ dbPath: path.join(cwd, "context.db") });
  t.after(() => {
    store.close();
    fs.rmSync(cwd, { recursive: true, force: true });
  });
  return { cwd, tools: createTools({ store, getCwd: () => cwd, getSessionId: () => "output-evidence" }) };
}

function sent(payload) {
  const id = "tool-call-123";
  const result = enforceToolCallWireBudget(id, { content: [{ type: "text", text: JSON.stringify(payload) }], isError: false });
  assert.ok(Buffer.byteLength(JSON.stringify({ jsonrpc: "2.0", id, result }) + "\n") <= 8800);
  return JSON.parse(result.content[0].text);
}

test("ctx_execute retains opening, middle failure and final stderr in an escaped preview", async t => {
  const { tools } = fixture(t);
  const result = sent(await tools.ctx_execute({ language: "nodejs", code: [
    'console.log("SETUP_BEGINS");',
    'const noise = JSON.stringify({progress: "测试", stage: "waiting"});',
    'for (let i = 0; i < 200; i++) console.log(noise);',
    'console.log("Error: CODEC_INITIALIZATION_FAILED");',
    'for (let i = 0; i < 200; i++) console.log(noise);',
    'console.error("FINAL_STATUS"); process.exitCode = 1;'
  ].join("\n") }));
  for (const clue of ["SETUP_BEGINS", "CODEC_INITIALIZATION_FAILED", "FINAL_STATUS"]) {
    assert.ok(result.output.includes(clue), clue);
  }
  assert.equal(result.exitCode, 1);
  const warning = sent(await tools.ctx_execute({ language: "nodejs", code: [
    'console.log("START_CODEC_CHECK");',
    'const progress = "data ".repeat(34) + "\\n";',
    'process.stdout.write(progress.repeat(4000));',
    'console.log("warning: DECODER_FALLBACK");',
    'console.log("Error: FIRST_CODEC_FAILURE");',
    'process.stdout.write(progress.repeat(4000));',
    'console.log("DONE_CODEC_CHECK");'
  ].join("\n") }));
  for (const clue of ["START_CODEC_CHECK", "DECODER_FALLBACK", "FIRST_CODEC_FAILURE", "DONE_CODEC_CHECK"]) {
    assert.ok(warning.output.includes(clue), clue);
  }
});

test("ctx_batch gives each command room for its diagnostics and exit code", async t => {
  const { cwd, tools } = fixture(t);
  for (const [id, code] of [["alpha", 0], ["beta", 1], ["gamma", 0]]) {
    fs.writeFileSync(path.join(cwd, id + ".cjs"), [
      `console.log("OPEN_${id}");`,
      'for (let i = 0; i < 500; i++) console.log("work item " + i);',
      `console.error("Error: SENTINEL_${id}"); process.exitCode = ${code};`
    ].join("\n"));
  }
  const result = sent(await tools.ctx_batch({ commands: ["node alpha.cjs", "node beta.cjs", "node gamma.cjs"] }));
  for (const [id, code] of [["alpha", 0], ["beta", 1], ["gamma", 0]]) {
    for (const clue of ["OPEN_" + id, "SENTINEL_" + id, id + ".cjs (exit: " + code + ")"]) {
      assert.ok(result.content.includes(clue), clue);
    }
  }
});

test("ctx_search pagination keeps every matching snippet across double-escaped wire pages", async t => {
  const { tools } = fixture(t);
  for (let i = 0; i < 16; i++) {
    await tools.ctx_index({
      content: '\\"'.repeat(180) + " SEARCH_NEEDLE " + i + " " + "z ".repeat(212),
      label: `source${i}-${"w".repeat(130)}.log`
    });
  }
  const seen = new Set();
  while (seen.size < 16) {
    const page = sent(await tools.ctx_search({ queries: ["SEARCH_NEEDLE"], offset: seen.size, limit: 20 }));
    assert.equal(page.returned, page.hits.length);
    assert.ok(page.returned > 0);
    for (const hit of page.hits) {
      assert.match(hit.snippet, /SEARCH_NEEDLE/);
      assert.ok(!seen.has(hit.sourceId));
      seen.add(hit.sourceId);
    }
  }
});

test("ctx_batch keeps command identity at both ends under tight escaped wire shares", async t => {
  const { cwd, tools } = fixture(t);
  fs.writeFileSync(path.join(cwd, "emit.cjs"), [
    'console.log("START_" + process.argv[2]);',
    'process.stdout.write(String.fromCharCode(1).repeat(5000));',
    'console.log("\\nEND_" + process.argv[2]);'
  ].join("\n"));
  const commands = Array.from({ length: 7 }, (_, i) => "node emit.cjs " + i);
  const result = sent(await tools.ctx_batch({ commands }));
  for (const [i, cmd] of commands.entries()) {
    assert.ok(result.content.includes(cmd + " (exit: 0)"), cmd);
    assert.ok(result.content.includes("START_" + i), cmd);
    assert.ok(result.content.includes("END_" + i), cmd);
  }
});

test("ctx_batch query previews deliver complete matches on the serialized wire", async t => {
  const { cwd, tools } = fixture(t);
  fs.writeFileSync(path.join(cwd, "searchable.cjs"), [
    'const filler = String.fromCharCode(1).repeat(1200);',
    'for (let i = 0; i < 20; i++) console.log(filler.slice(0, 580) + " QUERY_NEEDLE " + i + " " + filler);'
  ].join("\n"));
  const result = sent(await tools.ctx_batch({ commands: ["node searchable.cjs"], queries: ["QUERY_NEEDLE"] }));
  const hits = result.content.split("[ord ").slice(1);
  assert.ok(hits.length > 0);
  for (const hit of hits) assert.ok(hit.includes("QUERY_NEEDLE"));
  assert.match(result.content, /ctx_search/);
  assert.equal(Number(result.content.match(/offset: (\d+)/)?.[1]), hits.length);
});

test("ctx_execute structured previews remain parseable after JSON-in-JSON escaping", async t => {
  const { tools } = fixture(t);
  const result = sent(await tools.ctx_execute({ language: "nodejs", code: [
    `const data = Array.from({length: 80}, (_, i) => Object.fromEntries(Array.from({length: 10}, (_, k) => ["col" + k, String.fromCharCode(92).repeat(40)])));`,
    'data[42].error = "rare codec failure"; console.log(JSON.stringify(data));'
  ].join("\n") }));
  assert.equal(result.crushedJson, true);
  assert.equal(JSON.parse(result.output)._crushed, true);
  assert.match(result.output, /rare codec failure/);
});

test("ctx_execute keeps the final diagnostic searchable past the per-stream capture limit", async t => {
  const { tools } = fixture(t);
  const result = sent(await tools.ctx_execute({ language: "nodejs", code: [
    'console.log("STREAM_START");',
    'process.stdout.write("x".repeat(10 * 1024 * 1024));',
    'console.log("\\nError: FINAL_CODEC_FAILURE"); process.exitCode = 1;'
  ].join("\n") }));
  assert.equal(result.captureTruncated, true);
  assert.match(result.output, /STREAM_START/);
  assert.match(result.output, /FINAL_CODEC_FAILURE/);
  const page = await tools.ctx_search({ sourceId: result.sourceId, queries: ["FINAL_CODEC_FAILURE"] });
  assert.ok(page.hits.some(hit => hit.snippet.includes("FINAL_CODEC_FAILURE")));
});

test("ctx_execute indexes middle facts from one-off stdout and stderr after ordinary capture, redacting across the boundary", async t => {
  const { tools, cwd } = fixture(t);
  const queue = path.join(cwd, "one-off.txt");
  fs.writeFileSync(queue, "SaffronTicket: release 47 units in amber tray");
  const result = sent(await tools.ctx_execute({ language: "nodejs", code: [
    'const fs = require("node:fs"); const limit = 10 * 1024 * 1024;',
    'const padding = "tracking sample\\n".repeat(Math.ceil(limit / 16));',
    'const message = fs.readFileSync("one-off.txt", "utf8"); fs.unlinkSync("one-off.txt");',
    'process.stdout.write(padding.slice(0, limit - 1) + "森\\n" + message + "\\n" + padding.slice(0, 70000));',
    'const label = "\\nSplitCredential ghp_";',
    'process.stderr.write(padding.slice(0, limit - label.length) + label + "1234567890abcdefghijklmnopqrstuvwxyz");',
    'process.stderr.write("\\nMossReceipt: filed with orange tab\\n" + padding.slice(0, 70000));'
  ].join("\n") }));
  assert.equal(result.ok, true);
  assert.equal(fs.existsSync(queue), false);
  assert.equal(result.captureTruncated, true);
  assert.equal(result.capturedBytes, 2 * 10 * 1024 * 1024 - 1);
  assert.ok(result.rawBytes > result.capturedBytes);
  assert.match(result.output, /complete redacted stream is searchable/);
  for (const [term, clue] of [["SaffronTicket", "release 47 units in amber tray"], ["MossReceipt", "filed with orange tab"]]) {
    const page = sent(await tools.ctx_search({ sourceId: result.sourceId, queries: [term] }));
    assert.ok(page.hits.some(hit => hit.snippet.includes(clue)), term);
    if (term === "SaffronTicket") assert.ok(page.hits.some(hit => hit.snippet.includes("森")));
  }
  const credential = sent(await tools.ctx_search({ sourceId: result.sourceId, queries: ["SplitCredential"] }));
  assert.ok(credential.hits.some(hit => hit.snippet.includes("[REDACTED")));
  assert.ok(!JSON.stringify(credential).includes("1234567890abcdefghijklmnopqrstuvwxyz"));
});

test("execution archive shares its bounded byte allowance across streams and successive commands", async t => {
  const { cwd } = fixture(t);
  const archiveBudget = { remaining: 96 };
  const run = (code) => executeCode({ cwd, language: "nodejs", code, maxBytes: 16, archiveBudget });
  const first = await run('process.stdout.write("a".repeat(40)); process.stderr.write("b".repeat(32));');
  assert.equal(first.stdout, "a".repeat(16));
  assert.equal(first.stdout + first.stdoutArchiveExtension.text, "a".repeat(40));
  assert.equal(first.stderr + first.stderrArchiveExtension.text, "b".repeat(32));
  assert.equal(first.capturedBytes, 32);
  assert.equal(archiveBudget.remaining, 24);
  const second = await run('process.stdout.write("c".repeat(40) + "END");');
  assert.equal(second.stdoutArchiveExtension.complete, false);
  assert.equal(second.stdoutArchiveExtension.bytes, 24);
  assert.equal(second.stdoutTail.endsWith("END"), true);
  assert.equal(archiveBudget.remaining, 0);
  const third = await run('process.stdout.write("d".repeat(40) + "END");');
  assert.equal(third.stdoutArchiveExtension, undefined);
  assert.equal(third.stdout, "d".repeat(16));
  assert.equal(third.stdoutTail.endsWith("END"), true);
});

test("ctx_batch can query a middle command record beyond the regular stream capture", async t => {
  const { tools, cwd } = fixture(t);
  fs.writeFileSync(path.join(cwd, "batch-evidence.cjs"), [
    'const pad = ("t".repeat(251) + " end\\n").repeat(256);',
    'for (let n = 0; n < 190; n++) process.stdout.write(pad);',
    'console.log("PierRelease: move 73 units to bay violet");',
    'process.stdout.write(pad.repeat(2));'
  ].join("\n"));
  const result = sent(await tools.ctx_batch({ commands: ["node batch-evidence.cjs"], queries: ["PierRelease"] }));
  assert.equal(result.commandsRun, 1);
  assert.ok(result.rawBytes > 10 * 1024 * 1024);
  assert.match(result.content, /PierRelease: move 73 units to bay violet/);
  const page = sent(await tools.ctx_search({ sourceId: result.sourceId, queries: ["PierRelease"] }));
  assert.ok(page.hits.some(hit => hit.snippet.includes("move 73 units to bay violet")));
});

test("ordinary one-off logs remain searchable after the 32 MiB in-memory archive fills", async t => {
  const { tools, cwd } = fixture(t);
  fs.writeFileSync(path.join(cwd, "queue-item"), "SaffronSpill: release 47 in amber tray");
  const result = sent(await tools.ctx_execute({ language: "nodejs", code: [
    'const fs=require("node:fs"); const evidence=fs.readFileSync("queue-item","utf8"); fs.unlinkSync("queue-item");',
    'const pad=("m".repeat(251)+" abc\\n").repeat(4096);',
    'for(let n=0;n<35;n++){ if(n===12) console.log("WindowMarker twelve");',
    'if(n===33) console.log(evidence); process.stdout.write(pad); } console.log("EndMarker thirtyfive");'
  ].join("\n") }));
  assert.equal(result.ok, true);
  assert.equal(fs.existsSync(path.join(cwd, "queue-item")), false);
  assert.ok(result.rawBytes > 35 * 1024 * 1024);
  assert.equal(result.capturedBytes, 10 * 1024 * 1024);
  assert.match(result.output, /complete redacted stream is searchable/);
  for (const [term, text] of [["SaffronSpill", "release 47 in amber tray"], ["WindowMarker", "twelve"], ["EndMarker", "thirtyfive"]]) {
    const page = sent(await tools.ctx_search({ sourceId: result.sourceId, queries: [term] }));
    assert.ok(page.hits.some(hit => hit.sourceId === result.sourceId && hit.snippet.includes(text)), term);
  }
});

test("private spill stages redact cross-segment records, decode UTF-8, and stay isolated", () => {
  const a = new LargeOutputArchive(32 * 1024 * 1024);
  const b = new LargeOutputArchive(32 * 1024 * 1024);
  try {
    const first = a.startStream(), second = b.startStream();
    const token = "j".repeat(60);
    first.write(Buffer.from("normal log entry.\n".repeat(15000) + "Authorization:\nBearer\n"));
    first.write(Buffer.from(token + "\n温"));
    const end = Buffer.from("度 🌿\n");
    for (const byte of end) first.write(Buffer.of(byte));
    first.finish();
    second.write(Buffer.from("separate stream")); second.finish();
    const text = Array.from(first.parts(), p => p.text).join("");
    assert.match(text, /\[REDACTED:BEARER_TOKEN\]/);
    assert.ok(!text.includes(token));
    assert.ok(text.includes("温度 🌿"));
    assert.deepEqual(Array.from(second.parts(), p => p.text), ["separate stream"]);
    assert.equal(safeArchiveTail("artial label\nBearer\n" + token + "\nordinary evidence"), "ordinary evidence");
  } finally { a.close(); b.close(); }
});

test("an interrupted streaming index rolls back all source and FTS rows", t => {
  const cwd = fs.mkdtempSync(path.join(os.tmpdir(), "dart-stream-rollback-"));
  const store = new ContextModeStore({ dbPath: path.join(cwd, "ctx.db") });
  t.after(() => { store.close(); fs.rmSync(cwd, { recursive: true, force: true }); });
  let attempts = 0;
  assert.throws(() => store.indexContent({ sessionId: "rollback", worktree: cwd, label: "probe",
    contentParts: function* () { attempts++; yield "RollbackEvidence first"; if (attempts > 1) throw new Error("interrupted reader"); yield "last"; }
  }), /interrupted reader/);
  assert.equal(store.getStats("rollback").sourcesCount, 0);
  assert.equal(store.search({ sessionId: "rollback", queries: ["RollbackEvidence"] }).totalMatches, 0);
});

test("storage-full archive failures return a bounded preview without promising a source", async t => {
  const { cwd } = fixture(t);
  const tools = createTools({ store: {
    indexContent: () => { throw Object.assign(new Error("database or disk is full"), { code: "SQLITE_FULL" }); },
    getCutoff: () => 4096
  }, getCwd: () => cwd, getSessionId: () => "store-full" });
  const result = sent(await tools.ctx_execute({ language: "nodejs", code: 'console.log("visible evidence");' }));
  assert.equal(result.sourceId, null);
  assert.match(result.output, /visible evidence/);
  assert.match(result.output, /archive not saved: insufficient local storage/);
});
