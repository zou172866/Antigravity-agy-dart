import assert from "node:assert/strict";
import { execFile, execFileSync } from "node:child_process";
import fs from "node:fs";
import http from "node:http";
import os from "node:os";
import path from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";
import vm from "node:vm";

import {
  DEFAULT_POPOUT_HEIGHT,
  DEFAULT_POPOUT_WIDTH,
  FIREFOX_POPOUT_USER_CHROME_CSS,
  FIREFOX_POPOUT_USER_JS,
  FIREFOX_PROFILE_MANAGED_END,
  FIREFOX_PROFILE_MANAGED_START,
  POPOUT_ANTI_THROTTLE_ARGS,
  POPOUT_CHROME_THEMES,
  POPOUT_ISLAND_MAC_SCRIPT,
  POPOUT_ISLAND_WIN_SCRIPT,
  POPOUT_WINDOW_TITLE,
  WIN32_WINDOW_HELPER_PS,
  buildNativeIslandLaunchSpec,
  buildPopoutLaunchSpec,
  closeExistingPopoutWindows,
  findFirefoxBrowser,
  findPopoutBrowser,
  focusExistingPopoutWindow,
  hexToChromiumArgbInt32,
  isFirefoxProfileLocked,
  isSafeLoopbackPopoutUrl,
  lookupWindowsAppPath,
  openPopoutCompanionWindow,
  parsePopoutBrowserPath,
  prepareFirefoxPopoutProfileDir,
  preparePopoutProfileDir,
  resolveCustomPopoutBrowserPath,
  resolvePopoutChromeColors,
  resolvePopoutProfileDir,
  setPopoutWindowAlwaysOnTop,
  setPopoutWindowTheme
} from "../sidecars/dashboard/popout-window.mjs";
import {
  ISLAND_STATE_ROUTE,
  ISLAND_STREAM_ROUTE,
  POPOUT_ROUTE,
  closeRuntimeStore,
  createStandaloneServer,
  getLastSidecarHostFocus,
  handlePopoutMutation,
  parsePopoutCliArgs,
  registerSidecarRoutes,
  resetParsedDiagCache
} from "../sidecars/dashboard/server.mjs";
import {
  CONFIG_DEFAULTS,
  getConfigSnapshot,
  parsePopoutBrowser,
  resetConfigCache
} from "../context/lib/config.js";
import { isCliTranscriptPath, recordHookLeaseTransition, WATCHDOG_PHASES } from "../context/lib/watchdog-lease-core.js";
import { WatchdogMonitor } from "../context/lib/watchdog.js";
import {
  createAnnotationViewObserver,
  parseAnnotationViewMetadata,
  parseSummaryTimestampMs
} from "../context/lib/watchdog-summaries.js";
import { readDashboardHtml } from "./helpers/dashboard-html.mjs";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const REPO_ROOT = path.resolve(__dirname, "..");

function createPopoutDashboardVm({
  hasSidecar = false,
  nativeConvId = "",
  locationSearch = "?popout=1",
  fetchImpl = null,
  workerCtor = undefined
} = {}) {
  const html = readDashboardHtml();
  const scriptMatch = html.match(/<script>([\s\S]*?)<\/script>/);
  assert.ok(scriptMatch, "dashboard HTML must contain inline <script>");

  const elements = new Map();
  const makeClassList = (el) => ({
    add: (...cls) => {
      const cur = new Set(String(el.className || "").split(/\s+/).filter(Boolean));
      for (const c of cls) if (c) cur.add(c);
      el.className = Array.from(cur).join(" ");
    },
    remove: (...cls) => {
      const cur = new Set(String(el.className || "").split(/\s+/).filter(Boolean));
      for (const c of cls) cur.delete(c);
      el.className = Array.from(cur).join(" ");
    },
    contains: (c) => String(el.className || "").split(/\s+/).includes(c)
  });

  const getEl = (id) => {
    if (!elements.has(id)) {
      const el = {
        id,
        className: "",
        innerText: "",
        textContent: "",
        innerHTML: "",
        title: "",
        value: "",
        disabled: false,
        hidden: false,
        style: {},
        dataset: {},
        attributes: {},
        options: [],
        children: [],
        setAttribute(k, v) {
          this.attributes[k] = String(v);
        },
        getAttribute(k) {
          return this.attributes[k] ?? null;
        },
        removeAttribute(k) {
          delete this.attributes[k];
        },
        addEventListener() {},
        scrollIntoView() {}
      };
      el.classList = makeClassList(el);
      elements.set(id, el);
    }
    return elements.get(id);
  };

  let nextIntervalId = 1;
  const intervals = new Map();
  let nextTimeoutId = 1;
  const timeouts = new Map();
  const fetchCalls = [];

  const defaultFetch = async (url, opts = {}) => {
    const parsedBody = opts.body ? JSON.parse(opts.body) : {};
    fetchCalls.push({ url, opts, body: parsedBody });
    if (typeof fetchImpl === "function") {
      return fetchImpl(url, opts, parsedBody);
    }
    if (url === "/api/popout") {
      if (parsedBody.action === "status") {
        return {
          ok: true,
          status: 200,
          async json() {
            return { ok: true, alwaysOnTop: false, alwaysOnTopSupported: true, windowTitle: POPOUT_WINDOW_TITLE };
          }
        };
      }
      if (parsedBody.action === "setAlwaysOnTop") {
        return {
          ok: true,
          status: 200,
          async json() {
            return {
              ok: true,
              pinned: Boolean(parsedBody.enabled),
              alwaysOnTop: Boolean(parsedBody.enabled),
              alwaysOnTopSupported: true
            };
          }
        };
      }
      return {
        ok: true,
        status: 200,
        async json() {
          return { ok: true, launched: true, focusedExisting: false, alwaysOnTop: false, alwaysOnTopSupported: true };
        }
      };
    }
    if (url === "/api/stats") {
      return { ok: true, status: 200, async json() { return { ok: true, totalRawBytes: 1000, totalReturnedBytes: 200 }; } };
    }
    if (url === "/api/doctor") {
      return { ok: true, status: 200, async json() { return { status: "HEALTHY", dbSizeBytes: 4096, walSizeBytes: 0 }; } };
    }
    if (url === "/api/cache-diag") {
      return { ok: true, status: 200, async json() { return { ok: true, transcriptFound: false }; } };
    }
    if (url === "/api/watchdog") {
      return {
        ok: true,
        status: 200,
        async json() {
          return { ok: true, enabled: true, current: null, sessions: [], alertingSessions: [], lastHostFocused: null };
        }
      };
    }
    if (url === "/api/resume") {
      return { ok: true, status: 200, async json() { return { recentSources: [], recentEvents: [] }; } };
    }
    return { ok: true, status: 200, async json() { return { ok: true }; } };
  };

  let currentNativeConvId = nativeConvId;
  const sidecarObj = hasSidecar
    ? {
        get conversationId() {
          return currentNativeConvId;
        },
        set conversationId(v) {
          currentNativeConvId = v;
        },
        fetch: defaultFetch,
        async getWorkspaceUris() {
          return [];
        },
        onWorkspaceChange() {
          return () => {};
        },
        ui: { toggleConversation() {} }
      }
    : undefined;

  const docElAttrs = {};
  const copiedTexts = [];
  const docListeners = new Map();
  const winListeners = new Map();
  const addListenerTo = (map, type, fn) => {
    if (!map.has(type)) map.set(type, new Set());
    map.get(type).add(fn);
  };
  const removeListenerFrom = (map, type, fn) => {
    map.get(type)?.delete(fn);
  };
  const dispatchTo = (map, type, ev = {}) => {
    for (const fn of Array.from(map.get(type) || [])) {
      fn(ev);
    }
  };
  const doc = {
    title: "",
    documentElement: {
      lang: "en",
      dataset: {},
      attributes: docElAttrs,
      setAttribute(k, v) {
        docElAttrs[k] = String(v);
      },
      getAttribute(k) {
        return docElAttrs[k] ?? null;
      },
      removeAttribute(k) {
        delete docElAttrs[k];
      },
      classList: { add() {}, remove() {} }
    },
    hidden: false,
    hasFocus: () => true,
    body: { appendChild() {}, removeChild() {} },
    getElementById: (id) => getEl(id),
    querySelector: () => null,
    querySelectorAll: () => [],
    createElement: () => ({ value: "", style: {}, setAttribute() {}, focus() {}, select() {} }),
    execCommand: () => false,
    addEventListener(type, fn) {
      addListenerTo(docListeners, type, fn);
    },
    removeEventListener(type, fn) {
      removeListenerFrom(docListeners, type, fn);
    }
  };

  const sandbox = {
    console: { log() {}, warn() {}, error() {} },
    Date,
    Math,
    JSON,
    Number,
    String,
    Boolean,
    Array,
    Object,
    Set,
    Map,
    RegExp,
    Error,
    Promise,
    Headers,
    AbortController,
    URLSearchParams,
    encodeURIComponent,
    decodeURIComponent,
    queueMicrotask: (fn) => Promise.resolve().then(fn),
    setTimeout: (fn, delayMs = 0) => {
      const id = nextTimeoutId++;
      timeouts.set(id, { fn, delayMs });
      return id;
    },
    clearTimeout: (id) => {
      timeouts.delete(id);
    },
    setInterval: (fn, delayMs = 0) => {
      const id = nextIntervalId++;
      intervals.set(id, { fn, delayMs });
      return id;
    },
    clearInterval: (id) => {
      intervals.delete(id);
    },
    localStorage: {
      _m: new Map(),
      getItem(k) {
        return this._m.has(k) ? this._m.get(k) : null;
      },
      setItem(k, v) {
        this._m.set(k, String(v));
      }
    },
    sessionStorage: {
      _m: new Map(),
      getItem(k) {
        return this._m.has(k) ? this._m.get(k) : null;
      },
      setItem(k, v) {
        this._m.set(k, String(v));
      }
    },
    navigator: {
      language: "en-US",
      clipboard: {
        async writeText(txt) {
          copiedTexts.push(String(txt));
        }
      }
    },
    document: doc,
    fetch: defaultFetch,
    ...(typeof workerCtor === "function" ? { Worker: workerCtor } : {}),
    window: null
  };
  sandbox.window = {
    location: { search: locationSearch },
    sidecar: sidecarObj,
    addEventListener(type, fn) {
      addListenerTo(winListeners, type, fn);
    },
    removeEventListener(type, fn) {
      removeListenerFrom(winListeners, type, fn);
    },
    matchMedia: () => ({ matches: true, addEventListener() {}, removeEventListener() {} })
  };
  sandbox.self = sandbox.window;
  sandbox.globalThis = sandbox;

  const ctx = vm.createContext(sandbox);
  vm.runInContext(scriptMatch[1], ctx, { filename: "dashboard-popout-test.js" });

  return {
    ctx,
    doc,
    docElAttrs,
    copiedTexts,
    getEl,
    intervals,
    timeouts,
    fetchCalls,
    dispatchDocEvent: (type, ev) => dispatchTo(docListeners, type, ev),
    dispatchWinEvent: (type, ev) => dispatchTo(winListeners, type, ev),
    evalExpr: (expr) => vm.runInContext(expr, ctx)
  };
}

async function flushMicrotasks(rounds = 8) {
  for (let i = 0; i < rounds; i += 1) {
    await Promise.resolve();
  }
}

async function listenEphemeral(server) {
  await new Promise((resolve, reject) => {
    server.once("error", reject);
    server.listen(0, "127.0.0.1", resolve);
  });
  const addr = server.address();
  assert.ok(addr && typeof addr === "object" && addr.port > 0);
  return { port: addr.port, baseUrl: `http://127.0.0.1:${addr.port}` };
}

async function withIsolatedRuntimeEnv(fn, prefix = "agy-dart-popout-iso-") {
  const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), prefix));
  const prevDbPath = process.env.AGY_DART_DB_PATH;
  const prevCfgPath = process.env.AGY_DART_CONFIG_PATH;
  process.env.AGY_DART_DB_PATH = path.join(tmpDir, "context.db");
  process.env.AGY_DART_CONFIG_PATH = path.join(tmpDir, "config.json");
  resetConfigCache();
  closeRuntimeStore();
  try {
    return await fn(tmpDir);
  } finally {
    closeRuntimeStore();
    resetConfigCache();
    if (prevDbPath === undefined) delete process.env.AGY_DART_DB_PATH;
    else process.env.AGY_DART_DB_PATH = prevDbPath;
    if (prevCfgPath === undefined) delete process.env.AGY_DART_CONFIG_PATH;
    else process.env.AGY_DART_CONFIG_PATH = prevCfgPath;
    fs.rmSync(tmpDir, { recursive: true, force: true });
  }
}

test("v1.13.0-1: isSafeLoopbackPopoutUrl & buildPopoutLaunchSpec enforce loopback-only URLs and Chromium --app args", () => {
  assert.equal(isSafeLoopbackPopoutUrl("http://127.0.0.1:43210/?popout=1"), true);
  assert.equal(isSafeLoopbackPopoutUrl("http://localhost:8080/"), true);
  assert.equal(isSafeLoopbackPopoutUrl("http://[::1]:9000/?popout=1"), true);

  assert.equal(isSafeLoopbackPopoutUrl("https://127.0.0.1:43210/?popout=1"), false);
  assert.equal(isSafeLoopbackPopoutUrl("http://example.com:8080/?popout=1"), false);
  assert.equal(isSafeLoopbackPopoutUrl("http://127.0.0.1/?popout=1"), false);
  assert.equal(isSafeLoopbackPopoutUrl("http://user:pass@127.0.0.1:8080/"), false);
  assert.equal(isSafeLoopbackPopoutUrl("http://127.0.0.1:8080/?a=1\n--evil"), false);
  assert.equal(isSafeLoopbackPopoutUrl("file:///C:/Windows/win.ini"), false);
  assert.equal(buildPopoutLaunchSpec("http://evil.example:8080/"), null);

  const edgePath = "C:\\Program Files (x86)\\Microsoft\\Edge\\Application\\msedge.exe";
  assert.equal(DEFAULT_POPOUT_WIDTH, 320);
  assert.equal(DEFAULT_POPOUT_HEIGHT, 200);
  const winAppSpec = buildPopoutLaunchSpec("http://127.0.0.1:51234/?popout=1", {
    platform: "win32",
    width: 200,
    height: 9999,
    env: {
      "ProgramFiles(x86)": "C:\\Program Files (x86)",
      USERPROFILE: "C:\\Users\\TestUser"
    },
    existsSync: (p) => p === edgePath
  });
  const expectedEdgeProfile = "C:\\Users\\TestUser\\.agy-dart\\popout-profile\\edge";
  assert.deepEqual(winAppSpec, {
    cmd: edgePath,
    args: [
      "--app=http://127.0.0.1:51234/?popout=1",
      "--window-size=320,1200",
      `--user-data-dir=${expectedEdgeProfile}`,
      ...POPOUT_ANTI_THROTTLE_ARGS
    ],
    mode: "app",
    browser: "edge",
    profileDir: expectedEdgeProfile
  });
  const winMinHeightSpec = buildPopoutLaunchSpec("http://127.0.0.1:51234/?popout=1", {
    platform: "win32",
    width: 320,
    height: 100,
    env: { "ProgramFiles(x86)": "C:\\Program Files (x86)" },
    existsSync: (p) => p === edgePath
  });
  assert.equal(winMinHeightSpec.args[1], "--window-size=320,150");
  assert.ok(winMinHeightSpec.args.includes("--disable-background-timer-throttling"));
  assert.ok(winMinHeightSpec.args.includes("--disable-renderer-backgrounding"));
  assert.ok(winMinHeightSpec.args.includes("--disable-backgrounding-occluded-windows"));
  assert.ok(winMinHeightSpec.args.includes("--disable-features=CalculateNativeWinOcclusion,IntensiveWakeUpThrottling"));
  assert.ok(winMinHeightSpec.args.includes("--disable-background-mode"));
  assert.ok(winMinHeightSpec.args.includes("--disable-session-crashed-bubble"));

  // Explicit profileDir=null omits --user-data-dir while retaining anti-throttle flags; unsafe relative/flag-like profileDir is ignored
  const noProfileSpec = buildPopoutLaunchSpec("http://127.0.0.1:51234/?popout=1", {
    platform: "win32",
    profileDir: null,
    env: { "ProgramFiles(x86)": "C:\\Program Files (x86)" },
    existsSync: (p) => p === edgePath
  });
  assert.equal(noProfileSpec.args.some((a) => a.startsWith("--user-data-dir=")), false);
  assert.equal(noProfileSpec.profileDir, undefined);
  const badProfileSpec = buildPopoutLaunchSpec("http://127.0.0.1:51234/?popout=1", {
    platform: "win32",
    profileDir: "--evil-flag",
    env: { "ProgramFiles(x86)": "C:\\Program Files (x86)" },
    existsSync: (p) => p === edgePath
  });
  assert.equal(badProfileSpec.args.some((a) => a.startsWith("--user-data-dir=")), false);

  const winFallback = buildPopoutLaunchSpec("http://127.0.0.1:51234/?popout=1", {
    platform: "win32",
    existsSync: () => false
  });
  assert.deepEqual(winFallback, {
    cmd: "explorer.exe",
    args: ["http://127.0.0.1:51234/?popout=1"],
    mode: "browser",
    browser: "default"
  });

  const macFallback = buildPopoutLaunchSpec("http://127.0.0.1:51234/?popout=1", {
    platform: "darwin",
    existsSync: () => false
  });
  assert.equal(macFallback.cmd, "open");

  const linuxFallback = buildPopoutLaunchSpec("http://127.0.0.1:51234/?popout=1", {
    platform: "linux",
    existsSync: () => false
  });
  assert.equal(linuxFallback.cmd, "xdg-open");
});

test("v1.13.0-2: openPopoutCompanionWindow & setPopoutWindowAlwaysOnTop suppress OS spawns under node --test and honor mocked Win32 focus/pin flows", async () => {
  const suppressed = await openPopoutCompanionWindow("http://127.0.0.1:43210/?popout=1", {
    platform: "win32",
    existsSync: () => false
  });
  assert.equal(suppressed.ok, true);
  assert.equal(suppressed.suppressedInTest, true);
  assert.equal(suppressed.launched, false);

  const spawned = [];
  const execCalls = [];
  const mockSpawn = (cmd, args, opts) => {
    spawned.push({ cmd, args, opts });
    return { on() {}, unref() {} };
  };
  const mockExecFocused = (file, args, opts, cb) => {
    execCalls.push({ file, action: opts?.env?.AGY_DART_POPOUT_WIN_ACTION, title: opts?.env?.AGY_DART_POPOUT_TITLE });
    cb(null, "FOCUSED\r\n");
  };

  const focusedRes = await openPopoutCompanionWindow("http://127.0.0.1:43210/?popout=1", {
    platform: "win32",
    focusExisting: true,
    existsSync: (file) => file.endsWith("msedge.exe"),
    spawnFn: mockSpawn,
    execFileFn: mockExecFocused
  });
  assert.equal(focusedRes.ok, true);
  assert.equal(focusedRes.focusedExisting, true);
  assert.equal(focusedRes.launched, false);
  assert.equal(spawned.length, 0, "must not spawn duplicate window when existing companion window was focused");
  assert.equal(execCalls[0].action, "focus");
  assert.equal(execCalls[0].title, POPOUT_WINDOW_TITLE);

  const mockExecLaunchAndConfigure = (file, args, opts, cb) => {
    const action = opts?.env?.AGY_DART_POPOUT_WIN_ACTION;
    execCalls.push({
      file,
      action,
      width: opts?.env?.AGY_DART_POPOUT_WIDTH,
      height: opts?.env?.AGY_DART_POPOUT_HEIGHT,
      pin: opts?.env?.AGY_DART_POPOUT_PIN
    });
    if (action === "focus") {
      cb(null, "NOT_FOUND\r\n");
      return;
    }
    if (action === "configure") {
      cb(null, "CONFIG_OK_PINNED\r\n");
      return;
    }
    cb(null, "NOOP\r\n");
  };
  const launchedRes = await openPopoutCompanionWindow("http://127.0.0.1:43210/?popout=1", {
    platform: "win32",
    focusExisting: true,
    existsSync: (file) => file.endsWith("msedge.exe"),
    spawnFn: mockSpawn,
    execFileFn: mockExecLaunchAndConfigure
  });
  assert.equal(launchedRes.ok, true);
  assert.equal(launchedRes.launched, true);
  assert.equal(launchedRes.focusedExisting, false);
  assert.equal(launchedRes.configured, true);
  assert.equal(launchedRes.alwaysOnTop, true);
  assert.equal(spawned.length, 1);
  assert.equal(spawned[0].opts.shell, false);
  assert.equal(spawned[0].opts.windowsHide, false);
  assert.equal(spawned[0].opts.detached, true);
  const cfgCall = execCalls.find((c) => c.action === "configure");
  assert.ok(cfgCall, "must run Win32 configure after launch to apply compact bounds and auto-pin");
  assert.equal(cfgCall.width, String(DEFAULT_POPOUT_WIDTH));
  assert.equal(cfgCall.height, String(DEFAULT_POPOUT_HEIGHT));
  assert.equal(cfgCall.pin, "1");

  const callsBeforeDefault = execCalls.length;
  const regularBrowser = await openPopoutCompanionWindow("http://127.0.0.1:43210/?popout=1", {
    platform: "win32", focusExisting: false, preferredBrowser: "default",
    spawnFn: mockSpawn, execFileFn: mockExecLaunchAndConfigure
  });
  assert.equal(regularBrowser.launched, true);
  assert.equal(regularBrowser.alwaysOnTopSupported, false);
  assert.equal(regularBrowser.configured, false);
  assert.equal(execCalls.length, callsBeforeDefault, "system browser tabs must never be closed, resized or pinned");

  const pinOk = await setPopoutWindowAlwaysOnTop(true, {
    platform: "win32",
    execFileFn: (_f, _a, opts, cb) => {
      assert.equal(opts.env.AGY_DART_POPOUT_WIN_ACTION, "pin");
      cb(null, "PIN_OK\n");
    }
  });
  assert.equal(pinOk.ok, true);
  assert.equal(pinOk.pinned, true);
  assert.equal(pinOk.found, true);

  const pinMissing = await setPopoutWindowAlwaysOnTop(false, {
    platform: "win32",
    execFileFn: (_f, _a, opts, cb) => {
      assert.equal(opts.env.AGY_DART_POPOUT_WIN_ACTION, "unpin");
      cb(null, "NOT_FOUND\n");
    }
  });
  assert.equal(pinMissing.ok, false);
  assert.equal(pinMissing.error, "popout_window_not_found");

  const pinUnsupported = await setPopoutWindowAlwaysOnTop(true, { platform: "darwin" });
  assert.equal(pinUnsupported.ok, false);
  assert.equal(pinUnsupported.supported, false);
  assert.equal(pinUnsupported.error, "always_on_top_unsupported_platform");

  const focusUnsupported = await focusExistingPopoutWindow({ platform: "linux" });
  assert.equal(focusUnsupported.supported, false);
  assert.equal(focusUnsupported.focused, false);
});

test("v1.13.0-3: standalone /api/popout enforces POST+CSRF+schema validation and persists alwaysOnTop state", async () => {
  await withIsolatedRuntimeEnv(async () => {
  const opened = [];
  const pinned = [];
  let managedLaunch = true;
  const server = createStandaloneServer({
    safetyRemotePollMs: 0,
    popoutOptions: {
      platform: "win32",
      openWindowFn: async (url, opts) => {
        opened.push({ url, opts });
        return {
          ok: true,
          launched: true,
          focusedExisting: false,
          alwaysOnTop: managedLaunch && Boolean(opts.alwaysOnTop),
          alwaysOnTopSupported: managedLaunch,
          configured: true,
          url,
          mode: "app",
          browser: "edge"
        };
      },
      setAlwaysOnTopFn: async (enabled, opts) => {
        pinned.push({ enabled, opts });
        return { ok: true, supported: true, pinned: Boolean(enabled), found: true };
      }
    }
  });

  try {
    const { baseUrl } = await listenEphemeral(server);
    const htmlRes = await fetch(`${baseUrl}/`);
    assert.equal(htmlRes.status, 200);
    const html = await htmlRes.text();
    const tokenMatch = html.match(/<meta name="agy-dart-token" content="([^"]+)"/);
    assert.ok(tokenMatch, "rendered HTML must include CSRF token meta");
    const csrfToken = tokenMatch[1];

    const getRes = await fetch(`${baseUrl}${POPOUT_ROUTE}`);
    assert.equal(getRes.status, 405, "GET /api/popout must be rejected with 405");

    const noTokenRes = await fetch(`${baseUrl}${POPOUT_ROUTE}`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ action: "status" })
    });
    assert.equal(noTokenRes.status, 403, "POST /api/popout without CSRF token must return 403");

    const postPopout = (body) =>
      fetch(`${baseUrl}${POPOUT_ROUTE}`, {
        method: "POST",
        headers: {
          "Content-Type": "application/json",
          "X-Agy-Dart-Token": csrfToken
        },
        body: JSON.stringify(body)
      });

    const badFieldRes = await postPopout({ action: "status", unexpected: 1 });
    assert.equal(badFieldRes.status, 400);

    const badActionRes = await postPopout({ action: "reboot" });
    assert.equal(badActionRes.status, 400);

    const badEnabledRes = await postPopout({ action: "setAlwaysOnTop", enabled: "yes" });
    assert.equal(badEnabledRes.status, 400);

    const badPinRes = await postPopout({ action: "open", alwaysOnTop: "yes" });
    assert.equal(badPinRes.status, 400);

    const openRes = await postPopout({ action: "open" });
    assert.equal(openRes.status, 200);
    const openJson = await openRes.json();
    assert.equal(openJson.ok, true);
    assert.equal(openJson.launched, true);
    assert.equal(openJson.alwaysOnTop, true);
    assert.equal(opened.length, 1);
    assert.equal(opened[0].url, `${baseUrl}/?popout=1`);
    assert.equal(opened[0].opts.width, DEFAULT_POPOUT_WIDTH);
    assert.equal(opened[0].opts.height, DEFAULT_POPOUT_HEIGHT);
    assert.equal(opened[0].opts.alwaysOnTop, true);

    const unpinRes = await postPopout({ action: "setAlwaysOnTop", enabled: false });
    assert.equal(unpinRes.status, 200);
    const unpinJson = await unpinRes.json();
    assert.equal(unpinJson.ok, true);
    assert.equal(unpinJson.alwaysOnTop, false);

    const pinRes = await postPopout({ action: "setAlwaysOnTop", enabled: true });
    assert.equal(pinRes.status, 200);
    const pinJson = await pinRes.json();
    assert.equal(pinJson.ok, true);
    assert.equal(pinJson.alwaysOnTop, true);
    assert.equal(pinned.length, 2);

    const statusRes = await postPopout({ action: "status" });
    assert.equal(statusRes.status, 200);
    const statusJson = await statusRes.json();
    assert.equal(statusJson.ok, true);
    assert.equal(statusJson.alwaysOnTop, true);
    assert.equal(statusJson.alwaysOnTopSupported, true);
    managedLaunch = false;
    assert.equal((await (await postPopout({ action: "open" })).json()).alwaysOnTopSupported, false);
    assert.equal((await (await postPopout({ action: "status" })).json()).alwaysOnTopSupported, false);
    assert.equal((await (await postPopout({ action: "setAlwaysOnTop", enabled: true })).json()).ok, false);
    assert.equal(pinned.length, 2);
  } finally {
    await new Promise((resolve) => server.close(resolve));
  }
  });
});

test("v1.13.0-4: SidecarApp /api/popout lazily starts ONE shared loopback companion server, reuses it, and closes it on closeRuntimeStore", async () => {
  await withIsolatedRuntimeEnv(async () => {
  const routes = new Map();
  const mockApp = {
    api(route, handler, method) {
      routes.set(`${method}:${route}`, handler);
    }
  };
  const launches = [];
  registerSidecarRoutes(mockApp, {
    popoutOptions: {
      platform: "win32",
      openWindowFn: async (url, opts) => {
        launches.push({ url, focusExisting: opts.focusExisting });
        return {
          ok: true,
          launched: !opts.focusExisting,
          focusedExisting: Boolean(opts.focusExisting),
          url,
          mode: "app",
          browser: "edge"
        };
      },
      setAlwaysOnTopFn: async (enabled) => ({ ok: true, supported: true, pinned: Boolean(enabled), found: true })
    }
  });

  const handler = routes.get(`POST:${POPOUT_ROUTE}`);
  assert.equal(typeof handler, "function", "registerSidecarRoutes must register POST /api/popout");

  try {
    const first = await handler({ action: "open" });
    assert.equal(first.ok, true);
    assert.equal(launches.length, 1);
    assert.match(launches[0].url, /^http:\/\/127\.0\.0\.1:\d+\/\?popout=1$/);
    assert.equal(
      launches[0].focusExisting,
      false,
      "first open on a freshly bound companion server port must launch fresh window instead of focusing stale port"
    );

    // Verify the lazily-started companion HTTP server actually serves the popout UI with SSR Companion title & data-popout="1"
    const pageRes = await fetch(launches[0].url);
    assert.equal(pageRes.status, 200);
    const pageHtml = await pageRes.text();
    assert.ok(pageHtml.includes('<html lang="en" data-popout="1">'), "SSR HTML for ?popout=1 must set data-popout=\"1\" to prevent FOUC");
    assert.ok(pageHtml.includes(`<title>${POPOUT_WINDOW_TITLE}</title>`), "SSR HTML for ?popout=1 must immediately set Companion title");
    assert.ok(pageHtml.includes("popout-pin-btn"));
    assert.ok(pageHtml.includes("auto-follow-chip"));
    assert.ok(pageHtml.includes("popout-handoff-bar"));
    assert.ok(pageHtml.includes("popout-copy-prompt-btn"));
    assert.ok(pageHtml.includes("popout-copy-brief-btn"));
    assert.ok(pageHtml.includes("popout-preview-toggle-btn"));

    // Non-popout root page must NOT carry data-popout="1"
    const normalRes = await fetch(launches[0].url.replace("?popout=1", ""));
    assert.equal(normalRes.status, 200);
    const normalHtml = await normalRes.text();
    assert.equal(normalHtml.includes('data-popout="1"'), false, "non-popout HTML must not enable slim companion mode");

    // Second open must reuse the exact same loopback companion server and prefer focusing existing window
    const second = await handler({ action: "open" });
    assert.equal(second.ok, true);
    assert.equal(second.focusedExisting, true);
    assert.equal(launches.length, 2);
    assert.equal(launches[1].url, launches[0].url);
    assert.equal(launches[1].focusExisting, true);

    const status = await handler({ action: "status" });
    assert.equal(status.ok, true);
    assert.equal(status.popoutUrl, launches[0].url);
  } finally {
    closeRuntimeStore();
  }

  // Verify closeRuntimeStore closed the companion server and reset state
  const afterClose = await handlePopoutMutation({ action: "status" }, { platform: "win32" });
  assert.equal(afterClose.popoutUrl, "");
  assert.equal(afterClose.alwaysOnTop, false);
  });
});

