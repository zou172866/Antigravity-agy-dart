## agy-dart v2.0.9

### 本次更新了什么

- **完整模式下，AI 能看到四个工具的详细用法。** 搜索和读取工具会说明什么时候先找文件，什么时候直接读指定行或函数，以及怎样继续上一次搜索。
- **编辑和检查的结果更容易理解。** 说明写清了试运行、部分写入和验证失败的区别，也解释了并行检查中哪些任务可能被跳过或取消。
- **精简模式保持原样。** 工具名称、参数和执行方式没有变化，无需更改现有配置。

### 怎么更新

请先备份插件目录和 `~/.agy-dart`。使用 Go v2.0.7 或 v2.0.8 的用户可在面板中点击「检查更新」和「立即更新」，安装完成后重启 Antigravity。面板更新会保留读取模式和工具加载设置。

**旧版 Go 用户使用兼容面板**

1. 按系统和架构下载下表中的程序。用同一发布页的 `SHA256SUMS.txt` 核对文件。macOS 和 Linux 请先用 `chmod +x` 给文件加执行权限。
2. 在终端运行下载的文件。默认更新全局安装。只更新某个项目时，在项目根目录运行该文件并加 `--project`。
3. 核对终端显示的安装目录，打开它打印的本机地址，点击「检查更新」和「立即更新」。保持终端和面板开启，直到显示更新成功。

| 兼容面板 | x64 | ARM64 |
| --- | --- | --- |
| Windows | [下载](https://github.com/zou172866/Antigravity-agy-dart/releases/download/v2.0.9/agy-dart-upgrade-windows-amd64.exe) | [下载](https://github.com/zou172866/Antigravity-agy-dart/releases/download/v2.0.9/agy-dart-upgrade-windows-arm64.exe) |
| macOS | [下载](https://github.com/zou172866/Antigravity-agy-dart/releases/download/v2.0.9/agy-dart-upgrade-darwin-amd64) | [下载](https://github.com/zou172866/Antigravity-agy-dart/releases/download/v2.0.9/agy-dart-upgrade-darwin-arm64) |
| Linux | [下载](https://github.com/zou172866/Antigravity-agy-dart/releases/download/v2.0.9/agy-dart-upgrade-linux-amd64) | [下载](https://github.com/zou172866/Antigravity-agy-dart/releases/download/v2.0.9/agy-dart-upgrade-linux-arm64) |

**安装脚本**

首次安装或需要手动重装时，以下命令会校验下载文件，更新全局插件，并可能同步已有的 GEMINI_HOME 和 T3 配置。

Windows PowerShell

```powershell
irm https://raw.githubusercontent.com/zou172866/Antigravity-agy-dart/v2.0.9/install.ps1 | iex
```

macOS / Linux

```sh
curl -fsSL https://raw.githubusercontent.com/zou172866/Antigravity-agy-dart/v2.0.9/install.sh | sh
```

单项目手动安装请下载对应平台的主程序，在项目根目录运行 `install --project`。主程序的文件名以 `agy-dart-windows-`、`agy-dart-darwin-` 或 `agy-dart-linux-` 开头。

### English Summary

- Full mode now explains when to search the workspace, read a known file or resume a single-file search.
- Editing and verification guidance covers partial writes, failed checks and cancellation. Tool parameters and behavior are unchanged.
- Compact mode keeps the same tool definitions. After updating, restart the host to reload them.

<details>
<summary>技术细节与验证 / Technical Details & Verification</summary>

- `read_slices`、`apply_edits`、`batch_search` 和 `run_checks` 在 `full` 模式下提供独立的工具说明。
- 本地实测对比了 `fast` 和 `unified` 两种服务的 `tools/list`。精简模式的响应逐字节一致，完整模式仅上述四项说明有变化。
- 回归测试覆盖精简说明和完整模式的选用建议、参数关系及输出限制。发布前核对 Windows、macOS 和 Linux 的 x64 与 ARM64 构建产物及 SHA-256 校验值。

</details>
