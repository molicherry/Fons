# Agent Note: Coordinated processor recovery and explicit release changes

Status: implemented

English | [简体中文](2026-12-23-processor-recovery.zh-CN.md)

## Problem

The [processor profile](2026-12-23-optional-processor-chain.md) moves SQLite to schema 2. F1 only knows schema 1 and pins its own binary. Losing the release directory prevents a faithful restore or a return to an old processor.

## Decision

The F1 format stays unchanged. The optional build validates and publishes a WAL-aware snapshot, a bounded inventory of every registered release and its exact files, with the manifest published last. Restore verifies inputs, then publishes artifacts, SQLite and configuration in order in a fresh location. It rotates authority and preserves receipts, grants and durable choices. Cross-binary upgrades and point-in-time rollback require pinned input. Processor switches check selection revisions and use current authorization. A compile-time capability check guards the shared backup layout so the untagged binary can discard the artifact transfer paths.

## Alternatives considered

Copying only active releases saves space but breaks rollback. In-place downgrade loses evidence and can abandon commands. Choosing an older release by version alone is ambiguous when different bytes share a version.

## Verification

Linux amd64 [previous-binary tests](../../../evidence/f2a/recovery-20261223.json) ran the real `9b95525` F1 and processor binaries with [the new tool](../../../f2a-recovery.md). Both upgraded into fresh schema 2 copies and resumed from their original snapshots with the old executables. Three registered artifacts, three records and three receipts survived. No orphan was copied. The 19 existing Host scenarios passed. WAL, tampered index, pending work, publication cut, revocation and lost-ack tests cover single-store A05, A07 and A11. A deliberately parked plan first hit its deadline during a race-instrumented cold compile. Only that test fixture now allows two minutes, and its race rerun proved `STALE_PLAN` with no write. Production and performance tests keep three seconds.

The untagged Linux dependency list still has 151 entries and the same digest. The first stripped build grew 12 KiB versus `9b95525`. With compile-time guards the increase is 8 KiB. [Final native checks](../../../f2a-acceptance.md) also cover Windows Server 2022 amd64, where the previous optional executable is `f6bcafa`.

## Consequences

The manifest needs an independently trusted pin when transported. A point-in-time rollback leaves later writes outside the selected copy. Private staging and bounded disk usage remain necessary.
