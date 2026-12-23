# Fons 处理插件与制品详细设计

[English](plugins.md) | 简体中文

[Linux 与 Windows amd64 可运行版](../f2a-processors.zh-CN.md)列出了已实现的范围，包括 owner 契约、允许导入的函数和资源上限。本文保留更广的设计目标。

[Web 工作区](../f2-workspace.zh-CN.md)复用本机不跟随链接的发布原语。单层制品使用独立的完整性图和生命周期，遵循 [Web SDK v1](../web-v1.zh-CN.md)。每个工作区固定一个运行时。重启保留当前制品、停用选择与兼容窗口。本机退役先解除符合条件的数据库引用，再在独立的准入保护下清理文件。

| 项目 | 内容 |
| --- | --- |
| 文档标识 | FONS-DD-PLUGINS |
| 版本 / 日期 | 0.2 / 2026-12-23 |
| 状态 | [processor/v1 线协议](../processor-v1.zh-CN.md)在已测 amd64 目标上冻结。更广的设计仍为草案。 |
| 适用范围 | F2a；制品公共部分同时约束 F2b |
| 上位约束 | [总体方案](../design.zh-CN.md) §5/6/8/9/10；[架构约束](../architecture-constraints.zh-CN.md) AR02～AR11 |

本文规定安装器、运行宿主、处理插件 SDK 与领域 owner 之间的可观察契约。定义接口不表示已有实现、Schema 校验器、构建链或平台证明。跨文档状态及未决项统一见[详细设计索引](README.zh-CN.md)，执行结果见[验收规格](../acceptance-spec.zh-CN.md)。

## 1. 职责与调用边界（P01）

| 部件 | 职责 | 不拥有的决定 |
| --- | --- | --- |
| `plugin/manifest` | 严格解码、内容清单及兼容检查；返回不可变的已验证描述 | 不能授予权限、选择 binding 或执行迁移 |
| `plugin/manager` | 持久发布、release 登记、候选准备、管理操作恢复、引用与保留 | 不直接绕过控制协调器修改激活选择 |
| `plugin/wasm` | 模块编译、受限实例、stdin/stdout、imports、预算及回收 | 不提供任意 SQL、写入或外部副作用 import |
| `sdk/wasm` | 对 ABI 的类型封装、编码、错误读取、构建说明与兼容样例 | 不隐藏调用失败，不将 guest 字段变成授权依据 |
| 领域 owner | 扩展点输入/输出、公开查询、计划验证、事务提交及数据迁移 | 不能将私有数据库句柄暴露给 guest |
| Host 调用协调器 | InvocationContext、实际 provider 及依赖集合、提交 gate、授权复核 | 不相信 guest 自报的版本、身份或一致性类型 |

安装与激活为两个操作。`ValidateArtifact` 只做静态验证；`PublishArtifact` 成功表示不可变内容已持久化；`PrepareRelease` 成功表示候选完成编译/迁移检查；`Activate` 仍须经过控制 CAS、gate 和运行图发布。接口返回的 release、操作状态与错误均使用[内核详设](core.zh-CN.md)的公共类型；实现可以拆分内部函数，不改变这些完成条件。

## 2. manifest 与兼容判定（P02）

### 2.1 公共字段

`plugin.json` 使用 UTF-8 JSON object，拒绝重复键、无效 UTF-8、非有限数字与本版本未声明的字段。缺失与 `null` 不等价：除明确允许外，必填字段不得为 `null`，可选字段省略表示未声明。标识符使用 `[a-z][a-z0-9]*(?:[.-][a-z0-9]+)*`，最长 128 个 ASCII 字节；版本为不含前导零的 `major.minor.patch`，首版不接受预发布范围的隐式匹配。

