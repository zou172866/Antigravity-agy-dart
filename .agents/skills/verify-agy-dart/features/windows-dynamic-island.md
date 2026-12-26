# Windows Dynamic Island Desktop E2E

On 64-bit Windows (`windows/amd64` and `windows/arm64`) with an interactive desktop, `agy-dart sidecar` spawns the native pure-Go Direct2D Dynamic Island (`agy-dart island`, window class `AgyDartDynamicIslandHostWnd`). `scripts/desktope2e` drives it end-to-end using `cua-driver` CLI (when active) plus Win32 neutral-backdrop capture, verifying zero console flashes, zero focus theft, live SSE updates, native `#32768` menu behavior (with literal ampersand escaping), clipboard guard integrity, single-instance mutex exit `11`, orphan exit `10`, and the 16-theme offline dump. On non-Windows hosts, it verifies the exit code `2` unsupported-platform contract and popout fallback status.

## Sub-features

- `island-spawn-guards`: Launches via real `POST /api/popout {"action":"open"}` without `AGY_DART_DISABLE_POPOUT_SPAWN=1`, asserts zero `ConsoleWindowClass` flash during launch + 1s, asserts `WS_EX_NOACTIVATE` and unchanged `GetForegroundWindow`, and checks `Win32_Process.CommandLine` contains no token or loopback URL/port.
- `island-cua-and-backdrop`: Discovers the window via `cua-driver list_windows` / `debug_window_info` (when `cua` driver is active) and Win32 `EnumWindows`, then captures compact pill, expanded card, updated telemetry card, and `#32768` context menu over a temporary solid slate-gray backdrop placed directly behind the island HWND (`BitBlt(SRCCOPY|CAPTUREBLT)`) so maintainer desktop windows/wallpaper never leak into PNGs.
- `island-expand-and-sse-diff`: Expands the island (`cua-driver double_click` or Win32 `WM_LBUTTONDBLCLK`), sends a second real `agy-dart hook pre-invocation` (`86400 -> 141200` tokens), and asserts `pngDiffRatio` detects > 0 changed pixels after live SSE refresh.
- `island-clipboard-guard`: Snapshots Windows clipboard sequence number + Unicode text, clicks `HitCopyPromptBtn` located dynamically from the neutral-backdrop expanded card bottom bounds, confirms clipboard changed to non-empty content, and restores the maintainer's original clipboard text immediately.
- `island-context-menu`: After a bounded `GetLastInputInfo` user-idle wait (unless `--no-foreground`), opens the native `#32768` right-click context menu asynchronously (confirming `escapeMenuAmpersands` in `buildPopupMenu` doubles `&` to `&&` so English `"Palette & Theme"` renders a literal `&` instead of a Win32 mnemonic underline), captures a screenshot, dismisses cleanly (`VK_ESCAPE` + `WM_CANCELMODE`), and restores the prior foreground HWND.
- `island-lifecycle-and-themes`: Launches a second instance with the same isolated `AGY_DART_ISLAND_MUTEX_SUFFIX` (expects exit `11`), kills the isolated sidecar PID and waits on the island process handle (expects exit `10`, 0-byte crash log), and runs `AGY_DART_ISLAND_DEMO=1` offline dump expecting 32/32 non-blank, non-blurry PNGs (8 palettes × 2 themes × pill/expanded).
- `island-non-windows-contract`: On Linux/macOS, asserts `agy-dart island` exits `2`, verifies `POST /api/popout {"action":"status"}` when a display is present, and reports native/TCC-gated OS capture steps as `verified-unreachable`.
- `island-focus-expand`. Focus temporarily switches pill-only to dynamic. Collapse restores pill-only unless the user selected another mode (`internal/islandwin/state.go:25–51`).
- `island-quota-snapshot`. The streaming JSON parser applies quota when present. Missing quota preserves state. Unavailable quota clears buckets, disabled or missing values use −1, and valid percentages round then clamp to 0–100 (`internal/islandwin/snapshot_json.go:315–320,1305–1306,1388–1414`, `state.go:417–443`).
- `island-quota-reset`. Outside demo mode, a visible idle quota row with `manualOnly:false` with a positive fetch time before a crossed five-hour or weekly reset can trigger a refresh once per 180,000 ms (`internal/islandwin/state.go:455–468`, `host_windows.go:1225–1239,1322–1323`).

## How to get to it (user POV)

- Start `agy-dart sidecar` in Standalone mode and trigger Popout (`POST /api/popout {"action":"open"}` or dashboard popout button).
- Run `go run ./.agents/skills/verify-agy-dart/scripts/desktope2e --evidence-dir <absolute-evidence-dir>` to exercise the full Windows Dynamic Island lifecycle (or non-Windows contract check) automatically.

