---
name: formal-index-coherence
description: "Load before changing or reviewing any cache, index, watcher or invalidation code behind batch_search, read_slices or apply_edits in internal/fasttools/, internal/index/, internal/search/, internal/slice/, or any in-process mirror of the SQLite store in internal/store/ (FTS5, PRAGMA data_version). Model-checks the coherence design with TLA+ TLC and runs a differential check of the real Go agy-dart mcp fast server against a fresh disk scan, so a change that can serve a stale read or miss an invalidation is caught."
---

# formal-index-coherence

Covers: `internal/index/**`, `internal/ignore/**`, `internal/fasttools/**`, `internal/search/**`, `internal/slice/**`, `internal/edit/**`, `internal/store/**`, `internal/contexttools/**`

A cached or indexed answer from agy-dart must equal what a fresh read of the disk (or database) would give.
A stale answer is silent: the agent edits code from text that is no longer in the file.
Tests rarely reach the orderings that cause it (a write between two awaits, a late or lost watcher event, a commit from another process), so this skill checks them exhaustively in a small model and randomly against the real server.

## What is checked

| Property | Plain meaning | Harm if broken |
|---|---|---|
| `NoStaleReadAfterBarrier` | A finished query never returns a file older than what the engine could know when its sync barrier ran: every change `stat` can see, every `apply_edits` that already returned, every delivered watcher event, everything covered by an overflow. | Search hits and slices that no longer match the file. |
| `OverflowForcesRebuild` | After the watcher reports overflow or an error, the next query answers from a full rebuild, never from entries cached before it. | Lost events leave entries stale with nothing left to correct them. |
| `CrossProcessDataVersionCoherence` | A mirror read returns at least what was committed, by any process, when it checked `PRAGMA data_version`. | `ctx_search` misses rows another agy-dart process just indexed. |
| `SearchCacheCoherence` | A completed `batch_search` (across `ColdSearchCtx`, `Pool` builds/evictions, `ws.Sync()`, `ws.ID()`, `ws.Generation()`, `Pool.Revision`, `skippedBinary`, and `SearchCache`) never returns a file version older than what was stat-visible, `apply_edits`-written, or built when its barrier ran. | `batch_search` serves stale search results after an external write or `Pool` eviction. |
| `SnapshotCoherence` | A published workspace includes stat-visible changes since the snapshot and queued invalidations. A bad snapshot must be rejected. | Reloading can miss new files or reuse deleted content. |
| `NoPublishAfterClose` | A build flight cannot publish into a closed pool. | Shutdown leaves live entries reachable. |

Run the models and the real checks together.

- `spec/IndexCoherence.tla` covers barriers and the query cache. `spec/SnapshotPool.tla` checks the flight that precedes `CachePoolBuild`. TLC tries every order of the modelled steps inside the bounds.
- `scripts/check-coherence.go` drives the real compiled `agy-dart mcp fast` server over stdio NDJSON. It also imports the current checkout’s `internal/index` directly to inspect candidates before a second `Sync` can hide a stale load. Supply a matching `--bin` for the server portion.

## Does your change touch it

Run both checks when a diff touches any of these. Sync commit: `fca1bb8`

| Code | Model step or check |
|---|---|
| `internal/fasttools/batch_search.go`, `internal/fasttools/fasttools.go` (`SearchCache`), `internal/search/`, `internal/index/` (`Pool`, `Workspace.ID`, `Workspace.Generation`, `Pool.Revision`, `skippedBinary`, `Sync`, `Invalidate`) | `BarrierRead` with `StatSweep`; `CacheSpec` (`CacheSearchStart`, `CachePoolEvict`, `CachePoolBuild`, `SyncBeforeCacheGet`, `MonotonicWsID`, `PreReadStat`, `CacheEpochGuard`); checker |
| `internal/fasttools/read_slices.go`, `internal/slice/` | `BarrierRead` with `StatSweep`; checker |
| `internal/fasttools/apply_edits.go`, `internal/edit/` | `ApplyEditsWrite` then `ApplyEditsInvalidate`; `CacheApplyEdits` (`ClearCacheOnApplyEdits`); checker |
| `internal/index/index.go` and `internal/index/index_part2.go` functions `SaveSnapshot`, `LoadSnapshot`, `Pool.WaitBrief`, `startFlightLocked`, `syncFullWalk`, `Invalidate`, `saveSnapshotAsync`, `Pool.Close` and `internal/index/snapshot_v4.go` functions `saveSnapshotV4WithLimit`, `loadSnapshotV4` | `SnapshotPool.cfg` and `checkSnapshots` test publication, persisted postings, CRC rejection, root binding, new workspace IDs and the close barrier. |
| any new watcher use, dirty set, generation or epoch counter, persistent index in `internal/index/` or `internal/fasttools/` | `WatcherDeliver`, `WatcherOverflow`, `dirty`, `gen`, `epoch`, `BarrierCommitAndServe` |
| any in-process copy of rows from `internal/store/` or `internal/contexttools/`, any use of `PRAGMA data_version` to skip a query | `MirrorCheck`, `MirrorRefreshAndServe`, `OwnCommit`, `ExternalCommit` |

