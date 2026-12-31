# Agent Note: Reconcile an offline restore after losing the final reply

Status: implemented

English | [简体中文](2026-12-24-restore-publication.zh-CN.md)

## Problem

A11 ends publication by writing the startup file. A stop after that write can leave a complete branch without an acknowledged response. Presence of a directory, a report or matching row counts cannot distinguish it from a damaged or used copy.

## Decision

Keep `workspace.json` last. Before publication seal the bootstrap, report and restored database digests, including facts where enabled, using the existing backup key, backup ID and separate authenticated filename. The offline `check-restore` command verifies the pinned backup, exact operation, external evidence or purge parameters, restored reservations, ownership, complete data, Web releases and startup bytes before returning the original report. It requires stopped writers and an unused isolated copy. It never replays effects, fills missing files, publishes or enables traffic. Keep `backup/v1`, regular Host and default builds unchanged.

## Alternatives considered

Trusting the local report alone permits undetected changes. Resuming partially committed targets can cross ownership boundaries. An unacknowledged backup without an independently recorded pin still requires a fresh backup.

## Verification

On Linux amd64 the race-enabled [session tests](../../../../internal/workspace/recovery_session_test.go) terminated only the backend reserved by the tool. Four cases blocked publication. A disconnect after confirmed primary commit succeeded through a new connection. Both SQL profiles returned the same report on repeated checks, rejected a changed database at constant counts and refused the copy after use. Process cuts verified a separately exported digest before and after manifest publication and an independently checked copy after bootstrap publication. A Redis restart before publication failed closed. An AOF restart after publication preserved the checked copy. Purge and pending external receipt checks also passed. The CLI and [operator procedure](../../../f3-recovery.md) cover the same options.

## Consequences

A full digest adds offline I/O and requires stable representations. A recovered branch predating the seal must be recreated for this check. Operators must still fence external participants, keep independent pins and authorize cutover.

## A11-03 / A11-04

Move the final backup integrity pass after the pre-publication fault point. Reopen the staged intent, report and seal before publishing the bootstrap and reject unlisted files. Recheck Web assets and live reservations. A lost session before a required SQL commit or on final readback must prevent publication. A disconnect after a confirmed commit may proceed only through a new isolated connection and full readback. Interrupt the owned backend of a disposable source or target, including the primary after the additional database commits. Keep the primary and extra independently fenced and preserve the original and verified bundle.

## A11-03

A process-cut test could copy the manifest digest from memory before exit, but a CLI user losing stdout had no equivalent. Add an optional `backup -pin-out NEW_DIRECTORY` for a separate, private and unoccupied location. Finish and sync a single `manifest.sha256` there before publishing the manifest. Reopen it and validate the set. A pin by itself has no validity without a complete verified set. An absent or failed export prevents publication when requested. The original no-export flow is unchanged. Trusting a different location, controlling access and storing a durable copy independently remain operator responsibilities. Exercise cuts on both sides, wrong and reused destinations, tampering, and actual CLI upgrades.

## A11 / SQLite

The normal instance lock resolves database aliases. Offline maintenance requires the named local copy. Check its last path component before taking a lock and retain its file identity from reservation through readback and publication. Refuse aliases, multiple links, or a replaced database, even when the replacement has identical bytes. On Linux use metadata without opening and closing another database handle while SQLite holds POSIX locks. On Windows read the file identity through a handle that does not follow reparse points. These checks assume a private directory and exclusive control during maintenance. They do not authorize concurrent external writers.

## A11 / loss of CLI output

The native upgrade verifies the receipt and rechecks a returned publication. The process-interruption tests stop at named publication points. Separately, in disposable Linux fixtures, close the read end of the output pipe before launching the actual backup and restore commands. Require the final output write to fail. After losing the backup reply, use only the independently exported receipt to verify the bundle. After losing the restore reply, run `check-restore` on the unused isolated target, reject a different operation and compare two successful reports. Do not replay restore on a partial target.

