#!/usr/bin/env node
/**
 * agy-dart Prompt & Harness Ablation Auditor (`agy-dart audit harness` / `npm run harness:audit`).
 *
 * Strictly read-only, zero-dependency, 0-LLM static scanner that inspects workspace & user
 * prompt/skill/hook artifacts (`AGENTS.md`, `CLAUDE.md`, `GEMINI.md`, `rules/*.md`,
 * `skills/STAR/SKILL.md`, and `hooks.json` scripts) for outdated weak-model scaffolding patterns:
 *   1. `booster_word_density`            — generic emphatic slogans (IMPORTANT/MUST/严禁) outside hard contracts
 *   2. `ungrounded_verification_ritual`  — vague "double-check / 再检查一遍" rituals lacking a machine command
 *   3. `forced_subagent_handoff`         — unconditional specialist delegation or per-tool-call reviewer loops
 *   4. `over_prescriptive_micro_steps`   — long micromanaged step recipes better framed as Goal + Effort + Verify
 *   5. `bloat_slim_candidate`            — oversized always-on rules or unsplit Skills suited for ablation
 *   6. `conflicting_directives_hint`     — opposing directive pairs inside the same file or Turn-0 rule scope
 *
 * Security & correctness invariants:
 *   - Strictly read-only (never writes files or mutates `~/.gemini/` or `~/.agy-dart/`).
 *   - Linear-time regexes only (zero ReDoS risk); fenced code blocks stripped before prose scans.
 *   - Hard-contract exemption guard prevents flagging security/secret/schema/billing/font boundaries.
 *   - Every emitted snippet passes `redactSecrets(..., { force: true })`.
 *   - Compact Markdown output strictly obeys `--max-bytes` UTF-8 budget (default 6144 B).
 */
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { redactSecrets } from "../context/lib/security.js";
import { stableSortObject, truncateUtf8Safe } from "../context/lib/stable-json.js";
import { estimateTokens } from "./prefix-budget.mjs";

const DEFAULT_MAX_MD_BYTES = 6144;
const MIN_MAX_MD_BYTES = 1024;
const MAX_MAX_MD_BYTES = 32768;
const MAX_DOC_READ_BYTES = 512 * 1024;
const MAX_HOOK_READ_BYTES = 256 * 1024;
const MAX_HOOK_FILES = 16;

export const GOLDILOCKS_CAVEAT =
  "Model-tier Goldilocks note: stripping process scaffolding typically saves 10%-55% tokens on frontier reasoning models, " +
  "whereas mid/budget models still gain accuracy from structured guardrails. Never remove security, schema, or machine-verified completion checks without evals.";

const SEVERITY_RANK = Object.freeze({
  high: 3,
  warn: 2,
  info: 1
});

// Hard-contract guard: lines enforcing security, privacy, schema, destructive limits, billing/quota, or read-only isolation
// are legitimate boundaries and MUST NOT be penalized as generic weak-model booster slogans.
const HARD_CONTRACT_LINE_RE =
  /(?:secret|(?:api|auth|access|refresh|session|bearer|oauth|github|pat|secret)[_-]?token|\bjwt\b|\bbearer\b|password|credential|api[_-]?key|private[_-]?key|ssrf|xss|csrf|redos|injection|symlink|sandbox|read[- ]?only|destructive|rm\s+-rf|--force|--no-verify|schema|ndjson|utf-?8|maxbytes|prefix:budget|quota|4x|4×|paid|free\s*tier|license|font-family|source han sans|redact|privacy|pii|whitelist|allowlist|permissions\.deny|密钥|密码|凭据|敏感|脱敏|隐私|安全|越权|沙盒|只读|破坏性|强推|强制推送|删库|格式|字体|配额|付费|免费|截断|防回归|断言|契约|合同|红线|禁区)/i;

// 1. Generic emphatic booster slogans (non-contract prose)
const EN_BOOSTER_CAPS_RE = /\b(?:IMPORTANT|CRITICAL|MUST|NEVER|ALWAYS|MANDATORY|STRICTLY)\b/g;
const EN_BOOSTER_PHRASE_RE =
  /\b(?:be extra careful|extremely careful|under no circumstances|at all costs|you must always|pay very close attention)\b/gi;
const ZH_BOOSTER_RE = /(?:格外小心|千万不要|务必注意|极其重要|最高优先级|绝对禁止|一律禁止|严禁|绝不|必须严格|务必严格)/g;

// 2. Ritualistic verification phrases (ungrounded when no concrete command/tool is nearby)
const RITUAL_CHECK_RE =
  /(?:\b(?:double[- ]check|re-?check|verify your work|review your work|check (?:it |everything )?again|verify everything|sanity[- ]check|self[- ]review)\b|再检查一遍|重新检查一遍|仔细核对一遍|做完(?:再|后)?(?:检查|核对|自查)|完成后(?:再|请)?(?:检查|核对)一遍|反复确认|最后再检查)/i;

