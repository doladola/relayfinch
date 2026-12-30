# 便携版构建与验收

[ADR-006](decisions/006-portable-service.md) · [安装说明](../user/PORTABLE.md) · [任务 #76](https://github.com/doladola/relayfinch/issues/76)

## 构建

从仓库根运行 `python -I -B scripts/portable.py dist/native`，输出目录必须尚不存在。将环境变量 `RF_ARTIFACTS` 指向该目录后运行 `python -I -B scripts/test_portable.py`。额外设置 RF_CODEX_CLI 为原生 Codex 可执行文件绝对路径会运行本地市场和 App Server 合成会话回归。仅在隔离的开发机运行，确保没有其他便携服务占用单实例锁。

- 正式主程序使用链接参数 `-X main.portable=yes`。普通开发构建和旧归档测试保留 0.2 的管理入口用于回归，不参与 0.3 发布。仅新产物使用程序旁的 config 和 data。升级只替换二进制，原目录的项目授权按主机、用户、项目、许可、模型与原生 Codex 身份复核。
- 插件源在 `plugins/codex/`。打包器从同次构建的程序导出七个工具的定义到 tools.json。清单按包内相对路径加载 adapter.exe。适配器从 stdio 取得 threadId，通常由进程解析实际工作目录。若宿主以插件缓存为工作目录，插件通过本机 Codex App Server 的 thread/list 按调用方 threadId 查询索引，仅解析匹配项的目录和环境信息，不读取对话轮次。无法查询、非本地或有歧义时拒绝派发。每次调用按回环端口 GET /v1/health 并在同一连接 POST /v1/call，JSON 包含 Workspace、Thread、Name 和 Arguments。主程序在对应目录启动短命子进程，复用 MCP 输入验证和原有授权、去重与账本实现。密钥不进 HTTP。探测协议不是身份认证。
- 服务离线时 probe/status 只通过 PATH 调用一次性 query。执行请求仅在连接被拒绝时调用一次 server start，适配器连接阶段限时十秒，失败在进程内冷却 30 秒。POST 后失联按原请求对账，不重发。生命周期命令通过文件锁串行化。停止前在同一连接核对健康响应和安装路径摘要。正在处理的调用、活动任务、未决派发和不可读账本均阻止停服。
- Windows 通过 Task Scheduler COM 接口创建当前用户任务，不覆盖同名任务。运行和删除时核对 .server-task 收据、SID、触发器和操作。无注册时仅允许独立环境直接启动，保留 kill-on-close Job 拒绝路径。系统策略拒绝访问调度器时报告失败。
- 原生验收需单独授权并确保没有运行中的便携服务。将 RF_TEST_SCHEDULER_EXE 指向本次构建的可信 Windows 便携程序绝对路径，执行 `go test ./cmd/relayfinch -count=1 -v -run '^TestServerNativeScheduler$'`。测试隔离副本和端口，注册后通过受限 Job 启动，关闭 Job 后核对 PID、重启、停止并注销。默认测试不注册任务。
- CI 在 Windows 和 Linux 分别构建便携主程序，仅 Windows 打包插件。原包离线回归可单独运行，发布流程不再下载旧安装器运行时。上传的 dist/portable 包含平台文件、SHA256SUMS 和供发布校验的 BUILD.json。发布流程核对 CI 来源、提交、平台、版本和每个文件的摘要，最终附件为两个主程序、一个 Codex ZIP 和合并的 SHA256SUMS。仅在另获发布授权后使用 release 工作流。

## Windows 桌面记录

用户已通过本机目录的新增入口上传 Skill ZIP，连接并调用 zip-check 返回 RF_ZIP_OK。独立 rf-mcp-probe 随包 EXE 的 rf_zip_ping 返回了匹配本次构建的随机校验码。两次均不需要用户手动解压、注册市场或改缓存。CLI 直接接收 ZIP 的两个入口仍拒绝。桌面版本、底层是否经过云端、卸载和正式包真实用户环境验收尚未确认。
