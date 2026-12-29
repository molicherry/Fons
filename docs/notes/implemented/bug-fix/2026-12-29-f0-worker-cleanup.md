# Agent Note: Finish F0 PostgreSQL workers before closing their connections

Status: implemented

English | [简体中文](2026-12-29-f0-worker-cleanup.zh-CN.md)

## Problem

The [Linux run on the first main merge](https://github.com/molicherry/Fons/actions/runs/52491553134) panicked inside pgx while closing the second writer after a serialization conflict. A worker could publish its result before its deferred rollback. A coordinator leaving a barrier early could also close a connection still in use.

## Decision

Keep each borrowed pgx connection under one worker's control until its deferred cleanup completes. Publish the result after cleanup. Cancel and join every worker before coordinator teardown on any exit. Keep the [existing PostgreSQL experiment](../../implemented/architecture/2026-11-02-f0-acceptance-repairs.md) and its acceptance criteria intact.

## Alternatives considered

An unbuffered send still precedes deferred rollback and can block forever if the coordinator exits early. Retrying the workflow would leave the race in place.

## Consequences

The [four concurrent experiments](../../../../prototypes/f0/p1-ownership/concurrency.go) share one shutdown path. Capture backend PIDs before handing connections to workers. Each worker writes one reply into a buffer sized for all replies. Cancel before joining so pending operations can leave their barriers or lock waits. Rollback retains its one-second timeout. Only the probe and tests change. Runtime dependencies and acceptance budgets stay fixed.

## Verification

On Linux amd64 with PostgreSQL 17.12, the first run of the original probe built with `go build -race` reported a data race between rollback and close on the second writer. After the fix, ten independent instrumented executions passed all nine cases each, reported `40001` for each serialization conflict and left no schemas from those ten runs. The real-database `go test -race -count=1 ./p1-ownership`, `go vet ./p1-ownership` and `go mod verify` passed. The [worker and barrier tests](../../../../prototypes/f0/p1-ownership/main_test.go) passed 100 repetitions under the race detector, covering delayed cleanup, early cancellation and unread results. GitHub's PostgreSQL 16.14 run has separate evidence.
