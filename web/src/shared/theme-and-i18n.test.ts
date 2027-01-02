import { describe, expect, it, vi } from 'vitest';
import {
  detectInitialLocale,
  formatMessage,
  LANG_STORAGE_KEY,
  MESSAGES,
  saveLocale,
  t,
} from './i18n';
import {
  applyPaletteMode,
  applyThemeMode,
  initThemeSync,
  normalizePaletteMode,
  normalizeThemeMode,
  PALETTE_ORDER,
  PALETTE_STORAGE_KEY,
  resolveEffectiveTheme,
  resolveThemeColorHex,
  THEME_MODES,
  THEME_STORAGE_KEY,
} from './theme';

describe('i18n', () => {
  it('enforces 100% key parity and non-empty strings between zh and en', () => {
    const enKeys = Object.keys(MESSAGES.en).sort();
    const zhKeys = Object.keys(MESSAGES.zh).sort();
    expect(zhKeys).toEqual(enKeys);
    for (const k of enKeys) {
      const key = k as keyof typeof MESSAGES.en;
      expect(MESSAGES.en[key].trim().length).toBeGreaterThan(0);
      expect(MESSAGES.zh[key].trim().length).toBeGreaterThan(0);
    }
  });

  it('detects locale in priority order: ?lang= > data-saved-lang > localStorage > navigator.language > en', () => {
    localStorage.clear();
    document.documentElement.removeAttribute('data-saved-lang');
    expect(detectInitialLocale({ search: '?lang=zh', navigatorLanguage: 'en-US' })).toBe('zh');

    document.documentElement.setAttribute('data-saved-lang', 'zh');
    localStorage.setItem(LANG_STORAGE_KEY, 'en');
    expect(detectInitialLocale({ search: '', navigatorLanguage: 'en-US' })).toBe('zh');
    expect(detectInitialLocale({ search: '?lang=en', navigatorLanguage: 'zh-CN' })).toBe('en');
    document.documentElement.removeAttribute('data-saved-lang');

    localStorage.setItem(LANG_STORAGE_KEY, 'zh');
    expect(detectInitialLocale({ search: '', navigatorLanguage: 'en-US' })).toBe('zh');

    localStorage.clear();
    expect(detectInitialLocale({ search: '', navigatorLanguage: 'zh-CN' })).toBe('zh');
    expect(detectInitialLocale({ search: '', navigatorLanguage: 'en-US' })).toBe('en');

    saveLocale('zh');
    expect(localStorage.getItem(LANG_STORAGE_KEY)).toBe('zh');
  });

  it('interpolates placeholders in zh and en messages', () => {
    expect(formatMessage('Updated {t}', { t: '12:00' })).toBe('Updated 12:00');
    expect(t('zh', 'errorPrefix', { msg: 'timeout' })).toBe('错误：timeout');
    expect(t('en', 'updatedAt', { t: '10:30' })).toBe('Updated 10:30');
  });
});

describe('theme and palette state', () => {
  it('supports all 8 palettes and 3 theme modes with safe normalization defaults', () => {
    expect(PALETTE_ORDER).toEqual([
      'macaron',
      'sakura',
      'unit00',
      'kairos',
      'pandora',
      'echo3',
      'candy',
      'classic',
    ]);
    expect(THEME_MODES).toEqual(['auto', 'light', 'mocha']);

    expect(normalizePaletteMode('unknown')).toBe('macaron');
    expect(normalizeThemeMode('unknown')).toBe('auto');

    for (const palette of PALETTE_ORDER) {
      expect(normalizePaletteMode(palette)).toBe(palette);
      expect(resolveThemeColorHex(palette, 'light')).toMatch(/^#[0-9a-f]{6}$/i);
      expect(resolveThemeColorHex(palette, 'mocha')).toMatch(/^#[0-9a-f]{6}$/i);
    }

    expect(resolveThemeColorHex('classic', 'light', false)).toBe('#ffffff');
    expect(resolveThemeColorHex('classic', 'light', true)).toBe('#eef2f6');
    expect(resolveThemeColorHex('sakura', 'mocha')).toBe('#1A0E14');
  });

  it('resolves auto mode via matchMedia and persists palette/theme to localStorage', () => {
    localStorage.clear();
    const doc = document.implementation.createHTMLDocument('theme');

    expect(resolveEffectiveTheme('light')).toBe('light');
    expect(resolveEffectiveTheme('mocha')).toBe('mocha');
    expect(resolveEffectiveTheme('auto', () => ({ matches: true }))).toBe('mocha');
    expect(resolveEffectiveTheme('auto', () => ({ matches: false }))).toBe('light');

    const res = applyThemeMode('mocha', { persist: true, doc, storage: localStorage });
    expect(res).toEqual({ themeMode: 'mocha', effectiveTheme: 'mocha' });
    expect(doc.documentElement.getAttribute('data-theme')).toBe('mocha');
    expect(doc.documentElement.dataset.themeMode).toBe('mocha');
    expect(localStorage.getItem(THEME_STORAGE_KEY)).toBe('mocha');

    const pal = applyPaletteMode('echo3', { persist: true, doc, storage: localStorage });
    expect(pal).toBe('echo3');
    expect(doc.documentElement.getAttribute('data-palette')).toBe('echo3');
    expect(localStorage.getItem(PALETTE_STORAGE_KEY)).toBe('echo3');
  });

  it('honors frameless query overrides and cleans up listeners on teardown', () => {
    localStorage.clear();
    localStorage.setItem(THEME_STORAGE_KEY, 'light');
    localStorage.setItem(PALETTE_STORAGE_KEY, 'classic');

    const doc = document.implementation.createHTMLDocument('frameless');
    const removeSpy = vi.spyOn(window, 'removeEventListener');

    const cleanup = initThemeSync({
      doc,
      storage: localStorage,
      search: '?popout=1&frameless=1&theme=mocha&palette=pandora',
      win: window,
    });

    expect(doc.documentElement.getAttribute('data-theme')).toBe('mocha');
    expect(doc.documentElement.getAttribute('data-palette')).toBe('pandora');
    const meta = doc.querySelector('meta[name="theme-color"]');
    expect(meta?.getAttribute('content')).toBe('#14171D');

    cleanup();
    expect(removeSpy).toHaveBeenCalledWith('storage', expect.any(Function));
    removeSpy.mockRestore();
  });
});
