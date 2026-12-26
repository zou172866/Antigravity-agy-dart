# MCP Fast Server (`agy-dart mcp fast`)

`agy-dart mcp fast` is a pure-Go stdio JSON-RPC MCP server providing `apply_edits`, `batch_search`, `read_slices`, and `run_checks` with sub-8.8 KB UTF-8 responses and 0-byte `stderr`.

## Sub-features

- `fast-handshake`: Completes MCP `initialize` + `notifications/initialized` + `tools/list` with all 4 sorted canonical tool definitions and 0-byte `stderr`.
- `fast-batch-search`: Executes concurrent `text`, `regex`, `glob`, `fuzzy`, and read-only `git` queries (up to 20 per call; `outputMode`, `sortBy`, `fileType`, `multiline`, `contextLines`, `maxResults`) via `batch_search` against an isolated fixture directory (15s TTL / 32-entry cache bypassed for `git`/`fuzzy`/`mtime`, invalidated by `apply_edits`/`run_checks`).
- `fast-read-slices`: Returns symbol outlines (`outlines`, max 40) and exact line ranges (`lineRanges` or structured `slices`, max 30 files) via `read_slices`, refusing binary files and backing L1 caches with optional SQLite outline caching.
- `fast-apply-edits`: Applies atomic hunk edits (`create`/`overwrite`, `dryRun`, `bestEffort`, rollback, max 50 files, protected plugin dir refusal, `HOST_SERIALIZATION_CORRUPTION` on corrupted `edits`) with optional post-edit `verify` command.
- `fast-run-checks`: Executes up to 12 shell checks (`concurrency` 1–8 default 4, `timeoutSec` 1–170 default 60, `outputMode` `compact`/`full`, `[SKIPPED]` on budget exhaustion) via `run_checks` inside the isolated fixture directory.
- `fast-wire-budget`: Enforces `len(line) <= 8800` UTF-8 bytes on every `tools/call` outbound JSON-RPC line (`encodeBounded` with `security.Redact`), disables Go HTML escaping (`<>&` stay unescaped), and preserves raw JSON request `id`s. Supports `--schema-profile full` (full descriptions + MCP `annotations`) and `agy-dart mcp unified`.

## How to get to it (user POV)

- Spawn `agy-dart mcp fast` over stdio with `HOME`, `USERPROFILE`, `AGY_DART_DB_PATH`, and `AGY_DART_CONFIG_PATH` pointing into `TMP_DIR`.
- Run `go run .agents/skills/verify-agy-dart/scripts/drive-verify.go --evidence-dir <dir>` to execute all `fast` roundtrips automatically.

## Driving it with stdio JSON-RPC

Preconditions:

- `<TMP_DIR>/agy-dart(.exe)` is compiled from `./cmd/agy-dart` with `CGO_ENABLED=0`.
- `TMP_DIR` exists with `home/`, `config.json`, and `fixture/sample.js`.
- `HOME`, `USERPROFILE`, `AGY_DART_DB_PATH`, and `AGY_DART_CONFIG_PATH` are set inside `TMP_DIR`, with `ANTIGRAVITY_*`, `AGY_DART_*`, `SIDECAR_*`, and `PORT` stripped.

- **Handshake.** Send `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05","capabilities":{},"clientInfo":{"name":"verify-agy-dart","version":"1.0.0"}}}` followed by `{"jsonrpc":"2.0","method":"notifications/initialized"}` and `{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`. Observable result: `id: 1` returns `result.serverInfo`; `id: 2` returns `result.tools` sorted as `["apply_edits","batch_search","read_slices","run_checks"]`; `stderr` is `0` bytes.
- **Batch search.** Send `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"batch_search","arguments":{"cwd":"<TMP_DIR>/fixture","queries":[{"type":"text","pattern":"verifyTargetSymbol","outputMode":"content"},{"type":"glob","pattern":"*.js"}]}}}`. Observable result: `result.isError` is not `true`, `result.content[0].text` includes `verifyTargetSymbol` and `sample.js`, and the raw JSON-RPC line is `<= 8800` UTF-8 bytes.
- **Read slices.** Send `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"read_slices","arguments":{"cwd":"<TMP_DIR>/fixture","outlines":["sample.js"],"lineRanges":["sample.js:1-5"]}}}`. Observable result: `result.isError` is not `true`, `result.content[0].text` contains the outline for `sample.js` and lines `1-5`, and the raw JSON-RPC line is `<= 8800` UTF-8 bytes.
- **Apply edits & run checks.** Call `apply_edits` on `sample.js` inside `<TMP_DIR>/fixture` and `run_checks` with `echo verify-check-ok`. Observable result: both return `isError: false` and `<= 8800` UTF-8 bytes.
- **Evidence.** Save the handshake, `tools/list`, and tool call results plus `stderrByteLength: 0` and `maxWireBytes <= 8800` to `<evidence-dir>/<prefix>--mcp-fast.json`.

## Gotchas

- `batch_search` may wait up to 150 ms for a persisted workspace before taking the cold path. A warm lookup syncs before testing the cache. Check [index coherence](../../formal-index-coherence/SKILL.md) for AGYFST04 reload, binary-to-text edits and pool eviction. A repeat query alone cannot distinguish a snapshot hit from a rebuild.

- `agy-dart mcp fast` detects `Content-Length` vs NDJSON per inbound message and replies in that message's framing; send one `\n`-terminated JSON object per line when driving NDJSON.
- `run_checks` returns `isError: false` even when a child command exits non-zero or times out; inspect the `Checks: X/Y passed, Z failed` summary text rather than relying solely on `isError`.
- Always pass `cwd: "<TMP_DIR>/fixture"` so the server never scans the repo or `~/.agy-dart/`.
- `sensitiveFileGuard` (default deny) blocks sensitive paths across `batch_search`, `read_slices`, and `apply_edits`.
- `apply_edits` mutates files on disk; keep any write tests inside `<TMP_DIR>/fixture` and never target repo files.
