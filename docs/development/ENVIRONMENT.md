# 独立开发环境

从仓库根目录运行，使用 Git、Python 3.12+ 和 PowerShell 7。Windows 入口优先使用 PATH 中的 Python（跳过商店占位程序），也可通过 uv 离线查找已安装的 3.12。Linux 直接用 python3。

| 操作 | Windows | Linux |
| --- | --- | --- |
| 查看目录、当前分支及提交 | `./scripts/dev.ps1 status` | `python3 -I scripts/dev.py status` |
| 检查工具能否在 PATH 中找到 | `./scripts/dev.ps1 doctor` | `python3 -I scripts/dev.py doctor` |
| 创建缺少的本机目录 | `./scripts/dev.ps1 setup` | `python3 -I scripts/dev.py setup` |

先看 status，核对路径后再执行 setup。对普通克隆及其关联工作树，脚本从共享 Git 目录定位主仓库。setup 仅补目录，保留已有文件，拒绝路径冲突、符号链接和 Windows 目录联接。无需安装或启动 RelayFinch。不会下载依赖、登录、启用 Hook、读取账本或请求项目授权。

[恢复入口](RESUME.md)默认只读。local/state 无写权限时仍可使用 Git 和 GitHub，不必调整 GUI 来源或运行 setup。

## 布局

全新环境可在空的项目父目录中运行 `git clone git@github.com:doladola/relayfinch.git main`，进入 main 后执行上述步骤。以主克隆的**目录名**选择布局。

| 主克隆 | 任务工作树目录 | 本机数据 |
| --- | --- | --- |
| RelayFinch/main | RelayFinch/worktrees | RelayFinch/local |
| RelayFinch | RelayFinch-worktrees | RelayFinch-local |

已有克隆沿用第二行，不移动已有工作树或改变客户端路径。其他目录名同样使用目录名作为前缀。新建工作树和清理使用同一布局，见[开发流程](WORKFLOW.md)。local 下为状态、缓存、下载、日志、恢复和工具预留目录。不要把密钥、账本或会话原文存到这里。目录存在不代表已有可恢复的备份。

## 结果与故障处理

标准输出为单个 JSON 对象。成功返回 0。doctor 在 PATH 找不到 Git、gh、Go 或 codex 时返回 1。Windows 下会额外检查 GitHub CLI 默认安装位置和用户目录 .relayfinch-dev/go/bin。outside_path 表示发现程序但当前终端无法按名称使用，missing 表示未找到。不会执行这些候选程序或修改 PATH。仅检查可发现性，登录、版本与实际可用性仍需按[开发入口](README.md)核对。gh 用于远端协作，Go 用于构建，原生 Codex 用于集成测试。缺失时仍可编辑源码。路径或 Git 错误返回 2。解释器本身缺失时先修复 Python 环境。

插件损坏时从终端运行独立入口，使用 Git 和 gh 提交修复。见[独立安装和回滚](../user/PLUGIN.md#独立安装和回滚)。恢复脚本只依赖 Python 标准库和原生 Codex CLI。每个 CODEX_HOME 独立保存状态，操作系统文件锁串行化写操作。切换前原子替换状态文件，先记录 pending，再用 CLI 切换市场。只有安装回执和缓存校验都通过才标记 ready。confirm 按 Go 的 scopeFor 编码核对新线程和探测结果。它依赖操作者提供真实探测结果，不提供签名认证。

运行 `python -I -m unittest discover -s scripts`，使用临时仓库、合成账本和模拟 CLI。双平台离线 CI 还在临时 Home 运行原生安装、自检和首次安装撤销。预检只查询任务占用，不能锁住其他进程后续派发。安装期间应暂停提交新任务。
