import type { DBStats, QuotaBucket, UILocale } from '../generated/api-contract';
import { t } from '../shared/i18n';

export type QuotaLevel = 'ok' | 'warn' | 'critical';

export function resolveSavingsPct(stats: DBStats | undefined): number | null {
  // Guard hits and partial reads can have calls without a comparable output size.
  if (stats && stats.totalRawBytes > 0 && Number.isFinite(stats.savingsPercent)) {
    return Math.max(0, Math.min(100, stats.savingsPercent));
  }
  return null;
}

export function resolveQuotaBucketPct(bucket: QuotaBucket | null | undefined): number | null {
  if (!bucket || bucket.disabled) return null;
  if (typeof bucket.remainingPct !== 'number' || !Number.isFinite(bucket.remainingPct)) {
    return null;
  }
  return Math.max(0, Math.min(100, Math.round(bucket.remainingPct)));
}

export function resolveQuotaBucketLevel(bucket: QuotaBucket | null | undefined): QuotaLevel {
  if (!bucket || bucket.disabled) return 'ok';
  const raw = String(bucket.level ?? '').trim().toLowerCase();
  if (raw === 'critical' || raw === 'danger') return 'critical';
  if (raw === 'warn' || raw === 'warning') return 'warn';
  if (raw === 'ok') return 'ok';
  const pct = resolveQuotaBucketPct(bucket);
  if (pct === null) return 'ok';
  if (pct <= 5) return 'critical';
  if (pct <= 20) return 'warn';
  return 'ok';
}

export function combineQuotaLevels(a: QuotaLevel, b: QuotaLevel): QuotaLevel {
  if (a === 'critical' || b === 'critical') return 'critical';
  if (a === 'warn' || b === 'warn') return 'warn';
  return 'ok';
}

export function formatBytes(bytes: number): string {
  const b = Number(bytes || 0);
  if (!Number.isFinite(b) || b <= 0) return '0 B';
  if (b < 1024) return `${b} B`;
  if (b < 1024 * 1024) return `${(b / 1024).toFixed(1)} KB`;
  return `${(b / (1024 * 1024)).toFixed(2)} MB`;
}

export function fmtSec(sec: number): string {
  const s = Math.max(0, Math.round(Number(sec || 0)));
  if (s < 60) return `${s}s`;
  const m = Math.floor(s / 60);
  const rem = s % 60;
  return rem === 0 ? `${m}m` : `${m}m${rem}s`;
}

export function formatTokensCompact(tokens: number): string {
  const tok = Math.max(0, Math.round(Number(tokens || 0)));
  if (tok >= 1000) return `${Math.round(tok / 1000)}k`;
  return String(tok);
}

export function readMetaVersion(doc: Document | null = typeof document !== 'undefined' ? document : null): string {
  const raw = doc?.querySelector('meta[name="agy-dart-version"]')?.getAttribute('content')?.trim() ?? '';
  if (!raw || raw === '__AGY_DART_VERSION__') return '--';
  return raw.startsWith('v') ? raw : `v${raw}`;
}

export function formatQuotaAgo(fetchedAtMs: number, locale: UILocale, nowMs = Date.now()): string {
  if (!Number.isFinite(fetchedAtMs) || fetchedAtMs <= 0) return '';
  const diffSec = Math.max(0, Math.floor((nowMs - fetchedAtMs) / 1000));
  if (diffSec < 60) return t(locale, 'quotaJustNow');
  const mins = Math.floor(diffSec / 60);
  if (mins < 60) return t(locale, 'quotaMinsAgo', { m: mins });
  return t(locale, 'quotaHoursAgo', { h: Math.floor(mins / 60) });
}

export function formatQuotaCountdownShort(resetAtMs: number, remainingPct: number, locale: UILocale, nowMs = Date.now()): string {
  if (!resetAtMs || resetAtMs <= 0) {
    return remainingPct >= 100 ? t(locale, 'quotaFullShort') : '--';
  }
  const diffMs = resetAtMs - nowMs;
  if (diffMs <= 0) return t(locale, 'quotaResetSoon');
  const mins = Math.ceil(diffMs / 60000);
  if (mins < 60) return `${mins}m`;
  const h = Math.floor(mins / 60);
  const m = mins % 60;
  if (h < 24) return m > 0 ? `${h}h${m}m` : `${h}h`;
  const d = Math.floor(h / 24);
  const remH = h % 24;
  return remH > 0 ? `${d}d${remH}h` : `${d}d`;
}

export async function copyTextToClipboard(
  text: string,
  doc: Document | null = typeof document !== 'undefined' ? document : null
): Promise<boolean> {
  if (!text) return false;
  if (typeof navigator !== 'undefined' && navigator.clipboard && typeof navigator.clipboard.writeText === 'function') {
    try {
      await navigator.clipboard.writeText(text);
      return true;
    } catch {
      // fall through to textarea fallback
    }
  }
  if (doc && doc.body && typeof doc.createElement === 'function') {
    const ta = doc.createElement('textarea');
    ta.value = text;
    ta.setAttribute('readonly', '');
    ta.style.position = 'fixed';
    ta.style.top = '-9999px';
    ta.style.left = '-9999px';
    doc.body.appendChild(ta);
    ta.focus();
    ta.select();
    try {
      return Boolean(doc.execCommand('copy'));
    } catch {
      return false;
    } finally {
      doc.body.removeChild(ta);
    }
  }
  return false;
}
