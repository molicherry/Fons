# Fons Implementation Plan

English | [简体中文](implementation-plan.zh-CN.md)

Updated 2026-12-29. Based on the [project design v0.6](design.md), [architecture constraints](architecture-constraints.md) and [detailed design](detailed-design/README.md).

The default [F1 SQLite flow](f1-acceptance.md) stays headless. [F2a](f2a-processors.md) provides scoped [processor/v1](processor-v1.md) execution and [coordinated local recovery](f2a-recovery.md). The separate [F2 workspace](f2-workspace.md) provides F2b [Web SDK v1](web-v1.md) and F2c named sources and durable execution. See [native F2 acceptance](f2-acceptance.md) for exact combinations, failed trials and tested limits.

Every batch follows the [engineering and decision-recording rules](development.md): search for and maintain relevant notes before nontrivial decisions, and change status only after actual completion and verification. The shared rules and development checks already in the repository do not mean F0 risk prototypes or framework features are complete.

## 1. Implementation Order

First use the detailed design index to confirm handoff readiness of the public contracts and current batch scope. The implementation team verifies high-risk assumptions; the design owner revises the affected contracts from those results. One business flow then drives the minimal framework, followed by more plugin forms and data sources. The main sequence is:

```text
F0 risk prototypes
 → F1 SQLite + headless business flow
 → F2a independent Wasm processors
 → F2b independent React UI plugins
 → F2c multiple data sources and persistent execution
 → F3 combinations, faults, and four-platform acceptance
 → F4 release
```

F0 prototypes may proceed in parallel, and independent F2b/F2c work may start early. Shared contracts and acceptance results connect stages; all development need not be strictly serial. When platform hardware or dependencies block work, record the unpassed items and continue unrelated work without marking the blocked stage complete.

Current product execution scope (maintainer direction, 2026-11-06): defer both ARM64 targets and proceed with independent F1 work. Native Linux amd64 and Windows Server 2022 amd64 minimum regression now pass; their original CI reports and source commit are retained in the [F1 evidence index](evidence/f1/index.json). F0-E04 retains its original blocked verdict. The four-platform requirements below remain the broader design/release target; this exception defers ARM64 only and does not waive minimum native Windows amd64 verification. See the [decision record](notes/implemented/architecture/2026-11-06-f1-headless.md).

## 2. F0: Prove the Critical Assumptions First

Select candidate Go, SQLite, wazero, React, and other versions, minimum OS versions, and licensing requirements; obtain native devices or trusted runners for all four targets. Use isolated, disposable prototypes to verify four risks before designing a complete SDK:

| Prototype | Question to answer | Completion evidence |
| --- | --- | --- |
| PG ownership | If the instance-lock connection is lost, can old transactions on other connections serialize correctly with epoch replacement? | Real PG multi-connection tests: takeover waits while the old transaction holds its lock; old-epoch writes are rejected after replacement |
| Go/WASI | Do `_start`, stdin/stdout, read-only imports, and cancellation work? Is a new instance per call affordable? | An actual Go guest round trip; reclamation after timeout and excess resource use; latency, throughput, and memory comparisons with an equivalent Go function |
| Shared React runtime | Can independently built plugins share hooks/context and SDK? | An integration example with the Host and two independent plugins, covering shared-dependency subpaths and incompatible versions |
| Windows arm64 | Can the candidate SQLite/Wasm combination run on the real target? | Native initialization, reads/writes, Wasm calls, and cancellation records; cross-compilation is not substitute evidence |

Experiment inputs, fault stop points, and decision rules are in the [acceptance specification](acceptance-spec.md). The implementation team records dependency versions, devices, steps, metrics, and failure reasons. The design owner defines experiment questions, criteria, and contract revisions after failure. Prototypes are not full F3 platform certification and must not replace field, state, and error semantics that design authors can specify beforehand.

## 3. F1: Complete the First Running Application

The first business flow is a headless data-processing service without users: submit an input, transform it with a built-in Go processor, save the result, and query it by operation_id. The application explicitly declares access mode without generating a user table. This stage does not require Web, Redis, task scheduling, or reliable messaging subsystems.

Use four independently reviewable batches:

1. **Startup and control storage**: establish the Go module, CLI, SQLite migration ledger, minimum control records, and local instance lock; provide initialization, startup, shutdown, and diagnostics entry points.
2. **Modules and recovery**: implement explicit registration, dependency ordering, Start/Stop, resource scopes, desired/observed, and recovery startup, covering partial startup failure and stop timeout.
3. **Invocation and commit**: implement InvocationContext, domain Repositories, same-source transactions, epoch checks, commit gate, revision/CAS, and atomic command receipts. Fix one processing extension point first instead of prematurely generalizing every composition mode.
4. **End-to-end example**: complete the input-to-query-result flow; verify restart, duplicate commands, concurrent conflicts, revocation, unknown commits, and recovery; establish resource and latency budgets.

F1 minimally verifies local management channels, durable file publication, and shutdown on all four targets. Interface validation may add one representative Talus authorization command or cancellable operation, using independent test data without production connections or Talus private packages.

F1 exits when a real business flow runs and recovers after failure, with actual SQLite evidence for relevant A01–A05 behavior and single-database A11 from the main design. Unavailable plugin or multi-source capabilities must not be reported as enabled.

## 4. F2: Add Extension Capabilities Individually

