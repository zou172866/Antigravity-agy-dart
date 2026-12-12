import { stableSortObject } from "./stable-json.js";

export const FULL_SERVER_INSTRUCTIONS =
  "Workspace & context suite (<=8.8 KB UTF-8 responses, secret-redacted): use batch_search and read_slices for live codebase discovery, apply_edits and run_checks for atomic edits and concurrent verification, ctx_execute or ctx_batch to filter >16 KB logs/data locally, ctx_index + ctx_search for long docs/URLs, ctx_resume after compaction, and ctx_doctor/ctx_stats/ctx_purge for health, savings, and cleanup.";

export function resolveMcpSchemaProfile(env = process.env, argv = process.argv) {
  const raw = typeof env?.AGY_DART_SCHEMA_PROFILE === "string" ? env.AGY_DART_SCHEMA_PROFILE.trim().toLowerCase() : "";
  if (raw === "compact" || raw === "lean" || raw === "minimal") {
    return "compact";
  }
  if (raw === "full" || raw === "rich" || raw === "glama" || raw === "tdqs") {
    return "full";
  }
  if (Array.isArray(argv)) {
    if (argv.includes("--compact-schema") || argv.includes("--schema-profile=compact")) {
      return "compact";
    }
    if (
      argv.includes("--full-schema") ||
      argv.includes("--schema-profile=full") ||
      argv.includes("--unified")
    ) {
      return "full";
    }
  }
  return "compact";
}

export function isUnifiedMcpEnabled(env = process.env, argv = process.argv) {
  const raw = typeof env?.AGY_DART_UNIFIED_MCP === "string" ? env.AGY_DART_UNIFIED_MCP.trim().toLowerCase() : "";
  if (raw === "1" || raw === "true" || raw === "yes" || raw === "on") {
    return true;
  }
  return Array.isArray(argv) && argv.includes("--unified");
}

// Canonical compact Turn-0 definitions for the 8 context tools (byte-identical to historical fingerprint).
export const RAW_CONTEXT_TOOL_DEFINITIONS = Object.freeze([
  {
    name: "ctx_batch",
    description: "Run shell commands in order; index output and return preview or query hits.",
    inputSchema: {
      type: "object",
      properties: {
        commands: { type: "array", items: { type: "string" } },
        cwd: { type: "string" },
        queries: { type: "array", items: { type: "string" } }
      },
      required: ["commands"]
    }
  },
  {
    name: "ctx_doctor",
    description: "Check DB, config and runtime health.",
    inputSchema: {
      type: "object",
      properties: {
        cwd: { type: "string" }
      }
    }
  },
  {
    name: "ctx_execute",
    description:
      "Filter large data locally; preview & index output. Give intent first; >5 lines use scratch dir (or OS temp) with file + args.",
    inputSchema: {
      type: "object",
      properties: {
        intent: { type: "string" },
        language: { type: "string", enum: ["javascript", "nodejs", "python", "shell", "powershell", "cmd"] },
        code: { type: "string" },
        file: { type: "string" },
        args: { type: "array", items: { type: "string" } },
        cwd: { type: "string" },
        sessionId: { type: "string" },
        timeoutSec: { type: "integer", minimum: 1, maximum: 300 }
      }
    }
  },
  {
    name: "ctx_index",
    description: "Index file, directory, URL or text for ctx_search.",
    inputSchema: {
      type: "object",
      properties: {
        cwd: { type: "string" },
        path: { type: "string" },
        glob: { type: "string" },
        maxFiles: { type: "integer", minimum: 1, maximum: 500 },
        url: { type: "string" },
        content: { type: "string" },
        label: { type: "string" }
      }
    }
  },
  {
    name: "ctx_purge",
    description: "Delete indexed data by scope (default: session).",
    inputSchema: {
      type: "object",
      properties: {
        cwd: { type: "string" },
        scope: { type: "string", enum: ["session", "worktree", "all", "stale"] },
        sessionId: { type: "string" },
        olderThanDays: { type: "integer" },
        vacuum: { type: "boolean" }
      }
    }
  },
  {
    name: "ctx_resume",
    description: "Restore post-/compact state or fetch event by seq.",
    inputSchema: {
      type: "object",
      properties: {
        cwd: { type: "string" },
        seq: { type: "integer" },
        sessionId: { type: "string" }
      }
    }
  },
  {
    name: "ctx_search",
    description: "Search ranked snippets or expand sourceId+ord. Continue with nextByteOffset as byteOffset.",
    inputSchema: {
      type: "object",
      properties: {
        cwd: { type: "string" },
        queries: { type: "array", items: { type: "string" } },
        sourceId: { type: "string" },
        ord: { type: "integer", minimum: 0 },
        byteOffset: { type: "integer", minimum: 0 },
        sessionId: { type: "string" },
        contextChunks: { type: "integer", minimum: 0, maximum: 3 },
        scope: { type: "string", enum: ["session", "worktree", "all"] },
        limit: { type: "integer" },
        offset: { type: "integer" }
      }
    }
  },
  {
    name: "ctx_stats",
    description: "Report context savings (reset purges session).",
    inputSchema: {
      type: "object",
      properties: {
        cwd: { type: "string" },
        reset: { type: "boolean" },
        sessionId: { type: "string" }
      }
    }
  }
]);

