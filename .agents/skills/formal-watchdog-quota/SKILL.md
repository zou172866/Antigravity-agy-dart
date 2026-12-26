---
name: formal-watchdog-quota
description: "Check watchdog tick, lease retirement, keepalive, short-cliff caching, quota flights and Windows Dynamic Island reset refreshes with bounded TLC models and isolated Go tests."
---

# Watchdog and quota

Sync commit: `fca1bb8`

`e714d72` and `05e1a44` fixed D1–D3, D6, the pre-dispatch D4 case, quota reset generation and cache order cleanup. `fca1bb8` closes the later D4 window during host metadata lookup. The reference and `--current` runs check the same four configurations with all guards enabled.

## Run from the module root

Use Go 1.27.1 or newer, Java 21 and TLC 2.19. Set `TLA2TOOLS_JAR` or `TLA2TOOLS`, or pass `--jar` to the TLC runner. Each command is independent.

```powershell
go run .agents/skills/formal-watchdog-quota/run-tlc.go -coverage 1
go run .agents/skills/formal-watchdog-quota/run-tlc.go --mutants
go run .agents/skills/formal-watchdog-quota/run-tlc.go --current
go run .agents/skills/formal-watchdog-quota/check-watchdog-quota.go --break-latch
go run .agents/skills/formal-watchdog-quota/check-watchdog-quota.go
```

TLC uses temporary copies. Coverage counts all successors, including revisits. Require no warnings and no zero-hit entries in the reference run. The 22 mutants must each violate the named property. The only temporal property is the exhaustion obligation. Current mode requires a clean pass. Only `--mutants` disables a guard. Read traces with `/statechart`.

| Configuration | Generated | Distinct | Coverage entries | Purpose |
|---|---:|---:|---:|---|
| Quota | 14,809 | 7,755 | 18 | Direct manual and automatic calls, joins, cache and reset |
| Integration | 90 | 78 | 13 | Manual success followed by a background island reset |
| Watchdog | 2,336 | 1,457 | 17 | Tick, conflicting lease generations, alert and send |
| Cache | 223 | 88 | 7 | Synthetic blocked entry and negative cache reuse |

## Product evidence

The standalone driver runs `go test -overlay` using temporary SQLite databases, transcripts, clocks, CLI runners, host and notifier doubles. It exercises the actual packages. No live CLI, desktop notification, conversation or clipboard is needed. The intentional `--break-latch` run changes only the temporary copy of `isAutoProbeLatchedLocked`. The transient failure test must report an unwanted background call. Rerun without injection to verify that the automatic gate itself passes.

| Finding and property | Reproduction at the sync commit | Why it matters |
|---|---|---|
| D1 `NoBackgroundOriginBypassesLatch`, `LatchedIslandSkipsReset` | Both island parsers retain `manualOnly`. A visible latched row skips reset. Replay a stale `refresh:true` request independently. `handleQuota` forces `reset_crossed` through automatic gating, keeping the usage count at one. | A background request must respect the latch. |
| D2 `ResetBoundaryDoesNotBypassFailureBackoffRepeatedly` | Fetch before noon, cross reset, time out and immediately poll twice. `hasResetBoundaryCrossed` requires both the fetch and last attempt to precede reset. Expect two calls total. | Polling must respect error backoff. |
| D3 `CompletedSnapshotIsNotRefreshing` | `Fetch` clears its flight before building the returned snapshot. Check both the reply and immediate snapshot. | The row must leave the busy state. |
| D4 `NoAutomaticSendOnChangedLease` | `applyKeepalive` rejects a lease already changed to `LLMInflight`. In `changedDuringMetadata`, the fake host commits the same change during metadata lookup. The final persisted lease check before `Host.Send` must abort, roll back the claim and send zero pings. | A ping can interrupt a new turn. |
| D6 `ExhaustedEligibleSessionEventuallyAlerts` | `plan` routes enabled exhaustion events to `applyKeepaliveExhausted`. With 150,000 tokens and two uses out of two, check notification delivery, deduplication by idle anchor and post-compact suppression. | Users need pre-expiry advice without repeated pings. |

The Windows transport check inspects `host_windows.go` and exercises the real state and sidecar handler independently. It omits the native event loop. Three ticks give finite evidence. TLC checks the temporal obligation under fair dispatch for a stable eligible session with a healthy notifier.

## Bounds and maintenance

- `Quota.tla` models one Fetcher, at most two starts, one racing joiner and one reset. Three time buckets represent the pre-reset interval, an immediate crossed boundary and elapsed cooldowns. It projects the usable Gemini pool onto presence and fetched time. It omits exact millisecond backoff arithmetic, third-party decoding and disk failures. `Reset` advances `resetGen` without cancelling a flight. `CheckGeneration` rejects late memory updates (`LateResultCannotRepopulate`). A cache save already authorized before reset can still finish. Check `Fetch`, `Reset`, `requiredGapLocked`, `executeOnce` and `buildSnapshotLocked` after changes. Direct controls cover `AtMostOneQuotaFlight`, `LatchedAutoNeverExecutesUsage`, `TransientFailurePreservesLatch` and `CheckedSuccessRestoresAuto`.
- `Integration.tla` reuses quota gates and tracks origin separately from the manual flag. A periodic post-flight snapshot isolates the reset case from D3. A stale UI exercises the independent sidecar check. Review `snapshot_json.go`, `ApplyQuotaJSON`, the Windows caller and the sidecar together.
- `Watchdog.tla` projects one conversation and anchor, two generations, one tick with a concurrent waiter, and one retirement retry. It abstracts timer, policy, token, sleep, pending acknowledgement and cooldown thresholds into decision classes. Snooze is checked at planning. Host suppression retains the claim, failure rolls it back and success consumes budget. Lease freshness must hold at send and at token clearing. `CompleteSend` models the final lease check and dispatch as one step. It does not model a storage update between that check and entry into the host API. A detected compact must skip the claim. Compare `Tick`, `applyCASLease`, `applyKeepalive`, `clearCompactedContext`, `Resolve` and `Decide` on changes.
- The cache partition checks one key over three timestamps. Only this partition seeds a full blocked entry, as in `internal/watchdog/compact_guard_test.go`. Production `evaluateShortCliffGuard` detects post-compaction. Full negatives expire across ticks, alert-only entries cannot answer full probes or erase a full block, and post-compaction persists. `DeleteOnFailure` models removal of a negative entry before retry. `OrderMatchesCache` requires one order slot per live key and none for a deleted key. The Go driver runs the bounded order regression. Multi-key FIFO eviction and overlapping I/O remain outside TLC.
- After a repair, confirm the corresponding Go failure disappears and the reference mutant still fails. Update the production guard mapping and copy the new counts only after checking source and traces. Preserve the strict property if the counterexample still replays.
