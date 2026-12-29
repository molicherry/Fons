# Fons Architecture Constraints and Shared Contracts

English | [简体中文](architecture-constraints.zh-CN.md)

| Item | Value |
| --- | --- |
| Document ID | FONS-ARCH |
| Version / date | 0.3 / 2026-12-29 |
| Status | Architecture constraints. Evidence covers [F1](f1-acceptance.md), [F2a](f2a-acceptance.md) and the [F2 workspace](f2-acceptance.md) at their stated boundaries. |
| Governing document | [Project design](design.md) |
| Related deliverables | [Detailed design index](detailed-design/README.md), [acceptance specification](acceptance-spec.md) |

This document collects requirements that all modules must follow into constraints that other documents can reference. Detailed designs define fields, interfaces, and ordering; the acceptance specification defines inputs, triggers, and expected outcomes. Runtime evidence can come only from an actual implementation and tests. This document adds no framework feature and does not depend on a contributor's development tools.

## 1. Architecture invariants

Identifiers remain stable. Removing a constraint or changing its meaning requires a revision record and an explanation of compatibility effects. Acceptance IDs in the table refer to the project design and acceptance specification; they do not indicate a passing result.

| ID | Mandatory constraint | Main acceptance coverage |
| --- | --- | --- |
| AR01 | One Host runs one Application with one authoritative primary database. Writers hold ownership of the fixed storage slot. Both the instance lock and the database write barrier are required. | A01, A11 |
| AR02 | Modules interact only through public services and data contracts managed by their owners. Business logic, adapters, Wasm, and Web implementations must not become reverse dependencies of the kernel. Every table, migration, resource, and background activity has an owner. | A02, A03, A09 |
| AR03 | Managed writes validate epoch/fencing inside the target atomic transaction and retain the barrier until the commit ends. Old transactions may finish first; takeover must wait for them. Writes remain closed until the new epoch is confirmed. Additional-source takeover itself must reject late requests from old terms, so an old Host cannot overwrite the target with an old epoch. | A01, A09 |
| AR04 | Short commits hold the shared gate; revocation, provider selection changes, and rebinding hold the exclusive gate. A change becomes effective only after old commits finish, the control CAS is confirmed, and the new admission state is installed. Unknown results keep admission blocked. | A03, A05 |
| AR05 | The Host creates InvocationContext. Caller permissions, plugin grants, target-owner contracts, and resource scope are intersected. Nested calls do not gain privileges by default; results, receipts, and subscriptions remain subject to authorization. | A04, A08, A10 |
| AR06 | Business facts, mandatory audit records, command receipts, and any required reliable outbox entries commit in the same target transaction. Inbox records and consumer effects commit together in the consumer's target source. ACK occurs only after commit is confirmed. | A03, A10 |
| AR07 | Versions read across sources do not form atomic constraints. Strong-consistency preconditions must be protected atomically by the write source. Cross-source references, caches, and external effects declare their own staleness and recovery semantics. | A03, A09, A10 |
| AR08 | desired, observed, and operation status are separate. Only ready capabilities accept their corresponding calls. Cancellation does not mean exit, a timeout does not mean unloading, and a historical ready database record does not mean recovery has completed after restart. | A02, A05 |
| AR09 | A release is immutable and content-addressed; generations are never reused. Durable artifact publication precedes database references. Code, data, configuration, ABI, and Web contracts each have compatibility rules; incompatibility explicitly blocks activation. | A06, A07, A08, A11 |
| AR10 | All queues, waits, inputs, outputs, instances, connections, caches, logs, and retention have limits. Wasm and UI trust boundaries must not be presented as unverified security isolation. Disabled modules create no implicit runtime burden. | A06, A08, A09, A12 |
| AR11 | Unknown commits are reconciled against receipts and barriers in the actual write source. Changing sources does not replay an unknown operation. Recovery validates the manifest and establishes new ownership before handling pending work. Code rollback is not data rollback. | A03, A07, A10, A11 |
| AR12 | Design, implementation, compatibility freeze, and runtime acceptance are reported separately. Compilation, interface presence, and note validation cannot replace functional tests, native-platform evidence, or performance gates. | A01–A12 |

## 2. Directories, dependencies, and ownership

These constraints describe the target source layout; they do not require creating empty packages now. Go imports point from the consumer to the contract it consumes. The Application composition layer injects interface implementations.

