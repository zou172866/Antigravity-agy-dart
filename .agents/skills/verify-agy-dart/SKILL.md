---
name: verify-agy-dart
description: "Self-contained pure-Go verification skill for agy-dart: compiles ./cmd/agy-dart in an isolated temp directory and drives real stdio JSON-RPC MCP servers (agy-dart mcp fast, agy-dart mcp context), lifecycle hooks and cli-filter, sidecar HTTP + real Chromium/Edge CDP dashboard UI (Standalone and SidecarApp), cross-platform real-computer desktop E2E (playwright-cli + cua-driver CLI with zero-dependency Go fallbacks), Windows native Dynamic Island E2E, audit/installer commands, and invariant checks with strict HOME/USERPROFILE/DB/config isolation."
---

# Verify `agy-dart`

Use this skill to verify `agy-dart` end-to-end against real compiled `agy-dart` MCP servers, lifecycle hooks, `cli-filter`, sidecar HTTP modes, real-browser dashboard UI, cross-platform desktop E2E (visible browser + native companion island), and CLI audit/installer commands without touching live user state.

## Never

- **Never** run verification without simultaneously isolating `HOME`, `USERPROFILE`, `AGY_DART_DB_PATH`, `AGY_DART_CONFIG_PATH`, and `AGY_DART_ISLAND_MUTEX_SUFFIX` inside a fresh temporary directory (and stripping inherited `ANTIGRAVITY_*`, `AGY_DART_*`, `AGY_FAST_*`, `SIDECAR_*`, `CONVERSATION_ID`, and `PORT`). Without full isolation, `agy-dart` reads and mutates `~/.agy-dart/` (including cache and `context.db`), `~/.agy-dart/config.json`, or `~/.gemini/`.
- **Never** launch Chromium/Chrome/Edge against a user profile; always pass `--user-data-dir=<TMP_DIR>/browser-profile` (or `--profile=<TMP_DIR>/pwcli-profile` with `playwright-cli`).
- **Never** mutate `~/.agy-dart/` (including cache), `~/.gemini/`, running Antigravity/IDE windows, or the main repository checkout during verification.
- **Never** write evidence files inside a git-tracked directory; always pass an explicit `--evidence-dir` outside the repo (or in an untracked evidence folder).
- **Never** kill processes by image name (`agy-dart.exe`, `agy-dart`, `chrome.exe`, `msedge.exe`). Only terminate PIDs spawned by the current verification run.
- **Never** enable `cua-driver` autostart or leave a daemon running if this verification run started it; always check `cua-driver status` first and run `cua-driver stop` only when this run started `cua-driver serve`.
- **Never** overwrite or discard the maintainer's clipboard contents without snapshotting and restoring them (`clipboard_guard`), and pass `--no-clipboard` / `--no-foreground` when running alongside active user input.
- **Never** relax assertions or skip `stderr === 0 bytes` / `<= 8,800 B` UTF-8 wire-cap / browser console & HTTP error checks / PNG blank-or-blurry quality checks to make a run pass.

## Launch

`agy-dart` compiles to a single `CGO_ENABLED=0` Go binary (`./cmd/agy-dart`) exposing stdio JSON-RPC MCP servers (`agy-dart mcp fast`, `agy-dart mcp context`), lifecycle hooks (`agy-dart hook <event>`), `cli-filter`, HTTP/UI sidecar (`agy-dart sidecar`), Windows native Dynamic Island (`agy-dart island`), and CLI audit/installer subcommands.

### Backend / MCP / CLI Launch

1. Create an isolated temporary directory `TMP_DIR` (for example via `os.MkdirTemp("", "agy-verify-*")`).
2. Build the binary into `TMP_DIR`: `CGO_ENABLED=0 go build -ldflags="-s -w" -o <TMP_DIR>/agy-dart(.exe) ./cmd/agy-dart`.
3. Set isolated environment variables for every child process (after stripping `ANTIGRAVITY_*`, `AGY_DART_*`, `AGY_FAST_*`, `SIDECAR_*`, `CONVERSATION_ID`, and `PORT`):
   - `HOME=<TMP_DIR>/home`
   - `USERPROFILE=<TMP_DIR>/home`
   - `AGY_DART_DB_PATH=<TMP_DIR>/context.db`
   - `AGY_DART_CONFIG_PATH=<TMP_DIR>/config.json`
   - `AGY_DART_ISLAND_MUTEX_SUFFIX=e2e_<unique>` (desktop E2E runs)
   - `AGY_DART_ISLAND_LOG_PATH=<TMP_DIR>/island-crash.log` (desktop E2E runs)
