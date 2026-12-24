# Data Sources, Persistent Execution, and Recovery: Detailed Design

English | [简体中文](data-execution.zh-CN.md)

| Item | Value |
| --- | --- |
| Document ID | FONS-DD-DATA |
| Document version | 0.3 |
| Updated | 2026-12-24 |
| Status | F2c workspace and F3 offline recovery profiles implemented. See DATA-12 for wider release requirements |
| Scope | F2c data sources/Redis/reliable events/tasks; F3 coordinated backup and recovery |
| Governing constraints | [Overall design](../design.md) §4, §8, §9, §11; [architecture constraints](../architecture-constraints.md) AR02–AR08, AR11, AR12 |

This document specifies behavior and persistent state on which other modules may rely. Framework configuration, operations, and ordinary business-command receipts build on the [core detailed design](core.md); this document does not introduce a second primary-store control model. The optional `fons_data` profile uses pgx v5.12.0, modernc SQLite v1.61.0 and go-redis v9.23.0. The [workload budget](../../tests/f2/budget.json) pins PostgreSQL 17.12 and Redis 8.0.2. The Host checks PostgreSQL 16 or newer and UTF-8 before taking ownership. The minimum syntax requirement alone does not qualify another release.

The physical-constraint attachments are [SQLite DDL](../contracts/data-execution.sqlite.sql) and [PostgreSQL DDL](../contracts/data-execution.postgres.sql). They are grouped by control source, event source, consumer-effect source, and task source; deployments create only enabled groups. These are design declarations, not production-ready migration programs. The backup structure is defined by the [backup/v1 Schema](../contracts/backup-v1.schema.json) and [structurally valid example](../contracts/examples/backup.valid.json). Digests, versions, and locations in that example are not backup evidence.

## DATA-01: Module Boundaries and Capability Declarations

`storage/contracts` defines shared semantics for named data sources, controlled transactions, capabilities, and errors; `storage/sqlite`, `storage/postgres`, and `storage/redis` implement their respective semantics. `control` manages registration, bindings, and management operations; `core` manages admission and resource scopes; optional event and task modules in `modules` provide persistent execution. Domain Repositories, tables, migrations, and write rules belong to the application owner. Sharing a connection must not turn them into public framework tables.

| Capability ID | Required guarantee | Guarantees that do not follow from this capability |
| --- | --- | --- |
| `sql-tx/v1` | Commit/rollback on the same transaction connection, an isolation declaration, constraints, and a migration entry point | Automatic atomicity across connections, namespaces, or source_ids |
| `conditional-write/v1` | Compare versions and update within the target atomic boundary; a failed comparison has no effect | Atomic protection for arbitrary range predicates or authorization across sources |
| `receipt/v1` | A unique constraint on the idempotency identity; effects and receipts committed in the same atomic operation | Unlimited deduplication or exactly-once effects across external systems |
| `fence/v1` | Ownership replacement conflicts with write verification inside the target source; old tokens cannot commit after replacement completes | A primary-store instance lock replacing the target-source barrier, or multi-Host high availability |
| `kv/v1`, `stream/v1` | Named key/value or Stream operations with explicit scope, retention, and failure semantics | SQL transactions, reliable fact durability, or arbitrary multi-key atomicity |
| `consistent-backup/v1` | A verifiable consistent snapshot, a restore procedure, and a version manifest | A common recovery point across sources or reversal of external-system time |

The driver checks capabilities on a candidate connection, and the Host records them; plugin self-declarations are not accepted as evidence. Registration declares the source usage as `control`, `business`, `cache`, or an explicit combination. `cache` must not default to fact storage. Redis does not provide `control` usage. Missing required capabilities leave dependent modules blocked; optional dependencies use only an already declared degradation path.

## DATA-02: Registration, Bindings, and Connection Identity

The following table defines logical tables and field constraints for extensions to primary-store control. Field names are normative for this subsystem. All identities are nonempty opaque TEXT with the same length rules as the core. Revisions are positive 64-bit integers with overflow checks and are decimal strings across JSON boundaries. SQL timestamps are Unix-millisecond integers; external timestamps use UTC RFC 3339. JSON configuration is validated against its contract before database insertion, rather than relying on differences in SQLite and PG JSON permissiveness.

| Record | Required fields | Keys, constraints, and indexes |
| --- | --- | --- |
| `data_sources` | `app_id, source_id, expected_storage_identity, driver_id, owner_id, connection_ref, namespace, usage, config_json, budget_json, config_revision, enabled` | PK `(app_id, source_id)`; UNIQUE `(app_id, expected_storage_identity)`; owner/driver/usage must be valid; config_revision ≥ 1; connection_ref is a secret reference only, and configuration must not contain raw credentials |
| `data_source_bindings` | `app_id, owner_id, binding_id, source_id, required, required_capabilities_json, degradation_id, revision` | PK `(app_id, owner_id, binding_id)`; FK to data_sources; required=true must not be bypassed using degradation_id; revision ≥ 1 |
| `data_source_observations` | `app_id, source_id, generation, host_epoch, applied_config_revision, state, capabilities_json, last_error_code` | PK `(app_id, source_id)`; state=`preparing/ready/draining/stopped/blocked/failed/needs-restart`; diagnostic only; old ready records do not reopen connections after restart |

degradation_id and last_error_code may be null when the corresponding fact does not exist. degradation_id must be null for required bindings. Configuration, budgets, and capability lists are validated as the appropriate objects/arrays. SQLite INTEGER columns additionally use typeof constraints to reject floating-point values; type affinity alone does not prove that revision/term is an integer.

`storage_identity` is an identity of at least 128 bits, never reused, generated and persisted when the target fact store is initialized. It identifies the physical transaction domain and is not derived from a DSN, namespace, or registration name. A candidate connection must expose expected_storage_identity; a source without this identity protocol may declare only the applicable cache or maintenance mode. Alias DSNs targeting the same physical database must share the same source_id; two separate ownership rows are forbidden. Participants requiring same-source atomicity use the same source_id and the same AtomicExecutor transaction. Internal pool deduplication does not change business atomicity boundaries.

