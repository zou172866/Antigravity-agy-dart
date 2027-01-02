import type { EffectiveTheme, UIPalette, UIThemeMode } from '../generated/api-contract';
import {
  PALETTE_ORDER,
  PALETTE_STORAGE_KEY,
  resolveEffectiveTheme,
  resolveThemeColorHex,
  THEME_MODES,
  THEME_STORAGE_KEY,
} from '../shared/theme';

const validModes = new Set<string>(THEME_MODES);
const validPalettes = new Set<string>(PALETTE_ORDER);

(function initThemeBeforePaint(): void {
  try {
    const root = document.documentElement;
    let ssrTheme = '';
    let ssrPalette = '';
    let ssrLang = '';
    try {
      if (root && typeof root.getAttribute === 'function') {
        ssrTheme = String(root.getAttribute('data-saved-theme-mode') || '').trim().toLowerCase();
        ssrPalette = String(root.getAttribute('data-saved-palette') || '').trim().toLowerCase();
        ssrLang = String(root.getAttribute('data-saved-lang') || '').trim().toLowerCase();
      }
    } catch {
      // ignore attribute read errors
    }

    let saved = '';
    let savedPalette = '';
    try {
      if (typeof localStorage !== 'undefined' && localStorage) {
        saved = String(localStorage.getItem(THEME_STORAGE_KEY) || '').trim().toLowerCase();
        savedPalette = String(localStorage.getItem(PALETTE_STORAGE_KEY) || '').trim().toLowerCase();
      }
    } catch {
      // ignore storage errors
    }

    let mode: UIThemeMode = validModes.has(ssrTheme)
      ? (ssrTheme as UIThemeMode)
      : validModes.has(saved)
        ? (saved as UIThemeMode)
        : 'auto';
    let palette: UIPalette = validPalettes.has(ssrPalette)
      ? (ssrPalette as UIPalette)
      : validPalettes.has(savedPalette)
        ? (savedPalette as UIPalette)
        : 'macaron';
    let effective: EffectiveTheme = resolveEffectiveTheme(mode);

    let isPopout = false;
    let isFrameless = false;
    let initialLang = ssrLang === 'zh' || ssrLang === 'en' ? ssrLang : '';

    if (typeof window !== 'undefined' && typeof URLSearchParams === 'function') {
      const params = new URLSearchParams((window.location && window.location.search) || '');
      if (params.get('popout') === '1') {
        isPopout = true;
      }
      if (params.get('frameless') === '1') {
        isFrameless = true;
      }
      if (isFrameless) {
        const qTheme = String(params.get('theme') || '').trim().toLowerCase();
        if (qTheme === 'light' || qTheme === 'mocha') {
          mode = qTheme;
          effective = qTheme;
        }
        const qPalette = String(params.get('palette') || '').trim().toLowerCase();
        if (validPalettes.has(qPalette)) {
          palette = qPalette as UIPalette;
        }
        const qLang = String(params.get('lang') || '').trim().toLowerCase();
        if (qLang === 'zh' || qLang === 'en') {
          initialLang = qLang;
        }
      }
    }

    if (root) {
      if (root.dataset) root.dataset.themeMode = mode;
      root.setAttribute('data-theme', effective);
      root.setAttribute('data-palette', palette);
      if (initialLang) {
        root.setAttribute('lang', initialLang);
      }
      if (typeof root.getAttribute === 'function' && root.getAttribute('data-popout') === '1') {
        isPopout = true;
      }
      if (isPopout) {
        root.setAttribute('data-popout', '1');
      }
      if (isPopout && isFrameless) {
        root.setAttribute('data-frameless', '1');
        root.setAttribute('data-island-state', 'collapsed');
      }
    }

    const themeColor = resolveThemeColorHex(palette, effective, isPopout);
    const meta =
      (typeof document.getElementById === 'function' && document.getElementById('theme-color-meta')) ||
      (typeof document.querySelector === 'function' && document.querySelector('meta[name="theme-color"]')) ||
      null;
    if (meta && typeof meta.setAttribute === 'function') {
      meta.setAttribute('content', themeColor);
    }
  } catch {
    // never block initial paint
  }
})();
