# ADR-001 独立安装与两侧适配

**已决策** · [讨论纪要](../DESIGN.md) · [安装现状](../../user/PLUGIN.md)

**部分已替代** · [ADR-006](006-portable-service.md) 确定主程序和插件分开安装，取消一键合装选项。

## 为什么拆开

用户希望先安装一次 RelayFinch，再为自己喜欢的客户端逐个安装入口。当前 [build_plugin.py](../../../build_plugin.py) 将 Go 程序、资源、Skill 和 MCP 配置装入插件，绑定本机缓存位置。另有独立 CLI。若每个插件都拥有一套核心和配置，多个入口并存时升级、回退及模型管理容易分叉。

## 决定与备选

- Core 独立安装。Interface 可以独立安装、更新、移除。保留早期一键安装体验，默认选择唯一支持的 Codex 插件也可以，但分开报告两步结果。插件失败后仍可使用已工作的核心和独立开发、诊断、修复途径。
- 跨系统统一用户要完成的动作。当前 Windows x64 有双击安装器，Linux x86_64 有手工准备路径，均有原生 Codex CLI 依赖。便携包、系统包管理器、macOS 和 ARM64 是候选方案，仍需分别验证。安装不写项目许可。
- Interface 适配调用方，Runtime 适配执行框架，Provider 负责模型服务。主控和 Worker 可以使用不同框架。讨论以 Codex、OpenCode、Claude Code 和自研 Agent 的交叉组合检验边界，未宣称这些组合已支持。OpenCode Go 在当前项目中是推理服务。

## 主控如何使用

当前查询版有 probe、status。委派版增加 self_check、run、send、review、interrupt，工具名均有 relayfinch_ 前缀。[MCP 注册](../../../cmd/relayfinch/mcp.go)和[委派处理](../../../cmd/relayfinch/dispatch.go)提供可调用操作、参数、描述及提示。[日常 Skill](../../../plugin/skills/relayfinch/SKILL.md)指导选择、对账、返工和验收，[引导 Skill](../../../plugin/skills/setup/SKILL.md)说明接入。提示词不提供强制权限保证。

优先让创建、查询、继续、中断、取结果和评审等动作在各入口语义一致。讨论过 list、continue、result 等候选名称，未决定重命名。先利用现有工具发现和 probe。专用能力发现协议暂缓，待多个入口确实需要动态协商模型、额度、操作及限制时重评。

## 重评条件

接入第二个客户端或独立升级时，核验版本兼容、插件如何找到可信核心、共享配置归属及旧缓存迁移。模拟插件安装失败、移除一个入口及回退，检查另一个入口和独立修复路径仍可使用。
