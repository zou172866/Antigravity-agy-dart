------------------------- MODULE CompactionRecovery -------------------------
(***************************************************************************)
(* State-machine safety contract for agy-dart's compaction lifecycle,      *)
(* post-compact anchor deduplication, read-cache invalidation, and         *)
(* ctx_resume recovery path.                                               *)
(*                                                                         *)
(* Covered Go code (sync commit fca1bb8):                                  *)
(*   - internal/hooks/pre_invocation.go (Gate, Fast, Slow,                 *)
(*     isValidAnchorInvocation, isPendingSlashCompact, isPrimaryConv,      *)
(*     isKeepaliveTurn, KeyCompactInvalidated, KeyCompactAnchorInjected,   *)
(*     ClearSessionReads, Sealed transaction, Anchor vs NoOp vs UIAlert)   *)
(*   - internal/hooks/runner.go (runHandler, UpdateOnce + emitOnce order)  *)
(*   - internal/transcript/tail.go (ReadTail 256 KiB window)               *)
(*   - internal/transcript/usage.go (ExtractCompactionSignal,              *)
(*     buildCompactionSignal, CompactionEpisodeStale,                      *)
(*     CtxResumeDeliveredAfterCompact, isCtxResumeSuccessStep, episodeKey) *)
(*   - internal/store/reads.go (ClearSessionReads, InvalidateReads,        *)
(*     RecordRead, FindDuplicateRead)                                      *)
(*   - internal/contexttools/resume_stats.go (callResume)                  *)
(*   - internal/hooks/pre_tool_use.go (checkReadDedup, recordAllowedRead)  *)
(***************************************************************************)
EXTENDS Integers, FiniteSets, TLC

CONSTANTS
    Procs,                  \* concurrent PreInvocation hook processes, e.g. {p1, p2}
    MaxCompactions,         \* bound: total logical compaction events
    MaxRewinds,             \* bound: transcript rewinds back to an earlier compaction
    MaxTailShifts,          \* bound: hot-turn appends shifting the 256 KiB tail window
    \* Guards of the design. All TRUE in CompactionRecovery.cfg; flip one to FALSE
    \* to verify TLC catches the violation that guard prevents.
    StaleEpisodeGate,       \* pre_invocation.go:264 + usage.go: seal NoOp when CompactionEpisodeStale=TRUE
    ResumeSuppressesAnchor, \* pre_invocation.go:264 + usage.go: seal NoOp when CtxResumeDeliveredAfterCompact=TRUE
    SlashCompactDeferGate,  \* pre_invocation.go:253,257: skip anchor on Turn-0 /compact (isPendingSlashCompact)
    PrimarySessionGate,     \* pre_invocation.go:254-257: skip anchor for non-primary/subagent/keepalive turns
    SealedAnchorDedup,      \* pre_invocation.go:282-293: check+write anchor key in BEGIN IMMEDIATE
    CommitBeforeEmit,       \* runner.go: COMMIT anchor mark before writing stdout
    InvalidateOnCompact,    \* pre_invocation.go:239: ClearSessionReads on new compaction
    GateRespectsReadDedup,  \* pre_invocation.go:47-54: Gate does not skip ClearSessionReads when ReadDedup=TRUE
    AtomicInvalidateAndMark,\* pre_invocation.go:227-249: check+ClearSessionReads+SetMeta in one tx
    TailSeekGuard,          \* transcript/tail.go: Seek to tail offset before io.ReadFull
    StableEpisodeKey,       \* pre_invocation.go:224 + usage.go: episodeKey unaffected by tail-window slice idx
    MonotonicEpisodeHistory,\* pre_invocation.go:233,261,288: remember seen episodes across rewinds
    ResumeClearsSessionReads\* contexttools/resume_stats.go: ctx_resume calls ClearSessionReads (not InvalidateReads(nil))

VARIABLE recovery
VARIABLES
    \* --- transcript & conversation state ---------------------------------
    compactions,        \* count of logical compaction events so far (0..MaxCompactions)
    txLatestEp,         \* latest logical compaction episode in active transcript (0 = none)
    txHasPrevEp,        \* TRUE if an earlier episode (txPrevEp) exists below txLatestEp for rewind
    txPrevEp,           \* earlier logical episode reachable by rewind (0 = none)
    overTail,           \* transcript size > 256 KiB (ReadTail window limit)
    epAfterTail,        \* TRUE if txLatestEp was appended after overTail became TRUE
    tailShift,          \* number of hot-turn window shifts since txLatestEp (0..MaxTailShifts)
    rewinds,            \* rewinds performed so far (0..MaxRewinds)
    guardOnlyCfg,       \* TRUE when only ReadDedup is enabled (isGuardOnlyConfig + IdleWakeupGuard=off)
    epStale,            \* TRUE if CompactionEpisodeStale is set on latest episode (later primary tool/turn step)
    resumeAfterCompact, \* TRUE if CtxResumeDeliveredAfterCompact is set on latest episode
    \* --- SQLite store state ----------------------------------------------
    \* readCacheEp: -1 = empty/cleared; 0 = pre-compact read; k > 0 = read recorded in episode k
    readCacheEp,
    invMeta,            \* scalar KeyCompactInvalidated (<<ep, shift>> or <<0, 0>>)
    invSeen,            \* set of logical episodes already invalidated (used when MonotonicEpisodeHistory)
    anchorMeta,         \* scalar KeyCompactAnchorInjected (<<ep, shift>> or <<0, 0>>)
    anchorSeen,         \* set of logical episodes already anchored (used when MonotonicEpisodeHistory)
    \* --- PreInvocation process state (per process p \in Procs) -----------
    pc,                 \* [Procs -> {"idle","checked_inv","built_anchor"}]
    pTurn0,             \* [Procs -> BOOLEAN] whether call has invocationNum == 0
    pIsSlashCompact,    \* [Procs -> BOOLEAN] Turn-0 /compact command (isPendingSlashCompact)
    pIsPrimary,         \* [Procs -> BOOLEAN] primary non-keepalive session (isPrimaryConv /\ ~isKeepaliveTurn)
    pObsEp,             \* [Procs -> 0..MaxCompactions] logical episode observed by ReadTail
    pObsKey,            \* [Procs -> <<ep, shift>>] episodeKey computed by pre_invocation.go:224
    pObsStale,          \* [Procs -> BOOLEAN] observed CompactionEpisodeStale
    pObsResumed,        \* [Procs -> BOOLEAN] observed CtxResumeDeliveredAfterCompact
    pIsHotShift,        \* [Procs -> BOOLEAN] observed key drifted on a hot turn (no new compaction)
    pIsRewind,          \* [Procs -> BOOLEAN] observed episode is an earlier episode exposed by rewind
    \* --- lifecycle & ghost variables for invariants ----------------------
    preInvCompletedFor, \* set of logical episodes for which at least one PreInvocation completed
    resumedPending,     \* TRUE after ctx_resume succeeded until a fresh post-resume read is recorded
    anchorCount,        \* [1..MaxCompactions -> Nat] total Anchors emitted to stdout per logical episode
    staleEpAnchor,      \* ghost: TRUE if an Anchor was emitted when CompactionEpisodeStale=TRUE
    resumeDupAnchor,    \* ghost: TRUE if an Anchor was emitted when CtxResumeDeliveredAfterCompact=TRUE
    slashCompactAnchor, \* ghost: TRUE if an Anchor was emitted on a pending Turn-0 /compact command
    nonPrimaryAnchor,   \* ghost: TRUE if an Anchor was emitted for a non-primary/subagent/keepalive turn
    hotTurnAnchor,      \* ghost: TRUE if an Anchor was emitted solely due to tail-window key drift
    rewindReplay,       \* ghost: TRUE if an Anchor was re-emitted for an earlier episode after rewind
    staleCompactDedup,  \* ghost: TRUE if post-compact read_file hit stale pre-compact file_reads
    wipedPostCompactRead,\* ghost: TRUE if a delayed ClearSessionReads wiped a fresh post-compact read
    staleResumeDedup    \* ghost: TRUE if post-ctx_resume read_file hit stale pre-resume file_reads

vars == <<compactions, txLatestEp, txHasPrevEp, txPrevEp, overTail, epAfterTail,
          tailShift, rewinds, guardOnlyCfg, epStale, resumeAfterCompact,
          readCacheEp, invMeta, invSeen, anchorMeta, anchorSeen,
          pc, pTurn0, pIsSlashCompact, pIsPrimary, pObsEp, pObsKey,
          pObsStale, pObsResumed, pIsHotShift, pIsRewind,
          preInvCompletedFor, resumedPending, anchorCount,
          staleEpAnchor, resumeDupAnchor, slashCompactAnchor, nonPrimaryAnchor,
          hotTurnAnchor, rewindReplay, staleCompactDedup,
          wipedPostCompactRead, staleResumeDedup>>

NoKey == <<0, 0>>
EpDomain == 1..MaxCompactions

Init ==
    /\ compactions = 0
    /\ txLatestEp = 0
    /\ txHasPrevEp = FALSE
    /\ txPrevEp = 0
    /\ overTail = FALSE
    /\ epAfterTail = FALSE
    /\ tailShift = 0
    /\ rewinds = 0
    /\ guardOnlyCfg \in BOOLEAN
    /\ epStale = FALSE
    /\ resumeAfterCompact = FALSE
    /\ readCacheEp = -1
    /\ invMeta = NoKey
    /\ invSeen = {}
    /\ anchorMeta = NoKey
    /\ anchorSeen = {}
    /\ pc = [p \in Procs |-> "idle"]
    /\ pTurn0 = [p \in Procs |-> TRUE]
    /\ pIsSlashCompact = [p \in Procs |-> FALSE]
    /\ pIsPrimary = [p \in Procs |-> TRUE]
    /\ pObsEp = [p \in Procs |-> 0]
    /\ pObsKey = [p \in Procs |-> NoKey]
    /\ pObsStale = [p \in Procs |-> FALSE]
    /\ pObsResumed = [p \in Procs |-> FALSE]
    /\ pIsHotShift = [p \in Procs |-> FALSE]
    /\ pIsRewind = [p \in Procs |-> FALSE]
    /\ preInvCompletedFor = {}
    /\ resumedPending = FALSE
    /\ anchorCount = [e \in EpDomain |-> 0]
    /\ staleEpAnchor = FALSE
    /\ resumeDupAnchor = FALSE
    /\ slashCompactAnchor = FALSE
    /\ nonPrimaryAnchor = FALSE
    /\ hotTurnAnchor = FALSE
    /\ rewindReplay = FALSE
    /\ staleCompactDedup = FALSE
    /\ wipedPostCompactRead = FALSE
    /\ staleResumeDedup = FALSE

\* Helper: what logical episode ReadTail + ExtractCompactionSignal sees.
ObservedEp ==
    IF txLatestEp = 0 THEN 0
    ELSE IF (~TailSeekGuard) /\ overTail /\ epAfterTail THEN
        IF txHasPrevEp THEN txPrevEp ELSE 0
    ELSE txLatestEp

\* Helper: episodeKey computed by pre_invocation.go:224.
ComputedKey(ep) ==
    IF ep = 0 THEN NoKey
    ELSE IF StableEpisodeKey THEN <<ep, 0>>
    ELSE <<ep, tailShift>>

AlreadyInvalidated(key) ==
    IF MonotonicEpisodeHistory THEN key \in invSeen
    ELSE invMeta = key

AlreadyAnchored(ep, key) ==
    IF MonotonicEpisodeHistory THEN
        (key \in anchorSeen) \/ (\E k \in anchorSeen : k[1] > ep)
    ELSE anchorMeta = key

\* Helper: whether pre_invocation.go:257 allows entering the anchor block.
CanEnterAnchorGate(isSlashCompact, isPrimary) ==
    /\ ~guardOnlyCfg
    /\ (IF SlashCompactDeferGate THEN ~isSlashCompact ELSE TRUE)
    /\ (IF PrimarySessionGate THEN isPrimary ELSE TRUE)

\* Helper: whether pre_invocation.go:264 suppresses anchor emission and seals NoOp instead.
ShouldSealWithoutEmit(obsStale, obsResumed) ==
    \/ (StaleEpisodeGate /\ obsStale)
    \/ (ResumeSuppressesAnchor /\ obsResumed)

-----------------------------------------------------------------------------
(* Environment & transcript transitions                                    *)

\* Transcript grows past ReadTail's 256 KiB window.
GrowPastTailWindow ==
    /\ ~overTail
    /\ overTail' = TRUE
    /\ UNCHANGED <<compactions, txLatestEp, txHasPrevEp, txPrevEp, epAfterTail,
                   tailShift, rewinds, guardOnlyCfg, epStale, resumeAfterCompact,
                   readCacheEp, invMeta, invSeen, anchorMeta, anchorSeen,
                   pc, pTurn0, pIsSlashCompact, pIsPrimary, pObsEp, pObsKey,
                   pObsStale, pObsResumed, pIsHotShift, pIsRewind,
                   preInvCompletedFor, resumedPending, anchorCount,
                   staleEpAnchor, resumeDupAnchor, slashCompactAnchor, nonPrimaryAnchor,
                   hotTurnAnchor, rewindReplay, staleCompactDedup,
                   wipedPostCompactRead, staleResumeDedup>>

\* A hot non-compacted turn appends lines after overTail, shifting the 256 KiB
\* tail window without adding a new compaction.
HotTurnTailShift ==
    /\ overTail
    /\ txLatestEp > 0
    /\ ~epAfterTail \/ TailSeekGuard
    /\ txLatestEp \in preInvCompletedFor
    /\ tailShift < MaxTailShifts
    /\ tailShift' = tailShift + 1
    /\ UNCHANGED <<compactions, txLatestEp, txHasPrevEp, txPrevEp, overTail,
                   epAfterTail, rewinds, guardOnlyCfg, epStale, resumeAfterCompact,
                   readCacheEp, invMeta, invSeen, anchorMeta, anchorSeen,
                   pc, pTurn0, pIsSlashCompact, pIsPrimary, pObsEp, pObsKey,
                   pObsStale, pObsResumed, pIsHotShift, pIsRewind,
                   preInvCompletedFor, resumedPending, anchorCount,
                   staleEpAnchor, resumeDupAnchor, slashCompactAnchor, nonPrimaryAnchor,
                   hotTurnAnchor, rewindReplay, staleCompactDedup,
                   wipedPostCompactRead, staleResumeDedup>>

\* Post-compaction primary activity advances past the compaction step
\* (non-aborted tool calls or subsequent primary turn), setting CompactionEpisodeStale=TRUE.
MarkEpisodeStale ==
    /\ txLatestEp > 0
    /\ ~epStale
    /\ epStale' = TRUE
    /\ UNCHANGED <<compactions, txLatestEp, txHasPrevEp, txPrevEp, overTail,
                   epAfterTail, tailShift, rewinds, guardOnlyCfg, resumeAfterCompact,
                   readCacheEp, invMeta, invSeen, anchorMeta, anchorSeen,
                   pc, pTurn0, pIsSlashCompact, pIsPrimary, pObsEp, pObsKey,
                   pObsStale, pObsResumed, pIsHotShift, pIsRewind,
                   preInvCompletedFor, resumedPending, anchorCount,
                   staleEpAnchor, resumeDupAnchor, slashCompactAnchor, nonPrimaryAnchor,
                   hotTurnAnchor, rewindReplay, staleCompactDedup,
                   wipedPostCompactRead, staleResumeDedup>>

\* A genuine compaction event occurs and is appended to the transcript.
Compact ==
    /\ compactions < MaxCompactions
    /\ LET nextEp == compactions + 1
       IN  /\ compactions' = nextEp
           /\ txHasPrevEp' = (txLatestEp > 0)
           /\ txPrevEp' = txLatestEp
           /\ txLatestEp' = nextEp
           /\ epAfterTail' = overTail
           /\ tailShift' = 0
           /\ epStale' = FALSE
           /\ resumeAfterCompact' = FALSE
    /\ UNCHANGED <<overTail, rewinds, guardOnlyCfg, readCacheEp, invMeta, invSeen,
                   anchorMeta, anchorSeen, pc, pTurn0, pIsSlashCompact, pIsPrimary,
                   pObsEp, pObsKey, pObsStale, pObsResumed, pIsHotShift, pIsRewind,
                   preInvCompletedFor, resumedPending, anchorCount,
                   staleEpAnchor, resumeDupAnchor, slashCompactAnchor, nonPrimaryAnchor,
                   hotTurnAnchor, rewindReplay, staleCompactDedup,
                   wipedPostCompactRead, staleResumeDedup>>

\* User rewinds the transcript from txLatestEp back to an earlier episode txPrevEp
\* that already completed compaction recovery.
RewindToPrevEpisode ==
    /\ rewinds < MaxRewinds
    /\ txHasPrevEp
    /\ txPrevEp > 0
    /\ txLatestEp \in preInvCompletedFor
    /\ txPrevEp \in preInvCompletedFor
    /\ rewinds' = rewinds + 1
    /\ txLatestEp' = txPrevEp
    /\ txHasPrevEp' = FALSE
    /\ txPrevEp' = 0
    /\ epAfterTail' = FALSE
    /\ tailShift' = 0
    /\ epStale' = FALSE
    /\ resumeAfterCompact' = FALSE
    /\ UNCHANGED <<compactions, overTail, guardOnlyCfg, readCacheEp, invMeta, invSeen,
                   anchorMeta, anchorSeen, pc, pTurn0, pIsSlashCompact, pIsPrimary,
                   pObsEp, pObsKey, pObsStale, pObsResumed, pIsHotShift, pIsRewind,
                   preInvCompletedFor, resumedPending, anchorCount,
                   staleEpAnchor, resumeDupAnchor, slashCompactAnchor, nonPrimaryAnchor,
                   hotTurnAnchor, rewindReplay, staleCompactDedup,
                   wipedPostCompactRead, staleResumeDedup>>

-----------------------------------------------------------------------------
(* PreToolUse read_file & MCP ctx_resume                                   *)

PreToolRead ==
    /\ IF resumedPending /\ readCacheEp # -1 THEN
           /\ staleResumeDedup' = TRUE
           /\ UNCHANGED <<readCacheEp, resumedPending, staleCompactDedup>>
       ELSE IF txLatestEp > 0 /\ txLatestEp \in preInvCompletedFor
               /\ readCacheEp # -1 /\ readCacheEp < txLatestEp THEN
           /\ staleCompactDedup' = TRUE
           /\ UNCHANGED <<readCacheEp, resumedPending, staleResumeDedup>>
       ELSE
           /\ readCacheEp' = txLatestEp
           /\ resumedPending' = FALSE
           /\ UNCHANGED <<staleCompactDedup, staleResumeDedup>>
    /\ UNCHANGED <<compactions, txLatestEp, txHasPrevEp, txPrevEp, overTail,
                   epAfterTail, tailShift, rewinds, guardOnlyCfg, epStale,
                   resumeAfterCompact, invMeta, invSeen, anchorMeta, anchorSeen,
                   pc, pTurn0, pIsSlashCompact, pIsPrimary, pObsEp, pObsKey,
                   pObsStale, pObsResumed, pIsHotShift, pIsRewind,
                   preInvCompletedFor, anchorCount, staleEpAnchor, resumeDupAnchor,
                   slashCompactAnchor, nonPrimaryAnchor, hotTurnAnchor, rewindReplay,
                   wipedPostCompactRead>>

\* Agent calls MCP ctx_resume({}) directly (internal/contexttools/resume_stats.go).
\* Clears session reads (when ResumeClearsSessionReads=TRUE) AND records a successful
\* ctx_resume tool result in the transcript (setting CtxResumeDeliveredAfterCompact=TRUE
\* if a compaction episode exists).
CtxResume ==
    /\ (readCacheEp # -1) \/ (txLatestEp > 0 /\ ~resumeAfterCompact)
    /\ ~resumedPending
    /\ readCacheEp' = IF ResumeClearsSessionReads THEN -1 ELSE readCacheEp
    /\ resumedPending' = (readCacheEp # -1)
    /\ resumeAfterCompact' = IF txLatestEp > 0 THEN TRUE ELSE resumeAfterCompact
    /\ UNCHANGED <<compactions, txLatestEp, txHasPrevEp, txPrevEp, overTail,
                   epAfterTail, tailShift, rewinds, guardOnlyCfg, epStale,
                   invMeta, invSeen, anchorMeta, anchorSeen,
                   pc, pTurn0, pIsSlashCompact, pIsPrimary, pObsEp, pObsKey,
                   pObsStale, pObsResumed, pIsHotShift, pIsRewind,
                   preInvCompletedFor, anchorCount, staleEpAnchor, resumeDupAnchor,
                   slashCompactAnchor, nonPrimaryAnchor, hotTurnAnchor, rewindReplay,
                   staleCompactDedup, wipedPostCompactRead, staleResumeDedup>>

-----------------------------------------------------------------------------
(* PreInvocation hook (internal/hooks/pre_invocation.go + runner.go)       *)

\* Step 1: PreInvocation starts on Turn 0 or mid-turn, primary or subagent/keepalive,
\* normal prompt or Turn-0 /compact command.
PreInvStart(p, isTurn0, isSlashCompact, isPrimary) ==
    /\ pc[p] = "idle"
    /\ txLatestEp > 0
    \* isPendingSlashCompact only occurs on Turn-0 primary invocations.
    /\ isSlashCompact => (isTurn0 /\ isPrimary)
    /\ IF guardOnlyCfg /\ ~GateRespectsReadDedup THEN
           /\ preInvCompletedFor' = preInvCompletedFor \cup {txLatestEp}
           /\ UNCHANGED <<readCacheEp, invMeta, invSeen, pc, pTurn0, pIsSlashCompact,
                          pIsPrimary, pObsEp, pObsKey, pObsStale, pObsResumed,
                          pIsHotShift, pIsRewind, anchorMeta, anchorSeen, anchorCount,
                          staleEpAnchor, resumeDupAnchor, slashCompactAnchor,
                          nonPrimaryAnchor, hotTurnAnchor, rewindReplay,
                          wipedPostCompactRead>>
       ELSE
           LET obsEp     == ObservedEp
               obsKey    == ComputedKey(obsEp)
               obsStale  == (obsEp = txLatestEp) /\ epStale
               obsRes    == (obsEp = txLatestEp) /\ resumeAfterCompact
               hotDrf    == (obsEp > 0 /\ ~StableEpisodeKey /\ tailShift > 0 /\ anchorCount[obsEp] > 0)
               rewRep    == (obsEp > 0 /\ rewinds > 0 /\ anchorCount[obsEp] > 0 /\ ~hotDrf)
               canGate   == CanEnterAnchorGate(isSlashCompact, isPrimary)
               sealNoOp  == ShouldSealWithoutEmit(obsStale, obsRes)
           IN  IF obsEp = 0 THEN
                   /\ preInvCompletedFor' = preInvCompletedFor \cup {txLatestEp}
                   /\ UNCHANGED <<readCacheEp, invMeta, invSeen, pc, pTurn0, pIsSlashCompact,
                                  pIsPrimary, pObsEp, pObsKey, pObsStale, pObsResumed,
                                  pIsHotShift, pIsRewind, anchorMeta, anchorSeen, anchorCount,
                                  staleEpAnchor, resumeDupAnchor, slashCompactAnchor,
                                  nonPrimaryAnchor, hotTurnAnchor, rewindReplay,
                                  wipedPostCompactRead>>
               ELSE IF (~AtomicInvalidateAndMark) /\ ~AlreadyInvalidated(obsKey) THEN
                   /\ pc' = [pc EXCEPT ![p] = "checked_inv"]
                   /\ pTurn0' = [pTurn0 EXCEPT ![p] = isTurn0]
                   /\ pIsSlashCompact' = [pIsSlashCompact EXCEPT ![p] = isSlashCompact]
                   /\ pIsPrimary' = [pIsPrimary EXCEPT ![p] = isPrimary]
                   /\ pObsEp' = [pObsEp EXCEPT ![p] = obsEp]
                   /\ pObsKey' = [pObsKey EXCEPT ![p] = obsKey]
                   /\ pObsStale' = [pObsStale EXCEPT ![p] = obsStale]
                   /\ pObsResumed' = [pObsResumed EXCEPT ![p] = obsRes]
                   /\ pIsHotShift' = [pIsHotShift EXCEPT ![p] = hotDrf]
                   /\ pIsRewind' = [pIsRewind EXCEPT ![p] = rewRep]
                   /\ UNCHANGED <<readCacheEp, invMeta, invSeen, anchorMeta, anchorSeen,
                                  preInvCompletedFor, anchorCount, staleEpAnchor,
                                  resumeDupAnchor, slashCompactAnchor, nonPrimaryAnchor,
                                  hotTurnAnchor, rewindReplay, wipedPostCompactRead>>
               ELSE
                   LET needInv == ~AlreadyInvalidated(obsKey)
                       newRead == IF needInv /\ InvalidateOnCompact THEN -1 ELSE readCacheEp
                       newInvM == IF needInv THEN obsKey ELSE invMeta
                       newInvS == IF needInv THEN invSeen \cup {obsKey} ELSE invSeen
                   IN  /\ readCacheEp' = newRead
                       /\ invMeta' = newInvM
                       /\ invSeen' = newInvS
                       /\ IF canGate /\ (~AlreadyAnchored(obsEp, obsKey)) THEN
                              IF sealNoOp THEN
                                  \* pre_invocation.go:264-276: stale or ctx_resume delivered -> seal key, emit NoOp
                                  /\ anchorMeta' = obsKey
                                  /\ anchorSeen' = anchorSeen \cup {obsKey}
                                  /\ preInvCompletedFor' = preInvCompletedFor \cup {txLatestEp}
                                  /\ UNCHANGED <<pc, pTurn0, pIsSlashCompact, pIsPrimary,
                                                 pObsEp, pObsKey, pObsStale, pObsResumed,
                                                 pIsHotShift, pIsRewind, anchorCount,
                                                 staleEpAnchor, resumeDupAnchor,
                                                 slashCompactAnchor, nonPrimaryAnchor,
                                                 hotTurnAnchor, rewindReplay,
                                                 wipedPostCompactRead>>
                              ELSE
                                  \* Proceed to sealed anchor emission
                                  /\ pc' = [pc EXCEPT ![p] = "built_anchor"]
                                  /\ pTurn0' = [pTurn0 EXCEPT ![p] = isTurn0]
                                  /\ pIsSlashCompact' = [pIsSlashCompact EXCEPT ![p] = isSlashCompact]
                                  /\ pIsPrimary' = [pIsPrimary EXCEPT ![p] = isPrimary]
                                  /\ pObsEp' = [pObsEp EXCEPT ![p] = obsEp]
                                  /\ pObsKey' = [pObsKey EXCEPT ![p] = obsKey]
                                  /\ pObsStale' = [pObsStale EXCEPT ![p] = obsStale]
                                  /\ pObsResumed' = [pObsResumed EXCEPT ![p] = obsRes]
                                  /\ pIsHotShift' = [pIsHotShift EXCEPT ![p] = hotDrf]
                                  /\ pIsRewind' = [pIsRewind EXCEPT ![p] = rewRep]
                                  /\ UNCHANGED <<preInvCompletedFor, anchorMeta, anchorSeen,
                                                 anchorCount, staleEpAnchor, resumeDupAnchor,
                                                 slashCompactAnchor, nonPrimaryAnchor,
                                                 hotTurnAnchor, rewindReplay,
                                                 wipedPostCompactRead>>
                          ELSE
                              /\ preInvCompletedFor' = preInvCompletedFor \cup {txLatestEp}
                              /\ UNCHANGED <<pc, pTurn0, pIsSlashCompact, pIsPrimary,
                                             pObsEp, pObsKey, pObsStale, pObsResumed,
                                             pIsHotShift, pIsRewind, anchorMeta, anchorSeen,
                                             anchorCount, staleEpAnchor, resumeDupAnchor,
                                             slashCompactAnchor, nonPrimaryAnchor,
                                             hotTurnAnchor, rewindReplay,
                                             wipedPostCompactRead>>
    /\ UNCHANGED <<compactions, txLatestEp, txHasPrevEp, txPrevEp, overTail,
                   epAfterTail, tailShift, rewinds, guardOnlyCfg, epStale,
                   resumeAfterCompact, resumedPending, staleCompactDedup,
                   staleResumeDedup>>

\* Step 1b (only when ~AtomicInvalidateAndMark): delayed ClearSessionReads + SetMeta.
PreInvDelayedInvalidate(p) ==
    /\ pc[p] = "checked_inv"
    /\ LET ep       == pObsEp[p]
           key      == pObsKey[p]
           canGate  == CanEnterAnchorGate(pIsSlashCompact[p], pIsPrimary[p])
           sealNoOp == ShouldSealWithoutEmit(pObsStale[p], pObsResumed[p])
       IN  /\ wipedPostCompactRead' = (wipedPostCompactRead \/ (InvalidateOnCompact /\ readCacheEp = txLatestEp /\ txLatestEp > 0))
           /\ readCacheEp' = IF InvalidateOnCompact THEN -1 ELSE readCacheEp
           /\ invMeta' = key
           /\ invSeen' = invSeen \cup {key}
           /\ IF canGate /\ (~AlreadyAnchored(ep, key)) THEN
                  IF sealNoOp THEN
                      /\ anchorMeta' = key
                      /\ anchorSeen' = anchorSeen \cup {key}
                      /\ pc' = [pc EXCEPT ![p] = "idle"]
                      /\ preInvCompletedFor' = preInvCompletedFor \cup {ep}
                  ELSE
                      /\ pc' = [pc EXCEPT ![p] = "built_anchor"]
                      /\ UNCHANGED <<anchorMeta, anchorSeen, preInvCompletedFor>>
              ELSE
                  /\ pc' = [pc EXCEPT ![p] = "idle"]
                  /\ preInvCompletedFor' = preInvCompletedFor \cup {ep}
                  /\ UNCHANGED <<anchorMeta, anchorSeen>>
    /\ UNCHANGED <<compactions, txLatestEp, txHasPrevEp, txPrevEp, overTail,
                   epAfterTail, tailShift, rewinds, guardOnlyCfg, epStale,
                   resumeAfterCompact, pTurn0, pIsSlashCompact, pIsPrimary,
                   pObsEp, pObsKey, pObsStale, pObsResumed, pIsHotShift, pIsRewind,
                   resumedPending, anchorCount, staleEpAnchor, resumeDupAnchor,
                   slashCompactAnchor, nonPrimaryAnchor, hotTurnAnchor, rewindReplay,
                   staleCompactDedup, staleResumeDedup>>

\* Step 2a: Sealed transaction commits and emits Anchor atomically.
PreInvSealAndEmit(p) ==
    /\ pc[p] = "built_anchor"
    /\ LET ep  == pObsEp[p]
           key == pObsKey[p]
       IN  IF SealedAnchorDedup /\ AlreadyAnchored(ep, key) THEN
               /\ pc' = [pc EXCEPT ![p] = "idle"]
               /\ preInvCompletedFor' = preInvCompletedFor \cup {ep}
               /\ UNCHANGED <<anchorMeta, anchorSeen, anchorCount, staleEpAnchor,
                              resumeDupAnchor, slashCompactAnchor, nonPrimaryAnchor,
                              hotTurnAnchor, rewindReplay>>
           ELSE
               /\ anchorMeta' = key
               /\ anchorSeen' = anchorSeen \cup {key}
               /\ anchorCount' = [anchorCount EXCEPT ![ep] = @ + 1]
               /\ staleEpAnchor' = (staleEpAnchor \/ pObsStale[p])
               /\ resumeDupAnchor' = (resumeDupAnchor \/ pObsResumed[p])
               /\ slashCompactAnchor' = (slashCompactAnchor \/ pIsSlashCompact[p])
               /\ nonPrimaryAnchor' = (nonPrimaryAnchor \/ ~pIsPrimary[p])
               /\ hotTurnAnchor' = (hotTurnAnchor \/ pIsHotShift[p])
               /\ rewindReplay' = (rewindReplay \/ pIsRewind[p] \/ (\E e2 \in EpDomain : e2 > ep /\ anchorCount[e2] > 0))
               /\ pc' = [pc EXCEPT ![p] = "idle"]
               /\ preInvCompletedFor' = preInvCompletedFor \cup {ep}
    /\ UNCHANGED <<compactions, txLatestEp, txHasPrevEp, txPrevEp, overTail,
                   epAfterTail, tailShift, rewinds, guardOnlyCfg, epStale,
                   resumeAfterCompact, readCacheEp, invMeta, invSeen,
                   pTurn0, pIsSlashCompact, pIsPrimary, pObsEp, pObsKey,
                   pObsStale, pObsResumed, pIsHotShift, pIsRewind,
                   resumedPending, staleCompactDedup, wipedPostCompactRead,
                   staleResumeDedup>>

\* Step 2b (only when ~CommitBeforeEmit): emits Anchor to stdout BEFORE COMMIT,
\* and COMMIT then fails (ROLLBACK), leaving anchorMeta unwritten.
PreInvEmitThenCommitFails(p) ==
    /\ ~CommitBeforeEmit
    /\ pc[p] = "built_anchor"
    /\ LET ep  == pObsEp[p]
           key == pObsKey[p]
       IN  /\ (~SealedAnchorDedup) \/ (~AlreadyAnchored(ep, key))
           /\ anchorCount' = [anchorCount EXCEPT ![ep] = @ + 1]
           /\ staleEpAnchor' = (staleEpAnchor \/ pObsStale[p])
           /\ resumeDupAnchor' = (resumeDupAnchor \/ pObsResumed[p])
           /\ slashCompactAnchor' = (slashCompactAnchor \/ pIsSlashCompact[p])
           /\ nonPrimaryAnchor' = (nonPrimaryAnchor \/ ~pIsPrimary[p])
           /\ hotTurnAnchor' = (hotTurnAnchor \/ pIsHotShift[p])
           /\ rewindReplay' = (rewindReplay \/ pIsRewind[p] \/ (\E e2 \in EpDomain : e2 > ep /\ anchorCount[e2] > 0))
           /\ pc' = [pc EXCEPT ![p] = "idle"]
           /\ preInvCompletedFor' = preInvCompletedFor \cup {ep}
    /\ UNCHANGED <<compactions, txLatestEp, txHasPrevEp, txPrevEp, overTail,
                   epAfterTail, tailShift, rewinds, guardOnlyCfg, epStale,
                   resumeAfterCompact, readCacheEp, invMeta, invSeen,
                   anchorMeta, anchorSeen, pTurn0, pIsSlashCompact, pIsPrimary,
                   pObsEp, pObsKey, pObsStale, pObsResumed, pIsHotShift, pIsRewind,
                   resumedPending, staleCompactDedup, wipedPostCompactRead,
                   staleResumeDedup>>

Next ==
    \/ GrowPastTailWindow /\ UNCHANGED recovery
    \/ HotTurnTailShift /\ UNCHANGED recovery
    \/ MarkEpisodeStale /\ UNCHANGED recovery
    \/ Compact /\ UNCHANGED recovery
    \/ RewindToPrevEpisode /\ UNCHANGED recovery
    \/ PreToolRead /\ UNCHANGED recovery
    \/ CtxResume /\ UNCHANGED recovery
    \/ (\E p \in Procs, turn0, slash, primary \in BOOLEAN :
          PreInvStart(p, turn0, slash, primary)) /\ UNCHANGED recovery
    \/ (\E p \in Procs : PreInvSealAndEmit(p)) /\ UNCHANGED recovery

\* Only broken transaction variants can yield between check and write or emit
\* before a failing commit. Keep these out of the atomic reference transition.
BrokenNext ==
    \/ Next
    \/ (\E p \in Procs : PreInvDelayedInvalidate(p)) /\ UNCHANGED recovery
    \/ (\E p \in Procs : PreInvEmitThenCommitFails(p)) /\ UNCHANGED recovery
CoreInit == Init /\ recovery = "inactive"
Spec == CoreInit /\ [][Next]_<<vars,recovery>>
BrokenSpec == CoreInit /\ [][BrokenNext]_<<vars,recovery>>

-----------------------------------------------------------------------------
(* Safety invariants                                                       *)

\* 1. Never inject an anchor for a stale compaction episode (CompactionEpisodeStale=TRUE).
NoStaleCompactionAnchor == ~staleEpAnchor

\* 2. Never inject an anchor after ctx_resume already delivered recovery for that compaction.
NoAnchorAfterCtxResume == ~resumeDupAnchor

\* 3. Never inject an anchor on a pending Turn-0 /compact command.
NoAnchorOnPendingSlashCompact == ~slashCompactAnchor

\* 4. Never inject an anchor for subagent, keepalive, or non-primary sessions.
NoNonPrimaryAnchor == ~nonPrimaryAnchor

\* 5. Never inject a duplicate anchor solely because hot turns shifted the 256 KiB tail window.
NoHotTurnAnchorInjection == ~hotTurnAnchor

\* 6. Never re-inject an anchor for an earlier compaction episode (via rewind or overwritten scalar key).
NoStaleEpisodeReplay == ~rewindReplay

\* 7. Every logical compaction episode emits at most one Anchor across concurrent/retried calls (Turn 0 or mid-turn).
SingleShotAnchorPerEpisode == \A e \in EpDomain : anchorCount[e] <= 1

\* 8. After PreInvocation completes for a compaction, read_file never hits stale pre-compact file_reads.
NoStaleReadDedupAfterCompact == ~staleCompactDedup

\* 9. A delayed ClearSessionReads never wipes a fresh post-compact read recorded after recovery.
NoPostCompactReadWipe == ~wipedPostCompactRead

\* 10. After ctx_resume succeeds, read_file never hits stale pre-resume file_reads.
NoStaleReadDedupAfterResume == ~staleResumeDedup

Symm == Permutations(Procs)


\* Independent partition. Project one incoming step against primary indices 10,11,
\* then resolve one cross-slot success against the other slot's failure set.
CONSTANTS FilterRewind, FilterSignals, GuardMissing, GuardTimeout, DropOldBatch,
          NormalizePlanner, ExcludeKeepalive
RecoveryInit ==
    /\ Init
    /\ recovery = [phase |-> "read", owner |-> "", kind |-> "", primary |-> {10,11},
        worker |-> {}, signal |-> FALSE, accepted |-> FALSE, invocation |-> "",
        anchored |-> FALSE, slash |-> FALSE, missing |-> FALSE, timed |-> FALSE,
        outcome |-> "fail", unresolved |-> {}, batch |-> {1,2}, previous |-> TRUE]
ClassifyStep ==
    /\ recovery.phase = "read"
    /\ \E owner \in {"Primary","SwarmWorker","Subagent","Orchestrator"},
          kind \in {"Planner","PrefixedPlanner","User","Compact","Tool"}:
       LET planner == kind = "Planner" \/ (NormalizePlanner /\ kind = "PrefixedPlanner")
       IN recovery' = [recovery EXCEPT !.owner = owner, !.kind = kind, !.phase = "append",
            !.accepted = owner = "Primary" \/ (owner = "Orchestrator" /\ planner)
                         \/ (owner = "SwarmWorker" /\ ~FilterRewind)]
AppendOrRewind ==
    /\ recovery.phase = "append"
    /\ LET worker == recovery.owner = "SwarmWorker"
           idx == IF worker THEN 1 ELSE 12
       IN recovery' = [recovery EXCEPT !.phase = "gate",
            !.primary = IF recovery.accepted THEN {x \in @ : x < idx} \cup {idx} ELSE @,
            !.worker = IF worker THEN {idx} ELSE @,
            !.signal = recovery.kind = "Compact" /\ (~worker \/ ~FilterSignals)]
