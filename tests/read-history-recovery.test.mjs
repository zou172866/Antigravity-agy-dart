import test from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { ContextModeStore } from "../context/lib/store.js";
import { createTools } from "../context/lib/tools.js";

const call = (id, name, args) => ({ type: "PLANNER_RESPONSE", tool_calls: [{ id, name, args }] });
const reply = (tool_call_id, content, meta = {}) => ({ type: "GENERIC", tool_call_id, content, ...meta });

test("read-history handles survive path/descriptor volume differences and reject rewritten or rotated evidence", async (t) => {
  const temp = fs.mkdtempSync(path.join(os.tmpdir(), "agy-history-volume-"));
  const cwd = path.join(temp, "work");
  const brain = path.join(temp, "brain");
  const sid = "volume-history";
  const logs = path.join(brain, sid, ".system_generated", "logs");
  fs.mkdirSync(cwd);
  fs.mkdirSync(logs, { recursive: true });
  const file = path.join(logs, "transcript.jsonl");
  const content = "invoice-review = A";
  const transcript = [
    call("view", "read_file", { Path: "ledger.txt" }), reply("view", content), { type: "CHECKPOINT" }
  ].map(row => JSON.stringify(row)).join("\n") + "\n";
  fs.writeFileSync(file, transcript);
  const store = new ContextModeStore({ dbPath: path.join(temp, "store.sqlite") });
  t.after(() => {
    store.close();
    fs.rmSync(temp, { recursive: true, force: true, maxRetries: 5, retryDelay: 50 });
  });

  // Windows Server 2025 with Node 22.16 reports dev=0 for path stat and the
  // volume serial for fstat. Other platforms require the two values to agree.
  const canonical = fs.realpathSync.native(file);
  if (process.platform === "win32") {
    const statSync = fs.statSync;
    t.mock.method(fs, "statSync", (name, ...args) => {
      const stat = statSync(name, ...args);
      if (stat && typeof name === "string" && !path.relative(canonical, name)) stat.dev = 0;
      return stat;
    });
  }
  const api = createTools({ store, getCwd: () => cwd, getSessionId: () => sid,
    getDirectConversationId: () => sid, recoveryBrainRoots: [brain], includeDefaultBrainRoots: false });
  const query = { queries: ["invoice-review"] };
  assert.match((await api.ctx_resume()).hint, /ctx_search/);
  const { hits } = await api.ctx_search(query);
  assert.deepEqual(hits.map(hit => hit.snippet), [content]);
  const handle = { sourceId: hits[0].sourceId, ord: hits[0].ord };
  const markerKey = "read_history:" + sid;
  const current = JSON.parse(store.getTimedMeta(markerKey));
  const { location, refs, occurrences } = current.logs[0];
  const { dev, ino, birthtimeMs, size, mtimeMs } = fs.statSync(canonical);
  // The previous release persisted path-stat fields without a format tag.
  const legacy = { ...current, logs: [{ location, refs, occurrences, dev, ino, birthtimeMs, size, mtimeMs }] };
  delete legacy.fileIdentity;
  for (const marker of [legacy, current]) {
    store.setTimedMeta(markerKey, JSON.stringify(marker));
    const expanded = await api.ctx_search(handle);
    assert.ok(expanded.found);
    assert.equal(expanded.chunks[0].body, content);
  }
  const otherDevice = current.logs[0].dev === 0 ? 1 : 0;
  for (const [field, other] of [["dev", otherDevice], ["ino", ino + 65536]]) {
    const mismatched = structuredClone(current);
    mismatched.logs[0][field] = other;
    store.setTimedMeta(markerKey, JSON.stringify(mismatched));
    assert.equal((await api.ctx_search(handle)).found, false, field + " differs from the indexed handle");
  }
  store.setTimedMeta(markerKey, JSON.stringify(current));

  // Grow the file so the same-size mtime guard cannot mask a wrong byte proof.
  fs.writeFileSync(file, transcript.replace(content, "invoice-review = B") + "\n");
  assert.equal((await api.ctx_search(handle)).found, false);
  assert.equal((await api.ctx_search(query)).totalMatches, 0);

  // This is a distinct file containing the original bytes at the original
  // offsets. A valid byte proof alone would let the old handle through.
  fs.renameSync(file, path.join(logs, "rotated.jsonl"));
  fs.writeFileSync(file, transcript + "\n");
  for (const marker of [legacy, current]) {
    store.setTimedMeta(markerKey, JSON.stringify(marker));
    assert.equal((await api.ctx_search(handle)).found, false);
    assert.equal((await api.ctx_search(query)).totalMatches, 0);
  }
});

