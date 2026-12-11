import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import fs from "node:fs";
import fsp from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import readline from "node:readline";
import { DatabaseSync } from "node:sqlite";
import test from "node:test";
import { fileURLToPath } from "node:url";

import { resetConfigCache } from "../context/lib/config.js";
import { resolveWindowsPwshBinary } from "../context/lib/executor.js";
import { ContextModeStore } from "../context/lib/store.js";
import {
  rollbackWrittenPlans,
  runApplyEdits,
  runChecks
} from "../fast/mcp-server.mjs";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const ROOT = path.resolve(__dirname, "..");
const FAST_SERVER_PATH = path.join(ROOT, "fast", "mcp-server.mjs");

function makeTmpDir(prefix = "agy-v12114-fast-") {
  return fs.mkdtempSync(path.join(os.tmpdir(), prefix));
}

function cleanTmpDir(dir) {
  try {
    fs.rmSync(dir, { recursive: true, force: true, maxRetries: 6, retryDelay: 50 });
  } catch {}
}

function createJsonRpcClient(scriptPath, { cwd = ROOT, env = {}, args = [] } = {}) {
  const childEnv = { ...process.env };
  delete childEnv.AGY_DART_SCHEMA_PROFILE;
  delete childEnv.AGY_DART_UNIFIED_MCP;
  delete childEnv.ANTIGRAVITY_CONVERSATION_ID;
  delete childEnv.ANTIGRAVITY_PARENT_CONVERSATION_ID;
  delete childEnv.ANTIGRAVITY_ROOT_CONVERSATION_ID;
  delete childEnv.CONVERSATION_ID;
  delete childEnv.AGY_DART_DB_PATH;
  delete childEnv.AGY_DART_CONFIG_PATH;
  delete childEnv.AGY_DART_SENSITIVE_FILE_GUARD;
  delete childEnv.AGY_DART_DISABLE_OUTLINE_DB;
  Object.assign(childEnv, env);

  const child = spawn(process.execPath, [scriptPath, ...args], {
    cwd,
    env: childEnv,
    stdio: ["pipe", "pipe", "pipe"],
    windowsHide: true
  });

  const stderrChunks = [];
  child.stderr.on("data", (chunk) => stderrChunks.push(chunk));

  const rl = readline.createInterface({ input: child.stdout, crlfDelay: Infinity });
  const pending = new Map();
  let nextId = 1;

  rl.on("line", (line) => {
    const trimmed = line.trim();
    if (!trimmed) return;
    const msg = JSON.parse(trimmed);
    if (msg && msg.id !== undefined && pending.has(msg.id)) {
      const { resolve } = pending.get(msg.id);
      pending.delete(msg.id);
      resolve({ msg, rawLine: trimmed });
    }
  });

  const requestRaw = (method, params = {}, timeoutMs = 30000) =>
    new Promise((resolve, reject) => {
      const id = nextId++;
      const timer = setTimeout(() => {
        pending.delete(id);
        reject(new Error(`RPC timeout (${method}, id=${id}); stderr=${Buffer.concat(stderrChunks).toString("utf8")}`));
      }, timeoutMs);
      timer.unref();
      pending.set(id, {
        resolve: (payload) => {
          clearTimeout(timer);
          resolve(payload);
        }
      });
      child.stdin.write(JSON.stringify({ jsonrpc: "2.0", id, method, params }) + "\n");
    });

  const request = async (method, params = {}, timeoutMs = 30000) => {
    const { msg } = await requestRaw(method, params, timeoutMs);
    return msg;
  };

  const close = () =>
    new Promise((resolve) => {
      let done = false;
      const finish = () => {
        if (done) return;
        done = true;
        rl.close();
        resolve(Buffer.concat(stderrChunks).toString("utf8"));
      };
      child.once("close", finish);
      try {
        child.stdin.end();
      } catch {
        finish();
      }
      setTimeout(() => {
        try {
          child.kill("SIGKILL");
        } catch {}
        finish();
      }, 2500).unref();
    });

  return { request, requestRaw, close };
}

function setScopedEnv(t, overrides) {
  const prev = new Map();
  for (const [k, v] of Object.entries(overrides)) {
    prev.set(k, process.env[k]);
    if (v === undefined) delete process.env[k];
    else process.env[k] = v;
  }
  resetConfigCache();
  t.after(() => {
    for (const [k, oldVal] of prev.entries()) {
      if (oldVal === undefined) delete process.env[k];
      else process.env[k] = oldVal;
    }
    resetConfigCache();
  });
}

