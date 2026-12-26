# Sidecar Dashboard UI (`sidecars/dashboard/`)

`agy-dart sidecar` serves an embedded Preact + TypeScript Context Inspector and Dynamic Island web dashboard (`sidecars/dashboard/index.html` and `/ui/*`) in both Standalone HTTP mode (with `/api/island-stream` SSE) and SidecarApp iframe mode (no SSE; serves `/_sidecar/*` HostRPC instead), backed by authenticated `/api/*` JSON endpoints under a strict CSP (`script-src 'self'` and `style-src 'self'`, zero inline `on*=` attributes).

## Sub-features

- `ui-standalone-load`: Serves `GET /` (`200`), `/preload.js`, and `/ui/*` (`styles.css`, `theme-init.js`, `popout-worker.js`, `favicon.svg`, `app.js`), injects `<meta name="agy-dart-version">` and `<meta name="agy-dart-token">`, and hydrates `#dashboard-version`, `#doctor-status`, and `#last-updated-text` via `/api/stats`, `/api/doctor`, `/api/cache-diag`, `/api/watchdog`, and `/api/resume`.
- `ui-sidecar-app-auth`: Serves `GET /` (all `GET` and `/preload.js` exempt from token checks; `/?token=<uiToken>` supplies the token client-side to `window.apiFetch` for `X-Sidecar-Token` on `POST /api/*`, without `X-Frame-Options: DENY` and without `/api/island-stream` SSE). `drive-ui.go` checks authenticated stats (200), missing-token rejection (401) and the absent SSE route (404).
- `ui-language-toggle`: Toggles `#lang-zh-btn` (`中文`) and `#lang-en-btn` (`EN`), updating `localStorage['agy-dart-ui-lang']`, `.is-active`, and `[data-i18n="appTitle"]` / reactive labels.
- `ui-appearance-menu`: Opens `#appearance-menu-btn`, selects palette (`#appearance-palette-sakura`, etc.) and theme (`#appearance-theme-mocha`, etc.), and updates `html[data-palette]` and `html[data-theme]`.
- `ui-section-jump-nav`: Clicks section chips (`[data-nav-target="gates-health-accordion"]`), sets `aria-current="true"`, expands target `<details>`, and scrolls into view.
- `ui-lifecycle-gate-toggles`: Clicks `#toggle-cli-filter-btn` / `#toggle-read-dedup-btn`, calling `POST /api/cli-filter` / `POST /api/read-dedup` and flipping `data-enabled`.
- `ui-ttl-reset` — The Topbar reset button sends `resetTtlKeepalive` to clear the used count. Follow global sends `resetTtlKeepaliveOverride` to drop the custom override. Both use `POST /api/watchdog/action`.
- `ui-handoff-drawer`: Opens `#kv-handoff-btn`, populates `#kv-handoff-preview` via `POST /api/handoff`, and closes via `#kv-handoff-close-btn`.
- `ui-local-search`: Enters a query into `#search-input` and clicks Search (`#search-submit-btn` / `[data-testid="search-submit"]`) to trigger `POST /api/search` and update `#search-results`.
- `ui-source-chunks`: Switches to lifetime scope (`#scope-lifetime-btn`) and clicks a seeded source row (`#sources-list button.source-row.is-clickable[data-source-id]`) to trigger `POST /api/source-chunks` and render chunk previews in `#search-results`.
- `ui-frameless-popout`: Navigates to `/?popout=1&frameless=1`, mounting `#island-capsule-bar` and `#island-frameless-strip` (`html[data-popout="1"][data-frameless="1"]`) with zero console/HTTP errors.

## How to get to it (user POV)

- Run `agy-dart sidecar` (Standalone mode; `PORT=0`, `AGY_DART_DISABLE_LIVENESS_GUARD=1`, `AGY_DART_DISABLE_POPOUT_SPAWN=1`) and open the printed `http://127.0.0.1:<port>/` URL in Chromium/Chrome/Edge.
- In SidecarApp mode (embedded inside the host pane), open `http://127.0.0.1:<port>/?token=<ANTIGRAVITY_SIDECAR_UI_TOKEN>`.
- Run `go run .agents/skills/verify-agy-dart/scripts/drive-ui.go --evidence-dir <dir>` to launch an isolated sidecar + headless Chromium CDP session automatically.

## Driving it with Pure-Go CDP (`drive-ui.go`) or Browser Tools

Preconditions:

- `<TMP_DIR>/agy-dart(.exe)` is compiled from `./cmd/agy-dart` with `CGO_ENABLED=0` and isolated `HOME`, `USERPROFILE`, `AGY_DART_DB_PATH`, and `AGY_DART_CONFIG_PATH`.
- `TMP_DIR/fixture/sample.md` containing `agyDartVerifyToken` is indexed into `<TMP_DIR>/context.db` via `agy-dart mcp context` (`ctx_index`).
- A local Chromium/Chrome/Edge binary is launched with `--headless=new --disable-gpu --no-first-run --no-default-browser-check --remote-debugging-port=0 --user-data-dir=<TMP_DIR>/browser-profile --window-size=1280,800`.
- Target selection uses positive markers (`http://127.0.0.1:<port>/`, `.shell`, `meta[name="agy-dart-token"]`, `html[data-theme]`, `#dashboard-version` starting with `v`, `typeof window.apiFetch === 'function'`) and negative markers (skip `devtools://`, `chrome-extension://`, `edge://`, `chrome://`, and unnavigated `about:blank`).

