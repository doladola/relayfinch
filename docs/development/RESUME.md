# 新会话恢复

恢复架构相关工作时，按[讨论纪要](DESIGN.md)定位[对应决策](decisions/README.md)，核对后续替代记录和当前代码。旧方案和未决选项不提供本次授权。

先阅读[开发入口](README.md)和[架构决策](ARCHITECTURE.md)。在工作树根目录运行以下命令。Linux 将 `./scripts/dev.ps1` 换成 `python3 -I scripts/dev.py`。

```powershell
./scripts/dev.ps1 resume
./scripts/dev.ps1 resume 9
./scripts/dev.ps1 resume 9 --remote
./scripts/dev.ps1 resume 9 --remote --probe ../probe.json
```

默认离线。编号省略时仅从当前规范分支推断。明确指定编号只选择查询对象。主克隆、分离 HEAD 或多个候选都不能证明当前目录可用于开发。用 `git worktree list` 核对候选路径，进入唯一匹配的任务工作树再运行 `./scripts/dev.ps1 preflight 9`。未提交文件先检查差异。切换或写入前重新核对分支和提交。

## 如何读报告

标准输出是单个 JSON 对象。调用方先检查 `schema_version=1` 和 `result`。退出 0 表示没有已知阻塞，1 表示有阻塞，2 表示上下文无效或参数错误。参数错误按 argparse 的用法提示处理。任何结果都不代表批准执行。

| 字段 | 核对方法 |
| --- | --- |
| `git`、`worktree` | 以当前目录、HEAD、索引和工作树登记为准。候选只展示前八项。 |
| `github` | 默认 `not_requested`。显式联网通过 gh 对 github.com 发 GET，核对 main、Issue、同仓库到 main 的任务 PR、远端分支、Checks、最新 Release 和对应提交。 |
| `version` | 清单是源码版本，cached 只是缓存候选。stable 和 pending 来自当前 CODEX_HOME 的独立恢复记录，ready 仍需新会话确认。runtime 仅来自通过当前作用域核对的外部探测文件。 |
| `local_state` | 当前目录、分支、提交匹配的事件计数和阶段集合。旧提交的未决操作仍提示核对。历史记录不证明当前操作成功。 |
| `workflow` | phase 反映已观察的 Issue 或 PR 阶段。分别检查 warnings 和 blockers。partial 表示证据有限，conflict 需人工核实。 |

远端不可用、查询达到单页 100 个 PR 的上限或查询失败时，不能凭空结果推断对象不存在。按源分支查出的 PR 还需核对关联 Issue、审核及目标提交。ci_sha 标明检查对应的提交，无 PR 时为 main。Checks 摘要不代替分支保护判断。只有远端分支 SHA 与预期提交相符，才可确认该推送目标已达到。旧 CI 成功不适用于新提交。

遇到 `layout_unverified` 时沿用当前目录可核对的事实，检查主仓库所有权及目录安全性。不要自动变更 Git 信任设置。无本机记录时直接用 Git 和 GitHub 恢复。插件不可用时继续独立开发。版本号相同仍要比较提交。安装中断时先运行 `python -I scripts/recover.py status`，按[安装恢复说明](../user/PLUGIN.md#独立安装和回滚)处理。probe 文件由操作者在当前会话提供，不能证明真实性或时效。

## 显式记录与回执

沿用[预检事件](WORKFLOW.md)。示例操作编号只作演示，每次新操作使用独立的 32 位小写十六进制随机编号。只有已在远端核实后才可记录 confirmed。

```powershell
./scripts/dev.ps1 preflight 9 --event checkpoint --reason review --phase design
./scripts/dev.ps1 preflight 9 --event operation --reason git --operation push --operation-id 1234567890abcdef1234567890abcdef --result unknown
./scripts/dev.ps1 preflight 9 --event reconciliation --reason git --operation push --operation-id 1234567890abcdef1234567890abcdef --result confirmed
```

操作可选 push、pr、release、install、dispatch。结果可选 unknown、confirmed、failed、conflict。检查点阶段可选 design、implementation、verification、review、handoff。审批事件仅用于回顾。统计只覆盖可见记录，不能用于推算模型预算。

丢失回执时先停止重试。按目标分支查全部状态的 PR，按 Tag 查提交和发布附件，按原作用域和原 request ID 查委派。开发操作编号不能替代原请求。无法回到原会话或无法排除先前操作仍在进行时，保留未知并交给维护者核对。即使没有未决事件也不能据此重发。

事件在 local/state/iterations 独立保存，读取兼容旧预检文件。每次最多处理 256 个相关文件，每个最多 16 KiB。跳过损坏、链接和未知格式。记录失败时检查 recorded 和退出码，在交付中保留脱敏交接说明。不要把事件转存到缓存，不要提交审批文本、原始会话、账本或凭证。已结束的迭代建议保留 90 天后手工核对清理，保留尚未核实的操作。查询不清理任何数据。
