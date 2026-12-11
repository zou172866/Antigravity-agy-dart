import assert from "node:assert/strict";
import { EventEmitter } from "node:events";
import fs from "node:fs";
import http from "node:http";
import os from "node:os";
import path from "node:path";
import { DatabaseSync } from "node:sqlite";
import test from "node:test";
import vm from "node:vm";
import { fileURLToPath } from "node:url";

import { readDashboardHtml } from "./helpers/dashboard-html.mjs";
import { ContextModeStore } from "../context/lib/store.js";
import { WATCHDOG_PHASES, writeWatchdogLease } from "../context/lib/watchdog.js";
import {
  createHostLivenessGuard,
  probeSingleLoopbackBind
} from "../sidecars/dashboard/host-liveness.mjs";
import {
  buildSidecarRootPageResponse,
  closePopoutCompanionServer,
  closeRuntimeStore,
  createStandaloneServer,
  ensurePopoutCompanionServer,
  getIslandStatePayload,
  getParsedDiagCacheSize,
  handleMaintenanceMutation,
  handlePopoutMutation,
  registerSidecarRoutes,
  resetParsedDiagCache,
  setParsedDiagCacheEntry,
  SIDECAR_PAGE_CSP,
  STANDALONE_PAGE_CSP
} from "../sidecars/dashboard/server.mjs";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const ROOT = path.resolve(__dirname, "..");

async function flushMicrotasks(rounds = 12) {
  for (let i = 0; i < rounds; i += 1) {
    await Promise.resolve();
  }
}

async function withIsolatedRuntimeEnv(fn) {
  const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), "agy-lane3-rt-"));
  const dbPath = path.join(tmpDir, "context.db");
  const cfgPath = path.join(tmpDir, "config.json");
  const prevEnv = {
    AGY_DART_DB_PATH: process.env.AGY_DART_DB_PATH,
    AGY_DART_CONFIG_PATH: process.env.AGY_DART_CONFIG_PATH,
    AGY_DART_DISABLE_LIVENESS_GUARD: process.env.AGY_DART_DISABLE_LIVENESS_GUARD,
    AGY_DART_TEST_SUPPRESS_POPOUT: process.env.AGY_DART_TEST_SUPPRESS_POPOUT
  };
  closeRuntimeStore();
  process.env.AGY_DART_DB_PATH = dbPath;
  process.env.AGY_DART_CONFIG_PATH = cfgPath;
  process.env.AGY_DART_DISABLE_LIVENESS_GUARD = "1";
  process.env.AGY_DART_TEST_SUPPRESS_POPOUT = "1";
  try {
    return await fn({ tmpDir, dbPath, cfgPath });
  } finally {
    closeRuntimeStore();
    for (const [k, v] of Object.entries(prevEnv)) {
      if (v === undefined) delete process.env[k];
      else process.env[k] = v;
    }
    fs.rmSync(tmpDir, { recursive: true, force: true, maxRetries: 5, retryDelay: 50 });
  }
}

function listenEphemeral(server) {
  return new Promise((resolve, reject) => {
    server.once("error", reject);
    server.listen(0, "127.0.0.1", () => {
      const addr = server.address();
      resolve({ port: addr.port, baseUrl: `http://127.0.0.1:${addr.port}` });
    });
  });
}

