# Fons 内核与单库闭环详细设计

[English](core.md) | 简体中文

| 项目 | 内容 |
| --- | --- |
| 文档标识 | FONS-DD-CORE |
| 版本 / 日期 | 0.2 / 2026-12-23 |
| 状态 | [F1](../f1-acceptance.zh-CN.md) 和 [F2](../f2-acceptance.zh-CN.md) 已验证相应内核范围。通用 Go SDK 待交付。 |
| 对应范围 | F1；F2 各子系统共用的内核契约 |
| 上位约束 | [主设计](../design.zh-CN.md) §3、§4、§8、§9；[架构约束](../architecture-constraints.zh-CN.md) AR01～AR12 |

本文细化实现者必须共同遵守的边界、持久状态和失败语义。文中的接口为设计声明，尚不是可导入的 SDK；SQL 字段表是首版物理模型约束，尚不是已经执行的迁移脚本。验收用例及证据格式见[验收规格](../acceptance-spec.zh-CN.md)，设计交接状态见[详细设计索引](README.zh-CN.md)。

工作区通过 `internal/core.Admission` 与 `Domain` 复用内核提交协议。解析目标代次并持有租约到操作结束，准入时和再次访问目标前检查主库所有权。源内事务还需验证自己的屏障。角色变更或换源时先排空准入。回执通过不可变窗口路由定位原存储。

内置 PostgreSQL 记录替换命令在首次读取时，可用一条语句确认回执缺失、重试窗口和数据源身份。该结果仅限当前回调和完整回执键。可能重放或窗口缺失时走普通快照。写入时仍逐项复核授权、所有权、窗口、回执和记录修订号。

同一 PostgreSQL 存储库的[回执初读](../../internal/storage/postgres/operation_read.go)最多同时执行七次，等待计入原有三秒读取期限。七次初读全部受阻时，八个连接中仍有一个可供其他工作使用。任何普通事务都可能用到它。该连接不专属于某个线程，如果其他事务也要读取被锁的表，仍可能等待。

连接归还[应用连接池](../../internal/storage/postgres/store.go)时，驱动在将其交给等待者之前检查本地会话状态。丢弃已关闭、忙碌或仍在事务中的连接。该检查不查询服务端、不重放回调、不替换所有权会话。离线恢复仍使用独立连接。

进入 COMMIT 之前，如果语句被取消、连接或事务已关闭，[PostgreSQL 适配器](../../internal/storage/postgres/transaction.go)会核对本地截止时间。服务端取消语句（`57014`）本身不足以判定超时。在截止时间已过且尚未提交时，即使 Go 定时器回调尚未执行，这些错误也会返回 `DEADLINE_EXCEEDED`。调用者主动取消、复合错误和约束冲突保留原有处理方式。丢失所有权、COMMIT 结果不确定时仍须对账。

该命令启用有序事件后，最多两个事务同时发布，每个事务各占一个源槽位和一个 Host 槽位。槽位空闲就立即执行。发布队列已有 32 个等待者或该库近期反复出现慢提交时，调用者可从同一物理域已排队的不同目标中取最多四项一起处理，含自身。如果最新一次有效的已确认记录 COMMIT 耗时达到 100 毫秒，即使队列未满，上限也会升至六项。下次有效样本低于 100 毫秒时恢复常规规则。同一热门目标保持顺序，不占用另一发布槽位。共享源队列仍最多容纳 32 个等待者，含已选中的跟随请求。不设凑批定时器。剩余时间不超过三秒事务预算的一半时单独执行。组内取最早截止时间，逐项复核租约和策略。

发布者获得名额时，检查本库最近八次含记录回执的 PostgreSQL 已确认提交。其中至少两次 COMMIT 耗时达到一毫秒，就视为出现压力。计时覆盖驱动调用，含网络和调度时间，排除计划、SQL 语句执行和排队等待。Windows 使用 `QueryPerformanceCounter`，其他平台使用 `time.Since`。无效观测不计入。每次物理提交只记一位历史，与组内操作数无关。用同一次原子操作更新独立的 100 毫秒标记。回滚、未确认提交和不含回执的事务都不计入。新开的库没有历史记录。这项提示只影响哪些等待中的操作可以共享事务。

每项独占保存点和事务作用域。被拒绝或在处理期间取消的操作回滚到保存点。一旦该项完成处理并交付提交，取消无法撤回更改。操作锁和准入保持到物理事务结束。外层提交失败时不确认任何成员。丢失确认则停止冲突准入，按原操作 ID 对账。外部操作、任意命令及 SQLite 写入不能使用此路径。

## 1. 范围与包职责（CORE-01）

F1 运行一个 Application、一个 Host、一个本地 SQLite 主库，一条内置 Go 处理链和本机管理通道。核心不生成用户、角色、租户、HTTP、任务、事件或动态插件表；相应能力按显式模块选择添加。最小业务样例也使用这个 SQLite 数据源，与控制记录处于同一事务域，但表和写入权限仍由不同 owner 管理。

| 目标目录 | 责任及允许的依赖 | 不得承担的责任 |
| --- | --- | --- |
| `cmd/fons` | 解析 CLI/启动配置、组合驱动与模块、设置进程停止钩子 | 业务规则、直接修改控制表 |
| `core` | Host、依赖图、运行作用域、调用准入、提交 gate、运行图核对；依赖契约接口 | 导入 SQLite/PG/Redis 方言、Wasm 或 React 实现 |
| `control` | 控制仓储接口、管理操作步骤、CAS 与恢复协调；通过存储契约访问事务 | 向业务 owner 隐式授予写表权限 |
| `storage/contracts` | 事务域身份、受限事务句柄、epoch/迁移/回执能力 | 要求 Redis 模拟 SQL 事务 |
| `storage/sqlite` | 物理连接、SQLite 锁/事务/DDL、控制仓储与回执实现 | 自行决定业务授权、跨模块选择或插件 grant |
| `sdk/go` | 经验证后发布的模块、命令、查询、资源作用域和调用类型 | 暴露原始控制表、运行协调器、数据库凭据 |
| `sdk/host` | [预览装配接口](../go-preview.zh-CN.md)，每个 Host 使用独立的本地 SQLite 槽位。各实例独立持有模块图、准入、授权回调并校验版本。 | 在 Host 之间共享可变注册信息，或默认链接 Web 适配器 |
| `examples/headless` | `example.transform` owner 的命令、处理器、业务表与迁移 | 被内核导入，成为所有应用的强制数据模型 |

