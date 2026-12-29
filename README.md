# RelayFinch（信雀）

> Delegate the work. Keep the flow.

RelayFinch 让你在 Codex 会话中把代码查找、修改和测试交给后台任务。你可以继续处理其他工作，稍后在原会话查看结果、检查改动，或请执行任务的模型继续修改。

例如，要弄清一个命令行选项是怎样生效的，可以在启用委派后这样问 Codex：

> 请用 RelayFinch 查找 `--request-id` 的解析和校验代码。列出文件、函数和相关测试，不要修改文件。

## 安装

支持 Windows x64 和 Linux x86_64。请在项目所在的主机上安装原生 Codex CLI，然后选择一种使用方式。

- [Codex 插件](docs/user/PLUGIN.md)适合在对话中使用。默认安装只提供环境检查和任务查询。要创建任务，安装时加上 `--dispatch`，再为项目授权。
- [独立命令行工具](docs/user/CLI.md)适合在 Codex 会话中用命令管理任务。新版 CLI 解压后直接运行，无需安装 Skill；独立 CLI Skill 已停止分发，已有安装不会被自动改动。两种方式的授权范围不同，请勿同时启用两套触发器。

**委派会把任务说明、模型读取的项目内容和命令结果发送到 OpenCode Go，并消耗额度。** 只读探索也会发送这些数据。如果项目包含不能外发的资料，请先隔离这些资料，或只使用默认插件查询状态。

RelayFinch 使用独立的 `~/.relayfinch` 数据目录。旧版工具的授权和任务记录不会自动迁移。切换前请先收取旧任务的结果，停用旧版触发器，再按需为项目授权。

## 使用说明

[任务示例与故障处理](docs/user/GUIDE.md) · [用量和预算](docs/user/CLI.md#用量和预算)

## 参与开发

[开发者指南](docs/development/README.md)包含环境准备、架构、验证记录和发布步骤。

## 许可证

[MIT](LICENSE)
