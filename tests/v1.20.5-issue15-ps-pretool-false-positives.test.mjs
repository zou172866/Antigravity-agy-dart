import assert from "node:assert/strict";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import test from "node:test";

import { evaluatePreToolPayload, inspectCommand } from "../hooks/pre-tool-use.mjs";

function makeTempDir(t, prefix = "agy-issue15-") {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), prefix));
  t.after(() => {
    fs.rmSync(dir, { recursive: true, force: true, maxRetries: 5, retryDelay: 50 });
  });
  return dir;
}

test("Issue #15 RC1: PowerShell @{} hashtables, scriptblocks, and non-dump verb prefixes do not false-positive", async (t) => {
  const cwd = makeTempDir(t, "agy-issue15-rc1-");
  const dbPath = path.join(cwd, "context.db");
  const cfgPath = path.join(cwd, "missing-cfg.json");
  const bigFile = path.join(cwd, "big.log");
  fs.writeFileSync(bigFile, "log line payload\n".repeat(2500), "utf8"); // > 40 KB

  const allowedCommands = [
    // Exact Issue #15 reproduction #1
    [
      "Get-ChildItem -LiteralPath 'D:\\example' -Force | ForEach-Object {",
      "  [PSCustomObject]@{ Name = $_.Name; Type = 'Dir' }",
      "} | Format-Table -AutoSize"
    ].join("\n"),
    // Single-line hashtable with Type / Cat / Gc / Curl / Wget keys
    "$item = [PSCustomObject]@{ Name = 'a'; Type = 'Dir'; Cat = 'Meow'; Gc = 1; Curl = 'x'; Wget = 'y' }; $item | Format-Table",
    // Multi-line hashtable with newlines, comments, and nested hashtable
    [
      "$meta = @{",
      "  # Item metadata",
      "  Name = $_.Name",
      "  Type = 'Dir'",
      "  Nested = @{",
      "    Type = 'File'",
      "    Cat = 'Small'",
      "  }",
      "}"
    ].join("\n"),
    // Calculated Select-Object property hashtable containing a nested scriptblock
    "Get-ChildItem | Select-Object Name, @{ Name = 'Type'; Expression = { if ($_.PSIsContainer) { 'Dir' } else { 'File' } } }",
    // Compact PowerShell % alias without space before {
    "Get-ChildItem | %{[PSCustomObject]@{Name=$_.Name;Type='Dir'}}",
    // Outer limiter after ForEach-Object scriptblock
    "Get-ChildItem *.txt | ForEach-Object { Get-Content $_.FullName } | Select-Object -First 20",
    `Get-ChildItem *.log | ForEach-Object { Get-Content "${bigFile}" } | Select-Object -First 20`,
    // Assigned hashtable capturing a loop variable
    "$obj = [PSCustomObject]@{ Name = $_.Name; Raw = (Get-Content $_.FullName -Raw) }",
    // Non-dump commands / Bash brace expansions that previously collided with \b
    "echo {cat,dog}",
    "type-check src/app.ts",
    "curl-config --version",
    "gc.collect()"
  ];

  for (const cmd of allowedCommands) {
    const res = inspectCommand({ commandLine: cmd, cwd, sessionId: "issue15-rc1" });
    assert.equal(res.shouldDeny, false, `Expected command to be allowed: ${cmd}\nDenied reason: ${res.reason}`);
  }

  // End-to-end PreToolUse evaluation (both native run_command and pwsh bridge format)
  const prevDb = process.env.AGY_DART_DB_PATH;
  const prevCfg = process.env.AGY_DART_CONFIG_PATH;
  process.env.AGY_DART_DB_PATH = dbPath;
  process.env.AGY_DART_CONFIG_PATH = cfgPath;
  t.after(() => {
    if (prevDb === undefined) delete process.env.AGY_DART_DB_PATH;
    else process.env.AGY_DART_DB_PATH = prevDb;
    if (prevCfg === undefined) delete process.env.AGY_DART_CONFIG_PATH;
    else process.env.AGY_DART_CONFIG_PATH = prevCfg;
  });

  const exactRepro1 =
    "Get-ChildItem -LiteralPath 'D:\\example' -Force | ForEach-Object {\n  [PSCustomObject]@{ Name = $_.Name; Type = 'Dir' }\n} | Format-Table -AutoSize";
  const nativeRes = await evaluatePreToolPayload({
    conversationId: "issue15-e2e-1",
    cwd,
    toolCall: { name: "run_command", args: { CommandLine: exactRepro1 } }
  });
  assert.equal(nativeRes.verdict.decision, "allow", `Native PreToolUse denied valid hashtable pipeline: ${nativeRes.verdict.reason}`);

  const bridgeRes = await evaluatePreToolPayload({
    conversationId: "issue15-e2e-2",
    cwd,
    hook_event_name: "PreToolUse",
    tool_name: "pwsh",
    tool_input: { command: exactRepro1 }
  });
  assert.equal(bridgeRes.verdict.decision, "allow", `pwsh bridge PreToolUse denied valid hashtable pipeline: ${bridgeRes.verdict.reason}`);
});

