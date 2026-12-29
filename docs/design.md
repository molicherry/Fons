# Fons Project Design

English | [简体中文](design.zh-CN.md)

| Item | Value |
| --- | --- |
| Document ID | FONS-DESIGN |
| Document version | 0.6 |
| Updated | 2026-12-29 |
| Status | F1–F3 have scoped amd64 checks. F4 covers a private amd64 rehearsal and a scoped Go source freeze. Full platform and release qualification remain open. |
| Scope | Initial framework release, public SDKs, plugin contracts, and release acceptance |

Fons is a Go application and plugin framework with a database as the source of authoritative state. The default build is headless. The optional [workspace](f2-workspace.md) adds a TypeScript and React frontend, named stores and persistent execution independently. Fons is developed, accepted and released independently. Talus contributes representative scenarios and may adopt the framework later.

This is the project's main design document. It defines the target architecture, mandatory constraints, implementation stages, and acceptance conditions. Directories, interfaces, manifests, commands, and support matrices describe target contracts; they do not represent existing implementations or completed tests. Implementation and release claims depend on stage acceptance evidence. Design changes affecting public contracts must update this document, compatibility information, and acceptance cases together.

Use [Architecture Constraints and Common Contracts](architecture-constraints.md) for cross-module rules, the [Detailed Design Delivery Index](detailed-design/README.md) for interfaces, storage and sequences, and the [Acceptance Specification](acceptance-spec.md) for reproducible cases. Section 16.2 links the tested builds and identifies open release gates.

Fons is a working name derived from the Latin *fōns*, meaning “spring” or “source.” The CLI uses `fons`, and the frontend package uses `@fons/web` as naming examples. Verify names and package scopes before public release. This document does not depend on research, review, or migration files that have not been supplied. Application-specific migration materials are not prerequisite documents for starting framework work.

**Conventions:** “must” and “must not” identify implementation and acceptance requirements. “Recommended” identifies a default implementation direction that may be replaced by an equivalent, validated approach. “Optional” means enabled according to application needs. Disabled capabilities should not implicitly create persistent tables, connections, or background tasks. “Initial-release target” and “already supported” are recorded separately.

## Contents

