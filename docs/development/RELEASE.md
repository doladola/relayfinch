# 发布清单

本页描述本地候选包的制作与验收。发布、打标签和推送需要另行安排。

## 0.2.1 本地候选版本

- 查询包保持两个工具。委派包新增无参数的 `relayfinch_self_check`。验收时在未授权、无凭证的临时项目中调用，检查两个模板均通过且未生成正式账本。
- `develop` 默认使用 `max`。普通任务默认限时 30 分钟，开发任务在原回合尝试两次收尾。按任务查询可查看脱敏执行证据。详见[用户指南](../user/PLUGIN.md#开发任务的时间和用量)。
- 插件清单、MCP 服务和 App Server 客户端握手使用同一版本号。版本、程序路径与资源变化会影响授权校验。切换版本后先运行探测，禁止自动续授。旧版 Hook 不会自动改写。

## 1. 固定输入

- 在干净检出中记录提交、平台和工具版本。对齐 plugin/plugin.json 的 version、cmd/relayfinch/mcp.go 的 pluginVersion 和[安装指南](../user/PLUGIN.md)中的缓存路径。另行核对 transport.go 中客户端握手版本的用途。
- 运行[默认回归和安装测试](TESTING.md)。真实服务测试与压力测试默认关闭。
- 检查 Git 作者和提交邮箱、完整公开历史、文件清单及敏感信息。审阅 [MIT 许可证](../../LICENSE)和第三方依赖的再分发要求。整理用户可见的变化与兼容性说明。

## 2. 制作候选包

在 Windows amd64 和 Linux amd64 上分别从仓库根目录运行[离线 CI 入口](TESTING.md#自动化离线回归)。两个平台使用各自的 Codex 压缩包和新的输出目录。Linux 使用 `python3`。如果已准备好相同依赖，直接运行第二条命令。

```powershell
python -I scripts/ci.py prepare ../codex-ci.tgz
python -I scripts/ci.py test ../codex-ci.tgz --output dist/verified
```

| 发行物 | 应包含 | 检查方式 |
| --- | --- | --- |
| 独立 CLI | 完整的 relayfinch 目录、许可和说明 | 解压到新目录，验证执行权限、资源相对路径、doctor 和 self-check |
| 插件 | 对应平台的 market 目录、根目录 build_plugin.py、使用说明与许可 | 保留 market/.agents 等隐藏文件。在目标主机按安装指南执行 prepare，验证默认包和可选委派包 |

[打包脚本](../../scripts/package_release.py) 由测试入口在隔离环境调用。它从 Git HEAD 导出源码、插件、Skill、手册和许可，拒绝这些输入与提交不一致的情况。Windows 生成 ZIP，Linux 生成 tar.gz。每个平台的两个包共享相同的原生程序，分别包含 BUILD.json、README.md、LICENSE 和 THIRD_PARTY_NOTICES.txt。后者收集 Go 标准库及链接模块根目录的许可与声明，正式发布前仍需人工核对再分发要求。

仅在两个包都通过解压验收后保存归档和同目录的 SHA256SUMS。Linux 上运行 `sha256sum -c SHA256SUMS`，Windows 上用 `Get-FileHash -Algorithm SHA256` 核对单个文件。校验和不能代替签名。不要混合覆盖不同平台的校验文件。

拉取请求执行构建和验收，不上传产物。推送到 main 或手动运行后，通过的作业在 GitHub Actions 保存候选包 7 天。工作流不打标签、不签名、不创建 Release，也不上传到插件市场。独立的 `build.ps1` 和 `build_plugin.py` 仍可用于开发构建。

## 3. 在目标平台验收

- 解压后验证文件列表和 SHA-256。Linux 检查可执行位。分别在两个目标平台运行，交叉编译成功不算运行验证。
- 在临时 Home 中验证安装、两工具只读模式、七工具委派模式、拒绝审批、撤销、禁用和卸载。检查用户自有数据仍在。
- 只有实际验证了兼容旧包和现有账本，才声明支持该升级或回退路径。列出处于试验状态的功能和未通过的环境。