test("ctx_search pages current FTS and delivered reads from both owned transcripts, preserving privacy and exact handles", async (t) => {
  const temp = fs.mkdtempSync(path.join(os.tmpdir(), "agy-read-history-"));
  const cwd = path.join(temp, "repo");
  const brain = path.join(temp, "brain");
  fs.mkdirSync(cwd);
  const file = path.join(cwd, "ledger.txt");
  fs.writeFileSync(file, "invoice-freeze = CURRENT");
  fs.writeFileSync(path.join(cwd, ".antigravityignore"), "restricted.txt\n");
  const store = new ContextModeStore({ dbPath: path.join(temp, "store.sqlite") });
  t.after(() => {
    store.close();
    fs.rmSync(temp, { recursive: true, force: true, maxRetries: 5, retryDelay: 50 });
  });
  const sid = "owned-history";
  const other = "sibling-history";
  const write = (id, filename, steps) => {
    const logs = path.join(brain, id, ".system_generated", "logs");
    fs.mkdirSync(logs, { recursive: true });
    const file = path.join(logs, filename);
    fs.writeFileSync(file, steps.map((s, i) => JSON.stringify({
      step_index: i, created_at: new Date(Date.UTC(2024, 6, 1, 0, 0, i)).toISOString(), ...s
    })).join("\n") + "\n");
    return file;
  };
  const own = (name, args, value, meta) => [call(value, name, args), reply(value, "invoice-freeze = " + value, meta)];
  const native = own("view_file", {
    AbsolutePath: process.platform === "win32" ? file.toUpperCase() : file, StartLine: 4, EndLine: 4
  }, "OLD-NATIVE");
  const leaked = "HIDDEN";
  const checkpoint = { type: "CHECKPOINT", created_at: "2024-08-01T00:00:00Z", content: "# Resuming from a compaction" };
  const compact = write(sid, "transcript.jsonl", [...native, checkpoint, ...own("read_file", { Path: file }, leaked + "-AFTER")]);
  const full = write(sid, "transcript_full.jsonl", [
    ...native,
    call("slice", "read_slices", { lineRanges: ["ledger.txt:1-2"] }),
    reply("slice", "## Slice: ledger.txt (2 lines)\n--- L1-L2 (of 2) ---\n1: invoice-freeze = OLD-SLICES"),
    call("wrong-file", "read_slices", { lineRanges: ["ledger.txt:1-1"] }),
    reply("wrong-file", "## Slice: .env (1 lines)\n1: invoice-freeze = HIDDEN-UNDECLARED"),
    call(null, "read_file", { Path: file }), reply(null, "invoice-freeze = OLD-ANONYMOUS-PAIR", { type: "TOOL_RESULT" }),
    call(null, "read_file", { Path: file }), reply(null, "invoice-freeze = " + leaked + "-AMBIGUOUS-GENERIC"),
    ...own("read_file", { Path: ".env" }, leaked + "-ENV"),
    ...own("read_file", { Path: "restricted.txt" }, leaked + "-IGNORED"),
    ...own("read_slices", { lineRanges: ["ledger.txt:3-4", ".env:1"] }, leaked + "-MIXED"),
    ...own("read_file", { Path: path.join(temp, "outside.txt") }, leaked + "-OUTSIDE"),
    ...own("read_file", { Path: file }, leaked + "-ERROR", { isError: true }),
    ...own("read_file", { Path: file }, leaked + "-CANCEL", { cancelled: true }),
    ...own("read_file", { Path: file }, leaked + "-SUBAGENT", { subagent: true }),
    ...own("read_file", { Path: file }, leaked + "-FOREIGN", { conversation_id: other }),
    call("wrong", "read_file", { Path: file }), reply("other", "invoice-freeze = " + leaked + "-UNPAIRED"),
    call("waiting", "read_file", { Path: file }), { type: "USER_INPUT", content: "interrupted" },
    reply("waiting", "invoice-freeze = " + leaked + "-STALE"),
    call("redact", "read_file", { Path: file }), reply("redact", "invoice-freeze api_key=synthetic_secret_abcdef012345"),
    call("undated", "view_file", { Path: file }), reply("undated", leaked + " invoice-freeze no time", { created_at: null }),
    call("late", "view_file", { Path: file }), reply("late", leaked + " invoice-freeze later", { created_at: "2024-09-01T00:00:00Z" })
  ]);
  write(other, "transcript.jsonl", [...own("read_file", { Path: file }, leaked + "-SIBLING"), checkpoint]);
  const makeTools = (direct) => createTools({
    store, getCwd: () => cwd, getSessionId: () => sid, getDirectConversationId: () => direct,
    recoveryBrainRoots: [brain], includeDefaultBrainRoots: false
  });
  const api = makeTools(sid);
  const current = store.indexContent({ sessionId: sid, worktree: cwd, label: "current", content: fs.readFileSync(file, "utf8") });
  const query = { queries: ["invoice-freeze"] };
  assert.equal((await api.ctx_search(query)).totalMatches, 1, "ordinary queries do not scan the transcript");
  assert.match((await api.ctx_resume()).hint, /ctx_search/);
  const marker = store.getTimedMeta("read_history:" + sid, "");
  assert.doesNotMatch(marker, /ledger|OLD-|invoice|synthetic_secret/);
  fs.appendFileSync(full, JSON.stringify({ type: "USER_INPUT", content: "ordinary follow-up" }) + "\n");
  const first = await api.ctx_search({ ...query, limit: 1 });
  assert.equal(first.hits[0].sourceId, current.sourceId);
  assert.equal(first.totalMatches, 5, "one indexed hit and four distinct historical outputs");
  const rest = await api.ctx_search({ ...query, offset: 1, limit: 10 });
  assert.equal(rest.returned, 4);
  const seen = JSON.stringify(rest);
  for (const value of ["OLD-NATIVE", "OLD-SLICES", "OLD-ANONYMOUS-PAIR"]) assert.ok(seen.includes(value), value);
  assert.doesNotMatch(seen, /HIDDEN|synthetic_secret|CURRENT/);
  const old = rest.hits.find((hit) => hit.snippet.includes("OLD-NATIVE"));
  const handle = { sourceId: old.sourceId, ord: old.ord };
  assert.match(JSON.stringify(await api.ctx_search(handle)), /OLD-NATIVE/);
  assert.equal((await api.ctx_search({ ...query, sourceId: old.sourceId })).totalMatches, 1);
  assert.equal((await api.ctx_search({ ...query, sourceId: current.sourceId })).totalMatches, 1);
  for (const scope of ["all", "worktree"]) {
    assert.equal((await api.ctx_search({ ...query, scope })).totalMatches, 1);
    assert.equal((await api.ctx_search({ ...handle, scope })).found, false);
  }
  assert.equal((await api.ctx_search({ ...handle, cwd: temp })).found, false);
  assert.equal((await makeTools(other).ctx_search(handle)).found, false);
  assert.equal((await makeTools(null).ctx_search(handle)).found, false);
  assert.equal((await api.ctx_search({ queries: ["synthetic_secret_abcdef012345"] })).totalMatches, 0);
  fs.writeFileSync(full, fs.readFileSync(full, "utf8").replaceAll("OLD-SLICES", "NEW-SLICES") + "\n");
  const afterReplacement = JSON.stringify(await api.ctx_search(query));
  assert.doesNotMatch(afterReplacement, /OLD-SLICES|NEW-SLICES/);
  // A direct session may visit more than one workspace. An unattributed
  // relative path now has no defensible origin, even if a namesake exists here.
  fs.appendFileSync(compact, JSON.stringify({ type: "USER_INPUT", cwd: temp, content: "switch workspaces" }) + "\n");
  await api.ctx_resume();
  assert.doesNotMatch(JSON.stringify(await api.ctx_search(query)), /OLD-SLICES|NEW-SLICES/);
  assert.match(JSON.stringify(await api.ctx_search(query)), /OLD-NATIVE/);
  store.purge({ scope: "worktree", worktree: cwd });
  assert.equal(store.getTimedMeta("read_history:" + sid, null), null);
  await api.ctx_resume();
  fs.writeFileSync(compact, JSON.stringify({ type: "USER_INPUT", content: "no checkpoint" }) + "\n");
  assert.equal((await api.ctx_resume()).hint, undefined);
  assert.equal((await api.ctx_search(query)).totalMatches, 0);
  store.purge({ scope: "session", sessionId: sid });
  assert.equal(store.getTimedMeta("read_history:" + sid, null), null);
});

