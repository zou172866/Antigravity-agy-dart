// @vitest-environment jsdom
import { render } from 'preact';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { FetchLike } from '../shared/api-client';
import { ApiClient } from '../shared/api-client';
import { LANG_STORAGE_KEY } from '../shared/i18n';
import { PALETTE_STORAGE_KEY, THEME_STORAGE_KEY } from '../shared/theme';
import { App } from './components/App';
import { HANDOFF_GREETING_STORAGE_KEY } from './handoff-prompt';
import { mountDashboard } from './main';
import { createDashboardStore, type DashboardStore } from './store';

function jsonResp(data: unknown, status = 200): Response {
  return new Response(JSON.stringify(data), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}

async function flushUi(ms = 25): Promise<void> {
  await new Promise((resolve) => setTimeout(resolve, ms));
  await new Promise((resolve) => setTimeout(resolve, 0));
}

interface CallRecord {
  path: string;
  body: unknown;
}

function createMockBackend(recorded: CallRecord[]): FetchLike {
  return vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const rawUrl = typeof input === 'string' ? input : input.toString();
    const u = new URL(rawUrl, 'http://127.0.0.1:8765');
    let parsedBody: unknown = null;
    if (typeof init?.body === 'string' && init.body) {
      try {
        parsedBody = JSON.parse(init.body);
      } catch {
        parsedBody = init.body;
      }
    }
    recorded.push({ path: u.pathname, body: parsedBody });

    switch (u.pathname) {
      case '/api/stats':
        return jsonResp({
          ok: true,
          scope: u.searchParams.get('scope') || 'conversation',
          sessionId: 'sess-p2-1',
          version: '2.5.0',
          stats: {
            sessionId: 'sess-p2-1',
            calls: 14,
            totalRawBytes: 100_000,
            totalReturnedBytes: 25_000,
            keptOutBytes: 75_000,
            savingsPercent: 75,
            tokensKeptOut: 18_750,
            sourcesCount: 6,
            chunksCount: 42,
            breakdown: {},
          },
          featureRoi: {},
          quota: { available: true, status: 'ok', refreshing: false, fetchedAt: Date.now(), stale: false },
          starPrompt: {
            shouldShow: true,
            state: 'pending',
            lifetimeSavedBytes: 2_500_000,
            milestoneSavedBytes: 1_000_000,
          },
          cutoffBytes: 32768,
          exemptions: ['.png', '.jpg'],
          cliFilter: true,
          readDedup: true,
          paused: false,
        });
      case '/api/doctor':
        return jsonResp({
          ok: true,
          version: '2.5.0',
          doctor: {
            dbPath: 'context.db',
            schemaVersion: '10',
            userVersion: 10,
            integrity: 'ok',
            health: {
              dbSizeBytes: 65536,
              walSizeBytes: 4096,
              pageSize: 4096,
              pageCount: 16,
              freelistPages: 0,
              reclaimableBytes: 0,
              reclaimablePct: 0,
              lastVacuumTs: 0,
            },
          },
          config: {},
          configErr: '',
        });
      case '/api/cache-diag':
        return jsonResp({
          ok: true,
          sessionId: 'sess-p2-1',
          cacheTtlSec: 300,
          estimatedTtlSec: 210,
          watermark: 'high',
          modelProfile: { windowTokens: 200_000 },
        });
      case '/api/watchdog':
        return jsonResp({
          ok: true,
          enabled: true,
          sessions: [
            {
              conversationId: 'sess-p2-1',
              phase: 'TOOL_WAIT',
              subphase: 'exec',
              severity: 'stalled',
              rawSeverity: 'stalled',
              silentSec: 185,
              stalledSec: 180,
              suspectSec: 90,
              progressPct: 100,
              causeId: 'tool_silent',
              incidentKey: 'inc-1',
              updatedTs: 1_700_000_000,
              ackedUntilTs: 0,
              isSubagent: false,
              selfHealed: false,
              convTitle: 'Phase P3 Watchdog',
              cwd: '/repo',
              workspaceLabel: 'agy-dart',
              activeTool: 'run_command',
              activeToolSummary: 'waiting for shell',
              contextTokens: 96_000,
              model: 'gemini-3-pro',
              diagnosis: {
                label: 'Shell command silent',
                tips: ['Check shell stdout/stderr', 'Copy rescue brief to restart'],
              },
              rescue: {
                markdown: '# Rescue Brief\nSession `sess-p2-1` stalled in `run_command`.',
                bytes: 62,
              },
            },
          ],
        });
      case '/api/resume':
        return jsonResp({
          ok: true,
          sessionId: 'sess-p2-1',
          sessionCheckpoint: {
            worktree: '/repo',
            modifiedFiles: ['web/src/dashboard/main.tsx'],
            modifiedFileCount: 1,
            lastTest: {
              command: 'go test ./...',
              ok: true,
              outcome: 'pass',
              exitCode: 0,
            },
            lastBuild: null,
          },
          recentSources: [
            {
              id: 'src-1',
              label: 'src/auth.go',
              kind: 'file',
              bytesTotal: 12_400,
              chunkCount: 3,
              createdAt: '2026-12-09T00:00:00Z',
            },
            {
              id: 'src-empty',
              label: 'logs/empty.log',
              kind: 'file',
              bytesTotal: 512,
              chunkCount: 0,
              createdAt: '2026-12-09T00:00:00Z',
            },
          ],
          recentEvents: [
            {
              seq: 1,
              kind: 'cli_filter',
              key: 'go_test',
              tool: 'run_command',
              path: 'go test ./...',
              sandboxBytes: 40_000,
              returnedBytes: 4_000,
              createdAt: '2026-12-09T00:00:00Z',
            },
          ],
        });
      case '/api/safety-audit':
        return jsonResp({
          ok: true,
          status: 'ok',
          audit: {
            status: 'ok',
            parseStatus: 'ok',
            recognizedLines: 88,
            oversizedLinesSkipped: 0,
            bytesScanned: 16384,
            truncatedRestart: false,
            stage1Total: 12,
            precheckCalls: 420,
            heavyCalls: 2,
            heavyCharsTotal: 40_000,
            rateLimit429Count: 0,
            fallbackEscalationCount: 0,
            nextCursor: { inode: 0, offset: 0, size: 0, modTimeUnix: 0 },
          },
        });
      case '/api/quota':
        return jsonResp({
          ok: true,
          quota: {
            available: true,
            status: 'ok',
            refreshing: false,
            fetchedAt: Date.now(),
            stale: false,
            gemini: {
              fiveHour: {
                id: 'gemini-5h',
                window: '5h',
                remainingFraction: 0.85,
                remainingPct: 85,
                remainingPctExact: 85,
                resetAtMs: Date.now() + 3_600_000,
                level: 'ok',
                disabled: false,
              },
              weekly: {
                id: 'gemini-wk',
                window: 'weekly',
                remainingFraction: 0.92,
                remainingPct: 92,
                remainingPctExact: 92,
                resetAtMs: Date.now() + 86_400_000,
                level: 'ok',
                disabled: false,
              },
            },
          },
        });
      case '/api/version': {
        if (init?.method === 'POST') {
          return jsonResp({
            ok: true,
            status: 'update',
            currentVersion: '2.5.0',
            latestVersion: '2.6.0',
            releaseUrl: 'https://github.com/zou172866/Antigravity-agy-dart/releases/tag/v2.6.0',
          });
        }
        return jsonResp({
          ok: true,
          status: 'up_to_date',
          currentVersion: '2.5.0',
          latestVersion: '2.5.0',
          state: {
            status: 'idle',
            busy: false,
            currentVersion: '2.5.0',
            latestVersion: '2.5.0',
            lastCheckAt: '2026-12-09T00:00:00Z',
            lastError: '',
            restartRequired: false,
          },
        });
      }
      case '/api/auto-update':
        return jsonResp({ ok: true, enabled: true });
      case '/api/update':
        return jsonResp({ ok: true, updated: true, latestVersion: '2.6.0' });
      case '/api/star-prompt':
        return jsonResp({ ok: true, state: 'dismissed' });
      case '/api/search':
        return jsonResp({
          ok: true,
          hits: [
            {
              chunkId: 'chk-1',
              sourceId: 'src-1',
              title: 'Auth Middleware',
              snippet: '...agyDartVerifyToken validated cleanly...',
              rrfScore: 0.912,
              rankBm25: 1,
              rankTrigram: 1,
            },
          ],
          totalMatches: 1,
          returned: 1,
          offset: 0,
          limit: 20,
          hasTruncatedSnippets: false,
          truncatedHits: [false],
        });
      case '/api/source-chunks': {
        const bodyObj = (parsedBody ?? {}) as { sourceId?: string };
        if (bodyObj.sourceId === 'src-empty') {
          return jsonResp({ ok: true, sourceId: 'src-empty', chunks: [] });
        }
        return jsonResp({
          ok: true,
          sourceId: bodyObj.sourceId || 'src-1',
          chunks: [
            {
              chunkId: 'chk-101',
              sourceId: 'src-1',
              chunkIndex: 0,
              title: 'verifyToken()',
              body: 'func verifyToken() bool { return true }',
              bytes: 39,
              kind: 'code',
            },
          ],
        });
      }
      case '/api/remote-notify': {
        const bodyObj = (parsedBody ?? {}) as { action?: string; channel?: string };
        if (bodyObj.action === 'test') {
          return jsonResp({ ok: true, sent: true, channel: bodyObj.channel || 'webhook', latencyMs: 18 });
        }
        return jsonResp({
          ok: true,
          status: {
            enabled: true,
            channel: bodyObj.channel || 'webhook',
            cooldownSec: 120,
            events: ['stall', 'safety_monitor', 'watermark_critical', 'keepalive_exhausted'],
            configured: true,
            urlHint: 'https://example.com/***',
            hasToken: true,
            envLocked: false,
          },
        });
      }
      case '/api/maintenance':
        return jsonResp({ ok: true, reclaimedBytes: 8192, deferred: false });
      case '/api/island-state':
      case '/api/island-stream': {
        const snap = {
          ok: true,
          status: {
            enabled: true,
            hostOnly: false,
            alwaysOnTop: false,
            theme: 'auto',
            palette: 'macaron',
            lang: 'en',
            showQuota: true,
            autoLaunch: false,
          },
          autoFollow: true,
          activeConversationId: 'sess-p2-1',
          activeConversationTitle: 'Phase P2 Dashboard',
          activePhase: 'IDLE',
          isBusy: false,
          hasUsage: true,
          contextTokens: 96_000,
          windowTokens: 200_000,
          contextPct: 48,
          watermark: 'high',
          ttlRemainingSec: 210,
          ttlMaxSec: 300,
          keepalive: { enabled: true, usedCount: 1, maxCount: 3 },
          quota: { available: true, status: 'ok', refreshing: false, fetchedAt: Date.now(), stale: false },
          sessions: [],
        };
        if (u.pathname === '/api/island-stream') {
          return new Response(`event: snapshot\ndata: ${JSON.stringify(snap)}\n\n`, {
            status: 200,
            headers: { 'Content-Type': 'text/event-stream' },
          });
        }
        return jsonResp(snap);
      }
      case '/api/handoff':
        return jsonResp({
          ok: true,
          sessionId: 'sess-p2-1',
          mode: 'brief',
          brief: {
            sessionId: 'sess-p2-1',
            workspace: 'D:/Claude/agy-dart',
            branch: 'feat/typed-ui-rewrite',
            markdown: '# Handoff Snapshot\n- Branch: `feat/typed-ui-rewrite`\n- Status: All checks green',
            summary: 'Phase P2 UI ready',
            truncated: false,
            openTasks: ['Run P2 verify'],
            recentSources: [],
          },
        });
      case '/api/watchdog/action':
      case '/api/popout':
        return jsonResp({ ok: true });
      default:
        return jsonResp({ ok: true });
    }
  });
}

