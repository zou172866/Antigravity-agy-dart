## agy-dart v2.0.15

### 本次更新了什么

- **修复豁免文件类型与桌面弹窗回显。** 面板默认豁免类型现在会正确回显内置的 6 组常用文件，点击重置也会恢复默认 6 组；卡死监控、缓存续温提醒和后台偷烧提醒三个桌面弹窗开关已拆开独立保存与回显，不再在数据库已开启时仍显示「关」。
- **修复悬浮小窗关闭后卡死与重复多开。** 关闭顶部悬浮窗后，面板按钮会自动恢复为未打开状态；小窗已经打开时再次点击会优先唤起已有窗口，不再反复开出多个分身。
- **修复窄侧边栏续温菜单被裁切与小窗默认变英文。** 窄侧边栏里展开「自动续温」菜单时会自动贴边对齐到可视区域内，左半边不再被硬切；打开悬浮小窗时会同步主面板当前语言，未保存语言设置时也不再强制切回英文。
- **补齐代理 IPv6 虚拟地址支持。** 开启虚拟地址放行后，除 IPv4 外现已同步识别常见代理工具分配的 IPv6 虚拟地址段，避免代理网络环境下被误判拦截。
- **修复无工作区主对话被误标为子智能体。** 对话内容里仅提及子智能体相关字样时，不再把无工作区的主对话误判成子智能体，已有残留误标也会自动纠偏，避免面板跟错窗口。

### 怎么更新

**Antigravity**　请先备份插件目录和 `~/.agy-dart`。Go v2.0.7 至 v2.0.14 可在面板中点击「检查更新」和「立即更新」，或直接运行下方安装脚本升级到 v2.0.15，安装完成后重启 Antigravity。面板的自动安装设置和现有偏好保持原样。

**Codex 和 DeepSeek Harness（DSH）**　默认在后台检查更新。已开启自动更新的用户可以继续当前对话，等旧进程退出后重新打开宿主即可使用新版；已有的关闭设置继续生效，配置、技能和数据库保持原样。

手动升级前请备份配置、插件目录和 `~/.agy-dart`。从本页下载适合系统和架构的主程序，用 `SHA256SUMS.txt` 核对文件后，运行 `install --target codex` 或 `install --target dsh`，保留原来的 `--profile` 和 `--mcp-only` 选项。使用独立 `agy-dart-codex/bin/` 和同级 `profile` 的用户只需替换原程序。

要关闭自动更新，可在 DART 进程的 `~/.agy-dart/config.json` 中设置 `"autoUpdateInstall": false`，或设置环境变量 `AGY_DART_AUTO_UPDATE_INSTALL=0`。独立 Codex 的配置文件在 `agy-dart-codex/profile/.agy-dart/config.json`。最近的检查结果保存在同一目录的 `mcp-update.json`。

**旧版 Go 用户使用兼容面板**

1. 按系统和架构下载下表中的程序。用同一发布页的 `SHA256SUMS.txt` 核对文件。macOS 和 Linux 请先用 `chmod +x` 给文件加执行权限。
2. 在终端运行下载的文件。默认更新全局安装。只更新某个项目时，在项目根目录运行该文件并加 `--project`。
3. 核对终端显示的安装目录，打开它打印的本机地址，点击「检查更新」和「立即更新」。保持终端和面板开启，直到显示更新成功。

