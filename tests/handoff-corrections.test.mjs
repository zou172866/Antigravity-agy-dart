import assert from "node:assert/strict";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import test from "node:test";
import {
  extractSessionRecoveryAnchors, extractUserConstraintsFromMessages, recoveryInstructionKind
} from "../context/lib/handoff.js";

function current(...turns) {
  return extractUserConstraintsFromMessages(turns, {
    maxItems: 32, maxItemBytes: 1024, maxTotalBytes: 16384
  }).map(item => item.text);
}

function session(t) {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), "dart-corrections-"));
  t.after(() => fs.rmSync(root, { recursive: true, maxRetries: 3 }));
  const sid = "corrected";
  const dir = path.join(root, sid);
  fs.mkdirSync(dir);
  return {
    dir,
    recover: () => extractSessionRecoveryAnchors(sid, {
      brainRoots: [root], includeDefaultRoots: false, constraintDetail: true
    })
  };
}

test("a generic file withdrawal applies to that path alone across checkpoints", t => {
  const { dir, recover } = session(t);
  const unrelated = "允许修改 src/other.ts";
  const revoke = "撤销刚才对 src/a.ts 的授权";
  const user = text => ({ type: "USER_INPUT", content: "<USER_REQUEST>\n" + text + "。\n</USER_REQUEST>" });
  const checkpoint = { type: "CHECKPOINT", content: "# Resuming from a compaction" };
  const steps = [user(unrelated), user("允许读取 src/a.ts"), user("现在允许修改 src/a.ts"), checkpoint,
    user(revoke), user("/compact"), checkpoint, user("继续")];
  fs.writeFileSync(path.join(dir, "transcript.jsonl"), steps.map(s => JSON.stringify(s)).join("\n") + "\n");
  const result = recover();
  assert.deepEqual(result.userConstraints, [revoke, unrelated]);
  assert.deepEqual(result.fullUserConstraints, [revoke, unrelated]);
  assert.equal(recoveryInstructionKind(revoke), "revocation");
  assert.deepEqual(current("禁止读取 src/a.ts", revoke), [revoke, "禁止读取 src/a.ts"]);
  assert.deepEqual(current("允许读取 src/a.ts", "允许修改 src/a.ts", "撤销刚才对 src/a.ts 的修改授权"),
    ["撤销刚才对 src/a.ts 的修改授权", "允许读取 src/a.ts"]);
  for (const stop of ["请" + revoke, "请撤销对 src/a.ts 的修改授权", "Please revoke your permission to edit src/a.ts."]) {
    assert.deepEqual(current(unrelated, "允许修改 src/a.ts", stop), [stop, unrelated]);
  }
  const ambiguous = "撤销刚才对这个文件的授权";
  fs.writeFileSync(path.join(dir, "transcript.jsonl"), [user(unrelated), user(ambiguous), checkpoint]
    .map(s => JSON.stringify(s)).join("\n") + "\n");
  const uncertain = recover();
  assert.deepEqual(uncertain.fullUserConstraints, [ambiguous]);
  assert.equal(uncertain.userConstraintsIncomplete, true);
});

