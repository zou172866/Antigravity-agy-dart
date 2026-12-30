import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";
import {
  acquireMemoryLock,
  applyConsolidatedMemory,
  auditMemoryBank,
  consolidateMemoryBankDeterministic,
  distillSessionToMemory,
  formatMemoryFileWithHeader,
  MEMORY_INDEX_FILENAME,
  MEMORY_LOCK_FILENAME,
  parseMemoryFileHeader,
  resolveMemoryRoot
} from "../context/lib/memory-bank.js";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const ROOT = path.resolve(__dirname, "..");
const BIN = path.join(ROOT, "bin", "agy-dart.mjs");

function makeTmpDir(prefix = "agy-v1132-mem-") {
  return fs.mkdtempSync(path.join(os.tmpdir(), prefix));
}

function rmSafe(dir) {
  try {
    fs.rmSync(dir, { recursive: true, force: true, maxRetries: 5, retryDelay: 40 });
  } catch {}
}

test("v1.13.2-OldP1-1: memory apply --dry-run (API & CLI) performs zero disk/lock/DB mutations and previews exact rev/bytes/retire", (t) => {
  const tmp = makeTmpDir("agy-v1132-dry-apply-");
  t.after(() => rmSafe(tmp));

  const ws = path.join(tmp, "repo-dry");
  const memDir = path.join(tmp, "mem");
  const uninitMemDir = path.join(tmp, "uninit-mem");
  const topicsDir = path.join(memDir, "topics");
  const draftPath = path.join(tmp, "new-topic.md");
  const nonexistentDb = path.join(tmp, "should-not-create.db");
  fs.mkdirSync(ws, { recursive: true });
  fs.mkdirSync(topicsDir, { recursive: true });

  const oldPath = path.join(topicsDir, "old.md");
  const newPath = path.join(topicsDir, "new.md");
  const indexPath = path.join(memDir, MEMORY_INDEX_FILENAME);
  const lockPath = path.join(memDir, MEMORY_LOCK_FILENAME);

  const oldRaw = formatMemoryFileWithHeader(
    "# Topic: old\n\n### 2026-11-28 · Obsolete Topic\n- Legacy note to retire.\n",
    { rev: 1, updatedAt: "2026-11-28T00:00:00.000Z", workspaceSlug: "repo-dry" }
  );
  const indexRaw = formatMemoryFileWithHeader(
    [
      "# Workspace Memory Index (`repo-dry`)",
      "",
      "Zero-LLM cross-window memory bank (plain Markdown, 0 Turn-0 prompt injection; query on demand via `ctx_search`).",
      "",
      "## Topics",
      "",
      "- [old](topics/old.md) — old (1 entry, updated 2026-11-28)"
    ].join("\n"),
    { rev: 1, updatedAt: "2026-11-28T00:00:00.000Z", workspaceSlug: "repo-dry" }
  );
  fs.writeFileSync(oldPath, oldRaw, "utf8");
  fs.writeFileSync(indexPath, indexRaw, "utf8");

  const oldBytesBefore = fs.readFileSync(oldPath);
  const indexBytesBefore = fs.readFileSync(indexPath);

  const fakeSecret = "sk-ant-api03-EEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEE";
  const draftContent = [
    "# Topic: new",
    "",
    "### 2026-12-01 · Consolidated Replacement",
    `- Durable rule keeping key redacted: ${fakeSecret}`
  ].join("\n");
  fs.writeFileSync(draftPath, draftContent, "utf8");

  const fixedNow = () => Date.parse("2026-12-01T12:00:00.000Z");

  // 1. API dryRun on existing memoryDir with --retire old (+ nonexistent topic slug ignored cleanly)
  const apiDry = applyConsolidatedMemory({
    workspaceDir: ws,
    topic: "new",
    content: draftContent,
    expectedRev: 0,
    retireTopics: ["old", "does-not-exist"],
    dryRun: true,
    memoryDir: memDir,
    nowFn: fixedNow
  });
  assert.equal(apiDry.ok, true, JSON.stringify(apiDry));
  assert.equal(apiDry.dryRun, true);
  assert.equal(apiDry.applied, false);
  assert.equal(apiDry.topic, "new");
  assert.equal(apiDry.filePath, newPath);
  assert.equal(apiDry.rev, 1);
  assert.equal(apiDry.currentRev, 0);
  assert.equal(apiDry.beforeBytes, 0);
  assert.ok(apiDry.bytes > 0);
  assert.ok(apiDry.redactedCount >= 1);
  assert.deepEqual(apiDry.retiredTopics, ["old"]);
  assert.deepEqual(apiDry.plannedRetireTopics, ["old"]);
  assert.equal(apiDry.indexChanged, true);
  assert.equal(apiDry.indexRev, 2);
  assert.equal(apiDry.ftsSync, null);

  assert.equal(fs.existsSync(newPath), false, "dryRun must NOT create new.md");
  assert.equal(fs.existsSync(lockPath), false, "dryRun must NOT create .memory.lock");
  assert.ok(fs.readFileSync(oldPath).equals(oldBytesBefore), "old.md must remain byte-for-byte identical");
  assert.ok(fs.readFileSync(indexPath).equals(indexBytesBefore), "MEMORY.md must remain byte-for-byte identical");

  // 2. API dryRun on uninitialized memoryDir must NOT mkdirSync
  const apiUninit = applyConsolidatedMemory({
    workspaceDir: ws,
    topic: "new",
    content: draftContent,
    expectedRev: 0,
    dryRun: true,
    memoryDir: uninitMemDir,
    nowFn: fixedNow
  });
  assert.equal(apiUninit.ok, true);
  assert.equal(apiUninit.dryRun, true);
  assert.equal(apiUninit.applied, false);
  assert.equal(apiUninit.rev, 1);
  assert.equal(apiUninit.indexRev, 1);
  assert.equal(apiUninit.indexChanged, true);
  assert.equal(fs.existsSync(uninitMemDir), false, "dryRun must NOT mkdir uninitialized memoryDir");

  // 3. API dryRun still enforces CAS conflicts, semantic gate, and retire slug validation
  const apiConflict = applyConsolidatedMemory({
    workspaceDir: ws,
    topic: "old",
    content: draftContent,
    expectedRev: 0,
    dryRun: true,
    memoryDir: memDir
  });
  assert.equal(apiConflict.ok, false);
  assert.equal(apiConflict.conflict, true);
  assert.equal(apiConflict.reason, "cas_revision_mismatch");
  assert.equal(apiConflict.actualRev, 1);

  const apiHollow = applyConsolidatedMemory({
    workspaceDir: ws,
    topic: "new",
    content: "# Topic: new\n\n### 2026-12-01 · Empty\n<!-- entry:1234567890ab -->\n",
    expectedRev: 0,
    dryRun: true,
    memoryDir: memDir
  });
  assert.equal(apiHollow.ok, false);
  assert.equal(apiHollow.reason, "semantic_gate_failed");

  const apiBadRetire = applyConsolidatedMemory({
    workspaceDir: ws,
    topic: "new",
    content: draftContent,
    expectedRev: 0,
    retireTopics: ["../escape"],
    dryRun: true,
    memoryDir: memDir
  });
  assert.equal(apiBadRetire.ok, false);
  assert.equal(apiBadRetire.reason, "invalid_retire_topic");

  // 4. CLI `memory apply --dry-run --retire old --json` (and without --no-fts to verify DB is never instantiated!)
  const cliDryJsonRes = spawnSync(
    process.execPath,
    [
      BIN,
      "memory",
      "apply",
      "--workspace",
      ws,
      "--memory-dir",
      memDir,
      "--topic",
      "new",
      "--rev",
      "0",
      "--file",
      draftPath,
      "--retire",
      "old",
      "--db",
      nonexistentDb,
      "--dry-run",
      "--json"
    ],
    { encoding: "utf8", timeout: 10000, windowsHide: true }
  );
  assert.equal(cliDryJsonRes.status, 0, cliDryJsonRes.stderr);
  assert.equal(cliDryJsonRes.stderr, "");
  const parsedDry = JSON.parse(cliDryJsonRes.stdout);
  assert.equal(parsedDry.ok, true);
  assert.equal(parsedDry.dryRun, true);
  assert.equal(parsedDry.applied, false);
  assert.equal(parsedDry.topic, "new");
  assert.equal(parsedDry.rev, 1);
  assert.deepEqual(parsedDry.retiredTopics, ["old"]);
  assert.deepEqual(parsedDry.plannedRetireTopics, ["old"]);
  assert.equal(parsedDry.ftsSync, null);

  assert.equal(fs.existsSync(newPath), false, "CLI --dry-run must NOT create new.md");
  assert.equal(fs.existsSync(lockPath), false, "CLI --dry-run must NOT create .memory.lock");
  assert.equal(fs.existsSync(nonexistentDb), false, "CLI --dry-run must NOT create/open SQLite DB");
  assert.ok(fs.readFileSync(oldPath).equals(oldBytesBefore), "CLI --dry-run must leave old.md byte-for-byte identical");
  assert.ok(fs.readFileSync(indexPath).equals(indexBytesBefore), "CLI --dry-run must leave MEMORY.md byte-for-byte identical");

  // 5. CLI human-readable `[DRY-RUN]` output & --help mentions --dry-run
  const cliDryHuman = spawnSync(
    process.execPath,
    [
      BIN,
      "memory",
      "apply",
      "--workspace",
      ws,
      "--memory-dir",
      memDir,
      "--topic",
      "new",
      "--rev",
      "0",
      "--file",
      draftPath,
      "--retire",
      "old",
      "--db",
      nonexistentDb,
      "--dry-run"
    ],
    { encoding: "utf8", timeout: 10000, windowsHide: true }
  );
  assert.equal(cliDryHuman.status, 0, cliDryHuman.stderr);
  assert.equal(cliDryHuman.stderr, "");
  assert.match(cliDryHuman.stdout, /\[DRY-RUN\]/);
  assert.match(cliDryHuman.stdout, /'new'/);
  assert.match(cliDryHuman.stdout, /rev:0->1/);
  assert.match(cliDryHuman.stdout, /retire=\[old\]/);
  assert.equal(fs.existsSync(newPath), false);
  assert.equal(fs.existsSync(nonexistentDb), false);
  assert.ok(fs.readFileSync(oldPath).equals(oldBytesBefore));
  assert.ok(fs.readFileSync(indexPath).equals(indexBytesBefore));

  const cliHelp = spawnSync(process.execPath, [BIN, "memory", "--help"], {
    encoding: "utf8",
    timeout: 8000,
    windowsHide: true
  });
  assert.equal(cliHelp.status, 0);
  assert.match(cliHelp.stdout, /apply\s+.*--dry-run/);

  // 6. CLI --dry-run with stale --rev returns exit code 2 without touching disk
  const cliDryConflict = spawnSync(
    process.execPath,
    [
      BIN,
      "memory",
      "apply",
      "--workspace",
      ws,
      "--memory-dir",
      memDir,
      "--topic",
      "old",
      "--rev",
      "0",
      "--file",
      draftPath,
      "--dry-run",
      "--json"
    ],
    { encoding: "utf8", timeout: 8000, windowsHide: true }
  );
  assert.equal(cliDryConflict.status, 2, cliDryConflict.stderr);
  assert.equal(JSON.parse(cliDryConflict.stdout).conflict, true);
  assert.ok(fs.readFileSync(oldPath).equals(oldBytesBefore));

  // 7. Live apply with same fixedNow matches dryRun planned byte count exactly
  const apiLive = applyConsolidatedMemory({
    workspaceDir: ws,
    topic: "new",
    content: draftContent,
    expectedRev: 0,
    retireTopics: ["old"],
    dryRun: false,
    memoryDir: memDir,
    nowFn: fixedNow
  });
  assert.equal(apiLive.ok, true);
  assert.equal(apiLive.dryRun, false);
  assert.equal(apiLive.applied, true);
  assert.equal(apiLive.bytes, apiDry.bytes, "dryRun planned bytes must match live written bytes");
  assert.equal(apiLive.rev, apiDry.rev);
  assert.equal(apiLive.indexRev, apiDry.indexRev);
  assert.equal(fs.existsSync(newPath), true);
  assert.equal(fs.existsSync(oldPath), false);
});

