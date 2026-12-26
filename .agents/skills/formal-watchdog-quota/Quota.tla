------------------------------ MODULE Quota ------------------------------
EXTENDS Naturals
CONSTANTS JoinFlight, HonorLatch, PreserveLatch, RestoreAuto, RespectBackoff,
          ClearRefreshing, RespectOrigin, CheckGeneration, CheckIslandLatch
VARIABLE q

\* Discrete time: 1 = warm bucket, 2 = crossed reset within the normal gap,
\* 3 = all cooldowns elapsed. At most two starts and one racing joiner.
Empty == [status |-> "idle", manualOnly |-> FALSE, hydrated |-> FALSE, pool |-> FALSE,
          stale |-> FALSE, fetched |-> 0, attempted |-> 0, manualAt |-> 0,
          errors |-> 0, timeouts |-> 0]
Init ==
    \E enabled, persisted \in BOOLEAN:
    q = [mem |-> Empty, enabled |-> enabled, persisted |-> persisted, now |-> 1,
         pc |-> "idle", origin |-> "", manual |-> FALSE, inFlight |-> 0,
         starts |-> 0, joined |-> FALSE, reset |-> FALSE, generation |-> FALSE, islandViolation |-> FALSE, legacy |-> FALSE,
         latchedAtGate |-> FALSE, autoViolation |-> FALSE, backgroundViolation |-> FALSE, repeated |-> FALSE,
         latchLost |-> FALSE, stuck |-> FALSE, refreshing |-> FALSE, result |-> FALSE]

Hydrate(m) == IF ~m.hydrated /\ q.persisted
              THEN [m EXCEPT !.hydrated = TRUE, !.pool = TRUE, !.fetched = 1, !.status = "ok"]
              ELSE [m EXCEPT !.hydrated = TRUE]
Crossed == q.mem.pool /\ q.mem.fetched = 1 /\ q.now >= 2
InGap(ts) == ts # 0 /\ (q.now < 3 \/ ts = q.now)
FetchBegin ==
    /\ q.pc = "idle" /\ q.starts < 2
    /\ \E manual \in BOOLEAN:
        q' = [q EXCEPT !.mem = Hydrate(@), !.manual = manual,
              !.origin = IF manual THEN "click" ELSE "poll",
              !.pc = IF q.enabled THEN "gate" ELSE "disabled"]
Join ==
    /\ q.inFlight = 1 /\ ~q.joined
    /\ q' = [q EXCEPT !.joined = TRUE, !.inFlight = IF JoinFlight THEN @ ELSE @+1]
ManualGate ==
    /\ q.pc = "gate" /\ q.manual
    /\ LET allow == q.mem.status = "idle" \/ ~InGap(q.mem.manualAt)
       IN q' = [q EXCEPT !.latchedAtGate = q.mem.manualOnly, !.pc = IF allow THEN "start" ELSE "idle",
                         !.mem.manualAt = IF allow THEN q.now ELSE @]
AutoGate ==
    /\ q.pc = "gate" /\ ~q.manual
    /\ LET gap == InGap(q.mem.attempted) \/ InGap(q.mem.fetched)
           crossedOnce == Crossed /\ (~RespectBackoff \/ q.mem.attempted < 2)
           failed == q.mem.errors > 0 /\ q.mem.attempted >= 2 /\ InGap(q.mem.attempted)
           allow == ~(HonorLatch /\ q.mem.manualOnly) /\
                    (~gap \/ crossedOnce)
       IN q' = [q EXCEPT !.latchedAtGate = q.mem.manualOnly, !.pc = IF allow THEN "start" ELSE "idle",
                         !.repeated = allow /\ failed /\ Crossed]
StartCall ==
    /\ q.pc = "start"
    /\ q' = [q EXCEPT !.pc = "auth", !.starts = @+1, !.inFlight = 1,
             !.generation = q.reset, !.mem.attempted = q.now, !.legacy = FALSE, !.result = FALSE]
\* Reset increments resetGen without cancelling the flight. Ignore late
\* results before any memory update. An already committed cache Save may finish.
CurrentGeneration == ~CheckGeneration \/ q.generation = q.reset
DiscardLateResult ==
    /\ q.pc \in {"auth","usage","run"} /\ ~CurrentGeneration
    /\ q' = [q EXCEPT !.pc = "finish"]
