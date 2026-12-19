# Changelog

Back to [README.md](./README.md).

### v1.21.16

- **Global Warm no longer flashes OFF or gets accidentally reset to 0**: Reloading the side panel now renders your real saved Global Warm setting right away instead of flashing `OFF / 0`, disables clicks until the first server status arrives, skips duplicate writes, and blurs focused number inputs on mouse-wheel scroll so scrolling down the panel never decrements `1` to `0`.
- **Fixed multi-tab and polling UI races**: Customizing keepalive on a fresh unbound tab or polling cache diagnostics during an edit can no longer overwrite the Global Warm display back to `0`.
- **Fixed minimal-config idle wake-up guard edge case**: Turning off all optional monitoring features while keeping the background idle wake-up guard enabled on an existing database no longer skips the guard.

### v1.21.15

- **Manually opened web dashboard and popout windows no longer disconnect after updating**: If you launch the dashboard or popout companion manually from the terminal, running an in-app update now leaves the server running instead of exiting with `ERR_CONNECTION_REFUSED`; Antigravity-managed sidecar panels still restart automatically.
- **Clearer message when a release lacks a verified package**: If an online update cannot find a SHA-256-verified archive, the panel now guides you straight to GitHub Releases instead of misreporting a local file replacement failure.

<details>
<summary>Technical details</summary>

- Restricted automatic post-update exit in `sidecars/dashboard/server.mjs` via `shouldAutoExitStandaloneOnUpdate` so only host-supervised standalone sidecar sessions exit automatically.
- Added dedicated EN/ZH UI messages (`versionErrNoVerifiedAsset`) and `noVerifiedAsset` mapping in `sidecars/dashboard/ui/i18n.js` and `sidecars/dashboard/ui/app.js`.

</details>

### v1.21.14

- **Comprehensive reliability, security, and Windows Dynamic Island hardening**:
  - **Accurate Windows PowerShell test/script results**: Fixed false `[PASS]` results and swallowed exit codes under Windows PowerShell 5.1, and stripped sensitive env secrets from fast helper subprocesses.
  - **Faster, more reliable search & caching**: Fixed long-lived cache lock stalls, restored disk outline cache hits, fixed zero-hit searches containing fullwidth CJK punctuation, and tightened local SQLite maintenance.
  - **Tighter post-compaction permission tracking & security guards**: Preserved complex file-level revocations and bans across `/compact`, closed symlink and shell-comment filter bypasses, and expanded secret redaction.
  - **Safer, fresher mirror updates**: Prevented stale CN mirrors from freezing upgrades, enforced Ed25519 + SHA-256 verification across all static manifests and manual live updates.
  - **Smoother Windows Native Dynamic Island**: Fixed multi-monitor mixed-DPI dragging, menu click re-entrancy, Direct2D recovery after GPU resets, and safer crash logging.

<details>
<summary>Technical details</summary>

- **Fast MCP & Execution**: Removed permanent `hookMode` `_hookBusyAborted` SQLite lock latching on long-lived `fast` stores, restored L2 SQLite outline cache hits after L1 eviction, fixed Windows PowerShell 5.1 `$LASTEXITCODE` propagation across `run_checks` / `apply_edits(verify)` / `ctx_execute`, sanitized child env secrets, fixed `apply_edits` Phase 1 `bestEffort` + atomic rollback + sandbox lock dir, enforced `checkSensitiveFastPath` on `glob`/`fuzzy`, and fixed explicit `rg` `glob` precedence.
- **SQLite, Redaction & ReDoS**: Restored hook lazy-load isolation by removing top-level `watchdog-lease.js` import from `settings-maintenance.js`, eliminated unnecessary FTS5 full-table `DELETE` scans on fresh inserts, batched `accessed_ts` writes, fixed CJK fullwidth punctuation tokenization, hardened `maybeAutoVacuum` / `pruneByTtl` / `memory-bank.js` lock ownership, redacted `context/server.js` errors, closed PEM/Bearer/password redaction gaps, and blocked unanchored optional+fixed ReDoS patterns.
- **Hooks, CLI Filter & Compaction Recovery**: Fixed `handoff.js` revocation drops (conditional clauses, non-`src/` dirs, named release withdrawals, multi-file bans, Windows case normalization), closed `cd #foo && ...` and trailing backslash / PowerShell quoting hazards, aligned `realpathSync` symlink checks across `pre-tool-use.mjs`, removed `pre-invocation.mjs` `guardOnly` tautology, bounded archive/history scans, and blocked binary payloads in `ctx_index(url)`.
- **Watchdog, Updater & WinExe Island**: Marked CN update mirrors `staleProne: true`, enforced Ed25519 on all static manifests and SHA-256 on live `/api/update`, tightened Claude 5m→1h TTL promotion, added 256 B incremental transcript fingerprinting, and hardened WinExe async WinHTTP lifecycle, lock-free SEH crash logging, modal menu guards, D2D recovery, and mixed-DPI dragging.

</details>

### v1.21.13

