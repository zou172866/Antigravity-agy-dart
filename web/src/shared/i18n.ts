import type { UILocale } from '../generated/api-contract';

import { EN_MESSAGES } from './i18n-en';
import { ZH_MESSAGES } from './i18n-zh';
export type Locale = UILocale;

export const LANG_STORAGE_KEY = 'agy-dart-ui-lang';

export const MESSAGES = {
  en: EN_MESSAGES,
  zh: ZH_MESSAGES,
} as const;

export type I18nKey = keyof typeof MESSAGES.en;

// Compile-time key parity enforcement between zh and en dictionaries.
const _enCoversZh: Record<keyof typeof MESSAGES.zh, string> = MESSAGES.en;
const _zhCoversEn: Record<keyof typeof MESSAGES.en, string> = MESSAGES.zh;
void _enCoversZh;
void _zhCoversEn;

export function normalizeLocale(raw: string | null | undefined): Locale | null {
  const v = String(raw ?? '').trim().toLowerCase();
  if (v === 'zh' || v === 'en') return v;
  return null;
}

export interface DetectLocaleOptions {
  search?: string;
  storage?: Pick<Storage, 'getItem'> | null;
  doc?: Document | null;
  navigatorLanguage?: string;
}

export function detectInitialLocale(opts: DetectLocaleOptions = {}): Locale {
  try {
    const search =
      opts.search ?? (typeof window !== 'undefined' ? window.location?.search ?? '' : '');
    const params = new URLSearchParams(search);
    const fromQuery = normalizeLocale(params.get('lang'));
    if (fromQuery) return fromQuery;
  } catch {
    // ignore malformed URL query strings
  }

  try {
    const doc =
      opts.doc !== undefined ? opts.doc : typeof document !== 'undefined' ? document : null;
    const ssrLang = normalizeLocale(doc?.documentElement?.getAttribute('data-saved-lang'));
    if (ssrLang) return ssrLang;
  } catch {
    // ignore attribute read errors
  }

  try {
    const storage =
      opts.storage !== undefined
        ? opts.storage
        : typeof localStorage !== 'undefined'
          ? localStorage
          : null;
    if (storage) {
      const saved = normalizeLocale(storage.getItem(LANG_STORAGE_KEY));
      if (saved) return saved;
    }
  } catch {
    // ignore storage access errors in restricted frames
  }

  try {
    const navLang =
      opts.navigatorLanguage ??
      (typeof navigator !== 'undefined' ? navigator.language ?? '' : '');
    if (navLang.trim().toLowerCase().startsWith('zh')) {
      return 'zh';
    }
  } catch {
    // ignore
  }

  return 'en';
}

export function saveLocale(
  locale: Locale,
  storage: Pick<Storage, 'setItem'> | null = typeof localStorage !== 'undefined' ? localStorage : null
): void {
  try {
    storage?.setItem(LANG_STORAGE_KEY, locale);
  } catch {
    // ignore storage access errors
  }
}

export type I18nVars = Record<string, string | number | boolean | null | undefined>;

export function formatMessage(template: string, vars?: I18nVars): string {
  if (!vars) return template;
  let out = template;
  for (const [k, v] of Object.entries(vars)) {
    out = out.split(`{${k}}`).join(String(v ?? ''));
  }
  return out;
}

export function t(locale: Locale, key: I18nKey, vars?: I18nVars): string {
  const dict = MESSAGES[locale] ?? MESSAGES.en;
  const template = dict[key] ?? MESSAGES.en[key] ?? key;
  return formatMessage(template, vars);
}