test("memory ownership and default bank identity agree across Windows 8.3 paths", { skip: process.platform !== "win32" }, (t) => {
  const tmp = makeTmpDir();
  t.after(() => rmSafe(tmp));
  const workspace = path.join(tmp, "memoryworkspace");
  fs.mkdirSync(workspace);
  const alias = path.join(tmp, "MEMORY~1");
  if (!fs.existsSync(alias)) return t.skip("8.3 names unavailable on this volume");
  const canonical = fs.realpathSync.native(workspace);
  assert.equal(fs.realpathSync.native(alias), canonical);

  const options = { homeDir: path.join(tmp, "home") };
  const defaultBank = resolveMemoryRoot(canonical, {}, options);
  const aliasBank = resolveMemoryRoot(alias, {}, options);
  assert.equal(aliasBank.workspaceHash, defaultBank.workspaceHash);
  assert.equal(aliasBank.memoryRoot, defaultBank.memoryRoot);

  const local = { memoryDir: path.join(alias, "missing", "memory") };
  const resolveLocal = () => resolveMemoryRoot(canonical, local, options);
  assert.equal(resolveLocal().isExternalCustomDir, false);
  fs.mkdirSync(local.memoryDir, { recursive: true });
  assert.equal(resolveLocal().isExternalCustomDir, false);
  const shared = { memoryDir: path.join(tmp, "shared") };
  assert.equal(resolveMemoryRoot(alias, shared, options).isExternalCustomDir, true);
});

