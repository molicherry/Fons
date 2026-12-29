# Agent Note: Limit owner purge to a fresh recovery copy

Status: implemented

English | [简体中文](2026-12-24-owner-copy.zh-CN.md)

## Problem

[A11-02](../../../acceptance-spec.md) separates disabling from an explicit owner purge. The headless Host checks disable and reenable. The [workspace recovery utility](../../../f3-recovery.md) preserves all owners. Reusing online cleanup for business deletion could erase retry evidence or leave another owner's references unresolved.

## Decision

Apply AR03, AR09 and AR11. Add `purge-copy` as a distinct local maintenance action only in the optional recovery tool. Require the custodian key, source Host and trusted backup digest, writer isolation, operation ID, exact `example.transform` owner, storage identity and positive expected row count. Use the checked migrations, staged transaction and bootstrap-last publication of an isolated restore. Permit one SQLite or PostgreSQL primary with no extra services or retained Web releases, no events, no pending effects or commands and no remaining command receipts after normal retention. Only unrelated completed local counters may coexist. Reject unknown control entries and dependencies. Preserve the original workspace, backup, shared tables, migration ledger and counters. Report the change and independently read back the new owner state before starting the copy.

## Alternatives considered

An in-place command would add a destructive path to the running Host and require rollback across live services. A configurable table list cannot prove ownership. Ordinary disable and receipt expiration remain independent operations.

## Verification

On disposable SQLite and PostgreSQL databases the [purge cases](../../../../internal/workspace/recovery_purge_test.go) ran the actual utility, removed two records with three revisions from each copy and kept the independent counter at one. Original and ordinary restored databases retained two records. The copy rejected an expired write and accepted a fresh creation. Wrong owner, scope, count, occupied destinations, live receipts, a reference, incomplete control, a task, a schedule and an interruption before publication did not yield a startable copy. Both engines passed the historical receipt, Web selection and binding suites after the corrections below. Invalid digest text was rejected by the tables themselves. The original test assumed it would reach the reader and was corrected to verify the constraint codes.

## Consequences

A selected backup or earlier deployment still contains the original data. This is a logical change in a new dataset, with no promise of erasure from media, retained copies or external systems. Cross-source purge requires a separate dependency protocol.

## Control inventory correction

The existing backup query checks that the expected selection and binding exist. It misses an extra selection that startup rejects and a missing configuration that startup would reseed silently. Validate the exact single-module control inventory on the ordinary backup and readback paths as well. Leave the generic storage API unchanged. Test absent and foreign entries with the two real engines.

## Historical receipt correction

AR05, AR06 and A11-03 also require old command results to stay within the right target. A count and the latest row comparison cannot establish this for an earlier revision. Before publishing a backup or a new workspace, stream the retained receipts through the workspace contract. Check the operation time and window, grant target, result ID and unique revision against the existing owner row, result contract, digest syntax and lifetime. Keep JSON extraction in the two SQL adapters. Do not invent missing requests or claim to recompute a digest from a normalized result. Test a damaged older revision with the latest one intact.

## Web binding correction

The first strict control check incorrectly assumed that every workspace had exactly one extension binding. Both real Web backups failed at the control check. Keep the built-in binding mandatory, derive additional live providers from the enabled release manifests and permit unbound historical slots only in the Web profile. A missing, extra or wrongly assigned slot must block the cut. Re-run the actual installed, disabled and restored releases.