Acquisition returns an immutable handle retained by the Host: `source_id, storage_identity, owner_id, namespace, source_generation, config_revision, binding_id, binding_revision, owner_lineage, owner_term, host_epoch, capability_set`. A new `source_generation` is created for each actual connection instance; generations are never reused or ordered. A handle must not silently switch to another database and continue execution. A healthy reconnection may retain the instance only while target identity, configuration, and ownership remain valid. Reacquiring ownership or replacing the dataset creates a new generation and requires admission again.

The minimum budget fields are `max_connections, max_in_flight, max_queued, connect_timeout_ms, operation_timeout_ms, transaction_timeout_ms, drain_timeout_ms, max_batch_items`. Per-source and Host-wide budgets both apply; a request must not extend the caller's remaining deadline. Budgets must be finite positive values. Values are selected using representative workloads and written into release configuration; 0 does not implicitly mean unlimited.

## DATA-03: Controlled Transactions and Connection Switching

The following semantic signatures guide Go package boundaries. Invocation, CommitRequest, TxRepositories, and AtomicExecutor reuse core contracts; adapters must not invent separate contexts or commit executors.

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

`Acquire` does not perform business writes. SourceHandle is a leased reference to a fixed identity, not a way to bypass the Host and write directly. The Host uses it to construct CommitRequest and invokes the core AtomicExecutor. The executor handles the shared gate, current authorization/version checks, the target transaction, target epoch/fence verification, and dependency validation. The callback may use only Repositories supplied by TxRepositories and belonging to that transaction. An open transaction must not nest Execute or acquire an exclusive management gate. Calls across Repositories must verify an identical transaction-domain identity; different domains return `INVALID_ARGUMENT` (reason=`transaction.source-mismatch`) and roll back. Raw DSNs, a global SQL executor, and transaction handles must not be exposed to Wasm or browsers.

Execution results distinguish confirmed commit, confirmed non-commit, and an outcome requiring reconciliation. The public error for the last case is `COMMIT_UNKNOWN`, retry=`reconcile`; the associated management state is `pending-reconcile`. A network interruption must not always become “failed, retryable.” Arbitrary network requests, long computation, plugin waits, connection switching, and management commands are forbidden inside a transaction. Callback failure rolls back everything, including receipts, audit records, and outbox entries. Unknown outcomes enter the DATA-05 reconciliation path. Error families and retry indications follow the architecture constraints; adapters do not introduce status codes that can be mistaken for success.

Connection rebinding uses a management operation_id and recoverable steps:

1. Read the current binding/config revision, create a candidate connection, and verify dataset identity, schema, capabilities, budgets, and secret references. The candidate cannot accept business writes before it takes effect; moving data requires a separate migration plan first.
2. Close the relevant new-call/scheduling admission, acquire the exclusive gate, and wait for old shared committers to finish. Computation outside transactions may be cancelled, but its result still carries the original generation when submitted.
3. CAS the new binding and operation checkpoint in the primary store using the expected revision. If the commit is unknown, keep admission blocked; do not write to either the old or new database as a substitute before reconciliation.
4. Install the new binding/source-generation view during the exclusive period. Reopen permitted capabilities and report effective only after the target-source ownership barrier is confirmed complete.
5. Drain references and resources of old handles. Stopping one consuming module releases only its references. Close a shared pool only after the last user has exited and no unresolved commit remains. A drain timeout becomes blocked/needs-restart, not a claim that unloading completed.

Old handles, plans, and task attempts must not be relabeled with a new generation. When the old source has an unknown result, the recovery coordinator continues reconciling against that source. Migration manifests must retain its recovery location rather than only the current binding.

## DATA-04: PostgreSQL and Additional-Source Ownership

A PG primary store permits only one Application slot per physical database. The instance lock is a session advisory lock using the two int32 keys `(0x464F4E53, 1)`; the migration lock uses `(0x464F4E53, 2)`. These pairs are reserved by the framework and are not derived from source_id, process identity, or DSN. The dedicated instance connection must not be arbitrarily reclaimed by the pool. `READ COMMITTED` is the first-release baseline for all managed write transactions: first perform `SELECT ... FOR SHARE` on the fons_ownership row, verify the full ownership tuple, and retain that lock until the transaction ends. Domain contracts declare any stronger business isolation requirement. Losing the instance lock immediately closes admission; the old Host cannot reconnect and restore ownership on its own.

The primary-store ownership tuple is `(owner_lineage, owner_term, host_epoch)`. owner_lineage is an opaque branch identity created at initialization or controlled recovery. owner_term is a monotonic integer from 1 to 2^63−1 within one lineage. host_epoch remains an opaque, never-reused identity compared only for equality. Only a takeover transaction holding the primary-store instance lock may perform `SELECT ... FOR UPDATE`, increment term by 1, generate a new epoch, and commit; initialization uses term=1. Overflow stops takeover and enters maintenance. Ordinary writers and additional sources must not promote themselves after reading a higher term.

Primary-store ownership replacement must wait for old transactions to commit or roll back. Migration and target-source takeover continue only after the new tuple is confirmed committed. Lock timeout or unknown results keep the Host unready. When control and business data share a physical transaction domain, use only fons_ownership; do not create a second source_ownership.

An additional PG transaction domain maintains source_ownership at fixed `slot=1`, containing `app_id, storage_identity, owner_lineage, owner_term, host_epoch, changed_at, format_version`, with slot as the primary key. Every writer in that domain locks and verifies the same row at the start of its target transaction. A takeover carries the tuple obtained from the primary store, performs `SELECT ... FOR UPDATE` in the target, and applies these rules:

| Current target record and request | Result |
| --- | --- |
| Same lineage, greater requested term | Wait for old transactions holding shared locks to finish, then update the full tuple; the source may become ready after confirmed commit |
| Same lineage, same term, same epoch | Idempotent verification; still confirm the record and barrier result rather than skipping pending recovery |
| Lower term, or same term with a different epoch | `OWNERSHIP_LOST`; never overwrite the target record, including for an old Host takeover request delayed in the network |
| Different lineage or mismatched app/storage identity | `NOT_READY` or `INVALID_ARGUMENT`; reject automatic takeover; only controlled maintenance recovery may reset lineage |