| 字段 | 类型 / 必需性 | 约束 |
| --- | --- | --- |
| `schema` | string，必需 | 固定 `fons.plugin/v1` |
| `id` | string，必需 | 稳定插件身份；不同 release 不改变此值 |
| `version` | string，必需 | 用于兼容筛选；相同版本不同摘要仍是不同 release，不能覆盖已有内容 |
| `kinds` | 非空 string array，必需 | 去重；取值 `native-go`、`processor-wasm`、`react`；外部制品不得包含 `native-go` |
| `requires` | object，必需 | 包含 `host_api`；按 kind 包含 `processor_abi`、`web_sdk`、`react`；不存在的 kind 不声明对应运行时 |
| `contributions` | 非空 object array，必需 | 贡献 ID 唯一；每项见下表 |
| `queries` | object array，可选，默认空 | 所需具名只读查询：`id`、`version`；不是 grant，不允许填写 DSN/SQL |
| `data_requirements` | object array，可选，默认空 | 每项 `binding`、`capabilities` 非空数组、`required` 布尔值；由 Application 显式绑定和驱动核验 |
| `config_schema` | string，可选 | 指向制品内 JSON Schema 文件；不存在时配置只允许空 object |
| `migrations` | object array，可选，默认空 | 每项 `owner`、`driver`、`id`、`path`、`checksum`、`transactional`；详见 §6 |

`host_api`、`web_sdk` 和 `react` 的范围使用同一种对象：`{"min":"1.0.0","max_exclusive":"2.0.0"}`，按 SemVer 三段数字比较，要求 `min < max_exclusive`。不支持模糊通配符、`latest` 或由安装器自行选择包版本。`processor_abi` 为精确值 `processor/v1`。Host/SDK 版本只是候选兼容条件，运行兼容样例仍须通过。React 插件实际装载还必须匹配 Web 详设规定的精确共享 runtime 元组；仅落入范围不表示可装入任意 React 实例。UI 的具体贡献字段、共享子路径与 API 版本约束由 [Web 详设](web.zh-CN.md)补充；共同字段不得另起一套定义。

| `contributions[]` 字段 | 必需性 | 语义 |
| --- | --- | --- |
| `id`、`kind` | 必需 | 插件内稳定 ID；kind 是 `kinds` 的一个成员 |
| `contract` | 必需 object | `id` 为扩展点 ID，`version` 为精确契约版本；Host 必须存在该扩展点 |
| `entry` | 必需 string | Wasm/React 为制品内规范化相对路径；native-go 为当前二进制登记的 factory ID |
| `input_schema`、`output_schema` | Wasm 必需 | 制品内 Schema 路径，须与扩展点契约匹配，不能放宽 owner 限制 |
| `plan_contract` | 可选 string | 允许输出的 owner 计划契约；缺失时不得返回 plan |
| `ui` | React 必需 object | Web 详设定义的展示贡献描述；其他 kind 不得出现 |

设计附件为 [manifest Schema](../contracts/plugin-manifest.schema.json) 与[合法 manifest 实例](../contracts/examples/plugin-manifest.valid.json)。根 Schema 用于外部制品，拒绝 `native-go`；`$defs/manifest` 另描述可信二进制的登记格式，不能让上传者自行选择该入口。React 的 `ui` 引用 [Web 贡献 Schema](../contracts/web-contribution.schema.json)。Schema 的 `$id` 是离线标识，Host 将批准的 Schema 注册到本地解析器，不从网络解析。

JSON Schema 采用 Draft 2020-12。框架维护的信封 Schema 使用 `oneOf`、`if/then/else` 等明确判别字段；插件提交的业务/配置/props Schema 仅允许对象、数组、基本类型、枚举、边界和制品内 `$ref` 子集，不允许远程引用、运行时下载及自定义可执行关键字。信封 Schema 不代替字段内业务 Schema。

结构校验与语义校验分开：Schema 检查必填、类型、空值、未知字段、kind 判别和格式；严格 JSON parser 拒绝重复键、无效 UTF-8、非有限数字和额外文档；语义层检查版本范围大小、贡献 ID/迁移 ID 唯一、声明与实际文件一致、路径可移植性、引用契约、字节/深度预算、授权和运行时兼容。ID 的字节上限仍由语义层检查，JSON Schema 的 `maxLength` 按字符计数。附件是设计交付物，未实现生产 Schema 校验器。

### 2.2 安装与激活拒绝条件

静态安装拒绝格式、大小、路径、摘要及来源信任不满足的制品。有效制品可以保存为未激活 release；激活必须再核对当前 Host API、ABI、Web 共享运行时、扩展点、数据能力、配置 schema、迁移及 grant。新版本要求更多能力时保持 blocked，部署方另行授予后才能继续；安装行为不增加 grant。

