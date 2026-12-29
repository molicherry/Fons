# Agent Note: Avoid cold cache reloads during concurrent commits

Status: implemented

English | [简体中文](2026-12-24-projection-refresh.zh-CN.md)

## Problem

In the [longer HTTP trial](../testing/2026-12-24-tail-attribution.md) a committed response spent 200.378 ms on optional cache work. Concurrent writes to new records can each reserve a field, reacquire the same SQL pool for a read and publish a second Redis command. Slow configuration of the first connection can also stall other writers under a mutex.

## Decision

Within the optional workspace data build, spend at most a 25 ms context budget on best-effort write refresh and avoid queuing on cache startup. When the operation guard covers other simultaneous commands, update existing projections conditionally, revoke a pending load and leave missing fields empty. Retain the reservation and authoritative reread for single writes and explicit display misses. Keep the shared lease, A09-05 revision order, expiry and source generation. Follow AR07 and AR10. Never change a SQL result, wait on a background queue or reuse an old receipt to fill a miss.

## Alternatives considered

A background refresher would have to retain or reacquire valid bindings and drain at shutdown. Writing a missing key directly could reintroduce a deleted record after eviction. Skipping all refreshes would delay updates to existing entries.

## Verification

The Linux amd64 race tests covered cold and hot fields, the delayed token, a deletion, an old receipt and failure during startup. With Redis paused for 2,000 ms, the earlier build took 213.59–236.36 ms and the change took 34.36–38.17 ms in four local commands each. Each of the eight [HTTP runs](../../../f3-stability.md) checked 21,424 effects. Authoritative cache fills fell from 8,192 to 768–769 per run. There were 9 Redis script errors among the four changed runs and zero HTTP errors. At 32 clients, worst p99 fell from 175.22 to 136.40 ms on PostgreSQL and from 135.54 to 115.32 ms with SQLite control. Rate variation fell from 10.95% to 5.46% and 13.55% to 11.47% respectively. With SQLite control, the median at eight clients fell from 606.11 to 564.13/s. At one client it fell from 256.37 to 198.29/s. The earlier cache was full and the changed build reloaded every cold record in the single-client phase.

## Consequences

A display read may now need SQL after a burst. Cache failure still permits the declared 30 seconds of display staleness. A context budget cannot force a suspended process to run or interrupt an independent database ownership check. Rate changes on a shared machine need repeated measurements. The [display follow-up](2026-12-24-display-warmup.md) limits the single-client fills.

## A09-05 / A12

Run the 2,000 ms Redis pause test with the race detector on both versions in two alternating orders. Start after a confirmed hot read and the pause acknowledgement. The local regression threshold is 150 ms for the full command. Keep its failures as controls. Preserve the production workload gates. For a separate HTTP comparison, start with `1573e9a` on both sides, change only the four cache and guard files and measure Redis script calls and source loaders with a disposable overlay. Use the same 3, 24 and 24 groups and 21,424 checked effects as in the [longer trial](../testing/2026-12-24-tail-attribution.md).

## A09-01 / A09-06 / A12 / Reconnection

The initial cache checks use the pool before its first projection. Additional connections and reconnections can point at a service with a different role. In a private test, replace the stopped cache endpoint with the fixture’s independent facts endpoint. Require rejection before loading or modifying a projection. Inspect the target independently, restore a real cache, and require a fresh rebuild. Also check a new connection while another is leased. Preserve the SQL fallback and the facts writer’s own fencing and durability checks.

Compare repeated display reads during an acknowledged pause of a previously healthy Redis server. Time the first lookup and later lookups separately. Keep the 200 ms adapter budget, the 25 ms optional write budget, SQL permission and source checks, and the 30 second maximum age. Evaluate a bounded delay before another display lookup on the failed generation. A failed lookup must not disable current SQL reads or conditional updates on hot records. Avoid background polling and changes to the default Host.

## Cache redirection and timing controls

The original adapter wrote 1 cache key to the empty private facts service in both redial and pool growth tests. Move topology, configuration and dataset checks onto every physical connection before its first projection. Preserve the initial connectivity check. On a display transport failure, reuse the existing 1 second retry interval for further reads from that generation only. Keep hot updates and reservation invalidation eligible. An ordinary miss or a canceled caller must not start the delay.

The first trial blocked both wrong-service accesses and cut subsequent display reads to less than 5 ms. The test still failed. It checked the retry deadline after waiting for a control reply to `CLIENT UNPAUSE`. Each case ran for over 2 seconds. Keep the failed observations. Check the deadline before waiting for that reply, record the wait separately, and verify a newer SQL revision during the pause and an up-to-date hit after recovery. Repeat the comparison in both orders.

## First display after a pause

In the corrected trial, all 4 wrong endpoints were rejected before loading. The 12 subsequent requests on the paused cache each took 1.127–3.543 ms with the retry delay and 203.102–274.718 ms without it. Waiting for the control command after the pause took a further 1.52–1.62 seconds on the patched side. Isolating this interval explains the previous failed assertion. A first display on an established pool still cost 202.892–204.545 ms.

