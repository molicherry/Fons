# Agent Note: Bound SQLite writer contention before borrowing a connection

Status: implemented

English | [简体中文](2026-12-23-f1-sqlite-writers.zh-CN.md)

## Problem

The F1 Host can admit 32 commands. Four connections can wait on the same SQLite writer lock, so busy retries delay the oldest calls and consume capacity needed for snapshots. This affects A03, A05-04 and A12.

## Decision

Serialize local writes per Store before borrowing a pooled connection, after the nested-transaction check. Make waiting cancellable and bounded. Keep parallel WAL readers, the commit gate, BEGIN IMMEDIATE, epoch verification, FULL durability and one transaction per command. Skip ROLLBACK after confirmed COMMIT. Read receipt, retry window and binding in one short snapshot, then recheck inside the write transaction. Keep calculation outside transactions.

## Alternatives considered

One database connection also serializes writers but would stall readers behind unrelated writes. Increasing busy waits or the pool would leave competing writers and delay cancellation. Batching changes the failure domain of otherwise independent commands.

## Verification

The new contention test on cc58891 observed four open connections and five pool waits with one held write and eight queued writers. With the fix it observes only the active writer and no pool waits. Waiters expire while the holder is still active. WAL reads progress and the slot survives panic, rollback and cancellation.

[Seven runs per version](../../../evidence/f1/sqlite-writers-20261223.json) of the [unchanged budget](../../../../tests/f1/budgets.json) on Linux amd64 gave median p95/p99 of 21.91/58.54 ms before and 7.82/9.81 ms after. Median throughput went from 849 to 1,579 commands/s and median peak RSS from 18,460 to 18,720 KiB. Each run had zero errors and 210 records with 210 receipts including warmup. `npm run verify:f1` passed 298 tests/subtests with race detection, vet, Linux build and Windows amd64 cross-builds. Windows native was not rerun.

## Consequences

The in-process limit cannot replace the physical store lock or prevent unrelated external writers. Queueing must preserve deadlines and release the slot on every exit. Percentiles on a shared runner vary.
