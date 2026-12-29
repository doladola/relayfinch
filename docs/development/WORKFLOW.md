# 从 Issue 到 PR

在源码仓库中可请求「用 $relayfinch-dev 设计开发 Issue #10」。[开发 Skill](../../.agents/skills/relayfinch-dev/SKILL.md) 随源码提供，无需安装插件。未发现 Skill 时直接读取该文件。启动时说明范围，合并和安装由维护者决定，正式发布另需明确授权。

等待 CI 时，[等待脚本](../../scripts/wait_ci.py) 使用已登录的 gh，最多等待 40 分钟，输出提交、状态和运行链接。仅退出 0 表示指定运行及两个原生作业成功。它不判断合并权限或发布资格。没有 gh 时依赖 Actions 通知，恢复后重新核对当前提交。

先查找现有 Issue。新需求在 GitHub 选择功能、缺陷或重构表单，写清背景、范围、非目标、验收标准、测试和依赖。一次只处理一个 Issue，其他需求另开。表单和 PR 模板随合并到默认分支生效。

## 开始

中断后先按[跨会话恢复](RESUME.md)核对现有工作树、远端和未确认操作，再决定是否需要重新开始。

在普通克隆的仓库根目录使用 PowerShell 7、Git 和已登录的 GitHub CLI。origin 指向 github.com 上同一仓库的 SSH 或 HTTPS 地址，主分支为 main。示例编号 101 和名称需按实际任务替换。

```powershell
git status --short --branch
git worktree list
gh auth status
gh issue view 101
./scripts/issue-start.ps1 101 -Type feat -Slug task-scheduler
```

[开始脚本](../../scripts/issue-start.ps1)检查开放的 Issue、已有分支和目录，从 origin/main 创建 feat/101-task-scheduler。缺陷用 fix，重构用 refactor。省略参数时为 feat/101-issue。进入输出的目录，按[独立开发环境](ENVIRONMENT.md)选择工作树父目录，任务目录名为 RelayFinch-101；进入每个新工作树后先在根目录运行 `uv sync` 创建自己的 `.venv`；新克隆尚无项目解释器时也先运行 `uv sync`，仅在本机已有 Python 3.12.12 且 uv 缓存已就绪时才用 `uv sync --offline --no-python-downloads`。已有任务用 git worktree list 找回原目录。不同工作树不共享未提交文件，也不要复制私有配置或授权。

再次运行 `./scripts/issue-start.ps1 101` 会返回唯一匹配的关联工作树，包括自定义目录。复用不拉取、不切换分支、不清理未提交文件。显式指定的类型或名称必须匹配。分支不唯一、未检出或工作树校验失败时停止，用 `git worktree list` 核对。

## 进入任务工作树后先预检

在任务工作树根目录执行第一条命令。Linux 使用 `.venv/bin/python -I -B scripts/dev.py preflight 101`。

```powershell
./scripts/dev.ps1 preflight 101
./scripts/dev.ps1 preflight 101 --probe ../probe.json
```

默认只读检查分支和工作树、会话摘要、工具可发现性与目录写权限。编号不匹配、主克隆或分离 HEAD 会返回错误。writable 只是操作系统提示，不能证明沙箱或 Git 元数据允许写入。缺少 gh 可用 GitHub 连接器，缺少 Go 或 Codex 会影响相应测试。没有 CODEX_THREAD_ID 时仍可独立开发。预检的 `readiness` 另行列出工具与离线缓存状态，不改变 `doctor` 的发现规则。

预检以命令的当前目录为准。同一分支被多个工作树检出时，启动、预检和清理都会拒绝继续。先用 `git worktree list` 核实各目录中的工作。

