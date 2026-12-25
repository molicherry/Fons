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

## A11 / Diagnostics outside the public error

While checking an interrupted joint restore at `86c8014`, stopping the private facts service caused the Redis connection pool to print a system error including the socket path. The recovery error was sanitized separately. Exercise the real `check-restore` process with a missing private socket on an otherwise valid unused copy. Inspect its two streams separately, retain only counts and known public labels, and retry with the correct service.

The locked client uses one process-wide diagnostic sink. Keep raw driver messages out of the optional data programs. Keep public errors, identities checked during readback, connection budgets and the default Host unchanged. Filtering known paths after formatting would still miss other service details. Check optional cache fallback and facts failure with a new process, then rerun native recovery and resource gates.

## Observed output and correction

On both SQL configurations the `86c8014` CLI emitted 2 lines on a failed facts check. The last line was the expected `NOT_READY` / `recovery.restored-facts` error. The whole stream was invalid JSON. On a cache miss the Host returned the correct SQL record but wrote one line containing the endpoint. A private trial with the same programs and only the driver logger changed reduced those counts to 1 and 0. The CLI error now parsed as a single JSON value and neither stream contained the test marker.

Configure a no-op logger once just before the first optional Redis client is created. Use the driver's existing `SetLogger` API. This setting affects other go-redis clients in that process as well. The optional data programs own the driver. They lose internal pool warnings and keep their structured application errors. No import-time change or additional dependency is needed. The default build and Web-only build do not include the adapter.

## Rechecking separate streams

With the new CLI test, the two `86c8014` upgrade paths both rejected the missing-service diagnostic because stderr was not a single JSON value. The logging-only build passed both upgrades and the signal test. Independent checks still required `NOT_READY`, `recovery.restored-facts`, a valid unchanged publication on retry and the SQL value with no cache warning. The driver exposes a single logger for the process. Installing the sink in the optional adapter affects other go-redis clients in that process. The external service remains responsible for its own diagnostic logs.

## Match offline diagnostics to the tested executables

The extra Linux Redis observer measures the same two endpoints before and after the change. Tie its test driver and test sources to the earlier observation and all 3 program digests to the current native upgrade report. Require one complete public facts error, no cache warning, no private marker and an authoritative read on both control stores. Reject a missing report even when the earlier diagnostic files are available. Keep this comparison outside the timed workloads.
