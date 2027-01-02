import type { JSX } from 'preact';
import { useRef } from 'preact/hooks';
import type { SearchScope, UIPalette, UIThemeMode } from '../../generated/api-contract';
import { t, type I18nKey } from '../../shared/i18n';
import { PALETTE_ORDER, THEME_MODES } from '../../shared/theme';
import {
  combineQuotaLevels,
  formatQuotaAgo,
  formatQuotaCountdownShort,
  resolveQuotaBucketLevel,
  resolveQuotaBucketPct,
  type QuotaLevel,
} from '../format';
import type { DashboardState, DashboardStore, SectionId, UpdateSourceMode } from '../store';
import {
  CaretDownIcon,
  PaletteGlyph,
  RefreshIcon,
  ThemeModeIcon,
  WindowPopoutIcon,
} from './Icons';
import {
  formatKeepaliveIntervalShort,
  KeepaliveControls,
  useClampPopoverToViewport,
} from './KeepaliveControls';

interface TopbarProps {
  state: DashboardState;
  store: DashboardStore;
}

function safeReleaseUrl(raw: unknown): string | null {
  if (typeof raw !== 'string') return null;
  const trimmed = raw.trim();
  if (!trimmed) return null;
  try {
    const parsed = new URL(trimmed);
    if (parsed.protocol === 'https:' || parsed.protocol === 'http:') {
      return parsed.href;
    }
  } catch {
    return null;
  }
  return null;
}

const SECTION_ITEMS: ReadonlyArray<{ id: SectionId; fullKey: I18nKey; shortKey: I18nKey }> = [
  { id: 'kv-cache-card', fullKey: 'navCtxOverview', shortKey: 'navCtxShort' },
  { id: 'safety-audit-card', fullKey: 'navSafetyMonitor', shortKey: 'navSafetyShort' },
  { id: 'watchdog-card', fullKey: 'navWatchdog', shortKey: 'navWatchdogShort' },
  { id: 'savings-breakdown-card', fullKey: 'navSavings', shortKey: 'navSavingsShort' },
  { id: 'search-inspector-card', fullKey: 'navSearch', shortKey: 'navSearchShort' },
  { id: 'exempt-accordion', fullKey: 'navExempt', shortKey: 'navExemptShort' },
  { id: 'gates-health-accordion', fullKey: 'navHealth', shortKey: 'navHealthShort' },
];

const PALETTE_LABEL_KEYS: Record<UIPalette, I18nKey> = {
  macaron: 'paletteMacaron',
  sakura: 'paletteSakura',
  unit00: 'paletteUnit00',
  kairos: 'paletteKairos',
  pandora: 'palettePandora',
  echo3: 'paletteEcho3',
  candy: 'paletteCandy',
  classic: 'paletteClassic',
};

const THEME_LABEL_KEYS: Record<UIThemeMode, I18nKey> = {
  auto: 'themeModeAutoShort',
  light: 'themeModeLight',
  mocha: 'themeModeMochaShort',
};

const UPDATE_SOURCES: ReadonlyArray<{ id: UpdateSourceMode; key: I18nKey }> = [
  { id: 'auto', key: 'updateSourceAuto' },
  { id: 'official', key: 'updateSourceOfficial' },
  { id: 'cn', key: 'updateSourceCn' },
];

function quotaFillClass(level: QuotaLevel): string {
  if (level === 'critical') return 'quota-mini-fill is-danger';
  if (level === 'warn') return 'quota-mini-fill is-warn';
  return 'quota-mini-fill';
}