4. Write `<TMP_DIR>/config.json` with `{"dbPath":"<TMP_DIR>/context.db"}` and seed `<TMP_DIR>/fixture/` containing `sample.js`, `sample.md`, `AGENTS.md`, and `big.log`.
5. Spawn `<TMP_DIR>/agy-dart mcp fast` and `<TMP_DIR>/agy-dart mcp context` over stdio NDJSON.
6. Readiness: send `initialize` (`protocolVersion: "2024-11-05"`), wait for the JSON-RPC `result` containing `serverInfo`, then send `notifications/initialized` and `tools/list`. Readiness is confirmed only when `tools/list` returns the sorted expected tool names and `stderr` remains `0` bytes.

### Sidecar Dashboard UI + Browser Launch

1. Seed `<TMP_DIR>/VerifyPrivateWorkspace/sample.md` (containing `agyDartVerifyToken`) into `<TMP_DIR>/context.db` via `agy-dart mcp context` (`ctx_index`).
2. Start `<TMP_DIR>/agy-dart sidecar` with isolated env plus `PORT=0`, `AGY_DART_DISABLE_LIVENESS_GUARD=1`, and `AGY_DART_DISABLE_POPOUT_SPAWN=1` (for SidecarApp mode, additionally set all four of `ANTIGRAVITY_LS_ADDRESS`, `ANTIGRAVITY_CSRF_TOKEN`, `ANTIGRAVITY_SIDECAR_WEB_PORT=0`, `ANTIGRAVITY_SIDECAR_UI_TOKEN=<token>`). Capture the printed `http://127.0.0.1:<port>` listen URL and track the server PID.
3. Launch Chromium/Chrome/Edge with `--headless=new --disable-gpu --no-first-run --no-default-browser-check --remote-debugging-port=0 --user-data-dir=<TMP_DIR>/browser-profile --window-size=1280,800 about:blank` and track the browser PID.
4. Read the actual CDP port from `<TMP_DIR>/browser-profile/DevToolsActivePort` (or `DevTools listening on ws://...` on stderr) and navigate via CDP `Page.navigate` to `http://127.0.0.1:<port>/` (or `/?token=<token>` in SidecarApp mode).
5. Readiness: do not treat an open TCP port as ready. Confirm `document.readyState === 'complete'`, `.shell` exists, `html[data-theme]` and `html[data-palette]` are set, `meta[name="agy-dart-token"]` is present, `#dashboard-version` starts with `v`, `typeof window.apiFetch === 'function'`, `#last-updated-text` is neither `'Updating...'` nor `'更新中...'`, and `#doctor-status` is non-empty and `!== '--'`.

### Cross-Platform Real-Computer Desktop E2E Launch (`scripts/desktope2e`)

1. Run from the `agy-dart` repository root:
   ```powershell
   go run ./.agents/skills/verify-agy-dart/scripts/desktope2e --evidence-dir <absolute-evidence-dir> [flags]
   ```
2. The driver compiles `./cmd/agy-dart` into `TMP_DIR`, probes OS/arch, interactive display/Session 0 availability, monitors (`EnumDisplayMonitors` on Windows), system Chrome/Edge, `playwright-cli`, and `cua-driver`.
3. If `cua-driver` is active in `--desktop-driver auto|cua` mode and stopped at start, it spawns `cua-driver serve --no-overlay` detached and remembers to run `cua-driver stop` during cleanup.
4. It runs the fake-HOME `install` -> generated manifest command execution -> `doctor` -> `uninstall` lifecycle, then starts an isolated `agy-dart sidecar` **without** `AGY_DART_DISABLE_POPOUT_SPAWN=1`, drives the visible browser dashboard, triggers real `POST /api/popout {"action":"open"}`, verifies the native Windows Dynamic Island (or non-Windows exit code `2` / popout contract), validates all screenshots with pure-Go blank/blurry checks, and builds a 2-column contact sheet PNG.

