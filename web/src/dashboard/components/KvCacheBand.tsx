import type { JSX } from 'preact';
import { useRef } from 'preact/hooks';
import type { CacheDiagTurnDTO } from '../../generated/api-contract';
import { t, type Locale } from '../../shared/i18n';
import {
  fmtSec,
  formatBytes,
  formatQuotaCountdownShort,
  formatTokensCompact,
  resolveQuotaBucketLevel,
  resolveQuotaBucketPct,
  resolveSavingsPct,
} from '../format';
import {
  isConfirmedConversation,
  resolvePanelGuidanceState,
  stripCheckDurationSuffix,
} from '../guidance';
import type { HandoffGreetingMode } from '../handoff-prompt';
import type { DashboardState, DashboardStore } from '../store';
import { CloseIcon, RefreshIcon, SparkleIcon } from './Icons';
import {
  formatKeepaliveIntervalShort,
  KeepaliveControls,
  useClampPopoverToViewport,
} from './KeepaliveControls';

interface KvCacheBandProps {
  state: DashboardState;
  store: DashboardStore;
}

const COMP_SEGMENTS: ReadonlyArray<{ key: string; label: string }> = [
  { key: 'thinking', label: 'Thinking' },
  { key: 'file_reads', label: 'Files' },
  { key: 'tool_results', label: 'Tools' },
  { key: 'assistant', label: 'Assistant' },
  { key: 'user', label: 'User' },
  { key: 'tool_calls', label: 'Calls' },
  { key: 'media', label: 'Media' },
];

function formatBustReason(
  locale: Locale,
  reason: string | undefined,
  bustCount: number | null | undefined
): string {
  const code = (reason ?? '').trim();
  if (code) {
    if (code === 'compaction' || code === 'compaction_or_truncation') {
      return t(locale, 'bustCauseCompaction');
    }
    if (code === 'ttl_idle_expiry') {
      return t(locale, 'bustCauseTtlExpiry');
    }
    if (code === 'prefix_bust' || code === 'prefix_drift') {
      return t(locale, 'bustCausePrefix');
    }
    return t(locale, 'bustCauseOther', { reason: code });
  }
  if (typeof bustCount === 'number' && Number.isFinite(bustCount) && bustCount === 0) {
    return t(locale, 'bustNoneObserved');
  }
  return t(locale, 'bustAwaiting');
}