Restoring the primary store, rolling back a target fact store, or branching history must not automatically accept the old term from a backup. Maintenance must confirm that all old writers have exited, generate a new primary-store lineage, and switch every target domain to that lineage's initial tuple while global writes are closed. No writes reopen before the whole set completes. If old writers cannot be confirmed stopped, remain blocked. Restoring only one target source also requires this coordinated replacement; a rolled-back target must not accept old-term writes again.

Automatic takeover for other sources must implement the same atomic comparison and update in the target. Ordinary business operations verify the complete tuple in the same target atomic domain. Old writers retain only their original primary-store tuple; they cannot request an arbitrary term increase. An adapter that cannot provide durable ordering, or lets old writers overwrite the new fence, must not declare `fence/v1`. A single read of the primary epoch, a handle generation, or a local gate cannot replace the target-source barrier.

The workspace requires manual maintenance for every Redis fact takeover. Stop previous writers and reconcile effects via `facts.inspect` and the read-only `facts.review` before `facts.open`. Validate the recorded storage identity, expected previous writer, application, lineage, owner term and epoch rules. Compare the saved receipt digest before presenting an outcome. Never move a fence backwards. A publisher with an uncertain write cannot accept unrelated writes. `EVAL_RO` allows a detached operator to check receipts without acquiring a new writer.

## DATA-05: Dependencies, Predicates, Receipts, and Unknown Outcomes

For queries, the Host records `owner_id, contract_id, source_id, source_generation, dependency_kind, resource_key, version, usage`. dependency_kind is `record`, `set`, or `predicate`; usage is only `constraint` or a `reference` whose staleness is explicitly permitted by the contract. This declaration belongs to the trusted query owner; a plugin cannot downgrade it.

| Case | Commit protection | Conflict outcome |
| --- | --- | --- |
| Same-source record version | Locking read inside the commit transaction or conditional update with expected revision; every writer follows the same revision rules | Roll back the whole command; bounded reread/recomputation under the contract |
| Absence/uniqueness | Database uniqueness constraint or a domain constraint record checked atomically in the same transaction | “Absent on first read” is not permission to commit |
| Set, count, or range predicate | Increment a domain aggregate/set revision in every relevant write and lock/check it at commit, or provide a verified serialization/constraint scheme | Locking existing rows without protecting new rows is insufficient |
| Cross-source reference | Retain source, version, and permitted staleness; the write owner explicitly accepts them | Do not use it for commit conditions such as balance, quota, or immediate authorization |
| Cross-source constraint | Reject by default; integrate separately only with an application reservation/conditional-command/multi-step transaction protocol, compensation, and unknown-outcome handling | “Check A's version, then commit B” must not be presented as atomic |

SQLite validates inside an appropriate write transaction and handles busy/snapshot conflicts. PG acquires business locks in a stable owner/resource-key order. This protocol cannot hold if external transactions bypass the owner and update revisions; deployment constraints must list every writer explicitly.

Idempotent receipts reuse `fons_command_receipts` from the [core design](core.md), with PK `(app_id, command_id, idempotency_scope, operation_id)`. contract_version, target scope, and normalized input are included in request_digest; effects and receipts commit in the same source and transaction. There is no separately committed pending receipt. Recovery locates the receipt using the original source_id and actual dataset identity, and queries still enforce current authorization. Success requires a confirmed committed receipt and result; the same identity with a different digest is CONFLICT. Receipt fields, definite business-rejection handling, and retention restrictions follow CORE-04.

After an unknown commit, block subsequent conflicting commits for the affected capability. Reconfirm target-source ownership, then reconcile/retry through the unique constraint on the same idempotency key. A receipt temporarily absent from an ordinary query does not prove that the old transaction rolled back. A new attempt must serialize with the old transaction through target locks/unique constraints and must not carry stale authorization or provider/binding versions. Commands whose original intent cannot safely be reconstructed remain pending-reconcile. Receipt retention and the permitted retry window are linked; an old key beyond the window explicitly expires rather than becoming a new command automatically.

## DATA-06: Redis Cache and Fact Storage

A cache contains rebuildable derived data. Its configuration must specify the authoritative source_id, object key, sequence version, permitted staleness, TTL, maximum capacity, and invalidation/rebuild method. Business code first commits facts and any required outbox in PG, then updates or invalidates Redis. Redis failure does not roll back committed PG facts and must not be reported as permission to rerun the entire business command. Security-sensitive reads must not relax authorization using stale cache entries.

The cache-value envelope contains `source_id, source_generation, resource_key, revision, deleted, payload`. Generations are checked only for equality, never ordered. A new generation uses a new cache namespace or explicitly switches the visible namespace; old workers must not overwrite the current namespace. Within one generation, updates are conditional on the object's revision. An identical version with a different payload digest is a consistency error. Deletion writes a tombstone or switches the invalidation version; old backfill must not resurrect the object.

Tombstone retention must cover event-redelivery and rebuild windows. When a key is absent, payload from an old event does not directly create a new value; reread the current authoritative source. The reread result also carries generation/revision and is conditionally written. A cache miss and a nonexistent business object are different outcomes. Beyond the staleness window, read the authoritative source or report unavailability explicitly; do not silently extend TTL indefinitely.

When Redis owns business facts, separately declare persistence configuration, eviction rules, permitted data loss, backups, and recovery verification. Non-discardable facts must not be deleted automatically by TTL or maxmemory eviction; idempotency records also follow their retention windows. Facts, versions, receipts, and the target fence must be verified and updated in the same Lua/Function or another verified atomic unit, with bounded script resources. Redis Cluster operations across slots must not be called atomic. First-release support for Cluster, primary/replica failover, and durable fences is not locked; these combinations are not promised before DATA-U02 closes.

## DATA-07: Reliable Event Storage and Delivery

Create the following tables only when reliable events are enabled. SQLite uses TEXT/INTEGER; PG uses the corresponding TEXT/BIGINT. Payloads are validated JSON or bounded bytes. Payload/digest algorithm versions are fixed by event_contract; redelivery must not change content for the same identity.

