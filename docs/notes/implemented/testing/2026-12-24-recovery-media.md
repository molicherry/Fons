# Agent Note: Check storage faults across isolated Linux boots

Status: implemented

English | [简体中文](2026-12-24-recovery-media.zh-CN.md)

## Problem

A process exit leaves the kernel and its caches alive. A per-file limit does not exhaust a filesystem, exercise device errors or show which publication survives a hard stop.

## Decision

Use a separate Linux amd64 test build in a disposable QEMU guest with no network or shared mounts. Supply a private 64 MiB ext4 disk via a local Unix socket, keep volatile writes separate until a flush or force-unit-access request and discard them at each abrupt stop. Reboot from the surviving blocks. Hold the backup pin independently. Inject an actual full guest filesystem and failed device writes during both operations. Run this diagnostic separately from the timed and Windows suites. The Host and recovery binaries need no emulator dependencies.

## Alternatives considered

Filling a shared volume or resetting a real system could destroy unrelated state. Simulated returns above the filesystem would miss kernel error propagation, cache loss and journal replay.

## Verification

On Linux amd64 the [isolated guest](../../../../tests/f3/media.py) passed all 16 [cases](../../../../internal/workspace/recovery_media_linux_test.go) using QEMU 10.0.13, TCG, a Debian 6.12.117 cloud kernel, virtio-blk and a 64 MiB ext4 filesystem. Eight abrupt stops each lost an unflushed direct canary write. Only the two final publications survived as complete sets. The source and each fresh restore read revision 1 after reboot. Four actual ENOSPC failures and four failed device writes covered early and final backup and restore stages. Repeated use of a destination was refused. The independent pin came from a separate guest filesystem and was retained by the controller. The native [session test](../../../../internal/workspace/recovery_session_test.go) covered disconnects on both PostgreSQL databases.

## Consequences

A software block device tests one explicit cache model. It cannot establish physical power protection, hardware reliability, remote durability, Windows filesystem behavior or other filesystems. Keep ARM64 deferred.

## A11 / Windows

Use native Windows no-share file handles to cover an unavailable independent pin before publication and an unavailable seal before application startup. The offline check must also stop when any required file of a published target cannot be opened. Close the interfering handle, check the original bytes and retry only the read-only check. A process handle gives a reproducible failure on the runner without changing a storage device. Sharing checks do not emulate Windows media damage. Native results belong with the measured release evidence.
