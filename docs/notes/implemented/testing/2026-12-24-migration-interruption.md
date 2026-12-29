# Agent Note: Interrupt real owner migrations

Status: implemented

English | [简体中文](2026-12-24-migration-interruption.zh-CN.md)

## Problem

[A11-01](../../../acceptance-spec.md) requires migration locks, compatibility and interruption evidence. A script returning a SQL error does not cover process loss after DDL, or a connection lost after a step outside the transaction. [DATA-10](../../../detailed-design/data-execution.md) requires separately declared progress for such steps.

## Decision

Interrupt a SQLite child in the real compiled migration path after a DDL statement, and cancel a PostgreSQL migration while it waits for a known relation. Compete for each slot, inspect the ledger and schema on fresh connections, retry with the original inventory and exercise mismatched owner, dialect, checksum and epoch. Keep tests behind the optional recovery tags.

The shipped application uses transactional DDL only. Keep arbitrary SQL out of all commands and plugins. Use a separate PostgreSQL owner fixture to exercise `CREATE INDEX CONCURRENTLY` with a committed running checkpoint, dedicated locks, checks of the entire index definition and validity, and reinspection after session termination. Test both the apply and reconciliation branches, including a same-name mismatch. Restrict conclusions to this fixture.

## Alternatives considered

Adding an online index migration to an empty offline target would complicate the shipped schema without a deployment need. Assuming rollback or treating a matching name as success can destroy the only evidence of an unfinished step.

## Verification

The [SQLite process test](../../../../internal/storage/sqlite/migration_cut_test.go) passed three consecutive race-instrumented trials. A second connection received SQLITE_BUSY, exit 86 after DDL left only revision 1 and the same revision 2 applied once on retry. The [PostgreSQL test](../../../../internal/storage/postgres/migration_cut_test.go) passed six consecutive race-instrumented trials with stable lock and row postconditions. It also rejected SQLite syntax and index creation in the wrong transaction mode (42601 and 25001). The [owner fixture](../../../../internal/storage/postgres/migration_step_test.go) lost its keeper before and after index creation, retained the running checkpoint and reconciled after takeover. A different key and an invalid unique index both stayed unready, as did an identical replacement of a confirmed physical index. The native driver now requires all six observations.

## Consequences

Use disposable databases and terminate only their own fixture sessions. Operating-system crashes, arbitrary scripts, MySQL, online upgrades of a serving Host and general nontransactional migrations stay outside this claim.
