# Fons Kernel and Single-Store Workflow Detailed Design

English | [简体中文](core.zh-CN.md)

| Item | Value |
| --- | --- |
| Document ID | FONS-DD-CORE |
| Version / date | 0.2 / 2026-12-23 |
| Status | [F1](../f1-acceptance.md) and [F2](../f2-acceptance.md) exercise the kernel. The public Go SDK remains open. |
| Scope | F1; kernel contracts shared by the F2 subsystems |
| Governing constraints | [Main design](../design.md) §3, §4, §8, §9; [architecture constraints](../architecture-constraints.md) AR01–AR12 |

This document details the boundaries, durable state, and failure semantics that implementers must share. The interfaces are design declarations, not an importable SDK. The SQL field tables constrain the first physical model; they are not migration scripts that have already run. Acceptance cases and evidence formats are in the [acceptance specification](../acceptance-spec.md); design handoff status is in the [detailed design index](README.md).

The workspace reuses the core commit protocol via `internal/core.Admission` and `Domain`. Resolve one leased target generation, keep the lease until the operation finishes and check primary ownership at admission and before further target work. A source-local transaction validates its own fence. A role or source change drains the gate. Receipts remain addressable in the original store through immutable window routes.

The built-in PostgreSQL record replacement can prove a missing receipt, the retry window and source identity in one statement on its initial read. This proof belongs to one callback and one full receipt key. A possible replay or missing window uses the ordinary snapshot. The write still checks authority, ownership, the window, the receipt and the record revision again.

An [initial receipt probe](../../internal/storage/postgres/operation_read.go) takes one of seven slots on its own PostgreSQL store. It waits within the existing three-second read deadline. This leaves room in the eight-connection pool for other work when all seven probes stall. Any ordinary transaction may take that capacity. There is no dedicated connection or guarantee of progress if the unrelated transaction also needs a locked table.

On return to the [application pool](../../internal/storage/postgres/store.go), the driver checks the local session state before a waiting caller can inherit the connection. Closed or busy connections and those still inside a transaction are discarded. The check does not query the server, replay a callback or replace the ownership session. Offline restore retains its separate connections.

Before COMMIT the [PostgreSQL adapter](../../internal/storage/postgres/transaction.go) checks the local deadline if a statement is canceled or the connection or transaction closes. A server cancellation (`57014`) by itself does not establish a deadline. After the deadline, these errors can race with the Go timer and return `DEADLINE_EXCEEDED` when no commit has begun. Explicit caller cancellation, combined errors and constraint conflicts keep their previous handling. Lost ownership and uncertain COMMIT still require reconciliation.

For this replacement with ordered events, up to two transactions can publish at once. Each takes one source and one Host slot. A free publisher proceeds immediately. When all 32 publisher waiters are present or the store has reported repeated slow commits, a caller can take up to four already queued operations for distinct targets in the same physical domain, counting itself. If the most recent valid confirmed record COMMIT took at least 100 ms, the limit is six even if the queue still has room. The next valid sample below 100 ms restores the ordinary rules. A hot target keeps its order without occupying the other publisher. The shared source queue still holds at most 32 waiters, including followers. No timer waits for a batch. Callers with at most half the three-second transaction budget remaining proceed singly. A group uses the earliest deadline and rechecks each lease and policy independently.

At each permit grant, consult the last eight confirmed PostgreSQL commits containing record receipts on that store. Two or more COMMIT calls taking at least one millisecond indicate pressure. This measures the driver's call, including transport and scheduling. Windows uses `QueryPerformanceCounter` to resolve the interval, and other platforms use `time.Since`. Invalid observations do not count. Planning, statement execution and queue waits are outside the sample. A physical commit contributes one history bit regardless of group size. The same atomic update replaces a separate flag for the 100 ms threshold. Aborts, unconfirmed commits and transactions without receipts contribute none. A new store starts with no history. The hint only affects which waiting operations can share a transaction.

Each member owns a savepoint and a fresh transaction scope. A rejected or canceled member rolls back to its savepoint. Once a member finishes its work, cancellation cannot retract a submitted change. Hold operation locks and admission until physical completion. A failed outer commit confirms no member. Lost confirmation closes conflicting admission for reconciliation by original operation ID. External work, arbitrary commands and SQLite writes cannot borrow this path.

## 1. Scope and Package Responsibilities (CORE-01)

F1 runs one Application, one Host, one local SQLite primary database, one built-in Go processing chain, and a local management channel. The kernel does not create user, role, tenant, HTTP, task, event, or dynamic-plugin tables. Those capabilities are added through explicit module selection. The minimal business example also uses this SQLite source and shares a transaction domain with the control records, but different owners still manage the tables and write permissions.

| Target directory | Responsibilities and permitted dependencies | Responsibilities it must not assume |
| --- | --- | --- |
| `cmd/fons` | Parse CLI/bootstrap configuration, compose drivers and modules, install process shutdown hooks | Business rules or direct control-table changes |
| `core` | Host, dependency graph, runtime scopes, call admission, commit gate, runtime-graph reconciliation; depend on contract interfaces | Import SQLite/PG/Redis dialects or Wasm/React implementations |
| `control` | Control repository interfaces, management-operation steps, CAS, recovery coordination; access transactions through storage contracts | Implicitly grant business owners write access to tables |
| `storage/contracts` | Transaction-domain identity, restricted transaction handles, epoch/migration/receipt capabilities | Require Redis to simulate SQL transactions |
| `storage/sqlite` | Physical connections, SQLite locks/transactions/DDL, control repository and receipt implementations | Decide business authorization, cross-module selections, or plugin grants |
| `sdk/go` | Module, command, query, resource-scope, and invocation types published after validation | Expose raw control tables, runtime coordinators, or database credentials |
| `sdk/host` | [Preview assembly](../go-preview.md) for one local SQLite slot per Host. Each instance owns its graph, admission, authorization callbacks and release checks. | Share mutable registration across Hosts or link the Web bridge by default |
| `examples/headless` | Commands, processor, business tables, and migrations owned by `example.transform` | Be imported by the kernel or become a mandatory data model for every application |

