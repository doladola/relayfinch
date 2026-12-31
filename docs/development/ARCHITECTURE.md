# 架构与设计决策

> 0.3 主程序和插件的当前构建、通信及验收见[便携版开发说明](PORTABLE.md)。下文如涉及原安装器、恢复包或多版本管理，仅用于旧版回归。

本页说明已实现行为。上游授权与主控侧任务模板的目标设计见 [ADR-007 上游授权与 Task](decisions/007-upstream-permissions-and-tasks.md)。跨框架适配、权限取舍及交付设计见[目标设计与讨论纪要](DESIGN.md)和[决策记录](decisions/README.md)。

RelayFinch 在项目所在的主机执行后台任务。CLI 和插件共享 Go 核心。默认插件只查询本机状态，委派包另行开放四个任务操作和一个离线自检工具。下列 Go 文件都位于 [cmd/relayfinch](../../cmd/relayfinch/)。

## 独立 Core 与升级

[#72](https://github.com/doladola/relayfinch/issues/72) 的管理入口是 [core 子命令](../user/CLI.md#管理独立-core)。同一程序分别承担适配器、管理器、服务和每次操作的隔离子进程。未启用时保留直接调用。启用后查询只读本机快照，MCP 写操作及 CLI run、send 经共享服务进入所选版本。任务仍由独立监督进程执行。主机、用户、实际目录和线程共同约束请求与结果。

服务仅监听 IPv4 回环随机端口。用户私有目录保存短期端点记录、进程出生标识、证书和随机客户端凭据。每次连接校验证书和客户端凭据。长期服务不继承模型密钥，调用时仅向需要的操作传递。不得在诊断中输出端点凭据。服务实例、派发、预留和更新使用内核文件锁。服务按单调时间检查空闲，活动或不确定任务阻止退出和升级。异常退出后按原请求对账。

安装器先核对固定来源、压缩包、编译提交、协议和账本版本，再隔离自检。版本按 CLI 归档摘要存放在用户主目录的 `.relayfinch/core/versions`。切换时暂停接单并复查，持久化尝试标记，健康验证成功才提交选择。失败时恢复旧版，中断后由 recover 核对。授权记录仍由账本管理。独立校验原许可和 CLI 摘要，不将新构建号作为续授条件。更改许可范围仍须显式授权。

## 可验证交付

RelayFinch 为总控智能体管理委派任务的执行。人决定方向、重大设计和必须亲自验收的体验。主控界定目标、处理例外、决定是否接受交付。Worker 自主选择局部实现并修复问题。Go 核心负责许可、去重、并发、隔离、事件和恢复。脚本与 CI 负责可以重复执行的检查。CLI 和 MCP 提供操作入口，插件负责接入与分发。

按可观察的行为拆分功能。一个单元可以横跨函数、脚本和存储层，只要能给定输入、控制环境并独立判定结果。例如验证请求去重，在合成环境中重复提交同一作用域的相同请求，应得到同一任务编号，且模型调用计数不增加。相同编号换内容应被拒绝。需要同时验证返回值和副作用。

执行结束、交付结构有效、客观检查通过、主控验收是不同结论。测试应能在相同基线上复跑，结果对应实际改动，不能只凭模型摘要或 delivery=valid 判定。局部通过后仍需验证集成结果。见[单次委派自举](WORKFLOW.md#单次委派自举)。

## 最高优先级约束：升级失败后仍能修复

基础开发、提交、发布及故障恢复必须能在 RelayFinch 缺失或损坏时独立运行。已安装的稳定版只提供可选辅助。候选版使用隔离 Home 和合成凭证。不可用时保留独立开发路径，不自动续授。安装成功与新会话验证分别记录，在新会话验证前保留上一个可用版本。见[独立开发环境](ENVIRONMENT.md)。

## 跨会话恢复（#9）

长期决策随 Git 维护，协作事实按需查询 GitHub，本机迭代事件仅提供补充线索。[独立恢复入口](RESUME.md)按当前目录和提交核对证据，不依赖插件或本机状态写权限。结果不授予权限，不接管旧任务，不重放未知操作。安装备份和运行账本仍由原组件管理。

## 共享资源与独立 CLI 迁移（#47）

模型、设置和任务模板的唯一来源是仓库根目录的 [resources](../../resources/)。`cmd/relayfinch/config.go` 只从可执行文件旁的 `../resources` 解析资源；`build_plugin.py` 将同一目录放入插件包，`build.ps1` 与 `scripts/package_release.py` 将同一目录放入独立 CLI 压缩包，保持 `bin` 与同级 `resources` 的相对位置。独立 CLI 不再分发 `SKILL.md` 或 `references`。普通 CLI 命令与委派 MCP 在读取状态或派发前校验必需资源；缺失或不完整、不可读或非普通文件、YAML 解析失败或内容不合法时，分别以 `missing_resources`、`invalid_resources`、`invalid_yaml` 或 `invalid_*` 等明确错误拒绝，不回退到 `skill/relayfinch/resources`。

旧的独立 CLI 生命周期命令 `install`、`upgrade`、`rollback`、`uninstall` 在参数解析后立即以 `standalone_cli_skill_removed` 拒绝并给出迁移提示，不访问或写入旧目录、本地修改、备份、账本和其他文件。插件自带的 Skill、仓库开发 Skill、插件安装/升级/卸载、独立恢复脚本、CLI 任务/诊断/自动化与既有 Hook 行为均保留；`hook-config` 继续指向已有旧 Skill 的 `$CODEX_HOME/skills/relayfinch/bin`，插件通知继续使用 `plugin-hooks`。

## 一次委派如何执行

1. **接收。** Codex 客户端直接启动 stdio MCP。mcp.go 注册查询，dispatch.go 将委派操作交给受约束的子进程。main.go 也提供独立 CLI。客户端无需连接常驻服务。
2. **检查与预留。** project.go 验证本机程序、项目路径和许可。ledger.go 在 SQLite 事务中检查同一作用域的请求、预算、暂停标记和并发限制。重复的相同请求返回原任务，冲突请求被拒绝。
3. **移交。** supervisor.go 管理独立监督进程。transport.go 启动 Codex App Server，并通过本机套接字通信。独立 Worker 线程使用私有 Home，续派复用该线程。平台差异集中在 platform_windows.go 和 platform_linux.go。
4. **交付。** delivery.go 检查结构化结果和执行证据。hook.go 尝试通知。用户仍可主动查询。模型返回 completed、交付格式正确、评审通过分别代表三种判断。
5. **恢复。** recover.go 利用历史和进程状态核对不确定任务。若不能证明任务已停止，保留不确定状态和占用的名额。不要仅凭连接断开就重新发送任务。

Worker 每次接管时在私有 Home 写入 `config.toml` 和 `model-catalog.json`，通过绝对路径 `model_catalog_json` 加载受控目录，不读取用户个人模型配置。目录为 `deepseek-v4.1-flash` 声明 1,048,576 上下文和最大窗口、95% 有效窗口、10,000 token 截断预算、`none`/`low`/`high`/`max` 四档和 `shell_command`，且仅在 `workspace-write` 任务声明 `apply_patch_tool_type=freeform`；只读目录不声明补丁，也不新增可写根。OpenCode Go 路由、模型目录默认档位（`default_reasoning_level = "high"`）、隔离、工具边界和权限保持不变；该目录默认值不改变任务模板，仍为 `develop` 使用 `max`、`explore` 使用 `low`。这些是客户端声明，服务端实际上下文上限未实测。

## 委派包的离线自检

`relayfinch_self_check` 先用 `requestScope` 复核会话、主机、用户和实际目录，再以同一身份在该目录启动当前程序的固定 `self-check` 子命令。身份由 MCP 父进程确认，CLI 报告只提供版本和检查结果。独立子进程隔离自检对全局工作区、账本、凭证和端点的修改。该工具不经过任务授权流程，也不写入项目许可。每个 MCP 进程一次只运行一个自检。

## 开发任务收尾和执行证据

创建任务时从同一个时间点确定 `Created` 和 `Deadline`。默认任务时限 1,800 秒；仅 `develop` 可单次显式选择 1,800 或 3,600 秒，`send` 不继承父任务时限，旧请求默认去重保持兼容。Hook 等待上限 1,920 秒，保留两分钟余量；显式 3,600 秒任务可能超过 Hook 等待窗口，但可无通知收取。已安装的 Hook 不会自动改写。离线自检继续使用每档 60 秒的独立时限。

监督进程在原回合通过 `turn/steer` 发送固定文本，绑定原线程和预期回合编号。剩余 300 秒与 120 秒分别进入收尾和交付阶段。先持久化阶段，再复核许可、暂停状态和预算。跳过的阶段和丢失回执都不补发。恢复路径、短时自检、未确认或正在中断的回合不触发自动提醒。到期仍走原有中断及宽限期逻辑，只有已完成的回合进入交付解析。

命令指纹使用每次监督连接独立生成的内存密钥计算 HMAC-SHA256，截取前 12 字节。账本只保存指纹和限定类别等诊断信息。用量为事件发生时最近的任务快照，不能重复累加。新增任务字段为空时省略，旧记录可继续读取。CLI 自检保留原有精简证据格式，避免破坏 MCP 自检的严格解析。

监督进程用单调时钟记录[阶段耗时](../user/PLUGIN.md#如何解读执行证据)。计时边界包括接管、发送、首次回合确认、当前回合的 item 开始与完成、回合结束。心跳、用量更新和文本增量不切分区间。每段按起点的活动状态归入一项，取最长间隔，等长保留最早的一段。只在已有保存点持久化聚合，查询不推进时钟。并发跟踪最多 256 个活动项，标识仅在内存使用。断线、配对异常或超限时停止累计，保留已有观测。恢复历史时不重建时钟，也不改变原有回执、超时或中断处理。

`develop` 且 `workspace-write` 的 Shell 写入检测由监督进程在内存中完成：每个命令批次（并发命令共享批次）前后各取一次有界工作区快照，比较普通文件的相对路径、大小和修改时间；上限 4096 项、深度 64、100 毫秒，跳过 `.git`、`.relayfinch-tmp-*`、符号链接和常见大目录。批次全部完成后按变化的文件数记录一次；若与原生 `fileChange` 重叠、快照失败或完成事件失配，则跳过该批 Shell 计数，原生事件按事件单独计数。`first_write_seconds` 记录首次观察到变更证据的完成时刻，不是精确写入时刻。`execution_summary` 仅在详情查询返回，汇总命令数、成功/失败数和上述 `file_changes`。快照及其中的文件路径不写入账本，证据只保留脱敏指纹、类别、耗时和计数。

Shell `file_changes` 仅在批次比较完整有效时写入已知整数（包括 `0`）；禁用检测、只读或 `explore` 任务、快照失败、与原生事件重叠、完成事件错配或并发批次中非最后完成的命令均省略该字段，表示未知。`execution_summary.file_changes` 汇总原生 `fileChange` 事件数与已知正数 Shell 计数，因此汇总为 `0` 不能区分已确认无变化和未知。

`relayfinch_status` 的详情查询默认返回完整 `evidence`；仅看常规进度可传 `compact=true`，此时只省略 `evidence`，摘要、用量、执行汇总、时间戳、事件字段和列表查询均不变。诊断、评审和验收必须使用默认或 `compact=false` 的完整详情。

## 需要保持的边界

| 设计选择 | 原因与约束 |
| --- | --- |
| 客户端启动 MCP，任务由独立进程监督 | 查询进程可退出。连接生命周期不能决定任务是否成功。桌面退出和 SSH 断线仍需按平台实测。 |
| 默认查询走只读路径 | 空账本不应因查看状态而初始化。遇到不支持的版本、WAL 或日志侧文件时保守拒绝。查询不触发恢复或确认事件。 |
| 项目许可与任务归属分离 | 插件项目许可可跨会话生效。任务仍绑定主机、系统用户、父会话和解析后的工作目录。不同工作树或会话不能据此接管旧任务。CLI 的会话授权单独管理。 |
| 项目内容不决定权限 | 授权前检查程序位置、配置、真实路径和自检结果。项目到仓库边界发现 `.codex/config.toml` 或 `.codex/hooks.json` 时阻止项目授权。程序或配置变化可能要求重新检查。 |
| 版本变化需要重新核对 | `projectBuild` 包含 `pluginVersion`、程序和配置摘要。未启用独立 Core 时，升级或路径变化后探测显示 `self_check=stale`，派发被拒绝，不自动续授。 |
| 私有状态与工作区分离 | ~/.relayfinch 保存账本和运行数据。写入任务在工作区使用独立临时目录存放构建缓存。只读和恢复路径不应创建写入任务的临时目录。 |
| 最小化 Worker 环境 | 阻止递归，限制工具路径和变量继承，避免模型凭证进入工具 Shell。只读限制写入，无法保证隔离任意敏感读取。 |
| 并发与重试有上限 | 默认最多五个活动任务，同一线程不能并行。涉及插件的工作区写入检查冲突。默认最多两次返工。具体数值见[默认设置](../../resources/settings.yaml)。 |

## 修改时检查哪些文件

- 模型、预算和任务模板涉及 config.go、usage.go、ledger.go 和 [resources](../../resources/)。未知用量单列，缓存和推理子项不能重复相加。
- [清单](../../plugin/plugin.json)是唯一版本来源。[version.go](../../version.go) 编译时嵌入清单，mcp.go 的 `pluginVersion` 同时用于 MCP 服务、探测、自检、授权指纹和 `transport.go` 的握手。修改时核对构建脚本、两个插件 Skill 及 Python 测试。
- 通知和插件安装/恢复涉及 hook.go、hook_config.go、build_plugin.py、scripts/recover.py、scripts/windows_setup.py。保留用户已有配置和可撤销的操作，不自动迁移或清理旧独立 CLI Skill 或备份。通知可能延迟或重复，核对事件 ID 后再确认。

## Worker 调试记录（#63）

首写前多次读取、上下文压缩和自报到期可能同时出现。先比对系统事件和自报，再判断是否需要调整任务或执行环境。监督进程按原线程与回合过滤通知，复用既有命令分类、任务内随机密钥生成的指纹和文件变化观察。相同读命令按最多 1024 个不同指纹统计，换写法、重新连接或超限会低估。交互请求拒绝只统计可关联的 RPC，未到达监督进程的策略拒绝无法据此还原。输入量取 tokenUsage.last.inputTokens，更新次数不能当成模型调用次数。总用量沿用任务基线差额，禁止累加快照。

调试使用私有账本独立表 debug_traces，首次心跳、后续约每 30 秒及退出时按作用域和活动 PID 校验后单独写入。恢复保留最近检查点，不能把历史事件当作实时观察。时间线按监督进程单调时钟记录毫秒偏移，首写与截止时间按任务创建计。终态快照、断连、截断和存储失败分别标记。调试写入失败不改变交付，账本整体故障仍按原流程处理。

Worker 可在原交付 JSON 的 journal 中附上最多 8 条阶段、原因、下一步枚举。只解析不超过 64 KiB 的消息，拒绝额外字段或任意文本。调试表不存提示词、原始输出、命令、路径、凭证或思维链。原交付保留原有保存语义。禁止为了调试开放工具、重放请求或修改权限。

调试另记录 `thread/tokenUsage/updated.tokenUsage.modelContextWindow` 的有效正整数值到 `model_context_window` 与 full 时间线的 `usage` 样本；缺失或非法值不会用目录声明补齐，未收到有效正整数时保持为 `null`。`off` 不建立调试记录，也不采集该字段。

## Worker 调试报告（#69）

basic 在采集时跳过逐请求样本、压缩详情、文件标识和操作明细，写入检查点与读取报告时再用 basicSnapshot 限定范围。报告用 aggregate_only_basic 和 not_collected_basic 区分仅有汇总与未采集。TestTraceBasicAggregateOnly 同时检查内存、数据库、摘要与导出。以下逐事件分析仅适用于已确认的 full。

`debug-report` 和 `debug-export` 在保留原 `observations` 字段的同时返回 `report` 摘要，供定位首写前耗时、命令分布、最大输出、重复读取、失败集中点和用量变化。分析数据随 `debug_traces` 的同一 JSON 保存为有界的 `insights`，读取报告时不再重放事件或重建时钟。旧记录缺少 `insights` 时 `report.collection.report_source` 为 `legacy_trace`：能从旧计数器或 full 时间线还原的项标记为 `partial_legacy`，其余保持 `null`/`unavailable_legacy`，不从缺字段推断为零。full 时间线仍限 1024 条，每个新事件带 1 起始 `seq`；读取旧记录导出时按数组顺序补 `seq`，仅用于报告回查；超出容量被丢弃的事件保留序号但不在时间线中，`debug-report` 不返回时间线。

输出核算以监督进程可见的 `item/completed` `commandExecution.aggregatedOutput` 字节长度作为 `tool_output_bytes`（可能已被运行时截断并含截断标记），并把显式 `toolResultBytes`/`wrappedOutputBytes` 单列为 `observable_tool_result_bytes`。截断标记只在固定头尾窗口扫描固定模式，`not_detected` 不证明未截断；`truncated` 仅在标记命中或元数据明确时才有布尔值。`wrappedOutputBytes`、`toolResultBytes` 和 `modelOutputBytes` 都不当作模型实收：`model_received_bytes` 只接受明确的 `modelReceivedBytes`/`model_received_bytes`，`wrapper_overhead_bytes` 只接受明确的 `wrapperOverheadBytes`/`wrapper_overhead_bytes`，绝不通过模型实收减原始输出或任何字节差值推断（两者都可能被截断或处于不同层级）。`raw_tool_bytes`、`output_tokens` 同样只从明确数字字段取值，缺失保持 `null`；只有全部观测命令都给出对应字段时才汇总，避免把部分和当成总量。监督进程不观测模型请求包装或实收，不按输出字节估算 Token 或费用。`report.output.sources` 和 `largest_operations` 给出每项来源及带 `event_seq` 的最大操作。

文件级重复读取使用 `watch()` 每次连接独立的内存密钥，对规范化路径做带域分隔的 HMAC-SHA256 并截为 12 字节作为 `file_id`。路径先按命令事件 `cwd` 解析，工作区内统一为工作区相对路径，工作区外保留规范化绝对路径；不同 `cwd` 下的同名相对路径不会合并，同一文件的绝对与相对形式可关联。同一任务连接内相同路径稳定，跨任务或重连不可关联；路径本身不写入账本。既有命令指纹在 `repeated_reads` 与 `command_fingerprint_repeated_reads` 中保留，非 24 位十六进制输入会先做 SHA-256 归一。路径优先来自 `commandActions` 的 read 动作；缺少该信息时只在内存中保守解析常见单文件 `Get-Content`/`cat`/`sed`/`head`/`tail`/`awk` 命令，并解包 `pwsh`/`powershell -Command` 与 `bash`/`sh`/`zsh`/`dash -c/-lc` 中的简单读命令，不执行任何命令。含管道、重定向、命令串联、变量/通配符、编码命令或无法唯一确定字面路径时一律保持未知或列入 `unparsed_reads`。范围解析在当前内存中读取命令和动作，支持常见 `Get-Content`/`Select-Object`、`sed -n`、`head`、`awk` 行选择；范围可解析时把后续读取分为与已有范围重叠的 `overlapping_rereads` 和不相交的 `segmented_reads`，无范围、曾有未知范围或范围上限饱和时计入 `unknown_range_rereads`，路径不可解析单列在 `unparsed_reads`。范围只保留起止行号，不保留命令文本。

用量区分“更新次数”和推断请求样本：`thread/tokenUsage/updated.tokenUsage.last` 在同一回合内与上一条完全相同的连续快照视为重复更新，不生成新样本；变化或新回合的快照按相邻顺序生成至多 256 条 `request_samples`，并记录输入量差值。峰值事件序号在采集到新峰值时直接记录，不受 256 条样本上限影响；旧记录只有在没有丢弃时间线事件且保留样本中确实出现该峰值时才回填 `peak_input_event_seq`，否则保持 `null`，避免指向错误的样本。该推导无法证明真实模型调用数，`verified_model_requests` 保持 `null`。`total` 只保留最新累计快照 `latest_thread_total_snapshot`，绝不累加；任务基线差额单列 `task_delta`。缓存输入、未缓存输入（仅当 `cached <= input`）、缓存命中率（仅当 `input > 0`）、输出和总量分别输出，字段缺失或分母为零时为 `null`。压缩事件记录前后最近的有效请求快照和输入差值；没有后续有效快照时为空。不配置模型单价，`cost_usd` 恒为 `null`。

首写记录分为首次写入尝试、首次观测到文件变化和独立验证的有效修改。原生 `fileChange` 的 `item/started` 即记录尝试，完成记录变化；Shell 写入尝试由保留在内存中的命令/动作模式推断，变化只取已知正数的批次快照，时间为任务创建起的观测时刻。三者都保留事件序号（如有），有效修改在没有独立验证输入时始终为 `unknown`，不把测试通过或完成状态当作文件有效性的证明。失败按工具失败、工具/交互权限拒绝、运行时断连、服务错误和 Worker 自述分开；`worker_reported` 始终未验证。服务错误只映射固定白名单原因，未知原因不外泄原文。

工具能力分四层：`declared` 在任务开始、写入 Worker 目录配置时从 `workerModelCatalog(permission)` 生成安全快照并随 `insights` 保存，只读任务不声明原生补丁，可写任务声明 `apply_patch_tool_type=freeform`，同时保存声明窗口与截断预算；读取报告时直接使用该快照，不再调用当前目录生成器回填历史任务，旧数据缺少快照时 `declared` 为 `null` 并列入 `unknowns`。`runtime_reported` 只记录 `thread/start` 响应中的沙箱、审批策略、可选窗口以及可识别的工具清单，缺失工具清单时保持 `null`/`unknown`；`invoked`、`completed`、`succeeded` 按去重后的 `item` 标识统计 Shell 与原生补丁，命令缺少退出码时计入 `completed_with_unknown_exit` 而不算成功。窗口仍分别保留目录声明值、运行时 `tokenUsage.modelContextWindow` 或 `thread/start` 的客户端上报值和任务 `total` 状态，且明确前者不是服务端实测上限。

容量上限保持有界：时间线 1024 条、请求样本 256 条、压缩变化 64 条、文件 128 个且每文件 16 个范围、最大输出操作和失败热点各 8 条、未解析读取 16 条、失败分组 32 个、去重 ID 集合 1024 个；溢出分别计数。重复的 `item/started`、`item/completed` 与 compaction 事件按任务内标识忽略并计入 `duplicate_events`；usage 快照按上述语义区分。调试记录仍只在 `DebugMode` 非空时创建，默认 `off`，`full` 需要显式确认；作用域过滤、活动 PID 校验、终态快照和清理语义不变。新增数据均为截断枚举、数字、HMAC 标识、安全声明快照和有界白名单工具名，不保存原始命令、文件内容、路径、凭证、会话正文或思维链；调试写入失败仍不改变任务结果。
