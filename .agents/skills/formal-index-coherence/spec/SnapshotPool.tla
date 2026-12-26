--------------------------- MODULE SnapshotPool ---------------------------
EXTENDS Naturals
CONSTANTS RequireCT01, CompareChangeTime, RejectTrailing, RefreshMatcher,
          ValidateSnapshot, SweepSnapshot, DrainInvalidates, RejectClosed,
          FullDominates, KeepBuilding, KeepMetadata, CheckParent,
          InvalidateMigration, PreserveNull, ParseOffset

\* One root, non-watching pool. Close marks closed before waiting for registered saves.
VARIABLES f, db
vars == <<f,db>>
Payload == [ids |-> {1,2}, binary |-> {3}, fold |-> {2}, postings |-> {1}]
Init ==
    /\ f = [phase |-> "saving", disk |-> 0, saved |-> 0, damaged |-> FALSE,
            loadedBad |-> FALSE, indexed |-> 0, owed |-> 0, closed |-> FALSE,
            pendingFull |-> FALSE, paths |-> FALSE, waiter |-> "none",
            legacy |-> FALSE, trailing |-> FALSE, change |-> "stat", decoded |-> Payload, building |-> FALSE, built |-> 0,
            badDirs |-> {}, verifiedDirs |-> {}, served |-> {}, binary |-> {}]
    /\ db = [column |-> FALSE, legacy |-> "NULL", events |-> {"oldUTC","oldOffset","freshOffset"},
             version |-> 0, mirror |-> 0, valid |-> TRUE]

SaveSnapshot ==
    /\ f.phase = "saving"
    /\ \E old \in BOOLEAN: f' = [f EXCEPT !.saved = f.disk, !.legacy = old, !.phase = "persisted"]
OfflineChange ==
    /\ f.phase = "persisted" /\ f.disk < 2
    /\ \E kind \in {"stat","ctime","ignore"}:
          f' = [f EXCEPT !.disk = @+1, !.change = kind]
Corrupt ==
    /\ f.phase = "persisted" /\ ~f.damaged
    /\ ~f.trailing
    /\ \E trailing \in BOOLEAN:
          f' = [f EXCEPT !.damaged = ~trailing, !.trailing = trailing]

\* WaitBrief miss starts a flight even for zero wait. A joiner shares it.
WaitBrief ==
    /\ f.phase = "persisted"
    /\ f' = [f EXCEPT !.phase = "flight", !.waiter = "waiting", !.owed = f.disk]
Timeout ==
    /\ f.phase \in {"flight","loaded","ready"} /\ f.waiter = "waiting"
    /\ f' = [f EXCEPT !.waiter = "timeout", !.phase = IF KeepBuilding THEN @ ELSE "cancelled"]
\* LoadSnapshot can decode older files, but the Pool cannot trust their stats.
Rebuild == (f.damaged /\ ValidateSnapshot) \/ (f.trailing /\ RejectTrailing)
           \/ (f.legacy /\ RequireCT01) \/ (f.change = "ignore" /\ RefreshMatcher)
BuildError ==
    /\ f.phase = "flight" /\ Rebuild
    /\ f' = [f EXCEPT !.phase = "failed", !.waiter = IF @ = "waiting" THEN "nil" ELSE @]
LoadSnapshot ==
    /\ f.phase = "flight"
    /\ LET rebuild == Rebuild
       IN f' = [f EXCEPT !.phase = IF rebuild THEN "ready" ELSE "loaded",
                 !.indexed = IF rebuild THEN f.disk ELSE f.saved,
                 !.loadedBad = (f.damaged \/ f.trailing) /\ ~rebuild,
                 !.damaged = FALSE, !.trailing = FALSE,
                 !.decoded = IF rebuild \/ KeepMetadata THEN Payload ELSE
                    [Payload EXCEPT !.binary = {}, !.fold = {}]]
SyncFullWalk ==
    /\ f.phase = "loaded"
    /\ LET visible == f.change = "stat" \/ (f.change = "ctime" /\ ~f.legacy /\ CompareChangeTime)
       IN f' = [f EXCEPT !.indexed = IF SweepSnapshot /\ visible THEN f.disk ELSE @,
                !.phase = "ready"]

\* A later external rule change (including .git/info/exclude) forces
\* Invalidate(nil) on the next warm Sync even without a watcher event.
RuleChange ==
    /\ f.phase = "published" /\ f.disk < 3
    /\ f' = [f EXCEPT !.phase = "dirtyRules", !.disk = @+1]
WarmSync ==
    /\ f.phase = "dirtyRules"
    /\ f' = [f EXCEPT !.phase = "published", !.owed = f.disk,
             !.indexed = IF RefreshMatcher THEN f.disk ELSE @]

Invalidate ==
    /\ f.phase \in {"flight","loaded","ready"} /\ ~f.closed /\ f.disk < 3
    /\ \E full \in BOOLEAN:
          f' = [f EXCEPT !.disk = @+1, !.owed = f.disk+1,
                !.pendingFull = full \/ @, !.paths = ~full /\ (~f.pendingFull \/ ~FullDominates)]
