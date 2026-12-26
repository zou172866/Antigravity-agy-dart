import type { ApiClient } from '../shared/api-client';
import type { RemoteNotifyChannel } from '../generated/api-contract';
import { t } from '../shared/i18n';
import {
  persistRemoteNotifyUi,
  type DashboardState,
  type RemoteNotifyDraft,
  type RemoteNotifyEventKey,
} from './store-types';

export interface RemoteNotifyActionsDeps {
  getState: () => DashboardState;
  patch: (partial: Partial<DashboardState>) => void;
  api: ApiClient;
  storage: Storage | null;
}

export function createRemoteNotifyActions(deps: RemoteNotifyActionsDeps): {
  toggleRemoteNotifyEnabled: () => void;
  setRemoteNotifyChannel: (channel: RemoteNotifyChannel) => void;
  setRemoteNotifyCooldown: (sec: number) => void;
  setRemoteNotifyField: (field: 'urlInput' | 'tokenInput' | 'targetInput', value: string) => void;
  clearRemoteNotifyUrl: () => void;
  clearRemoteNotifyToken: () => void;
  toggleRemoteNotifyEvent: (evKey: RemoteNotifyEventKey) => void;
  saveRemoteNotify: () => Promise<boolean>;
  testRemoteNotify: () => Promise<void>;
} {
  const { getState, patch, api, storage } = deps;
  return {
    toggleRemoteNotifyEnabled: () => {
      if (getState().remoteNotify.envLocked) return;
      const next = { ...getState().remoteNotify, enabled: !getState().remoteNotify.enabled, dirty: true };
      patch({ remoteNotify: next });
    },
    setRemoteNotifyChannel: (channel) => {
      if (getState().remoteNotify.envLocked) return;
      patch({
        remoteNotify: {
          ...getState().remoteNotify,
          channel,
          dirty: true,
          pendingClearUrl: false,
          pendingClearToken: false,
        },
      });
    },
    setRemoteNotifyCooldown: (sec) => {
      if (getState().remoteNotify.envLocked) return;
      const clamped = Number.isFinite(sec) ? Math.max(30, Math.min(3600, Math.floor(sec))) : 300;
      patch({ remoteNotify: { ...getState().remoteNotify, cooldownSec: clamped, dirty: true } });
    },
    setRemoteNotifyField: (field, value) => {
      if (getState().remoteNotify.envLocked) return;
      patch({ remoteNotify: { ...getState().remoteNotify, [field]: value, dirty: true } });
    },
    clearRemoteNotifyUrl: () => {
      if (getState().remoteNotify.envLocked) return;
      patch({
        remoteNotify: {
          ...getState().remoteNotify,
          urlInput: '',
          urlHint: '',
          pendingClearUrl: true,
          dirty: true,
        },
      });
    },
    clearRemoteNotifyToken: () => {
      if (getState().remoteNotify.envLocked) return;
      patch({
        remoteNotify: {
          ...getState().remoteNotify,
          tokenInput: '',
          hasToken: false,
          pendingClearToken: true,
          dirty: true,
        },
      });
    },
    toggleRemoteNotifyEvent: (evKey) => {
      if (getState().remoteNotify.envLocked) return;
      const prev = getState().remoteNotify.events;
      const events = prev.includes(evKey)
        ? prev.filter((x) => x !== evKey)
        : [...prev, evKey];
      patch({ remoteNotify: { ...getState().remoteNotify, events, dirty: true } });
    },
    saveRemoteNotify: async () => {
      const rn = getState().remoteNotify;
      if (rn.envLocked) {
        patch({
          remoteNotify: {
            ...rn,
            statusMsg: t(getState().locale, 'rnEnvLockedNotice'),
            statusKind: 'err',
          },
        });
        return false;
      }
      const urlVal = rn.urlInput.trim();
      const targetVal = rn.targetInput.trim();
      const tokVal = rn.tokenInput.trim();
      patch({
        remoteNotify: { ...rn, saving: true, statusMsg: '', statusKind: '' },
      });
      try {
        await api.request('/api/remote-notify', {
          action: 'save',
          channel: rn.channel,
          ...(urlVal ? { url: urlVal, webhook: urlVal } : {}),
        });
        const nextUrlHint = rn.pendingClearUrl && !urlVal ? '' : urlVal || rn.urlHint;
        const nextHasToken = rn.pendingClearToken && !tokVal ? false : Boolean(tokVal) || rn.hasToken;
        const nextTargetHint = targetVal || rn.targetHint;
        const nextConfigured = Boolean(
          nextUrlHint || (rn.channel === 'telegram' && nextHasToken && nextTargetHint)
        );
        const saved: RemoteNotifyDraft = {
          ...getState().remoteNotify,
          saving: false,
          dirty: false,
          urlInput: '',
          tokenInput: '',
          targetInput: '',
          urlHint: nextUrlHint,
          hasToken: nextHasToken,
          targetHint: nextTargetHint,
          pendingClearUrl: false,
          pendingClearToken: false,
          configured: nextConfigured,
          statusMsg: t(getState().locale, 'rnSavedMsg'),
          statusKind: 'ok',
        };
        persistRemoteNotifyUi(storage, saved);
        patch({ remoteNotify: saved });
        return true;
      } catch (err) {
        const msg = err instanceof Error ? err.message : 'network error';
        patch({
          remoteNotify: {
            ...getState().remoteNotify,
            saving: false,
            statusMsg: t(getState().locale, 'rnSaveFailMsg', { err: msg }),
            statusKind: 'err',
          },
        });
        return false;
      }
    },
    testRemoteNotify: async () => {
      const rn = getState().remoteNotify;
      patch({
        remoteNotify: { ...rn, testing: true, statusMsg: '', statusKind: '' },
      });
      const urlVal = rn.urlInput.trim() || rn.urlHint;
      const startedMs = Date.now();
      try {
        await api.request('/api/remote-notify', {
          action: 'test',
          channel: rn.channel,
          ...(urlVal ? { url: urlVal } : {}),
        });
        const elapsed = Math.max(1, Date.now() - startedMs);
        patch({
          remoteNotify: {
            ...getState().remoteNotify,
            testing: false,
            statusMsg: t(getState().locale, 'rnTestOkMsg', { ch: rn.channel, ms: elapsed }),
            statusKind: 'ok',
          },
        });
      } catch (err) {
        const msg = err instanceof Error ? err.message : 'network error';
        patch({
          remoteNotify: {
            ...getState().remoteNotify,
            testing: false,
            statusMsg: t(getState().locale, 'rnTestFailMsg', { err: msg }),
            statusKind: 'err',
          },
        });
      }
    },

    // Band 3: Search Inspector & Source Chunks
  };
}