Interfaces are defined on the consumer side, adapters implement them, and the composition root injects implementations. Early types may stay in internal `core`/`control` packages. Only types validated by independent applications and listed in the compatibility inventory enter the public SDK. Example directories describe the target layout; creating a directory or exporting a symbol does not complete a feature.

## 2. Identity and Data Representation (CORE-02)

Values crossing layers must retain the following meanings. A single `version` field must not conflate them:

| Type | Value and comparison | Lifecycle |
| --- | --- | --- |
| Application/module/command/extension/source ID | Nonempty UTF-8 string; exact byte matching at registration, without case folding | Durably stable; renaming requires migration |
| `host_epoch`, `generation` | Opaque unique identifiers created by the Host/provider; equality comparison only | Newly generated for each term/instance; not reused after backup restoration |
| `storage_identity` | A random 128-bit identity generated at initialization, encoded as 32 lowercase hexadecimal characters | Identifies the actual store; unchanged by normal reconnect/restart; two source IDs must not establish independent barriers for the same physical database |
| `owner_lineage` / `owner_term` | Recovery-lineage identity / positive term within that lineage; lineage is 32 lowercase hexadecimal characters, term is a positive 64-bit integer | Normal takeover retains the lineage and increments term by 1; rollback restoration changes lineage in a maintenance window so an old term cannot overwrite a new one |
| `revision` | 1–`2^63-1`; independent for each object; incremented by 1 on successful CAS | Overflow rejects the update and requires explicit migration; never wraps around |
| `release` | Immutable content digest; F1 built-in modules use the distribution build manifest identity | Does not change with runtime instances |
| `operation_id` | Stable opaque ID generated by the caller or allocated by the management entry point | Retries retain the same ID; it is not an authorization credential |
| Time | UTC Unix milliseconds as SQLite `INTEGER`; RFC 3339 UTC externally | Used for diagnostics and retention, not as a substitute for revision/epoch ordering |

IDs in durable fields are at most 255 UTF-8 bytes. Operation/request/invocation/epoch/generation identifiers are at most 128 bytes. Empty strings, NUL, and invalid UTF-8 are rejected. These are input-protocol limits; performance budgets are measured separately. The Host generates term/instance identifiers with at least 128 bits of secure randomness and regenerates on collision with an already-used identity. Plugins and business requests cannot supply them. Identifiers are not interpolated into paths or SQL identifiers.

JSON transports revisions, 64-bit counts, and millisecond values as decimal strings, without a leading plus sign or redundant leading zeros; booleans are JSON booleans. Internal Go/SQL types remain integers. The Host computes request digests after type checking and default normalization. The digest includes the Application, command ID/contract version, target scope, execution identity's idempotency scope, and normalized input. It excludes request_id, tracing timestamps, and retry counts. Object-field order does not affect the digest. Duplicate JSON fields, unknown required versions, non-finite numbers, and multiple representations of the same value are rejected first. The algorithm is SHA-256 over the UTF-8 output of RFC 8785 JSON Canonicalization Scheme (JCS), encoded as 64 lowercase hexadecimal characters. JSON numbers in command inputs may only be integers with an absolute value no greater than 9007199254740991; schemas must represent larger integers and exact decimals as strings. JCS sorts object keys by UTF-16 code units, performs no automatic Unicode NFC/NFD conversion, and rejects unpaired surrogates. The digest object contains exactly six fields: `app_id`, `command_id`, `contract_version`, `idempotency_scope`, `target_scope`, and `input`. The first five come from validated context; input is canonicalized after command-schema defaults are determined. Fixed vectors are in [core-examples.json](../contracts/core-examples.json). Arbitrary map serialization is not a substitute.

## 3. Modules, Scopes, and Invocation Interfaces (CORE-03)

The following signatures define responsibilities and call direction. Supporting types are defined by the table in this section; these are not claims that compilable packages already exist.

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

| Declaration/type | Required content and semantics |
| --- | --- |
| `ServiceDeclaration` | ID, contract version, owner, Host/module scope, required/optional dependencies, and declared degradation when optional dependencies are absent |
| `CommandDeclaration` | ID, contract version, input/result schema, owner, access mode, resource resolver, transaction-source binding, idempotency scope, retry window, input/output/deadline budgets |
| `QueryDeclaration` | ID, version, schema, owner, access mode, resource resolver, transaction domain, record/set revision meaning, permitted consistency use, pagination/byte/deadline budgets |
| `ExtensionDeclaration` | ID, version, input/output, single-provider or composition rules, failure rules, provider selection, budgets; F1 uses only one single-provider processing point |
| `Invocation` | Read-only reference to Host-held context, including identity, scope, deadline, versions, and call chain; the SDK exposes no constructor from arbitrary JSON |
| `ServiceHandle` | Fixed service ID/owner/generation; the instance is borrowed only through With after current admission checks and returned when the callback ends; invalidation returns `STALE_PLAN` or `NOT_READY`, without transparently redirecting to a new provider |
| `CommandRequest` | Command/contract, operation_id, input, and validated target parameters; cannot specify execution identity, grant, or host_epoch |
| `CommandResult` | Operation_id, result/result reference, result contract version; success is returned only after atomic commit is confirmed |
| `QueryResult` | Result, source/owner, version dependencies, and permitted consistency use; the Host records dependencies and plugins cannot remove constraining dependencies |
| `ReadServices` | Only registered, authorized named queries; the Host associates every read with this plan's dependency set |
| `ChangePlan` | Owner-defined changes plus Host-held version/dependency associations; revalidated by the owner before commit; cannot carry a caller-replaceable authorization context |

