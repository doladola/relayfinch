# 验证范围与沙箱排查

## 已验证的基线

2026-12-21，代码基线 `2393f9f`，插件 0.2.0。Windows amd64，Go 1.26.9、Python 3.12.12、原生 Codex CLI 0.178.0-alpha.5。使用独立的本地 Git 克隆、工具链目录、模块缓存和编译缓存。下载并校验依赖后关闭模块下载，禁用付费和压力测试。

| 场景 | 结果 | 能说明什么 |
| --- | --- | --- |
| go mod verify、go vet、默认 Go 测试 | 通过，测试耗时约 117 秒 | 仅凭版本库文件和已准备好的依赖可以运行，未用旧项目目录、旧账本或旧发行包 |
| 默认插件 | 两个工具，13 次直接调用、3 次模拟只读回合、6 次回环请求 | 临时 Home 中安装、查询、禁用、重装与卸载通过 |
| 委派插件 | 六个工具，8 次回环请求，拒绝一次派发 | 拒绝后未启动 Worker，离线自检、项目许可与撤销通过，授权测试创建零任务 |
| Windows 和 Linux amd64 | CLI 与插件均构建成功 | Windows 已做运行验证，Linux 本次仅交叉编译 |

**路径限制。** 在 Windows 应用重定向的深层目录中，默认插件通过，委派测试在 project-authorize 返回非零退出码。同一版本在短路径的普通用户目录中通过两套插件测试。路径长度、重定向和目录访问条件尚未分别验证，不能据此断定唯一根因。

## 回归用例索引

在 [cmd/relayfinch](../../cmd/relayfinch/) 中搜索用例名。有关联的用例可用 `go test -count=1 -run 'TestLostAck|TestResume' ./cmd/relayfinch` 单独复测。

| 风险 | 优先复测 |
| --- | --- |
| Windows 普通终端找不到 Desktop 自带的 CLI、优先选中了项目内的程序 | TestFindCodexWindows |
| 长摘要丢失末尾内容或脱敏失效 | TestDeliveryValidation、TestMCPDispatch |
| 空库检查产生写入、身份串用、并发读退化 | TestMCPIdentity、TestMCPConcurrentReaders、TestMCPReadLegacy |
| 审批绕过、项目配置影响程序选择 | TestProjectGuards、TestProjectBlockedAtRepositoryBoundary、TestAllowedPathFiltersWorkspace |
| 丢失回执、重复执行、通知乱序 | TestLostAck、TestResume、TestMCPOutOfOrderNotifications、TestHookTimeoutRecovery |
| 临时目录泄漏、缓存越界、意外继承凭证 | TestShell、TestScratchIsolation、TestScratchCleanup、TestGoModCacheForwarding |
| 并发冲突、误停其他任务、预算与耗时 | TestCapacity、TestKillOne、TestUsageBudgetAndDashboard、TestUsageDuration |

## Windows CLI 发现与摘要回归

在独立的 Windows 测试进程中使用临时 Home，保留指向 Desktop 安装位置的 `LOCALAPPDATA`。从该进程的 `PATH` 移除 Codex，确认 `Get-Command codex.exe` 找不到命令后，用新构建的 RelayFinch 运行 `doctor` 和 `self-check`。检查 `cli` 指向预期的 Desktop 程序，代理可用，两个模板均通过离线检查。无需为实际项目授权。

`TestMCPDispatch` 使用回环服务返回超过 400 个字符的摘要，包含中文、表情和末尾标记。断开后复用原请求编号，核对只执行一次，且按请求编号查询的摘要与模拟服务返回值完全一致。

## 区分运行环境与产品行为

1. 在临时工程中确认执行身份、真实工作目录、原生 CLI 版本和可用的回环端口。记录失败阶段，区分进程启动、沙箱命令、服务响应和结果评审。
2. 先在正常用户终端运行最小用例，再与嵌套沙箱对照。历史实验中 Windows 内层创建受限令牌曾在命令启动前失败。Linux 嵌套环境曾无法访问套接字目录或监听回环端口。这类失败不能证明供应商不可用。
3. 自检应当验证只读任务不能写入、开发任务能写入指定文件、两种任务都不能越界写入，且工具进程没有模型密钥。检查退出码及磁盘证据，不能只看模型的完成消息。
4. 如失败，使用独立的短路径和临时用户目录复测。保留拒绝行为，不修改系统 ACL、不放宽项目授权。报告环境差异时去除主机名、用户名、完整目录、任务及会话标识。

上述结果不覆盖真实付费服务、生产桌面通知、SSH 断线或清空环境后使用绝对路径的恶意程序。
