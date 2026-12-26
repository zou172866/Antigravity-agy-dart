package contexttools

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"

	"agy-dart/internal/mcp"
)

const (
	CompactInstructions = "Use ctx_execute for >16 KB data, ctx_index+ctx_search for long docs, ctx_resume after /compact."
	FullInstructions    = "Workspace & context suite (<=8.8 KB UTF-8 responses, secret-redacted): use batch_search and read_slices for live codebase discovery, apply_edits and run_checks for atomic edits and concurrent verification, ctx_execute or ctx_batch to filter >16 KB logs/data locally, ctx_index + ctx_search for long docs/URLs, ctx_resume after compaction, and ctx_doctor/ctx_stats/ctx_purge for health, savings, and cleanup."

	MCPAppResourceURI = "ui://agy-dart/diagnostics.html"
)

type toolSpec struct {
	name        string
	compactDesc string
	fullDesc    string
	fullJSON    string
	annotations string
	uiURI       string
}

var toolSpecs = []toolSpec{
	{
		name:        "ctx_batch",
		compactDesc: "Run shell commands in order; index output, return preview/query hits.",
		fullDesc: "Run shell commands sequentially, index captured stdout/stderr into local SQLite FTS5, and return <=8.8 KB JSON.\n" +
			"Use when: sequential build or migration steps emit large logs to persist and search. Prefer run_checks for concurrent checks, or ctx_execute for custom Python/JS filtering.\n" +
			"Params: omitting queries puts per-command head/tail previews in content; supplying queries switches content to ranked '[ord N]' FTS5 matches from the new sourceId.\n" +
			"Behavior & output: executes unsandboxed with host user filesystem/network privileges (may modify files or external state) without fail-fast, logging each exit code in '=== Command: <cmd> (exit: N) ==='. Redacts secrets before indexing; returns { commandsRun, sourceId, deduplicated, rawBytes, returnedBytes, content } (retrieve full logs via ctx_search with sourceId).",
		fullJSON:    `{"type":"object","properties":{"commands":{"type":"array","description":"Non-empty ordered list of shell command strings.","items":{"type":"string","description":"Single shell command string executed in sequence."}},"cwd":{"type":"string","description":"Absolute workspace directory for command execution (defaults to active workspace)."},"queries":{"type":"array","description":"Optional FTS5 search queries run against the newly indexed batch output.","items":{"type":"string","description":"Keyword or phrase query matched against indexed command chunks."}}},"required":["commands"]}`,
		annotations: `{"title":"Run Sequential Commands & Index Output","readOnlyHint":false,"destructiveHint":true,"idempotentHint":false,"openWorldHint":true}`,
	},
	{
		name:        "ctx_doctor",
		compactDesc: "Check DB, config and runtime health.",
		fullDesc: "Audit local SQLite WAL/FTS5 health, active config overrides, read-guard thresholds, project/global filter rules, and local runtime status.\n" +
			"Use when: troubleshooting indexing, config provenance, or .agy-dart/filters.json (~/.agy-dart/filters.json) rules. Prefer ctx_stats for byte/token savings and feature ROI.\n" +
			"Params: cwd binds workspace-local filters.json validation, memory-bank status, and session cutoffs; omitting cwd falls back to the active workspace root while still running global filters, DB, and runtime audits.\n" +
			"Behavior & output: read-only; masks notification tokens and sensitive overrides before returning <=8.8 KB JSON { doctor, features, readGuard, readDedup, thinkingBurn, config, projectFilters, globalFilters, memoryBank, remoteNotify, safetyMonitor, runtimes }.",
		fullJSON:    `{"type":"object","properties":{"cwd":{"type":"string","description":"Optional absolute workspace directory for workspace-local diagnostics."}}}`,
		annotations: `{"title":"Diagnose Database, Config & Runtime Health","readOnlyHint":true,"destructiveHint":false,"idempotentHint":true,"openWorldHint":false}`,
		uiURI:       MCPAppResourceURI,
	},
	{
		name:        "ctx_execute",
		compactDesc: "Filter large data locally; preview & index. Give intent first; >5 lines: scratch/OS temp file+args.",
		fullDesc: "Run a local script to filter or aggregate large (>16 KB) logs, JSON/CSV, or data dumps and index redacted output into SQLite FTS5.\n" +
			"Use when: reducing bulky data before returning it to context. Prefer batch_search/read_slices for source code, or run_checks for test suites.\n" +
			"Params: pass code or file (mutually exclusive); args applies only to file; omitting language infers it from file's extension or defaults to 'shell'; file targets enforce the sensitive-file deny guard.\n" +
			"Behavior & output: runs unsandboxed with host user filesystem/network privileges, credential-stripped env, and timeout tree-kill. Non-zero exitCode or timeout sets ok:false (timedOut:true) yet still indexes output; returns <=8.8 KB JSON { ok, exitCode, elapsedMs, sourceId, rawBytes, returnedBytes, output } (query full output via ctx_search with sourceId).",
		fullJSON:    `{"type":"object","properties":{"intent":{"type":"string","description":"Short goal statement (for example 'top 5 HTTP 500 endpoints') labeling and steering preview output."},"language":{"type":"string","description":"Runtime interpreter: 'javascript', 'nodejs', 'python', 'shell', 'powershell', or 'cmd'.","enum":["javascript","nodejs","python","shell","powershell","cmd"]},"code":{"type":"string","description":"Short inline script source (recommended <=5 lines)."},"file":{"type":"string","description":"Path to a local script file to execute."},"args":{"type":"array","description":"Positional argv strings passed to the script file.","items":{"type":"string","description":"Single positional argument string."}},"cwd":{"type":"string","description":"Absolute working directory for script execution (defaults to active workspace)."},"sessionId":{"type":"string","description":"Optional session identifier metadata."},"timeoutSec":{"type":"integer","description":"Execution timeout in seconds (1-300, default 30) before killing the process tree.","minimum":1,"maximum":300}}}`,
		annotations: `{"title":"Filter Large Data via Local Script Execution","readOnlyHint":false,"destructiveHint":true,"idempotentHint":false,"openWorldHint":true}`,
	},
	{
		name:        "ctx_index",
		compactDesc: "Index file/dir/URL/text for ctx_search.",
		fullDesc: "Chunk and store a URL, local file, directory tree, or raw text in local SQLite FTS5 with heading-aware splitting and SHA-256 deduplication.\n" +
			"Use when: indexing long docs, specs, or web pages for repeated ctx_search queries. Prefer batch_search for live workspace code.\n" +
			"Params: target source resolves strictly as url > path > content; glob and maxFiles apply only when path is a directory (ignored otherwise); label defaults to the sanitized url, path, or 'manual_index'.\n" +
			"Behavior & output: writes only to local FTS5 (non-destructive, idempotent); enforces DNS-pinned SSRF checks on url fetches, blocks sensitive files in deny mode, and redacts secrets before storage. Returns JSON { sourceId, label, bytesTotal, chunkCount, deduplicated, message }, plus { filesIndexed, skipped, truncatedByMaxFiles } for directories.",
		fullJSON:    `{"type":"object","properties":{"cwd":{"type":"string","description":"Absolute workspace directory resolving relative path targets and worktree metadata."},"path":{"type":"string","description":"Local file or directory path to index (honors .antigravityignore and sensitive-file guards)."},"glob":{"type":"string","description":"Optional directory glob filter (for example 'docs/**/*.md')."},"maxFiles":{"type":"integer","description":"Maximum files indexed from a directory (1-500, default 100).","minimum":1,"maximum":500},"url":{"type":"string","description":"Public HTTP/HTTPS URL to fetch (SSRF-checked with DNS pinning) and index."},"content":{"type":"string","description":"Raw text or Markdown string to index directly."},"label":{"type":"string","description":"Human-readable source label stored with indexed chunks."},"sessionId":{"type":"string","description":"Optional session identifier scoping the indexed source."}}}`,
		annotations: `{"title":"Index Files, Directories, URLs or Text into FTS5","readOnlyHint":false,"destructiveHint":false,"idempotentHint":true,"openWorldHint":true}`,
	},
	{
		name:        "ctx_purge",
		compactDesc: "Delete indexed data by scope (default: session).",
		fullDesc: "Delete stored SQLite FTS5 sources, chunks, session checkpoints, and read caches within a chosen scope without touching workspace files.\n" +
			"Use when: clearing sensitive or obsolete index records or reclaiming DB space. Prefer ctx_stats (reset:false) or ctx_doctor for non-destructive inspection.\n" +
			"Params: scope controls active filters—'session' (default) uses sessionId or cwd; 'worktree' requires confirmed cwd and ignores sessionId; 'stale' uses olderThanDays across sessions; 'all' wipes the entire store and ignores cwd, sessionId, and olderThanDays.\n" +
			"Behavior & output: permanently deletes matched local DB records; runs WAL checkpoint and VACUUM only when vacuum is true (or by default for 'all'). Returns JSON { ok, purged, vacuumed, checkpointStatus } with the target scope.",
		fullJSON:    `{"type":"object","properties":{"cwd":{"type":"string","description":"Absolute workspace directory for 'worktree' scope or 'session' lookup."},"scope":{"type":"string","description":"Deletion boundary: 'session' (default), 'worktree', 'stale', or 'all'.","enum":["session","worktree","all","stale"]},"sessionId":{"type":"string","description":"Explicit session identifier for 'session' scope."},"olderThanDays":{"type":"integer","description":"Retention age threshold in days (default 14) for 'stale' scope."},"vacuum":{"type":"boolean","description":"Run SQLite WAL checkpoint and VACUUM (defaults to true for 'all', false otherwise)."}}}`,
		annotations: `{"title":"Purge Indexed FTS5 Data by Scope","readOnlyHint":false,"destructiveHint":true,"idempotentHint":true,"openWorldHint":false}`,
	},
	{
		name:        "ctx_resume",
		compactDesc: "Restore post-/compact state or fetch event by seq.",
		fullDesc: "Recover post-compaction session state from local SQLite or inspect one recorded event by sequence number within <=8.8 KB JSON.\n" +
			"Use when: restoring modified files, test/build status, and FTS5 handles after /compact or handoff. Prefer ctx_search to query indexed chunks.\n" +
			"Params: sessionId overrides cwd for session resolution; passing seq selects single-event mode (skipping checkpoint recovery and cache reset), while omitting seq runs full recovery.\n" +
			"Behavior & output: single-event mode is read-only and returns { event } (errors if seq is missing). Full recovery clears stale local read-dedup/snapshot caches (non-destructive, idempotent; leaves files, checkpoints, and FTS5 intact) and returns { sessionId, stats, sessionCheckpoint, recentSources, recentEvents } (zeroed/empty if no history, plus a hint when named checkpoints exist).",
		fullJSON:    `{"type":"object","properties":{"cwd":{"type":"string","description":"Absolute workspace directory for workspace-scoped session lookup."},"seq":{"type":"integer","description":"1-based event sequence number for single-event inspection."},"sessionId":{"type":"string","description":"Explicit conversation or session identifier."}}}`,
		annotations: `{"title":"Restore Post-Compaction Checkpoint or Event","readOnlyHint":false,"destructiveHint":false,"idempotentHint":true,"openWorldHint":false}`,
	},
	{
		name:        "ctx_search",
		compactDesc: "Search ranked snippets (JIT path/URL) or expand chunk by sourceId+ord.",
		fullDesc: "Search indexed SQLite FTS5 content via hybrid BM25 + trigram ranking or expand a contiguous chunk window within <=8.8 KB JSON.\n" +
			"Use when: querying docs, URLs, or logs from ctx_index, ctx_execute, ctx_batch, or on-the-fly via JIT path. Prefer batch_search/read_slices for live workspace code.\n" +
			"Params: ord switches modes—setting ord requires sourceId, uses contextChunks, and ignores queries/limit/offset; omitting ord requires non-empty queries, treats sourceId/path as scope filters (path accepts a file, directory, URL, or array of targets for JIT indexing with mtime/size freshness), and applies reverse/limit/offset; scope applies to both ('worktree' requires confirmed cwd).\n" +
			"Behavior & output: chunk-window returns { mode: 'chunk_window', sourceId, found, startOrd, endOrd, chunkCount, hasPrev, hasNext, chunks } (found:false if missing); search returns { queries, totalMatches, returned, offset, hits } with sourceId, ord, title, startLine, endLine, context, score, and snippet.",
		fullJSON:    `{"type":"object","properties":{"cwd":{"type":"string","description":"Absolute workspace directory resolving 'session' or 'worktree' scopes."},"queries":{"type":"array","description":"Keyword, phrase, or CJK search strings fused via BM25 + trigram ranking.","items":{"type":"string","description":"Single search query string."}},"path":{"oneOf":[{"type":"string"},{"type":"array","items":{"type":"string"}}],"description":"Optional local file, directory, HTTP/HTTPS URL, or array of targets to JIT-index (reusing unchanged sources) and scope the search."},"reverse":{"type":"boolean","description":"Return matching hits in reverse chronological/document order (created_ts DESC, ord DESC) instead of RRF relevance order (ideal for logs)."},"sourceId":{"type":"string","description":"Indexed source identifier (from ctx_index/ctx_execute/ctx_batch/ctx_search)."},"ord":{"type":"integer","description":"Zero-based chunk ordinal for contiguous chunk-window expansion.","minimum":0},"byteOffset":{"type":"integer","description":"UTF-8 byte offset within the target ord chunk for lossless continuation.","minimum":0},"contextChunks":{"type":"integer","description":"Neighbor chunks (0-3, default 0) included before and after ord.","minimum":0,"maximum":3},"sessionId":{"type":"string","description":"Optional session identifier for session-scoped instruction recovery."},"scope":{"type":"string","description":"Visibility boundary: 'session' (default), 'worktree', or 'all'.","enum":["session","worktree","all"]},"limit":{"type":"integer","description":"Maximum ranked hits per page (default 5)."},"offset":{"type":"integer","description":"Zero-based pagination offset into ranked hits (default 0)."}}}`,
		annotations: `{"title":"Search Indexed FTS5 Snippets or Expand Chunks","readOnlyHint":false,"destructiveHint":false,"idempotentHint":true,"openWorldHint":true}`,
	},
	{
		name:        "ctx_stats",
		compactDesc: "Report context savings (reset purges session).",
		fullDesc: "Report cumulative context-window byte/token savings, read-dedup efficiency, and per-feature ROI for a session, with optional reset.\n" +
			"Use when: auditing token reduction or zeroing one session baseline. Prefer ctx_doctor for DB/config health, or ctx_purge for worktree, stale, or full-store cleanup.\n" +
			"Params: sessionId overrides cwd (omitting both targets the active workspace session); aggregate values 'app', 'all', and 'lifetime' are read-only and reject reset:true. reset:true scopes deletion strictly to the resolved single session.\n" +
			"Behavior & output: read-only unless reset is true, which purges the resolved session's telemetry, checkpoints, and FTS5 indexes before snapshotting. Returns JSON { stats, ghost, featureRoi, netRoi, report } with calls, totalRawBytes, totalReturnedBytes, keptOutBytes, tokensKeptOut, savingsPercent, breakdown, ghost recall ratios, and tool-loading Net ROI.",
		fullJSON:    `{"type":"object","properties":{"cwd":{"type":"string","description":"Absolute workspace directory for workspace-scoped session lookup."},"reset":{"type":"boolean","description":"Purge the resolved session before snapshotting when true (default false)."},"sessionId":{"type":"string","description":"Explicit conversation or session identifier."}}}`,
		annotations: `{"title":"Report Context Savings & Feature ROI","readOnlyHint":false,"destructiveHint":true,"idempotentHint":true,"openWorldHint":false}`,
		uiURI:       MCPAppResourceURI,
	},
}

