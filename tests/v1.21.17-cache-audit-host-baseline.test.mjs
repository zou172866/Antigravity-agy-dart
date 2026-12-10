import test from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { spawnSync } from "node:child_process";
import { fileURLToPath } from "node:url";
import {
  auditEnvironmentCache,
  auditSkillsOnly,
  formatCacheAuditMarkdown,
  formatSkillsAuditMarkdown
} from "../scripts/cache-audit.mjs";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const ROOT = path.resolve(__dirname, "..");
const AUDIT_SCRIPT = path.join(ROOT, "scripts", "cache-audit.mjs");

function makeFakeHome(prefix = "agy-dart-host-baseline-") {
  const homeDir = fs.mkdtempSync(path.join(os.tmpdir(), prefix));
  const configDir = path.join(homeDir, ".gemini", "config");
  const workspaceDir = path.join(homeDir, "workspace");
  fs.mkdirSync(configDir, { recursive: true });
  fs.mkdirSync(workspaceDir, { recursive: true });
  return {
    homeDir,
    geminiDir: path.join(homeDir, ".gemini"),
    configDir,
    workspaceDir,
    cleanup() {
      fs.rmSync(homeDir, { recursive: true, force: true, maxRetries: 5, retryDelay: 50 });
    }
  };
}

function writeSkill(rootDir, skillDirName, content, auxFiles = {}) {
  const dir = path.join(rootDir, skillDirName);
  fs.mkdirSync(dir, { recursive: true });
  fs.writeFileSync(path.join(dir, "SKILL.md"), content, "utf8");
  for (const [rel, body] of Object.entries(auxFiles)) {
    const dest = path.join(dir, rel);
    fs.mkdirSync(path.dirname(dest), { recursive: true });
    fs.writeFileSync(dest, body, "utf8");
  }
  return dir;
}

test("1. cache-audit discovers ~/.agents/skills/ as global-agents, deduplicates symlinks, respects --workspace-only and non-.gemini isolation", async () => {
  const env = makeFakeHome("agy-agents-skills-");
  try {
    const globalCfgSkills = path.join(env.configDir, "skills");
    const globalAgentsSkills = path.join(env.homeDir, ".agents", "skills");
    const wsSkills = path.join(env.workspaceDir, ".agents", "skills");

    writeSkill(
      globalCfgSkills,
      "cfg-skill",
      "---\nname: cfg-skill\ndescription: Standard global config skill.\n---\n\n# Body\n"
    );
    const agentSkillDir = writeSkill(
      globalAgentsSkills,
      "agents-oversized",
      `---\nname: agents-oversized\ndescription: ${"面向全局用户代理目录的冗长技能描述用于触发超限检测".repeat(16)}\n---\n\n# Body\n`
    );
    writeSkill(
      globalAgentsSkills,
      "agents-clean",
      "---\nname: agents-clean\ndescription: Concise ~/.agents skill.\n---\n\n# Body\n",
      { "references/guide.md": "# Guide\nOn-demand reference.\n" }
    );
    writeSkill(
      wsSkills,
      "ws-skill",
      "---\nname: ws-skill\ndescription: Workspace skill.\n---\n\n# Body\n"
    );

    // Optional symlink/junction dedup check: pointing ~/.gemini/config/skills/dup-link -> ~/.agents/skills/agents-oversized
    let linked = false;
    try {
      fs.symlinkSync(
        agentSkillDir,
        path.join(globalCfgSkills, "dup-link"),
        process.platform === "win32" ? "junction" : "dir"
      );
      linked = true;
    } catch {}

    const full = await auditEnvironmentCache({
      workspace: env.workspaceDir,
      configDir: env.configDir,
      live: false
    });
    const skillsOnly = auditSkillsOnly({
      workspace: env.workspaceDir,
      configDir: env.configDir
    });

    // Both full and --skills-only find ~/.agents/skills/ without double-counting the symlinked skill
    assert.equal(full.prefix.skillCount, 4, `Expected 4 unique skills (linked=${linked})`);
    assert.equal(skillsOnly.summary.skillCount, 4);

    const agentsItems = full.prefix.items.filter((i) => i.scope === "global-agents");
    // If symlink was scanned first under "global", the canonical path is owned by "global" and only agents-clean remains "global-agents"
    assert.ok(agentsItems.some((i) => i.skillName === "agents-clean"), "agents-clean must carry scope global-agents");
    if (!linked) {
      assert.equal(agentsItems.length, 2);
    }

    const oversizedFindings = full.findings.filter((f) => f.code === "oversized_skill_frontmatter");
    assert.equal(oversizedFindings.length, 1, "Duplicate symlink must not emit duplicate oversized finding");
    assert.equal(oversizedFindings[0].scopeGroup, "global");

    // --workspace-only must skip ~/.agents/skills/ completely
    const wsOnlyFull = await auditEnvironmentCache({
      workspace: env.workspaceDir,
      configDir: env.configDir,
      live: false,
      workspaceOnly: true
    });
    const wsOnlySkills = auditSkillsOnly({
      workspace: env.workspaceDir,
      configDir: env.configDir,
      workspaceOnly: true
    });
    assert.equal(wsOnlyFull.prefix.skillCount, 1);
    assert.equal(wsOnlyFull.prefix.items[0].skillName, "ws-skill");
    assert.equal(wsOnlyFull.findingsByScope.global, 0);
    assert.equal(wsOnlySkills.summary.skillCount, 1);

    // Non-.gemini/config isolation guard: tmp/plain-parent/config must NEVER scan sibling ../.agents/skills/
    const plainParent = path.join(env.homeDir, "plain-parent");
    const plainCfg = path.join(plainParent, "config");
    const plainWs = path.join(plainParent, "ws");
    fs.mkdirSync(plainCfg, { recursive: true });
    fs.mkdirSync(plainWs, { recursive: true });
    const isolated = auditSkillsOnly({ workspace: plainWs, configDir: plainCfg });
    assert.equal(isolated.summary.skillCount, 0, "Non-.gemini configDir must not leak into parent .agents/skills");
  } finally {
    env.cleanup();
  }
});

