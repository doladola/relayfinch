# RelayFinch 0.3 便携版

## 安装主程序

选择当前平台的 `relayfinch-<版本>-windows-amd64.exe` 或 `relayfinch-<版本>-linux-amd64`，对照 SHA256SUMS 校验。放进个人可写、其他用户不能改写的独立目录。目录应在项目之外，路径尽量短。Windows 重命名为 `relayfinch.exe`，Linux 重命名为 `relayfinch` 并添加执行权限。请保留项目开发所用的原生 Codex CLI。

1. 在该目录运行 `relayfinch.exe init`（Linux 用 `./relayfinch init`）。首次生成 `relayfinch.yaml` 和 `config/` 中的 YAML 默认值。数据、任务历史和运行文件在程序旁的 `data/`，请勿分享整个安装目录。
2. Windows 要使用按需启动，请在安装目录执行一次 `.\relayfinch.exe install`。从 0.3.2 或更早版本升级时，即使 PATH 已配置也要执行一次，并更新独立插件 ZIP。看到 `server_registered=true` 表示已注册当前用户的按需任务。它没有开机、登录或定时触发器，不要求管理员权限。`changed` 表示用户 PATH 是否变更，若有变更请在新登录会话检查命令指向。
3. 直接运行主程序或使用 `relayfinch serve` 可手动启动。默认监听 `127.0.0.1:8765`，仅适用于可信本机环境。Windows 插件派发会核验配套程序和宿主。查询和停服接口仍可能被同机进程访问。不要转发端口或部署到多人共享主机。端口冲突时检查占用者或同步调整主程序 `relayfinch.yaml` 和插件包内 `adapter.yaml` 的 `port`，不要直接改客户端缓存。

Windows 后台按需启动需要任务计划程序支持 1.6 版任务定义。升级时，同步更新主程序和插件 ZIP，并按上面的安装步骤更新原目录下的旧任务。看到 `server_install_required_not_dispatched` 表示检测到旧任务，本次没有派发。插件不会在调用时自动改写旧任务或弹出确认框。手动运行 `relayfinch serve` 会保留前台终端。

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

遇到 `server_registration_required`，在安装目录重新执行安装命令。若系统策略限制任务计划程序，可在普通独立终端使用 `relayfinch serve` 前台运行。插件启动失败后，同一插件进程 30 秒内不再启动，已经恢复的服务随时可连接。不要让主控反复尝试修复。

### 委派权限

Windows 主程序和插件 ZIP 必须来自同一次构建。对已有许可的项目，插件在每次运行和续派时自动传入当前 Codex 沙箱允许的文件访问范围。无需每次重做项目授权。

- 探测时同时查看 `project_permission` 和 `upstream_permission`。只有两者都允许写入时才能委派写任务。探测结果只反映本次调用。
- 希望用开发模型做只读工作时，让主控在 `relayfinch_run` 或 `relayfinch_send` 中设置 `read_only: true`。该线程后续续派保持只读。需要改为写入时，重新核对权限并新建任务。同一请求编号不可更改收窄选项。
- `upstream_permission_required_not_dispatched` 表示插件无法确认宿主或映射权限。`untrusted_adapter_not_dispatched` 表示服务无法验证适配器。请核对安装的两个文件，交主控处理权限不足的步骤。不要更改沙箱来重试。
- 撤销后不能续派。重新授权不会使旧任务恢复可续派状态。若回执丢失，先按原请求编号查询状态。

**外发前确认项目权限。** 任务说明、模型读取的项目内容和命令结果会发往 OpenCode Go 并消耗额度。仅在愿意授权时，在实际项目根目录选用 `relayfinch project-authorize read-only confirm-opencode-go` 或 `relayfinch project-authorize workspace-write confirm-opencode-go`。用 `relayfinch project-revoke` 撤销。不要向对话粘贴密钥。

### 多个 Git 工作树共用外发许可

默认许可只对当前目录生效。如果你经常为同一仓库新建工作树，并且愿意让这些工作树把任务内容和 Worker 读取的代码发给 OpenCode Go，可以在**主工作树根目录**一次性选择仓库范围。以下两项任选其一，由用户本人操作。无需改变已有的目录许可。

| 目的 | 主程序操作 |
| --- | --- |
| 允许所有符合条件的工作树只读委派 | `relayfinch project-authorize read-only confirm-opencode-go --repository` |
| 允许工作区写入，仍受本次宿主权限限制 | `relayfinch project-authorize workspace-write confirm-opencode-go --repository` |
| 仅拒绝当前工作树中的后续委派 | `relayfinch project-revoke` |
| 撤销整个仓库的共享许可 | `relayfinch project-revoke --repository` |

已有目录许可和本地拒绝优先。即使重新授权仓库，本地拒绝也保留。要重新允许该目录，请明确给它单独授权。仓库撤销后，已有及未来工作树都不能再凭该许可派发或续派。单独授权的目录不受影响，已运行的任务不会被强制中断。

主程序只识别同机、同用户、登记关系完整的普通 Git 工作树根目录。独立克隆、子模块和无法验证身份的路径不能继承。主控应为每个工作树单独探测，核对 `project_permission_source`（`directory` 目录、`repository` 仓库、`denied` 本地拒绝、`none` 无可用许可）及 `effective_permission`。任务、会话和请求回执仍按工作树隔离。

