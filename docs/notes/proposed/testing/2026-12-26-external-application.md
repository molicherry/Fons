# Agent Note: Assess F3 from an independent application

Status: proposed

English | [简体中文](2026-12-26-external-application.zh-CN.md)

## Problem

The [acceptance cases](../../../acceptance-spec.md) exercise Host behavior, storage and separately built plugins. The [headless module](../../../../examples/headless/module.go) imports private packages. A project outside `fons.dev/fons` cannot use it to demonstrate application assembly. A working CLI, browser or WASI guest proves a different interface.

## Proposal

Use E01–E08 to track evidence for one separately versioned application. Keep the A01–A12 tests, fault controls, limits and verdicts. Link each applicable result to the exact application, contract, version, build and workload. Add a check only for an observable difference the current driver cannot demonstrate. During F3, validate the smallest usable assembly contract before freezing or distributing the SDK in F4. Preserve the small default build.

## Alternatives considered

Repeating the full fault suite for every example would make an independent run easier to find. It would also duplicate fixtures and let thresholds diverge. Giving a repository example access to private packages reduces setup but conceals missing public interfaces.

## Acceptance criteria

Require E01, E02, E03, E05, E07 and E08. Require E04 and E06 for the respective capabilities declared before the run. Record missing prerequisites as `blocked` and unexecuted available cases as `not-run`. A client, a module and a whole application have separate identities. Check the caller’s imports, the lock and the executable it actually runs. Reuse a prior observation only when the inputs and assertion match.

## Risks

A different storage slot can show isolation between processes. It cannot establish concurrent writers on the same slot or multiple embedded Hosts in one process. Conditional capabilities must not hide required functionality. The current design keeps arbitrary transports and identity providers optional.

## Verification

The [architecture constraints](../../../architecture-constraints.md) separate SDK contracts from Host implementations. The [plan](../../../implementation-plan.md) reserves SDK delivery for F4. The current tree has an independent processor project and a Web SDK. A public Go assembly contract and an independently built application remain open. This note records the proposal only.
