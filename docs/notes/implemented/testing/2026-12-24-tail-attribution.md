# Agent Note: Separate request stalls from processor and commit costs

Status: implemented

English | [简体中文](2026-12-24-tail-attribution.zh-CN.md)

## Problem

The [amd64 results](../../../f3-acceptance.md#results) retain misses on a single client, after reactivation and in eight-way HTTP writes. Process counters and whole-device totals do not show which part of each request stalled.

## Decision

Keep the A12 budgets, release pins, deadlines and durability settings. Profile disposable Linux processes separately from acceptance. Measure execution, queueing and durable commits at their actual boundaries. Use independent workload comparisons in both orders and verify the committed effects. Keep tracing out of the default executable. Compare fresh amd64 builds to the archived default hashes and keep failed runs.

## Alternatives considered

An overall mean can hide individual stalled waves. Tracing every production request would add cost to all deployments. Reusing running Wasm guests could carry mutable state across commands.

## Verification

On Linux amd64, 768 three-stage commands spent 10.942 s inside the engine. The 2,304 guest starts took 7.482 s, and storage commits totaled 0.638 s. At eight clients, 2,048 commands accumulated 47.836 s, including 19.563 s in 6,144 guest starts and 17.526 s waiting for execution. These totals include simultaneous operations. Twelve reactivations per build isolated compilation cost. The HTTP probes matched every request rank to its own command. One previous 167.74 ms request spent 79.70 ms on an unrelated operation guard. Another run showed 38.70 ms of admission wait in a 107.37 ms request after a first attempt at throttling. See the [methods](../../../f3-stability.md) for the paired comparisons and separate native checks. The base Linux executable and all 151 package names matched the archived default.

## Consequences

Sampling changes timing. A controlled difference can identify avoidable work without explaining a past hardware stall. Client latency still includes RPC and scheduler delays.

## A12

The first integrated probe found an outlier at one client. A phase-wide commit maximum and a client maximum need not belong to the same command. In test overlays only, correlate each synthetic client interval with the corresponding invocation, operation guard, publisher permit, PostgreSQL begins, sequence, receipts and commits. Use the operation digest only as a temporary in-process lookup key. Discard it when the client returns. Export numeric stage totals for the same samples selected by the existing percentile ranks. Include warm-ups separately and test rejection of missing and mismatched measurements.

Keep the full second processor comparison and first integrated HTTP comparison. Verify both with the same effect, resource and sample checks, selecting the original binary hashes or interim commit where appropriate. For the extended 32-client trial verify its distinct sample count and 14,032 effects. For the worker trial verify both variants contain identical workloads with 12,016 effects each. Keep trial data separate from the native pass verdict. Alter each type of diagnostic in memory and require rejection.
