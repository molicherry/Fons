# 数据源、持久执行与恢复详细设计

[English](data-execution.md) | 简体中文

| 项目 | 内容 |
| --- | --- |
| 文档标识 | FONS-DD-DATA |
| 文档版本 | 0.3 |
| 更新日期 | 2026-12-24 |
| 状态 | 已实现 F2c 工作区和 F3 离线恢复组合，完整发行范围见 DATA-12 |
| 范围 | F2c 数据源/Redis/可靠事件/任务；F3 联合备份恢复 |
| 上位约束 | [总体设计](../design.zh-CN.md) §4、§8、§9、§11；[架构约束](../architecture-constraints.zh-CN.md) AR02～AR08、AR11、AR12 |

本文规定跨模块可依赖的行为及持久状态。框架的配置、操作与普通业务命令回执以[内核详细设计](core.zh-CN.md)为基础；此处不另造第二套主库控制模型。可选的 `fons_data` 组合采用 pgx v5.12.0、modernc SQLite v1.61.0 与 go-redis v9.23.0。[负载预算](../../tests/f2/budget.json)固定 PostgreSQL 17.12 与 Redis 8.0.2。Host 在接管前要求 PostgreSQL 16 以上（含 16）和 UTF-8。语法的最低版本要求不能替代对其他版本的验收。

物理约束附件为 [SQLite DDL](../contracts/data-execution.sqlite.sql)、[PostgreSQL DDL](../contracts/data-execution.postgres.sql)；按控制源、事件来源、消费效果源、任务源分组，实际部署只建立已启用组。它们是设计声明，不是可直接投入生产的迁移程序。备份结构见 [backup/v1 Schema](../contracts/backup-v1.schema.json)及[合法结构示例](../contracts/examples/backup.valid.json)，示例中的摘要、版本与定位均不构成备份证据。

## DATA-01：模块边界与能力声明

`storage/contracts` 定义具名数据源、受控事务、能力和错误的公共语义；`storage/sqlite`、`storage/postgres`、`storage/redis` 实现各自语义。`control` 管理注册、绑定和管理操作；`core` 管理准入与资源作用域；`modules` 中按需启用的事件、任务模块负责持久执行。领域 Repository、表、迁移和写入规则归应用 owner，不能为了共享连接而成为框架公共表。

| 能力 ID | 必须提供的保证 | 不由该能力推导的保证 |
| --- | --- | --- |
| `sql-tx/v1` | 同一事务连接上的提交/回滚、隔离声明、约束与迁移入口 | 跨连接、跨 namespace 或跨 source_id 自动原子 |
| `conditional-write/v1` | 在目标原子边界内比较版本并更新，比较失败无效果 | 任意范围谓词或跨源授权原子 |
| `receipt/v1` | 幂等身份唯一约束，效果和回执在同一原子操作内提交 | 无限期去重或跨外部系统恰好一次 |
| `fence/v1` | 目标源内换代与写入核对冲突，换代完成后旧令牌不能提交 | 主库实例锁替代目标源屏障、多 Host 高可用 |
| `kv/v1`、`stream/v1` | 具名键值或 Stream 操作；范围、保留与失败语义显式声明 | SQL 事务、可靠事实持久化或任意多键原子 |
| `consistent-backup/v1` | 可验证的一致快照、恢复方式和版本清单 | 跨源共同恢复点或外部系统时间回退 |

能力由驱动在连接候选上检查，由 Host 记录，不接受插件自报。注册时声明 source 的用途为 `control`、`business`、`cache` 中的一种或明确组合；`cache` 不能默认为事实存储。Redis 不提供 `control` 用途。缺少 required 能力使依赖模块 blocked；optional 仅执行已经声明的降级路径。

## DATA-02：注册、绑定及连接身份

下表定义主库控制扩展的逻辑表与字段约束；字段名为本子系统的规范名。所有身份是非空 opaque TEXT，长度与内核相同；revision 使用正向 64 位整数并检查溢出，跨 JSON 传输为十进制字符串。时间在 SQL 中为 Unix 毫秒整数，对外为 UTC RFC 3339。JSON 配置进入数据库前按契约校验，不依赖 SQLite 和 PG 对 JSON 的不同宽松行为。

| 记录 | 必需字段 | 键、约束与索引 |
| --- | --- | --- |
| `data_sources` | `app_id, source_id, expected_storage_identity, driver_id, owner_id, connection_ref, namespace, usage, config_json, budget_json, config_revision, enabled` | PK `(app_id, source_id)`；UNIQUE `(app_id, expected_storage_identity)`；owner/driver/usage 必须有效；config_revision ≥ 1；connection_ref 只能是秘密引用，配置不得含原始凭据 |
| `data_source_bindings` | `app_id, owner_id, binding_id, source_id, required, required_capabilities_json, degradation_id, revision` | PK `(app_id, owner_id, binding_id)`；FK 指向 data_sources；required=true 时不得以 degradation_id 绕过；revision ≥ 1 |
| `data_source_observations` | `app_id, source_id, generation, host_epoch, applied_config_revision, state, capabilities_json, last_error_code` | PK `(app_id, source_id)`；state=`preparing/ready/draining/stopped/blocked/failed/needs-restart`；此行仅用于诊断，重启不根据旧 ready 开放连接 |

degradation_id 与 last_error_code 在无对应事实时可空；required 绑定的 degradation_id 必须为空。配置、预算与能力清单分别校验为对象/数组。SQLite INTEGER 列另用 typeof 约束拒绝浮点值，不能只凭类型亲和性假定 revision/term 已是整数。

`storage_identity` 是初始化目标事实存储时生成并持久保存的至少 128 位不复用身份，表示物理事务域，不由 DSN、namespace 或注册名计算。候选连接必须读到 expected_storage_identity；没有此身份协议的源只能声明适用的缓存或维护模式。别名 DSN 指向同一物理库时，必须共用同一个 source_id；禁止分别建立两个所有权行。需要同源原子性时，参与方使用同一个 source_id 和同一 AtomicExecutor 事务。连接池内部去重不能改变业务原子边界。

一次取用返回 Host 持有的不可变 handle：`source_id, storage_identity, owner_id, namespace, source_generation, config_revision, binding_id, binding_revision, owner_lineage, owner_term, host_epoch, capability_set`。`source_generation` 每次创建实际连接实例时新建，不复用，不比较大小；handle 不能在后台换成其他库继续执行。健康重连只有在目标身份、配置和所有权仍有效时才可维持该实例；需要重新取得所有权或更换数据集时创建新 generation 并重新准入。

