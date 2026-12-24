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