function createDashboardVm({
  locationSearch = "",
  hasSidecar = false,
  nativeConvId = "",
  workspaceUris = [],
  initialStorage = {},
  prefersDark = false,
  fetchImpl = null
} = {}) {
  const html = readDashboardHtml();
  const scriptMatches = [...html.matchAll(/<script(?:\s[^>]*)?>([\s\S]*?)<\/script>/gi)];
  const mainScript = scriptMatches.map((m) => m[1]).find((s) => s.includes("function executeRefreshData"));
  assert.ok(mainScript, "Dashboard main script must be found");

  const elements = new Map();
  const makeClassList = (el) => ({
    add(...cls) {
      const set = new Set(String(el.className || "").split(/\s+/).filter(Boolean));
      for (const c of cls) set.add(c);
      el.className = Array.from(set).join(" ");
    },
    remove(...cls) {
      const set = new Set(String(el.className || "").split(/\s+/).filter(Boolean));
      for (const c of cls) set.delete(c);
      el.className = Array.from(set).join(" ");
    },
    toggle(c, force) {
      const set = new Set(String(el.className || "").split(/\s+/).filter(Boolean));
      const next = force === undefined ? !set.has(c) : Boolean(force);
      if (next) set.add(c);
      else set.delete(c);
      el.className = Array.from(set).join(" ");
      return next;
    },
    contains(c) {
      return String(el.className || "").split(/\s+/).includes(c);
    }
  });

  const makeEl = (id, init = {}) => {
    const el = {
      id,
      className: init.className || "",
      innerText: init.innerText || "",
      textContent: init.textContent || "",
      innerHTML: init.innerHTML || "",
      title: "",
      value: init.value ?? "",
      disabled: false,
      hidden: Boolean(init.hidden),
      open: false,
      style: {},
      dataset: { ...(init.dataset || {}) },
      attributes: { ...(init.attributes || {}) },
      options: init.options || [],
      children: [],
      setAttribute(k, v) {
        this.attributes[k] = String(v);
        if (k === "hidden") this.hidden = true;
      },
      getAttribute(k) {
        return Object.prototype.hasOwnProperty.call(this.attributes, k) ? this.attributes[k] : null;
      },
      removeAttribute(k) {
        delete this.attributes[k];
        if (k === "hidden") this.hidden = false;
      },
      addEventListener() {},
      removeEventListener() {},
      querySelector() { return null; },
      querySelectorAll() { return []; },
      appendChild(child) {
        this.children.push(child);
        return child;
      },
      removeChild(child) {
        const i = this.children.indexOf(child);
        if (i >= 0) this.children.splice(i, 1);
      },
      scrollIntoView() {}
    };
    el.classList = makeClassList(el);
    return el;
  };

  // Seed key elements matching real index.html defaults
  elements.set("telemetry-banner", makeEl("telemetry-banner", { className: "telemetry-bar hidden", hidden: true, attributes: { hidden: "" } }));
  elements.set("cutoff-select", makeEl("cutoff-select", {
    value: "46080",
    dataset: { lastConfirmedCutoff: "46080" },
    options: [
      { value: "0", textContent: "None" },
      { value: "16384", textContent: "16 KB" },
      { value: "32768", textContent: "32 KB" },
      { value: "46080", textContent: "45 KB" }
    ]
  }));
  elements.set("toggle-cli-filter-btn", makeEl("toggle-cli-filter-btn", { dataset: { enabled: "1" } }));
  elements.set("toggle-read-dedup-btn", makeEl("toggle-read-dedup-btn", { dataset: { enabled: "1" } }));
  elements.set("safety-notify-btn", makeEl("safety-notify-btn", { dataset: { enabled: "0" } }));
  elements.set("update-source-label", makeEl("update-source-label", { textContent: "Auto" }));
  elements.set("vacuum-only-btn", makeEl("vacuum-only-btn", { innerText: "Compact DB" }));
  elements.set("vacuum-btn", makeEl("vacuum-btn", { innerText: "Prune & Vacuum" }));

  const updateSourceBtns = ["auto", "official", "cn"].map((src) =>
    makeEl(`update-source-opt-${src}`, {
      className: src === "auto" ? "toggle-chip is-on" : "toggle-chip",
      attributes: { "data-update-source": src, "aria-pressed": src === "auto" ? "true" : "false" }
    })
  );

  const getEl = (id) => {
    if (!elements.has(id)) elements.set(id, makeEl(id));
    return elements.get(id);
  };

  const docElAttrs = new Map(locationSearch.includes("popout=1") ? [["data-popout", "1"]] : []);
  const docEl = {
    lang: "en",
    dataset: {},
    classList: makeClassList({ className: "" }),
    setAttribute: (k, v) => docElAttrs.set(k, String(v)),
    getAttribute: (k) => docElAttrs.get(k) ?? null,
    removeAttribute: (k) => docElAttrs.delete(k)
  };

  const storage = new Map(Object.entries(initialStorage));
  const alerts = [];
  const fetchCalls = [];
  let curNativeConvId = nativeConvId;
  const toggledConversations = [];

  const dispatchFetch = async (url, opts = {}) => {
    const parsedBody = opts.body ? JSON.parse(opts.body) : {};
    fetchCalls.push({ url, opts, body: parsedBody });
    if (typeof fetchImpl === "function") {
      const custom = await fetchImpl(url, opts, parsedBody);
      if (custom !== undefined) return custom;
    }
    if (url === "/api/stats") {
      return { ok: true, status: 200, async json() { return { ok: true, totalRawBytes: 1024, totalReturnedBytes: 256, cutoffBytes: 46080 }; } };
    }
    if (url === "/api/doctor") {
      return { ok: true, status: 200, async json() { return { status: "HEALTHY", dbSizeBytes: 4096, walSizeBytes: 0 }; } };
    }
    if (url === "/api/cache-diag") {
      return { ok: true, status: 200, async json() { return { ok: true, transcriptFound: true, turnsWithUsage: 2, currentContextTokens: 12000 }; } };
    }
    if (url === "/api/watchdog") {
      return { ok: true, status: 200, async json() { return { ok: true, enabled: true, current: null, sessions: [], alertingSessions: [] }; } };
    }
    if (url === "/api/resume") {
      return { ok: true, status: 200, async json() { return { recentSources: [], recentEvents: [] }; } };
    }
    if (url === "/api/popout") {
      if (parsedBody.action === "status") {
        return { ok: true, status: 200, async json() { return { ok: true, alwaysOnTop: false, alwaysOnTopSupported: true }; } };
      }
      return { ok: true, status: 200, async json() { return { ok: true }; } };
    }
    return { ok: true, status: 200, async json() { return { ok: true }; } };
  };

  const sidecarObj = hasSidecar
    ? {
        get conversationId() { return curNativeConvId; },
        set conversationId(v) { curNativeConvId = v; },
        fetch: dispatchFetch,
        async getWorkspaceUris() { return workspaceUris; },
        onWorkspaceChange() { return () => {}; },
        ui: {
          toggleConversation(id) { toggledConversations.push(id); }
        }
      }
    : undefined;

  const sandbox = {
    console: { log() {}, warn() {}, error() {} },
    Date, Math, JSON, Number, String, Boolean, Array, Object, Map, Set, RegExp, Error, URL, URLSearchParams, Headers, Promise, AbortController,
    encodeURIComponent, decodeURIComponent, parseInt, parseFloat, isNaN, isFinite,
    queueMicrotask,
    setTimeout: () => 1,
    clearTimeout: () => {},
    setInterval: () => 1,
    clearInterval: () => {},
    alert: (msg) => alerts.push(String(msg)),
    confirm: () => true,
    fetch: dispatchFetch,
    localStorage: {
      getItem: (k) => (storage.has(k) ? storage.get(k) : null),
      setItem: (k, v) => storage.set(k, String(v)),
      removeItem: (k) => storage.delete(k)
    },
    navigator: { language: "en-US", clipboard: { writeText: async () => {} } },
    document: {
      hidden: false,
      title: "",
      documentElement: docEl,
      head: { appendChild() {} },
      body: {},
      hasFocus: () => true,
      createElement: (tag) => makeEl(`created-${tag}`),
      getElementById: (id) => (id === "refresh-btn" ? null : getEl(id)),
      querySelector: (sel) => {
        if (sel === 'meta[name="agy-dart-token"]') return { getAttribute: () => "test-csrf" };
        return null;
      },
      querySelectorAll: (sel) => {
        if (sel === "#update-source-fold [data-update-source]") return updateSourceBtns;
        return [];
      },
      addEventListener() {},
      removeEventListener() {}
    },
    window: {
      innerWidth: 820,
      innerHeight: 900,
      scrollY: 0,
      scrollTo() {},
      location: { origin: "http://127.0.0.1:18765", pathname: "/", search: locationSearch },
      matchMedia: (q) => ({
        matches: q.includes("dark") ? prefersDark : false,
        addEventListener() {},
        removeEventListener() {}
      }),
      addEventListener() {},
      removeEventListener() {},
      ...(sidecarObj ? { sidecar: sidecarObj } : {})
    }
  };
  sandbox.globalThis = sandbox;
  vm.createContext(sandbox);
  vm.runInContext(mainScript, sandbox, { filename: "sidecars/dashboard/index.html" });

  return {
    sandbox,
    getEl,
    elements,
    updateSourceBtns,
    alerts,
    fetchCalls,
    storage,
    toggledConversations,
    setNativeConvId(id) { curNativeConvId = id; },
    evalExpr(expr) { return vm.runInContext(expr, sandbox); }
  };
}