| Batch | Implementation scope | Exit condition |
| --- | --- | --- |
| F2a processing extensions | Exact processor/v1 Schema/imports, a real Go plugin project, restricted host imports, artifact validation/installation, grant/binding, snapshots, and change plans | Replace a processor through an independent artifact without changing the Host; pass authorization-intersection, stale-plan rejection, resource-limit, and installation-crash recovery checks; freeze ABI after meeting F1 budgets |
| F2b Web extensions | React template, versioned API/contribution manifest, shared import map, independent UI artifacts, change notifications, and requery | Independently install plugins; correct hooks/context, old-page refresh, cache/subscription recovery, and version rejection; freeze Web SDK after compatibility examples |
| F2c multiple sources and execution | PG primary/business stores, named sources, shared pools and rebinding, optional Redis, outbox/inbox, and persistent tasks | Pass both primary-store combinations; specify target fencing, connection switching, and cross-source boundaries; separately accept caches and business facts; consumer effects and inbox share a transaction; task retries and unknown outcomes can be reconciled |

F2c delivers PostgreSQL adaptation and fencing, named source switching, disposable Redis cache, reliable events, durable tasks and maintenance-only Redis facts. The cache and fact tests use separate Redis 8.0.2 instances on Linux. Windows Server 2022 runs the Web, SQLite and PostgreSQL cases. The previous [F2a native record](f2a-acceptance.md) covers its own application and database. No F2 command restores an arbitrary combination of independent stores.

## 5. F3/F4: Produce a Maintainable Release

F3 runs independent headless/Web examples and the SQLite+PG+Redis and PG+Redis combinations. Inject faults from A01–A12, covering lock loss, process interruption, unknown commits, old-instance writes, missing artifacts, failed migrations, and coordinated recovery. Run one dependency lock in native environments on all four platforms and verify growth during stable operation, cleanup, and backpressure.

For the current amd64 scope, run the [F3 suites](f3-acceptance.md) after the corresponding F1 and F2 checks. Verify the [offline tool](f3-recovery.md) with actual prior and current releases, interrupted migrations, isolated owner removal and external reconciliation. Run native Linux SIGTERM and Windows SCM cases. Measure headless, Wasm and Web loads separately. Preserve the original budgets and failed runs. Linux also runs extended workload and idle phases.

Keep [the latency and recovery comparisons](f3-stability.md) separate from the native gates. Include failure before and after the offline publication markers, interrupted SQL sessions, full guest filesystems and refused device writes. Check a lost restore reply before activating a copy. Retain failed observations, the previous release and an independent backup pin.

[The `fea5bee` amd64 results](f3-preview.md) cover E01–E08 through notebook revision 4, Host worker failures, mixed reads and writes, recovery and two native Windows jobs. They compare against [`68dabfc`](f3-attached.md). [Windows processor measurements](f3-preview.md#systems) use a separate fixed NTFS volume. Earlier [application and index comparisons](f3-application.md), [`6d5ddb2`](f3-stability.md#integrated), [sustained Web writes](f3-web-writes.md) and [`86c8014`](f3-stability.md#results) retain their original scope. ARM64 stays deferred. Physical power interruption and device behavior remain outside the virtual disk evidence.

The [E01–E08 checks](acceptance-spec.md#external) extend A01–A12 with evidence from a separate application. Use the [Go assembly preview](go-preview.md) and [the independent consumer](../examples/notebook/go.mod). Reuse native A reports for matching cases and keep the [earlier import findings](f3-stability.md#external-evidence) tied to their original revisions.

F4 verified [private Linux and Windows amd64 packages](f4-preview.md), the [Go SDK preview matrix](f4-compatibility.md) and [offline release staging](f4-release.md) for `fea5bee`. The complete release calls for SDKs, templates, binaries, optional images, upgrade tools, dependency locks, license information and support matrices. Completion of first-release support may be claimed only after every gate for all four targets passes. Capabilities without evidence remain unverified. Formal Talus migration follows F4 and separately completes data, authorization, key, Agent/terminal-protocol, and cutover drills.

The [Go source decision](f4-freeze.md) covers `9b3845b` with unchanged runtime sources. The [minimum systems](f4-support.md) and [production requirements](f4-production.md) distinguish exact private profiles from outstanding public qualification. Use the old caches only for the original preview and retained copies.

[F4.1 and F4.2](f4-apps.md) deliver standalone [developer tools and four templates](f4-tools.md), [installation and maintenance](f4-install.md) and a private `0.1.0-rc.1` on amd64. The independent [Releasebook pilot](releasebook.md) recorded real workflow evidence through the public SDK. It has no publishing authority. Both ARM64 targets stay deferred.

[F4.3](f4-3.md) measures PostgreSQL commit contention and per-volume sync latency, rechecks current Go clients and rehearses the seven production conditions against separately identified private artifacts. Keep owner decisions, physical recovery and both deferred targets open.

## 6. Code Boundaries and Verification Methods

Build code incrementally along the main design's `cmd/fons`, `core`, `control`, `storage`, `plugin`, `sdk`, and `examples` boundaries. F1 creates packages only for existing callers. SQL dialects stay in adapters; business tables stay in example applications; Wasm and Web do not become dependencies of the core. Keep implementation details in internal packages first; move interfaces into the public SDK after independent application verification.

Use unit tests for pure logic, real databases for locks/transactions/migrations/receipts/recovery, subprocess tests for Host exit/two-process lock contention/crash windows, actual built artifacts for Wasm, and real-browser integration for UI. Run checks relevant to each batch; run complete combinations at stage acceptance.

Remaining release work includes native ARM64 after the current deferral, physical power and media fault drills, deployment-specific compatibility and sizing, and the maintainer's distribution license decision. The [dependency inventory](third-party.md) covers locked components. Keep the original four-target release gate and the historical [F2 results](f2-acceptance.md).
