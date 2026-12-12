<div align="center">

[简体中文](README.zh-CN.md) · **English**

<img src="assets/logo.svg" alt="agy-dart logo" width="80" />

# agy-dart

**Google Antigravity plugin — Save tokens · Improve cache hits · Keep cache warm on demand · Catch silent background quota burn · Rescue stalled chats**

Zero extra dependencies · Works automatically in the background · Built-in right-sidebar dashboard

[![License: MIT](https://img.shields.io/badge/License-MIT-10b981.svg)](LICENSE)
[![Node.js 22.16+ (22.x) or 24+](https://img.shields.io/badge/Node.js-22.16%2B_(22.x)_or_24%2B-38bdf8.svg)](package.json)
[![Security Policy](https://img.shields.io/badge/Security-Policy-818cf8.svg)](SECURITY.md)
[![Glama MCP](https://glama.ai/mcp/servers/zou172866/Antigravity-agy-dart/badges/score.svg)](https://glama.ai/mcp/servers/zou172866/Antigravity-agy-dart)
[![Clones](https://img.shields.io/endpoint?url=https://raw.githubusercontent.com/zou172866/repo-traffic-archive/main/badges/Antigravity-agy-dart.json)](https://github.com/zou172866/repo-traffic-archive)
[![Sponsor](https://img.shields.io/badge/Sponsor-❤_Support-ec4899.svg)](#sponsors--support)
[![QQ Group](https://img.shields.io/badge/QQ_Group-1131633447-12B7F5.svg)](#community--custom-workflows)
[![Contact](https://img.shields.io/badge/Custom_MCP_&_Consulting-mr.prj%40qq.com-07c160.svg)](#community--custom-workflows)

[How to Install](#how-to-install) · [How to Update](#how-to-update) · [Sponsors](#sponsors--support) · [Community & Consulting](#community--custom-workflows) · [Pair with agy-cmd](https://github.com/zou172866/Antigravity-agy-cmd) · [Changelog](#changelog) · [Security](SECURITY.md) · [Third-Party Notices](THIRD_PARTY_NOTICES.md)

**Standalone Codex plugin** · [Download GTP-dart 0.1.0 with the classic Windows island (ZIP)](https://raw.githubusercontent.com/zou172866/Antigravity-agy-dart/main/gtp-dart/GTP-dart-0.1.0-classic-island.zip) · [Install and use](https://github.com/zou172866/Antigravity-agy-dart/tree/main/gtp-dart#english)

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

### 6. Native Dynamic Island & 16 Persistent Themes
Pop out a lightweight floating Dynamic Island anytime (zero-dependency native C++ app on Windows with ~29 ms cold start and ~5 MB RAM; native floating panel on macOS; smooth mini-browser fallback on Linux): stays tucked at the top of your screen as a compact pill, expands smoothly on hover or click to show context usage, cache timer, and quota without stealing focus, and can stay **Antigravity-only** by default. Comes with **16 synced themes** (**8 palettes** × Light/Dark, including Macaron, Sakura, Unit-00, Borderlands comic HUDs, Candy Window, and Classic) saved locally so restarts, cleanups, and updates never reset your look.

### 7. Block idle background wake-ups before they burn tokens
When Antigravity sends a background idle notice while your machine is unattended or waiting on a long command, `agy-dart` blocks that empty turn by default so your entire conversation isn't reread for nothing. Real user messages, finished tasks, and unknown notices always pass through, and very long-timeout commands are automatically promoted to daemon mode so they stop interrupting you.

### Other built-in features
1. **Keep your place across repeated `/compact` runs**: Tracks modified files, latest test/build status, saved reference IDs, per-file read/edit grants (including revocations), and earlier file reads/subagent reports so the AI picks right back up even after multiple compactions.
2. **Local search for long docs & web pages**: Saves multi-thousand-word docs or web pages locally by section and pulls only matching snippets by keyword.
3. **Filter huge logs & tables locally first**: On multi-MB logs, CSVs, or huge JSON dumps, the AI runs a quick local script to summarize (e.g., top 5 failing endpoints) and brings only the answer into chat; big JSON blobs automatically surface error rows.
4. **Workspace map on new chats**: Gives the AI a compact folder layout, script list, and core-file overview as soon as a new chat starts.
5. **Loop warnings**: Shows a UI-only note (never injected into model context) when the AI gets stuck in `edit → fail → revert → fail` cycles.
6. **Secret masking & sensitive-file protection**: Masks API keys and tokens in logs or web pages, blocks accidental reads of `.env` files when configured, and stops untrusted Git configs from running external commands.
7. **Keep tool replies under 8.8 KB**: Antigravity spills tool replies above ~10 KB into a temp file that costs an extra read turn; the plugin stays inside 8.8 KB and shifts leftover space from short passing checks to real error stack traces.
8. **Usage breakdown, inline diagnostic cards & one-click updates**: Inspect how much context goes to file reads, terminal output, or subagents, view 15-turn cache trends, see interactive inline cards when running `ctx_stats` / `ctx_doctor` (with one-click jump pills to open the side panel on Antigravity `v2.35.1+`), update right from the panel top bar, or replay past chats via CLI to estimate cache hits and warming cost.
9. **Plays nicely with your Skills + Skills & Quota Audits**: Your Skills handle workflows while `agy-dart` quietly guards file reads, trims logs, and watches cache underneath; run `node bin/agy-dart.mjs audit skills` to inspect Skill startup tax or `node bin/agy-dart.mjs audit quota` (with `--mark-gemini <pct>` / `--mark-claude-gpt <pct>` and `--calibrate-baseline`) to separate 1× work by model pool, thinking-token cost attribution & per-model breakdown (`modelBreakdown`), `#1890` 4× custom-agent calls, and `#1886` background reviews.

> Antigravity updates frequently — click **Star** at the top right to follow compatibility updates.

---

## How to Install

Requires **Node.js 22.16+ (22.x) or Node.js 24+**. Zero third-party packages — the installer checks that Node's built-in SQLite search engine (FTS5 with trigram) is ready.

### Option 1: One-line terminal install (no clone needed)

**Windows (PowerShell):**

```powershell
irm https://raw.githubusercontent.com/zou172866/Antigravity-agy-dart/v1.21.23/install.ps1 | iex
```

**macOS / Linux:**

```bash
curl -fsSL https://raw.githubusercontent.com/zou172866/Antigravity-agy-dart/v1.21.23/install.sh | sh
```

### Option 2: Let Antigravity install it

Send this to Antigravity:

```text
Clone tag v1.21.23 of https://github.com/zou172866/Antigravity-agy-dart.git to a temp folder, run `node scripts/install.mjs install` (add `--install-rg` on Windows if `rg` is missing), and confirm `doctor` passes.
```

### Option 3: Clone & install with custom flags

```powershell
git clone --branch v1.21.23 --depth 1 https://github.com/zou172866/Antigravity-agy-dart.git
cd Antigravity-agy-dart

# Windows PowerShell (optional -InstallRg auto-installs ripgrep)
.\install.ps1 -InstallRg

# macOS / Linux
./install.sh
```

**Other commands:**

```bash
node scripts/install.mjs install                        # Global install (auto-syncs GEMINI_HOME & T3 ACP if present)
node scripts/install.mjs install --project /repo/path   # Single-project install
node scripts/install.mjs doctor                         # Check install health
node scripts/install.mjs uninstall                      # Uninstall
```

Restart or reload Antigravity after installing and open a new chat. Your own `rules/*.local.md` files are preserved across upgrades. If you previously installed standalone `agy-fast` or `antigravity-plugin-context-mode`, disable the old ones in your plugin list.

Saved document indexes and usage history live locally in `~/.agy-dart/context.db` and stay intact on uninstall. To clear the current chat's index before uninstalling, call `ctx_purge` (when the host omits a session ID, this clears unattributed data for the current workspace); pass `scope: "all"` to wipe all projects. Global uninstall also removes installer-tracked Gemini/T3 copies and lists any older untracked copies with a dedicated removal command instead of deleting blindly.

---

## How to Update

Already using `agy-dart`? Pick either of the first two options — **no need to uninstall first**:

### Option 1: One-click update in the side panel (Recommended)
1. Open the **agy-dart Context** panel on the right, click **Check Update** in the top bar, and click **Update Now** when a newer release appears.
2. If GitHub is slow in your region, click **Auto / Official / CN Mirror** next to the update button to switch download mirrors.
3. Want hands-off upgrades? Toggle **Auto-Update: OFF/ON** (off by default) to install same-major releases silently in the background.
4. Every release manifest is verified with an Ed25519 signature and every package with SHA-256; failed updates roll back automatically.

### Option 2: Re-run the one-line install command
Simply run the latest PowerShell or Shell one-liner from [How to Install → Option 1](#option-1-one-line-terminal-install-no-clone-needed) again to upgrade in place, then reload Antigravity.

### Option 3: Special setups & fallbacks
- **Installed via `git clone`**: When a `.git` folder exists in the plugin directory, in-panel self-update disables itself so it never overwrites your working tree. Run `git pull` followed by `node scripts/install.mjs install`.
- **"No verified asset" or network error**: Re-run Option 2's one-liner or download the latest release directly from [GitHub Releases](https://github.com/zou172866/Antigravity-agy-dart/releases/latest).
- **Standalone `dashboard` / `popout` windows**: Servers launched manually with `node bin/agy-dart.mjs dashboard` or `popout` stay alive after updating files on disk so browser reloads don't hit `ERR_CONNECTION_REFUSED`; restart them whenever convenient to pick up the new version.

### Will updating wipe my settings or history?
**No.** Upgrading automatically preserves:
- Your settings and saved theme/palette (`~/.agy-dart/config.json` and `~/.agy-dart/context.db`);
- Local document indexes, usage history, and safety logs (`~/.agy-dart/context.db`);
- Custom `rules/*.local.md` files and your chosen tool-loading mode (`mcp_config.json`).
- **Windows Native Dynamic Island**: `~/.agy-dart/bin/agy-dart-island-win-x64.exe` updates itself automatically on next launch with SHA-256 + Ed25519 verification and atomic rollback (even while running).

---

## Settings

Everyday switches live right in the **agy-dart Context** side panel:

- **Auto-Keepalive (off by default)**: Turn it on for the current chat in the panel, or click **Warm 1×** next to the countdown anytime for a single manual ping. Use **Global Warm** to set the default count and schedule (**Auto**, **Fixed 4 / 9 / 15 min**, or **Custom 1–60 min**). Turning warming off for a chat also silences its expiry and limit alerts.
  > Note: Each warm-up asks the model for a short `OK` reply and uses input tokens (or the full conversation if the cache already expired).
- **Desktop alerts (off by default)**: Cache expiry, stalled-chat alerts, background quota burn alerts (**Burn Alert: OFF/ON**), and idle wake-up notifications all start off and can be toggled individually.
- **Native Dynamic Island & 16 synced themes**: Open **Appearance** in the panel header to switch Light / Dark / System mode and **8 palettes** (**16 synced themes** total, persisted across restarts and updates). Click the pop-out button to launch the native Windows `WinExe` or macOS Dynamic Island (or mini-browser fallback on Linux), with **Antigravity-only** visibility and optional auto-launch on startup.
- **Background idle wake-up guard (on by default)**: Automatically blocks empty host idle notifications before inference while letting user prompts and finished tasks through; view blocked counts and estimated savings in the panel, `ctx_stats`, and `ctx_doctor`.
- **Thinking-token burn alert**: When optional inline banners are enabled, shows a single non-intrusive warning if a high-reasoning model spends excessive thinking tokens and cost share.
- **Other panel controls**: Check/switch update sources, pause protection, clean up old local data, and adjust file-size read limits directly in the panel.

Preset read limits & tool-loading modes via CLI:

```bash
node scripts/install.mjs mode host-45k              # Default: direct read up to 45 KB code / 128 KB patches, block >16 KB noisy logs
node scripts/install.mjs mode balanced-16k          # Outline first above 16 KB
node scripts/install.mjs mode fast-32k              # Raise normal file limit to 32 KB
node scripts/install.mjs mode strict-8k             # Block above 8 KB
node scripts/install.mjs mode no-read-hook          # Never block file reads, only trim noisy terminal output

node scripts/install.mjs tool-loading fast-eager    # Default: 4 fast tools eager, 8 context tools lazy
node scripts/install.mjs tool-loading lazy          # All 12 tools lazy-loaded
node scripts/install.mjs tool-loading eager         # All 12 tools eager-loaded
```

<details>
<summary><strong>Advanced config keys & environment variables (<code>~/.agy-dart/config.json</code> / <code>AGY_DART_*</code>)</strong></summary>

- **Background idle wake-ups**:
  - `idleWakeupGuard` (`AGY_DART_IDLE_WAKEUP_GUARD`): default `"block"`, or `"observe"` (count only) / `"off"`. `AGY_DART_DISABLE_IDLE_WAKEUP_GUARD=1` overrides and disables the guard.
  - `idleWakeupSpinCooldownSec` (`AGY_DART_IDLE_WAKEUP_SPIN_COOLDOWN_SEC`): repeat hits within cooldown pass through; default `300` s (range `60–1800`).
  - `idleWakeupDesktopNotify` (`AGY_DART_IDLE_WAKEUP_DESKTOP_NOTIFY`): set `true` for a desktop notification when a turn is blocked.
  - `daemonAutoPromoteMinTimeoutSec` (`AGY_DART_DAEMON_AUTO_PROMOTE_MIN_TIMEOUT_SEC`): native `run_command` calls with explicit `NotificationTimeoutSeconds` at or above this threshold (default `1800` s) automatically receive `IsDaemon: true` after inspection (explicit daemon settings win; set `0` to disable).
  - Saved tokens and USD estimate the cost of rereading the last known context; actual quota usage depends on the host.
- **Thinking-token burn alert** (requires opt-in `cacheWatchInlineAlerts`):
  - `thinkingBurnAlert`: default `true` (`AGY_DART_THINKING_BURN_ALERT` / `AGY_DART_DISABLE_THINKING_BURN_ALERT`).
  - `thinkingBurnMinTokens`: default `30000` (`AGY_DART_THINKING_BURN_MIN_TOKENS`).
  - `thinkingBurnMinCostSharePct`: default `60` (`AGY_DART_THINKING_BURN_MIN_COST_SHARE_PCT`).
- **Mini companion window & browser fallback**:
  - `popoutBrowser` (`AGY_DART_POPOUT_BROWSER`): `auto` / `island` / `firefox` / `edge` / `chrome` / `brave` / `chromium` / `default` (CLI supports `node bin/agy-dart.mjs popout --firefox`).
  - In `auto` mode, Windows x64 prefers the zero-dependency native C++20 `WinExe` Dynamic Island (`~/.agy-dart/bin/agy-dart-island-win-x64.exe`, SHA-256 + Ed25519 verified, with automatic WPF fallback on ARM64/offline/errors); macOS launches the native `NSPanel + WKWebView` Dynamic Island; Linux or native failures fall back to Edge / Chrome / Brave / Chromium `--app=` or Firefox (isolated profile `~/.agy-dart/popout-profile/firefox`).
  - Windows also reads registry `App Paths` for non-C: browsers, and custom/portable paths can be set via `popoutBrowserPath` (`AGY_DART_POPOUT_BROWSER_PATH`).

</details>

<details>
<summary>Troubleshooting: <code>ide-tools</code> duplicate <code>/required</code> schema error</summary>

If Antigravity fails during toolbox initialization with `building toolbox: tool "mcp_ide-tools_mcp_agy-dart_fast_apply_edits" advertises an invalid parameter schema ... at '/required': items at 1 and 2 are equal`, the host's `ide-tools` bridge is duplicating `toolSummary` in `/required`. Switch to lazy loading and restart Antigravity:

```bash
node ~/.gemini/config/plugins/agy-dart/scripts/install.mjs tool-loading lazy
```

(Or remove `"tools"` / `"eager": true` under `mcpServers.fast` in `~/.gemini/config/plugins/agy-dart/mcp_config.json` and restart. See [skills/agy-dart/references/error-playbook.md](skills/agy-dart/references/error-playbook.md) for diagnostics.)

</details>

---

## Changelog

### v1.21.23

After compaction, agy-dart recognizes more requests to pause edits or releases and flags unclear withdrawals for confirmation. Long instructions can be read in parts. Summaries of batch checks prioritize conflicting rollout decisions, including a single denial among repeated approvals. Update from the agy-dart Context panel or rerun the installer.

- 压缩会话后，插件能识别“先别发版了，等我消息”“这个文件先别动”和“刚才说可以改那句不算了”等更正。撤回对象不清楚时，会提示再次确认，避免沿用旧授权。
- 超过 8 KiB 的单条指令现在可以分段找回。预览放不下时会提示继续读取，恢复不完整时也会说明。
- 压缩批量检查日志时，会优先保留相互冲突的上线判断。即使进度序号不断变化，也更容易看到中间出现的一次禁止上线。

**升级** 在 Antigravity 的 agy-dart Context 面板点击「检查更新」→「立即更新」，或重新运行安装命令。

<details>
<summary>技术说明 / Technical notes</summary>

- 自动预览最多显示 3 条约束。需要展开时，使用 `ctx_resume` 返回的会话和来源信息，通过 `ctx_search` 逐页读取。恢复明细最多 256 条、合计 256 KiB。
- `run_checks` 仍受输出长度限制。命令执行成功不代表已获上线许可，涉及修改或发布时请核对最新授权。

</details>

### v1.21.22

After compaction, agy-dart recognizes more conversational Chinese corrections to editing and release permissions. Batch checks keep short multi-line results, including rollout flags. Filtered test logs retain skip and to-do reasons. Update from the agy-dart Context panel or rerun the installer.

- 会话压缩后，能识别更多口语化更正，例如“先别发版了，等我点头”和“源码先别动了，只能改测试”。撤销指定文件或版本的许可时，会保留其他文件或版本的独立许可。
- 批量检查会保留预算内的多行短回执，方便核对服务名、上线开关和检查数量。超长输出会提示省略，并优先保留诊断和布尔值。
- 测试日志会保留跳过和待办的原因，便于区分哪些用例已通过、哪些仍需处理。

**升级** 在 Antigravity 的 agy-dart Context 面板点击「检查更新」→「立即更新」，或重新运行安装命令。

<details>
<summary>技术说明 / Technical notes</summary>

- 压缩后的提示和 `ctx_resume` 使用相同的授权判断规则。涉及修改和发布时，仍应核对用户的最新指令。
- `run_checks` 和 `apply_edits` 的验证输出受字符数和字节数限制。命令退出成功仅表示退出码为零，上线许可仍需核对业务字段。
- 测试过滤保留 TAP 的 `# SKIP` 和 `# TODO` 原因以及实际失败信息。超长日志仍可能部分省略。

</details>

### v1.21.21

Compaction now handles more permission withdrawals and preserves task qualifications. Log search recovers more split terms, including short Chinese phrases. Batch previews show omitted matches and command failures. Upgrade from the agy-dart Context panel or run the installer again.

- 压缩后更准确地保留“撤销授权”“改为只读”和“先不要发布”等更正。单条指令过长时，恢复结果会保留遗漏提示和其他待办。
- 从任务清单中排除代码块里的示例，并保留缩进续行里的操作限制。
- 改善跨段报错和中文短语的检索。指定来源时，其他项目的日志不再挤占补查名额。标签过长时优先显示正文。
- 批量命令的结果有省略时会标明命中总数和续查位置。筛选后无匹配也会提示命令失败。执行中的快照会分开相邻命令的输出。

**升级** 在 Antigravity 的 agy-dart Context 面板点击「检查更新」→「立即更新」，或重新运行安装命令。

<details>
<summary>技术说明 / Technical notes</summary>

- `ctx_resume` 在无法完整恢复用户约束时保留提示。执行涉及授权的操作前，仍应核对用户最新原话。
- `ctx_batch` 提示还有匹配时，沿用原查询和来源，把提示中的 `offset` 传给 `ctx_search`。原有工具参数和索引格式不变。
- 跨段补查只用于普通检索没有命中的单个关键词。检索有候选数和字节上限，仅在能校验原文的情况下跨段匹配。

</details>

### v1.21.20

After compaction, expand omitted instructions and see when a task list is incomplete. Search across log boundaries, page through heavily escaped text, and recover partial redacted output after an interruption. Some long records can still exceed storage limits.

**Upgrade** Use Check for updates in the agy-dart Context panel or run the installer again.

- 压缩后能继续展开未显示的禁改指令。待办列表有省略时，会提醒你查看完整清单。
- 超长单行输出超过归档上限时，尽量保留可安全显示的首尾片段。命令执行期间会暂存已脱敏的部分输出，方便服务意外退出后回查。
- 改善跨块错误名的检索，支持逐段读完含大量引号、反斜杠或换行的内容。空的密钥字段下方有明确报错时，减少误遮盖。

**升级** 在 Antigravity 右侧 agy-dart Context 面板点击「检查更新」→「立即更新」，或重新运行安装命令。

<details>
<summary>技术说明 / Technical notes</summary>

- `ctx_resume` 在需要展开指令时返回会话标识。调用 `ctx_search` 可同时传入 `sessionId`、`sourceId` 和 `ord`。恢复前会校验工作区及指令内容，指令变化后需要重新获取。
- 展开单块时若收到 `nextByteOffset`，沿用 `sourceId` 和 `ord`，将该值传给 `byteOffset` 继续读取。现有调用方式仍可使用。
- 执行中的快照仅保留部分经过脱敏的完整行。进程过早退出、没有完整行或磁盘不可用时，可能没有快照。超限输出也可能缺失中间内容。需要完整保留的命令请同时写入日志文件。

</details>

### v1.21.19

- **Faster & more reliable Windows command execution**: On Windows systems with PowerShell 7 installed (such as Windows Server 2025), default shell and batch commands now automatically prefer the trusted PowerShell 7 binary (falling back seamlessly to Windows PowerShell 5.1 when unavailable) and avoid opening unused stdin pipes, eliminating cold-start slowdowns and timeouts while staying immune to working-directory binary hijacking.
- **Cross-platform PowerShell backslash path handling**: Running PowerShell `Get-Content` / `gc` with backslash relative paths on Linux or macOS no longer triggers false denials on small files, while still blocking oversized dumps and sensitive files (such as `.env`) across both literal and normalized paths.
- **Full-matrix CI reliability**: Hardened cross-platform test stability across Linux, Windows, and macOS on both Node.js 22 and Node.js 24.

### v1.21.18

- **New 0-LLM Prompt & Harness Ablation Audit (`agy-dart audit harness` / `audit prompt`)**: Locally scans workspace and plugin rules, Skills, and hooks in milliseconds to surface outdated weak-model scaffolding—over-emphatic slogan density, ungrounded "double-check" rituals, forced specialist hand-offs / per-step reviewer loops, long micromanaged step recipes, monolithic bloat, and conflicting directives—while exempting hard security/schema/budget boundaries and reminding you of model-tier trade-offs.
- **Bidirectional cross-session retrospective (`agy-dart audit retro`)**: Alongside friction-driven rule suggestions, offline retro reports now highlight stale/over-scaffolded workspace rules ready for ablation pruning and surface recurring zero-correction multi-step workflows suited for distilling into concise Skills, staying strictly within the `<= 6 KB` UTF-8 summary budget and zero-external-link offline HTML rules.

### v1.21.17

- **Post-compact recovery now passes the exact conversation `sessionId` (`#30`)**: The post-compact anchor prompt now guides the AI to call `ctx_resume({ sessionId: "<id>" })` instead of bare `ctx_resume({})`, so shared multi-window hosts recover your current conversation's user instructions and checkpoint instead of falling back to another window's shared workspace bucket.
- **Immediate mid-turn compaction recovery without late stale replays (`#31`)**: When auto-compaction fires mid-turn during a long tool chain, the recovery anchor now injects once on the very next continuation step (staying silent afterwards so hot KV-cache is preserved), and any uninjected episode expires cleanly once a turn finishes so later unrelated chats never replay stale file lists or old errors.
- **Multi-window isolation and automatic decay for zombie check failures (`#31`)**: Post-compact anchors never fall back to shared `workspace:<hash>` buckets when a conversation ID is known; flag-corrected CLI retries (`--flag old` → `--flag new`), broad test suite passes after ad-hoc negative probes, clean `git commit` runs, and multi-turn aging now clear stale ghost failures so hot-cache compaction advice is never stuck indefinitely.
- **Clearer `cache-audit` skill & host built-in baseline accounting**: `npm run cache:audit` now discovers `~/.agents/skills/` (with symlink deduplication and `--workspace-only` isolation) and separates Antigravity's read-only built-in skills (`hostBaseline`) with zero score penalty.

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

- **Fixed missing file-read history after compaction on Windows (Node.js 22.16)**: Resolved a Windows file-identity mismatch that caused `ctx_search` to treat unchanged transcripts as replaced and miss earlier reads or subagent reports.

### v1.21.11

- **Major post-compaction memory & grant recovery upgrade**:
  - Restores the latest explicit read/edit grants per file after `/compact`, including withdrawals, directory exceptions, and release approvals.
  - Recovers successive reads of the same file in order (including pre-edit contents) as well as delivered subagent reports.
  - Deduplicates concurrent recovery hints, keeps large script/batch outputs searchable with cross-chunk key redaction, and skips redundant dashboard DB lookups.

### v1.21.10

- **Fixed occasional crashes in the macOS Native Dynamic Island**: Eliminated an asynchronous crash when refreshing the macOS Dynamic Island UI and added an automated regression guard.

<details>
<summary>Technical details</summary>

- Replaced direct `webView.evaluateJavaScriptCompletionHandler(..., $())` calls in `sidecars/dashboard/popout-island-mac.js` with `ObjC.bindFunction("sel_registerName")` + non-variadic `objc_msgSend` passing C `NULL` (`$()`), avoiding JXA `@?` block forwarding crashes (`SIGABRT`), plus a static guard in `tests/macos-island.test.mjs`.

</details>

### v1.21.9

- **Fixed macOS Dynamic Island startup errors and missed window-switch hiding**: Fixed null-value passing to macOS native APIs so pages load cleanly and Antigravity-only auto-hide reacts reliably.

<details>
<summary>Technical details</summary>

- Replaced 14 JS `null` arguments passed to Objective-C APIs in `sidecars/dashboard/popout-island-mac.js` with true JXA ObjC `nil` (`$()`) so they are not bridged as `[NSNull null]`, plus static guards and `macos-latest` CI smoke checks.

</details>

### v1.21.8

- **Fixed macOS Dynamic Island getting stuck expanded**: Single-clicking the capsule now expands unlocked (matching Windows) and auto-collapses when the pointer moves away; added a **Collapse back to Dynamic Island** button, `Escape` shortcut, title-bar double-click lock toggle, and automatic collapse on window blur or app switch.

### v1.21.7

- **Persistent theme & 8 palettes across restarts and updates (zero white flash)**: Light/Dark/System mode and all 8 palettes are now stored in `~/.agy-dart/context.db` so reopening, purging cache, or updating the plugin never resets your look; legacy preferences migrate automatically.
- **Fewer false "stuck in a loop" warnings**: Distinguishes ordinary edit/tool errors from real build or test failures so normal work doesn't trigger phantom oscillation alerts.

### v1.21.6

- **Native macOS Dynamic Island upgrade**: Upgraded the macOS popout into a zero-dependency floating Dynamic Island (Apple Silicon & Intel, no Gatekeeper prompts) that collapses into a top-center capsule and expands smoothly on hover/click with all 16 synced themes, Borderlands comic HUDs, Antigravity-only auto-hide, native clipboard copy, live language/theme sync, and automatic mini-browser fallback on launch errors.

### v1.21.5

- **Cleaner Borderlands theme typography**: Fixed outer diagonal cross-hatching bleeding into card backgrounds across Kairos / Pandora / ECHO-3 so text, halftone dots, scanlines, and hero numbers stay crisp.
- **Polished opt-in full MCP tool descriptions**: Refined full parameter and error docs for external MCP clients while keeping Antigravity's default compact zero-bloat schemas unchanged.

### v1.21.4

- **Full Borderlands 3-generation comic HUD alignment across panel & Windows Dynamic Island**: Improved light-mode contrast and upgraded the 6 Borderlands themes with 45° chamfered frames, hazard stripes, diamond beacon lights, and segmented shield bars (leaving Macaron, Sakura, Unit-00, Candy, and Classic untouched).
- **Opt-in full MCP schema profile & single-process container mode**: Added full tool schemas for external registries (`AGY_DART_SCHEMA_PROFILE=full`) plus `--unified` and `--sandbox-tmp` CLI flags.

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

<details>
<summary>Show earlier releases (v1.1.0 – v1.20.10)</summary>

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

### v1.9.2
- **Safer inline diagnostic cards**: Fixed the stats card refresh button so it stays read-only and never wipes counters, and wired Safety Monitor cards to show real causes and next steps.
- **Stability fixes for huge histories & multi-file edits**: Added strict timeouts on local history lookups, preserved failure checkpoints on large multi-file edits, and cleaned up retired files during cross-host upgrades.

### v1.9.1
- **Lower startup token usage & smaller install**: Tightened built-in rules and troubleshooting docs (~36% fewer tokens when loaded on demand) and stopped copying GitHub-only README/preview images into the local plugin folder.

### v1.9.0
- **Gemini 4 cache & pricing alignment**: Updated cache hit math, 95% discount rules, and per-tier pricing for Gemini 4 so cost estimates and warm-up advice stay accurate.
- **Interactive in-chat diagnostic cards**: On newer Antigravity desktop builds, `ctx_stats` and `ctx_doctor` render a live refreshable card right in chat while sending only a tiny summary to the model, plus a one-click side-panel link.
- **Stays fast with huge chat histories**: Watchdog and the side panel now query Antigravity's local API directly so performance stays snappy across hundreds of chats, alongside smoother ranged reads and cleaner `/swarm` isolation.

### v1.8.2
- **Single-file reads now skip background cloud checks completely (+ leaner startup prompt)**: When reading a single large file, the plugin hands over a free outline and sends the AI straight to Antigravity's built-in ranged file reader (zero background cloud reviews) instead of detouring through a plugin tool; multi-file reads, searches, edits, and checks still batch together, and the built-in rules were trimmed further to save tokens on Turn 1.
- **Optional desktop alert for active quota burn & 2-step new-chat handoff**: Added an opt-in **Burn Alert: OFF/ON** toggle on the dashboard card (off by default, 15-minute cooldown) that pops up as soon as active background burn or 429 spikes start; added a plain-language quota-saver tip next to the Context bar for long chats; clicking **Pack Progress & New Chat** now copies your handoff brief automatically and shows a quick 2-step paste guide.
- **Fixed occasional missing character counts in burn stats**: Heavy background reviews that straddle two dashboard refresh ticks now keep their full character count and trigger reason instead of occasionally recording `0`.

### v1.8.1
- **Plain-language Safety Monitor card**: Rewrote the background quota-burn card into clear, everyday wording — put a **"What to do now"** box at the top, formatted waits like `14m 15s`, made trigger labels readable, and renamed actions to **Pack Progress & New Chat** and **Copy Evidence (Redacted)**.
- **Fixed narrow-sidebar layout & calmer status badges**: Fixed 3-line title wrapping, clipped badges, and repeated summary lines in narrow panels; softened past-5h bursts that have been quiet for the last 5 minutes from red to amber (`Past 5h · Calm`) and hid restart-log notes when no restart truncation happened.

### v1.8.0
- **Background quota-burn monitoring that survives restarts**: Watches local Antigravity Desktop and CLI logs automatically and saves per-minute history locally so restarting Antigravity never wipes the evidence. Stays collapsed to a single quiet line when healthy, and auto-expands with one-click new-chat handoff and redacted report copy if 429 spikes, heavy re-review bursts, or the 5-hour quota cliff appear (also available via `node bin/agy-dart.mjs audit safety`).
- **Reading files outside the workspace no longer triggers heavy re-reviews**: Large files outside your active project still get a free outline, but now route to built-in ranged reading (zero cloud checks) instead of nudging external tools that could trigger giant background reviews; handoff briefs also remind you to break review loops when starting a fresh chat.
- **Prevented crashes on affected Antigravity versions**: Turned off inline chat banners by default to avoid crashes in certain host versions, while keeping the side panel, cache countdown, hang detection, and desktop alerts fully working.
- **Fixed occasional "workspace root not found" errors on Turn 1**: The plugin now remembers your active project folder automatically and updates as you switch windows (while still refusing ambiguous multi-window calls so it never edits the wrong repo).

### v1.7.8
- **Optional silent auto-updates (off by default)**: Added an **Auto-Update: OFF/ON** toggle in the panel top bar. When enabled, startup and 6-hour checks silently install verified same-major releases in the background, waiting if a cache warm-up is in flight, stopping retries on a failed version, and showing a one-time notice after reload.

### v1.7.7
- **DeepSeek Harness support (`--target dsh`)**: Install into DeepSeek Harness alongside Antigravity, Claude Code, and Codex with automatic read guards and log trimming, plus `node bin/agy-dart.mjs dashboard` to open the live monitor in a browser — zero impact or token overhead on Antigravity.
- **Pause warming & alerts on archived chats**: Archived chats automatically stop background keepalive pings, manual warm-ups, and desktop alerts without losing state, and resume cleanly if unarchived.

### v1.7.6
- **One-click online update in the panel** (thanks to [@bestmulicc](https://github.com/bestmulicc), [#5](https://github.com/zou172866/Antigravity-agy-dart/pull/5)): The right panel now checks GitHub Releases on startup and lets you click **Check Update** / **Update Now** to upgrade in place without running terminal commands (startup checks can be turned off in config).
- **Verified downloads, automatic rollback & preserved settings**: Verifies release package integrity before unpacking, rolls back automatically if a file is locked, reloads the panel cleanly, and keeps your local `rules/*.local.md`, tool-loading mode, and synced copies intact.

### v1.7.5
- **One-click manual `Warm 1×` button in the panel**: Added a manual warm-up button right next to the cache countdown. It works even when Auto-Keepalive is off and doesn't use up your automatic warm-up limit (with double-click protection and rollback if sending fails).
- **Skip hopeless last-second warm-ups & unified countdown**: When only a few seconds are left and a warm-up ping won't arrive in time, the plugin skips it to avoid wasting tokens and falls back to a desktop alert instead. The panel, background monitor, and alerts now all share the same expiry countdown, and warming stops right away if the cache has already expired.

### v1.7.4
- **Warmer wording for "Copy Handoff Prompt"**: Updated the handoff prompt templates with a friendlier opening (`宝宝，` in Chinese / `Sweetie,` in English) and asked the AI to start its generated handoff summary the same way — still body-only, with no filler.

### v1.7.3
- **Custom Auto-Keepalive intervals**: Pick **Auto**, **Fixed 4 / 9 / 15 min**, or **Custom (1–60 min)** globally or per chat, with one-click reset back to **Global**. All existing safety guards (max count, skipping short chats, stopping after a cache miss, and skipping background subagents) stay on.
- **Fixed false warnings on timeouts and partial test runs**: Timed-out commands no longer trigger "repeated edit-fail" alerts; passing an unrelated test or a single test case won't erase an earlier full-suite failure; background test errors stay visible even after editing other files; and if a failing check log gets cut off, the panel keeps flagging it until you re-run it.
- **Cleaner handoff summaries & clearer cache-miss reasons**: Copy cleaner progress summaries before switching chats or compacting (with secrets auto-masked), and see more accurate reasons when the cache misses.

### v1.7.2
- **Lighter built-in skill docs & a Skills bloat check**: Moved sample scripts and troubleshooting notes into on-demand files so they don't eat startup context when unused; added `node bin/agy-dart.mjs audit skills` to check how much startup context each installed Skill uses and spot oversized main files.
- **Leaner output from built-in helper agents** _(later removed to avoid Antigravity `1.5.17+` #1890 4× custom-agent quota; use the default main session or built-in `self` / `research`)_: The built-in coding (`dart-coder`) and review (`dart-reviewer`) subagents stay lightweight without carrying extra external tools or global rules, and now route quick checks through output trimming instead of dumping long terminal logs into the chat.

### v1.7.1
- **Fixed the panel's "Blocked Noise" counter staying at 0**: Bytes saved by sliced file reads, batched searches, and trimmed check outputs are now counted accurately in the panel, without mixing up windows or double-counting.
- **Roll up subagent savings into the main chat**: Savings from saved long docs, batch lookups, and background subagents now roll up under the main conversation so panel totals stay accurate.
- **Fixed missed log filtering on Windows / PowerShell**: Commands using flags like `npm --prefix`, `pnpm -C`, `yarn --cwd`, or `--` separators now trim noisy output properly on Windows and PowerShell too.

### v1.7.0
- **Hand the AI a file map when blocking a full large-file read**: When the AI tries to read a huge code file all at once for the first time, the block message now includes a line-numbered list of functions and classes so it can jump straight to the lines it needs without an extra turn.
- **Unified CLI with Claude Code & Codex support**: Added `node bin/agy-dart.mjs` to install for Antigravity, Claude Code, or Codex, print file outlines, and compare token usage across chats; also shipped lightweight built-in coding/review subagents and stronger workspace & Node.js checks.

### v1.6.0
- **4 core tools preloaded directly, fixing occasional dropped multi-file edits**: Batch search, file outlines, multi-file edits, and quick checks now load directly instead of going through an extra layer that sometimes emptied multi-file edits; the other 8 large-log tools stay on-demand to save startup context.
- **Fixed Auto-Keepalive stalls & skipped all background subagents**: The background panel now restarts cleanly after plugin updates so stale processes don't interfere; subagents spawned by `/boost`, browser tasks, or workflows — plus closed chats — never send keepalive pings or crowd the top status bar.
- **Let subagents read freely & protect the plugin folder**: Background subagents can read large or repeated files without hitting red block messages, and any call missing a project path that lands inside the plugin's own install folder is blocked so the AI won't search or edit the plugin by mistake.
- **One-line install without cloning**: Added single-line PowerShell and Shell commands so you don't have to clone the repo first.
- **Other polish**: Unused output budget from short checks automatically shifts to long error traces; read-only Git queries block untrusted external commands; fixed Windows hang on exit; upgrades preserve your custom `rules/*.local.md` files; added a security policy and light/dark architecture diagrams.

### v1.5.4
- **Click alerts to jump to that chat**: Clicking a desktop popup or cross-window panel alert brings the matching project window to the front and opens that conversation; added a multi-window session switcher bar in the panel.
- **Optional cache keepalive**: Sends a ping for primary chats shortly before expiry; the panel controls the per-chat limit, and your next message resets the count.
- Moved current context usage, cache countdown, and blocked noise volume into a larger top card in the panel.

### v1.5.3
- **Project & chat titles on multi-window alerts**: Desktop popups and panel alerts show folder names (e.g., `work/agy-dart`) and short chat titles without exposing message text.
- **"Context Almost Full" desktop alert**: Pops up once near the limit and resets after `/compact`.

### v1.5.2
- Faster file reads and chat startup; added code outlines for multi-thousand-line `.html` / `.astro` and `.dart` files; fixed Windows Python / PowerShell encoding garbling and paused panel refreshes while hidden.

### v1.5.1
- Filled in untranslated strings in Chinese UI mode; tuned post-edit file-limit suggestions.

### v1.5.0
- **Read actual model cache expiry time**: Reads the active model's real cache lifetime (such as 5m or 15m) from recent usage and carries it into new chats.
- Added optional 1-minute cache-expiry desktop reminder and CLI keepalive cost simulation.

### v1.4.0
- **Hang detection & rescue summary**: Flags chats stuck spinning with zero output (ignoring long builds and laptop sleep), points to the stalled step in the panel, and prepares a one-click progress summary (modified files, last command, current step) to continue in a new chat.

### v1.3.1
- Allow immediate file re-reads right after `/compact`; skip dedup prompts on slices under 4 KB; preserve mid-log error lines in long failure outputs.

### v1.3.0
- **Tiered file-read limits**: Raised direct reads to 45 KB (800 lines) for normal code and 128 KB for `.patch` files while keeping noisy logs at 16 KB; second-try reads pass through so patch reviews and subagents don't stall.
- Added `.patch` file outlines and kept context lines when trimming `git diff`.

### v1.2.2
- **Uninterrupted long tasks**: Removed mid-task `/compact` prompts and routed >60s builds, tests, and background servers straight to Antigravity's native background runner.
- Blocked `.env` reads and fixed 42 Windows shell, isolation, and orphan-process issues.

### v1.2.1
- Automatic rollback on failed multi-file edits and 76 path/argument stability fixes.

### v1.2.0
- Unified settings in `~/.agy-dart/config.json`; added local panel request checks; **automatic structure, sample, and error extraction for huge JSON files**; added `gh`, `kubectl`, `terraform`, and `playwright` output trimming plus handoff summaries.

### v1.1.0
- **Automatic terminal output trimming**: Strips progress bars and repetitive noise from `git`, test, build, and install commands while saving full logs locally.
- Unchanged-file duplicate-read protection, edit-fail loop notes, internal-URL SSRF blocking, log secret masking, and one-click panel cleanup.

</details>

---

## Using with Other AI Tools (CLI)

`node bin/agy-dart.mjs` installs for Antigravity by default and can also target other coding tools (saving a restore record in `~/.agy-dart/` so uninstalling cleanly puts your original config back):

```bash
node bin/agy-dart.mjs install                        # Install for Antigravity (default)
node bin/agy-dart.mjs install --target dsh           # Install for DeepSeek Harness (optional --profile <name> or --mcp-only)
node bin/agy-dart.mjs install --target claude        # Install for Claude Code
node bin/agy-dart.mjs install --target codex         # Install for Codex
```

Handy CLI utilities:

```bash
node bin/agy-dart.mjs dashboard                      # Open the live dashboard standalone in a browser
node bin/agy-dart.mjs audit safety                   # Check recent background quota-burn events
node bin/agy-dart.mjs audit skills                   # Audit startup context usage of installed Skills
node bin/agy-dart.mjs audit harness --workspace .    # Static ablation audit for outdated prompt/hook scaffolding
node bin/agy-dart.mjs outline <file>                 # Print a file's function/class map with line numbers
node bin/agy-dart.mjs session <id>                   # Inspect one chat's token bill
node bin/agy-dart.mjs compare <before> <after>       # Compare token usage across two chats
```

---

<details>
<summary><strong>Developer Local Checks (for contributors)</strong></summary>

```bash
npm test                                           # Run full test suite
npm run verify:pkg                                 # Verify installer file list
npm run prefix:budget                              # Estimate configured Antigravity startup and full-catalog token usage
npm run brief:check                                # Check that AI_REVIEW_BRIEF.md line/test counts are up to date
node scripts/cache-audit.mjs --workspace . --no-live
node bin/agy-dart.mjs audit skills --workspace .   # Check startup context usage and structure of installed Skills
npm run cache:simulate
```

After adding, removing, or editing modules or tests, keep these three places in sync so local checks stay green:
- **Installer file list** (`scripts/install.mjs`): update `RUNTIME_FILES` (installed by default) or `DEVTOOLS_FILES` (`--with-devtools`) whenever files are added or removed, or `npm run verify:pkg` will fail.
- **Test count check** (`tests/v1.2-hardening.test.mjs`): when the test count changes, update the hardcoded `computeBriefMetrics(ROOT).testCases` number to match `npm test`.
- **Review brief** (`AI_REVIEW_BRIEF.md`): after changing tracked source files or test counts, run `node scripts/gen-review-brief.mjs --write` to refresh the numbers, then verify with `npm run brief:check`.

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