test("v1.13.2-OldP1-2: memory prune keeps valid root-level/absolute file refs and preserves foreign-project entries in shared memoryDir", (t) => {
  const tmp = makeTmpDir("agy-v1132-prune-scope-");
  t.after(() => rmSafe(tmp));

  const wsA = path.join(tmp, "proj-a");
  const wsB = path.join(tmp, "proj-b");
  const sameName1 = path.join(tmp, "org-one", "app");
  const sameName2 = path.join(tmp, "org-two", "app");
  const memSingle = path.join(wsA, "mem-single");
  const memShared = path.join(tmp, "mem-shared");
  const memSameSlug = path.join(tmp, "mem-same-slug");

  fs.mkdirSync(path.join(wsA, "src"), { recursive: true });
  fs.mkdirSync(path.join(wsB, "src"), { recursive: true });
  fs.mkdirSync(path.join(sameName1, "src"), { recursive: true });
  fs.mkdirSync(path.join(sameName2, "src"), { recursive: true });
  fs.mkdirSync(path.join(memSingle, "topics"), { recursive: true });

  // Live files in wsA
  const readmeA = path.join(wsA, "README.md");
  fs.writeFileSync(readmeA, "# Project A\n", "utf8");
  fs.writeFileSync(path.join(wsA, "Makefile"), "all:\n\techo ok\n", "utf8");
  const designNotes = path.join(wsA, "Design Notes.md");
  fs.writeFileSync(designNotes, "Design notes", "utf8");
  fs.writeFileSync(path.join(wsA, "src", "a-alive.js"), "export const a = 1;\n", "utf8");

  // Live file ONLY in wsB (does NOT exist in wsA)
  fs.writeFileSync(path.join(wsB, "src", "live.js"), "export const b = 2;\n", "utf8");

  // Live file ONLY in sameName2 (does NOT exist in sameName1)
  fs.writeFileSync(path.join(sameName2, "src", "only-two.js"), "export const two = 2;\n", "utf8");

  const fixedNow = () => Date.parse("2026-12-01T12:00:00Z");

  // --- Part A: Root-level files (`README.md`, `./Makefile:2`) + in-workspace absolute path + truly dead paths ---
  const singleSessionsPath = path.join(memSingle, "topics", "sessions.md");
  // Keep all seven entries recent so only file references determine eviction in the CLI.
  const sessionDate = new Date().toISOString().slice(0, 10);
  const singleSessionsBody = [
    "# Topic: sessions",
    "",
    "<!-- agy-dart:auto-entries -->",
    "",
    `### ${sessionDate} · cites live root README.md plus removed file`,
    "<!-- entry:101010101010 -->",
    "- **Context**: trigger=stop | conv=root0001",
    "- **Modified (2)**: `README.md`, `src/removed.js`",
    "",
    `### ${sessionDate} · cites ./Makefile:1 plus removed file`,
    "<!-- entry:202020202020 -->",
    "- **Context**: trigger=stop | conv=root0002",
    "- **Modified (2)**: `./Makefile:1`, `src/removed.js`",
    "",
    `### ${sessionDate} · cites absolute in-workspace README.md plus removed file`,
    "<!-- entry:303030303030 -->",
    "- **Context**: trigger=stop | conv=root0003",
    `- **Modified (2)**: \`${readmeA}#L1-L5\`, \`src/removed.js\``,
    "",
    `### ${sessionDate} · cites only code identifiers`,
    "<!-- entry:404040404040 -->",
    "- Always check `res.ok` and `err.code` before retrying.",
    "",
    `### ${sessionDate} · absolute path with spaces`,
    "<!-- entry:606060606060 -->",
    `- Files: \`${designNotes}\`, \`src/removed.js\``,
    "",
    `### ${sessionDate} · relative path with spaces`,
    "<!-- entry:707070707070 -->",
    "- Files: `Design Notes.md`, `src/removed.js`",
    "",
    `### ${sessionDate} · all referenced files truly dead`,
    "<!-- entry:505050505050 -->",
    "- **Context**: trigger=stop | conv=dead0001",
    "- **Modified (2)**: `src/removed.js`, `src/also-gone.js`",
    `- Memory topic: \`${singleSessionsPath}\``
  ].join("\n");
  fs.writeFileSync(
    singleSessionsPath,
    formatMemoryFileWithHeader(singleSessionsBody, { rev: 1, workspaceSlug: "proj-a" }),
    "utf8"
  );
  const singleBefore = fs.readFileSync(singleSessionsPath, "utf8");

  // auditMemoryBank must stay conservative and NOT flag `res.ok` / `err.code` as stalePaths
  const auditSingle = auditMemoryBank({
    workspaceDir: wsA,
    cfg: { memoryBank: true, memoryDir: memSingle }
  });
  assert.equal(auditSingle.ok, true);
  assert.equal(
    auditSingle.stalePaths.some((p) => p.path === "res.ok" || p.path === "err.code"),
    false,
    "auditMemoryBank must not falsely report code identifiers as stalePaths"
  );

  // Dry-run prune: plans evicting ONLY entry 505050505050
  const drySingle = consolidateMemoryBankDeterministic({
    workspaceDir: wsA,
    cfg: { memoryBank: true, memoryDir: memSingle },
    dryRun: true
  });
  assert.equal(drySingle.ok, true);
  assert.equal(drySingle.changed, true);
  assert.equal(drySingle.removedCount, 1);
  assert.equal(fs.readFileSync(singleSessionsPath, "utf8"), singleBefore);

  // Live CLI prune: keeps root README.md, ./Makefile:1, abs README.md, code identifiers; evicts truly dead record
  const cliSingle = spawnSync(
    process.execPath,
    [BIN, "memory", "prune", "--workspace", wsA, "--memory-dir", memSingle, "--no-fts", "--json"],
    { encoding: "utf8", timeout: 10000, windowsHide: true }
  );
  assert.equal(cliSingle.status, 0, cliSingle.stderr);
  assert.equal(cliSingle.stderr, "");
  const cliSingleJson = JSON.parse(cliSingle.stdout);
  assert.equal(cliSingleJson.ok, true);
  assert.equal(cliSingleJson.removedCount, 1);

  const singleAfter = fs.readFileSync(singleSessionsPath, "utf8");
  assert.ok(singleAfter.includes("absolute path with spaces"));
  assert.ok(singleAfter.includes("relative path with spaces"));
  assert.ok(singleAfter.includes("cites live root README.md plus removed file"), "Record citing live README.md must be kept");
  assert.ok(singleAfter.includes("cites ./Makefile:1 plus removed file"), "Record citing live ./Makefile:1 must be kept");
  assert.ok(singleAfter.includes("cites absolute in-workspace README.md plus removed file"), "Record citing live absolute path inside workspace must be kept");
  assert.ok(singleAfter.includes("cites only code identifiers"), "Record citing code identifiers must be kept");
  assert.equal(singleAfter.includes("all referenced files truly dead"), false, "Record whose cited paths are ALL dead must still be evicted");

  // --- Part B: Two projects A & B sharing one absolute `memoryDir` ---
  const sharedCfg = { memoryBank: true, memoryAutoDistill: true, memoryDir: memShared };
  const rootA = resolveMemoryRoot(wsA, sharedCfg);
  const rootB = resolveMemoryRoot(wsB, sharedCfg);
  assert.ok(rootA && rootB);
  assert.notEqual(rootA.workspaceHash, rootB.workspaceHash);
  assert.equal(rootA.isExternalCustomDir, true);
  assert.equal(rootB.isExternalCustomDir, true);

  // B distills session citing B's live `src/live.js`
  const distB = distillSessionToMemory({
    workspaceDir: wsB,
    sessionId: "conv-b-001",
    conversationId: "conv-b-001",
    trigger: "stop",
    checkpoint: { modifiedFiles: ["src/live.js"] },
    cfg: sharedCfg,
    syncFts: false,
    nowFn: fixedNow
  });
  assert.equal(distB.ok, true);
  assert.equal(distB.changed, true);

  // A distills one alive session and one dead session into the SAME shared memoryDir
  const distAAlive = distillSessionToMemory({
    workspaceDir: wsA,
    sessionId: "conv-a-live",
    conversationId: "conv-a-live",
    trigger: "stop",
    checkpoint: { modifiedFiles: ["src/a-alive.js"] },
    cfg: sharedCfg,
    syncFts: false,
    nowFn: fixedNow
  });
  assert.equal(distAAlive.ok, true);

  const distADead = distillSessionToMemory({
    workspaceDir: wsA,
    sessionId: "conv-a-dead",
    conversationId: "conv-a-dead",
    trigger: "stop",
    checkpoint: { modifiedFiles: ["src/a-removed.js"] },
    cfg: sharedCfg,
    syncFts: false,
    nowFn: fixedNow
  });
  assert.equal(distADead.ok, true);

  const sharedSessionsPath = path.join(memShared, "topics", "sessions.md");
  const sharedSessionsBefore = fs.readFileSync(sharedSessionsPath, "utf8");
  assert.match(sharedSessionsBefore, new RegExp(`ws:${rootB.workspaceHash}`));
  assert.match(sharedSessionsBefore, new RegExp(`ws:${rootA.workspaceHash}`));
  // Verify header preserved project B ownership rather than claiming sole ownership for A
  const parsedSharedHeader = parseMemoryFileHeader(sharedSessionsBefore);
  assert.equal(parsedSharedHeader.workspaceHash, rootB.workspaceHash);

  // Also add a legacy untagged topic file owned by B (header workspace:proj-b)
  const legacyBPath = path.join(memShared, "topics", "decisions.md");
  const legacyBContent = [
    "# Topic: decisions",
    "",
    "<!-- agy-dart:auto-entries -->",
    "",
    "### 2026-11-29 · Project B Legacy Untagged Decision",
    "<!-- entry:bbbbbbbbbbbb -->",
    "- Keeps `src/live.js` as primary module."
  ].join("\n");
  fs.writeFileSync(
    legacyBPath,
    formatMemoryFileWithHeader(legacyBContent, { rev: 1, workspaceSlug: "proj-b" }),
    "utf8"
  );

  // Also add an untagged manual entry inside the mixed-workspace sessions.md
  fs.writeFileSync(
    sharedSessionsPath,
    `${sharedSessionsBefore.trimEnd()}\n\n### 2026-11-29 · Untagged Shared Manual Entry\n<!-- entry:cccccccccccc -->\n- Refers to \`src/live.js\` without ws tag.\n`,
    "utf8"
  );

  // auditMemoryBank from A must NOT flag B's `src/live.js` as stale
  const auditFromA = auditMemoryBank({
    workspaceDir: wsA,
    cfg: sharedCfg,
    nowFn: fixedNow
  });
  assert.equal(auditFromA.ok, true);
  assert.equal(
    auditFromA.stalePaths.some((p) => p.path === "src/live.js"),
    false,
    "auditMemoryBank from A must skip B's foreign entries"
  );
  assert.equal(
    auditFromA.stalePaths.some((p) => p.path === "src/a-removed.js"),
    true,
    "auditMemoryBank from A must still report A's own dead path"
  );

  // Prune --dry-run from A: plans removing ONLY A's dead entry, keeping B's entry & legacy untagged entries
  const dryFromA = consolidateMemoryBankDeterministic({
    workspaceDir: wsA,
    cfg: sharedCfg,
    dryRun: true,
    nowFn: fixedNow
  });
  assert.equal(dryFromA.ok, true);
  assert.equal(dryFromA.changed, true);
  assert.equal(dryFromA.removedCount, 1);

  // Live prune from A
  const liveFromA = consolidateMemoryBankDeterministic({
    workspaceDir: wsA,
    cfg: sharedCfg,
    dryRun: false,
    syncFts: false,
    nowFn: fixedNow
  });
  assert.equal(liveFromA.ok, true);
  assert.equal(liveFromA.removedCount, 1);

  const sharedSessionsAfter = fs.readFileSync(sharedSessionsPath, "utf8");
  assert.ok(sharedSessionsAfter.includes("src/live.js"), "Project B's record must survive prune from Project A");
  assert.ok(sharedSessionsAfter.includes("conv=conv-b-0"), "Project B's distilled session must survive prune from A");
  assert.ok(sharedSessionsAfter.includes("Untagged Shared Manual Entry"), "Untagged entry in multi-ws external memoryDir must survive prune from A");
  assert.ok(sharedSessionsAfter.includes("src/a-alive.js"), "Project A's live record must survive prune from A");
  assert.equal(sharedSessionsAfter.includes("src/a-removed.js"), false, "Project A's dead record must still be evicted");
  assert.ok(
    fs.readFileSync(legacyBPath, "utf8").includes("Project B Legacy Untagged Decision"),
    "Legacy file with workspace:proj-b header must survive prune from Project A"
  );

  // --- Part C: Two distinct projects with identical basename (`app`) sharing one absolute `memoryDir` ---
  const sameSlugCfg = { memoryBank: true, memoryAutoDistill: true, memoryDir: memSameSlug };
  const dTwo = distillSessionToMemory({
    workspaceDir: sameName2,
    sessionId: "conv-app-two",
    conversationId: "conv-app-two",
    trigger: "stop",
    checkpoint: { modifiedFiles: ["src/only-two.js"] },
    cfg: sameSlugCfg,
    syncFts: false,
    nowFn: fixedNow
  });
  assert.equal(dTwo.ok, true);

  const pruneFromOne = consolidateMemoryBankDeterministic({
    workspaceDir: sameName1,
    cfg: sameSlugCfg,
    dryRun: false,
    syncFts: false,
    nowFn: fixedNow
  });
  assert.equal(pruneFromOne.ok, true);
  assert.equal(pruneFromOne.removedCount, 0, "Same-basename workspace must not evict another workspace's entries");
  assert.ok(
    fs.readFileSync(path.join(memSameSlug, "topics", "sessions.md"), "utf8").includes("src/only-two.js"),
    "org-two/app record must survive prune from org-one/app"
  );
});

