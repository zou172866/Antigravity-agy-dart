<div align="center">

**English** · [简体中文](README.zh-CN.md)　|　[Install](#how-to-install) · [Changelog](CHANGELOG.md)

<h1><img src="assets/hero.webp" alt="agy-dart · Find the right lines. Save context for code. A robot holds a target with a dart in the bullseye." width="100%" /></h1>

**Why make your AI read thousands of log lines to find one error?**<br />
agy-dart filters logs locally and reads code by line range, leaving your AI coding agent more context for the fix.

**Install for**　[Antigravity](#how-to-install) · [Codex](#openai-codex) · [Claude Code](#using-with-other-ai-tools-cli) · [DeepSeek Harness](#using-with-other-ai-tools-cli)

[![GitHub Stars](https://img.shields.io/github/stars/zou172866/Antigravity-agy-dart?style=flat&label=Stars&labelColor=141414&color=FFC900)](https://github.com/zou172866/Antigravity-agy-dart/stargazers) [![Clones](https://img.shields.io/endpoint?url=https://raw.githubusercontent.com/zou172866/repo-traffic-archive/main/badges/Antigravity-agy-dart.json)](https://github.com/zou172866/repo-traffic-archive) [![Glama MCP](https://glama.ai/mcp/servers/zou172866/Antigravity-agy-dart/badges/score.svg)](https://glama.ai/mcp/servers/zou172866/Antigravity-agy-dart) [![Join our Telegram group](https://img.shields.io/badge/Telegram-087FB9?logo=telegram&logoColor=white)](https://t.me/+dAuPPgKky0FmMDg1)<br />
If agy-dart helped you spot a clue, give it a **Star**.

</div>

## Two warnings, 60,000 lines apart

In [this synthetic build test from 1.x](https://github.com/zou172866/Antigravity-agy-dart/blob/6e1d2aa69976d49b6df8445d20c0abbc8e4da302/tests/v1.6-fast-hardening.test.mjs#L1145-L1170), `run_checks` from `agy-dart_fast` returns **a single copy** of the repeated build message. Your agent still sees the early codec warning, the late schema warning and the final status.

```text
warning: EARLY_CODEC_FALLBACK
compiled asset manifest
warning: LATE_SCHEMA_MISMATCH
audit finished
```

The **354 bytes** in the banner come from the 1.x test. On Windows, the [Go version](https://github.com/zou172866/Antigravity-agy-dart/tree/e9239e94a2e8157b9a39ea7507c7b8496e34b308) processed the same **1,440,075 bytes** of logs and returned **425 bytes**, including the JSON-RPC envelope and an ID for retrieving the original log. These figures cover one tool call. Token usage and cost for a whole conversation depend on the model and task.

<details>
<summary>Run the example locally</summary>

Save the following as `check.cjs` in an empty directory. This example uses Node.js to generate the test log. The Go plugin runs without Node.js.

```js
console.log("warning: EARLY_CODEC_FALLBACK");
process.stdout.write("compiled asset manifest\n".repeat(60000));
console.log("warning: LATE_SCHEMA_MISMATCH");
console.log("audit finished");
```

With `agy-dart` and `node` on your PATH, run this in the same directory in PowerShell or Bash. Look for the four lines above in the reply. Timing and archive ID lengths can change the exact byte count.

```sh
echo '{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"run_checks","arguments":{"commands":["node check.cjs"]}}}' | agy-dart mcp fast
```

</details>

## How to Install

[Compare agents](#supported-agents) · [MCP tools](#mcp-tools--permissions) · [Settings](#settings) · [Updates](#how-to-update) · [Sponsors](#sponsors--support) · [Community](#community--custom-workflows)

Each release is a **single pure-Go download** (`CGO_ENABLED=0`) with SQLite FTS5 (Porter + Trigram). The installer places a lightweight MCP launcher beside the main executable so conversations can share a local background process. Building from source requires **Go 1.27.1+**. The installed plugin does not require Node.js.

> **Go v2.0.15 is the latest release** for Windows, macOS and Linux on x64 / ARM64. Standard global and project installs managed by a 1.x panel that reads the `main` update manifest (v1.14.0 onward) can still upgrade automatically via v1.22.19 → Go v2.0.12 (and existing v1.22.18 panels upgrade manually to Go v2.0.12), or install v2.0.15 directly with the commands below. [Downloads, migration and rollback](https://github.com/zou172866/Antigravity-agy-dart/releases/tag/v2.0.15)
>
> Back up the plugin and `~/.agy-dart` first. Quit the host before using the commands below. They replace the global copy and may sync existing GEMINI_HOME and T3 profiles. To try it in a single project, download the binary and run `install --project` in that directory.

Run the installer again to deploy the launcher. Antigravity keeps separate `fast` and `context` entries by default. Use `install --mcp-topology unified` for a single entry, or `install --mcp-topology split` to switch back.

### Option 1: One-line terminal install (no clone needed)

**Windows (PowerShell):**

```powershell
irm https://raw.githubusercontent.com/zou172866/Antigravity-agy-dart/v2.0.15/install.ps1 | iex
```

**macOS / Linux:**

```bash
curl -fsSL https://raw.githubusercontent.com/zou172866/Antigravity-agy-dart/v2.0.15/install.sh | sh
```

### Option 2: Let Antigravity install it

Send this to Antigravity:

```text
Download the binary for this system from https://github.com/zou172866/Antigravity-agy-dart/releases/tag/v2.0.15, verify it against SHA256SUMS.txt, run install --project only in this project and check the installed manifest version.
```

### Option 3: Clone & install with custom flags

```powershell
git clone --branch v2.0.15 --depth 1 https://github.com/zou172866/Antigravity-agy-dart.git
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

### OpenAI Codex

The standalone [GTP-dart plugin](gtp-dart/README.md#english) has its own MCP server. To use `run_checks` in Codex, choose the [`--target codex` command](#using-with-other-ai-tools-cli) below.

[Download GTP-dart 0.1.0 with the classic Windows island (ZIP)](https://raw.githubusercontent.com/zou172866/Antigravity-agy-dart/main/gtp-dart/GTP-dart-0.1.0-classic-island.zip) · [SHA-256](gtp-dart/GTP-dart-0.1.0-classic-island.zip.sha256)

## Using with Other AI Tools (CLI)

[Download or build the Go binary](#how-to-install), then choose one install command for your tool. If `agy-dart` is outside your PATH, use the full path to the executable. The installer saves a restore record in `~/.agy-dart/` for uninstall.

```bash
agy-dart install                        # Install for Antigravity (default)
agy-dart install --target dsh           # Install for DeepSeek Harness (optional --profile <name> or --mcp-only)
agy-dart install --target claude        # Install for Claude Code
agy-dart install --target codex         # Install for Codex
agy-dart install --target opencode      # OpenCode V2 (add --mcp-only to skip the plugin)
agy-dart install --bin-shim             # Opt-in PATH shim in ~/.local/bin (override with --bin-shim-dir <dir>)
agy-dart uninstall --bin-shim           # Uninstall the plugin and also remove agy-dart-managed PATH shims
```

<details>
<summary>MCP configuration, CLI tools and diagnostics</summary>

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

</details>

## Supported Agents

| Agent | Integration | What you get |
| :--- | :--- | :--- |
| [**Google Antigravity**](#how-to-install) | Native plugin | 5 hooks, 12 MCP tools, a live dashboard, a floating Dynamic Island, quota monitoring and session recovery |
| [**OpenAI Codex**](#openai-codex) | [GTP-dart](gtp-dart/README.md) or [CLI](#using-with-other-ai-tools-cli) | The standalone plugin adds local log search, thread-specific checkpoints and an optional read-only Windows display |
| [**Claude Code**](#using-with-other-ai-tools-cli) | `--target claude` | The `fast` and `context` MCP servers, with restore records for uninstall |
| [**DeepSeek Harness**](#using-with-other-ai-tools-cli) | `--target dsh` | Session-aware search and optional MCP-only installation |
| [**OpenCode**](#using-with-other-ai-tools-cli) | `--target opencode` | MCP tools and a plugin for session-aware search and command output filtering |

## What It Solves

In **Antigravity**, you can keep working in the same chat while agy-dart handles the following tasks.

- **Read less output.** Batch searches, read specific line ranges and check several edits together. Search indexed logs locally when you need more detail.
- **Watch the cache.** The side panel shows the expiry countdown and the last 15 turns of cache activity. Automatic keepalive is opt-in.
- **Pick up after a break.** Review changed files and unresolved checks after `/compact`, or copy a handoff into a new chat if the current one stalls.
- **Track quota use.** Spot repeated background reviews in local logs and block empty idle notifications while letting task results through.

<details>
<summary>How the Antigravity plugin works</summary>

### 1. Combine small steps into fewer turns
When the AI needs to search several terms, it runs them in one batch; when it edits multiple files, it edits them together and runs checks in the same step instead of resending your entire chat history turn after turn.

For a single-file text or regex search, set `path` to the file. If `batch_search` returns a `[Resume]` cursor, copy it into `queries[i].cursor` to continue. Restart the search if the file changes. An explicit glob such as `dist/**/*.js` includes generated files unless project ignore rules exclude them.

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
8. **Usage breakdown & inline diagnostic cards**: Inspect how much context goes to file reads, terminal output, or subagents, view 15-turn cache trends, see interactive inline cards when running `ctx_stats` / `ctx_doctor` (with one-click jump pills to open the side panel on Antigravity `v2.35.1+`), or replay past chats via CLI to estimate cache hits and warming cost.
9. **Plays nicely with your Skills + Cache & Quota Audits**: Your Skills handle workflows while `agy-dart` quietly guards file reads, trims logs, and watches cache underneath; run `agy-dart audit cache --no-live` or `agy-dart audit quota` to inspect cache status and quota pools.

</details>

<details>
<summary>Architecture and engineering checks</summary>

[![CI](https://github.com/zou172866/Antigravity-agy-dart/actions/workflows/ci.yml/badge.svg?branch=next%2Fgo-v2)](https://github.com/zou172866/Antigravity-agy-dart/actions/workflows/ci.yml)
[![License: MIT](https://img.shields.io/badge/License-MIT-98F5FF.svg)](LICENSE)
[![Security Policy](https://img.shields.io/badge/Security-Policy-818cf8.svg)](SECURITY.md)
[![Go 1.27.1+ Pure Go](https://img.shields.io/badge/Go-1.27.1%2B_Pure_Go-00ADD8.svg)](go.mod)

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

[Engineering brief](AI_REVIEW_BRIEF.md) · [Security](SECURITY.md) · [Third-party notices](THIRD_PARTY_NOTICES.md)

</details>

## MCP Tools & Permissions

Default `fast-eager` mode loads the 4 high-frequency `agy-dart_fast` tools upfront and lazy-loads the 8 `agy-dart_context` tools on demand.

| Server | Tool | Purpose |
| :--- | :--- | :--- |
| **`agy-dart_fast`** | `batch_search` | Batch text, regex, symbol, related, glob and Git searches in one bounded response |
| **`agy-dart_fast`** | `apply_edits` | Apply edits across files and optionally run a verification command |
| **`agy-dart_fast`** | `read_slices` | Read bounded line ranges or line-numbered code outlines without dumping whole files |
| **`agy-dart_fast`** | `run_checks` | Run short local checks/tests with smart noise trimming and error preservation |
| **`agy-dart_context`** | `ctx_execute` | Run short local scripts with a filtered environment to summarize huge logs, JSON, or CSVs before returning to chat |
| **`agy-dart_context`** | `ctx_index` / `ctx_search` | Index long docs, logs, or URLs (with SSRF DNS pinning & secret redaction) into SQLite FTS5 and retrieve matching snippets |
| **`agy-dart_context`** | `ctx_batch` | Combine multiple local index/search/stats lookups into one call |
| **`agy-dart_context`** | `ctx_resume` | Restore post-compaction checkpoints, modified files, unresolved failures, and user constraints |
| **`agy-dart_context`** | `ctx_stats` / `ctx_doctor` / `ctx_purge` | Inspect token/cache breakdown, diagnose install health, or purge local session indexes |

## How to Update

### Codex and DeepSeek Harness

**Starting with Go v2.0.10, Codex and DSH update automatically by default.** For the first upgrade, run your original `install --target codex` or `install --target dsh` command with the new binary, keeping any `--profile` or `--mcp-only` options. Back up DSH 1.x settings and installation records before migrating. For standalone Codex with `agy-dart-codex/bin/` and a sibling `profile`, replace the executable once and keep the command and private profile.

**To turn off updates**, set `"autoUpdateInstall": false` in the DART process's `~/.agy-dart/config.json`, keeping other settings. Standalone Codex uses `agy-dart-codex/profile/.agy-dart/config.json`. You can also set `AGY_DART_AUTO_UPDATE_INSTALL=0` in the process environment or disable `autoUpdateCheck`. Existing opt-outs still apply. The Antigravity dashboard switch is independent.

The shared daemon, `mcp context` and `mcp unified` check in the background at startup and every 30 minutes thereafter. Only newer stable releases for the same major version and platform qualify. Both the signature and file digest must match. Managed installs update the shared executable, launcher and existing DSH adapter together. Other clients using that executable will also use the new version. Standalone Codex updates its executable in place. Host settings, skills and databases stay intact.

Check `.agy-dart/mcp-update.json` under the same home directory for the last result. After `updated`, finish your session, let the previous process exit and restart the host. Failed downloads retry on the next cycle. If you edited managed runtime files, preserve your changes and update manually.

### Antigravity

On Go v2.0.7, select **Check Update** and **Update Now** in the side panel. Restart Antigravity after installation. The update keeps your read mode and tool loading settings.

The built-in dashboards in Go v2.0.1 through v2.0.6 still read the legacy feed. Download the matching `agy-dart-upgrade-*` helper from [v2.0.15](https://github.com/zou172866/Antigravity-agy-dart/releases/tag/v2.0.15). Run it in a terminal for a global install or add `--project` from the project root. Check the target path, open the printed local address and choose **Check Update** and **Update Now**. Restart the host. Future updates can use the built-in dashboard.

Before updating the Go plugin, back up the plugin directory and `~/.agy-dart`, then quit the host. For a global installation, rerun the [one-line installer](#how-to-install). For a single project, use the new binary to run `install --project` from the project root. For other tools, keep the original [`--target` option](#using-with-other-ai-tools-cli). Restart the host after updating.

- **Manual updates from 1.x** · If you only check for updates, select **Check Update** and **Update Now**. If you get v1.22.18 or v1.22.19 first, restart Antigravity and repeat for Go v2.0.12. Keep the panel open while it downloads and verifies the binary, then restart Antigravity. Reopen the panel to retry a failed download. For versions before v1.14.0, custom paths, secondary copies or panels that cannot read the `main` manifest, [install Go manually](https://github.com/zou172866/Antigravity-agy-dart/releases/tag/v2.0.15).
- **Rollback** · Turn off automatic installation first to prevent another upgrade. Then uninstall Go and reinstall [v1.22.17](https://github.com/zou172866/Antigravity-agy-dart/releases/tag/v1.22.17).

## Settings

Everyday switches live right in the **agy-dart Context** side panel:

- **Auto-Keepalive (off by default)**: Turn it on for the current chat in the panel, or click **Warm 1×** next to the countdown anytime for a single manual ping. Use **Global Warm** to set the default count and schedule (**Auto**, **Fixed 4 / 9 / 15 min**, or **Custom 1–60 min**). Turning warming off for a chat also silences its expiry and limit alerts.
  > Note: Each warm-up asks the model for a short `OK` reply and uses input tokens (or the full conversation if the cache already expired).
- **Desktop alerts (off by default)**: Cache expiry, stalled-chat alerts, and background quota burn alerts (**Burn Alert: OFF/ON**) all start off and can be toggled individually.
- **Other panel controls**: Pause protection, clear old local data, and adjust file-size limits directly in the panel.
- **Task logs.** With `stallWatchdog` enabled, the open panel checks the selected chat's log sizes and modification times at most once every 10 seconds. It warns when a changing log reaches 5 MiB and escalates at 10 MiB after two consecutive changes. Set `watchdogTaskLogWarnBytes` and `watchdogTaskLogCriticalBytes` in `~/.agy-dart/config.json` to adjust the thresholds. Set both to zero to disable these checks.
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

### Moving workspace memories from the JS version

The Go version stores memories in `.agy-dart/memory` under the workspace by default. Open the dashboard for that session. If it finds notes in the old `~/.agy-dart/memory/<slug>-<hash>` directory, check both paths and select **Migrate memories**. The dashboard copies and verifies the notes and keeps the original directory as a backup. If the destination already contains files, review and merge them manually to avoid overwriting notes.

An explicit `memoryDir` takes precedence and disables the default migration prompt. Relative paths must stay inside the workspace, `~/` starts at your home directory, and local absolute paths are supported. Migration leaves the `memoryBank` setting unchanged. It is off by default.

### Background idle wake-ups

The default `idleWakeupGuard: "block"` ends a primary turn before inference when its transcript contains only the host's background-idle notice after the last response. User input, task completions, unfamiliar notifications and incomplete transcripts pass through. Choose `observe` to count matches or `off` to disable the guard. A repeat within `idleWakeupSpinCooldownSec` (default 300, range 60–1800) passes through. Set `idleWakeupDesktopNotify: true` for a local notification on a block.

Native `run_command` calls with an explicit `NotificationTimeoutSeconds` of at least `daemonAutoPromoteMinTimeoutSec` (default 1800) receive `IsDaemon: true` after command inspection. An explicit daemon choice takes precedence. Set the threshold to 0 to disable promotion.

Set these keys in `~/.agy-dart/config.json` or use `AGY_DART_IDLE_WAKEUP_GUARD`, `AGY_DART_IDLE_WAKEUP_SPIN_COOLDOWN_SEC`, `AGY_DART_IDLE_WAKEUP_DESKTOP_NOTIFY` and `AGY_DART_DAEMON_AUTO_PROMOTE_MIN_TIMEOUT_SEC`. `AGY_DART_DISABLE_IDLE_WAKEUP_GUARD=1` overrides the mode. The Sidecar, `ctx_stats` and `ctx_doctor` expose guard counts and transcript-based usage. Saved tokens and USD estimate the cost of rereading the last known context. Actual quota usage depends on the host.

### `ctx_execute` Environment Allowlist (`execEnvAllowlist`)

By default, `ctx_execute` runs child processes with a credential-stripped environment (only standard runtime/toolchain variables plus `LC_*` are inherited; sensitive keys like `*API_KEY*`, `*TOKEN*`, `*SECRET*`, `*PASSWORD*`, cloud credentials, and proxy URLs with embedded credentials are stripped). To pass additional non-sensitive variables to `ctx_execute` scripts, set `execEnvAllowlist` in `~/.agy-dart/config.json` (array of variable names) or `AGY_DART_EXEC_ENV_ALLOWLIST` (comma/semicolon/whitespace-separated names; up to 64 valid names, sensitive names are still stripped).

Repo-local configs (`.agy-dart/config.json` or `.agents/agy-dart.json`) are strictly **tighten-only** and reject `execEnvAllowlist` so an untrusted repository cannot expose extra host environment variables.

## Changelog

[v2.0.15 release notes](https://github.com/zou172866/Antigravity-agy-dart/releases/tag/v2.0.15) · Restores the default 6 exempt file categories (and reset behavior); persists and echoes all three desktop notification toggles (watchdog, TTL, safety burn alert) independently; supports RFC 5180 IPv6 Fake-IP (`2001:2::/48`) under `AllowFakeIP`; clamps keepalive popovers inside narrow sidebars and stops defaulting popouts to English; prevents no-workspace primary chats from being mislabeled as subagents (with automatic self-healing); and enforces Go popout singleton locking with child-exit state synchronization.

[v2.0.14 release notes](https://github.com/zou172866/Antigravity-agy-dart/releases/tag/v2.0.14) · Automatically resets exhausted TTL keepalive counts on real new user turns (#66); restores custom keepalive count (1–20) and interval (1–60m) controls across global and per-conversation menus while preserving non-minute intervals and guarding stale drafts (#65); syncs saved Chinese/English language settings to popout windows and localizes the pin button (#65); and trims redundant CI checks on unrelated PRs (#60).

[v2.0.13 release notes](https://github.com/zou172866/Antigravity-agy-dart/releases/tag/v2.0.13) · Hardens shell command inspection with an AST-based POSIX/Bash parser and fail-closed hook recovery, consolidates duplicated parsers and DSH YAML handling with pure-MIT libraries, enforces full-module architecture/license/conformance gates, and introduces opt-in SQLite schema 157 external-content FTS5 with atomic offline migration/rollback while keeping schema 156 default compatibility.

[v2.0.12 release notes](https://github.com/zou172866/Antigravity-agy-dart/releases/tag/v2.0.12) · Fixes missing KV-cache dashboard KPIs and per-conversation savings attribution (#62), persists handoff greetings across restarts with legacy Node compatibility, and aligns copied `/compact` commands across the dashboard and Windows Dynamic Island (#61).

[v2.0.11 release notes](https://github.com/zou172866/Antigravity-agy-dart/releases/tag/v2.0.11) · After compaction, conflicting task records now prompt a check of the original plan. Search results have more accurate line ranges, and text previews preserve complete UTF-8 characters.

[v2.0.10 release notes](https://github.com/zou172866/Antigravity-agy-dart/releases/tag/v2.0.10) · Codex and DSH now update in the background by default. You can opt out. This release also fixes migration for DSH profiles with an indented closing comment.

See [CHANGELOG.md](./CHANGELOG.md) for full release history (Chinese: [CHANGELOG.zh-CN.md](./CHANGELOG.zh-CN.md)).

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

- [**Join the agy-dart group on Telegram**](https://t.me/+dAuPPgKky0FmMDg1) to ask about setup and share tips for saving context.
- Open a [GitHub issue](https://github.com/zou172866/Antigravity-agy-dart/issues) for bugs, compatibility reports or benchmarks.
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
