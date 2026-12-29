# Agent Note: Select an installed application only after a verified offline migration

Status: proposed

English | [简体中文](2026-12-29-application-installation.zh-CN.md)

## Problem

The [private release](../../../f4-release.md) stages archives. It has no application lifecycle on machines without compilers. A revision alone cannot authorize a replacement.

## Proposal

Use a separate local installer, a trusted package hash, bounded file inventories, owner-only storage and a single exclusive operation lock. Prepare a fresh generation on the same volume. Verify immutable executable and data identities, initialize or advance by one on a closed copy, probe restart, flush and atomically publish the selection. Keep rollback points. Require explicit reconciliation of changed data. Retain data and user configuration on removal. Follow [AR01, AR09 and AR11](../../../architecture-constraints.md).

Forward optional application arguments only with `run --root DIR -- ...`. Insert a literal end-of-flags marker after the installer-owned arguments in the child process. Probes never receive client input. Test that attempts to override the database and migration flags fail.

The [first Windows run](https://github.com/molicherry/Fons/actions/runs/52457116387) stopped during the first Web upgrade. A normal copy inherited its parent ACL. The frozen Web Host checks for a protected DACL. Recreate the owner and SYSTEM policy on each Web directory, verify both sides and keep the original permission checks.

The probe reports application identity but cannot detect a mislabeled Go module. Share the exact module locks and binary metadata check between builder and installer. Inspect the selected program before execution and reject a mismatch even under a newly supplied archive digest. These consistency checks do not authenticate the publisher.

Record only bounded native observations, public metadata and package identities in Git. Require an independent index digest for offline review. Bind the selected code to the measured Git tree and compare both Linux observations, both CI archives when available and the exact Windows cross-build against its native run. Keep review and production authority separate.

## Alternatives considered

An in-place installer saves space at the cost of losing a matching rollback point. Automatic data deletion and silent downgrade would violate the ownership and receipt rules.

## Acceptance criteria

Run compiler-free installation, restart, upgrade, rollback, removal and exact reinstallation on Linux and Windows amd64. Check corruption, mismatches, stale expectations, active writers, interruptions and post-upgrade changes. Rebuild the private candidate independently. Public promotion stays closed.

## Risks

Trust the operator and application code. Local disk and copy bounds limit the supported profile. No production key, power-failure or general multi-store recovery claim.
