import type {
  ApiEndpoints,
  ApiError,
  IslandSnapshotEvent,
  IslandStateRequest,
} from '../generated/api-contract';

export type ClientAuthMode = 'sidecar-app' | 'standalone';

export type FetchLike = (input: RequestInfo | URL, init?: RequestInit) => Promise<Response>;

declare global {
  interface Window {
    sidecar?: {
      fetch?: FetchLike;
    };
    apiFetch?: (url: string, init?: RequestInit) => Promise<Response>;
  }
}

export class ApiClientError extends Error {
  readonly status: number;
  readonly path: string;
  readonly body: ApiError | unknown;

  constructor(status: number, path: string, message: string, body?: ApiError | unknown) {
    super(message);
    this.name = 'ApiClientError';
    this.status = status;
    this.path = path;
    this.body = body;
  }
}

type OptionalPayloadEndpoints = {
  [K in keyof ApiEndpoints]: Record<string, never> extends ApiEndpoints[K]['request'] ? K : never;
}[keyof ApiEndpoints];

export interface ApiClientOptions {
  locationSearch?: string;
  doc?: Document | null;
  sidecarFetch?: FetchLike | null;
  fetchImpl?: FetchLike;
  pollIntervalMs?: number;
}

export interface IslandStreamHandlers {
  onSnapshot: (snapshot: IslandSnapshotEvent) => void;
  onError?: (err: unknown) => void;
  onTransportChange?: (transport: 'sse' | 'polling') => void;
}

export interface IslandStreamSubscription {
  stop: () => void;
}

export class ApiClient {
  private readonly locationSearch?: string;
  private readonly doc: Document | null;
  private readonly explicitSidecarFetch?: FetchLike | null;
  private readonly explicitFetchImpl?: FetchLike;
  private readonly pollIntervalMs: number;

  constructor(options: ApiClientOptions = {}) {
    this.locationSearch = options.locationSearch;
    this.doc = options.doc !== undefined ? options.doc : typeof document !== 'undefined' ? document : null;
    this.explicitSidecarFetch = options.sidecarFetch;
    this.explicitFetchImpl = options.fetchImpl;
    this.pollIntervalMs = options.pollIntervalMs ?? 1500;
  }

  private getSearchString(): string {
    if (this.locationSearch !== undefined) return this.locationSearch;
    if (typeof window !== 'undefined' && window.location) return window.location.search ?? '';
    return '';
  }

  private getSidecarFetch(): FetchLike | undefined {
    if (this.explicitSidecarFetch !== undefined) {
      return this.explicitSidecarFetch ?? undefined;
    }
    if (typeof window !== 'undefined' && typeof window.sidecar?.fetch === 'function') {
      return window.sidecar.fetch.bind(window.sidecar);
    }
    return undefined;
  }

  private getFetchImpl(): FetchLike {
    if (this.explicitFetchImpl) return this.explicitFetchImpl;
    return globalThis.fetch.bind(globalThis);
  }

  getSidecarToken(): string {
    try {
      return new URLSearchParams(this.getSearchString()).get('token') ?? '';
    } catch {
      return '';
    }
  }

  getCsrfToken(): string {
    return (
      this.doc?.querySelector('meta[name="agy-dart-token"]')?.getAttribute('content') ?? ''
    );
  }

  detectMode(): ClientAuthMode {
    if (this.getSidecarFetch() || this.getSidecarToken()) {
      return 'sidecar-app';
    }
    return 'standalone';
  }

  async raw(url: string, init: RequestInit = {}): Promise<Response> {
    const headers = new Headers(init.headers ?? {});
    const sidecarToken = this.getSidecarToken();
    const csrfToken = this.getCsrfToken();

    if (sidecarToken && !headers.has('X-Sidecar-Token')) {
      headers.set('X-Sidecar-Token', sidecarToken);
    }
    if (csrfToken && !headers.has('X-Agy-Dart-Token')) {
      headers.set('X-Agy-Dart-Token', csrfToken);
    }

    const method = (init.method ?? 'GET').toUpperCase();
    let body = init.body;
    if (method === 'POST') {
      if (!headers.has('Content-Type')) {
        headers.set('Content-Type', 'application/json');
      }
      if (body === undefined) {
        body = '{}';
      }
    }

    const fetchOpts: RequestInit = { ...init, method, headers };
    if (body !== undefined) {
      fetchOpts.body = body;
    }

    const sidecarFetch = this.getSidecarFetch();
    if (sidecarFetch) {
      return sidecarFetch(url, fetchOpts);
    }
    return this.getFetchImpl()(url, fetchOpts);
  }