// =============================================================================
// F-14: Explicit CSP on SidecarApp "/" & hardened standalone HTTP "/"
// =============================================================================
test("F-14: SidecarApp '/' emits explicit CSP without frame-ancestors and standalone '/' adds object-src/worker-src", async () => {
  class FakeSidecarResponse {
    constructor(body, opts) {
      this.body = body;
      this.contentType = opts.contentType;
      this.status = opts.status;
      this.headers = opts.headers;
    }
  }

  const sidecarRes = buildSidecarRootPageResponse(FakeSidecarResponse, "tok-123");
  assert.equal(sidecarRes.status, 200);
  const sidecarCsp = sidecarRes.headers["Content-Security-Policy"];
  assert.equal(sidecarCsp, SIDECAR_PAGE_CSP);
  for (const directive of [
    "default-src 'self'",
    "script-src 'self' 'unsafe-inline'",
    "style-src 'self' 'unsafe-inline'",
    "img-src 'self' data:",
    "connect-src 'self'",
    "worker-src 'self'",
    "object-src 'none'",
    "base-uri 'none'"
  ]) {
    assert.ok(sidecarCsp.includes(directive), `SidecarApp CSP missing ${directive}`);
  }
  assert.equal(sidecarCsp.includes("frame-ancestors"), false, "SidecarApp CSP must NOT include frame-ancestors 'none' (breaks iframe embedding)");

  const serverSrc = fs.readFileSync(path.join(ROOT, "sidecars/dashboard/server.mjs"), "utf8");
  assert.ok(serverSrc.includes('app.page("/", () => buildSidecarRootPageResponse(SidecarResponse, SIDECAR_CSRF_TOKEN))'));

  // Standalone HTTP server "/" includes object-src 'none', worker-src 'self', AND frame-ancestors 'none'
  await withIsolatedRuntimeEnv(async () => {
    const srv = createStandaloneServer({ safetyRemotePollMs: 0 });
    try {
      const { baseUrl } = await listenEphemeral(srv);
      const res = await fetch(`${baseUrl}/`);
      assert.equal(res.status, 200);
      const standaloneCsp = res.headers.get("content-security-policy") || "";
      assert.equal(standaloneCsp, STANDALONE_PAGE_CSP);
      assert.ok(standaloneCsp.includes("object-src 'none'"));
      assert.ok(standaloneCsp.includes("worker-src 'self'"));
      assert.ok(standaloneCsp.includes("frame-ancestors 'none'"));
    } finally {
      await new Promise((resolve) => srv.close(resolve));
    }
  });

  // index.html keeps static onclick/onkeydown handlers intact for VM tests
  const htmlRaw = fs.readFileSync(path.join(ROOT, "sidecars/dashboard/index.html"), "utf8");
  assert.ok(htmlRaw.includes("onclick="), "index.html must preserve static onclick handlers");
  assert.ok(htmlRaw.includes("onkeydown="), "index.html must preserve static onkeydown handlers");
});

// =============================================================================
// F-34: handlePopoutMutation preserves alwaysOnTopSupported for macOS island
// =============================================================================
test("F-34: macOS island mode never overwrites alwaysOnTopSupported to false on open, inflight open, status, or island-state", async () => {
  await withIsolatedRuntimeEnv(async () => {
    let releaseOpen = null;
    const deferredOpen = new Promise((resolve) => {
      releaseOpen = resolve;
    });

    const p1 = handlePopoutMutation(
      { action: "open", theme: "mocha", palette: "sakura", alwaysOnTop: true },
      {
        platform: "darwin",
        resolveUrl: async () => ({ ok: true, url: "http://127.0.0.1:41111/?popout=1", token: "tok", reused: false }),
        openWindowFn: async (url) => {
          await deferredOpen;
          return {
            ok: true,
            launched: true,
            focusedExisting: false,
            url,
            mode: "island",
            browser: "macos-wkwebview",
            alwaysOnTop: true,
            alwaysOnTopSupported: true
          };
        }
      }
    );
    await flushMicrotasks(4);

    // Concurrent second open hits _popoutOpenPromise inflight path
    const p2 = handlePopoutMutation(
      { action: "open" },
      {
        platform: "darwin",
        resolveUrl: async () => ({ ok: true, url: "http://127.0.0.1:41111/?popout=1", token: "tok", reused: true })
      }
    );

    releaseOpen();
    const [r1, r2] = await Promise.all([p1, p2]);
    assert.equal(r1.ok, true);
    assert.equal(r1.alwaysOnTopSupported, true, "macOS island open must preserve alwaysOnTopSupported=true");
    assert.equal(r2.alwaysOnTopSupported, true, "concurrent inflight macOS island open must preserve alwaysOnTopSupported=true");

    const statusRes = await handlePopoutMutation({ action: "status" }, { platform: "darwin" });
    assert.equal(statusRes.alwaysOnTopSupported, true, "status on macOS after island launch must report alwaysOnTopSupported=true");

    const islandState = getIslandStatePayload({}, { platform: "darwin" });
    assert.equal(islandState.status.alwaysOnTopSupported, true, "getIslandStatePayload on macOS island must report alwaysOnTopSupported=true");

    // Browser fallback on macOS properly reports alwaysOnTopSupported=false
    const browserRes = await handlePopoutMutation(
      { action: "open" },
      {
        platform: "darwin",
        resolveUrl: async () => ({ ok: true, url: "http://127.0.0.1:41111/?popout=1", token: "tok", reused: false }),
        openWindowFn: async (url) => ({
          ok: true,
          launched: true,
          focusedExisting: false,
          url,
          mode: "browser",
          browser: "safari",
          alwaysOnTop: false,
          alwaysOnTopSupported: false
        })
      }
    );
    assert.equal(browserRes.alwaysOnTopSupported, false);
    const statusAfterBrowser = await handlePopoutMutation({ action: "status" }, { platform: "darwin" });
    assert.equal(statusAfterBrowser.alwaysOnTopSupported, false);
  });
});

