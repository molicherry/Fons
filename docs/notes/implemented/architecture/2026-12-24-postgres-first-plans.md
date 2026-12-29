# Agent Note: Bound initial PostgreSQL statistics work

Status: implemented

English | [简体中文](2026-12-24-postgres-first-plans.zh-CN.md)

## Problem

On PostgreSQL 17 a prepared receipt lookup lacking column statistics used the retention index for a full-key miss. With 12,016 rows it filtered every receipt and hit 2,478 buffers. Generic and custom plans both showed the issue. Sampling after 128 rows kept the same miss at three buffers after growth. The aggregate command measurement includes three receipt checks.

## Decision

In the optional PostgreSQL workspace, count only confirmed receipt writes. Before one subsequent write, use a separate, time-limited, ownership-fenced transaction to seed statistics on missing, small, owned receipt and outbox tables. Use fixed identifiers and key columns only. Never pass ANALYZE through the repository dialect or run it under a business row lock. Skip busy or populated statistics. Never retry a business transaction. A failed optimization cannot authorize writes. The next transaction must pass its own lock and ownership checks. No new polling, connection pools or persistent workers.

## Alternatives considered

Changing global database settings, disabling statement caching, waiting for automatic maintenance or increasing budgets does not give a bounded startup cost. Rebuilding the schema solely to encourage a different plan would complicate rollback.

## Verification

The [real store test](../../../../internal/storage/postgres/plans_test.go) committed 128 receipt-bearing transactions after a forced rollback. The next writer sampled only eligible keys. After growth to 12,016 rows the generic and custom lookup plans each touched three blocks. An existing estimate survived reopening. A competing table lock still allowed exactly one unrelated update and loss of the keeper stopped the business write. Five Linux amd64 repetitions passed with the race detector. In a separate HTTP trace the one pass across all three tables took 6.48 ms. It uses a 200 ms context and a local 20 ms lock timeout, with a 16 MiB heap limit per eligible table. Existing keeper probes retain their independent timeout.

## Consequences

One writer can spend extra time before starting its business transaction. Effects vary with the PostgreSQL planner and existing statistics. Administrators remain responsible for routine maintenance.
