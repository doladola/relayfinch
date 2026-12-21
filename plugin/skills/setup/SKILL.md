---
name: relayfinch-setup
description: 初次安装 RelayFinch 或诊断主机、项目授权、凭证可见性、通知及离线自检时使用。
---

调用 relayfinch_probe，向用户报告实际主机、平台、系统用户、真实工作目录、插件版本、CLI 可见性、凭证是否可见和自检状态。在 Desktop SSH 项目必须核对远端主机，不使用本机凭证或本机替代执行。身份缺失或路径不一致时停止。

默认安装只开放查询。dispatch_tools 说明客户端是否装有委派工具。dispatch_enabled 还要求项目授权、凭证和有效自检。自检记录过期或程序变更时要求重新验证。未确认权限的情况下不得发送任务。

用户明确要求离线诊断且委派包提供 relayfinch_self_check 时，核对 probe 身份后以空对象 {} 调用。此工具无需模型凭证或项目许可，只使用临时状态和本机回环服务。仅在 passed 为 true 且 exit_code 为 0 时报告通过。超时、报错或边界失败时停止派发。自检不授予权限，不改变 probe 中的项目自检记录。

明确告知用户，启用委派包会让本机代理进程读取 OPENCODE_API_KEY。凭证仅在执行主机安全配置，不在聊天粘贴。OpenCode Go 将收到任务说明、Worker 读取的工作区内容和命令结果，模型为 deepseek-v4.1-flash，可能消耗额度。只读限制不保证隔离所有读取。含不可外发数据时先隔离。

项目授权由用户在核实主机和真实项目目录后通过安装目录的 relayfinch 管理。先运行 self-check，再根据需要选择 project-authorize read-only confirm-opencode-go 或 project-authorize workspace-write confirm-opencode-go。只适用于当前主机、用户和精确目录。project-revoke 撤销之后的新派发，不会中止在途任务。用户需逐任务确认是否中断。不得代用户运行管理命令或自行授予权限。

通知可选，建议用户先查 plugin-hooks plan，再单独决定是否 apply 和信任。升级或卸载前先 restore。无 Hook 时使用 relayfinch_status 补收。避免同时启用旧版和新版触发器。