接口由使用者一侧定义，适配器实现接口；组合根注入实现。初期类型可留在 `core`/`control` 内部包，只有经过独立应用验证、列入兼容清单的类型才进入公开 SDK。示例目录是目标布局，不能以创建目录或导出符号作为功能完成。

## 2. 身份与数据表示（CORE-02）

所有跨层值必须保持以下含义，不能用一个 `version` 字段混用：

| 类型 | 取值与比较 | 生命周期 |
| --- | --- | --- |
| Application/module/command/extension/source ID | 非空 UTF-8 字符串；注册时按精确字节匹配，不做大小写折叠 | 持久稳定；改名须迁移 |
| `host_epoch`、`generation` | Host/提供者创建的不透明唯一标识；只按相等比较 | 新任期/新实例生成，恢复备份也不复用 |
| `storage_identity` | 初始化时生成的 128 位随机身份，32 位小写十六进制 | 标识实际存储，普通重连/重启不变；禁止两个 source_id 为同一物理库各自建立屏障 |
| `owner_lineage` / `owner_term` | 恢复谱系身份 / 谱系内正向任期；lineage 为 32 位小写十六进制，term 为正 64 位整数 | 普通接管同 lineage、term+1；恢复回档须维护窗口更换 lineage，不能让旧任期覆盖新任期 |
| `revision` | 1～`2^63-1`；每个对象独立，CAS 成功递增 1 | 溢出拒绝更新并要求显式迁移，不绕回 |
| `release` | 不可变内容摘要；F1 内置模块使用发行构建清单标识 | 不随运行实例改变 |
| `operation_id` | 调用方生成或管理入口分配的稳定不透明 ID | 相同重试必须保持相同 ID；不是授权凭据 |
| 时间 | SQLite 中 UTC Unix 毫秒 `INTEGER`；对外 RFC 3339 UTC | 用于诊断、保留策略，不能代替 revision/epoch 排序 |

持久字段中的 ID 最长 255 UTF-8 字节，operation/request/invocation/epoch/generation 标识最长 128 字节；空字符串、NUL、无效 UTF-8 拒绝。这些是输入协议上限，性能预算另行测量。任期/实例标识由宿主产生至少 128 位安全随机值，遇到已使用身份时重新生成；不能由插件或业务请求指定。标识不会用于路径拼接或 SQL 标识符插值。

JSON 传输中的 revision、64 位计数及毫秒值使用十进制字符串，无前导加号和多余前导零；布尔为 JSON boolean。内部 Go/SQL 保持相应整数类型。请求摘要由 Host 在类型检查和默认值规范化后计算，包含 Application、命令 ID/契约版本、目标范围、执行身份的幂等作用域及规范化输入；排除 request_id、追踪时间、重试次数。对象字段顺序不影响摘要，重复 JSON 字段、未知必填版本、非有限数和同值多种表示先拒绝；摘要算法固定为 RFC 8785 JSON Canonicalization Scheme（JCS）的 UTF-8 输出后做 SHA-256，输出 64 位小写十六进制。命令输入 JSON number 仅允许绝对值不大于 9007199254740991 的整数；更大整数和精确小数必须由 schema 定义字符串表示。JCS 按 UTF-16 code unit 排序对象键，不做 Unicode NFC/NFD 自动转换；拒绝未配对 surrogate。摘要对象只含 `app_id`、`command_id`、`contract_version`、`idempotency_scope`、`target_scope`、`input` 六项；前五项由已验证上下文确定，input 按命令 schema 确定默认值后规范化。固定向量见 [core-examples.json](../contracts/core-examples.json)，不得用任意 map 序列化结果替代。

## 3. 模块、作用域和调用接口（CORE-03）

以下签名规定职责与调用方向，辅助类型按本节表格定义；不是声称已有可编译包。

```go
type Module interface {
    Register(Registrar) error
    Start(context.Context, Runtime) error
    Stop(context.Context) error
}

type Registrar interface {
    Service(ServiceDeclaration, ServiceFactory) error
    Command(CommandDeclaration, CommandHandler) error
    Query(QueryDeclaration, QueryHandler) error
    Extension(ExtensionDeclaration) error
}

type Scope interface {
    Go(name string, run func(context.Context) error) error
    OnClose(name string, close func(context.Context) error) error
}

type Runtime interface {
    Scope() Scope
    Resolve(serviceID, contractVersion string) (ServiceHandle, error)
    Invoke(context.Context, Invocation, CommandRequest) (CommandResult, error)
    Query(context.Context, Invocation, QueryRequest) (QueryResult, error)
}

type ServiceFactory func(context.Context, Runtime) (any, error)

type ServiceHandle interface {
    With(context.Context, Invocation, func(any) error) error
}

type CommandHandler interface {
    Plan(context.Context, Invocation, ReadServices, CommandRequest) (ChangePlan, error)
    Commit(context.Context, Invocation, TxRepositories, ChangePlan) (CommandResult, error)
}

type QueryHandler interface {
    Query(context.Context, Invocation, QueryRequest) (QueryResult, error)
}
```

