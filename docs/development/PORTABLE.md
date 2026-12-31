# 便携版构建与验收

[ADR-006](decisions/006-portable-service.md) · [安装说明](../user/PORTABLE.md) · [任务 #76](https://github.com/doladola/relayfinch/issues/76)

## 构建

从仓库根运行 `python -I -B scripts/portable.py dist/native`，输出目录必须尚不存在。将环境变量 `RF_ARTIFACTS` 指向该目录后运行 `python -I -B scripts/test_portable.py`。额外设置 RF_CODEX_CLI 为原生 Codex 可执行文件绝对路径会运行本地市场和 App Server 合成会话回归。仅在隔离的开发机运行，确保没有其他便携服务占用单实例锁。

- 正式主程序使用链接参数 `-X main.portable=yes`。普通开发构建和旧归档测试保留 0.2 的管理入口用于回归，不参与 0.3 发布。仅新产物使用程序旁的 config 和 data。升级需同步更新 Windows 主程序和插件 ZIP，原目录的项目授权按主机、用户、项目、许可、模型与原生 Codex 身份复核。
- 插件源在 `plugins/codex/`。打包器从同次构建的程序导出七个工具的定义到 tools.json。清单按包内相对路径加载 adapter.exe。适配器从 stdio 取得 threadId，通常由进程解析实际工作目录。若宿主以插件缓存为工作目录，插件通过本机 Codex App Server 的 thread/list 按调用方 threadId 查询索引，仅解析匹配项的目录和环境信息，不读取对话轮次。无法查询、非本地或有歧义时拒绝派发。每次调用按回环端口 GET /v1/health 并在同一连接 POST /v1/call，JSON 包含 Workspace、Thread、Name 和 Arguments。主程序在对应目录启动短命子进程，复用 MCP 输入验证和原有授权、去重与账本实现。密钥不进 HTTP。探测协议不是身份认证。
- 服务离线时 probe/status 只通过 PATH 调用一次性 query。执行请求仅在连接被拒绝时调用一次 server start，适配器连接阶段限时十秒，失败在进程内冷却 30 秒。POST 后失联按原请求对账，不重发。生命周期命令通过文件锁串行化。停止前在同一连接核对健康响应和安装路径摘要。正在处理的调用、活动任务、未决派发和不可读账本均阻止停服。
- Windows CLI 保留控制台子系统，前台 serve、重定向和退出码保持原样。只有 ZIP 中的 stdio 适配器使用 `-H=windowsgui`，宿主仍通过管道与它通信。验收脚本检查两个成品的 PE 子系统，并实际收发 MCP 消息。后台创建的子进程设置 `CREATE_NO_WINDOW`，保留原有进程组和标准流。
- Windows 通过 Task Scheduler COM 接口创建当前用户任务。按需服务使用 1.6 XML，隐藏窗口标记为 Exec 下的 `HideAppWindow`。旧定义只在显式安装且收据和归属均匹配时更新，启动路径不得修改注册或请求用户确认。运行和删除时核对 .server-task 收据、SID、触发器和操作。无注册时仅允许独立环境直接启动，保留 kill-on-close Job 拒绝路径。系统策略拒绝访问调度器时报告失败。
- 原生验收需单独授权并确保没有运行中的便携服务。将 RF_TEST_SCHEDULER_EXE 指向本次构建的可信 Windows 便携程序绝对路径，执行 `go test ./cmd/relayfinch -count=1 -v -run '^TestServerNativeScheduler$'`。测试隔离副本和端口，注册后通过受限 Job 启动，关闭 Job 后核对 PID、重启、停止并注销。默认测试不注册任务。
- CI 在 Windows 和 Linux 分别构建便携主程序，仅 Windows 打包插件。原包离线回归可单独运行，发布流程不再下载旧安装器运行时。上传的 dist/portable 包含平台文件、SHA256SUMS 和供发布校验的 BUILD.json。发布流程核对 CI 来源、提交、平台、版本和每个文件的摘要，最终附件为两个主程序、一个 Codex ZIP 和合并的 SHA256SUMS。仅在另获发布授权后使用 release 工作流。

## Windows 上游权限与派发（#94）

配合 [ADR-007](decisions/007-upstream-permissions-and-tasks.md) 和 [原生协议实验](CODEX_PERMISSIONS.md) 阅读。插件从 stdio 管道取得宿主程序路径，在每次工具调用时解析 Codex 的 `codex/sandbox-state`。只接受已知的 managed、restricted 文件与网络配置，核对本地 file URI 对应的真实工作目录。只有项目根目录明确可写才映射写入。额外可写根不下传。未知例外、拒绝规则或两份元数据冲突时拒绝。read-only 表示禁止写入，不能保证只读项目文件。

1. 打包时先构建适配器，把文件 SHA-256 嵌入主程序。向服务提交任务前，插件检查已连接回环端口的进程是否来自选中的程序路径。服务根据 Windows TCP 连接两端、进程用户和适配器摘要验证请求。内部调用再核对标准流来自同一主程序。构建时没有嵌入摘要的主程序不接受插件派发。Linux 没有配套插件，独立 CLI 不依赖此通道。
2. 上游只发送原生 CLI 路径、文件权限上限和签发时间。宿主路径必须匹配已有项目许可，项目记录仍核对供应商、端点、模型、数据范围、主体、目录和程序自检。将修订和当前作用域绑定到本次调用，入账时再核对修订、预算和暂停状态。记录签发时间及实际权限，不保存原始沙箱元数据。首次外发仍需明确同意，工具参数不能授予权限。
3. 本次派发凭据自生成起 120 秒内可用于启动，超时不能发起模型轮次。此期限不改变任务运行时限。启动与续派在 turn/start 前核对返回的权限、网络和额外写入根。回执丢失后只按原作用域和请求编号查询。撤销阻止下一次派发，不自动中断在途工作。
4. 这是可信单用户机器上的进程校验。无法防御同账户任意代码控制、二进制替换或宿主失陷。查询、停止服务和独立 CLI 没有获得通用身份认证。没有引入工作树继承、自动创建外发许可或后台审批。

运行 `go test ./... -run TestUpstream -count=1` 验证映射、撤销、收窄、预算与拒绝路径。使用本页的 RF_CODEX_CLI 便携验收，在临时 Home 下由真实 App Server 调用插件，核对缺少项目许可时的拒绝。构建测试替换注册表读取，保留适配器摘要检查。无需真实凭证或模型。

## 主控任务指南（#95）

[配置示例和旧文件迁移](../user/PORTABLE.md#为主控配置任务指南)对应 [ADR-007](decisions/007-upstream-permissions-and-tasks.md)。通过现有 probe 的 `include_tasks` 读取指南。普通探测不解析项目模板。项目文件通过 Go 的 `os.Root` 读取，不接受链接或旧权限字段。账本保存来源、实际模型、等级和本次升级选择，配置摘要包含选中的定义。同一请求号改变升级标记会冲突。旧请求省略标记时保持原去重格式。

`go test ./cmd/relayfinch -run TestControllerTask -count=1 -v` 验证覆盖、迁移、拒绝路径、提示隔离和续派。Windows 便携包测试还通过适配器检查自定义用户指南、项目覆盖与删除后回退，不启动 Worker。

## Windows 桌面记录

用户已通过本机目录的新增入口上传 Skill ZIP，连接并调用 zip-check 返回 RF_ZIP_OK。独立 rf-mcp-probe 随包 EXE 的 rf_zip_ping 返回了匹配本次构建的随机校验码。两次均不需要用户手动解压、注册市场或改缓存。CLI 直接接收 ZIP 的两个入口仍拒绝。桌面版本、底层是否经过云端、卸载和正式包真实用户环境验收尚未确认。

### 更新后的窗口验收

在获准的隔离桌面上记录冷启动前的前台窗口，依次测试离线 probe、首次执行、在线查询、空闲退出后重新启动。观察任务栏、终端标签页和输入焦点，覆盖正常路径及未授权拒绝。手工从终端运行 CLI，确认重定向和失败退出码仍可用。旧任务首次运行应返回升级提示，不得弹窗、改写任务或启动可见进程。显式安装更新后重新检查。COM 内存往返与 PE 检查无法替代这些观察。
