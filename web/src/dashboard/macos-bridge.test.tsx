// @vitest-environment jsdom
import { render } from 'preact';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { FetchLike } from '../shared/api-client';
import { ApiClient } from '../shared/api-client';
import { App } from './components/App';
import {
  postFramelessIslandMessage,
  type MacIslandBridgeMessage,
  type MacIslandBridgeMessageType,
} from './macos-bridge';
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

function createPopoutMockBackend(): FetchLike {
  return vi.fn(async (input: RequestInfo | URL) => {
    const rawUrl = typeof input === 'string' ? input : input.toString();
    const u = new URL(rawUrl, 'http://127.0.0.1:8765');

    switch (u.pathname) {
      case '/api/stats':
        return jsonResp({
          ok: true,
          scope: 'conversation',
          sessionId: 'sess-mac-1',
          version: '2.5.0',
          stats: {
            sessionId: 'sess-mac-1',
            calls: 4,
            totalRawBytes: 20_000,
            totalReturnedBytes: 5_000,
            keptOutBytes: 15_000,
            savingsPercent: 75,
            tokensKeptOut: 3_750,
            sourcesCount: 2,
            chunksCount: 10,
            breakdown: {},
          },
          featureRoi: {},
          quota: { available: true, status: 'ok', refreshing: false, fetchedAt: Date.now(), stale: false },
          paused: false,
          cliFilter: true,
          readDedup: true,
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
            health: { dbSizeBytes: 32768, walSizeBytes: 0, reclaimableBytes: 0, reclaimablePct: 0 },
          },
        });
      case '/api/cache-diag':
        return jsonResp({
          ok: true,
          sessionId: 'sess-mac-1',
          cacheTtlSec: 300,
          estimatedTtlSec: 210,
          watermark: 'high',
          modelProfile: { windowTokens: 200_000 },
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
                remainingFraction: 0.72,
                remainingPct: 72,
                remainingPctExact: 72,
                resetAtMs: Date.now() + 3_600_000,
                level: 'ok',
                disabled: false,
              },
              weekly: {
                id: 'gemini-wk',
                window: 'weekly',
                remainingFraction: 0.91,
                remainingPct: 91,
                remainingPctExact: 91,
                resetAtMs: Date.now() + 86_400_000,
                level: 'ok',
                disabled: false,
              },
            },
          },
        });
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
          activeConversationId: 'sess-mac-1',
          activeConversationTitle: 'Dynamic Island Session',
          activePhase: 'RUNNING',
          isBusy: false,
          hasUsage: true,
          contextTokens: 84_000,
          windowTokens: 200_000,
          contextPct: 42,
          watermark: 'high',
          ttlRemainingSec: 195,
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
          sessionId: 'sess-mac-1',
          mode: 'prompt',
          prompt: 'Continue verifying macOS WKWebView bridge.',
          brief: {
            sessionId: 'sess-mac-1',
            workspace: '/repo',
            branch: 'feat/typed-ui-rewrite',
            markdown: '# Live Brief',
            summary: 'Ready',
            truncated: false,
            openTasks: [],
            recentSources: [],
          },
        });
      default:
        return jsonResp({ ok: true });
    }
  });
}

