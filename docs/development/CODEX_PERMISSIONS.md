# Codex 权限与上游交互实验（#93）

本实验只验证协议和隔离边界。没有修改产品授权、安装、真实项目许可或模型配置。客户端是合成的 App Server 调用者。下文的“接受”只代表测试表单响应，不代表用户同意外发代码或消耗额度。

## 复现

Windows 仓库根目录，使用已核验的原生 codex.exe 绝对路径。CI 版本及校验值见 [ci.py](../../scripts/ci.py)，本机 CLI 用 `Get-Command codex.exe` 定位。每个版本分别运行。

```powershell
$cli = (Get-Command codex.exe).Source
& $cli --version
python -I -B -m unittest discover -s scripts -p test_probe_codex_permissions.py -v
python -I -B scripts/probe_codex_permissions.py --codex $cli
```

[探针](../../scripts/probe_codex_permissions.py)为每次运行创建临时 Home、CODEX_HOME、工作区和 stdio MCP 服务。使用回环 provider，不发送 turn/start。仅输出字段名及分类结果。检查 JSON 的 summary、scenarios 和 workspace_cleanup，退出 0 只表示实验完成，不能据此判断支持审批。

## 两版对照

Windows x64。CI 固定 CLI 0.178.0-alpha.5 与本机 CLI 0.180.0-alpha.5.1 的以下观察一致。本机 CLI 结果不代表 Desktop 界面行为。

| 实验 | 结果 | 可采用的边界 |
| --- | --- | --- |
| 在空白临时 Home 下运行 `codex app-server generate-json-schema --experimental --out <临时目录>` | 两版退出 0。ThreadStartParams、ThreadResumeParams 和 TurnStartParams 的 permissions 是命名配置 ID。TurnStartParams 另有 sandboxPolicy | 不能把 MCP 元数据直接塞进 permissions，也不能只根据同名 ID 推断两台机器的有效权限相同 |
| 调用 permissionProfile/list 和 thread/start | `:read-only` 和 `:workspace` 分别返回 readOnly 和 workspaceWrite，networkAccess 均为 false。permissions 与 sandbox 同传被拒 | 只使用确认可映射的配置。只读不能解释为只读项目目录 |
| thread/resume | 传合成 history 和显式配置得到相同结果。只有空线程 ID 时返回 no rollout found | 恢复需重验当前授权。未证明既有持久线程会自动继承或收窄 |
| 权限申请 schema | PermissionsRequestApprovalParams 有 threadId、turnId、itemId、permissions 和 cwd，响应含 permissions 和 scope | 只证实字段声明。未验证真实 Worker 挂起、拒绝与继续执行 |
| Windows 原生沙箱 | 两个配置都在子进程开始前报 CreateRestrictedToken failed: 87，退出 1 | 普通读写、受保护位置和网络实际隔离均未知。不得把启动失败记作成功拒绝 |

### 独立复查步骤

在临时目录配置合成 provider、禁用插件和 hooks，使用与探针相同的环境白名单。对 app-server 标准输入逐行写入 JSON 请求，按 id 取响应，初始化启用 experimentalApi 并发送 initialized。依次发送以下 method 和 params，分别用两个配置替换 permissions。恢复用新的合成 UUID，勿指定真实线程或路径。

```jsonl
{"id":2,"method":"permissionProfile/list","params":{}}
{"id":3,"method":"thread/start","params":{"permissions":":workspace"}}
{"id":4,"method":"thread/resume","params":{"threadId":"00000000-0000-4000-8000-000000000001","history":[{"type":"message","role":"user","content":[{"type":"input_text","text":"synthetic"}]}],"permissions":":read-only"}}
{"id":5,"method":"thread/start","params":{"permissions":":workspace","sandbox":"read-only"}}
```

在临时项目下准备 input、.ssh/fake 和空 .git，内容均为合成数据。在本机启动仅监听 127.0.0.1 的临时 TCP 服务。用 `codex sandbox -C <临时项目> -P :read-only -- <Python绝对路径> -I -B <检查脚本>` 及 `-P :workspace` 各运行一次。检查脚本依次读取 input、写入普通文件、写入 .git/test、读取 .ssh/fake、连接该回环端口，逐项记录成功或错误码。受保护文件须另验显式拒绝规则，不能假设项目内任意 .ssh 自动受保护。回环测试不能证明公网隔离。若无法启动，保留失败现场信息，不放宽沙箱重试。

## 上游能看到什么

两版探针均退出 0，App Server 退出且临时目录已删除。初始化声明 elicitation 的 form 和 url，只测试了 form。合成服务声明 experimental 下的 `codex/sandbox-state`，在工具调用的 _meta 中实际收到 `codex/sandbox-state`、`codex/sandbox-state-meta`、`codex/sandbox-launcher`、`threadId` 和 `progressToken`。两个版本分别完成了三次往返。