- **Preflight & readiness capture.** Verify `GET /` has zero inline `on*=` attributes and a strict `Content-Security-Policy` header (`script-src 'self'` and `style-src 'self'` without `'unsafe-inline'`). Navigate to `http://127.0.0.1:<port>/`, wait for `document.readyState === 'complete'`, `#last-updated-text !== 'Updating...'`, and non-empty `#doctor-status`, assert `.shell` computed `fontFamily` starts with `Source Han Sans CN` even when `document.body.style.fontFamily` is overridden, then save `<prefix>--ui-before-action.png` and `<prefix>--ui-before-aria.txt`.
- **Language switch.** Check initial `#lang-zh-btn.is-active` (depends on OS `navigator.language`), click the opposite language button (`#lang-en-btn` or `#lang-zh-btn`), assert `localStorage['agy-dart-ui-lang']` and `[data-i18n="appTitle"]` text change, then switch back.
- **Appearance menu.** Click `#appearance-menu-btn`, `#appearance-palette-sakura`, and `#appearance-theme-mocha`. Observable result: `html[data-palette="sakura"]` and `html[data-theme="mocha"]`.
- **Section navigation & gate toggle.** Click `[data-nav-target="gates-health-accordion"]` (`aria-current="true"`, `#gates-health-accordion[open]`), then toggle `#toggle-cli-filter-btn` twice (`data-enabled` flips and restores).
- **Handoff drawer, search & source chunks.** Click `#kv-handoff-btn`, verify `#kv-handoff-drawer` is visible and `#kv-handoff-preview` non-empty, close via `#kv-handoff-close-btn`; enter `agyDartVerifyToken` into `#search-input` and click Search (`#search-submit-btn[data-testid="search-submit"]`); switch to `#scope-lifetime-btn` and click a seeded source in `#sources-list` (`button.source-row.is-clickable[data-source-id]`) to verify `/api/source-chunks` rendering.
- **After-action, frameless popout & SidecarApp capture.** Save `<prefix>--ui-after-action.png` and `<prefix>--ui-after-aria.txt`, navigate to `/?popout=1&frameless=1` to verify `#island-capsule-bar` and `#island-frameless-strip` and save `<prefix>--ui-popout.png`, drive `http://127.0.0.1:<port>/?token=<uiToken>` in SidecarApp mode (`POST /api/stats` -> `200`), and write `<prefix>--ui-runtime.json` with console errors, exceptions, failed requests, HTTP `>= 400` responses, and interaction assertions.

- **TTL reset.** In SidecarApp the driver calls `window.apiFetch` with `{"action":"resetTtlKeepalive","conversationId":"conv-verify-ttl"}` and checks HTTP 200, `ok`, action and target. The count and override semantics are tested by `TestResetTTLKeepaliveAndOverride` in `internal/watchdog`.

## Gotchas

- Typed Preact sources live in `web/src/dashboard/`. Check `components/Topbar.tsx` and `store.ts` against `web/src/generated/api-contract.d.ts`, generated from the Go DTOs. The dashboard loads compiled assets. The browser popout does not exercise [Windows Dynamic Island](./windows-dynamic-island.md).

- Never reuse a running user Chrome/Edge profile; always pass `--user-data-dir=<TMP_DIR>/browser-profile` and kill only the spawned browser PID and sidecar PID on cleanup.
- On Chinese (`zh-CN`) OS locales, `i18n.ts` defaults to `zh` when `localStorage['agy-dart-ui-lang']` is empty; do not assume the initial UI language is English.
- The Preact dashboard displays `"Searching SQLite FTS5..."` / `"正在检索 SQLite FTS5..."` while `POST /api/search` is in flight, and `"Loading chunks for source..."` / `"正在加载该来源的分块..."` while `POST /api/source-chunks` is in flight; wait until that placeholder disappears before reading `#search-results`.
- `context/ui/diagnostics.html` is **not** served by `agy-dart sidecar` (any HTTP route for it returns `404`); it is an MCP App resource (`ui://agy-dart/diagnostics.html`).
- Additional dashboard surfaces not directly exercised by `drive-ui.go`: Dynamic Island / popout companion controls, cutoff/exemptions, safety audit card, stall watchdog/keepalive controls, savings breakdown / recent sources / purge, storage maintenance (`Compact DB` / `Prune & Vacuum`), scope switcher, update/star banners, quota refresh, remote notify, and handoff greeting/copy controls (`service.go`, `service_part2.go`, `sidecars/dashboard/index.html`).
