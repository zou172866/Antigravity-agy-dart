# Desktop Control & Visual Proof Playbook

Companion operational handbook for `.agents/skills/verify-agy-dart/`. It is fully self-contained so any maintainer or coding agent working from a standalone clone of `agy-dart` can operate desktop apps, drive browsers interactively, and capture defensible visual proof without external tooling.

## 1. When to Load

- **Skip this file for routine fixed regressions.** Running the existing drivers (`scripts/drive-verify.go`, `scripts/drive-ui.go`, `scripts/desktope2e`) only requires [SKILL.md](./SKILL.md) and the matching feature file in [features/index.md](./features/index.md).
- **Load this file when:**
  - Debugging a browser dashboard or native desktop window interactively (ad-hoc `playwright-cli` or `cua-driver` work).
  - Capturing manual visual proof for a UI change, theme update, layout tweak, or bug fix.
  - Extending or repairing `scripts/desktope2e/`, `scripts/drive-ui.go`, or `scripts/drive-verify.go`.

## 2. Visual Proof & Screenshot Discipline

### Mandatory visual inspection triggers

Capture and visually inspect screenshots whenever any of the following applies:

1. A change touches styles, layout, component visuals, themes/palettes, icons, animations, overlays, or responsive breakpoints.
2. Before delivering any user-facing UI change or bug fix: capture at least one final-state screenshot that clearly identifies the app and shows the finished state.
3. A DOM-vs-visual contradiction occurs (an element exists in the DOM or accessibility tree yet appears clipped, overlapping, misaligned, invisible, or unclickable).

**Always open and visually inspect captured PNGs.** Never declare a visual check passing solely from JSON metrics, exit codes, HTTP responses, or ARIA snapshots. Automated metrics catch blank/blurry captures; they do not catch clipped text, wrong contrast, misaligned icons, or broken layout hierarchy.

### Task-matched proof layouts

Always populate UI views with realistic representative data (never empty placeholder shells). Capture at 2x HiDPI via headless Chrome/Edge (`--force-device-scale-factor=2`) or native display scale:

| Change or defect type | Required layout | Standalone flag |
|---|---|---|
| UI bug fix | Before / after side-by-side comparison with pixel diff stats | `--compare-png` or `--compare-spec` |
| Multi-theme, multi-palette, multi-viewport, or multi-variant sweep | Multi-column matrix contact sheet | `--grid-spec` |
| Multi-step interaction, context menu, drawer, or popover | Numbered sequence plus expanded-state captures | `--grid-spec` (or numbered PNGs) |
| Small visual defect (ampersand, border, overlap, badge, pixel alignment) | Fractional ROI cropped zoom sheet with pixel coordinates and status badge (`bad` / `good` / `info`) | `--roi-crop` or `--roi-spec` |

### Standalone visual proof commands

All visual utilities run without executing the full E2E suite and without requiring `--evidence-dir`. Each prints indented JSON to stdout and exits `0` on pass or non-zero on failure. Specify at most one standalone mode per invocation.

```powershell
# 1. Inspect one or more PNGs for blank/blurry failures
go run ./.agents/skills/verify-agy-dart/scripts/desktope2e `
  --inspect-png <shot1.png>,<shot2.png> `
  --min-std 1.5 --min-p99 8.0

# 2. Side-by-side before/after comparison (2x HiDPI browser sheet, Go fallback via --no-browser)
go run ./.agents/skills/verify-agy-dart/scripts/desktope2e `
  --compare-png <before.png>,<after.png> `
  --out <evidence/compare.png> `
  --title "Fix summary" --before-label Before --after-label After

# Multi-row comparison from JSON spec (array of rows or {title, width, scale, rows})
go run ./.agents/skills/verify-agy-dart/scripts/desktope2e `
  --compare-spec <compare-spec.json> --out <evidence/compare-matrix.png>

# 3. Fractional ROI crop zoom sheet (coordinates are x,y,w,h in [0,1])
go run ./.agents/skills/verify-agy-dart/scripts/desktope2e `
  --roi-crop <source.png>:0.05,0.10,0.45,0.35 `
  --out <evidence/roi.png> `
  --caption "Menu ampersand check" --badge bad --tone bad

# Multi-crop ROI sheet from JSON spec (array of crops or {title, cols, width, scale, crops})
go run ./.agents/skills/verify-agy-dart/scripts/desktope2e `
  --roi-spec <roi-spec.json> --out <evidence/roi-sheet.png>

# 4. Multi-column contact sheet from JSON spec (array of {caption, path} or {title, subtitle, cols, width, scale, cells})
go run ./.agents/skills/verify-agy-dart/scripts/desktope2e `
  --grid-spec <grid-spec.json> --out <evidence/grid.png> --cols 3