最低预算字段为 `max_connections, max_in_flight, max_queued, connect_timeout_ms, operation_timeout_ms, transaction_timeout_ms, drain_timeout_ms, max_batch_items`。每源与 Host 总预算同时成立；请求不得延长调用者剩余 deadline。预算必须是有限正值，数值由代表性负载确定后写入发行配置，不用 0 隐式表示无限。

## DATA-03：受控事务与连接切换

以下是供 Go 实现者拆包的语义签名；Invocation、CommitRequest、TxRepositories、AtomicExecutor 复用内核契约，不能为每个适配器发明不同的上下文或提交器。

```go
type DataSourceRegistry interface {
    Acquire(ctx context.Context, call Invocation, binding BindingKey) (SourceHandle, error)
}
type SourceHandle interface {
    Identity() SourceIdentity
    Capabilities() CapabilitySet
    Release()
}
```

`Acquire` 不进行业务写入。SourceHandle 是固定身份的租用引用，不能直接跳过 Host 写库；Host 根据它构建 CommitRequest，并调用内核 AtomicExecutor。执行器负责共享 gate、当前授权/版本核对、开启目标事务、目标 epoch/fence 核对和依赖验证；回调只能使用 TxRepositories 提供的、属于该事务的 Repository。已开启的事务不再嵌套 Execute 或取得独占管理 gate。跨 Repository 调用必须验证相同事务域身份，不同域返回 `INVALID_ARGUMENT`（reason=`transaction.source-mismatch`）并回滚。不得把原始 DSN、全局 SQL 执行器或事务句柄暴露给 Wasm/浏览器。

执行结果必须区分已确认提交、已确认未提交和结果待核对；结果待核对的公共错误为 `COMMIT_UNKNOWN`、retry=`reconcile`，相关管理状态为 `pending-reconcile`。网络中断不能统一返回“失败，可重试”。事务内禁止任意网络请求、长计算、插件等待、连接切换和管理命令。回调失败全部回滚，包括回执、审计、outbox；结果不明进入 DATA-05 的核对路径。错误族和重试指示遵守架构约束，不另设容易被误解为成功的适配器状态码。

连接重绑定使用管理 operation_id，步骤必须可恢复：

1. 读取当前 binding/config revision，创建候选连接并核对数据集身份、schema、能力、预算和秘密引用。候选未生效前不能接收业务写入；涉及数据搬迁须先完成单独迁移方案。
2. 关闭相关新调用/调度准入，取得独占 gate，等待旧共享提交者结束。事务外计算可以被取消，其结果仍只能带原 generation 提交。
3. 在主库按 expected revision CAS 提交新绑定和操作检查点。若提交不明，保持阻断，核对前不选旧库或新库补写。
4. 在独占期安装新 binding/source generation 视图，确认目标源所有权屏障已完成，才重新开放允许的能力并报告 effective。
5. 排空旧 handle 的引用与资源；停止一个消费模块只释放自己的引用。共享池仅在最后使用者退出且无未决提交时关闭。排空超时标记 blocked/needs-restart，不假称已卸载。

旧 handle、旧计划、旧任务 attempt 不得改标成新 generation。旧源结果不明时，恢复协调器继续访问旧源核对；迁移清单必须保留其恢复定位，不能只保存当前 binding。

## DATA-04：PostgreSQL 与附加源所有权

PG 主库每个物理数据库只允许一个 Application 槽位。实例锁使用 session advisory lock 的两个 int32 键 `(0x464F4E53, 1)`，迁移锁使用 `(0x464F4E53, 2)`，该键对由框架保留，不按 source_id、进程或 DSN 生成；专用实例连接不得由连接池任意回收。所有受管写事务以 `READ COMMITTED` 为首版基础，先对 fons_ownership 行 `SELECT ... FOR SHARE`，核对完整所有权元组并保持该锁至结束；业务更强的隔离要求由领域契约声明。实例锁丢失立即关准入，旧 Host 不能重连后自行恢复所有权。

主库所有权元组为 `(owner_lineage, owner_term, host_epoch)`。owner_lineage 是初始化或受控恢复时生成的 opaque 分支身份；owner_term 在同一 lineage 内为 1～2^63−1 的单调整数；host_epoch 仍为不复用 opaque 身份，只按相等比较。只有持有主库实例锁的接管事务可以 `SELECT ... FOR UPDATE` 后将 term 加 1、生成新 epoch 并提交；初始化为 term=1。溢出停止接管，进入维护流程。普通写者和附加源不能读到较高 term 后自行给自己提权。

主库换代必须等旧事务提交或回滚；新元组确认提交后才能继续迁移及目标源接管。锁超时或结果不明保持未就绪。主库与业务共用一个物理事务域时，只使用 fons_ownership，不再建立第二个 source_ownership。

附加 PG 事务域维护固定 `slot=1` 的 source_ownership：`app_id, storage_identity, owner_lineage, owner_term, host_epoch, changed_at, format_version`，slot 为主键。所有该域 writer 都在目标事务起始锁定核对同一行。接管携带从主库获得的元组，在目标源 `SELECT ... FOR UPDATE` 后按以下规则更新：

| 当前目标记录与请求 | 结果 |
| --- | --- |
| 相同 lineage，请求 term 更大 | 等待旧共享持锁事务结束，再更新完整 tuple；确认提交后该源可就绪 |
| 相同 lineage、相同 term、相同 epoch | 幂等核对；仍须确认记录及屏障结果，不能跳过待决恢复 |
| term 更小，或同 term 不同 epoch | `OWNERSHIP_LOST`，绝不覆盖目标记录；包括在网络中迟到的旧 Host 换代请求 |
| lineage 不同、app/storage 身份不匹配 | `NOT_READY` 或 `INVALID_ARGUMENT`，自动接管拒绝；仅受控维护恢复可重设 lineage |

主库恢复、目标事实源回档或分叉不能自动接受备份中的旧 term。维护流程必须确认所有旧 writer 已退出，生成新的主库 lineage，并在关闭全局写入的窗口将所有目标域切换至该 lineage 的初始元组；完成整个集合之前不得开放写入。无法确认旧 writer 退出时保持 blocked。只恢复一个目标源也须执行这一联合换代，不能让回档目标重新接受旧任期写入。