test("v1.13.0-5: sidecar host focus ignores passive multi-window 3s polls and records only explicit hostFocusEvent or popout open", async () => {
  await withIsolatedRuntimeEnv(async () => {
  const routes = new Map();
  registerSidecarRoutes(
    {
      api(route, handler, method) {
        routes.set(`${method}:${route}`, handler);
      }
    },
    {
      popoutOptions: {
        platform: "win32",
        openWindowFn: async (url) => ({ ok: true, launched: true, focusedExisting: false, url, mode: "app", browser: "edge" }),
        setAlwaysOnTopFn: async (enabled) => ({ ok: true, supported: true, pinned: Boolean(enabled), found: true })
      }
    }
  );
  const statsHandler = routes.get("POST:/api/stats");
  const watchdogHandler = routes.get("POST:/api/watchdog");
  const popoutHandler = routes.get(`POST:${POPOUT_ROUTE}`);
  assert.equal(typeof statsHandler, "function");
  assert.equal(typeof watchdogHandler, "function");
  assert.equal(typeof popoutHandler, "function");

  try {
    assert.equal(getLastSidecarHostFocus(), null);

    // Non-boolean hostFocusEvent must be rejected with 400
    const badStats = await statsHandler({ scope: "conversation", conversationId: "conv-alpha", fromSidecarHost: true, hostFocusEvent: "yes" });
    assert.equal(badStats.status, 400);
    const badWd = await watchdogHandler({ scope: "conversation", conversationId: "conv-alpha", fromSidecarHost: true, hostFocusEvent: 1 });
    assert.equal(badWd.status, 400);

    // Passive 3s background polls from MULTIPLE open Antigravity windows must NEVER set or ping-pong lastHostFocused
    await statsHandler({ scope: "conversation", conversationId: "conv-alpha", fromSidecarHost: true });
    await statsHandler({ scope: "conversation", conversationId: "conv-beta", fromSidecarHost: true });
    await watchdogHandler({ scope: "conversation", conversationId: "conv-alpha", fromSidecarHost: true });
    await watchdogHandler({ scope: "conversation", conversationId: "conv-beta", fromSidecarHost: true });
    assert.equal(getLastSidecarHostFocus(), null);

    // Standalone poll even with hostFocusEvent: true must NOT record host focus
    await statsHandler({ scope: "conversation", conversationId: "conv-standalone", fromSidecarHost: false, hostFocusEvent: true });
    assert.equal(getLastSidecarHostFocus(), null);

    // Reserved IDs must NOT record host focus
    await statsHandler({ scope: "conversation", conversationId: "default", fromSidecarHost: true, hostFocusEvent: true });
    await statsHandler({ scope: "conversation", conversationId: "__unbound__", fromSidecarHost: true, hostFocusEvent: true });
    assert.equal(getLastSidecarHostFocus(), null);

    // Explicit hostFocusEvent records conv-alpha
    await statsHandler({ scope: "conversation", conversationId: "conv-alpha", fromSidecarHost: true, hostFocusEvent: true });
    const firstFocus = getLastSidecarHostFocus();
    assert.ok(firstFocus);
    assert.equal(firstFocus.conversationId, "conv-alpha");
    assert.ok(firstFocus.ts > 0);

    // Subsequent passive 3s polls from BOTH windows must NOT hijack or advance focus
    await statsHandler({ scope: "conversation", conversationId: "conv-beta", fromSidecarHost: true });
    await watchdogHandler({ scope: "conversation", conversationId: "conv-beta", fromSidecarHost: true });
    await statsHandler({ scope: "conversation", conversationId: "conv-alpha", fromSidecarHost: true });
    const afterPassivePolls = getLastSidecarHostFocus();
    assert.deepEqual(afterPassivePolls, firstFocus);

    // Watchdog payload exposes lastHostFocused
    const wd1 = await watchdogHandler({ scope: "conversation", conversationId: "conv-alpha", fromSidecarHost: true });
    assert.deepEqual(wd1.lastHostFocused, firstFocus);

    // Explicit hostFocusEvent on conv-beta advances focus
    const wd2 = await watchdogHandler({
      scope: "conversation",
      conversationId: "conv-beta",
      fromSidecarHost: true,
      hostFocusEvent: true
    });
    assert.ok(wd2.lastHostFocused);
    assert.equal(wd2.lastHostFocused.conversationId, "conv-beta");
    assert.ok(wd2.lastHostFocused.ts >= firstFocus.ts);

    // Clicking popout button from conv-gamma seeds lastHostFocused and /api/popout status exposes it
    const popOpen = await popoutHandler({ action: "open", conversationId: "conv-gamma" });
    assert.equal(popOpen.ok, true);
    assert.equal(popOpen.lastHostFocused?.conversationId, "conv-gamma");
    const popStatus = await popoutHandler({ action: "status" });
    assert.equal(popStatus.ok, true);
    assert.equal(popStatus.lastHostFocused?.conversationId, "conv-gamma");
  } finally {
    closeRuntimeStore();
  }
  });
});

test("v1.13.0-6: dashboard ?popout=1 UI sets Companion title across lang switches, polls at 1200ms, supports pin toggle & auto-follow arbitration", async () => {
  const vmEnv = createPopoutDashboardVm({
    hasSidecar: false,
    locationSearch: "?popout=1"
  });
  await flushMicrotasks();

  // 1. Title & controls in ?popout=1 mode
  assert.equal(vmEnv.doc.title, POPOUT_WINDOW_TITLE);
  assert.equal(vmEnv.getEl("popout-window-btn").classList.contains("hidden"), true);
  assert.equal(vmEnv.getEl("popout-pin-btn").classList.contains("hidden"), false);
  assert.equal(vmEnv.getEl("popout-pin-btn").dataset.pinned, "0");
  assert.equal(vmEnv.getEl("auto-follow-chip").classList.contains("hidden"), false);
  assert.equal(vmEnv.getEl("auto-follow-chip").dataset.mode, "auto");

  // Switching language must preserve exact Win32 companion title
  vmEnv.evalExpr("setLanguage('zh', false)");
  assert.equal(vmEnv.doc.title, POPOUT_WINDOW_TITLE);
  assert.ok(vmEnv.getEl("auto-follow-chip").textContent.includes("自动跟随"));

  // Polling interval in ?popout=1 must be 1200ms (while non-popout remains 3000ms)
  const popoutDelays = Array.from(vmEnv.intervals.values()).map((x) => x.delayMs);
  assert.ok(popoutDelays.includes(1200), `expected 1200ms poll interval in ?popout=1, got ${JSON.stringify(popoutDelays)}`);

  // Pin toggle calls POST /api/popout setAlwaysOnTop
  await vmEnv.evalExpr("togglePopoutAlwaysOnTop()");
  assert.equal(vmEnv.getEl("popout-pin-btn").dataset.pinned, "1");
  assert.equal(vmEnv.getEl("popout-pin-btn").classList.contains("is-pinned"), true);
  assert.equal(vmEnv.getEl("popout-pin-btn").getAttribute("aria-pressed"), "true");

  // 2. Auto-follow follows lastHostFocused even if that conversation is IDLE, and doesn't bounce back on next poll
  const wdHostFocus = {
    enabled: true,
    sessions: [
      { conversationId: "conv-old-idle", phase: "IDLE", lastActivityTs: 1000, isSubagent: false },
      { conversationId: "conv-newer-idle", phase: "IDLE", lastActivityTs: 4000, isSubagent: false }
    ],
    lastHostFocused: { conversationId: "conv-old-idle", ts: 5000 }
  };
  assert.equal(vmEnv.evalExpr(`maybeAdvanceStandaloneFallbackConversation(${JSON.stringify(wdHostFocus)})`), true);
  assert.equal(vmEnv.evalExpr("inferredFallbackConvId"), "conv-old-idle");

  // Next poll with unchanged timestamps must stay on conv-old-idle (no bounce back to conv-newer-idle)
  assert.equal(vmEnv.evalExpr(`maybeAdvanceStandaloneFallbackConversation(${JSON.stringify(wdHostFocus)})`), false);
  assert.equal(vmEnv.evalExpr("inferredFallbackConvId"), "conv-old-idle");

  // New genuine activity in another window (conv-newer-idle becomes LLM_INFLIGHT at ts 6000 > 5000) immediately wins!
  const wdActive = {
    enabled: true,
    sessions: [
      { conversationId: "conv-old-idle", phase: "IDLE", lastActivityTs: 1000, isSubagent: false },
      { conversationId: "conv-newer-idle", phase: "LLM_INFLIGHT", lastActivityTs: 6000, isSubagent: false }
    ],
    lastHostFocused: { conversationId: "conv-old-idle", ts: 5000 }
  };
  assert.equal(vmEnv.evalExpr(`maybeAdvanceStandaloneFallbackConversation(${JSON.stringify(wdActive)})`), true);
  assert.equal(vmEnv.evalExpr("inferredFallbackConvId"), "conv-newer-idle");

  // 3. Manual lock pauses auto-follow, updates chip to locked, and resumeStandaloneAutoFollow() unlocks & jumps to latest
  vmEnv.evalExpr("selectedConvOverride = 'conv-old-idle'; cachedWatchdog = " + JSON.stringify(wdActive) + "; renderSessionSwitcher(cachedWatchdog);");
  assert.equal(vmEnv.getEl("auto-follow-chip").dataset.mode, "locked");
  assert.equal(vmEnv.getEl("auto-follow-chip").classList.contains("is-locked"), true);
  assert.equal(vmEnv.evalExpr(`maybeAdvanceStandaloneFallbackConversation(${JSON.stringify(wdActive)})`), false);

  vmEnv.evalExpr("resumeStandaloneAutoFollow()");
  assert.equal(vmEnv.evalExpr("selectedConvOverride"), "");
  assert.equal(vmEnv.evalExpr("inferredFallbackConvId"), "conv-newer-idle");
  assert.equal(vmEnv.getEl("auto-follow-chip").dataset.mode, "auto");
  assert.equal(vmEnv.getEl("auto-follow-chip").classList.contains("is-on"), true);
});

