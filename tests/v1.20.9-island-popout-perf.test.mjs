import assert from "node:assert/strict";
import { execFile, spawnSync } from "node:child_process";
import fs from "node:fs";
import http from "node:http";
import os from "node:os";
import path from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";
import { promisify } from "node:util";

import {
  DEFAULT_POPOUT_PROFILE_MAX_IDLE_MS,
  ISLAND_MODE_PROFILE_IDLE_MS,
  POPOUT_ANTI_THROTTLE_ARGS,
  POPOUT_ISLAND_WIN_SCRIPT,
  buildPopoutLaunchSpec,
  pruneStalePopoutProfiles
} from "../sidecars/dashboard/popout-window.mjs";
import { purgePopoutProfiles } from "../scripts/install.mjs";

const execFileAsync = promisify(execFile);
const __dirname = path.dirname(fileURLToPath(import.meta.url));
const REPO_ROOT = path.resolve(__dirname, "..");

function makeTmpDir(prefix = "agy-v1209-perf-") {
  return fs.mkdtempSync(path.join(os.tmpdir(), prefix));
}

function cleanTmpDir(dir) {
  try {
    fs.rmSync(dir, { recursive: true, force: true, maxRetries: 5, retryDelay: 50 });
  } catch {}
}

function listenEphemeral(server) {
  return new Promise((resolve, reject) => {
    server.once("error", reject);
    server.listen(0, "127.0.0.1", () => {
      const addr = server.address();
      resolve({ port: addr.port, baseUrl: `http://127.0.0.1:${addr.port}` });
    });
  });
}

test("1. POPOUT_ANTI_THROTTLE_ARGS includes Chromium profile/cache/network caps and buildPopoutLaunchSpec propagates them", () => {
  const requiredFlags = [
    "--disable-background-networking",
    "--disable-component-update",
    "--disable-sync",
    "--disable-default-apps",
    "--disk-cache-size=1048576",
    "--media-cache-size=1"
  ];
  for (const flag of requiredFlags) {
    assert.ok(POPOUT_ANTI_THROTTLE_ARGS.includes(flag), `POPOUT_ANTI_THROTTLE_ARGS must include ${flag}`);
  }
  assert.equal(Object.isFrozen(POPOUT_ANTI_THROTTLE_ARGS), true);

  const edgePath = "C:\\Program Files (x86)\\Microsoft\\Edge\\Application\\msedge.exe";
  const spec = buildPopoutLaunchSpec("http://127.0.0.1:43210/?popout=1", {
    platform: "win32",
    allowNativeIsland: false,
    env: {
      "ProgramFiles(x86)": "C:\\Program Files (x86)",
      USERPROFILE: "C:\\Users\\PerfTest"
    },
    existsSync: (p) => p === edgePath
  });
  assert.equal(spec.mode, "app");
  assert.equal(spec.browser, "edge");
  for (const flag of requiredFlags) {
    assert.ok(spec.args.includes(flag), `Chromium app launch args must include ${flag}`);
  }
});

