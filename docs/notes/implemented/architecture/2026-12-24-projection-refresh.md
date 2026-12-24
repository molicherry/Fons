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
