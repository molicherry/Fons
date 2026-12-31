# Fons 实施计划

[English](implementation-plan.md) | 简体中文

更新于 2026-12-29，依据[项目设计方案 v0.6](design.zh-CN.md)、[架构约束](architecture-constraints.zh-CN.md)和[详细设计](detailed-design/README.zh-CN.md)。

默认 [F1 SQLite 业务流程](f1-acceptance.zh-CN.md)保持无界面。[F2a](f2a-processors.zh-CN.md) 提供限定范围的 [processor/v1](processor-v1.zh-CN.md) 执行和[本地协同恢复](f2a-recovery.zh-CN.md)。独立的 [F2 工作区](f2-workspace.zh-CN.md)提供 F2b [Web SDK v1](web-v1.zh-CN.md) 和 F2c 命名源与持久执行。[F2 原生验收](f2-acceptance.zh-CN.md)列出具体组合、失败轮次和验证边界。

各开发批次遵守 [工程开发与决策记录规范](development.zh-CN.md)：非平凡决定先检索并维护相应笔记，实际完成与验证后再更新状态。公共规范及其开发检查已经加入仓库，不代表 F0 风险原型或框架功能已经完成。

## 1. 实施顺序

先按详细设计索引确认公共契约及本批范围可交接。实施团队验证高风险假设，设计负责人据结果修订相关契约，再用一个业务流程驱动最小框架，随后扩展插件形式与数据源。主线为：

```text
F0 风险原型
 → F1 SQLite + headless 业务闭环
 → F2a 独立 Wasm 处理器
 → F2b 独立 React 界面插件
 → F2c 多数据源与持久执行
 → F3 组合、故障及四平台验收
 → F4 发布
```

F0 的原型可以并行，F2b/F2c 的独立工作也可提前开展。阶段之间按共享契约和验收结果衔接，不要求所有开发严格串行。遇到平台设备或依赖阻塞时，记录未通过项并继续不依赖它的工作；不能据此将该阶段标记完成。

当前产品执行范围（维护者于 2026-11-06 指定）：暂缓两个 ARM64 目标，继续独立 F1 工作。Linux amd64 与 Windows Server 2022 amd64 原生最小回归现已通过，原始报告及已测源码提交见 [F1 证据索引](evidence/f1/index.json)。F0-E04 保留原 blocked 判定；下列四平台要求仍是更广的设计／发行目标；本次例外仅暂缓 ARM64，不免除 Windows amd64 原生最小验证。参见[决策记录](notes/implemented/architecture/2026-11-06-f1-headless.zh-CN.md)。

## 2. F0：先证明关键假设

确定 Go、SQLite、wazero、React 等候选版本、最低 OS 及许可要求；获得四目标原生设备或可信 runner。以独立、可删除的原型验证四项风险，暂不设计完整 SDK：

| 原型 | 要回答的问题 | 完成证据 |
| --- | --- | --- |
| PG 所有权 | 实例锁连接失联时，其他连接的旧事务能否与 epoch 换代正确排序？ | 真实 PG 多连接测试：旧事务持锁时接管等待；换代完成后旧 epoch 写入被拒绝 |
| Go/WASI | `_start`、stdin/stdout、只读 import 及取消是否可用？每调用创建实例的成本是否可接受？ | 实际 Go guest 往返；超时和超额回收；与等价 Go 函数的延迟、吞吐、内存对照 |
| React 共享运行时 | 独立构建插件能否共享 hooks/context 和 SDK？ | 两个独立插件及宿主的集成样例，覆盖共享依赖子路径和版本不兼容 |
| Windows arm64 | 候选 SQLite/Wasm 能否在真实目标上运行？ | 原生初始化、读写、Wasm 调用及取消记录；交叉编译不作为替代证据 |

原型实验输入、故障停点和判断规则见[验收规格](acceptance-spec.zh-CN.md)。原型结果由实施团队记录依赖版本、设备、操作步骤、指标和失败原因；设计负责人负责定义实验问题、判据和失败后的契约修订。原型不等同于 F3 完整平台认证，也不应取代设计作者能预先明确的字段、状态和错误语义。

