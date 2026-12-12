import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";

const server = fileURLToPath(new URL("../fast/mcp-server.mjs", import.meta.url));

function fixture(t, files) {
  const cwd = fs.mkdtempSync(path.join(os.tmpdir(), "dart-check-output-"));
  t.after(() => fs.rmSync(cwd, { recursive: true, force: true, maxRetries: 5 }));
  for (const [name, script] of Object.entries(files)) fs.writeFileSync(path.join(cwd, name), script);
  return (name, args) => {
    const child = spawnSync(process.execPath, [server], {
      cwd, windowsHide: true, timeout: 20000, encoding: "utf8",
      env: {
        ...process.env, HOME: cwd, USERPROFILE: cwd, AGY_DART_HOME: cwd,
        AGY_DART_CONFIG_PATH: path.join(cwd, "config.json"), AGY_DART_DB_PATH: path.join(cwd, "checks.db")
      },
      input: JSON.stringify({
        jsonrpc: "2.0", id: 1, method: "tools/call", params: { name, arguments: { cwd, ...args } }
      }) + "\n"
    });
    assert.equal(child.status, 0, child.error?.message || child.stderr);
    assert.equal(child.stderr, "");
    assert.ok(Buffer.byteLength(child.stdout) <= 8800);
    const { result } = JSON.parse(child.stdout);
    assert.equal(result?.isError, false, child.stdout);
    const text = result.content[0].text;
    assert.ok(text.isWellFormed());
    return text;
  };
}

