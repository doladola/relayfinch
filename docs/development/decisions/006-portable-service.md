# ADR-006 便携式主程序与独立 Codex 插件

**已进入[便携版实现与验收](../PORTABLE.md)** · [重构任务 #76](https://github.com/doladola/relayfinch/issues/76) · [讨论纪要](../DESIGN.md) · 部分替代 [ADR-001](001-core-interface-separation.md) 和 [ADR-005](005-core-hot-update.md)

## 安装与升级

首次迁移时，用户需要分别识别 CLI、插件、缓存和安装确认状态。旧 MCP 进程退出后安装才成功，原报错无法区分文件占用和权限问题。将产品收敛为两类独立下载、独立安装的产物。

- **主程序**按平台发布单个 Go 可执行文件。Windows 使用 `relayfinch.exe`，内嵌默认资源，首次运行在程序所在的可写目录生成 YAML 配置。数据、日志和运行状态默认相对该目录，不能依赖调用方工作目录。暂不做配置 TUI。
- **Codex Plugin 就是 Codex Adapter**。源码目标目录为 `plugins/codex/`。首期只验证 Windows ZIP，交给 Codex 原生安装和卸载。Windows 桌面端已验证 Skill ZIP 导入和随包原生 MCP 工具调用。插件不携带主程序，不安装或修复主程序。
- [#83](https://github.com/doladola/relayfinch/issues/83) 调整 Windows 安装边界。用户显式执行 `relayfinch install` 添加用户 PATH 并注册无触发器的当前用户任务。任务只在交互登录期间按需运行固定路径的 `serve`，权限为普通用户。插件不能自行注册。卸载只撤销本安装的注册和新增路径。未安装时仍可前台运行。
- 等待任务和未决派发结束，停止主程序，替换二进制，下次调用再启动。损坏时重新下载，开发阶段允许数据或配置不兼容。明确指出不兼容的文件和重置方式，由用户决定是否移走或删除。清空主程序目录会丢失许可和历史数据，插件及 PATH 项单独处理。

保留独立进程、用户范围内单实例、任务保护、可用时按需启动、空闲 10 分钟退出和独立开发入口。目标方案取消三版本管理、自动下载切换及自定义插件安装确认。当前版本操作仍见[命令行手册](../../user/CLI.md)。

## 两段通信

| 调用边界 | 约定 |
| --- | --- |
| Codex 与插件 | 遵循 [Codex 插件规范](https://developers.openai.com/plugins/build/plugins)。清单描述插件，Skill 指导使用，工具由插件声明的 MCP 服务提供。优先沿用现有本地 stdio 接入，不要求 Codex 理解下游 HTTP 接口。 |
| 插件与 RelayFinch | HTTP + JSON。双方配置使用一致的回环地址和端口，默认建议 `127.0.0.1:8765`。接口字段另定。插件传递会话、实际工作目录和请求 ID。主程序执行授权、作用域隔离和去重。 |

本机通信认证设计暂缓。回环地址不能证明服务身份。端口被其他程序占用或协议不匹配时报告冲突，不向未知服务发送任务或模型密钥，不自动终止进程。

## 首次执行与失败处理

```mermaid
sequenceDiagram
    actor U as 用户
    participant C as Codex 主控
    participant P as Codex Plugin
    participant R as RelayFinch
    participant W as Worker
    U->>C: 请求开发
    C->>P: 按插件规范调用委派工具
    P->>R: HTTP 健康检查
    opt 连接被拒绝且需要执行服务
        P->>P: 从 PATH 查找 relayfinch
        opt 找到可执行程序
            P->>R: server start 请求按需启动并验证就绪
        end
    end
    alt 提交前确认服务不可用
        P-->>C: 未派发，服务不可用
        C->>C: 在原授权范围内自行开发
    else 服务就绪
        P->>R: HTTP + JSON 提交任务及请求 ID
        R->>R: 核对授权、作用域及重复请求
        alt 首次受理
            R->>W: 启动任务
            R-->>P: 受理回执
            P-->>C: 返回任务 ID
            W-->>R: 持久化结果
            C->>P: 查询结果
            P->>R: 查询原作用域
            R-->>P: 返回结果
            P-->>C: 交付主控验收
        else 被拒绝或重复
            R-->>P: 拒绝原因或已有任务
            P-->>C: 不启动第二个 Worker
        end
    end
    Note over R: 全实例连续空闲 10 分钟后退出
```

加载插件、静态查询和普通状态轮询不启动服务或延长驻留。PATH 中找不到程序时，用户可自行修复 PATH、重新放置程序或手动启动。若请求已发出却没有回执，按原作用域和请求 ID 对账，确认未执行后才可接管。不能将回执未知当作未派发。