| Directory / component | Ownership and responsibility | Allowed project dependencies | Prohibited responsibilities |
| --- | --- | --- | --- |
| `cmd/fons` / Application composition layer | Startup parameters, module selection, adapter injection, CLI | Public composition entry points below | Implementing business rules or bypassing the management coordinator |
| `sdk/go` | Stable types and service contracts for applications and trusted modules | Go standard library and explicitly defined lightweight shared types | Importing Host implementations, drivers, or private application models |
| `sdk/host` (composition) | [Local Go preview](go-preview.md), required module graph and explicit presentation | `sdk/go`, core, control, local lock and SQLite adapter, Web only under its build tag | Adding concrete drivers to `sdk/go`, process-wide registration, returning transactions or credentials |
| `storage/contracts` | Source capabilities, transaction and migration interfaces | Public identity/error types in `sdk/go` | Providing a default global SQL executor or simulated cross-database transaction |
| `control` | Control-record model, CAS, and operation-recovery contracts | `sdk/go`, `storage/contracts` | Depending directly on a concrete SQL driver or business table |
| `core` | Dependency graph, lifecycle, gate, call admission, recovery coordination | `sdk/go`, `control`, `storage/contracts` | Importing Wasm, Web, or business-module implementations |
| `storage/sqlite`, `storage/postgres`, `storage/redis` | Dialects, locks, connections, transactions, and persistence capabilities | The interfaces they implement in `storage/contracts` and `control` | Letting the driver decide business authorization or claim unsupported capabilities |
| `plugin/manifest` | Artifact declarations, schemas, version and digest models | Shared types and dedicated parsing dependencies | Accessing primary-database credentials or executing plugin code |
| `plugin/manager`, `plugin/wasm` | Installation coordination, Wasm instances, restricted imports | Public service contracts, manifest, injected control interfaces | Activating independently of the core gate or exposing generic database-write imports |
| `modules` | Optional HTTP, identity, task, event, and related capabilities | Public SDK and injected owner services | Importing another module's private tables; starting business activity during package initialization |
| `sdk/wasm` | Guest protocol and build conventions | Processor ABI and guest toolchain | Exposing Host internals as guest authorization tokens |
| `sdk/web`, `web` | Browser SDK, default application, contribution loading | Versioned APIs and public frontend runtime | Depending on database schemas, connecting directly to databases, or forging a trusted plugin identity |
| `examples`, `templates` | Independent applications and public-contract validation | Officially public SDK/composition APIs | Using private framework packages to make compatibility examples pass misleadingly |
| `tests/compatibility` | Black-box acceptance across versions, drivers, and platforms | Published interfaces and explicit test checkpoints | Replacing external outcomes and persistent-state assertions with internal implementation return values |

Smaller internal packages are allowed; dependency cycles are not. Shared contracts belong below their consumers in the dependency graph. When two modules need each other's types, extract a shared contract or connect them through the composition layer; do not copy identically named DTOs merely to eliminate compilation errors. The implementation layout should enforce boundaries that Go `internal` can enforce. Directory names alone provide no security isolation.

`core` does not import concrete adapters. Adapters may implement `control` interfaces, while `control` does not import adapters. SQL dialects and persistent transactions remain in adapters; domain Repositories remain with business owners. Framework code must not import private Talus packages. Representative requirements are validated through independent fixtures.

## 3. Types that cross boundaries

Detailed designs may add fields, but may not assign different semantics to the same concept. The following conventions apply to JSON, CLI, plugins, and APIs; database internals may use native integers.

