# 仓库结构与职责

> 0.3 主程序和插件的当前构建、通信及验收见[便携版开发说明](PORTABLE.md)。下文如涉及原安装器、恢复包或多版本管理，仅用于旧版回归。

本指南说明源码仓库的顶层结构、脚本分工和交付边界。安装与日常使用请看[用户指南](../user/GUIDE.md)，行为约束与决策请看[架构与决策](ARCHITECTURE.md)，环境准备请看[独立开发环境](ENVIRONMENT.md)，运行测试请看[测试指南](TESTING.md)。本指南用 `<!-- repository-guide:类别 -->` 注释标记的固定格式清单、入口直链、相对链接和示例命令路径由 [scripts/test_repository.py](../../scripts/test_repository.py) 自动核对。

## 顶层布局

```text
.
├── .agents/            # 仅仓库使用的开发 Skill
├── .github/            # CI 工作流、Issue 与 PR 模板
├── cmd/relayfinch/     # Go CLI、MCP 服务与测试
├── docs/
│   ├── user/           # 随包用户说明
│   └── development/    # 开发、验证、发布与恢复文档
├── plugin/             # 插件清单与随包 Skill
├── resources/          # 共享配置与任务模板唯一源
└── scripts/            # 开发、发布、恢复、实验与测试脚本
```

根目录还包含构建与版本文件、协作文档及少量只服务于本地开发的入口脚本；实际仓库不包含私有数据目录或构建产物。

### 顶层目录

<!-- repository-guide:top-level -->
| 路径 | 职责 |
| --- | --- |
| `.agents/` | 仅仓库使用的 AI 开发 Skill（当前为 `relayfinch-dev`），不随 CLI 或插件包分发。 |
| `.github/` | GitHub Actions 工作流和 Issue/PR 模板，只服务仓库协作与发布，不随包分发。 |
| `cmd/` | Go 命令源码；`cmd/relayfinch/` 同时提供独立 CLI 和 MCP 服务及其测试。 |
| `docs/` | `docs/user/` 是随包用户说明，`docs/development/` 是仓库开发与维护文档。 |
| `plugins/` | 独立框架适配器，当前为 Windows Codex ZIP。 |
| `plugin/` | 插件源：`plugin.json` 清单和 `skills/` 下的随包 Skill；构建时据此生成市场布局与 MCP 配置。 |
| `resources/` | 运行配置与任务模板的唯一源；构建时复制到 CLI 包和插件包的 `resources/`，不要直接编辑生成的副本。 |
| `scripts/` | 开发、发布、恢复、实验和离线测试脚本；多数只在仓库使用，少数随 Windows 插件包分发或复制到恢复目录。 |

### 关键根文件

<!-- repository-guide:key-files -->
| 路径 | 职责 |
| --- | --- |
| `.gitattributes` | 统一文本文件的 LF 行尾。 |
| `.gitignore` | 忽略项目环境、构建产物、市场和私有运行文件。 |
| `.python-version` | Python 补丁版本唯一锚点（3.12.12）。 |
| `AGENTS.md` | AI 开发约定；进入仓库先读本指南与相关架构决策。 |
| `LICENSE` | MIT 许可，随 CLI 与插件发布包复制。 |
| `README.md` | 产品简介与用户/开发入口索引。 |
| `go.mod` | Go 模块声明与公开依赖锁定（Go 1.26）。 |
| `go.sum` | Go 模块校验和。 |
| `pyproject.toml` | 项目 Python 3.12 环境声明，不声明第三方依赖。 |
| `uv.lock` | uv 项目环境锁定文件，限定 Python 3.12 系列。 |
| `version.go` | 嵌入 `plugin/plugin.json` 并导出 `Version()`，使普通 `go build` 和 `go test` 也使用同一版本。 |

### 关键入口文件

| 路径 | 职责 |
| --- | --- |
| [`cmd/relayfinch/main.go`](../../cmd/relayfinch/main.go) | CLI 命令分发、资源定位和 `mcp` 子命令入口；旧独立 CLI 安装类命令在此拒绝且不写文件。 |
| [`cmd/relayfinch/mcp.go`](../../cmd/relayfinch/mcp.go) | MCP stdio 服务与工具注册；默认查询模板注册 2 个工具，`mcp --dispatch` 注册 7 个工具。 |
| [`cmd/relayfinch/config.go`](../../cmd/relayfinch/config.go) | 从 `bin/` 同级的 `resources/` 目录读取并校验配置与任务模板。 |
| [`plugin/plugin.json`](../../plugin/plugin.json) | 插件清单、唯一版本来源和 onboarding Skill 指向。 |

