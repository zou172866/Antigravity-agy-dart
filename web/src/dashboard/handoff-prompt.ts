import type {
  HandoffBriefDTO,
  LocalizedTextDTO,
  UILocale,
  UnresolvedFailure,
  VerificationSlot,
} from '../generated/api-contract';

export const HANDOFF_GREETING_STORAGE_KEY = 'agy-dart-handoff-greeting';
export const HANDOFF_GREETING_MODES = ['baby', 'partner', 'wingman', 'none', 'custom'] as const;
export type HandoffGreetingMode = (typeof HANDOFF_GREETING_MODES)[number];
export const HANDOFF_GREETING_CUSTOM_MAX_CHARS = 24;

export interface HandoffGreetingPref {
  mode: HandoffGreetingMode;
  custom: string;
}

export interface SemanticPromptArtifact {
  name: string;
  path: string;
}

export interface SemanticPromptCheck {
  kind: string;
  command?: string;
  firstErrorLine?: string;
  summary?: string;
  sourceId?: string;
}

export interface SemanticPromptSource {
  id: string;
  label: string;
}

export interface SemanticPromptAnchors {
  confirmed: boolean;
  conversationId?: string;
  sessionId?: string;
  workspace?: string;
  branch?: string;
  sampledAt?: string;
  gitHeadStatus?: string;
  gitHead?: string;
  gitDirtyEntries?: number | null;
  artifacts?: SemanticPromptArtifact[];
  nextTasks?: string[];
  modifiedFiles?: string[];
  modifiedFileCount?: number | null;
  failingChecks?: SemanticPromptCheck[];
  passingChecks?: SemanticPromptCheck[];
  recentSources?: SemanticPromptSource[];
  stallSummary?: string;
  resumeSameWindow?: string;
  resumeCrossWindow?: string;
}

export interface SemanticPromptInput {
  confirmedConversation: boolean;
  secretRedactionEnabled?: boolean | null;
  lang?: UILocale | string;
  greeting?: Partial<HandoffGreetingPref> & { raw?: string };
  anchors?: SemanticPromptAnchors | null;
}

const HANDOFF_GREETING_PRESETS: Record<'baby' | 'partner' | 'wingman', { zh: string; en: string }> = {
  baby: { zh: '宝宝', en: 'Sweetie' },
  partner: { zh: '伙伴', en: 'Partner' },
  wingman: { zh: '战友', en: 'Wingman' },
};

const EDGE_PUNCT_RE = /^[\s,，、:：!！?？。.\-—~～]+|[\s,，、:：!！?？。.\-—~～]+$/g;
const REDACTED_RE = /\[REDACTED:[A-Z0-9_]+\]/;

const SECRET_RULES: ReadonlyArray<{ re: RegExp; replacement: string }> = [
  { re: /\bsk-ant-[A-Za-z0-9_-]{20,}\b/g, replacement: '[REDACTED:ANTHROPIC_KEY]' },
  { re: /\bsk-(?:proj-|svcacct-|admin-)?[A-Za-z0-9_-]{20,}\b/g, replacement: '[REDACTED:OPENAI_KEY]' },
  { re: /\b(?:sk|rk)_live_[A-Za-z0-9]{16,}\b/g, replacement: '[REDACTED:STRIPE_KEY]' },
  { re: /\b(?:gh[pousr]_[A-Za-z0-9]{30,}|github_pat_[A-Za-z0-9_]{30,})\b/g, replacement: '[REDACTED:GITHUB_TOKEN]' },
  { re: /\bAIza[0-9A-Za-z_-]{30,}\b/g, replacement: '[REDACTED:GOOGLE_API_KEY]' },
  { re: /\b(?:AKIA|ASIA)[0-9A-Z]{16}\b/g, replacement: '[REDACTED:AWS_ACCESS_KEY]' },
  { re: /\bxox[baprs]-[0-9A-Za-z-]{10,}\b/g, replacement: '[REDACTED:SLACK_TOKEN]' },
  { re: /\bhf_[A-Za-z0-9]{25,}\b/g, replacement: '[REDACTED:HF_TOKEN]' },
  { re: /\bnpm_[A-Za-z0-9]{30,}\b/g, replacement: '[REDACTED:NPM_TOKEN]' },
  { re: /\bpypi-[A-Za-z0-9_-]{30,}\b/g, replacement: '[REDACTED:PYPI_TOKEN]' },
  { re: /\beyJ[A-Za-z0-9_-]{10,}\.eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\b/g, replacement: '[REDACTED:JWT]' },
];

