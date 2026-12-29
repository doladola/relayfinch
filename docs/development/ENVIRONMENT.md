# 独立开发环境

从仓库根目录运行，使用 Git、uv、Go 1.26、原生 Codex CLI 和 PowerShell 7。根目录 `.python-version` 是唯一的补丁版本锚点（固定 Python 3.12.12）；`pyproject.toml` 限定 `>=3.12,<3.13` 且不声明第三方依赖，`uv.lock` 以 `==3.12.*` 限定 3.12 系列并锁定项目环境，`.venv/` 被忽略且不提交。仓库开发入口只使用项目解释器 `.venv/Scripts/python.exe`（Windows）或 `.venv/bin/python`（Linux），不会回退到 PATH、Microsoft Store 别名、`%APPDATA%\uv\python` 或其他 uv 管理的宿主 Python。

先在仓库根目录创建或同步项目环境：

```sh
uv sync
```

新克隆尚无项目解释器时先运行 `uv sync`，由 uv 按 `.python-version`（3.12.12）创建 `.venv`。仅当本机已安装 Python 3.12.12 且 uv 缓存已就绪时，才使用离线同步；uv 无法访问默认缓存时，将 `UV_CACHE_DIR` 指向可写临时目录：

```powershell
$env:UV_CACHE_DIR = Join-Path $env:TEMP 'relayfinch-uv-cache'
uv sync --offline --no-python-downloads
```

```sh
UV_CACHE_DIR="${TMPDIR:-/tmp}/relayfinch-uv-cache" uv sync --offline --no-python-downloads
```

普通本地 `uv sync` 不要设置 `UV_NO_CONFIG`：uv 0.9.18 在该变量下可能忽略 `.python-version`，转而选择其他已安装的 Python。`./scripts/worker-test.ps1 uv` 继续固定 `UV_NO_CONFIG=1`、`UV_OFFLINE=1`、`UV_PYTHON_DOWNLOADS=never`；若在缓存已就绪时通过该 wrapper 同步项目，必须显式传入 `.python-version` 的版本：

```powershell
./scripts/worker-test.ps1 uv sync --python ((Get-Content -Raw .python-version).Trim())
```

每个工作树的 `.venv` 独立创建，已有 `.venv` 时也应按声明的 3.12.12 核对。

项目解释器缺失时，`scripts/dev.ps1`、`scripts/worker-test.ps1` 和 `scripts/issue-pr.ps1` 返回非零并给出先运行 `uv sync` 的指引（仅在已缓存时离线），不扫描其他 Python。`scripts/dev.py` 本身仍只依赖 Python 3.12 标准库，首次同步前可直接用宿主 Python 3.12 做只读检查；仓库 wrapper 仍固定在项目 `.venv` 中执行。

| 操作 | Windows | Linux |
| --- | --- | --- |
| 查看目录、当前分支及提交 | `./scripts/dev.ps1 status` | `.venv/bin/python -I -B scripts/dev.py status` |
| 检查工具能否在 PATH 中找到 | `./scripts/dev.ps1 doctor` | `.venv/bin/python -I -B scripts/dev.py doctor` |
| 创建缺少的本机目录 | `./scripts/dev.ps1 setup` | `.venv/bin/python -I -B scripts/dev.py setup` |

先看 status，核对路径后再执行 setup。对普通克隆及其关联工作树，脚本从共享 Git 目录定位主仓库。setup 仅补目录，保留已有文件，拒绝路径冲突、符号链接和 Windows 目录联接。无需安装或启动 RelayFinch。不会下载依赖、登录、启用 Hook、读取账本或请求项目授权。

[恢复入口](RESUME.md)默认只读。local/state 无写权限时仍可使用 Git 和 GitHub，不必调整 GUI 来源或运行 setup。

## 布局

全新环境可在空的项目父目录中运行 `git clone git@github.com:doladola/relayfinch.git main`，进入 main 后执行上述步骤。以主克隆的**目录名**选择布局。

