# Agent Note: Coordinated workspace recovery in a maintenance window

Status: implemented

English | [简体中文](2026-12-24-workspace-recovery.zh-CN.md)

## Problem

The [data profile](2026-12-23-data-execution.md) spans separately committed stores. A single database copy can lose a receipt route, acknowledge a missing effect or revive a revoked grant. The [processor recovery tool](2026-12-23-processor-recovery.md) correctly rejects this layout.

## Decision

Apply AR01, AR03, AR06, AR09–AR12 and DATA-10 in a separate offline tool. Require explicit confirmation of writer shutdown. Hold the workspace lock, SQLite writer reservation and PostgreSQL slots and table locks. Verify Redis identity, durability settings and unchanged contents. Refuse pending control transitions, undrained deliveries and unrecognized effects. Preserve local tasks and their attempts. Freeze all ready SQL sources, the durable Redis hash, release inventory, compiled migration digests and retention floors. Omit cache contents and unregistered files. Seal bounded data snapshots with the standard library and an independently held versioned key. Publish [backup/v1](../../../contracts/backup-v1.schema.json) last and keep the trusted digest separately.

Verify the entire set before changing a target. Use only new directories and empty service databases, trusted compiled DDL and verified Web bytes. Issue a fresh lineage, epoch and command windows. Retain old window routes for result reads and reject unknown old writes. Keep historical event namespaces intact and start new streams. Require renewed task authorization and explicit Redis maintenance takeover. Publish configuration last. Keep the original installation untouched for a rollback before reopening traffic. An interrupted restore cannot reuse a partially populated target.

## Alternatives considered

Independent dumps help diagnose one store but cannot establish a common cut. Replaying arbitrary dump SQL simplifies migration at the cost of executing input as code. An online change log could shorten downtime but would require protocols for every writer and service. Overwriting the original destroys the fallback.

## Verification scope

Exercise A03, A07–A12 on real SQLite with WAL, PostgreSQL primary and business databases, separate Redis cache and facts, and independent Web releases. Check tampering, missing keys, occupied targets, writer races, interrupted publication, stale owners and commands, old receipt lookup across rebinding, task and event totals, grant withdrawal and a previous executable. Keep the default dependency and binary baselines.

## Consequences

Locks cannot attest to an unmanaged external system. Operators must isolate every writer and review external work. Independent service commits cannot roll back together. Only isolated staging and an explicit cutover can contain partial publication. Verify native targets and endurance separately.

## Adjustment for interrupted external effects

A task step stores its sending lineage in its idempotency key. A new owner must never recalculate that key or infer success from the SQL copy. Validate retained task digests, attempts and the original external step. Accept only already sent or positively settled external work. List outstanding sends in the public manifest by opaque task ID. Keep the original key, request digest and target reference inside the encrypted inventory. Continue rejecting unsent work outside the supported counter profile.

After the write barrier, an operator checks the real target independently. Before staging, require a separately pinned, complete set of positive receipts bound to this backup, target, original request key, digest and attempt. Record the evidence and settle exactly once in the isolated primary transaction. Keep an interrupted attempt as unknown in the audit trail. No evidence, an ambiguous denial or a mismatch leaves the task unknown and blocks the new deployment. No external endpoint, credentials or replay path is added to the Host. The evidence exporter and operator are trusted. Test with actual durable target data after a lost reply and abrupt termination, and reject evidence for a different cut.

The local counter operator has no right to inspect a foreign task body. Filter its task list in SQL before pagination. Keep the general task queue API unchanged and test that archived external rows neither leak nor hide local tasks.

## Branch and initialization checks

The first race run exposed that the generic PostgreSQL initializer supports opening a previously created test or module store. Making it globally create-only broke event and task crash recovery. Keep that existing behavior and enforce create-only initialization on the bound workspace entry point. For both primary engines, check for the presence or absence of the workspace recovery migration and the matching lineage before rotating the epoch. Test accidental service swaps in both directions.

## Retention after a branch change

Without an explicit historical selection, each recovery strands acknowledged deliveries in the source capacity counter. Allow local status and prefix retirement to select a previous namespace on the same physical storage in a recovered workspace. Bind locking, confirmations and operation replay to that exact stream. Preserve the last sequence, effect totals and floors. Keep writes and redelivery on the current namespace only. Allow the local operator to advance receipt cleanup on one named storage identity. Use only the Host clock, the existing retry window and retain-until checks. The backup keeps history routes only while receipts survive. Test early cleanup, wrong source, old operation replay and a new backup after retirement.

## Verification

Linux amd64 with Go 1.26.0, PostgreSQL 17.12 and Redis 8.0.2 passed `go vet` and `go test -race -count=1 -tags fons_data,fons_web,fons_recovery ./...` with the actual builds and disposable services. The workspace tests covered committed WAL, blocked sessions, two independent restores for each combination, 3 interrupted backup points, 6 interrupted SQL restore points, changed Redis writers and restarts, historical retirement, disabled releases, P9 and invalid external evidence. The first run caught the initializer regression described above. The full repeat passed.

The separate [CLI drill](../../../../tests/f3/upgrade_test.go) rebuilt the exact F2 Linux full binary with SHA-256 `5d9a9fcafd345e37b473dfed475bb23b4ec8cb28dd836185a695923c807af354`. Both primary variants restored two plugins and a shell, blocked stale commands, and rolled back from isolated revision 2 to original revision 1. Four exported manifests passed the schema. The default build retained its 151 dependencies, 8,122,633 bytes and prior SHA-256. Native Windows and endurance evidence are tracked separately. See the [operator guide](../../../f3-recovery.md).
