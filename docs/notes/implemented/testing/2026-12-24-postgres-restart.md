# Agent Note: Restart PostgreSQL across the recovery boundary

Status: implemented

English | [简体中文](2026-12-24-postgres-restart.zh-CN.md)

## Problem

A11 requires distinguishing a partial SQL restore from a lost publication reply. Closing one database connection exercises lock loss. It leaves the other database and the cluster in memory, so it cannot verify which transactions survive PostgreSQL crash recovery.

## Decision

On Linux amd64 start a private PostgreSQL 17.12 child with new data and socket directories, TCP disabled, synchronous commits, full page writes and fsync. Use two databases and a private Redis fact service. Interrupt only that child with SIGQUIT at maintenance checkpoints. Wait for exit, restart in the same directory, verify WAL recovery and examine both databases before trying to activate a copy. Run separately from timed workloads.

## Alternatives considered

A normal shutdown can checkpoint both databases. Interrupting a shared service would affect unrelated work. Per-session probes remain useful for independent connection losses.

## Verification

The Linux amd64 [cluster test](../../../../internal/workspace/recovery_cluster_linux_test.go) passed two consecutive race-enabled runs with eight immediate shutdowns per run. PostgreSQL 17.12 logged immediate shutdown and automatic WAL recovery at every point. The first harness assumed a nonzero exit status. This server handled SIGQUIT and exited with status zero, so both log checks are required. Before either commit both schemas stayed empty. After just the additional commit only its row and receipt survived. After both SQL commits new connections could verify the copy. Losing an active readback session blocked publication. Both final markers with a lost reply were reconciled. An occupied service could not be reused with a new directory. Original and new branches returned both SQL receipts and the detached Redis receipt. [Reproduce the checks](../../../../tests/f3/restart.py) separately from the load suite.

## Consequences

This covers server process failure on a local filesystem. It cannot verify hardware power loss, remote replication or promotion of a standby. The test must never accept an external data directory, process ID or database endpoint.

The first standalone run on `601323e` stopped before reaching a checkpoint. On Debian the Redis 8.0.2 server entry is a symbolic link to a program whose mode depends on its invocation name. Resolving the last path component made the program request an RDB input file. Keep the configured absolute invocation path and hash its contents. Both the version check and the private test process must use this path. The corrected driver using the same binary completed two full runs, with no change to the server settings or crash assertions.

## A11 / A missing request or reply on a live service

A stopped service, a terminated SQL backend and a caller that loses the result after publication cover different points from an interrupted commit on a live connection. On a disposable Linux amd64 cluster, hold one direction of an established private Unix socket until the recovery call has given up. The test relay handles a single connection to a server created by the fixture. Record no traffic. Do not change the driver, process network settings or application.

For each SQL slot, use the last isolation check as the barrier before COMMIT. For Redis, use the fixed transaction on the synthetic facts server. Hold the request in one test and its reply in another. Require `COMMIT_UNKNOWN` and `retry=reconcile` in both cases. Verify the exact records, receipts and ownership through independent connections, including a restart of the target facts server. No unfinished root may start or be reused. Check the original deployment and restore to entirely fresh destinations. Repeat twice with race detection, separately from latency measurement.

## Delivery after the caller has returned

Add a third timing for each of the 3 participants. A disconnected client can stop waiting while its last request is still in transit. Use the same private connection. Check that the restore has already returned `COMMIT_UNKNOWN`, inspect committed rows and the fact writer with the request still held, then release only the original pending commit to its original service. Do not reconnect, retry or synthesize a reply. Inspect through new connections again. The affected target must pass from absent to present, with the same expected receipt. Earlier commits remain visible. Later participants remain untouched. Publication and reuse remain blocked regardless of when the request was delivered.

## Live server trial

The first Linux amd64 race run passed all 9 interruptions and 8 immediate PostgreSQL restarts. With the extra database request withheld, neither SQL database contained restored rows. With the primary request withheld, only the extra database contained them. With `EXEC` withheld, both SQL databases were present and the fact dataset was empty. Each held response added the pending target to the visible set. Each late delivery produced that change only after the tool had returned. The restored fact receipt survived a Redis restart. No incomplete target could be started, verified as published or reused. The original and a complete new restore remained readable.

## Final isolated run before integration

The second race run with the fixed cache deadline completed the 8 immediate restarts and all 9 held-link cases in 59.84 seconds. Outcomes matched the first run in each case. A late original request could still become durable after the restore had already reported an unknown commitment. A single empty read at that point provides no basis to release the target. Keep the entire target isolated and use fresh services for another restore.
