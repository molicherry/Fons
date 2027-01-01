# Agent Note: Keep ordered writers out of active slots while they wait

Status: implemented

English | [简体中文](2026-12-24-publisher-admission.zh-CN.md)

## Problem

The first [two-writer trial](2026-12-24-stream-connection-budget.md) reduced connection contention but occupied 16 source slots while only two writers could use a connection. A 107.37 ms HTTP request in a 32-client run spent 38.70 ms waiting for ordinary admission and 49.03 ms waiting for the publisher. A cache reread inside this request took 18.44 ms including its own admission.

## Decision

Under [the F4.3 grouping rule](2026-12-31-ordered-storage.md), one publishing permit and one execution slot cover one physical transaction. Followers keep their waiting places until its outcome is known.

Use a shared source wait budget. A publisher first tries for a place in its two-writer group. Only a blocked acquisition consumes one of the 32 source queue slots. Once the group can proceed, take a source slot and a Host slot as usual. Waiting twice never means owning two queue positions. Every operation faces the original deadline, ownership, lease and pending checks. An unrelated operation can still take a free execution slot even when all queue positions hold publishers.

## Alternatives considered

Another queue could admit more than the 32 configured waiters. Reserving more connections would hide competition between logical operations and leave a longer lock queue.

## Verification

In eight Linux amd64 trials with identical 12,016-write workloads, the worst 32-client ordinary admission p99 fell from 20.50 to 3.43 ms on PostgreSQL and from 19.86 to 1.67 ms with SQLite control. The worst HTTP p99 fell from 119.73 to 97.55 and from 86.20 to 79.57 ms. The six-round median rates moved from 479 to 483/s and 536 to 580/s. Single-client p99 rose from 13.96 to 40.87 and 16.39 to 29.98 ms. The one-client writer never waited for a second writer. Five race passes filled all 32 waiting positions, verified independent transactions and all 16 execution slots, rejected excess operations, reclaimed half by cancellation, drained the rest and checked for leaks. The Host still admits at most 64 active operations and 64 waiters.

## Consequences

The group wait now accounts for more of the caller's time. When the source queue is full, a further blocked publisher receives an explicit refusal before starting a transaction. The minimum 32-client rates were slightly lower in both profiles. The change protects independent work and does not guarantee a minimum throughput gain.

## A12 / 32

After moving the publisher wait ahead of regular execution, the first paired HTTP trial improved worst p99 but lowered the mixed profile's minimum 32-client rate. Compare two and three publishers with the same integrated code. For each temporary test overlay keep the 10,000 writes, oversize rejection and the 1 and 8 client inputs. Extend just the 32-client diagnostic to twelve repetitions of 32 warm and 192 measured writes. Check 14,032 effects after draining. Alternate order in each profile and compare the slowest and median rates, variability and upper tail, including time holding the permit and the stream row. Keep all native gates unchanged.

Keep two publishing permits. Each width had 24 measured batches per profile. On PostgreSQL, raising the width to three improved median throughput from 456 to 486/s, lowered the minimum from 384 to 311/s and raised the population coefficient of variation from 7.96% to 13.83%. The worst batch p99 rose from 108.27 to 159.23 ms. With SQLite control the median fell from 583 to 558/s, the minimum fell from 481 to 478/s and variation rose from 7.51% to 8.28%, though worst p99 improved from 117.09 to 101.26 ms. In both profiles the worst run’s p99 for obtaining a stream sequence more than doubled. These measurements support the smaller limit under sustained contention. Rate variation includes differences between runs.

## Web / 2026-12-25

In [the client comparison](../testing/2026-12-24-tail-attribution.md) the Web-only profile at 32 clients on `7bfc51f` had a lower median p99 than `b9aefc4`, yet the minimum rate was 450.57/s and the worst batch p99 reached 164.79 ms. SQLite already serializes physical writes. Waiting inside the driver can occupy the 16 ordinary slots. Try acquiring one shared write permit before ordinary admission on the pure Web primary only. Compare against the exact `7bfc51f` Web executable using 24 alternating processes and the same F2 budget and client observer. Check every committed effect, p99, minimum and median rate, variation and residual workers.

Earlier contention for the 32 shared waiting slots could reject bursts of writes sooner. Keep the extra gate experimental unless measurements justify that cost. Do not add a separate queue, increase limits, reduce durability, change SQLite or enable any instrumentation in the default build.

Leave the Web-only admission path unchanged. The trial verified 48,384 writes. At 8 clients variation fell from 12.25% to 10.37%. At 32 it increased from 8.12% to 10.18%, the minimum fell from 674.48 to 637.70 writes/s and worst p99 increased from 91.71 to 121.75 ms. An improvement under one load does not justify the earlier rejection risk under heavier load.

## A12 / A10 / A commit holding the stream

The PostgreSQL observer saw a writer waiting for a transaction ID during another writer’s commit. Existing tests hold an allocation lock before publication or occupy the admission channels in isolation. Add an end-to-end regression for a publisher stalled during commit. On a new, disposable business database, a deferred trigger on one record waits on an advisory lock owned by the fixture. Check the commit and the allocation waiter with `pg_stat_activity` and `pg_blocking_pids`. Never install the trigger on a supplied application database. This simulates a long commit interval without changing WAL or the Host.

Use the same 2 publication permits and 32 source queue slots. Submit 35 distinct operations, require one explicit rejection, check reads of the previous record and invisible staged state, and cancel 16 waiters before releasing the holder. Verify all responses, the partial committed set, same-ID retries and replay, delivery and inbox counts, and complete permit and operation-guard release. Cover both control stores. Timing in this race-enabled fault test shows ordering and liveness only. Keep the HTTP performance suite and its budgets independent.

Before releasing the same lock, resubmit the 16 canceled IDs and the rejected ID. Require exactly 16 to fit. This yields 2 overflow responses across 2 waves. Confirm 34 results after release plus the original record, then retry the remaining ID. Confirm all 36 records and corresponding effects.

## PostgreSQL fixture results

During setup, the compiler caught a stale field reference in the rejection check. PostgreSQL then rejected an unterminated fixture function. Neither attempt reached a timed barrier. Correcting the test allowed both control stores to complete the race-enabled check. With the queue full, the 3 reads completed within the same blocked interval. Combined read times were 7.637 ms with SQLite control and 5.250 ms with PostgreSQL. The corresponding intervals were 87.974 and 88.137 ms. Each case canceled and refilled 16 slots, explicitly rejected 2 attempts across both waves, resumed 34 writers and verified 36 effects. The admission logic, limits and database settings were unchanged.
