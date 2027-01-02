import { describe, expect, it, vi } from 'vitest';
import type { IslandSnapshotResponse } from '../generated/api-contract';
import { ApiClient, ApiClientError, createApiClient } from './api-client';

function makeDocWithMetaToken(token: string): Document {
  const doc = document.implementation.createHTMLDocument('test');
  if (token) {
    const meta = doc.createElement('meta');
    meta.setAttribute('name', 'agy-dart-token');
    meta.setAttribute('content', token);
    doc.head.appendChild(meta);
  }
  return doc;
}

function makeIslandSnapshot(overrides: Partial<IslandSnapshotResponse> = {}): IslandSnapshotResponse {
  return {
    ok: true,
    status: {
      ok: true,
      open: false,
      alwaysOnTop: false,
      alwaysOnTopSupported: false,
      popoutUrl: '',
      windowTitle: 'agy-dart Dynamic Island',
      showQuota: true,
      hostOnly: false,
      autoLaunch: false,
      prefsSeq: 1,
      focusSeq: 0,
    },
    autoFollow: true,
    activeConversationId: 'conv-1',
    activeConversationTitle: 'Test Conversation',
    activePhase: 'IDLE',
    isBusy: false,
    hasUsage: true,
    contextTokens: 12000,
    windowTokens: 200000,
    contextPct: 6,
    watermark: 'normal',
    ttlRemainingSec: 240,
    ttlMaxSec: 300,
    keepalive: { enabled: false, usedCount: 0, maxCount: 3 },
    quota: { available: false, status: 'unavailable', manualOnly: false, refreshing: false, fetchedAt: 0, stale: false },
    sessions: [],
    ...overrides,
  };
}