其他源的自动接管必须实现同样的目标原子比较与更新；普通业务操作在同一目标原子域核对完整 tuple。旧 writer 只能持自己原来的主库元组，不能请求任意提高 term。无法落实持久排序或旧 writer 仍能覆盖新 fence 的适配器不声明 `fence/v1`。主库当前 epoch 的一次查询、handle generation 或本地 gate 均不能替代目标源屏障。

工作区每次接管 Redis 事实都要经过人工维护。停止原写入者，在 `facts.open` 前用 `facts.inspect` 和只读的 `facts.review` 核对效果。检查记录的存储身份、预期原写入者、应用、谱系、所有权任期和代次规则。返回结果前核对回执摘要。不得降低屏障。写入结果未定时拒绝其他写入。使用 `EVAL_RO`，维护者在未接管写入的情况下即可核对回执。

## DATA-05：依赖、谓词、回执与未知结果

Host 为查询登记 `owner_id, contract_id, source_id, source_generation, dependency_kind, resource_key, version, usage`。dependency_kind 为 `record`、`set`、`predicate`；usage 只有 `constraint` 或契约已明确允许陈旧的 `reference`。这是可信查询 owner 的声明，插件不能自行降级。

| 情况 | 提交保护 | 冲突结果 |
| --- | --- | --- |
| 同源记录版本 | 在提交事务内锁定读取，或使用带 expected revision 的条件更新；所有写者遵守同一 revision 规则 | 回滚整个命令；按契约有界重读/重算 |
| 不存在/唯一性 | 数据库唯一约束或领域约束记录在同一事务内原子核对 | 不将“首次读取不存在”当作提交许可 |
| 集合、数量、范围谓词 | 领域 aggregate/set revision 在所有相关写入中递增，且提交锁定核对；或提供已验证的串行化/约束方案 | 只锁已有行而未保护新增行不合格 |
| 跨源 reference | 保留来源、版本和允许陈旧范围，写 owner 明确接受 | 不用于余额、额度、即时授权等提交条件 |
| 跨源 constraint | 默认拒绝；应用提供预留/条件命令/分步事务及补偿和 unknown 协议后单独接入 | 禁止“检查 A 版本后提交 B”冒充原子 |

SQLite 必须在适当写事务内验证，处理 busy/snapshot 冲突；PG 按 owner 与 resource key 的稳定顺序取业务锁。外部事务绕开 owner 更新 revision 时，本协议无法成立，部署约束须明确列出所有 writer。

幂等回执沿用[内核设计](core.zh-CN.md) `fons_command_receipts`，PK 为 `(app_id, command_id, idempotency_scope, operation_id)`；contract_version、目标范围和规范化输入纳入 request_digest，效果与回执同源同事务。不存在另行提交的 pending 回执行。恢复时使用原 source_id 与实际数据集身份定位回执，查询仍执行当前授权。返回成功必须已有确认提交的回执和结果；相同身份不同摘要为 CONFLICT。回执字段、确定业务拒绝处理和保留限制均以 CORE-04 为准。

提交结果不明后阻断相关能力的后续冲突提交，先重新确认目标源所有权，再沿同一幂等键的唯一约束执行核对/重试。普通查询暂未看见回执，不足以证明旧事务已经回滚。新尝试必须与旧事务经目标锁/唯一约束串行，且不携带已失效授权或 provider/binding 版本。不能安全重建原意的命令保持 pending-reconcile。回执保留期与允许重试窗口联动；超过窗口的旧键明确报过期，不自动当成新命令。

## DATA-06：Redis 缓存与事实存储

缓存是可重建派生数据；配置必须写明权威 source_id、对象键、序列版本、允许陈旧时间、TTL、最大容量、失效/重建方式。业务在 PG 提交事实与必要 outbox 后，再更新/失效 Redis；Redis 失败不回滚已经提交的 PG 事实，不将此失败报告为可重新执行整条业务命令。安全相关读取不能用过期缓存放宽授权。

缓存值信封包含 `source_id, source_generation, resource_key, revision, deleted, payload`。generation 只做相等核对，不排序；新 generation 使用新缓存命名空间或显式切换可见命名空间，旧 worker 不得覆盖当前空间。单 generation 内按对象 revision 做条件更新；相同版本不同 payload 摘要报一致性错误。删除写墓碑或切换失效版本，禁止旧回填复活对象。

墓碑保留期必须覆盖事件重投和重建窗口；缺失键时，来自旧事件的 payload 不直接创建新值，而由当前权威源重查。重查结果也携带 generation/revision 并条件写入。缓存 miss 与业务不存在分开表示。超出陈旧窗口时回源或明确不可用，不能默默无限延长 TTL。

Redis 拥有业务事实时，另行声明持久化配置、淘汰规则、容许数据丢失边界、备份及恢复验证。不可丢事实不得因 TTL 或 maxmemory eviction 自动删除；幂等记录也遵守保留窗口。事实、版本、回执及目标 fence 必须在同一 Lua/Function 或其他经验证原子单元核对更新，脚本资源有上限。Redis Cluster 跨 slot 操作不得宣称原子；首版 Cluster、主从故障转移和持久 fence 支持范围未锁定，关闭 DATA-U02 前不承诺这些组合。

工作区中每条新缓存物理连接都须通过缓存角色检查，才能读取、预留或修改任何字段。重连不能沿用旧连接的角色判断。工作区要求管理配置稳定，在建立连接时检查角色。展示探测发生传输故障时，同一代次的后续探测暂缓 1 秒。SQL 授权、当前绑定和条件更新规则继续有效。调用方取消与缓存未命中均不视为服务故障。换代清除暂缓状态。见[缓存操作](../f2-workspace.zh-CN.md)。

## DATA-07：可靠事件的存储与投递

仅启用可靠事件时创建以下表；在 SQLite 中使用 TEXT/INTEGER，PG 对应 TEXT/BIGINT，payload 采用校验后的 JSON 或受界限的 bytes。所有 payload 与摘要的算法版本随 event_contract 固定，不允许同一身份在重投中变内容。