export const TOOL_ANNOTATIONS = Object.freeze({
  apply_edits: Object.freeze({
    title: "Atomic Multi-File Edits & Verification",
    readOnlyHint: false,
    destructiveHint: true,
    idempotentHint: false,
    openWorldHint: false
  }),
  batch_search: Object.freeze({
    title: "Concurrent Workspace & Read-Only Git Search",
    readOnlyHint: true,
    destructiveHint: false,
    idempotentHint: true,
    openWorldHint: false
  }),
  read_slices: Object.freeze({
    title: "Read File Symbol Outlines & Line Ranges",
    readOnlyHint: true,
    destructiveHint: false,
    idempotentHint: true,
    openWorldHint: false
  }),
  run_checks: Object.freeze({
    title: "Run Concurrent Shell Verification Checks",
    readOnlyHint: false,
    destructiveHint: true,
    idempotentHint: false,
    openWorldHint: true
  }),
  ctx_batch: Object.freeze({
    title: "Run Sequential Commands & Index Output",
    readOnlyHint: false,
    destructiveHint: true,
    idempotentHint: false,
    openWorldHint: true
  }),
  ctx_doctor: Object.freeze({
    title: "Diagnose Database, Config & Runtime Health",
    readOnlyHint: true,
    destructiveHint: false,
    idempotentHint: true,
    openWorldHint: false
  }),
  ctx_execute: Object.freeze({
    title: "Filter Large Data via Local Script Execution",
    readOnlyHint: false,
    destructiveHint: true,
    idempotentHint: false,
    openWorldHint: true
  }),
  ctx_index: Object.freeze({
    title: "Index Files, Directories, URLs or Text into FTS5",
    readOnlyHint: false,
    destructiveHint: false,
    idempotentHint: true,
    openWorldHint: true
  }),
  ctx_purge: Object.freeze({
    title: "Purge Indexed FTS5 Data by Scope",
    readOnlyHint: false,
    destructiveHint: true,
    idempotentHint: true,
    openWorldHint: false
  }),
  ctx_resume: Object.freeze({
    title: "Restore Post-Compaction Checkpoint or Event",
    readOnlyHint: false,
    destructiveHint: false,
    idempotentHint: true,
    openWorldHint: false
  }),
  ctx_search: Object.freeze({
    title: "Search Indexed FTS5 Snippets or Expand Chunks",
    readOnlyHint: true,
    destructiveHint: false,
    idempotentHint: true,
    openWorldHint: false
  }),
  ctx_stats: Object.freeze({
    title: "Report Context Savings & Feature ROI",
    readOnlyHint: false,
    destructiveHint: true,
    idempotentHint: true,
    openWorldHint: false
  })
});