\* Clear the queue under p.mu before rebuilding. New invalidations can queue
\* while rebuildMu serializes construction and ws.mu protects the final swap.
DrainFull ==
    /\ f.phase = "ready" /\ ~f.closed /\ f.pendingFull /\ ~f.building /\ DrainInvalidates
    /\ f' = [f EXCEPT !.pendingFull = FALSE, !.building = TRUE, !.built = f.disk]
Swap ==
    /\ f.building
    /\ f' = [f EXCEPT !.indexed = f.built, !.building = FALSE,
             !.badDirs = {}, !.verifiedDirs = {}, !.served = {}, !.binary = {}]
DrainPaths ==
    /\ f.phase = "ready" /\ ~f.closed /\ f.paths /\ ~f.building /\ DrainInvalidates
    /\ \E outcome \in {"ignored","missing","nonregular","oversize","badParent","binary","text"}:
        LET bad == outcome = "badParent"
            good == outcome \in {"binary","text"}
        IN f' = [f EXCEPT !.paths = FALSE, !.indexed = f.disk,
                 !.badDirs = IF bad THEN {"dir"} ELSE {},
                 !.verifiedDirs = IF good THEN {"dir"} ELSE {},
                 !.served = IF outcome = "text" \/ (bad /\ ~CheckParent) THEN {"dir"} ELSE {},
                 !.binary = IF outcome = "binary" THEN {"dir"} ELSE {}]
Close ==
    /\ f.phase \in {"flight","loaded","ready","published"} /\ ~f.closed
    /\ f' = [f EXCEPT !.closed = TRUE, !.phase = IF @ = "published" THEN "discarded" ELSE @]
Publish ==
    /\ f.phase = "ready" /\ ~f.building
    /\ (f.closed \/ (~f.paths /\ ~f.pendingFull) \/ ~DrainInvalidates)
    /\ f' = [f EXCEPT !.phase = IF f.closed /\ RejectClosed THEN "discarded" ELSE "published",
             !.waiter = IF @ # "waiting" THEN @ ELSE IF f.closed THEN "nil" ELSE "workspace"]

\* Own connection writes must invalidate a hypothetical row mirror.
MigrateEvents ==
    /\ ~db.column
    /\ db' = [db EXCEPT !.column = TRUE, !.legacy = IF PreserveNull THEN @ ELSE "0",
              !.version = @+1, !.valid = @ /\ ~InvalidateMigration]
PurgeUTC ==
    /\ "oldUTC" \in db.events
    /\ db' = [db EXCEPT !.events = @ \ {"oldUTC"}, !.version = @+1, !.valid = FALSE]
PurgeParsed ==
    /\ "oldOffset" \in db.events
    /\ db' = [db EXCEPT !.events = @ \ (IF ParseOffset THEN {"oldOffset"} ELSE {"oldOffset","freshOffset"}),
              !.version = @+1, !.valid = FALSE]
ReadMirror ==
    /\ ~db.valid
    /\ db' = [db EXCEPT !.valid = TRUE, !.mirror = db.version]
Next ==
    \/ SaveSnapshot /\ UNCHANGED db
    \/ OfflineChange /\ UNCHANGED db
    \/ Corrupt /\ UNCHANGED db
    \/ WaitBrief /\ UNCHANGED db
    \/ Timeout /\ UNCHANGED db
    \/ BuildError /\ UNCHANGED db
    \/ LoadSnapshot /\ UNCHANGED db
    \/ SyncFullWalk /\ UNCHANGED db
    \/ RuleChange /\ UNCHANGED db
    \/ WarmSync /\ UNCHANGED db
    \/ Invalidate /\ UNCHANGED db
    \/ DrainFull /\ UNCHANGED db
    \/ Swap /\ UNCHANGED db
    \/ DrainPaths /\ UNCHANGED db
    \/ Close /\ UNCHANGED db
    \/ Publish /\ UNCHANGED db
    \/ f.phase = "saving" /\ MigrateEvents /\ UNCHANGED f
    \/ f.phase = "saving" /\ PurgeUTC /\ UNCHANGED f
    \/ f.phase = "saving" /\ PurgeParsed /\ UNCHANGED f
    \/ f.phase = "saving" /\ ReadMirror /\ UNCHANGED f
Spec == Init /\ [][Next]_vars

PublishedFlightIsDrained == f.phase = "published" => ~(f.pendingFull \/ f.paths \/ f.building)
SnapshotCoherence == f.phase = "published" => (~f.loadedBad /\ f.indexed >= f.owed)
NoPublishAfterClose == f.closed => f.phase # "published"
FullRebuildDominatesPaths == f.pendingFull => ~f.paths
TimedOutWaiterDoesNotCancelBuild == f.waiter = "timeout" => f.phase # "cancelled"
DecodedSnapshotEquivalent == f.phase = "loaded" => f.decoded = Payload
InvalidParentNeverServed == f.badDirs \cap (f.served \cup f.binary) = {}
MaintenanceMirrorFresh == db.valid => db.mirror = db.version
NoLegacySavingsFabrication == db.column => db.legacy = "NULL"
NoFreshEventPurged == "freshOffset" \in db.events
=============================================================================