| 表 | 必需字段 | 约束与索引 |
| --- | --- | --- |
| `event_streams` | `app_id, source_namespace, stream_id, last_sequence, retention_floor` | PK `(app_id, source_namespace, stream_id)`；last_sequence 初始 0；retention_floor 初始 1，永不后退；序号与事件同事务分配 |
| `event_subscriptions` | `app_id, source_namespace, stream_id, consumer_id, start_sequence, end_sequence, state, revision, acknowledged_sequence` | PK `(app_id, source_namespace, stream_id, consumer_id)`；引用 event_streams；state=`active/draining/retired`，active 的 end_sequence 为空，其他状态固定最后纳入的序号 |
| `outbox_events` | `app_id, source_namespace, event_id, stream_id, stream_sequence, event_contract, contract_version, owner_id, aggregate_key, aggregate_revision, payload, payload_digest, created_at` | PK `(app_id, source_namespace, event_id)`；UNIQUE `(app_id, source_namespace, stream_id, stream_sequence)`；FK 指向 event_streams；事件内容不可变 |
| `outbox_deliveries` | `app_id, source_namespace, event_id, consumer_id, state, attempt, claim_id, claim_lineage, claim_term, claim_epoch, claimed_at, claim_deadline, next_attempt_at, last_error_code, acknowledged_at` | PK `(app_id, source_namespace, event_id, consumer_id)`；FK 指向 outbox_events；state=`pending/dispatching/acknowledged/failed`；领取与完成都用 state/attempt/claim_id CAS；索引 `(app_id, state, next_attempt_at)` |
| `inbox_receipts` | `app_id, source_namespace, event_id, stream_id, stream_sequence, consumer_id, event_contract, payload_digest, received_at, result_ref` | PK `(app_id, source_namespace, event_id, consumer_id)`；UNIQUE `(app_id, consumer_id, source_namespace, stream_id, stream_sequence)`；写在效果所在数据源，不独立预提交 |
| `consumer_offsets` | `app_id, consumer_id, source_namespace, stream_id, ordered, last_sequence, retention_floor, revision` | PK `(app_id, consumer_id, source_namespace, stream_id)`；last_sequence 初始 0；floor 初始 1；与 inbox/效果同事务推进；同时保存无序消费者的已接受连续水位 |
| `event_retirements` / `event_retirement_acks` | 退役操作保存 app_id、operation_id、source_namespace、stream_id、old_floor、new_floor、required_consumers、state；ACK 保存 app_id、operation_id、consumer_id、confirmed_floor、confirmed_at | 操作 PK(app_id,operation_id)，ACK PK(app_id,operation_id,consumer_id)；state=`pending/confirmed`；确认不可由普通业务 ACK 替代 |

F2c 使用从第一条事件开始的有序订阅。只认领 `acknowledged_sequence` 的下一条，先核验原始摘要与认领凭证再更新投递。ACK 与水位一起提交。达到五次尝试后，管理员可按事件 ID 和预期次数恢复失败投递，每次只允许再认领一次，次数不清零。`event_capacity` 和 `consumer_capacity` 限制流数和保留事件数。效果侧 `consumer_retirements` 记录退役操作与新旧水位。

可选的工作区线程通常每 250 毫秒轮询一次。只要至少一个来源用满配额且整轮事件处理成功，工作线程就会检查取消状态，随即开始新一轮，重新列出全部就绪来源，不能因先前某个来源有积压就跳过其他来源。出错后等一个轮询间隔。任务单独轮询。经过准入的只读快照可跳过无工作的一轮。事件探针使用与首次认领相同的候选条件。任务探针检查到期队列及重试、运行中或取消中的尝试，以及到期的启用调度。发现候选工作时仍未取得租约或权限。所有变更须在新事务中执行原有写入者隔离、选择、授权和 CAS 检查。读取错误返回给工作线程。无工作时，快照之后到达的工作由下一轮检查。

工作区线程每轮每个来源至多投递 64 条。目标提交确认后，`AcknowledgeAndClaim` 可在一个来源事务中确认原认领、推进订阅并认领一条合格后继。只有确认来源事务提交后才调用下一项目标。SQL 出错时两项来源变更一起回滚。提交未知时不返回工作项并暂停该来源。后继内容无效时不认领该项，前一确认提交后报告内容错误。最后一个配额、目标错误和单项调用仍用 `Finish`。每条事件分别执行目标事务。

PostgreSQL 使用一条带数据变更的公用表表达式完成确认和订阅更新。只有原认领匹配才能推进相应水位。水位 CAS 失败时一并回滚确认。执行目标效果前，PostgreSQL 锁住消费进度行，SQLite 沿用 `BEGIN IMMEDIATE` 的写入占位。处理下一条连续序号时，必须成功插入同时满足事件 ID 和流序号唯一约束的回执，才能执行效果。收到保留下限与当前水位之间的重复事件时，含两端在内，回执的 ID、流、序号和摘要必须全部一致。

PostgreSQL 接收端用 `INSERT … SELECT … FOR NO KEY UPDATE` 尝试一次锁住已有进度并插入回执。只有已保留且紧随当前水位的事件才有资格插入。没有插入行时仍要执行完整的加锁检查，处理首次建流、容量、重放、过期、缺口和身份冲突。执行所有者效果时，事务内可见新回执和原水位。效果成功后才通过 CAS 推进水位。任一步失败均一并回滚。目标事务和来源确认仍独立准入和提交。

工作区在同一事务内先写入所有者记录与不可变命令回执，再取得事件序号。仅新插入的成功回执可以发布 `example.record.saved` 事件。须核对内置记录契约和目标一致性。只使用不透明键及已保存的修订号，不包含业务文本。重放不经过回执插入路径。拒绝发布时一并回滚记录、回执、序号和投递。

创建发件箱事件时，业务事务用一条带条件的 `UPDATE … RETURNING` 锁定所属 `event_streams` 行并递增 `last_sequence`。随后检查容量、写入事件，并为该源的活动订阅建立待处理投递。所有变更一起提交。序号耗尽或容量不足时拒绝发布，所有者须回滚事务。新增及停用订阅同样先锁定所属流，再按修订号执行 CAS，使变更与事件发布有序。无消费者时也可以记录事件。重放仍受保留策略限制。

新订阅在管理契约中明确选择从头/保留范围重放，或从经过验证的应用快照水位开始。只接收后续事件时，事务内固定 start_sequence=last_sequence+1，消费者以该声明的起始水位初始化；这表示从该时点订阅，不宣称已处理历史事件。需要历史重放时，要求 start_sequence 不小于源 retention_floor，并为保留范围补建 delivery，使用同一复合唯一键防重。停止订阅固定 end_sequence=当时 last_sequence，进入 draining；已纳入的 delivery 必须确认或按显式取消协议核对后才可 retired，不因删订阅而丢弃未 ACK 的事实。