| 声明/类型 | 必需内容及语义 |
| --- | --- |
| `ServiceDeclaration` | ID、契约版本、owner、Host/module 作用域、必需/可选依赖、可选依赖缺失时的降级规则 |
| `CommandDeclaration` | ID、契约版本、输入/结果 schema、owner、访问模式、资源 resolver、事务源绑定、幂等范围、重试窗口、输入/输出/时限预算 |
| `QueryDeclaration` | ID、版本、schema、owner、访问模式、资源 resolver、事务域、revision/集合 revision 含义、一致性用途、分页/字节/时限预算 |
| `ExtensionDeclaration` | ID、版本、输入/输出、单实现或组合规则、失败规则、提供者选择、预算；F1 只使用一个单实现处理点 |
| `Invocation` | Host 持有的只读上下文引用；包含身份、scope、deadline、版本与调用链；不提供从任意 JSON 构造的 SDK 构造器 |
| `ServiceHandle` | 固定 service ID/owner/generation；仅通过 With 在当前准入检查后借用实例，回调结束归还；失效返回 `STALE_PLAN` 或 `NOT_READY`，不透明指向新提供者 |
| `CommandRequest` | command/contract、operation_id、输入、已验证的目标参数；不能指定执行身份、grant 或 host_epoch |
| `CommandResult` | operation_id、结果/结果引用、结果契约版本；只有原子提交已确认才返回成功 |
| `QueryResult` | 结果、所属源/owner、版本依赖、一致性用途；Host 记录依赖，插件不能删去约束性依赖 |
| `ReadServices` | 仅提供已注册、已授权的具名查询；所有读取由 Host 关联到本次计划的依赖集合 |
| `ChangePlan` | owner 定义的变更内容加 Host 保存的版本/依赖关联；提交前由 owner 重新校验，不能携带可自行替换的授权上下文 |

Service 注册同时提供受信 factory；同一 service ID/契约只接受一个提供者。Host 在该 owner 的 Start 阶段调用 factory，实例由 owner Scope 清理。With 在调用前检查 generation、调用身份及就绪状态；Go SDK 可提供 `WithService[T]` 辅助函数对实例做类型断言，类型不匹配返回 UNSUPPORTED_VERSION，不能靠 reflection 自动注入未知类型。实例不得逃出借用回调，不能缓存裸引用绕过下次准入；owner 内部资源仍由 Scope 管理。

Register 只记录声明，不打开业务监听、不写业务数据、不启动 goroutine。注册重复 ID、缺访问声明、缺 schema 或预算、未声明资源解析规则时失败。所有声明先收集、验证，再按依赖拓扑 Start；相同拓扑层按稳定 module ID 排序，便于重现。

Start 返回 nil 表示该模块声明的必需能力已就绪；长期工作必须登记到 Scope。作用域先关闭新登记、取消工作，再按资源登记的逆序关闭；Host 记录清理错误。Start 部分失败也调用已经登记的清理。Stop 和 Scope 清理须允许重复触发而不重复破坏资源，但不要求业务操作可任意重试。

业务授权采用接口化策略：入口根据声明解析 public、部署能力或应用身份；resolver 校验目标资源；目标 owner 对每次命令、查询和返回结果执行策略。嵌套调用保留原始发起者、执行身份及不扩大的 scope，deadline 取上下游的较早值；不能通过模块内调用获取默认系统身份。可信 Go 模块遵守这些契约，不构成恶意 Go 代码的安全沙箱。

Plan 位于写事务外，Commit 只能由 AtomicExecutor 在已授权的目标事务内调用，命令不得自行调用 Commit 来规避准入。Query 在读取前与返回结果前检查当前访问规则；授权撤销后不接受旧上下文的新查询，不能以某次 Plan 已获准为理由无限延长读取权限。查询/处理器的取消必须传播到其下游，不能隐式续期。

## 4. SQLite 持久模型（CORE-04）

除明确列为可空的字段外，下列字段均 `NOT NULL`。本文定义的控制表、回执表及示例表使用 app_id 标识归属，即使首版仅一个 Application；应用 owner 可自行定义其业务表及主键，不强制通用业务模型。同一个数据库只能登记一个 app_id，发现另一个 app_id 时拒绝启动，不能自动重新归属。字符串 JSON 列在写入前做契约校验并在 SQLite 可用时加 `json_valid` 检查；不能依赖 JSON 列绕过显式列的 CAS/唯一约束。

### 4.1 引导与控制表

| 表 | 字段 | 约束与索引 |
| --- | --- | --- |
| `fons_ownership` | `slot INTEGER`、`app_id TEXT`、`format_version INTEGER`、`storage_identity TEXT`、`owner_lineage TEXT`、`owner_term INTEGER`、`host_epoch TEXT`、`changed_at INTEGER` | PK(slot)，CHECK(slot=1)，UNIQUE(app_id)；format_version 首版 1；owner_term>0，storage_identity/lineage 为 32 位小写 hex；仅所有权引导协议修改 |
| `fons_meta` | `slot INTEGER`、`app_id TEXT`、`framework_schema INTEGER`、`created_at INTEGER` | PK(slot)，CHECK(slot=1)，UNIQUE(app_id)；app_id 与 ownership 一致 |
| `module_configs` | `app_id TEXT`、`module_id TEXT`、`contract_version TEXT`、`config_json TEXT`、`revision INTEGER`、`updated_at INTEGER` | PK(app_id,module_id)，revision>0；secret 只存引用 |
| `module_selections` | `app_id TEXT`、`module_id TEXT`、`desired TEXT`、`release TEXT`、`revision INTEGER`、`updated_at INTEGER` | PK(app_id,module_id)，desired∈{enabled,disabled}，revision>0 |
| `module_observations` | `app_id TEXT`、`module_id TEXT`、`host_epoch TEXT`、`generation TEXT`、`state TEXT`、`applied_selection_revision INTEGER`、`applied_config_revision INTEGER`、`error_code TEXT NULL`、`updated_at INTEGER` | PK(app_id,module_id)；state 为 §5 枚举；更新必须匹配当前任期/实例，旧实例不得覆盖新观察 |
| `extension_bindings` | `app_id TEXT`、`extension_id TEXT`、`contract_version TEXT`、`provider_id TEXT`、`revision INTEGER`、`updated_at INTEGER` | PK(app_id,extension_id)，revision>0；F1 单提供者，引用已声明的内置 provider |
| `runtime_operations` | `app_id TEXT`、`operation_id TEXT`、`kind TEXT`、`target_id TEXT`、`request_digest TEXT`、`expected_revision INTEGER`、`state TEXT`、`step TEXT`、`target_json TEXT`、`last_error_code TEXT NULL`、`created_at INTEGER`、`updated_at INTEGER` | PK(app_id,operation_id)；digest 不变；state 为 §5 枚举；索引(app_id,state,created_at) |
| `schema_migrations` | `app_id TEXT`、`source_id TEXT`、`owner TEXT`、`migration_id TEXT`、`checksum TEXT`、`state TEXT`、`host_epoch TEXT`、`started_at INTEGER`、`finished_at INTEGER NULL`、`error_code TEXT NULL` | PK(app_id,source_id,owner,migration_id)；state∈{running,applied,failed}；已 applied 的 checksum 不得覆盖 |

