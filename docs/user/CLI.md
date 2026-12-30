# 独立命令行工具

> 0.3 请先阅读[便携版安装、授权与升级](PORTABLE.md)。下文安装包、多版本管理、用户目录与插件安装流程仅适用于 0.2。

`relayfinch` 可以在 Codex 会话中提交后台任务、查看结果和管理用量。新版独立 CLI 解压后直接运行，不再分发或安装独立 Skill；插件自带的 Skill 随[插件](PLUGIN.md)安装。CLI 的 `authorize` 只对当前会话和实际目录生效，插件的 `project-authorize` 则允许同一项目的新会话继续委派。

## 管理独立 Core

在项目目录使用包含 `core` 子命令的原生 RelayFinch CLI，无需 PowerShell、管理员权限或已运行的客户端。管理器与资源目录一起保留在版本目录之外。首次接入前请结束旧版任务，保留旧插件和资源以便核对许可。旧 MCP 进程无法识别独立 Core，需要一次性安装支持此协议的适配器并重新连接。以后兼容的 Core 更新可在原会话中完成。

先检查本机状态，再按需查询 GitHub。只有 `check` 和显式指定 `--main` 的操作访问 GitHub。下载 Actions 产物通常需要为管理器进程提供有仓库 Actions 读取权限的 `RELAYFINCH_GITHUB_TOKEN`。不要在命令参数或对话中粘贴令牌。

```text
relayfinch core status
relayfinch core check
relayfinch core install --main <完整提交>
relayfinch core update --main <完整提交>
```

首次使用选 install，后续选 update。将占位符替换为 check 返回的 main.Commit。仅选择当前 main 的成功 push 工作流、对应平台和尝试次数的未过期产物。提交变动、工作流未通过、候选过期或摘要不符时停止。可改用从可信渠道获得的 CLI 压缩包和独立核对过的 SHA-256。必须先信任来源，安装自检会执行包中的本机程序。

```text
relayfinch core inspect <CLI压缩包> <SHA256>
relayfinch core install <CLI压缩包> <SHA256>
relayfinch core update <CLI压缩包> <SHA256>
relayfinch core apply
relayfinch core rollback
relayfinch core recover
relayfinch core doctor
relayfinch core start
relayfinch core stop
```

- inspect 只检查归档和元数据。安装和升级会在隔离环境进行离线自检。出现 `deferred` 时版本尚未切换。等待全实例任务结束，核对状态不明的原请求，再用 apply 切换已准备的候选。回滚暂缓时重试 rollback。
- status 不唤醒服务。active、previous 和 candidate 分别是选中、回滚和候选构建，running 和 build 表示实际进程。最多保留三个构建。若 switch_pending 为真，使用 recover 恢复最近确认的选择。doctor 核对选中程序及协议。管理器不自动修复损坏的账本。
- 执行请求按需启动同一用户的共享 Core，关闭上游客户端不取消任务。全实例连续空闲 10 分钟自动退出。空闲连接、状态查询和未读结果不续时。切换无需等待 10 分钟。start 用于显式预启动，stop 仅允许空闲停止。Windows 若宿主会连带终止子进程，拒绝启动，请在独立的普通用户终端启动并检查状态。
- 升级与回滚保持已有项目许可及撤销状态。旧许可须能核对原程序、配置及 Codex CLI。缺少证据、执行环境变化或目录不一致时拒绝使用。切换期间若回执未知，按原会话、目录与请求 ID 查询，勿重复派发。

## 构建与安装

需要 Go 1.26 和支持 App Server Unix 套接字及 `proxy --sock` 的原生 Codex CLI。以下构建命令均从仓库根目录运行。

Windows 下，RelayFinch 依次查找 `PATH` 中的绝对目录、`%USERPROFILE%\.local\bin` 和 `%LOCALAPPDATA%\OpenAI\Codex\bin\<版本目录>` 下的 `codex.exe`。如果 Desktop 留有多个版本，优先使用程序文件修改时间最新的版本。不会选择当前项目目录内的程序或 `.cmd` 脚本。可用 `relayfinch doctor` 的 `cli` 字段核对实际路径。

在 Windows 上，PowerShell 脚本会生成 Windows 和 Linux 两个 x64 发行目录。

```powershell
./build.ps1
./dist/windows-amd64/relayfinch/bin/relayfinch.exe doctor
```

在 Linux 上可直接构建：