// =============================================================================
// F-35: Disconnected #telemetry-banner unhide/re-hide + kvP counting when statsFailed
// =============================================================================
test("F-35: #telemetry-banner stays hidden by default, unhides on /api/stats failure, re-hides on recovery, and kvP counts failures even when statsFailed", async () => {
  const htmlRaw = fs.readFileSync(path.join(ROOT, "sidecars/dashboard/index.html"), "utf8");
  assert.match(htmlRaw, /<div id="telemetry-banner"[^>]*class="[^"]*\bhidden\b[^"]*"[^>]*\bhidden\b/);

  let backendDown = false;
  const vmEnv = createDashboardVm({
    fetchImpl: async (url) => {
      if (backendDown && (url === "/api/stats" || url === "/api/cache-diag")) {
        throw new Error("Failed to fetch");
      }
      return undefined;
    }
  });
  await flushMicrotasks();

  const banner = vmEnv.getEl("telemetry-banner");
  assert.equal(banner.classList.contains("hidden"), true, "Healthy state keeps #telemetry-banner hidden");
  assert.equal(banner.hidden, true);
  assert.equal(vmEnv.evalExpr("kvConsecutiveFailures"), 0);

  // Backend outage #1: both /api/stats and /api/cache-diag fail
  backendDown = true;
  await vmEnv.evalExpr("refreshData(false)");
  await flushMicrotasks();
  assert.equal(banner.classList.contains("hidden"), false, "Failed /api/stats must unhide #telemetry-banner");
  assert.equal(banner.hidden, false);
  assert.equal(banner.dataset.disconnected, "1");
  assert.match(vmEnv.getEl("telemetry-source").innerHTML, /Disconnected/i);
  assert.match(vmEnv.getEl("last-updated-text").innerText, /Failed to fetch/);
  assert.equal(vmEnv.evalExpr("kvConsecutiveFailures"), 1, "kvP must still count failures when statsFailed is true");

  // Backend outage #2 -> kv-cache-card marks is-stale
  await vmEnv.evalExpr("refreshData(false)");
  await flushMicrotasks();
  assert.equal(vmEnv.evalExpr("kvConsecutiveFailures"), 2);
  assert.equal(vmEnv.getEl("kv-cache-card").classList.contains("is-stale"), true);
  assert.equal(vmEnv.getEl("ctx-overview-box").classList.contains("is-stale"), true);

  // Recovery: banner re-hides & stale indicators clear
  backendDown = false;
  await vmEnv.evalExpr("refreshData(false)");
  await flushMicrotasks();
  assert.equal(banner.classList.contains("hidden"), true, "Recovery must re-hide #telemetry-banner");
  assert.equal(banner.hidden, true);
  assert.equal(banner.dataset.disconnected, "0");
  assert.equal(vmEnv.evalExpr("kvConsecutiveFailures"), 0);
  assert.equal(vmEnv.getEl("kv-cache-card").classList.contains("is-stale"), false);

  // Popout mode without #refresh-btn reflects repeated /api/stats failures on #ctx-overview-box
  let popoutStatsDown = false;
  const popoutVm = createDashboardVm({
    locationSearch: "?popout=1",
    fetchImpl: async (url) => {
      if (popoutStatsDown && url === "/api/stats") {
        return { ok: false, status: 503, async json() { return { error: "down" }; } };
      }
      return undefined;
    }
  });
  await flushMicrotasks();
  popoutStatsDown = true;
  await popoutVm.evalExpr("refreshData(false)");
  await popoutVm.evalExpr("refreshData(false)");
  await flushMicrotasks();
  assert.equal(popoutVm.getEl("ctx-overview-box").classList.contains("is-stale"), true);
  popoutStatsDown = false;
  await popoutVm.evalExpr("refreshData(false)");
  await flushMicrotasks();
  assert.equal(popoutVm.getEl("ctx-overview-box").classList.contains("is-stale"), false);
});

// =============================================================================
// F-36: Manual vacuum route returns explicit failure status & UI checks data.ok
// =============================================================================
test("F-36: /api/maintenance returns HTTP error status on failed vacuum and UI never displays Vacuum OK on ok:false", async () => {
  // 1. Server-side: locked SQLite DB causes vacuum_only to fail with explicit HTTP 5xx + ok:false JSON
  await withIsolatedRuntimeEnv(async ({ dbPath }) => {
    const srv = createStandaloneServer({ safetyRemotePollMs: 0 });
    const locker = new DatabaseSync(dbPath);
    try {
      const { baseUrl } = await listenEphemeral(srv);
      const html = await (await fetch(`${baseUrl}/`)).text();
      const csrfToken = html.match(/<meta name="agy-dart-token" content="([^"]+)"/)[1];

      // Hold EXCLUSIVE lock so VACUUM fails with SQLITE_BUSY / database is locked
      locker.exec("BEGIN EXCLUSIVE;");
      const directRes = handleMaintenanceMutation({ action: "vacuum_only" });
      assert.equal(directRes.ok, false);
      assert.equal(directRes.vacuumed, false);
      assert.ok(directRes.status >= 500 && directRes.status <= 599, `Expected 5xx status, got ${directRes.status}`);

      const httpRes = await fetch(`${baseUrl}/api/maintenance`, {
        method: "POST",
        headers: { "Content-Type": "application/json", "X-Agy-Dart-Token": csrfToken },
        body: JSON.stringify({ action: "vacuum_only" })
      });
      assert.ok(httpRes.status >= 500, `Standalone /api/maintenance must return 5xx on vacuum failure, got ${httpRes.status}`);
      const httpBody = await httpRes.json();
      assert.equal(httpBody.ok, false);
      assert.equal(httpBody.vacuumed, false);

      // SidecarApp route also returns 5xx Response on vacuum failure
      class FakeResponse {
        constructor(body, opts) {
          this.body = body;
          this.status = opts.status;
          this.contentType = opts.contentType;
        }
      }
      const routes = new Map();
      registerSidecarRoutes(
        { api(route, handler, method) { routes.set(`${method}:${route}`, handler); } },
        { ResponseCtor: FakeResponse }
      );
      const sidecarMaint = routes.get("POST:/api/maintenance")({ action: "vacuum_only" });
      assert.ok(sidecarMaint instanceof FakeResponse);
      assert.ok(sidecarMaint.status >= 500);
      assert.equal(JSON.parse(sidecarMaint.body).ok, false);
    } finally {
      try { locker.exec("ROLLBACK;"); } catch {}
      locker.close();
      await new Promise((resolve) => srv.close(resolve));
    }
  });

  // 2. UI-side: even if HTTP 200 carries { ok: false, vacuumed: false }, UI alerts failure and never displays Vacuum OK
  let maintPayload = { ok: false, vacuumed: false, reason: "busy_or_error", error: "database is locked" };
  let maintStatus = 200;
  const vmEnv = createDashboardVm({
    fetchImpl: async (url) => {
      if (url === "/api/maintenance") {
        return { ok: maintStatus >= 200 && maintStatus < 300, status: maintStatus, async json() { return maintPayload; } };
      }
      return undefined;
    }
  });
  await flushMicrotasks();

  await vmEnv.evalExpr("runStorageVacuumOnly()");
  assert.equal(vmEnv.alerts.length, 1, "HTTP 200 ok:false must alert maintenance failure");
  assert.match(vmEnv.alerts[0], /database is locked/);
  assert.notEqual(vmEnv.getEl("vacuum-only-btn").innerText, "Vacuum OK");

  await vmEnv.evalExpr("runMaintenanceVacuum()");
  assert.equal(vmEnv.alerts.length, 2, "runMaintenanceVacuum must also reject ok:false/vacuumed:false");
  assert.notEqual(vmEnv.getEl("vacuum-btn").innerText, "Vacuum OK");

  // HTTP 503 error response also extracts JSON error message
  maintStatus = 503;
  await vmEnv.evalExpr("runStorageVacuumOnly()");
  assert.equal(vmEnv.alerts.length, 3);
  assert.match(vmEnv.alerts[2], /database is locked/);

  // Genuine success still displays Vacuum OK
  maintStatus = 200;
  maintPayload = { ok: true, vacuumed: true, reclaimedBytes: 0 };
  await vmEnv.evalExpr("runStorageVacuumOnly()");
  assert.equal(vmEnv.alerts.length, 3);
  assert.equal(vmEnv.getEl("vacuum-only-btn").innerText, "Vacuum OK");
});

