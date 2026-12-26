import type { JSX } from 'preact';
import { useState } from 'preact/hooks';
import { t, type I18nKey } from '../../shared/i18n';
import { formatBytes } from '../format';
import type { DashboardState, DashboardStore } from '../store';

interface ExemptionsBandProps {
  state: DashboardState;
  store: DashboardStore;
}

interface CategoryMeta {
  id: string;
  labelKey: I18nKey;
  extensions: readonly string[];
}

const CATEGORIES_META: readonly CategoryMeta[] = [
  {
    id: 'images',
    labelKey: 'catImages',
    extensions: ['.png', '.jpg', '.jpeg', '.gif', '.webp', '.svg', '.bmp', '.ico', '.tiff', '.psd'],
  },
  {
    id: 'documents',
    labelKey: 'catDocuments',
    extensions: ['.pdf', '.docx', '.doc', '.xlsx', '.xls', '.pptx', '.ppt', '.odt', '.rtf'],
  },
  {
    id: 'code',
    labelKey: 'catCode',
    extensions: ['.js', '.mjs', '.cjs', '.ts', '.tsx', '.jsx', '.py', '.rs', '.go', '.java', '.c', '.cpp', '.h', '.cs', '.html', '.css', '.yaml', '.yml', '.sh', '.ps1'],
  },
  {
    id: 'models3d',
    labelKey: 'catModels3d',
    extensions: ['.blend', '.fbx', '.obj', '.gltf', '.glb', '.stl', '.dae', '.3ds', '.step', '.iges'],
  },
  {
    id: 'music',
    labelKey: 'catMusic',
    extensions: ['.mp3', '.wav', '.ogg', '.flac', '.aac', '.m4a', '.wma', '.midi'],
  },
  {
    id: 'video',
    labelKey: 'catVideo',
    extensions: ['.mp4', '.mov', '.avi', '.mkv', '.webm', '.flv', '.wmv', '.m4v'],
  },
  {
    id: 'archives',
    labelKey: 'catArchives',
    extensions: ['.zip', '.tar', '.gz', '.7z', '.rar', '.wasm'],
  },
];

const PRESET_CUTOFFS = new Set([2048, 4096, 8192, 16384, 32768, 46080, 65536, 0]);

