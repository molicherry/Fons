# Web SDK v1 compatibility baseline

English | [简体中文](web-v1.zh-CN.md)

The freeze covers `@fons/web` 1.0.0 for the [workspace](f2-workspace.md). Its [TypeScript declarations](../sdk/web/index.d.ts), [runtime implementation](../sdk/web/index.js), [builder](../sdk/web/build.mjs), [plugin envelope](contracts/plugin-manifest.schema.json) and [UI schema](contracts/web-contribution.schema.json) are pinned by [web-v1.json](../tests/f2/web-v1.json). The [acceptance record](f2-acceptance.md) names the native builds. This is a source package in the repository. No public registry or general Go SDK release is implied.

## Build and install a contribution

Copy the [editor](../examples/web/editor) or [inspector](../examples/web/inspector) project. Keep its own package lock, .npmrc and the local SDK dependency path. The three projects install independently with `npm ci --ignore-scripts`. `npm run build` checks strict TypeScript 5.9.3 and runs esbuild 0.28.2 plus es-module-lexer 3.0.6 on Node 24. There is no Node server. Ship the directory named in `dist/pin.json`. See [installation and rollback](f2-workspace.md) for the Host commands.

Use `fons.plugin/v1` with kind `react`, one `entry.js` and a `fons.web-contributions/v1` object per slot. `requires` gives inclusive minimum and exclusive maximum versions. Each contribution pins the exact current runtime and API set. A slot appears at most once. This profile accepts exactly the record schema in [the example](../examples/web/editor/plugin.json), a closed object with one required `recordId` matching `^[a-z][a-z0-9-]{0,39}$`. The Host compares its canonical structure before activation. The shell validates the only dynamic field and constructs a fresh frozen object before rendering. Extra keys, duplicate JSON members, references and different schemas fail closed.

| Slot / version | API declarations, each with the single version `1.0.0` | Visibility |
| --- | --- | --- |
| `workspace.editor` 1.0.0 | `example.workspace.get` and `example.transform.put` | editor |
| `workspace.inspector` 1.0.0 | `example.workspace.get` | editor, reader |

Host API 1.0.0 fixes React and React DOM at 19.3.1 and SDK at 1.0.0. The shell loads one import map before any ESM. The permitted entries are `react`, `react/jsx-runtime`, `react/jsx-dev-runtime`, `react-dom`, `react-dom/client` and `@fons/web`. Plugin sources are flat TS/TSX modules with static imports. The builder externalizes the six entries. The Host checks the source graph, emitted entry imports and JavaScript syntax. The shell checks the actual named `activate` export and component key. A different runtime needs a full page reload and compatibility verification.

## Mount and release

The entry below can replace the inspector template's `index.tsx`. Match the component name in its manifest. The shell owns ReactDOM, routing and the shared context. Use `useTheme` and `useRoute` inside React components. Avoid work at module import and shared mutable state across mounts.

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

Each activation receives immutable identity fields `pluginId`, `release`, `generation`, `contributionId`, `bindingId`, `bindingRevision` and `mountId`. They identify a mount and convey no privileges. `scope.signal` aborts before cleanup. `scope.onDispose(fn)` registers a callback and returns a detach function. Cleanup starts in reverse order, waits up to two seconds in total and reports failure even if other callbacks succeed. An activation has five seconds. Late results cannot update another mount. Keep CSS names scoped. The Host reference-counts stylesheet links and refuses nested asset references. Only trusted code can share the page. Third-party JavaScript is not sandboxed.

## Requests and recovery

The API base is `/api/fons/v1/` on the exact `127.0.0.1` origin. Use the issued bearer token for a local client. Set Origin on all non-GET requests. Browser login exchanges a bearer at `POST session` for a path-scoped HttpOnly SameSite=Strict cookie. The shell obtains `X-Fons-Session` from the manifest and echoes it with protected calls. `DELETE session` revokes the credential. Cookie names include the port, but cookies are not isolated by TCP port. Use a trusted local machine and trusted loopback services. Keep this reference profile off public networks.

| Call | HTTP under the API base | Contract |
| --- | --- | --- |
| Shell | `GET ui/manifest` | `fons.ui-manifest/v1`. Use private revalidation with ETag and `If-None-Match`. |
| `api.query` | `POST queries/example.workspace.get` | `contract_version` and `input.record_id` return `data` with `record_id`, `text` and decimal `revision`. |
| `api.command` | `GET commands/example.transform.put/idempotency-window` then `POST commands/example.transform.put` | Send `contract_version`, `operation_id`, `expected_bindings` and `input`. Read `status` and `result`. |
| `api.reconcile` | `GET commands/example.transform.put/operations/{operation_id}` | Resolve the original operation under current authority. |
| `api.watch` | `POST query-sessions` | `query_id`, `contract_version`, `input`. Returns `session_id`, `stream_id`, `cursor`, `snapshot` and `expires_at`. |
| Subscription | `GET query-sessions/{session_id}/events` | SSE with `Last-Event-ID`. Only `invalidate`, `reset` and `revoked` events. |
| Release | `DELETE query-sessions/{session_id}` | The optional random `X-Fons-Reservation` sent at creation also allows `DELETE query-sessions` before the session ID arrives. |

Use UTF-8 JSON objects. The request limit is 65,536 bytes and the API response limit 262,144 bytes. Each nonstreaming operation has five seconds. Failures include `request_id`, validated `operation_id` when known, and `error` containing `code`, `message`, `action`, `retry` and `retryable`. Handle `APIError.code`, never parse a translated message. Version or binding failures require refresh. A revision conflict requires requery and a user decision. Loss of identity stops delivery. Readers can query deployment records and visible receipts. Only editors can write.

A save supplies `record_id`, `expected_revision` and `text`. The client takes the window epoch and issue time from the server, adds 128 random bits, and captures its `workspace.editor` revision. A missing command reply leaves one pending request per application, tab session and command in sessionStorage. `pending` reports it and `pendingRequest` returns a copy for review. `reconcile(id)` only looks up the original operation. `reconcile(id,true)` may retry identical bytes after an authoritative miss for that ID. If the old binding already drained and a newer revision is visible, that miss releases the stale request without sending it. The editor preserves a reviewable draft. Reauthorization clears the previous identity's inputs. A tab storage entry is no substitute for a durable receipt.

Register before reading the snapshot. Requery after a committed change. Advance the cursor only after accepting the refreshed result. Coalesce only matching reads still in flight, up to 16 per scope. The reference client times out stream setup after 5 seconds and stalled reads after 25 seconds. Reconnect from the last confirmed cursor with bounded backoff. Overflow, expiry or missing history requires a new snapshot. The Host keeps 32 notifications per subscription, allows 8 subscriptions per identity and 64 total. Unclaimed sessions expire after 10 seconds, detached sessions after one minute and all sessions after ten minutes. The Host sends heartbeats every ten seconds. Live updates cover writes routed through this Host. External database writers have no change feed here.

## Updating the baseline

A changed schema, SDK or example digest is a review event. Preserve previous examples, test both old and new pages, document compatibility and use a new version for breaking changes. Rebuild all three locked projects and run `npm run verify:f2` and the Windows job before accepting a new lock. Static bytes are public and immutable by URL. The Host checks the supplied digest before delivery. Browser ESM loading does not provide generic publisher verification.