test("2. hostBaseline audits builtin/skills read-only with 0 findings, 0 score penalty, and strict isolation from controllable budgets", async () => {
  const env = makeFakeHome("agy-host-baseline-ro-");
  try {
    const builtinRoot = path.join(env.geminiDir, "antigravity", "builtin", "skills");

    // Populate builtin skills that would trigger EVERY skill warning if treated as user skills
    writeSkill(builtinRoot, "builtin-no-fm", "# Built-in skill without frontmatter\n");
    writeSkill(
      builtinRoot,
      "builtin-huge-body",
      "---\nname: builtin-huge-body\ndescription: Built-in guide.\n---\n\n" + "Long built-in body line. ".repeat(400),
      { "references/app.md": "# App Ref\nDetailed built-in doc.\n" }
    );
    for (let i = 0; i < 16; i++) {
      writeSkill(
        builtinRoot,
        `builtin-pack-${String(i).padStart(2, "0")}`,
        `---\nname: builtin-pack-${String(i).padStart(2, "0")}\ndescription: ${"Built-in host capability description ".repeat(14)}\n---\n\n# Body\n`
      );
    }

    // One clean controllable user skill in ~/.agents/skills/
    writeSkill(
      path.join(env.homeDir, ".agents", "skills"),
      "my-user-skill",
      "---\nname: my-user-skill\ndescription: Short user skill.\n---\n\n# Body\n"
    );

    const report = await auditEnvironmentCache({
      workspace: env.workspaceDir,
      configDir: env.configDir,
      live: false
    });
    const skillsRep = auditSkillsOnly({
      workspace: env.workspaceDir,
      configDir: env.configDir
    });

    // Zero findings & perfect score despite 18 heavy built-in skills (>2000 tok total)
    assert.equal(report.score, 100);
    assert.equal(report.grade, "A");
    assert.equal(report.findings.length, 0);
    assert.equal(skillsRep.score, 100);
    assert.equal(skillsRep.findings.length, 0);

    // Controllable Turn-0 totals remain strictly user-scoped
    assert.equal(report.prefix.skillCount, 1);
    assert.equal(report.prefix.items[0].scope, "global-agents");
    assert.equal(report.totals.estimatedTurn0Tokens, report.prefix.totalTokens);
    assert.ok(report.totals.estimatedTurn0Tokens < 100);

    // Host baseline metadata & split accounting
    assert.equal(report.hostBaseline.readOnly, true);
    assert.equal(report.hostBaseline.affectsScore, false);
    assert.equal(report.hostBaseline.skipped, false);
    assert.equal(report.hostBaseline.surface, "antigravity");
    assert.equal(report.hostBaseline.skillCount, 18);
    assert.ok(report.hostBaseline.frontmatterTokens > 2000);
    assert.equal(report.hostBaseline.auxFileCount, 1);
    assert.equal(report.totals.hostBuiltinSkillTokens, report.hostBaseline.frontmatterTokens);
    assert.equal(
      report.totals.estimatedCombinedTurn0Tokens,
      report.totals.estimatedTurn0Tokens + report.hostBaseline.frontmatterTokens
    );

    // skills-only mirrors hostBaseline cleanly without inflating summary.skillCount
    assert.equal(skillsRep.summary.skillCount, 1);
    assert.equal(skillsRep.summary.hostBuiltinSkillCount, 18);
    assert.equal(skillsRep.summary.hostBuiltinFrontmatterTokens, report.hostBaseline.frontmatterTokens);
    assert.equal(skillsRep.hostBaseline.skillCount, 18);

    // Markdown rendering includes read-only Host Built-in Baseline, rollup (+3 more), and closed-source caveat
    const fullMd = formatCacheAuditMarkdown(report);
    assert.ok(fullMd.includes("Host Built-in Baseline (Read-Only · 0 Penalty)"));
    assert.ok(fullMd.includes("### 1.1 Host Built-in Baseline (Read-Only · 0 Penalty)"));
    assert.ok(fullMd.includes("<featured_plugins>"));
    assert.ok(fullMd.includes("+3 more"));
    assert.ok(fullMd.includes("HOST BASELINE"));

    const skillsMd = formatSkillsAuditMarkdown(skillsRep);
    assert.ok(skillsMd.includes("Host Built-in Baseline (Read-Only · 0 Penalty)"));
    assert.ok(skillsMd.includes("### 1.1 Host Built-in Baseline (Read-Only · 0 Penalty)"));
    assert.ok(skillsMd.includes("+3 more"));
  } finally {
    env.cleanup();
  }
});

