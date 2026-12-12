import assert from "node:assert/strict";
import { spawn, spawnSync } from "node:child_process";
import { once } from "node:events";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { createInterface } from "node:readline";
import { test } from "node:test";
import { fileURLToPath } from "node:url";

const repo = fileURLToPath(new URL("../", import.meta.url));

function isolatedHost(t) {
  const base = fs.mkdtempSync(path.join(os.tmpdir(), "dart-resume-"));
  const cwd = path.join(base, "work");
  const home = path.join(base, "home");
  const gemini = path.join(home, ".gemini");
  const tmp = path.join(base, "tmp");
  for (const dir of [cwd, gemini, tmp]) fs.mkdirSync(dir, { recursive: true });
  const env = {
    USERPROFILE: home, HOME: home, GEMINI_HOME: home, TEMP: tmp, TMP: tmp, TMPDIR: tmp,
    APPDATA: home, LOCALAPPDATA: home, ANTIGRAVITY_WORKSPACE_ROOT: cwd, ANTIGRAVITY_GEMINI_DIR: gemini,
    AGY_DART_HOME: path.join(home, ".agy-dart"), AGY_DART_DB_PATH: path.join(home, "context.db"),
    AGY_DART_DISABLE_QUOTA_WATCH: "1", AGY_DART_TEST_SUPPRESS_POPOUT: "1", AGY_DART_DISABLE_ISLAND_AUTORESTORE: "1"
  };
  for (const key of ["PATH", "PATHEXT", "SystemRoot", "ComSpec", "WINDIR"]) {
    if (process.env[key]) env[key] = process.env[key];
  }
  const children = [];
  t.after(async () => {
    for (const child of children) {
      if (child.exitCode === null && child.signalCode === null) child.stdin.end();
      assert.equal((await child.closedPromise)[0], 0);
      assert.equal(child.errors, "");
    }
    fs.rmSync(base, { recursive: true, maxRetries: 5 });
  });

  async function client() {
    const child = spawn(process.execPath, [path.join(repo, "context/server.js")], { cwd, env, timeout: 45000, windowsHide: true });
    children.push(child);
    child.closedPromise = once(child, "close");
    child.errors = "";
    child.stderr.on("data", d => { child.errors += d; });
    const it = createInterface({ input: child.stdout })[Symbol.asyncIterator]();
    let id = 0;
    const send = message => child.stdin.write(JSON.stringify({ jsonrpc: "2.0", ...message }) + "\n");
    async function request(method, params) {
      send({ id: ++id, method, params });
      const { value, done } = await it.next();
      assert.equal(done, false, child.errors);
      if (method === "tools/call") assert.ok(Buffer.byteLength(value) + 1 <= 8800);
      const reply = JSON.parse(value);
      assert.equal(reply.id, id);
      assert.ok(!reply.error && !reply.result.isError, value.slice(0, 300));
      return reply.result;
    }
    await request("initialize", { protocolVersion: "2024-11-05", capabilities: {}, clientInfo: { name: "retention-test", version: "1" } });
    send({ method: "notifications/initialized" });
    const call = async (name, args, sid) => JSON.parse((await request("tools/call", {
      name, arguments: { cwd, ...args }, ...(sid ? { _meta: { conversationId: sid } } : {})
    })).content[0].text);
    return { call, request };
  }
  return { client, cwd, gemini, env };
}

