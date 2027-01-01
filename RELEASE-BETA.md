## agy-dart v2.0.12

### 本次更新了什么

- **右侧面板 KV 缓存指标恢复完整显示（#62）。** 补齐命中率、失效次数、重算浪费、最近失效原因、上下文结构占比与近 24 轮明细；修正灵动岛剩余时间未知时的倒计时计算，手动锁定会话时不再被旧快照冲掉。
- **单会话上下文省流统计不再长期显示 0%（#62）。** 补齐工具完成后的记账同步与安全回放归属，多目录工作区也能准确记到当前对话下；当前对话尚无记录时，面板可直接一键切到「应用」或「历史总计」。
- **交接称呼设置重启不再丢失（#61）。** 称呼偏好现在统一持久化到本机数据库，并兼容读取旧版配置，快速切换或关闭页面时也不会被旧请求覆盖。
- **网页端与 Windows 灵动岛复制的 `/compact` 指令完全一致（#61）。** 侧边面板与弹出窗现在统一优先使用服务端生成的 `/compact` 文案。

### 怎么更新

**Antigravity**　请先备份插件目录和 `~/.agy-dart`。Go v2.0.7 至 v2.0.11 可在面板中点击「检查更新」和「立即更新」，安装完成后重启 Antigravity。面板的自动安装设置和现有偏好保持原样。

**Codex 和 DeepSeek Harness（DSH）**　默认在后台检查更新。已开启自动更新的用户可以继续当前对话，等旧进程退出后重新打开宿主即可使用新版；已有的关闭设置继续生效，配置、技能和数据库保持原样。

手动升级前请备份配置、插件目录和 `~/.agy-dart`。从本页下载适合系统和架构的主程序，用 `SHA256SUMS.txt` 核对文件后，运行 `install --target codex` 或 `install --target dsh`，保留原来的 `--profile` 和 `--mcp-only` 选项。使用独立 `agy-dart-codex/bin/` 和同级 `profile` 的用户只需替换原程序。

要关闭自动更新，可在 DART 进程的 `~/.agy-dart/config.json` 中设置 `"autoUpdateInstall": false`，或设置环境变量 `AGY_DART_AUTO_UPDATE_INSTALL=0`。独立 Codex 的配置文件在 `agy-dart-codex/profile/.agy-dart/config.json`。最近的检查结果保存在同一目录的 `mcp-update.json`。

**旧版 Go 用户使用兼容面板**

1. 按系统和架构下载下表中的程序。用同一发布页的 `SHA256SUMS.txt` 核对文件。macOS 和 Linux 请先用 `chmod +x` 给文件加执行权限。
2. 在终端运行下载的文件。默认更新全局安装。只更新某个项目时，在项目根目录运行该文件并加 `--project`。
3. 核对终端显示的安装目录，打开它打印的本机地址，点击「检查更新」和「立即更新」。保持终端和面板开启，直到显示更新成功。

| 兼容面板 | x64 | ARM64 |
| --- | --- | --- |
| Windows | [下载](https://github.com/zou172866/Antigravity-agy-dart/releases/download/v2.0.12/agy-dart-upgrade-windows-amd64.exe) | [下载](https://github.com/zou172866/Antigravity-agy-dart/releases/download/v2.0.12/agy-dart-upgrade-windows-arm64.exe) |
| macOS | [下载](https://github.com/zou172866/Antigravity-agy-dart/releases/download/v2.0.12/agy-dart-upgrade-darwin-amd64) | [下载](https://github.com/zou172866/Antigravity-agy-dart/releases/download/v2.0.12/agy-dart-upgrade-darwin-arm64) |
| Linux | [下载](https://github.com/zou172866/Antigravity-agy-dart/releases/download/v2.0.12/agy-dart-upgrade-linux-amd64) | [下载](https://github.com/zou172866/Antigravity-agy-dart/releases/download/v2.0.12/agy-dart-upgrade-linux-arm64) |

**安装脚本**

首次安装或需要手动重装时，以下命令会校验下载文件，更新全局插件，并可能同步已有的 GEMINI_HOME 和 T3 配置。

Windows PowerShell

```powershell
irm https://raw.githubusercontent.com/zou172866/Antigravity-agy-dart/v2.0.12/install.ps1 | iex
```

macOS / Linux

```sh
curl -fsSL https://raw.githubusercontent.com/zou172866/Antigravity-agy-dart/v2.0.12/install.sh | sh
```

单项目手动安装请下载对应平台的主程序，在项目根目录运行 `install --project`。主程序的文件名以 `agy-dart-windows-`、`agy-dart-darwin-` 或 `agy-dart-linux-` 开头。

### English Summary

- Restored all seven missing KV-cache KPI fields on the dashboard, kept TTL fallback paired with the same data source, and prevented stale island snapshots from clearing an explicit session lock (#62).
- Fixed per-conversation context savings attribution by eliminating MCP event flush races, expanding multi-root hook claiming, adding replay-safe transcript reconciliation, and surfacing scope switch buttons when a chat has no savings yet (#62).
- Persisted handoff greeting preferences transactionally in SQLite with legacy Node key compatibility, SSR hydration, and serialized keepalive-safe frontend syncing, and unified copied `/compact` commands across the web dashboard, popout, and Windows Dynamic Island (#61).

<details>
<summary>技术细节与验证 / Technical Details & Verification</summary>

- `/api/cache-diag` 补齐 `idleSec`、`cacheHitRatePct`、`bustCount`、`rePrefillWasteTokens`、`latestBustReason`、`recentTurns`（近 24 轮）与 `compositionBreakdown`，前端将近轮次计数移至柱状图标题栏以免与全轮次加权命中率混淆。
- MCP `recordEventAsync` 对带认领指纹的事件增加 600ms 有界落库等待；`PostToolUse` 扩展输出容器提取与多根目录校验；`PreInvocation` 新增基于 32 位 `executionReceipt` 与跨目录/时间超集窗口（`[-2m, +2s]`）上限保护的幂等补认领，防止并发会话串账或清理后重认领。
- `ui:appearance` 采用事务局部合并并兼容读取旧版 `ui:handoff_greeting` 与 `themeMode`；前端称呼同步改用单一状态泵、`AbortController` 与串行 `keepalive`，避免离页或恢复时的过时覆盖。
- 回归验证覆盖全套 Go 测试（`CGO_ENABLED=0 go test -count=1 ./...` 含二进制 E2E）、前端 `bun run verify`（66/66）、`audit prefix-budget`/`cache`/`harness`、六平台打包预检与独立跨模型复审。

</details>