`module_selections` 与 `module_observations` 是主设计“期望选择/实际实例”的 F1 物理拆分。动态插件的 release、grant、activation 表随插件子系统建立；核心不为未启用功能创建空表。F1 模块配置没有独立权限表，应用授权实现自有存储；一旦启用插件，其 grant 不得被 module configuration 替代。

模块配置和选择引用注册清单中的 module_id；数据库外键不能检查编译清单，因此加载与提交同时校验。所有权表的 schema 独立于一般迁移 ledger：持有实例排他锁后才能首次建立，既有版本不认识则退出维护状态，不能先执行一般迁移“修好再加屏障”。

### 4.2 业务原子回执

每个支持持久命令的 SQL 事务源建立 `fons_command_receipts`，owner 为框架回执服务，业务 owner 只通过原子执行器访问：

| 字段组 | 字段及类型 | 约束 |
| --- | --- | --- |
| 幂等身份 | `app_id TEXT`、`command_id TEXT`、`idempotency_scope TEXT`、`operation_id TEXT`、`issued_at INTEGER`、`window_epoch TEXT` | 复合主键为前四项（不含时间/epoch）；scope 由可信 owner/策略计算，不能直接采纳客户端身份字段 |
| 请求 | `contract_version TEXT`、`request_digest TEXT`、`target_scope_json TEXT` | 摘要相同才允许重放；scope 用于当前结果授权，不是历史授权凭证 |
| 结果 | `outcome TEXT`、`result_contract TEXT`、`result_json TEXT`、`error_code TEXT NULL` | outcome∈{succeeded,rejected}；rejected 是已确定的业务拒绝，不含提交未知/存储故障 |
| 提交证据 | `host_epoch TEXT`、`source_generation TEXT`、`committed_at INTEGER`、`retain_until INTEGER` | 回执与业务效果/必要审计在同一事务提交；索引(retain_until) |

没有独立提交的 pending 回执行；事务未提交时唯一键只是事务内竞争。成功或确定业务拒绝结果必须不可变。前置格式/认证失败不登记持久命令；业务拒绝必须在写入前判定，或先回滚该命令的业务修改再在干净事务中重新验证并持久保存拒绝结果，不能把部分业务效果和 rejected 回执一起提交。基础设施失败不伪造 rejected 终态。

每个命令事务源同时建立 `fons_idempotency_windows(app_id TEXT, command_id TEXT, window_epoch TEXT, retry_window_ms INTEGER, retired_before INTEGER)`，PK(app_id,command_id)。window_epoch 是独立于 host_epoch 的 128 位随机身份；普通重启保持不变，恢复备份或破坏性重建后在维护窗口换新。retry_window_ms 为命令固定的正整数契约，retired_before 为只增不减的 UTC 毫秒水位。

持久业务 operation_id 精确格式为 `<32位小写hex window_epoch>.<13位Unix毫秒 issued_at>.<32位小写hex随机nonce>`，共 79 ASCII 字节；管理操作仍使用其独立的稳定 ID。元数据查询返回 `contract_version`、`window_epoch`、`now_ms`、`retry_window_ms`、`retired_before_ms`，后三项以十进制字符串传输；客户端以服务端 now_ms 创建首次 ID，不能在重试时更新时间/nonce。示例命令固定重试窗口 86400000 ms（24 小时），这是协议选择，不是性能测量结果。

执行按如下规则判定：

1. 先校验当前身份和结果权限，若同一幂等主键已有回执，比较摘要后返回原结果；即使 ID 已过期，也只返回已有结果，不再次执行。当前执行身份无法访问的旧回执不返回。
2. 没有回执时，检查 ID epoch 等于该源命令的当前 window_epoch，issued_at 不晚于服务端当前时间，且 `issued_at >= max(retired_before, now_ms - retry_window_ms)`。未知 epoch/过期分别返回 CONFLICT，reason=`operation.epoch-expired`/`operation.expired`；未来时间返回 INVALID_ARGUMENT，reason=`operation.future-time`。
3. 检查和回执唯一键竞争必须在同一目标事务内，锁住窗口记录或使用等价原子条件；操作等待超过窗口时不能绕过该检查。retain_until=issued_at+retry_window_ms，计算溢出拒绝。
4. 清理事务先将 retired_before CAS 推进到 `max(旧水位, now_ms-retry_window_ms)`，再删除当前 epoch 下 issued_at 小于该水位且 retain_until 早于当前时间的回执；更新水位和删除同事务。等于边界的 ID 暂不删除。业务数据不随回执清理删除。
5. 时钟回拨不回退持久水位，已清理的 ID 仍会拒绝；前跳可能提前终止重试窗口，必须报告 clock diagnostics，不以复活旧 ID 补偿。时钟异常时暂停清理，发行环境必须维护受控系统时间。恢复备份先换 window_epoch，使旧时代缺失的回执只能进入人工/应用核对，不能重新执行；旧回执查询仍按当前授权。旧 epoch 回执可按其保留期清理，因为所有旧 epoch 的新执行均被拒绝。

ID 不包含秘密或签名，不能授予权限；篡改 timestamp/nonce 得到的是新操作，须重新通过业务并发和权限约束。任意外部副作用不能仅凭此协议获得恰好一次保证。请求摘要、window epoch、retired watermark 和业务状态必须一起纳入同源备份。窗口长度变更属于兼容变更；不能在删除后扩大窗口并允许原来已过期的 ID 重新执行。

