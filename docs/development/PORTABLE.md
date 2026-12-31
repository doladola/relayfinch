# 便携版构建与验收

[ADR-006](decisions/006-portable-service.md) · [安装说明](../user/PORTABLE.md) · [任务 #76](https://github.com/doladola/relayfinch/issues/76)

## 构建

从仓库根运行 `python -I -B scripts/portable.py dist/native`，输出目录必须尚不存在。将环境变量 `RF_ARTIFACTS` 指向该目录后运行 `python -I -B scripts/test_portable.py`。额外设置 RF_CODEX_CLI 为原生 Codex 可执行文件绝对路径会运行本地市场和 App Server 合成会话回归。仅在隔离的开发机运行，确保没有其他便携服务占用单实例锁。

- 正式主程序使用链接参数 `-X main.portable=yes`。普通开发构建和旧归档测试保留 0.2 的管理入口用于回归，不参与 0.3 发布。仅新产物使用程序旁的 config 和 data。升级只替换二进制，原目录的项目授权按主机、用户、项目、许可、模型与原生 Codex 身份复核。
- Windows 主程序保持控制台子系统，以保留 CLI 输出、JSON 管道、前台 `serve` 及交互式 cmd/PowerShell 的等待与退出码行为（GUI 子系统会被交互式 shell 提前返回）。按需任务使用 Task Scheduler 1.6 XML，在 Exec 动作中写入 `<HideAppWindow>true</HideAppWindow>` 隐藏后台服务窗口，并把它纳入任务归属校验。旧版任务可显式安装更新或卸载。桌面启动器还允许主程序弹窗请求更新，确认后再次比对收据和定义，仅更新匹配的已有任务。后台派生的 `portable-call`、自检、Worker/代理与插件查询子进程同样使用 `CREATE_NO_WINDOW`，避免从隐藏或无控制台父进程启动时闪窗。
- 插件源在 `plugins/codex/`。打包器从同次构建的程序导出七个工具的定义到 tools.json。清单按包内相对路径加载 adapter.exe。适配器从 stdio 取得 threadId，通常由进程解析实际工作目录。若宿主以插件缓存为工作目录，插件通过本机 Codex App Server 的 thread/list 按调用方 threadId 查询索引，仅解析匹配项的目录和环境信息，不读取对话轮次。无法查询、非本地或有歧义时拒绝派发。在线核心调用按回环端口 GET /v1/health 并在同一连接 POST /v1/call，JSON 包含 Workspace、Thread、Name 和 Arguments。主程序在对应目录启动短命子进程，复用 MCP 输入验证和原有授权、去重与账本实现。密钥不进 HTTP。探测协议不是身份认证。
- 服务离线时 probe/status 只通过 PATH 调用一次性 query。执行请求仅在连接被拒绝时调用一次 server start，只读连接及健康检查限时十秒，执行连接为旧任务更新确认留出最多 90 秒，失败在进程内冷却 30 秒。POST 后失联按原请求对账，不重发。生命周期命令通过文件锁串行化。停止前在同一连接核对健康响应和安装路径摘要。正在处理的调用、活动任务、未决派发和不可读账本均阻止停服。
- Windows 通过 Task Scheduler COM 接口创建当前用户任务，不覆盖未确认归属的同名任务。运行和删除时核对 .server-task 收据、SID、触发器和操作。无注册时仅允许独立环境直接启动，保留 kill-on-close Job 拒绝路径。系统策略拒绝访问调度器时报告失败。
- 原生验收需单独授权并确保没有运行中的便携服务。将 RF_TEST_SCHEDULER_EXE 指向本次构建的可信 Windows 便携程序绝对路径，执行 `go test ./cmd/relayfinch -count=1 -v -run '^TestServerNativeScheduler$'`。测试隔离副本和端口，注册后通过受限 Job 启动，关闭 Job 后核对 PID、重启、停止并注销。默认测试不注册任务。
- CI 在 Windows 和 Linux 分别构建便携主程序，仅 Windows 打包插件。原包离线回归可单独运行，发布流程不再下载旧安装器运行时。上传的 dist/portable 包含平台文件、SHA256SUMS 和供发布校验的 BUILD.json。发布流程核对 CI 来源、提交、平台、版本和每个文件的摘要，最终附件为两个主程序、一个 Codex ZIP 和合并的 SHA256SUMS。仅在另获发布授权后使用 release 工作流。

## Windows 桌面确认（#90）

- Windows 便携版适配器在七个核心工具之外本地注册 `relayfinch_request_consent`。适配器解析当前会话目录后，直接调用主程序的 `project-consent`。这个操作不经过 HTTP，不接受调用方提供的目录或确认结果。主程序核对物理路径，原生弹窗默认取消，只有用户同意才执行离线自检、复核环境并沿用原项目许可存储。开发默认请求项目读写，普通文件操作无需另行确认。旧版插件仍为 2 或 7 个工具。
- 升级桌面验收请在已获授权的隔离环境进行。用旧版自有任务冷启动，先取消更新，核对无启动、无改写。再允许更新并观察空闲停服、冷启动、自检和查询均无终端。新项目先取消外发，核对无许可、无模型请求，再确认读写并复查 probe。切换目录、拒绝升级只读许可、关闭窗口和取消重试后核对状态。自动测试只做内存 XML 往返、模拟用户决定和临时账本检查。

## Windows 桌面记录

用户已通过本机目录的新增入口上传 Skill ZIP，连接并调用 zip-check 返回 RF_ZIP_OK。独立 rf-mcp-probe 随包 EXE 的 rf_zip_ping 返回了匹配本次构建的随机校验码。两次均不需要用户手动解压、注册市场或改缓存。CLI 直接接收 ZIP 的两个入口仍拒绝。桌面版本、底层是否经过云端、卸载和正式包真实用户环境验收尚未确认。
