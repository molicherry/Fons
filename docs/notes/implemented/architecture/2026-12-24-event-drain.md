# Agent Note: Reduce repeated PostgreSQL delivery planning

Status: implemented

English | [简体中文](2026-12-24-event-drain.zh-CN.md)

## Problem

The initial [native lifecycle trial](../../proposed/testing/2026-12-24-f3-native.md) left the PostgreSQL primary little headroom against the predeclared 120-second drain budget after 12,016 journaled writes. An EXPLAIN ANALYZE sample on its disposable database used outbox_history and the delivery primary key. In an empty poll it spent 0.822 ms planning and 0.155 ms executing. The driver uses a fresh plan for every parameterized call.

## Decision

Use the locked pgx statement cache for fixed queries on each fresh application pool connection. Cap the cache at 128 statements and honor a lower configured capacity, including zero. Keep the owner connection, offline utility and migration protocol separate. Measure drain time explicitly and compare on the same 10,000-row seed and workload. Preserve the single next-event rule, acknowledgement and effect boundaries, epoch verification and all existing deadlines.

## Alternatives considered

Claiming later events before confirming earlier ones breaks the ordered subscription. Grouping source and target commits would change the failure model. Raising the budget would hide the pressure and weaken comparisons.

## Verification

The two Linux amd64 trials used a single copied source tree, alternating only the [PostgreSQL pool](../../../../internal/storage/postgres/store.go) change. With 12,016 journaled writes, the initial drain fell from 115,190 ms to 86,059 ms. Both runs completed 90 cycles, retired 12,736 events and 90 tasks and verified 12,737 records and 91 effects. Cleanup took 5,892 ms and 6,897 ms respectively. These are two observations on a shared machine. The 120-second bound is unchanged. PostgreSQL migration, transaction, task, delivery, fencing and recovery tests also passed. Server inspection on a pinned connection after 144 distinct parameterized queries found 128, 4 and 0 prepared statements for configured capacities of 512, 4 and 0.

## Consequences

Parameter inference changes with server-side prepare. Plans live only on their physical connection and need finite memory. A dedicated database is already required. Pooling proxies and changing schemas during traffic remain unsupported.
