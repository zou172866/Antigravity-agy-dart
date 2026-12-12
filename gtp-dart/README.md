# GTP-dart for Codex

**[下载 GTP-dart 0.1.0 修复版（ZIP，约 47 KiB）](https://raw.githubusercontent.com/zou172866/Antigravity-agy-dart/main/gtp-dart/GTP-dart-0.1.0.zip)** · [SHA-256](GTP-dart-0.1.0.zip.sha256) · [English](#english)

在本地 Codex 中查看测试失败摘要、按关键词和行号回查日志、分线程保存任务进度。安装包包含源码、测试和 MIT 许可证，无需克隆整个仓库。

**使用 Antigravity 的用户**可继续按 [agy-dart 原安装说明](../README.zh-CN.md#怎么安装) 操作。GTP-dart 独立安装，使用 `gtp_dart` 服务和 `~/.gtp-dart/` 数据目录。原有的 `agy-dart --target codex` 安装方式仍保留，使用这个独立包无需先运行它。

## 安装

需要 Node.js 22.16+（22.x）或 24+，以及支持 `codex plugin` 的 Codex CLI。可先运行 `node -v` 和 `codex plugin --help` 检查。

1. 下载并解压到长期保留的目录，保留隐藏目录 `.agents`。若已经克隆仓库，可直接解压本目录里的 ZIP。
2. 在解压出的 **GTP-dart** 文件夹中打开终端。确认其中有 `package.json` 和 `plugins`，然后运行以下命令。

   ```sh
   npm run install:codex
   ```

3. 在 Codex 新开本地对话，试试「用 GTP-dart 查看当前项目的归档列表」。需要压缩后提醒时，在 Codex 的 Hooks 设置或 `/hooks` 中审核对应钩子。

安装命令会注册一个本地 Codex 插件市场。请保留解压目录。要卸载，在同一目录执行 `npm run uninstall:codex`。本地日志和检查点会保留。文件读取授权和使用示例见压缩包内的 README。

## English

**[Download GTP-dart 0.1.0 for Codex (ZIP)](https://raw.githubusercontent.com/zou172866/Antigravity-agy-dart/main/gtp-dart/GTP-dart-0.1.0.zip)** · [SHA-256](GTP-dart-0.1.0.zip.sha256)

Summarize test failures, search local logs and resume work from thread-specific checkpoints. The ZIP includes source, tests and the MIT license. Antigravity users can keep using the [existing agy-dart installer](../README.md#how-to-install). This standalone plugin has its own MCP server and data directory.

1. Check that you have Node.js 22.16+ on the 22.x line or Node.js 24+, and that `codex plugin --help` works.
2. Extract the ZIP to a permanent location, including the hidden `.agents` directory. Open a terminal in the extracted **GTP-dart** folder containing `package.json` and `plugins`.
3. Run `npm run install:codex`. Start a new local Codex chat and ask GTP-dart to list this project's archived sources. For optional reminders after compaction, review the hook in Codex settings or `/hooks`.

Keep the extracted folder in place as the local marketplace source. To uninstall, run `npm run uninstall:codex` there. Local archives and checkpoints are retained.

## SHA-256

```text
dfcb851725b056efc230ee9d3694ad028643cb128d65d62982cd191d1eef5c46  GTP-dart-0.1.0.zip
```