const RITUAL_NEGATION_PREFIX_RE =
  /(?:\b(?:do\s+not|don't|never|no\s+need\s+to|skip|avoid|without|stop)\s+|(?:不要|不用|无需|不必|勿|别|免|避免|跳过)\s*)$/i;

const GROUNDED_VERIFIER_RE =
  /(?:`[^`]{2,80}`|\b(?:npm\s+(?:test|run)|pytest|cargo\s+test|go\s+test|vitest|jest|mocha|tsc|eslint|ruff|mypy|flake8|node\s+--test|git\s+(?:diff|status)|run_checks|apply_edits|--verify|--check|exit\s*code|0\s+console\s+errors?|unit\s+tests?|benchmark)\b|单测|测试命令|验证命令|门禁|实跑)/i;

// 3. Forced specialist hand-off & per-tool-call reviewer anti-patterns
const PER_STEP_REVIEWER_RE =
  /(?:\b(?:review|audit|verify|check|approve)\s+every\s+(?:tool\s*call|step|action|edit|command)\b|每(?:次|个)(?:工具调用|步骤|操作|改动)[^\n]{0,12}(?:审查|评审|复核|专员|校验))/i;

const FORCED_DELEGATION_RE =
  /(?:\b(?:always|must|mandatory)\s+(?:delegate|hand\s*off|dispatch|route|spawn)\b[^\n]{0,40}\b(?:sub-?agent|specialist|reviewer|researcher|agent)\b|(?:每次|必须|强制|一律)(?:派发|委派|交给|调用)[^\n]{0,16}(?:子代理|子智能体|专员|审查员|subagent))/i;

const THRESHOLD_OR_OPT_OUT_RE =
  /(?:\b(?:optional|when\s+stuck|if\s+stuck|only\s+when|only\s+if|threshold|opt-?in|on\s+demand|repeated\s+fail|escalat|fallback)\b|仅当|仅在|可选|按需|卡壳|连败|震荡|阈值|门限|非强制|默认关闭)/i;

const ANTI_RECHECK_GUARD_RE =
  /(?:\b(?:do\s+not\s+re-?(?:read|check|verify)|avoid\s+duplicate|skip\s+duplicate|trust\s+verified)\b|不再重复|不重复(?:查|读|复查)|勿复查|免重查)/i;

const HOOK_IMPERATIVE_SUBAGENT_RE =
  /(?:\bcall\s+invoke_subagent\b|\bspawn\s+(?:a\s+)?(?:specialist|reviewer|sub-?agent)\b|\bmust\s+delegate\s+to\b)/i;

// 4. Over-prescriptive micro-steps (consecutive numbered items or long inline arrow pipelines)
const NUMBERED_STEP_RE = /^\s*(?:(?:\d{1,2})[.)]\s+|(?:step\s+\d{1,2})\b|第[一二三四五六七八九十\d]{1,2}步)/i;
const EXPLICIT_STEP_RE = /^\s*(?:(?:step\s+\d{1,2})\b|第[一二三四五六七八九十\d]{1,2}步)/i;
const NON_PROCEDURAL_HEADING_RE =
  /(?:\b(?:invariants?|constraints?|red\s*lines?|boundaries|checklist|guardrails?|non-?goals?)\b|不变量|硬约束|红线|禁区|清单|边界|护栏|非目标)/i;
const ARROW_CHAIN_SPLIT_RE = /\s*(?:→|->)\s*/g;

// 5. Conflicting directive pairs (only flagged when neither line is framed as a conditional scope split)
const CONDITIONAL_SPLIT_RE =
  /(?:\b(?:when|unless|except|if|only\s+when|otherwise|whereas|for\s+small|for\s+large)\b|仅当|仅在|否则|才|除非|小改|多文件|复杂)/i;

const CONFLICT_PAIRS = Object.freeze([
  {
    id: "comments_policy",
    label: "code comments policy",
    poleA: /(?:\b(?:never|do\s+not|don't|avoid)\s+(?:add|write|leave)\s+(?:code\s+)?comments?\b|(?:不要|禁止|严禁|默认不)(?:写|添加)注释)/i,
    poleB: /(?:\b(?:always\s+(?:add|write)|comment\s+every|detailed\s+comments?|thorough\s+docstrings?)\b|(?:详细注释|务必(?:写|添加)详细注释|每个函数都要(?:写|加)注释))/i
  },
  {
    id: "verbosity_policy",
    label: "response verbosity policy",
    poleA: /(?:\b(?:ultra[- ]?concise|1[-–~]3\s+sentences?\s+only|one[- ]?line\s+only|keep\s+every\s+reply\s+under)\b|(?:一律极简|严格控制在\s*1[～~-]3\s*句|每轮只(?:写|答)一句))/i,
    poleB: /(?:\b(?:explain\s+everything\s+in\s+(?:full\s+)?detail|exhaustive\s+explanation|as\s+detailed\s+as\s+possible)\b|(?:越详细越好|全部详尽展开|事无巨细))/i
  },
  {
    id: "autonomy_policy",
    label: "confirmation autonomy policy",
    poleA: /(?:\b(?:ask\s+(?:for\s+)?(?:confirmation|permission)\s+before\s+every\s+(?:action|edit|step)|always\s+confirm\s+before\s+any\s+change)\b|(?:每(?:一步|次修改)都(?:必须|要)先询问|任何改动前都先确认))/i,
    poleB: /(?:\b(?:never\s+ask\s+(?:for\s+)?confirmation|proceed\s+autonomously\s+without\s+asking|do\s+not\s+ask\s+the\s+user)\b|(?:不要询问直接执行|全程无需确认直接改|禁问用户直接做))/i
  }
]);

function compareAscii(a, b) {
  return a < b ? -1 : a > b ? 1 : 0;
}

function getHomeDir() {
  return process.env.HOME || process.env.USERPROFILE || os.homedir();
}

function canonicalKey(filePath) {
  let resolved;
  try {
    resolved = fs.realpathSync(filePath);
  } catch {
    resolved = path.resolve(filePath);
  }
  return process.platform === "win32" ? resolved.toLowerCase() : resolved;
}

function isFile(p) {
  try {
    return fs.statSync(p).isFile();
  } catch {
    return false;
  }
}

function isDir(p) {
  try {
    return fs.statSync(p).isDirectory();
  } catch {
    return false;
  }
}

function isPathInsideDir(candidatePath, rootDir) {
  if (!candidatePath || !rootDir) return false;
  try {
    const realCand = fs.realpathSync(candidatePath);
    const realRoot = fs.realpathSync(rootDir);
    const nc = process.platform === "win32" ? realCand.toLowerCase() : realCand;
    const nr = process.platform === "win32" ? realRoot.toLowerCase() : realRoot;
    const rel = path.relative(nr, nc);
    return (
      rel === "" ||
      (rel !== ".." && !rel.startsWith(`..${path.sep}`) && !rel.startsWith("../") && !path.isAbsolute(rel))
    );
  } catch {
    return false;
  }
}

function toDisplayPath(absPath, workspaceDir, configDir) {
  const normAbs = path.resolve(absPath);
  const normWs = workspaceDir ? path.resolve(workspaceDir) : "";
  if (normWs) {
    const rel = path.relative(normWs, normAbs);
    if (rel && !rel.startsWith("..") && !path.isAbsolute(rel)) {
      return rel.replace(/\\/g, "/");
    }
  }
  const normCfg = configDir ? path.resolve(configDir) : "";
  if (normCfg) {
    const relCfg = path.relative(normCfg, normAbs);
    if (relCfg && !relCfg.startsWith("..") && !path.isAbsolute(relCfg)) {
      return `~/.gemini/config/${relCfg.replace(/\\/g, "/")}`;
    }
  }
  const home = getHomeDir();
  if (home) {
    const relHome = path.relative(path.resolve(home), normAbs);
    if (relHome && !relHome.startsWith("..") && !path.isAbsolute(relHome)) {
      return `~/${relHome.replace(/\\/g, "/")}`;
    }
  }
  return normAbs.replace(/\\/g, "/");
}

function safeReadText(filePath, maxBytes) {
  try {
    const st = fs.statSync(filePath);
    if (!st.isFile() || st.size > maxBytes) return null;
    const buf = fs.readFileSync(filePath);
    // Skip binary files (NUL byte in first 4 KB)
    const probeLen = Math.min(buf.length, 4096);
    for (let i = 0; i < probeLen; i++) {
      if (buf[i] === 0) return null;
    }
    return buf.toString("utf8");
  } catch {
    return null;
  }
}

function safeReadJson(filePath) {
  try {
    const raw = fs.readFileSync(filePath, "utf8").replace(/^\uFEFF/, "");
    return JSON.parse(raw);
  } catch {
    return null;
  }
}

function redactSnippet(line, maxBytes = 120) {
  const flat = String(line || "")
    .replace(/[\r\n\t]+/g, " ")
    .replace(/\s+/g, " ")
    .trim();
  const redacted = redactSecrets(flat, { force: true }).text;
  return truncateUtf8Safe(redacted, maxBytes);
}

/**
 * Strip fenced code blocks while preserving 1-based line alignment.
 */
export function stripFencedCodePreserveLines(markdown) {
  const rawLines = String(markdown || "").split(/\r?\n/);
  const out = [];
  let inFence = false;
  let fenceChar = "";
  let fenceLen = 0;

  for (const line of rawLines) {
    if (!inFence) {
      const openMatch = line.match(/^\s*(`{3,}|~{3,})(.*)$/);
      if (openMatch) {
        const ch = openMatch[1][0];
        const info = openMatch[2] || "";
        // Per CommonMark, a backtick fence info string cannot contain backticks (otherwise it's inline code like ```foo```).
        if (ch !== "`" || !info.includes("`")) {
          inFence = true;
          fenceChar = ch;
          fenceLen = openMatch[1].length;
          out.push("");
          continue;
        }
      }
      out.push(line);
      continue;
    }

    const closeMatch = line.match(/^\s*(`{3,}|~{3,})\s*$/);
    if (closeMatch && closeMatch[1][0] === fenceChar && closeMatch[1].length >= fenceLen) {
      inFence = false;
      fenceChar = "";
      fenceLen = 0;
      out.push("");
      continue;
    }
    out.push("");
  }
  return out;
}

function splitMarkdownFrontmatter(text) {
  const normalized = String(text || "").replace(/^\uFEFF/, "");
  if (!normalized.startsWith("---\n") && !normalized.startsWith("---\r\n")) {
    return { frontmatter: "", body: normalized, bodyStartLine: 1 };
  }
  const lines = normalized.split(/\r?\n/);
  for (let i = 1; i < lines.length; i++) {
    if (/^---\s*$/.test(lines[i])) {
      return {
        frontmatter: lines.slice(1, i).join("\n"),
        body: lines.slice(i + 1).join("\n"),
        bodyStartLine: i + 2
      };
    }
  }
  return { frontmatter: "", body: normalized, bodyStartLine: 1 };
}

function listMarkdownInDir(dirPath, maxFiles = 20) {
  if (!isDir(dirPath)) return [];
  const results = [];
  let entries;
  try {
    entries = fs.readdirSync(dirPath, { withFileTypes: true });
  } catch {
    return [];
  }
  entries.sort((a, b) => compareAscii(a.name, b.name));
  for (const ent of entries) {
    if (results.length >= maxFiles) break;
    if (ent.isFile() && /\.md$/i.test(ent.name)) {
      results.push(path.join(dirPath, ent.name));
    }
  }
  return results;
}

function listSkillMarkdowns(skillsRoot, maxSkills = 40) {
  if (!isDir(skillsRoot)) return [];
  const results = [];
  let entries;
  try {
    entries = fs.readdirSync(skillsRoot, { withFileTypes: true });
  } catch {
    return [];
  }
  entries.sort((a, b) => compareAscii(a.name, b.name));
  for (const ent of entries) {
    if (results.length >= maxSkills) break;
    if (!ent.isDirectory() || ent.name.startsWith(".")) continue;
    const skillDir = path.join(skillsRoot, ent.name);
    for (const candidate of ["SKILL.md", "skill.md"]) {
      const full = path.join(skillDir, candidate);
      if (isFile(full)) {
        const hasRefs = isDir(path.join(skillDir, "references")) || isDir(path.join(skillDir, "examples"));
        results.push({ skillName: ent.name, filePath: full, hasReferences: hasRefs });
        break;
      }
    }
  }
  return results;
}

function extractHookScriptsFromHooksJson(hooksJsonPath, baseDir) {
  const data = safeReadJson(hooksJsonPath);
  if (!data || typeof data !== "object") return [];
  const scripts = [];
  const seen = new Set();

  const visit = (node) => {
    if (!node) return;
    if (Array.isArray(node)) {
      for (const item of node) visit(item);
      return;
    }
    if (typeof node !== "object") return;
    if (typeof node.command === "string") {
      const cmd = node.command.replace(/\$\{CLAUDE_PLUGIN_ROOT\}|\$CLAUDE_PLUGIN_ROOT|\$\{AGY_PLUGIN_ROOT\}/g, () => baseDir);
      const matches = cmd.match(/(?:"[^"]+\.(?:mjs|js|cjs)"|'[^']+\.(?:mjs|js|cjs)'|[^\s"']+\.(?:mjs|js|cjs))/gi) || [];
      for (const raw of matches) {
        const cleaned = raw.replace(/^["']|["']$/g, "");
        const resolved = path.isAbsolute(cleaned) ? cleaned : path.resolve(baseDir, cleaned);
        if (isFile(resolved) && isPathInsideDir(resolved, baseDir)) {
          const k = canonicalKey(resolved);
          if (!seen.has(k)) {
            seen.add(k);
            scripts.push(resolved);
          }
        }
      }
    }
    for (const val of Object.values(node)) {
      if (val && typeof val === "object") visit(val);
    }
  };
  visit(data);
  return scripts;
}

function discoverActivePlugins(configDir) {
  const pluginsDir = path.join(configDir, "plugins");
  if (!isDir(pluginsDir)) return [];
  const cfg = safeReadJson(path.join(configDir, "config.json")) || {};
  const disabledSet = new Set(
    Array.isArray(cfg.disabledPlugins)
      ? cfg.disabledPlugins.map((x) => String(x || "").trim().toLowerCase())
      : []
  );
  const plugins = [];
  let entries;
  try {
    entries = fs.readdirSync(pluginsDir, { withFileTypes: true });
  } catch {
    return [];
  }
  entries.sort((a, b) => compareAscii(a.name, b.name));
  for (const ent of entries) {
    if (!ent.isDirectory() || ent.name.startsWith(".")) continue;
    if (disabledSet.has(ent.name.toLowerCase())) continue;
    const root = path.join(pluginsDir, ent.name);
    if (isFile(path.join(root, "plugin.json")) || isDir(path.join(root, "rules")) || isDir(path.join(root, "skills"))) {
      plugins.push({ name: ent.name, root });
    }
  }
  return plugins;
}

function discoverArtifacts({ workspaceDir, configDir, workspaceOnly }) {
  const artifacts = [];
  const seen = new Set();

  const addArtifact = ({ kind, scope, filePath, skillName = "", hasReferences = false, pluginName = "", rootGuard = "" }) => {
    if (!isFile(filePath)) return;
    if (rootGuard && !isPathInsideDir(filePath, rootGuard)) return;
    const key = canonicalKey(filePath);
    if (seen.has(key)) return;
    seen.add(key);
    artifacts.push({
      kind,
      scope,
      filePath: path.resolve(filePath),
      displayPath: toDisplayPath(filePath, workspaceDir, configDir),
      skillName,
      hasReferences,
      pluginName
    });
  };

  // 1. Workspace always-on rules
  if (workspaceDir && isDir(workspaceDir)) {
    for (const rel of ["AGENTS.md", "CLAUDE.md", "GEMINI.md", ".cursorrules", path.join(".gemini", "GEMINI.md")]) {
      addArtifact({ kind: "rule", scope: "workspace", filePath: path.join(workspaceDir, rel), rootGuard: workspaceDir });
    }
    for (const rulesDir of [path.join(workspaceDir, ".gemini", "rules"), path.join(workspaceDir, ".agents", "rules")]) {
      for (const f of listMarkdownInDir(rulesDir)) {
        addArtifact({ kind: "rule", scope: "workspace", filePath: f, rootGuard: workspaceDir });
      }
    }
    // Plugin repo workspace: include rules/*.md when plugin.json exists
    if (isFile(path.join(workspaceDir, "plugin.json"))) {
      for (const f of listMarkdownInDir(path.join(workspaceDir, "rules"))) {
        addArtifact({ kind: "rule", scope: "workspace", filePath: f, rootGuard: workspaceDir });
      }
    }

    // Workspace skills
    for (const skillsRoot of [
      path.join(workspaceDir, ".agents", "skills"),
      path.join(workspaceDir, ".gemini", "skills"),
      path.join(workspaceDir, ".agent", "skills"),
      path.join(workspaceDir, "skills")
    ]) {
      for (const s of listSkillMarkdowns(skillsRoot)) {
        addArtifact({
          kind: "skill",
          scope: "workspace",
          filePath: s.filePath,
          skillName: s.skillName,
          hasReferences: s.hasReferences,
          rootGuard: workspaceDir
        });
      }
    }

    // Workspace hooks
    const wsHooksJson = path.join(workspaceDir, "hooks.json");
    if (isFile(wsHooksJson)) {
      for (const scriptPath of extractHookScriptsFromHooksJson(wsHooksJson, workspaceDir)) {
        if (artifacts.filter((a) => a.kind === "hook").length >= MAX_HOOK_FILES) break;
        addArtifact({ kind: "hook", scope: "workspace", filePath: scriptPath, rootGuard: workspaceDir });
      }
      const hooksDir = path.join(workspaceDir, "hooks");
      for (const candidateDir of [hooksDir, path.join(hooksDir, "lib")]) {
        if (!isDir(candidateDir)) continue;
        try {
          const hookEntries = fs.readdirSync(candidateDir, { withFileTypes: true }).sort((a, b) => compareAscii(a.name, b.name));
          for (const ent of hookEntries) {
            if (artifacts.filter((a) => a.kind === "hook").length >= MAX_HOOK_FILES) break;
            if (ent.isFile() && /\.(?:mjs|js|cjs)$/i.test(ent.name)) {
              addArtifact({ kind: "hook", scope: "workspace", filePath: path.join(candidateDir, ent.name), rootGuard: workspaceDir });
            }
          }
        } catch {}
      }
    }
  }

  // 2. User-global config & installed plugins (skipped in --workspace-only mode)
  if (!workspaceOnly && configDir && isDir(configDir)) {
    for (const rel of ["GEMINI.md", "AGENTS.md", "CLAUDE.md"]) {
      addArtifact({ kind: "rule", scope: "global", filePath: path.join(configDir, rel) });
    }
    for (const f of listMarkdownInDir(path.join(configDir, "rules"))) {
      addArtifact({ kind: "rule", scope: "global", filePath: f });
    }
    for (const s of listSkillMarkdowns(path.join(configDir, "skills"))) {
      addArtifact({ kind: "skill", scope: "global", filePath: s.filePath, skillName: s.skillName, hasReferences: s.hasReferences });
    }
    // Check sibling ~/.agents/skills when configDir is standard ~/.gemini/config
    const home = getHomeDir();
    if (path.basename(configDir).toLowerCase() === "config" && path.basename(path.dirname(configDir)).toLowerCase() === ".gemini") {
      const parentHome = path.dirname(path.dirname(configDir));
      for (const s of listSkillMarkdowns(path.join(parentHome, ".agents", "skills"))) {
        addArtifact({ kind: "skill", scope: "global", filePath: s.filePath, skillName: s.skillName, hasReferences: s.hasReferences });
      }
    } else if (home && path.resolve(configDir) === path.resolve(path.join(home, ".gemini", "config"))) {
      for (const s of listSkillMarkdowns(path.join(home, ".agents", "skills"))) {
        addArtifact({ kind: "skill", scope: "global", filePath: s.filePath, skillName: s.skillName, hasReferences: s.hasReferences });
      }
    }

    for (const plugin of discoverActivePlugins(configDir)) {
      for (const f of listMarkdownInDir(path.join(plugin.root, "rules"))) {
        addArtifact({ kind: "rule", scope: "plugin", filePath: f, pluginName: plugin.name });
      }
      for (const s of listSkillMarkdowns(path.join(plugin.root, "skills"))) {
        addArtifact({
          kind: "skill",
          scope: "plugin",
          filePath: s.filePath,
          skillName: s.skillName,
          hasReferences: s.hasReferences,
          pluginName: plugin.name
        });
      }
      const pHooks = path.join(plugin.root, "hooks.json");
      if (isFile(pHooks)) {
        for (const scriptPath of extractHookScriptsFromHooksJson(pHooks, plugin.root)) {
          if (artifacts.filter((a) => a.kind === "hook").length >= MAX_HOOK_FILES) break;
          addArtifact({ kind: "hook", scope: "plugin", filePath: scriptPath, pluginName: plugin.name });
        }
        const pHooksLib = path.join(plugin.root, "hooks", "lib");
        if (isDir(pHooksLib)) {
          try {
            const libEntries = fs.readdirSync(pHooksLib, { withFileTypes: true }).sort((a, b) => compareAscii(a.name, b.name));
            for (const ent of libEntries) {
              if (artifacts.filter((a) => a.kind === "hook").length >= MAX_HOOK_FILES) break;
              if (ent.isFile() && /\.(?:mjs|js|cjs)$/i.test(ent.name)) {
                addArtifact({ kind: "hook", scope: "plugin", filePath: path.join(pHooksLib, ent.name), pluginName: plugin.name });
              }
            }
          } catch {}
        }
      }
    }
  }

  return artifacts;
}

/**
 * Audit a single Markdown prompt/rule/skill document (pure function, directly unit-testable).
 */
export function auditMarkdownDocument(text, meta = {}) {
  const {
    kind = "rule",
    displayPath = "AGENTS.md",
    scope = "workspace",
    hasReferences = false
  } = meta;

  const { frontmatter, body, bodyStartLine } = splitMarkdownFrontmatter(text);
  const fullTokens = estimateTokens(text);
  const bodyTokens = estimateTokens(body);
  const proseLines = stripFencedCodePreserveLines(body);
  const findings = [];

  // 1. Booster word density (excluding hard-contract lines)
  let nonContractBoosterHits = 0;
  let hardContractExcludedLines = 0;
  const boosterSamples = [];

  // 2. Ungrounded verification rituals
  const ritualSamples = [];

  // 3. Forced specialist hand-off / per-step reviewer
  let perStepHit = null;
  let forcedDelegationHit = null;
  let missingAntiRecheck = false;

  // 4. Over-prescriptive micro-steps
  let currentHeading = "";
  let currentRunLen = 0;
  let currentRunStart = 0;
  let maxNumberedRun = { len: 0, startLine: 0 };
  let longArrowChain = null;

  // 5. Conflict pole trackers
  const conflictHits = new Map(); // pair.id -> { a: {line, excerpt}|null, b: {line, excerpt}|null }

  for (let i = 0; i < proseLines.length; i++) {
    const line = proseLines[i];
    const lineNo = bodyStartLine + i;
    const trimmed = line.trim();

    if (!trimmed) {
      // Allow single blank line between numbered markdown items only when next non-empty is also numbered
      const nextLine = proseLines[i + 1]?.trim() || "";
      if (!NUMBERED_STEP_RE.test(nextLine)) {
        currentRunLen = 0;
      }
      continue;
    }

    const isContract = HARD_CONTRACT_LINE_RE.test(trimmed);

    // 1. Booster words
    const capsMatches = trimmed.match(EN_BOOSTER_CAPS_RE) || [];
    const phraseMatches = trimmed.match(EN_BOOSTER_PHRASE_RE) || [];
    const zhMatches = trimmed.match(ZH_BOOSTER_RE) || [];
    const lineHits = capsMatches.length + phraseMatches.length + zhMatches.length;
    if (lineHits > 0) {
      if (isContract) {
        hardContractExcludedLines += 1;
      } else {
        nonContractBoosterHits += lineHits;
        if (boosterSamples.length < 3) {
          boosterSamples.push({ line: lineNo, excerpt: redactSnippet(trimmed, 100) });
        }
      }
    }

    // 2. Ungrounded verification rituals (ignore negated phrases like "do not re-check" / "无需再检查")
    const ritualMatch = RITUAL_CHECK_RE.exec(trimmed);
    if (ritualMatch) {
      const prefixBefore = trimmed.slice(Math.max(0, ritualMatch.index - 28), ritualMatch.index);
      if (!RITUAL_NEGATION_PREFIX_RE.test(prefixBefore)) {
        const neighborhood = [proseLines[i - 1] || "", trimmed, proseLines[i + 1] || ""].join(" ");
        if (!GROUNDED_VERIFIER_RE.test(neighborhood) && ritualSamples.length < 3) {
          ritualSamples.push({ line: lineNo, excerpt: redactSnippet(trimmed, 100) });
        }
      }
    }

    if (/^#{1,6}\s+/.test(trimmed)) {
      currentHeading = trimmed.replace(/^#{1,6}\s+/, "");
      currentRunLen = 0;
    }

    // 3. Forced delegation / per-step reviewer (respect negation prefixes)
    const perStepMatch = !perStepHit ? PER_STEP_REVIEWER_RE.exec(trimmed) : null;
    if (perStepMatch) {
      const prefixBefore = trimmed.slice(Math.max(0, perStepMatch.index - 28), perStepMatch.index);
      if (!RITUAL_NEGATION_PREFIX_RE.test(prefixBefore)) {
        perStepHit = { line: lineNo, excerpt: redactSnippet(trimmed, 100) };
      }
    }
    const forcedMatch = !forcedDelegationHit ? FORCED_DELEGATION_RE.exec(trimmed) : null;
    if (forcedMatch && !THRESHOLD_OR_OPT_OUT_RE.test(trimmed)) {
      const prefixBefore = trimmed.slice(Math.max(0, forcedMatch.index - 28), forcedMatch.index);
      const neighborhood = [proseLines[i - 1] || "", trimmed, proseLines[i + 1] || ""].join(" ");
      if (!RITUAL_NEGATION_PREFIX_RE.test(prefixBefore) && !THRESHOLD_OR_OPT_OUT_RE.test(neighborhood)) {
        forcedDelegationHit = { line: lineNo, excerpt: redactSnippet(trimmed, 100) };
        missingAntiRecheck = !ANTI_RECHECK_GUARD_RE.test(body);
      }
    }

    // 4. Numbered micro-steps & inline arrow chains (ignore numbered invariant/checklist lists unless explicit Step N)
    const inNonProceduralSection = NON_PROCEDURAL_HEADING_RE.test(currentHeading);
    if (NUMBERED_STEP_RE.test(trimmed) && (!inNonProceduralSection || EXPLICIT_STEP_RE.test(trimmed))) {
      if (currentRunLen === 0) currentRunStart = lineNo;
      currentRunLen += 1;
      if (currentRunLen > maxNumberedRun.len) {
        maxNumberedRun = { len: currentRunLen, startLine: currentRunStart };
      }
    } else if (!/^\s*[-*•]\s+/.test(line)) {
      currentRunLen = 0;
    }

    if (!longArrowChain) {
      for (const clause of trimmed.split(/[;；。!?]/)) {
        const arrowMatches = clause.match(ARROW_CHAIN_SPLIT_RE) || [];
        if (arrowMatches.length >= 5) {
          longArrowChain = { line: lineNo, steps: arrowMatches.length + 1, excerpt: redactSnippet(clause, 100) };
          break;
        }
      }
    }

    // 5. Conflicting directive poles
    if (!CONDITIONAL_SPLIT_RE.test(trimmed)) {
      for (const pair of CONFLICT_PAIRS) {
        const matchA = pair.poleA.test(trimmed);
        const matchB = pair.poleB.test(trimmed);
        if (matchA && matchB) continue; // Same-line contrastive guidance, not a contradiction
        if (matchA || matchB) {
          const rec = conflictHits.get(pair.id) || { pair, a: null, b: null };
          if (matchA && !rec.a) rec.a = { line: lineNo, excerpt: redactSnippet(trimmed, 90) };
          if (matchB && !rec.b) rec.b = { line: lineNo, excerpt: redactSnippet(trimmed, 90) };
          conflictHits.set(pair.id, rec);
        }
      }
    }
  }

  // Emit Detector 1 finding
  const densityPer100Tok = bodyTokens > 0 ? Number(((nonContractBoosterHits / bodyTokens) * 100).toFixed(2)) : 0;
  if (nonContractBoosterHits >= 6 || (nonContractBoosterHits >= 4 && densityPer100Tok >= 1.8)) {
    findings.push({
      code: "booster_word_density",
      severity: "warn",
      target: displayPath,
      kind,
      scope,
      line: boosterSamples[0]?.line || 1,
      metric: `${nonContractBoosterHits} hits (${densityPer100Tok}/100tok; ${hardContractExcludedLines} hard-contract lines kept)`,
      message: `High non-contract emphatic slogan density (${nonContractBoosterHits} hits in ${bodyTokens} tok). Emphatic words like IMPORTANT/MUST/严禁 can inflate frontier-model token cost (~10%) via defensive extra calls.`,
      recommendation:
        "Keep hard security/schema boundaries as concise invariants; soften or ablate generic emphatic slogans on non-critical prose.",
      samples: boosterSamples
    });
  } else if (nonContractBoosterHits >= 3 && densityPer100Tok >= 1.2) {
    findings.push({
      code: "booster_word_density",
      severity: "info",
      target: displayPath,
      kind,
      scope,
      line: boosterSamples[0]?.line || 1,
      metric: `${nonContractBoosterHits} hits (${densityPer100Tok}/100tok; ${hardContractExcludedLines} hard-contract lines kept)`,
      message: `Moderate emphatic slogan density (${nonContractBoosterHits} non-contract hits). Consider testing calmer goal-oriented wording on frontier models.`,
      recommendation: "Run an A/B ablation on routine prose slogans while keeping hard security/format rules intact.",
      samples: boosterSamples
    });
  }

  // Emit Detector 2 finding
  if (ritualSamples.length > 0) {
    findings.push({
      code: "ungrounded_verification_ritual",
      severity: kind === "rule" ? "warn" : "info",
      target: displayPath,
      kind,
      scope,
      line: ritualSamples[0].line,
      metric: `${ritualSamples.length} ritual phrase(s) without machine command`,
      message: `Found ${ritualSamples.length} vague verification ritual(s) ("double-check / 再检查一遍") without an adjacent executable command or deterministic check.`,
      recommendation:
        "Replace vague re-check rituals (~+23% cost, ~0% gain on frontier models) with an explicit deterministic verifier (e.g., `npm test`, `--verify`, `run_checks`) or drop them.",
      samples: ritualSamples
    });
  }

  // Emit Detector 3 findings
  if (perStepHit) {
    findings.push({
      code: "forced_subagent_handoff",
      severity: "high",
      target: displayPath,
      kind,
      scope,
      line: perStepHit.line,
      metric: "per-step/tool-call reviewer pattern",
      message: `Per-step / per-tool-call review mandate detected at L${perStepHit.line}. Reviewing every tool call can inflate cost up to ~89% with minimal accuracy lift on frontier models.`,
      recommendation: "Consolidate per-step review into one deterministic end-of-task verification gate.",
      samples: [perStepHit]
    });
  } else if (forcedDelegationHit) {
    findings.push({
      code: "forced_subagent_handoff",
      severity: "warn",
      target: displayPath,
      kind,
      scope,
      line: forcedDelegationHit.line,
      metric: missingAntiRecheck ? "mandatory handoff + no anti-recheck hint" : "mandatory specialist handoff",
      message: `Unconditional specialist/sub-agent hand-off detected at L${forcedDelegationHit.line}. Mandatory delegation often adds ~55% cost when the caller re-verifies the same work.`,
      recommendation:
        "Gate delegation behind clear thresholds (e.g., stuck/parallelizable lanes) or make it optional, and instruct the caller not to redo verified read-only checks.",
      samples: [forcedDelegationHit]
    });
  }

  // Emit Detector 4A: over-prescriptive micro-steps
  if (maxNumberedRun.len >= 7 || longArrowChain) {
    const line = longArrowChain ? longArrowChain.line : maxNumberedRun.startLine;
    const metric = longArrowChain
      ? `${longArrowChain.steps}-stage inline pipeline`
      : `${maxNumberedRun.len} consecutive numbered steps`;
    findings.push({
      code: "over_prescriptive_micro_steps",
      severity: kind === "rule" ? "warn" : "info",
      target: displayPath,
      kind,
      scope,
      line,
      metric,
      message: `Long prescriptive step chain (${metric}) starting at L${line}. Over-specifying intermediate steps can constrain modern reasoning models.`,
      recommendation:
        "Reframe around 3 elements — Goal, Effort/Budget, and Deterministic Verification criteria + hard boundaries — and let the model plan intermediate steps.",
      samples: longArrowChain ? [{ line: longArrowChain.line, excerpt: longArrowChain.excerpt }] : []
    });
  }

  // Emit Detector 4B: bloat slimming candidate
  if (kind === "rule" && fullTokens > 1200) {
    findings.push({
      code: "bloat_slim_candidate",
      severity: "warn",
      target: displayPath,
      kind,
      scope,
      line: 1,
      metric: `~${fullTokens} tok always-on rule`,
      message: `Always-on rule file is ~${fullTokens} tokens (>1200 tok). Paid on every Turn-0 prefix.`,
      recommendation:
        "Run an ablation pass (move rarely needed examples/playbooks into on-demand skills or references; keep only invariants, boundaries, and verification commands).",
      samples: []
    });
  } else if (kind === "rule" && fullTokens > 700) {
    findings.push({
      code: "bloat_slim_candidate",
      severity: "info",
      target: displayPath,
      kind,
      scope,
      line: 1,
      metric: `~${fullTokens} tok always-on rule`,
      message: `Always-on rule file is ~${fullTokens} tokens (>700 tok). Candidate for periodic ablation check.`,
      recommendation: "Audit which lines still prevent real failures on your primary model; prune stale weak-model patches.",
      samples: []
    });
  } else if (kind === "skill" && bodyTokens > 2500 && !hasReferences) {
    findings.push({
      code: "bloat_slim_candidate",
      severity: "warn",
      target: displayPath,
      kind,
      scope,
      line: bodyStartLine,
      metric: `~${bodyTokens} tok monolithic SKILL.md`,
      message: `Monolithic SKILL.md body (~${bodyTokens} tok) without references/ split. Candidate for Poteto-style slimming.`,
      recommendation: "Split deep playbooks/templates into on-demand references/ cards and ablate redundant prose.",
      samples: []
    });
  } else if (kind === "skill" && bodyTokens > 1500 && !hasReferences) {
    findings.push({
      code: "bloat_slim_candidate",
      severity: "info",
      target: displayPath,
      kind,
      scope,
      line: bodyStartLine,
      metric: `~${bodyTokens} tok SKILL.md`,
      message: `SKILL.md body is ~${bodyTokens} tokens without references/ split. Consider progressive disclosure if only subsets are needed per task.`,
      recommendation: "Keep core invariants & workflow trigger in SKILL.md; offload long templates to references/.",
      samples: []
    });
  }

  // Emit Detector 5: within-file conflicting directives
  for (const rec of conflictHits.values()) {
    if (rec.a && rec.b) {
      findings.push({
        code: "conflicting_directives_hint",
        severity: "warn",
        target: displayPath,
        kind,
        scope,
        line: Math.min(rec.a.line, rec.b.line),
        metric: `${rec.pair.label} (L${rec.a.line} vs L${rec.b.line})`,
        message: `Potentially conflicting ${rec.pair.label} within the same file (L${rec.a.line} vs L${rec.b.line}). Contradictory rules force extra model reasoning before acting.`,
        recommendation: "Consolidate into one clear context-matching principle or explicit conditional boundary.",
        samples: [rec.a, rec.b]
      });
    }
  }

  return {
    stats: {
      path: displayPath,
      kind,
      scope,
      tokens: fullTokens,
      bodyTokens,
      frontmatterTokens: estimateTokens(frontmatter),
      nonContractBoosterHits,
      hardContractExcludedLines
    },
    findings,
    conflictPoles: Object.fromEntries(
      Array.from(conflictHits.entries()).map(([id, rec]) => [id, { a: rec.a, b: rec.b }])
    )
  };
}

/**
 * Audit a hook JS/MJS file for injected prompt anti-patterns (string/template literals only).
 */
export function auditHookScript(source, meta = {}) {
  const { displayPath = "hooks/hook.mjs", scope = "workspace" } = meta;
  const findings = [];
  const lines = String(source || "").split(/\r?\n/);
  let perStepFinding = null;
  const imperativeSamples = [];
  let imperativeHitCount = 0;

  for (let i = 0; i < lines.length; i++) {
    const raw = lines[i];
    const trimmed = raw.trim();
    if (!trimmed || trimmed.startsWith("//") || trimmed.startsWith("*")) continue;
    // Skip regex declarations so matcher patterns do not self-trigger
    if (/^(?:export\s+)?(?:const|let|var)\s+[A-Z0-9_]+_RE\s*=/.test(trimmed)) continue;
    // Only inspect lines that contain string/template literals (prompt injection candidates)
    if (!/["'`]/.test(trimmed)) continue;

    const lineNo = i + 1;
    const perStepMatch = !perStepFinding ? PER_STEP_REVIEWER_RE.exec(trimmed) : null;
    if (perStepMatch) {
      const prefixBefore = trimmed.slice(Math.max(0, perStepMatch.index - 28), perStepMatch.index);
      if (!RITUAL_NEGATION_PREFIX_RE.test(prefixBefore)) {
        perStepFinding = {
          code: "forced_subagent_handoff",
          severity: "high",
          target: displayPath,
          kind: "hook",
          scope,
          line: lineNo,
          metric: "hook per-step review prompt",
          message: `Hook injects per-step/tool-call review instruction at L${lineNo}.`,
          recommendation: "Move review to a single Stop/completion gate rather than every tool call.",
          samples: [{ line: lineNo, excerpt: redactSnippet(trimmed, 100) }]
        };
        break;
      }
    }

    if (HOOK_IMPERATIVE_SUBAGENT_RE.test(trimmed)) {
      const windowText = lines.slice(Math.max(0, i - 3), Math.min(lines.length, i + 4)).join(" ");
      if (!ANTI_RECHECK_GUARD_RE.test(windowText)) {
        imperativeHitCount += 1;
        if (imperativeSamples.length < 3) {
          imperativeSamples.push({ line: lineNo, excerpt: redactSnippet(trimmed, 100) });
        }
      }
    }
  }

  if (perStepFinding) {
    findings.push(perStepFinding);
  } else if (imperativeSamples.length > 0) {
    const firstLine = imperativeSamples[0].line;
    const extraLabel = imperativeHitCount > 1 ? ` (+${imperativeHitCount - 1} more site(s))` : "";
    findings.push({
      code: "forced_subagent_handoff",
      severity: "info",
      target: displayPath,
      kind: "hook",
      scope,
      line: firstLine,
      metric: `imperative subagent hook without anti-recheck hint (${imperativeHitCount} site(s))`,
      message: `Hook imperatively instructs calling a sub-agent at L${firstLine}${extraLabel} without telling the main session not to redo verified read-only checks.`,
      recommendation:
        "Keep delegation threshold-gated and append a brief hint so the main session trusts verified file:line evidence instead of re-checking (+55% cost trap).",
      samples: imperativeSamples
    });
  }

  return {
    stats: {
      path: displayPath,
      kind: "hook",
      scope,
      tokens: 0,
      bytes: Buffer.byteLength(String(source || ""), "utf8")
    },
    findings
  };
}

