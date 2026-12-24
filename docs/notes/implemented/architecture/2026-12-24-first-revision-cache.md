# Agent Note: Elide ineffective cache updates on first revisions

Status: implemented

English | [简体中文](2026-12-24-first-revision-cache.zh-CN.md)

## Problem

In a repeated A12 run, 7 Redis calls in an 8-client batch took over 10 ms. The longest lasted 144.085 ms. The same phase had a 145.928 ms receipt query and a maximum cache reload time of 1.232 ms. A context deadline cannot eliminate scheduler delays. Even after [speculative fills were limited](2026-12-24-display-warmup.md), every successful receipt still tried Redis for a newly inserted key.

## Decision

Only in the workspace record projection, omit a best-effort conditional update of revision 1 when no fill is requested. The owner [inserts at 1 and increments under revision CAS](../../../../examples/headless/repository.go). This cache never stores revision 0. A valid older value cannot exist, and an in-flight loader can return only a positive revision from this source generation. Keep updates at revision 2 and above, generation checks and all explicit or speculative rebuild rules. Do not change the general Redis adapter’s revision checks, including tombstones and pending loads. Keep the default Host unchanged under AR07 and AR10.

## Alternatives considered

Tracking all cached keys in a second in-process index would consume memory and require synchronization with expiry and reconnects. Silently dropping every conditional update would also miss changes to hot records.

## Verification

On Linux amd64, three race runs exercised the SQLite and PostgreSQL owners, hot changes, every replay, the expiry of a tombstone and a loader superseded mid-read. The private Redis server counted zero scripts for cold revision 1 writes without a fill. A hot update and its replay ran two. A cold display and its next hit ran four. Every [HTTP process](../../../f3-stability.md) verified 21,424 effects. The changed processes each skipped 21,423 scripts. At 32 clients the largest batch p99 was 135.36 → 120.21 ms on PostgreSQL and 121.64 → 95.67 ms with SQLite control. The matching clock data records simultaneous SQL waits and independent wake-up gaps. These observations do not imply a storage or scheduler guarantee. With SQLite control the 8-client worst p99 increased from 45.36 to 58.65 ms. Rate variation rose at both concurrent levels in both profiles.

## Consequences

This relies on positive, non-recycled revisions in one source generation. Deletion, reuse of a key or a different owner contract would require a new review. A change in write cost cannot prevent an entire process or machine from stalling.