test("3. hostBaseline picks a single surface without double-counting, falls back to antigravity-ide, and skips under --workspace-only", async () => {
  const env = makeFakeHome("agy-host-surfaces-");
  try {
    const ideBuiltin = path.join(env.geminiDir, "antigravity-ide", "builtin", "skills");
    writeSkill(
      ideBuiltin,
      "ide-only-skill",
      "---\nname: ide-only-skill\ndescription: IDE built-in skill.\n---\n\n# IDE\n"
    );

    // 1. Only antigravity-ide has skills -> falls back cleanly
    const ideOnly = await auditEnvironmentCache({
      workspace: env.workspaceDir,
      configDir: env.configDir,
      live: false
    });
    assert.equal(ideOnly.hostBaseline.surface, "antigravity-ide");
    assert.equal(ideOnly.hostBaseline.skillCount, 1);

    // 2. Add antigravity/builtin/skills -> prefers antigravity and does NOT sum IDE skills
    const desktopBuiltin = path.join(env.geminiDir, "antigravity", "builtin", "skills");
    writeSkill(
      desktopBuiltin,
      "desktop-skill-a",
      "---\nname: desktop-skill-a\ndescription: Desktop built-in skill A.\n---\n\n# A\n"
    );
    writeSkill(
      desktopBuiltin,
      "desktop-skill-b",
      "---\nname: desktop-skill-b\ndescription: Desktop built-in skill B.\n---\n\n# B\n"
    );
    const bothSurfaces = await auditEnvironmentCache({
      workspace: env.workspaceDir,
      configDir: env.configDir,
      live: false
    });
    assert.equal(bothSurfaces.hostBaseline.surface, "antigravity");
    assert.equal(bothSurfaces.hostBaseline.skillCount, 2, "Must not double-count across multiple host surfaces");

    // 3. --workspace-only skips host baseline completely
    const wsOnly = await auditEnvironmentCache({
      workspace: env.workspaceDir,
      configDir: env.configDir,
      live: false,
      workspaceOnly: true
    });
    assert.equal(wsOnly.hostBaseline.skipped, true);
    assert.equal(wsOnly.hostBaseline.skippedReason, "workspace_only");
    assert.equal(wsOnly.hostBaseline.skillCount, 0);
    assert.equal(wsOnly.totals.hostBuiltinSkillTokens, 0);
    const wsOnlyMd = formatCacheAuditMarkdown(wsOnly);
    assert.equal(wsOnlyMd.includes("### 1.1 Host Built-in Baseline"), false);
  } finally {
    env.cleanup();
  }
});