Service registration also supplies a trusted factory. A service ID/contract accepts only one provider. The Host calls the factory during that owner's Start phase; the owner's Scope cleans up the instance. With checks generation, invocation identity, and readiness before use. The Go SDK may provide a `WithService[T]` helper for a type assertion on the instance. A type mismatch returns UNSUPPORTED_VERSION; reflection must not automatically inject unknown types. Instances must not escape the borrowing callback, and raw references must not be cached to bypass later admission checks. Scope still owns the owner's internal resources.

Register records declarations only. It does not open business listeners, write business data, or start goroutines. Duplicate IDs, missing access declarations, missing schemas/budgets, or undeclared resource-resolution rules fail registration. All declarations are collected and validated before Start follows dependency topology. Modules in the same topological layer are ordered by stable module ID for reproducibility.

Start returning nil means the module's declared required capabilities are ready. Long-running work must be registered with Scope. A scope first closes new registrations and cancels work, then closes resources in reverse registration order. The Host records cleanup errors. Partial Start failure also runs registered cleanup. Stop and Scope cleanup must tolerate repeated triggering without repeatedly damaging resources; this does not require arbitrary business operations to be retryable.

Business authorization uses a policy interface. The entry point resolves public access, deployment capabilities, or application identity from the declaration; the resolver validates target resources; the target owner applies policy to every command, query, and returned result. Nested calls retain the original initiator and execution identity, do not enlarge scope, and use the earlier upstream/downstream deadline. An internal module call does not obtain a default system identity. Trusted Go modules follow these contracts; this is not a security sandbox for malicious Go code.

Plan runs outside write transactions. Only AtomicExecutor may call Commit inside the authorized target transaction; commands must not call Commit themselves to bypass admission. Query checks current access rules before reading and before returning results. After authorization is revoked, old contexts cannot start new queries. Authorization of an earlier Plan does not extend read permission indefinitely. Query/processor cancellation must propagate downstream and cannot implicitly renew deadlines.

## 4. SQLite Durable Model (CORE-04)

Unless explicitly nullable, the fields below are `NOT NULL`. The control, receipt, and example tables defined here use app_id for ownership even though the first release has only one Application. Application owners define their own business tables and primary keys; no generic business model is required. A database can register only one app_id. Finding another app_id rejects startup rather than silently reassigning ownership. JSON text columns undergo contract validation before writes and add `json_valid` checks where SQLite supports them. JSON columns cannot bypass explicit CAS/unique constraints.

### 4.1 Bootstrap and Control Tables

| Table | Fields | Constraints and indexes |
| --- | --- | --- |
| `fons_ownership` | `slot INTEGER`, `app_id TEXT`, `format_version INTEGER`, `storage_identity TEXT`, `owner_lineage TEXT`, `owner_term INTEGER`, `host_epoch TEXT`, `changed_at INTEGER` | PK(slot), CHECK(slot=1), UNIQUE(app_id); initial format_version=1; owner_term>0; storage_identity/lineage are 32 lowercase hex characters; only the ownership bootstrap protocol changes this table |
| `fons_meta` | `slot INTEGER`, `app_id TEXT`, `framework_schema INTEGER`, `created_at INTEGER` | PK(slot), CHECK(slot=1), UNIQUE(app_id); app_id matches ownership |
| `module_configs` | `app_id TEXT`, `module_id TEXT`, `contract_version TEXT`, `config_json TEXT`, `revision INTEGER`, `updated_at INTEGER` | PK(app_id,module_id), revision>0; secrets are references only |
| `module_selections` | `app_id TEXT`, `module_id TEXT`, `desired TEXT`, `release TEXT`, `revision INTEGER`, `updated_at INTEGER` | PK(app_id,module_id), desired∈{enabled,disabled}, revision>0 |
| `module_observations` | `app_id TEXT`, `module_id TEXT`, `host_epoch TEXT`, `generation TEXT`, `state TEXT`, `applied_selection_revision INTEGER`, `applied_config_revision INTEGER`, `error_code TEXT NULL`, `updated_at INTEGER` | PK(app_id,module_id); state uses §5's enum; updates must match the current term/instance, so old instances cannot overwrite new observations |
| `extension_bindings` | `app_id TEXT`, `extension_id TEXT`, `contract_version TEXT`, `provider_id TEXT`, `revision INTEGER`, `updated_at INTEGER` | PK(app_id,extension_id), revision>0; F1 has a single provider and references a declared built-in provider |
| `runtime_operations` | `app_id TEXT`, `operation_id TEXT`, `kind TEXT`, `target_id TEXT`, `request_digest TEXT`, `expected_revision INTEGER`, `state TEXT`, `step TEXT`, `target_json TEXT`, `last_error_code TEXT NULL`, `created_at INTEGER`, `updated_at INTEGER` | PK(app_id,operation_id); digest is immutable; state uses §5's enum; index(app_id,state,created_at) |
| `schema_migrations` | `app_id TEXT`, `source_id TEXT`, `owner TEXT`, `migration_id TEXT`, `checksum TEXT`, `state TEXT`, `host_epoch TEXT`, `started_at INTEGER`, `finished_at INTEGER NULL`, `error_code TEXT NULL` | PK(app_id,source_id,owner,migration_id); state∈{running,applied,failed}; applied checksums must not be overwritten |