// =============================================================================
// F-37: Preempted refreshData .finally() must NOT drop pendingFollowUpAutoRefresh
// =============================================================================
test("F-37: preempted refreshData .finally() does not consume newly queued pendingFollowUpAutoRefresh", async () => {
  const statsResolvers = [];
  let statsCount = 0;
  const vmEnv = createDashboardVm({
    fetchImpl: (url) => {
      if (url === "/api/stats") {
        statsCount += 1;
        const n = statsCount;
        if (n === 1) {
          // Startup completes immediately
          return Promise.resolve({ ok: true, status: 200, async json() { return { ok: true, totalRawBytes: 100, totalReturnedBytes: 0 }; } });
        }
        return new Promise((resolve) => {
          statsResolvers.push(() =>
            resolve({ ok: true, status: 200, async json() { return { ok: true, totalRawBytes: n * 1024, totalReturnedBytes: 0 }; } })
          );
        });
      }
      return undefined;
    }
  });
  await flushMicrotasks();
  assert.equal(statsCount, 1);

  // Start refresh A (stats #2)
  const pA = vmEnv.evalExpr("refreshData(false)");
  await flushMicrotasks(4);
  assert.equal(statsResolvers.length, 1);

  // Preempt A with refresh B (stats #3)
  const pB = vmEnv.evalExpr("refreshData(false, { forceRestart: true })");
  await flushMicrotasks(4);
  assert.equal(statsResolvers.length, 2);

  // Queue follow-up while B is still in flight
  vmEnv.evalExpr("refreshData(false, { queueIfInFlight: true })");
  assert.equal(vmEnv.evalExpr("pendingFollowUpAutoRefresh"), true);

  // Now let preempted A settle BEFORE B finishes
  statsResolvers[0]();
  await pA;
  await flushMicrotasks(6);
  assert.equal(
    vmEnv.evalExpr("pendingFollowUpAutoRefresh"),
    true,
    "Preempted refresh A's .finally() must NOT consume pendingFollowUpAutoRefresh owned by B"
  );
  assert.equal(statsCount, 3, "No dropped follow-up attempt while B is in flight");

  // Now let B finish -> B's .finally() MUST consume pendingFollowUpAutoRefresh and trigger refresh C (stats #4)
  statsResolvers[1]();
  await pB;
  await flushMicrotasks(8);
  assert.equal(vmEnv.evalExpr("pendingFollowUpAutoRefresh"), false);
  assert.equal(statsCount, 4, "Queued follow-up refresh C must fire after B completes");
  statsResolvers[2]?.();
  await flushMicrotasks();
});

// =============================================================================
// F-38: Async settings race conditions (cutoff rollback, toggles, safety audit)
// =============================================================================
test("F-38: changeCutoff rollback preserves unrelated cachedStats; toggles & safety monitor guard seq and hostSwitchEpoch", async () => {
  const pending = { cutoff: [], cli: [], dedup: [], safety: [] };
  const vmEnv = createDashboardVm({
    fetchImpl: (url, _opts, body) => {
      if (url === "/api/cutoff") {
        return new Promise((resolve) => pending.cutoff.push({ resolve, body }));
      }
      if (url === "/api/cli-filter") {
        return new Promise((resolve) => pending.cli.push({ resolve, body }));
      }
      if (url === "/api/read-dedup") {
        return new Promise((resolve) => pending.dedup.push({ resolve, body }));
      }
      if (url === "/api/safety-audit") {
        return new Promise((resolve) => pending.safety.push({ resolve, body }));
      }
      return undefined;
    }
  });
  await flushMicrotasks();

  // 1. changeCutoff rollback preserves unrelated cachedStats fields mutated while request was in flight
  vmEnv.evalExpr(`
    cachedStats = { cutoffBytes: 16384, conversationCutoffBytes: 16384, totalRawBytes: 50000, cliFilterEnabled: false, unrelatedFlag: 'keep' };
    updateCutoffDropdown(cachedStats);
  `);
  const cutoffP = vmEnv.evalExpr("changeCutoff('32768')");
  await flushMicrotasks(4);
  vmEnv.evalExpr("cachedStats.totalRawBytes = 99999; cachedStats.cliFilterEnabled = true;");
  pending.cutoff.shift().resolve({ ok: false, status: 500, async json() { return { error: "fail" }; } });
  await cutoffP;
  assert.equal(vmEnv.evalExpr("cachedStats.cutoffBytes"), 16384, "cutoffBytes must roll back");
  assert.equal(vmEnv.getEl("cutoff-select").value, "16384");
  assert.equal(vmEnv.evalExpr("cachedStats.totalRawBytes"), 99999, "unrelated totalRawBytes must NOT be clobbered");
  assert.equal(vmEnv.evalExpr("cachedStats.cliFilterEnabled"), true, "unrelated cliFilterEnabled must NOT be clobbered");
  assert.equal(vmEnv.evalExpr("cachedStats.unrelatedFlag"), "keep");

  // 2. Rapid toggleCliFilter: late failure of #1 must NOT revert #2
  vmEnv.evalExpr("updateFeaturePill('toggle-cli-filter-btn', t('cliFilterLabel'), true);");
  const cli1 = vmEnv.evalExpr("toggleCliFilter()"); // true -> false
  const cli2 = vmEnv.evalExpr("toggleCliFilter()"); // false -> true
  await flushMicrotasks(4);
  assert.equal(vmEnv.getEl("toggle-cli-filter-btn").dataset.enabled, "1");
  pending.cli[1].resolve({ ok: true, status: 200, async json() { return { ok: true, cliFilterEnabled: true }; } });
  await cli2;
  pending.cli[0].resolve({ ok: false, status: 500, async json() { return { error: "late-err" }; } });
  await cli1;
  assert.equal(vmEnv.getEl("toggle-cli-filter-btn").dataset.enabled, "1", "Late failure of toggle #1 must NOT roll back toggle #2");

  // 3. toggleReadDedup late failure after hostSwitchEpoch change must NOT clobber new conversation's pill
  vmEnv.evalExpr("updateFeaturePill('toggle-read-dedup-btn', t('readDedupLabel'), true);");
  const dedup1 = vmEnv.evalExpr("toggleReadDedup()"); // true -> false
  await flushMicrotasks(4);
  vmEnv.evalExpr("++hostSwitchEpoch; updateFeaturePill('toggle-read-dedup-btn', t('readDedupLabel'), false);");
  pending.dedup.shift().resolve({ ok: false, status: 500, async json() { return { error: "stale-conv" }; } });
  await dedup1;
  assert.equal(vmEnv.getEl("toggle-read-dedup-btn").dataset.enabled, "0", "Stale toggleReadDedup rollback across hostSwitchEpoch must be ignored");

  // 4. Safety monitor out-of-order refresh vs toggleSafetyDesktopNotify + hostSwitchEpoch guard
  const saRefreshP = vmEnv.evalExpr("refreshSafetyAudit(false)");
  const saToggleP = vmEnv.evalExpr("toggleSafetyDesktopNotify()");
  await flushMicrotasks(4);
  // Newer toggle resolves first with enabled=true
  pending.safety[1].resolve({
    ok: true,
    status: 200,
    async json() { return { status: "ok", severity: "none", desktopNotify: { enabled: true, source: "sqlite" } }; }
  });
  await saToggleP;
  assert.equal(vmEnv.getEl("safety-notify-btn").dataset.enabled, "1");
  // Older refresh resolves second with stale enabled=false -> MUST be discarded!
  pending.safety[0].resolve({
    ok: true,
    status: 200,
    async json() { return { status: "ok", severity: "none", desktopNotify: { enabled: false, source: "sqlite" } }; }
  });
  await saRefreshP;
  assert.equal(vmEnv.getEl("safety-notify-btn").dataset.enabled, "1", "Out-of-order refreshSafetyAudit must NOT overwrite newer toggle");

  // Safety refresh resolving after hostSwitchEpoch increment must be discarded
  const saEpochP = vmEnv.evalExpr("refreshSafetyAudit(true)");
  await flushMicrotasks(4);
  vmEnv.evalExpr("++hostSwitchEpoch;");
  pending.safety[2].resolve({
    ok: true,
    status: 200,
    async json() { return { status: "429_avalanche", severity: "critical", desktopNotify: { enabled: false, source: "sqlite" } }; }
  });
  await saEpochP;
  assert.equal(vmEnv.getEl("safety-notify-btn").dataset.enabled, "1", "Stale safety refresh across hostSwitchEpoch must be discarded");
});