AnchorGate ==
    /\ recovery.phase = "gate"
    /\ \E k \in {"Absent","Negative","Turn0","MidTurn","Keepalive"}, slash \in BOOLEAN:
       LET pending == slash /\ k # "MidTurn"
       IN recovery' = [recovery EXCEPT !.phase = "slot", !.invocation = k, !.slash = slash,
            !.anchored = recovery.signal /\ k # "Negative" /\ (~ExcludeKeepalive \/ k # "Keepalive")
                         /\ (~SlashCompactDeferGate \/ ~pending)]
SeedOtherSlot ==
    /\ recovery.phase = "slot"
    /\ \E missing, timed, two \in BOOLEAN:
        recovery' = [recovery EXCEPT !.phase = "resolve", !.missing = missing, !.timed = timed,
                     !.unresolved = IF two THEN {1,2} ELSE {1},
                     !.outcome = IF timed THEN "timeout" ELSE "fail"]
ResolveOtherSlot ==
    /\ recovery.phase = "resolve"
    /\ LET left == recovery.unresolved \ {1}
           promote == left # {} /\ ~recovery.timed /\ ~recovery.missing
           pass == left = {} /\ ~(GuardTimeout /\ recovery.timed) /\ ~(GuardMissing /\ recovery.missing)
       IN recovery' = [recovery EXCEPT !.phase = "done", !.unresolved = left,
            !.batch = IF promote /\ DropOldBatch THEN {} ELSE @,
            !.previous = IF left = {} /\ (pass \/ recovery.timed) THEN FALSE ELSE @,
            !.outcome = IF pass THEN "pass" ELSE @]
