--------------------------- MODULE IndexCoherence ---------------------------
(***************************************************************************)
(* Coherence contract for agy-dart's cached / indexed read paths.          *)
(*                                                                         *)
(* Part 1 (workspace index) covers internal/fasttools/ (batch_search.go,    *)
(* read_slices.go, apply_edits.go), internal/index/index.go, and the       *)
(* planned persistent trigram/directory index fed by a filesystem watcher. *)
(* Part 2 (SQLite mirror) covers the planned in-process mirror of          *)
(* internal/store/fts.go guarded by PRAGMA data_version.                   *)
(* Part 3 (SearchCache + Pool) covers internal/fasttools/batch_search.go,  *)
(* internal/fasttools/fasttools.go, internal/fasttools/apply_edits.go, and *)
(* internal/index/index.go (Pool LRU eviction, Workspace.generation,       *)
(* skippedBinary stat cache, and SearchCache with tracked=nil).            *)
(*                                                                         *)
(* Every file is abstracted to a content version number and a stat         *)
(* signature (size, mtimeNs, ino). Create, edit and delete are all "the    *)
(* content version went up".                                               *)
(***************************************************************************)
EXTENDS Naturals, FiniteSets, TLC

CONSTANTS
    Files,            \* workspace paths
    NoFile,           \* "no apply_edits call in flight"
    MaxWrites,        \* bound: total disk writes
    MaxOverflows,     \* bound: watcher overflow/error notifications
    MaxDbCommits,     \* bound: SQLite commits (own + external)
    MaxPoolEvicts,    \* bound: Pool LRU evictions (DefaultMaxWorkspaces = 4)
    ReindexBudget,    \* more stale paths than this => full epoch rebuild
    \* Guards of the design. All TRUE in IndexCoherence.cfg; flip exactly
    \* one to FALSE to get the broken variant that guard protects against.
    StatSweep,            \* barrier stats every indexed path, not only dirty ones
    SyncInvalidate,       \* apply_edits marks its paths dirty before returning
    GenGuard,             \* reindex clears dirty marks only if gen did not move
    OverflowRebuild,      \* overflow flag forces a full epoch rebuild
    CheckDataVersion,     \* mirror read compares PRAGMA data_version first
    DvBeforeContent,      \* refresh reads data_version before the rows
    OwnWriteInvalidate,   \* own-connection commit invalidates the mirror
    SyncBeforeCacheGet,   \* batch_search runs ws.Sync() before SearchCache.Get
    ClearCacheOnApplyEdits, \* apply_edits calls d.Cache.Clear() before returning
    MonotonicWsID,        \* BuildWorkspace assigns a monotonic Workspace.id for cache keys
    PreReadStat,          \* ColdSearch caches pre-read os.Stat snapshot and re-verifies before Put
    CacheEpochGuard       \* SearchCache.Clear() bumps epoch; PutIfEpoch rejects stale epochs

VARIABLES
    \* --- disk and OS watcher --------------------------------------------
    ver,          \* [Files -> Nat] content version on disk
    sig,          \* [Files -> Nat] stat signature on disk
    writes,       \* writes so far (also the source of fresh signatures)
    pending,      \* fs.watch events queued by the OS, not yet delivered;
                  \* a set, so repeated writes to one path coalesce
    overflow,     \* the watcher reported overflow/error; it is dead until re-armed
    overflows,
    \* --- the index (in-process) ------------------------------------------
    idxVer,       \* [Files -> Nat] content version held by the index
    idxSig,       \* [Files -> Nat] stat signature recorded when indexed
    dirty,        \* dirty path set
    gen,          \* generation counter, bumped by every invalidation
    epoch,        \* number of full rebuilds
    aeFile,       \* path runApplyEdits has written but not yet invalidated
    \* --- one query (runBatchSearch / runReadSlices) ----------------------
    qPhase,       \* "idle" | "commit" | "done"
    qGen,         \* gen captured when the sync barrier read the disk
    qSet,         \* paths the barrier re-reads
    snap,         \* what the barrier read: [Files -> <<ver, sig>>]
    qRebuilt,     \* the barrier chose a full epoch rebuild
    served,       \* [Files -> Nat] versions the completed query returned
    \* --- ghosts (exist only to state the properties) ---------------------
    owed,         \* newest version of each path the engine can know about:
                  \* stat-visible, delivered by the watcher, written by
                  \* runApplyEdits, or covered by an overflow
    need,         \* owed, captured when the barrier ran
    unresolved,   \* an overflow happened and no later rebuild finished
    qOvf,         \* unresolved, captured when the barrier ran
    \* --- SQLite mirror ----------------------------------------------------
    dbVer,        \* committed content version of the database
    dataVersion,  \* PRAGMA data_version as our connection sees it
    commits,
    mirrorVer,    \* content version held by the in-process mirror
    mirrorDv,     \* data_version recorded at the last refresh
    mirrorValid,  \* FALSE after an own-connection commit
    dbPhase,      \* "idle" | "checked" | "done"
    capDv, capVer,\* values captured by the first step of a mirror read
    dbServed,     \* version the completed read returned
    dbNeed,       \* dbVer when the read checked data_version (ghost)
    \* --- Part 3: Pool + Workspace.id/generation + SearchCache -------------
    cDiskVer,     \* [Files -> Nat] content version on disk
    cDiskSig,     \* [Files -> Nat] stat signature on disk
    cDiskBin,     \* [Files -> BOOLEAN] whether file is binary on disk
    cWrites,      \* disk writes so far in Part 3
    cWsPresent,   \* Workspace is currently in Pool (not evicted)
    cWsID,        \* Workspace.id (monotonic per BuildWorkspace when MonotonicWsID=TRUE)
    cNextWsID,    \* process-wide monotonic nextWorkspaceID counter
    cWsBuildSeq,  \* Pool.Revision(root): bumped on Pool build and Pool eviction
    cWsGen,       \* Workspace.generation (starts at 1 in BuildWorkspace)
    cWsIdxVer,    \* [Files -> Nat] version held in Workspace
    cWsIdxSig,    \* [Files -> Nat] stat signature held in Workspace
    cWsBin,       \* [Files -> BOOLEAN] whether Workspace skipped as binary
    cWsBinSig,    \* [Files -> Nat] skippedBinary stat signature in Workspace
    cEvicts,      \* Pool LRU evictions so far
    cCacheEpoch,  \* SearchCache.epoch (bumped on Clear)
    cScValid,     \* SearchCache holds an entry for the modeled query
    cScWsID,      \* Workspace.id key stored in SearchCache (0 when ws == nil)
    cScGen,       \* generation key stored in SearchCache (0 when ws == nil)
    cScBuildSeq,  \* Pool.Revision(root) stored in SearchCache for cold (ws == nil) keys
    cScVer,       \* [Files -> Nat] cached result versions
    cScBin,       \* [Files -> BOOLEAN] cached binary mask
    cScTracked,   \* TRUE iff cached with tracked stats (ws == nil path)
    cScTrackSig,  \* [Files -> Nat] stat signatures stored in SearchCache
    cPhase,       \* "idle" | "miss_read" | "miss_put" | "done"
    cCapWs,       \* whether ws != nil when batch_search checked cache
    cCapWsID,     \* ws.ID() captured before search.Run
    cCapGen,      \* ws.Generation() captured before search.Run
    cCapBuildSeq, \* Pool.Revision(root) captured before search.Run
    cCapCacheEpoch, \* d.Cache.Epoch() captured before search.Run
    cCapPreSig,   \* [Files -> Nat] pre-read stat snapshot captured before search.Run
    cRunVer,      \* [Files -> Nat] versions read by search.Run
    cRunBin,      \* [Files -> BOOLEAN] binary flags seen by search.Run
    cServedVer,   \* [Files -> Nat] versions returned by completed batch_search
    cServedBin,   \* [Files -> BOOLEAN] binary flags returned
    cOwedVer,     \* [Files -> Nat] ghost: newest version visible to barrier
    cOwedBin,     \* [Files -> BOOLEAN] ghost: binary state visible to barrier
    cNeedVer,     \* [Files -> Nat] ghost: cOwedVer captured at barrier
    cNeedBin      \* [Files -> BOOLEAN] ghost: cOwedBin captured at barrier

fileVars == <<ver, sig, writes, pending, overflow, overflows, idxVer, idxSig,
              dirty, gen, epoch, aeFile, qPhase, qGen, qSet, snap, qRebuilt,
              served, owed, need, unresolved, qOvf>>
dbVars   == <<dbVer, dataVersion, commits, mirrorVer, mirrorDv, mirrorValid,
              dbPhase, capDv, capVer, dbServed, dbNeed>>
cacheVars == <<cDiskVer, cDiskSig, cDiskBin, cWrites, cWsPresent, cWsID,
               cNextWsID, cWsBuildSeq, cWsGen, cWsIdxVer, cWsIdxSig, cWsBin,
               cWsBinSig, cEvicts, cCacheEpoch, cScValid, cScWsID, cScGen,
               cScBuildSeq, cScVer, cScBin, cScTracked, cScTrackSig, cPhase,
               cCapWs, cCapWsID, cCapGen, cCapBuildSeq, cCapCacheEpoch,
               cCapPreSig, cRunVer, cRunBin, cServedVer, cServedBin, cOwedVer,
               cOwedBin, cNeedVer, cNeedBin>>
vars     == <<fileVars, dbVars, cacheVars>>

Zero    == [f \in Files |-> 0]
NoBin   == [f \in Files |-> FALSE]
NoSnap  == [f \in Files |-> <<0, 0>>]

Init ==
    /\ ver = Zero /\ sig = Zero /\ writes = 0
    /\ pending = {} /\ overflow = FALSE /\ overflows = 0
    /\ idxVer = Zero /\ idxSig = Zero /\ dirty = {} /\ gen = 0 /\ epoch = 0
    /\ aeFile = NoFile
    /\ qPhase = "idle" /\ qGen = 0 /\ qSet = {} /\ snap = NoSnap
    /\ qRebuilt = FALSE /\ served = Zero
    /\ owed = Zero /\ need = Zero /\ unresolved = FALSE /\ qOvf = FALSE
    /\ dbVer = 0 /\ dataVersion = 0 /\ commits = 0
    /\ mirrorVer = 0 /\ mirrorDv = 0 /\ mirrorValid = TRUE
    /\ dbPhase = "idle" /\ capDv = 0 /\ capVer = 0 /\ dbServed = 0 /\ dbNeed = 0
    /\ cDiskVer = Zero /\ cDiskSig = Zero /\ cDiskBin = NoBin /\ cWrites = 0
    /\ cWsPresent = FALSE /\ cWsID = 0 /\ cNextWsID = 0 /\ cWsBuildSeq = 0 /\ cWsGen = 0
    /\ cWsIdxVer = Zero /\ cWsIdxSig = Zero /\ cWsBin = NoBin /\ cWsBinSig = Zero
    /\ cEvicts = 0 /\ cCacheEpoch = 0
    /\ cScValid = FALSE /\ cScWsID = 0 /\ cScGen = 0 /\ cScBuildSeq = 0 /\ cScVer = Zero /\ cScBin = NoBin
    /\ cScTracked = FALSE /\ cScTrackSig = Zero
    /\ cPhase = "idle" /\ cCapWs = FALSE /\ cCapWsID = 0 /\ cCapGen = 0
    /\ cCapBuildSeq = 0 /\ cCapCacheEpoch = 0 /\ cCapPreSig = Zero
    /\ cRunVer = Zero /\ cRunBin = NoBin
    /\ cServedVer = Zero /\ cServedBin = NoBin
    /\ cOwedVer = Zero /\ cOwedBin = NoBin /\ cNeedVer = Zero /\ cNeedBin = NoBin

-----------------------------------------------------------------------------
(* Part 1: disk, watcher, index, query                                     *)

\* One write to f. stealth = same-length edit inside one mtime tick: the
\* content changes and the stat signature does not.
\* A dead watcher (overflow) produces no event; the forced rebuild covers it.
DiskWrite(f, stealth) ==
    /\ writes < MaxWrites
    /\ writes' = writes + 1
    /\ ver' = [ver EXCEPT ![f] = @ + 1]
    /\ sig' = IF stealth THEN sig ELSE [sig EXCEPT ![f] = writes + 1]
    /\ pending' = IF overflow THEN pending ELSE pending \cup {f}
    /\ owed' = IF (~stealth) \/ overflow
                 THEN [owed EXCEPT ![f] = ver[f] + 1]
                 ELSE owed

\* Another process (editor, git checkout, formatter) writes f.
ExternalWrite(f) ==
    /\ \E stealth \in BOOLEAN : DiskWrite(f, stealth)
    /\ UNCHANGED <<overflow, overflows, idxVer, idxSig, dirty, gen, epoch,
                   aeFile, qPhase, qGen, qSet, snap, qRebuilt, served, need,
                   unresolved, qOvf>>
    /\ UNCHANGED <<dbVars, cacheVars>>

\* runApplyEdits, step 1: commitPlannedWrites puts the new content on disk.
ApplyEditsWrite(f) ==
    /\ aeFile = NoFile
    /\ \E stealth \in BOOLEAN : DiskWrite(f, stealth)
    /\ aeFile' = f
    /\ UNCHANGED <<overflow, overflows, idxVer, idxSig, dirty, gen, epoch,
                   qPhase, qGen, qSet, snap, qRebuilt, served, need,
                   unresolved, qOvf>>
    /\ UNCHANGED <<dbVars, cacheVars>>

\* runApplyEdits, step 2: invalidateFileCaches, then the call returns.
\* From here on every query owes the caller the edited content.
ApplyEditsInvalidate ==
    /\ aeFile # NoFile
    /\ dirty' = IF SyncInvalidate THEN dirty \cup {aeFile} ELSE dirty
    /\ gen' = IF SyncInvalidate THEN gen + 1 ELSE gen
    /\ owed' = [owed EXCEPT ![aeFile] = ver[aeFile]]
    /\ aeFile' = NoFile
    /\ UNCHANGED <<ver, sig, writes, pending, overflow, overflows, idxVer,
                   idxSig, epoch, qPhase, qGen, qSet, snap, qRebuilt, served,
                   need, unresolved, qOvf>>
    /\ UNCHANGED <<dbVars, cacheVars>>

\* The fs.watch callback for f finally runs (any delay is allowed).
WatcherDeliver(f) ==
    /\ f \in pending
    /\ pending' = pending \ {f}
    /\ dirty' = dirty \cup {f}
    /\ gen' = gen + 1
    /\ owed' = [owed EXCEPT ![f] = ver[f]]
    /\ UNCHANGED <<ver, sig, writes, overflow, overflows, idxVer, idxSig,
                   epoch, aeFile, qPhase, qGen, qSet, snap, qRebuilt, served,
                   need, unresolved, qOvf>>
    /\ UNCHANGED <<dbVars, cacheVars>>

\* The watcher's overflow/error callback runs: queued events are lost and
\* the watcher stays dead until a rebuild re-arms it.
WatcherOverflow ==
    /\ ~overflow
    /\ overflows < MaxOverflows
    /\ overflows' = overflows + 1
    /\ overflow' = TRUE
    /\ pending' = {}
    /\ gen' = gen + 1
    /\ owed' = ver
    /\ unresolved' = TRUE
    /\ UNCHANGED <<ver, sig, writes, idxVer, idxSig, dirty, epoch, aeFile,
                   qPhase, qGen, qSet, snap, qRebuilt, served, need, qOvf>>
    /\ UNCHANGED <<dbVars, cacheVars>>

\* Sync barrier, step 1: decide what to re-read and read it from disk.
\* A rebuild re-arms the watcher before it scans.
BarrierRead ==
    /\ qPhase \in {"idle", "done"}
    /\ LET mismatch == {f \in Files : idxSig[f] # sig[f]}
           stale    == IF StatSweep THEN mismatch \cup dirty ELSE dirty
           rebuild  == (OverflowRebuild /\ overflow)
                          \/ Cardinality(stale) > ReindexBudget
           reread   == IF rebuild THEN Files ELSE stale
       IN  /\ qSet' = reread
           /\ qRebuilt' = rebuild
           /\ snap' = [f \in Files |->
                          IF f \in reread THEN <<ver[f], sig[f]>> ELSE <<0, 0>>]
           /\ overflow' = IF rebuild THEN FALSE ELSE overflow
           /\ pending' = IF rebuild THEN {} ELSE pending
           /\ epoch' = IF rebuild THEN epoch + 1 ELSE epoch
    /\ qGen' = gen
    /\ need' = owed
    /\ qOvf' = unresolved
    /\ qPhase' = "commit"
    /\ UNCHANGED <<ver, sig, writes, overflows, idxVer, idxSig, dirty, gen,
                   aeFile, served, owed, unresolved>>
    /\ UNCHANGED <<dbVars, cacheVars>>

\* Sync barrier, step 2: store what was read, then answer from the index.
\* Dirty marks are cleared only when no invalidation arrived since step 1.
BarrierCommitAndServe ==
    /\ qPhase = "commit"
    /\ idxVer' = [f \in Files |-> IF f \in qSet THEN snap[f][1] ELSE idxVer[f]]
    /\ idxSig' = [f \in Files |-> IF f \in qSet THEN snap[f][2] ELSE idxSig[f]]
    /\ dirty' = IF (~GenGuard) \/ gen = qGen THEN dirty \ qSet ELSE dirty
    /\ unresolved' = IF qRebuilt /\ ~overflow THEN FALSE ELSE unresolved
    /\ served' = idxVer'
    /\ snap' = NoSnap
    /\ qPhase' = "done"
    /\ UNCHANGED <<ver, sig, writes, pending, overflow, overflows, gen, epoch,
                   aeFile, qGen, qSet, qRebuilt, owed, need, qOvf>>
    /\ UNCHANGED <<dbVars, cacheVars>>

FileNext ==
    \/ \E f \in Files : ExternalWrite(f)
    \/ \E f \in Files : ApplyEditsWrite(f)
    \/ \E f \in Files : WatcherDeliver(f)
    \/ ApplyEditsInvalidate
    \/ WatcherOverflow
    \/ BarrierRead
    \/ BarrierCommitAndServe

-----------------------------------------------------------------------------
(* Part 2: SQLite mirror guarded by PRAGMA data_version                    *)

\* Another process commits. SQLite advances data_version for our connection.
ExternalCommit ==
    /\ commits < MaxDbCommits
    /\ commits' = commits + 1
    /\ dbVer' = dbVer + 1
    /\ dataVersion' = dataVersion + 1
    /\ UNCHANGED <<mirrorVer, mirrorDv, mirrorValid, dbPhase, capDv, capVer,
                   dbServed, dbNeed>>
    /\ UNCHANGED <<fileVars, cacheVars>>

\* Our own connection commits. SQLite does NOT advance data_version for the
\* connection that wrote, so the write path must invalidate the mirror itself.
\* node:sqlite DatabaseSync is synchronous: this cannot split a mirror read.
OwnCommit ==
    /\ dbPhase # "checked"
    /\ commits < MaxDbCommits
    /\ commits' = commits + 1
    /\ dbVer' = dbVer + 1
    /\ mirrorValid' = IF OwnWriteInvalidate THEN FALSE ELSE mirrorValid
    /\ UNCHANGED <<dataVersion, mirrorVer, mirrorDv, dbPhase, capDv, capVer,
                   dbServed, dbNeed>>
    /\ UNCHANGED <<fileVars, cacheVars>>

\* Mirror read, step 1: read PRAGMA data_version.
MirrorCheck ==
    /\ dbPhase \in {"idle", "done"}
    /\ capDv' = dataVersion
    /\ capVer' = dbVer
    /\ dbNeed' = dbVer
    /\ dbPhase' = "checked"
    /\ UNCHANGED <<dbVer, dataVersion, commits, mirrorVer, mirrorDv,
                   mirrorValid, dbServed>>
    /\ UNCHANGED <<fileVars, cacheVars>>

\* Mirror read, step 2: refresh from the database if needed, then answer.
\* The safe order records the data_version read BEFORE the rows.
MirrorRefreshAndServe ==
    /\ dbPhase = "checked"
    /\ LET refresh == (~mirrorValid) \/ (CheckDataVersion /\ capDv # mirrorDv)
       IN  /\ mirrorVer' = IF refresh
                             THEN (IF DvBeforeContent THEN dbVer ELSE capVer)
                             ELSE mirrorVer
           /\ mirrorDv' = IF refresh
                            THEN (IF DvBeforeContent THEN capDv ELSE dataVersion)
                            ELSE mirrorDv
    /\ mirrorValid' = TRUE
    /\ dbServed' = mirrorVer'
    /\ dbPhase' = "done"
    /\ UNCHANGED <<dbVer, dataVersion, commits, capDv, capVer, dbNeed>>
    /\ UNCHANGED <<fileVars, cacheVars>>

DbNext ==
    \/ ExternalCommit
    \/ OwnCommit
    \/ MirrorCheck
    \/ MirrorRefreshAndServe

-----------------------------------------------------------------------------
(* Part 3: Pool eviction, Workspace.generation, skippedBinary, SearchCache *)

\* External write (normal or stealth; text or binary).
CacheExternalWrite(f) ==
    /\ cWrites < MaxWrites
    /\ \E stealth \in BOOLEAN, isBin \in BOOLEAN :
        /\ cWrites' = cWrites + 1
        /\ cDiskVer' = [cDiskVer EXCEPT ![f] = @ + 1]
        /\ cDiskSig' = IF stealth THEN cDiskSig ELSE [cDiskSig EXCEPT ![f] = cWrites + 1]
        /\ cDiskBin' = [cDiskBin EXCEPT ![f] = isBin]
        /\ cOwedVer' = IF ~stealth THEN [cOwedVer EXCEPT ![f] = cDiskVer[f] + 1] ELSE cOwedVer
        /\ cOwedBin' = IF ~stealth THEN [cOwedBin EXCEPT ![f] = isBin] ELSE cOwedBin
    /\ UNCHANGED <<cWsPresent, cWsID, cNextWsID, cWsBuildSeq, cWsGen, cWsIdxVer,
                   cWsIdxSig, cWsBin, cWsBinSig, cEvicts, cCacheEpoch, cScValid,
                   cScWsID, cScGen, cScBuildSeq, cScVer, cScBin, cScTracked,
                   cScTrackSig, cPhase, cCapWs, cCapWsID, cCapGen, cCapBuildSeq,
                   cCapCacheEpoch, cCapPreSig, cRunVer, cRunBin, cServedVer,
                   cServedBin, cNeedVer, cNeedBin>>
    /\ UNCHANGED <<fileVars, dbVars>>

\* apply_edits commits to disk, calls Pool.Invalidate, and calls d.Cache.Clear().
CacheApplyEdits(f) ==
    /\ cWrites < MaxWrites
    /\ ~cDiskBin[f]
    /\ \E stealth \in BOOLEAN :
        /\ cWrites' = cWrites + 1
        /\ cDiskVer' = [cDiskVer EXCEPT ![f] = @ + 1]
        /\ cDiskSig' = IF stealth THEN cDiskSig ELSE [cDiskSig EXCEPT ![f] = cWrites + 1]
        /\ cOwedVer' = [cOwedVer EXCEPT ![f] = cDiskVer[f] + 1]
        /\ cOwedBin' = [cOwedBin EXCEPT ![f] = FALSE]
        /\ IF cWsPresent
             THEN /\ cWsIdxVer' = [cWsIdxVer EXCEPT ![f] = cDiskVer[f] + 1]
                  /\ cWsIdxSig' = [cWsIdxSig EXCEPT ![f] = IF stealth THEN cDiskSig[f] ELSE cWrites + 1]
                  /\ cWsGen' = cWsGen + 1
             ELSE UNCHANGED <<cWsIdxVer, cWsIdxSig, cWsGen>>
    /\ cScValid' = IF ClearCacheOnApplyEdits THEN FALSE ELSE cScValid
    /\ cCacheEpoch' = IF ClearCacheOnApplyEdits THEN cCacheEpoch + 1 ELSE cCacheEpoch
    /\ UNCHANGED <<cDiskBin, cWsPresent, cWsID, cNextWsID, cWsBuildSeq, cWsBin,
                   cWsBinSig, cEvicts, cScWsID, cScGen, cScBuildSeq, cScVer,
                   cScBin, cScTracked, cScTrackSig, cPhase, cCapWs, cCapWsID,
                   cCapGen, cCapBuildSeq, cCapCacheEpoch, cCapPreSig, cRunVer,
                   cRunBin, cServedVer, cServedBin, cNeedVer, cNeedBin>>
    /\ UNCHANGED <<fileVars, dbVars>>

\* Pool.putLocked evicts the workspace when another workspace enters a full 4-slot Pool.
\* SearchCache is NOT cleared on Pool eviction.
CachePoolEvict ==
    /\ cWsPresent
    /\ cEvicts < MaxPoolEvicts
    /\ cWsPresent' = FALSE
    /\ cWsBuildSeq' = cWsBuildSeq + 1
    /\ cEvicts' = cEvicts + 1
    /\ UNCHANGED <<cDiskVer, cDiskSig, cDiskBin, cWrites, cWsID, cNextWsID,
                   cWsGen, cWsIdxVer, cWsIdxSig, cWsBin, cWsBinSig,
                   cCacheEpoch, cScValid, cScWsID, cScGen, cScBuildSeq, cScVer,
                   cScBin, cScTracked, cScTrackSig, cPhase, cCapWs, cCapWsID,
                   cCapGen, cCapBuildSeq, cCapCacheEpoch, cCapPreSig, cRunVer,
                   cRunBin, cServedVer, cServedBin, cOwedVer, cOwedBin,
                   cNeedVer, cNeedBin>>
    /\ UNCHANGED <<fileVars, dbVars>>

\* BuildWorkspace builds a Workspace from disk, assigns monotonic id, and initializes generation := 1.
CachePoolBuild ==
    /\ ~cWsPresent
    /\ cWsPresent' = TRUE
    /\ cNextWsID' = IF MonotonicWsID THEN cNextWsID + 1 ELSE cNextWsID
    /\ cWsID' = IF MonotonicWsID THEN cNextWsID + 1 ELSE 1
    /\ cWsBuildSeq' = cWsBuildSeq + 1
    /\ cWsGen' = 1
    /\ cWsIdxVer' = cDiskVer
    /\ cWsIdxSig' = cDiskSig
    /\ cWsBin' = cDiskBin
    /\ cWsBinSig' = cDiskSig
    /\ cOwedVer' = cDiskVer
    /\ cOwedBin' = cDiskBin
    /\ UNCHANGED <<cDiskVer, cDiskSig, cDiskBin, cWrites, cEvicts, cCacheEpoch,
                   cScValid, cScWsID, cScGen, cScBuildSeq, cScVer, cScBin,
                   cScTracked, cScTrackSig, cPhase, cCapWs, cCapWsID, cCapGen,
                   cCapBuildSeq, cCapCacheEpoch, cCapPreSig, cRunVer, cRunBin,
                   cServedVer, cServedBin, cNeedVer, cNeedBin>>
    /\ UNCHANGED <<fileVars, dbVars>>

\* batch_search step 1: optionally run ws.Sync(), compute key with ws.ID()/ws.Generation(),
\* check SearchCache, and on miss capture cacheEpoch, Pool.Revision, and pre-read stats (if ws == nil).
CacheSearchStart ==
    /\ cPhase \in {"idle", "done"}
    /\ LET changed == {f \in Files :
                         IF cWsBin[f]
                           THEN (cWsBinSig[f] # cDiskSig[f])
                           ELSE (cWsIdxSig[f] # cDiskSig[f] \/ cDiskBin[f])}
           doSync  == cWsPresent /\ SyncBeforeCacheGet /\ (changed # {})
           nextWs  == IF cWsPresent THEN cWsID ELSE 0
           nextGen == IF ~cWsPresent THEN 0
                      ELSE IF doSync THEN cWsGen + 1 ELSE cWsGen
           coldSeqOK == cWsPresent \/ (~MonotonicWsID) \/ (cScBuildSeq = cWsBuildSeq)
           trackedOK == (~cScTracked) \/ (\A f \in Files : cScTrackSig[f] = cDiskSig[f])
           hit == cScValid /\ (cScWsID = nextWs) /\ (cScGen = nextGen) /\ coldSeqOK /\ trackedOK
       IN  /\ IF doSync
                THEN /\ cWsIdxVer' = [f \in Files |-> IF f \in changed THEN cDiskVer[f] ELSE cWsIdxVer[f]]
                     /\ cWsIdxSig' = [f \in Files |-> IF f \in changed THEN cDiskSig[f] ELSE cWsIdxSig[f]]
                     /\ cWsBin'    = [f \in Files |-> IF f \in changed THEN cDiskBin[f] ELSE cWsBin[f]]
                     /\ cWsBinSig' = [f \in Files |-> IF f \in changed THEN cDiskSig[f] ELSE cWsBinSig[f]]
                     /\ cWsGen'    = cWsGen + 1
                ELSE UNCHANGED <<cWsIdxVer, cWsIdxSig, cWsBin, cWsBinSig, cWsGen>>
           /\ cNeedVer' = cOwedVer
           /\ cNeedBin' = cOwedBin
           /\ IF hit
                THEN /\ cServedVer' = cScVer
                     /\ cServedBin' = cScBin
                     /\ cPhase' = "done"
                     /\ UNCHANGED <<cCapWs, cCapWsID, cCapGen, cCapBuildSeq,
                                    cCapCacheEpoch, cCapPreSig>>
                ELSE /\ cCapWs' = cWsPresent
                     /\ cCapWsID' = nextWs
                     /\ cCapGen' = nextGen
                     /\ cCapBuildSeq' = cWsBuildSeq
                     /\ cCapCacheEpoch' = cCacheEpoch
                     /\ cCapPreSig' = IF cWsPresent THEN Zero ELSE cDiskSig
                     /\ cPhase' = "miss_read"
                     /\ UNCHANGED <<cServedVer, cServedBin>>
    /\ UNCHANGED <<cDiskVer, cDiskSig, cDiskBin, cWrites, cWsPresent, cWsID,
                   cNextWsID, cWsBuildSeq, cEvicts, cCacheEpoch, cScValid,
                   cScWsID, cScGen, cScBuildSeq, cScVer, cScBin, cScTracked,
                   cScTrackSig, cRunVer, cRunBin, cOwedVer, cOwedBin>>
    /\ UNCHANGED <<fileVars, dbVars>>

\* batch_search step 2a: search.Run reads fresh disk / ReadFreshContent.
CacheSearchRun ==
    /\ cPhase = "miss_read"
    /\ cRunVer' = [f \in Files |->
                      IF cCapWs /\ ~cWsBin[f] /\ (cWsIdxSig[f] = cDiskSig[f])
                        THEN cWsIdxVer[f]
                        ELSE cDiskVer[f]]
    /\ cRunBin' = [f \in Files |->
                      IF cCapWs /\ cWsBin[f] /\ (cWsBinSig[f] = cDiskSig[f])
                        THEN TRUE
                        ELSE cDiskBin[f]]
    /\ cPhase' = "miss_put"
    /\ UNCHANGED <<cDiskVer, cDiskSig, cDiskBin, cWrites, cWsPresent, cWsID,
                   cNextWsID, cWsBuildSeq, cWsGen, cWsIdxVer, cWsIdxSig, cWsBin,
                   cWsBinSig, cEvicts, cCacheEpoch, cScValid, cScWsID, cScGen,
                   cScBuildSeq, cScVer, cScBin, cScTracked, cScTrackSig, cCapWs,
                   cCapWsID, cCapGen, cCapBuildSeq, cCapCacheEpoch, cCapPreSig,
                   cServedVer, cServedBin, cOwedVer, cOwedBin, cNeedVer, cNeedBin>>
    /\ UNCHANGED <<fileVars, dbVars>>

\* batch_search step 2b: mcp.Fitted verifies pre-read stats + Pool.Revision (if ws==nil) and PutIfEpoch.
CacheSearchPut ==
    /\ cPhase = "miss_put"
    /\ LET epochOK   == (~CacheEpochGuard) \/ (cCacheEpoch = cCapCacheEpoch)
           preStatOK == (~PreReadStat) \/ cCapWs \/ (\A f \in Files : cCapPreSig[f] = cDiskSig[f])
           poolRevOK == (~PreReadStat) \/ cCapWs \/ (cWsBuildSeq = cCapBuildSeq)
           doPut     == epochOK /\ preStatOK /\ poolRevOK
           putSig    == IF PreReadStat THEN cCapPreSig ELSE cDiskSig
       IN  IF doPut
             THEN /\ cScValid'    = TRUE
                  /\ cScWsID'     = cCapWsID
                  /\ cScGen'      = cCapGen
                  /\ cScBuildSeq' = cCapBuildSeq
                  /\ cScVer'      = cRunVer
                  /\ cScBin'      = cRunBin
                  /\ cScTracked'  = ~cCapWs
                  /\ cScTrackSig' = IF cCapWs THEN Zero ELSE putSig
             ELSE UNCHANGED <<cScValid, cScWsID, cScGen, cScBuildSeq, cScVer,
                             cScBin, cScTracked, cScTrackSig>>
    /\ cServedVer' = cRunVer
    /\ cServedBin' = cRunBin
    /\ cPhase' = "done"
    /\ UNCHANGED <<cDiskVer, cDiskSig, cDiskBin, cWrites, cWsPresent, cWsID,
                   cNextWsID, cWsBuildSeq, cWsGen, cWsIdxVer, cWsIdxSig, cWsBin,
                   cWsBinSig, cEvicts, cCacheEpoch, cCapWs, cCapWsID, cCapGen,
                   cCapBuildSeq, cCapCacheEpoch, cCapPreSig, cRunVer, cRunBin,
                   cOwedVer, cOwedBin, cNeedVer, cNeedBin>>
    /\ UNCHANGED <<fileVars, dbVars>>

CacheNext ==
    \/ \E f \in Files : CacheExternalWrite(f)
    \/ \E f \in Files : CacheApplyEdits(f)
    \/ CachePoolEvict
    \/ CachePoolBuild
    \/ CacheSearchStart
    \/ CacheSearchRun
    \/ CacheSearchPut

-----------------------------------------------------------------------------
Next == FileNext \/ DbNext

Spec == Init /\ [][Next]_vars

\* The parts share no variable, so each part is checked on its own state graph.
\* IndexCoherenceDeep.cfg checks FileSpec with larger bounds;
\* IndexCoherenceCache.cfg checks CacheSpec (Part 3).
FileSpec  == Init /\ [][FileNext]_vars
DbSpec    == Init /\ [][DbNext]_vars
CacheSpec == Init /\ [][CacheNext]_vars

Symm == Permutations(Files)

-----------------------------------------------------------------------------
(* Properties                                                              *)

\* A completed query never returns a path at a version older than the one
\* the engine could know about when its sync barrier ran.
NoStaleReadAfterBarrier ==
    qPhase = "done" => \A f \in Files : served[f] >= need[f]

\* A query whose barrier ran under an unresolved overflow answered from a
\* full epoch rebuild, never from entries cached before it.
OverflowForcesRebuild ==
    (qPhase = "done" /\ qOvf) => qRebuilt

\* A completed mirror read returns at least what was committed (by anyone)
\* when it checked data_version.
CrossProcessDataVersionCoherence ==
    dbPhase = "done" => dbServed >= dbNeed

\* A completed batch_search never returns a file state older than what was
\* stat-visible, apply_edits-written, or built when its barrier ran.
SearchCacheCoherence ==
    cPhase = "done" =>
        \A f \in Files : cServedVer[f] >= cNeedVer[f]

=============================================================================
