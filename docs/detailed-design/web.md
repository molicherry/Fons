# Fons Web and UI Extension Detailed Design

English | [简体中文](web.zh-CN.md)

| Item | Content |
| --- | --- |
| Document ID | FONS-DD-WEB |
| Version / date | 0.2 / 2026-12-23 |
| Status | F2b implemented. [Web SDK v1](../web-v1.md) frozen for the verified workspace |
| Applicable stages | F0/F1 shared-runtime prototypes; F2b implementation; F3/F4 acceptance and release |
| Governing constraints | [Main design §7 and §9](../design.md#section-7), [architecture constraints](../architecture-constraints.md) AR05, AR09, AR10, AR12 |

The optional `fons_web` composition serves trusted same-page UI plugins, business requests and invalidation subscriptions. [Plugins](plugins.md) owns publication. [Core](core.md) governs commits, permissions and receipts. [Data and execution](data-execution.md) governs data-source fencing. [The workspace guide](../f2-workspace.md) gives the runnable subset. This document retains requirements for wider profiles.

## 1. Boundaries and module responsibilities (W01)

| Location | Responsibility | Authority it does not hold |
| --- | --- | --- |
| `internal/modules/webapi` | Loopback HTTP, request limits, session entry, command/query adaptation and SSE | Does not bypass authorized Host commits |
| `internal/plugin/react` | UI integrity and compatibility, selection, observations and versioned manifests | Browser loading conveys no authority |
| `sdk/web` | Stable DTOs, API clients, cancellation, error/version handling, UI contribution types | Holds no database credentials and creates no system identity |
| `web` | Page shell, route/slot registration, import map, plugin mounting and scope cleanup | Must not depend on plugin private implementations or automatically generate database CRUD |
| Application | Public query projections, commands, access policies, UI slots, business compatibility versions | Must not replace server authorization with hidden UI elements |

Disabling Web must not initialize contribution services, an SSE manager, or frontend background polling; the core and headless applications do not import React/the Web SDK. Building UI requires Node. The production Go Host serves static assets and APIs without starting a Node service. Remote plugin installation belongs to the management interface and is disabled by default; business APIs provide no general code-upload entry point.

## 2. Artifact declarations and runtime contribution manifest (W02)

### 2.1 Declarations in a UI artifact

Use the plugin design's `fons.plugin/v1` envelope. If `kinds` contains `react`, `requires.web_sdk` and `requires.react` are required. Each `contributions[]` entry with `kind=react` has the common `id`, `contract`, and `entry` fields plus the following `ui` object. Reject unknown fields, duplicate keys, duplicate contribution IDs, and incorrect types. The release is calculated from the artifact integrity index; a manifest cannot contain a self-referential digest.

| Field | Type / required | Constraints |
| --- | --- | --- |
| `schema` | string / yes | Fixed value `fons.web-contributions/v1` |
| `styles` | string[] / yes | Ordered relative CSS paths; an empty array is allowed |
| `shared_runtime` | object / yes | Exact version strings for `react`, `react_dom`, and `web_sdk`; no `*`, ranges, or omissions |
| `api_contracts` | object / yes | Public API contract ID → nonempty array of exact version strings; supported combinations must pass compatibility examples |
| `component` | string / yes | Component export key used by this contribution |
| `props_schema` | object / yes | JSON Schema for the component input |

A contribution `id` is unique within the plugin; the Host identifies it by `(plugin_id, contribution_id)`. The common `contract.id` is a stable slot ID registered by the Application, and `contract.version` is its exact contract version. The common `entry` is a relative `.js` entry path inside the artifact. `component` names a component key exported by the entry, matches `[A-Za-z_][A-Za-z0-9_]*`, and is at most 128 ASCII bytes. It must not specify Host DOM selectors or override arbitrary routes. `props_schema` uses the Draft 2020-12 subset defined in the plugin design; automatic network loading of `$ref` is not accepted. The Application slot contract also has a schema. Check both at installation/activation and reject incompatible activation. All React contributions in one release must declare the same shared_runtime. Multiple contributions may share one entry; entries are shared by release/generation, while mounted resources follow §4.

Parseable field definitions are provided in the [Web contribution Schema](../contracts/web-contribution.schema.json): the root schema validates `contributions[].ui`, and `$defs.uiManifest` validates Host output. `props_schema` supports `$schema`, local `$defs/$ref`, title/description, type, const/enum, properties/required/additionalProperties, items/minItems/maxItems/uniqueItems, minLength/maxLength/pattern, and minimum/maximum/exclusiveMinimum/exclusiveMaximum; reject other keywords. A `$ref` may only be `#/$defs/<name>`, resolved from the root of props_schema itself. Its target must exist and recursive cycles are prohibited. The validator checks regular-expression syntax, references, valid min/max ordering, and instance byte/depth budgets. The Schema attachment checks field shapes, not these semantic conditions; it does not automatically inject configuration defaults.

`api_contracts` declares compatibility and grants no calling capability. The current application must provide the declared APIs, and the current user still passes permission checks on every request. `nativeGo` or Wasm artifacts that do not use Web need no Web fields. Combined artifacts may have several kinds; check each independently. Do not publish a full-stack contribution as fully available while its backend is not ready.

### 2.2 Runtime manifest produced by the Host

`GET /api/fons/v1/ui/manifest` returns contributions visible to the current caller, with the fixed response type `fons.ui-manifest/v1`:

| Field | Type | Meaning |
| --- | --- | --- |
| `schema` | string | Fixed value `fons.ui-manifest/v1` |
| `application_id` | string | Current Application ID |
| `manifest_revision` | string | Opaque version of the complete visible manifest; must change with its contents and is not compared as an integer |
| `api_contracts` | object | Current application contract ID → exact version |
| `shared_runtime` | object | `versions` is the exact react/react_dom/web_sdk version tuple; `imports` maps the six shared specifiers in §3 to immutable ESM URLs; unique for the whole page |
| `plugins` | object[] | Only entries that passed compatibility checks, may be shown to the current user, and have ready backend dependencies |
| `plugins[].plugin_id` | string | Installed identity; not evidence of permission |
| `plugins[].release` | string | Complete artifact digest in the format defined by the plugin design |
| `plugins[].generation` | string | This Host activation's identity; release alone cannot replace it |
| `plugins[].contributions` | object[] | Slot-validated entries: `id`, `contract`, `binding_id`, `binding_revision`, `component`, `props_schema`, `entry_url`, `style_urls`; binding_revision is a decimal string representing a positive integer within its object; the Host generates URLs from validated artifact paths; no secret configuration or complete grant is included |

Return the manifest with `Cache-Control: private, no-cache` and an ETag associated with currently authorized visible content. Every conditional request still authenticates and authorizes first; an ETag match cannot bypass permission checks. A client must not share a manifest obtained under one identity with another identity. If the initial manifest is missing or unavailable, show a clear error rather than presenting locally cached old content as currently available capabilities.

Static asset URLs have the form `/assets/plugins/{release}/{path}`, where release refers to immutable content. Long-term caching requires assets to contain only public code, styles, and static material, never credentials, user data, or private configuration. Protected assets need separate authorization and private caching; public immutable caching does not apply. URL generation does not accept client overrides of the origin or absolute path.

Before sending any response headers or bytes for an asset, the Host must verify its size and SHA-256 against the artifact index and send the same verified bytes. It may use a bounded buffer or trusted, read-only immutable content storage with equivalent guarantees. It must not hash a file and then reopen a replaceable path, or begin sending executable bytes before the digest result is known. Explicitly refuse service if verification exceeds its available budget. A damaged asset returns failure, produces sanitized diagnostics, and makes the affected contribution unavailable. Never fall back to another release at the same URL.

An independent static server/CDN bears the same publication-validation and immutable-content responsibilities. A content-addressed URL does not itself cause browsers to verify the entire ESM dependency graph. The first release trusts configured static distribution origins over TLS and the browser cache. Arbitrary browser-cache tampering, a malicious CDN, or a compromised local JavaScript execution environment is outside this integrity guarantee. Rejecting corrupted Host artifacts must not be described as general browser-module SRI.

## 3. Shared runtime and loading protocol (W03)

In the first release, a page selects one exact shared-runtime version tuple. The tuple declared by a UI artifact must match the page tuple; `requires.web_sdk` and `requires.react` must also pass the plugin manager's range checks. Public ranges filter candidates; the exact tuple identifies the combination against which this UI build was validated. Both conditions are required. Exact versions avoid an arbitrary dependency-range solver in the first release. Expanding compatibility requires additional verified combinations and compatibility rules, not merely looser string comparisons.

Before executing any UI entry, the Host creates an import map that binds at least:

```text
react
react/jsx-runtime
react/jsx-dev-runtime
react-dom
react-dom/client
@fons/web
```

Every permitted shared-package subpath must explicitly map to the same release tuple. Reject unknown subpaths at installation/activation. Plugins must not bundle these packages privately or load another React/Web SDK instance through absolute URLs, private aliases, or dynamically assembled imports. The build manifest must record the complete module dependency graph and chunks so the checker can inspect externalization and origins. Build-information review and real dual-plugin runtime tests jointly validate this; string scanning alone cannot prove that arbitrary JavaScript contains no private runtime.

The Host provides routing and theme context through `@fons/web`. Plugins use shared hooks. The locked workspace accepts flat local TypeScript modules and static imports of the six shared entries. Any additional third-party dependency requires a separately reviewed build and license policy.

Fetch the manifest, check its tuple, install the import map, then load the shell. Create a unique scope before acquiring styles and loading each selected entry. Check its named export, activate and validate the returned component before mounting. Failure of an optional slot leaves other eligible contributions usable.

Do not replace React by modifying the import map while a page is running. A shared-version change requires the new manifest to request a full-page refresh. Before the new load completes, old components must not be labelled as running in the new generation. There is no general reliable way to unload ESM already executed in a page. Disabling it stops mounting and manageable activities; fully removing its code from the page requires a refresh.

## 4. UI SDK and resource scopes (W04)

The following excerpt follows the [locked TypeScript contract](../../sdk/web/index.d.ts). The complete client, hooks and lifecycle behavior are in [Web SDK v1](../web-v1.md).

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

// The entry module must export this named function; no business polling at import time.
export function activate(context: UIPluginContext): Promise<UIPlugin>;
```

Validate a component's `value` against its `props_schema` before mounting. An application may generate narrower types, but runtime boundary validation remains required. Cache entry ESM by URL, while calling activate separately for every contribution mount with an independent scope. A plugin must not cache one mount's scope in module globals for later mounts. `mountId` is a local identity unique to a browser mount, not server authentication. Host release/generation and local mountId jointly stop asynchronous responses from a previous mount contaminating the current view.

The Host owns the React root, routes, and slot mount points. Plugins return components and cannot take over the Host root. Event listeners, timers, requests, subscriptions, and style references belong to the mount scope. On disable/switch, invalidate the scope and abort requests first, unmount components, then clean resources in reverse registration order. Repeated cleanup must be idempotent; one cleanup failure must not prevent the rest. If its deadline expires, mark the current page as requiring refresh rather than claiming arbitrary JavaScript has been forcibly terminated.

The API client checks the full UIIdentity when sending, receiving, and updating query state. Responses for an invalidated scope must not write into a new view, even if the command already succeeded on the server. Aborting a request only stops waiting or requests cancellation; it does not prove a business command rolled back. Reconcile its outcome by operation_id.

CSS uses plugin-ID namespaces or build-generated modular class names by default. Resource reference counts belong to the scope; released references may remove their DOM nodes. CSS naming is not security isolation, and trusted JavaScript sharing one page does not isolate permissions between plugins. The first release provides no untrusted UI sandbox.

## 5. Business HTTP interfaces and errors (W05)

### 5.1 Paths and common encoding

The optional HTTP module reserves this path space. The Application registers named commands and queries. IDs are owner-qualified names, not direct mappings to arbitrary SQL or table names.

| Method / path | Purpose |
| --- | --- |
| `POST /api/fons/v1/queries/{query_id}` | Protected structured query; no business write |
| `POST /api/fons/v1/commands/{command_id}` | Submit a business command |
| `GET /api/fons/v1/commands/{command_id}/idempotency-window` | Obtain the command's current idempotency window and server time for generating its first operation_id |
| `GET /api/fons/v1/commands/{command_id}/operations/{operation_id}` | Read its atomic receipt/reconciliation status under current permissions |
| `POST /api/fons/v1/query-sessions` | Create a bounded invalidation subscription and read its initial snapshot |
| `GET /api/fons/v1/query-sessions/{session_id}/events` | Read SSE invalidations by cursor |
| `DELETE /api/fons/v1/query-sessions/{session_id}` | Release the subscription; repeated release succeeds without disclosing another subject's session state |

Requests/responses use UTF-8 JSON. Reject unknown fields and duplicate JSON keys. `null` is valid only where the specific schema permits it; missing fields and null remain distinct. Times are UTC RFC 3339 strings, int64/revision values canonical decimal strings, and bytes standard base64. A command/query version's schema defines business fields; the HTTP layer does not guess application defaults. Request/response sizes, page size, queue length, and deadlines must all have finite positive configuration values.

A query body contains `contract_version` and `input`; paginated queries also have `page_size` and optional `page_token`. The response is `{request_id, contract_version, data, next_page_token?}`. A token is opaque and bound to query, sorting, and identity scope; it grants no permission. A query declares cross-page consistency as snapshot or current. Current mode cannot claim that pagination has no duplicates or omissions while data changes.

A command body contains `operation_id`, `contract_version`, `expected_bindings`, and `input`. `expected_bindings` maps the binding IDs required by the command registration to revisions; reject missing required items or unrelated extra items. It is `{}` when the command has no binding dependency. The server selects actual providers and versions from the current runtime graph. Clients may supply preconditions, not choose old plugins to keep executing. When a command requires record CAS, its input schema explicitly requires the expected revision.

Return HTTP 200 with `{request_id, operation_id, status:"succeeded", result}` only after the authoritative source confirms the command commit. A durably accepted asynchronous business operation may return HTTP 202 and `status:"accepted"`, but it must explicitly declare the task module and return a receipt/status query endpoint. Unregistered in-memory work cannot be reported as accepted. Management installation uses the management-channel protocol, not business APIs that bypass management permissions.

The operation_id deduplication scope, request digest, and retention follow the core receipt contract. The same ID and input first require current read authorization, then return the existing result. The same ID with different input conflicts. After timeout or disconnection, preserve the original ID and input and query its receipt first; never automatically generate a new ID.

Before generating the first business-command ID, the SDK calls the idempotency-window endpoint. It checks current identity and command access policy and returns `{request_id, contract_version, window_epoch, now_ms, retry_window_ms, retired_before_ms}` with `Cache-Control: no-store`. `now_ms`, `retry_window_ms`, and `retired_before_ms` are canonical decimal millisecond strings for current server time, retry-window duration, and the retired-window boundary. A window belongs to a command and its source and cannot be reused across commands/sources. It is public deduplication metadata, not business authorization.

The SDK combines the returned window_epoch and now_ms with a fresh 128-bit cryptographically secure random nonce in the core format `window_epoch.issued_at_ms.nonce`: 32 lowercase hexadecimal characters, 13 decimal millisecond digits, and 32 lowercase hexadecimal characters, totalling 79 characters. It must not guess window_epoch or substitute browser-local time for server time. Save the ID and first normalized request in the pending command state. Retries, refreshes, identity revalidation, and reconciliation preserve the original ID/time/digest. Refreshing a window cannot repackage an old operation as new. Expired retries or restored window generations follow core conflict/reconciliation rules, and the business contract explicitly determines subsequent actions.

On an existing SQLite workspace built with `fons_web` alone, only record command transactions can [reuse SQL statements](../notes/implemented/architecture/2026-12-25-web-sqlite-writer.md). Three connections serve reads first. The fourth serializes writes and can serve more reads when idle. Only this connection retains SQL, with up to eight statements and at most 1,024 bytes each. The read-only guard remains active on every read transaction. An open cursor keeps its statement busy. Additional queries use the normal driver path. Rollback clears the entries and the driver releases them before closing that connection. No result, grant, argument, session, or transaction is reusable. Receipt lookup and command retries follow the same authorization path after a restart.

### 5.2 Error envelope

```json
{
  "request_id": "request-opaque-id",
  "operation_id": "operation-opaque-id",
  "error": {
    "code": "COMMIT_UNKNOWN",
    "message": "Commit result awaits reconciliation",
    "retry": "reconcile",
    "retryable": false,
    "action": "reconcile"
  }
}
```

Omit operation_id before a command identity has been formed. `retry` has the common four values `never | after-change | same-operation | reconcile` and is authoritative for retry semantics. `retryable` is a convenience compatibility field and is true only for same-operation when current automatic retries are allowed. `action` is the fixed enumeration `none | authenticate | refresh | requery | reconcile | retry_same_operation`. It only assists page recovery and cannot override retry. Optional details contain only explicitly permitted nonsensitive fields; never return SQL, secrets, stacks, or information about objects outside the caller's access. Error text may be translated and cannot replace machine-readable fields.

| code | HTTP | SDK behavior |
| --- | --- | --- |
| `INVALID_ARGUMENT` | 400 | Show field errors; no automatic retry |
| `UNAUTHENTICATED` | 401 | Clear current identity caches and follow the application's identity flow |
| `FORBIDDEN` | 403 | Stop access for this scope; no downgrade to public |
| `NOT_FOUND` | 404 | Do not reveal existence of an object that is not visible |
| `CONFLICT` | 409 | Requery and let the business decide whether to create a new command |
| `STALE_PLAN` | 409 | Refresh manifest/snapshot; do not relabel an old plan and resubmit |
| `UNSUPPORTED_VERSION` | 409 | Require refresh/upgrade; reject guessed compatibility |
| `RESOURCE_EXHAUSTED` | 429 | Use bounded backoff under the declared limits and optional Retry-After |
| `NOT_READY`, `DEPENDENCY_BLOCKED`, `OWNERSHIP_LOST` | 503 | Report unavailable capability and preserve pending command IDs |
| `DEADLINE_EXCEEDED` | 504 | Only when noncommit is known; otherwise use COMMIT_UNKNOWN |
| `COMMIT_UNKNOWN` | 503 | `retryable=false`, `action=reconcile`; query the original ID rather than replaying a new command based on status code |
| `INTERNAL` | 500 | Return request_id; if a commit may have occurred, use COMMIT_UNKNOWN |

`retryable=true` only means the server confirmed this attempt has no pending side effect and the contract allows retry with the same ID. It cannot be inferred from an HTTP status. The SDK does not automatically replay mutation requests by default. Proxy/network errors before JSON parsing may also leave a commit unknown. Clients reconcile using the original operation_id; missing an error envelope is not evidence that no commit occurred.

### 5.3 Identity, caches, and browser protections

Entry points create Host InvocationContext. Query field filtering, commands, and receipt access all use current identity/resource policy. `plugin_id`, release, and generation are for compatibility and diagnostics only; forging them cannot increase business permissions. An application without accounts must still explicitly choose public or deployment-capability access, and management operations are not automatically exposed.

Cookie sessions use SameSite policy, CSRF validation, and configured Origin checks. CORS allows only explicit origins, and origin checks are not authentication. Protected requests put no credentials in URLs; trust proxy forwarding headers only from configured proxies. SSE uses controlled same-origin cookies or fetch streaming clients with request headers, not bearer tokens in URL query parameters.

Client query-cache keys include at least Application, a local isolation ID for the current authenticated session, query ID, contract_version, normalized parameters, and relevant binding versions. On logout, identity switch, authorization loss, or incompatible manifest, cancel relevant requests/subscriptions and clear caches. Different users must not share persistent caches. Browser caches are not authorization, and servers still check every request. The first release does not persist protected business results for offline use by default; applications enabling it separately declare retention and logout-cleanup rules.

## 6. Invalidation subscriptions and snapshot handoff (W06)

First-release SSE publishes only “requery required” notifications about committed state. Event delivery is not business-fact storage, and clients are not promised every intermediate state. Snapshot and subscription use the same query ID, parameters, contract, and identity scope.

Creation requests are `{query_id, contract_version, input}`. Host processing order is fixed:

1. Check identity, query version, resource scope, and subscription capability; create a session belonging only to this authenticated session and enter `initializing`.
2. Register it with the notification coordinator, allocate stream_id and initial sequence b, and start buffering all subsequent committed invalidations relevant to the query. Then read the authorized snapshot; querying before registration is prohibited.
3. After the snapshot read, recheck identity and relevant versions. If buffers have not overflowed and access remains valid, return `{session_id, stream_id, cursor:b, snapshot, expires_at}` and enter `ready`. The cursor is the registration position, not the latest event position when the snapshot returns, which would miss changes during the query.
4. The client connects with that cursor, replays every notification with seq>b, then receives new ones. Changes already included in the snapshot may invalidate it again; an extra query is safer than a missed update.

Sequence numbers are strictly increasing decimal strings within a session. The cursor is an opaque Host-generated `(stream_id, seq)` encoding; clients cannot compare different stream_id values. GET requests send `Last-Event-ID`; the first connection uses the cursor from creation. Every subscription/reconnect checks current identity and session ownership. Neither session_id nor cursor grants data access.

SSE event contract:

| event | data fields | Behavior |
| --- | --- | --- |
| `invalidate` | `query_id`, `reason` | id is the new cursor; mark cache stale and coalesce requery requests |
| `reset` | `reason` | Invalidate cursor, close original session, create a new session/snapshot |
| `revoked` | Stable error code | Discard scope data and release connection; no automatic resubscription |

reason is a fixed enumeration: invalidate uses `committed_change | binding_changed`; reset uses `history_lost | overflow | host_restarted | session_expired | contract_changed`. Events contain no business records or sensitive object IDs. Obtain data through another authorized query. Heartbeats are SSE comments and do not advance business sequence numbers.

Host restart, buffer overflow, expiry, contract change, or unavailable cursor history invalidate the original session. On reset, the client recreates the whole protocol. Before a connection is established, HTTP 409 with action=requery conveys the same meaning. Release a session when registration/snapshot creation times out, avoiding unlimited waiters. Invalidations may coalesce, but must not silently lose the condition that at least one requery is needed; reset if this cannot be guaranteed.

A failure between commit and notification must not cause permanent silence. Host termination invalidates all stream_id values. Recoverable notification sources use durable watermarks; a disconnected publisher or lag beyond its declared window resets affected sessions and marks the capability not ready. External writers participate in real-time query guarantees only with verifiable commit watermarks/change feeds. Otherwise explicitly fall back to manual/periodic requery, without claiming lossless subscriptions.

Recheck authorization before every notification and reconnect. After authorization changes coordinate with the gate, an old session must stop delivery and release buffers. Stop delivery if authorization cannot be verified. Data already delivered to a browser cannot be recalled. Request sequence and UIIdentity jointly handle asynchronous query races: accept only the latest response for the current scope; old results cannot overwrite a newer snapshot.

Reserve capacity before session allocation. Reject exhaustion with RESOURCE_EXHAUSTED. F2b allows 64 global sessions and 8 per identity, a 32-entry ring of fixed-size invalidations, 5 s initialization, 10 s for first connection, 60 s disconnected and 10 min total. [Limits](../../tests/f2/budget.json) apply independently of the browser's own deadlines.

## 7. Installation, activation, updates, and recovery (W07)

Durable facts reuse artifact releases, activation, binding, grant, and management-operation records. Web does not maintain another conflicting installation state. Browser mounting state is diagnostic only and is not evidence that a Host instance recovered.

| Step | Required conditions / durable result | State after failure |
| --- | --- | --- |
| Installation | Validate paths, integrity, origin, immutable publication, then register release under the plugin protocol | Published but unreferenced files may be orphaned for later collection; no successful registration without a valid artifact |
| Activation preparation | Validate entry/assets, slots, API, shared versions, and backend dependencies | Keep the old valid binding; candidate is failed/blocked |
| Selection commit | Use management CAS/gate to commit target binding/release and generate a new generation | Unknown results remain pending-reconcile; do not report both old and new as current |
| Manifest publication | Generate new manifest_revision after runtime-view installation; invalidate existing pages | Old pages may keep old assets, but mutation requests still check current contracts/bindings independently |
| Page switch | Clean old scope and load the new manifest; shared-runtime changes require refresh | Local UI errors are diagnosable and do not roll back committed data migrations |
| Disable | Close new admission, complete required draining, commit disable, remove from current manifest | Old pages cannot issue new commands for that capability; client invalidation/refresh does not forcibly recall delivered code |
| Restart recovery | After new ownership, reconcile releases/migrations/dependencies and rebuild runtime graph | Missing assets or incompatible versions block; old ready is not successful recovery |

Old-artifact references include current/candidate activations, permitted rollback releases, and compatibility retention windows. Collection must preserve these references, including releases involved in unknown commits. After retention expires an old page may no longer fetch old chunks and must receive an explicit refresh path. Never point an old URL at new bytes. Code rollback is permitted only while data schema/API remain compatible; version selection cannot hide an irreversible migration.

## 8. Acceptance mapping (W08)

A08 also exercises A04/A05/A07 and part of A12. [Native acceptance](../f2-acceptance.md) uses a real browser and independent project builds. The release matrix needs separate evidence.

| Scenario | Trigger / judgment |
| --- | --- |
| Shared runtime | The Host provides context; plugin A changes it and plugin B/Host observe the same value without duplicate-React hook errors. Bundling private React in B or declaring a different version must reject installation/activation |
| Old-page mutation | A page uses binding r1 while Host switches to r2. Old mutations conflict/require refresh without applying old rules; reads follow declared compatibility |
| Snapshot handoff | Commit changes after session registration, before snapshot read, and before response. Initial snapshot or invalidation followed by requery must expose final state without permanent omission |
| Reconnect/overflow | Replay within retained history after disconnect. Missing history, overflow, or Host restart reset; client takes a fresh snapshot rather than claiming synchronization with an old cursor |
| Authorization/identity change | After A creates caches/subscriptions, switch to B. B cannot read A's cache, A's subscription stops, forged plugin_id/session_id grant no extra access |
| Unmount race | Unmount/replace a contribution before response. Old responses do not update a new view; timers/listeners/subscriptions are cleaned; already committed commands remain queryable by original ID under current authorization |
| Missing assets/cache | Revalidate manifest; immutable URL bytes stay unchanged; missing required candidate assets block activation; expired old chunks produce refresh without version mixing |
| Unknown commit | Interrupt response after server commit. SDK generates no new ID for automatic replay and reconciles the original ID to a single business effect/receipt |
| Headless | Turning off Web creates none of these services/caches/subscriptions while the core business flow keeps working |

## 9. Compatibility decisions and remaining scope

| ID | Workspace decision | Verification and remaining boundary |
| --- | --- | --- |
| W-OPEN-01 | Go 1.26.0, React and React DOM 19.3.1, SDK 1.0.0, esbuild 0.28.2 | The [compatibility lock](../../tests/f2/web-v1.json) covers six entries and two plugin builds. Chromium 154 and Chrome 159 are tested builds. No general minimum browser version. |
| W-OPEN-02 | Strict Go JSON, canonical closed record schema, typed hooks and runtime record check | Draft 2020-12 offline validation, negative fixtures and independent strict TS builds. Arbitrary schemas and type generation remain outside this profile. |
| W-OPEN-03 | 64 KiB input, 256 KiB response, 2 s cleanup, 24 h minimum release retention after install or deselection | One warmup and 24 external writes per combination. Both projections must render with p95 ≤ 2 s and maximum ≤ 5 s. Sustained A12 and WAN loads remain open. |
| W-OPEN-04 | The sole record query observes only writes routed through the Host. The cursor is local to one subscription. | Commit invalidates, ambiguous commits reset, binding changes force refresh and restart invalidates identities. External SQL writers lack a verified feed. |

The architecture owner updates these designs, implementers provide prototype/measurement evidence, and testers verify independently defined expectations. Unverified items do not weaken settled security/compatibility constraints. Design changes update manifests, SDK contracts, and affected acceptance items together.

The [valid example](../contracts/examples/web-contribution.valid.json) must pass the root schema. The [invalid example](../contracts/examples/web-contribution.invalid.json) has both a nonexact React version and a remote props `$ref`, and must fail. Example versions illustrate protocol syntax, not chosen dependencies or verified compatibility. Even schema-valid artifacts must be refused activation for a shared-runtime mismatch, missing entry, or incompatible slot contract.
