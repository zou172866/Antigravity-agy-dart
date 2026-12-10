# MCP Fast Server (`agy-dart mcp fast`)

`agy-dart mcp fast` is a pure-Go stdio JSON-RPC MCP server providing `apply_edits`, `batch_search`, `read_slices`, and `run_checks` with sub-8.8 KB UTF-8 responses and 0-byte `stderr`.

## Sub-features

- `fast-handshake`: Completes MCP `initialize` + `notifications/initialized` + `tools/list` with all 4 sorted canonical tool definitions and 0-byte `stderr`.
- `fast-batch-search`: Executes concurrent `text` and `glob` queries via `batch_search` against an isolated fixture directory.
- `fast-read-slices`: Returns symbol outlines (`outlines`) and exact line ranges (`lineRanges`) via `read_slices`.
- `fast-apply-edits`: Applies deterministic hunk edits via `apply_edits` inside the isolated fixture directory.
- `fast-run-checks`: Executes shell checks via `run_checks` inside the isolated fixture directory.
- `fast-wire-budget`: Enforces `len(line) <= 8800` UTF-8 bytes on every `tools/call` outbound JSON-RPC line (`encodeBounded`), disables Go HTML escaping (`<>&` stay unescaped), and preserves raw JSON request `id`s.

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

- `agy-dart mcp fast` detects `Content-Length` vs NDJSON per inbound message and replies in that message's framing; send one `\n`-terminated JSON object per line when driving NDJSON.
- `run_checks` returns `isError: false` even when a child command exits non-zero or times out; inspect the `Checks: X/Y passed, Z failed` summary text rather than relying solely on `isError`.
- Always pass `cwd: "<TMP_DIR>/fixture"` so the server never scans the repo or `~/.agy-dart/`.
- `apply_edits` mutates files on disk; keep any write tests inside `<TMP_DIR>/fixture` and never target repo files.