Compare the checked pool and retry delay with a version that also gives established display lookups the 25 ms budget already used for optional writes. Time only the lookup under that child context. Authorization, SQL fallback and cache fill keep the original context. Preserve the 200 ms ceiling on opening the cache and the adapter. Check a single paused read, 8 and 32 concurrent reads on both stores, and healthy warm traffic. Check exact results and hits independently. Discard the change if it undermines healthy reads or recovery.

## Display cancellation and restricted cache access

A caller can cancel before the first connection or while a read is in flight. Keep that cancellation local. A cache timeout after a successful open can delay another display on the same generation. A caller cancellation, ordinary miss, invalid entry or error from a replaced client must not start this delay. Check the first open, a healthy miss, conditional writes during the delay and a change of source. Keep the check bounded with one timestamp and the existing mutex. The deadline on speculative writes still protects a series of writes when the service cannot open.

The connection experiment used `PING` to trigger the first check. A cache user that can inspect the service and execute the projection scripts may lack this additional permission. Use the existing fact-key existence probe for the first operation on the pool. Keep the per-connection check, including that same key, on every physical connection. Test this with `PING` denied on a disposable cache only. Keep the original experiment and verify the final adapter with the native suite.

## More observations on a healthy cache

The first lookup comparison recorded 12,288 hits in 12,288 healthy reads. With Redis paused, the longest first-wave response fell from 224.704 to 48.885 ms. All 48 cases read the new SQL revision and eventually hit it in the cache. At low concurrency some healthy p99 values and CVs increased. With 8 clients the SQLite control median rate fell from 14,891.5 to 14,491.3 reads/s. Each healthy phase had only 256 reads. Verification rejected 18 altered inputs.

Repeat both orders with 4,096 healthy reads per configuration and process. Include the canceled request and restricted permission changes on both sides. Keep all requests and wave timings. Check hits, fallback, recovery, p99 and median rates. Give particular weight to repeatable losses of healthy hits or throughput at 8 and 32 clients. Do not set a new acceptance threshold from the observations.

## One deadline per lookup

The longer trial kept all 196,608 hits and recovered every paused case. At 8 clients, median healthy rates fell from 17,919.3 to 14,381.3/s with SQLite control and from 10,928.5 to 9,521.6/s with PostgreSQL. The latter also showed a higher p99. Rates and CV moved in both directions at 32 clients. All 22 altered samples were rejected. The two processes per pair ran at different times. The added child context is a possible cost, without evidence it caused this variation.

Keep one deadline in the cache adapter. Its only production caller is the optional display path. Compare 200 and 25 ms on the same warmed connection pool using a private test-only duration set between batches. Each of 4 processes uses 2 control stores and 3 concurrency levels. Interleave 32 batches of 512 reads for each combination, alternate the starting duration and compare each pair’s hits, p99 and rate. Keep caller cancellation, the 200 ms connection and refresh budgets, the 25 ms write budget and SQL fallback. Check any chosen fixed duration separately with no runtime switch in the Host.

## Transient misses on healthy services

Of 393,216 interleaved reads, 9,176 used SQL. With SQLite control, two 25 ms batches saw 324 and 228 hits out of 512 and the remaining batches on those pools saw none. Maxima in the first affected batches were 61.627 and 58.993 ms. This is consistent with the retry delay crossing the next budget change. The shared pool prevents a causal comparison of hit counts. All reads returned the correct revision. A 25 ms fixed lookup risks needless SQL work on a healthy service.

Test 75 ms as an intermediate lookup budget under the same interleaving. This gives more room for transient delays and leaves part of the first 100 ms to complete the SQL fallback on a stalled cache. Repeat the paused service check with two fixed builds. Inspect misses and all timings. Do not interpret this budget as a request deadline or change a published gate. Keep the existing retry state and avoid adding timers or background work.

## Select a fixed 75 ms display lookup

The second interleaved trial hit on all 393,216 reads, with paired median rate changes from −2.93% to +2.59%. Rate CV fell in 5 of the 6 combinations. Both 32-client paths had higher p99 and lower median throughput at 75 ms. In 48 paused-service cases with fixed binaries, all 24,576 healthy reads hit and every case recovered the new SQL revision. The slowest call in the first wave fell from 223.074 to 100.104 ms, and in later waves from 11.477 to 6.553 ms. Healthy latency and rates moved in both directions. The fixed-build check initially tried to replace the sample count with its existing value. Changing it to 513 made that rejection meaningful. The review rejected 31, 31 and 22 altered inputs for the 3 trials.

Use one 75 ms deadline for projection lookups on an existing pool. Preserve 200 ms for opening and refreshing, 25 ms for post-commit cache work and the caller’s deadline. Keep SQL authoritative. The first lookup can still exceed 100 ms including the caller and SQL. A longer hiccup can still delay display probes for 1 second. The change targets stalled optional reads. The data do not show a general speedup on healthy caches.

## Rechecking connection failures

With the 75 ms constant in the adapter, 2 Linux race runs passed 56 tests including subtests. In 4 forced switches to empty fact services, the adapter blocked reads and writes before invoking the loader. The services remained empty. An account without `PING` could open a cache. Across 4 acknowledged pauses the first SQL fallbacks took 77.728–78.459 ms and the following 12 took 0.913–1.802 ms. The new revision was visible during the delay and in the cache after recovery. Both control stores passed the upgrade drill. These are isolated builds. The native runs will check the integrated candidate independently.
