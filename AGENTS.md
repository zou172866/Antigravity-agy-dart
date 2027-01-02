# agy-dart Repository Guide

## Architecture
- Pure-Go (`CGO_ENABLED=0`) single-binary (`cmd/agy-dart`) Antigravity plugin uniting `agy-dart_fast` MCP (`internal/fasttools`), `agy-dart_context` MCP + SQLite FTS5 (`internal/contexttools`, `internal/store`), 5 lifecycle hooks (`internal/hooks`), CLI output filter (`internal/clifilter`, `internal/filters`), live Aux Pane Sidecar UI + Stall Watchdog (`internal/sidecar`, `sidecars/dashboard/ui/`, `popout-island-mac.js`), installer/auditor (`internal/installer`, `internal/devtools`), and the built-in Windows Dynamic Island (`internal/islandwin`, run as `agy-dart island`: Win32 layered window + software Direct2D/DirectWrite, `windows/amd64` and `windows/arm64`).

## Directory Boundaries
- `cmd/agy-dart/`: Single-binary CLI entrypoint (`hook`, `cli-filter`, `mcp`, `sidecar`, `dashboard`, `popout`, `island`, `install`, `uninstall`, `doctor`, `status`, `mode`, `tool-loading`, `outline`, `search`, `slice`, `edit`, `check`, `swarm-brief`, `mcp-config`, `audit`, `benchmark`, `version`) and E2E tests (`e2e_test.go`).
- `cmd/gen-ui-types/`: Pure-Go reflection generator emitting `web/src/generated/api-contract.d.ts` from `internal/sidecar` DTOs.
- `web/`: Dev-time TypeScript + Preact frontend workspace (`bun.lock`, zero runtime Node/Bun dependency) compiling into `sidecars/dashboard/{index.html,ui/app.js,ui/styles.css}` and `context/ui/diagnostics.html`.
- `internal/`: All 48 Go subsystems enforced by `pkgLayer` in `internal/archtest/arch_test.go` (`archtest`, `buildinfo`, `checkid`, `cli`, `clifilter`, `coexist`, `config`, `contexttools`, `devtools`, `diag`, `edit`, `fasttools`, `filters`, `handoff`, `hooks`, `hostapi`, `identity`, `ignore`, `index`, `installer`, `islandwin`, `keepalive`, `lazyre`, `lease`, `lockfile`, `mcp`, `mcpdaemon`, `mcpipc`, `memorybank`, `notify`, `outline`, `pathutil`, `proc`, `quota`, `sandbox`, `search`, `security`, `sidecar`, `slice`, `sqlite`, `stablejson`, `store`, `textdiff`, `transcript`, `update`, `utf8cap`, `watchdog`, `workspace`).
- `embed.go`: Embeds `sidecars/dashboard/index.html`, `sidecars/dashboard/ui/`, `popout-island-mac.js`, `context/ui/diagnostics.html`, `skills/`, `rules/`, `dsh/plugin.mjs`, and `plugin.json` directly into the binary.
- `rules/AGENTS.md`: End-user always-on prefix (strict `prefix:budget`); **never** mix repo dev notes here.
- `skills/agy-dart/`: On-demand plugin skill. Never add `agents/` (`#1890` 4x quota trap).
- `docs/`: Local-only Git archive (`.gitignore`d).

## Hard Constraints
- Read [AI_REVIEW_BRIEF.md](./AI_REVIEW_BRIEF.md) for the non-negotiable invariants (`CGO_ENABLED=0` pure Go + 10 linked MIT/MIT-0/BSD-3-Clause Go modules, MIT clean-room, `<= 8.8 KB` UTF-8 MCP inline cap, 0B stderr stdio on `hook`/`mcp`, Turn-0 prefix budget, zero mid-turn hook prefix pollution, fail-open + 0-SQLite fast path, SSRF/ReDoS/CSRF/XSS boundaries).
- MCP schema sync: whenever adding, removing, or changing MCP tools or input parameters, update `internal/fasttools` / `internal/contexttools` and verify `agy-dart audit prefix-budget --json` and `internal/mcp` schema tests stay green.
- UI and native text strictly use `'Source Han Sans CN', sans-serif`.

## Verification
```powershell
gofmt -l cmd internal conformance embed.go embed_test.go
go vet ./...
go build -ldflags="-s -w" -o agy-dart.exe ./cmd/agy-dart
$env:AGY_DART_BIN = (Resolve-Path .\agy-dart.exe).Path; $env:AGY_DART_REQUIRE_P0 = '1'; go test -count=1 ./...
.\agy-dart.exe audit prefix-budget --json
.\agy-dart.exe audit cache --workspace . --no-live --json
```
