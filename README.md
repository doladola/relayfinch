# RelayFinch（信雀）

![RelayFinch logo](logo.svg)

> Delegate the work. Keep the flow.

RelayFinch 让你在 Codex 会话中把代码查找、修改和测试交给后台任务。你可以继续处理其他工作，稍后在原会话查看结果、检查改动，或请执行任务的模型继续修改。

例如，要弄清一个命令行选项是怎样生效的，可以在启用委派后这样问 Codex：

> 请用 RelayFinch 查找 `--request-id` 的解析和校验代码。列出文件、函数和相关测试，不要修改文件。

## 安装

[0.3 便携版安装与升级](docs/user/PORTABLE.md) · [独立开发环境](docs/development/ENVIRONMENT.md)

Windows 和 Linux x64 分别下载单个主程序。使用 Windows Codex 桌面端时，另行导入 Codex 插件 ZIP。主程序按需启动，空闲十分钟退出。配置与数据保存在程序目录。

**委派会将任务说明、项目内容和命令结果发往 OpenCode Go 并消耗额度。** 仅在同意外发时授权项目。请在可信个人主机上使用，回环接口暂未实施本机身份认证。

## 使用说明

[任务示例与故障处理](docs/user/GUIDE.md) · [用量和预算](docs/user/CLI.md#用量和预算)

## 参与开发

[开发者指南](docs/development/README.md)包含环境准备、架构、验证记录和发布步骤。

## 许可证

[MIT](LICENSE)
