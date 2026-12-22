# 从 Issue 到 PR

先查找现有 Issue。新需求在 GitHub 选择功能、缺陷或重构表单，写清背景、范围、非目标、验收标准、测试和依赖。一次只处理一个 Issue，其他需求另开。表单和 PR 模板随合并到默认分支生效。

## 开始

在普通克隆的仓库根目录使用 PowerShell 7、Git 和已登录的 GitHub CLI。origin 指向 github.com 上同一仓库的 SSH 或 HTTPS 地址，主分支为 main。示例编号 101 和名称需按实际任务替换。

```powershell
git status --short --branch
git worktree list
gh auth status
gh issue view 101
./scripts/issue-start.ps1 101 -Type feat -Slug task-scheduler
```

[开始脚本](../../scripts/issue-start.ps1)检查开放的 Issue、已有分支和目录，从 origin/main 创建 feat/101-task-scheduler。缺陷用 fix，重构用 refactor。省略参数时为 feat/101-issue。进入输出的目录，按[独立开发环境](ENVIRONMENT.md)选择工作树父目录，任务目录名为 RelayFinch-101。已有任务用 git worktree list 找回原目录。不同工作树不共享未提交文件，也不要复制私有配置或授权。

## 提交和评审

在任务工作树根目录按[测试指南](TESTING.md)验证，检查身份和敏感信息。普通改动保持版本不变。计划发布时先按[版本与发布流程](RELEASE.md)升版，提交后运行 `python -I scripts/version.py`。PR 脚本使用 PATH 中的 Python 3.12+ 填写目标版本和范围。更新已有 PR 时同步修订描述。合并前更新 main 基线，核对最新版本检查和附件范围。合并不会发布。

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

[清理脚本](../../scripts/issue-cleanup.ps1)只处理默认目录和本地分支。已合并 PR 的头提交必须与本地一致。未提交或忽略的文件需先检查。自定义目录通过原工作树管理工具清理。若压缩合并等原因导致 git branch -d 拒绝删除，保留分支并人工核对。远端分支按仓库设置处理。

## 离线回归

运行 `pwsh -NoProfile -File scripts/test-issue.ps1`。测试使用临时本地 Git 远端和模拟的 GitHub CLI，覆盖创建、重复请求、分支和文件保护、合并校验及清理。