### 根脚本

<!-- repository-guide:root-scripts -->
| 路径 | 职责 | 调用者 |
| --- | --- | --- |
| `build.ps1` | 本地 Windows 封装：为 `windows` 和 `linux` 构建独立 CLI 目录（`bin` 与同级 `resources`），拒绝复用含旧 `SKILL.md` 或 `references` 的目录；不随包、不用于 CI 发布。 | 本地开发与手工验证。 |
| `build_plugin.py` | 构建全新插件市场（编译 Go、复制 `plugin/` 与 `resources/`、生成 `mcp.json` 和市场清单）。本地记录 Git 提交和工作树状态，打包时由 `scripts/package_release.py` 通过 `--archive-commit` 传入导出提交。支持兼容缓存布局、`--dispatch` 和离仓 `prepare`，只依赖 Python 标准库。 | `scripts/package_release.py`、`scripts/ci.py`、测试与手工构建。 |
| `test_plugin.py` | 在隔离临时 Home 和回环 App Server 中验证已构建的 CLI/插件包、工具集、授权与卸载行为。比对运行程序摘要，发行包额外核对 BUILD.json 的提交。不随包。 | `scripts/package_release.py`、测试与手工验证。 |

`build_plugin.py` 是插件构建入口，以脚本所在的仓库根定位 `plugin/`、`resources/` 和 `cmd/relayfinch`；`package_release.py` 把它复制到插件包根，使离仓后的 `build_plugin.py prepare` 保持同一命令。`test_plugin.py` 是仓库根的发行包验收入口，由 `package_release.py` 在构建后调用，也可手工验证已构建目录；发布包中的 `docs/user/`、`LICENSE` 等由 `package_release.py` 复制，不由这两个脚本负责。二者留在根目录可保持文档命令和打包调用稳定；不要与 `scripts/` 下的开发与发布编排混在一起。

## 脚本分类与调用者

`scripts/` 下的 Python 入口默认使用项目 `.venv` 解释器，PowerShell 入口使用 PowerShell 7；离仓运行的例外见“脚本语言与离仓边界”。

### 开发与流程

<!-- repository-guide:scripts -->
| 路径 | 职责 | 调用者 |
| --- | --- | --- |
| `scripts/dev.ps1` | Windows 开发入口，固定用项目 `.venv` 的 Python 调用 `dev.py`。 | 手工、`test_worker_tools.py`、开发文档。 |
| `scripts/dev.py` | 只读预检、环境设置、任务恢复证据与迭代辅助命令；内部调用 `resume.py`、`metrics.py`。 | `dev.ps1`、手工与测试。 |
| `scripts/resume.py` | 只读收集项目与迭代证据，不执行重试或授权。 | `dev.py`、`metrics.py`、相关测试。 |
| `scripts/issue-common.ps1` | Issue 工作流共用的 Git/gh 封装。 | `issue-start.ps1`、`issue-pr.ps1`、`issue-cleanup.ps1`。 |
| `scripts/issue-start.ps1` | 为已有开放 Issue 从 `origin/main` 创建或复用独立分支与工作树。 | 手工与 `relayfinch-dev` Skill。 |
| `scripts/issue-pr.ps1` | 核对分支、Issue、干净工作树、已有提交和发布范围，推送分支并复用或创建 PR；不提交、不暂存。 | 手工与 `relayfinch-dev` Skill。 |
| `scripts/issue-cleanup.ps1` | 核对已关闭 Issue 与精确合并提交后，清理合并的工作树和本地分支。 | 手工。 |
| `scripts/wait_ci.py` | 等待指定 `offline.yml` 运行并核对提交结果。 | 手工与 `relayfinch-dev` Skill。 |

### 发布与安装

