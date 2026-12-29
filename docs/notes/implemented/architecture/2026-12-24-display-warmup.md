# Agent Note: Reduce background work on single-client record streams

Status: implemented

English | [简体中文](2026-12-24-display-warmup.zh-CN.md)

## Problem

After [concurrent warming was limited](2026-12-24-projection-refresh.md), two PostgreSQL runs each had 672 authoritative reloads for the 672 warm and measured single-client writes. No display consumer read any of those keys. The prior cache was full at this point. Its six-batch median rate was 167.15/s, versus 139.66/s with eager single writes.

## Decision

Allow a single speculative fill attempt per cache generation and after each explicit display use. Coalesce multiple displays into one opportunity. Spend it only on an uncontended successful write. Retain conditional hot updates and cancellation of pending stale loads on other writes. Always allow explicit misses to rebuild through the A09-05 reserve and reread protocol. Keep the TTL, capacity, 25 ms context budget, lease and authoritative decisions. Use one bit of state, no timer, new queue or worker. Restrict the change to the optional data build under AR07 and AR10.

## Alternatives considered

A fixed rate limit would depend on the machine and workload. Removing all warming would cost an extra display miss even after a single interactive edit. A larger cache makes more room for unrequested data.

## Verification

The Linux amd64 race checks covered explicit display reads and intervening commits with SQLite and PostgreSQL. The Redis test expired a tombstone, ignored an old update and rebuilt the deletion from the loader. Each completed [HTTP process](../../../f3-stability.md) checked 21,424 effects. Fills fell from 768–769 to 1. Six single-client batches per build gave a median of 141.09 → 165.27/s on PostgreSQL and 207.41 → 241.11/s with SQLite control. At 32 clients, PostgreSQL’s worst p99 rose from 117.69 to 204.76 ms. In the eighth process with SQLite control, round 19 failed at p95 1,186.530 ms with zero HTTP failures. Its unchanged rerun reached 66.316 ms for that batch. Keep the failure alongside the completed comparisons. These measurements support less speculative work but do not establish consistent tail improvements.

## Consequences

A burst of independent low-rate writes may have more first display misses. The optional projection never supplies a policy decision. Rate comparisons can vary between processes and with storage pressure.
