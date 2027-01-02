import type {
  CacheDiagResponse,
  HandoffBriefDTO,
  IslandSnapshotResponse,
  LocalizedTextDTO,
  QuotaResponse,
  SearchScope,
  UILocale,
  UIPalette,
  UIThemeMode,
  WatchdogAction,
} from '../generated/api-contract';
import { ApiClient } from '../shared/api-client';
import {
  detectInitialLocale,
  normalizeLocale,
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
  resolveServerCompactCommand,
  sanitizeHandoffGreetingCustom,
  type HandoffGreetingPref,
} from './handoff-prompt';
import { postFramelessIslandMessage } from './macos-bridge';
import { createFramelessController } from './store-frameless';
import { createExemptionsAndGatesActions } from './store-gates';
import { createRemoteNotifyActions } from './store-remote-notify';
import {
  DEFAULT_ACTIVE_CATEGORIES,
  SAFETY_BURN_ALERT_KEY,
  TTL_NOTIFY_KEY,
  UPDATE_SOURCE_KEY,
  WARM_MIN_CTX_KEY,
  WD_DESKTOP_NOTIFY_KEY,
  readBoolPref,
  readIntPref,
  readRemoteNotifyUiPref,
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
    doc,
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
    globalKeepaliveMenuOpen: false,
    updateSource: readUpdateSource(storage),
    autoUpdateEnabled: false,
    autoUpdateAvailable: false,
    versionChecking: false,
    versionInstalling: false,
    versionInstalledMessage: '',
    versionUpdateError: '',
    versionBannerDismissed: false,
    versionManualCheckCompleted: false,
    quotaRefreshing: false,
    quotaRefreshFailed: false,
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
    globalKeepaliveIntervalSec: 0,
    ttlNotifyEnabled: readBoolPref(storage, TTL_NOTIFY_KEY, false),
    warmPending: false,
    errorViewerOpen: false,

    handoffOpen: false,
    handoffLoading: false,
    handoffError: '',
    handoffBrief: null,
    handoffGreeting: readStoredHandoffGreetingPref(storage, doc),
    handoffCopyStatus: null,

    safetyDetailsOpen: false,
    safetyRefreshing: false,
    safetyBurnAlertEnabled: readBoolPref(storage, SAFETY_BURN_ALERT_KEY, false),
    safetyCopyStatus: null,

    watchdogDesktopNotify: readBoolPref(storage, WD_DESKTOP_NOTIFY_KEY, false),
    watchdogGuardOverride: null,
    watchdogCopyStatus: null,
    remoteNotify: readRemoteNotifyUiPref(storage),

    cliStatsOpen: false,
    cliStatsTab: 'rule',
    cliStatsLoading: false,
    cliStatsError: '',
    cliStats: null,

    searchQuery: '',
    searchLoading: false,
    searchError: '',
    searchMode: 'idle',
    searchHits: [],
    searchChunks: [],
    searchChunksLabel: '',
    sourceId: '', chunkCount: 0, nextChunk: 0,
    purgeLoading: false,
    purgeError: '',

    warmMinCtxPct: readIntPref(storage, WARM_MIN_CTX_KEY, 15, 0, 100),
    cutoffBytes: 46080,
    activeCategories: [...DEFAULT_ACTIVE_CATEGORIES],
    customExtensions: [],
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
  let cliStatsRequestSeq = 0;
  let handoffRequestSeq = 0;
  let handoffBriefSessionId = '';
  let handoffBriefPinnedRescue = false;
  let handoffCompactCommand: LocalizedTextDTO | null = null;
  let handoffGreetingDebounceTimer: ReturnType<typeof setTimeout> | null = null;
  let handoffGreetingPendingDebounced: HandoffGreetingPref | null = null;
  let handoffGreetingDesired: HandoffGreetingPref | null = null;
  let handoffGreetingPumpActive = false;
  let handoffGreetingInFlightAbort: AbortController | null = null;
  let handoffGreetingInFlightValue: HandoffGreetingPref | null = null;
  let handoffGreetingInFlightKeepalive = false;
  let handoffGreetingEpoch = 0;
  let globalKeepaliveActionSeq = 0;
  let inFlightGlobalKeepaliveCount = 0;
  let globalKeepaliveIntervalSeq = 0;
  let inFlightGlobalKeepaliveIntervalCount = 0;

  let dragSuppressClickUntil = 0;
  let lastPrefsSeq = -1;
  let lastSyncedStatusLang: Locale | null = null;
  let lastFocusSeq = -1;
  let lastPartialFailedEndpoints: string[] = [];
  let lastPartialErrorRaw = '';
  let lastDisconnectedFallback = false;

  function emit(): void {
    for (const fn of listeners) fn();
  }

  function patch(partial: Partial<DashboardState>): void {
    const prevSessionId = currentSessionId();
    const previousScope = state.scope;
    state = { ...state, ...partial };
    const nextSessionId = currentSessionId();
    const sessionChanged = nextSessionId !== prevSessionId;
    const scopeChanged = state.scope !== previousScope;
    if (sessionChanged || scopeChanged) {
      searchRequestSeq++;
      cliStatsRequestSeq++;
      state = {
        ...state,
        searchLoading: false,
        searchHits: [],
        searchChunks: [],
        searchError: '',
        exemptError: '',
        nextChunk: 0,
        sourceId: '',
        cliStats: null,
        cliStatsLoading: false,
        cliStatsError: '',
      };
    }
    if (sessionChanged) {
      handoffRequestSeq++;
      handoffBriefSessionId = '';
      handoffBriefPinnedRescue = false;
      handoffCompactCommand = null;
      if (state.cacheDiag?.sessionId && nextSessionId && state.cacheDiag.sessionId !== nextSessionId) {
        state = {
          ...state,
          cacheDiag: null,
        };
      }
      if (state.handoffBrief !== null || state.handoffLoading || state.handoffError || state.keepaliveMenuOpen) {
        state = {
          ...state,
          handoffBrief: null,
          handoffLoading: false,
          handoffError: '',
          keepaliveMenuOpen: false,
        };
      }
    }
    emit();
    if (sessionChanged && state.handoffOpen) {
      void loadHandoffInternal();
    }
    if ((sessionChanged || scopeChanged) && state.cliStatsOpen) {
      void loadCliStatsInternal();
    }
  }

  async function loadCliStatsInternal(): Promise<void> {
    const reqSeq = ++cliStatsRequestSeq;
    const sessionId = currentSessionId();
    const scope = state.scope;
    patch({ cliStatsLoading: true, cliStatsError: '' });
    try {
      const res = await api.request('/api/cli-stats', {
        scope,
        ...(sessionId ? { sessionId } : {}),
        days: 14,
      });
      if (reqSeq !== cliStatsRequestSeq) return;
      patch({ cliStatsLoading: false, cliStats: res, cliStatsError: '' });
    } catch (err) {
      if (reqSeq !== cliStatsRequestSeq) return;
      const msg = err instanceof Error ? err.message : String(err);
      patch({
        cliStatsLoading: false,
        cliStatsError: t(state.locale, 'cliStatsError', { err: msg }),
      });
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

  function sendHandoffGreetingNow(
    pref: HandoffGreetingPref,
    opts: { keepalive?: boolean; signal?: AbortSignal } = {}
  ): Promise<void> {
    return api
      .request(
        '/api/watchdog/action',
        {
          action: 'setUiAppearance',
          handoffGreeting: JSON.stringify(pref),
        },
        opts.keepalive
          ? { keepalive: true }
          : opts.signal
            ? { signal: opts.signal }
            : undefined
      )
      .then(() => undefined)
      .catch(() => undefined);
  }

  function pumpHandoffGreetingSync(): void {
    if (handoffGreetingPumpActive) return;
    const next = handoffGreetingDesired;
    if (!next) return;
    handoffGreetingDesired = null;
    handoffGreetingPumpActive = true;
    handoffGreetingInFlightValue = next;
    handoffGreetingInFlightKeepalive = false;
    const epoch = handoffGreetingEpoch;
    const controller = typeof AbortController === 'function' ? new AbortController() : null;
    handoffGreetingInFlightAbort = controller;
    void sendHandoffGreetingNow(next, controller ? { signal: controller.signal } : undefined).finally(() => {
      if (epoch !== handoffGreetingEpoch) return;
      handoffGreetingInFlightAbort = null;
      handoffGreetingInFlightValue = null;
      handoffGreetingInFlightKeepalive = false;
      handoffGreetingPumpActive = false;
      if (handoffGreetingDesired) {
        pumpHandoffGreetingSync();
      }
    });
  }

  function enqueueHandoffGreetingSync(pref: HandoffGreetingPref): void {
    // Supersede any unsent desired value so stale intermediate states are never dispatched.
    handoffGreetingDesired = pref;
    pumpHandoffGreetingSync();
  }

  function flushPendingHandoffGreetingSync(keepalive = false): void {
    if (handoffGreetingDebounceTimer) {
      clearTimeout(handoffGreetingDebounceTimer);
      handoffGreetingDebounceTimer = null;
    }
    const pendingDebounced = handoffGreetingPendingDebounced;
    handoffGreetingPendingDebounced = null;

    if (keepalive) {
      if (!pendingDebounced && !handoffGreetingDesired && handoffGreetingInFlightKeepalive) {
        return;
      }
      const latest = pendingDebounced ?? handoffGreetingDesired ?? handoffGreetingInFlightValue;
      if (!latest) return;
      // Invalidate any in-flight non-keepalive continuation, abort it, and keep the
      // keepalive request serialized inside the pump so post-restore edits wait for it.
      handoffGreetingEpoch++;
      const epoch = handoffGreetingEpoch;
      handoffGreetingDesired = null;
      if (handoffGreetingInFlightAbort) {
        try {
          handoffGreetingInFlightAbort.abort();
        } catch {
          // ignore
        }
        handoffGreetingInFlightAbort = null;
      }
      handoffGreetingPumpActive = true;
      handoffGreetingInFlightValue = latest;
      handoffGreetingInFlightKeepalive = true;
      void sendHandoffGreetingNow(latest, { keepalive: true }).finally(() => {
        if (epoch !== handoffGreetingEpoch) return;
        handoffGreetingInFlightValue = null;
        handoffGreetingInFlightKeepalive = false;
        handoffGreetingPumpActive = false;
        if (handoffGreetingDesired) {
          pumpHandoffGreetingSync();
        }
      });
      return;
    }

    if (pendingDebounced) {
      enqueueHandoffGreetingSync(pendingDebounced);
    }
  }

  function onPageHide(): void {
    flushPendingHandoffGreetingSync(true);
  }

  let quotaInFlight: Promise<QuotaResponse> | null = null;

  function quotaPatch(next: QuotaResponse, fromStream = false): Partial<DashboardState> {
    const current = state.quota && 'quota' in state.quota ? state.quota.quota : null;
    if (current?.available && 'quota' in next && next.quota.available) {
      if (next.quota.fetchedAt < current.fetchedAt) return {};
      // A repeated stream event updates backend flags but cannot confirm a failed request.
      if (fromStream && next.quota.fetchedAt === current.fetchedAt) return { quota: next };
    }
    return { quota: next, quotaRefreshFailed: false };
  }

  async function requestQuota(manual: boolean): Promise<void> {
    if (state.quotaRefreshing || (!manual && quotaInFlight)) return;
    if (manual) patch({ quotaRefreshing: true });
    const request = api.request('/api/quota', manual ? { refresh: true } : undefined);
    quotaInFlight = request;
    const quota = await request.catch(() => null);
    // A manual refresh can overtake a pending background poll.
    if (quotaInFlight !== request) return;
    quotaInFlight = null;
    patch({ quotaRefreshing: false, ...(quota ? quotaPatch(quota) : { quotaRefreshFailed: true }) });
  }

  async function refreshAll(manual = false): Promise<void> {
    if (manual) patch({ refreshing: true });
    frameless.markPolled();
    const reqGlobalKeepaliveSeq = globalKeepaliveActionSeq;
    const reqGlobalIntervalSeq = globalKeepaliveIntervalSeq;
    const sessionId = currentSessionId();
    const scope = state.scope;

    const curQuotaSnap =
      state.quota && 'quota' in state.quota ? state.quota.quota : state.island?.quota ?? null;
    if (!manual || !curQuotaSnap || (curQuotaSnap.available && !curQuotaSnap.manualOnly)) {
      void requestQuota(false);
    }

    const statsReq = api.request('/api/stats', {
      scope,
      ...(sessionId ? { sessionId } : {}),
    });
    const doctorReq = api.request('/api/doctor');
    const cacheDiagReq = api.request('/api/cache-diag', sessionId ? { sessionId } : undefined);
    const watchdogReq = api.request('/api/watchdog', sessionId && state.watchdogGuardOverride !== false ? { sessionId } : undefined);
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

    if (scope !== state.scope || (sessionId && sessionId !== currentSessionId())) return;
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
      const settings = statsRes.value;
      next.activeCategories = settings.activeCategories ?? state.activeCategories;
      next.customExtensions = settings.customExtensions ?? state.customExtensions;
      next.cutoffBytes = settings.cutoffBytes ?? state.cutoffBytes;
      next.autoUpdateAvailable = settings.autoUpdateAvailable ?? true;
      next.autoUpdateEnabled = settings.autoUpdateEnabled ?? state.autoUpdateEnabled;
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
      if (typeof watchdogRes.value.desktopNotifyEnabled === 'boolean') {
        next.watchdogDesktopNotify = watchdogRes.value.desktopNotifyEnabled;
        writeBoolPref(storage, WD_DESKTOP_NOTIFY_KEY, watchdogRes.value.desktopNotifyEnabled);
      }
      if (typeof watchdogRes.value.ttlDesktopNotifyEnabled === 'boolean') {
        next.ttlNotifyEnabled = watchdogRes.value.ttlDesktopNotifyEnabled;
        writeBoolPref(storage, TTL_NOTIFY_KEY, watchdogRes.value.ttlDesktopNotifyEnabled);
      }
      const rawGlobalMax = watchdogRes.value.globalTtlKeepaliveMaxCount;
      if (typeof rawGlobalMax === 'number' && Number.isFinite(rawGlobalMax)) {
        next.globalKeepaliveHydrated = true;
        if (inFlightGlobalKeepaliveCount === 0 && globalKeepaliveActionSeq === reqGlobalKeepaliveSeq) {
          next.globalKeepaliveMax = Math.max(0, Math.min(20, Math.floor(rawGlobalMax)));
        }
      }
      const rawGlobalInterval = watchdogRes.value.globalTtlKeepaliveIntervalSec;
      if (typeof rawGlobalInterval === 'number' && Number.isFinite(rawGlobalInterval)) {
        if (
          inFlightGlobalKeepaliveIntervalCount === 0 &&
          globalKeepaliveIntervalSeq === reqGlobalIntervalSeq
        ) {
          const iv = Math.floor(rawGlobalInterval);
          next.globalKeepaliveIntervalSec = iv >= 60 && iv <= 3600 ? iv : 0;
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
      if (typeof safetyRes.value.desktopNotifyEnabled === 'boolean') {
        next.safetyBurnAlertEnabled = safetyRes.value.desktopNotifyEnabled;
        writeBoolPref(storage, SAFETY_BURN_ALERT_KEY, safetyRes.value.desktopNotifyEnabled);
      }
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
    const isExplicitlyLocked = !state.autoFollow && Boolean(state.lockedConversationId.trim());
    if (typeof snap.autoFollow === 'boolean' && !isExplicitlyLocked) {
      patchState.autoFollow = snap.autoFollow;
    }
    const st = snap.status;
    if (st) {
      if (typeof st.open === 'boolean' && !state.isPopoutWindow) {
        if (!st.open && (state.popoutState === 'opened' || state.popoutState === 'focused')) {
          patchState.popoutState = 'idle';
        } else if (st.open && state.popoutState === 'idle') {
          patchState.popoutState = 'opened';
        }
      }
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
        const syncedLang = normalizeLocale(st.lang);
        const explicitQueryLang = normalizeLocale(searchParams.get('lang'));
        if (syncedLang) {
          const langChanged =
            lastSyncedStatusLang !== null && syncedLang !== lastSyncedStatusLang;
          const shouldSync =
            !explicitQueryLang &&
            (firstSync ? state.isPopoutWindow : langChanged) &&
            syncedLang !== state.locale;
          lastSyncedStatusLang = syncedLang;
          if (shouldSync) {
            patchState.locale = syncedLang;
            saveLocale(syncedLang, storage);
            if (doc) {
              doc.documentElement.lang = syncedLang;
              doc.title = t(syncedLang, 'pageTitle');
            }
            if (!state.disconnected && lastPartialFailedEndpoints.length > 0) {
              patchState.lastError = t(syncedLang, 'partialRefreshError', {
                endpoints: lastPartialFailedEndpoints.join(', '),
                err: lastPartialErrorRaw || 'unknown error',
              });
            } else if (state.disconnected && lastDisconnectedFallback) {
              patchState.lastError = t(syncedLang, 'disconnected');
            }
          }
        }
      }
      const nextFocusSeq = Number.isFinite(st.focusSeq) ? st.focusSeq : 0;
      if (lastFocusSeq >= 0 && nextFocusSeq > lastFocusSeq && state.isFramelessIsland) {
        postFramelessIslandMessage({ type: 'focus' }, win ?? undefined);
        expandFramelessIsland({ lock: false });
      }
      lastFocusSeq = nextFocusSeq;
    }
    const quota = snap.quota;
    // A status-only stream event has no pool to timestamp or display.
    if (quota && (!quota.available || quota.gemini || quota.thirdParty) && state.quota?.ok !== false) {
      Object.assign(patchState, quotaPatch({ ok: true, quota }, true));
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
        handoffCompactCommand = validBrief ? (res.compactCommand ?? null) : null;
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
        handoffCompactCommand = null;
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
    format: (brief: HandoffBriefDTO, compactCmd: LocalizedTextDTO | null) => string,
    opts: { allowPinnedRescue?: boolean; pinRescue?: boolean } = {}
  ): Promise<boolean> {
    const brief = await resolveHandoffForCopy(mode, opts);
    if (!brief || getCurrentHandoffBrief() !== brief) {
      return false;
    }
    const text = format(brief, handoffCompactCommand);
    if (!text || getCurrentHandoffBrief() !== brief) {
      return false;
    }
    return copyViaIslandOrClipboard(text);
  }

  function formatCompactForCopy(
    brief: HandoffBriefDTO,
    compactCmd: LocalizedTextDTO | null
  ): string {
    return resolveServerCompactCommand(compactCmd, state.locale) || buildCompactCommand(brief, state.locale);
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
      win?.addEventListener?.('pagehide', onPageHide);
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
      handoffCompactCommand = null;
      win?.removeEventListener?.('pagehide', onPageHide);
      flushPendingHandoffGreetingSync(true);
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
        globalKeepaliveMenuOpen: open ? false : state.globalKeepaliveMenuOpen,
      });
    },
    setUpdateSourceMenuOpen: (open) => {
      patch({
        updateSourceMenuOpen: open,
        appearanceMenuOpen: open ? false : state.appearanceMenuOpen,
        keepaliveMenuOpen: open ? false : state.keepaliveMenuOpen,
        globalKeepaliveMenuOpen: open ? false : state.globalKeepaliveMenuOpen,
      });
    },
    setKeepaliveMenuOpen: (open) => {
      patch({
        keepaliveMenuOpen: open,
        appearanceMenuOpen: open ? false : state.appearanceMenuOpen,
        updateSourceMenuOpen: open ? false : state.updateSourceMenuOpen,
        globalKeepaliveMenuOpen: open ? false : state.globalKeepaliveMenuOpen,
      });
    },
    setGlobalKeepaliveMenuOpen: (open) => {
      patch({
        globalKeepaliveMenuOpen: open,
        appearanceMenuOpen: open ? false : state.appearanceMenuOpen,
        updateSourceMenuOpen: open ? false : state.updateSourceMenuOpen,
        keepaliveMenuOpen: open ? false : state.keepaliveMenuOpen,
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
      if (next && !state.autoUpdateAvailable) return;
      try {
        const res = await api.request('/api/auto-update', {
          enabled: next,
          ...(state.updateSource !== 'auto' ? { source: state.updateSource } : {}),
        });
        patch({ autoUpdateEnabled: res.enabled });
      } catch (err) {
        patch({ versionUpdateError: String(err) });
      }
    },
    checkForUpdates: async () => {
      patch({
        versionChecking: true,
        versionBannerDismissed: false,
        versionManualCheckCompleted: false,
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
        patch({
          versionStatus: res,
          versionChecking: false,
          versionManualCheckCompleted: true,
        });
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
        versionManualCheckCompleted: false,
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
    currentSessionId,
    migrateMemory: async (plan) => {
      if (plan.blocked || plan !== state.stats?.memoryMigration || currentSessionId() !== plan.sessionId) return false;
      const { sessionId, source, destination } = plan;
      const result = await api.request('/api/memory-migrate', {
        sessionId, source, destination, confirm: true,
      }).catch(() => null);
      return result?.ok === true;
    },
    refreshQuota: () => requestQuota(true),
    openPopoutWindow: async () => {
      patch({ popoutState: 'opening' });
      try {
        const res = await api.request('/api/popout', {
          action: 'open',
          theme: state.effectiveTheme,
          palette: state.palette,
          lang: state.locale,
        });
        patch({
          popoutState: res.focusedExisting ? 'focused' : res.open === false ? 'idle' : 'opened',
        });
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
    setGlobalKeepaliveInterval: async (intervalSec) => {
      if (!state.globalKeepaliveHydrated) return;
      const raw = Math.round(intervalSec);
      const normalized = raw <= 0 ? 0 : Math.max(60, Math.min(3600, raw));
      if (normalized === state.globalKeepaliveIntervalSec) return;
      const prevInterval = state.globalKeepaliveIntervalSec;
      const reqSeq = ++globalKeepaliveIntervalSeq;
      inFlightGlobalKeepaliveIntervalCount += 1;
      patch({ globalKeepaliveIntervalSec: normalized });
      try {
        await api.request('/api/watchdog/action', {
          action: 'setGlobalKeepalive' as WatchdogAction,
          intervalSec: normalized,
        });
      } catch {
        if (globalKeepaliveIntervalSeq === reqSeq) {
          patch({ globalKeepaliveIntervalSec: prevInterval });
        }
      } finally {
        inFlightGlobalKeepaliveIntervalCount = Math.max(0, inFlightGlobalKeepaliveIntervalCount - 1);
      }
    },
    setTtlKeepalive: async (opts) => {
      const convId = opts.conversationId?.trim() || currentSessionId();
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
          action: 'setTtlDesktopNotify',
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
      if (handoffGreetingDebounceTimer) {
        clearTimeout(handoffGreetingDebounceTimer);
        handoffGreetingDebounceTimer = null;
      }
      handoffGreetingPendingDebounced = null;
      const saved = persistHandoffGreetingPref(
        { mode, custom: state.handoffGreeting.custom },
        storage,
        doc
      );
      patch({ handoffGreeting: saved });
      enqueueHandoffGreetingSync(saved);
    },
    setHandoffGreetingCustom: (custom) => {
      const cleaned = sanitizeHandoffGreetingCustom(custom);
      const saved = persistHandoffGreetingPref(
        { mode: 'custom', custom: cleaned },
        storage,
        doc
      );
      patch({ handoffGreeting: saved });
      // Supersede any unsent mode switch so it cannot flush ahead of the typed custom text.
      handoffGreetingDesired = null;
      handoffGreetingPendingDebounced = saved;
      if (handoffGreetingDebounceTimer) {
        clearTimeout(handoffGreetingDebounceTimer);
      }
      handoffGreetingDebounceTimer = setTimeout(() => {
        handoffGreetingDebounceTimer = null;
        flushPendingHandoffGreetingSync(false);
      }, 300);
    },
    copyHandoffBrief: async () => {
      const ok = await copyCurrentHandoff('brief', (brief) => brief.markdown || '', {
        allowPinnedRescue: true,
      });
      setCopyBadge(ok ? 'brief' : 'error');
    },
    copyHandoffPrompt: async () => {
      flushPendingHandoffGreetingSync(false);
      const ok = await copyCurrentHandoff(
        'brief',
        (brief) => buildSemanticHandoffPrompt(brief, state.locale, state.handoffGreeting),
        { allowPinnedRescue: true }
      );
      setCopyBadge(ok ? 'prompt' : 'error');
    },
    copyCompactCommand: async () => {
      const ok = await copyCurrentHandoff('brief', formatCompactForCopy, {
        allowPinnedRescue: true,
      });
      setCopyBadge(ok ? 'compact' : 'error');
    },
    refreshSafetyAudit: async () => {
      patch({ safetyRefreshing: true });
      try {
        const res = await api.request('/api/safety-audit');
        const next: Partial<DashboardState> = { safety: res, safetyRefreshing: false };
        if (typeof res.desktopNotifyEnabled === 'boolean') {
          next.safetyBurnAlertEnabled = res.desktopNotifyEnabled;
          writeBoolPref(storage, SAFETY_BURN_ALERT_KEY, res.desktopNotifyEnabled);
        }
        patch(next);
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
          action: 'setSafetyDesktopNotify',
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
    toggleCliStats: async () => {
      const nextOpen = !state.cliStatsOpen;
      patch({ cliStatsOpen: nextOpen });
      if (nextOpen) {
        await loadCliStatsInternal();
      }
    },
    refreshCliStats: async () => {
      await loadCliStatsInternal();
    },
    setCliStatsTab: (tab) => {
      patch({ cliStatsTab: tab });
    },
    setSearchQuery: (query) => {
      patch({ searchQuery: query });
    },
    executeSearch: executeSearchInternal,
    inspectSource: async (sourceId, label, start = 0) => {
      const reqSeq = ++searchRequestSeq;
      const convId = currentSessionId();
      patch({
        searchQuery: label, searchLoading: true, searchError: '',
        searchMode: 'chunks', searchHits: [], searchChunksLabel: label,
        sourceId, ...(start ? {} : { searchChunks: [], chunkCount: 0, nextChunk: 0 }),
      });
      try {
        const res = await api.request('/api/source-chunks', {
          sourceId, scope: state.scope, ord: start,
          ...(convId ? { conversationId: convId } : {}),
        });
        if (reqSeq !== searchRequestSeq) return;
        const chunks = (res.chunks ?? []).filter(ch => !start || ch.ord >= start);
        if (chunks.length) {
          patch({
            searchLoading: false,
            searchChunks: start ? state.searchChunks.concat(chunks) : chunks,
            chunkCount: res.chunkCount ?? 0,
            nextChunk: res.hasNext ? res.endOrd + 1 : 0,
          });
          if (!start) doc?.getElementById('search-inspector-card')?.scrollIntoView?.({ behavior: 'smooth' });
          return;
        }
        if (start) throw new Error(t(state.locale, 'sourceChanged'));
      } catch (err) {
        if (reqSeq !== searchRequestSeq) return;
        patch({ searchLoading: false, searchError: String(err) });
        return;
      }
      await executeSearchInternal(label);
    },
    purgeScope: async () => {
      const { scope, locale } = state;
      const convId = currentSessionId();
      if (state.purgeLoading) return;
      if (scope === 'conversation' && !isSpecificSessionId(convId)) {
        patch({ purgeError: t(locale, 'purgeUnbound') });
        return;
      }
      const label = scope === 'app' ? 'purgeAppTip' : scope === 'lifetime' ? 'purgeLifetimeBtn' : 'purgeConvBtn';
      const target = t(locale, label) + (scope === 'conversation' ? ' ' + convId : '');
      if (!win?.confirm(t(locale, 'confirmPurge', { target }))) return;
      if (scope !== state.scope || convId !== currentSessionId()) return;
      patch({ purgeLoading: true, purgeError: '' });
      try {
        await api.request('/api/purge', {
          scope, ...(scope === 'conversation' ? { conversationId: convId } : {}),
        });
        searchRequestSeq++;
        cliStatsRequestSeq++;
        patch({
          searchHits: [],
          searchChunks: [],
          searchLoading: false,
          nextChunk: 0,
          cliStats: null,
          cliStatsLoading: false,
          cliStatsError: '',
        });
        patch({ purgeLoading: false });
        await refreshAll(true);
        if (state.cliStatsOpen) {
          await loadCliStatsInternal();
        }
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
      if (kind === 'prompt') {
        flushPendingHandoffGreetingSync(false);
      }
      patch({ popoutQuickBusyKind: kind });
      try {
        const copied = await copyCurrentHandoff(
          'brief',
          (brief, compactCmd) =>
            kind === 'prompt'
              ? buildSemanticHandoffPrompt(brief, state.locale, state.handoffGreeting)
              : kind === 'compact'
                ? formatCompactForCopy(brief, compactCmd)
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
