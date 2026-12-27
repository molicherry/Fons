# Agent Note: Rehearse a local Go preview delivery

Status: proposed

English | [简体中文](2026-12-27-local-candidate.zh-CN.md)

## Problem

F3 exercises [an independent consumer](../../../go-preview.md), but the build tree and private module proxy disappear after each run. F4 needs a public API inventory and an inspectable handoff from a tested source revision. The maintainer has not selected distribution terms. ARM64 is deferred. Keep the release conditions in [the plan](../../../implementation-plan.md).

## Proposal

As the first F4 step, record the compiled public Go preview in the default and Web builds. Compare both with the previous F3 source. Stage only a private Linux amd64 candidate after native checks. Reuse the locked E01 module export, independent notebook template, matching binaries, dependency checks, notice inventory, migration and rollback evidence. Build from a clean checkout. Verify the bundle offline in a new directory and a fresh module cache. Require a separate trusted digest for file inspection. Preserve AR01, AR06, AR08 and AR12. Do not add dependencies to either runtime.

## Alternatives considered

A public Go tag would confuse a private sparse test export with the complete repository at the same revision. The module must stay on an isolated file proxy. A source checkout with a local replace directive conceals packaging mistakes. A binary alone cannot support independent application builds. Keep reviewed third-party downloads in a separate, operator-controlled cache.

## Acceptance criteria

Check exported names, signatures, interface methods, struct fields, tags and constants on both amd64 systems. Verify deterministic package bytes, exact source, SDK, executable and notice hashes, unchanged locks, independent imports and offline builds for both example profiles. Reject tampered files, changed APIs, extra paths and mismatched evidence. Reuse E01–E08 and the original A reports without assigning a new platform verdict.

## Risks

The inventory is a preview regression check. Source compatibility still requires application builds and lifecycle checks. A digest authenticates bytes only if the operator trusts the separate channel providing it. No public release, signature policy, universal platform support, commercial terms or license grant follows from this local exercise.

## Previous installation

[The revision 4 transition](../../implemented/feature/2026-12-27-notebook-upgrade.md) also applies to the candidate archive. Rebuild the recorded revision 3 client privately. Give the packaged client an offline copy with one already committed batch. It must replay the prior operation, commit a new entry, and hand off both results to the consumer rebuilt from the template. The old copy must retain its original digest. Reuse the E08 checks for the interruption and rollback sequence.

## Native Windows consumer

The existing Windows smoke command uses the repository's developer `replace` directive. Run those same four application tests with the existing isolated E01 consumer instead. Populate the reviewed dependencies in the runner's normal cache first. Keep the sparse framework archive private to the test directory. Require matching SDK bytes, application sources and locks across Linux and Windows. Check both native Go profiles and reuse the existing Linux dependency validator. Keep the complete migration, load, browser and bundle trials on Linux. The Windows smoke result cannot qualify a Windows delivery package.
