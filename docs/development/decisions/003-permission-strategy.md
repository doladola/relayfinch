# ADR-003 为什么先推进执行流程，再做跨框架授权

> 后续 [ADR-007](007-upstream-permissions-and-tasks.md) 已确定默认授权由上游下发、特殊申请由上游交互。下文保留当时的讨论状态。通用跨框架协议仍暂缓。

**已决策**：先打通任务执行、监督、验证和交付。**暂缓**：通用权限协议及双向授权。**待讨论**：初期运行模式及默认值。本文记录方案演变，不允许据此删除现行保护、替用户授权或解除沙箱。

## 1. 为什么会有两次授权的感觉

最初的使用说明把安装、模型配置、项目授权连续叙述。用户指出模型经常变，项目逐个打开，安装时无法一次决定所有项目的权限。经核对，插件安装本就不自动授权，独立 CLI 的会话授权与插件项目许可也分开。

在[讨论基线](../DESIGN.md)上，插件有两层检查。

1. [project.go](../../../cmd/relayfinch/project.go) 的 project-authorize 要求显式确认，核对程序、真实路径、项目配置和离线自检，把 projectGrant 写入本机 SQLite。键覆盖主机、系统用户、真实目录、供应商、端点、模型及外发说明。记录还包括读写等级、CLI 与程序路径、构建摘要、修订号和自检时间。它不会调整操作系统文件权限。不同 worktree 分开授权。project-revoke 不会直接中断已运行任务。
2. [ledger.go](../../../cmd/relayfinch/ledger.go) 按模板与许可拒绝未授权写入。[supervisor.go](../../../cmd/relayfinch/supervisor.go) 再次核对授权，以任务权限和 never 审批策略启动或恢复独立线程，检查返回的模型、目录、沙箱模式、网络及审批设置。[transport.go](../../../cmd/relayfinch/transport.go) 配置私有 Home、工具环境和网络限制。实际沙箱由 Codex 执行。

项目许可、会话对任务的归属、宿主对某次工具调用的批准分别回答不同问题。projectBuild 还包含插件版本、两个程序摘要、设置和任务模板。升级或无关配置变化也可能使同目录许可过期。模型、接收端变化则可能对应另一条授权键。

## 2. 三次质疑改变了职责划分

| 起初的建议 | 用户提出的问题 | 修正后的边界 |
| --- | --- | --- |
| 按任务类型判断允许做什么 | 主控能自由创建任务，写着 explore 的提示也能要求修改文件，怎样管住业务意图？ | 主控决定意图和任务内容。模板可提供默认值，不能证明实际行为。将请求的执行能力与任务名称分开。 |
| 细分 RelayFinch 文件权限 | 如果沙箱可以实施读写限制，为什么再实现一套？ | 由执行框架或系统实施限制。需要权限适配时，核对来源和实际能力，避免用主控自填参数提升权限。 |
| 在授权中增加数据范围 | 如何逐项识别和拦截任意命令结果及代码内容？ | transferScope 是固定的外发说明，不能过滤内容。通用内容审查不列入 Core。保留接收方核对、必要的外发同意、凭证隔离和最小上下文。只读也会外发和消耗额度。 |

第一轮考虑了独立授权、全部复用宿主和按缺口补充确认三种路径。独立授权兼容面广但重复，完全复用依赖可信上下文且文件授权不等于外发许可。曾倾向第三种，并提出把执行上下文、模型许可、运行环境检查分开。随后的调研用于判断这条路是否可行。

## 3. Codex 调研证据与边界

上游链接固定在 OpenAI Codex 提交 8eb11e410dab255ba2cb9ab4545b73e4805a3e1a。它和本机 CLI、桌面客户端的具体构建不能视为同一版本。