func deriveCompactSchemaJSON(full string) json.RawMessage {
	dec := json.NewDecoder(strings.NewReader(full))
	dec.UseNumber()
	var buf bytes.Buffer
	if err := writeCompactSchemaValue(dec, &buf, false, 0); err != nil {
		panic(err)
	}
	return json.RawMessage(buf.Bytes())
}

func writeCompactSchemaValue(dec *json.Decoder, buf *bytes.Buffer, isTopProps bool, depth int) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	switch v := tok.(type) {
	case json.Delim:
		switch v {
		case '{':
			buf.WriteByte('{')
			first := true
			for dec.More() {
				kTok, kErr := dec.Token()
				if kErr != nil {
					return kErr
				}
				key := kTok.(string)
				drop := false
				if isTopProps {
					drop = key == "toolSummary"
				} else {
					switch key {
					case "description", "minimum", "maximum", "minItems", "maxItems":
						drop = true
					}
				}
				if drop {
					var discard json.RawMessage
					if dErr := dec.Decode(&discard); dErr != nil {
						return dErr
					}
					continue
				}
				if !first {
					buf.WriteByte(',')
				}
				first = false
				kb, _ := json.Marshal(key)
				buf.Write(kb)
				buf.WriteByte(':')
				if err := writeCompactSchemaValue(dec, buf, depth == 0 && key == "properties", depth+1); err != nil {
					return err
				}
			}
			_, err = dec.Token()
			if err != nil && err != io.EOF {
				return err
			}
			buf.WriteByte('}')
			return nil
		case '[':
			buf.WriteByte('[')
			first := true
			for dec.More() {
				if !first {
					buf.WriteByte(',')
				}
				first = false
				if err := writeCompactSchemaValue(dec, buf, false, depth+1); err != nil {
					return err
				}
			}
			_, err = dec.Token()
			if err != nil && err != io.EOF {
				return err
			}
			buf.WriteByte(']')
			return nil
		}
	default:
		b, mErr := json.Marshal(v)
		if mErr != nil {
			return mErr
		}
		buf.Write(b)
		return nil
	}
	return nil
}

func buildTool(spec toolSpec, profile mcp.Profile, call func(mcp.Tool) mcp.Tool) mcp.Tool {
	desc := spec.compactDesc
	if profile == mcp.Full {
		desc = spec.fullDesc
	}
	t := mcp.Tool{
		Name:        spec.name,
		Description: desc,
		Schema: mcp.Schema{
			Compact:     deriveCompactSchemaJSON(spec.fullJSON),
			Full:        json.RawMessage(spec.fullJSON),
			Annotations: json.RawMessage(spec.annotations),
		},
	}
	if spec.uiURI != "" {
		t.UI = &mcp.UIResource{ResourceURI: spec.uiURI}
	}
	return call(t)
}