| 主克隆 | 任务工作树目录 | 本机数据 |
| --- | --- | --- |
| RelayFinch/main | RelayFinch/worktrees | RelayFinch/local |
| RelayFinch | RelayFinch-worktrees | RelayFinch-local |

已有克隆沿用第二行，不移动已有工作树或改变客户端路径。其他目录名同样使用目录名作为前缀。新建工作树和清理使用同一布局，见[开发流程](WORKFLOW.md)。local 下为状态、缓存、下载、日志、恢复和工具预留目录。不要把密钥、账本或会话原文存到这里。目录存在不代表已有可恢复的备份。每个工作树都要在各自根目录执行 `uv sync`，不共享未提交的 `.venv`。`.venv/` 被 Git 忽略；清理工作树前先检查该目录，确认不再需要后手动移除，清理脚本遇到忽略文件会停止，避免自动删除。

## 结果与故障处理

标准输出为单个 JSON 对象。成功返回 0。doctor 在 PATH 找不到 Git、gh、Go 或 codex 时返回 1，并报告启动 `dev.py` 的解释器版本。Windows 下会额外检查 GitHub CLI 默认安装位置和用户目录 `.relayfinch-dev/go/bin`。outside_path 表示发现程序但当前终端无法按名称使用，missing 表示未找到。不会执行这些候选程序或修改 PATH。仅检查可发现性，登录、版本与实际可用性仍需按[开发入口](README.md)核对。gh 用于远端协作，Go 用于构建，原生 Codex 用于集成测试。缺失时仍可编辑源码。路径或 Git 错误返回 2。

预检的 `readiness.tools.python` 只检查当前工作树的项目解释器；缺失时先运行 `uv sync`，仅在本机已有 Python 3.12.12 且缓存可用时才加 `--offline --no-python-downloads`，必要时按同步输出诊断缓存问题。Go、gofmt、uv 以及 Go 模块缓存、uv 缓存和 uv Python 目录继续独立报告。项目环境缺失不阻止直接编辑源码或阅读文档。

插件损坏时从终端运行独立入口，使用 Git 和 gh 提交修复。见[独立安装和回滚](../user/PLUGIN.md#独立安装和回滚)。脱离仓库的 `build_plugin.py prepare` 与 `scripts/recover.py status` 只依赖宿主 Python 3.12 标准库，不需要项目 `.venv`；Windows 插件包的 `RelayFinch.cmd` 则使用包内嵌的 CPython 运行时，二者都不应改用开发 `.venv` 的路径验证。恢复脚本只依赖 Python 标准库和原生 Codex CLI。每个 CODEX_HOME 独立保存状态，操作系统文件锁串行化写操作。切换前原子替换状态文件，先记录 pending，再用 CLI 切换市场。只有安装回执和缓存校验都通过才标记 ready。confirm 按 Go 的 scopeFor 编码核对新线程和探测结果。它依赖操作者提供真实探测结果，不提供签名认证。

Windows 运行 `./scripts/worker-test.ps1 python -m unittest discover -s scripts`，Linux 运行 `.venv/bin/python -I -B -m unittest discover -s scripts`，使用临时仓库、合成账本和模拟 CLI。CI 的版本作业与双平台原生测试作业都将 `astral-sh/setup-uv` 固定到提交 `d0cc045d04ccac9d8b7881df0226f9e82c39688e`（v6）并使用 uv 0.9.18，不使用 setup-python。两个作业都调用[共用脚本](../../scripts/ci-python.ps1)显式读取 `.python-version`，以 `uv sync --frozen --python <版本>` 创建环境，再打印并强制核对 `sys.version_info[:3]`、项目解释器路径与项目环境前缀 `sys.prefix`，任一不符即失败，随后才运行测试。临时 Home 安装、自检和首次安装撤销按发布包运行时执行。预检只查询任务占用，不能锁住其他进程后续派发。安装期间应暂停提交新任务。