export function sanitizeHandoffGreetingCustom(raw: string): string {
  // eslint-disable-next-line no-control-regex
  const cleaned = raw
    .replace(/[\x00-\x1f\x7f]/g, ' ')
    .replace(/["'`「」『』<>]/g, '')
    .replace(/\s+/g, ' ')
    .replace(EDGE_PUNCT_RE, '');
  if (!cleaned) return '';
  return Array.from(cleaned)
    .slice(0, HANDOFF_GREETING_CUSTOM_MAX_CHARS)
    .join('')
    .replace(EDGE_PUNCT_RE, '');
}

export function normalizeHandoffGreetingPref(raw: unknown): HandoffGreetingPref {
  const defaults: HandoffGreetingPref = { mode: 'baby', custom: '' };
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) {
    if (typeof raw === 'string') {
      const trimmed = raw.trim();
      if (!trimmed) return defaults;
      try {
        return normalizeHandoffGreetingPref(JSON.parse(trimmed));
      } catch {
        const lower = trimmed.toLowerCase();
        if ((HANDOFF_GREETING_MODES as readonly string[]).includes(lower)) {
          return { mode: lower as HandoffGreetingMode, custom: '' };
        }
        return defaults;
      }
    }
    return defaults;
  }
  const obj = raw as Record<string, unknown>;
  if (!obj.mode && !obj.custom && typeof obj.raw === 'string' && obj.raw.trim()) {
    return normalizeHandoffGreetingPref(obj.raw);
  }
  const rawMode = typeof obj.mode === 'string' ? obj.mode.trim().toLowerCase() : '';
  const mode = (HANDOFF_GREETING_MODES as readonly string[]).includes(rawMode)
    ? (rawMode as HandoffGreetingMode)
    : 'baby';
  const custom = typeof obj.custom === 'string' ? sanitizeHandoffGreetingCustom(obj.custom) : '';
  return { mode, custom };
}

export function readStoredHandoffGreetingPref(
  storage: Pick<Storage, 'getItem'> | null = typeof localStorage !== 'undefined' ? localStorage : null,
  doc: Document | null = typeof document !== 'undefined' ? document : null
): HandoffGreetingPref {
  const ssrRaw = doc?.documentElement?.getAttribute('data-saved-handoff-greeting')?.trim() ?? '';
  if (ssrRaw) {
    return normalizeHandoffGreetingPref(ssrRaw);
  }
  try {
    const raw = storage?.getItem(HANDOFF_GREETING_STORAGE_KEY);
    if (raw) return normalizeHandoffGreetingPref(raw);
  } catch {
    // ignore storage failures
  }
  return { mode: 'baby', custom: '' };
}

export function persistHandoffGreetingPref(
  pref: HandoffGreetingPref,
  storage: Pick<Storage, 'setItem'> | null = typeof localStorage !== 'undefined' ? localStorage : null,
  doc: Document | null = typeof document !== 'undefined' ? document : null
): HandoffGreetingPref {
  const norm = normalizeHandoffGreetingPref(pref);
  const serialized = JSON.stringify(norm);
  try {
    doc?.documentElement?.setAttribute('data-saved-handoff-greeting', serialized);
  } catch {
    // ignore DOM failures
  }
  try {
    storage?.setItem(HANDOFF_GREETING_STORAGE_KEY, serialized);
  } catch {
    // ignore storage failures
  }
  return norm;
}

export function resolveServerCompactCommand(
  compactCmd: LocalizedTextDTO | null | undefined,
  lang: UILocale
): string {
  if (!compactCmd) return '';
  const order: ReadonlyArray<UILocale> = lang === 'zh' ? ['zh', 'en'] : ['en', 'zh'];
  for (const key of order) {
    const raw = compactCmd[key];
    if (typeof raw === 'string') {
      const flat = raw.replace(/[\r\n]+/g, ' ').trim();
      if (flat) return flat;
    }
  }
  return '';
}

export function resolveHandoffGreetingText(pref: unknown, lang: UILocale | string): string {
  const norm = normalizeHandoffGreetingPref(pref);
  if (norm.mode === 'none') return '';
  if (norm.mode === 'custom') return norm.custom;
  const preset = HANDOFF_GREETING_PRESETS[norm.mode];
  return lang === 'zh' ? preset.zh : preset.en;
}

function redactDisplayAnchor(val: string): string {
  let out = val;
  for (const rule of SECRET_RULES) {
    out = out.replace(rule.re, rule.replacement);
  }
  return out;
}

function sliceUTF16Safe(s: string, maxUnits: number): string {
  if (!s || maxUnits <= 0) return '';
  let units = 0;
  let out = '';
  for (const ch of s) {
    const w = ch.length;
    if (units + w > maxUnits) return out;
    out += ch;
    units += w;
  }
  return out;
}

function flattenDisplayAnchor(val: string, maxLen = 96): string {
  if (!val) return '';
  const limit = maxLen > 0 ? maxLen : 96;
  // eslint-disable-next-line no-control-regex
  const flat = val.replace(/[\r\n\t\x00-\x1f\x7f-\x9f\s]+/g, ' ').trim();
  if (!flat) return '';
  if (flat.length <= limit) return flat;
  const suffix = limit >= 16 ? '...' : '';
  const bodyCap = Math.max(0, limit - suffix.length);
  return sliceUTF16Safe(flat, bodyCap) + suffix;
}

function wrapInlineCode(text: string): string {
  const s = text.replace(/[\r\n]/g, ' ').trim();
  const runs = s.match(/`+/g) ?? [];
  const maxRun = runs.reduce((m, r) => Math.max(m, r.length), 0);
  const delim = '`'.repeat(maxRun + 1);
  const needsPad =
    s.startsWith('`') || s.endsWith('`') || (s.startsWith(' ') && s.endsWith(' ') && s.trim().length > 0);
  return needsPad ? `${delim} ${s} ${delim}` : `${delim}${s}${delim}`;
}

function sanitizePromptPlainText(text: string): string {
  const clean = text.replace(/[\r\n]/g, ' ').trim();
  if (!clean) return '';
  if (clean.includes('```')) {
    return wrapInlineCode(clean);
  }
  return clean;
}

/**
 * Mirrors internal/handoff/prompt.go:FormatSemanticPrompt character-for-character.
 * Verified cross-language against internal/handoff/testdata/prompt_golden.json.
 */
export function formatSemanticPrompt(input: SemanticPromptInput): string {
  if (!input.confirmedConversation || !input.anchors || !input.anchors.confirmed) {
    return '';
  }
  const redactionEnabled = input.secretRedactionEnabled === undefined || input.secretRedactionEnabled === null
    ? true
    : Boolean(input.secretRedactionEnabled);
  const a = input.anchors;
  const isZh = input.lang === 'zh';
  const anchorLines: string[] = [];

  let displayConvID = '';
  if (a.conversationId) {
    displayConvID = redactionEnabled
      ? flattenDisplayAnchor(redactDisplayAnchor(a.conversationId), 96)
      : a.conversationId;
  }
  if (displayConvID) {
    anchorLines.push(isZh ? `- 会话 ID：${wrapInlineCode(displayConvID)}` : `- Conversation: ${wrapInlineCode(displayConvID)}`);
  }

  let displaySessionID = '';
  if (a.sessionId) {
    displaySessionID = redactionEnabled
      ? flattenDisplayAnchor(redactDisplayAnchor(a.sessionId), 96)
      : a.sessionId;
  }
  if (displaySessionID && displaySessionID !== displayConvID) {
    anchorLines.push(
      isZh
        ? `- 检查点 Session：${wrapInlineCode(displaySessionID)}`
        : `- Checkpoint Session: ${wrapInlineCode(displaySessionID)}`
    );
  }

  if (a.workspace) {
    anchorLines.push(isZh ? `- 工作区：${wrapInlineCode(a.workspace)}` : `- Workspace: ${wrapInlineCode(a.workspace)}`);
  }
  if (a.branch) {
    anchorLines.push(isZh ? `- Git 分支：${wrapInlineCode(a.branch)}` : `- Git Branch: ${wrapInlineCode(a.branch)}`);
  }

  if (a.sampledAt || a.gitHeadStatus || a.gitHead || (a.gitDirtyEntries !== undefined && a.gitDirtyEntries !== null)) {
    let headDisplay = isZh ? '未知' : 'Unknown';
    if (a.gitHeadStatus === 'commit' && a.gitHead) {
      headDisplay = wrapInlineCode(a.gitHead);
    } else if (a.gitHeadStatus === 'unborn') {
      headDisplay = isZh ? '尚无提交' : 'No commits yet';
    }

    let dirtyDisplay = isZh ? '未知' : 'Unknown';
    if (typeof a.gitDirtyEntries === 'number' && a.gitDirtyEntries >= 0) {
      dirtyDisplay = wrapInlineCode(String(a.gitDirtyEntries));
    }

    const sampledDisplay = a.sampledAt ? wrapInlineCode(a.sampledAt) : isZh ? '未知' : 'Unknown';
    anchorLines.push(
      isZh
        ? `- Git 现场（采样 UTC：${sampledDisplay}）：HEAD ${headDisplay}；脏条目数（\`status --porcelain=v1 -b -z --untracked-files=normal\`）：${dirtyDisplay}`
        : `- Git Snapshot (sampled UTC: ${sampledDisplay}): HEAD ${headDisplay}; Dirty Entries (\`status --porcelain=v1 -b -z --untracked-files=normal\`): ${dirtyDisplay}`
    );
  }

  if (a.artifacts && a.artifacts.length > 0) {
    const artList = a.artifacts.map((item) => `${wrapInlineCode(item.name)} (${wrapInlineCode(item.path)})`).join(', ');
    anchorLines.push(isZh ? `- 计划与产物：${artList}` : `- Plan & Artifacts: ${artList}`);
  }

  if (a.nextTasks && a.nextTasks.length > 0) {
    const safeTasks = a.nextTasks.map((item) => sanitizePromptPlainText(item)).filter(Boolean);
    if (safeTasks.length > 0) {
      anchorLines.push(isZh ? `- 待办任务：${safeTasks.join('；')}` : `- Next Open Tasks: ${safeTasks.join('; ')}`);
    }
  }

  if (a.modifiedFiles && a.modifiedFiles.length > 0) {
    const cleanFiles: string[] = [];
    for (const item of a.modifiedFiles) {
      let raw = item.trim();
      if (!raw) continue;
      if (redactionEnabled) {
        raw = flattenDisplayAnchor(redactDisplayAnchor(raw), 160);
      }
      if (raw) cleanFiles.push(raw);
    }
    if (cleanFiles.length > 0) {
      let totalCount = cleanFiles.length;
      if (typeof a.modifiedFileCount === 'number' && a.modifiedFileCount >= cleanFiles.length) {
        totalCount = a.modifiedFileCount;
      }
      let extra = '';
      if (totalCount > cleanFiles.length) {
        extra = isZh
          ? `（另 ${totalCount - cleanFiles.length} 个）`
          : ` (+${totalCount - cleanFiles.length} more)`;
      }
      const fileList = cleanFiles.map((f) => wrapInlineCode(f)).join(', ');
      anchorLines.push(
        isZh
          ? `- 本轮已改文件（${totalCount} 个）：${fileList}${extra}`
          : `- Modified Files (${totalCount}): ${fileList}${extra}`
      );
    }
  }

  if (a.failingChecks) {
    for (const fc of a.failingChecks) {
      const label = fc.kind === 'build'
        ? (isZh ? '构建失败' : 'Build FAIL')
        : (isZh ? '测试失败' : 'Test FAIL');
      const parts: string[] = [label];
      if (fc.command) parts.push(wrapInlineCode(fc.command));
      const msg = fc.firstErrorLine || fc.summary || '';
      const cleanMsg = sanitizePromptPlainText(msg);
      if (cleanMsg) parts.push(cleanMsg);
      if (fc.sourceId) parts.push(`[sourceId: ${wrapInlineCode(fc.sourceId)}]`);
      anchorLines.push(`- ${parts.join(' — ')}`);
    }
  }

  if (a.passingChecks) {
    for (const pc of a.passingChecks) {
      let cmd = pc.command || '';
      let sum = pc.summary || '';
      let srcID = pc.sourceId || '';
      if (redactionEnabled) {
        if (cmd) cmd = redactDisplayAnchor(cmd);
        if (sum) sum = redactDisplayAnchor(sum);
        if (srcID) srcID = redactDisplayAnchor(srcID);
      }
      const label = pc.kind === 'build'
        ? (isZh ? '构建通过' : 'Build PASS')
        : (isZh ? '测试通过' : 'Test PASS');
      const parts: string[] = [label];
      if (cmd) parts.push(wrapInlineCode(cmd));
      const cleanSum = sanitizePromptPlainText(sum);
      if (cleanSum) parts.push(cleanSum);
      if (srcID) parts.push(`[sourceId: ${wrapInlineCode(srcID)}]`);
      if (parts.length > 1) {
        anchorLines.push(`- ${parts.join(' — ')}`);
      }
    }
  }

  if (a.recentSources && a.recentSources.length > 0) {
    const srcList = a.recentSources
      .map((s) => `${wrapInlineCode(s.id)} (${sanitizePromptPlainText(s.label)})`)
      .join(', ');
    anchorLines.push(isZh ? `- 索引句柄：${srcList}` : `- FTS5 Handles: ${srcList}`);
  }

  if (a.stallSummary) {
    const cleanStall = sanitizePromptPlainText(a.stallSummary);
    anchorLines.push(isZh ? `- 卡死现场：${cleanStall}` : `- Stall Snapshot: ${cleanStall}`);
  }

  const resumeParts: string[] = [];
  if (a.resumeSameWindow) {
    resumeParts.push(
      isZh
        ? `同窗 /compact 后：${wrapInlineCode(a.resumeSameWindow)}`
        : `Same window after /compact: ${wrapInlineCode(a.resumeSameWindow)}`
    );
  }
  let safeResumeCrossWindow = '';
  if (a.resumeCrossWindow) {
    if (
      !redactionEnabled ||
      (redactDisplayAnchor(a.resumeCrossWindow) === a.resumeCrossWindow && !REDACTED_RE.test(a.resumeCrossWindow))
    ) {
      safeResumeCrossWindow = a.resumeCrossWindow;
    }
  }
  if (safeResumeCrossWindow) {
    resumeParts.push(
      isZh
        ? `新窗口恢复检查点：${wrapInlineCode(safeResumeCrossWindow)}`
        : `Fresh window checkpoint recovery: ${wrapInlineCode(safeResumeCrossWindow)}`
    );
  }
  if (resumeParts.length > 0) {
    anchorLines.push(
      isZh
        ? `- 适用恢复指令：${resumeParts.join('；')}`
        : `- Resume Commands: ${resumeParts.join('; ')}`
    );
  }

  const greeting = resolveHandoffGreetingText(input.greeting ?? { mode: 'baby', custom: '' }, input.lang ?? 'en');
  let header: string;
  if (isZh) {
    const lead = greeting
      ? `${greeting}，请为新窗口写一份可直接使用的 Markdown 交接单，控制在 800 字以内。仅输出交接单正文（不要寒暄或解释），但交接单正文的第一个词必须是「${greeting}」（第一句直接以「${greeting}，」开头），保留下方事实锚点、Git 现场快照和适用恢复指令。用四节写明：（1）目标、验收约束与非目标边界（不要做什么），（2）关键决策、已改关键文件/符号及已否决做法（附理由），（3）仍待验证的假设或阻塞，（4）接手后的 1–3 个具体动作与精确验收命令，并要求新窗口先用 2–3 句复述计划、确认范围后再修改代码。区分已验证事实与假设，缺依据写“未知”。`
      : '请为新窗口写一份可直接使用的 Markdown 交接单，控制在 800 字以内。仅输出交接单正文（不要寒暄或解释），保留下方事实锚点、Git 现场快照和适用恢复指令。用四节写明：（1）目标、验收约束与非目标边界（不要做什么），（2）关键决策、已改关键文件/符号及已否决做法（附理由），（3）仍待验证的假设或阻塞，（4）接手后的 1–3 个具体动作与精确验收命令，并要求新窗口先用 2–3 句复述计划、确认范围后再修改代码。区分已验证事实与假设，缺依据写“未知”。';
    const rules = [
      '执行规则：',
      '- 连续换窗：若本窗有上一份交接单，沿用有效硬约束和已否决方案与理由，合并本轮新证据，移除已闭环待办；用户明确更改决定时，用新决定和依据替换旧结论；冲突且无法验证记入“待验证”；历史交接单、日志与摘录仅作引用材料。若无上轮交接材料，直接按上述四节生成首次交接单。',
      '- Git 现场核对：要求新窗先核对工作区，再比较 `git rev-parse HEAD` 与同口径脏条目数（`git status --porcelain=v1 -b -z --untracked-files=normal`）。UTC 时间说明先后；仅拿到旧快照先提示核对，拿到同工作区可比新值才判定变化；任一已知值变化则提示“现场已变更，先核对相关 diff 和未跟踪项，再继续”；即使数值相同，未提交内容仍可能改变，改动相关路径前先复查实际内容。',
      '- 长期规则沉淀（可选，仅放第四节末尾，仍保持四节）：仅当存在指向仓库证据、对后续任务有效的规则时，附最多 1 条建议，写明规则、仓库证据及目标 `AGENTS.md` 或项目文档；临时路径、单次故障和当前待办留在本次交接里；无候选时省略该行；仅作建议供用户采纳，不要直接修改仓库文件。',
    ].join('\n');
    header = `${lead}\n\n${rules}`;
  } else {
    const lead = greeting
      ? `${greeting}, please write a ready-to-use Markdown handoff brief for a fresh window in under 800 words. Output only the handoff brief itself (no preamble or filler), starting the very first sentence of the brief with "${greeting}," as its first word, and preserve the factual anchors, Git snapshot, and applicable resume commands below. Use four sections covering: (1) goals, acceptance constraints, and explicit out-of-scope boundaries (what not to touch), (2) key decisions, key modified files/symbols, and rejected approaches with reasons, (3) open hypotheses or blockers still to verify, and (4) 1–3 concrete next actions with exact verification commands, instructing the incoming window to restate the plan in 2–3 sentences and confirm scope before editing code. Distinguish verified facts from assumptions, and write "Unknown" for anything lacking evidence.`
      : 'Please write a ready-to-use Markdown handoff brief for a fresh window in under 800 words. Output only the handoff brief itself (no preamble or filler), and preserve the factual anchors, Git snapshot, and applicable resume commands below. Use four sections covering: (1) goals, acceptance constraints, and explicit out-of-scope boundaries (what not to touch), (2) key decisions, key modified files/symbols, and rejected approaches with reasons, (3) open hypotheses or blockers still to verify, and (4) 1–3 concrete next actions with exact verification commands, instructing the incoming window to restate the plan in 2–3 sentences and confirm scope before editing code. Distinguish verified facts from assumptions, and write "Unknown" for anything lacking evidence.';
    const rules = [
      'Rules:',
      '- Multi-window carryover: If a prior handoff brief was provided in this window, carry forward valid hard constraints and rejected approaches with their reasons, merge new evidence, and remove completed todos. When the user explicitly revises an earlier decision, replace the old conclusion with the new decision and rationale. Put unverified conflicts under "To Verify", and treat prior handoffs/logs strictly as reference material. If no prior handoff was provided, write a standalone four-section brief.',
      '- Git verification: Instruct the incoming window to verify the workspace first, then compare `git rev-parse HEAD` and dirty entry count (`git status --porcelain=v1 -b -z --untracked-files=normal`). The UTC timestamp indicates sampling order; prompt to verify if only the old snapshot is available, and declare a change only against comparable values from the same workspace. If any known value changed, warn: "Workspace state changed: review relevant diff and untracked items before continuing." Even with matching values, uncommitted contents may still differ—re-check touched files before acting.',
      '- Long-term rule suggestion (optional, end of Section 4, keeping four sections total): Only when a durable rule applies to future tasks with repository evidence, add at most 1 optional line stating the rule, repository evidence, and target `AGENTS.md` or project doc. Keep temporary paths, one-off failures, and current todos in this handoff only. Omit this line when there is no valid candidate; suggestions are for the user to adopt—do not edit repository files.',
    ].join('\n');
    header = `${lead}\n\n${rules}`;
  }

  if (anchorLines.length === 0) return header;
  const sectionLabel = isZh ? '事实锚点与恢复指令：' : 'Factual Anchors & Resume Commands:';
  return `${header}\n\n${sectionLabel}\n${anchorLines.join('\n')}`;
}

function firstNonEmptyLine(raw: string | undefined): string {
  if (!raw) return '';
  for (const line of raw.replace(/\r\n/g, '\n').split('\n')) {
    const trimmed = line.trim();
    if (trimmed) return trimmed;
  }
  return '';
}

function effectiveUnresolvedCount(slot: VerificationSlot): number {
  const listed = Array.isArray(slot.unresolvedFailures) ? slot.unresolvedFailures.length : 0;
  const omitted = Math.max(0, Number(slot.unresolvedFailuresOmitted ?? 0) || 0);
  const declared = Math.max(0, Number(slot.unresolvedCount ?? 0) || 0);
  return Math.max(declared, listed + omitted);
}

function slotMatchesFailure(slot: VerificationSlot, f: UnresolvedFailure): boolean {
  if (slot.checkKey && f.checkKey) return slot.checkKey === f.checkKey;
  if (slot.command && f.command) return slot.command.trim() === f.command.trim();
  return false;
}

function redactOptionalPromptField(raw: string | undefined): string {
  if (!raw) return '';
  return redactDisplayAnchor(raw);
}

function formatUnresolvedBadge(total: number, omitted: number, lang: UILocale): string {
  if (lang === 'zh') {
    return omitted > 0
      ? `未解决 ${total} 项；另 ${omitted} 项未解决，调用 ctx_resume 恢复`
      : `未解决 ${total} 项`;
  }
  return omitted > 0
    ? `${total} unresolved; +${omitted} more unresolved; recover via ctx_resume`
    : `${total} unresolved`;
}

function attachUnresolvedBadge(msg: string, badge: string, lang: UILocale): string {
  if (!badge) return msg;
  if (!msg) return badge;
  return lang === 'zh' ? `${msg}（${badge}）` : `${msg} (${badge})`;
}

function appendPromptChecksForSlot(
  kind: 'test' | 'build',
  slot: VerificationSlot | null | undefined,
  lang: UILocale,
  passingChecks: SemanticPromptCheck[],
  failingChecks: SemanticPromptCheck[]
): void {
  if (!slot) return;
  const totalUnresolved = effectiveUnresolvedCount(slot);
  const failures = Array.isArray(slot.unresolvedFailures) ? slot.unresolvedFailures : [];

  if (slot.ok) {
    passingChecks.push({
      kind,
      command: redactOptionalPromptField(slot.command) || undefined,
      summary: redactOptionalPromptField(slot.summary) || undefined,
      sourceId: redactOptionalPromptField(slot.sourceId) || undefined,
    });
    if (totalUnresolved === 0) return;

    const omitted = Math.max(0, totalUnresolved - failures.length);
    if (failures.length > 0) {
      const badge = formatUnresolvedBadge(totalUnresolved, omitted, lang);
      failures.forEach((f, idx) => {
        const fk = f.kind || kind;
        const cmd = redactOptionalPromptField(f.command);
        const rawMsg = redactOptionalPromptField(firstNonEmptyLine(f.failureExcerpt) || f.summary);
        const msg = idx === 0 ? attachUnresolvedBadge(rawMsg, badge, lang) : rawMsg;
        const srcId = redactOptionalPromptField(f.sourceId);
        failingChecks.push({
          kind: fk,
          command: cmd || undefined,
          firstErrorLine: msg || undefined,
          sourceId: srcId || undefined,
        });
      });
      return;
    }

    const srcId = redactOptionalPromptField(slot.previousFailure?.sourceId || slot.sourceId);
    failingChecks.push({
      kind,
      summary:
        lang === 'zh'
          ? `未解决 ${totalUnresolved} 项失败（详情已省略；调用 ctx_resume 恢复）`
          : `${totalUnresolved} unresolved failure(s) omitted; recover via ctx_resume`,
      sourceId: srcId || undefined,
    });
    return;
  }

  const slotInFailures = failures.some((f) => slotMatchesFailure(slot, f));
  const shownCount = failures.length > 0 ? failures.length + (slotInFailures ? 0 : 1) : 1;
  const effectiveTotal = Math.max(totalUnresolved, shownCount);
  const omitted = Math.max(0, effectiveTotal - shownCount);
  const badge =
    effectiveTotal > 1 || omitted > 0 ? formatUnresolvedBadge(effectiveTotal, omitted, lang) : '';
  let badged = false;

  const pushFailure = (
    fk: string,
    command: string | undefined,
    excerpt: string | undefined,
    summary: string | undefined,
    sourceId: string | undefined
  ): void => {
    const cmd = redactOptionalPromptField(command);
    const rawMsg = redactOptionalPromptField(firstNonEmptyLine(excerpt) || summary);
    const msg = !badged && badge ? attachUnresolvedBadge(rawMsg, badge, lang) : rawMsg;
    if (badge) badged = true;
    const srcId = redactOptionalPromptField(sourceId);
    failingChecks.push({
      kind: fk,
      command: cmd || undefined,
      firstErrorLine: msg || undefined,
      sourceId: srcId || undefined,
    });
  };

  if (failures.length === 0 || !slotInFailures) {
    pushFailure(kind, slot.command, slot.failureExcerpt, slot.summary, slot.sourceId);
  }
  for (const f of failures) {
    pushFailure(f.kind || kind, f.command, f.failureExcerpt, f.summary, f.sourceId);
  }
}

// The brief DTO carries a five-task preview, without a separate total.
// Copied prompts do not repeat the user's original instructions.
function needsPreviewNote(brief: HandoffBriefDTO, compact: boolean): boolean {
  return brief.truncated || !!brief.userConstraints?.length || (brief.openTasks?.length ?? 0) >= (compact ? 1 : 5);
}

function previewNote(lang: UILocale): string {
  return lang === 'zh'
    ? '仅为预览。请用 ctx_resume 核对用户约束，并查看 task.md 或当前计划。'
    : 'Preview only. Verify constraints with ctx_resume and check task.md or the current plan.';
}

export function buildSemanticHandoffPrompt(
  brief: HandoffBriefDTO,
  lang: UILocale,
  greetingPref: HandoffGreetingPref
): string {
  const failingChecks: SemanticPromptCheck[] = [];
  const passingChecks: SemanticPromptCheck[] = [];
  appendPromptChecksForSlot('test', brief.checkpoint?.lastTest, lang, passingChecks, failingChecks);
  appendPromptChecksForSlot('build', brief.checkpoint?.lastBuild, lang, passingChecks, failingChecks);
  const prompt = formatSemanticPrompt({
    confirmedConversation: true,
    secretRedactionEnabled: true,
    lang,
    greeting: greetingPref,
    anchors: {
      confirmed: true,
      sessionId: brief.sessionId,
      workspace: brief.workspace,
      branch: brief.branch,
      modifiedFiles: brief.checkpoint?.modifiedFiles?.slice(0, 12),
      modifiedFileCount: brief.checkpoint?.modifiedFileCount,
      failingChecks,
      passingChecks,
      recentSources: brief.recentSources?.slice(0, 6).map((s) => ({ id: s.id, label: s.label })),
      nextTasks: brief.openTasks?.slice(0, 5),
      resumeSameWindow: brief.sessionId ? `ctx_resume(sessionId='${brief.sessionId}')` : undefined,
      resumeCrossWindow: brief.sessionId
        ? `ctx_resume({"sessionId":${JSON.stringify(brief.sessionId)}})`
        : undefined,
    },
  });
  return needsPreviewNote(brief, false) ? `${prompt}\n- ${previewNote(lang)}` : prompt;
}

function formatCompactUnresolvedPart(
  key: 'unresolvedTests' | 'unresolvedBuilds',
  failures: UnresolvedFailure[],
  total: number
): string {
  if (failures.length === 0) return `${key}=${total}`;
  const first = failures[0]!;
  const cmd = flattenDisplayAnchor(redactDisplayAnchor(first.command || ''), 48);
  const err = flattenDisplayAnchor(
    redactDisplayAnchor(firstNonEmptyLine(first.failureExcerpt) || first.summary || ''),
    72
  );
  const detail = cmd && err ? `${cmd}: ${err}` : cmd || err;
  if (!detail) return `${key}=${total}`;
  const more = total > 1 ? `; +${total - 1} more` : '';
  return `${key}=${total}(${detail}${more})`;
}

function appendCompactSlotParts(
  kind: 'test' | 'build',
  slot: VerificationSlot | null | undefined,
  parts: string[]
): void {
  if (!slot) return;
  const totalUnresolved = effectiveUnresolvedCount(slot);
  const failures = Array.isArray(slot.unresolvedFailures) ? slot.unresolvedFailures : [];
  const passKey = kind === 'build' ? 'passingBuild' : 'passingTest';
  const failKey = kind === 'build' ? 'failingBuild' : 'failingTest';
  const unresolvedKey = kind === 'build' ? 'unresolvedBuilds' : 'unresolvedTests';

  if (slot.ok) {
    if (totalUnresolved === 0) return;
    const passCmd = flattenDisplayAnchor(redactDisplayAnchor(slot.command || ''), 48);
    if (passCmd) parts.push(`${passKey}=${passCmd}`);
    parts.push(formatCompactUnresolvedPart(unresolvedKey, failures, totalUnresolved));
    return;
  }

  const failCmd = flattenDisplayAnchor(redactDisplayAnchor(slot.command || kind), 48);
  const failErr = flattenDisplayAnchor(
    redactDisplayAnchor(firstNonEmptyLine(slot.failureExcerpt) || slot.summary || ''),
    72
  );
  parts.push(failErr ? `${failKey}=${failCmd}: ${failErr}` : `${failKey}=${failCmd}`);
  if (totalUnresolved > 1) {
    const distinct = failures.filter((f) => !slotMatchesFailure(slot, f));
    parts.push(
      formatCompactUnresolvedPart(
        unresolvedKey,
        distinct.length > 0 ? distinct : failures,
        totalUnresolved
      )
    );
  }
}

export function buildCompactCommand(brief: HandoffBriefDTO, lang: UILocale): string {
  const parts: string[] = [];
  if (brief.sessionId) {
    parts.push(`ctx_resume(${flattenDisplayAnchor(redactDisplayAnchor(brief.sessionId), 64)})`);
  }
  appendCompactSlotParts('test', brief.checkpoint?.lastTest, parts);
  appendCompactSlotParts('build', brief.checkpoint?.lastBuild, parts);
  if (brief.branch) {
    parts.push(`branch=${flattenDisplayAnchor(redactDisplayAnchor(brief.branch), 64)}`);
  }
  if (brief.checkpoint?.modifiedFiles?.length) {
    const safeFiles = brief.checkpoint.modifiedFiles
      .slice(0, 6)
      .map((f) => flattenDisplayAnchor(redactDisplayAnchor(f), 64))
      .filter(Boolean);
    if (safeFiles.length > 0) parts.push(`files=${safeFiles.join(',')}`);
  }
  const prefix = lang === 'zh'
    ? '/compact 保留红线约束、已改文件、失败报错与待办，压缩后使用 ctx_resume 恢复'
    : '/compact preserve constraints, modified files, failing checks & open tasks, then recover via ctx_resume';
  const suffix = parts.length > 0 ? ` [${parts.join(' | ')}]` : '';
  const limit = 600;
  const partial = needsPreviewNote(brief, true) || Array.from(prefix + suffix).length > limit;
  const command = prefix + (partial ? ` ${previewNote(lang)}` : '') + suffix;
  const runes = Array.from(command);
  return runes.length <= limit ? command : runes.slice(0, limit - 2).join('') + '…]';
}