### Batch 4 review through `fca1bb8`

- P1. `snapshot_v4.go` persists delta-encoded file change times in `CT01`. The decoder still accepts older snapshots. The pool rebuilds those without this baseline. The codec rejects trailing postings and nonzero padding even with a recomputed CRC.
- P2. `internal/ignore/ignore.go` loads root `.git/info/exclude` before directory rules. A new, removed or changed ignore signature in `collectFullWalkChanges` forces `Invalidate(nil)`. Newly ignored indexed files trigger a rebuild before publication.
- `Sync` drains the watcher and runs a full walk. Reload walks via `StartWatch` or directly when watching is off or unavailable. The pool drains pending requests before publication and waits at close for saves registered under its lock. The model projects the non-watching path. The driver also runs the watcher, restart, external rule and recomputed-CRC tests.

`internal/store/schema.go` upgrades legacy events. A Go overlay drops `output_bytes` in a disposable database, inserts a row, verifies that `probeFastPath` rejects the schema and calls `ensureSchema`. The row must survive with NULL output. `internal/store/maintenance.go` deletes stale events by UTC and parsed timestamps. The driver also runs the existing accounting and offset timestamp tests. The DB partition models a potential mirror and one old and one fresh offset event.

Warm `runBatchSearch` calls `Sync` before cache lookup. On a miss the caller captures the revision, calls `WaitBrief` with a 350 ms budget (which starts the async build flight), and uses cold search if it returns nil. The DB mirror remains a design check. Production reads SQLite directly.

## Run the checks