内置 Go 描述使用同一身份和兼容语义，但来自二进制内的注册清单。外部 manifest 即使自报 `native-go` 或某 factory ID，也不能增加或替换已编入的 Go 实现。组合 Wasm/React 制品必须分别报告后端、前端状态；Web 关闭时可保留 UI 文件，但不创建 Web 运行服务。

### 2.3 插件持久模型

本组表由插件控制 owner 建立，仅在启用相应能力时迁移。通用类型、时间、迁移 ledger 与控制操作表沿用内核详设；SQLite 使用 TEXT/INTEGER，PG 对应 TEXT/BIGINT，JSON 列先通过相同契约校验。除注明 NULL 外均非空；revision 为正 64 位整数，不回绕。所有修改经过 Host 管理协调器、gate、epoch 和 CAS，插件不能直接写这些表。

| 表 | 物理字段 | 键、约束与用途 |
| --- | --- | --- |
| `plugin_releases` | `app_id TEXT, plugin_id TEXT, release TEXT, version TEXT, manifest_json TEXT, integrity_json TEXT, artifact_ref TEXT, source_policy_ref TEXT, published_at INTEGER` | PK(app_id,plugin_id,release)；索引(app_id,plugin_id,version)。version 不唯一；manifest/integrity 保存原始经校验字节对应的 UTF-8 文本，release 由 integrity 原始字节计算。artifact_ref 由 Host 生成，不接受客户端任意绝对路径。内容字段插入后不可变，缺失/损坏由 observed/操作记录报告，不能替换同一 release 的内容。 |
| `plugin_activations` | `app_id TEXT, plugin_id TEXT, desired TEXT, selected_release TEXT, revision INTEGER, updated_at INTEGER` | PK(app_id,plugin_id)；FK(app_id,plugin_id,selected_release)→plugin_releases；desired∈{enabled,disabled}。停用保留选定 release；更新用 expected_revision CAS。该行只表示期望选择，不保存“已经运行成功”的结论。 |
| `plugin_configs` | `app_id TEXT, plugin_id TEXT, contract_version TEXT, config_json TEXT, revision INTEGER, updated_at INTEGER` | PK(app_id,plugin_id)；config 按选定 release 的配置契约核验；secret 只存引用。升级修改配置须显式迁移并增加 revision，不能因缺字段静默换默认值。 |
| `plugin_observations` | `app_id TEXT, plugin_id TEXT, host_epoch TEXT, generation TEXT, release TEXT, state TEXT, applied_selection_revision INTEGER NULL, applied_config_revision INTEGER NULL, applied_grant_revision INTEGER NULL, contribution_states_json TEXT, error_code TEXT NULL, updated_at INTEGER` | PK(app_id,plugin_id)；FK(app_id,plugin_id,release)→plugin_releases；state 使用内核 observed 枚举；按当前 epoch/generation 更新。contribution_states 按贡献 ID 记录 Host 已知的后端/贡献服务状态，不记录“所有浏览器已加载”。新激活生成新 generation，重启不复用历史 ready。 |
| `capability_grants` | `app_id TEXT, plugin_id TEXT, revision INTEGER, grants_json TEXT, updated_at INTEGER` | PK(app_id,plugin_id)；grants 是有序性无关的批准项集合，每项固定 `query_id, contract_version, scope_policy_id, scope_params`，身份/版本是 TEXT，params 为受控 object。owner 根据其 policy 解析资源范围；当前 processor/v1 仅准许只读查询。空数组表示无能力；撤销保存空集合并递增 revision，不删除后重置版本。 |

首次为插件建立批准记录时使用空 grants 与 revision=1；没有记录同样不授予能力。候选尚未应用选择/配置/grant 时，相应 applied revision 为 NULL；进入 ready 前必须具有经过验证的明确 revision，不能用 NULL 表示“跳过检查”。

grant 不是 manifest 的拷贝，manifest 中 `queries` 只是请求集合；实际可用查询仍取业务策略、当前 grant、owner 契约及资源范围交集。某项批准引用的 policy 不存在或版本不能核对时拒绝调用，不按无范围限制处理。未来执行型 ABI 必须新增明确 grant 类型与迁移，不能将字符串中出现 `write` 视为已授权副作用。

release、激活、配置和批准记录各有独立版本维度。修改激活、grant 或配置时，将对应 CAS 与 `runtime_operations` 的步骤进度在同一控制事务中保存；新的运行视图安装前保持相应准入关闭。插件外壳不得写入浏览器挂载状态；Web 使用本组 release/选择，不另建第二份安装事实。

