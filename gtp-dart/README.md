# GTP-dart for Codex

**[下载 GTP-dart 0.1.0 经典灵动岛版（ZIP，约 81 KiB）](https://raw.githubusercontent.com/zou172866/Antigravity-agy-dart/main/gtp-dart/GTP-dart-0.1.0-classic-island.zip)** · [SHA-256](GTP-dart-0.1.0-classic-island.zip.sha256) · [English](#english)

在本地 Codex 中查看测试失败摘要、按关键词和行号回查日志、分线程保存任务进度。安装包包含源码、测试和 MIT 许可证，无需克隆整个仓库。

**使用 Antigravity 的用户**可继续按 [agy-dart 原安装说明](../README.zh-CN.md#怎么安装) 操作。GTP-dart 独立安装，使用 `gtp_dart` 服务和 `~/.gtp-dart/` 数据目录。原有的 `agy-dart --target codex` 安装方式仍保留，使用这个独立包无需先运行它。

## Windows 灵动岛与状态边框

解压 **`GTP-dart-0.1.0-classic-island.zip`**，双击 `GTP-dart\Start-Island.cmd` 或在解压后的 GTP-dart 目录运行 `npm run island`。保持启动终端打开，切回 Codex 或 ChatGPT 桌面窗口。需要 Windows 10/11、Windows PowerShell 5.1、.NET Framework 4.8 和下方列出的 Node.js 版本。

**已经装过 GTP-dart 0.1.0？** 保留原安装目录，把新版解压到另一个目录，退出旧灵动岛后启动新版即可。插件核心不变，无需重新注册插件。之前的 [基础包](GTP-dart-0.1.0.zip) 和 [校验文件](GTP-dart-0.1.0.zip.sha256) 仍可下载。

- 悬停展开，移开收起。点图钉保持展开，可切换八套配色和明暗模式，或关闭状态边框。点右上角 × 退出。
- 默认跟随本机最近活动的 Codex 主会话。多窗口时，根据项目名和会话 ID 末六位选择并固定各自的会话。
- 胶囊显示上下文估算与本轮耗时。展开后可查看上次输入缓存命中率，以及本地记录提供的有效剩余额度。耗时不代表缓存 TTL。

灵动岛仅在手动启动后只读解析本地 Codex 会话记录，不上传对话内容。普通 ChatGPT 聊天没有对应的 Codex 监控数据，窗口中仍可能显示最近的 Codex 会话。

## 安装 Codex 插件

需要 Node.js 22.16+（22.x）或 24+，以及支持 `codex plugin` 的 Codex CLI。可先运行 `node -v` 和 `codex plugin --help` 检查。

1. 下载上方经典灵动岛版 ZIP 并解压到长期保留的目录，保留隐藏目录 `.agents`。
2. 在解压出的 **GTP-dart** 文件夹中打开终端。确认其中有 `package.json` 和 `plugins`，然后运行以下命令。

   ```sh
   npm run install:codex
   ```

3. 在 Codex 新开本地对话，试试「用 GTP-dart 查看当前项目的归档列表」。需要压缩后提醒时，在 Codex 的 Hooks 设置或 `/hooks` 中审核对应钩子。

安装命令会注册一个本地 Codex 插件市场。请保留解压目录。要卸载，在同一目录执行 `npm run uninstall:codex`。本地日志和检查点会保留。文件读取授权和使用示例见压缩包内的 README。

## English

**[Download GTP-dart 0.1.0 with the classic Windows island (ZIP)](https://raw.githubusercontent.com/zou172866/Antigravity-agy-dart/main/gtp-dart/GTP-dart-0.1.0-classic-island.zip)** · [SHA-256](GTP-dart-0.1.0-classic-island.zip.sha256)

Summarize test failures, search local logs and resume work from thread-specific checkpoints. The ZIP includes source, tests and the MIT license. Antigravity users can keep using the [existing agy-dart installer](../README.md#how-to-install). This standalone plugin has its own MCP server and data directory.

1. Check that you have Node.js 22.16+ on the 22.x line or Node.js 24+, and that `codex plugin --help` works.
2. Extract the ZIP to a permanent location, including the hidden `.agents` directory. Open a terminal in the extracted **GTP-dart** folder containing `package.json` and `plugins`.
3. Run `npm run install:codex`. Start a new local Codex chat and ask GTP-dart to list this project's archived sources. For optional reminders after compaction, review the hook in Codex settings or `/hooks`.

Keep the extracted folder in place as the local marketplace source. To uninstall, run `npm run uninstall:codex` there. Local archives and checkpoints are retained.

### Optional Windows island and status border

On Windows 10/11 with Windows PowerShell 5.1, .NET Framework 4.8 and Node.js as listed above, double-click `Start-Island.cmd` or run `npm run island` in the extracted folder. Keep the terminal open and return to Codex or ChatGPT. If you already installed 0.1.0, keep that installation and extract this ZIP separately. Close the previous island and start the new one. The plugin core is unchanged.

Hover to expand. Pin a session per window, switch palettes, toggle the border or click × to exit. The island reads local Codex session records only while running. It follows the most recently active Codex session by default, even in a regular ChatGPT chat. It displays estimated context use, elapsed time, the latest input cache hit rate and available quota data. The timer measures turn duration. Cache expiry is unavailable.

## SHA-256

```text
2c0b35f018dac2042e51c12a761454cbc19a6033487574f0c7e38427986c044f  GTP-dart-0.1.0-classic-island.zip
```
