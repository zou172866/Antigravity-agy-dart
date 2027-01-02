## agy-dart v2.0.13

### 本次更新了什么

- **终端命令安全防线全面加固。** 命令审查改用标准 Bash/POSIX 语法树解析，补齐复合命令前缀、`$'...'` 引号与命令替换嵌套等绕过场景，并将钩子运行期异常策略调整为保守拦截，同时修复大文件读取判断在特殊语法下的误放行。
- **架构深度瘦身与解析器统一。** 合并多处重复的轨迹解析、用户输入去重、索引切片、灵动岛快照解码与前端交接提示逻辑；DeepSeek Harness（DSH）配置验证改用纯 MIT 开源 YAML 解析库，全仓生产代码净减约 2,800 行，同时新增 4,200+ 行回归与黑盒验证测试。
- **全仓架构与合规门禁生效。** 补齐跨包分层规则、静态链接依赖许可证白名单（严格限定 MIT / MIT-0 / BSD-3）及审计退出码校验，并将其接入六平台自动化构建流水线；MCP 启动器保持零加密依赖且内存占用零增长。
- **新增可选的新一代 SQLite 157 索引引擎。** 引入外部内容 FTS5 结构与原子化离线迁移/回滚工具，在索引速度、分片窗口查询与磁盘占用上均显著优化；默认仍保持 156 格式以保障与旧版本完全兼容，支持平滑过渡。
- **修复交接指令中的末尾文件名与未确认工作区保护。** 生成 `/compact` 指令时保留结尾文件名，并在工作区尚未确认时避免误引用不相关上下文。

### 怎么更新

**Antigravity**　请先备份插件目录和 `~/.agy-dart`。Go v2.0.7 至 v2.0.12 可在面板中点击「检查更新」和「立即更新」，或直接运行下方安装脚本升级到 v2.0.13，安装完成后重启 Antigravity。面板的自动安装设置和现有偏好保持原样。

**Codex 和 DeepSeek Harness（DSH）**　默认在后台检查更新。已开启自动更新的用户可以继续当前对话，等旧进程退出后重新打开宿主即可使用新版；已有的关闭设置继续生效，配置、技能和数据库保持原样。

手动升级前请备份配置、插件目录和 `~/.agy-dart`。从本页下载适合系统和架构的主程序，用 `SHA256SUMS.txt` 核对文件后，运行 `install --target codex` 或 `install --target dsh`，保留原来的 `--profile` 和 `--mcp-only` 选项。使用独立 `agy-dart-codex/bin/` 和同级 `profile` 的用户只需替换原程序。

要关闭自动更新，可在 DART 进程的 `~/.agy-dart/config.json` 中设置 `"autoUpdateInstall": false`，或设置环境变量 `AGY_DART_AUTO_UPDATE_INSTALL=0`。独立 Codex 的配置文件在 `agy-dart-codex/profile/.agy-dart/config.json`。最近的检查结果保存在同一目录的 `mcp-update.json`。

**旧版 Go 用户使用兼容面板**

1. 按系统和架构下载下表中的程序。用同一发布页的 `SHA256SUMS.txt` 核对文件。macOS 和 Linux 请先用 `chmod +x` 给文件加执行权限。
2. 在终端运行下载的文件。默认更新全局安装。只更新某个项目时，在项目根目录运行该文件并加 `--project`。
3. 核对终端显示的安装目录，打开它打印的本机地址，点击「检查更新」和「立即更新」。保持终端和面板开启，直到显示更新成功。