- **Keep native file reads across back-to-back compactions**: Even after multiple `/compact` runs, previously read files remain recoverable; partial batch reads still preserve successful entries.
- **Per-file permission revocation & safer upgrades**: Revoking edit permission on one file keeps grants on other files intact; interrupted upgrades over locked runtime files roll back automatically, and `doctor` detects mixed-version installs.

### v1.21.12

- On Windows with Node.js 22.16.0, history recovery now identifies each transcript through the file handle it uses to read it, both during indexing and during lookup. This prevents `ctx_search` from treating an unchanged transcript as a replacement and omitting earlier file reads.

### v1.21.11

- After compaction, `ctx_resume` restores the latest explicit read and edit permissions for each named file, including withdrawals and directory exceptions. It also preserves approvals for individual release candidates and the batch status associated with a time-limited grant. Use `ctx_search` to retrieve instructions omitted from the preview.
- `ctx_search` can recover successive reads of the same file in order, including earlier contents after the file changes. It can also retrieve subagent reports delivered to the parent conversation.
- Concurrent hooks deliver one recovery hint per checkpoint. A failed lookup or a request for one event leaves the hint available until the session recovery summary is delivered.
- Large `ctx_execute` and `ctx_batch` outputs remain searchable beyond the inline preview. Streaming redaction covers private keys split across output chunks. If the archive is partial, the result identifies the gap.
- When a window has no transcript yet, the dashboard reuses its watchdog lease snapshot during refresh, avoiding a second SQLite lookup.

### v1.21.10

- **Fix macOS JXA `evaluateJavaScript:completionHandler:` block-bridge crash (`SIGABRT`)**: Replaced direct `webView.evaluateJavaScriptCompletionHandler(..., $())` calls in `sidecars/dashboard/popout-island-mac.js` (where JXA wraps `$()` into a `__forwarding_prep_b___` completion block that crashes in `JSOCForwardInvocation` when WebKit completes asynchronously) with `ObjC.bindFunction("sel_registerName")` + non-variadic `ObjC.bindFunction("objc_msgSend", ["void", ["id", "void*", "id", "void*"]])` passing C `NULL` (`$()`) as `completionHandler`, plus a static guard in `tests/macos-island.test.mjs` preventing regressions.

### v1.21.9

- **Fix macOS JXA Objective-C `nil` bridging (`$()` vs JS `null`)**: Replaced all 14 Objective-C API arguments passing JS `null` (which JXA bridges as `[NSNull null]`, causing `-[NSNull absoluteString]: unrecognized selector` in `loadHTMLStringBaseURL`, broken `NSNotificationCenter` sender filtering in `addObserverSelectorNameObject`, and unsafe completion-block pointers in `evaluateJavaScriptCompletionHandler`) with true JXA Objective-C `nil` (`$()`) in `sidecars/dashboard/popout-island-mac.js`, added a static JXA `null` regression guard in `tests/macos-island.test.mjs`, and added a demo-smoke probe verifying `NSEvent.mouseLocation` + `evaluateJavaScriptCompletionHandler(..., $())` on `macos-latest` CI.

### v1.21.8

- **Fix macOS Dynamic Island stuck in expanded mode**: Single-clicking the collapsed capsule now expands unlocked (`lock: false`, matching Windows) so moving the pointer away auto-collapses back to the capsule; added a dedicated **Collapse back to Dynamic Island** (`#island-collapse-btn`) strip button with `900ms` post-collapse hover-bounce suppression, two-stage `Escape` shortcut (closes open appearance popover first, then collapses), title-bar double-click lock toggle (`mousedown(detail >= 2)` separated from `startDrag` + `>2px` drag-move check), `window.blur` collapse fallback, and native AppKit `NSTrackingArea` (`NSTrackingActiveAlways`) + `120ms` `NSEvent.mouseLocation` outside-pointer guard + `hostOnly` auto-collapse in `sidecars/dashboard/popout-island-mac.js` (`tests/macos-island.test.mjs`).

### v1.21.7

- **Persistent dashboard theme & color palette across reopens, restarts, and updates**: Persisted UI theme mode (`auto | light | mocha`) and all 8 palettes (`macaron`, `sakura`, `unit00`, `kairos`, `pandora`, `echo3`, `candy`, `classic`) in `~/.agy-dart/context.db` (`ui:appearance`, immune to `ctx_purge(all)`, ephemeral sidecar port changes, and plugin updates) with zero-FOUC server-side HTML injection (`data-saved-theme-mode` / `data-saved-palette`), `/api/watchdog/action` `setUiAppearance` persistence, Dynamic Island two-way sync without clobbering `auto` on OS `matchMedia` flips, and one-time legacy `localStorage` migration (`tests/v1.21.7-ui-appearance-persistence.test.mjs`).
- **Accurate oscillation & verification failure classification (`osc-12`)**: Hardened `context/lib/cache-analyzer.js` to distinguish edit-tool and non-check tool failures from real build/test verification failures so phantom oscillations and false `checkStatus` failures no longer trigger unnecessary recovery warnings (`tests/v1.7.4-oscillation-false-positive-fixes.test.mjs`).

### v1.21.6

