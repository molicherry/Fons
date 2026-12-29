# Agent Note: Fence optional named sources and persist reliable execution

Status: implemented

English | [简体中文](2026-12-23-data-execution.zh-CN.md)

## Problem

F2c introduces multiple independent failure domains. A successful control transaction cannot certify effects on another source. A process can lose ownership or a reply at any commit boundary.

## Decision

Keep the default path intact. Offer an explicit profile with a SQLite or PostgreSQL primary, named PostgreSQL business stores, bounded shared pools, durable revision and generation checks, target ownership and source-local receipts. Separate rebuildable Redis cache from maintenance-only Redis facts. Commit stream sequences and outbox with facts, apply consumer effects with inbox, acknowledge by claim identity and retire only confirmed prefixes. Persist task attempts, execution grants, release checks, external reconciliation and cron/v1 watermarks. Lock test inputs, fault boundaries and budgets before measuring.

The first real handover repetition exposed a timing gap. A cancelled client can return while the database session still owns its slot. Bound server-side lock waits and require observed release before another takeover. Registration reserves the physical identity before provisioning. A missing previously enabled store can never be recreated during refresh. Use a separate workspace application so the existing F1/F2a recovery validator never accepts a partial backup of another profile.

Ordered subscriptions replay complete history. A cleanup request must split at a draining consumer’s end sequence before persisting its intent. Otherwise the required consumer could never attest to the requested watermark. The crash tests cover SQLite and PostgreSQL at P8 and before ACK. Lock the IANA 2025c time data shipped with Go 1.26.0 for cron/v1 to remove host timezone drift.

Redis 8 rejects CONFIG in Lua. Probe the controlled settings before access, check the process ID and writer again in the script, and commit all fact changes with one final HSET. Administrative configuration is fixed while writers run. One bounded read-only probe can distinguish a stale pool connection after restart. A cache miss reserves a field during a source reread. Expiration or a competing rebuild supersedes that reservation.

Each business store has an immutable command-window route so an old receipt is looked up at the original source. Initialize ordered consumers before advertising a new generation. Acquire the Host gate before transaction permits to avoid starving an exclusive switch behind waiting readers. Expose explicit cache display reads, a separate fact identity reserved in SQL and a manual writer inspection and takeover protocol. Use bounded task and event workers only when selected. The example uses a deployment grant for a local counter and never accepts a caller-provided effect or arbitrary target address.

Scanning every older delivery for each pending event can grow quadratically. Keep the last confirmed sequence per ordered subscription in the same transaction as its ACK. Claim only its next event. A mismatched event, source, stream, claim or sequence rolls back both updates. Validate monotonicity under concurrent delivery, retirement and process termination.

An integrated PostgreSQL task failed inspection because JSONB reformats valid objects. Strictly decode the declared resource and input and compare their fields. Validate the same content in both primary stores, including wrong-scope and extra-field rejections.

A race-enabled integration run caught a clean restart racing PostgreSQL socket teardown. Explicitly release the fixed advisory slot and wait for the database reply after worker, pool and monitor drain. On transport failure the next process must still acquire the real lock. Do not hide an occupied slot with a delayed startup or an unverified ready state.

A single five-second startup gate cannot contain several separate three-second connection deadlines. Load the fixed primary inventory first, probe enabled additional databases concurrently under individual deadlines, then publish the registry only after every candidate is ready or blocked. A trapped TCP handshake must not take the primary down. Check the primary lock again when entering a target transaction inside an existing admission and block fresh work if control commit confirmation is pending.

A terminal delivery at the head of an ordered stream cannot be skipped. After fixing the underlying issue, allow a local operator to requeue that failed event by source, consumer, event ID and observed attempt. Preserve the ID and monotonically increasing attempts. Once the automatic budget is exhausted each intervention authorizes just one further claim. Check the original envelope digest on both successful and failed completion. Exercise a process exit immediately after dispatch claim, and atomic inbox plus durable enqueue independently of task completion.

