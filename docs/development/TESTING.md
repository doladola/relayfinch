# 运行测试

先阅读[开发环境说明](README.md)。请在仓库根目录运行以下命令。需要 Go 1.26、Python 3.12 和原生 Codex CLI。

## 插件与命令行测试

在隔离环境中运行以下 PowerShell 命令。请使用尚不存在的输出目录。Windows 写入和离线 Shell 测试需要正常用户进程。不要在嵌套沙箱失败后放宽 ACL。测试脚本会创建临时 Home，拒绝模型提出的派发请求；Go 集成测试在独立进程中使用回环 Responses 和合成凭证。

```powershell
$env:RELAYFINCH_LIVE_A12 = ''
$env:RELAYFINCH_STRESS = ''
go vet ./cmd/relayfinch
go test -count=1 -timeout 7m ./cmd/relayfinch
python -I build_plugin.py windows dist/preview-020
python -I test_plugin.py dist/preview-020
python -I test_plugin.py dist/preview-020 --approval --check-consent
```

### Linux 原生测试

在有原生 Codex CLI 的 Linux 主机上运行。输出目录必须尚不存在。

```sh
unset RELAYFINCH_LIVE_A12 RELAYFINCH_STRESS
go vet ./...
go test -count=1 -timeout 7m ./...
python3 -I build_plugin.py linux dist/linux-preview
python3 -I test_plugin.py dist/linux-preview --linux-stdio
python3 -I test_plugin.py dist/linux-preview
python3 -I test_plugin.py dist/linux-preview --approval --check-consent
```

如遇授权自检失败，先在独立短路径中复测。详见[验证范围与排查步骤](VALIDATION.md)。

## 可选测试

- **并发测试**默认运行六轮。要在隔离环境运行六十轮五路并发测试，将 `RELAYFINCH_STRESS` 设为 `1`，执行 `go test -count=1 -run '^TestCapacity$' -timeout 15m -v ./cmd/relayfinch`。
- **真实服务测试**仅限 Windows，默认跳过。它会向 OpenCode Go 发送内容、消耗额度并保留私有样本。仅在获得明确外发授权后将 `RELAYFINCH_LIVE_A12` 设为 `authorized`，执行 `go test -count=1 -run '^TestA12$' -v ./cmd/relayfinch`。请独立检查生成的程序和测试结果。
