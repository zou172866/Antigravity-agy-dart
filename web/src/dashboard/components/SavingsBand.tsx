import type { JSX } from 'preact';
import type { SearchScope } from '../../generated/api-contract';
import { t, type I18nKey } from '../../shared/i18n';
import { formatBytes, formatTokensCompact, resolveSavingsPct } from '../format';
import type { DashboardState, DashboardStore } from '../store';

interface SavingsBandProps {
  state: DashboardState;
  store: DashboardStore;
}

function formatSignedBytes(bytes: number): string {
  const n = Number(bytes || 0);
  if (!Number.isFinite(n) || n === 0) return '0 B';
  return `${n > 0 ? '+' : '-'}${formatBytes(Math.abs(n))}`;
}

function formatSignedTokens(tokens: number): string {
  const n = Number(tokens || 0);
  if (!Number.isFinite(n) || n === 0) return '0';
  return `${n > 0 ? '+' : '-'}${formatTokensCompact(Math.abs(n))}`;
}

function formatSignedPct(pct: number): string {
  const n = Number(pct || 0);
  if (!Number.isFinite(n)) return '0.0';
  const abs = Math.abs(n).toFixed(1);
  if (n < 0) return `-${abs}`;
  return abs;
}

function formatRecallPct(pct: number): string {
  const n = Number(pct || 0);
  if (!Number.isFinite(n) || n <= 0) return '0.0';
  return Math.min(100, n).toFixed(1);
}