| Table | Required fields | Constraints and indexes |
| --- | --- | --- |
| `event_streams` | `app_id, source_namespace, stream_id, last_sequence, retention_floor` | PK `(app_id, source_namespace, stream_id)`; last_sequence starts at 0; retention_floor starts at 1 and never decreases; sequence and event are allocated in the same transaction |
| `event_subscriptions` | `app_id, source_namespace, stream_id, consumer_id, start_sequence, end_sequence, state, revision, acknowledged_sequence` | PK `(app_id, source_namespace, stream_id, consumer_id)`; references event_streams; state=`active/draining/retired`; active has a null end_sequence, while other states fix the last included sequence |
| `outbox_events` | `app_id, source_namespace, event_id, stream_id, stream_sequence, event_contract, contract_version, owner_id, aggregate_key, aggregate_revision, payload, payload_digest, created_at` | PK `(app_id, source_namespace, event_id)`; UNIQUE `(app_id, source_namespace, stream_id, stream_sequence)`; FK to event_streams; event content is immutable |
| `outbox_deliveries` | `app_id, source_namespace, event_id, consumer_id, state, attempt, claim_id, claim_lineage, claim_term, claim_epoch, claimed_at, claim_deadline, next_attempt_at, last_error_code, acknowledged_at` | PK `(app_id, source_namespace, event_id, consumer_id)`; FK to outbox_events; state=`pending/dispatching/acknowledged/failed`; claim and completion both use state/attempt/claim_id CAS; index `(app_id, state, next_attempt_at)` |
| `inbox_receipts` | `app_id, source_namespace, event_id, stream_id, stream_sequence, consumer_id, event_contract, payload_digest, received_at, result_ref` | PK `(app_id, source_namespace, event_id, consumer_id)`; UNIQUE `(app_id, consumer_id, source_namespace, stream_id, stream_sequence)`; written in the effect's data source, never independently precommitted |
| `consumer_offsets` | `app_id, consumer_id, source_namespace, stream_id, ordered, last_sequence, retention_floor, revision` | PK `(app_id, consumer_id, source_namespace, stream_id)`; last_sequence starts at 0; floor starts at 1; advances with inbox/effects in the same transaction; also stores the accepted contiguous watermark for unordered consumers |
| `event_retirements` / `event_retirement_acks` | Retirement operations store app_id, operation_id, source_namespace, stream_id, old_floor, new_floor, required_consumers, state; ACKs store app_id, operation_id, consumer_id, confirmed_floor, confirmed_at | Operation PK(app_id,operation_id); ACK PK(app_id,operation_id,consumer_id); state=`pending/confirmed`; ordinary business ACKs cannot replace retirement confirmations |

F2c uses ordered subscriptions that start at the first event. Claim only the next sequence after `acknowledged_sequence`. Validate the original digest and claim before updating the delivery. The ACK and its watermark commit together. After five attempts an operator can resume a failed delivery by event ID and expected attempt. Each intervention allows one further claim without resetting the counter. `event_capacity` and `consumer_capacity` limit streams and retained events. `consumer_retirements` preserves the operation and both floors on the effect side.

Optional workspace workers normally poll every 250 ms. When at least one source fills its quota and the entire event turn succeeds, the worker checks cancellation and starts a new turn immediately. It lists all ready sources again and skips no source on account of a previous backlog. A failed turn waits for the next interval. Task polling is independent. An admitted read snapshot can skip an empty turn. The event probe uses the same eligibility predicate as the initial claim. The task probe looks for due queued work, due retries, running or cancelling attempts, or enabled schedules due for evaluation. A positive result confers no lease or authority. All changes require a new transaction with the original ownership fence, selection, authorization and CAS rules. Errors propagate to the worker. Work arriving after a negative result remains eligible at the next poll.

The workspace worker limits each turn to 64 deliveries per source. After a confirmed target commit, `AcknowledgeAndClaim` may acknowledge the original claim, advance that subscription and take one eligible successor in a single source transaction. The next target invocation waits for confirmed source commit. SQL failure rolls back both source changes. An indeterminate commit returns no work and suspends the source. Invalid successor content leaves the event unclaimed and reports an error after the previous ACK commits. The final slot, target errors and individual callers still use `Finish`. No target transaction spans events.

On PostgreSQL the ACK and subscription update use a single data-modifying CTE. Only the exact claim can advance the matching watermark. A missed watermark CAS rolls the ACK back. Before applying a target effect, PostgreSQL locks the offset row and SQLite uses its existing `BEGIN IMMEDIATE` writer reservation. For the next contiguous sequence, insertion must win both the unique event ID and the stream sequence before the effect can run. A redelivery above or at the retention floor and at or below the watermark requires a matching ID, stream, sequence and digest.

The workspace writes the owner record and immutable command receipt before acquiring the event sequence in the same transaction. Only a newly inserted success can publish an `example.record.saved` event. Verify the built-in record contract and matching target. Use the opaque key and saved revision, without business text. A replay never calls the insert path. A rejected publication rolls back the record, receipt, sequence and deliveries together.

To publish, the business transaction locks the `event_streams` row and increments `last_sequence` with one conditional `UPDATE … RETURNING`. It checks capacity, writes the event and creates pending deliveries for the active subscriptions on that source. All changes commit together. An exhausted sequence or full capacity rejects the publication and the owner must roll back the transaction. Adding or stopping a subscription locks the same stream first and applies revision CAS to order it against publication. Events may exist without consumers. Replay remains subject to retention.

A new subscription explicitly selects replay from the beginning/retained range or initialization from a verified application-snapshot watermark in its management contract. For future events only, fix start_sequence=last_sequence+1 inside the transaction and initialize the consumer at that declared starting watermark. This means subscription from that point, not a claim that historical events were processed. Historical replay requires start_sequence to be no lower than the source retention_floor and creates deliveries for the retained range using the same composite unique key for deduplication. Stopping fixes end_sequence to the then-current last_sequence and enters draining. All included deliveries must be acknowledged or reconciled under an explicit cancellation protocol before retired; deleting a subscription must not discard unacknowledged facts.

aggregate_key/aggregate_revision may both be NULL. They are optional business versions, not a contiguous delivery sequence. Every event requires an independent stream_id/stream_sequence, allocated by locking event_streams and incrementing last_sequence by 1 in the same business transaction. Rollback also rolls back allocation; do not use a PG sequence/auto-increment value that leaves gaps after rollback. Each seq identifies exactly one event. Ordered subscriptions must be authorized to receive the stream's complete public event envelope. Uninteresting events still enter inbox and advance the watermark using the original ID, digest, and content, but produce no business effect. Different content or authorization scopes require different owner-defined streams; do not silently filter intermediate sequence numbers or rewrite payload for the same identity in one ordered stream.