Rebuild the three CLI binaries with the flags and hashes of the native run. Use a private test overlay for [the upgrade driver](../../../../tests/f3/upgrade_test.go) only. In both SQL profiles include Redis facts, the additional PostgreSQL source and the Web releases. Take another backup after the isolated write, restore that cut on a third set of empty services and inspect both command receipts, current state, task and event totals, fact ownership and rollback to the unchanged source. Use additional synthetic copies only. Keep keys, connection details and process output outside the evidence.

## A11 / Interrupted external reconciliation

External receipts, multiple SQL services and interrupted publication each have a recovery test. Combine them in a Linux diagnostic using isolated services. Retain the two independent durable target receipts from [the external test](../../../../internal/workspace/recovery_external_test.go). Count every attempt to call that target. Add a PostgreSQL source, ordered events, Redis facts and a separate cache to both primary profiles. Keep the ten negative evidence cases. Terminate a child after staging the confirmations, after each SQL commit, after facts, immediately before and just after final publication.

Check SQL records, receipts, settlements and the facts service prior to activation. The uncommitted SQLite copy can still contain the source image. An incomplete target stays isolated even where a service has committed. Check the published copy with the original export, including after restarting its facts service. Take a new backup and recover again on fresh services without reapplying the earlier evidence. Check the original send keys, unknown attempt history, successful tasks and absence of redispatch. Only a temporary test build receives instrumentation. The target is a test process with durable files and does not represent an independent provider's availability or assertions.

## Verification of lost command output

On Linux amd64 [all 6 drills](../../../f3-stability.md#recovery) passed. All 24 disconnected commands ended on `SIGPIPE`. The separate pin identified the correct manifest in all 12 backups and each of the 12 restorations was confirmed on an unused target. Replaying results from 2 generations gave no extra effect. The original stayed at revision 1 and the second copy at revision 2. The second restored Host stopped in 3 to 12 ms. The reviewer rejected 17 changed fields. These are extra checks of the Linux binaries at `86c8014`.

## Confirmation history after a second recovery

All 24 [joint interruptions](../../../f3-stability.md#recovery) preserved the expected commit boundaries. Each of the 4 runs kept the original 2 target calls and 2 confirmations after another backup and restore. The interrupted attempts retained their unknown outcome. There was no second claim or second application of the evidence. All 18 changes to the test summaries were rejected. Interrupting the facts service also exposed a separate [driver diagnostic](2026-12-24-offline-storage-errors.md).

## PostgreSQL readback after a confirmed commit

On Linux amd64 at `9b16e9e` the [PostgreSQL media guest](../../../../internal/workspace/recovery_postgres_media_linux_test.go) verified ten cases. In the eleventh (`pg-precheck/primary:eio`), it correctly classified the refused preflight write. After reboot the restore on a fresh destination reported an occupied primary. A single repeat passed. Those logs cannot establish which reservation failed.

Closing a pgx client sends Terminate without waiting for the backend to leave `pg_stat_activity`. Releasing the committed client at the first isolation check let one extra database escape the overlap in six control cases. We then held it until a second check. On `9b16e9e` with only this test overlaid, readback failed with an occupied slot for both databases in each of four rounds. The [new physical connection](../../../../internal/storage/postgres/offline.go) takes both advisory locks as before. If the sole other client has the PID recorded on this operation’s corresponding committed connection, it polls at 10 ms intervals for up to one second within the original deadline. Each probe clears the statistics snapshot and checks all clients, prepared transactions and locks. Access still requires an empty client set apart from the new session. No PID or application name exempts a connection. Even PID reuse could only delay refusal. Initial reservations, `check-restore` and later publication checks have no waiting allowance. No command replays a commit.

Five race-enabled runs against PostgreSQL 17.12 passed all six [backend cases](../../../../internal/workspace/recovery_backend_test.go), the existing session loss cases and offline maintenance checks. The test observed both reservations and the repeated isolation check from a separate database before releasing the previous client. The primary and extra cases verified published data. A persistent client, a different client with the same name, a new arrival during the wait and cancellation all left the bootstrap absent. The test models delayed backend exit. It cannot identify the process responsible for the original guest failure.
