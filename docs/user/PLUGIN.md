# 安装 RelayFinch 插件

> 0.3 请先阅读[便携版安装、授权与升级](PORTABLE.md)。下文安装包、多版本管理、用户目录与插件安装流程仅适用于 0.2。

在项目所在的主机上操作。Windows x64 和 Linux x86_64 均需要原生 Codex CLI。使用 SSH 时，请在远端准备插件和凭证，先确认客户端能在远端运行插件。不要复制其他主机的密钥、账本或私有配置。

## 核对正在运行的插件

调用 `relayfinch_probe`，用 `version` 查看清单版本。同一版本可能包含不同提交。查看 `build.commit` 获取编译时的 Git 提交，`build.dirty` 为 true 表示构建时工作树有改动，提交号不能完整描述源码。`build.sha256` 是 MCP 启动时读取的程序文件摘要，可与同平台解包后的可执行文件比对。压缩包有独立的校验和。

旧版可能没有 `build`，新版本中无法取得的字段为 `null`。此时按未知处理。探测信息仅用于诊断，仍需独立核对安装来源和项目许可。

启用[独立 Core](CLI.md#管理独立-core)后，顶层 build 仍指 MCP 适配器。查看 `core.active` 和 `core.build` 分别确认选中和运行中的 Core。未运行时没有运行构建。旧会话能沿用兼容工具，客户端刷新新增工具的时机取决于宿主。下文的客户端重启和安装确认步骤用于插件本身。

## 选择安装方式

| 已有文件 | 需要的工具 | 从哪里开始 |
| --- | --- | --- |
| 源码 | uv、Python 3.12.12、Go 1.26 | 在仓库根目录运行 `uv sync` 创建 `.venv`（仅在本机已有 3.12.12 且缓存可用时离线），再用项目解释器构建 |
| 带 `RelayFinch.cmd` 的 Windows x64 插件包 | 无需另装 Python | [双击安装](#Windows-双击安装) |
| Linux 或没有该入口的旧版预编译包 | 宿主 Python 3.12 标准库 | 在解压目录运行 `prepare` 命令 |
| 已为本机和当前 `CODEX_HOME` 准备好的插件市场 | 无需编译工具 | [直接安装](#安装插件)，使用已有市场目录 |

源码仓库的开发、构建和测试使用 `uv sync` 创建的 `.venv`（Python 3.12.12；新克隆无解释器时先运行 `uv sync`，仅在本机已有 3.12.12 且缓存可用时离线）；仓库 wrapper 只运行这个项目解释器，不回退宿主 Python。`.venv/` 被 Git 忽略，清理源码工作树前请先检查并决定是否保留，工具不会自动删除。面向安装的 `build_plugin.py prepare` 与 `scripts/recover.py` 是独立标准库入口，可直接使用宿主 Python 3.12，不需要项目 `.venv`。Windows 发布包内的 `RelayFinch.cmd` 使用包内 CPython 嵌入运行时，与开发 `.venv` 和宿主 Python 分离。

默认包只有环境检查和任务查询两个工具。如果还要创建任务或运行显式离线诊断，请在下面选定的构建或 `prepare` 命令末尾加上 `--dispatch`。委派包共注册七个工具。安装委派包后仍需[为项目授权](#项目授权)才能派发任务。

委派包会请求客户端将 `OPENCODE_API_KEY` 传给本地 MCP 进程。请在执行主机上安全配置该环境变量，确保启动 Codex 的进程能读取它。不要把密钥写进命令参数、项目文件、聊天或日志。

## Windows 双击安装

1. 从可信发布页下载以 `windows-amd64-plugin.zip` 结尾的包，核对发布页的 SHA256SUMS，完整解压到独立目录。保留解压目录，确认和回退仍会用到。包内 CPython 嵌入运行时只供安装器使用，不需要也不应替换为开发 `.venv`。
2. 等待任务结束，退出使用该插件的客户端。双击 `RelayFinch.cmd`，核对当前用户的 Codex 目录、已有版本、目标版本和 Codex 程序路径。检测到冲突时，先退出菜单，在解压目录的终端运行 `.\RelayFinch.cmd --codex "C:\Tools\codex.exe"`，把示例换成可信原生程序的实际路径。
3. 选 1 安装查询版，选 2 安装委派版。升级时也要选定模式。核对选项后输入 `YES`。如果已有手工安装且没有稳定备份，先选 4 接管可信的本机市场，按下一步确认，再回来升级。安装不会自动授权项目、启用 Hook 或关闭客户端。
4. **待确认**表示还没有更新稳定备份。重新打开目标项目并新建 Codex 会话，将安装器显示的请求发给 Codex。由它调用 `relayfinch_probe`，在该项目目录把真实结果通过 UTF-8 标准输入交给安装器的 `confirm` 命令。无需手工保存 JSON。检查确认结果，重新打开菜单或选 5 刷新，核对 stable 版本和模式，确认 pending 为空。
5. 如果安装中断或新会话确认失败，先检查状态。退出相关客户端后选 3 回到最近确认的版本。首次安装未确认时会撤销安装，接管未确认时会保留原安装。已确认后稳定备份会更新到刚确认的版本。

这个入口不需要管理员权限，也不需要修改系统 PATH 或 PowerShell 执行策略。检查不到原生 CLI 时先确认 Codex Desktop 已安装。若菜单显示包损坏，重新取得可信发布包，不要修改校验值。使用这一入口时可跳过下面的手工准备和安装步骤。

## 准备本地插件市场

选择与本机匹配的命令。市场目录必须是尚不存在的可信路径，放在工作区和发行包之外。安装时使用的 `CODEX_HOME` 必须与准备时一致。直接安装 `market` 模板或省略源码构建的 `--cache-home` 可能导致插件无法启动。

从源码构建前先按[开发环境](../development/ENVIRONMENT.md)在仓库根目录运行 `uv sync`；新克隆尚无项目解释器时先同步，仅在本机已有 Python 3.12.12 且 uv 缓存可用时才用 `uv sync --offline --no-python-downloads`。源码构建使用项目 `.venv` 解释器；预编译包中的 `prepare` 和独立恢复脚本只需宿主 Python 3.12 标准库，不依赖 `.venv`。

### Windows（PowerShell 7）

```powershell
$targetHome = if ($env:CODEX_HOME) { $env:CODEX_HOME } else { Join-Path $HOME '.codex' }
$manifest = if (Test-Path plugin/plugin.json) { 'plugin/plugin.json' } else { 'BUILD.json' }
$version = (Get-Content -Raw $manifest | ConvertFrom-Json).version
$market = Join-Path $HOME "relayfinch-local-$version"
```

从源码构建时，在仓库根目录运行

```powershell
./.venv/Scripts/python.exe -I -B build_plugin.py windows $market --cache-home $targetHome
```

如果使用预编译包，在解压目录用宿主 Python 3.12 运行

```powershell
python -I -B build_plugin.py prepare $market --cache-home $targetHome
```

### Linux

```sh
targetHome="${CODEX_HOME:-$HOME/.codex}"
version=$(python3 -I -B -c 'import json, pathlib; p=pathlib.Path("plugin/plugin.json"); print(json.load(open(p if p.exists() else "BUILD.json"))["version"])')
market="$HOME/relayfinch-local-$version"
```

从源码构建时，在仓库根目录运行

```sh
.venv/bin/python -I -B build_plugin.py linux "$market" --cache-home "$targetHome"
```

如果使用预编译包，请在解压时保留 `bin/relayfinch` 的执行权限，用宿主 Python 3.12 运行

```sh
python3 -I -B build_plugin.py prepare "$market" --cache-home "$targetHome"
```

## 独立安装和回滚

安装和恢复入口在源码仓库根目录运行，也可在仅有发行文件、没有项目 `.venv` 的目录中用宿主 Python 3.12 标准库运行；Windows 插件包内的 `RelayFinch.cmd` 则使用包内嵌入运行时。Linux 将下文的 `python` 换成 `python3`；源码仓库的开发 wrapper 固定使用项目 `.venv`。先按上文准备**可信、已绑定本机**的市场。自检会执行其中的程序。退出正在使用插件的客户端，等待任务结束，操作期间不要新建任务。仅管理当前用户和当前 CODEX_HOME 下的 relayfinch-local，不会授权项目或启用 Hook。

先运行 `python -I -B scripts/recover.py status`。若已有手动安装但尚无 stable，用 `python -I -B scripts/recover.py adopt "$market" --yes` 备份当前启用的本机市场，并按下文在新会话确认。这里的 `$market` 必须指向原市场。首次安装可跳过接管。

将 `$market` 指向新市场。核对来源、目标路径和是否包含委派功能后，明确同意安装才执行以下命令。

```sh
python -I -B scripts/recover.py install "$market" --yes
```

工具检查任务占用、账本格式、平台和启动路径，在临时 Home 做离线自检。自检失败保留原安装。切换失败时尝试恢复 stable。成功后 pending.ready 为 true，仍需确认。

重新打开目标项目，在**新的 Codex 会话**调用 `relayfinch_probe`，核对主机、用户、目录、版本和 dispatch_tools。把返回的 JSON 对象保存到工作区外的私有文件，在该会话的项目根目录让 Codex 执行 `python -I -B scripts/recover.py confirm "/path/to/probe.json"`（替换为实际路径，需有 CODEX_THREAD_ID）。确认后 stable 更新为当前版本，之后回滚将恢复这个版本。不要提交探测文件。

中断、缓存损坏或探测异常时，先看 status。运行 `python -I -B scripts/recover.py rollback --yes` 恢复最近确认的版本。首次安装未确认时撤销安装，首次接管未确认时仅取消接管。重新打开客户端并探测。备份损坏时停止切换，从可信来源重新核对文件。

脚本和市场副本位于 CODEX_HOME 下的 `relayfinch-recovery/<slot>/`。未设置 CODEX_HOME 时使用用户目录的 `.codex`。源码入口不可用时，从 `relayfinch-recovery/state.json` 查 stable.slot 和 stable.tool，核对备份脚本的 SHA-256 后，用该目录的 `recover.py` 替换上述脚本路径。保留备份目录，工具不会自动清理旧副本。

## 安装插件

检查市场目录下的 `plugins/relayfinch/.mcp.json`。其中的 `command` 应指向目标 `CODEX_HOME` 下的插件缓存，参数应为 `mcp` 或 `mcp --dispatch`。如果已有本机市场，请先将 `$market` 设为该目录的绝对路径。

确认来源可信后，在同一终端执行以下命令，或在客户端添加该本地市场并安装 `relayfinch`。Windows 上如果终端找不到 `codex` 命令，可直接在客户端安装。RelayFinch [自动查找原生 CLI](CLI.md#构建与安装) 不会修改终端的 `PATH`。

```sh
codex plugin marketplace add "$market"
codex plugin add relayfinch@relayfinch-local
```

在 Codex 中打开目标项目，试着询问：

> 请调用 relayfinch_probe，列出执行主机、用户、项目目录和可用的委派权限。

核对 `host`、`uid` 和 `workspace`。如果显示的是本机而项目在远端，请停止操作。默认包返回 `dispatch_tools=false`，此时已可[查询任务](GUIDE.md#查询和中断)。仅需查询时，安装到此完成。

每个新的客户端会话都应先调用 `relayfinch_probe`，核对实际 `workspace`、`version` 和项目授权。同一实际目录的新会话可以沿用有效的项目许可，但 `relayfinch_status` 只能看到当前会话线程自己的任务；要查看先前任务，请回到原会话（见[常见问题](GUIDE.md#常见问题)）。许可键包含精确目录，因此另一个 Git worktree 需要单独授权，本身不会显示为 `self_check=stale`；未启用独立 Core 时，同一目录的程序或构建变化会显示 `self_check=stale`。受管理的 Core 更新沿用已核验的有效许可。许可不会自动授予或续期，请先核对再按需授权。

`relayfinch_probe` 和 `preflight` 会区分项目配置冲突与并发：`project_changed`/`self_check` 反映程序、构建或资源配置变化，`project_configuration_blocked` 表示仓库内 `.codex` 配置阻断；`active_tasks`、`workspace_active`、`workspace_write_active`、`scope_active` 在可读账本时给出活动任务计数，`capacity_full` 表示已达并发上限。字段缺失时按未知处理。预检还单列 Go、gofmt、Python、uv 以及 Go 模块缓存、uv 缓存与 uv Python 目录的就绪状态；其中 Python 只检查当前工作树的项目 `.venv` 解释器，不回退宿主 PATH/AppData，不自动沿用其他工作树许可。

使用 `relayfinch_status` 按 `task_id` 或 `request_id` 查询详情时，`untrusted_summary` 返回新交付的完整摘要。旧账本中已截短的摘要不会自动补全。摘要来自模型，评审前请核对实际改动与执行证据。

详情查询默认返回完整 `evidence`。仅查看常规进度时可设 `compact=true`，此时只省略 `evidence`，不截短 `untrusted_summary`、`usage`、`execution_summary`、时间戳或事件字段。诊断、评审和验收必须使用完整详情（省略 `compact` 或设为 `false`）。列表查询不受 `compact` 影响。

### 开发任务的时间和用量

从 0.2.1 起，`develop` 默认使用 `max` 推理等级，`explore` 保持 `low`。高推理等级可能增加用量和等待时间。派发前请说明已确定的设计、允许修改的文件、验收命令和禁止操作。开发模板建议尽量在两分钟、八条探索命令内开始安全修改，避免重复读取，遇到两次同类失败后换方法或报告阻塞。这些是模型指引，程序不会按命令数强制终止。

Worker 在私有 `CODEX_HOME` 中加载受控的 `deepseek-v4.1-flash` 模型目录：声明 1,048,576 的上下文和最大窗口、95% 有效窗口（Codex 报告 996,147）及 10,000 token 截断预算；仅 `workspace-write` 任务提供原生 `apply_patch` 工具。目录支持 `none`、`low`、`high`、`max` 四档，默认推理档位为 `high`，仅作为模型目录默认值；任务模板不随之改变，`develop` 仍默认 `max`，`explore` 仍默认 `low`。这些是客户端声明，OpenCode Go 服务端的实际上下文上限未实测，仍可能提前截断或拒绝请求。

两个模板默认从任务创建起计时 30 分钟（1800 秒）。`develop` 可显式选择 `timeout_seconds` 为 1800 或 3600（CLI 为 `--timeout-seconds`/`--timeout`），仅对本次任务生效，不修改全局设置；`explore` 不支持显式时限，非法值拒绝且不创建任务。`relayfinch_send` 不继承父任务时限，省略时回到默认 1800 秒。相同内容和时限才幂等去重，同一请求改变时限会返回冲突；旧请求的默认去重保持兼容。对于已确认且仍在运行的开发任务，监督进程会尝试在剩余 5 分钟时要求停止扩展范围，在剩余 2 分钟时要求停止工具调用并立即交付。提醒使用原回合，可能消耗额度。它不会启动新任务、提高权限或延长截止时间。

到期仍会请求中断，默认最多再等待 10 秒让进程停止。收到 `interrupted` 或部分交付时，请检查实际差异、退出码和未完成项。提醒无法保证模型及时交付。

### 如何解读执行证据

按 `task_id` 或 `request_id` 查询详情时，才返回 `execution_summary`、`first_write_seconds`、`phase_timing`、`wrap_up_stage` 和 `evidence`。列表查询不返回这些详情字段。旧任务和上游未提供的数据可能缺少部分字段。

排查耗时时，先看 `phase_timing.complete`。为真表示从监督进程接管新任务到收到回合结束的观测完整。任务是否成功仍看 `state`。运行中、断线或事件缺失时可能为假，此时只能分析已记录部分。精简详情也保留计时。

| 毫秒字段 | 观测范围 |
|---|---|
| `startup_ms` | 监督进程接管后到发出回合请求前，包括准备环境与连接 |
| `send_ms` | 发出请求到首次确认回合开始 |
| `tool_ms` | 命令、文件变更或 MCP 工具处于活动状态的时间，并行部分只计一次 |
| `reasoning_ms` | 有推理事件标记且没有上述工具活动的时间 |
| `unattributed_ms` | 回合内其余时间，包括缺少活动标记的等待 |

五项之和为 `observed_ms`，不含接管前排队与结束后清理。`gap_start_ms` 是从接管起算的最长观测间隔起点，`longest_gap_ms` 为其长度，`gap_phase` 标注该间隔所在阶段。间隔已经计入上述五项。例如 `unattributed` 阶段出现 210 秒间隔，只能确认这期间未观察到新的计时边界。模型服务端推理、网络等待和本地处理无法据此拆分。命令本身的执行耗时另见 `evidence`。

`execution_summary` 仅在详情中提供：

| 字段 | 语义 |
|---|---|
| `commands` | `commandExecution` 证据条数 |
| `succeeded` | 状态为 `completed` 且已知退出码为 0 的命令数 |
| `failed` | 状态为 `failed` 或已知退出码非 0 的命令数；退出码未知且未失败的命令不计入成功或失败 |
| `file_changes` | 原生 `fileChange` 事件数，加上证据中已知且大于 0 的 Shell 批次变更文件数 |

该汇总固定只有这四个字段。未知、跳过或旧证据省略的 Shell 计数在汇总中均按 0 计入，旧记录无需迁移；因此汇总值为 0 时，无法区分“比较确认无变更”和“未获得有效计数”。

Shell 变更检测只对 `develop` 且权限为 `workspace-write` 的任务生效。监督进程在命令批次开始和结束时，在内存中有界遍历工作区并比较普通文件的相对路径、大小和修改时间，按新增、删除或变化的文件数计数；不比较文件内容。

- 原生 `fileChange` 每个事件计 1，表示事件数而非事件包含的文件数。并发 Shell 命令共享一个批次，只在最后一条活动命令完成且比较有效时汇总一次，并把计数（包括 0）记到该命令证据上；此前完成的命令不携带该批次结果。
- 只有完整、无重叠、无错配且开始与结束快照均成功的批次比较才产生已知计数。禁用检测、只读或 `explore` 任务、快照缺失或失败、命令完成事件缺失或错配、与原生 `fileChange` 重叠、并发批次中非最后完成的命令，其 `file_changes` 均省略并视为未知；原生事件仍单独计数。
- 已知 `0` 只表示在上述采样范围内未发现受跟踪的变化，不保证没有写入。快照最多 4096 项、深度 64、耗时预算 100 毫秒；跳过 `.git`、`.relayfinch-tmp-*`、符号链接及常见大目录（如 `node_modules`、`vendor`、`dist`、`build`、`target`、`.cache`）。超出限制、读取失败、批次外变化，以及大小和修改时间均未变化的内容修改可能漏计。

`first_write_seconds` 是任务创建到监督进程首次观察到变更证据的秒数，不是实际写入发生时间。原生事件以完成的 `fileChange` 计；Shell 以已知正数的命令批次完成时计，命令失败但已检测到变更也会记录。已知为 0 的批次、省略或未知的计数以及旧证据不会触发该值，并发批次记到批次结束时；一旦记录便不再覆盖。

| 字段 | 读法 |
|---|---|
| `wrap_up_stage` | 已处理的提醒阶段，1 为收尾，2 为立即交付。安全检查可能阻止发送，阶段值不表示模型已收到 |
| `evidence[].elapsed_seconds` / `elapsed_ms` | 事件完成时距任务创建的秒数 / 上游报告的单条命令耗时（毫秒） |
| `evidence[].file_changes` | 该条 Shell 命令批次比较得到的变更文件数；已知为 0 时持久化整数 `0`，检测到变更时为正数（命令失败也可能有值），未知或跳过时省略；旧任务可能没有该字段 |
| `command_kind` / `error_class` | 命令类别和失败线索，属于启发式判断，需结合退出码核对 |
| `command_fingerprint` | 同一任务连续连接内可对比相同命令，重连后可能变化 |
| `output_bytes` | 上游返回的汇总输出字节数，可能已截断 |
| `usage_at_event` | 该事件发生时最近一次已知累计 token 数，可能滞后，不可逐项相加 |

排查失败时，Windows 提示从 Microsoft Store 安装 Python（通常是宿主命令尝试启动 Python）会归入 `tool_missing`；仓库开发 wrapper 缺少项目解释器时会直接提示先运行 `uv sync`（仅在本机已有 3.12.12 且缓存可用时离线），不扫描商店别名。禁用登录 Shell 的提示归入 `shell_disabled`，要求 UTF-8 补丁参数的提示归入 `invalid_patch_argument`。这些线索提示先检查工具启动和调用方式。Go 的 `--- FAIL:` 仍归入 `test_failed`。没有匹配线索时为 `unknown`。成功命令不标记错误类别。

Shell 快照只存在于监督进程内存，不写入账本；写入检测证据只保存脱敏的命令指纹、类别、耗时和文件数（包括已知的 `0`）等字段，不保存工作区路径、文件内容、修改时间、命令正文、原始输出或补丁内容。任务摘要和模型可读取的项目内容仍需按授权范围管理。

### 在授权前检查 Worker 沙箱

使用包含 `relayfinch_self_check` 的委派包时，可以明确要求 Codex 调用该工具，参数为 `{}`。它拒绝所有额外参数。已安装的旧包如果没有列出该工具，请使用下方 CLI 自检。

工具在 MCP 所在主机上启动子进程，使用临时账本、模拟凭证、本机回环服务和原有 Worker 沙箱。它不需要密钥或项目许可，不读取正式账本，不自动授权，也不更新 `relayfinch_probe` 的 `self_check` 字段。

| 返回状态 | 退出码 | 如何处理 |
|---|---|---|
| `passed` | 0 | 两个模板都通过，可继续核对授权范围 |
| `boundary_failed` | 2 | 保持委派关闭，查看 `checks` 中两个模板的写入和回环检查结果 |
| `runtime_error` | 1 | 保持委派关闭，检查原生 CLI、运行身份和目录权限 |

同一 MCP 进程已有自检运行时会返回 `self_check_busy`。取消或超过约 150 秒会停止自检。工具报错或未收到结果时，请勿认定通过。

## 项目授权

**授权后，Codex 可以在许可范围内将任务交给 OpenCode Go 的 `deepseek-v4.1-flash`。** 任务说明、模型读取的工作区内容和命令结果都可能外发。只读任务也会消耗额度，写入限制无法隔离所有读取。无法隔离敏感资料时，请勿授权。

请在终端切换到要授权的项目根目录。沿用准备市场时的终端，或先将 `targetHome` 设为实际的 Codex 配置目录，将 `version` 设为已安装的版本号（不含 v）。

**Windows**

```powershell
$relayfinch = Join-Path $targetHome "plugins/cache/relayfinch-local/relayfinch/$version/bin/relayfinch.exe"
& $relayfinch self-check
```

**Linux**

```sh
relayfinch="$targetHome/plugins/cache/relayfinch-local/relayfinch/$version/bin/relayfinch"
"$relayfinch" self-check
```

`self-check` 用临时账本、模拟凭证和本机回环服务检查读写边界及合成任务的交付结果，不授予权限。退出码 `0` 表示通过，`1` 表示本地运行错误（包括合成交付无效），`2` 表示权限边界检查失败。失败时请保持委派关闭。

自检通过后，按需要**只选一条**。授权命令会再做一次自检，通过后才保存许可。

| 允许的操作 | PowerShell | Linux shell |
| --- | --- | --- |
| 只读探索 | `& $relayfinch project-authorize read-only confirm-opencode-go` | `"$relayfinch" project-authorize read-only confirm-opencode-go` |
| 探索和工作区写入 | `& $relayfinch project-authorize workspace-write confirm-opencode-go` | `"$relayfinch" project-authorize workspace-write confirm-opencode-go` |

再次调用 `relayfinch_probe`，确认 `project_permission` 与选择一致、`self_check=passed`、`project_changed=false`、`project_configuration_blocked=false` 且 `dispatch_enabled=true`。就绪诊断中的未知项或并发冲突须先核实。现在可以[试一次只读探索](GUIDE.md#从查询到修改)。

许可绑定主机、系统用户、实际目录、供应商、模型和数据范围。同目录的新会话可以沿用许可。更换工作树、更新 CLI、插件或资源配置后，请重新核对。版本或程序变化会使既有许可显示 `self_check=stale` 并阻止派发，不会自动续授；请重新调用 `relayfinch_probe`，并按需再次运行授权命令。

要撤销许可，在原目录执行 `& $relayfinch project-revoke` 或 `"$relayfinch" project-revoke`。撤销只阻止后续派发。要停止运行中的任务，请另行请求中断。

## 无法创建任务

| `relayfinch_probe` 的结果 | 处理方法 |
| --- | --- |
| `dispatch_tools=false` | 当前安装的是查询包。按下文的切换步骤换成带 `--dispatch` 的包 |
| `cli_on_path=false` 或 `missing_codex` | 检查[原生 CLI 查找路径](CLI.md#构建与安装)。Windows 上可把可信的 `codex.exe` 所在目录加入当前终端的 `PATH` 后重试 |
| 委派包中 `key_present=false` | 检查客户端是否把执行主机的凭证传给插件。无需显示密钥内容 |
| 缺少 `project_permission` 或 `self_check=stale` | 核对目录、版本和自检结果，再决定是否重新授权 |
| `paused=true` | 检查是否已全局停用或因供应商错误暂停 |
| `socket_length_ok=false` | 检查用户目录下的套接字路径长度 |

项目配置或 Hook 可能影响任务隔离时，程序也会拒绝执行；`project_configuration_blocked` 与并发（当前会话、同工作树活动任务与写入任务）分别报告，无法查询时显示 `unknown`。请检查项目配置，避免删除用户设置或放宽权限。探测通过后，预算、活跃任务数和供应商额度仍可能限制新任务。

## 完成通知

通知可选。先运行 `& $relayfinch plugin-hooks plan` 查看配置，确认后运行 `& $relayfinch plugin-hooks apply`，再在客户端审阅并信任 Hook。Linux shell 请将 `& $relayfinch` 换成 `"$relayfinch"`。

`PostToolUse` 异步跟踪任务，`UserPromptSubmit` 在后续请求时补充提示。Hook 可选，`hook_timeout_seconds` 默认 1920 秒，兼容默认 1800 秒任务；显式 3600 秒任务可能超过 Hook 等待窗口。通知不会恢复任务、确认事件或唤醒已结束的回合。未启用 Hook 或未收到提示时，在原会话用 `relayfinch_status` 按任务编号查询。

## 升级、切换安装包或卸载

默认包和委派包共用插件名和版本号。切换时请先卸载，以免客户端沿用缓存。

1. 核对运行中的任务，等待完成或请求中断。按需撤销各项目的许可。
2. 如果启用了通知，运行 `& $relayfinch plugin-hooks restore`（Linux 为 `"$relayfinch" plugin-hooks restore`）。配置被手动修改过时，工具会拒绝覆盖，请先比较差异。
3. 在客户端卸载插件，或执行 `codex plugin remove relayfinch@relayfinch-local`。如需更换来源，在客户端移除原市场。
4. 如需升级或回退，使用可信版本在新目录准备市场，再安装并核对权限。

卸载保留 `~/.relayfinch` 中的历史记录、已有旧独立 Skill（含本地修改和备份）以及无关 Skill 和文件，不会迁移或删除旧 CLI 安装。独立 CLI Skill 已停止分发；新使用方式请直接解压运行 CLI，或使用本插件自带的 Skill。请避免同时启用旧独立 Skill 和插件触发器。

## 调试任务

`relayfinch_run` 和 `relayfinch_send` 可按次指定 `debug`。默认 off，basic 记录摘要，full 另记有界时间线、逐请求样本、文件标识和操作明细。仅在用户明确同意本次详细采集后传 `debug: "full"` 和 `confirm_debug: true`。续派不继承，原请求改变模式会冲突。按任务查询 `relayfinch_status` 可见已启用模式和存储失败标志。用相同版本的 [CLI 查看、导出或清理](CLI.md#调试单次-worker-任务)；`debug-report` 的 `report` 汇总首写、输出、重复读取、失败和用量，并保留事件序号供导出回查，无需再调用模型。
