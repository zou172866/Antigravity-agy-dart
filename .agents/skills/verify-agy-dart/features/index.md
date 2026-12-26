# `agy-dart` Verification Map

- This directory is the maintained source of user-facing and protocol-level verification for `agy-dart`.
- Read this index before driving `agy-dart`; follow the matching feature file for each subsystem you verify.

## Baseline Preconditions

- Create a disposable temporary directory `TMP_DIR` per run and compile `<TMP_DIR>/agy-dart(.exe)` with `CGO_ENABLED=0 go build -ldflags="-s -w" -o <TMP_DIR>/agy-dart(.exe) ./cmd/agy-dart`.
- Strip inherited `ANTIGRAVITY_*`, `AGY_DART_*`, `AGY_FAST_*`, `SIDECAR_*`, `CONVERSATION_ID`, and `PORT` variables and export for every child process:
  - `HOME=<TMP_DIR>/home`
  - `USERPROFILE=<TMP_DIR>/home`
  - `AGY_DART_DB_PATH=<TMP_DIR>/context.db`
  - `AGY_DART_CONFIG_PATH=<TMP_DIR>/config.json`
  - `AGY_DART_ISLAND_MUTEX_SUFFIX=<unique-suffix>` and `AGY_DART_ISLAND_LOG_PATH=<TMP_DIR>/island-crash.log` (for desktop E2E runs)
- Seed `<TMP_DIR>/config.json` (`{"dbPath":"<TMP_DIR>/context.db"}`) and `<TMP_DIR>/fixture/` (`sample.js`, `sample.md`, `receivers.go`) so runs never share state or mutate repo files.
- Call `ctx_doctor` on the spawned `agy-dart mcp context` instance and assert `dbPath` points inside `TMP_DIR`. If it points to `~/.agy-dart/context.db`, abort immediately.
- For real-computer desktop E2E (`scripts/desktope2e`), ensure an interactive display/desktop session is present (Windows Session > 0 with accessible input desktop; Linux `DISPLAY` or `WAYLAND_DISPLAY`; macOS WindowServer GUI session). When absent, report desktop GUI steps as `verified-unreachable`.

## Operating Conventions

- Start every feature check from the isolated baseline state above unless the feature file specifies additional preconditions.
- Execute every command and JSON-RPC payload verbatim; keep tool names, flag names, and JSON keys exact.
- Drive MCP servers exclusively over stdio JSON-RPC (NDJSON) and lifecycle hooks exclusively via stdin/stdout child-process invocation.
- Drive real-computer desktop E2E through `playwright-cli` + `cua-driver` CLI (Tier 1) or the pure-Go zero-dependency built-in fallback (Tier 2). Never kill processes by image name; never leave `cua-driver serve` running if this run started it.
- Clean up `TMP_DIR` and spawned child PIDs after each run; never delete `--evidence-dir`.

### Model and scope controls

- Treat Helium as a bounded Gemini 4 codename. Check `gemini-helium` at 512,000, `gemini-helium[1m]` at 1,000,000 and `gemini-heliumx` as a near miss. `gemini-flash-worker-agy` bypasses the generic Flash profile. Preserve the explicit primary window when a worker reports a larger limit.
- Classify high reasoning independently. A bare Helium match alone does not select it. Exclude these Gemini families from OpenAI inference. Compare Carbon rates immediately before and at 2026-12-01 00:00 UTC (`internal/transcript/profiles.go:27–32,58–60,108–141,329–355`, `usage.go:27`).
- Separate stdio balances, browser handoff controls, visible desktop steps and model properties in the report. Report the Cross-Surface Journey D1–D6 regression checks independently of smoke results.

## Proof and Skip Reporting

- Record both the request/action and the resulting response/state, not just a pass/fail boolean.
- MCP proof includes: JSON-RPC request/response summaries, `stderrByteLength === 0`, `maxWireBytes <= 8800`, and measured roundtrip latency (ms).
- Hook proof includes: stdin JSON payload, stdout JSON response, `stderrByteLength === 0`, and process exit code.
- CLI invariant proof includes: exact command, stdout/stderr, and exit code.
- UI proof includes: before/after screenshots (`1280x800`), before/after ARIA/AX tree snapshots, zero console errors, zero uncaught exceptions, zero failed network requests or unexpected HTTP `>= 400` responses, and step-by-step interactive DOM/API transition assertions.
- Desktop E2E proof includes: `<prefix>--desktop-e2e.json` (`ok`, `env`, `drivers`, `window_bounds`, `steps`, `screenshots`, `clipboard_guard`, `focus_guard`, `cleanup`), non-blank/non-blurry PNG quality metrics, neutral-backdrop island captures, and `<prefix>--contact-sheet.png`.
- If a path or entry point cannot be reached, report the exact command/path tried and the unmet precondition as `verified-unreachable`; never report a skipped entry point as verified via another path. Steps skipped explicitly via `--no-foreground` or `--no-clipboard` are reported as `skipped-by-flag`.

## Feature Entry Format

Each feature file begins with an H1 and a short paragraph describing what the caller/user observes, followed by only these four H2 headings in fixed order:

1. `Sub-features` — short IDs, one behavior per line.
2. `How to get to it (user POV)` — every entry point.
3. `Driving it with <harness>` — starts with `Preconditions:`, then labeled bullets pairing each action, exact command/payload, and observable result.
4. `Gotchas` — traps that waste or invalidate a verification run.

## Features

- [MCP Fast Server](./mcp-fast.md) — Four tools, qualified symbol selection and deduplication, escaped-size overflow archives, partial captures and the 8,800 B wire budget.
- [MCP Context Server](./mcp-context.md) — Eight tools, signed output balance, legacy calls, Swarm usage, cross-slot recovery, timestamp-aware purge and diagnostics resource delivery.
- [Lifecycle Hooks and CLI Filter](./lifecycle-hooks.md) — Five hooks and CLI filter, downstream summary limits, strict named paths, missing PowerShell reads, Swarm identity, native forwarding and zero-SQLite paths.
- [Invariants, Sidecar, and Installer](./invariants-and-packaging.md) — Build and audit checks, sidecar guards, manual-only quota, nullable output migration, Memory Bank lock reclaim and isolated installation.
- [Sidecar Dashboard UI](./sidecar-dashboard-ui.md) — Headless Chromium, handoff isolation across conversation and app scopes, manual quota controls and diagnostic window fallback.
- [MCP App Diagnostics UI](./mcp-app-diagnostics-ui.md) — Live MCP resource delivery, signed balance and host message validation. Interactive iframe rendering is `verified-unreachable` without an external MCP App host.
- [Cross-Platform Desktop E2E](./desktop-e2e.md) — Installed commands including the optional native `hook pre-tool-use` probe, visible browser checks, screenshots and telemetry.
- [Windows Dynamic Island Desktop E2E](./windows-dynamic-island.md) — Native launch, temporary focus expansion, streaming quota snapshots, reset behavior, SSE repaint, menu, clipboard, lifecycle and themes.
- [Cross-Surface Journey](./cross-surface-journey.md) — Install, dashboard, hook telemetry, Windows island and cleanup, with separate API, unit and formal evidence for cross-surface claims.