test("1. Long-lived fast SQLite stores (outline + telemetry) recover cleanly after transient SQLITE_BUSY without permanent poisoning", async (t) => {
  const tmpDir = makeTmpDir("agy-v12114-unpoison-");
  t.after(() => cleanTmpDir(tmpDir));

  const wsDir = path.join(tmpDir, "ws");
  const fakeHome = path.join(tmpDir, "home");
  fs.mkdirSync(wsDir, { recursive: true });
  fs.mkdirSync(fakeHome, { recursive: true });

  fs.writeFileSync(path.join(wsDir, "a.js"), "export function alphaOne() { return 1; }\n", "utf8");
  fs.writeFileSync(path.join(wsDir, "b.js"), "export function betaTwo() { return 2; }\n", "utf8");
  fs.writeFileSync(path.join(wsDir, "c.js"), "export function gammaThree() { return 3; }\n", "utf8");
  // Big output script (>10 KB stdout) so run_checks records a fast_check telemetry savings event
  const noisyCheck = path.join(wsDir, "big-check.cjs");
  fs.writeFileSync(
    noisyCheck,
    'for (let i = 0; i < 240; i++) console.log("ok line " + i + " " + "x".repeat(60));\n',
    "utf8"
  );

  // Part A: Outline DB store (outlineDb: true)
  const outlineDbPath = path.join(tmpDir, "outline-unpoison.db");
  const outlineCfgPath = path.join(tmpDir, "outline-config.json");
  fs.writeFileSync(outlineCfgPath, JSON.stringify({ outlineDb: true }), "utf8");

  const clientA = createJsonRpcClient(FAST_SERVER_PATH, {
    cwd: wsDir,
    env: {
      HOME: fakeHome,
      USERPROFILE: fakeHome,
      AGY_DART_DISABLE_COMPILE_CACHE: "1",
      AGY_DART_DB_PATH: outlineDbPath,
      AGY_DART_CONFIG_PATH: outlineCfgPath
    }
  });

  // Part B: Dedicated fastTelemetryStore (outlineDb: false so getFastTelemetryStore opens its own singleton)
  const teleDbPath = path.join(tmpDir, "telemetry-unpoison.db");
  const teleCfgPath = path.join(tmpDir, "telemetry-config.json");
  fs.writeFileSync(teleCfgPath, JSON.stringify({ outlineDb: false }), "utf8");

  const clientB = createJsonRpcClient(FAST_SERVER_PATH, {
    cwd: wsDir,
    env: {
      HOME: fakeHome,
      USERPROFILE: fakeHome,
      AGY_DART_DISABLE_COMPILE_CACHE: "1",
      AGY_DART_DB_PATH: teleDbPath,
      AGY_DART_CONFIG_PATH: teleCfgPath
    }
  });

  try {
    await clientA.request("initialize", { protocolVersion: "2025-03-26", capabilities: {} });
    await clientB.request("initialize", { protocolVersion: "2025-03-26", capabilities: {} });

    // Warm up both long-lived singletons
    const warmA = await clientA.request("tools/call", {
      name: "read_slices",
      arguments: { cwd: wsDir, outlines: ["a.js"] }
    });
    assert.equal(warmA.result.isError, false);
    assert.match(warmA.result.content[0].text, /alphaOne/);

    const warmB = await clientB.request("tools/call", {
      name: "run_checks",
      arguments: { cwd: wsDir, outputMode: "compact", commands: [`node "${noisyCheck}"`] },
      _meta: { conversationId: "unpoison-tele-sess" }
    });
    assert.equal(warmB.result.isError, false);

    const checkStoreB1 = new ContextModeStore({ dbPath: teleDbPath });
    checkStoreB1.open();
    const initialTeleCount = checkStoreB1.db
      .prepare("SELECT COUNT(*) AS cnt FROM events WHERE session_id = ? AND kind = 'fast_check'")
      .get("unpoison-tele-sess").cnt;
    checkStoreB1.close();
    assert.equal(initialTeleCount, 1, "Initial fast_check telemetry event must be persisted");

    // Hold EXCLUSIVE locks on BOTH DBs to force >500ms busy failure during active tool calls
    const lockerA = new DatabaseSync(outlineDbPath);
    const lockerB = new DatabaseSync(teleDbPath);
    try {
      lockerA.exec("BEGIN EXCLUSIVE");
      lockerB.exec("BEGIN EXCLUSIVE");

      const busyA = await clientA.request("tools/call", {
        name: "read_slices",
        arguments: { cwd: wsDir, outlines: ["b.js"] }
      });
      assert.equal(busyA.result.isError, false, "read_slices must fail-open on transient SQLITE_BUSY");
      assert.match(busyA.result.content[0].text, /betaTwo/);

      const busyB = await clientB.request("tools/call", {
        name: "run_checks",
        arguments: { cwd: wsDir, outputMode: "compact", commands: [`node "${noisyCheck}"`] },
        _meta: { conversationId: "unpoison-tele-sess" }
      });
      assert.equal(busyB.result.isError, false, "run_checks must fail-open on transient SQLITE_BUSY");
    } finally {
      try { lockerA.exec("ROLLBACK"); } catch {}
      try { lockerB.exec("ROLLBACK"); } catch {}
      lockerA.close();
      lockerB.close();
    }

    // After contention clears, the SAME long-lived server processes MUST resume writing cleanly!
    const afterA = await clientA.request("tools/call", {
      name: "read_slices",
      arguments: { cwd: wsDir, outlines: ["c.js"] }
    });
    assert.equal(afterA.result.isError, false);
    assert.match(afterA.result.content[0].text, /gammaThree/);

    const verifyA = new ContextModeStore({ dbPath: outlineDbPath });
    try {
      const cStat = fs.statSync(path.join(wsDir, "c.js"));
      const cHit = verifyA.getOutlineCache(path.join(wsDir, "c.js"), cStat.mtimeMs, cStat.size);
      assert.ok(cHit, "outlineDbStore must NOT stay permanently poisoned after transient busy error");
      assert.ok(cHit.symbols.some((s) => s.name === "gammaThree"));
    } finally {
      verifyA.close();
    }

    const afterB = await clientB.request("tools/call", {
      name: "run_checks",
      arguments: { cwd: wsDir, outputMode: "compact", commands: [`node "${noisyCheck}"`] },
      _meta: { conversationId: "unpoison-tele-sess" }
    });
    assert.equal(afterB.result.isError, false);

    const verifyB = new ContextModeStore({ dbPath: teleDbPath });
    try {
      verifyB.open();
      const afterTeleCount = verifyB.db
        .prepare("SELECT COUNT(*) AS cnt FROM events WHERE session_id = ? AND kind = 'fast_check'")
        .get("unpoison-tele-sess").cnt;
      assert.equal(
        afterTeleCount,
        initialTeleCount + 1,
        "fastTelemetryStore must NOT stay permanently poisoned after transient busy error"
      );
    } finally {
      verifyB.close();
    }
  } finally {
    const [stderrA, stderrB] = await Promise.all([clientA.close(), clientB.close()]);
    assert.equal(stderrA, "", "outline server must emit 0B stderr");
    assert.equal(stderrB, "", "telemetry server must emit 0B stderr");
  }
});