export function SavingsBand({ state, store }: SavingsBandProps): JSX.Element {
  const { locale } = state;
  const stats = state.stats?.stats;

  const rawBytes = stats?.totalRawBytes ?? 0;
  const retBytes = stats?.totalReturnedBytes ?? 0;
  const keptBytes = stats?.keptOutBytes ?? Math.max(0, rawBytes - retBytes);
  const savingsPct = resolveSavingsPct(stats);
  const retPct = savingsPct === null ? 0 : 100 - savingsPct;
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
  const cliReport = state.cliStats?.report ?? null;
  const isRuleTab = state.cliStatsTab === 'rule';
  const cliRows = cliReport
    ? isRuleTab
      ? cliReport.byRule.map((row) => ({
          key: row.rule,
          calls: row.calls,
          netSavedBytes: row.netSavedBytes,
          savingsPercent: row.savingsPercent,
          indexedSources: row.indexedSources,
          recalledSources: row.recalledSources,
          recallRatePercent: row.recallRatePercent,
          recallCalls: row.recallCalls,
          recallOutputBytes: row.recallOutputBytes,
          tabularKey: false,
        }))
      : cliReport.byDay.map((row) => ({
          key: row.day,
          calls: row.calls,
          netSavedBytes: row.netSavedBytes,
          savingsPercent: row.savingsPercent,
          indexedSources: 0,
          recalledSources: 0,
          recallRatePercent: 0,
          recallCalls: 0,
          recallOutputBytes: 0,
          tabularKey: true,
        }))
    : [];

  const statsLoaded = Boolean(state.stats?.ok);
  const showScopeBar = statsLoaded && (state.scope !== 'conversation' || savingsPct === null);
  const scopeButtons: ReadonlyArray<[SearchScope, I18nKey, I18nKey]> =
    state.scope === 'conversation' && savingsPct === null
      ? [
          ['app', 'scopeApp', 'scopeAppTip'],
          ['lifetime', 'scopeLifetime', 'scopeLifetimeTip'],
        ]
      : [
          ['conversation', 'scopeConv', 'scopeConvTip'],
          ['app', 'scopeApp', 'scopeAppTip'],
          ['lifetime', 'scopeLifetime', 'scopeLifetimeTip'],
        ];

  return (
    <section
      id="savings-breakdown-card"
      data-band="savings"
      class="card"
      aria-labelledby="savings-heading"
      data-popout-hide="true"
    >
      <div class="savings-progress-wrap" title={t(locale, 'savingsBarTip')}>
        <div class="savings-progress-head">
          <h2 id="savings-heading" class="card-title">
            {t(locale, 'contextSaved')}
          </h2>
          <span id="savings-pct-badge" class="savings-progress-val tabular">
            {savingsPct === null ? t(locale, 'savingsNoData') : t(locale, 'pctSaved', { rate: `${savingsPct}%` })}
          </span>
        </div>

        <div class="savings-dual-track">
          <div
            id="savings-kept-bar"
            class="savings-saved-fill"
            style={{ width: `${savingsPct ?? 0}%` }}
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

      {showScopeBar && (
        <div id="savings-scope-hint" class="scope-label-group" style={{ marginTop: '8px', justifyContent: 'space-between', flexWrap: 'wrap', gap: '6px' }}>
          <span class="scope-label">
            {state.scope === 'conversation' && savingsPct === null
              ? t(locale, 'savingsEmptySwitchHint')
              : t(locale, 'showingStatsFor')}
          </span>
          <div class="seg-toggle" role="group" aria-label={t(locale, 'showingStatsFor')}>
            {scopeButtons.map(([sc, labelKey, tipKey]) => (
              <button
                key={sc}
                id={`savings-scope-${sc}-btn`}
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
      )}

      <div class="metrics-grid">
        <div class="metric-tile" title={t(locale, 'metricReductionTip')}>
          <span class="metric-tile-title">{t(locale, 'metricReductionTitle')}</span>
          <span id="metric-reduction-rate" class="metric-tile-val val-ok tabular">
            {savingsPct === null ? '--' : `${savingsPct}%`}
          </span>
          <span class="metric-tile-desc">{t(locale, 'metricReductionDesc')}</span>
        </div>

        <div class="metric-tile" title={t(locale, 'metricTokensTip')}>
          <span class="metric-tile-title">{t(locale, 'metricTokensTitle')}</span>
          <span id="metric-tokens-saved" class="metric-tile-val tabular">
            {savingsPct === null ? '--' : `~${formatTokensCompact(tokensSaved)}`}
          </span>
          <span class="metric-tile-desc">
            {savingsPct !== null && `${t(locale, 'metricTokensDescPrefix')} ${formatBytes(keptBytes)}`}
          </span>
        </div>

        <div class="metric-tile" title={t(locale, 'metricFilteredTip')}>
          <span class="metric-tile-title">{t(locale, 'metricFilteredTitle')}</span>
          <span id="metric-data-filtered" class="metric-tile-val tabular">
            {rawBytes || retBytes ? `${rawBytes ? formatBytes(rawBytes) : '--'} → ${formatBytes(retBytes)}` : '--'}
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

      <div id="cli-stats-section" class="cli-stats-section">
        <div class="cli-stats-head">
          <button
            id="cli-stats-toggle"
            type="button"
            class="btn btn-ghost btn-sm cli-stats-toggle-btn"
            aria-expanded={state.cliStatsOpen}
            aria-controls="cli-stats-body"
            onClick={() => void store.toggleCliStats()}
          >
            <span class="metric-tile-title">{t(locale, 'cliStatsTitle')}</span>
            <span class="cli-stats-toggle-label">
              {state.cliStatsOpen ? t(locale, 'cliStatsCollapse') : t(locale, 'cliStatsExpand')}
            </span>
          </button>

          {state.cliStatsOpen ? (
            <div class="cli-stats-controls">
              <div class="seg-toggle" role="tablist" aria-label={t(locale, 'cliStatsTitle')}>
                <button
                  id="cli-stats-tab-rule"
                  type="button"
                  role="tab"
                  aria-selected={state.cliStatsTab === 'rule'}
                  class={`seg-btn ${state.cliStatsTab === 'rule' ? 'is-active' : ''}`}
                  onClick={() => store.setCliStatsTab('rule')}
                >
                  {t(locale, 'cliStatsTabRule')}
                </button>
                <button
                  id="cli-stats-tab-day"
                  type="button"
                  role="tab"
                  aria-selected={state.cliStatsTab === 'day'}
                  class={`seg-btn ${state.cliStatsTab === 'day' ? 'is-active' : ''}`}
                  onClick={() => store.setCliStatsTab('day')}
                >
                  {t(locale, 'cliStatsTabDay')}
                </button>
              </div>
              <button
                id="cli-stats-refresh"
                type="button"
                class="btn btn-sm"
                disabled={state.cliStatsLoading}
                onClick={() => void store.refreshCliStats()}
              >
                {t(locale, 'cliStatsRefresh')}
              </button>
            </div>
          ) : null}
        </div>

        {state.cliStatsOpen ? (
          <div id="cli-stats-body" class="cli-stats-body">
            {state.cliStatsLoading && !cliReport ? (
              <div class="cli-stats-note">{t(locale, 'cliStatsLoading')}</div>
            ) : state.cliStatsError ? (
              <div id="cli-stats-error" class="cli-stats-note is-danger" role="alert">
                {state.cliStatsError}
              </div>
            ) : cliReport ? (
              <>
                <div class="cli-stats-summary-wrap">
                  {cliReport.calls > 0 && (
                    <>
                      <div
                        id="cli-stats-summary"
                        class={`cli-stats-summary tabular ${cliReport.netSavedBytes < 0 ? 'is-negative' : ''}`}
                      >
                        {t(locale, 'cliStatsSummary', {
                          calls: cliReport.calls,
                          net: formatSignedBytes(cliReport.netSavedBytes),
                          pct: formatSignedPct(cliReport.savingsPercent),
                          tokens: formatSignedTokens(cliReport.estTokensSaved),
                        })}
                      </div>
                      <div class="cli-stats-note">
                        {t(locale, 'cliStatsEstimateNote', { days: cliReport.days })}
                      </div>
                    </>
                  )}
                  {cliReport.indexedSources > 0 ? (
                    <div id="cli-stats-recall" class="cli-stats-recall tabular">
                      {t(locale, 'cliStatsRecallSummary', {
                        recalled: cliReport.recalledSources,
                        indexed: cliReport.indexedSources,
                        pct: formatRecallPct(cliReport.recallRatePercent),
                        calls: cliReport.recallCalls,
                        bytes: formatBytes(cliReport.recallOutputBytes),
                      })}
                    </div>
                  ) : null}
                  {cliReport.sharedDedupSources > 0 || cliReport.legacyIndexedSources > 0 ? (
                    <div id="cli-stats-recall-note" class="cli-stats-note">
                      {t(locale, 'cliStatsRecallUnattributed', {
                        shared: cliReport.sharedDedupSources,
                        legacy: cliReport.legacyIndexedSources,
                      })}
                    </div>
                  ) : null}
                  {cliReport.legacyCalls > 0 || cliReport.incompleteCalls > 0 ? (
                    <div id="cli-stats-isolated" class="cli-stats-note is-warn">
                      {t(locale, 'cliStatsIsolatedNote', {
                        legacy: cliReport.legacyCalls,
                        incomplete: cliReport.incompleteCalls,
                      })}
                    </div>
                  ) : null}
                </div>

                {cliRows.length > 0 ? (
                  <div class="cli-stats-table-wrap">
                    <table class="cli-stats-table">
                      <thead>
                        <tr>
                          <th>
                            {isRuleTab
                              ? t(locale, 'cliStatsColRule')
                              : t(locale, 'cliStatsColDay')}
                          </th>
                          <th class="is-num">{t(locale, 'cliStatsColCalls')}</th>
                          <th class="is-num">{t(locale, 'cliStatsColNet')}</th>
                          <th class="is-num">{t(locale, 'cliStatsColRate')}</th>
                          {isRuleTab ? (
                            <th class="is-num">{t(locale, 'cliStatsColRecall')}</th>
                          ) : null}
                        </tr>
                      </thead>
                      <tbody>
                        {cliRows.map((row) => {
                          const isNeg = row.netSavedBytes < 0;
                          const recallTip =
                            row.recallCalls > 0
                              ? t(locale, 'cliStatsRecallCostTip', {
                                  calls: row.recallCalls,
                                  bytes: formatBytes(row.recallOutputBytes),
                                })
                              : undefined;
                          return (
                            <tr key={row.key} class={isNeg ? 'is-negative' : ''}>
                              <td class={`cli-stats-key ${row.tabularKey ? 'tabular' : ''}`}>
                                <span>{row.key}</span>
                                {isNeg ? (
                                  <span class="cli-stats-bloat-badge">
                                    {t(locale, 'cliStatsBloatTag')}
                                  </span>
                                ) : null}
                              </td>
                              <td class="is-num tabular">{row.calls}</td>
                              <td class={`is-num tabular ${isNeg ? 'is-negative-val' : 'is-positive-val'}`}>
                                {formatSignedBytes(row.netSavedBytes)}
                              </td>
                              <td class={`is-num tabular ${isNeg ? 'is-negative-val' : ''}`}>
                                {formatSignedPct(row.savingsPercent)}%
                              </td>
                              {isRuleTab ? (
                                <td class="is-num tabular" title={recallTip}>
                                  {row.indexedSources > 0
                                    ? `${row.recalledSources}/${row.indexedSources} · ${formatRecallPct(row.recallRatePercent)}%`
                                    : '—'}
                                </td>
                              ) : null}
                            </tr>
                          );
                        })}
                      </tbody>
                    </table>
                  </div>
                ) : (
                  <div class="cli-stats-note">
                    {t(locale, 'cliStatsEmpty', { days: cliReport.days })}
                  </div>
                )}
              </>
            ) : null}
          </div>
        ) : null}
      </div>
    </section>
  );
}
