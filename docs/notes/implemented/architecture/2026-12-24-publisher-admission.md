# Agent Note: Keep ordered writers out of active slots while they wait

Status: implemented

English | [简体中文](2026-12-24-publisher-admission.zh-CN.md)

## Problem

The first [two-writer trial](2026-12-24-stream-connection-budget.md) reduced connection contention but occupied 16 source slots while only two writers could use a connection. A 107.37 ms HTTP request in a 32-client run spent 38.70 ms waiting for ordinary admission and 49.03 ms waiting for the publisher. A cache reread inside this request took 18.44 ms including its own admission.

## Decision

Use a shared source wait budget. A publisher first tries for a place in its two-writer group. Only a blocked acquisition consumes one of the 32 source queue slots. Once the group can proceed, take a source slot and a Host slot as usual. Waiting twice never means owning two queue positions. Every operation faces the original deadline, ownership, lease and pending checks. An unrelated operation can still take a free execution slot even when all queue positions hold publishers.

## Alternatives considered

Another queue could admit more than the 32 configured waiters. Reserving more connections would hide competition between logical operations and leave a longer lock queue.

## Verification

In eight Linux amd64 trials with identical 12,016-write workloads, the worst 32-client ordinary admission p99 fell from 20.50 to 3.43 ms on PostgreSQL and from 19.86 to 1.67 ms with SQLite control. The worst HTTP p99 fell from 119.73 to 97.55 and from 86.20 to 79.57 ms. The six-round median rates moved from 479 to 483/s and 536 to 580/s. Single-client p99 rose from 13.96 to 40.87 and 16.39 to 29.98 ms. The one-client writer never waited for a second writer. Five race passes filled all 32 waiting positions, verified independent transactions and all 16 execution slots, rejected excess operations, reclaimed half by cancellation, drained the rest and checked for leaks. The Host still admits at most 64 active operations and 64 waiters.

## Consequences

The group wait now accounts for more of the caller's time. When the source queue is full, a further blocked publisher receives an explicit refusal before starting a transaction. The minimum 32-client rates were slightly lower in both profiles. The change protects independent work and does not guarantee a minimum throughput gain.
