# Changelog

All notable changes to **agy-dart** are documented here. Signed release archives and SHA-256 checksums are published on [GitHub Releases](https://github.com/zou172866/Antigravity-agy-dart/releases).

### v1.22.19

#### 本次更新了什么

- 将 1.x 自动与手动迁移落点从早期 Go v2.0.1 升级至 [Go v2.0.12](https://github.com/zou172866/Antigravity-agy-dart/releases/tag/v2.0.12)，避免老用户落地后遇到代理/Fake-IP 更新报错或因旧清单而停留在 v2.0.1。
- 从 v1.14.0 起，标准全局或单项目安装的 1.x 用户开启自动检查和自动安装后，Antigravity 内的面板会先收到 v1.22.19，启动后自动升级到 Go v2.0.12（内置 `agy-dart-shim` 与分平台 `go-updates/` 清单，后续可直接在面板内更新）。
- 已在 v1.22.18 的用户同样不再自动落到 v2.0.1，在面板确认显示 **Go v2.0.12** 后点一次「立即更新」即可直达 Go v2.0.12。只检查更新或关闭自动安装的用户保留原开关不变；自定义安装目录及其他宿主中的同步副本请手动安装 Go 版。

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

### v1.22.11

#### 本次更新了什么

- 针对 [#46](https://github.com/zou172866/Antigravity-agy-dart/issues/46)，当插件能区分主会话和 Swarm 子任务时，主会话按自己的上下文变化判断压缩，减少因子任务用量较小而误清读取缓存的情况。累计用量仍包含子任务。
- 针对 [#47](https://github.com/zou172866/Antigravity-agy-dart/issues/47)，单独用 PowerShell 的 `Get-Content` 或 `gc` 读取一个本地绝对路径时，如果确认文件不存在，插件会放行，由 PowerShell 报告原始错误。通配符、多个路径和复合命令仍按原规则检查。

#### 怎么更新

在 agy-dart Context 面板点击「检查更新」，再点「立即更新」。也可以重新运行安装命令，然后重启 Antigravity。更新保留现有设置和历史记录。

#### English Summary

- When the main session can be identified, Swarm worker usage no longer drives its compaction detection. Worker usage still counts toward totals.
- A standalone PowerShell `Get-Content` or `gc` call for one confirmed missing absolute local path can now return its native error.

<details>
<summary>技术细节与验证 / Technical Details & Verification</summary>

回归测试覆盖主会话与子任务交错、压缩判断、重复读取缓存和 PowerShell 路径检查。桌面版实测中，主会话和两个子任务各有独立记录，未触发真实压缩。混合记录使用模拟数据验证。

如果记录缺少主会话标识，或者同一份记录混有主会话和子任务的检查结果，面板仍可能无法准确区分任务状态。建议在对应任务的独立记录中核对检查结果。

</details>

### v1.22.10

#### 本次更新了什么

- 修复了 [#43](https://github.com/zou172866/Antigravity-agy-dart/issues/43) 中后台查额度可能反复弹出 Google 授权提示的问题。现在启动和发送消息时，只有确认 CLI 已登录才会自动查额度。
- 如果查额度时登录失效，面板会停止自动重试。重新登录后，点面板顶部的「Gemini 剩余额度」即可恢复。侧边栏和灵动岛继续显示五小时及每周额度。
- 使用 CLI 1.1.11 至 1.5.27 的用户可以点击面板手动刷新。若要自动刷新，请升级到 CLI 1.5.28 或更高版本。

#### 怎么更新

在 agy-dart Context 面板点击「检查更新」，再点「立即更新」。也可以重新运行安装命令，然后重启 Antigravity。更新保留现有设置和历史记录。

#### English Summary

- Background quota checks now require a successful CLI login check and never fall back to an interactive prompt.
- If a session expires during a quota check, sign in again and click the quota button in the dashboard.
- CLI versions 1.1.11 through 1.5.27 support manual refresh. Automatic refresh requires CLI 1.5.28 or later.

<details>
<summary>技术细节与验证 / Technical Details & Verification</summary>

CLI 1.5.22 起使用 `agy usage --json`。1.1.11 至 1.5.21 仅在用户点击时调用旧命令，未登录时仍可能要求授权。版本低于 1.1.11 或无法识别时跳过额度查询。

Windows 上使用已登录的 agy 1.6.1 验证了面板和灵动岛的额度数据。另用隔离环境覆盖未登录、重启、并发和查询失败，旧版 CLI 的行为通过模拟验证。

</details>

### v1.22.9

#### 本次更新了什么

- **节省统计按工具实际输出计算。** 读取少量内容、拦截请求和建立索引时，文件大小不再直接算作节省。切片、索引、编辑和回查的回复都会抵扣已记录的输出缩减量。
- **旧记录仍可查。** 缺少完整计量的历史记录单独列出，升级后累计节省值可能下降。Token 数按每 4 字节粗略折算，不能据此推算模型用量或费用。
- **命令启动失败后，恢复会话会显示本次失败。** 目录不存在或进程无法启动时，保留错误原因和退出码，避免沿用上一次的通过状态。

#### 怎么更新

在 agy-dart Context 面板点击「检查更新」，再点「立即更新」。也可以重新运行安装命令，然后重启 Antigravity。更新保留现有设置和历史记录。

#### English Summary

- Output savings now compare measured output with recorded replies, including slices, indexing, edits and follow-up retrievals.
- Older records remain readable. Totals may drop because unmeasured events no longer count as savings. Byte estimates cannot predict billing.
- A failed CLI startup now replaces the previous success when a session resumes.

<details>
<summary>技术细节与验证 / Technical Details & Verification</summary>

使用相同输入对照 v1.22.8 的 24 组场景。读取 700,000 字节文件中的三个小切片，三次回复合计 483 字节，计入节省 0 字节。50,000 字节的检查日志返回 322 字节，计入缩减 49,678 字节。跨版本回查的 10,048 字节正文逐段校验一致。

</details>

### v1.22.8

#### 本次更新了什么

- **编排器模式下，灵动岛和侧边栏持续显示主会话的上下文占用。** 子任务返回时，主会话的百分比不会再跟着子任务跳动，也不会因为子任务用了不同的模型窗口而误报警。
- 子任务的用量与费用仍计入总额。主会话真正压缩或切换模型时，显示会照常更新。

#### 怎么更新

在 agy-dart Context 面板点击「检查更新」，再点「立即更新」。也可以重新运行安装命令，然后重启 Antigravity。更新保留现有设置和用量记录。

#### English Summary

- The island and sidebar now track the main conversation’s context usage and window size while workers run.
- Worker usage and costs still count toward totals. The display follows actual compaction and model changes in the main conversation.

<details>
<summary>技术细节与验证 / Technical Details & Verification</summary>

使用合成会话回放侧边栏和灵动岛的数据接口。主会话占用 138K 时，8.4K 的子任务返回后仍显示 27%。另一个用例中，477K 的子任务不再让 6K 的主会话触发高占用警告。单独查看只有子任务用量的记录时，仍可看到该任务的用量。

</details>

### v1.22.7

- **压缩后保留最近的用户指令。** 如果先允许修改某个文件，后来又撤回授权，恢复时会保留后来的限制。现在也能识别分段记录的用户消息。
- **恢复文件正文时核对每次读取。** 支持以文件地址传入的切片。子任务通知穿插返回或调用标识重复时，只恢复能确认归属的内容，避免把一个文件的正文挂到另一个文件上。
- **面板保留未解决的失败。** 即使大日志的末尾只有通过记录，仍能看到之前的失败。重试时会核对目录、脚本名大小写和测试配置。

升级后，若旧会话缺少完整的检查记录，请在原目录按原配置重新运行整批检查。无法确认的失败会保留，已删除的日志无法补回。

**升级** 在 agy-dart Context 面板点击「检查更新」，再点「立即更新」。也可以重新运行安装命令，然后重启 Antigravity。

After compaction, agy-dart keeps the latest user restrictions and checks which file each read belongs to. The panel keeps unresolved failures visible even when it reads only the end of a large log. If an older session lacks the original check results, rerun the full batch in the original directories with the same test configuration.

### v1.22.6

- **并行检查乱序返回时，面板能区分通过和失败。** 例如同时检查两个文件，其中一个失败，另一个稍后通过，面板仍会保留失败项和对应的错误原因。
- **压缩后可以继续核对未解决的失败。** 在其他目录跑通同名命令或提交代码，都不会清掉原来的失败。旧记录如果已截断且无法核实，会保留待确认的失败项。

恢复旧会话时，请运行 `ctx_resume` 查看 `unresolvedFailures`。旧版曾误报通过的检查，请在原目录用完整命令重新运行。已被删除的日志内容无法补回。

**升级** 在 agy-dart Context 面板点击「检查更新」和「立即更新」，或重新运行安装命令后重启 Antigravity。

The panel keeps the failed check and its error when parallel results arrive out of order. Committing code or passing a check in another directory no longer clears that failure. After compaction, review unresolved failures and rerun any check that an older version incorrectly marked as passed. Update from the Context panel or rerun the installer and restart Antigravity.

### v1.22.5

After compaction, you can search and reopen previously delivered `read_slices` text with UTF-16LE, UTF-16BE or GB18030 encoding labels. Existing references still work in mixed batches, and matching entries in short and full logs appear only once. Run `ctx_resume` again for an older session. Recovery requires the original transcript and cannot restore missing text. Update from the agy-dart Context panel or rerun the installer and restart Antigravity.

- **压缩后能找回带编码标记的切片正文。** `read_slices` 返回的 UTF-16LE、UTF-16BE 和 GB18030 切片，现在可以通过 `ctx_search` 搜索并展开当时读到的内容。
- **保留旧引用。** 同一次读取包含普通切片和带编码标记的切片时，升级前保存的普通切片引用仍可展开。精简日志和完整日志中的同一条记录只显示一次。

恢复旧会话时，请重新运行 `ctx_resume`。恢复依赖原始会话记录，已删除或被截断的部分无法补回。

**升级** 在 agy-dart Context 面板点击「检查更新」和「立即更新」，或重新运行安装命令后重启 Antigravity。

### v1.22.4

When several checks fail, each keeps its own error excerpt and exit code. After a partial retry, recovery and handoff messages show the remaining errors. The dashboard keeps failures from different directories separate. Missing exit codes stay unknown. Existing records with mixed errors are left unchanged. Update from the agy-dart Context panel or rerun the installer and restart Antigravity.

- **每项检查单独保留错误原因和退出码。** 多项检查同时失败后，即使只重试并修好其中一项，压缩恢复和交接提示也会继续显示其余检查各自的错误。
- **面板按目录区分错误来源。** 在不同目录运行同一条命令时，面板不会借用其他目录的错误。没有报告退出码时保留未知状态。

旧版本已经混在一起的错误无法可靠拆分，本次更新不会重写历史记录。

**升级** 在 agy-dart Context 面板点击「检查更新」和「立即更新」，或重新运行安装命令后重启 Antigravity。

### v1.22.3

After compaction, agy-dart keeps the latest restrictions and confirmation requirements, ignores quoted examples, and respects cleared task lists. Partial retries and successful checks in other directories leave unrelated failures visible. A failed file read no longer prevents you from retrieving earlier successful reads in the same workspace. Update from the agy-dart Context panel or rerun the installer and restart Antigravity.

- **压缩后保留操作限制。** 恢复最近的有效指令和需要先确认的条件。引用的示例不会被当作新授权，清空的任务列表也不会重新出现。
- **保留尚未通过的检查。** 只重跑部分检查时，其余失败项仍可追踪。在另一个目录执行同名命令成功，也不会清除原目录的失败记录。
- **改进历史原文回查。** 后续读取文件失败时，仍可在原工作区找回先前成功读取的内容。

**升级** 在 agy-dart Context 面板点击「检查更新」和「立即更新」，或重新运行安装命令后重启 Antigravity。

### v1.22.2

Long commands without pipes need fewer parsing passes. Quoted paths, literal pipes, pipelines and follow-up checks keep their existing behavior. Log redaction now avoids repeated scans of incomplete PEM headers and masks adjacent private key blocks with overlapping delimiters. Update from the agy-dart Context panel or rerun the installer and restart Antigravity.

- **长命令的检查结果识别更快。** 没有管道符的命令不再反复逐字扫描。带引号的路径、引号内的管道符、真正的管道和后续测试命令仍按原有规则识别。
- **改进日志脱敏。** 日志中多次出现不完整的 PEM 开头标记时，减少重复扫描。相邻的私钥片段即使分隔线有重叠也会分别遮盖。

**升级** 在 agy-dart Context 面板点击「检查更新」和「立即更新」，或重新运行安装命令后重启 Antigravity。

<details>
<summary>技术细节 / Technical details</summary>

- 保留原有 10 KB 命令性能测试和时间上限，补充长参数、引号及多命令场景的回归测试。

</details>

### v1.22.1

On Windows, compaction now recognizes the same conversation through a short path or directory junction. Expired probes no longer reappear in the recovery message. Unresolved failures and the original verification records are preserved. Update from the agy-dart Context panel or rerun the installer and restart Antigravity.

- **修复 Windows 压缩后重复显示过期检查的问题。** 反重力通过短路径或目录联接访问同一份会话记录时，自动压缩、手动压缩和 `ctx_resume` 现在能一致识别已经过期的临时反例测试。真实失败仍然显示，原始检查记录完整保留。

**升级** 在 agy-dart Context 面板点击「检查更新」和「立即更新」，或重新运行安装命令后重启 Antigravity。

<details>
<summary>技术细节 / Technical details</summary>

- [#31](https://github.com/zou172866/Antigravity-agy-dart/issues/31) 仅接受已核验根目录下的同一份记录。其他会话、其他根目录中的同名文件都不能用来隐藏失败。

</details>

### v1.22.0

Compaction and handoff preserve file restrictions, scoped withdrawals and open tasks. History search finds terms split across chunks and keeps repeated parallel reads. Unrelated passing tests no longer clear unresolved failures. Run `agy-dart doctor` to see verified local dashboard URLs and hosted panel links. Update from the agy-dart Context panel or rerun the installer and restart Antigravity. Restart any dashboard that was already running.

- **压缩后更准确地恢复操作限制和待办。** 示例中的许可不会解除原有禁令。撤销多个文件的权限时会逐项生效。预览放不下完整指令时会提示继续查看，避免显示半截路径。
- **历史记录更容易找回。** 支持检索跨分块的关键词，保留并行读取的重复次数。无法确认文件归属时会标明来源未确认。
- **失败记录只在有足够证据时清除。** 无关测试通过、命令前缀相同或批次数量一致，都不能证明原来失败的目标已通过。压缩提示和手动恢复共用判定规则。
- **可以查看运行中的面板。** 运行 `agy-dart doctor`，在 `Sidecar live` 查看独立面板的本机网址，或使用反重力托管面板的入口。

**升级** 在 agy-dart Context 面板点击「检查更新」和「立即更新」，或重新运行安装命令后重启 Antigravity。升级前已启动的面板需要重启一次，才能登记运行地址。

<details>
<summary>技术细节 / Technical details</summary>

- [#31](https://github.com/zou172866/Antigravity-agy-dart/issues/31) 压缩恢复时保留原始检查证据。若短日志和完整日志冲突，继续显示未解决的失败。历史检索仅使用宿主已保存、当前仍允许访问的回执。
- [#40](https://github.com/zou172866/Antigravity-agy-dart/issues/40) `doctor --json` 保留安装状态字段 `sidecar`，另用 `sidecarRuntime` 报告通过本机验证的运行实例。

</details>

### v1.21.27

Background Gemini quota checks no longer pop up a Google OAuth login browser when the Antigravity CLI is signed out or after switching accounts. Hand-off briefs now reliably include the Git Snapshot even when a conversation starts without tool events, and the collapsed macOS Dynamic Island capsule now shows the actual context usage percentage. Update from the agy-dart Context panel or rerun the installer and restart Antigravity.

- **换号或未登录 CLI 时不再反复弹 Google OAuth 授权码页面。** 后台查 Gemini 剩余额度前会先检查本地登录状态并以非交互模式执行；登录失效时自动静默停查，不会再在启动或每次发消息时弹浏览器，重新登录命令行后自动恢复。
- **交接文档能更稳定带上 Git 快照。** 即使当前对话还没记录工具文件事件，生成交接简报时也能从会话记录和启动快照补回工作区路径与 Git 状态。
- **macOS 灵动岛收起态胶囊正确显示上下文百分比。** 收起为顶部小胶囊时，不再漏算上下文占用百分比，并修复了切换窗口或重置后倒计时未清零的问题。

**升级** 在 Antigravity 的 agy-dart Context 面板点击「检查更新」和「立即更新」，或重新运行安装命令后重启 Antigravity。

<details>
<summary>技术细节与验证 / Technical details and verification</summary>

- [#43](https://github.com/zou172866/Antigravity-agy-dart/issues/43) 后台额度探测强制传入 `CI=true` 并关闭子进程 `stdin`（`stdio: ["ignore", "pipe", "pipe"]`）；CLI `>= 1.5.28` 先执行只读 `agy login --status`（缓存 `--version`），未登录直接阻断 `/usage`；识别非 JSON OAuth 提示与超时残片并熔断自动重试，收紧 `app.js` 报错态联动刷新。
- [#42](https://github.com/zou172866/Antigravity-agy-dart/pull/42)（感谢 @zhouyusd）扩展工作区推断链以回退读取会话元数据与启动快照中的 Workspace 路径，并加固目录存在性校验与边界处理。
- [#44](https://github.com/zou172866/Antigravity-agy-dart/pull/44)（感谢 @zhouyusd）在 macOS 无边框灵动岛收起态按 `currentContextTokens / windowTokens` 补算上下文占比，并补齐缓存倒计时重置逻辑。

</details>

### v1.21.26

On Windows, builds now return the foreground command’s exit code even if a background process keeps an output pipe open. Previews, indexed output and handoff records flag potentially incomplete output. Reading large or overlapping ranges now avoids formatting lines that cannot fit in the response. Update from the agy-dart Context panel or rerun the installer and restart Antigravity.

- **Windows 构建结束后能及时看到结果。** 即使 Gradle 等工具的后台进程仍占着输出管道，前台命令退出后也能返回结果和原始退出码。若仍有输出可能晚到，命令预览、索引和交接记录都会注明。
- **大文件分段读取减少重复工作。** 读取很长的文本或多个重叠区间时，只为能显示的首尾内容生成行号，继续标明省略位置。

**升级** 在 Antigravity 的 agy-dart Context 面板点击「检查更新」和「立即更新」，或重新运行安装命令后重启 Antigravity。

<details>
<summary>技术细节与验证 / Technical details and verification</summary>

- [#34](https://github.com/zou172866/Antigravity-agy-dart/issues/34) 仅在 Windows 前台进程退出后才开始计时，最多再等 500 毫秒接收末尾输出。后台进程继续运行。
- [#35](https://github.com/zou172866/Antigravity-agy-dart/pull/35) 保留原有的文件读取方式、Unicode 边界和 8,800 字节响应上限，减少 `read_slices` 格式化开销。

</details>

### v1.21.25

DSH now has a dedicated runtime so upgrading or removing it leaves OpenCode files intact. The native plugin scopes lookups to the current session and restores corrections after compaction. Download the [v1.21.25 source](https://github.com/zou172866/Antigravity-agy-dart/archive/refs/tags/v1.21.25.zip), run the install and doctor commands for each DSH profile, then restart DSH. Keep `--mcp-only` for MCP-only installs, which skip native session recovery.

- **DSH 升级不再覆盖 OpenCode 的运行文件。** DeepSeek Harness 现在使用独立目录，卸载 DSH 时也会保留其他工具的共享目录。
- **同一项目里的会话可以分开检索。** 原生插件会自动关联当前会话，避免默认查询读到另一个会话的记录。
- **压缩后保留用户更正。** 例如用户先同意发版，后来要求暂停，恢复时会优先提示暂停。过长的指令可以分页读取，历史不完整时会明确提醒。

**升级 DSH** 下载并解压 [v1.21.25 源码](https://github.com/zou172866/Antigravity-agy-dart/archive/refs/tags/v1.21.25.zip)，在解压后的仓库根目录运行以下命令，然后重启 DSH。多个配置请逐个替换 `desktop` 并执行。仅安装 MCP 的用户请保留 `--mcp-only`，该模式不启用原生会话恢复。

```sh
node bin/agy-dart.mjs install --target dsh --profile desktop
node bin/agy-dart.mjs doctor --target dsh --profile desktop
```

**Antigravity 用户** 可在 agy-dart Context 面板点击「检查更新」→「立即更新」。DSH 需要单独执行上面的升级命令。

<details>
<summary>技术细节与验证 / Technical details and verification</summary>

- DSH 的原生插件和两个 MCP 服务使用 `~/.agy-dart/dsh-runtime`。迁移时会保留旧共享目录。
- 恢复时只从当前会话的用户消息中提取约束，排除压缩摘要、生成消息和继承的父会话历史。最多回看 8,192 个事件、256 KiB 用户文本。可通过 `ctx_resume` 获取分页提示，再用 `ctx_search` 继续读取。
- 使用 DSH NEXT 自带的会话、工具管线和 MCP 客户端组件做离线验证。12 个并发会话共 36 次会话内检索均只命中自己的记录，连续压缩及长指令分页测试通过。未调用在线模型。

</details>

### v1.21.24

Windows PowerShell directory switches using `Set-Location <dir>; <cmd>` now unwrap safely for automatic CLI filtering. You can also share custom filter rules across projects via a global user filters file, and Gradle / Gradle Wrapper builds and tests are now filtered out of the box while keeping errors and stack traces. Update from the agy-dart Context panel or rerun the installer.

- **Windows PowerShell 切目录命令直接生效**：使用单条 `Set-Location <目录>; <命令>` 切到子目录跑构建或测试时，现在可以自动识别并启用输出过滤（同时拒绝通配符、环境变量驱动器等不安全语法，避免语义漂移）。
- **跨项目共用全局自定义过滤规则**：新增用户级全局过滤配置（默认位于 `~/.agy-dart/filters.json`），不用在每个仓库重复维护同一份规则；项目级与全局规则自动合并，同 ID 规则由项目覆盖全局，诊断面板也会同步展示加载状态。
- **开箱支持 Gradle / Gradlew 输出降噪**：内置覆盖 `./gradlew`、`.\gradlew.bat` 与 `gradle` 命令，自动剔除大段 `UP-TO-DATE` / `FROM-CACHE` / 下载进度噪声；构建或单测失败时保留编译错误（含 Kotlin）、失败用例与核心堆栈，查询类任务（如 `dependencies` / `tasks`）保留头尾正文。

**升级** 在 Antigravity 的 agy-dart Context 面板点击「检查更新」→「立即更新」，或重新运行安装命令。

<details>
<summary>技术说明 / Technical notes</summary>

- Issue #32：安全解包单条前导 `Set-Location [-Path|-LiteralPath] <safe_path>;` 与零回溯尾部 `2>&1`，拦截位置历史 `+`/`-`、未引号逗号、通配符、`PSDrive` 与盘符相对路径。
- Issue #33：新增 `getGlobalFilterRulesPath`（支持 `AGY_DART_FILTERS_PATH`）、`loadGlobalFilterRules`、`inspectGlobalFilterRules` 与第 12 条内置规则 `gradle`（放行 `-i`/`-s`，跳过 `-v`/`-t`/`--continuous`/`--status`/`--stop`/`--scan`/`init`），并将 Gradle 结果接入验证检查点与 `run_checks`。

</details>

### v1.21.23

After compaction, agy-dart recognizes more requests to pause edits or releases and flags unclear withdrawals for confirmation. Long instructions can be read in parts. Summaries of batch checks prioritize conflicting rollout decisions, including a single denial among repeated approvals. Update from the agy-dart Context panel or rerun the installer.

- 压缩会话后，插件能识别“先别发版了，等我消息”“这个文件先别动”和“刚才说可以改那句不算了”等更正。撤回对象不清楚时，会提示再次确认，避免沿用旧授权。
- 超过 8 KiB 的单条指令现在可以分段找回。预览放不下时会提示继续读取，恢复不完整时也会说明。
- 压缩批量检查日志时，会优先保留相互冲突的上线判断。即使进度序号不断变化，也更容易看到中间出现的一次禁止上线。

**升级** 在 Antigravity 的 agy-dart Context 面板点击「检查更新」→「立即更新」，或重新运行安装命令。

<details>
<summary>技术说明 / Technical notes</summary>

- 自动预览最多显示 3 条约束。需要展开时，使用 `ctx_resume` 返回的会话和来源信息，通过 `ctx_search` 逐页读取。恢复明细最多 256 条、合计 256 KiB。
- `run_checks` 仍受输出长度限制。命令执行成功不代表已获上线许可，涉及修改或发布时请核对最新授权。

</details>

### v1.21.22

After compaction, agy-dart recognizes more conversational Chinese corrections to editing and release permissions. Batch checks keep short multi-line results, including rollout flags. Filtered test logs retain skip and to-do reasons. Update from the agy-dart Context panel or rerun the installer.

- 会话压缩后，能识别更多口语化更正，例如“先别发版了，等我点头”和“源码先别动了，只能改测试”。撤销指定文件或版本的许可时，会保留其他文件或版本的独立许可。
- 批量检查会保留预算内的多行短回执，方便核对服务名、上线开关和检查数量。超长输出会提示省略，并优先保留诊断和布尔值。
- 测试日志会保留跳过和待办的原因，便于区分哪些用例已通过、哪些仍需处理。

**升级** 在 Antigravity 的 agy-dart Context 面板点击「检查更新」→「立即更新」，或重新运行安装命令。

<details>
<summary>技术说明 / Technical notes</summary>

- 压缩后的提示和 `ctx_resume` 使用相同的授权判断规则。涉及修改和发布时，仍应核对用户的最新指令。
- `run_checks` 和 `apply_edits` 的验证输出受字符数和字节数限制。命令退出成功仅表示退出码为零，上线许可仍需核对业务字段。
- 测试过滤保留 TAP 的 `# SKIP` 和 `# TODO` 原因以及实际失败信息。超长日志仍可能部分省略。

</details>

### v1.21.21

Compaction now handles more permission withdrawals and preserves task qualifications. Log search recovers more split terms, including short Chinese phrases. Batch previews show omitted matches and command failures. Upgrade from the agy-dart Context panel or run the installer again.

- 压缩后更准确地保留“撤销授权”“改为只读”和“先不要发布”等更正。单条指令过长时，恢复结果会保留遗漏提示和其他待办。
- 从任务清单中排除代码块里的示例，并保留缩进续行里的操作限制。
- 改善跨段报错和中文短语的检索。指定来源时，其他项目的日志不再挤占补查名额。标签过长时优先显示正文。
- 批量命令的结果有省略时会标明命中总数和续查位置。筛选后无匹配也会提示命令失败。执行中的快照会分开相邻命令的输出。

**升级** 在 Antigravity 的 agy-dart Context 面板点击「检查更新」→「立即更新」，或重新运行安装命令。

<details>
<summary>技术说明 / Technical notes</summary>

- `ctx_resume` 在无法完整恢复用户约束时保留提示。执行涉及授权的操作前，仍应核对用户最新原话。
- `ctx_batch` 提示还有匹配时，沿用原查询和来源，把提示中的 `offset` 传给 `ctx_search`。原有工具参数和索引格式不变。
- 跨段补查只用于普通检索没有命中的单个关键词。检索有候选数和字节上限，仅在能校验原文的情况下跨段匹配。

</details>

### v1.21.20

After compaction, expand omitted instructions and see when a task list is incomplete. Search across log boundaries, page through heavily escaped text, and recover partial redacted output after an interruption. Some long records can still exceed storage limits.

**Upgrade** Use Check for updates in the agy-dart Context panel or run the installer again.

- 压缩后能继续展开未显示的禁改指令。待办列表有省略时，会提醒你查看完整清单。
- 超长单行输出超过归档上限时，尽量保留可安全显示的首尾片段。命令执行期间会暂存已脱敏的部分输出，方便服务意外退出后回查。
- 改善跨块错误名的检索，支持逐段读完含大量引号、反斜杠或换行的内容。空的密钥字段下方有明确报错时，减少误遮盖。

**升级** 在 Antigravity 右侧 agy-dart Context 面板点击「检查更新」→「立即更新」，或重新运行安装命令。

<details>
<summary>技术说明 / Technical notes</summary>

- `ctx_resume` 在需要展开指令时返回会话标识。调用 `ctx_search` 可同时传入 `sessionId`、`sourceId` 和 `ord`。恢复前会校验工作区及指令内容，指令变化后需要重新获取。
- 展开单块时若收到 `nextByteOffset`，沿用 `sourceId` 和 `ord`，将该值传给 `byteOffset` 继续读取。现有调用方式仍可使用。
- 执行中的快照仅保留部分经过脱敏的完整行。进程过早退出、没有完整行或磁盘不可用时，可能没有快照。超限输出也可能缺失中间内容。需要完整保留的命令请同时写入日志文件。

</details>

### v1.21.19

- **Faster & more reliable Windows command execution**: On Windows systems with PowerShell 7 installed (such as Windows Server 2025), default shell and batch commands now automatically prefer the trusted PowerShell 7 binary (falling back seamlessly to Windows PowerShell 5.1 when unavailable) and avoid opening unused stdin pipes, eliminating cold-start slowdowns and timeouts while staying immune to working-directory binary hijacking.
- **Cross-platform PowerShell backslash path handling**: Running PowerShell `Get-Content` / `gc` with backslash relative paths on Linux or macOS no longer triggers false denials on small files, while still blocking oversized dumps and sensitive files (such as `.env`) across both literal and normalized paths.
- **Full-matrix CI reliability**: Hardened cross-platform test stability across Linux, Windows, and macOS on both Node.js 22 and Node.js 24.

### v1.21.18

- **New 0-LLM Prompt & Harness Ablation Audit (`agy-dart audit harness` / `audit prompt`)**: Locally scans workspace and plugin rules, Skills, and hooks in milliseconds to surface outdated weak-model scaffolding—over-emphatic slogan density, ungrounded "double-check" rituals, forced specialist hand-offs / per-step reviewer loops, long micromanaged step recipes, monolithic bloat, and conflicting directives—while exempting hard security/schema/budget boundaries and reminding you of model-tier trade-offs.
- **Bidirectional cross-session retrospective (`agy-dart audit retro`)**: Alongside friction-driven rule suggestions, offline retro reports now highlight stale/over-scaffolded workspace rules ready for ablation pruning and surface recurring zero-correction multi-step workflows suited for distilling into concise Skills, staying strictly within the `<= 6 KB` UTF-8 summary budget and zero-external-link offline HTML rules.

### v1.21.17

- **Post-compact recovery now passes the exact conversation `sessionId` (`#30`)**: The post-compact anchor prompt now guides the AI to call `ctx_resume({ sessionId: "<id>" })` instead of bare `ctx_resume({})`, so shared multi-window hosts recover your current conversation's user instructions and checkpoint instead of falling back to another window's shared workspace bucket.
- **Immediate mid-turn compaction recovery without late stale replays (`#31`)**: When auto-compaction fires mid-turn during a long tool chain, the recovery anchor now injects once on the very next continuation step (staying silent afterwards so hot KV-cache is preserved), and any uninjected episode expires cleanly once a turn finishes so later unrelated chats never replay stale file lists or old errors.
- **Multi-window isolation and automatic decay for zombie check failures (`#31`)**: Post-compact anchors never fall back to shared `workspace:<hash>` buckets when a conversation ID is known; flag-corrected CLI retries (`--flag old` → `--flag new`), broad test suite passes after ad-hoc negative probes, clean `git commit` runs, and multi-turn aging now clear stale ghost failures so hot-cache compaction advice is never stuck indefinitely.
- **Clearer `cache-audit` skill & host built-in baseline accounting**: `npm run cache:audit` now discovers `~/.agents/skills/` (with symlink deduplication and `--workspace-only` isolation) and separates Antigravity's read-only built-in skills (`hostBaseline`) with zero score penalty.

### v1.21.16

- **Global Warm no longer flashes OFF or gets accidentally reset to 0**: Reloading the side panel now renders your real saved Global Warm setting right away instead of flashing `OFF / 0`, disables clicks until the first server status arrives, skips duplicate writes, and blurs focused number inputs on mouse-wheel scroll so scrolling down the panel never decrements `1` to `0`.
- **Fixed multi-tab and polling UI races**: Customizing keepalive on a fresh unbound tab or polling cache diagnostics during an edit can no longer overwrite the Global Warm display back to `0`.
- **Fixed minimal-config idle wake-up guard edge case**: Turning off all optional monitoring features while keeping the background idle wake-up guard enabled on an existing database no longer skips the guard.

### v1.21.15

- **Manually opened web dashboard and popout windows no longer disconnect after updating**: If you launch the dashboard or popout companion manually from the terminal, running an in-app update now leaves the server running instead of exiting with `ERR_CONNECTION_REFUSED`; Antigravity-managed sidecar panels still restart automatically.
- **Clearer message when a release lacks a verified package**: If an online update cannot find a SHA-256-verified archive, the panel now guides you straight to GitHub Releases instead of misreporting a local file replacement failure.

<details>
<summary>Technical details</summary>

- Restricted automatic post-update exit in `sidecars/dashboard/server.mjs` via `shouldAutoExitStandaloneOnUpdate` so only host-supervised standalone sidecar sessions exit automatically.
- Added dedicated EN/ZH UI messages (`versionErrNoVerifiedAsset`) and `noVerifiedAsset` mapping in `sidecars/dashboard/ui/i18n.js` and `sidecars/dashboard/ui/app.js`.

</details>

### v1.21.14

- **Comprehensive reliability, security, and Windows Dynamic Island hardening**:
  - **Accurate Windows PowerShell test/script results**: Fixed false `[PASS]` results and swallowed exit codes under Windows PowerShell 5.1, and stripped sensitive env secrets from fast helper subprocesses.
  - **Faster, more reliable search & caching**: Fixed long-lived cache lock stalls, restored disk outline cache hits, fixed zero-hit searches containing fullwidth CJK punctuation, and tightened local SQLite maintenance.
  - **Tighter post-compaction permission tracking & security guards**: Preserved complex file-level revocations and bans across `/compact`, closed symlink and shell-comment filter bypasses, and expanded secret redaction.
  - **Safer, fresher mirror updates**: Prevented stale CN mirrors from freezing upgrades, enforced Ed25519 + SHA-256 verification across all static manifests and manual live updates.
  - **Smoother Windows Native Dynamic Island**: Fixed multi-monitor mixed-DPI dragging, menu click re-entrancy, Direct2D recovery after GPU resets, and safer crash logging.

<details>
<summary>Technical details</summary>

- **Fast MCP & Execution**: Removed permanent `hookMode` `_hookBusyAborted` SQLite lock latching on long-lived `fast` stores, restored L2 SQLite outline cache hits after L1 eviction, fixed Windows PowerShell 5.1 `$LASTEXITCODE` propagation across `run_checks` / `apply_edits(verify)` / `ctx_execute`, sanitized child env secrets, fixed `apply_edits` Phase 1 `bestEffort` + atomic rollback + sandbox lock dir, enforced `checkSensitiveFastPath` on `glob`/`fuzzy`, and fixed explicit `rg` `glob` precedence.
- **SQLite, Redaction & ReDoS**: Restored hook lazy-load isolation by removing top-level `watchdog-lease.js` import from `settings-maintenance.js`, eliminated unnecessary FTS5 full-table `DELETE` scans on fresh inserts, batched `accessed_ts` writes, fixed CJK fullwidth punctuation tokenization, hardened `maybeAutoVacuum` / `pruneByTtl` / `memory-bank.js` lock ownership, redacted `context/server.js` errors, closed PEM/Bearer/password redaction gaps, and blocked unanchored optional+fixed ReDoS patterns.
- **Hooks, CLI Filter & Compaction Recovery**: Fixed `handoff.js` revocation drops (conditional clauses, non-`src/` dirs, named release withdrawals, multi-file bans, Windows case normalization), closed `cd #foo && ...` and trailing backslash / PowerShell quoting hazards, aligned `realpathSync` symlink checks across `pre-tool-use.mjs`, removed `pre-invocation.mjs` `guardOnly` tautology, bounded archive/history scans, and blocked binary payloads in `ctx_index(url)`.
- **Watchdog, Updater & WinExe Island**: Marked CN update mirrors `staleProne: true`, enforced Ed25519 on all static manifests and SHA-256 on live `/api/update`, tightened Claude 5m→1h TTL promotion, added 256 B incremental transcript fingerprinting, and hardened WinExe async WinHTTP lifecycle, lock-free SEH crash logging, modal menu guards, D2D recovery, and mixed-DPI dragging.

</details>

### v1.21.13

- **Keep native file reads across back-to-back compactions**: Even after multiple `/compact` runs, previously read files remain recoverable; partial batch reads still preserve successful entries.
- **Per-file permission revocation & safer upgrades**: Revoking edit permission on one file keeps grants on other files intact; interrupted upgrades over locked runtime files roll back automatically, and `doctor` detects mixed-version installs.

### v1.21.12

- **Fixed missing file-read history after compaction on Windows (Node.js 22.16)**: Resolved a Windows file-identity mismatch that caused `ctx_search` to treat unchanged transcripts as replaced and miss earlier reads or subagent reports.

### v1.21.11

- **Major post-compaction memory & grant recovery upgrade**:
  - Restores the latest explicit read/edit grants per file after `/compact`, including withdrawals, directory exceptions, and release approvals.
  - Recovers successive reads of the same file in order (including pre-edit contents) as well as delivered subagent reports.
  - Deduplicates concurrent recovery hints, keeps large script/batch outputs searchable with cross-chunk key redaction, and skips redundant dashboard DB lookups.

### v1.21.10

- **Fixed occasional crashes in the macOS Native Dynamic Island**: Eliminated an asynchronous crash when refreshing the macOS Dynamic Island UI and added an automated regression guard.

<details>
<summary>Technical details</summary>

- Replaced direct `webView.evaluateJavaScriptCompletionHandler(..., $())` calls in `sidecars/dashboard/popout-island-mac.js` with `ObjC.bindFunction("sel_registerName")` + non-variadic `objc_msgSend` passing C `NULL` (`$()`), avoiding JXA `@?` block forwarding crashes (`SIGABRT`), plus a static guard in `tests/macos-island.test.mjs`.

</details>

### v1.21.9

- **Fixed macOS Dynamic Island startup errors and missed window-switch hiding**: Fixed null-value passing to macOS native APIs so pages load cleanly and Antigravity-only auto-hide reacts reliably.

<details>
<summary>Technical details</summary>

- Replaced 14 JS `null` arguments passed to Objective-C APIs in `sidecars/dashboard/popout-island-mac.js` with true JXA ObjC `nil` (`$()`) so they are not bridged as `[NSNull null]`, plus static guards and `macos-latest` CI smoke checks.

</details>

### v1.21.8

- **Fixed macOS Dynamic Island getting stuck expanded**: Single-clicking the capsule now expands unlocked (matching Windows) and auto-collapses when the pointer moves away; added a **Collapse back to Dynamic Island** button, `Escape` shortcut, title-bar double-click lock toggle, and automatic collapse on window blur or app switch.

### v1.21.7

- **Persistent theme & 8 palettes across restarts and updates (zero white flash)**: Light/Dark/System mode and all 8 palettes are now stored in `~/.agy-dart/context.db` so reopening, purging cache, or updating the plugin never resets your look; legacy preferences migrate automatically.
- **Fewer false "stuck in a loop" warnings**: Distinguishes ordinary edit/tool errors from real build or test failures so normal work doesn't trigger phantom oscillation alerts.

### v1.21.6

- **Native macOS Dynamic Island upgrade**: Upgraded the macOS popout into a zero-dependency floating Dynamic Island (Apple Silicon & Intel, no Gatekeeper prompts) that collapses into a top-center capsule and expands smoothly on hover/click with all 16 synced themes, Borderlands comic HUDs, Antigravity-only auto-hide, native clipboard copy, live language/theme sync, and automatic mini-browser fallback on launch errors.

### v1.21.5

- **Cleaner Borderlands theme typography**: Fixed outer diagonal cross-hatching bleeding into card backgrounds across Kairos / Pandora / ECHO-3 so text, halftone dots, scanlines, and hero numbers stay crisp.
- **Polished opt-in full MCP tool descriptions**: Refined full parameter and error docs for external MCP clients while keeping Antigravity's default compact zero-bloat schemas unchanged.

### v1.21.4

- **Full Borderlands 3-generation comic HUD alignment across panel & Windows Dynamic Island**: Improved light-mode contrast and upgraded the 6 Borderlands themes with 45° chamfered frames, hazard stripes, diamond beacon lights, and segmented shield bars (leaving Macaron, Sakura, Unit-00, Candy, and Classic untouched).
- **Opt-in full MCP schema profile & single-process container mode**: Added full tool schemas for external registries (`AGY_DART_SCHEMA_PROFILE=full`) plus `--unified` and `--sandbox-tmp` CLI flags.

### v1.21.3

- **Fixed Windows Dynamic Island button clicks**: Fixed a Win32 mouse-capture release ordering bug (`WM_LBUTTONUP` / `WM_CAPTURECHANGED`) that prevented **Copy `/compact`**, **Copy Handoff Prompt**, and keepalive `−`/`+` buttons from firing on click, and hardened concurrent `WinHTTP` stream/request handle shutdown.
- **Fixed Antigravity 2.0 `/compact` detection & immediate context drop**: Unwrapped host `<USER_REQUEST>` tags around `/compact` and added Antigravity 2.0 `CHECKPOINT` (`# Resuming from a compaction`) support so the Sidecar and Dynamic Island drop the context gauge and reset cache warmth right after compaction instead of staying stuck at pre-compaction levels until the next reply.
- **Smarter Handoff constraints & real SQLite/FTS5 space reclaim**: Improved multi-backtick code masking and mixed bullet splitting in Handoff Prompt extraction without regex backtracking stalls, and ensured `ctx_purge` and dashboard maintenance cascade FTS5 deletions and report WAL/VACUUM disk reclaim accurately.
- **Tighter file/command guards & unified open-source font**: Expanded `~` / `$HOME` / `%USERPROFILE%` / temp env paths in sensitive-file guards before partial-read checks, hardened heredoc command inspection and workspace root boundaries, and unified remaining SVG, CSS, and diagnostics views strictly on `Source Han Sans CN`.

### v1.21.2

- **Fixed periodic blank console flashes on Windows quota checks (Fixes #17 via PR #18 by @midumedo)**: Background `agy` quota checks now disable the `agy` auto-updater so Windows Terminal no longer flashes an empty window every 15 minutes; accounts without quota eligibility are immediately marked unavailable and cleared of stale cache instead of retrying in an error loop every minute.
- **Trimmed startup rules & tightened packaging**: Slimmed down the always-on rules and skill instructions without losing guidance, and restricted root Markdown packaging so local dev docs never enter release archives.

### v1.21.1

- **Dynamic Island Handoff Prompt now matches the main panel**: Clicking **Copy Handoff Prompt** in the Dynamic Island shares the exact same 4-section template and saved greeting preference as the side panel, with cleaner Unicode truncation handling.
- **Reliable rapid clicks, no stale overwrites & complete tooltips**: Rapidly clicking keepalive `−`/`+` or copy buttons no longer swallows clicks or lets slower earlier requests overwrite newer ones; the island stays open while copying, surfaces clipboard errors clearly, and shows bilingual tooltips on all action buttons and subtitles.
- **Crisper `Source Han Sans CN` vertical centering**: Adjusted high-DPI optical centering in the native Dynamic Island to eliminate downward text sag and bottom clipping, and aligned top chip and badge heights.

### v1.21.0

- **Native C++20 Dynamic Island for Windows x64 (~495 KB)**: Replaced the heavy PowerShell + WPF shell with a zero-dependency native executable (`agy-dart-island-win-x64.exe`). On a 200% 4K display, cold startup dropped from ~1.5–3 s to **29 ms**, private memory dropped from ~226 MB to **~5 MB (-97.8%)**, idle CPU is **0%**, and the busy breathing halo uses ~**0.1%** of a single core.
- **Full 1:1 parity across all 16 themes**: Preserves all 8 palettes × Light/Dark (including Borderlands comic ink outlines and Candy Window), damped spring animations, real-time streaming updates, non-activating hover/focus behavior, and the open-source `Source Han Sans CN` font.
- **Signed on-demand download with seamless fallback**: Shipped as a separate GitHub Release asset downloaded on first launch with SHA-256 + Ed25519 verification (supporting CN mirrors and `--install-island`); automatically falls back to the PowerShell/WPF script on ARM64, offline environments, verification failure, or early crash.

<details>
<summary>Show earlier releases (v1.1.0 – v1.20.10)</summary>

### v1.20.10

- **New 8th palette — Candy Window (`candy`)**: Added a retro neo-brutalist palette in both Light and Mocha modes (leaving default `macaron` and all 7 existing palettes unchanged), featuring subtle dot-grid backgrounds, crisp ink borders, color-blocked section headers, and WCAG AA contrast across the dashboard, mini companion, Win11 titlebars, and Windows Dynamic Island (16 synced themes total).

### v1.20.9

- **Lower CPU, disk wear, and token usage across the board**:
  - **Lighter WPF island**: Throttled the busy halo refresh rate, paused timers while collapsed/hidden, and skipped redundant UI repaints on unchanged snapshots.
  - **Less disk churn & incremental log parsing**: Switched transcript analysis to incremental tail reads, coalesced repeated status polls, and compacted the safety audit ledger to cut per-write size by **93%**.
  - **Automatic storage cleanup**: Disabled background network/cache bloat in popout browser profiles with stale-profile pruning, added safe SQLite/FTS5 space compaction, and sped up benign file-read hook checks.
  - **Slimmer startup & tool replies**: Split heavy imports out of resident MCP startup and trimmed repetitive hints in large-file, search, and post-compact outputs to restore startup token headroom.

### v1.20.8

- **Borderlands comic-ink theme overhaul (Kairos / Pandora / ECHO-3)**: Upgraded dark-mode ink readability, blueprint grids, Ben-Day halftone shading, cel-shaded controls, and subtle game-feel HUD motion (trailing usage ghost bar, low-health pulse, and token delta popups—automatically disabled under system Reduced Motion), synced to the Windows Dynamic Island.

### v1.20.7

- **Fixed three high-CPU bottlenecks in the Sidecar**: Switched local SQLite lease lookups to indexed range scans (~90 ms → ~4 ms), capped redundant file-stat checks on directories with tens of thousands of logs (~1.2 s → ~30 ms), and slowed background polling on long-idle chats to cut steady-state RPCs by ~89% while restoring instant polling on wakeup.
- **Fixed clipped bottom buttons in the Windows Dynamic Island**: Recalculates card height before expanding or switching themes/subtitles, and flattens multiline chat titles onto a single line.

### v1.20.6

- **Simpler one-click Check Update**: The topbar **Check Update** button stays visible and always performs a live check instead of silently showing a stale cached banner on open; if a newer release lands mid-update, the dashboard refreshes in place for one-click confirmation and auto-rechecks when switching update sources.

### v1.20.5

- **Fixed Dynamic Island snapping back to old chats, plus optional startup auto-launch & chat titles (#16)**: Even without opening the side panel first, the floating companion now reliably follows your latest active conversation by real user-turn time instead of snapping back to older tabs or background subagents; displays the followed chat title and adds an opt-in **Auto-Open on Antigravity Startup** toggle (default off; stays dismissed if closed manually in the current session).
- **Fixed Windows PowerShell false positives in `PreToolUse` (#15)**: Properly parses `[PSCustomObject]@{ ... }`, `Select-Object` expressions, and standard PowerShell paging flags so they are no longer mistaken for un-paged file dumps.

### v1.20.4

- **Self-update recovery fix**: When an update target is superseded by a newer release, stale target state is cleared immediately so **Check Update** and **Retry** fetch the latest version instead of looping on the old one.

### v1.20.3

- **Stability, concurrency & codebase cleanup**:
  - **Safer SQLite concurrency**: Verified file size/mtime on large-file read bypasses, added nested transaction & lock-retry protection across local writes, and fixed double-counting on single-turn `/compact`.
  - **Watchdog & runtime fixes**: Handled sleep/NTP clock drift, deferred database compaction during active tasks, fixed macOS island always-on-top reporting, surfaced disconnect/compaction errors, and cleaned up UI async races.
  - **Shared logic & accurate accounting**: Consolidated ~2,775 duplicated lines into a shared check-identity module, fixed reasoning-token pricing and subagent detection edge cases, and expanded packaging and prefix-budget checks.

### v1.20.2

- **Security hardening**:
  - **Tamper-proof mirror updates**: Added Ed25519 signature verification for `latest.json` so third-party mirrors/CDNs are rejected unless cryptographically signed, paired with strict redirect and response-size caps.
  - **Windows CWD hijack defense**: Removed `cmd.exe` shell fallbacks and pinned system utilities to absolute `%SystemRoot%` paths so malicious files in untrusted repos cannot be launched accidentally.
  - **ReDoS fix**: Closed an edge-case bypass in the regex safety validator.

### v1.20.1

- **Post-compact anchor & repo hygiene fix**: Ensured post-compact reminders still carry recent failure excerpts when summaries are empty, synced the diagnostics page version, and removed archived local docs from Git tracking.

### v1.20.0

- **End-to-end `/compact` lifecycle upgrade**: Added one-click `/compact <focus>` command copying across the panel, companion, and islands; preserved user constraints and unfinished `task.md` items across compaction via one-shot recovery hints; and added guidance to start a fresh window after repeated compactions.

### v1.19.1

- **Fixed missed safety-log updates on Windows**: Reads live file size directly from the open file descriptor instead of relying on stale NTFS directory-entry caches.
- **Antigravity 2.36.0 custom data directory support**: Honors `ANTIGRAVITY_GEMINI_DIR` and `ANTIGRAVITY_EXECUTABLE_DATA_DIR` when locating transcripts, summaries, and safety logs.
- **Broader `agy` CLI discovery for quota checks**: Searches additional standard install locations while keeping Windows execution strictly shell-free.

### v1.19.0

- **Windows Dynamic Island "Only Show in Antigravity" mode (on by default)**: Automatically hides the island when switching to other apps or minimizing Antigravity and restores it instantly without stealing focus when returning (stays open while dragging or using the right-click menu); toggle global always-on-top anytime from the topbar icon or context menu.
- **Live Gemini 5h & Weekly quota display**: Uses read-only, zero-token `agy -p "/usage"` checks to show remaining 5-hour and weekly quota bars with reset countdowns in the side panel, mini companion, and Windows Dynamic Island (toggleable per island).
- **New Unit-00 palette & cleaner topbar**: Added the 4th palette (Light & Mocha Dark) synced across all views, removed redundant topbar buttons, and grouped themes into a single Appearance menu.

### v1.18.6

- **Major Windows Dynamic Island responsiveness & smoothness overhaul**:
  - **Instant real-time push**: Replaced repeated polling with a single SSE stream so theme, language, keepalive, and focus changes appear immediately with zero idle timer cost.
  - **Fluid, jitter-free native rendering**: Moved rendering and spring physics into compiled inline C# synced to display VSync, eliminating heavy CPU drop shadows, 1px jitter, and focus stealing—with hover peek, breathing halo, top-edge snap, multi-monitor support, and 0% idle CPU.

### v1.18.5

- **Decluttered side-panel topbar**: Hid the rarely used section-jump strip to free up a full header row in narrow side panes, and right-aligned wrapped status/keepalive controls cleanly above the utility bar.

### v1.18.4

- **Fixed the Windows Dynamic Island occasionally getting stuck expanded**: Added pointer-boundary fallback checks covering drag release, window blur, repeated Popout clicks, and unpinning, and resized the expanded card immediately when switching languages.

### v1.18.3

- **Fixed stale update checks & CN mirror downloads**: Prioritized short-cache CN mirrors ahead of 12-hour-cached `jsDelivr` so new releases show up right away, and wired the selected **CN Mirror / Official** source cleanly into SHA-256-verified `.tgz` downloads.
- **Clarified memory & retro CLI paths**: Documented the exact command for running memory cleanup and cross-session retro audits from any target workspace.

### v1.18.2

- **Two-way Chinese/English sync between side panel and Dynamic Island**: Opening the companion inherits the panel's active language instead of falling back to English, and switching language in either the panel or the island's right-click menu syncs live to both.

### v1.18.1

- **Preserve cache timers after idle-guard blocks**: Repeated Stop callbacks after an idle wake-up block no longer overwrite the original cache and idle timestamps.

### v1.18.0

- **Background idle wake-up guard (blocks by default)**: Stops isolated host background-idle notifications from waking the model and triggering wasteful cold-read turns when no new user input arrived (real user messages, task completions, and unfamiliar notices pass through). Configurable as `block` / `observe` / `off` via `idleWakeupGuard`, with blocked counts and estimated savings shown in the panel, `ctx_stats`, and `ctx_doctor`.
- **Auto-mark long-running commands as daemons**: Native `run_command` calls with a notification timeout of 30+ minutes automatically receive `IsDaemon: true`.
- **Fixed silent startup exit for the Windows WPF island**: Resolved a Windows spawn-flag conflict that caused `powershell.exe` to exit immediately before showing the window.

### v1.17.0

- **Frameless Dynamic Island companion window**: Removed browser and OS titlebars completely. Windows launches a native floating capsule that smoothly expands on hover/click with a horizontal glass thermometer gauge and one-click keepalive/handoff actions; macOS launches a native borderless panel; Linux and explicit browser modes fall back smoothly to mini browser windows.
- **3-way orthogonal themes**: Added **Sakura Snow** (Light & Dark) alongside **Macaron** (default) and **Classic** (6 synced combinations total).

### v1.16.1

- **Fewer parameter rejections on `agy-dart_fast` tools (#12)**: Removed hard upper-bound schema rejections on output length limits and soft-clamped safely inside the 8.8 KB cap at runtime.
- **Documented `toolSummary` & `lazy` workaround (#11)**: Added clear guidance for Antigravity's host-required `toolSummary` field and switching to `tool-loading lazy` if `/required` duplicate schema errors appear.
- **Defer to workspace & user rules (#13)**: Clarified rule precedence and scoped `agy-dart_fast` preference to in-workspace read-only searches and short checks without getting in the way of independent builds or reviews.
- **Fixed DeepSeek Harness (DSH) false conflict errors (#14)**: Switched DSH patch detection to YAML semantic comparison so harmless host reformatting no longer blocks reinstall, `doctor`, or `uninstall`.

### v1.16.0

- **Token-based expiry for file-read deduplication**: Automatically allows re-reading a file once 50k+ new context tokens have accumulated since the last read (configurable via `readDedupMaxDeltaTokens`, `0` to disable), so the AI isn't blocked after long stretches of chat.
- **Automatic one-shot re-read after failed edits**: When `edit_file` / `apply_edits` fails due to mismatched text, the plugin automatically unlocks one immediate re-read for that file instead of triggering another deduplication block.

### v1.15.2

- **Fixed overlapping labels & clipped buttons in the mini companion (`?popout=1`)**: Added compact companion status labels (with full tooltips on hover) so expired/tight cache notices no longer collide with **Cache TTL**, aligned tabular numerals, and tuned default height (`200px`) to keep bottom handoff buttons visible without scrollbars on high-DPI displays.

### v1.15.1

- Multi-project workspace snapshots compact subproject script lists around core verification commands and share unused layout budget so sibling repositories are not cut off after the first package.
- Removed the redundant unconditional `/plan` prompt from `rules/AGENTS.md` so edit-approval rules defer cleanly to workspace instructions.

### v1.15.0

- Index directories with a file glob and file-count limit. Search for two-character Chinese terms, read snippets centered on the match, and expand adjacent chunks.
- Git color-word diffs retain the original changes. Repeated code searches revalidate external edits to nested files and rerun when the scope cannot be verified.

### v1.14.1
- Short build logs retain the first warning, including a decoder fallback or a timeout printed on a progress line. Long previews keep diagnostic context, and partial captures mark the missing span.
- Batched reads and searches share their output budget. A failed check keeps its command and cause in the preview and checkpoint, even when nine other checks succeed.
- Context previews retain early and late output. Search pagination follows the hits actually sent. Handoff briefs prioritize failed checks, and bounded transcript reads keep the first complete record at the window boundary.
- On Windows, a directory’s long name and its 8.3 short name now resolve to the same location for edit protection and project memory maintenance.

### v1.14.0
- **Accurate KV-Cache hit rates on large (>2 MiB) transcripts & unreported-telemetry alignment**: Eliminates hit-rate distortion caused by tail-only sampling on transcripts over 2 MiB using a 3-tier full-session reader (same-directory compact `transcript.jsonl` ≤4 MiB with continuity anchoring and in-place tail stitching → 64 KiB UTF-8-safe streaming `readTranscriptFullLight` ≤32 MiB preserving true payload byte/token attribution → 512 KiB tail fallback), while retaining full-fidelity `checkStatus` excerpts via non-destructive tail overlay. Excludes turns with omitted cache-read telemetry (`cacheReadReported === false`) from hit-rate denominators, cost savings, and bust/waste counts—surfacing them separately across analyzer metrics, ASCII/Markdown reports, and EN/ZH dashboard tooltips/chips—and deduplicates repeated explicit `step_index` entries in place with subagent isolation and zeroed-duplicate safety.
- **Multi-source static manifest (`latest.json`) & CN mirror update fallback**: Adds static-manifest update checks (`jsDelivr` / CN mirrors / GitHub raw before GitHub API) and SHA-256-verified multi-mirror tarball download fallback, paired with a compact `Auto` / `Official` / `CN Mirror` source switcher in the dashboard top bar.
- **Non-C: Windows browser detection for the Mini Companion Window**: Automatically queries Windows Registry `App Paths` to detect Edge / Chrome / Brave / Chromium / Firefox installed on custom drives (D:/E:/etc.), and supports portable/custom executables via `popoutBrowserPath` (`~/.agy-dart/config.json`) or `AGY_DART_POPOUT_BROWSER_PATH`.

### v1.13.2
- **Configurable Handoff Prompt greeting (Issue #10)**: Added a greeting selector inside the Handoff Brief drawer—keeping `Sweetie` / `宝宝` as the default while adding neutral encouraging presets (`Partner` / `伙伴`, `Wingman` / `战友`), `None` for team-friendly sharing, and `Custom...` (up to 24 characters, sanitized and empty-safe). Both the prompt opening and generated brief's first-sentence constraint follow the selection, persisted in SQLite and synced automatically to the Mini Companion Window.
- **Firefox support for the Mini Companion Window**: Automatically falls back to Firefox when Chromium browsers aren't installed—or select it explicitly via `popoutBrowser: "firefox"`, `AGY_DART_POPOUT_BROWSER=firefox`, or `agy-dart popout --firefox`—using an isolated anti-throttling profile (`user.js` + toolbar-hiding `userChrome.css`).
- **Deep security & workspace-boundary hardening**: Hardened `apply_edits` workspace/symlink escape guards, cross-process write coordination, CAS conflict detection, non-UTF-8 protection, and safe rollback; tightened `batch_search(git)` option guards, hook bootstrap CWD/symlink safety, `cache-audit` untrusted-workspace MCP skipping, pinned ripgrep 14.1.1 SHA-256 verification, self-update archive path checks, and URL/proxy credential redaction.
- **Cache, Context, Watchdog & Memory Bank reliability**: Unified model pricing and TTL calibration, eliminated ReDoS risks, fixed Battle Mode main chats being mislabeled as subagents, enforced `ctx_resume` 8.8 KB wire budgets and sub-session recovery, pushed `sinceTs` into SQL search queries, hardened remote alert deduplication/retries, reduced idle watchdog polling to 0 `statSync`, and added safe `memory apply --dry-run` / `memory prune` path guards.

### v1.13.1
- **Mini companion window stays live while working in other apps**: Eliminates freezes when switching away from Antigravity (e.g. writing docs or browsing while the pinned mini window stays on top) by launching the popout in an isolated anti-throttling / anti-occlusion browser profile, driving live polls and TTL countdowns with a same-origin Web Worker heartbeat, removing hidden-document poll skips in popout mode, adding a 6.5s hung-fetch timeout with automatic wakeup self-healing, and flagging stale refreshes on the refresh button.
- **No more duplicate mini windows on restart**: Automatically closes stale companion windows from earlier ports, deduplicates extra windows during window placement, suppresses Chromium's crash-restore bubble on isolated profiles, and extends cold-launch pinning timeouts on Windows.

### v1.13.0
- **One-click auto-following mini companion window**: Pop out a compact always-on-top mini window (`↗ Mini Window` in the top bar or `agy-dart popout`) that automatically follows whichever Antigravity chat you switch to or message across windows—showing live context usage, prompt-cache TTL countdown, quick keepalive controls, and 1-click **Copy Handoff Prompt** / **Copy Live Brief** buttons without keeping the full sidebar open.
- **No more false `0 tok` context drops**: Filters out background `agy` CLI headless sessions and delayed subagent classifications from auto-follow, adds a transient read grace window against Windows mid-write file locks, and eliminates `0%` flashes during chat switches.
- **Memory Bank pruning, smarter log folding & harness hardening**: Added deterministic `agy-dart memory prune` with repeated-pitfall folding, improved repetitive CLI log/stack-trace folding within the 8.8 KB cap, reserved-output watermark accounting for 1M-window models, tighter DeepSeek Harness compaction cache invalidation, and event-loop latency telemetry in `/api/doctor`.

### v1.12.1
- **Near-instant panel updates when switching windows**: Removed the blocking metadata lookup on panel reload and tightened window/workspace switch detection, eliminating the typical 2–3s delay when switching chats, changing projects, or refocusing the app.
- **Faster incremental rendering & smoother multi-window switching**: Dashboard cards now update as soon as each response arrives while stale in-flight requests from the previous window are canceled immediately, backed by an upgraded LRU cache to avoid redundant re-parsing and duplicate wakeup bursts.

### v1.12.0
- **Memory Bank health audit & safe cleanup (`agy-dart memory audit`)**: Quickly spot bloated topics, dead file paths, outdated notes, and near-duplicate entries, then write cleaned-up memory back safely with locking and automatic secret redaction—at zero Turn-0 token cost.
- **Cross-session retro audit (`agy-dart audit retro`)**: Locally scans your recent sessions in seconds to surface repeatedly broken files, recurring errors, user corrections, and cache habits, with ready-to-use rule suggestions and optional offline HTML reports.

### v1.11.0
- **Cross-window Markdown Memory Bank (off by default)**: Automatically distills key decisions, bug root causes, and session progress into plain redacted Markdown on stop/handoff—searchable on demand in new windows with zero LLM calls and zero startup token overhead.
- **One-way remote Watchdog alerts (off by default)**: Push stall, safety-burn, high-context, or keepalive alerts to Webhook, Telegram, Feishu, DingTalk, Bark, or ntfy. Sends metadata only (never code or chat text) and can be configured and tested right in the Sidecar panel.
- **Preserve mid-chat rules across handoffs**: Hard constraints you mention mid-conversation are carried over verbatim into Handoff Briefs so `/compact` or fresh windows don't drop them.
- **Auto-trim medium non-code file reads (off by default)**: Optionally rewrites unbounded reads on medium docs/configs into a safe opening window in place, saving an extra block-and-retry round-trip.
- **Safety Monitor tips & search shortcut**: Added practical tips for avoiding heavy background safety reviews and a quick `contextLines` hint to save search-then-read round-trips.

### v1.10.7
- **Full `.antigravityignore` support**: Startup snapshots, hotspot scans, and batch search now all respect `.antigravityignore` so archived or ignored folders stay out of context.
- **Fixed Windows quote handling in `run_checks`**: Commands with tricky quotes or newlines launch directly instead of going through `cmd.exe`, preventing broken quoting.
- **Fewer PowerShell false blocks**: Common summary pipes (`Measure-Object`, `Group-Object`) and loop variables are no longer misflagged as unbounded log dumps.

### v1.10.6
- **Leaner default install**: Moved offline quota auditing back to `--with-devtools` to keep default installs slim while keeping all thinking-cost diagnostics and alerts intact.

### v1.10.5
- **Thinking-token cost breakdown (`agy-dart audit quota`)**: Separates thinking tokens/cost and adds a per-model average cost table so you can spot whether leaving high-reasoning modes on is draining quota.
- **High-reasoning burn reminder**: Shows a one-time UI-only heads-up when a session spends heavily on thinking tokens, without touching prompt context.

### v1.10.4
- **Fixed stuck red test banners**: Re-running checks with different runtimes or running read-only commands like `git status` no longer leaves old failures stuck in red—only real test/build failures stay flagged.
- **Side panel follows workspace switches cleanly**: Switching projects or opening a new chat now unbinds the previous session and follows the active workspace automatically.

### v1.10.3
- **Offline quota audit CLI (`agy-dart audit quota`)**: Breaks down where your quota went across Gemini and Claude/GPT pools, flags any custom-agent 4× multiplier usage, and separates background safety reviews.
- **Auto-exit when Antigravity closes**: The background Sidecar process now exits cleanly after the host closes instead of lingering in memory (waiting briefly if an update or warm-up is in flight).

### v1.10.2
- **Short-gap cache-drop guard**: Detects when the server repeatedly drops cache after very short gaps, shows a clear hint in the panel, and pauses automatic warm-ups so they don't waste tokens (manual **Warm 1×** still works).

### v1.10.1
- **Removed bundled custom agents to avoid 4× quota charges**: Removed the built-in custom subagents so newer Antigravity versions never trigger 4× custom-agent billing; use the main chat or built-in `self` / `research` instead.
- **4× custom-agent check in `cache-audit`**: Automatically scans workspace and global folders for active custom agents that could trigger 4× quota burn.

### v1.10.0
- **Snappier hooks & one-click database compaction**: Sped up hook and history lookups, and added a lossless **Compact DB** button (plus automatic idle cleanup) to reclaim SQLite space without deleting any records.
- **Smoother panel UX**: Fixed resize jank and cramped narrow toolbars, added config/env override badges on core toggles, and modularized the backend and UI code.
- **Single-project cache audits**: Added `--workspace-only` to `cache-audit` so you can inspect one project without noise from unrelated global plugins.

### v1.9.4
- **Full security & reliability hardening**: Resolved all 23 findings from a full audit—safer Codex/DSH install & uninstall, SHA-256-verified self-updates with automatic rollback, preserved tail error messages on huge logs, and much lighter idle config checks.
- **Dashboard & card fixes**: Cleared stale read cache on cancelled reads, prevented out-of-order search results from overwriting newer ones, and improved dark-mode placeholder contrast.

### v1.9.3
- **Catppuccin Mocha dark theme (thanks `@Ansg2022` in #8)**: Added a full dark theme to the Sidecar panel with system-preference sync, left-click Light/Dark toggle, right-click reset, and zero white flash on load.
- **Quick-jump topbar**: Added a sticky section jump bar at the top of the panel that wraps cleanly in narrow sidebars.

### v1.9.2
- **Safer inline diagnostic cards**: Fixed the stats card refresh button so it stays read-only and never wipes counters, and wired Safety Monitor cards to show real causes and next steps.
- **Stability fixes for huge histories & multi-file edits**: Added strict timeouts on local history lookups, preserved failure checkpoints on large multi-file edits, and cleaned up retired files during cross-host upgrades.

### v1.9.1
- **Lower startup token usage & smaller install**: Tightened built-in rules and troubleshooting docs (~36% fewer tokens when loaded on demand) and stopped copying GitHub-only README/preview images into the local plugin folder.

### v1.9.0
- **Gemini 4 cache & pricing alignment**: Updated cache hit math, 95% discount rules, and per-tier pricing for Gemini 4 so cost estimates and warm-up advice stay accurate.
- **Interactive in-chat diagnostic cards**: On newer Antigravity desktop builds, `ctx_stats` and `ctx_doctor` render a live refreshable card right in chat while sending only a tiny summary to the model, plus a one-click side-panel link.
- **Stays fast with huge chat histories**: Watchdog and the side panel now query Antigravity's local API directly so performance stays snappy across hundreds of chats, alongside smoother ranged reads and cleaner `/swarm` isolation.

### v1.8.2
- **Single-file reads now skip background cloud checks completely (+ leaner startup prompt)**: When reading a single large file, the plugin hands over a free outline and sends the AI straight to Antigravity's built-in ranged file reader (zero background cloud reviews) instead of detouring through a plugin tool; multi-file reads, searches, edits, and checks still batch together, and the built-in rules were trimmed further to save tokens on Turn 1.
- **Optional desktop alert for active quota burn & 2-step new-chat handoff**: Added an opt-in **Burn Alert: OFF/ON** toggle on the dashboard card (off by default, 15-minute cooldown) that pops up as soon as active background burn or 429 spikes start; added a plain-language quota-saver tip next to the Context bar for long chats; clicking **Pack Progress & New Chat** now copies your handoff brief automatically and shows a quick 2-step paste guide.
- **Fixed occasional missing character counts in burn stats**: Heavy background reviews that straddle two dashboard refresh ticks now keep their full character count and trigger reason instead of occasionally recording `0`.

### v1.8.1
- **Plain-language Safety Monitor card**: Rewrote the background quota-burn card into clear, everyday wording — put a **"What to do now"** box at the top, formatted waits like `14m 15s`, made trigger labels readable, and renamed actions to **Pack Progress & New Chat** and **Copy Evidence (Redacted)**.
- **Fixed narrow-sidebar layout & calmer status badges**: Fixed 3-line title wrapping, clipped badges, and repeated summary lines in narrow panels; softened past-5h bursts that have been quiet for the last 5 minutes from red to amber (`Past 5h · Calm`) and hid restart-log notes when no restart truncation happened.

### v1.8.0
- **Background quota-burn monitoring that survives restarts**: Watches local Antigravity Desktop and CLI logs automatically and saves per-minute history locally so restarting Antigravity never wipes the evidence. Stays collapsed to a single quiet line when healthy, and auto-expands with one-click new-chat handoff and redacted report copy if 429 spikes, heavy re-review bursts, or the 5-hour quota cliff appear (also available via `node bin/agy-dart.mjs audit safety`).
- **Reading files outside the workspace no longer triggers heavy re-reviews**: Large files outside your active project still get a free outline, but now route to built-in ranged reading (zero cloud checks) instead of nudging external tools that could trigger giant background reviews; handoff briefs also remind you to break review loops when starting a fresh chat.
- **Prevented crashes on affected Antigravity versions**: Turned off inline chat banners by default to avoid crashes in certain host versions, while keeping the side panel, cache countdown, hang detection, and desktop alerts fully working.
- **Fixed occasional "workspace root not found" errors on Turn 1**: The plugin now remembers your active project folder automatically and updates as you switch windows (while still refusing ambiguous multi-window calls so it never edits the wrong repo).

### v1.7.8
- **Optional silent auto-updates (off by default)**: Added an **Auto-Update: OFF/ON** toggle in the panel top bar. When enabled, startup and 6-hour checks silently install verified same-major releases in the background, waiting if a cache warm-up is in flight, stopping retries on a failed version, and showing a one-time notice after reload.

### v1.7.7
- **DeepSeek Harness support (`--target dsh`)**: Install into DeepSeek Harness alongside Antigravity, Claude Code, and Codex with automatic read guards and log trimming, plus `node bin/agy-dart.mjs dashboard` to open the live monitor in a browser — zero impact or token overhead on Antigravity.
- **Pause warming & alerts on archived chats**: Archived chats automatically stop background keepalive pings, manual warm-ups, and desktop alerts without losing state, and resume cleanly if unarchived.

### v1.7.6
- **One-click online update in the panel** (thanks to [@bestmulicc](https://github.com/bestmulicc), [#5](https://github.com/zou172866/Antigravity-agy-dart/pull/5)): The right panel now checks GitHub Releases on startup and lets you click **Check Update** / **Update Now** to upgrade in place without running terminal commands (startup checks can be turned off in config).
- **Verified downloads, automatic rollback & preserved settings**: Verifies release package integrity before unpacking, rolls back automatically if a file is locked, reloads the panel cleanly, and keeps your local `rules/*.local.md`, tool-loading mode, and synced copies intact.

### v1.7.5
- **One-click manual `Warm 1×` button in the panel**: Added a manual warm-up button right next to the cache countdown. It works even when Auto-Keepalive is off and doesn't use up your automatic warm-up limit (with double-click protection and rollback if sending fails).
- **Skip hopeless last-second warm-ups & unified countdown**: When only a few seconds are left and a warm-up ping won't arrive in time, the plugin skips it to avoid wasting tokens and falls back to a desktop alert instead. The panel, background monitor, and alerts now all share the same expiry countdown, and warming stops right away if the cache has already expired.

### v1.7.4
- **Warmer wording for "Copy Handoff Prompt"**: Updated the handoff prompt templates with a friendlier opening (`宝宝，` in Chinese / `Sweetie,` in English) and asked the AI to start its generated handoff summary the same way — still body-only, with no filler.

### v1.7.3
- **Custom Auto-Keepalive intervals**: Pick **Auto**, **Fixed 4 / 9 / 15 min**, or **Custom (1–60 min)** globally or per chat, with one-click reset back to **Global**. All existing safety guards (max count, skipping short chats, stopping after a cache miss, and skipping background subagents) stay on.
- **Fixed false warnings on timeouts and partial test runs**: Timed-out commands no longer trigger "repeated edit-fail" alerts; passing an unrelated test or a single test case won't erase an earlier full-suite failure; background test errors stay visible even after editing other files; and if a failing check log gets cut off, the panel keeps flagging it until you re-run it.
- **Cleaner handoff summaries & clearer cache-miss reasons**: Copy cleaner progress summaries before switching chats or compacting (with secrets auto-masked), and see more accurate reasons when the cache misses.

### v1.7.2
- **Lighter built-in skill docs & a Skills bloat check**: Moved sample scripts and troubleshooting notes into on-demand files so they don't eat startup context when unused; added `node bin/agy-dart.mjs audit skills` to check how much startup context each installed Skill uses and spot oversized main files.
- **Leaner output from built-in helper agents** _(later removed to avoid Antigravity `1.5.17+` #1890 4× custom-agent quota; use the default main session or built-in `self` / `research`)_: The built-in coding (`dart-coder`) and review (`dart-reviewer`) subagents stay lightweight without carrying extra external tools or global rules, and now route quick checks through output trimming instead of dumping long terminal logs into the chat.

### v1.7.1
- **Fixed the panel's "Blocked Noise" counter staying at 0**: Bytes saved by sliced file reads, batched searches, and trimmed check outputs are now counted accurately in the panel, without mixing up windows or double-counting.
- **Roll up subagent savings into the main chat**: Savings from saved long docs, batch lookups, and background subagents now roll up under the main conversation so panel totals stay accurate.
- **Fixed missed log filtering on Windows / PowerShell**: Commands using flags like `npm --prefix`, `pnpm -C`, `yarn --cwd`, or `--` separators now trim noisy output properly on Windows and PowerShell too.

### v1.7.0
- **Hand the AI a file map when blocking a full large-file read**: When the AI tries to read a huge code file all at once for the first time, the block message now includes a line-numbered list of functions and classes so it can jump straight to the lines it needs without an extra turn.
- **Unified CLI with Claude Code & Codex support**: Added `node bin/agy-dart.mjs` to install for Antigravity, Claude Code, or Codex, print file outlines, and compare token usage across chats; also shipped lightweight built-in coding/review subagents and stronger workspace & Node.js checks.

### v1.6.0
- **4 core tools preloaded directly, fixing occasional dropped multi-file edits**: Batch search, file outlines, multi-file edits, and quick checks now load directly instead of going through an extra layer that sometimes emptied multi-file edits; the other 8 large-log tools stay on-demand to save startup context.
- **Fixed Auto-Keepalive stalls & skipped all background subagents**: The background panel now restarts cleanly after plugin updates so stale processes don't interfere; subagents spawned by `/boost`, browser tasks, or workflows — plus closed chats — never send keepalive pings or crowd the top status bar.
- **Let subagents read freely & protect the plugin folder**: Background subagents can read large or repeated files without hitting red block messages, and any call missing a project path that lands inside the plugin's own install folder is blocked so the AI won't search or edit the plugin by mistake.
- **One-line install without cloning**: Added single-line PowerShell and Shell commands so you don't have to clone the repo first.
- **Other polish**: Unused output budget from short checks automatically shifts to long error traces; read-only Git queries block untrusted external commands; fixed Windows hang on exit; upgrades preserve your custom `rules/*.local.md` files; added a security policy and light/dark architecture diagrams.

### v1.5.4
- **Click alerts to jump to that chat**: Clicking a desktop popup or cross-window panel alert brings the matching project window to the front and opens that conversation; added a multi-window session switcher bar in the panel.
- **Optional cache keepalive**: Sends a ping for primary chats shortly before expiry; the panel controls the per-chat limit, and your next message resets the count.
- Moved current context usage, cache countdown, and blocked noise volume into a larger top card in the panel.

### v1.5.3
- **Project & chat titles on multi-window alerts**: Desktop popups and panel alerts show folder names (e.g., `work/agy-dart`) and short chat titles without exposing message text.
- **"Context Almost Full" desktop alert**: Pops up once near the limit and resets after `/compact`.

### v1.5.2
- Faster file reads and chat startup; added code outlines for multi-thousand-line `.html` / `.astro` and `.dart` files; fixed Windows Python / PowerShell encoding garbling and paused panel refreshes while hidden.

### v1.5.1
- Filled in untranslated strings in Chinese UI mode; tuned post-edit file-limit suggestions.

### v1.5.0
- **Read actual model cache expiry time**: Reads the active model's real cache lifetime (such as 5m or 15m) from recent usage and carries it into new chats.
- Added optional 1-minute cache-expiry desktop reminder and CLI keepalive cost simulation.

### v1.4.0
- **Hang detection & rescue summary**: Flags chats stuck spinning with zero output (ignoring long builds and laptop sleep), points to the stalled step in the panel, and prepares a one-click progress summary (modified files, last command, current step) to continue in a new chat.

### v1.3.1
- Allow immediate file re-reads right after `/compact`; skip dedup prompts on slices under 4 KB; preserve mid-log error lines in long failure outputs.

### v1.3.0
- **Tiered file-read limits**: Raised direct reads to 45 KB (800 lines) for normal code and 128 KB for `.patch` files while keeping noisy logs at 16 KB; second-try reads pass through so patch reviews and subagents don't stall.
- Added `.patch` file outlines and kept context lines when trimming `git diff`.

### v1.2.2
- **Uninterrupted long tasks**: Removed mid-task `/compact` prompts and routed >60s builds, tests, and background servers straight to Antigravity's native background runner.
- Blocked `.env` reads and fixed 42 Windows shell, isolation, and orphan-process issues.

### v1.2.1
- Automatic rollback on failed multi-file edits and 76 path/argument stability fixes.

### v1.2.0
- Unified settings in `~/.agy-dart/config.json`; added local panel request checks; **automatic structure, sample, and error extraction for huge JSON files**; added `gh`, `kubectl`, `terraform`, and `playwright` output trimming plus handoff summaries.

### v1.1.0
- **Automatic terminal output trimming**: Strips progress bars and repetitive noise from `git`, test, build, and install commands while saving full logs locally.
- Unchanged-file duplicate-read protection, edit-fail loop notes, internal-URL SSRF blocking, log secret masking, and one-click panel cleanup.

</details>
