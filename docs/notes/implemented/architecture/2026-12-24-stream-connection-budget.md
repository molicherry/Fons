# Agent Note: Bound connection use on a contended event stream

Status: implemented

English | [简体中文](2026-12-24-stream-connection-budget.zh-CN.md)

## Problem

In a 32-client instrumented PostgreSQL run, a command waited 166.6 ms for one stream sequence. 59 transaction starts took more than 10 ms during the same interval. Eight physical connections can queue behind the same row while reads and independent commits also wait for a connection.

## Decision

Limit the active PostgreSQL record publisher to two writers before borrowing a connection. The first test acquired both regular slots before waiting. The [queue follow-up](2026-12-24-publisher-admission.md) moves that wait ahead of the execution slots while sharing the same source queue. It has a single stream and one active binding under shared admission. Existing admission capacities and deadlines include the wait. After waiting check cancellation, blocking, pending reconciliation, lease and the normal ownership fence. Reads, planning, other updates and handoffs bypass this limit. SQLite, non-event configurations and the default build do not use it. Keep the sequence, receipt, owner revision and effect in their original transaction.

## Alternatives considered

Increasing the connection pool can lengthen the lock queue. Moving sequence allocation outside the transaction can leave gaps. Grouping independent commits changes failure scope.

## Verification

On Linux amd64, two runs per variant and profile used 12,016 writes apiece. With exact operation guards, limiting publishers lowered worst 32-client sequence p99 from 80.54 to 4.50 ms for PostgreSQL and 53.09 to 4.54 ms with SQLite control. The permit itself reached 52.07 and 54.41 ms. The worst HTTP p99 fell from 239.84 to 132.21 and from 128.87 to 105.58 ms. Both 32-client median rates rose. Mixed eight-client median throughput fell from 466.45 to 430.80/s. PostgreSQL total times including drain were 61.14 and 80.30 s without the limit, 79.23 and 60.25 s with it. Three race runs checked admission, cancellation, rebind, stop, uncertain outcomes, timeout before writing and concurrent receipt replay.

## Consequences

A blocked writer consumes one source queue position. The time to drain an existing backlog can still vary with durable commits. The [paired comparison](../../../f3-stability.md) measures the full change separately from these width trials.

## A12

On the older build, 84 of 672 distinct IDs in one 32-client run and 109 in another waited at least 10 ms for a hash bucket. Use a set of at most 128 active SHA-256 operation digests. One signal per active operation and one shared full-table signal allow cancellation without retaining request data. The same ID still serializes before planning, with control admission acquired first. In the eight width trials none of the 5,376 measured and warm-up guard waits at 32 clients reached 10 ms. Concurrent conflicting inputs still fail. The database remains authoritative.