test("shared Memory Bank keeps foreign and ambiguously owned legacy pitfalls across distill and prune", (t) => {
  const tmp = makeTmpDir("agy-review-legacy-pitfall-");
  t.after(() => rmSafe(tmp));
  for (const sameName of [false, true]) {
    const dir = path.join(tmp, sameName ? "same-slug" : "distinct-slugs");
    const a = path.join(dir, "org-a", sameName ? "app" : "project-a");
    const b = path.join(dir, "org-b", sameName ? "app" : "project-b");
    fs.mkdirSync(path.join(a, "src"), { recursive: true });
    fs.mkdirSync(path.join(b, "src"), { recursive: true });
    fs.writeFileSync(path.join(a, "src", "a-only.js"), "a");
    fs.writeFileSync(path.join(b, "src", "b-only.js"), "b");
    const cfg = { memoryBank: true, memoryAutoDistill: true, memoryDir: path.join(dir, "shared") };
    const nowFn = () => Date.parse("2026-12-02T12:00:00Z");
    const distill = (workspaceDir, file) => distillSessionToMemory({
      workspaceDir, cfg, nowFn, conversationId: path.basename(file), trigger: "stop", syncFts: false,
      checkpoint: {
        modifiedFiles: [file],
        lastTest: { ok: false, command: "npm test", exitCode: 1, failureExcerpt: "Assertion failed" }
      }
    });
    assert.ok(distill(b, "src/b-only.js").ok);
    const pitfalls = path.join(cfg.memoryDir, "topics", "pitfalls.md");
    const legacy = fs.readFileSync(pitfalls, "utf8").replace(/ ws:[0-9a-f]{12}/g, "");
    fs.writeFileSync(pitfalls, legacy, "utf8");
    // Upgrade directly from a slug-only file before either project writes a tagged entry.
    for (const dryRun of [true, false]) {
      const result = consolidateMemoryBankDeterministic({ workspaceDir: a, cfg, dryRun, nowFn, syncFts: false });
      assert.ok(result.ok);
      assert.equal(result.removedCount, 0);
      assert.equal(fs.readFileSync(pitfalls, "utf8"), legacy);
    }
    assert.ok(distill(a, "src/a-only.js").ok);
    assert.ok(consolidateMemoryBankDeterministic({ workspaceDir: a, cfg, nowFn, syncFts: false }).ok);
    const after = fs.readFileSync(pitfalls, "utf8");
    assert.match(after, /b-only\.js/);
    assert.match(after, /a-only\.js/);
    assert.equal((after.match(/^### /gm) || []).length, 2);
    assert.equal(parseMemoryFileHeader(after).workspaceHash, "");
  }
});

test("v1.13.2-OldP2-7: memory prune returns ok:false and exit code 1 on lock_timeout, preserves partial success, and recovers on retry", (t) => {
  const tmp = makeTmpDir("agy-v1132-lock-prune-");
  t.after(() => rmSafe(tmp));

  const ws = path.join(tmp, "repo-lock");
  const memDir = path.join(ws, "mem-lock");
  const topicsDir = path.join(memDir, "topics");
  fs.mkdirSync(path.join(ws, "src"), { recursive: true });
  fs.mkdirSync(topicsDir, { recursive: true });

  const fixedNow = () => Date.parse("2026-12-01T12:00:00Z");

  const pitfallsPath = path.join(topicsDir, "pitfalls.md");
  const sessionsPath = path.join(topicsDir, "sessions.md");
  const pitfallsInit = formatMemoryFileWithHeader(
    [
      "# Topic: pitfalls",
      "",
      "<!-- agy-dart:auto-entries -->",
      "",
      "### 2026-11-20 · test failure: npm test",
      "<!-- entry:aaaa11111111 -->",
      "- **Check**: TEST FAIL (exit 1) `npm test`",
      "- **Root Cause Anchor**: ETIMEDOUT at src/db.js:10:1 after 50ms",
      "",
      "### 2026-11-28 · test failure: npm test",
      "<!-- entry:bbbb22222222 -->",
      "- **Check**: TEST FAIL (exit 1) `npm test`",
      "- **Root Cause Anchor**: ETIMEDOUT at src/db.js:42:9 after 90ms"
    ].join("\n"),
    { rev: 1, workspaceSlug: "repo-lock" }
  );
  const sessionsInit = formatMemoryFileWithHeader(
    [
      "# Topic: sessions",
      "",
      "<!-- agy-dart:auto-entries -->",
      "",
      "### 2026-11-29 · dead session entry",
      "<!-- entry:cccc33333333 -->",
      "- **Context**: trigger=stop | conv=deadlock1",
      "- **Modified (1)**: `src/does-not-exist.js`"
    ].join("\n"),
    { rev: 1, workspaceSlug: "repo-lock" }
  );

  // --- 1. API: full lock timeout while .memory.lock is held ---
  fs.writeFileSync(sessionsPath, sessionsInit, "utf8");
  const cfg = { memoryBank: true, memoryDir: memDir };

  const heldFull = acquireMemoryLock(memDir, { timeoutMs: 200 });
  assert.ok(heldFull);
  try {
    const apiTimeout = consolidateMemoryBankDeterministic({
      workspaceDir: ws,
      cfg,
      dryRun: false,
      syncFts: false,
      lockTimeoutMs: 100,
      nowFn: Date.now
    });
    assert.equal(apiTimeout.ok, false, "Lock timeout must set ok=false");
    assert.equal(apiTimeout.reason, "lock_timeout");
    assert.equal(apiTimeout.anyWritten, false);
    assert.deepEqual(apiTimeout.blockedTopics, []);
    assert.equal(apiTimeout.failedTopics.length, 1);
    assert.equal(apiTimeout.failedTopics[0].topic, "sessions");
    assert.equal(apiTimeout.failedTopics[0].filePath, sessionsPath);
    assert.equal(apiTimeout.failedTopics[0].reason, "lock_timeout");
    const sessPlan = apiTimeout.topics.find((x) => x.topic === "sessions");
    assert.equal(sessPlan?.failed, true);
    assert.equal(sessPlan?.reason, "lock_timeout");
    assert.equal(fs.readFileSync(sessionsPath, "utf8"), sessionsInit, "Timed-out topic must remain untouched");
  } finally {
    heldFull.release();
  }

  // --- 2. CLI: lock timeout exits non-zero (1) in both human-readable and --json modes, then succeeds after lock release ---
  const heldCli = acquireMemoryLock(memDir, { timeoutMs: 200 });
  assert.ok(heldCli);
  try {
    const cliFailText = spawnSync(
      process.execPath,
      [BIN, "memory", "prune", "--workspace", ws, "--memory-dir", memDir, "--no-fts"],
      { encoding: "utf8", timeout: 15000, windowsHide: true }
    );
    assert.equal(cliFailText.status, 1, `Expected exit 1 on lock timeout, got ${cliFailText.status}; stderr=${cliFailText.stderr}`);
    assert.match(cliFailText.stderr, /lock_timeout/);
    assert.match(cliFailText.stderr, /sessions/);

    const cliFailJson = spawnSync(
      process.execPath,
      [BIN, "memory", "prune", "--workspace", ws, "--memory-dir", memDir, "--no-fts", "--json"],
      { encoding: "utf8", timeout: 15000, windowsHide: true }
    );
    assert.equal(cliFailJson.status, 1, `Expected exit 1 on lock timeout (--json), got ${cliFailJson.status}`);
    const failPayload = JSON.parse(cliFailJson.stdout);
    assert.equal(failPayload.ok, false);
    assert.equal(failPayload.reason, "lock_timeout");
    assert.equal(failPayload.failedTopics.length, 1);
    assert.equal(failPayload.failedTopics[0].topic, "sessions");
    assert.equal(failPayload.failedTopics[0].reason, "lock_timeout");
  } finally {
    heldCli.release();
  }

  // Releasing lock and retrying completes prune cleanly with exit 0
  const cliRecover = spawnSync(
    process.execPath,
    [BIN, "memory", "prune", "--workspace", ws, "--memory-dir", memDir, "--no-fts", "--json"],
    { encoding: "utf8", timeout: 10000, windowsHide: true }
  );
  assert.equal(cliRecover.status, 0, cliRecover.stderr);
  assert.equal(cliRecover.stderr, "");
  const recoverJson = JSON.parse(cliRecover.stdout);
  assert.equal(recoverJson.ok, true);
  assert.deepEqual(recoverJson.failedTopics, []);
  assert.equal(recoverJson.removedCount, 1);
  assert.equal(fs.readFileSync(sessionsPath, "utf8").includes("dead session entry"), false);

  // --- 3. Partial success: `pitfalls.md` succeeds before lock is acquired, `sessions.md` hits lock_timeout, retry finishes remaining ---
  fs.writeFileSync(pitfallsPath, pitfallsInit, "utf8");
  fs.writeFileSync(sessionsPath, sessionsInit, "utf8");

  let partialLock = null;
  let acquiring = false;
  const partialNowFn = () => {
    if (!partialLock && !acquiring) {
      try {
        // Once pitfalls.md has been pruned and its lock released, grab .memory.lock before sessions.md runs
        if (fs.readFileSync(pitfallsPath, "utf8").includes("×2")) {
          acquiring = true;
          partialLock = acquireMemoryLock(memDir, { timeoutMs: 50 });
          acquiring = false;
        }
      } catch {
        acquiring = false;
      }
    }
    return Date.now();
  };

  try {
    const partialRes = consolidateMemoryBankDeterministic({
      workspaceDir: ws,
      cfg,
      dryRun: false,
      syncFts: false,
      lockTimeoutMs: 100,
      nowFn: partialNowFn
    });
    assert.ok(partialLock, "Test hook must have acquired lock right after pitfalls.md succeeded");
    assert.equal(partialRes.ok, false, "Partial failure must return ok=false");
    assert.equal(partialRes.reason, "lock_timeout");
    assert.equal(partialRes.anyWritten, true, "Successful topic write must be reflected in anyWritten");
    assert.equal(partialRes.mergedCount, 1);
    assert.equal(partialRes.failedTopics.length, 1);
    assert.equal(partialRes.failedTopics[0].topic, "sessions");
    assert.equal(partialRes.failedTopics[0].reason, "lock_timeout");
    assert.equal(partialRes.indexError, "lock_timeout", "Index write timeout must also be captured");

    const pitTopic = partialRes.topics.find((x) => x.topic === "pitfalls");
    const sessTopic = partialRes.topics.find((x) => x.topic === "sessions");
    assert.equal(pitTopic?.applied, true);
    assert.equal(sessTopic?.applied, false);
    assert.equal(sessTopic?.failed, true);

    // Partial success on unlocked topic persisted on disk; locked topic untouched
    assert.match(fs.readFileSync(pitfallsPath, "utf8"), /×2/);
    assert.ok(fs.readFileSync(sessionsPath, "utf8").includes("dead session entry"));
  } finally {
    partialLock?.release();
  }

  // Retry after releasing lock finishes remaining sessions.md and updates MEMORY.md with ok=true
  const retryRes = consolidateMemoryBankDeterministic({
    workspaceDir: ws,
    cfg,
    dryRun: false,
    syncFts: false,
    nowFn: fixedNow
  });
  assert.equal(retryRes.ok, true, JSON.stringify(retryRes));
  assert.deepEqual(retryRes.failedTopics, []);
  assert.equal(retryRes.removedCount, 1);
  assert.ok(Number.isInteger(retryRes.indexRev) && retryRes.indexRev >= 1);
  assert.match(fs.readFileSync(pitfallsPath, "utf8"), /×2/);
  assert.equal(fs.readFileSync(sessionsPath, "utf8").includes("dead session entry"), false);
});