## 3. F1：完成第一个可运行应用

第一条业务流程选用无用户的 headless 数据处理服务：提交一份输入，以内置 Go 处理器转换，保存结果，再按 operation_id 查询。应用明确声明访问模式，不生成用户表；此阶段不要求 Web、Redis、任务调度或可靠消息子系统。

建议分成四个可分别评审的批次：

1. **启动与控制存储**：建立 Go module、CLI、SQLite 迁移 ledger、最小控制记录和本地实例锁，提供初始化、启动、停止与诊断入口。
2. **模块与恢复**：实现显式注册、依赖排序、Start/Stop、资源作用域、desired/observed 和恢复启动，覆盖部分启动失败及停止超时。
3. **调用与提交**：实现 InvocationContext、领域 Repository、同源事务、epoch 核对、提交 gate、revision/CAS 与原子命令回执。先固定一个处理扩展点，避免提前泛化所有组合方式。
4. **端到端示例**：完成输入到查询结果的闭环；验证重启、重复命令、并发冲突、撤销、未知提交及恢复，建立资源和延迟预算。

四目标的本地管理通道、文件持久发布和停止流程在 F1 做最小验证。接口验证可加入一条 Talus 代表性授权命令或可取消操作，使用独立测试数据，不连接生产系统或引入 Talus 私有包。

F1 的退出条件是：一条真实业务流程能够运行、故障后可恢复，主设计 A01～A05 及单库 A11 的相关行为有真实 SQLite 证据；尚未提供的插件或多源能力不能伪报启用。

## 4. F2：逐项增加扩展能力

| 批次 | 实现内容 | 退出条件 |
| --- | --- | --- |
| F2a 处理扩展 | 精确 processor/v1 Schema/imports、实际 Go 插件工程、受限 host imports、制品校验/安装、grant/binding、快照与变更计划 | 独立制品替换处理器而无需改宿主；授权交集、旧计划拒绝、资源限额、安装崩溃恢复通过；满足 F1 预算后冻结 ABI |
| F2b Web 扩展 | React 模板、版本化 API/贡献清单、共享 import map、独立 UI 制品、变化通知与重新查询 | 插件独立安装；hooks/context、旧页面刷新、缓存/订阅恢复和版本拒绝正确；完成兼容样例后冻结 Web SDK |
| F2c 多源与执行 | PG 主库/业务库、具名数据源、共享池与重绑定、按需 Redis、outbox/inbox 和持久任务 | 两类主库组合通过；目标源 fencing、连接切换和跨源边界明确；缓存与业务事实分开验收；消费效果和 inbox 同事务；任务重试与 unknown 可核对 |

F2c 已交付 PostgreSQL 适配与屏障、命名源切换、可重建 Redis 缓存、可靠事件、持久任务和仅能在维护窗口接管的 Redis 事实。缓存与事实在 Linux 上使用独立的 Redis 8.0.2 实例验收。Windows Server 2022 执行 Web、SQLite 和 PostgreSQL 用例。已有的 [F2a 原生记录](f2a-acceptance.zh-CN.md)覆盖该应用自身的数据库。F2 不提供恢复任意多存储组合的命令。

## 5. F3/F4：形成可维护的发布

F3 运行 headless 与 Web 独立样例，以及 SQLite+PG+Redis、PG+Redis 组合。按主设计 A01～A12 故障注入，覆盖锁失效、进程中断、未知提交、旧实例回写、制品缺失、迁移失败与联合恢复；在四平台原生环境运行同一依赖锁，并验证稳定运行增长、清理和背压。

当前 amd64 范围在对应 F1、F2 检查后运行 [F3 套件](f3-acceptance.zh-CN.md)。使用新旧真实版本、中断迁移、隔离删除指定所有者数据及外部结果对账验证[离线工具](f3-recovery.zh-CN.md)。原生执行 Linux SIGTERM 和 Windows SCM 用例。分别测量无界面、Wasm 与 Web 负载。保留原预算和失败轮次。Linux 另跑加长负载和等长空闲阶段。