aggregate_key/aggregate_revision 可以同时 NULL，两者是可选业务版本，不能作为连续投递序号。每个事件必须有独立 stream_id/stream_sequence；使用锁定 event_streams 行并在同一业务事务把 last_sequence 加 1 的方式分配，回滚连同序号回滚，不使用可能产生回滚缺口的 PG sequence/自增号。每个 seq 恰好一个事件。有序订阅必须有权接收该流的完整公开事件信封；不关心的事件仍以原 ID、摘要和内容登记 inbox、推进水位，只是不产生业务效果。需要不同内容或授权范围时由 owner 定义不同 stream，不能在同一有序流中静默过滤中间序号或为同一身份改写 payload。

claim 六字段在未领取时全部 NULL，领取后同时非空；acknowledged_at 仅已确认时非空，last_error_code 无错误时可空，result_ref 无结果时可空；其他字段均非空。attempt 初始 0，每次领取加 1，不回绕；payload 上限在事件契约中必填。

F2c 提交时，事件载荷与任务输入各限 65,536 个 UTF-8 字节，任务资源对象限 4,096 字节。新建调度模板同样按原始字节数检查。PostgreSQL JSONB 重读可能增加空格，两种引擎的嵌套模板序列化都可能把一个 ASCII 字符转成六字节 JSON 转义。仅在读取已准入字段且存储表示超过原限额时，允许在原限额六倍内规范解码。结果必须符合原限额，使用前仍须复核信封与适用的摘要。不得压缩超限的新提交来绕过检查，也不得改变幂等身份。

`source_namespace` 标识来源事件历史，包含稳定来源身份与历史分支标识。正常重启不更换历史分支；从旧备份分叉并开始产生新事件前须新建分支，已有备份事件保留原身份，以防恢复后复用旧 ID。outbox 创建与业务效果必须同源同事务；派发器只能读取已提交记录。

消费者处理时开启目标事务，核对授权/目标 fence，尝试插入 inbox 唯一记录；同身份同摘要且已有已提交记录返回既有确认，不执行效果。同身份不同摘要失败并告警。首次消费把效果或可恢复任务与 inbox 一起提交。并发插入由唯一约束协调；回滚同时移除未提交 inbox；提交不明不得 ACK，按目标源唯一约束核对。异步入队的 ACK 只表示“已持久接收”，任务完成状态另行查询。

派发器在有界事务内通过 CAS 将 pending 变 dispatching，递增 attempt，产生新 claim_id 并写入当前所有权元组、claimed_at 和有限 claim_deadline；确认领取后才发送。发送后的 ACK/错误完成以原 attempt+claim_id CAS，迟到旧 ACK 不覆盖新 claim。deadline 到期可以在当前所有权屏障下重新领取，但不推断旧发送不存在；事件身份保持不变，目标 inbox 负责重投去重。Host 重启必须先完成所有权屏障，再把旧任期 dispatching 核对并恢复为 pending/新 claim；领取后发送前崩溃不能永久卡住事件。

目标事务确认后才发送 ACK；来源把 delivery 标为 acknowledged。目标提交后、来源 ACK 前崩溃会重投，目标通过 inbox 去重；来源先标 ACK 后再发送禁止。多个消费者分别记录 delivery，某个消费者 ACK 不得删除其他消费者未完成事件。取消消费者要形成管理决定，不能删除 subscription 就伪报已投递。

有序消费者按 source_namespace/stream_id 维护 last_sequence。只允许 next=last_sequence+1 首次应用并在同一事务推进；较小序号核对已存 inbox 身份/摘要，缺口暂停该流并请求重放或权威重建，不越过缺口。无序消费者须声明可交换语义，允许先应用较大序号，但连续水位仅推进到已收到的连续前缀。业务 aggregate_revision 可跳跃，不能使消费者等待从未产生的业务版本。协议不保证跨 stream 全局顺序。

保留协议采用持久 floor，不能删除 inbox 后把旧事件当成新事件。来源在全部必需消费者已 ACK 且约定窗口到期后，计算连续可退役前缀，新 floor=k。先发送受认证的退役控制请求 `(source_namespace, stream_id, old_floor, new_floor, operation_id)`；消费者在目标事务确认自身已提交连续水位至少 k−1、无未决效果后，CAS 持久化 floor=k，再清理该前缀 inbox。来源获得所有必需消费者的 floor 确认后，在源事务推进 event_streams.floor 并删除 seq<k 的事件/delivery。控制确认重试使用同一 operation_id，floor 不得后退。

任何 seq<本地 floor 的重投均返回 `CONFLICT`、reason=`event.retention-expired`，绝不执行新效果或伪报当前业务成功。来源仍保留期间收到该错误，只能核对既有退役操作，不能当普通 ACK。源不可用、消费者水位缺失、恢复数据落后或有未确认 consumer 时停止清理，达到存储预算后背压。新消费者必须从完整流或经过应用验证的快照水位初始化；不能任意抬高 floor 跳过业务。即使整条流退役也保留紧凑的 namespace/stream/consumer floor 墓碑，身份永不复用；墓碑达到元数据预算时拒绝创建更多流，不能悄悄丢弃去重边界。

## DATA-08：任务、尝试与外部副作用

任务模块的持久记录保存在执行效果需要原子参与的事务域，或使用明确的跨源步骤协议。任务在一个库、效果在另一个库时，不能用前者的 running/succeeded 状态替代后者回执。

| 表 | 必需字段 | 约束与索引 |
| --- | --- | --- |
| `tasks` | `app_id, task_id, owner_id, task_contract, contract_version, input, input_digest, idempotency_scope, idempotency_key, initiator_ref, execution_identity_ref, resource_scope, processor_release, state, attempt, next_run_at, created_at, completed_at, last_error_code, recovery_policy, target_ref` | PK `(app_id, task_id)`；UNIQUE `(app_id, owner_id, task_contract, idempotency_scope, idempotency_key)`；state 见下表；索引 `(app_id, state, next_run_at)`；身份为受控引用，不保存可复用明文凭据 |
| `task_attempts` | `app_id, task_id, attempt, attempt_id, owner_lineage, owner_term, host_epoch, source_generation, processor_release, started_at, finished_at, outcome, checkpoint, result_ref, deadline` | PK `(app_id, task_id, attempt)`；UNIQUE `(app_id, attempt_id)`；所有完成/检查点写入按当前 attempt_id CAS；迟到旧 attempt 不覆盖新状态 |
| `task_steps`（需要外部步骤时） | `app_id, task_id, step_id, contract_version, target_ref, idempotency_key, request_digest, state, target_receipt_ref, last_checked_at` | PK `(app_id, task_id, step_id)`；step_id 不随重试变化；目标幂等键在每次重试中相同；不得把任务 attempt 当作新的副作用幂等身份 |
| `task_schedules` | `app_id, schedule_id, owner_id, task_contract, task_template, schedule_contract, expression, timezone, tzdb_version, misfire_policy, catch_up_limit, last_evaluated_at, next_run_at, revision, enabled` | PK(app_id,schedule_id)；schedule_contract 固定 cron/v1，规则见下文；模板必须包含任务契约版本与执行策略 |
| `schedule_firings` | `app_id, schedule_id, schedule_revision, scheduled_at_utc, task_id` | PK(app_id,schedule_id,schedule_revision,scheduled_at_utc)；task_id 唯一，引用 schedules/tasks；触发记录、任务和扫描水位同事务 |