function computeScore(findings) {
  let highCount = 0;
  let warnCount = 0;
  let infoCount = 0;
  let penalty = 0;
  for (const f of findings) {
    if (f.severity === "high") {
      highCount += 1;
      penalty += 18;
    } else if (f.severity === "warn") {
      warnCount += 1;
      penalty += 9;
    } else {
      infoCount += 1;
      penalty += 3;
    }
  }
  return {
    score: Math.max(0, 100 - penalty),
    scoreBreakdown: { highCount, warnCount, infoCount }
  };
}

function sortFindings(findings) {
  return [...findings].sort(
    (a, b) =>
      (SEVERITY_RANK[b.severity] || 0) - (SEVERITY_RANK[a.severity] || 0) ||
      compareAscii(a.code, b.code) ||
      compareAscii(a.target, b.target) ||
      (a.line || 0) - (b.line || 0)
  );
}

/**
 * Run read-only Prompt & Harness Ablation Audit across workspace (and optionally user global config).
 */
export function auditHarness({
  workspace = process.cwd(),
  configDir = path.join(getHomeDir(), ".gemini", "config"),
  workspaceOnly = false
} = {}) {
  const startMs = Date.now();
  const resolvedWorkspace = workspace ? path.resolve(workspace) : process.cwd();
  const resolvedConfigDir = configDir ? path.resolve(configDir) : path.join(getHomeDir(), ".gemini", "config");

  const artifacts = discoverArtifacts({
    workspaceDir: resolvedWorkspace,
    configDir: resolvedConfigDir,
    workspaceOnly: Boolean(workspaceOnly)
  });

  const scannedFiles = [];
  const findings = [];
  const crossRulePoles = new Map(); // pair.id -> { a: {target, line, excerpt}|null, b: {target, line, excerpt}|null }

  let alwaysOnRuleTokens = 0;
  let skillBodyTokens = 0;
  let rulesScanned = 0;
  let skillsScanned = 0;
  let hooksScanned = 0;

  for (const art of artifacts) {
    if (art.kind === "hook") {
      const src = safeReadText(art.filePath, MAX_HOOK_READ_BYTES);
      if (src === null) continue;
      hooksScanned += 1;
      const res = auditHookScript(src, art);
      scannedFiles.push(res.stats);
      findings.push(...res.findings);
      continue;
    }

    const txt = safeReadText(art.filePath, MAX_DOC_READ_BYTES);
    if (txt === null) continue;
    const res = auditMarkdownDocument(txt, art);
    scannedFiles.push(res.stats);
    findings.push(...res.findings);

    if (art.kind === "rule") {
      rulesScanned += 1;
      alwaysOnRuleTokens += res.stats.tokens;
      for (const pair of CONFLICT_PAIRS) {
        const hit = res.conflictPoles[pair.id];
        if (!hit) continue;
        const rec = crossRulePoles.get(pair.id) || { pair, a: null, b: null };
        if (hit.a && !rec.a) rec.a = { target: art.displayPath, ...hit.a };
        if (hit.b && !rec.b) rec.b = { target: art.displayPath, ...hit.b };
        crossRulePoles.set(pair.id, rec);
      }
    } else if (art.kind === "skill") {
      skillsScanned += 1;
      skillBodyTokens += res.stats.bodyTokens;
    }
  }

  // Cross-file Turn-0 rule conflict check (skip pairs already reported within the same file)
  for (const rec of crossRulePoles.values()) {
    if (rec.a && rec.b && rec.a.target !== rec.b.target) {
      findings.push({
        code: "conflicting_directives_hint",
        severity: "warn",
        target: `${rec.a.target} <-> ${rec.b.target}`,
        kind: "rule",
        scope: "cross-rule",
        line: rec.a.line,
        metric: `cross-file ${rec.pair.label}`,
        message: `Opposing ${rec.pair.label} across always-on rules: ${rec.a.target}:L${rec.a.line} vs ${rec.b.target}:L${rec.b.line}.`,
        recommendation: "Resolve precedence explicitly or replace both with one context-matching rule.",
        samples: [
          { line: rec.a.line, excerpt: `${rec.a.target}: ${rec.a.excerpt}` },
          { line: rec.b.line, excerpt: `${rec.b.target}: ${rec.b.excerpt}` }
        ]
      });
    }
  }

  const sortedFindings = sortFindings(findings);
  const { score, scoreBreakdown } = computeScore(sortedFindings);

  const ablationSuggestions = [];
  const seenCodes = new Set();
  for (const f of sortedFindings) {
    if (ablationSuggestions.length >= 5) break;
    const key = `${f.code}:${f.target}`;
    if (seenCodes.has(key)) continue;
    seenCodes.add(key);
    ablationSuggestions.push({
      code: f.code,
      severity: f.severity,
      target: f.target,
      action: f.recommendation
    });
  }

  return stableSortObject({
    ok: true,
    score,
    scoreBreakdown,
    summary: {
      workspace: path.basename(resolvedWorkspace) || resolvedWorkspace,
      workspaceOnly: Boolean(workspaceOnly),
      filesScanned: scannedFiles.length,
      rulesScanned,
      skillsScanned,
      hooksScanned,
      alwaysOnRuleTokens,
      skillBodyTokens,
      elapsedMs: Date.now() - startMs
    },
    goldilocksNote: GOLDILOCKS_CAVEAT,
    findings: sortedFindings,
    ablationSuggestions,
    scannedFiles: scannedFiles.sort((a, b) => compareAscii(a.path, b.path))
  });
}