`module_selections` and `module_observations` physically separate the main design's desired selection from actual instances in F1. Dynamic-plugin release, grant, and activation tables are created with the plugin subsystem. The kernel does not create empty tables for disabled features. F1 module configuration has no separate permission table; application authorization owns its storage. Once plugins are enabled, module configuration cannot substitute for their grants.

Module configurations and selections reference module IDs in the registration inventory. Database foreign keys cannot validate a compiled inventory, so both loading and submission validate them. The ownership table's schema is independent of the general migration ledger: it can first be established only while holding the exclusive instance lock. An unrecognized existing version enters maintenance and exits; it must not run general migrations to “repair first, fence later.”

### 4.2 Atomic Business Receipts

Each SQL transaction source supporting durable commands creates `fons_command_receipts`, owned by the framework receipt service. Business owners access it only through the atomic executor:

| Field group | Fields and types | Constraints |
| --- | --- | --- |
| Idempotency identity | `app_id TEXT`, `command_id TEXT`, `idempotency_scope TEXT`, `operation_id TEXT`, `issued_at INTEGER`, `window_epoch TEXT` | Composite primary key is the first four fields, excluding time/epoch; trusted owners/policy compute scope, rather than accepting client identity fields directly |
| Request | `contract_version TEXT`, `request_digest TEXT`, `target_scope_json TEXT` | Replay requires matching digests; scope supports current result authorization and is not a historical authorization credential |
| Result | `outcome TEXT`, `result_contract TEXT`, `result_json TEXT`, `error_code TEXT NULL` | outcome∈{succeeded,rejected}; rejected is a definite business rejection, not an unknown commit or storage failure |
| Commit evidence | `host_epoch TEXT`, `source_generation TEXT`, `committed_at INTEGER`, `retain_until INTEGER` | Receipt, business effects, and required audit commit in the same transaction; index(retain_until) |

There is no independently committed pending receipt row. Before transaction commit, the unique key only coordinates within transaction competition. Success and definite business-rejection results are immutable. Preliminary format/authentication failures do not register durable commands. Business rejection must be determined before writes, or the command's business changes must first roll back before rejection is revalidated and durably saved in a clean transaction. Partial business effects and a rejected receipt must never commit together. Infrastructure failure does not fabricate a rejected terminal outcome.

Each command transaction source also creates `fons_idempotency_windows(app_id TEXT, command_id TEXT, window_epoch TEXT, retry_window_ms INTEGER, retired_before INTEGER)`, PK(app_id,command_id). Window_epoch is a random 128-bit identity independent of host_epoch. Normal restart retains it; backup restoration or destructive reconstruction changes it in a maintenance window. Retry_window_ms is a fixed positive-integer command contract; retired_before is a UTC millisecond watermark that never decreases.

A durable business operation_id has exactly this format: `<32 lowercase hex window_epoch>.<13-digit Unix millisecond issued_at>.<32 lowercase hex random nonce>`, totaling 79 ASCII bytes. Management operations retain their separate stable IDs. The metadata query returns `contract_version`, `window_epoch`, `now_ms`, `retry_window_ms`, and `retired_before_ms`; the last three are decimal strings. Clients use server now_ms when creating the initial ID and must not update its time/nonce on retries. The example command fixes its retry window at 86400000 ms (24 hours); this is a protocol choice, not a performance measurement.

Execution applies these rules:

1. Check current identity and result permissions first. If the same idempotency primary key already has a receipt, compare digests and return its result. Even an expired ID only returns an existing result and never executes again. Old receipts inaccessible to the current execution identity are not returned.
2. Without a receipt, require the ID epoch to equal that source command's current window_epoch, issued_at not to exceed current server time, and `issued_at >= max(retired_before, now_ms - retry_window_ms)`. Unknown epochs/expired IDs return CONFLICT with reason=`operation.epoch-expired`/`operation.expired`; future timestamps return INVALID_ARGUMENT with reason=`operation.future-time`.
3. This check and receipt unique-key competition occur inside the same target transaction, locking the window record or using an equivalent atomic condition. Waiting beyond the window cannot bypass the check. Retain_until=issued_at+retry_window_ms; overflow is rejected.
4. The cleanup transaction first advances retired_before by CAS to `max(previous watermark, now_ms-retry_window_ms)`, then deletes current-epoch receipts whose issued_at is below that watermark and whose retain_until is earlier than now. Watermark update and deletion commit together. IDs exactly on the boundary are not yet deleted. Receipt cleanup does not delete business data.
5. Clock rollback does not lower the durable watermark; already-cleaned IDs remain rejected. Forward jumps may end retry windows early and must produce clock diagnostics; resurrecting old IDs is not compensation. Clock anomalies pause cleanup, and release environments must maintain controlled system time. Backup restoration changes window_epoch first, so missing receipts from an old epoch require manual/application reconciliation rather than re-execution. Existing receipts remain subject to current authorization. Old-epoch receipts may be cleaned after retention because all new execution under that epoch is rejected.

IDs contain no secrets or signatures and grant no permissions. Altering timestamp/nonce creates a new operation that must pass business concurrency and authorization constraints again. This protocol alone cannot provide exactly-once external side effects. Request digest, window epoch, retired watermark, and business state must be included in same-source backups. Window-length changes are compatibility changes: a deleted receipt cannot be followed by a larger window that makes the expired ID executable again.

The design DDL in [core-control.sqlite.sql](../contracts/core-control.sqlite.sql) includes column types, CHECKs, unique keys, and indexes. It is a documentation attachment, not a formal migration script. Deployment migrations must retain the ordering between ownership bootstrap and general-table migration.

### 4.3 Transactions and Constraints