// =============================================================================
// F-39: renderUpdateSourceUi() called on initialization and language switches
// =============================================================================
test("F-39: persisted official/cn update source renders accurately on initialization and language switches", async () => {
  const vmEnv = createDashboardVm({
    initialStorage: { agyDartUpdateSource: "cn" }
  });
  await flushMicrotasks();

  const label = vmEnv.getEl("update-source-label");
  assert.equal(label.textContent, "CN Mirror", "Initialization must render persisted 'cn' source instead of 'Auto'");
  const cnBtn = vmEnv.updateSourceBtns.find((b) => b.getAttribute("data-update-source") === "cn");
  const autoBtn = vmEnv.updateSourceBtns.find((b) => b.getAttribute("data-update-source") === "auto");
  assert.equal(cnBtn.getAttribute("aria-pressed"), "true");
  assert.equal(cnBtn.classList.contains("is-on"), true);
  assert.equal(autoBtn.getAttribute("aria-pressed"), "false");

  // Switch to ZH -> label and buttons translate while preserving 'cn' selection
  vmEnv.evalExpr("setLanguage('zh', false)");
  assert.equal(label.textContent, "国内镜像");
  assert.equal(cnBtn.textContent, "国内镜像");
  assert.equal(cnBtn.getAttribute("aria-pressed"), "true");

  // Select official -> persists and translates back on EN switch
  vmEnv.evalExpr("setUpdateSource('official')");
  assert.equal(label.textContent, "官方直连");
  vmEnv.evalExpr("setLanguage('en', false)");
  assert.equal(label.textContent, "Official");
});

// =============================================================================
// F-40: Main dashboard theme/palette changes sync to open popout/island
// =============================================================================
test("F-40: main dashboard user theme/palette changes emit /api/popout setTheme while startup remains silent", async () => {
  const vmEnv = createDashboardVm({ hasSidecar: true, nativeConvId: "conv-main-theme", locationSearch: "" });
  await flushMicrotasks();

  const getSetThemes = () => vmEnv.fetchCalls.filter((c) => c.url === "/api/popout" && c.body.action === "setTheme");

  // Startup (non-popout) must NOT emit unsolicited setTheme (preserves existing popout test contract)
  assert.equal(getSetThemes().length, 0, "Non-popout startup must not emit setTheme");

  // Non-persisted applyThemeMode(..., false) also stays silent
  vmEnv.evalExpr("applyThemeMode('light', false)");
  assert.equal(getSetThemes().length, 0);

  // User palette selection in main dashboard syncs to open popout/island
  vmEnv.evalExpr("selectPaletteMode('sakura')");
  assert.equal(getSetThemes().length, 1);
  assert.deepEqual(getSetThemes()[0].body, { action: "setTheme", theme: "light", palette: "sakura" });

  // User theme selection in main dashboard syncs to open popout/island
  vmEnv.evalExpr("selectThemeMode('mocha')");
  assert.equal(getSetThemes().length, 2);
  assert.deepEqual(getSetThemes()[1].body, { action: "setTheme", theme: "mocha", palette: "sakura" });

  // Identical selection deduplicates
  vmEnv.evalExpr("selectThemeMode('mocha')");
  assert.equal(getSetThemes().length, 2, "Unchanged theme/palette must deduplicate setTheme");

  // cycleThemeMode and togglePaletteMode also sync from main dashboard
  vmEnv.evalExpr("cycleThemeMode()");
  assert.equal(getSetThemes().length, 3);
  assert.deepEqual(getSetThemes()[2].body, { action: "setTheme", theme: "light", palette: "sakura" });
});