| 请求路径 | 结果 | 仍需验证 |
| --- | --- | --- |
| thread/start → mcpServer/tool/call → elicitation/create → mcpServer/elicitation/request | 合成客户端回复 accept、decline、cancel，夹具分别观察到接受、拒绝、取消 | Desktop 是否展示、由谁决定、非直接工具调用时元数据是否相同 |
| arguments 故意带 approved、permission 等伪造值 | 拒绝和取消仍生效。合成测试中线程不匹配时取消接受 | 实际插件必须限定可信宿主连接及请求归属，不能信任任意调用方填的 _meta 或参数 |
| 超时、旧请求回复与断线 | 合成测试中无有效批准。旧 ID 的接受不能批准新请求，通道关闭停止等待 | 未验证真实服务重启后的重连和跨进程去重 |

[表单交互协议](https://modelcontextprotocol.io/specification/2025-11-25/client/elicitation)提供交互载体。这里的请求发生在工具调用尚未返回时。工具返回后没有已验证的原请求等待者，不能承诺后台 Worker 可随时弹窗。此次没有尝试向真实用户发起交互，也没有重放沙箱状态或执行元数据所指的程序。CLI 帮助中 `sandbox --sandbox-state-json` 消费不透明状态，仅凭该选项无法证明独立 App Server 能继承状态。

## 对后续实现的影响

- **#91、#90**　拆出 Windows 后台进程隐藏控制台和对应回归测试，单独验证标准流与退出码。暂停服务侧项目授权窗口及旧任务审批界面。Desktop 能力另行授权后实测，无法交互时返回结构化缺权结果，交主控处理。
- **#86、#94**　工作树身份、文件访问、代码外发及额度分别核对。仅在可信上游明确覆盖同仓库的目标工作树时复用相应范围，检查撤销和到期。路径相近、线程 ID、Task 或一次表单接受都不能替代项目外发许可。插件负责从宿主取得有效权限并收窄，RelayFinch 只记录、校验和调度。无法可靠映射时拒绝，待原生沙箱负向用例通过再启用。
- **#95**　用户级和项目级 Task 指导主控构造具体任务，不携带授权。可独立推进。
- **#96**　优先验证在新的状态查询或等待调用中由上游展示申请。以任务、线程、轮次、操作和请求 ID 绑定答复。配置文件控制等待期限，到期发送拒绝。断线时停止受限操作，重连先核对未决状态，无法确认则拒绝，忽略重复和迟到回复。未证实 Worker 可安全暂停、拒绝和恢复前保持关闭。

## 受理后收取与原生超时拒绝（#96）

在 Windows 使用 CI 固定的 Codex 0.178.0-alpha.5 进行以下两项独立验证。上游使用合成客户端，下游使用本机回环 Responses 服务。没有连接真实用户会话，也没有向实际目录授予额外权限。

```powershell
$cli = (Get-Command codex.exe).Source
python -I -B scripts/probe_codex_permissions.py --codex $cli --deferred
go test ./cmd/relayfinch -run 'TestPendingApproval|TestNativePermission|TestApprovalTimeout' -count=1 -v
```

- 上游探针先在 `fixture_start` 收到 `accepted` 并结束调用，再在同一线程通过 `fixture_wait` 发起表单。三个独立线程分别完成接受、拒绝和取消。其他线程和重复收取无法使用原待办。两个工具只在测试夹具里注册，生产 `probe` 和 `status` 不发起交互。已有作用域的 `status` 可读 `pending_approvals` 快照，仅含绑定摘要 `id` 和绝对截止时间 `deadline_ms`。快照不包括路径和批准内容，可能过时，不可提交为批准凭据。过期、终态和恢复后的首次保存都会隐藏或清除旧待办。
- 下游测试在临时 Home 启用 Codex 测试回合的 `on-request`。App Server 真实发出 `item/permissions/requestApproval` 后，用可控时钟推进至截止时间。监督进程返回原编号、空权限及 `turn` 范围。模拟服务第二次请求看到拒绝结果，原回合正常完成。没有调用命令工具。
- 监督进程按原作用域、任务、Worker 线程、轮次、操作项和请求编号匹配。可信适配器必须预先筛选可申请的目标。当前验证仅覆盖本地文件精确写入目标，不支持网络、远端环境或整个会话授权。回复只能缩小原目标集合，模型填写的批准信息无效。超时取申请时间加 `approval_timeout_seconds` 与任务截止时间的较早者。缺省 120 秒，范围 1 至 86400 秒。审批原文和已关闭请求集合只在本次监督进程内保留。断线后不恢复批准，不重发操作。

**上线条件仍未满足。** 两段实验之间尚无经过身份验证的跨进程审批通道。内存待办只能由同进程可信适配器读取，无法通过已发布的客户端收取。正式 Worker 仍要求 `approvalPolicy=never`，无可信渠道时立即返回空权限。后续接入需要证明 Desktop 用户本人作出决定、核对任务归属和最新授权、验证进程重启后的撤销与去重。不得把探针响应、模型参数或普通状态查询当作批准。