All six claim fields are NULL before claiming and non-null together after claiming. acknowledged_at is non-null only after confirmation; last_error_code may be null when no error exists, and result_ref may be null when no result exists. Other fields are non-null. attempt starts at 0 and increases by 1 on every claim without wrapping. The event contract must specify a payload limit.

F2c limits a submitted event payload and task input to 65,536 UTF-8 bytes each and a task resource object to 4,096 bytes. Apply the same raw limits to a new schedule template. PostgreSQL JSONB may add spaces on read. Encoding an embedded template can expand an ASCII character into a six-byte JSON escape on either engine. For previously admitted fields alone, if the stored representation exceeds its limit, accept at most six times the limit for canonical decoding. Require a result within the original limit and validate the envelope and applicable digest before use. Never trim an oversized new submission or change its idempotency identity.

`source_namespace` identifies source-event history and includes a stable source identity and history-branch identity. Normal restart preserves the history branch. Before branching from an old backup and generating new events, create a new branch; existing backup events retain their original identities so restore cannot reuse old IDs. Outbox creation and business effects are same-source, same-transaction operations; dispatchers may read only committed records.

Consumer processing starts a target transaction, verifies authorization/target fence, and attempts to insert the unique inbox record. The same identity and digest with an existing committed record returns the original confirmation without executing effects. The same identity with a different digest fails and raises a diagnostic alert. First consumption commits the effect or a recoverable task with inbox. Concurrent insertion is coordinated by the unique constraint. Rollback removes the uncommitted inbox too. An unknown commit must not ACK; reconcile through the target source's unique constraint. An ACK for asynchronous enqueue means only “durably received”; task completion is queried separately.

In a bounded transaction, the dispatcher CASes pending to dispatching, increments attempt, generates a new claim_id, and writes the current ownership tuple, claimed_at, and a finite claim_deadline. It sends only after the claim is confirmed. ACK/error completion after sending uses the original attempt+claim_id CAS; a late old ACK must not overwrite a new claim. After deadline expiry, reclaiming under the current ownership barrier is allowed but does not prove that the old send never occurred. Event identity is unchanged, and the target inbox deduplicates redelivery. On Host restart, first complete the ownership barrier, then reconcile old-term dispatching entries and restore them to pending/a new claim. A crash after claiming but before sending must not leave an event stuck forever.

Send an ACK only after the target transaction is confirmed; the source then marks delivery acknowledged. A crash after target commit but before source ACK causes redelivery, deduplicated by the target inbox. Marking ACK at the source before sending is forbidden. Each consumer has its own delivery record; one consumer's ACK must not delete another consumer's unfinished event. Consumer cancellation is a management decision; deleting a subscription cannot be presented as completed delivery.

Ordered consumers maintain last_sequence by source_namespace/stream_id. First application is permitted only for next=last_sequence+1, advanced in the same transaction. Lower sequences are checked against existing inbox identity/digest; a gap pauses that stream and requests replay or authoritative reconstruction instead of committing past the gap. Unordered consumers declare commutative semantics and may apply higher sequences first, but the contiguous watermark advances only through the received contiguous prefix. Business aggregate_revision may jump; consumers must not wait for business versions that were never emitted. There is no global ordering guarantee across streams.

Retention uses a persistent floor. Deleting inbox must not make an old event new again. Once every required consumer has ACKed and the agreed window has expired, the source computes a contiguous retireable prefix with new floor=k. It first sends an authenticated retirement control request `(source_namespace, stream_id, old_floor, new_floor, operation_id)`. In its target transaction, a consumer confirms a committed contiguous watermark of at least k−1 with no unresolved effect, persists floor=k through CAS, and then clears that inbox prefix. After floor confirmations from all required consumers, the source advances event_streams.floor and deletes seq<k events/deliveries in a source transaction. Control-confirmation retries keep the same operation_id; floor never decreases.

Any redelivery with seq below the local floor returns `CONFLICT`, reason=`event.retention-expired`; it never executes a new effect or falsely reports current business success. If the source receives this error while still retaining the event, it reconciles an existing retirement operation rather than treating it as an ordinary ACK. Cleanup stops when a source is unavailable, a consumer watermark is missing, restored data lags, or a consumer is unconfirmed; storage limits then apply backpressure. A new consumer initializes from a complete stream or a snapshot watermark verified by the application, never by arbitrarily increasing floor to skip business effects. Even after an entire stream retires, retain compact namespace/stream/consumer floor tombstones, with identities never reused. When tombstones reach their metadata budget, reject more streams rather than silently dropping deduplication boundaries.

## DATA-08: Tasks, Attempts, and External Side Effects

Task-module records live in the transaction domain in which effects need atomic participation, or use an explicit cross-source step protocol. If tasks are in one database and effects in another, running/succeeded state in the former cannot replace a receipt from the latter.

| Table | Required fields | Constraints and indexes |
| --- | --- | --- |
| `tasks` | `app_id, task_id, owner_id, task_contract, contract_version, input, input_digest, idempotency_scope, idempotency_key, initiator_ref, execution_identity_ref, resource_scope, processor_release, state, attempt, next_run_at, created_at, completed_at, last_error_code, recovery_policy, target_ref` | PK `(app_id, task_id)`; UNIQUE `(app_id, owner_id, task_contract, idempotency_scope, idempotency_key)`; states below; index `(app_id, state, next_run_at)`; identities are controlled references, not reusable plaintext credentials |
| `task_attempts` | `app_id, task_id, attempt, attempt_id, owner_lineage, owner_term, host_epoch, source_generation, processor_release, started_at, finished_at, outcome, checkpoint, result_ref, deadline` | PK `(app_id, task_id, attempt)`; UNIQUE `(app_id, attempt_id)`; every completion/checkpoint write CASes the current attempt_id; a late old attempt cannot overwrite new state |
| `task_steps` (when external steps are needed) | `app_id, task_id, step_id, contract_version, target_ref, idempotency_key, request_digest, state, target_receipt_ref, last_checked_at` | PK `(app_id, task_id, step_id)`; step_id stays the same across retries; the target idempotency key stays the same on every retry; a task attempt must not become a new side-effect idempotency identity |
| `task_schedules` | `app_id, schedule_id, owner_id, task_contract, task_template, schedule_contract, expression, timezone, tzdb_version, misfire_policy, catch_up_limit, last_evaluated_at, next_run_at, revision, enabled` | PK(app_id,schedule_id); schedule_contract is cron/v1 with rules below; the template must include task-contract version and execution policy |
| `schedule_firings` | `app_id, schedule_id, schedule_revision, scheduled_at_utc, task_id` | PK(app_id,schedule_id,schedule_revision,scheduled_at_utc); task_id is unique and references schedules/tasks; firing, task, and scan watermark commit in the same transaction |

