## agy-dart v2.0.10

### 本次更新了什么

- **Codex 和 DeepSeek Harness（DSH）默认自动更新。** 启动时在后台检查，运行期间每 30 分钟再查一次，无需打开 Antigravity 面板。已有关闭设置继续生效。
- **可以继续当前对话。** 更新会保留宿主配置、技能和数据库。旧进程退出后，重新打开宿主即可使用新版。
- **旧版 DSH 更容易迁移。** 修复了 DSH 自动缩进结束注释导致安装器拒绝升级的问题。

### 怎么更新

**Codex 和 DSH**　先备份配置、插件目录和 `~/.agy-dart`。首次升级请从本页下载适合系统和架构的主程序，用 `SHA256SUMS.txt` 核对文件，运行 `install --target codex` 或 `install --target dsh`，保留原来的 `--profile` 和 `--mcp-only` 选项。使用独立 `agy-dart-codex/bin/` 和同级 `profile` 的用户只需替换原程序。其他共用该程序的工具也会使用新版。

要关闭自动更新，可在 DART 进程的 `~/.agy-dart/config.json` 中设置 `"autoUpdateInstall": false`，或设置环境变量 `AGY_DART_AUTO_UPDATE_INSTALL=0`。独立 Codex 的配置文件在 `agy-dart-codex/profile/.agy-dart/config.json`。最近的检查结果保存在同一目录的 `mcp-update.json`。

**Antigravity**　请先备份插件目录和 `~/.agy-dart`。使用 Go v2.0.7 至 v2.0.9 的用户可在面板中点击「检查更新」和「立即更新」，安装完成后重启 Antigravity。面板的自动安装开关保持原样。

**旧版 Go 用户使用兼容面板**

1. 按系统和架构下载下表中的程序。用同一发布页的 `SHA256SUMS.txt` 核对文件。macOS 和 Linux 请先用 `chmod +x` 给文件加执行权限。
2. 在终端运行下载的文件。默认更新全局安装。只更新某个项目时，在项目根目录运行该文件并加 `--project`。
3. 核对终端显示的安装目录，打开它打印的本机地址，点击「检查更新」和「立即更新」。保持终端和面板开启，直到显示更新成功。

| 兼容面板 | x64 | ARM64 |
| --- | --- | --- |
| Windows | [下载](https://github.com/zou172866/Antigravity-agy-dart/releases/download/v2.0.10/agy-dart-upgrade-windows-amd64.exe) | [下载](https://github.com/zou172866/Antigravity-agy-dart/releases/download/v2.0.10/agy-dart-upgrade-windows-arm64.exe) |
| macOS | [下载](https://github.com/zou172866/Antigravity-agy-dart/releases/download/v2.0.10/agy-dart-upgrade-darwin-amd64) | [下载](https://github.com/zou172866/Antigravity-agy-dart/releases/download/v2.0.10/agy-dart-upgrade-darwin-arm64) |
| Linux | [下载](https://github.com/zou172866/Antigravity-agy-dart/releases/download/v2.0.10/agy-dart-upgrade-linux-amd64) | [下载](https://github.com/zou172866/Antigravity-agy-dart/releases/download/v2.0.10/agy-dart-upgrade-linux-arm64) |

**安装脚本**

首次安装或需要手动重装时，以下命令会校验下载文件，更新全局插件，并可能同步已有的 GEMINI_HOME 和 T3 配置。

Windows PowerShell

```powershell
irm https://raw.githubusercontent.com/zou172866/Antigravity-agy-dart/v2.0.10/install.ps1 | iex
```

macOS / Linux

```sh
curl -fsSL https://raw.githubusercontent.com/zou172866/Antigravity-agy-dart/v2.0.10/install.sh | sh
```

单项目手动安装请下载对应平台的主程序，在项目根目录运行 `install --project`。主程序的文件名以 `agy-dart-windows-`、`agy-dart-darwin-` 或 `agy-dart-linux-` 开头。

### English Summary

- Codex and DSH now check for signed, stable updates in the background. Install this version once with your original target and profile options. Restart the host after existing processes exit.
- Updates are on by default. Set `"autoUpdateInstall": false` in the DART profile's `.agy-dart/config.json` or set `AGY_DART_AUTO_UPDATE_INSTALL=0` to opt out.
- The installer now accepts legacy DSH profiles with an indented closing comment.

<details>
<summary>技术细节与验证 / Technical Details & Verification</summary>

- 自动更新只接受当前平台同一大版本的较新正式版。安装前核验发布签名和文件 SHA-256。
- 受管安装一起更新主程序、启动器和已有 DSH 适配器。手动改过的受管程序会保留，纯 MCP 安装不会新增适配器。
- 回归测试覆盖默认开启、明确关闭、重复检查、共享安装、旧进程保护与 DSH 迁移。

</details>