停用、撤权和删除制品分别管理。只要 activation、未决操作、当前 generation、兼容/备份保留仍引用 release，就不得删除该行或其文件。完全移除后重新安装也不能自动复活已撤销 grant；清理 grant 历史前须有不复用旧授权版本的迁移协议，首版保留撤销行。

## 3. processor/v1 信封（P03）

### 3.1 编码与入口

首版仅接受 wasm32、WASI Preview 1 命令模块，导出无参数、无返回值的 `_start` 和可供 imports 访问的线性内存。不接受组件模型、memory64、共享内存、后台线程或长驻实例。编译器/运行时支持哪些 Wasm 指令特性由依赖锁固定，未验证特性拒绝实例化。

stdin 为一个有界 UTF-8 JSON 文档，Host 完成写入后 EOF；stdout 为一个有界 UTF-8 JSON 响应，除前后 JSON 空白外不得存在其他字节或第二份文档。错误、日志不能写 stdout。stderr 用于有界诊断，Host 脱敏后记录；日志内容不构成协议或成功依据。

通用结构中的 revision、generation、operation ID 等按公共契约使用字符串，不转换为 JS 浮点数。业务 64 位整数编码为十进制字符串，二进制仅使用其 Schema 指定的标准 base64 字符串，并同时受解码后的字节上限限制。时间由业务 Schema 明确为 RFC 3339 UTC；不自动解释任意字符串。业务 Schema 不得通过字符串化规避总体输入/输出/递归深度限制。

### 3.2 请求

机器可读信封见 [processor/v1 Schema](../contracts/processor-v1.schema.json)：stdin 必须使用 `$defs/request` 校验，stdout 必须使用 `$defs/response` 校验；不得使用允许两者的根联合类型放宽方向。具名查询请求/响应分别使用 `$defs/queryRequest`、`$defs/queryResponse`。对应[请求实例](../contracts/examples/processor-request.valid.json)和[成功响应实例](../contracts/examples/processor-response.valid.json)使用合成身份与摘要，仅用于结构校验，不是已安装制品的证据。

```json
{
  "abi": "processor/v1",
  "invocation_id": "opaque-host-generated-id",
  "provider": {
    "id": "example.normalizer",
    "release": "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
    "generation": "opaque-generation"
  },
  "contract": {"id": "example.normalize", "version": "1.0.0"},
  "binding_revision": "7",
  "config_revision": "3",
  "input": {"text": " hello "},
  "snapshot": {"document_revision": "12"},
  "config": {}
}
```

以上字段均必需；`input`、`snapshot` 的值类型由扩展点 Schema 限定；无快照使用 `null` 并须在对应 Schema 中允许。`config` 是经过 Schema 验证和脱敏的 object，不包含秘密引用解析后的值。业务 `operation_id` 仅在扩展点明确需要时放入输入，不因此提供读取他人回执的权限。

`provider` 和版本字段供关联与防串包，实际授权、deadline、资源范围、业务策略、grant 及依赖在 Host 中保留。guest 改写这些值不能改变所属实例；返回的 `invocation_id` 必须等于当前值。Host 可对 SDK 暴露剩余 deadline，但 guest 不能延长 Host 的实际截止时间。

### 3.3 响应

成功响应仅含 `abi`、`invocation_id`、`ok: true`、必需 `result` 和可选 `plan`；`result` 遵守输出 Schema，无结果时须由 Schema 明确允许 `null`。`plan` 是 `{"contract":"example.plan/v1","value":{...}}`，仅允许扩展点已登记的 owner 契约。不提供任意 SQL、表名、连接 ID 或通用“修改所有字段”的计划。

失败响应仅含 `abi`、`invocation_id`、`ok: false`、`error`。`error` 结构为 `{"code":"owner-defined-code","message":"safe text","details":{}}`；`details` 可省略，其余必需。业务错误码必须在扩展点声明，未知错误码被映射为协议错误。guest 不能声明自身可重试、已提交或授权通过；重试与提交状态由 Host 确定。

只有正常退出/`proc_exit(0)`、完整响应有效、预算未超限且调用未被取消时，Host 才接受响应。非零退出、trap、超时、取消、无响应、重复键、未知字段、错误的 invocation ID、超限及非法 plan 均不产生业务提交。即使 stdout 已写出成功，随后 trap 或取消也失败。