设计 DDL 见 [core-control.sqlite.sql](../contracts/core-control.sqlite.sql)，包含列类型、CHECK、唯一键和索引。它是文档附件，不是正式迁移脚本；部署迁移须保留引导所有权与一般表迁移的先后顺序。

### 4.3 事务与约束

SQLite 适配器在每条连接上启用外键检查，统一 busy/锁等待上限；选择 WAL 与 `synchronous` 的实际配置须写入验证环境清单。F1 强一致写入采用 `BEGIN IMMEDIATE` 取得写意图，随后读取并比较 ownership epoch；不得把事务外检查当作替代。读事务不得跨处理器计算长期保留。仅本地文件系统进入支持范围，数据库文件及旁路锁路径必须规范化，符号链接/路径别名指向同一数据库时不能产生两个锁槽位。

同一源的 Repository、回执和强制审计使用同一事务对象及同一连接。事务对象不能泄漏到返回值或异步 goroutine；回调返回后失效，嵌套事务默认拒绝。目标源不同的 Repository 在执行前返回 `INVALID_ARGUMENT`，reason=`transaction.source-mismatch`，不得静默开启第二个事务。

同一 owner 的 schema 迁移按声明序列执行；SQLite 事务性迁移将 DDL 与 applied ledger 同事务提交。失败回滚后另行写 failed 诊断，写诊断失败不能改变迁移失败事实。checksum 不符、顺序缺口或上次结果无法核对时，该 owner 不就绪。需要非事务操作的迁移必须另外定义步骤与恢复，不自动获得 SQLite 事务迁移的保证。

## 5. 状态机与就绪判定（CORE-05）

Host 状态是内存事实：`starting → recovering → ready → stopping → stopped`；任意运行阶段失去所有权/无法证明提交屏障时进入 `blocked`。`blocked` 仅开放受保护诊断与恢复管理，不因数据库连接重新建立自动返回 ready；重新核对所有权、未决操作与依赖后才能恢复。不可恢复的进程错误退出并给出非零退出码。

| 模块状态转换 | 前置条件及动作 | 持久/可观察结果 |
| --- | --- | --- |
| stopped/blocked → preparing | 当前选择 enabled、依赖可满足、schema 与 release 兼容 | 分配新 generation，记录准备中；不开业务准入 |
| preparing → ready | Start 成功、必需服务可用、当前 selection/config revision 仍匹配 | 安装运行视图后开放该能力 |
| preparing → failed | 注册/Start/依赖校验失败 | 关闭作用域并记录原因；不伪报卸载成功 |
| ready → draining | 已接受停用/切换，关闭相应新准入 | 既有工作按提交协议排空 |
| draining → stopped | Stop 与实际资源清理已完成 | 可释放无其他 owner 使用的资源 |
| draining → needs-restart | 有仍运行的不可取消工作或 Stop 超时 | 该能力准入持续关闭；共享资源不提前关闭 |
| ready → blocked | 必需源/依赖失败或版本无法确认 | 受影响能力停止接收调用，可选能力按声明降级 |

`observed=ready` 是指定 host_epoch/generation 的观察，不是永久事实；重启忽略旧 ready 的执行意义。数据库不可用时无法持久记录最新 blocked/failed，管理状态须同时报告“持久观察时间”与“当前进程观察”，不能用旧行掩盖当前不可用。

管理操作状态为 `staged → running → succeeded`；明确不能继续时 `failed`；控制提交结果不明或旧操作仍可能提交时 `pending-reconcile`。恢复核对后 pending-reconcile 可回到 running、succeeded 或 failed，必须记录核对依据。终态请求重试返回原操作结果；同 ID 不同摘要为 CONFLICT。变更失败不自动回滚已提交 desired、迁移或制品。

## 6. 启动与停止时序（CORE-06）

启动步骤依次为：

1. 解析启动配置、秘密引用与 app_id；拒绝未知必填版本、非法路径和明文秘密日志。
2. 打开主库，取得固定数据库/Application 槽位的跨进程排他锁；失败即拒绝写入启动，第二个 Host 不进行迁移。
3. 仅全新库初始化 ownership v1；既有库先核对该格式。关闭所有业务/任务准入，在事务内保持 owner_lineage、将 owner_term 增加 1 并设置新的 host_epoch，确认提交。全新库创建 storage_identity/lineage，初始 term=1；任期溢出阻断，不能回绕。
4. 对不确定的 epoch 提交读取权威记录核对；尚未确认时不迁移、不开放业务。SQLite 本地锁失效处理与 PG 专用连接协议不得混用。
5. 核对未决管理操作和同源命令结果，执行一般迁移；加载配置、选择、绑定与不可变发行清单。
6. 验证依赖图和契约，按拓扑初始化模块。必要模块失败使依赖能力 blocked；恢复模式只加载控制存储及本机管理。
7. 只有屏障、必要恢复和目标能力均完成，才公布 ready。本机诊断可在业务未就绪时提供，但必须显式显示状态。

停止时先变为不就绪，关闭新管理变更、新业务调用与派发；排空短提交，取消其他工作；反拓扑 Stop 并清理作用域；关闭不再使用的连接与本地通道，最后释放实例锁。超时进入需要重启/未决状态，不以退出计时器替代“旧提交不能再提交”的证据。确需强制结束进程时，由下次启动通过数据库屏障与回执恢复。

备份/恢复的 F1 行为是维护窗口停止相关 writer、排空并使用 SQLite 一致备份接口，或完全停止后复制必要数据库文件。恢复包包含 app_id、schema/checksum、内置 release 与必要密钥引用清单；恢复只读预检失败不得写入。恢复回档必须在维护窗口确认所有源旧 writer 全部退出，再更换 owner_lineage 并从 term=1 开始；所有附加源显式接受新 lineage 后才开放写入。普通主库接管仅允许同 lineage 递增 term，附加源只接受更大 term；等 term 仅在同 host_epoch 时幂等，旧 term/陌生 lineage 拒绝，防止延迟旧接管请求覆盖新实例。恢复还要更换各命令 window_epoch，保留旧回执供授权查询；旧 host_epoch/generation 不复用。详见[多源与执行设计](data-execution.zh-CN.md)。

