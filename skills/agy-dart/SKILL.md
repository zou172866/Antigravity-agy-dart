---
name: agy-dart
description: Batch code work, filter logs, search indexed docs and diagnose context or cache usage.
---

# agy-dart

## Search, read, edit and verify

In Antigravity, pass `cwd` + `toolSummary` on exposed `mcp_agy-dart_fast_*` tools (`fast-eager`), or `ServerName: "agy-dart_fast"` + `cwd` via `call_mcp_tool` (`lazy`; if `toolSummary` is repeatedly omitted, run `agy-dart tool-loading lazy` and restart).

| Tool | Common arguments |
| --- | --- |
| `batch_search` | `queries: [{type, pattern, ...}]` (`text`/`regex`/`glob`/`fuzzy`/read-only `git`); options: `outputMode` (`content`/`files_with_matches`/`count`), `multiline`, `fileType`, `sortBy: "mtime"`, `path`, `glob`, `maxResults`, `contextLines`. For single-file text or regex line searches, copy the `[Resume]` cursor to `queries[i].cursor` until exhausted. Keep the query unchanged except for page size. If the file changes, restart without the cursor. |
| `read_slices` | `outlines` (10-20 files/batch: symbols/patch hunks); 1-based `slices: [{path, ranges: [[s, e]]}]` or `lineRanges: ["file:s-e"]`. |
| `apply_edits` | `edits: [{path, hunks: [{target, replacement}]}]` or `create`; `dryRun` (preview), `verify` (post-write check), `bestEffort` (only if partial commits OK). |
| `run_checks` | `commands: [{name, command, cwd?, timeoutSec?}]`; `>60s`/async (`WaitMsBeforeAsync <= 2000`, `IsDaemon: true`) -> native `run_command` + `manage_task`. |

`agy-dart_fast` inline cap is `<=8.8 KB` UTF-8: oversized `maxChars` (`<=8800`) and `apply_edits.maxVerifyChars` (`<=7500`) soft-clamp instead of rejecting.

Read guard: 45 KiB source, 128 KiB patches, 16 KB noisy/minified (soft mode: 1 retry; prefer ranged reads).

## Filter large output

`agy-dart_context` `ctx_execute`: pass `intent` first; inline `code` (`<=5` lines/~400 chars) supports `javascript`/`nodejs` (CJS/ESM), `python`, `shell`, `powershell`, `cmd` (`cwd`, `timeoutSec` 1-300, default 120).

Longer scripts: write `<Artifact Directory Path>/scratch/agy_ctx_trace.py` (`<appDataDir>/brain/<conversation-id>/scratch/agy_ctx_trace.py`; non-Antigravity: OS temp outside repo, e.g. `"file": "/tmp/agy_ctx_trace.py"`), pass `file` + `args`:

```json
{
  "intent": "Analyze slow queries in trace.json",
  "language": "python",
  "file": "/home/<user>/.gemini/antigravity/brain/<conversation-id>/scratch/agy_ctx_trace.py",
  "args": ["trace.json"]
}
```

Return only needed counts/errors. Foreground commands filter to `<=8.8 KB` inline (exit code + searchable redacted log). Custom filters: `.agy-dart/filters.json` (project) or `~/.agy-dart/filters.json` (global fallback; see `examples/filters.json`, `examples/ctx_trace_summary.py`).

## Indexed retrieval and recovery

Index docs/dirs/URLs via `ctx_index({path|url, glob?, maxFiles?, label})` (dirs honor `.antigravityignore`, skip binaries, run sensitive-file guard, SHA-256 dedup); query via `ctx_search({queries, sourceId, limit, offset})` (multi-synonym `queries` -> BM25/trigram/2-char CJK RRF, match-centered snippets); expand full/adjacent chunks via `ctx_search({sourceId, ord, contextChunks})`. Batch commands: `ctx_batch({commands, queries})`. Routing: small hot files -> context (CAG); live code -> `batch_search`; large static docs/collections -> `ctx_index`+`ctx_search`; whole-dataset counts/filters/sorts -> `ctx_execute`. Prefer `/compact <focus>` (`/btw <question>` for side queries); post-compact call `ctx_resume({})` (`sessionId` on shared hosts).

## Diagnostics

Check KV-cache, context, **Safety Monitor** (Issue #1886), and handoff in **agy-dart Context** panel (or `/context` in Antigravity CLI). On `v2.35.1+`, emit `[agy-dart Context](sidecar://agy-dart/dashboard/)` sparingly for diagnostics/requests only, never routine turns. `ctx_stats`/`ctx_doctor` render inline MCP App cards on `v2.34.0+` UI hosts, compact JSON on CLI/IDE. Override guards, `cliFilter` (`false` under strict enterprise hooks), safety audit (`safetyAudit`, `safetyLogPaths`, `safetyWindowHours`), or diff reads in `~/.agy-dart/config.json` (env overrides file). Prune DB: `ctx_purge({scope: "stale", olderThanDays: 14, vacuum: true})`.

Devtools CLI: `agy-dart audit prefix-budget --json`, `agy-dart audit cache --workspace . --no-live`, `agy-dart audit cache --workspace . --skills-only`, `agy-dart audit cache --workspace . --safety-audit`, `agy-dart audit harness --workspace .`, `agy-dart benchmark cache --local`. Keep `agy-dart_fast` in-workspace (native `read_file` outside for 0 cloud checks); hand off fresh window after `git push`/PRs/browser chains/repeated safety escalations. For blocks, rollbacks, filter errors, cache drops, or quota burn, read `references/error-playbook.md`.

Memory/retro: from the target workspace, run `agy-dart audit memory --workspace .` (add `--consolidate` to run automated cleanup; read `references/memory-consolidate-playbook.md` first) or `agy-dart audit retro --days 14`.
