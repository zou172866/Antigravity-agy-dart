## agy-dart v2.0.11

### 本次更新了什么

- **压缩对话后，助手会提醒你核对有冲突的任务。** 如果两份记录无法确定哪份更新，即使没有一项能确认，也会提示检查原计划。明确完成的任务仍保持完成。
- **长计划的交接更可靠。** 即使前五项相同，系统也会核对未完成任务的总数和后续条目，减少把尚未确认的计划当成全部完成的情况。
- **搜索结果的行号更准确。** 新建索引时，下一段代码的声明行不再算入上一段。
- **中文摘要更易读。** 日志、文本索引标题和额度诊断信息在长度限制处保留完整字符。

### 怎么更新

**Antigravity**　请先备份插件目录和 `~/.agy-dart`。Go v2.0.7 至 v2.0.10 可在面板中点击「检查更新」和「立即更新」，安装完成后重启 Antigravity。面板的自动安装设置保持原样。

**Codex 和 DeepSeek Harness（DSH）**　从 v2.0.10 开始默认在后台检查更新。已开启自动更新的用户可以继续当前对话。等旧进程退出后，重新打开宿主即可使用新版。已有的关闭设置继续生效。更新会保留宿主配置、技能和数据库。

手动升级前请备份配置、插件目录和 `~/.agy-dart`。从本页下载适合系统和架构的主程序，用 `SHA256SUMS.txt` 核对文件后，运行 `install --target codex` 或 `install --target dsh`，保留原来的 `--profile` 和 `--mcp-only` 选项。使用独立 `agy-dart-codex/bin/` 和同级 `profile` 的用户只需替换原程序。其他共用该程序的工具也会使用新版。

要关闭自动更新，可在 DART 进程的 `~/.agy-dart/config.json` 中设置 `"autoUpdateInstall": false`，或设置环境变量 `AGY_DART_AUTO_UPDATE_INSTALL=0`。独立 Codex 的配置文件在 `agy-dart-codex/profile/.agy-dart/config.json`。最近的检查结果保存在同一目录的 `mcp-update.json`。

**旧版 Go 用户使用兼容面板**

1. 按系统和架构下载下表中的程序。用同一发布页的 `SHA256SUMS.txt` 核对文件。macOS 和 Linux 请先用 `chmod +x` 给文件加执行权限。
2. 在终端运行下载的文件。默认更新全局安装。只更新某个项目时，在项目根目录运行该文件并加 `--project`。
3. 核对终端显示的安装目录，打开它打印的本机地址，点击「检查更新」和「立即更新」。保持终端和面板开启，直到显示更新成功。

| 兼容面板 | x64 | ARM64 |
| --- | --- | --- |
| Windows | [下载](https://github.com/zou172866/Antigravity-agy-dart/releases/download/v2.0.11/agy-dart-upgrade-windows-amd64.exe) | [下载](https://github.com/zou172866/Antigravity-agy-dart/releases/download/v2.0.11/agy-dart-upgrade-windows-arm64.exe) |
| macOS | [下载](https://github.com/zou172866/Antigravity-agy-dart/releases/download/v2.0.11/agy-dart-upgrade-darwin-amd64) | [下载](https://github.com/zou172866/Antigravity-agy-dart/releases/download/v2.0.11/agy-dart-upgrade-darwin-arm64) |
| Linux | [下载](https://github.com/zou172866/Antigravity-agy-dart/releases/download/v2.0.11/agy-dart-upgrade-linux-amd64) | [下载](https://github.com/zou172866/Antigravity-agy-dart/releases/download/v2.0.11/agy-dart-upgrade-linux-arm64) |

**安装脚本**

首次安装或需要手动重装时，以下命令会校验下载文件，更新全局插件，并可能同步已有的 GEMINI_HOME 和 T3 配置。

Windows PowerShell

```powershell
irm https://raw.githubusercontent.com/zou172866/Antigravity-agy-dart/v2.0.11/install.ps1 | iex
```

macOS / Linux

```sh
curl -fsSL https://raw.githubusercontent.com/zou172866/Antigravity-agy-dart/v2.0.11/install.sh | sh
```

单项目手动安装请下载对应平台的主程序，在项目根目录运行 `install --project`。主程序的文件名以 `agy-dart-windows-`、`agy-dart-darwin-` 或 `agy-dart-linux-` 开头。

### English Summary

- After compaction, the assistant gets a reminder to check the original plan when conflicting records leave no reliable tasks to show.
- Recovery now checks the open task count and the titles and states beyond the five-item preview before relying on a shared plan to order updates.
- New search indexes report more accurate code ranges. Text previews and quota diagnostics keep complete UTF-8 characters at the length limit.

<details>
<summary>技术细节与验证 / Technical Details & Verification</summary>

- 恢复过程复用已有的任务遍历，只在需要判断两份记录是否来自同一份旧计划时比较预览外条目的摘要。摘要仅保存在内存中。标题仍沿用原有的 140 字节上限，超出上限的差异可能无法辨别。
- 索引修复在新建或重新生成索引时生效，不会自动重写已有索引。
- 精简了命令输出处理、交接恢复和索引等模块。验证覆盖正常结清、记录冲突、格式变化、独立任务文件、搜索行号、中文截断及工具接口一致性。

</details>