## 7. 命令执行与提交协议（CORE-07）

处理分为读取、纯计算和短提交三段。适配器公开的执行接口不能让业务绕过 Host 的校验：

```go
type AtomicExecutor interface {
    Execute(context.Context, CommitRequest,
        func(context.Context, TxRepositories) (CommandResult, error),
    ) (CommandResult, error)
}
```

`CommitRequest` 由 Host 创建，包含 Invocation 引用、目标事务域/源 generation、epoch、operation_id、摘要、命令契约、binding/config/grant/policy revision、provider generation 及完整读取依赖。`TxRepositories` 只提供本命令 owner 获准使用的事务型仓储与回执/审计能力；不把原始 SQL 连接交给 Wasm 或浏览器。

正常执行顺序：

1. 入口校验 schema、认证、目标访问与重试窗口，创建上下文；若已有回执，仍先做当前结果访问检查，再比较摘要并返回原结果。
2. 在短读操作取得快照，记录行 revision 及集合/不存在谓词的验证机制；释放读事务后运行处理器。纯计算不能持有提交 gate 或业务锁。
3. 计算结束，取得共享 gate；确认能力开放，重新校验身份、目标范围、grant、提供者 generation、binding 和配置版本。任何版本变化返回 STALE_PLAN，不能给旧计划换版本标签。
4. 开启目标源写事务，锁定/核对 epoch；SQLite 使用 §4.3，PG 使用其行锁屏障。按稳定键顺序获取必要的控制/业务锁。
5. 在同一事务尝试读取/建立回执唯一键，核对摘要；重试命中已提交回执时不重复业务效果。验证所有读取依赖、当前业务授权以及 owner 约束，再执行写入。
6. 同事务写入结果回执和必要审计；确认提交后释放共享 gate，返回成功。事务回滚确认后返回明确失败；不能把“已执行 COMMIT 调用”当作成功证据。

写入并发采用 `UPDATE … WHERE revision = expected_revision` 并检查受影响行数，或具有相同保证的约束/锁。集合/不存在条件由 owner 的集合 revision、唯一约束或事务内谓词重验保护。主键不存在时没有行可锁，禁止使用“锁住查询到的行”作为证明。

冲突只允许在命令声明的重算次数和总 deadline 内重新读取并完整重算；每次重新取得当前上下文/版本和依赖。纯计算可重算不等于外部副作用可重放。F1 处理器不执行外部副作用。

## 8. 控制变更与未知结果（CORE-08）

管理操作由一个 Host 协调器按接收顺序处理；数据库 CAS 仍不可省略。登记 `runtime_operations(staged)` 只是请求已接受。以停用、改选或授权撤销为例：

1. 校验管理身份、目标 expected_revision 和影响集合；非级联停用被必需依赖引用的模块时返回 DEPENDENCY_BLOCKED。
2. 持久登记操作，并准备不暴露写入的候选；准备失败结束操作而不改写原 desired。
3. 关闭受影响新准入，取得独占 gate，等待所有已取得共享准入的短提交结束。不得持有数据库事务等待 gate，也不得从共享锁升级。
4. 在事务内核对 epoch、CAS 更新 desired/config/grant/binding 与该操作步骤；确认提交后，在独占期安装新运行视图。
5. 新视图安装、旧提交终止条件及新授权都确定后，报告 `effective=true`。旧代码/连接的物理排空单独报告；满足该操作全部完成条件后才记 succeeded。

staged 登记与普通观察更新同样遵守共享 gate → 事务 → epoch 的顺序，完成并释放后才尝试后续独占 gate，不能在持有数据库锁或共享 gate 时升级。启动时的所有权换代发生在全部业务准入关闭的引导路径；一般迁移和控制写入仍受当前任期屏障约束。

CAS 失败返回 CONFLICT，释放候选。控制提交未知时保持相关能力关闭，记录 pending-reconcile；即使释放内存 gate 也不能恢复原授权。进程崩溃来不及保存 pending-reconcile 时，重启将所有非终态操作及 desired/observed 差异视为待核对，不依据最后 step 推断数据库提交结果。

| 故障点 | 允许结果 | 恢复依据 |
| --- | --- | --- |
| 业务事务提交前明确回滚 | 无业务效果、无回执，可按契约重算 | 事务回滚确认 |
| COMMIT 后连接断开 | 返回 COMMIT_UNKNOWN；效果/回执可能都存在或都不存在 | 同一源的所有权屏障、回执唯一键及原始摘要 |
| desired 已提交，新视图未安装 | desired 为新版本；能力 blocked；不得宣称 effective | 当前控制行、已提交操作步骤、候选兼容性 |
| 新视图已装，终态记录失败 | 可能已经生效；客户端查询操作状态，不另造 ID 重放 | 控制版本、当前实例及旧提交排空事实 |
| Stop 超时 | 停止接受新写入，但不能宣称卸载完成 | generation 的活动资源/工作清单 |

查询一次没有回执不足以证明原事务绝不会提交。只有先建立该源有效所有权屏障或取得等价确定结果，再通过相同幂等执行路径竞争唯一键，才能继续；不得在新绑定源上重放旧事务。该规则也约束将来 PG/多源实现。

## 9. 本机 CLI 与管理响应（CORE-09）

管理传输只向受 OS 身份约束的 Unix socket / Windows named pipe 开放。远程管理默认关闭。CLI 不携带用户可改写的“已授权”字段；服务端以通道身份映射部署权限。离线维护只能在取得同一实例排他锁后修改数据库。

