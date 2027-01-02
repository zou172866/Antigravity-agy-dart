# `agy-dart` — AI 审阅技术简报（AI Review Brief）

> **本文档用途**：面向代码审阅 AI / 架构审计 AI / 安全审查 AI 的高密度项目总览与审阅路线图。对应纯 Go 单一可执行文件架构（`CGO_ENABLED=0`，功能对标上游 `v1.22.17`）。

---

## 1. 项目一句话定位、硬不变量与威胁模型

`agy-dart` 是专为 **Google Antigravity**（并兼容 DeepSeek Harness、Claude Code、Codex）构建的纯 Go 单一二进制上下文优化、Prompt Cache 监测與防卡死插件：合并高频工具调用、截断冗余终端/大文件读入、隔离大输出至本地 SQLite FTS5，并通过生命周期钩子与内置 Sidecar 面板保障对话不断片、不静默烧额度。

### 1.1 审阅时必须核验的 8 条硬不变量

| # | 硬不变量 | 核心实现位置 |
| :-: | :--- | :--- |
| 1 | **纯 Go 静态单二进制（`CGO_ENABLED=0`）**：零 Node.js 运行期依赖，仅静态链接 10 个 MIT/MIT-0/BSD-3-Clause 模块（`ahocorasick`、`coregex`、`go-json`、`go-yaml`、`go-sqlite3`、`go-sqlite3-wasm/v6`、`julianday`、`mvdan.cc/sh/v3`、`golang.org/x/sys`、`golang.org/x/text`） | `go.mod`、`embed.go` |
| 2 | **MIT 净室实现**：核心逻辑全部原创或复用 MIT 上游设计，零 AGPL/BUSL/ELv2 源码 | `THIRD_PARTY_NOTICES.md` |
| 3 | **MCP 单次响应严格 `<= 8.8 KB` UTF-8**：防止超过 Antigravity ~10 KB 落盘阈值，截断不劈裂 UTF-8 多字节字符 | `internal/utf8cap/`、`internal/fasttools/`、`internal/contexttools/` |
| 4 | **JSON-RPC stdio 零污染（0 字节 stderr）**：`hook` 与 `mcp` 角色启动即静默 stderr，防止破坏宿主 JSON-RPC 管道 | `internal/cli/`、`internal/proc/` |
| 5 | **Turn-0 前缀预算与工具 Schema 确定性**：`fasttools` + `contexttools`（`Compact` 剖面）+ `rules/AGENTS.md` + `skills/agy-dart/SKILL.md` 受确定性 SHA-256 指纹与 Token 预算约束 | `internal/devtools/prefix_budget.go`、`internal/stablejson/` |
| 6 | **零轮中提示词前缀污染**：`SessionStart` / `PreToolUse` / `PostToolUse` / `PreInvocation` / `Stop` 不向模型前缀注入动态时间戳或易变状态 | `internal/hooks/` |
| 7 | **Fail-open 与 0-SQLite 快路径**：`Stop`、无管理只读豁免（如 `AGENTS.md`）与损坏 stdin 不新建 SQLite DB 且安全放行 | `internal/hooks/`、`cmd/agy-dart/e2e_test.go` |
| 8 | **SSRF / ReDoS / CSRF / XSS / 敏感文件边界**：Sidecar HTTP 仅绑定 `127.0.0.1` 并校验 CSRF Token；阻断非 loopback 与 `.env` 等敏感文件读取 | `internal/security/`、`internal/sidecar/` |

---

## 2. 架构与控制流总览

