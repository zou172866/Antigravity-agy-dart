import type { JSX } from 'preact';
import type {
  LeasePhase,
  RemoteNotifyChannel,
  WatchdogSessionStatus,
} from '../../generated/api-contract';
import { t, type I18nKey, type Locale } from '../../shared/i18n';
import { fmtSec, formatBytes } from '../format';
import {
  ALL_REMOTE_NOTIFY_EVENTS,
  type DashboardState,
  type DashboardStore,
  type RemoteNotifyEventKey,
} from '../store';

interface WatchdogBandProps {
  state: DashboardState;
  store: DashboardStore;
}

interface OptionalWatchdogSessionFields {
  bucket?: string;
  transcriptGrowing?: boolean;
  diagnosis?: {
    label?: string;
    labelZh?: string;
    tips?: string[];
    tipsZh?: string[];
  };
}

interface OptionalWatchdogFields {
  desktopNotifyEnabled?: boolean;
  sleepGuard?: { triggeredCount?: number };
}

const BUCKET_KEYS: Record<string, I18nKey> = {
  llm_low_ctx: 'wdBucketLlmLow',
  llm_high_ctx: 'wdBucketLlmHigh',
  llm_compact: 'wdBucketLlmCompact',
  llm_multimodal_high_ctx: 'wdBucketLlmMedia',
  llm_reasoning: 'wdBucketLlmReasoning',
  llm_ultra_high_ctx: 'wdBucketLlmUltraHigh',
  llm_reasoning_compound: 'wdBucketLlmCompound',
  subagent_llm: 'wdBucketSubagentLlm',
  tool_sync_cmd: 'wdBucketToolCmd',
  tool_mcp_long: 'wdBucketToolMcpLong',
  tool_mcp_fast: 'wdBucketToolMcpFast',
  tool_read: 'wdBucketToolRead',
  tool_host: 'wdBucketToolHost',
  subagent_bg: 'wdBucketBg',
};

const CHANNEL_LABEL_KEYS: Record<RemoteNotifyChannel, I18nKey> = {
  webhook: 'rnChannelWebhook',
  telegram: 'rnChannelTelegram',
  feishu: 'rnChannelFeishu',
  dingtalk: 'rnChannelDingtalk',
  bark: 'rnChannelBark',
  ntfy: 'rnChannelNtfy',
};

const EVENT_LABEL_KEYS: Record<RemoteNotifyEventKey, I18nKey> = {
  stall: 'rnEventStall',
  safety_monitor: 'rnEventSafety',
  watermark_critical: 'rnEventWatermark',
  keepalive_exhausted: 'rnEventKeepalive',
};

function phaseLabel(locale: Locale, phase: LeasePhase): string {
  switch (phase) {
    case 'LLM_INFLIGHT':
      return t(locale, 'wdPhaseLlm');
    case 'TOOL_RUNNING':
      return t(locale, 'wdPhaseTool');
    case 'SUBAGENT_BG':
      return t(locale, 'wdPhaseBg');
    case 'IDLE':
    default:
      return t(locale, 'wdPhaseIdle');
  }
}

function pickCurrentSession(
  sessions: WatchdogSessionStatus[],
  activeConvId: string
): WatchdogSessionStatus | null {
  if (sessions.length === 0) return null;
  if (activeConvId) {
    const exact = sessions.find((s) => s.conversationId === activeConvId);
    if (exact) return exact;
  }
  const alerting = sessions.find((s) => s.severity === 'stalled' || s.severity === 'suspect');
  if (alerting) return alerting;
  const active = sessions.find((s) => s.phase !== 'IDLE');
  if (active) return active;
  return sessions[0] ?? null;
}

