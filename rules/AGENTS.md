# agy-dart

Follow workspace and user global rules first. Use startup snapshot; call exposed tools (pass `toolSummary`) or `call_mcp_tool`:

- `agy-dart_fast` (`cwd`, <=8.8 KB): >=2 searches (`batch_search`), edits+`verify` (`apply_edits`), short checks (`run_checks`); `run_command` for >60s/async (`WaitMsBeforeAsync <= 2000`).
- Reads: `read_file` (`StartLine`/`EndLine`, <=300 lines unknown files/docs/logs, <=45 KiB/800; +top imports/types before edits; `allowed_tool`, 0 review) single/external; `read_slices({outlines})` batches; delegate huge reviews.
- `agy-dart_context`: `ctx_index`+`ctx_search` (long docs/URLs);
  - `ctx_execute`: `{cwd, intent?, language?, code?, file?, args?, timeoutSec?: 1..300}` (>16 KB logs/JSON/CSV/API): intent first; <=5 lines inline, else `file` + `args` in `<Artifact Directory Path>/scratch/...` (`<appDataDir>/brain/<conversation-id>/scratch/...`) or OS temp.
- Parallelize independent work (`agy-dart_fast` over `&&` only for in-workspace read-only searches/short checks, not external worktrees/build-test chains; cap git log/diff/cat); skip duplicate reads/checks (except independent verify/review); fix all errors before rerun, never skip checks.

Never pause mid-task for `/compact`; post-compact call `ctx_resume` (`sessionId` on shared hosts) only for full checkpoint/FTS5 handles beyond `[agy-dart post-compact anchor]`. >150k tok: delegate images; hand off fresh window after push/PR/browser/escalation chains.
