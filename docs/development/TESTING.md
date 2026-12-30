# 运行测试

> 0.3 主程序和插件的当前构建、通信及验收见[便携版开发说明](PORTABLE.md)。下文如涉及原安装器、恢复包或多版本管理，仅用于旧版回归。

先阅读[开发环境说明](README.md)。请在仓库根目录运行以下命令。需要 Go 1.26、uv 和原生 Codex CLI；新克隆没有项目解释器时先运行 `uv sync` 创建项目 `.venv`，仅在本机已有 Python 3.12.12 且 uv 缓存可用时使用离线命令 `uv sync --offline --no-python-downloads`（普通本地同步不要设置 `UV_NO_CONFIG`；通过 `worker-test.ps1 uv` 同步时需显式传入 `.python-version` 的值）。文档中的项目解释器路径为 Linux 的 `.venv/bin/python`；Windows 使用 `.venv/Scripts/python.exe`，或通过 `./scripts/worker-test.ps1 python`（入口自动附加 `-I -B`）。

## Windows 插件 ZIP 实验（#76）

在仓库根目录运行 `.venv/Scripts/python.exe -I -B scripts/probe_plugin_zip.py`。输出 `dist/rf-zip-probe.zip`，仅含根清单和一个返回 `RF_ZIP_OK` 的 Skill。每种安装方式各用一个临时 Codex Home，不启动模型、MCP 或 RelayFinch。脚本退出 0 表示实验完成，直装是否成功看 `direct verified` 或 `direct ZIP rejected by CLI`。

Windows 原生 Codex CLI `0.180.0-alpha.5.1` 实测结果如下。

| 入口 | 结果 |
| --- | --- |
| `codex plugin add <ZIP>` | 退出 1，要求指定 Marketplace |
| `codex plugin marketplace add <ZIP>` | 退出 1，本地来源必须是目录 |
| 同包解压至临时 Marketplace，再按插件 ID 安装 | 退出 0，核对插件 ID、安装位置和 Skill 字节内容通过 |

解压仅作对照。清单要带 Agent Plugins 的 `$schema`，本次去掉它后安装报 `missing plugin.json`。

**Windows 桌面端 Skill 已验证。** 用户截图记录的路径为设置 → 外挂程序 → 浏览目录（本机）→ 新增，上传 ZIP 后点击连接。`rf-zip-probe` 0.1.0 已安装，客户端读取 `zip-check` 后返回 `RF_ZIP_OK`。用户无需解压或手动注册 Marketplace。界面无法确认是否经云端传输或创建私有副本。客户端版本、卸载和纯离线安装仍未验证。

### Windows ZIP 内的原生 MCP 程序

运行 `.venv/Scripts/python.exe -I -B scripts/probe_plugin_zip.py --mcp`，生成独立的 `dist/rf-mcp-probe-windows-amd64.zip`。仅含根目录的 `plugin.json`、`mcp.json` 和 `bin/rf-mcp-probe.exe`。无 Skill、网络访问或派发能力。每次构建产生新的校验码，同名旧包的结果不能用于本次验收。

1. 脚本将 ZIP 解压到含中文和空格的临时目录，从其他工作目录启动程序，检查握手、唯一工具、未知工具拒绝及校验码。另在 Windows Codex CLI 0.180.0-alpha.5.1 临时 Home 中对照测试，同包解压注册本地 Marketplace 后，App Server 按原始相对路径发现工具，调用结果匹配。未改写清单或绑定缓存路径。
2. 桌面端用相同入口直接导入新 ZIP，连接并在新对话中仅调用一次无参数工具 `rf_zip_ping`。记录客户端版本、工具名和原始回执。若只看到安装成功，仍不能判为工具可用。
3. 在对话外比较回执与 `dist/rf-mcp-probe-windows-amd64.expected.txt`。不要提前提供校验码。找不到工具时记录原始错误，不手动执行程序或调整缓存。卸载另行验证。

## Windows Worker 离线测试

在仓库根目录用 PowerShell 7 运行[测试入口](../../scripts/worker-test.ps1)。派发时按改动替换文件、包和用例名。Worker 负责定向验证，主控独立复验，完整回归仍交给 CI。

```powershell
./scripts/worker-test.ps1 gofmt -l cmd/relayfinch/progress.go
./scripts/worker-test.ps1 go test -v -count=1 -run '^TestProgress' ./cmd/relayfinch
./scripts/worker-test.ps1 python -m unittest discover -s scripts -p test_worker_tools.py -v
./scripts/worker-test.ps1 uv run --offline python -V
```

