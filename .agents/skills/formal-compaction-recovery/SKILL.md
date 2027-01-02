---
name: formal-compaction-recovery
description: "Load before changing or reviewing compaction detection, post-compact anchor deduplication, segment rehydration, read-cache invalidation, rewind handling, Stop hook verdicts, or ctx_resume recovery in internal/hooks/ (pre_invocation.go, runner.go, verdict.go, pre_tool_use.go, post_tool_use.go, stop.go), internal/transcript/ (tail.go, usage.go, analyzer.go, history.go, rehydrate.go), internal/store/ (reads.go, metakeys.go, checkpoints.go, store.go), or internal/contexttools/ (resume_stats.go, shed.go). Model-checks the compaction recovery state machine with TLA+ TLC and drives the real compiled agy-dart binary over hook and MCP recovery traces."
---

# formal-compaction-recovery

After context compaction (or an explicit `ctx_resume`), agy-dart promises two things:

1. Re-orient the model once at the first fresh post-compaction invocation (Turn 0 or mid-turn continuation) with a metadata-free `[agy-dart post-compact anchor]`, while suppressing stale episodes (`CompactionEpisodeStale`), post-`ctx_resume` deliveries (`CtxResumeDeliveredAfterCompact`), pending Turn-0 `/compact` turns, and non-primary/subagent/keepalive sessions.
2. Clear pre-compact `file_reads` and `file_snapshots` before the next `read_file` runs, so files evicted by compaction are never falsely blocked as "duplicate reads unchanged in context."

Concurrence, commit rollbacks, transcripts exceeding `ReadTail`'s 256 KiB window, and rewinds across compaction episodes break these promises silently. Unit tests rarely hit those orderings, so this skill checks the design exhaustively in a small TLA+ model and drives the real compiled `agy-dart` binary across deterministic edge cases and randomized traces.

## Batch 4 assessment

The review through `fca1bb8` covers `internal/transcript/rehydrate.go` and `usage.go`, plus `internal/store/checkpoints.go`, `schema.go` and `maintenance.go`. The hook lifecycle is unchanged. Event migration and timestamp purge are exercised by `formal-index-coherence`. Session metadata pruning remains outside the episode proof. Single-shot guarantees apply inside retained history (64 entries in production, at most three episodes here).

`Recovery.cfg` checks a separate bounded step and checkpoint transition in `CompactionRecovery.tla`. A normalized prefixed orchestrator planner is primary. A Swarm worker must preserve primary indices 10 and 11 and must not generate a primary compaction signal. `AnchorGate` distinguishes absent, negative, Turn 0, mid-turn and keepalive invocations. It treats a slash command as pending only outside continuation. The hook model projects these classes onto eligibility and a pending-slash flag.

`ResolveOtherSlot` projects the affected test or build slot after a matching success in its peer. A promoted failure drops stale batch metadata. A timeout survives full resolution with no previous failure. Missing details preclude a false pass. The driver runs `TestCrossSlotClearingHeadGuard` including its timeout, missing-details and batch cases.

**D5 fixed in `1bbf036`.** `ScanActiveSegment` checks `rawStepLine.isContextWorker` before comparing indices. `ExtractCompactionSignal` skips `IsContextWorker` rows before recognizing slash commands or explicit checkpoints. The overlay preserves the primary checkpoint at 10 and planner at 11 despite a worker at 1, and checks top-level, metadata and common markers against positive primary controls. `FilterRewind` and `FilterSignals` stay enabled in both recovery configurations and are disabled individually by `--mutants`.

## What is checked