- **单一二进制入口（`cmd/agy-dart/main.go`）**：通过子命令分发至 `hook`、`cli-filter`、`mcp`（`fast` / `context` / `unified`）、`sidecar` / `dashboard`、`popout`、`island`、`install` / `uninstall` / `doctor` / `status` / `mode` / `tool-loading`、`outline`、`search`、`slice`、`edit`、`check`、`swarm-brief`、`mcp-config`、`audit`（`cache` / `quota` / `memory` / `prefix-budget` / `harness` / `prompt` / `retro`）、`benchmark`（`cache`）、`version`。
- **内嵌静态资源（`embed.go`）**：将 `sidecars/dashboard/index.html`、`sidecars/dashboard/ui/*`、`popout-island-mac.js`、`context/ui/diagnostics.html`、`skills/`、`rules/`、`dsh/plugin.mjs`、`plugin.json` 直接打包进 Go 二进制。
- **独立伴侣与可选原生组件**：Windows 纯 Go 软件 Direct2D 灵动岛（`internal/islandwin/`，由 Sidecar 以 `agy-dart island` 子进程启动，支持 `amd64` 与 `arm64`，零下载）、macOS JXA AppKit/WKWebView 灵动岛（`sidecars/dashboard/popout-island-mac.js`），以及可选的 Windows C hook 快速前端（`native/hook-fast-win/`，由 `build.ps1` 动态发现 MSVC/WinSDK 构建并在 Windows CI 中作为 `dist/agy-dart-hook.exe` 上传，缺失时自动走 Go 主二进制）。

---

## 3. 代码地图（Go Packages）

| 包路径 | 职责 |
| :--- | :--- |
| `cmd/agy-dart/` | CLI 分发入口与黑盒 E2E 测试（`TestE2EBinary`、`TestE2ESidecarAppMode`、`TestE2EHookContract`、`TestE2EAuditAndBenchmark`、`TestE2EIsland`） |
| `internal/cli/` | 命令行参数解析与 `SilentStderr()` 角色隔离 |
| `internal/hooks/` | `session-start`、`pre-tool-use`（含 N1 复合命令拦截与敏感文件防护）、`post-tool-use`、`pre-invocation`、`stop` |
| `internal/clifilter/` & `internal/filters/` | 声明式 CLI 输出压缩规则（含内置 `gradle`、全局 `~/.agy-dart/filters.json`、TAP 指令保真）与自调用防重入（F7） |
| `internal/fasttools/` & `internal/search/` & `internal/index/` | `batch_search`、`apply_edits`、`read_slices`、`run_checks` 與工作区索引 |
| `internal/contexttools/` & `internal/mcp/` | `ctx_batch`、`ctx_execute`、`ctx_index`、`ctx_search`、`ctx_stats`、`ctx_doctor`、`ctx_purge`、`ctx_resume` |
| `internal/store/` | 纯 Go SQLite WAL + FTS5（Porter + Trigram RRF，schema v3 / `user_version = 156`） |
| `internal/sidecar/` & `internal/watchdog/` & `internal/quota/` | Sidecar Web UI 服务器、Stall Watchdog、配额监测與灵动岛联动 |
| `internal/islandwin/` | Windows 纯 Go 软件 Direct2D 灵动岛核心域、渲染器与 Win32 宿主（`amd64`/`arm64`） |
| `internal/devtools/` & `internal/transcript/` & `internal/checkid/` | `audit`（`cache`/`quota`/`memory`/`prefix-budget`/`harness`/`retro`）、`benchmark`（`cache`）与检查命令身份判定 |
| `internal/installer/` | 跨宿主安装器（Antigravity、DeepSeek Harness、Claude Code、Codex） |
| `internal/archtest/` | 架构边界、许可证、`THIRD_PARTY_NOTICES.md` 与 Web 安全不变量静态测试 |
| `native/hook-fast-win/` | 可选 Windows C hook 快速前端（`build.ps1` 动态发现 MSVC/WinSDK；已在 Windows CI 构建并上传 `dist/agy-dart-hook.exe`） |

---

## 4. 一键验证命令

```bash
gofmt -l cmd internal conformance embed.go embed_test.go
CGO_ENABLED=0 go vet ./...
CGO_ENABLED=0 go build -ldflags="-s -w" -o agy-dart ./cmd/agy-dart
CGO_ENABLED=0 AGY_DART_BIN="$PWD/agy-dart" AGY_DART_REQUIRE_P0=1 go test -count=1 ./...
./agy-dart audit prefix-budget --json
./agy-dart audit cache --workspace . --no-live --json
./agy-dart audit harness --workspace . --json
./agy-dart benchmark cache --local --recent 5 --json
```
