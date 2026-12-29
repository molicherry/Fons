# Agent Note: Pilot a release acceptance ledger with genuine workflow observations

Status: implemented

English | [简体中文](2026-12-29-release-ledger-pilot.zh-CN.md)

## Problem

An independent business consumer must check whether [application composition](../../../go-preview.md) works with versioned decisions and audit history outside the example contract.

## Decision

Build a separate release ledger from the public SDK. Intake real Fons CI identifiers and digests without collecting credentials. Keep operator review, permissions, operation receipts, transition checks and migrations inside the application. A review here has no release or deployment authority.

Provide an optional operator command mode in the application for bounded imports, queue pages, review by exact digest and audit. Check an explicit caller credential through the same Host policy. Reject changed observations for an existing run. Each imported run has its own receipt, so a stopped batch can be resumed.

## Alternatives considered

Another synthetic notebook would exercise existing E01 behavior without a different business workflow. A production migration would exceed the [Talus boundary](../../../design.md#section-15).

## Verification

The [local trial](../../../f4-apps.md) at `22bd74e` matched metadata for 12 runs, 13 jobs and 10 artifact references. After migration and restart, the ledger contained 12 confirmed observations, 24 receipts and 24 audit events. The revision 2 package was identical in the final Linux RC. The final installer read both the original and a restored copy. Three isolated native exercises covered rejection of incorrect roles and stale writes, interruption recovery, replay, migration, rollback safeguards and retained data. The pilot passed five race-test iterations. The [operator guide](../../../releasebook.md) describes scope and recovery.

## Consequences

The pilot is a local engineering record. It cannot authenticate arbitrary remote CI status or replace production approvals.
