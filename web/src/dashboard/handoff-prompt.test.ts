import { describe, expect, it } from 'vitest';
import type { HandoffBriefDTO } from '../generated/api-contract';
import {
  buildCompactCommand,
  buildSemanticHandoffPrompt,
  formatSemanticPrompt,
  type SemanticPromptInput,
} from './handoff-prompt';

interface GoldenCase {
  name: string;
  input: SemanticPromptInput;
  want: string;
}

async function loadSharedGoldenCases(): Promise<GoldenCase[]> {
  const fsSpecifier = 'node:fs';
  const pathSpecifier = 'node:path';
  const fsMod = (await import(/* @vite-ignore */ fsSpecifier)) as {
    existsSync: (p: string) => boolean;
    readFileSync: (file: string, encoding: 'utf8') => string;
  };
  const pathMod = (await import(/* @vite-ignore */ pathSpecifier)) as {
    resolve: (...parts: string[]) => string;
  };
  const cwd = (globalThis as unknown as { process: { cwd: () => string } }).process.cwd();
  const candidates = [
    pathMod.resolve(cwd, '../internal/handoff/testdata/prompt_golden.json'),
    pathMod.resolve(cwd, 'internal/handoff/testdata/prompt_golden.json'),
  ];
  const fixturePath = candidates.find((p) => fsMod.existsSync(p)) ?? candidates[0]!;
  return JSON.parse(fsMod.readFileSync(fixturePath, 'utf8')) as GoldenCase[];
}