export function WatchdogBand({ state, store }: WatchdogBandProps): JSX.Element {
  const { locale } = state;
  const wd = state.watchdog;
  const wdExtra = wd as (typeof wd & OptionalWatchdogFields) | null;
  const guardEnabled = state.watchdogGuardOverride ?? (wd ? wd.enabled : true);
  const desktopNotifyEnabled =
    wdExtra?.desktopNotifyEnabled !== undefined
      ? wdExtra.desktopNotifyEnabled
      : state.watchdogDesktopNotify;

  const sessions = wd?.sessions ?? [];
  const activeConvId =
    (!state.autoFollow && state.lockedConversationId) ||
    state.island?.activeConversationId ||
    state.stats?.sessionId ||
    '';
  const cur = guardEnabled ? pickCurrentSession(sessions, activeConvId) : null;
  const log = guardEnabled && activeConvId && wd?.taskLogAlert?.conversationId === activeConvId
    ? wd.taskLogAlert
    : null;
  const curExtra = cur as (WatchdogSessionStatus & OptionalWatchdogSessionFields) | null;

  const isIdle = !cur || cur.phase === 'IDLE';
  const severity = cur?.severity ?? 'idle';
  const sep = locale === 'zh' ? '：' : ': ';

  let sevBadgeClass = 'badge is-ok';
  let sevBadgeText = t(locale, 'wdSevIdle');
  if (!guardEnabled) {
    sevBadgeClass = 'badge';
    sevBadgeText = t(locale, 'wdSevOff');
  } else if (!isIdle && cur) {
    if (severity === 'stalled') {
      sevBadgeClass = 'badge is-danger';
      sevBadgeText = t(locale, 'wdSevStalled');
    } else if (severity === 'suspect') {
      sevBadgeClass = 'badge is-warn';
      sevBadgeText = t(locale, 'wdSevSuspect');
    } else if (severity === 'snoozed') {
      sevBadgeClass = 'badge is-accent';
      sevBadgeText = t(locale, 'wdSevSnoozed');
    } else {
      sevBadgeClass = 'badge is-ok';
      sevBadgeText = t(locale, 'wdSevActive');
    }
  }

  const silentSec = Math.max(0, Math.round(cur?.silentSec ?? 0));
  const stalledSec = Math.max(0, Math.round(cur?.stalledSec ?? 0));
  const suspectSec = Math.max(
    5,
    Math.round(cur?.suspectSec ?? (stalledSec > 0 ? stalledSec * 0.6 : 60))
  );
  const timerPct = stalledSec > 0 ? Math.max(0, Math.min(100, (silentSec / stalledSec) * 100)) : 0;

  const showRescue =
    guardEnabled &&
    Boolean(cur && cur.phase !== 'IDLE' && (severity === 'suspect' || severity === 'stalled'));
  const rescueCauseTitle =
    curExtra?.diagnosis && (locale === 'zh' ? curExtra.diagnosis.labelZh : curExtra.diagnosis.label)
      ? (locale === 'zh' ? curExtra.diagnosis.labelZh : curExtra.diagnosis.label) ?? ''
      : cur
        ? phaseLabel(locale, cur.phase)
        : t(locale, 'wdDefaultCauseLabel');
  const rescueTipsRaw =
    curExtra?.diagnosis &&
    (locale === 'zh' ? curExtra.diagnosis.tipsZh : curExtra.diagnosis.tips)
      ? ((locale === 'zh' ? curExtra.diagnosis.tipsZh : curExtra.diagnosis.tips) ?? [])
      : [t(locale, 'wdDefaultTipCheck'), t(locale, 'wdDefaultTipCompact')];
  const rescueTips = rescueTipsRaw.slice(0, 2);

  const otherAlerting = guardEnabled
    ? sessions.filter(
        (s) =>
          s.conversationId !== cur?.conversationId &&
          (s.severity === 'stalled' || s.severity === 'suspect')
      )
    : [];

  const switcherSessions = sessions.filter((s) => !s.isSubagent).slice(0, 8);
  const showSwitcher =
    switcherSessions.length >= 2 ||
    (switcherSessions.length >= 1 &&
      switcherSessions.some((s) => s.conversationId !== activeConvId));

  const rn = state.remoteNotify;
  const rnStatusText = !rn.enabled
    ? t(locale, 'rnStatusOff')
    : rn.circuitRetryInSec > 0
      ? t(locale, 'rnStatusCircuitOpen', { s: rn.circuitRetryInSec })
      : !rn.configured
        ? t(locale, 'rnStatusUnconfigured')
        : t(locale, 'rnStatusOn', { ch: t(locale, CHANNEL_LABEL_KEYS[rn.channel]) });
  const rnStatusCls = !rn.enabled
    ? 'badge'
    : rn.circuitRetryInSec > 0 || !rn.configured
      ? 'badge is-warn'
      : 'badge is-ok';

  const ch = rn.channel;
  const showUrlRow = ch !== 'telegram';
  const showTargetRow = ch === 'telegram' || ch === 'ntfy';

  return (
    <section
      id="watchdog-card"
      data-band="watchdog"
      class="card"
      data-popout-hide="true"
    >
      <div class="card-head">
        <div class="card-title-group">
          <h2 class="card-title">{t(locale, 'wdCardTitle')}</h2>
        </div>
        <div class="card-actions">
          <button
            id="wd-notify-btn"
            type="button"
            class={`toggle-chip ${desktopNotifyEnabled ? 'is-on' : ''}`}
            data-enabled={desktopNotifyEnabled ? '1' : '0'}
            aria-pressed={desktopNotifyEnabled}
            title={t(locale, 'wdNotifyTip')}
            onClick={() => void store.toggleWatchdogDesktopNotify()}
          >
            {t(locale, 'wdNotifyLabel')}
            {sep}
            {t(locale, desktopNotifyEnabled ? 'stateOn' : 'stateOff')}
          </button>
          <button
            id="wd-enable-btn"
            type="button"
            class={`toggle-chip ${guardEnabled ? 'is-on' : ''}`}
            data-enabled={guardEnabled ? '1' : '0'}
            aria-pressed={guardEnabled}
            title={t(locale, 'wdEnableTip')}
            onClick={() => void store.toggleWatchdogGuard()}
          >
            {t(locale, 'wdEnableLabel')}
            {sep}
            {t(locale, guardEnabled ? 'stateOn' : 'stateOff')}
          </button>
        </div>
      </div>

      <div class="meta-strip">
        <span id="wd-severity-badge" class={sevBadgeClass}>
          {sevBadgeText}
        </span>
        {(!guardEnabled || isIdle) && (
          <span id="wd-status-hint" class="wd-status-hint">
            {!guardEnabled
              ? t(locale, 'wdHintOff')
              : cur?.subphase === 'stopped_bg_pending'
                ? t(locale, 'wdHintIdleBg')
                : t(locale, 'wdHintIdle')}
          </span>
        )}
        {guardEnabled && !isIdle && cur && (
          <>
            <span
              id="wd-phase-badge"
              class={`badge ${cur.phase === 'SUBAGENT_BG' ? 'is-accent' : ''}`}
            >
              {phaseLabel(locale, cur.phase)}
            </span>
            <span
              id="wd-bucket-badge"
              class="badge"
              title={[cur.workspaceLabel, cur.convTitle, cur.conversationId]
                .filter(Boolean)
                .join(' · ')}
            >
              {(() => {
                const bk = curExtra?.bucket ? BUCKET_KEYS[curExtra.bucket] : undefined;
                return bk ? t(locale, bk) : cur.subphase || cur.phase;
              })()}
              {cur.contextTokens > 0 ? ` · ${Math.round(cur.contextTokens / 1000)}k` : ''}
              {cur.isSubagent ? ` · ${t(locale, 'wdSubagentTag')}` : ''}
            </span>
            {cur.activeTool && (
              <span
                id="wd-tool-badge"
                class="badge is-accent"
                title={cur.activeToolSummary || cur.activeTool}
              >
                {cur.activeTool}
                {cur.activeToolSummary ? `: ${cur.activeToolSummary.slice(0, 42)}` : ''}
              </span>
            )}
          </>
        )}
        {guardEnabled && curExtra?.transcriptGrowing && (
          <span id="wd-meta-extra" class="badge is-ok">
            {t(locale, 'wdTranscriptGrowing')}
          </span>
        )}
        {guardEnabled && !curExtra?.transcriptGrowing && (wdExtra?.sleepGuard?.triggeredCount ?? 0) > 0 && (
          <span id="wd-meta-extra" class="badge is-accent">
            {t(locale, 'wdSleepGuardTag')}
          </span>
        )}
      </div>

      {log && (
        <div
          id="wd-task-log"
          role="status"
          class={`wd-rescue-box ${log.severity === 'critical' ? 'is-stalled' : ''}`}
        >
          <div class="wd-cause-title">
            {t(locale, log.state === 'growing' ? 'wdLogGrowing' : 'wdLogRewritten', {
              file: log.fileName,
              size: formatBytes(log.sizeBytes),
            })}
          </div>
          <span class="wd-status-hint">{t(locale, 'wdLogHint')}</span>
        </div>
      )}

      {guardEnabled && !isIdle && stalledSec > 0 && (
        <div id="wd-timer-row" class="kv-ttl-box">
          <div class="kv-ttl-head">
            <span id="wd-timer-label">{t(locale, 'wdSilenceLabel')}</span>
            <span
              id="wd-timer-text"
              class={`tabular ${
                severity === 'stalled'
                  ? 'val-danger'
                  : severity === 'suspect'
                    ? 'val-warn'
                    : 'val-ok'
              }`}
            >
              {t(locale, 'wdTimerFmt', {
                silent: fmtSec(silentSec),
                thresh: fmtSec(stalledSec),
                warn: fmtSec(suspectSec),
              })}
            </span>
          </div>
          <div id="wd-bar-track" class="kv-ttl-track">
            <div
              id="wd-bar-fill"
              class={`kv-ttl-fill ${
                severity === 'stalled' ? 'is-danger' : severity === 'suspect' ? 'is-warn' : ''
              }`}
              style={{ width: `${timerPct.toFixed(1)}%` }}
            />
          </div>
        </div>
      )}

      {showRescue && cur && (
        <div
          id="wd-rescue-box"
          class={`wd-rescue-box ${severity === 'stalled' ? 'is-stalled' : ''}`}
        >
          <div id="wd-cause-title" class="wd-cause-title">
            {severity === 'stalled' ? '!' : '~'} {rescueCauseTitle}
          </div>
          <ol id="wd-tips-list" class="wd-tips-list">
            {rescueTips.map((tip, idx) => (
              <li key={idx}>{tip}</li>
            ))}
          </ol>
          <div class="wd-actions-row">
            <button
              id="wd-copy-rescue-btn"
              type="button"
              class="btn btn-primary btn-sm"
              onClick={() => void store.copyWatchdogRescueBrief()}
            >
              {state.watchdogCopyStatus === 'copied'
                ? t(locale, 'copiedBtn')
                : state.watchdogCopyStatus === 'error'
                  ? t(locale, 'copyFailedBtn')
                  : t(locale, 'wdCopyRescueBtn')}
            </button>
            <button
              id="wd-open-rescue-btn"
              type="button"
              class="btn btn-sm"
              onClick={() => void store.openWatchdogRescueDrawer()}
            >
              {t(locale, 'wdViewBriefBtn')}
            </button>
            <button
              id="wd-snooze-btn"
              type="button"
              class="btn btn-ghost btn-sm"
              onClick={() => void store.snoozeWatchdog(cur.conversationId)}
            >
              {t(locale, 'wdSnoozeBtn')}
            </button>
            <button
              id="wd-clear-btn"
              type="button"
              class="btn btn-ghost btn-sm"
              onClick={() => void store.markWatchdogIdle(cur.conversationId)}
            >
              {t(locale, 'wdMarkIdleBtn')}
            </button>
          </div>
        </div>
      )}

      {otherAlerting.length > 0 && (
        <div id="wd-other-alerts" class="wd-other-alerts">
          <span>{t(locale, 'wdOtherAlertPrefix')}</span>
          {otherAlerting.map((s) => {
            const label =
              [s.workspaceLabel, s.convTitle].filter(Boolean).join(' · ') ||
              s.conversationId.slice(0, 8);
            const sevLabel = t(locale, s.severity === 'stalled' ? 'wdSevStalled' : 'wdSevSuspect');
            return (
              <button
                key={s.conversationId}
                type="button"
                class={`badge ${s.severity === 'stalled' ? 'is-danger' : 'is-warn'}`}
                title={s.conversationId}
                onClick={() => void store.selectWatchdogSession(s.conversationId)}
              >
                {label}: {sevLabel} {fmtSec(s.silentSec)}
              </button>
            );
          })}
        </div>
      )}

      {showSwitcher && (
        <div id="wd-session-switcher" class="wd-session-switcher">
          <span>{t(locale, 'wdSessionsPrefix')}</span>
          {switcherSessions.map((s) => {
            const isCurrent = s.conversationId === activeConvId;
            const label =
              [s.workspaceLabel, s.convTitle].filter(Boolean).join(' · ') ||
              s.conversationId.slice(0, 8);
            const ctxK = s.contextTokens >= 1000 ? ` · ${Math.round(s.contextTokens / 1000)}k` : '';
            const toneCls =
              s.severity === 'stalled'
                ? 'is-danger'
                : s.severity === 'suspect'
                  ? 'is-warn'
                  : s.phase !== 'IDLE'
                    ? 'is-info'
                    : '';
            return (
              <button
                key={s.conversationId}
                type="button"
                class={`wd-session-pill ${toneCls} ${isCurrent ? 'is-current' : ''}`}
                aria-current={isCurrent ? 'true' : undefined}
                title={t(locale, isCurrent ? 'wdCurrentSessionTip' : 'wdJumpTip', {
                  id: s.conversationId,
                })}
                onClick={() => void store.selectWatchdogSession(s.conversationId)}
              >
                <span class="truncate">
                  {label}
                  {ctxK}
                </span>
              </button>
            );
          })}
        </div>
      )}

      <details id="remote-notify-details" class="rn-details">
        <summary class="rn-summary">
          <span class="rn-summary-left">
            <svg class="accordion-chevron" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true">
              <path stroke-linecap="round" stroke-linejoin="round" d="M9 5l7 7-7 7" />
            </svg>
            <span class="rn-title">{t(locale, 'rnDetailsTitle')}</span>
          </span>
          <span class="rn-summary-right">
            {rn.envLocked && (
              <span id="rn-override-badge" class="badge is-warn">
                {t(locale, 'rnEnvLockedBadge')}
              </span>
            )}
            <span id="rn-status-pill" class={rnStatusCls}>
              {rnStatusText}
            </span>
          </span>
        </summary>

        <div class="rn-body">
          <div class="rn-row">
            <button
              id="rn-enable-btn"
              type="button"
              class={`toggle-chip ${rn.enabled ? 'is-on' : ''}`}
              data-enabled={rn.enabled ? '1' : '0'}
              aria-pressed={rn.enabled}
              disabled={rn.envLocked}
              onClick={() => store.toggleRemoteNotifyEnabled()}
            >
              {t(locale, 'rnEnableLabel')}
              {sep}
              {t(locale, rn.enabled ? 'stateOn' : 'stateOff')}
            </button>

            <label class="rn-inline-field">
              <span class="rn-field-label">{t(locale, 'rnChannelLabel')}</span>
              <select
                id="rn-channel-select"
                class="cutoff-select"
                value={rn.channel}
                disabled={rn.envLocked}
                onChange={(ev) =>
                  store.setRemoteNotifyChannel(
                    (ev.target as HTMLSelectElement).value as RemoteNotifyChannel
                  )
                }
              >
                <option value="webhook">{t(locale, 'rnChannelWebhook')}</option>
                <option value="telegram">{t(locale, 'rnChannelTelegram')}</option>
                <option value="feishu">{t(locale, 'rnChannelFeishu')}</option>
                <option value="dingtalk">{t(locale, 'rnChannelDingtalk')}</option>
                <option value="bark">{t(locale, 'rnChannelBark')}</option>
                <option value="ntfy">{t(locale, 'rnChannelNtfy')}</option>
              </select>
            </label>

            <label class="rn-inline-field">
              <span class="rn-field-label">{t(locale, 'rnCooldownLabel')}</span>
              <input
                id="rn-cooldown-input"
                type="number"
                min={30}
                max={3600}
                step={10}
                class="cutoff-num-input rn-num-input"
                value={String(rn.cooldownSec)}
                disabled={rn.envLocked}
                onInput={(ev) =>
                  store.setRemoteNotifyCooldown(Number((ev.target as HTMLInputElement).value || 300))
                }
              />
            </label>
          </div>

          {showUrlRow && (
            <div id="rn-url-row" class="rn-field-block">
              <div class="rn-field-head">
                <label for="rn-url-input" id="rn-url-label" class="rn-field-label">
                  {t(locale, ch === 'bark' || ch === 'ntfy' ? 'rnUrlServerLabel' : 'rnUrlLabel')}
                </label>
                <span class="rn-field-head-right">
                  {rn.urlHint && (
                    <span id="rn-url-hint" class="rn-saved-hint">
                      {rn.urlHint}
                    </span>
                  )}
                  {rn.urlHint && !rn.envLocked && (
                    <button
                      id="rn-url-clear-btn"
                      type="button"
                      class="btn btn-ghost btn-xs"
                      onClick={() => store.clearRemoteNotifyUrl()}
                    >
                      {t(locale, 'rnClearBtn')}
                    </button>
                  )}
                </span>
              </div>
              <input
                id="rn-url-input"
                type="url"
                autocomplete="off"
                spellcheck={false}
                class="text-input rn-input"
                placeholder={t(
                  locale,
                  ch === 'bark'
                    ? 'rnUrlBarkPlaceholder'
                    : ch === 'ntfy'
                      ? 'rnUrlNtfyPlaceholder'
                      : 'rnUrlPlaceholder'
                )}
                value={rn.urlInput}
                disabled={rn.envLocked}
                onInput={(ev) =>
                  store.setRemoteNotifyField('urlInput', (ev.target as HTMLInputElement).value)
                }
              />
            </div>
          )}

          <div id="rn-token-row" class="rn-field-block">
            <div class="rn-field-head">
              <label for="rn-token-input" id="rn-token-label" class="rn-field-label">
                {t(
                  locale,
                  ch === 'telegram'
                    ? 'rnTokenBotLabel'
                    : ch === 'bark'
                      ? 'rnTokenBarkLabel'
                      : ch === 'ntfy'
                        ? 'rnTokenBearerLabel'
                        : 'rnTokenSecretLabel'
                )}
              </label>
              <span class="rn-field-head-right">
                {rn.hasToken && (
                  <span id="rn-token-saved" class="rn-saved-hint">
                    {t(locale, 'rnTokenSavedHint')}
                  </span>
                )}
                {rn.hasToken && !rn.envLocked && (
                  <button
                    id="rn-token-clear-btn"
                    type="button"
                    class="btn btn-ghost btn-xs"
                    onClick={() => store.clearRemoteNotifyToken()}
                  >
                    {t(locale, 'rnClearBtn')}
                  </button>
                )}
              </span>
            </div>
            <input
              id="rn-token-input"
              type="password"
              autocomplete="off"
              spellcheck={false}
              class="text-input rn-input"
              placeholder={t(locale, 'rnTokenPlaceholder')}
              value={rn.tokenInput}
              disabled={rn.envLocked}
              onInput={(ev) =>
                store.setRemoteNotifyField('tokenInput', (ev.target as HTMLInputElement).value)
              }
            />
          </div>

          {showTargetRow && (
            <div id="rn-target-row" class="rn-field-block">
              <div class="rn-field-head">
                <label for="rn-target-input" id="rn-target-label" class="rn-field-label">
                  {t(locale, ch === 'ntfy' ? 'rnTargetTopicLabel' : 'rnTargetChatLabel')}
                </label>
                {rn.targetHint && (
                  <span id="rn-target-hint" class="rn-saved-hint">
                    {rn.targetHint}
                  </span>
                )}
              </div>
              <input
                id="rn-target-input"
                type="text"
                autocomplete="off"
                spellcheck={false}
                class="text-input rn-input"
                placeholder={t(
                  locale,
                  ch === 'ntfy' ? 'rnTargetTopicPlaceholder' : 'rnTargetChatPlaceholder'
                )}
                value={rn.targetInput}
                disabled={rn.envLocked}
                onInput={(ev) =>
                  store.setRemoteNotifyField('targetInput', (ev.target as HTMLInputElement).value)
                }
              />
            </div>
          )}

          <div class="rn-field-block">
            <span class="rn-field-label">{t(locale, 'rnEventsLabel')}</span>
            <div class="chip-group">
              {ALL_REMOTE_NOTIFY_EVENTS.map((evKey) => {
                const active = rn.events.includes(evKey);
                return (
                  <button
                    key={evKey}
                    id={`rn-ev-${evKey}`}
                    type="button"
                    class={`toggle-chip ${active ? 'is-on' : ''}`}
                    data-enabled={active ? '1' : '0'}
                    aria-pressed={active}
                    disabled={rn.envLocked}
                    onClick={() => store.toggleRemoteNotifyEvent(evKey)}
                  >
                    <span class="toggle-chip-dot" aria-hidden="true" />
                    <span>{t(locale, EVENT_LABEL_KEYS[evKey])}</span>
                  </button>
                );
              })}
            </div>
          </div>

          <div class="rn-actions-row">
            <button
              id="rn-save-btn"
              type="button"
              class="btn btn-primary btn-sm"
              disabled={rn.envLocked || rn.saving}
              onClick={() => void store.saveRemoteNotify()}
            >
              {t(locale, 'rnSaveBtn')}
            </button>
            <button
              id="rn-test-btn"
              type="button"
              class="btn btn-sm"
              disabled={rn.testing}
              onClick={() => void store.testRemoteNotify()}
            >
              {t(locale, rn.testing ? 'rnTestingBtn' : 'rnTestBtn')}
            </button>
          </div>

          {rn.statusMsg && (
            <div
              id="rn-status-msg"
              class={`rn-status-msg ${
                rn.statusKind === 'ok' ? 'is-ok' : rn.statusKind === 'err' ? 'is-err' : ''
              }`}
              role="status"
            >
              {rn.statusMsg}
            </div>
          )}

          <div class="footnote">{t(locale, 'rnPrivacyHint')}</div>
        </div>
      </details>
    </section>
  );
}
