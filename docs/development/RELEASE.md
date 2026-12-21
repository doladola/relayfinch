# 发布清单

本页描述本地候选包的制作与验收。发布、打标签和推送需要另行安排。

## 1. 固定输入

- 在干净检出中记录提交、平台和工具版本。对齐 plugin/plugin.json 的 version、cmd/relayfinch/mcp.go 的 pluginVersion 和[安装指南](../user/PLUGIN.md)中的缓存路径。另行核对 transport.go 中客户端握手版本的用途。
- 运行[默认回归和安装测试](TESTING.md)。真实服务测试与压力测试默认关闭。
- 检查 Git 作者和提交邮箱、完整公开历史、文件清单及敏感信息。审阅 [MIT 许可证](../../LICENSE)和第三方依赖的再分发要求。整理用户可见的变化与兼容性说明。

## 2. 制作候选包

在仓库根目录使用新的输出路径。示例为 PowerShell 7。

```powershell
./build.ps1
python -I build_plugin.py windows dist/plugin-windows/market
python -I build_plugin.py linux dist/plugin-linux/market
```

| 发行物 | 应包含 | 检查方式 |
| --- | --- | --- |
| 独立 CLI | dist 下对应平台完整的 relayfinch 目录、许可和说明 | 解压到新目录，验证执行权限、资源相对路径和 doctor |
| 插件 | 对应平台的 market 目录、根目录 build_plugin.py、使用说明与许可 | 保留 market/.agents 等隐藏文件。在目标主机按安装指南执行 prepare，验证默认包和可选委派包 |

只分发未绑定主机的模板。不要打包用户缓存、生成的个人绝对路径、密钥、账本、实验目录或整个 dist。脚本不会自动完成压缩、签名或上传。打包说明时保留用户手册间的相对链接。

## 3. 在目标平台验收

- 解压后验证文件列表和 SHA-256。Linux 检查可执行位。分别在两个目标平台运行，交叉编译成功不算运行验证。
- 在临时 Home 中验证安装、两工具只读模式、六工具委派模式、拒绝审批、撤销、禁用和卸载。检查用户自有数据仍在。
- 只有实际验证了兼容旧包和现有账本，才声明支持该升级或回退路径。列出处于试验状态的功能和未通过的环境。
