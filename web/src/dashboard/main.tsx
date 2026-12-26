import { render } from 'preact';
import { ApiClient } from '../shared/api-client';
import { App } from './components/App';
import { createDashboardStore } from './store';
import './styles/index.css';

export function mountDashboard(root: HTMLElement): ReturnType<typeof createDashboardStore> {
  const client = new ApiClient();
  window.apiFetch = client.raw.bind(client);
  const store = createDashboardStore({ api: client });
  render(<App store={store} />, root);
  store.start();
  return store;
}

if (typeof document !== 'undefined') {
  const root = document.getElementById('app');
  if (root) {
    mountDashboard(root);
  }
}
