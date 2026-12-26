---
name: verify-agy-dart
description: "Self-contained pure-Go verification skill for agy-dart: compiles ./cmd/agy-dart in an isolated temp directory and drives real stdio JSON-RPC MCP servers (agy-dart mcp fast, agy-dart mcp context), lifecycle hooks and cli-filter, sidecar HTTP + real headless Chromium CDP dashboard UI (Standalone and SidecarApp), audit/installer commands, and invariant checks with strict HOME/USERPROFILE/DB/config isolation."
---

# Verify `agy-dart`

Use this skill to verify `agy-dart` end-to-end against real compiled `agy-dart` MCP servers, lifecycle hooks, `cli-filter`, sidecar HTTP modes, real-browser dashboard UI, and CLI audit/installer commands without touching live user state.

## Never

- **Never** run verification without simultaneously isolating `HOME`, `USERPROFILE`, `AGY_DART_DB_PATH`, and `AGY_DART_CONFIG_PATH` inside a fresh temporary directory (and stripping inherited `ANTIGRAVITY_*`, `AGY_DART_*`, `SIDECAR_*`, and `PORT`). Without full isolation, `agy-dart` reads and mutates `~/.agy-dart/` (including cache and `context.db`), `~/.agy-dart/config.json`, or `~/.gemini/`.
- **Never** launch Chromium/Chrome/Edge against a user profile; always pass `--user-data-dir=<TMP_DIR>/browser-profile`.
- **Never** mutate `~/.agy-dart/` (including cache), `~/.gemini/`, or the main repository checkout during verification.
- **Never** write evidence files inside a git-tracked directory; always pass an explicit `--evidence-dir` outside the repo (or in an untracked evidence folder).
- **Never** kill processes by image name (`agy-dart.exe`, `agy-dart`, `chrome.exe`, `msedge.exe`). Only terminate PIDs spawned by the current verification run.
- **Never** relax assertions or skip `stderr === 0 bytes` / `<= 8,800 B` UTF-8 wire-cap / browser console & HTTP error checks to make a run pass.

## Launch

`agy-dart` compiles to a single `CGO_ENABLED=0` Go binary (`./cmd/agy-dart`) exposing stdio JSON-RPC MCP servers (`agy-dart mcp fast`, `agy-dart mcp context`), lifecycle hooks (`agy-dart hook <event>`), `cli-filter`, HTTP/UI sidecar (`agy-dart sidecar`), the Windows Dynamic Island (`agy-dart island`), and CLI audit/installer subcommands.

### Backend / MCP / CLI Launch

1. Create an isolated temporary directory `TMP_DIR` (for example via `os.MkdirTemp("", "agy-verify-*")`).
2. Build the binary into `TMP_DIR`: `CGO_ENABLED=0 go build -ldflags="-s -w" -o <TMP_DIR>/agy-dart(.exe) ./cmd/agy-dart`.
3. Set isolated environment variables for every child process (after stripping `ANTIGRAVITY_*`, `AGY_DART_*`, `SIDECAR_*`, `PORT`):
   - `HOME=<TMP_DIR>/home`
   - `USERPROFILE=<TMP_DIR>/home`
   - `AGY_DART_DB_PATH=<TMP_DIR>/context.db`
   - `AGY_DART_CONFIG_PATH=<TMP_DIR>/config.json`
4. Write `<TMP_DIR>/config.json` with `{"dbPath":"<TMP_DIR>/context.db"}` and seed `<TMP_DIR>/fixture/` containing `sample.js`, `sample.md`, `AGENTS.md`, and `big.log`.
5. Spawn `<TMP_DIR>/agy-dart mcp fast` and `<TMP_DIR>/agy-dart mcp context` over stdio NDJSON.
6. Readiness: send `initialize` (`protocolVersion: "2024-11-05"`), wait for the JSON-RPC `result` containing `serverInfo`, then send `notifications/initialized` and `tools/list`. Readiness is confirmed only when `tools/list` returns the sorted expected tool names and `stderr` remains `0` bytes.

### Sidecar Dashboard UI + Browser Launch