| Property | Plain meaning | Harm if broken |
|---|---|---|
| `NoStaleCompactionAnchor` | Once primary post-compaction activity advances past the compaction step (`CompactionEpisodeStale == true`), `PreInvocation` seals the episode as `NoOp` and never injects an anchor. | Injecting an anchor into an already-active hot turn busts the KV-cache prefix and replays outdated recovery. |
| `NoAnchorAfterCtxResume` | Once a successful `ctx_resume` tool result lands after compaction (`CtxResumeDeliveredAfterCompact == true`), `PreInvocation` seals the episode as `NoOp` instead of emitting a duplicate anchor. | The agent receives redundant recovery payloads and unnecessary prefix invalidation. |
| `NoAnchorOnPendingSlashCompact` | When the user submits `/compact` on Turn 0 (`isPendingSlashCompact`), `PreInvocation` never injects a stale anchor for the previous compaction before the new compaction runs. | Old pre-compact state is injected right into the `/compact` turn itself. |
| `NoNonPrimaryAnchor` | Subagent sessions (`Role != Primary`), keepalive turns, `default`, and `workspace:*` sessions never receive a `[agy-dart post-compact anchor]`. | Subagents or keepalive pings get polluted with the parent conversation's compaction anchor. |
| `NoHotTurnAnchorInjection` | Appending normal hot turns (even past `ReadTail`'s 256 KiB sliding window) never causes an already-anchored compaction episode to emit another anchor. | Every hot turn after 256 KiB re-injects the anchor and invalidates KV-cache. |
| `NoStaleEpisodeReplay` | Rewinding to an earlier compaction episode (or a lagging process arriving after a newer compaction) never re-injects an anchor for an older episode. | Stale pre-rewind constraints are re-injected and overwrite the latest dedup key. |
| `SingleShotAnchorPerEpisode` | Each logical compaction episode emits at most one anchor across concurrent `PreInvocation` calls (Turn 0 or mid-turn) and commit failures. | Duplicate `[agy-dart post-compact anchor]` steps clutter context and bust KV-cache. |
| `NoStaleReadDedupAfterCompact` | Once `PreInvocation` completes for a compaction episode (including >256 KiB transcripts and guard-only configs with `ReadDedup` enabled), pre-compact `file_reads` never cause a post-compact `read_file` to be denied as a duplicate. | The agent cannot re-read files it genuinely lost during compaction until it retries to trip bypass. |
| `NoPostCompactReadWipe` | A lagging `PreInvocation` from the same compaction episode never clears fresh post-compact `file_reads` recorded after recovery already completed. | Read-deduplication protection is silently lost for freshly read post-compact files. |
| `NoStaleReadDedupAfterResume` | After a full MCP `ctx_resume` for the confirmed current session returns, pre-resume `file_reads` never falsely block the next `read_file` (even without a `PostToolUse` hook). | Agents in MCP-only hosts or subagent sessions get falsely denied when re-reading files after `ctx_resume`. |

Additional wire-level invariants verified by `scripts/check-compaction.go` against the real binary:

- `hook pre-invocation`, `hook pre-tool-use`, `hook post-tool-use`, `hook stop`, and `mcp context` always exit 0 with **0 bytes on stderr**.
- `Anchor` steps carry model-facing `systemMessage` with **no `metadata` key**; `UIAlert` steps carry empty `systemMessage: ""` with `metadata.user_markdown`.
- `hook stop` strictly emits `{"decision":"allow"}` with no `reason` or `injectSteps`.
- `ctx_resume` responses stay within the **`<= 8800 B` MCP wire cap** and are idempotent across repeated calls.

Two checks, both needed:

- `spec/CompactionRecovery.tla` is the design model. TLC explores every interleaving inside the bounds.
- `scripts/check-compaction.go` builds and drives the real `agy-dart` binary (`hook pre-invocation`, `hook pre-tool-use`, `hook post-tool-use`, `hook stop`, and `mcp context` `ctx_resume`) in an isolated temp sandbox.

## Does your change touch it

Run both checks when a diff touches any of these. Sync commit: `fca1bb8`

Only advance the sync commit after confirming `spec/CompactionRecovery.tla` and `scripts/check-compaction.go` still faithfully describe the new commit's code.

| Code | Model step or check |
|---|---|
| `internal/hooks/pre_invocation.go` (`isGuardOnlyConfig`, `Gate`, `Fast`, `Slow`, `buildAnchorForSession`, `buildAnchorForSessionWithEnv`, `inferBrainRootsFromTranscriptPath`, `envLookupFunc`, `computeEpisodeKey`, `compactEpisodeHistory`, `encodeAnchorTimedMeta`, `parseCompactEpisodeHistory`, `canonicalEpisodeSig`, `matchesEquivalentEpisode`, `isValidAnchorInvocation`, `isPendingSlashCompact`, `isPrimaryConv`, `isKeepaliveTurn`, `KeyCompactInvalidated`, `KeyCompactAnchorInjected`, `ClearSessionReads`, `Sealed`, `Anchor`, `UIAlert`, `NoOp`) | `PreInvStart`, `PreInvDelayedInvalidate`, `PreInvSealAndEmit`; `StaleEpisodeGate`, `ResumeSuppressesAnchor`, `SlashCompactDeferGate`, `PrimarySessionGate`, `SealedAnchorDedup`, `InvalidateOnCompact`, `GateRespectsReadDedup`, `AtomicInvalidateAndMark`, `StableEpisodeKey`, `MonotonicEpisodeHistory`; checker |
| `internal/hooks/runner.go` (`runHandler`, `UpdateOnce`, `emitOnce`), `internal/store/store.go` (`runImmediateOnce`, `COMMIT`/`ROLLBACK`) | `PreInvSealAndEmit`, `PreInvEmitThenCommitFails`; `CommitBeforeEmit`; checker |
| `internal/hooks/verdict.go` (`PreInvocationVerdict.render`, `Anchor`, `UIAlert`, `StopVerdict.render`, `RewriteRunCommandFields`), `internal/hooks/stop.go` (`runMemoryAutoDistill` calling `handoff.RestoreLegacyCheckpoint` + `memorybank.DistillSession`) | Wire checks in `check-compaction.go` (`stop-hook-wire-invariant`, `uialert-vs-anchor-separation`, 0-metadata anchor) |
| `internal/transcript/tail.go` (`ReadTail` 256 KiB window, `hasPrimaryPlannerUsageMap`, `MergeUserInputText`), `internal/transcript/usage.go` (`ExtractCompactionSignal`, `buildCompactionSignal`, `isSubagentStepMap`, `CompactionEpisodeStale`, `CtxResumeDeliveredAfterCompact`, `isCtxResumeSuccessStep`, `detectExplicitCompactionStep`, `extractStepCreatedAt`), `internal/transcript/analyzer.go`, `internal/transcript/history.go` (`ClassifyInstructionKind`, `IsNonHumanSourceStep`), `internal/transcript/rehydrate.go` / `rehydrate_part2.go` (`ScanActiveSegment`, `ProbeHotFilesOnDisk`, `ProbeActiveSkillsOnDisk`, `BuildInlineRehydration`), `internal/handoff/session_recovery.go` / `session_recovery_part2.go` / `instructions_part2.go` (`RecoverSession`, `extractUserInputText`, `joinUserInputFragments`, `extractUserConstraints`) | `GrowPastTailWindow`, `HotTurnTailShift`, `MarkEpisodeStale`, `ObservedEp`, `ComputedKey`; `TailSeekGuard`, `StableEpisodeKey`, `StaleEpisodeGate`, `ResumeSuppressesAnchor`; checker (`large-transcript-tail-seek`, `rewind-same-step-invalidation`, `stale-episode-and-ctx-resume-suppression`) and `rehydrate_test.go` |
| `internal/store/reads.go` (`ClearSessionReads`, `SnapshotHashes`, `InvalidateReads`, `RecordRead`, `FindDuplicateRead`), `internal/store/metakeys.go` (`KeyCompactInvalidated`, `KeyCompactAnchorInjected`, `KeyMemoryDistillFP`), `internal/store/checkpoints.go` / `checkpoints_part2.go` (`UnresolvedFailuresOmitted`, `RedactSessionCheckpoint`, `checkid.ClassifyCheckKind`) | `PreToolRead`, `CtxResume`, `readCacheEp`, `invMeta`, `anchorMeta`; checker |
| `internal/hooks/pre_tool_use.go` / `pre_tool_use_part2.go` (`checkReadDedup`, `recordAllowedRead`), `internal/hooks/post_tool_use.go` (`extractInvalidationTargets` for `ctx_resume`; positive pass evidence, `SKIPPED`/`CANCELLED`, line-1 `^Checks:` anchor) | `PreToolRead`; checker (`cold-boundary-single-shot`, `rewind-same-step-invalidation`, `randomized-lifecycle-trace`) |
| `internal/contexttools/resume_stats.go` (`callResume`, `indexReadHistory`, `ensureUnresolvedFailuresSourceID`), `internal/contexttools/shed.go` (`longestSliceField`, `capUnresolvedPreview`, `cloneCheckpoint`), `internal/config/config.go` (`PostCompactAnchorMaxBytes`, `PostCompactInlineMaxTokens`) | `CtxResume`; `ResumeClearsSessionReads`; checker (`ctx-resume-cache-invalidation-and-wirecap`, `randomized-lifecycle-trace`) |

## Run the checks

From the repo root. Needs Go 1.27.1+, Java 11+, and `tla2tools.jar`
(TLC 2.19, TLA+ release v1.7.4 at https://github.com/tlaplus/tlaplus/releases; the first output line must read `TLC2 Version 2.19`). `run-tlc.go` checks `--jar`, then `TLA2TOOLS_JAR`, then `TLA2TOOLS`.

```powershell
$env:TLA2TOOLS_JAR = "<path to tla2tools.jar>"
go run .agents/skills/formal-compaction-recovery/scripts/run-tlc.go -coverage 1
go run .agents/skills/formal-compaction-recovery/scripts/run-tlc.go --mutants
go run .agents/skills/formal-compaction-recovery/scripts/run-tlc.go --current
go run .agents/skills/formal-compaction-recovery/scripts/check-compaction.go --seed 42
```

| Command | Passes when | Time on the reference machine (8 cores) |
|---|---|---|
| `run-tlc.go` | last line is `PASS: TLC found no violation in any configuration`. `CompactionRecovery.cfg`: 20,931 distinct states (211,733 generated, depth 17); `CompactionRecoveryDeep.cfg`: 326,766 distinct states (3,429,691 generated, depth 22). `Recovery.cfg` adds 6,882 distinct states. | 3 s |
| `run-tlc.go --mutants` | twenty `CAUGHT` lines. Each sets one guard to `FALSE` and must violate the exact property that guards it. | 13 s |
| `run-tlc.go --current` | Both `CompactionRecoveryCurrent.cfg` and `RecoveryCurrent.cfg` pass with every invariant enabled. | 3 s |
| `check-compaction.go` | All 13 checks pass, including `worker-isolation`. | 8 s |

The TLC state counts change only when `CompactionRecovery.tla` or a `.cfg` changes; a different count with unchanged files means a different TLC version.

`check-compaction.go` prints its PRNG seed. Options: `--seed N` replays the randomized lifecycle trace, `--steps N` sets the randomized step count (default 24), `--bin <path>` uses a prebuilt `agy-dart` binary instead of compiling `./cmd/agy-dart`, `--workspace <repo>` sets the repo root, `--keep` preserves the temp sandbox.
It redirects `HOME`, `USERPROFILE`, `AGY_DART_DB_PATH`, and `AGY_DART_CONFIG_PATH` into a temp directory and strips inherited `ANTIGRAVITY_*`, `AGY_DART_*`, and `SIDECAR_*` environment variables, so it never touches `~/.agy-dart/` or `~/.gemini/`.

## What the model says

Guards are constants in `CompactionRecovery.cfg`, all `TRUE` in the target design. Each is a rule the implementation must keep.

| Guard | Rule for the code | What happens without it | Status at `fca1bb8` |
|---|---|---|---|
| `StaleEpisodeGate` | When `sig.CompactionEpisodeStale` is `TRUE`, seal `KeyCompactAnchorInjected` and emit `NoOp` without injecting an anchor. | Hot post-compaction turns inject a stale anchor and bust KV-cache. | Enforced (`pre_invocation.go:265-277`, `usage.go:ExtractCompactionSignal`) |
| `ResumeSuppressesAnchor` | When `sig.CtxResumeDeliveredAfterCompact` is `TRUE`, seal `KeyCompactAnchorInjected` and emit `NoOp` without emitting a duplicate anchor. | Both `ctx_resume` and `PreInvocation` deliver recovery for the same compaction. | Enforced (`pre_invocation.go:265-277`, `usage.go:isCtxResumeSuccessStep`) |
| `SlashCompactDeferGate` | Skip anchor injection when `isPendingSlashCompact` (`!isMidTurnContinuation && isCompactCmd`) is `TRUE`. | Submitting `/compact` on Turn 0 injects a stale anchor for the prior compaction. | Enforced (`pre_invocation.go:254,258`) |
| `PrimarySessionGate` | Inject `Anchor` only when `isPrimaryConv && !isKeepaliveTurn` (`Role == Primary`, non-default, non-`workspace:*`). | Subagents or keepalive pings receive the primary conversation's anchor. | Enforced (`pre_invocation.go:255-258`) |
| `SealedAnchorDedup` | Check and set `KeyCompactAnchorInjected` atomically inside `BEGIN IMMEDIATE` (`UpdateOnce` + `Sealed`). | Concurrent Turn-0 `PreInvocation` processes both emit an anchor for the same episode. | Enforced (`pre_invocation.go`: `Sealed` tx) |
| `CommitBeforeEmit` | Commit `KeyCompactAnchorInjected` before writing the `Anchor` JSON to stdout. | If `COMMIT` fails after `emitOnce`, SQLite rolls back the mark while stdout already delivered the anchor; the next Turn-0 call emits a second anchor. | Enforced (`runner.go`: `db.UpdateOnce` commits before `emitOnce`) |
| `InvalidateOnCompact` | Clear session `file_reads` and `file_snapshots` when a new compaction episode is detected. | Post-compact `read_file` hits stale pre-compact `file_reads` and is falsely denied as a duplicate. | Enforced (`pre_invocation.go`: `tx.ClearSessionReads`) |
| `GateRespectsReadDedup` | `PreInvocation.Gate` must not short-circuit when `ReadDedup` is enabled and a DB exists, even if anchor injection and watchdog flags are off. | Guard-only configs skip `ClearSessionReads` on compaction, causing false duplicate-read blocks. | Enforced (`pre_invocation.go`: `Gate`/`Fast` with `store.MustExist`) |
| `AtomicInvalidateAndMark` | Check `KeyCompactInvalidated`, run `ClearSessionReads`, and write `KeyCompactInvalidated` in one `BEGIN IMMEDIATE` transaction (handling errors). | A lagging concurrent `PreInvocation` wipes fresh post-compact `file_reads` recorded after recovery; or a failed `ClearSessionReads` followed by `SetMeta` permanently strands stale reads. | Enforced (`pre_invocation.go`: single `db.Update` tx) |
| `TailSeekGuard` | `transcript.ReadTail` must seek to the tail offset (`start`) before reading when file size exceeds `maxBytes` (256 KiB). | `io.ReadFull` reads bytes `[0..256 KiB]` (the head) instead of the tail, missing every compaction appended past 256 KiB. | Enforced (`transcript/tail.go`: `f.Seek(start, io.SeekStart)`) |
| `StableEpisodeKey` | `episodeKey` must not depend on the sliding-window slice index `idx` when a transcript step lacks an explicit `step_index`, and `buildCompactionSignal` must read `metadata.createdAt`. | Once `ReadTail` slides past 256 KiB, each hot turn shifts `idx`, mutating `episodeKey` and re-injecting anchors on hot turns. | Enforced (`pre_invocation.go`: `computeEpisodeKey`, `usage.go`: `extractStepCreatedAt`) |
| `MonotonicEpisodeHistory` | Deduplication must remember seen episodes (and reject older episodes after a newer one is anchored) rather than comparing a single overwritten scalar string. | Rewinding `ep2 -> ep1` re-injects `ep1`; or a lagging `ep1` hook overwrites scalar `KeyCompactAnchorInjected` backward from `ep2` to `ep1`, triggering a duplicate `ep2` anchor. | Enforced (`pre_invocation.go`: `encodeAnchorTimedMeta` and `parseCompactEpisodeHistory` preserve `seen`/`maxStep`/`hasMaxStep`/`maxAt` inside the Node-compatible `{"v":string,"ts":int64}` envelope; `75252ad` regression fixed in `010c338`) |
| `ResumeClearsSessionReads` | A full `ctx_resume` with a matching host conversation and confirmed workspace must call `tx.ClearSessionReads(...)`. Read-only queries preserve the cache. | `InvalidateReads` with `nil` paths is a no-op; `read_file` after MCP `ctx_resume` is falsely denied as a duplicate whenever `PostToolUse` does not clear the same session. | Enforced (`resume_stats.go`: `tx.ClearSessionReads`) |

## Segment rehydration & resolved findings

All 6 pre-existing findings from baseline `a5323ea` (`ReadTail` missing seek, `ctx_resume` no-op `InvalidateReads(nil)`, scalar `KeyCompactAnchorInjected` rewind replay, `metadata.createdAt` + `ReadStep` rollback omission, `Gate` short-circuiting `ReadDedup`, and non-atomic invalidation / emit-before-`COMMIT`) were fixed in `30836b9`.

Commit `b2f11c1` (upstream `v1.21.17`–`v1.21.23` parity, verified in `internal/hooks/v1_21_17_recovery_test.go`) deliberately replaced the Turn-0-only `Turn0Gate` (`NoMidTurnAnchorPollution`) contract with mid-turn cold-boundary single-shot injection guarded by `StaleEpisodeGate` (`CompactionEpisodeStale`), `ResumeSuppressesAnchor` (`CtxResumeDeliveredAfterCompact`), `SlashCompactDeferGate` (`isPendingSlashCompact`), and `PrimarySessionGate` (`isPrimaryConv && !isKeepaliveTurn`). `CompactionRecovery.tla`, `run-tlc.go`, and `check-compaction.go` (`stale-episode-and-ctx-resume-suppression`) were updated at sync commit `8e0e2ae`.

Commit `75252ad` briefly regressed `MonotonicEpisodeHistory` by replacing `hist.encode()` on `KeyCompactAnchorInjected` with a scalar `{"v":string,"ts":int64}` envelope; commit `010c338` fixed it by keeping top-level `v` and `ts` for Node v156 `getTimedMeta` compatibility while carrying `seen`, `maxStep`, `hasMaxStep`, and `maxAt` in the same JSON object.

## Reading a result

Read every TLC result with `/statechart`: it turns a violation into the shortest path in plain words, and draws the state diagram when the check passes.

`run-tlc.go --break <Guard>` prints the full counterexample trace of one broken variant, for example `--break AtomicInvalidateAndMark` or `--break MonotonicEpisodeHistory`.

When `run-tlc.go` fails after you edited the spec, decide which it is:

- Real design bug: every step in the trace is something the hooks, SQLite, or transcript writer can really do. Describe it in code words (`PreInvStart` / `PreInvDelayedInvalidate` = `pre_invocation.go`; `PreInvSealAndEmit` / `PreInvEmitThenCommitFails` = `runner.go:223-233` + `store.go`; `PreToolRead` = `pre_tool_use.go`; `CtxResume` = `resume_stats.go`). Fix the design, not the property.
- Modelling error: a step cannot happen in the code (for example, two steps performed inside a single `BEGIN IMMEDIATE` transaction appear split, or vice versa). Fix the model, state why in a comment, and re-run `--mutants`: all twenty guards must still print `CAUGHT`.

When `check-compaction.go` prints `FAIL`, it names the scenario and violated invariant (with `--seed N` to replay the randomized trace). Exit code 1 means a real invariant violation in the compiled binary; exit code 2 means a build, setup, or JSON format error.

Never weaken a property, drop a mutant, or add sleeps to get a pass.

## When the change is deliberate

- Renamed or moved functions: update the table in "Does your change touch it".
- When recovery behavior changes, compare both current configurations with the reference guards, rerun `--current` and the driver, and retain every regression mutant.
- Adding a new compaction signal, meta key, or hook phase: model its steps in `spec/CompactionRecovery.tla` with the exact atomicity of the code (one step = code with no yield or cross-process window in between), add a guard constant to all `.cfg` files and `guards`/`guardOrder` in `scripts/run-tlc.go`, and verify `--mutants` catches it.
- Weakening a guarantee (for example, allowing duplicate anchors after rewind) is a product decision for the user, not an edit to this spec.

## Scope and limits

- TLC bounds: 2 concurrent `PreInvocation` processes (`Procs = {p1, p2}`), at most 2 compactions (3 in `CompactionRecoveryDeep.cfg`), 1 rewind (2 in deep), and 1 hot-turn tail shift (2 in deep). Passing covers these bounds, not unbounded histories or process counts.
- Abstracted, not modeled in TLC: `buildAnchorForSession` byte-truncation (`DefaultPostCompactAnchorMaxBytes`), `ScanActiveSegment` / `ProbeHotFilesOnDisk` / `BuildInlineRehydration` ranking and disk probing (covered by unit tests in `internal/transcript/rehydrate_test.go`, hook integration tests in `internal/hooks/hooks_test.go`, and real-transcript dry-runs), `security.Redact`, `handoff.RecoverSession` / `extractUserConstraints` (`ClassifyInstructionKind`) regex classification, `IdleWakeupGuard` cooldowns, and cross-workspace collisions when `convID == "default"` (`c.ID.Direct == ""`).
- Assumed, not verified: SQLite `BEGIN IMMEDIATE` enforces mutual exclusion across OS processes on the host filesystem, and the OS delivers stdout writes intact once emitted.
- `check-compaction.go` runs deterministic edge checks plus a single-process seeded randomized trace (default 24 steps) and a 6-worker concurrent `PreInvocation` race. It does not inject `SQLITE_BUSY` or force `COMMIT` failure after stdout write (those failure modes are covered exhaustively by TLC via `AtomicInvalidateAndMark` and `CommitBeforeEmit`).
- Not covered at all: `fasttools` / workspace index / `SearchCache` coherence (covered by `formal-index-coherence`), sidecar stall watchdog lease transitions, `post_tool_use.go` non-clearing `git commit` verification preservation, `store/checkpoints.go` `ExecutionSnapshot` / `UnresolvedFailures`, `ctx_execute` / `ctx_search` FTS5 indexing (`fts_seam.go`), and memory bank auto-distill content.

If later changes were not rechecked, use `/maintain-formal-verification-skill` to bring this skill back in line with the code.