# 5. Transparent/layered window capture over solid neutral backdrop (Windows only)
go run ./.agents/skills/verify-agy-dart/scripts/desktope2e `
  --backdrop-capture --pid <pid> --window-class AgyDartDynamicIslandHostWnd `
  --pad 16 --bg 808080 --out <evidence/island-backdrop.png>
```

Spec paths inside `--compare-spec`, `--roi-spec`, and `--grid-spec` resolve relative to the spec file's directory when not absolute. Add `--no-browser` to force the pure-Go `image/draw` fallback renderer (`"renderer": "go-fallback"`); by default, when a local Chromium/Chrome/Edge is available, sheets render at 2x HiDPI (`"renderer": "browser-2x"`) and automatically fall back if rendering fails.

Spec JSON shapes:

```json
{
  "title": "Theme matrix",
  "cols": 3,
  "width": 1920,
  "scale": 2,
  "cells": [
    { "caption": "Mocha", "path": "mocha.png", "badge": "ok", "tone": "good" },
    { "caption": "Sakura", "path": "sakura.png" }
  ]
}
```

```json
{
  "title": "Before / After",
  "rows": [
    {
      "caption": "Expanded island telemetry",
      "before_path": "before.png",
      "after_path": "after.png",
      "before_label": "Before",
      "after_label": "After"
    }
  ]
}
```

```json
{
  "title": "Defect zooms",
  "cols": 2,
  "crops": [
    {
      "path": "menu.png",
      "caption": "Escaped ampersand",
      "badge": "good",
      "tone": "good",
      "x_frac": 0.1,
      "y_frac": 0.2,
      "w_frac": 0.4,
      "h_frac": 0.25
    }
  ]
}
```

### Progressive resolution & context-budget discipline

- While **exploring** state, prefer compact ARIA snapshots, targeted text/DOM queries, and lower-resolution previews.
- When capturing **final proof**, switch to native/full resolution (or 2x HiDPI sheets).
- Never dump raw full HTML documents or every intermediate full-page screenshot into agent context. Summarize intermediate steps and open only the decisive PNGs.

### Zero-diff visual regression hygiene

Before asserting that two renders are visually identical:

1. Disable animations and transitions (`prefers-reduced-motion: reduce`).
2. Fix viewport/window dimensions, device scale factor, and font state.
3. Run the unchanged capture twice and verify `0` diff pixels before claiming parity:
   - In Playwright assertions, use `threshold: 0, maxDiffPixels: 0`.
   - With `scripts/desktope2e`, run `--compare-png before.png,after.png` and verify `diff_pixels === 0` in the returned JSON.

### Transparent and layered window capture hygiene

For transparent, frameless, or layered windows (such as the Windows native Dynamic Island `AgyDartDynamicIslandHostWnd`):

- Always place a non-activating solid neutral slate-gray backdrop (`WS_EX_TOOLWINDOW | WS_EX_NOACTIVATE | WS_EX_TOPMOST`) directly behind the target HWND before capturing.
- Use `--backdrop-capture` (which uses `captureWithNeutralBackdrop` in `island_windows.go`) with default `--bg 808080` so desktop wallpaper, notifications, and private windows never leak into screenshots.
- The command verifies both `non_backdrop_ratio > 0` and non-blank/non-blurry PNG quality metrics, and deletes the temporary backdrop window immediately on exit.

## 3. Interactive `cua-driver` Desktop Control & Anti-Focus-Stealing Protocol

### Strictly on-demand lifecycle

1. Check current state first: `cua-driver status`.
2. If stopped on an interactive desktop, start it without an overlay: `cua-driver serve --no-overlay`.
3. Never register `cua-driver` autostart and never keep a permanent MCP server registered for it.
4. During cleanup, run `cua-driver stop` **only** if this session started the daemon. If it was already running before you began, leave it running.

### On-demand tool discovery and batching

Do not guess tool parameters from memory. Discover live schemas on demand:

```powershell
cua-driver list-tools
cua-driver describe <tool>
cua-driver call --text get_guide '{"topic":"overview"}'
```

- Batch deterministic sequences with `run_steps` or `run_script` to minimize roundtrips and stale state.
- Save screenshots directly to disk with `--screenshot-out-file <path>` instead of streaming large base64 blobs into context.

### Desktop coexistence & interference triage

Assume a human may be actively typing or clicking on the same machine while you work.

- **Background-first:** Keep `delivery_mode: "background"` for non-foreground or occluded windows. Never call `bring_to_front` merely because a target window sits behind another window.
- **Semantic locators & post-action assertions:** Inside `run_steps`, locate elements dynamically by `role` + `name` and pair actions with `expect` assertions and `observe: {}`. Never replay stale `element_token` handles or blind screen coordinates after UI updates or redraws.
- **Exact failure triage:**
  - `not_found`, `stale_revision`, or failed `expect`: re-read `get_window_state(since: "latest")`, reconcile against live state, and skip actions that already took effect instead of blindly re-clicking toggles.
  - `window_minimized`: note that `set_value` works on minimized windows while clicks do not.
  - `window_minimized` (when a click is required) or `background_unavailable` (OS native menus/dialogs such as Win32 `#32768`):
    1. Wait for continuous user keyboard/mouse idle (`>= 3s`, e.g. Win32 `GetLastInputInfo`).
    2. Only once idle, restore behind with `SW_SHOWNOACTIVATE` or perform the minimal brief foreground action, then immediately restore the previous foreground window.
    3. Allow **at most 2** idle-backoff retry rounds. If the user remains active or the action still fails, stop and report `verified-unreachable` rather than stealing focus.
  - `read_failed` (target window closed): terminal stop; do not retry.

