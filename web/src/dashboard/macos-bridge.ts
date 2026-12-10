import type { UIPalette } from '../generated/api-contract';

export type MacIslandBridgeMessage =
  | {
      type: 'resize';
      width: number;
      height: number;
      radius: number;
      expanded: boolean;
      locked: boolean;
      animate: boolean;
    }
  | { type: 'setPin'; enabled: boolean }
  | { type: 'setHostOnly'; enabled: boolean }
  | { type: 'setLocked'; locked: boolean }
  | { type: 'focus' }
  | { type: 'startDrag' }
  | { type: 'copyText'; text: string }
  | { type: 'openExternal'; url: string }
  | { type: 'close' };

export type MacIslandBridgeMessageType = MacIslandBridgeMessage['type'];

export interface WKScriptMessageHandler {
  postMessage: (body: MacIslandBridgeMessage) => void;
}

declare global {
  interface Window {
    __agyIslandNativePointerEnter?: () => void;
    __agyIslandNativePointerLeave?: (immediate?: boolean) => void;
    __agyIslandNativeHostHide?: () => void;
    webkit?: {
      messageHandlers?: {
        agyIsland?: WKScriptMessageHandler;
      };
    };
  }
}

export function getFramelessNativeBridge(
  win: Window | undefined = typeof window !== 'undefined' ? window : undefined
): WKScriptMessageHandler | null {
  try {
    const handler = win?.webkit?.messageHandlers?.agyIsland;
    if (handler && typeof handler.postMessage === 'function') {
      return handler;
    }
  } catch {
    // ignore WKWebView bridge lookup failures
  }
  return null;
}

export function postFramelessIslandMessage(
  payload: MacIslandBridgeMessage,
  win: Window | undefined = typeof window !== 'undefined' ? window : undefined
): boolean {
  const bridge = getFramelessNativeBridge(win);
  if (!bridge) return false;
  try {
    bridge.postMessage(payload);
    return true;
  } catch {
    return false;
  }
}

export function isFramelessComicPalette(palette: UIPalette): boolean {
  return palette === 'kairos' || palette === 'pandora' || palette === 'echo3';
}

export function measureFramelessExpandedHeight(
  doc: Document | null = typeof document !== 'undefined' ? document : null,
  showQuota = true
): number {
  const fallback = showQuota ? 258 : 216;
  try {
    const shell = doc?.querySelector('.shell');
    if (shell) {
      const rectH =
        typeof shell.getBoundingClientRect === 'function'
          ? Number(shell.getBoundingClientRect()?.height || 0)
          : 0;
      const scrollH = Number((shell as HTMLElement).scrollHeight || 0);
      let raw = Math.ceil(Math.max(rectH, scrollH));
      const popover = doc?.getElementById('appearance-menu');
      if (popover && typeof popover.getBoundingClientRect === 'function') {
        const popBottom = Number(popover.getBoundingClientRect()?.bottom || 0);
        if (Number.isFinite(popBottom) && popBottom > raw) {
          raw = Math.ceil(popBottom + 6);
        }
      }
      if (Number.isFinite(raw) && raw >= 120) {
        return Math.max(172, Math.min(460, raw + 2));
      }
    }
  } catch {
    // fallback below
  }
  return fallback;
}

export function buildResizeMessage(opts: {
  expanded: boolean;
  locked: boolean;
  palette: UIPalette;
  animate: boolean;
  showQuota: boolean;
  doc?: Document | null;
}): Extract<MacIslandBridgeMessage, { type: 'resize' }> {
  const comic = isFramelessComicPalette(opts.palette);
  const width = opts.expanded ? 348 : 276;
  const height = opts.expanded ? measureFramelessExpandedHeight(opts.doc ?? null, opts.showQuota) : 36;
  const radius = comic ? 0 : opts.expanded ? 16 : 18;
  return {
    type: 'resize',
    width,
    height,
    radius,
    expanded: opts.expanded,
    locked: opts.locked,
    animate: opts.animate,
  };
}