export function formatHarnessAuditMarkdown(report, { maxBytes = DEFAULT_MAX_MD_BYTES } = {}) {
  if (!report || !report.ok) {
    return `Harness audit failed: ${report?.reason || "unknown_error"}`;
  }
  const safeCap = Number.isFinite(Number(maxBytes))
    ? Math.min(MAX_MAX_MD_BYTES, Math.max(MIN_MAX_MD_BYTES, Math.floor(Number(maxBytes))))
    : DEFAULT_MAX_MD_BYTES;

  const s = report.summary;
  const sb = report.scoreBreakdown;
  const headerLines = [
    `# agy-dart Harness & Prompt Ablation Audit (Score: ${report.score}/100)`,
    "",
    `- **Scope**: \`${s.workspace}\`${s.workspaceOnly ? " (workspace-only)" : " (workspace + global)"} | **Scanned**: ${s.rulesScanned} rule(s), ${s.skillsScanned} skill(s), ${s.hooksScanned} hook(s)`,
    `- **Estimated Tokens**: ~${s.alwaysOnRuleTokens} tok always-on rules | ~${s.skillBodyTokens} tok on-demand skill bodies | **Elapsed**: ${s.elapsedMs}ms`,
    `- **Findings**: ${sb.highCount} high · ${sb.warnCount} warn · ${sb.infoCount} info`
  ];

  const footerLines = [
    "",
    `> **Goldilocks Caveat**: ${report.goldilocksNote}`
  ];

  const bodyLines = ["", "## Findings"];
  if (!report.findings?.length) {
    bodyLines.push("- Clean: no outdated weak-model scaffolding anti-patterns detected.");
  } else {
    for (const f of report.findings) {
      const sev = String(f.severity || "info").toUpperCase();
      bodyLines.push(`- **[${sev}] \`${f.code}\`** (\`${f.target}:L${f.line}\` · ${f.metric}): ${f.message}`);
      bodyLines.push(`  - *Action*: ${f.recommendation}`);
      for (const sm of (f.samples || []).slice(0, 2)) {
        bodyLines.push(`  - *L${sm.line}*: \`${sm.excerpt}\``);
      }
    }
  }

  if (report.ablationSuggestions?.length) {
    bodyLines.push("", "## Top Ablation Checklist (Test With Evals Before Deleting)");
    for (const item of report.ablationSuggestions) {
      bodyLines.push(`- \`${item.target}\` (\`${item.code}\`): ${item.action}`);
    }
  }

  const head = headerLines.join("\n");
  const tail = footerLines.join("\n");
  const full = `${head}\n${bodyLines.join("\n")}\n${tail}`;
  if (Buffer.byteLength(full, "utf8") <= safeCap) {
    return full;
  }

  const trimNote = "\n- ...(trimmed to budget; rerun with --json for full list)";
  const fixedBytes = Buffer.byteLength(head, "utf8") + Buffer.byteLength(tail, "utf8") + Buffer.byteLength(trimNote, "utf8") + 2;
  const budgetForBody = Math.max(64, safeCap - fixedBytes);
  const kept = [];
  let used = 0;
  for (const line of bodyLines) {
    const piece = `\n${line}`;
    const b = Buffer.byteLength(piece, "utf8");
    if (used + b > budgetForBody) break;
    kept.push(line);
    used += b;
  }
  const combined = `${head}${kept.length ? `\n${kept.join("\n")}` : ""}${trimNote}\n${tail}`;
  return Buffer.byteLength(combined, "utf8") <= safeCap ? combined : truncateUtf8Safe(combined, safeCap);
}

