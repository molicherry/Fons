# Agent Note: Windows amd64 artifact publication and native evidence

Status: implemented

English | [简体中文](2026-12-23-windows-processor-acceptance.zh-CN.md)

## Problem

The initial processor profile lacked a Windows storage adapter. Cross-compilation cannot verify private files, interruption, occupied handles, actual Wasm execution or owner SID enforcement. AR10–AR12, A07, A11 and A12 require separate platform evidence.

## Decision

Confine publication to the optional Windows build, local NTFS, exact entry names, private account and SYSTEM access, no reparse points or linked files, and no-replace publication from a flushed same-volume stage. Fail closed on a failed durability step. Run the CLI, independent processors, restart, recovery, rejection and crash cases on Windows Server 2022 amd64. Keep the source, command and log digests with the native result.

On [the first attempt at 158ee26](https://github.com/molicherry/Fons/actions/runs/51363164516/attempts/1) the three-stage workload timed out waiting for the named pipe response. The [same-source rerun](https://github.com/molicherry/Fons/actions/runs/51363164516/attempts/2) passed. The first result lacks timing by phase. Preserve both results. Add connect, send and response timing with the same three-second total limit and no command retries. Keep Host diagnostics off an undrained output pipe, retain partial measurements on failure and require three fresh sets of Hosts to pass separately on each platform. The earlier executable stays a separate comparison.

## Alternatives considered

A portable rename alone cannot establish no-replace or persistence semantics on all platforms. Linux execution of a Windows build cannot establish native SID, path and file behavior.

## Verification

[Run 51354194343](https://github.com/molicherry/Fons/actions/runs/51354194343) exposed an incorrect sharing fixture. A metadata-only directory handle allowed a rename. Requesting read access produced the expected sharing conflict, and publication succeeded after close. [Run 51355162212](https://github.com/molicherry/Fons/actions/runs/51355162212) established the earlier Windows build `f6bcafa`. The same binary was rebuilt from a separate checkout and pinned for the schema 2 upgrade, return to the previous Host and exact receipt replay.

The [measured history](../../../evidence/f2a/amd64-20261223/index.json) retains the 262.64 ms pipeline p95 failure, the pipe timeout, response spikes in default and tagged Hosts and the 328,752 KiB direct measurement failure. The [native run](https://github.com/molicherry/Fons/actions/runs/51373045734) passed on Windows Server 2022 amd64 with 289 default and 426 tagged tests and subtests, no skips, 19 Host scenarios, 14 recovery cases and three independent sets of latency measurements. Checks include a different local account and volume, lock contention, real grants, actual guest execution, exact filenames, reparse points, alternate streams, long paths and interrupted publication. See [acceptance and limits](../../../f2a-acceptance.md).

## Consequences

Process termination checks cover interruption. Physical power loss and filesystems beyond local NTFS require separate tests. A platform or device that cannot confirm the required flush must reject publication. The broader ARM64 and distribution gates remain separate.
