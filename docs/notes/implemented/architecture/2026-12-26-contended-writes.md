# Agent Note: Shorter waits for contended workspace writes

Status: implemented

English | [简体中文](2026-12-26-contended-writes.zh-CN.md)

## Problem

On Linux, [Web commands](../../../f3-web-writes.md#web-client) still wait through earlier commits. The [PostgreSQL repeats](../../../f3-latency.md#permit-overlap) also show contention in ordinary publisher turns and during slow commits. The previous Web improvement increased variation in batch rates. No single cause accounts for every long interval.

## Decision

In the Web-only SQLite workspace, let up to six already waiting built-in record replacements on the same owner share a FULL commit. Stop at the end of the current queue with no timer or worker. Keep all four read loans available and allow two simultaneous preflight reads from these commands. Give each member an independent callback scope and savepoint, hold operation locks, admission and source permits through commit and acknowledge a change only after confirmation. A lost transaction aborts the group. An unknown outcome stops subsequent record writes and requires reopening to resolve the original operation IDs. Generic owners, application Hosts and data-enabled workspaces retain their separate transactions.

In this path and with PostgreSQL control, the input-only owner uses the unique key and conditional revision update. On the PostgreSQL business source with PostgreSQL control, combine the initial receipt absence and window reads once per transaction. Only its next matching window lookup can use that result. Preserve the two publisher permits, stream order, snapshot, queue budgets, WAL, ownership fence and the insert-side receipt check. Keep the original plan with SQLite control and additional sources. No persisted contract or default build change.

## Alternatives considered

Earlier [admission and parallelism changes](../../../f3-web-writes.md#web-runtime) did not improve both workloads. Moving acknowledgments ahead of durability would invalidate recovery. A simpler option is to reduce redundant read and validation work while retaining a physical commit for every command.

## Verification

Four Linux amd64 race runs passed for the [pool](../../../../internal/storage/sqlite/prepared_writer_test.go), [shared commit](../../../../internal/storage/sqlite/record_writes_test.go), [process crash](../../../../internal/workspace/web_writer_test.go) and [publication and replay](../../../../internal/workspace/operation_replay_test.go) checks. They include cancelled preflights with idle readers, borrowed read capacity, statement and callback lifetimes, conflicts, rollback, uncertain commits and kills on both sides of commit. Keep the original A limits. Retain failed runs and compare both orders, p99, p99.9, per-process throughput, lower batch rates, rate variation and offline row and receipt joins. Keep ARM64 deferred.

## Consequences

A shared rollback can affect a peer. A stale authorization result or an escaped callback can violate AR03–AR06 and AR11. A throughput increase can hide worse bursts. Reject any candidate that trades safety or unbounded resource growth for latency. Instrumented or virtualized runs cannot guarantee production disk timing.

## Input-only replacement

The built-in workspace normalizer depends only on validated input. Compare an owner plan which leaves absence to the primary key and revision to the conditional update, in both cases requiring exactly one affected row. Keep the initial and in-transaction receipt and window checks, the authorizations, scoped owner writer, result, operation guard and event publication. This trial concerns the workspace replacement alone. The F1 example, processor snapshots and commands with read dependencies must keep their read evidence. Under A03-02 and A03-05 exercise concurrent inserts, updates, stale requests, replay and rollback on both engines. Compare this alone and with grouped SQLite writes.

## Fewer trips during publication

The first diagnostic shows that the owner change alone leaves long publisher waits on the PostgreSQL data source. Try one bounded read of the current window and absence of the exact receipt under the original transaction snapshot. Reuse it only inside the immediately following lookup in that same transaction. When a receipt may exist, resolve the original full receipt. Retain the insert-side receipt check, the window check in the write transaction, and the ordered stream increment and fanout in separate statements. Count the combined receipt probe in the existing temporary instrumentation. Compare with the same 24 batches at both 8 and 32 clients in both control configurations and do not increase the two permits.

Also compare Web-only SQLite WAL checkpoint thresholds and validation costs in private builds. Keep FULL, public strict decoding, existing prepared statement caps and all receipt checks. Discard alternatives without repeatable value.

## Rate windows and reader contention

The first 8 interleaved Web pairs improved median process throughput, the slower 5th percentile of batch rates, p99, p99.9 and the spread in batch durations. Population CV across rates increased from 13.74% to 14.81%. Check if reducing contention among the three readers or changing the group cap can reduce spread without sacrificing the slower batches. Use temporary builds only until verified. Do not insert sleeps, delay admission for a fuller group or reduce durability.

The faster program completes a 192-request batch in less time. In the existing A12 series retain all per-batch timings and also count validated completions on a common monotonic clock in 100 ms buckets. Compare full 100 ms, 500 ms and 1 s windows. Keep and reconcile each final partial bucket, excluding incomplete windows only from fixed-duration statistics. Check both pooled and within-process variation. Calibrate first. Each run must still pass the same A checks and the offline receipt join.

## Interrupted groups

Extend the existing A03 Web writer crash fixture. Keep both single-call cuts. At both cuts add a second operation for a different row in the same physical transaction, using an internal queue-depth observation to place the cut after the first savepoint. Kill the child at its existing pre-commit or post-commit checkpoint. With a fresh Host epoch, require both records and both receipts to agree before and after recovery and retry each original ID. Never expose the diagnostic to clients.

## Read balance

Two preferred readers and the existing writer improved the Web write tail in exploratory comparisons. Before reducing pool capacity, reuse the [mixed client](../../../evidence/f3/amd64-recovery-20261226/diagnostics/web-mixed.json) unchanged. Compare the original Host, a three-reader grouped build, the two-reader variant and a version limiting only record preflight reads. Each handles the standard write groups and the original read and mixed workload at 1, 8 and 32 clients. Verify all 3,312 records and receipts in each post-shutdown join. Keep general read capacity if a smaller pool consistently hurts reads. Retain all exploratory runs and separate calibration or competing work from the final comparison.

## Selection

In the last exploratory comparison, all eight pairs improved Web-only median process throughput and pooled p99. The medians were 1,200 and 2,257 writes/s. Pooled p99 fell from 49.15 to 27.66 ms. Pooled 100 ms rate CV fell from 14.61% to 12.77%, while median within-process 100 ms CV rose from 10.98% to 12.16%. At eight read clients, the earlier comparison measured 7,504/s for the control, 6,791/s with two preferred readers and 7,038/s with the retained strategy. Pool size alone cannot account for all of that difference. Retain general read capacity and check variation in the full comparison.

In the PostgreSQL trials the combined receipt and window probe improved mean rate and spread with PostgreSQL control at high concurrency. With SQLite control, the relative spread rose at both 8 and 32 clients. One earlier control run failed in its first eight-client batch. Preserve it separately and retest both configurations. Longer publication waits can still coincide with storage stalls.

## Recheck both data profiles through the local client

During `fb0f0cd` Linux F2 smoke, 32-client p99 reached 269.42 ms in one PostgreSQL control round and 256.25 ms in one SQLite control round with local transport. All rounds passed. Keep those measurements and compare just the two local subtests of [the existing smoke driver](../../../../tests/f2/smoke_test.go). Use a single client binary and the pinned data executables from `a828c09` and `fb0f0cd`. Start with one calibration then three balanced sets of four orders across the two builds and two configurations. Keep each run's 1, 8 and 32 client groups, event drain, independent Redis instances, tasks, original budget and fresh storage. Compare rates across processes and within each one, batch p99, slow rounds and failures separately. Do not combine these IPC measurements with the instrumented HTTP profiles.
