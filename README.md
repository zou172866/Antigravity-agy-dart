<div align="center">

[简体中文](README.zh-CN.md) · **English**

<img src="assets/logo.svg" alt="agy-dart logo" width="80" />

# agy-dart

**Google Antigravity plugin — Save tokens · Improve cache hits · Keep cache warm on demand · Catch silent background quota burn · Rescue stalled chats**

Zero extra dependencies · Works automatically in the background · Built-in right-sidebar dashboard

[![License: MIT](https://img.shields.io/badge/License-MIT-10b981.svg)](LICENSE)
[![Go 1.27.1+ Pure Go](https://img.shields.io/badge/Go-1.27.1%2B_Pure_Go-00ADD8.svg)](go.mod)
[![Security Policy](https://img.shields.io/badge/Security-Policy-818cf8.svg)](SECURITY.md)
[![Glama MCP](https://glama.ai/mcp/servers/zou172866/Antigravity-agy-dart/badges/score.svg)](https://glama.ai/mcp/servers/zou172866/Antigravity-agy-dart)
[![Clones](https://img.shields.io/endpoint?url=https://raw.githubusercontent.com/zou172866/repo-traffic-archive/main/badges/Antigravity-agy-dart.json)](https://github.com/zou172866/repo-traffic-archive)
[![Sponsor](https://img.shields.io/badge/Sponsor-❤_Support-ec4899.svg)](#sponsors--support)
[![QQ Group](https://img.shields.io/badge/QQ_Group-1131633447-12B7F5.svg)](#community--custom-workflows)
[![Contact](https://img.shields.io/badge/Custom_MCP_&_Consulting-mr.prj%40qq.com-07c160.svg)](#community--custom-workflows)

[How to Install](#how-to-install) · [Sponsors](#sponsors--support) · [Community & Consulting](#community--custom-workflows) · [Pair with agy-cmd](https://github.com/zou172866/Antigravity-agy-cmd) · [Changelog](#changelog) · [Security](SECURITY.md) · [Third-Party Notices](THIRD_PARTY_NOTICES.md)

</div>

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/architecture-dark.svg" />
    <source media="(prefers-color-scheme: light)" srcset="assets/architecture-light.svg" />
    <img alt="agy-dart architecture" src="assets/architecture-dark.svg" width="860" />
  </picture>
</p>

<p align="center">
  <img alt="Before vs With agy-dart comparison" src="assets/demo-comparison.svg" width="860" />
</p>

---

## What does this plugin do?

`agy-dart` is a token-saving, cache-watching, and session-rescue plugin built for **Google Antigravity** (also supports DeepSeek Harness, Claude Code, and Codex via `--target`).

Once installed, it runs quietly in the background — **no new commands to memorize, just chat and code as usual**:

### 1. Combine small steps into fewer turns
When the AI needs to search several terms, it runs them in one batch; when it edits multiple files, it edits them together and runs checks in the same step instead of resending your entire chat history turn after turn.

### 2. Block noisy output & read large files smartly
If a test run dumps 3,000 lines of logs, the plugin passes only the key failure lines to the AI (e.g., line 42 failed, the other 199 passed) and keeps the full log locally for lookup. On huge code files, it hands over a line-numbered outline first so the AI reads only the lines it needs.

### 3. Monitor cache & keep it warm on demand
The plugin keeps the controllable start of each request steady and cuts down repeated reads of unchanged files; actual cache hit rates still depend on how Antigravity builds requests and how the backend caches them (if you use a dynamic rotating proxy, pinning a single exit node is a useful controlled check). Automatic warming and expiry desktop alerts start off; once enabled, the default limit is 1 warm-up per chat until your next message, and both the count and interval can be changed in the panel.

### 4. Right-sidebar dashboard & crash/hang rescue
See at a glance how much context space is left, how many minutes until cache expiry, and how much noise has been blocked. With multiple project windows open, if a background chat runs low on context or gets stuck spinning with zero output, a desktop alert names that project and chat — click it to jump right there. If a chat stalls or hits the limit, copy a progress summary in one click and continue in a fresh chat.

### 5. Catch silent background quota burn (Safety Monitor)
Antigravity can occasionally re-review long chats in the background and quietly burn through your 5-hour quota or trigger 429 errors. The plugin watches local logs automatically (and keeps history even if a restart wipes the log): when everything is calm it stays collapsed to one quiet line; if a burn burst or quota cliff hits, the panel expands in plain language and gives you a one-click **Pack Progress & New Chat** button to stop the bleed.

### Other built-in features
1. **Keep your place after `/compact`**: Tracks modified files, latest test/build status, and saved reference IDs in the background so the AI picks right back up after compacting.
2. **Local search for long docs & web pages**: Saves multi-thousand-word docs or web pages locally by section and pulls only matching snippets by keyword.
3. **Filter huge logs & tables locally first**: On multi-MB logs, CSVs, or huge JSON dumps, the AI runs a quick local script to summarize (e.g., top 5 failing endpoints) and brings only the answer into chat; big JSON blobs automatically surface error rows.
4. **Workspace map on new chats**: Gives the AI a compact folder layout, script list, and core-file overview as soon as a new chat starts.
5. **Loop warnings**: Shows a UI-only note (never injected into model context) when the AI gets stuck in `edit → fail → revert → fail` cycles.
6. **Secret masking & sensitive-file protection**: Masks API keys and tokens in logs or web pages, blocks accidental reads of `.env` files when configured, and stops untrusted Git configs from running external commands.
7. **Keep tool replies under 8.8 KB**: Antigravity spills tool replies above ~10 KB into a temp file that costs an extra read turn; the plugin stays inside 8.8 KB and shifts leftover space from short passing checks to real error stack traces.
8. **Usage breakdown, inline diagnostic cards & one-click updates**: Inspect how much context goes to file reads, terminal output, or subagents, view 15-turn cache trends, see interactive inline cards when running `ctx_stats` / `ctx_doctor` (with one-click jump pills to open the side panel on Antigravity `v2.35.1+`), update right from the panel top bar, or replay past chats via CLI to estimate cache hits and warming cost.
9. **Plays nicely with your Skills + Cache & Quota Audits**: Your Skills handle workflows while `agy-dart` quietly guards file reads, trims logs, and watches cache underneath; run `agy-dart audit cache --no-live` or `agy-dart audit quota` to inspect cache status and quota pools.

> Antigravity updates frequently — click **Star** at the top right to follow compatibility updates.

---

## How to Install

Built as a **100% pure-Go (`CGO_ENABLED=0`) single binary** with an embedded SQLite FTS5 (Porter + Trigram) engine — zero Node.js runtime required. Requires **Go 1.27.1+** to build from source (or download a prebuilt binary from GitHub Releases).

> **Beta note**: `2.0.0-beta.1` is not tagged yet. Options 1–3 below pull from `main` once the pure-Go rewrite is merged; before that merge, build and install from your local pure-Go checkout with `./install.sh`, `.\install.ps1`, or `CGO_ENABLED=0 go build -ldflags="-s -w" -o agy-dart ./cmd/agy-dart`.

### Option 1: One-line terminal install (no clone needed)

**Windows (PowerShell):**

```powershell
irm https://raw.githubusercontent.com/zou172866/Antigravity-agy-dart/main/install.ps1 | iex
```

**macOS / Linux:**

```bash
curl -fsSL https://raw.githubusercontent.com/zou172866/Antigravity-agy-dart/main/install.sh | sh
```

### Option 2: Let Antigravity install it

Send this to Antigravity:

```text
Clone https://github.com/zou172866/Antigravity-agy-dart.git to a temp folder, build with `CGO_ENABLED=0 go build ./cmd/agy-dart`, run `agy-dart install`, and confirm `agy-dart doctor` passes.
```

### Option 3: Clone & install with custom flags

```powershell
git clone --depth 1 https://github.com/zou172866/Antigravity-agy-dart.git
cd Antigravity-agy-dart

# Windows PowerShell
.\install.ps1

# macOS / Linux
./install.sh
```

**Other commands:**

```bash
go build -ldflags="-s -w" -o agy-dart ./cmd/agy-dart
./agy-dart install                        # Global install (auto-syncs GEMINI_HOME & T3 ACP if present)
./agy-dart install --project              # Single-project install (run inside repo)
./agy-dart doctor                         # Check install health
./agy-dart uninstall                      # Uninstall
```

Restart or reload Antigravity after installing and open a new chat. Your own `rules/*.local.md` files are preserved across upgrades. If you previously installed standalone `agy-fast` or `antigravity-plugin-context-mode`, disable the old ones in your plugin list.

Saved document indexes and usage history live locally in `~/.agy-dart/context.db` and stay intact on uninstall. To clear the current chat's index before uninstalling, call `ctx_purge` (when the host omits a session ID, this clears unattributed data for the current workspace); pass `scope: "all"` to wipe all projects. Global uninstall also removes installer-tracked Gemini/T3 copies and lists any older untracked copies with a dedicated removal command instead of deleting blindly.

**Checking results after compaction.** A Git commit leaves failures open. In `ctx_resume`, check `unresolvedFailures` even if the latest test passed. Rerun failures in the same directory with the original file, shard, configuration and case-sensitive test name. Long commands show both ends and a short identifier between ellipses. Use the original command from the tool receipt to rerun. If an older clipped selector cannot be verified against the conversation, its failure stays open. Rerun any checks a previous version may have incorrectly marked as passed.

---

## Settings

Everyday switches live right in the **agy-dart Context** side panel:

- **Auto-Keepalive (off by default)**: Turn it on for the current chat in the panel, or click **Warm 1×** next to the countdown anytime for a single manual ping. Use **Global Warm** to set the default count and schedule (**Auto**, **Fixed 4 / 9 / 15 min**, or **Custom 1–60 min**). Turning warming off for a chat also silences its expiry and limit alerts.
  > Note: Each warm-up asks the model for a short `OK` reply and uses input tokens (or the full conversation if the cache already expired).
- **Desktop alerts (off by default)**: Cache expiry, stalled-chat alerts, and background quota burn alerts (**Burn Alert: OFF/ON**) all start off and can be toggled individually.
- **One-click & automatic updates (with multi-source / CN mirror fallback)**: Click **Check Update** / **Update Now** in the top bar anytime, toggle **Auto-Update: OFF/ON** (off by default) for silent same-major upgrades, or switch the top-bar update source (`Auto` / `Official` / `CN Mirror`) for static-manifest checks (short-cache mirrors / `jsDelivr` fallback / raw before GitHub API) and SHA-256-verified mirror downloads.
- **Other panel controls**: Pause protection, clear old local data, and adjust file-size limits directly in the panel.
- **Thinking-token burn alert (`~/.agy-dart/config.json` / `AGY_DART_*`)**: When opt-in `cacheWatchInlineAlerts` is enabled, `PreInvocation` emits a single-shot zero-prefix-pollution notice if a high-reasoning model's thinking tokens and cost share exceed thresholds (`thinkingBurnAlert`: `true` via `AGY_DART_THINKING_BURN_ALERT` / `AGY_DART_DISABLE_THINKING_BURN_ALERT`, `thinkingBurnMinTokens`: `30000` via `AGY_DART_THINKING_BURN_MIN_TOKENS`, `thinkingBurnMinCostSharePct`: `60` via `AGY_DART_THINKING_BURN_MIN_COST_SHARE_PCT`).
- **Mini companion window (`popoutBrowser`, Windows & macOS Native Dynamic Island + browser fallback)**: In `auto` mode, Windows x64 and ARM64 open the frameless Dynamic Island built into `agy-dart.exe` itself (`agy-dart island`: pure-Go Win32 + Direct2D + DirectWrite, nothing to download, no console window; a companion browser opens instead if the process cannot be started), featuring a hovering pill ↔ concentric rounded card with a horizontal context thermometer gauge and 16 synced themes — 8 palettes × Light/Dark; macOS launches a zero-dependency native `NSPanel + WKWebView` Dynamic Island (`popout-island-mac.js`) with collapsed-capsule ↔ expanded-card morphing, live always-on-top & Antigravity-only visibility (`hostOnly`), native `NSPasteboard` copy, live SSE 16-theme/comic-HUD/language sync, `flock` single-instance locking, parent-PID orphan cleanup, and early-crash fallback; Linux, native launch failures, or explicit browser modes fall back smoothly to Edge / Chrome / Brave / Chromium `--app=` or **Firefox** (isolated profile at `~/.agy-dart/popout-profile/firefox`). On Windows, it also queries `App Paths` in the registry to detect browsers installed on custom drives (D:/E:/etc.), and portable/custom executables can be configured via `"popoutBrowserPath"` in `~/.agy-dart/config.json` or `AGY_DART_POPOUT_BROWSER_PATH`. Values for `popoutBrowser` / `AGY_DART_POPOUT_BROWSER`: `auto` / `island` / `firefox` / `edge` / `chrome` / `brave` / `chromium` / `default` (or `agy-dart popout --browser`).

Preset read limits & tool-loading modes via CLI:

```bash
agy-dart mode host-45k              # Default: direct read up to 45 KB code / 128 KB patches, block >16 KB noisy logs
agy-dart mode balanced-16k          # Outline first above 16 KB
agy-dart mode fast-32k              # Raise normal file limit to 32 KB
agy-dart mode strict-8k             # Block above 8 KB
agy-dart mode no-read-hook          # Never block file reads, only trim noisy terminal output

agy-dart tool-loading fast-eager    # Default: 4 fast tools eager, 8 context tools lazy
agy-dart tool-loading lazy          # All 12 tools lazy-loaded
agy-dart tool-loading eager         # All 12 tools eager-loaded
```

<details>
<summary>Troubleshooting: <code>ide-tools</code> duplicate <code>/required</code> schema error</summary>

If Antigravity fails during toolbox initialization with `building toolbox: tool "mcp_ide-tools_mcp_agy-dart_fast_apply_edits" advertises an invalid parameter schema ... at '/required': items at 1 and 2 are equal`, the host's `ide-tools` bridge is duplicating `toolSummary` in `/required`. Switch to lazy loading and restart Antigravity:

```bash
agy-dart tool-loading lazy
```

(Or remove `"tools"` / `"eager": true` under `mcpServers.fast` in `~/.gemini/config/plugins/agy-dart/mcp_config.json` and restart. See [skills/agy-dart/references/error-playbook.md](skills/agy-dart/references/error-playbook.md) for diagnostics.)

</details>

---

### Background idle wake-ups

The default `idleWakeupGuard: "block"` ends a primary turn before inference when its transcript contains only the host's background-idle notice after the last response. User input, task completions, unfamiliar notifications and incomplete transcripts pass through. Choose `observe` to count matches or `off` to disable the guard. A repeat within `idleWakeupSpinCooldownSec` (default 300, range 60–1800) passes through. Set `idleWakeupDesktopNotify: true` for a local notification on a block.

Native `run_command` calls with an explicit `NotificationTimeoutSeconds` of at least `daemonAutoPromoteMinTimeoutSec` (default 1800) receive `IsDaemon: true` after command inspection. An explicit daemon choice takes precedence. Set the threshold to 0 to disable promotion.

Set these keys in `~/.agy-dart/config.json` or use `AGY_DART_IDLE_WAKEUP_GUARD`, `AGY_DART_IDLE_WAKEUP_SPIN_COOLDOWN_SEC`, `AGY_DART_IDLE_WAKEUP_DESKTOP_NOTIFY` and `AGY_DART_DAEMON_AUTO_PROMOTE_MIN_TIMEOUT_SEC`. `AGY_DART_DISABLE_IDLE_WAKEUP_GUARD=1` overrides the mode. The Sidecar, `ctx_stats` and `ctx_doctor` expose guard counts and transcript-based usage. Saved tokens and USD estimate the cost of rereading the last known context. Actual quota usage depends on the host.

### `ctx_execute` Environment Allowlist (`execEnvAllowlist`)

By default, `ctx_execute` runs child processes with a credential-stripped environment (only standard runtime/toolchain variables plus `LC_*` are inherited; sensitive keys like `*API_KEY*`, `*TOKEN*`, `*SECRET*`, `*PASSWORD*`, cloud credentials, and proxy URLs with embedded credentials are stripped). To pass additional non-sensitive variables to `ctx_execute` scripts, set `execEnvAllowlist` in `~/.agy-dart/config.json` (array of variable names) or `AGY_DART_EXEC_ENV_ALLOWLIST` (comma/semicolon/whitespace-separated names; up to 64 valid names, sensitive names are still stripped).

Repo-local configs (`.agy-dart/config.json` or `.agents/agy-dart.json`) are strictly **tighten-only** and reject `execEnvAllowlist` so an untrusted repository cannot expose extra host environment variables.

## Changelog

See [CHANGELOG.md](./CHANGELOG.md) for full release history (Chinese: [CHANGELOG.zh-CN.md](./CHANGELOG.zh-CN.md)).

## Using with Other AI Tools (CLI)

`agy-dart` installs for Antigravity by default and can also target other coding tools (saving a restore record in `~/.agy-dart/` so uninstalling cleanly puts your original config back):

```bash
agy-dart install                        # Install for Antigravity (default)
agy-dart install --target dsh           # Install for DeepSeek Harness (optional --profile <name> or --mcp-only)
agy-dart install --target claude        # Install for Claude Code
agy-dart install --target codex         # Install for Codex
agy-dart install --bin-shim             # Opt-in PATH shim in ~/.local/bin (override with --bin-shim-dir <dir>)
agy-dart uninstall --bin-shim           # Uninstall the plugin and also remove agy-dart-managed PATH shims
```

Portable MCP server & config options:

```bash
agy-dart mcp <fast|context|unified> --profile <full|readonly|minimal> --tools <list> --schema-compat <standard|minimal>
# Env fallbacks: AGY_DART_TOOLS, AGY_DART_SCHEMA_COMPAT
# When both --profile and --tools are set, --tools is validated against --profile (disallowed mutating tools fail under readonly).
# --schema-compat minimal strips JSON Schema range/additionalProperties keywords from tools/list.

agy-dart mcp-config --host <generic|claude|codex|cursor|agy> --server <unified|fast|context> [--profile ...] [--tools ...] [--schema-compat ...] [--rules|--rules-only]
```

Direct Swarm/Subagent CLI & handy utilities:

```bash
agy-dart swarm-brief                    # Print <1 KB worker/subagent CLI cheat sheet
agy-dart search <pattern> [--type text|regex|glob|symbol|git] [--path <dir>] [--glob <g>]
agy-dart slice <file:start-end> [--outline <file>]
agy-dart edit --path <file> --old <target> --new <repl> [--diff] [--dry-run] [--verify <cmd>]
agy-dart check "<cmd1>" ["<cmd2>"] [--fail-fast]
# All 4 direct CLI commands also accept --json, --json-b64, --from-file/--file, --stdin, --cwd, and --sandbox-tmp.

agy-dart dashboard                      # Open the live dashboard standalone in a browser
agy-dart audit cache --no-live          # Audit Prompt Cache config and workspace assets
agy-dart audit quota                    # Check quota pool status
agy-dart audit memory                   # Audit memory bank index and topics
agy-dart audit harness --workspace .    # Static ablation audit for outdated prompt/hook scaffolding
agy-dart audit retro --workspace .      # Bidirectional retro audit (ablation + skill candidates)
agy-dart audit prefix-budget --json     # Inspect Turn-0 prefix budget & SHA-256 tool fingerprints
agy-dart benchmark cache --local        # Replay recent local transcripts for cache hit metrics
agy-dart outline <file>                 # Print a file's function/class map with line numbers
```

---

<details>
<summary><strong>Developer Local Checks (for contributors)</strong></summary>

```bash
gofmt -l cmd internal embed.go embed_test.go       # Check Go formatting
CGO_ENABLED=0 go vet ./...                         # Static analysis
CGO_ENABLED=0 go test -count=1 ./...               # Run full pure-Go test suite
CGO_ENABLED=0 go build -ldflags="-s -w" ./cmd/agy-dart
./agy-dart audit prefix-budget --json              # Estimate Turn-0 prefix & tool schema fingerprints
./agy-dart audit cache --workspace . --no-live --json
```

</details>

---

## Companion Plugin: Pair with `agy-cmd`

While `agy-dart` protects your **token budget, KV cache, and 5-hour quota**, its zero-dependency companion plugin [**`agy-cmd`**](https://github.com/zou172866/Antigravity-agy-cmd) adds **scope-aware task routing, Stop-hook auto-retry on failing tests, fresh-perspective stuck recovery, and hard Plan Mode approval guards**. They are built to run side by side.

---

## Sponsors & Support

### Corporate Sponsors (Slots Open)

`agy-dart` reaches active **Google Antigravity, Claude Code, and Codex** power users and engineering leads who care deeply about token efficiency and agent reliability. Monthly logo & link placements are available in both English and Chinese READMEs:

| 🥇 Premier Partner (Open) | 🥈 Gold Sponsor (Open) | 🥈 Gold Sponsor (Open) |
| :---: | :---: | :---: |
| **[Place Your Brand Logo & Link Here](mailto:mr.prj@qq.com?subject=agy-dart%20Sponsor)**<br/><sub>Reach heavy AI coding developers</sub> | **[Slot Available · Inquire](mailto:mr.prj@qq.com?subject=agy-dart%20Sponsor)**<br/><sub>Featured in EN & ZH READMEs</sub> | **[Slot Available · Inquire](mailto:mr.prj@qq.com?subject=agy-dart%20Sponsor)**<br/><sub>Direct visibility to Agent builders</sub> |

> Sponsorship inquiries: [`mr.prj@qq.com`](mailto:mr.prj@qq.com) or WeChat `zhijianzhizou` (note `Sponsor`).

### Individual Support

`agy-dart` is independently maintained to keep pace with frequent Antigravity updates. If it saved your 5-hour quota or cut your token bills, feel free to buy the author a coffee:

<details>
<summary><strong>☕ Tip via WeChat Pay (QR Code)</strong></summary>
<br/>
<p align="left">
  <img src=".github/assets/wechat-tip.png" width="220" alt="WeChat Pay Tip QR Code" />
</p>
</details>

---

## Community & Custom Workflows

- **Developer Community (QQ Group & WeChat)**:
  - **QQ Group**: **`1131633447`** (direct join for AI coding efficiency & Agent workflow discussions);
  - **WeChat Group**: Add WeChat **`zhijianzhizou`** (note `Antigravity` or `agy`) for quota-saving tips, multi-agent setups, and release updates.
- **Custom MCP / Skills & Team Consulting**: Available for commercial engagements:
  1. **Team AI Coding Architecture**: Context optimization, guardrails, and quota cost governance across Google Antigravity, Claude Code, and Codex;
  2. **Custom MCP Servers & Production Skills**: Private internal tool integrations, anti-hallucination knowledge pipelines, and automated delivery workflows;
  3. **Advisory & Team Workshops**: Practical onboarding for engineering and content teams adopting agentic workflows.
  - **Business Contact**: [`mr.prj@qq.com`](mailto:mr.prj@qq.com) ｜ WeChat **`zhijianzhizou`** (note `Business`).

---

## Credits & License

[MIT License](LICENSE). Incorporates and adapts MIT-licensed code from [INK-Q/agy-fast](https://github.com/INK-Q/agy-fast) and [Domush/antigravity-plugin-context-mode](https://github.com/Domush/antigravity-plugin-context-mode); full third-party notices are in [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).

---

## Star History

<a href="https://www.star-history.com/?repos=zou172866%2FAntigravity-agy-dart&type=date&legend=top-left">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="https://api.star-history.com/image?repos=zou172866/antigravity-agy-dart&type=date&theme=dark&legend=top-left" />
    <source media="(prefers-color-scheme: light)" srcset="https://api.star-history.com/image?repos=zou172866/antigravity-agy-dart&type=date&legend=top-left" />
    <img alt="Star History Chart" src="https://api.star-history.com/image?repos=zou172866/antigravity-agy-dart&type=date&legend=top-left" />
  </picture>
</a>