LegacyPreflight ==
    /\ CurrentGeneration
    /\ q.pc = "auth"
    /\ q' = [q EXCEPT !.mem.manualOnly = TRUE, !.legacy = TRUE,
             !.mem.status = IF q.manual THEN @ ELSE "unavailable",
             !.pc = IF q.manual THEN "usage" ELSE "finish"]
CheckedPreflight ==
    /\ CurrentGeneration
    /\ q.pc = "auth"
    /\ q' = [q EXCEPT !.pc = "usage"]
PreflightUnavailable ==
    /\ CurrentGeneration
    /\ q.pc = "auth"
    /\ q' = [q EXCEPT !.pc = "finish", !.mem.manualOnly = FALSE, !.mem.status = "unavailable",
             !.mem.pool = FALSE, !.mem.fetched = 0, !.persisted = FALSE, !.mem.stale = FALSE]
ExecuteUsage ==
    /\ CurrentGeneration
    /\ q.pc = "usage"
    /\ q' = [q EXCEPT !.pc = "run", !.autoViolation = ~q.manual /\ q.mem.manualOnly,
             !.backgroundViolation = q.origin # "click" /\ q.latchedAtGate]
TransientFailure ==
    /\ CurrentGeneration
    /\ q.pc \in {"auth","run"}
    /\ \E timeout \in BOOLEAN:
       LET latch == q.mem.manualOnly /\ PreserveLatch
       IN q' = [q EXCEPT !.pc = "finish", !.mem.status = "error", !.mem.stale = q.mem.pool,
                !.mem.manualOnly = latch, !.latchLost = q.mem.manualOnly # latch,
                !.mem.errors = @+1, !.mem.timeouts = IF timeout THEN @+1 ELSE 0]
UsageAuthFailure ==
    /\ CurrentGeneration
    /\ q.pc = "run"
    /\ q' = [q EXCEPT !.pc = "finish", !.mem.status = "unavailable", !.mem.manualOnly = TRUE,
             !.mem.pool = FALSE, !.mem.fetched = 0, !.mem.stale = FALSE, !.persisted = FALSE]
SuccessfulUsage ==
    /\ CurrentGeneration
    /\ q.pc = "run"
    /\ LET latch == q.legacy \/ (~RestoreAuto /\ q.mem.manualOnly)
       IN q' = [q EXCEPT !.pc = "persist", !.mem.status = "ok", !.mem.manualOnly = latch,
                !.stuck = ~q.legacy /\ latch, !.mem.fetched = q.now, !.mem.pool = TRUE,
                !.mem.stale = FALSE, !.mem.errors = 0, !.mem.timeouts = 0]
Persist ==
    /\ q.pc = "persist"
    /\ q' = [q EXCEPT !.persisted = TRUE, !.pc = "finish"]
FinishCall ==
    /\ q.pc = "finish"
    /\ q' = [q EXCEPT !.pc = "idle", !.result = TRUE, !.inFlight = 0,
             !.refreshing = ~ClearRefreshing /\ q.inFlight > 0]
Reset ==
    /\ ~q.reset /\ (q.pc = "idle" \/ q.inFlight = 1)
    /\ q' = [q EXCEPT !.mem = Empty, !.reset = TRUE]
Advance ==
    /\ q.now < 3 /\ q.pc = "idle"
    /\ q' = [q EXCEPT !.now = @+1]
Next == FetchBegin \/ Join \/ ManualGate \/ AutoGate \/ StartCall \/ LegacyPreflight
     \/ CheckedPreflight \/ ExecuteUsage \/ PreflightUnavailable \/ TransientFailure
     \/ UsageAuthFailure \/ SuccessfulUsage \/ Persist \/ FinishCall \/ Reset \/ DiscardLateResult \/ Advance
Spec == Init /\ [][Next]_q
LateResultCannotRepopulate == (q.inFlight = 1 /\ q.generation # q.reset) => q.mem = Empty
AtMostOneQuotaFlight == q.inFlight <= 1
LatchedAutoNeverExecutesUsage == ~q.autoViolation
TransientFailurePreservesLatch == ~q.latchLost
CheckedSuccessRestoresAuto == ~q.stuck
ResetBoundaryDoesNotBypassFailureBackoffRepeatedly == ~q.repeated
CompletedSnapshotIsNotRefreshing == q.result => ~q.refreshing
NoBackgroundOriginBypassesLatch == ~q.backgroundViolation
=============================================================================
