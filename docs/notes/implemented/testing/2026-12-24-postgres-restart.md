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
