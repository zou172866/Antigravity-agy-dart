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

import type { EffectiveTheme } from '../generated/api-contract';
export type { EffectiveTheme };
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

export const UPDATE_SOURCE_KEY = 'agy-dart-update-source';
export const AUTO_UPDATE_KEY = 'agy-dart-auto-update';
export const TTL_NOTIFY_KEY = 'agy-dart-ttl-notify';
export const SAFETY_BURN_ALERT_KEY = 'agy-dart-safety-burn-alert';
export const WD_DESKTOP_NOTIFY_KEY = 'agy-dart-wd-desktop-notify';
export const WARM_MIN_CTX_KEY = 'agy-dart-warm-min-ctx-pct';
export const EXEMPT_CATEGORIES_KEY = 'agy-dart-exempt-categories';
export const EXEMPT_CUSTOM_KEY = 'agy-dart-exempt-custom';
export const REMOTE_NOTIFY_UI_KEY = 'agy-dart-remote-notify-ui';

export function readBoolPref(storage: Storage | null, key: string, fallback = false): boolean {
  try {
    const raw = storage?.getItem(key);
    if (raw === '1' || raw === 'true') return true;
    if (raw === '0' || raw === 'false') return false;
  } catch {
    // ignore storage failures
  }
  return fallback;
}

export function writeBoolPref(storage: Storage | null, key: string, val: boolean): void {
  try {
    storage?.setItem(key, val ? '1' : '0');
  } catch {
    // ignore storage failures
  }
}

export function readIntPref(storage: Storage | null, key: string, fallback: number, min: number, max: number): number {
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

export function readStringListPref(storage: Storage | null, key: string, fallback: readonly string[]): string[] {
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

export function readUpdateSource(storage: Storage | null): UpdateSourceMode {
  try {
    const raw = storage?.getItem(UPDATE_SOURCE_KEY);
    if (raw === 'official' || raw === 'cn' || raw === 'auto') return raw;
  } catch {
    // ignore storage failures
  }
  return 'auto';
}

export function readRemoteNotifyUiPref(storage: Storage | null): RemoteNotifyDraft {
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


export function persistRemoteNotifyUi(storage: Storage | null, rn: RemoteNotifyDraft): void {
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