export function Topbar({ state, store }: TopbarProps): JSX.Element {
  const { locale } = state;
  const keepalivePopoverRef = useRef<HTMLDivElement | null>(null);
  useClampPopoverToViewport(keepalivePopoverRef, state.keepaliveMenuOpen);

  const quotaSnap =
    state.quota && 'quota' in state.quota ? state.quota.quota : state.island?.quota;
  const quotaPool = quotaSnap?.gemini ?? quotaSnap?.thirdParty ?? null;
  const quota5hBucket = quotaPool?.fiveHour ?? null;
  const quotaWkBucket = quotaPool?.weekly ?? null;
  const quota5hPct = resolveQuotaBucketPct(quota5hBucket);
  const quotaWkPct = resolveQuotaBucketPct(quotaWkBucket);
  const quota5hLevel = resolveQuotaBucketLevel(quota5hBucket);
  const quotaWkLevel = resolveQuotaBucketLevel(quotaWkBucket);
  const quotaCardLevel = combineQuotaLevels(quota5hLevel, quotaWkLevel);
  const quota5hReset = quota5hBucket?.resetAtMs ?? 0;
  const quotaWkReset = quotaWkBucket?.resetAtMs ?? 0;
  const hasQuota = quota5hPct !== null || quotaWkPct !== null;
  const quotaBusy = state.quotaRefreshing || quotaSnap?.refreshing;
  const quotaStale = state.quotaRefreshFailed || quotaSnap?.stale;
  const showQuotaCard = hasQuota || Boolean(quotaBusy) || Boolean(quotaStale);
  const inHostedSidecar =
    typeof window !== 'undefined' &&
    (Boolean((window as unknown as { sidecar?: unknown }).sidecar) ||
      new URLSearchParams(window.location?.search ?? '').has('token'));
  const showAutoFollowChip = !inHostedSidecar || !state.autoFollow || state.isPopoutWindow;
  const showTelemetryStrip = state.disconnected || Boolean(state.lastError);
  const ago = quotaSnap?.available ? formatQuotaAgo(quotaSnap.fetchedAt, locale) : '';
  let quotaTitle = t(locale, 'quotaClickRefreshTip');
  if (quotaBusy) {
    quotaTitle = t(locale, 'quotaTipRefreshing');
  } else if (quotaStale) {
    quotaTitle = quotaSnap?.stale && ago ? t(locale, 'quotaTipCached', { ago }) : t(locale, 'quotaTipStale');
  } else if (ago) {
    quotaTitle = t(locale, 'quotaTipSynced', { ago });
  }

  const keepaliveConvId = store.currentSessionId();
  const keepaliveEnabled = Boolean(state.island?.keepalive?.enabled);
  const keepaliveUsed = state.island?.keepalive?.usedCount ?? 0;
  const keepaliveMax = state.island?.keepalive?.maxCount ?? state.globalKeepaliveMax ?? 0;
  const keepaliveIntervalSec =
    state.island?.keepalive?.intervalSec ?? state.globalKeepaliveIntervalSec ?? 0;
  const keepaliveIntervalShort = formatKeepaliveIntervalShort(keepaliveIntervalSec);

  const activeTitle = state.island?.activeConversationTitle?.trim() ?? '';
  const autoFollowLabel = state.autoFollow
    ? activeTitle
      ? t(locale, 'autoFollowOnWithTargetLabel', { target: activeTitle })
      : t(locale, 'autoFollowOnLabel')
    : activeTitle
      ? t(locale, 'autoFollowLockedWithTargetLabel', { target: activeTitle })
      : t(locale, 'autoFollowLockedLabel');

  const verInfo = state.versionStatus;
  const verIsStatus = Boolean(verInfo && verInfo.ok && !('error' in verInfo));
  const updateAvailable =
    verIsStatus &&
    verInfo &&
    'status' in verInfo &&
    (verInfo.status === 'update' || verInfo.status === 'update_available') &&
    'latestVersion' in verInfo &&
    Boolean(verInfo.latestVersion);
  const verError = verInfo && 'error' in verInfo ? verInfo.error : '';
  const upToDateManual = state.versionManualCheckCompleted && verIsStatus && !updateAvailable;

  const showBanner =
    !state.versionBannerDismissed &&
    (Boolean(updateAvailable) ||
      Boolean(upToDateManual) ||
      Boolean(verError) ||
      Boolean(state.versionInstalledMessage) ||
      Boolean(state.versionUpdateError));

  const freshnessText = state.disconnected
    ? t(locale, 'disconnected')
    : state.refreshing || state.loading
      ? t(locale, 'updating')
      : t(locale, 'updatedAt', {
          t: state.lastUpdatedMs
            ? new Date(state.lastUpdatedMs).toLocaleTimeString([], {
                hour: '2-digit',
                minute: '2-digit',
                second: '2-digit',
              })
            : '--',
        });

  const currentSourceLabel = t(
    locale,
    UPDATE_SOURCES.find((s) => s.id === state.updateSource)?.key ?? 'updateSourceAuto'
  );

  const popoutLabel =
    state.popoutState === 'opening'
      ? t(locale, 'popoutOpeningLabel')
      : state.popoutState === 'opened'
        ? t(locale, 'popoutOpenedLabel')
        : state.popoutState === 'focused'
          ? t(locale, 'popoutFocusedLabel')
          : state.popoutState === 'failed'
            ? t(locale, 'popoutFailedLabel')
            : t(locale, 'popoutOpenLabel');

  return (
    <header class="topbar" role="banner">
      <div class="topbar-row">
        <div class="topbar-left">
          <h1 class="brand-title">
            <span data-i18n="appTitle">{t(locale, 'appTitle')}</span>
          </h1>
          <span
            id="dashboard-version"
            class="version-pill tabular"
            title={t(locale, 'versionTip')}
          >
            {state.version}
          </span>

          <button
            id="version-check-btn"
            type="button"
            class={`version-check-btn ${updateAvailable ? 'has-update' : ''}`}
            disabled={state.versionChecking}
            title={t(locale, 'versionCheckTip')}
            onClick={() => void store.checkForUpdates()}
            data-popout-hide="true"
          >
            {state.versionChecking
              ? t(locale, 'versionCheckingBtn')
              : updateAvailable && verInfo && 'latestVersion' in verInfo && verInfo.latestVersion
                ? t(locale, 'versionUpdateAvailableBtn', { version: verInfo.latestVersion })
                : t(locale, 'versionCheckBtn')}
          </button>

          <button
            id="auto-update-install-btn"
            type="button"
            class={`toggle-chip ${state.autoUpdateEnabled ? 'is-on' : ''}`}
            aria-pressed={state.autoUpdateEnabled}
            data-enabled={state.autoUpdateEnabled ? '1' : '0'}
            disabled={!state.autoUpdateAvailable && !state.autoUpdateEnabled}
            title={t(locale, state.autoUpdateAvailable ? 'autoUpdateInstallTip' : 'autoUpdateUnavailable')}
            onClick={() => void store.toggleAutoUpdate()}
            data-popout-hide="true"
          >
            {t(locale, 'autoUpdateInstallLabel')}:{' '}
            {t(locale, !state.autoUpdateAvailable ? 'autoUpdatePaused' : state.autoUpdateEnabled ? 'stateOn' : 'stateOff')}
          </button>

          <div class="fold-wrap update-source-fold" id="update-source-fold" data-popout-hide="true">
            <button
              id="update-source-btn"
              type="button"
              class="update-source-btn"
              aria-expanded={state.updateSourceMenuOpen}
              aria-label={t(locale, 'updateSourceTip')}
              title={t(locale, 'updateSourceTip')}
              onClick={() => store.setUpdateSourceMenuOpen(!state.updateSourceMenuOpen)}
            >
              <span aria-hidden="true">▾</span>
              <span>{currentSourceLabel}</span>
            </button>
            {state.updateSourceMenuOpen && (
              <div class="fold-menu update-source-menu" id="update-source-menu" role="menu">
                <div class="fold-section-title">{t(locale, 'updateSourceTip')}</div>
                {UPDATE_SOURCES.map((src) => (
                  <button
                    key={src.id}
                    type="button"
                    role="menuitemradio"
                    aria-checked={state.updateSource === src.id}
                    class={`appearance-option ${state.updateSource === src.id ? 'is-active' : ''}`}
                    onClick={() => store.setUpdateSource(src.id)}
                  >
                    {t(locale, src.key)}
                  </button>
                ))}
              </div>
            )}
          </div>
        </div>

        <nav
          class="section-jump-strip"
          data-section-jump-strip="true"
          aria-label={t(locale, 'sectionNavTip')}
          data-popout-hide="true"
        >
          {SECTION_ITEMS.map((item) => {
            const isCurrent = state.activeSection === item.id;
            const fullLabel = t(locale, item.fullKey);
            return (
              <a
                key={item.id}
                href={`#${item.id}`}
                data-nav-target={item.id}
                class={`section-jump-chip ${isCurrent ? 'is-active' : ''}`}
                aria-current={isCurrent ? 'true' : undefined}
                aria-label={fullLabel}
                title={fullLabel}
                onClick={(ev) => {
                  ev.preventDefault();
                  store.jumpToSection(item.id);
                }}
              >
                <span class="section-nav-dot" aria-hidden="true" />
                <span class="section-jump-label">{t(locale, item.shortKey)}</span>
              </a>
            );
          })}
        </nav>
      </div>

      <div class="topbar-row topbar-controls-row">
        {!state.isPopoutWindow &&
          (quotaSnap?.manualOnly && !quotaSnap?.available ? (
            <button
              id="quota-manual-refresh"
              type="button"
              class="toggle-chip"
              title={t(locale, 'quotaClickRefreshTip')}
              onClick={() => void store.refreshQuota()}
              data-popout-hide="true"
            >
              {t(locale, 'quotaClickRefreshTip')}
            </button>
          ) : (
            <button
              id="quota-header-card"
              type="button"
              class={`quota-header-card ${showQuotaCard ? '' : 'hidden'} ${quotaBusy ? 'is-refreshing' : ''} ${quotaStale ? 'is-stale' : ''}`}
              data-level={quotaCardLevel}
              title={quotaTitle}
              onClick={() => void store.refreshQuota()}
              data-popout-hide="true"
            >
              <span
                class={`quota-dot ${quotaBusy ? 'is-busy' : quotaStale ? 'is-stale' : ''}`}
                aria-hidden="true"
              />
              {hasQuota ? (
                <span class="quota-rows">
                  <span class="quota-mini-row tabular" data-level={quota5hLevel}>
                    <span class="quota-mini-label">{t(locale, 'quota5hShort')}</span>
                    <span class="quota-mini-bar" aria-hidden="true">
                      <span
                        class={quotaFillClass(quota5hLevel)}
                        style={{ width: `${quota5hPct ?? 0}%` }}
                      />
                    </span>
                    <span class="quota-mini-pct">
                      {quota5hPct !== null ? `${quota5hPct}%` : '--%'}
                    </span>
                    <span class="quota-mini-reset">
                      {quota5hPct !== null
                        ? formatQuotaCountdownShort(quota5hReset, quota5hPct, locale)
                        : '--'}
                    </span>
                  </span>
                  <span class="quota-mini-row tabular" data-level={quotaWkLevel} data-popout-hide="true">
                    <span class="quota-mini-label">{t(locale, 'quotaWkShort')}</span>
                    <span class="quota-mini-bar" aria-hidden="true">
                      <span
                        class={quotaFillClass(quotaWkLevel)}
                        style={{ width: `${quotaWkPct ?? 0}%` }}
                      />
                    </span>
                    <span class="quota-mini-pct">
                      {quotaWkPct !== null ? `${quotaWkPct}%` : '--%'}
                    </span>
                    <span class="quota-mini-reset">
                      {quotaWkPct !== null
                        ? formatQuotaCountdownShort(quotaWkReset, quotaWkPct, locale)
                        : '--'}
                    </span>
                  </span>
                </span>
              ) : (
                <span class="quota-empty-label">{t(locale, 'quotaClickRefreshTip')}</span>
              )}
            </button>
          ))}

        <div class="topbar-controls-stack">
          <div class="topbar-pills">
            <button
              id="auto-follow-chip"
              type="button"
              class={`toggle-chip auto-follow-chip ${state.autoFollow ? 'is-on' : 'is-locked'} ${showAutoFollowChip ? '' : 'hidden'}`}
              aria-pressed={state.autoFollow}
              title={t(locale, state.autoFollow ? 'autoFollowOnTip' : 'autoFollowLockedTip')}
              onClick={() => void store.toggleAutoFollow()}
            >
              <span class="truncate">{autoFollowLabel}</span>
            </button>

            <div
              id="kv-keepalive-group"
              class={`keepalive-group ${keepaliveEnabled ? 'is-on' : ''}`}
            >
              <button
                id="kv-keepalive-toggle-btn"
                type="button"
                class="keepalive-pill-btn"
                title={t(locale, 'kvKeepaliveTip')}
                onClick={() =>
                  void store.setTtlKeepalive({
                    enabled: !keepaliveEnabled,
                    maxCount: Math.max(1, keepaliveMax || 3),
                  })
                }
              >
                <span class="keepalive-dot" aria-hidden="true" />
                <span class="tabular">
                  {t(locale, 'kvKeepaliveLabel')} ({keepaliveUsed}/{keepaliveMax})
                </span>
              </button>
              <button
                id="kv-keepalive-menu-btn"
                type="button"
                class="keepalive-action-btn"
                aria-expanded={state.keepaliveMenuOpen}
                title={t(locale, 'kvKeepaliveSettingsTip')}
                onClick={() => store.setKeepaliveMenuOpen(!state.keepaliveMenuOpen)}
              >
                {keepaliveIntervalShort ? `${keepaliveIntervalShort} ▾` : '▾'}
              </button>
              {state.keepaliveMenuOpen && (
                <div class="fold-menu" id="kv-keepalive-popover" ref={keepalivePopoverRef} role="menu">
                  <KeepaliveControls
                    key={keepaliveConvId || '__unbound__'}
                    locale={locale}
                    idPrefix="kv-keepalive"
                    countTitle={t(locale, 'kvKeepaliveMaxTip')}
                    countPresets={[1, 3, 5, 10]}
                    currentCount={keepaliveMax}
                    currentIntervalSec={keepaliveIntervalSec}
                    onApplyCount={(count) => {
                      store.setKeepaliveMenuOpen(false);
                      void store.setTtlKeepalive({
                        conversationId: keepaliveConvId,
                        enabled: true,
                        maxCount: count,
                      });
                    }}
                    onApplyInterval={(sec) => {
                      store.setKeepaliveMenuOpen(false);
                      void store.setTtlKeepalive({
                        conversationId: keepaliveConvId,
                        intervalSec: sec,
                      });
                    }}
                  />
                  <div class="theme-mode-row">
                    <button
                      type="button"
                      class="appearance-option"
                      onClick={() => {
                        store.setKeepaliveMenuOpen(false);
                        void store.setTtlKeepalive({
                          conversationId: keepaliveConvId,
                          resetCount: true,
                        });
                      }}
                    >
                      {t(locale, 'kvKeepaliveResetTip')}
                    </button>
                    <button
                      type="button"
                      class="appearance-option"
                      onClick={() => {
                        store.setKeepaliveMenuOpen(false);
                        void store.setTtlKeepalive({
                          conversationId: keepaliveConvId,
                          followGlobal: true,
                        });
                      }}
                    >
                      {t(locale, 'kvKeepaliveFollowBtn')}
                    </button>
                  </div>
                </div>
              )}
            </div>
          </div>

          <div class="header-actions">
            {state.isPopoutWindow ? (
              <button
                id="popout-pin-btn"
                type="button"
                class={`toggle-chip ${state.popoutPinned ? 'is-on' : ''}`}
                aria-pressed={state.popoutPinned}
                title={t(locale, state.popoutPinned ? 'popoutPinOnTip' : 'popoutPinOffTip')}
                onClick={() => void store.togglePopoutPin()}
              >
                {t(locale, state.popoutPinned ? 'popoutPinnedLabel' : 'popoutPinLabel')}
              </button>
            ) : (
              <button
                id="popout-window-btn"
                type="button"
                class={`popout-launch-btn ${state.popoutState === 'opening' ? 'is-busy' : ''}`}
                title={t(locale, 'popoutOpenTip')}
                onClick={() => void store.openPopoutWindow()}
                data-popout-hide="true"
              >
                <WindowPopoutIcon />
                <span>{popoutLabel}</span>
              </button>
            )}

            <a
              id="github-star-link"
              class="star-link-tag"
              href="https://github.com/zou172866/Antigravity-agy-dart"
              target="_blank"
              rel="noopener noreferrer"
              title={t(locale, 'starHeaderTip')}
              data-popout-hide="true"
            >
              <span class="star-link-glyph" aria-hidden="true">★</span>
              <span>{t(locale, 'starHeaderLabel')}</span>
            </a>

            <div class="seg-toggle" role="group" aria-label="Language">
              <button
                id="lang-zh-btn"
                type="button"
                class={`seg-btn ${locale === 'zh' ? 'is-active' : ''}`}
                aria-pressed={locale === 'zh'}
                onClick={() => void store.setLocale('zh')}
              >
                中文
              </button>
              <button
                id="lang-en-btn"
                type="button"
                class={`seg-btn ${locale === 'en' ? 'is-active' : ''}`}
                aria-pressed={locale === 'en'}
                onClick={() => void store.setLocale('en')}
              >
                EN
              </button>
            </div>

            <div class="fold-wrap" id="appearance-menu-fold">
              <button
                id="appearance-menu-btn"
                type="button"
                class={`btn btn-sm appearance-menu-btn is-${state.palette}`}
                data-palette={state.palette}
                data-theme-mode={state.themeMode}
                aria-expanded={state.appearanceMenuOpen}
                aria-label={t(locale, 'appearanceMenuLabel')}
                title={t(locale, 'appearanceMenuTip', {
                  palette: t(locale, PALETTE_LABEL_KEYS[state.palette]),
                  mode: t(locale, THEME_LABEL_KEYS[state.themeMode]),
                })}
                onClick={() => store.setAppearanceMenuOpen(!state.appearanceMenuOpen)}
              >
                <span class="appearance-btn-icons" aria-hidden="true">
                  <PaletteGlyph palette={state.palette} />
                  <ThemeModeIcon mode={state.themeMode} />
                </span>
                <CaretDownIcon />
              </button>

              {state.appearanceMenuOpen && (
                <div class="fold-menu" id="appearance-menu" role="dialog">
                  <div>
                    <div class="fold-section-title">{t(locale, 'appearancePaletteSection')}</div>
                    <div class="appearance-grid">
                      {PALETTE_ORDER.map((pal) => (
                        <button
                          key={pal}
                          id={`appearance-palette-${pal}`}
                          type="button"
                          class={`appearance-option ${state.palette === pal ? 'is-active' : ''}`}
                          aria-pressed={state.palette === pal}
                          onClick={() => void store.selectPalette(pal)}
                        >
                          <span class="appearance-swatch" aria-hidden="true">
                            <PaletteGlyph palette={pal} />
                          </span>
                          <span class="appearance-option-label">{t(locale, PALETTE_LABEL_KEYS[pal])}</span>
                          <span class="appearance-option-check" aria-hidden="true">{state.palette === pal ? '✓' : ''}</span>
                        </button>
                      ))}
                    </div>
                  </div>

                  <div>
                    <div class="fold-section-title">{t(locale, 'appearanceThemeSection')}</div>
                    <div class="theme-mode-row">
                      {THEME_MODES.map((mode) => (
                        <button
                          key={mode}
                          id={`appearance-theme-${mode}`}
                          type="button"
                          class={`appearance-option appearance-mode-btn ${state.themeMode === mode ? 'is-active' : ''}`}
                          aria-pressed={state.themeMode === mode}
                          onClick={() => void store.selectThemeMode(mode)}
                        >
                          <ThemeModeIcon mode={mode} />
                          <span>{t(locale, THEME_LABEL_KEYS[mode])}</span>
                        </button>
                      ))}
                    </div>
                  </div>
                </div>
              )}
            </div>
          </div>
        </div>
      </div>

      {showBanner && (
        <div
          id="version-update-banner"
          class={`version-update-banner ${verError || state.versionUpdateError ? 'is-error' : ''}`}
          role="status"
        >
          <span>
            {state.versionUpdateError
              ? t(locale, 'errorPrefix', { msg: state.versionUpdateError })
              : state.versionInstalledMessage
                ? state.versionInstalledMessage
                : verError
                  ? t(locale, 'errorPrefix', { msg: verError })
                  : verInfo && verInfo.ok && 'currentVersion' in verInfo && 'latestVersion' in verInfo && updateAvailable
                    ? t(locale, 'versionAvailable', {
                        current: verInfo.currentVersion ?? state.version,
                        latest: verInfo.latestVersion ?? '',
                      })
                    : t(locale, 'versionUpToDate', {
                        version: (
                          (verInfo && verInfo.ok && 'currentVersion' in verInfo && verInfo.currentVersion) ||
                          state.version
                        ).replace(/^v/i, ''),
                      })}
          </span>
          <div class="card-actions">
            {updateAvailable && !state.versionInstalledMessage && (
              <button
                id="version-update"
                type="button"
                class="btn btn-sm btn-primary"
                disabled={state.versionInstalling}
                onClick={() => void store.installUpdate()}
              >
                {t(locale, state.versionInstalling ? 'versionUpdatingBtn' : 'versionUpdateBtn')}
              </button>
            )}
            {verInfo && verInfo.ok && 'releaseUrl' in verInfo && safeReleaseUrl(verInfo.releaseUrl) && (
              <a
                class="btn btn-sm"
                href={safeReleaseUrl(verInfo.releaseUrl)!}
                target="_blank"
                rel="noopener noreferrer"
              >
                {t(locale, 'versionReleaseBtn')}
              </a>
            )}
            <button
              type="button"
              class="btn btn-sm btn-ghost"
              onClick={() => store.dismissVersionBanner()}
            >
              {t(locale, 'versionDismissBtn')}
            </button>
          </div>
        </div>
      )}

      <div
        id="scope-switcher-row"
        class={`scope-switcher-row ${showTelemetryStrip ? '' : 'hidden'}`}
        data-popout-hide="true"
      >
        <div class="scope-label-group hidden">
          <span class="scope-label">{t(locale, 'showingStatsFor')}</span>
          <div class="seg-toggle" role="group" aria-label={t(locale, 'showingStatsFor')}>
            {(
              [
                ['conversation', 'scopeConv', 'scopeConvTip'],
                ['app', 'scopeApp', 'scopeAppTip'],
                ['lifetime', 'scopeLifetime', 'scopeLifetimeTip'],
              ] as ReadonlyArray<[SearchScope, I18nKey, I18nKey]>
            ).map(([sc, labelKey, tipKey]) => (
              <button
                key={sc}
                id={`scope-${sc}-btn`}
                type="button"
                class={`seg-btn ${state.scope === sc ? 'is-active' : ''}`}
                aria-pressed={state.scope === sc}
                title={t(locale, tipKey)}
                onClick={() => void store.setScope(sc)}
              >
                {t(locale, labelKey)}
              </button>
            ))}
          </div>
        </div>

        <div class="freshness-bar">
          <span
            class={`freshness-dot ${
              state.disconnected ? 'is-disconnected' : state.refreshing ? 'is-busy' : ''
            }`}
            aria-hidden="true"
          />
          <span id="last-updated-text" class="tabular">
            {freshnessText}
          </span>
          {!state.disconnected && state.lastError && (
            <span id="refresh-error-text" class="refresh-error-text" role="status" title={state.lastError}>
              {state.lastError}
            </span>
          )}
          <button
            id="refresh-now-btn"
            type="button"
            class="btn btn-sm btn-ghost"
            disabled={state.refreshing}
            onClick={() => void store.refreshAll(true)}
          >
            <RefreshIcon />
            <span>{t(locale, state.refreshing ? 'refreshingBtn' : 'refreshBtn')}</span>
          </button>
        </div>
      </div>
    </header>
  );
}