The SQLite adapter enables foreign-key checks on every connection and imposes consistent busy/lock-wait limits. Actual WAL and `synchronous` choices must be included in the validation environment inventory. F1 strong-consistency writes use `BEGIN IMMEDIATE` to acquire write intent, then read and compare the ownership epoch; an out-of-transaction check is not a substitute. Read transactions must not remain open across processor computation. Only local file systems are supported. Database and sidecar-lock paths must be normalized so aliases or symbolic links to the same database cannot create two lock slots.

Same-source repositories, receipts, and required audit use the same transaction object and connection. Transaction objects cannot escape in return values or asynchronous goroutines; they expire after callbacks return. Nested transactions are rejected by default. A repository from a different target source returns `INVALID_ARGUMENT`, reason=`transaction.source-mismatch`, before execution rather than silently opening a second transaction.

Schema migrations for one owner follow their declared sequence. SQLite transactional migrations commit DDL and the applied ledger entry together. Failure rolls back, then writes a separate failed diagnostic. Failure to write that diagnostic does not change the migration failure. Checksum mismatch, sequence gaps, or an unresolvable previous outcome prevent the owner from becoming ready. Migrations needing nontransactional operations must separately define steps and recovery; they do not automatically inherit SQLite transactional guarantees.

## 5. State Machines and Readiness (CORE-05)

Host state is an in-memory fact: `starting → recovering → ready → stopping → stopped`. Losing ownership or being unable to prove the commit barrier during any running phase enters `blocked`. Blocked exposes only protected diagnostics and recovery management. Reconnecting to the database does not automatically return it to ready: ownership, pending operations, and dependencies must be reconciled first. Unrecoverable process errors exit with a nonzero code.

| Module transition | Preconditions and actions | Durable/observable result |
| --- | --- | --- |
| stopped/blocked → preparing | Current selection is enabled, dependencies can be satisfied, schema/release are compatible | Allocate a new generation and record preparation; business admission remains closed |
| preparing → ready | Start succeeds, required services are available, current selection/config revisions still match | Install runtime view, then open the capability |
| preparing → failed | Registration/Start/dependency validation fails | Close scope and record the cause; do not falsely report successful unloading |
| ready → draining | Disable/switch accepted; close affected new admission | Drain existing work under the commit protocol |
| draining → stopped | Stop and actual resource cleanup complete | Release resources no other owner uses |
| draining → needs-restart | Uncancellable work is still running or Stop times out | Admission stays closed; shared resources are not closed prematurely |
| ready → blocked | Required source/dependency fails or versions cannot be verified | Affected capability stops accepting calls; optional capabilities degrade only as declared |

`observed=ready` is an observation for a particular host_epoch/generation, not a permanent fact; restart disregards old ready as evidence of execution. When the database is unavailable, the latest blocked/failed state cannot be durably recorded. Management must report both the time of the durable observation and the current process observation, rather than hiding current unavailability behind an old row.

Management operations follow `staged → running → succeeded`. Definite inability to continue enters `failed`; unknown control commit or old operations that may still commit enter `pending-reconcile`. After recovery reconciliation, pending-reconcile may return to running, succeeded, or failed, with the reconciliation basis recorded. Retrying a terminal request returns its existing outcome. The same ID with a different digest returns CONFLICT. A failed change does not automatically roll back committed desired state, migrations, or artifacts.

## 6. Startup and Shutdown Sequence (CORE-06)

Startup proceeds in this order:

1. Parse bootstrap configuration, secret references, and app_id. Reject unknown required versions, invalid paths, and plaintext secret logging.
2. Open the primary database and obtain the cross-process exclusive lock for the fixed database/Application slot. Failure rejects writable startup; a second Host does not migrate.
3. Initialize ownership v1 only for a new database; validate that format first for existing databases. With all business/task admission closed, keep owner_lineage, increment owner_term by 1, set a new host_epoch in a transaction, and confirm commit. A new database creates storage_identity/lineage and starts at term=1. Term overflow blocks rather than wrapping.
4. Reconcile uncertain epoch commits against the authoritative record. Until confirmed, do not migrate or open business capabilities. SQLite local-lock loss and the PG dedicated-connection protocol must not be conflated.
5. Reconcile pending management operations and same-source command outcomes, run general migrations, then load configuration, selections, bindings, and the immutable distribution inventory.
6. Validate the dependency graph/contracts and initialize modules topologically. A required-module failure blocks dependent capabilities. Recovery mode loads only control storage and local management.
7. Publish ready only after barriers, required recovery, and target capabilities are complete. Local diagnostics may be available before business readiness but must display that state explicitly.

Shutdown first marks the Host unready and closes new management changes, business calls, and dispatch. Drain short commits and cancel other work; Stop and clean scopes in reverse dependency order; close unused connections and local channels; release the instance lock last. Timeout enters needs-restart/pending status. A process-exit timer is not proof that an old commit can no longer occur. If forceful process termination is necessary, the next startup recovers through database barriers and receipts.

F1 backup/restore stops relevant writers in a maintenance window, drains work, and uses SQLite's consistent-backup interface, or copies required database files only after complete shutdown. The restore package contains app_id, schema/checksums, built-in releases, and required key-reference inventory. Failed read-only restore preflight must not write. Rollback restoration must confirm that old writers on every source have exited before changing owner_lineage and restarting at term=1. Writes open only after all attached sources explicitly accept the new lineage. Normal primary takeover only increments term within the same lineage. Attached sources accept higher terms; equal terms are idempotent only with the same host_epoch, while older terms/unknown lineages are rejected, preventing delayed old takeover requests from overwriting new instances. Restoration also changes each command's window_epoch and retains old receipts for authorized queries. Old host_epoch/generation values are not reused. See the [multi-source and execution design](data-execution.md).

## 7. Command Execution and Commit Protocol (CORE-07)

Processing has three phases: reading, pure computation, and short commit. The adapter's public execution interface must not allow business code to bypass Host validation:

```go
type AtomicExecutor interface {
    Execute(context.Context, CommitRequest,
        func(context.Context, TxRepositories) (CommandResult, error),
    ) (CommandResult, error)
}
```

The Host creates `CommitRequest`, including the Invocation reference, target transaction domain/source generation, epoch, operation_id, digest, command contract, binding/config/grant/policy revisions, provider generation, and complete read dependencies. `TxRepositories` exposes only transaction repositories and receipt/audit capabilities this command's owner may use. Raw SQL connections are not exposed to Wasm or browsers.

Normal execution order:

1. Validate schema, authentication, target access, and retry window at entry and create context. If a receipt exists, still check current result access before comparing the digest and returning the original result.
2. Obtain a snapshot through short reads, recording row revisions and validation mechanisms for sets/nonexistence predicates. Release read transactions before running the processor. Pure computation must not hold the commit gate or business locks.
3. After computation, acquire the shared gate; confirm capability admission and revalidate identity, target scope, grant, provider generation, binding, and configuration versions. Any version change returns STALE_PLAN; do not relabel an old plan with current versions.
4. Start the target-source write transaction and lock/verify epoch. SQLite uses §4.3; PG uses its row-lock barrier. Acquire required control/business locks in stable key order.
5. In the same transaction, read/establish the receipt unique key and compare the digest. A retry that finds a committed receipt does not repeat effects. Validate every read dependency, current business authorization, and owner constraint before writes.
6. Write the result receipt and required audit in that transaction. After commit is confirmed, release the shared gate and return success. A confirmed rollback returns definite failure; merely calling COMMIT is not evidence of success.

Concurrent writes use `UPDATE … WHERE revision = expected_revision` with affected-row checks, or constraints/locks providing equivalent guarantees. Set/nonexistence conditions are protected by the owner's set revision, unique constraints, or in-transaction predicate revalidation. An absent primary key has no row to lock; “lock the returned rows” is not a proof.

Conflicts may reread and fully recompute only within the command's declared recomputation limit and overall deadline. Each attempt obtains current context/versions and dependencies anew. Recomputable pure computation does not make external side effects replayable. F1 processors perform no external side effects.

## 8. Control Changes and Unknown Outcomes (CORE-08)

One Host coordinator processes management operations in reception order; database CAS remains mandatory. Registering `runtime_operations(staged)` means only that a request was accepted. Disabling, switching providers, or revoking authorization follows this sequence:

1. Validate management identity, target expected_revision, and impact set. Noncascading disable of a module with required dependents returns DEPENDENCY_BLOCKED.
2. Durably register the operation and prepare a candidate without exposing writes. Preparation failure ends the operation without changing prior desired state.
3. Close affected new admission, acquire the exclusive gate, and wait for every short committer that already acquired shared admission to finish. Do not hold database transactions while waiting for the gate or upgrade a shared gate in place.
4. Verify epoch in the transaction and CAS-update desired/config/grant/binding and operation steps. After commit confirmation, install the new runtime view while still exclusive.
5. Report `effective=true` only when the new view, termination conditions for old commits, and new authorization are all established. Physical draining of old code/connections is reported separately. Record succeeded only after all completion conditions for that operation are met.

Staged registration and ordinary observation updates also follow shared gate → transaction → epoch. They complete and release resources before attempting the later exclusive gate; they must not upgrade while holding a database lock or shared gate. Startup ownership transition is a bootstrap path with all business admission closed. General migrations and control writes still obey the current-term barrier.

CAS failure returns CONFLICT and releases the candidate. Unknown control commit keeps affected admission closed and records pending-reconcile. Releasing an in-memory gate does not restore old authorization. If a crash prevents recording pending-reconcile, restart treats every nonterminal operation and desired/observed difference as requiring reconciliation; the last step does not determine the database outcome.

| Failure point | Permitted result | Recovery basis |
| --- | --- | --- |
| Definite rollback before business commit | No business effect or receipt; recomputation may follow the contract | Confirmed transaction rollback |
| Connection loss after COMMIT | Return COMMIT_UNKNOWN; effects/receipt may both exist or both be absent | Same-source ownership barrier, receipt unique key, original digest |
| Desired committed, new view not installed | New desired version; capability blocked; do not claim effective | Current control row, committed operation steps, candidate compatibility |
| New view installed, terminal record fails | Change may already be effective; client queries status instead of inventing another ID | Control versions, current instances, evidence of old committers draining |
| Stop timeout | Stop accepting new writes without claiming unloading completed | Generation's active-resource/work inventory |

A single query finding no receipt does not prove the old transaction can never commit. Continue only after establishing the source's effective ownership barrier or obtaining an equivalent definite outcome, then competing on the unique key through the same idempotent execution path. Do not replay the old transaction on a newly bound source. This also constrains future PG/multi-source implementations.

## 9. Local CLI and Management Responses (CORE-09)

The management transport is available only through Unix sockets/Windows named pipes constrained by OS identity. Remote management is disabled by default. The CLI does not carry a user-editable “authorized” field; the server maps channel identity to deployment permissions. Offline maintenance may modify databases only after obtaining the same exclusive instance lock.

