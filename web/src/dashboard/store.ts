import type {
  CacheDiagResponse,
  Chunk,
  DoctorResponse,
  HandoffBriefDTO,
  Hit,
  IslandSnapshotResponse,
  QuotaResponse,
  RemoteNotifyChannel,
  ResumeResponse,
  SafetyAuditResponse,
  SearchScope,
  StatsResponse,
  UILocale,
  UIPalette,
  UIThemeMode,
  VersionResponse,
  WatchdogAction,
  WatchdogResponse,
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
  type HandoffGreetingMode,
  type HandoffGreetingPref,
} from './handoff-prompt';
import {
  buildResizeMessage,
  getFramelessNativeBridge,
  postFramelessIslandMessage,
} from './macos-bridge';

export type EffectiveTheme = 'light' | 'mocha';
export type UpdateSourceMode = 'auto' | 'official' | 'cn';

export type SectionId =
  | 'kv-cache-card'
  | 'safety-audit-card'
  | 'watchdog-card'
  | 'savings-breakdown-card'
  | 'search-inspector-card'
  | 'exempt-accordion'
  | 'gates-health-accordion';

export type RemoteNotifyEventKey =
  | 'stall'
  | 'safety_monitor'
  | 'watermark_critical'
  | 'keepalive_exhausted';

export const DEFAULT_ACTIVE_CATEGORIES: readonly string[] = [
  'images',
  'documents',
  'models3d',
  'music',
  'video',
  'archives',
];

export const ALL_REMOTE_NOTIFY_EVENTS: readonly RemoteNotifyEventKey[] = [
  'stall',
  'safety_monitor',
  'watermark_critical',
  'keepalive_exhausted',
];

export interface RemoteNotifyDraft {
  enabled: boolean;
  channel: RemoteNotifyChannel;
  cooldownSec: number;
  urlInput: string;
  tokenInput: string;
  targetInput: string;
  events: RemoteNotifyEventKey[];
  urlHint: string;
  hasToken: boolean;
  targetHint: string;
  pendingClearUrl: boolean;
  pendingClearToken: boolean;
  dirty: boolean;
  saving: boolean;
  testing: boolean;
  statusMsg: string;
  statusKind: '' | 'ok' | 'err';
  envLocked: boolean;
  configured: boolean;
  circuitRetryInSec: number;
}

export interface DashboardState {
  version: string;
  locale: Locale;
  themeMode: UIThemeMode;
  palette: UIPalette;
  effectiveTheme: EffectiveTheme;
  scope: SearchScope;
  autoFollow: boolean;
  lockedConversationId: string;
  activeSection: SectionId;

  loading: boolean;
  refreshing: boolean;
  disconnected: boolean;
  lastError: string;
  lastUpdatedMs: number;

  stats: StatsResponse | null;
  doctor: DoctorResponse | null;
  cacheDiag: CacheDiagResponse | null;
  watchdog: WatchdogResponse | null;
  resume: ResumeResponse | null;
  safety: SafetyAuditResponse | null;
  quota: QuotaResponse | null;
  island: IslandSnapshotResponse | null;
  versionStatus: VersionResponse | null;

  // Topbar interactive states
  appearanceMenuOpen: boolean;
  updateSourceMenuOpen: boolean;
  keepaliveMenuOpen: boolean;
  updateSource: UpdateSourceMode;
  autoUpdateEnabled: boolean;
  versionChecking: boolean;
  versionInstalling: boolean;
  versionInstalledMessage: string;
  versionUpdateError: string;
  versionBannerDismissed: boolean;
  quotaRefreshing: boolean;
  quotaStale: boolean;
  quotaFetchedAtMs: number;
  popoutState: 'idle' | 'opening' | 'opened' | 'focused' | 'failed';
  popoutPinned: boolean;
  isPopoutWindow: boolean;
  isFramelessIsland: boolean;

  // Frameless Dynamic Island & popout companion states
  islandExpanded: boolean;
  islandLocked: boolean;
  islandHostOnly: boolean;
  popoutShowQuota: boolean;
  islandAutoLaunch: boolean;
  popoutQuickBusyKind: '' | 'prompt' | 'brief' | 'compact';
  popoutQuickCopyStatus: 'prompt' | 'brief' | 'compact' | 'error' | null;

  // Keepalive & Band 1 interactive states
  globalKeepaliveHydrated: boolean;
  globalKeepaliveMax: number;
  ttlNotifyEnabled: boolean;
  warmPending: boolean;
  errorViewerOpen: boolean;

  // Handoff drawer state
  handoffOpen: boolean;
  handoffLoading: boolean;
  handoffError: string;
  handoffBrief: HandoffBriefDTO | null;
  handoffGreeting: HandoffGreetingPref;
  handoffCopyStatus: 'brief' | 'prompt' | 'compact' | 'error' | null;

  // Star milestone banner state
  starBannerDismissed: boolean;
  starCopyStatus: 'copied' | 'error' | null;

  // Safety audit UI state
  safetyDetailsOpen: boolean;
  safetyRefreshing: boolean;
  safetyBurnAlertEnabled: boolean;
  safetyCopyStatus: 'copied' | 'error' | null;

