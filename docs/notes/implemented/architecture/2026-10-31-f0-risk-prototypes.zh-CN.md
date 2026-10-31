# Agent Note: F0 风险原型放在可删除的原型目录

Status: implemented

[English](2026-10-31-f0-risk-prototypes.md) | 简体中文

## Problem

仓库最初只有设计文档。实施计划要求 F1 之前完成四项 F0 实验：PostgreSQL 所有权与 epoch 换代排序、Go 到 WASI 的处理器往返、独立构建插件的 React 共享运行时，以及 Windows arm64 原生运行。设计禁止在没有原生证据时把这些记为已支持，第 12 节也把目标源码树当作意图，并不要求预先建空包。

这项工作需要确定原型位置、锁定工具链、规定证据格式，并显式记录环境偏离，使后来的读者能区分真实测量与由编译推断出的结论。

## Decision

所有 F0 产物放在 `prototypes/f0/`，不进入第 12 节列出的目标目录。Go 实验共用一个模块（`fons.dev/f0proto`）并固定依赖；React 实验使用独立的 pnpm 工作区。原型可删除，不是 SDK。

每个实验把机器可读证据写入 `prototypes/f0/evidence/`，包含运行时版本、命令、观测结果，以及明确的 `passed`、`failed` 或 `blocked` 结论。blocked 必须写明缺失的环境，永远不计为通过。

已交付结果：

| 实验 | 结论 | 证据 |
| --- | --- | --- |
| P1 PostgreSQL 所有权、实例锁与 epoch 排序 | passed | `evidence/p1-ownership.json` |
| P2 wazero 上的 `processor/v1`，真实 Go wasip1 guest | passed | `evidence/p2-processor.json` |
| P3 两个独立构建插件的 React 共享运行时 | passed | `evidence/p3-react.json` |
| P4 Windows arm64 原生运行 | blocked | `evidence/p4-windows-arm64.json` |

宿主上实际观测到的工具链：

| 项目 | 实测 | 说明 |
| --- | --- | --- |
| 操作系统／CPU | Debian 12，Linux x86_64，4 vCPU | 无 Windows 或 ARM 硬件 |
| Go | go1.26.0 linux/amd64 | 模块的 `go` 指令前移了工具链；P1/P2 二进制由 go1.25.5 产出并记录该版本 |
| Node | v22.23.4 | 驱动 Vite 与 Playwright |
| PostgreSQL | postgres:16.14 | 127.0.0.1:55432 上的临时 `--rm` 容器 |
| Chrome for Testing | 151.0.7922.34 | 无头运行，由 playwright-core 驱动 |
| React | 19.3.1 | 通过宿主 import map 只提供一份 |

PostgreSQL 实例用 `docker run --rm` 为实验创建。文档规定的 Portainer 端点（172.18.0.2:9000）返回 HTTP 000 且没有凭据文件，因此没有使用保留给 Portainer 的 compose 生命周期。

## Alternatives considered

把原型直接放进 `cmd/fons`、`core`、`storage/` 会让 F1 骨架看似已经存在，并把一次性代码与待评审契约混在一起；第 12 节不要求预建包，因此未采用。

Debian bookworm 自带 `golang-go` 1.19，免下载即可安装，但 wazero 与当前 Go 模块生态假定使用现代工具链，用 1.19 只能验证无人计划发布的工具链。

通过 Portainer 部署 PostgreSQL 是文档路径，但内网端点不可达且没有凭据。复用宿主机上已有的 PostgreSQL 容器被否决，因为那些实例属于其他服务，超出本任务范围。

曾考虑用模拟执行 Windows arm64：设计要求原生证据，模拟的 Windows 执行回答不了实验提出的问题，故否决。

## Consequences

需要真实数据库、真实 guest 和真实浏览器才能回答的 F0 问题，现在有了测量结果而非假设：接管排序、guest 实例化成本与共享运行时行为都带有数字记录。

原型留在产品树之外，F1 可以从干净骨架开始。维护成本低，相应设计契约修订或确认后即可删除。

仍然存在的限制：P4 在获得原生 Windows arm64 主机前保持 blocked，任何平台支持声明都不得引用 F0。Go 归档经过会改写内容的代理（请求 go1.27.3 得到 go1.25.5），与编译器行为相关的结论在工具链变化后须重测。PostgreSQL 测量使用单宿主默认配置容器，验证的是协议排序而非生产调优。React 结果来自 Linux 上的一个无头 Chrome，不代表其他浏览器。

F1 建立真实包、出现 Windows arm64 runner，或发行锁固定工具链时，应重访本决定。

## Verification

命令与观测结果与证据同存：

- P1：接管在在途旧 epoch 事务后阻塞 1.202s；旧 epoch 的行锁核对读到 `epoch-2`，其条件更新命中 0 行；`lock_timeout=300ms` 的接管以 SQLSTATE 55P03 失败；旧 epoch 已提交的事实跨越换代保留。
- P2：3.2 MB 的 Go wasip1 guest 编译耗时 1.16s；往返返回 42；只读 host import 以十进制字符串返回 42；截断 JSON、超额响应、以及 2s guest 在 200ms 被取消均被拒绝；8 个 worker 共 200 次并发调用 562ms 完成且无失败；wasm p50 为 6.08ms，等价进程内调用为 0.655ns。
- P3：两个独立插件包报告 `reactIsHostReact=true` 与 `themeIsHostContext=true`；主题变化同时到达两者；hook 状态彼此隔离；声明 `react ^18` 的插件被宿主 19.3.1 拒绝；无未捕获页面错误。
- P4：探针在 linux/amd64 通过，并交叉编译出 14.4 MB 的 PE32+ AArch64 二进制，但原生运行没有记录。

未覆盖：生产负载、其他浏览器、其他 Go 工具链，以及原生 Windows 或 ARM 硬件。
