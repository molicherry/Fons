# Web SDK v1 兼容基线

[English](web-v1.md) | 简体中文

冻结范围为[工作区](f2-workspace.zh-CN.md)使用的 `@fons/web` 1.0.0。[web-v1.json](../tests/f2/web-v1.json) 锁定[类型声明](../sdk/web/index.d.ts)、[运行实现](../sdk/web/index.js)、[构建器](../sdk/web/build.mjs)、[插件信封](contracts/plugin-manifest.schema.json)和 [UI Schema](contracts/web-contribution.schema.json)。[验收记录](f2-acceptance.zh-CN.md) 列出实际运行版本。SDK 以仓库内源包交付，尚未发布到公共包仓库，通用 Go SDK 也未发布。

## 构建并安装贡献

从[编辑器](../examples/web/editor)或[检查器](../examples/web/inspector)项目复制模板。保留独立的包锁、.npmrc 和 SDK 本地路径。三个项目分别用 `npm ci --ignore-scripts` 安装。`npm run build` 执行 TypeScript 5.9.3 严格检查，并在 Node 24 上使用 esbuild 0.28.2 与 es-module-lexer 3.0.6 构建。运行时不需要 Node 服务。分发 `dist/pin.json` 指定的目录。宿主命令见[安装与回退](f2-workspace.zh-CN.md)。

使用 `fons.plugin/v1`，种类为 `react`，只有一个 `entry.js`。每个槽位使用一个 `fons.web-contributions/v1` 对象。`requires` 的下界包含、上界排除。每个贡献固定当前运行时和 API 的精确版本集合。每个槽位最多出现一次。此组合只接受[示例](../examples/web/editor/plugin.json)的记录结构，即仅含必填 `recordId` 且匹配 `^[a-z][a-z0-9-]{0,39}$` 的封闭对象。宿主启用前对照规范化结构，外壳在渲染前检查唯一动态字段并构造冻结对象。多余字段、重复 JSON 键、引用和不同结构都会被拒绝。

| 槽位 / 版本 | API 声明，每项只含版本 `1.0.0` | 可见角色 |
| --- | --- | --- |
| `workspace.editor` 1.0.0 | `example.workspace.get` 和 `example.transform.put` | editor |
| `workspace.inspector` 1.0.0 | `example.workspace.get` | editor、reader |

宿主 API 1.0.0 固定 React 与 React DOM 19.3.1、SDK 1.0.0。外壳在任何 ESM 之前加载唯一的导入映射。允许的入口为 `react`、`react/jsx-runtime`、`react/jsx-dev-runtime`、`react-dom`、`react-dom/client` 和 `@fons/web`。插件源码使用单层 TS/TSX 模块和静态导入。构建器将六个入口标为外部依赖。宿主检查源依赖图、产物导入和 JavaScript 语法。外壳检查实际的具名 `activate` 导出和组件键。运行时变化需要整页刷新并重新验证兼容性。

## 挂载与清理

下面的入口可替换检查器模板的 `index.tsx`。组件名称必须与清单一致。外壳负责 ReactDOM、路由和共享上下文。在 React 组件内调用 `useTheme` 与 `useRoute`。模块导入时不启动业务工作，挂载之间不共享可变状态。

```tsx
import {useEffect, useState} from 'react'
import {useRoute, useTheme, type Activate, type Connection} from '@fons/web'

export const activate: Activate = async ({api}) => {
  function Inspector() {
    const {recordId} = useRoute()
    const theme = useTheme()
    const [text, show] = useState('')
    const [state, status] = useState<Connection>('loading')
    useEffect(() => api.watch<{text: string}>(
      'example.workspace.get', {record_id: recordId}, data => show(data.text), status
    ), [recordId])
    return <output data-theme={theme}>{state === 'live' ? text : state}</output>
  }
  return {components: {Inspector}}
}
```

每次激活接收不可变的 `pluginId`、`release`、`generation`、`contributionId`、`bindingId`、`bindingRevision` 和 `mountId`。它们标识挂载，不授予权限。清理前先触发 `scope.signal`。`scope.onDispose(fn)` 注册回调并返回注销函数。清理按注册逆序启动，总期限两秒。单个失败也会报告。激活期限五秒。迟到的结果不能更新其他挂载。CSS 使用独立命名空间。宿主按引用计数管理样式链接并限制嵌套引用。页面只允许可信代码，第三方 JavaScript 没有沙箱。

