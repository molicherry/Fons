# Agent Note: Compose trusted modules from an independent Go application

Status: implemented

English | [简体中文](2026-12-26-go-assembly.zh-CN.md)

## Problem

The [E01 probe](../../proposed/testing/2026-12-26-external-application.md) can read metadata but cannot define a module and open a real Host outside this module path. F3 now needs to exercise E01–E08. Existing Host, CLI and plugin tests retain their own scopes.

## Decision

Expose a small preview. `sdk/go` contains contracts using the standard library. The public `sdk/host` composition root selects local SQLite and reuses the existing process lock, fencing, migrations, lifecycle, authorization, command executor and receipts. Trusted Go owners supply validation, projection, planning and a scoped repository implementation. The Host bounds calls, records planning reads and controls commit, result and replay checks. No global registrations, example imports, new kernel dependencies or background listeners. Keep Web presentation in a separate opt-in build. F4 owns distribution and compatibility freeze.

Use an explicit application identity and a fixed storage slot per Host. Declare access at registration. Authenticate via a trusted entry adapter, derive the target from validated input, recheck permission at commit and before returning data. Order access changes with commits. Stop admission before draining resources and release the slot last. Require explicit initialization. Accept compatible append-only owner migrations, refuse wrong identity, contract, release or migration history before admission. Perform version changes offline against copies with a preserved rollback point.

`go/preview.1` pairs each command with a target projection. SQL is local to trusted repository callbacks. Projections get a single-row SELECT capability and mutation callbacks also get affected-row counts. The Host closes each capability at callback exit. Planning reads retain their own evidence for commit-time revalidation. An application must retain its authorization predicates and owner CAS rules. One control permit is independent of the 32 call slots so a full planner set cannot exclude revocation.

Final shutdown also drains providers retained after a dependent reports a cleanup failure. All callbacks finish before the database and process lock close. A timeout can end the wait earlier. An uncertain write blocks further calls, and retry requires reopening the same slot to consult the original receipt. A release change uses the prior binary pin and the next application revision on an offline copy. All schema migrations commit as one batch, followed by a fenced selection transaction. Preserve the original store and release for rollback.

## Alternatives considered

Exporting aliases of private implementations would bind clients to the concrete database and internal control types. Reimplementing atomic execution or allowing applications to submit raw transactions would split the A03/AR03–AR06 invariants. A general service bus, on-demand installers and all database combinations are unnecessary for this independent consumer.

## Verification

Four Linux amd64 race passes of [the Host tests](../../../../sdk/host/host_test.go) covered invalid registration before touching storage, partial startup, timed-out drain, retained dependencies and an injected uncertain outcome. The [consumer](../../../../examples/notebook/go.mod) and its [tests](../../../../examples/notebook/notebook_test.go) built in separate directories with the network proxy and workspace off. Three race passes and an uninstrumented [load](../../../../examples/notebook/load_test.go) completed. Read-only inspection found 5,904 journal rows, 1,872 receipts, 33 writes after pressure and only the one authorized effect in the access fixture. The first checks compared JSON member order. Decoding resolved both false failures. These are development checks. The [independent evidence plan](../../proposed/testing/2026-12-26-external-application.md) also requires pinned revisions, an upgrade, resource sampling and client checks.

## Consequences

A scoped SQL adapter for trusted owner code cannot isolate malicious native Go code. Callback lifetimes, ambiguous commits and release transitions need explicit tests. A UI plugin or client alone cannot establish application composition. A finite load or a locally pinned SDK does not establish a general performance guarantee or a published release.

## Second preview and one Web slot

The [assembly layer](../../../../sdk/host/web.go) supplies an optional loopback handler under `fons_web`. It reuses the existing React manager and request server and checks the slot assignment and selection before a replacement. The application owns listener setup, identity and shutdown. It supplies the exact expected revision on every Web startup and keeps the corresponding artifact directory with the slot. `Open` continues accepting `go/preview.1` applications. The [public types](../../../../sdk/go/module.go) depend only on the standard library. No UI or database driver is added to that package.

Linux amd64 development checks ran the assembly and consumer under the race detector, including the Web-tagged consumer. On an offline copy, a forced second-selection failure committed the new schema while preserving both old selections. The same upgrade resumed. A separate copy reopened with the first binary. Two browser releases shared four revisions with the CLI. Cross-process sessions, stale revisions, a damaged slot and an incompatible editor failed closed. The [independent application checks](../../proposed/testing/2026-12-26-external-application.md) pin the actual releases separately.