第二条可选。将当前会话在该目录刚获得的 relayfinch_probe 结构化结果保存在仓库外，按实际路径替换示例。预检用本机主机名、系统用户、当前会话和工作树核对作用域。只有探测显示委派工具、CLI、密钥和套接字路径可用，自检通过、未暂停、派发启用且许可明确时才列出 delegated，并显示 read-only 或 workspace-write。身份不可用、探测损坏、超过 64 KiB 或不匹配时继续 independent。文件由操作者提供，无法证明真实性或时效。预检不发起委派、不续授，实际操作仍受服务端检查和用户授权约束。

`readiness` 将目录与身份、项目许可与程序变化、自检、凭证、暂停、冲突、派发和工具分列。项目配置冲突（项目内 `.codex` 配置造成的阻断）与并发（当前会话、同工作树活动任务与写入任务）分别报告；探测未提供、账本不可读或无法判断时显式记为 `unknown`，不猜测为无冲突。`tools` 核对派发、Codex、套接字、Git、gh、Go、gofmt、Python 与 uv，其中 Python 仅检查项目 `.venv` 解释器，不回退到宿主 PATH、WindowsApps 或 AppData；`offline` 核对 Go 模块缓存、uv 缓存和 uv Python 目录是否存在。只反映预检进程的发现结果，不能证明 Worker 可执行、缓存完整或可写。派发后用[离线测试入口](TESTING.md)复验。新工作树不得自动复用其他目录的项目许可。身份、冲突或工具未知项须在交接中单列。

需要留档时显式记录启动或中途事件。仅在用户实际批准后使用 approved。拒绝或阻塞后先停止受影响的操作。

```powershell
./scripts/dev.ps1 preflight 101 --event start --reason workspace
./scripts/dev.ps1 preflight 101 --event requested --reason git
./scripts/dev.ps1 preflight 101 --event approved --reason git
./scripts/dev.ps1 preflight 101 --event blocked --reason ci
```

另有 denied 和 resolved。原因可选 workspace、dependency、git、network、delegation、ci、state、installation、review 或 release。写入需要会话 ID 和[本机目录](ENVIRONMENT.md)写权限。每次在 local 下的 state/iterations 创建独立 JSON，包含时间、会话摘要、Issue、分支、提交、目录摘要和事件类别。记录仅供回顾，不存原始会话 ID、探测原文或审批文本，不影响后续权限。无法写入时在交付说明中记录阻塞。

### 回顾一次迭代

需要统计时，在 Issue 工作树生成一个迭代编号。跨会话继续时沿用原编号，另一次迭代重新生成。记录沿用预检的会话和本地写入要求。检查每次记录的 `recorded`，保留编号供交接。

```powershell
$iteration = [guid]::NewGuid().ToString('N')
./scripts/dev.ps1 preflight 101 --iteration-id $iteration --event start --reason workspace
```

实际发生的人工申请、批准、拒绝、阻塞、解除分别用 `requested`、`approved`、`denied`、`blocked`、`resolved` 记录，带同一 `--iteration-id` 和对应原因。自动放行不能计作人工批准。仅在获准记录实测用量时使用 `--event usage --source relayfinch --tokens N`，将 N 换成这次新增的实测 Token 数，另加原因和迭代编号。来源可选 `relayfinch` 或 `codex`。不同来源有重叠时不能相加。每次写入生成新事件，回执不明先核对，重复录入累计值会多算。

```powershell
./scripts/dev.ps1 preflight 101 --iteration-id $iteration --event finish --reason review
./scripts/dev.ps1 metrics 101 --iteration-id $iteration
```

也可直接运行 `.venv/bin/python -I -B scripts/dev.py metrics 101 --iteration-id $iteration`（Windows 用 `.venv/Scripts/python.exe` 或 `./scripts/worker-test.ps1 python`）。查询只读，按仓库、Issue、工作树、分支和迭代汇总，跨提交和会话，忽略未标记的旧记录。同一事件 ID 只计一次，内容冲突则整组舍弃并计入 `conflicting_ids`。只统计已记录的事件和阻塞原因。仅有一对有效且顺序正确的起止时间时，`wall_seconds` 给出包含等待的经过秒数。耗时或分来源用量未知时显示 `null`，实测零保留为 0。用量范围 `recorded_events_only` 仅含显式录入值，工具不会读取模型账本或核实计量来源。

