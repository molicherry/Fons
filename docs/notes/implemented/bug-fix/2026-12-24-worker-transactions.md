# Agent Note: Avoid empty worker writes and shorten event sequence allocation

Status: implemented

English | [简体中文](2026-12-24-worker-transactions.zh-CN.md)

## Problem

The `c88ae3d` [A12 workload](../../../../tests/f3/budget.json) exceeded the 1,000 ms p95 limit twice during the Linux extended phase. The second occurrence was on a PostgreSQL primary at `tick.383`. All eight writes succeeded with a median of 1,095.026 ms and a maximum of 1,138.574 ms. A read-only observer sampled WAL synchronization and transaction and tuple lock waits in the same interval. These samples cannot isolate a cause.

An idle workspace with events and tasks on one source enters three write transactions every 250 ms. PostgreSQL must lock its ownership row in each. Even an empty claim can cause WAL activity. The measured idle interval with SQLite control and PostgreSQL business data included 7,444 flushes across the whole device, including unrelated work. During publication the owner currently updates a stream row to itself, reads it back, then updates it again under contention.

## Decision

Keep the worker cadence and [ownership rules](../../../detailed-design/data-execution.md). Use short admitted read transactions to decide whether to attempt a worker turn. Reuse the ordered delivery eligibility conditions. Check tasks due for claim, possible interrupted attempts and enabled schedules due for evaluation. Treat a positive observation only as a hint. Perform selection, fencing, authorization, claim and attempt checks on the existing transactional paths. A negative observation can defer new work to the next tick. Propagate read errors. Never skip a previous ACK or carry a candidate across the gate.

Allocate a stream sequence with one conditional `UPDATE … RETURNING` on SQLite and PostgreSQL. Preserve the stream lock order for subscriptions and retirement, integer overflow rejection and the same transaction as the record, capacity, event, deliveries and receipt. Keep the default Host, migrations, synchronous durability and every time limit unchanged.

## Alternatives considered

Disabling synchronous commit can hide storage delays at the cost of durability. A larger polling interval would increase dispatch latency. Sharing one transaction across independent commands would couple rollback and cancellation. Reserving event sequence blocks could leave gaps on rollback.

## Verification

On `b9aefc4` the [native runs](../../../f3-acceptance.md#results) on Linux and Windows amd64 exercised both SQL engines. Compared with the [`c88ae3d` control](../../../evidence/f3/amd64-20261224/diagnostics/worker-control.json), 32 turns on one idle source changed from 96 write and 32 read transactions to zero write and 64 read transactions. Event publication went from six to four repository statements. Rollback, competing publishers and a retiring subscription preserved the committed sequence and delivery set. The two [extended Linux profiles](../../../evidence/f3/amd64-20261224/linux/f3-extended.json) each completed 900 cycles, a 30-minute idle phase and independent readback. The earlier two latency failures remain in the record. The call counts establish a reduction in database work. The duration tests cannot determine the causes of those earlier pauses.

## Consequences

Positive probes add a short read before a busy turn. Multiple workers still race and must handle losing the claim. A local storage stall can exceed a deadline even with fewer statements. VM-wide counters include other traffic. A successful repeat cannot attribute a prior pause.

## Initial verification

With a Go test overlay containing only [the worker test](../../../../internal/workspace/worker_transactions_test.go) and [the publication test](../../../../internal/modules/events/allocation_test.go), `c88ae3d` failed both checks on SQLite and PostgreSQL. For 32 empty turns it made 32 reads and entered 96 write transactions. It used six SQL statements per publication. Three Linux amd64 race runs of the revised code measured 64 read transactions, zero writes and four SQL statements per publication on both engines. Eight concurrent publishers with one rollback, following one committed event, left eight contiguous sequences and the draining consumer received only its original event. The same runs exercised expired leases, retries, schedule-only readiness, cancellation, stale task authorization and a generation change before lease expiry.
