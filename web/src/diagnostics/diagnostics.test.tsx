import { render } from 'preact';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { App } from './App';
import { PROTOCOL_VERSION } from './mcp-app-client';

interface PostedMessage {
  jsonrpc: string;
  id?: number | string;
  method?: string;
  params?: Record<string, unknown>;
  result?: Record<string, unknown>;
  error?: { code: number; message: string };
}

function flushMicrotasks(): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, 0));
}

describe('MCP App Diagnostics UI', () => {
  const originalParentDesc = Object.getOwnPropertyDescriptor(window, 'parent');
  let container: HTMLElement | null = null;

  afterEach(() => {
    if (container) {
      render(null, container);
      container.remove();
      container = null;
    }
    const appInfoEl = document.getElementById('agy-app-info');
    appInfoEl?.remove();
    delete document.documentElement.dataset.theme;
    document.documentElement.style.cssText = '';
    if (originalParentDesc) {
      Object.defineProperty(window, 'parent', originalParentDesc);
    }
  });

  it('completes full MCP App handshake, renders doctor/stats, refreshes, handles ping/theme/teardown', async () => {
    const appInfoScript = document.createElement('script');
    appInfoScript.type = 'application/json';
    appInfoScript.id = 'agy-app-info';
    appInfoScript.textContent = JSON.stringify({
      name: 'agy-dart-diagnostics',
      version: '1.23.4-test',
    });
    document.body.appendChild(appInfoScript);

    container = document.createElement('div');
    container.id = 'root';
    container.className = 'shell';
    document.body.appendChild(container);

    const posted: PostedMessage[] = [];
    const fakeParent = {
      postMessage: vi.fn((msg: PostedMessage) => {
        posted.push(msg);
      }),
    } as unknown as Window;

    Object.defineProperty(window, 'parent', {
      value: fakeParent,
      configurable: true,
    });

    const dispatchHostMsg = (data: Record<string, unknown>) => {
      window.dispatchEvent(
        new MessageEvent('message', {
          data,
          source: fakeParent,
          origin: 'https://host.example',
        })
      );
    };

    render(<App win={window} doc={document} />, container);

    expect(container.textContent).toContain('Connecting to agy-dart diagnostics…');

    const initReq = await vi.waitFor(() => {
      const found = posted.find((m) => m.method === 'ui/initialize');
      expect(found).toBeDefined();
      return found!;
    });
    expect(initReq.params).toEqual({
      appInfo: { name: 'agy-dart-diagnostics', version: '1.23.4-test' },
      appCapabilities: {},
      protocolVersion: PROTOCOL_VERSION,
    });

    // Host replies to ui/initialize with dark theme + one safe and one unsafe CSS var
    dispatchHostMsg({
      jsonrpc: '2.0',
      id: initReq!.id,
      result: {
        hostCapabilities: { serverTools: true },
        hostContext: {
          theme: 'dark',
          styles: {
            variables: {
              '--color-background-primary': '#111827',
              '--font-sans': 'javascript:alert(1)',
            },
          },
        },
      },
    });
    await flushMicrotasks();

    expect(document.documentElement.dataset.theme).toBe('dark');
    expect(document.documentElement.style.getPropertyValue('--color-background-primary')).toBe('#111827');
    expect(document.documentElement.style.getPropertyValue('--font-sans')).toBe('');

    const initializedNotif = posted.find((m) => m.method === 'ui/notifications/initialized');
    expect(initializedNotif).toBeDefined();

    // Host sends tool-input -> loading state
    dispatchHostMsg({
      jsonrpc: '2.0',
      method: 'ui/notifications/tool-input',
      params: { arguments: { cwd: '/workspace/demo' } },
    });
    await flushMicrotasks();
    expect(container.textContent).toContain('Loading agy-dart diagnostics…');

    // Host sends ctx_doctor tool-result
    dispatchHostMsg({
      jsonrpc: '2.0',
      method: 'ui/notifications/tool-result',
      params: {
        structuredContent: {
          kind: 'ctx_doctor',
          doctor: {
            allOk: true,
            status: 'HEALTHY',
            dbSizeBytes: 204800,
            walSizeBytes: 4096,
            sqliteVersion: '3.49.1',
            schemaVersion: 3,
            totalSources: 12,
            totalEvents: 48,
            totalChunksIndexed: 160,
          },
          features: {
            cliFilterEnabled: true,
            readDedupEnabled: true,
            sensitiveFileGuardMode: 'strict',
          },
          readGuard: { mode: 'soft', sourceCutoffBytes: 46080, sourceCutoffSource: 'default' },
          readDedup: { enabled: true, minBytes: 1024, maxSteps: 10, maxTurns: 3, maxDeltaTokens: 500 },
          safetyMonitor: { status: 'ok', severity: 'none' },
          config: { loaded: true, overrides: { AGY_DART_MODE: 'balanced' } },
          projectFilters: { exists: false },
          globalFilters: { exists: true, loadedCount: 2, rejectedCount: 1, sameAsProject: true },
          runtimes: { node: 'go1.27.3', platform: 'windows', arch: 'amd64' },
        },
      },
    });
    await flushMicrotasks();

    expect(container.textContent).toContain('agy-dart Runtime Health');
    expect(container.textContent).toContain('Healthy');
    expect(container.textContent).toContain('12 src');
    expect(container.textContent).toContain('Sensitive Guard: strict');
    expect(container.textContent).toContain('Global filters: 2 loaded, 1 rejected (same as project)');

    // Global filters error state renders cleanly
    dispatchHostMsg({
      jsonrpc: '2.0',
      method: 'ui/notifications/tool-result',
      params: {
        structuredContent: {
          kind: 'ctx_doctor',
          doctor: { allOk: true, status: 'HEALTHY' },
          projectFilters: { exists: false },
          globalFilters: { exists: true, error: 'invalid_json', loadedCount: 0, rejectedCount: 0 },
        },
      },
    });
    await flushMicrotasks();
    expect(container.textContent).toContain('Global filters error: invalid_json');

    // Click Refresh -> triggers tools/call for ctx_doctor with safe cwd
    const refreshBtn = container.querySelector('button.btn') as HTMLButtonElement | null;
    expect(refreshBtn).not.toBeNull();
    expect(refreshBtn!.textContent).toBe('Refresh');
    refreshBtn!.click();
    await flushMicrotasks();

    const toolsCallReq = posted.find((m) => m.method === 'tools/call');
    expect(toolsCallReq).toBeDefined();
    expect(toolsCallReq!.params).toEqual({
      name: 'ctx_doctor',
      arguments: { cwd: '/workspace/demo' },
    });

    // Host responds to Refresh with ctx_stats payload
    dispatchHostMsg({
      jsonrpc: '2.0',
      id: toolsCallReq!.id,
      result: {
        content: [
          {
            type: 'text',
            text: JSON.stringify({
              kind: 'ctx_stats',
              stats: {
                sessionId: 'sess-abcdef-123456',
                calls: 25,
                tokensKeptOut: 9000,
                keptOutBytes: 36000,
                totalRawBytes: 50000,
                totalReturnedBytes: 14000,
                savingsPercent: 72,
                breakdown: { executions: 4, indexes: 3, fastTools: 8, cliFilters: 5, dedups: 3, interceptions: 2 },
              },
              featureRoi: {
                features: {
                  read_slices: { calls: 8, savedBytes: 24000, status: 'high_roi' },
                },
              },
              netRoi: {
                sessionId: 'all',
                currentToolLoading: 'fast-eager',
                trackedSessions: 6,
                activeSessions: 1,
                zeroTriggerSessions: 5,
                zeroTriggerPct: 83.3,
                standingTaxTokensPerSession: 1127,
                totalStandingTaxTokens: 6762,
                honestTokensSaved: 1000,
                netTokensSingleTurn: -5762,
                recommendedToolLoading: 'lazy',
                recommendation: 'run agy-dart tool-loading lazy to save ~706 tokens/window',
              },
            }),
          },
        ],
      },
    });
    await flushMicrotasks();

    expect(container.textContent).toContain('agy-dart Context Stats');
    expect(container.textContent).toContain('72% saved');
    expect(container.textContent).toContain('Context Footprint');
    expect(container.textContent).toContain('read_slices');
    expect(container.textContent).toContain('Net ROI');
    expect(container.textContent).toContain('fast-eager');
    expect(container.textContent).toContain('5/6 zero-trigger (83.3%)');
    expect(container.textContent).toContain('tool-loading lazy');

    for (const totalRawBytes of [0, 100]) {
      dispatchHostMsg({
        jsonrpc: '2.0',
        method: 'ui/notifications/tool-result',
        params: {
          structuredContent: {
            kind: 'ctx_stats',
            stats: { totalRawBytes, totalReturnedBytes: totalRawBytes, savingsPercent: 0 },
          },
        },
      });
      await flushMicrotasks();
      expect(container.textContent).toContain(totalRawBytes ? '0% saved' : 'No data yet');
    }

    // Host sends ping -> replies with empty result
    dispatchHostMsg({ jsonrpc: '2.0', id: 99, method: 'ping', params: {} });
    await flushMicrotasks();
    expect(posted.find((m) => m.id === 99 && m.result)).toEqual({
      jsonrpc: '2.0',
      id: 99,
      result: {},
    });

    // Host sends host-context-changed -> updates theme
    dispatchHostMsg({
      jsonrpc: '2.0',
      method: 'ui/notifications/host-context-changed',
      params: { theme: 'light' },
    });
    await flushMicrotasks();
    expect(document.documentElement.dataset.theme).toBe('light');

    // Host sends ui/resource-teardown -> replies cleanly
    dispatchHostMsg({ jsonrpc: '2.0', id: 100, method: 'ui/resource-teardown', params: {} });
    await flushMicrotasks();
    expect(posted.find((m) => m.id === 100 && m.result)).toEqual({
      jsonrpc: '2.0',
      id: 100,
      result: {},
    });
  });

  it('rejects missing event.source, locks event.origin, and ignores non-numeric RPC response IDs', async () => {
    container = document.createElement('div');
    container.id = 'root';
    document.body.appendChild(container);

    const targets: string[] = [];
    const posted: PostedMessage[] = [];
    const fakeParent = {
      postMessage: vi.fn((msg: PostedMessage, targetOrigin: string) => {
        posted.push(msg);
        targets.push(targetOrigin);
      }),
    } as unknown as Window;

    Object.defineProperty(window, 'parent', {
      value: fakeParent,
      configurable: true,
    });

    render(<App win={window} doc={document} />, container);

    const initReq = await vi.waitFor(() => {
      const found = posted.find((m) => m.method === 'ui/initialize');
      expect(found).toBeDefined();
      return found!;
    });

    // Missing event.source must be rejected
    window.dispatchEvent(
      new MessageEvent('message', {
        origin: 'https://evil.example',
        data: { jsonrpc: '2.0', id: 500, method: 'ping', params: {} },
      })
    );
    // Non-numeric response id must be ignored
    window.dispatchEvent(
      new MessageEvent('message', {
        source: fakeParent,
        origin: 'https://host.example',
        data: { jsonrpc: '2.0', id: String(initReq.id), result: { hostCapabilities: { serverTools: true } } },
      })
    );
    await flushMicrotasks();
    expect(posted.find((m) => m.id === 500)).toBeUndefined();
    expect(posted.find((m) => m.method === 'ui/notifications/initialized')).toBeUndefined();

    // Legitimate parent response locks origin to https://host.example
    window.dispatchEvent(
      new MessageEvent('message', {
        source: fakeParent,
        origin: 'https://host.example',
        data: { jsonrpc: '2.0', id: initReq.id, result: { hostCapabilities: { serverTools: true } } },
      })
    );
    await flushMicrotasks();
    expect(targets[targets.length - 1]).toBe('https://host.example');

    // Different origin and opaque/empty origins after lock must be rejected
    window.dispatchEvent(
      new MessageEvent('message', {
        source: fakeParent,
        origin: 'https://other.example',
        data: { jsonrpc: '2.0', id: 501, method: 'ping', params: {} },
      })
    );
    window.dispatchEvent(
      new MessageEvent('message', {
        source: fakeParent,
        origin: 'null',
        data: { jsonrpc: '2.0', id: 503, method: 'ping', params: {} },
      })
    );
    window.dispatchEvent(
      new MessageEvent('message', {
        source: fakeParent,
        origin: '',
        data: { jsonrpc: '2.0', id: 504, method: 'ping', params: {} },
      })
    );
    await flushMicrotasks();
    expect(posted.find((m) => m.id === 501)).toBeUndefined();
    expect(posted.find((m) => m.id === 503)).toBeUndefined();
    expect(posted.find((m) => m.id === 504)).toBeUndefined();

    // Matching origin still works and posts to locked origin
    window.dispatchEvent(
      new MessageEvent('message', {
        source: fakeParent,
        origin: 'https://host.example',
        data: { jsonrpc: '2.0', id: 502, method: 'ping', params: {} },
      })
    );
    await flushMicrotasks();
    expect(posted.find((m) => m.id === 502 && m.result)).toEqual({ jsonrpc: '2.0', id: 502, result: {} });
    expect(targets[targets.length - 1]).toBe('https://host.example');
  });

  it('rejects opaque "null" and empty "" origins even before host origin is locked', async () => {
    container = document.createElement('div');
    container.id = 'root';
    document.body.appendChild(container);

    const targets: string[] = [];
    const posted: PostedMessage[] = [];
    const fakeParent = {
      postMessage: vi.fn((msg: PostedMessage, targetOrigin: string) => {
        posted.push(msg);
        targets.push(targetOrigin);
      }),
    } as unknown as Window;

    Object.defineProperty(window, 'parent', {
      value: fakeParent,
      configurable: true,
    });

    render(<App win={window} doc={document} />, container);

    const initReq = await vi.waitFor(() => {
      const found = posted.find((m) => m.method === 'ui/initialize');
      expect(found).toBeDefined();
      return found!;
    });

    // Pre-lock messages with opaque "null" or empty "" origin must be rejected.
    window.dispatchEvent(
      new MessageEvent('message', {
        source: fakeParent,
        origin: 'null',
        data: { jsonrpc: '2.0', id: 601, method: 'ping', params: {} },
      })
    );
    window.dispatchEvent(
      new MessageEvent('message', {
        source: fakeParent,
        origin: '',
        data: { jsonrpc: '2.0', id: 602, method: 'ping', params: {} },
      })
    );
    window.dispatchEvent(
      new MessageEvent('message', {
        source: fakeParent,
        origin: '   ',
        data: { jsonrpc: '2.0', id: 603, method: 'ping', params: {} },
      })
    );
    for (const [idx, taintedOrigin] of ['http://evil.com ', 'https://good.local ', ' https://good.local'].entries()) {
      window.dispatchEvent(
        new MessageEvent('message', {
          source: fakeParent,
          origin: taintedOrigin,
          data: { jsonrpc: '2.0', id: 604 + idx, method: 'ping', params: {} },
        })
      );
    }
    window.dispatchEvent(
      new MessageEvent('message', {
        source: fakeParent,
        origin: 'null',
        data: { jsonrpc: '2.0', id: initReq.id, result: { hostCapabilities: { serverTools: true } } },
      })
    );
    await flushMicrotasks();
    expect(posted.find((m) => m.id === 601)).toBeUndefined();
    expect(posted.find((m) => m.id === 602)).toBeUndefined();
    expect(posted.find((m) => m.id === 603)).toBeUndefined();
    expect(posted.find((m) => m.id === 604)).toBeUndefined();
    expect(posted.find((m) => m.id === 605)).toBeUndefined();
    expect(posted.find((m) => m.id === 606)).toBeUndefined();
    expect(posted.find((m) => m.method === 'ui/notifications/initialized')).toBeUndefined();

    // First legitimate origin can still lock and complete handshake.
    window.dispatchEvent(
      new MessageEvent('message', {
        source: fakeParent,
        origin: 'https://host.example',
        data: { jsonrpc: '2.0', id: initReq.id, result: { hostCapabilities: { serverTools: true } } },
      })
    );
    await flushMicrotasks();
    expect(posted.find((m) => m.method === 'ui/notifications/initialized')).toBeDefined();
    expect(targets[targets.length - 1]).toBe('https://host.example');
  });
});