test("v1.13.0-7: native sidecar mode stays at 3000ms poll, skips startup /api/popout, hides auto-follow chip, and handles openPopoutCompanion", async () => {
  const vmEnv = createPopoutDashboardVm({
    hasSidecar: true,
    nativeConvId: "conv-native",
    locationSearch: "",
    fetchImpl: async (url, _opts, body) => {
      if (url === "/api/popout" && body.action === "open") {
        return {
          ok: true,
          status: 200,
          async json() {
            return { ok: true, launched: false, focusedExisting: true, alwaysOnTopSupported: true };
          }
        };
      }
      return { ok: true, status: 200, async json() { return { ok: true, sessions: [], recentSources: [], recentEvents: [] }; } };
    }
  });
  await flushMicrotasks();

  const delays = Array.from(vmEnv.intervals.values()).map((x) => x.delayMs);
  assert.ok(delays.includes(3000), "native sidecar poll interval must remain 3000ms");
  assert.equal(
    vmEnv.fetchCalls.some((c) => c.url === "/api/popout"),
    false,
    "non-popout startup must not send /api/popout requests"
  );
  assert.equal(vmEnv.getEl("popout-window-btn").classList.contains("hidden"), false);
  assert.equal(vmEnv.getEl("popout-window-label").textContent, "Mini Window");
  assert.equal(vmEnv.getEl("popout-window-new-badge").classList.contains("hidden"), false);
  assert.equal(vmEnv.getEl("popout-pin-btn").classList.contains("hidden"), true);
  assert.equal(vmEnv.getEl("auto-follow-chip").classList.contains("hidden"), true);

  await vmEnv.evalExpr("openPopoutCompanion()");
  assert.equal(
    vmEnv.fetchCalls.some((c) => c.url === "/api/popout" && c.body.action === "open" && c.body.conversationId === "conv-native"),
    true,
    "openPopoutCompanion must pass current native conversationId to seed companion focus"
  );
  assert.equal(
    vmEnv.evalExpr("localStorage.getItem('agy-dart-popout-new-seen')"),
    "1",
    "first click on prominent launch button must persist NEW badge dismissal"
  );
  assert.equal(vmEnv.getEl("popout-window-new-badge").classList.contains("hidden"), true);
  assert.equal(vmEnv.getEl("popout-window-label").textContent, "Focused");
  assert.ok(
    vmEnv.getEl("popout-window-btn").title.toLowerCase().includes("brought to front"),
    "focusedExisting response should flash brought-to-front tooltip"
  );
  // Switching to ZH during feedback localizes inline feedback, and timer expiry restores 悬浮小窗 while keeping NEW hidden
  vmEnv.evalExpr("setLanguage('zh', false)");
  assert.equal(vmEnv.getEl("popout-window-label").textContent, "已置前");
  const fbEntry = Array.from(vmEnv.timeouts.values()).find((t) => t.delayMs === 2500);
  assert.ok(fbEntry, "expected 2500ms feedback reset timer");
  fbEntry.fn();
  assert.equal(vmEnv.getEl("popout-window-label").textContent, "悬浮小窗");
  assert.equal(vmEnv.getEl("popout-window-new-badge").classList.contains("hidden"), true);

  // Verify markup placement (leftmost before Star) & narrow-width responsive CSS (<=440px hides only NEW badge)
  const rawHtml = fs.readFileSync(path.join(REPO_ROOT, "sidecars/dashboard/index.html"), "utf8");
  assert.ok(
    rawHtml.indexOf('id="popout-window-btn"') < rawHtml.indexOf('id="github-star-link"'),
    "prominent popout launch button must appear before Star link in .header-actions"
  );
  const rawCss = fs.readFileSync(path.join(REPO_ROOT, "sidecars/dashboard/ui/styles.css"), "utf8");
  assert.match(rawCss, /@media\s*\(max-width:\s*440px\)\s*\{[\s\S]*?\.popout-launch-btn\s+\.popout-new-badge\s*\{[\s\S]*?display:\s*none;/);

  // Passive 3000ms timer poll in native sidecar must NOT attach hostFocusEvent
  const pollEntry = Array.from(vmEnv.intervals.values()).find((x) => x.delayMs === 3000);
  assert.ok(pollEntry, "native sidecar must register 3000ms poll interval");
  await vmEnv.evalExpr("autoRefreshPromise");
  await flushMicrotasks();
  vmEnv.fetchCalls.length = 0;
  pollEntry.fn();
  await vmEnv.evalExpr("autoRefreshPromise");
  await flushMicrotasks();
  const passiveStats = vmEnv.fetchCalls.filter((c) => c.url === "/api/stats" || c.url === "/api/watchdog");
  assert.ok(passiveStats.length >= 2, "passive 3s poll should query stats & watchdog");
  for (const call of passiveStats) {
    assert.equal(call.body.fromSidecarHost, true);
    assert.equal(call.body.hostFocusEvent, undefined, "passive 3s background poll must NEVER send hostFocusEvent");
  }

  // Switching native conversation inside the Antigravity window MUST emit one-shot hostFocusEvent: true
  vmEnv.fetchCalls.length = 0;
  vmEnv.evalExpr("window.sidecar.conversationId = 'conv-switched'; checkHostConversationSwitch();");
  await vmEnv.evalExpr("autoRefreshPromise");
  await flushMicrotasks();
  const switchCalls = vmEnv.fetchCalls.filter((c) => c.url === "/api/stats" || c.url === "/api/watchdog");
  assert.ok(switchCalls.length >= 2);
  assert.equal(
    switchCalls.every((c) => c.body.conversationId === "conv-switched" && c.body.hostFocusEvent === true),
    true,
    "conversation switch must send one-shot hostFocusEvent: true"
  );

  // Very next passive 3s poll after switch must NOT repeat hostFocusEvent
  vmEnv.fetchCalls.length = 0;
  pollEntry.fn();
  await vmEnv.evalExpr("autoRefreshPromise");
  await flushMicrotasks();
  const postSwitchPassive = vmEnv.fetchCalls.filter((c) => c.url === "/api/stats" || c.url === "/api/watchdog");
  assert.ok(postSwitchPassive.length >= 2);
  for (const call of postSwitchPassive) {
    assert.equal(call.body.hostFocusEvent, undefined, "post-switch passive poll must not repeat hostFocusEvent");
  }
});

test("v1.13.0-8: agy-dart CLI --help lists popout subcommand", () => {
  const out = execFileSync(process.execPath, [path.join(REPO_ROOT, "bin/agy-dart.mjs"), "--help"], {
    encoding: "utf8"
  });
  assert.match(out, /\bpopout\b/);
});

test("v1.13.0-9: multi-window anti-ping-pong arbitration blocks heartbeat bouncing, keepalive/stale_cleanup hijacks & supports 1-click lock toggle", async () => {
  const vmEnv = createPopoutDashboardVm({
    hasSidecar: false,
    locationSearch: "?popout=1"
  });
  await flushMicrotasks();

  // 1. Two concurrently active windows: Window A started earlier (5000), Window B started newer (6000)
  //    Even though Window A has a newer tool heartbeat lastActivityTs (9000), companion picks Window B!
  const wdDualActive1 = {
    enabled: true,
    sessions: [
      {
        conversationId: "conv-win-a",
        convTitle: "Build Task A",
        phase: "TOOL_RUNNING",
        startedTs: 5000,
        lastUserTurnTs: 5000,
        lastTurnSynthetic: false,
        lastActivityTs: 9000,
        isSubagent: false
      },
      {
        conversationId: "conv-win-b",
        convTitle: "Chat Window B",
        phase: "LLM_INFLIGHT",
        startedTs: 6000,
        lastUserTurnTs: 6000,
        lastTurnSynthetic: false,
        lastActivityTs: 6500,
        isSubagent: false
      }
    ],
    lastHostFocused: null
  };
  assert.equal(vmEnv.evalExpr(`maybeAdvanceStandaloneFallbackConversation(${JSON.stringify(wdDualActive1)})`), true);
  assert.equal(vmEnv.evalExpr("inferredFallbackConvId"), "conv-win-b");
  assert.equal(vmEnv.getEl("auto-follow-chip").textContent, "Auto", "popout auto-follow chip should stay concise without window name");
  assert.ok(
    vmEnv.getEl("auto-follow-chip").title.includes("Chat Window B"),
    "auto-follow chip tooltip should still expose followed window label"
  );

  // 2. Window A ticks a newer tool heartbeat (9800) while Window B stays at 6500 -> MUST NOT ping-pong to A!
  const wdDualActive2 = {
    ...wdDualActive1,
    sessions: [
      { ...wdDualActive1.sessions[0], lastActivityTs: 9800 },
      wdDualActive1.sessions[1]
    ]
  };
  assert.equal(vmEnv.evalExpr(`maybeAdvanceStandaloneFallbackConversation(${JSON.stringify(wdDualActive2)})`), false);
  assert.equal(vmEnv.evalExpr("inferredFallbackConvId"), "conv-win-b");

  // 3. Window B finishes quickly (IDLE at 7000) while older background Window A is still TOOL_RUNNING (10500) -> MUST STAY on B!
  const wdBFinished = {
    ...wdDualActive1,
    sessions: [
      { ...wdDualActive1.sessions[0], lastActivityTs: 10500 },
      { ...wdDualActive1.sessions[1], phase: "IDLE", lastActivityTs: 7000 }
    ]
  };
  assert.equal(vmEnv.evalExpr(`maybeAdvanceStandaloneFallbackConversation(${JSON.stringify(wdBFinished)})`), false);
  assert.equal(vmEnv.evalExpr("inferredFallbackConvId"), "conv-win-b");

  // 4. Background Auto-Keepalive on Window C (lastTurnSynthetic: true, startedTs: 20000) & SidecarHeal stale_cleanup on Window D (lastActivityTs: 25000)
  //    MUST NOT hijack companion away from Window B!
  const wdNoise = {
    enabled: true,
    sessions: [
      ...wdBFinished.sessions,
      {
        conversationId: "conv-win-c-ka",
        convTitle: "Idle Keepalive C",
        phase: "LLM_INFLIGHT",
        startedTs: 20000,
        lastUserTurnTs: 2000,
        lastTurnSynthetic: true,
        lastActivityTs: 20000,
        isSubagent: false
      },
      {
        conversationId: "conv-win-d-stale",
        convTitle: "Abandoned D",
        phase: "IDLE",
        subphase: "stale_cleanup",
        startedTs: 1000,
        lastUserTurnTs: 1000,
        lastTurnSynthetic: false,
        lastActivityTs: 25000,
        isSubagent: false
      }
    ],
    lastHostFocused: null
  };
  assert.equal(vmEnv.evalExpr(`maybeAdvanceStandaloneFallbackConversation(${JSON.stringify(wdNoise)})`), false);
  assert.equal(vmEnv.evalExpr("inferredFallbackConvId"), "conv-win-b");

  // 5. Genuine new human prompt in Window A (lastUserTurnTs: 12000) cleanly switches ONCE to Window A
  const wdANewTurn = {
    enabled: true,
    sessions: [
      {
        ...wdDualActive1.sessions[0],
        phase: "LLM_INFLIGHT",
        startedTs: 12000,
        lastUserTurnTs: 12000,
        lastTurnSynthetic: false,
        lastActivityTs: 12000
      },
      { ...wdDualActive1.sessions[1], phase: "IDLE", lastActivityTs: 7000 }
    ],
    lastHostFocused: null
  };
  assert.equal(vmEnv.evalExpr(`maybeAdvanceStandaloneFallbackConversation(${JSON.stringify(wdANewTurn)})`), true);
  assert.equal(vmEnv.evalExpr("inferredFallbackConvId"), "conv-win-a");

  // 6. 1-click toggleStandaloneAutoFollow() locks current window, and clicking again resumes auto-follow
  vmEnv.evalExpr(`cachedWatchdog = ${JSON.stringify(wdANewTurn)}; toggleStandaloneAutoFollow();`);
  assert.equal(vmEnv.evalExpr("selectedConvOverride"), "conv-win-a");
  assert.equal(vmEnv.getEl("auto-follow-chip").dataset.mode, "locked");
  assert.equal(vmEnv.getEl("auto-follow-chip").getAttribute("aria-pressed"), "true");
  assert.equal(vmEnv.getEl("auto-follow-chip").textContent, "Locked");
  assert.ok(vmEnv.getEl("auto-follow-chip").title.includes("Build Task A"));

  vmEnv.evalExpr("toggleStandaloneAutoFollow()");
  assert.equal(vmEnv.evalExpr("selectedConvOverride"), "");
  assert.equal(vmEnv.getEl("auto-follow-chip").dataset.mode, "auto");
  assert.equal(vmEnv.getEl("auto-follow-chip").getAttribute("aria-pressed"), "false");

  // 7. Watchdog lease layer separates genuine human PreInvocation from keepalive/background synthetic wakes
  const memMeta = new Map();
  const mockStore = {
    getMeta: (k, d = "") => (memMeta.has(k) ? memMeta.get(k) : d),
    setMeta: (k, v) => { memMeta.set(k, String(v)); },
    deleteMeta: (k) => { memMeta.delete(k); }
  };
  const humanLease = recordHookLeaseTransition(
    mockStore,
    "PreInvocation",
    { conversationId: "conv-lease-ka-test", lastUserInput: "fix bug", invocationNum: 0 },
    { directConvId: "conv-lease-ka-test", nowMs: 10_000, isKeepaliveTurn: false }
  );
  assert.equal(humanLease.phase, WATCHDOG_PHASES.LLM_INFLIGHT);
  assert.equal(humanLease.lastUserTurnTs, 10_000);
  assert.equal(humanLease.lastTurnSynthetic, false);

  recordHookLeaseTransition(
    mockStore,
    "Stop",
    { conversationId: "conv-lease-ka-test" },
    { directConvId: "conv-lease-ka-test", nowMs: 12_000 }
  );

  const kaLease = recordHookLeaseTransition(
    mockStore,
    "PreInvocation",
    { conversationId: "conv-lease-ka-test", lastUserInput: "OK", invocationNum: 0 },
    { directConvId: "conv-lease-ka-test", nowMs: 50_000, isKeepaliveTurn: true }
  );
  assert.equal(kaLease.startedTs, 50_000, "keepalive must still advance startedTs for watchdog timing");
  assert.equal(kaLease.lastUserTurnTs, 10_000, "keepalive must preserve previous real human lastUserTurnTs");
  assert.equal(kaLease.lastTurnSynthetic, true, "keepalive must mark lastTurnSynthetic=true");
});

test("v1.13.0-10: annotations/*.pbtxt incremental observer handles view switches without sidecar, departing/arriving bursts, double-hop, side-questions, batch archiving & subagents", async () => {
  // 1. Metadata & timestamp parsers
  const parsedUtf8 = parseAnnotationViewMetadata(
    'title:"宝宝开始L10"  last_user_view_time:{seconds:1796106137  nanos:271000000}  side_question_titles:{key:"sub1"  value:"Should Not Overwrite Title"}'
  );
  assert.equal(parsedUtf8.title, "宝宝开始L10");
  assert.equal(parsedUtf8.viewMs, 1796106137271);
  assert.equal(parsedUtf8.archived, null);

  const parsedOctal = parseAnnotationViewMetadata(
    'title:"\\345\\256\\235\\345\\256\\235" last_user_view_time:{seconds:1796108231 nanos:882000000} archived:true'
  );
  assert.equal(parsedOctal.title, "宝宝");
  assert.equal(parsedOctal.viewMs, 1796108231882);
  assert.equal(parsedOctal.archived, true);

  assert.equal(parseSummaryTimestampMs("0001-01-01 00:00:00+00:00"), 0);
  assert.equal(
    parseSummaryTimestampMs("2026-12-01 06:56:54.9052743+00:00"),
    Date.parse("2026-12-01T06:56:54.905Z")
  );

  // 2. Incremental observer with departing+arriving bursts, fast double-hop, side_question rewrites, batch archival & subagent filtering
  const tmpRoot = fs.mkdtempSync(path.join(os.tmpdir(), "agy-dart-ann-obs-"));
  const annDir = path.join(tmpRoot, "annotations");
  fs.mkdirSync(annDir, { recursive: true });
  const writePb = (convId, { title, sec, nanos = 0, archived = false, extra = "", mtimeMs }) => {
    const p = path.join(annDir, `${convId}.pbtxt`);
    const body =
      `title:"${title}"  last_user_view_time:{seconds:${sec}  nanos:${nanos}}` +
      (archived ? "  archived:true" : "") +
      (extra ? `  ${extra}` : "");
    fs.writeFileSync(p, body, "utf8");
    const t = new Date(mtimeMs);
    fs.utimesSync(p, t, t);
    return p;
  };

  try {
    const subagents = new Set(["conv-subagent-1"]);
    const obs = createAnnotationViewObserver({
      annotationsDir: annDir,
      isSubagentFn: (id) => subagents.has(id),
      minCheckIntervalMs: 0,
      fullRescanIntervalMs: 0
    });

    // Baseline: conv-a viewed at sec 1796100010, subagent viewed even newer (must be skipped!)
    writePb("conv-a", { title: "Window A", sec: 1796100010, mtimeMs: 1796100010100 });
    writePb("conv-subagent-1", { title: "Subagent View", sec: 1796100020, mtimeMs: 1796100020100 });
    const p1 = obs.poll({ prevConvId: "", nowMs: 1796100025000, force: true });
    assert.equal(p1?.conversationId, "conv-a");
    assert.equal(p1?.title, "Window A");

    // Normal switch A -> B: departing A & arriving B share identical last_user_view_time (burst <= 250ms)
    writePb("conv-a", { title: "Window A", sec: 1796100100, nanos: 500_000_000, mtimeMs: 1796100100501 });
    writePb("conv-b", { title: "Window B", sec: 1796100100, nanos: 500_000_000, mtimeMs: 1796100100502 });
    const p2 = obs.poll({ prevConvId: "conv-a", nowMs: 1796100101000, force: true });
    assert.equal(p2?.conversationId, "conv-b");
    assert.equal(p2?.title, "Window B");

    // Fast double-hop B -> C -> D inside one poll tick (prevConvId is B, burst is {C, D})
    // Arriving D was written 2ms after departing C -> mtimeMs DESC resolves D!
    writePb("conv-c", { title: "Window C", sec: 1796100200, nanos: 100_000_000, mtimeMs: 1796100200101 });
    writePb("conv-d", { title: "Window D", sec: 1796100200, nanos: 100_000_000, mtimeMs: 1796100200103 });
    const p3 = obs.poll({ prevConvId: "conv-b", nowMs: 1796100201000, force: true });
    assert.equal(p3?.conversationId, "conv-d");

    // Side-question rewrite on conv-d 20s later leaves viewMs unchanged -> stays on conv-d with same viewMs
    writePb("conv-d", {
      title: "Window D",
      sec: 1796100200,
      nanos: 100_000_000,
      extra: 'side_question_cascade_ids:"sq-1"',
      mtimeMs: 1796100220500
    });
    // Batch-archiving 6 older files with newer mtimes must NOT evict conv-d
    for (let i = 0; i < 6; i += 1) {
      writePb(`conv-arch-${i}`, {
        title: `Archived ${i}`,
        sec: 1796100001 + i,
        archived: true,
        mtimeMs: 1796100221000 + i * 5
      });
    }
    const p4 = obs.poll({ prevConvId: "conv-d", nowMs: 1796100222000, force: true });
    assert.equal(p4?.conversationId, "conv-d");
    assert.equal(p4?.viewMs, 1796100200100);
    obs.reset();

    // 3. End-to-end server.mjs wiring via AGY_DART_ANNOTATIONS_DIR (zero sidecar panels open!)
    const prevEnvDir = process.env.AGY_DART_ANNOTATIONS_DIR;
    process.env.AGY_DART_ANNOTATIONS_DIR = annDir;
    try {
      await withIsolatedRuntimeEnv(async () => {
        const routes = new Map();
        registerSidecarRoutes(
          {
            api(route, handler, method) {
              routes.set(`${method}:${route}`, handler);
            }
          },
          {
            popoutOptions: {
              platform: "win32",
              openWindowFn: async (url) => ({ ok: true, launched: true, focusedExisting: false, url, mode: "app", browser: "edge" }),
              setAlwaysOnTopFn: async (enabled) => ({ ok: true, supported: true, pinned: Boolean(enabled), found: true })
            }
          }
        );
        const popoutHandler = routes.get(`POST:${POPOUT_ROUTE}`);
        const watchdogHandler = routes.get("POST:/api/watchdog");

        const st0 = await popoutHandler({ action: "status" });
        assert.equal(st0.ok, true);
        assert.equal(st0.lastHostFocused?.conversationId, "conv-d");
        assert.equal(st0.lastHostFocused?.title, "Window D");

        // Simulate user clicking conv-e in Antigravity (NO sidecar open, NO message sent!)
        writePb("conv-d", { title: "Window D", sec: 1796100300, nanos: 0, mtimeMs: 1796100300001 });
        writePb("conv-e", { title: "Fresh Clicked E", sec: 1796100300, nanos: 0, mtimeMs: 1796100300003 });
        // Bump directory mtime cleanly
        const dirNow = new Date(Date.now() + 2000);
        fs.utimesSync(annDir, dirNow, dirNow);
        await new Promise((r) => setTimeout(r, 320));

        const wdNext = await watchdogHandler({ scope: "conversation", conversationId: "" });
        assert.equal(wdNext.lastHostFocused?.conversationId, "conv-e");
        assert.equal(wdNext.lastHostFocused?.title, "Fresh Clicked E");

        // Only the lease identities change; the annotations retain their original timestamps.
        const { ContextModeStore } = await import("../context/lib/store.js");
        const seed = new ContextModeStore(process.env.AGY_DART_DB_PATH);
        const realNow = Date.now;
        let simulatedNow = realNow() + 65_000;
        Date.now = () => simulatedNow;
        try {
          for (const id of ["conv-e", "conv-d"]) {
            seed.setMeta(`watchdog_lease:${id}`, JSON.stringify({ conversationId: id, phase: "IDLE", isSubagent: true }));
          }
          const rebound = await popoutHandler({ action: "status" });
          assert.equal(rebound.lastHostFocused?.conversationId, "conv-c");
          assert.ok(rebound.lastHostFocused.ts > wdNext.lastHostFocused.ts);
          for (const id of ["conv-c", "conv-b", "conv-a", "conv-subagent-1"]) {
            seed.setMeta(`watchdog_lease:${id}`, JSON.stringify({ conversationId: id, phase: "IDLE", isSubagent: true }));
          }
          simulatedNow += 65_000;
          assert.equal((await popoutHandler({ action: "status" })).lastHostFocused, null);
        } finally {
          Date.now = realNow;
          seed.close();
        }
      });
    } finally {
      if (prevEnvDir === undefined) delete process.env.AGY_DART_ANNOTATIONS_DIR;
      else process.env.AGY_DART_ANNOTATIONS_DIR = prevEnvDir;
    }
  } finally {
    fs.rmSync(tmpRoot, { recursive: true, force: true });
  }
});

test("v1.13.0-11: PreToolUse never forges lastUserTurnTs, WatchdogMonitor reconciles summary lastUserInputMs, and app.js prevents keepalive starvation & clock-jitter focus drops", async () => {
  // 1. PreToolUse on an existing IDLE lease (>= 15s later) must NOT clear lastTurnSynthetic or forge lastUserTurnTs
  const memMeta = new Map();
  const mockStore = {
    dbPath: ":memory:",
    getMeta: (k, d = "") => (memMeta.has(k) ? memMeta.get(k) : d),
    setMeta: (k, v) => { memMeta.set(k, String(v)); },
    deleteMeta: (k) => { memMeta.delete(k); },
    listMetaByPrefix: (prefix) => {
      const rows = [];
      for (const [key, value] of memMeta.entries()) {
        if (key.startsWith(prefix)) rows.push({ key, value });
      }
      return rows;
    },
    isWatchdogEnabled: () => true,
    isWatchdogDesktopNotifyEnabled: () => false,
    isTtlDesktopNotifyEnabled: () => false,
    getGlobalTtlKeepaliveMaxCount: () => 0,
    getFallbackNonZeroKeepaliveMaxCount: () => 1,
    getGlobalTtlKeepaliveMinContextPct: () => 15,
    getGlobalTtlKeepaliveIntervalSec: () => 0,
    getTtlKeepaliveIntervalSec: () => 0,
    getTtlKeepaliveDeliveryMs: () => 0,
    getTtlKeepaliveState: () => ({ usedCount: 0, coldMissTripped: false, lastSentTs: 0, lastError: "" }),
    hasCustomTtlKeepaliveOverride: () => false,
    isTtlKeepaliveEnabled: () => false,
    getTtlKeepaliveMaxCount: () => 0,
    getUiLangInfo: () => ({ lang: "en", source: "default" })
  };

  recordHookLeaseTransition(
    mockStore,
    "PreInvocation",
    { conversationId: "conv-polluted", lastUserInput: "initial", invocationNum: 0 },
    { directConvId: "conv-polluted", nowMs: 10_000, isKeepaliveTurn: false }
  );
  recordHookLeaseTransition(
    mockStore,
    "Stop",
    { conversationId: "conv-polluted" },
    { directConvId: "conv-polluted", nowMs: 12_000 }
  );
  recordHookLeaseTransition(
    mockStore,
    "PreInvocation",
    { conversationId: "conv-polluted", lastUserInput: "OK", invocationNum: 0 },
    { directConvId: "conv-polluted", nowMs: 20_000, isKeepaliveTurn: true }
  );
  recordHookLeaseTransition(
    mockStore,
    "Stop",
    { conversationId: "conv-polluted" },
    { directConvId: "conv-polluted", nowMs: 21_000 }
  );
  const afterTool = recordHookLeaseTransition(
    mockStore,
    "PreToolUse",
    { conversationId: "conv-polluted", toolCall: { name: "run_command", args: { CommandLine: "echo hi" } } },
    { directConvId: "conv-polluted", nowMs: 90_000 }
  );
  assert.equal(afterTool.lastUserTurnTs, 10_000, "PreToolUse on existing lease must NEVER overwrite lastUserTurnTs");
  assert.equal(afterTool.lastTurnSynthetic, true, "PreToolUse on existing lease must NEVER clear lastTurnSynthetic");

  // 2. WatchdogMonitor reconciles lease lastUserTurnTs against authoritative summary.lastUserInputMs
  //    while keeping < 5s fresh non-synthetic grace window
  recordHookLeaseTransition(
    mockStore,
    "PreInvocation",
    { conversationId: "conv-fresh-grace", lastUserInput: "hello", invocationNum: 0 },
    { directConvId: "conv-fresh-grace", nowMs: 98_000, isKeepaliveTurn: false }
  );
  const mon = new WatchdogMonitor({
    getStore: () => mockStore,
    nowFn: () => 100_000,
    lookupSummaryFn: (cid) => {
      if (cid === "conv-polluted") {
        return { found: true, title: "Polluted Conv", cwd: "", isSubagent: false, lastUserInputMs: 8_000 };
      }
      if (cid === "conv-fresh-grace") {
        return { found: true, title: "Fresh Conv", cwd: "", isSubagent: false, lastUserInputMs: 50_000 };
      }
      return { found: false, title: "", cwd: "", isSubagent: false, lastUserInputMs: 0 };
    }
  });
  const status = mon.getStatus({ scope: "conversation", refresh: true });
  const sPolluted = status.sessions.find((s) => s.conversationId === "conv-polluted");
  const sFresh = status.sessions.find((s) => s.conversationId === "conv-fresh-grace");
  assert.equal(sPolluted?.lastUserTurnTs, 8_000, "authoritative summary.lastUserInputMs must heal older lease timestamp");
  assert.equal(sPolluted?.convTitle, "Polluted Conv");
  assert.equal(sFresh?.lastUserTurnTs, 98_000, "< 5s fresh non-synthetic PreInvocation must retain grace timestamp");

  // 3. app.js: synthetic keepalive on top session must NOT starve turn-based switching,
  //    306ms clock skew must NOT drop a newer hostFocusEvent, and lastHostFocused.title populates chip/switcher
  const vmEnv = createPopoutDashboardVm({ hasSidecar: false, locationSearch: "?popout=1" });
  await flushMicrotasks();

  // Start on conv-one (lastUserTurnTs: 10000)
  const wdInit = {
    enabled: true,
    sessions: [
      { conversationId: "conv-one", convTitle: "Conv One", phase: "IDLE", lastUserTurnTs: 10_000, lastTurnSynthetic: false, lastActivityTs: 10_000, isSubagent: false }
    ],
    lastHostFocused: null
  };
  assert.equal(vmEnv.evalExpr(`maybeAdvanceStandaloneFallbackConversation(${JSON.stringify(wdInit)})`), true);
  assert.equal(vmEnv.evalExpr("inferredFallbackConvId"), "conv-one");

  // conv-two had a genuine human turn at 15000 AND later ran keepalive (lastTurnSynthetic: true, startedTs: 20000)
  // Must STILL switch to conv-two based on its genuine lastUserTurnTs (15000 > 10000) instead of starving!
  const wdAfterKeepalive = {
    enabled: true,
    sessions: [
      wdInit.sessions[0],
      { conversationId: "conv-two", convTitle: "Conv Two", phase: "IDLE", startedTs: 20_000, lastUserTurnTs: 15_000, lastTurnSynthetic: true, lastActivityTs: 20_000, isSubagent: false }
    ],
    lastHostFocused: null
  };
  assert.equal(vmEnv.evalExpr(`maybeAdvanceStandaloneFallbackConversation(${JSON.stringify(wdAfterKeepalive)})`), true);
  assert.equal(vmEnv.evalExpr("inferredFallbackConvId"), "conv-two");

  // User switches to an older conversation conv-older-unlisted (NOT in top-20 wd.sessions!) within 306ms of conv-two's PreInvocation (15000 vs 14694)
  const wdSwitchWithinJitter = {
    enabled: true,
    sessions: wdAfterKeepalive.sessions,
    lastHostFocused: { conversationId: "conv-older-unlisted", ts: 14_694, title: "Older Unlisted Chat" }
  };
  assert.equal(vmEnv.evalExpr(`maybeAdvanceStandaloneFallbackConversation(${JSON.stringify(wdSwitchWithinJitter)})`), true);
  assert.equal(vmEnv.evalExpr("inferredFallbackConvId"), "conv-older-unlisted");
  assert.equal(vmEnv.getEl("auto-follow-chip").textContent, "Auto");
  assert.ok(
    vmEnv.getEl("auto-follow-chip").title.includes("Older Unlisted Chat"),
    "chip tooltip should fall back to lastHostFocused.title when conversation is outside top-20 wd.sessions"
  );
  assert.ok(
    vmEnv.getEl("wd-session-switcher").innerHTML.includes("Older Unlisted Chat"),
    "session switcher should fall back to lastHostFocused.title for unlisted conversation"
  );
});

test("v1.13.0-12: slim ?popout=1 mode sets data-popout, skips hidden-card polls, unlocks confirmed auto-follow handoff/manual-warm, supports 1-click prompt/brief copy & preview toggle", async () => {
  const handoffCalls = [];
  let releaseDelayedHandoff = null;
  let delayNextHandoff = false;

  const vmEnv = createPopoutDashboardVm({
    hasSidecar: false,
    locationSearch: "?popout=1",
    fetchImpl: async (url, _opts, body) => {
      if (url === "/api/popout" && body.action === "status") {
        return {
          ok: true,
          status: 200,
          async json() {
            return {
              ok: true,
              alwaysOnTop: true,
              alwaysOnTopSupported: true,
              windowTitle: POPOUT_WINDOW_TITLE,
              lastHostFocused: { conversationId: "conv-followed-live", ts: 20_000, title: "Active Design Chat" }
            };
          }
        };
      }
      if (url === "/api/handoff") {
        handoffCalls.push(body);
        if (delayNextHandoff) {
          delayNextHandoff = false;
          await new Promise((resolve) => {
            releaseDelayedHandoff = resolve;
          });
        }
        const cid = body.conversationId || "conv-followed-live";
        return {
          ok: true,
          status: 200,
          async json() {
            return {
              ok: true,
              scope: "conversation",
              conversationId: cid,
              confirmedConversation: body.conversationConfirmed === true,
              markdown: `# Live Fact Brief for ${cid}\n- Context: 42k / 200k`,
              summary: "Live summary",
              bytes: 64,
              truncated: false,
              incidentKey: "",
              anchors: {
                confirmed: body.conversationConfirmed === true,
                conversationId: cid,
                workspace: "e:/work/agy-dart",
                resumeSameWindow: "ctx_resume({})",
                resumeCrossWindow: `ctx_resume({ sessionId: "${cid}" })`
              }
            };
          }
        };
      }
      if (url === "/api/watchdog") {
        return {
          ok: true,
          status: 200,
          async json() {
            return {
              ok: true,
              enabled: true,
              current: null,
              sessions: [
                {
                  conversationId: "conv-followed-live",
                  convTitle: "Active Design Chat",
                  phase: "IDLE",
                  lastUserTurnTs: 20_000,
                  lastTurnSynthetic: false,
                  lastActivityTs: 20_000,
                  isSubagent: false
                }
              ],
              alertingSessions: [],
              lastHostFocused: { conversationId: "conv-followed-live", ts: 20_000, title: "Active Design Chat" }
            };
          }
        };
      }
      return { ok: true, status: 200, async json() { return { ok: true }; } };
    }
  });
  await flushMicrotasks(12);

  // 1. data-popout="1" set and redundant hidden-panel endpoints skipped
  assert.equal(vmEnv.docElAttrs["data-popout"], "1");
  assert.equal(
    vmEnv.fetchCalls.some((c) => c.url === "/api/doctor" || c.url === "/api/resume" || c.url === "/api/safety-audit"),
    false,
    "slim ?popout=1 must skip /api/doctor, /api/resume, and /api/safety-audit polls"
  );

  // 2. Auto-follow target (without manual lock) is treated as confirmed in ?popout=1 mode
  assert.equal(vmEnv.evalExpr("selectedConvOverride"), "");
  assert.equal(vmEnv.evalExpr("inferredFallbackConvId"), "conv-followed-live");
  assert.equal(vmEnv.evalExpr("getConfirmedConversationId()"), "conv-followed-live");
  assert.equal(vmEnv.evalExpr("isCurrentConversationConfirmed()"), true);
  assert.equal(vmEnv.evalExpr("getManualWarmTargetConversationId()"), "conv-followed-live");
  assert.equal(vmEnv.getEl("popout-copy-prompt-btn").disabled, false);
  assert.equal(vmEnv.getEl("popout-copy-brief-btn").disabled, false);

  // 3. One-click Copy Handoff Prompt fetches confirmed /api/handoff and copies semantic prompt
  vmEnv.evalExpr("setLanguage('zh', false)");
  const promptRes = await vmEnv.evalExpr("quickCopyPopoutHandoff('prompt')");
  assert.equal(promptRes.ok, true);
  assert.equal(promptRes.kind, "prompt");
  assert.equal(handoffCalls.length, 1);
  assert.equal(handoffCalls[0].conversationId, "conv-followed-live");
  assert.equal(handoffCalls[0].conversationConfirmed, true);
  assert.equal(vmEnv.copiedTexts.length, 1);
  assert.ok(vmEnv.copiedTexts[0].includes("交接单"), "copied prompt must be semantic handoff prompt");
  assert.ok(vmEnv.copiedTexts[0].includes("conv-followed-live"), "copied prompt must include followed conversation anchor");
  assert.equal(vmEnv.getEl("popout-copy-prompt-btn").textContent, "指令已复制");

  // 4. Immediate follow-up Copy Live Brief reuses fresh (<5s) snapshot without duplicate fetch
  const briefRes = await vmEnv.evalExpr("quickCopyPopoutHandoff('brief')");
  assert.equal(briefRes.ok, true);
  assert.equal(briefRes.kind, "brief");
  assert.equal(handoffCalls.length, 1, "fresh snapshot (<5s) should be reused for back-to-back copy");
  assert.equal(vmEnv.copiedTexts.length, 2);
  assert.ok(vmEnv.copiedTexts[1].includes("# Live Fact Brief for conv-followed-live"));
  assert.equal(vmEnv.getEl("popout-copy-brief-btn").textContent, "已复制");

  // 5. Collapsible preview toggle opens & closes #kv-handoff-drawer and syncs aria-expanded + label
  const toggleBtn = vmEnv.getEl("popout-preview-toggle-btn");
  const toggleLabel = vmEnv.getEl("popout-preview-toggle-label");
  const drawer = vmEnv.getEl("kv-handoff-drawer");
  assert.equal(toggleBtn.getAttribute("aria-expanded"), "false");
  assert.equal(toggleLabel.textContent, "预览实时简报");

  vmEnv.evalExpr("toggleHandoffDrawer()");
  assert.equal(drawer.classList.contains("hidden"), false);
  assert.equal(toggleBtn.getAttribute("aria-expanded"), "true");
  assert.equal(toggleLabel.textContent, "收起预览");

  vmEnv.evalExpr("toggleHandoffDrawer()");
  assert.equal(drawer.classList.contains("hidden"), true);
  assert.equal(toggleBtn.getAttribute("aria-expanded"), "false");
  assert.equal(toggleLabel.textContent, "预览实时简报");

  // 6. Mid-flight conversation switch cancels quickCopyPopoutHandoff with zero stale clipboard write
  vmEnv.evalExpr("lastHandoffLoadedMs = 0;");
  delayNextHandoff = true;
  const pendingCopy = vmEnv.evalExpr("quickCopyPopoutHandoff('brief')");
  await flushMicrotasks(4);
  const wdSwitched = {
    enabled: true,
    sessions: [
      { conversationId: "conv-followed-live", convTitle: "Active Design Chat", phase: "IDLE", lastUserTurnTs: 20_000, isSubagent: false },
      { conversationId: "conv-switched-new", convTitle: "New Target Chat", phase: "IDLE", lastUserTurnTs: 25_000, isSubagent: false }
    ],
    lastHostFocused: { conversationId: "conv-switched-new", ts: 25_000, title: "New Target Chat" }
  };
  vmEnv.evalExpr(`maybeAdvanceStandaloneFallbackConversation(${JSON.stringify(wdSwitched)})`);
  assert.equal(vmEnv.evalExpr("inferredFallbackConvId"), "conv-switched-new");
  releaseDelayedHandoff();
  const staleRes = await pendingCopy;
  assert.equal(staleRes.ok, false);
  assert.equal(staleRes.reason, "stale_target");
  assert.equal(vmEnv.copiedTexts.length, 2, "cancelled stale copy must not touch clipboard");

  // 7. Ultra-compact popout labels & CSS hide rules: short Warm/续温 & Cache TTL/缓存 TTL labels, hidden meta-row/interval/follow/preview
  vmEnv.evalExpr("renderKeepaliveControls({ enabled: true, usedCount: 1, maxCount: 3, isCustomOverride: true, intervalSec: 240 })");
  assert.equal(vmEnv.getEl("kv-keepalive-btn").innerText, "续温:1/3");
  assert.equal(vmEnv.getEl("auto-follow-chip").textContent, "自动跟随");
  vmEnv.evalExpr("kvTtlState = { lastPlannerMs: Date.now() - 30000, cacheTtlSec: 1200, clockOffsetMs: 0, ttlSource: 'empirical' }; renderLocalTtlCountdown();");
  assert.equal(vmEnv.getEl("kv-ttl-bar-label").textContent, "缓存 TTL");
  assert.ok(vmEnv.getEl("kv-ttl-bar-label").title.includes("提示词缓存 TTL"));

  const cssSrc = fs.readFileSync(path.join(REPO_ROOT, "sidecars/dashboard/ui/styles.css"), "utf8");
  for (const hiddenSel of [
    '[data-popout="1"] .ctx-meta-row',
    '[data-popout="1"] #kv-keepalive-interval',
    '[data-popout="1"] #kv-keepalive-interval-custom-wrap',
    '[data-popout="1"] #kv-keepalive-follow-btn',
    '[data-popout="1"] .popout-handoff-footer',
    '[data-popout="1"] #kv-handoff-drawer',
    '[data-popout="1"] .ttl-head-right'
  ]) {
    assert.ok(cssSrc.includes(hiddenSel), `popout CSS must include ${hiddenSel}`);
  }

  // 8. Non-popout regular standalone mode must NOT set data-popout and must keep inferredFallbackConvId unconfirmed
  const regularStandalone = createPopoutDashboardVm({
    hasSidecar: false,
    locationSearch: ""
  });
  await flushMicrotasks();
  assert.equal(regularStandalone.docElAttrs["data-popout"], undefined);
  regularStandalone.evalExpr("setLanguage('zh', false); renderKeepaliveControls({ enabled: true, usedCount: 1, maxCount: 3, isCustomOverride: false });");
  assert.equal(regularStandalone.getEl("kv-keepalive-btn").innerText, "自动续温：1/3");
  regularStandalone.evalExpr("inferredFallbackConvId = 'conv-regular-inferred';");
  assert.equal(regularStandalone.evalExpr("getConfirmedConversationId()"), "");
  assert.equal(regularStandalone.evalExpr("isCurrentConversationConfirmed()"), false);
});

test("v1.13.0-13: 0-context immunity — CLI hijack filtering, delayed subagent recovery, transient empty/missing read grace, kv.ok===false guard & stats-before-kv flash prevention", async () => {
  // 1. isCliTranscriptPath identifies Windows & POSIX antigravity-cli roots without false positives
  assert.equal(
    isCliTranscriptPath("C:\\Users\\Alice\\.gemini\\antigravity-cli\\brain\\abc\\.system_generated\\logs\\transcript_full.jsonl"),
    true
  );
  assert.equal(
    isCliTranscriptPath("/home/alice/.gemini/antigravity-cli/brain/abc/transcript.jsonl"),
    true
  );
  assert.equal(
    isCliTranscriptPath("C:\\Users\\Alice\\.gemini\\antigravity\\brain\\abc\\.system_generated\\logs\\transcript_full.jsonl"),
    false
  );
  assert.equal(isCliTranscriptPath("C:\\work\\antigravity-cli-demo\\transcript.jsonl"), false);

  // 2. WatchdogMonitor exposes isCliSession on both IDLE and active evaluated sessions
  const memMeta = new Map();
  const mockStore = {
    dbPath: ":memory:",
    getMeta: (k, d = "") => (memMeta.has(k) ? memMeta.get(k) : d),
    setMeta: (k, v) => { memMeta.set(k, String(v)); },
    deleteMeta: (k) => { memMeta.delete(k); },
    listMetaByPrefix: (prefix) => {
      const rows = [];
      for (const [key, value] of memMeta.entries()) {
        if (key.startsWith(prefix)) rows.push({ key, value });
      }
      return rows;
    },
    isWatchdogEnabled: () => true,
    isWatchdogDesktopNotifyEnabled: () => false,
    isTtlDesktopNotifyEnabled: () => false,
    getGlobalTtlKeepaliveMaxCount: () => 0,
    getFallbackNonZeroKeepaliveMaxCount: () => 1,
    getGlobalTtlKeepaliveMinContextPct: () => 15,
    getGlobalTtlKeepaliveIntervalSec: () => 0,
    getTtlKeepaliveIntervalSec: () => 0,
    getTtlKeepaliveDeliveryMs: () => 0,
    getTtlKeepaliveState: () => ({ usedCount: 0, coldMissTripped: false, lastSentTs: 0, lastError: "" }),
    hasCustomTtlKeepaliveOverride: () => false,
    isTtlKeepaliveEnabled: () => false,
    getTtlKeepaliveMaxCount: () => 0,
    getUiLangInfo: () => ({ lang: "en", source: "default" })
  };

  recordHookLeaseTransition(
    mockStore,
    "PreInvocation",
    { conversationId: "conv-gui-main", lastUserInput: "build app", invocationNum: 0 },
    {
      directConvId: "conv-gui-main",
      nowMs: 50_000,
      transcriptPath: "C:\\Users\\Alice\\.gemini\\antigravity\\brain\\conv-gui-main\\.system_generated\\logs\\transcript_full.jsonl"
    }
  );
  recordHookLeaseTransition(
    mockStore,
    "Stop",
    { conversationId: "conv-gui-main" },
    { directConvId: "conv-gui-main", nowMs: 52_000 }
  );
  recordHookLeaseTransition(
    mockStore,
    "PreInvocation",
    { conversationId: "conv-cli-headless", lastUserInput: "run test", invocationNum: 0 },
    {
      directConvId: "conv-cli-headless",
      nowMs: 55_000,
      transcriptPath: "C:\\Users\\Alice\\.gemini\\antigravity-cli\\brain\\conv-cli-headless\\.system_generated\\logs\\transcript_full.jsonl"
    }
  );

  const mon = new WatchdogMonitor({
    getStore: () => mockStore,
    nowFn: () => 56_000,
    lookupSummaryFn: () => ({ found: false, title: "", cwd: "", isSubagent: false, lastUserInputMs: 0 })
  });
  const wdStatus = mon.getStatus({ scope: "conversation", refresh: true });
  const guiSess = wdStatus.sessions.find((s) => s.conversationId === "conv-gui-main");
  const cliSess = wdStatus.sessions.find((s) => s.conversationId === "conv-cli-headless");
  assert.equal(guiSess?.isCliSession, false);
  assert.equal(cliSess?.isCliSession, true);

  // 3. ?popout=1 auto-follow ignores newer isCliSession headless sessions and recovers from delayed subagent classification
  let releaseDelayedKv = null;
  let holdNextKv = false;
  let kvResponseMode = "valid"; // "valid" | "ok_false" | "new_conv"
  const vmEnv = createPopoutDashboardVm({
    hasSidecar: false,
    locationSearch: "?popout=1",
    fetchImpl: async (url) => {
      if (url === "/api/popout") {
        return { ok: true, status: 200, async json() { return { ok: true, alwaysOnTop: true, alwaysOnTopSupported: true }; } };
      }
      if (url === "/api/stats") {
        return { ok: true, status: 200, async json() { return { ok: true, totalRawBytes: 50000, totalReturnedBytes: 10000 }; } };
      }
      if (url === "/api/cache-diag") {
        if (holdNextKv) {
          holdNextKv = false;
          await new Promise((r) => { releaseDelayedKv = r; });
        }
        if (kvResponseMode === "ok_false") {
          return { ok: true, status: 200, async json() { return { ok: false, transcriptFound: false, error: "EBUSY" }; } };
        }
        if (kvResponseMode === "new_conv") {
          return {
            ok: true,
            status: 200,
            async json() {
              return {
                ok: true,
                transcriptFound: true,
                turnsWithUsage: 4,
                currentContextTokens: 150000,
                modelProfile: { id: "gemini-4-512k", windowTokens: 512000 },
                watermark: "ok",
                warnTokens: 332800,
                criticalTokens: 409600,
                cacheTtlSec: 1200
              };
            }
          };
        }
        return {
          ok: true,
          status: 200,
          async json() {
            return {
              ok: true,
              transcriptFound: true,
              turnsWithUsage: 8,
              currentContextTokens: 256000,
              modelProfile: { id: "gemini-4-512k", windowTokens: 512000 },
              watermark: "ok",
              warnTokens: 332800,
              criticalTokens: 409600,
              cacheTtlSec: 1200
            };
          }
        };
      }
      if (url === "/api/watchdog") {
        return {
          ok: true,
          status: 200,
          async json() {
            return {
              ok: true,
              enabled: true,
              sessions: [
                { conversationId: "conv-gui-1", convTitle: "Main GUI", phase: "IDLE", lastUserTurnTs: 10_000, isSubagent: false, isCliSession: false },
                { conversationId: "conv-cli-99", convTitle: "", phase: "TOOL_RUNNING", lastUserTurnTs: 90_000, isSubagent: false, isCliSession: true }
              ]
            };
          }
        };
      }
      return { ok: true, status: 200, async json() { return { ok: true }; } };
    }
  });
  await flushMicrotasks(8);
  assert.equal(vmEnv.evalExpr("inferredFallbackConvId"), "conv-gui-1", "CLI headless session must NOT hijack popout auto-follow");
  assert.equal(vmEnv.getEl("kv-ctx-tokens").innerText, "256k / 512k");
  assert.equal(vmEnv.getEl("kv-ctx-pct").textContent, "50.0%");

  // 4. kvP receiving HTTP 200 with { ok: false } must NOT wipe valid context to 0 tok
  kvResponseMode = "ok_false";
  await vmEnv.evalExpr("refreshData(false)");
  await flushMicrotasks(6);
  assert.equal(vmEnv.getEl("kv-ctx-tokens").innerText, "256k / 512k", "transient kv.ok===false must preserve previous context");
  assert.equal(vmEnv.getEl("kv-ctx-pct").textContent, "50.0%");

  // 5. Delayed subagent reclassification clears poisoned anchor and snaps back to primary GUI chat
  vmEnv.evalExpr(`maybeAdvanceStandaloneFallbackConversation(${JSON.stringify({
    enabled: true,
    sessions: [
      { conversationId: "conv-gui-1", convTitle: "Main GUI", phase: "IDLE", lastUserTurnTs: 10_000, isSubagent: false, isCliSession: false },
      { conversationId: "conv-late-sub", convTitle: "", phase: "LLM_INFLIGHT", lastUserTurnTs: 80_000, isSubagent: false, isCliSession: false }
    ]
  })})`);
  assert.equal(vmEnv.evalExpr("inferredFallbackConvId"), "conv-late-sub");
  vmEnv.evalExpr(`maybeAdvanceStandaloneFallbackConversation(${JSON.stringify({
    enabled: true,
    sessions: [
      { conversationId: "conv-gui-1", convTitle: "Main GUI", phase: "IDLE", lastUserTurnTs: 10_000, isSubagent: false, isCliSession: false },
      { conversationId: "conv-late-sub", convTitle: "", phase: "LLM_INFLIGHT", lastUserTurnTs: 80_000, isSubagent: true, isCliSession: false }
    ]
  })})`);
  assert.equal(
    vmEnv.evalExpr("inferredFallbackConvId"),
    "conv-gui-1",
    "reclassified subagent must clear poisoned anchor and immediately recover to primary GUI session"
  );

  // 6. On conversation switch, statsP arriving ahead of kvP must NOT flash kv-ctx-pct to 0%
  kvResponseMode = "valid";
  await vmEnv.evalExpr("refreshData(false)");
  await flushMicrotasks(6);
  assert.equal(vmEnv.getEl("kv-ctx-pct").textContent, "50.0%");

  kvResponseMode = "new_conv";
  holdNextKv = true;
  vmEnv.evalExpr(`maybeAdvanceStandaloneFallbackConversation(${JSON.stringify({
    enabled: true,
    sessions: [
      { conversationId: "conv-gui-1", convTitle: "Main GUI", phase: "IDLE", lastUserTurnTs: 10_000, isSubagent: false, isCliSession: false },
      { conversationId: "conv-gui-2", convTitle: "Second GUI", phase: "IDLE", lastUserTurnTs: 95_000, isSubagent: false, isCliSession: false }
    ],
    lastHostFocused: { conversationId: "conv-gui-2", ts: 95_000, title: "Second GUI" }
  })})`);
  await flushMicrotasks(6);
  assert.equal(vmEnv.evalExpr("inferredFallbackConvId"), "conv-gui-2");
  assert.equal(
    vmEnv.getEl("kv-ctx-pct").textContent,
    "50.0%",
    "statsP finishing ahead of kvP after conversation switch must NOT flash 0%"
  );
  assert.ok(typeof releaseDelayedKv === "function");
  releaseDelayedKv();
  await flushMicrotasks(8);
  assert.equal(vmEnv.getEl("kv-ctx-tokens").innerText, "150k / 512k");
  assert.equal(vmEnv.getEl("kv-ctx-pct").textContent, "29.3%");

  // 7. Server /api/cache-diag transient empty-file / missing-file grace preserves valid context within 15s
  const tmpRoot = fs.mkdtempSync(path.join(os.tmpdir(), "agy-dart-cache-grace-"));
  const prevDbPath = process.env.AGY_DART_DB_PATH;
  const prevCfgPath = process.env.AGY_DART_CONFIG_PATH;
  const testConvId = "conv-grace-test-1234";
  const txDir = path.join(tmpRoot, testConvId, ".system_generated", "logs");
  fs.mkdirSync(txDir, { recursive: true });
  const txPath = path.join(txDir, "transcript_full.jsonl");
  const nowIso = new Date().toISOString();
  const validLine = JSON.stringify({
    step_index: 1,
    source: "MODEL",
    type: "PLANNER_RESPONSE",
    status: "DONE",
    created_at: nowIso,
    model: "gemini-4-neon-xhigh",
    input_tokens: 12000,
    cache_read_tokens: 188000,
    output_tokens: 400
  });
  fs.writeFileSync(txPath, `${validLine}\n`, "utf8");

  process.env.AGY_DART_DB_PATH = path.join(tmpRoot, "ctx.db");
  process.env.AGY_DART_CONFIG_PATH = path.join(tmpRoot, "config.json");
  resetConfigCache();
  closeRuntimeStore();
  resetParsedDiagCache();
  try {
    const { ContextModeStore } = await import("../context/lib/store.js");
    const seedStore = new ContextModeStore(process.env.AGY_DART_DB_PATH);
    seedStore.open();
    recordHookLeaseTransition(
      seedStore,
      "PreInvocation",
      { conversationId: testConvId, lastUserInput: "hello", invocationNum: 0 },
      { directConvId: testConvId, transcriptPath: txPath, nowMs: Date.now() }
    );
    seedStore.close();
    const routes = new Map();
    registerSidecarRoutes({
      api(route, handler, method) {
        routes.set(`${method}:${route}`, handler);
      }
    });
    const cacheDiagHandler = routes.get("POST:/api/cache-diag");

    const r1 = await cacheDiagHandler({ scope: "conversation", conversationId: testConvId });
    assert.equal(r1.ok, true);
    assert.equal(r1.transcriptFound, true);
    assert.equal(r1.currentContextTokens, 200000);

    // Transient 0-byte mid-write truncation must preserve 200k instead of dropping to 0 tok
    fs.writeFileSync(txPath, "", "utf8");
    const r2 = await cacheDiagHandler({ scope: "conversation", conversationId: testConvId });
    assert.equal(r2.ok, true);
    assert.equal(r2.transcriptFound, true);
    assert.equal(r2.currentContextTokens, 200000, "transient 0-byte file must serve grace-cached valid diag");

    // Transient missing file (atomic rename window) must also preserve 200k within grace window
    fs.unlinkSync(txPath);
    const r3 = await cacheDiagHandler({ scope: "conversation", conversationId: testConvId });
    assert.equal(r3.ok, true);
    assert.equal(r3.transcriptFound, true);
    assert.equal(r3.currentContextTokens, 200000, "transient missing file must serve grace-cached valid diag");

    // A genuinely brand-new conversation with no prior valid diag still reports 0 context
    const rFresh = await cacheDiagHandler({ scope: "conversation", conversationId: "conv-brand-new-empty-9999" });
    assert.equal(rFresh.ok, true);
    assert.equal(rFresh.transcriptFound, false);
    assert.equal(rFresh.currentContextTokens, 0);
  } finally {
    resetParsedDiagCache();
    closeRuntimeStore();
    resetConfigCache();
    if (prevDbPath === undefined) delete process.env.AGY_DART_DB_PATH;
    else process.env.AGY_DART_DB_PATH = prevDbPath;
    if (prevCfgPath === undefined) delete process.env.AGY_DART_CONFIG_PATH;
    else process.env.AGY_DART_CONFIG_PATH = prevCfgPath;
    fs.rmSync(tmpRoot, { recursive: true, force: true });
  }
});

test("v1.13.0-14: pre-release edge fixes — concurrent open dedup, quick-copy failure feedback & lifecycle teardown state reset", async () => {
  // 1. Concurrent handlePopoutMutation('open') deduplicates in-flight launches to a single openWindowFn call
  let openCalls = 0;
  let releaseOpen = null;
  const openOpts = {
    platform: "win32",
    resolveUrl: async () => ({ ok: true, url: "http://127.0.0.1:43210/?popout=1", reused: false }),
    openWindowFn: async (url) => {
      openCalls += 1;
      await new Promise((r) => { releaseOpen = r; });
      return { ok: true, launched: true, focusedExisting: false, url, alwaysOnTop: true };
    }
  };
  const p1 = handlePopoutMutation({ action: "open", conversationId: "conv-dup-a" }, openOpts);
  const p2 = handlePopoutMutation({ action: "open", conversationId: "conv-dup-b" }, openOpts);
  await new Promise((r) => setTimeout(r, 15));
  assert.equal(openCalls, 1, "concurrent popout open calls must share the in-flight openWindowFn");
  assert.ok(typeof releaseOpen === "function");
  releaseOpen();
  const [res1, res2] = await Promise.all([p1, p2]);
  assert.equal(res1.ok, true);
  assert.equal(res2.ok, true);
  assert.equal(openCalls, 1);

  // 2. quickCopyPopoutHandoff flashes Copy Failed when /api/handoff returns empty/error on unchanged conversation
  const vmEnv = createPopoutDashboardVm({
    hasSidecar: false,
    locationSearch: "?popout=1",
    fetchImpl: async (url) => {
      if (url === "/api/popout") {
        return { ok: true, status: 200, async json() { return { ok: true, alwaysOnTop: true, alwaysOnTopSupported: true }; } };
      }
      if (url === "/api/watchdog") {
        return {
          ok: true,
          status: 200,
          async json() {
            return {
              ok: true,
              enabled: true,
              sessions: [{ conversationId: "conv-fail-test", convTitle: "Fail Chat", phase: "IDLE", lastUserTurnTs: 20_000, isSubagent: false }]
            };
          }
        };
      }
      if (url === "/api/handoff") {
        return { ok: false, status: 500, async json() { return { error: "handoff_unavailable" }; } };
      }
      return { ok: true, status: 200, async json() { return { ok: true }; } };
    }
  });
  await flushMicrotasks(8);
  vmEnv.evalExpr("setLanguage('zh', false)");
  const failRes = await vmEnv.evalExpr("quickCopyPopoutHandoff('brief')");
  assert.equal(failRes.ok, false);
  assert.equal(failRes.reason, "load_failed");
  assert.equal(vmEnv.getEl("popout-copy-brief-btn").textContent, "复制失败");

  // 3. teardownDashboardLifecycle resets popoutFeedbackTipKey, popoutFeedbackLabelKey & popoutQuickHandoffBusyKind
  vmEnv.evalExpr(`
    popoutFeedbackTipKey = 'popoutOpenTip';
    popoutFeedbackLabelKey = 'popoutOpenedLabel';
    popoutQuickHandoffBusyKind = 'prompt';
    teardownDashboardLifecycle();
  `);
  assert.equal(vmEnv.evalExpr("popoutFeedbackTipKey"), "");
  assert.equal(vmEnv.evalExpr("popoutFeedbackLabelKey"), "");
  assert.equal(vmEnv.evalExpr("popoutQuickHandoffBusyKind"), "");
});

test("v1.13.0-15: double-window prevention — closes stale exact-title companion windows on fresh port launch, excludes stubborn HWNDs, dedupes in configure, avoids windowsHide on Chromium app spawn, and raises cold PowerShell timeout", async () => {
  const edgePath = "C:\\Program Files (x86)\\Microsoft\\Edge\\Application\\msedge.exe";
  const events = [];
  const mockSpawn = (cmd, args, opts) => {
    events.push({ kind: "spawn", cmd, args, opts });
    return { on() {}, unref() {} };
  };
  const mockExec = (_file, _args, opts, cb) => {
    const action = opts?.env?.AGY_DART_POPOUT_WIN_ACTION;
    events.push({
      kind: "exec",
      action,
      timeout: opts?.timeout,
      windowsHide: opts?.windowsHide,
      dedupe: opts?.env?.AGY_DART_POPOUT_DEDUPE,
      exactOnly: opts?.env?.AGY_DART_POPOUT_EXACT_ONLY,
      exclude: opts?.env?.AGY_DART_POPOUT_EXCLUDE_HWNDS || ""
    });
    if (action === "close") {
      cb(null, "STILL_OPEN:11111,22222\r\n");
      return;
    }
    if (action === "configure") {
      cb(null, "CONFIG_OK_PINNED\r\n");
      return;
    }
    cb(null, "NONE\r\n");
  };

  // 1. Fresh-port launch (focusExisting: false) closes stale exact-title companion windows BEFORE spawning
  //    and passes any stubborn still-open HWNDs into configure's exclude list + dedupe=1.
  const freshRes = await openPopoutCompanionWindow("http://127.0.0.1:54321/?popout=1", {
    platform: "win32",
    focusExisting: false,
    env: { "ProgramFiles(x86)": "C:\\Program Files (x86)" },
    existsSync: (p) => p === edgePath,
    spawnFn: mockSpawn,
    execFileFn: mockExec
  });
  assert.equal(freshRes.ok, true);
  assert.equal(freshRes.launched, true);
  assert.equal(freshRes.configured, true);
  assert.equal(freshRes.alwaysOnTop, true);
  assert.deepEqual(
    events.map((e) => (e.kind === "exec" ? `exec:${e.action}` : "spawn")),
    ["exec:close", "spawn", "exec:configure"],
    "fresh-port launch must close stale companion windows before spawning, then configure the new window"
  );
  const spawnEvent = events.find((e) => e.kind === "spawn");
  assert.equal(spawnEvent.cmd, edgePath);
  assert.equal(spawnEvent.args.includes("--new-window"), false, "Chromium --app launch must omit redundant --new-window");
  assert.equal(
    spawnEvent.opts.windowsHide,
    false,
    "Chromium GUI --app spawn must not pass windowsHide:true (prevents hidden window on cold/background Edge)"
  );
  const cfgEvent = events.find((e) => e.kind === "exec" && e.action === "configure");
  assert.equal(cfgEvent.windowsHide, true, "PowerShell helper must remain windowsHide:true");
  assert.equal(cfgEvent.exclude, "11111,22222", "configure must exclude any stubborn stale HWNDs");
  assert.equal(cfgEvent.dedupe, "1", "configure must enable exact-title duplicate cleanup");
  assert.equal(cfgEvent.exactOnly, "1", "Chromium --app configure must require exact standalone app title so normal browser tabs are never shrunk");

  // 1b. Reused-port open (focusExisting: true) in Chromium app mode passes exactOnly=1 to focus (never hijacks a normal multi-tab browser window)
  const focusEnvSeen = [];
  const focusAppRes = await openPopoutCompanionWindow("http://127.0.0.1:54321/?popout=1", {
    platform: "win32",
    focusExisting: true,
    env: { "ProgramFiles(x86)": "C:\\Program Files (x86)" },
    existsSync: (p) => p === edgePath,
    spawnFn: mockSpawn,
    execFileFn: (_f, _a, opts, cb) => {
      focusEnvSeen.push({ action: opts?.env?.AGY_DART_POPOUT_WIN_ACTION, exactOnly: opts?.env?.AGY_DART_POPOUT_EXACT_ONLY });
      cb(null, "WARNING: harmless banner\r\nFOCUSED\r\n");
    }
  });
  assert.equal(focusAppRes.ok, true);
  assert.equal(focusAppRes.focusedExisting, true, "multiline stdout with leading warning must still parse trailing FOCUSED token");
  assert.deepEqual(focusEnvSeen, [{ action: "focus", exactOnly: "1" }]);

  // 2. closeExistingPopoutWindows parses CLOSED/NONE/STILL_OPEN and handles unsupported platforms cleanly
  const closedOk = await closeExistingPopoutWindows({
    platform: "win32",
    execFileFn: (_f, _a, _o, cb) => cb(null, "CLOSED:2\n")
  });
  assert.deepEqual(closedOk, { ok: true, supported: true, closedCount: 2, stillOpenHwnds: [] });
  const closedNone = await closeExistingPopoutWindows({
    platform: "win32",
    execFileFn: (_f, _a, _o, cb) => cb(null, "NONE\n")
  });
  assert.deepEqual(closedNone, { ok: true, supported: true, closedCount: 0, stillOpenHwnds: [] });
  const closeUnsupported = await closeExistingPopoutWindows({ platform: "darwin" });
  assert.equal(closeUnsupported.supported, false);

  // 3. focusExistingPopoutWindow uses >= 8000ms timeout to survive cold PowerShell Add-Type compile
  let focusTimeout = 0;
  await focusExistingPopoutWindow({
    platform: "win32",
    execFileFn: (_f, _a, opts, cb) => {
      focusTimeout = opts.timeout;
      cb(null, "FOCUSED\n");
    }
  });
  assert.ok(focusTimeout >= 8000, `focusExistingPopoutWindow timeout should be >= 8000ms, got ${focusTimeout}`);

  // 4. Win32 PowerShell helper safety invariants: exact-only close/dedupe, 64-bit IntPtr compare, non-topmost preference, and no reserved $matches var
  assert.equal(/\$(?:matches)\b/i.test(WIN32_WINDOW_HELPER_PS), false, "PowerShell script must not overwrite automatic $matches variable");
  assert.ok(WIN32_WINDOW_HELPER_PS.includes("FindCompanionWindows($targetTitle, $true, $excludeRaw)"), "close must strictly require exact standalone app title");
  assert.ok(WIN32_WINDOW_HELPER_PS.includes("FindCompanionWindows($targetTitle, $true, '')"), "dedupe must scan all exact-title companion windows including stubborn stale HWNDs");
  assert.ok(WIN32_WINDOW_HELPER_PS.includes("$dup.ToInt64() -ne $keepId"), "dedupe must compare 64-bit IntPtr values explicitly");
  assert.ok(WIN32_WINDOW_HELPER_PS.includes("RequestClose"), "Win32 helper must cleanly post WM_CLOSE to stale/duplicate exact-title companion windows");
});

test("v1.13.0-16: background anti-freeze hardening — isolated profile seeding, /ui/popout-worker.js asset, hidden-doc polling, worker ticker, hung-fetch timeout preemption, resume self-heal & stale indicator", async () => {
  // 1. resolvePopoutProfileDir & preparePopoutProfileDir seed First Run + non-sleeping Preferences without clobbering user keys
  const tmpBase = fs.mkdtempSync(path.join(os.tmpdir(), "agy-dart-popout-prof-"));
  try {
    const resolvedDir = resolvePopoutProfileDir({
      browser: "edge",
      platform: process.platform,
      env: { HOME: tmpBase, USERPROFILE: tmpBase }
    });
    assert.ok(resolvedDir.endsWith(path.join(".agy-dart", "popout-profile", "edge")));

    // Pre-existing custom key must survive merge while sleeping_tabs/background_mode/efficiency_mode are forced off
    fs.mkdirSync(path.join(resolvedDir, "Default"), { recursive: true });
    fs.writeFileSync(
      path.join(resolvedDir, "Default", "Preferences"),
      JSON.stringify({ custom_keep: "yes", sleeping_tabs: { enabled: true, timeout_seconds: 300 } }),
      "utf8"
    );
    const prep1 = preparePopoutProfileDir(resolvedDir);
    assert.equal(prep1.ok, true);
    assert.equal(prep1.wrotePrefs, true);
    assert.equal(fs.existsSync(path.join(resolvedDir, "First Run")), true);
    const prefs = JSON.parse(fs.readFileSync(path.join(resolvedDir, "Default", "Preferences"), "utf8"));
    assert.equal(prefs.custom_keep, "yes");
    assert.equal(prefs.sleeping_tabs.enabled, false);
    assert.equal(prefs.sleeping_tabs.timeout_seconds, 300);
    assert.equal(prefs.background_mode.enabled, false);
    assert.equal(prefs.efficiency_mode.enabled, 0);
    assert.equal(prefs.browser.has_seen_welcome_page, true);
    assert.equal(prefs.profile.exit_type, "Normal");
    assert.equal(prefs.profile.exited_cleanly, true);

    // Second call is an idempotent no-op write
    const prep2 = preparePopoutProfileDir(resolvedDir);
    assert.equal(prep2.ok, true);
    assert.equal(prep2.wrotePrefs, false);

    // Unparseable / mid-flush Preferences file must NOT be clobbered
    const partialRaw = "{\"sleeping_tabs\":";
    fs.writeFileSync(path.join(resolvedDir, "Default", "Preferences"), partialRaw, "utf8");
    const prepCorrupt = preparePopoutProfileDir(resolvedDir);
    assert.equal(prepCorrupt.ok, true);
    assert.equal(prepCorrupt.wrotePrefs, false);
    assert.equal(
      fs.readFileSync(path.join(resolvedDir, "Default", "Preferences"), "utf8"),
      partialRaw,
      "preparePopoutProfileDir must never overwrite an unparseable/mid-flush Preferences file"
    );

    // openPopoutCompanionWindow fail-open strips --user-data-dir if prepareProfileFn fails
    const edgePath = "C:\\Program Files (x86)\\Microsoft\\Edge\\Application\\msedge.exe";
    let spawnedArgs = [];
    const fallbackLaunch = await openPopoutCompanionWindow("http://127.0.0.1:54321/?popout=1", {
      platform: "win32",
      focusExisting: false,
      env: { "ProgramFiles(x86)": "C:\\Program Files (x86)", USERPROFILE: "C:\\Users\\TestUser" },
      existsSync: (p) => p === edgePath,
      prepareProfileFn: () => ({ ok: false, error: "readonly" }),
      spawnFn: (_cmd, args) => {
        spawnedArgs = args;
        return { on() {}, unref() {} };
      },
      execFileFn: (_f, _a, opts, cb) => {
        const act = opts?.env?.AGY_DART_POPOUT_WIN_ACTION;
        cb(null, act === "configure" ? "CONFIG_OK_PINNED\r\n" : "NONE\r\n");
      }
    });
    assert.equal(fallbackLaunch.ok, true);
    assert.equal(spawnedArgs.some((a) => a.startsWith("--user-data-dir=")), false);
    assert.ok(spawnedArgs.includes("--disable-background-timer-throttling"));

    // Under node --test, explicit profileDir without prepareProfileFn must still honor isPopoutTestSuppressed (zero disk writes)
    const untouchedProf = path.join(tmpBase, "should-not-exist-under-test");
    const testNoWrite = await openPopoutCompanionWindow("http://127.0.0.1:54321/?popout=1", {
      platform: "win32",
      focusExisting: false,
      profileDir: untouchedProf,
      env: { "ProgramFiles(x86)": "C:\\Program Files (x86)" },
      existsSync: (p) => p === edgePath,
      spawnFn: () => ({ on() {}, unref() {} }),
      execFileFn: (_f, _a, opts, cb) => {
        const act = opts?.env?.AGY_DART_POPOUT_WIN_ACTION;
        cb(null, act === "configure" ? "CONFIG_OK_PINNED\r\n" : "NONE\r\n");
      }
    });
    assert.equal(testNoWrite.ok, true);
    assert.equal(fs.existsSync(untouchedProf), false, "isPopoutTestSuppressed must prevent disk profile creation even when profileDir is explicit");
  } finally {
    fs.rmSync(tmpBase, { recursive: true, force: true });
  }

  // 2. Standalone server serves same-origin /ui/popout-worker.js with strict no-store JS headers
  await withIsolatedRuntimeEnv(async () => {
    const srv = createStandaloneServer({ reuseRuntime: true });
    const { port } = await listenEphemeral(srv);
    try {
      const workerRes = await fetch(`http://127.0.0.1:${port}/ui/popout-worker.js`);
      assert.equal(workerRes.status, 200);
      assert.match(workerRes.headers.get("content-type") || "", /application\/javascript/i);
      assert.equal(workerRes.headers.get("cache-control"), "no-store");
      const workerSrc = await workerRes.text();
      assert.ok(workerSrc.includes("postMessage({ type: 'tick'"), "popout-worker.js must emit tick messages");
    } finally {
      await new Promise((resolve) => srv.close(resolve));
    }
  });

  // 3. ?popout=1 keeps polling even when document.hidden === true; native sidecar still skips while hidden
  const popHiddenVm = createPopoutDashboardVm({ hasSidecar: false, locationSearch: "?popout=1" });
  await popHiddenVm.evalExpr("activeRefreshPromise");
  await flushMicrotasks();
  popHiddenVm.doc.hidden = true;
  popHiddenVm.fetchCalls.length = 0;
  const popPollEntry = Array.from(popHiddenVm.intervals.values()).find((x) => x.delayMs === 1200);
  assert.ok(popPollEntry, "popout must register 1200ms poll interval");
  popPollEntry.fn();
  await popHiddenVm.evalExpr("autoRefreshPromise");
  await flushMicrotasks();
  assert.ok(
    popHiddenVm.fetchCalls.some((c) => c.url === "/api/cache-diag"),
    "popout companion must continue polling even if Windows occlusion marks document.hidden === true"
  );

  const sidecarHiddenVm = createPopoutDashboardVm({
    hasSidecar: true,
    nativeConvId: "conv-native-hidden",
    locationSearch: ""
  });
  await sidecarHiddenVm.evalExpr("activeRefreshPromise");
  await flushMicrotasks();
  sidecarHiddenVm.doc.hidden = true;
  sidecarHiddenVm.fetchCalls.length = 0;
  const sidecarPollEntry = Array.from(sidecarHiddenVm.intervals.values()).find((x) => x.delayMs === 3000);
  assert.ok(sidecarPollEntry, "native sidecar must register 3000ms poll interval");
  sidecarPollEntry.fn();
  await flushMicrotasks();
  assert.equal(
    sidecarHiddenVm.fetchCalls.length,
    0,
    "native sidecar must preserve document.hidden === true idle skip"
  );

  // 4. Dedicated Worker ticker in ?popout=1 drives TTL countdown + coalesced polling and terminates cleanly on teardown
  const createdWorkers = [];
  class MockWorker {
    constructor(scriptUrl) {
      this.scriptUrl = scriptUrl;
      this.onmessage = null;
      this.onerror = null;
      this.posted = [];
      this.terminated = false;
      createdWorkers.push(this);
    }
    postMessage(msg) {
      this.posted.push(msg);
    }
    terminate() {
      this.terminated = true;
    }
  }
  const workerVm = createPopoutDashboardVm({
    hasSidecar: false,
    locationSearch: "?popout=1",
    workerCtor: MockWorker,
    fetchImpl: async (url) => {
      if (url === "/api/cache-diag") {
        return {
          ok: true,
          status: 200,
          async json() {
            return {
              ok: true,
              transcriptFound: true,
              turnsWithUsage: 3,
              currentContextTokens: 48000,
              cacheTtlSec: 300,
              lastPlannerAt: new Date(Date.now() - 45000).toISOString(),
              serverNowMs: Date.now(),
              ttlSource: "profile"
            };
          }
        };
      }
      return { ok: true, status: 200, async json() { return { ok: true, sessions: [] }; } };
    }
  });
  await workerVm.evalExpr("activeRefreshPromise");
  await flushMicrotasks();
  assert.equal(createdWorkers.length, 1);
  assert.equal(createdWorkers[0].scriptUrl, "/ui/popout-worker.js");
  workerVm.evalExpr("kvTtlState.lastPlannerMs = Date.now() - 65000;");
  workerVm.getEl("kv-ttl-bar-text").textContent = "stale-placeholder";
  workerVm.evalExpr("lastAutoPollTriggerMs = Date.now() - 2000;");
  workerVm.fetchCalls.length = 0;
  createdWorkers[0].onmessage({ data: { type: "tick", now: Date.now() } });
  assert.notEqual(
    workerVm.getEl("kv-ttl-bar-text").textContent,
    "stale-placeholder",
    "worker tick must immediately re-render local TTL countdown"
  );
  await flushMicrotasks();
  assert.ok(workerVm.fetchCalls.some((c) => c.url === "/api/stats"), "worker tick must trigger refreshData when due");
  // Immediate follow-up pollTimer tick within <950ms coalesces instead of double-fetching
  workerVm.fetchCalls.length = 0;
  const workerBackupPoll = Array.from(workerVm.intervals.values()).find((x) => x.delayMs === 1200);
  workerBackupPoll.fn();
  await flushMicrotasks();
  assert.equal(workerVm.fetchCalls.length, 0, "pollTimer must coalesce when worker already refreshed within interval");
  // Backward clock jump (NTP/VM step) must NOT freeze popout worker/poll ticks
  workerVm.evalExpr("lastAutoPollTriggerMs = Date.now() + 60000;");
  workerVm.fetchCalls.length = 0;
  createdWorkers[0].onmessage({ data: { type: "tick", now: Date.now() } });
  await flushMicrotasks();
  assert.ok(workerVm.fetchCalls.some((c) => c.url === "/api/stats"), "backward clock jump must not freeze worker ticks");
  workerVm.evalExpr("teardownDashboardLifecycle();");
  assert.equal(createdWorkers[0].terminated, true, "teardown must terminate popout worker cleanly");

  // 5. Hung fetch auto-aborts on 6500ms timeout & stale timestamp preemption recovers without manual Refresh click
  let hangNext = false;
  let abortedCount = 0;
  const hungVm = createPopoutDashboardVm({
    hasSidecar: false,
    locationSearch: "?popout=1",
    fetchImpl: async (url, opts) => {
      if (hangNext && url === "/api/cache-diag") {
        return new Promise((_resolve, reject) => {
          if (opts?.signal) {
            opts.signal.addEventListener("abort", () => {
              abortedCount += 1;
              const err = new Error("Aborted");
              err.name = "AbortError";
              reject(err);
            });
          }
        });
      }
      return { ok: true, status: 200, async json() { return { ok: true, sessions: [] }; } };
    }
  });
  await hungVm.evalExpr("activeRefreshPromise");
  await flushMicrotasks();
  hangNext = true;
  hungVm.evalExpr("refreshData(false);");
  await flushMicrotasks(2);
  assert.equal(hungVm.evalExpr("autoRefreshInFlight"), true);
  const timeoutEntry = Array.from(hungVm.timeouts.values()).find((t) => t.delayMs === 6500);
  assert.ok(timeoutEntry, "auto-refresh must arm 6500ms timeout guard");
  timeoutEntry.fn();
  await flushMicrotasks();
  assert.equal(abortedCount, 1, "timeout guard must abort hung fetch via AbortController");
  assert.equal(hungVm.evalExpr("autoRefreshInFlight"), false, "timeout guard must clear autoRefreshInFlight immediately");

  // Even if timeout timer itself was delayed by OS sleep, stale timestamp preemption unsticks on next automatic poll
  hungVm.evalExpr("refreshData(false);");
  await flushMicrotasks(2);
  assert.equal(hungVm.evalExpr("autoRefreshInFlight"), true);
  hangNext = false;
  hungVm.evalExpr("autoRefreshStartedMs = Date.now() - 7000;");
  hungVm.fetchCalls.length = 0;
  hungVm.evalExpr("refreshData(false);");
  await flushMicrotasks(12);
  assert.ok(hungVm.fetchCalls.some((c) => c.url === "/api/cache-diag"), "stale auto-refresh must auto-preempt without manual click");
  assert.equal(hungVm.evalExpr("autoRefreshInFlight"), false);

  // 6. Page Lifecycle resume event self-heals cleared pollTimer + kvTtlTimer (synchronously & post-flush) and preempts hung in-flight requests
  const resumeWorkers = [];
  class ResumeMockWorker {
    constructor(url) {
      this.url = url;
      this.terminated = false;
      resumeWorkers.push(this);
    }
    postMessage() {}
    terminate() {
      this.terminated = true;
    }
  }
  let resumeHangNext = false;
  let resumeAbortedCount = 0;
  const resumeVm = createPopoutDashboardVm({
    hasSidecar: false,
    locationSearch: "?popout=1",
    workerCtor: ResumeMockWorker,
    fetchImpl: async (url, opts) => {
      if (resumeHangNext && url === "/api/cache-diag") {
        return new Promise((_resolve, reject) => {
          if (opts?.signal) {
            opts.signal.addEventListener("abort", () => {
              resumeAbortedCount += 1;
              const err = new Error("Aborted");
              err.name = "AbortError";
              reject(err);
            });
          }
        });
      }
      if (url === "/api/cache-diag") {
        return {
          ok: true,
          status: 200,
          async json() {
            return {
              ok: true,
              transcriptFound: true,
              turnsWithUsage: 2,
              currentContextTokens: 42000,
              cacheTtlSec: 300,
              lastPlannerAt: new Date(Date.now() - 10000).toISOString(),
              serverNowMs: Date.now(),
              ttlSource: "profile"
            };
          }
        };
      }
      return { ok: true, status: 200, async json() { return { ok: true, sessions: [] }; } };
    }
  });
  await resumeVm.evalExpr("activeRefreshPromise");
  await flushMicrotasks();
  resumeVm.evalExpr("teardownDashboardLifecycle();");
  assert.equal(resumeVm.evalExpr("pollTimer"), null);
  assert.equal(resumeVm.evalExpr("kvTtlTimer"), null);
  assert.equal(resumeWorkers[0].terminated, true);
  resumeVm.fetchCalls.length = 0;
  resumeVm.dispatchDocEvent("resume");
  // Synchronous check BEFORE microtask flush proves ensureKvTtlTimerAlive() itself revived kvTtlTimer
  assert.notEqual(resumeVm.evalExpr("pollTimer"), null, "resume event must synchronously restart pollTimer");
  assert.notEqual(resumeVm.evalExpr("kvTtlTimer"), null, "resume event must synchronously restart kvTtlTimer when kvTtlState exists");
  assert.equal(resumeWorkers.length, 2, "resume event must recreate popout worker ticker");
  await resumeVm.evalExpr("autoRefreshPromise");
  await flushMicrotasks();
  assert.notEqual(resumeVm.evalExpr("kvTtlTimer"), null, "kvTtlTimer must remain active after warm /api/cache-diag flush");
  assert.ok(resumeVm.fetchCalls.some((c) => c.url === "/api/stats"), "resume event must trigger immediate refresh");
  // Resume also preempts a hung in-flight refresh immediately
  resumeHangNext = true;
  resumeVm.evalExpr("refreshData(false);");
  await flushMicrotasks(2);
  assert.equal(resumeVm.evalExpr("autoRefreshInFlight"), true);
  resumeHangNext = false;
  resumeVm.dispatchDocEvent("resume");
  await resumeVm.evalExpr("autoRefreshPromise");
  await flushMicrotasks();
  assert.equal(resumeAbortedCount, 1, "resume event must force-preempt hung in-flight fetch");
  assert.equal(resumeVm.evalExpr("autoRefreshInFlight"), false);

  // Window focus self-heals cleared pollTimer + kvTtlTimer + worker, preserves fresh (<1500ms) in-flight requests, and preempts stale (>=1500ms) ones
  resumeVm.evalExpr("teardownDashboardLifecycle();");
  assert.equal(resumeVm.evalExpr("pollTimer"), null);
  assert.equal(resumeVm.evalExpr("kvTtlTimer"), null);
  resumeVm.dispatchWinEvent("focus");
  assert.notEqual(resumeVm.evalExpr("pollTimer"), null, "focus wakeup must synchronously restart pollTimer");
  assert.notEqual(resumeVm.evalExpr("kvTtlTimer"), null, "focus wakeup must synchronously restart kvTtlTimer");
  assert.equal(resumeWorkers.length, 3, "focus wakeup must recreate popout worker ticker");
  await resumeVm.evalExpr("autoRefreshPromise");
  await flushMicrotasks();

  // Focus wakeup on fresh (<1500ms) in-flight refresh does NOT abort it; stale (>=1500ms) in-flight refresh IS aborted
  resumeHangNext = true;
  resumeVm.evalExpr("refreshData(false);");
  await flushMicrotasks(2);
  const abortsBeforeFreshFocus = resumeAbortedCount;
  resumeVm.dispatchWinEvent("focus");
  await flushMicrotasks(2);
  assert.equal(resumeAbortedCount, abortsBeforeFreshFocus, "focus wakeup must not abort a fresh (<1500ms) in-flight refresh");
  resumeHangNext = false;
  resumeVm.evalExpr("autoRefreshStartedMs = Date.now() - 2000;");
  resumeVm.dispatchWinEvent("focus");
  await resumeVm.evalExpr("autoRefreshPromise");
  await flushMicrotasks();
  assert.equal(resumeAbortedCount, abortsBeforeFreshFocus + 1, "focus wakeup must abort stale (>=1500ms) in-flight refresh");

  // Manual refreshData(true) self-heals cleared timers & worker, and passive refreshData(false) must NOT abort a fresh in-flight manual refresh
  resumeVm.evalExpr("teardownDashboardLifecycle();");
  assert.equal(resumeVm.evalExpr("pollTimer"), null);
  assert.equal(resumeVm.evalExpr("kvTtlTimer"), null);
  resumeHangNext = true;
  const manualPromise = resumeVm.evalExpr("refreshData(true);");
  assert.notEqual(resumeVm.evalExpr("pollTimer"), null, "manual refreshData(true) must self-heal pollTimer");
  assert.notEqual(resumeVm.evalExpr("kvTtlTimer"), null, "manual refreshData(true) must self-heal kvTtlTimer");
  assert.equal(resumeWorkers.length, 4, "manual refreshData(true) must self-heal popout worker");
  await flushMicrotasks(2);
  const abortsBeforePassive = resumeAbortedCount;
  const passiveDuringManual = resumeVm.evalExpr("refreshData(false);");
  assert.equal(passiveDuringManual, manualPromise, "passive poll during fresh manual refresh must wait on the in-flight manual promise instead of aborting it");
  await flushMicrotasks(2);
  assert.equal(resumeAbortedCount, abortsBeforePassive, "passive poll must not abort a fresh in-flight manual refresh");
  // Once manual refresh ages >= 6500ms (hung), passive poll preempts and recovers cleanly
  resumeHangNext = false;
  resumeVm.evalExpr("activeRefreshStartedMs = Date.now() - 7000;");
  await resumeVm.evalExpr("refreshData(false);");
  await flushMicrotasks();
  assert.equal(resumeAbortedCount, abortsBeforePassive + 1, "stale (>=6500ms) hung manual refresh must be preempted by passive poll");

  // 7. Consecutive refresh failures (>=2) in ?popout=1 — both /api/stats errors and partial /api/cache-diag timeouts — flag #refresh-btn.is-stale and clear on recovery
  let failStats = true;
  let hangCacheDiag = false;
  const staleVm = createPopoutDashboardVm({
    hasSidecar: false,
    locationSearch: "?popout=1",
    fetchImpl: async (url, opts) => {
      if (url === "/api/stats" && failStats) {
        throw new Error("ECONNREFUSED");
      }
      if (url === "/api/cache-diag" && hangCacheDiag) {
        return new Promise((_resolve, reject) => {
          opts?.signal?.addEventListener("abort", () => {
            const err = new Error("Aborted");
            err.name = "AbortError";
            reject(err);
          });
        });
      }
      return { ok: true, status: 200, async json() { return { ok: true, sessions: [] }; } };
    }
  });
  await staleVm.evalExpr("activeRefreshPromise");
  await flushMicrotasks();
  // 1st failure (startup) does not yet mark is-stale
  assert.equal(staleVm.getEl("refresh-btn").classList.contains("is-stale"), false);
  // 2nd consecutive failure marks is-stale with error tooltip
  await staleVm.evalExpr("refreshData(false)");
  await flushMicrotasks();
  assert.equal(staleVm.getEl("refresh-btn").classList.contains("is-stale"), true);
  assert.ok(staleVm.getEl("refresh-btn").title.includes("ECONNREFUSED"));
  // Recovery clears is-stale immediately
  failStats = false;
  await staleVm.evalExpr("refreshData(false)");
  await flushMicrotasks();
  assert.equal(staleVm.getEl("refresh-btn").classList.contains("is-stale"), false);

  // Partial hang (/api/stats OK while /api/cache-diag hangs across 2 timeouts) must also accumulate failures and light up is-stale
  hangCacheDiag = true;
  for (let round = 0; round < 2; round += 1) {
    staleVm.evalExpr("refreshData(false);");
    await flushMicrotasks(4);
    const tEntries = Array.from(staleVm.timeouts.entries()).filter(([, t]) => t.delayMs === 6500);
    assert.ok(tEntries.length > 0, `round ${round + 1}: expected 6500ms timeout guard`);
    const [tId, tEntry] = tEntries[tEntries.length - 1];
    staleVm.timeouts.delete(tId);
    tEntry.fn();
    await flushMicrotasks(4);
  }
  assert.equal(staleVm.getEl("refresh-btn").classList.contains("is-stale"), true, "two consecutive partial hangs must flag #refresh-btn.is-stale");
  hangCacheDiag = false;
  await staleVm.evalExpr("refreshData(false)");
  await flushMicrotasks();
  assert.equal(staleVm.getEl("refresh-btn").classList.contains("is-stale"), false, "full recovery after partial hang must clear #refresh-btn.is-stale");
});

test("v1.13.0-17: popoutBrowser config default, alias parsing, config.json loading & AGY_DART_POPOUT_BROWSER env override", () => {
  assert.equal(CONFIG_DEFAULTS.popoutBrowser, "auto");
  assert.equal(parsePopoutBrowser("auto"), "auto");
  assert.equal(parsePopoutBrowser("Firefox"), "firefox");
  assert.equal(parsePopoutBrowser("ff"), "firefox");
  assert.equal(parsePopoutBrowser("firefox-esr"), "firefox");
  assert.equal(parsePopoutBrowser("msedge"), "edge");
  assert.equal(parsePopoutBrowser("google-chrome"), "chrome");
  assert.equal(parsePopoutBrowser("brave-browser"), "brave");
  assert.equal(parsePopoutBrowser("chromium-browser"), "chromium");
  assert.equal(parsePopoutBrowser("system"), "default");
  assert.equal(parsePopoutBrowser("safari-invalid"), undefined);
  assert.equal(parsePopoutBrowser(""), undefined);

  const tmpRoot = fs.mkdtempSync(path.join(os.tmpdir(), "agy-dart-popout-cfg-"));
  const cfgPath = path.join(tmpRoot, "config.json");
  try {
    resetConfigCache();
    fs.writeFileSync(cfgPath, JSON.stringify({ popoutBrowser: "firefox" }), "utf8");
    const snapCfg = getConfigSnapshot({ fresh: true, configPath: cfgPath, env: {} });
    assert.equal(snapCfg.values.popoutBrowser, "firefox");
    assert.equal(snapCfg.sources.popoutBrowser, "config");

    const snapEnv = getConfigSnapshot({
      fresh: true,
      configPath: cfgPath,
      env: { AGY_DART_POPOUT_BROWSER: "msedge" }
    });
    assert.equal(snapEnv.values.popoutBrowser, "edge");
    assert.equal(snapEnv.sources.popoutBrowser, "env");

    // Invalid env value falls back cleanly to valid config.json value
    const snapBadEnv = getConfigSnapshot({
      fresh: true,
      configPath: cfgPath,
      env: { AGY_DART_POPOUT_BROWSER: "not-a-browser" }
    });
    assert.equal(snapBadEnv.values.popoutBrowser, "firefox");
    assert.equal(snapBadEnv.sources.popoutBrowser, "config");
  } finally {
    resetConfigCache();
    fs.rmSync(tmpRoot, { recursive: true, force: true });
  }
});

test("v1.13.0-18: Firefox cross-platform discovery, auto-fallback, manual preference priority & safe launch specs", () => {
  const winEdge = "C:\\Program Files (x86)\\Microsoft\\Edge\\Application\\msedge.exe";
  const winChrome = "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe";
  const winFirefox = "C:\\Program Files\\Mozilla Firefox\\firefox.exe";
  const winFirefoxDev = "C:\\Program Files\\Firefox Developer Edition\\firefox.exe";
  const macFirefox = "/Applications/Firefox.app/Contents/MacOS/firefox";
  const linuxFirefoxSnap = "/snap/bin/firefox";
  const linuxFlatpakFirefox = "/home/tester/.local/share/flatpak/exports/bin/org.mozilla.firefox";

  // 1. Cross-platform Firefox path detection
  assert.deepEqual(
    findFirefoxBrowser({ platform: "win32", env: { ProgramFiles: "C:\\Program Files" }, existsSync: (p) => p === winFirefoxDev }),
    { executable: winFirefoxDev, kind: "firefox", engine: "firefox" }
  );
  assert.deepEqual(
    findFirefoxBrowser({ platform: "darwin", env: { HOME: "/Users/tester" }, existsSync: (p) => p === macFirefox }),
    { executable: macFirefox, kind: "firefox", engine: "firefox" }
  );
  assert.deepEqual(
    findFirefoxBrowser({ platform: "linux", env: { HOME: "/home/tester" }, existsSync: (p) => p === linuxFirefoxSnap }),
    { executable: linuxFirefoxSnap, kind: "firefox", engine: "firefox" }
  );
  assert.deepEqual(
    findFirefoxBrowser({ platform: "linux", env: { HOME: "/home/tester" }, existsSync: (p) => p === linuxFlatpakFirefox }),
    { executable: linuxFlatpakFirefox, kind: "firefox", engine: "firefox" }
  );

  // 2. auto: Chromium preferred when both exist; automatically falls back to Firefox when no Chromium is installed
  const autoBoth = findPopoutBrowser({
    platform: "win32",
    env: { ProgramFiles: "C:\\Program Files", "ProgramFiles(x86)": "C:\\Program Files (x86)" },
    existsSync: (p) => p === winEdge || p === winFirefox
  });
  assert.equal(autoBoth?.kind, "edge");

  const autoFirefoxOnly = buildPopoutLaunchSpec("http://127.0.0.1:51234/?popout=1", {
    platform: "win32",
    env: { ProgramFiles: "C:\\Program Files", USERPROFILE: "C:\\Users\\TestUser" },
    existsSync: (p) => p === winFirefox
  });
  const expectedWinFfProfile = "C:\\Users\\TestUser\\.agy-dart\\popout-profile\\firefox";
  assert.deepEqual(autoFirefoxOnly, {
    cmd: winFirefox,
    args: [
      "--no-remote",
      "--profile",
      expectedWinFfProfile,
      "-width",
      String(DEFAULT_POPOUT_WIDTH),
      "-height",
      String(DEFAULT_POPOUT_HEIGHT),
      "--new-window",
      "http://127.0.0.1:51234/?popout=1"
    ],
    mode: "app",
    browser: "firefox",
    profileDir: expectedWinFfProfile
  });

  // 3. Explicit preferredBrowser='firefox' or AGY_DART_POPOUT_BROWSER='firefox' overrides installed Edge/Chrome
  const forcedFf = buildPopoutLaunchSpec("http://127.0.0.1:51234/?popout=1", {
    platform: "win32",
    preferredBrowser: "firefox",
    env: { ProgramFiles: "C:\\Program Files", "ProgramFiles(x86)": "C:\\Program Files (x86)", USERPROFILE: "C:\\Users\\TestUser" },
    existsSync: (p) => p === winEdge || p === winChrome || p === winFirefox
  });
  assert.equal(forcedFf?.browser, "firefox");
  assert.equal(forcedFf?.cmd, winFirefox);

  const envForcedFf = buildPopoutLaunchSpec("http://127.0.0.1:51234/?popout=1", {
    platform: "win32",
    env: {
      ProgramFiles: "C:\\Program Files",
      "ProgramFiles(x86)": "C:\\Program Files (x86)",
      USERPROFILE: "C:\\Users\\TestUser",
      AGY_DART_POPOUT_BROWSER: "firefox"
    },
    existsSync: (p) => p === winEdge || p === winFirefox
  });
  assert.equal(envForcedFf?.browser, "firefox");

  // 4. Preferred Firefox falls back to Chromium if Firefox is absent; preferred Chrome beats Edge when both exist
  const ffMissingFallback = findPopoutBrowser({
    platform: "win32",
    preferredBrowser: "firefox",
    env: { "ProgramFiles(x86)": "C:\\Program Files (x86)" },
    existsSync: (p) => p === winEdge
  });
  assert.equal(ffMissingFallback?.kind, "edge");

  const chromePreferred = findPopoutBrowser({
    platform: "win32",
    preferredBrowser: "chrome",
    env: { ProgramFiles: "C:\\Program Files", "ProgramFiles(x86)": "C:\\Program Files (x86)" },
    existsSync: (p) => p === winEdge || p === winChrome
  });
  assert.equal(chromePreferred?.kind, "chrome");

  // 5. preferredBrowser='default' skips both Chromium and Firefox and opens via OS default browser
  const forcedDefault = buildPopoutLaunchSpec("http://127.0.0.1:51234/?popout=1", {
    platform: "win32",
    preferredBrowser: "default",
    env: { ProgramFiles: "C:\\Program Files", "ProgramFiles(x86)": "C:\\Program Files (x86)" },
    existsSync: (p) => p === winEdge || p === winFirefox
  });
  assert.deepEqual(forcedDefault, {
    cmd: "explorer.exe",
    args: ["http://127.0.0.1:51234/?popout=1"],
    mode: "browser",
    browser: "default"
  });

  // 6. Firefox with profileDir=null or unsafe flag-like path strips BOTH --profile and --no-remote (prevents default-profile lock error)
  const ffNoProfile = buildPopoutLaunchSpec("http://127.0.0.1:51234/?popout=1", {
    platform: "win32",
    preferredBrowser: "firefox",
    profileDir: null,
    env: { ProgramFiles: "C:\\Program Files" },
    existsSync: (p) => p === winFirefox
  });
  assert.equal(ffNoProfile?.args.includes("--no-remote"), false);
  assert.equal(ffNoProfile?.args.includes("--profile"), false);
  assert.deepEqual(ffNoProfile?.args, ["-width", "320", "-height", "200", "--new-window", "http://127.0.0.1:51234/?popout=1"]);

  const ffBadProfile = buildPopoutLaunchSpec("http://127.0.0.1:51234/?popout=1", {
    platform: "linux",
    preferredBrowser: "firefox",
    profileDir: "--evil",
    env: { HOME: "/home/tester" },
    existsSync: (p) => p === "/usr/bin/firefox"
  });
  assert.equal(ffBadProfile?.args.includes("--no-remote"), false);
  assert.equal(ffBadProfile?.args.includes("--profile"), false);
});

test("v1.13.0-19: Firefox isolated profile (user.js + userChrome.css), lock wait/slot fallback, isolation on failure & test disk-write suppression", async () => {
  const tmpBase = fs.mkdtempSync(path.join(os.tmpdir(), "agy-dart-ff-prof-"));
  const winFirefox = "C:\\Program Files\\Mozilla Firefox\\firefox.exe";
  try {
    // 1. prepareFirefoxPopoutProfileDir writes user.js + chrome/userChrome.css idempotently while preserving user customizations
    const ffDir = path.join(tmpBase, "firefox");
    fs.mkdirSync(path.join(ffDir, "chrome"), { recursive: true });
    fs.writeFileSync(path.join(ffDir, "user.js"), 'user_pref("user.custom.keep", true);\n', "utf8");
    fs.writeFileSync(path.join(ffDir, "chrome", "userChrome.css"), "/* keep-user-css */\n#custom { opacity: 1; }\n", "utf8");

    const prep1 = prepareFirefoxPopoutProfileDir(ffDir);
    assert.equal(prep1.ok, true);
    assert.equal(prep1.wrotePrefs, true);
    assert.equal(prep1.wroteUserJs, true);
    assert.equal(prep1.wroteUserChrome, true);

    const userJs = fs.readFileSync(path.join(ffDir, "user.js"), "utf8");
    assert.ok(userJs.includes('user_pref("user.custom.keep", true);'), "existing user.js custom lines must be preserved");
    assert.ok(userJs.includes('user_pref("toolkit.legacyUserProfileCustomizations.stylesheets", true);'));
    assert.ok(userJs.includes('user_pref("browser.tabs.inTitlebar", 0);'), "must keep native titlebar for drag/close");
    assert.ok(userJs.includes('user_pref("dom.timeout.enable_budget_timer_throttling", false);'));
    assert.ok(userJs.includes('user_pref("browser.tabs.unloadOnLowMemory", false);'));
    assert.ok(userJs.includes('user_pref("sidebar.revamp", false);'));

    const userChrome = fs.readFileSync(path.join(ffDir, "chrome", "userChrome.css"), "utf8");
    assert.ok(userChrome.includes("/* keep-user-css */"), "existing userChrome.css custom rules must be preserved");
    assert.ok(userChrome.includes("#navigator-toolbox"));
    assert.ok(userChrome.includes("#TabsToolbar"));
    assert.ok(userChrome.includes("#nav-bar"));
    assert.ok(userChrome.includes("min-width: 280px !important;"));
    assert.ok(userChrome.includes(FIREFOX_PROFILE_MANAGED_START) && userChrome.includes(FIREFOX_PROFILE_MANAGED_END));
    assert.ok(FIREFOX_POPOUT_USER_JS.includes("toolkit.legacyUserProfileCustomizations.stylesheets"));
    assert.ok(FIREFOX_POPOUT_USER_CHROME_CSS.includes("#navigator-toolbox"));

    // Idempotent second call performs zero writes
    const prep2 = prepareFirefoxPopoutProfileDir(ffDir);
    assert.equal(prep2.ok, true);
    assert.equal(prep2.wrotePrefs, false);
    assert.equal(prep2.wroteUserJs, false);
    assert.equal(prep2.wroteUserChrome, false);

    // 2. isFirefoxProfileLocked handles Windows parent.lock and POSIX symlink locks
    assert.equal(
      isFirefoxProfileLocked("C:\\Users\\Test\\.agy-dart\\popout-profile\\firefox", {
        platform: "win32",
        fsMod: {
          existsSync: () => true,
          openSync: () => {
            const e = new Error("busy");
            e.code = "EBUSY";
            throw e;
          }
        }
      }),
      true
    );
    assert.equal(
      isFirefoxProfileLocked("C:\\Users\\Test\\.agy-dart\\popout-profile\\firefox", {
        platform: "win32",
        fsMod: { existsSync: () => true, openSync: () => 42, closeSync: () => {} }
      }),
      false
    );
    assert.equal(
      isFirefoxProfileLocked("/home/test/.agy-dart/popout-profile/firefox", {
        platform: "linux",
        fsMod: { readlinkSync: () => "127.0.1.1:+12345" },
        killFn: () => true
      }),
      true
    );
    assert.equal(
      isFirefoxProfileLocked("/home/test/.agy-dart/popout-profile/firefox", {
        platform: "linux",
        fsMod: { readlinkSync: () => "127.0.1.1:+99999" },
        killFn: () => {
          const e = new Error("gone");
          e.code = "ESRCH";
          throw e;
        }
      }),
      false
    );

    // 2b. macOS (darwin) checks .parentlock + ps args boundary match (never confuses firefox with firefox-2, skips ps when .parentlock absent)
    let macPsCalls = 0;
    assert.equal(
      isFirefoxProfileLocked("/Users/test/.agy-dart/popout-profile/firefox", {
        platform: "darwin",
        fsMod: {
          readlinkSync: () => { const e = new Error("enoent"); e.code = "ENOENT"; throw e; },
          existsSync: () => false
        },
        execFileSyncFn: () => { macPsCalls += 1; return ""; }
      }),
      false
    );
    assert.equal(macPsCalls, 0, "darwin must skip ps probe when .parentlock does not exist");

    const macPsOutputSlot1 = "/Applications/Firefox.app/Contents/MacOS/firefox --no-remote --profile /Users/test/.agy-dart/popout-profile/firefox -width 320 -height 182 --new-window http://127.0.0.1:51234/?popout=1\n";
    const macPsOutputSlot2Only = "/Applications/Firefox.app/Contents/MacOS/firefox --no-remote --profile /Users/test/.agy-dart/popout-profile/firefox-2 -width 320 -height 182 --new-window http://127.0.0.1:51234/?popout=1\n";
    assert.equal(
      isFirefoxProfileLocked("/Users/test/.agy-dart/popout-profile/firefox", {
        platform: "darwin",
        fsMod: {
          readlinkSync: () => { const e = new Error("enoent"); e.code = "ENOENT"; throw e; },
          existsSync: (p) => p === "/Users/test/.agy-dart/popout-profile/firefox/.parentlock"
        },
        execFileSyncFn: () => macPsOutputSlot1
      }),
      true
    );
    assert.equal(
      isFirefoxProfileLocked("/Users/test/.agy-dart/popout-profile/firefox", {
        platform: "darwin",
        fsMod: {
          readlinkSync: () => { const e = new Error("enoent"); e.code = "ENOENT"; throw e; },
          existsSync: (p) => p === "/Users/test/.agy-dart/popout-profile/firefox/.parentlock"
        },
        execFileSyncFn: () => macPsOutputSlot2Only
      }),
      false,
      "darwin ps match must respect path boundary so firefox-2 never falsely locks firefox"
    );
    assert.equal(
      isFirefoxProfileLocked("/Users/test/.agy-dart/popout-profile/firefox-2", {
        platform: "darwin",
        fsMod: {
          readlinkSync: () => { const e = new Error("enoent"); e.code = "ENOENT"; throw e; },
          existsSync: (p) => p === "/Users/test/.agy-dart/popout-profile/firefox-2/.parentlock"
        },
        execFileSyncFn: () => macPsOutputSlot2Only
      }),
      true
    );
    // macOS under node --test without custom execFileSyncFn returns false without spawning ps
    assert.equal(
      isFirefoxProfileLocked("/Users/test/.agy-dart/popout-profile/firefox", {
        platform: "darwin",
        fsMod: {
          readlinkSync: () => { const e = new Error("enoent"); e.code = "ENOENT"; throw e; },
          existsSync: () => true
        }
      }),
      false
    );

    // 3. A profile preparation failure must never start Firefox with the ordinary user profile.
    let capturedSpawn = null;
    const failOpenRes = await openPopoutCompanionWindow("http://127.0.0.1:54321/?popout=1", {
      platform: "win32",
      focusExisting: false,
      preferredBrowser: "firefox",
      env: { ProgramFiles: "C:\\Program Files", USERPROFILE: "C:\\Users\\TestUser" },
      existsSync: (p) => p === winFirefox,
      prepareProfileFn: () => ({ ok: false, error: "readonly" }),
      spawnFn: (cmd, args, opts) => {
        capturedSpawn = { cmd, args, opts };
        return { on() {}, unref() {} };
      },
      execFileFn: (_f, _a, opts, cb) => {
        const act = opts?.env?.AGY_DART_POPOUT_WIN_ACTION;
        cb(null, act === "configure" ? "CONFIG_OK_PINNED\r\n" : "NONE\r\n");
      }
    });
    assert.equal(failOpenRes.ok, false);
    assert.equal(failOpenRes.error, "firefox_profile_prepare_failed");
    assert.equal(capturedSpawn, null);

    // 4. After closing stale window (CLOSED:1), waits briefly for parent.lock to unlock and reuses primary firefox profile
    let lockChecks = 0;
    let sleepCount = 0;
    let reusedSpawnArgs = [];
    const preparedDirs = [];
    const waitUnlockRes = await openPopoutCompanionWindow("http://127.0.0.1:54321/?popout=1", {
      platform: "win32",
      focusExisting: false,
      preferredBrowser: "firefox",
      env: { ProgramFiles: "C:\\Program Files", USERPROFILE: "C:\\Users\\TestUser" },
      existsSync: (p) => p === winFirefox,
      isFirefoxProfileLockedFn: () => {
        lockChecks += 1;
        return lockChecks <= 2; // locked initially and on 1st poll, unlocked on 2nd poll
      },
      sleepFn: async () => {
        sleepCount += 1;
      },
      prepareProfileFn: (dir) => {
        preparedDirs.push(dir);
        return { ok: true, profileDir: dir, wrotePrefs: false };
      },
      spawnFn: (_cmd, args) => {
        reusedSpawnArgs = args;
        return { on() {}, unref() {} };
      },
      execFileFn: (_f, _a, opts, cb) => {
        const act = opts?.env?.AGY_DART_POPOUT_WIN_ACTION;
        if (act === "close") return cb(null, "CLOSED:1\r\n");
        if (act === "configure") return cb(null, "CONFIG_OK_PINNED\r\n");
        return cb(null, "NONE\r\n");
      }
    });
    assert.equal(waitUnlockRes.ok, true);
    assert.ok(sleepCount >= 1, "must wait briefly for Firefox parent.lock release after closing stale window");
    assert.ok(reusedSpawnArgs.includes("C:\\Users\\TestUser\\.agy-dart\\popout-profile\\firefox"));
    assert.deepEqual(preparedDirs, ["C:\\Users\\TestUser\\.agy-dart\\popout-profile\\firefox"]);

    // 5. When primary firefox profile stays locked (e.g. macOS/Linux existing window), switches to bounded firefox-2 slot;
    //    when BOTH slots are locked, stops without opening the ordinary profile
    let slot2Args = [];
    const slot2Prepared = [];
    const slot2Res = await openPopoutCompanionWindow("http://127.0.0.1:54321/?popout=1", {
      platform: "linux",
      focusExisting: false,
      preferredBrowser: "firefox",
      env: { HOME: "/home/tester" },
      existsSync: (p) => p === "/usr/bin/firefox",
      isFirefoxProfileLockedFn: (dir) => dir.endsWith("/firefox"),
      prepareProfileFn: (dir) => {
        slot2Prepared.push(dir);
        return { ok: true, profileDir: dir, wrotePrefs: true };
      },
      spawnFn: (_cmd, args) => {
        slot2Args = args;
        return { on() {}, unref() {} };
      }
    });
    assert.equal(slot2Res.ok, true);
    assert.ok(slot2Args.includes("--no-remote"));
    assert.ok(slot2Args.includes("/home/tester/.agy-dart/popout-profile/firefox-2"));
    assert.deepEqual(slot2Prepared, ["/home/tester/.agy-dart/popout-profile/firefox-2"]);

    let bothLockedArgs = [];
    const bothLockedRes = await openPopoutCompanionWindow("http://127.0.0.1:54321/?popout=1", {
      platform: "linux",
      focusExisting: false,
      preferredBrowser: "firefox",
      env: { HOME: "/home/tester" },
      existsSync: (p) => p === "/usr/bin/firefox",
      isFirefoxProfileLockedFn: () => true,
      spawnFn: (_cmd, args) => {
        bothLockedArgs = args;
        return { on() {}, unref() {} };
      }
    });
    assert.equal(bothLockedRes.ok, false);
    assert.equal(bothLockedRes.error, "firefox_profile_in_use");
    assert.deepEqual(bothLockedArgs, []);

    // 6. Under node --test, explicit Firefox profileDir without prepareProfileFn creates zero files on disk
    const untouchedFfDir = path.join(tmpBase, "should-not-create-ff");
    const noDiskRes = await openPopoutCompanionWindow("http://127.0.0.1:54321/?popout=1", {
      platform: "win32",
      focusExisting: false,
      preferredBrowser: "firefox",
      profileDir: untouchedFfDir,
      env: { ProgramFiles: "C:\\Program Files" },
      existsSync: (p) => p === winFirefox,
      spawnFn: () => ({ on() {}, unref() {} }),
      execFileFn: (_f, _a, opts, cb) => {
        const act = opts?.env?.AGY_DART_POPOUT_WIN_ACTION;
        cb(null, act === "configure" ? "CONFIG_OK_PINNED\r\n" : "NONE\r\n");
      }
    });
    assert.equal(noDiskRes.ok, true);
    assert.equal(fs.existsSync(untouchedFfDir), false, "isPopoutTestSuppressed must prevent Firefox profile disk writes");
  } finally {
    fs.rmSync(tmpBase, { recursive: true, force: true });
  }
});

test("v1.13.0-20: Win32 helper recognizes Firefox processes/titles, and server /api/popout & CLI parsePopoutCliArgs forward popoutBrowser", async () => {
  // 1. Static safety & Firefox matching invariants in WIN32_WINDOW_HELPER_PS
  assert.ok(WIN32_WINDOW_HELPER_PS.includes('proc == "firefox"'), "Win32 helper must allowlist firefox process");
  assert.ok(WIN32_WINDOW_HELPER_PS.includes("IsFirefoxExactTitle"), "Win32 helper must match Firefox companion title suffixes");
  assert.ok(WIN32_WINDOW_HELPER_PS.includes("\\u2014 Mozilla Firefox"));
  assert.ok(WIN32_WINDOW_HELPER_PS.includes(" - Mozilla Firefox"));
  assert.equal(/\$(?:matches)\b/i.test(WIN32_WINDOW_HELPER_PS), false);

  // On Windows, compile-check the C# type in WIN32_WINDOW_HELPER_PS and verify IsFirefoxExactTitle directly
  if (process.platform === "win32") {
    const csMatch = WIN32_WINDOW_HELPER_PS.match(/Add-Type -TypeDefinition @'\n([\s\S]*?)\n'@/);
    assert.ok(csMatch, "WIN32_WINDOW_HELPER_PS must contain Add-Type C# block");
    const probePs = [
      "Add-Type -TypeDefinition @'",
      csMatch[1],
      "'@",
      "$results = @(",
      "  [AgyDartPopoutWin32]::IsFirefoxExactTitle('agy-dart Companion', 'agy-dart Companion'),",
      "  [AgyDartPopoutWin32]::IsFirefoxExactTitle(\"agy-dart Companion $([char]0x2014) Mozilla Firefox\", 'agy-dart Companion'),",
      "  [AgyDartPopoutWin32]::IsFirefoxExactTitle('agy-dart Companion - Mozilla Firefox', 'agy-dart Companion'),",
      "  [AgyDartPopoutWin32]::IsFirefoxExactTitle(\"agy-dart Companion $([char]0x2014) Firefox Developer Edition\", 'agy-dart Companion'),",
      "  [AgyDartPopoutWin32]::IsFirefoxExactTitle(\"agy-dart Context Inspector $([char]0x2014) Mozilla Firefox\", 'agy-dart Companion'),",
      "  [AgyDartPopoutWin32]::IsFirefoxExactTitle(\"GitHub $([char]0x2014) Mozilla Firefox\", 'agy-dart Companion')",
      ")",
      "Write-Output ($results -join ',')",
      "$url = 'http://127.0.0.1:4321/?popout=1'",
      "$profile = 'C:\\Users\\Test User\\profile'",
      "$ff = 'firefox.exe --no-remote --profile \"' + $profile + '\" --new-window ' + $url",
      "$chrome = 'msedge.exe --app=' + $url + ' \"--user-data-dir=' + $profile + '\"'",
      "$owned = @(",
      "  [AgyDartPopoutWin32]::IsOwnedBrowserCommandLine($ff, $true, @($profile)),",
      "  [AgyDartPopoutWin32]::IsOwnedBrowserCommandLine($chrome, $false, @($profile)),",
      "  [AgyDartPopoutWin32]::IsOwnedBrowserCommandLine('firefox.exe', $true, @($profile)),",
      "  [AgyDartPopoutWin32]::IsOwnedBrowserCommandLine($ff, $true, @($profile + '-2')),",
      "  [AgyDartPopoutWin32]::IsOwnedBrowserCommandLine($ff.Replace('--no-remote', ''), $true, @($profile)),",
      "  [AgyDartPopoutWin32]::IsOwnedBrowserCommandLine($chrome.Replace('--app=', '--new-window '), $false, @($profile))",
      ")",
      "Write-Output ($owned -join ',')"
    ].join("\n");
    const out = execFileSync(
      "powershell.exe",
      ["-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden", "-Command", probePs],
      { encoding: "utf8", timeout: 15000, windowsHide: true }
    ).trim();
    assert.deepEqual(out.split(/\r?\n/), ["True,True,True,True,False,False", "True,True,False,False,False,False"]);
  }

  // 2. handlePopoutMutation forwards popoutBrowser from config.json, AGY_DART_POPOUT_BROWSER env, or explicit popoutOptions
  const tmpRoot = fs.mkdtempSync(path.join(os.tmpdir(), "agy-dart-popout-srv-"));
  const cfgPath = path.join(tmpRoot, "config.json");
  try {
    resetConfigCache();
    fs.writeFileSync(cfgPath, JSON.stringify({ popoutBrowser: "firefox" }), "utf8");

    const seenBrowsers = [];
    const seenEnvs = [];
    const commonOpts = {
      platform: "win32",
      resolveUrl: async () => ({ ok: true, url: "http://127.0.0.1:43210/?popout=1", reused: false }),
      openWindowFn: async (url, opts) => {
        seenBrowsers.push(opts.preferredBrowser);
        seenEnvs.push(opts.env);
        return { ok: true, launched: true, focusedExisting: false, url, alwaysOnTop: true, mode: "app", browser: opts.preferredBrowser || "edge" };
      }
    };

    const resFromCfg = await handlePopoutMutation(
      { action: "open" },
      { ...commonOpts, env: { AGY_DART_CONFIG_PATH: cfgPath } }
    );
    assert.equal(resFromCfg.ok, true);

    const resFromEnv = await handlePopoutMutation(
      { action: "open" },
      { ...commonOpts, env: { AGY_DART_CONFIG_PATH: cfgPath, AGY_DART_POPOUT_BROWSER: "chrome" } }
    );
    assert.equal(resFromEnv.ok, true);

    const resExplicit = await handlePopoutMutation(
      { action: "open" },
      { ...commonOpts, env: { AGY_DART_CONFIG_PATH: cfgPath }, preferredBrowser: "default" }
    );
    assert.equal(resExplicit.ok, true);
    assert.deepEqual(seenBrowsers, ["firefox", "chrome", "default"]);
    assert.equal(seenEnvs[1]?.AGY_DART_POPOUT_BROWSER, "chrome", "handlePopoutMutation must forward custom env to openWindowFn");

    // 3. parsePopoutCliArgs handles --firefox, --browser <name>, --browser=<name>, incomplete --browser before --firefox, and config/env fallback
    assert.deepEqual(parsePopoutCliArgs(["--popout", "--firefox"], { AGY_DART_CONFIG_PATH: cfgPath }), {
      wantsPopout: true,
      wantsPin: true,
      preferredBrowser: "firefox"
    });
    assert.deepEqual(parsePopoutCliArgs(["--popout", "--browser", "--firefox"], { AGY_DART_CONFIG_PATH: cfgPath }), {
      wantsPopout: true,
      wantsPin: true,
      preferredBrowser: "firefox"
    });
    assert.deepEqual(parsePopoutCliArgs(["--popout", "--no-pin", "--browser", "chrome"], { AGY_DART_CONFIG_PATH: cfgPath }), {
      wantsPopout: true,
      wantsPin: false,
      preferredBrowser: "chrome"
    });
    assert.deepEqual(parsePopoutCliArgs(["--popout", "--browser=ff"], { AGY_DART_CONFIG_PATH: cfgPath }), {
      wantsPopout: true,
      wantsPin: true,
      preferredBrowser: "firefox"
    });
    assert.deepEqual(parsePopoutCliArgs(["--popout"], { AGY_DART_CONFIG_PATH: cfgPath }), {
      wantsPopout: true,
      wantsPin: true,
      preferredBrowser: "firefox"
    });
  } finally {
    resetConfigCache();
    fs.rmSync(tmpRoot, { recursive: true, force: true });
  }
});

test("v1.13.3-21: Windows App Paths registry lookup and popoutBrowserPath detect non-C: browsers safely", async () => {
  const dFirefox = "D:\\Programs\\Mozilla Firefox\\firefox.exe";
  const eChrome = "E:\\Apps\\Chrome\\chrome.exe";
  const fPortableFirefox = "F:\\Portable\\FirefoxPortable\\firefox.exe";

  // 1. lookupWindowsAppPath resolves non-C: firefox.exe from HKLM App Paths registry
  const fakeReg = (_cmd, args) => {
    const key = args?.[1] || "";
    if (key.includes("HKLM\\") && key.endsWith("\\firefox.exe")) {
      return `\r\n${key}\r\n    (Default)    REG_SZ    "${dFirefox}"\r\n`;
    }
    if (key.includes("HKCU\\") && key.endsWith("\\chrome.exe")) {
      return `\r\n${key}\r\n    (Default)    REG_SZ    ${eChrome}\r\n`;
    }
    throw new Error("not found");
  };
  assert.equal(
    lookupWindowsAppPath("firefox.exe", {
      existsSync: (p) => p === dFirefox,
      execFileSyncFn: fakeReg
    }),
    dFirefox
  );
  assert.equal(
    lookupWindowsAppPath("..\\bad.exe", {
      existsSync: () => true,
      execFileSyncFn: fakeReg
    }),
    ""
  );

  // 2. findFirefoxBrowser & findPopoutBrowser detect non-C: installs via App Paths when default C: paths are absent
  const ffFromReg = findFirefoxBrowser({
    platform: "win32",
    env: { ProgramFiles: "C:\\Program Files" },
    existsSync: (p) => p === dFirefox,
    execFileSyncFn: fakeReg
  });
  assert.deepEqual(ffFromReg, { executable: dFirefox, kind: "firefox", engine: "firefox" });

  const autoFromReg = findPopoutBrowser({
    platform: "win32",
    env: { ProgramFiles: "C:\\Program Files" },
    existsSync: (p) => p === dFirefox,
    execFileSyncFn: fakeReg
  });
  assert.deepEqual(autoFromReg, { executable: dFirefox, kind: "firefox", engine: "firefox" });

  const chromeFromReg = findPopoutBrowser({
    preferredBrowser: "chrome",
    platform: "win32",
    env: { ProgramFiles: "C:\\Program Files" },
    existsSync: (p) => p === eChrome,
    execFileSyncFn: fakeReg
  });
  assert.deepEqual(chromeFromReg, { executable: eChrome, kind: "chrome", engine: "chromium" });

  // 3. parsePopoutBrowserPath & resolveCustomPopoutBrowserPath handle portable/custom paths and reject unsafe input
  assert.equal(parsePopoutBrowserPath(`"${fPortableFirefox}"`), fPortableFirefox);
  assert.equal(parsePopoutBrowserPath("D:\\bad\npath.exe"), undefined);
  assert.equal(resolveCustomPopoutBrowserPath("relative\\firefox.exe", { platform: "win32", existsSync: () => true }), null);
  assert.deepEqual(
    resolveCustomPopoutBrowserPath(fPortableFirefox, { platform: "win32", existsSync: (p) => p === fPortableFirefox }),
    { executable: fPortableFirefox, kind: "firefox", engine: "firefox" }
  );

  const customFromEnv = findPopoutBrowser({
    platform: "win32",
    env: { AGY_DART_POPOUT_BROWSER_PATH: fPortableFirefox },
    existsSync: (p) => p === fPortableFirefox,
    execFileSyncFn: fakeReg
  });
  assert.deepEqual(customFromEnv, { executable: fPortableFirefox, kind: "firefox", engine: "firefox" });

  // 4. config.json popoutBrowserPath & AGY_DART_POPOUT_BROWSER_PATH env are loaded and forwarded by handlePopoutMutation
  const tmpRoot = fs.mkdtempSync(path.join(os.tmpdir(), "agy-dart-popout-path-"));
  const cfgPath = path.join(tmpRoot, "config.json");
  try {
    assert.equal(CONFIG_DEFAULTS.popoutBrowserPath, "");
    fs.writeFileSync(cfgPath, JSON.stringify({ popoutBrowserPath: fPortableFirefox }), "utf8");
    resetConfigCache();
    const snapCfg = getConfigSnapshot({ env: { AGY_DART_CONFIG_PATH: cfgPath }, fresh: true });
    assert.equal(snapCfg.values.popoutBrowserPath, fPortableFirefox);
    assert.equal(snapCfg.sources.popoutBrowserPath, "config");

    const seenPaths = [];
    const res = await handlePopoutMutation(
      { action: "open" },
      {
        resolveUrl: async () => ({ ok: true, url: "http://127.0.0.1:47311/popout", reused: true }),
        openWindowFn: async (url, opts) => {
          seenPaths.push(opts.preferredBrowserPath);
          return { ok: true, launched: true, url, mode: "app", browser: "firefox", alwaysOnTopSupported: true, alwaysOnTop: true };
        },
        env: { AGY_DART_CONFIG_PATH: cfgPath },
        platform: "win32"
      }
    );
    assert.equal(res.ok, true);
    assert.deepEqual(seenPaths, [fPortableFirefox]);
  } finally {
    resetConfigCache();
    fs.rmSync(tmpRoot, { recursive: true, force: true });
  }
});

test("v1.15.2: Popout companion TTL overlap guard — compact ZH/EN TTL & warm copy, tooltip preservation, single-line hero/spinner CSS & non-popout isolation", async () => {
  const popoutVm = createPopoutDashboardVm({
    hasSidecar: false,
    locationSearch: "?popout=1"
  });
  await flushMicrotasks();
  assert.equal(popoutVm.docElAttrs["data-popout"], "1");

  // Configure active followed conversation with manual warm capability
  popoutVm.evalExpr(`
    inferredFallbackConvId = 'conv-popout-ttl';
    cachedWatchdog = {
      enabled: true,
      sessions: [{ conversationId: 'conv-popout-ttl', phase: 'IDLE', subphase: 'stopped', isSubagent: false }],
      lastHostFocused: { conversationId: 'conv-popout-ttl', ts: Date.now(), title: 'Overlap Repro' },
      ttlKeepalive: {
        conversationId: 'conv-popout-ttl',
        hasLease: true,
        leasePhase: 'IDLE',
        leaseSubphase: 'stopped',
        canSendKeepalive: true,
        effectiveMinRemainSec: 30,
        narrowMarginSkipped: false
      }
    };
    cachedKv = {
      ok: true,
      conversationId: 'conv-popout-ttl',
      transcriptFound: true,
      turnsWithUsage: 4,
      currentContextTokens: 313000,
      windowTokens: 512000,
      watermark: 'warn',
      warnTokens: 250000,
      criticalTokens: 400000,
      cacheTtlSec: 300,
      ttlSource: 'empirical'
    };
  `);

  // 1. Expired state in ZH (exact user screenshot scenario: 12h 29m idle) -> compact non-redundant text + full hover tooltips
  const expiredIdleMs = (12 * 3600 + 29 * 60 + 5) * 1000;
  popoutVm.evalExpr(`
    setLanguage('zh', false);
    cachedKv.lastPlannerAt = new Date(Date.now() - ${expiredIdleMs}).toISOString();
    cachedKv.serverNowMs = Date.now();
    renderKvCacheCard(cachedKv);
  `);
  assert.equal(popoutVm.getEl("kv-ttl-bar-label").textContent, "缓存 TTL");
  assert.equal(popoutVm.getEl("kv-ttl-bar-text").textContent, "已过期（空闲 12h 29m）");
  assert.ok(
    popoutVm.getEl("kv-ttl-bar-text").title.includes("0s / 5m 0s · 预计已过期（空闲 12h 29m）"),
    `full expired tier/detail string must remain available in hover tooltip, got: ${popoutVm.getEl("kv-ttl-bar-text").title}`
  );
  assert.equal(popoutVm.getEl("kv-warm-now-btn").textContent, "窗口已过");
  assert.ok(popoutVm.getEl("kv-warm-now-btn").title.includes("预计缓存窗口已过"));
  assert.equal(popoutVm.getEl("kv-watermark-badge").innerText, "偏高");

  // Critical watermark in popout mode uses compact label while preserving threshold tooltip
  popoutVm.evalExpr(`
    cachedKv.watermark = 'critical';
    renderKvCacheCard(cachedKv);
  `);
  assert.equal(popoutVm.getEl("kv-watermark-badge").innerText, "告急");
  assert.ok(popoutVm.getEl("kv-watermark-badge").title.includes("400k"));

  // 2. Tight/expiring + auto-skip & short-cliff badges in ZH and EN
  popoutVm.evalExpr(`
    cachedWatchdog.ttlKeepalive.narrowMarginSkipped = true;
    kvTtlState = {
      lastPlannerMs: Date.now() - 287600,
      cacheTtlSec: 300,
      clockOffsetMs: 0,
      ttlSource: 'empirical',
      currentContextTokens: 313000,
      coldCompactTokens: 150000
    };
    renderLocalTtlCountdown();
  `);
  assert.equal(popoutVm.getEl("kv-ttl-bar-text").textContent, "剩 12s · 即将过期");
  assert.ok(popoutVm.getEl("kv-ttl-bar-text").title.includes("预计 12s / 5m 0s · 即将过期"));
  assert.equal(popoutVm.getEl("kv-ttl-auto-skip-badge").textContent, "已跳过");
  assert.equal(popoutVm.getEl("kv-warm-now-btn").textContent, "冷读风险·续温");

  popoutVm.evalExpr(`
    cachedWatchdog.ttlKeepalive.shortCliffSkip = { count: 2, minGapSec: 18 };
    renderLocalTtlCountdown();
  `);
  assert.equal(popoutVm.getEl("kv-ttl-auto-skip-badge").textContent, "暂停保活");
  assert.ok(popoutVm.getEl("kv-ttl-auto-skip-badge").title.includes("18s"));

  // Switch to EN -> compact EN strings update immediately
  popoutVm.evalExpr(`
    cachedKv = null;
    setLanguage('en', false);
  `);
  assert.equal(popoutVm.getEl("kv-ttl-bar-label").textContent, "Cache TTL");
  assert.equal(popoutVm.getEl("kv-ttl-bar-text").textContent, "12s · Expiring");
  assert.equal(popoutVm.getEl("kv-ttl-auto-skip-badge").textContent, "Auto paused");
  assert.equal(popoutVm.getEl("kv-warm-now-btn").textContent, "Risk · Warm 1×");

  popoutVm.evalExpr(`
    renderKvCacheCard({
      ok: true,
      conversationId: 'conv-popout-ttl',
      transcriptFound: true,
      turnsWithUsage: 4,
      currentContextTokens: 420000,
      windowTokens: 512000,
      watermark: 'critical',
      warnTokens: 250000,
      criticalTokens: 400000,
      cacheTtlSec: 300,
      lastPlannerAt: new Date(Date.now() - 60000).toISOString(),
      serverNowMs: Date.now()
    });
  `);
  assert.equal(popoutVm.getEl("kv-watermark-badge").innerText, "CRIT");

  // Warm & active states in popout mode
  popoutVm.evalExpr(`
    delete cachedWatchdog.ttlKeepalive.shortCliffSkip;
    cachedWatchdog.ttlKeepalive.narrowMarginSkipped = false;
    kvTtlState.lastPlannerMs = Date.now() - 59600;
    renderLocalTtlCountdown();
  `);
  assert.equal(popoutVm.getEl("kv-ttl-bar-text").textContent, "4m 0s / 5m 0s left");
  assert.ok(popoutVm.getEl("kv-ttl-bar-text").title.includes("Est. 4m 0s / 5m 0s"));

  popoutVm.evalExpr(`
    cachedWatchdog.sessions[0].phase = 'RUNNING';
    renderLocalTtlCountdown();
  `);
  assert.equal(popoutVm.getEl("kv-ttl-bar-text").textContent, "Active · refreshes");
  assert.equal(popoutVm.getEl("kv-ttl-bar-text").title, "Turn active · refreshes on completion");

  // 3. Regular non-popout sidecar mode keeps full verbose labels unchanged
  const fullSidecarVm = createPopoutDashboardVm({
    hasSidecar: true,
    nativeConvId: "conv-sidecar-full",
    locationSearch: ""
  });
  await flushMicrotasks();
  fullSidecarVm.evalExpr(`
    setLanguage('zh', false);
    cachedWatchdog = {
      enabled: true,
      sessions: [{ conversationId: 'conv-sidecar-full', phase: 'IDLE', subphase: 'stopped', isSubagent: false }],
      ttlKeepalive: {
        conversationId: 'conv-sidecar-full',
        hasLease: true,
        leasePhase: 'IDLE',
        leaseSubphase: 'stopped',
        canSendKeepalive: true,
        effectiveMinRemainSec: 30
      }
    };
    kvTtlState = {
      lastPlannerMs: Date.now() - ${expiredIdleMs},
      cacheTtlSec: 300,
      clockOffsetMs: 0,
      ttlSource: 'empirical',
      currentContextTokens: 313000,
      coldCompactTokens: 150000
    };
    renderLocalTtlCountdown();
  `);
  assert.equal(fullSidecarVm.getEl("kv-ttl-bar-label").textContent, "提示词缓存 TTL（实证校准）");
  assert.equal(fullSidecarVm.getEl("kv-ttl-bar-text").textContent, "0s / 5m 0s · 预计已过期（空闲 12h 29m）");
  assert.equal(fullSidecarVm.getEl("kv-warm-now-btn").textContent, "预计缓存窗口已过");

  // 4. CSS hard guards against Flexbox left-overflow overlap, Firefox number spinners & non-compliant fonts
  const cssSrc = fs.readFileSync(path.join(REPO_ROOT, "sidecars/dashboard/ui/styles.css"), "utf8");
  const popoutSlice = cssSrc.slice(cssSrc.indexOf("/* Companion Popout Slim Mode"));
  assert.match(popoutSlice, /\[data-popout="1"\]\s*\.ttl-head-right\s*\{[^}]*min-width:\s*0;[^}]*overflow:\s*hidden;/s);
  assert.match(popoutSlice, /\[data-popout="1"\]\s*#kv-ttl-bar-text\s*\{[^}]*min-width:\s*0;[^}]*overflow:\s*hidden;[^}]*text-overflow:\s*ellipsis;/s);
  assert.match(popoutSlice, /\[data-popout="1"\]\s*\.ttl-text-danger[\s\S]*?font-family:\s*'Source Han Sans CN',\s*sans-serif;/);
  assert.match(popoutSlice, /\[data-popout="1"\]\s*\.keepalive-max-input\s*\{[^}]*-moz-appearance:\s*textfield;/s);
  assert.match(popoutSlice, /\[data-popout="1"\]\s*\.ctx-hero-top\s*\{[^}]*flex-wrap:\s*nowrap;/s);

  popoutVm.evalExpr("teardownDashboardLifecycle();");
  fullSidecarVm.evalExpr("teardownDashboardLifecycle();");
});

test("v1.16.2: Popout companion Win11 DWM titlebar tinting, /api/popout setTheme validation, favicon route & live VM sync", async () => {
  // 1. Chrome color table & Win32 helper DWM wiring (16 combos: macaron/sakura/unit00/kairos/pandora/echo3/candy/classic x light/mocha)
  assert.deepEqual(Object.keys(POPOUT_CHROME_THEMES).sort(), [
    "candy:light",
    "candy:mocha",
    "classic:light",
    "classic:mocha",
    "echo3:light",
    "echo3:mocha",
    "kairos:light",
    "kairos:mocha",
    "macaron:light",
    "macaron:mocha",
    "pandora:light",
    "pandora:mocha",
    "sakura:light",
    "sakura:mocha",
    "unit00:light",
    "unit00:mocha"
  ]);
  assert.deepEqual(resolvePopoutChromeColors({ theme: "light", palette: "macaron" }), {
    dark: false,
    captionColor: "#F4F4F0",
    textColor: "#7A7A72",
    borderColor: "#DCDCD6"
  });
  assert.deepEqual(resolvePopoutChromeColors({ theme: "light", palette: "sakura" }), {
    dark: false,
    captionColor: "#FFF5F8",
    textColor: "#85455A",
    borderColor: "#FFC2D1"
  });
  assert.deepEqual(resolvePopoutChromeColors({ theme: "mocha", palette: "sakura" }), {
    dark: true,
    captionColor: "#1A0E14",
    textColor: "#C48EA2",
    borderColor: "#5C2E42"
  });
  assert.deepEqual(resolvePopoutChromeColors({ theme: "light", palette: "unit00" }), {
    dark: false,
    captionColor: "#F8FCFF",
    textColor: "#3C6888",
    borderColor: "#BAD9EE"
  });
  assert.deepEqual(resolvePopoutChromeColors({ theme: "mocha", palette: "unit00" }), {
    dark: true,
    captionColor: "#0A141E",
    textColor: "#82B0D2",
    borderColor: "#264866"
  });
  assert.deepEqual(resolvePopoutChromeColors({ theme: "light", palette: "kairos" }), {
    dark: false,
    captionColor: "#E9EDF3",
    textColor: "#475569",
    borderColor: "#12161E"
  });
  assert.deepEqual(resolvePopoutChromeColors({ theme: "mocha", palette: "kairos" }), {
    dark: true,
    captionColor: "#0E1117",
    textColor: "#8D9DB5",
    borderColor: "#3B4C69"
  });
  assert.deepEqual(resolvePopoutChromeColors({ theme: "light", palette: "pandora" }), {
    dark: false,
    captionColor: "#EDE1C5",
    textColor: "#594B3B",
    borderColor: "#141414"
  });
  assert.deepEqual(resolvePopoutChromeColors({ theme: "mocha", palette: "pandora" }), {
    dark: true,
    captionColor: "#14171D",
    textColor: "#94A6B5",
    borderColor: "#3B4C66"
  });
  assert.deepEqual(resolvePopoutChromeColors({ theme: "light", palette: "echo3" }), {
    dark: false,
    captionColor: "#E4EEF6",
    textColor: "#47607E",
    borderColor: "#101929"
  });
  assert.deepEqual(resolvePopoutChromeColors({ theme: "mocha", palette: "echo3" }), {
    dark: true,
    captionColor: "#0A0B1E",
    textColor: "#8CA9C4",
    borderColor: "#36716B"
  });
  assert.deepEqual(resolvePopoutChromeColors({ theme: "light", palette: "candy" }), {
    dark: false,
    captionColor: "#F4F4F0",
    textColor: "#545760",
    borderColor: "#141414"
  });
  assert.deepEqual(resolvePopoutChromeColors({ theme: "mocha", palette: "candy" }), {
    dark: true,
    captionColor: "#111520",
    textColor: "#9BA8C7",
    borderColor: "#384361"
  });
  assert.deepEqual(resolvePopoutChromeColors({ theme: "mocha", palette: "classic" }), {
    dark: true,
    captionColor: "#09090F",
    textColor: "#6C7086",
    borderColor: "#1E1E2E"
  });
  assert.equal(hexToChromiumArgbInt32("#F4F4F0"), -723728);
  assert.equal(hexToChromiumArgbInt32("#0F1116"), -15789802);
  assert.equal(hexToChromiumArgbInt32("#FFF5F8"), -2568);
  assert.equal(hexToChromiumArgbInt32("#1A0E14"), -15069676);
  assert.equal(hexToChromiumArgbInt32("invalid"), null);

  // 1b. preparePopoutProfileDir seeds Chromium autogenerated theme + color_scheme2 cleanly and idempotently
  const themeProfBase = fs.mkdtempSync(path.join(os.tmpdir(), "agy-dart-chrome-theme-"));
  try {
    const lightPrep = preparePopoutProfileDir(themeProfBase, { theme: "light", palette: "macaron" });
    assert.equal(lightPrep.ok, true);
    assert.equal(lightPrep.wrotePrefs, true);
    const lightPrefs = JSON.parse(fs.readFileSync(path.join(themeProfBase, "Default", "Preferences"), "utf8"));
    assert.equal(lightPrefs.extensions.theme.id, "autogenerated_theme_id");
    assert.equal(lightPrefs.autogenerated.theme.color, hexToChromiumArgbInt32("#F4F4F0"));
    assert.equal(lightPrefs.browser.theme.color_scheme2, 1);

    // Switching to Mocha updates autogenerated color + color_scheme2, and repeat is idempotent
    const mochaPrep = preparePopoutProfileDir(themeProfBase, { theme: "mocha", palette: "macaron" });
    assert.equal(mochaPrep.ok, true);
    assert.equal(mochaPrep.wrotePrefs, true);
    const mochaPrefs = JSON.parse(fs.readFileSync(path.join(themeProfBase, "Default", "Preferences"), "utf8"));
    assert.equal(mochaPrefs.autogenerated.theme.color, hexToChromiumArgbInt32("#0F1116"));
    assert.equal(mochaPrefs.browser.theme.color_scheme2, 2);

    const mochaRepeat = preparePopoutProfileDir(themeProfBase, { theme: "mocha", palette: "macaron" });
    assert.equal(mochaRepeat.ok, true);
    assert.equal(mochaRepeat.wrotePrefs, false);

    // Sakura Light & Dark update autogenerated color + color_scheme2 cleanly
    const sakuraLightPrep = preparePopoutProfileDir(themeProfBase, { theme: "light", palette: "sakura" });
    assert.equal(sakuraLightPrep.ok, true);
    assert.equal(sakuraLightPrep.wrotePrefs, true);
    const sakuraLightPrefs = JSON.parse(fs.readFileSync(path.join(themeProfBase, "Default", "Preferences"), "utf8"));
    assert.equal(sakuraLightPrefs.autogenerated.theme.color, hexToChromiumArgbInt32("#FFF5F8"));
    assert.equal(sakuraLightPrefs.browser.theme.color_scheme2, 1);

    const sakuraDarkPrep = preparePopoutProfileDir(themeProfBase, { theme: "mocha", palette: "sakura" });
    assert.equal(sakuraDarkPrep.ok, true);
    assert.equal(sakuraDarkPrep.wrotePrefs, true);
    const sakuraDarkPrefs = JSON.parse(fs.readFileSync(path.join(themeProfBase, "Default", "Preferences"), "utf8"));
    assert.equal(sakuraDarkPrefs.autogenerated.theme.color, hexToChromiumArgbInt32("#1A0E14"));
    assert.equal(sakuraDarkPrefs.browser.theme.color_scheme2, 2);
  } finally {
    fs.rmSync(themeProfBase, { recursive: true, force: true });
  }
  assert.ok(WIN32_WINDOW_HELPER_PS.includes("dwmapi.dll"), "Win32 helper must import dwmapi.dll");
  assert.ok(WIN32_WINDOW_HELPER_PS.includes("DwmSetWindowAttribute"), "Win32 helper must call DwmSetWindowAttribute");
  assert.ok(WIN32_WINDOW_HELPER_PS.includes("ApplyDwmTheme"), "Win32 helper must define ApplyDwmTheme");
  assert.ok(WIN32_WINDOW_HELPER_PS.includes("$action -eq 'theme'"), "Win32 helper must handle theme action");

  // 2. setPopoutWindowTheme forwards DWM env vars on win32 and degrades cleanly on Win10 / non-win32
  const execCalls = [];
  const win11Res = await setPopoutWindowTheme(
    { theme: "mocha", palette: "macaron" },
    {
      platform: "win32",
      execFileFn: (file, args, opts, cb) => {
        execCalls.push({ file, args, env: opts.env });
        cb(null, "THEME_OK\n");
      }
    }
  );
  assert.equal(win11Res.ok, true);
  assert.equal(win11Res.supported, true);
  assert.equal(win11Res.applied, true);
  assert.equal(execCalls.length, 1);
  assert.equal(execCalls[0].env.AGY_DART_POPOUT_WIN_ACTION, "theme");
  assert.equal(execCalls[0].env.AGY_DART_POPOUT_DARK, "1");
  assert.equal(execCalls[0].env.AGY_DART_POPOUT_CAPTION_COLOR, "#0F1116");
  assert.equal(execCalls[0].env.AGY_DART_POPOUT_TEXT_COLOR, "#7A8094");
  assert.equal(execCalls[0].env.AGY_DART_POPOUT_BORDER_COLOR, "#242834");

  const sakuraWin11Res = await setPopoutWindowTheme(
    { theme: "light", palette: "sakura" },
    {
      platform: "win32",
      execFileFn: (file, args, opts, cb) => {
        execCalls.push({ file, args, env: opts.env });
        cb(null, "THEME_OK\n");
      }
    }
  );
  assert.equal(sakuraWin11Res.ok, true);
  assert.equal(sakuraWin11Res.applied, true);
  assert.equal(execCalls[1].env.AGY_DART_POPOUT_DARK, "0");
  assert.equal(execCalls[1].env.AGY_DART_POPOUT_CAPTION_COLOR, "#FFF5F8");
  assert.equal(execCalls[1].env.AGY_DART_POPOUT_TEXT_COLOR, "#85455A");
  assert.equal(execCalls[1].env.AGY_DART_POPOUT_BORDER_COLOR, "#FFC2D1");

  const win10Res = await setPopoutWindowTheme(
    { theme: "light", palette: "classic" },
    {
      platform: "win32",
      execFileFn: (_f, _a, _o, cb) => cb(null, "THEME_UNSUPPORTED\n")
    }
  );
  assert.equal(win10Res.ok, true);
  assert.equal(win10Res.applied, false);
  assert.equal(win10Res.supported, false);

  const macRes = await setPopoutWindowTheme({ theme: "mocha", palette: "macaron" }, { platform: "darwin" });
  assert.equal(macRes.ok, false);
  assert.equal(macRes.supported, false);
  assert.equal(macRes.error, "window_theme_unsupported_platform");

  // 3. openPopoutCompanionWindow forwards theme/palette to Win32 configure
  const openExecEnvs = [];
  const openRes = await openPopoutCompanionWindow("http://127.0.0.1:45678/?popout=1", {
    platform: "win32",
    focusExisting: false,
    closeExistingBeforeLaunch: false,
    theme: "mocha",
    palette: "macaron",
    existsSync: (p) => String(p).toLowerCase().endsWith("msedge.exe"),
    prepareProfileFn: () => ({ ok: true }),
    spawnFn: () => ({ unref() {} }),
    execFileFn: (_f, _a, opts, cb) => {
      openExecEnvs.push(opts.env);
      cb(null, "CONFIG_OK_PINNED\n");
    }
  });
  assert.equal(openRes.ok, true);
  assert.equal(openExecEnvs.length, 1);
  assert.equal(openExecEnvs[0].AGY_DART_POPOUT_WIN_ACTION, "configure");
  assert.equal(openExecEnvs[0].AGY_DART_POPOUT_CAPTION_COLOR, "#0F1116");
  assert.equal(openExecEnvs[0].AGY_DART_POPOUT_DARK, "1");

  // 4. Standalone HTTP server serves /ui/favicon.svg and validates /api/popout setTheme
  await withIsolatedRuntimeEnv(async () => {
    const themeCalls = [];
    const openedCalls = [];
    const server = createStandaloneServer({
      popoutOptions: {
        platform: "win32",
        openWindowFn: async (url, opts) => {
          openedCalls.push({ url, opts });
          return {
            ok: true,
            launched: true,
            focusedExisting: false,
            alwaysOnTop: true,
            alwaysOnTopSupported: true,
            configured: true,
            url,
            mode: "app",
            browser: "edge"
          };
        },
        setWindowThemeFn: async (themeArg, opts) => {
          themeCalls.push({ themeArg, opts });
          return { ok: true, supported: true, applied: true, found: true };
        }
      }
    });
    try {
      const { baseUrl } = await listenEphemeral(server);
      const favRes = await fetch(`${baseUrl}/ui/favicon.svg`);
      assert.equal(favRes.status, 200);
      assert.equal(favRes.headers.get("content-type"), "image/svg+xml; charset=utf-8");
      const favSvg = await favRes.text();
      assert.ok(favSvg.includes("<svg") && favSvg.includes("</svg>"), "/ui/favicon.svg must return valid SVG markup");

      const htmlRes = await fetch(`${baseUrl}/?popout=1`);
      const html = await htmlRes.text();
      const csrfToken = html.match(/<meta name="agy-dart-token" content="([^"]+)"/)[1];
      const postPopout = (body) =>
        fetch(`${baseUrl}${POPOUT_ROUTE}`, {
          method: "POST",
          headers: { "Content-Type": "application/json", "X-Agy-Dart-Token": csrfToken },
          body: JSON.stringify(body)
        });

      assert.equal((await postPopout({ action: "setTheme" })).status, 400);
      assert.equal((await postPopout({ action: "setTheme", theme: "neon" })).status, 400);
      assert.equal((await postPopout({ action: "setTheme", theme: "mocha", palette: "retro" })).status, 400);

      const okThemeRes = await postPopout({ action: "setTheme", theme: "mocha", palette: "macaron" });
      assert.equal(okThemeRes.status, 200);
      assert.equal((await okThemeRes.json()).applied, true);
      assert.deepEqual(themeCalls[0].themeArg, { theme: "mocha", palette: "macaron" });

      const sakuraThemeRes = await postPopout({ action: "setTheme", theme: "light", palette: "sakura" });
      assert.equal(sakuraThemeRes.status, 200);
      assert.equal((await sakuraThemeRes.json()).applied, true);
      assert.deepEqual(themeCalls[1].themeArg, { theme: "light", palette: "sakura" });

      const okOpenRes = await postPopout({ action: "open", theme: "light", palette: "classic" });
      assert.equal(okOpenRes.status, 200);
      assert.equal(openedCalls[0].opts.theme, "light");
      assert.equal(openedCalls[0].opts.palette, "classic");

      const sakuraOpenRes = await postPopout({ action: "open", theme: "mocha", palette: "sakura" });
      assert.equal(sakuraOpenRes.status, 200);
      assert.equal(openedCalls[1].opts.theme, "mocha");
      assert.equal(openedCalls[1].opts.palette, "sakura");

      const candyThemeRes = await postPopout({ action: "setTheme", theme: "mocha", palette: "candy" });
      assert.equal(candyThemeRes.status, 200);
      assert.equal((await candyThemeRes.json()).applied, true);
      assert.deepEqual(themeCalls[2].themeArg, { theme: "mocha", palette: "candy" });
    } finally {
      await new Promise((resolve) => server.close(resolve));
    }
  });

  // 5. Popout VM syncs setTheme once after status confirms support (mock matchMedia prefers dark -> mocha), updates on cycleThemeMode (-> light), and openPopoutCompanion forwards theme/palette
  const popoutVm = createPopoutDashboardVm({ locationSearch: "?popout=1" });
  await flushMicrotasks();
  const initialThemePosts = popoutVm.fetchCalls.filter((c) => c.url === "/api/popout" && c.body.action === "setTheme");
  assert.equal(initialThemePosts.length, 1, "popout startup must sync window chrome theme once after status confirms support");
  assert.deepEqual(initialThemePosts[0].body, { action: "setTheme", theme: "mocha", palette: "macaron" });

  // Deduplicates identical theme/palette re-application
  popoutVm.evalExpr("syncPopoutWindowChromeTheme();");
  assert.equal(
    popoutVm.fetchCalls.filter((c) => c.url === "/api/popout" && c.body.action === "setTheme").length,
    1,
    "unchanged theme/palette must not emit duplicate setTheme calls"
  );

  // Toggling Mocha -> Light emits live setTheme update, and toggling Macaron -> Sakura emits live setTheme update
  popoutVm.evalExpr("cycleThemeMode();");
  const afterTogglePosts = popoutVm.fetchCalls.filter((c) => c.url === "/api/popout" && c.body.action === "setTheme");
  assert.equal(afterTogglePosts.length, 2);
  assert.deepEqual(afterTogglePosts[1].body, { action: "setTheme", theme: "light", palette: "macaron" });

  popoutVm.evalExpr("togglePaletteMode();");
  const afterSakuraPosts = popoutVm.fetchCalls.filter((c) => c.url === "/api/popout" && c.body.action === "setTheme");
  assert.equal(afterSakuraPosts.length, 3);
  assert.deepEqual(afterSakuraPosts[2].body, { action: "setTheme", theme: "light", palette: "sakura" });
  popoutVm.evalExpr("teardownDashboardLifecycle();");

  // Non-popout sidecar forwards theme & palette when clicking Mini Window
  const sidecarVm = createPopoutDashboardVm({ hasSidecar: true, nativeConvId: "conv-theme-open", locationSearch: "" });
  await flushMicrotasks();
  assert.equal(
    sidecarVm.fetchCalls.some((c) => c.url === "/api/popout" && c.body.action === "setTheme"),
    false,
    "non-popout mode must never emit setTheme"
  );
  sidecarVm.evalExpr("applyThemeMode('mocha', false); applyPaletteMode('classic', false); void openPopoutCompanion();");
  await flushMicrotasks();
  const openCall = sidecarVm.fetchCalls.find((c) => c.url === "/api/popout" && c.body.action === "open");
  assert.ok(openCall, "openPopoutCompanion must call POST /api/popout open");
  assert.equal(openCall.body.theme, "mocha");
  assert.equal(openCall.body.palette, "classic");
  sidecarVm.evalExpr("teardownDashboardLifecycle();");
});

test("v1.17.0: Route A frameless Dynamic Island (Windows WPF + macOS WKWebView + browser fallback, env-only token, 6 themes & thermometer)", async () => {
  // 1. Config parser recognizes island/native aliases
  assert.equal(parsePopoutBrowser("island"), "island");
  assert.equal(parsePopoutBrowser("native"), "island");
  assert.equal(parsePopoutBrowser("WPF"), "island");
  assert.equal(parsePopoutBrowser("wpf-island"), "island");

  // 2. Windows WPF Dynamic Island launch spec & security invariants
  const psExe = "C:\\Windows\\System32\\WindowsPowerShell\\v1.0\\powershell.exe";
  const edgePath = "C:\\Program Files (x86)\\Microsoft\\Edge\\Application\\msedge.exe";
  const winIslandSpec = buildPopoutLaunchSpec("http://127.0.0.1:52345/?popout=1", {
    platform: "win32",
    env: { SystemRoot: "C:\\Windows", "ProgramFiles(x86)": "C:\\Program Files (x86)" },
    existsSync: (p) => p === POPOUT_ISLAND_WIN_SCRIPT || p === psExe || p === edgePath
  });
  assert.equal(winIslandSpec.mode, "island");
  assert.equal(winIslandSpec.browser, "wpf-island");
  assert.equal(winIslandSpec.cmd, psExe);
  assert.ok(winIslandSpec.args.includes("-STA"));
  assert.ok(winIslandSpec.args.includes("-WindowStyle"));
  assert.ok(winIslandSpec.args.includes("Hidden"));
  assert.ok(winIslandSpec.args.includes(POPOUT_ISLAND_WIN_SCRIPT));
  assert.equal(winIslandSpec.args.some((a) => a.includes("127.0.0.1")), false, "URL/token must not leak in process argv");

  // Explicit browser preference bypasses native island cleanly
  const explicitEdge = buildPopoutLaunchSpec("http://127.0.0.1:52345/?popout=1", {
    platform: "win32",
    preferredBrowser: "edge",
    env: { SystemRoot: "C:\\Windows", "ProgramFiles(x86)": "C:\\Program Files (x86)" },
    existsSync: (p) => p === POPOUT_ISLAND_WIN_SCRIPT || p === psExe || p === edgePath
  });
  assert.equal(explicitEdge.mode, "app");
  assert.equal(explicitEdge.browser, "edge");

  // macOS native NSPanel + WKWebView spec
  const macIslandSpec = buildPopoutLaunchSpec("http://127.0.0.1:52345/?popout=1", {
    platform: "darwin",
    existsSync: (p) => p === POPOUT_ISLAND_MAC_SCRIPT || p === "/usr/bin/osascript"
  });
  assert.equal(macIslandSpec.mode, "island");
  assert.equal(macIslandSpec.browser, "macos-wkwebview");
  assert.equal(macIslandSpec.cmd, "/usr/bin/osascript");
  assert.deepEqual(macIslandSpec.args, ["-l", "JavaScript", POPOUT_ISLAND_MAC_SCRIPT]);

  // Linux returns null from native island builder and falls back cleanly
  assert.equal(
    buildNativeIslandLaunchSpec("http://127.0.0.1:52345/?popout=1", { platform: "linux", existsSync: () => true }),
    null
  );
  assert.equal(
    buildNativeIslandLaunchSpec("https://evil.example:443/?popout=1", { platform: "win32", existsSync: () => true }),
    null
  );

  // 3. openPopoutCompanionWindow passes auth token strictly in env (never argv), respects test suppression, and falls back to browser on spawn error
  const suppressedIsland = await openPopoutCompanionWindow("http://127.0.0.1:52345/?popout=1", {
    platform: "win32",
    env: { SystemRoot: "C:\\Windows", NODE_TEST_CONTEXT: "child-v8" },
    existsSync: (p) => p === POPOUT_ISLAND_WIN_SCRIPT || p === psExe
  });
  assert.equal(suppressedIsland.ok, true);
  assert.equal(suppressedIsland.suppressedInTest, true);
  assert.equal(suppressedIsland.mode, "island");
  assert.equal(suppressedIsland.alwaysOnTopSupported, true);

  const islandSpawns = [];
  let spawnedHandle = null;
  const mockIslandSpawn = (cmd, args, opts) => {
    islandSpawns.push({ cmd, args, opts });
    return { on() {}, once(ev, fn) { if (ev === "spawn") setImmediate(fn); }, off() {}, unref() {} };
  };
  const launchRes = await openPopoutCompanionWindow("http://127.0.0.1:52345/?popout=1", {
    platform: "win32",
    theme: "mocha",
    palette: "sakura",
    lang: "zh",
    apiToken: "secret-loopback-token-xyz",
    conversationId: "conv-island-1",
    alwaysOnTop: true,
    env: { SystemRoot: "C:\\Windows" },
    existsSync: (p) => p === POPOUT_ISLAND_WIN_SCRIPT || p === psExe,
    spawnFn: mockIslandSpawn,
    onIslandSpawned: (child) => { spawnedHandle = child; }
  });
  assert.equal(launchRes.ok, true);
  assert.equal(launchRes.launched, true);
  assert.equal(launchRes.mode, "island");
  assert.equal(launchRes.browser, "wpf-island");
  assert.equal(launchRes.alwaysOnTopSupported, true);
  assert.equal(launchRes.alwaysOnTop, true);
  assert.ok(spawnedHandle, "onIslandSpawned hook must receive child handle");
  assert.equal(islandSpawns.length, 1);
  assert.equal(islandSpawns[0].opts.shell, false);
  assert.equal(islandSpawns[0].opts.windowsHide, true);
  // Regression guard: win32 powershell.exe exits with code 0 before running `-File` under
  // libuv's DETACHED_PROCESS when `detached: true` + `windowsHide: true` are combined.
  assert.equal(islandSpawns[0].opts.detached, false);
  assert.equal(islandSpawns[0].args.join(" ").includes("secret-loopback-token-xyz"), false, "token must NEVER appear in argv");
  assert.equal(islandSpawns[0].opts.env.AGY_DART_ISLAND_TOKEN, "secret-loopback-token-xyz");
  assert.equal(islandSpawns[0].opts.env.AGY_DART_ISLAND_API_BASE, "http://127.0.0.1:52345");
  assert.equal(islandSpawns[0].opts.env.AGY_DART_ISLAND_URL, "http://127.0.0.1:52345/?popout=1&frameless=1&lang=zh");
  assert.equal(islandSpawns[0].opts.env.AGY_DART_ISLAND_THEME, "mocha");
  assert.equal(islandSpawns[0].opts.env.AGY_DART_ISLAND_PALETTE, "sakura");
  assert.equal(islandSpawns[0].opts.env.AGY_DART_ISLAND_LANG, "zh");
  assert.equal(islandSpawns[0].opts.env.AGY_DART_ISLAND_PIN, "1");
  assert.equal(islandSpawns[0].opts.env.AGY_DART_ISLAND_CONV_ID, "conv-island-1");

  // macOS osascript native island keeps `detached: true` cleanly
  const macSpawns = [];
  const macLaunchRes = await openPopoutCompanionWindow("http://127.0.0.1:52345/?popout=1", {
    platform: "darwin",
    theme: "light",
    palette: "macaron",
    lang: "en",
    apiToken: "mac-loopback-token",
    alwaysOnTop: true,
    existsSync: (p) => p === POPOUT_ISLAND_MAC_SCRIPT || p === "/usr/bin/osascript",
    spawnFn: (cmd, args, opts) => {
      macSpawns.push({ cmd, args, opts });
      return { on() {}, once(ev, fn) { if (ev === "spawn") setImmediate(fn); }, off() {}, unref() {} };
    }
  });
  assert.equal(macLaunchRes.ok, true);
  assert.equal(macLaunchRes.browser, "macos-wkwebview");
  assert.equal(macSpawns.length, 1);
  assert.equal(macSpawns[0].opts.detached, true);
  assert.equal(macSpawns[0].opts.shell, false);
  assert.equal(macSpawns[0].opts.env.AGY_DART_ISLAND_TOKEN, "mac-loopback-token");

  // Auto-fallback to Chromium --app= when native island spawn fails
  const fallbackSpawns = [];
  const mockFallbackSpawn = (cmd, args, opts) => {
    fallbackSpawns.push({ cmd, args, opts });
    if (cmd === psExe) {
      return {
        once(ev, fn) { if (ev === "error") setImmediate(() => fn(new Error("spawn ENOENT"))); },
        off() {},
        on() {}
      };
    }
    return { once(ev, fn) { if (ev === "spawn") setImmediate(fn); }, off() {}, on() {}, unref() {} };
  };
  const fbRes = await openPopoutCompanionWindow("http://127.0.0.1:52345/?popout=1", {
    platform: "win32",
    focusExisting: false,
    configureAfterLaunch: false,
    env: { SystemRoot: "C:\\Windows", "ProgramFiles(x86)": "C:\\Program Files (x86)", USERPROFILE: "C:\\Users\\TestUser" },
    existsSync: (p) => p === POPOUT_ISLAND_WIN_SCRIPT || p === psExe || p === edgePath,
    prepareProfileFn: () => ({ ok: true }),
    spawnFn: mockFallbackSpawn
  });
  assert.equal(fbRes.ok, true);
  assert.equal(fbRes.mode, "app");
  assert.equal(fbRes.browser, "edge");
  assert.equal(fallbackSpawns.length, 2, "must attempt native island first then fall back to Edge app mode");

  // 4. Server /api/popout status exposes live prefsSeq/theme/palette/lang and keeps csrfToken out of HTTP responses
  await withIsolatedRuntimeEnv(async () => {
    let receivedToken = "";
    let receivedLang = "";
    const server = createStandaloneServer({
      safetyRemotePollMs: 0,
      popoutOptions: {
        platform: "win32",
        openWindowFn: async (url, opts) => {
          receivedToken = opts.apiToken || "";
          receivedLang = opts.lang || "";
          return { ok: true, launched: true, focusedExisting: false, url, mode: "island", browser: "wpf-island", alwaysOnTopSupported: true, alwaysOnTop: true };
        },
        setWindowThemeFn: async ({ theme, palette }) => ({ ok: true, supported: true, applied: true, found: true, chrome: resolvePopoutChromeColors({ theme, palette }) })
      }
    });
    try {
      const { baseUrl } = await listenEphemeral(server);
      const html = await (await fetch(`${baseUrl}/`)).text();
      const csrfToken = html.match(/<meta name="agy-dart-token" content="([^"]+)"/)[1];
      const postPopout = (body) =>
        fetch(`${baseUrl}${POPOUT_ROUTE}`, {
          method: "POST",
          headers: { "Content-Type": "application/json", "X-Agy-Dart-Token": csrfToken },
          body: JSON.stringify(body)
        });
      const postWatchdogAction = (body) =>
        fetch(`${baseUrl}/api/watchdog/action`, {
          method: "POST",
          headers: { "Content-Type": "application/json", "X-Agy-Dart-Token": csrfToken },
          body: JSON.stringify(body)
        });

      const badLangRes = await postPopout({ action: "open", lang: "fr" });
      assert.equal(badLangRes.status, 400, "invalid lang must be rejected with HTTP 400");

      const openJson = await (await postPopout({ action: "open", theme: "mocha", palette: "sakura", lang: "zh" })).json();
      assert.equal(openJson.ok, true);
      assert.equal(openJson.mode, "island");
      assert.equal(receivedToken, csrfToken, "server must inject csrfToken internally into openWindowFn");
      assert.equal(receivedLang, "zh", "server must forward dashboard lang into native island launch");
      assert.equal(JSON.stringify(openJson).includes(csrfToken), false, "HTTP response must never echo csrfToken");

      const status1 = await (await postPopout({ action: "status" })).json();
      assert.equal(status1.theme, "mocha");
      assert.equal(status1.palette, "sakura");
      assert.equal(status1.lang, "zh");
      assert.ok(Number.isInteger(status1.prefsSeq) && status1.prefsSeq >= 1);

      await postPopout({ action: "setTheme", theme: "light", palette: "macaron" });
      const status2 = await (await postPopout({ action: "status" })).json();
      assert.equal(status2.theme, "light");
      assert.equal(status2.palette, "macaron");
      assert.equal(status2.lang, "zh");
      assert.ok(status2.prefsSeq > status1.prefsSeq, "setTheme must increment prefsSeq for live island polling");

      const langSwitchRes = await (await postWatchdogAction({ action: "setUiLang", lang: "en" })).json();
      assert.equal(langSwitchRes.ok, true);
      assert.equal(langSwitchRes.uiLang, "en");
      const status3 = await (await postPopout({ action: "status" })).json();
      assert.equal(status3.lang, "en", "setUiLang must sync live popout status lang");
      assert.ok(status3.prefsSeq > status2.prefsSeq, "setUiLang must increment prefsSeq for live island polling");

      // Re-open without explicit lang must honor persisted SQLite UI lang ("zh")
      await postWatchdogAction({ action: "setUiLang", lang: "zh" });
      receivedLang = "";
      await postPopout({ action: "open", focusExisting: false });
      assert.equal(receivedLang, "zh", "open without explicit lang must inherit persisted panel language");
    } finally {
      await new Promise((resolve) => server.close(resolve));
    }
  });

  // 5. Native script assets integrity: UTF-8 BOM, 6 themes, zero forbidden commercial fonts, thermometer gauge, concentric radius & PS AST validation
  assert.equal(fs.existsSync(POPOUT_ISLAND_WIN_SCRIPT), true);
  assert.equal(fs.existsSync(POPOUT_ISLAND_MAC_SCRIPT), true);
  const winRawBuf = fs.readFileSync(POPOUT_ISLAND_WIN_SCRIPT);
  assert.equal(winRawBuf[0] === 0xef && winRawBuf[1] === 0xbb && winRawBuf[2] === 0xbf, true, "popout-island-win.ps1 must carry UTF-8 BOM for PowerShell 5.1");
  const winSrc = winRawBuf.toString("utf8");
  assert.ok(winSrc.includes('FontFamily="Source Han Sans CN"'), "WPF island must lock Source Han Sans CN");
  for (const forbidden of ["Microsoft YaHei", "Segoe UI", "Consolas", "Arial", "Helvetica", "PingFang", "SimSun", "SimHei"]) {
    assert.equal(winSrc.includes(forbidden), false, `WPF island must not reference forbidden font: ${forbidden}`);
  }
  for (const tk of ["macaron:light", "macaron:mocha", "sakura:light", "sakura:mocha", "unit00:light", "unit00:mocha", "kairos:light", "kairos:mocha", "pandora:light", "pandora:mocha", "echo3:light", "echo3:mocha", "candy:light", "candy:mocha", "classic:light", "classic:mocha"]) {
    assert.ok(winSrc.includes(`"${tk}"`), `WPF island must define theme key ${tk}`);
  }
  assert.ok(
    winSrc.includes('Id = "candy"') && winSrc.includes("糖果弹窗") && winSrc.includes("Candy Window"),
    "WPF island palette menu must register Candy Window (candy)"
  );
  assert.ok(
    winSrc.includes("class ComicTextVisual") &&
      winSrc.includes("CreateButtonTemplate") &&
      winSrc.includes("MountMirror") &&
      winSrc.includes("UseHeavyWeightProperty") &&
      winSrc.includes("SecondaryShadowBrushProperty") &&
      winSrc.includes("FontWeights.Bold") &&
      winSrc.includes("SkewTransform(-6.0, 0.0)") &&
      winSrc.includes('new FontFamily("Source Han Sans CN")'),
    "WPF island must render Borderlands comic-ink outlined text strictly using Source Han Sans CN with Bold button templates, secondary shadow & hero skew"
  );
  assert.ok(
    winSrc.includes("Select-IslandPalette") &&
      winSrc.includes("Select-IslandMode") &&
      winSrc.includes("Populate-ThemeMenuContainer") &&
      winSrc.includes('$themeMenu.PlacementTarget = $el["ThemeBtn"]') &&
      winSrc.includes("$script:miThemeSub"),
    "WPF island must expose a palette + light/dark dropdown menu on ThemeBtn and folded theme submenu in ContextMenu"
  );
  assert.ok(winSrc.includes("ThermBulbOuter") && winSrc.includes("ThermBulbFill") && winSrc.includes("PillThermBulbFill"));
  assert.ok(winSrc.includes("Recalibrate-CardHeight"), "WPF island must auto-calibrate expanded card height to prevent button clipping");
  assert.ok(winSrc.includes('$status.lang') && winSrc.includes('setUiLang'), "WPF island must live-sync language with side panel");
  assert.ok(
    winSrc.includes("Test-PointerInsideShell") &&
      winSrc.includes("Schedule-CollapseIfPointerOutside") &&
      winSrc.includes("Add_Deactivated") &&
      winSrc.includes("FocusHoldUntil"),
    "WPF island must guard auto-collapse against missed MouseLeave after DragMove, focusSeq, or deactivation"
  );
  assert.equal(winSrc.includes("FooterStatusText"), false, "bottom hint row must stay removed");

  const macSrc = fs.readFileSync(POPOUT_ISLAND_MAC_SCRIPT, "utf8");
  assert.ok(macSrc.includes("NSWindowStyleMaskBorderless") && macSrc.includes("WKWebView") && macSrc.includes("AGY_DART_ISLAND_URL"));

  const cssSrc = fs.readFileSync(path.join(REPO_ROOT, "sidecars/dashboard/ui/styles.css"), "utf8");
  assert.ok(cssSrc.includes('[data-popout="1"] .ctx-usage-track::before'), "web ?popout=1 must render thermometer bulb");
  assert.ok(cssSrc.includes('[data-popout="1"] .ctx-usage-track::after'), "web ?popout=1 must render thermometer ticks");

  if (process.platform === "win32") {
    const parseOut = execFileSync(
      "powershell.exe",
      [
        "-NoProfile",
        "-NonInteractive",
        "-Command",
        `$t=$null;$e=$null;[void][System.Management.Automation.Language.Parser]::ParseFile($env:TARGET_PS1,[ref]$t,[ref]$e);if($e.Count -gt 0){$e|ForEach-Object{$_.ToString()};exit 1};'AST_OK'`
      ],
      { encoding: "utf8", windowsHide: true, env: { ...process.env, TARGET_PS1: POPOUT_ISLAND_WIN_SCRIPT } }
    );
    assert.ok(parseOut.includes("AST_OK"), "popout-island-win.ps1 must pass PowerShell 5.1 AST parser with 0 errors");
  }
});