## 4. 只读 host imports（P04）

为避免“先问长度、再执行同一查询”读到不同版本，查询执行与结果复制采用一次读取、不可变结果句柄。`fons_query_v1` 模块导出四个函数。

```text
query_open(req_ptr: i32, req_len: i32) -> i32
query_len(handle: i32) -> i32
query_read(handle: i32, dst_ptr: i32, dst_capacity: i32) -> i32
query_close(handle: i32) -> i32
```

[独立 Go 1.26.0 插件](../../examples/processors/compat/main.go)实际调用了全部四个导入。[机器配置](../contracts/processor-v1.abi.json)锁定准确签名和 WASI 允许清单。不兼容变更需要新的 ABI 标识。应用仍负责登记并执行各业务模块的 Schema。

| 调用 | 成功行为 | 失败行为 |
| --- | --- | --- |
| `query_open` | 复制并严格解析请求，执行一次受控查询；保存有界完整 JSON 响应，返回正整数句柄 | 返回负数传输错误；不创建可读句柄 |
| `query_len` | 返回该响应的精确字节数，严格小于 `2^31` | 无效/已关闭句柄返回负数 |
| `query_read` | 容量足够时一次复制整个响应，返回复制长度；可以重复读取同一不可变响应 | 容量不足返回 `-2`，不写入任何字节；内存或句柄无效返回其他负数 |
| `query_close` | 释放响应缓冲区，返回 `0` | 已关闭或未知句柄返回 `-3`；不撤销 Host 已登记依赖 |

负数传输错误固定为：`-1` 无效内存/编码/请求结构，`-2` 目标缓冲区不足，`-3` 无效句柄，`-4` 查询次数/响应/句柄预算耗尽，`-5` 调用已取消或 deadline 已过，`-6` Host 无法完成安全查询。它们不能被解释为业务“未找到”。业务拒绝、数据不存在和依赖冲突通过正常 JSON 错误响应返回；诊断不得泄漏未授权对象是否存在。

请求为 `{"query":"example.document.get","version":"1.0.0","input":{...}}`，三字段必需且无额外字段；禁止携带 source ID、调用者身份、grant、SQL 或一致性降级开关。结果为 `{"ok":true,"value":...}` 或 `{"ok":false,"error":{"code":"...","message":"..."}}`，字段集严格互斥；公开错误码由查询 owner 声明。版本信息如业务确实需要可放在 value 内，但 Host 的依赖记录独立保存。

每个 import 都必须执行以下检查：

1. 指针和长度按无符号 wasm32 处理，以更宽整数验证加法与上界，拒绝溢出及越过当前内存；不保留 guest 内存切片跨调用或 memory grow。
2. 验证句柄属于当前实例，句柄正整数单调分配、不复用，跨实例无效；单调用总查询数、同时打开句柄数和总响应字节分别限额。每次 `query_open` 尝试均消耗查询次数，包括格式错误、拒绝与已关闭结果，避免失败重试规避预算。实例结束时释放全部残留句柄。
3. 从 Host 保留的 InvocationContext 获取身份、实际 provider/grant、资源与剩余预算，交由目标 owner 再做访问校验。不能用“已出现在 manifest”代替授权。
4. 查询必须是经 owner 登记的只读操作，禁止通过查询接口产生业务写入或外部副作用。Host 内部诊断计数不改变业务事实。
5. 将源身份/generation、实际读取的记录或集合版本、owner 声明的一致性用途登记到调用依赖集合；guest 无法删除、改标或覆盖依赖。查询失败不返回未授权数据。
6. host import 继承调用 deadline，并在等待数据库、缓冲区及返回前处理取消；不能仅依赖 guest 指令终止。撤权后禁止新的查询准入，已返回明文不能追回。

默认无文件预开放目录、环境秘密或网络 socket。WASI 仅提供 Go 命令运行所需的受限 stdin/stdout/stderr、时钟、随机数和运行时基础能力；所有文件描述符仍受 Host 配置与预算控制。精确 WASI import 允许清单须随实际工具链验证并锁定，不能按模块声明自动开放能力。用到时间/随机数的处理器不是确定性函数，重算语义由扩展点声明。

## 5. 处理链、依赖与短提交（P05）

