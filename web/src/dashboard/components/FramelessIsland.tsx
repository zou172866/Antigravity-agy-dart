import type { JSX } from 'preact';
import type { CacheDiagResponse, IslandSnapshotResponse } from '../../generated/api-contract';
import { t } from '../../shared/i18n';
import { fmtSec } from '../format';
import type { DashboardState, DashboardStore } from '../store';

interface FramelessIslandProps {
  state: DashboardState;
  store: DashboardStore;
}

export function parseStrictNum(v: unknown): number {
  if (v === null || v === undefined || typeof v === 'boolean') return NaN;
  if (typeof v === 'string' && v.trim() === '') return NaN;
  const n = Number(v);
  return Number.isFinite(n) ? n : NaN;
}

export interface IslandCapsuleMetrics {
  hasPct: boolean;
  clampedPct: number;
  displayPct: number;
  level: 'ok' | 'warn' | 'critical';
  busy: boolean;
  ttlLabel: string;
}

export function computeIslandCapsuleMetrics(
  island: IslandSnapshotResponse | null,
  cacheDiag: CacheDiagResponse | null,
  locale: DashboardState['locale']
): IslandCapsuleMetrics {
  const hasUsage = Boolean(island?.hasUsage);
  const explicitPct = parseStrictNum(island?.contextPct);
  const curTok = parseStrictNum(island?.contextTokens);
  const rawWinTok = parseStrictNum(island?.windowTokens);
  const diagWinTok = parseStrictNum(cacheDiag?.modelProfile?.windowTokens);
  const winTok =
    Number.isFinite(rawWinTok) && rawWinTok > 0
      ? rawWinTok
      : Number.isFinite(diagWinTok) && diagWinTok > 0
        ? diagWinTok
        : 200_000;
  const derivedPct =
    Number.isFinite(curTok) && curTok >= 0 && winTok > 0 ? (curTok / winTok) * 100 : NaN;
  const rawPct = Number.isFinite(explicitPct) ? explicitPct : derivedPct;
  const hasPct = Boolean(hasUsage && Number.isFinite(rawPct));
  const clampedPct = hasPct ? Math.max(0, Math.min(100, rawPct)) : 0;
  const displayPct = Math.round(clampedPct);

  const wm = (island?.watermark ?? 'ok').toLowerCase();
  const level: 'ok' | 'warn' | 'critical' =
    wm === 'critical' || clampedPct >= 85
      ? 'critical'
      : wm === 'warn' || wm === 'high' || clampedPct >= 65
        ? 'warn'
        : 'ok';

  const busy = Boolean(island?.isBusy);
  const ttlActive = hasUsage && (!Number.isFinite(curTok) || curTok >= 4000);
  const rawTtl = ttlActive ? parseStrictNum(island?.ttlRemainingSec) : NaN;
  const ttlLabel = busy
    ? t(locale, 'islandCapsuleBusy')
    : Number.isFinite(rawTtl) && rawTtl === 0
      ? t(locale, 'islandCapsuleExpired')
      : Number.isFinite(rawTtl) && rawTtl > 0
        ? fmtSec(rawTtl)
        : t(locale, 'islandCapsuleReady');

  return { hasPct, clampedPct, displayPct, level, busy, ttlLabel };
}

