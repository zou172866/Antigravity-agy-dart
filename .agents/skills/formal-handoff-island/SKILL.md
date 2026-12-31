---
name: formal-handoff-island
description: "Verify POST /api/handoff conversation isolation, prompt ownership and Windows Dynamic Island copy races with TLC and an isolated Go overlay against the real sidecar and controller."
---

# Handoff and Windows Dynamic Island

Covers: `internal/handoff/handoff.go`, `internal/store/checkpoints.go`, `internal/sidecar/service_stats.go`, `internal/sidecar/service.go`, `internal/sidecar/handoff_response.go`, `internal/islandwin/copy.go`, `internal/islandwin/themes_part2.go`

Sync commit: `fca1bb8`

Batch 4 rejects both `global` and `GLOBAL` with HTTP 400, even with a valid conversation or session ID. The earlier uppercase leak no longer reproduces. `Checkpoint("app")` now queries the app session, matching `RecentSources`. The test makes a conversation checkpoint newer than the app checkpoint. Neither `app` nor its `session` alias may expose a conversation path in the brief or compact command. `--break IsolateAppCheckpoint` reproduces the former cross-session lookup.

## Rerun from the repository root

Use Go 1.27.1 or later and Java 21 with TLC 2.19 (08 August 2024, revision 5a47802). Set `TLA2TOOLS_JAR` or `TLA2TOOLS` to the JAR path. An explicit `--jar` takes priority. Each line runs independently.

```powershell
go run .agents/skills/formal-handoff-island/check-handoff-island.go
go run .agents/skills/formal-handoff-island/run-tlc.go
go run .agents/skills/formal-handoff-island/run-tlc.go -coverage 1
go run .agents/skills/formal-handoff-island/run-tlc.go --current -coverage 1
go run .agents/skills/formal-handoff-island/run-tlc.go --mutants
go run .agents/skills/formal-handoff-island/run-tlc.go --break RejectGlobal
go run .agents/skills/formal-handoff-island/check-handoff-island.go --break-opseq
```

The controller check uses `go test -overlay` with the real standalone HTTP router, synthetic authentication, two conversation sessions and an independent app fixture and a recording clipboard callback. It never writes to the OS clipboard. Require exit 0 for the unmodified driver. The last command also removes the real sequence check in a temporary build and must report `NoStaleEpochOrOpSeqWrite` for all three buttons. Rerun the first command without the injection.

The reference and `--current` runs use the same guards and each explores 3,102 distinct states. Coverage requires a nonzero total successor count for every reported action, including actions that revisit states. Twelve mutants must each trigger the named safety or temporal failure. Use `--break` with any guard below for the trace. A caught mutant exits 0. Read counterexamples with `/statechart`.

## Code and consequences

| Property | Implementation and experiment | Harm |
|---|---|---|
| `NoGlobalScopeEscalation` | `service_stats.go` resolves scope before `service.go` builds the brief. `RejectGlobal` requires HTTP 400 for both spellings with either ID or both. | An invalid scope could fall through to conversation data. |
| `AppScopeIsAggregate` | `BindApp` maps app and the session alias to the app scope. `IsolateAppCheckpoint` enforces the same boundary on checkpoint data. The driver checks the app source, excludes both conversation markers and requires unconfirmed anchors and empty prompt text. | An attached ID could select a private conversation. |
| `UnconfirmedBriefIsIsolated` | `IsolateBrief` represents the empty query and session passed to `BuildBrief`. Compare markdown, summary, brief and compact command with the empty-session response. | Source labels or checkpoint paths may escape even if the clipboard rejects the prompt. |
| `NoUnconfirmedClipboardLeak` | `internal/islandwin/copy.go` methods `CopyActionController.Trigger` and `OnHTTPResponse`, plus `internal/islandwin/themes_part2.go` function `ResolvePromptFromHandoff`. `CheckConfirmation`, `CheckScope` and `CheckOwner` protect all three buttons. `CheckAnchors` protects server prompts. The Go driver checks that a missing `handoffPrompt` leaves the clipboard unchanged. | An unconfirmed or foreign conversation may be pasted into another session. |
| `NoStaleEpochOrOpSeqWrite` | `CopyActionController.isCurrent`, `OnContextChanged`, `OnHTTPResponse` and `OnDeadlineTimeout`. `CheckSequence` rejects superseded callbacks. `CheckEpoch` controls both cancellation and epoch validation on A → B → A. The driver compares the whole controller, UI effects and recorded writes. | An old response or timer can overwrite the clipboard or cancel a newer request. |
| `NoDeadlock`, `Completion` | `Trigger` arms a 12,000 ms deadline. A reply, context change, superseding click or deadline ends ownership. `ClearDeadline` must clear a timed-out request. Removing `ArmDeadline` must violate eventual completion. | A lost reply can leave the button busy indefinitely. |

## Reproduce and interpret

The driver seeds source labels and modified-file checkpoints in `conv-alpha`, `conv-beta` and `app`. It sets the newest checkpoint to `conv-alpha` explicitly to avoid timestamp ties and random map order. It sends authenticated requests with `conversationId`, `sessionId` and both. All six invalid-scope requests must fail without returning a marker. The `app` and ` SESSION ` controls use the app record even when the request supplies `conv-alpha`. The app scope does not promise to concatenate every session’s sources.

For a conversation request, explicitly setting `conversationConfirmed:false` must suppress data even if the response still names the conversation. Generic template text is allowed. Full mode omits the confirmation field. Agent mode must leave the anchors unconfirmed and the prompt empty. The driver separately changes `confirmedConversation`, scope, ID or anchor confirmation in a populated response so an empty body cannot mask a missing consumer guard. It checks one exact write on valid replies, coalescing, late replies and timers, and the generic offline compact fallback.

## Bounds and maintenance

The model explores two IDs, three buttons, at most two network requests, two target changes and one independent API request. Sequence positions represent unique operation IDs, ignoring gaps. Callbacks run serially. Repeated clicks and rejected callbacks stutter. It assumes a stable language, safe IDs, parsed scope and ID strings, explicit boolean confirmation and prompt anchors. Response metadata varies independently of the API caller. Clipboard effects denote conversation data only. Generic text, missing fields, malformed bodies, Win32 rendering, HTTP transport and wall-clock scheduling are outside TLC.

Weak fairness assumes an armed deadline eventually fires while its request remains active. The Go driver checks the configured bound and invokes callbacks directly. It does not measure timer delivery. The final idle self-loop permits finished bounded traces only. If a trace cannot be replayed in code, correct the abstraction. If it can, retain the property and report the defect. Recheck both commands and fault injections after changes to any mapped function before advancing the sync commit.