F2c stores the local recovery policy or an external target reference with the task. Each attempt leases 30 seconds. `task_reconciliations` records evidence, outcome and inspection time by application, task and attempt. `task_capacity` bounds active and retained records at 4,096 and 32,768. Up to 64 schedules share a scan. Retire at most 64 explicit local terminal IDs per transaction after both creation and completion are 24 hours old. Keep schedule watermarks. A replay with a retained expired key conflicts. Explicit retirement ends the key's deduplication guarantee. External evidence and unsettled work cannot be retired through this path.

attempt begins at 0 and is positive after claiming; attempts/steps reference tasks through `(app_id, task_id)`. completed_at, finished_at, result_ref, target_receipt_ref, last_checked_at, and last_error_code are NULL until the corresponding fact exists; checkpoint starts as an empty object. Other defined fields are non-null. Step state is `pending/running/succeeded/failed/unknown`; beginning and completion follow the same idempotency/unknown-result rules as tasks. Tasks without external steps do not create task_steps.

| State transition | Conditions and persistent effects |
| --- | --- |
| Creation → queued | Enqueue authorization passes; same-source business changes and task commit together, or upstream inbox+task commit together; a duplicate idempotency key returns the same task/a conflict |
| queued/retry-wait → running | Current ownership, admission, identity, and release compatibility pass; claim through state/attempt CAS while inserting an attempt; only the winning worker executes |
| running → succeeded | Effect and state commit atomically in the same source, or a target receipt proves every step complete; result is confirmed |
| running → retry-wait | Effects are known absent, or the contract provides an idempotency key/reconcilable effect; persist finite backoff, retry count, and deadline |
| queued/retry-wait → blocked → queued | Current identity, dependencies, or release do not qualify; persist the reason; after repair, reauthorize/recheck compatibility before resuming without increasing execution attempt |
| running → failed | Definite non-retryable error or exhausted budget/attempts; save the error without pretending external effects were rolled back |
| running → unknown | The target may have produced effects that cannot be queried or safely retried; stop automatic retries and retain reconciliation information |
| queued/retry-wait → cancelled | Persisted cancellation CAS after authorization; no side effect has begun |
| running → cancelling → cancelled/unknown | Request cancellation of cancellable work; cancelled requires proof of no future effect, otherwise unknown; a cancellation request does not retract external effects |

After restart, running/cancelling tasks do not go straight back to queued. Complete the target ownership barrier, reconcile the original attempt's receipt/checkpoint, then follow the declared `idempotent_retry`, `query_then_decide`, or `manual_unknown` recovery policy. Even a still-running duplicate worker cannot complete state writes with an old attempt_id. External systems still need a stable idempotency key; database CAS cannot retract external actions.

Execution and every retry resolve current execution identity, credentials, authorization scope, and grant again. The original initiator is for tracing, not automatic system privilege. Continuing deployment tasks require an explicitly granted application identity and validity period. A task losing authorization stops new execution. Writes already in the managed commit section serialize with revocation through the gate; the target protocol declares the revocation window for external effects.

Processor release is fixed in the task/attempt. Switching to a new release requires declared input/checkpoint compatibility for that task_contract version and recovery verification. Without a compatibility declaration, remain blocked rather than silently replaying an old task with the latest logic. A running task with an unknown result is reconciled under its recovery policy first; blocked must not conceal unknown.

Periodic tasks use `cron/v1`: five numeric fields for minute (0–59), hour (0–23), day of month (1–31), month (1–12), and day of week (0–6, where 0 is Sunday). Only `*`, numbers, inclusive ranges, comma unions, and `/positive-integer steps` are allowed; names, seconds, macros, and L/W/# are unsupported. At least one of day of month/day of week must be `*`; constraining both is rejected to avoid differing AND/OR behavior among cron libraries. The calendar is interpreted in the declared IANA time zone; the release manifest locks an exact tzdb version.

Scheduling enumerates UTC minutes in increasing order, converts them to local time, and matches the expression. A nonexistent local minute at the spring transition does not fire; a repeated minute at the autumn transition fires at both distinct UTC instants. Firing identity is `(schedule_id, schedule_revision, scheduled_at_utc)`, enqueued at most once, preventing clock rollback from dispatching duplicates. `task_schedules` stores expression/timezone/tzdb_version/misfire_policy/catch_up_limit/last_evaluated_at/next_run_at/revision. The corresponding `schedule_firings` composite primary key commits with task enqueue, and scheduling watermark and task also commit together.

Scheduling watermark and now are rounded to UTC-minute boundaries. During a normal scan advancing only to the immediately adjacent minute, enqueue once if the schedule matches that minute; none of the three misfire_policy values changes normal firing. Only a forward jump/downtime recovery separated by more than one minute treats the entire `(last_evaluated_at, now]` interval as missed: `skip` skips all and advances the watermark; `coalesce` emits only the interval's most recent due firing; `bounded-catch-up` emits up to catch_up_limit in time order and leaves the remainder pending rather than silently skipping it. If the final catch-up remainder is just one adjacent minute, enqueue it normally without dropping the tail item.

Long intervals are scanned in finite batches. Retain a recoverable scan checkpoint or rescan before commit; do not advance the externally visible processed watermark and then lose tasks. coalesce commits the task only after identifying the most recent due instant for the complete interval. When the clock moves back and now≤watermark, do not dispatch and report the skew. In-process waits use a monotonic clock. Editing a schedule creates a new revision without rewriting enqueued tasks; the new schedule starts after the UTC minute in which the management change takes effect.