describe('macOS WKWebView Dynamic Island Bridge & Popout Integration', () => {
  let root: HTMLElement | null = null;
  let activeStore: DashboardStore | null = null;
  let origWorker: typeof Worker | undefined;
  let origWebkit: Window['webkit'];

  afterEach(() => {
    activeStore?.stop();
    activeStore = null;
    if (root) {
      render(null, root);
      root.remove();
      root = null;
    }
    if (origWorker !== undefined) {
      globalThis.Worker = origWorker;
      origWorker = undefined;
    }
    window.webkit = origWebkit;
    delete window.__agyIslandNativePointerEnter;
    delete window.__agyIslandNativePointerLeave;
    delete window.__agyIslandNativeHostHide;
    localStorage.clear();
    for (const attr of [
      'data-popout',
      'data-frameless',
      'data-island-state',
      'data-theme',
      'data-theme-mode',
      'data-palette',
    ]) {
      document.documentElement.removeAttribute(attr);
    }
  });

  it('registers native hooks, spawns /ui/popout-worker.js, and matches every postMessage type against popout-island-mac.js', async () => {
    const posted: MacIslandBridgeMessage[] = [];
    origWebkit = window.webkit;
    window.webkit = {
      messageHandlers: {
        agyIsland: {
          postMessage: (body) => {
            posted.push(body);
          },
        },
      },
    };

    const workerUrls: string[] = [];
    origWorker = globalThis.Worker;
    class FakeWorker {
      onmessage: ((ev: MessageEvent) => void) | null = null;
      constructor(scriptUrl: string | URL) {
        workerUrls.push(String(scriptUrl));
      }
      postMessage(): void {}
      terminate(): void {}
    }
    globalThis.Worker = FakeWorker as unknown as typeof Worker;

    const api = new ApiClient({ fetchImpl: createPopoutMockBackend(), doc: document });
    const store = createDashboardStore({
      api,
      doc: document,
      storage: localStorage,
      win: window,
      locationSearch: '?popout=1&frameless=1',
      pollIntervalMs: 60_000,
    });
    activeStore = store;

    const container = document.createElement('div');
    container.id = 'app';
    document.body.appendChild(container);
    root = container;

    render(<App store={store} />, container);
    store.start();
    await flushUi();

    expect(document.documentElement.getAttribute('data-popout')).toBe('1');
    expect(document.documentElement.getAttribute('data-frameless')).toBe('1');
    expect(workerUrls).toContain('/ui/popout-worker.js');

    // Popout companion quota & handoff controls rendered
    expect(document.getElementById('popout-quota-strip')?.classList.contains('hidden')).toBe(false);
    expect(document.getElementById('popout-handoff-bar')).not.toBeNull();
    expect(document.getElementById('island-capsule-bar')).not.toBeNull();
    expect(document.getElementById('island-frameless-strip')).not.toBeNull();

    // All 3 global window.__agyIslandNative* hooks must be defined & callable
    expect(typeof window.__agyIslandNativePointerEnter).toBe('function');
    expect(typeof window.__agyIslandNativePointerLeave).toBe('function');
    expect(typeof window.__agyIslandNativeHostHide).toBe('function');

    window.__agyIslandNativePointerEnter!();
    await flushUi(140);
    expect(document.documentElement.getAttribute('data-island-state')).toBe('expanded');
    expect(posted.some((m) => m.type === 'resize' && m.expanded === true)).toBe(true);

    // Strip button actions emit expected macOS WKWebView messages
    (document.getElementById('island-lock-btn') as HTMLButtonElement).click();
    (document.getElementById('island-pin-btn') as HTMLButtonElement).click();
    (document.getElementById('island-hostonly-btn') as HTMLButtonElement).click();

    const dragEl = document.getElementById('island-frameless-drag')!;
    dragEl.dispatchEvent(new MouseEvent('mousedown', { bubbles: true, button: 0 }));

    (document.getElementById('popout-copy-prompt-btn') as HTMLButtonElement).click();
    await flushUi(10);

    expect(postFramelessIslandMessage({ type: 'focus' }, window)).toBe(true);
    expect(
      postFramelessIslandMessage({ type: 'openExternal', url: 'https://github.com/Oranpeel/agy-dart' }, window)
    ).toBe(true);

    (document.getElementById('island-collapse-btn') as HTMLButtonElement).click();
    await flushUi(5);
    expect(document.documentElement.getAttribute('data-island-state')).toBe('collapsed');

    window.__agyIslandNativePointerEnter!();
    window.__agyIslandNativePointerLeave!(true);
    window.__agyIslandNativeHostHide!();

    (document.getElementById('island-close-btn') as HTMLButtonElement).click();
    await flushUi(5);

    const emittedTypes = new Set(posted.map((m) => m.type));
    const expectedAllBridgeTypes: readonly MacIslandBridgeMessageType[] = [
      'resize',
      'setPin',
      'setHostOnly',
      'setLocked',
      'focus',
      'startDrag',
      'copyText',
      'openExternal',
      'close',
    ];
    for (const msgType of expectedAllBridgeTypes) {
      expect(emittedTypes.has(msgType)).toBe(true);
    }

    // Contract test: directly inspect sidecars/dashboard/popout-island-mac.js and assert
    // EVERY postMessage type the TS bridge can emit exists in handleBridgePayload!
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
      pathMod.resolve(cwd, '../sidecars/dashboard/popout-island-mac.js'),
      pathMod.resolve(cwd, 'sidecars/dashboard/popout-island-mac.js'),
    ];
    const macHostPath = candidates.find((p) => fsMod.existsSync(p)) ?? candidates[0]!;
    const macHostSource = fsMod.readFileSync(macHostPath, 'utf8');
    const handlerStart = macHostSource.indexOf('function handleBridgePayload(');
    const handlerEnd = macHostSource.indexOf('function enforceLoopbackOrigin(');
    expect(handlerStart).toBeGreaterThan(-1);
    expect(handlerEnd).toBeGreaterThan(handlerStart);
    const handlerBody = macHostSource.slice(handlerStart, handlerEnd);

    const macSupportedTypes = new Set<string>();
    const typeRegex = /type === ["']([A-Za-z0-9_]+)["']/g;
    let m: RegExpExecArray | null = null;
    while ((m = typeRegex.exec(handlerBody)) !== null) {
      if (m[1]) macSupportedTypes.add(m[1]);
    }

    expect(macSupportedTypes.size).toBeGreaterThanOrEqual(expectedAllBridgeTypes.length);
    for (const msgType of emittedTypes) {
      expect(macSupportedTypes.has(msgType)).toBe(true);
    }
    for (const msgType of expectedAllBridgeTypes) {
      expect(macSupportedTypes.has(msgType)).toBe(true);
    }

    expect(macHostSource).toContain('window.__agyIslandNativePointerEnter');
    expect(macHostSource).toContain('window.__agyIslandNativePointerLeave');
    expect(macHostSource).toContain('window.__agyIslandNativeHostHide');
  });
});