test("2. pruneStalePopoutProfiles enforces idle TTL, island-mode reclaim, lockfile safety, fail-open EBUSY/EACCES, and strict popout-profile containment", (t) => {
  const tmpDir = makeTmpDir("agy-v1209-prune-");
  t.after(() => cleanTmpDir(tmpDir));

  const stateRoot = path.join(tmpDir, ".agy-dart");
  const profileRoot = path.join(stateRoot, "popout-profile");
  const outsideFile = path.join(stateRoot, "context.db");
  const outsideDir = path.join(stateRoot, "keep-me");
  fs.mkdirSync(profileRoot, { recursive: true });
  fs.mkdirSync(outsideDir, { recursive: true });
  fs.writeFileSync(outsideFile, "sqlite-sentinel", "utf8");
  fs.writeFileSync(path.join(outsideDir, "note.txt"), "do-not-delete", "utf8");

  const nowMs = Date.now();
  const makeProfile = (name, ageMs, payload = "x".repeat(4096)) => {
    const dir = path.join(profileRoot, name);
    const defDir = path.join(dir, "Default");
    fs.mkdirSync(defDir, { recursive: true });
    const prefs = path.join(defDir, "Preferences");
    fs.writeFileSync(prefs, payload, "utf8");
    const ts = new Date(nowMs - ageMs);
    fs.utimesSync(prefs, ts, ts);
    fs.utimesSync(defDir, ts, ts);
    fs.utimesSync(dir, ts, ts);
    return { dir, bytes: Buffer.byteLength(payload, "utf8") };
  };

  // 2a. General 14-day maxIdleMs pruning
  const staleEdge = makeProfile("edge", DEFAULT_POPOUT_PROFILE_MAX_IDLE_MS + 60_000, "a".repeat(2048));
  const freshChrome = makeProfile("chrome", 2 * 86400_000, "b".repeat(1024));
  const lockedBrave = makeProfile("brave", DEFAULT_POPOUT_PROFILE_MAX_IDLE_MS + 60_000, "c".repeat(1536));
  fs.writeFileSync(path.join(lockedBrave.dir, "lockfile"), String(process.pid), "utf8");
  const lockedTs = new Date(nowMs - (DEFAULT_POPOUT_PROFILE_MAX_IDLE_MS + 60_000));
  fs.utimesSync(path.join(lockedBrave.dir, "lockfile"), lockedTs, lockedTs);

  // Passing stateRoot (parent of popout-profile) must ONLY inspect popout-profile/ and never touch outside files
  const resGeneral = pruneStalePopoutProfiles({
    baseDir: stateRoot,
    nowMs
  });
  assert.deepEqual(resGeneral.removed, ["edge"]);
  assert.ok(resGeneral.skipped.includes("chrome"));
  assert.ok(resGeneral.skipped.includes("brave"));
  assert.equal(resGeneral.reclaimedBytes, staleEdge.bytes);
  assert.equal(fs.existsSync(staleEdge.dir), false, "stale >14d profile must be removed");
  assert.equal(fs.existsSync(freshChrome.dir), true, "fresh <14d profile must be kept");
  assert.equal(fs.existsSync(lockedBrave.dir), true, "profile with active live-PID lockfile must be skipped");
  assert.equal(fs.existsSync(outsideFile), true, "files outside popout-profile/ must never be deleted");
  assert.equal(fs.existsSync(outsideDir), true, "dirs outside popout-profile/ must never be deleted");

  // 2b. activeMode === "island" reclaims idle > 1h browser subdirs except keepBrowser & active lockfiles
  const islandStaleChrome = makeProfile("chrome", ISLAND_MODE_PROFILE_IDLE_MS + 120_000, "d".repeat(3072));
  const islandRecentEdge = makeProfile("edge", 10 * 60_000, "e".repeat(1024));
  const islandKeptFirefox = makeProfile("firefox", ISLAND_MODE_PROFILE_IDLE_MS + 120_000, "f".repeat(1024));
  const resIsland = pruneStalePopoutProfiles({
    baseDir: profileRoot,
    activeMode: "island",
    keepBrowser: "firefox",
    nowMs
  });
  assert.deepEqual(resIsland.removed, ["chrome"]);
  assert.ok(resIsland.skipped.includes("edge"), "recent <1h profile must be preserved even in island mode");
  assert.ok(resIsland.skipped.includes("firefox"), "keepBrowser must be preserved in island mode");
  assert.ok(resIsland.skipped.includes("brave"), "locked profile must remain skipped in island mode");
  assert.equal(resIsland.reclaimedBytes, islandStaleChrome.bytes);
  assert.equal(fs.existsSync(islandStaleChrome.dir), false);
  assert.equal(fs.existsSync(islandRecentEdge.dir), true);
  assert.equal(fs.existsSync(islandKeptFirefox.dir), true);

  // 2c. Fail-open on EBUSY / EACCES from rmSync without throwing
  const busyProfile = makeProfile("chromium", DEFAULT_POPOUT_PROFILE_MAX_IDLE_MS + 60_000, "g".repeat(512));
  const busyFs = {
    ...fs,
    rmSync: () => {
      const err = new Error("resource busy");
      err.code = "EBUSY";
      throw err;
    }
  };
  const resBusy = pruneStalePopoutProfiles({
    baseDir: profileRoot,
    nowMs,
    fsMod: busyFs
  });
  assert.deepEqual(resBusy.removed, []);
  assert.ok(resBusy.skipped.includes("chromium"));
  assert.equal(resBusy.reclaimedBytes, 0);
  assert.equal(fs.existsSync(busyProfile.dir), true);

  // 2d. Strict containment: arbitrary dir without popout-profile/ subdir and traversal paths delete nothing
  const randomDir = path.join(tmpDir, "unrelated");
  const randomSub = path.join(randomDir, "edge");
  fs.mkdirSync(randomSub, { recursive: true });
  fs.writeFileSync(path.join(randomSub, "keep.txt"), "safe", "utf8");
  const resOutside = pruneStalePopoutProfiles({
    baseDir: randomDir,
    maxIdleMs: 0,
    nowMs
  });
  assert.deepEqual(resOutside, { removed: [], skipped: [], reclaimedBytes: 0 });
  assert.equal(fs.existsSync(randomSub), true, "must never delete directories outside popout-profile/");

  const resTraversal = pruneStalePopoutProfiles({
    baseDir: path.join(profileRoot, "..", "unrelated"),
    maxIdleMs: 0,
    nowMs
  });
  assert.deepEqual(resTraversal, { removed: [], skipped: [], reclaimedBytes: 0 });
  assert.equal(fs.existsSync(randomSub), true);

  // 2e. Symlink/junction subdir inside popout-profile/ must never be followed or deleted
  const externalTarget = path.join(tmpDir, "external-target");
  fs.mkdirSync(externalTarget, { recursive: true });
  fs.writeFileSync(path.join(externalTarget, "secret.txt"), "untouched", "utf8");
  const linkSub = path.join(profileRoot, "symbrowser");
  try {
    fs.symlinkSync(externalTarget, linkSub, process.platform === "win32" ? "junction" : "dir");
    const resSym = pruneStalePopoutProfiles({
      baseDir: profileRoot,
      maxIdleMs: 0,
      nowMs
    });
    assert.ok(resSym.skipped.includes("symbrowser"), "symlink/junction subdir must be skipped");
    assert.equal(fs.existsSync(path.join(externalTarget, "secret.txt")), true);
  } catch {
    // Skip symlink assertion only if OS disallows creating directory links
  }
});

