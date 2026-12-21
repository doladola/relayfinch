# 发布清单

本页描述本地候选包的制作与验收。发布、打标签和推送需要另行安排。

## 0.2.3 本地候选版本

以下仅描述 0.2.3 本地候选包的准备与验收范围；尚未发布、打标签或完成目标平台验收，未验证前不要声明正式支持。

- 状态细节与执行证据（Dogfood 04/05）：`relayfinch_status` 详情默认返回完整 `evidence`；常规进度可选 `compact=true`，只省略 `evidence`，不截短摘要、用量、执行汇总、时间戳或事件字段；诊断、评审和验收使用默认或 `compact=false` 的完整详情。Shell `file_changes` 仅在批次比较完整有效时记录已知整数（包括 `0`），未知或跳过时省略；`execution_summary.file_changes` 的 `0` 不能区分已确认无变化与未知。语义见[用户指南](../user/PLUGIN.md#如何解读执行证据)。
- 版本对齐：`plugin/plugin.json`、`cmd/relayfinch/mcp.go` 的 `pluginVersion`、MCP/App Server 握手、探测/自检和安装指南缓存路径均为 `0.2.3`。每个新客户端会话先调用 `relayfinch_probe`，核对主机、用户、实际工作区、版本与项目授权。同一实际目录的新会话可以沿用有效的项目许可，但 `relayfinch_status` 只能看到当前会话线程自己的任务；查看先前任务需回到原会话（见[用户指南](../user/GUIDE.md#常见问题)）。许可键包含精确目录，另一个 Git worktree 需要单独授权，本身不会显示 `self_check=stale`；只有同一目录的既有许可在二进制、构建或版本变化后才会显示 `self_check=stale`，且不会自动续授。
- 本地候选验收前运行[聚焦离线测试](TESTING.md#插件与命令行测试)；完整回归、目标平台构建与打包由控制器执行。未完成前仅保留为本地候选。

## 0.2.2 本地候选版本

以下仅描述 0.2.2 本地候选包的准备与验收范围；尚未发布、打标签或完成目标平台验收，未验证前不要声明正式支持。

- 开发任务证据补全（Dogfood 03）：详情中的 `execution_summary` 仅在按 `task_id` 或 `request_id` 查询时返回，汇总原生 `fileChange` 事件数及 `develop` + `workspace-write` 任务中 Shell 批次检测到的变更文件数；`first_write_seconds` 也可由检测到变更的 Shell 命令更新。字段语义、检测上限、重叠跳过、隐私及“首次观察而非精确写入时间”的约束见[用户指南](../user/PLUGIN.md#如何解读执行证据)。
- 版本对齐：`plugin/plugin.json`、`cmd/relayfinch/mcp.go` 的 `pluginVersion`、MCP/App Server 握手、探测与自检返回及安装指南缓存路径应为 `0.2.2`。`build_plugin.py` 的 `target_cache` 将含 `0.2.2` 的命令路径写入 `.mcp.json`，并将 `version=0.2.2` 写入 `.codex-plugin/plugin.json`（不是缓存路径）；`test_plugin.py` 接收尚未做缓存定位的可移植市场目录并准备隔离安装，核验安装与探测版本，以及委派包的 `relayfinch_self_check`。升级后先运行探测，已有许可显示 `self_check=stale`，不会自动续授。
- 本地候选验收前运行[聚焦离线测试](TESTING.md#插件与命令行测试)和下方手动步骤；完整回归、目标平台构建与打包由控制器执行。未完成前仅保留为本地候选。

手动验收（目标平台；仅使用临时 `CODEX_HOME`、合成凭证和本机回环服务）：

1. 在临时 `CODEX_HOME` 和全新市场目录分别构建默认包与 `--dispatch` 委派包；核对 `target_cache` 后 `.mcp.json` 的命令路径含 `0.2.2`，`.codex-plugin/plugin.json` 的 `version` 为 `0.2.2`（该文件不存缓存路径）。运行 `test_plugin.py` 时传入缓存定位前的可移植市场目录，由其准备隔离安装；确认默认包 2 个工具、委派包 7 个工具且 `relayfinch_self_check` 仅在委派包，安装/探测/自检版本一致且未授权时不自动授权。
2. 在临时 Home 的未授权临时项目中调用 `relayfinch_probe`，确认无 `project_permission`、`dispatch_enabled=false`；授权 `workspace-write` 并以 `develop` 模板运行含 Shell 写入和原生文件变更的合成任务，仅使用合成凭证和本机回环服务；按 `task_id` 查询确认 `execution_summary` 与 `first_write_seconds` 存在，列表查询不含详情字段。
3. 在临时环境升级或替换已授权程序，确认探测返回 `self_check=stale`、派发被拒绝且未自动续授；重新执行授权命令并再次探测后才恢复。核对写入检测证据未保存工作区文件路径、命令正文、原始输出或补丁内容。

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