- [调用逻辑](https://github.com/openai/codex/blob/8eb11e410dab255ba2cb9ab4545b73e4805a3e1a/codex-rs/core/src/mcp_tool_call.rs#L1150-L1194)会检查 MCP 服务端声明及执行环境目录，再按次加入实验性的沙箱状态。[身份元数据](https://github.com/openai/codex/blob/8eb11e410dab255ba2cb9ab4545b73e4805a3e1a/codex-rs/core/src/mcp_tool_call.rs#L1765-L1794)含 threadId、sessionId 和有来源时的 windowId、itemId。身份字段不证明读写权限。当前 [RelayFinch MCP](../../../cmd/relayfinch/mcp.go) 取 threadId 并结合本机身份和目录核对归属，未声明这一沙箱扩展。
- [扩展定义](https://github.com/openai/codex/blob/8eb11e410dab255ba2cb9ab4545b73e4805a3e1a/codex-rs/codex-mcp/src/sandbox_metadata.rs)规定 codex/sandbox-state 及旧别名 codex/sandbox-state-meta。状态含权限配置、工作目录和平台选项，须原样传递并保留未知字段。符合条件的本机 stdio 服务还可收到 codex/sandbox-launcher。缺少启动器不能推导出允许无隔离运行。
- 当时 Windows 上的 codex-cli 0.180.0-alpha.5.1 帮助列出 `codex sandbox --sandbox-state-json` 选项。[上游测试](https://github.com/openai/codex/blob/8eb11e410dab255ba2cb9ab4545b73e4805a3e1a/codex-rs/core/tests/suite/mcp_sandbox_tests.rs)验证了单条命令的允许写入、拒绝写入及相对目录。调研只读过测试，未在本机复跑，未捕获真实 GUI 调用，也未启动真实 Worker 验证继承。
- [App Server 文档](https://developers.openai.com/codex/app-server/)和 [ThreadStart](https://github.com/openai/codex/blob/8eb11e410dab255ba2cb9ab4545b73e4805a3e1a/codex-rs/app-server-protocol/schema/typescript/v2/ThreadStartParams.ts)、[ThreadResume](https://github.com/openai/codex/blob/8eb11e410dab255ba2cb9ab4545b73e4805a3e1a/codex-rs/app-server-protocol/schema/typescript/v2/ThreadResumeParams.ts)、[TurnStart](https://github.com/openai/codex/blob/8eb11e410dab255ba2cb9ab4545b73e4805a3e1a/codex-rs/app-server-protocol/schema/typescript/v2/TurnStartParams.ts)区分线程的 sandbox 与回合的 sandboxPolicy。未找到直接传入原始 MCP 状态的等价字段。只复制 workspace-write 可能丢失工作区内只读子目录等例外。

曾考虑把整个 App Server 放入宿主沙箱，可能影响模型联网、私有 Home、Socket、缓存和嵌套隔离。另一方案只约束工具执行层，可分离模型通信，但未证明能完整保留文件编辑与 Shell 的同等限制。两条路径都待验证。

## 4. 跨框架反例改变了优先级

用户追问，主控和 Worker 使用不同框架时，如何保证复用同一种沙箱？即使同框架原型成功，也不能把 Codex 私有状态规定为所有框架的通用格式。于是撤回了把完整继承验证列为核心流程前提的建议。

**原始主张**是初期先不额外限制 Worker 权限，让流程走通，权限传递以后再做。没有额外沙箱时仍受操作系统账户、外层容器和服务认证约束。Worker 可能拥有主控没有的文件、网络或凭证访问能力。流程可运行和用户已同意这些访问是两项独立判断。

**讨论中的折中建议**是可信开发环境中由用户明确选择无额外沙箱模式，保留受限模式。**已确定的是推进顺序**。是否提供该选项、默认值、适用环境、告知方式和现有许可迁移仍待单独决定。本次不调整任何运行模式。未来协议字段缺失、校验失败或来源不明不等同于用户选择了无沙箱模式。

## 5. 后续双向适配与重评条件

- 下传时，宿主提供已授权上下文，Interface 适配可信信息，Core 携带通用约束，Runtime Adapter 映射到可落实的执行能力。同框架可保留原始状态。不能无损表示的限制应显式报告，不能丢掉未知限制后扩大权限。
- 上传时，Runtime Adapter 捕获额外权限请求，Core 关联任务并转发，Interface 通过主控宿主的审批入口取得决定，返回给原请求。拒绝、超时、续派、撤销和长期进程是否应重建都需定义。未决定每个宿主都能支持该流程。
- 可拆出按次执行上下文、独立模型使用许可和运行环境检查。评估哪些重复读写确认能取消。保留身份与工作区核对、任务归属、去重、冲突检查、预算、暂停中断和凭证保护。能否移除独立 projectGrant 取决于替代路径的覆盖范围。
- 接入新框架或重新评估权限时，先用合成项目、临时 Home、回环模型服务在 Windows 和 Linux 分别验证。覆盖真实客户端元数据、会话切换、允许和拒绝路径、受保护子目录、编辑与 Shell、私有目录及模型通信、断线后台运行、续派变更、旧客户端和不等价映射。检查拒绝后没有额外写入、外发或重复执行。真实服务另需授权。
