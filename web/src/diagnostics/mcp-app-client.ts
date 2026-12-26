export const PROTOCOL_VERSION = '2026-01-26';

export interface AppInfo {
  name: string;
  version: string;
}

export interface HostCapabilities {
  serverTools?: boolean | Record<string, unknown>;
  [key: string]: unknown;
}

export interface HostContext {
  theme?: string;
  styles?: {
    variables?: Record<string, unknown>;
  };
}

export interface DiagnosticsToolResult {
  isError?: boolean;
  structuredContent?: Record<string, unknown>;
  content?: Array<{ type?: string; text?: string }>;
}

export type DiagnosticsViewState =
  | { kind: 'connecting' }
  | { kind: 'loading' }
  | { kind: 'cancelled' }
  | { kind: 'error'; message: string; activeTool: string }
  | { kind: 'payload'; payload: Record<string, unknown>; activeTool: string };

const ALLOWED_HOST_COLOR_VARS = new Set([
  '--color-background-primary',
  '--color-background-secondary',
  '--color-background-tertiary',
  '--color-background-info',
  '--color-background-success',
  '--color-background-warning',
  '--color-background-danger',
  '--color-text-primary',
  '--color-text-secondary',
  '--color-text-tertiary',
  '--color-text-info',
  '--color-text-success',
  '--color-text-warning',
  '--color-text-danger',
  '--color-border-primary',
  '--color-border-secondary',
]);