test("compact successful checks preserve all short receipts even with a warning or summary", t => {
  const red = "service=opal\nrollout_allowed=false\nchecked=12";
  const blue = "service=amber\nrollout_allowed=true\nchecked=9\n9 tests passed";
  const call = fixture(t, {
    "red.cjs": 'console.log(' + JSON.stringify(red) + ')',
    "blue.cjs": 'console.log(' + JSON.stringify(blue) + '); console.error("warning: optional mode")'
  });
  const commands = ["node red.cjs", "node blue.cjs"].map(command => ({ command }));
  for (const outputMode of [undefined, "compact", "full"]) {
    const text = call("run_checks", { commands, outputMode });
    assert.match(text, /Checks: 2\/2 passed/);
    assert.ok(text.includes(red), text);
    assert.ok(text.includes(blue), text);
    assert.match(text, /warning: optional mode/);
  }
  const edit = call("apply_edits", { edits: [{ path: "out.txt", create: "ok" }], verify: "node red.cjs" });
  assert.match(edit, /Verify \[PASS/);
  assert.ok(edit.includes(red), edit);
});

test("oversized generic checks flag omissions and keep decision fields alongside diagnostics", t => {
  const call = fixture(t, {
    "log.cjs": [
      'for (let i = 0; i < 1200; i++) console.log("正在检查🌐=" + i);',
      'console.log("service=opal");',
      'console.log("rollout_allowed=false");',
      'console.log("warning: optional mode");',
      'for (let i = 1200; i < 2400; i++) console.log("正在检查🌐=" + i);',
      'console.log("checked=12");'
    ].join("\n")
  });
  const text = call("run_checks", { commands: [{ command: "node log.cjs" }], maxChars: 500 });
  assert.ok(text.length <= 500);
  assert.match(text, /omitted.*outputMode.*full/i);
  for (const line of ["service=opal", "rollout_allowed=false", "warning: optional mode", "checked=12"]) {
    assert.ok(text.includes(line), text);
  }
});

test("progress and warning floods cannot silently replace a rollout restriction with PASS", t => {
  const call = fixture(t, {
    "status.cjs": [
      'console.log("service=opal");',
      'for (let i = 0; i < 1200; i++) console.log("progress_" + i + "=true");',
      'console.log("rollout_allowed=false\\nblocked=true\\n禁止上线，等待审核🌐");',
      'for (let i = 0; i < 1200; i++) console.log("warning: retry " + i);',
      'console.log("checked=12");'
    ].join("\n"),
    "other.cjs": 'console.log("x".repeat(420))'
  });
  for (const options of [{}, { maxChars: 500 }]) {
    const text = call("run_checks", { ...options, commands: ["node status.cjs", "node other.cjs"] });
    assert.ok(text.length <= (options.maxChars ?? 8000));
    assert.match(text, /omitted.*outputMode.*full/i);
    assert.match(text, /warning: retry/);
    for (const line of ["service=opal", "rollout_allowed=false", "blocked=true", "禁止上线，等待审核🌐", "checked=12"]) {
      assert.ok(text.includes(line), line);
    }
    assert.doesNotMatch(text, /rollout_allowed=true/);
  }
});

test("oversized checks preserve distinct changes of decision in their original order", t => {
  const call = fixture(t, {
    "gate.cjs": [
      'console.log("rollout_allowed=true\\nheartbeat=true\\n".repeat(700));',
      'console.log("rollout_allowed=false");',
      'console.log("rollout_allowed=true\\nheartbeat=true\\n".repeat(700));',
      'console.log("done");'
    ].join("\n")
  });
  const text = call("run_checks", { commands: ["node gate.cjs"], maxChars: 500 });
  assert.match(text, /rollout_allowed=true[\s\S]*rollout_allowed=false[\s\S]*rollout_allowed=true/);
  assert.match(text, /omitted/);
});

test("a changing progress counter cannot bury a single conflicting decision", t => {
  const call = fixture(t, {
    "counter.cjs": 'for (let i = 0; i < 850; i++) console.log("seq=" + i + " verified=true rollout_allowed=" + (i !== 400));'
  });
  const text = call("run_checks", { commands: ["node counter.cjs"], maxChars: 500 });
  assert.match(text, /rollout_allowed=true[\s\S]*seq=400 verified=true rollout_allowed=false[\s\S]*rollout_allowed=true/);
  assert.ok(text.length <= 500);
});

test("a byte-limited receipt preserves quoted and Chinese decisions between diagnostics", t => {
  const call = fixture(t, {
    "unicode.cjs": [
      'const progress = "警告：校验处理中🌐\\n".repeat(200);',
      'console.log(progress);',
      'console.log(JSON.stringify({service:"订单", blocked:true}));',
      'console.log("禁止上线，等待审核🌐");',
      'console.log(progress);'
    ].join("\n")
  });
  const text = call("run_checks", { commands: ["node unicode.cjs"] });
  assert.ok(text.includes('{"service":"订单","blocked":true}'));
  assert.match(text, /禁止上线，等待审核🌐/);
  assert.match(text, /omitted/);
});

test("fast failure filtering keeps TAP directives and their reasons but removes ordinary passing noise", t => {
  const call = fixture(t, {
    "fail.cjs": [
      'console.log("ok 1 - noise");',
      'console.log("ok 2 - gated # SKIP REQUIRES_SAFE_TEST_DATABASE");',
      'console.log("    ok 3 - later # todo awaiting fixture");',
      'console.log("not ok 4 - missing manifest");',
      'process.exitCode = 1;'
    ].join("\n")
  });
  const text = call("run_checks", { commands: [{ command: "node fail.cjs" }] });
  assert.match(text, /\[FAIL \(exit 1\)/);
  assert.doesNotMatch(text, /ok 1 - noise/);
  assert.match(text, /# SKIP REQUIRES_SAFE_TEST_DATABASE/);
  assert.match(text, /# todo awaiting fixture/);
  assert.match(text, /not ok 4 - missing manifest/);
});

test("a flood of TAP directives cannot evict a real failure from a compact check", t => {
  const call = fixture(t, {
    "fail.cjs": [
      'const lines = Array.from({ length: Number(process.argv[2]) }, (_, i) =>',
      '  "ok " + (i+1) + " - fixture # SKIP depends on run " + i + (process.argv[3] || ""));',
      'lines.splice(lines.length / 2, 0, "not ok 211 - actual failure", "  error: ROOT_CAUSE_551");',
      'console.log(lines.join("\\n")); process.exitCode = 1;'
    ].join("\n"),
    "other.cjs": 'console.log("x".repeat(1000))'
  });
  const check = (text, maxChars) => {
    assert.ok(text.length <= maxChars);
    assert.match(text, /not ok 211 - actual failure/);
    assert.match(text, /error: ROOT_CAUSE_551/);
    assert.match(text, /# SKIP/);
    assert.match(text, /omitted|truncated/);
  };
  for (const maxChars of [500, undefined]) {
    check(call("run_checks", { commands: ["node fail.cjs 420"], maxChars }), maxChars ?? 8000);
  }
  // Fits the initial character budget, but not the final share of a multi-command batch.
  check(call("run_checks", { commands: ["node fail.cjs 9", "node other.cjs"], maxChars: 500 }), 500);
  // UTF-8 size alone exceeds the response budget.
  check(call("run_checks", { commands: ["node fail.cjs 110 " + "数据库".repeat(8)] }), 8000);
  check(call("apply_edits", { edits: [{ path: "out.txt", create: "ok" }], verify: "node fail.cjs 420",
    maxVerifyChars: 300 }), 500);
});