## DATA-09: Migrations and Data Deletion

The migration ledger reuses core `schema_migrations`, with PK `(app_id, source_id, owner, migration_id)`. Common fields are checksum, state (running/applied/failed), host_epoch, start/end times, and error_code. Migration declarations and management-operation checkpoints additionally associate `driver, namespace, schema_before, schema_after, release_digest, operation_id, transactional`; do not add another ledger with a second completion state. Changing driver/checksum must not disguise an applied script as a different migration; primary-store switching retains migration identities and verifies them explicitly.

Before migration, complete ownership for that source, acquire its independent migration lock, and verify all applied checksums; a mismatch immediately blocks readiness. Transactional PG/SQLite migrations place DDL and applied ledger in the same transaction. If DDL cannot provide the required atomicity, use a separately declared nontransactional protocol: persist running ledger and step checkpoints first, give each step repeatably distinguishable before/after states, and reconcile after restart before continuing or entering failed. “The table exists” is not proof that the entire step finished.

Application/plugin migrations modify only namespaces, tables, or keys they own; Wasm receives no SQL/DDL. Trusted third-party migration paths still require explicit permissions. Missing capabilities reject installation/activation rather than temporarily using a superuser. Locks, checksums, dialects, and transaction capabilities enter A11.

Destructive changes follow expand→backfill→read/write switch→observe→contract, with explicit rollback boundaries. Disabling closes admission and preserves data. purge is a separate management operation declaring owner/data scope, dependency checks, retention, backups, and authorization; it does not incidentally delete other owners' shared pools or tables. Implementations must allow maintainers to reject cleanup of data still referenced by recovery records, unfinished tasks, or retained artifacts.

## DATA-10: Coordinated Backup Manifest and Restore Order

The first release establishes a consistent cross-source recovery point through a maintenance window covering every writer, including offline CLI, trusted modules, and external integrations. External writers that cannot be drained must provide a verifiable consistent-snapshot/watermark protocol; otherwise the result is only separate backups of individual sources. Caches may be rebuilt; business facts are not treated as caches.

The backup manifest is UTF-8 JSON, with fixed `schema_version="backup/v1"` and the fields below. It contains no passwords, plaintext keys, or short-lived access tokens. Controlled references and key-ids locate recovery material.

| Field | Type and requirements |
| --- | --- |
| `backup_id, app_id, created_at` | Nonempty strings; created_at is UTC RFC3339; backup_id is never reused |
| `framework_release, application_release` | Exact release identities with content digests |
| `state, ownership` | state is complete; ownership is the backup-time owner_lineage/owner_term/host_epoch for verification only and must not be reused on restore; incomplete intermediate sets do not satisfy this Schema |
| `maintenance` | `{operation_id, write_quiesced_at, writers, pending_operations}`; every writer has exit/pause evidence; indeterminate items are listed explicitly, never falsely declared drained |
| `sources[]` | `{source_id, storage_identity, driver, driver_version, service_version, namespace, usage, schema_versions, snapshot_ref, digest, restore_method, watermark, ownership}`; fact sources require a snapshot, ownership tuple, and verification method; caches explicitly rebuild, with snapshot/digest/ownership null; exactly one control/control-business primary store |
| `artifacts[]` | `{plugin_id, release_digest, artifact_ref, required_by}`; includes current selections and old artifacts needed for pending tasks/recovery |
| `keys[]` | `{key_id, algorithm_version, recovery_ref}`; recovery material resides in separate controlled storage, not only inside the encrypted database |
| `file_objects[]` | `{owner_id, object_ref, digest, size}`; necessary external files referenced by the database must be included |
| `retention` | command_retry_window_ms, event_replay_window_ms, task_recovery_window_ms, artifact_compatibility_window_ms, and event_floors; integers are decimal strings; windows, event floors, and receipt-window tables restore with source snapshots; cleaned-up keys are not claimed still valid |

ownership.lineage and storage_identity use the core's 32-character lowercase hexadecimal representation; the numeric upper bound on term still needs semantic validation. Migration checksums are the ledger's bare 64-character SHA-256; artifact/snapshot digests carry a `sha256:` prefix. Silent mixing is forbidden. Source/artifact/key identity uniqueness, correspondence of source tuples, integer ranges, decryptability of secrets, and actual digests must be verified after structural validation. pending_operations may record only external steps still requiring application reconciliation after confirmation that they no longer hold a committable database transaction. A consistent recovery point cannot be published while a database unknown that might still commit remains undrained.

Creation order: stop new writes and dispatch→drain and reconcile unknown commits→fix registration, binding, release/schema/key-id manifests→take consistent backups of each source and copy artifacts/files→verify digests and readability→publish the complete manifest→leave maintenance. An interrupted set remains incomplete and is not a consistent recovery point. SQLite uses the driver's consistent backup or full-stop copying of the database and associated files; copying only an actively WAL-written `.db` main file is forbidden.

Restore order is fixed:

1. In an isolated target, perform read-only verification of manifest completeness, snapshot/artifact digests, schema/driver compatibility, and key-id decryptability; stop for missing or mismatched sources.
2. Keep all admission/scheduling closed, confirm that old writers have exited or can be rejected by the target fence, and restore fact sources plus necessary files. Do not treat caches as recovery facts.
3. Acquire primary-store ownership, generate a never-reused host_epoch, and complete its replacement barrier. Replace ownership or perform maintenance takeover for each additional fact source; backup epochs must not be reused.
4. Reconcile pending commands, outbox/inbox, running tasks, and external effects. Emails/Webhooks and other external facts that happened before restore are not undone by database rollback. Keep the same external idempotency keys; operations without result-query capability remain unknown.
5. Run necessary migrations/backfill with compatible releases. Verify matching control selections, source/schema, artifacts, and keys; rebuild caches/derived data and record source versions.
6. Start with minimal capabilities and run recovery checks, opening only verified services incrementally. Required capabilities with gaps stay blocked. Generate a recovery report with new epoch, source identities, verification results, and pending items.

Backup/restore testing compares data counts, business invariants, consistency between receipts and effects, event duplicates/gaps, task results, and usability of recovered secrets. Merely starting a process is not recovery success.

