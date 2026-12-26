# `agy-dart` Verification Map

- This directory is the maintained source of user-facing and protocol-level verification for `agy-dart`.
- Read this index before driving `agy-dart`; follow the matching feature file for each subsystem you verify.

## Baseline Preconditions

- Create a disposable temporary directory `TMP_DIR` per run and compile `<TMP_DIR>/agy-dart(.exe)` with `CGO_ENABLED=0 go build -ldflags="-s -w" -o <TMP_DIR>/agy-dart(.exe) ./cmd/agy-dart`.
- Strip inherited `ANTIGRAVITY_*`, `AGY_DART_*`, `SIDECAR_*`, and `PORT` variables and export for every child process:
  - `HOME=<TMP_DIR>/home`
  - `USERPROFILE=<TMP_DIR>/home`
  - `AGY_DART_DB_PATH=<TMP_DIR>/context.db`
  - `AGY_DART_CONFIG_PATH=<TMP_DIR>/config.json`
- Seed `<TMP_DIR>/config.json` (`{"dbPath":"<TMP_DIR>/context.db"}`) and `<TMP_DIR>/fixture/` (`sample.js`, `sample.md`) so runs never share state or mutate repo files.
- Call `ctx_doctor` on the spawned `agy-dart mcp context` instance and assert `dbPath` points inside `TMP_DIR`. If it points to `~/.agy-dart/context.db`, abort immediately.

## Operating Conventions

- Start every feature check from the isolated baseline state above unless the feature file specifies additional preconditions.
- Execute every command and JSON-RPC payload verbatim; keep tool names, flag names, and JSON keys exact.
- Drive MCP servers exclusively over stdio JSON-RPC (NDJSON) and lifecycle hooks exclusively via stdin/stdout child-process invocation.
- Clean up `TMP_DIR` and spawned child PIDs after each run; never delete `--evidence-dir`.

## Proof and Skip Reporting

- Record both the request/action and the resulting response/state, not just a pass/fail boolean.
- MCP proof includes: JSON-RPC request/response summaries, `stderrByteLength === 0`, `maxWireBytes <= 8800`, and measured roundtrip latency (ms).
- Hook proof includes: stdin JSON payload, stdout JSON response, `stderrByteLength === 0`, and process exit code.
- CLI invariant proof includes: exact command, stdout/stderr, and exit code.
- UI proof includes: before/after screenshots (`1280x800`), before/after ARIA/AX tree snapshots, zero console errors, zero uncaught exceptions, zero failed network requests or unexpected HTTP `>= 400` responses, and step-by-step interactive DOM/API transition assertions.
- If a path or entry point cannot be reached, report the exact command/path tried and the unmet precondition as `verified-unreachable`; never report a skipped entry point as verified via another path.

## Feature Entry Format

Each feature file begins with an H1 and a short paragraph describing what the caller/user observes, followed by only these four H2 headings in fixed order:

1. `Sub-features` — short IDs, one behavior per line.
2. `How to get to it (user POV)` — every entry point.
3. `Driving it with <harness>` — starts with `Preconditions:`, then labeled bullets pairing each action, exact command/payload, and observable result.
4. `Gotchas` — traps that waste or invalidate a verification run.

## Features

- [MCP Fast Server](./mcp-fast.md): `initialize`, `tools/list`, `batch_search`, `read_slices`, `apply_edits`, `run_checks`, 0-byte stderr, and `<= 8,800 B` wire cap.
- [MCP Context Server](./mcp-context.md): `initialize`, `tools/list`, `ctx_doctor`, `ctx_index`, `ctx_search`, `ctx_execute`, `ctx_batch`, `ctx_resume`, `ctx_stats`, `ctx_purge`, `ui://agy-dart/diagnostics.html` resource read, DB isolation, 0-byte stderr, and `<= 8,800 B` wire cap.
- [Lifecycle Hooks and CLI Filter](./lifecycle-hooks.md): `session-start`, `pre-tool-use`, `post-tool-use`, `pre-invocation`, `stop`, `cli-filter`, shell dump deny parity, `AGENTS.md` 0-SQLite allow, fail-open, and zero mid-turn prefix pollution.
- [Invariants, Sidecar, and Installer](./invariants-and-packaging.md): `gofmt`, `go vet`, `go test`, `audit prefix-budget`, `audit cache`, `sidecar` HTTP/Host/Origin/token guards, and fake-HOME `install`/`doctor`/`uninstall`.
- [Sidecar Dashboard UI](./sidecar-dashboard-ui.md): real headless Chromium CDP verification of `sidecars/dashboard/` (Standalone + SidecarApp `?token=` mode, before/after screenshots & ARIA snapshots, interactive language/palette/theme/nav/gate/handoff/search checks, console & network telemetry).
- [MCP App Diagnostics UI](./mcp-app-diagnostics-ui.md): `ui://agy-dart/diagnostics.html` MCP resource delivery (verified live) and external MCP App iframe UI (`verified-unreachable` without an external MCP App host).
- [Windows Dynamic Island](./windows-dynamic-island.md) covers the built-in Windows companion, native smoke tests, `POST /api/handoff`, clipboard ownership and deadlines.
