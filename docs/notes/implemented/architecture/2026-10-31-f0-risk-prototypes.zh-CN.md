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
| P1 PostgreSQL 所有权、实例锁与 epoch 排序 | 通过，但存在下列缺口 | `evidence/p1-ownership.json` |
| P2 `processor/v1` 信封与 `fons_query_v1` imports | 通过，但存在下列缺口 | `evidence/p2-processor.json`、`evidence/p2-schema.json` |
| P3 两个独立构建插件的 React 共享运行时 | 通过，但存在下列缺口 | `evidence/p3-react.json` |
| P4 Windows arm64 原生运行 | blocked | `evidence/p4-windows-arm64.json` |

本笔记不关闭 F0。三项通过只覆盖 Verification 中列出的场景；Consequences 中的缺口仍阻止 A01/A06/A08 的支持声明。

P2 的第一版使用自造信封和单个 `count_rows` import，评审时被否决并替换：现在发送文档规定的九字段请求，只接受 `ok:true`/`ok:false` 两种响应形态，并调用全部四个 `fons_query_v1` imports。信封另用仓库 Schema 独立校验。

宿主上实际观测到的工具链：

| 项目 | 实测 | 说明 |
| --- | --- | --- |
| 操作系统／CPU | Debian 12，Linux x86_64，4 vCPU | 无 Windows 或 ARM 硬件 |
| Go | go1.26.0 linux/amd64 | 模块的 `go` 指令前移了工具链；P1 证据记录 go1.25.5，该二进制由它产出 |
| Node | v22.23.4 | 驱动 Vite 与 Playwright |
| PostgreSQL | postgres:16.14 | 127.0.0.1:55432 上的临时 `--rm` 容器 |
| Chrome for Testing | 151.0.7922.34 | 无头运行，由 playwright-core 驱动 |
| React | 19.3.1 | 通过宿主 import map 只提供一份 |
| jsonschema | 4.26.0 | 独立信封校验 |

PostgreSQL 实例用 `docker run --rm` 为实验创建。文档规定的 Portainer 端点（172.18.0.2:9000）返回 HTTP 000 且没有凭据文件，因此没有使用保留给 Portainer 的 compose 生命周期。

## Alternatives considered

把原型直接放进 `cmd/fons`、`core`、`storage/` 会让 F1 骨架看似已经存在，并把一次性代码与待评审契约混在一起；第 12 节不要求预建包，因此未采用。

Debian bookworm 自带 `golang-go` 1.19，免下载即可安装，但 wazero 与当前 Go 模块生态假定使用现代工具链，用 1.19 只能验证无人计划发布的工具链。

通过 Portainer 部署 PostgreSQL 是文档路径，但内网端点不可达且没有凭据。复用宿主机上已有的 PostgreSQL 容器被否决，因为那些实例属于其他服务，超出本任务范围。

曾考虑用模拟执行 Windows arm64：设计要求原生证据，模拟的 Windows 执行回答不了实验提出的问题，故否决。

## Consequences

需要真实数据库、真实 guest 和真实浏览器才能回答的 F0 问题，现在有了测量结果而非假设：实例锁丢失后的接管排序、序列化冲突、guest 实例化成本、查询预算与共享运行时行为都带有数字记录。

原型留在产品树之外，F1 可以从干净骨架开始。维护成本低，相应设计契约修订或确认后即可删除。

仍然存在、并使 F0 保持未关闭的限制：

- P1 未覆盖 statement_timeout、死锁检测（40P01），以及实例锁持有者消失后两个接管同时开始的竞态。测量来自单个默认配置容器。
- P2 未覆盖跨实例句柄复用、越界指针运算、查询依赖登记、处理链，以及预先登记的性能阈值。四个 import 的签名已被调用，但尚未冻结。
- P3 未覆盖已加载旧页面与新宿主交互、404 之外的资源篡改，以及独立构建之间的完整依赖图。
- P4 在获得原生 Windows arm64 主机前保持 blocked；SQLite 备份、命名管道通道、持久制品发布与原生停止处理都未验证。任何平台支持声明都不得引用 F0。
- Go 归档经过会改写内容的代理（请求 go1.27.3 得到 go1.25.5），与编译器行为相关的结论在工具链变化后须重测。
- React 与 PostgreSQL 结果来自单一宿主配置和单一浏览器构建。

F1 建立真实包、出现 Windows arm64 runner，或发行锁固定工具链时，应重访本决定。

## Verification

命令与观测结果与证据同存：

- P1：实例锁持有者断开后，第二个会话取得实例锁，其接管仍被在途旧 epoch 事务阻塞 302ms，新 epoch 在该事务提交后 2ms 提交。旧 epoch 的行锁核对读到 `epoch-2`，条件更新命中 0 行；`lock_timeout=300ms` 的接管以 SQLSTATE 55P03 失败；并发 SERIALIZABLE 写入者以 SQLSTATE 40001 失败。旧 epoch 已提交的事实跨越换代保留。
- P2：17 步通过。文档规定的请求／响应往返返回 `value_text=42`；64 位值 9007199254740993 以十进制字符串 `18014398509481986` 返回。宿主拒绝截断 JSON、第二个文档、不匹配的 invocation ID、写出合法响应后 trap、超过 64 KiB 的合法响应、超过 8 KiB 的 stderr 洪泛以及含重复键的请求。2 秒 guest 睡眠与阻塞查询 import 分别在 200ms、301ms 被 deadline 取消。查询 import 在短缓冲返回 -2、预算耗尽返回 -4、关闭后返回 -3。30 次调用 p50 为 7.19ms；8 个 worker 共 120 次并发调用 446ms 完成且无失败。24 个信封全部用 `jsonschema` 对照仓库 Schema 校验，预期合法集合全部通过，故意畸形的响应校验失败。
- P3：14 步通过。两个独立构建的插件挂载后 `reactIsHostReact`、`themeIsHostContext`、`routeIsHostContext` 均为 true；主题与路由变化同时到达两者；hook 状态彼此隔离；`react 19.3.1 is outside [18.0.0, 19.0.0)` 与 `outside [19.99.0, 20.0.0)` 都被拒绝；缺失插件产生 `load failed` 而不阻塞其他插件；无未捕获页面错误。
- P4：探针在 linux/amd64 通过（SQLite、guest 往返、四个 imports、250ms 取消），并交叉编译出 14.4 MB 的 PE32+ AArch64 二进制。`verify.ps1` 拒绝非 Arm64 的操作系统或进程架构，检查 `go env GOOS/GOARCH`，并拒绝未报告 `windows/arm64` 的探针结果。原生运行没有记录。

未覆盖：生产负载、其他浏览器、其他 Go 工具链、原生 Windows 或 ARM 硬件，以及 Consequences 中列出的具体缺口。