  // Band 2: Stall Watchdog & Remote Push Alerts
  watchdogDesktopNotify: boolean;
  watchdogGuardOverride: boolean | null;
  watchdogCopyStatus: 'copied' | 'error' | null;
  remoteNotify: RemoteNotifyDraft;

  // Band 3: Search Inspector & Source Chunks
  searchQuery: string;
  searchLoading: boolean;
  searchError: string;
  searchMode: 'idle' | 'search' | 'chunks';
  searchHits: Hit[];
  searchChunks: Chunk[];
  searchChunksLabel: string;
  purgeLoading: boolean;
  purgeError: string;

  // Band 4: Exempt File Types & Cutoff/Warm
  warmMinCtxPct: number;
  cutoffBytes: number;
  activeCategories: string[];
  customExtensions: string[];
  exemptError: string;

  // Band 5: Lifecycle Gates & Storage Health
  cliFilterEnabled: boolean;
  readDedupEnabled: boolean;
  maintenanceStatus: 'idle' | 'running' | 'ok' | 'deferred' | 'error';
  maintenanceReclaimedBytes: number;
}

export interface DashboardStoreDeps {
  api?: ApiClient;
  doc?: Document | null;
  storage?: Storage | null;
  win?: Window | null;
  locationSearch?: string;
  pollIntervalMs?: number;
}

const UPDATE_SOURCE_KEY = 'agy-dart-update-source';
const AUTO_UPDATE_KEY = 'agy-dart-auto-update';
const TTL_NOTIFY_KEY = 'agy-dart-ttl-notify';
const SAFETY_BURN_ALERT_KEY = 'agy-dart-safety-burn-alert';
const WD_DESKTOP_NOTIFY_KEY = 'agy-dart-wd-desktop-notify';
const WARM_MIN_CTX_KEY = 'agy-dart-warm-min-ctx-pct';
const EXEMPT_CATEGORIES_KEY = 'agy-dart-exempt-categories';
const EXEMPT_CUSTOM_KEY = 'agy-dart-exempt-custom';
const REMOTE_NOTIFY_UI_KEY = 'agy-dart-remote-notify-ui';
const STAR_BANNER_DISMISSED_KEY = 'agy-dart-star-dismissed';
export const GH_STAR_CLI_CMD = 'gh api -X PUT /user/starred/zou172866/Antigravity-agy-dart';

function readBoolPref(storage: Storage | null, key: string, fallback = false): boolean {
  try {
    const raw = storage?.getItem(key);
    if (raw === '1' || raw === 'true') return true;
    if (raw === '0' || raw === 'false') return false;
  } catch {
    // ignore storage failures
  }
  return fallback;
}

function writeBoolPref(storage: Storage | null, key: string, val: boolean): void {
  try {
    storage?.setItem(key, val ? '1' : '0');
  } catch {
    // ignore storage failures
  }
}

function readIntPref(storage: Storage | null, key: string, fallback: number, min: number, max: number): number {
  try {
    const raw = storage?.getItem(key);
    if (raw !== null && raw !== undefined && raw !== '') {
      const n = Number(raw);
      if (Number.isFinite(n)) {
        return Math.max(min, Math.min(max, Math.round(n)));
      }
    }
  } catch {
    // ignore
  }
  return fallback;
}

function readStringListPref(storage: Storage | null, key: string, fallback: readonly string[]): string[] {
  try {
    const raw = storage?.getItem(key);
    if (raw) {
      const parsed = JSON.parse(raw);
      if (Array.isArray(parsed)) {
        return parsed.filter((x): x is string => typeof x === 'string');
      }
    }
  } catch {
    // ignore
  }
  return [...fallback];
}

function readUpdateSource(storage: Storage | null): UpdateSourceMode {
  try {
    const raw = storage?.getItem(UPDATE_SOURCE_KEY);
    if (raw === 'official' || raw === 'cn' || raw === 'auto') return raw;
  } catch {
    // ignore storage failures
  }
  return 'auto';
}

function readRemoteNotifyUiPref(storage: Storage | null): RemoteNotifyDraft {
  const base: RemoteNotifyDraft = {
    enabled: false,
    channel: 'webhook',
    cooldownSec: 300,
    urlInput: '',
    tokenInput: '',
    targetInput: '',
    events: [...ALL_REMOTE_NOTIFY_EVENTS],
    urlHint: '',
    hasToken: false,
    targetHint: '',
    pendingClearUrl: false,
    pendingClearToken: false,
    dirty: false,
    saving: false,
    testing: false,
    statusMsg: '',
    statusKind: '',
    envLocked: false,
    configured: false,
    circuitRetryInSec: 0,
  };
  try {
    const raw = storage?.getItem(REMOTE_NOTIFY_UI_KEY);
    if (!raw) return base;
    const parsed = JSON.parse(raw) as Partial<RemoteNotifyDraft>;
    if (typeof parsed.enabled === 'boolean') base.enabled = parsed.enabled;
    if (
      parsed.channel === 'webhook' ||
      parsed.channel === 'telegram' ||
      parsed.channel === 'feishu' ||
      parsed.channel === 'dingtalk' ||
      parsed.channel === 'bark' ||
      parsed.channel === 'ntfy'
    ) {
      base.channel = parsed.channel;
    }
    if (typeof parsed.cooldownSec === 'number' && Number.isFinite(parsed.cooldownSec)) {
      base.cooldownSec = Math.max(30, Math.min(3600, Math.floor(parsed.cooldownSec)));
    }
    if (Array.isArray(parsed.events)) {
      base.events = parsed.events.filter((e): e is RemoteNotifyEventKey =>
        (ALL_REMOTE_NOTIFY_EVENTS as readonly string[]).includes(e)
      );
    }
    if (typeof parsed.urlHint === 'string') base.urlHint = parsed.urlHint;
    if (typeof parsed.hasToken === 'boolean') base.hasToken = parsed.hasToken;
    if (typeof parsed.targetHint === 'string') base.targetHint = parsed.targetHint;
    if (typeof parsed.configured === 'boolean') base.configured = parsed.configured;
  } catch {
    // ignore
  }
  return base;
}