入口支持 `go`、`gofmt`、`python` 和 `uv`。`python` 只运行项目解释器 `.venv/Scripts/python.exe`（Linux 为 `.venv/bin/python`），并固定附加 `-I -B`；缺失时返回 127 并提示先运行 `uv sync`（仅在本机已有 3.12.12 且缓存可用时离线），不会扫描 PATH、Microsoft Store 别名、`%APPDATA%\uv\python` 或其他 uv Python。`--help` 打印用法和该环境提示。`go`、`gofmt`、`uv` 保持原有查找、边界和离线设置：优先 PATH 中的原生程序，跳过相对路径、仓库内程序和 Windows 商店占位；回退查找仍包括 `%USERPROFILE%\.relayfinch-dev\go\bin`、`%USERPROFILE%\.local\bin\uv.exe` 与 `%USERPROFILE%\.cargo\bin\uv.exe`。Go 优先复用已有模块缓存，可回退到 `%USERPROFILE%\.relayfinch-dev\modules`；子进程使用临时 APPDATA，禁用模块下载与自动切换工具链。uv 固定 `UV_NO_CONFIG=1`、`UV_OFFLINE=1`、`UV_PYTHON_DOWNLOADS=never`，只保留调用者已有的安全绝对 `UV_CACHE_DIR`、`UV_PYTHON_INSTALL_DIR`，否则在目录存在时回退到 `%USERPROFILE%\.relayfinch-dev\uv-cache` 与 `%APPDATA%\uv\python`，相对路径和仓库内缓存会被忽略或移除。通过该 wrapper 同步项目环境时必须显式传入 `.python-version` 的值，例如 `./scripts/worker-test.ps1 uv sync --python ((Get-Content -Raw .python-version).Trim())`（仅缓存已就绪时）；普通本地初始化仍直接运行 `uv sync`。保留 Worker 的临时目录和编译缓存。脚本不扩展系统 PATH、不加载用户配置、不改变系统设置。

检查每条命令的 `$LASTEXITCODE`。入口用法错误返回 2，缺工具或启动失败返回 127 并输出 `worker-test:` 诊断，启动后透传工具退出码。确认 gofmt 没有列出文件、测试确实匹配并执行。合成测试需要 PowerShell 7 和 .NET Framework 的 csc，跳过需单独报告。`test_worker_tools.py` 用合成可执行文件核对项目 Python 固定入口、无宿主回退、同解释器参数与环境、Go/uv 离线发现和缓存回退、仓库与相对路径拒绝以及 2/127/透传退出码；`test_dev.py -k Readiness` 核对项目 Python 就绪和目录、身份、许可/程序变化、自检、凭证、暂停、项目配置冲突与并发、未知字段、工具和离线缓存分类；`test_dev.py -k ProjectEnvironment` 核对 `.python-version` 单补丁锚点、Python 系列约束、CI 固定 SHA 与共用 `ci-python.ps1` 校验，以及 wrapper 保留 `UV_NO_CONFIG=1` 等隔离设置。`test_dev.py -k Standalone` 与 `test_recover.py -k Standalone` 在隔离环境中用宿主 Python 3.12 标准库验证 `build_plugin.py prepare` 和 `recover.py status`，不依赖项目 `.venv`。

## Windows 插件包安装回归

