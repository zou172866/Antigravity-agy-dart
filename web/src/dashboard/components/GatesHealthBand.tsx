import type { JSX } from 'preact';
import { t } from '../../shared/i18n';
import { formatBytes } from '../format';
import type { DashboardState, DashboardStore } from '../store';

interface GatesHealthBandProps {
  state: DashboardState;
  store: DashboardStore;
}

function calculateMaxLineRange(bytes: number): number {
  if (bytes <= 0) return 0;
  return Math.min(800, Math.max(50, Math.round(bytes / 40)));
}

export function GatesHealthBand({ state, store }: GatesHealthBandProps): JSX.Element {
  const { locale } = state;
  const healthy =
    Boolean(state.doctor?.ok) && state.doctor?.doctor?.integrity === 'ok';
  const sep = locale === 'zh' ? '：' : ': ';

  const health = state.doctor?.doctor?.health;
  const dbTotalBytes = (health?.dbSizeBytes ?? 0) + (health?.walSizeBytes ?? 0);
  const reclaimBytes = Number(health?.reclaimableBytes ?? 0);
  const reclaimPct = Number(health?.reclaimablePct ?? 0);
  const showFragmentation = reclaimBytes > 0 && (reclaimBytes >= 65536 || reclaimPct >= 10);

  const breakdown = state.stats?.stats?.breakdown;
  const cliFilters = breakdown?.cliFilters ?? 0;
  const dedups = breakdown?.dedups ?? 0;

  const gateReadDesc =
    state.cutoffBytes === 0
      ? t(locale, 'gateReadDisabled')
      : t(locale, 'gateReadEnabled', {
          size: formatBytes(state.cutoffBytes),
          lines: calculateMaxLineRange(state.cutoffBytes),
          noise: '16 KB',
          review: '128 KB',
        });

  const vacuumLabel =
    state.maintenanceStatus === 'running'
      ? t(locale, 'vacuumingBtn')
      : state.maintenanceStatus === 'deferred'
        ? t(locale, 'vacuumDeferredBtn')
        : state.maintenanceStatus === 'ok'
          ? state.maintenanceReclaimedBytes > 0
            ? t(locale, 'vacuumFreedBtn', { size: formatBytes(state.maintenanceReclaimedBytes) })
            : t(locale, 'vacuumOkBtn')
          : t(locale, 'vacuumBtn');

  return (
    <details
      id="gates-health-accordion"
      data-band="health"
      class="card accordion-band"
      open
      data-popout-hide="true"
    >
      <summary class="accordion-summary">
        <span class="accordion-left">
          <svg class="accordion-chevron" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true">
            <path stroke-linecap="round" stroke-linejoin="round" d="M9 5l7 7-7 7" />
          </svg>
          <h2 class="card-title">{t(locale, 'gatesHealthTitle')}</h2>
        </span>
        <span class="accordion-right">
          <span
            id="doctor-status"
            class={`badge ${healthy ? 'is-ok' : state.doctor ? 'is-danger' : ''}`}
          >
            {state.doctor
              ? t(locale, healthy ? 'statusHealthy' : 'diagCheckFailed')
              : '--'}
          </span>
        </span>
      </summary>

      <div class="accordion-body">
        <div class="card-head">
          <span class="card-title">{t(locale, 'gatesTitle')}</span>
          <div class="card-actions">
            <button
              id="toggle-cli-filter-btn"
              type="button"
              class={`toggle-chip ${state.cliFilterEnabled ? 'is-on' : ''}`}
              data-enabled={state.cliFilterEnabled ? '1' : '0'}
              aria-pressed={state.cliFilterEnabled}
              title={t(locale, 'cliFilterTip')}
              onClick={() => void store.toggleCliFilter()}
            >
              {t(locale, 'cliFilterLabel')}
              {sep}
              {t(locale, state.cliFilterEnabled ? 'stateOn' : 'stateOff')}
            </button>

            <button
              id="toggle-read-dedup-btn"
              type="button"
              class={`toggle-chip ${state.readDedupEnabled ? 'is-on' : ''}`}
              data-enabled={state.readDedupEnabled ? '1' : '0'}
              aria-pressed={state.readDedupEnabled}
              title={t(locale, 'readDedupTip')}
              onClick={() => void store.toggleReadDedup()}
            >
              {t(locale, 'readDedupLabel')}
              {sep}
              {t(locale, state.readDedupEnabled ? 'stateOn' : 'stateOff')}
            </button>
          </div>
        </div>

        <div class="gate-list">
          <div class="gate-item" title={t(locale, 'gateReadTip')}>
            <span class="gate-bullet" aria-hidden="true" />
            <div>
              <span class="gate-name">PreToolUse (read_file):</span>
              <span id="gate-read-cutoff">{gateReadDesc}</span>
            </div>
          </div>
          <div class="gate-item" title={t(locale, 'gateCmdTip')}>
            <span class="gate-bullet" aria-hidden="true" />
            <div>
              <span class="gate-name">PreToolUse (run_command):</span>
              <span>
                {t(locale, 'gateCmdLead')}
                <code>git</code>
                {t(locale, 'gateCmdMid')}
                <code>cat</code>
                {t(locale, 'gateCmdOr')}
                <code>Get-Content</code>
              </span>
            </div>
          </div>
          <div class="gate-item" title={t(locale, 'gateLifecycleTip')}>
            <span class="gate-bullet" aria-hidden="true" />
            <div>
              <span class="gate-name">SessionStart / PostToolUse / PreInvocation:</span>
              <span>{t(locale, 'gateLifecycleDesc')}</span>
            </div>
          </div>
        </div>

        <div class="health-divider">
          <div class="card-head">
            <span class="card-title">{t(locale, 'healthTitle')}</span>
            <div class="card-actions">
              <button
                id="vacuum-only-btn"
                type="button"
                class={`btn btn-ghost btn-sm ${showFragmentation ? '' : 'hidden'}`}
                title={t(locale, 'vacuumOnlyTip')}
                disabled={state.maintenanceStatus === 'running'}
                onClick={() => void store.runMaintenance('optimize')}
              >
                {t(locale, 'vacuumOnlyBtn')}
              </button>
              <button
                id="vacuum-btn"
                type="button"
                class="btn btn-ghost btn-sm"
                title={t(locale, 'vacuumTip')}
                disabled={state.maintenanceStatus === 'running'}
                onClick={() => void store.runMaintenance('vacuum')}
              >
                {vacuumLabel}
              </button>
            </div>
          </div>

          <div class="metrics-grid">
            <div class="metric-tile" title={t(locale, 'healthStorageTip')}>
              <span class="metric-tile-title">{t(locale, 'healthStorage')}</span>
              <span id="db-size-label" class="metric-tile-val tabular">
                {dbTotalBytes > 0 ? formatBytes(dbTotalBytes) : 'SQLite (WAL)'}
              </span>
              {showFragmentation && (
                <span id="db-reclaimable-sub" class="metric-tile-desc tabular">
                  {t(locale, 'storageReclaimableFmt', {
                    size: formatBytes(reclaimBytes),
                    pct: Math.round(reclaimPct),
                  })}
                </span>
              )}
            </div>

            <div class="metric-tile" title={t(locale, 'healthSearchTip')}>
              <span class="metric-tile-title">{t(locale, 'healthSearch')}</span>
              <span class="metric-tile-val">{t(locale, 'healthSearchValue')}</span>
            </div>

            <div class="metric-tile" title={t(locale, 'healthCapTip')}>
              <span class="metric-tile-title">{t(locale, 'healthCap')}</span>
              <span id="sandbox-cap" class="metric-tile-val tabular">
                {t(locale, 'capFormat', { size: '7.9 KB' })}
              </span>
            </div>

            <div class="metric-tile" title={t(locale, 'healthCliDedupTip')}>
              <span class="metric-tile-title">{t(locale, 'healthCliDedup')}</span>
              <span id="cli-dedup-counts" class="metric-tile-val tabular">
                {cliFilters} / {dedups}
              </span>
            </div>
          </div>
        </div>
      </div>
    </details>
  );
}