| Type | Constraint |
| --- | --- |
| Application, module, plugin, owner, source ID | Nonempty, case-sensitive strings; uniqueness is checked during registration. A source ID identifies a named registration/binding, a DSN/path locates it, and storage_identity identifies the actual dataset. None substitutes for the others. The owning schema defines format and length. |
| storage_identity | Persistent identity of a fixed transaction domain, bound to the managed dataset. Different source aliases or DSNs pointing to the same dataset must not establish independent writer/fencing domains unaware of each other. Rebinding and recovery must verify this identity. |
| request / invocation / operation ID | Strings. The Host generates request/invocation IDs; clients may supply operation IDs under the command contract. IDs provide correlation and idempotency, not access rights. |
| host_epoch, generation | Opaque, non-reused identities compared only for equality. Lexicographic ordering must not be used to infer which is newer. A source separately defines any ordered fencing token. |
| owner_lineage, owner_term | Ownership recovery branch and its monotonically increasing positive term. Normal primary takeover increments the term within the same lineage and creates a new host_epoch. Additional sources reject late takeover using lineage equality, term ordering, and epoch consistency. Restoring an older snapshot requires a maintenance window and a new lineage; a restored lower term cannot automatically overwrite a target source. |
| revision / 64-bit integer | A revision increases within its own object. JSON uses canonical decimal strings, without exponents, a leading `+`, or unnecessary leading zeros. Revisions of different objects cannot be ordered against each other. Overflow rejects the update and reports diagnostics; it must not wrap and reuse values. |
| Contract version | Services, commands, queries, and extension points use `major.minor.patch` in `contract_version`/`contract.version`. Each interface declares its compatibility algorithm; equal major versions do not automatically imply compatibility. Complete protocol/schema IDs such as `processor/v1` and `fons-control/v1` retain their own names and are not confused with semantic-version fields. |
| release / digest | Content digests are computed after normalization under the artifact format. A version label must not overwrite different content. Command contracts define request-digest canonicalization; arbitrary map serialization order is not sufficient. |
| Time / deadline | Timestamps use UTC RFC 3339. Persistent timestamps serve audit and scheduling; in-process timeouts use a monotonic clock. Client time cannot determine authorization validity or establish ownership. |
| Bytes / null | Binary JSON values use bounded base64. The owning schema distinguishes missing fields, null, and empty collections; these must not be silently treated as “use the default.” |
| secret | Persistent configuration stores controlled references and key-id values. Diagnostics, guests, browsers, and events must not carry plaintext secrets. |

The original initiator, actual execution identity, data owner, and plugin provider are modeled separately. Applications without users do not create artificial user tables, but must declare access modes such as public or deployment identity. A client-supplied scope is only a request parameter; a trusted resolver must derive the authorized scope.

## 4. Shared errors and retries

Every transport must preserve `code`, a redacted `message`, `request_id`, optional `operation_id`, and a retry instruction. A namespaced `reason` may refine the cause; callers must not infer behavior from the message. Individual detailed designs map these semantics to HTTP statuses, CLI exit codes, and Wasm import status values without changing the table below.

Retry instructions distinguish at least `never`, `after-change`, `same-operation`, and `reconcile`: respectively, mechanical retries will not make the request succeed; change conditions/reload state and recompute; retry with the original ID/digest within a bounded policy; and first reconcile the original operation. If an interface retains a `retryable` boolean, `reconcile` must map to false and also return an explicit pending-reconciliation state. A boolean must not be the only retry instruction.

| code | Meaning / caller action |
| --- | --- |
| `INVALID_ARGUMENT` | Invalid request, schema, combination, or dependency usage. Correct it and process it as a new request. |
| `UNAUTHENTICATED` | A protected entry point lacks a valid identity. Do not downgrade to public access. |
| `FORBIDDEN` | The identified caller may not perform the action. Changing plugin IDs is not a retry strategy. |
| `NOT_FOUND` | The object is unavailable within the current access boundary. Do not disclose whether another principal's object exists. |
| `CONFLICT` | Revision/uniqueness conflict or different digests under the same idempotency key. Reload state; do not silently rewrite expected_revision. |
| `STALE_PLAN` | Authorization, binding, generation, processor configuration, or dependencies changed. Discard the old plan, reauthorize, and recompute. |
| `NOT_READY` | A required capability is not ready or is recovering. Reconcile against readiness and the original ID; do not switch sources by default. |
| `OWNERSHIP_LOST` | Host or target-source ownership cannot be confirmed. Close the affected writes and scheduling. |
| `DEPENDENCY_BLOCKED` | Dependency graph, capability, or lifecycle conditions are unmet. Repair the dependency. |
| `RESOURCE_EXHAUSTED` | A declared limit has been reached. Back off or reduce the request according to interface policy; do not queue without bounds. |
| `DEADLINE_EXCEEDED` | Work did not finish before its deadline. An ordinary failure may be reported only when non-commit is confirmed; otherwise report `COMMIT_UNKNOWN`. |
| `COMMIT_UNKNOWN` | It is unclear whether the persistent operation committed. Reconcile the original operation ID in the original source; do not automatically replay external effects. |
| `UNSUPPORTED_VERSION` | Incompatible Host, ABI, Web, data, or configuration contract. State explicitly that an upgrade, migration, or refresh is required. |
| `INTERNAL` | Redacted internal error. It does not prove rollback; commit status must be stated separately. |