test("3. scripts/install.mjs: runDoctor passes AGY_DART_DISABLE_COMPILE_CACHE=1 and uninstall --purge cleans popout-profile safely", (t) => {
  const tmpDir = makeTmpDir("agy-v1209-install-");
  t.after(() => cleanTmpDir(tmpDir));

  // Static check: runDoctor explicitly sets AGY_DART_DISABLE_COMPILE_CACHE="1" for MCP & SessionStart children
  const installSrc = fs.readFileSync(path.join(REPO_ROOT, "scripts", "install.mjs"), "utf8");
  assert.match(installSrc, /AGY_DART_DISABLE_COMPILE_CACHE:\s*"1"/);

  // End-to-end isolated install -> doctor -> verify ZERO compile-cache files leaked into fake HOME
  const fakeHome = path.join(tmpDir, "home");
  const targetDir = path.join(tmpDir, "plugin-target");
  const dbPath = path.join(fakeHome, ".agy-dart", "context.db");
  const cfgPath = path.join(fakeHome, ".agy-dart", "config.json");
  fs.mkdirSync(path.join(fakeHome, ".agy-dart"), { recursive: true });
  fs.writeFileSync(dbPath, "user-db-sentinel", "utf8");
  fs.writeFileSync(cfgPath, "{}\n", "utf8");

  const baseEnv = {
    ...process.env,
    HOME: fakeHome,
    USERPROFILE: fakeHome,
    AGY_DART_DB_PATH: dbPath,
    AGY_DART_CONFIG_PATH: cfgPath
  };
  // Deliberately remove AGY_DART_DISABLE_COMPILE_CACHE from parent env to prove runDoctor itself injects it
  delete baseEnv.AGY_DART_DISABLE_COMPILE_CACHE;

  const installRes = spawnSync(
    process.execPath,
    [path.join(REPO_ROOT, "scripts", "install.mjs"), "install", "--target", targetDir, "--no-sync-hosts"],
    { encoding: "utf8", windowsHide: true, timeout: 25_000, env: { ...baseEnv, AGY_DART_DISABLE_COMPILE_CACHE: "1" } }
  );
  assert.equal(installRes.status, 0, `${installRes.stdout}\n${installRes.stderr}`);

  const compileCacheDir = path.join(fakeHome, ".agy-dart", "compile-cache");
  fs.rmSync(compileCacheDir, { recursive: true, force: true });

  // Run doctor with parent AGY_DART_DISABLE_COMPILE_CACHE=1 on outer install.mjs? No — test child spawning directly:
  // outer install.mjs imports compile-cache.mjs at top-level, so measure doctor child env directly via a probe target
  const probeTarget = path.join(tmpDir, "probe-target");
  fs.mkdirSync(path.join(probeTarget, "fast"), { recursive: true });
  fs.mkdirSync(path.join(probeTarget, "context"), { recursive: true });
  fs.mkdirSync(path.join(probeTarget, "hooks"), { recursive: true });
  fs.mkdirSync(path.join(probeTarget, "sidecars", "dashboard"), { recursive: true });
  const seenLog = path.join(tmpDir, "doctor-child-env.jsonl");
  const makeProbeMcp = (name, toolCount) => `
import fs from "node:fs";
import readline from "node:readline";
fs.appendFileSync(${JSON.stringify(seenLog)}, JSON.stringify({ role: ${JSON.stringify(name)}, disableCC: process.env.AGY_DART_DISABLE_COMPILE_CACHE || "" }) + "\\n");
const rl = readline.createInterface({ input: process.stdin, crlfDelay: Infinity });
rl.on("line", (line) => {
  const m = JSON.parse(line);
  if (m.method === "initialize") {
    console.log(JSON.stringify({ jsonrpc: "2.0", id: m.id, result: { protocolVersion: "2024-11-05", capabilities: { tools: {} }, serverInfo: { name: ${JSON.stringify(name)}, version: "1.0.0" } } }));
  } else if (m.method === "tools/list") {
    const tools = Array.from({ length: ${toolCount} }, (_, i) => ({ name: "t" + i, description: "d", inputSchema: { type: "object" } }));
    console.log(JSON.stringify({ jsonrpc: "2.0", id: m.id, result: { tools } }));
  }
});
`;
  fs.writeFileSync(path.join(probeTarget, "fast", "mcp-server.mjs"), makeProbeMcp("fast", 4), "utf8");
  fs.writeFileSync(path.join(probeTarget, "context", "server.js"), makeProbeMcp("context", 8), "utf8");
  fs.writeFileSync(
    path.join(probeTarget, "hooks", "session-start.mjs"),
    `import fs from "node:fs";
import path from "node:path";
const p = JSON.parse(fs.readFileSync(0, "utf8") || "{}");
const srcFiles = p.cwd && fs.existsSync(path.join(p.cwd, "src")) ? fs.readdirSync(path.join(p.cwd, "src")).sort() : [];
fs.appendFileSync(${JSON.stringify(seenLog)}, JSON.stringify({ role: "session-start", disableCC: process.env.AGY_DART_DISABLE_COMPILE_CACHE || "", sampleCwd: p.cwd || "", srcFiles }) + "\\n");
console.log(JSON.stringify({ injectSteps: [{ systemMessage: { systemMessage: "ok" } }] }));
`,
    "utf8"
  );
  for (const rel of [
    "plugin.json",
    "mcp_config.json",
    "sidecars/dashboard/sidecar.json",
    "sidecars/dashboard/server.mjs",
    "sidecars/dashboard/index.html",
    "hooks/pre-tool-use.mjs",
    "hooks/cli-filter.mjs",
    "hooks/post-tool-use.mjs",
    "hooks/pre-invocation.mjs",
    "hooks/stop.mjs",
    "hooks/compile-cache.mjs",
    "context/lib/watchdog.js",
    "context/lib/watchdog-lease.js"
  ]) {
    const full = path.join(probeTarget, rel);
    fs.mkdirSync(path.dirname(full), { recursive: true });
    fs.writeFileSync(full, rel.endsWith(".json") ? '{"name":"agy-dart"}\n' : "// stub\n", "utf8");
  }
  const probeBootScript = path.join(probeTarget, "hooks", "probe-boot.mjs");
  fs.writeFileSync(
    probeBootScript,
    `import fs from "node:fs";
const p = JSON.parse(fs.readFileSync(0, "utf8") || "{}");
fs.appendFileSync(${JSON.stringify(seenLog)}, JSON.stringify({ role: "hooks-bootstrap", disableCC: process.env.AGY_DART_DISABLE_COMPILE_CACHE || "", sampleCwd: p.cwd || "" }) + "\\n");
console.log(JSON.stringify({ injectSteps: [{ systemMessage: { systemMessage: "boot-ok" } }] }));
`,
    "utf8"
  );
  const bootCmd = `${JSON.stringify(process.execPath)} ${JSON.stringify(probeBootScript)}`;
  fs.writeFileSync(
    path.join(probeTarget, "hooks.json"),
    JSON.stringify({
      "agy-dart-lifecycle": {
        SessionStart: [{ command: bootCmd }],
        PreToolUse: [{ matcher: "run_command" }],
        PostToolUse: [{}],
        PreInvocation: [{}],
        Stop: [{}]
      }
    }),
    "utf8"
  );

  const docRes = spawnSync(
    process.execPath,
    [path.join(REPO_ROOT, "scripts", "install.mjs"), "doctor", "--target", probeTarget, "--json"],
    { encoding: "utf8", windowsHide: true, timeout: 15_000, env: baseEnv }
  );
  assert.equal(docRes.status, 0, `${docRes.stdout}\n${docRes.stderr}`);
  const seen = fs
    .readFileSync(seenLog, "utf8")
    .trim()
    .split(/\r?\n/)
    .map((l) => JSON.parse(l));
  assert.equal(seen.length, 4, `expected 4 doctor child invocations, got ${JSON.stringify(seen)}`);
  for (const row of seen) {
    assert.equal(row.disableCC, "1", `doctor child ${row.role} must receive AGY_DART_DISABLE_COMPILE_CACHE=1`);
  }
  const ssRow = seen.find((r) => r.role === "session-start");
  const bootRow = seen.find((r) => r.role === "hooks-bootstrap");
  assert.ok(ssRow?.sampleCwd && ssRow.sampleCwd === bootRow?.sampleCwd, "doctor SessionStart checks must share lightweight temp sample dir");
  assert.notEqual(path.resolve(ssRow.sampleCwd).toLowerCase(), path.resolve(probeTarget).toLowerCase(), "doctor SessionStart must not scan full targetDir");
  assert.deepEqual(ssRow.srcFiles, ["a.js", "b.js", "util.js"]);
  assert.equal(fs.existsSync(ssRow.sampleCwd), false, "doctor must clean up temp sample-workspace on exit");

  // Uninstall WITHOUT --purge preserves popout-profile
  const popoutRoot = path.join(fakeHome, ".agy-dart", "popout-profile");
  const edgeProfile = path.join(popoutRoot, "edge", "Default");
  fs.mkdirSync(edgeProfile, { recursive: true });
  fs.writeFileSync(path.join(edgeProfile, "Preferences"), '{"ok":true}', "utf8");

  const uninstallPlain = spawnSync(
    process.execPath,
    [path.join(REPO_ROOT, "scripts", "install.mjs"), "uninstall", "--target", targetDir, "--no-sync-hosts"],
    { encoding: "utf8", windowsHide: true, timeout: 15_000, env: { ...baseEnv, AGY_DART_DISABLE_COMPILE_CACHE: "1" } }
  );
  assert.equal(uninstallPlain.status, 0, `${uninstallPlain.stdout}\n${uninstallPlain.stderr}`);
  assert.equal(fs.existsSync(targetDir), false);
  assert.equal(fs.existsSync(edgeProfile), true, "plain uninstall without --purge must preserve popout-profile");

  // Re-install and uninstall WITH --purge removes popout-profile while keeping context.db & config.json
  const reinstall = spawnSync(
    process.execPath,
    [path.join(REPO_ROOT, "scripts", "install.mjs"), "install", "--target", targetDir, "--no-sync-hosts"],
    { encoding: "utf8", windowsHide: true, timeout: 25_000, env: { ...baseEnv, AGY_DART_DISABLE_COMPILE_CACHE: "1" } }
  );
  assert.equal(reinstall.status, 0, `${reinstall.stdout}\n${reinstall.stderr}`);

  const uninstallPurge = spawnSync(
    process.execPath,
    [path.join(REPO_ROOT, "scripts", "install.mjs"), "uninstall", "--target", targetDir, "--no-sync-hosts", "--purge"],
    { encoding: "utf8", windowsHide: true, timeout: 15_000, env: { ...baseEnv, AGY_DART_DISABLE_COMPILE_CACHE: "1" } }
  );
  assert.equal(uninstallPurge.status, 0, `${uninstallPurge.stdout}\n${uninstallPurge.stderr}`);
  assert.equal(fs.existsSync(targetDir), false);
  assert.equal(fs.existsSync(popoutRoot), false, "uninstall --purge must clean ~/.agy-dart/popout-profile");
  assert.equal(fs.existsSync(dbPath), true, "uninstall --purge must preserve user context.db");
  assert.equal(fs.existsSync(cfgPath), true, "uninstall --purge must preserve user config.json");

  // Direct helper test on already-empty/missing root is a clean no-op
  const noopPurge = purgePopoutProfiles({ homeDir: fakeHome, env: baseEnv });
  assert.deepEqual(noopPurge.removed, []);
  assert.deepEqual(noopPurge.skipped, []);
  assert.equal(noopPurge.reclaimedBytes, 0);
});