// =============================================================================
// F-41: jumpToConversation & consumePendingJumpIfEligible advance hostSwitchEpoch + seqs
// =============================================================================
test("F-41: jumpToConversation and consumePendingJumpIfEligible increment hostSwitchEpoch and seqs to block stale responses", async () => {
  const deferredStats = [];
  const vmEnv = createDashboardVm({
    hasSidecar: true,
    nativeConvId: "conv-old",
    workspaceUris: ["file:///e:/work/agy-dart"],
    fetchImpl: (url, _opts, body) => {
      if (url === "/api/stats") {
        if (body.conversationId === "conv-old" && deferredStats.length === 0) {
          return new Promise((resolve) => {
            deferredStats.push(() =>
              resolve({ ok: true, status: 200, async json() { return { ok: true, totalRawBytes: 888888, totalReturnedBytes: 0 }; } })
            );
          });
        }
        return Promise.resolve({
          ok: true,
          status: 200,
          async json() { return { ok: true, totalRawBytes: 2048, totalReturnedBytes: 0 }; }
        });
      }
      if (url === "/api/watchdog/action" && body.action === "focusConversation") {
        return Promise.resolve({
          ok: true,
          status: 200,
          async json() {
            return {
              ok: true,
              conversationId: body.conversationId,
              pendingJump: { jumpId: "jump-local-1", conversationId: body.conversationId },
              status: { ok: true, enabled: true, current: { conversationId: body.conversationId }, sessions: [] }
            };
          }
        });
      }
      return undefined;
    }
  });
  await flushMicrotasks(4);
  assert.equal(deferredStats.length, 1, "Initial conv-old stats request should be in flight");

  // 1. jumpToConversation normal click-to-jump increments hostSwitchEpoch and rejects stale conv-old response
  const epochBeforeJump = vmEnv.evalExpr("hostSwitchEpoch");
  await vmEnv.evalExpr("jumpToConversation('conv-new')");
  await flushMicrotasks(8);
  const epochAfterJump = vmEnv.evalExpr("hostSwitchEpoch");
  assert.ok(epochAfterJump > epochBeforeJump, "jumpToConversation must increment hostSwitchEpoch");

  // Resolve stale conv-old response late -> MUST NOT overwrite conv-new's 2.0 KB
  deferredStats[0]();
  await flushMicrotasks(8);
  assert.equal(vmEnv.getEl("total-raw").innerText, "2.0 KB", "Stale conv-old response must not overwrite conv-new");

  // 2. jumpToConversation fromPendingJump also increments hostSwitchEpoch
  const epochBeforePending = vmEnv.evalExpr("hostSwitchEpoch");
  await vmEnv.evalExpr("jumpToConversation('conv-third', { fromPendingJump: true, jumpId: 'jump-remote-2' })");
  await flushMicrotasks(8);
  assert.ok(vmEnv.evalExpr("hostSwitchEpoch") > epochBeforePending, "fromPendingJump must increment hostSwitchEpoch");

  // 3. consumePendingJumpIfEligible local-originated branch increments hostSwitchEpoch + watchdogActionSeq + searchRequestSeq + refreshSeq
  const beforeLocal = vmEnv.evalExpr("({ epoch: hostSwitchEpoch, wdSeq: watchdogActionSeq, sSeq: searchRequestSeq, rSeq: refreshSeq })");
  vmEnv.evalExpr("rememberBoundedId(localOriginatedJumpIds, 'jump-local-99');");
  await vmEnv.evalExpr(`
    consumePendingJumpIfEligible({
      pendingJump: {
        jumpId: 'jump-local-99',
        conversationId: 'conv-fourth',
        cwd: 'e:/work/agy-dart',
        workspaceLabel: 'agy-dart'
      }
    })
  `);
  await flushMicrotasks(8);
  const afterLocal = vmEnv.evalExpr("({ epoch: hostSwitchEpoch, wdSeq: watchdogActionSeq, sSeq: searchRequestSeq, rSeq: refreshSeq })");
  assert.ok(afterLocal.epoch > beforeLocal.epoch, "consumePendingJumpIfEligible must increment hostSwitchEpoch");
  assert.ok(afterLocal.wdSeq > beforeLocal.wdSeq, "consumePendingJumpIfEligible must increment watchdogActionSeq");
  assert.ok(afterLocal.sSeq > beforeLocal.sSeq, "consumePendingJumpIfEligible must increment searchRequestSeq");
  assert.ok(afterLocal.rSeq > beforeLocal.rSeq, "consumePendingJumpIfEligible must increment refreshSeq");
});

// =============================================================================
// F-42: Companion server listen/close race + host-liveness probe hardening
// =============================================================================
test("F-42: closing companion server during listen leaves no orphan port, and probeSingleLoopbackBind unrefs/destroys sockets/never deadlocks", async () => {
  // 1. Companion server listen/close race
  await withIsolatedRuntimeEnv(async () => {
    const startP = ensurePopoutCompanionServer();
    // Close immediately while listen() is still in flight
    closePopoutCompanionServer();
    const res = await startP;
    assert.equal(res.ok, false, "Closing while listen is in flight must not return a live server");

    const statusAfterRace = await handlePopoutMutation({ action: "status" });
    assert.equal(statusAfterRace.popoutUrl, "", "No orphan companion URL may remain after close-during-listen");

    // Subsequent start still works cleanly
    const fresh = await ensurePopoutCompanionServer();
    assert.equal(fresh.ok, true);
    assert.match(fresh.url, /^http:\/\/127\.0\.0\.1:\d+\/\?popout=1$/);
    closePopoutCompanionServer();
  });

  // 2. probeSingleLoopbackBind unref + socket tracking/destroy + close timeout (no deadlock)
  let unrefCalls = 0;
  let socketDestroyed = false;
  let closeCalled = false;
  const fakeCreateServer = () => {
    const srv = new EventEmitter();
    srv.unref = () => { unrefCalls += 1; };
    srv.listen = () => {
      queueMicrotask(() => {
        const fakeSock = new EventEmitter();
        fakeSock.destroy = () => {
          socketDestroyed = true;
          fakeSock.emit("close");
        };
        srv.emit("connection", fakeSock);
        srv.emit("listening");
      });
    };
    srv.close = () => {
      closeCalled = true;
      // Intentionally NEVER invoke close callback to verify closeTimeoutMs prevents deadlock
    };
    return srv;
  };

  const startedAt = Date.now();
  // probeSingleLoopbackBind intentionally unrefs its closeTimeoutId so production shutdown
  // never hangs; keep a scoped ref'd timer while awaiting the pure-JS fake server on Node 22.
  const keepLoopAlive = setTimeout(() => {}, 1000);
  let state;
  try {
    state = await probeSingleLoopbackBind(45678, "127.0.0.1", {
      createServerFn: fakeCreateServer,
      probeTimeoutMs: 500,
      closeTimeoutMs: 40
    });
  } finally {
    clearTimeout(keepLoopAlive);
  }
  const elapsedMs = Date.now() - startedAt;
  assert.equal(state, "free");
  assert.ok(unrefCalls >= 1, "probeSingleLoopbackBind must call srv.unref()");
  assert.equal(socketDestroyed, true, "Accepted probe socket must be tracked and destroyed");
  assert.equal(closeCalled, true);
  assert.ok(elapsedMs < 400, `Close timeout must prevent hang, took ${elapsedMs}ms`);

  // Verify createHostLivenessGuard does NOT deadlock probeInFlight across ticks when close hangs
  let probeInvocations = 0;
  const guard = createHostLivenessGuard({
    ppid: 0,
    lsAddress: "127.0.0.1:45678",
    graceMs: 0,
    probeIntervalMs: 1000,
    confirmCount: 2,
    isPidAlive: () => null,
    probePortFree: async () => {
      probeInvocations += 1;
      const res = await probeSingleLoopbackBind(45678, "127.0.0.1", {
        createServerFn: fakeCreateServer,
        probeTimeoutMs: 200,
        closeTimeoutMs: 20
      });
      return res === "free";
    },
    onHostGone: () => {},
    setIntervalFn: () => ({ unref() {} }),
    clearIntervalFn: () => {}
  });
  guard.start();
  await new Promise((r) => setTimeout(r, 60));
  guard.stop();
  assert.equal(probeInvocations, 1);
});

