## agy-dart v2.0.7

### 本次更新了什么

- **面板可以按系统和架构更新。** Go 2.x 有独立的签名更新清单。面板会核对版本、平台和文件校验值，安装时一并更新插件配置和轻量启动器。
- **旧版可以通过兼容面板过渡。** v2.0.5 和 v2.0.6 内置的检查地址仍指向旧通道。本次先用下面的兼容面板或安装脚本更新，后续可直接在 v2.0.7 面板检查更新。
- **保留现有设置。** 兼容面板只更新选定的安装，保留本地规则、读取上限和工具加载方式。1.x 用户仍沿用原来的更新通道。

### 怎么更新

请先备份插件目录和 `~/.agy-dart` 并退出宿主。以下两种方式任选一种，完成后重启宿主，让新会话使用共享后台。

**旧版 Go 用户使用兼容面板**

1. 按系统和架构下载下表中的程序。用同一发布页的 `SHA256SUMS.txt` 核对文件。macOS 和 Linux 请先用 `chmod +x` 给文件加执行权限。
2. 在终端运行下载的文件。默认更新全局安装。只更新某个项目时，在项目根目录运行该文件并加 `--project`。
3. 核对终端显示的安装目录，打开它打印的本机地址，点击「检查更新」和「立即更新」。保持终端和面板开启，直到显示更新成功。

| 兼容面板 | x64 | ARM64 |
| --- | --- | --- |
| Windows | [下载](https://github.com/zou172866/Antigravity-agy-dart/releases/download/v2.0.7/agy-dart-upgrade-windows-amd64.exe) | [下载](https://github.com/zou172866/Antigravity-agy-dart/releases/download/v2.0.7/agy-dart-upgrade-windows-arm64.exe) |
| macOS | [下载](https://github.com/zou172866/Antigravity-agy-dart/releases/download/v2.0.7/agy-dart-upgrade-darwin-amd64) | [下载](https://github.com/zou172866/Antigravity-agy-dart/releases/download/v2.0.7/agy-dart-upgrade-darwin-arm64) |
| Linux | [下载](https://github.com/zou172866/Antigravity-agy-dart/releases/download/v2.0.7/agy-dart-upgrade-linux-amd64) | [下载](https://github.com/zou172866/Antigravity-agy-dart/releases/download/v2.0.7/agy-dart-upgrade-linux-arm64) |

**安装脚本**

首次安装或需要手动重装时，以下命令会校验下载文件，更新全局插件，并可能同步已有的 GEMINI_HOME 和 T3 配置。

Windows PowerShell

```powershell
irm https://raw.githubusercontent.com/zou172866/Antigravity-agy-dart/v2.0.7/install.ps1 | iex
```

macOS / Linux

```sh
curl -fsSL https://raw.githubusercontent.com/zou172866/Antigravity-agy-dart/v2.0.7/install.sh | sh
```

单项目手动安装请下载对应平台的主程序，在项目根目录运行 `install --project`。主程序的文件名以 `agy-dart-windows-`、`agy-dart-darwin-` 或 `agy-dart-linux-` 开头。

### English Summary

Go 2.x now uses signed, platform-specific update manifests. For standard Go v2.0.5 or v2.0.6 installations, run the matching **agy-dart-upgrade** helper from the table in a terminal. For project installs, add `--project` from the project root. Check the target path, open the printed local URL and select **Check Update** and **Update Now**. Restart the host after installation. Future updates can use the built-in dashboard. The 1.x migration feeds are unchanged.

<details>
<summary>技术细节与验证 / Technical Details & Verification</summary>

- 客户端验证 Ed25519 签名和 SHA-256 校验值，拒绝跨主版本、错误平台、预发布版本和降级安装。
- 复用安装器更新主程序、启动器、工具入口及插件版本，保护用户手动修改过的受管配置。核对提示后再选择手动安装。
- 分别验证全局和单项目安装、旧版迁移、签名拒绝、用户配置保留与共享后台连接。

</details>
