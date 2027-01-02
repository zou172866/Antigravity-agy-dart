import type { JSX } from 'preact';
import { useEffect, useState } from 'preact/hooks';
import type { DashboardState, DashboardStore, SectionId } from '../store';
import { ExemptionsBand } from './ExemptionsBand';
import { FramelessIsland } from './FramelessIsland';
import { GatesHealthBand } from './GatesHealthBand';
import { KvCacheBand } from './KvCacheBand';
import { MemoryMigrationNotice } from './MemoryMigrationNotice';
import { SafetyAuditBand } from './SafetyAuditBand';
import { SavingsBand } from './SavingsBand';
import { SearchInspectorBand } from './SearchInspectorBand';
import { Topbar } from './Topbar';
import { WatchdogBand } from './WatchdogBand';

interface AppProps {
  store: DashboardStore;
}

const SECTION_IDS: readonly SectionId[] = [
  'kv-cache-card',
  'safety-audit-card',
  'watchdog-card',
  'savings-breakdown-card',
  'search-inspector-card',
  'exempt-accordion',
  'gates-health-accordion',
];

export function App({ store }: AppProps): JSX.Element {
  const [state, setState] = useState<DashboardState>(() => store.getState());

  useEffect(() => {
    setState(store.getState());
    const unsub = store.subscribe(() => {
      setState(store.getState());
    });
    return unsub;
  }, [store]);

  useEffect(() => {
    const onKeyDown = (ev: KeyboardEvent): void => {
      if (ev.key === 'Escape') {
        store.setAppearanceMenuOpen(false);
        store.setUpdateSourceMenuOpen(false);
        store.setKeepaliveMenuOpen(false);
        store.setGlobalKeepaliveMenuOpen(false);
      }
    };
    const onDocClick = (ev: MouseEvent): void => {
      const target = ev.target as HTMLElement | null;
      if (!target) return;
      if (!target.closest('#appearance-menu-fold')) {
        store.setAppearanceMenuOpen(false);
      }
      if (!target.closest('#update-source-fold')) {
        store.setUpdateSourceMenuOpen(false);
      }
      if (!target.closest('#kv-keepalive-group')) {
        store.setKeepaliveMenuOpen(false);
      }
      if (!target.closest('#kv-global-keepalive-group')) {
        store.setGlobalKeepaliveMenuOpen(false);
      }
    };
    document.addEventListener('keydown', onKeyDown);
    document.addEventListener('click', onDocClick);
    return () => {
      document.removeEventListener('keydown', onKeyDown);
      document.removeEventListener('click', onDocClick);
    };
  }, [store]);

  useEffect(() => {
    if (typeof IntersectionObserver === 'undefined') return;
    const observer = new IntersectionObserver(
      (entries) => {
        for (const entry of entries) {
          if (entry.isIntersecting && entry.target.id) {
            store.setActiveSection(entry.target.id as SectionId);
            break;
          }
        }
      },
      { rootMargin: '-20% 0px -65% 0px', threshold: 0.01 }
    );
    for (const id of SECTION_IDS) {
      const el = document.getElementById(id);
      if (el) observer.observe(el);
    }
    return () => observer.disconnect();
  }, [store]);

  const migration = state.stats?.memoryMigration;
  return (
    <div class="shell">
      <FramelessIsland state={state} store={store} />
      <Topbar state={state} store={store} />
      <main class="main-bands">
        {migration && migration.sessionId === store.currentSessionId() && (
          <MemoryMigrationNotice
            key={migration.sessionId + migration.destination}
            plan={migration}
            locale={state.locale}
            store={store}
          />
        )}
        <KvCacheBand state={state} store={store} />
        <SafetyAuditBand state={state} store={store} />
        <WatchdogBand state={state} store={store} />
        <SavingsBand state={state} store={store} />
        <SearchInspectorBand state={state} store={store} />
        <ExemptionsBand state={state} store={store} />
        <GatesHealthBand state={state} store={store} />
      </main>
    </div>
  );
}