test("2. L2 SQLite outline cache serves unchanged files evicted from 128-entry L1 LRU while still invalidating on same-mtime rewrite", async (t) => {
  const tmpDir = makeTmpDir("agy-v12114-l2-outline-");
  t.after(() => cleanTmpDir(tmpDir));

  const wsDir = path.join(tmpDir, "ws");
  const fakeHome = path.join(tmpDir, "home");
  const dbPath = path.join(tmpDir, "outline-l2.db");
  const cfgPath = path.join(tmpDir, "config.json");
  fs.mkdirSync(wsDir, { recursive: true });
  fs.mkdirSync(fakeHome, { recursive: true });
  fs.writeFileSync(cfgPath, JSON.stringify({ outlineDb: true }), "utf8");

  const fixedSec = Math.floor(Date.now() / 1000) - 60;
  const anchorPath = path.join(wsDir, "anchor.js");
  const anchorV1 = "export function anchorOrigFn() { return 1; }\n";
  fs.writeFileSync(anchorPath, anchorV1, "utf8");
  fs.utimesSync(anchorPath, fixedSec, fixedSec);

  const fillerNames = [];
  for (let i = 0; i < 128; i++) {
    const name = `filler_${i}.js`;
    fs.writeFileSync(path.join(wsDir, name), `export function fillerFn_${i}() { return ${i}; }\n`, "utf8");
    fillerNames.push(name);
  }

  const client = createJsonRpcClient(FAST_SERVER_PATH, {
    cwd: wsDir,
    env: {
      HOME: fakeHome,
      USERPROFILE: fakeHome,
      AGY_DART_DISABLE_COMPILE_CACHE: "1",
      AGY_DART_DB_PATH: dbPath,
      AGY_DART_CONFIG_PATH: cfgPath
    }
  });

  try {
    await client.request("initialize", { protocolVersion: "2025-03-26", capabilities: {} });

    // Step 1: Populate L1 and L2 with anchor.js
    const r1 = await client.request("tools/call", {
      name: "read_slices",
      arguments: { cwd: wsDir, outlines: ["anchor.js"] }
    });
    assert.equal(r1.result.isError, false);
    assert.match(r1.result.content[0].text, /anchorOrigFn/);

    // Step 2: Tag ONLY the L2 SQLite row so we can prove an L2 hit (not a disk reparse)
    const store = new ContextModeStore({ dbPath });
    try {
      store.open();
      const updated = store.db
        .prepare("UPDATE outline_cache SET symbols_json = replace(symbols_json, ?, ?)")
        .run("anchorOrigFn", "l2EvictedWitness");
      assert.ok(updated.changes >= 1, "Expected anchor.js to exist in L2 outline_cache");
    } finally {
      store.close();
    }

    // Step 3: Outline 128 distinct filler files to evict anchor.js from the 128-entry L1 LRU
    for (let i = 0; i < fillerNames.length; i += 40) {
      const batchRes = await client.request("tools/call", {
        name: "read_slices",
        arguments: { cwd: wsDir, outlines: fillerNames.slice(i, i + 40) }
      });
      assert.equal(batchRes.result.isError, false);
    }

    // Step 4: Re-request unchanged anchor.js -> MUST hit L2 SQLite cache!
    const r2 = await client.request("tools/call", {
      name: "read_slices",
      arguments: { cwd: wsDir, outlines: ["anchor.js"] }
    });
    assert.equal(r2.result.isError, false);
    assert.match(
      r2.result.content[0].text,
      /l2EvictedWitness/,
      "Unchanged file evicted from L1 LRU must hit L2 SQLite cache instead of skipping L2"
    );

    // Step 5: Same-size + restored-mtime external rewrite MUST still invalidate via fileIdentity (ctimeMs)
    const anchorV2 = anchorV1.replace("anchorOrigFn", "anchorNextFn");
    assert.equal(Buffer.byteLength(anchorV2, "utf8"), Buffer.byteLength(anchorV1, "utf8"));
    fs.writeFileSync(anchorPath, anchorV2, "utf8");
    fs.utimesSync(anchorPath, fixedSec, fixedSec);

    const r3 = await client.request("tools/call", {
      name: "read_slices",
      arguments: { cwd: wsDir, outlines: ["anchor.js"] }
    });
    assert.equal(r3.result.isError, false);
    assert.match(r3.result.content[0].text, /anchorNextFn/);
    assert.doesNotMatch(r3.result.content[0].text, /l2EvictedWitness/);
  } finally {
    const stderr = await client.close();
    assert.equal(stderr, "");
  }
});

test("3. Windows PowerShell 5.1 preserves exit codes across multiline commands, env prefixes, and comments", {
  skip: process.platform !== "win32"
}, async (t) => {
  const cwd = makeTmpDir("agy-v12114-ps-exit-");
  t.after(() => cleanTmpDir(cwd));
  setScopedEnv(t, {
    AGY_DART_DB_PATH: path.join(cwd, "state", "context.db"),
    AGY_DART_CONFIG_PATH: path.join(cwd, "state", "config.json")
  });

  const checks = await runChecks({
    cwd,
    outputMode: "full",
    commands: [
      { name: "multiline-fail-after", command: "node -e 'process.exit(2)'\nWrite-Output after" },
      { name: "env-prefix-exit2", command: '$env:X="1"; node -e \'process.exit(2)\'' },
      { name: "trailing-comment-exit3", command: '$env:X="1"; node -e \'process.exit(3)\' # trailing comment' },
      { name: "cmdlet-error", command: "Get-Item '__definitely_missing_agy_ps_item__'" },
      { name: "explicit-exit0", command: '$env:X="1"; node -e \'process.exit(2)\'; exit 0' },
      { name: "utf8-pass", command: "Write-Output ([char]0x4E2D + 'OK')" }
    ]
  });

  assert.equal(checks.isError, false, checks.text);
  assert.match(checks.text, /Checks: 2\/6 passed, 4 failed/, checks.text);
  assert.match(checks.text, /\[FAIL \(exit 2\)\] multiline-fail-after/, checks.text);
  assert.match(checks.text, /after/, checks.text);
  assert.match(checks.text, /\[FAIL \(exit 2\)\] env-prefix-exit2/, checks.text);
  assert.match(checks.text, /\[FAIL \(exit 3\)\] trailing-comment-exit3/, checks.text);
  assert.match(checks.text, /\[FAIL \(exit 1\)\] cmdlet-error/, checks.text);
  assert.match(checks.text, /\[PASS\] explicit-exit0/, checks.text);
  assert.match(checks.text, /\[PASS\] utf8-pass/, checks.text);

  // resolveWindowsPwshBinary rejects UNC/traversal roots and only picks trusted PowerShell\7\pwsh.exe
  const seenProbes = [];
  const resolvedPwsh = resolveWindowsPwshBinary(
    { ProgramW6432: "\\\\evil\\share", ProgramFiles: "..\\bad" },
    {
      existsSync: (p) => {
        seenProbes.push(p);
        return p.toLowerCase() === "c:\\program files\\powershell\\7\\pwsh.exe";
      }
    }
  );
  assert.match(resolvedPwsh || "", /^c:\\program files\\powershell\\7\\pwsh\.exe$/i);
  assert.equal(
    seenProbes.some((p) => p.startsWith("\\\\evil") || p.includes("..")),
    false,
    `Untrusted ProgramFiles roots must never be probed: ${seenProbes.join(", ")}`
  );
  assert.match(checks.text, /中OK/, checks.text);

  const editVerify = await runApplyEdits({
    cwd,
    edits: [{ path: "ps-verify.txt", create: "ok\n" }],
    verify: "node -e 'process.exit(2)'\nWrite-Output after"
  });
  assert.equal(editVerify.isError, false, editVerify.text);
  assert.match(editVerify.text, /Verify \[FAIL \(exit 2\) in \d+ms\]/, editVerify.text);
});

