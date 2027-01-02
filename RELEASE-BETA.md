## agy-dart v2.0.14

### 本次更新了什么

- **自动续温用满后可自动恢复（#66）。** 以前单会话续温次数达到上限后会一直停在已耗尽状态；现在你继续发送新一轮真实对话时，续温次数会自动清零并重新生效。后台任务等待期间仍保持保守跳过策略。
- **恢复自定义加热次数与间隔（#65）。** 全局与单对话菜单现在都支持自定义次数（1–20 次）和自定义时间间隔（自动 / 4 / 9 / 15 分钟 / 自定义 1–60 分钟），切换会话时自动关掉旧弹窗防止误改，原有非整分钟间隔（如 90 秒）未修改时也不会被误改成整分钟。
- **修复悬浮小窗语言不同步（#65）。** 打开悬浮小窗时会正确继承主面板保存的中英文设置，小窗置顶按钮也已接入中英文显示，点置顶不会再把主面板的中文覆盖成英文。
- **减少无关 PR 的重复 CI 检查（#60）。** 仅在改动相关文件时运行独立 macOS 灵动岛检查，并将与操作系统无关的静态检查收敛到 Linux 执行，保留完整跨平台验证覆盖。

### 怎么更新

**Antigravity**　请先备份插件目录和 `~/.agy-dart`。Go v2.0.7 至 v2.0.13 可在面板中点击「检查更新」和「立即更新」，或直接运行下方安装脚本升级到 v2.0.14，安装完成后重启 Antigravity。面板的自动安装设置和现有偏好保持原样。

**Codex 和 DeepSeek Harness（DSH）**　默认在后台检查更新。已开启自动更新的用户可以继续当前对话，等旧进程退出后重新打开宿主即可使用新版；已有的关闭设置继续生效，配置、技能和数据库保持原样。

手动升级前请备份配置、插件目录和 `~/.agy-dart`。从本页下载适合系统和架构的主程序，用 `SHA256SUMS.txt` 核对文件后，运行 `install --target codex` 或 `install --target dsh`，保留原来的 `--profile` 和 `--mcp-only` 选项。使用独立 `agy-dart-codex/bin/` 和同级 `profile` 的用户只需替换原程序。

要关闭自动更新，可在 DART 进程的 `~/.agy-dart/config.json` 中设置 `"autoUpdateInstall": false`，或设置环境变量 `AGY_DART_AUTO_UPDATE_INSTALL=0`。独立 Codex 的配置文件在 `agy-dart-codex/profile/.agy-dart/config.json`。最近的检查结果保存在同一目录的 `mcp-update.json`。

**旧版 Go 用户使用兼容面板**

1. 按系统和架构下载下表中的程序。用同一发布页的 `SHA256SUMS.txt` 核对文件。macOS 和 Linux 请先用 `chmod +x` 给文件加执行权限。
2. 在终端运行下载的文件。默认更新全局安装。只更新某个项目时，在项目根目录运行该文件并加 `--project`。
3. 核对终端显示的安装目录，打开它打印的本机地址，点击「检查更新」和「立即更新」。保持终端和面板开启，直到显示更新成功。

