<div align="center">

**简体中文** · [English](README.md)　|　[安装](#怎么安装) · [更新](#怎么更新) · [社群](#社群交流与定制合作)

<h1><img src="assets/hero.zh-CN.webp" alt="agy-dart · 找得准，读得少。把上下文留给代码。小机器人手中的靶盘上，一支飞镖正中靶心。" width="100%" /></h1>

**查一条报错，何必让 AI 读完上万行日志？**<br />
agy-dart 在本地筛选日志，按需读取相关代码，把更多上下文留给分析和修复。

**选择工具**　[Antigravity](#怎么安装) · [Codex](#在其他-ai-工具里使用cli-命令行) · [Claude Code](#在其他-ai-工具里使用cli-命令行) · [DeepSeek Harness](#在其他-ai-工具里使用cli-命令行)

[![GitHub Stars](https://img.shields.io/github/stars/zou172866/Antigravity-agy-dart?style=flat&label=Stars&labelColor=141414&color=FFC900)](https://github.com/zou172866/Antigravity-agy-dart/stargazers) [![Clones](https://img.shields.io/endpoint?url=https://raw.githubusercontent.com/zou172866/repo-traffic-archive/main/badges/Antigravity-agy-dart.json)](https://github.com/zou172866/repo-traffic-archive) [![Glama MCP](https://glama.ai/mcp/servers/zou172866/Antigravity-agy-dart/badges/score.svg)](https://glama.ai/mcp/servers/zou172866/Antigravity-agy-dart) [![加入 Telegram 交流群](https://img.shields.io/badge/Telegram-087FB9?logo=telegram&logoColor=white)](https://t.me/+dAuPPgKky0FmMDg1)<br />
如果它帮你找到了关键线索，欢迎点亮右上角的 **Star**。

</div>

## 隔着 6 万行重复日志，两条警告都在

在[这组 1.x 模拟构建测试](https://github.com/zou172866/Antigravity-agy-dart/blob/6e1d2aa69976d49b6df8445d20c0abbc8e4da302/tests/v1.6-fast-hardening.test.mjs#L1145-L1170)中，`agy-dart_fast` 的 `run_checks` 把 6 万行相同的构建信息缩成了 **1 行**，同时保留了首尾两条警告和完成状态。

```text
warning: EARLY_CODEC_FALLBACK
compiled asset manifest
warning: LATE_SCHEMA_MISMATCH
audit finished
```

横幅中的 **354 字节** 来自 1.x 测试。在 Windows 上用 [Go 版](https://github.com/zou172866/Antigravity-agy-dart/tree/e9239e94a2e8157b9a39ea7507c7b8496e34b308)处理同一份 **1,440,075 字节** 的日志，完整 MCP 回复为 **425 字节**，含 JSON-RPC 封装和原文检索编号。这里比较的是一次调用的字节数，整段对话的 Token 用量和费用还取决于模型和任务。

<details>
<summary>在本地复现这组测试</summary>

在空目录中将以下内容保存为 `check.cjs`。本例用 Node.js 生成模拟日志，Go 插件本身无需 Node.js。

```js
console.log("warning: EARLY_CODEC_FALLBACK");
process.stdout.write("compiled asset manifest\n".repeat(60000));
console.log("warning: LATE_SCHEMA_MISMATCH");
console.log("audit finished");
```

确认 `agy-dart` 和 `node` 都在 PATH 中，在同一目录用 PowerShell 或 Bash 运行以下命令。检查回复是否包含上面的四行。耗时和检索编号的长度会影响实际字节数。

```sh
echo '{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"run_checks","arguments":{"commands":["node check.cjs"]}}}' | agy-dart mcp fast
```

</details>

## 怎么安装

[各工具功能对比](#支持的-ai-编程工具) · [设置](#设置调节) · [更新日志](#更新日志) · [赞助与支持](#赞助与支持)

每个平台只需下载**一个纯 Go 程序**（`CGO_ENABLED=0`），内置 SQLite FTS5（Porter + Trigram）搜索引擎。安装器会把轻量启动器放在主程序旁边，让多个对话共享后台进程。运行时无需 Node.js，从源码编译需要 **Go 1.27.1+**。

> **Go v2.0.15 最新版**　支持 Windows、macOS 和 Linux 的 x64 / ARM64。自 v1.14.0 起，能读取 `main` 分支更新清单的 1.x 面板可经由 v1.22.19 自动升级到 Go v2.0.12（已在 v1.22.18 的面板也可手动一步升级到 Go v2.0.12），或直接用下方命令安装或更新到 v2.0.15。[下载、迁移与回退说明](https://github.com/zou172866/Antigravity-agy-dart/releases/tag/v2.0.15)
>
> 升级前请备份插件目录和 `~/.agy-dart`。使用下方命令前请退出宿主，命令会替换全局插件，并可能同步到已有的 GEMINI_HOME 和 T3。只想在测试项目中使用时，请下载对应程序后在项目目录运行 `install --project`。

已有安装请重新运行安装器，以便部署轻量启动器。Antigravity 默认保留 `fast` 和 `context` 两个入口。用 `install --mcp-topology unified` 可合并为一个入口，用 `install --mcp-topology split` 可切回。

### 方法一：终端一行命令直装（免手动克隆）

**Windows（PowerShell）：**

```powershell
irm https://raw.githubusercontent.com/zou172866/Antigravity-agy-dart/v2.0.15/install.ps1 | iex
```

**macOS / Linux：**

```bash
curl -fsSL https://raw.githubusercontent.com/zou172866/Antigravity-agy-dart/v2.0.15/install.sh | sh
```

### 方法二：直接发给 Antigravity 帮你装

复制下面这句发给 Antigravity 就行：

```text
请从 https://github.com/zou172866/Antigravity-agy-dart/releases/tag/v2.0.15 下载适配当前系统架构的预编译文件，按 SHA256SUMS.txt 校验后，仅在当前项目运行 install --project，核对安装清单版本并报告。
```

### 方法三：克隆仓库自定义安装

```powershell
git clone --branch v2.0.15 --depth 1 https://github.com/zou172866/Antigravity-agy-dart.git
cd Antigravity-agy-dart

# Windows PowerShell
.\install.ps1

# macOS / Linux
./install.sh
```

**常用管理命令：**

```bash
go build -ldflags="-s -w" -o agy-dart ./cmd/agy-dart
./agy-dart install                     # 全局安装（本机有 GEMINI_HOME 或 T3 ACP 目录会自动同步）
./agy-dart install --project           # 只装到当前项目（在项目根目录运行）
./agy-dart doctor                      # 检查安装状态
./agy-dart uninstall                   # 卸载
```

装完重启或刷新一下 Antigravity 窗口，新开对话即生效。升级重装会自动保留你自建的 `rules/*.local.md`；以前单独装过旧版 `agy-fast` 或 `antigravity-plugin-context-mode` 的话，去插件列表把旧的关掉即可。

本机存下来的文档索引和用量记录保存在 `~/.agy-dart/context.db`，卸载插件时不会误删。想清掉当前对话的索引，卸载前让 AI 跑一次 `ctx_purge`（软件没传会话 ID 时会清理当前项目的未归属记录）；想把所有项目的记录一并清干净，带上 `scope: "all"` 即可。全局卸载也会清理安装器记录过的 Gemini / T3 同步副本；遇到早年手动装过、无法确认归属的旧副本时，会列出路径和单独清理命令，不会乱删。

**压缩后核对检查结果**　提交代码不会清除检查失败。即使最新测试通过，也请查看 `ctx_resume` 的 `unresolvedFailures`。重跑时保持原工作目录、文件、分片、配置和测试名大小写。长命令会显示首尾，两个省略号之间是简短标识，重跑请使用工具回执中的原命令。旧版截断的筛选条件如果无法通过原会话核实，失败记录会保留。旧版曾误判通过的检查需要重新运行。

## 在其他 AI 工具里使用（CLI 命令行）

**Codex 独立插件** · [下载 GTP-dart 0.1.0 经典灵动岛版（ZIP）](https://raw.githubusercontent.com/zou172866/Antigravity-agy-dart/main/gtp-dart/GTP-dart-0.1.0-classic-island.zip) · [安装与使用](gtp-dart/README.md#安装-codex-插件)

GTP-dart 使用独立的 `gtp_dart` 服务。要在 Codex 里使用上面演示的 `run_checks`，请选下方的 `--target codex`。

从[安装说明](#怎么安装)下载或编译 Go 版，按目标工具选一条安装命令。若 `agy-dart` 不在 PATH 中，请把命令开头的 `agy-dart` 换成程序的完整路径。安装器会在 `~/.agy-dart/` 保存还原清单，供卸载时恢复配置。

```bash
agy-dart install                        # 装到 Antigravity（默认）
agy-dart install --target dsh           # 装到 DeepSeek Harness（可选 --profile <名称> 或 --mcp-only）
agy-dart install --target claude        # 装到 Claude Code
agy-dart install --target codex         # 装到 Codex
agy-dart install --target opencode      # 装到 OpenCode V2（加 --mcp-only 可跳过插件）
agy-dart install --bin-shim             # 可选在 ~/.local/bin 创建 PATH 快捷入口（可用 --bin-shim-dir <目录> 覆盖）
agy-dart uninstall --bin-shim           # 卸载插件并一并移除带 agy-dart 标记的 PATH 快捷入口
```

<details>
<summary>MCP 配置、命令行工具与诊断命令</summary>

```bash
agy-dart mcp <fast|context|unified> --profile <full|readonly|minimal> --tools <列表> --schema-compat <standard|minimal>
# 环境变量兜底：AGY_DART_TOOLS、AGY_DART_SCHEMA_COMPAT
# 同时指定 --profile 与 --tools 时会按 --profile 校验（如 readonly 下会拒绝可写工具）。
# --schema-compat minimal 会从 tools/list 移除范围约束与 additionalProperties 关键字。

agy-dart mcp-config --host <generic|claude|codex|cursor|agy> --server <unified|fast|context> [--profile ...] [--tools ...] [--schema-compat ...] [--rules|--rules-only]
```

Swarm/子代理直调 CLI 与顺手的命令行小工具：

```bash
agy-dart swarm-brief                    # 输出 <1 KB 的子代理/Worker CLI 速查表
agy-dart search <pattern> [--type text|regex|glob|symbol|git] [--path <目录>] [--glob <g>]
agy-dart slice <文件:起始行-结束行> [--outline <文件>]
agy-dart edit --path <文件> --old <原文本> --new <新文本> [--diff] [--dry-run] [--verify <命令>]
agy-dart check "<命令1>" ["<命令2>"] [--fail-fast]
# 以上 4 个直调子命令均支持 --json、--json-b64、--from-file/--file、--stdin、--cwd 与 --sandbox-tmp。

agy-dart dashboard                      # 在浏览器里单独打开监控面板
agy-dart audit cache --no-live          # 检查 Prompt Cache 配置与工作区状态
agy-dart audit quota                    # 查看额度池状态
agy-dart audit memory                   # 检查记忆库索引与主题文件
agy-dart audit harness --workspace .    # 0-LLM 静态体检旧模型冗余提示词、悬空复查与强制派工反模式
agy-dart audit retro --workspace .      # 跨会话双向复盘（消融精简候选与可沉淀 Skill 轨迹）
agy-dart audit prefix-budget --json     # 估算首轮前缀占用与工具 Schema 指纹
agy-dart benchmark cache --local        # 扫描本地历史对话测算缓存命中率
agy-dart outline <文件>                 # 查看大文件的函数/类目录（带行号）
```

</details>

## 支持的 AI 编程工具

| 工具 | 接入方式 | 主要功能 |
| :--- | :--- | :--- |
| [**Google Antigravity**](#怎么安装) | 原生插件 | 5 个生命周期钩子、12 个 MCP 工具、实时面板、灵动岛、额度监测和会话交接 |
| [**OpenAI Codex**](gtp-dart/README.md) | [GTP-dart 独立插件](gtp-dart/README.md#安装-codex-插件) 或 [命令行](#在其他-ai-工具里使用cli-命令行) | 独立插件提供本地日志检索、按线程保存的检查点和可选的 Windows 只读灵动岛 |
| [**Claude Code**](#在其他-ai-工具里使用cli-命令行) | `--target claude` | 接入 `fast` 和 `context` 两个 MCP 服务，卸载时可还原配置 |
| [**DeepSeek Harness**](#在其他-ai-工具里使用cli-命令行) | `--target dsh` | 按会话检索，也可选择只安装 MCP 服务 |
| [**OpenCode**](#在其他-ai-工具里使用cli-命令行) | `--target opencode` | 提供 MCP 工具，配套插件支持按会话检索和精简命令输出 |

## 这个插件能帮你干什么？

以 **Antigravity** 为例，装好后照常聊天就行。

- **少读重复内容。** 一次搜多个关键词，读大文件时先看目录和行号。日志太长就先看关键报错，需要细节时再检索本地索引。
- **看清缓存还剩多久。** 右侧面板和灵动岛会显示上下文用量、缓存倒计时和额度。自动续温默认关闭，可以按需开启。
- **换对话也能接着干。** 执行 `/compact` 后可以回查改过的文件和没解决的测试失败。对话卡住时，从面板复制交接信息，贴到新对话继续。
- **查出后台耗额的原因。** 插件会从本地日志识别反复审查长对话的情况，拦下空闲唤醒，同时保留新消息和任务完成通知。

<details>
<summary>查看批量操作、缓存续温、额度监测和会话恢复的细节</summary>

### 1. 合并零碎操作，少跑冤枉轮次
AI 要搜好几个关键词时一次同时搜完，要改多个文件时一次改完并顺手跑测试，不用把整段聊天记录反复发好几轮。

在单个文件里搜文本或正则时，把 `path` 设为文件路径。如果 `batch_search` 返回 `[Resume]`，把后面的游标填入 `queries[i].cursor` 就能接着查。文件改过后要重新搜索。明确指定 `dist/**/*.js` 也能搜到构建产物，项目自己的忽略规则仍然生效。

### 2. 挡住刷屏废话，大文件先看目录
跑一次测试吐出 3000 行日志，插件只挑关键报错给 AI（比如第 42 行失败，其余 199 个通过），完整原文存本地随时可查。遇到几千行的大代码文件，先免费递上带行号的目录，AI 只挑要改的那几十行去读。

### 3. 看清缓存状态，按需自动续温
插件会尽量保持每次请求的开头内容稳定，并减少短时间内反复重读没改过的文件；不过实际缓存命中率仍会受 Antigravity 本身和云端服务影响（如果你用了动态换节点的代理，命中率飘忽时可以先固定单一节点对比排查）。自动续温和缓存快到期时的桌面提醒默认关闭；打开后每段对话默认最多自动续 1 次，发新消息重新计数，次数和间隔都可在面板里调。

### 4. 右侧监控面板与崩溃/卡死抢救
右侧面板一眼看清：上下文还剩多少、缓存还剩几分钟过期、一共挡掉了多少废话。多开项目窗口时，哪个后台窗口快满或一直转圈不出字，右下角弹窗直接标明项目名和对话标题，点一下就能切过去；万一对话真卡死或快爆上限，点一下面板把当前进度打包，贴到新对话就能接着干。

### 5. 揪出后台“偷烧额度”（安全审查监测）
Antigravity 偶尔会在后台反复重审长对话，悄悄把 5 小时额度烧干甚至触发 429 报错。插件会自动盯着本地运行日志（重启软件也不丢账本）：平时没事就安静收成一行不打扰；一旦发现后台正在反复重审或接近额度红线，面板会自动展开用大白话告诉你现在怎么做，点一下「整理进度，换新对话」就能及时换窗止损。

### 其他贴心小功能
1. **压缩对话（`/compact`）后不断片**：后台自动记着改过哪些文件、最近测试过没过、存了哪些资料，压缩完 AI 直接接着往下做。
2. **长文档与网页存本地按需搜**：几万字的开发文档或网页按章节存进本机，用到哪段按关键词搜哪段，不硬塞进对话。
3. **大日志和大表格先在本地筛完再汇报**：几十 MB 的日志、CSV 或几万行 JSON，AI 先在本地受限脚本执行器（以当前系统用户身份运行，采用环境变量白名单并过滤凭据、封顶输出）跑几行脚本做统计（比如筛出报错最多的 5 个接口），只把结论带回对话；大 JSON 还会自动挑出报错的异常条。
4. **新对话自动附带项目目录**：刚开对话时自动给 AI 一份精简目录、常用脚本和核心文件清单，不用每次从头摸黑找文件。
5. **死循环及时喊停**：AI 连续出现「改代码 → 报错 → 改回去 → 又报错」或原地打转时，在界面弹一条只给你看的提示（不占模型上下文）。
6. **密钥打码与敏感文件防护**：日志和网页里的 API Key、口令自动打码；可挡住 AI 误读 `.env` 等敏感文件，并防止陌生仓库的 Git 配置偷偷执行外部命令。
7. **把单次返回压在 8.8 KB 内**：Antigravity 单次工具返回超过约 10 KB 会转存临时文件、害 AI 多跑一轮去读；插件把返回稳在 8.8 KB 内，还会把简短命令省下的字数匀给真正报错的长堆栈。
8. **面板看账本、聊天内联卡片**：右侧面板可看上下文都花在读文件、终端还是子助手上，查看最近 15 轮缓存命中走势，调 `ctx_stats` / `ctx_doctor` 还能直接在聊天里看交互式诊断卡片（Antigravity `v2.35.1+` 支持一键点进右侧面板）。
9. **和各类 Skill 放心叠加，还能做缓存与额度体检**：你装的各类 Skill 照常管流程，插件在底层负责防盲读、压日志和保缓存，互不打架；跑 `agy-dart audit cache --no-live` 或 `agy-dart audit quota` 即可查缓存配置与额度状态。

</details>

<details>
<summary>查看 Antigravity 插件架构和工程检查</summary>

[![CI](https://github.com/zou172866/Antigravity-agy-dart/actions/workflows/ci.yml/badge.svg?branch=next%2Fgo-v2)](https://github.com/zou172866/Antigravity-agy-dart/actions/workflows/ci.yml)
[![License: MIT](https://img.shields.io/badge/License-MIT-98F5FF.svg)](LICENSE)
[![Security Policy](https://img.shields.io/badge/Security-Policy-818cf8.svg)](SECURITY.md)
[![Go 1.27.1+ 纯 Go](https://img.shields.io/badge/Go-1.27.1%2B_Pure_Go-00ADD8.svg)](go.mod)

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/architecture-dark.zh-CN.svg" />
    <source media="(prefers-color-scheme: light)" srcset="assets/architecture-light.zh-CN.svg" />
    <img alt="agy-dart 架构示意图" src="assets/architecture-dark.zh-CN.svg" width="860" />
  </picture>
</p>

<p align="center">
  <img alt="开启 agy-dart 前后对比" src="assets/demo-comparison.zh-CN.svg" width="860" />
</p>

[审阅简报](AI_REVIEW_BRIEF.md) · [安全说明](SECURITY.md) · [开源致谢](THIRD_PARTY_NOTICES.md)

</details>

## 怎么更新

### Codex 和 DeepSeek Harness

**从 Go v2.0.10 开始，Codex 和 DSH 默认自动更新。** 首次升级请用新版程序重跑原来的 `install --target codex` 或 `install --target dsh`，保留原来的 `--profile` 和 `--mcp-only` 选项。DSH 1.x 用户先备份配置和安装记录。使用独立 `agy-dart-codex/bin/` 目录和同级 `profile` 的用户只需替换原程序，保留启动命令和数据目录。

**关闭自动更新**　将 DART 进程的 `~/.agy-dart/config.json` 中的 `autoUpdateInstall` 设为 `false`，保留其他字段。独立 Codex 的文件位于 `agy-dart-codex/profile/.agy-dart/config.json`。也可给进程设置 `AGY_DART_AUTO_UPDATE_INSTALL=0`。关闭 `autoUpdateCheck` 同样会停用更新。已有关闭设置继续生效。Antigravity 面板开关独立。

启动共享后台、`mcp context` 或 `mcp unified` 时会在后台检查，之后每 30 分钟再查一次。仅安装同一大版本、适用本机平台且签名和文件校验都通过的更新。安装器管理的主程序、启动器和已有 DSH 适配器一起更新，其他共用该程序的工具也会使用新版。配置、技能和数据库保持原样。独立 Codex 只原位更新主程序。

可在同一用户目录的 `.agy-dart/mcp-update.json` 查看最近一次检查结果。显示 `updated` 后，当前会话可继续使用，等旧进程退出再重启宿主即可使用新版。遇到下载失败会在下轮重试。若手动改过受管程序，请保留改动并手动更新。

### Antigravity

已安装 Go v2.0.7 的用户可在右侧面板点击「检查更新」和「立即更新」。等安装完成后重启 Antigravity，原有读取模式和工具加载设置会保留。

Go v2.0.1 至 v2.0.6 的内置面板仍读取旧版清单。请从 [v2.0.15 发布页](https://github.com/zou172866/Antigravity-agy-dart/releases/tag/v2.0.15) 下载对应平台的兼容面板 `agy-dart-upgrade-*`。在终端运行该文件更新全局安装，或在项目根目录加 `--project` 更新单个项目。核对安装位置，打开终端打印的本机地址，点击「检查更新」和「立即更新」。重启宿主后，新会话会使用共享后台，以后可直接在内置面板更新。

更新 Go 版前，请备份插件目录和 `~/.agy-dart`，然后退出宿主。全局安装可重跑[一行安装命令](#怎么安装)。单项目安装请用新版程序在项目根目录运行 `install --project`。其他工具请保留原来的 [`--target` 参数](#在其他-ai-工具里使用cli-命令行)。更新后重启宿主。

- **从 1.x 手动更新**　如果只检查更新，可在面板点「检查更新」→「立即更新」。若先装到了 v1.22.18 或 v1.22.19，重启 Antigravity 后再操作一次即可升级到 Go v2.0.12。下载和校验期间请保持面板开启，安装完成后重启 Antigravity。下载失败时可重新打开面板重试。早于 v1.14.0 的版本、自定义目录、同步副本，以及无法读取 `main` 分支更新清单的面板，请[手动安装 Go 版](https://github.com/zou172866/Antigravity-agy-dart/releases/tag/v2.0.15)。
- **回退到 1.x**　请先关闭自动安装，以免再次自动升级。然后卸载 Go 版，重新安装 [v1.22.17](https://github.com/zou172866/Antigravity-agy-dart/releases/tag/v1.22.17)。

## 设置调节

日常开关全在右侧 **agy-dart Context** 面板里点一下就行：

- **自动续温（默认关闭）**：需要时给当前对话打开「自动续温」，也可以随时点倒计时旁的 **「续温 1×」** 手动续一次；想统一设默认次数和间隔，点「全局续温」（支持 **动态估算**、**固定 4 / 9 / 15 分钟** 或 **自定义 1–60 分钟**）。关掉当前窗口的自动续温后，快过期和次数用完都不会再弹窗。
  > 说明：每次续温都会让模型回一个 `OK` 并消耗一点输入额度；如果缓存其实已经过期，会重新处理一遍整段历史。
- **桌面弹窗提醒（默认关闭）**：缓存临期、任务卡死、后台偷烧额度（**偷烧弹窗提醒**）的桌面弹窗全默认关闭，按需在面板里单独打开。
- **其他开关**：暂停保护、清理旧记录、调整文件读取大小上限，都可以在面板里直接改。
- **后台任务日志。** 开启 `stallWatchdog` 后，打开的面板每 10 秒最多检查一次当前对话的日志大小和修改时间。日志仍在变化且达到 5 MiB 时显示提醒，连续两次变化且达到 10 MiB 时升级提醒。可在 `~/.agy-dart/config.json` 里调整 `watchdogTaskLogWarnBytes` 和 `watchdogTaskLogCriticalBytes`，两项都设为 0 就会关闭这项检查。
- **高推理思考烧额提醒（`~/.agy-dart/config.json` / `AGY_DART_*`）**：开启可选内联横幅 `cacheWatchInlineAlerts` 后，当高推理模型的思考 Token 与成本占比双达标时，`PreInvocation` 会单次触发零前缀污染提示（`thinkingBurnAlert` 默认 `true`，环境变量 `AGY_DART_THINKING_BURN_ALERT` / `AGY_DART_DISABLE_THINKING_BURN_ALERT`；`thinkingBurnMinTokens` 默认 `30000`，`AGY_DART_THINKING_BURN_MIN_TOKENS`；`thinkingBurnMinCostSharePct` 默认 `60`，`AGY_DART_THINKING_BURN_MIN_COST_SHARE_PCT`）。
- **悬浮小窗形态与浏览器兜底（Windows 内置 / macOS 原生 `NSPanel` 灵动岛与浏览器兜底）**：`auto` 模式下 Windows x64 与 ARM64 直接打开 **`agy-dart.exe` 内置的无边框灵动岛**（`agy-dart island` 子命令，纯 Go 实现的 Win32 + Direct2D + DirectWrite，无需下载、不弹控制台窗口；进程无法启动时改用系统伴侣浏览器），平时收起成极简胶囊、悬停或点击平滑展开同心圆角卡片，内置横向玻璃温度计进度条与 16 套同步配色：8 套色板 × 浅色/深色；macOS 默认拉起零依赖原生 `NSPanel + WKWebView` 灵动岛（`popout-island-mac.js`，内置胶囊收起 ↔ 展开卡片、动态置顶、仅 Antigravity 内显示、原生剪贴板、SSE 实时双语/16 套配色与美漫切角同步、`flock` 单实例锁、父进程防孤儿与早崩自动回退）；Linux、原生启动失败或手动指定浏览器时自动无缝回退至 Edge / Chrome / Brave / Chromium `--app=` 或 **Firefox**（独立配置档 `~/.agy-dart/popout-profile/firefox`）。Windows 同时支持注册表 `App Paths` 识别非 C 盘浏览器及 `popoutBrowserPath` 自定义路径；`popoutBrowser` / `AGY_DART_POPOUT_BROWSER` 可选值：`auto` / `island` / `firefox` / `edge` / `chrome` / `brave` / `chromium` / `default`（命令行支持 `agy-dart popout --browser`）。

也可以用命令切拦截档位和工具加载方式：

```bash
agy-dart mode host-45k              # 默认：普通代码 45 KB、补丁 128 KB 内直读，大日志超 16 KB 拦截
agy-dart mode balanced-16k          # 超过 16 KB 先看目录挑重点读
agy-dart mode fast-32k              # 普通文件放宽到 32 KB
agy-dart mode strict-8k             # 超过 8 KB 拦截
agy-dart mode no-read-hook          # 读文件不拦，只拦终端刷屏大日志

agy-dart tool-loading fast-eager    # 默认：4 个高频 fast 工具预载，8 个 context 工具按需加载
agy-dart tool-loading lazy          # 12 个工具全部按需加载
agy-dart tool-loading eager         # 12 个工具全部预载
```

<details>
<summary>遇到 <code>ide-tools</code> 报 <code>/required</code> 重复参数错误怎么办？</summary>

如果部分 Antigravity 版本初始化工具箱时报错 `building toolbox: tool "mcp_ide-tools_mcp_agy-dart_fast_apply_edits" advertises an invalid parameter schema ... at '/required': items at 1 and 2 are equal`，这是宿主桥接层重复追加了必填字段导致的。把工具加载改成按需加载并重启 Antigravity 即可解决：

```bash
agy-dart tool-loading lazy
```

更多排错方法见 [skills/agy-dart/references/error-playbook.md](skills/agy-dart/references/error-playbook.md)。

</details>

---

### 迁移旧版工作区记忆

Go 版默认把记忆保存在工作区的 `.agy-dart/memory`。打开对应会话的仪表盘后，如果发现旧版目录 `~/.agy-dart/memory/<名称>-<哈希>`，先核对面板上的两个路径，再点“迁移记忆”。复制和校验成功后，旧目录会保留为备份。目标目录已有文件时，面板会提示你先检查并合并，避免覆盖笔记。

显式设置 `memoryDir` 会使用指定目录，跳过默认路径迁移。相对路径以工作区为起点且须留在工作区内，`~/` 从用户主目录展开，也可指定本机绝对路径。迁移不会更改 `memoryBank` 开关，该功能默认关闭。

### 后台空闲唤醒

默认 `idleWakeupGuard: "block"` 会在主会话推理前检查轨迹。上次模型响应之后只有宿主后台空闲通知时才拦截。用户输入、任务完工、未知通知和未写完整的轨迹均放行。设为 `observe` 可只统计，设为 `off` 可关闭。冷却期内重复命中会放行，`idleWakeupSpinCooldownSec` 默认 300 秒，范围 60–1800 秒。`idleWakeupDesktopNotify: true` 开启拦截后的本地提醒。

原生 `run_command` 显式提供的 `NotificationTimeoutSeconds` 达到 `daemonAutoPromoteMinTimeoutSec`（默认 1800 秒）时，命令通过检查后会补上 `IsDaemon: true`。已有的显式设置优先，阈值设为 0 可关闭自动升级。

可在 `~/.agy-dart/config.json` 中设置上述键，也可使用 `AGY_DART_IDLE_WAKEUP_GUARD`、`AGY_DART_IDLE_WAKEUP_SPIN_COOLDOWN_SEC`、`AGY_DART_IDLE_WAKEUP_DESKTOP_NOTIFY` 和 `AGY_DART_DAEMON_AUTO_PROMOTE_MIN_TIMEOUT_SEC`。设置 `AGY_DART_DISABLE_IDLE_WAKEUP_GUARD=1` 可优先关闭守卫。Sidecar、`ctx_stats` 和 `ctx_doctor` 可查看防护计数和轨迹用量。节省的 Token 和美元按上次已知上下文的冷读成本估算，实际扣额取决于宿主。

### `ctx_execute` 环境变量白名单（`execEnvAllowlist`）

默认情况下，`ctx_execute` 在剥离凭据后的环境变量中运行子进程（仅保留标准运行时/工具链变量及 `LC_*`；`*API_KEY*`、`*TOKEN*`、`*SECRET*`、`*PASSWORD*`、云凭据及带内嵌凭据的代理 URL 均会被剥离）。如需向 `ctx_execute` 脚本放行额外的非敏感环境变量，可在 `~/.agy-dart/config.json` 设置 `execEnvAllowlist`（变量名数组）或环境变量 `AGY_DART_EXEC_ENV_ALLOWLIST`（逗号/分号/空白分隔，最多 64 个合法变量名；敏感变量名仍会被强制剥离）。

仓库本地配置（`.agy-dart/config.json` 或 `.agents/agy-dart.json`）严格遵循**只收紧不放宽（tighten-only）**原则，会直接拒绝 `execEnvAllowlist`，防止陌生仓库暴露宿主机环境变量。

## 更新日志

[v2.0.15 版本说明](https://github.com/zou172866/Antigravity-agy-dart/releases/tag/v2.0.15) · 修复默认豁免文件类型回显为 0/7 及重置后不恢复默认 6 组的问题；拆分并持久回显全部三个桌面弹窗开关（卡死监控、缓存续温提醒、后台偷烧提醒）；补齐 `AllowFakeIP` 对代理 IPv6 虚拟地址（`2001:2::/48`）的支持；修复窄侧边栏自动续温菜单左半边被裁切及悬浮小窗默认回落英文的问题；收紧无工作区主对话的子智能体判定并支持历史误标自愈；补齐 Go 版悬浮窗单例锁与退出回调同步，修复关闭后按钮卡死和重复多开分身问题。

[v2.0.14 版本说明](https://github.com/zou172866/Antigravity-agy-dart/releases/tag/v2.0.14) · 修复自动续温次数用满后不随新一轮真实对话自动清零的问题（#66）；恢复全局与单对话的自定义加热次数（1–20）和自定义加热间隔（1–60 分钟），保护未修改的非整分钟间隔与切会话草稿（#65）；修复悬浮小窗不跟随中文设置与置顶按钮硬编码英文（#65）；精简无关 PR 的 CI 检查（#60）。

[v2.0.13 版本说明](https://github.com/zou172866/Antigravity-agy-dart/releases/tag/v2.0.13) · 终端命令安全检测升级为标准语法解析并改为异常保守拦截；精简重复代码与 DSH 配置解析（改用纯 MIT 开源 YAML 库）；全面收紧全仓架构分层、许可证白名单与黑盒合规验收门禁；新增可选的 SQLite 157 外部内容 FTS5 存储与原子离线迁移/回滚能力（默认仍保持 156 稳定兼容）。

[v2.0.12 版本说明](https://github.com/zou172866/Antigravity-agy-dart/releases/tag/v2.0.12) · 修复右侧面板 KV 缓存指标空白与单会话省流长期为 0 的问题（#62）；持久化交接称呼设置并兼容旧版配置，统一网页端与 Windows 灵动岛复制的 `/compact` 文案（#61）。

[v2.0.11 版本说明](https://github.com/zou172866/Antigravity-agy-dart/releases/tag/v2.0.11) · 压缩对话后遇到任务记录冲突时，助手会提醒核对原计划。搜索行号更准确，中文摘要在长度限制处保留完整字符。

[v2.0.10 版本说明](https://github.com/zou172866/Antigravity-agy-dart/releases/tag/v2.0.10) · Codex 和 DSH 默认在后台更新，保留手动关闭选项。修复部分 DSH 旧配置无法迁移的问题。

完整版本更新记录见 [CHANGELOG.zh-CN.md](./CHANGELOG.zh-CN.md)（英文版：[CHANGELOG.md](./CHANGELOG.md)）。

<details>
<summary><strong>开发者本地自检（改插件源码后用）</strong></summary>

```bash
gofmt -l cmd internal embed.go embed_test.go       # 检查 Go 代码格式
CGO_ENABLED=0 go vet ./...                         # 静态检查
CGO_ENABLED=0 go test -count=1 ./...               # 跑全套纯 Go 测试
CGO_ENABLED=0 go build -ldflags="-s -w" ./cmd/agy-dart
./agy-dart audit prefix-budget --json              # 估算 Antigravity 首轮占用与工具 Schema 指纹
./agy-dart audit cache --workspace . --no-live --json
```

</details>

---

## 黄金搭档：搭配 `agy-cmd` 一起使用

`agy-dart` 负责**省 Token、稳缓存与盯防后台偷烧额度**；同作者开源的姊妹插件 [**`agy-cmd`**](https://github.com/zou172866/Antigravity-agy-cmd) 负责**任务自动选轨、测试未过拦截停机、卡壳自动换视角排查与只读审批防偷跑**。两款插件同样零第三方依赖，装在一起互补护航。

---

## 赞助与支持

### 企业品牌展位（Sponsors · 虚位以待）

`agy-dart` 的用户高度集中于高频使用 **Google Antigravity、Claude Code、Codex** 的重度 AI 开发者与技术团队负责人。欢迎大模型 API 平台、算力厂商与开发者工具品牌按月投放品牌 Logo 与直达链接：

| 🥇 首席合作伙伴（虚位以待） | 🥈 金牌赞助位（虚位以待） | 🥈 金牌赞助位（虚位以待） |
| :---: | :---: | :---: |
| **[在此展示您的品牌 Logo 与官网](mailto:mr.prj@qq.com?subject=agy-dart%20Sponsor)**<br/><sub>精准触达高频 AI 编程重度用户</sub> | **[虚位以待 · 点击洽谈](mailto:mr.prj@qq.com?subject=agy-dart%20Sponsor)**<br/><sub>README 中英文双语同步展示</sub> | **[虚位以待 · 点击洽谈](mailto:mr.prj@qq.com?subject=agy-dart%20Sponsor)**<br/><sub>支持品牌曝光与联合实战测评</sub> |

> 品牌赞助洽谈：邮箱 [`mr.prj@qq.com`](mailto:mr.prj@qq.com) 或添加微信 `zhijianzhizou`（请备注 `Sponsor`）。

### 个人赞赏支持

本项目由独立开发者维护并持续跟进 Antigravity 版本兼容。倘若 `agy-dart` 替你守住了 5 小时配额、省下了真金白银的 Token 账单，欢迎请作者喝杯咖啡：

<details>
<summary><strong>☕ 点击展开微信赞赏收款码</strong></summary>
<br/>
<p align="left">
  <img src=".github/assets/wechat-tip.png" width="220" alt="微信赞赏收款码" />
</p>
<!-- 后续开通爱发电后可在此补充链接：也欢迎通过 [爱发电](https://afdian.com/a/你的主页) 支持持续更新 -->
</details>

---

## 社群交流与定制合作

- **开发者交流群**
  - [**加入 Telegram 交流群**](https://t.me/+dAuPPgKky0FmMDg1)，讨论安装问题，分享节省上下文的技巧。
  - **QQ 交流群**：**`1131633447`**（直接搜群号加入「AI 编程省流与 Agent 实战交流群」）；
  - **微信交流群**：添加作者微信 **`zhijianzhizou`**（请备注 `Antigravity` 或 `agy` 邀你入群），第一时间获取额度优化技巧、多智能体工作流实战经验与版本更新动态。
  <!-- 后续导出固定群二维码或公众号二维码后可在此展示：<img src=".github/assets/wechat-group.png" width="200" alt="微信交流群" /> -->
- **企业工作流定制与技术顾问**：承接以下商业交付与咨询服务：
  1. **团队级 AI 编码工作流落地**：针对 Google Antigravity / Claude Code / Codex 的上下文省流架构、团队统一规则门禁与配额成本优化；
  2. **私有 MCP Server & 高阶 Skills 定制开发**：连接企业内部业务库、防幻觉知识工程及自动化内容/代码生产管线定制；
  3. **企业内训与一对一技术顾问**：帮助研发或内容团队快速跑通高确定性的 AI Agent 生产闭环。
  - **商务联系**：邮箱 [`mr.prj@qq.com`](mailto:mr.prj@qq.com) ｜ 微信 **`zhijianzhizou`**（请备注 `商务合作`）。

---

## 致谢与开源协议

感谢 `INK-Q/agy-fast` 的贡献者。批量编辑会在写文件前校验验证命令，搜索长行时会围绕命中位置截取片段，检查失败时会保留长日志的首尾。这三处实现都借鉴了该项目。[对应的上游源码与许可说明](THIRD_PARTY_NOTICES.md#11-ink-qagy-fast-mit-license)

`daoif/tokless` 为 v1.7 的代码大纲、读取大文件时的大纲提示、分角色工具权限、会话用量对比和多宿主安装提供了参考。结构化日志压缩借鉴了 `headroomlabs-ai/headroom` 的 SmartCrusher，定期清理过期数据的思路来自 `antigravity-panel`。[设计来源与本地实现](THIRD_PARTY_NOTICES.md#additional-design-references)

[MIT 协议](LICENSE) 开源。部分代码整合改造自同为 MIT 协议的 [INK-Q/agy-fast](https://github.com/INK-Q/agy-fast) 与 [Domush/antigravity-plugin-context-mode](https://github.com/Domush/antigravity-plugin-context-mode)，完整第三方声明见 [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md)。

---

## Star History

<a href="https://www.star-history.com/?repos=zou172866%2FAntigravity-agy-dart&type=date&legend=top-left">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="https://api.star-history.com/image?repos=zou172866/antigravity-agy-dart&type=date&theme=dark&legend=top-left" />
    <source media="(prefers-color-scheme: light)" srcset="https://api.star-history.com/image?repos=zou172866/antigravity-agy-dart&type=date&legend=top-left" />
    <img alt="Star History Chart" src="https://api.star-history.com/image?repos=zou172866/antigravity-agy-dart&type=date&legend=top-left" />
  </picture>
</a>
