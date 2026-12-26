import type {
  CacheDiagResponse,
  HandoffBriefDTO,
  IslandSnapshotResponse,
  SearchScope,
  UILocale,
  UIPalette,
  UIThemeMode,
  WatchdogAction,
} from '../generated/api-contract';
import { ApiClient } from '../shared/api-client';
import {
  detectInitialLocale,
  saveLocale,
  t,
  type Locale,
} from '../shared/i18n';
import {
  applyPaletteMode,
  applyThemeMode,
  initThemeSync,
  resolveEffectiveTheme,
  syncThemeColorMeta,
} from '../shared/theme';
import {
  copyTextToClipboard,
  readMetaVersion,
} from './format';
import {
  buildCompactCommand,
  buildSemanticHandoffPrompt,
  persistHandoffGreetingPref,
  readStoredHandoffGreetingPref,
  sanitizeHandoffGreetingCustom,
} from './handoff-prompt';
import { postFramelessIslandMessage } from './macos-bridge';
import { createFramelessController } from './store-frameless';
import { createExemptionsAndGatesActions } from './store-gates';
import { createRemoteNotifyActions } from './store-remote-notify';
import {
  AUTO_UPDATE_KEY,
  DEFAULT_ACTIVE_CATEGORIES,
  EXEMPT_CATEGORIES_KEY,
  EXEMPT_CUSTOM_KEY,
  SAFETY_BURN_ALERT_KEY,
  TTL_NOTIFY_KEY,
  UPDATE_SOURCE_KEY,
  WARM_MIN_CTX_KEY,
  WD_DESKTOP_NOTIFY_KEY,
  readBoolPref,
  readIntPref,
  readRemoteNotifyUiPref,
  readStringListPref,
  readUpdateSource,
  writeBoolPref,
  type DashboardState,
  type DashboardStore,
  type DashboardStoreDeps,
  type EffectiveTheme,
} from './store-types';

export {
  ALL_REMOTE_NOTIFY_EVENTS,
  DEFAULT_ACTIVE_CATEGORIES,
  type DashboardState,
  type DashboardStore,
  type DashboardStoreDeps,
  type EffectiveTheme,
  type RemoteNotifyDraft,
  type RemoteNotifyEventKey,
  type SectionId,
  type UpdateSourceMode,
} from './store-types';

