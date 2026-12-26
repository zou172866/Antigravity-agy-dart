import type { EffectiveTheme, UIPalette, UIThemeMode } from '../generated/api-contract';

export const THEME_STORAGE_KEY = 'agy-dart-ui-theme';
export const PALETTE_STORAGE_KEY = 'agy-dart-ui-palette';

export const PALETTE_ORDER: readonly UIPalette[] = [
  'macaron',
  'sakura',
  'unit00',
  'kairos',
  'pandora',
  'echo3',
  'candy',
  'classic',
];

export const THEME_MODES: readonly UIThemeMode[] = ['auto', 'light', 'mocha'];

export function normalizePaletteMode(raw: string | null | undefined): UIPalette {
  const val = String(raw ?? '').trim().toLowerCase();
  return (PALETTE_ORDER as readonly string[]).includes(val) ? (val as UIPalette) : 'macaron';
}

export function normalizeThemeMode(raw: string | null | undefined): UIThemeMode {
  const val = String(raw ?? '').trim().toLowerCase();
  return val === 'light' || val === 'mocha' || val === 'auto' ? val : 'auto';
}

export function resolveEffectiveTheme(
  mode: UIThemeMode,
  matchMediaFn?: (query: string) => { matches: boolean }
): EffectiveTheme {
  if (mode === 'mocha') return 'mocha';
  if (mode === 'light') return 'light';
  try {
    const mm =
      matchMediaFn ??
      (typeof window !== 'undefined' && typeof window.matchMedia === 'function'
        ? (q: string) => window.matchMedia(q)
        : undefined);
    if (mm && mm('(prefers-color-scheme: dark)').matches) {
      return 'mocha';
    }
  } catch {
    // ignore matchMedia failures
  }
  return 'light';
}

export function resolveThemeColorHex(
  palette: UIPalette,
  effectiveTheme: EffectiveTheme,
  isPopout = false
): string {
  const safePalette = normalizePaletteMode(palette);
  const isDark = effectiveTheme === 'mocha';
  switch (safePalette) {
    case 'classic':
      return isDark ? '#09090f' : isPopout ? '#eef2f6' : '#ffffff';
    case 'sakura':
      return isDark ? '#1A0E14' : '#FFF5F8';
    case 'unit00':
      return isDark ? '#0A141E' : '#F8FCFF';
    case 'kairos':
      return isDark ? '#0E1117' : '#E9EDF3';
    case 'pandora':
      return isDark ? '#14171D' : '#EDE1C5';
    case 'echo3':
      return isDark ? '#0A0B1E' : '#E4EEF6';
    case 'candy':
      return isDark ? '#111520' : '#F4F4F0';
    case 'macaron':
    default:
      return isDark ? '#0F1116' : '#F4F4F0';
  }
}

export function readSavedThemeMode(
  doc: Document | null = typeof document !== 'undefined' ? document : null,
  storage: Pick<Storage, 'getItem'> | null = typeof localStorage !== 'undefined' ? localStorage : null
): UIThemeMode {
  const ssrRaw = doc?.documentElement?.getAttribute('data-saved-theme-mode')?.trim().toLowerCase() ?? '';
  if (ssrRaw === 'light' || ssrRaw === 'mocha' || ssrRaw === 'auto') {
    return ssrRaw;
  }
  try {
    if (storage) {
      return normalizeThemeMode(storage.getItem(THEME_STORAGE_KEY));
    }
  } catch {
    // ignore
  }
  return 'auto';
}

export function readSavedPaletteMode(
  doc: Document | null = typeof document !== 'undefined' ? document : null,
  storage: Pick<Storage, 'getItem'> | null = typeof localStorage !== 'undefined' ? localStorage : null
): UIPalette {
  const ssrRaw = doc?.documentElement?.getAttribute('data-saved-palette')?.trim().toLowerCase() ?? '';
  if ((PALETTE_ORDER as readonly string[]).includes(ssrRaw)) {
    return ssrRaw as UIPalette;
  }
  try {
    if (storage) {
      return normalizePaletteMode(storage.getItem(PALETTE_STORAGE_KEY));
    }
  } catch {
    // ignore
  }
  return 'macaron';
}

export interface ApplyThemeOptions {
  persist?: boolean;
  doc?: Document | null;
  storage?: Pick<Storage, 'setItem'> | null;
  matchMediaFn?: (query: string) => { matches: boolean };
}

export function applyThemeMode(
  mode: UIThemeMode,
  opts: ApplyThemeOptions = {}
): { themeMode: UIThemeMode; effectiveTheme: EffectiveTheme } {
  const next = normalizeThemeMode(mode);
  const effective = resolveEffectiveTheme(next, opts.matchMediaFn);
  const doc = opts.doc !== undefined ? opts.doc : typeof document !== 'undefined' ? document : null;
  const storage =
    opts.storage !== undefined ? opts.storage : typeof localStorage !== 'undefined' ? localStorage : null;

  const root = doc?.documentElement;
  if (root) {
    root.dataset.themeMode = next;
    root.setAttribute('data-theme', effective);
    if (opts.persist || root.getAttribute('data-saved-theme-mode')) {
      root.setAttribute('data-saved-theme-mode', next);
    }
  }

  if (opts.persist) {
    try {
      storage?.setItem(THEME_STORAGE_KEY, next);
    } catch {
      // ignore
    }
  }

  return { themeMode: next, effectiveTheme: effective };
}