test("Issue #15 RC2: PowerShell common/paging value flags, colon syntax, and captured variable paths work without false denials", (t) => {
  const cwd = makeTempDir(t, "agy-issue15-rc2-");
  const repoDir = path.join(cwd, "repo");
  fs.mkdirSync(repoDir, { recursive: true });
  const lakeToml = path.join(repoDir, "lakefile.toml");
  const smallFile = path.join(cwd, "small.txt");
  const bigFile = path.join(cwd, "big.log");
  fs.writeFileSync(lakeToml, 'name = "demo"\nversion = "0.1.0"\n', "utf8");
  fs.writeFileSync(smallFile, "hello world\n", "utf8");
  fs.writeFileSync(bigFile, "large line payload\n".repeat(2500), "utf8");

  const allowedCommands = [
    // Exact Issue #15 reproduction #2 (lakefile.toml exists & is small; lakefile.lean is piped to Select-Object -First 60)
    'Get-Content "repo\\lakefile.toml" -ErrorAction SilentlyContinue; Get-Content "repo\\lakefile.lean" -ErrorAction SilentlyContinue | Select-Object -First 60',
    // Short aliases & colon syntax on Get-Content / gc
    'Get-Content "small.txt" -ea SilentlyContinue',
    'gc "small.txt" -ea SilentlyContinue -wa Ignore',
    'Get-Content -ErrorAction:SilentlyContinue "small.txt"',
    'Get-Content -ErrorAction:"SilentlyContinue" "small.txt"',
    'Get-Content "small.txt" -WarningAction SilentlyContinue -InformationAction SilentlyContinue -ProgressAction SilentlyContinue',
    'Get-Content "small.txt" -ErrorVariable err -WarningVariable w -InformationVariable iv -OutVariable out -OutBuffer 10 -PipelineVariable pv',
    'Get-Content "small.txt" -ev err -wv w -iv iv -ov out -ob 10 -pv pv',
    'Get-Content -LiteralPath:"small.txt" -ErrorAction SilentlyContinue',
    // PowerShell cat alias with action preference
    'cat "small.txt" -ErrorAction SilentlyContinue',
    'cat "small.txt" -ea SilentlyContinue',
    // Paging flags with space, colon, and ; chaining on large files
    'Get-Content "big.log" -TotalCount 60 -ErrorAction SilentlyContinue; Get-Content "big.log" -Head:60 -ea SilentlyContinue',
    'Get-Content "big.log" -First:20; Get-Content "big.log" -Tail:20; Get-Content "big.log" -Last 20',
    'Get-Content "big.log" | select -Skip 10 -First 50',
    // Non-numeric -TotalCount on a small file must not treat $limit as a filename
    'Get-Content "small.txt" -TotalCount $limit',
    // Captured or filtered $env:... / $var\... / $($_.FullName) paths
    '$raw = (Get-Content "$env:APPDATA\\app\\config.json" -Raw)',
    'Get-Content "$dir\\app.log" | Select-String "ERROR"',
    'Get-ChildItem | ForEach-Object { $raw = (Get-Content "$($_.FullName)" -Raw); $raw.Length }'
  ];

  for (const cmd of allowedCommands) {
    const res = inspectCommand({ commandLine: cmd, cwd, sessionId: "issue15-rc2" });
    assert.equal(res.shouldDeny, false, `Expected command to be allowed: ${cmd}\nDenied reason: ${res.reason}`);
  }
});

