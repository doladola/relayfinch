# RelayFinch 0.3 便携版

## 安装主程序

选择当前平台的 `relayfinch-<版本>-windows-amd64.exe` 或 `relayfinch-<版本>-linux-amd64`，对照 SHA256SUMS 校验。放进个人可写、其他用户不能改写的独立目录。目录应在项目之外，路径尽量短。Windows 重命名为 `relayfinch.exe`，Linux 重命名为 `relayfinch` 并添加执行权限。请保留项目开发所用的原生 Codex CLI。

1. 在该目录运行 `relayfinch.exe init`（Linux 用 `./relayfinch init`）。首次生成 `relayfinch.yaml` 和 `config/` 中的 YAML 默认值。数据、任务历史和运行文件在程序旁的 `data/`，请勿分享整个安装目录。
2. Windows 要使用按需启动，请在安装目录执行一次 `.\relayfinch.exe install`。从 0.3.1 或更早版本升级时，即使 PATH 已配置也要执行一次，并更新独立插件 ZIP。看到 `server_registered=true` 表示已注册当前用户的按需任务。它没有开机、登录或定时触发器，不要求管理员权限，后台启动服务时不会打开空白控制台窗口。`changed` 表示用户 PATH 是否变更，若有变更请在新登录会话检查命令指向。
3. 直接运行主程序或使用 `relayfinch serve` 可手动启动。默认监听 `127.0.0.1:8765`，仅适用于可信本机环境。当前没有本机调用者身份认证，同机其他进程可能访问接口。不要转发端口或部署到多人共享主机。端口冲突时检查占用者或同步调整主程序 `relayfinch.yaml` 和插件包内 `adapter.yaml` 的 `port`，不要直接改客户端缓存。

## 安装 Windows Codex 插件

单独下载 `relayfinch-<版本>-windows-amd64-codex.zip`。使用桌面端的“设置 → 外挂程序 → 浏览目录（本机）→ 新增”，选择完整 ZIP 并连接。不要将主程序、凭证或项目配置放入 ZIP。桌面端是否将文件上传云端取决于客户端。CLI 的 `plugin add` 不能直接接受该 ZIP。

桌面端可能从插件缓存启动适配器。此时需能从 PATH 找到原生 codex.exe，且当前对话已进入本地 Codex 索引。适配器仅按当前会话 ID 查询目录信息。若提示 codex_workspace_unverified_not_dispatched，请核对原生 CLI、会话所属主机和索引，勿把插件目录当作项目。

在目标项目的新对话调用 `relayfinch_probe`，检查实际目录、版本、会话和许可。工具列表、探测和状态查询不会启动服务，离线查询需要从 PATH 找到已初始化的主程序。执行类工具遇到连接被拒绝时请求启动一次。服务不依赖 Codex 会话，任务结束且连续空闲十分钟后退出。

### 手动管理服务

| 命令 | 结果 |
| --- | --- |
| `relayfinch server status` | 只读查看 running、PID 和地址。离线时 PID 为 0。 |
| `relayfinch server start` | 后台启动，通过健康检查后返回。已运行时复用原进程。 |
| `relayfinch server stop` | 等待停止。仍可使用旧命令 `relayfinch stop`。 |
| `relayfinch server restart` | 先安全停止，再启动。任务活动、派发未决或状态不明时拒绝停服。 |

遇到 `server_registration_required`，或升级主程序后遇到 `server_registration_mismatch`，在安装目录重新执行安装命令。若系统策略限制任务计划程序，可在普通独立终端使用 `relayfinch serve` 前台运行。插件启动失败后，同一插件进程 30 秒内不再启动，已经恢复的服务随时可连接。不要让主控反复尝试修复。

### 在对话里确认外发

同时更新 Windows 主程序和插件 ZIP 后，在项目对话里提出“用 RelayFinch 实现这个修改并运行测试”。首次需要许可时，插件调用 `relayfinch_request_consent`，由本机主程序显示确认框。无需打开 PowerShell。只查询状态不会弹窗。

- 开发默认允许 Worker 在当前项目中读写和运行测试。只希望查找和阅读时，明确说“只读探索”。已有只读许可不会静默升级。
- 对照窗口中的主机、用户和真实目录。任务说明、Worker 读取的文件内容、命令输出及工具结果会发送到 OpenCode Go，消耗额度。即使只读也会外发。不要向对话粘贴密钥。
- 点击“确定”后主程序执行离线自检，成功才保存许可。点“取消”或关闭窗口保留原设置。许可本身不提交任务，插件还要重新探测并核对委派条件。结果不明时先查询，勿重复确认。
- 同一主机、用户、目录及模型范围可跨会话复用，直到撤销或失效。独立工作树需分别确认。许可不改变 Windows 文件权限，也不解除沙箱。
- 仅使用终端时可在项目根目录运行 `relayfinch project-authorize workspace-write confirm-opencode-go`，仅需只读时将 `workspace-write` 改为 `read-only`。用 `relayfinch project-revoke` 撤销后续派发许可，正在执行的任务不会因此中止。

### 0.3.1 凭证诊断

Windows 主程序按进程、当前用户、系统的顺序读取 `OPENCODE_API_KEY`，跳过缺失或全空白的值。读取失败时停止查找，避免悄悄换用另一个账户。Linux 使用进程环境。插件不再向主程序转发密钥。

调用 `relayfinch_probe` 可查看 `key_present` 和 `key_source`（`process`、`user`、`machine`、`missing`、`read_error`）。`service_online=false` 表示本次使用一次性查询。凭证存在不能证明它有效，也不会自动授予项目许可。

若来源为 `process`，请在更新环境后从新终端重启手动启动的服务。否则持久变量的变更在下次探测或新派发时生效，已有任务不受影响。升级时请同时更新主程序与插件，避免旧插件转发已有的进程变量。

若工具明确返回未派发，主控可继续自行开发。若调用后超时或回执未知，请在原会话、原项目用 `relayfinch_status` 按原 request_id 核对，不要换 ID 重发。

## 升级、卸载和旧版处理

- 从 0.2 迁移前检查旧任务、收取结果并停止旧 Core，按旧版手册撤销此前启用的 Hook，使用客户端停用重名旧插件。将旧目录和用户目录下的 `.relayfinch` 留作备份。新目录不会读取旧版授权和账本。无需清理全局插件缓存。
- 同目录升级时执行 `relayfinch stop`。有活动任务、未决派发或账本无法确认时不会正常停服。确认服务和正在操作该程序的命令已退出，再替换同名二进制。保留配置、许可和历史，不需要关闭 Codex 会话。若替换失败，重新下载后再试。适配器变更时才单独更新 ZIP。从 0.3.2 升级请同时更新 Windows 插件 ZIP。首次需要后台启动时，若找到归属匹配的旧任务，点“确定”即可更新窗口设置。取消后不修改任务、不启动服务。手动管理时也可在安装目录执行 `.\relayfinch.exe install`。隐藏服务窗口需要系统支持任务计划程序 1.6。
- 如配置或账本不兼容，先备份，再决定是否移走对应配置文件或整个数据目录。重置数据会失去历史和授权。程序不会自动迁移旧账本。
- 卸载或移动目录前先停服，再在原目录运行 `relayfinch uninstall`。它只注销收据和任务定义均匹配的按需任务，撤销本程序添加的 PATH 项。直接删除目录可能留下系统注册项。桌面插件单独卸载。删除安装目录会一并删除其中的数据。