export function createDashboardStore(deps: DashboardStoreDeps = {}): DashboardStore {
  const api = deps.api ?? new ApiClient();
  const doc = deps.doc !== undefined ? deps.doc : typeof document !== 'undefined' ? document : null;
  const win = deps.win !== undefined ? deps.win : typeof window !== 'undefined' ? window : null;
  const storage =
    deps.storage !== undefined
      ? deps.storage
      : typeof localStorage !== 'undefined'
        ? localStorage
        : null;
  const pollIntervalMs = deps.pollIntervalMs ?? 5000;
  const locationSearch =
    deps.locationSearch ?? (win?.location?.search ?? '');

  const searchParams = new URLSearchParams(locationSearch);
  const isPopout =
    doc?.documentElement?.getAttribute('data-popout') === '1' ||
    searchParams.get('popout') === '1';
  const isFrameless =
    isPopout &&
    (doc?.documentElement?.getAttribute('data-frameless') === '1' ||
      searchParams.get('frameless') === '1');

  if (doc && isPopout) {
    doc.documentElement.setAttribute('data-popout', '1');
  }
  if (doc && isFrameless) {
    doc.documentElement.setAttribute('data-frameless', '1');
    doc.documentElement.setAttribute('data-island-state', 'collapsed');
  }

  const initialLocale = detectInitialLocale({
    search: locationSearch,
    storage,
  });

  let initialThemeMode: UIThemeMode = 'auto';
  let initialPalette: UIPalette = 'macaron';
  let initialEffective: EffectiveTheme = resolveEffectiveTheme('auto');
  let initialized = false;

  const stopThemeSync = initThemeSync({
    doc,
    storage,
    search: locationSearch,
    win,
    onChange: ({ themeMode, effectiveTheme, palette }) => {
      initialThemeMode = themeMode;
      initialEffective = effectiveTheme;
      initialPalette = palette;
      if (initialized) {
        if (
          state.themeMode !== themeMode ||
          state.palette !== palette ||
          state.effectiveTheme !== effectiveTheme
        ) {
          patch({ themeMode, palette, effectiveTheme });
        }
      }
    },
  });

  if (doc) {
    const modeAttr = doc.documentElement.getAttribute('data-theme-mode');
    if (modeAttr === 'auto' || modeAttr === 'light' || modeAttr === 'mocha') {
      initialThemeMode = modeAttr;
    }
    const effAttr = doc.documentElement.getAttribute('data-theme');
    if (effAttr === 'light' || effAttr === 'mocha') {
      initialEffective = effAttr;
    }
    const palAttr = doc.documentElement.getAttribute('data-palette');
    if (palAttr) {
      initialPalette = palAttr as UIPalette;
    }
  }

  let state: DashboardState = {
    version: readMetaVersion(doc),
    locale: initialLocale,
    themeMode: initialThemeMode,
    palette: initialPalette,
    effectiveTheme: initialEffective,
    scope: 'conversation',
    autoFollow: true,
    lockedConversationId: '',
    activeSection: 'kv-cache-card',

    loading: true,
    refreshing: false,
    disconnected: false,
    lastError: '',
    lastUpdatedMs: 0,

    stats: null,
    doctor: null,
    cacheDiag: null,
    watchdog: null,
    resume: null,
    safety: null,
    quota: null,
    island: null,
    versionStatus: null,

    appearanceMenuOpen: false,
    updateSourceMenuOpen: false,
    keepaliveMenuOpen: false,
    updateSource: readUpdateSource(storage),
    autoUpdateEnabled: readBoolPref(storage, AUTO_UPDATE_KEY, false),
    versionChecking: false,
    versionInstalling: false,
    versionInstalledMessage: '',
    versionUpdateError: '',
    versionBannerDismissed: false,
    quotaRefreshing: false,
    quotaStale: false,
    quotaFetchedAtMs: 0,
    popoutState: 'idle',
    popoutPinned: false,
    isPopoutWindow: isPopout,
    isFramelessIsland: isFrameless,

    islandExpanded: false,
    islandLocked: false,
    islandHostOnly: true,
    popoutShowQuota: true,
    islandAutoLaunch: false,
    popoutQuickBusyKind: '',
    popoutQuickCopyStatus: null,

    globalKeepaliveHydrated: false,
    globalKeepaliveMax: 0,
    ttlNotifyEnabled: readBoolPref(storage, TTL_NOTIFY_KEY, false),
    warmPending: false,
    errorViewerOpen: false,

    handoffOpen: false,
    handoffLoading: false,
    handoffError: '',
    handoffBrief: null,
    handoffGreeting: readStoredHandoffGreetingPref(storage),
    handoffCopyStatus: null,

    safetyDetailsOpen: false,
    safetyRefreshing: false,
    safetyBurnAlertEnabled: readBoolPref(storage, SAFETY_BURN_ALERT_KEY, false),
    safetyCopyStatus: null,

    watchdogDesktopNotify: readBoolPref(storage, WD_DESKTOP_NOTIFY_KEY, false),
    watchdogGuardOverride: null,
    watchdogCopyStatus: null,
    remoteNotify: readRemoteNotifyUiPref(storage),

    searchQuery: '',
    searchLoading: false,
    searchError: '',
    searchMode: 'idle',
    searchHits: [],
    searchChunks: [],
    searchChunksLabel: '',
    purgeLoading: false,
    purgeError: '',

    warmMinCtxPct: readIntPref(storage, WARM_MIN_CTX_KEY, 15, 0, 100),
    cutoffBytes: 46080,
    activeCategories: readStringListPref(storage, EXEMPT_CATEGORIES_KEY, DEFAULT_ACTIVE_CATEGORIES),
    customExtensions: readStringListPref(storage, EXEMPT_CUSTOM_KEY, []),
    exemptError: '',

    cliFilterEnabled: true,
    readDedupEnabled: true,
    maintenanceStatus: 'idle',
    maintenanceReclaimedBytes: 0,
  };

  if (doc) {
    doc.documentElement.lang = state.locale;
    doc.title = t(state.locale, 'pageTitle');
    syncThemeColorMeta(state.palette, state.effectiveTheme, doc);
  }
  initialized = true;

  const listeners = new Set<() => void>();
  let pollTimer: ReturnType<typeof setInterval> | null = null;
  let streamSub: { stop: () => void } | null = null;
  let started = false;
  let copyResetTimer: ReturnType<typeof setTimeout> | null = null;
  let searchRequestSeq = 0;
  let handoffRequestSeq = 0;
  let handoffBriefSessionId = '';
  let handoffBriefPinnedRescue = false;
  let globalKeepaliveActionSeq = 0;
  let inFlightGlobalKeepaliveCount = 0;

  let dragSuppressClickUntil = 0;
  let lastPrefsSeq = -1;
  let lastFocusSeq = -1;
  let lastPartialFailedEndpoints: string[] = [];
  let lastPartialErrorRaw = '';
  let lastDisconnectedFallback = false;

  function emit(): void {
    for (const fn of listeners) fn();
  }

  function patch(partial: Partial<DashboardState>): void {
    const prevSessionId = currentSessionId();
    state = { ...state, ...partial };
    const nextSessionId = currentSessionId();
    const sessionChanged = nextSessionId !== prevSessionId;
    if (sessionChanged) {
      handoffRequestSeq++;
      handoffBriefSessionId = '';
      handoffBriefPinnedRescue = false;
      if (state.handoffBrief !== null || state.handoffLoading || state.handoffError) {
        state = {
          ...state,
          handoffBrief: null,
          handoffLoading: false,
          handoffError: '',
        };
      }
    }
    emit();
    if (sessionChanged && state.handoffOpen) {
      void loadHandoffInternal();
    }
  }

  function isHandoffBriefForSession(
    brief: HandoffBriefDTO | null,
    expectedSessionId: string
  ): brief is HandoffBriefDTO {
    if (!brief) return false;
    if (handoffBriefSessionId !== expectedSessionId) return false;
    if (expectedSessionId && brief.sessionId !== expectedSessionId) {
      return false;
    }
    return true;
  }

  function isPinnedRescueBriefForSession(
    brief: HandoffBriefDTO | null,
    expectedSessionId: string
  ): brief is HandoffBriefDTO {
    return handoffBriefPinnedRescue && isHandoffBriefForSession(brief, expectedSessionId);
  }

  function getCurrentHandoffBrief(): HandoffBriefDTO | null {
    return isHandoffBriefForSession(state.handoffBrief, currentSessionId())
      ? state.handoffBrief
      : null;
  }

  function isSpecificSessionId(id: string | undefined): id is string {
    return Boolean(id && id !== 'default' && id !== 'all' && id !== 'app');
  }

  function currentSessionId(): string {
    if (!state.autoFollow && state.lockedConversationId) {
      return state.lockedConversationId;
    }
    if (isSpecificSessionId(state.island?.activeConversationId)) {
      return state.island!.activeConversationId;
    }
    if (isSpecificSessionId(state.stats?.sessionId)) {
      return state.stats!.sessionId;
    }
    if (isSpecificSessionId(state.cacheDiag?.sessionId)) {
      return state.cacheDiag!.sessionId;
    }
    return '';
  }

  async function copyViaIslandOrClipboard(text: string): Promise<boolean> {
    if (!text) return false;
    if (
      state.isFramelessIsland &&
      postFramelessIslandMessage({ type: 'copyText', text }, win ?? undefined)
    ) {
      return true;
    }
    return copyTextToClipboard(text, doc);
  }


  const frameless = createFramelessController({
    getState: () => state,
    patch,
    doc,
    win,
    onPopoutTick: () => void refreshAll(false),
  });
  const syncFramelessBounds = frameless.syncBounds;
  const expandFramelessIsland = frameless.expand;
  const collapseFramelessIsland = frameless.collapse;
  const bindFramelessListeners = frameless.bindListeners;
  const unbindFramelessListeners = frameless.unbindListeners;
  const startPopoutWorker = frameless.startPopoutWorker;
  const stopPopoutWorker = frameless.stopPopoutWorker;
  async function syncAppearanceToBackend(
    themeMode: UIThemeMode,
    palette: UIPalette,
    effectiveTheme: EffectiveTheme,
    locale: UILocale
  ): Promise<void> {
    await Promise.allSettled([
      api.request('/api/watchdog/action', {
        action: 'setUiAppearance',
        themeMode,
        palette,
        effectiveTheme,
      }),
      api.request('/api/popout', {
        action: 'setTheme',
        theme: effectiveTheme,
        palette,
        lang: locale,
      }),
    ]);
  }

  let quotaInFlight = false;

  async function refreshQuotaInBackground(): Promise<void> {
    if (quotaInFlight) return;
    quotaInFlight = true;
    try {
      const res = await api.request('/api/quota');
      patch({
        quota: res,
        quotaStale: false,
        quotaFetchedAtMs: Date.now(),
      });
    } catch {
      // keep existing quota snapshot if background refresh fails
    } finally {
      quotaInFlight = false;
    }
  }

  async function refreshAll(manual = false): Promise<void> {
    if (manual) patch({ refreshing: true });
    frameless.markPolled();
    const reqGlobalKeepaliveSeq = globalKeepaliveActionSeq;
    const sessionId = currentSessionId();
    const scope = state.scope;

    const curQuotaSnap =
      state.quota && 'quota' in state.quota ? state.quota.quota : state.island?.quota ?? null;
    if (!manual || !curQuotaSnap || (curQuotaSnap.available && !curQuotaSnap.manualOnly)) {
      void refreshQuotaInBackground();
    }

    const statsReq = api.request('/api/stats', {
      scope,
      ...(sessionId ? { sessionId } : {}),
    });
    const doctorReq = api.request('/api/doctor');
    const cacheDiagReq = api.request('/api/cache-diag', sessionId ? { sessionId } : undefined);
    const watchdogReq = api.request('/api/watchdog');
    const resumeReq = api.request('/api/resume', {
      scope,
      ...(sessionId ? { sessionId } : {}),
    });
    const safetyReq = api.request('/api/safety-audit');
    const versionReq = api.request('/api/version');

    const [
      statsRes,
      doctorRes,
      cacheDiagRes,
      watchdogRes,
      resumeRes,
      safetyRes,
      versionRes,
    ] = await Promise.allSettled([
      statsReq,
      doctorReq,
      cacheDiagReq,
      watchdogReq,
      resumeReq,
      safetyReq,
      versionReq,
    ]);

    const next: Partial<DashboardState> = {
      loading: false,
      refreshing: false,
    };

    let anySuccess = false;
    let firstErr = '';
    const failedEndpoints: string[] = [];
    const recordFailure = (name: string, reason: unknown): void => {
      failedEndpoints.push(name);
      if (!firstErr) {
        firstErr = reason instanceof Error ? reason.message : String(reason);
      }
    };

    if (statsRes.status === 'fulfilled') {
      next.stats = statsRes.value;
      next.cliFilterEnabled = statsRes.value.cliFilter;
      next.readDedupEnabled = statsRes.value.readDedup;
      anySuccess = true;
      if (statsRes.value.version && state.version === '--') {
        next.version = statsRes.value.version.startsWith('v')
          ? statsRes.value.version
          : `v${statsRes.value.version}`;
      }
    } else {
      recordFailure('stats', statsRes.reason);
    }

    if (doctorRes.status === 'fulfilled') {
      next.doctor = doctorRes.value;
      anySuccess = true;
    } else {
      recordFailure('doctor', doctorRes.reason);
    }

    if (cacheDiagRes.status === 'fulfilled') {
      next.cacheDiag = cacheDiagRes.value;
      anySuccess = true;
    } else {
      recordFailure('cache-diag', cacheDiagRes.reason);
    }

    if (watchdogRes.status === 'fulfilled') {
      next.watchdog = watchdogRes.value;
      const rawGlobalMax = watchdogRes.value.globalTtlKeepaliveMaxCount;
      if (typeof rawGlobalMax === 'number' && Number.isFinite(rawGlobalMax)) {
        next.globalKeepaliveHydrated = true;
        if (inFlightGlobalKeepaliveCount === 0 && globalKeepaliveActionSeq === reqGlobalKeepaliveSeq) {
          next.globalKeepaliveMax = Math.max(0, Math.min(20, Math.floor(rawGlobalMax)));
        }
      }
      anySuccess = true;
    } else {
      recordFailure('watchdog', watchdogRes.reason);
    }

    if (resumeRes.status === 'fulfilled') {
      next.resume = resumeRes.value;
      anySuccess = true;
    } else {
      recordFailure('resume', resumeRes.reason);
    }

    if (safetyRes.status === 'fulfilled') {
      next.safety = safetyRes.value;
      anySuccess = true;
    } else {
      recordFailure('safety', safetyRes.reason);
    }

    if (versionRes.status === 'fulfilled') {
      next.versionStatus = versionRes.value;
      anySuccess = true;
    } else {
      recordFailure('version', versionRes.reason);
    }

    if (anySuccess) {
      lastDisconnectedFallback = false;
      next.disconnected = false;
      if (failedEndpoints.length > 0) {
        lastPartialFailedEndpoints = failedEndpoints;
        lastPartialErrorRaw = firstErr || 'unknown error';
        next.lastError = t(state.locale, 'partialRefreshError', {
          endpoints: lastPartialFailedEndpoints.join(', '),
          err: lastPartialErrorRaw,
        });
      } else {
        lastPartialFailedEndpoints = [];
        lastPartialErrorRaw = '';
        next.lastError = '';
      }
      next.lastUpdatedMs = Date.now();
    } else {
      lastPartialFailedEndpoints = [];
      lastPartialErrorRaw = '';
      lastDisconnectedFallback = !firstErr;
      next.disconnected = true;
      next.lastError = firstErr || t(state.locale, 'disconnected');
    }

    patch(next);
  }

  function applyIslandStatusSync(snap: IslandSnapshotResponse): Partial<DashboardState> {
    const patchState: Partial<DashboardState> = {
      island: snap,
      loading: false,
      disconnected: false,
      lastUpdatedMs: Date.now(),
    };
    if (state.disconnected || lastDisconnectedFallback) {
      lastDisconnectedFallback = false;
      if (lastPartialFailedEndpoints.length === 0) {
        patchState.lastError = '';
      }
    }
    if (typeof snap.autoFollow === 'boolean') {
      patchState.autoFollow = snap.autoFollow;
    }
    const st = snap.status;
    if (st) {
      const nextPrefsSeq = Number.isFinite(st.prefsSeq) ? st.prefsSeq : -1;
      const firstSync = lastPrefsSeq < 0;
      if (firstSync || nextPrefsSeq !== lastPrefsSeq) {
        lastPrefsSeq = nextPrefsSeq;
        if (typeof st.alwaysOnTop === 'boolean') {
          patchState.popoutPinned = st.alwaysOnTop;
          if (state.isFramelessIsland && (firstSync || st.alwaysOnTop !== state.popoutPinned)) {
            postFramelessIslandMessage({ type: 'setPin', enabled: st.alwaysOnTop }, win ?? undefined);
          }
        }
        if (typeof st.hostOnly === 'boolean') {
          patchState.islandHostOnly = st.hostOnly;
          if (state.isFramelessIsland && (firstSync || st.hostOnly !== state.islandHostOnly)) {
            postFramelessIslandMessage({ type: 'setHostOnly', enabled: st.hostOnly }, win ?? undefined);
          }
        }
        if (typeof st.showQuota === 'boolean') {
          patchState.popoutShowQuota = st.showQuota;
        }
        if (typeof st.autoLaunch === 'boolean') {
          patchState.islandAutoLaunch = st.autoLaunch;
        }
      }
      const nextFocusSeq = Number.isFinite(st.focusSeq) ? st.focusSeq : 0;
      if (lastFocusSeq >= 0 && nextFocusSeq > lastFocusSeq && state.isFramelessIsland) {
        postFramelessIslandMessage({ type: 'focus' }, win ?? undefined);
        expandFramelessIsland({ lock: false });
      }
      lastFocusSeq = nextFocusSeq;
    }
    if (snap.quota && (!state.quota || ('ok' in state.quota && state.quota.ok))) {
      patchState.quota = { ok: true, quota: snap.quota };
    }
    return patchState;
  }

  function startIslandStream(): void {
    streamSub?.stop();
    streamSub = api.connectIslandStream(
      {
        onSnapshot: (snap: IslandSnapshotResponse) => {
          patch(applyIslandStatusSync(snap));
        },
        onError: () => {
          // Non-fatal: polling continues and SidecarApp may not expose island-stream SSE.
        },
      },
      {
        autoFollow: state.autoFollow,
        ...(state.lockedConversationId ? { conversationId: state.lockedConversationId } : {}),
      }
    );
  }

  function setCopyBadge(kind: DashboardState['handoffCopyStatus']): void {
    patch({ handoffCopyStatus: kind });
    if (copyResetTimer) clearTimeout(copyResetTimer);
    copyResetTimer = setTimeout(() => {
      patch({ handoffCopyStatus: null });
    }, 2200);
  }

  function loadHandoffInternal(
    mode: 'brief' | 'agent' = 'brief',
    opts: { forCopy?: boolean; pinRescue?: boolean } = {}
  ): Promise<HandoffBriefDTO | null> {
    const reqSessionId = currentSessionId();
    const reqSeq = ++handoffRequestSeq;
    const pinRescue = Boolean(opts.pinRescue);
    patch({ handoffLoading: true, handoffError: '' });

    const promise = (async (): Promise<HandoffBriefDTO | null> => {
      try {
        const res = await api.request('/api/handoff', {
          ...(reqSessionId ? { sessionId: reqSessionId } : {}),
          mode,
          ...(opts.forCopy ? { forCopy: true } : {}),
        });
        if (reqSeq !== handoffRequestSeq || currentSessionId() !== reqSessionId) {
          return null;
        }
        const rawBrief = res.brief ?? null;
        const mismatched = Boolean(
          rawBrief && reqSessionId && rawBrief.sessionId !== reqSessionId
        );
        const validBrief = mismatched ? null : rawBrief;
        handoffBriefSessionId = validBrief ? reqSessionId : '';
        handoffBriefPinnedRescue = Boolean(validBrief && pinRescue);
        patch({
          handoffLoading: false,
          handoffBrief: validBrief,
          handoffError: validBrief ? '' : t(state.locale, 'handoffEmpty'),
        });
        return validBrief;
      } catch (err) {
        if (reqSeq !== handoffRequestSeq || currentSessionId() !== reqSessionId) {
          return null;
        }
        handoffBriefSessionId = '';
        handoffBriefPinnedRescue = false;
        patch({
          handoffLoading: false,
          handoffBrief: null,
          handoffError: err instanceof Error ? err.message : String(err),
        });
        return null;
      }
    })();

    return promise;
  }

  async function resolveHandoffForCopy(
    mode: 'brief' | 'agent' = 'brief',
    opts: { allowPinnedRescue?: boolean; pinRescue?: boolean } = {}
  ): Promise<HandoffBriefDTO | null> {
    const targetSessionId = currentSessionId();
    if (opts.allowPinnedRescue && isPinnedRescueBriefForSession(state.handoffBrief, targetSessionId)) {
      return state.handoffBrief;
    }

    const loaded = await loadHandoffInternal(mode, {
      forCopy: true,
      pinRescue: opts.pinRescue,
    });
    if (!loaded || currentSessionId() !== targetSessionId || getCurrentHandoffBrief() !== loaded) {
      return null;
    }
    return loaded;
  }

  async function copyCurrentHandoff(
    mode: 'brief' | 'agent',
    format: (brief: HandoffBriefDTO) => string,
    opts: { allowPinnedRescue?: boolean; pinRescue?: boolean } = {}
  ): Promise<boolean> {
    const brief = await resolveHandoffForCopy(mode, opts);
    if (!brief || getCurrentHandoffBrief() !== brief) {
      return false;
    }
    const text = format(brief);
    if (!text || getCurrentHandoffBrief() !== brief) {
      return false;
    }
    return copyViaIslandOrClipboard(text);
  }

  async function executeSearchInternal(overrideQuery?: string): Promise<void> {
    const q = (overrideQuery !== undefined ? overrideQuery : state.searchQuery).trim();
    if (!q) return;
    if (overrideQuery !== undefined && overrideQuery !== state.searchQuery) {
      patch({ searchQuery: overrideQuery });
    }
    const reqSeq = ++searchRequestSeq;
    patch({
      searchLoading: true,
      searchError: '',
      searchMode: 'search',
      searchChunks: [],
      searchHits: [],
    });
    try {
      const convId = currentSessionId();
      const res = await api.request('/api/search', {
        query: q,
        scope: state.scope,
        ...(convId ? { conversationId: convId } : {}),
      });
      if (reqSeq !== searchRequestSeq) return;
      patch({
        searchLoading: false,
        searchMode: 'search',
        searchHits: Array.isArray(res.hits) ? res.hits : [],
        searchError: '',
      });
    } catch (err) {
      if (reqSeq !== searchRequestSeq) return;
      patch({
        searchLoading: false,
        searchMode: 'search',
        searchError: err instanceof Error ? err.message : String(err),
      });
    }
  }

  return {
    getState: () => state,
    subscribe: (listener) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    start: () => {
      if (started) return;
      started = true;
      bindFramelessListeners();
      void refreshAll(false);
      startIslandStream();
      startPopoutWorker();
      pollTimer = setInterval(() => {
        void refreshAll(false);
      }, pollIntervalMs);
    },
    stop: () => {
      started = false;
      handoffRequestSeq++;
      handoffBriefSessionId = '';
      handoffBriefPinnedRescue = false;
      stopThemeSync();
      unbindFramelessListeners();
      stopPopoutWorker();
      streamSub?.stop();
      streamSub = null;
      frameless.clearTimers();
      if (pollTimer) {
        clearInterval(pollTimer);
        pollTimer = null;
      }
      if (copyResetTimer) {
        clearTimeout(copyResetTimer);
        copyResetTimer = null;
      }
    },
    refreshAll,
    setLocale: async (locale) => {
      saveLocale(locale, storage);
      if (doc) {
        doc.documentElement.lang = locale;
        doc.title = t(locale, 'pageTitle');
      }
      const nextLocaleState: Partial<DashboardState> = { locale };
      if (!state.disconnected && lastPartialFailedEndpoints.length > 0) {
        nextLocaleState.lastError = t(locale, 'partialRefreshError', {
          endpoints: lastPartialFailedEndpoints.join(', '),
          err: lastPartialErrorRaw || 'unknown error',
        });
      } else if (state.disconnected && lastDisconnectedFallback) {
        nextLocaleState.lastError = t(locale, 'disconnected');
      }
      patch(nextLocaleState);
      await Promise.allSettled([
        api.request('/api/watchdog/action', { action: 'setUiLang', lang: locale }),
        api.request('/api/popout', {
          action: 'setTheme',
          theme: state.effectiveTheme,
          palette: state.palette,
          lang: locale,
        }),
      ]);
    },
    selectPalette: async (palette) => {
      const applied = applyPaletteMode(palette, { doc, storage, persist: true });
      const effectiveTheme = resolveEffectiveTheme(state.themeMode);
      syncThemeColorMeta(applied, effectiveTheme, doc);
      patch({ palette: applied, effectiveTheme, appearanceMenuOpen: false });
      await syncAppearanceToBackend(state.themeMode, applied, effectiveTheme, state.locale);
    },
    selectThemeMode: async (mode) => {
      const { themeMode, effectiveTheme } = applyThemeMode(mode, { doc, storage, persist: true });
      syncThemeColorMeta(state.palette, effectiveTheme, doc);
      patch({ themeMode, effectiveTheme, appearanceMenuOpen: false });
      await syncAppearanceToBackend(themeMode, state.palette, effectiveTheme, state.locale);
    },
    setAppearanceMenuOpen: (open) => {
      patch({
        appearanceMenuOpen: open,
        updateSourceMenuOpen: open ? false : state.updateSourceMenuOpen,
        keepaliveMenuOpen: open ? false : state.keepaliveMenuOpen,
      });
    },
    setUpdateSourceMenuOpen: (open) => {
      patch({
        updateSourceMenuOpen: open,
        appearanceMenuOpen: open ? false : state.appearanceMenuOpen,
        keepaliveMenuOpen: open ? false : state.keepaliveMenuOpen,
      });
    },
    setKeepaliveMenuOpen: (open) => {
      patch({
        keepaliveMenuOpen: open,
        appearanceMenuOpen: open ? false : state.appearanceMenuOpen,
        updateSourceMenuOpen: open ? false : state.updateSourceMenuOpen,
      });
    },
    setUpdateSource: (source) => {
      try {
        storage?.setItem(UPDATE_SOURCE_KEY, source);
      } catch {
        // ignore storage failures
      }
      patch({ updateSource: source, updateSourceMenuOpen: false });
    },
    toggleAutoUpdate: async () => {
      const next = !state.autoUpdateEnabled;
      writeBoolPref(storage, AUTO_UPDATE_KEY, next);
      patch({ autoUpdateEnabled: next });
      try {
        const res = await api.request('/api/auto-update', {
          enabled: next,
          ...(state.updateSource !== 'auto' ? { source: state.updateSource } : {}),
        });
        patch({ autoUpdateEnabled: res.enabled });
        writeBoolPref(storage, AUTO_UPDATE_KEY, res.enabled);
      } catch {
        // keep optimistic preference
      }
    },
    checkForUpdates: async () => {
      patch({
        versionChecking: true,
        versionBannerDismissed: false,
        versionUpdateError: '',
        versionInstalledMessage: '',
      });
      try {
        const res = await api.request('/api/version', {
          force: true,
          fresh: true,
          mode: 'manual',
          lang: state.locale,
          ...(state.updateSource !== 'auto' ? { source: state.updateSource } : {}),
        });
        patch({ versionStatus: res, versionChecking: false });
      } catch (err) {
        const msg = err instanceof Error ? err.message : t(state.locale, 'versionCheckFailed');
        patch({
          versionChecking: false,
          versionStatus: {
            ok: false,
            status: 'error',
            currentVersion: state.version,
            reason: 'fetch_failed',
            error: msg,
            state: {
              status: 'error',
              busy: false,
              currentVersion: state.version,
              latestVersion: '',
              lastCheckAt: new Date().toISOString(),
              lastError: msg,
              restartRequired: false,
            },
          },
        });
      }
    },
    installUpdate: async () => {
      const verInfo = state.versionStatus;
      const latestVersion =
        verInfo && verInfo.ok && 'latestVersion' in verInfo ? verInfo.latestVersion ?? '' : '';
      if (!latestVersion || state.versionInstalling) return;
      patch({ versionInstalling: true, versionUpdateError: '', versionInstalledMessage: '' });
      try {
        const res = await api.request('/api/update', {
          version: latestVersion,
          ...(state.updateSource !== 'auto' ? { source: state.updateSource } : {}),
        });
        if ('updated' in res && res.updated) {
          const nextVer = res.version.startsWith('v') ? res.version : `v${res.version}`;
          patch({
            versionInstalling: false,
            version: nextVer,
            versionInstalledMessage: t(state.locale, 'versionUpdatedTitle', {
              version: res.version,
            }),
          });
        } else {
          const errMsg = 'error' in res ? res.error : t(state.locale, 'versionUpdateFailed');
          patch({ versionInstalling: false, versionUpdateError: errMsg });
        }
      } catch (err) {
        patch({
          versionInstalling: false,
          versionUpdateError:
            err instanceof Error ? err.message : t(state.locale, 'versionUpdateFailed'),
        });
      }
    },
    dismissVersionBanner: () => {
      patch({
        versionBannerDismissed: true,
        versionInstalledMessage: '',
        versionUpdateError: '',
      });
    },
    setScope: async (scope) => {
      if (state.scope === scope) return;
      patch({ scope });
      await refreshAll(true);
    },
    toggleAutoFollow: async () => {
      const nextFollow = !state.autoFollow;
      const lockId = nextFollow ? '' : currentSessionId();
      patch({ autoFollow: nextFollow, lockedConversationId: lockId });
      startIslandStream();
      await refreshAll(false);
    },
    refreshQuota: async () => {
      patch({ quotaRefreshing: true });
      try {
        const res = await api.request('/api/quota', { refresh: true });
        patch({
          quota: res,
          quotaRefreshing: false,
          quotaStale: false,
          quotaFetchedAtMs: Date.now(),
        });
      } catch {
        patch({ quotaRefreshing: false, quotaStale: true });
      }
    },
    openPopoutWindow: async () => {
      patch({ popoutState: 'opening' });
      try {
        await api.request('/api/popout', { action: 'open' });
        patch({ popoutState: 'opened' });
      } catch {
        patch({ popoutState: 'failed' });
      }
    },
    togglePopoutPin: async () => {
      const nextPin = !state.popoutPinned;
      patch({ popoutPinned: nextPin });
      if (state.isFramelessIsland) {
        postFramelessIslandMessage({ type: 'setPin', enabled: nextPin }, win ?? undefined);
      }
      await Promise.allSettled([
        api.request('/api/popout', { action: 'setAlwaysOnTop', enabled: nextPin, alwaysOnTop: nextPin }),
      ]);
    },
    jumpToSection: (id) => {
      patch({ activeSection: id });
      const el = doc?.getElementById(id);
      if (el && el.tagName === 'DETAILS') {
        (el as HTMLDetailsElement).open = true;
      }
      if (el && typeof el.scrollIntoView === 'function') {
        el.scrollIntoView({ behavior: 'smooth', block: 'start' });
      }
    },
    setActiveSection: (id) => {
      if (state.activeSection !== id) {
        patch({ activeSection: id });
      }
    },
    setGlobalKeepalive: async (maxCount) => {
      if (!state.globalKeepaliveHydrated) return;
      const clamped = Math.max(0, Math.min(20, Math.round(maxCount)));
      if (clamped === state.globalKeepaliveMax) return;
      const prevMax = state.globalKeepaliveMax;
      const reqSeq = ++globalKeepaliveActionSeq;
      inFlightGlobalKeepaliveCount += 1;
      patch({ globalKeepaliveMax: clamped });
      try {
        await api.request('/api/watchdog/action', {
          action: 'setGlobalKeepalive' as WatchdogAction,
          maxCount: clamped,
          enabled: clamped > 0,
        });
      } catch {
        if (globalKeepaliveActionSeq === reqSeq) {
          patch({ globalKeepaliveMax: prevMax });
        }
      } finally {
        inFlightGlobalKeepaliveCount = Math.max(0, inFlightGlobalKeepaliveCount - 1);
      }
    },
    setTtlKeepalive: async (opts) => {
      const convId = currentSessionId();
      await Promise.allSettled([
        api.request('/api/watchdog/action', {
          action: opts.resetCount
            ? 'resetTtlKeepalive'
            : opts.followGlobal
              ? 'resetTtlKeepaliveOverride'
              : 'setTtlKeepalive',
          ...(convId ? { conversationId: convId } : {}),
          ...(opts.enabled !== undefined ? { enabled: opts.enabled } : {}),
          ...(opts.maxCount !== undefined ? { maxCount: opts.maxCount } : {}),
          ...(opts.intervalSec !== undefined ? { intervalSec: opts.intervalSec } : {}),
          ...(opts.followGlobal !== undefined ? { followGlobal: opts.followGlobal } : {}),
          ...(opts.resetCount !== undefined ? { resetCount: opts.resetCount } : {}),
        }),
      ]);
      await refreshAll(false);
    },
    toggleTtlNotify: async () => {
      const next = !state.ttlNotifyEnabled;
      writeBoolPref(storage, TTL_NOTIFY_KEY, next);
      patch({ ttlNotifyEnabled: next });
      await Promise.allSettled([
        api.request('/api/watchdog/action', {
          action: 'setDesktopNotify',
          enabled: next,
        }),
      ]);
    },
    warmCacheNow: async () => {
      const convId = currentSessionId();
      patch({ warmPending: true });
      try {
        await api.request('/api/watchdog/action', {
          action: 'manualKeepalive',
          ...(convId ? { conversationId: convId } : {}),
        });
      } catch {
        // ignore backend refusal if session is idle/busy
      } finally {
        patch({ warmPending: false });
      }
      await refreshAll(false);
    },
    setErrorViewerOpen: (open) => {
      patch({ errorViewerOpen: open });
    },
    toggleHandoffDrawer: async () => {
      if (state.handoffOpen) {
        handoffBriefPinnedRescue = false;
        patch({ handoffOpen: false });
        return;
      }
      handoffBriefPinnedRescue = false;
      patch({ handoffOpen: true });
      await loadHandoffInternal('brief', { pinRescue: false });
    },
    closeHandoffDrawer: () => {
      handoffBriefPinnedRescue = false;
      patch({ handoffOpen: false });
    },
    loadHandoffBrief: async () => {
      await loadHandoffInternal('brief', { pinRescue: false });
    },
    setHandoffGreetingMode: (mode) => {
      const saved = persistHandoffGreetingPref(
        { mode, custom: state.handoffGreeting.custom },
        storage
      );
      patch({ handoffGreeting: saved });
    },
    setHandoffGreetingCustom: (custom) => {
      const cleaned = sanitizeHandoffGreetingCustom(custom);
      const saved = persistHandoffGreetingPref(
        { mode: 'custom', custom: cleaned },
        storage
      );
      patch({ handoffGreeting: saved });
    },
    copyHandoffBrief: async () => {
      const ok = await copyCurrentHandoff('brief', (brief) => brief.markdown || '', {
        allowPinnedRescue: true,
      });
      setCopyBadge(ok ? 'brief' : 'error');
    },
    copyHandoffPrompt: async () => {
      const ok = await copyCurrentHandoff(
        'brief',
        (brief) => buildSemanticHandoffPrompt(brief, state.locale, state.handoffGreeting),
        { allowPinnedRescue: true }
      );
      setCopyBadge(ok ? 'prompt' : 'error');
    },
    copyCompactCommand: async () => {
      const ok = await copyCurrentHandoff(
        'brief',
        (brief) => buildCompactCommand(brief, state.locale),
        { allowPinnedRescue: true }
      );
      setCopyBadge(ok ? 'compact' : 'error');
    },
    refreshSafetyAudit: async () => {
      patch({ safetyRefreshing: true });
      try {
        const res = await api.request('/api/safety-audit');
        patch({ safety: res, safetyRefreshing: false });
      } catch {
        patch({ safetyRefreshing: false });
      }
    },
    toggleSafetyDetails: () => {
      patch({ safetyDetailsOpen: !state.safetyDetailsOpen });
    },
    toggleSafetyBurnAlert: async () => {
      const next = !state.safetyBurnAlertEnabled;
      writeBoolPref(storage, SAFETY_BURN_ALERT_KEY, next);
      patch({ safetyBurnAlertEnabled: next });
      await Promise.allSettled([
        api.request('/api/watchdog/action', {
          action: 'setDesktopNotify',
          enabled: next,
        }),
      ]);
    },
    copySafetyRedactedEvidence: async () => {
      const audit = state.safety?.audit;
      const payload = {
        status: audit?.status ?? state.safety?.status ?? 'not_detected',
        parseStatus: audit?.parseStatus ?? 'unknown',
        recognizedLines: audit?.recognizedLines ?? 0,
        oversizedLinesSkipped: audit?.oversizedLinesSkipped ?? 0,
        bytesScanned: audit?.bytesScanned ?? 0,
        stage1Total: audit?.stage1Total ?? 0,
        precheckCalls: audit?.precheckCalls ?? 0,
        heavyCalls: audit?.heavyCalls ?? 0,
        heavyCharsTotal: audit?.heavyCharsTotal ?? 0,
        rateLimit429Count: audit?.rateLimit429Count ?? 0,
        fallbackEscalationCount: audit?.fallbackEscalationCount ?? 0,
      };
      const ok = await copyViaIslandOrClipboard(JSON.stringify(payload, null, 2));
      patch({ safetyCopyStatus: ok ? 'copied' : 'error' });
      if (copyResetTimer) clearTimeout(copyResetTimer);
      copyResetTimer = setTimeout(() => {
        patch({ safetyCopyStatus: null });
      }, 2200);
    },

    // Band 2: Stall Watchdog & Remote Push Alerts
    toggleWatchdogDesktopNotify: async () => {
      const next = !state.watchdogDesktopNotify;
      writeBoolPref(storage, WD_DESKTOP_NOTIFY_KEY, next);
      patch({ watchdogDesktopNotify: next });
      await Promise.allSettled([
        api.request('/api/watchdog/action', { action: 'setDesktopNotify', enabled: next }),
      ]);
    },
    toggleWatchdogGuard: async () => {
      const cur = state.watchdogGuardOverride ?? (state.watchdog?.enabled ?? true);
      const next = !cur;
      patch({ watchdogGuardOverride: next });
      if (!next && (state.watchdog?.sessions?.length ?? 0) > 0) {
        await Promise.allSettled([
          api.request('/api/watchdog/action', { action: 'clearAllActive' }),
        ]);
      }
    },
    selectWatchdogSession: async (conversationId) => {
      const cid = conversationId.trim();
      if (!cid) return;
      patch({ autoFollow: false, lockedConversationId: cid });
      startIslandStream();
      await Promise.allSettled([
        api.request('/api/watchdog/action', { action: 'focus', conversationId: cid }),
      ]);
      await refreshAll(false);
    },
    snoozeWatchdog: async (conversationId) => {
      const cid = conversationId.trim();
      if (!cid) return;
      await Promise.allSettled([
        api.request('/api/watchdog/action', {
          action: 'snooze',
          conversationId: cid,
          snoozeSec: 300,
        }),
      ]);
      await refreshAll(false);
    },
    markWatchdogIdle: async (conversationId) => {
      const cid = conversationId.trim();
      if (!cid) return;
      await Promise.allSettled([
        api.request('/api/watchdog/action', {
          action: 'markIdle',
          conversationId: cid,
        }),
      ]);
      await refreshAll(false);
    },
    copyWatchdogRescueBrief: async () => {
      const ok = await copyCurrentHandoff('agent', (brief) => brief.markdown || '', {
        allowPinnedRescue: false,
        pinRescue: true,
      });
      patch({ watchdogCopyStatus: ok ? 'copied' : 'error' });
      setTimeout(() => patch({ watchdogCopyStatus: null }), 2000);
    },
    openWatchdogRescueDrawer: async () => {
      patch({ handoffOpen: true });
      await loadHandoffInternal('brief', { pinRescue: true });
      const drawer = doc?.getElementById('kv-handoff-drawer');
      if (drawer && typeof drawer.scrollIntoView === 'function') {
        drawer.scrollIntoView({ behavior: 'smooth', block: 'nearest' });
      }
    },
    ...createRemoteNotifyActions({ getState: () => state, patch, api, storage }),
    setSearchQuery: (query) => {
      patch({ searchQuery: query });
    },
    executeSearch: executeSearchInternal,
    inspectSource: async (sourceId, label) => {
      const reqSeq = ++searchRequestSeq;
      patch({
        searchQuery: label,
        searchLoading: true,
        searchError: '',
        searchMode: 'chunks',
        searchChunks: [],
        searchHits: [],
        searchChunksLabel: label,
      });
      try {
        const convId = currentSessionId();
        const res = await api.request('/api/source-chunks', {
          sourceId,
          scope: state.scope,
          ...(convId ? { conversationId: convId } : {}),
        });
        if (reqSeq !== searchRequestSeq) return;
        if (Array.isArray(res.chunks) && res.chunks.length > 0) {
          patch({
            searchLoading: false,
            searchMode: 'chunks',
            searchChunks: res.chunks,
            searchChunksLabel: label,
          });
          const card = doc?.getElementById('search-inspector-card');
          if (card && typeof card.scrollIntoView === 'function') {
            card.scrollIntoView({ behavior: 'smooth' });
          }
          return;
        }
      } catch {
        if (reqSeq !== searchRequestSeq) return;
      }
      if (reqSeq !== searchRequestSeq) return;
      await executeSearchInternal(label);
    },
    purgeScope: async () => {
      patch({ purgeLoading: true, purgeError: '' });
      try {
        const convId = currentSessionId();
        await api.request('/api/purge', {
          scope: state.scope,
          ...(convId ? { conversationId: convId } : {}),
        });
        patch({ purgeLoading: false });
        await refreshAll(true);
      } catch (err) {
        patch({
          purgeLoading: false,
          purgeError: err instanceof Error ? err.message : String(err),
        });
      }
    },

    ...createExemptionsAndGatesActions({
      getState: () => state,
      patch,
      api,
      storage,
      getSessionId: currentSessionId,
      onRefresh: () => refreshAll(true),
    }),

    // Frameless Dynamic Island & Popout Companion
    expandFramelessIsland,
    collapseFramelessIsland,
    handleFramelessCapsuleClick: () => {
      if (!state.isFramelessIsland) return;
      if (Date.now() < dragSuppressClickUntil) return;
      frameless.clearHoverSuppress();
      expandFramelessIsland({ lock: false });
    },
    handleFramelessDragMouseDown: (detailCount = 1) => {
      if (!state.isFramelessIsland) return;
      if (state.islandExpanded && detailCount >= 2) {
        const nextLocked = !state.islandLocked;
        patch({ islandLocked: nextLocked });
        postFramelessIslandMessage({ type: 'setLocked', locked: nextLocked }, win ?? undefined);
        return;
      }
      dragSuppressClickUntil = Date.now() + 350;
      postFramelessIslandMessage({ type: 'startDrag' }, win ?? undefined);
    },
    toggleFramelessLock: () => {
      if (!state.isFramelessIsland) return;
      const nextLocked = !state.islandLocked;
      patch({ islandLocked: nextLocked });
      postFramelessIslandMessage({ type: 'setLocked', locked: nextLocked }, win ?? undefined);
      if (nextLocked && !state.islandExpanded) {
        expandFramelessIsland({ lock: true });
      }
    },
    toggleFramelessHostOnly: async () => {
      if (!state.isFramelessIsland) return;
      const next = !state.islandHostOnly;
      try {
        const res = await api.request('/api/popout', { action: 'setHostOnly', enabled: next });
        patch({ islandHostOnly: res.hostOnly });
        postFramelessIslandMessage({ type: 'setHostOnly', enabled: res.hostOnly }, win ?? undefined);
      } catch {
        // ignore
      }
    },
    toggleFramelessShowQuota: async () => {
      if (!state.isFramelessIsland) return;
      const next = !state.popoutShowQuota;
      try {
        const res = await api.request('/api/popout', { action: 'setShowQuota', enabled: next });
        patch({ popoutShowQuota: res.showQuota });
        syncFramelessBounds(false, true);
      } catch {
        // ignore
      }
    },
    toggleFramelessAutoLaunch: async () => {
      if (!state.isFramelessIsland) return;
      const next = !state.islandAutoLaunch;
      try {
        const res = await api.request('/api/popout', { action: 'setAutoLaunch', enabled: next });
        patch({ islandAutoLaunch: res.autoLaunch });
      } catch {
        // ignore
      }
    },
    closeFramelessIsland: () => {
      if (!postFramelessIslandMessage({ type: 'close' }, win ?? undefined)) {
        try {
          win?.close?.();
        } catch {
          // ignore
        }
      }
    },
    quickCopyPopoutHandoff: async (kind) => {
      if (state.popoutQuickBusyKind) return;
      patch({ popoutQuickBusyKind: kind });
      try {
        const copied = await copyCurrentHandoff(
          'brief',
          (brief) =>
            kind === 'prompt'
              ? buildSemanticHandoffPrompt(brief, state.locale, state.handoffGreeting)
              : kind === 'compact'
                ? buildCompactCommand(brief, state.locale)
                : brief.markdown,
          { allowPinnedRescue: false, pinRescue: false }
        );
        patch({
          popoutQuickBusyKind: '',
          popoutQuickCopyStatus: copied ? kind : 'error',
        });
        setTimeout(() => patch({ popoutQuickCopyStatus: null }), 2000);
      } catch {
        patch({ popoutQuickBusyKind: '', popoutQuickCopyStatus: 'error' });
      }
    },
  };
}