export function FramelessIsland({ state, store }: FramelessIslandProps): JSX.Element | null {
  if (!state.isFramelessIsland) {
    return null;
  }

  const { locale } = state;
  const island = state.island;
  const { hasPct, clampedPct, displayPct, level, busy, ttlLabel } = computeIslandCapsuleMetrics(
    island,
    state.cacheDiag,
    locale
  );
  const title = island?.activeConversationTitle?.trim() || 'agy-dart';

  return (
    <>
      <div
        id="island-capsule-bar"
        class="island-capsule-bar"
        role="button"
        tabIndex={0}
        title={t(locale, 'islandCapsuleTip')}
        aria-label="Dynamic Island capsule"
        onClick={() => store.handleFramelessCapsuleClick()}
        onMouseDown={(ev) => {
          if (ev.button === 0 && (ev.target as HTMLElement | null)?.id === 'island-capsule-dot') {
            store.handleFramelessDragMouseDown(ev.detail);
          }
        }}
        onKeyDown={(ev) => {
          if (ev.key === 'Enter' || ev.key === ' ') {
            ev.preventDefault();
            store.expandFramelessIsland({ lock: true });
          }
        }}
      >
        <span
          id="island-capsule-dot"
          class={`island-capsule-dot ${busy ? 'is-busy' : ''}`}
          data-level={level}
          aria-hidden="true"
        />
        <span id="island-capsule-pct" class="island-capsule-pct mono">
          {hasPct ? `${displayPct}%` : '--%'}
        </span>
        <span class="island-capsule-track" aria-hidden="true">
          <span
            id="island-capsule-fill"
            class="island-capsule-fill"
            data-level={level}
            style={{ width: `${clampedPct.toFixed(1)}%` }}
          />
        </span>
        <span id="island-capsule-ttl" class="island-capsule-ttl mono">
          {ttlLabel}
        </span>
      </div>

      <div id="island-frameless-strip" class="island-frameless-strip">
        <div
          id="island-frameless-drag"
          class="island-frameless-drag"
          title={t(locale, 'islandDragTip')}
          onMouseDown={(ev) => {
            if (ev.button === 0) store.handleFramelessDragMouseDown(ev.detail);
          }}
          onDblClick={() => store.toggleFramelessLock()}
        >
          <span
            id="island-strip-dot"
            class={`island-capsule-dot ${busy ? 'is-busy' : ''}`}
            data-level={level}
            aria-hidden="true"
          />
          <span id="island-frameless-title" class="island-frameless-title" title={title}>
            {title}
          </span>
        </div>

        <div class="island-frameless-actions">
          <button
            id="island-collapse-btn"
            type="button"
            class="island-micro-btn"
            title={t(locale, 'islandCollapseTip')}
            aria-label={t(locale, 'islandCollapseTip')}
            onClick={() =>
              store.collapseFramelessIsland({ force: true, suppressHoverUntilExit: true })
            }
          >
            <svg fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2.2" aria-hidden="true">
              <path stroke-linecap="round" stroke-linejoin="round" d="M18 15l-6-6-6 6" />
            </svg>
          </button>

          <button
            id="island-lock-btn"
            type="button"
            class="island-micro-btn"
            data-active={state.islandLocked ? '1' : '0'}
            aria-pressed={state.islandLocked}
            title={t(locale, state.islandLocked ? 'islandLockOnTip' : 'islandLockOffTip')}
            aria-label={t(locale, state.islandLocked ? 'islandLockOnTip' : 'islandLockOffTip')}
            onClick={() => store.toggleFramelessLock()}
          >
            <svg fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true">
              <rect x="5" y="11" width="14" height="9" rx="2" />
              <path stroke-linecap="round" d="M8 11V7a4 4 0 118 0v4" />
            </svg>
          </button>

          <button
            id="island-pin-btn"
            type="button"
            class="island-micro-btn"
            data-active={state.popoutPinned ? '1' : '0'}
            aria-pressed={state.popoutPinned}
            title={t(locale, state.popoutPinned ? 'popoutPinOnTip' : 'popoutPinOffTip')}
            aria-label={t(locale, state.popoutPinned ? 'popoutPinOnTip' : 'popoutPinOffTip')}
            onClick={() => void store.togglePopoutPin()}
          >
            <svg fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true">
              <path stroke-linecap="round" stroke-linejoin="round" d="M12 17v5m-5-5h10l-1.5-4.5V6a1 1 0 00-1-1h-5a1 1 0 00-1 1v6.5L7 17z" />
            </svg>
          </button>

          <button
            id="island-hostonly-btn"
            type="button"
            class="island-micro-btn"
            data-active={state.islandHostOnly ? '1' : '0'}
            aria-pressed={state.islandHostOnly}
            title={t(locale, state.islandHostOnly ? 'islandHostOnlyOnTip' : 'islandHostOnlyOffTip')}
            aria-label={t(locale, state.islandHostOnly ? 'islandHostOnlyOnTip' : 'islandHostOnlyOffTip')}
            onClick={() => void store.toggleFramelessHostOnly()}
          >
            <svg fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true">
              <rect x="3" y="4" width="18" height="14" rx="2" />
              <path stroke-linecap="round" d="M8 20h8" />
            </svg>
          </button>

          <button
            id="island-quota-btn"
            type="button"
            class="island-micro-btn"
            data-active={state.popoutShowQuota ? '1' : '0'}
            aria-pressed={state.popoutShowQuota}
            title={t(locale, state.popoutShowQuota ? 'islandQuotaOnTip' : 'islandQuotaOffTip')}
            aria-label={t(locale, state.popoutShowQuota ? 'islandQuotaOnTip' : 'islandQuotaOffTip')}
            onClick={() => void store.toggleFramelessShowQuota()}
          >
            <svg fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true">
              <path stroke-linecap="round" stroke-linejoin="round" d="M4 18V10m6 8V6m6 12v-5m4 5v-8" />
            </svg>
          </button>

          <button
            id="island-autolaunch-btn"
            type="button"
            class="island-micro-btn"
            data-active={state.islandAutoLaunch ? '1' : '0'}
            aria-pressed={state.islandAutoLaunch}
            title={t(locale, state.islandAutoLaunch ? 'islandAutoLaunchOnTip' : 'islandAutoLaunchOffTip')}
            aria-label={t(locale, state.islandAutoLaunch ? 'islandAutoLaunchOnTip' : 'islandAutoLaunchOffTip')}
            onClick={() => void store.toggleFramelessAutoLaunch()}
          >
            <svg fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true">
              <path stroke-linecap="round" stroke-linejoin="round" d="M13 3L4 14h7l-1 7 9-11h-7l1-7z" />
            </svg>
          </button>

          <button
            id="island-close-btn"
            type="button"
            class="island-micro-btn is-close"
            title={t(locale, 'islandCloseTip')}
            aria-label={t(locale, 'islandCloseTip')}
            onClick={() => store.closeFramelessIsland()}
          >
            <svg fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2.2" aria-hidden="true">
              <path stroke-linecap="round" d="M6 6l12 12M18 6L6 18" />
            </svg>
          </button>
        </div>
      </div>
    </>
  );
}
