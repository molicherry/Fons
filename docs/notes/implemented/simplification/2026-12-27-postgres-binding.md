# Agent Note: Reduce PostgreSQL parameter translation work

Status: implemented

English | [简体中文](2026-12-27-postgres-binding.zh-CN.md)

## Problem

The [PostgreSQL comparison](../../../f3-attached.md#external-clock) retains intermittent stalls. WAL and lock waits overlap with slow batches. The optional adapter also allocates a list of every word and rebuilds every SQL string byte by byte, even for statements with no parameters. Measure this separate source of CPU and allocation work. AR03, AR04, AR06 and AR12 still apply.

## Decision

Read only the first SQL keyword, keep the existing lexical checks and copy whole spans around placeholders. Leave all driver and ownership checks, parameter binding, read-only transactions, two ordered publishers, stream locking and synchronous durability in place. Use no shared cache.

## Alternatives considered

Retaining a global SQL map increases per-Host state and could retain caller input. Coalescing independent PostgreSQL publications holds the stream lock over more owner writes and broadens rollback. Delaying dispatch or changing WAL durability can invalidate the acceptance comparison.

## Verification

Compare the old and new translators on valid and rejected syntax, both access modes, closed scopes, escaped quotes, Unicode separators and a deterministic generated corpus. Measure time and allocations with fixed repository statements. Reuse the F2 HTTP client for both primary bindings, ordered delivery and reconciled receipts. Keep poor runs. Treat lower allocation cost separately from any latency claim.

The Linux differential run agreed on 500,000 generated inputs including invalid forms and closed transactions. The [repository tests](../../../../internal/storage/postgres/parameters_test.go) passed three race runs. Median costs in four benchmark runs per implementation fell from 966 to 398 ns for the probe, 2,138 to 977 ns for the receipt and 420 to 121 ns without parameters. The corresponding allocations changed from 392 to 160 bytes (7 to 1), 1,096 to 352 bytes (9 to 1) and 232 to zero bytes (6 to zero). Keep the simpler copy for this bounded CPU and memory saving.

Two opposite orders with the same F2 driver and PostgreSQL 17.12 passed all 200 processes. Exclude the eight calibrations. At 32 clients, each binding had 48 measured pairs, 144 batches per arm. With PostgreSQL primary the pooled rate moved from 488.67 to 486.97 calls/s, median batch p99 from 76.12 to 77.85 ms and rate CV from 13.84% to 14.84%. Batches with p99 ≥100 ms dropped from 26 to 17. The worst p99 rose from 228 to 234 ms. With SQLite control and PostgreSQL attached the corresponding rates were 541.10 and 558.18, median p99 70.37 and 68.08 ms and CV 13.10% and 13.47%. Both had 15 batches at or above 100 ms. The worst rose from 231 to 251 ms.

In the reverse order, the eight-client primary rate fell from 468 to 452 calls/s and median p99 rose from 25.66 to 28.78 ms. At 32 clients the attached slow count went from 11 to 4 in the first order but 4 to 11 in the second. The method reduces translator work. These development trials do not support a general end-to-end speedup or a latency guarantee.

## Consequences

The rewrite must not affect a quoted value or widen the repository dialect. Storage stalls can dominate any CPU improvement. This experiment cannot assign a cause to an earlier individual stall.
