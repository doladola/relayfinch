# Windows Desktop 隔离验收

目标是验证默认查询包在真实桌面进程中的安装、重新加载和回退。分开记录离线回归、桌面观察、环境清理，各项标注通过、失败或未验证。任一缺失都不能宣称整体验收通过。

## 准备一次性测试机

在获准的独立虚拟机中使用普通测试账户和全新用户目录。关闭共享目录、剪贴板、盘符映射和配置同步。禁止挂载开发机 Home。准备 Windows x64、PowerShell 7、原生 Codex CLI、Desktop、Python 3.12 和[独立工具链](ENVIRONMENT.md)，预缓存依赖与完整 Git 历史。记录系统、客户端、CLI 版本、源码提交和两个可信包的校验和。安装前从虚拟机外保存干净快照，记录快照 ID。

默认拒绝外网，模拟服务仅监听回环地址。使用合成样本，不导入密钥、项目许可、会话或账本，不开启 Hook。先在源码根目录执行以下离线检查。

```powershell
python -I -B -m unittest discover -s scripts -p test_desktop.py
python -I -B scripts/upgrade.py
```

[升级回归](TESTING.md#跨版本升级与回滚)验证安装中断、缓存损坏和独立恢复。失败时记录阶段与退出码，检查临时目录是否残留，停止升级。若 Desktop 不能通过已批准的模拟环境启动新会话，标记桌面项未验证。禁止自动切换到真实服务。真实客户端安装和服务测试需另行明确授权。付费试验还需确定项目、允许外发的样本、模型、单次和累计费用上限，在供应端设置硬限额。无法限额、计量缺失或达到上限就停止，不重试。

## 三次新会话

以下步骤仅在获准的测试机内执行。在同一源码根目录工作，使用默认 CODEX_HOME。按[安装手册](../user/PLUGIN.md#准备本地插件市场)将两个不同版本的查询包分别绑定到本机，路径记为 $oldMarket 和 $newMarket。每次修改安装前退出 Desktop，确认相关进程已退出。每条命令退出码必须为零。

1. 运行 `python -I scripts/recover.py status`，确认 stable 和 pending 为空且无已有安装。执行 `python -I scripts/recover.py install "$oldMarket" --yes`。启动 Desktop，打开项目并新建 baseline 会话。采集下文的探测和线程文件。在该会话中按[独立安装和回滚](../user/PLUGIN.md#独立安装和回滚)用 baseline-probe.json 执行 confirm，再保存 status。
2. 退出客户端，执行 `python -I scripts/recover.py install "$newMarket" --yes`。重启并新建 candidate 会话，采集三份文件。核对 pending.ready 为 true，stable 仍为旧版。**不要确认候选版**，否则会替换回退目标。
3. 退出客户端，执行 `python -I scripts/recover.py rollback --yes`。重启并新建 restored 会话，采集三份文件。检查旧版已加载且 pending 为空。逐次核对实际主机、用户、目录与预期一致，记录审批次数、进程退出情况和异常。

每次在 Desktop 新会话调用 relayfinch_probe，把原始 JSON 对象保存到工作区外的测试账户私有目录。以下示例使用预先创建的 C:\rf-private，三次分别设置阶段名 baseline、candidate、restored。在线程内执行，禁止手填或覆盖 CODEX_THREAD_ID。只保留 JSON 对象，不含 Markdown 围栏。

```powershell
$phase = 'baseline'
$dir = 'C:\rf-private'
# 探测文件命名为 "$dir\$phase-probe.json"
if (-not $env:CODEX_THREAD_ID) { throw 'Missing thread' }
$env:CODEX_THREAD_ID | Set-Content "$dir\$phase-thread.txt" -Encoding utf8
# baseline 在 confirm 成功后才执行下一行
python -I scripts/recover.py status > "$dir\$phase-status.json"
```

从同一项目根目录运行[离线核对工具](../../scripts/desktop.py)，将示例版本替换为两份包的实际版本。

```powershell
python -I scripts/desktop.py C:\rf-private 0.2.2 0.2.3
```

退出 0 只说明九份文件相互一致。工具无法证明文件来源、桌面进程真实性或虚拟机已销毁。合成测试不能替代人工观察。

## 异常与清理

- 断电或安装回执丢失时先退出客户端并查 status。pending 未就绪时禁止 confirm。已有 stable 时按安装手册从独立备份回滚，再开新会话核对。首次安装未确认时 rollback 撤销安装。备份校验失败立即停止，隔离该快照并记录失败。
- 无论成功、失败或中断，退出客户端并确认没有残留任务、子进程或监听端口。仅导出脱敏结果和错误类别。关闭虚拟机，从宿主机恢复初始快照并删除差分盘，或销毁整机和测试卷。撤销临时凭证。禁止提交原始文件。
- 恢复快照后重新启动，检查 status 与初态一致、插件缓存和私有证据目录不存在、合成项目无改动。销毁路线从宿主机核对实例与磁盘均已消失。记录核验人、时间和结果。无法确认清理时隔离测试机，禁止复用。
