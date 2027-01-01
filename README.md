<div align="center">

**English** · [简体中文](README.zh-CN.md)　|　[Install](#quick-start) · [Changelog](CHANGELOG.md)

<h1><img src="assets/hero.webp" alt="agy-dart · Find the right lines. Save context for code. A robot holds a target with a dart in the bullseye." width="100%" /></h1>

**Why make your AI read thousands of log lines to find one error?**<br />
agy-dart filters logs locally and reads code by line range, leaving your AI coding agent more context for the fix.

**Install for**　[Antigravity](#google-antigravity) · [Codex](#openai-codex) · [Claude Code](#other-cli-targets) · [DeepSeek Harness](#other-cli-targets)

[![GitHub Stars](https://img.shields.io/github/stars/zou172866/Antigravity-agy-dart?style=flat&label=Stars&labelColor=141414&color=FFC900)](https://github.com/zou172866/Antigravity-agy-dart/stargazers) [![Clones](https://img.shields.io/endpoint?url=https://raw.githubusercontent.com/zou172866/repo-traffic-archive/main/badges/Antigravity-agy-dart.json)](https://github.com/zou172866/repo-traffic-archive) [![Join our Telegram group](https://img.shields.io/badge/Telegram-087FB9?logo=telegram&logoColor=white)](https://t.me/+dAuPPgKky0FmMDg1)<br />
If agy-dart helped you spot a clue, give it a **Star**.

</div>

## Two warnings, 60,000 lines apart

In [this synthetic build test](https://github.com/zou172866/Antigravity-agy-dart/blob/6e1d2aa69976d49b6df8445d20c0abbc8e4da302/tests/v1.6-fast-hardening.test.mjs#L1145-L1170), `run_checks` from `agy-dart_fast` returns **a single copy** of the repeated build message. Your agent still sees the early codec warning, the late schema warning and the final status.

```text
warning: EARLY_CODEC_FALLBACK
compiled asset manifest
warning: LATE_SCHEMA_MISMATCH
audit finished
```

We measured **1,440,075 bytes** of raw output and **354 bytes** for the full MCP reply, including JSON-RPC. These figures cover one tool call. Token usage and cost for a whole conversation depend on the model and task.

<details>
<summary>Run the example locally</summary>

With [Node.js](#quick-start) installed, run this command from the repository root. The first test checks for both warnings, the final status line and an 8,800-byte reply limit. Timing information can change the exact size slightly between runs.

```bash
node --test --test-name-pattern="fast evidence survives capture and escaped JSON-RPC budgets" tests/v1.6-fast-hardening.test.mjs
```

</details>

## Quick Start

These instructions install the **v1.22.19 bridge** for 1.x users. For a new installation, go directly to [Go v2.0.12](https://github.com/zou172866/Antigravity-agy-dart/releases/tag/v2.0.12).

Use **Node.js 22.16+ (22.x) or 24+** with built-in SQLite FTS5. No third-party npm packages are required.

[Compare agents](#supported-agents) · [MCP tools](#mcp-tools--permissions) · [Settings](#settings) · [Updates](#how-to-update)

### Google Antigravity

**Windows (PowerShell):**

```powershell
irm https://raw.githubusercontent.com/zou172866/Antigravity-agy-dart/v1.22.19/install.ps1 | iex
```

**macOS / Linux:**

```bash
curl -fsSL https://raw.githubusercontent.com/zou172866/Antigravity-agy-dart/v1.22.19/install.sh | sh
```

Restart or reload Antigravity, start a new chat and open **agy-dart Context** in the right Aux Pane.

### OpenAI Codex

The standalone **GTP-dart** plugin has its own [MCP tools](gtp-dart/README.md#mcp-tools-gtp_dart). For `run_checks`, use the [CLI install](#other-cli-targets).

With a Codex CLI that supports `codex plugin`, download [**`GTP-dart-0.1.0-classic-island.zip`**](https://raw.githubusercontent.com/zou172866/Antigravity-agy-dart/main/gtp-dart/GTP-dart-0.1.0-classic-island.zip) ([SHA-256](gtp-dart/GTP-dart-0.1.0-classic-island.zip.sha256)), extract it to a permanent location (keeping `.agents`) and run this from the extracted `GTP-dart` folder.

```bash
npm run install:codex
```

See [**`gtp-dart/README.md`**](gtp-dart/README.md) for Codex `/hooks` setup, MCP tool boundaries, local verification (`npm run verify:codex`), and the optional Windows Dynamic Island (`Start-Island.cmd`).

### Other CLI targets

Clone the release, then choose one of the commands below.

```bash
git clone --branch v1.22.19 --depth 1 https://github.com/zou172866/Antigravity-agy-dart.git
cd Antigravity-agy-dart
```

**Claude Code**

```bash
node bin/agy-dart.mjs install --target claude
```

**DeepSeek Harness** (optional `--profile <name>` or `--mcp-only`)

```bash
node bin/agy-dart.mjs install --target dsh
```

**OpenAI Codex** (alternative to the standalone plugin)

```bash
node bin/agy-dart.mjs install --target codex
```

<details>
<summary><strong>More install options (let Antigravity install it, single-project install, doctor, uninstall & post-install tips)</strong></summary>

**Let Antigravity install it:**

```text
Clone tag v1.22.19 of https://github.com/zou172866/Antigravity-agy-dart.git to a temp folder, run `node scripts/install.mjs install` (add `--install-rg` on Windows if `rg` is missing), and confirm `doctor` passes.
```

**Clone & install with custom flags:**

```bash
node scripts/install.mjs install                        # Global install (auto-syncs GEMINI_HOME & T3 ACP if present)
node scripts/install.mjs install --project /repo/path   # Single-project install
node scripts/install.mjs doctor                         # Check install health and live Sidecar status
node scripts/install.mjs uninstall                      # Uninstall (preserves ~/.agy-dart/context.db)
```

- Restart or reload Antigravity after installing and open a new chat. Custom `rules/*.local.md` files are preserved across upgrades. Disable any standalone `agy-fast` or `antigravity-plugin-context-mode` to avoid duplicate tools and rules.
- **If the dashboard is hidden** in Antigravity 2.40+, open the right Aux Pane and select **agy-dart Context** (or open `sidecar://agy-dart/dashboard/`). Set `"islandAutoLaunch": true` in `~/.agy-dart/config.json` to auto-launch the floating island.
- **Checking results after compaction**: A Git commit leaves prior failures open. In `ctx_resume`, inspect `unresolvedFailures` even if a later test passed, and rerun failures in the same working directory with the original command from the tool receipt.
- Local indexes and usage history live in `~/.agy-dart/context.db`. Call `ctx_purge` (or `ctx_purge` with `scope: "all"`) to clear saved indexes before uninstalling.

</details>

---

## Supported Agents

| Agent | Integration | What you get |
| :--- | :--- | :--- |
| [**Google Antigravity**](#google-antigravity) | Native plugin | 5 hooks, 12 MCP tools, a live dashboard, a floating Dynamic Island, quota monitoring and session recovery |
| [**OpenAI Codex**](#openai-codex) | [GTP-dart](gtp-dart/README.md) or [CLI](#other-cli-targets) | The standalone plugin adds local log search, thread-specific checkpoints and an optional read-only Windows display |
| [**Claude Code**](#other-cli-targets) | `--target claude` | The `fast` and `context` MCP servers, with restore records for uninstall |
| [**DeepSeek Harness**](#other-cli-targets) | `--target dsh` | Isolated runtime, per-session search and recovery of user corrections after compaction |

## What It Solves

In **Antigravity**, you can keep working in the same chat while agy-dart handles the following tasks.

- **Read less output.** Batch searches, read specific line ranges and check several edits together. Search indexed logs locally when you need more detail.
- **Watch the cache.** The side panel shows the expiry countdown and the last 15 turns of cache activity. Automatic keepalive is opt-in.
- **Pick up after a break.** Review changed files and unresolved checks after `/compact`, or copy a handoff into a new chat if the current one stalls.
- **Track quota use.** Spot repeated background reviews in local logs and block empty idle notifications while letting task results through.

<details>
<summary>How the Antigravity plugin works</summary>

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/architecture-dark.svg" />
    <source media="(prefers-color-scheme: light)" srcset="assets/architecture-light.svg" />
    <img alt="agy-dart architecture" src="assets/architecture-dark.svg" width="860" />
  </picture>
</p>

</details>

---

## Verified Engineering Guarantees

[![CI](https://github.com/zou172866/Antigravity-agy-dart/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/zou172866/Antigravity-agy-dart/actions/workflows/ci.yml)
[![License: MIT](https://img.shields.io/badge/License-MIT-98F5FF.svg)](LICENSE)
[![Glama MCP](https://glama.ai/mcp/servers/zou172866/Antigravity-agy-dart/badges/score.svg)](https://glama.ai/mcp/servers/zou172866/Antigravity-agy-dart)
[![Security Policy](https://img.shields.io/badge/Security-Policy-818cf8.svg)](SECURITY.md)

See the [engineering brief](AI_REVIEW_BRIEF.md) for the implementation and checks behind these figures.

| Guarantee | Measured / Enforced Value | Verification |
| :--- | :--- | :--- |
| **Runtime dependencies** | `0` third-party npm packages (pure Node.js ESM + `node:sqlite` FTS5) | `npm run verify:pkg` |
| **MCP inline response cap** | `<= 8.8 KB` UTF-8 safe (prevents ~10 KB temp-file spill & extra read turns) | `tests/v1.2-property-fuzz.test.mjs` |
| **Turn-0 prefix stability** | `<= 4,000` tokens budget, canonical sorted `tools/list` SHA-256, zero mid-turn hook prefix pollution | `npm run prefix:budget` · `scripts/cache-audit.mjs` |
| **JSON-RPC stdio hygiene** | Exact `0` bytes on `stderr` across both MCP servers and all 5 lifecycle hooks | `tests/v1.2-hardening.test.mjs` |
| **Native Windows Dynamic Island** | `~29 ms` cold start, `~5 MB` RAM (zero-dep C++20 `WinExe`, SHA-256 + Ed25519 verified) | `native/island-win/` · auto-updates atomically |
| **Automated regression coverage** | [Current test and suite counts](AI_REVIEW_BRIEF.md) | `npm test` · `npm run brief:check` |
| **Security boundaries** | SSRF hop-by-hop DNS pinning, static ReDoS filter rejection, shell metacharacter guard, Sidecar CSRF/origin checks, secret redaction | [`SECURITY.md`](SECURITY.md) |

---

## MCP Tools & Permissions

Default `fast-eager` mode loads the 4 high-frequency `agy-dart_fast` tools upfront and lazy-loads the 8 `agy-dart_context` tools on demand:

| Server | Tool | Purpose |
| :--- | :--- | :--- |
| **`agy-dart_fast`** | `batch_search` | Run multiple ripgrep/text searches in one bounded response |
| **`agy-dart_fast`** | `apply_edits` | Apply multi-file search/replace edits atomically with optional verification command |
| **`agy-dart_fast`** | `read_slices` | Read bounded line ranges or line-numbered code outlines without dumping whole files |
| **`agy-dart_fast`** | `run_checks` | Run short local checks/tests with smart noise trimming and error preservation |
| **`agy-dart_context`** | `ctx_execute` | Run short sandboxed local scripts to summarize huge logs, JSON, or CSVs before returning to chat |
| **`agy-dart_context`** | `ctx_index` / `ctx_search` | Index long docs, logs, or URLs (with SSRF DNS pinning & secret redaction) into SQLite FTS5 and retrieve matching snippets |
| **`agy-dart_context`** | `ctx_batch` | Combine multiple local index/search/stats lookups into one call |
| **`agy-dart_context`** | `ctx_resume` | Restore post-compaction checkpoints, modified files, unresolved failures, and user constraints |
| **`agy-dart_context`** | `ctx_stats` / `ctx_doctor` / `ctx_purge` | Inspect token/cache breakdown, diagnose install health, or purge local session indexes |

---

## How to Update

Updates preserve your settings, history and local `rules/*.local.md` files.

- **Automatic updates.** With both update checks and automatic installation enabled, the Antigravity panel on v1.14.0 or later in the 1.x series receives v1.22.19 first for standard global and project installs. For v1.13.2 and earlier, install Go directly. Once the bridge starts, it installs Go v2.0.12 without another prompt. Automatic installation remains off by default.
- **Manual updates.** Open **agy-dart Context** → **Check Update** → **Update Now**. If you receive v1.22.18 or v1.22.19 first, restart Antigravity and repeat for Go v2.0.12. Checking alone never enables automatic installation. Update custom directories and secondary host copies manually (secondary host copies synced during manual updates remain on Node until Go is installed for that host).
- **Direct Go install.** Quit the host and back up your plugin directory and `~/.agy-dart`. Download the [Go v2.0.12 executable](https://github.com/zou172866/Antigravity-agy-dart/releases/tag/v2.0.12) for your platform and verify it against `SHA256SUMS.txt`. On macOS and Linux, grant execute permission with `chmod +x`. Run the binary with `install` for a global install or `install --project` in the project root, then restart the host.

---

## Settings

Everyday switches live in the **agy-dart Context** side panel:

- **Auto-Keepalive (off by default)**: Toggle per chat or click **Warm 1×**; configure global count and interval (**Auto**, **Fixed 4 / 9 / 15 min**, or **Custom 1–60 min**).
- **Desktop alerts (off by default)**: Individually toggle cache expiry, stalled-chat, background quota burn (**Burn Alert**), and idle wake-up notifications.
- **Native Dynamic Island & 16 synced themes**: Open **Appearance** to switch Light / Dark / System mode and **8 palettes** (**16 synced themes** total, persisted across restarts and updates), launch the native Windows `WinExe` or macOS Dynamic Island (mini-browser fallback on Linux), and toggle **Antigravity-only** visibility.
- **Background idle wake-up guard (on by default)** & **Thinking-token burn alert**: Block empty host idle turns before inference and optionally flag runaway reasoning-token spend.

Preset read limits, tool-loading modes, and CLI audits:

```bash
# File-read presets
node scripts/install.mjs mode host-45k              # Default: 45 KB code / 128 KB patches, block >16 KB noisy logs
node scripts/install.mjs mode balanced-16k          # Outline first above 16 KB
node scripts/install.mjs mode strict-8k             # Block above 8 KB
node scripts/install.mjs mode no-read-hook          # Never block file reads, only trim noisy terminal output

# MCP tool-loading modes
node scripts/install.mjs tool-loading fast-eager    # Default: 4 fast eager, 8 context lazy
node scripts/install.mjs tool-loading lazy          # All 12 tools lazy-loaded
node scripts/install.mjs tool-loading eager         # All 12 tools eager-loaded

# Diagnostics & audits
node bin/agy-dart.mjs dashboard                     # Open live dashboard standalone in browser
node bin/agy-dart.mjs audit safety                  # Inspect recent background quota-burn events
node bin/agy-dart.mjs audit skills                  # Audit startup token tax of installed Skills
node bin/agy-dart.mjs audit quota                   # Attribute 1x pool usage, thinking tokens & background reviews
node bin/agy-dart.mjs audit harness --workspace .   # Static audit for outdated prompt/hook scaffolding
node bin/agy-dart.mjs compare <before> <after>      # Compare token usage across two sessions
```

<details>
<summary><strong>Advanced config keys, environment variables & troubleshooting</strong></summary>

- **Background idle wake-ups** (`~/.agy-dart/config.json` / `AGY_DART_*`):
  - `idleWakeupGuard` (`AGY_DART_IDLE_WAKEUP_GUARD`): `"block"` (default) / `"observe"` / `"off"` (`AGY_DART_DISABLE_IDLE_WAKEUP_GUARD=1` disables).
  - `idleWakeupSpinCooldownSec` (`AGY_DART_IDLE_WAKEUP_SPIN_COOLDOWN_SEC`): default `300` s (`60–1800`).
  - `idleWakeupDesktopNotify` (`AGY_DART_IDLE_WAKEUP_DESKTOP_NOTIFY`): default `false`.
  - `daemonAutoPromoteMinTimeoutSec` (`AGY_DART_DAEMON_AUTO_PROMOTE_MIN_TIMEOUT_SEC`): default `1800` s (`0` disables).
- **Thinking-token burn alert** (requires opt-in `cacheWatchInlineAlerts`): `thinkingBurnAlert` (`true`), `thinkingBurnMinTokens` (`30000`), `thinkingBurnMinCostSharePct` (`60`).
- **Popout & Dynamic Island**: `popoutBrowser` (`auto` / `island` / `firefox` / `edge` / `chrome` / `brave` / `chromium` / `default`) and `popoutBrowserPath`.
- **DSH upgrades**: DeepSeek Harness uses `~/.agy-dart/dsh-runtime`. Upgrade profiles individually with `node bin/agy-dart.mjs install --target dsh --profile desktop` (keep `--mcp-only` to skip native hooks).
- **Troubleshooting `ide-tools` duplicate `/required` schema error**: Switch to lazy loading and restart Antigravity:
  ```bash
  node ~/.gemini/config/plugins/agy-dart/scripts/install.mjs tool-loading lazy
  ```
  See [skills/agy-dart/references/error-playbook.md](skills/agy-dart/references/error-playbook.md) for full diagnostics.

</details>

<details>
<summary><strong>Developer local checks (for contributors)</strong></summary>

```bash
npm test                                           # Run the full test suite
npm run verify:pkg                                 # Verify installer import graph & file list
npm run prefix:budget                              # Verify Turn-0 startup token budget
npm run brief:check                                # Verify AI_REVIEW_BRIEF.md metrics match source
node scripts/cache-audit.mjs --workspace . --no-live
npm run cache:simulate
```

After adding or editing tracked modules or tests, keep `scripts/install.mjs` (`RUNTIME_FILES` / `DEVTOOLS_FILES`), `tests/v1.2-hardening.test.mjs` (`computeBriefMetrics(ROOT).testCases`), and `AI_REVIEW_BRIEF.md` (`node scripts/gen-review-brief.mjs --write`) in sync.

</details>

---

## 1.x Release Notes

### v1.22.19

- Retargets 1.x-to-Go migration from Go v2.0.1 to Go v2.0.12 so eligible 1.x installs land directly on the stable Go release with proxy support, bundled `agy-dart-shim`, and per-platform `go-updates/` auto-updates.
- Existing update preferences stay in effect. See [How to Update](#how-to-update) for panel updates and direct Go installation.

Full release history (`v1.1.0` – `v1.22.19`): [**`CHANGELOG.md`**](CHANGELOG.md) · [**GitHub Releases**](https://github.com/zou172866/Antigravity-agy-dart/releases)

---

## Companion Plugin: Pair with `agy-cmd`

While `agy-dart` protects your **token budget, KV cache, and session state**, its zero-dependency companion plugin [**`agy-cmd`**](https://github.com/zou172866/Antigravity-agy-cmd) adds **scope-aware multi-agent routing, Stop-hook auto-retry on failing tests, deterministic Anti-Shortcut integrity guards, and hard Plan Mode approval checks**.

---

## Community, Credits & License

- [**Join the agy-dart group on Telegram**](https://t.me/+dAuPPgKky0FmMDg1) to ask about setup and share tips for saving context.
- **Issues & Pull Requests**: Open a [GitHub Issue](https://github.com/zou172866/Antigravity-agy-dart/issues) for bugs, compatibility reports, or benchmarks. Chinese community groups and sponsorship options are listed in [`README.zh-CN.md`](README.zh-CN.md#社群交流与定制合作).
- **License & Credits**: [MIT License](LICENSE). Incorporates and adapts MIT-licensed code from [INK-Q/agy-fast](https://github.com/INK-Q/agy-fast) and [Domush/antigravity-plugin-context-mode](https://github.com/Domush/antigravity-plugin-context-mode); full attributions and design references are in [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).

## Star History

<a href="https://www.star-history.com/?repos=zou172866%2FAntigravity-agy-dart&type=date&legend=top-left">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="https://api.star-history.com/image?repos=zou172866/antigravity-agy-dart&type=date&theme=dark&legend=top-left" />
    <source media="(prefers-color-scheme: light)" srcset="https://api.star-history.com/image?repos=zou172866/antigravity-agy-dart&type=date&legend=top-left" />
    <img alt="Star History Chart" src="https://api.star-history.com/image?repos=zou172866/antigravity-agy-dart&type=date&legend=top-left" />
  </picture>
</a>