| 操作 | 主要输入 | 返回与失败语义 |
| --- | --- | --- |
| `fons init` | app_id、driver/location、初始化配置路径 | 全新库建立最小记录；已有不同 app_id 或非空未知库拒绝 |
| `fons start [--recovery]` | 启动配置引用 | 前台运行；恢复模式仅管理，不自动启用故障模块 |
| `fons stop` | 排空期限 | 返回停止请求受理及最终状态；超时不伪报已停止 |
| `fons status` / `fons doctor` | 可选 module/source ID | 当前所有权、能力就绪、desired/observed、revision、脱敏错误；无隐式修复 |
| `fons module set` | module_id、desired、expected_revision、operation_id、可选级联 | 返回受理操作；级联须提交查询得到的影响集及其 revision，集合变化则冲突 |
| `fons operation get` | operation_id | state、step、effective、desired revision、错误及恢复提示；先授权 |
| `fons command invoke` | command、contract、operation_id、输入文件 | 已确认结果或 COMMIT_UNKNOWN；重复 ID 保持摘要 |
| `fons command result` | command、operation_id、目标范围 | 经过当前策略校验的同源回执，不以 guessed ID 授权 |
| `fons database migrate` | 目标源、迁移范围 | 在线由 Host 执行；离线持锁，未知 checksum/版本拒绝 |

上述 CLI 是 F1 目标命令契约，精确参数和本地封装如下。管理响应统一含 `request_id`、`operation_id`（适用时）、`state`、`effective`（控制变更适用时）、`code`、脱敏 `message`、`retry`。`retry` 使用公共契约的 `never`、`after-change`、`same-operation` 或 `reconcile`；未知结果必须使用 `reconcile`。不能仅依据 HTTP/进程退出码决定重复执行。

| 错误码 | 客户端/恢复动作 |
| --- | --- |
| INVALID_ARGUMENT / UNSUPPORTED_VERSION | 修改输入或选择匹配契约，不原样重试 |
| UNAUTHENTICATED / FORBIDDEN | 重新取得合规身份/权限；不降级 public |
| NOT_FOUND | 没有可返回对象；对无权获知存在性的调用按统一隐藏策略返回 |
| CONFLICT | 摘要冲突或 expected_revision 不符；明确区分原因，不覆盖旧结果 |
| STALE_PLAN | 丢弃计算结果，按当前版本重新读取与计算 |
| NOT_READY / OWNERSHIP_LOST / DEPENDENCY_BLOCKED | 等待恢复或修复依赖；所有权丢失关闭受影响准入 |
| RESOURCE_EXHAUSTED / DEADLINE_EXCEEDED | 遵守预算；若提交可能已开始，则返回 COMMIT_UNKNOWN 而非暗示无效果 |
| COMMIT_UNKNOWN | 保留 operation_id，查询原事务源，不自动换源/换 ID 重放 |
| INTERNAL | 脱敏诊断；若结果不能确定，仍使用 COMMIT_UNKNOWN |

CLI 退出码目标：0=该同步请求成功或异步请求已受理（必须在正文区分），2=用法/输入错误，3=权限拒绝，4=冲突，5=未就绪/依赖/所有权问题，6=结果待核对，1=其他确定失败。脚本要求完成态时使用等待选项，不能把异步受理的退出码 0 当作操作已经 effective。

### 9.1 本地报文与参数

每条连接仅处理一个请求和一个响应，响应完成后关闭；F1 不提供复用、推送或隐式会话。帧为 4 字节无符号大端长度 N + N 字节 UTF-8 JSON；N 范围 1～1048576。超长/零长/截断帧、重复 JSON 字段、尾随第二个 JSON 值或无效 UTF-8 拒绝并关闭连接。解析失败不执行命令；可识别 request_id 时返回 INVALID_ARGUMENT，否则直接关闭。输入读取总期限默认 5 秒，单次连接不因分片持续重置期限；业务执行使用命令自己的总 deadline。响应同样有 1 MiB 上限，结果超限必须在提交前转换为声明的结果引用或拒绝，不能提交后才发现无法表达结果。

请求固定字段 `{protocol, request_id, method, params}`，protocol 必须为 `fons-control/v1`，params 必须是对象；不接受未知字段。完整合法 JSON 使用未知 protocol 时返回 UNSUPPORTED_VERSION，不执行请求；格式或字段错误使用 INVALID_ARGUMENT。响应固定 `{protocol, request_id, ok, result, error}`；ok=true 时 error=null，ok=false 时 result=null。error 使用公共字段及重试分类。结果/错误例子和包含字节长度的精确帧见 [core-examples.json](../contracts/core-examples.json)。管理身份从通道取得，不允许 params 携带身份凭证替换 OS 主体。

Linux socket 的父目录为当前运行账户独占的 0700 目录，socket 为 0600，并核对 peer UID；Windows named pipe 使用当前运行账户 SID 与 SYSTEM 的显式 ACL，拒绝远程 pipe 客户端。不同账户的管理委派必须另行声明并审查，不能仅靠知道 socket/pipe 名称取得管理权限。通道名称不包含 secret；重启时只有取得实例锁后才能清理本应用遗留端点。

CLI 默认输出人类可读文本；`--json` 输出一份响应 JSON，诊断写 stderr。`--config <path>` 指定启动配置；未知参数、重复单值参数或缺参数退出 2。输入 JSON 只能由 `--input <path>` 或 `--input -`（stdin）提供，禁止把秘密放到 argv。改变持久配置、执行迁移或业务命令要求 operation ID，不隐式换新 ID 重试；init/start/stop 属于引导及进程生命周期，按实例排他和当前状态重复核对，不使用业务命令回执。