describe('Go <-> TS handoff-prompt golden parity', () => {
  it('matches Go FormatSemanticPrompt character-for-character on every shared golden case', async () => {
    const cases = await loadSharedGoldenCases();
    expect(cases.length).toBeGreaterThanOrEqual(4);
    for (const tc of cases) {
      expect(formatSemanticPrompt(tc.input), `golden case: ${tc.name}`).toBe(tc.want);
    }
  });

  it('buildSemanticHandoffPrompt delegates to canonical 4-section format with rules', () => {
    const brief: HandoffBriefDTO = {
      sessionId: 'sess-123',
      workspace: '/repo',
      branch: 'feat/typed-ui-rewrite',
      gitDiffStat: '',
      stallContext: null,
      markdown: '# brief',
      summary: 'summary',
      openTasks: ['Verify CSS'],
      userConstraints: [],
      redactedSecrets: 0,
      truncated: false,
      checkpoint: {
        worktree: '/repo',
        modifiedFiles: ['web/src/dashboard/styles/palettes.css'],
        modifiedFileCount: 1,
        lastTest: null,
        lastBuild: null,
      },
      recentSources: [
        {
          id: 'src-9',
          label: 'build log',
          kind: 'log',
          bytesTotal: 100,
          chunkCount: 1,
          createdAt: '2026-12-09T16:00:00Z',
        },
      ],
    };
    const out = buildSemanticHandoffPrompt(brief, 'zh', { mode: 'partner', custom: '' });
    expect(out).toContain('伙伴，请为新窗口写一份可直接使用的 Markdown 交接单');
    expect(out).toContain('执行规则：');
    expect(out).toContain('- 检查点 Session：`sess-123`');
    expect(out).toContain('- 索引句柄：`src-9` (build log)');
  });

  it('buildCompactCommand formats zh and en single-line commands', () => {
    const brief: HandoffBriefDTO = {
      sessionId: 'sess-42',
      workspace: '/repo',
      branch: 'main',
      gitDiffStat: '',
      stallContext: null,
      markdown: '',
      summary: '',
      openTasks: [],
      userConstraints: [],
      redactedSecrets: 0,
      truncated: false,
      checkpoint: {
        worktree: '/repo',
        modifiedFiles: ['a.go'],
        modifiedFileCount: 1,
        lastTest: { command: 'go test ./...', ok: false, outcome: 'fail', exitCode: 1, at: '2026-12-09T16:00:00Z', summary: 'fail' },
        lastBuild: null,
      },
      recentSources: [],
    };
    expect(buildCompactCommand(brief, 'en')).toContain('failingTest=go test ./...');
    expect(buildCompactCommand(brief, 'zh')).toContain('ctx_resume(sess-42)');
  });

  it('keeps the recovery route and failing check visible when only a preview fits', () => {
    const brief: HandoffBriefDTO = {
      sessionId: 'preview', workspace: '/repo', branch: 'main', gitDiffStat: '',
      stallContext: null, markdown: '', summary: '', truncated: false, redactedSecrets: 0,
      openTasks: ['one', 'two', 'three', 'four', 'five'],
      userConstraints: ['private_constraint_do_not_copy'], recentSources: [],
      checkpoint: {
        worktree: '/repo', modifiedFiles: Array(6).fill('长'.repeat(80)), modifiedFileCount: 7,
        lastTest: { command: 'node bad.cjs', ok: false, outcome: 'fail', exitCode: 1, at: '', summary: 'ERR_731' },
        lastBuild: null,
      },
    };
    for (const lang of ['en', 'zh'] as const) {
      const compact = buildCompactCommand(brief, lang);
      const prompt = buildSemanticHandoffPrompt(brief, lang, { mode: 'partner', custom: '' });
      for (const copy of [compact, prompt]) {
        expect(copy).toContain('task.md');
        expect(copy).toContain('ctx_resume');
        expect(copy).toContain('ERR_731');
        expect(copy).not.toContain('private_constraint_do_not_copy');
      }
      expect(Array.from(compact).length).toBeLessThanOrEqual(600);
      expect(compact).toContain('ctx_resume(preview)');
    }
  });

  it('preserves passing check and surfaces unresolved failures on lastTest and lastBuild in en and zh', () => {
    const brief: HandoffBriefDTO = {
      sessionId: 'sess-unresolved',
      workspace: '/repo',
      branch: 'fix/b4',
      gitDiffStat: '',
      stallContext: null,
      markdown: '',
      summary: '',
      openTasks: [],
      userConstraints: [],
      redactedSecrets: 0,
      truncated: false,
      checkpoint: {
        worktree: '/repo',
        modifiedFiles: [],
        modifiedFileCount: 0,
        lastTest: {
          ok: true,
          outcome: 'pass',
          exitCode: 0,
          command: 'node good.cjs',
          unresolvedCount: 1,
          unresolvedFailures: [
            {
              command: 'node bad.cjs',
              failureExcerpt: '\n  ERR_731  \nsecond line',
              exitCode: 7,
              sourceId: 'src-bad-1',
            },
          ],
          at: '2026-12-26T09:00:00Z',
        },
        lastBuild: {
          ok: true,
          outcome: 'pass',
          exitCode: 0,
          command: 'go build ./cmd/ok',
          unresolvedCount: 2,
          unresolvedFailures: [
            {
              kind: 'build',
              command: 'go build ./cmd/broken',
              failureExcerpt: 'undefined: FooBar',
              exitCode: 2,
            },
          ],
          at: '2026-12-26T09:01:00Z',
        },
      },
      recentSources: [],
    };

    const enPrompt = buildSemanticHandoffPrompt(brief, 'en', { mode: 'none', custom: '' });
    expect(enPrompt).toContain('- Test PASS — `node good.cjs`');
    expect(enPrompt).toContain('- Test FAIL — `node bad.cjs` — ERR_731 (1 unresolved) — [sourceId: `src-bad-1`]');
    expect(enPrompt).not.toContain('Test FAIL — `node good.cjs`');
    expect(enPrompt).toContain('- Build PASS — `go build ./cmd/ok`');
    expect(enPrompt).toContain(
      '- Build FAIL — `go build ./cmd/broken` — undefined: FooBar (2 unresolved; +1 more unresolved; recover via ctx_resume)'
    );

    const zhPrompt = buildSemanticHandoffPrompt(brief, 'zh', { mode: 'none', custom: '' });
    expect(zhPrompt).toContain('- 测试通过 — `node good.cjs`');
    expect(zhPrompt).toContain('- 测试失败 — `node bad.cjs` — ERR_731（未解决 1 项） — [sourceId: `src-bad-1`]');
    expect(zhPrompt).not.toContain('测试失败 — `node good.cjs`');
    expect(zhPrompt).toContain('- 构建通过 — `go build ./cmd/ok`');
    expect(zhPrompt).toContain(
      '- 构建失败 — `go build ./cmd/broken` — undefined: FooBar（未解决 2 项；另 1 项未解决，调用 ctx_resume 恢复）'
    );

    const enCompact = buildCompactCommand(brief, 'en');
    expect(enCompact).toContain('passingTest=node good.cjs');
    expect(enCompact).toContain('unresolvedTests=1(node bad.cjs: ERR_731)');
    expect(enCompact).not.toContain('failingTest=node good.cjs');
    expect(enCompact).toContain('passingBuild=go build ./cmd/ok');
    expect(enCompact).toContain('unresolvedBuilds=2(go build ./cmd/broken: undefined: FooBar; +1 more)');

    const zhCompact = buildCompactCommand(brief, 'zh');
    expect(zhCompact).toContain('passingTest=node good.cjs');
    expect(zhCompact).toContain('unresolvedTests=1(node bad.cjs: ERR_731)');
    expect(zhCompact).toContain('ctx_resume(sess-unresolved)');
  });

  it('surfaces count-only omitted unresolved failures with ctx_resume recovery and redacts secrets', () => {
    const secret = 'sk-ant-api03-123456789012345678901234567890';
    const brief: HandoffBriefDTO = {
      sessionId: 'sess-omitted',
      workspace: '/repo',
      branch: 'main',
      gitDiffStat: '',
      stallContext: null,
      markdown: '',
      summary: '',
      openTasks: [],
      userConstraints: [],
      redactedSecrets: 0,
      truncated: false,
      checkpoint: {
        worktree: '/repo',
        modifiedFiles: [],
        modifiedFileCount: 0,
        lastTest: {
          ok: true,
          outcome: 'pass',
          exitCode: 0,
          command: 'node good.cjs',
          unresolvedCount: 3,
          unresolvedFailures: [],
          previousFailure: {
            command: 'node omitted.cjs',
            sourceId: 'src-omit-7',
          },
          at: '2026-12-26T09:00:00Z',
        },
        lastBuild: {
          ok: false,
          outcome: 'fail',
          exitCode: 1,
          command: `go build -ldflags=${secret}`,
          failureExcerpt: `leaked=${secret}`,
          unresolvedCount: 2,
          unresolvedFailures: [
            {
              kind: 'build',
              command: 'go build ./other',
              failureExcerpt: `token=${secret}`,
            },
          ],
          at: '2026-12-26T09:01:00Z',
        },
      },
      recentSources: [],
    };

    const enPrompt = buildSemanticHandoffPrompt(brief, 'en', { mode: 'none', custom: '' });
    expect(enPrompt).toContain('- Test PASS — `node good.cjs`');
    expect(enPrompt).toContain(
      '- Test FAIL — 3 unresolved failure(s) omitted; recover via ctx_resume — [sourceId: `src-omit-7`]'
    );
    expect(enPrompt).not.toContain('Test FAIL — `node good.cjs`');
    expect(enPrompt).toContain('- Build FAIL — `go build -ldflags=[REDACTED:ANTHROPIC_KEY]`');
    expect(enPrompt).toContain('`go build ./other` — token=[REDACTED:ANTHROPIC_KEY]');
    expect(enPrompt).toContain('2 unresolved');
    expect(enPrompt).not.toContain(secret);

    const zhPrompt = buildSemanticHandoffPrompt(brief, 'zh', { mode: 'none', custom: '' });
    expect(zhPrompt).toContain('- 测试通过 — `node good.cjs`');
    expect(zhPrompt).toContain(
      '- 测试失败 — 未解决 3 项失败（详情已省略；调用 ctx_resume 恢复） — [sourceId: `src-omit-7`]'
    );
    expect(zhPrompt).not.toContain(secret);

    const enCompact = buildCompactCommand(brief, 'en');
    expect(enCompact).toContain('passingTest=node good.cjs');
    expect(enCompact).toContain('unresolvedTests=3');
    expect(enCompact).toContain('ctx_resume');
    expect(enCompact).toContain(
      'failingBuild=go build -ldflags=[REDACTED:ANTHROPIC_KEY]: leaked=[REDACTED:ANTHROPIC_KEY]'
    );
    expect(enCompact).toContain('unresolvedBuilds=2(go build ./other: token=[REDACTED:ANTHROPIC_KEY]; +1 more)');
    expect(enCompact).not.toContain(secret);

    const directFailCompact = buildCompactCommand(
      {
        ...brief,
        sessionId: 'conv-A',
        checkpoint: {
          worktree: '/repo',
          modifiedFiles: [],
          modifiedFileCount: 0,
          lastTest: {
            ok: false,
            outcome: 'fail',
            exitCode: 7,
            command: 'node bad.cjs',
            failureExcerpt: 'ERR_731\nstack trace',
            at: '2026-12-26T09:02:00Z',
          },
          lastBuild: null,
        },
      },
      'en'
    );
    expect(directFailCompact).toContain('failingTest=node bad.cjs: ERR_731');
  });

  it('attaches unresolved badge at most once per slot across pass, prepended fail, and matched fail lists', () => {
    const countOf = (haystack: string, needle: string): number => haystack.split(needle).length - 1;
    const base: HandoffBriefDTO = {
      sessionId: 'sess-badge-once',
      workspace: '/repo',
      branch: 'main',
      gitDiffStat: '',
      stallContext: null,
      markdown: '',
      summary: '',
      openTasks: [],
      userConstraints: [],
      redactedSecrets: 0,
      truncated: false,
      checkpoint: {
        worktree: '/repo',
        modifiedFiles: [],
        modifiedFileCount: 0,
        lastTest: {
          ok: true,
          outcome: 'pass',
          exitCode: 0,
          command: 'node ok.cjs',
          unresolvedCount: 3,
          unresolvedFailures: [
            { command: 'node f1.cjs', failureExcerpt: 'ERR_1', sourceId: 'src-1' },
            { command: 'node f2.cjs', failureExcerpt: 'ERR_2', sourceId: 'src-2' },
          ],
          at: '2026-12-26T09:00:00Z',
        },
        lastBuild: {
          ok: false,
          outcome: 'fail',
          exitCode: 2,
          command: 'go build ./cmd/a',
          failureExcerpt: 'BUILD_A',
          sourceId: 'src-a',
          unresolvedCount: 2,
          unresolvedFailures: [
            { kind: 'build', command: 'go build ./cmd/b', failureExcerpt: 'BUILD_B', sourceId: 'src-b' },
          ],
          at: '2026-12-26T09:01:00Z',
        },
      },
      recentSources: [],
    };

    const enPrompt = buildSemanticHandoffPrompt(base, 'en', { mode: 'none', custom: '' });
    expect(enPrompt).toContain(
      '- Test FAIL — `node f1.cjs` — ERR_1 (3 unresolved; +1 more unresolved; recover via ctx_resume) — [sourceId: `src-1`]'
    );
    expect(enPrompt).toContain('- Test FAIL — `node f2.cjs` — ERR_2 — [sourceId: `src-2`]');
    expect(countOf(enPrompt, '3 unresolved')).toBe(1);
    expect(enPrompt).toContain('- Build FAIL — `go build ./cmd/a` — BUILD_A (2 unresolved) — [sourceId: `src-a`]');
    expect(enPrompt).toContain('- Build FAIL — `go build ./cmd/b` — BUILD_B — [sourceId: `src-b`]');
    expect(countOf(enPrompt, '2 unresolved')).toBe(1);

    const zhPrompt = buildSemanticHandoffPrompt(base, 'zh', { mode: 'none', custom: '' });
    expect(countOf(zhPrompt, '未解决 3 项；另 1 项未解决，调用 ctx_resume 恢复')).toBe(1);
    expect(countOf(zhPrompt, '未解决 2 项')).toBe(1);

    const matchedSinglePrompt = buildSemanticHandoffPrompt(
      {
        ...base,
        checkpoint: {
          ...base.checkpoint!,
          lastTest: {
            ok: false,
            outcome: 'fail',
            exitCode: 1,
            checkKey: 'k-only',
            command: 'go test ./pkg/only',
            failureExcerpt: 'ONLY_ERR',
            unresolvedCount: 1,
            unresolvedFailures: [
              { checkKey: 'k-only', command: 'go test ./pkg/only', failureExcerpt: 'ONLY_ERR', sourceId: 'src-only' },
            ],
            at: '2026-12-26T09:02:00Z',
          },
          lastBuild: {
            ok: false,
            outcome: 'fail',
            exitCode: 2,
            checkKey: 'k-b1',
            command: 'go build ./cmd/b1',
            failureExcerpt: 'B1_ERR',
            unresolvedCount: 2,
            unresolvedFailures: [
              { kind: 'build', checkKey: 'k-b1', command: 'go build ./cmd/b1', failureExcerpt: 'B1_ERR' },
              { kind: 'build', checkKey: 'k-b2', command: 'go build ./cmd/b2', failureExcerpt: 'B2_ERR' },
            ],
            at: '2026-12-26T09:03:00Z',
          },
        },
      },
      'en',
      { mode: 'none', custom: '' }
    );
    expect(countOf(matchedSinglePrompt, '`go test ./pkg/only`')).toBe(1);
    expect(matchedSinglePrompt).toContain('- Test FAIL — `go test ./pkg/only` — ONLY_ERR — [sourceId: `src-only`]');
    expect(matchedSinglePrompt).not.toContain('1 unresolved');
    expect(countOf(matchedSinglePrompt, '`go build ./cmd/b1`')).toBe(1);
    expect(matchedSinglePrompt).toContain('- Build FAIL — `go build ./cmd/b1` — B1_ERR (2 unresolved)');
    expect(matchedSinglePrompt).toContain('- Build FAIL — `go build ./cmd/b2` — B2_ERR');
    expect(countOf(matchedSinglePrompt, '2 unresolved')).toBe(1);
  });
});
