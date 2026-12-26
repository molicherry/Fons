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

## Separate the executable's output policy from the adapter

A [process-level check](../../proposed/testing/2026-12-26-external-application.md) found that even an unsuccessful attempt to open a Redis cache in `c75ee01` silenced an unrelated client's logger. The driver has a single logger. A dedicated program controls its own stderr, but a storage constructor should not replace the caller’s logger. Reinstalling a previous logger on shutdown would also race other users. Simply deleting suppression could disclose a connection address or corrupt the recovery error stream.

First test a private build. Limit process-wide driver logging choices to the dedicated workspace, recovery and service executables with the data tag. Keep raw dial errors out of the logger in direct adapter use by replacing them at the client dial boundary. Retain the driver's original transport, TLS, timeouts, pool settings and the context cancellation and deadline classifications. Keep the default program and pure Web program unchanged. Do not add global state to the adapter, package dependencies to the default Host or new settings to stored data.

Repeat the unrelated client observation in fresh processes. Require the callback before and after adapter initialization, a failed operation without private marker text, and separate verification of cancellation and deadline handling. Use the existing CLI observer for SQL fallback and a single redacted recovery error. Check Linux and Windows builds and the native Redis recovery scenarios. Embedding multiple Hosts and distributing the Go SDK remain separate work.

The [isolated trial](../../../evidence/f3/amd64-recovery-20261226/diagnostics/adapter-logging-trial.json) kept one callback per independent failure across six processes and hid the adapter's missing endpoint in the application logger. Both CLI runs preserved SQL fallback and one valid fact error. The default and Web-only programs were byte-identical. All five Linux package lists matched the previous build. The combined and recovery executables each grew by 4,096 bytes.

Adopt the tested boundary. In the standalone data builds the workspace and service commands apply their output policy at command initialization, before starting any child activity. The recovery command applies the same policy on entry. These commands own the whole process and silence all go-redis diagnostics there. The storage adapter makes no automatic logging changes and exposes only sanitized dial failures. A separate caller still controls the driver logger and remains responsible for handling other driver messages. This correction neither introduces an embedding API nor certifies arbitrary drivers.

With the old adapter in a private overlay the final [tests](../../../../internal/storage/redis/client_linux_test.go) detected the lost application callback and missing dial guard. With the new adapter both tests passed 10 race-enabled repetitions. The logger survived the failed cache open, a successful open against Redis and closing that cache. Canceled and expired operations returned only their context status. The entire Redis package passed with race detection. F2 on Linux requires both tests. The F3 run verifies the F2 unit log against its command digest and recorded test list. The report reviewer separately rejects either missing requirement.

At `6d5ddb2` the [actual recovery and workspace commands](../../../evidence/f3/amd64-recovery-20261226/diagnostics/redis-output.json) used the same binary digests as the native reports. With PostgreSQL and SQLite primaries, a facts outage produced a single structured error and an optional cache outage produced no warning. Both reads returned authoritative data. No endpoint marker reached standard error. This check concerns the dedicated executables only.