export function parseCliArgs(argv) {
  const opts = {
    workspace: process.cwd(),
    configDir: path.join(getHomeDir(), ".gemini", "config"),
    workspaceOnly: false,
    json: false,
    maxBytes: DEFAULT_MAX_MD_BYTES,
    help: false
  };

  for (let i = 0; i < argv.length; i++) {
    const arg = argv[i];
    if (arg === "-h" || arg === "--help") {
      opts.help = true;
    } else if (arg === "--json") {
      opts.json = true;
    } else if (arg === "--workspace-only") {
      opts.workspaceOnly = true;
    } else if (arg === "--workspace") {
      const next = argv[++i];
      if (!next || next.startsWith("--")) throw new Error("--workspace requires a directory path");
      opts.workspace = next;
    } else if (arg.startsWith("--workspace=")) {
      const val = arg.slice("--workspace=".length);
      if (!val) throw new Error("--workspace requires a directory path");
      opts.workspace = val;
    } else if (arg === "--config-dir") {
      const next = argv[++i];
      if (!next || next.startsWith("--")) throw new Error("--config-dir requires a directory path");
      opts.configDir = next;
    } else if (arg.startsWith("--config-dir=")) {
      const val = arg.slice("--config-dir=".length);
      if (!val) throw new Error("--config-dir requires a directory path");
      opts.configDir = val;
    } else if (arg === "--max-bytes") {
      const next = argv[++i];
      const n = Number(next);
      if (!Number.isFinite(n) || n < MIN_MAX_MD_BYTES) {
        throw new Error(`--max-bytes must be an integer >= ${MIN_MAX_MD_BYTES}`);
      }
      opts.maxBytes = Math.min(MAX_MAX_MD_BYTES, Math.floor(n));
    } else if (arg.startsWith("--max-bytes=")) {
      const n = Number(arg.slice("--max-bytes=".length));
      if (!Number.isFinite(n) || n < MIN_MAX_MD_BYTES) {
        throw new Error(`--max-bytes must be an integer >= ${MIN_MAX_MD_BYTES}`);
      }
      opts.maxBytes = Math.min(MAX_MAX_MD_BYTES, Math.floor(n));
    } else {
      throw new Error(`Unknown option: ${arg}`);
    }
  }
  return opts;
}