| Operation | Main inputs | Result and failure semantics |
| --- | --- | --- |
| `fons init` | app_id, driver/location, initial-configuration path | Create minimal records in a new database; reject an existing different app_id or an unknown nonempty database |
| `fons start [--recovery]` | Bootstrap configuration reference | Run in foreground; recovery mode provides management only and does not auto-enable failed modules |
| `fons stop` | Drain deadline | Report acceptance and final status; timeout does not falsely report stopped |
| `fons status` / `fons doctor` | Optional module/source ID | Current ownership, capability readiness, desired/observed, revisions, sanitized errors; no implicit repair |
| `fons module set` | module_id, desired, expected_revision, operation_id, optional cascade | Return accepted operation; cascade submits the queried impact set and its revisions, with conflict if that set changed |
| `fons operation get` | operation_id | State, step, effective, desired revision, error, and recovery guidance; authorize first |
| `fons command invoke` | Command, contract, operation_id, input file | Confirmed outcome or COMMIT_UNKNOWN; repeated IDs retain the digest |
| `fons command result` | Command, operation_id, target scope | Same-source receipt under current policy; guessed IDs grant no access |
| `fons database migrate` | Target source, migration scope | Online execution through Host; offline execution holds the lock; reject unknown checksums/versions |

These are F1 target command contracts; exact arguments and local framing follow below. Management responses consistently contain `request_id`, `operation_id` where applicable, `state`, `effective` for control changes, `code`, sanitized `message`, and `retry`. Retry uses the public `never`, `after-change`, `same-operation`, or `reconcile` values; unknown outcomes require reconcile. Neither HTTP status nor process exit code alone determines whether execution may be repeated.

| Error code | Client/recovery action |
| --- | --- |
| INVALID_ARGUMENT / UNSUPPORTED_VERSION | Correct input or choose a matching contract; do not repeat unchanged |
| UNAUTHENTICATED / FORBIDDEN | Obtain valid identity/permissions; do not degrade to public |
| NOT_FOUND | No returnable object; consistently hide existence from unauthorized callers |
| CONFLICT | Digest conflict or expected_revision mismatch; distinguish causes without overwriting old outcomes |
| STALE_PLAN | Discard computation and reread/recompute under current versions |
| NOT_READY / OWNERSHIP_LOST / DEPENDENCY_BLOCKED | Await recovery or repair dependencies; ownership loss closes affected admission |
| RESOURCE_EXHAUSTED / DEADLINE_EXCEEDED | Respect budgets; if commit may have started, return COMMIT_UNKNOWN rather than implying no effect |
| COMMIT_UNKNOWN | Retain operation_id, query the original transaction source, and do not automatically switch source/ID for replay |
| INTERNAL | Sanitized diagnostics; an uncertain outcome still uses COMMIT_UNKNOWN |

Target CLI exit codes: 0=synchronous request succeeded or asynchronous request accepted, explicitly distinguished in the body; 2=usage/input error; 3=permission denied; 4=conflict; 5=readiness/dependency/ownership problem; 6=outcome pending reconciliation; 1=other definite failure. Scripts requiring a completed state use a wait option rather than treating asynchronous acceptance with exit code 0 as effective completion.

### 9.1 Local Messages and Arguments

Each connection processes one request and one response, then closes. F1 provides no multiplexing, push, or implicit sessions. A frame is a 4-byte unsigned big-endian length N followed by N bytes of UTF-8 JSON, with N in 1–1048576. Oversized/zero-length/truncated frames, duplicate JSON fields, trailing second JSON values, and invalid UTF-8 are rejected and close the connection. Parse failure executes no command; return INVALID_ARGUMENT if request_id is identifiable, otherwise close directly. The default total input-read deadline is 5 seconds and is not repeatedly reset by fragments. Business execution uses the command's overall deadline. Responses also have a 1 MiB limit; before commit, oversized results must become a declared result reference or be rejected. The system must not discover only after commit that the result cannot be represented.

Requests have exactly `{protocol, request_id, method, params}`; protocol is `fons-control/v1`, params is an object, and unknown fields are rejected. Complete valid JSON with an unknown protocol returns UNSUPPORTED_VERSION without execution; format/field errors use INVALID_ARGUMENT. Responses have exactly `{protocol, request_id, ok, result, error}`. When ok=true, error=null; when ok=false, result=null. Errors use public fields and retry categories. Result/error examples and an exact byte-length frame are in [core-examples.json](../contracts/core-examples.json). Management identity comes from the channel; params cannot carry identity credentials that replace the OS principal.

On Linux, the socket's parent directory is private to the running account with mode 0700, the socket has mode 0600, and peer UID is checked. Windows named pipes have an explicit ACL for the running account's SID and SYSTEM and reject remote pipe clients. Cross-account management delegation requires a separate declaration and review; knowing a socket/pipe name is insufficient. Channel names contain no secrets. Only after acquiring the instance lock may restart clean up this application's stale endpoint.

The CLI defaults to human-readable output. `--json` emits one response JSON document; diagnostics go to stderr. `--config <path>` selects bootstrap configuration. Unknown arguments, repeated single-value options, or missing arguments exit 2. Input JSON comes only from `--input <path>` or `--input -` for stdin; secrets must not be placed in argv. Requests changing durable configuration, performing migrations, or executing business commands require operation IDs and never silently generate new IDs for retries. Init/start/stop are bootstrap/process lifecycle operations reconciled by instance exclusion and current state, without business command receipts.

