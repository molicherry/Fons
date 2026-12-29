# Agent Note: Select an installed application only after a verified offline migration

Status: proposed

English | [简体中文](2026-12-29-application-installation.zh-CN.md)

## Problem

The [private release](../../../f4-release.md) stages archives. It has no application lifecycle on machines without compilers. A revision alone cannot authorize a replacement.

## Proposal

Use a separate local installer, a trusted package hash, bounded file inventories, owner-only storage and a single exclusive operation lock. Prepare a fresh generation on the same volume. Verify immutable executable and data identities, initialize or advance by one on a closed copy, probe restart, flush and atomically publish the selection. Keep rollback points. Require explicit reconciliation of changed data. Retain data and user configuration on removal. Follow [AR01, AR09 and AR11](../../../architecture-constraints.md).

## Alternatives considered

An in-place installer saves space at the cost of losing a matching rollback point. Automatic data deletion and silent downgrade would violate the ownership and receipt rules.

## Acceptance criteria

Run compiler-free installation, restart, upgrade, rollback, removal and exact reinstallation on Linux and Windows amd64. Check corruption, mismatches, stale expectations, active writers, interruptions and post-upgrade changes. Rebuild the private candidate independently. Public promotion stays closed.

## Risks

Trust the operator and application code. Local disk and copy bounds limit the supported profile. No production key, power-failure or general multi-store recovery claim.
