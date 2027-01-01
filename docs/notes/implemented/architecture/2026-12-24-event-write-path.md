# Agent Note: Shorten ordered event transactions

Status: implemented

English | [简体中文](2026-12-24-event-write-path.zh-CN.md)

## Problem

With eight writers, allocating an ordered sequence in the business database waits for all subsequent work under the previous stream lock. Each delivery also spends several round trips acquiring and reading the same consumer offset.

## Decision

For the built-in PostgreSQL replacement only, [F4.3](2026-12-31-ordered-storage.md) permits several logical commands to share this physical transaction. Each retains a separate receipt and ordered event. The target ACK boundary is unchanged.

Keep the stream increment as a separate statement, so a waiting publisher sees the committed subscription change on its next PostgreSQL snapshot. Then charge capacity, insert the envelope and fan out using a single data-modifying CTE in the original transaction. Offer this as an optional PostgreSQL write operation with the same SQL checks. Keep the portable path. For existing inbox offsets lock and read in one statement. Create and charge a missing offset once, then recheck concurrent creation. Keep receipt identity, ordering, effect and offset CAS in one transaction.

## Alternatives considered

A single snapshot spanning the wait can miss a new subscriber. Gaps, relaxed durability, cross-command batches and earlier acknowledgements would change recovery semantics.

## Verification

On Linux amd64, the scoped transaction selected the PostgreSQL path for 10,000 seed commands and 2,016 further writes. An existing stream used two publication statements on PostgreSQL and four on SQLite. With 12,016 pending rows, both PostgreSQL plan modes touched nine blocks for each probe and claim. SQLite used the driven key lookups. Five race runs covered the changed subscription, a missing successor, concurrent offset creation, capacity rollback and duplicate effects. The PostgreSQL tuple stayed unchanged on a duplicate. The native suites also check handoff interruption.

## Consequences

PostgreSQL-specific code increases maintenance cost. Retain it only with measured benefit. The database may still wait for storage synchronization while holding the row.

## A10 / A12

A second diagnostic exposed a separate source of variance. On a fresh PostgreSQL database with 12,016 pending deliveries for a single subscription, before statistics refresh, both generic and custom plans walked every event. SQLite also started at delivery history. Start with subscriptions and use the unique sequence and consumer keys. Use portable CROSS JOIN ordering on SQLite. In PostgreSQL, use bounded lateral lookups and recheck the exact successor outside the limit, so an absent sequence cannot advance the consumer. Apply the same filter to the idle probe and the claim. Keep lease conditions, scope, tie ordering, acknowledgement and CAS unchanged.

Reproduce plans in disposable fixtures with a pending queue and an idle subscription. Check an actual gap, expiration, and a competing stream. These queries require no schema or timer changes.

## AR03

A full HTTP trace exposed a flaw in the first patch. The transaction handed to a command is intentionally scoped, and did not implement the optional PostgreSQL method seen by the module test. The HTTP writer still executed four statements. Forward only a dialect predicate in the optional data build. Send a single WITH statement through the existing scoped QueryRow path. Treat WITH as a write for the SQL binder and preserve its rejection of transaction control, comments and multiple statements. Verify the wrapped path and its expiry.

## A10

The initial lock-and-read used a no-op update. PostgreSQL creates a new tuple even for a duplicate delivery that cannot change the watermark. Lock the existing key with `FOR NO KEY UPDATE` and return the two values in the same statement. Use the original write reservation and returning update on SQLite. Preserve first-consumer capacity and the final compare-and-set. Check simultaneous creation, effect counts and physical tuple identity during a PostgreSQL replay. The optional [one-time statistics pass](2026-12-24-postgres-first-plans.md) addresses a separate issue on new databases.