| CLI arguments | method / params |
| --- | --- |
| `init --app-id ID --database sqlite --location PATH` | Offline bootstrap; reject an existing database belonging to another application; do not write through an online channel |
| `start [--recovery]` | Local process startup; no business RPC |
| `stop --timeout-ms N` | `host.stop` / `{timeout_ms}`, a positive decimal integer bounded by deployment maximums |
| `status [--module ID]` | `host.status` / `{module_id?}` |
| `doctor` | `host.doctor` / `{}`; sanitized versions, time, and health |
| `module set --module ID --desired enabled\|disabled --expected-revision R --operation-id ID [--cascade-input PATH] [--wait-ms N]` | `module.set` / `{module_id,desired,expected_revision,operation_id,cascade?}`; cascade contains only preview's impact set and versions; wait controls CLI polling only |
| `module preview --module ID --desired disabled` | `module.preview` / `{module_id,desired}`; read-only cascade set/version calculation without selection changes |
| `operation get --operation-id ID` | `operation.get` / `{operation_id}` |
| `command window --command ID --contract-version V --input PATH` | `command.window` / `{command_id,contract_version,input}`; validate target scope and return window metadata without executing the command |
| `command invoke --command ID --contract-version V --operation-id ID --input PATH` | `command.invoke` / `{command_id,contract_version,operation_id,input}` |
| `command result --command ID --operation-id ID --input PATH` | `command.result` / `{command_id,operation_id,target}`; input-file contents are target scope, subject to current authorization |
| `database migrate --source ID --owner ID --operation-id ID` | Online `database.migrate` / `{source_id,owner,operation_id}`; offline adds `--offline` and holds the same instance lock; management records and migration ledger reconcile the same operation |

RPC timeout_ms and CLI wait-ms do not extend command budgets. Wait timeout only means the client stopped waiting; the operation may still run, so retain its ID and query status. The framework has no default generic shell-execution, arbitrary-SQL, or secret-reading management method.

## 10. Minimal Business Workflow and Fixed Data (CORE-10)

`examples/headless` defines owner `example.transform`, command `example.transform.put@1.0.0`, query `example.transform.get@1.0.0`, and extension point `example.transform.normalize@1.0.0`. Input is `{record_id, expected_revision, text}`. Creation uses expected_revision string `"0"`; updates use the current positive revision. Text is limited to 1024 UTF-8 bytes. The built-in processor strips only leading/trailing ASCII space U+0020 and converts ASCII a–z to A–Z; all other characters remain unchanged. No user system is required. The example uses an explicit local deployment capability and does not enable remote public writes by default.

The table's op-001/op-002/op-003 are readable aliases. Exact 79-byte IDs and the fixed clock are in [core-examples.json](../contracts/core-examples.json). Tests use that attachment's current window_epoch, and command/query/extension contract versions are all SemVer `1.0.0`.

Business table `example_transform_records(app_id TEXT, record_id TEXT, text TEXT, revision INTEGER, last_operation_id TEXT)` has PK(app_id,record_id) and revision>0; owner is example.transform. Creation uses a unique constraint and revision=1; updates use expected_revision CAS. Results contain record_id, text, and revision. Receipt and business row commit in the same SQLite transaction.

| Scenario | Fixed steps | Required observations |
| --- | --- | --- |
| Normal command | op-001 submits expected_revision=`0`, text=`"  ab中 c  "` to r-1 | r-1=`"AB中 C"`, revision=1; receipt matches and query agrees |
| Idempotent replay | Replay op-001 with the same normalized request | Same result, revision still 1, no repeated business write |
| Digest conflict | Change op-001 text to `"other"` | CONFLICT; original row and receipt unchanged |
| Concurrent update | op-002/op-003 both submit expected_revision=`1` with `"x"`/`"y"` | Exactly one succeeds, final revision=2; the other explicitly conflicts; revision never becomes 3 |
| Old plan | Pause after reading; complete a management change of binding revision, then resume the old plan | STALE_PLAN; neither business rows nor success receipts increase |
| Unknown commit | Disconnect after commit completes but before response returns | Initial response may require reconciliation; recovery obtains the unique successful same-source receipt, with only one row update |
| Narrower authorization | Add a test policy permitting principal A only r-1; A requests r-2 or its receipt | Reject; processor/import/receipt paths cannot exceed authorization |
| Restart | Stop and start after success | New epoch/generation; data and authorized receipts retained; old observed state does not directly become ready |

Concurrent-update tests use a barrier to ensure both reads observe revision=1, not sleep-based guesses. Unknown-commit tests cover both rollback before commit and response loss after commit. They record final database state and receipts rather than only asserting the client error code.

## 11. Acceptance Mapping and Open Design Items (CORE-11 / CORE-12)

| Detailed contract | Governing constraints | Acceptance IDs |
| --- | --- | --- |
| CORE-01–03 Packages, identities, invocations | AR01, AR02, AR05, AR08 | A02, A04 |
| CORE-04 Data and migrations | AR02, AR03, AR06, AR11 | A01, A03, A11 |
| CORE-05–06 State and ownership | AR03, AR08, AR11 | A01, A02, A11, A12 |
| CORE-07–08 Commits and changes | AR03–AR07 | A03, A04, A05 |
| CORE-09 Management boundary | AR05, AR10 | A01, A02, A04, A12 |
| CORE-10 Fixed example | AR06, AR12 | A03, A04, A05, A11 |

These are bounded design gaps, not contracts that separate implementers may independently choose and then treat as identical. Closing an item updates this document, related contracts, and acceptance expectations. Implementation teams provide runtime conclusions.

| ID | Open content | Closure method / blocked scope |
| --- | --- | --- |
| CORE-O01 | SQLite/Go versions, journal/synchronous, path-lock implementation, file/lock behavior on all four targets | Lock choices after real F0 validation; blocks durability/platform claims and adapter freeze |
| CORE-O05 | Queue, deadline, connection/capacity values under fixed hardware and workloads | Define business budgets before implementation teams measure; blocks performance/resource acceptance, not pure state-machine and failure-rule implementation |

CORE-O02 (local framing/CLI), CORE-O03 (digest canonicalization), and CORE-O04 (expired-idempotency protocol) have design contracts in this version; their historical IDs are not reused. Implementation and fault validation still await the implementation team. This document can support handoff for kernel state machines, management clients, and single-store atomic protocols. Until dependency locks, native-platform measurements, and resource-budget gaps are closed, the formal SDK cannot be frozen and release acceptance cannot be declared passed.