F2c 随任务保存恢复策略和适用的外部目标引用，每次认领租期 30 秒。`task_reconciliations` 按应用、任务、尝试编号记录证据、结论和核对时间。`task_capacity` 限制活动任务为 4,096 条、保留任务为 32,768 条。每轮最多扫描全部 64 份计划。只能显式指定本地终态任务 ID，每批最多 64 个，创建和完成都满 24 小时后可退役，保留调度水位。保留期已过但未退役的键重放时返回冲突，显式退役后该键不再保证去重。外部证据与未决工作不能通过此路径退役。

attempt 初始 0，领取后为正整数；attempts/steps 通过 `(app_id, task_id)` 引用 tasks。completed_at、finished_at、result_ref、target_receipt_ref、last_checked_at、last_error_code 在事实尚不存在时为 NULL；checkpoint 初始为空对象，其余定义字段非空。step state 为 `pending/running/succeeded/failed/unknown`，开始和完成遵守与任务相同的幂等/未知结果规则；没有外部步骤的任务不创建 task_steps。

| 状态迁移 | 条件与持久效果 |
| --- | --- |
| 创建 → queued | 入队授权通过；同源业务变化与任务同事务，或上游 inbox+任务同事务；重复幂等键返回同任务/冲突 |
| queued/retry-wait → running | 当前所有权、准入、身份、release 兼容通过；按 state/attempt CAS 领取并同时新增 attempt；只有获胜 worker 可执行 |
| running → succeeded | 效果同源事务与状态原子提交，或已有目标回执证明所有步骤完成；结果已确认 |
| running → retry-wait | 已知未产生效果，或契约有幂等键/可核对效果；保存有限退避、重试次数和截止时间 |
| queued/retry-wait → blocked → queued | 当前身份、依赖或 release 不满足；保存原因，修复后重新授权/兼容核对再恢复，不增加执行 attempt |
| running → failed | 明确不可重试的错误、预算/次数耗尽；保存错误而不假装回滚外部效果 |
| running → unknown | 目标可能已产生效果且无法查询/安全重试；停止自动重试，保留核对信息 |
| queued/retry-wait → cancelled | 授权取消后持久 CAS；尚未开始副作用 |
| running → cancelling → cancelled/unknown | 请求取消可取消的工作；确认无未来效果才能 cancelled，否则 unknown；取消请求不等于撤回外部效果 |

重启读取 running/cancelling 任务时不直接归回 queued。先完成目标所有权屏障，核对原 attempt 的回执/检查点，再按任务声明的 `idempotent_retry`、`query_then_decide` 或 `manual_unknown` 恢复策略处理。重复 worker 即使仍活着，也不能用旧 attempt_id 完成状态写入；外部系统仍需要稳定幂等键，数据库 CAS 无法撤回外部动作。

执行与每次重试重新解析当前执行身份、凭据、授权范围和 grant；原始 initiator 只用于追踪，不能自动变成系统权限。持续部署任务须有应用明确授予的身份和有效期。失权任务停止新执行；已进入受管提交区的写入与撤销按 gate 排序；外部副作用的撤销窗口由目标协议声明。

处理器 release 固定在任务/attempt 中。切换新 release 必须有该 task_contract 版本的输入/检查点兼容声明及恢复验证；不存在兼容声明时 blocked，不静默使用当前最新逻辑重放旧任务。已 running 且结果未知的任务先按恢复策略核对，不以 blocked 掩盖 unknown。

周期任务使用 `cron/v1`：五个数字字段依次为分钟(0–59)、小时(0–23)、月内日(1–31)、月(1–12)、星期(0–6，0=星期日)，仅允许 `*`、数字、闭区间、逗号并集和 `/正整数步长`；不支持名称、秒、宏、L/W/#。月内日与星期至少一个必须为 `*`，两者同时受限时拒绝，避免不同 cron 库的 AND/OR 差异。日历按声明的 IANA 时区解释；tzdb 精确版本锁入发行清单。

调度按 UTC 分钟递增枚举，再转换成本地时间匹配表达式：春季跳跃不存在的本地分钟不触发；秋季重复分钟在两个不同 UTC 时刻分别触发。每次触发身份为 `(schedule_id, schedule_revision, scheduled_at_utc)`，同一身份只入队一次，防止系统时钟回拨重复派发。`task_schedules` 保存 expression/timezone/tzdb_version/misfire_policy/catch_up_limit/last_evaluated_at/next_run_at/revision；`schedule_firings` 的该复合主键与 tasks 入队同事务提交，调度水位与任务也同时提交。

调度水位与 now 都按 UTC 分钟边界取整。正常扫描只推进下一个相邻分钟时，对该分钟匹配的计划入队一次，三种 misfire_policy 不改变正常触发。相隔超过一分钟的前跳/停机恢复才把 `(last_evaluated_at, now]` 整个区间视为错过：`skip` 全部跳过并推进水位；`coalesce` 仅产生该区间最近一次到期的触发；`bounded-catch-up` 按时间顺序产生最多 catch_up_limit 个，剩余保持待补，不能静默跳过。若补发最后只剩一个相邻分钟，仍正常入队，不丢弃尾项。

长时间跨度通过有限扫描批次处理；必须保留可恢复扫描检查点或在未提交前重新扫描，不能先推进对外已处理水位再丢失任务。coalesce 在确定完整区间的最近到期点后才提交该次任务。回拨时 now≤watermark 不派发并报告时钟偏差；进程内等待使用单调时钟。修改计划产生新 revision，已入队任务不改写，新计划从管理生效的 UTC 分钟之后计算。

## DATA-09：迁移与数据删除