export const RICH_TOOL_OVERRIDES = Object.freeze({
  batch_search: {
    description: [
      "Run 1-20 workspace text, safe-regex, glob, fuzzy-path, or read-only git queries concurrently.",
      "Use when: multi-pattern codebase or git-history discovery. Prefer read_slices for known paths/line spans, or ctx_search for indexed external docs/logs.",
      "Params: glob, fileType, caseSensitive, multiline, and outputMode apply only to 'text'/'regex'; contextLines applies only with outputMode 'content'; 'git' ignores all file filters and allows only read-only subcommands.",
      "Behavior & output: returns secret-redacted Markdown water-filled to <=8.8 KB in exact input order ('## Query 1 [type]'..'## Query N'). Per-query errors render inline without failing siblings; blocks sensitive files and honors .antigravityignore."
    ].join("\n"),
    propertyDescriptions: {
      cwd: "Absolute workspace root directory (defaults to active MCP workspace).",
      maxChars: "Total UTF-8 character budget across all combined results (default 8500, capped <=8.8 KB).",
      queries: "1 to 20 search specifications executed concurrently with fair water-fill budgeting.",
      "queries[]": "Single search query specification.",
      "queries[].type":
        "Search mode: 'text' (literal), 'regex' (ReDoS-checked), 'glob' (path pattern), 'fuzzy' (approximate file/symbol), or 'git' (read-only git args).",
      "queries[].pattern":
        "Literal term, regular expression, glob pattern, or space-separated read-only git arguments.",
      "queries[].path": "Optional workspace-relative subdirectory or file restricting this query.",
      "queries[].glob": "Optional filename glob filter (for example '*.ts' or '!dist/**').",
      "queries[].caseSensitive": "Case-sensitive matching toggle (defaults to case-insensitive).",
      "queries[].fileType": "Optional language/type shorthand filter (such as 'js', 'ts', 'py', 'md', 'json').",
      "queries[].multiline": "Allow regex patterns to match across newline boundaries.",
      "queries[].outputMode":
        "Verbosity: 'content' (lines with numbers, default), 'files_with_matches' (paths only), or 'count' (totals per file).",
      "queries[].sortBy": "Matched file ordering: 'path' (lexicographical default) or 'mtime' (newest first).",
      "queries[].contextLines": "Surrounding context lines (0-5) shown before and after each match.",
      "queries[].maxResults": "Maximum matches (1-200) returned for this query before truncation."
    }
  },
  apply_edits: {
    description: [
      "Modify, create, or overwrite 1-50 workspace files atomically with optional post-edit verification.",
      "Use when: code edits paired with a build or test check. Prefer run_checks for verification without file writes.",
      "Params: each edits[] entry accepts hunks or create (never both); overwrite applies only to create; verifyTimeoutSec/maxVerifyChars apply only with verify; dryRun previews diffs without writing and skips verify; duplicate hunk matches fail unless replaceAll is true.",
      "Behavior & output: rolls back the full batch on any failed file unless bestEffort is true; blocks path traversal, external symlinks, and sensitive files. Returns a <=8.8 KB secret-redacted Markdown diff summary plus verify output when run."
    ].join("\n"),
    propertyDescriptions: {
      cwd: "Absolute workspace root resolving relative paths and running verify.",
      edits: "Ordered batch of 1 to 50 per-file edit entries (group same-file hunks into one entry).",
      "edits[]": "Per-file edit operation targeting one workspace path.",
      "edits[].path": "Workspace-relative or in-workspace file path.",
      "edits[].hunks": "Non-overlapping exact replacement hunks for an existing file.",
      "edits[].hunks[]": "Single exact-match text replacement hunk.",
      "edits[].hunks[].target": "Exact existing substring (including whitespace) to locate.",
      "edits[].hunks[].replacement": "Replacement string substituted for target (empty string '' deletes target).",
      "edits[].hunks[].startLine": "Optional 1-based inclusive lower line bound for locating target.",
      "edits[].hunks[].endLine": "Optional 1-based inclusive upper line bound for locating target.",
      "edits[].hunks[].replaceAll": "Replace all matches in range when true (default false).",
      "edits[].create": "Full UTF-8 content for creating a file.",
      "edits[].overwrite": "Allow replacing an existing file when creating (default false).",
      dryRun: "Validate targets and return diff previews without writing disk changes (default false).",
      bestEffort: "Commit valid file edits even if sibling files fail validation (default false).",
      verify: "Optional shell command (such as 'npm test' or 'tsc --noEmit') run in cwd after edits commit.",
      verifyTimeoutSec: "Wall-clock timeout in seconds (1-170) for verify before killing its process tree.",
      maxVerifyChars: "Maximum UTF-8 characters (up to 7500) kept from filtered verify output."
    }
  },
  read_slices: {
    description: [
      "Extract symbol/diff outlines and exact 1-based inclusive line slices across multiple workspace files in one call.",
      "Use when: inspecting file structure or reading known line spans. Prefer batch_search when target paths or line numbers are unknown.",
      "Params: supply at least one of outlines, slices, or lineRanges; all three may be combined and share one water-filled maxChars budget. Shorthand lineRanges merge alongside structured slices, and end lines past EOF clamp cleanly to file length.",
      "Behavior & output: read-only, returning <=8.8 KB UTF-8 Markdown with per-file outline or numbered-line sections. Missing, binary, or sensitive files emit inline per-file error banners without aborting remaining files."
    ].join("\n"),
    propertyDescriptions: {
      cwd: "Absolute workspace root resolving relative file paths.",
      outlines: "Up to 40 source or .patch/.diff file paths for symbol/hunk outline extraction.",
      "outlines[]": "Workspace-relative or in-workspace file path to outline.",
      slices: "Up to 30 structured line-range read requests.",
      "slices[]": "Structured line-range request for one file.",
      "slices[].path": "Workspace-relative or in-workspace file path to slice.",
      "slices[].ranges": "One or more 1-based inclusive [startLine, endLine] intervals.",
      "slices[].ranges[]": "Two-element tuple [startLine, endLine] (1-based inclusive, startLine <= endLine).",
      "slices[].ranges[][]": "1-based positive line number.",
      lineRanges: "Up to 30 compact shorthand range strings ('path:1-25,60-95').",
      "lineRanges[]": "Compact range spec formatted as 'path:start-end[,start2-end2]'.",
      maxChars: "Maximum total UTF-8 characters across all outlines and slices (default 8500, capped <=8.8 KB)."
    }
  },
  run_checks: {
    description: [
      "Run 1-12 shell verification commands concurrently and return a redacted pass/fail Markdown report.",
      "Use when: parallel test, lint, or typecheck passes. Prefer ctx_batch for sequential FTS5-indexed logs, or ctx_execute for custom filtering scripts.",
      "Params: commands[].cwd resolves relative to top-level cwd; commands[].timeoutSec overrides top-level timeoutSec (all bounded by a 170s call deadline); outputMode switches between failure-focused 'compact' and unfiltered 'full'.",
      "Behavior & output: runs unsandboxed with host user filesystem/network privileges without fail-fast (pending checks past 170s become [SKIPPED]). Returns <=8.8 KB Markdown in input order: 'Checks: P/N passed[, F failed] (wall: Xms)' followed by per-check PASS lines or '## [FAIL (exit N)|TIMEOUT|ERROR|SKIPPED]' blocks."
    ].join("\n"),
    propertyDescriptions: {
      cwd: "Default absolute working directory for check commands.",
      commands: "1 to 12 shell check specifications executed concurrently.",
      "commands[]": "Single shell verification command specification.",
      "commands[].name": "Optional short label (such as 'unit' or 'lint') shown in the report.",
      "commands[].command": "Shell command string to execute.",
      "commands[].cwd": "Optional per-command working directory override.",
      "commands[].timeoutSec": "Optional per-command timeout in seconds (1-170).",
      concurrency: "Maximum parallel commands (1-8, default 4).",
      timeoutSec: "Default per-command timeout in seconds (1-170, default 60) before process-tree kill.",
      outputMode: "Compression mode: 'compact' (default; error anchors) or 'full' (unfiltered up to maxChars).",
      maxChars: "Maximum combined UTF-8 characters across all command outputs (default 8000, capped <=8.8 KB)."
    }
  },
  ctx_batch: {
    description: [
      "Run shell commands sequentially, index captured stdout/stderr into local SQLite FTS5, and return <=8.8 KB JSON.",
      "Use when: sequential build or migration steps emit large logs to persist and search. Prefer run_checks for concurrent checks, or ctx_execute for custom Python/JS filtering.",
      "Params: omitting queries puts per-command head/tail previews in content; supplying queries switches content to ranked '[ord N]' FTS5 matches from the new sourceId.",
      "Behavior & output: executes unsandboxed with host user filesystem/network privileges (may modify files or external state) without fail-fast, logging each exit code in '=== Command: <cmd> (exit: N) ==='. Redacts secrets before indexing; returns { commandsRun, sourceId, deduplicated, rawBytes, returnedBytes, content } (retrieve full logs via ctx_search with sourceId)."
    ].join("\n"),
    propertyDescriptions: {
      commands: "Non-empty ordered list of shell command strings.",
      cwd: "Absolute workspace directory for command execution (defaults to active workspace).",
      queries: "Optional FTS5 search queries run against the newly indexed batch output.",
      "commands[]": "Single shell command string executed in sequence.",
      "queries[]": "Keyword or phrase query matched against indexed command chunks."
    }
  },
  ctx_doctor: {
    description: [
      "Audit local SQLite WAL/FTS5 health, active config overrides, read-guard thresholds, project filter rules, and Node.js runtime status.",
      "Use when: troubleshooting indexing, config provenance, or .agy-dart/filters.json rules. Prefer ctx_stats for byte/token savings and feature ROI.",
      "Params: cwd binds workspace-local filters.json validation, memory-bank status, and session cutoffs; omitting cwd falls back to the active workspace root while still running global DB and runtime audits.",
      "Behavior & output: read-only; masks notification tokens and sensitive overrides before returning <=8.8 KB JSON { doctor, features, readGuard, readDedup, thinkingBurn, config, projectFilters, memoryBank, remoteNotify, safetyMonitor, runtimes }."
    ].join("\n"),
    propertyDescriptions: {
      cwd: "Optional absolute workspace directory for workspace-local diagnostics."
    }
  },
  ctx_execute: {
    description: [
      "Run a local script to filter or aggregate large (>16 KB) logs, JSON/CSV, or data dumps and index redacted output into SQLite FTS5.",
      "Use when: reducing bulky data before returning it to context. Prefer batch_search/read_slices for source code, or run_checks for test suites.",
      "Params: pass code or file (mutually exclusive); args applies only to file; omitting language infers it from file's extension or defaults to 'shell'; file targets enforce the sensitive-file deny guard.",
      "Behavior & output: runs unsandboxed with host user filesystem/network privileges, credential-stripped env, and timeout tree-kill. Non-zero exitCode or timeout sets ok:false (timedOut:true) yet still indexes output; returns <=8.8 KB JSON { ok, exitCode, elapsedMs, sourceId, rawBytes, returnedBytes, output } (query full output via ctx_search with sourceId)."
    ].join("\n"),
    propertyDescriptions: {
      intent: "Short goal statement (for example 'top 5 HTTP 500 endpoints') labeling and steering preview output.",
      language: "Runtime interpreter: 'javascript', 'nodejs', 'python', 'shell', 'powershell', or 'cmd'.",
      code: "Short inline script source (recommended <=5 lines).",
      file: "Path to a local script file to execute.",
      args: "Positional argv strings passed to the script file.",
      "args[]": "Single positional argument string.",
      cwd: "Absolute working directory for script execution (defaults to active workspace).",
      sessionId: "Optional session identifier metadata.",
      timeoutSec: "Execution timeout in seconds (1-300, default 30) before killing the process tree."
    }
  },
  ctx_index: {
    description: [
      "Chunk and store a URL, local file, directory tree, or raw text in local SQLite FTS5 with heading-aware splitting and SHA-256 deduplication.",
      "Use when: indexing long docs, specs, or web pages for repeated ctx_search queries. Prefer batch_search for live workspace code.",
      "Params: target source resolves strictly as url > path > content; glob and maxFiles apply only when path is a directory (ignored otherwise); label defaults to the sanitized url, path, or 'manual_index'.",
      "Behavior & output: writes only to local FTS5 (non-destructive, idempotent); enforces DNS-pinned SSRF checks on url fetches, blocks sensitive files in deny mode, and redacts secrets before storage. Returns JSON { sourceId, label, bytesTotal, chunkCount, deduplicated, message }, plus { filesIndexed, skipped, truncatedByMaxFiles } for directories."
    ].join("\n"),
    propertyDescriptions: {
      cwd: "Absolute workspace directory resolving relative path targets and worktree metadata.",
      path: "Local file or directory path to index (honors .antigravityignore and sensitive-file guards).",
      glob: "Optional directory glob filter (for example 'docs/**/*.md').",
      maxFiles: "Maximum files indexed from a directory (1-500, default 100).",
      url: "Public HTTP/HTTPS URL to fetch (SSRF-checked with DNS pinning) and index.",
      content: "Raw text or Markdown string to index directly.",
      label: "Human-readable source label stored with indexed chunks."
    }
  },
  ctx_purge: {
    description: [
      "Delete stored SQLite FTS5 sources, chunks, session checkpoints, and read caches within a chosen scope without touching workspace files.",
      "Use when: clearing sensitive or obsolete index records or reclaiming DB space. Prefer ctx_stats (reset:false) or ctx_doctor for non-destructive inspection.",
      "Params: scope controls active filters—'session' (default) uses sessionId or cwd; 'worktree' requires confirmed cwd and ignores sessionId; 'stale' uses olderThanDays across sessions; 'all' wipes the entire store and ignores cwd, sessionId, and olderThanDays.",
      "Behavior & output: permanently deletes matched local DB records; runs WAL checkpoint and VACUUM only when vacuum is true (or by default for 'all'). Returns JSON { ok, purged, vacuumed, checkpointStatus } with the target scope."
    ].join("\n"),
    propertyDescriptions: {
      cwd: "Absolute workspace directory for 'worktree' scope or 'session' lookup.",
      scope: "Deletion boundary: 'session' (default), 'worktree', 'stale', or 'all'.",
      sessionId: "Explicit session identifier for 'session' scope.",
      olderThanDays: "Retention age threshold in days (default 14) for 'stale' scope.",
      vacuum: "Run SQLite WAL checkpoint and VACUUM (defaults to true for 'all', false otherwise)."
    }
  },
  ctx_resume: {
    description: [
      "Recover post-compaction session state from local SQLite or inspect one recorded event by sequence number within <=8.8 KB JSON.",
      "Use when: restoring modified files, test/build status, and FTS5 handles after /compact or handoff. Prefer ctx_search to query indexed chunks.",
      "Params: sessionId overrides cwd for session resolution; passing seq selects single-event mode (skipping checkpoint recovery and cache reset), while omitting seq runs full recovery.",
      "Behavior & output: single-event mode is read-only and returns { event } (errors if seq is missing). Full recovery clears stale local read-dedup/snapshot caches (non-destructive, idempotent; leaves files, checkpoints, and FTS5 intact) and returns { sessionId, stats, sessionCheckpoint, recentSources, recentEvents } (zeroed/empty if no history, plus a hint when named checkpoints exist)."
    ].join("\n"),
    propertyDescriptions: {
      cwd: "Absolute workspace directory for workspace-scoped session lookup.",
      seq: "1-based event sequence number for single-event inspection.",
      sessionId: "Explicit conversation or session identifier."
    }
  },
  ctx_search: {
    description: [
      "Search indexed SQLite FTS5 content via hybrid BM25 + trigram ranking or expand a contiguous chunk window within <=8.8 KB JSON.",
      "Use when: querying docs, URLs, or logs from ctx_index, ctx_execute, or ctx_batch. Prefer batch_search/read_slices for live workspace files.",
      "Params: ord switches modes—setting ord requires sourceId, uses contextChunks, and ignores queries/limit/offset; omitting ord requires non-empty queries, treats sourceId as an optional filter, and applies limit/offset; scope applies to both ('worktree' requires confirmed cwd).",
      "Behavior & output: read-only FTS5 lookup. Chunk-window returns { mode: 'chunk_window', sourceId, found, startOrd, endOrd, chunkCount, hasPrev, hasNext, chunks } (found:false if missing); search returns { queries, totalMatches, returned, offset, hits } with sourceId, ord, title, score, and snippet."
    ].join("\n"),
    propertyDescriptions: {
      cwd: "Absolute workspace directory resolving 'session' or 'worktree' scopes.",
      queries: "Keyword, phrase, or CJK search strings fused via BM25 + trigram ranking.",
      "queries[]": "Single search query string.",
      sourceId: "Indexed source identifier (from ctx_index/ctx_execute/ctx_batch/ctx_search).",
      ord: "Zero-based chunk ordinal for contiguous chunk-window expansion.",
      byteOffset: "UTF-8 byte offset within the target chunk. Use nextByteOffset with the same sourceId and ord to continue a partial body.",
      sessionId: "Explicit session for indexed sources. For instructions, use the ID from ctx_resume.userConstraintLookup.",
      contextChunks: "Neighbor chunks (0-3, default 0) included before and after ord.",
      scope: "Visibility boundary: 'session' (default), 'worktree', or 'all'.",
      limit: "Maximum ranked hits per page (default 5).",
      offset: "Zero-based pagination offset into ranked hits (default 0)."
    }
  },
  ctx_stats: {
    description: [
      "Report cumulative context-window byte/token savings, read-dedup efficiency, and per-feature ROI for a session, with optional reset.",
      "Use when: auditing token reduction or zeroing one session baseline. Prefer ctx_doctor for DB/config health, or ctx_purge for worktree, stale, or full-store cleanup.",
      "Params: sessionId overrides cwd (omitting both targets the active workspace session); reset:true scopes deletion strictly to that resolved session without affecting other sessions.",
      "Behavior & output: read-only unless reset is true, which purges the resolved session's telemetry, checkpoints, and FTS5 indexes before snapshotting. Returns JSON { stats, ghost, featureRoi, report } with calls, totalRawBytes, totalReturnedBytes, keptOutBytes, tokensKeptOut, savingsPercent, breakdown, and ghost recall ratios."
    ].join("\n"),
    propertyDescriptions: {
      cwd: "Absolute workspace directory for workspace-scoped session lookup.",
      reset: "Purge the resolved session before snapshotting when true (default false).",
      sessionId: "Explicit conversation or session identifier."
    }
  }
});

