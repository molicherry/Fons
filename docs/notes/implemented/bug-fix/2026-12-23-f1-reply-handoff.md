# Agent Note: Keep a response handoff from rejecting a replacement request

Status: implemented

English | [简体中文](2026-12-23-f1-reply-handoff.zh-CN.md)

## Problem

At 32 sequentially reused client workers, the peer can finish reading a complete frame and reconnect before the previous reply writer returns its slot. All eight 512-command diagnostic runs at concurrency 32 lost connections with both the original Host and the SQLite writer fix plus optional profile code. The standard F1 workload uses concurrency eight and does not reach this A02-05/A12 boundary.

## Decision

Keep 32 active connections. Only if there is a reply in progress at saturation, allow the accept loop to wait for a slot for at most 25 ms. Never wait under the connection lock. Reject fully occupied reads immediately. Preserve one request per connection, cancellation, shutdown ordering and the original F1 budget.

## Alternatives considered

Increasing the limit moves the race to another boundary and adds resource cost. Waiting for EOF on the Go client alone leaves independent callers exposed. Retrying writes implicitly can obscure unknown outcomes.

## Verification

The [paused writer test](../../../../internal/controlwire/handoff_test.go) reproduced a closed pipe before the change. All four schedules and the existing overload test passed 30 consecutive runs with race detection. On the isolated F1 tree with this fix, 303 tests/subtests passed under `-race`, along with vet and the Windows amd64 cross-build.

In [eight paired runs per load](../../../evidence/f1/reply-handoff-20261223.json) of 512 measured commands on Linux amd64, both builds had zero errors at 16 workers. At 32, the writer fix alone had 105 errors out of 4,096 calls. With the handoff fix, all 4,096 calls succeeded. Every fixed run checked 522 records and receipts including warmup. The median p99 was 77.55 ms at 32. Failed calls on the previous build include fast disconnects, so its latency is not a like-for-like comparison.

## Consequences

A peer that stops reading can exhaust a grace period. Waiting must remain bounded and cannot admit work after shutdown. A full server with no replies must preserve its immediate rejection behavior.