## 请求与恢复

API 基址为当前 `127.0.0.1` 源下的 `/api/fons/v1/`。本机客户端使用签发的 Bearer 令牌。非 GET 请求携带 Origin。浏览器向 `POST session` 提交 Bearer，换取限定路径的 HttpOnly、SameSite=Strict Cookie。外壳从清单取得 `X-Fons-Session`，在受保护的请求中回传。`DELETE session` 撤销凭据。Cookie 名称包含端口，但浏览器不会按 TCP 端口隔离 Cookie。只在可信本机和可信回环服务上使用此示例，不向公网开放。

| 调用 | API 基址下的 HTTP 路径 | 契约 |
| --- | --- | --- |
| 外壳 | `GET ui/manifest` | `fons.ui-manifest/v1`。按用户私有缓存，使用 ETag 和 `If-None-Match` 重新验证。 |
| `api.query` | `POST queries/example.workspace.get` | 传入 `contract_version` 和 `input.record_id`。`data` 含 `record_id`、`text` 和十进制 `revision`。 |
| `api.command` | `GET commands/example.transform.put/idempotency-window` 后 `POST commands/example.transform.put` | 提交 `contract_version`、`operation_id`、`expected_bindings` 和 `input`，读取 `status` 和 `result`。 |
| `api.reconcile` | `GET commands/example.transform.put/operations/{operation_id}` | 在当前授权下核对原操作。 |
| `api.watch` | `POST query-sessions` | 提交 `query_id`、`contract_version`、`input`，返回 `session_id`、`stream_id`、`cursor`、`snapshot` 和 `expires_at`。 |
| 订阅 | `GET query-sessions/{session_id}/events` | SSE 携带 `Last-Event-ID`。仅发送 `invalidate`、`reset` 和 `revoked`。 |
| 释放 | `DELETE query-sessions/{session_id}` | 创建时可选随机 `X-Fons-Reservation`，会话 ID 到达前可用同一标识向 `DELETE query-sessions` 取消。 |

使用 UTF-8 JSON 对象。请求上限 65,536 字节，API 回复上限 262,144 字节。非流式操作期限五秒。失败信封含 `request_id`、已知且合法时的 `operation_id`，以及含 `code`、`message`、`action`、`retry` 和 `retryable` 的 `error`。按 `APIError.code` 处理，不解析翻译后的提示。版本或绑定失效需要刷新。修订冲突需要重查并由用户决定。身份失效停止投递。读者能查询部署内记录和可见回执，只有编辑者能写。

保存时提供 `record_id`、`expected_revision` 和 `text`。客户端从服务器获取窗口代次和签发时间，附加 128 位随机数并记录 `workspace.editor` 的绑定修订号。命令回复丢失时，按应用、标签页会话和命令在 sessionStorage 中保留一份未决请求。`pending` 返回是否未决，`pendingRequest` 返回可复核副本。`reconcile(id)` 只查询原编号。`reconcile(id,true)` 在权威存储确认该编号没有回执后，可重试相同请求。若旧绑定已排空且已看到更新修订，则解除旧请求且不再发送，编辑器保留可复核草稿。重新认证会清理旧身份的输入。标签页存储不能代替持久回执。

先注册再读取快照。收到已提交变更提示后重查，只在接受新结果后推进游标。仅合并相同且尚未完成的查询，每个作用域最多 16 个。参考客户端的流式建连期限五秒，停滞读取期限 25 秒。按有界退避从最后确认的游标重连。溢出、到期或历史缺失需要新快照。宿主为每个订阅保留 32 条通知，每个身份最多 8 个订阅，全局最多 64 个。未首次连接的会话十秒到期，断开后空闲一分钟到期，总寿命十分钟。宿主每十秒发送心跳。实时更新仅覆盖通过本宿主提交的写入，外部数据库写入没有变更源。

## 更新基线

Schema、SDK 或示例摘要改变需要复核。保留旧示例，测试新旧页面，记录兼容性，不兼容修改使用新版本。接受新锁文件前重新构建三个锁定项目，运行 `npm run verify:f2` 和 Windows 作业。静态资源公开，URL 对应的内容不可变。宿主发送前核对所提供的摘要。浏览器加载 ESM 不提供通用的发布者验证。
