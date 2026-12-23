# Plugin Creator 私有分发验证

[Issue #28](https://github.com/doladola/relayfinch/issues/28) · 2026-12-23 · 基线 9996c48

**保留现有安装和恢复入口。** 已确认个人私有包可保存 Windows 可执行文件。桌面端能否发现并启动它、能否免去路径绑定和手动恢复管理，仍需隔离机验证。没有切换开发机的 v0.2.3、修改原市场或操作 stable / pending。

## 观察记录

Windows amd64，Go 1.26.9、Python 3.12.12、Plugin Creator 0.1.28。外部市集回归使用 Codex CLI 0.180.0-alpha.5。未在真实 GUI 安装，ChatGPT 和 Codex Desktop 的验收版本均未记录。仅 A 上传到个人账号，范围 USER / PRIVATE，未共享。平台自动补充作者资料，勿公开原始回执和生成的清单。

| 环节 | 判定 | 脱敏证据与边界 |
| --- | --- | --- |
| 私有创建 A | 原生支持 | create_plugin 返回 created、0.1.0。get_plugin_files 回读 Skill、根清单、mcp.json 和 8,174,080 字节的 EXE。仅核对文件名和大小，未比对云端二进制哈希。 |
| 注册和启动 | 本地通过，客户端未验证 | 根 mcp.json 保留 stdio 与 `${PLUGIN_ROOT}/bin/relayfinch-lab.exe`。平台新增的 .codex-plugin/plugin.json 声明 skills，未声明 mcpServers。客户端可能只发现 Skill。 |
| GUI 安装 A | 未验证 | 缺少获准的隔离客户端。开发机不安装。 |
| GUI 升级及恢复 | 未验证 | B 仅本地构建。离线在新目录依次运行 A、B、A、B，移走 B 程序后启动失败，重新解包 A 可运行。未测试客户端自动回滚。 |
| GUI 卸载和重装 | 未验证 | 离线进程退出后临时目录可清除，合成用户文件保留。没有真实客户端缓存、配置或进程证据。 |
| 外部市集 | 需额外步骤 | 默认包临时 Home 回归通过，需注册市集并绑定缓存路径，见[插件手册](../user/PLUGIN.md)。 |
| 手动 MCP | 需额外步骤 | 需自行指定程序路径、维护注册及清理。仅验证直连 stdio，不计为原生安装。 |

## 离线复现

在已缓存依赖的 Windows amd64 工作树执行[构建及验证脚本](../../scripts/creator_lab.py)，输出目录须为新目录。脚本不上传、不调用客户端、不读取正式账本。

```powershell
python -I scripts/creator_lab.py dist/creator-lab
```

[独立探针](../../scripts/testdata/creator/main.go)使用仓库的 Go MCP SDK，只有 relayfinch_lab_probe。版本编入程序。脚本代替宿主展开插件根路径，分别从模拟项目和插件根目录启动，核对握手、工具列表、版本、cwd 分类、dispatch_enabled=false 和 relayfinch_run 被拒绝。探针没有派发实现，不验证正式插件的项目授权逻辑。other 仅表示不在插件根或 bin，不能证明工作目录就是项目。

本次 ZIP 的 SHA-256 如下，重新打包时间不同会影响摘要。

- A 0.1.0 · 785702649ff614901c2626733646fbf4d30aa2aae13ce7000f96effd87f64783
- B 0.2.0 · ce9b8e3219180c1817782e96f150c03b58e073c523f5c7812f857ed1f7bf005b

## 隔离机续验

1. 另获真实客户端测试授权后，在干净的 Windows amd64 账号记录系统和客户端版本、账号范围、基线工具、进程、配置和缓存，放置合成用户文件。分别记录两个客户端的 GUI 操作和提示。禁止添加外部市集、手工配置 MCP、运行 prepare、授权项目或连接付费模型。
2. 从个人私有插件页安装 A，新会话检查 lab-check 和唯一的 relayfinch_lab_probe，核对 0.1.0、派发关闭、无派发工具。用本机进程信息对照程序位置和项目目录，只留分类。若仅 Skill 可用，先核对兼容清单与启动错误。正式服务拒绝以插件根作为项目。
3. A 验收后才更新同一插件。核对插件和当前发布 ID，保留私有范围。新会话验证 B 的 Skill 和运行版本均为 0.2.0，只有一次注册，无 A 路径依赖和新增权限。在可还原快照中模拟启动失败，检查能否恢复 A 或按[独立入口](ENVIRONMENT.md)继续修复。
4. GUI 卸载并重启，新会话核对 Skill、工具和 MCP 均消失，对照进程、缓存及配置差异，确认合成数据仍在。重装后再次探测。每步记录原生支持、需额外步骤、不支持或未验证，并列出手动步骤和脱敏错误。

任一客户端无法启动时保留外部市集和[独立恢复](RESUME.md)，另行评估仅分发 Skill 的价值。所有步骤通过后再讨论正式迁移。