<!-- repository-guide:scripts -->
| 路径 | 职责 | 调用者 |
| --- | --- | --- |
| `scripts/ci-python.ps1` | 按 `.python-version` 同步并强制核对项目解释器；在 Windows 和 Linux CI 中由 pwsh 执行。 | `.github/workflows/offline.yml`、`test_dev.py`、手工复现。 |
| `scripts/ci.py` | 准备公开依赖并执行独立离线回归、打包与候选包检查。 | `.github/workflows/offline.yml`、手工复现。 |
| `scripts/embedded.py` | 下载、校验 SHA-256 并解压 Windows 官方嵌入 Python 3.14.11。 | `package_release.py` 导入、`test_embedded.py`。 |
| `scripts/package_release.py` | 从已提交源码构建并验证 CLI 与插件发布包，导出校验和。`verify_core_archive` 在临时 Home 核对真实归档和冷查询，在允许独立进程的主机验证安装、启动、诊断与停止。 | `ci.py` 与手工发布验证。 |
| `scripts/upgrade.py` | 用一次性环境执行跨版本升级与回滚验收。 | `package_release.py`、`test_desktop.py` 导入、手工验证。 |
| `scripts/version.py` | 读取或计算发布范围并更新唯一版本号。 | `.github/workflows/offline.yml` 的 `version` 作业、`issue-pr.ps1`、手工。 |
| `scripts/release.py` | 核对并提升一次已通过的 `offline.yml` 候选产物，按授权发布资产。 | `.github/workflows/release.yml` 与手工检查。 |
| `scripts/windows_setup.py` | Windows 安装器的状态、安装、回滚、adopt 和 confirm 命令；导入 `build_plugin` 与 `recover`。 | 包内 `RelayFinch.cmd`、仓库/发布包手工运行、测试。 |
| `scripts/RelayFinch.cmd` | Windows 双击启动器，用包内 `runtime\python.exe -I -B` 运行 `windows_setup.py`。 | 随 Windows 插件包分发。 |

### 恢复

<!-- repository-guide:scripts -->
| 路径 | 职责 | 调用者 |
| --- | --- | --- |
| `scripts/recover.py` | 独立于插件的可信市场备份、安装、回滚、卸载和状态查询；只依赖 Python 标准库和原生 Codex CLI。运行时会把自己和备份市场复制到 `CODEX_HOME/relayfinch-recovery/<slot>/`。 | `scripts/ci.py`、`scripts/package_release.py` 导入指纹函数、`test_recover.py`、`test_windows_setup.py`、Windows 包内 `windows_setup.py`、手工恢复。 |

### 实验与观测

<!-- repository-guide:scripts -->
| 路径 | 职责 | 调用者 |
| --- | --- | --- |
| `scripts/creator_lab.py` | 构建并离线验证两个一次性 Windows Plugin Creator 候选；合成 Go 夹具位于 `scripts/testdata/creator/main.go`。 | 手工按 `docs/development/CREATOR.md` 运行。 |
| `scripts/doc_index.py` | 本地 Markdown 章节检索与离线初筛评测，不发送请求。 | `test_doc_index.py` 导入、手工按 `docs/development/README.md` 运行。 |
| `scripts/desktop.py` | 离线核对私有 Desktop 观察记录，不打开用户 Home 或客户端。 | `scripts/test_desktop.py` 导入、手工按 `docs/development/DESKTOP.md` 运行。 |
| `scripts/metrics.py` | 只读聚合已记录的迭代事件。 | `scripts/dev.py`、`test_metrics.py`。 |

### 测试

