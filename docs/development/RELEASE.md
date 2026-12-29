# 发布清单

## 版本与发布流程

[插件清单](../../plugin/plugin.json) 是唯一版本来源。普通 PR 不升版，也不能作为发布提交。需要发布时在包含待发布变更的分支执行 `python -I scripts/version.py --bump patch`（也可选 minor 或 major），检查清单并提交。版本只接受无前导零的三段数字。Go 直接嵌入清单，构建不依赖已安装插件。

1. 更新 origin/main 和标签，提交后运行 `python -I scripts/version.py`。核对 PR 描述、版本检查和自上一版以来的全部变化。并行分支已升版时，先同步 main 再从新版本计算。旧 PR 的绿勾不会随 main 变化自动刷新，合并前应更新分支并重跑检查。合并只确认范围，正式发布仍需单独授权。
2. 找到首次提升该版本的 main 提交（相对第一父提交）和它的 Offline regression **push** 运行编号。两个原生作业必须在同一次尝试中成功。检查许可、兼容性和回退路径。PR、手动测试运行和其他分支的包不能发布。
3. 在 Actions 选择 [Promote verified candidates](../../.github/workflows/release.yml)，分支选 main。填写运行编号、完整 40 位提交和预期 v 前缀标签。保持 publish 关闭执行只读检查。核对输出的四个包和合并后的 SHA256SUMS。只有取得正式发布授权后才可用相同输入勾选 publish。推送、合并、标签及其他工作流均不触发发布。
4. [发布脚本](../../scripts/release.py) 在 Ubuntu 使用 Python、Git 和 gh。只读作业验证 Actions 归档摘要、两个平台的文件集合、每包校验和与 BUILD.json。写入作业重复检查并比对预检摘要，用短期 GITHUB_TOKEN 创建指向该提交的轻量标签和草稿。公开前后均核实标签及五个附件的名称、大小、状态和 SHA-256。禁止重建、覆盖、移动标签或自动安装。

### 中断与恢复