```sh
mkdir -p relayfinch/bin
cp -R resources relayfinch/resources
go build -trimpath -o relayfinch/bin/relayfinch ./cmd/relayfinch
./relayfinch/bin/relayfinch doctor
```

在 SSH 主机上使用构建好的 Linux 包时，请传输整个 `dist/linux-amd64/relayfinch` 目录，核对文件哈希后在包内执行 `chmod 700 bin/relayfinch`。请勿传输密钥或运行记录。

下文用 `relayfinch` 代指可执行文件的完整路径。请保留 `bin` 与同级 `resources` 的相对位置。普通 CLI 命令只从可执行文件旁的 `resources` 读取模型、设置和任务模板；资源缺失或损坏时会明确报错并退出，不会回退旧目录布局，也不会在失败前写入状态或派发任务。

独立 CLI Skill 已停止分发。新版 CLI 解压即可直接运行，无需插件、MCP 或 Skill。旧命令 `install`、`upgrade`、`rollback`、`uninstall` 只输出 `standalone_cli_skill_removed` 迁移提示并以非零状态退出，不会修改旧 Skill 目录、本地修改、备份、账本或其他文件。已有旧安装可以保留；迁移时请先停用旧触发器，再直接使用新版解压目录或改用插件。升级 CLI 时将新包解压到新目录，账本仍保存在 `~/.relayfinch`。

## 提交第一个任务

在目标项目根目录的 Codex 会话中运行 `relayfinch doctor`，查看 `workspace` 和 `issues`。普通终端可能显示 `missing_thread_id`，请回到原 Codex 会话运行，勿自行编造 `CODEX_THREAD_ID`。执行主机需要配置 `OPENCODE_API_KEY`。诊断只能检查凭证是否存在，无法验证凭证是否有效或 Hook 是否已获信任。

**以下操作会允许把任务说明、读取的文件和命令输出发送到 OpenCode Go，并消耗额度。** 只读权限限制写入，无法阻止所有本机读取。仅在确认允许外发这些数据后执行。每个新请求请使用唯一且不含秘密的编号。

```sh
relayfinch authorize read-only
relayfinch run explore --request-id lookup-001 "查找命令行参数的解析入口，列出文件和函数"
```

单独运行派发命令并保存 JSON 回执。`accepted` 表示请求已受理。要等待任意一条未读结果，执行 `relayfinch wait --any`。只想查看已有结果时用 `relayfinch collect`。

用实际任务编号替换 `TASK`，用对应的事件编号替换 `EVENT`。如果有多条结果，先核对请求编号。

```sh
relayfinch inspect TASK
relayfinch result TASK
```

核实文件和函数后，记录评审并确认该事件。以下示例适用于已核实通过的结果，未通过时将 `pass` 改为 `fail` 并说明原因。

```sh
relayfinch review TASK pass "已对照源码核实参数解析入口"
relayfinch ack EVENT
```

## 修改与返工

允许修改工作区时，先运行 `relayfinch authorize workspace-write`，再提交 `develop` 任务。请等同目录的写入和测试结束后再开始下一项修改。