<!-- repository-guide:scripts -->
| 路径 | 职责 | 调用者 |
| --- | --- | --- |
| `scripts/worker-test.ps1` | Windows Worker 离线工具入口，限制 `go`、`gofmt`、`python`、`uv` 的查找、缓存和隔离环境。 | `AGENTS.md`、`docs/development/TESTING.md`、手工与 `test_worker_tools.py`。 |
| `scripts/test-issue.ps1` | PowerShell Issue 工作流回归，使用临时 Git 仓库和模拟 GitHub。 | `.github/workflows/offline.yml`、手工。 |
| `scripts/portable.py` | 构建独立主程序和 Windows Codex ZIP，将适配器摘要嵌入配套主程序，保留前台 CLI 控制台并为 stdio 适配器关闭控制台。 | CI、手工 |
| `scripts/test_portable.py` | 在临时目录验收便携产物、Windows PE 子系统、服务生命周期和插件按需启动。Windows 实际任务注册另见[原生验收](PORTABLE.md)。 | CI、手工 |
| `scripts/probe_codex_permissions.py` | 在临时 Home 验证 Codex 与合成 MCP 服务的[权限元数据、表单交互和受理后收取](CODEX_PERMISSIONS.md)。 | 手工，不随产品发布。 |
| `scripts/test_probe_codex_permissions.py` | 用合成 App Server 和 MCP 夹具验证分次收取、拒绝、超时、隔离和清理。 | CI、手工 |
| `scripts/probe_plugin_zip.py` | 比较 Skill ZIP 的 CLI 安装路径。加 `--mcp` 单独构建并验证 Windows stdio 插件，夹具位于 `scripts/testdata/mcp-probe/main.go`。 | 手工实验，不随产品发布。 |
| `scripts/test_repository.py` | 核对本指南固定格式清单（关键目录与脚本等双向漂移、关键根文件存在）、入口直链、相对链接和示例命令路径；不记录全树快照。 | `unittest discover`、CI、手工。 |
| `scripts/test_worker_tools.py`、`scripts/test_dev.py`、`scripts/test_resume.py`、`scripts/test_metrics.py`、`scripts/test_wait_ci.py` | Worker 入口、开发预检与项目环境、恢复证据、指标和 CI 等待的离线测试。 | `unittest discover -s scripts`、CI、定向测试。 |
| `scripts/test_recover.py`、`scripts/test_windows_setup.py`、`scripts/test_release.py`、`scripts/test_embedded.py` | 恢复、Windows 安装、发布提升与回滚、嵌入运行时和打包的离线测试。 | `unittest discover -s scripts`、CI、定向测试。 |
| `scripts/test_doc_index.py`、`scripts/test_desktop.py`、`scripts/test_mobile_approval.py` | 文档检索、Desktop 观察和手机单次委派离线模型的测试。 | `unittest discover -s scripts`、CI、定向测试。 |

## 脚本语言与离仓边界

- 产品实现是 Go（`cmd/relayfinch`）；Python 和 PowerShell 只承担开发、验证、打包、恢复和 CI 编排。
- PowerShell 负责 Windows 工具隔离和命令行封装：`worker-test.ps1` 固定离线发现与隔离设置，且只使用项目 `.venv` Python；`dev.ps1` 是调用 `dev.py` 的薄封装；`issue-*.ps1` 在 PowerShell 中原生实现 Git/GitHub 工作流（如 `issue-pr.ps1` 调用 `version.py` 生成发布范围）；`build.ps1` 只做本地构建。`scripts/ci-python.ps1` 在 Windows 和 Linux CI 中都由 pwsh 7 运行，因此 CI 需要 PowerShell 7。PowerShell 入口不放宽权限或 PATH，也不回退到宿主 Python。
- Python 承担跨平台逻辑、JSON 报告、打包/发布/恢复和 unittest，全部只使用 Python 标准库。仓库开发入口固定项目 `.venv` 的 Python 3.12.12，`worker-test.ps1 python` 还会附加 `-I -B`。
- 脱离仓库运行时，`build_plugin.py prepare` 与 `scripts/recover.py status`（及其恢复命令）可直接使用宿主 Python 3.12 标准库，不需要项目 `.venv`、第三方包或仓库源码。`build_plugin.py` 只导入标准库，构建插件包时会被复制到包根；`recover.py` 只导入标准库（含 `sqlite3`、`tomllib`），Windows 插件包也会携带它。现有 `test_dev.py -k Standalone` 与 `test_recover.py -k Standalone` 在隔离环境验证宿主标准库运行。
- Windows 插件包内的 `RelayFinch.cmd` 与 `windows_setup.py` 使用包内嵌的 CPython 3.14.11（`runtime/`），它不同于开发 `.venv`，也不能成为源码开发入口的前提。

## 插件、Skill 与共享资源

### Skill 目录

<!-- repository-guide:skills -->
| 路径 | 角色 | 是否随包 |
| --- | --- | --- |
| `plugins/codex/skills/relayfinch/` | 便携版 Codex 工具调用与授权边界。 | 是（独立 ZIP） |
| `plugin/skills/relayfinch/` | 插件任务 Skill：在已授权项目中调用插件工具探查、派发、跟踪、返工和验收；含 `SKILL.md`。 | 是（插件包） |
| `plugin/skills/setup/` | 首次安装、主机/项目授权、凭证、自检和通知诊断 Skill；`plugin.json` 的 `onboardingSkill` 指向它；含 `SKILL.md`。 | 是（插件包） |
| `.agents/skills/relayfinch-dev/` | 源码仓库开发迭代 Skill：Issue、工作树、验证、CI、发布与安装；含 `SKILL.md`。 | 否（仅仓库） |

