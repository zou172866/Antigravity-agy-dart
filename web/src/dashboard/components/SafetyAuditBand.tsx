import type { JSX } from 'preact';
import { t } from '../../shared/i18n';
import { formatBytes } from '../format';
import type { DashboardState, DashboardStore } from '../store';
import { RefreshIcon } from './Icons';

interface SafetyAuditBandProps {
  state: DashboardState;
  store: DashboardStore;
}

const PRECHECK_RATE_LIMIT = 4400;

export function SafetyAuditBand({ state, store }: SafetyAuditBandProps): JSX.Element {
  const { locale } = state;
  const audit = state.safety?.audit;
  const status = audit?.status ?? state.safety?.status ?? 'not_detected';

  const pre = audit?.precheckCalls ?? 0;
  const heavy = audit?.heavyCalls ?? 0;
  const heavyAvgK = heavy > 0 ? Math.round((audit?.heavyCharsTotal ?? 0) / heavy / 1000) : 0;
  const c429 = audit?.rateLimit429Count ?? 0;
  const esc = audit?.fallbackEscalationCount ?? 0;
  const stage1 = audit?.stage1Total ?? 0;
  const lines = audit?.recognizedLines ?? 0;
  const bytes = audit?.bytesScanned ?? 0;
  const prePct = Math.min(100, Math.round((pre / PRECHECK_RATE_LIMIT) * 100));

  let badgeClass = 'badge';
  let badgeText = t(locale, 'safetyBadgeNotDetected');
  let inlineText = t(locale, 'safetyInlineNotDetected');

  if (status === 'disabled') {
    badgeText = t(locale, 'safetyBadgeDisabled');
    inlineText = t(locale, 'safetyInlineDisabled');
  } else if (status === 'no_safety_events' || status === 'no_events') {
    badgeClass = 'badge is-ok';
    badgeText = t(locale, 'safetyBadgeNoEvents');
    inlineText = t(locale, 'safetyInlineNoEvents', { bytes: formatBytes(bytes) });
  } else if (status === 'ok') {
    badgeClass = 'badge is-ok';
    badgeText = t(locale, 'safetyBadgeOk');
    inlineText = t(locale, 'safetyInlineOk', {
      pre,
      lim: PRECHECK_RATE_LIMIT,
      heavy,
    });
  } else if (status === 'warn' || status === 'near_limit') {
    badgeClass = 'badge is-warn';
    badgeText = t(locale, 'safetyBadgeWarn');
    inlineText = t(locale, 'safetyInlineWarn', {
      pre,
      lim: PRECHECK_RATE_LIMIT,
      pct: prePct,
    });
  } else if (status === 'heavy_burst' || status === 'burst') {
    badgeClass = 'badge is-warn';
    badgeText = t(locale, 'safetyBadgeBurst');
    inlineText = t(locale, 'safetyInlineBurst', { heavy });
  } else if (status === '429_avalanche' || status === 'avalanche') {
    badgeClass = 'badge is-danger';
    badgeText = t(locale, 'safetyBadgeAvalanche');
    inlineText = t(locale, 'safetyInlineAvalanche', {
      c429: c429 + esc,
      heavy,
    });
  }

  return (
    <section
      id="safety-audit-card"
      data-band="safety"
      class="card"
      aria-label={t(locale, 'safetyCardRegionLabel')}
      data-popout-hide="true"
    >
      <div class="safety-summary-strip">
        <div class="card-title-group">
          <h2 class="card-title">{t(locale, 'safetyCardTitle')}</h2>
          <span id="safety-status-badge" class={badgeClass}>
            {badgeText}
          </span>
          <span id="safety-inline-msg" class="safety-inline-msg">
            {inlineText}
          </span>
        </div>

        <div class="card-actions">
          <button
            id="safety-refresh-btn"
            type="button"
            class="btn btn-sm"
            disabled={state.safetyRefreshing}
            title={t(locale, 'safetyRefreshTip')}
            onClick={() => void store.refreshSafetyAudit()}
          >
            <RefreshIcon />
          </button>
          <button
            id="safety-details-toggle-btn"
            type="button"
            class="btn btn-sm"
            aria-expanded={state.safetyDetailsOpen}
            onClick={() => store.toggleSafetyDetails()}
          >
            {t(locale, state.safetyDetailsOpen ? 'safetyHideBtn' : 'safetyDetailsBtn')}
          </button>
        </div>
      </div>

      <div
        id="safety-details-body"
        class={`safety-details ${state.safetyDetailsOpen ? '' : 'hidden'}`}
      >
        <div class="safety-kpi-grid">
          <div class="safety-kpi-card" title={t(locale, 'safetyKpiPrecheckTip')}>
            <span class="kv-kpi-label">{t(locale, 'safetyKpiPrecheck')}</span>
            <span id="safety-kpi-precheck" class="kv-kpi-value tabular">
              {pre}
            </span>
            <span class="kv-kpi-sub tabular">
              {t(locale, prePct >= 75 ? 'safetyPreSubWarn' : 'safetyPreSubOk', {
                pct: prePct,
              })}
            </span>
          </div>

          <div class="safety-kpi-card" title={t(locale, 'safetyKpiHeavyTip')}>
            <span class="kv-kpi-label">{t(locale, 'safetyKpiHeavy')}</span>
            <span id="safety-kpi-heavy" class="kv-kpi-value tabular">
              {t(locale, 'safetyHeavyCountFmt', { count: heavy })}
            </span>
            <span class="kv-kpi-sub tabular">
              {t(locale, 'safetyAvgCharsFmt', { avgK: heavyAvgK })}
            </span>
          </div>

          <div class="safety-kpi-card" title={t(locale, 'safetyKpiHiddenTip')}>
            <span class="kv-kpi-label">{t(locale, 'safetyKpiHidden')}</span>
            <span id="safety-kpi-hidden" class="kv-kpi-value tabular">
              {stage1}
            </span>
            <span class="kv-kpi-sub tabular">
              {t(locale, 'safetyReqsFmt', { lines })}
            </span>
          </div>

          <div class="safety-kpi-card" title={t(locale, 'safetyKpi429Tip')}>
            <span class="kv-kpi-label">{t(locale, 'safetyKpi429')}</span>
            <span id="safety-kpi-429" class="kv-kpi-value tabular">
              {c429}
            </span>
            <span class="kv-kpi-sub tabular">
              {t(locale, 'safety429SubFmt', { esc })}
            </span>
          </div>
        </div>

        {audit?.truncatedRestart && (
          <div class="safety-advice">{t(locale, 'safetyRestartNote')}</div>
        )}

        <div class="card-actions">
          <button
            id="safety-handoff-btn"
            type="button"
            class="btn btn-sm btn-primary"
            title={t(locale, 'safetyHandoffTip')}
            onClick={() => void store.toggleHandoffDrawer()}
          >
            {t(locale, 'safetyHandoffBtn')}
          </button>

          <button
            id="safety-copy-btn"
            type="button"
            class="btn btn-sm"
            title={t(locale, 'safetyCopyReportTip')}
            onClick={() => void store.copySafetyRedactedEvidence()}
          >
            {state.safetyCopyStatus === 'copied'
              ? t(locale, 'safetyCopied')
              : state.safetyCopyStatus === 'error'
                ? t(locale, 'safetyCopyFailed')
                : t(locale, 'safetyCopyReportBtn')}
          </button>

          <button
            id="safety-burn-alert-btn"
            type="button"
            class={`toggle-chip ${state.safetyBurnAlertEnabled ? 'is-on' : ''}`}
            aria-pressed={state.safetyBurnAlertEnabled}
            title={t(locale, 'safetyNotifyTip')}
            onClick={() => void store.toggleSafetyBurnAlert()}
          >
            {t(locale, state.safetyBurnAlertEnabled ? 'safetyNotifyOn' : 'safetyNotifyOff')}
          </button>
        </div>
      </div>
    </section>
  );
}