### Non-focus-stealing launch and monitor routing

- On Windows, `launch_app(start_minimized: true)` can hit foreground-lock restrictions and return `background_unavailable`. Launch auxiliary apps natively minimized (e.g. `Start-Process -WindowStyle Minimized`) or with non-activating flags.
- Prefer a non-primary monitor (`--monitor auto`) when multiple displays are present so visible test windows stay out of the operator's primary workspace.

## 4. Interactive `playwright-cli` Browser Protocol & CDP Pitfalls

### Session and profile isolation

- Always isolate both the session name (`-s=<unique-session>`) and the browser profile (`--profile=<tmp-dir>`).
- Reuse system Chrome or Edge and never download browsers unasked:
  ```powershell
  $env:PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD = "1"
  $env:PLAYWRIGHT_MCP_TIMEOUT_SETTLE = "0"
  playwright-cli -s=agy-adhoc open "http://127.0.0.1:<port>/" --headed --browser=msedge --profile="<tmp-dir>/pwcli-profile"
  ```
- Never point `--profile` or `--user-data-dir` at a live user browser profile.

### Positive + negative page selection rules

When attaching to a browser with multiple targets/tabs, select strictly using both sets of markers:

- **Positive markers (all required for dashboard):** `type === "page"`, URL matches `http://127.0.0.1:<port>/` exactly, and DOM contains `.shell`, `meta[name="agy-dart-token"]`, and `html[data-theme]`.
- **Negative markers (always exclude):** `devtools://`, `chrome-extension://`, `edge://`, `chrome://`, and unnavigated `about:blank`.

### Context-efficient interaction rhythm

- Prefer compact `snapshot` plus targeted DOM/text queries (`eval`) over dumping full page HTML.
- Batch deterministic multi-step flows inside `run-code`.
- Single-step unknown or dynamic views and **always** re-snapshot after navigation, tab switches, or DOM redraws before reusing element refs.
- Inspect `console error --all --raw` and `requests --raw` after interactive actions to confirm zero console errors and zero unexpected failed or `>= 400` HTTP requests.

### Practical CDP pitfalls

- Set `PLAYWRIGHT_MCP_TIMEOUT_SETTLE=0` to avoid slow per-step settle delays.
- With Playwright `connectOverCDP`, `browser.close()` only disconnects the CDP socket and **does not terminate** a browser process you launched yourself. Track the exact spawned PID and terminate only that PID during cleanup.
- Always close/detach `playwright-cli` sessions explicitly during cleanup:
  ```powershell
  playwright-cli -s=<unique-session> close
  ```

## 5. General Operator Safety, Cross-Verification & Reporting

- **Confirm target identity before clicking:** verify process ID, window class/title, or page markers before sending clicks or keystrokes.
- **Stop before irreversible actions:** pause before submitting forms, deleting user data, modifying auth, handling payments, or pushing publicly unless explicitly requested.
- **No secrets or CAPTCHAs:** never type passwords, API keys, tokens, financial info, or solve CAPTCHAs.
- **Two-strike rule:** if the exact same UI interaction fails twice consecutively, stop retrying that path, change approach (for example from background click to DOM/API inspection or another tier), or stop and report the exact command and error.
- **Cross-verify real state:** after UI mutations, confirm ground truth outside the rendered UI (config JSON on disk, SQLite DB rows, or HTTP API responses) rather than trusting UI text alone.
- **Clipboard protection:** never overwrite non-text clipboard formats (images, file drops, HTML, RTF). Snapshot plain-text clipboard contents before copy tests and restore them afterward; pass `--no-clipboard` when running alongside active user work.
- **Required session report checklist:**
  - Every browser, app window, or page opened and confirmed closed (with PIDs if spawned).
  - Exact driver tier used (`playwright-cli` / `cua-driver` Tier 1 vs pure-Go `builtin` Tier 2, and `browser-2x` vs `go-fallback` sheet renderer).
  - Every surviving evidence path inside `--evidence-dir` (or `--out`) verified after temp cleanup.
  - Any `verified-unreachable` items with exact commands tried and unmet preconditions.
  - Confirmation that `cua-driver status` matches its pre-run state and no temporary directories remain.