RecoveryNext ==
    \/ ClassifyStep /\ UNCHANGED vars
    \/ AppendOrRewind /\ UNCHANGED vars
    \/ AnchorGate /\ UNCHANGED vars
    \/ SeedOtherSlot /\ UNCHANGED vars
    \/ ResolveOtherSlot /\ UNCHANGED vars
RecoverySpec == RecoveryInit /\ [][RecoveryNext]_<<vars,recovery>>
WorkerCannotRewindPrimary == recovery.owner = "SwarmWorker" => {10,11} \subseteq recovery.primary
WorkerCannotTriggerPrimaryCompaction == recovery.owner = "SwarmWorker" => ~recovery.signal
PrefixedOrchestratorPlannerIsPrimary ==
    recovery.owner = "Orchestrator" /\ recovery.kind = "PrefixedPlanner" => recovery.accepted
NoAnchorOnKeepalive == recovery.invocation = "Keepalive" => ~recovery.anchored
NoFalsePassOnMissingDetails == recovery.missing => recovery.outcome # "pass"
TimeoutSurvivesCrossSlotClear ==
    recovery.phase = "done" /\ recovery.timed /\ recovery.unresolved = {} =>
        recovery.outcome = "timeout" /\ ~recovery.previous
PromotedFailureHasNoOldBatch ==
    recovery.phase = "done" /\ recovery.unresolved # {} /\ ~recovery.timed /\ ~recovery.missing =>
        recovery.batch = {}
=============================================================================
