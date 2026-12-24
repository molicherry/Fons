# Agent Note: Recover isolated SQL and Redis after loss of the guest

Status: implemented

English | [简体中文](2026-12-24-fact-media.zh-CN.md)

## Problem

A Redis process restart can leave acknowledged data in the kernel cache. The [storage exercise](2026-12-24-recovery-media.md) so far covers a SQLite workspace. Neither case tests an AOF on the same volatile storage model as the SQL data and recovery markers.

## Decision

In the networkless Linux amd64 test guest, run the pinned Redis version over separate Unix sockets. Use the real fact profile, private directories, an independent manifest pin, SQLite, and the existing disk with explicit flush barriers. Stop the guest after a live fact acknowledgement, after target facts have committed and after final publication. Refuse device writes during fact restore. Reboot without volatile blocks and test a damaged AOF on an independent copy. Keep every fixture outside the shipped profiles.

## Alternatives considered

A graceful service stop flushes the kernel. Reusing a live service or repairing an incomplete log would change the evidence and could affect other data.

## Verification

The [guest test](../../../../internal/workspace/recovery_fact_media_linux_test.go) and [controller](../../../../tests/f3/media.py) ran Redis 8.0.2 with synchronous AOF and truncated loading disabled. On the same 64 MiB ext4 disk as the SQL fixture, three abrupt stops lost the unflushed control write. An acknowledgement after the snapshot survived as revision 2 while an isolated retry of the backup contained only revision 1. Both committed target AOFs survived, but only the published copy passed the full check. A separate shortened AOF was refused. Refused device I/O during fact restore led to COMMIT_UNKNOWN with no startup marker. Every case checked detached review, exact receipt replay, SQL readback and a fresh repair-free restore.

## Consequences

Only one virtual disk implementation and the single-node fact contract are tested. Do not claim physical power-loss or failover support. Require trusted test binaries and ship no Redis or VM dependencies with the Host.