describe('ApiClient', () => {
  it('sends X-Agy-Dart-Token and JSON Content-Type in Standalone mode', async () => {
    const calls: Array<{ url: string; init: RequestInit | undefined }> = [];
    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      calls.push({ url: String(input), init });
      return new Response(
        JSON.stringify({
          ok: true,
          version: '1.0.0',
          doctor: {
            dbPath: '/tmp/context.db',
            schemaVersion: '3',
            userVersion: 156,
            integrity: 'ok',
            health: {
              dbSizeBytes: 1024,
              walSizeBytes: 0,
              pageSize: 4096,
              pageCount: 1,
              freelistPages: 0,
              reclaimableBytes: 0,
              reclaimablePct: 0,
              lastVacuumTs: 0,
            },
          },
          config: {},
          configErr: '',
        }),
        { status: 200, headers: { 'Content-Type': 'application/json' } }
      );
    });

    const client = createApiClient({
      locationSearch: '',
      doc: makeDocWithMetaToken('standalone-csrf-123'),
      sidecarFetch: null,
      fetchImpl: fetchMock,
    });

    expect(client.detectMode()).toBe('standalone');
    const docResp = await client.request('/api/doctor');
    expect(docResp.ok).toBe(true);
    expect(docResp.version).toBe('1.0.0');

    expect(calls).toHaveLength(1);
    const reqInit = calls[0]!.init!;
    const headers = new Headers(reqInit.headers);
    expect(reqInit.method).toBe('POST');
    expect(reqInit.body).toBe('{}');
    expect(headers.get('X-Agy-Dart-Token')).toBe('standalone-csrf-123');
    expect(headers.get('X-Sidecar-Token')).toBeNull();
    expect(headers.get('Content-Type')).toBe('application/json');
  });

  it('detects SidecarApp mode, routes through window.sidecar.fetch, and sends X-Sidecar-Token', async () => {
    const sidecarCalls: Array<{ url: string; init: RequestInit | undefined }> = [];
    const sidecarFetch = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      sidecarCalls.push({ url: String(input), init });
      return new Response(JSON.stringify({ ok: true, cutoffBytes: 32768 }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      });
    });
    const fallbackFetch = vi.fn();

    const client = new ApiClient({
      locationSearch: '?token=sidecar-tok-xyz',
      doc: makeDocWithMetaToken('page-csrf-abc'),
      sidecarFetch,
      fetchImpl: fallbackFetch,
    });

    expect(client.detectMode()).toBe('sidecar-app');
    const res = await client.request('/api/cutoff', { cutoffBytes: 32768, scope: 'session' });
    expect(res.cutoffBytes).toBe(32768);
    expect(fallbackFetch).not.toHaveBeenCalled();
    expect(sidecarCalls).toHaveLength(1);

    const headers = new Headers(sidecarCalls[0]!.init!.headers);
    expect(sidecarCalls[0]!.init!.method).toBe('POST');
    expect(headers.get('X-Sidecar-Token')).toBe('sidecar-tok-xyz');
    expect(headers.get('X-Agy-Dart-Token')).toBe('page-csrf-abc');
    expect(headers.get('Content-Type')).toBe('application/json');
  });

  it('raw() preserves legacy apiFetch POST default body and headers', async () => {
    const fetchMock = vi.fn(async () => new Response('{"ok":true}', { status: 200 }));
    const client = createApiClient({
      locationSearch: '?token=t1',
      doc: makeDocWithMetaToken('csrf1'),
      sidecarFetch: null,
      fetchImpl: fetchMock,
    });

    await client.raw('/api/toggle-active', { method: 'POST' });
    const [, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    const headers = new Headers(init.headers);
    expect(init.body).toBe('{}');
    expect(headers.get('X-Sidecar-Token')).toBe('t1');
    expect(headers.get('X-Agy-Dart-Token')).toBe('csrf1');
    expect(headers.get('Content-Type')).toBe('application/json');
  });

  it('throws ApiClientError with parsed ApiError payload on non-2xx responses', async () => {
    const fetchMock = vi.fn(
      async () =>
        new Response(JSON.stringify({ ok: false, error: 'Field cutoffBytes invalid' }), {
          status: 400,
          headers: { 'Content-Type': 'application/json' },
        })
    );
    const client = createApiClient({
      locationSearch: '',
      doc: makeDocWithMetaToken('tok'),
      sidecarFetch: null,
      fetchImpl: fetchMock,
    });

    await expect(client.request('/api/cutoff', { cutoffBytes: -1 })).rejects.toMatchObject({
      name: 'ApiClientError',
      status: 400,
      path: '/api/cutoff',
      message: 'Field cutoffBytes invalid',
    });
    try {
      await client.request('/api/cutoff', { cutoffBytes: -1 });
    } catch (err) {
      expect(err).toBeInstanceOf(ApiClientError);
    }
  });

  it('connects SSE /api/island-stream in Standalone mode and parses snapshot events', async () => {
    const encoder = new TextEncoder();
    const snap = makeIslandSnapshot({ activeConversationTitle: 'Live SSE Chat', contextPct: 42 });

    const stream = new ReadableStream<Uint8Array>({
      start(controller) {
        controller.enqueue(encoder.encode(`data: ${JSON.stringify(snap)}\n\n`));
      },
    });

    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const headers = new Headers(init?.headers);
      expect(String(input)).toContain('/api/island-stream');
      expect(headers.get('Accept')).toBe('text/event-stream');
      expect(headers.get('X-Agy-Dart-Token')).toBe('sse-tok');
      return new Response(stream, {
        status: 200,
        headers: { 'Content-Type': 'text/event-stream' },
      });
    });

    const client = createApiClient({
      locationSearch: '',
      doc: makeDocWithMetaToken('sse-tok'),
      sidecarFetch: null,
      fetchImpl: fetchMock,
    });

    const received: IslandSnapshotResponse[] = [];
    const transports: string[] = [];

    const sub = await new Promise<ReturnType<typeof client.connectIslandStream>>((resolve) => {
      const s = client.connectIslandStream({
        onTransportChange: (tr) => transports.push(tr),
        onSnapshot: (ev) => {
          received.push(ev);
          resolve(s);
        },
      });
    });
    sub.stop();

    expect(transports).toEqual(['sse']);
    expect(received).toHaveLength(1);
    expect(received[0]!.activeConversationTitle).toBe('Live SSE Chat');
    expect(received[0]!.contextPct).toBe(42);
  });

  it('falls back to polling /api/island-state when /api/island-stream returns 404', async () => {
    const snap = makeIslandSnapshot({ activeConversationTitle: 'Polled Chat', contextPct: 19 });
    const calls: string[] = [];

    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      calls.push(`${init?.method ?? 'GET'} ${url}`);
      if (url.startsWith('/api/island-stream')) {
        return new Response('Not found', { status: 404 });
      }
      if (url === '/api/island-state') {
        const headers = new Headers(init?.headers);
        expect(headers.get('X-Agy-Dart-Token')).toBe('csrf-404');
        return new Response(JSON.stringify(snap), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        });
      }
      return new Response('Unexpected', { status: 500 });
    });

    const client = createApiClient({
      locationSearch: '',
      doc: makeDocWithMetaToken('csrf-404'),
      sidecarFetch: null,
      fetchImpl: fetchMock,
      pollIntervalMs: 5000,
    });

    const transports: string[] = [];
    const received: IslandSnapshotResponse[] = [];

    const sub = await new Promise<ReturnType<typeof client.connectIslandStream>>((resolve) => {
      const s = client.connectIslandStream(
        {
          onTransportChange: (tr) => transports.push(tr),
          onSnapshot: (ev) => {
            received.push(ev);
            resolve(s);
          },
        },
        { scope: 'conversation' }
      );
    });
    sub.stop();

    expect(transports).toEqual(['polling']);
    expect(calls).toEqual(['GET /api/island-stream?scope=conversation', 'POST /api/island-state']);
    expect(received).toHaveLength(1);
    expect(received[0]!.activeConversationTitle).toBe('Polled Chat');
  });

  it('skips /api/island-stream SSE and polls /api/island-state directly in SidecarApp mode', async () => {
    const snap = makeIslandSnapshot({ activeConversationTitle: 'SidecarApp Polled', contextPct: 33 });
    const calls: string[] = [];

    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      calls.push(`${init?.method ?? 'GET'} ${url}`);
      if (url === '/api/island-state') {
        const headers = new Headers(init?.headers);
        expect(headers.get('X-Sidecar-Token')).toBe('sc-direct');
        return new Response(JSON.stringify(snap), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        });
      }
      return new Response('Unexpected', { status: 500 });
    });

    const client = createApiClient({
      locationSearch: '?token=sc-direct',
      doc: makeDocWithMetaToken(''),
      sidecarFetch: null,
      fetchImpl: fetchMock,
      pollIntervalMs: 5000,
    });

    const transports: string[] = [];
    const received: IslandSnapshotResponse[] = [];

    const sub = await new Promise<ReturnType<typeof client.connectIslandStream>>((resolve) => {
      const s = client.connectIslandStream(
        {
          onTransportChange: (tr) => transports.push(tr),
          onSnapshot: (ev) => {
            received.push(ev);
            resolve(s);
          },
        },
        { scope: 'conversation' }
      );
    });
    sub.stop();

    expect(transports).toEqual(['polling']);
    expect(calls).toEqual(['POST /api/island-state']);
    expect(received).toHaveLength(1);
    expect(received[0]!.activeConversationTitle).toBe('SidecarApp Polled');
  });
});