| 兼容面板 | x64 | ARM64 |
| --- | --- | --- |
| Windows | [下载](https://github.com/zou172866/Antigravity-agy-dart/releases/download/v2.0.14/agy-dart-upgrade-windows-amd64.exe) | [下载](https://github.com/zou172866/Antigravity-agy-dart/releases/download/v2.0.14/agy-dart-upgrade-windows-arm64.exe) |
| macOS | [下载](https://github.com/zou172866/Antigravity-agy-dart/releases/download/v2.0.14/agy-dart-upgrade-darwin-amd64) | [下载](https://github.com/zou172866/Antigravity-agy-dart/releases/download/v2.0.14/agy-dart-upgrade-darwin-arm64) |
| Linux | [下载](https://github.com/zou172866/Antigravity-agy-dart/releases/download/v2.0.14/agy-dart-upgrade-linux-amd64) | [下载](https://github.com/zou172866/Antigravity-agy-dart/releases/download/v2.0.14/agy-dart-upgrade-linux-arm64) |

**安装脚本**

首次安装或需要手动重装时，以下命令会校验下载文件，更新全局插件，并可能同步已有的 GEMINI_HOME 和 T3 配置。

Windows PowerShell

```powershell
irm https://raw.githubusercontent.com/zou172866/Antigravity-agy-dart/v2.0.14/install.ps1 | iex
```

macOS / Linux

```sh
curl -fsSL https://raw.githubusercontent.com/zou172866/Antigravity-agy-dart/v2.0.14/install.sh | sh
```

单项目手动安装请下载对应平台的主程序，在项目根目录运行 `install --project`。主程序的文件名以 `agy-dart-windows-`、`agy-dart-darwin-` 或 `agy-dart-linux-` 开头。

### English Summary

- Automatically resets exhausted TTL keepalive counters and pending/cold-miss flags on genuine new user turns while preserving the conservative `stopped_bg_pending` guard (#66).
- Restores custom keepalive count (1–20) and interval (Auto / 4m / 9m / 15m / custom 1–60m) controls across global and per-conversation menus, closes stale drafts on conversation switches, and preserves non-minute intervals when unchanged (#65).
- Hydrates and syncs saved `ui:lang` preferences into popout windows (removing the default macOS `?lang=en` override), guards unrelated `prefsSeq` updates from overwriting dashboard locale, and localizes the pin toggle button (#65).
- Path-gates the standalone macOS island smoke job on PRs and deduplicates OS-independent static checks onto Linux without reducing cross-OS coverage (#60).

<details>
<summary>技术细节与验证 / Technical Details & Verification</summary>

- **#66 自动续温清零**：复用 `lease.LastUserTurnTs` 单通道信号（不新增数据库键或跨进程写 `context.db.keepalive.json`）；在 `internal/watchdog/monitor.go` 的 `Tick` 与 `KeepaliveInfo` 中对比 `LastUserTurnTs > max(LastSentTs, LastAttemptTs, LastIdleAnchorTs)`，并在 `internal/hooks/pre_invocation.go` 补齐 `StallWatchdog=false && TTLKeepalive=true` 场景的时间戳推进。新增重启落盘直查测试与钩子测试。
- **#65 自定义续温控件与小窗语言**：后端新增 `cache:ttl_keepalive_global_interval_sec`（`internal/store/metakeys.go`），在 `ActionSetGlobalKA` 中独立校验并持久化 `maxCount` / `intervalSec`，并更新 `internal/watchdog/plan.go` 优先级与 `api-contract.d.ts`；前端新增共享 `KeepaliveControls.tsx`，在 `Topbar.tsx` 绑定会话 ID 并在 `store.ts` 切换会话时收起弹窗；`exactMinutesDraft` + `intervalDirty` 防止非整分钟间隔被四舍五入误改；`page.go` 输出 `lang` 与 `data-saved-lang`，`popout.go` 仅在显式请求时附加 `?lang=`，`store.ts` 记录 `lastSyncedStatusLang` 防止置顶等无关偏好覆盖主面板语言，`#popout-pin-btn` 接入 `popoutPinLabel`/`popoutPinnedLabel`。
- **#60 CI 优化**：`scripts/ci-scope.mjs` 输出 `mac_island` 并在 `.github/workflows/ci.yml` 门控 `verify-island-mac`（默认 fail-open）；将纯跨平台 `desktope2e --check-features` 与 `dsh/plugin.test.mjs` 收敛至 `runner.os == 'Linux'`。
- **验证**：经独立 Codex 6.3 Ultra 只读复核与二轮修正；通过 `gofmt -l`、`CGO_ENABLED=0 go vet ./...`、`go test -count=1 ./internal/{watchdog,hooks,sidecar,store,keepalive,lease}/...`、前端 `bun run verify`（含 `tsc`、安全检查、68/68 Vitest 与产物重建）及 `ci-scope.test.mjs` / `dsh/plugin.test.mjs`。

</details>
