## agy-dart v2.0.8

### 本次更新了什么

- **右侧面板能看出有没有统计数据了。** 当前对话还没有可统计的结果时显示「暂无统计数据」。有数据但没有省下内容时显示「已省 0%」。修复了部分工具调用没有计入当前对话的问题。
- **长日志只折叠完全相同的重复行。** 先保存原文供回查，再用行号指向重复内容。原文保存失败时直接返回完整结果。大量 Gradle 警告的处理也更快了。
- **大文件可以接着查。** 单文件文本和正则搜索支持续查。明确指定 `dist/**/*.js` 可以搜构建产物，项目的忽略规则仍然有效。看完大纲再读同一文件的部分行时可以复用缓存。
- **更容易发现后台日志持续增长。** 面板根据当前对话的日志大小和修改时间提醒，日志停止变化后提醒消失。修复了 Mac 悬浮窗可能误关的问题。
- **支持 OpenCode。** 运行 `agy-dart install --target opencode` 即可安装。DeepSeek Harness 恢复长对话时可回查用户指令，工作区摘要也会优先展示不同项目。

### 怎么更新

请先备份插件目录和 `~/.agy-dart`。已安装 Go v2.0.7 的用户可在面板中点击「检查更新」和「立即更新」，安装完成后重启 Antigravity。面板更新会保留读取模式和工具加载设置。

**旧版 Go 用户使用兼容面板**

1. 按系统和架构下载下表中的程序。用同一发布页的 `SHA256SUMS.txt` 核对文件。macOS 和 Linux 请先用 `chmod +x` 给文件加执行权限。
2. 在终端运行下载的文件。默认更新全局安装。只更新某个项目时，在项目根目录运行该文件并加 `--project`。
3. 核对终端显示的安装目录，打开它打印的本机地址，点击「检查更新」和「立即更新」。保持终端和面板开启，直到显示更新成功。

| 兼容面板 | x64 | ARM64 |
| --- | --- | --- |
| Windows | [下载](https://github.com/zou172866/Antigravity-agy-dart/releases/download/v2.0.8/agy-dart-upgrade-windows-amd64.exe) | [下载](https://github.com/zou172866/Antigravity-agy-dart/releases/download/v2.0.8/agy-dart-upgrade-windows-arm64.exe) |
| macOS | [下载](https://github.com/zou172866/Antigravity-agy-dart/releases/download/v2.0.8/agy-dart-upgrade-darwin-amd64) | [下载](https://github.com/zou172866/Antigravity-agy-dart/releases/download/v2.0.8/agy-dart-upgrade-darwin-arm64) |
| Linux | [下载](https://github.com/zou172866/Antigravity-agy-dart/releases/download/v2.0.8/agy-dart-upgrade-linux-amd64) | [下载](https://github.com/zou172866/Antigravity-agy-dart/releases/download/v2.0.8/agy-dart-upgrade-linux-arm64) |

**安装脚本**

首次安装或需要手动重装时，以下命令会校验下载文件，更新全局插件，并可能同步已有的 GEMINI_HOME 和 T3 配置。

Windows PowerShell

```powershell
irm https://raw.githubusercontent.com/zou172866/Antigravity-agy-dart/v2.0.8/install.ps1 | iex
```

macOS / Linux

```sh
curl -fsSL https://raw.githubusercontent.com/zou172866/Antigravity-agy-dart/v2.0.8/install.sh | sh
```

单项目手动安装请下载对应平台的主程序，在项目根目录运行 `install --project`。主程序的文件名以 `agy-dart-windows-`、`agy-dart-darwin-` 或 `agy-dart-linux-` 开头。

### English Summary

- The side panel distinguishes missing data from 0% savings and counts more tool results in the correct chat.
- Repeated command output lines are folded only after the original is saved. Resume single-file searches and spot growing task logs.
- This release adds OpenCode support and improves instruction recovery in DeepSeek Harness.
- On Go v2.0.7, choose **Check Update** and **Update Now**, then restart Antigravity. Older Go installations can use the helper above.

<details>
<summary>技术细节与验证 / Technical Details & Verification</summary>

- 单文件文本和正则搜索可将返回的 `[Resume]` 游标传入 `queries[i].cursor`。文件变化后需重新搜索。跨行正则和带上下文的搜索限于 4 MiB 以内的文件。
- 本地验证覆盖无数据、零节省和有节省三种面板状态，重复日志的逐行还原和原文检索，以及文本和正则搜索各 240 条结果的顺序与完整性。
- 发布前核对 Windows、macOS 和 Linux 的 x64 与 ARM64 构建产物及 SHA-256 校验值。

</details>