1. Seed `<TMP_DIR>/fixture/sample.md` (containing `agyDartVerifyToken`) into `<TMP_DIR>/context.db` via `agy-dart mcp context` (`ctx_index`).
2. Start `<TMP_DIR>/agy-dart sidecar` with isolated env plus `PORT=0`, `AGY_DART_DISABLE_LIVENESS_GUARD=1`, and `AGY_DART_DISABLE_POPOUT_SPAWN=1` (for SidecarApp mode, additionally set all four of `ANTIGRAVITY_LS_ADDRESS`, `ANTIGRAVITY_CSRF_TOKEN`, `ANTIGRAVITY_SIDECAR_WEB_PORT=0`, `ANTIGRAVITY_SIDECAR_UI_TOKEN=<token>`). Capture the printed `http://127.0.0.1:<port>` listen URL and track the server PID.
3. Launch Chromium/Chrome/Edge with `--headless=new --disable-gpu --no-first-run --no-default-browser-check --remote-debugging-port=0 --user-data-dir=<TMP_DIR>/browser-profile --window-size=1280,800 about:blank` and track the browser PID.
4. Read the actual CDP port from `<TMP_DIR>/browser-profile/DevToolsActivePort` (or `DevTools listening on ws://...` on stderr) and navigate via CDP `Page.navigate` to `http://127.0.0.1:<port>/` (or `/?token=<token>` in SidecarApp mode).
5. Readiness: do not treat an open TCP port as ready. Confirm `document.readyState === 'complete'`, `.shell` exists, `html[data-theme]` and `html[data-palette]` are set, `meta[name="agy-dart-token"]` is present, `#dashboard-version` starts with `v`, `typeof window.apiFetch === 'function'`, `#last-updated-text !== 'Updating...'`, and `#doctor-status` is non-empty.

## Doctor

Run these read-only checks whenever anything looks wrong or before driving a full run:

1. Verify Go toolchain: `go version`, and confirm formatting/vet/tests: `gofmt -l .agents/skills cmd internal embed.go embed_test.go`, `CGO_ENABLED=0 go vet ./...`, `CGO_ENABLED=0 go test -count=1 ./...`.
2. With isolated `HOME`, `USERPROFILE`, `AGY_DART_DB_PATH`, and `AGY_DART_CONFIG_PATH`:
   - `agy-dart version` (exit 0, 0 B stderr).
   - `agy-dart audit prefix-budget --json`.
   - `agy-dart audit cache --workspace . --no-live --json`.
   - Over stdio JSON-RPC to `agy-dart mcp context`, call `ctx_doctor` and assert `dbPath` resolves inside `TMP_DIR` (never `~/.agy-dart/context.db`).