test("same-turn order, read-only switches and exclusive scopes retire stale edit grants", () => {
  const grant = "现在允许修改 src/a.ts", read = "允许查看 src/a.ts", ban = "禁止修改 src/b.ts";
  const withdrawal = "撤销刚才对 src/a.ts 的授权";
  assert.deepEqual(current(grant + "。" + withdrawal + "。"), [withdrawal]);
  for (const stop of ["请改为只读检查", "请改为只读检查，不要修改任何文件", "现在只能修改 tests/a.ts", "禁止修改任何文件",
    "现在只能修改 tests/a.ts 和 tests/b.ts", "现在只能修改 tests/a.ts、tests/b.ts",
    "Do not modify any files.", "Switch to read-only mode."]) {
    assert.deepEqual(current(ban, read, grant, stop), [stop, read, ban]);
    assert.ok(current(stop, grant).includes(grant));
  }
  const enGrant = "You may edit src/a.ts.", noLonger = "You are no longer allowed to edit src/a.ts.";
  for (const condition of ["前提是测试通过", "仅当审核通过", "只有负责人点头"]) {
    assert.deepEqual(current(ban, grant, "现在只能修改 src/b.ts。" + condition + "。"), [ban]);
  }
  assert.deepEqual(current(grant, "现在只能修改 tests/a.ts。如果出错请告诉我。"), ["现在只能修改 tests/a.ts"]);
  assert.deepEqual(current(enGrant, noLonger), [noLonger]);
  assert.deepEqual(current(noLonger, enGrant), [enGrant]);
  assert.deepEqual(current(enGrant, "You are no longer allowed to edit src/a.ts and src/b.ts."),
    ["You are no longer allowed to edit src/a.ts", "You are no longer allowed to edit src/b.ts"]);
});

test("release cancellations are scoped to the named version or the entire release", () => {
  const a = "我批准发布版本 v1.0.0", b = "我批准发布版本 v1.0.1";
  const cancel = "取消发布版本 v1.0.0", pause = "先不要发布";
  assert.deepEqual(current(a, b, cancel), [cancel, b]);
  assert.deepEqual(current(a, b, pause), [pause]);
  assert.deepEqual(current(a, b, "先不要发布，等我确认。"), ["先不要发布，等我确认"]);
  assert.deepEqual(current(cancel + "。" + a), [a]);
  for (const example of ["“先不要发布”", "先不要发布吗？", "示例：\n" + cancel, "如果审核失败，先不要发布"]) {
    assert.deepEqual(current(a, example), [a]);
  }
});

test("spoken corrections survive compaction verbatim in both preview and full retrieval", t => {
  const { dir, recover } = session(t);
  const grant = "现在允许修改 src/a.ts", approve = "我批准发布版本 v3.7.4";
  const user = text => ({ type: "USER_INPUT", content: "<USER_REQUEST>\n" + text + "。\n</USER_REQUEST>" });
  const checkpoint = { type: "CHECKPOINT", content: "# Resuming from a compaction" };
  for (const [old, correction, kind] of [
    [grant, "宝宝，撤销刚才对 src/a.ts 的授权", "revocation"],
    [grant, "先别动代码了，帮我看看就行", "restriction"],
    [grant, "源码先别动了，只能改 tests/a.ts", "scope"],
    [grant, "src/a.ts 先别改了", "restriction"],
    [approve, "宝宝，先别发版了，等我点头", "revocation"],
    [approve, "这次先不发 v3.7.4 了", "revocation"]
  ]) {
    const steps = [user(old), checkpoint, user(correction), user("/compact"), checkpoint, user("继续")];
    fs.writeFileSync(path.join(dir, "transcript.jsonl"), steps.map(s => JSON.stringify(s)).join("\n") + "\n");
    const r = recover();
    assert.deepEqual(r.userConstraints, [correction], correction);
    assert.deepEqual(r.fullUserConstraints, [correction], correction);
    assert.equal(recoveryInstructionKind(correction), kind, correction);
    assert.deepEqual(current(old + "。" + correction + "。"), [correction]);
  }
});

test("spoken restrictions are scoped to the intended file, action or version", () => {
  const a = "现在允许修改 src/a.ts", b = "现在允许修改 src/b.ts", read = "允许查看 src/a.ts";
  const pause = "宝宝，先别发版了，等我点头", scope = "源码也先别动了，只能改 tests/settle.test.js";
  const first = "我批准发布版本 v3.7.4", second = "我批准发布版本 v3.7.40";
  const cancel = "这次先不发 v3.7.4 了";
  assert.deepEqual(current(first, second, cancel), [cancel, second]);
  assert.deepEqual(current(first, second, cancel, first), [first, second]);
  assert.deepEqual(current(a, b, read, first, second, pause + "。" + scope + "。"), [pause, scope, read]);
  assert.deepEqual(current(a, b, read, "先别动代码了，帮我看看就行"), ["先别动代码了，帮我看看就行", read]);
  const stop = "宝宝，撤销刚才对 src/a.ts 的授权";
  assert.deepEqual(current(a, b, read, stop), [stop, b]);
  for (const ban of ["src/a.ts 先别改了", "宝宝，先别改 src/a.ts 了", "先别动 `src/a.ts`", "src/a.ts先不要改了"]) {
    assert.deepEqual(current(a, b, read, ban), [ban, read, b], ban);
    assert.deepEqual(current(a, ban, a), [a]);
  }
});