- **Full macOS Dynamic Island (`NSPanel + WKWebView`) upgrade**: Upgraded `popout-island-mac.js` from a static borderless box into a zero-dependency floating Dynamic Island (Apple Silicon & Intel, zero Gatekeeper quarantine prompts) featuring a compact `276×36` top-center capsule that smoothly expands on hover/click into the 16-theme companion card (including Borderlands 45° chamfered comic HUDs and Candy Window), live always-on-top switching, Antigravity-only auto-hide (`hostOnly` via `NSWorkspace`), native `NSPasteboard` clipboard writes, live SSE sync (`/api/island-stream`) for theme/language/pin/focus, per-user `flock` single-instance locking, parent-PID orphan guard, external-link browser handoff, and `<5s` early-crash fallback to macOS browser companion windows.
- **macOS Dynamic Island regression suite & CI smoke job**: Added `tests/macos-island.test.mjs` covering JXA safety/font compliance, `frameless=1` capsule/expanded morphing, chunked SSE parsing, and early-crash fallback, plus a dedicated `verify-island-mac` (`macos-latest`) GitHub Actions smoke job.

### v1.21.5

- **1:1 canonical Borderlands card layering & crystal-clear text (`kairos` BL4, `pandora` BL2, `echo3` BL3)**: Fixed a single-DOM `isolation: isolate` stacking trap in the Sidecar Dashboard that spilled outer `-45deg` cross-hatch drop shadows across card interiors. Cross-hatching now peeks strictly `5px` outside bottom-right card bevels while preserving full `72% × 85%` `6px` graduated Ben-Day halftone corner dots over solid `--bg-panel`, 3-tier `--bg-panel` / `--bg-inset` / `--bg-subtle` depth, `18px × 3px` top-left accented KPI cells, `z-index: 4` ECHO scanlines, `--accent`-filled light-mode hero numerals, and 3-stop cel-shaded comic-inked secondary controls.
- **Refined full-TDQS MCP descriptions & schema sync guards**: Polished 4-line structured parameter precedence, return-shape, and error guidance across all 12 tools under `AGY_DART_SCHEMA_PROFILE=full`, aligned `ctx_resume` `readOnlyHint`, and added automated schema parity checks.

### v1.21.4

- **Authentic Borderlands 3-generation comic-ink alignment (`kairos` BL4, `pandora` BL2, `echo3` BL3)**: Fixed light-mode low-contrast section titles (`--text-primary` ink lettering + WCAG AA `--accent-text` & `--shell-bg`), upgraded the Sidecar Dashboard to full-bleed `--bl-header-bg` hatched headers with `4px` glowing rarity strips, `-8deg` skewed nameplate badges, 45° industrial chamfered panels with top-left pen overshoot L-brackets & `-45deg` cross-hatch shadow plates, ECHO horizontal scanlines, and solid comic selection colors.
- **Upgraded Windows Dynamic Island (`WinExe` + WPF fallback) comic HUD**: Strictly scoped to the 6 Borderlands presets (`isComic == true`, zero change to Macaron/Sakura/Unit-00/Candy/Classic), added 45° chamfered heavy-ink outer frames (`2.5 DIP`), top `-45deg` hazard stripes, 45° diamond shield beacon LEDs (synced across D2D and hibernated CPU fast-path), segmented battle HUD shield bars, and sharp `3 DIP` cel-shaded controls.
- **Opt-in full TDQS rich MCP schema profile & unified container mode**: Added opt-in rich tool descriptions/annotations (`AGY_DART_SCHEMA_PROFILE=full`, keeping compact zero-bloat schemas as the default for Antigravity) plus `--unified` and `--sandbox-tmp` CLI flags for single-process MCP inspection and containerized deployments.

### v1.21.3

- **Fixed Windows Dynamic Island button clicks**: Fixed a Win32 mouse-capture release ordering bug (`WM_LBUTTONUP` / `WM_CAPTURECHANGED`) that prevented **Copy `/compact`**, **Copy Handoff Prompt**, and keepalive `−`/`+` buttons from firing on click, and hardened concurrent `WinHTTP` stream/request handle shutdown.
- **Fixed Antigravity 2.0 `/compact` detection & immediate context drop**: Unwrapped host `<USER_REQUEST>` tags around `/compact` and added Antigravity 2.0 `CHECKPOINT` (`# Resuming from a compaction`) support so the Sidecar and Dynamic Island drop the context gauge and reset cache warmth right after compaction instead of staying stuck at pre-compaction levels until the next reply.
- **Smarter Handoff constraints & real SQLite/FTS5 space reclaim**: Improved multi-backtick code masking and mixed bullet splitting in Handoff Prompt extraction without regex backtracking stalls, and ensured `ctx_purge` and dashboard maintenance cascade FTS5 deletions and report WAL/VACUUM disk reclaim accurately.
- **Tighter file/command guards & unified open-source font**: Expanded `~` / `$HOME` / `%USERPROFILE%` / temp env paths in sensitive-file guards before partial-read checks, hardened heredoc command inspection and workspace root boundaries, and unified remaining SVG, CSS, and diagnostics views strictly on `Source Han Sans CN`.

### v1.21.2

