# Cross-Surface Journey

`scripts/desktope2e` runs isolated install and uninstall checks, then starts a separate dashboard and telemetry journey. The Windows path exercises the native Dynamic Island on an interactive desktop. Interpret each step by its recorded status.

## Sub-features

- `journey-install-to-dashboard`. Stage 1 runs the two generated MCP commands, SessionStart, PreToolUse, PreInvocation, Stop and the generated sidecar command in a fake home. It checks doctor and uninstall before stage 2 seeds FTS5 through `ctx_index` and starts a separate sidecar and visible browser (`scripts/desktope2e/main.go:658`, `install_flow.go:100`).
- `journey-dashboard-to-island`: Exercises dashboard interactions (language, `sakura`/`mocha` appearance, CLI-filter toggle, handoff drawer, FTS5 search), disables `hostOnly` and sets `alwaysOnTop` (`setHostOnly` + `setAlwaysOnTop`), ingests live telemetry (`86400` tokens) through real `agy-dart hook pre-invocation`, confirms SSE delivery on `/api/island-stream`, and triggers real `POST /api/popout {"action":"open"}` to spawn the companion island.
- `journey-island-sync-and-teardown`: Expands the island, ingests updated telemetry (`141200` tokens) confirming pixel diff on screen, runs clipboard copy + restore and `#32768` menu checks (auto-skipping as `verified-unreachable` on non-text clipboard formats or active user input, and respecting `--no-clipboard`/`--no-foreground`), confirms single-instance mutex (`exit 11`), kills the isolated sidecar confirming orphan exit (`exit 10`) and 0-byte crash log, verifies 32-PNG offline theme dump, stops `cua-driver` if started by the run, and verifies all evidence PNGs + contact sheet survive temp cleanup.

## How to get to it (user POV)

- Run from the `agy-dart` repository root:
  - Tier 1 (`playwright-cli` + `cua-driver`): `go run ./.agents/skills/verify-agy-dart/scripts/desktope2e --evidence-dir <dir> --prefix tier1-pw-cua --browser-driver playwright-cli --desktop-driver cua`
  - Tier 2 (zero-dep fallback): `go run ./.agents/skills/verify-agy-dart/scripts/desktope2e --evidence-dir <dir> --prefix tier2-builtin --browser-driver builtin --desktop-driver builtin`
  - Auto-select: `go run ./.agents/skills/verify-agy-dart/scripts/desktope2e --evidence-dir <dir>`

## Driving it with `desktope2e`

Preconditions:

- Clean temporary directory `TMP_DIR` with isolated `HOME`, `USERPROFILE`, `AGY_DART_DB_PATH`, `AGY_DART_CONFIG_PATH`, `AGY_DART_ISLAND_MUTEX_SUFFIX`, and `AGY_DART_ISLAND_LOG_PATH`.
- `--evidence-dir` outside git tracking.
- System Chromium/Edge and an interactive display session for visible browser/island stages (headless hosts record `verified-unreachable` on GUI stages while still verifying install/MCP/hooks/sidecar/exit-2 contracts).

- **Install & seed.** Execute `runInstallFlow` (fake-HOME `install`, declared MCP/hook/sidecar commands, optional `agy-dart-hook.exe hook pre-tool-use`, `doctor`, `uninstall`) and seed `agyDartDesktopToken` via `agy-dart mcp context` (`ctx_index`). Observable result: `install_flow.doctor_ok: true`, `install_flow.uninstall_clean: true`.
- **Dashboard & popout bridge.** Start isolated `agy-dart sidecar` without `AGY_DART_DISABLE_POPOUT_SPAWN=1`, run visible browser checks (`playwright-cli` or `builtin-cdp`), send `setHostOnly` (`enabled: false`) + `setAlwaysOnTop`, send `hook pre-invocation` (`86400`), verify the SSE snapshot contains `desktop-e2e-conv`, and send `POST /api/popout {"action":"open"}`. Observable result: browser telemetry clean (0 console/HTTP errors) and native island window opens without console flash or focus theft.
- **Island sync, guards & exit.** Capture neutral-backdrop pill + expanded screenshots, send second `hook pre-invocation` (`141200`), check for `141200` on SSE (`scripts/desktope2e/island_windows.go:686–707,846–855`), assert expanded pixel diff > 0, test clipboard restore and `#32768` menu (respecting `--no-clipboard` / `--no-foreground` and auto-skipping as `verified-unreachable` on non-text clipboard or active user input), verify mutex exit `11`, kill sidecar to verify orphan exit `10` + 0-byte crash log, and run 16-theme dump (`32/32` valid PNGs).
- **Cleanup & survival check.** Close browser session, stop `cua-driver` only if started by this run, remove `TMP_DIR`, inspect all PNGs for blank/blurry defects, assemble `<prefix>--contact-sheet.png`, and write `<prefix>--desktop-e2e.json`. Observable result: `"ok": true` and `cleanup.evidence_files_missing === 0`.
- **Separate protocol evidence.** `drive-verify.go` checks signed `ctx_stats` controls and the shape of `netRoi` on MCP and HTTP. To establish accounting parity, compare the same session, time window and ledger across both responses and the rendered view. `drive-ui.go` checks the entire unconfirmed conversation handoff against confirmed and app controls. A visible drawer alone proves only that preview text arrived.
- **Separate unit and formal evidence.** Run `go test -count=1 ./internal/quota ./internal/transcript ./internal/watchdog ./internal/store` for latch transitions, worker usage ownership, post-compact keepalive suppression (`TestAutoKeepaliveSkipsPostCompactStaleLease`) and cross-slot recovery. `formal-compaction-recovery` models anchor eligibility including `NoNonPrimaryAnchor` and `NoAnchorAfterCtxResume`. `formal-handoff-island` covers conversation isolation, prompt ownership and copy races. Record model runs separately. Desktop evidence cannot establish those properties.

## Gotchas

- Never pass `AGY_DART_DISABLE_POPOUT_SPAWN=1` to the journey sidecar process, or `POST /api/popout {"action":"open"}` will return `suppressedInTest: true` instead of spawning the real island.
- On multi-monitor setups, `--monitor auto` picks a non-primary monitor for the visible browser so it does not cover the maintainer's primary workspace.
- On Windows, if a pre-existing `cua-driver` daemon was already running before `desktope2e` started, the driver records `cua_was_running: true` and intentionally leaves it running on exit.
- **Quota regressions at `fca1bb8`.** D1 keeps island resets automatic even with a stale UI. D2 allows only one reset-boundary bypass before backoff. D3 clears the busy flag before returning the completed snapshot. During an in-flight reset, a late result from an older generation must leave memory idle.
- **Recovery and notifications.** D5 isolates worker rewind and compaction signals. D6 dispatches eligible exhaustion alerts once per idle anchor. D4 checks the persisted lease before processing and again after host metadata lookup. If the lease changes to `LLMInflight`, require zero sends and a rolled-back claim. Failed sends remove the short-cliff cache key from both the map and its order list.
