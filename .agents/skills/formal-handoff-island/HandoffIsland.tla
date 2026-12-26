--------------------------- MODULE HandoffIsland ---------------------------
EXTENDS Naturals, Sequences

CONSTANTS CheckConfirmation, CheckScope, CheckOwner, CheckAnchors,
          CheckSequence, CheckEpoch, RejectGlobal, BindApp, IsolateAppCheckpoint, IsolateBrief, ClearDeadline, ArmDeadline

VARIABLES target, epoch, sent, active, expired, unsafeCopy, staleEffect, api
vars == <<target, epoch, sent, active, expired, unsafeCopy, staleEffect, api>>
Buttons == {"prompt", "brief", "compact"}
IDs == {"A","B"}
Idle == active = 0

Init ==
    /\ target = "A" /\ epoch = 1 /\ sent = <<>> /\ active = 0
    /\ expired = FALSE /\ unsafeCopy = FALSE /\ staleEffect = FALSE /\ api = [scope |-> "", resolved |-> "", confirmed |-> FALSE, exposed |-> FALSE, status |-> 0]

\* Independent API callers. A safe identifier is present in either field.
Handoff(scope, confirmed) ==
    LET rejected == RejectGlobal /\ scope \in {"global","GLOBAL"}
        resolved == IF rejected THEN "" ELSE
                    IF BindApp /\ scope \in {"app","session"} THEN "app" ELSE "conversation"
        \* The newest checkpoint may belong to a conversation even when the
        \* requested session and the indexed source both resolve to "app".
        exposed == (resolved = "conversation" /\ (confirmed \/ ~IsolateBrief))
                   \/ (resolved = "app" /\ ~IsolateAppCheckpoint)
    IN  /\ api.scope = ""
        /\ api' = [scope |-> scope, resolved |-> resolved, confirmed |-> confirmed,
                    exposed |-> exposed, status |-> IF rejected THEN 400 ELSE 200]
        /\ UNCHANGED <<target,epoch,sent,active,expired,unsafeCopy,staleEffect>>

\* Trigger coalesces the same button in an unchanged context (stutter).
Trigger(btn) ==
    /\ Len(sent) < 2
    /\ IF Idle THEN TRUE ELSE sent[active].btn # btn
    /\ active' = Len(sent)+1
    /\ sent' = Append(sent,[btn |-> btn, cid |-> target, at |-> epoch])
    /\ UNCHANGED <<target,epoch,expired,unsafeCopy,staleEffect,api>>

OnContextChanged ==
    /\ epoch < 3
    /\ target' = IF target = "A" THEN "B" ELSE "A"
    /\ epoch' = epoch+1
    /\ active' = IF CheckEpoch THEN 0 ELSE active
    /\ UNCHANGED <<sent,expired,unsafeCopy,staleEffect,api>>

\* Each callback is atomic on the UI thread. History retains late callbacks.
\* Compare the effect (including clearing state) with the pre-callback owner.
Current(n) == active = n /\ sent[n].at = epoch /\ sent[n].cid = target
Accept(n) ==
    /\ ~Idle
    /\ (CheckSequence => n = active)
    /\ (CheckEpoch => sent[n].at = epoch)
    /\ sent[n].cid = target

OnHTTPResponse(n, scope, cid, confirmed, anchors) ==
    LET prompt == sent[active].btn = "prompt"
        clip == (CheckConfirmation => confirmed)
                /\ (CheckOwner => cid = target)
                /\ (CheckScope => scope = "conversation")
                /\ (CheckAnchors /\ prompt => anchors)
    IN  /\ Accept(n)
        /\ active' = 0
        /\ staleEffect' = ~Current(n)
        /\ unsafeCopy' = (clip /\ (~confirmed \/ cid # target \/
                          scope # "conversation" \/ (prompt /\ ~anchors)))
        /\ UNCHANGED <<target,epoch,sent,expired,api>>

\* A timeout can only produce a generic compact command, never a server body.
OnDeadlineTimeout(n) ==
    /\ Accept(n)
    /\ active' = IF ClearDeadline THEN 0 ELSE active
    /\ expired' = TRUE
    /\ staleEffect' = ~Current(n)
    /\ UNCHANGED <<target,epoch,sent,unsafeCopy,api>>

\* Re-arm the abstract clock after a finished timeout.
Rearm ==
    /\ expired /\ Idle
    /\ expired' = FALSE
    /\ UNCHANGED <<target,epoch,sent,active,unsafeCopy,staleEffect,api>>

Deadline == ArmDeadline /\ \E n \in 1..Len(sent): OnDeadlineTimeout(n)
Next ==
    \/ \E s \in {"global","GLOBAL","app","session","conversation"}, c \in BOOLEAN: Handoff(s,c)
    \/ ~expired /\ (\E btn \in Buttons: Trigger(btn))
    \/ OnContextChanged
    \/ \E n \in 1..Len(sent), s \in {"conversation","global","app"}, id \in IDs,
          c \in BOOLEAN, a \in BOOLEAN: OnHTTPResponse(n,s,id,c,a)
    \/ Deadline
    \/ Rearm
    \* Only a finished bounded trace may idle explicitly.
    \/ Idle /\ Len(sent) = 2 /\ epoch = 3 /\ api.scope # "" /\ UNCHANGED vars

Spec == Init /\ [][Next]_vars /\ WF_vars(Deadline)
NoUnconfirmedClipboardLeak == ~unsafeCopy
NoStaleEpochOrOpSeqWrite == ~staleEffect
NoGlobalScopeEscalation ==
    api.scope \in {"global","GLOBAL"} => (api.status = 400 /\ api.resolved = "" /\ ~api.exposed)
AppScopeIsAggregate ==
    api.scope \in {"app","session"} => (api.status = 200 /\ api.resolved = "app" /\ ~api.exposed)
UnconfirmedBriefIsIsolated ==
    api.scope = "conversation" => (api.status = 200 /\ api.resolved = "conversation" /\ api.exposed = api.confirmed)
NoDeadlock == expired => Idle
Completion == \A n \in 1..2: (active = n) ~> (active # n)
=============================================================================