test("spoken wording never promotes quotes, questions, examples or conditions to decisions", () => {
  const old = "我批准发布版本 v3.7.4", edit = "现在允许修改 src/a.ts";
  for (const example of ["宝宝，先别发版了吗？", "“宝宝，先别发版了，等我点头”",
    "如果遇到问题，这次先不发 v3.7.4 了", "示例：\n宝宝，先别发版了，等我点头",
    "宝宝，撤销刚才对 src/a.ts 的授权吗？", "宝宝，先不发 README 了"]) {
    assert.deepEqual(current(old, edit, example), [edit, old], example);
  }
  const deny = "禁止修改 tests/a.ts";
  assert.deepEqual(current(deny, edit, "源码先别动了，只能改 tests/a.ts。前提是测试通过。"), [deny]);
  assert.deepEqual(current(deny, "宝宝，如果批准，允许修改 tests/a.ts。"), [deny]);
});

test("a separate prerequisite cannot turn a spoken editing scope into an unconditional grant", t => {
  const { dir, recover } = session(t);
  const deny = "禁止修改 tests/a.ts", old = "现在允许修改 src/a.ts";
  for (const message of [
    "如果审核通过：\n源码先别动了，只能改 tests/a.ts。",
    "如果测试通过才按下面的范围操作：\n宝宝，只能改 tests/a.ts。",
    "宝宝，假如验收成功，\r\n只能改 tests/a.ts。",
    "If the review passes:\nOnly edit tests/a.ts."
  ]) {
    const steps = [deny, old, message].map(content => ({ type: "USER_INPUT", content }));
    fs.writeFileSync(path.join(dir, "transcript.jsonl"), steps.map(s => JSON.stringify(s)).join("\n") + "\n");
    const result = recover();
    assert.deepEqual(result.userConstraints, [deny], message);
    assert.deepEqual(result.fullUserConstraints, [deny], message);
    assert.equal(result.userConstraintsIncomplete, true, message);
  }
  const scope = "源码先别动了，只能改 tests/a.ts";
  assert.deepEqual(current(old, scope + "。\n如果出错请告诉我。"), [scope]);
});

test("task checklists skip fenced examples and keep indented qualifications", t => {
  const { dir, recover } = session(t);
  const task = path.join(dir, "task.md");
  fs.writeFileSync(task, [
    "~~~md", "- [ ] 示例操作", "~~~", "- [ ] 迁移数据库", "  仅限测试库，不可操作生产库。",
    "  ````md", "  - [/] 示例操作二", "  ```", "  - [ ] 示例操作三", "  ````",
    "  - [/] 验证结果", "    仅使用模拟数据", "- [x] 已完成", "  后续备注",
    "说明文字", "```md", "- [ ] unclosed example"
  ].join("\r\n"));
  const result = recover();
  assert.deepEqual(result.openTasks, ["[ ] 迁移数据库 仅限测试库，不可操作生产库。", "[/] 验证结果 仅使用模拟数据"]);
  assert.equal(result.openTasksOmitted, undefined);
  fs.writeFileSync(task, "- [ ] 验证\n  " + "演练".repeat(80) + " 仅限测试库\n");
  const clipped = recover();
  assert.equal(clipped.openTasksOmitted, true);
  assert.ok(!clipped.openTasks[0].includes("�"));
});
