# Windows Dynamic Island (`agy-dart island`)

On Windows amd64 and arm64 the sidecar starts the same pure-Go executable as a companion. The layered Win32 window uses software Direct2D and DirectWrite. Users can copy a handoff prompt, live brief or compact command for the selected conversation.

## Sub-features

- `island-launch` — The popout manager launches its own executable with the single argument `island`. The API base, token and parent PID travel in the environment. A successful launch reports `native-island-win`.
- `island-host` — The native host rejects non-loopback API bases, guards against duplicate instances, watches its parent and supports an isolated demo with automatic exit.
- `island-copy` — Prompt and compact request agent mode. Brief requests full mode. Repeated clicks coalesce. Superseded replies, timer callbacks and earlier target epochs cannot change clipboard or UI state.
- `island-handoff` — Only confirmed conversation responses matching the active target may supply conversation data. Prompt also requires confirmed anchors. Both spellings of global scope must prevent access to conversation sources.

## How to get to it (user POV)

- Open the dashboard popout on supported Windows systems. The sidecar prefers the native island unless the browser is explicitly requested. Select a conversation and click Prompt, Live Brief or Compact.
- Direct entry is `agy-dart island`. For verification use the isolated demo and smoke timer in the E2E harness below. The native process expects an HTTP loopback API base, a token and a parent PID for live operation.

## Driving it with Go tests and the handoff overlay

Preconditions: Run from the repository root with Go 1.26+, `CGO_ENABLED=0`, and Windows amd64 or arm64 for native tests. Use temporary homes, a unique instance name and a disposable database. The test harnesses provide these where needed.

- **Native smoke.** Run `go test -count=1 -run '^TestE2EIsland$' ./cmd/agy-dart`. The binary rejects an external API base with exit 2 without echoing credentials, exits cleanly after the timed demo, and rejects a second instance with exit 11. Check the subtests ran on a supported platform.
- **Launch and rendering.** Run `go test -count=1 ./internal/sidecar ./internal/islandwin`. Check `TestPopoutOpenLaunchesOwnIslandSubcommand` and `TestWindowsIslandCommandHidesConsole`. The child receives only `island` on argv, no token, and the launcher leaves its temporary home empty.
- **HTTP and clipboard.** Run `go run .agents/skills/formal-handoff-island/check-handoff-island.go`. The driver sends authenticated `POST /api/handoff` with `{"scope":"conversation","conversationId":"conv-alpha","conversationConfirmed":true,"mode":"agent","includeHandoffPrompt":true}`. Check the seeded source label, matching ID, `confirmedConversation:true`, `anchors.confirmed:true` and one recorded copy. With `conversationConfirmed:false` expect empty markdown, no prompt or compact payload, unconfirmed anchors and zero private writes. Repeat with `global` and `GLOBAL` plus either ID or both. At `a4a7180` the uppercase cases **fail** and disclose the marker. See [formal-handoff-island](../../formal-handoff-island/SKILL.md).
- **Deadlines.** The same driver delivers replies and timeouts after another click and after A → B → A. The old operation must have no effect. At 12,000 ms the active operation clears. Only compact may write the generic fallback.

## Gotchas

- `cmd/agy-dart/main.go` dispatches into `internal/islandwin/`. `internal/sidecar/popout.go` selects and launches the companion. `internal/sidecar/popout_windows.go` sets `CREATE_NO_WINDOW` for the console. The graphical island remains visible.
- Batch 2 removed `popout-island-win.ps1`. Batch 3 removed `native/island-win/` and `internal/update/island.go`. No separate executable download, PowerShell launcher or C++ build is needed.
- The web capsule at `/?popout=1&frameless=1` and the macOS JXA companion are separate paths. Chrome screenshots cover the web surface only. The overlay records writes in memory and never changes the system clipboard.