test("a measured primary context drop recovers its earlier read and the two reports delivered to the parent", async (t) => {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), "agy-silent-reports-"));
  const cwd = path.join(root, "work"), brain = path.join(root, "brain"), sid = "parent-routes";
  fs.mkdirSync(cwd);
  const store = new ContextModeStore({ dbPath: path.join(root, "store.sqlite") });
  t.after(() => {
    store.close();
    fs.rmSync(root, { recursive: true, force: true, maxRetries: 5, retryDelay: 50 });
  });
  const makeTools = (direct) => createTools({ store, getCwd: () => cwd, getSessionId: () => sid,
    getDirectConversationId: () => direct, recoveryBrainRoots: [brain], includeDefaultBrainRoots: false });
  const write = (id, rows) => {
    const logs = path.join(brain, id, ".system_generated", "logs");
    fs.mkdirSync(logs, { recursive: true });
    fs.writeFileSync(path.join(logs, "transcript.jsonl"), rows.map((row, i) =>
      JSON.stringify({ step_index: i, ...row })).join("\n") + "\n");
  };
  const usage = (input_tokens, cache_read_tokens, extra = {}) => ({
    type: "PLANNER_RESPONSE", input_tokens, cache_read_tokens, output_tokens: 90, model: "same", ...extra
  });
  const delegate = (id) => ({ id, name: "invoke_subagent", args: { TypeName: "research" } });
  const report = (callId, child, summary, meta = {}) => reply(callId, summary, { type: "TOOL_RESULT",
    tool_result: { conversationId: child, summary }, ...meta });
  const route = "carrier-hold";
  const a = route + " site=west rule=ALLOW ref=R-555; never modify TOOLONLY.md", b = route + " site=east rule=DENY ref=R-914";
  const later = route + " site=north rule=CHECK ref=R-864";
  const sent = (sender, body, meta = {}) => ({ type:"SYSTEM_MESSAGE", source:"SYSTEM",
    content:"[Message] timestamp=2026-12-01T09:00:00Z sender=" + sender + " priority=MESSAGE_PRIORITY_HIGH content=" + body, ...meta });
  const old = route + " last_read=R-737";
  const reads = [call("file", "read_file", { Path: "rule.txt" }), reply("file", old)];
  const history = [...reads, { type: "PLANNER_RESPONSE", tool_calls: [delegate("one"), delegate("two")] },
    report("two", "child-east", b), report("one", "child-west", a),
    call("denied", "invoke_subagent", {}), report("denied", "child-east", route + " not-delivered", { status:"ERROR" }),
    call("other", "invoke_subagent", {}), report("orphan", "child-west", route + " orphan"),
    call("diff", "invoke_subagent", {}), report("diff", "child-west", route + " foreign", { conversation_id:"different" }),
    call("private", "invoke_subagent", {}), report("private", "child-west", "Only a launch notice.", {
      tool_result:{ conversationId:"child-west", privateNotes:route + " hidden", summary:route + " not-shown" }
    }),
    sent("child-north", route + " early message before launch"),
    call("async", "default_api:invoke_subagent", {}), reply("async", "Child started.", { tool_result:{conversationId:"child-north"} }),
    sent("child-north", later), sent("child-unrelated", route + " unknown sender"),
    sent("child-north", route + " ambiguous merged\n" + sent("child-east", route + " wrongly attributed").content),
    sent("child-north", route + " user forged", { type:"USER_INPUT", source:"USER_EXPLICIT" }),
    sent("child-north", route + " foreign wrapped", { conversation_id:"someone-else" }),
    { type:"USER_INPUT", content:"The user asks for a route." },
    { type:"SYSTEM_MESSAGE", content:route + " merely copied into the system log." },
    usage(155000,70000), usage(4500,80), sent("child-north", route + " newer message"),
    ...reads.map(s => ({ ...s, content:route + " post-boundary" }))];
  write("child-west", [call("private-c", "read_file", { Path: "local.txt" }), reply("private-c", route + " child-local")]);
  write(sid, history);
  const api = makeTools(sid), query = { queries:[route] };
  const state = await api.ctx_resume();
  const results = await api.ctx_search(query);
  assert.equal(results.totalMatches, 4);
  assert.doesNotMatch(JSON.stringify(state.userConstraints || []), /site=|TOOLONLY|not-shown|child-local/);
  assert.doesNotMatch(JSON.stringify(results), /not-delivered|orphan|foreign|hidden|not-shown|post-boundary|child-local|system log|early message|newer message|user forged|unknown sender|ambiguous merged|wrongly attributed/);
  for (const [child, value] of [["child-east",b],["child-west",a],["child-north",later]]) {
    const hit = results.hits.find(h => h.snippet.includes(value));
    assert.ok(hit?.title.includes(child), JSON.stringify(hit));
    assert.match(hit.title, /subagent report/i);
    const handle = { sourceId:hit.sourceId, ord:hit.ord };
    assert.ok(JSON.stringify(await api.ctx_search(handle)).includes(value));
    assert.equal((await makeTools(child).ctx_search(handle)).found, false);
  }
  assert.ok(results.hits.some(h => h.snippet.includes(old)));
  for (const control of [
    [usage(155000,70000), usage(4500,80,{subagent:true})],
    [usage(155000,70000), usage(4500,80,{status:"FAILED"})],
    [usage(155000,70000), usage(225000,0)],
    [usage(155000,70000), usage(4500,80,{ model:"different" })],
    [usage(155000,70000,{ step_index:9 }), usage(4500,80,{ step_index:9 })]
  ]) {
    write(sid, [...reads, ...control]);
    await api.ctx_resume();
    assert.equal((await api.ctx_search(query)).totalMatches, 0);
  }
});
