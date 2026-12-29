# Agent Note: Reduce ordered delivery commits while draining a backlog

Status: implemented

English | [简体中文](2026-12-24-event-handoff.zh-CN.md)

## Problem

[Windows run 51491665342](https://github.com/molicherry/Fons/actions/runs/51491665342) on `3b08a97` missed the 120 s A12 drain deadline for PostgreSQL business data and a SQLite control store. At timeout 11,980 of 12,016 deliveries were acknowledged. The target had 11,980 effects, zero failed deliveries and no worker errors. [Prepared statements](../architecture/2026-12-24-event-drain.md) help planning, but dispatch still commits one claim, one inbox with its effect, and one ACK per event.

## Decision

Keep [ordered subscription rules](../../../detailed-design/data-execution.md) and the limit of 64 sends per source and turn. After a confirmed target commit, use one bounded source transaction to CAS the original attempt, advance its ACK watermark and claim at most one eligible event. Keep the existing selection order and subscription filters. Send only after confirming this transaction. On the last slot or target failure, finish without taking another claim. Retain independent source and target ownership checks.

Treat an invalid next envelope as a separate application error so it cannot erase the preceding ACK. An SQL failure rolls back both source changes. If the commit outcome is unknown, expose no new delivery and let the existing domain barrier stop admission. Preserve compatibility with previous claims, attempts, ledgers and migration checksums.

## Alternatives considered

Concurrent sends or claiming a prefix could amortize work but would violate single-event ordering and lease rules. Decreasing synchronous durability or increasing timeouts would invalidate the recorded workload. A multi-event target transaction changes visibility and rollback of effects.

## Verification

On `b9aefc4` the SQLite and PostgreSQL [handoff and crash tests](../../../../internal/modules/events/handoff_test.go) and the 64+1 [worker turn](../../../../internal/workspace/data_test.go) passed on Linux and Windows amd64. The [native suite](../../../f3-acceptance.md) drained the initial 12,016 events with zero measured request errors. SQLite control and PostgreSQL business data took 14,762 ms on Linux and 89,790 ms on Windows. The PostgreSQL profile took 49,044 and 63,642 ms respectively. Each run completed 90 cycles, recovered 12,737 effects and stayed within the original 120-second drain deadline. The default binaries retained the F2 hashes. The [paired measurements](../../../evidence/f3/amd64-20261224/diagnostics/event-drain.json) record the comparison below.

## Consequences

Each combined source transaction holds locks for slightly longer. A failed source commit may leave the previous target effect for deduplication. A crash after commit may require reclaiming the single new lease. Timing gains depend on storage and scheduling.

## Comparison

On Linux compare two pairs in opposite order. Each uses 2,048 ordered events with 1,024-byte JSON payloads staged before timing, PostgreSQL 17.12 as the additional source and SQLite as the target, a fresh database pair per sample, one worker, 64 deliveries per turn, and no polling sleeps. Count successful physical source writes and all target effects. Expect 4,096 source commits in the separate path and 2,080 with the combined operation. Keep elapsed time descriptive. The 120 s deployment deadline still applies to the full native workload.

## Initial verification

[The benchmark](../../../../internal/modules/events/drain_test.go) observed 4,096 and 2,080 source commits for 2,048 acknowledged effects in both orders. Linux amd64 with Go 1.26.0 and GOMAXPROCS 4 measured 83.58 then 275.9 events/s and, in reverse order, 209.1 then 110.1 events/s. A shared machine does not isolate every timing difference. SQL failure, lost commit reply, malformed successor, exit 88 after the combined commit and the 64+1 worker case passed three runs with the race detector on both database engines.
