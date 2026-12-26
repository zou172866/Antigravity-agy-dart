----------------------------- MODULE Watchdog -----------------------------
EXTENDS Naturals
CONSTANTS BoundOrder, Serialize, CompareLease, CheckSnooze, Revalidate, SkipCompact,
          PreserveBlocked, RouteExhaustion, MatchClear, ReuseTick, ExpireNegative, RequireFull, PersistPost
VARIABLE w

\* Project a single conversation. Generations stand for phase and UpdatedTs.
\* Discretize independent skip reasons instead of multiplying their thresholds.
Init ==
    \E phase \in {"idle","active"}, used \in 0..2:
    w = [pc |-> "ready", ticks |-> 0, waiting |-> FALSE, phase |-> phase,
         generation |-> 1, observed |-> 0, expected |-> 0, observedPhase |-> "",
         stale |-> FALSE, retry |-> FALSE, retiredFresh |-> FALSE,
         snooze |-> FALSE, notifiedSnoozed |-> FALSE,
         reason |-> "", used |-> used, previous |-> used, claimed |-> FALSE,
         pending |-> FALSE, busy |-> FALSE, changedSend |-> FALSE,
         owed |-> FALSE, alerted |-> FALSE, tokens |-> TRUE, clearedFresh |-> FALSE,
         cache |-> "empty", order |-> 0, checkedAt |-> 0, alertCheckedAt |-> 0, now |-> 1,
         compact |-> FALSE, guardGen |-> 0, erased |-> FALSE, probe |-> "", wrongHit |-> FALSE]
BeginTick ==
    /\ w.pc = "ready"
    /\ w' = [w EXCEPT !.ticks = 1, !.pc = "observe", !.observed = w.generation,
             !.observedPhase = w.phase, !.expected = w.generation]
ConcurrentTick ==
    /\ w.ticks = 1 /\ ~w.waiting
    /\ w' = [w EXCEPT !.waiting = TRUE, !.ticks = IF Serialize THEN @ ELSE @+1]
Observe ==
    /\ w.pc = "observe"
    /\ \E reason \in (IF w.observedPhase = "active" THEN {"stale","orphan","terminal","stall"}
                       ELSE {"sleepJump","disabled","lowTokens","ack","cooldown","due","notDue"}):
         w' = [w EXCEPT !.pc = "plan", !.reason = reason]
Snooze ==
    /\ w.pc \in {"ready","observe"} /\ ~w.snooze /\ w.phase = "active"
    /\ w' = [w EXCEPT !.snooze = TRUE]
LeaseUpdate ==
    /\ w.pc \in {"plan","cas","lookup","read","claim","send","clear"}
    /\ w.generation = 1
    /\ \E stale \in BOOLEAN:
         w' = [w EXCEPT !.generation = 2, !.phase = "active", !.stale = stale]
PlanActive ==
    /\ w.pc = "plan" /\ w.observedPhase = "active"
    /\ LET retire == w.reason \in {"terminal","stale"} \/ (w.reason = "orphan" /\ ~w.snooze)
       IN w' = [w EXCEPT !.pc = IF retire THEN "cas" ELSE "publish",
                !.notifiedSnoozed = w.reason = "stall" /\ w.snooze /\ ~CheckSnooze]
RetireCAS ==
    /\ w.pc = "cas"
    /\ LET match == w.expected = w.generation /\ w.phase = w.observedPhase
           apply == match \/ ~CompareLease
           retry == ~apply /\ ~w.retry /\ w.reason # "terminal" /\ w.phase = "active" /\ w.stale
       IN w' = [w EXCEPT !.pc = IF retry THEN "cas" ELSE "publish",
                !.retry = retry, !.expected = w.generation,
                !.phase = IF apply THEN "idle" ELSE @, !.retiredFresh = apply /\ ~match]
PlanKeepalive ==
    /\ w.pc = "plan" /\ w.observedPhase = "idle"
    /\ LET eligible == w.reason \in {"due","notDue","cooldown"}
           exhausted == eligible /\ w.used >= 2
       IN w' = [w EXCEPT !.owed = exhausted,
                !.pc = IF exhausted THEN "route" ELSE IF w.reason = "due" THEN "lookup" ELSE "publish"]
\* Stable eligible high-token session, uncompacted, healthy remote notifier.
Route ==
    /\ w.pc = "route"
    /\ w' = [w EXCEPT !.alerted = RouteExhaustion, !.pc = "publish"]
Lookup ==
    /\ w.pc = "lookup"
    /\ w' = [w EXCEPT !.pc = IF w.phase = "idle" /\ w.generation = w.observed
                              THEN "read" ELSE "publish", !.guardGen = w.generation]
ReadTail ==
    /\ w.pc = "read"
    /\ \E result \in {"resolveError","tailError","negative","postCompact"}:
       LET post == result = "postCompact"
       IN w' = [w EXCEPT !.pc = IF post /\ SkipCompact THEN "clear" ELSE "claim",
                !.compact = post, !.cache = IF post THEN "post" ELSE
                 IF result = "resolveError" THEN "empty" ELSE "negative",
                !.checkedAt = IF result = "resolveError" THEN @ ELSE w.now]
ClearCompactedContext ==
    /\ w.pc = "clear"
    /\ LET match == w.guardGen = w.generation
           clear == w.tokens /\ (match \/ ~MatchClear)
       IN w' = [w EXCEPT !.tokens = ~clear, !.clearedFresh = clear /\ ~match, !.pc = "publish"]
Claim ==
    /\ w.pc = "claim" /\ ~w.busy /\ ~w.claimed
    /\ w' = [w EXCEPT !.claimed = TRUE, !.busy = TRUE, !.pc = "send"]
