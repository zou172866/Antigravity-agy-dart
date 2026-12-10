/* Same-origin companion heartbeat worker — exempt from Chromium main-thread timer throttling. */

interface WorkerControlMessage {
  type?: 'start' | 'stop';
  intervalMs?: number;
}

let tickTimer: ReturnType<typeof setInterval> | null = null;

function startTicker(intervalMs?: number): void {
  const num = Number(intervalMs);
  const safeMs = Number.isFinite(num) && num >= 250 ? Math.min(10000, Math.floor(num)) : 1000;
  if (tickTimer !== null) {
    clearInterval(tickTimer);
    tickTimer = null;
  }
  tickTimer = setInterval(() => {
    try {
      globalThis.postMessage({ type: 'tick', now: Date.now() });
    } catch {
      // ignore disconnected worker host
    }
  }, safeMs);
}

globalThis.onmessage = (ev: MessageEvent<WorkerControlMessage>): void => {
  const msg = ev && ev.data && typeof ev.data === 'object' ? ev.data : null;
  if (!msg) return;
  if (msg.type === 'stop') {
    if (tickTimer !== null) {
      clearInterval(tickTimer);
      tickTimer = null;
    }
  } else if (msg.type === 'start') {
    startTicker(msg.intervalMs);
  }
};

startTicker(1000);