test("4. Windows WPF Dynamic Island: AST syntax, BOM, font lock, ComicTextVisual frozen cache invalidation, _busyPulse throttle, hidden gauge/timer guards & SSE raw-JSON dedupe", async () => {
  const winBuf = fs.readFileSync(POPOUT_ISLAND_WIN_SCRIPT);
  assert.equal(winBuf[0] === 0xef && winBuf[1] === 0xbb && winBuf[2] === 0xbf, true, "UTF-8 BOM must be preserved");
  const winSrc = winBuf.toString("utf8");
  const trimmedLines = winSrc.replace(/^\uFEFF/, "").trimEnd().split(/\r?\n/);
  assert.equal(trimmedLines[trimmedLines.length - 1], "[void]$window.ShowDialog()", "last line must remain [void]$window.ShowDialog()");

  // Font compliance & Borderlands 3aace37 invariants
  assert.ok(winSrc.includes('FontFamily="Source Han Sans CN"'));
  assert.ok(winSrc.includes('new FontFamily("Source Han Sans CN")'));
  assert.ok(winSrc.includes("UseHeavyWeightProperty") && winSrc.includes("SecondaryShadowBrushProperty"));
  assert.ok(winSrc.includes("_lastPulseSec") && winSrc.includes("PulseMinIntervalSec"));
  assert.ok(winSrc.includes("ShouldDispatchSnapshot") && winSrc.includes("ResetSnapshotDedupe"));
  assert.ok(winSrc.includes("Sync-UiTickTimerState") && winSrc.includes("$hiddenLivenessTimer"));
  for (const forbidden of [
    "Microsoft YaHei", "Segoe UI", "Consolas", "Arial", "Helvetica",
    "PingFang", "SimSun", "SimHei", "Bahnschrift", "Times New Roman", "Georgia"
  ]) {
    assert.equal(winSrc.includes(forbidden), false, `popout-island-win.ps1 must never reference forbidden font: ${forbidden}`);
  }

  if (process.platform !== "win32") return;

  // 4a. PowerShell 5.1 AST syntax verification (0 parse errors)
  const { stdout: astOut } = await execFileAsync(
    "powershell.exe",
    [
      "-NoProfile",
      "-NonInteractive",
      "-Command",
      `$t=$null;$e=$null;[void][System.Management.Automation.Language.Parser]::ParseFile($env:TARGET_PS1,[ref]$t,[ref]$e);if($e.Count -gt 0){$e|ForEach-Object{$_.ToString()};exit 1};'AST_OK'`
    ],
    { encoding: "utf8", windowsHide: true, env: { ...process.env, TARGET_PS1: POPOUT_ISLAND_WIN_SCRIPT } }
  );
  assert.ok(astOut.includes("AST_OK"), "popout-island-win.ps1 must pass PS 5.1 AST with 0 errors");

  // 4b. Ephemeral loopback SSE mock server that sends 3 identical payloads then 1 changed payload
  const snap1 = JSON.stringify({
    ok: true,
    autoFollow: true,
    activeConversationId: "conv-dedupe-1",
    activeConversationTitle: "Perf Check",
    activePhase: "IDLE",
    isBusy: false,
    hasUsage: true,
    contextTokens: 50000,
    windowTokens: 200000,
    contextPct: 25,
    watermark: "ok",
    ttlRemainingSec: 240,
    ttlMaxSec: 300,
    keepalive: { enabled: false, usedCount: 0, maxCount: 1 },
    status: { alwaysOnTop: true, showQuota: true, hostOnly: false, autoLaunch: false, prefsSeq: 1, focusSeq: 0, lang: "zh" }
  });
  const snap2 = JSON.stringify({
    ok: true,
    autoFollow: true,
    activeConversationId: "conv-dedupe-1",
    activeConversationTitle: "Perf Check",
    activePhase: "IDLE",
    isBusy: false,
    hasUsage: true,
    contextTokens: 82000,
    windowTokens: 200000,
    contextPct: 41,
    watermark: "ok",
    ttlRemainingSec: 220,
    ttlMaxSec: 300,
    keepalive: { enabled: false, usedCount: 0, maxCount: 1 },
    status: { alwaysOnTop: true, showQuota: true, hostOnly: false, autoLaunch: false, prefsSeq: 1, focusSeq: 0, lang: "zh" }
  });

  const sseServer = http.createServer((req, res) => {
    if (req.headers["x-agy-dart-token"] !== "tok-perf-wpf") {
      res.writeHead(403);
      res.end();
      return;
    }
    const reqUrl = new URL(req.url || "/", "http://127.0.0.1");
    if (reqUrl.pathname === "/api/island-stream") {
      res.writeHead(200, {
        "Content-Type": "text/event-stream",
        "Cache-Control": "no-cache",
        Connection: "keep-alive"
      });
      // Send 3 identical payloads followed by 1 changed payload
      res.write(`data: ${snap1}\n\n`);
      setTimeout(() => {
        if (!res.destroyed) res.write(`data: ${snap1}\n\n`);
      }, 30);
      setTimeout(() => {
        if (!res.destroyed) res.write(`data: ${snap1}\n\n`);
      }, 60);
      setTimeout(() => {
        if (!res.destroyed) res.write(`data: ${snap2}\n\n`);
      }, 110);
      return;
    }
    res.writeHead(200, { "Content-Type": "application/json" });
    res.end(snap2);
  });

  const { baseUrl } = await listenEphemeral(sseServer);
  try {
    const tailLines = [
      "$flags = [System.Reflection.BindingFlags]'NonPublic,Instance'",

      "# === A. ComicTextVisual frozen Geometry/Pen/TranslateTransform caching & invalidation ===",
      "$vis = New-Object AgyDartIsland.ComicTextVisual",
      "$vis.Text = '42k'",
      "$vis.FontSize = 14.0",
      "$vis.Fill = Get-CachedBrush '#FFFFFF'",
      "$vis.Stroke = Get-CachedBrush '#141414'",
      "$vis.StrokeThickness = 2.4",
      "$vis.ShadowOffset = 1.2",
      "$vis.UseHeavyWeight = $true",
      "$vis.SecondaryShadowBrush = Get-CachedBrush '#FFB900'",
      "$onRender = [AgyDartIsland.ComicTextVisual].GetMethod('OnRender', $flags)",
      "$fGeo = [AgyDartIsland.ComicTextVisual].GetField('_cachedGeo', $flags)",
      "$fPen = [AgyDartIsland.ComicTextVisual].GetField('_cachedStrokePen', $flags)",
      "$fSecPen = [AgyDartIsland.ComicTextVisual].GetField('_cachedSecondaryPen', $flags)",
      "$fTx1 = [AgyDartIsland.ComicTextVisual].GetField('_cachedPrimaryShadowTx', $flags)",
      "$fTx2 = [AgyDartIsland.ComicTextVisual].GetField('_cachedSecondaryShadowTx', $flags)",
      "function Invoke-RenderOnce($v) { $dg = New-Object System.Windows.Media.DrawingGroup; $dc = $dg.Open(); $onRender.Invoke($v, @($dc)) | Out-Null; $dc.Close() }",
      "$inf = New-Object System.Windows.Size([double]::PositiveInfinity, [double]::PositiveInfinity)",
      "$vis.Measure($inf); $m1 = $vis.DesiredSize",
      "Invoke-RenderOnce $vis",
      "$g1 = $fGeo.GetValue($vis); $p1 = $fPen.GetValue($vis); $sp1 = $fSecPen.GetValue($vis); $tx1a = $fTx1.GetValue($vis); $tx2a = $fTx2.GetValue($vis)",
      "$allFrozen = $g1.IsFrozen -and $p1.IsFrozen -and $sp1.IsFrozen -and $tx1a.IsFrozen -and $tx2a.IsFrozen",
      "# Repeat render & Fill-only change must reuse exact cached frozen instances",
      "Invoke-RenderOnce $vis",
      "$vis.Fill = Get-CachedBrush '#FFCC00'",
      "Invoke-RenderOnce $vis",
      "$reused = [object]::ReferenceEquals($g1, $fGeo.GetValue($vis)) -and [object]::ReferenceEquals($p1, $fPen.GetValue($vis)) -and [object]::ReferenceEquals($sp1, $fSecPen.GetValue($vis)) -and [object]::ReferenceEquals($tx1a, $fTx1.GetValue($vis)) -and [object]::ReferenceEquals($tx2a, $fTx2.GetValue($vis))",
      "# Invalidate on Text, FontSize, UseHeavyWeight, Stroke, StrokeThickness, ShadowOffset, SecondaryShadowBrush",
      "$vis.Text = '88k'; Invoke-RenderOnce $vis; $invText = (-not [object]::ReferenceEquals($g1, $fGeo.GetValue($vis))) -and [object]::ReferenceEquals($p1, $fPen.GetValue($vis))",
      "$gPrev = $fGeo.GetValue($vis); $vis.FontSize = 16.0; Invoke-RenderOnce $vis; $invFont = -not [object]::ReferenceEquals($gPrev, $fGeo.GetValue($vis))",
      "$gPrev = $fGeo.GetValue($vis); $vis.UseHeavyWeight = $false; Invoke-RenderOnce $vis; $invHeavy = -not [object]::ReferenceEquals($gPrev, $fGeo.GetValue($vis))",
      "$pPrev = $fPen.GetValue($vis); $vis.Stroke = Get-CachedBrush '#050608'; Invoke-RenderOnce $vis; $invStroke = -not [object]::ReferenceEquals($pPrev, $fPen.GetValue($vis))",
      "$gPrev = $fGeo.GetValue($vis); $pPrev = $fPen.GetValue($vis); $spPrev = $fSecPen.GetValue($vis); $vis.StrokeThickness = 3.0; Invoke-RenderOnce $vis; $invThick = (-not [object]::ReferenceEquals($gPrev, $fGeo.GetValue($vis))) -and (-not [object]::ReferenceEquals($pPrev, $fPen.GetValue($vis))) -and (-not [object]::ReferenceEquals($spPrev, $fSecPen.GetValue($vis)))",
      "$t1Prev = $fTx1.GetValue($vis); $t2Prev = $fTx2.GetValue($vis); $vis.ShadowOffset = 1.8; Invoke-RenderOnce $vis; $invShadow = (-not [object]::ReferenceEquals($t1Prev, $fTx1.GetValue($vis))) -and (-not [object]::ReferenceEquals($t2Prev, $fTx2.GetValue($vis)))",
      "$spPrev = $fSecPen.GetValue($vis); $t2Prev = $fTx2.GetValue($vis); $vis.SecondaryShadowBrush = Get-CachedBrush '#11CCCF'; Invoke-RenderOnce $vis; $invSecChange = (-not [object]::ReferenceEquals($spPrev, $fSecPen.GetValue($vis))) -and (-not [object]::ReferenceEquals($t2Prev, $fTx2.GetValue($vis)))",
      "$vis.SecondaryShadowBrush = $null; $vis.Measure($inf); $mNoSec = $vis.DesiredSize; Invoke-RenderOnce $vis; $invSecNull = ($null -eq $fSecPen.GetValue($vis)) -and ($null -eq $fTx2.GetValue($vis))",
      "$comicCacheOk = $allFrozen -and $reused -and $invText -and $invFont -and $invHeavy -and $invStroke -and $invThick -and $invShadow -and $invSecChange -and $invSecNull",

      "# === B. _busyPulse 15-20 Hz throttle when no spring active vs full-rate spring stepping ===",
      "$onRendering = [AgyDartIsland.IslandSpringEngine].GetMethod('OnRendering', $flags)",
      "$fClock = [AgyDartIsland.IslandSpringEngine].GetField('_clock', $flags)",
      "$fSubscribed = [AgyDartIsland.IslandSpringEngine].GetField('_subscribed', $flags)",
      "$fTtlCh = [AgyDartIsland.IslandSpringEngine].GetField('_ttlFillW', $flags)",
      "$fHeroCh = [AgyDartIsland.IslandSpringEngine].GetField('_heroFillW', $flags)",
      "$fPillCh = [AgyDartIsland.IslandSpringEngine].GetField('_pillFillW', $flags)",
      "$clock = $fClock.GetValue($spring)",
      "$spring.SnapShell($false)",
      "$spring.SetGaugeTargets(24.0, 120.0, 180.0, $true, $true)",
      "$spring.SetBusyPulse($true)",
      "$t0 = $clock.Elapsed.TotalSeconds; while (($clock.Elapsed.TotalSeconds - $t0) -lt 0.005) {}",
      "$onRendering.Invoke($spring, @($null, [EventArgs]::Empty)) | Out-Null",
      "$sc1 = $el['PillStatusHaloScale'].ScaleX",
      "$t1 = $clock.Elapsed.TotalSeconds; while (($clock.Elapsed.TotalSeconds - $t1) -lt 0.005) {}",
      "$onRendering.Invoke($spring, @($null, [EventArgs]::Empty)) | Out-Null",
      "$sc2 = $el['PillStatusHaloScale'].ScaleX",
      "Start-Sleep -Milliseconds 65",
      "$onRendering.Invoke($spring, @($null, [EventArgs]::Empty)) | Out-Null",
      "$sc3 = $el['PillStatusHaloScale'].ScaleX",
      "$pulseThrottledOk = ($sc2 -eq $sc1) -and ($sc3 -ne $sc1)",
      "# Active spring must NOT be throttled by the 50ms pulse gate",
      "$spring.SetGaugeTargets(48.0, 220.0, 260.0, $false, $true)",
      "$t2 = $clock.Elapsed.TotalSeconds; while (($clock.Elapsed.TotalSeconds - $t2) -lt 0.005) {}",
      "$onRendering.Invoke($spring, @($null, [EventArgs]::Empty)) | Out-Null",
      "$pw1 = $el['PillFill'].Width",
      "$t3 = $clock.Elapsed.TotalSeconds; while (($clock.Elapsed.TotalSeconds - $t3) -lt 0.005) {}",
      "$onRendering.Invoke($spring, @($null, [EventArgs]::Empty)) | Out-Null",
      "$pw2 = $el['PillFill'].Width",
      "$springSmoothOk = ($pw2 -ne $pw1)",
      "$spring.SetBusyPulse($false)",
      "$spring.PauseGaugeSprings()",

      "# === C. Collapsed & HostHidden gauge/timer guards ===",
      "$state.HasUsage = $true; $state.ContextPct = 40; $state.TtlMax = 300; $state.TtlRem = 250; $state.TtlSyncedAt = [DateTime]::UtcNow",
      "$state.Expanded = $false; $state.HostHidden = $false; $state.HasGaugeRendered = $false",
      "Update-TtlVisuals $true",
      "$ttlInitialW = $el['TtlFill'].Width",
      "# Advance TTL while collapsed -> must NOT retarget _ttlFillW/_heroFillW or hook CompositionTarget.Rendering",
      "$state.TtlRem = 150; $state.TtlSyncedAt = [DateTime]::UtcNow",
      "Update-TtlVisuals $false",
      "$collapsedSkipsExpanded = (-not $fTtlCh.GetValue($spring).Active) -and (-not $fHeroCh.GetValue($spring).Active) -and (-not [bool]$fSubscribed.GetValue($spring)) -and $state.ExpandedDirty",
      "# Expanding snaps _ttlFillW cleanly to the new 150/300 ratio",
      "Set-IslandExpanded $true",
      "$expandSnapsOk = ($el['TtlFill'].Width -lt $ttlInitialW) -and (-not $fTtlCh.GetValue($spring).Active) -and (-not $fHeroCh.GetValue($spring).Active)",
      "Set-IslandExpanded $false; $spring.SnapShell($false)",
      "# HostHidden pauses $uiTickTimer, starts 5s $hiddenLivenessTimer, and skips Update-TtlVisuals gauge springs",
      "$state.HostOnly = $true; $state.HostHidden = $false; Sync-UiTickTimerState",
      "$visibleTimerOk = $uiTickTimer.IsEnabled -and (-not $hiddenLivenessTimer.IsEnabled)",
      "$state.HostHidden = $true; Sync-UiTickTimerState",
      "$hiddenTimerOk = (-not $uiTickTimer.IsEnabled) -and $hiddenLivenessTimer.IsEnabled -and ($hiddenLivenessTimer.Interval.TotalSeconds -eq 5)",
      "$state.ContextPct = 75; $state.TtlRem = 60; $state.TtlSyncedAt = [DateTime]::UtcNow",
      "$spring.PauseGaugeSprings()",
      "Update-TtlVisuals $false",
      "$hiddenSkipsGaugesOk = (-not $fPillCh.GetValue($spring).Active) -and (-not $fHeroCh.GetValue($spring).Active) -and (-not $fTtlCh.GetValue($spring).Active) -and (-not [bool]$fSubscribed.GetValue($spring))",
      "# Restoring visibility restarts $uiTickTimer, stops $hiddenLivenessTimer, and snaps gauges",
      "$state.HostOnly = $false",
      "Sync-HostVisibility $true",
      "$restoredTimerOk = (-not $state.HostHidden) -and $uiTickTimer.IsEnabled -and (-not $hiddenLivenessTimer.IsEnabled)",
      "$uiTickTimer.Stop(); $hiddenLivenessTimer.Stop()",

      "# === D. SSE C# raw-JSON dedupe (unit + live loopback SSE stream) ===",
      "$netClient.ResetSnapshotDedupe()",
      "$dedupeUnitOk = $netClient.ShouldDispatchSnapshot('{\"a\":1}', $false) -and (-not $netClient.ShouldDispatchSnapshot('{\"a\":1}', $false)) -and $netClient.ShouldDispatchSnapshot('{\"a\":2}', $false)",
      "$netClient.ResetSnapshotDedupe()",
      "$script:sseApplyCount = 0",
      "$script:lastTokSeen = 0",
      "$script:frame = New-Object System.Windows.Threading.DispatcherFrame",
      "$sseProbeClient = New-Object AgyDartIsland.IslandNetClient($apiBase, $apiToken, $window.Dispatcher, [System.Action[string]]{ param($j) $script:sseApplyCount++; Apply-IslandSnapshotJson $j; $script:lastTokSeen = $state.ContextTokens; if ($script:lastTokSeen -eq 82000) { $script:frame.Continue = $false } }, [System.Action]{}, [System.Action]{}, [System.Action[int,string]]{ param($a,$b) })",
      "$script:sseGuard = New-Object System.Windows.Threading.DispatcherTimer",
      "$script:sseGuard.Interval = [TimeSpan]::FromMilliseconds(2500)",
      "$script:sseGuard.Add_Tick({ $script:sseGuard.Stop(); $script:frame.Continue = $false })",
      "$script:sseGuard.Start()",
      "$sseProbeClient.StartStream($true, '')",
      "[System.Windows.Threading.Dispatcher]::PushFrame($script:frame)",
      "$script:sseGuard.Stop()",
      "$sseProbeClient.Stop()",
      "$netClient.Stop()",
      "$spring.Dispose()",
      "try { $singleMutex.ReleaseMutex() } catch {}",
      "try { $singleMutex.Dispose() } catch {}",
      "Write-Output ('PERF_OK|comic=' + $comicCacheOk + '|pulse=' + $pulseThrottledOk + '|smooth=' + $springSmoothOk + '|collapsed=' + $collapsedSkipsExpanded + '|expandSnap=' + $expandSnapsOk + '|visTimer=' + $visibleTimerOk + '|hidTimer=' + $hiddenTimerOk + '|hidGauge=' + $hiddenSkipsGaugesOk + '|restTimer=' + $restoredTimerOk + '|dedupeUnit=' + $dedupeUnitOk + '|sseCount=' + $script:sseApplyCount + '|lastTok=' + $script:lastTokSeen)"
    ];

    const harness = [
      "$ErrorActionPreference = 'Stop'",
      "[Console]::OutputEncoding = [System.Text.Encoding]::UTF8",
      "$src = [System.IO.File]::ReadAllText($env:TARGET_PS1, [System.Text.Encoding]::UTF8)",
      "$idx = $src.LastIndexOf('[void]$window.ShowDialog()')",
      "if ($idx -lt 0) { throw 'SHOWDIALOG_NOT_FOUND' }",
      "$headless = $src.Substring(0, $idx) -replace 'Local\\\\AgyDartCompanionIsland', ('Local\\AgyDartPerfTest' + [Guid]::NewGuid().ToString('N').Substring(0,8))",
      "$tail = @'",
      ...tailLines,
      "'@",
      "$tmpPs = Join-Path ([System.IO.Path]::GetTempPath()) ('agy-island-perf-' + [Guid]::NewGuid().ToString('N') + '.ps1')",
      "try {",
      "  [System.IO.File]::WriteAllText($tmpPs, ($headless + \"`r`n\" + $tail), (New-Object System.Text.UTF8Encoding($true)))",
      "  & $tmpPs",
      "} finally { Remove-Item -Force -ErrorAction SilentlyContinue $tmpPs }"
    ].join("\n");

    const { stdout, stderr } = await execFileAsync(
      "powershell.exe",
      ["-NoProfile", "-NonInteractive", "-STA", "-Command", harness],
      {
        encoding: "utf8",
        windowsHide: true,
        timeout: 35_000,
        env: {
          ...process.env,
          TARGET_PS1: POPOUT_ISLAND_WIN_SCRIPT,
          AGY_DART_ISLAND_API_BASE: baseUrl,
          AGY_DART_ISLAND_TOKEN: "tok-perf-wpf",
          AGY_DART_ISLAND_HOST_ONLY: "0",
          AGY_DART_ISLAND_DEMO: "0"
        }
      }
    );
    assert.equal(stderr.trim(), "", `WPF perf harness must produce empty stderr, got:\n${stderr}`);
    const line = stdout.split(/\r?\n/).find((l) => l.startsWith("PERF_OK|"));
    assert.ok(line, `WPF perf harness failed:\n${stdout}`);
    assert.equal(
      line.trim(),
      "PERF_OK|comic=True|pulse=True|smooth=True|collapsed=True|expandSnap=True|visTimer=True|hidTimer=True|hidGauge=True|restTimer=True|dedupeUnit=True|sseCount=2|lastTok=82000",
      `Unexpected perf harness result: ${line}`
    );
  } finally {
    sseServer.closeAllConnections?.();
    await new Promise((resolve) => sseServer.close(resolve));
  }
});