export interface DashboardStore {
  getState: () => DashboardState;
  subscribe: (listener: () => void) => () => void;
  start: () => void;
  stop: () => void;
  refreshAll: (manual?: boolean) => Promise<void>;
  setLocale: (locale: Locale) => Promise<void>;
  selectPalette: (palette: UIPalette) => Promise<void>;
  selectThemeMode: (mode: UIThemeMode) => Promise<void>;
  setAppearanceMenuOpen: (open: boolean) => void;
  setUpdateSourceMenuOpen: (open: boolean) => void;
  setKeepaliveMenuOpen: (open: boolean) => void;
  setUpdateSource: (source: UpdateSourceMode) => void;
  toggleAutoUpdate: () => Promise<void>;
  checkForUpdates: () => Promise<void>;
  installUpdate: () => Promise<void>;
  dismissVersionBanner: () => void;
  setScope: (scope: SearchScope) => Promise<void>;
  toggleAutoFollow: () => Promise<void>;
  refreshQuota: () => Promise<void>;
  openPopoutWindow: () => Promise<void>;
  togglePopoutPin: () => Promise<void>;
  jumpToSection: (id: SectionId) => void;
  setActiveSection: (id: SectionId) => void;
  setGlobalKeepalive: (maxCount: number) => Promise<void>;
  setTtlKeepalive: (opts: {
    enabled?: boolean;
    maxCount?: number;
    intervalSec?: number;
    followGlobal?: boolean;
    resetCount?: boolean;
  }) => Promise<void>;
  toggleTtlNotify: () => Promise<void>;
  warmCacheNow: () => Promise<void>;
  setErrorViewerOpen: (open: boolean) => void;
  toggleHandoffDrawer: () => Promise<void>;
  closeHandoffDrawer: () => void;
  loadHandoffBrief: () => Promise<void>;
  setHandoffGreetingMode: (mode: HandoffGreetingMode) => void;
  setHandoffGreetingCustom: (custom: string) => void;
  copyHandoffBrief: () => Promise<void>;
  copyHandoffPrompt: () => Promise<void>;
  copyCompactCommand: () => Promise<void>;
  refreshSafetyAudit: () => Promise<void>;
  toggleSafetyDetails: () => void;
  toggleSafetyBurnAlert: () => Promise<void>;
  copySafetyRedactedEvidence: () => Promise<void>;

  // Star Banner
  handleStarBannerAction: (actionState: 'clicked' | 'dismissed' | 'copied_cli') => Promise<void>;

  // Watchdog & Remote Push Alerts
  toggleWatchdogDesktopNotify: () => Promise<void>;
  toggleWatchdogGuard: () => Promise<void>;
  selectWatchdogSession: (conversationId: string) => Promise<void>;
  snoozeWatchdog: (conversationId: string) => Promise<void>;
  markWatchdogIdle: (conversationId: string) => Promise<void>;
  copyWatchdogRescueBrief: () => Promise<void>;
  openWatchdogRescueDrawer: () => Promise<void>;
  toggleRemoteNotifyEnabled: () => void;
  setRemoteNotifyChannel: (channel: RemoteNotifyChannel) => void;
  setRemoteNotifyCooldown: (sec: number) => void;
  setRemoteNotifyField: (field: 'urlInput' | 'tokenInput' | 'targetInput', value: string) => void;
  clearRemoteNotifyUrl: () => void;
  clearRemoteNotifyToken: () => void;
  toggleRemoteNotifyEvent: (evKey: RemoteNotifyEventKey) => void;
  saveRemoteNotify: () => Promise<boolean>;
  testRemoteNotify: () => Promise<void>;

  // Search Inspector & Source Chunks
  setSearchQuery: (query: string) => void;
  executeSearch: (overrideQuery?: string) => Promise<void>;
  inspectSource: (sourceId: string, label: string) => Promise<void>;
  purgeScope: () => Promise<void>;

  // Exempt File Types & Cutoff
  setWarmMinCtxPct: (pct: number) => void;
  setCutoffBytes: (bytes: number) => Promise<void>;
  toggleExemptCategory: (categoryId: string) => Promise<void>;
  addCustomExemption: (rawExt: string) => Promise<boolean>;
  removeCustomExemption: (ext: string) => Promise<void>;
  resetExemptions: () => Promise<void>;

  // Lifecycle Gates & Engine Health
  toggleCliFilter: () => Promise<void>;
  toggleReadDedup: () => Promise<void>;
  runMaintenance: (action: 'optimize' | 'vacuum') => Promise<void>;

