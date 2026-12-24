# Agent Note: Measure processor overload and reactivation

Status: proposed

English | [简体中文](2026-12-24-processor-load.zh-CN.md)

## Problem

[F2a](../../../f2a-acceptance.md) measures eight clients on a fresh Host. [A12](../../../acceptance-spec.md) also calls for a populated database, concurrency 1 and 32, comparison with native Go, rejected inputs and evidence after repeated activation. The workspace has another storage layout and cannot answer those questions for processors.

## Proposal

Use the same F1 and F2a binaries, releases and one-frame clients. Register a separate [load contract](../../../../tests/f3/processors.json) before any measurement. Start with 10,000 seeded records per database. Send synchronized waves for the default, one-stage and three-stage profiles. Record accepted and rejected latencies independently. At 32 clients, allow only explicit resource-limit replies from the application, check no partial receipt, and retry the same operation IDs once after the burst. Validate record and receipt totals and replay after restart.

For the pipeline, cycle through disable, blocked invocation, fresh activation and eight-client saves. Measure the real Host process and its private disk usage during equal active and idle intervals on both amd64 platforms. Run the benchmark separately from race instrumentation. The original F1 and F2 gates stay in place. Keep the extra runner in the test tree.

## Alternatives considered

A pure guest benchmark would skip the database and authorization boundaries. Counting a rejected operation as a successful write hides overload. Reusing a failed ID with a different intent would invalidate the replay proof.

## Acceptance criteria

Require the full matrix, original F1 latency ceilings at 1 and 8, the declared F3 burst ceilings at 32 and zero unexpected errors. Verify rejection reasons and all final effects. Bound RSS, handles and disk including activation, retain the existing command window and verify idle slopes. Preserve every failed formal run.

## Risks

Worker scheduling and service times can vary on shared runners. Client synchronization must exclude thread creation. The long-lived process is still a bounded fixture. This exercise cannot prove physical durability, deployments with other payloads or another CPU architecture.

## Execution order

Run this verification after a complete F2a suite with three fresh processor sets. Match the prior executable digests, release pins, source inventory and commit. Reserve 40 minutes for the existing Windows F2a job including the additional load and equal idle interval. Keep the measured per-case deadlines and original resource and latency budgets independent of the workflow timeout. Linux may also select 1,800 seconds per phase. Avoid overlapping timed verification with race-instrumented Wasm compilation.

## Independent checks

Save the first-attempt count for every synchronized wave. Check it against request, rejection and retry totals, including the minimum progress rule. Verify the exact oversize error reasons, activation deadlines, resource samples and idle slopes both during the run and on saved data. Allow only rounding differences when recalculating floating-point slopes across Python versions. Check malformed copies of a real report without rerunning the load.

## Clock correction

Run `51491665491` completed all three Windows profiles, but the final reader correctly rejected a zero first-round median at concurrency 1 on the default Host. The sample showed 0 and 16 ms steps. Windows Python 3.12 uses a coarse tick source for `time.monotonic`. Use the high-resolution monotonic `time.perf_counter` for every elapsed interval, including barriers and resource samples. Save the clock implementation and reported resolution. Require a non-adjustable monotonic source with sub-millisecond resolution. Preserve the failed measurement and the original positive latency and timing checks. Never round a zero sample up or substitute a nominal value.

## Receipt identity and timing follow-up

In a two-row SQLite control, both records referenced the same operation and a second receipt was orphaned. The count-only join still returned two matches. It also searched by application alone for every receipt. Check every fixture row and every successful or retried operation against the driver’s own intent, using linear scans and exact IDs. Verify the stored command, scope, target, outcome and result and reject duplicates, swaps, missing rows, extra rows and changed seeds. Compare the same mapping after replay and restart. Keep individual operation IDs in memory only. Add negative controls outside the measurement interval.

Linux `fed97d4` recorded a 307.49 ms p95 in the second eight-client reactivation cycle with all 64 writes committed and a 2.09 s activation. Preserve the failed sample. Record process counters before and after each request group and elapsed times of the slowest waves using timestamps already collected. Keep activation, request, rejection and retry timing separate. Counter deltas may include scheduler and driver overhead and cannot establish causation. Do not filter observations or change any deadline.