迁移 ledger 复用内核 `schema_migrations`，PK 为 `(app_id, source_id, owner, migration_id)`，通用字段为 checksum、state（running/applied/failed）、host_epoch、开始/结束时间和 error_code。迁移声明和管理操作检查点另关联 `driver, namespace, schema_before, schema_after, release_digest, operation_id, transactional`，不借添加另一张 ledger 产生两套完成状态。不能因更换 driver 或 checksum 将已应用脚本伪装成另一条迁移；主库切换须保留迁移身份并显式校验。

迁移前完成该源所有权与独立迁移锁，校验完整已应用 checksum；不匹配立即 blocked。PG/SQLite 的事务性迁移把 DDL 与 applied ledger 放在同一事务；DDL 不支持所需原子性时使用单独声明的非事务协议，先登记 running ledger 和步骤检查点，每一步有可重复判定的前后状态，重启核对后继续或进入 failed，不能仅凭“表存在”判断整步完成。

应用/插件 migration 只能修改自己拥有的 namespace、表或键；Wasm 不得到 SQL/DDL。第三方受信迁移路径仍须明确权限，缺能力拒绝安装或激活，不临时使用超级用户绕过。锁、checksum、方言和事务能力均进入 A11。

破坏性变更采用扩展→回填→读写切换→观察→收缩，并注明回退界限。停用只关准入并保留数据；purge 是独立管理操作，明确 owner/数据范围、依赖检查、保留期、备份和授权，不连带删除其他 owner 的共享池或表。实现必须允许维护者选择拒绝仍被恢复记录、未完成任务或保留中的制品引用的数据清理。

## DATA-10：联合备份清单与恢复顺序

首版跨源一致恢复点使用维护窗口，覆盖全部 writer，包括离线 CLI、受信模块及外部集成。无法排空的外部 writer 必须提供可核对的一致快照/水位协议，否则该备份只能称为各源独立备份。缓存可重建，业务事实不得按缓存处理。

备份 manifest 使用 UTF-8 JSON，固定 `schema_version="backup/v1"`，并包含下列字段。清单不保存密码、明文密钥或短期访问 token；恢复材料通过受控引用和 key-id 定位。

| 字段 | 类型与要求 |
| --- | --- |
| `backup_id, app_id, created_at` | 非空字符串；created_at 为 UTC RFC3339；backup_id 不复用 |
| `framework_release, application_release` | 带内容摘要的精确发行身份 |
| `state, ownership` | state 固定 complete；ownership 为备份时的 owner_lineage/owner_term/host_epoch，仅供核对，恢复不得复用；incomplete 中间集合不满足本 Schema |
| `maintenance` | `{operation_id, write_quiesced_at, writers, pending_operations}`；每个 writer 有退出/暂停证据；无法判定项明确列出，不伪报已排空 |
| `sources[]` | `{source_id, storage_identity, driver, driver_version, service_version, namespace, usage, schema_versions, snapshot_ref, digest, restore_method, watermark, ownership}`；事实源必须有快照、所有权元组和验证方法；缓存明确 rebuild，snapshot/digest/ownership 为 null；恰好一个 control/control-business 主库 |
| `artifacts[]` | `{plugin_id, release_digest, artifact_ref, required_by}`；包括当前选择及未决任务/恢复必要旧制品 |
| `keys[]` | `{key_id, algorithm_version, recovery_ref}`；恢复材料在独立受控存储，不能只存在被加密数据库内 |
| `file_objects[]` | `{owner_id, object_ref, digest, size}`；数据库引用的必要外部文件必须对应 |
| `retention` | command_retry_window_ms、event_replay_window_ms、task_recovery_window_ms、artifact_compatibility_window_ms 与 event_floors；整数用十进制字符串；窗口、事件 floor 和回执窗口表随源快照恢复，不宣称已清理的键仍有效 |

ownership.lineage 与 storage_identity 使用内核规定的 32 位小写十六进制；term 的数字上界仍须语义校验。migration checksum 为 ledger 的 64 位裸 SHA-256，制品/快照 digest 使用 `sha256:` 前缀；禁止静默混用。source/制品/密钥标识的唯一性、来源元组对应、整数范围、秘密可解密性与实际摘要均需在结构校验之后核对。pending_operations 只能记录已确认不再持有可提交数据库事务、但仍待应用核对的外部步骤；仍可能提交的数据库 unknown 未排空时不能发布一致恢复点。

生成顺序：停止新写入和派发→排空并核对未知提交→固定注册、binding、release/schema/key-id 清单→各源一致备份与制品/文件复制→校验摘要和可读性→发布完整 manifest→解除维护状态。中途失败的集合保持 incomplete，不作为一致恢复点。SQLite 使用驱动一致备份或完全停机的数据库及相关文件复制，禁止只复制仍在 WAL 写入的 `.db` 主文件。

恢复顺序固定如下：

1. 在隔离目标中只读校验清单完整性、快照/制品摘要、schema/driver 兼容与 key-id 可解密性；源缺失或不匹配停止。
2. 保持所有准入/调度关闭，确认旧 writer 已退出或可被目标 fence 拒绝，恢复事实源及必要文件。缓存不当作恢复事实来源。
3. 取得主库所有权，产生不复用的新 host_epoch 并完成其换代屏障；逐个事实附加源完成换代或维护接管，禁止重用备份内 epoch。
4. 核对未决命令、outbox/inbox、running tasks 与外部副作用。恢复前已经发生的邮件/Webhook 等外部事实不能按数据库回档撤销；保留相同外部幂等键，缺结果查询能力的操作维持 unknown。
5. 以兼容 release 执行必要迁移/回填，校验控制选择、源/schema、制品与密钥匹配；重建缓存和派生数据并记录来源版本。
6. 以最小能力启动并执行恢复核对，逐项开放通过校验的服务；有缺口的 required 能力保持 blocked。完成后生成恢复报告，标明新 epoch、源身份、校验和未决项。

备份恢复测试必须比较数据数量、业务不变量、回执与效果一致性、事件重复/缺口、任务结果及秘密恢复可用性。仅能启动进程不构成恢复成功。

### 工作区维护组合

[离线工具](../f3-recovery.zh-CN.md)要求维护窗口和隔离目标。它保留 SQL 写入权，备份含 WAL 的 SQLite，按编译时布局导出 PostgreSQL 行，并在 SQL 快照前后核对两份 Redis 事实映像。记录指定前台或服务程序的 SHA-256 摘要，固定所有保留的 Web 制品。用独立密钥、AES-256-GCM 和各自的随机数封装每个来源及清单详情。最终清单的固定摘要和密钥版本另行保管。单靠锁无法排除未受管的写入者。

