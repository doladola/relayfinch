---
name: relayfinch-dev
description: 在 RelayFinch 源码仓库按 Issue 开发、恢复迭代、跟进 CI 和交接合并、发布与安装。用于“设计开发 Issue #N”等请求。
---

# 开发一次迭代

从仓库根目录执行。先读 AGENTS.md 和 [开发入口](../../../docs/development/README.md)。下文 N、P、RUN、SHA 分别替换为 Issue、PR、Actions 运行编号和完整提交。保留用户限定的范围，咨询或本地任务不写远端。

1. **启动**。检查 git status --short --branch、差异和 git worktree list。按[恢复说明](../../../docs/development/RESUME.md)运行 python -I scripts/dev.py resume N，在线加 --remote。按需求搜索开放及已关闭 Issue，核对评论、关联 PR 和验收条件。获准开发且没有匹配项时按模板建单。说明方案、非目标和验证方法。歧义或回执未知先核实，不能重发。
2. **开发**。按[工作流](../../../docs/development/WORKFLOW.md)执行 ./scripts/issue-start.ps1 N 或复用唯一工作树。进入目标根目录执行 python -I scripts/dev.py preflight N。默认独立开发。插件不可用、升级中断或无授权时直接用 Git、Python 和独立工具链继续，不修复安装、不委派。工作树冲突或基线不明时停止写入。
3. **验证与 PR**。逐项对照验收条件，按[测试指南](../../../docs/development/TESTING.md)执行适用测试，检查退出码、身份、敏感信息和逐文件暂存差异。提交带 #N。按工作流用 scripts/issue-pr.ps1 提交验证结果和风险，核对 Closes #N、目标 main 和远端头提交。gh 不可用时用连接器核实和创建或更新 PR。
4. **等待与合并**。用 gh run list --workflow offline.yml --event pull_request --commit SHA --json databaseId,headBranch,headSha,url 选对应分支的最新运行。执行 python -I scripts/wait_ci.py RUN SHA --pr P 一次，等待进程退出。没有运行、认证失败或超时就交接链接和未知状态，由 Actions 通知后恢复，禁止模型轮询。失败时查看日志，修复后对新 SHA 重新验证。成功后核对 main 基线、必需检查和评审，交维护者合并。恢复时核对 PR 已合并、Issue 已关闭和合并提交进入 origin/main，再按工作流预览清理。
5. **发布**。普通变更交接为未发布。计划发布时按[发布清单](../../../docs/development/RELEASE.md)在 PR 前升版。合并后改查 push 事件，选择 main 首次升版提交，用 python -I scripts/wait_ci.py RUN SHA --main 等待。核对范围和候选包，保持 publish 关闭预检。仅在单独明确授权后用同一输入发布，核验标签、提交及五个附件。
6. **安装**。按[安装说明](../../../docs/user/PLUGIN.md)检查校验和与 recover.py status。仅经明确授权安装，在新会话探测并确认 stable。失败时保留现场，按授权回滚或继续独立开发。旧会话或 pending 不能证明升级成功。

每次交接最多四行，省略无关项。给出 Issue 与 PR 链接、分支和短 SHA，验收结果与 CI 链接，合并、发布和安装的已核实状态，最后说明风险与下一步负责人。未知、跳过和失败分别标注。