test("Shared MCP expands the issued instruction handle without switching another session or workspace", async t => {
  const { client, gemini, cwd, env } = isolatedHost(t);
  const sid = "retention-a";
  const dir = path.join(gemini, "antigravity", "brain", sid);
  const logs = path.join(dir, ".system_generated", "logs");
  fs.mkdirSync(logs, { recursive: true });
  const transcriptPath = path.join(logs, "transcript.jsonl");
  const events = Array.from({ length: 9 }, (_, i) => ({ type: "USER_INPUT", content: "禁止修改 src/rule-" + i + ".ts" }));
  events.push({ type: "USER_INPUT", content: "/compact" }, { type: "CHECKPOINT", content: "# Resuming from a compaction\nInspect." });
  fs.writeFileSync(transcriptPath, events.map((event, i) => JSON.stringify({ ...event, step_index: i+1,
    created_at: new Date(Date.now() - (events.length - i)*1000).toISOString() })).join("\n") + "\n");
  fs.writeFileSync(path.join(dir, "task.md"), Array.from({ length: 6 }, (_, i) => "- [ ] JOB_" + i).join("\n"));
  const hook = spawnSync(process.execPath, [path.join(repo, "hooks/pre-invocation.mjs")], {
    cwd, env: { ...env, ANTIGRAVITY_CONVERSATION_ID: sid }, timeout: 30000, windowsHide: true,
    input: JSON.stringify({ cwd, transcriptPath, invocationNum: 0, conversationId: sid, lastUserInput: "继续" }), encoding: "utf8"
  });
  assert.equal(hook.status, 0);
  assert.equal(hook.stderr, "");
  const anchor = JSON.parse(hook.stdout).injectSteps.map(s => s.systemMessage.systemMessage).join("\n");
  assert.match(anchor, /task\.md/);
  assert.equal(anchor.match(/JOB_/g).length, 3);
  const { call, request } = await client();
  const schema = (await request("tools/list", {})).tools.find(t => t.name === "ctx_search").inputSchema.properties;
  assert.ok(schema.sessionId && schema.byteOffset);
  const r = await call("ctx_resume", { sessionId: sid });
  assert.equal(r.openTasks.length, 5);
  assert.equal(r.openTasksOmitted, true);
  assert.equal(r.userConstraintCount, 9);
  assert.equal(r.userConstraints.length, 3);
  const { sourceId, sessionId, ord } = r.userConstraintLookup;
  assert.equal(sessionId, sid);
  const handle = { sourceId, ord };
  assert.equal((await call("ctx_search", handle)).chunkCount, 9);
  assert.equal((await call("ctx_search", { ...handle, sessionId }, "retention-b")).found, false);
  assert.equal((await call("ctx_search", { ...handle, sessionId: "retention-b" })).found, false);
  const other = path.join(path.dirname(cwd), "other-project");
  fs.mkdirSync(other);
  assert.equal((await call("ctx_search", { ...handle, cwd: other })).found, false);
  assert.equal((await call("ctx_search", { ...handle, scope: "all" })).found, false);
  const fresh = await client();
  assert.equal((await fresh.call("ctx_search", handle)).found, false);
  assert.equal((await fresh.call("ctx_search", { sourceId, sessionId, ord: 8 })).returned, 1);
  delete env.ANTIGRAVITY_WORKSPACE_ROOT;
  const anonymous = await client();
  const noRoot = await anonymous.call("ctx_resume", { sessionId });
  assert.equal(noRoot.userConstraintLookup.sourceId, sourceId);
  assert.equal((await anonymous.call("ctx_search", { sourceId, ord, sessionId, cwd: undefined })).chunkCount, 9);
  assert.equal((await anonymous.call("ctx_search", { sourceId, ord, cwd: undefined })).chunkCount, 9);
  fs.writeFileSync(path.join(dir, "task.md"), "- [ ] " + "核对重要改动".repeat(40));
  const clipped = await call("ctx_resume", { sessionId });
  assert.equal(clipped.openTasks.length, 1);
  assert.equal(clipped.openTasksOmitted, true);
  fs.appendFileSync(transcriptPath, JSON.stringify({ type: "USER_INPUT", content: "禁止修改 src/new.ts" }) + "\n");
  assert.equal((await call("ctx_search", handle)).found, false);
});

test("Escaped and multibyte chunks resume by byte without lost, inserted or repeated text", async t => {
  const { client } = isolatedHost(t);
  const { call } = await client();
  const content = '"'.repeat(1900) + "日志🐟 ZIPWIREMIDVALUE " + "\\".repeat(2000);
  const { sourceId } = await call("ctx_index", { content, label: "wire" });
  let body = "";
  let pages = 0;
  while (true) {
    const page = await call("ctx_search", { sourceId, ord: 0, byteOffset: Buffer.byteLength(body) });
    assert.ok(page.found && page.chunks.length === 1);
    assert.ok(++pages <= 10);
    body += page.chunks[0].body;
    if (page.nextByteOffset === undefined) break;
    assert.ok(page.hasNext && page.truncated);
    assert.equal(page.nextByteOffset, Buffer.byteLength(body));
  }
  assert.ok(pages > 1);
  assert.equal(body, content);
});
