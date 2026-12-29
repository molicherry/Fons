# Agent Note: Explicit processor scheduling and scoped query grants

Status: implemented

English | [简体中文](2026-12-23-optional-processor-chain.zh-CN.md)

## Problem

F1 has one built-in provider. Independently built processors must preserve AR02–AR06 and AR08–AR11, including business ownership, caller permissions, dependency capture, revocation order, resource limits and the default single-process SQLite footprint.

## Decision

Enable the [local processor profile](../../../f2a-processors.md) on Linux with both `fons_wasm` and `start --processors`. Only the optional build links the F0 candidate wazero v1.12.0 (Apache-2.0). The default build retains the F1 schema, built-in provider and protected management channel without adding artifact directories, plugin tables or background scheduling.

A separate SQLite migration converts the binding to ordered members. Immutable releases, activation, configuration, grants and binding are separate. A local operator approves the digest. Installation grants no access and runs no plugin. Candidates compile outside the gate and transactions. The exclusive gate orders revision checks and runtime publication. Unconfirmed control commits or installations block admission until restart and reconciliation.

Single providers and each pipeline step get fresh instances. The Host intersects declarations, current grants, owner rules and caller permissions on named reads. It records the actual dependencies and checks them, the original execution view and authorization again at commit. Only the business owner writes, in the same transaction as the receipt.

## Alternatives considered

Linking the runtime by default simplifies packaging at a cost to every deployment. Long-lived instances reduce startup cost but risk carrying data across requests. Dynamic ordering or automatic manifest grants would let providers change order or gain access on their own.

## Verification

On Linux amd64, `npm run verify:f1` and `npm run verify:f2a` passed 306 and 360 tests and subtests respectively under race detection. Optional coverage includes 19 Host scenarios, process interruption, authorization intersection, revocation, overload and cancellation. The [run evidence](../../../evidence/f2a/linux-amd64-20261223.json) records the unchanged F1 budget and separate results for both client implementations. Built-in, single Wasm and three-stage Wasm each produced 210 records and 210 receipts including warmup with zero errors. The default builds before and after the optional change have the same 151 packages. The stripped default binary grew by 12 KiB.

## Consequences

Opting in upgrades the schema to version 2. The F1 maintenance commands cannot cover artifacts. Initialization and restart require the same executable. Trusted local installation, grants and [resource limits](../../../../tests/f2a/budgets.json) cover only the example contracts. Public distribution, online cleanup, multi-source recovery and ARM64 remain open.

The [coordinated recovery decision](2026-12-23-processor-recovery.md) adds single-store backup, upgrades and rollback to the optional build. [Windows acceptance](2026-12-23-windows-processor-acceptance.md) and the [processor/v1 wire freeze](2026-12-23-processor-v1-baseline.md) cover the tested amd64 targets. The F1 default, one-way schema change and grant boundaries still apply.