  async request<P extends OptionalPayloadEndpoints>(
    path: P,
    payload?: ApiEndpoints[P]['request'],
    init?: Omit<RequestInit, 'method' | 'body'>
  ): Promise<ApiEndpoints[P]['response']>;
  async request<P extends keyof ApiEndpoints>(
    path: P,
    payload: ApiEndpoints[P]['request'],
    init?: Omit<RequestInit, 'method' | 'body'>
  ): Promise<ApiEndpoints[P]['response']>;
  async request<P extends keyof ApiEndpoints>(
    path: P,
    payload?: ApiEndpoints[P]['request'],
    init: Omit<RequestInit, 'method' | 'body'> = {}
  ): Promise<ApiEndpoints[P]['response']> {
    const res = await this.raw(path, {
      ...init,
      method: 'POST',
      body: JSON.stringify(payload ?? {}),
    });

    const text = await res.text();
    let parsed: unknown = undefined;
    if (text) {
      try {
        parsed = JSON.parse(text);
      } catch {
        if (res.ok) {
          throw new ApiClientError(res.status, path, `Invalid JSON response for ${path}`, text);
        }
        parsed = undefined;
      }
    }

    if (!res.ok) {
      const apiErr = parsed as Partial<ApiError> | undefined;
      const msg =
        (apiErr && typeof apiErr.error === 'string' && apiErr.error) ||
        `HTTP ${res.status} for ${path}`;
      throw new ApiClientError(res.status, path, msg, parsed ?? text);
    }

    return parsed as ApiEndpoints[P]['response'];
  }

  connectIslandStream(
    handlers: IslandStreamHandlers,
    params: IslandStateRequest = {}
  ): IslandStreamSubscription {
    let stopped = false;
    let pollTimer: ReturnType<typeof setTimeout> | null = null;
    let reconnectTimer: ReturnType<typeof setTimeout> | null = null;
    let abortController: AbortController | null = null;
    let backoffMs = 1000;

    const clearTimers = () => {
      if (pollTimer !== null) {
        clearTimeout(pollTimer);
        pollTimer = null;
      }
      if (reconnectTimer !== null) {
        clearTimeout(reconnectTimer);
        reconnectTimer = null;
      }
      if (abortController) {
        try {
          abortController.abort();
        } catch {
          // ignore
        }
        abortController = null;
      }
    };

    const startPolling = () => {
      if (stopped) return;
      handlers.onTransportChange?.('polling');
      const pollOnce = async () => {
        if (stopped) return;
        try {
          const snap = await this.request('/api/island-state', params);
          if (!stopped) handlers.onSnapshot(snap);
        } catch (err) {
          if (!stopped) handlers.onError?.(err);
        } finally {
          if (!stopped) {
            pollTimer = setTimeout(() => {
              void pollOnce();
            }, this.pollIntervalMs);
          }
        }
      };
      void pollOnce();
    };

    const scheduleSseReconnect = () => {
      if (stopped) return;
      const delay = backoffMs;
      backoffMs = Math.min(10000, Math.round(backoffMs * 1.8));
      reconnectTimer = setTimeout(() => {
        reconnectTimer = null;
        if (!stopped) void connectSse();
      }, delay);
    };

    const buildStreamUrl = (): string => {
      const qp = new URLSearchParams();
      if (params.conversationId) qp.set('conversationId', params.conversationId);
      if (params.sessionId) qp.set('sessionId', params.sessionId);
      if (params.scope) qp.set('scope', params.scope);
      if (params.autoFollow !== undefined && params.autoFollow !== null) {
        qp.set('autoFollow', String(params.autoFollow));
      }
      const qs = qp.toString();
      return qs ? `/api/island-stream?${qs}` : '/api/island-stream';
    };

    const connectSse = async () => {
      if (stopped) return;
      // SidecarAppFront does not serve KindStream (/api/island-stream returns 404),
      // so skip the SSE probe in sidecar-app mode and poll /api/island-state directly.
      if (this.detectMode() === 'sidecar-app') {
        startPolling();
        return;
      }

      const controller = typeof AbortController === 'function' ? new AbortController() : null;
      abortController = controller;

      try {
        const headers = new Headers({ Accept: 'text/event-stream' });
        const csrfToken = this.getCsrfToken();
        const sidecarToken = this.getSidecarToken();
        if (csrfToken) headers.set('X-Agy-Dart-Token', csrfToken);
        if (sidecarToken) headers.set('X-Sidecar-Token', sidecarToken);

        const res = await this.getFetchImpl()(buildStreamUrl(), {
          method: 'GET',
          headers,
          signal: controller?.signal,
        });

        if (res.status === 404 || res.status === 405) {
          startPolling();
          return;
        }

        if (!res.ok || !res.body || typeof res.body.getReader !== 'function') {
          scheduleSseReconnect();
          return;
        }

        handlers.onTransportChange?.('sse');
        backoffMs = 1000;
        const reader = res.body.getReader();
        const decoder = new TextDecoder();
        let buffer = '';

        while (!stopped) {
          const { done, value } = await reader.read();
          if (done) break;
          if (!value) continue;
          buffer += decoder.decode(value, { stream: true });
          const lines = buffer.split(/\r?\n/);
          buffer = lines.pop() ?? '';
          for (const line of lines) {
            if (!line.startsWith('data:')) continue;
            const rawJson = line.slice(5).trim();
            if (!rawJson) continue;
            try {
              const parsed = JSON.parse(rawJson) as IslandSnapshotEvent;
              handlers.onSnapshot(parsed);
            } catch (err) {
              handlers.onError?.(err);
            }
          }
        }
        if (!stopped) scheduleSseReconnect();
      } catch (err) {
        if (!stopped) {
          handlers.onError?.(err);
          scheduleSseReconnect();
        }
      } finally {
        if (abortController === controller) {
          abortController = null;
        }
      }
    };

    void connectSse();

    return {
      stop: () => {
        stopped = true;
        clearTimers();
      },
    };
  }
}

export function createApiClient(options: ApiClientOptions = {}): ApiClient {
  return new ApiClient(options);
}