From the repo root. Needs Go 1.27.1+, Java 21, git, and `tla2tools.jar`
(TLC 2.19, TLA+ release v1.7.4 at https://github.com/tlaplus/tlaplus/releases; the first output line must read `TLC2 Version 2.19`). `run-tlc.go` checks `--jar`, then `TLA2TOOLS_JAR`, then `TLA2TOOLS`.

```powershell
$env:TLA2TOOLS_JAR = "<path to tla2tools.jar>"
go run .agents/skills/formal-index-coherence/scripts/run-tlc.go
go run .agents/skills/formal-index-coherence/scripts/run-tlc.go -coverage 1
go run .agents/skills/formal-index-coherence/scripts/run-tlc.go --current -coverage 1
go run .agents/skills/formal-index-coherence/scripts/run-tlc.go --mutants
go run .agents/skills/formal-index-coherence/scripts/check-coherence.go
go run .agents/skills/formal-index-coherence/scripts/check-coherence.go --stealth
```

| Command | Pass condition |
|---|---|
| `run-tlc.go` and `--current` | All four configurations complete. Distinct states are 565,892 (base), 4,486,549 (deep), 70,430 (cache) and 74,620 (snapshot). |
| `run-tlc.go -coverage 1` | Each configuration reports zero entries with no generated successors. TLC counts revisits as hits. |
| `run-tlc.go --mutants` | Twenty-seven `CAUGHT` lines with the expected invariants. |
| `check-coherence.go` | The AGYFST04 check passes and the Git, plain and five-workspace eviction checks finish with zero mismatches and exit 0. |

`check-coherence.go` prints its seed. Options: `--seed N` replays a run, `--steps N` (default 60 per workspace), `--bin <path>` uses a prebuilt `agy-dart` binary instead of building `./cmd/agy-dart`, `--workspace <repo>` sets the repo root, `--stealth` restores mtime after same-length direct writes, `--keep` preserves the temp sandbox.
It works in a temp directory and redirects `HOME`, `USERPROFILE`, `AGY_DART_DB_PATH`, and `AGY_DART_CONFIG_PATH` there, so it never touches `~/.agy-dart/` or `~/.gemini/`.

## What the model says

Guards are constants in the model configurations, all `TRUE`. Each is a rule the implementation must keep.

| Guard | Rule for the code | What happens without it |
|---|---|---|
| `StatSweep` | Before serving, compare the stat signature (size, mtime and change time where available) of every indexed path in the query's scope, not only the dirty ones. | A watcher event is still queued; the query serves the old content. |
| `SyncInvalidate` | `apply_edits` marks its paths dirty before it returns. | A same-length edit inside one mtime tick is invisible to `stat`; the next query serves the old content. |
| `GenGuard` | A reindex clears dirty marks only if the generation counter did not move since it read the disk. | An invalidation that arrives while a reindex is between "read" and "store" is erased. |
| `OverflowRebuild` | Overflow or watcher error sets a flag; the next barrier re-arms the watcher, then rescans everything. | Lost events are never replayed. |
| `CheckDataVersion` | Read `PRAGMA data_version` before every mirror read; refresh when it differs. | Commits from other processes are never seen. |
| `DvBeforeContent` | On refresh, record the `data_version` read before the rows, or read both in one transaction. | A commit between the two reads leaves old rows filed under the new version, stale until the next commit. |
| `OwnWriteInvalidate` | Every write through our own connection invalidates the mirror. | SQLite does not advance `data_version` for the connection that wrote; our own writes stay invisible. |
| `SyncBeforeCacheGet` | `batch_search` calls `ws.Sync()` before reading `ws.Generation()` and checking `SearchCache`. | `SearchCache.Get` hits an old `gen=` entry before `ws.Sync()` detects external edits. |
| `ClearCacheOnApplyEdits` | `apply_edits` clears `SearchCache` before returning. | When `ws == nil` (`ColdSearchCtx` cache path), a same-length same-mtime `apply_edits` stays cached until TTL. |
| `MonotonicWsID` | `BuildWorkspace` assigns a monotonic `Workspace.id` (`ws=%d\|gen=%d`) and `Pool.Revision` keys `cold=%d` entries. | Rebuilding after `Pool` eviction resets `generation=1` and collides with stale pre-eviction `SearchCache` entries. |
| `PreReadStat` | When `ws == nil`, `batch_search` captures `collectTrackedStats` and `Pool.Revision` before `search.Run` and re-verifies before `PutIfEpoch`. | A concurrent write between `ColdSearchCtx` read and post-read `os.Stat` caches stale text under the new stat signature. |
| `CacheEpochGuard` | `SearchCache.Clear()` bumps `epoch` and `PutIfEpoch` rejects stale epochs captured before `search.Run`. | A stealth `apply_edits` between `ColdSearchCtx` start and `PutIfEpoch` is overwritten by the in-flight stale read. |
| `RequireCT01` | Rebuild snapshots without change times. | Restored-mtime edits can disappear across restart. |
| `CompareChangeTime` | Compare nonzero change times on indexed text. | A matching size and mtime conceal different postings. |
| `RejectTrailing` | Require the postings stream to end after valid padding. | A recomputed CRC hides surplus data. |
| `RefreshMatcher` | Rebuild on changed rules or newly ignored indexed files. | Search can return excluded files. |
| `ValidateSnapshot` | Reject damaged persisted input and rebuild. | Untrusted postings reach publication. |
| `SweepSnapshot` | Compare disk with the restored index. | An offline edit is absent at publication. |
| `DrainInvalidates` | Recheck the pending queue before publication. | An edit during loading disappears. |
| `FullDominates` | Full rebuilds subsume pending paths. | A smaller pending update can shadow the full request. |
| `KeepBuilding` | A timed-out waiter relinquishes only its own wait. | Other callers lose the flight. |
| `KeepMetadata` | Preserve IDs, binary exclusions, fold IDs and postings. | Restored searches disagree with fresh scans. |
| `CheckParent` | Reject paths under a failed parent for this invalidation. | A stale parent entry survives. |
| `InvalidateMigration` | Invalidate the mirror after a local migration. | Queries reuse pre-migration values. |
| `PreserveNull` | Preserve unknown legacy output. | A fabricated zero changes savings. |
| `ParseOffset` | Compare timestamps as instants. | A fresh offset event is purged. |
| `RejectClosed` | Discard late flights after close. | A new entry appears after shutdown. |

## Reading a result

Read every TLC result with `/statechart`: it turns a violation into the shortest path in plain words, and draws the state diagram when the check passes.

`run-tlc.go --break <Guard>` prints the full trace of one broken variant, for example `--break OverflowRebuild`.

When `run-tlc.go` fails after you edited the spec, decide which it is:

- Real design bug: every step of the trace is something the code, the OS or another process can really do. Describe it in code words (`ExternalWrite` = another process writes the file; `WatcherDeliver` = the watcher callback runs; `BarrierRead` and `BarrierCommitAndServe` = the two halves of the pre-query sync, with awaits between). Fix the design, not the property.
- Modelling error: a step cannot happen in the code, for example two steps the code performs with no yield between them appear split, or the reverse. Fix the model and say why in a comment. Then run `--mutants`: all 27 must still be caught.

When `check-coherence.go` prints `STALE OR WRONG ANSWER`, it names the step, the function, what is on disk and what was returned, and a `reproduce:` command. That is a bug in the server unless the server's output format changed; a format change shows up as exit code 2 with a parse message instead.

Never weaken a property, drop a mutant or add a wait between the write and the query to get a pass.

## When the change is deliberate

- Renamed or moved functions: update the table in "Does your change touch it".
- New mechanism (watcher, dirty set, mirror): model its steps in `IndexCoherence.tla` with the atomicity the code has (one model step = code with no yield or other process in between), add a guard constant and a line in `guards` in `run-tlc.go` so its removal is seen to fail.
- To test detection, use a temporary `go run -overlay` mapping for `internal/index/index_part2.go` with `_ = ws.syncFullWalk()` removed from `startFlightLocked`. Expect `SnapshotCoherence: missing` before MCP startup. Remove the overlay flag and repeat.
- A weaker freshness promise (for example "eventually fresh after the watcher delivers") is a product decision for the user, not an edit to this spec.

## Scope and limits

- `SnapshotPool` bounds one saved generation, one reload, one abstract payload with two text IDs and one binary exclusion, up to two offline changes and three total changes. It abstracts successful atomic replacement, one possible corruption and a single consumer. A failed rebuild may return nil. Incremental reads distinguish ignored, missing, nonregular, oversized, invalid-parent, binary and text inputs. It omits short writes, timer scheduling, pruning, rename retries, compression internals, and process crashes. After publication the model checks a warm rule change and sync. The checker uses an isolated pool and a five-second test budget to observe reload without a second sync.
- Bounds: 2 files, at most 2 writes (4 in the deep run), 1 overflow (2 in the deep run), 2 database commits, 1 `Pool` eviction (`IndexCoherenceCache.cfg`), one query and one `apply_edits` in flight. Passing covers these bounds, not every size.
- A content version stands for any change: create, edit, delete. Rule changes are abstract visibility changes. The model omits pattern precedence, renames, directory moves and symlinks.
- The barrier design assumes dropped events signal overflow. Model `stealth` means the entire observed signature is unchanged. The driver’s `--stealth` restores mtime and retains length, so an advancing Windows, Linux or Darwin change time still exposes the edit. Skipped binaries, missing change times and filesystems that reuse the full signature remain outside this guarantee.
- `check-coherence.go` runs steps one after another in one process on workspaces of at most 8 small text files (plus `bin/sample.bin` for binary/text transitions and a 5-workspace `Pool` eviction check). It does not interleave a query concurrently with a write, does not control OS event timing, and runs the SQLite overlay separately.
- Not covered at all: incremental transcript reading, outline caches (`outlineL1` and SQLite outline cache), `sliceL1` same-mtime-tick cache, `run_checks`.

If later changes were not rechecked, use `/statechart` maintenance to bring this skill back in line with the code.