describe('Dashboard v2 Shell & Core Telemetry Bands', () => {
  let root: HTMLElement | null = null;
  let activeStore: DashboardStore | null = null;
  let versionMeta: HTMLMetaElement | null = null;

  afterEach(() => {
    activeStore?.stop();
    activeStore = null;
    if (root) {
      render(null, root);
      root.remove();
      root = null;
    }
    versionMeta?.remove();
    versionMeta = null;
    delete window.apiFetch;
    localStorage.clear();
    document.documentElement.removeAttribute('data-theme');
    document.documentElement.removeAttribute('data-theme-mode');
    document.documentElement.removeAttribute('data-palette');
  });

  function setupHarness(): { calls: CallRecord[]; store: DashboardStore; container: HTMLElement } {
    versionMeta = document.createElement('meta');
    versionMeta.name = 'agy-dart-version';
    versionMeta.content = '2.5.0-test';
    document.head.appendChild(versionMeta);

    const calls: CallRecord[] = [];
    const fetchMock = createMockBackend(calls);
    const client = new ApiClient({ fetchImpl: fetchMock, doc: document });
    const store = createDashboardStore({ api: client, doc: document, storage: localStorage, pollIntervalMs: 60_000 });

    const container = document.createElement('div');
    container.id = 'app';
    document.body.appendChild(container);
    root = container;
    activeStore = store;

    render(<App store={store} />, container);
    store.start();

    return { calls, store, container };
  }

  it('exports working bound window.apiFetch when mountDashboard runs', async () => {
    const fetchMock = vi.fn(async () => jsonResp({ ok: true }));
    const origFetch = globalThis.fetch;
    globalThis.fetch = fetchMock as typeof fetch;
    try {
      root = document.createElement('div');
      document.body.appendChild(root);
      const store = mountDashboard(root);
      activeStore = store;
      expect(typeof window.apiFetch).toBe('function');
      const detached = window.apiFetch!;
      await detached('/api/version', { method: 'GET' });
      expect(fetchMock).toHaveBeenCalled();
    } finally {
      globalThis.fetch = origFetch;
    }
  });

  it('mounts topbar version, 7-chip jump strip, toggles language & appearance with backend calls', async () => {
    const { calls } = setupHarness();
    await flushUi();

    expect(document.getElementById('dashboard-version')?.textContent).toBe('v2.5.0-test');
    const jumpChips = document.querySelectorAll('[data-section-jump-strip] [data-nav-target]');
    expect(jumpChips.length).toBe(7);
    expect(jumpChips[0]?.getAttribute('aria-current')).toBe('true');

    // Language toggle zh -> updates DOM, localStorage, and calls backend endpoints
    const zhBtn = document.getElementById('lang-zh-btn') as HTMLButtonElement;
    zhBtn.click();
    await flushUi();
    expect(zhBtn.classList.contains('is-active')).toBe(true);
    expect(document.documentElement.lang).toBe('zh');
    expect(localStorage.getItem(LANG_STORAGE_KEY)).toBe('zh');
    expect(
      calls.some(
        (c) =>
          c.path === '/api/watchdog/action' &&
          (c.body as { action?: string; lang?: string })?.action === 'setUiLang' &&
          (c.body as { lang?: string })?.lang === 'zh'
      )
    ).toBe(true);

    // Appearance menu -> select sakura + mocha
    (document.getElementById('appearance-menu-btn') as HTMLButtonElement).click();
    await flushUi(2);
    expect(document.getElementById('appearance-menu')).not.toBeNull();

    (document.getElementById('appearance-palette-sakura') as HTMLButtonElement).click();
    await flushUi();
    expect(document.documentElement.getAttribute('data-palette')).toBe('sakura');
    expect(localStorage.getItem(PALETTE_STORAGE_KEY)).toBe('sakura');

    (document.getElementById('appearance-menu-btn') as HTMLButtonElement).click();
    await flushUi(2);
    (document.getElementById('appearance-theme-mocha') as HTMLButtonElement).click();
    await flushUi();
    expect(document.documentElement.getAttribute('data-theme')).toBe('mocha');
    expect(localStorage.getItem(THEME_STORAGE_KEY)).toBe('mocha');

    expect(
      calls.some(
        (c) =>
          c.path === '/api/watchdog/action' &&
          (c.body as { action?: string; themeMode?: string; palette?: string })?.action ===
            'setUiAppearance' &&
          (c.body as { themeMode?: string })?.themeMode === 'mocha' &&
          (c.body as { palette?: string })?.palette === 'sakura'
      )
    ).toBe(true);
    expect(
      calls.some(
        (c) =>
          c.path === '/api/popout' &&
          (c.body as { action?: string; theme?: string; palette?: string })?.action === 'setTheme' &&
          ((c.body as { theme?: string })?.theme === 'light' ||
            (c.body as { theme?: string })?.theme === 'mocha')
      )
    ).toBe(true);
  });

  it('renders Band 1 KV-cache metrics & toggles Handoff drawer open/load/close', async () => {
    setupHarness();
    await flushUi();

    expect(document.getElementById('kv-ctx-pct')?.textContent).toBe('48%');
    expect(document.getElementById('kv-ctx-tokens')?.textContent).toContain('96k / 200k');

    const drawer = document.getElementById('kv-handoff-drawer')!;
    expect(drawer.classList.contains('hidden')).toBe(true);

    (document.getElementById('kv-handoff-btn') as HTMLButtonElement).click();
    await flushUi();
    expect(drawer.classList.contains('hidden')).toBe(false);
    expect(document.getElementById('kv-handoff-preview')?.textContent).toContain('Handoff Snapshot');

    const greetingSelect = document.getElementById('kv-handoff-greeting') as HTMLSelectElement;
    greetingSelect.value = 'wingman';
    greetingSelect.dispatchEvent(new Event('change', { bubbles: true }));
    await flushUi(2);
    expect(localStorage.getItem(HANDOFF_GREETING_STORAGE_KEY)).toContain('wingman');

    (document.getElementById('kv-handoff-close-btn') as HTMLButtonElement).click();
    await flushUi(2);
    expect(drawer.classList.contains('hidden')).toBe(true);
  });

  it('renders Band 1b Safety Audit toggle and Band 2b Savings telemetry', async () => {
    setupHarness();
    await flushUi();

    // Band 1b Safety Audit
    const safetyBody = document.getElementById('safety-details-body')!;
    expect(safetyBody.classList.contains('hidden')).toBe(true);
    expect(document.getElementById('safety-kpi-precheck')?.textContent).toBe('420');
    expect(document.getElementById('safety-kpi-heavy')?.textContent).toBe('2');

    (document.getElementById('safety-details-toggle-btn') as HTMLButtonElement).click();
    await flushUi(2);
    expect(safetyBody.classList.contains('hidden')).toBe(false);

    // Band 2b Savings Breakdown
    expect(document.getElementById('metric-reduction-rate')?.textContent).toBe('75%');
    expect(document.getElementById('metric-tokens-saved')?.textContent).toBe('~19k');
    expect(document.getElementById('metric-data-filtered')?.textContent).toContain('97.7 KB → 24.4 KB');
    expect(document.getElementById('metric-search-chunks')?.textContent).toBe('42');

    // Doctor health status
    expect(document.getElementById('doctor-status')?.textContent).toBe('HEALTHY');
  });

  it('wires Band 2 Stall Watchdog actions and Remote Push Alerts save/test', async () => {
    const { calls } = setupHarness();
    await flushUi();

    expect(document.getElementById('watchdog-card')).not.toBeNull();
    expect(document.getElementById('wd-rescue-box')?.classList.contains('hidden')).toBe(false);
    expect(document.getElementById('wd-cause-title')?.textContent).toContain('Shell command silent');

    (document.getElementById('wd-snooze-btn') as HTMLButtonElement).click();
    (document.getElementById('wd-clear-btn') as HTMLButtonElement).click();
    await flushUi();

    expect(
      calls.some(
        (c) => c.path === '/api/watchdog/action' && (c.body as { action?: string })?.action === 'snooze'
      )
    ).toBe(true);
    expect(
      calls.some(
        (c) => c.path === '/api/watchdog/action' && (c.body as { action?: string })?.action === 'markIdle'
      )
    ).toBe(true);

    const details = document.getElementById('remote-notify-details') as HTMLDetailsElement;
    details.open = true;
    (document.getElementById('rn-enable-btn') as HTMLButtonElement).click();
    const urlInput = document.getElementById('rn-url-input') as HTMLInputElement;
    urlInput.value = 'https://hooks.example.test/notify';
    urlInput.dispatchEvent(new Event('input', { bubbles: true }));
    await flushUi(5);

    (document.getElementById('rn-save-btn') as HTMLButtonElement).click();
    await flushUi();
    expect(calls.some((c) => c.path === '/api/remote-notify' && (c.body as { action?: string })?.action === 'save')).toBe(true);

    (document.getElementById('rn-test-btn') as HTMLButtonElement).click();
    await flushUi();
    expect(calls.some((c) => c.path === '/api/remote-notify' && (c.body as { action?: string })?.action === 'test')).toBe(true);
    expect(document.getElementById('rn-status-msg')?.textContent).toContain('webhook');
  });

  it('wires Band 3 Search Inspector, Source Chunks viewer with empty fallback, and Scope Purge', async () => {
    const { calls } = setupHarness();
    await flushUi();

    const searchInput = document.getElementById('search-input') as HTMLInputElement;
    searchInput.value = 'agyDartVerifyToken';
    searchInput.dispatchEvent(new Event('input', { bubbles: true }));
    await flushUi(2);

    const submitBtn = document.getElementById('search-submit-btn') as HTMLButtonElement;
    expect(submitBtn.dataset.testid).toBe('search-submit');
    submitBtn.click();
    await flushUi();

    expect(document.querySelectorAll('#search-results .result-item').length).toBe(1);
    expect(document.getElementById('search-results')?.textContent).toContain('Auth Middleware');

    // Clicking recent source loads chunks via /api/source-chunks
    const srcBtn = document.querySelector('[data-source-id="src-1"]') as HTMLButtonElement;
    expect(srcBtn).not.toBeNull();
    srcBtn.click();
    await flushUi();
    expect(calls.some((c) => c.path === '/api/source-chunks')).toBe(true);
    expect(document.getElementById('search-results')?.textContent).toContain('verifyToken()');

    // Empty chunks fallback re-runs executeSearch()
    const emptyBtn = document.querySelector('[data-source-id="src-empty"]') as HTMLButtonElement;
    emptyBtn.click();
    await flushUi();
    expect(calls.filter((c) => c.path === '/api/search').length).toBeGreaterThanOrEqual(2);
    expect(document.getElementById('search-results')?.textContent).toContain('Auth Middleware');

    (document.getElementById('purge-btn') as HTMLButtonElement).click();
    await flushUi();
    expect(calls.some((c) => c.path === '/api/purge')).toBe(true);
  });

  it('wires Band 4 Exemptions & Cutoff, Band 5 Gates & Health, Star Banner, and Version Updates', async () => {
    const { calls } = setupHarness();
    await flushUi();

    // Star banner action
    expect(document.getElementById('star-milestone-banner')).not.toBeNull();
    (document.getElementById('star-banner-dismiss-btn') as HTMLButtonElement).click();
    await flushUi();
    expect(calls.some((c) => c.path === '/api/star-prompt')).toBe(true);
    expect(document.getElementById('star-milestone-banner')).toBeNull();

    // Version check & Update Now + Auto-Update
    (document.getElementById('version-check-btn') as HTMLButtonElement).click();
    await flushUi();
    const updateBtn = document.getElementById('version-update') as HTMLButtonElement;
    expect(updateBtn).not.toBeNull();
    updateBtn.click();
    await flushUi();
    expect(calls.some((c) => c.path === '/api/update')).toBe(true);

    const autoBtn = document.getElementById('auto-update-install-btn') as HTMLButtonElement;
    autoBtn.click();
    await flushUi();
    expect(calls.some((c) => c.path === '/api/auto-update')).toBe(true);
    expect(autoBtn.getAttribute('data-enabled')).toBe('1');

    // Band 4 Exemptions & Cutoff
    const cutoffSelect = document.getElementById('cutoff-select') as HTMLSelectElement;
    cutoffSelect.value = '65536';
    cutoffSelect.dispatchEvent(new Event('change', { bubbles: true }));
    await flushUi();
    expect(calls.some((c) => c.path === '/api/cutoff')).toBe(true);

    const minCtxInput = document.getElementById('ka-min-ctx-pct-input') as HTMLInputElement;
    minCtxInput.value = '20';
    minCtxInput.dispatchEvent(new Event('change', { bubbles: true }));
    await flushUi(2);
    expect(localStorage.getItem('agy-dart-warm-min-ctx-pct')).toBe('20');

    const newExtInput = document.getElementById('new-exempt-input') as HTMLInputElement;
    newExtInput.value = 'proto';
    newExtInput.dispatchEvent(new Event('input', { bubbles: true }));
    await flushUi(5);
    (document.getElementById('add-exempt-btn') as HTMLButtonElement).click();
    await flushUi();
    expect(calls.some((c) => c.path === '/api/exemptions')).toBe(true);

    // Band 5 Gates & Storage Health
    const cliBtn = document.getElementById('toggle-cli-filter-btn') as HTMLButtonElement;
    expect(cliBtn.getAttribute('data-enabled')).toBe('1');
    cliBtn.click();
    await flushUi();
    expect(cliBtn.getAttribute('data-enabled')).toBe('0');
    expect(calls.some((c) => c.path === '/api/cli-filter')).toBe(true);

    const dedupBtn = document.getElementById('toggle-read-dedup-btn') as HTMLButtonElement;
    expect(dedupBtn.getAttribute('data-enabled')).toBe('1');
    dedupBtn.click();
    await flushUi();
    expect(dedupBtn.getAttribute('data-enabled')).toBe('0');
    expect(calls.some((c) => c.path === '/api/read-dedup')).toBe(true);

    (document.getElementById('vacuum-btn') as HTMLButtonElement).click();
    await flushUi();
    expect(calls.some((c) => c.path === '/api/maintenance' && (c.body as { action?: string })?.action === 'vacuum')).toBe(true);
  });

  it('hydrates Global Warm from /api/watchdog, skips duplicate writes, and protects against stale polls', async () => {
    let serverGlobalMax = 5;
    let resolveDelayedAction!: () => void;
    let delayNextGlobalAction = false;

    const calls: CallRecord[] = [];
    const baseFetch = createMockBackend(calls);
    const wrappedFetch = async (input: RequestInfo | URL, init?: RequestInit): Promise<Response> => {
      const url = typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url;
      const path = new URL(url, 'http://127.0.0.1').pathname;
      const body = init?.body ? (JSON.parse(String(init.body)) as Record<string, unknown>) : undefined;
      if (path === '/api/watchdog') {
        calls.push({ path, body });
        return jsonResp({
          ok: true,
          enabled: true,
          globalTtlKeepaliveMaxCount: serverGlobalMax,
          sessions: [],
        });
      }
      if (path === '/api/watchdog/action' && body?.action === 'setGlobalKeepalive') {
        calls.push({ path, body });
        const nextMax = Number(body.maxCount ?? 0);
        if (delayNextGlobalAction) {
          delayNextGlobalAction = false;
          return new Promise<Response>((resolve) => {
            resolveDelayedAction = () => {
              serverGlobalMax = nextMax;
              resolve(jsonResp({ ok: true, action: 'setGlobalKeepalive', globalTtlKeepaliveMaxCount: nextMax }));
            };
          });
        }
        serverGlobalMax = nextMax;
        return jsonResp({ ok: true, action: 'setGlobalKeepalive', globalTtlKeepaliveMaxCount: nextMax });
      }
      return baseFetch(input, init);
    };

    const client = new ApiClient({ fetchImpl: wrappedFetch, doc: document });
    const store = createDashboardStore({ api: client, doc: document, storage: localStorage, pollIntervalMs: 60_000 });
    const container = document.createElement('div');
    container.id = 'app';
    document.body.appendChild(container);
    root = container;
    activeStore = store;
    render(<App store={store} />, container);
    store.start();

    // Before initial hydration completes, the select is disabled and setGlobalKeepalive is ignored.
    const selBefore = document.getElementById('kv-global-keepalive-select') as HTMLSelectElement;
    expect(selBefore.disabled).toBe(true);
    await store.setGlobalKeepalive(0);
    expect(
      calls.filter(
        (c) => c.path === '/api/watchdog/action' && (c.body as { action?: string })?.action === 'setGlobalKeepalive'
      ).length
    ).toBe(0);

    await flushUi();
    expect(store.getState().globalKeepaliveHydrated).toBe(true);
    expect(store.getState().globalKeepaliveMax).toBe(5);
    expect((document.getElementById('kv-global-keepalive-select') as HTMLSelectElement).disabled).toBe(false);
    expect((document.getElementById('kv-global-keepalive-select') as HTMLSelectElement).value).toBe('5');

    // Duplicate write of the current value is skipped.
    await store.setGlobalKeepalive(5);
    expect(
      calls.filter(
        (c) => c.path === '/api/watchdog/action' && (c.body as { action?: string })?.action === 'setGlobalKeepalive'
      ).length
    ).toBe(0);

    // While a Global Warm update is in flight, a stale /api/watchdog poll returning 5 must not revert 10.
    delayNextGlobalAction = true;
    const inflight = store.setGlobalKeepalive(10);
    expect(store.getState().globalKeepaliveMax).toBe(10);
    await store.refreshAll(false);
    expect(store.getState().globalKeepaliveMax).toBe(10);
    resolveDelayedAction();
    await inflight;
    expect(store.getState().globalKeepaliveMax).toBe(10);
  });

  it('handles Go watermark/safety statuses, validates releaseUrl/status, and rolls back Global Warm HTTP 500', async () => {
    const calls: CallRecord[] = [];
    const baseFetch = createMockBackend(calls);
    const wrappedFetch = async (input: RequestInfo | URL, init?: RequestInit): Promise<Response> => {
      const url = typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url;
      const path = new URL(url, 'http://127.0.0.1').pathname;
      const body = init?.body ? (JSON.parse(String(init.body)) as Record<string, unknown>) : undefined;
      if (path === '/api/island-state') {
        return jsonResp({
          ok: true,
          status: { ok: true, alwaysOnTop: false, alwaysOnTopSupported: false, popoutUrl: '', windowTitle: 'x', showQuota: true, hostOnly: true, autoLaunch: false, prefsSeq: 0, focusSeq: 0 },
          autoFollow: true, activeConversationId: 'c1', activeConversationTitle: 'c1', activePhase: 'IDLE', isBusy: false,
          hasUsage: true, contextTokens: 140000, windowTokens: 200000, contextPct: 70, watermark: 'warn',
          ttlRemainingSec: 120, ttlMaxSec: 300, keepalive: { enabled: false, usedCount: 0, maxCount: 1 }, quota: {}, sessions: [],
        });
      }
      if (path === '/api/safety-audit') {
        return jsonResp({
          ok: true,
          status: '429_avalanche',
          audit: { status: '429_avalanche', parseStatus: 'recognized', recognizedLines: 10, oversizedLinesSkipped: 0, bytesScanned: 1024, truncatedRestart: false, stage1Total: 5, precheckCalls: 4, heavyCalls: 3, heavyCharsTotal: 9000, rateLimit429Count: 2, fallbackEscalationCount: 1, nextCursor: { offset: 1024, size: 1024, modTimeUnix: 1 } },
        });
      }
      if (path === '/api/watchdog') {
        return jsonResp({ ok: true, enabled: true, sessions: [] });
      }
      if (path === '/api/version') {
        return jsonResp({
          ok: true,
          status: 'current',
          currentVersion: '2.0.0',
          latestVersion: '1.22.2',
          releaseUrl: 'javascript:alert(1)',
        });
      }
      if (path === '/api/watchdog/action' && body?.action === 'setGlobalKeepalive') {
        return new Response(JSON.stringify({ ok: false, error: 'boom' }), { status: 500 });
      }
      return baseFetch(input, init);
    };

    const client = new ApiClient({ fetchImpl: wrappedFetch, doc: document });
    const store = createDashboardStore({ api: client, doc: document, storage: localStorage, pollIntervalMs: 60_000 });
    const container = document.createElement('div');
    container.id = 'app';
    document.body.appendChild(container);
    root = container;
    activeStore = store;
    render(<App store={store} />, container);
    store.start();
    await flushUi();

    expect(document.getElementById('kv-watermark-badge')?.className).toContain('is-warn');
    expect(document.getElementById('safety-status-badge')?.className).toContain('is-danger');
    expect(document.getElementById('github-star-link')?.getAttribute('href')).toBe(
      'https://github.com/zou172866/Antigravity-agy-dart'
    );
    expect(document.getElementById('version-update')).toBeNull();
    expect(document.querySelector('#version-update-banner a')).toBeNull();
    expect(store.getState().globalKeepaliveHydrated).toBe(false);
    expect((document.getElementById('kv-global-keepalive-select') as HTMLSelectElement).disabled).toBe(true);

    // Hydrate with a real number, then verify HTTP 500 rolls back optimistic update.
    const api500 = new ApiClient({
      fetchImpl: async (input, init) => {
        const url = typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url;
        const path = new URL(url, 'http://127.0.0.1').pathname;
        if (path === '/api/watchdog') {
          return jsonResp({ ok: true, enabled: true, globalTtlKeepaliveMaxCount: 3, sessions: [] });
        }
        return wrappedFetch(input, init);
      },
      doc: document,
    });
    const store2 = createDashboardStore({ api: api500, doc: document, storage: localStorage, pollIntervalMs: 60_000 });
    await store2.refreshAll(false);
    expect(store2.getState().globalKeepaliveHydrated).toBe(true);
    expect(store2.getState().globalKeepaliveMax).toBe(3);
    await store2.setGlobalKeepalive(7);
    expect(store2.getState().globalKeepaliveMax).toBe(3);
    store2.stop();
  });

  it('invalidates cached handoff brief on manual switch, auto-follow switch, and delayed A responses', async () => {
    const copied: string[] = [];
    const origClipboard = navigator.clipboard;
    Object.defineProperty(navigator, 'clipboard', {
      configurable: true,
      value: {
        writeText: async (text: string) => {
          copied.push(text);
        },
      },
    });

    try {
      const baseCalls: CallRecord[] = [];
      const baseFetch = createMockBackend(baseCalls);
      let activeConv = 'conv-A';
      let autoFollow = true;
      const handoffRequestedSessions: string[] = [];
      let delayHandoffA: (() => void) | null = null;
      let holdNextA = false;
      const sseControl: { push: (() => void) | null } = { push: null };

      const makeIslandSnap = () => ({
        ok: true,
        status: {
          enabled: true,
          hostOnly: false,
          alwaysOnTop: false,
          theme: 'auto',
          palette: 'macaron',
          lang: 'en',
          showQuota: true,
          autoLaunch: false,
        },
        autoFollow,
        activeConversationId: activeConv,
        activeConversationTitle: `Title ${activeConv}`,
        activePhase: 'IDLE',
        isBusy: false,
        hasUsage: true,
        contextTokens: 50_000,
        windowTokens: 200_000,
        contextPct: 25,
        watermark: 'ok',
        ttlRemainingSec: 240,
        ttlMaxSec: 300,
        keepalive: { enabled: true, usedCount: 0, maxCount: 3 },
        quota: {
          available: true,
          status: 'ok',
          refreshing: false,
          fetchedAt: Date.now(),
          stale: false,
        },
        sessions: [],
      });

      const makeBrief = (sid: string, marker: string) => ({
        ok: true,
        sessionId: sid,
        mode: 'brief',
        brief: {
          sessionId: sid,
          workspace: `D:/work/${sid}`,
          branch: `branch-${sid}`,
          markdown: `# Handoff ${sid}\n- Marker: ${marker}`,
          summary: `summary-${sid}`,
          truncated: false,
          openTasks: [`Finish ${sid}`],
          recentSources: [],
        },
      });

      const customFetch: FetchLike = async (input, init) => {
        const url =
          typeof input === 'string'
            ? input
            : input instanceof URL
              ? input.toString()
              : input.url;
        const u = new URL(url, 'http://127.0.0.1');
        let bodyObj: Record<string, unknown> = {};
        if (init?.body && typeof init.body === 'string') {
          try {
            bodyObj = JSON.parse(init.body) as Record<string, unknown>;
          } catch {
            // ignore
          }
        }
        if (u.pathname === '/api/island-state' || u.pathname === '/api/island-stream') {
          if (u.pathname === '/api/island-stream') {
            const encoder = new TextEncoder();
            const stream = new ReadableStream<Uint8Array>({
              start(controller) {
                const send = () => {
                  try {
                    controller.enqueue(
                      encoder.encode(`event: snapshot\ndata: ${JSON.stringify(makeIslandSnap())}\n\n`)
                    );
                  } catch {
                    // stream already closed
                  }
                };
                sseControl.push = send;
                send();
                init?.signal?.addEventListener('abort', () => {
                  try {
                    controller.close();
                  } catch {
                    // ignore
                  }
                });
              },
            });
            return new Response(stream, {
              status: 200,
              headers: { 'Content-Type': 'text/event-stream' },
            });
          }
          return jsonResp(makeIslandSnap());
        }
        if (u.pathname === '/api/stats') {
          return jsonResp({
            ok: true,
            sessionId: activeConv,
            totals: {
              events: 1,
              rawBytes: 1000,
              keptOutBytes: 250,
              savingsBytes: 750,
              savingsRate: 75,
              estimatedTokensSaved: 187,
              sources: 1,
              chunks: 1,
            },
            byFeature: {},
          });
        }
        if (u.pathname === '/api/cache-diagnostics') {
          return jsonResp({ ok: true, sessionId: activeConv, summary: {} });
        }
        if (u.pathname === '/api/handoff') {
          const sid = String(bodyObj.sessionId || '');
          handoffRequestedSessions.push(sid);
          if (sid === 'conv-A' && holdNextA) {
            holdNextA = false;
            await new Promise<void>((resolve) => {
              delayHandoffA = resolve;
            });
          }
          const marker =
            sid === 'conv-A' ? 'BRIEF-A' : sid === 'conv-B' ? 'BRIEF-B' : `BRIEF-${sid}`;
          return jsonResp(makeBrief(sid, marker));
        }
        return baseFetch(input, init);
      };

      const client = new ApiClient({ fetchImpl: customFetch, doc: document });
      const store = createDashboardStore({
        api: client,
        doc: document,
        storage: localStorage,
        pollIntervalMs: 60_000,
      });
      activeStore = store;
      await store.refreshAll(false);

      // 1. Manual switch A -> B: open drawer on A, close, select B, reopen without manual refresh.
      await store.toggleHandoffDrawer();
      expect(store.getState().handoffBrief?.markdown).toContain('BRIEF-A');
      store.closeHandoffDrawer();

      autoFollow = false;
      activeConv = 'conv-B';
      await store.selectWatchdogSession('conv-B');
      expect(store.getState().handoffBrief).toBeNull();

      await store.toggleHandoffDrawer();
      expect(store.getState().handoffBrief?.sessionId).toBe('conv-B');
      expect(store.getState().handoffBrief?.markdown).toContain('BRIEF-B');

      copied.length = 0;
      await store.copyHandoffBrief();
      await store.copyHandoffPrompt();
      await store.copyCompactCommand();
      expect(copied).toHaveLength(3);
      expect(copied[0]).toContain('BRIEF-B');
      expect(copied[0]).not.toContain('BRIEF-A');
      expect(copied[1]).toContain("ctx_resume(sessionId='conv-B')");
      expect(copied[1]).not.toContain('conv-A');
      expect(copied[2]).toContain('ctx_resume(conv-B)');
      expect(copied[2]).not.toContain('conv-A');

      // 2. Auto-follow switch B -> C via live SSE island snapshot: popout quick copy and rescue brief must fetch C, never copy B.
      store.closeHandoffDrawer();
      autoFollow = true;
      await store.toggleAutoFollow();
      await flushUi(10);
      activeConv = 'conv-C';
      sseControl.push?.();
      await flushUi(15);
      expect(store.getState().island?.activeConversationId).toBe('conv-C');
      expect(store.getState().handoffBrief).toBeNull();

      copied.length = 0;
      await store.quickCopyPopoutHandoff('brief');
      await store.quickCopyPopoutHandoff('prompt');
      await store.quickCopyPopoutHandoff('compact');
      await store.copyWatchdogRescueBrief();
      expect(copied).toHaveLength(4);
      expect(copied[0]).toContain('BRIEF-conv-C');
      expect(copied[0]).not.toContain('BRIEF-B');
      expect(copied[1]).toContain("ctx_resume(sessionId='conv-C')");
      expect(copied[2]).toContain('ctx_resume(conv-C)');
      expect(copied[3]).toContain('BRIEF-conv-C');

      // 3. Delayed response from A arriving after switching to B must be discarded.
      activeConv = 'conv-A';
      autoFollow = false;
      await store.selectWatchdogSession('conv-A');
      holdNextA = true;
      const pendingA = store.loadHandoffBrief();
      await flushUi(1);
      expect(delayHandoffA).not.toBeNull();

      activeConv = 'conv-B';
      await store.selectWatchdogSession('conv-B');
      // Resolve delayed A response AFTER switching to B.
      delayHandoffA!();
      await pendingA;
      await flushUi(1);

      expect(store.getState().handoffBrief).toBeNull();
      copied.length = 0;
      await store.copyHandoffBrief();
      await store.copyHandoffPrompt();
      await store.copyCompactCommand();
      expect(copied).toHaveLength(3);
      expect(copied[0]).toContain('BRIEF-B');
      expect(copied[0]).not.toContain('BRIEF-A');
      expect(copied[1]).toContain("ctx_resume(sessionId='conv-B')");
      expect(copied[2]).toContain('ctx_resume(conv-B)');
      expect(handoffRequestedSessions).toContain('conv-B');
      expect(handoffRequestedSessions).toContain('conv-C');

      // 4. Switching B -> C in the microtask between /api/handoff resolving and clipboard dispatch must abort copy.
      let resolveB: (() => void) | null = null;
      const raceStore = createDashboardStore({
        api: {
          connectIslandStream(h: { onSnapshot: (snap: unknown) => void }) {
            sseControl.push = () =>
              h.onSnapshot({
                ...makeIslandSnap(),
                autoFollow: true,
                activeConversationId: activeConv,
              });
            sseControl.push();
            return { stop() {} };
          },
          request: async (path: string, payload?: unknown) => {
            if (path === '/api/handoff') {
              const sid = String((payload as { sessionId?: string } | undefined)?.sessionId || '');
              await new Promise<void>((resolve) => {
                resolveB = resolve;
              });
              return makeBrief(sid, `BRIEF-${sid}`);
            }
            return { ok: true };
          },
        } as unknown as ApiClient,
        doc: document,
        storage: localStorage,
        pollIntervalMs: 60_000,
      });
      activeConv = 'conv-B';
      raceStore.start();
      copied.length = 0;
      const copyInFlight = raceStore.copyHandoffBrief();
      expect(resolveB).not.toBeNull();
      resolveB!();
      await Promise.resolve();
      await Promise.resolve();
      expect(raceStore.getState().handoffBrief?.sessionId).toBe('conv-B');
      activeConv = 'conv-C';
      sseControl.push?.();
      await copyInFlight;
      expect(copied).toEqual([]);
      raceStore.stop();
      store.stop();
    } finally {
      Object.defineProperty(navigator, 'clipboard', {
        configurable: true,
        value: origClipboard,
      });
    }
  });
});
