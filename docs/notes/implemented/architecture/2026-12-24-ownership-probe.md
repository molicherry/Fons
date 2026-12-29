# Agent Note: Group waiting PostgreSQL ownership checks

Status: implemented

English | [简体中文](2026-12-24-ownership-probe.zh-CN.md)

## Problem

The dedicated primary session serializes checks. In a native diagnostic, 2,016 HTTP writes with workers active included 16,970 ownership probes. All callers combined spent 23.16 s in Verify, of which 5.08 s were spent checking the lock on the server.

## Decision

In `fons_data`, read a per-store counter before waiting for the keeper. Increment it inside the permit immediately before each new probe. A waiter holding the permit can share a successful check only if the probe started after that waiter sampled the counter. Loss remains terminal. Keep the independent timeout, monitor, per-transaction identity checks, row locks, handover and synchronous commit.

## Alternatives considered

A positive time-to-live or joining a probe that is already running can miss an explicit unlock before entry. New keeper connections cannot prove ownership of the original session.

## Verification

[Real PostgreSQL tests](../../../../internal/storage/postgres/probe_test.go) held 32 callers behind the same permit and counted one fresh probe. Cancellation, an explicit unlock and loss during a probe produced the expected errors under the race detector. During two 2,016-write HTTP phases with a PostgreSQL primary, 15,237 and 15,328 calls needed 11,669 and 11,808 keeper queries. The two earlier-build phases used 17,284 and 16,617 calls and queries respectively. Background worker counts vary. Other write changes were active, so the counts demonstrate sharing without isolating its effect on request time. The additional PostgreSQL source with a SQLite primary has no keeper.

## Consequences

A shorter queue can expose contention elsewhere. Every waiter still passes through the exclusive permit.

## A12 / 2026-12-25

On `7bfc51f` the 48 PostgreSQL HTTP batches at 8 clients increased median throughput, yet relative variation rose from 9.91% to 14.24%. One 156.742 ms p99 request spent 135.006 ms inside ownership checks. This measurement includes queuing and the dedicated query. The keeper currently parses the same fixed query each time. Measure the wait and actual round trip separately. Compare the current code with a private trial that prepares only that query on the primary keeper before acquiring its advisory lock when statement caching is enabled. Use the identical SQL, connection, lock predicate, timeouts and loss checks. Report any failure.

Alternate order on PostgreSQL across two sets of 4 fresh processes using [the longer workload](../../../f3-stability.md). Count every query and shared result, verify the client ranks and all effects, and keep the existing phase and independent wake-up measurements. A fixed plan must still visit `pg_locks` on each probe. A previous success, an extra connection or extending any deadline cannot satisfy the freshness rule. Maintain zero-capacity operation without statements on the server. Exclude migration, offline tools and default builds from this experiment.

Adopt the single explicit statement for an enabled cache. The pgx driver prepares it by its exact SQL text, so the identical query continues to work when the server statement is disabled. Reserve it before taking the advisory lock or changing durable ownership. Keep direct execution for every other keeper statement, including lock release. An execution error or a missing lock still blocks the store. The monitor may share only a successful check that began after the caller sampled the counter.

Each side verified 85,696 writes. The new path executed more probes (654,465 vs 608,210) and shared fewer results. Total measured query time fell from 185.32 to 135.41 seconds. At 32 clients the coefficient of variation of batch throughput fell from 7.43% to 5.58%. Worst p99 fell from 204.93 ms to 122.31 ms. At 1 client the worst p99 increased from 16.62 to 31.79 ms. The [measurements](../../../f3-stability.md) cover a shared host and include queueing and concurrent service work.

[The real keeper test](../../../../internal/storage/postgres/store_test.go) verifies capacities 0, 1 and 512. With caching enabled exactly 1 prepared statement must exist and its server execution count must equal all probes issued under the permit, including monitor checks. At capacity 0 that statement must be absent. Explicit unlock must fail both subsequent checks. The test and all capacities are required by the native driver. The first focused race run and 10 repeats passed, including in-flight connection loss and handover.
