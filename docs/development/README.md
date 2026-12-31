# 开发与维护

本目录供开发者和 AI 助手使用。安装和日常操作请看[用户指南](../user/GUIDE.md)。

| 目标 | 从这里开始 |
| --- | --- |
| 了解仓库目录、脚本职责、交付边界和改动联查 | [仓库结构与职责](REPOSITORY.md) |
| 回顾产品定位、架构讨论与未决事项 | [ADR-007 上游授权与 Task](decisions/007-upstream-permissions-and-tasks.md) · [目标设计与讨论纪要](DESIGN.md) · [架构决策索引](decisions/README.md) |
| 新会话定位任务、核对版本和丢失的回执 | [跨会话恢复](RESUME.md) |
| 用 RelayFinch 开发自身 | [单次委派自举](WORKFLOW.md#单次委派自举) · [可验证交付](ARCHITECTURE.md#可验证交付) |
| 创建 Issue、隔离工作树、提交 PR 和清理 | [Issue 开发流程](WORKFLOW.md) |
| 修改任务执行、权限或恢复行为 | [架构与设计决策](ARCHITECTURE.md) |
| 复查 Codex 原生权限与上游审批 | [离线实验与能力矩阵](CODEX_PERMISSIONS.md) |
| 复现问题、运行回归 | [自动化离线回归](TESTING.md#自动化离线回归) · [测试指南](TESTING.md) · [验证范围和沙箱排查](VALIDATION.md) |
| 验证个人私有插件分发 | [Plugin Creator 实验](CREATOR.md) |
| 规划下一步或准备交付 | [开发优先级](ROADMAP.md) · [发布清单](RELEASE.md) |
| 使用 AI 协作 | [仓库工作约定](../../AGENTS.md) |

## 从干净的检出开始

先按[独立开发环境](ENVIRONMENT.md)核对目录与工具。

在项目执行主机准备 Go 1.26、uv、Python 3.12.12 和可直接执行的原生 Codex CLI。Windows 使用 PowerShell 7。Python 脚本只使用标准库；根目录 `.python-version` 是唯一的补丁版本锚点（固定 3.12.12），`pyproject.toml` 限定 Python 3.12 系列且不声明第三方依赖，`uv.lock` 同样限定 3.12 系列并锁定项目环境，`.venv/` 被忽略且不提交。Go 依赖由根目录的 go.mod 和 go.sum 锁定。不要依赖其他仓库的 go.work、编译产物或用户授权。

Windows 上若已在用户目录单独准备开发工具，可先检查本机可信的 `$HOME/.relayfinch-dev/Enter.ps1`，再在 PowerShell 中运行 `. "$HOME/.relayfinch-dev/Enter.ps1"`。它只调整当前终端的工具路径和缓存设置。该脚本属于可选的本地配置，不随仓库分发。已有可用工具链可直接继续。

在仓库根目录创建项目环境：新克隆没有项目解释器时先运行 `uv sync`。只有本机已有 Python 3.12.12 且 uv 缓存可用时，才用 `uv sync --offline --no-python-downloads` 离线同步；uv 无法访问默认缓存时，先把 `UV_CACHE_DIR` 设为可写临时目录。普通本地 `uv sync` 不要设置 `UV_NO_CONFIG`，否则 uv 可能忽略 `.python-version` 并选错解释器；`./scripts/worker-test.ps1 uv` 保留 `UV_NO_CONFIG=1` 等隔离设置，经该 wrapper 同步项目时必须显式把 `.python-version` 的值传给 `--python`。开发 wrapper 只使用项目解释器 `.venv/Scripts/python.exe`（Windows）或 `.venv/bin/python`（Linux），缺失时返回 127 并提示先运行 `uv sync`（仅在已缓存时离线），不扫描 PATH、WindowsApps、AppData 或 uv 管理的 Python。脱离仓库的 `build_plugin.py prepare` 和 `scripts/recover.py status` 可直接用宿主 Python 3.12 标准库运行，不依赖 `.venv`。

然后检查工具与 Go 公开依赖：

```sh
go version
uv --version
.venv/bin/python --version
codex --version
go env GOMOD GOWORK GOPATH GOMODCACHE GOCACHE
go mod download
go mod verify
go vet ./...
```

Windows 将 `.venv/bin/python` 换为 `.venv/Scripts/python.exe`，或使用 `./scripts/worker-test.ps1 python` 运行测试入口。`uv.lock` 随仓库提供且 `pyproject.toml` 无第三方依赖，环境只需 `uv sync` 一步创建。`.venv/` 被 Git 忽略；清理工作树前先检查该目录，确认不再需要后手动移除，清理脚本遇到忽略文件会停止，不会自动删除。

GOMOD 应指向本仓库的 go.mod。若外部工作区干扰构建，在当前终端设置 `GOWORK=off`。要验证可复现性，使用新的可写模块缓存、编译缓存和临时用户目录。依赖准备完成后，可设置 `GOPROXY=off` 验证本地缓存足够。此选项仅控制 Go 模块下载。

## 选择构建入口

- Windows 执行 `./build.ps1` 构建两个平台的 CLI 套件。独立 CLI 包保持 `bin` 与同级 `resources` 的相对位置，不包含 `SKILL.md` 或 `references`；只复制可执行文件会缺少运行资源。检测到旧输出目录中仍有 `SKILL.md` 或 `references` 时构建会明确拒绝，请改到新目录重建。
- 插件由 `build_plugin.py` 生成。源码构建使用项目 `.venv` 解释器；预编译包的 `prepare` 可用宿主 Python 3.12 标准库直接运行，不依赖项目环境。测试时使用新的输出目录，避免复用已绑定个人路径的市场。
- 只改一个模块时先运行关联用例，再按照[测试指南](TESTING.md)验证影响范围。使用新的独立副本检查提交中是否遗漏资源。

## 提交变更

用小范围的复现用例说明问题，在提交说明中记录行为变化、兼容性与测试结果。用户看得见的变化同步更新对应的[插件手册](../user/PLUGIN.md)或[命令行手册](../user/CLI.md)。涉及数据外发、写入权限或成本的改动应明确说明默认行为和撤销方式。

报告问题时只提供最小复现、版本和脱敏错误。不要在公开问题中粘贴原始账本、配置、请求体或会话日志。疑似凭证暴露时先停止共享，并通过维护者确认的私密渠道报告。

## 离线检索与初筛评估

在仓库根目录运行 [章节检索脚本](../../scripts/doc_index.py)。它只需要 Python 3.12 标准库，进程退出后不保留索引，不调用模型，也没有网络请求。使用项目 `.venv` 解释器；Windows 将 `.venv/bin/python` 换为 `.venv/Scripts/python.exe`，或在这些命令前加 `./scripts/worker-test.ps1 python`（入口会自动附加 `-I -B`）。

```sh
.venv/bin/python -I -B scripts/doc_index.py --query "项目授权"
.venv/bin/python -I -B scripts/doc_index.py --blind
.venv/bin/python -I -B scripts/doc_index.py --evaluate
.venv/bin/python -I -B -m unittest discover -s scripts -p test_doc_index.py
```

脚本扫描 docs 下一级目录中的 Markdown 文件，按井号标题分段，忽略围栏代码。中文按相邻双字匹配，英文按完整词匹配。每个命中词在一节中只计一次。control 将标题和正文都计 1 分，baseline 将标题命中提高到 4 分，同分按路径和行号字符串排序。候选最多 10 条，ref 可定位源文件和行号。corpus 标识换行归一化后的文档快照。

评测固定 25 题，保留原 11 题并增加 14 个合成口语问法，每题标注一个目标章节。accuracy_at_1 是首条正确比例，recall_at_3 是前三条包含目标的比例。candidate_recall 是目标进入候选集的比例，也是仅重排候选时能达到的召回上限。target_rank 为空表示候选缺失，计入 candidate_misses。排在第 4 到 10 位的计入 ranking_misses_at_3。retrieval_ms 记录整批加权检索和批次生成时间，不含建索引、对照组、回放及进程启动。固定提交、Python 版本和设备后重复运行取中位数。样本小且每题只有一个标注，不能外推到实际流量。

先用 `--blind` 生成只有批次标识、问题和候选的本地 JSON。不要把脚本、语料库或含答案的 `--evaluate` 输出交给初筛方。语料或候选变化后必须重新生成批次。脚本不会发送请求。离线检索没有模型调用费用，真实 Luna 的准确率、时延、用量和费用未测。

如已另行获准并取得 Luna 结果，可用 `.venv/bin/python -I -B scripts/doc_index.py --evaluate --replay luna.json` 在本地比较。仅向初筛方提供每题的 query 和 candidates，避免泄露 expected。回放文件为 UTF-8 JSON，batch 复制自评测输出，绑定语料和有序候选。results 按原顺序每题一项，包含原 query、按优先级选择的 refs 数组（零到三项）和该题实测 tokens 非负整数。缺少用量时不要填零。保留模型版本、提示词和原始计量凭据用于核查，脚本只验证结构和候选归属。单元测试使用合成回放，不代表模型表现。

回放顶层可提供 model（含版本）、elapsed_ms（整批额外初筛毫秒数）、cost_usd（整批实测美元费用）。报告在 measurement 中保留这些值，缺失项显示 null。回放本身的执行时间不能代表模型时延。没有真实计量时不估算收益。
