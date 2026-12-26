import type { ApiClient } from '../shared/api-client';
import { t } from '../shared/i18n';
import {
  DEFAULT_ACTIVE_CATEGORIES,
  EXEMPT_CATEGORIES_KEY,
  EXEMPT_CUSTOM_KEY,
  WARM_MIN_CTX_KEY,
  type DashboardState,
} from './store-types';

export interface ExemptionsAndGatesDeps {
  getState: () => DashboardState;
  patch: (partial: Partial<DashboardState>) => void;
  api: ApiClient;
  storage: Storage | null;
  getSessionId: () => string;
  onRefresh: () => Promise<void>;
}

export function createExemptionsAndGatesActions(deps: ExemptionsAndGatesDeps): {
  setWarmMinCtxPct: (pct: number) => void;
  setCutoffBytes: (bytes: number) => Promise<void>;
  toggleExemptCategory: (categoryId: string) => Promise<void>;
  addCustomExemption: (rawExt: string) => Promise<boolean>;
  removeCustomExemption: (ext: string) => Promise<void>;
  resetExemptions: () => Promise<void>;
  toggleCliFilter: () => Promise<void>;
  toggleReadDedup: () => Promise<void>;
  runMaintenance: (action: 'optimize' | 'vacuum') => Promise<void>;
} {
  const { getState, patch, api, storage, getSessionId, onRefresh } = deps;
  return {
    // Band 4: Exempt File Types & Cutoff
    setWarmMinCtxPct: (pct) => {
      const clamped = Number.isFinite(pct) ? Math.max(0, Math.min(100, Math.round(pct))) : 15;
      try {
        storage?.setItem(WARM_MIN_CTX_KEY, String(clamped));
      } catch {
        // ignore
      }
      patch({ warmMinCtxPct: clamped });
    },
    setCutoffBytes: async (bytes) => {
      const prev = getState().cutoffBytes;
      const next = Math.max(0, Math.round(bytes));
      patch({ cutoffBytes: next, exemptError: '' });
      try {
        const convId = getSessionId();
        const res = await api.request('/api/cutoff', {
          cutoffBytes: next,
          scope: getState().scope,
          ...(convId ? { conversationId: convId } : {}),
        });
        patch({ cutoffBytes: res.cutoffBytes });
      } catch (err) {
        patch({
          cutoffBytes: prev,
          exemptError: err instanceof Error ? err.message : String(err),
        });
      }
    },
    toggleExemptCategory: async (categoryId) => {
      const prev = getState().activeCategories;
      const next = prev.includes(categoryId)
        ? prev.filter((c) => c !== categoryId)
        : [...prev, categoryId];
      try {
        storage?.setItem(EXEMPT_CATEGORIES_KEY, JSON.stringify(next));
      } catch {
        // ignore
      }
      patch({ activeCategories: next, exemptError: '' });
      try {
        await api.request('/api/exemptions', { action: 'toggleCategory', ext: categoryId });
      } catch (err) {
        patch({
          activeCategories: prev,
          exemptError: err instanceof Error ? err.message : String(err),
        });
      }
    },
    addCustomExemption: async (rawExt) => {
      const trimmed = rawExt.trim();
      if (!trimmed) return false;
      const cleanExt = trimmed.startsWith('*.') ? trimmed.slice(1) : trimmed;
      if (!/^\.?[A-Za-z0-9][A-Za-z0-9._+-]{0,31}$/.test(cleanExt)) {
        patch({ exemptError: t(getState().locale, 'invalidExtFmt') });
        return false;
      }
      patch({ exemptError: '' });
      try {
        const res = await api.request('/api/exemptions', { action: 'add', ext: cleanExt });
        const nextList = Array.isArray(res.exemptions)
          ? res.exemptions
          : Array.from(new Set([...getState().customExtensions, cleanExt]));
        try {
          storage?.setItem(EXEMPT_CUSTOM_KEY, JSON.stringify(nextList));
        } catch {
          // ignore
        }
        patch({ customExtensions: nextList });
        return true;
      } catch (err) {
        patch({ exemptError: err instanceof Error ? err.message : String(err) });
        return false;
      }
    },
    removeCustomExemption: async (ext) => {
      patch({ exemptError: '' });
      try {
        const res = await api.request('/api/exemptions', { action: 'remove', ext });
        const nextList = Array.isArray(res.exemptions)
          ? res.exemptions
          : getState().customExtensions.filter((e) => e !== ext);
        try {
          storage?.setItem(EXEMPT_CUSTOM_KEY, JSON.stringify(nextList));
        } catch {
          // ignore
        }
        patch({ customExtensions: nextList });
      } catch (err) {
        patch({ exemptError: err instanceof Error ? err.message : String(err) });
      }
    },
    resetExemptions: async () => {
      const defaults = [...DEFAULT_ACTIVE_CATEGORIES];
      try {
        storage?.setItem(EXEMPT_CATEGORIES_KEY, JSON.stringify(defaults));
        storage?.setItem(EXEMPT_CUSTOM_KEY, JSON.stringify([]));
      } catch {
        // ignore
      }
      patch({ activeCategories: defaults, customExtensions: [], exemptError: '' });
      await Promise.allSettled([api.request('/api/exemptions', { action: 'reset' })]);
    },

    // Band 5: Lifecycle Gates & Engine Health
    toggleCliFilter: async () => {
      const prev = getState().cliFilterEnabled;
      const next = !prev;
      patch({ cliFilterEnabled: next });
      try {
        const res = await api.request('/api/cli-filter', { enabled: next });
        patch({ cliFilterEnabled: res.enabled });
      } catch {
        patch({ cliFilterEnabled: prev });
      }
    },
    toggleReadDedup: async () => {
      const prev = getState().readDedupEnabled;
      const next = !prev;
      patch({ readDedupEnabled: next });
      try {
        const res = await api.request('/api/read-dedup', { enabled: next });
        patch({ readDedupEnabled: res.enabled });
      } catch {
        patch({ readDedupEnabled: prev });
      }
    },
    runMaintenance: async (action) => {
      patch({ maintenanceStatus: 'running', maintenanceReclaimedBytes: 0 });
      try {
        const res = await api.request('/api/maintenance', { action });
        if ('checkpointStatus' in res) {
          patch({
            maintenanceStatus: res.checkpointStatus === 'busy' ? 'deferred' : 'ok',
          });
        } else {
          patch({ maintenanceStatus: 'ok' });
        }
        await onRefresh();
      } catch {
        patch({ maintenanceStatus: 'error' });
      }
    },
  };
}