function cloneAndEnrichSchemaNode(node, descMap, pathPrefix = "") {
  if (!node || typeof node !== "object" || Array.isArray(node)) return node;
  const out = { ...node };
  if (pathPrefix && Object.hasOwn(descMap, pathPrefix) && typeof descMap[pathPrefix] === "string") {
    out.description = descMap[pathPrefix];
  }
  if (out.properties && typeof out.properties === "object" && !Array.isArray(out.properties)) {
    const nextProps = {};
    for (const [propName, propSchema] of Object.entries(out.properties)) {
      const childPath = pathPrefix ? `${pathPrefix}.${propName}` : propName;
      nextProps[propName] = cloneAndEnrichSchemaNode(propSchema, descMap, childPath);
    }
    out.properties = nextProps;
  }
  if (out.items && typeof out.items === "object" && !Array.isArray(out.items)) {
    const itemPath = pathPrefix ? `${pathPrefix}[]` : "[]";
    out.items = cloneAndEnrichSchemaNode(out.items, descMap, itemPath);
  }
  return out;
}

export function enrichToolDefinition(rawDef, { profile = "compact" } = {}) {
  if (!rawDef || typeof rawDef !== "object" || profile !== "full") {
    return rawDef;
  }
  const name = rawDef.name;
  const rich = Object.hasOwn(RICH_TOOL_OVERRIDES, name) ? RICH_TOOL_OVERRIDES[name] : null;
  const annotations = Object.hasOwn(TOOL_ANNOTATIONS, name) ? TOOL_ANNOTATIONS[name] : null;
  const enriched = {
    ...rawDef,
    ...(rich?.description ? { description: rich.description } : {}),
    ...(rawDef.inputSchema
      ? {
          inputSchema: cloneAndEnrichSchemaNode(
            rawDef.inputSchema,
            rich?.propertyDescriptions || {},
            ""
          )
        }
      : {}),
    ...(annotations ? { annotations: { ...annotations } } : {})
  };
  return stableSortObject(enriched);
}
