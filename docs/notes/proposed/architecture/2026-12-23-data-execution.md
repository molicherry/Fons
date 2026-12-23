# Agent Note: Fence optional named sources and persist reliable execution

Status: proposed

English | [简体中文](2026-12-23-data-execution.zh-CN.md)

## Problem

F2c introduces multiple independent failure domains. A successful control transaction cannot certify effects on another source. A process can lose ownership or a reply at any commit boundary.

## Proposal

Keep the default path intact. Offer an explicit profile with a SQLite or PostgreSQL primary, named PostgreSQL business stores, bounded shared pools, durable revision and generation checks, target ownership and source-local receipts. Separate rebuildable Redis cache from maintenance-only Redis facts. Commit stream sequences and outbox with facts, apply consumer effects with inbox, acknowledge by claim identity and retire only confirmed prefixes. Persist task attempts, execution grants, release checks, external reconciliation and cron/v1 watermarks. Lock test inputs, fault boundaries and budgets before measuring.

The first real handover repetition exposed a timing gap. A cancelled client can return while the database session still owns its slot. Bound server-side lock waits and require observed release before another takeover. Registration reserves the physical identity before provisioning. A missing previously enabled store can never be recreated during refresh. Use a separate workspace application so the existing F1/F2a recovery validator never accepts a partial backup of another profile.

Ordered subscriptions replay complete history. A cleanup request must split at a draining consumer’s end sequence before persisting its intent. Otherwise the required consumer could never attest to the requested watermark. The crash tests cover SQLite and PostgreSQL at P8 and before ACK. Lock the IANA 2025c time data shipped with Go 1.26.0 for cron/v1 to remove host timezone drift.

Redis 8 rejects CONFIG in Lua. Probe the controlled settings before access, check the process ID and writer again in the script, and commit all fact changes with one final HSET. Administrative configuration is fixed while writers run. One bounded read-only probe can distinguish a stale pool connection after restart. A cache miss reserves a field during a source reread. Expiration or a competing rebuild supersedes that reservation.

## Alternatives considered

A primary lock alone leaves a target unfenced. Unrestricted retries can double effects. Cache eviction rules would lose business data. Loading every driver and scheduler by default violates the headless budget.

## Acceptance criteria

Exercise A01, A09 and A10 on real services including lock loss, interrupted switching, stale claims, process death, lost replies, TTL and memory pressure, ordering, retry limits, DST and clock rollback. Test both primary combinations, Web integration and the unchanged headless build.

## Risks

Independent stores have no distributed atomicity. Restore across lineages needs maintenance. Process restart evidence does not qualify power failure, failover or full F3 backup and endurance.