| CLI 参数 | method / params |
| --- | --- |
| `init --app-id ID --database sqlite --location PATH` | 离线引导；已有非本应用数据库拒绝，不通过在线写表 |
| `start [--recovery]` | 本地进程启动；无业务 RPC |
| `stop --timeout-ms N` | `host.stop` / `{timeout_ms}`，十进制正整数，服务端受部署最大值限制 |
| `status [--module ID]` | `host.status` / `{module_id?}` |
| `doctor` | `host.doctor` / `{}`；输出脱敏版本、时间与健康 |
| `module set --module ID --desired enabled\|disabled --expected-revision R --operation-id ID [--cascade-input PATH] [--wait-ms N]` | `module.set` / `{module_id,desired,expected_revision,operation_id,cascade?}`；cascade 只包含 preview 返回的影响集与版本；wait 仅控制 CLI 轮询 |
| `module preview --module ID --desired disabled` | `module.preview` / `{module_id,desired}`；只读计算级联集合及版本，不修改选择 |
| `operation get --operation-id ID` | `operation.get` / `{operation_id}` |
| `command window --command ID --contract-version V --input PATH` | `command.window` / `{command_id,contract_version,input}`；验证目标 scope 后返回窗口元数据；不执行命令 |
| `command invoke --command ID --contract-version V --operation-id ID --input PATH` | `command.invoke` / `{command_id,contract_version,operation_id,input}` |
| `command result --command ID --operation-id ID --input PATH` | `command.result` / `{command_id,operation_id,target}`；input 文件内容为目标 scope，执行当前授权 |
| `database migrate --source ID --owner ID --operation-id ID` | 在线 `database.migrate` / `{source_id,owner,operation_id}`；离线增加 `--offline` 并持同一实例锁；管理记录与迁移 ledger 核对同一操作 |

RPC timeout_ms 与 CLI wait-ms 不会延长命令预算。等待超时只表示客户端停止等待；操作可能仍在执行，须保留 ID 查询状态。框架默认没有通用执行 shell、任意 SQL 或读 secret 的管理方法。

## 10. 最小业务闭环及固定数据（CORE-10）

`examples/headless` 定义 owner `example.transform`，命令 `example.transform.put@1.0.0`，查询 `example.transform.get@1.0.0`，扩展点 `example.transform.normalize@1.0.0`。输入为 `{record_id, expected_revision, text}`，首次创建 expected_revision 为字符串 `"0"`，更新为当前正 revision。text 限 UTF-8 1024 字节；内置处理器只去掉首尾 ASCII 空格 U+0020，再把 ASCII a～z 转为 A～Z，其他字符原样保留。无需用户系统，示例通过明确的本机部署能力访问；不默认开放远程 public 写入。

下表 op-001/op-002/op-003 是便于阅读的别名，精确的 79 字节 ID 和固定时钟见 [core-examples.json](../contracts/core-examples.json)。测试使用该附件中的当前 window_epoch，命令、查询与扩展契约 version 均为 SemVer `1.0.0`。

业务表 `example_transform_records(app_id TEXT, record_id TEXT, text TEXT, revision INTEGER, last_operation_id TEXT)`，PK(app_id,record_id)，revision>0；表 owner 是 example.transform。首次创建使用唯一约束并写 revision=1，更新使用 expected_revision CAS。结果包含 record_id、text、revision；回执和记录在同一 SQLite 事务提交。

| 场景 | 固定步骤 | 必须观察到的结果 |
| --- | --- | --- |
| 正常命令 | op-001 向 r-1 提交 expected_revision=`0`、text=`"  ab中 c  "` | r-1=`"AB中 C"`、revision=1；回执相同；查询一致 |
| 幂等重放 | 重放 op-001 相同规范化请求 | 同一结果，revision 仍为 1，不再次运行业务写入 |
| 摘要冲突 | op-001 改为 text=`"other"` | CONFLICT；原记录和回执不变 |
| 并发更新 | op-002、op-003 同时以 expected_revision=`1` 写 `"x"`/`"y"` | 只有一个成功，最终 revision=2；另一明确冲突，不出现 revision=3 |
| 旧计划 | 在读取后暂停；管理操作改选 binding revision 后完成生效；恢复旧计划 | STALE_PLAN；业务行与成功回执均不增加 |
| 提交未知 | 在提交完成但响应返回前切断连接 | 首次可报告待核对；恢复后同源回执返回唯一成功结果，记录仅更新一次 |
| 授权收窄 | 增加测试策略，使主体 A 仅可访问 r-1；A 请求 r-2 或其回执 | 拒绝；处理器/import/回执路径均不能越权 |
| 重启 | 成功后停止并启动 | 新 epoch/generation；数据和可授权回执保留；旧 observed 不直接变为 ready |

“并发更新”测试使用屏障确保两次读取都观察 revision=1；不能只靠 sleep 猜测竞态。提交未知测试须同时覆盖提交前回滚与提交后响应丢失，记录数据库最终状态和回执，而不只断言客户端错误码。

## 11. 验收映射与设计未决项（CORE-11 / CORE-12）

| 详细契约 | 上位约束 | 验收编号 |
| --- | --- | --- |
| CORE-01～03 包、身份与调用 | AR01、AR02、AR05、AR08 | A02、A04 |
| CORE-04 数据与迁移 | AR02、AR03、AR06、AR11 | A01、A03、A11 |
| CORE-05～06 状态与所有权 | AR03、AR08、AR11 | A01、A02、A11、A12 |
| CORE-07～08 提交与变更 | AR03～AR07 | A03、A04、A05 |
| CORE-09 管理边界 | AR05、AR10 | A01、A02、A04、A12 |
| CORE-10 固定样例 | AR06、AR12 | A03、A04、A05、A11 |

以下项目是有明确边界的设计缺口，不得由多个实现者各自选定后当作同一契约。关闭时更新本文、相关契约和验收预期；运行结论由实施团队提供。

| 编号 | 待确定内容 | 关闭方法 / 阻塞范围 |
| --- | --- | --- |
| CORE-O01 | SQLite/Go 版本、journal/synchronous、路径锁实现、四平台文件/锁行为 | 按 F0 真实环境验证后锁定；阻塞持久性/平台支持声明与适配器冻结 |
| CORE-O05 | 固定设备和负载上的队列、时限、连接/容量数值 | 先确定业务预算，再由实施者测量；阻塞性能/资源验收，不阻塞纯状态机和故障规则实现 |

CORE-O02（本地帧/CLI）、CORE-O03（摘要规范化）和 CORE-O04（过期幂等协议）已在本版形成设计契约，历史编号不复用；实现与故障验证仍待实施团队完成。本文可用于核心状态机、管理客户端和单库原子协议的实现交接；依赖锁、平台实测及资源预算缺口关闭前，不能冻结正式 SDK 或宣布发布验收通过。