Windows Server 2022 initially selected its preinstalled PostgreSQL 14. The control and receipt constraints use SQL/JSON predicates introduced in PostgreSQL 16. Require a UTF-8 server at least 16 before touching ownership or schema. Use the same 17.12 release as Linux in Windows acceptance, verify the EDB binary archive digest before unpacking and continue to use an ephemeral loopback instance.

A finite retained-task limit needs an explicit way to release capacity. List at most 64 authorized summaries per page. Retire only named terminal local tasks whose creation and completion are both at least 24 hours old, atomically with attempt and firing rows. Refuse the entire batch for a missing grant, unresolved work or an unsafe schedule watermark. External reconciliation evidence stays protected. An explicitly retired key is outside its deduplication guarantee. Keep the schedule inventory within one worker batch to prevent an oldest set of blocked schedules starving later ones.

Keep the two shared SQL attachments synchronized with the enabled migration groups, including the delivery watermark, capacity rows, task deadlines, recovery policy, and reconciliation evidence. Execute each combined attachment against a disposable database as a syntax check and compare each deployed group byte for byte. Production still partitions migration ownership by enabled transaction domain.

A restarted maintainer must be able to inspect an uncertain operation before declaring reconciliation. Add a read-only pre-takeover receipt check tied to the expected previous writer, storage, application and owner history. Use EVAL_RO, validate receipt contents against their stored digest, and never treat an absent receipt as permission to retry. Keep the operator's explicit confirmation and the writer CAS separate.

Checking the P8 fixture against the specification revealed a premature exit at the start of the effect callback. Move the kill point after the real counter update. Assert one pending inbox row and one effect inside the transaction before terminating. Reopen both SQL implementations and verify zero of each, followed by one of each on redelivery and no second effect after losing the acknowledgement.

DDL syntax alone cannot demonstrate key enforcement or an indexed scheduling path. Exercise the published SQL on isolated SQLite and PostgreSQL databases with a skewed 4,096-row task fixture. Check a unique due row, reject inconsistent terminal states, duplicate intent, invalid JSON and orphan reconciliation, and capture the planner's actual access path. Do not extrapolate a single query plan to all data distributions.

PostgreSQL JSONB inserts whitespace, and serialization of a schedule may escape HTML characters. Test the exact byte limit at submission, re-read, dispatch and firing on both engines. Preserve strict ingress limits. Only on persisted values may storage formatting be undone within a fixed bound, before rechecking the original limits and digests. Exercise external task recovery at P9 against both stores, including evidence lookup and manual resolution.

Five boundary tests failed on the initial implementation. An event could block its outbox and a valid task could block its queue. An embedded cron template with many escaped characters also failed on SQLite. Keep the input limits and persisted digests. Canonicalize only expanded stored fields within six times the limit and fail closed on invalid or still oversized content. Repeated tests now cover both engines and confirm one effect per external policy after P9.

## Alternatives considered

A primary lock alone leaves a target unfenced. Unrestricted retries can double effects. Cache eviction rules would lose business data. Loading every driver and scheduler by default violates the headless budget.

## Verification

The [native runs](../../../f2-acceptance.md) at `9b9991a` exercised both SQL engines on both amd64 targets. Both plans used `tasks_due`. Process exits before and after the inbox commit produced zero and one visible effect respectively. At P9, query and manual reconciliation each established a single external effect. [Boundary tests](../../../evidence/f2/amd64-20261223/boundary.json) reproduced five failures before the fix. Both engines passed at the exact limits and rejected oversized requests afterward. Linux also verified separate cache and fact processes, loss of a reply, AOF restart and explicit maintenance handover. The PostgreSQL 14.20 probe rejected the server with no published configuration or public tables.

## Consequences

Independent stores have no distributed atomicity. Restore across lineages needs maintenance. Process restart evidence does not qualify power failure, failover or full F3 backup and endurance.