在原生门槛之外单独进行[延迟与恢复对照](f3-stability.zh-CN.md)。覆盖离线发布标记前后的中断、SQL 会话丢失、虚拟机文件系统耗尽和设备拒绝写入。恢复响应丢失时，在激活副本前核验。保留失败观测、上一版本和独立备份摘要。

[`fea5bee` 的 amd64 实测](f3-preview.zh-CN.md)覆盖笔记应用升级至修订 4 的 E01～E08、Host 工作任务失败、读写混合、恢复及两项 Windows 原生作业。对照版本为 [`68dabfc`](f3-attached.zh-CN.md)。[Windows 处理器测量](f3-preview.zh-CN.md#systems)使用独立固定 NTFS 卷。更早的[独立应用与索引对照](f3-application.zh-CN.md)、[`6d5ddb2`](f3-stability.zh-CN.md#integrated)、[持续 Web 写入](f3-web-writes.zh-CN.md)和 [`86c8014`](f3-stability.zh-CN.md#results) 保留各自适用范围。ARM64 继续暂缓。物理断电和真实设备行为仍在虚拟磁盘证据范围之外。

[E01～E08 检查](acceptance-spec.zh-CN.md#external)向 A01～A12 补充独立应用证据。使用 [Go 装配预览](go-preview.zh-CN.md)与[独立调用方](../examples/notebook/go.mod)。匹配的用例复用原生 A 报告，[早期导入结论](f3-stability.zh-CN.md#external-evidence)仅对应原有版本。

F4 已对 `fea5bee` 验证 [Linux 和 Windows amd64 私有包](f4-preview.zh-CN.md)、[Go SDK 预览矩阵](f4-compatibility.zh-CN.md)与[离线发行暂存](f4-release.zh-CN.md)。完整发行需要 SDK、模板、二进制、可选镜像、升级工具、依赖锁、许可证说明及支持矩阵。全部四目标门槛满足后才能宣称完成既定首版支持；没有证据的能力保持待验证。Talus 的正式迁移在 F4 之后，另行完成数据、权限、密钥、Agent/终端协议与切换演练。

[Go 源码评审](f4-freeze.zh-CN.md)覆盖运行源码不变的 `9b3845b`。[最低系统矩阵](f4-support.zh-CN.md)和[生产发行要求](f4-production.zh-CN.md)分别列明私有实测配置与公开发行缺口。旧缓存仅供原预览版和保留副本使用。

[F4.1 和 F4.2](f4-apps.zh-CN.md)交付独立的[开发工具和四种模板](f4-tools.zh-CN.md)、[安装维护](f4-install.zh-CN.md)与 amd64 私有候选版 `0.1.0-rc.1`。独立的 [Releasebook 台账试点](releasebook.zh-CN.md)通过公开 SDK 登记真实工作流证据，不具备发行权限。两个 ARM64 目标继续暂缓。

[F4.3](f4-3.zh-CN.md)实测 PostgreSQL 提交争用和各卷同步延迟，复核当前 Go 客户端，按单独标识的私有制品演练七项生产条件。责任人审批、物理恢复及两个暂缓目标仍待落实。

## 6. 代码边界与验证方式

按主设计的 `cmd/fons`、`core`、`control`、`storage`、`plugin`、`sdk`、`examples` 边界逐步建立代码。F1 只创建已有调用者需要的包；SQL 方言放在适配器，业务表留在示例应用，Wasm 与 Web 不反向成为内核依赖。实现细节优先留在内部包，经过独立应用验证的接口再进入公开 SDK。

纯逻辑采用单元测试；锁、事务、迁移、回执和恢复使用真实数据库；宿主退出、双进程争锁和崩溃窗口使用子进程测试；Wasm 使用实际构建制品，UI 使用真实浏览器集成。每个开发批次只运行与改动相关的检查，阶段验收再运行完整组合。

后续发布工作包括暂缓结束后的 ARM64 原生验证、物理断电与介质故障演练、部署级兼容和容量验证，以及维护者决定发行许可。[依赖清单](third-party.zh-CN.md)覆盖已锁定组件。保留原四目标发行门槛与历史 [F2 结果](f2-acceptance.zh-CN.md)。
