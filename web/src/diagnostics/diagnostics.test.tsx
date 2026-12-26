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
          origin: 'http://localhost',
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
          runtimes: { node: 'go1.27.3', platform: 'windows', arch: 'amd64' },
        },
      },
    });
    await flushMicrotasks();

    expect(container.textContent).toContain('agy-dart Runtime Health');
    expect(container.textContent).toContain('Healthy');
    expect(container.textContent).toContain('12 src');
    expect(container.textContent).toContain('Sensitive Guard: strict');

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

  it('renders Go ctx_doctor fields without double-v and rejects spoofed source/origin messages', async () => {
    container = document.createElement('div');
    container.id = 'root';
    document.body.appendChild(container);

    const targetOrigins: string[] = [];
    const fakeParent = {
      postMessage: vi.fn((_msg: PostedMessage, targetOrigin?: string) => {
        targetOrigins.push(String(targetOrigin));
      }),
    } as unknown as Window;
    Object.defineProperty(window, 'parent', {
      value: fakeParent,
      configurable: true,
    });

    render(<App win={window} doc={document} />, container);
    await vi.waitFor(() => {
      expect(targetOrigins.length).toBeGreaterThan(0);
    });

    const spoofEvents: Array<MessageEventInit> = [
      { source: null, origin: 'https://good.local', data: { jsonrpc: '2.0', method: 'ui/notifications/tool-result', params: { structuredContent: { kind: 'ctx_doctor', doctor: { ok: false, status: 'SPOOF_NULL_SRC' } } } } },
      { source: undefined, origin: 'https://good.local', data: { jsonrpc: '2.0', method: 'ui/notifications/tool-result', params: { structuredContent: { kind: 'ctx_doctor', doctor: { ok: false, status: 'SPOOF_UNDEF_SRC' } } } } },
      { source: fakeParent, origin: '   ', data: { jsonrpc: '2.0', method: 'ui/notifications/tool-result', params: { structuredContent: { kind: 'ctx_doctor', doctor: { ok: false, status: 'SPOOF_WS_ORIGIN' } } } } },
      { source: fakeParent, origin: 'null', data: { jsonrpc: '2.0', method: 'ui/notifications/tool-result', params: { structuredContent: { kind: 'ctx_doctor', doctor: { ok: false, status: 'SPOOF_NULL_ORIGIN' } } } } },
      { source: fakeParent, origin: '', data: { jsonrpc: '2.0', method: 'ui/notifications/tool-result', params: { structuredContent: { kind: 'ctx_doctor', doctor: { ok: false, status: 'SPOOF_EMPTY_ORIGIN' } } } } },
      { source: fakeParent, origin: 'not-an-origin', data: { jsonrpc: '2.0', method: 'ui/notifications/tool-result', params: { structuredContent: { kind: 'ctx_doctor', doctor: { ok: false, status: 'SPOOF_BAD_ORIGIN' } } } } },
      { source: fakeParent, origin: 'http://evil.com ', data: { jsonrpc: '2.0', method: 'ui/notifications/tool-result', params: { structuredContent: { kind: 'ctx_doctor', doctor: { ok: false, status: 'SPOOF_TRAILING_WS' } } } } },
      { source: fakeParent, origin: ' https://good.local', data: { jsonrpc: '2.0', method: 'ui/notifications/tool-result', params: { structuredContent: { kind: 'ctx_doctor', doctor: { ok: false, status: 'SPOOF_LEADING_WS' } } } } },
    ];
    for (const init of spoofEvents) {
      window.dispatchEvent(new MessageEvent('message', init));
    }
    await flushMicrotasks();
    expect(container.textContent).toContain('Connecting to agy-dart diagnostics…');

    window.dispatchEvent(
      new MessageEvent('message', {
        source: fakeParent,
        origin: 'https://good.local',
        data: {
          jsonrpc: '2.0',
          method: 'ui/notifications/tool-result',
          params: {
            structuredContent: {
              kind: 'ctx_doctor',
              doctor: {
                ok: true,
                status: 'HEALTHY',
                schemaVersion: 'v3',
                integrity: 'ok',
                health: { dbSizeBytes: 524288, walSizeBytes: 65536 },
              },
              readGuard: { mode: 'soft', modeSource: 'config', noiseMaxReadBytes: 16384 },
              features: {},
              readDedup: {},
              safetyMonitor: { status: 'not_detected', severity: 'none' },
              config: { loaded: true, overrides: {} },
              projectFilters: { exists: false },
              runtimes: { go: 'go1.27.5', platform: 'linux', arch: 'amd64' },
            },
          },
        },
      })
    );
    await flushMicrotasks();

    expect(container.textContent).toContain('go1.27.5 · linux · amd64');
    expect(container.textContent).toContain('512.0 KB');
    expect(container.textContent).toContain('integrity ok · WAL 64.0 KB · schema v3');
    expect(container.textContent).not.toContain('vv3');
    expect(container.textContent).toContain('cutoff 16.0 KB (config)');

    // Cross-origin and whitespace/slash-tainted origins after lock must be dropped.
    for (const [badOrigin, marker] of [
      ['https://evil.example', 'EVIL_ORIGIN'],
      ['https://good.local ', 'EVIL_TRAILING_WS_LOCKED'],
      ['https://good.local/', 'EVIL_TRAILING_SLASH_LOCKED'],
    ] as const) {
      window.dispatchEvent(
        new MessageEvent('message', {
          source: fakeParent,
          origin: badOrigin,
          data: {
            jsonrpc: '2.0',
            method: 'ui/notifications/tool-result',
            params: { structuredContent: { kind: 'ctx_doctor', doctor: { ok: false, status: marker } } },
          },
        })
      );
      await flushMicrotasks();
      expect(container.textContent).not.toContain(marker);
    }

    // Ping reply must target the locked host origin instead of '*'.
    window.dispatchEvent(
      new MessageEvent('message', {
        source: fakeParent,
        origin: 'https://good.local',
        data: { jsonrpc: '2.0', id: 7, method: 'ping', params: {} },
      })
    );
    await flushMicrotasks();
    expect(targetOrigins[targetOrigins.length - 1]).toBe('https://good.local');
  });
});