共享许可只需要在主工作树选择一次。撤销共享许可可以在主工作树或登记有效的关联工作树执行。新建工作树的文件系统如果无法报告目录创建时间，或原路径已经被另一个目录替换，请改用单独的目录许可。重新选择仓库范围会更新工作树清单，原许可下的任务不能据此续派。

### 权限不足时

当前版本未开启后台动态审批。遇到权限不足，Worker 可以交回已完成的部分，由主控在原客户端继续处理。查询进度不会弹窗，也不需要复制终端命令。

`config/settings.yaml` 中的 `approval_timeout_seconds` 为单次申请等待上限，取值为 1 至 86400 的整数，旧配置省略时使用 120 秒。该值不会开启审批、扩大权限或延长任务总时限。没有可信审批通道时直接拒绝，不等待超时。

### 为主控配置任务指南

安装目录的 `config/tasks/` 存放用户定义。首次初始化提供 `explore.yaml` 和 `develop.yaml`，可直接修改或新增文件。工作区根目录的 `.relayfinch/tasks/` 用于项目定义。同名时采用项目整份文件，删除项目文件后恢复用户定义。两处都没有则拒绝派发。无效定义应先修复，不会静默回退。请使用普通文件和目录。

例如在项目中新增 `.relayfinch/tasks/audit.yaml`，然后让主控“用 audit 只读核对这次修改对升级流程的影响”。

```yaml
name: audit
description: 检查变更的兼容性
model: ds-flash
effort: low
upgrade: high
input: 变更范围、已有版本与兼容目标
steps:
  - 明确要对比的版本和允许查看的路径
  - 创建只读委派，要求列出受影响的调用方
  - 核对证据，列出需要补测的升级路径
output: 受影响的调用方、文件位置及未验证项
```

八个字段均需提供，`name` 与文件名去掉 `.yaml` 后相同。当前模型别名为 `ds-flash`，等级从低到高为 `none`、`low`、`high`、`max`，加强档可与默认档相同。主控用 `relayfinch_probe(include_tasks=true)` 查看来源和步骤，按需编写具体指令。Worker 不会自动收到这些字段的原文。首派和续派各自默认使用 `effort`，主控可在任一次选择 `upgrade=true`。失败不会自动升级。详情中的 `template_source`、`model`、`effort` 和 `upgrade` 可用于复核。

任务文件不授予权限。探查时请明确要求只读，主控须传 `read_only=true`。预置 `explore` 保持只读，`develop` 仍须有写许可或显式收窄。自定义任务默认受本次上游和项目许可限制。项目文件不得指定权限、脚本、凭证或接收方。

升级不会覆盖已有文件。旧版用户文件可继续使用，原只读限制在项目覆盖和续派时仍有效。迁移自定义只读任务前，先确认调用方每次显式收窄为只读，否则保留旧文件。迁移时添加 `name`、`description` 和 `steps`，移除 `permission`，将旧输出中的过程要求改为给主控的步骤。不要混用两种格式。

### 0.3.1 凭证诊断

Windows 主程序按进程、当前用户、系统的顺序读取 `OPENCODE_API_KEY`，跳过缺失或全空白的值。读取失败时停止查找，避免悄悄换用另一个账户。Linux 使用进程环境。插件不再向主程序转发密钥。

调用 `relayfinch_probe` 可查看 `key_present` 和 `key_source`（`process`、`user`、`machine`、`missing`、`read_error`）。`service_online=false` 表示本次使用一次性查询。凭证存在不能证明它有效，也不会自动授予项目许可。

若来源为 `process`，请在更新环境后从新终端重启手动启动的服务。否则持久变量的变更在下次探测或新派发时生效，已有任务不受影响。升级时请同时更新主程序与插件，避免旧插件转发已有的进程变量。

若工具明确返回未派发，主控可继续自行开发。若调用后超时或回执未知，请在原会话、原项目用 `relayfinch_status` 按原 request_id 核对，不要换 ID 重发。

## 升级、卸载和旧版处理

- 从 0.2 迁移前检查旧任务、收取结果并停止旧 Core，按旧版手册撤销此前启用的 Hook，使用客户端停用重名旧插件。将旧目录和用户目录下的 `.relayfinch` 留作备份。新目录不会读取旧版授权和账本。无需清理全局插件缓存。
- 同目录升级时执行 `relayfinch stop`。有活动任务、未决派发或账本无法确认时不会正常停服。确认服务和正在操作该程序的命令已退出，再替换同名二进制。保留配置、许可和历史，不需要关闭 Codex 会话。若替换失败，重新下载后再试。适配器变更时才单独更新 ZIP。
- 如配置或账本不兼容，先备份，再决定是否移走对应配置文件或整个数据目录。重置数据会失去历史和授权。程序不会自动迁移旧账本。
- 卸载或移动目录前先停服，再在原目录运行 `relayfinch uninstall`。它只注销收据和任务定义均匹配的按需任务，撤销本程序添加的 PATH 项。直接删除目录可能留下系统注册项。桌面插件单独卸载。删除安装目录会一并删除其中的数据。