test("Issue #15 security: scriptblocks, hashtables, unbalanced braces, GNU cat short flags, colon -Path:, and sensitive files cannot bypass guard", (t) => {
  const cwd = makeTempDir(t, "agy-issue15-sec-");
  const repoDir = path.join(cwd, "repo");
  fs.mkdirSync(repoDir, { recursive: true });
  const bigFile = path.join(cwd, "big.log");
  const nestedBigFile = path.join(repoDir, "big.log");
  const envFile = path.join(cwd, ".env");
  const nestedEnvFile = path.join(repoDir, ".env");
  fs.writeFileSync(bigFile, "secret big payload\n".repeat(2500), "utf8");
  fs.writeFileSync(nestedBigFile, "nested secret big payload\n".repeat(2500), "utf8");
  fs.writeFileSync(envFile, "API_KEY=super_secret_token\n", "utf8");
  fs.writeFileSync(nestedEnvFile, "NESTED_SECRET=super_secret_token\n", "utf8");

  const mustDenyBigCommands = [
    // Scriptblocks & Bash command groups hiding un-paged big file dumps
    '& { Write-Host "ok"; Get-Content big.log }',
    'Get-ChildItem | ForEach-Object { Write-Host $_.Name; Get-Content big.log }',
    "{ echo hi; cat big.log; }",
    // Unbounded loop dump / unassigned PSCustomObject dumping file content to stdout
    "Get-ChildItem | ForEach-Object { Get-Content $_.FullName }",
    "Get-ChildItem | ForEach-Object { [PSCustomObject]@{ Content = (Get-Content $_.FullName -Raw) } }",
    // Hashtables hiding real dumps on RHS (including deep nesting)
    "$h = @{ Data = Get-Content big.log }",
    "$h = @{ Data = (Get-Content big.log) }",
    'powershell -Command "ForEach-Object { @{ a = (Get-Content big.log) } }"',
    // Unbalanced or non-block brace/paren adversarial inputs
    "echo { ; cat big.log",
    "echo ( ; cat big.log",
    "echo x{ ; cat big.log ; echo }",
    "echo @{ ; cat big.log ; echo }",
    "echo @{ a = 1 ; cat = big.log }",
    // GNU cat short flags (-ev / -eA) must NOT skip target files
    "cat -ev big.log",
    "cat -eA big.log",
    "cat -ea -n big.log",
    // Colon -Path: / -LiteralPath: syntax must still extract target files
    "Get-Content -Path:big.log",
    'Get-Content -LiteralPath:"big.log"',
    // Non-numeric / negative -TotalCount on big file and unbounded $env: path stay denied
    "Get-Content big.log -TotalCount $limit",
    "Get-Content big.log -TotalCount -1",
    'Get-Content "repo\\big.log" -ErrorAction SilentlyContinue',
    'Get-Content "$env:USERPROFILE\\big.log"'
  ];

  for (const cmd of mustDenyBigCommands) {
    const res = inspectCommand({ commandLine: cmd, cwd, sessionId: "issue15-sec-big" });
    assert.equal(res.shouldDeny, true, `Expected large/unbounded command to be DENIED: ${cmd}`);
  }

  const mustDenySensitiveCommands = [
    '& { Write-Host "ok"; Get-Content .env }',
    "{ echo hi; cat .env; }",
    "$h = @{ s = (Get-Content .env) }",
    "$h = @{ s = Get-Content .env }",
    "echo @{ ; cat .env ; echo }",
    "echo @{ a = 1 ; cat = .env }",
    "echo x{ ; cat .env ; echo }",
    "echo { ; cat .env",
    "cat -ev .env",
    "cat -eA .env",
    "Get-Content -Path:.env",
    "Get-Content -LiteralPath:.env -ErrorAction SilentlyContinue",
    "Get-Content .env -ErrorAction SilentlyContinue -TotalCount 5",
    'Get-Content "repo\\.env" -ErrorAction SilentlyContinue',
    'gc "repo\\.env" -TotalCount 5',
    'Get-Content "$dir\\.env" | Select-String "API_KEY"',
    "Get-ChildItem | ForEach-Object { Get-Content .env } | Select-Object -First 5"
  ];

  for (const cmd of mustDenySensitiveCommands) {
    const res = inspectCommand({
      commandLine: cmd,
      cwd,
      sessionId: "issue15-sec-env",
      sensitiveGuardMode: "deny"
    });
    assert.equal(res.shouldDeny, true, `Expected sensitive command to be DENIED under sensitiveGuardMode=deny: ${cmd}`);
    assert.match(res.reason || "", /sensitive-file|agy-dart protection/i);
  }
});