| 兼容面板 | x64 | ARM64 |
| --- | --- | --- |
| Windows | [下载](https://github.com/zou172866/Antigravity-agy-dart/releases/download/v2.0.15/agy-dart-upgrade-windows-amd64.exe) | [下载](https://github.com/zou172866/Antigravity-agy-dart/releases/download/v2.0.15/agy-dart-upgrade-windows-arm64.exe) |
| macOS | [下载](https://github.com/zou172866/Antigravity-agy-dart/releases/download/v2.0.15/agy-dart-upgrade-darwin-amd64) | [下载](https://github.com/zou172866/Antigravity-agy-dart/releases/download/v2.0.15/agy-dart-upgrade-darwin-arm64) |
| Linux | [下载](https://github.com/zou172866/Antigravity-agy-dart/releases/download/v2.0.15/agy-dart-upgrade-linux-amd64) | [下载](https://github.com/zou172866/Antigravity-agy-dart/releases/download/v2.0.15/agy-dart-upgrade-linux-arm64) |

**安装脚本**

首次安装或需要手动重装时，以下命令会校验下载文件，更新全局插件，并可能同步已有的 GEMINI_HOME 和 T3 配置。

Windows PowerShell

```powershell
irm https://raw.githubusercontent.com/zou172866/Antigravity-agy-dart/v2.0.15/install.ps1 | iex
```

macOS / Linux

```sh
curl -fsSL https://raw.githubusercontent.com/zou172866/Antigravity-agy-dart/v2.0.15/install.sh | sh
```

单项目手动安装请下载对应平台的主程序，在项目根目录运行 `install --project`。主程序的文件名以 `agy-dart-windows-`、`agy-dart-darwin-` 或 `agy-dart-linux-` 开头。

### English Summary

- Restores the default 6 exempt file categories (and reset behavior) in preferences, and independently persists and echoes all three desktop notification toggles (watchdog, TTL keepalive, and safety burn alert).
- Enforces Go popout singleton locking and child-exit synchronization so closing the floating island resets the dashboard button state and repeated clicks focus the existing window instead of spawning duplicates.
- Clamps keepalive popovers inside narrow sidebars and syncs the dashboard locale when opening popouts without forcing an English fallback.
- Allows RFC 5180 IPv6 Fake-IP addresses under `AllowFakeIP`, tightens headless subagent transcript detection, and self-heals mislabeled no-workspace primary leases.

<details>
<summary>技术细节与验证 / Technical Details & Verification</summary>

- **豁免默认 6 组**：`internal/store/preferences.go` 定义 `defaultActiveCategories`（`images`/`documents`/`models3d`/`music`/`video`/`archives`），未配置 `exempt_categories` 时回退默认 6 组（保留显式 `[]` 全取消），`SetExemptions("reset")` 恢复默认 6 组并清空自定义扩展名。
- **三路桌面弹窗持久化与回显**：`internal/store/metakeys.go` 新增 `KeyWatchdogDesktopNotify()`（`watchdog:desktop_notify`）、`KeyTTLDesktopNotify()`（`cache:ttl_desktop_notify`）、`KeySafetyDesktopNotify()`（`safety_desktop_notify`）与 `ParseMetaBool`；`internal/watchdog/monitor.go`、`internal/hooks/stop.go` 与 `internal/sidecar/{api_types,service,service_part2}.go` 新增 `setTtlDesktopNotify` / `setSafetyDesktopNotify` 与 `desktopNotifyEnabled` / `ttlDesktopNotifyEnabled` 字段；前端 `web/src/dashboard/store.ts` 与 `WatchdogBand.tsx` 解耦三个开关并双向回显。
- **IPv6 Fake-IP 放行**：`internal/security/ssrf.go` 在 `AllowFakeIP` 的 DNS 解析路径补齐 `2001:2::/48`（RFC 5180）校验，继续拦截直连 IPv6 字面量、`AllowFakeIP=false` 与 ULA `fc00::/7`。
- **窄栏续温弹窗与悬浮窗语言**：`web/src/dashboard/components/KeepaliveControls.tsx` 新增 `useClampPopoverToViewport` 并接入 `Topbar.tsx` / `KvCacheBand.tsx`；`web/src/dashboard/store.ts` 打开小窗时透传 `theme`/`palette`/`lang`；`internal/sidecar/popout.go` 仅在 `uiLang` 非默认来源时读取配置，未配置时不再强塞 `"en"`。
- **无工作区主对话子智能体误判修复**：`internal/hooks/stop.go` 收紧无头子智能体特征正则并规范化 `CORTEX_STEP_TYPE_` 步骤类型；当 `conversation_summaries.db` 明确判定非子智能体且无显式父会话信号时，自动清除租约与 `session_workspace` 上残留的 `IsSubagent` 标记。
- **Go 版悬浮窗单例锁与退出回调**：`internal/sidecar/popout.go` 在锁内维护 `child`/`open`/`opening` 与 `watchChild` 异步 `cmd.Wait()` 退出回调，输出 `PopoutStatus.Open` 与 `FocusedExisting`；`web/src/dashboard/store.ts` 在 `applyIslandStatusSync` 中同步 `st.open` 复位按钮状态。
- **验证**：`go run ./cmd/gen-ui-types` 零漂移；`bun run verify`（`tsc`、安全审计、7 套件 69/69 Vitest 与产物构建）全绿；`gofmt -l` 与 `CGO_ENABLED=0 go vet ./...` 零问题；全仓 50 个 Go 包 `go test -count=1 ./...`（含 `AGY_DART_REQUIRE_P0=1`）全通过，并通过 `--go-beta` 严格预检。

</details>
