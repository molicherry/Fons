# Agent Note: Bound compiled code reuse during processor reactivation

Status: implemented

English | [简体中文](2026-12-24-processor-reactivation.zh-CN.md)

## Problem

The previous native lifecycle repeatedly compiled the same release. A Linux long run spent up to 2.60 s activating it, including validation, compiler allocation and a forced collection. Burst tails have little room in the original budget.

## Decision

Only after confirmed disable, an idle program may surrender its compiled image and stateless Host imports to a single in-process slot. Under `fons_wasm` charge that slot against the existing nine, evict on a different compilation or last program close. Reuse requires the same release and actual module SHA-256. ABI, wazero version and all compiler options are fixed within this Host. Reload and validate the immutable files, selection, configuration and permission checks before every reactivation. Retire the old admission permanently. Use new queues, generation, guest, memory ownership, input, session and handles.

## Alternatives considered

A guest pool shares mutable state. A persistent cache requires a new trust and compatibility boundary. Holding a program reference for each disabled release would be unbounded.

## Verification

Linux amd64 race tests covered an identical release, a changed release or module, busy retirement, slot eviction, shutdown, revoked authority and a changed file. The [paired experiment](../../../../tests/f3/compare_processors.py) used four separate Hosts in previous, candidate, candidate, previous order with the same three pinned modules. Each had 10,000 seed records, 1,056 matching new effects and receipts, seven generations and an unchanged restart. Median activation across twelve cycles per build fell from 1,441.47 to 20.48 ms. Including warm-up, the highest single-client p99 rose from 87.28 to 92.66 ms. The 87.28 ms sample came from 32 warm-up requests. Among the 6 measured batches of 192 requests on each side, the maxima were 63.68 and 92.66 ms. A [second comparison](../../../f3-latency.md#processor) showed 129.97 and 48.34 ms. The change targets repeated compilation. The regular and extended workload gates remain separate.

## Consequences

One more compiled image can remain resident while another program is active. Compilations on a cold start remain unchanged. Long-running code and queued callers must never gain access through the saved slot.

## Linux amd64 / `86c8014`

The [native processor checks](../../../f3-stability.md#processor) measured 12 and 120 reactivations, with 13 and 121 distinct generations including the initial generation. The 120-cycle median fell from 1,851.88 to 17.35 ms relative to `b9aefc4`. The 8-client bursts after reactivation had median accepted throughput of 220.43/s, CV of 9.45% and a worst batch p99 of 102.27 ms. At the end of the 30-minute idle period the Host had 16 handles and RSS of 88.10 MiB. Each of the 9,697 intended writes still matched one receipt and record after restart. All 32-client rejections were checked and retried once. Single-client throughput in the two alternating comparisons declined, so the activation gain cannot be generalized to every request.
