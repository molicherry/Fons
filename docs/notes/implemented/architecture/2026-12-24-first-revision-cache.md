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

## A09-05 / A12

The combined Linux race run on `210a388` saw only 1 of the expected 2 Redis scripts on an uncongested SQLite first write after a display. Repeating the unchanged test also saw fewer scripts on a cold open and a hot update. Preserve the failing test, its log digest and every subsequent result. Inspect the real cache context, connection opening and script results with a temporary overlay. Distinguish dropped optional work from stale data, a missing SQL effect or a duplicate receipt.

Keep the 25 ms command budget and the independent 150 ms real pause check. Require exact script counts for completed work. Exercise interruption immediately after a real Redis reservation, verify that it is invisible to readers and require the next display to reload from the authoritative source. Run both owners under the race detector and repeat the combined suite. No new test switch or retry loop in the Host.

## Test separation

The unchanged 35-round repeat failed twice on SQLite. The initial post-commit projection performed 0 scripts in one case. The hot revision and replay performed 1 in another. There was no trace on those requests. A temporary overlay observed 110 repetitions of the first-revision test and 100 of the group with no failures. One command exhausted the context budget after 27.103 ms. The first change to the counters exposed another timing assumption. A replay returned the original receipt and the next display returned the correct SQL revision 2 on a miss. The assertion expected an immediate hit.

Exercise the command and the completed projection separately. Keep real simultaneous guards, replays and optional work within the original budget. Count reserve and refill with the normal adapter using a real committed receipt and an active binding lease. Use an independent test to cancel the lease check inside the loader. Inspect the actual reservation, require a miss, compare both displays to SQL and confirm the original receipt. A missing speculative value before the budget interval still fails. If the interval has elapsed, require that display recovery and a matching replay. The interval includes normal write work. It cannot identify which stage caused any particular miss.

The 100-round race check passed all 1,200 tests including subtests, with 1 observed miss after 35.742 ms. In a separate 4-round overlay, a marker on the command-only context made the loader wait for its actual deadline immediately after reservation. Explicit display reads and the direct script checks were unaffected. Of 68 forced interruptions, 44 exercised the complete miss, hit and replay sequence. Both owners rejected an overlay issuing extra scripts and one dropping all requested fills. The independent 2,000 ms server pause still had to return the write in under 150 ms. Neither the shipped binaries nor the original measurement thresholds changed.