export function ExemptionsBand({ state, store }: ExemptionsBandProps): JSX.Element {
  const { locale } = state;
  const [newExt, setNewExt] = useState('');

  const windowTokens =
    state.island?.windowTokens ?? state.cacheDiag?.modelProfile?.windowTokens ?? 200_000;
  const winK = Math.max(1, Math.round(windowTokens / 1000));
  const minK = Math.round((windowTokens * state.warmMinCtxPct) / 100 / 1000);
  const kHintText =
    state.warmMinCtxPct <= 0 ? t(locale, 'kaMinCtxNoMin') : `≈${minK}k/${winK}k`;

  const cutoffScopeLabel =
    state.scope === 'lifetime'
      ? t(locale, 'cutoffLifetimeLabel')
      : state.scope === 'app'
        ? t(locale, 'cutoffAppLabel')
        : t(locale, 'cutoffConvLabel');

  const scopeBadgeText =
    state.scope === 'app'
      ? t(locale, 'scopeApp')
      : state.scope === 'lifetime'
        ? t(locale, 'scopeLifetime')
        : t(locale, 'scopeConv');

  const hasCustomCutoff = !PRESET_CUTOFFS.has(state.cutoffBytes);

  const submitAdd = async () => {
    const ok = await store.addCustomExemption(newExt);
    if (ok) setNewExt('');
  };

  return (
    <details
      id="exempt-accordion"
      data-band="exempt"
      class="card accordion-band"
      open
      data-popout-hide="true"
    >
      <summary class="accordion-summary">
        <span class="accordion-left">
          <svg class="accordion-chevron" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true">
            <path stroke-linecap="round" stroke-linejoin="round" d="M9 5l7 7-7 7" />
          </svg>
          <h2 class="card-title">{t(locale, 'exemptTitle')}</h2>
          <span class="muted-note">{t(locale, 'exemptSub')}</span>
        </span>
        <span class="accordion-right">
          <span id="category-summary" class="mono muted-note">
            {t(locale, 'catSummary', {
              active: state.activeCategories.length,
              total: CATEGORIES_META.length,
            })}
          </span>
          <span id="custom-count" class="mono muted-note">
            {t(locale, 'customCount', { n: state.customExtensions.length })}
          </span>
        </span>
      </summary>

      <div class="accordion-body">
        <div class="card-head">
          <span class="muted-note" title={t(locale, 'attachExemptTip')}>
            {t(locale, 'attachExemptText')}
          </span>
          <div class="card-actions">
            <div id="ka-min-ctx-control" class="cutoff-control" title={t(locale, 'kaMinCtxTip')}>
              <span id="ka-min-ctx-label">{t(locale, 'kaMinCtxLabel')}</span>
              <input
                id="ka-min-ctx-pct-input"
                type="number"
                min={0}
                max={100}
                step={1}
                class="cutoff-num-input"
                value={String(state.warmMinCtxPct)}
                onWheel={(ev) => {
                  if (document.activeElement === ev.currentTarget) {
                    ev.currentTarget.blur();
                  }
                }}
                onChange={(ev) =>
                  store.setWarmMinCtxPct(Number((ev.target as HTMLInputElement).value || 0))
                }
              />
              <span class="mono muted-note">%</span>
              <span id="ka-min-ctx-k-hint" class="mono muted-note">
                {kHintText}
              </span>
            </div>

            <div class="cutoff-control">
              <span id="cutoff-scope-label">{cutoffScopeLabel}</span>
              <select
                id="cutoff-select"
                class="cutoff-select"
                value={String(state.cutoffBytes)}
                onChange={(ev) =>
                  void store.setCutoffBytes(Number((ev.target as HTMLSelectElement).value || 0))
                }
              >
                <option value="2048">2 KB</option>
                <option value="4096">4 KB</option>
                <option value="8192">8 KB</option>
                <option value="16384">16 KB</option>
                <option value="32768">32 KB</option>
                <option id="cutoff-host-opt" value="46080">
                  {t(locale, 'cutoffHostCap')}
                </option>
                <option value="65536">64 KB</option>
                <option id="cutoff-none-opt" value="0">
                  {t(locale, 'cutoffNone')}
                </option>
                {hasCustomCutoff && (
                  <option data-custom-cutoff="1" value={String(state.cutoffBytes)}>
                    {t(locale, 'cutoffCustomFmt', { size: formatBytes(state.cutoffBytes) })}
                  </option>
                )}
              </select>
            </div>

            <button
              id="reset-exempt-btn"
              type="button"
              class="btn btn-ghost btn-sm"
              title={t(locale, 'resetDefaultsTip')}
              onClick={() => void store.resetExemptions()}
            >
              {t(locale, 'resetDefaultsBtn')}
            </button>
          </div>
        </div>

        <div class="rn-field-label">{t(locale, 'fileCategoriesLabel')}</div>
        <div class="footnote">{t(locale, 'categoryProtectHint')}</div>

        <div id="category-toggles" class="chip-group">
          {CATEGORIES_META.map((cat) => {
            const active = state.activeCategories.includes(cat.id);
            const name = t(locale, cat.labelKey);
            const sample =
              cat.extensions.slice(0, 6).join(', ') + (cat.extensions.length > 6 ? ', ...' : '');
            const tip = t(locale, 'catTip', {
              name,
              count: cat.extensions.length,
              sample,
              action: t(locale, active ? 'actionDisable' : 'actionEnable'),
            });
            return (
              <button
                key={cat.id}
                type="button"
                data-cat={cat.id}
                class={`toggle-chip ${active ? 'is-on' : ''}`}
                aria-pressed={active}
                title={tip}
                onClick={() => void store.toggleExemptCategory(cat.id)}
              >
                <span class="toggle-chip-dot" aria-hidden="true" />
                <span>{name}</span>
              </button>
            );
          })}
        </div>

        <div class="rn-field-block">
          <div class="rn-field-label">{t(locale, 'customTypesLabel')}</div>
          <div id="exempt-tags" class="chip-group">
            {state.customExtensions.length === 0 ? (
              <span class="muted-note">{t(locale, 'noCustomExt')}</span>
            ) : (
              state.customExtensions.map((ext) => (
                <span key={ext} class="ext-chip">
                  <span>{ext}</span>
                  <button
                    type="button"
                    data-ext={ext}
                    class="ext-remove"
                    title={t(locale, 'removeCustomTip')}
                    onClick={() => void store.removeCustomExemption(ext)}
                  >
                    ×
                  </button>
                </span>
              ))
            )}
          </div>
          <div class="input-row">
            <input
              id="new-exempt-input"
              type="text"
              class="text-input"
              placeholder={t(locale, 'customExtPlaceholder')}
              value={newExt}
              onInput={(ev) => setNewExt((ev.target as HTMLInputElement).value)}
              onKeyDown={(ev) => {
                if (ev.key === 'Enter' && !ev.isComposing) {
                  void submitAdd();
                }
              }}
            />
            <button
              id="add-exempt-btn"
              type="button"
              class="btn"
              onClick={() => void submitAdd()}
            >
              {t(locale, 'addBtn')}
            </button>
          </div>
          {state.exemptError && <div class="muted-note val-danger">{state.exemptError}</div>}
        </div>

        <div id="exempt-scope-explain" class="footnote">
          {t(locale, 'exemptScopeExplainPrefix')}{' '}
          <strong id="exempt-scope-note">{scopeBadgeText}</strong>{' '}
          {t(locale, 'exemptScopeExplainSuffix')}
        </div>
      </div>
    </details>
  );
}
