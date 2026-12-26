---------------------------- MODULE Integration ----------------------------
EXTENDS Quota
\* A legacy manual success is reachable from an empty Fetcher. Project its
\* periodic snapshot into the row, then use the Windows reset caller.
IslandInit == Init /\ q.enabled /\ ~q.persisted
Click == q.starts = 0 /\ FetchBegin /\ q'.manual
IslandReset ==
    /\ q.pc = "idle" /\ q.starts = 1 /\ Crossed
    \* A stale UI may still send refresh:true. The sidecar independently
    \* maps reason=reset_crossed to an automatic fetch.
    /\ \E stale \in BOOLEAN:
        LET latched == ~stale /\ q.mem.manualOnly
            send == ~(CheckIslandLatch /\ latched)
        IN q' = [q EXCEPT !.origin = "island", !.manual = ~RespectOrigin,
                  !.islandViolation = latched /\ send, !.pc = IF send THEN "gate" ELSE "idle"]
LatchedIslandSkipsReset == ~q.islandViolation
IslandNext == Click \/ IslandReset \/ Advance \/ ManualGate \/ AutoGate \/ StartCall
           \/ LegacyPreflight \/ CheckedPreflight \/ ExecuteUsage \/ SuccessfulUsage
           \/ Persist \/ FinishCall
IntegrationSpec == IslandInit /\ [][IslandNext]_q
=============================================================================