test("Dynamic Island performance overhaul: /api/island-state aggregation, /api/island-stream SSE instant push, and C# 5.0 spring compile", async () => {
  await withIsolatedRuntimeEnv(async () => {
    const server = createStandaloneServer({
      safetyRemotePollMs: 0,
      popoutOptions: {
        platform: "win32",
        setAlwaysOnTopFn: async (enabled) => ({ ok: true, supported: true, pinned: Boolean(enabled), found: true }),
        setWindowThemeFn: async ({ theme, palette }) => ({
          ok: true,
          supported: true,
          applied: true,
          found: true,
          chrome: resolvePopoutChromeColors({ theme, palette })
        })
      }
    });
    let sseReq = null;
    try {
      const { baseUrl } = await listenEphemeral(server);
      const html = await (await fetch(`${baseUrl}/`)).text();
      const csrfToken = html.match(/<meta name="agy-dart-token" content="([^"]+)"/)[1];
      const headers = { "Content-Type": "application/json", "X-Agy-Dart-Token": csrfToken };

      // 1. Auth guards on /api/island-state and /api/island-stream
      const noTokState = await fetch(`${baseUrl}${ISLAND_STATE_ROUTE}`);
      assert.equal(noTokState.status, 403, "/api/island-state must require X-Agy-Dart-Token");
      const noTokStream = await fetch(`${baseUrl}${ISLAND_STREAM_ROUTE}`);
      assert.equal(noTokStream.status, 403, "/api/island-stream must require X-Agy-Dart-Token");
      const postStream = await fetch(`${baseUrl}${ISLAND_STREAM_ROUTE}`, {
        method: "POST",
        headers,
        body: "{}"
      });
      assert.equal(postStream.status, 405, "/api/island-stream must reject non-GET methods with 405");
      assert.equal(postStream.headers.get("allow"), "GET");

      // 2. Aggregated /api/island-state (autoFollow vs locked conversationId)
      const stateAuto = await (
        await fetch(`${baseUrl}${ISLAND_STATE_ROUTE}?autoFollow=1`, {
          headers: { "X-Agy-Dart-Token": csrfToken }
        })
      ).json();
      assert.equal(stateAuto.ok, true);
      assert.equal(stateAuto.autoFollow, true);
      assert.equal(typeof stateAuto.activePhase, "string");
      assert.equal(typeof stateAuto.isBusy, "boolean");
      assert.equal(typeof stateAuto.windowTokens, "number");
      assert.ok(stateAuto.status && typeof stateAuto.status.lang === "string" && Number.isInteger(stateAuto.status.prefsSeq));
      assert.ok(stateAuto.keepalive && typeof stateAuto.keepalive.enabled === "boolean");

      const stateLocked = await (
        await fetch(`${baseUrl}${ISLAND_STATE_ROUTE}?autoFollow=0&conversationId=conv-locked-1`, {
          headers: { "X-Agy-Dart-Token": csrfToken }
        })
      ).json();
      assert.equal(stateLocked.ok, true);
      assert.equal(stateLocked.autoFollow, false);
      assert.equal(stateLocked.activeConversationId, "conv-locked-1");

      const statePost = await (
        await fetch(`${baseUrl}${ISLAND_STATE_ROUTE}`, {
          method: "POST",
          headers,
          body: JSON.stringify({ autoFollow: false, conversationId: "conv-post-1" })
        })
      ).json();
      assert.equal(statePost.ok, true);
      assert.equal(statePost.autoFollow, false);
      assert.equal(statePost.activeConversationId, "conv-post-1");

      // 3. Real-time SSE /api/island-stream initial snapshot + instant mutation pushes
      const parsedUrl = new URL(`${baseUrl}${ISLAND_STREAM_ROUTE}?autoFollow=0&conversationId=conv-sse-1`);
      const events = [];
      const waiters = [];
      const waitForEvent = (predicate, timeoutMs = 2500) => {
        const existing = events.find(predicate);
        if (existing) return Promise.resolve(existing);
        return new Promise((resolve, reject) => {
          const timer = setTimeout(() => {
            reject(new Error(`Timed out waiting for SSE event (received ${events.length})`));
          }, timeoutMs);
          waiters.push({
            predicate,
            resolve: (ev) => {
              clearTimeout(timer);
              resolve(ev);
            }
          });
        });
      };

      await new Promise((resolve, reject) => {
        sseReq = http.request(
          {
            hostname: parsedUrl.hostname,
            port: parsedUrl.port,
            path: `${parsedUrl.pathname}${parsedUrl.search}`,
            method: "GET",
            headers: {
              "X-Agy-Dart-Token": csrfToken,
              Accept: "text/event-stream"
            }
          },
          (res) => {
            try {
              assert.equal(res.statusCode, 200);
              assert.ok(String(res.headers["content-type"] || "").includes("text/event-stream"));
            } catch (err) {
              reject(err);
              return;
            }
            let buf = "";
            res.setEncoding("utf8");
            res.on("data", (chunk) => {
              buf += chunk;
              let idx;
              while ((idx = buf.indexOf("\n\n")) >= 0) {
                const rawBlock = buf.slice(0, idx);
                buf = buf.slice(idx + 2);
                const dataLines = rawBlock
                  .split(/\r?\n/)
                  .filter((l) => l.startsWith("data:"))
                  .map((l) => l.slice(5).trimStart());
                if (dataLines.length === 0) continue;
                const parsed = JSON.parse(dataLines.join("\n"));
                events.push(parsed);
                for (let i = waiters.length - 1; i >= 0; i -= 1) {
                  if (waiters[i].predicate(parsed)) {
                    const w = waiters.splice(i, 1)[0];
                    w.resolve(parsed);
                  }
                }
              }
            });
            resolve();
          }
        );
        sseReq.on("error", () => {});
        sseReq.end();
      });

      const initialEv = await waitForEvent((ev) => ev.ok === true && ev.activeConversationId === "conv-sse-1");
      assert.equal(initialEv.ok, true);

      // Push 1: theme switch
      await fetch(`${baseUrl}${POPOUT_ROUTE}`, {
        method: "POST",
        headers,
        body: JSON.stringify({ action: "setTheme", theme: "mocha", palette: "sakura" })
      });
      const themeEv = await waitForEvent((ev) => ev.status?.theme === "mocha" && ev.status?.palette === "sakura");
      assert.ok(themeEv.status.prefsSeq > initialEv.status.prefsSeq);

      // Push 2: UI language switch
      await fetch(`${baseUrl}/api/watchdog/action`, {
        method: "POST",
        headers,
        body: JSON.stringify({ action: "setUiLang", lang: "en" })
      });
      const langEv = await waitForEvent((ev) => ev.status?.lang === "en");
      assert.equal(langEv.status.lang, "en");

      // Push 3: Always-on-top toggle
      await fetch(`${baseUrl}${POPOUT_ROUTE}`, {
        method: "POST",
        headers,
        body: JSON.stringify({ action: "setAlwaysOnTop", enabled: true })
      });
      const pinEv = await waitForEvent((ev) => ev.status?.alwaysOnTop === true);
      assert.equal(pinEv.status.alwaysOnTop, true);

      // Push 4: Keepalive toggle + maxCount, then resetTtlKeepaliveOverride
      await fetch(`${baseUrl}/api/watchdog/action`, {
        method: "POST",
        headers,
        body: JSON.stringify({ action: "setTtlKeepalive", conversationId: "conv-sse-1", enabled: true, maxCount: 4 })
      });
      const kaEv = await waitForEvent((ev) => ev.keepalive?.enabled === true && ev.keepalive?.maxCount === 4);
      assert.equal(kaEv.keepalive.maxCount, 4);

      await fetch(`${baseUrl}/api/watchdog/action`, {
        method: "POST",
        headers,
        body: JSON.stringify({ action: "setTtlKeepalive", conversationId: "conv-sse-1", enabled: false })
      });
      const kaOffEv = await waitForEvent((ev) => ev.keepalive?.enabled === false && ev.keepalive?.maxCount === 4);
      assert.equal(kaOffEv.keepalive.enabled, false);

      // Verify server.close() completes cleanly even while SSE socket is open (no test hang)
      await new Promise((resolve, reject) => {
        const guard = setTimeout(() => reject(new Error("server.close hung with active SSE client")), 2500);
        server.close(() => {
          clearTimeout(guard);
          resolve();
        });
      });
    } finally {
      try {
        sseReq?.destroy();
      } catch {}
      if (server.listening) {
        await new Promise((resolve) => server.close(resolve));
      }
    }
  });

  // 4. Windows WPF Dynamic Island performance & physics invariants + live C# 5.0 compilation
  const winSrc = fs.readFileSync(POPOUT_ISLAND_WIN_SCRIPT, "utf8");
  assert.equal(winSrc.includes("DropShadowEffect"), false, "must replace DropShadowEffect with pure vector shadow stack");
  assert.ok(winSrc.includes("ShadowLayer1") && winSrc.includes("ShadowLayer2") && winSrc.includes("ShadowLayer3"));
  assert.ok(winSrc.includes("IslandWin32") && winSrc.includes("WS_EX_NOACTIVATE") && winSrc.includes("WS_EX_TOOLWINDOW"));
  assert.ok(winSrc.includes("IslandSpringEngine") && winSrc.includes("CompositionTarget.Rendering"));
  assert.ok(winSrc.includes("IslandNetClient") && winSrc.includes("/api/island-stream") && winSrc.includes("/api/island-state"));
  assert.ok(winSrc.includes("PostJsonTaggedAsync") && winSrc.includes("CloseWebExceptionResponseAndGetStatus"));
  assert.ok(winSrc.includes("Poll-LegacyTelemetryAsync") && winSrc.includes("Handle-PostResult") && winSrc.includes("Get-CachedBrush"));
  assert.ok(winSrc.includes("SetPeek") && winSrc.includes("PulseNudge") && winSrc.includes("Try-MagneticEdgeSnap"));

  if (process.platform === "win32") {
    // Live PowerShell 5.1 runtime verification against an ephemeral legacy HTTP mock server:
    // proves (1) C# 5.0 compile + XAML load + spring init, (2) Invoke-ApiPostAsync($onDone) executes
    // cleanly on WPF Dispatcher without dynamic-scope crash, and (3) 404 fallback runs full 3-stage
    // Poll-LegacyTelemetryAsync merging status + watchdog + cache-diag without leaking WebException responses.
    let streamHits = 0;
    let stateHits = 0;
    let handoffHits = 0;
    const legacyMockServer = http.createServer((req, res) => {
      const reqUrl = new URL(req.url || "/", "http://127.0.0.1");
      if (req.headers["x-agy-dart-token"] !== "tok-ps-test") {
        res.writeHead(403, { "Content-Type": "application/json" });
        res.end(JSON.stringify({ ok: false, error: "bad_token" }));
        return;
      }
      if (reqUrl.pathname === ISLAND_STREAM_ROUTE) {
        streamHits += 1;
        res.writeHead(404, { "Content-Type": "application/json" });
        res.end(JSON.stringify({ ok: false, error: "not_found" }));
        return;
      }
      if (reqUrl.pathname === ISLAND_STATE_ROUTE) {
        stateHits += 1;
        res.writeHead(404, { "Content-Type": "application/json" });
        res.end(JSON.stringify({ ok: false, error: "not_found" }));
        return;
      }
      const chunks = [];
      req.on("data", (c) => chunks.push(c));
      req.on("end", () => {
        res.writeHead(200, { "Content-Type": "application/json" });
        if (reqUrl.pathname === POPOUT_ROUTE) {
          res.end(
            JSON.stringify({
              ok: true,
              alwaysOnTop: true,
              theme: "mocha",
              palette: "sakura",
              lang: "en",
              prefsSeq: 3,
              focusSeq: 0,
              lastHostFocused: { conversationId: "conv-legacy-42", ts: 1700000000 }
            })
          );
          return;
        }
        if (reqUrl.pathname === "/api/watchdog") {
          res.end(
            JSON.stringify({
              ok: true,
              lastHostFocused: { conversationId: "conv-legacy-42", ts: 1700000000 },
              sessions: [{ conversationId: "conv-legacy-42", isSubagent: false, phase: "LLM_INFLIGHT", lastActivityTs: 1700000005 }]
            })
          );
          return;
        }
        if (reqUrl.pathname === "/api/cache-diag") {
          res.end(
            JSON.stringify({
              ok: true,
              transcriptFound: true,
              turnsWithUsage: 4,
              currentContextTokens: 64000,
              modelProfile: { windowTokens: 200000 },
              watermark: "warn",
              cacheTtlSec: 300,
              ttlRemainingSec: 185,
              ttlKeepalive: { enabled: true, usedCount: 2, maxCount: 5 }
            })
          );
          return;
        }
        if (reqUrl.pathname === "/api/handoff") {
          handoffHits += 1;
          res.end(JSON.stringify({ ok: true, markdown: "# Handoff Live Brief OK" }));
          return;
        }
        res.end(JSON.stringify({ ok: true }));
      });
    });

    const { baseUrl: mockBase } = await listenEphemeral(legacyMockServer);
    try {
      const runtimeHarness = [
        "$ErrorActionPreference = 'Stop'",
        "$src = [System.IO.File]::ReadAllText($env:TARGET_PS1, [System.Text.Encoding]::UTF8)",
        "$idx = $src.LastIndexOf('[void]$window.ShowDialog()')",
        "if ($idx -lt 0) { throw 'SHOWDIALOG_NOT_FOUND' }",
        "$headless = $src.Substring(0, $idx) -replace 'Local\\\\AgyDartCompanionIsland', ('Local\\AgyDartCompanionIslandTest' + [Guid]::NewGuid().ToString('N').Substring(0,8))",
        "$testTail = @'",
        "$script:handoffOut = ''",
        "$script:frame = New-Object System.Windows.Threading.DispatcherFrame",
        "$script:doneTimer = New-Object System.Windows.Threading.DispatcherTimer",
        "$script:doneTimer.Interval = [TimeSpan]::FromMilliseconds(80)",
        "$script:doneTimer.Add_Tick({",
        "  if ($script:handoffOut -eq '# Handoff Live Brief OK' -and $state.ActiveConvId -eq 'conv-legacy-42' -and $state.ActivePhase -eq 'LLM_INFLIGHT' -and $state.ContextTokens -eq 64000 -and $state.KeepaliveMax -eq 5 -and $state.KeepaliveOn) {",
        "    $script:doneTimer.Stop()",
        "    $script:frame.Continue = $false",
        "  }",
        "})",
        "$script:failTimer = New-Object System.Windows.Threading.DispatcherTimer",
        "$script:failTimer.Interval = [TimeSpan]::FromMilliseconds(4500)",
        "$script:failTimer.Add_Tick({",
        "  $script:failTimer.Stop()",
        "  $script:doneTimer.Stop()",
        "  $script:frame.Continue = $false",
        "})",
        "$spring.SetPeek($true); $spring.SetExpanded($true); $spring.PulseNudge(200.0); $spring.SetExpanded($false)",
        "# Verify ComicTextVisual backwards-compatible 5-arg overloads + new Borderlands Bold/SecondaryShadow/Skew/Reset behavior",
        "$bCompat = [AgyDartIsland.ComicTextVisual]::CreateButtonTemplate(11.0, $comicPrimaryFillBrush, $comicInkStrokeBrush, 2.2, 1.1)",
        "$bBold = [AgyDartIsland.ComicTextVisual]::CreateButtonTemplate(11.0, $comicPrimaryFillBrush, $comicInkStrokeBrush, 2.2, 1.1, $false)",
        "$probeTb = New-Object System.Windows.Controls.TextBlock; $probeTb.Text = '99k'; $probeHost = New-Object System.Windows.Controls.StackPanel; [void]$probeHost.Children.Add($probeTb)",
        "$mCompat = [AgyDartIsland.ComicTextVisual]::MountMirror($probeTb, $comicBtnFillBrush, $comicInkStrokeBrush, 2.2, 1.0)",
        "$mExt = [AgyDartIsland.ComicTextVisual]::MountMirror($probeTb, $comicBtnFillBrush, $comicInkStrokeBrush, 2.2, 1.0, $false, $comicPrimaryFillBrush)",
        "Select-IslandMode 'mocha'; Select-IslandPalette 'kairos'",
        "$kDarkStroke = $comicMirrors['HeroTokens'].Stroke.Color.ToString()",
        "$kDarkSec = ($null -ne $comicMirrors['HeroTokens'].SecondaryShadowBrush) -and ($null -ne $comicMirrors['PillTokensText'].SecondaryShadowBrush)",
        "$kDarkSkew = ($comicMirrors['HeroTokens'].RenderTransform -is [System.Windows.Media.SkewTransform]) -and ([Math]::Abs($comicMirrors['HeroTokens'].RenderTransform.AngleX - (-6.0)) -lt 0.01)",
        "$kBtnVis = $el['CopyPromptBtn'].ContentTemplate.LoadContent()",
        "$kBtnBold = ($kBtnVis -is [AgyDartIsland.ComicTextVisual]) -and (-not $kBtnVis.UseHeavyWeight)",
        "Select-IslandMode 'light'; Select-IslandPalette 'pandora'",
        "$pLightStroke = $comicMirrors['HeroTokens'].Stroke.Color.ToString()",
        "$pLightSecNull = ($null -eq $comicMirrors['HeroTokens'].SecondaryShadowBrush) -and ($null -eq $comicMirrors['PillTokensText'].SecondaryShadowBrush)",
        "Select-IslandPalette 'echo3'",
        "$eLightStroke = $comicMirrors['HeroTokens'].Stroke.Color.ToString()",
        "Select-IslandPalette 'candy'",
        "$candyOk = ($state.ThemeKey -eq 'candy:light') -and ($null -eq $comicMirrors['HeroTokens'].RenderTransform) -and ($null -eq $el['CopyPromptBtn'].ContentTemplate)",
        "Select-IslandPalette 'macaron'",
        "$resetOk = $candyOk -and ($null -eq $comicMirrors['HeroTokens'].RenderTransform) -and ($null -eq $comicMirrors['HeroTokens'].SecondaryShadowBrush) -and ($null -eq $comicMirrors['PillTokensText'].SecondaryShadowBrush) -and ($null -eq $el['CopyPromptBtn'].ContentTemplate)",
        "$comicCheck = ($null -ne $bCompat) -and ($null -ne $bBold) -and $mCompat.UseHeavyWeight -and (-not $mExt.UseHeavyWeight) -and ($null -ne $mExt.SecondaryShadowBrush) -and ($kDarkStroke -eq '#FF050608') -and $kDarkSec -and $kDarkSkew -and $kBtnBold -and ($pLightStroke -eq '#FF141414') -and $pLightSecNull -and ($eLightStroke -eq '#FF101929') -and $resetOk",
        "Invoke-ApiPostAsync '/api/handoff' @{ scope = 'conversation' } { param($snap, $cbCtx) if ($snap -and $snap.markdown) { $script:handoffOut = [string]$snap.markdown } }",
        "$netClient.StartStream($true, '')",
        "$script:doneTimer.Start()",
        "$script:failTimer.Start()",
        "[System.Windows.Threading.Dispatcher]::PushFrame($script:frame)",
        "$netClient.Stop()",
        "$spring.Dispose()",
        "try { $singleMutex.ReleaseMutex() } catch {}",
        "try { $singleMutex.Dispose() } catch {}",
        "Write-Output ('RUNTIME_OK|handoff=' + $script:handoffOut + '|conv=' + $state.ActiveConvId + '|phase=' + $state.ActivePhase + '|tok=' + $state.ContextTokens + '|ka=' + $state.KeepaliveOn + '/' + $state.KeepaliveMax + '|wm=' + $state.Watermark + '|comic=' + $comicCheck)",
        "'@",
        "$tmpPs = Join-Path ([System.IO.Path]::GetTempPath()) ('agy-island-rt-' + [Guid]::NewGuid().ToString('N') + '.ps1')",
        "try {",
        "  [System.IO.File]::WriteAllText($tmpPs, ($headless + \"`r`n\" + $testTail), (New-Object System.Text.UTF8Encoding($true)))",
        "  & $tmpPs",
        "} finally { Remove-Item -Force -ErrorAction SilentlyContinue $tmpPs }"
      ].join("\n");
      const out = await new Promise((resolve, reject) => {
        execFile(
          "powershell.exe",
          ["-NoProfile", "-NonInteractive", "-Command", runtimeHarness],
          {
            encoding: "utf8",
            windowsHide: true,
            timeout: 45000,
            env: {
              ...process.env,
              TARGET_PS1: POPOUT_ISLAND_WIN_SCRIPT,
              AGY_DART_ISLAND_API_BASE: mockBase,
              AGY_DART_ISLAND_TOKEN: "tok-ps-test",
              AGY_DART_ISLAND_DEMO: "0"
            }
          },
          (err, stdout, stderr) => {
            if (err) {
              reject(new Error(`${err.message}\nSTDOUT:\n${stdout}\nSTDERR:\n${stderr}`));
              return;
            }
            resolve(String(stdout || ""));
          }
        );
      });
      assert.ok(
        out.includes("RUNTIME_OK|handoff=# Handoff Live Brief OK|conv=conv-legacy-42|phase=LLM_INFLIGHT|tok=64000|ka=True/5|wm=warn|comic=True"),
        `live PS 5.1 runtime test failed, got: ${out}`
      );
      assert.ok(streamHits >= 1 && stateHits >= 1 && handoffHits >= 1, "mock must observe SSE 404 -> state 404 -> legacy 3-step fallback + handoff POST");
    } finally {
      await new Promise((resolve) => legacyMockServer.close(resolve));
    }
  }
});