- **Fixed periodic blank console flashes on Windows quota checks (Fixes #17 via PR #18 by @midumedo)**: Background `agy` quota checks now disable the `agy` auto-updater so Windows Terminal no longer flashes an empty window every 15 minutes; accounts without quota eligibility are immediately marked unavailable and cleared of stale cache instead of retrying in an error loop every minute.
- **Trimmed startup rules & tightened packaging**: Slimmed down the always-on rules and skill instructions without losing guidance, and restricted root Markdown packaging so local dev docs never enter release archives.

### v1.21.1

- **Dynamic Island Handoff Prompt now matches the main panel**: Clicking **Copy Handoff Prompt** in the Dynamic Island shares the exact same 4-section template and saved greeting preference as the side panel, with cleaner Unicode truncation handling.
- **Reliable rapid clicks, no stale overwrites & complete tooltips**: Rapidly clicking keepalive `−`/`+` or copy buttons no longer swallows clicks or lets slower earlier requests overwrite newer ones; the island stays open while copying, surfaces clipboard errors clearly, and shows bilingual tooltips on all action buttons and subtitles.
- **Crisper `Source Han Sans CN` vertical centering**: Adjusted high-DPI optical centering in the native Dynamic Island to eliminate downward text sag and bottom clipping, and aligned top chip and badge heights.

### v1.21.0

- **Native C++20 Dynamic Island for Windows x64 (~495 KB)**: Replaced the heavy PowerShell + WPF shell with a zero-dependency native executable (`agy-dart-island-win-x64.exe`). On a 200% 4K display, cold startup dropped from ~1.5–3 s to **29 ms**, private memory dropped from ~226 MB to **~5 MB (-97.8%)**, idle CPU is **0%**, and the busy breathing halo uses ~**0.1%** of a single core.
- **Full 1:1 parity across all 16 themes**: Preserves all 8 palettes × Light/Dark (including Borderlands comic ink outlines and Candy Window), damped spring animations, real-time streaming updates, non-activating hover/focus behavior, and the open-source `Source Han Sans CN` font.
- **Signed on-demand download with seamless fallback**: Shipped as a separate GitHub Release asset downloaded on first launch with SHA-256 + Ed25519 verification (supporting CN mirrors and `--install-island`); automatically falls back to the PowerShell/WPF script on ARM64, offline environments, verification failure, or early crash.

### v1.20.10

- **New 8th palette — Candy Window (`candy`)**: Added a retro neo-brutalist palette in both Light and Mocha modes (leaving default `macaron` and all 7 existing palettes unchanged), featuring subtle dot-grid backgrounds, crisp ink borders, color-blocked section headers, and WCAG AA contrast across the dashboard, mini companion, Win11 titlebars, and Windows Dynamic Island (16 synced themes total).

### v1.20.9

- **Lower CPU, disk wear, and token usage across the board**:
  - **Lighter WPF island**: Throttled the busy halo refresh rate, paused timers while collapsed/hidden, and skipped redundant UI repaints on unchanged snapshots.
  - **Less disk churn & incremental log parsing**: Switched transcript analysis to incremental tail reads, coalesced repeated status polls, and compacted the safety audit ledger to cut per-write size by **93%**.
  - **Automatic storage cleanup**: Disabled background network/cache bloat in popout browser profiles with stale-profile pruning, added safe SQLite/FTS5 space compaction, and sped up benign file-read hook checks.
  - **Slimmer startup & tool replies**: Split heavy imports out of resident MCP startup and trimmed repetitive hints in large-file, search, and post-compact outputs to restore startup token headroom.

### v1.20.8

- **Borderlands comic-ink theme overhaul (Kairos / Pandora / ECHO-3)**: Upgraded dark-mode ink readability, blueprint grids, Ben-Day halftone shading, cel-shaded controls, and subtle game-feel HUD motion (trailing usage ghost bar, low-health pulse, and token delta popups—automatically disabled under system Reduced Motion), synced to the Windows Dynamic Island.

### v1.20.7

- **Fixed three high-CPU bottlenecks in the Sidecar**: Switched local SQLite lease lookups to indexed range scans (~90 ms → ~4 ms), capped redundant file-stat checks on directories with tens of thousands of logs (~1.2 s → ~30 ms), and slowed background polling on long-idle chats to cut steady-state RPCs by ~89% while restoring instant polling on wakeup.
- **Fixed clipped bottom buttons in the Windows Dynamic Island**: Recalculates card height before expanding or switching themes/subtitles, and flattens multiline chat titles onto a single line.

### v1.20.6

- **Simpler one-click Check Update**: The topbar **Check Update** button stays visible and always performs a live check instead of silently showing a stale cached banner on open; if a newer release lands mid-update, the dashboard refreshes in place for one-click confirmation and auto-rechecks when switching update sources.

### v1.20.5

- **Fixed Dynamic Island snapping back to old chats, plus optional startup auto-launch & chat titles (#16)**: Even without opening the side panel first, the floating companion now reliably follows your latest active conversation by real user-turn time instead of snapping back to older tabs or background subagents; displays the followed chat title and adds an opt-in **Auto-Open on Antigravity Startup** toggle (default off; stays dismissed if closed manually in the current session).
- **Fixed Windows PowerShell false positives in `PreToolUse` (#15)**: Properly parses `[PSCustomObject]@{ ... }`, `Select-Object` expressions, and standard PowerShell paging flags so they are no longer mistaken for un-paged file dumps.

### v1.20.4

- **Self-update recovery fix**: When an update target is superseded by a newer release, stale target state is cleared immediately so **Check Update** and **Retry** fetch the latest version instead of looping on the old one.

### v1.20.3

- **Stability, concurrency & codebase cleanup**:
  - **Safer SQLite concurrency**: Verified file size/mtime on large-file read bypasses, added nested transaction & lock-retry protection across local writes, and fixed double-counting on single-turn `/compact`.
  - **Watchdog & runtime fixes**: Handled sleep/NTP clock drift, deferred database compaction during active tasks, fixed macOS island always-on-top reporting, surfaced disconnect/compaction errors, and cleaned up UI async races.
  - **Shared logic & accurate accounting**: Consolidated ~2,775 duplicated lines into a shared check-identity module, fixed reasoning-token pricing and subagent detection edge cases, and expanded packaging and prefix-budget checks.

### v1.20.2

- **Security hardening**:
  - **Tamper-proof mirror updates**: Added Ed25519 signature verification for `latest.json` so third-party mirrors/CDNs are rejected unless cryptographically signed, paired with strict redirect and response-size caps.
  - **Windows CWD hijack defense**: Removed `cmd.exe` shell fallbacks and pinned system utilities to absolute `%SystemRoot%` paths so malicious files in untrusted repos cannot be launched accidentally.
  - **ReDoS fix**: Closed an edge-case bypass in the regex safety validator.

### v1.20.1

- **Post-compact anchor & repo hygiene fix**: Ensured post-compact reminders still carry recent failure excerpts when summaries are empty, synced the diagnostics page version, and removed archived local docs from Git tracking.

### v1.20.0

- **End-to-end `/compact` lifecycle upgrade**: Added one-click `/compact <focus>` command copying across the panel, companion, and islands; preserved user constraints and unfinished `task.md` items across compaction via one-shot recovery hints; and added guidance to start a fresh window after repeated compactions.

### v1.19.1

- **Fixed missed safety-log updates on Windows**: Reads live file size directly from the open file descriptor instead of relying on stale NTFS directory-entry caches.
- **Antigravity 2.36.0 custom data directory support**: Honors `ANTIGRAVITY_GEMINI_DIR` and `ANTIGRAVITY_EXECUTABLE_DATA_DIR` when locating transcripts, summaries, and safety logs.
- **Broader `agy` CLI discovery for quota checks**: Searches additional standard install locations while keeping Windows execution strictly shell-free.

### v1.19.0

- **Windows Dynamic Island "Only Show in Antigravity" mode (on by default)**: Automatically hides the island when switching to other apps or minimizing Antigravity and restores it instantly without stealing focus when returning (stays open while dragging or using the right-click menu); toggle global always-on-top anytime from the topbar icon or context menu.
- **Live Gemini 5h & Weekly quota display**: Uses read-only, zero-token `agy -p "/usage"` checks to show remaining 5-hour and weekly quota bars with reset countdowns in the side panel, mini companion, and Windows Dynamic Island (toggleable per island).
- **New Unit-00 palette & cleaner topbar**: Added the 4th palette (Light & Mocha Dark) synced across all views, removed redundant topbar buttons, and grouped themes into a single Appearance menu.

### v1.18.6

- **Major Windows Dynamic Island responsiveness & smoothness overhaul**:
  - **Instant real-time push**: Replaced repeated polling with a single SSE stream so theme, language, keepalive, and focus changes appear immediately with zero idle timer cost.
  - **Fluid, jitter-free native rendering**: Moved rendering and spring physics into compiled inline C# synced to display VSync, eliminating heavy CPU drop shadows, 1px jitter, and focus stealing—with hover peek, breathing halo, top-edge snap, multi-monitor support, and 0% idle CPU.

### v1.18.5

- **Decluttered side-panel topbar**: Hid the rarely used section-jump strip to free up a full header row in narrow side panes, and right-aligned wrapped status/keepalive controls cleanly above the utility bar.

### v1.18.4

- **Fixed the Windows Dynamic Island occasionally getting stuck expanded**: Added pointer-boundary fallback checks covering drag release, window blur, repeated Popout clicks, and unpinning, and resized the expanded card immediately when switching languages.

### v1.18.3

- **Fixed stale update checks & CN mirror downloads**: Prioritized short-cache CN mirrors ahead of 12-hour-cached `jsDelivr` so new releases show up right away, and wired the selected **CN Mirror / Official** source cleanly into SHA-256-verified `.tgz` downloads.
- **Clarified memory & retro CLI paths**: Documented the exact command for running memory cleanup and cross-session retro audits from any target workspace.

### v1.18.2

- **Two-way Chinese/English sync between side panel and Dynamic Island**: Opening the companion inherits the panel's active language instead of falling back to English, and switching language in either the panel or the island's right-click menu syncs live to both.

### v1.18.1

- **Preserve cache timers after idle-guard blocks**: Repeated Stop callbacks after an idle wake-up block no longer overwrite the original cache and idle timestamps.

### v1.18.0

- **Background idle wake-up guard (blocks by default)**: Stops isolated host background-idle notifications from waking the model and triggering wasteful cold-read turns when no new user input arrived (real user messages, task completions, and unfamiliar notices pass through). Configurable as `block` / `observe` / `off` via `idleWakeupGuard`, with blocked counts and estimated savings shown in the panel, `ctx_stats`, and `ctx_doctor`.
- **Auto-mark long-running commands as daemons**: Native `run_command` calls with a notification timeout of 30+ minutes automatically receive `IsDaemon: true`.
- **Fixed silent startup exit for the Windows WPF island**: Resolved a Windows spawn-flag conflict that caused `powershell.exe` to exit immediately before showing the window.

### v1.17.0

- **Frameless Dynamic Island companion window**: Removed browser and OS titlebars completely. Windows launches a native floating capsule that smoothly expands on hover/click with a horizontal glass thermometer gauge and one-click keepalive/handoff actions; macOS launches a native borderless panel; Linux and explicit browser modes fall back smoothly to mini browser windows.
- **3-way orthogonal themes**: Added **Sakura Snow** (Light & Dark) alongside **Macaron** (default) and **Classic** (6 synced combinations total).

### v1.16.1

- **Fewer parameter rejections on `agy-dart_fast` tools (#12)**: Removed hard upper-bound schema rejections on output length limits and soft-clamped safely inside the 8.8 KB cap at runtime.
- **Documented `toolSummary` & `lazy` workaround (#11)**: Added clear guidance for Antigravity's host-required `toolSummary` field and switching to `tool-loading lazy` if `/required` duplicate schema errors appear.
- **Defer to workspace & user rules (#13)**: Clarified rule precedence and scoped `agy-dart_fast` preference to in-workspace read-only searches and short checks without getting in the way of independent builds or reviews.
- **Fixed DeepSeek Harness (DSH) false conflict errors (#14)**: Switched DSH patch detection to YAML semantic comparison so harmless host reformatting no longer blocks reinstall, `doctor`, or `uninstall`.

### v1.16.0

- **Token-based expiry for file-read deduplication**: Automatically allows re-reading a file once 50k+ new context tokens have accumulated since the last read (configurable via `readDedupMaxDeltaTokens`, `0` to disable), so the AI isn't blocked after long stretches of chat.
- **Automatic one-shot re-read after failed edits**: When `edit_file` / `apply_edits` fails due to mismatched text, the plugin automatically unlocks one immediate re-read for that file instead of triggering another deduplication block.

### v1.15.2

- **Fixed overlapping labels & clipped buttons in the mini companion (`?popout=1`)**: Added compact companion status labels (with full tooltips on hover) so expired/tight cache notices no longer collide with **Cache TTL**, aligned tabular numerals, and tuned default height (`200px`) to keep bottom handoff buttons visible without scrollbars on high-DPI displays.

### v1.15.1

- Multi-project workspace snapshots compact subproject script lists around core verification commands and share unused layout budget so sibling repositories are not cut off after the first package.
- Removed the redundant unconditional `/plan` prompt from `rules/AGENTS.md` so edit-approval rules defer cleanly to workspace instructions.

### v1.15.0

- Index directories with a file glob and file-count limit. Search for two-character Chinese terms, read snippets centered on the match, and expand adjacent chunks.
- Git color-word diffs retain the original changes. Repeated code searches revalidate external edits to nested files and rerun when the scope cannot be verified.

### v1.14.1
- Short build logs retain the first warning, including a decoder fallback or a timeout printed on a progress line. Long previews keep diagnostic context, and partial captures mark the missing span.
- Batched reads and searches share their output budget. A failed check keeps its command and cause in the preview and checkpoint, even when nine other checks succeed.
- Context previews retain early and late output. Search pagination follows the hits actually sent. Handoff briefs prioritize failed checks, and bounded transcript reads keep the first complete record at the window boundary.
- On Windows, a directory’s long name and its 8.3 short name now resolve to the same location for edit protection and project memory maintenance.

### v1.14.0
- **Accurate KV-Cache hit rates on large (>2 MiB) transcripts & unreported-telemetry alignment**: Eliminates hit-rate distortion caused by tail-only sampling on transcripts over 2 MiB using a 3-tier full-session reader (same-directory compact `transcript.jsonl` ≤4 MiB with continuity anchoring and in-place tail stitching → 64 KiB UTF-8-safe streaming `readTranscriptFullLight` ≤32 MiB preserving true payload byte/token attribution → 512 KiB tail fallback), while retaining full-fidelity `checkStatus` excerpts via non-destructive tail overlay. Excludes turns with omitted cache-read telemetry (`cacheReadReported === false`) from hit-rate denominators, cost savings, and bust/waste counts—surfacing them separately across analyzer metrics, ASCII/Markdown reports, and EN/ZH dashboard tooltips/chips—and deduplicates repeated explicit `step_index` entries in place with subagent isolation and zeroed-duplicate safety.
- **Multi-source static manifest (`latest.json`) & CN mirror update fallback**: Adds static-manifest update checks (`jsDelivr` / CN mirrors / GitHub raw before GitHub API) and SHA-256-verified multi-mirror tarball download fallback, paired with a compact `Auto` / `Official` / `CN Mirror` source switcher in the dashboard top bar.
- **Non-C: Windows browser detection for the Mini Companion Window**: Automatically queries Windows Registry `App Paths` to detect Edge / Chrome / Brave / Chromium / Firefox installed on custom drives (D:/E:/etc.), and supports portable/custom executables via `popoutBrowserPath` (`~/.agy-dart/config.json`) or `AGY_DART_POPOUT_BROWSER_PATH`.

### v1.13.2
- **Configurable Handoff Prompt greeting (Issue #10)**: Added a greeting selector inside the Handoff Brief drawer—keeping `Sweetie` / `宝宝` as the default while adding neutral encouraging presets (`Partner` / `伙伴`, `Wingman` / `战友`), `None` for team-friendly sharing, and `Custom...` (up to 24 characters, sanitized and empty-safe). Both the prompt opening and generated brief's first-sentence constraint follow the selection, persisted in SQLite and synced automatically to the Mini Companion Window.
- **Firefox support for the Mini Companion Window**: Automatically falls back to Firefox when Chromium browsers aren't installed—or select it explicitly via `popoutBrowser: "firefox"`, `AGY_DART_POPOUT_BROWSER=firefox`, or `agy-dart popout --firefox`—using an isolated anti-throttling profile (`user.js` + toolbar-hiding `userChrome.css`).
- **Deep security & workspace-boundary hardening**: Hardened `apply_edits` workspace/symlink escape guards, cross-process write coordination, CAS conflict detection, non-UTF-8 protection, and safe rollback; tightened `batch_search(git)` option guards, hook bootstrap CWD/symlink safety, `cache-audit` untrusted-workspace MCP skipping, pinned ripgrep 14.1.1 SHA-256 verification, self-update archive path checks, and URL/proxy credential redaction.
- **Cache, Context, Watchdog & Memory Bank reliability**: Unified model pricing and TTL calibration, eliminated ReDoS risks, fixed Battle Mode main chats being mislabeled as subagents, enforced `ctx_resume` 8.8 KB wire budgets and sub-session recovery, pushed `sinceTs` into SQL search queries, hardened remote alert deduplication/retries, reduced idle watchdog polling to 0 `statSync`, and added safe `memory apply --dry-run` / `memory prune` path guards.

### v1.13.1
- **Mini companion window stays live while working in other apps**: Eliminates freezes when switching away from Antigravity (e.g. writing docs or browsing while the pinned mini window stays on top) by launching the popout in an isolated anti-throttling / anti-occlusion browser profile, driving live polls and TTL countdowns with a same-origin Web Worker heartbeat, removing hidden-document poll skips in popout mode, adding a 6.5s hung-fetch timeout with automatic wakeup self-healing, and flagging stale refreshes on the refresh button.
- **No more duplicate mini windows on restart**: Automatically closes stale companion windows from earlier ports, deduplicates extra windows during window placement, suppresses Chromium's crash-restore bubble on isolated profiles, and extends cold-launch pinning timeouts on Windows.

### v1.13.0
- **One-click auto-following mini companion window**: Pop out a compact always-on-top mini window (`↗ Mini Window` in the top bar or `agy-dart popout`) that automatically follows whichever Antigravity chat you switch to or message across windows—showing live context usage, prompt-cache TTL countdown, quick keepalive controls, and 1-click **Copy Handoff Prompt** / **Copy Live Brief** buttons without keeping the full sidebar open.
- **No more false `0 tok` context drops**: Filters out background `agy` CLI headless sessions and delayed subagent classifications from auto-follow, adds a transient read grace window against Windows mid-write file locks, and eliminates `0%` flashes during chat switches.
- **Memory Bank pruning, smarter log folding & harness hardening**: Added deterministic `agy-dart memory prune` with repeated-pitfall folding, improved repetitive CLI log/stack-trace folding within the 8.8 KB cap, reserved-output watermark accounting for 1M-window models, tighter DeepSeek Harness compaction cache invalidation, and event-loop latency telemetry in `/api/doctor`.

### v1.12.1
- **Near-instant panel updates when switching windows**: Removed the blocking metadata lookup on panel reload and tightened window/workspace switch detection, eliminating the typical 2–3s delay when switching chats, changing projects, or refocusing the app.
- **Faster incremental rendering & smoother multi-window switching**: Dashboard cards now update as soon as each response arrives while stale in-flight requests from the previous window are canceled immediately, backed by an upgraded LRU cache to avoid redundant re-parsing and duplicate wakeup bursts.

### v1.12.0
- **Memory Bank health audit & safe cleanup (`agy-dart memory audit`)**: Quickly spot bloated topics, dead file paths, outdated notes, and near-duplicate entries, then write cleaned-up memory back safely with locking and automatic secret redaction—at zero Turn-0 token cost.
- **Cross-session retro audit (`agy-dart audit retro`)**: Locally scans your recent sessions in seconds to surface repeatedly broken files, recurring errors, user corrections, and cache habits, with ready-to-use rule suggestions and optional offline HTML reports.

### v1.11.0
- **Cross-window Markdown Memory Bank (off by default)**: Automatically distills key decisions, bug root causes, and session progress into plain redacted Markdown on stop/handoff—searchable on demand in new windows with zero LLM calls and zero startup token overhead.
- **One-way remote Watchdog alerts (off by default)**: Push stall, safety-burn, high-context, or keepalive alerts to Webhook, Telegram, Feishu, DingTalk, Bark, or ntfy. Sends metadata only (never code or chat text) and can be configured and tested right in the Sidecar panel.
- **Preserve mid-chat rules across handoffs**: Hard constraints you mention mid-conversation are carried over verbatim into Handoff Briefs so `/compact` or fresh windows don't drop them.
- **Auto-trim medium non-code file reads (off by default)**: Optionally rewrites unbounded reads on medium docs/configs into a safe opening window in place, saving an extra block-and-retry round-trip.
- **Safety Monitor tips & search shortcut**: Added practical tips for avoiding heavy background safety reviews and a quick `contextLines` hint to save search-then-read round-trips.

### v1.10.7
- **Full `.antigravityignore` support**: Startup snapshots, hotspot scans, and batch search now all respect `.antigravityignore` so archived or ignored folders stay out of context.
- **Fixed Windows quote handling in `run_checks`**: Commands with tricky quotes or newlines launch directly instead of going through `cmd.exe`, preventing broken quoting.
- **Fewer PowerShell false blocks**: Common summary pipes (`Measure-Object`, `Group-Object`) and loop variables are no longer misflagged as unbounded log dumps.

### v1.10.6
- **Leaner default install**: Moved offline quota auditing back to `--with-devtools` to keep default installs slim while keeping all thinking-cost diagnostics and alerts intact.

### v1.10.5
- **Thinking-token cost breakdown (`agy-dart audit quota`)**: Separates thinking tokens/cost and adds a per-model average cost table so you can spot whether leaving high-reasoning modes on is draining quota.
- **High-reasoning burn reminder**: Shows a one-time UI-only heads-up when a session spends heavily on thinking tokens, without touching prompt context.

### v1.10.4
- **Fixed stuck red test banners**: Re-running checks with different runtimes or running read-only commands like `git status` no longer leaves old failures stuck in red—only real test/build failures stay flagged.
- **Side panel follows workspace switches cleanly**: Switching projects or opening a new chat now unbinds the previous session and follows the active workspace automatically.

### v1.10.3
- **Offline quota audit CLI (`agy-dart audit quota`)**: Breaks down where your quota went across Gemini and Claude/GPT pools, flags any custom-agent 4× multiplier usage, and separates background safety reviews.
- **Auto-exit when Antigravity closes**: The background Sidecar process now exits cleanly after the host closes instead of lingering in memory (waiting briefly if an update or warm-up is in flight).

### v1.10.2
- **Short-gap cache-drop guard**: Detects when the server repeatedly drops cache after very short gaps, shows a clear hint in the panel, and pauses automatic warm-ups so they don't waste tokens (manual **Warm 1×** still works).

### v1.10.1
- **Removed bundled custom agents to avoid 4× quota charges**: Removed the built-in custom subagents so newer Antigravity versions never trigger 4× custom-agent billing; use the main chat or built-in `self` / `research` instead.
- **4× custom-agent check in `cache-audit`**: Automatically scans workspace and global folders for active custom agents that could trigger 4× quota burn.

### v1.10.0
- **Snappier hooks & one-click database compaction**: Sped up hook and history lookups, and added a lossless **Compact DB** button (plus automatic idle cleanup) to reclaim SQLite space without deleting any records.
- **Smoother panel UX**: Fixed resize jank and cramped narrow toolbars, added config/env override badges on core toggles, and modularized the backend and UI code.
- **Single-project cache audits**: Added `--workspace-only` to `cache-audit` so you can inspect one project without noise from unrelated global plugins.

### v1.9.4
- **Full security & reliability hardening**: Resolved all 23 findings from a full audit—safer Codex/DSH install & uninstall, SHA-256-verified self-updates with automatic rollback, preserved tail error messages on huge logs, and much lighter idle config checks.
- **Dashboard & card fixes**: Cleared stale read cache on cancelled reads, prevented out-of-order search results from overwriting newer ones, and improved dark-mode placeholder contrast.

### v1.9.3
- **Catppuccin Mocha dark theme (thanks `@Ansg2022` in #8)**: Added a full dark theme to the Sidecar panel with system-preference sync, left-click Light/Dark toggle, right-click reset, and zero white flash on load.
- **Quick-jump topbar**: Added a sticky section jump bar at the top of the panel that wraps cleanly in narrow sidebars.

Older releases are archived in [CHANGELOG-archive.md](./CHANGELOG-archive.md).
