# MCP Context Server (`agy-dart mcp context`)

`agy-dart mcp context` is a pure-Go stdio JSON-RPC MCP server backed by SQLite FTS5, providing `ctx_batch`, `ctx_doctor`, `ctx_execute`, `ctx_index`, `ctx_purge`, `ctx_resume`, `ctx_search`, and `ctx_stats`.

## Sub-features

- `context-handshake`: Completes MCP `initialize` + `notifications/initialized` + `tools/list` with all 8 sorted `ctx_*` tools (`ctx_batch`..`ctx_stats`) and 0-byte `stderr`.
- `context-doctor-isolation`: Confirms via `ctx_doctor` that `dbPath` resolves inside `TMP_DIR`, proving zero leakage to `~/.agy-dart/context.db`.
- `context-index-search`: Indexes a Markdown fixture with `ctx_index` and retrieves ranked FTS5 snippets and `chunk_window` expansions with `ctx_search`.
- `context-execute-batch-resume-stats-purge`: Runs `ctx_execute`, `ctx_batch`, `ctx_resume` (including `seq` lookup, `read-history:` indexing, `user-instructions:` handle emission, `unresolvedCount` backfill on read, and `unresolvedFailuresOmitted` preview cap `<= 5`), `ctx_stats` (including `reset: true` and `uiRendered` + `structuredContent`), and `ctx_purge` (`session`/`conversation`/`worktree`/`stale`/`all`, `olderThanDays`, `vacuum`).
- `context-mcp-app-resource`: Advertises `io.modelcontextprotocol/ui` (`text/html;profile=mcp-app`) in `initialize` capabilities and reads `ui://agy-dart/diagnostics.html` via `resources/list` + `resources/read` (`ctx_doctor`/`ctx_stats` return `uiRendered: true` + `structuredContent`).
- `context-wire-budget`: Enforces `len(line) <= 8800` UTF-8 bytes on every `tools/call` outbound JSON-RPC line (`encodeBounded` plus structured shedding via `newShedReply` / `compactCheckpointForBudget` in `shed.go` so `ctx_resume` stays valid JSON with bounded `unresolvedFailures`), disables Go HTML escaping, and preserves raw JSON request `id`s.

## How to get to it (user POV)

- Spawn `agy-dart mcp context` over stdio with `HOME`, `USERPROFILE`, `AGY_DART_DB_PATH`, and `AGY_DART_CONFIG_PATH` pointing into `TMP_DIR`.
- Run `go run .agents/skills/verify-agy-dart/scripts/drive-verify.go --evidence-dir <dir>` to execute all `context` roundtrips automatically.

## Driving it with stdio JSON-RPC

Preconditions:

- `<TMP_DIR>/agy-dart(.exe)` is compiled from `./cmd/agy-dart` with `CGO_ENABLED=0`.
- `TMP_DIR` exists with `home/`, `config.json`, and `fixture/sample.md`.
- `HOME`, `USERPROFILE`, `AGY_DART_DB_PATH`, and `AGY_DART_CONFIG_PATH` are set inside `TMP_DIR`, with `ANTIGRAVITY_*`, `AGY_DART_*`, `SIDECAR_*`, and `PORT` stripped.

- **Handshake.** Send `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05","capabilities":{},"clientInfo":{"name":"verify-agy-dart","version":"1.0.0"}}}` followed by `{"jsonrpc":"2.0","method":"notifications/initialized"}` and `{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`. Observable result: `id: 1` returns `result.serverInfo`; `id: 2` returns `result.tools` sorted with all 8 `ctx_*` tools; `stderr` is `0` bytes.
- **Doctor isolation.** Call `ctx_doctor` with `{"cwd":"<TMP_DIR>/fixture"}`. Observable result: `result.isError` is not `true` and `doctor.dbPath` resolves inside `TMP_DIR`.
- **Index and search.** Call `ctx_index` on `<TMP_DIR>/fixture/sample.md`, then `ctx_search` for `agyDartVerifyToken`, and follow up with chunk-window lookup (`sourceId`, `ord: 0`, `contextChunks: 1`). Observable result: `ctx_search` returns `agyDartVerifyToken` and `mode: "chunk_window"` with `<= 8800` UTF-8 bytes.
- **Execute, batch, resume, stats, purge.** Call `ctx_execute` (`language: "shell"`, `code: "echo ctx-execute-verify-ok"`), `ctx_batch` (`commands: ["echo ctx-batch-verify-ok"]`), `ctx_resume`, `ctx_stats`, and `ctx_purge` (`scope: "session"`, omitting `sessionId` or matching the same `sessionId` used by `ctx_index`/`ctx_execute`). Observable result: all succeed with `isError: false`, `<= 8800` UTF-8 bytes, and `0`-byte `stderr`.
- **Instruction handles and checkpoint recovery.** Run `go test -count=1 -run "TestReview5" ./internal/contexttools ./internal/store ./internal/handoff` to exercise `user-instructions:` handle parity (`rhWorkspaceKey`, `rhRawWorkspaceKey`, legacy `boundWorkspace`, bare `user-instructions:<convID>`), `CHECKPOINT` leaving `UserConstraintsIncomplete=false`, `unresolvedCount` backfill, `check_key.go` canonicalization, and `unresolvedFailuresOmitted` preview capping. (Note: `drive-verify.go` itself only asserts `ctx_resume` is non-empty without seeding transcripts or >5 failures.)
- **MCP App diagnostics resource.** In an `initialize` session advertising `capabilities.extensions["io.modelcontextprotocol/ui"].mimeTypes = ["text/html;profile=mcp-app"]`, call `resources/list` and `resources/read` with `{"uri":"ui://agy-dart/diagnostics.html"}`. Observable result: `ui://agy-dart/diagnostics.html` is listed with MIME `text/html;profile=mcp-app` and returns embedded HTML.
- **Evidence.** Save all responses, `stderrByteLength: 0`, and `maxWireBytes <= 8800` to `<evidence-dir>/<prefix>--mcp-context.json`.

## Gotchas

- `ctx_resume` and the dashboard's `POST /api/handoff` have different response contracts. Success here does not establish clipboard isolation. Use [Windows Dynamic Island](./windows-dynamic-island.md) for scope and confirmation checks.

- `agy-dart mcp context` detects `Content-Length` vs NDJSON per inbound message and replies in that message's framing; send one JSON object per `\n`-terminated line for NDJSON.
- Omitting `sessionId` resolves to `workspace:<real_cwd>`; pass matching `cwd` (or matching `sessionId`) to `ctx_purge` so it actually purges the verified session's records.
- `AGY_DART_MCP_APP_HTML` overrides the embedded `diagnostics.html` if it points to a regular `.html`/`.htm` file `<= 2 MiB`; unset or strip `AGY_DART_*` in isolated runs.
- Any non-zero `stderr` byte count is a regression.
- `ctx_index` with `url` enforces SSRF DNS pinning and blocks private/loopback IPs unless `allowPrivateUrls` is explicitly enabled; use local fixture files for baseline verification.
- Pre-compaction `read-history:` indexing/search/window expansion spans `internal/contexttools/read_history.go` and `read_history_part2.go`; clean `CHECKPOINT` boundaries do not mark user constraints incomplete, whereas incomplete evidence appends `(partial evidence)` and `"Evidence is incomplete. Confirm missing instructions with the user."`.