test("v1.21.1: Windows WPF island 3-button handoff sync, slow/timeout/out-of-order/A-B-A/unbound/clipboard-busy & tooltips", async () => {
  if (process.platform !== "win32") return;

  const seenHandoffReqs = [];
  let serverScenario = "normal";
  const mockServer = http.createServer((req, res) => {
    const url = new URL(req.url || "/", "http://127.0.0.1");
    if (req.headers["x-agy-dart-token"] !== "tok-wpf-sync") {
      res.writeHead(401, { "Content-Type": "application/json" });
      res.end(JSON.stringify({ ok: false }));
      return;
    }
    let bodyRaw = "";
    req.on("data", (chunk) => { bodyRaw += chunk; });
    req.on("end", () => {
      let body = {};
      try { body = bodyRaw ? JSON.parse(bodyRaw) : {}; } catch {}

      if (url.pathname === "/api/island-stream" || url.pathname === "/api/island-state") {
        res.writeHead(200, { "Content-Type": "application/json" });
        res.end(JSON.stringify({ ok: true, activeConversationId: "conv-alpha-1", activeConversationTitle: "Alpha Session Title" }));
        return;
      }
      if (url.pathname === "/api/test-scenario") {
        serverScenario = String(body.scenario || "normal");
        res.writeHead(200, { "Content-Type": "application/json" });
        res.end(JSON.stringify({ ok: true, scenario: serverScenario }));
        return;
      }
      if (url.pathname === "/api/handoff") {
        const scenarioAtReq = serverScenario;
        seenHandoffReqs.push({ scenario: scenarioAtReq, body });
        const cid = String(body.conversationId || "");
        const mode = String(body.mode || "full");
        const respond = (status, obj, delayMs = 0) => {
          const send = () => {
            if (res.writableEnded) return;
            res.writeHead(status, { "Content-Type": "application/json; charset=utf-8" });
            res.end(JSON.stringify(obj));
          };
          if (delayMs > 0) setTimeout(send, delayMs);
          else send();
        };

        if (scenarioAtReq === "normal") {
          if (mode === "full") {
            respond(200, { ok: true, scope: "conversation", conversationId: cid, markdown: `# Live Brief ${cid}\n- cache warm` });
            return;
          }
          respond(200, {
            ok: true,
            scope: "conversation",
            mode: "agent",
            confirmedConversation: true,
            conversationId: cid,
            markdown: `# Agent MD ${cid}`,
            anchors: { confirmed: true, conversationId: cid, branch: "main", gitHead: "abc1234", gitHeadStatus: "commit", gitDirtyEntries: 1 },
            compactCommand: { zh: `/compact 保留 ${cid}`, en: `/compact Preserve ${cid}` },
            ...(body.includeHandoffPrompt === true
              ? { handoffPrompt: { zh: `宝宝，四节交接单 ${cid}`, en: `Sweetie, 4-section brief ${cid}` } }
              : {})
          });
          return;
        }

        if (scenarioAtReq === "legacy") {
          respond(200, {
            ok: true,
            scope: "conversation",
            mode: "agent",
            confirmedConversation: true,
            conversationId: cid,
            markdown: "# Legacy MD",
            anchors: {
              confirmed: true,
              conversationId: cid,
              workspace: "E:/work/agy-dart",
              branch: "main",
              gitHeadStatus: "unknown",
              gitHead: "",
              gitDirtyEntries: null,
              nextTasks: ["Fix ```fence``` cleanly"],
              modifiedFiles: ["src/a`b.js"]
            }
          });
          return;
        }

        if (scenarioAtReq === "empty_prompt") {
          respond(200, {
            ok: true,
            scope: "conversation",
            mode: "agent",
            confirmedConversation: true,
            conversationId: cid,
            markdown: "# Must Not Fallback To Markdown",
            anchors: { confirmed: true, conversationId: cid },
            handoffPrompt: { zh: "", en: "" }
          });
          return;
        }

        if (scenarioAtReq === "slow_2700") {
          respond(200, {
            ok: true,
            scope: "conversation",
            mode: "agent",
            confirmedConversation: true,
            conversationId: cid,
            anchors: { confirmed: true, conversationId: cid },
            handoffPrompt: { zh: `宝宝，慢响应成功 ${cid}`, en: `Sweetie, slow ok ${cid}` }
          }, 2700);
          return;
        }

        if (scenarioAtReq === "timeout_1300") {
          respond(200, {
            ok: true,
            scope: "conversation",
            mode: "agent",
            confirmedConversation: true,
            conversationId: cid,
            anchors: { confirmed: true, conversationId: cid },
            compactCommand: { zh: `/compact LATE_MUST_NOT_APPLY`, en: `/compact LATE_EN` },
            handoffPrompt: { zh: `LATE_PROMPT_MUST_NOT_APPLY`, en: `LATE_EN` }
          }, 1300);
          return;
        }

        if (scenarioAtReq === "cross_btn_race") {
          if (mode === "agent" && body.includeHandoffPrompt === true) {
            respond(200, {
              ok: true,
              scope: "conversation",
              mode: "agent",
              confirmedConversation: true,
              conversationId: cid,
              anchors: { confirmed: true, conversationId: cid },
              handoffPrompt: { zh: `STALE_PROMPT_FROM_RACE`, en: `STALE_EN` }
            }, 700);
            return;
          }
          respond(200, { ok: true, scope: "conversation", conversationId: cid, markdown: `# Winner Brief ${cid}` }, 40);
          return;
        }

        if (scenarioAtReq === "delayed_500") {
          respond(200, {
            ok: true,
            scope: "conversation",
            mode: "agent",
            confirmedConversation: true,
            conversationId: cid,
            anchors: { confirmed: true, conversationId: cid },
            handoffPrompt: { zh: `STALE_EPOCH_PROMPT ${cid}`, en: `STALE_EPOCH_EN ${cid}` }
          }, 500);
          return;
        }

        respond(500, { ok: false });
        return;
      }

      res.writeHead(404, { "Content-Type": "application/json" });
      res.end(JSON.stringify({ ok: false }));
    });
  });

  await new Promise((resolve) => mockServer.listen(0, "127.0.0.1", resolve));
  const mockPort = mockServer.address().port;
  const mockBase = `http://127.0.0.1:${mockPort}`;

  try {
    const runtimeHarness = [
      "$ErrorActionPreference = 'Stop'",
      "$src = [System.IO.File]::ReadAllText($env:TARGET_PS1, [System.Text.Encoding]::UTF8)",
      "$idx = $src.LastIndexOf('[void]$window.ShowDialog()')",
      "if ($idx -lt 0) { throw 'SHOWDIALOG_NOT_FOUND' }",
      "$headless = $src.Substring(0, $idx) -replace 'Local\\\\AgyDartCompanionIsland', ('Local\\AgyDartCompanionIslandSyncTest' + [Guid]::NewGuid().ToString('N').Substring(0,8))",
      "$testTail = @'",
      "$script:clipBuf = ''",
      "$script:clipBusy = $false",
      "$script:clipboardWriter = { param($txt) if ($script:clipBusy) { return $false }; $script:clipBuf = [string]$txt; return $true }",
      "function Click-Btn([string]$k) { $el[$k].RaiseEvent((New-Object System.Windows.RoutedEventArgs([System.Windows.Controls.Primitives.ButtonBase]::ClickEvent))) }",
      "function Set-Scenario([string]$sc) {",
      "  $wc = New-Object System.Net.WebClient",
      "  $wc.Headers.Add('X-Agy-Dart-Token', $apiToken)",
      "  $wc.Headers.Add('Content-Type', 'application/json')",
      "  [void]$wc.UploadString(($apiBase + '/api/test-scenario'), 'POST', (@{ scenario = $sc } | ConvertTo-Json -Compress))",
      "  $wc.Dispose()",
      "}",
      "function Pump-Until([scriptblock]$cond, [int]$maxMs = 6000) {",
      "  $frame = New-Object System.Windows.Threading.DispatcherFrame",
      "  $sw = [System.Diagnostics.Stopwatch]::StartNew()",
      "  $tm = New-Object System.Windows.Threading.DispatcherTimer",
      "  $tm.Interval = [TimeSpan]::FromMilliseconds(35)",
      "  $tm.Add_Tick({ if ((& $cond) -or $sw.ElapsedMilliseconds -ge $maxMs) { $tm.Stop(); $frame.Continue = $false } })",
      "  $tm.Start()",
      "  [System.Windows.Threading.Dispatcher]::PushFrame($frame)",
      "}",
      "function Pump-Wait([int]$ms) {",
      "  $sw = [System.Diagnostics.Stopwatch]::StartNew()",
      "  Pump-Until { $sw.ElapsedMilliseconds -ge $ms } ($ms + 500)",
      "}",
      "function Assert-Eq($actual, $expected, [string]$msg) {",
      "  if ($actual -ne $expected) { throw ('ASSERT_FAIL [' + $msg + '] expected=' + $expected + ' actual=' + $actual) }",
      "}",
      "function Assert-True([bool]$cond, [string]$msg) {",
      "  if (-not $cond) { throw ('ASSERT_FAIL [' + $msg + ']') }",
      "}",
      "# Initialize static state & tooltips",
      "Apply-StaticThemeAndLang $true",
      "Apply-IslandSnapshotJson '{\"ok\":true,\"activeConversationId\":\"conv-alpha-1\",\"activeConversationTitle\":\"Alpha Very Long Title\"}'",
      "# 1. Tooltips in ZH and EN",
      "Assert-True (([string]$el['CopyPromptBtn'].ToolTip).Contains('交接指令')) 'tipCopyPrompt zh'",
      "Assert-True (([string]$el['CopyBriefBtn'].ToolTip).Contains('实时事实简报')) 'tipCopyBrief zh'",
      "Assert-True (([string]$el['CopyCompactBtn'].ToolTip).Contains('/compact')) 'tipCopyCompact zh'",
      "Assert-True (([string]$el['KeepaliveMinusBtn'].ToolTip).Contains('减少')) 'tipKeepMinus zh'",
      "Assert-True (([string]$el['KeepalivePlusBtn'].ToolTip).Contains('增加')) 'tipKeepPlus zh'",
      "Assert-Eq ([string]$el['ActiveConvSubtitle'].ToolTip) '跟随：Alpha Very Long Title' 'subtitle tip zh'",
      "$state.Lang = 'en'; Apply-StaticThemeAndLang $true; Update-ActiveConvVisuals $true",
      "Assert-True (([string]$el['CopyPromptBtn'].ToolTip).Contains('4-section')) 'tipCopyPrompt en'",
      "Assert-True (([string]$el['CopyBriefBtn'].ToolTip).Contains('Markdown')) 'tipCopyBrief en'",
      "Assert-True (([string]$el['KeepaliveMinusBtn'].ToolTip).Contains('Decrease')) 'tipKeepMinus en'",
      "Assert-True (([string]$el['KeepalivePlusBtn'].ToolTip).Contains('Increase')) 'tipKeepPlus en'",
      "Assert-Eq ([string]$el['ActiveConvSubtitle'].ToolTip) 'Following: Alpha Very Long Title' 'subtitle tip en'",
      "$state.Lang = 'zh'; Apply-StaticThemeAndLang $true; Update-ActiveConvVisuals $true",
      "# 2. New server: Prompt (with immediate busy + collapse guard), Brief, Compact",
      "Set-Scenario 'normal'",
      "$state.Expanded = $true",
      "Click-Btn 'CopyPromptBtn'",
      "Assert-True $state.CopyPending 'CopyPrompt enters pending'",
      "Assert-Eq ([string]$el['CopyPromptBtn'].Content) '生成中…' 'CopyPrompt shows busy immediately'",
      "# Verify collapse blocked while pending",
      "$collapseTimer.Stop(); Schedule-CollapseIfPointerOutside",
      "Assert-True (-not $collapseTimer.IsEnabled) 'collapse timer blocked while copy pending'",
      "Pump-Until { -not $state.CopyPending } 4000",
      "Assert-Eq $script:clipBuf '宝宝，四节交接单 conv-alpha-1' 'CopyPrompt copies server handoffPrompt.zh'",
      "Assert-Eq ([string]$el['CopyPromptBtn'].Content) '✓ 已复制' 'CopyPrompt flashes copied'",
      "Click-Btn 'CopyBriefBtn'",
      "Pump-Until { -not $state.CopyPending } 4000",
      "Assert-Eq $script:clipBuf \"# Live Brief conv-alpha-1`n- cache warm\" 'CopyBrief copies full markdown'",
      "Assert-Eq ([string]$el['CopyBriefBtn'].Content) '✓ 已复制' 'CopyBrief flashes copied'",
      "Click-Btn 'CopyCompactBtn'",
      "Pump-Until { -not $state.CopyPending } 4000",
      "Assert-Eq $script:clipBuf '/compact 保留 conv-alpha-1' 'CopyCompact copies compactCommand.zh'",
      "Assert-Eq ([string]$el['CopyCompactBtn'].Content) '✓ 已复制' 'CopyCompact flashes copied'",
      "# 3. Legacy server (no handoffPrompt field) -> compat prompt + 已复制简版 + unknown git honest",
      "Set-Scenario 'legacy'",
      "Click-Btn 'CopyPromptBtn'",
      "Pump-Until { -not $state.CopyPending } 4000",
      "Assert-Eq ([string]$el['CopyPromptBtn'].Content) '✓ 已复制简版' 'legacy server flashes compat'",
      "Assert-True ($script:clipBuf.Contains('Git HEAD：未知（脏条目：未知）')) 'legacy compat shows unknown git honestly'",
      "Assert-True ($script:clipBuf.Contains('``src/a`b.js``')) 'legacy compat wraps backtick path safely'",
      "# 4. Empty handoffPrompt present -> error, preserves clipboard (no markdown fallback)",
      "Set-Scenario 'empty_prompt'",
      "$script:clipBuf = 'KEEP_ME_EMPTY'",
      "Click-Btn 'CopyPromptBtn'",
      "Pump-Until { -not $state.CopyPending } 4000",
      "Assert-Eq ([string]$el['CopyPromptBtn'].Content) '请求失败' 'empty handoffPrompt flashes req failed'",
      "Assert-Eq $script:clipBuf 'KEEP_ME_EMPTY' 'empty handoffPrompt preserves clipboard'",
      "# 5. Slow response (>2.5s at 2700ms, within 12s deadline) succeeds",
      "Set-Scenario 'slow_2700'",
      "Click-Btn 'CopyPromptBtn'",
      "Pump-Until { -not $state.CopyPending } 6000",
      "Assert-Eq $script:clipBuf '宝宝，慢响应成功 conv-alpha-1' 'slow 2.7s response succeeds'",
      "# 6. UI deadline timeout + late response ignored + retry succeeds",
      "Set-Scenario 'timeout_1300'",
      "$script:copyDeadlineMs = 550",
      "$script:clipBuf = 'KEEP_ME_TIMEOUT'",
      "Click-Btn 'CopyPromptBtn'",
      "Pump-Until { -not $state.CopyPending } 2500",
      "Assert-Eq ([string]$el['CopyPromptBtn'].Content) '请求超时' 'Prompt deadline timeout flashes timed out'",
      "Assert-Eq $script:clipBuf 'KEEP_ME_TIMEOUT' 'Prompt timeout preserves clipboard'",
      "Pump-Wait 950",
      "Assert-Eq $script:clipBuf 'KEEP_ME_TIMEOUT' 'late Prompt arrival after timeout must not clobber clipboard'",
      "# Compact timeout falls back to generic & drops late response",
      "$script:clipBuf = 'KEEP_ME_COMPACT_TO'",
      "Click-Btn 'CopyCompactBtn'",
      "Pump-Until { -not $state.CopyPending } 2500",
      "Assert-Eq ([string]$el['CopyCompactBtn'].Content) '✓ 已复制通用' 'Compact timeout falls back to generic'",
      "Assert-True ($script:clipBuf.StartsWith('/compact 保留当前任务目标')) 'Compact timeout copied generic'",
      "Pump-Wait 950",
      "Assert-True (-not $script:clipBuf.Contains('LATE_MUST_NOT_APPLY')) 'late Compact response after timeout dropped'",
      "$script:copyDeadlineMs = 12000",
      "# 7. Cross-button out-of-order: slow Prompt then fast Brief -> Brief wins, late Prompt dropped",
      "Set-Scenario 'cross_btn_race'",
      "Click-Btn 'CopyPromptBtn'",
      "Pump-Wait 60",
      "Click-Btn 'CopyBriefBtn'",
      "Pump-Until { -not $state.CopyPending } 3000",
      "Assert-Eq $script:clipBuf '# Winner Brief conv-alpha-1' 'fast Brief wins'",
      "Pump-Wait 800",
      "Assert-Eq $script:clipBuf '# Winner Brief conv-alpha-1' 'late Prompt from cross-button race dropped'",
      "# 8. A -> B -> A target epoch guard: late A response dropped",
      "Set-Scenario 'delayed_500'",
      "$script:clipBuf = 'KEEP_ME_ABA'",
      "Click-Btn 'CopyPromptBtn'",
      "Pump-Wait 50",
      "Apply-IslandSnapshotJson '{\"ok\":true,\"activeConversationId\":\"conv-beta-2\",\"activeConversationTitle\":\"Beta\"}'",
      "Apply-IslandSnapshotJson '{\"ok\":true,\"activeConversationId\":\"conv-alpha-1\",\"activeConversationTitle\":\"Alpha\"}'",
      "Assert-True (-not $state.CopyPending) 'A->B->A cancels pending copy op'",
      "Pump-Wait 650",
      "Assert-Eq $script:clipBuf 'KEEP_ME_ABA' 'A->B->A late response must not overwrite clipboard'",
      "# 9. A -> unbound clears target, cancels in-flight, Prompt says No Session, Compact copies generic",
      "Set-Scenario 'delayed_500'",
      "$script:clipBuf = 'KEEP_ME_UNBOUND'",
      "Click-Btn 'CopyPromptBtn'",
      "Pump-Wait 50",
      "Apply-IslandSnapshotJson '{\"ok\":true,\"activeConversationId\":\"\",\"activeConversationTitle\":\"\"}'",
      "Assert-Eq (Resolve-TargetConvId) '' 'authoritative empty activeConversationId clears target'",
      "Assert-True (-not $state.CopyPending) 'A->unbound cancels pending copy op'",
      "Pump-Wait 650",
      "Assert-Eq $script:clipBuf 'KEEP_ME_UNBOUND' 'late A response after unbound dropped'",
      "Click-Btn 'CopyPromptBtn'",
      "Assert-Eq ([string]$el['CopyPromptBtn'].Content) '暂无会话' 'Prompt with no session shows No Session'",
      "Assert-Eq $script:clipBuf 'KEEP_ME_UNBOUND' 'No Session preserves clipboard'",
      "Click-Btn 'CopyCompactBtn'",
      "Assert-Eq ([string]$el['CopyCompactBtn'].Content) '✓ 已复制通用' 'Compact with no session copies local generic'",
      "Assert-True ($script:clipBuf.StartsWith('/compact 保留当前任务目标')) 'Compact unbound copied generic'",
      "# 10. Clipboard busy & retry",
      "Apply-IslandSnapshotJson '{\"ok\":true,\"activeConversationId\":\"conv-alpha-1\",\"activeConversationTitle\":\"Alpha\"}'",
      "Set-Scenario 'normal'",
      "$script:clipBuf = 'KEEP_ME_BUSY'",
      "$script:clipBusy = $true",
      "Click-Btn 'CopyPromptBtn'",
      "Pump-Until { -not $state.CopyPending } 4000",
      "Assert-Eq ([string]$el['CopyPromptBtn'].Content) '剪贴板忙' 'clipboard busy flashes Clip Busy'",
      "Assert-Eq $script:clipBuf 'KEEP_ME_BUSY' 'clipboard busy preserves existing clipboard'",
      "$script:clipBusy = $false",
      "Click-Btn 'CopyPromptBtn'",
      "Pump-Until { -not $state.CopyPending } 4000",
      "Assert-Eq ([string]$el['CopyPromptBtn'].Content) '✓ 已复制' 'retry after clipboard unlock succeeds'",
      "Assert-Eq $script:clipBuf '宝宝，四节交接单 conv-alpha-1' 'retry writes server prompt'",
      "$netClient.Stop()",
      "$spring.Dispose()",
      "try { $singleMutex.ReleaseMutex() } catch {}",
      "try { $singleMutex.Dispose() } catch {}",
      "Write-Output 'WPF_SYNC_ALL_OK'",
      "'@",
      "$tmpPs = Join-Path ([System.IO.Path]::GetTempPath()) ('agy-island-sync-' + [Guid]::NewGuid().ToString('N') + '.ps1')",
      "try {",
      "  [System.IO.File]::WriteAllText($tmpPs, ($headless + \"`r`n\" + $testTail), (New-Object System.Text.UTF8Encoding($true)))",
      "  & $tmpPs",
      "} finally { Remove-Item -Force -ErrorAction SilentlyContinue $tmpPs }"
    ].join("\n");

    const out = await new Promise((resolve, reject) => {
      execFile(
        "powershell.exe",
        ["-NoProfile", "-NonInteractive", "-Command", runtimeHarness],
        {
          encoding: "utf8",
          windowsHide: true,
          timeout: 30000,
          env: {
            ...process.env,
            TARGET_PS1: POPOUT_ISLAND_WIN_SCRIPT,
            AGY_DART_ISLAND_API_BASE: mockBase,
            AGY_DART_ISLAND_TOKEN: "tok-wpf-sync",
            AGY_DART_ISLAND_DEMO: "0"
          }
        },
        (err, stdout, stderr) => {
          if (err) {
            reject(new Error(`${err.message}\nSTDOUT:\n${stdout}\nSTDERR:\n${stderr}`));
            return;
          }
          resolve(String(stdout || ""));
        }
      );
    });

    assert.ok(out.includes("WPF_SYNC_ALL_OK"), `WPF sync test did not report WPF_SYNC_ALL_OK, got:\n${out}`);
    const promptReq = seenHandoffReqs.find((r) => r.scenario === "normal" && r.body.includeHandoffPrompt === true);
    assert.ok(promptReq, "Mock must observe CopyPromptBtn POST with includeHandoffPrompt:true");
    assert.equal(promptReq.body.mode, "agent");
    assert.equal(promptReq.body.conversationId, "conv-alpha-1");
    assert.equal(promptReq.body.conversationConfirmed, true);

    const briefReq = seenHandoffReqs.find((r) => r.scenario === "normal" && r.body.mode === "full");
    assert.ok(briefReq, "Mock must observe CopyBriefBtn POST with mode:'full'");
    assert.equal(briefReq.body.includeHandoffPrompt, undefined);
    assert.equal(briefReq.body.conversationId, "conv-alpha-1");

    const compactReq = seenHandoffReqs.find((r) => r.scenario === "normal" && r.body.mode === "agent" && r.body.includeHandoffPrompt === undefined);
    assert.ok(compactReq, "Mock must observe CopyCompactBtn POST with mode:'agent' and no includeHandoffPrompt");
    assert.equal(compactReq.body.conversationId, "conv-alpha-1");
  } finally {
    await new Promise((resolve) => mockServer.close(resolve));
  }
});
