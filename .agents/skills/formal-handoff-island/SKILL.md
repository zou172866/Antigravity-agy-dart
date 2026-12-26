---
name: formal-handoff-island
description: "Verify POST /api/handoff conversation isolation, prompt ownership and Windows Dynamic Island copy races with TLC and an isolated Go overlay against the real sidecar and controller."
---

# Handoff and Windows Dynamic Island

Covers: `internal/sidecar/service.go`, `internal/islandwin/copy.go`, `internal/islandwin/themes_part2.go`

Sync commit: `a4a7180`

**Open defect at this commit.** The required case-insensitive global policy passes in the reference model. The real handler fails three uppercase cases. Keep the Go check red until the product is fixed. A green TLC run alone cannot clear this finding.

## Rerun from the repository root

Use Go 1.26 or later and Java 21 with TLC 2.19 (08 August 2024, revision 5a47802). Set `TLA2TOOLS_JAR` or `TLA2TOOLS` to the JAR path. An explicit `--jar` takes priority. Each line runs independently.

```powershell
go run .agents/skills/formal-handoff-island/check-handoff-island.go
go run .agents/skills/formal-handoff-island/run-tlc.go
go run .agents/skills/formal-handoff-island/run-tlc.go -coverage 1
go run .agents/skills/formal-handoff-island/run-tlc.go --mutants
go run .agents/skills/formal-handoff-island/run-tlc.go --break FoldGlobal
go run .agents/skills/formal-handoff-island/check-handoff-island.go --break-opseq
```

The controller check uses `go test -overlay` with the real standalone HTTP router, synthetic authentication, two isolated SQLite sessions and a recording clipboard callback. It never writes to the OS clipboard. On a fixed build the first command must exit 0. At the sync commit, only `GLOBAL-conversationId`, `GLOBAL-sessionId` and `GLOBAL-both` fail. The last command also removes the real sequence check in a temporary build and must report `NoStaleEpochOrOpSeqWrite` for all three buttons. Rerun the first command without the injection.

TLC explores 1,410 distinct states. Coverage requires a nonzero total successor count for every reported action, including actions that revisit states. Nine mutants must each trigger the named safety or temporal failure. Use `--break` with any guard below for the trace. A caught mutant exits 0. Read counterexamples with `/statechart`.

## Code and consequences

| Property | Implementation and experiment | Harm |
|---|---|---|
| `NoGlobalScopeEscalation` | `internal/sidecar/service.go` functions `resolveSessionScope`, `handleHandoff`, `buildHandoffPromptAnchors`. With either ID or both supplied, `global` and `GLOBAL` must stay global and expose no marker. `FoldGlobal` controls case folding. | A global read can disclose a conversation's source labels and handoff data. |
| `NoUnconfirmedClipboardLeak` | `internal/islandwin/copy.go` methods `CopyActionController.Trigger` and `OnHTTPResponse`, plus `internal/islandwin/themes_part2.go` function `ResolvePromptFromHandoff`. `CheckConfirmation`, `CheckScope` and `CheckOwner` protect all three buttons. `CheckAnchors` protects both server and legacy prompts. | An unconfirmed or foreign conversation may be pasted into another session. |
| `NoStaleEpochOrOpSeqWrite` | `CopyActionController.isCurrent`, `OnContextChanged`, `OnHTTPResponse` and `OnDeadlineTimeout`. `CheckSequence` rejects superseded callbacks. `CheckEpoch` controls both cancellation and epoch validation on A → B → A. The driver compares the whole controller, UI effects and recorded writes. | An old response or timer can overwrite the clipboard or cancel a newer request. |
| `NoDeadlock`, `Completion` | `Trigger` arms a 12,000 ms deadline. A reply, context change, superseding click or deadline ends ownership. `ClearDeadline` must clear a timed-out request. Removing `ArmDeadline` must violate eventual completion. | A lost reply can leave the button busy indefinitely. |

## Reproduce and interpret

Seed `conv-alpha` with a unique source label. Send authenticated `POST /api/handoff` with `{"scope":"GLOBAL","conversationId":"conv-alpha","mode":"agent","conversationConfirmed":true,"includeHandoffPrompt":true}`. The driver performs these steps automatically. At this commit `service.go:294–317` trims the scope, matches only lowercase global and falls through to the ID. Lines 650–670 select conversation data. The returned scope is `conversation`, confirmation is true and the source marker is present. The lower-case control returns global without that marker. The handler exposure is observable before any clipboard operation.

For a conversation request, explicitly setting `conversationConfirmed:false` must suppress data even if the response still names the conversation. The driver separately changes `confirmedConversation`, scope, ID or anchor confirmation in a populated response so an empty body cannot mask a missing consumer guard. It checks one exact write on valid replies, coalescing, late replies and timers, and the generic offline compact fallback.

## Bounds and maintenance

The model explores two IDs, three buttons, at most two network requests, two target changes and one independent API request. Sequence positions represent unique operation IDs, ignoring gaps. Callbacks run serially. Repeated clicks and rejected callbacks stutter. It assumes a stable language, safe IDs, parsed scope and ID strings, explicit boolean confirmation and prompt anchors. Response metadata varies independently of the API caller. Clipboard effects denote conversation data only. Generic text, missing fields, malformed bodies, Win32 rendering, HTTP transport and wall-clock scheduling are outside TLC.

Weak fairness assumes an armed deadline eventually fires while its request remains active. The Go driver checks the configured bound and invokes callbacks directly. It does not measure timer delivery. The final idle self-loop permits finished bounded traces only. If a trace cannot be replayed in code, correct the abstraction. If it can, retain the property and report the defect. Recheck both commands and fault injections after changes to any mapped function before advancing the sync commit.