export function KvCacheBand({ state, store }: KvCacheBandProps): JSX.Element {
  const { locale } = state;
  const globalKeepalivePopoverRef = useRef<HTMLDivElement | null>(null);
  useClampPopoverToViewport(globalKeepalivePopoverRef, state.globalKeepaliveMenuOpen);
  const island = state.island;
  const stats = state.stats?.stats;

  const activeConvId =
    (!state.autoFollow && state.lockedConversationId.trim()) ||
    island?.activeConversationId?.trim() ||
    '';
  const islandConvId = island?.activeConversationId?.trim() || '';
  const scopedIsland =
    island && (!activeConvId || !islandConvId || islandConvId === activeConvId)
      ? island
      : null;
  const rawDiag = state.cacheDiag;
  const diag =
    rawDiag && (!activeConvId || !rawDiag.sessionId || rawDiag.sessionId === activeConvId)
      ? rawDiag
      : null;

  const ctxTokens = scopedIsland?.contextTokens ?? 0;
  const windowTokens = scopedIsland?.windowTokens ?? diag?.modelProfile?.windowTokens ?? 200_000;
  const rawPct =
    typeof scopedIsland?.contextPct === 'number'
      ? scopedIsland.contextPct
      : windowTokens > 0
        ? (ctxTokens / windowTokens) * 100
        : 0;
  const ctxPct = Math.max(0, Math.min(100, Math.round(rawPct)));
  const ghostPct = ctxPct;

  const watermark = scopedIsland?.watermark ?? diag?.watermark ?? 'ok';
  const wmIsCritical = watermark === 'critical';
  const wmIsHigh = watermark === 'warn' || watermark === 'high';
  const wmClass = wmIsCritical ? 'is-critical' : wmIsHigh ? 'is-warn' : '';
  const wmBadgeText = wmIsCritical
    ? locale === 'zh'
      ? '告急'
      : 'CRITICAL'
    : wmIsHigh
      ? locale === 'zh'
        ? '偏高'
        : 'HIGH'
      : t(locale, 'wmOk');

  const activeModel =
    (activeConvId
      ? island?.sessions?.find((s) => s.conversationId === activeConvId)?.model?.trim()
      : '') || '';

  const islandTtlRem =
    typeof scopedIsland?.ttlRemainingSec === 'number' && scopedIsland.ttlRemainingSec >= 0
      ? scopedIsland.ttlRemainingSec
      : null;
  const diagIdleSec =
    typeof diag?.idleSec === 'number' && Number.isFinite(diag.idleSec) && diag.idleSec >= 0
      ? Math.round(diag.idleSec)
      : null;
  const islandTtlMax =
    typeof scopedIsland?.ttlMaxSec === 'number' &&
    Number.isFinite(scopedIsland.ttlMaxSec) &&
    scopedIsland.ttlMaxSec > 0
      ? scopedIsland.ttlMaxSec
      : null;
  const diagTtlMax =
    typeof diag?.cacheTtlSec === 'number' &&
    Number.isFinite(diag.cacheTtlSec) &&
    diag.cacheTtlSec > 0
      ? diag.cacheTtlSec
      : null;
  // Keep TTL max paired with the same source as TTL remaining (never mix island 300s with diag idleSec).
  const ttlMax =
    islandTtlRem !== null
      ? (islandTtlMax ?? diagTtlMax ?? 300)
      : (diagTtlMax ?? islandTtlMax ?? 300);
  const ttlRem =
    islandTtlRem !== null
      ? islandTtlRem
      : diagIdleSec !== null
        ? Math.max(0, ttlMax - diagIdleSec)
        : 0;
  const isTurnActive = Boolean(scopedIsland?.isBusy);
  const ttlTemp = ttlRem > ttlMax * 0.4 ? 'hot' : ttlRem > 0 ? 'warm' : 'cold';
  const ttlPct = ttlMax > 0 ? Math.max(0, Math.min(100, Math.round((ttlRem / ttlMax) * 100))) : 0;
  const idleSec = diagIdleSec ?? 0;

  const ttlBadgeText = isTurnActive
    ? t(locale, 'ttlActiveBadge')
    : ttlRem > 0
      ? t(locale, 'ttlLeftBadge', { rem: fmtSec(ttlRem) })
      : idleSec > 0
        ? t(locale, 'ttlExpiredBadge', { idle: fmtSec(idleSec) })
        : t(locale, 'ttlColdBadge');

  const ttlBarText = isTurnActive
    ? t(locale, 'ttlActiveBar')
    : ttlRem > 0
      ? ttlRem < 60
        ? t(locale, 'ttlExpiringBar', { rem: fmtSec(ttlRem), total: fmtSec(ttlMax) })
        : t(locale, 'ttlWarmBar', { rem: fmtSec(ttlRem), total: fmtSec(ttlMax) })
      : idleSec > 0
        ? t(locale, 'ttlExpiredBar', { total: fmtSec(ttlMax), idle: fmtSec(idleSec) })
        : `0s / ${fmtSec(ttlMax)}`;

  const savedTokens = stats?.tokensKeptOut ?? 0;
  const savingsPct = resolveSavingsPct(stats);
  const savedBytes = stats?.keptOutBytes ?? 0;

  const cacheHitRate =
    typeof diag?.cacheHitRatePct === 'number' && Number.isFinite(diag.cacheHitRatePct)
      ? `${Math.round(diag.cacheHitRatePct)}%`
      : '--%';
  const showTtlBar =
    isTurnActive ||
    ttlRem > 0 ||
    ctxTokens > 0 ||
    Boolean(scopedIsland?.hasUsage) ||
    Boolean(diag?.turnsWithUsage) ||
    idleSec > 0;
  const cacheBustCount =
    typeof diag?.bustCount === 'number' && Number.isFinite(diag.bustCount)
      ? diag.bustCount
      : '--';
  const rePrefillWaste =
    typeof diag?.rePrefillWasteTokens === 'number' && Number.isFinite(diag.rePrefillWasteTokens)
      ? formatTokensCompact(diag.rePrefillWasteTokens)
      : '--';
  const bustReasonText = formatBustReason(locale, diag?.latestBustReason, diag?.bustCount);

  const quotaSnap =
    state.quota && 'quota' in state.quota ? state.quota.quota : state.island?.quota;
  const quotaPool = quotaSnap?.gemini ?? quotaSnap?.thirdParty ?? null;
  const quota5hBucket = quotaPool?.fiveHour ?? null;
  const quotaWkBucket = quotaPool?.weekly ?? null;
  const quota5hPct = resolveQuotaBucketPct(quota5hBucket);
  const quotaWkPct = resolveQuotaBucketPct(quotaWkBucket);
  const quota5hLevel = resolveQuotaBucketLevel(quota5hBucket);
  const quotaWkLevel = resolveQuotaBucketLevel(quotaWkBucket);
  const quota5hReset = quota5hBucket?.resetAtMs ?? 0;
  const quotaWkReset = quotaWkBucket?.resetAtMs ?? 0;
  const hasPopoutQuota = quota5hPct !== null || quotaWkPct !== null;
  const popoutQuickStatusText =
    state.popoutQuickBusyKind
      ? t(locale, 'popoutHandoffBusy')
      : state.popoutQuickCopyStatus === 'error'
        ? t(locale, 'copyFailedBtn')
        : state.popoutQuickCopyStatus === 'prompt'
          ? t(locale, 'handoffPromptCopiedBtn')
          : state.popoutQuickCopyStatus === 'compact'
            ? t(locale, 'handoffCompactCopiedBtn')
            : state.popoutQuickCopyStatus === 'brief'
              ? t(locale, 'copiedBtn')
              : !state.island?.activeConversationId && !state.lockedConversationId
                ? t(locale, 'popoutHandoffNoTarget')
                : '';

  const synthNote = savingsPct === null
    ? `${t(locale, 'contextSaved')} · ${t(locale, 'savingsNoData')}`
    : t(locale, ctxPct > 0 ? 'ctxSynthActive' : 'ctxSynthIdle', {
        pct: ctxPct,
        tok: formatTokensCompact(savedTokens),
        rate: `${savingsPct}%`,
      });
  const savingsTitle = savingsPct === null
    ? t(locale, 'savingsNoData')
    : `${t(locale, 'guardSavedSub', { rate: `${savingsPct}%` })} · ${formatBytes(savedBytes)}`;

  const guidance = resolvePanelGuidanceState({
    kv: diag,
    resume: state.resume,
    scope: state.scope,
    isConfirmed: isConfirmedConversation(state),
    locale,
  });
  const inspectedError = guidance.errorDetail;
  const inspectedErrorLabel = inspectedError
    ? stripCheckDurationSuffix(inspectedError.name) ||
      inspectedError.command ||
      inspectedError.summaryHeader
    : '';
  const inspectedErrorExitCode =
    inspectedError &&
    typeof inspectedError.exitCode === 'number' &&
    Number.isFinite(inspectedError.exitCode)
      ? inspectedError.exitCode
      : null;
  const inspectedErrorBody = inspectedError
    ? inspectedError.errorExcerpt.trim() ||
      inspectedError.firstErrorLine.trim() ||
      (!inspectedError.missingDetails ? inspectedError.summaryHeader.trim() : '') ||
      (inspectedError.missingDetails
        ? t(locale, 'errorViewerMissingDetails', {
            n: Math.max(1, inspectedError.missingFailureCount || 1),
          })
        : inspectedErrorExitCode !== null
          ? t(locale, 'errorViewerNoExcerpt', { code: inspectedErrorExitCode })
          : t(locale, 'errorViewerNoExcerptNoCode'))
    : '';

  const turns: CacheDiagTurnDTO[] = diag?.recentTurns ?? [];
  const compBreakdown: Record<string, number> = diag?.compositionBreakdown ?? {};
  const compTotal: number = Object.values(compBreakdown).reduce(
    (acc: number, v: number) => acc + Number(v || 0),
    0
  );

  const warmthNotice =
    ttlTemp === 'cold'
      ? t(locale, 'handoffWarmthCold')
      : ttlTemp === 'hot' || ttlTemp === 'warm'
        ? t(locale, 'handoffWarmthWarm')
        : t(locale, 'handoffWarmthDefault');

  const copyBriefLabel =
    state.handoffCopyStatus === 'brief'
      ? t(locale, 'copiedBtn')
      : state.handoffCopyStatus === 'error'
        ? t(locale, 'copyFailedBtn')
        : t(locale, 'copyBriefBtn');

  const copyPromptLabel =
    state.handoffCopyStatus === 'prompt'
      ? t(locale, 'handoffPromptCopiedBtn')
      : t(locale, 'copyPromptBtn');

  const copyCompactLabel =
    state.handoffCopyStatus === 'compact'
      ? t(locale, 'handoffCompactCopiedBtn')
      : t(locale, 'copyCompactBtn');

  return (
    <section
      id="kv-cache-card"
      data-band="ctx"
      class={`card ${wmClass}`}
      aria-labelledby="kv-card-heading"
    >
      <div class="card-head">
        <div class="card-title-group">
          <h2 id="kv-card-heading" class="card-title">
            {t(locale, 'kvCardTitle')}
          </h2>
        </div>

        <div class="card-actions">
          <div
            id="kv-global-keepalive-group"
            class={`keepalive-group keepalive-global-group ${state.globalKeepaliveMax > 0 ? 'is-on' : ''}`}
            title={t(locale, 'kvGlobalKeepaliveTip')}
            data-popout-hide="true"
          >
            <label for="kv-global-keepalive-select" class="keepalive-global-label">
              {t(locale, 'kvGlobalKeepaliveLabel')}
            </label>
            <select
              id="kv-global-keepalive-select"
              class="keepalive-global-select"
              disabled={!state.globalKeepaliveHydrated}
              value={state.globalKeepaliveHydrated ? String(state.globalKeepaliveMax) : ''}
              title={t(locale, 'kvGlobalKeepaliveMaxTip')}
              onChange={(ev) =>
                void store.setGlobalKeepalive(Number((ev.target as HTMLSelectElement).value || 0))
              }
            >
              {!state.globalKeepaliveHydrated && <option value="">--</option>}
              {(state.globalKeepaliveHydrated &&
              ![0, 1, 3, 5, 10, 20].includes(state.globalKeepaliveMax)
                ? [0, 1, 3, 5, 10, 20, state.globalKeepaliveMax].sort((a, b) => a - b)
                : [0, 1, 3, 5, 10, 20]
              ).map((n) => (
                <option key={n} value={String(n)}>
                  {n === 0 ? t(locale, 'stateOff') : `${n}×`}
                </option>
              ))}
            </select>
            <button
              id="kv-global-keepalive-menu-btn"
              type="button"
              class="keepalive-action-btn"
              disabled={!state.globalKeepaliveHydrated}
              aria-expanded={state.globalKeepaliveMenuOpen}
              title={t(locale, 'kvKeepaliveSettingsTip')}
              onClick={() => store.setGlobalKeepaliveMenuOpen(!state.globalKeepaliveMenuOpen)}
            >
              {formatKeepaliveIntervalShort(state.globalKeepaliveIntervalSec)
                ? `${formatKeepaliveIntervalShort(state.globalKeepaliveIntervalSec)} ▾`
                : '▾'}
            </button>
            {state.globalKeepaliveMenuOpen && (
              <div class="fold-menu" id="kv-global-keepalive-popover" ref={globalKeepalivePopoverRef} role="menu">
                <KeepaliveControls
                  locale={locale}
                  idPrefix="kv-global-keepalive"
                  countTitle={t(locale, 'kvGlobalKeepaliveMaxTip')}
                  countPresets={[1, 3, 5, 10, 20]}
                  currentCount={state.globalKeepaliveMax}
                  currentIntervalSec={state.globalKeepaliveIntervalSec}
                  disabled={!state.globalKeepaliveHydrated}
                  onApplyCount={(count) => void store.setGlobalKeepalive(count)}
                  onApplyInterval={(sec) => void store.setGlobalKeepaliveInterval(sec)}
                />
              </div>
            )}
          </div>

          <button
            id="kv-ttl-notify-btn"
            type="button"
            class={`toggle-chip ${state.ttlNotifyEnabled ? 'is-on' : ''}`}
            aria-pressed={state.ttlNotifyEnabled}
            title={t(locale, 'kvTtlNotifyTip')}
            onClick={() => void store.toggleTtlNotify()}
            data-popout-hide="true"
          >
            {t(locale, 'kvTtlNotifyLabel')}:{' '}
            {t(locale, state.ttlNotifyEnabled ? 'stateOn' : 'stateOff')}
          </button>

          <button
            id="kv-handoff-btn"
            type="button"
            class="btn btn-sm"
            aria-expanded={state.handoffOpen}
            title={t(locale, 'handoffTipDefault')}
            onClick={() => void store.toggleHandoffDrawer()}
          >
            <SparkleIcon />
            <span>{t(locale, 'handoffBrief')}</span>
          </button>
        </div>
      </div>

      {/* Context Spotlight */}
      <div class={`kv-spotlight ${wmClass}`}>
        <div class="kv-spotlight-top">
          <div class="kv-spotlight-metric">
            <span class="kv-spotlight-label">{t(locale, 'kpiContext')}</span>
            <span id="kv-ctx-tokens" class="kv-hero-tokens tabular">
              {formatTokensCompact(ctxTokens)} / {formatTokensCompact(windowTokens)}
            </span>
          </div>

          <div class="kv-spotlight-status">
            <span id="kv-ctx-pct" class={`kv-ctx-pct tabular ${wmClass}`}>
              {ctxPct}%
            </span>
            <span
              id="kv-watermark-badge"
              class={`badge ${wmIsCritical ? 'is-danger' : wmIsHigh ? 'is-warn' : 'is-ok'}`}
            >
              {wmBadgeText}
            </span>
          </div>
        </div>

        <div class="kv-dual-track" role="progressbar" aria-valuenow={ctxPct} aria-valuemin={0} aria-valuemax={100}>
          <div class="kv-track-ghost" style={{ width: `${ghostPct}%` }} />
          <div
            class={`kv-track-fill ${wmClass}`}
            style={{ width: `${ctxPct}%` }}
          />
        </div>

        <div class="kv-synth-note" data-popout-hide="true">{synthNote}</div>

        <div class="ctx-meta-row kv-badges-row" data-popout-hide="true">
          {activeModel && (
            <span id="kv-model-badge" class="badge">
              {activeModel}
            </span>
          )}
          <span
            id="kv-temp-badge"
            class={`badge ${
              ttlTemp === 'hot' ? 'is-ok' : ttlTemp === 'warm' ? 'is-warn' : ''
            }`}
          >
            {t(
              locale,
              ttlTemp === 'hot' ? 'tempHot' : ttlTemp === 'warm' ? 'tempWarm' : 'tempCold'
            )}
          </span>
          <span id="kv-ttl-badge" class="badge tabular">
            {ttlBadgeText}
          </span>
        </div>
      </div>

      {/* Guidance Bar */}
      <div id="kv-guidance-bar" class={`kv-guidance-bar ${guidance.tone}`} data-popout-hide="true">
        <span class="kv-guidance-text">{guidance.text}</span>
        <div class="card-actions">
          {inspectedError && (
            <button
              id="kv-guidance-error-btn"
              type="button"
              class="btn btn-sm"
              onClick={() => store.setErrorViewerOpen(!state.errorViewerOpen)}
            >
              {t(locale, state.errorViewerOpen ? 'guidanceHideErrorBtn' : 'guidanceViewErrorBtn')}
            </button>
          )}
          {(guidance.showHandoffBtn || wmIsCritical) && (
            <button
              type="button"
              class="btn btn-sm btn-warn"
              onClick={() => void store.toggleHandoffDrawer()}
            >
              {t(locale, 'guidanceCopyHandoffBtn')}
            </button>
          )}
        </div>
      </div>

      {/* Error Viewer */}
      {state.errorViewerOpen && inspectedError && (
        <div id="kv-error-viewer" class="kv-error-viewer">
          <div class="kv-error-header">
            <div class="kv-error-meta-group">
              <span class={`badge ${guidance.errorIsPrevious ? 'is-warn' : 'is-danger'}`}>
                {t(locale, guidance.errorIsPrevious ? 'errorBadgePrevious' : 'errorBadgeLatest')}
              </span>
              {inspectedErrorLabel && (
                <span
                  id="kv-error-check-name"
                  class="badge kv-error-check-name"
                  title={
                    inspectedError.command ||
                    inspectedError.summaryHeader ||
                    inspectedErrorLabel
                  }
                >
                  {inspectedErrorLabel}
                </span>
              )}
              {inspectedErrorExitCode !== null && (
                <span class="badge tabular">
                  {t(locale, 'errorMetaExit', { code: inspectedErrorExitCode })}
                </span>
              )}
              {inspectedError.files.length > 0 && (
                <span
                  class="badge kv-error-file-badge"
                  title={inspectedError.files.join(', ')}
                >
                  {t(locale, 'errorMetaFile', { file: inspectedError.files.join(', ') })}
                </span>
              )}
            </div>
            <button
              id="kv-error-close-btn"
              type="button"
              class="btn btn-sm btn-ghost kv-error-close-btn"
              title={t(locale, 'errorViewerCloseTip')}
              onClick={() => store.setErrorViewerOpen(false)}
            >
              <CloseIcon />
            </button>
          </div>
          <pre class="kv-error-excerpt">{inspectedErrorBody}</pre>
        </div>
      )}

      {/* Handoff Brief Drawer */}
      <div
        id="kv-handoff-drawer"
        class={`kv-handoff-drawer ${state.handoffOpen ? '' : 'hidden'}`}
      >
        <div class="kv-handoff-header">
          <div class="kv-badges-row">
            <strong>{t(locale, 'handoffBrief')}</strong>
            {state.handoffBrief?.truncated && (
              <span class="badge is-warn">{t(locale, 'handoffTruncated')}</span>
            )}
          </div>
          <div class="card-actions">
            <button
              id="kv-handoff-refresh-btn"
              type="button"
              class="btn btn-sm"
              disabled={state.handoffLoading}
              title={t(locale, 'handoffRefreshTip')}
              onClick={() => void store.loadHandoffBrief()}
            >
              <RefreshIcon />
              <span>{t(locale, 'refreshBtn')}</span>
            </button>
            <button
              id="kv-handoff-close-btn"
              type="button"
              class="btn btn-sm btn-ghost"
              title={t(locale, 'handoffCloseTip')}
              onClick={() => store.closeHandoffDrawer()}
            >
              <CloseIcon />
            </button>
          </div>
        </div>

        <div class="kv-handoff-warmth">{warmthNotice}</div>

        <div class="kv-handoff-controls">
          <label for="kv-handoff-greeting">{t(locale, 'handoffGreetingLabel')}</label>
          <select
            id="kv-handoff-greeting"
            class="kv-handoff-select"
            value={state.handoffGreeting.mode}
            title={t(locale, 'handoffGreetingTip')}
            onChange={(ev) =>
              store.setHandoffGreetingMode(
                (ev.target as HTMLSelectElement).value as HandoffGreetingMode
              )
            }
          >
            <option value="baby">{t(locale, 'handoffGreetingBaby')}</option>
            <option value="partner">{t(locale, 'handoffGreetingPartner')}</option>
            <option value="wingman">{t(locale, 'handoffGreetingWingman')}</option>
            <option value="none">{t(locale, 'handoffGreetingNone')}</option>
            <option value="custom">{t(locale, 'handoffGreetingCustom')}</option>
          </select>

          {state.handoffGreeting.mode === 'custom' && (
            <input
              id="kv-handoff-greeting-custom"
              type="text"
              class="kv-handoff-input"
              maxLength={24}
              placeholder={t(locale, 'handoffGreetingCustomPlaceholder')}
              title={t(locale, 'handoffGreetingCustomTip')}
              value={state.handoffGreeting.custom}
              onInput={(ev) =>
                store.setHandoffGreetingCustom((ev.target as HTMLInputElement).value)
              }
            />
          )}

          <button
            id="kv-handoff-copy-btn"
            type="button"
            class="btn btn-sm btn-primary"
            disabled={!state.handoffBrief?.markdown}
            title={t(locale, 'handoffCopyTip')}
            onClick={() => void store.copyHandoffBrief()}
          >
            {copyBriefLabel}
          </button>

          <button
            id="kv-handoff-copy-prompt-btn"
            type="button"
            class="btn btn-sm"
            disabled={!state.handoffBrief}
            title={t(locale, 'handoffPromptTip')}
            onClick={() => void store.copyHandoffPrompt()}
          >
            {copyPromptLabel}
          </button>

          <button
            id="kv-handoff-copy-compact-btn"
            type="button"
            class="btn btn-sm"
            disabled={!state.handoffBrief}
            title={t(locale, 'handoffCompactTip')}
            onClick={() => void store.copyCompactCommand()}
          >
            {copyCompactLabel}
          </button>
        </div>

        <pre id="kv-handoff-preview" class="kv-handoff-preview">
          {state.handoffLoading
            ? t(locale, 'handoffGeneratingBody')
            : state.handoffError
              ? t(locale, 'handoffFailBody', { msg: state.handoffError })
              : state.handoffBrief?.markdown || t(locale, 'handoffPlaceholder')}
        </pre>
      </div>

      {/* Prompt Cache TTL Bar (borderless v1.22.17 .ttl-row, hidden when idle) */}
      <div id="kv-ttl-bar" class={`kv-ttl-row ${showTtlBar ? '' : 'hidden'}`}>
        <div class="kv-ttl-head">
          <span class="kv-ttl-label">{t(locale, 'ttlBarLabel')}</span>
          <div class="kv-ttl-head-right">
            <span
              class={`tabular ${
                isTurnActive
                  ? 'ttl-text-info'
                  : ttlRem <= 0
                    ? 'ttl-text-danger'
                    : ttlRem < 60
                      ? 'ttl-text-warn'
                      : 'ttl-text-ok'
              }`}
            >
              {ttlBarText}
            </span>
            <button
              id="kv-warm-now-btn"
              type="button"
              class={`warm-now-btn ${state.warmPending ? 'is-pending' : ''}`}
              disabled={state.warmPending}
              onClick={() => void store.warmCacheNow()}
            >
              {t(locale, state.warmPending ? 'kvWarmPendingBtn' : 'kvWarmNowBtn')}
            </button>
          </div>
        </div>
        <div
          class={`kv-ttl-track ${
            isTurnActive ? 'is-active' : ttlRem <= 0 ? 'is-expired' : ttlRem < 60 ? 'is-expiring' : ''
          }`}
        >
          <div
            class={`kv-ttl-fill ${isTurnActive ? 'is-active' : ttlRem <= 0 ? 'is-cold' : ttlRem < 60 ? 'is-warn' : ''}`}
            style={{ width: `${ttlPct}%` }}
          />
        </div>
      </div>

      {/* Popout Companion Quota Strip (?popout=1) */}
      {state.isPopoutWindow && state.popoutShowQuota && (
        <button
          id="popout-quota-strip"
          type="button"
          class={`popout-quota-strip ${hasPopoutQuota ? '' : 'hidden'}`}
          aria-label={t(locale, 'quotaClickRefreshTip')}
          title={t(locale, 'quotaClickRefreshTip')}
          onClick={() => void store.refreshQuota()}
        >
          <div class="popout-quota-col" data-level={quota5hLevel}>
            <div class="popout-quota-head">
              <span class="popout-quota-label">{t(locale, 'quota5hShort')}</span>
              <span class="popout-quota-val tabular">
                {quota5hPct !== null ? `${quota5hPct}%` : '--'}
                {quota5hPct !== null && quota5hReset > 0
                  ? ` · ${formatQuotaCountdownShort(quota5hReset, quota5hPct, locale)}`
                  : ''}
              </span>
            </div>
            <span class="popout-quota-track">
              <span class="popout-quota-fill" style={{ width: `${quota5hPct ?? 0}%` }} />
            </span>
          </div>
          <div class="popout-quota-col" data-level={quotaWkLevel}>
            <div class="popout-quota-head">
              <span class="popout-quota-label">{t(locale, 'quotaWkShort')}</span>
              <span class="popout-quota-val tabular">
                {quotaWkPct !== null ? `${quotaWkPct}%` : '--'}
                {quotaWkPct !== null && quotaWkReset > 0
                  ? ` · ${formatQuotaCountdownShort(quotaWkReset, quotaWkPct, locale)}`
                  : ''}
              </span>
            </div>
            <span class="popout-quota-track">
              <span class="popout-quota-fill" style={{ width: `${quotaWkPct ?? 0}%` }} />
            </span>
          </div>
        </button>
      )}

      {/* Popout Quick Handoff Bar (?popout=1) */}
      {state.isPopoutWindow && (
        <div id="popout-handoff-bar" class="popout-handoff-bar">
          <div class="popout-handoff-actions">
            <button
              id="popout-copy-prompt-btn"
              type="button"
              class="btn btn-sm btn-primary"
              disabled={Boolean(state.popoutQuickBusyKind)}
              title={t(locale, 'popoutCopyPromptTip')}
              onClick={() => void store.quickCopyPopoutHandoff('prompt')}
            >
              {t(locale, 'popoutCopyPromptBtn')}
            </button>
            <button
              id="popout-copy-brief-btn"
              type="button"
              class="btn btn-sm"
              disabled={Boolean(state.popoutQuickBusyKind)}
              title={t(locale, 'popoutCopyBriefTip')}
              onClick={() => void store.quickCopyPopoutHandoff('brief')}
            >
              {t(locale, 'popoutCopyBriefBtn')}
            </button>
            <button
              id="popout-copy-compact-btn"
              type="button"
              class="btn btn-sm"
              disabled={Boolean(state.popoutQuickBusyKind)}
              title={t(locale, 'popoutCopyCompactTip')}
              onClick={() => void store.quickCopyPopoutHandoff('compact')}
            >
              {t(locale, 'popoutCopyCompactBtn')}
            </button>
          </div>
          <div class="popout-handoff-footer">
            <button
              id="popout-preview-toggle-btn"
              type="button"
              class="popout-preview-toggle"
              aria-expanded={state.handoffOpen}
              onClick={() => void store.toggleHandoffDrawer()}
            >
              {t(locale, state.handoffOpen ? 'popoutPreviewHide' : 'popoutPreviewShow')}
            </button>
            {popoutQuickStatusText && (
              <span id="popout-handoff-status" class="popout-handoff-status" role="status">
                {popoutQuickStatusText}
              </span>
            )}
          </div>
        </div>
      )}

      {/* 4 KPI Strip (v1.22.17 compact cells + separate bust-causes footer) */}
      <div class="kv-kpi-grid">
        <div class="kv-kpi-cell">
          <span class="kv-kpi-label">{t(locale, 'kpiCacheHit')}</span>
          <span id="kv-kpi-hit" class="kv-kpi-value tabular">
            {cacheHitRate}
          </span>
        </div>

        <div class="kv-kpi-cell" title={savingsTitle}>
          <span class="kv-kpi-label">{t(locale, 'kpiGuardSaved')}</span>
          <span id="kv-kpi-saved" class="kv-kpi-value val-ok tabular">
            {savingsPct === null ? '--' : `~${formatTokensCompact(savedTokens)} tok`}
          </span>
          {savingsPct !== null && <span class="kv-kpi-sub tabular">{savingsPct}%</span>}
        </div>

        <div class="kv-kpi-cell">
          <span class="kv-kpi-label">{t(locale, 'kpiCacheBusts')}</span>
          <span id="kv-kpi-busts" class="kv-kpi-value tabular">
            {cacheBustCount}
          </span>
        </div>

        <div class="kv-kpi-cell">
          <span class="kv-kpi-label">{t(locale, 'kpiRePrefillWaste')}</span>
          <span id="kv-kpi-waste" class="kv-kpi-value tabular">
            {rePrefillWaste}
          </span>
        </div>
      </div>

      <div id="kv-bust-causes" class="bust-causes" data-popout-hide="true">
        {bustReasonText}
      </div>

      {/* Composition & Recent Turns */}
      <div class="kv-subgrid" data-popout-hide="true">
        {compTotal > 0 && (
          <>
            <div class="kv-ttl-head">
              <strong>{t(locale, 'compTitle')}</strong>
            </div>
            <div class="kv-comp-bar">
              {COMP_SEGMENTS.map((seg) => {
                const val = Number(compBreakdown[seg.key] ?? 0);
                if (val <= 0) return null;
                const w = Math.max(2, Math.round((val / compTotal) * 100));
                return (
                  <div
                    key={seg.key}
                    class={`kv-comp-seg-${seg.key}`}
                    style={{ width: `${w}%` }}
                    title={`${seg.label}: ${formatTokensCompact(val)}`}
                  />
                );
              })}
            </div>
            <div class="kv-comp-legend">
              {COMP_SEGMENTS.map((seg) => {
                const val = Number(compBreakdown[seg.key] ?? 0);
                if (val <= 0) return null;
                return (
                  <span key={seg.key} class="kv-comp-legend-item tabular">
                    <span class={`kv-comp-dot kv-comp-seg-${seg.key}`} aria-hidden="true" />
                    <span>
                      {seg.label} {formatTokensCompact(val)}
                    </span>
                  </span>
                );
              })}
            </div>
          </>
        )}

        {turns.length > 0 && (
          <div>
            <div class="kv-ttl-head">
              <strong id="kv-turns-count" class="tabular">
                {t(locale, 'recentTurnsSub', { n: Math.min(turns.length, 24) })}
              </strong>
              <span>{t(locale, state.palette === 'sakura' ? 'turnsLegendSakura' : 'turnsLegend')}</span>
            </div>
            <div class="kv-turns-strip">
              {turns.slice(-24).map((turn, idx) => {
                const hit = Math.max(0, Math.min(100, Math.round(turn.cacheHitPct ?? 0)));
                const cls = turn.busted
                  ? 'kv-turn-bar is-bust'
                  : hit >= 85
                    ? 'kv-turn-bar'
                    : 'kv-turn-bar is-mid';
                return (
                  <div
                    key={idx}
                    class={cls}
                    style={{ height: `${Math.max(18, hit)}%` }}
                    title={`Turn ${idx + 1}: ${hit}%`}
                  />
                );
              })}
            </div>
          </div>
        )}
      </div>
    </section>
  );
}
