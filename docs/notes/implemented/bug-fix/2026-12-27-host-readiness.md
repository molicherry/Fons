# Agent Note: Bound public module work and reject invalid activation early

Status: implemented

English | [简体中文](2026-12-27-host-readiness.zh-CN.md)

## Problem

The [Go preview](../../../go-preview.md) promises bounded resources. Its public Scope directly exposes a lifecycle value with a callable Close method through type assertion. Registration has no per-module limits. A tracked task can return an error while the required module continues serving until shutdown. The Web handler also checks the current activation revision after selection and owner migrations. A stale request can advance an offline copy before being rejected.

## Decision

For AR02, AR08 and AR10 provide a private adapter for the two public registration methods only. Allow 32 simultaneous tasks and 128 cleanup registrations per module generation. Bound diagnostic names to 127 UTF-8 bytes. Release a task slot after actual return. When a tracked task reports failure outside cancellation, close new admission on this Host, end its streams and continue to join real cleanup. Keep successful completion possible for short tasks. Preserve the existing demarcation between trusted Go and untrusted input.

For AR04, AR09 and AR11, validate an existing Web activation revision with the binding and selected app before applying DDL. Keep the registry CAS at activation. Reject inconsistent partially applied owner ledgers. Preserve the already tested all-owner interruption point, previous snapshots and both protocol versions. Keep the default executable and public signatures unchanged.

## Alternatives considered

Trusted modules could enforce limits and health individually, but the Host owns readiness and reload boundaries. Changing the shared lifecycle implementation would affect unrelated executables. A preflight alone cannot replace the final activation check.

## Verification

Use existing A02, A03, A08, A11, E01, E05 and E08 checks. Add focused failing examples only for uncovered public cases, including concurrent registration, capacity reuse, cancellation, startup and runtime failures, isolated peers and stale activation before upgrade. Verify clean exits and redacted errors under the race detector. Reuse both native workflows and the external application version matrix.

The original implementation failed the new scope, worker health, owner ledger and Web revision probes. With the fix, the [Host cases](../../../../sdk/host/readiness_test.go) and [activation checks](../../../../sdk/host/web_preflight_test.go) pass on Linux amd64. Five Web runs and three default runs passed with the race detector. They cover late registrations, startup failures, independent Hosts, cancellation, rejection before migration, and the supported all-owner restart point.

The default and Web Go exports match `68dabfc`. The E01 independent build, E05 isolation and E08 upgrade checks remain the integration tests. A successful API inventory comparison cannot establish these behaviors.

## Consequences

An unexpected worker failure reduces availability because the preview treats every module as required. The process still owns cleanup until Close completes. Limits apply to tracked work and cannot isolate arbitrary native code. Application code must check registration errors and dispose of resources that were never registered.

All ten Host checks ran on both [native platforms](../../../f3-preview.md#systems) at `fea5bee`. The Linux combined race run covered worker startup, active failure, cleanup, peer isolation and stale Web activation. The preview requires cooperative module code and a final Close even on failure.
