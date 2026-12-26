# Invariants, Sidecar, and Installer

`agy-dart` enforces Go formatting, package-layer DAG, license allowlist, Turn-0 prefix budgets, prompt-cache audits, HTTP sidecar auth (SidecarApp and Standalone), and installer lifecycle in a single binary.

## Sub-features

- `inv-gofmt-vet-test`: `gofmt -l`, `CGO_ENABLED=0 go vet ./...`, and `CGO_ENABLED=0 go test -count=1 ./...` (including `internal/archtest`: 7-layer DAG, `go-sqlite3` confined to `internal/sqlite` without `embed`, strict MIT/BSD/ISC/PD license allowlist).
- `inv-audit-prefix-budget`: `agy-dart audit prefix-budget --json` verifies Turn-0 token budget and canonical MCP tool fingerprints.
- `inv-audit-cache`: `agy-dart audit cache --workspace . --no-live --json` verifies embedded bundle and offline cache audit (other CLI subcommands: `audit quota`, `audit memory [--consolidate]`, `benchmark`, `outline [--map|--depth|--json]`).
- `inv-sidecar-http`: `agy-dart sidecar` in both SidecarApp (`X-Sidecar-Token`/`?token=`, 401/200, `/_sidecar/*` HostRPC, no SSE) and Standalone (`X-Agy-Dart-Token`, 403/200, `/api/island-stream` SSE, no HostRPC) modes, `Host`/`Origin`/`Referer`/`Sec-Fetch-Site` `403`, `405` method, `415` JSON (Standalone), `413` 64 KB cap, `GET /` 200, liveness/self-watch/popout launchers, and 0-byte `stderr`. The HTTP driver checks both token forms in SidecarApp and rejects bad Host, Origin, Referer and cross-site requests.
- `inv-installer-lifecycle`: Inside fake `HOME`/`USERPROFILE`, `agy-dart install --target agy --json` -> `agy-dart doctor --target agy --json` -> `agy-dart uninstall --target agy --json` (also supports `claude`, `codex`, `dsh`, `all`, `status`, `mode`, `tool-loading`, `--project`, `--mcp-only`, `--purge`, `--profile`).

## How to get to it (user POV)

- Run `gofmt`, `go vet`, `go test` from the `agy-dart` repo root.
- Run `go run .agents/skills/verify-agy-dart/scripts/drive-verify.go --evidence-dir <dir>` to verify `version`, `audit`, `sidecar`, and `installer` end-to-end against isolated temp directories.

## Driving it with Go CLI

Preconditions:

- Current working directory is the `agy-dart` repository root (or target worktree).
- Go toolchain is available in `PATH` with `CGO_ENABLED=0`.
- `HOME`, `USERPROFILE`, `AGY_DART_DB_PATH`, and `AGY_DART_CONFIG_PATH` are isolated inside `TMP_DIR`.

- **Static & unit invariants.** Run `gofmt -l .agents/skills cmd internal embed.go embed_test.go`, `CGO_ENABLED=0 go vet ./...`, and `CGO_ENABLED=0 go test -count=1 ./...`. Observable result: `gofmt -l` prints nothing; `go vet` and `go test` exit `0`.
- **Audit CLI.** Run `agy-dart audit prefix-budget --json` and `agy-dart audit cache --workspace <repo> --no-live --json`. Observable result: exit code `0` and valid JSON reports.
- **Sidecar HTTP modes.** Start `agy-dart sidecar` in SidecarApp mode (all four required env vars: `ANTIGRAVITY_LS_ADDRESS=127.0.0.1:19999`, `ANTIGRAVITY_CSRF_TOKEN=verify-csrf`, `ANTIGRAVITY_SIDECAR_WEB_PORT=0`, `ANTIGRAVITY_SIDECAR_UI_TOKEN=...`, plus `AGY_DART_DISABLE_POPOUT_SPAWN=1`, `AGY_DART_DISABLE_LIVENESS_GUARD=1`) and Standalone mode (`PORT=0`, `AGY_DART_DISABLE_LIVENESS_GUARD=1`). Observable result: `GET /` returns `200`, unauthenticated `POST /api/stats` returns `401` (SidecarApp) or `403` (Standalone), bad `Host`/`Origin` returns `403`, authenticated `POST /api/stats` returns `200`, and `stderr` is `0` bytes.
- **Installer lifecycle.** Run `install --target agy --json`, `doctor --target agy --json` (`"ok": true`), and `uninstall --target agy --json` inside fake `HOME`. Observable result: all exit `0` without touching `~/.gemini/` or `~/.agy-dart/`.
- **Evidence.** Save outputs to `<evidence-dir>/<prefix>--sidecar.json` and `<evidence-dir>/<prefix>--cli-audit-installer.json`.

- **Typed API and browser policy.** Run `go test -count=1 -run 'TestAPIContractCharacterizationAllRoutes|TestGeneratedAPIContractUpToDate|TestPageRendererAndCSP|Test.*Keepalive|TestPopoutOpenLaunchesOwnIslandSubcommand|TestWindowsIslandCommandHidesConsole' ./internal/sidecar ./internal/watchdog`. Expect matching TypeScript declarations, both TTL reset actions, self-only script and style sources, and Windows launch checks on supported systems. Standalone adds `frame-ancestors 'none'`. SidecarApp allows embedding.

## Gotchas

- The Windows companion ships in the same binary. See [Windows Dynamic Island](./windows-dynamic-island.md) for the launcher and removal of the separate updater.

- `SidecarApp` mode only activates when all four `ANTIGRAVITY_LS_ADDRESS`, `ANTIGRAVITY_CSRF_TOKEN`, `ANTIGRAVITY_SIDECAR_WEB_PORT`, and `ANTIGRAVITY_SIDECAR_UI_TOKEN` variables are non-empty and `SIDECAR_FORCE_HTTP != "1"`; omitting any of the four silently falls back to Standalone mode.
- `AGY_DART_DASHBOARD_PORT` in `--popout` mode (`agy-dart popout` alias) only prevents ephemeral `:0` binding; the port number comes from `PORT` or `ANTIGRAVITY_SIDECAR_WEB_PORT` (default `8765`). `agy-dart dashboard` is an alias for `agy-dart sidecar`.
- Running `agy-dart audit cache` without `--no-live` probes live host directories; always pass `--workspace <repo> --no-live` for isolated checks.
- Always set `AGY_DART_DISABLE_LIVENESS_GUARD=1` (and `AGY_DART_DISABLE_POPOUT_SPAWN=1` for SidecarApp) when driving `agy-dart sidecar` in headless verification.
