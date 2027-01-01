<div align="center">

**简体中文** · [English](README.md)　|　[安装](#怎么安装) · [更新](#怎么更新) · [社群](#社群交流与定制合作)

<h1><img src="assets/hero.zh-CN.webp" alt="agy-dart · 找得准，读得少。把上下文留给代码。小机器人手中的靶盘上，一支飞镖正中靶心。" width="100%" /></h1>

**查一条报错，何必让 AI 读完上万行日志？**<br />
agy-dart 在本地筛选日志，按需读取相关代码，把更多上下文留给分析和修复。

**选择工具**　[Antigravity](#怎么安装) · [Codex](#在其他-ai-工具里使用cli-命令行) · [Claude Code](#在其他-ai-工具里使用cli-命令行) · [DeepSeek Harness](#在其他-ai-工具里使用cli-命令行)

[![GitHub Stars](https://img.shields.io/github/stars/zou172866/Antigravity-agy-dart?style=flat&label=Stars&labelColor=141414&color=FFC900)](https://github.com/zou172866/Antigravity-agy-dart/stargazers) [![Clones](https://img.shields.io/endpoint?url=https://raw.githubusercontent.com/zou172866/repo-traffic-archive/main/badges/Antigravity-agy-dart.json)](https://github.com/zou172866/repo-traffic-archive) [![加入 Telegram 交流群](https://img.shields.io/badge/Telegram-087FB9?logo=telegram&logoColor=white)](https://t.me/+dAuPPgKky0FmMDg1)<br />
如果它帮你找到了关键线索，欢迎点亮右上角的 **Star**。

</div>

## 隔着 6 万行重复日志，两条警告都在

在[这次模拟构建测试](https://github.com/zou172866/Antigravity-agy-dart/blob/6e1d2aa69976d49b6df8445d20c0abbc8e4da302/tests/v1.6-fast-hardening.test.mjs#L1145-L1170)中，`agy-dart_fast` 的 `run_checks` 把 6 万行相同的构建信息缩成了 **1 行**，同时保留了首尾两条警告和完成状态。

```text
warning: EARLY_CODEC_FALLBACK
compiled asset manifest
warning: LATE_SCHEMA_MISMATCH
audit finished
```

这次实测的原始日志为 **1,440,075 字节**，完整 MCP 回复为 **354 字节**，含 JSON-RPC 封装。这里比较的是一次工具调用的字节数，整段对话的 Token 用量和费用还取决于模型和任务。

<details>
<summary>在本地复现这组测试</summary>

[安装 Node.js](#怎么安装) 后，在源码仓库根目录运行下面的命令。第一条用例检查两条警告和完成信息是否保留，以及回复是否在 8,800 字节内。回复包含耗时，所以不同运行的字节数可能略有变化。

```bash
node --test --test-name-pattern="fast evidence survives capture and escaped JSON-RPC budgets" tests/v1.6-fast-hardening.test.mjs
```

</details>

## 怎么安装

下方命令安装的是 1.x 用户使用的 **v1.22.19 过渡版**。新用户可直接安装 [Go v2.0.12 正式版](https://github.com/zou172866/Antigravity-agy-dart/releases/tag/v2.0.12)。

需要先安装 **Node.js 22.16+（22.x）或 24+**。插件零第三方依赖，安装时会自动检查 Node.js 内置的本地搜索数据库（SQLite FTS5 / trigram）是否可用。

[各工具功能对比](#支持的-ai-编程工具) · [设置](#设置调节) · [更新日志](#更新日志) · [赞助与支持](#赞助与支持)

### 方法一：终端一行命令直装（免手动克隆）

**Windows（PowerShell）：**

```powershell
irm https://raw.githubusercontent.com/zou172866/Antigravity-agy-dart/v1.22.19/install.ps1 | iex
```

**macOS / Linux：**

```bash
curl -fsSL https://raw.githubusercontent.com/zou172866/Antigravity-agy-dart/v1.22.19/install.sh | sh
```

装好后重启或刷新 Antigravity，打开新对话。在右侧辅助面板选择 **agy-dart Context** 就能查看上下文用量。

### 方法二：直接发给 Antigravity 帮你装

复制下面这句发给 Antigravity 就行：

```text
请将 https://github.com/zou172866/Antigravity-agy-dart.git 的 v1.22.19 标签克隆到临时目录，运行其中的 scripts/install.mjs install 完成全局安装并跑 doctor 自检（Windows 如未安装 rg 请同时传 --install-rg）。
```

### 方法三：克隆仓库自定义安装

```bash
git clone --branch v1.22.19 --depth 1 https://github.com/zou172866/Antigravity-agy-dart.git
cd Antigravity-agy-dart
```

安装到 Antigravity 时，按系统选择下面一条命令。其他工具请跳到[对应的安装命令](#在其他-ai-工具里使用cli-命令行)。

**Windows PowerShell**（`-InstallRg` 可同时安装快速搜索工具 `rg`）

```powershell
.\install.ps1 -InstallRg
```

**macOS / Linux**

```bash
./install.sh
```

<details>
<summary>管理命令、面板排查、压缩后检查和卸载说明</summary>

**常用管理命令：**

```bash
node scripts/install.mjs install                     # 全局安装（本机有 GEMINI_HOME 或 T3 ACP 目录会自动同步）
node scripts/install.mjs install --project /项目路径  # 只装到单个项目
node scripts/install.mjs doctor                      # 检查安装状态
node scripts/install.mjs uninstall                   # 卸载
```

升级重装会自动保留你自建的 `rules/*.local.md`；以前单独装过旧版 `agy-fast` 或 `antigravity-plugin-context-mode` 的话，去插件列表把旧的关掉即可。

**找不到右侧面板时**，在 Antigravity 2.40+ 展开右侧辅助面板（Aux Pane），选择 **agy-dart Context**。也可以在支持 Sidecar 链接的 Antigravity 对话里打开 `sidecar://agy-dart/dashboard/`。如果希望面板服务启动时自动打开灵动岛，在 `~/.agy-dart/config.json` 中设置 `"islandAutoLaunch": true`。

运行 `agy-dart doctor`，查看 **Sidecar live**。独立面板验证通过后会显示本机直达网址。由反重力托管的面板显示端口和在反重力内打开的 Sidecar 链接。如果升级前面板已经在运行，请重启面板一次，让它登记运行状态。JSON 报告保留表示安装状态的 `sidecar` 字段，新增 `sidecarRuntime` 列出运行中的实例。

**压缩后核对检查结果**　提交代码不会清除检查失败。即使最新测试通过，也请查看 `ctx_resume` 的 `unresolvedFailures`。重跑时保持原工作目录、文件、分片、配置和测试名大小写。长命令会显示首尾，两个省略号之间是简短标识，重跑请使用工具回执中的原命令。旧版截断的筛选条件如果无法通过原会话核实，失败记录会保留。旧版曾误判通过的检查需要重新运行。

**搭配其他插件使用时**，agy-dart 已包含 agy-fast 的批量工具。同时启用独立的 agy-fast 会重复加载工具和规则。若还用 Tokless 做审计，可先单独运行 agy-dart，再加上 Tokless，用相同的任务对比耗时、输入量和缓存命中率。

本机存下来的文档索引和用量记录保存在 `~/.agy-dart/context.db`，卸载插件时不会误删。想清掉当前对话的索引，卸载前让 AI 跑一次 `ctx_purge`（软件没传会话 ID 时会清理当前项目的未归属记录）；想把所有项目的记录一并清干净，带上 `scope: "all"` 即可。全局卸载也会清理安装器记录过的 Gemini / T3 同步副本；遇到早年手动装过、无法确认归属的旧副本时，会列出路径和单独清理命令，不会乱删。

</details>

---

## 在其他 AI 工具里使用（CLI 命令行）

**Codex 独立插件** · [下载 GTP-dart 0.1.0 经典灵动岛版（ZIP）](https://raw.githubusercontent.com/zou172866/Antigravity-agy-dart/main/gtp-dart/GTP-dart-0.1.0-classic-island.zip) · [安装与使用](gtp-dart/README.md#安装-codex-插件)

GTP-dart 有自己的[工具清单](gtp-dart/README.md#mcp-tools-gtp_dart)。在 Codex 里使用上面演示的 `run_checks`，请选择下方的命令行安装方式。

先按[方法三](#方法三克隆仓库自定义安装)克隆仓库并进入目录，再选一条命令。安装器会把还原清单保存在 `~/.agy-dart/`。

**Claude Code**

```bash
node bin/agy-dart.mjs install --target claude
```

**OpenAI Codex**（与独立插件二选一）

```bash
node bin/agy-dart.mjs install --target codex
```

**DeepSeek Harness**（可选 `--profile <名称>` 或 `--mcp-only`）

```bash
node bin/agy-dart.mjs install --target dsh
```

DSH 使用独立目录 `~/.agy-dart/dsh-runtime`。升级已有配置时，逐个运行 `node bin/agy-dart.mjs install --target dsh --profile desktop`，把 `desktop` 换成对应的配置名。旧共享目录会保留，供其他工具继续使用。仅使用 MCP 的配置请保留 `--mcp-only`。

DSH 原生插件会把工具调用关联到当前会话。压缩后，插件最多回看 8,192 个事件、256 KiB 用户文本，预览本会话中识别出的用户约束。预览不完整时，可用 `ctx_resume` 查看恢复结果，再按提示用 `ctx_search` 分页读取。授权不明确时应向用户确认。仅安装 MCP 时不会启用这些原生功能。

<details>
<summary>其他命令行工具与默认安装方式</summary>

不指定 `--target` 时，`node bin/agy-dart.mjs install` 默认安装到 Antigravity。

```bash
node bin/agy-dart.mjs dashboard                      # 在浏览器里单独打开监控面板
node bin/agy-dart.mjs audit safety                   # 查最近有没有后台“偷烧额度”
node bin/agy-dart.mjs audit skills                   # 体检本机已装 Skill 各自占了多少开场额度
node bin/agy-dart.mjs audit harness --workspace .    # 0-LLM 静态体检旧模型冗余提示词、悬空复查与强制派工反模式
node bin/agy-dart.mjs outline <文件>                 # 查看大文件的函数/类目录（带行号）
node bin/agy-dart.mjs session <ID>                   # 看某次对话花了多少 token
node bin/agy-dart.mjs compare <前> <后>              # 对比两次对话的消耗
```

</details>

---

## 支持的 AI 编程工具

| 工具 | 接入方式 | 主要功能 |
| :--- | :--- | :--- |
| [**Google Antigravity**](#怎么安装) | 原生插件 | 5 个生命周期钩子、12 个 MCP 工具、实时面板、灵动岛、额度监测和会话交接 |
| [**OpenAI Codex**](gtp-dart/README.md#简体中文) | [GTP-dart 独立插件](gtp-dart/README.md#安装-codex-插件) 或 [命令行](#在其他-ai-工具里使用cli-命令行) | 独立插件提供本地日志检索、按线程保存的检查点和可选的 Windows 只读灵动岛 |
| [**Claude Code**](#在其他-ai-工具里使用cli-命令行) | `--target claude` | 接入 `fast` 和 `context` 两个 MCP 服务，卸载时可还原配置 |
| [**DeepSeek Harness**](#在其他-ai-工具里使用cli-命令行) | `--target dsh` | 独立运行环境、按会话检索、压缩后找回用户更正 |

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

### 2. 挡住刷屏废话，大文件先看目录
跑一次测试吐出 3000 行日志，插件只挑关键报错给 AI（比如第 42 行失败，其余 199 个通过），完整原文存本地随时可查。遇到几千行的大代码文件，先免费递上带行号的目录，AI 只挑要改的那几十行去读。

### 3. 看清缓存状态，按需自动续温
插件会尽量保持每次请求的开头内容稳定，并减少短时间内反复重读没改过的文件；不过实际缓存命中率仍会受 Antigravity 本身和云端服务影响（如果你用了动态换节点的代理，命中率飘忽时可以先固定单一节点对比排查）。自动续温和缓存快到期时的桌面提醒默认关闭；打开后每段对话默认最多自动续 1 次，发新消息重新计数，次数和间隔都可在面板里调。

### 4. 右侧监控面板与崩溃/卡死抢救
右侧面板一眼看清：上下文还剩多少、缓存还剩几分钟过期、一共挡掉了多少废话。多开项目窗口时，哪个后台窗口快满或一直转圈不出字，右下角弹窗直接标明项目名和对话标题，点一下就能切过去；万一对话真卡死或快爆上限，点一下面板把当前进度打包，贴到新对话就能接着干。

### 5. 揪出后台“偷烧额度”（安全审查监测）
Antigravity 偶尔会在后台反复重审长对话，悄悄把 5 小时额度烧干甚至触发 429 报错。插件会自动盯着本地运行日志（重启软件也不丢账本）：平时没事就安静收成一行不打扰；一旦发现后台正在反复重审或接近额度红线，面板会自动展开用大白话告诉你现在怎么做，点一下「整理进度，换新对话」就能及时换窗止损。

### 6. 原生灵动岛与 16 套持久化主题
支持一键弹出轻量悬浮灵动岛（Windows 纯原生程序冷启动约 29 毫秒、内存约 5 MB；macOS 原生悬浮面板，Linux 自动回退独立小窗）：平时缩在屏幕顶部成一枚极简胶囊，悬停或点击平滑展开查看上下文水位、缓存倒计时和剩余额度，不抢焦点，默认「仅在 Antigravity 内显示」。内置 **16 套同步配色**（**8 套色板** × 浅色/暗夜，含马卡龙、樱花、零号机、《无主之地》三代美漫 HUD、糖果弹窗与经典蓝），重开窗口、清缓存或升级插件后主题都不会丢失。

### 7. 拦住后台空闲唤醒，不白烧一整轮额度
电脑挂机或长命令等待期间，宿主偶尔会发一条后台空闲通知把主对话悄悄叫醒、白白重读整段历史上下文。插件默认自动识别并拦停这类纯空闲唤醒，只在有你的新消息、后台任务真正完工或其他正常通知时才放行，并可把超长等待命令自动升为后台守护模式，避免反复打扰。

### 其他贴心小功能
1. **连续压缩对话（`/compact`）后不断片**：后台自动记着改过哪些文件、最近测试过没过、你对每个文件给过/撤回过哪些读写授权，以及之前读过的文件内容和子任务结论，就算连续压缩多次，AI 也能直接接着干。
2. **长文档与网页存本地按需搜**：几万字的开发文档或网页按章节存进本机，用到哪段按关键词搜哪段，不硬塞进对话。
3. **大日志和大表格先在本地筛完再汇报**：几十 MB 的日志、CSV 或几万行 JSON，AI 先在本地受限脚本执行器（以当前系统用户身份运行，采用环境变量白名单并过滤凭据、封顶输出）跑几行脚本做统计（比如筛出报错最多的 5 个接口），只把结论带回对话；大 JSON 还会自动挑出报错的异常条。
4. **新对话自动附带项目目录**：刚开对话时自动给 AI 一份精简目录、常用脚本和核心文件清单，不用每次从头摸黑找文件。
5. **死循环及时喊停**：AI 连续出现「改代码 → 报错 → 改回去 → 又报错」或原地打转时，在界面弹一条只给你看的提示（不占模型上下文）。
6. **密钥打码与敏感文件防护**：日志和网页里的 API Key、口令自动打码；可挡住 AI 误读 `.env` 等敏感文件，并防止陌生仓库的 Git 配置偷偷执行外部命令。
7. **把单次返回压在 8.8 KB 内**：Antigravity 单次工具返回超过约 10 KB 会转存临时文件、害 AI 多跑一轮去读；插件把返回稳在 8.8 KB 内，还会把简短命令省下的字数匀给真正报错的长堆栈。
8. **面板看账本、聊天内联卡片与一键更新**：右侧面板可看上下文都花在读文件、终端还是子助手上，查看最近 15 轮缓存命中走势，调 `ctx_stats` / `ctx_doctor` 还能直接在聊天里看交互式诊断卡片（Antigravity `v2.35.1+` 支持一键点进右侧面板）；顶栏支持一键检查/自动更新，命令行还能拿历史记录测算缓存和续温成本。
9. **和各类 Skill 放心叠加，还能做体检与扣额归因**：你装的各类 Skill 照常管流程，插件在底层负责防盲读、压日志和保缓存，互不打架；跑 `node bin/agy-dart.mjs audit skills` 查各 Skill 开场占用，或跑 `node bin/agy-dart.mjs audit quota`（配合 `--mark-gemini` / `--mark-claude-gpt` 与 `--calibrate-baseline`）按模型池拆清 1× 正常消耗、思考 Token 成本归因与按模型均价拆解（`modelBreakdown`）、`#1890` 自定义 Agent 4× 越界与 `#1886` 后台安全审查。

**怎么看输出统计**　`ctx_stats` 用可比较的命令输出和裁剪前的搜索结果作基数，扣除已记录的工具回复，包括切片、索引、编辑和回查。负差只表示回复比这份基数大。拦截提示、请求量和索引量单列。旧记录仍可查询，缺少完整回复长度的记录及缺失片段不计收益。Token 按每 4 字节折算，无法据此推断模型实际用量、缓存或费用。

</details>

<details>
<summary>查看 Antigravity 插件架构和工程检查</summary>

[![CI](https://github.com/zou172866/Antigravity-agy-dart/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/zou172866/Antigravity-agy-dart/actions/workflows/ci.yml)
[![License: MIT](https://img.shields.io/badge/License-MIT-98F5FF.svg)](LICENSE)
[![Glama MCP](https://glama.ai/mcp/servers/zou172866/Antigravity-agy-dart/badges/score.svg)](https://glama.ai/mcp/servers/zou172866/Antigravity-agy-dart)
[![Security Policy](https://img.shields.io/badge/Security-Policy-818cf8.svg)](SECURITY.md)

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/architecture-dark.zh-CN.svg" />
    <source media="(prefers-color-scheme: light)" srcset="assets/architecture-light.zh-CN.svg" />
    <img alt="agy-dart 架构示意图" src="assets/architecture-dark.zh-CN.svg" width="860" />
  </picture>
</p>

[审阅简报](AI_REVIEW_BRIEF.md) · [安全说明](SECURITY.md) · [开源致谢](THIRD_PARTY_NOTICES.md)

</details>

---

## 怎么更新

如果你使用 v1.14.0 或更新的 1.x 版，并已开启自动检查和自动安装，标准全局或单项目安装会在 Antigravity 面板运行时先收到 v1.22.19。过渡版启动后会自动升级到 Go v2.0.12，无需额外确认。自动安装默认关闭，只检查更新的用户仍可手动选择升级时间。

### 在面板手动更新
1. 打开 Antigravity 右侧的 **agy-dart Context** 面板，点顶栏 **「检查更新」**，发现新版后点 **「立即更新」**。如果先装到了 v1.22.18 或 v1.22.19，重启 Antigravity 后再检查一次，更新至 Go v2.0.12。
2. 如果 GitHub 直连较慢，点顶栏的 **「自动 / 官方直连 / 国内镜像」** 切换到国内镜像再查。

### 直接安装 Go 版
退出宿主，备份插件目录和 `~/.agy-dart`，从 [Go v2.0.12 下载页](https://github.com/zou172866/Antigravity-agy-dart/releases/tag/v2.0.12) 获取对应平台的可执行文件，并按 `SHA256SUMS.txt` 校验。macOS 和 Linux 先用 `chmod +x` 赋予执行权限。全局安装时给程序传入 `install`，单项目安装时在项目根目录传入 `install --project`。安装完成后重启宿主。

### 特殊安装方式与排查
- **自定义安装目录和其他宿主的副本**请手动安装 Go 版（手动更新面板时同步到其他宿主目录的兼容副本仍运行 Node，需要单独安装 Go 版）。插件目录里包含 `.git` 时，面板也会停用自更新，避免覆盖本地源码。
- **面板提示「缺少已校验安装包」或网络失败**时可按上方步骤直接安装 Go 版。如需单独安装过渡版，请使用[一行命令](#方法一终端一行命令直装免手动克隆)。
- **手动独立打开的网页面板 / 悬浮窗**：用 `node bin/agy-dart.mjs dashboard` 或 `popout` 手动拉起的独立进程，在升级写盘后不会突然退出断连，等方便时刷新或重开窗口即可切到新版。

### 升级会丢配置和历史数据吗？
**不会。** 升级会自动保留：
- 你的全部偏好设置与主题配色（`~/.agy-dart/config.json` 与 `~/.agy-dart/context.db`）；
- 已保存的文档索引、用量账本和后台审查记录（`~/.agy-dart/context.db`）；
- 你的自建规则（`rules/*.local.md`）与工具加载档位（`mcp_config.json`）。
- **Windows 原生灵动岛**：独立程序 `~/.agy-dart/bin/agy-dart-island-win-x64.exe` 会在下次拉起时自动验签并安全热替换（正在运行也能无缝升级，失败自动回退）。

---

## 设置调节

日常开关全在右侧 **agy-dart Context** 面板里点一下就行：

- **自动续温（默认关闭）**：需要时给当前对话打开「自动续温」，也可以随时点倒计时旁的 **「续温 1×」** 手动续一次；想统一设默认次数和间隔，点「全局续温」（支持 **动态估算**、**固定 4 / 9 / 15 分钟** 或 **自定义 1–60 分钟**）。关掉当前窗口的自动续温后，快过期和次数用完都不会再弹窗。
  > 说明：每次续温都会让模型回一个 `OK` 并消耗一点输入额度；如果缓存其实已经过期，会重新处理一遍整段历史。
- **桌面弹窗提醒（默认关闭）**：缓存临期、任务卡死、后台偷烧额度（**偷烧弹窗提醒**）与后台空闲拦截弹窗全默认关闭，按需在面板里单独打开。
- **原生灵动岛与 16 套同步配色**：点面板顶栏「外观」可切换浅色 / 暗夜 / 跟随系统与 **8 套色板**（共 **16 套同步配色**，重启和升级自动保留）；点弹出按钮自动启动 Windows 纯原生 `WinExe` 或 macOS 原生悬浮灵动岛（Linux 或异常时无缝回退迷你浏览器窗），支持「仅在 Antigravity 内显示」与可选开机自启。
- **后台空闲唤醒守卫（默认开启）**：自动拦下无意义的系统空闲唤醒通知，不白烧额度，也不打断你自己的输入或后台任务完工汇报；在面板、`ctx_stats` 和 `ctx_doctor` 里都能看到累计拦下次数与估算节省额。
- **高推理思考烧额提醒**：开启面板内联提醒后，当高推理模型的思考 Token 与成本占比过高时，会自动给出一次零干扰提示，方便及时收敛或换模型。
- **其他开关**：一键检查/切换更新源、暂停保护、清理旧记录、调整文件读取大小上限，都可以在面板里直接改。

也可以用命令切拦截档位和工具加载方式：

```bash
node scripts/install.mjs mode host-45k              # 默认：普通代码 45 KB、补丁 128 KB 内直读，大日志超 16 KB 拦截
node scripts/install.mjs mode balanced-16k          # 超过 16 KB 先看目录挑重点读
node scripts/install.mjs mode fast-32k              # 普通文件放宽到 32 KB
node scripts/install.mjs mode strict-8k             # 超过 8 KB 拦截
node scripts/install.mjs mode no-read-hook          # 读文件不拦，只拦终端刷屏大日志

node scripts/install.mjs tool-loading fast-eager    # 默认：4 个高频 fast 工具预载，8 个 context 工具按需加载
node scripts/install.mjs tool-loading lazy          # 12 个工具全部按需加载
node scripts/install.mjs tool-loading eager         # 12 个工具全部预载
```

<details>
<summary><strong>进阶配置与环境变量（<code>~/.agy-dart/config.json</code> / <code>AGY_DART_*</code>）</strong></summary>

- **后台空闲唤醒守卫**：
  - `idleWakeupGuard`（环境变量 `AGY_DART_IDLE_WAKEUP_GUARD`）：默认 `"block"`（自动拦截纯空闲唤醒），可改为 `"observe"`（仅统计）或 `"off"`（关闭）；设 `AGY_DART_DISABLE_IDLE_WAKEUP_GUARD=1` 优先关闭。
  - `idleWakeupSpinCooldownSec`（`AGY_DART_IDLE_WAKEUP_SPIN_COOLDOWN_SEC`）：冷却期内重复命中放行，默认 `300` 秒（范围 `60–1800`）。
  - `idleWakeupDesktopNotify`（`AGY_DART_IDLE_WAKEUP_DESKTOP_NOTIFY`）：设为 `true` 开启拦截后的本地弹窗提醒。
  - `daemonAutoPromoteMinTimeoutSec`（`AGY_DART_DAEMON_AUTO_PROMOTE_MIN_TIMEOUT_SEC`）：原生 `run_command` 显式传入的 `NotificationTimeoutSeconds` 达到该阈值（默认 `1800` 秒）时，通过检查后自动补上 `IsDaemon: true`（已有显式设置优先，设为 `0` 关闭）。
  - 节省的 Token 与美元按上次已知上下文的冷读成本估算，实际扣额取决于宿主。
- **高推理思考烧额提醒**（需先开启可选内联横幅 `cacheWatchInlineAlerts`）：
  - `thinkingBurnAlert`：默认 `true`（`AGY_DART_THINKING_BURN_ALERT` / `AGY_DART_DISABLE_THINKING_BURN_ALERT`）。
  - `thinkingBurnMinTokens`：默认 `30000`（`AGY_DART_THINKING_BURN_MIN_TOKENS`）。
  - `thinkingBurnMinCostSharePct`：默认 `60`（`AGY_DART_THINKING_BURN_MIN_COST_SHARE_PCT`）。
- **悬浮小窗形态与浏览器兜底**：
  - `popoutBrowser`（`AGY_DART_POPOUT_BROWSER`）：可选 `auto` / `island` / `firefox` / `edge` / `chrome` / `brave` / `chromium` / `default`（命令行支持 `node bin/agy-dart.mjs popout --firefox`）。
  - `auto` 模式下，Windows x64 优先启动零依赖原生 C++20 `WinExe` 灵动岛（`~/.agy-dart/bin/agy-dart-island-win-x64.exe`，SHA-256 + Ed25519 双重验签，ARM64/无网/异常无缝回退 WPF 脚本）；macOS 启动原生 `NSPanel + WKWebView` 灵动岛；Linux 或原生启动异常时自动回退 Edge / Chrome / Brave / Chromium `--app=` 或 Firefox（独立配置档 `~/.agy-dart/popout-profile/firefox`）。
  - Windows 支持读取注册表 `App Paths` 识别非 C 盘浏览器，也可用 `popoutBrowserPath`（`AGY_DART_POPOUT_BROWSER_PATH`）指定便携版浏览器路径。

</details>

<details>
<summary>遇到 <code>ide-tools</code> 报 <code>/required</code> 重复参数错误怎么办？</summary>

如果部分 Antigravity 版本初始化工具箱时报错 `building toolbox: tool "mcp_ide-tools_mcp_agy-dart_fast_apply_edits" advertises an invalid parameter schema ... at '/required': items at 1 and 2 are equal`，这是宿主桥接层重复追加了必填字段导致的。把工具加载改成按需加载并重启 Antigravity 即可解决：

```bash
node ~/.gemini/config/plugins/agy-dart/scripts/install.mjs tool-loading lazy
```

更多排错方法见 [skills/agy-dart/references/error-playbook.md](skills/agy-dart/references/error-playbook.md)。

</details>

---

## 更新日志

### v1.22.19

#### 本次更新了什么

- 将 1.x 自动与手动迁移落点从早期 Go v2.0.1 升级至 [Go v2.0.12](https://github.com/zou172866/Antigravity-agy-dart/releases/tag/v2.0.12)，避免老用户落地后遇到代理/Fake-IP 更新报错或因旧清单而停留在 v2.0.1。
- 从 v1.14.0 起，标准全局或单项目安装的 1.x 用户开启自动检查和自动安装后，Antigravity 内的面板会先收到 v1.22.19，启动后自动升级到 Go v2.0.12；已在 v1.22.18 的用户确认面板显示 **Go v2.0.12** 后点一次「立即更新」同样直达 Go v2.0.12。
- 只检查更新或关闭自动安装的用户保留原开关不变；自定义安装目录及其他宿主中的同步副本请手动安装 Go 版。

#### 怎么更新

**自动升级**　保持 Antigravity 面板开启。看到 Go 版安装完成的提示后，重启 Antigravity。升级会保留设置、历史记录和本地规则。v1.13.2 及更早版本无法自动收到过渡版，请直接安装 Go 版。

**面板手动更新**　在 agy-dart Context 中点击「检查更新」和「立即更新」。如果先装到了 v1.22.18 或 v1.22.19，重启 Antigravity 后再检查一次，看到 Go v2.0.12 后点击「立即更新」。

**直接安装 Go 版**　可跳过过渡版。退出宿主，备份插件目录和 `~/.agy-dart`，从 [Go v2.0.12 下载页](https://github.com/zou172866/Antigravity-agy-dart/releases/tag/v2.0.12) 获取对应平台的可执行文件，并按 `SHA256SUMS.txt` 校验。macOS 和 Linux 先用 `chmod +x` 赋予执行权限。全局安装时给程序传入 `install`，单项目安装时在项目根目录传入 `install --project`。安装完成后重启宿主。

#### English Summary

- Retargets 1.x-to-Go migration from legacy Go v2.0.1 to [Go v2.0.12](https://github.com/zou172866/Antigravity-agy-dart/releases/tag/v2.0.12), eliminating proxy/Fake-IP update errors and legacy-feed stranding on v2.0.1.
- With automatic checks and installation enabled, standard global and project installs from v1.14.0 onward upgrade via v1.22.19 to Go v2.0.12 without another prompt. Existing v1.22.18 users upgrade manually to Go v2.0.12 in one click.
- Your settings, history and local rules stay intact. Custom directories and secondary host copies should still install Go v2.0.12 directly.

<details>
<summary>技术细节与验证 / Technical Details & Verification</summary>

- 跨主版本自动安装仅适用于 v1.22.19 到已签名的 Go v2.0.12 兼容迁移包（`agy-dart-2.0.12.tgz`）。1.x 安装脚本固定使用 v1.22.19 源码标签。GitHub 最新正式版仍保持 Go v2.0.12。
- Go 迁移清单的 Ed25519 签名与 `agy-dart-2.0.12.tgz` SHA-256 摘要已校验，覆盖 `v1.22.17 → v1.22.19 → Go v2.0.12` 自动链与全局/单项目端到端迁移实测（含 `agy-dart-shim` 与 MCP 握手）。

</details>

<details>
<summary>查看 v1.22.12 至 v1.22.18 的更新记录</summary>

### v1.22.18

#### 本次更新了什么

- 从 v1.14.0 起，标准全局或单项目安装的 1.x 用户开启自动检查和自动安装后，Antigravity 内的面板会先收到 v1.22.18。过渡版启动后会自动升级到 [Go v2.0.1](https://github.com/zou172866/Antigravity-agy-dart/releases/tag/v2.0.1)，无需额外确认。
- 只检查更新或关闭自动安装的用户仍可自行决定何时升级。过渡版保留现有开关。自定义安装目录和其他宿主中的副本请手动更新。

#### 怎么更新

**自动升级**　保持 Antigravity 面板开启。看到 Go 版安装完成的提示后，重启 Antigravity。升级会保留设置、历史记录和本地规则。v1.13.2 及更早版本无法自动收到过渡版，请直接安装 Go 版。

**面板手动更新**　在 agy-dart Context 中点击「检查更新」和「立即更新」。如果先装到了 v1.22.18，重启 Antigravity 后再检查一次，看到 Go v2.0.1 后点击「立即更新」。

**直接安装 Go 版**　可跳过过渡版。退出宿主，备份插件目录和 `~/.agy-dart`，从 [Go v2.0.1 下载页](https://github.com/zou172866/Antigravity-agy-dart/releases/tag/v2.0.1) 获取对应平台的可执行文件，并按 `SHA256SUMS.txt` 校验。macOS 和 Linux 先用 `chmod +x` 赋予执行权限。全局安装时给程序传入 `install`，单项目安装时在项目根目录传入 `install --project`。安装完成后重启宿主。

#### English Summary

- With automatic checks and installation enabled, the Antigravity panel upgrades standard global and project installs from v1.14.0 or later in the 1.x series via v1.22.18 to Go v2.0.1 without another prompt. Restart Antigravity after installation. For v1.13.2 and earlier, install Go directly.
- Your settings stay unchanged. For manual updates, choose **Check Update** and **Update Now**. If the panel installs v1.22.18 first, restart Antigravity and repeat for Go. Update custom paths and secondary host copies manually.
- To skip the bridge, verify the [Go v2.0.1 binary](https://github.com/zou172866/Antigravity-agy-dart/releases/tag/v2.0.1) against `SHA256SUMS.txt`, then run it with `install` globally or `install --project` in your project root.

<details>
<summary>技术细节与验证 / Technical Details & Verification</summary>

- 跨主版本自动安装仅适用于 v1.22.18 到 Go v2.0.1。1.x 安装脚本固定使用 v1.22.18 源码标签。GitHub 最新正式版仍为 Go v2.0.1。
- Go 迁移清单的 Ed25519 签名已验证，清单指定了 `agy-dart-2.0.1.tgz` 和对应的 SHA-256 摘要。PowerShell 和 Shell 安装脚本均通过语法检查。
- Windows、macOS 和 Linux 可选 x64 或 ARM64 二进制文件。手动安装时可运行 `doctor` 检查安装状态。

</details>

### v1.22.17

#### 本次更新了什么

- 在侧栏或网页悬浮窗复制当前会话的事实简报、交接指令或压缩提示时，插件会重新读取最新内容。即使简报一直开着，新出现的失败和已通过的重试也能反映在复制结果里。
- 如果读取失败，或你在等待时切换会话、关闭简报，插件会保留原剪贴板内容。卡顿救援简报仍保留事发时的记录。
- 应用总览和历史总览不再把某个会话的检查结果当成全局结论。近期活动仍可查看，选中具体会话后可复制该会话的工作区、检查详情和来源。

#### 怎么更新

在 agy-dart Context 面板点击「检查更新」，再点「立即更新」，完成后重启 Antigravity。也可以重新运行安装命令升级。现有设置和历史记录会保留。

#### English Summary

- Live copies from the sidebar and web popout now refresh the selected conversation. A failed or superseded request leaves the clipboard untouched. Rescue snapshots retain their original evidence.
- App and lifetime overviews keep recent activity separate from individual session checkpoints. Select a conversation for its workspace, checks and sources.

<details>
<summary>技术细节与验证 / Technical Details & Verification</summary>

`sidecars/dashboard/ui/app.js` 在复制前重新取数并校验会话，取消网页悬浮窗的 5 秒复用窗口。`sidecars/dashboard/server.mjs` 隔离总览和会话检查点，复制触发的读取不会写入长期记忆。回归测试覆盖连续复制、延迟响应、读取失败和多会话总览。

</details>

### v1.22.16

#### 本次更新了什么

- 修复批量自动化会话或长时多窗口运行后，agy-dart Context 侧边栏持续 100% 占满单核 CPU 并反复报「连接已断开」的问题。
- 将宿主归档状态检查改为按数据库快照单次查询并在内存中复用，避免在历史会话较多时反复全表扫描归档索引；不涉及归档判断的日常检查与钩子调用不再触发归档查询。
- 扩容侧边栏会话身份缓存并改用最近使用淘汰策略，消除数百条会话轮询时的缓存抖动。
- 为已结束的闲置会话记录补充数量上限裁剪，仅清理超量且闲置超过 30 分钟的旧记录，完整保留活跃、后台待续与近期会话。

#### 怎么更新

在 agy-dart Context 面板点击「检查更新」，再点「立即更新」，完成后重启 Antigravity；也可以重新运行安装命令升级。更新保留现有设置和历史记录。

#### English Summary

- Fixed an issue where agy-dart Context sidecar could peg a CPU core at 100% and repeatedly show "Disconnected" after high-volume batch or multi-session runs.
- Replaced per-conversation full FTS archive scans with a single cached archived-ID set per database snapshot, and skipped archive lookups on non-archive hot paths.
- Raised the subagent identity cache capacity with true LRU eviction and added an atomic overflow cap for older finished idle leases while preserving active, background-pending, and recent sessions.

<details>
<summary>技术细节与验证 / Technical Details & Verification</summary>

在 `context/lib/watchdog-summaries.js`、`context/lib/store/settings-maintenance.js`、`context/lib/watchdog.js`、`context/lib/watchdog-lease-core.js` 与 `sidecars/dashboard/server.mjs` 引入按 DB 快照缓存的 `conversations_fts` 单次归档 ID 集合（`_ftsArchivedSetCache`）与 `skipArchived: true` 快路径（缓存命中自动升级 `archivedResolved`），将 `_subagentIdentityCache` 上限提至 `2048` 改为真 LRU，并在 `_pruneExpiredIdleLeases` / `cleanupStaleLeasesOnStartup` 增加 `MAX_IDLE_LEASE_RETENTION_COUNT = 256`（仅 CAS 裁剪 `>= 30 min` 旧 `IDLE` 租约）。新增 `tests/v1.22.16-sidecar-fts-lease-thrash.test.mjs`，隔离环境全量 156 个测试套件（1,313 项实跑 / 1,247 项静态统计）与 5 项必检项通过。
</details>

### v1.22.15

#### 本次更新了什么

- 修复多窗口并行读写跨会话记忆时的文件锁路径竞态，消除 Windows 短路径和符号链接路径下偶发的假锁超时。
- 收紧 PowerShell 管道保护与环境变量路径解析：上游限流不再误放行下游未分页读文件，未配置的临时目录或应用目录环境变量保持保守拦截。[#47](https://github.com/zou172866/Antigravity-agy-dart/issues/47)
- 补齐压缩后自动续温守卫的缓存失效漏洞：手动续温失败回滚或未触发派发后再压缩对话，不会继续基于旧上下文发起自动续温；临期提醒检查也不再冲掉已有短崖熔断状态。[#48](https://github.com/zou172866/Antigravity-agy-dart/pull/48)
- 修复额度认证失效后手动刷新遇到超时会重新复活后台轮询的问题，现在在恢复登录成功前保持仅手动刷新。[#43](https://github.com/zou172866/Antigravity-agy-dart/issues/43)
- 补齐 Gemini 4 / Helium 及其带括号、方括号后缀模型名在上下文窗口、额度池统计与思考用量归一中的识别。[#49](https://github.com/zou172866/Antigravity-agy-dart/issues/49)

#### 怎么更新

在 agy-dart Context 面板点击「检查更新」，再点「立即更新」，完成后重启 Antigravity；也可以重新运行安装命令升级。更新保留现有设置和历史记录。

#### English Summary

- Fixed a concurrent lock-file path normalization race in cross-window memory updates that caused spurious lock timeouts on Windows short paths and symlinked directories.
- Scoped PowerShell pipeline limiters strictly to downstream stages and tightened explicit environment-variable path expansion to stay fail-closed when unset ([#47](https://github.com/zou172866/Antigravity-agy-dart/issues/47)).
- Closed remaining post-compaction keepalive cache staleness and alert-overwrite gaps ([#48](https://github.com/zou172866/Antigravity-agy-dart/pull/48)), preserved the manual-only quota latch across transient refresh timeouts ([#43](https://github.com/zou172866/Antigravity-agy-dart/issues/43)), and aligned Gemini 4 / Helium bracketed model recognition ([#49](https://github.com/zou172866/Antigravity-agy-dart/issues/49)).

<details>
<summary>技术细节与验证 / Technical Details & Verification</summary>

在 `context/lib/memory-bank.js`、`hooks/pre-tool-use.mjs`、`context/lib/watchdog.js`、`sidecars/dashboard/quota-fetcher.mjs`、`context/lib/cache/{profiles,usage-normalizer}.js`、`scripts/quota-audit.mjs` 与 `.github/workflows/ci.yml` 落地 B1–B7 修复及 Node 24 原生 Actions `@v7` 升级，补齐回归测试后全量 155 个测试套件（1,242 个静态统计用例）与 5 项必检项通过。
</details>

### v1.22.14

#### 本次更新了什么

- 收紧 PowerShell 复合命令和循环代码块的输出限流判定：现在只把同一条语句下游管道的限流算作有效保护，避免无关语句或块内前序命令的丢弃输出把未分页读取误放行，同时锁定 `APPDATA` 环境变量缺失时的保守拦截。[#47](https://github.com/zou172866/Antigravity-agy-dart/issues/47)
- 精简中英文首页文档并将完整历史更新日志拆分为独立 `CHANGELOG.md`，同时补充 Codex 独立原生插件 `GTP-dart` 的安装与说明。

#### 怎么更新

在 agy-dart Context 面板点击「检查更新」，再点「立即更新」，完成后重启 Antigravity。更新保留现有设置和历史记录。

#### English Summary

- Scoped outer PowerShell summary-limiter detection strictly to downstream pipeline stages of the same statement and locked fail-closed regression coverage when `APPDATA` is unset.
- Streamlined English and Chinese READMEs, split full release history into `CHANGELOG.md`, and expanded Codex `GTP-dart` documentation.

<details>
<summary>技术细节与验证 / Technical Details & Verification</summary>

将 `hooks/pre-tool-use.mjs` 中的 `hasOuterSummaryLimiter` 移入单语句循环并仅检查顶层下游阶段 `stagesToInspect.slice(1)`；在 `tests/savings-accounting.test.mjs` 补齐 `APPDATA` 缺失冲突、跨语句/块内限流隔离及测试夹具环境变量隔离，全量 155 个测试套件与 5 项必检项通过。
</details>

### v1.22.13

#### 本次更新了什么

- 修复 Gemini Helium 上下文提前爆红的问题。宿主未提供窗口大小时，Helium 默认按 512K 计算，明确标注 1M 的模型按 1M 计算。宿主提供的上限仍优先。[#49](https://github.com/zou172866/Antigravity-agy-dart/issues/49)
- 使用 Neon + Helium 的用户可更新后复测 [#46](https://github.com/zou172866/Antigravity-agy-dart/issues/46)。本次仅修正模型窗口，Swarm 主会话和子任务的判断规则保持不变。

#### 怎么更新

在 agy-dart Context 面板点击「检查更新」，再点「立即更新」，完成后重启 Antigravity。更新保留现有设置和历史记录。

#### English Summary

- Gemini Helium now defaults to a 512K context window, avoiding premature warnings caused by the 200K fallback.
- Explicit 1M model labels are recognized. Host-provided limits still take priority.

<details>
<summary>技术细节与验证 / Technical Details & Verification</summary>

回归测试覆盖 Helium Medium、High、XHigh、明确的窗口上限和带有子任务标记的混合会话。真实 Swarm 场景仍待用户复测。
</details>

### v1.22.12

#### 本次更新了什么

- 缓存即将过期时，中英文提醒会给出一致的建议。要继续工作，请尽快发消息保热。准备暂停时，建议在缓存过期前执行 `/compact`，避免等到缓存失效后再处理整段上下文。[#45](https://github.com/zou172866/Antigravity-agy-dart/pull/45)
- 手动或自动压缩后，插件会跳过基于旧上下文的自动续温和重试，不消耗续温次数。即使续温次数已用完，也不会再为压缩前的缓存发送桌面或远程提醒。下一轮对话完成后，插件会根据新上下文重新判断是否续温。[#48](https://github.com/zou172866/Antigravity-agy-dart/pull/48)

#### 怎么更新

在 agy-dart Context 面板点击「检查更新」，再点「立即更新」。也可以重新运行安装命令，然后重启 Antigravity。更新保留现有设置和历史记录。

#### English Summary

- Expiry alerts now give consistent advice in English and Chinese. Reply soon to keep working, or run `/compact` before the cache expires if you plan to pause.
- After manual or automatic compaction, agy-dart skips stale keepalives and retries without using your allowance. Desktop and remote alerts for the old cache stop even if the allowance is exhausted. The next completed turn determines whether keepalive resumes.
- To update, select **Check for updates** in the agy-dart Context panel or rerun the installer, then restart Antigravity. Your settings and history are preserved.

<details>
<summary>技术细节与验证 / Technical Details & Verification</summary>

回归测试覆盖高缓存命中率与临期提示同时触发、续温次数耗尽、长缓存有效期下的远程提醒、发送失败后在重试前压缩，以及新一轮对话完成后恢复续温。

Regression tests cover overlapping cache warnings, exhausted keepalives, remote alerts with long cache lifetimes, compaction during a retry delay, and resuming keepalives after a new turn.

</details>

</details>

> 完整历史更新日志（`v1.1.0` – `v1.22.19`）已独立归档至 [**`CHANGELOG.md`**](CHANGELOG.md)，历史签名安装包见 [**GitHub Releases**](https://github.com/zou172866/Antigravity-agy-dart/releases)。

---

<details>
<summary><strong>开发者本地自检（改插件源码后用）</strong></summary>

```bash
npm test                                           # 跑全套测试
npm run verify:pkg                                 # 检查安装包文件完整性
npm run prefix:budget                              # 估算 Antigravity 首轮占用与全量工具占用
npm run brief:check                                # 检查 AI_REVIEW_BRIEF.md 里的行数和测试数是不是最新的
node scripts/cache-audit.mjs --workspace . --no-live
node bin/agy-dart.mjs audit skills --workspace .   # 检查本机已装 Skills 的开场上下文占用和文件拆分情况
npm run cache:simulate
```

改了源码文件或增删测试后，记得顺手同步下面三处，不然本地自检会报错：
- **打包清单**（`scripts/install.mjs`）：新增或删除文件后，同步改 `RUNTIME_FILES`（默认安装的文件）或 `DEVTOOLS_FILES`（加 `--with-devtools` 才装的文件），否则 `npm run verify:pkg` 会拦截。
- **测试总数**（`tests/v1.2-hardening.test.mjs`）：增删用例后，把里面写死的 `computeBriefMetrics(ROOT).testCases` 数量改成和 `npm test` 一致。
- **审阅简报**（`AI_REVIEW_BRIEF.md`）：改完核心代码或测试后，跑一遍 `node scripts/gen-review-brief.mjs --write` 自动更新行数和测试数，再用 `npm run brief:check` 确认通过。

</details>

---

## 黄金搭档：搭配 `agy-cmd` 一起使用

`agy-dart` 负责**省 Token、稳缓存与盯防后台偷烧额度**；同作者开源的姊妹插件 [**`agy-cmd`**](https://github.com/zou172866/Antigravity-agy-cmd) 负责**任务自动选轨、测试未过拦截停机、卡壳自动换视角排查与只读审批防偷跑**。两款插件同样零第三方依赖，装在一起互补护航。

---

## 赞助与支持

[加入交流群](#社群交流与定制合作) · [个人赞赏](#个人赞赏支持) · [商务合作](#社群交流与定制合作)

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