恢复后的主库增加 `fons.workspace/0002`、固定的恢复谱系和历史回执路由，原部署保留旧格式。程序不兼容或分支不匹配须在接管前拒绝。轮换命令窗口，重新授予任务权限。以原任务步骤身份核对独立目标的正向回执。依次提交附加 SQL 库、主库和事实，回读后最后发布配置。隔离部分完成的目标。接受新写入后若要切回原部署，须单独对账。

历史事件只在同一物理库上按已确认的命名空间、下界和保留条件回收。`record.cleanup` 使用 Host 时钟。`purge-copy` 必须使用全新隔离副本，仅允许合格的单个所有者，不得有剩余回执或依赖引用，且须显式核对存储和行数。原部署与迁移账本保留。

提交期间传输超时使结果未知。恢复调用方停止等待后，已发出的请求仍可能送达。适配器禁止在另一会话续写。核对前序参与者和当前目标，保留备份并阻止不完整发布被启用。再次恢复必须使用全新目标。缺失确认不能作为向既有目标重发的依据。

## DATA-11：开发与验收交接

以下要求细化[验收规格](../acceptance-spec.zh-CN.md)的 A09～A11。对照 [F2 结果](../f2-acceptance.zh-CN.md)和 [F3 检查](../f3-acceptance.zh-CN.md)。[F2a 恢复](../f2a-recovery.zh-CN.md)单独覆盖 SQLite 与 Wasm 清单。

| 验收点 | 触发与观测要求 | 必须保持的最终结果 |
| --- | --- | --- |
| A09 旧 handle/共享池 | 两个 owner 共享 source；一个停用，另一个写入；再在事务外计算中切换绑定 | 剩余 owner 连接可用；旧计划失败且未在新库补写；新旧库回执可分别核对 |
| A09 附加源换代 | 旧事务持目标 fence 读锁，主库已接管，目标源换代尚未完成 | 新 Host 不开放该源写入；旧事务先结束，目标换代确认后旧令牌再写失败 |
| A09 跨源约束 | 源 A 读取额度后并发减少，源 B 尝试基于旧额度写入 | 默认强一致路径拒绝跨源 constraint；采用应用协议时提供预留/补偿独立证明 |
| A09 缓存乱序 | PG 先提交版本 2/3，Redis 故障后按 3→2 重放；包含删除和缓存 miss 回填 | 版本 2 不覆盖 3、不复活墓碑；业务回执仍为成功；缓存失败不执行第二次业务效果 |
| A10 消费原子性 | 在 inbox 插入后、效果前崩溃；在目标提交后、ACK 前崩溃；并发重复投递 | 前者二者均未提交；后者重投不重复效果；同身份异摘要失败 |
| A10 有序与保留 | 先收到 stream_sequence=3，当前 last_sequence=1；随后补 2；再重放已低于 floor 的 1 | 不越过缺口；处理后 last_sequence=3；业务 revision 跳跃不制造虚假缺口；过期重放拒绝新效果 |
| A10 任务与身份 | running 后崩溃、旧 attempt 迟到、执行前撤权、release 不兼容 | 按声明策略核对；旧 attempt 不覆盖；失权不新执行；不兼容不自动重放 |
| A10 外部 unknown | 目标可能完成动作但丢失响应，且无幂等或状态查询能力 | task/step=unknown，自动重试计数不继续增长；不报告成功或已回滚 |
| A11 恢复 | 缺一源/制品/key-id，checksum 改动，SQLite WAL 活跃备份，完整多源恢复 | 不完整组合不就绪；完整恢复使用新 epoch；事实/回执和任务状态核对一致，缓存可重建 |

每项测试必须记录精确驱动/服务版本、OS/架构、连接配置与隔离级别、故障屏障位置、最终数据库记录和 operation/event/task 身份。并发测试用显式测试屏障控制时序，不依赖 sleep 碰运气；生产构建不暴露故障注入接口。

## DATA-12. 设计决定与剩余发布条件

未决值不是实现者可自行填入的跨模块兼容契约。相关设计负责人收到实验或需求依据后更新本文件和验收规格；其余确定部分可先审阅和实现，不把局部阻塞扩展成全项目停工。

| ID | 当前决定 | 证据 | 剩余范围 |
| --- | --- | --- | --- |
| DATA-U01 | pgx v5.12.0 与 PostgreSQL 17.12，modernc v1.61.0 与 SQLite 3.54.1 | 两个 amd64 平台实测原生锁、等待接管、进程退出、延迟低任期、丢确认和恢复 | 其他数据库与系统版本 |
| DATA-U02 | Linux 单机 Redis 8.0.2。AOF always，禁止淘汰或 TTL，管理配置固定，人工接管 | 丢回复、强制终止、完整 AOF 恢复已确认写入零丢失、内存压力、过期和回执核对 | 断电、集群、副本、自动故障转移及独立备份 |
| DATA-U03 | [F2 限额](../../tests/f2/budget.json)与 [F3 资源](../../tests/f3/budget.json) | 24 小时窗口、已确认下界和显式清理。Redis 事实回执到达容量后停止写入。 | 部署级容量与长期增长 |
| DATA-U04 | 内置 cron/v1，使用 Go 1.26.0 内嵌 IANA 2025c | A10-07 覆盖纽约夏令时、错过分钟、补赶、回拨及计划修订 | 额外语法或时区库版本 |
| DATA-U05 | 分组的版本迁移与两份 DDL 附件一致 | 两个数据库均执行附件，拒绝五类非法任务变更。在 4,096 条任务只有一条到期时均使用 `tasks_due`。工作区从真实分组账本重启。 | 通用磁盘格式冻结、其他负载分布及历史库升级 |
| DATA-U06 | [离线工具](../f3-recovery.zh-CN.md)使用加密 SQL 和事实快照、版本化密钥引用以及已核验的 Web 制品 | 隔离恢复、所有权轮换、旧版本与回退。每个来源明文上限 128 MiB，每条命令限时 120 秒。 | 部署密钥保管、恢复时间目标与发布矩阵 |

[工作区](../f2-workspace.zh-CN.md)与处理器部署保持分离。带有附加库的工作区不能用 F2a 单库恢复命令。每种部署均须核对[剩余发行门槛](README.zh-CN.md)。
