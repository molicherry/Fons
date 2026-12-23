# Agent Note: Windows amd64 artifact publication and native evidence

Status: proposed

English | [简体中文](2026-12-23-windows-processor-acceptance.zh-CN.md)

## Problem

The processor profile lacks a Windows storage adapter. Cross-compilation cannot verify private files, interruption, occupied handles, actual Wasm execution or owner SID enforcement. AR10–AR12, A07, A11 and A12 require separate platform evidence.

## Proposal

Confine publication to the optional Windows build, local NTFS, exact entry names, private account and SYSTEM access, no reparse points or linked files, and no-replace publication from a flushed same-volume stage. Fail closed on a failed durability step. Run the CLI, independent processors, restart, recovery, rejection and crash cases on Windows Server 2022 amd64. Keep the source, command and log digests with the native result.

On [the first attempt at 158ee26](https://github.com/molicherry/Fons/actions/runs/51363164516/attempts/1) the three-stage workload timed out waiting for the named pipe response. The [same-source rerun](https://github.com/molicherry/Fons/actions/runs/51363164516/attempts/2) passed. The first result lacks timing by phase. Preserve both results. Add connect, send and response timing with the same three-second total limit and no command retries. Keep Host diagnostics off an undrained output pipe, retain partial measurements on failure and require three fresh sets of Hosts to pass separately on each platform. The earlier executable stays a separate comparison.

## Alternatives considered

A portable rename alone cannot establish no-replace or persistence semantics on all platforms. Linux execution of a Windows build cannot establish native SID, path and file behavior.

## Acceptance criteria

Reject emulation, missing cases and skips. Exercise real files, locks, alternate accounts, case, long paths, occupied and cross-volume paths, malformed artifacts, WAL, upgrades, command receipts and real query imports on the Windows runner. Recheck the untagged profile. Use the first qualified Windows build (`f6bcafa`) as a separately pinned source to exercise a schema 2 upgrade and return to the old executable, including a pre-upgrade receipt. The earlier Linux-only build `9b95525` supplies the equivalent Linux case.

## Initial native result

[Run 51354194343](https://github.com/molicherry/Fons/actions/runs/51354194343) passed F1 but failed the occupied-directory test. A metadata-only handle permitting rename did not exercise the intended share conflict. The fixture requests actual read access, verifies a sharing or access denial and then retries after close.

## Risks

Process kills test interruption, not physical power loss or every filesystem. A platform or device that cannot confirm the required flush must reject publication. The broader ARM64 and distribution gates remain separate.
