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

- P1 运行在单个默认配置容器中，未模拟两个独立 Host 进程在锁持有者消失后的竞争；在单进程内已覆盖 statement_timeout、死锁、序列化冲突与双接管。
- P2 已覆盖跨实例句柄、越界指针、依赖登记、两段处理链与预先登记的 p95 预算，但未覆盖更长的链、长时间运行的资源增长和四平台目标。四个 import 的签名已被调用，但尚未冻结。
- P3 已覆盖旧客户端版本拒绝、摘要校验的资源与各包导入图，但未覆盖缓存页面的资源保留窗口，以及跨真实历史版本的兼容样例。
- P4 在获得原生 Windows arm64 主机前保持 blocked；SQLite 备份、命名管道通道、持久制品发布与原生停止处理都未验证。任何平台支持声明都不得引用 F0。
- Go 归档经过会改写内容的代理（请求 go1.27.3 得到 go1.25.5），与编译器行为相关的结论在工具链变化后须重测。
- React 与 PostgreSQL 结果来自单一宿主配置和单一浏览器构建。

F1 建立真实包、出现 Windows arm64 runner，或发行锁固定工具链时，应重访本决定。

## Verification

命令与观测结果与证据同存：

- P1：9 步通过。旧事务先取得所有权行，随后实例锁持有者断开；第二个会话取得锁后，其接管仍被该在途事务阻塞 202ms，新 epoch 在其提交后 2ms 提交。旧 epoch 条件更新命中 0 行；`lock_timeout=300ms` 的接管以 55P03 失败；有界语句在 200ms 后以 57014 失败；逆序加锁的两个事务产生 40P01；并发 SERIALIZABLE 写入者得到 40001。两个同时发起的接管恰好一胜一拒（`observed=[epoch-2 epoch-3]`）。旧 epoch 已提交的事实保留。
- P2：23 步通过。往返返回 `value_text=42`；9007199254740993 返回 `18014398509481986`。宿主拒绝截断 JSON、第二个文档、错误 invocation、合法写入后 trap、超过 64 KiB 的合法响应、超过 8 KiB 的 stderr 洪泛与重复键请求。睡眠与阻塞 import 分别在 200ms、301ms 被取消。imports 在短缓冲返回 -2、预算耗尽返回 -4、关闭后返回 -3、在第二个实例复用句柄返回 -3、越界指针返回 -1；预算用例每次都关闭句柄，只有单次调用查询计数能终止循环；重复 `ok` 键的响应与携带 plan 的失败响应都被拒绝；宿主登记 `example.row_count@1.0.0` 依赖。两段处理链返回 42 与 84。实测 p95 8.12ms，低于预先登记的 50ms 预算。40 个信封中预期合法者全部通过 `jsonschema` 校验，故意畸形者失败。
- P3：18 步通过。两个独立构建的插件挂载后 `reactIsHostReact`、`themeIsHostContext`、`routeIsHostContext` 均为 true；主题与路由变化同时到达两者；hook 状态彼此隔离；范围上下界均被拒绝（`[18.0.0, 19.0.0)` 与 `[19.99.0, 20.0.0)`）；摘要与清单不符的插件以 `integrity mismatch` 被拒；缺失插件产生 `load failed`；旧客户端 SDK 0.0.9 得到 `UNSUPPORTED_VERSION`，0.1.0 正常；每个包只导入 `react`、`react/jsx-runtime` 与 `@fons/web`；共享运行时被篡改时所有插件都被拒；无未捕获页面错误。
- P4：探针在 linux/amd64 通过（SQLite 及其 `VACUUM INTO` 备份、guest 往返、四个 imports、250ms 取消、staging 到 release 的原子发布），并交叉编译出 14.4 MB 的 PE32+ AArch64 二进制。`verify.ps1` 拒绝非 Arm64 的操作系统或进程架构，检查 `go env GOOS/GOARCH`，并拒绝未报告 `windows/arm64` 的探针结果。原生运行没有记录。

未覆盖：生产负载、其他浏览器、其他 Go 工具链、原生 Windows 或 ARM 硬件，以及 Consequences 中列出的具体缺口。