一个扩展点明确声明 `single`、`pipeline`、`aggregate` 或 `observe`；首个写入链仅要求 `single` 或 `pipeline`。binding 保存有序 provider 集合，不能按 manifest 的优先级抢占。每个 provider 输入/输出 Schema 必须匹配相邻步骤，Host 在每步后验证，写入链任何必需步骤失败即终止。扩展点未声明的回退不得执行。

F2a 将 F1 的 `extension_bindings` 升级为父表 `(app_id, extension_id, contract_version, mode, revision, updated_at)`，并新增 `extension_binding_members(app_id TEXT, extension_id TEXT, position INTEGER, provider_id TEXT)`；成员 PK(app_id,extension_id,position)，FK 引用父表，position 从 0 连续排列且非负，provider_id 在同一 binding 内唯一。single 必须恰好一项，pipeline 至少一项；成员列表修改与父 revision+1 在同一控制事务提交。迁移把 F1 的 provider_id 转成 position=0 的成员，再移除父表该列；旧二进制通过 framework_schema 拒绝新结构，不能读旧列继续执行。首版不启用 aggregate/observe 写入组合，未实现模式明确拒绝。

调用开始固定 binding/config revision、provider release/generation、grant 及 InvocationContext。初始快照由 Host/owner 生成，后续 imports 追加真实依赖；整条链不持有业务写事务。后续步骤不能缩减前序依赖，也不能将失败步骤的部分 plan 当作可提交结果。

Host 验证最终 plan 的 owner、对象范围、命令参数、输出大小和依赖完整性，然后遵守 AR04/AR06：取得共享提交 gate → 当前身份/grant/运行版本复核 → 目标源短事务 → epoch/fencing 锁定核对 → 依赖与谓词保护 → owner 计划应用、回执及必要审计/outbox 同事务 → 确认提交。查询不是通过读一遍版本就获得跨源原子性；跨源只读值仅可用于契约明确允许过期的参考用途，其他跨源约束按 AR07 拒绝。

版本冲突使整个旧计划失效。扩展点可以声明有界重算，但必须重新创建调用快照和实例、重新授权，不能给旧 plan 换一组新版本标签。取消或超时发生在提交前则不提交；一旦事务提交结果不明，按原始 operation ID 和实际源回执恢复，不因 guest 可重算就重复执行另一源的写入。纯结果查询仍需在输出前执行当前访问规则。

## 6. 不可变制品与安装恢复（P06）

### 6.1 内容身份与路径

解包后的文件布局沿用主设计的 `plugin.json`、`integrity.json`、`processor.wasm`、`public/`、`contracts/` 和可选 `migrations/`。`integrity.json` 包含 `schema: "fons.integrity/v1"` 与 `files` object；键是规范化相对路径，值是 `{"size":"十进制字节数","sha256":"64位小写十六进制"}`。它列出除自身外所有普通文件，必须包含 plugin.json，不允许清单外文件。

release 为 `sha256:` 加 **integrity.json 原始 UTF-8 字节**的 SHA-256。安装器不得解析后重新序列化再求摘要；同义但不同字节的清单属于不同 release。清单摘要再约束每个文件的实际长度和摘要，避免 manifest 内自包含 release 导致循环哈希。压缩包摘要可额外记录，但不替代这个 release 身份。

路径只接受 `/` 分隔的相对路径；拒绝空段、`.`、`..`、绝对路径、盘符、反斜线、NUL、Windows 保留名称、尾随点/空格及大小写折叠后冲突。解包拒绝符号链接、硬链接、设备文件和未声明附加条目；对条目数、单文件大小、总解压大小和路径长度分别限额。Windows 与 Linux 使用同一最严格可移植规则。来源路径的文件在校验期间可能改变，须在私有 staging 内复制并校验实际字节，不能只检查一次路径后打开任意替换文件。

摘要保证完整性，不保证来源。首版只从经部署管理授权的本地制品安装；不自动下载、构建或运行包脚本。公共分发签名、信任根与撤销协议未冻结前，不承诺公共市场或远程不可信制品自动激活。

### 6.2 持久步骤及崩溃判定