新版 `develop` 模板默认使用 `max` 推理等级，`explore` 保持 `low`。任务默认限时 30 分钟（1800 秒）。`develop` 可显式传 `--timeout-seconds 1800` 或 `--timeout-seconds 3600`（别名 `--timeout`）设置本次任务时限，不修改全局设置；`explore` 或非法值会被拒绝且不创建任务。`send` 不继承父任务时限，省略时使用默认 1800 秒。同一 `request_id` 只有内容和时限一致才幂等去重，改变时限会返回 `request_conflict`。运行中的开发任务在剩余 5 分钟和 2 分钟时会尝试自动收尾。提醒不会延长时限，仍可能消耗额度。详见[开发任务的时间和用量](PLUGIN.md#开发任务的时间和用量)。

```sh
relayfinch run develop --request-id change-001 "仅修改参数解析测试，覆盖缺少参数值的情况，运行相关测试并报告退出码"
relayfinch run develop --request-id change-long-001 --timeout-seconds 3600 "修复导出时的换行处理并运行对应测试"
```

写入任务会在工作区创建 `.relayfinch-tmp-*`，存放临时文件和 Go 编译缓存。正常结束后会清理，强制终止可能留下目录。需要外部 Go 模块时，预先准备依赖并将 `GOMODCACHE` 设为绝对路径。该设置不会增加网络或写入权限。

用 `relayfinch threads` 查找原会话编号 `THREAD`。同一问题需要修正时，使用上一次的任务编号续派，最多两次。

```sh
relayfinch send THREAD --parent-task TASK --request-id change-002 "请补充空字符串用例，并重新运行相关测试"
relayfinch send THREAD --parent-task TASK --request-id change-003 --timeout-seconds 1800 "定向修正并重新运行测试"
```

`send` 的显式时限同样仅支持 `develop` 的 1800 或 3600 秒，且不会继承父任务剩余时间。

## 查看进度与停止任务

| 命令 | 用途 |
| --- | --- |
| `relayfinch status` | 列出当前会话和目录的任务 |
| `relayfinch inspect TASK` | 查看进程和最近活动。活动时间没有变化不一定表示卡住 |
| `relayfinch steer TASK "补充说明"` | 向运行中的任务补充要求 |
| `relayfinch interrupt TASK` | 请求停止，随后用 `status` 确认。必要时才用 `kill TASK` |
| `relayfinch revoke` | 撤销当前会话在此目录的 CLI 授权 |
| `relayfinch disable` / `relayfinch enable` | 暂停或恢复本机当前用户的新任务，影响其他会话 |

`relayfinch tui` 打开交互界面。按 Enter 刷新，`n` 和 `p` 翻页，输入任务编号查看详情，`q` 退出。`stop TASK` 请求中断，`repair TASK 说明` 提交返工，两者都需要输入 `yes` 确认。返工会消耗额度。

## 断线恢复

在原主机、原会话和原项目目录运行 `relayfinch resume`。它会列出活动任务和未读结果，并在确认旧进程退出后尝试读取历史记录。恢复不会重新提交任务。

状态为 `uncertain` 的任务仍占用名额。先用 `relayfinch inspect TASK` 核对进程、文件改动和其他副作用。确认监督进程与服务进程均已退出后，可用 `relayfinch recover TASK` 再次读取历史。历史记录超过 32 MiB 帧限制时可能无法取回。

如果仍无法恢复，只有在人工核实没有残留写入、已检查外部影响并决定结束追踪后，才执行 `relayfinch resolve TASK checked-side-effects`。这会把任务标记为已中断，无法撤销已发生的修改。

认证、额度或限流错误可能暂停后续请求。确认问题已解决后再执行 `relayfinch unpause`。程序不会自动切换付费端点。请在 [OpenCode Go](https://opencode.ai/docs/console/harnesses/codex/) 控制台核实额度和余额设置。

## 用量和预算

`relayfinch usage day` 按 UTC 创建日期统计当前会话和目录今日的用量。将 `day` 换为 `week`、`month` 或 `all` 可查询最近 7 天、30 天或全部记录。

- `unknown` 单列未收到用量的任务。输入已包含缓存，输出已包含推理用量。
- `all_scopes_today` 是本机当前用户所有会话今日已知用量的总和。
- `duration` 统计创建和结束时间有效的已结束任务，包括零秒任务和用量未知的任务。`count`、`total_seconds` 和 `average_seconds` 分别表示数量、总秒数和平均秒数。没有样本时三者均为零。

`relayfinch budget` 查看本机当前用户的限制。`relayfinch budget 50000 500000` 将单任务和每日上限分别设为 5 万和 50 万 token。`relayfinch budget 0 0` 解除限制。

达到每日上限时，新请求会被拒绝，已有回执仍可查询。运行中的任务会根据用量报告请求中断。并发执行、报告延迟或缺失都可能导致超额，请另行设置供应商的账务限制。

## 通知与迁移

1. 用 `relayfinch hook-config plan` 查看拟添加的 Hook。需要通知时运行 `relayfinch hook-config apply`，再在 Codex 中逐项审阅并信任。原配置备份在同目录的 `relayfinch-hooks-backup.json`。已有备份或检测到 relayfinch 配置时，工具会停止。`hook-config` 继续沿用旧独立 Skill 的 `$CODEX_HOME/skills/relayfinch/bin` 路径，供已有旧安装管理 Hook；新使用方式请通过插件携带的 Skill 和 `plugin-hooks` 配置通知。
2. `PostToolUse` 只跟踪本次回执。`UserPromptSubmit` 在下次请求时最多补充十条活动或未读提示。也可以改用 `SessionStart`，两者选一。Hook 可选，`hook_timeout_seconds` 默认 1920 秒，兼容默认 1800 秒任务；显式 3600 秒任务可能在 Hook 超时后仍在运行。无论是否启用 Hook 或是否收到通知，都可用 `relayfinch collect` 或 `relayfinch wait --any` 无通知收取结果。Hook 不确认事件、不恢复任务，也不唤醒已结束的回合。
3. 停止使用 CLI 或迁移前，用 `relayfinch disable` 暂停新任务，在各原会话确认任务已经结束。配置过通知时先执行 `relayfinch hook-config restore`。如果配置已被手动修改，工具会拒绝覆盖。
4. 新版 CLI 不提供独立 Skill 的升级、回滚或卸载命令。旧 `install`、`upgrade`、`rollback`、`uninstall` 只返回迁移提示且不修改任何文件；不要依赖它们清理旧目录。请先停用旧触发器并保护旧安装、本地修改、备份和 `~/.relayfinch` 账本，再按需直接运行新版解压目录或改用[插件](PLUGIN.md#升级切换安装包或卸载)。

## 调试单次 Worker 任务

需要排查首写慢、上下文增长或提前交付时，在已获授权的 `run` 或 `send` 命令上加 `--debug basic`。默认 `off`，续派需重新选择。仅在用户明确同意详细采集后使用 `--debug full --confirm-debug`。确认只用于 full。更改模式需使用新的请求编号，先核对原任务，避免重复执行。调试不会授予项目或模型权限。启用时会在原请求中添加简短的可选自报格式，可能增加少量 Token。

在原机器、用户、目录和主控会话下，把 TASK_ID 替换成回执里的任务编号。前两条命令离线读取私有账本，输出 JSON 到标准输出。第三条仅清理已结束任务的调试记录。

```text
relayfinch debug-report TASK_ID
relayfinch debug-export TASK_ID
relayfinch debug-clean TASK_ID
```

- `debug-report` 优先查看 `report` 摘要；`observations` 保留原有计数和兼容字段，`debug-export` 另含最多 1024 条的 `observations.timeline`。时间线事件带 1 起始 `seq`，`report` 中的 `event_seq` 可据此回查；basic 仅保存聚合摘要和首写时间，文件级读取、逐请求样本、压缩明细、操作排行、失败热点和事件序号仅在 full 下采集。full 中，超出容量被丢弃的事件只保留序号而无法回查。旧记录缺少新采集项时用 `null`、`unknown` 或 `unavailable_legacy` 表示未知，不会从缺失字段推断为零；旧 full 记录导出时按时间线顺序补 `seq` 供回查。
- `report.first_write` 分开记录首次写入尝试 `attempt`、首次观测到文件变化 `observed_change` 和需要独立验证的有效修改 `verified_modification`。原生 `fileChange` 的开始与完成分别作为尝试和变化证据；Shell 写入尝试由内存中的命令模式推断，变化只来自已知正数的工作区快照，时间均按任务创建起算且是观测时刻。`verified` 只说明对应事件本身来自系统观测（Shell 写入尝试除外），不代表有效修改；没有独立验证时 `verified_modification` 固定为 `unknown`。`report.commands` 给出首次观测到变化前的命令数、类别分布和耗时依据（优先取变化观测时刻，否则退回首次写入尝试并标明依据）。
- `report.output` 以 `aggregatedOutput` 的字节长度给出 `tool_output_bytes`（运行时可能已截断且含截断标记），`observable_tool_result_bytes` 单列运行时报告的包装/工具结果长度（`toolResultBytes`/`wrappedOutputBytes`），`observable_bytes_of_truncated_commands` 汇总检测到截断的命令长度；最大命令输出操作含 `observable_bytes`、`observable_tool_result_bytes`、`truncation_marker`、`truncated` 和 `event_seq`。截断标记只扫描固定头尾窗口，`not_detected` 不等于证明未截断。`wrappedOutputBytes`、`toolResultBytes` 和 `modelOutputBytes` 不当作模型实收；`model_received_bytes` 只取明确的 `modelReceivedBytes`/`model_received_bytes`，`wrapper_overhead_bytes` 只取明确的 `wrapperOverheadBytes`/`wrapper_overhead_bytes`，绝不由差值推断。其余字节或 Token 字段仅在运行时明确上报时填写，否则为 `null`；监督进程看不到模型请求包装，不按字节猜 Token 或费用。`report.output.sources` 说明每项来源。
- `report.file_reads` 用每次监督连接独立密钥的 HMAC 文件标识统计任务内文件级重复读取，不能跨任务或重连关联；命令指纹重复仍保留在 `command_fingerprint_repeated_reads`。文件路径先按命令 `cwd` 解析，工作区内统一为工作区相对路径，因此不同 `cwd` 下的同名相对路径不会合并，而同一文件的绝对/相对写法可以关联。范围可解析时区分 `overlapping_rereads` 与 `segmented_reads`，范围未知或达到跟踪上限计入 `unknown_range_rereads`，路径不可解析的单列在 `unparsed_reads`。工具事件缺少读路径时只在内存中保守解析常见单文件读命令，以及 `pwsh`/`powershell -Command`、`bash`/`sh`/`zsh`/`dash -c/-lc` 包装的简单读命令，不执行任何命令；复杂语法、编码命令或无法确定目标时列为未知。范围解析覆盖 PowerShell `Get-Content`/`Select-Object`、`sed -n`、`head` 和 `awk`，其余保持未知。
- `report.failures` 分开统计工具失败、权限拒绝（含工具拒绝和交互拒绝）、运行时断连、服务错误与 Worker 自述；`hotspots` 按工具和类别给出计数及事件序号。`worker_reported` 始终标为未验证，不作为失败或成功证据。
- `report.usage` 区分 `usage_updates` 与 `request_samples`：后者由同一回合内连续不同的 `tokenUsage.last` 快照推断，`verified_model_requests` 为 `null`，不能当作真实模型调用次数。每个样本含相邻 `input_delta_from_previous`、缓存输入、未缓存输入、缓存命中率、输出和总量；分母为零或字段缺失时为 `null`。`peak_input_tokens` 附采集时记录的真实峰值事件序号 `peak_input_event_seq`；超过样本上限或旧记录时间线截断而无法确认时为 `null`，不会从截断后的样本重算出错误峰值。`latest_thread_total_snapshot` 只保留最新累计快照且绝不累加，`task_delta` 是任务基线差额，`compaction_changes` 给出压缩前后输入量和变化。没有单价配置，`cost_usd` 恒为 `null`。
- `report.capabilities` 分开展示模型目录声明、运行时上报、调用、完成与成功。`declared` 是任务开始采集时保存的安全声明快照：只读任务不声明原生补丁，可写任务声明 `apply_patch_tool_type=freeform`；读取报告时不会用当前 `workerModelCatalog` 回填旧任务，旧记录缺少快照时 `declared` 为 `null` 并列在 `unknowns`。`runtime_reported.provided_tools` 仅在运行时确实给出工具清单时填写，否则为 `null`；`model_context_window` 来自 tokenUsage 或 thread/start 上报的客户端目录值，不代表服务端实测上限。
- 体积上限：时间线 1024 条，逐请求样本 256 条，文件 128 个（每文件 16 个范围），最大输出操作和失败热点各 8 条，未解析读取 16 条，失败分组 32 个；超出分别记入 `dropped_*` 或 `dropped_files`。详细采集仍只在 `--debug full --confirm-debug` 下保存时间线，`off` 不建立记录。导出不改变清理语义，不要把导出文件放入仓库或未经确认外发。
- 原有 `observations` 仍可用于对照 `commands_before_first_write`、重复读命令指纹 `repeated_reads`、`observed_output_bytes` 以及首个、峰值、最近一次输入 Token 数。首写只表明观察到文件变化，需独立核验有效成果。
- 比较 `worker_reported` 中的自述、`supervisor_reason` 和 `observations.deadline_triggered`。自述可省略，不能作为超时或验收证明。缺失或 null 表示未知，计数仅覆盖已观察事件。断连、未写入终态快照、存储失败时可能缺少尾部记录。
- basic/full 摘要会把 Codex 上报的 `thread/tokenUsage/updated.tokenUsage.modelContextWindow` 最近有效值记为 `observations.model_context_window`，full 的对应 `usage` 样本也包含 `modelContextWindow`。缺失、null 或非法值不会用目录声明补齐，收到有效正整数前 `model_context_window` 为 `null`；默认 `--debug off` 不建立调试记录，也不采集该项。该数值来自客户端模型目录声明，不代表服务端实测上限。
- full 的导出时间线超出数量见 `dropped_events`。命令指纹和文件标识只供任务内比对。清理不会删除既有任务、原交付（可能含自述）、运行时历史或自行保存的副本。