## 单次委派自举

先让一个 Worker 在真实 Issue 中承担主要实现和测试。从 `issue-start.ps1` 创建或复用唯一工作树并完成预检后，把可独立验收的整单（实现、定向测试与必要文档）交给一个 Worker；沿用一个 Issue、一个工作树、一个 PR。用 [可验证交付](ARCHITECTURE.md#可验证交付)划定最小行为单元。主控不必先写出解法，不额外搭建常驻环境。

### 选择执行方式

1. 先核对用户是否允许委派、外发范围和额度使用。只读探索也会将说明、读取的项目内容和命令结果发送到 OpenCode Go。仓库约定、历史许可和预检结果都不能替代本次授权。用户限定直接开发时遵从。
2. 在目标工作树核对本会话的 relayfinch_probe，检查主机、用户、目录和会话作用域，按上节检查工具、凭证可见性、自检及派发状态。区分项目配置冲突与并发，无法查询的项看 `readiness.unknown`；explore 限只读，develop 要求 workspace-write。新工作树不能沿用其他目录的许可。不得自动授权、启用 Hook、调用付费模型或绕过拒绝。详见[项目授权](../user/PLUGIN.md#项目授权)。
3. 符合条件时优先委派。对微小改动、无法外发的材料或插件故障，尚未派发即可直接走[独立开发入口](ENVIRONMENT.md)，不修改主控配置。用户只允许特定执行方式时，报告具体阻塞并保留现场。
4. 单次任务默认时限 1800 秒（30 分钟）。仅 `develop`（workspace-write）支持显式 `timeout_seconds`/`--timeout-seconds` 为 1800 或 3600 秒，不修改全局设置；`relayfinch_send` 不继承父任务时限，省略时回到默认值。同一 request_id 只有内容和时限一致才幂等去重，旧请求的默认摘要保持兼容；改变时限、非法值或给 explore 附加时限必须拒绝且不创建任务，防止重放旧请求绕过验证。

### 派发和复验

- 主控先用 relayfinch_status 核对当前任务和未读结果。无冲突时用新 request_id 调用 relayfinch_run。用几句话写清目标、允许范围、禁止操作、预期行为和测试。Worker 自行定位、实现、测试和修复，交付差异、验证命令、退出码与剩余问题。提交、推送和 PR 留给主控。
- 只在歧义改变验收结果、需要扩大权限或无法继续时集中提问，说明已核实内容和需要的决定。收到 accepted 只表示受理。等待期间主控只做不冲突的工作，利用通知或阶段性查询收取结果，不让模型反复轮询。
- 失联时按原作用域和原 request_id 查账，见[恢复说明](RESUME.md)。状态不明时不能换编号重发或并发接管。缺失回执保持不确定和恢复语义，不把无 Turn 当作已中断。先确认 Worker 已停止并检查残留进程、文件差异和外部副作用，再保留有效改动继续。无法确认时只处理不冲突的工作。
- 主控用 task_id 读取完整详情，核对实际差异、测试覆盖和命令退出码，独立复跑关键用例。区分环境阻塞和断言失败。对已结束的任务按匹配的 task_id、event_id 用 relayfinch_review 记录 pass、fail 或 takeover。确需澄清或修正时，在许可范围内用 relayfinch_send 续接最新已结束的父任务，使用新请求编号，遵守返工上限。详见[任务操作](../user/GUIDE.md)。
- 失败回退：未派发时直接独立开发；权限、环境或工具缺失时报告阻塞，不放宽权限、不改安装或切换供应商；连续两次等价修复仍失败时保留证据、记录 takeover 并由允许的主控接管；回执不明时先对账再决定续派或接管。
- 开发任务在剩余 5 分钟和 2 分钟时尝试原回合提醒，提前结束不发提醒，到期请求中断并保留恢复语义。Hook 可选，`hook_timeout_seconds` 默认 1920 秒，兼容默认 1800 秒任务；未启用、未信任或未收到通知时在原会话用 `relayfinch_status` 按任务编号收取。显式 3600 秒任务可能超过 Hook 等待窗口，且 Hook 不确认事件、不恢复任务、不唤醒已结束回合。

### 首次试点与反馈

以 [#22](https://github.com/doladola/relayfinch/issues/22) 为例，交给 Worker 修复 PR 提交和 CI 等待脚本及其回归测试。只用临时 Git 仓库和模拟 gh，不写真实远端。主控独立检查多字段参数是否完整、丢失回执后是否重复创建、错误提交是否可能被判成功。实际 PR 和 CI 按下节执行。

交接时简记 Worker 完成了什么、主控在哪一步接管及原因、哪些验证通过或受阻、最值得改进的一点。只有实际委派并有可核验的主要贡献，才算完成自举。仅探测、模拟执行或主控独立修复都要分开说明。对可复现的问题先查重，脱敏后按 Issue 流程记录，补上能暴露问题的回归用例。不要上传原始提示、私有账本或凭证。

临时项目许可须在最后一轮结束后按约定撤销，再用 probe 核实。仅撤销本轮新增且约定撤销的许可。Windows 沙箱用户可能与 MCP 用户不同，即使目录相同也会报身份不符。此时由实际运行 MCP 的用户核验原始 probe，不改写身份字段。建树后应在目标目录启动会话，已有干净的独立工作树可直接从最新 origin/main 建分支。工具和缓存可复用，外发、额度及项目许可需单独核对。

### 每轮 Review、复盘与查重

每次交付、返工、失败或接管后在原 Issue 或 PR 留下发现、影响、处置、复验结果和后续链接。当前验收缺口交原 Worker。独立缺陷或环境问题先查开放和已关闭的 Issue，再补充现有记录或另建关联单。证据须脱敏，未确认的问题注明下一次验证方法。

- 每轮开始和写入 `relayfinch_review` 前，按 Issue、分支、请求/任务编号、文件范围和失败现象查已有记录；重复项引用原编号并更新状态，不重复报告同一问题。
- Review 以实际差异、完整执行证据和命令退出码给出 pass、fail 或 takeover。保留未完成项、责任人和下一步；复验只跑受影响检查并记录退出码，环境阻塞和断言失败分开写。同样失败两次修复仍不通过时停止续派并记录 takeover 或阻塞。
- 复盘保留本轮决策依据、有效成果、无效尝试和回退原因，不把模型摘要或未验证的 delivery 当作通过。

### #48 指标口径

每轮迭代在事件、复盘和交接中按下表记录；缺失或无法核实单列为 `unknown`，不估算、不填 0：

| 指标 | 口径 |
| --- | --- |
| 耗时 | 首次有效成果耗时与完整交付耗时分别记录，包含等待和返工 |
| 首个有效成果 | 第一处可核验的代码、测试或文档成果及证据；占位写入不计 |
| 用量 | RelayFinch/Codex 实测 token 分别记录；来源重叠时不相加，未知单列 |
| 介入 | 人工澄清、决定、批准或接管次数及原因；自动放行不计 |
| 返工 | Review fail 与续派次数、原因及修复结果 |
| 接管 | 是否发生主控接管、接管点与原因 |
| CI | 对应提交的 Windows/Linux 检查和运行链接；未运行、失败、未知分列 |

### 可信模式（仅讨论，不实现）

若未来讨论“可信模式”或单次显式选择，必须由操作者在每次派发前主动选择并确认风险，展示目录、程序与配置指纹、可读写边界、预算和撤销方式；默认关闭且不跨工作树继承，不放宽现有权限、去重、预算、超时、Hook 与拒绝路径，主控仍需独立评审。当前版本不实现该开关，跨框架协议后置讨论，现有保护保持不变。

## 提交和评审

在任务工作树根目录按[测试指南](TESTING.md)验证，检查身份和敏感信息。普通改动保持版本不变。计划发布时先按[版本与发布流程](RELEASE.md)升版，提交后运行 `.venv/bin/python -I -B scripts/version.py`（Windows 用 `.venv/Scripts/python.exe`）。PR 脚本也只使用项目 `.venv` 的 Python 3.12.12 填写目标版本和范围；缺失时提示先运行 `uv sync`（仅在已缓存时离线），不回退 PATH。更新已有 PR 时同步修订描述。合并前更新 main 基线，核对最新版本检查和附件范围。合并不会发布。

按文件暂存，按实际结果填写下列示例。脚本不会自动暂存、提交或代跑产品测试。

```powershell
git var GIT_AUTHOR_IDENT
git diff
git add -- docs/development/README.md
git diff --cached --check
git diff --cached
git commit -m "docs: 补充调度说明 (#101)"
./scripts/issue-pr.ps1 101 -Summary '补充调度说明' -Tests 'Windows 下已核对相对链接' -Risk '仅文档，可回退该提交'
```

[PR 脚本](../../scripts/issue-pr.ps1)从干净的对应分支推送并向 main 创建带 Closes #101 的 PR。已有开放 PR 时推送新提交并保留原描述，按需手工更新验证结果。回执不明时先在 GitHub 按分支核对。等待 Windows、Linux 离线 CI 和人工审核，由维护者合并。

没有 gh 时可用 GitHub 网页或连接器核对 Issue、创建 PR。用 git fetch origin main 更新基线，手动创建同名分支和独立工作树，检查后用 git push -u origin feat/101-task-scheduler 推送。Codex 已分配的干净独立工作树也可直接从 origin/main 新建任务分支。

## 合并后清理

在主仓库根目录执行。先确认 PR 已合并、Issue 已关闭，并检查预览目录。

```powershell
git pull --ff-only origin main
./scripts/issue-cleanup.ps1 101 -WhatIf
./scripts/issue-cleanup.ps1 101
```

[清理脚本](../../scripts/issue-cleanup.ps1)只处理默认目录和本地分支。Issue 必须已关闭，同仓库已合并 PR 的源分支和头提交必须与本地一致。清理前停止并发写入。脚本在删除前再次检查路径、分支、提交和文件，遇到未提交或忽略的文件、assume-unchanged 或 skip-worktree 标记会停止。`.venv/` 被 Git 忽略，清理前先检查目标工作树的忽略文件（如 `git -C <工作树> status --ignored --short`），确认不再需要后手动移除 `.venv`；清理脚本遇到它只会停止并报告，不会自动删除。自定义目录通过原工作树管理工具清理。若压缩合并等原因导致 git branch -d 拒绝删除，保留分支并人工核对。远端分支按仓库设置处理。

## 离线回归

用 `./scripts/worker-test.ps1 python -m unittest discover -s scripts`（Windows）或 `.venv/bin/python -I -B -m unittest discover -s scripts`（Linux）和下方 PowerShell 回归分段演练。正常路径覆盖建工作树、提交 PR、[等待 PR 和 main 检查](../../scripts/test_wait_ci.py)、合并清理、[模拟发布](../../scripts/test_release.py)和[安装确认](../../scripts/test_recover.py)。故障路径覆盖运行超时、过期 PR、安装中断和备份工具恢复。再在任务工作树不传 probe 运行 `./scripts/dev.ps1 preflight 10`（替换编号），确认 independent 可用。各段使用独立夹具，不触发真实发布或安装。

运行 `pwsh -NoProfile -File scripts/test-issue.ps1`。测试使用临时本地 Git 远端和模拟的 GitHub CLI，覆盖创建、重复请求、分支和文件保护、合并校验及清理。