| 步骤 | 持久化事实与恢复规则 |
| --- | --- |
| S1 验证私有 staging | 校验文件和来源；无 release DB 引用；崩溃后可清理未使用 staging |
| S2 持久发布 | 在目标文件系统内写完、刷盘并原子发布不可变摘要目录；完成所需目录持久化；跨卷先复制到目标卷 staging；不得边复制边对外可见 |
| S3 登记 release 与 staged 操作 | 在控制事务中写 release/manifest 摘要/位置及 operation ID；相同请求重放返回同一操作；DB 只引用已确认持久发布内容 |
| S4 准备候选 | 校验迁移、编译与依赖；候选失败记录失败原因，当前可用旧实例保持原语义；需要破坏性迁移时先进入维护状态 |
| S5 gate 与控制 CAS | 关闭相关新准入，独占 gate 排空短提交，核对期望 revision，保存激活选择；结果不明保持 blocked 并核对实际控制事实 |
| S6 发布运行图 | 按新选择安装运行状态；新实例 ready 后开放允许的准入；旧 generation 不得继续取得新写入准入 |
| S7 排空与结束 | 旧后台资源退出且操作步骤核对完整后标记 succeeded；停止超时为 needs-restart/失败，不假称安全卸载 |

S2 后 S3 前崩溃产生孤儿内容，可在保留策略下清理；S3 后不能因文件名相同就认为内容有效，重启须核对已登记 release。S5 后 S6 前崩溃以已持久控制状态恢复，不自行恢复旧 grant/binding；无法确认提交或缺失制品时阻断对应能力。更新失败不自动回滚已经生效的 schema。

制品适配器的 durable-publish 必须有 Linux/Windows 原生证据，尤其是 Windows 文件占用、目录持久化与中断窗口。无法证明 S2 持久完成的实现不能给 S3 返回成功，允许返回明确“不支持安全发布”并阻止激活。不得用普通 rename 成功推定断电后持久保证。

### 6.3 迁移与引用保留

迁移仅由受信 owner 安装路径执行，校验 driver、owner、迁移 ID、checksum、依赖和声明的事务模式。S4 中的迁移也遵守 owner 的 gate、所有权与迁移锁协议，不能因称为“候选准备”绕过写入屏障。Wasm 没有 DDL import；用户批准安装代码不等同于批准任意 owner 的迁移。已应用迁移 checksum 不同则停止。新旧实例并存要求 schema 同时兼容；否则关闭相关读写并排空后迁移。失败恢复由迁移 ledger 决定，不能盲目重复非事务 DDL。

清理前检查持久激活选择、未决操作、备份保留要求和运行中的 generation 引用。后端实例排空前不回收所用文件。UI 按 Web 详设的有界兼容窗口保留，窗口过后要求刷新，不等待每个浏览器主动释放。GC 与激活选择必须通过同一管理协调器序列化引用变更，先标记可回收候选再复核引用，不能删除刚被并发选中的 release；删除失败保留可重试状态。停用不删除领域数据，purge 为独立管理操作。

## 7. 预算、错误与观测（P07）

生效预算来自部署配置、扩展点上限与运行时能力的交集。插件不得自提上限。各限额均须为明确的有限正值，缺失必需预算时拒绝启用相关执行能力，不用 `0` 表示无限。[F2a 预算](../../tests/f2a/budgets.json)记录了 amd64 实测配置。下表也包含后续配置的目标。

| 预算字段 | 单位与触发行为 |
| --- | --- |
| `artifact_bytes`、`artifact_files`、`compiled_cache_bytes` | 字节/条目；安装拒绝超限；缓存可逐出无引用项，忙对象不可越限扩张 |
| `memory_pages` | 64 KiB 页；限制模块最大内存与 growth，不仅限制初始内存 |
| `input_bytes`、`output_bytes`、`stderr_bytes`、`json_depth` | 字节/层；流式计数并有界解析；超限终止本次调用 |
| `query_count`、`open_query_handles`、`query_response_bytes` | 次数/句柄/累计响应字节；含被关闭句柄已消耗的调用总预算 |
| `concurrency`、`queue_length` | 实例/排队数；满载返回过载，排队时也消耗 deadline |
| `execution_timeout_ms`、`cancel_grace_ms` | 毫秒；deadline 覆盖排队、实例化、guest 和 imports；取消超时使该运行能力 blocked 并报告需恢复 |
| `chain_length`、`recompute_attempts` | 次数；限制链长和因冲突重新执行次数，不无限重试 |