## Driving it with `cua-driver` and Go `desktope2e`

Preconditions:

- Windows: `windows/amd64` or `windows/arm64`, Session > 0 with accessible interactive input desktop, isolated `AGY_DART_ISLAND_MUTEX_SUFFIX`, and isolated `AGY_DART_ISLAND_LOG_PATH`.
- `cua-driver` (optional in `--desktop-driver auto` mode): `cua-driver status` checked before starting; daemon started detached with `cua-driver serve --no-overlay` only when stopped and stopped on cleanup only if started by the run.
- `--no-foreground` skips `#32768` menu tracking (`skipped-by-flag`); `--no-clipboard` skips clipboard write (`skipped-by-flag`).

- **Seed & spawn.** Call `POST /api/popout {"action":"setHostOnly","enabled":false}`, run `agy-dart hook pre-invocation` (`contextTokens: 86400`), wait for `/api/island-stream` SSE frame containing `desktop-e2e-conv`, then call `POST /api/popout {"action":"open"}`. Observable result: new `AgyDartDynamicIslandHostWnd` appears with `WS_EX_NOACTIVATE`, 0 console flashes, unchanged foreground window, and clean argv.
- **Capture & expand.** Capture `<prefix>--island-pill.png` over neutral slate backdrop (`RGB(48,52,60)`), double-click via `cua-driver double_click` (`delivery_mode: "background"`) or `WM_LBUTTONDBLCLK`, and capture `<prefix>--island-expanded-1.png`. Observable result: non-blank, non-blurry PNGs and expanded diff > 0.
- **Telemetry update & diff.** Run second `agy-dart hook pre-invocation` (`contextTokens: 141200`), wait for `141200` on SSE and the repaint, capture `<prefix>--island-expanded-2.png`. Observable result: `pixelDiff > 0` between expanded-1 and expanded-2.
- **Clipboard & `#32768` menu.** Click `HitCopyPromptBtn`, verify clipboard changed and restore original contents (`clipboard_guard.restored: true`). Wait for input idle, right-click asynchronously via `cua-driver right_click` or `PostMessageW(WM_RBUTTONUP)`, capture `<prefix>--island-context-menu.png`, dismiss cleanly, and restore previous foreground HWND.
- **Mutex, orphan & 16-theme dump.** Spawn duplicate `agy-dart island` with same `AGY_DART_ISLAND_MUTEX_SUFFIX` (`exit 11`), stop sidecar PID (`orphan_exit_code: 10`), verify crash log is 0 bytes, and run `AGY_DART_ISLAND_DEMO=1` dump (`32/32` valid PNGs).
- **State and parser tests.** Run `go test -count=1 ./internal/islandwin -run 'Test(FocusExpand|ApplySnapshot)'`. Check pill-only restoration, direct parser parity, clamped values and unchanged state on malformed input. The desktop double-click and SSE pixel diff exercise different paths.
- **Reset trace.** With an isolated runner and a visible bucket, set `fetchedAt < resetAtMs <= now`. Check that `reason:"reset_crossed"` is handled as automatic. Repeat with `manualOnly:true` and require no additional usage calls.

## Gotchas

- Maintainers without `cua-driver` installed are recommended to install `cua-driver` (`https://github.com/trycua/cua`, cross-platform, on-demand only without autostart) for full Tier 1 OS window inspection/control; when missing (and not forced to `builtin`), `desktope2e` automatically falls back to the built-in pure-Go Win32/OS driver and records an install recommendation in `report.recommendations` plus a concise stderr note.
- Always pass `PostMessageW(WM_RBUTTONUP)` (never `SendMessageW`) when opening `#32768` popup menus because `TrackPopupMenuEx` runs a modal message loop on the island UI thread.
- Open a process handle (`OpenProcess(PROCESS_QUERY_LIMITED_INFORMATION|SYNCHRONIZE)`) to the island PID **before** terminating the sidecar so Windows preserves the exact exit code (`10`) for `GetExitCodeProcess`.
- Never test against the default mutex name (`Local\AgyDartCompanionIsland`); always pass a unique `AGY_DART_ISLAND_MUTEX_SUFFIX` so a live user island is never blocked or touched.
- On macOS/Linux hosts, native Direct2D island GUI steps are unreachable (`agy-dart island` exits `2`) and macOS TCC Accessibility/Screen Recording grants must be reported as `verified-unreachable`.
- **D1 and D3 fixed in `e714d72`.** Streaming and direct updates retain `manualOnly`. The island suppresses automatic reset while latched. The sidecar independently treats `reset_crossed` as automatic. `Fetch` clears the flight before returning `refreshing:false`.
