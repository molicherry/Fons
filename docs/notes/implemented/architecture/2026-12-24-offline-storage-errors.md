# Agent Note: Identify offline storage failures before publication

Status: implemented

English | [简体中文](2026-12-24-offline-storage-errors.zh-CN.md)

## Problem

The Linux 64 KiB limit check failed safely but exposed only request.internal. That gives no guidance about space, file limits or hardware errors. A final publication sync has a different outcome because the name may already be visible.

## Decision

In the optional offline tool classify wrapped platform storage errors into redacted storage-limit and I/O reasons. Indicate that conditions must change before a fresh attempt. Preserve ownership loss, uncertain commit and typed validation errors ahead of native causes. Keep errors without positive evidence generic. Do not alter the default protocol or include paths, keys, filenames or driver details.

## Alternatives considered

Returning native exceptions can disclose deployment details. Marking every failure safe to retry could encourage reusing occupied targets or trusting an uncertain publication.

## Verification

The [platform tests](../../../../internal/workspace/recovery_errors_test.go) cover wrapped and joined errors, a private path, a generic fallback, ownership loss and commit uncertainty. In the [guest tests](../../../../tests/f3/media.py), exhausting ext4 during staging produced `RESOURCE_EXHAUSTED` and failing disk writes produced `NOT_READY`. The same two faults when writing each final publication returned `COMMIT_UNKNOWN`. Fresh restoration and inspection succeeded on every reboot. These mappings apply only when the underlying cause is visible.

## Consequences

Drivers can translate or hide operating system errors. The tool should not infer media health from missing evidence.

## A11 / PostgreSQL

Session and server interruptions during staging, between database commits and before publication all stopped the operation. The initial implementation reported `INTERNAL` with no recovery guidance on a closed connection. Inspect the reserved pgx connection on the error path before releasing it. Report an unavailable SQL session with `NOT_READY`, `recovery.sql-session` and `after-change`. Do not reconnect a failed transaction or interpret arbitrary end-of-file errors as database failure. Preserve a known uncertain commit, cancellation, and specific integrity errors. Require independent verification or unused destinations before proceeding.
