import test from "node:test";
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";
import {
  applyFilterRule,
  compactPassingTestOutput,
  extractFailureExcerpt,
  MAX_FILTERED_OUTPUT_BYTES
} from "../hooks/filter-rules.mjs";

test("CLI preserves TAP SKIP and TODO reasons and the real test process exit code", (t) => {
  const cwd = fs.mkdtempSync(path.join(os.tmpdir(), "dart-tap-filter-"));
  t.after(() => fs.rmSync(cwd, { recursive: true, force: true }));
  const env = {
    ...process.env, HOME: cwd, USERPROFILE: cwd, AGY_DART_HOME: cwd,
    AGY_DART_DB_PATH: path.join(cwd, "context.db"), AGY_DART_DISABLE_COMPILE_CACHE: "1"
  };
  delete env.NODE_TEST_CONTEXT;
  const cli = fileURLToPath(new URL("../hooks/cli-filter.mjs", import.meta.url));
  const command = "node --test --test-reporter=tap case.cjs";
  const encoded = "b:" + Buffer.from(command).toString("base64url");
  for (const status of [0, 1]) {
    fs.writeFileSync(path.join(cwd, "case.cjs"), [
      'const test = require("node:test");',
      'test("database", { skip: "REQUIRES_SAFE_TEST_DATABASE" }, () => {});',
      'test("suite", async t => {',
      '  await t.test("nested", { todo: "WAIT_FOR_SCHEMA" }, () => {});',
      '});',
      status ? 'test("active", () => { throw new Error("REAL_BROKEN_CASE"); });' : ""
    ].join("\n"));
    const r = spawnSync(process.execPath, [cli, "--rule", "test-runner", "--b64", encoded, "--orig-b64", encoded], {
      cwd, env, encoding: "utf8", windowsHide: true, timeout: 20000
    });
    assert.equal(r.status, status, r.stderr || r.error?.message);
    assert.equal(r.stderr, "");
    assert.match(r.stdout, /# SKIP REQUIRES_SAFE_TEST_DATABASE/);
    assert.match(r.stdout, /# TODO WAIT_FOR_SCHEMA/);
    if (status) assert.match(r.stdout, /REAL_BROKEN_CASE/);
    assert.ok(Buffer.byteLength(r.stdout) <= MAX_FILTERED_OUTPUT_BYTES + 1);
  }
});

test("TAP directives remain visible without treating them as real failures or retaining ordinary passes", () => {
  const raw = [
    "TAP version 13", "ok 1 - pure pass", "ok 2 - literal \\# SKIP in a title",
    "    ok 1 - nested # skip no credentials", "    ok 2#TODO awaiting data",
    "not ok 3 - deferred # TODO known issue", "  ---", "  error: 'deferred problem'", "  ...",
    "not ok 4 - actual failure", "  ---", "  error: 'real problem'", "  ...", "# fail 1"
  ].join("\n");
  const { filteredText } = applyFilterRule("test-runner", raw, "", 1);
  assert.match(filteredText, /# skip no credentials/);
  assert.match(filteredText, /#TODO awaiting data/);
  assert.match(filteredText, /# TODO known issue/);
  assert.doesNotMatch(filteredText, /pure pass|literal/);
  assert.match(extractFailureExcerpt(filteredText), /real problem/);
  assert.doesNotMatch(extractFailureExcerpt(filteredText), /deferred problem/);
});

test("long TAP previews prioritize directives and totals over unrelated middle output", () => {
  const noise = Array.from({ length: 640 }, (_, i) => "# progress " + String.fromCodePoint(0x4e00 + i).repeat(10));
  const directives = ["    ok 1 - database # SKIP 缺少数据源", "    ok 2 - service # TODO 修复接口"];
  noise.splice(317, 0, ...directives);
  const passing = ["TAP version 13", ...noise, "ok 3 - regular", "# skipped 1", "# todo 1"].join("\n");
  const failing = passing + "\nnot ok 4 - crash\n  error: 'real failure'\n# fail 1";
  const preview = compactPassingTestOutput(passing, 2000, 1100);
  assert.ok(preview.length <= 1100 && Buffer.byteLength(preview) <= 2000);
  const success = applyFilterRule("test-runner", passing, "", 0, { sourceId: "pass-tap" });
  const failure = applyFilterRule("test-runner", failing, "", 1, { sourceId: "fail-tap" });
  for (const text of [preview, success.filteredText, failure.filteredText]) {
    for (const line of directives) assert.ok(text.includes(line.trim()), line);
    assert.match(text, /# skipped 1/);
    assert.match(text, /# todo 1/);
    assert.ok(Buffer.byteLength(text) <= MAX_FILTERED_OUTPUT_BYTES);
    assert.doesNotMatch(text, /\uFFFD/);
  }
  assert.match(failure.filteredText, /real failure/);
  assert.match(failure.filteredText, /fail-tap/);
  assert.match(success.filteredText, /pass-tap/);
});

test("many skipped tests mentioning errors do not displace the real failure", () => {
  const lines = Array.from({ length: 420 }, (_, i) => `ok ${i + 1} - fixture # SKIP error in case ${i}`);
  lines.splice(210, 0, "not ok 211 - actual failure", "  error: ROOT_CAUSE_551");
  for (const maxBytes of [500, 1200, MAX_FILTERED_OUTPUT_BYTES]) {
    const { filteredText, filteredBytes } = applyFilterRule("test-runner", lines.join("\n"), "", 1,
      { maxBytes, sourceId: "trial" });
    assert.ok(filteredBytes <= maxBytes);
    assert.match(filteredText, /not ok 211 - actual failure/);
    assert.match(extractFailureExcerpt(filteredText), /ROOT_CAUSE_551/);
    assert.match(filteredText, /# SKIP error in case/);
    assert.match(filteredText, /TAP directives omitted/);
  }
});

test("repetition folding preserves distinct TAP result numbers, including Playwright output", () => {
  const cases = Array.from({ length: 6 }, (_, i) => `ok ${i + 1} 42 [chromium] # SKIP unavailable`);
  const progress = Array.from({ length: 500 }, (_, i) => `# processing item ${i}`);
  const raw = [...progress, ...cases, "# skipped 6"].join("\n");
  for (const rule of ["test-runner", "playwright"]) {
    for (const status of [0, 1]) {
      const output = applyFilterRule(rule, raw, status ? "not ok 7 - broken" : "", status);
      for (const line of cases) assert.ok(output.filteredText.includes(line), line);
      assert.ok(output.filteredBytes <= MAX_FILTERED_OUTPUT_BYTES);
      assert.doesNotMatch(output.filteredText, /# processing item 246\b/);
    }
  }
});
