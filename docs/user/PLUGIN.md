# 安装 RelayFinch 插件

在项目所在的主机上操作。Windows x64 和 Linux x86_64 均需要原生 Codex CLI。使用 SSH 时，请在远端准备插件和凭证，先确认客户端能在远端运行插件。不要复制其他主机的密钥、账本或私有配置。

## 选择安装方式

| 已有文件 | 需要的工具 | 从哪里开始 |
| --- | --- | --- |
| 源码 | Python 3.12、Go 1.26 | 在仓库根目录运行构建命令 |
| 带有 `market` 目录的预编译包 | Python 3.12 | 在解压目录运行 `prepare` 命令 |
| 已为本机和当前 `CODEX_HOME` 准备好的插件市场 | 无需编译工具 | [直接安装](#安装插件)，使用已有市场目录 |

默认包只有环境检查和任务查询功能。如果还要创建任务，请在下面选定的构建或 `prepare` 命令末尾加上 `--dispatch`。安装委派包后仍需[为项目授权](#项目授权)。

委派包会请求客户端将 `OPENCODE_API_KEY` 传给本地 MCP 进程。请在执行主机上安全配置该环境变量，确保启动 Codex 的进程能读取它。不要把密钥写进命令参数、项目文件、聊天或日志。

## 准备本地插件市场

选择与本机匹配的命令。市场目录必须是尚不存在的可信路径，放在工作区和发行包之外。安装时使用的 `CODEX_HOME` 必须与准备时一致。直接安装 `market` 模板或省略源码构建的 `--cache-home` 可能导致插件无法启动。

### Windows（PowerShell 7）

```powershell
$targetHome = if ($env:CODEX_HOME) { $env:CODEX_HOME } else { Join-Path $HOME '.codex' }
$market = Join-Path $HOME 'relayfinch-local-0.2.0'
```

从源码构建时运行

```powershell
python -I build_plugin.py windows $market --cache-home $targetHome
```

如果使用预编译包，改为运行

```powershell
python -I build_plugin.py prepare $market --cache-home $targetHome
```

### Linux

```sh
targetHome="${CODEX_HOME:-$HOME/.codex}"
market="$HOME/relayfinch-local-0.2.0"
```

从源码构建时运行

```sh
python3 -I build_plugin.py linux "$market" --cache-home "$targetHome"
```

如果使用预编译包，请在解压时保留 `bin/relayfinch` 的执行权限，改为运行

```sh
python3 -I build_plugin.py prepare "$market" --cache-home "$targetHome"
```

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

使用 `relayfinch_status` 按 `task_id` 或 `request_id` 查询详情时，`untrusted_summary` 返回新交付的完整摘要。旧账本中已截短的摘要不会自动补全。摘要来自模型，评审前请核对实际改动与执行证据。

## 项目授权

**授权后，Codex 可以在许可范围内将任务交给 OpenCode Go 的 `deepseek-v4.1-flash`。** 任务说明、模型读取的工作区内容和命令结果都可能外发。只读任务也会消耗额度，写入限制无法隔离所有读取。无法隔离敏感资料时，请勿授权。

请在终端切换到要授权的项目根目录。下列路径适用于 0.2.0。请沿用准备市场时的终端，或先将 `targetHome` 设为实际的 Codex 配置目录。

**Windows**

```powershell
$relayfinch = Join-Path $targetHome 'plugins/cache/relayfinch-local/relayfinch/0.2.0/bin/relayfinch.exe'
& $relayfinch self-check
```

**Linux**

```sh
relayfinch="$targetHome/plugins/cache/relayfinch-local/relayfinch/0.2.0/bin/relayfinch"
"$relayfinch" self-check
```

`self-check` 用临时账本、模拟凭证和本机回环服务检查读写边界，不授予权限。退出码 `0` 表示通过，`1` 表示本地运行错误，`2` 表示权限边界检查失败。失败时请保持委派关闭。

自检通过后，按需要**只选一条**。授权命令会再做一次自检，通过后才保存许可。

| 允许的操作 | PowerShell | Linux shell |
| --- | --- | --- |
| 只读探索 | `& $relayfinch project-authorize read-only confirm-opencode-go` | `"$relayfinch" project-authorize read-only confirm-opencode-go` |
| 探索和工作区写入 | `& $relayfinch project-authorize workspace-write confirm-opencode-go` | `"$relayfinch" project-authorize workspace-write confirm-opencode-go` |

再次调用 `relayfinch_probe`，确认 `project_permission` 与选择一致、`self_check=passed` 且 `dispatch_enabled=true`。现在可以[试一次只读探索](GUIDE.md#从查询到修改)。

许可绑定主机、系统用户、实际目录、供应商、模型和数据范围。同目录的新会话可以沿用许可。更换工作树、更新 CLI、插件或资源配置后，请重新核对。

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

项目配置或 Hook 可能影响任务隔离时，程序也会拒绝执行。请检查项目配置，避免删除用户设置或放宽权限。探测通过后，预算、活跃任务数和供应商额度仍可能限制新任务。

## 完成通知

通知可选。先运行 `& $relayfinch plugin-hooks plan` 查看配置，确认后运行 `& $relayfinch plugin-hooks apply`，再在客户端审阅并信任 Hook。Linux shell 请将 `& $relayfinch` 换成 `"$relayfinch"`。

`PostToolUse` 异步跟踪任务，`UserPromptSubmit` 在后续请求时补充提示。通知不会恢复任务或确认事件。未收到提示时可用 `relayfinch_status` 查询。

## 升级、切换安装包或卸载

默认包和委派包共用插件名和版本号。切换时请先卸载，以免客户端沿用缓存。

1. 核对运行中的任务，等待完成或请求中断。按需撤销各项目的许可。
2. 如果启用了通知，运行 `& $relayfinch plugin-hooks restore`（Linux 为 `"$relayfinch" plugin-hooks restore`）。配置被手动修改过时，工具会拒绝覆盖，请先比较差异。
3. 在客户端卸载插件，或执行 `codex plugin remove relayfinch@relayfinch-local`。如需更换来源，在客户端移除原市场。
4. 如需升级或回退，使用可信版本在新目录准备市场，再安装并核对权限。

卸载保留 `~/.relayfinch` 中的历史记录和已单独安装的 Skill。请避免同时启用独立 Skill 和插件触发器。
