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
    </section>
  );
}