test("4. CLI JSON/Markdown output & synthetic legacy report compatibility without hostBaseline", () => {
  const env = makeFakeHome("agy-host-cli-");
  try {
    writeSkill(
      path.join(env.homeDir, ".agents", "skills"),
      "cli-agents-skill",
      "---\nname: cli-agents-skill\ndescription: Global agents skill for CLI test.\n---\n\n# Body\n"
    );
    writeSkill(
      path.join(env.geminiDir, "antigravity", "builtin", "skills"),
      "cli-builtin-skill",
      "---\nname: cli-builtin-skill\ndescription: Built-in skill for CLI test.\n---\n\n# Body\n"
    );

    const runFull = spawnSync(
      process.execPath,
      [AUDIT_SCRIPT, "--workspace", env.workspaceDir, "--config-dir", env.configDir, "--no-live", "--json"],
      { encoding: "utf8", timeout: 15000 }
    );
    assert.equal(runFull.status, 0, runFull.stderr);
    assert.equal(runFull.stderr, "", "CLI JSON stdout path must produce 0-byte stderr");
    const parsedFull = JSON.parse(runFull.stdout);
    assert.equal(parsedFull.prefix.skillCount, 1);
    assert.equal(parsedFull.prefix.items[0].scope, "global-agents");
    assert.equal(parsedFull.hostBaseline.skillCount, 1);
    assert.equal(parsedFull.score, 100);

    const runSkills = spawnSync(
      process.execPath,
      [AUDIT_SCRIPT, "--workspace", env.workspaceDir, "--config-dir", env.configDir, "--skills-only", "--json"],
      { encoding: "utf8", timeout: 15000 }
    );
    assert.equal(runSkills.status, 0, runSkills.stderr);
    assert.equal(runSkills.stderr, "", "CLI --skills-only must produce 0-byte stderr");
    const parsedSkills = JSON.parse(runSkills.stdout);
    assert.equal(parsedSkills.summary.skillCount, 1);
    assert.equal(parsedSkills.summary.hostBuiltinSkillCount, 1);
    assert.equal(parsedSkills.hostBaseline.readOnly, true);

    // Synthetic partial report without hostBaseline must render cleanly in formatSkillsAuditMarkdown
    const syntheticSkillsMd = formatSkillsAuditMarkdown({
      score: 100,
      grade: "A",
      scoreBreakdown: { criticalCount: 0, warnCount: 0, infoCount: 0 },
      options: { workspace: env.workspaceDir, configDir: env.configDir, skillsOnly: true },
      thresholds: {
        singleSkillFrontmatterWarnTokens: 250,
        singleSkillBodyWarnTokens: 3000,
        totalSkillsFrontmatterWarnTokens: 2000
      },
      summary: {
        skillCount: 0,
        progressiveSkillCount: 0,
        missingFrontmatterCount: 0,
        legacySkillCount: 0,
        totalFrontmatterBytes: 0,
        totalFrontmatterTokens: 0,
        totalBodyBytes: 0,
        totalBodyTokens: 0,
        totalAuxFileCount: 0,
        totalAuxBytes: 0,
        totalAuxTokens: 0
      },
      skills: [],
      findings: []
    });
    assert.ok(syntheticSkillsMd.includes("# Skills Turn-0 Tax & Progressive Disclosure Report"));
    assert.equal(syntheticSkillsMd.includes("Host Built-in Baseline"), false);
  } finally {
    env.cleanup();
  }
});
