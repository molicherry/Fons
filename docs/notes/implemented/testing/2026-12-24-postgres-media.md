# Agent Note: Recover a joint PostgreSQL and Redis deployment after a guest stop

Status: implemented

English | [简体中文](2026-12-24-postgres-media.zh-CN.md)

## Problem

The [cluster crash](2026-12-24-postgres-restart.md) keeps the filesystem alive. The [fact guest](2026-12-24-fact-media.md) uses SQLite for SQL data. Neither loses the PostgreSQL server, volatile writes to two databases, Redis and the maintenance process in one interruption.

## Decision

For A11 and AR07, AR09–AR12 extend only the optional Linux amd64 media fixture. Initialize a new PostgreSQL 17.12 data directory with checksums for a private ext4 image. Run the server without privileges inside a networkless QEMU guest, use private sockets only and retain full page writes, synchronous commits and fsync. Include separate source, destination and retry pairs, independent Redis 8.0.2 synchronous AOF directories and an external pin. Kill the VM during staging, after each SQL commit, across the fact and publication boundaries and after a live acknowledgement. Inject refused device writes before each restore commit. Keep the existing 64 MiB matrix and production limits.

## Alternatives considered

Killing a server leaves the kernel page cache and other services intact. Modifying the underlying host disk or interrupting real services risks unrelated data. A new storage emulator would make the two trials harder to compare.

## Verification

The first guest exited before seeding because the PostgreSQL module directory was missing. After adding the empty directory, PostgreSQL 17.12 and Redis 8.0.2 passed all 9 cases in 19 boots on the 384 MiB image. All 7 power cuts lost the unflushed control. Both refused writes caused a real I/O error and `COMMIT_UNKNOWN`. After the first failed commit both targets were empty. After the second, only the additional database had committed. All inspections found the expected WAL replay, SQL rows, receipts and fact state. Only the complete publication passed `check-restore`. Each case recovered to fresh stores. The same Host and probe passed the 20 cases on the 64 MiB image in 41 boots. All 5 populated staged or published fact stores matched the original receipt. Review rejected one altered observation per case.

## Consequences

This extra fixture needs the locked PostgreSQL tools and their local runtime files. One virtual device cannot establish hardware power-loss protection, failover, replica behavior, Windows filesystem behavior or deployment-specific external reconciliation. Keep the ARM64 deferral.

## A11-04

After a fact commit, a prior writer token alone is insufficient evidence of the contents of the staged AOF. For both independent guest images, before opening an application, read the restored primary’s ownership fields and check the complete isolated Redis image against that lineage and epoch. Require one current object and its exact original receipt. Include the cut before publishing the bootstrap, where starting an application is never an option. Require this evidence in the reviewer and reject its removal.
