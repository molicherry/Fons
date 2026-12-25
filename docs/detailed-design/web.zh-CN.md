# Fons Web 与界面扩展详细设计

[English](web.md) | 简体中文

| 项目 | 内容 |
| --- | --- |
| 文档标识 | FONS-DD-WEB |
| 版本 / 日期 | 0.2 / 2026-12-23 |
| 状态 | F2b 已实施。[Web SDK v1](../web-v1.zh-CN.md) 在已验证工作区范围内冻结 |
| 适用阶段 | F0/F1 共享运行时原型；F2b 实现；F3/F4 验收与发布 |
| 上位约束 | [主设计 §7、§9](../design.zh-CN.md#section-7)、[架构约束](../architecture-constraints.zh-CN.md) AR05、AR09、AR10、AR12 |

按需选择 `fons_web`，提供同页可信 UI 插件、业务请求和失效订阅。[插件](plugins.zh-CN.md)负责制品发布，[内核](core.zh-CN.md)负责提交、权限和回执，[多源与执行](data-execution.zh-CN.md)负责数据源屏障。[工作区指南](../f2-workspace.zh-CN.md)说明可运行范围。本文也保留更广组合的要求。

## 1. 边界与模块职责（W01）

| 位置 | 负责 | 不持有的权力 |
| --- | --- | --- |
| `internal/modules/webapi` | 回环 HTTP、请求限制、会话入口、命令与查询适配、SSE | 不绕过宿主的授权提交 |
| `internal/plugin/react` | UI 完整性与兼容检查、选择、观测和版本化清单 | 浏览器加载不授予权限 |
| `sdk/web` | 稳定 DTO、API 客户端、取消、错误与版本处理、UI 贡献类型 | 不保管数据库凭据，不生成系统身份 |
| `web` | 页面壳、路由与插槽注册、import map、插件挂载与作用域清理 | 不依赖插件私有实现，不自动生成数据库 CRUD |
| Application | 公开查询投影、命令、访问策略、UI 插槽及业务兼容版本 | 不以 UI 隐藏替代服务端授权 |

关闭 Web 时不得初始化贡献服务、SSE 管理器或前端后台轮询；内核和 headless 应用不导入 React/Web SDK。构建 UI 需要 Node，生产 Go Host 仅服务静态资源和 API，不启动 Node 服务。远程插件安装属于管理接口，默认关闭；业务 API 不提供通用上传代码入口。

## 2. 制品声明与运行贡献清单（W02）

### 2.1 UI 制品中的声明

采用插件设计的 `fons.plugin/v1` 外壳。`kinds` 包含 `react` 时，`requires.web_sdk`、`requires.react` 必填；每个 `contributions[]` 中 `kind=react` 的条目具有公共 `id`、`contract`、`entry` 和以下 `ui` 对象。未知字段、重复键、重复贡献 ID 和错误类型均拒绝。release 由制品完整性索引计算，不能在 manifest 中填写一个自引用摘要。

| 字段 | 类型 / 必需 | 约束 |
| --- | --- | --- |
| `schema` | string / 是 | 固定 `fons.web-contributions/v1` |
| `styles` | string[] / 是 | 有序 CSS 相对路径；允许空数组 |
| `shared_runtime` | object / 是 | `react`、`react_dom`、`web_sdk` 三个精确版本字符串，禁止 `*`、范围和缺省 |
| `api_contracts` | object / 是 | 公开 API 契约 ID → 非空精确版本字符串数组；支持组合必须通过样例验证 |
| `component` | string / 是 | 该条贡献使用的组件导出键 |
| `props_schema` | object / 是 | 组件输入的 JSON Schema |

贡献 `id` 在插件内唯一，Host 使用 `(plugin_id, contribution_id)` 定位。公共 `contract.id` 是 Application 注册的稳定插槽 ID，`contract.version` 是其精确契约版本；公共 `entry` 是制品内相对 `.js` 入口。`component` 对应入口导出的组件键，使用 `[A-Za-z_][A-Za-z0-9_]*` 且不超过 128 ASCII 字节，不得指定宿主 DOM 选择器或覆盖任意路由。`props_schema` 使用插件设计规定的 Draft 2020-12 子集；不接受从网络自动加载 `$ref`。Application 的插槽契约同样有 schema，两者在安装/激活时核对，不兼容则拒绝相应激活。同一 release 的所有 React 贡献必须声明相同 shared_runtime；多个贡献可以复用同一 entry，入口按 release/generation 共享，挂载资源按 §4 归属。

可解析字段定义见 [Web 贡献 Schema](../contracts/web-contribution.schema.json)，根 schema 校验 `contributions[].ui`，`$defs.uiManifest` 校验 Host 输出。`props_schema` 支持 `$schema`、本地 `$defs/$ref`、title/description、type、const/enum、properties/required/additionalProperties、items/minItems/maxItems/uniqueItems、minLength/maxLength/pattern、minimum/maximum/exclusiveMinimum/exclusiveMaximum；其他关键字拒绝。`$ref` 只允许 `#/$defs/<name>`，相对于 props_schema 自身根解析；必须存在目标，禁止形成递归循环。验证器检查正则语法、引用、min/max 的有效顺序和实例字节/深度预算。Schema 附件能检查字段形状，不能代替这些语义检查；配置默认值不由此 schema 自动注入。

`api_contracts` 只是兼容声明，不授予调用能力。制品声明的 API 必须能被当前应用提供，并且当前用户仍需通过每次请求的权限检查。未使用 Web 的 `nativeGo` 或 Wasm 制品不需要 Web 字段。组合制品可以有多个 kind，各 kind 分别检查；后端未就绪时不得发布声称完整可用的全栈贡献。

### 2.2 Host 输出的运行清单

`GET /api/fons/v1/ui/manifest` 返回当前调用者可见的贡献清单，响应类型固定为 `fons.ui-manifest/v1`：

| 字段 | 类型 | 语义 |
| --- | --- | --- |
| `schema` | string | 固定 `fons.ui-manifest/v1` |
| `application_id` | string | 当前 Application 标识 |
| `manifest_revision` | string | 整份可见清单的不可解释版本；变化时必须改变，不用于整数比较 |
| `api_contracts` | object | 当前应用契约 ID → 精确版本 |
| `shared_runtime` | object | `versions` 为 react/react_dom/web_sdk 精确版本元组；`imports` 为 §3 六个共享 specifier → 不可变 ESM URL；整个页面唯一 |
| `plugins` | object[] | 仅包含已通过兼容核对、允许当前用户展示且后端依赖已就绪的项 |
| `plugins[].plugin_id` | string | 安装身份；不作为权限依据 |
| `plugins[].release` | string | 完整制品摘要，格式沿用插件设计 |
| `plugins[].generation` | string | Host 本次激活身份；不能仅用 release 代替 |
| `plugins[].contributions` | object[] | 经插槽核对的条目：`id`、`contract`、`binding_id`、`binding_revision`、`component`、`props_schema`、`entry_url`、`style_urls`；binding_revision 为对象内正整数的十进制字符串；URL 由 Host 根据已校验的制品路径生成；不包含秘密配置或完整 grant |

清单以 `Cache-Control: private, no-cache` 和与当前授权可见内容关联的 ETag 返回。每次条件请求仍先执行身份与授权；不能因命中 ETag 绕过权限检查。客户端不得把一个身份取得的清单共享给另一个身份。首次清单不存在或不可用时展示明确错误，不用本地旧清单伪造当前可用能力。

静态资源 URL 形如 `/assets/plugins/{release}/{path}`，release 指向不可变内容。其长期缓存要求资源只含可公开的代码、样式和静态素材，不能含凭据、用户数据或私有配置；需要保护的资源必须单独鉴权并采用私有缓存，不能套用公开 immutable 缓存策略。生成 URL 时不接受客户端覆盖 origin 或绝对路径。

Host 在发送任何资源响应头/字节前，必须核对制品清单中的 size 和 SHA-256，并发送同一份已校验的字节；可使用有界缓冲或具有等效保证的可信只读不可变内容存储。不能先 hash 文件再重新打开一个可被替换的路径，也不能边发送可执行字节边等摘要最终结果。超出可用验证预算则明确拒绝服务。损坏资源返回失败、记录脱敏诊断，并使相关贡献不可用；不得用相同 URL 回退到别的 release。

独立静态服务/CDN 必须承担相同的发布校验与不可变内容责任。内容寻址 URL 本身不使浏览器验证完整 ESM 依赖图；首版信任通过 TLS 配置的静态分发来源及浏览器缓存。任意浏览器缓存篡改、恶意 CDN 或本机 JavaScript 执行环境被控制不属于此完整性保证；不能把对 Host 制品损坏的拒绝声称为通用浏览器模块 SRI。

## 3. 共享运行时与加载协议（W03）

首版一个页面选择一个精确共享运行时版本元组。UI 制品声明的元组必须与页面元组一致；`requires.web_sdk`、`requires.react` 还须通过插件管理器的范围检查。公共范围是候选筛选条件，精确元组是本 UI 构建被验证的实例条件，二者都须满足。精确版本要求使首版无需实现任意依赖范围求解器；扩大兼容范围须新增已验证组合和兼容规则，不能只放宽字符串比较。

Host 在执行任何 UI 入口前生成 import map，至少绑定：

```text
react
react/jsx-runtime
react/jsx-dev-runtime
react-dom
react-dom/client
@fons/web
```

所有被准许的共享包子路径必须显式映射到同一发行元组；未知子路径在安装/激活检查时拒绝。插件不得把这些包打入自己的 bundle，或通过绝对 URL、私有别名、动态拼接导入另一个 React/Web SDK 实例。构建清单需要记录完整模块依赖和分块，检查器据此检查 external 和来源；审查构建信息与真实双插件运行测试共同验证，不能声称仅扫描字符串就能证明任意 JavaScript 没有私藏运行时。

宿主通过 `@fons/web` 提供路由和主题上下文，插件使用共享钩子。锁定的工作区只接收单层本地 TypeScript 模块和六个共享入口的静态导入。新增第三方依赖需要另行审核构建与许可策略。

先取清单、检查版本元组、安装导入映射，再加载页面外壳。各槽位先创建唯一作用域，再取得样式并加载选定入口。检查具名导出、激活并校验返回的组件，然后挂载。可选槽位失败时其他符合条件的贡献仍可用。

页面运行过程中不修改 import map 来替换 React。需要更换共享版本时，新清单要求整页刷新；未完成新加载前不得把旧组件标为运行在新 generation。一次页面内已执行的 ESM 无可靠通用卸载机制，停用能停止挂载与可管理活动；代码完全移出页面需刷新。

## 4. UI SDK 与资源作用域（W04）

以下节选遵循[锁定的 TypeScript 契约](../../sdk/web/index.d.ts)。完整客户端、钩子和生命周期行为见 [Web SDK v1](../web-v1.zh-CN.md)。

```ts
type UIIdentity = Readonly<{
  pluginId: string; release: string; generation: string;
  contributionId: string; bindingId: string;
  bindingRevision: string; mountId: string;
}>;

type UIScope = {
  readonly signal: AbortSignal;
  onDispose(cleanup: () => void | Promise<void>): () => void;
};

type UIPluginContext = Readonly<{
  identity: UIIdentity;
  scope: UIScope;
  api: ApplicationAPI;
}>;

type UIPlugin = {
  components: Record<string, React.ComponentType<{ value: unknown }>>;
};

// entry 模块必须具名导出此函数；不在 import 顶层启动业务轮询。
export function activate(context: UIPluginContext): Promise<UIPlugin>;
```

组件的 `value` 在挂载前按对应 `props_schema` 校验；具体应用可生成更窄类型，运行边界仍需校验。entry ESM 按 URL 缓存，但每个贡献挂载各调用一次 activate 并获得独立 scope；插件不能把某次 scope 缓存在模块全局供后续挂载使用。`mountId` 为浏览器一次挂载的本地唯一身份，不传回服务端充当认证。Host 的 release/generation 与本地 mountId 共同防止前次挂载的异步响应污染当前视图。

宿主拥有 React root、路由和插槽挂载点；插件返回组件，不能接管宿主 root。事件监听器、计时器、请求、订阅和样式引用均属于挂载 scope。停用/切换时先使 scope 失效并中止请求，卸载组件，再按逆登记顺序清理资源；重复清理须幂等，单个 cleanup 失败不能阻止其余资源释放。清理 deadline 到期时标记当前页面需刷新，不声称已强制终止任意 JavaScript。

API 客户端在发送、接收及更新查询状态时核对完整 UIIdentity。已失效 scope 的响应不得写入新视图，即使请求在服务端已经成功。请求 abort 只能中止等待或请求取消，不证明业务命令回滚；命令结果按 operation_id 核对。

CSS 默认使用插件 ID 命名空间或构建模块化类名。资源引用计数归 scope 管理；释放后可移除引用节点。CSS 命名不是安全隔离，同页面可信 JavaScript 也不构成插件间权限隔离。首版不支持不可信 UI 沙箱。

## 5. 业务 HTTP 接口与错误（W05）

### 5.1 路径与公共编码

此路径空间由可选 HTTP 模块保留，Application 注册具名命令和查询。ID 使用 owner 限定名称，不能直接映射为任意 SQL 或表名。

| 方法 / 路径 | 用途 |
| --- | --- |
| `POST /api/fons/v1/queries/{query_id}` | 受保护的结构化查询；无业务写入 |
| `POST /api/fons/v1/commands/{command_id}` | 提交业务命令 |
| `GET /api/fons/v1/commands/{command_id}/idempotency-window` | 取得该命令当前幂等窗口及服务端时间，用于首次生成 operation_id |
| `GET /api/fons/v1/commands/{command_id}/operations/{operation_id}` | 按当前权限读取该命令的原子回执/核对状态 |
| `POST /api/fons/v1/query-sessions` | 创建有界失效订阅并读取初始快照 |
| `GET /api/fons/v1/query-sessions/{session_id}/events` | 按游标读取 SSE 失效通知 |
| `DELETE /api/fons/v1/query-sessions/{session_id}` | 释放订阅；重复释放成功且不泄漏他人 session 状态 |

请求/响应采用 UTF-8 JSON。未知字段和重复 JSON 键拒绝；`null` 仅在具体 schema 允许时合法，字段缺失与 null 分开处理。时间使用 UTC RFC 3339 字符串；int64/revision 使用规范十进制字符串，字节使用标准 base64。业务字段由命令/查询版本的 schema 定义；HTTP 层不能替应用猜测默认值。请求大小、响应大小、页大小、排队长度与 deadline 在配置中必须为有限正值。

查询体包含 `contract_version`、`input`，分页查询另含 `page_size` 与可选 `page_token`。响应为 `{request_id, contract_version, data, next_page_token?}`；token 是不透明、带查询/排序/身份作用域关联的值，不是权限凭据。跨页一致性由查询明确为 snapshot 或 current；current 模式不能宣称分页期间没有重复或遗漏。

命令体包含 `operation_id`、`contract_version`、`expected_bindings` 和 `input`。`expected_bindings` 为该命令注册声明所需的 binding ID → revision，缺少必需项或混入不相关项拒绝；若命令无绑定依赖则为 `{}`。服务端从当前运行图选择真正的提供者和版本，客户端只能提出前置条件，不能选取旧插件继续执行。命令声明有记录 CAS 时，其 expected revision 在 input schema 中明确为必需字段。

命令成功只在权威源确认提交后返回 HTTP 200 与 `{request_id, operation_id, status:"succeeded", result}`。已持久接受的异步业务操作可返回 HTTP 202 和 `status:"accepted"`，但必须显式声明使用任务模块，返回 receipt/status 查询入口，不能把尚未登记的内存工作报为 accepted。管理安装操作采用管理通道协议，不借用业务接口绕过管理权限。

`operation_id` 的去重作用域、输入摘要和保留期遵守内核回执契约。同一 ID、相同输入先校验当前读取权限再返回既有结果；同一 ID 不同输入返回冲突。超时或断网后重试必须使用原 ID 和同一输入，先查询回执；不得自动创建新 ID。

首次生成业务命令 ID 前，SDK 调用幂等窗口接口。该接口经过当前身份与命令访问策略检查，返回 `{request_id, contract_version, window_epoch, now_ms, retry_window_ms, retired_before_ms}`，使用 `Cache-Control: no-store`；`now_ms`、`retry_window_ms`、`retired_before_ms` 均为规范十进制毫秒字符串，分别为服务端当前时间、重试窗口长度和已清理窗口边界。窗口属于命令及其源，不能在不同 command/source 间复用。它是公开的去重元数据，不是业务授权凭据。

SDK 使用返回的 window_epoch 和 now_ms，加上本次新生成的 128 位安全随机 nonce，按内核格式 `window_epoch.issued_at_ms.nonce` 构造 ID；当前格式分别为 32 位小写十六进制、13 位十进制毫秒和 32 位小写十六进制，总长 79 字符。客户端不得猜测 window_epoch 或使用浏览器本地时间替代服务端时间。ID 与首次规范化请求一起保存到该未决命令状态。重试、刷新、身份重新验证和结果核对保持原 ID/原时间/原摘要，不能通过刷新窗口把旧操作包装成新操作；超出重试期或恢复导致窗口换代时遵循内核冲突/核对规则，由业务明确决定后续动作。

已有的纯 `fons_web` SQLite 工作区仅允许记录命令事务[复用 SQL 语句](../notes/implemented/architecture/2026-12-25-web-sqlite-writer.zh-CN.md)。读取优先使用 3 个连接。第 4 个连接负责串行写入，空闲时也可供读取。只有该连接可保存 SQL，最多 8 条，每条不超过 1,024 字节。所有读事务均启用只读保护。游标未关闭时，对应语句仍被占用，额外查询走常规驱动路径。回滚会清除这些语句，驱动在连接关闭前将其释放。结果、授权、参数、会话和事务均不复用。重启后回执查询与命令重试仍经过同一授权流程。

### 5.2 错误信封

```json
{
  "request_id": "request-opaque-id",
  "operation_id": "operation-opaque-id",
  "error": {
    "code": "COMMIT_UNKNOWN",
    "message": "提交结果尚待核对",
    "retry": "reconcile",
    "retryable": false,
    "action": "reconcile"
  }
}
```

`operation_id` 在尚未形成命令身份时省略。`retry` 使用公共四值 `never | after-change | same-operation | reconcile`，是重试语义的权威字段。`retryable` 仅为兼容便捷字段，只在 retry 为 same-operation 且允许当前自动重试时为 true。`action` 固定枚举 `none | authenticate | refresh | requery | reconcile | retry_same_operation`，仅辅助页面恢复，不能覆盖 retry。可选 details 只能包含契约明确允许的非敏感字段，不能返回 SQL、secret、堆栈或不属于调用者的对象信息。错误文字可翻译，不能代替机器字段。

| code | HTTP | SDK 行为 |
| --- | --- | --- |
| `INVALID_ARGUMENT` | 400 | 显示字段级错误，不自动重试 |
| `UNAUTHENTICATED` | 401 | 清空当前身份缓存，执行应用身份流程 |
| `FORBIDDEN` | 403 | 停止该作用域访问；不降级 public |
| `NOT_FOUND` | 404 | 不透露对象是否存在但不可见 |
| `CONFLICT` | 409 | 重新查询并由业务决定是否产生新命令 |
| `STALE_PLAN` | 409 | 重新取得清单/快照；不给旧计划改版本后重投 |
| `UNSUPPORTED_VERSION` | 409 | 提示刷新或升级，拒绝兼容性猜测 |
| `RESOURCE_EXHAUSTED` | 429 | 按明确限额与可选 Retry-After 有界退避 |
| `NOT_READY`、`DEPENDENCY_BLOCKED`、`OWNERSHIP_LOST` | 503 | 报能力未就绪，保留未决命令 ID |
| `DEADLINE_EXCEEDED` | 504 | 仅在已知未提交时报告；提交结果不明改报 COMMIT_UNKNOWN |
| `COMMIT_UNKNOWN` | 503 | `retryable=false`、`action=reconcile`；查询原 ID，不据状态码重放新命令 |
| `INTERNAL` | 500 | 返回 request_id；如果提交可能已发生，必须用 COMMIT_UNKNOWN |

`retryable=true` 仅表示服务端已经确认该次尝试没有产生未决副作用且契约允许同 ID 重试；不能由 HTTP 状态码推断。SDK 默认不自动重放变更请求。JSON 解析前的代理/网络错误同样可能使提交结果不明，客户端按原 operation_id 核对，不能把未收到错误信封当作未提交证据。

### 5.3 身份、缓存与浏览器保护

入口建立 Host InvocationContext，查询字段过滤、命令及回执访问都按当前身份/资源策略执行。`plugin_id`、release、generation 只用于兼容和诊断；伪造它们不能增加业务权限。无账户应用仍须显式选择 public 或部署能力入口，不自动开放管理操作。

Cookie 会话启用 SameSite 策略、CSRF 校验和配置过的 Origin 检查；CORS 仅允许明确来源，不把来源检查当作身份验证。受保护请求不把凭据放 URL，代理转发头仅信任配置的代理。SSE 使用受控同源 cookie 或支持请求头的 fetch streaming 客户端，不在 URL 查询参数携带 bearer token。

客户端查询缓存键至少包含 Application、当前认证会话的本地隔离标识、query ID、contract_version、规范化参数和所依赖绑定版本。退出、身份切换、授权失效或清单不兼容时取消相关请求/订阅并清除缓存；不能让不同用户共用持久缓存。浏览器缓存不是授权凭据，服务端每次仍检查。首版默认不离线持久化受保护业务结果，应用启用时另行声明保留与注销清理规则。

## 6. 失效订阅与快照衔接（W06）

首版 SSE 只发布已提交状态的“需要重查”通知，不把事件投递当作业务事实存储，也不承诺客户端收到每个中间状态。快照与订阅使用同一 query ID、参数、契约和身份范围。

创建请求为 `{query_id, contract_version, input}`。Host 处理顺序固定为：

1. 校验身份、查询版本、资源范围和可订阅能力；创建只属于本次认证会话的 session，进入 `initializing`。
2. 在通知协调器中登记该 session，分配 `stream_id` 和起始序号 `b`，开始缓冲所有与该查询有关的后续已提交失效；随后读取授权快照，不能先查后注册。
3. 快照读取完成后再次核对身份及相关版本。缓冲未溢出且仍有权限时返回 `{session_id, stream_id, cursor:b, snapshot, expires_at}`，进入 `ready`。cursor 是注册时位置，不是快照返回时的最新事件位置；否则会遗漏查询过程中变化。
4. 客户端用 cursor 连接事件流，重放所有 `seq>b` 通知，然后持续接收。某条变化已包含在 snapshot 中也允许再次失效；重复查询比遗漏更新安全。

序号为 session 内严格递增的十进制字符串，cursor 是 Host 生成的不透明 `(stream_id, seq)` 编码；客户端不能比较不同 stream_id。GET 请求携带 `Last-Event-ID`，首连使用创建响应的 cursor。每次订阅/重连校验当前身份与 session 归属；session_id 与 cursor 不能授予数据读取权。

SSE 事件契约：

| event | data 字段 | 行为 |
| --- | --- | --- |
| `invalidate` | `query_id`、`reason` | id 为新 cursor；将缓存标为 stale，并合并触发重查 |
| `reset` | `reason` | 原 cursor 作废，关闭原 session，创建新 session/快照 |
| `revoked` | 稳定错误 code | 丢弃该 scope 数据并释放连接，不自动重订阅 |

`reason` 为固定枚举：invalidate 使用 `committed_change | binding_changed`；reset 使用 `history_lost | overflow | host_restarted | session_expired | contract_changed`。事件不携带业务记录或敏感对象 ID；需要数据必须重新调用授权查询。心跳采用 SSE 注释，不推进业务序号。

Host 重启、缓冲溢出、过期、契约变化、找不到历史 cursor 均使原 session 失效；客户端收到 reset 后重新建立整个协议。连接未建立时以 HTTP 409 和 `action=requery` 返回同样含义。超时导致快照或登记失败时释放 session，不留下无限等待者。失效通知允许合并，但合并不能静默吞掉“至少需要重新查询一次”的状态；无法保证时必须 reset。

已提交变更至通知之间的故障不能造成永久静默：Host 进程中断会使所有 stream_id 失效；可恢复通知源使用持久水位，发布器失联或落后超过声明窗口时将相关 session reset 并标记能力未就绪。外部 writer 只有提供可核对的提交水位/变化源才进入该查询的实时保证；否则明确退化为手动/定时重查，不宣称无遗漏订阅。

授权在每次发送通知和重连时重新核对。授权变化通知与 gate 协调后，旧 session 不得继续投递，释放缓冲；未能核对授权时停止投递。已经抵达浏览器的数据无法撤回。查询响应的异步竞态由请求序号和 UIIdentity 共同处理：只接收当前 scope 最新请求结果，旧结果不得覆盖新快照。

分配会话前先预留容量，耗尽时报 RESOURCE_EXHAUSTED。F2b 的全局上限为 64 个会话，每个身份 8 个。每个会话保留 32 条定长失效提示。初始化 5 秒、首次连接 10 秒、断开空闲 60 秒，总寿命 10 分钟。[限制](../../tests/f2/budget.json)独立于浏览器自身的期限。

## 7. 安装、激活、更新与恢复（W07）

持久事实复用制品 release、激活、binding、grant 与管理操作记录；Web 不另建一套互相冲突的安装状态。浏览器挂载状态仅为诊断，不能写成 Host 已恢复实例的证据。

| 步骤 | 必须条件 / 持久结果 | 失败后的状态 |
| --- | --- | --- |
| 安装 | 按插件协议校验路径、完整性、来源和不可变发布，再登记 release | 文件已发布但 DB 未引用时可成为待回收孤立制品；无有效制品不登记成功 |
| 准备激活 | 验证入口/资源存在、插槽、API、共享版本及后端依赖 | 保留旧有效绑定，记录候选 failed/blocked |
| 提交选择 | 通过管理 CAS 与 gate 提交目标 binding/release，生成新 generation | 结果不明保持 pending-reconcile，不同时宣称旧新均为当前 |
| 发布清单 | 运行图已安装后生成新 manifest_revision；通知已有页面失效 | 旧页继续使用旧资源，但变更请求仍独立核对当前契约与绑定 |
| 页面切换 | 清理旧 scope，按新清单加载；共享运行时变更必须刷新 | 局部 UI 错误显示可诊断状态；不回滚已经提交的数据迁移 |
| 停用 | 关闭该能力新准入，完成要求的排空，提交停用并移出当前清单 | 旧页不得继续新命令；客户端失效/刷新，无强制撤回已交付代码保证 |
| 重启恢复 | Host 取得新所有权后核对 release/迁移/依赖并重建运行图 | 缺资源或版本不兼容时 blocked，不把历史 ready 当作恢复完成 |

旧制品引用包括当前/候选激活、允许回退的版本和兼容保留窗口。清理时不得删除这些引用；未知提交期间相关 release 同样保留。保留窗口结束后旧页面可能无法再次取到旧 chunk，必须得到明确刷新路径，不能把同一旧 URL 改指向新字节。代码回退仅在数据 schema 和 API 仍兼容时允许；版本选择不能掩盖迁移不可逆。

## 8. 验收映射（W08）

A08 同时覆盖 A04、A05、A07 和部分 A12。[原生验收](../f2-acceptance.zh-CN.md)使用真实浏览器和独立项目构建。发行矩阵需要单独证据。

| 场景 | 触发 / 判定 |
| --- | --- |
| 共享 runtime | 宿主提供 context 值，插件 A 修改，插件 B 与宿主同步观察；hooks 不报重复 React 错误。把插件 B 打入私有 React 或声明不同版本，安装/激活必须拒绝 |
| 旧页提交 | 页面持有绑定 r1，Host 切到 r2；旧页变更请求必须冲突/刷新，业务状态不被旧规则改变；读取按声明兼容范围判断 |
| 快照衔接 | 在 session 登记后、快照读前及快照返回前分别提交变更；返回后均能通过初始快照或通知后重查看到最终状态，无永久遗漏 |
| 重连与溢出 | 断流后保留期内重放；丢失历史、缓冲溢出、Host 重启均 reset；客户端取得新快照，不沿用旧 cursor 伪报同步完成 |
| 授权与身份切换 | A 的缓存/订阅建立后切换 B；B 不读取 A 缓存，A 订阅停止；伪造 plugin_id 或 session_id 无权限提升 |
| 卸载竞态 | 在请求返回前卸载/替换同贡献；旧响应不写入新视图，scope 的定时器、监听器和订阅回收；已提交命令仍可按原 ID 授权核对 |
| 资源缺失与缓存 | 清单重校验；不可变 URL 字节不变；删除候选必要资源后禁止激活；旧 chunk 过期时给出刷新行为，无错误版本混用 |
| 未知提交 | 服务端提交后中断响应；SDK 不生成新 ID 自动重放，按原 ID 核对得到唯一业务效果与回执 |
| headless | 关闭 Web 后上述服务、缓存、订阅资源不创建；内核业务流程照常运行 |

## 9. 兼容性决定与剩余范围

| 编号 | 工作区决定 | 验证和剩余边界 |
| --- | --- | --- |
| W-OPEN-01 | Go 1.26.0、React 和 React DOM 19.3.1、SDK 1.0.0、esbuild 0.28.2 | [兼容锁](../../tests/f2/web-v1.json)覆盖六个入口与两个独立插件。实测 Chromium 154 和 Chrome 159，未指定通用最低浏览器版本。 |
| W-OPEN-02 | Go 严格 JSON、固定记录结构、类型化钩子和运行时记录检查 | 离线 Draft 2020-12 验证、反例与独立严格 TS 构建。任意 Schema 和类型生成未纳入。 |
| W-OPEN-03 | 请求 64 KiB、回复 256 KiB、清理 2 秒，制品安装或换下后至少保留 24 小时 | 每个组合预热一次，测量 24 次外部提交。两个视图均显示结果需满足 P95 ≤ 2 秒、最大 ≤ 5 秒。持续 A12 和广域网负载待验。 |
| W-OPEN-04 | 唯一的记录查询只监听经宿主完成的写入。游标仅限单个订阅。 | 提交后失效，提交不明时重置，改绑后要求刷新，重启后身份失效。外部 SQL 写入没有经验证的变更源。 |

这些项由架构负责人更新设计，实施团队提供原型与测量证据，测试团队按独立预期复核。确定的安全与兼容约束不能因某项仍未验证而自动降级；设计变更同步清单、SDK 契约和受影响验收项。

设计附件的 [合法实例](../contracts/examples/web-contribution.valid.json) 应通过根 schema；[非法实例](../contracts/examples/web-contribution.invalid.json) 同时含非精确 React 版本与远程 props `$ref`，必须拒绝。实例版本号仅用于协议样例，不是候选依赖选择或已验证兼容组合。满足 schema 但共享版本与页面不匹配、entry 缺失、插槽契约不兼容的制品仍须拒绝激活。