- 先核对原提交、运行编号、尝试次数和标签。回执不明时先做只读检查。写入重试需保留发布授权。相同标签和提交可接续，草稿须匹配运行编号及校验和摘要，只补缺失附件。已公开且完整时不写入。只读令牌可能看不到草稿，由有权限的维护者核对。
- 标签冲突、较新版本、异常草稿、上传残留、摘要缺失或附件冲突均停止。保留现场人工检查，不删除旧版或自动替换损坏文件。必要时另提修复版本。串行工作流无法锁住人工编辑，操作期间避免其他写入。
- 候选保留 7 天。写入前如产物过期或仅重跑了一个平台，重跑原 push 的全部作业，再次验收。已有草稿时切勿用重建包拼接旧包，字节变化会被拒绝。无法恢复同一批字节时保留旧版并重新走升版评审。
- 发布与本机安装独立。保留上次验证通过的包和 stable 市场。安装另需明确授权，按[独立安装和回滚](../user/PLUGIN.md#独立安装和回滚)操作。插件损坏时仍可使用[独立开发入口](ENVIRONMENT.md)修复。

运行 `python -I -m unittest discover -s scripts` 验证模拟发布、重试及临时仓库升版。历史候选记录仅说明当时的验收范围。

## 0.2.5 升版准备

基线为 v0.2.4，升版前的 main 为 `ab34ce3`。本版在 CLI 与插件中提供 [Worker 阶段耗时](../user/PLUGIN.md#如何解读执行证据)。仓库同时包含自举工作流、PR 和 CI 脚本修复、迭代统计、离线检索评测以及两项隔离实验。实验没有接入正式派发流程。无需迁移旧账本，不为历史任务补算时间。

Windows 本地预验使用临时 Home、回环服务和合成账本。查询包与委派包均通过安装、重装、卸载和数据保留检查。委派包通过拒绝派发、自检和撤权检查。直接调用候选 MCP，完整与精简详情返回同一份合成计时，旧任务和列表省略字段，账本字节不变。另用 v0.2.3 标签替换升级测试的基线，在临时目录验证直升、中断、缓存损坏和回退。正式候选仍须取自首次升版的 main push 运行。

### 下一次自举验收

1. 另行获准安装后，在新会话确认版本 0.2.5、目标工作树、委派工具和恢复状态。检查自检与项目许可，不能从安装成功推断可派发。
2. 对下一次已获准的真实开发任务，以原 task_id 读取完整详情。核对 `phase_timing.complete` 和五项毫秒数之和是否等于 `observed_ms`。将最长间隔的起点、长度和阶段与首次写入、命令证据及 Worker 复盘对照。未归因时间保持未知。
3. 字段缺失时核对实际加载的版本，观测不完整时只报告覆盖部分。不要为补计时重发任务。若升级异常，按[安装恢复步骤](../user/PLUGIN.md#独立安装和回滚)恢复上次确认的 stable。

## 0.2.3 本地候选版本

以下仅描述 0.2.3 本地候选包的准备与验收范围；尚未发布、打标签或完成目标平台验收，未验证前不要声明正式支持。

- 状态细节与执行证据（Dogfood 04/05）：`relayfinch_status` 详情默认返回完整 `evidence`；常规进度可选 `compact=true`，只省略 `evidence`，不截短摘要、用量、执行汇总、时间戳或事件字段；诊断、评审和验收使用默认或 `compact=false` 的完整详情。Shell `file_changes` 仅在批次比较完整有效时记录已知整数（包括 `0`），未知或跳过时省略；`execution_summary.file_changes` 的 `0` 不能区分已确认无变化与未知。语义见[用户指南](../user/PLUGIN.md#如何解读执行证据)。
- 版本对齐：`plugin/plugin.json`、`cmd/relayfinch/mcp.go` 的 `pluginVersion`、MCP/App Server 握手、探测/自检和安装指南缓存路径均为 `0.2.3`。每个新客户端会话先调用 `relayfinch_probe`，核对主机、用户、实际工作区、版本与项目授权。同一实际目录的新会话可以沿用有效的项目许可，但 `relayfinch_status` 只能看到当前会话线程自己的任务；查看先前任务需回到原会话（见[用户指南](../user/GUIDE.md#常见问题)）。许可键包含精确目录，另一个 Git worktree 需要单独授权，本身不会显示 `self_check=stale`；只有同一目录的既有许可在二进制、构建或版本变化后才会显示 `self_check=stale`，且不会自动续授。
- 本地候选验收前运行[聚焦离线测试](TESTING.md#插件与命令行测试)；完整回归、目标平台构建与打包由控制器执行。未完成前仅保留为本地候选。

## 0.2.2 本地候选版本

以下仅描述 0.2.2 本地候选包的准备与验收范围；尚未发布、打标签或完成目标平台验收，未验证前不要声明正式支持。

- 开发任务证据补全（Dogfood 03）：详情中的 `execution_summary` 仅在按 `task_id` 或 `request_id` 查询时返回，汇总原生 `fileChange` 事件数及 `develop` + `workspace-write` 任务中 Shell 批次检测到的变更文件数；`first_write_seconds` 也可由检测到变更的 Shell 命令更新。字段语义、检测上限、重叠跳过、隐私及“首次观察而非精确写入时间”的约束见[用户指南](../user/PLUGIN.md#如何解读执行证据)。
- 版本对齐：`plugin/plugin.json`、`cmd/relayfinch/mcp.go` 的 `pluginVersion`、MCP/App Server 握手、探测与自检返回及安装指南缓存路径应为 `0.2.2`。`build_plugin.py` 的 `target_cache` 将含 `0.2.2` 的命令路径写入 `.mcp.json`，并将 `version=0.2.2` 写入 `.codex-plugin/plugin.json`（不是缓存路径）；`test_plugin.py` 接收尚未做缓存定位的可移植市场目录并准备隔离安装，核验安装与探测版本，以及委派包的 `relayfinch_self_check`。升级后先运行探测，已有许可显示 `self_check=stale`，不会自动续授。
- 本地候选验收前运行[聚焦离线测试](TESTING.md#插件与命令行测试)和下方手动步骤；完整回归、目标平台构建与打包由控制器执行。未完成前仅保留为本地候选。

手动验收（目标平台；仅使用临时 `CODEX_HOME`、合成凭证和本机回环服务）：

1. 在临时 `CODEX_HOME` 和全新市场目录分别构建默认包与 `--dispatch` 委派包；核对 `target_cache` 后 `.mcp.json` 的命令路径含 `0.2.2`，`.codex-plugin/plugin.json` 的 `version` 为 `0.2.2`（该文件不存缓存路径）。运行 `test_plugin.py` 时传入缓存定位前的可移植市场目录，由其准备隔离安装；确认默认包 2 个工具、委派包 7 个工具且 `relayfinch_self_check` 仅在委派包，安装/探测/自检版本一致且未授权时不自动授权。
2. 在临时 Home 的未授权临时项目中调用 `relayfinch_probe`，确认无 `project_permission`、`dispatch_enabled=false`；授权 `workspace-write` 并以 `develop` 模板运行含 Shell 写入和原生文件变更的合成任务，仅使用合成凭证和本机回环服务；按 `task_id` 查询确认 `execution_summary` 与 `first_write_seconds` 存在，列表查询不含详情字段。
3. 在临时环境升级或替换已授权程序，确认探测返回 `self_check=stale`、派发被拒绝且未自动续授；重新执行授权命令并再次探测后才恢复。核对写入检测证据未保存工作区文件路径、命令正文、原始输出或补丁内容。

## 0.2.1 本地候选版本

- 查询包保持两个工具。委派包新增无参数的 `relayfinch_self_check`。验收时在未授权、无凭证的临时项目中调用，检查两个模板均通过且未生成正式账本。
- `develop` 默认使用 `max`。普通任务默认限时 30 分钟，开发任务在原回合尝试两次收尾。按任务查询可查看脱敏执行证据。详见[用户指南](../user/PLUGIN.md#开发任务的时间和用量)。
- 插件清单、MCP 服务和 App Server 客户端握手使用同一版本号。版本、程序路径与资源变化会影响授权校验。切换版本后先运行探测，禁止自动续授。旧版 Hook 不会自动改写。

## 1. 固定输入

- 在干净检出中记录提交、平台和工具版本。核对清单版本、程序自检和[安装指南](../user/PLUGIN.md)中的缓存路径。
- 运行[默认回归和安装测试](TESTING.md)。真实服务测试与压力测试默认关闭。
- 检查 Git 作者和提交邮箱、完整公开历史、文件清单及敏感信息。审阅 [MIT 许可证](../../LICENSE)和第三方依赖的再分发要求。整理用户可见的变化与兼容性说明。

## 2. 制作候选包

在 Windows amd64 和 Linux amd64 上分别从仓库根目录运行[离线 CI 入口](TESTING.md#自动化离线回归)。两个平台使用各自的 Codex 压缩包和新的输出目录。Linux 使用 `python3`。如果已准备好相同依赖，直接运行第二条命令。

```powershell
python -I scripts/ci.py prepare ../codex-ci.tgz
python -I scripts/ci.py test ../codex-ci.tgz --output dist/verified
```

| 发行物 | 应包含 | 检查方式 |
| --- | --- | --- |
| 独立 CLI | `bin`、同级共享 `resources`、许可和说明 | 解压到新目录，验证执行权限、资源相对路径、`doctor` 和 `self-check`，确认不含 `SKILL.md`/`references`，并核对旧生命周期命令提示迁移且零写入 |
| 插件 | 对应平台的 market 目录、根目录 build_plugin.py、使用说明与许可 | 保留 market/.agents 等隐藏文件。在目标主机按安装指南执行 prepare，验证默认包和可选委派包 |

[打包脚本](../../scripts/package_release.py) 由测试入口在隔离环境调用。它从 Git HEAD 导出源码、插件、共享资源、手册和许可，拒绝这些输入与提交不一致的情况。Windows 生成 ZIP，Linux 生成 tar.gz。每个平台的两个包共享相同的原生程序，分别包含 BUILD.json、README.md、LICENSE 和 THIRD_PARTY_NOTICES.txt。后者收集 Go 标准库及链接模块根目录的许可与声明，正式发布前仍需人工核对再分发要求。

仅在两个包都通过解压验收后保存归档和同目录的 SHA256SUMS。Linux 上运行 `sha256sum -c SHA256SUMS`，Windows 上用 `Get-FileHash -Algorithm SHA256` 核对单个文件。校验和不能代替签名。不要混合覆盖不同平台的校验文件。

拉取请求执行构建和验收，不上传产物。推送到 main 或手动运行后，通过的作业在 GitHub Actions 保存候选包 7 天。工作流不打标签、不签名、不创建 Release，也不上传到插件市场。独立的 `build.ps1` 和 `build_plugin.py` 仍可用于开发构建。

## 3. 在目标平台验收

- 解压后验证文件列表和 SHA-256。Linux 检查可执行位。分别在两个目标平台运行，交叉编译成功不算运行验证。
- 在临时 Home 中验证插件安装、两工具只读模式、七工具委派模式、拒绝审批、撤销、禁用和卸载，并验证独立 CLI 解压运行与旧生命周期命令零写入。检查用户自有数据、旧 Skill、备份和账本仍在。
- 只有实际验证了兼容旧包和现有账本，才声明支持该升级或回退路径。列出处于试验状态的功能和未通过的环境。
