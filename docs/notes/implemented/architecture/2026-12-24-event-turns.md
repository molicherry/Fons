# Agent Note: Bound each event turn without sleeping through a backlog

Status: implemented

English | [简体中文](2026-12-24-event-turns.zh-CN.md)

## Problem

In the Windows amd64 trial on 1478e69, draining after 12,016 mixed writes took 109.617 seconds with a 120 second budget. The worker also caps a quick stream at about 256 events per second by waiting up to 250 ms after each full turn of 64. Every delivery uses separate source and target commits.

## Decision

[F4.3](2026-12-31-ordered-storage.md) combines the offset lock with receipt insertion for a contiguous PostgreSQL delivery. The target transaction and acknowledgment boundary below still apply.

Under A10 and A12 continue with a new turn after a full successful turn. Enumerate all ready sources each time, retain the per-source quota, recheck cancellation and acquire no future claim. Idle and failed turns wait for the regular poll. Keep task polling separate. Combine the PostgreSQL delivery and subscription compare-and-set in one statement. Use SQLite's existing immediate writer reservation. For a new contiguous event insert the unique receipt before its effect. Recheck prior receipts for duplicates.

## Alternatives considered

Preclaiming successors changes recovery and lease semantics. Grouping independent target events would change the atomic unit. Reducing sync strength or increasing the deadline would compromise the evidence. A fixed polling delay remains appropriate for idle workers.

## Verification

Each of eight Linux amd64 trials confirmed 12,016 effects. The mean drain after foreground writes fell from 32.99 to 27.98 s on PostgreSQL and from 22.25 to 9.79 s with SQLite control. Mean total times including writes fell from 65.62 to 57.99 and 47.08 to 36.01 s. Across six 32-client batches per variant and profile the worst p99 fell from 156.32 to 90.85 ms and from 131.57 to 80.45 ms. The minimum rates rose from 339 to 428/s and 419 to 510/s. PostgreSQL single-client median rate fell from 164 to 152/s. Mixed eight-client median fell from 537 to 489/s. Its worst p99 rose from 34.36 to 38.52 ms. These are combined effects of the scheduling and SQL changes. Three race runs covered full, partial, cancelled, idle and failed turns, a busy first source and a second with a malformed event. A stale watermark rolled back the ACK. Reused IDs and missing or mismatched receipts failed on both engines. See the [measurements](../../../f3-stability.md).

## Consequences

A busy stream can increase sustained SQL activity while draining. Every claim must still wait for its own source commit and every ACK for a successful target commit. Synchronous storage on the deployment machine can remain the limiting factor.
