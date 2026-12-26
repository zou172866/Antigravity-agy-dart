# MCP App Diagnostics UI (`context/ui/diagnostics.html`)

`context/ui/diagnostics.html` is an embedded typed Preact MCP App HTML view (`ui://agy-dart/diagnostics.html`, registered on both `agy-dart mcp context` and `agy-dart mcp unified`) that displays `ctx_doctor` and `ctx_stats` diagnostics inside a host iframe when a client advertises `io.modelcontextprotocol/ui` (`text/html;profile=mcp-app`).

## Sub-features

- `mcp-app-resource-read`: `agy-dart mcp context` and `agy-dart mcp unified` list `ui://agy-dart/diagnostics.html` in `resources/list` only when `capabilities.extensions["io.modelcontextprotocol/ui"]` includes `text/html;profile=mcp-app` (`resources/read` serves the URI unconditionally with `buildinfo.Version` injected by `embed.go`), and `ctx_doctor`/`ctx_stats` switch to compact summary + `uiRendered: true` + `structuredContent`.
- `mcp-app-iframe-ui`: Interactive rendering, loading/cancelled states, host theme/CSS allowlist syncing, `ResizeObserver` size reporting, and safe `Refresh` (`reset: false`) inside an external MCP App host iframe (`window.parent.postMessage` JSON-RPC 2.0: `ui/initialize`, `ui/notifications/initialized`, `ui/notifications/tool-result`, `tools/call`) — **`verified-unreachable`** in standalone verification.

## How to get to it (user POV)

- Protocol resource: spawn `agy-dart mcp context` with `capabilities.extensions["io.modelcontextprotocol/ui"].mimeTypes: ["text/html;profile=mcp-app"]` and invoke `resources/list` + `resources/read` (`{"uri":"ui://agy-dart/diagnostics.html"}`).
- Rendered UI: opened only by an MCP App-capable IDE/client host that embeds `ui://agy-dart/diagnostics.html` in an iframe and responds to `window.parent.postMessage` (`ui/initialize`).

## Driving it with stdio JSON-RPC (and unreachable UI surface)

Preconditions:

- `<TMP_DIR>/agy-dart(.exe)` is compiled with `CGO_ENABLED=0` and isolated `HOME`, `USERPROFILE`, `AGY_DART_DB_PATH`, and `AGY_DART_CONFIG_PATH`.

- **Resource delivery (verified live).** Send `initialize` with `capabilities.extensions["io.modelcontextprotocol/ui"].mimeTypes: ["text/html;profile=mcp-app"]`, then `resources/list` and `resources/read` for `ui://agy-dart/diagnostics.html`. Observable result: `resources/list` includes `ui://agy-dart/diagnostics.html`, and `resources/read` returns HTML containing `agy-dart-diagnostics`.
- **Interactive iframe UI (`verified-unreachable`).** Tried paths: (1) `agy-dart sidecar` HTTP routes (`GET /diagnostics.html`, `GET /ui/diagnostics.html`) return `404` (`"Not Found"` in Standalone, `"Not found"` in SidecarApp) because `internal/sidecar/front.go` only serves `sidecars/dashboard/`; (2) opening `context/ui/diagnostics.html` standalone without an MCP App parent frame causes `ui/initialize` over `window.parent.postMessage` to time out after 15s and leaves `#root` at `"Connecting to agy-dart diagnostics…"`. Unmet precondition: requires an external MCP App host frame implementing the `io.modelcontextprotocol/ui` `postMessage` handshake and forwarding `tools/call` back to `agy-dart mcp context`.

## Gotchas

- `web/scripts/build-diagnostics.mjs` bundles `web/src/diagnostics/main.tsx` and CSS into the HTML resource. The sidecar's self-only script and style CSP applies to dashboard pages. The external MCP App host supplies the iframe environment for this resource.

- Do not fake an external MCP App host harness inside `drive-ui.go` to claim the interactive iframe UI was live-verified; keep `mcp-app-resource-read` verified via `drive-verify.go` and `mcp-app-iframe-ui` explicitly marked `verified-unreachable`.
- `AGY_DART_MCP_APP_HTML` overrides the embedded `context/ui/diagnostics.html` if set to a regular `.html`/`.htm` file `<= 2 MiB`; always strip `AGY_DART_*` in isolated verification runs.