编译缓存键至少包含 release、实际 Wasm 文件摘要、运行时版本、编译选项与 ABI 配置。缓存值只复用编译模块，不复用带有内存/句柄/权限的执行实例。每次实例退出都释放查询句柄、WASI 描述符、内存和作用域资源；Host 同时限制全局运行预算，不能仅控制单插件峰值。

对外错误沿用公共错误封装，并在安全的 `reason` 使用命名空间原因。下表是映射，guest 自报 code 不得直接覆盖公共 code 或 retry：

| 原因 | 公共 code | 默认 retry |
| --- | --- | --- |
| `plugin.manifest-invalid`、`plugin.integrity-failed`、`plugin.protocol-invalid` | `INVALID_ARGUMENT` | `never`；需要修复制品/实现 |
| `plugin.incompatible` | `UNSUPPORTED_VERSION` | `after-change` |
| `plugin.trap` | `INTERNAL` | `never`；不能因 trap 自动重复未知操作 |
| `plugin.resource-limit` | `RESOURCE_EXHAUSTED` | `after-change`；短暂队列过载可由接口声明有界 `same-operation` |
| `plugin.query-denied` | `FORBIDDEN` | `never` |
| `plugin.artifact-missing` | `DEPENDENCY_BLOCKED` | `after-change` |
| `plugin.timeout`、`plugin.cancelled` | `DEADLINE_EXCEEDED` 或公共取消 reason | 仅确定未提交时按命令策略处理 |

是否允许重新计算、是否需恢复和是否已产生持久事实由 Host 的提交状态决定；插件错误不能将 `pending-reconcile` 改写为安全重试。任何已进入目标提交但结果不明的调用必须改用 `COMMIT_UNKNOWN` / `reconcile`，保留原 operation ID，不用上述局部错误覆盖它。

日志至少关联 request/invocation/operation ID、plugin ID、release、generation、contract、binding revision、执行阶段和限额类型；不记录完整输入、秘密或任意 guest 日志原文。分别测量冷编译、新实例化、guest、imports、编码、排队、短提交及清理，避免将实例化成本隐藏在总吞吐中。

## 8. 验收映射与未决项（P08）

| 规范 | 必须覆盖的用例 | 对应总体验收 |
| --- | --- | --- |
| P02/P06 | 错误 kind、范围不兼容、追加 grant、内容篡改、路径逃逸/大小写冲突、清单外文件、发布与 DB 间崩溃 | A07 |
| P03 | 实际 Go guest 往返；大整数/base64 边界；重复键、双响应、错误 invocation、成功输出后 trap | A06 |
| P04 | 缓冲区不足不重查、越界内存、跨实例句柄、关闭后使用、取消中 query、未授权对象读取、依赖不可删 | A04/A06 |
| P05 | 处理链中间失败无提交、binding/grant/generation 改变、集合谓词变化、跨源强约束拒绝、未知提交回执核对 | A03/A04/A05 |
| P06 | 迁移后激活失败、控制 CAS 结果不明、资源排空超时、缺制品、并发 GC 与激活、旧 UI 保留到期 | A02/A07/A11 |
| P07 | 限额刚好等于/超过一单位、并发队列饱和、超时 imports 退出、长时反复调用后的资源增长 | A06/A12 |

[原生验收](../f2a-acceptance.zh-CN.md)记录了已测 ABI 和仍须满足的发行条件。

1. Go 1.26.0 与 wazero v1.12.0 已在 Linux amd64 和 Windows Server 2022 amd64 上通过独立插件、分方向 Schema、内存、取消和畸形协议测试。公共插件 SDK 与更广的平台矩阵仍待验收。
2. 原生验证对内置、单插件和三插件处理使用原 F1 预算。更长处理链、持续资源增长及发行级服务目标仍需单独证据。
3. **持久发布适配**：四目标的 durable-publish 与文件占用策略需要真实运行与故障证据；否则阻塞相关目标的安装支持声明。
4. **公共分发**：签名、信任根更新、撤销与回滚攻击防护另行设计；首版受控本地安装不能被描述为已支持公共市场。
5. **公开契约冻结**：精确 Schema、实际 SDK 编译、兼容样例及上述阻塞项关闭前，本文件允许有版本记录的修订。无运行证据不影响已确定的授权、owner、gate、同源事务和不执行副作用等强制边界。