| 兼容面板 | x64 | ARM64 |
| --- | --- | --- |
| Windows | [下载](https://github.com/zou172866/Antigravity-agy-dart/releases/download/v2.0.13/agy-dart-upgrade-windows-amd64.exe) | [下载](https://github.com/zou172866/Antigravity-agy-dart/releases/download/v2.0.13/agy-dart-upgrade-windows-arm64.exe) |
| macOS | [下载](https://github.com/zou172866/Antigravity-agy-dart/releases/download/v2.0.13/agy-dart-upgrade-darwin-amd64) | [下载](https://github.com/zou172866/Antigravity-agy-dart/releases/download/v2.0.13/agy-dart-upgrade-darwin-arm64) |
| Linux | [下载](https://github.com/zou172866/Antigravity-agy-dart/releases/download/v2.0.13/agy-dart-upgrade-linux-amd64) | [下载](https://github.com/zou172866/Antigravity-agy-dart/releases/download/v2.0.13/agy-dart-upgrade-linux-arm64) |

**安装脚本**

首次安装或需要手动重装时，以下命令会校验下载文件，更新全局插件，并可能同步已有的 GEMINI_HOME 和 T3 配置。

Windows PowerShell

```powershell
irm https://raw.githubusercontent.com/zou172866/Antigravity-agy-dart/v2.0.13/install.ps1 | iex
```

macOS / Linux

```sh
curl -fsSL https://raw.githubusercontent.com/zou172866/Antigravity-agy-dart/v2.0.13/install.sh | sh
```

单项目手动安装请下载对应平台的主程序，在项目根目录运行 `install --project`。主程序的文件名以 `agy-dart-windows-`、`agy-dart-darwin-` 或 `agy-dart-linux-` 开头。

### English Summary

- Hardened shell command security inspection using an AST-based POSIX/Bash parser, closing compound-command prefix, ANSI-C quoting, and command-substitution bypasses while switching hook panic recovery to fail-closed.
- Consolidated duplicated parsers and helper layers across transcript analysis, handoff deduplication, outline/search indexing, Dynamic Island JSON decoding, frontend handoff prompt rendering, and DeepSeek Harness YAML verification (now backed by a pure-MIT YAML parser), reducing net production Go code by ~2,800 lines while adding 4,200+ lines of regression and black-box conformance tests.
- Activated full-module architecture boundary checks, static-link MIT/BSD license allowlist enforcement, strict audit exit codes, and black-box P0 security gates in CI with zero writable memory growth in the zero-crypto MCP shim across all six targets.
- Added an opt-in SQLite schema 157 external-content FTS5 engine with kernel-atomic offline migration and rollback tooling while keeping schema 156 as the default for full backwards compatibility.
- Preserved trailing filenames and guarded unverified workspaces when generating `/compact` commands.

<details>
<summary>技术细节与验证 / Technical Details & Verification</summary>

- **安全与解析核心**：引入 BSD-3 许可的 `mvdan.cc/sh/v3` (`v3.15.0`) 统一替换手写 Shell 词法拆分，覆盖 `time;` / `coproc` 复合前置、`$'...'` 引用与 `$(...)` 命令替换；`internal/hooks/runner.go` 异常恢复切换为 fail-closed；`internal/security/regex.go` 清理死路径 `regex_part2.go` 并统一使用线性正则引擎 `coregex`。
- **模块瘦身与 MIT YAML 迁移**：`internal/installer/target_dsh.go` 改用 MIT 许可的 `github.com/goccy/go-yaml` (`v1.19.2`，零传递依赖)，精简 716 行手写 YAML 解析逻辑并新增 56 组标量/Tab 一致性回归测试；合并 `internal/transcript`、`internal/handoff`、`internal/index`、`internal/outline`、`internal/islandwin/snapshot_json.go`、`internal/sidecar` 与 `web/src/dashboard/handoff-prompt.ts` 重复实现；`THIRD_PARTY_NOTICES.md` 与 `internal/archtest/licenses_test.go` 同步登记全部 10 个静态链接依赖。
- **SQLite Schema 157-A2**：`internal/store/schema.go`、`internal/store/migrate157.go` 与 `internal/sqlite/backup.go` 实现外部内容 FTS5（`chunk_meta` + 批触发器 + 写保护触发器）与单快照原子迁移/回滚（基于 `os.Link` 无覆盖发布与全表内容校验）；默认保持 `defaultFreshSchema157 = false` 分阶段发布以保障旧版 156 进程完全兼容。实测 238 项作用域三方等价测试全过、18 组 6 阶段 `SIGKILL` 断电注入全过，索引提速 24.1%、窗口读取 P95 降低 49.8%、紧凑库体积缩小 19.9%。
- **验证门禁**：通过全量 `CGO_ENABLED=0 go test -count=1 ./...`（含 `conformance/` 黑盒 Golden 与 `AGY_DART_REQUIRE_P0=1` 强测）、4 套形式化正反验模型（`index-coherence`、`compaction-recovery`、`handoff-island`、`watchdog-quota`）、前端 `bun run verify` 与 `gen-ui-types` 零漂移校验、六平台 `agy-dart-shim` 零可写段增长测量、`desktope2e --check-features`、DSH/宿主适配器/v1 迁移测试、多轮独立跨模型审查以及六平台隔离打包与安装冒烟检查。

</details>
