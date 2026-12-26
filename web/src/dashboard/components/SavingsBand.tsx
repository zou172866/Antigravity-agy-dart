import type { JSX } from 'preact';
import { t } from '../../shared/i18n';
import { formatBytes, formatTokensCompact } from '../format';
import type { DashboardState } from '../store';

interface SavingsBandProps {
  state: DashboardState;
}

export function SavingsBand({ state }: SavingsBandProps): JSX.Element {
  const { locale } = state;
  const stats = state.stats?.stats;

  const rawBytes = stats?.totalRawBytes ?? 0;
  const retBytes = stats?.totalReturnedBytes ?? 0;
  const keptBytes = stats?.keptOutBytes ?? Math.max(0, rawBytes - retBytes);
  const savingsPct = Math.max(0, Math.min(100, Math.round(stats?.savingsPercent ?? 0)));
  const retPct = rawBytes > 0 ? Math.max(0, 100 - savingsPct) : 0;
  const tokensSaved = stats?.tokensKeptOut ?? 0;
  const chunks = stats?.chunksCount ?? 0;
  const sources = stats?.sourcesCount ?? 0;
  const netRoi = state.stats?.netRoi;
  const showNetRoi = Boolean(netRoi && netRoi.trackedSessions > 0);
  const netCurrentMode = netRoi?.currentToolLoading || 'fast-eager';
  const netRecMode = netRoi?.recommendedToolLoading || netCurrentMode;
  const netSingleTurn = netRoi?.netTokensSingleTurn ?? 0;
  const showLazyRec = Boolean(
    netRoi &&
      netRoi.recommendedToolLoading === 'lazy' &&
      netCurrentMode !== 'lazy' &&
      netRoi.recommendation
  );

  return (
    <section
      id="savings-breakdown-card"
      data-band="savings"
      class="card"
      aria-labelledby="savings-heading"
      data-popout-hide="true"
    >
      <div class="card-head">
        <div class="card-title-group">
          <h2 id="savings-heading" class="card-title">
            {t(locale, 'navSavings')}
          </h2>
          <span id="savings-pct-badge" class="badge is-ok tabular">
            {t(locale, 'pctSaved', { rate: `${savingsPct}%` })}
          </span>
        </div>
      </div>

      <div class="savings-progress-wrap" title={t(locale, 'savingsBarTip')}>
        <div class="savings-progress-labels">
          <span>
            {t(locale, 'contextSaved')}: <strong>{formatBytes(keptBytes)}</strong>
          </span>
          <span>
            {t(locale, 'returnedTip')}: <strong>{formatBytes(retBytes)}</strong>
          </span>
        </div>

        <div class="savings-dual-track">
          <div
            id="savings-kept-bar"
            class="savings-saved-fill"
            style={{ width: `${savingsPct}%` }}
            title={`${t(locale, 'keptOutTip')}: ${formatBytes(keptBytes)}`}
          />
          <div
            id="savings-used-bar"
            class="savings-used-fill"
            style={{ width: `${retPct}%` }}
            title={`${t(locale, 'returnedTip')}: ${formatBytes(retBytes)}`}
          />
        </div>
      </div>

      <div class="metrics-grid">
        <div class="metric-tile" title={t(locale, 'metricReductionTip')}>
          <span class="metric-tile-title">{t(locale, 'metricReductionTitle')}</span>
          <span id="metric-reduction-rate" class="metric-tile-val tabular">
            {savingsPct}%
          </span>
          <span class="metric-tile-desc">{t(locale, 'metricReductionDesc')}</span>
        </div>

        <div class="metric-tile" title={t(locale, 'metricTokensTip')}>
          <span class="metric-tile-title">{t(locale, 'metricTokensTitle')}</span>
          <span id="metric-tokens-saved" class="metric-tile-val tabular">
            ~{formatTokensCompact(tokensSaved)}
          </span>
          <span class="metric-tile-desc">
            {t(locale, 'metricTokensDescPrefix')} {formatBytes(keptBytes)}
          </span>
        </div>

        <div class="metric-tile" title={t(locale, 'metricFilteredTip')}>
          <span class="metric-tile-title">{t(locale, 'metricFilteredTitle')}</span>
          <span id="metric-data-filtered" class="metric-tile-val tabular">
            {formatBytes(rawBytes)} → {formatBytes(retBytes)}
          </span>
          <span class="metric-tile-desc">{t(locale, 'metricFilteredDesc')}</span>
        </div>

        <div class="metric-tile" title={t(locale, 'metricChunksTip')}>
          <span class="metric-tile-title">{t(locale, 'metricChunksTitle')}</span>
          <span id="metric-search-chunks" class="metric-tile-val tabular">
            {chunks}
          </span>
          <span class="metric-tile-desc">
            {sources === 1
              ? t(locale, 'inSourcesOne')
              : t(locale, 'inSourcesMany', { n: sources })}
          </span>
        </div>
      </div>

      {showNetRoi && netRoi ? (
        <div id="net-roi-section" class="savings-progress-wrap">
          <div class="card-head">
            <div class="card-title-group">
              <span class="metric-tile-title">{t(locale, 'netRoiTitle')}</span>
              <span
                id="net-roi-mode-badge"
                class={`badge tabular ${netCurrentMode === 'lazy' ? 'is-ok' : 'is-accent'}`}
              >
                {netCurrentMode}
              </span>
            </div>
          </div>

          <div class="metrics-grid">
            <div class="metric-tile">
              <span class="metric-tile-title">{t(locale, 'netRoiZeroTriggerTitle')}</span>
              <span id="net-roi-zero-trigger" class="metric-tile-val tabular">
                {netRoi.zeroTriggerPct}%
              </span>
              <span class="metric-tile-desc">
                {t(locale, 'netRoiZeroTriggerDesc', {
                  zero: netRoi.zeroTriggerSessions,
                  tracked: netRoi.trackedSessions,
                })}
              </span>
            </div>

            <div class="metric-tile">
              <span class="metric-tile-title">{t(locale, 'netRoiStandingTaxTitle')}</span>
              <span id="net-roi-standing-tax" class="metric-tile-val tabular">
                {formatTokensCompact(netRoi.totalStandingTaxTokens)}
              </span>
              <span class="metric-tile-desc">
                {t(locale, 'netRoiStandingTaxDesc', {
                  rate: netRoi.standingTaxTokensPerSession,
                })}
              </span>
            </div>

            <div class="metric-tile">
              <span class="metric-tile-title">{t(locale, 'netRoiHonestSavedTitle')}</span>
              <span id="net-roi-honest-saved" class="metric-tile-val tabular">
                {formatTokensCompact(netRoi.honestTokensSaved)}
              </span>
              <span class="metric-tile-desc">
                {t(locale, 'netRoiHonestSavedDesc', {
                  active: netRoi.activeSessions,
                })}
              </span>
            </div>

            <div class="metric-tile">
              <span class="metric-tile-title">{t(locale, 'netRoiSingleTurnTitle')}</span>
              <span id="net-roi-single-turn" class="metric-tile-val tabular">
                {`${netSingleTurn >= 0 ? '+' : '-'}${formatTokensCompact(Math.abs(netSingleTurn))}`}
              </span>
              <span class="metric-tile-desc">
                {t(locale, 'netRoiSingleTurnDesc', { rec: netRecMode })}
              </span>
            </div>
          </div>

          {showLazyRec ? (
            <div id="net-roi-recommendation" class="version-update-banner" role="status">
              {netRoi.recommendation}
            </div>
          ) : null}
        </div>
      ) : null}
    </section>
  );
}
