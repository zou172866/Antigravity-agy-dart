import type { JSX } from 'preact';
import { t } from '../../shared/i18n';
import { formatBytes } from '../format';
import type { DashboardState, DashboardStore } from '../store';

interface SearchInspectorBandProps {
  state: DashboardState;
  store: DashboardStore;
}

function formatItemPath(raw: string): string {
  if (!raw) return '';
  const parts = raw.replace(/\\/g, '/').split('/').filter(Boolean);
  if (parts.length <= 3) return parts.join('/');
  return parts.slice(-3).join('/');
}

export function SearchInspectorBand({ state, store }: SearchInspectorBandProps): JSX.Element {
  const { locale } = state;
  const recentSources = state.resume?.recentSources ?? [];
  const guardEvents = (state.resume?.recentEvents ?? []).filter(
    (ev) => ev.kind === 'interception' || ev.kind === 'cli_filter' || ev.kind === 'dedup'
  );

  const purgeLabelKey =
    state.scope === 'app'
      ? 'purgeAppBtn'
      : state.scope === 'lifetime'
        ? 'purgeLifetimeBtn'
        : 'purgeConvBtn';
  const purgeTipKey =
    state.scope === 'app'
      ? 'purgeAppTip'
      : state.scope === 'lifetime'
        ? 'purgeLifetimeTip'
        : 'purgeConvTip';

  return (
    <section
      id="search-inspector-card"
      data-band="search"
      class="card"
      data-popout-hide="true"
    >
      <div class="card-head">
        <div class="card-title-group">
          <h2 class="card-title">{t(locale, 'searchTitle')}</h2>
        </div>
        <span class="muted-note">{t(locale, 'searchSubtitle')}</span>
      </div>

      <div class="input-row">
        <input
          id="search-input"
          type="text"
          class="text-input"
          placeholder={t(locale, 'searchPlaceholder')}
          value={state.searchQuery}
          onInput={(ev) => store.setSearchQuery((ev.target as HTMLInputElement).value)}
          onKeyDown={(ev) => {
            if (ev.key === 'Enter' && !ev.isComposing) {
              void store.executeSearch();
            }
          }}
        />
        <button
          id="search-submit-btn"
          data-testid="search-submit"
          type="button"
          class="btn btn-primary"
          onClick={() => void store.executeSearch()}
        >
          {t(locale, 'searchBtn')}
        </button>
      </div>

      <div id="search-results" class="search-results">
        {state.searchLoading && (
          <div class="muted-note">
            {t(locale, state.searchMode === 'chunks' ? 'loadingChunks' : 'searchingFts')}
          </div>
        )}
        {!state.searchLoading && state.searchError && (
          <div class="muted-note val-danger">
            {t(locale, 'searchFailed', { msg: state.searchError })}
          </div>
        )}
        {!state.searchLoading &&
          !state.searchError &&
          state.searchMode === 'search' &&
          state.searchHits.length === 0 && (
            <div class="muted-note">{t(locale, 'noMatchingChunks')}</div>
          )}
        {!state.searchLoading &&
          !state.searchError &&
          state.searchMode === 'search' &&
          state.searchHits.map((hit, idx) => {
            const snippet = hit.snippet || '';
            const displaySnippet = snippet.length > 260 ? `${snippet.slice(0, 260)}...` : snippet;
            return (
              <div key={`${hit.sourceId}-${hit.ord}-${idx}`} class="result-item">
                <div class="result-head">
                  <span class="result-title">{hit.title || hit.sourceId}</span>
                  <span class="result-badge">RRF: {Number(hit.rrfScore) || 0}</span>
                </div>
                <div class="result-body">{displaySnippet}</div>
              </div>
            );
          })}
        {!state.searchLoading &&
          !state.searchError &&
          state.searchMode === 'chunks' &&
          state.searchChunks.map((ch, idx) => {
            const bodyStr = typeof ch.body === 'string' ? ch.body : String(ch.body ?? '');
            const preview = bodyStr.length > 380 ? `${bodyStr.slice(0, 380)}...` : bodyStr;
            return (
              <div key={`${ch.ord}-${idx}`} class="result-item">
                <div class="result-head">
                  <span class="result-title">
                    {ch.title || state.searchChunksLabel} [
                    {t(locale, 'chunkLabel', { i: idx + 1, total: state.searchChunks.length })}]
                  </span>
                  <span class="result-badge">{bodyStr.length} B</span>
                </div>
                <div class="result-body">{preview}</div>
              </div>
            );
          })}
      </div>

      <div id="recent-sources-section" class="health-divider">
        <div class="card-head">
          <span class="card-title">{t(locale, 'recentSourcesTitle')}</span>
          <button
            id="purge-btn"
            type="button"
            class="btn btn-danger-ghost btn-sm"
            disabled={state.purgeLoading}
            title={t(locale, purgeTipKey)}
            onClick={() => void store.purgeScope()}
          >
            {t(locale, purgeLabelKey)}
          </button>
        </div>
        {state.purgeError && <div class="muted-note val-danger">{state.purgeError}</div>}

        <div id="sources-list" class="sources-list">
          {!state.resume && <div class="muted-note">{t(locale, 'loadingSources')}</div>}
          {state.resume && guardEvents.length === 0 && recentSources.length === 0 && (
            <div class="muted-note">{t(locale, 'noSourcesView')}</div>
          )}
          {guardEvents.map((ev) => {
            const isFilter = ev.kind === 'cli_filter';
            const isDedup = ev.kind === 'dedup';
            const dotCls = isFilter ? 'is-filter' : isDedup ? 'is-dedup' : 'is-block';
            const labelCls = isFilter
              ? 'source-action-filter'
              : isDedup
                ? 'source-action-dedup'
                : 'source-action-block';
            const actionText = isFilter
              ? t(locale, 'filteredPrefix', { key: ev.key || 'cli' })
              : isDedup
                ? t(locale, 'dedupPrefix', { tool: ev.tool || '' })
                : t(locale, 'blockedPrefix', { tool: ev.tool || '' });
            const saved = Math.max(0, Number(ev.sandboxBytes || 0) - Number(ev.returnedBytes || 0));
            return (
              <div key={`ev-${ev.seq}`} class="source-row">
                <div class="source-left">
                  <span class={`source-dot ${dotCls}`} aria-hidden="true" />
                  <span class="truncate">
                    <span class={labelCls}>{actionText}</span>{' '}
                    <span>{formatItemPath(ev.path || ev.tool || '')}</span>
                  </span>
                </div>
                <div class="source-right tabular">
                  <span class={labelCls}>{formatBytes(saved)}</span>
                  <span class="muted-note">{t(locale, 'savedWord')}</span>
                </div>
              </div>
            );
          })}
          {recentSources.map((src) => {
            const chunkWord = t(locale, src.chunkCount === 1 ? 'chunkOne' : 'chunkMany');
            return (
              <button
                key={src.id}
                type="button"
                class="source-row is-clickable"
                data-source-id={src.id}
                data-source-label={src.label}
                title={t(locale, 'clickToInspectSource', { label: src.label })}
                onClick={() => void store.inspectSource(src.id, src.label)}
              >
                <span class="source-left">
                  <span class="source-dot is-index" aria-hidden="true" />
                  <span class="truncate">{src.label}</span>
                </span>
                <span class="source-right tabular">
                  <span>{formatBytes(src.bytesTotal)}</span>
                  <span class="muted-note">
                    ({src.chunkCount} {chunkWord})
                  </span>
                </span>
              </button>
            );
          })}
        </div>
      </div>
    </section>
  );
}