### Workspace maintenance profile

The [offline CLI](../f3-recovery.md) requires a maintenance window and isolated targets. It reserves SQL writers, snapshots SQLite including WAL, exports PostgreSQL rows using compiled layouts and checks two Redis fact images around the SQL cut. Record a SHA-256 digest for the nominated foreground or service program. Pin all retained Web releases. A separate key seals each source and the inventory with AES-256-GCM and independent nonces. Keep the final manifest pin and key version outside the set. A lock alone cannot exclude unmanaged writers.

A restored primary gains `fons.workspace/0002`, an exact recovery lineage and historical receipt routes. Original installations keep the previous format. An incompatible binary or mismatched branch must fail before taking ownership. Advance command windows and require fresh task authorization. Use the original task step identity for independent positive reconciliation. Commit additional SQL stores, primary and facts in order. Read them back, then publish configuration last. Quarantine partial targets. Reusing the original deployment after new writes requires independent reconciliation.

Retire historical events only on the same physical store with the acknowledged namespace, floor and retention checks. `record.cleanup` uses the Host clock. `purge-copy` requires a new isolated copy, a single eligible owner, no remaining receipts or references and explicit matching storage and row count. It preserves the source and migration ledger.

## DATA-11: Development and Acceptance Handoff

These requirements refine A09–A11 in the [acceptance specification](../acceptance-spec.md). Compare the [F2 results](../f2-acceptance.md) with the [F3 checks](../f3-acceptance.md). [F2a recovery](../f2a-recovery.md) has its own SQLite and Wasm inventory.

| Acceptance point | Trigger and observations | Required final outcome |
| --- | --- | --- |
| A09 old handle/shared pool | Two owners share a source; stop one while the other writes; then change binding during computation outside a transaction | The remaining owner's connection works; the old plan fails without substitute writes to the new database; old/new receipts can be reconciled separately |
| A09 additional-source ownership replacement | An old transaction holds the target fence read lock; the primary store is taken over but target replacement is incomplete | The new Host does not open writes to that source; the old transaction ends first, and old-token writes fail after confirmed target replacement |
| A09 cross-source constraint | Read a quota in source A, reduce it concurrently, then attempt a write in B using the old quota | The default strong-consistency path rejects cross-source constraint; an application protocol provides separate reservation/compensation evidence |
| A09 cache reordering | PG commits versions 2/3; after Redis failure, replay 3→2, including deletion and cache-miss backfill | Version 2 neither overwrites 3 nor revives tombstones; business receipts remain successful; cache failure does not cause a second business effect |
| A10 consumer atomicity | Crash after inbox insertion/before effects, after target commit/before ACK, and during concurrent duplicate delivery | In the first case neither commits; in the second, redelivery does not repeat effects; same identity/different digest fails |
| A10 ordering and retention | Receive stream_sequence=3 while last_sequence=1, supply 2, then replay 1 below floor | No skipping a gap; last_sequence becomes 3; business revision jumps do not create false gaps; expired replay cannot produce new effects |
| A10 tasks and identity | Crash after running, delay an old attempt, revoke before execution, and use an incompatible release | Reconcile by declared policy; old attempts do not overwrite; lost authorization prevents new execution; incompatibility prevents automatic replay |
| A10 external unknown | Target may complete an action but lose its response, with no idempotency or status-query capability | task/step=unknown, automatic retry count stops increasing; report neither success nor rollback |
| A11 recovery | Omit a source/artifact/key-id, alter a checksum, back up SQLite during active WAL writes, and perform a complete multi-source restore | Incomplete combinations stay unready; complete restore uses a new epoch; facts/receipts and task states reconcile consistently; caches can rebuild |

Each test records exact driver/service versions, OS/architecture, connection configuration and isolation level, fault-barrier position, final database records, and operation/event/task identities. Concurrent tests synchronize through explicit test barriers rather than sleep. Production builds do not expose fault-injection interfaces.

## DATA-12. Decisions and remaining release gates

Unresolved values are not cross-module compatibility contracts for implementers to fill independently. The responsible design owner updates this document and the acceptance specification when experiment or requirement evidence arrives. Determinate portions may be reviewed and implemented first; a local blocker does not halt unrelated project work.

| ID | Current decision | Evidence | Remaining scope |
| --- | --- | --- | --- |
| DATA-U01 | pgx v5.12.0 with PostgreSQL 17.12 and modernc v1.61.0 with SQLite 3.54.1 | Native locks, blocked handover, process exit, delayed lower term, lost acknowledgement and recovery on both amd64 platforms | Other server and OS versions |
| DATA-U02 | Standalone Redis 8.0.2 on Linux. AOF always, no eviction or TTL, fixed administrative configuration, manual takeover | Lost reply, SIGKILL, intact AOF recovery with zero lost confirmed writes, pressure, expiry and receipt inspection | Power loss, cluster, replicas, automatic failover and independent backups |
| DATA-U03 | [F2 limits](../../tests/f2/budget.json) and [F3 resources](../../tests/f3/budget.json) | 24 h windows, acknowledged floor and explicit retirement. Redis fact receipts stop at capacity. | Deployment-specific sizing and long-term growth |
| DATA-U04 | Built-in cron/v1 with embedded IANA 2025c from Go 1.26.0 | A10-07 exercises New York DST, skipped minutes, catch-up, rollback and schedule revisions | Additional grammars or tzdb versions |
| DATA-U05 | Grouped, versioned migrations match the two DDL attachments | Both engines execute the attachments, reject five invalid task mutations and use `tasks_due` with one due row in 4,096. Workspace restarts use the actual group ledgers. | General on-disk format freeze, other workload shapes and historical database upgrades |
| DATA-U06 | [Offline tool](../f3-recovery.md) with encrypted SQL and fact snapshots, versioned key reference and verified Web artifacts | Isolated restore, authority rotation, earlier release and rollback. Limit 128 MiB per plaintext source and 120 s per command. | Deployment key custody, recovery-time objectives and release matrix |

Keep [workspace](../f2-workspace.md) and processor installations separate. A workspace with additional stores cannot use the F2a single-database recovery command. Review [remaining release gates](README.md) for every deployment.