1. [Purpose and Boundaries](#section-1)
2. [Reference Systems and Language Decisions](#section-2)
3. [Architecture and Runtime Model](#section-3)
4. [Startup, Dependencies, and Module Lifecycle](#section-4)
5. [Data Processing and Plugin Extension Points](#section-5)
6. [Plugin Distribution, Execution, and Updates](#section-6)
7. [Default React Frontend and Headless Applications](#section-7)
8. [Databases, Transactions, and Persistence](#section-8)
9. [Invocation, Identity, and Trust](#section-9)
10. [Resource Budgets and Performance Validation](#section-10)
11. [Platform and Release Matrix](#section-11)
12. [Repository, SDKs, and Scaffolding](#section-12)
13. [Independent Examples and Implementation Stages](#section-13)
14. [Acceptance and Risk Boundaries](#section-14)
15. [Talus Adoption and Migration Boundaries](#section-15)
16. [Decision Status and Document Maintenance](#section-16)

<a id="section-1"></a>

## 1. Purpose and Boundaries

### 1.1 Runtime Environment and Layer Responsibilities

The framework supplies a stable runtime foundation: startup, persistent state, module and service registration, dependency management, plugin loading, invocation admission, lifecycle management, and resource cleanup. Applications define business behavior on that foundation; plugins add or replace exposed processing and presentation capabilities.

“Operating-system-like” refers to layering, module composition, and stable extension interfaces. It does not mean rebuilding memory management, general process scheduling, or OS-level security isolation.

| Layer | Responsibilities |
| --- | --- |
| Kernel and runtime Host | Database bootstrap, control state, dependency graph, service/extension registration, lifecycle, recovery, and resource ownership |
| Infrastructure modules and drivers | HTTP, data sources, transactions, configuration, tasks, events, optional identity/authorization, and frontend runtime |
| Application | Business data, commands/queries, product policies, default modules, deployment, and UI composition |
| Business plugins | Extend acquisition, validation, transformation, derivation, operations, and presentation through public contracts |

### 1.2 Mandatory Requirements

- A database provides the persistent foundation for framework configuration, installation selections, and application state that must survive recovery. The default does not require a separately installed database server.
- Applications may be backend-only. The default Web template provides a React development entry point; disabling Web runs no Node or browser-related services.
- Applications decide whether users, accounts, roles, or tenants exist. No mandatory user table is generated.
- Applications choose their data representation: tables, documents, binary data, files, time-series data, or references to external systems. Data need not conform to a universal business entity.
- The same Application can connect to multiple databases and stores concurrently, such as SQLite + PostgreSQL + Redis. Modules use capabilities through named bindings rather than being limited to a global switch of one driver.
- Plugins may change data processing, query projections, and presentation. Every write still follows data-owner and transaction rules.
- The initial release uses one main process and enables modules on demand. It does not allocate a separate process, connection pool, or thread to each plugin by default.
- Release targets are amd64 and arm64 on Linux and Windows. Each combination requires actual runtime acceptance.
- The framework is independently versioned. Applications consume it through dependencies and public SDKs rather than maintaining long-lived source copies.

### 1.3 Initial-Release Scope

The initial release has one Application, one Host instance, one authoritative primary database, and support for additional data sources. Trusted built-in Go modules are the default. Bounded Wasm processing plugins and trusted React UI plugins have independent installation paths. Identity, tenants, a public marketplace, multi-Host consistency, lossless hot unloading of arbitrary code, and a complete low-code designer are not kernel requirements.

A database-driven design does not require every transient state or traffic frame to be synchronously persisted. Memory holds caches, runtime graphs, and in-flight work. Critical configuration and business facts follow successfully committed persistent state. A database outage must not be reported as a successful persistent write. Applications explicitly decide whether to expose bounded read-only caches during such an outage.

<a id="section-2"></a>

## 2. Reference Systems and Language Decisions

### 2.1 Reference Patterns and Tradeoffs

Reference systems help identify established patterns; they are not evidence of this framework's compatibility or performance. The actual capabilities of dependencies must be confirmed using prototypes and runtime tests with pinned versions.

| Reference | Design ideas adopted | Project decision |
| --- | --- | --- |
| DSH / Cordis / Loader | Service dependencies, scoped resources, plugin lifecycles | Implement a small lifecycle mechanism in Go without introducing a Node backend Host |
| CPA | Domain interfaces, invocation snapshots, admission, and draining | Do not use native dynamic-library ABIs as the cross-platform plugin foundation |
| Traefik | One Go program, configuration-to-runtime-graph mapping, bounded extension contracts | Handle configuration updates separately from code updates |
| Home Assistant | Integration lifecycle and the relationship among state, events, services, and presentation | Define our own database authority model rather than copying its state storage |
| Grafana | Go backend, React extensions, independent artifacts, shared SDK | Do not start a backend process for every plugin by default |
| Backstage | Application composition, service contracts, and data ownership | Do not introduce the full portal product or its initialization process |
| NocoBase | Relationships among data, business interfaces, permissions, and presentation | Do not mandate a collection/CRUD model or a complete low-code designer |

Reference code must be used according to its license. Adopting a pattern does not imply inheriting the source system's behavior or compatibility guarantees.

### 2.2 Selected Languages and Execution Models

| Component | Decision | Rationale and boundary |
| --- | --- | --- |
| Backend Host, core, official modules, CLI | **Go** | Fits single-program deployment, on-demand composition, and cross-platform builds; actual resource usage still requires measurement |
| Optional frontend and Web SDK | **TypeScript + React + esbuild** | Node 24 builds independent projects. The Go Host serves pinned static assets. The F0 Vite experiment remains historical. |
| Default embedded database | **SQLite** | Runs in the Host process without an additional database service; write concurrency has explicit limits |
| First server database | **PostgreSQL** | Supports higher concurrency and domain extensions, with its own adapter and migrations |
| Optional key-value/realtime data source | **Redis** | Used alongside SQL sources; applications declare cache, counter, Stream, or business-state semantics and connect on demand |
| Later relational adapter | MySQL | Enters the support matrix only after its adapter, migrations, and tests are complete |
| Dynamic data-processing plugins | **Wasm + wazero embedded in Go** | Integrates through a restricted ABI without an OS process per plugin; the initial release starts with bounded processors |

Language choices prioritize lightweight deployment, cross-platform operation, and a database foundation. The Go backend and TypeScript frontend have separate SDKs; a single language package is not promised to execute directly on both sides.

Go `plugin.Open` is not the default. Its platform and toolchain constraints and unloading limitations do not meet the common four-platform target. Interpreted approaches such as Yaegi require additional maintenance of language coverage, dependency restrictions, and trust boundaries; the initial release does not introduce that runtime in parallel.

Cordis/Loader remain important lifecycle references. Choosing Go does not mean embedding a Node container. The Go mechanisms implemented here should stay limited in scope, without creating another package manager or a complete browser module system.

<a id="section-3"></a>

## 3. Architecture and Runtime Model

### 3.1 System Components and Execution Paths

```mermaid
flowchart TB
    App["Application: business and composition declarations"] --> Host["Go Host / Kernel"]
    Boot["Minimal bootstrap configuration: database location and credential source"] --> Host
    Host --> Primary[("Primary database: SQLite by default, optional PostgreSQL")]
    Primary --> Desired["Module configuration, plugin selections, versions, and application facts"]
    Desired --> Reconcile["Load and reconcile: build runtime graph"]
    Reconcile --> Native["Built-in Go modules"]
    Reconcile --> Wasm["On-demand Wasm processors"]
    Native --> Data["Application commands/queries and data interfaces"]
    Wasm --> Plan["Restricted queries / transformation results / write plans"]
    Plan --> Data
    Data --> Primary
    Data --> Extra["Concurrent additional sources: PostgreSQL / Redis / files / object storage"]
    Data --> API["Public API and post-commit change notifications"]
    API --> Web["Optional React application and presentation plugins"]
```

There are two execution paths:

```text
Framework management: minimal bootstrap configuration → connect to primary database → load persistent selections → validate dependencies/capabilities → build runtime graph
Application execution: command/input → read required state → data-processing plugins → validate and commit → query projections/events → presentation
```

The database stores desired configuration and business facts; memory holds actual runtime instances. Successful configuration persistence and successful application to a runtime instance are reported separately. Results from an old instance cannot unconditionally overwrite new state.

### 3.2 Terminology and Version Identities

| Term | Meaning and rules |
| --- | --- |
| Application | Unit of business and deployment composition; one Host runs one Application in the initial release |
| Host | Go process managing database connections, modules, plugins, and invocations |
| owner | Module responsible for a data structure, migration, write rules, or resource cleanup; distinct from a business user |
| release | Identity of immutable code or an artifact; content digests distinguish releases, while version numbers filter compatibility |
| generation | Identity of one actual instantiation or activation; recorded separately for modules, plugins, and data sources and never reused across instances |
| revision | Concurrent-update version of one specific object; configuration, grants, bindings, and business records each have their own scope rather than a shared global counter |
| host_epoch | Unique identity of the current Host ownership term; never reused after a restart or backup restoration and checked for equality |
| owner_lineage / owner_term | Ownership history branch and its persistent monotonic term number; normal acquisition increments the term, while restoration to an earlier state creates a new lineage in a maintenance window; additional sources use them to reject delayed old takeover requests |
| fencing token | Ownership token checked by the target source in its atomic write path; the adapter defines a monotonic token or equivalent ownership protocol, and a random epoch must not be treated as an ordered token |
| grant | Capabilities and scope approved for a plugin by the deployment authority; constrains each invocation together with the caller's business permissions |
| binding | An Application's explicit selection of an extension implementation or data source |
| operation_id | Stable identity of a management operation or business command; management records and atomic business receipts belong to their respective transaction domains |
| desired / observed | Persisted desired state / runtime state actually observed by the Host; they may temporarily differ |

These identities travel as tuples. A version number or plugin ID alone cannot replace instance, configuration, and binding versions. Reading a version does not automatically create an atomic validation. Sections 4, 8, and 9 define the rules.

### 3.3 Reconciliation and Management Operations

The Host management coordinator orders control changes for one Application. Database CAS prevents an old revision from overwriting a newer selection. Installation, activation, switching, disabling, and data-source rebinding must record `operation_id`, target object, request digest, expected revision, completed steps, and failure reason. Multiple processes cannot bypass ownership constraints to perform concurrent management changes.

| State dimension | States and meaning |
| --- | --- |
| Desired selection | Enabled/disabled, target release, configuration and binding revisions; accepted and persisted management intent |
| Actual instance | preparing, ready, draining, stopped, blocked, failed, needs-restart; only ready capabilities accept their corresponding invocations |
| Management operation | staged → running → succeeded; a definite failure becomes failed, and an unknown outcome becomes pending-reconcile; reconciliation must establish a terminal state or permit continuation |

After durable registration, a management request may return “accepted” and an `operation_id`. This does not mean the desired selection has committed or the capability has become effective. CAS updates and the order in which a desired selection takes effect follow Section 4.5. An operation succeeds only when the target runtime graph is ready and the required handling of old instances has completed. Partial completion—such as a migration taking effect or an artifact being published while the runtime graph remains unready—must be recorded step by step. Failure does not implicitly roll back schemas, external side effects, or desired selections.

On restart, first obtain ownership and reconcile the database, immutable artifacts, migration records, and unresolved operations; then restore instances that may run. A previous ready value in `observed` does not mean an instance already exists after process restart.

<a id="section-4"></a>

## 4. Startup, Dependencies, and Module Lifecycle

### 4.1 Minimal Bootstrap Configuration

Before the primary database is connected, its driver, location, and required secrets must come from a configuration file, environment, or controlled credential source. Listen addresses, service-instance identity, and the master-key source also belong to bootstrap configuration. The master key and database password cannot exist only inside the same database that has not yet been unlocked.

Ordinary application settings, module selections, extension bindings, and their revisions are maintained by the primary database. Initial setup uses explicit defaults or an import operation. Afterward, configuration files must not silently overwrite database facts.

### 4.2 Startup and Ownership Handover

```text
Validate bootstrap configuration
 → Open primary database and confirm capabilities
 → Acquire single-Host ownership of the fixed Application storage slot
 → Initialize minimal ownership records for a new database; read compatible records for an existing database
 → Complete the host_epoch handover barrier inside the database
 → Reconcile unresolved operations, run framework migrations, and check versions
 → Read the Application, modules, plugins, and bindings
 → Validate dependencies, artifacts, trust, and data compatibility
 → Prepare domain and plugin migrations
 → Register and initialize candidate instances
 → Open ready services, APIs, and tasks
 → Optionally load the Web contribution manifest
```

A module with a failed migration must not expose real writes. Every migration has an owner, lock, checksum, and recovery record. An enabled selection in the database alone does not prove that an instance is running.

Single-Host ownership is bound to a fixed Application storage slot; a process must not generate a random lock name. SQLite holds a cross-process exclusive lock on the normalized database location. PG maintains its instance lock on a dedicated connection and manages migration locks separately. A second Host or offline maintenance CLI without the same ownership must refuse changes. An online CLI operates through the current Host.

The exclusive instance lock limits takeover candidates; the database epoch barrier isolates old transactions that are still running. Neither replaces the other. `host_epoch` contains a unique identity for the current takeover. Backup restoration generates a new identity rather than reusing a restored token. Driver reconnection does not automatically restore Host ownership that has already been lost.

The primary database retains a stable ownership record. A new database may initialize it while holding the exclusive instance lock. An existing database must complete epoch handover before general framework, application, or plugin migrations. Changes to the ownership-record structure require a separate compatible upgrade or maintenance procedure. Do not run a migration that could conflict with old writes before establishing the write barrier.

The default PostgreSQL protocol is:

1. The Host holds the instance lock for the fixed Application storage slot on a dedicated connection. A new takeover candidate acquires this lock with write admission closed.
2. Before modifying control or business records, each managed primary-database write transaction performs a locking read of the ownership record, for example `SELECT … FOR SHARE`, checks its `host_epoch`, and holds the lock until commit or rollback. A different epoch, isolation conflict, or inability to verify ownership fails the transaction. An ordinary snapshot read cannot replace this check.
3. The takeover transaction updates ownership under a conflicting exclusive row lock, for example `SELECT … FOR UPDATE` followed by writing the new epoch. It must wait for old transactions to finish; a disconnected old instance-lock connection is not grounds to bypass that wait. After the new epoch commits, transactions still carrying the old epoch cannot pass subsequent locking checks.
4. The takeover candidate opens the corresponding writes and scheduling only after confirming the epoch commit, reconciling unresolved operations, and completing required migrations. A wait timeout or unknown commit outcome keeps it unready. Winning the instance lock does not mean recovery is complete.

This protocol lets an old transaction that already entered the commit barrier finish before the new epoch is established. It does not promise to retract committed writes. SQLite uses a supported local cross-process exclusive lock and checks the epoch inside the write transaction. Its write transactions and lock implementation must be tested; they do not simulate PostgreSQL row locks.

If the ownership connection fails or ownership cannot be checked in the primary database, the Host immediately closes admission for new writes and scheduling and cancels cancellable in-flight work. Operations whose commit outcome is uncertain enter `pending-reconcile` and are checked against the atomic receipt in the actual write source. An epoch cannot retract external side effects.

The primary-database epoch barrier does not cover additional sources. To prevent old writes after takeover, a target source must check a valid fencing token within its atomic write boundary and provide a verifiable handover barrier. A single epoch query against the primary database is insufficient. The primary ownership transaction increments owner_term within a stable owner_lineage and generates a new host_epoch; only the takeover flow holding the primary instance lock may allocate a term. Additional-source handover atomically compares the complete token: within the same lineage, only a higher term is accepted; an equal term must be an idempotent check with the same epoch; a lower term or unfamiliar lineage is rejected. Delayed old takeover requests therefore cannot re-enable an old writer.

A new Host opens writes to that source only after completing its ownership handover. Restoring the primary database or an authoritative source to an earlier state requires a maintenance window, confirmation that every old writer has exited, an explicitly created new lineage, and checks of every target. Restored terms must not automatically overwrite a still-running source. Sources unable to provide this capability require a maintenance window confirming that old writers have exited and must not automatically take over write tasks. Storage identities, fields, and handover details are in the [Data Source Detailed Design](detailed-design/data-execution.md). This protocol provides single-Host exclusion and recovery, not multi-Host high availability.

### 4.3 Services and Resource Scopes

Services declare stable IDs and versions, required/optional dependencies, and Host/module scope. Business modules use providers through interfaces instead of importing other modules' private tables or internal implementations. Dependency cycles, duplicate IDs, and missing capabilities produce explicit blocked reasons.

Illustrative backend contract:

```go
type Module interface {
    Register(Registrar) error
    Start(context.Context, Runtime) error
    Stop(context.Context) error
}
```

Register submits declarations; Start returns when ready. Long-lived activity is registered with the runtime scope. Closing new admission, cancellation, and actual resource termination are separate operations. Go context cancellation cannot forcibly terminate arbitrary goroutines; trusted modules in the same process must still cooperate in cleanup.

By default, disabling a module still referenced by required dependencies is rejected. An explicit cascade first computes and displays the affected set, closes related admission, and stops modules in reverse dependency order. Loss of an optional dependency uses only its declared degradation behavior. A partially successful Start that later fails still cleans up registered resources. Stop timeout results in failed/needs-restart, does not falsely report unloading, and does not release shared data sources still used by an owner.

A recovery startup mode loads only control storage and local management. Faulty plugins are not activated automatically; desired selections can be corrected before a normal restart. Trusted Go modules follow the convention that init starts no business activity. Scope registration cannot constrain arbitrary package-initialization side effects. If native package initialization prevents Host startup, recovery requires a compatible distribution package; recovery mode must not be described as isolating arbitrary Go code.

### 4.4 Shutdown Order, Health, and Diagnostics

On shutdown, the Host first withdraws readiness and closes management changes, new business calls, and task dispatch. It then drains HTTP/streams, tasks, and plugins within bounds, cleans up in reverse dependency order, closes connection pools, and finally releases the instance lock. Windows service stop and Linux signals map to this same flow. Timeouts and unresolved operations are written to recovery records. If the primary database is unavailable, retain sanitized local diagnostics for reconciliation at the next startup; do not claim the final state was durably committed.

Process liveness and capability readiness are separate checks. If the primary database, instance ownership, or a required module is unready, writes depending on it are not exposed. Failure of optional Redis or a plugin affects only capabilities declaring that dependency. Status interfaces report desired/observed, revision, the latest error code, and needs-restart. Detailed diagnostics are returned only inside the management boundary. Default structured logs include operation_id, module, and data source; an external monitoring service is not mandatory.

### 4.5 Commit Admission and Effective Control Changes

The Host provides a commit gate for managed writes. The initial release may use one Host-wide gate. Later partitioning by capability is allowed only if it preserves the same semantics. The gate protects the short commit phase, not plugin computation outside the transaction. It is a runtime protocol trusted modules must follow, not a security sandbox for arbitrary Go code.

An ordinary commit first acquires shared admission, confirms that the capability is open, and checks current authorization, grant, provider generation, binding revision, and processing-chain configuration version. It then enters the target source's transaction or atomic operation, locks and checks the epoch or fencing record, and verifies required business dependencies. Admission is held until commit or rollback has a known outcome. A version change invalidates an old plan; the plan must not simply be relabeled with new versions and continued.

For disabling, authorization revocation, implementation reselection, or switching a data source affecting writes, the management path first closes related new admission, acquires the exclusive gate, and drains committers that already hold shared admission. It then commits control-record CAS updates, publishes the corresponding runtime state while still exclusive, and finally opens capabilities allowed by the new rules. If multiple gates are involved, acquire them in fixed key order. The initial single-gate design needs no cross-gate coordination.

Durable registration of a change request means only acceptance. New `desired` state exists after the configuration CAS commits, but it is still not necessarily effective. Report the change as `effective` only after all old commits have ended, the control update is confirmed committed, and the new admission state is installed. No new managed commit using old authorization may therefore be accepted after revocation becomes effective. Previously completed business facts are not retroactively retracted. Plugin resource cleanup is reported separately: “new writes prohibited” must not be described as “code safely unloaded.”

If the control commit outcome is unknown, runtime-state publication fails, or an old operation may still commit, keep related admission closed. Report the management operation as `pending-reconcile` or `failed` according to the outcome, and mark the capability's observed state `blocked` or `needs-restart`. A specific mutex may be released for diagnostics, but the admission block required by persistent recovery state must remain. Switching or reopening admission may continue only after reconciliation and confirmation of current ownership. Timeout does not justify restoring old authorization.

The common lock order is: commit gate → database transaction → epoch or target-source fencing record → control and business records in deterministic order. Management follows the same order. Do not wait for a gate while holding database locks, or upgrade a held shared gate to exclusive. Business transactions do not nest management changes; submit management operations separately after the transaction ends. Transactions, draining, and lock waits are bounded. Failure retains a diagnosable blocked state rather than bypassing the barrier.

An unknown commit outcome may be transferred to the recovery coordinator so the in-memory gate can be released, but the affected capability must remain blocked. Other instances must also pass the target source's ownership barrier and receipt reconciliation; release of a local mutex is not proof that old commits have ended. Trusted modules writing directly outside the framework no longer receive this protocol's guarantees. Such writers must be covered by explicit ownership and operational constraints.

<a id="section-5"></a>

## 5. Data Processing and Plugin Extension Points

### 5.1 Processing Stages and Extension Boundaries

Plugins primarily extend business capabilities around data. Their logic runs in Go modules or Wasm processors; it does not have to be written as database stored procedures.

| Stage | What plugins can do | Commit and authorization boundary |
| --- | --- | --- |
| Input/collection | Parse, normalize, and import external data | Enter through application commands and follow owner and idempotency rules |
| Validation/transformation | Validate business rules, calculate, transform, and generate change plans | The Host validates and commits; arbitrary modification of other data is prohibited |
| Derivation/tasks | Aggregate, index, report, notify, and perform domain operations | Execute through durable tasks/events when needed; manage external side effects separately |
| Query/projection | Filter, combine, calculate statistics, and transform formats | A presentation extension does not automatically receive database-wide access |
| Presentation | Pages, forms, editors, menus, and components | Read public interfaces and submit business commands; do not connect directly to databases |

### 5.2 Extension Contracts and Implementation Selection

An extension point declares its ID, version, inputs and outputs, composition mode, execution budget, failure rules, and resource cleanup. Select a single implementation, ordered pipeline, multi-provider aggregation, or event observation according to the use case; a single priority field cannot represent all these semantics.

Replaceable default implementations also use public contracts. Actual selections are saved in the primary database, and deployment procedures or controlled management commands update bindings. Plugins cannot take over protected flows by declaring a high priority. Updating a binding is not an authorization change.

The application decides which processing and presentation points to expose. Unexposed internal implementations still require an application release. The framework does not allow arbitrary plugins to patch every module directly.

Validation and write-processing chains reject failures by default; they do not automatically skip a failed plugin and continue committing. Optional query projections or UI may use an application-declared default implementation or error placeholder, but fallback must not bypass required validation or authorization. A call plan fixes the binding revision, processing-chain config revision, and every provider generation, and checks them again at commit. Even if an old provider remains enabled, new writes from its old plans are not accepted after implementation reselection.

<a id="section-6"></a>

## 6. Plugin Distribution, Execution, and Updates

### 6.1 Three Initial Delivery Forms

| Form | Applicable capabilities | Installation and updates |
| --- | --- | --- |
| Built-in Go module | High-performance business logic, database adapters, system integration, and trusted extensions | Compiled into the application distribution; code updates require a matching binary release |
| External Wasm processing plugin | Data validation, transformation, computation, and bounded command/query extensions | Installed as an independent artifact and activated after validation; no OS process per plugin |
| External React plugin | Pages, components, query presentation, and action entry points | Built independently and loaded at runtime; page refresh is allowed in the initial release |

An optional process provider may be used when large native libraries, full OS capabilities, or a separate crash boundary are genuinely required. This does not make every plugin a resident service. Native Go dynamic libraries and Yaegi are not the initial release's common distribution path.

### 6.2 Initial Wasm ABI

Use a bounded request/response processor ABI. Requests carry the contract version, invocation ID, generation, input, and application-defined data snapshots; responses return results or bounded change plans. JSON is the initial control envelope. Binary content follows its contract, without requiring all internal application data to become JSON.

The first ABI is `processor/v1`, using the WASI Preview 1 command entry point `_start`. Stdin contains one byte-limited UTF-8 JSON request ending at EOF; stdout permits exactly one complete JSON response. Logs use bounded, redacted stderr. A nonzero exit, malformed/additional response, excessive output, or cancellation is a failure. Encode 64-bit integers as decimal strings and binary values in size-limited base64 fields, without changing internal application data forms. Read-only queries use SDK-defined named host imports; do not mix an undefined bidirectional protocol into stdin.

The Host caches compiled results and creates and reclaims a bounded instance per call. Memory, input/output size, concurrency, execution time, and caches all have budgets. Explicitly enable wazero context termination, and require host imports themselves to observe deadlines and exit rather than limiting only guest instructions. F0/F1 use real Go plugins to validate the chosen toolchain, WASI entry point, and import signatures; handwritten Wasm or mock guests are not substitutes. F2a freezes the processing ABI after exact Schemas, exception tests, and the performance budgets in Section 10 pass. F3 gathers full runtime evidence on all four platforms. Failure on any target requires contract or implementation adjustment; ABI freeze does not replace platform acceptance. More complex resident or streaming ABIs are designed separately later.

By default there are no database connection strings, master keys, arbitrary filesystem directories, or network sockets. The first processing ABI exposes only approved named read-only queries. Writes can only be returned as change plans for Host validation and commit. Each query obeys the Host-retained InvocationContext in Section 9 and the target owner's access rules. The Host records source, version, and permitted consistency use in the dependency set; guest-reported versions alone are not trusted. Host-exported capabilities must be explicit. Wazero context termination and memory limits require correct configuration and acceptance; in-process Wasm must not be described as full OS isolation.

Direct business commands or external side effects require a separate execution contract, idempotency keys, and recovery states. Processor timeout, cancellation, or snapshot conflict cannot retract host-call side effects that already occurred. Do not mix such calls into the default pure processing chain.

This model suits CPU computation and business rules. Arbitrary Go packages, cgo dependencies, or complete system services are not guaranteed to compile and run unchanged. The framework first provides one working plugin build chain; it does not promise that all languages and SDKs mature simultaneously.

### 6.3 Artifacts and Versions

```text
plugin-artifact/
├── plugin.json
├── integrity.json
├── processor.wasm       # Optional dynamic processor
├── public/              # Optional public Web resources
├── contracts/           # Optional public contracts
├── migrations/          # Migration sets included as needed and reviewed for trust
└── README.md
```

The manifest declares a stable ID, version, Host/ABI/Web SDK ranges, contributions, required data capabilities, data-source requirements, and configuration. Actual grants, bindings, and activation state are maintained in the database; plugin-reported authorization is not trusted.

Production installation accepts built artifacts and does not run arbitrary npm or Go source builds. Validate paths, sizes, digests, origin, and compatibility. Digests establish content integrity; origin trust or signatures are defined separately. Complete signing and revocation procedures before public distribution.

Dynamic installation proceeds as follows: validate artifact → durably publish immutable content by digest → save the release and staged operation → prepare migrations/compiled candidate → close relevant commit admission and drain short commits under Section 4.5 → commit activation selection using revision and update the runtime graph → reopen new admission and complete old-instance resource draining. The database references only artifacts whose durable publication has completed; staging directories are not entry points. The artifact adapter handles cross-volume publication, Windows file occupation, and crash windows. Unreferenced staging/orphan files may be collected under the retention policy; retain old resources referenced by running instances or browser releases still within their validity window.

Browser compatibility and resource retention have bounded windows; they do not wait for every browser to release resources voluntarily. Old pages beyond the window receive refresh/incompatibility results and cannot prevent artifact collection indefinitely. Active backend instances must drain before their resources are released; a drain timeout is a failure/restart-required condition.

Old and new code may overlap only when the data schema is compatible and the owner permits it. Otherwise, close related reads/writes and drain first, then migrate and activate. Report artifact, database selection, and actual runtime outcomes separately. Missing artifacts, digest mismatches, or uncertain migrations cause blocked state; do not substitute an arbitrary package with the same name. Do not claim a new instance is enabled before it is ready. On restart, reconcile operation records and actual state; a historical enabled database flag does not prove an instance still exists. Built-in Go modules can only be selected from implementations compiled into the current binary; installing a manifest cannot introduce native Go code that is not there.

Host API, processing ABI, Web SDK, application data contracts, and configuration schemas each declare compatibility ranges. Reject activation when required runtime implementations are incompatible. New capabilities introduced by an upgrade do not automatically expand grants; major-version changes require explicit adaptation or migration. Version numbers only filter candidates; public SDKs must also pass fixed compatibility examples. F4 publishes exact dependency locks, deprecation/migration guidance, and a support matrix.

<a id="section-7"></a>

## 7. Default React Frontend and Headless Applications

The default TypeScript + React application template includes routing, layout, themes, an API client, query state, error handling, and plugin mount points. It is a development starting point, not a requirement to retain the same pages or data structures.

A production distribution may include built static assets through Go embed or serve them from an independent static service. The backend does not require Node.js at runtime. Headless mode disables Web resources and contribution services while retaining the primary database connection and application modules.

The frontend queries public database projections through application APIs and changes state through commands. Database schema, business/API contracts, presentation configuration, and plugin settings evolve separately. Do not send tables, ORM entities, or secret fields directly to the browser.

```text
Persistent data → query/projection interface → React page or presentation plugin
UI action → application command → validation/processing plugin → database transaction → post-commit notification
```

Publish notifications representing business facts only after successful data commit. SSE/WebSocket may push changed versions followed by a query for the current projection. Applications declare transient streams and progress separately; do not present them as durable commits.

### 7.1 API and Change-Subscription Contracts

Go net/http supplies the underlying HTTP protocol, and applications expose versioned commands/queries. The core does not generate CRUD for every table automatically. Validate requests and responses at boundaries, defining null handling, UTC timestamps, byte encoding, and decimal strings for integers outside JavaScript's safe range. Queries have pagination, request/response body limits, and deadlines. Errors carry a stable code, request_id, optional operation_id, and retry indication, distinguishing conflict, unavailable capability, incompatible version, and outcome awaiting reconciliation. Error text is not a machine contract. Asynchronous management operations return operation_id and support querying desired/observed state and step outcomes.

Source snapshots and subscription cursors must connect consistently: register the subscription and buffer bounded notifications first, then obtain the corresponding snapshot and supplement later changes; or use an equivalent snapshot/cursor interface from the same source. Disconnection, queue overflow, or an expired historical cursor explicitly requires a new snapshot. Do not assume clients receive every event. Subscriptions continuously enforce the selected authorization rules and are cancelled on navigation or plugin unloading. The first release allows “invalidation notification → re-query” and does not require unlimited event retention.

### 7.2 Frontend/Backend Release Consistency

The Host provides a versioned contribution manifest containing compatible application API versions, plugin release digests, generation, binding revision, and immutable frontend asset URLs. Full-stack plugins use compatible backend/processor/UI version combinations and report loading state separately for both sides. Manifest caches require revalidation; content-addressed static assets may be cached long term. Old manifests must not reference mutable files whose bytes have been replaced.

Mutation requests from old pages carry their contract/binding versions, which the server checks independently. Incompatible requests receive explicit refresh or conflict results rather than execution under old rules. Read-only presentation may continue within declared compatibility ranges. The SDK checks actual release/generation on asynchronous responses arriving after unloading; component ID alone is insufficient to establish that a response remains valid.

Trusted external UI uses ESM with a controlled shared-runtime/import map, sharing React, ReactDOM, and Web SDK instances. Plugin builds externalize those dependencies and every used subpath, including `react/jsx-runtime` and `react-dom/client`. Do not load multiple incompatible shared runtimes simultaneously.

The two independent workspace plugins share hooks, context, theme and routing with the shell. The [F2b Web SDK v1 baseline](web-v1.md) locks the runtime tuple, SDK, contribution schema and browser scenarios after [native compatibility checks](f2-acceptance.md). Other browser versions and distribution support require their own results.

Pages, forms, editors, and components are examples of extensions. Docker and specific cards are not the framework's main development path. Exposed UI implementations can be installed and replaced independently without rebuilding a deployment container image; page refresh is allowed in the initial release.

<a id="section-8"></a>

## 8. Databases, Transactions, and Persistence Architecture

### 8.1 The Primary Database Is Required Infrastructure

Each Host selects one PrimaryDatabase to maintain framework control facts: a SQLite file by default, or a supported PostgreSQL deployment. The framework does not offer normal operation without a database. Applications without users still have a database, but no user/tenant tables are created automatically.

Primary storage maintains configuration, CAS version updates, activation selections, and recovery records through a semantic ControlStore interface that does not require callers to execute SQL. This gives framework control state one authoritative source; it does not restrict an application to one database. Initial primary-store implementations are SQLite/PG. Redis as primary storage requires separate validation of durability, atomic updates, and recovery contracts; offering Redis as an application data source does not automatically place it in the primary-store support matrix.

The primary database may also contain ordinary application data. Applications requiring configuration/authorization/mandatory audit in the same transaction should place those records in the same database. Do not split a SQLite control store from an external business store by default.

Minimal control records cover Application and schema versions, module/plugin releases, desired activation, configuration revisions, capability approvals, extension bindings, and operation recovery. Tasks, audit, and reliable events create records only when those features are selected; all subsystems are not included by default.

Proposed logical records follow. Physical tables may be combined, but unique keys and revision semantics must be explicit. These are framework metadata, not a business-model template:

| Record | Main contents |
| --- | --- |
| `fons_meta` | Application identity, framework version, and initialization state |
| `module_configs` | Module identity, configuration contract/revision, and secret references |
| `plugin_releases` | Plugin identity, release digest, manifest, and managed artifact location |
| `plugin_activations` | Desired state, selected release, generation, observed state, and timestamps |
| `capability_grants` | Approved plugin capabilities and grant revision; independent of business-user tables |
| `extension_bindings` | Extension point, selected implementation, and binding revision |
| `runtime_operations` | Installation/upgrade steps, idempotency keys, failures, and recovery information |
| `schema_migrations` | Driver, owner, migration ID, checksum, and execution state |
| `data_sources` / `data_source_bindings` | Named-source declarations, capabilities, secret references, module bindings, and revisions |

Business-command receipts are maintained by the actual write source under Section 8.4. Durable task/outbox/inbox records accompany their modules and need not all reside in the primary database.

Minimal bootstrap configuration locates the database; the database stores runtime selections. The in-memory runtime graph is a validated derivative. There is no global transaction covering database commit and runtime-graph application, so record and reconcile their outcomes separately.

### 8.2 Default SQLite and Multiple-Database Support

| Storage | Role | Delivery boundary |
| --- | --- | --- |
| SQLite | Default embedded primary store and small application data | Initial release; prefer a CGO-free driver, local single-machine files, and explicit write-concurrency/backup behavior |
| PostgreSQL | Server primary store and higher-concurrency/domain data | The second initial-release adapter, with its own SQL dialect, migrations, and acceptance |
| Redis | Optional key/value, counter, Stream, and application-state source alongside SQLite/PG | Initial on-demand adapter target; separately declare caches, disposable derived data, and durable facts, and validate atomicity, TTL/eviction, and durable recovery. The initial release does not promise Redis as a replacement ControlStore primary |
| MySQL | Later primary store or application source | Claim support only after adapters, migrations, and tests are complete; MariaDB is not automatically equivalent |
| Other sources | Documents, objects, files, time series, external systems, and others | Provided through module capabilities alongside the primary database; a SQL transaction interface is not mandatory |

SQLite should use a pure Go implementation such as modernc.org/sqlite, bounded connections/write queues, busy timeout, and journal settings suitable for the deployment. Validate WAL, locks, and backups against actual driver semantics. SQLite is not placed on a shared network filesystem by default, and multiprocess file sharing does not replace a multi-Host design.

For PG, database/sql with a pgx adapter is suggested. Framework control storage uses semantic interfaces and explicit dialect implementations, not ORM-generated upgrade guesses. Applications may select query builders or ORMs internally; plugins are not forced to use a common ORM.

Changing driver does not imply compatibility. Parameters, JSON, timestamps, constraints, upsert, locks, transaction isolation, and DDL differences need separate treatment. Switching an existing primary database requires explicit import/validation tools, not merely a DSN change.

### 8.3 Multiple Data Sources and Data Ownership

**Running multiple databases simultaneously is an explicit framework capability.** DataSourceRegistry manages several named sources. Framework primary storage selects one; applications may concurrently use several SQL, Redis, and other stores. Registration and module bindings reside in the primary store; connection secrets resolve through controlled sources.

| Registered information | Responsibility |
| --- | --- |
| source_id, driver, owner | Stable source identity, implementation, and management responsibility |
| connection_ref, namespace | Connection-secret references and data namespace; do not scatter plaintext credentials through plugin configuration |
| capabilities | Adapter-verified SQL transactions, key/value, atomic counters, Stream, and other capabilities |
| resource_budget | Connection, concurrency, timeout, batch, cache, and total-resource budgets |
| config_revision, generation | Configuration changes and the identity of one actual connection instance |
| Health and binding requirements | Source state, consumer modules' required/optional dependencies, and explicit degradation rules |

Modules declare required capabilities; the Application chooses source_id bindings. For example, a business Repository binds to postgres-business and a counter service to redis-realtime. SQL, key/value, and Stream use their own interfaces. Redis need not simulate SQL, JOIN, or general transactions. Wasm/frontend callers still receive only approved business queries/commands, not arbitrary source selection or database-wide access.

The proposed combination can be represented for import as follows. The first primary-store connection still comes from bootstrap configuration; after import, database registrations and bindings are authoritative:

```yaml
primarySource: control
dataSources:
  control:
    driver: sqlite
    location: ./data/fons.db
  business:
    driver: postgres
    connectionRef: secret:business-db
  realtime:
    driver: redis
    connectionRef: secret:realtime-store
bindings:
  fons.control: control
  catalog.storage: business
  catalog.counter: realtime
```

Another combination binds fons.control and catalog.storage to the same PG source, with Redis added when needed. Neither combination requires MySQL to be enabled as well, nor a separate database per plugin.

Connections initialize on demand. Shared sources have one owner and consumer references; disabling one plugin cannot close a pool still used by other modules. Budgets constrain each source and the global total. A connection-configuration update validates a candidate first, switches bindings using revision, and drains old handles. In-flight operations retain their original source generation and cannot replay automatically into a new database. Moving actual data requires an explicit migration, not a transparent connection rebuild.

A required-source failure prevents dependent capabilities from becoming ready or accepting corresponding writes. Optional sources degrade only as the application declares. Redis may be a cache or own business facts: applications must declare authority, expiration, eviction, and durability requirements. Cache configuration must not accidentally remove durable facts, and Redis unavailability must not weaken authorization. External databases may run on other hosts. Four-platform acceptance covers Go client connectivity, not embedded or native distribution of every database server.

The data owner owns structures, migrations, write rules, and public interfaces. PG may use schemas for namespaces; SQLite uses controlled table names or separate databases. A schema/prefix is not itself authorization isolation. Prefer public business interfaces across owners; do not expose private table names through public SDKs.

Browsers and Wasm plugins receive neither primary-database credentials nor a global SQL executor. Trusted Go modules may access data through named Repositories and controlled transactions. In-process code shares trust; hiding a connection object does not isolate malicious modules.

Data may use custom tables, documents, bytes, file references, or time-series structures. The framework defines control metadata and service boundaries only. It does not require every business record to carry user_id, tenant_id, or a common BaseEntity.

### 8.4 Processing Plugins and Transactions

Trusted Go domain modules may perform local validation and writes in short transactions. Every related Repository must use the same transaction connection. Network operations, long calculations, and arbitrary plugin waits do not occupy database write transactions.

External Wasm processing uses this default flow:

```text
Read versioned data snapshots
 → execute bounded processors outside the transaction
 → obtain result/change plan
 → Host validates writable scope and result
 → begin short transaction, lock/check same-database dependencies, CAS-write and increment revision
 → commit application changes and mandatory audit/events together
 → notify the runtime graph and frontend
```

For known records in the same database, the adapter verifies dependencies and performs CAS writes/version increments inside the transaction. PG can lock in deterministic order; SQLite requires suitable write transactions and busy/snapshot-conflict retries rather than simulated row locks it does not have. A plain SELECT comparison followed by writing does not prevent concurrent overwrites. After conflict rollback, recomputation is bounded by the contract.

“Record does not exist,” “count below limit,” and range/set queries cannot be protected merely by locking rows already read. The query owner provides aggregate/set revisions advanced by every related write, or revalidates the predicate in the commit transaction using constraints and suitable isolation/serialization. The Host registers the complete dependency set, not just output records. Queries lacking these guarantees cannot enter strongly consistent change chains.

There is no default consistent snapshot across data sources. A query revision or snapshot identity establishes which version was read; it does not make “check source A's version, then commit source B” atomic. Source A may change between the two actions.

A default strongly consistent change chain requires every read condition deciding whether commit is allowed to be verified and protected by the actual write transaction domain in the same transaction or equivalent atomic operation. Cross-source data can only be reference input whose staleness the contract explicitly permits; it cannot by default constrain balances, quotas, uniqueness, authorization, or other conditions that must hold at commit. Applications requiring cross-source constraints supply validated reservation, conditional-command, or staged-transaction protocols with failure, compensation, and unknown-outcome handling. The framework does not present these as a general cross-database transaction.

The query owner declares source, version meaning, and permitted consistency use in its contract; the Host records actual dependencies. Plugins cannot omit dependencies or classify constraint reads as reference data themselves to weaken Host commit checks. A query with neither a validation mechanism nor declared permissible staleness cannot enter a strongly consistent change chain.

Applications define change plans' business meaning. There is no generic interface for plugins to modify an entire database. Execution and commit both check caller/execution identity, resource scope, current grant/provider generation, binding revision, and processing-chain config revision. Write transactions check host_epoch or target-source fencing. Commit admission and revocation follow Section 4.5, and business authorization follows Section 9; a one-time cached permission check is insufficient. Disabling, reselection, or revocation prevents old results from bypassing admission.

Business, configuration, or authorization changes requiring same-database atomicity commit with mandatory audit; audit failure rolls back. This requires the same participating source and connection, not multiple named handles presented as one transaction. Different sources, files, email, and external commands have no default global transaction. Use explicit tasks, idempotency, reconciliation, and compensation. Opening writes after control-configuration changes must also obey the commit-admission protocol in Section 4.5.

For example, when PG stores business facts and Redis stores cache, commit facts and required outbox in the PG transaction, then update/invalidate Redis. Redis failure permits cache retry/rebuild, not a claim that both databases committed together. If Redis owns another type of business fact, that source defines its own atomic mutation, idempotency, and recovery; applications explicitly declare cross-database query/write consistency.

Cache updates carry source generation and business revision. Reject older versions before writing, and represent deletion with identifiable tombstones or invalidation to prevent stale retries reviving deleted values. Invalidation/rebuild defines an allowed staleness window and applies the same version protection to loaded results. Cache recovery does not change the authoritative business source.

#### Unknown Commit Outcomes and Command Idempotency

Retryable durable commands use a stable operation_id, request digest, and idempotency key within the application/command scope. The same ID and digest returns the same result; the same ID with different content conflicts. Atomic receipts and business facts are written in the same transaction of the same source, recording results or references. A runtime_operations record in another control database cannot replace this receipt.

The digest includes command contract version and target scope. Receipt lookup and replay still apply current access rules; guessing operation_id does not grant access to another call's result. Applications without user accounts still obey the command's declared public or deployment-capability boundary.

When connection loss makes commit uncertain, report an outcome awaiting reconciliation and let the client query by operation_id. The public error code is COMMIT_UNKNOWN; management state is pending-reconcile, while task state uses unknown according to its contract. After regaining the source, reconcile using receipt uniqueness and the same idempotent execution path. Do not replay into another source just because a receipt is temporarily absent. Cross-source steps each have receipts and recovery state. External effects without idempotency/result lookup remain unknown for application reconciliation. Receipt retention covers the permitted retry window; do not clean records while continuing to promise old keys remain effective.

### 8.5 Events, Tasks, and Derived Data

The core may provide in-process events. Enable outbox/inbox when reliable delivery across restart is needed. Business facts and outbox commit together, followed by dispatch. Consumers deduplicate by event_id and consumer. This provides at-least-once semantics, not end-to-end exactly-once email, Webhooks, or cross-database operations.

Consumers deduplicate using stable consumer and event IDs. If event IDs are unique only within a source, include source identity in the unique key. The same identity with a different content digest is a conflict, not a successful redelivery.

When consumer effects reside in one transactional source, inbox deduplication and the effect must commit in the same transaction there. Concurrent consumers coordinate through unique constraints, and rollback also rolls back deduplication. Do not commit “consumed” before business changes, or commit business changes before separately registering deduplication. Acknowledge consumption success only after this transaction is confirmed committed; reconcile uncertain outcomes through that source's receipts.

Asynchronous consumers may save inbox and a recoverable pending task together, then acknowledge durable receipt. That acknowledgment does not mean the business effect is complete; the task continues reporting its own state. Each cross-source, email, or external-call step uses a stable idempotency key, target receipt, or status query. Without idempotency/reconciliation, retain `unknown`; an inbox record does not prove the side effect completed or is safe to retry.

Inbox and target-receipt retention cover allowed event redelivery/replay windows. After cleanup, reliable deduplication of old events is no longer promised. These mechanisms retain at-least-once delivery semantics, not end-to-end exactly-once external effects.

Tasks save required definitions, state, idempotency keys, and recovery checkpoints, recording the original initiator and approved execution identity separately. Queues and concurrency are bounded, and tasks reuse the Host by default rather than receiving individual processes. Scheduled pure computation does not require a user account. Execution/retry revalidates execution policy under Section 9; credentials use application-approved execution identities.

Durable tasks also save attempt, execution host_epoch, processor release, and start/completion information. Claiming uses atomic state transitions; an in-memory queue does not prove execution. On restart, a running task follows its contract for idempotent retry, status query, or unknown. Changing processor versions requires compatibility rules; arbitrary old tasks cannot automatically replay with new logic. Periodic tasks declare timezone and missed-trigger handling. Retries have backoff, count/time bounds, and diagnosable terminal failure states.

Outbox and consumer replay coordinate using event version, aggregate revision, and idempotency records. Consumers requiring order reject old versions and handle gaps; cross-module global ordering is not promised by default. Even a single Host must prevent concurrent workers from claiming twice or repeating non-idempotent effects after restart.

Derived data identifies its source version and owner. Untraceable caches do not replace authoritative facts. High-frequency time-series and retention policies belong to their data modules; Timescale is not a startup requirement for every application.

### 8.6 Migrations, Rollback, and Backup

Maintain migration ledgers by framework, application, and plugin owner, with driver-specific migrations and locking. Applied scripts cannot change silently; a checksum mismatch stops upgrade. Transactional and nontransactional DDL have separate execution/recovery procedures. MySQL and similar systems cannot inherit PG's transactional DDL guarantees.

The Wasm runtime exposes no arbitrary SQL/DDL. Trusted installation paths validate migration owner, dialect, and permissions for new structures. Reject activation if required storage capabilities are absent rather than falling back to superuser execution.

Code releases, configuration versions, and data schemas have separate compatibility. Expand, backfill, switch, then contract. Destructive changes require explicit maintenance windows and recovery plans. Disabling retains data; purge is separate. Rolling back code does not roll back data or external effects.

Backups cover primary and additional databases, master-key recovery material, required artifacts, and file references. SQLite uses supported consistent backup or controlled shutdown copying, not a copy of the single database file while WAL writes continue. Verify restoration in isolation; do not run purge acceptance against production databases.

Initial cross-source recovery points use maintenance windows: stop related writers/tasks → drain → fix the Application/source/release/schema/key-id manifest → take consistent backups of each source → verify and record completion. Include every related writer. If external systems keep writing without compatible snapshots/watermarks, independent backups cannot be described as one consistent recovery point. Redis caches may be rebuilt as agreed; Redis business facts require backup and verified recovery guarantees.

During restoration, keep admission and scheduling closed. First perform read-only validation of manifests, artifacts, keys, and source versions; obtain ownership and complete a new host_epoch barrier under Section 4.2; then reconcile unresolved operations/external effects, perform required migrations, and finally open services. Additional-source writes still require their own ownership transitions. Mismatched state files, databases, or artifacts prevent readiness. Restoring the primary database cannot automatically rewind external systems to the same point in time.

<a id="section-9"></a>

## 9. Invocation, Identity, and Trust

### 9.1 Entry Points and Trust Boundaries

Business interfaces may be explicitly public or use API keys, user sessions, machine identities, or custom policies. Applications decide what they need; multitenancy is not assumed. Identity, resource resolvers, and audit exist only when the corresponding modules are selected.

Host trust in plugin code is separate from business-user permissions. Applications without users manage plugins through controlled entry points such as deployment configuration/local CLI; this does not enable remote code upload. Application actions and reserved-path access rules must be explicitly declared. Entries lacking access declarations are not registered.

Remote management is disabled by default in the initial release. The local CLI accesses a running Host through OS-protected local channels: a restricted Unix socket on Linux and a named pipe limited to specified principals on Windows. Offline migration/repair first obtains exclusive instance ownership. Enabling remote management requires separate deployment credentials and TLS/trusted-proxy configuration, independent of business-user tables. Listening on loopback alone is not authentication.

Business HTTP and management entry points are configured separately with explicit access modes. Browser-cookie identity requires CSRF and origin handling. Cross-origin access and proxy forwarding headers trust only configured sources. Management credentials and database secrets use references and key-id. Rotation retains necessary decryption versions and validates recovery. Resetting configuration cannot conceal unreadable data after key loss.

Built-in Go and trusted same-page React code share Host/page trust. Wasm restrictions depend on actual host imports, WASI preopened resources, and budgets. High-risk system operations or strong isolation use appropriate controlled providers. SDK declarations are not OS security boundaries, and an unimplemented isolation mode must not silently degrade to trusted execution.

### 9.2 Invocation Context

All business commands, queries, plugin calls, and task executions carry an `InvocationContext` created and propagated by the Host. It expresses the invocation's identity, resource scope, and authorization basis without requiring user, role, or tenant tables. Applications without account systems still use explicitly declared public access, deployment capabilities, or task execution identities. Entry points without access modes are not registered.

| Field or semantic | Origin and use |
| --- | --- |
| `invocation_id`, `request_id`, optional `operation_id` | Host correlation of call chains, diagnostics, and durable commands; operation identities themselves grant no access |
| Invocation source and initiator | Authenticated at entry or created by an explicit public policy; background tasks record the original initiator for traceability |
| Actual execution identity | Business identity or approved task identity for this execution; separate from the original initiator and not selectable from a request body |
| Resource scope | Application-defined objects, projects, data domains, or optional tenants, resolved through trusted resolvers and policies rather than trusting client-supplied scope |
| provider, release, generation | Set by the Host from the actual invoked provider; Wasm cannot select its plugin identity or impersonate other instances |
| Authorization and capability versions | Current business-policy, plugin-grant, and related configuration versions used for admission checks and revocation coordination; cached versions are not permanent authorization credentials |
| deadline, cancellation, and call-chain correlation | Cover nested commands, queries, host imports, and resource access; downstream calls cannot implicitly extend upstream budgets |

The Host retains the complete context. Invocation identifiers and required business fields sent to Wasm or browsers are not mutable authorization authorities. Sensitive identity attributes are not automatically disclosed by using the SDK. Trusted in-process Go modules follow framework entry-point and context-propagation conventions; this is not isolation from malicious Go code.

### 9.3 Intersection of Business Authorization and Plugin Capabilities

A controlled plugin invocation's permitted scope is constrained simultaneously by the current business call's policy, the plugin's current grant, the target owner's public-operation contract, and resource scope. Approval to invoke a named query permits requesting that interface, not querying arbitrary objects. Declaring a capability in a manifest, selecting a plugin as provider, or including a resource ID in a request does not replace actual authorization.

Authorization is enforced at these boundaries:

1. The entry point resolves identity, checks whether the caller may request the command/query, and creates trusted context.
2. Initial snapshot acquisition and every named host import check access to target objects and returned fields and record required version dependencies.
3. Nested commands, queries, and cross-owner calls propagate the same identity source and constrained resource scope while applying the target owner's policy. An internal module origin must not implicitly switch to system privileges.
4. Before committing changes, recheck write targets, current authorization, and plugin grants, coordinated with commit admission, revocation gates, and transaction rules. A successful processor response does not authorize its plan to commit.
5. Returning results, reading command receipts, and resuming subscriptions apply current access rules; old invocation IDs/cursors do not bypass permission changes.

When extra resources genuinely require an application-service identity, the Application declares the specific execution identity, delegable operations, resource scope, and invocation conditions. Plugins cannot request delegation for themselves. Audit-enabled applications record original initiator and actual execution identity. Permissions from different identities must not expand through an implicit union.

Same-page React plugins share page trust and the user's session. Browser-supplied `plugin_id`, release, or component ID may support compatibility checks and diagnostics, but do not prove which plugin originated a request or reliably isolate plugin permissions. The backend independently enforces business identity and resource rules. Restricting untrusted UI origins requires a separate isolated-runtime and message-authorization protocol; SDK wrappers cannot simulate that security boundary.

### 9.4 Task Identities and Authorization Changes

Durable tasks record original initiator, approved execution identity, and task contract separately. Authorize at enqueue, then resolve required credentials and check current policy again at execution/retry. User information or permission snapshots saved at enqueue are not indefinite execution authorization. Persistent deployment tasks receive explicit application-approved task identities and bounded capabilities, with separately declared validity, revocation, and recovery rules.

Authorization revocation and change commits are ordered by Section 4.5. Old writes already admitted must end or be proven unable to commit before revocation is reported effective. After completion, old context cannot obtain new query, subscription, or write admission. Revocation separately reports request acceptance, saved desired policy, and actual effectiveness. Plaintext already returned cannot be retracted; existing external effects follow their own reconciliation contracts.

When authorization and business facts in the same database require atomic coordination, use the same transaction with required locks/version checks. When authorization is in the control store and facts in another source, do not claim atomic revocation across both databases. Use target-source commit gates, fencing, or controlled draining, and report revocation complete only after old writes are confirmed invalid. Combinations lacking this guarantee cannot expose operations that require immediate revocation.

Long-lived subscriptions check access before sending data again and when authorization changes. Invalid authorization stops further delivery and releases resources. Unavailable primary storage, failed identity resolution, or unconfirmed current grants must not degrade protected operations to public.

Business authorization modules declare policy-change notification and version-check mechanisms. External identity/permission services have explicit invalidation windows. External policies unable to participate in immediate revocation must not be described as zero-latency revocation. Authorization acceptance is in Section 14.

<a id="section-10"></a>

## 10. Resource Budgets and Performance Validation

The default topology is **one Go process + one SQLite file**, with optional Web static assets. Building React during development requires Node; the production backend does not. Wasm runtime initializes only when its plugins are enabled, and compilation caches, instances, and concurrency are bounded.

Redis, external message queues, database servers, plugin sidecars, and separate Node backends are not default requirements. Disabled optional modules create no tables, connections, pollers, or resident tasks. Logs, history, tasks, events, idempotency records, and artifacts all have retention/cleanup rules covering their promised retry and compatibility windows.

Resource optimization uses streaming reads, bounded pagination, connection budgets, short-transaction batching, backpressure, lazy loading, and reclaimable caches. Batching must not weaken post-commit ACK, revision, or visibility guarantees. Reaching a limit produces an explicit error or backpressure, not an implicit switch to unbounded resources.

### 10.1 Budgets and Baselines

F0 risk prototypes record initial costs. F1 establishes budgets and measurement methods with fixed hardware, data scale, and workloads. Unimplemented capabilities retain prototype budgets, with actual measurements updated as F2a–F2c deliver them. F3 validates combined workloads and long-running operation. No unmeasured “only a few MB” promises are supplied now.

| Object | Minimum recorded metrics |
| --- | --- |
| Host baseline | Headless/Web RSS, CPU, startup time, files/handles, and disk growth |
| Data sources | Per-source/global connections, wait queues, timeouts, read/write latency, and recovery time |
| Requests/tasks | Input/output limits, queue lengths, concurrency, cancellation latency, retry/backoff bounds |
| Wasm | Artifact/compilation-cache sizes, instance memory, instantiation cost, peak concurrency, and termination/reclamation time |
| Retained data | Growth and post-cleanup storage for logs, outbox/inbox, receipts, task records, and artifacts |

Performance reports separate Host cost from total deployment cost. Additional providers, external databases, and build tools cannot be compared using different accounting boundaries. Metrics include dependency versions, hardware, operating systems, data volume, call-chain length, and concurrency.

### 10.2 Wasm Invocation Cost

Compilation caching reduces repeated compilation, not per-call instantiation, guest-runtime initialization, or JSON/base64 encoding/decoding. Before freezing `processor/v1`, compare against an equivalent built-in Go processor using the same input and business rules:

- Record cold compilation, new instances from compiled code, and complete invocation time separately.
- Measure p50/p95/p99, throughput, and error rate separately for small validation, transformation, and CPU computation.
- Cover one processor and multi-processor chains, varying input sizes, gradually increasing concurrency, and peak RSS.
- Verify bounded resource recovery after timeout, excessive input/output, memory exhaustion, and host-import cancellation.

Define acceptable budgets from representative scenarios before judging results. If a new command instance per call misses targets, first adjust invocation granularity/batching or use built-in Go. Instance reuse, resident execution, and streaming ABIs require separate state-reset, isolation, and cancellation rules; they do not silently replace the current contract.

<a id="section-11"></a>

## 11. Cross-Platform and Release Matrix

| Target | Delivery target | Required acceptance |
| --- | --- | --- |
| linux/amd64 | Native executable; optional OCI image | Database, Wasm, lifecycle, files, and network |
| linux/arm64 | Native executable; optional OCI image | Same behavior contract, native execution, and resource baselines |
| windows/amd64 | Native exe; optional service wrapper | Paths, file locks, stop signals, database, and plugins |
| windows/arm64 | Native exe; optional service wrapper | Actual native devices/trusted native runners; cross-compilation is not a substitute |

amd64 means x86-64, including AMD and Intel. Initial ARM support means arm64; 32-bit ARM is not automatically supported. Linux container images do not prove native Windows support.

Prefer `CGO_ENABLED=0` and pure Go dependencies. modernc SQLite and wazero are candidates; actual results from chosen versions determine whether all four targets are satisfied. F0 must confirm access to native Windows arm64 hardware or a trusted runner and run minimal database/Wasm validation. Successful cross-compilation or platform branches found in source do not prove support. Prototype failure requires dependency/implementation changes and records of effects on initial-release scope.

Every promised plugin capability is accepted on all four targets. Wazero compiler/interpreter implementations may vary by target, but Windows cannot silently lose processing plugins. OS-specific integrations explicitly declare platform capabilities; a cross-platform core does not make every business capability cross-platform.

Release manifests lock versions of Go, modernc/libc, PG/Redis clients, wazero, React/Web SDK, and build tools, and state minimum OS versions, database service versions, and accepted ABI combinations. Builds and runtime acceptance use the same dependency lock. Cross-platform paths, durable file publication, local management channels, and service shutdown enter each target's tests. F0 separately records the framework/SDK license. Until licensing is chosen, do not copy reference code with unclear licensing or present a directory skeleton as a distributable package.

The [F4 review](f4-freeze.md) pins the Go source contract for trusted local modules and checks module identities independently from executable selection. The [minimum matrix](f4-support.md) distinguishes a loader requirement, a source build and specific delivered bytes. [Production promotion](f4-production.md) requires separately reviewed provenance, distribution rights, compatibility and recovery evidence.

<a id="section-12"></a>

## 12. Repository, SDKs, and Scaffolding

```text
fons/
├── cmd/fons/                 # Go Host and CLI
├── core/                     # Lifecycle, dependencies, registration, admission, reconciliation
├── control/                  # Authoritative database control state and operation recovery
├── storage/
│   ├── sqlite/
│   ├── postgres/
│   ├── redis/
│   └── contracts/            # Driver capabilities and transaction/migration contracts
├── modules/                  # HTTP, configuration, tasks, events, optional identity, etc.
├── plugin/
│   ├── manifest/
│   ├── manager/
│   └── wasm/
├── sdk/
│   ├── go/
│   ├── wasm/
│   └── web/
├── web/                      # Default React app and dynamic extensions
├── templates/                # Headless, Web, and plugin projects
├── examples/
├── tests/compatibility/
└── docs/
```

Application repositories consume Go core, TS Web SDK, and plugin tools through versioned dependencies. Talus business packages do not belong in the framework. The framework has no dependency on Talus databases, SSH, or Agent artifacts.

Architecture constraint AR02 governs directory ownership and permitted import directions. Adapters implement control/storage contracts and are injected by the composition layer. Core does not import concrete drivers, Wasm, or Web implementations. Subsystem detailed designs further define interfaces and ownership. Target directories need not be created as empty packages; independent applications validate compatibility through public interfaces.

Proposed commands:

```sh
fons create-app worker --preset headless --database sqlite
fons create-app catalog --preset react --database sqlite
fons create-plugin normalizer --kind processor-wasm
fons create-plugin custom-view --kind react
fons plugin validate ./artifact
fons plugin install ./artifact
fons database migrate
fons doctor
```

These commands are design illustrations. Scaffolding generates code, contracts, migrations, and test entry points according to selections. Headless still generates primary-database initialization, and applications without users generate neither login nor user tables. Built-in Go modules, Wasm, and frontend SDKs each have explicit compatible versions.

<a id="section-13"></a>

## 13. Independent Examples and Implementation Stages

Validate contracts with representative business flows before expanding drivers, plugin forms, and runtime combinations. The framework is versioned and accepted independently. Formal Talus migration remains after F4, but representative requirements participate in early interface validation. Use redacted samples, independent test data, and contract examples, without depending on Talus production databases, SSH, or Agent artifacts or freezing its private business model into the core.

The first maintained examples are:

1. A headless data-processing service without users: SQLite saves configuration, input/results or references; independent Wasm artifacts replace transformers, covering commits, conflicts, restart, and disabling.
2. A React data-catalog application: public commands/queries, independently built/installed UI plugins, API compatibility, shared runtime, old pages, and subscription recovery.
3. Multiple-source combinations: validate a single PG source carrying control and business together, and SQLite control with PG business storage. Add Redis cache/business facts as declared and prove each atomicity/recovery boundary.
4. Representative domain flows: derive contract cases from Talus requirements such as permission changes, asynchronous tasks, monitoring queries, and reconciliation of external-operation outcomes. Implement only minimal examples needed to validate abstractions; formal migration requires the dedicated checklist in Section 15.

| Stage | Deliverables | Completion gate |
| --- | --- | --- |
| F0 design and risk prototypes | Core/SDK licensing, candidate versions/minimum OS, authorization/recovery semantics, business examples, and Wasm/UI shared-runtime/platform dependency prototypes | Record unverified assumptions, methods, and adjustment scope after failure. Confirm native devices/trusted runners for all four targets and complete Windows arm64 minimal database/Wasm smoke validation. Prototypes are not complete support promises |
| F1 minimal database foundation | Go Host, SQLite, minimal control storage/migrations, module lifecycle, local CLI, invocation context, recovery startup, and an executable headless example | Single-process startup/shutdown/restart recovery works; initial resource/latency budgets exist. Complete risk prototypes affecting core interfaces, including minimum database, Wasm, local-management-channel, and durable-artifact-publication checks across all four targets. Resolve blockers before freezing affected SDKs |
| F2a processing-extension loop | Independent Wasm project, exact processor/v1 Schemas/imports, immutable artifact installation, binding/grant, and the full snapshot → change-plan → commit flow | Install/replace processors without modifying Host source. Authorization intersection, conflict recomputation, disabling/revocation, unknown commits, and crash recovery pass. Freeze the ABI after invocation performance meets the established budget |
| F2b independent Web extensions | React template, shared ESM runtime, versioned contributions, API client, independent UI artifacts, and change subscriptions | Independent-plugin hooks/context work; old pages/caches recover; resources install independently; incompatible backend/UI combinations are explicitly rejected. Freeze the Web SDK after compatibility examples pass |
| F2c multiple sources and durable execution | PG primary/business adapters, named bindings, connection lifecycle, on-demand Redis, reliable events, and tasks | Simultaneous sources respect capability boundaries. Connection switching, old handles, ownership, revocation, and commit atomicity meet declarations. Prove Redis cache/fact semantics separately; tasks/external operations have explicit recovery strategies |
| F3 combined and platform acceptance | Independent headless/Web examples, source combinations, four-platform execution, joint backup/restoration, fault injection, and resource-growth tests | Every promised combination passes end-to-end checks; native execution evidence, performance reports, and recovery outcomes are reproducible. Failed items remain explicitly blocked |
| F4 release | Independent SDKs, binaries, optional images, templates, upgrade tools, exact dependency locks, compatibility/support matrices | Publish verified support claims only; satisfy all four targets' formal support gates and document upgrades, deprecation, budgets, and known boundaries |
| T0 and later | Talus develops its dedicated Section 15 plan and migrates | Use a released framework and SDK; successful application migration does not replace independent framework acceptance |

Minimal reliable tasks/outbox may be implemented earlier when examples need them, but durable recovery guarantees must be accepted with the feature rather than deferred to F2c. PG lock/epoch protocols can be validated by small F0/F1 prototypes without completing the whole adapter first.

F2a, F2b, and F2c are independently demonstrable, regression-testable delivery gates; all code work need not be strictly sequential. Shared-contract changes still receive unified review and versioning. A stage is not complete because interfaces have been reserved. MySQL, extra sources, resident/streaming Wasm ABIs, and high-privilege providers are separate deliveries after foundation contracts stabilize.

<a id="section-14"></a>

## 14. Acceptance and Risk Boundaries

Acceptance items map to their protocols and first completion stages. Early prototypes validate key assumptions; functional delivery establishes regression examples; F3 injects faults and validates recovery in actual release combinations. Connectivity, interface existence, or compilation alone do not satisfy behavioral contracts.

The following table indexes coverage. The [acceptance specification](acceptance-spec.md) supplies fixtures, concurrency barriers, allowed outcomes, durable-state assertions, and evidence requirements. Missing numeric budgets or environment versions block affected items; testers must not derive passing thresholds from implementation results at execution time.

| ID | Acceptance scope | Required behaviors | First completion |
| --- | --- | --- | --- |
| A01 | Startup and ownership | Reject second Host/offline CLI; close admission on lock loss; serialize old transactions with epoch replacement; no readiness before takeover completes | F1; PG/additional sources extend in F2c |
| A02 | Lifecycle and control changes | Dependency cycles, required/optional dependencies, partial Start failure, Stop timeout, cascading disable, concurrent CAS, recovery startup | F1 |
| A03 | Business commits | Same-transaction Repositories, data owner, CAS, set/absence predicate protection, short transactions, unknown-commit receipts, idempotency conflicts | F1; Wasm chains extend in F2a |
| A04 | Invocation authorization | Permission to process A cannot be used through a plugin to read B; nested calls do not elevate privilege; guessed receipt IDs do not bypass access; external-policy invalidation windows are explicit | F1; plugins/tasks extend in F2a/F2c |
| A05 | Commit gate | Order revocation/reselection/rebinding with short commits; never relabel old plans with new versions; block unknown outcomes; no reversed lock acquisition | F1; extend with each execution form |
| A06 | Wasm ABI and budgets | Actual Go guest round trips, read-only imports, malformed responses, timeout/cancellation, memory/input/output/log limits, chain performance and reclamation | F0/F1 prototypes; formal F2a acceptance |
| A07 | Artifacts and versions | Digest/path/origin validation; crashes between file publication and DB reference; candidate failure; immutable-resource retention and old-instance draining | F2a; UI extends in F2b |
| A08 | Web extensions | Multiple plugins share React/context; mismatched API/resource versions; old-page refresh; invalid cursors; cancelled subscriptions; forged plugin_id cannot change permissions | F0/F1 prototypes; formal F2b acceptance |
| A09 | Multiple sources and cache | Required/optional failures; shared pools are not closed incorrectly; no replay from old handles after switching; cross-source constraints rejected or covered by explicit protocols; PG success followed by Redis failure; old events/cache rebuild cannot overwrite newer versions | F2c |
| A10 | Events and tasks | Inbox/effect atomicity; crashes before/after consumption and concurrent redelivery; ordered-consumer gaps; running recovery, changed task identities, unknown external effects, retention expiry | F2c; features introduced early are accepted with delivery |
| A11 | Migrations and restoration | Migration checksum/locks/failure; disabling separate from purge; joint backup manifest; new epoch after restore; source/artifact/key mismatch prevents readiness | F1 single-source; F3 complete combinations |
| A12 | Platforms and resources | Native execution on all four targets; consistent lock/file-occupation/local-channel/service-stop behavior; fixed-load performance, backpressure, long-running growth, and cleanup | F0/F1 early prototypes; full F3 acceptance |

Fault scenarios must validate relevant semantics against actual SQLite, PG, Redis, or plugin runtimes, not entirely mocks. Cross-source restoration uses disposable data in isolation; do not purge production databases or run destructive acceptance there.

Each evidence record includes at least: test subject and exact versions, platform, configuration/data scale, triggering steps, expected behavior, actual outcome, unresolved issues, and a reproducible entry point. Distinguish unverified from failed and state reasons; neither defaults to passing.

The initial release does not promise hot-loading arbitrary Go libraries, forced safe unloading of arbitrary code, general cross-database transactions, automatic schema-diff inference or source conversion, a general untrusted-plugin sandbox, multi-Host high availability, or end-to-end exactly-once external effects. Declared and validated version migrations may execute in the controlled startup flow.

<a id="section-15"></a>

## 15. Talus Integration and Migration Boundaries

Talus is a subsequent framework application and not a core dependency. Its plan uses PostgreSQL as both framework primary store and domain transaction foundation, retaining TimescaleDB for monitoring data. Default SQLite does not require Talus to run another control database, nor other applications to install TimescaleDB.

F1/F2 validate interfaces with independently runnable representative flows, such as authorized/audited domain commands, cancellable long tasks, and system integration. Examples use no production connections or Talus-private packages. Feedback should shape general services, identity, resource ownership, and recovery contracts rather than add business tables/protocols to the kernel.

Formal migration begins after F4. Go domain capabilities may become trusted modules; controlled providers address separate fault boundaries or additional system privileges. Before migration, establish an application-specific checklist covering at least:

- Existing data models, import mappings, count/business-invariant checks, and rehearsal backups.
- Ciphertext formats, key-id, key recovery, and rotation compatibility; resetting configuration does not replace decryption/restoration validation.
- Compatibility requirements for users, roles, resource authorization, and audit behavior.
- Agent, terminal, and external-protocol versions, upgrade order, and connection draining.
- Cutover windows, old-system exit conditions, rollback boundaries, and reconciliation of unresolved external effects.

These are Talus migration deliverables. This document only defines admission conditions and does not presume a complete migration implementation or compatibility evidence.

<a id="section-16"></a>

## 16. Decision Status and Document Maintenance

### 16.1 Established Design Baseline

The initial direction is a Go Host, database-authoritative control state, default SQLite, optional PostgreSQL primary storage, parallel additional sources, optional React frontend, built-in Go modules, and independent bounded Wasm/trusted UI artifacts. Users, roles, tenants, and Web are not mandatory business models for every application. Exact dependency versions, numeric performance results, and formal support declarations require validation evidence.

### 16.2 Delivered scope and remaining gates

The [F1](f1-acceptance.md), [F2a](f2a-acceptance.md), [F2](f2-acceptance.md) and [F3](f3-acceptance.md) records apply to their own builds and service configurations. F3 uses `9b9991a` as the earlier workspace deployment. The default kernel remains independent of the Web, service and maintenance executables.

| Item | Current scope | Remaining gate |
| --- | --- | --- |
| Naming and release identifiers | Working name Fons (源) | Verify repository, package scope, and naming use before F4 |
| Dependencies and OS | Go 1.26.0, Node 24, locked modules and Web builds on Linux and Windows amd64 | Verify minimum OS versions and ARM64 targets with the release lock |
| Core/SDK licensing | [Locked third-party notices](third-party.md) by build | Maintainers must choose the Fons distribution license and review release packaging |
| Ownership and commit gate | SQLite and PostgreSQL handover, stale writer rejection and isolated recovery branches | Verify each deployment's writer isolation, service identity and key custody |
| Invocation and authorization | Entry and nested calls, Wasm grant intersection, task identities and source boundaries exercised | Verify identities and revocations across the release upgrade matrix |
| Wasm ABI and SDK | [processor/v1](processor-v1.md) frozen for the two tested amd64 targets | Check ABI and guest compatibility on additional targets |
| Independent UI builds | [Web v1](web-v1.md) locks shared imports and contributions. Native browsers exercised hooks, context, subscriptions, stale pages and rollback | Repeat on the release browser matrix |
| Sources and consumption | SQL fencing, atomic inbox and effects, external reconciliation. Linux Redis process recovery and coordinated snapshots | Test physical failures and additional service configurations |
| Lightweight budgets | Separate [processor](../tests/f3/processors.json) and [workspace](../tests/f3/budget.json) workloads, unchanged default executable checks | Qualify target hardware, support loads and tail variability |
| F4 Go preview | [Linux and Windows amd64 delivery](f4-release.md), native notebook upgrades, rollback and [two-protocol compatibility checks](f4-compatibility.md) | Public SDK freeze, distribution terms, signing and revocation, full support matrix |
| Release recovery | F2a covers SQLite with Wasm artifacts. The [workspace tool](f3-recovery.md) seals a joint recovery set, stages empty targets and rotates authority before activation | Check the release upgrade matrix, cutover and post-cut reconciliation |
| Formal Talus integration | Early interface validation; formal migration after F4 | Complete and rehearse Section 15 data, authorization, key, protocol, and cutover checklists |

### 16.3 Maintenance Rules

- Shared development, decision-note, and harness requirements are in [Engineering and Decision-Note Rules](development.md). This process does not change implementation/acceptance status here.
- Keep current valid decisions in this document. Discussion history, abandoned approaches, and temporary review comments do not belong in the normative text.
- Changes to mandatory constraints or public contracts state reasons, compatibility impact, and affected acceptance items. Code, SDK, and documentation are versioned together.
- New references point to real, accessible material with a maintenance owner. Critical architecture/recovery semantics remain self-contained here rather than depending only on external links.
- After acceptance, add evidence indexes and update pending status. Working names, directory skeletons, or reserved interfaces are not released capabilities.

### 16.4 Revision History

| Version | Date | Main changes |
| --- | --- | --- |
| 0.1 | 2026-10-29 | Initial architecture: database-authoritative state, Go/React, bounded plugins, multiple sources, and four-platform targets |
| 0.2 | 2026-10-30 | Independent baseline; removed missing references/temporary walkthroughs; refined epoch/commit gate, invocation authorization, cross-source dependencies, and inbox atomicity; split F2; moved risk prototypes earlier; added acceptance matrix and maintenance rules |
| 0.3 | 2026-10-31 | Separated overall design, architecture constraints, subsystem detailed designs, and acceptance specification; established handoff states, public errors/retries, traceability, lineage/term protection from delayed old source transitions, and design/implementation team responsibilities |
| 0.4 | 2026-12-23 | Recorded F1 and F2 delivery, independent builds, amd64 evidence and remaining release gates |
| 0.5 | 2026-12-24 | Added scoped F3 recovery, resource checks and dependency review while retaining four-target release gates |
| 0.6 | 2026-12-29 | Recorded the private F4 amd64 rehearsal and open public distribution gates |