// =============================================================================
// P3.5: HTTP 413 responses include Connection: close
// =============================================================================
test("P3.5: standalone HTTP 413 oversized body responses include Connection: close across endpoints", async () => {
  await withIsolatedRuntimeEnv(async () => {
    const srv = createStandaloneServer({ maxBodyBytes: 128, safetyRemotePollMs: 0 });
    try {
      const { port, baseUrl } = await listenEphemeral(srv);
      const html = await (await fetch(`${baseUrl}/`)).text();
      const csrfToken = html.match(/<meta name="agy-dart-token" content="([^"]+)"/)[1];
      const hugeBody = JSON.stringify({ pad: "x".repeat(512) });

      for (const ep of ["/api/stats", "/api/search", "/api/cutoff", "/api/version", "/api/quota"]) {
        const res = await new Promise((resolve, reject) => {
          const req = http.request(
            {
              host: "127.0.0.1",
              port,
              path: ep,
              method: "POST",
              headers: {
                "Content-Type": "application/json",
                "X-Agy-Dart-Token": csrfToken,
                "Content-Length": Buffer.byteLength(hugeBody)
              }
            },
            (r) => {
              let body = "";
              r.setEncoding("utf8");
              r.on("data", (d) => { body += d; });
              r.on("end", () => resolve({ status: r.statusCode, headers: r.headers, body }));
            }
          );
          req.on("error", reject);
          req.end(hugeBody);
        });
        assert.equal(res.status, 413, `${ep} must return HTTP 413`);
        assert.equal(
          String(res.headers.connection || "").toLowerCase(),
          "close",
          `${ep} HTTP 413 must include Connection: close`
        );
      }
    } finally {
      await new Promise((resolve) => srv.close(resolve));
    }
  });
});

// =============================================================================
// P3.10: closeRuntimeStore calls resetParsedDiagCache() clearing both caches
// =============================================================================
test("P3.10: closeRuntimeStore calls resetParsedDiagCache() and clears both parsedDiagCache and lastValidDiagCache", async () => {
  await withIsolatedRuntimeEnv(async ({ tmpDir, dbPath }) => {
    // 1. Seed parsedDiagCache directly
    resetParsedDiagCache();
    setParsedDiagCacheEntry("direct-test-key", { mtimeMs: 1, size: 1, ttlSec: 300, diag: { ok: true } });
    assert.equal(getParsedDiagCacheSize(), 1);

    // 2. Also populate lastValidDiagCache by parsing a real transcript via /api/cache-diag, then deleting it
    const txDir = path.join(tmpDir, "brain", "conv-p310", ".system_generated", "logs");
    fs.mkdirSync(txDir, { recursive: true });
    const txPath = path.join(txDir, "transcript.jsonl");
    const nowMs = Date.now();
    const nowIso = new Date(nowMs).toISOString();
    fs.writeFileSync(
      txPath,
      [
        JSON.stringify({ type: "USER_INPUT", timestamp: nowIso, content: "hello" }),
        JSON.stringify({
          type: "PLANNER_RESPONSE",
          timestamp: nowIso,
          model: "gemini-4-neon",
          usage: { input_tokens: 24000, cache_read_input_tokens: 20000, output_tokens: 200 },
          content: "world"
        })
      ].join("\n") + "\n",
      "utf8"
    );
    const seedStore = new ContextModeStore({ dbPath });
    try {
      seedStore.open();
      writeWatchdogLease(seedStore, {
        conversationId: "conv-p310",
        phase: WATCHDOG_PHASES.IDLE,
        startedTs: nowMs - 5000,
        updatedTs: nowMs,
        lastHeartbeatTs: nowMs,
        transcriptPath: txPath,
        transcriptSize: fs.statSync(txPath).size,
        transcriptMtimeMs: nowMs,
        hookEvent: "Stop"
      });
    } finally {
      seedStore.close();
    }
    const routes = new Map();
    registerSidecarRoutes({ api(route, handler, method) { routes.set(`${method}:${route}`, handler); } });
    const callCacheDiag = (body) => routes.get("POST:/api/cache-diag")(body);

    const diag1 = callCacheDiag({ scope: "conversation", conversationId: "conv-p310" });
    assert.equal(diag1.transcriptFound, true);
    assert.equal(diag1.currentContextTokens, 44000);
    assert.ok(getParsedDiagCacheSize() >= 1);

    // Remove transcript so only lastValidDiagCache grace entry could return tokens
    fs.unlinkSync(txPath);
    const graceHit = callCacheDiag({ scope: "conversation", conversationId: "conv-p310" });
    assert.equal(graceHit.transcriptFound, true, "Within grace window before closeRuntimeStore, lastValidDiagCache serves entry");
    assert.equal(graceHit.currentContextTokens, 44000);

    // Now closeRuntimeStore() MUST call resetParsedDiagCache() and wipe BOTH parsedDiagCache and lastValidDiagCache!
    closeRuntimeStore();
    assert.equal(getParsedDiagCacheSize(), 0, "closeRuntimeStore must clear parsedDiagCache");
    const afterClose = callCacheDiag({ scope: "conversation", conversationId: "conv-p310" });
    assert.equal(afterClose.transcriptFound, false, "closeRuntimeStore must clear lastValidDiagCache too");
  });
});
