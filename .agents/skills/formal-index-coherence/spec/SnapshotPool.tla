--------------------------- MODULE SnapshotPool ---------------------------
EXTENDS Naturals
CONSTANTS ValidateSnapshot, SweepSnapshot, DrainInvalidates, RejectClosed

VARIABLES phase, disk, saved, damaged, loadedBad, indexed, owed, dirty, closed
vars == <<phase,disk,saved,damaged,loadedBad,indexed,owed,dirty,closed>>

Init ==
    /\ phase = "saving" /\ disk = 0 /\ saved = 0
    /\ damaged = FALSE /\ loadedBad = FALSE
    /\ indexed = 0 /\ owed = 0 /\ dirty = FALSE /\ closed = FALSE

\* First Pool.Close waits for a successful asynchronous SaveSnapshot.
\* Atomic replacement exposes one complete generation to the next pool.
SaveSnapshot ==
    /\ phase = "saving"
    /\ saved' = disk /\ phase' = "persisted"
    /\ UNCHANGED <<disk,damaged,loadedBad,indexed,owed,dirty,closed>>

OfflineChange ==
    /\ phase = "persisted" /\ disk < 2
    /\ disk' = disk + 1
    /\ UNCHANGED <<phase,saved,damaged,loadedBad,indexed,owed,dirty,closed>>

Corrupt ==
    /\ phase = "persisted" /\ ~damaged
    /\ damaged' = TRUE
    /\ UNCHANGED <<phase,disk,saved,loadedBad,indexed,owed,dirty,closed>>

\* Snapshot-gated WaitBrief starts or joins this flight. A caller timing out
\* takes the cold path in CacheSpec and leaves the flight running.
LoadSnapshot ==
    /\ phase = "persisted"
    /\ LET rebuild == damaged /\ ValidateSnapshot
       IN  /\ phase' = IF rebuild THEN "ready" ELSE "loaded"
           /\ indexed' = IF rebuild THEN disk ELSE saved
           /\ loadedBad' = damaged /\ ~rebuild
    /\ owed' = disk
    /\ UNCHANGED <<disk,saved,damaged,dirty,closed>>

SyncFullWalk ==
    /\ phase = "loaded"
    /\ indexed' = IF SweepSnapshot THEN disk ELSE indexed
    /\ phase' = "ready"
    /\ UNCHANGED <<disk,saved,damaged,loadedBad,owed,dirty,closed>>

\* Pool.Invalidate queues a path or full rebuild under p.mu. A later
\* invalidation may arrive after a previous drain and before publication.
Invalidate ==
    /\ phase \in {"loaded","ready"} /\ ~closed /\ disk < 3
    /\ disk' = disk + 1 /\ owed' = disk + 1 /\ dirty' = TRUE
    /\ UNCHANGED <<phase,saved,damaged,loadedBad,indexed,closed>>

Drain ==
    /\ phase = "ready" /\ ~closed /\ dirty /\ DrainInvalidates
    /\ indexed' = disk /\ dirty' = FALSE
    /\ UNCHANGED <<phase,disk,saved,damaged,loadedBad,owed,closed>>

Close ==
    /\ phase \in {"loaded","ready","published"} /\ ~closed
    /\ closed' = TRUE
    /\ phase' = IF phase = "published" THEN "discarded" ELSE phase
    /\ UNCHANGED <<disk,saved,damaged,loadedBad,indexed,owed,dirty>>

Publish ==
    /\ phase = "ready"
    /\ (closed \/ ~dirty \/ ~DrainInvalidates)
    /\ phase' = IF closed /\ RejectClosed THEN "discarded" ELSE "published"
    /\ UNCHANGED <<disk,saved,damaged,loadedBad,indexed,owed,dirty,closed>>

Next == SaveSnapshot \/ OfflineChange \/ Corrupt \/ LoadSnapshot \/ SyncFullWalk
        \/ Invalidate \/ Drain \/ Close \/ Publish
Spec == Init /\ [][Next]_vars

SnapshotCoherence == phase = "published" => (~loadedBad /\ indexed >= owed)
NoPublishAfterClose == closed => phase # "published"
=============================================================================
