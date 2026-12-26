--------------------------- MODULE IndexCoherence ---------------------------
EXTENDS Naturals, FiniteSets, TLC

CONSTANTS
    Files,
    NoFile,
    MaxWrites,
    MaxOverflows,
    MaxDbCommits,
    MaxPoolEvicts,
    ReindexBudget,
    StatSweep,
    SyncInvalidate,
    GenGuard,
    OverflowRebuild,
    CheckDataVersion,
    DvBeforeContent,
    OwnWriteInvalidate,
    SyncBeforeCacheGet,
    ClearCacheOnApplyEdits,
    MonotonicWsID,
    PreReadStat,
    CacheEpochGuard

VARIABLES
    ver,
    sig,
    writes,
    pending,
    overflow,
    overflows,
    idxVer,
    idxSig,
    dirty,
    gen,
    epoch,
    aeFile,
    qPhase,
    qGen,
    qSet,
    snap,
    qRebuilt,
    served,
    owed,
    need,
    unresolved,
    qOvf,
    dbVer,
    dataVersion,
    commits,
    mirrorVer,
    mirrorDv,
    mirrorValid,
    dbPhase,
    capDv, capVer,
    dbServed,
    dbNeed,
    cDiskVer,
    cDiskSig,
    cDiskBin,
    cWrites,
    cWsPresent,
    cWsID,
    cNextWsID,
    cWsBuildSeq,
    cWsGen,
    cWsIdxVer,
    cWsIdxSig,
    cWsBin,
    cWsBinSig,
    cEvicts,
    cCacheEpoch,
    cScValid,
    cScWsID,
    cScGen,
    cScBuildSeq,
    cScVer,
    cScBin,
    cScTracked,
    cScTrackSig,
    cPhase,
    cCapWs,
    cCapWsID,
    cCapGen,
    cCapBuildSeq,
    cCapCacheEpoch,
    cCapPreSig,
    cRunVer,
    cRunBin,
    cServedVer,
    cServedBin,
    cOwedVer,
    cOwedBin,
    cNeedVer,
    cNeedBin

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

\* sig abstracts the signature visible to the particular reader. For indexed
\* text, a new nonzero ChangeTime with unchanged size and mtime is visible.
\* stealth here means no observable change even to that signature. Skipped
\* binaries and cold stat keys still use size/mtime. See SnapshotPool for CT01.
DiskWrite(f, stealth) ==
    /\ writes < MaxWrites
    /\ writes' = writes + 1
    /\ ver' = [ver EXCEPT ![f] = @ + 1]
    /\ sig' = IF stealth THEN sig ELSE [sig EXCEPT ![f] = writes + 1]
    /\ pending' = IF overflow THEN pending ELSE pending \cup {f}
    /\ owed' = IF (~stealth) \/ overflow
                 THEN [owed EXCEPT ![f] = ver[f] + 1]
                 ELSE owed

ExternalWrite(f) ==
    /\ \E stealth \in BOOLEAN : DiskWrite(f, stealth)
    /\ UNCHANGED <<overflow, overflows, idxVer, idxSig, dirty, gen, epoch,
                   aeFile, qPhase, qGen, qSet, snap, qRebuilt, served, need,
                   unresolved, qOvf>>
    /\ UNCHANGED <<dbVars, cacheVars>>

ApplyEditsWrite(f) ==
    /\ aeFile = NoFile
    /\ \E stealth \in BOOLEAN : DiskWrite(f, stealth)
    /\ aeFile' = f
    /\ UNCHANGED <<overflow, overflows, idxVer, idxSig, dirty, gen, epoch,
                   qPhase, qGen, qSet, snap, qRebuilt, served, need,
                   unresolved, qOvf>>
    /\ UNCHANGED <<dbVars, cacheVars>>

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
OwnCommit ==
    /\ dbPhase # "checked"
    /\ commits < MaxDbCommits
    /\ commits' = commits + 1
    /\ dbVer' = dbVer + 1
    /\ mirrorValid' = IF OwnWriteInvalidate THEN FALSE ELSE mirrorValid
    /\ UNCHANGED <<dataVersion, mirrorVer, mirrorDv, dbPhase, capDv, capVer,
                   dbServed, dbNeed>>
    /\ UNCHANGED <<fileVars, cacheVars>>

MirrorCheck ==
    /\ dbPhase \in {"idle", "done"}
    /\ capDv' = dataVersion
    /\ capVer' = dbVer
    /\ dbNeed' = dbVer
    /\ dbPhase' = "checked"
    /\ UNCHANGED <<dbVer, dataVersion, commits, mirrorVer, mirrorDv,
                   mirrorValid, dbServed>>
    /\ UNCHANGED <<fileVars, cacheVars>>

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

\* SnapshotPool checks the flight before this publication boundary.
\* WaitBrief returning nil leaves cWsPresent false for the cold query.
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

FileSpec  == Init /\ [][FileNext]_vars
DbSpec    == Init /\ [][DbNext]_vars
CacheSpec == Init /\ [][CacheNext]_vars

Symm == Permutations(Files)

-----------------------------------------------------------------------------

NoStaleReadAfterBarrier ==
    qPhase = "done" => \A f \in Files : served[f] >= need[f]

OverflowForcesRebuild ==
    (qPhase = "done" /\ qOvf) => qRebuilt

CrossProcessDataVersionCoherence ==
    dbPhase = "done" => dbServed >= dbNeed

SearchCacheCoherence ==
    cPhase = "done" =>
        \A f \in Files : cServedVer[f] >= cNeedVer[f]

=============================================================================
