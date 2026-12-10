---
name: formal-index-coherence
description: "Load before changing or reviewing any cache, index, watcher or invalidation code behind batch_search, read_slices or apply_edits in internal/fasttools/, internal/index/, internal/search/, internal/slice/, or any in-process mirror of the SQLite store in internal/store/ (FTS5, PRAGMA data_version). Model-checks the coherence design with TLA+ TLC and runs a differential check of the real Go agy-dart mcp fast server against a fresh disk scan, so a change that can serve a stale read or miss an invalidation is caught."
---

# formal-index-coherence

A cached or indexed answer from agy-dart must equal what a fresh read of the disk (or database) would give.
A stale answer is silent: the agent edits code from text that is no longer in the file.
Tests rarely reach the orderings that cause it (a write between two awaits, a late or lost watcher event, a commit from another process), so this skill checks them exhaustively in a small model and randomly against the real server.

## What is checked

| Property | Plain meaning | Harm if broken |
|---|---|---|
| `NoStaleReadAfterBarrier` | A finished query never returns a file older than what the engine could know when its sync barrier ran: every change `stat` can see, every `apply_edits` that already returned, every delivered watcher event, everything covered by an overflow. | Search hits and slices that no longer match the file. |
| `OverflowForcesRebuild` | After the watcher reports overflow or an error, the next query answers from a full rebuild, never from entries cached before it. | Lost events leave entries stale with nothing left to correct them. |
| `CrossProcessDataVersionCoherence` | A mirror read returns at least what was committed, by any process, when it checked `PRAGMA data_version`. | `ctx_search` misses rows another agy-dart process just indexed. |
| `SearchCacheCoherence` | A completed `batch_search` (across `ColdSearch`, `Pool` builds/evictions, `ws.Sync()`, `ws.ID()`, `ws.Generation()`, `Pool.Revision`, `skippedBinary`, and `SearchCache`) never returns a file version older than what was stat-visible, `apply_edits`-written, or built when its barrier ran. | `batch_search` serves stale search results after an external write or `Pool` eviction. |

Two checks, both needed:

- `spec/IndexCoherence.tla` is the design. TLC tries every order of the modelled steps inside the bounds.
- `scripts/check-coherence.go` drives the real compiled `agy-dart mcp fast` server over stdio NDJSON. It cannot try every order, but it runs the exact MCP calls users invoke.

## Does your change touch it

Run both checks when a diff touches any of these. Sync commit: `6bb6217`

| Code | Model step or check |
|---|---|
| `internal/fasttools/batch_search.go`, `internal/fasttools/fasttools.go` (`SearchCache`), `internal/search/`, `internal/index/` (`Pool`, `Workspace.ID`, `Workspace.Generation`, `Pool.Revision`, `skippedBinary`, `Sync`, `Invalidate`) | `BarrierRead` with `StatSweep`; `CacheSpec` (`CacheSearchStart`, `CachePoolEvict`, `CachePoolBuild`, `SyncBeforeCacheGet`, `MonotonicWsID`, `PreReadStat`, `CacheEpochGuard`); checker |
| `internal/fasttools/read_slices.go`, `internal/slice/` | `BarrierRead` with `StatSweep`; checker |
| `internal/fasttools/apply_edits.go`, `internal/edit/` | `ApplyEditsWrite` then `ApplyEditsInvalidate`; `CacheApplyEdits` (`ClearCacheOnApplyEdits`); checker |
| any new watcher use, dirty set, generation or epoch counter, persistent index in `internal/index/` or `internal/fasttools/` | `WatcherDeliver`, `WatcherOverflow`, `dirty`, `gen`, `epoch`, `BarrierCommitAndServe` |
| any in-process copy of rows from `internal/store/` or `internal/contexttools/`, any use of `PRAGMA data_version` to skip a query | `MirrorCheck`, `MirrorRefreshAndServe`, `OwnCommit`, `ExternalCommit` |

## Run the checks