3. For UI runs, verify all 4 frontend readiness checks:
   - Sidecar target URL (`http://127.0.0.1:<port>/`) and CDP endpoint (`http://127.0.0.1:<cdpPort>/json/list`) respond `200`.
   - Target page mounts `.shell` + `html[data-theme]` + `#dashboard-version` (not blank or error page).
   - Running binary and `--user-data-dir` both resolve inside `TMP_DIR` (never user's browser profile).
   - Isolated `<TMP_DIR>/context.db` and `<TMP_DIR>/config.json` start from the clean fixture state.

## Drive

Follow [features/index.md](./features/index.md) for baseline preconditions, conventions, and per-feature driving steps:

- [MCP Fast Server (`agy-dart mcp fast`)](./features/mcp-fast.md): `initialize`, `tools/list` (4 sorted tools), `batch_search`, `read_slices`, `apply_edits`, `run_checks`, 0-byte `stderr`, and `<= 8,800 B` UTF-8 `tools/call` wire cap.
- [MCP Context Server (`agy-dart mcp context`)](./features/mcp-context.md): `initialize`, `tools/list` (8 sorted tools), `ctx_doctor`, `ctx_index`, `ctx_search` (including `chunk_window`), `ctx_execute`, `ctx_batch`, `ctx_resume`, `ctx_stats`, `ctx_purge`, `ui://agy-dart/diagnostics.html` resource read, 0-byte `stderr`, and `<= 8,800 B` UTF-8 `tools/call` wire cap.
- [Lifecycle Hooks and CLI Filter](./features/lifecycle-hooks.md): `session-start`, `pre-tool-use`, `post-tool-use`, `pre-invocation`, `stop`, `cli-filter`, shell dump deny parity (compound, nested, braced, comma, var, backtick), paged allow, `AGENTS.md` 0-SQLite allow, fail-open, and 0-byte `stderr`.
- [Invariants, Sidecar, and Installer](./features/invariants-and-packaging.md): `gofmt`, `go vet`, `go test`, `audit prefix-budget`, `audit cache`, `sidecar` HTTP/Host/Origin/token guards (SidecarApp and Standalone), and fake-HOME `install`/`doctor`/`uninstall`.
- [Sidecar Dashboard UI](./features/sidecar-dashboard-ui.md): live headless Chromium CDP verification of `sidecars/dashboard/`.
- [MCP App Diagnostics UI](./features/mcp-app-diagnostics-ui.md): `ui://agy-dart/diagnostics.html` resource delivery (live) and external MCP App host iframe UI (`verified-unreachable` without an external MCP App host).
- [Windows Dynamic Island](./features/windows-dynamic-island.md) covers native launch, isolated demo and the real handoff controller. Check the uppercase global finding separately from the web dashboard result.

### Frontend Driver Tier Order & Multi-Tab Selection

1. **Tier 1 (Default — Zero-Dep Pure-Go CDP Driver)**: Run `.agents/skills/verify-agy-dart/scripts/drive-ui.go` (pure Go stdlib RFC6455 WebSocket + CDP over local Chrome/Edge).
2. **Tier 2 (Interactive Fallback)**: If running interactively inside a harness with built-in browser tools, follow the same single-step rhythm and stable handles (`#lang-zh-btn`, `#lang-en-btn`, `#appearance-menu-btn`, `[data-nav-target=...]`, `#toggle-cli-filter-btn`, `#kv-handoff-btn`, `#search-input`) in [features/sidecar-dashboard-ui.md](./features/sidecar-dashboard-ui.md).

Target selection rules:
- **Positive markers**: `type === "page"`, URL starts with `http://127.0.0.1:<port>/`, DOM has `.shell`, `meta[name="agy-dart-token"]`, and `html[data-theme]`.
- **Negative markers**: skip `devtools://`, `chrome-extension://`, `edge://`, `chrome://`, and unnavigated `about:blank` once navigated.
- **Single-step verification rhythm**: capture before-action screenshot + ARIA snapshot -> perform one interaction -> wait for stable DOM/API state -> capture after-action screenshot + ARIA snapshot -> inspect console errors, uncaught exceptions, failed network requests, and HTTP `>= 400` responses.

## Evidence

Every verification run must produce concrete evidence in `--evidence-dir` (outside git):

- Backend (`drive-verify.go`): JSON proofs (`<prefix>--version.json`, `--mcp-fast.json`, `--mcp-context.json`, `--lifecycle-hooks.json`, `--sidecar.json`, `--cli-audit-installer.json`, `--summary.json`) recording requests, responses, exit code, `stderrByteLength === 0`, and `maxWireBytes <= 8800`.
- Frontend UI (`drive-ui.go`): `<prefix>--ui-before-action.png`, `<prefix>--ui-before-aria.txt`, `<prefix>--ui-after-action.png`, `<prefix>--ui-after-aria.txt`, `<prefix>--ui-popout.png`, and `<prefix>--ui-runtime.json` (console errors, uncaught exceptions, failed network requests, HTTP `>= 400` responses, CSP/font/interaction assertions, and SidecarApp `?token=` check).
- Confirm all evidence files remain in `--evidence-dir` after cleanup completes.

## Cleanup

1. Terminate only the child PIDs (sidecar, MCP, browser) spawned during the verification run.
2. Remove `TMP_DIR` recursively (`os.RemoveAll(tmpDir)`), including `<TMP_DIR>/browser-profile`.
3. Do **not** remove `--evidence-dir` or any files inside it.

## Helpers

Run both zero-dependency Go stdlib drivers from the `agy-dart` repository root:

```powershell
go run .agents/skills/verify-agy-dart/scripts/drive-verify.go --evidence-dir <absolute-evidence-dir>
go run .agents/skills/verify-agy-dart/scripts/drive-ui.go --evidence-dir <absolute-evidence-dir>
```

Common flags:
- `--workspace <path>`: `agy-dart` repo root to test (defaults to the current working directory).
- `--prefix <label>`: filename prefix for saved evidence files (default: `verify`).
- `--browser <path>` (`drive-ui.go` only): explicit Chromium/Chrome/Edge executable (overrides `AGY_VERIFY_BROWSER` and auto-detection).
- `--bin <path>` selects the same optional prebuilt `agy-dart` binary for either driver. Keep the sibling `devtools` and `httpcheck` packages in place.
