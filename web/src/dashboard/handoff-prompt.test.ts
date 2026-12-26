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
    expect(out).not.toContain('agy-dart resume');
    expect(out).toContain("ctx_resume(sessionId='sess-123')");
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
});