From the repo root. Needs Go 1.22+, Java 11+, git, and `tla2tools.jar`
(TLC 2.19, TLA+ release v1.7.4 at https://github.com/tlaplus/tlaplus/releases; the first output line must read `TLC2 Version 2.19`). `run-tlc.go` checks `--jar`, then `TLA2TOOLS_JAR`, then `TLA2TOOLS`.

```powershell
$env:TLA2TOOLS_JAR = "<path to tla2tools.jar>"
go run .agents/skills/formal-index-coherence/scripts/run-tlc.go
go run .agents/skills/formal-index-coherence/scripts/run-tlc.go --mutants
go run .agents/skills/formal-index-coherence/scripts/check-coherence.go
```

| Command | Passes when | Time on the reference machine (8 cores) |
|---|---|---|
| `run-tlc.go` | last line is `PASS: TLC found no violation in any configuration`. `IndexCoherence.cfg`: 565,892 distinct states; `IndexCoherenceDeep.cfg`: 4,486,549; `IndexCoherenceCache.cfg`: 70,430 (`CacheSpec`, `SearchCacheCoherence`). | 19 s |
| `run-tlc.go --mutants` | twelve `CAUGHT` lines. Each sets one guard to `FALSE` and must violate the property that guards it. | 12 s |
| `check-coherence.go` | last line starts with `PASS:`; exit code 0. Drives `git-workspace`, `plain-workspace` (including `bin/sample.bin` binary/text transitions and repeat-query cache hits), and `evict-target` (5-workspace `Pool` eviction). | 12 s |

The state counts change only when the spec or a `.cfg` changes; a different count with unchanged files means a different TLC version.

`check-coherence.go` prints its seed. Options: `--seed N` replays a run, `--steps N` (default 60 per workspace), `--bin <path>` uses a prebuilt `agy-dart` binary instead of building `./cmd/agy-dart`, `--workspace <repo>` sets the repo root, `--stealth` restores mtime after same-length direct writes, `--keep` preserves the temp sandbox.
It works in a temp directory and redirects `HOME`, `USERPROFILE`, `AGY_DART_DB_PATH`, and `AGY_DART_CONFIG_PATH` there, so it never touches `~/.agy-dart/` or `~/.gemini/`.

## What the model says

Guards are constants in `IndexCoherence.cfg`, all `TRUE`. Each is a rule the implementation must keep.

| Guard | Rule for the code | What happens without it |
|---|---|---|
| `StatSweep` | Before serving, compare the stat signature (size, mtime in ns, inode) of every indexed path in the query's scope, not only the dirty ones. | A watcher event is still queued; the query serves the old content. |
| `SyncInvalidate` | `apply_edits` marks its paths dirty before it returns. | A same-length edit inside one mtime tick is invisible to `stat`; the next query serves the old content. |
| `GenGuard` | A reindex clears dirty marks only if the generation counter did not move since it read the disk. | An invalidation that arrives while a reindex is between "read" and "store" is erased. |
| `OverflowRebuild` | Overflow or watcher error sets a flag; the next barrier re-arms the watcher, then rescans everything. | Lost events are never replayed. |
| `CheckDataVersion` | Read `PRAGMA data_version` before every mirror read; refresh when it differs. | Commits from other processes are never seen. |
| `DvBeforeContent` | On refresh, record the `data_version` read before the rows, or read both in one transaction. | A commit between the two reads leaves old rows filed under the new version, stale until the next commit. |
| `OwnWriteInvalidate` | Every write through our own connection invalidates the mirror. | SQLite does not advance `data_version` for the connection that wrote; our own writes stay invisible. |
| `SyncBeforeCacheGet` | `batch_search` calls `ws.Sync()` before reading `ws.Generation()` and checking `SearchCache`. | `SearchCache.Get` hits an old `gen=` entry before `ws.Sync()` detects external edits. |
| `ClearCacheOnApplyEdits` | `apply_edits` clears `SearchCache` before returning. | When `ws == nil` (`ColdSearch` cache path), a same-length same-mtime `apply_edits` stays cached until TTL. |
| `MonotonicWsID` | `BuildWorkspace` assigns a monotonic `Workspace.id` (`ws=%d\|gen=%d`) and `Pool.Revision` keys `cold=%d` entries. | Rebuilding after `Pool` eviction resets `generation=1` and collides with stale pre-eviction `SearchCache` entries. |
| `PreReadStat` | When `ws == nil`, `batch_search` captures `collectTrackedStats` and `Pool.Revision` before `search.Run` and re-verifies before `PutIfEpoch`. | A concurrent write between `ColdSearch` read and post-read `os.Stat` caches stale text under the new stat signature. |
| `CacheEpochGuard` | `SearchCache.Clear()` bumps `epoch` and `PutIfEpoch` rejects stale epochs captured before `search.Run`. | A stealth `apply_edits` between `ColdSearch` start and `PutIfEpoch` is overwritten by the in-flight stale read. |

## Reading a result

Read every TLC result with `/statechart`: it turns a violation into the shortest path in plain words, and draws the state diagram when the check passes.

`run-tlc.go --break <Guard>` prints the full trace of one broken variant, for example `--break OverflowRebuild`.

When `run-tlc.go` fails after you edited the spec, decide which it is:

- Real design bug: every step of the trace is something the code, the OS or another process can really do. Describe it in code words (`ExternalWrite` = another process writes the file; `WatcherDeliver` = the watcher callback runs; `BarrierRead` and `BarrierCommitAndServe` = the two halves of the pre-query sync, with awaits between). Fix the design, not the property.
- Modelling error: a step cannot happen in the code, for example two steps the code performs with no yield between them appear split, or the reverse. Fix the model and say why in a comment. Then run `--mutants`: all twelve must still be caught.

When `check-coherence.go` prints `STALE OR WRONG ANSWER`, it names the step, the function, what is on disk and what was returned, and a `reproduce:` command. That is a bug in the server unless the server's output format changed; a format change shows up as exit code 2 with a parse message instead.

Never weaken a property, drop a mutant or add a wait between the write and the query to get a pass.

## When the change is deliberate

- Renamed or moved functions: update the table in "Does your change touch it".
- New mechanism (watcher, dirty set, mirror): model its steps in `IndexCoherence.tla` with the atomicity the code has (one model step = code with no yield or other process in between), add a guard constant and a line in `guards` in `run-tlc.go` so its removal is seen to fail.
- The persistent index only engages above some workspace size: raise `pathPool` in `check-coherence.go` so the checked workspace crosses that size, then prove the checker still bites by running it with `--bin` against a scratch binary whose staleness check is removed.
- A weaker freshness promise (for example "eventually fresh after the watcher delivers") is a product decision for the user, not an edit to this spec.

## Scope and limits

- Bounds: 2 files, at most 2 writes (4 in the deep run), 1 overflow (2 in the deep run), 2 database commits, 1 `Pool` eviction (`IndexCoherenceCache.cfg`), one query and one `apply_edits` in flight. Passing covers these bounds, not every size.
- A content version stands for any change: create, edit, delete. Path-level effects (renames, directory moves, ignore files, symlinks) are not modelled.
- Assumed, not verified: the OS reports every dropped watcher event as an overflow or error that reaches the process; stat signatures are never reused for different content.
- Known gap: an external same-size write that also keeps the mtime is invisible to `stat`. The model does not promise freshness for it until its watcher event arrives. `check-coherence.go --stealth` exercises this case.
- `check-coherence.go` runs steps one after another in one process on workspaces of at most 8 small text files (plus `bin/sample.bin` for binary/text transitions and a 5-workspace `Pool` eviction check). It does not interleave a query concurrently with a write, does not exercise watcher timing, and does not touch SQLite.
- Not covered at all: incremental transcript reading, outline caches (`outlineL1` and SQLite outline cache), `sliceL1` same-mtime-tick cache, `run_checks`.

If later changes were not rechecked, use `/maintain-formal-verification-skill` to bring this skill back in line with the code.