test("4. spawnAndCollect sanitizes child env secrets for run_checks and apply_edits(verify) while preserving toolchain and allowlisted vars", async (t) => {
  const tmpDir = makeTmpDir("agy-v12114-env-");
  t.after(() => cleanTmpDir(tmpDir));

  const stateDir = path.join(tmpDir, "state");
  const wsDir = path.join(tmpDir, "ws");
  fs.mkdirSync(stateDir, { recursive: true });
  fs.mkdirSync(wsDir, { recursive: true });

  const cfgPath = path.join(stateDir, "config.json");
  const dbPath = path.join(stateDir, "context.db");
  fs.writeFileSync(
    cfgPath,
    JSON.stringify({ execEnvAllowlist: ["AGY_TEST_SAFE_CUSTOM_VAR", "OPENAI_API_KEY"] }),
    "utf8"
  );

  setScopedEnv(t, {
    AGY_DART_CONFIG_PATH: cfgPath,
    AGY_DART_DB_PATH: dbPath,
    AGY_DART_UI_TOKEN: "ui-token-super-secret-value",
    AGY_SIDECAR_TOKEN: "sidecar-token-super-secret-value",
    AWS_SECRET_ACCESS_KEY: "aws-secret-access-key-value",
    AWS_ACCESS_KEY_ID: "AKIAIOSFODNN7EXAMPLE",
    OPENAI_API_KEY: "sk-proj-fakeopenai12345678901234567890",
    ANTHROPIC_API_KEY: "sk-ant-fakeanthropic12345678901234567890",
    HTTP_PROXY: "http://alice:hunter2@proxy.example.invalid:8080",
    HTTPS_PROXY: "http://clean-proxy.example.invalid:8080",
    AGY_TEST_SAFE_CUSTOM_VAR: "safe-custom-value-42",
    AGY_TEST_UNLISTED_VAR: "unlisted-should-be-stripped"
  });

  const dumpScript = path.join(wsDir, "dump-env.cjs");
  fs.writeFileSync(
    dumpScript,
    [
      'const fs = require("node:fs");',
      'const outPath = process.argv[2];',
      'const keys = [',
      '  "AGY_DART_UI_TOKEN", "AGY_SIDECAR_TOKEN", "AWS_SECRET_ACCESS_KEY", "AWS_ACCESS_KEY_ID",',
      '  "OPENAI_API_KEY", "ANTHROPIC_API_KEY", "HTTP_PROXY", "HTTPS_PROXY",',
      '  "AGY_TEST_SAFE_CUSTOM_VAR", "AGY_TEST_UNLISTED_VAR"',
      '];',
      'const snap = { hasPath: Boolean(process.env.PATH || process.env.Path) };',
      'for (const k of keys) snap[k] = Object.prototype.hasOwnProperty.call(process.env, k) ? process.env[k] : null;',
      'fs.writeFileSync(outPath, JSON.stringify(snap), "utf8");',
      'console.log("dumped");'
    ].join("\n"),
    "utf8"
  );

  const checkOut = path.join(tmpDir, "check-env.json");
  const checkRes = await runChecks({
    cwd: wsDir,
    commands: [{ name: "env-check", command: `${JSON.stringify(process.execPath)} ${JSON.stringify(dumpScript)} ${JSON.stringify(checkOut)}` }]
  });
  assert.equal(checkRes.isError, false, checkRes.text);
  assert.match(checkRes.text, /Checks: 1\/1 passed/, checkRes.text);

  const verifyOut = path.join(tmpDir, "verify-env.json");
  const editRes = await runApplyEdits({
    cwd: wsDir,
    edits: [{ path: "hello.txt", create: "hello\n" }],
    verify: `${JSON.stringify(process.execPath)} ${JSON.stringify(dumpScript)} ${JSON.stringify(verifyOut)}`
  });
  assert.equal(editRes.isError, false, editRes.text);
  assert.match(editRes.text, /Verify \[PASS/, editRes.text);

  const outputsToCheck = [checkOut, verifyOut];

  if (process.platform === "win32") {
    const psOut = path.join(tmpDir, "ps-env.json");
    const psRes = await runChecks({
      cwd: wsDir,
      commands: [{
        name: "ps-env-check",
        command: `$env:PS_LOCAL_ONLY="1"; & ${JSON.stringify(process.execPath)} ${JSON.stringify(dumpScript)} ${JSON.stringify(psOut)}`
      }]
    });
    assert.equal(psRes.isError, false, psRes.text);
    assert.match(psRes.text, /Checks: 1\/1 passed/, psRes.text);
    outputsToCheck.push(psOut);
  }

  for (const outFile of outputsToCheck) {
    const snap = JSON.parse(fs.readFileSync(outFile, "utf8"));
    assert.equal(snap.hasPath, true, `${outFile}: PATH must be preserved`);
    assert.equal(snap.AGY_DART_UI_TOKEN, null, `${outFile}: AGY_DART_UI_TOKEN must be stripped`);
    assert.equal(snap.AGY_SIDECAR_TOKEN, null, `${outFile}: AGY_SIDECAR_TOKEN must be stripped`);
    assert.equal(snap.AWS_SECRET_ACCESS_KEY, null, `${outFile}: AWS_SECRET_ACCESS_KEY must be stripped`);
    assert.equal(snap.AWS_ACCESS_KEY_ID, null, `${outFile}: AWS_ACCESS_KEY_ID must be stripped`);
    assert.equal(snap.OPENAI_API_KEY, null, `${outFile}: OPENAI_API_KEY must be stripped even if listed in execEnvAllowlist`);
    assert.equal(snap.ANTHROPIC_API_KEY, null, `${outFile}: ANTHROPIC_API_KEY must be stripped`);
    assert.equal(snap.HTTP_PROXY, null, `${outFile}: HTTP_PROXY with embedded credentials must be stripped`);
    assert.equal(snap.AGY_TEST_UNLISTED_VAR, null, `${outFile}: unlisted non-allowlist env var must be stripped`);
    assert.equal(snap.HTTPS_PROXY, "http://clean-proxy.example.invalid:8080", `${outFile}: clean proxy must be preserved`);
    assert.equal(snap.AGY_TEST_SAFE_CUSTOM_VAR, "safe-custom-value-42", `${outFile}: safe execEnvAllowlist var must be preserved`);
  }
});

test("5. withFileWriteLocks respects AGY_DART_DB_PATH, AGY_DART_CONFIG_PATH, and --sandbox-tmp instead of hardcoding ~/.agy-dart/edit-locks", async (t) => {
  const tmpDir = makeTmpDir("agy-v12114-locks-");
  t.after(() => cleanTmpDir(tmpDir));

  // Case A: AGY_DART_DB_PATH
  {
    const fakeHome = path.join(tmpDir, "home-a");
    const stateDir = path.join(tmpDir, "state-a");
    const wsDir = path.join(tmpDir, "ws-a");
    fs.mkdirSync(fakeHome, { recursive: true });
    fs.mkdirSync(stateDir, { recursive: true });
    fs.mkdirSync(wsDir, { recursive: true });

    const client = createJsonRpcClient(FAST_SERVER_PATH, {
      cwd: wsDir,
      env: {
        HOME: fakeHome,
        USERPROFILE: fakeHome,
        AGY_DART_DISABLE_COMPILE_CACHE: "1",
        AGY_DART_DB_PATH: path.join(stateDir, "context.db")
      }
    });
    try {
      await client.request("initialize", { protocolVersion: "2025-03-26", capabilities: {} });
      const res = await client.request("tools/call", {
        name: "apply_edits",
        arguments: { cwd: wsDir, edits: [{ path: "a.txt", create: "ok\n" }] }
      });
      assert.equal(res.result.isError, false, res.result.content[0].text);
      const lockDir = path.join(stateDir, "edit-locks");
      assert.equal(fs.existsSync(lockDir), true, "edit-locks must be created beside AGY_DART_DB_PATH");
      assert.ok(fs.readdirSync(lockDir).some((f) => f.endsWith(".sqlite")), "expected sqlite shard in DB-scoped edit-locks");
      assert.equal(fs.existsSync(path.join(fakeHome, ".agy-dart")), false, "must NOT create ~/.agy-dart when AGY_DART_DB_PATH is set");
    } finally {
      assert.equal(await client.close(), "");
    }
  }

  // Case B: AGY_DART_CONFIG_PATH only (no AGY_DART_DB_PATH)
  {
    const fakeHome = path.join(tmpDir, "home-b");
    const cfgDir = path.join(tmpDir, "cfg-b");
    const wsDir = path.join(tmpDir, "ws-b");
    fs.mkdirSync(fakeHome, { recursive: true });
    fs.mkdirSync(cfgDir, { recursive: true });
    fs.mkdirSync(wsDir, { recursive: true });
    fs.writeFileSync(path.join(cfgDir, "config.json"), "{}\n", "utf8");

    const client = createJsonRpcClient(FAST_SERVER_PATH, {
      cwd: wsDir,
      env: {
        HOME: fakeHome,
        USERPROFILE: fakeHome,
        AGY_DART_DISABLE_COMPILE_CACHE: "1",
        AGY_DART_CONFIG_PATH: path.join(cfgDir, "config.json")
      }
    });
    try {
      await client.request("initialize", { protocolVersion: "2025-03-26", capabilities: {} });
      const res = await client.request("tools/call", {
        name: "apply_edits",
        arguments: { cwd: wsDir, edits: [{ path: "b.txt", create: "ok\n" }] }
      });
      assert.equal(res.result.isError, false, res.result.content[0].text);
      const lockDir = path.join(cfgDir, "edit-locks");
      assert.equal(fs.existsSync(lockDir), true, "edit-locks must be created beside AGY_DART_CONFIG_PATH");
      assert.ok(fs.readdirSync(lockDir).some((f) => f.endsWith(".sqlite")));
      assert.equal(fs.existsSync(path.join(fakeHome, ".agy-dart")), false, "must NOT create ~/.agy-dart when AGY_DART_CONFIG_PATH is set");
    } finally {
      assert.equal(await client.close(), "");
    }
  }

  // Case C: --sandbox-tmp flag (without explicit AGY_DART_DB_PATH / AGY_DART_CONFIG_PATH)
  {
    const fakeHome = path.join(tmpDir, "home-c");
    const sandboxTmp = path.join(tmpDir, "sandbox-tmp-c");
    const wsDir = path.join(tmpDir, "ws-c");
    fs.mkdirSync(fakeHome, { recursive: true });
    fs.mkdirSync(sandboxTmp, { recursive: true });
    fs.mkdirSync(wsDir, { recursive: true });

    const client = createJsonRpcClient(FAST_SERVER_PATH, {
      cwd: wsDir,
      args: ["--sandbox-tmp"],
      env: {
        HOME: fakeHome,
        USERPROFILE: fakeHome,
        TMPDIR: sandboxTmp,
        TEMP: sandboxTmp,
        TMP: sandboxTmp
      }
    });
    try {
      await client.request("initialize", { protocolVersion: "2025-03-26", capabilities: {} });
      const res = await client.request("tools/call", {
        name: "apply_edits",
        arguments: { cwd: wsDir, edits: [{ path: "c.txt", create: "ok\n" }] }
      });
      assert.equal(res.result.isError, false, res.result.content[0].text);
      const lockDir = path.join(sandboxTmp, "edit-locks");
      assert.equal(fs.existsSync(lockDir), true, "edit-locks must be created in --sandbox-tmp directory");
      assert.ok(fs.readdirSync(lockDir).some((f) => f.endsWith(".sqlite")));
      assert.equal(fs.existsSync(path.join(fakeHome, ".agy-dart")), false, "--sandbox-tmp must NEVER write to ~/.agy-dart");
    } finally {
      assert.equal(await client.close(), "");
    }
  }
});

test("6. apply_edits Phase 1 bestEffort applies valid siblings, rollback uses atomic temp+rename, and finally unlink failure does not trigger spurious rollback", async (t) => {
  const tmpDir = makeTmpDir("agy-v12114-apply-");
  t.after(() => cleanTmpDir(tmpDir));

  const stateDir = path.join(tmpDir, "state");
  const wsDir = path.join(tmpDir, "ws");
  fs.mkdirSync(stateDir, { recursive: true });
  fs.mkdirSync(wsDir, { recursive: true });

  setScopedEnv(t, {
    AGY_DART_DB_PATH: path.join(stateDir, "context.db"),
    AGY_DART_CONFIG_PATH: path.join(stateDir, "config.json"),
    AGY_DART_SENSITIVE_FILE_GUARD: "deny"
  });

  // 6a-1: bestEffort: true applies valid sibling even when another entry fails Phase 1 validation
  const resPartial = await runApplyEdits({
    cwd: wsDir,
    bestEffort: true,
    edits: [
      { path: "valid-sibling.txt", create: "applied-ok\n" },
      { path: "../escape-attempt.txt", create: "blocked\n" },
      { path: ".env", create: "SECRET=1\n" },
      { path: "no-ops.txt", hunks: [] },
      { path: "dup-conflict.txt", create: "v1\n" },
      { path: "dup-conflict.txt", hunks: [{ target: "v1", replacement: "v2" }] }
    ]
  });
  assert.equal(resPartial.isError, true, resPartial.text);
  assert.match(resPartial.text, /Partial edit applied \(1\/5 file\(s\) written; 4 file\(s\) failed/, resPartial.text);
  assert.match(resPartial.text, /valid-sibling\.txt: created/, resPartial.text);
  assert.match(resPartial.text, /escape-attempt\.txt.*escapes workspace root/, resPartial.text);
  assert.match(resPartial.text, /\.env: blocked sensitive file/, resPartial.text);
  assert.match(resPartial.text, /no-ops\.txt: must specify either non-empty 'hunks' or 'create'/, resPartial.text);
  assert.match(resPartial.text, /dup-conflict\.txt: duplicate entries cannot mix 'create'/, resPartial.text);
  assert.equal(fs.readFileSync(path.join(wsDir, "valid-sibling.txt"), "utf8"), "applied-ok\n");
  assert.equal(fs.existsSync(path.join(wsDir, "dup-conflict.txt")), false, "conflicting duplicate file must not be written");
  assert.equal(fs.existsSync(path.join(wsDir, ".env")), false);

  // 6a-2: bestEffort: false still aborts atomically on Phase 1 error without writing valid siblings
  const resAtomic = await runApplyEdits({
    cwd: wsDir,
    bestEffort: false,
    edits: [
      { path: "atomic-sibling.txt", create: "should-not-exist\n" },
      { path: "bad-atomic.txt", hunks: [] }
    ]
  });
  assert.equal(resAtomic.isError, true);
  assert.match(resAtomic.text, /Validation failed \(0 files modified\)/);
  assert.equal(fs.existsSync(path.join(wsDir, "atomic-sibling.txt")), false);

  // 6a-3: bestEffort: true with ZERO valid files returns Validation failed (0 files modified)
  const resAllBad = await runApplyEdits({
    cwd: wsDir,
    bestEffort: true,
    edits: [
      { path: "../escape2.txt", create: "no" },
      { path: "empty-hunks.txt", hunks: [] }
    ]
  });
  assert.equal(resAllBad.isError, true);
  assert.match(resAllBad.text, /Validation failed \(0 files modified\)/);

  // 6b-1: rollbackWrittenPlans restores existing file via temp file in parent dir + atomic rename
  const rbTarget = path.join(wsDir, "rb-atomic.txt");
  fs.writeFileSync(rbTarget, "NEW_CONTENT\n", "utf8");
  const rbOps = [];
  const spyFs = {
    ...fsp,
    async writeFile(p, data, ...rest) {
      rbOps.push({ op: "writeFile", p });
      return fsp.writeFile(p, data, ...rest);
    },
    async chmod(p, mode) {
      rbOps.push({ op: "chmod", p, mode });
      return fsp.chmod(p, mode);
    },
    async rename(src, dst) {
      rbOps.push({ op: "rename", src, dst });
      return fsp.rename(src, dst);
    }
  };
  const rbFailures = await rollbackWrittenPlans(
    [
      {
        writeTargetPath: rbTarget,
        relPath: "rb-atomic.txt",
        existed: true,
        originalBuffer: Buffer.from("ORIGINAL_CONTENT\n", "utf8"),
        originalMode: 0o644
      }
    ],
    spyFs
  );
  assert.deepEqual(rbFailures, []);
  assert.equal(fs.readFileSync(rbTarget, "utf8"), "ORIGINAL_CONTENT\n");
  const writeCall = rbOps.find((e) => e.op === "writeFile");
  const renameCall = rbOps.find((e) => e.op === "rename");
  assert.ok(writeCall, "rollback must stage original bytes to a temp file");
  assert.notEqual(writeCall.p, rbTarget, "rollback must NOT truncate target directly when rename is available");
  assert.equal(path.dirname(writeCall.p), path.dirname(rbTarget), "rollback temp file must live in target's parent directory");
  assert.ok(renameCall && renameCall.src === writeCall.p && renameCall.dst === rbTarget, "rollback must atomically rename staged temp file over target");

  if (process.platform !== "win32") {
    const roTarget = path.join(wsDir, "readonly-rb.txt");
    fs.writeFileSync(roTarget, "PUBLISHED\n", { mode: 0o444 });
    const roFailures = await rollbackWrittenPlans(
      [
        {
          writeTargetPath: roTarget,
          relPath: "readonly-rb.txt",
          existed: true,
          originalBuffer: Buffer.from("RO_ORIG\n", "utf8"),
          originalMode: 0o444
        }
      ],
      fsp
    );
    assert.deepEqual(roFailures, []);
    assert.equal(fs.readFileSync(roTarget, "utf8"), "RO_ORIG\n");
    assert.equal(fs.statSync(roTarget).mode & 0o777, 0o444);
    fs.chmodSync(roTarget, 0o644);
  }

  // 6c-1: transient EBUSY on finally unlink(tmpPath) after creating a new file must NOT trigger rollback
  const newTarget = path.join(wsDir, "created-clean.txt");
  let staleTmpPath = null;
  const busyUnlinkFs = {
    ...fsp,
    async link(src, dst) {
      staleTmpPath = src;
      return fsp.link(src, dst);
    },
    async unlink(p) {
      if (staleTmpPath && p === staleTmpPath) {
        const err = new Error("EBUSY: resource busy or locked");
        err.code = "EBUSY";
        throw err;
      }
      return fsp.unlink(p);
    }
  };
  const createRes = await runApplyEdits(
    { cwd: wsDir, edits: [{ path: "created-clean.txt", create: "created-content\n" }] },
    { _fs: busyUnlinkFs }
  );
  assert.equal(createRes.isError, false, createRes.text);
  assert.equal(fs.readFileSync(newTarget, "utf8"), "created-content\n");
  if (staleTmpPath && fs.existsSync(staleTmpPath)) {
    fs.unlinkSync(staleTmpPath);
  }

  // 6c-2: EBUSY on finally unlink(tmpPath) when publishNewFile throws MUST NOT mask the real error
  const maskedTarget = path.join(wsDir, "masked-err.txt");
  const maskTestFs = {
    ...fsp,
    async link() {
      const err = new Error("EEXIST: file already exists");
      err.code = "EEXIST";
      throw err;
    },
    async unlink() {
      const err = new Error("EBUSY: temp cleanup failed");
      err.code = "EBUSY";
      throw err;
    }
  };
  const maskedRes = await runApplyEdits(
    { cwd: wsDir, edits: [{ path: "masked-err.txt", create: "nope\n" }] },
    { _fs: maskTestFs }
  );
  assert.equal(maskedRes.isError, true);
  assert.match(maskedRes.text, /Concurrent modification detected/, `Real EEXIST error must not be masked by EBUSY: ${maskedRes.text}`);
  assert.doesNotMatch(maskedRes.text, /temp cleanup failed/);
  assert.equal(fs.existsSync(maskedTarget), false);
});

test("7. createUnifiedAgyDartServer keeps oversized ctx_* responses valid JSON <=8.8KB and blocks sessionId spoofing on host-attributed tools", async (t) => {
  const tmpDir = makeTmpDir("agy-v12114-unified-");
  t.after(() => cleanTmpDir(tmpDir));

  const fakeHome = path.join(tmpDir, "home");
  const wsDir = path.join(tmpDir, "ws");
  const dbPath = path.join(tmpDir, "unified.db");
  const cfgPath = path.join(tmpDir, "config.json");
  fs.mkdirSync(fakeHome, { recursive: true });
  fs.mkdirSync(wsDir, { recursive: true });
  fs.writeFileSync(cfgPath, "{}\n", "utf8");

  const client = createJsonRpcClient(FAST_SERVER_PATH, {
    cwd: wsDir,
    env: {
      HOME: fakeHome,
      USERPROFILE: fakeHome,
      ANTIGRAVITY_WORKSPACE_ROOT: wsDir,
      AGY_DART_DISABLE_COMPILE_CACHE: "1",
      AGY_DART_DB_PATH: dbPath,
      AGY_DART_CONFIG_PATH: cfgPath,
      AGY_DART_UNIFIED_MCP: "1",
      AGY_DART_SCHEMA_PROFILE: "full"
    }
  });

  try {
    await client.request("initialize", { protocolVersion: "2025-03-26", capabilities: {} });

    // 7a: Oversized ctx_execute output with quotes + CJK must remain valid JSON and <=8800B on wire
    const execRaw = await client.requestRaw("tools/call", {
      name: "ctx_execute",
      arguments: {
        cwd: wsDir,
        language: "javascript",
        code: 'for (let i = 0; i < 450; i++) console.log("line_" + i + " \\"中文载荷\\" " + "Q".repeat(45));',
        maxOutput: 20000
      },
      _meta: { conversationId: "unified-wire-sess" }
    });
    assert.equal(execRaw.msg.result.isError, false);
    const execWireBytes = Buffer.byteLength(execRaw.rawLine + "\n", "utf8");
    assert.ok(execWireBytes <= 8800, `Oversized unified ctx_execute wire line must be <= 8800B, got ${execWireBytes}`);
    const execText = execRaw.msg.result.content[0].text;
    assert.doesNotMatch(execText, /\.\.\. \[truncated\] \.\.\./, "ctx_* JSON must not be raw-sliced mid-JSON");
    const execJson = JSON.parse(execText);
    assert.equal(execJson.ok, true);
    assert.ok(execJson.sourceId, "valid JSON response must preserve sourceId");

    // 7a-2: Oversized ctx_search JSON with multi-byte CJK + quotes also stays valid JSON <=8800B
    const hugeSections = Array.from(
      { length: 24 },
      (_, i) => `## Section ${i}\nOVERSIZED_WIRE_BUDGET_NEEDLE_XYZ "中文摘录_${i}" ${"W".repeat(480)}\n`
    ).join("\n");
    const bigIdx = await client.request("tools/call", {
      name: "ctx_index",
      arguments: { cwd: wsDir, content: hugeSections, label: "oversized-search-doc" },
      _meta: { conversationId: "unified-wire-sess" }
    });
    assert.equal(bigIdx.result.isError, false);
    const searchRaw = await client.requestRaw("tools/call", {
      name: "ctx_search",
      arguments: { cwd: wsDir, queries: ["OVERSIZED_WIRE_BUDGET_NEEDLE_XYZ"], limit: 20 },
      _meta: { conversationId: "unified-wire-sess" }
    });
    assert.equal(searchRaw.msg.result.isError, false);
    const searchWireBytes = Buffer.byteLength(searchRaw.rawLine + "\n", "utf8");
    assert.ok(searchWireBytes <= 8800, `Oversized unified ctx_search wire line must be <= 8800B, got ${searchWireBytes}`);
    const searchText = searchRaw.msg.result.content[0].text;
    assert.doesNotMatch(searchText, /\.\.\. \[truncated\] \.\.\./);
    const searchJson = JSON.parse(searchText);
    assert.ok(Array.isArray(searchJson.hits) && searchJson.hits.length >= 1, "valid JSON ctx_search must preserve hits");

    // 7b: Caller sessionId cannot spoof/override hostSessionId on ctx_index, ctx_execute, or ctx_batch
    const hostSess = "host-authoritative-conv";
    const victimSess = "spoofed-victim-conv";

    const idxCall = await client.request("tools/call", {
      name: "ctx_index",
      arguments: {
        cwd: wsDir,
        content: "# Host Owned\nUNIQUE_INDEX_ATTRIBUTION_TOKEN_777\n",
        label: "host-idx",
        sessionId: victimSess
      },
      _meta: { conversationId: hostSess }
    });
    assert.equal(idxCall.result.isError, false, idxCall.result.content[0].text);

    const exeCall = await client.request("tools/call", {
      name: "ctx_execute",
      arguments: {
        cwd: wsDir,
        language: "javascript",
        code: 'console.log("UNIQUE_EXEC_ATTRIBUTION_TOKEN_888");',
        sessionId: victimSess
      },
      _meta: { conversationId: hostSess }
    });
    assert.equal(exeCall.result.isError, false, exeCall.result.content[0].text);

    const batchCall = await client.request("tools/call", {
      name: "ctx_batch",
      arguments: {
        cwd: wsDir,
        commands: ["echo UNIQUE_BATCH_ATTRIBUTION_TOKEN_999"],
        sessionId: victimSess
      },
      _meta: { conversationId: hostSess }
    });
    assert.equal(batchCall.result.isError, false, batchCall.result.content[0].text);

    // Victim session must have 0 hits; host session must own all 3 tokens
    const victimSearch = await client.request("tools/call", {
      name: "ctx_search",
      arguments: {
        cwd: wsDir,
        sessionId: victimSess,
        queries: [
          "UNIQUE_INDEX_ATTRIBUTION_TOKEN_777",
          "UNIQUE_EXEC_ATTRIBUTION_TOKEN_888",
          "UNIQUE_BATCH_ATTRIBUTION_TOKEN_999"
        ]
      }
    });
    assert.equal(victimSearch.result.isError, false);
    const victimPayload = JSON.parse(victimSearch.result.content[0].text);
    assert.equal(victimPayload.totalMatches, 0, "Spoofed sessionId must receive ZERO attributed sources");

    // Explicit cross-session ctx_search from another caller conversation still works
    const hostSearch = await client.request("tools/call", {
      name: "ctx_search",
      arguments: {
        cwd: wsDir,
        sessionId: hostSess,
        queries: [
          "UNIQUE_INDEX_ATTRIBUTION_TOKEN_777",
          "UNIQUE_EXEC_ATTRIBUTION_TOKEN_888",
          "UNIQUE_BATCH_ATTRIBUTION_TOKEN_999"
        ]
      },
      _meta: { conversationId: "cross-session-reader" }
    });
    assert.equal(hostSearch.result.isError, false);
    const hostPayload = JSON.parse(hostSearch.result.content[0].text);
    assert.ok(hostPayload.totalMatches >= 3, `Host session must own all 3 attributed items, got ${JSON.stringify(hostPayload)}`);

    // Anonymous fallback (no host sessionId) still allows explicit sessionId on ctx_index
    const anonIdx = await client.request("tools/call", {
      name: "ctx_index",
      arguments: {
        cwd: wsDir,
        content: "ANON_EXPLICIT_FALLBACK_TOKEN_555",
        label: "anon-idx",
        sessionId: "anon-named-session"
      }
    });
    assert.equal(anonIdx.result.isError, false, anonIdx.result.content[0].text);
    const anonSearch = await client.request("tools/call", {
      name: "ctx_search",
      arguments: { cwd: wsDir, sessionId: "anon-named-session", queries: ["ANON_EXPLICIT_FALLBACK_TOKEN_555"] }
    });
    assert.equal(JSON.parse(anonSearch.result.content[0].text).totalMatches, 1);
  } finally {
    const stderr = await client.close();
    assert.equal(stderr, "", "unified server must emit 0B stderr");
  }
});