Cancellation likewise distinguishes not having entered the write phase, confirmed rollback, successful commit, and an unknown result. Its cause may be expressed through `reason`; an ordinary cancellation error must not hide `COMMIT_UNKNOWN`. Management status `pending-reconcile`, task status `unknown`, and error codes belong to state machines and error responses respectively; they are not interchangeable.

## 5. Ordering and atomic boundaries

All implementations use the same acquisition order:

```text
commit gate → target-source transaction/atomic operation → epoch/fencing → control and business records in deterministic order
```

Waiting for the gate while holding database locks, upgrading a shared gate in place, and nesting management changes inside a transaction are prohibited. Wasm, network operations, and long computation run outside transactions. The Host records actual read dependencies and validates records, sets, or absence predicates within the commit's atomic domain. Guests cannot omit or weaken those dependencies.

Management operations distinguish at least “registered/accepted,” “desired committed,” “effective,” and “old resources reclaimed.” An unknown commit may release in-memory locks to permit recovery, but must not unblock the affected capability. The recovery coordinator reconciles database facts, target sources, and actual runtime state. When the primary is unavailable, it must not describe unsaved local state as a persisted blocking record.

Each detailed design defines the key scope for request digests, atomic receipts, event deduplication, and task claims. Retry windows must not exceed receipt/deduplication retention windows. Rules for rejecting expired IDs or treating an attempt as a new operation must be decidable; cleanup cannot be followed by a continued claim that the old ID executes exactly once.

## 6. Compatibility, resources, and release constraints

| Subject | Required for design handoff | Required before freeze/release |
| --- | --- | --- |
| Host / Go SDK | Package dependencies, interfaces, ownership, error and cancellation semantics | Independent applications build against public interfaces and pass behavioral regression tests |
| processor/v1 | Exact schemas, imports, memory and authorization rules | Actual Go/WASI prototype, failure tests, and budget tests |
| Web SDK | Contribution schema, shared runtime, API and old-page policy | Two independent plugins; real-browser compatibility and recovery tests |
| Data sources | Capabilities, atomic boundaries, isolation, migration and recovery protocols | Real-database and fault evidence for each supported driver |
| Platforms | Targets and minimum-OS candidates; file/lock/channel protocols | The same dependency lock runs natively on all four targets |
| Performance and retention | Metrics, units, workload, limit configuration, and over-limit behavior | Target thresholds defined before measurement; measured results and capacity boundaries reported |

The [F4 Go source review](f4-freeze.md), [measured minimum systems](f4-support.md) and [dependency inventory](third-party.md) cover named configurations. Public API stability, distribution licensing, unmeasured platforms and general capacity remain open. Limit fields and measurement plans can be designed without final numbers, but that does not establish performance compliance, unlimited retention, or official platform support. Responsibilities, affected scope, and closure conditions are tracked in the [design delivery index](detailed-design/README.md).

## 7. Architecture changes and design review

A change to module boundaries, identity, persistence formats, authorization, transactions, errors/retries, compatibility, or test expectations must update the governing constraints, affected detailed designs, acceptance cases, and decision notes in the same change. New interface fields also need defaults, absence semantics, old-version handling, and sensitive-data boundaries. Modifying an implementation merely to make existing tests pass is not a reason to change the specification.

The architecture owner maintains cross-module consistency, reviews prototype feedback, and decides design revisions. The implementation team supplies code, prototypes, and evidence; the testing team verifies results against independent specifications. One organization may assign these roles; mechanical changes do not require additional approval. Task authorization follows the [engineering rules](development.md); documentation procedures do not create repeated-confirmation requirements.

The project design governs scope and overall protocols, this document governs shared invariants, and subsystem designs refine local contracts. If they conflict, the affected handoff remains blocked until the documents are reconciled in the same change; implementers must not choose the more permissive document. Acceptance failures may indicate implementation defects or failed design assumptions; distinguish them and preserve the original results. Historical notes explain reasons and do not override current specifications.
