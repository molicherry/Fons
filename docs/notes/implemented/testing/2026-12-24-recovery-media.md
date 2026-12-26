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

## A11 / Cut the test disk at the control write

At `e40f2b5`, the combined guest verified the seed and `pg-ack`. It then stopped at `pg-stage/extra` because the volatile and stable images were identical. No inspection boot ran for that case. The original console log proves neither an application failure nor the exact order of the last device requests. Preserve the failed run. A direct write bypasses the guest page cache, but an unrelated flush between that write and the console signal can persist the control block. A difference elsewhere on the disk also fails to identify that block.

Give each abrupt-stop boot a unique 4 KiB control block. Only the test guest writes it, at the chosen checkpoint. Require the previous stable bytes to be zero. Process and acknowledge the complete non-FUA write, then suspend the serial device request loop until the controller terminates the guest. No later request can be acknowledged. Retain the console checkpoint, the volatile image check and the independent zero-byte check at reboot. Record the write and flush counts at the cut and compare with the final counters. Missing controls and incomplete runs must fail review.

Repeating until a favorable schedule or ignoring the canary could hide an invalid experiment. A separate control disk would have independent barriers. Use the same disk for the control and all tested stores. Reproduce the old race with a queued flush and test the new boundary against the same request sequence. Verify both real VM suites again. Normal flush, FUA, refusal and filesystem exhaustion keep their original meanings. All changes are confined to test code and evidence.

### Rechecking the measured revision

Preserve the first 36 pairs at `e40f2b5`, including the highest p99. After correcting the independent disk test, run the same calibration and 3 groups of 12 pairs again for the new revision. Require the same program and client digests, separate fresh processes, chronological order and unique raw samples across all runs, including the first 12 pairs at `636c960`. Report both 36-pair comparisons separately. The repeat measures variation with the same executables. A test-only revision cannot explain a change in speed.

All 8 direct tests passed 10 consecutive times. A queued flush persisted the unarmed control and remained unserved with a cut. A merged write needed an aligned block with a zero predecessor. A write-through control and a refused write each left the cut untriggered. Failed boots retained the last phase and available counts. A single selected case never passed the complete-run check.

In preflight the two images completed 20 and 11 cases. The 18 abrupt stops had terminal control counts and zeroed blocks on the next boot. Deleting the marker, write count or flush count at each stop failed review in all 54 trials. Both session refusals and both ambiguous commits remained unpublished. Repeat this matrix with the measured revision. Physical power loss and Windows storage are separate checks.

For `6d5ddb2` the [SQLite and Redis cases](../../../evidence/f3/amd64-recovery-20261226/diagnostics/linux-media.json) and the [joint PostgreSQL cases](../../../evidence/f3/amd64-recovery-20261226/diagnostics/linux-postgres-media.json) completed 20 and 11 cases. All 18 sudden stops matched the terminal write and flush counts and the original control block after restart. Removing each of those 3 observations in turn produced 54 rejections. [PostgreSQL restart and transport results](../../../evidence/f3/amd64-recovery-20261226/diagnostics/linux-cluster.json) include 2 passes through the 8 service interruptions and the 9 request, response and delayed delivery cases per pass.
