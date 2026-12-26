import {
  buildResizeMessage,
  getFramelessNativeBridge,
  postFramelessIslandMessage,
} from './macos-bridge';
import type { DashboardState } from './store-types';

export interface FramelessControllerDeps {
  getState: () => DashboardState;
  patch: (partial: Partial<DashboardState>) => void;
  doc: Document | null;
  win: Window | null;
  onPopoutTick: () => void;
}

export interface FramelessController {
  syncBounds: (animate?: boolean, force?: boolean) => void;
  expand: (opts?: { lock?: boolean; animate?: boolean }) => void;
  collapse: (opts?: { force?: boolean; animate?: boolean; suppressHoverUntilExit?: boolean }) => void;
  bindListeners: () => void;
  unbindListeners: () => void;
  startPopoutWorker: () => void;
  stopPopoutWorker: () => void;
  clearTimers: () => void;
  clearHoverSuppress: () => void;
  markPolled: () => void;
}

export function createFramelessController(deps: FramelessControllerDeps): FramelessController {
  const { getState, patch, doc, win, onPopoutTick } = deps;
  let popoutWorker: Worker | null = null;
  let lastAutoPollMs = 0;
  let hoverExpandTimer: ReturnType<typeof setTimeout> | null = null;
  let hoverCollapseTimer: ReturnType<typeof setTimeout> | null = null;
  let suppressHoverExpandUntil = 0;
  let lastBoundsKey = '';
  let framelessCleanupFns: Array<() => void> = [];

  function syncFramelessBounds(animate = true, force = false): void {
    if (!getState().isFramelessIsland) return;
    if (doc) {
      doc.documentElement.setAttribute(
        'data-island-state',
        getState().islandExpanded ? 'expanded' : 'collapsed'
      );
    }
    const msg = buildResizeMessage({
      expanded: getState().islandExpanded,
      locked: getState().islandLocked,
      palette: getState().palette,
      animate,
      showQuota: getState().popoutShowQuota,
      doc,
    });
    const key = `${msg.expanded ? 1 : 0}:${msg.locked ? 1 : 0}:${msg.width}:${msg.height}:${msg.radius}`;
    if (!force && key === lastBoundsKey) return;
    lastBoundsKey = key;
    postFramelessIslandMessage(msg, win ?? undefined);
  }

  function expandFramelessIsland(opts: { lock?: boolean; animate?: boolean } = {}): void {
    if (!getState().isFramelessIsland) return;
    if (hoverCollapseTimer !== null) {
      clearTimeout(hoverCollapseTimer);
      hoverCollapseTimer = null;
    }
    if (hoverExpandTimer !== null) {
      clearTimeout(hoverExpandTimer);
      hoverExpandTimer = null;
    }
    suppressHoverExpandUntil = 0;
    const nextLocked = opts.lock ? true : getState().islandLocked;
    patch({ islandExpanded: true, islandLocked: nextLocked });
    if (opts.lock) {
      postFramelessIslandMessage({ type: 'setLocked', locked: true }, win ?? undefined);
    }
    syncFramelessBounds(opts.animate !== false, true);
  }

  function collapseFramelessIsland(
    opts: { force?: boolean; animate?: boolean; suppressHoverUntilExit?: boolean } = {}
  ): void {
    if (!getState().isFramelessIsland) return;
    if (hoverExpandTimer !== null) {
      clearTimeout(hoverExpandTimer);
      hoverExpandTimer = null;
    }
    if (hoverCollapseTimer !== null) {
      clearTimeout(hoverCollapseTimer);
      hoverCollapseTimer = null;
    }
    if (!opts.force && (getState().islandLocked || getState().popoutQuickBusyKind || getState().appearanceMenuOpen)) {
      return;
    }
    if (opts.force && opts.suppressHoverUntilExit) {
      suppressHoverExpandUntil = Date.now() + 900;
    }
    const clearLock = Boolean(opts.force && getState().islandLocked);
    patch({
      islandExpanded: false,
      ...(clearLock ? { islandLocked: false } : {}),
      ...(opts.force ? { appearanceMenuOpen: false } : {}),
    });
    if (clearLock) {
      postFramelessIslandMessage({ type: 'setLocked', locked: false }, win ?? undefined);
    }
    syncFramelessBounds(opts.animate !== false, true);
  }

  function handleFramelessPointerEnter(): void {
    if (!getState().isFramelessIsland) return;
    if (hoverCollapseTimer !== null) {
      clearTimeout(hoverCollapseTimer);
      hoverCollapseTimer = null;
    }
    if (Date.now() < suppressHoverExpandUntil) return;
    if (!getState().islandExpanded && hoverExpandTimer === null) {
      hoverExpandTimer = setTimeout(() => {
        hoverExpandTimer = null;
        if (Date.now() < suppressHoverExpandUntil) return;
        expandFramelessIsland({ lock: false });
      }, 110);
    }
  }

  function handleFramelessPointerLeave(immediate = false): void {
    if (!getState().isFramelessIsland) return;
    suppressHoverExpandUntil = 0;
    if (hoverExpandTimer !== null) {
      clearTimeout(hoverExpandTimer);
      hoverExpandTimer = null;
    }
    if (!getState().islandExpanded || getState().islandLocked) return;
    if (immediate) {
      if (hoverCollapseTimer !== null) {
        clearTimeout(hoverCollapseTimer);
        hoverCollapseTimer = null;
      }
      collapseFramelessIsland({ force: false });
      return;
    }
    if (hoverCollapseTimer === null) {
      hoverCollapseTimer = setTimeout(() => {
        hoverCollapseTimer = null;
        collapseFramelessIsland({ force: false });
      }, 260);
    }
  }

  function bindFramelessListeners(): void {
    if (!getState().isFramelessIsland || framelessCleanupFns.length > 0) return;

    if (typeof window !== 'undefined' && (!win || win === window)) {
      window.__agyIslandNativePointerEnter = () => {
        handleFramelessPointerEnter();
      };
      window.__agyIslandNativePointerLeave = (immediate = false) => {
        handleFramelessPointerLeave(Boolean(immediate));
      };
      window.__agyIslandNativeHostHide = () => {
        if (getState().isFramelessIsland && getState().islandExpanded && !getState().islandLocked) {
          collapseFramelessIsland({ force: false, animate: false });
        }
      };
      framelessCleanupFns.push(() => {
        try {
          delete window.__agyIslandNativePointerEnter;
          delete window.__agyIslandNativePointerLeave;
          delete window.__agyIslandNativeHostHide;
        } catch {
          // ignore
        }
      });
    } else if (win) {
      win.__agyIslandNativePointerEnter = () => {
        handleFramelessPointerEnter();
      };
      win.__agyIslandNativePointerLeave = (immediate = false) => {
        handleFramelessPointerLeave(Boolean(immediate));
      };
      win.__agyIslandNativeHostHide = () => {
        if (getState().isFramelessIsland && getState().islandExpanded && !getState().islandLocked) {
          collapseFramelessIsland({ force: false, animate: false });
        }
      };
      framelessCleanupFns.push(() => {
        try {
          delete win.__agyIslandNativePointerEnter;
          delete win.__agyIslandNativePointerLeave;
          delete win.__agyIslandNativeHostHide;
        } catch {
          // ignore
        }
      });
    }

    if (doc) {
      const rootEl = doc.documentElement;
      const onEnter = () => handleFramelessPointerEnter();
      const onLeave = () => handleFramelessPointerLeave(false);
      rootEl.addEventListener('mouseenter', onEnter);
      rootEl.addEventListener('mouseleave', onLeave);
      framelessCleanupFns.push(() => {
        rootEl.removeEventListener('mouseenter', onEnter);
        rootEl.removeEventListener('mouseleave', onLeave);
      });

      const onDocClickCapture = (ev: MouseEvent) => {
        if (!getFramelessNativeBridge(win ?? undefined)) return;
        const target = ev.target as HTMLElement | null;
        const anchor = target?.closest?.('a[href]') as HTMLAnchorElement | null;
        const href = anchor?.getAttribute('href')?.trim() ?? '';
        if (!href || !/^https?:\/\//i.test(href)) return;
        try {
          const targetOrigin = new URL(href).origin;
          const curOrigin = win?.location?.href ? new URL(win.location.href).origin : '';
          if (!curOrigin || targetOrigin !== curOrigin) {
            ev.preventDefault();
            postFramelessIslandMessage({ type: 'openExternal', url: href }, win ?? undefined);
          }
        } catch {
          // ignore malformed URL
        }
      };
      doc.addEventListener('click', onDocClickCapture, true);
      framelessCleanupFns.push(() => doc.removeEventListener('click', onDocClickCapture, true));

      const onEscape = (ev: KeyboardEvent) => {
        if (ev.key !== 'Escape' || !getState().isFramelessIsland || !getState().islandExpanded) return;
        if (getState().appearanceMenuOpen) {
          patch({ appearanceMenuOpen: false });
          return;
        }
        ev.preventDefault();
        collapseFramelessIsland({ force: true, suppressHoverUntilExit: true });
      };
      doc.addEventListener('keydown', onEscape);
      framelessCleanupFns.push(() => doc.removeEventListener('keydown', onEscape));
    }

    if (win && typeof win.addEventListener === 'function') {
      const onBlur = () => {
        if (getState().isFramelessIsland && getState().islandExpanded && !getState().islandLocked) {
          handleFramelessPointerLeave(false);
        }
      };
      win.addEventListener('blur', onBlur);
      framelessCleanupFns.push(() => win.removeEventListener('blur', onBlur));
    }
  }

  function unbindFramelessListeners(): void {
    for (const fn of framelessCleanupFns) fn();
    framelessCleanupFns = [];
  }

  function startPopoutWorker(): void {
    if (!getState().isPopoutWindow || popoutWorker || typeof Worker !== 'function') return;
    try {
      const worker = new Worker('/ui/popout-worker.js');
      worker.onmessage = (ev: MessageEvent<{ type?: string }>) => {
        if (ev.data?.type && ev.data.type !== 'tick') return;
        const now = Date.now();
        if (now - lastAutoPollMs < 900) return;
        lastAutoPollMs = now;
        onPopoutTick();
      };
      worker.onerror = () => {
        stopPopoutWorker();
      };
      popoutWorker = worker;
    } catch {
      popoutWorker = null;
    }
  }

  function stopPopoutWorker(): void {
    if (!popoutWorker) return;
    try {
      popoutWorker.postMessage({ type: 'stop' });
    } catch {
      // ignore
    }
    try {
      popoutWorker.terminate();
    } catch {
      // ignore
    }
    popoutWorker = null;
  }

  function clearTimers(): void {
    if (hoverExpandTimer !== null) {
      clearTimeout(hoverExpandTimer);
      hoverExpandTimer = null;
    }
    if (hoverCollapseTimer !== null) {
      clearTimeout(hoverCollapseTimer);
      hoverCollapseTimer = null;
    }
  }

  return {
    syncBounds: syncFramelessBounds,
    expand: expandFramelessIsland,
    collapse: collapseFramelessIsland,
    bindListeners: bindFramelessListeners,
    unbindListeners: unbindFramelessListeners,
    startPopoutWorker,
    stopPopoutWorker,
    clearTimers,
    clearHoverSuppress: () => {
      suppressHoverExpandUntil = 0;
    },
    markPolled: () => {
      lastAutoPollMs = Date.now();
    },
  };
}