  // Frameless Dynamic Island & Popout Companion
  expandFramelessIsland: (opts?: { lock?: boolean; animate?: boolean }) => void;
  collapseFramelessIsland: (opts?: { force?: boolean; animate?: boolean; suppressHoverUntilExit?: boolean }) => void;
  handleFramelessCapsuleClick: () => void;
  handleFramelessDragMouseDown: (detailCount?: number) => void;
  toggleFramelessLock: () => void;
  toggleFramelessHostOnly: () => Promise<void>;
  toggleFramelessShowQuota: () => Promise<void>;
  toggleFramelessAutoLaunch: () => Promise<void>;
  closeFramelessIsland: () => void;
  quickCopyPopoutHandoff: (kind: 'prompt' | 'brief' | 'compact') => Promise<void>;
}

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

    starBannerDismissed: readBoolPref(storage, STAR_BANNER_DISMISSED_KEY, false),
    starCopyStatus: null,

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
  let popoutWorker: Worker | null = null;
  let started = false;
  let copyResetTimer: ReturnType<typeof setTimeout> | null = null;
  let searchRequestSeq = 0;
  let handoffRequestSeq = 0;
  let handoffBriefSessionId = '';
  let handoffInFlight: {
    seq: number;
    sessionId: string;
    promise: Promise<HandoffBriefDTO | null>;
  } | null = null;
  let globalKeepaliveActionSeq = 0;
  let inFlightGlobalKeepaliveCount = 0;
  let lastAutoPollMs = 0;

  // Frameless Island runtime timers & listeners
  let hoverExpandTimer: ReturnType<typeof setTimeout> | null = null;
  let hoverCollapseTimer: ReturnType<typeof setTimeout> | null = null;
  let suppressHoverExpandUntil = 0;
  let dragSuppressClickUntil = 0;
  let lastBoundsKey = '';
  let lastPrefsSeq = -1;
  let lastFocusSeq = -1;
  let framelessCleanupFns: Array<() => void> = [];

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
      handoffInFlight = null;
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
    if (
      expectedSessionId &&
      isSpecificSessionId(brief.sessionId) &&
      brief.sessionId !== expectedSessionId
    ) {
      return false;
    }
    return true;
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

  function persistRemoteNotifyUi(rn: RemoteNotifyDraft): void {
    try {
      storage?.setItem(
        REMOTE_NOTIFY_UI_KEY,
        JSON.stringify({
          enabled: rn.enabled,
          channel: rn.channel,
          cooldownSec: rn.cooldownSec,
          events: rn.events,
          urlHint: rn.urlHint,
          hasToken: rn.hasToken,
          targetHint: rn.targetHint,
          configured: rn.configured,
        })
      );
    } catch {
      // ignore
    }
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

  function syncFramelessBounds(animate = true, force = false): void {
    if (!state.isFramelessIsland) return;
    if (doc) {
      doc.documentElement.setAttribute(
        'data-island-state',
        state.islandExpanded ? 'expanded' : 'collapsed'
      );
    }
    const msg = buildResizeMessage({
      expanded: state.islandExpanded,
      locked: state.islandLocked,
      palette: state.palette,
      animate,
      showQuota: state.popoutShowQuota,
      doc,
    });
    const key = `${msg.expanded ? 1 : 0}:${msg.locked ? 1 : 0}:${msg.width}:${msg.height}:${msg.radius}`;
    if (!force && key === lastBoundsKey) return;
    lastBoundsKey = key;
    postFramelessIslandMessage(msg, win ?? undefined);
  }

  function expandFramelessIsland(opts: { lock?: boolean; animate?: boolean } = {}): void {
    if (!state.isFramelessIsland) return;
    if (hoverCollapseTimer !== null) {
      clearTimeout(hoverCollapseTimer);
      hoverCollapseTimer = null;
    }
    if (hoverExpandTimer !== null) {
      clearTimeout(hoverExpandTimer);
      hoverExpandTimer = null;
    }
    suppressHoverExpandUntil = 0;
    const nextLocked = opts.lock ? true : state.islandLocked;
    patch({ islandExpanded: true, islandLocked: nextLocked });
    if (opts.lock) {
      postFramelessIslandMessage({ type: 'setLocked', locked: true }, win ?? undefined);
    }
    syncFramelessBounds(opts.animate !== false, true);
  }

  function collapseFramelessIsland(
    opts: { force?: boolean; animate?: boolean; suppressHoverUntilExit?: boolean } = {}
  ): void {
    if (!state.isFramelessIsland) return;
    if (hoverExpandTimer !== null) {
      clearTimeout(hoverExpandTimer);
      hoverExpandTimer = null;
    }
    if (hoverCollapseTimer !== null) {
      clearTimeout(hoverCollapseTimer);
      hoverCollapseTimer = null;
    }
    if (!opts.force && (state.islandLocked || state.popoutQuickBusyKind || state.appearanceMenuOpen)) {
      return;
    }
    if (opts.force && opts.suppressHoverUntilExit) {
      suppressHoverExpandUntil = Date.now() + 900;
    }
    const clearLock = Boolean(opts.force && state.islandLocked);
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
    if (!state.isFramelessIsland) return;
    if (hoverCollapseTimer !== null) {
      clearTimeout(hoverCollapseTimer);
      hoverCollapseTimer = null;
    }
    if (Date.now() < suppressHoverExpandUntil) return;
    if (!state.islandExpanded && hoverExpandTimer === null) {
      hoverExpandTimer = setTimeout(() => {
        hoverExpandTimer = null;
        if (Date.now() < suppressHoverExpandUntil) return;
        expandFramelessIsland({ lock: false });
      }, 110);
    }
  }

  function handleFramelessPointerLeave(immediate = false): void {
    if (!state.isFramelessIsland) return;
    suppressHoverExpandUntil = 0;
    if (hoverExpandTimer !== null) {
      clearTimeout(hoverExpandTimer);
      hoverExpandTimer = null;
    }
    if (!state.islandExpanded || state.islandLocked) return;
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
    if (!state.isFramelessIsland || framelessCleanupFns.length > 0) return;

    if (typeof window !== 'undefined' && (!win || win === window)) {
      window.__agyIslandNativePointerEnter = () => {
        handleFramelessPointerEnter();
      };
      window.__agyIslandNativePointerLeave = (immediate = false) => {
        handleFramelessPointerLeave(Boolean(immediate));
      };
      window.__agyIslandNativeHostHide = () => {
        if (state.isFramelessIsland && state.islandExpanded && !state.islandLocked) {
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
        if (state.isFramelessIsland && state.islandExpanded && !state.islandLocked) {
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
        if (ev.key !== 'Escape' || !state.isFramelessIsland || !state.islandExpanded) return;
        if (state.appearanceMenuOpen) {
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
        if (state.isFramelessIsland && state.islandExpanded && !state.islandLocked) {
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
    if (!state.isPopoutWindow || popoutWorker || typeof Worker !== 'function') return;
    try {
      const worker = new Worker('/ui/popout-worker.js');
      worker.onmessage = (ev: MessageEvent<{ type?: string }>) => {
        if (ev.data?.type && ev.data.type !== 'tick') return;
        const now = Date.now();
        if (now - lastAutoPollMs < 900) return;
        lastAutoPollMs = now;
        void refreshAll(false);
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
    lastAutoPollMs = Date.now();
    const reqGlobalKeepaliveSeq = globalKeepaliveActionSeq;
    const sessionId = currentSessionId();
    const scope = state.scope;

    void refreshQuotaInBackground();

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
    } else if (!firstErr) {
      firstErr = statsRes.reason instanceof Error ? statsRes.reason.message : String(statsRes.reason);
    }

    if (doctorRes.status === 'fulfilled') {
      next.doctor = doctorRes.value;
      anySuccess = true;
    } else if (!firstErr) {
      firstErr = doctorRes.reason instanceof Error ? doctorRes.reason.message : String(doctorRes.reason);
    }

    if (cacheDiagRes.status === 'fulfilled') {
      next.cacheDiag = cacheDiagRes.value;
      anySuccess = true;
    }

    if (watchdogRes.status === 'fulfilled') {
      next.watchdog = watchdogRes.value;
      const rawGlobalMax = watchdogRes.value.globalTtlKeepaliveMaxCount;
      if (typeof rawGlobalMax === 'number' && Number.isFinite(rawGlobalMax)) {
        next.globalKeepaliveHydrated = true;
        if (
          inFlightGlobalKeepaliveCount === 0 &&
          globalKeepaliveActionSeq === reqGlobalKeepaliveSeq
        ) {
          next.globalKeepaliveMax = Math.max(0, Math.min(20, Math.floor(rawGlobalMax)));
        }
      }
      anySuccess = true;
    }

    if (resumeRes.status === 'fulfilled') {
      next.resume = resumeRes.value;
      anySuccess = true;
    }

    if (safetyRes.status === 'fulfilled') {
      next.safety = safetyRes.value;
      anySuccess = true;
    }

    if (versionRes.status === 'fulfilled') {
      next.versionStatus = versionRes.value;
      anySuccess = true;
    }

    if (anySuccess) {
      next.disconnected = false;
      next.lastError = '';
      next.lastUpdatedMs = Date.now();
    } else {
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
    mode: 'brief' | 'agent' = 'brief'
  ): Promise<HandoffBriefDTO | null> {
    const reqSessionId = currentSessionId();
    const reqSeq = ++handoffRequestSeq;
    patch({ handoffLoading: true, handoffError: '' });

    const promise = (async (): Promise<HandoffBriefDTO | null> => {
      try {
        const res = await api.request('/api/handoff', {
          ...(reqSessionId ? { sessionId: reqSessionId } : {}),
          mode,
        });
        if (reqSeq !== handoffRequestSeq || currentSessionId() !== reqSessionId) {
          return null;
        }
        const rawBrief = res.brief ?? null;
        const mismatched = Boolean(
          rawBrief &&
            reqSessionId &&
            isSpecificSessionId(rawBrief.sessionId) &&
            rawBrief.sessionId !== reqSessionId
        );
        const validBrief = mismatched ? null : rawBrief;
        handoffBriefSessionId = validBrief ? reqSessionId : '';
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
        patch({
          handoffLoading: false,
          handoffBrief: null,
          handoffError: err instanceof Error ? err.message : String(err),
        });
        return null;
      } finally {
        if (handoffInFlight?.seq === reqSeq) {
          handoffInFlight = null;
        }
      }
    })();

    handoffInFlight = { seq: reqSeq, sessionId: reqSessionId, promise };
    return promise;
  }

  async function ensureCurrentHandoffBrief(
    mode: 'brief' | 'agent' = 'brief'
  ): Promise<HandoffBriefDTO | null> {
    const current = getCurrentHandoffBrief();
    if (current) return current;

    const targetSessionId = currentSessionId();
    if (
      handoffInFlight &&
      handoffInFlight.sessionId === targetSessionId &&
      handoffInFlight.seq === handoffRequestSeq
    ) {
      await handoffInFlight.promise;
      return getCurrentHandoffBrief();
    }

    await loadHandoffInternal(mode);
    return getCurrentHandoffBrief();
  }

  async function copyCurrentHandoff(
    mode: 'brief' | 'agent',
    format: (brief: HandoffBriefDTO) => string
  ): Promise<boolean> {
    const brief = await ensureCurrentHandoffBrief(mode);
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
      handoffInFlight = null;
      stopThemeSync();
      unbindFramelessListeners();
      stopPopoutWorker();
      streamSub?.stop();
      streamSub = null;
      if (hoverExpandTimer) {
        clearTimeout(hoverExpandTimer);
        hoverExpandTimer = null;
      }
      if (hoverCollapseTimer) {
        clearTimeout(hoverCollapseTimer);
        hoverCollapseTimer = null;
      }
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
      patch({ locale });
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
      const mySeq = ++globalKeepaliveActionSeq;
      inFlightGlobalKeepaliveCount += 1;
      patch({ globalKeepaliveMax: clamped });
      try {
        const res = await api.request('/api/watchdog/action', {
          action: 'setGlobalKeepalive' as WatchdogAction,
          maxCount: clamped,
          enabled: clamped > 0,
        });
        if (
          globalKeepaliveActionSeq === mySeq &&
          'globalTtlKeepaliveMaxCount' in res &&
          typeof res.globalTtlKeepaliveMaxCount === 'number' &&
          Number.isFinite(res.globalTtlKeepaliveMaxCount)
        ) {
          patch({
            globalKeepaliveMax: Math.max(0, Math.min(20, Math.floor(res.globalTtlKeepaliveMaxCount))),
          });
        }
      } catch (err) {
        if (globalKeepaliveActionSeq === mySeq) {
          patch({
            globalKeepaliveMax: prevMax,
            lastError: err instanceof Error ? err.message : String(err),
          });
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
        patch({ handoffOpen: false });
        return;
      }
      patch({ handoffOpen: true });
      if (!getCurrentHandoffBrief()) {
        await loadHandoffInternal();
      }
    },
    closeHandoffDrawer: () => {
      patch({ handoffOpen: false });
    },
    loadHandoffBrief: async () => {
      await loadHandoffInternal();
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
      const ok = await copyCurrentHandoff('brief', (brief) => brief.markdown || '');
      setCopyBadge(ok ? 'brief' : 'error');
    },
    copyHandoffPrompt: async () => {
      const ok = await copyCurrentHandoff('brief', (brief) =>
        buildSemanticHandoffPrompt(brief, state.locale, state.handoffGreeting)
      );
      setCopyBadge(ok ? 'prompt' : 'error');
    },
    copyCompactCommand: async () => {
      const ok = await copyCurrentHandoff('brief', (brief) =>
        buildCompactCommand(brief, state.locale)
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

    // Star Milestone Banner
    handleStarBannerAction: async (actionState) => {
      if (actionState === 'copied_cli') {
        const copied = await copyViaIslandOrClipboard(GH_STAR_CLI_CMD);
        patch({ starCopyStatus: copied ? 'copied' : 'error' });
        setTimeout(() => {
          writeBoolPref(storage, STAR_BANNER_DISMISSED_KEY, true);
          patch({ starCopyStatus: null, starBannerDismissed: true });
        }, 2200);
      } else {
        writeBoolPref(storage, STAR_BANNER_DISMISSED_KEY, true);
        patch({ starBannerDismissed: true });
      }
      await Promise.allSettled([
        api.request('/api/star-prompt', { state: actionState, action: actionState }),
      ]);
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
      const ok = await copyCurrentHandoff('agent', (brief) => brief.markdown || '');
      patch({ watchdogCopyStatus: ok ? 'copied' : 'error' });
      setTimeout(() => patch({ watchdogCopyStatus: null }), 2000);
    },
    openWatchdogRescueDrawer: async () => {
      patch({ handoffOpen: true });
      await loadHandoffInternal();
      const drawer = doc?.getElementById('kv-handoff-drawer');
      if (drawer && typeof drawer.scrollIntoView === 'function') {
        drawer.scrollIntoView({ behavior: 'smooth', block: 'nearest' });
      }
    },
    toggleRemoteNotifyEnabled: () => {
      if (state.remoteNotify.envLocked) return;
      const next = { ...state.remoteNotify, enabled: !state.remoteNotify.enabled, dirty: true };
      patch({ remoteNotify: next });
    },
    setRemoteNotifyChannel: (channel) => {
      if (state.remoteNotify.envLocked) return;
      patch({
        remoteNotify: {
          ...state.remoteNotify,
          channel,
          dirty: true,
          pendingClearUrl: false,
          pendingClearToken: false,
        },
      });
    },
    setRemoteNotifyCooldown: (sec) => {
      if (state.remoteNotify.envLocked) return;
      const clamped = Number.isFinite(sec) ? Math.max(30, Math.min(3600, Math.floor(sec))) : 300;
      patch({ remoteNotify: { ...state.remoteNotify, cooldownSec: clamped, dirty: true } });
    },
    setRemoteNotifyField: (field, value) => {
      if (state.remoteNotify.envLocked) return;
      patch({ remoteNotify: { ...state.remoteNotify, [field]: value, dirty: true } });
    },
    clearRemoteNotifyUrl: () => {
      if (state.remoteNotify.envLocked) return;
      patch({
        remoteNotify: {
          ...state.remoteNotify,
          urlInput: '',
          urlHint: '',
          pendingClearUrl: true,
          dirty: true,
        },
      });
    },
    clearRemoteNotifyToken: () => {
      if (state.remoteNotify.envLocked) return;
      patch({
        remoteNotify: {
          ...state.remoteNotify,
          tokenInput: '',
          hasToken: false,
          pendingClearToken: true,
          dirty: true,
        },
      });
    },
    toggleRemoteNotifyEvent: (evKey) => {
      if (state.remoteNotify.envLocked) return;
      const prev = state.remoteNotify.events;
      const events = prev.includes(evKey)
        ? prev.filter((x) => x !== evKey)
        : [...prev, evKey];
      patch({ remoteNotify: { ...state.remoteNotify, events, dirty: true } });
    },
    saveRemoteNotify: async () => {
      const rn = state.remoteNotify;
      if (rn.envLocked) {
        patch({
          remoteNotify: {
            ...rn,
            statusMsg: t(state.locale, 'rnEnvLockedNotice'),
            statusKind: 'err',
          },
        });
        return false;
      }
      const urlVal = rn.urlInput.trim();
      const targetVal = rn.targetInput.trim();
      const tokVal = rn.tokenInput.trim();
      patch({
        remoteNotify: { ...rn, saving: true, statusMsg: '', statusKind: '' },
      });
      try {
        await api.request('/api/remote-notify', {
          action: 'save',
          channel: rn.channel,
          ...(urlVal ? { url: urlVal, webhook: urlVal } : {}),
        });
        const nextUrlHint = rn.pendingClearUrl && !urlVal ? '' : urlVal || rn.urlHint;
        const nextHasToken = rn.pendingClearToken && !tokVal ? false : Boolean(tokVal) || rn.hasToken;
        const nextTargetHint = targetVal || rn.targetHint;
        const nextConfigured = Boolean(
          nextUrlHint || (rn.channel === 'telegram' && nextHasToken && nextTargetHint)
        );
        const saved: RemoteNotifyDraft = {
          ...state.remoteNotify,
          saving: false,
          dirty: false,
          urlInput: '',
          tokenInput: '',
          targetInput: '',
          urlHint: nextUrlHint,
          hasToken: nextHasToken,
          targetHint: nextTargetHint,
          pendingClearUrl: false,
          pendingClearToken: false,
          configured: nextConfigured,
          statusMsg: t(state.locale, 'rnSavedMsg'),
          statusKind: 'ok',
        };
        persistRemoteNotifyUi(saved);
        patch({ remoteNotify: saved });
        return true;
      } catch (err) {
        const msg = err instanceof Error ? err.message : 'network error';
        patch({
          remoteNotify: {
            ...state.remoteNotify,
            saving: false,
            statusMsg: t(state.locale, 'rnSaveFailMsg', { err: msg }),
            statusKind: 'err',
          },
        });
        return false;
      }
    },
    testRemoteNotify: async () => {
      const rn = state.remoteNotify;
      patch({
        remoteNotify: { ...rn, testing: true, statusMsg: '', statusKind: '' },
      });
      const urlVal = rn.urlInput.trim() || rn.urlHint;
      const startedMs = Date.now();
      try {
        await api.request('/api/remote-notify', {
          action: 'test',
          channel: rn.channel,
          ...(urlVal ? { url: urlVal } : {}),
        });
        const elapsed = Math.max(1, Date.now() - startedMs);
        patch({
          remoteNotify: {
            ...state.remoteNotify,
            testing: false,
            statusMsg: t(state.locale, 'rnTestOkMsg', { ch: rn.channel, ms: elapsed }),
            statusKind: 'ok',
          },
        });
      } catch (err) {
        const msg = err instanceof Error ? err.message : 'network error';
        patch({
          remoteNotify: {
            ...state.remoteNotify,
            testing: false,
            statusMsg: t(state.locale, 'rnTestFailMsg', { err: msg }),
            statusKind: 'err',
          },
        });
      }
    },

    // Band 3: Search Inspector & Source Chunks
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

    // Band 4: Exempt File Types & Cutoff
    setWarmMinCtxPct: (pct) => {
      const clamped = Number.isFinite(pct) ? Math.max(0, Math.min(100, Math.round(pct))) : 15;
      try {
        storage?.setItem(WARM_MIN_CTX_KEY, String(clamped));
      } catch {
        // ignore
      }
      patch({ warmMinCtxPct: clamped });
    },
    setCutoffBytes: async (bytes) => {
      const prev = state.cutoffBytes;
      const next = Math.max(0, Math.round(bytes));
      patch({ cutoffBytes: next, exemptError: '' });
      try {
        const convId = currentSessionId();
        const res = await api.request('/api/cutoff', {
          cutoffBytes: next,
          scope: state.scope,
          ...(convId ? { conversationId: convId } : {}),
        });
        patch({ cutoffBytes: res.cutoffBytes });
      } catch (err) {
        patch({
          cutoffBytes: prev,
          exemptError: err instanceof Error ? err.message : String(err),
        });
      }
    },
    toggleExemptCategory: async (categoryId) => {
      const prev = state.activeCategories;
      const next = prev.includes(categoryId)
        ? prev.filter((c) => c !== categoryId)
        : [...prev, categoryId];
      try {
        storage?.setItem(EXEMPT_CATEGORIES_KEY, JSON.stringify(next));
      } catch {
        // ignore
      }
      patch({ activeCategories: next, exemptError: '' });
      try {
        await api.request('/api/exemptions', { action: 'toggleCategory', ext: categoryId });
      } catch (err) {
        patch({
          activeCategories: prev,
          exemptError: err instanceof Error ? err.message : String(err),
        });
      }
    },
    addCustomExemption: async (rawExt) => {
      const trimmed = rawExt.trim();
      if (!trimmed) return false;
      const cleanExt = trimmed.startsWith('*.') ? trimmed.slice(1) : trimmed;
      if (!/^\.?[A-Za-z0-9][A-Za-z0-9._+-]{0,31}$/.test(cleanExt)) {
        patch({ exemptError: t(state.locale, 'invalidExtFmt') });
        return false;
      }
      patch({ exemptError: '' });
      try {
        const res = await api.request('/api/exemptions', { action: 'add', ext: cleanExt });
        const nextList = Array.isArray(res.exemptions)
          ? res.exemptions
          : Array.from(new Set([...state.customExtensions, cleanExt]));
        try {
          storage?.setItem(EXEMPT_CUSTOM_KEY, JSON.stringify(nextList));
        } catch {
          // ignore
        }
        patch({ customExtensions: nextList });
        return true;
      } catch (err) {
        patch({ exemptError: err instanceof Error ? err.message : String(err) });
        return false;
      }
    },
    removeCustomExemption: async (ext) => {
      patch({ exemptError: '' });
      try {
        const res = await api.request('/api/exemptions', { action: 'remove', ext });
        const nextList = Array.isArray(res.exemptions)
          ? res.exemptions
          : state.customExtensions.filter((e) => e !== ext);
        try {
          storage?.setItem(EXEMPT_CUSTOM_KEY, JSON.stringify(nextList));
        } catch {
          // ignore
        }
        patch({ customExtensions: nextList });
      } catch (err) {
        patch({ exemptError: err instanceof Error ? err.message : String(err) });
      }
    },
    resetExemptions: async () => {
      const defaults = [...DEFAULT_ACTIVE_CATEGORIES];
      try {
        storage?.setItem(EXEMPT_CATEGORIES_KEY, JSON.stringify(defaults));
        storage?.setItem(EXEMPT_CUSTOM_KEY, JSON.stringify([]));
      } catch {
        // ignore
      }
      patch({ activeCategories: defaults, customExtensions: [], exemptError: '' });
      await Promise.allSettled([api.request('/api/exemptions', { action: 'reset' })]);
    },

    // Band 5: Lifecycle Gates & Engine Health
    toggleCliFilter: async () => {
      const prev = state.cliFilterEnabled;
      const next = !prev;
      patch({ cliFilterEnabled: next });
      try {
        const res = await api.request('/api/cli-filter', { enabled: next });
        patch({ cliFilterEnabled: res.enabled });
      } catch {
        patch({ cliFilterEnabled: prev });
      }
    },
    toggleReadDedup: async () => {
      const prev = state.readDedupEnabled;
      const next = !prev;
      patch({ readDedupEnabled: next });
      try {
        const res = await api.request('/api/read-dedup', { enabled: next });
        patch({ readDedupEnabled: res.enabled });
      } catch {
        patch({ readDedupEnabled: prev });
      }
    },
    runMaintenance: async (action) => {
      patch({ maintenanceStatus: 'running', maintenanceReclaimedBytes: 0 });
      try {
        const res = await api.request('/api/maintenance', { action });
        if ('checkpointStatus' in res) {
          patch({
            maintenanceStatus: res.checkpointStatus === 'busy' ? 'deferred' : 'ok',
          });
        } else {
          patch({ maintenanceStatus: 'ok' });
        }
        await refreshAll(true);
      } catch {
        patch({ maintenanceStatus: 'error' });
      }
    },

    // Frameless Dynamic Island & Popout Companion
    expandFramelessIsland,
    collapseFramelessIsland,
    handleFramelessCapsuleClick: () => {
      if (!state.isFramelessIsland) return;
      if (Date.now() < dragSuppressClickUntil) return;
      suppressHoverExpandUntil = 0;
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
        const copied = await copyCurrentHandoff('brief', (brief) =>
          kind === 'prompt'
            ? buildSemanticHandoffPrompt(brief, state.locale, state.handoffGreeting)
            : kind === 'compact'
              ? buildCompactCommand(brief, state.locale)
              : brief.markdown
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