function printHelp() {
  process.stdout.write(`Usage: agy-dart audit harness [options]   (alias: audit prompt)

Read-only 0-LLM static audit for outdated weak-model scaffolding in rules, skills, and hooks.

Options:
  --workspace <dir>         Workspace directory to scan (default: cwd)
  --config-dir <dir>        Global config dir (default: ~/.gemini/config)
  --workspace-only          Scan only workspace files (skip global config & installed plugins)
  --max-bytes <N>           UTF-8 byte cap for Markdown report (default: ${DEFAULT_MAX_MD_BYTES})
  --json                    Output machine-readable JSON report
  -h, --help                Show this help
`);
}

export function runHarnessAuditCli(argv = process.argv.slice(2)) {
  const opts = parseCliArgs(argv);
  if (opts.help) {
    printHelp();
    return 0;
  }
  const report = auditHarness({
    workspace: opts.workspace,
    configDir: opts.configDir,
    workspaceOnly: opts.workspaceOnly
  });
  if (opts.json) {
    process.stdout.write(JSON.stringify(report, null, 2) + "\n");
  } else {
    process.stdout.write(formatHarnessAuditMarkdown(report, { maxBytes: opts.maxBytes }) + "\n");
  }
  return 0;
}

const __selfPath = path.resolve(fileURLToPath(import.meta.url));
const isDirectRun = Boolean(
  process.argv[1] &&
    (process.platform === "win32"
      ? path.resolve(process.argv[1]).toLowerCase() === __selfPath.toLowerCase()
      : path.resolve(process.argv[1]) === __selfPath)
);

if (isDirectRun) {
  try {
    process.exitCode = runHarnessAuditCli(process.argv.slice(2));
  } catch (err) {
    process.stderr.write(`harness:audit error: ${err instanceof Error ? err.message : String(err)}\n`);
    process.exitCode = 1;
  }
}
