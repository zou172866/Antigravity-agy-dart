import type { JSX } from 'preact';
import { useEffect, useState } from 'preact/hooks';
import { t, type Locale } from '../../shared/i18n';

export const KEEPALIVE_INTERVAL_PRESETS = [0, 240, 540, 900] as const;

export function formatKeepaliveIntervalShort(intervalSec: number): string {
  if (!Number.isFinite(intervalSec) || intervalSec <= 0) return '';
  if (intervalSec % 60 === 0) return `${Math.round(intervalSec / 60)}m`;
  return `${Math.round(intervalSec)}s`;
}

function parseStrictIntInRange(raw: string, min: number, max: number): number | null {
  const trimmed = raw.trim();
  if (!/^\d+$/.test(trimmed)) return null;
  const n = Number(trimmed);
  if (!Number.isInteger(n) || n < min || n > max) return null;
  return n;
}

interface KeepaliveControlsProps {
  locale: Locale;
  idPrefix: string;
  countTitle: string;
  countPresets: readonly number[];
  currentCount: number;
  currentIntervalSec: number;
  disabled?: boolean;
  onApplyCount: (count: number) => void;
  onApplyInterval: (intervalSec: number) => void;
}

export function KeepaliveControls({
  locale,
  idPrefix,
  countTitle,
  countPresets,
  currentCount,
  currentIntervalSec,
  disabled = false,
  onApplyCount,
  onApplyInterval,
}: KeepaliveControlsProps): JSX.Element {
  const [countDraft, setCountDraft] = useState(currentCount >= 1 ? String(currentCount) : '');
  const [intervalDraft, setIntervalDraft] = useState(
    currentIntervalSec >= 60 ? String(Math.round(currentIntervalSec / 60)) : ''
  );

  useEffect(() => {
    setCountDraft(currentCount >= 1 ? String(currentCount) : '');
  }, [currentCount]);

  useEffect(() => {
    setIntervalDraft(currentIntervalSec >= 60 ? String(Math.round(currentIntervalSec / 60)) : '');
  }, [currentIntervalSec]);

  const parsedCount = parseStrictIntInRange(countDraft, 1, 20);
  const parsedIntervalMin = parseStrictIntInRange(intervalDraft, 1, 60);

  return (
    <>
      <div class="fold-section-title">{countTitle}</div>
      <div class="theme-mode-row">
        {countPresets.map((count) => (
          <button
            key={count}
            type="button"
            disabled={disabled}
            class={`appearance-option ${currentCount === count ? 'is-active' : ''}`}
            onClick={() => onApplyCount(count)}
          >
            {count}×
          </button>
        ))}
      </div>
      <div class="keepalive-custom-row">
        <input
          id={`${idPrefix}-count-input`}
          type="number"
          min={1}
          max={20}
          step={1}
          inputMode="numeric"
          disabled={disabled}
          class="keepalive-num-input"
          placeholder={t(locale, 'kvKeepaliveCustomCountPlaceholder')}
          aria-label={countTitle}
          value={countDraft}
          onInput={(ev) => setCountDraft((ev.target as HTMLInputElement).value)}
          onKeyDown={(ev) => {
            if (ev.key === 'Enter' && parsedCount !== null && !disabled) {
              ev.preventDefault();
              onApplyCount(parsedCount);
            }
          }}
        />
        <button
          id={`${idPrefix}-count-apply`}
          type="button"
          class="appearance-option keepalive-apply-btn"
          disabled={disabled || parsedCount === null}
          onClick={() => {
            if (parsedCount !== null) onApplyCount(parsedCount);
          }}
        >
          {t(locale, 'kvKeepaliveApplyBtn')}
        </button>
      </div>

      <div class="fold-section-title">{t(locale, 'kvKeepaliveIntervalTitle')}</div>
      <div class="theme-mode-row">
        {KEEPALIVE_INTERVAL_PRESETS.map((sec) => {
          const isActive =
            sec === 0 ? currentIntervalSec <= 0 : currentIntervalSec === sec;
          const label = sec === 0 ? t(locale, 'kvKeepaliveIntervalAuto') : `${sec / 60}m`;
          return (
            <button
              key={sec}
              type="button"
              disabled={disabled}
              class={`appearance-option ${isActive ? 'is-active' : ''}`}
              onClick={() => onApplyInterval(sec)}
            >
              {label}
            </button>
          );
        })}
      </div>
      <div class="keepalive-custom-row">
        <input
          id={`${idPrefix}-interval-input`}
          type="number"
          min={1}
          max={60}
          step={1}
          inputMode="numeric"
          disabled={disabled}
          class="keepalive-num-input"
          placeholder={t(locale, 'kvKeepaliveCustomIntervalPlaceholder')}
          aria-label={t(locale, 'kvKeepaliveIntervalTitle')}
          value={intervalDraft}
          onInput={(ev) => setIntervalDraft((ev.target as HTMLInputElement).value)}
          onKeyDown={(ev) => {
            if (ev.key === 'Enter' && parsedIntervalMin !== null && !disabled) {
              ev.preventDefault();
              onApplyInterval(parsedIntervalMin * 60);
            }
          }}
        />
        <button
          id={`${idPrefix}-interval-apply`}
          type="button"
          class="appearance-option keepalive-apply-btn"
          disabled={disabled || parsedIntervalMin === null}
          onClick={() => {
            if (parsedIntervalMin !== null) onApplyInterval(parsedIntervalMin * 60);
          }}
        >
          {t(locale, 'kvKeepaliveApplyBtn')}
        </button>
      </div>
    </>
  );
}