Windows 的 `ci.py prepare` 还会在 Codex 压缩包旁下载 [CPython 3.14.11 的 Windows x64 嵌入包](https://www.python.org/downloads/release/python-31411/)。请使用新目录，保留两个文件。下载和离线打包时均核对 [embedded.py](../../scripts/embedded.py) 中固定的 SHA-256。仅 Windows 插件 ZIP 包含运行时和许可文件。包内 `market_digest` 用来检查解压后的内容，用户仍须从可信来源核对整个 ZIP。

Windows 作业用独立短路径 Home 和精简 PATH，从解压后入口执行状态查询、安装与撤销。合成测试覆盖 CLI 查找、占用拒绝、损坏包、确认、升级中断和回退。发布前仍需人工检查双击菜单、真实 Desktop 新会话的确认提示和关闭客户端后的恢复体验。不要在日常工作账号运行安装回归。

## 跨会话恢复

运行 `./scripts/worker-test.ps1 python -m unittest discover -s scripts`（Windows）或 `.venv/bin/python -I -B -m unittest discover -s scripts`（Linux），以及 `pwsh -NoProfile -File scripts/test-issue.ps1`。测试使用临时仓库、模拟 GitHub 和合成安装状态；`issue-pr.ps1` 也只使用项目 `.venv` 解释器。手工验收时在新的 GUI 工作树执行[恢复查询](RESUME.md)，核对分离 HEAD、已有任务、远端 SHA、版本差异及无插件和状态不可写时的降级。确认未创建文件、未执行重试或授权。

手机单次委派的合成验证和真实客户端边界见[手机确认实验](MOBILE.md)。

## 自动化离线回归

[GitHub Actions 工作流](../../.github/workflows/offline.yml) 在推送到 `main`、提交拉取请求或手动触发时运行。Windows Server 2025 和 Ubuntu 22.04 分别运行原生 amd64 测试，一端失败不会取消另一端。工作流只有仓库内容读取权限，不需要模型密钥。每个原生作业限时 25 分钟。版本作业与双平台原生测试作业都在 checkout 后将 `astral-sh/setup-uv` 固定到提交 `d0cc045d04ccac9d8b7881df0226f9e82c39688e`（v6）并使用 uv 0.9.18，不使用 `setup-python`。两个作业都调用[共用脚本](../../scripts/ci-python.ps1)读取根目录 `.python-version`，以 `uv sync --frozen --python <版本>` 创建环境，再打印并强制检查 `sys.version_info[:3]`、项目解释器路径与 `sys.prefix`，任一偏离即失败；随后以项目解释器运行 `unittest discover -s scripts`、`ci.py` 等全部 Python 入口。

在仓库根目录使用 [CI 入口](../../scripts/ci.py) 复现。先创建项目环境（新克隆先 `uv sync`；仅在本机已有 Python 3.12.12 且缓存可用时用 `uv sync --offline --no-python-downloads`），准备 Go 1.26 和可写的用户目录，Windows 还需 PowerShell 7。使用全新的压缩包路径。

```sh
.venv/bin/python -I -B scripts/ci.py prepare ../codex-ci.tgz
.venv/bin/python -I -B scripts/ci.py test ../codex-ci.tgz
```

Windows 将 `.venv/bin/python` 换为 `.venv/Scripts/python.exe`。`scripts/ci.py` 与 `scripts/package_release.py` 使用当前解释器并通过 `sys.executable` 加 `-I -B` 启动子脚本，开发与打包阶段因此沿用项目 `.venv`。发布包中的 Windows `RelayFinch.cmd` 使用包内 CPython 3.14.11 嵌入运行时，Linux 包直接使用 Go 程序；这些发布运行时与开发 `.venv` 分开验证。脱离仓库的 `build_plugin.py prepare` 和 `scripts/recover.py status` 仍可直接用宿主 Python 3.12 标准库运行。

- `prepare` 需要访问公开依赖源。它下载 Go 模块和当前平台的官方 Codex CLI 包，核对固定的 SHA-512，不安装全局程序。压缩包只供本机复测，勿提交。更新版本时同步核对两个平台的校验值。
- `test` 可复用压缩包和同一 Go 模块缓存。它在独立环境核对校验值，运行格式检查、模块校验、静态检查和默认 Go 测试。随后从当前提交生成[候选包](RELEASE.md)，解压后验证 CLI 和插件。默认清理产物，使用 `--output` 指定新的保留目录。真实服务用例显式跳过，压力开关和模型密钥不传入测试进程。
- 离线阶段关闭 Go 模块下载和工具链自动切换，模型响应来自回环服务。工作流不设置系统防火墙。执行边界测试需要原生 CLI、可用的本机套接字和进程隔离能力。宿主不支持时保留失败结果，按[环境排查指南](VALIDATION.md)定位，不放宽权限。

## 独立 Core 回归

运行 `go test -count=1 -v -run '^TestCore' ./cmd/relayfinch`。用合成归档和模拟 GitHub 回执验证 main 来源、提交和摘要。临时 Home 下测试伪造端点、跨作用域请求、空闲边界、许可延续与拒绝。TestCoreProcess 在能独立启动的主机上保持两个 MCP 客户端连接，跨多次升级、失败、恢复和回滚检查实际运行身份。在绑定退出的 Windows Job 中验证拒绝启动，不能把此分支当作成功脱离宿主的证据。

## 跨版本升级与回滚

从包含完整历史的仓库运行 `.venv/bin/python -I -B scripts/upgrade.py`（Windows 用 `.venv/Scripts/python.exe`）。需要已缓存的 Go 模块和原生 Codex。脚本从 Git 提交 `5ef26bf0b20ade5653a55d1a09b2eb4a17cfc577` 提取 0.2.2 本地候选源码，用其构建脚本生成旧包。独立运行时构建当前工作区，CI 则传入已解压的候选市场。缺少基线或候选版本未递增都会失败。

在一次性 Home 中确认旧版，分别用活动任务和未知账本版本拒绝安装与回滚。真实移除旧市场后中断切换，用归档恢复脚本回滚。再次升级后从缓存的 MCP 配置启动新进程，按新线程核对作用域、授权和自检。两个合成任务各要求两次回环请求、一次命令执行、有效交付及预期文件边界。损坏候选缓存后确认必须失败，回滚核对配置、完整包指纹、合成账本和旧版探测。测试不确认候选为稳定版，以保留回滚目标。

[打包脚本](../../scripts/package_release.py) 在导出校验和及候选目录前运行[升级验收](../../scripts/upgrade.py)。失败会终止原生作业并跳过上传。[发布检查](RELEASE.md) 仍要求同一次 main 推送运行成功且双平台产物齐全。

## 插件与命令行测试

在隔离环境中运行以下 PowerShell 命令。请使用尚不存在的输出目录。Windows 写入和离线 Shell 测试需要正常用户进程。不要在嵌套沙箱失败后放宽 ACL。测试脚本会创建临时 Home，拒绝模型提出的派发请求；Go 集成测试在独立进程中使用回环 Responses 和合成凭证。

`test_plugin.py` 核验默认包的 2 个工具和委派包的 7 个工具。`--approval` 会在无项目许可、无密钥的临时安装中调用 `relayfinch_self_check`，核对两个模板的边界检查结果，确认未创建正式账本、项目许可或工作区文件。`--check-consent` 会另外在临时 Home 中验证 CLI 授权和撤销。

可运行 `go test -count=1 -run "TestMCPToolSetsAndSelfCheckSchema|TestSelfCheck" ./cmd/relayfinch` 单独检查输入限制、身份拒绝时无子进程启动、并发互斥、取消与超时回收、临时目录清理和异常报告处理。这些用例使用辅助进程模拟 CLI。

Dogfood 03 的写入检测和执行汇总可单独离线验证，不需要模型或外部服务：

```powershell
go test -count=1 -run "^(TestWorkspaceWriteTracker.*|TestWorkspaceSnapshotBoundsAndLinks|TestExecutionSummaryAggregatesShellFileChanges|TestFirstWriteTimestampFromCommandChanges)$" ./cmd/relayfinch
```

该命令覆盖原生事件与并发 Shell 批次计数、作用域限制、快照上限与符号链接跳过、`execution_summary` 聚合、首次观察时间，以及不保留原始命令。完整回归与打包由控制器执行。

Dogfood 04/05 的 Shell 已知 `0`/未知省略和状态紧凑查询可单独离线验证：

```powershell
go test -count=1 -run "^(TestWorkspaceWriteTrackerUnknownBatches|TestMCPExecutionSummary|TestMCPStatusCompact)$" ./cmd/relayfinch
```

该命令覆盖已知 `0` 与未知省略、`execution_summary` 聚合，以及 `compact=true` 仅省略详情中的 `evidence`（默认完整响应和列表不受影响）。

运行 `go test -count=1 -run "TestWrapUp|TestProgressEvidence|TestMCPOfflineBoundary" ./cmd/relayfinch` 检查开发模板与收尾机制。回环测试核对真实请求中的 `max` 和 `low`、模板提示、默认 30 分钟和显式 60 分钟截止时间，以及提前完成与重放后的请求计数。用临时配置缩短硬超时，验证仅一次请求、到期中断且不生成成功交付。阶段测试使用模拟发送函数验证两个阈值、去重、原回合绑定及撤权、暂停和预算拒绝。证据测试检查脱敏、任务间指纹隔离、缺失用量和首次文件变更时间。

#58 的定向检查不等待一小时，也不使用短时显式委派触发副作用：显式时限只允许 `develop` 的 1800 或 3600 秒，默认 1800 秒，续派不继承，旧请求默认去重保持兼容，改变时限和 explore 重放会被拒绝且零写入。运行：

```powershell
./scripts/worker-test.ps1 go test -count=1 -run '^(TestTaskTimeoutReservation|TestTaskTimeoutSendDoesNotInherit|TestTaskTimeoutWrapUpWindow|TestDefaultTaskAndHookTimeouts|TestProbeReadiness)$' -v ./cmd/relayfinch
./scripts/worker-test.ps1 gofmt -l cmd/relayfinch/ledger.go cmd/relayfinch/dispatch.go cmd/relayfinch/main.go cmd/relayfinch/mcp.go cmd/relayfinch/timeout_test.go
./scripts/worker-test.ps1 python -m unittest discover -s scripts -p test_worker_tools.py -v
./scripts/worker-test.ps1 python -m unittest discover -s scripts -p test_dev.py -k Readiness -v
```

#47 的共享资源与独立 CLI Skill 移除可离线验证：

```powershell
./scripts/worker-test.ps1 gofmt -l cmd/relayfinch/config.go cmd/relayfinch/main.go cmd/relayfinch/mcp.go cmd/relayfinch/selfcheck_mcp.go cmd/relayfinch/legacy_test.go cmd/relayfinch/resource_test.go cmd/relayfinch/integration_test.go cmd/relayfinch/timeout_test.go
./scripts/worker-test.ps1 go test -v -count=1 -run '^(TestLegacyCLICommandsReportMigrationAndPreserveFiles|TestLegacyHookConfigStillWorks|TestResourcesRequireNewLayoutAndFailBeforeStateWrites)$' ./cmd/relayfinch
./scripts/worker-test.ps1 python -m unittest discover -s scripts -p test_release.py -v
./scripts/worker-test.ps1 python -m unittest discover -s scripts -p test_embedded.py -v
```

上述用例验证旧 `install`、`upgrade`、`rollback`、`uninstall` 输出迁移 JSON 且不改动旧 Skill、本地修改、备份、账本和无关文件；旧 `hook-config` 行为保留；资源只从 `bin` 旁的 `resources` 读取，缺失、只有旧布局、缺模板和损坏 YAML 时在写入状态或派发前明确拒绝。`test_plugin.py` 另验证插件卸载保留临时 Home 中的旧 Skill 和备份。完整回归、原生打包和 CI 由控制器复验。

```powershell
$env:RELAYFINCH_LIVE_A12 = ''
$env:RELAYFINCH_STRESS = ''
go vet ./cmd/relayfinch
go test -count=1 -timeout 7m ./cmd/relayfinch
./.venv/Scripts/python.exe -I -B build_plugin.py windows dist/preview-023
./.venv/Scripts/python.exe -I -B test_plugin.py dist/preview-023
./.venv/Scripts/python.exe -I -B test_plugin.py dist/preview-023 --approval --check-consent
```

### Linux 原生测试

在有原生 Codex CLI 的 Linux 主机上运行。输出目录必须尚不存在。

```sh
unset RELAYFINCH_LIVE_A12 RELAYFINCH_STRESS
go vet ./...
go test -count=1 -timeout 7m ./...
.venv/bin/python -I -B build_plugin.py linux dist/linux-preview
.venv/bin/python -I -B test_plugin.py dist/linux-preview --linux-stdio
.venv/bin/python -I -B test_plugin.py dist/linux-preview
.venv/bin/python -I -B test_plugin.py dist/linux-preview --approval --check-consent
```

如遇授权自检失败，先在独立短路径中复测。详见[验证范围与排查步骤](VALIDATION.md)。

## 可选测试

- **并发测试**默认运行六轮。要在隔离环境运行六十轮五路并发测试，将 `RELAYFINCH_STRESS` 设为 `1`，执行 `go test -count=1 -run '^TestCapacity$' -timeout 15m -v ./cmd/relayfinch`。
- **真实服务测试**仅限 Windows，默认跳过。它会向 OpenCode Go 发送内容、消耗额度并保留私有样本。仅在获得明确外发授权后将 `RELAYFINCH_LIVE_A12` 设为 `authorized`，执行 `go test -count=1 -run '^TestA12$' -v ./cmd/relayfinch`。请独立检查生成的程序和测试结果。

## 桌面客户端

按[Windows Desktop 隔离验收](DESKTOP.md)区分模拟回归、真实会话与清理结果。

## Worker 调试回归

从仓库根目录在隔离的离线测试环境运行 `go test -count=1 -run 'Test(Debug|Trace)|TestMCPDispatch|TestTaskTimeout' ./cmd/relayfinch`。合成回环须只有一次请求，Worker 自报 deadline 时监督进程仍能正常完成。`TestTrace*` 合成事件覆盖输出字节、截断标记、独立可观察工具结果、仅显式模型实收/包装开销、cwd 规范化与绝对/相对路径关联、简单 `pwsh`/`bash` 包装读命令及复杂命令未知、文件级范围分类与跨任务文件标识、逐请求用量与压缩变化、样本上限后的真实峰值序号、首写三层时刻、失败分类、采集时能力声明快照、旧记录、重复事件、容量上限和脱敏；回环用例另核对新报告字段与时间线序号。另查无确认拒绝、作用域、清理、续派不继承、指纹统计、断连记录、截断、脱敏和损坏调试表。不要将个人历史记录复制到夹具。