独立 CLI Skill 已退役：CLI 包不包含 `SKILL.md` 或 `references`。旧命令 `install`、`upgrade`、`rollback`、`uninstall` 只输出 `standalone_cli_skill_removed` 迁移提示并以非零状态退出，不修改旧 Skill、配置、账本或其他文件。新版 CLI 解压后直接运行，或改用插件；详见[命令行手册](../user/CLI.md#通知与迁移)。

### 共享资源

<!-- repository-guide:resources -->
| 路径 | 用途 |
| --- | --- |
| `resources/settings.yaml` | 并发、任务与单次权限申请超时、Hook 等运行设置。 |
| `resources/models.yaml` | 模型、提供方、推理等级和密钥环境变量名。 |
| `resources/tasks/explore.yaml` | 给主控的探查指南，沿用只读执行约束。 |
| `resources/tasks/develop.yaml` | 给主控的开发步骤、推理等级与交付要求。 |

`resources/` 是唯一源：`build_plugin.py` 将其复制到插件包的 `plugins/relayfinch/resources/`；`build.ps1` 与 `scripts/package_release.py` 将其复制到 CLI 包的 `relayfinch/resources/`。便携版将默认值嵌入程序，初始化时补齐 `config/tasks/` 中缺少的预置文件。项目可在工作区 `.relayfinch/tasks/` 覆盖同名指南。传统 Go 二进制从与 `bin/` 同级的 `resources/` 目录读取（相对可执行文件的 `../resources`），缺失或损坏时在写状态或派发前拒绝。不要直接编辑生成市场或发布目录中的副本。

### MCP 与 CLI 入口

- Go 入口 `cmd/relayfinch/main.go` 在参数为 `mcp [--dispatch]` 时启动 MCP stdio 服务（`cmd/relayfinch/mcp.go`），其余参数进入独立 CLI 命令。默认查询模板注册 2 个工具，`--dispatch` 注册 7 个工具；具体工具与使用规则见[插件手册](../user/PLUGIN.md)。
- 插件包生成的 `mcp.json` 指向 `./bin/relayfinch[.exe] mcp`；`build_plugin.py --cache-home ... --dispatch` 会生成指向 `CODEX_HOME` 插件缓存路径的兼容 `.mcp.json` 和 `.codex-plugin/plugin.json`。
- 独立 CLI 不需要插件、MCP 或 Skill，直接运行 `relayfinch/bin/relayfinch[.exe]`；命令见[命令行手册](../user/CLI.md)，任务体验见[用户指南](../user/GUIDE.md)。

### 工作流

<!-- repository-guide:workflows -->
| 路径 | 触发与职责 |
| --- | --- |
| `.github/workflows/offline.yml` | 推送到 `main`、拉取请求和手动触发：校验版本范围，在 Windows 与 Linux 上准备项目解释器、运行脚本测试与离线回归、打包和跨版本升级验收，并保留候选包。只有仓库读取权限。 |
| `.github/workflows/release.yml` | 手动触发：核对指定 `offline.yml` 成功运行和提交，仅在明确填写 `publish` 输入并获得发布权限后提升已验证候选并发布资产。 |

## 交付物与恢复副本

| 类别 | 内容 | 说明 |
| --- | --- | --- |
| 仅源码仓库 | `.agents/`、`.github/`、`docs/development/`、`AGENTS.md`、`build.ps1`、`test_plugin.py`、`pyproject.toml`、`uv.lock` 以及 `scripts/` 中除下述复制项；`cmd/`、`go.mod`、`go.sum`、`version.go`、`plugin/`、`resources/` 作为构建输入留在源码仓库 | 只用于开发、构建输入、测试与 CI；发布包由这些输入构建或复制，内容见下两行。 |
| 随 CLI 包 | `relayfinch/bin/relayfinch[.exe]`、`relayfinch/resources/`、`docs/user/`、`LICENSE`、`BUILD.json`、`THIRD_PARTY_NOTICES.txt`、`README.md` | 由 `package_release.py` 从源码构建/复制；保留 `bin` 与同级 `resources`，不包含 `SKILL.md` 或 `references`。 |
| 随插件包 | `market/plugins/relayfinch/`（来自 `plugin/`、`resources/`、编译二进制和生成的 `mcp.json`）、`market/.agents/plugins/marketplace.json`、`build_plugin.py`、`docs/user/`、`LICENSE`、`BUILD.json`、`THIRD_PARTY_NOTICES.txt`、`README.md` | Linux 插件包；Windows 包另有 `RelayFinch.cmd`、`windows_setup.py`、`recover.py`、`runtime/`（嵌入 CPython 3.14.11）和 `market_digest`。 |
| 复制到 `CODEX_HOME/relayfinch-recovery` | `<slot>/recover.py`、`<slot>/market/` 与 `state.json` | 由 `recover.py` 运行时复制，属于私有恢复备份，不在仓库或发布包内，也不应作为仓库内容提交。 |

## 运行数据与构建产物

- 私有运行状态保存在用户目录：`~/.relayfinch/`（含 `ledger.sqlite`、运行套接字和状态）和 `CODEX_HOME`（默认 `~/.codex`）下的插件缓存 `plugins/cache/relayfinch-local/relayfinch/<version>/`、配置、Hook 与 `relayfinch-recovery/`。测试只能使用临时 Home 与合成账本，不能读取或复制真实私有数据。
- 开发工作区的外部数据按[独立开发环境](ENVIRONMENT.md)放在主克隆旁的 `RelayFinch/local` 或 `RelayFinch-local`（状态、缓存、下载、日志、恢复和工具）；可选工具在 `$HOME/.relayfinch-dev`。它们不属于仓库内容。
- 仓库内被忽略或本地生成的路径包括 `.venv/`、`dist/`（含 `dist/verified/` 候选包）、`market/`、根目录 `relayfinch`/`relayfinch.exe`、测试临时目录（如 `.relayfinch-tmp-*`）、`__pycache__/` 以及日志、密钥、账本文件。`test_repository.py` 不把这些路径当作仓库结构，也不做全树文件快照。
- 用户安装、项目授权、Hook、升级、回滚与通知操作见[插件手册](../user/PLUGIN.md)、[命令行手册](../user/CLI.md)和[用户指南](../user/GUIDE.md)。

## 改动联查清单

- 新增、删除或移动顶层目录、关键根文件或根脚本：同步更新本指南对应表格、入口文档和 `scripts/test_repository.py` 的关键集合或测试，再运行下面的验证命令。
- 新增、删除或重命名 `scripts/` 脚本或测试：更新分类、职责、调用者和相关 CI/文档，确保 `unittest discover -s scripts` 与 Windows Worker 命令仍能发现并运行。
- 新增、删除或重命名插件 Skill、`.agents` Skill、工作流或 `resources/` 文件：同步更新本指南表格、`build_plugin.py`/`package_release.py` 的打包输入及相关测试；共享资源只改 `resources/` 源，不改生成副本。
- 修改 Go/MCP/CLI 入口、工具集、版本来源、打包文件清单、恢复副本位置或独立 CLI Skill 迁移行为：同步检查 `cmd/relayfinch/`、`plugin/`、`build_plugin.py`、`test_plugin.py`、`scripts/package_release.py`、`scripts/recover.py`、`docs/user/` 和相关测试。
- 修改 PowerShell/Python 边界、项目解释器约束或离仓标准库要求：同步本指南与[独立开发环境](ENVIRONMENT.md)、[测试指南](TESTING.md)，并运行 `test_dev.py -k Standalone`、`test_recover.py -k Standalone` 及相关 Worker 测试；不要引入第三方 Python 依赖或放宽隔离。
- 用户可见行为变化写入 `docs/user/`；实现、测试和发布记录写入 `docs/development/`。不要提交私有账本、会话、密钥，也不要把 `~/.relayfinch`、`CODEX_HOME` 或外部 local 目录当作仓库内容。
- 提交文档前核对相对链接与示例命令，并在仓库根目录运行一致性检查（Windows 使用项目 `.venv`；Linux 使用 `.venv/bin/python`）：

```powershell
./scripts/worker-test.ps1 python -m unittest discover -s scripts -p test_repository.py -v
```

```sh
.venv/bin/python -I -B -m unittest discover -s scripts -p test_repository.py -v
```

自动检查只读取带 `<!-- repository-guide:类别 -->` 标记的固定格式清单和少量文档约束，不依赖中文标题，也不记录整个文件树的逐文件快照；正文说明、无关子目录、普通根目录笔记以及 `.vscode`/`.idea` 等本地工具目录、`.gitignore` 忽略项和本地临时目录等产物不会触发失败。关键清单表格紧跟在注释后，首列用反引号列路径；类别为 `top-level`、`key-files`、`root-scripts`、`scripts`、`skills`、`workflows`、`resources`（`scripts` 可出现多次）。关键根文件按声明核对存在，其他关键目录与脚本清单核对双向漂移。
