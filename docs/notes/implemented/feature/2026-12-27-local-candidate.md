# Agent Note: Rehearse a local Go preview delivery

Status: implemented

English | [简体中文](2026-12-27-local-candidate.zh-CN.md)

## Problem

F3 exercises [an independent consumer](../../../go-preview.md), but the build tree and private module proxy disappear after each run. F4 needs a public API inventory and an inspectable handoff from a tested source revision. The maintainer has not selected distribution terms. ARM64 is deferred. Keep the release conditions in [the plan](../../../implementation-plan.md).

## Decision

As the first F4 step, record the compiled public Go preview in the default and Web builds. Compare both with the previous F3 source. Stage only a private Linux amd64 candidate after native checks. Reuse the locked E01 module export, independent notebook template, matching binaries, dependency checks, notice inventory, migration and rollback evidence. Build from a clean checkout. Verify the bundle offline in a new directory and a fresh module cache. Require a separate trusted digest for file inspection. Preserve AR01, AR06, AR08 and AR12. Do not add dependencies to either runtime.

## Alternatives considered

A public Go tag would confuse a private sparse test export with the complete repository at the same revision. The module must stay on an isolated file proxy. A source checkout with a local replace directive conceals packaging mistakes. A binary alone cannot support independent application builds. Keep reviewed third-party downloads in a separate, operator-controlled cache.

## Verification

Check exported names, signatures, interface methods, struct fields, tags and constants on both amd64 systems. Verify deterministic package bytes, exact source, SDK, executable and notice hashes, unchanged locks, independent imports and offline builds for both example profiles. Reject tampered files, changed APIs, extra paths and mismatched evidence. Reuse E01–E08 and the original A reports without assigning a new platform verdict.

The [amd64 checks](../../../f3-preview.md) passed at `fea5bee`. Both native platforms matched the compiler API inventory. Windows ran the independent notebook with the same SDK export and lock files. Its two executables matched the cross-builds. The [local Linux rehearsal](../../../f4-preview.md) reproduced 18,171,829 bytes twice. The two sets of 58 input files matched. The new module and build caches reproduced the headless and Web executables. Neither set of module locks changed.

The inspection tests rejected a different external pin, wrong SDK, unexpected path, modified locks, incomplete evidence pins and omitted notices. The [guide](../../../f4-guide.md) ran from a path containing spaces, including the default query and a byte-for-byte rebuild. A revision 3 batch replayed on 4. The rebuilt application verified two receipts and all three entries. The retained revision 3 copy was unchanged. No public distribution was performed.

## Consequences

The inventory is a preview regression check. Source compatibility still requires application builds and lifecycle checks. A digest authenticates bytes only if the operator trusts the separate channel providing it. No public release, signature policy, universal platform support, commercial terms or license grant follows from this local exercise.

## Previous installation

[The revision 4 transition](../../implemented/feature/2026-12-27-notebook-upgrade.md) also applies to the candidate archive. Rebuild the recorded revision 3 client privately. Give the packaged client an offline copy with one already committed batch. It must replay the prior operation, commit a new entry, and hand off both results to the consumer rebuilt from the template. The old copy must retain its original digest. Reuse the E08 checks for the interruption and rollback sequence.

## Native Windows consumer

The existing Windows smoke command uses the repository's developer `replace` directive. Run those same four application tests with the existing isolated E01 consumer instead. Populate the reviewed dependencies in the runner's normal cache first. Keep the sparse framework archive private to the test directory. Require matching SDK bytes, application sources and locks across Linux and Windows. Check both native Go profiles and reuse the existing Linux dependency validator. Keep the complete migration, load, browser and bundle trials on Linux. The Windows smoke result cannot qualify a Windows delivery package.

A separate Linux check opened ten modified ZIPs with recalculated test pins. Duplicate names, symlinks, a directory, compression, parent and backslash paths, truncation and wrong types or modes were all refused before extraction. The original archive extracted 59 regular files including its manifest. The remaining 58 hashes and modes matched. These checks supplement the in-tree tests and do not authenticate an untrusted pin.

## Windows delivery follow-up

The separate [Windows rehearsal](2026-12-29-windows-delivery.md) now covers native packaging and E08 on the measured product inputs. The original smoke result keeps its narrower scope. See [the SDK comparison](../testing/2026-12-29-sdk-compatibility.md) for the two protocols.