## Doctor

Run these read-only checks whenever anything looks wrong or before driving a full run:

1. Verify Go toolchain: `go version`, and confirm formatting/vet/tests: `gofmt -l .agents/skills cmd internal embed.go embed_test.go`, `CGO_ENABLED=0 go vet ./...`, `CGO_ENABLED=0 go test -count=1 ./...`.
2. With isolated `HOME`, `USERPROFILE`, `AGY_DART_DB_PATH`, and `AGY_DART_CONFIG_PATH`:
   - `agy-dart version` (exit 0, 0 B stderr).
   - `agy-dart audit prefix-budget --json`.
   - `agy-dart audit cache --workspace . --no-live --json`.
   - Over stdio JSON-RPC to `agy-dart mcp context`, call `ctx_doctor` and assert `dbPath` resolves inside `TMP_DIR` (never `~/.agy-dart/context.db`).
3. For UI and desktop E2E runs, verify readiness:
   - Sidecar target URL (`http://127.0.0.1:<port>/`) responds `200`.
   - Target page mounts `.shell` + `html[data-theme]` + `#dashboard-version` (not blank or error page).
   - Running binary and browser profile resolve inside `TMP_DIR` (never user's browser profile).
   - Optional desktop tools: `cua-driver status` (record initial state before serving) and `playwright-cli --version` if using Tier 1.

## Drive

For ad-hoc interactive browser/desktop debugging, manual visual proof layouts, or extending E2E drivers, load [DESKTOP-PLAYBOOK.md](./DESKTOP-PLAYBOOK.md) (skip it for routine fixed regressions).

Follow [features/index.md](./features/index.md) for baseline preconditions, conventions, and per-feature driving steps:

- [MCP Fast Server (`agy-dart mcp fast`)](./features/mcp-fast.md) — Four tools, qualified symbol selection and deduplication, escaped-size overflow archives, partial captures and the 8,800 B wire budget.
- [MCP Context Server (`agy-dart mcp context`)](./features/mcp-context.md) — Eight tools, signed output balance, legacy calls, Swarm usage, cross-slot recovery, timestamp-aware purge and diagnostics resource delivery.
- [Lifecycle Hooks and CLI Filter](./features/lifecycle-hooks.md) — Five hooks and CLI filter, downstream summary limits, strict named paths, missing PowerShell reads, Swarm identity, native forwarding and zero-SQLite paths.
- [Invariants, Sidecar, and Installer](./features/invariants-and-packaging.md) — Build and audit checks, sidecar guards, manual-only quota, nullable output migration, Memory Bank lock reclaim and isolated installation.
- [Sidecar Dashboard UI](./features/sidecar-dashboard-ui.md) — Headless Chromium, handoff isolation across conversation and app scopes, manual quota controls and diagnostic window fallback.
- [MCP App Diagnostics UI](./features/mcp-app-diagnostics-ui.md) — Live MCP resource delivery, signed balance and host message validation. Interactive iframe rendering is `verified-unreachable` without an external MCP App host.
- [Cross-Platform Desktop E2E](./features/desktop-e2e.md) — Installed commands including the optional native `hook pre-tool-use` probe, visible browser checks, screenshots and telemetry.
- [Windows Dynamic Island Desktop E2E](./features/windows-dynamic-island.md) — Native launch, temporary focus expansion, streaming quota snapshots, reset behavior, SSE repaint, menu, clipboard, lifecycle and themes.
- [Cross-Surface Journey](./features/cross-surface-journey.md) — Install, dashboard, hook telemetry, Windows island and cleanup, with separate API, unit and formal evidence for cross-surface claims.

Run the Go helpers from the repository root so both drivers resolve their local `scripts/fixture` package and the UI driver resolves `scripts/browser`. Keep the generated fixtures disposable. `drive-verify.go` seeds output events after verifying the database path. `drive-ui.go` seeds a private workspace, checkpoint and transcript before launching the sidecar.

### Driver Tier Order

- **Headless UI / Protocol Verification**: `scripts/drive-verify.go` and `scripts/drive-ui.go` (zero-dependency pure-Go stdio + headless Chromium CDP).
- **Real-Computer Desktop E2E (`scripts/desktope2e`)**:
  - **Tier 1 (Preferred when installed)**: `playwright-cli` (`@playwright/cli` headed browser against system Edge/Chrome with `--profile=<TMP_DIR>/pwcli-profile`) + `cua-driver` CLI (`status` -> on-demand `serve --no-overlay` -> `list_windows` / `debug_window_info` / `double_click` / `right_click` / `set_window_frame` -> `stop` if started).
  - **Tier 2 (Zero-Dependency Maintainer Fallback)**: pure-Go built-in visible Chromium/Edge CDP driver + pure-Go Win32/OS window, neutral-backdrop `BitBlt(SRCCOPY|CAPTUREBLT)` capture, clipboard guard, PNG blank/blurry inspector, and 2-column contact sheet renderer (`CGO_ENABLED=0`).
  - **Install Recommendations**: Maintainers who do not have `playwright-cli` or `cua-driver` installed are recommended to install them for full Tier 1 fidelity (while Tier 2 fallback still runs automatically and records missing tools in `recommendations` plus stderr notes):
    - `playwright-cli`: `PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD=1 npm install -g @playwright/cli` (macOS/Linux/Windows; reuses system Chrome/Edge without downloading extra browsers).
    - `cua-driver`: install `cua-driver` from `https://github.com/trycua/cua` (macOS/Linux/Windows; keep strictly on-demand, do not enable autostart).
- **Missing Display / Platform Limits**: Report `verified-unreachable` with the exact unmet precondition (for example headless SSH/CI without `DISPLAY`/`WAYLAND_DISPLAY`, Windows Session 0, missing prebuilt `agy-dart-hook.exe`, or non-Windows host for Windows native island GUI).

Target selection rules (browser):
- **Positive markers**: `type === "page"`, URL starts with `http://127.0.0.1:<port>/`, DOM has `.shell`, `meta[name="agy-dart-token"]`, and `html[data-theme]`.
- **Negative markers**: skip `devtools://`, `chrome-extension://`, `edge://`, `chrome://`, and unnavigated `about:blank` once navigated.

## Evidence

Every verification run must produce concrete evidence in `--evidence-dir` (outside git):

- Backend (`drive-verify.go`): JSON proofs (`<prefix>--version.json`, `--mcp-fast.json`, `--mcp-context.json`, `--lifecycle-hooks.json`, `--sidecar.json`, `--cli-audit-installer.json`, `--summary.json`) recording requests, responses, exit code, `stderrByteLength === 0`, and `maxWireBytes <= 8800`.
- Headless UI (`drive-ui.go`): `<prefix>--ui-before-action.png`, `<prefix>--ui-before-aria.txt`, `<prefix>--ui-appearance-menu.png`, `<prefix>--ui-after-action.png`, `<prefix>--ui-after-aria.txt`, `<prefix>--ui-popout.png`, and `<prefix>--ui-runtime.json`.
- Real-Computer Desktop E2E (`scripts/desktope2e`): `<prefix>--desktop-e2e.json` (`ok`, `env`, `drivers`, `window_bounds`, `steps`, `screenshots`, `clipboard_guard`, `focus_guard`, `cleanup`), `<prefix>--browser-*.png`, `<prefix>--browser-*-aria.txt`, `<prefix>--island-*.png` (captured over a neutral solid-gray backdrop to prevent desktop wallpaper/window leakage), and `<prefix>--contact-sheet.png` (2-column contact sheet).
- Confirm all evidence files remain in `--evidence-dir` after cleanup completes.
- Always open and visually inspect captured PNGs (never rely solely on JSON metrics or ARIA snapshots), choosing task-matched proof layouts (before/after comparison, contact sheet, numbered sequence, or ROI zoom) per [DESKTOP-PLAYBOOK.md](./DESKTOP-PLAYBOOK.md).

Use `calls.qualifiedSymbols`, `calls.outputBalances` and the hook decision pairs for backend evidence. Inspect `handoff_isolation` in the UI runtime report for the positive, isolated and aggregate controls. Record manual quota, model checks and external host availability separately. The Cross-Surface Journey tracks the D1–D6 regression checks separately from smoke coverage.

## Cleanup

1. Terminate only the child PIDs (sidecar, MCP, browser, island via sidecar orphan exit) spawned during the verification run.
2. Close any `playwright-cli` session (`playwright-cli -s=<session> close`) and run `cua-driver stop` **only** if this run started the daemon.
3. Remove `TMP_DIR` recursively (`os.RemoveAll(tmpDir)`), including browser profiles and temporary theme dumps.
4. Do **not** remove `--evidence-dir` or any files inside it.

## Helpers

Run all zero-dependency Go stdlib drivers from the `agy-dart` repository root:

```powershell
go run .agents/skills/verify-agy-dart/scripts/drive-verify.go --evidence-dir <absolute-evidence-dir>
go run .agents/skills/verify-agy-dart/scripts/drive-ui.go --evidence-dir <absolute-evidence-dir>
go run ./.agents/skills/verify-agy-dart/scripts/desktope2e --evidence-dir <absolute-evidence-dir>
```

Common flags:
- `--workspace <path>`: `agy-dart` repo root to test (defaults to the current working directory).
- `--prefix <label>`: filename prefix for saved evidence files (`verify` for `drive-verify`/`drive-ui`, `desktop-e2e` for `desktope2e`).
- `--browser <path>` (`drive-ui.go` & `desktope2e`): explicit Chromium/Chrome/Edge executable.
- `--bin <path>` (`drive-ui.go` & `desktope2e`): optional prebuilt `agy-dart` binary.

Additional `desktope2e` flags:
- `--hook-fast-bin <path>`: optional prebuilt `agy-dart-hook.exe` to probe.
- `--browser-driver auto|playwright-cli|builtin` (default `auto`).
- `--playwright-cli <path>`: optional explicit `playwright-cli` executable.
- `--desktop-driver auto|cua|builtin` (default `auto`).
- `--cua-driver <path>`: optional explicit `cua-driver` executable.
- `--monitor auto|primary|secondary` (default `auto`: selects non-primary monitor if available).
- `--window-pos <x,y>`: optional explicit browser window pixel origin override.
- `--no-foreground`: skip brief-foreground steps (such as Win32 `#32768` popup menu tracking), marking them `skipped-by-flag`.
- `--no-clipboard`: skip clipboard write verification step, marking it `skipped-by-flag`.
- `--check-features`: validate `SKILL.md`, `MAINTAINING.md`, `DESKTOP-PLAYBOOK.md`, `features/index.md` bidirectional links, 4-H2 feature structure, file-size budget, and absence of hardcoded machine-specific paths without needing `--evidence-dir` or external tools.

Standalone visual proof flags (no `--evidence-dir` or full E2E run required; print indented JSON to stdout and exit `0` on pass or non-zero on failure; see [DESKTOP-PLAYBOOK.md](./DESKTOP-PLAYBOOK.md)):
- `--inspect-png <path1[,path2,...]>` (optional positional paths, `--min-std` default `1.5`, `--min-p99` default `8.0`): pure-Go blank/blurry check.
- `--compare-png <before.png,after.png>` / `--compare-spec <spec.json>` (requires `--out <png>`; optional `--title`, `--before-label`, `--after-label`, `--width`, `--scale`, `--no-browser`): side-by-side comparison with pixel diff stats (2x HiDPI browser sheet with pure-Go fallback).
- `--roi-crop <src.png:x,y,w,h>` / `--roi-spec <spec.json>` (requires `--out <png>`; optional `--title`, `--cols`, `--width`, `--scale`, `--no-browser`, `--caption`, `--badge`, `--tone`): fractional ROI cropped zoom sheet with pixel coordinates and status badge.
- `--grid-spec <spec.json>` (requires `--out <png>`; optional `--title`, `--cols`, `--width`, `--scale`, `--no-browser`): multi-column contact sheet (array or object spec).
- `--backdrop-capture` (Windows only; requires `--out <png>` and `--pid <int>` or `--window-class <string>`; optional `--pad` default `16`, `--bg` default `808080`, `--min-std`, `--min-p99`): capture a visible window over a non-activating solid neutral backdrop.

## Maintaining

Whenever `agy-dart` changes routes, tools, hooks, UI handles, or island behavior, follow the self-contained maintenance loop in [MAINTAINING.md](./MAINTAINING.md) and run:

```powershell
go run ./.agents/skills/verify-agy-dart/scripts/desktope2e --check-features
```
