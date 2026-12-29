# Agent Note: Pilot a release acceptance ledger with genuine workflow observations

Status: proposed

English | [简体中文](2026-12-29-release-ledger-pilot.zh-CN.md)

## Problem

An independent business consumer must check whether [application composition](../../../go-preview.md) works with versioned decisions and audit history outside the example contract.

## Proposal

Build a separate release ledger from the public SDK. Intake real Fons CI identifiers and digests without collecting credentials. Keep operator review, permissions, operation receipts, transition checks and migrations inside the application. A review here has no release or deployment authority.

## Alternatives considered

Another synthetic notebook would exercise existing E01 behavior without a different business workflow. A production migration would exceed the [Talus boundary](../../../design.md#section-15).

## Acceptance criteria

Operate the pilot against the earlier F4 evidence. Test authorization, stale writes, replay, migration, restart, rollback protection and retained user data through the same tools as an external developer.

## Risks

The pilot is a local engineering record. It cannot authenticate arbitrary remote CI status or replace production approvals.