\* Transcript I/O and host Metadata can yield after Lookup. Revalidate
\* represents the last check before Send, including rollback on mismatch.
CompleteSend ==
    /\ w.pc = "send"
    /\ \E outcome \in {"suppressed","failed","sent"}:
       LET changed == w.phase # "idle" \/ w.generation # w.observed
           attempt == outcome # "suppressed" /\ ~(Revalidate /\ changed)
           success == attempt /\ outcome = "sent"
           rollback == (attempt /\ outcome = "failed") \/ (changed /\ Revalidate)
       IN w' = [w EXCEPT !.pc = "publish", !.busy = FALSE, !.claimed = ~rollback,
                !.cache = IF rollback THEN "empty" ELSE @, !.changedSend = attempt /\ changed,
                !.used = IF success THEN @+1 ELSE @, !.pending = success]
Publish ==
    /\ w.pc = "publish"
    /\ w' = [w EXCEPT !.pc = "done", !.ticks = 0]
ResetCount ==
    /\ w.pc = "done"
    /\ \E ttl \in BOOLEAN:
       w' = [w EXCEPT !.pc = "reset", !.used = 0, !.claimed = ~ttl /\ w.claimed, !.pending = FALSE]
Next == BeginTick \/ ConcurrentTick \/ Observe \/ Snooze \/ LeaseUpdate \/ PlanActive
     \/ RetireCAS \/ PlanKeepalive \/ Route \/ Lookup \/ ReadTail \/ ClearCompactedContext
     \/ Claim \/ CompleteSend \/ Publish \/ ResetCount
Spec == Init /\ [][Next]_w /\ WF_w(Route)
TicksAreSerialized == w.ticks <= 1
RetirementChecksGeneration == ~w.retiredFresh
SnoozedLeaseDoesNotNotify == ~w.notifiedSnoozed
NoAutomaticSendOnChangedLease == ~w.changedSend
PostCompactSkipConsumesNoBudget == w.compact => w.used <= w.previous /\ ~w.pending /\ ~w.claimed
ClearOnlyMatchingLease == ~w.clearedFresh
ExhaustedEligibleSessionEventuallyAlerts == w.owed ~> w.alerted

\* One (conversation, anchor) entry, seeded like compact_guard_test.go.
\* This partition alone can reach a synthetic full blocked verdict.
CacheInit == Init /\ w.phase = "idle" /\ w.used = 0
SeedBlocked ==
    /\ w.pc = "ready"
    /\ w' = [w EXCEPT !.pc = "probe", !.cache = "blocked", !.order = 1, !.checkedAt = 1, !.alertCheckedAt = 1]
NextTick ==
    /\ w.pc = "probe" /\ w.now < 3
    /\ w' = [w EXCEPT !.now = @+1]
Probe ==
    /\ w.pc = "probe"
    /\ \E kind \in {"alert","full"}:
       LET full == kind = "full"
           negative == w.cache = "negative"
           hit == (PersistPost /\ w.cache = "post") \/
                   (IF ~full THEN w.alertCheckedAt = w.now \/ w.checkedAt = w.now
                    ELSE w.cache = "blocked" \/ (~RequireFull /\ w.cache = "alertOnly") \/
                         (negative /\ ReuseTick /\ (~ExpireNegative \/ w.checkedAt = w.now)))
           bad == full /\ hit /\ (w.cache = "alertOnly" \/ (negative /\ w.checkedAt # w.now))
       IN w' = [w EXCEPT !.probe = kind, !.wrongHit = bad, !.pc = IF hit THEN "probe" ELSE "io"]
Remember ==
    /\ w.pc = "io"
    /\ \E post \in BOOLEAN:
       LET alert == w.probe = "alert" /\ ~post
           keep == alert /\ PreserveBlocked /\ w.cache \in {"blocked","negative"}
           entry == IF keep THEN w.cache ELSE IF post THEN "post" ELSE
                    IF alert THEN "alertOnly" ELSE "negative"
       IN w' = [w EXCEPT !.cache = entry, !.pc = "probe",
                !.order = IF w.cache = "empty" THEN @+1 ELSE @, !.alertCheckedAt = w.now,
                !.checkedAt = IF keep THEN @ ELSE w.now,
                !.erased = alert /\ w.cache = "blocked" /\ entry # "blocked"]
ColdCache ==
    /\ w.pc = "ready"
    /\ w' = [w EXCEPT !.pc = "probe"]
\* A failed ping deletes its negative guard before a retry on this anchor.
DeleteOnFailure ==
    /\ w.pc = "probe" /\ w.cache = "negative"
    /\ w' = [w EXCEPT !.cache = "empty", !.order = IF BoundOrder THEN 0 ELSE @,
             !.checkedAt = 0, !.alertCheckedAt = 0]
OrderMatchesCache == w.order = (IF w.cache = "empty" THEN 0 ELSE 1)
CacheNext == DeleteOnFailure \/ SeedBlocked \/ NextTick \/ Probe \/ Remember \/ ColdCache
CacheSpec == CacheInit /\ [][CacheNext]_w
AlertOnlyCannotEraseFullBlocked == ~w.erased
SameTickNegativeReused == w.cache = "negative" /\ w.checkedAt = w.now => w.pc # "io"
ExpiredNegativeNeverServed == w.cache = "negative" => ~w.wrongHit
FullProbeRequiresFullResult == w.cache = "alertOnly" => ~w.wrongHit
PostCompactPersists == w.cache = "post" => w.pc # "io"
=============================================================================