export interface ApplyPaletteOptions {
  persist?: boolean;
  doc?: Document | null;
  storage?: Pick<Storage, 'setItem'> | null;
}

export function applyPaletteMode(palette: UIPalette, opts: ApplyPaletteOptions = {}): UIPalette {
  const next = normalizePaletteMode(palette);
  const doc = opts.doc !== undefined ? opts.doc : typeof document !== 'undefined' ? document : null;
  const storage =
    opts.storage !== undefined ? opts.storage : typeof localStorage !== 'undefined' ? localStorage : null;

  const root = doc?.documentElement;
  if (root) {
    root.setAttribute('data-palette', next);
    if (opts.persist || root.getAttribute('data-saved-palette')) {
      root.setAttribute('data-saved-palette', next);
    }
  }

  if (opts.persist) {
    try {
      storage?.setItem(PALETTE_STORAGE_KEY, next);
    } catch {
      // ignore
    }
  }

  return next;
}

export function syncThemeColorMeta(
  palette: UIPalette,
  effectiveTheme: EffectiveTheme,
  doc: Document | null = typeof document !== 'undefined' ? document : null
): string {
  const isPopout = doc?.documentElement?.getAttribute('data-popout') === '1';
  const hex = resolveThemeColorHex(palette, effectiveTheme, isPopout);
  if (doc) {
    let meta =
      doc.getElementById('theme-color-meta') ??
      doc.querySelector('meta[name="theme-color"]');
    if (!meta && doc.head) {
      meta = doc.createElement('meta');
      meta.id = 'theme-color-meta';
      meta.setAttribute('name', 'theme-color');
      doc.head.appendChild(meta);
    }
    meta?.setAttribute('content', hex);
  }
  return hex;
}

export interface InitThemeSyncOptions {
  doc?: Document | null;
  storage?: Storage | null;
  search?: string;
  win?: Window | null;
  onChange?: (state: { themeMode: UIThemeMode; effectiveTheme: EffectiveTheme; palette: UIPalette }) => void;
}

export function initThemeSync(opts: InitThemeSyncOptions = {}): () => void {
  const doc = opts.doc !== undefined ? opts.doc : typeof document !== 'undefined' ? document : null;
  const storage =
    opts.storage !== undefined ? opts.storage : typeof localStorage !== 'undefined' ? localStorage : null;
  const win = opts.win !== undefined ? opts.win : typeof window !== 'undefined' ? window : null;

  let themeMode = readSavedThemeMode(doc, storage);
  let palette = readSavedPaletteMode(doc, storage);

  try {
    const search = opts.search ?? win?.location?.search ?? '';
    const params = new URLSearchParams(search);
    if (params.get('popout') === '1' && params.get('frameless') === '1') {
      const qTheme = params.get('theme')?.trim().toLowerCase();
      if (qTheme === 'light' || qTheme === 'mocha') themeMode = qTheme;
      const qPalette = params.get('palette')?.trim().toLowerCase();
      if (qPalette && (PALETTE_ORDER as readonly string[]).includes(qPalette)) {
        palette = qPalette as UIPalette;
      }
    }
  } catch {
    // ignore
  }

  const mmFn =
    win && typeof win.matchMedia === 'function' ? (q: string) => win.matchMedia(q) : undefined;

  const { effectiveTheme } = applyThemeMode(themeMode, { doc, storage, matchMediaFn: mmFn });
  applyPaletteMode(palette, { doc, storage });
  syncThemeColorMeta(palette, effectiveTheme, doc);

  const cleanups: Array<() => void> = [];

  if (win && typeof win.addEventListener === 'function') {
    const onStorage = (ev: StorageEvent) => {
      if (ev.key === PALETTE_STORAGE_KEY && ev.newValue) {
        palette = applyPaletteMode(ev.newValue as UIPalette, { doc, storage });
        const curEff = resolveEffectiveTheme(themeMode, mmFn);
        syncThemeColorMeta(palette, curEff, doc);
        opts.onChange?.({ themeMode, effectiveTheme: curEff, palette });
      } else if (ev.key === THEME_STORAGE_KEY && ev.newValue) {
        const res = applyThemeMode(ev.newValue as UIThemeMode, { doc, storage, matchMediaFn: mmFn });
        themeMode = res.themeMode;
        syncThemeColorMeta(palette, res.effectiveTheme, doc);
        opts.onChange?.({ themeMode, effectiveTheme: res.effectiveTheme, palette });
      }
    };
    win.addEventListener('storage', onStorage);
    cleanups.push(() => win.removeEventListener('storage', onStorage));

    if (typeof win.matchMedia === 'function') {
      const mq = win.matchMedia('(prefers-color-scheme: dark)');
      const onSchemeChange = () => {
        const curMode = normalizeThemeMode(doc?.documentElement?.dataset.themeMode ?? themeMode);
        if (curMode === 'auto') {
          const res = applyThemeMode('auto', { doc, storage, matchMediaFn: mmFn });
          syncThemeColorMeta(palette, res.effectiveTheme, doc);
          opts.onChange?.({ themeMode: res.themeMode, effectiveTheme: res.effectiveTheme, palette });
        }
      };
      if (typeof mq.addEventListener === 'function') {
        mq.addEventListener('change', onSchemeChange);
        cleanups.push(() => mq.removeEventListener('change', onSchemeChange));
      }
    }
  }

  return () => {
    for (const fn of cleanups) fn();
  };
}