const ALLOWED_HOST_FONT_VARS = new Set(['--font-sans']);
// Rejects control characters, CSS blocks, and CSS url/var/expression functions in host-supplied variables.
const UNSAFE_CSS_VAL_RE =
  /[\u0000-\u001f\u007f;{}]|(?:url|image-set|expression|var)\s*\(|@import|javascript:/i;
const SAFE_COLOR_VAL_RE = /^[#a-zA-Z0-9(),.%\s/+_-]+$/;
const SAFE_FONT_VAL_RE = /^[a-zA-Z0-9\s,'"-]+$/;

export function readEmbeddedAppInfo(doc: Document | null = typeof document !== 'undefined' ? document : null): AppInfo {
  const fallback: AppInfo = { name: 'agy-dart-diagnostics', version: '0.0.0' };
  const el = doc?.getElementById('agy-app-info');
  const raw = el?.textContent?.trim();
  if (!raw) return fallback;
  try {
    const parsed = JSON.parse(raw) as Partial<AppInfo>;
    if (
      parsed &&
      typeof parsed === 'object' &&
      typeof parsed.name === 'string' &&
      parsed.name.trim() &&
      typeof parsed.version === 'string' &&
      parsed.version.trim()
    ) {
      return { name: parsed.name.trim(), version: parsed.version.trim() };
    }
  } catch {
    // ignore malformed app-info script tag
  }
  return fallback;
}

export function isSafeHostCssValue(key: string, rawVal: unknown): rawVal is string {
  if (typeof rawVal !== 'string') return false;
  const val = rawVal.trim();
  if (!val || UNSAFE_CSS_VAL_RE.test(val)) return false;
  if (ALLOWED_HOST_COLOR_VARS.has(key)) {
    return val.length <= 128 && SAFE_COLOR_VAL_RE.test(val);
  }
  if (ALLOWED_HOST_FONT_VARS.has(key)) {
    return val.length <= 256 && SAFE_FONT_VAL_RE.test(val);
  }
  return false;
}

export function applyHostContext(
  ctx: unknown,
  doc: Document | null = typeof document !== 'undefined' ? document : null
): void {
  if (!ctx || typeof ctx !== 'object' || !doc?.documentElement) return;
  const hostCtx = ctx as HostContext;
  if (hostCtx.theme === 'dark' || hostCtx.theme === 'light') {
    doc.documentElement.dataset.theme = hostCtx.theme;
    doc.documentElement.style.colorScheme = hostCtx.theme;
  }
  const vars = hostCtx.styles?.variables;
  if (vars && typeof vars === 'object') {
    for (const [k, v] of Object.entries(vars)) {
      if (isSafeHostCssValue(k, v)) {
        doc.documentElement.style.setProperty(k, v.trim());
      }
    }
  }
}

export function extractResultPayload(toolResult: unknown): Record<string, unknown> | null {
  if (!toolResult || typeof toolResult !== 'object') return null;
  const res = toolResult as DiagnosticsToolResult;
  if (res.structuredContent && typeof res.structuredContent === 'object') {
    return res.structuredContent;
  }
  const content = Array.isArray(res.content) ? res.content : [];
  for (const block of content) {
    if (block && block.type === 'text' && typeof block.text === 'string') {
      try {
        const parsed = JSON.parse(block.text);
        if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
          return parsed as Record<string, unknown>;
        }
      } catch {
        // ignore non-JSON text blocks
      }
    }
  }
  return null;
}

export function buildSafeRefreshArgs(
  activeTool: string,
  lastToolArgs: Record<string, unknown>
): Record<string, unknown> {
  if (activeTool === 'ctx_stats') {
    const safe: Record<string, unknown> = { reset: false };
    if (typeof lastToolArgs.sessionId === 'string' && lastToolArgs.sessionId.trim()) {
      safe.sessionId = lastToolArgs.sessionId;
    }
    if (typeof lastToolArgs.cwd === 'string' && lastToolArgs.cwd.trim()) {
      safe.cwd = lastToolArgs.cwd;
    }
    return safe;
  }
  const safe: Record<string, unknown> = {};
  if (typeof lastToolArgs.cwd === 'string' && lastToolArgs.cwd.trim()) {
    safe.cwd = lastToolArgs.cwd;
  }
  return safe;
}

export function inferToolFromPayload(payload: Record<string, unknown>): string {
  if (payload.kind === 'ctx_doctor' || payload.doctor) return 'ctx_doctor';
  if (payload.kind === 'ctx_stats' || payload.stats) return 'ctx_stats';
  return '';
}

interface PendingRpc {
  resolve: (val: unknown) => void;
  reject: (err: Error) => void;
  cancel: () => void;
}

export interface McpAppClientSnapshot {
  view: DiagnosticsViewState;
  hostCapabilities: HostCapabilities;
  isRefreshing: boolean;
  tornDown: boolean;
}

export interface McpAppClientOptions {
  win?: Window;
  doc?: Document;
  rootEl?: HTMLElement | null;
  requestTimeoutMs?: number;
  onStateChange: (snapshot: McpAppClientSnapshot) => void;
}

export interface McpAppClientController {
  refresh: () => Promise<void>;
  reportSize: () => void;
  teardown: () => void;
}

export function createMcpAppClient(options: McpAppClientOptions): McpAppClientController {
  const win = options.win ?? window;
  const doc = options.doc ?? document;
  const timeoutMs = options.requestTimeoutMs ?? 15000;

  let nextReqId = 1;
  const pending = new Map<number, PendingRpc>();
  let hostCapabilities: HostCapabilities = {};
  let activeTool = '';
  let lastToolArgs: Record<string, unknown> = {};
  let lastRenderedPayload: Record<string, unknown> | null = null;
  let view: DiagnosticsViewState = { kind: 'connecting' };
  let isRefreshing = false;
  let tornDown = false;
  let resizeRafId: number | null = null;
  let lastReportedWidth = 0;
  let lastReportedHeight = 0;
  let resizeObserver: ResizeObserver | null = null;

  const emitState = () => {
    options.onStateChange({
      view,
      hostCapabilities,
      isRefreshing,
      tornDown,
    });
  };

  let lockedHostOrigin: string | null = null;
  if (doc.referrer) {
    try {
      const refOrigin = new URL(doc.referrer).origin;
      if (refOrigin && refOrigin !== 'null') {
        lockedHostOrigin = refOrigin;
      }
    } catch {
      // ignore invalid referrer
    }
  }

  const postMessageRpc = (msg: Record<string, unknown>) => {
    if (win.parent && win.parent !== win) {
      win.parent.postMessage(msg, lockedHostOrigin ?? '*');
    }
  };

  const sendRequest = (method: string, params: Record<string, unknown>): Promise<unknown> => {
    return new Promise((resolve, reject) => {
      const id = nextReqId++;
      const timer = setTimeout(() => {
        pending.delete(id);
        reject(new Error(`Host RPC timeout: ${method}`));
      }, timeoutMs);
      pending.set(id, {
        resolve: (val) => {
          clearTimeout(timer);
          resolve(val);
        },
        reject: (err) => {
          clearTimeout(timer);
          reject(err);
        },
        cancel: () => {
          clearTimeout(timer);
          reject(new Error('Resource torn down'));
        },
      });
      postMessageRpc({ jsonrpc: '2.0', id, method, params });
    });
  };

  const sendNotification = (method: string, params: Record<string, unknown> = {}) => {
    postMessageRpc({ jsonrpc: '2.0', method, params });
  };

  const measureContentSize = (): { width: number; height: number } => {
    const rootEl = options.rootEl ?? doc.getElementById('root');
    let rect: DOMRect | null = null;
    if (rootEl && typeof rootEl.getBoundingClientRect === 'function') {
      try {
        rect = rootEl.getBoundingClientRect();
      } catch {
        rect = null;
      }
    }
    const rawH =
      (rect && Number.isFinite(rect.height) && rect.height > 0 ? rect.height : 0) ||
      (rootEl && Number(rootEl.offsetHeight) > 0 ? Number(rootEl.offsetHeight) : 0) ||
      (rootEl && Number(rootEl.scrollHeight) > 0 ? Number(rootEl.scrollHeight) : 0) ||
      (doc.documentElement && Number(doc.documentElement.scrollHeight) > 0
        ? Number(doc.documentElement.scrollHeight)
        : 0) ||
      160;
    const rawW =
      (rootEl && Number(rootEl.scrollWidth) > 0 ? Number(rootEl.scrollWidth) : 0) ||
      (rect && Number.isFinite(rect.width) && rect.width > 0 ? rect.width : 0) ||
      (rootEl && Number(rootEl.offsetWidth) > 0 ? Number(rootEl.offsetWidth) : 0) ||
      (doc.documentElement && Number(doc.documentElement.scrollWidth) > 0
        ? Number(doc.documentElement.scrollWidth)
        : 0) ||
      480;
    return { width: Math.ceil(rawW), height: Math.ceil(rawH) };
  };

  const reportSize = () => {
    if (tornDown || resizeRafId !== null) return;
    const raf =
      typeof win.requestAnimationFrame === 'function'
        ? win.requestAnimationFrame.bind(win)
        : (cb: FrameRequestCallback) => setTimeout(() => cb(0), 0) as unknown as number;
    resizeRafId = raf(() => {
      resizeRafId = null;
      if (tornDown) return;
      const { width, height } = measureContentSize();
      if (width === lastReportedWidth && height === lastReportedHeight) return;
      lastReportedWidth = width;
      lastReportedHeight = height;
      sendNotification('ui/notifications/size-changed', { width, height });
    });
  };

  const handleToolResult = (toolResult: unknown) => {
    const res = toolResult as DiagnosticsToolResult | null;
    if (res && res.isError) {
      const errText =
        (Array.isArray(res.content) && res.content[0]?.text) || 'Tool returned an error.';
      view = { kind: 'error', message: errText, activeTool };
      emitState();
      reportSize();
      return;
    }
    const payload = extractResultPayload(toolResult);
    if (payload) {
      lastRenderedPayload = payload;
      const inferred = inferToolFromPayload(payload);
      if (inferred) activeTool = inferred;
      view = { kind: 'payload', payload, activeTool };
      emitState();
      reportSize();
    } else {
      view = { kind: 'error', message: 'Empty diagnostic result.', activeTool };
      emitState();
      reportSize();
    }
  };

  const teardown = () => {
    if (tornDown) return;
    tornDown = true;
    if (resizeRafId !== null) {
      if (typeof win.cancelAnimationFrame === 'function') {
        try {
          win.cancelAnimationFrame(resizeRafId);
        } catch {
          // ignore
        }
      }
      resizeRafId = null;
    }
    for (const [, p] of pending) {
      p.cancel();
    }
    pending.clear();
    if (resizeObserver && typeof resizeObserver.disconnect === 'function') {
      try {
        resizeObserver.disconnect();
      } catch {
        // ignore
      }
    }
    if (typeof win.removeEventListener === 'function') {
      try {
        win.removeEventListener('message', onHostMessage);
      } catch {
        // ignore
      }
    }
    emitState();
  };

  const onHostMessage = (event: MessageEvent) => {
    if (tornDown) return;
    if (win.parent && win.parent !== win && event.source !== win.parent) return;
    const rawOrigin = typeof event.origin === 'string' ? event.origin : '';
    if (!rawOrigin || rawOrigin !== rawOrigin.trim() || rawOrigin === 'null') return;
    let msgOrigin: string | null = null;
    try {
      const parsed = new URL(rawOrigin);
      if ((parsed.protocol === 'https:' || parsed.protocol === 'http:') && parsed.origin === rawOrigin) {
        msgOrigin = parsed.origin;
      }
    } catch {
      msgOrigin = null;
    }
    if (!msgOrigin) return;
    if (lockedHostOrigin) {
      if (msgOrigin !== lockedHostOrigin) return;
    } else {
      lockedHostOrigin = msgOrigin;
    }
    const msg = event?.data as Record<string, unknown> | null;
    if (!msg || typeof msg !== 'object' || msg.jsonrpc !== '2.0') return;

    const method = typeof msg.method === 'string' ? msg.method : '';
    const hasId = msg.id !== undefined && msg.id !== null;

    if (method && hasId) {
      if (method === 'ping') {
        postMessageRpc({ jsonrpc: '2.0', id: msg.id, result: {} });
      } else if (method === 'ui/resource-teardown') {
        teardown();
        postMessageRpc({ jsonrpc: '2.0', id: msg.id, result: {} });
      } else {
        postMessageRpc({
          jsonrpc: '2.0',
          id: msg.id,
          error: { code: -32601, message: `Method not found: ${method}` },
        });
      }
      return;
    }

    if (!method && hasId) {
      if (typeof msg.id !== 'number' || !Number.isFinite(msg.id)) return;
      const p = pending.get(msg.id);
      if (p) {
        pending.delete(msg.id);
        const rpcErr = msg.error as { message?: string } | undefined;
        if (rpcErr) {
          p.reject(new Error(rpcErr.message || 'RPC error'));
        } else {
          p.resolve(msg.result);
        }
      }
      return;
    }

    const params = (msg.params && typeof msg.params === 'object' ? msg.params : {}) as Record<
      string,
      unknown
    >;

    switch (method) {
      case 'ui/notifications/host-context-changed':
        applyHostContext(params, doc);
        break;
      case 'ui/notifications/tool-input':
        if (params.arguments && typeof params.arguments === 'object') {
          lastToolArgs = params.arguments as Record<string, unknown>;
        }
        if (!lastRenderedPayload) {
          view = { kind: 'loading' };
          emitState();
          reportSize();
        }
        break;
      case 'ui/notifications/tool-result':
        handleToolResult(msg.params);
        break;
      case 'ui/notifications/tool-cancelled':
        view = { kind: 'cancelled' };
        emitState();
        reportSize();
        break;
      default:
        break;
    }
  };

  const refresh = async () => {
    if (tornDown || isRefreshing || !activeTool || !hostCapabilities.serverTools) return;
    isRefreshing = true;
    emitState();
    try {
      const res = await sendRequest('tools/call', {
        name: activeTool,
        arguments: buildSafeRefreshArgs(activeTool, lastToolArgs),
      });
      if (tornDown) return;
      isRefreshing = false;
      handleToolResult(res);
    } catch (err) {
      if (tornDown) return;
      isRefreshing = false;
      const msg = err instanceof Error ? err.message : String(err);
      view = { kind: 'error', message: `Refresh failed: ${msg}`, activeTool };
      emitState();
      reportSize();
    }
  };

  win.addEventListener('message', onHostMessage);

  const rootEl = options.rootEl ?? doc.getElementById('root');
  if (rootEl && typeof ResizeObserver === 'function') {
    resizeObserver = new ResizeObserver(() => reportSize());
    resizeObserver.observe(rootEl);
  }

  const appInfo = readEmbeddedAppInfo(doc);
  sendRequest('ui/initialize', {
    appInfo,
    appCapabilities: {},
    protocolVersion: PROTOCOL_VERSION,
  })
    .then((initRes) => {
      if (tornDown) return;
      if (initRes && typeof initRes === 'object') {
        const resObj = initRes as { hostCapabilities?: HostCapabilities; hostContext?: unknown };
        if (resObj.hostCapabilities && typeof resObj.hostCapabilities === 'object') {
          hostCapabilities = resObj.hostCapabilities;
        }
        applyHostContext(resObj.hostContext, doc);
      }
      sendNotification('ui/notifications/initialized', {});
      emitState();
      reportSize();
    })
    .catch(() => {
      // Standalone preview fallback without host frame
      if (!tornDown) reportSize();
    });

  return {
    refresh,
    reportSize,
    teardown,
  };
}
