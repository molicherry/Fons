# Agent Note: Make F0 experiments match their acceptance cases

Status: implemented

English | [简体中文](2026-11-02-f0-acceptance-repairs.zh-CN.md)

## Problem

Review of `02f6259` found that successful individual prototype steps do not yet establish F0-E01–E04. PostgreSQL error barriers can hang, WASI omits required cancellation and cost variants, browser integrity checks run after shared code executes, and Windows arm64 still lacks native evidence. Earlier evidence must remain distinguishable from a new run.

## Decision

Repair the disposable experiments under `prototypes/f0` against the unchanged acceptance specification: A01-03 for PostgreSQL; A06-01/04 and the selected import contract for WASI; A08-01/02 for Web; and the minimal native checks in F0-E04. Add meaningful failure controls and regression tests. Two small helper processes and a controlled HTTP fixture are sufficient; this does not create a production Host, SDK, or authorization service.

Record each required case and variant independently, with commands, versions, source/lock identities, limits, and results. A whole F0 experiment passes only when its required cases have valid evidence. Missing prerequisites remain blocked, unexecuted cases remain not-run, and historical measurements are not relabeled as current execution. Keep Windows native acceptance blocked until it actually runs on Windows arm64.

The follow-up entry-point correction uses exit 0/1/2 for every selected passed/failed/blocked-or-not-run aggregate. Omitted output allocates a retained fresh temporary run; omitted coverage input follows the confined current-run index rather than historical top-level reports, with no fallback on an invalid index. Explicit output still refuses a nonempty directory. The short README states Go 1.26.0, local-toolchain behaviour and explicit compiler selection.

## Alternatives considered

Keeping the current scripts and narrowing the wording would preserve useful measurements, but would leave known false positives and missing test entry points. Completing the production framework before these experiments would enlarge scope and delay the risk decisions F0 is intended to inform. Use bounded, independently runnable fixtures instead.

## Delivered scope

- PostgreSQL experiments terminate on every worker error, observe actual lock waits and durable facts, and exercise separate helper processes.
- WASI experiments cover real guest data round trips, import budgets/authorization/memory, separate cancellation variants and reclamation, and native/single/three-stage costs against declared budgets.
- Web verifies complete artifact contents before serving bytes and exercises real L1/L2 requests, refresh, stale responses, and browser network/module evidence.
- Platform probes provide minimal local-channel and publication checks without claiming native Windows results from Linux or cross-compilation.
- Run available checks and record environmental blockers honestly. Preserve English/Chinese documentation consistency.

## Consequences

The available Linux combination now has actual execution evidence. Native Windows arm64 is unavailable and remains blocked; Windows API/cross-build checks cannot establish native publication durability. Candidate minimum OS values, other native targets, the distribution license and complete transitive-license inventory remain open. Existing archived records are not changed.

The only new module dependency is Windows-only `github.com/Microsoft/go-winio v0.6.2`; its locked LICENSE was checked as MIT. It avoids inventing overlapped-pipe cancellation and memory ownership. The core/SDK licensing decision is not made by this repair.

## Verification

The follow-up entry-point regressions passed 20 evidence/CLI tests and 4 Schema tests. Bare `npm run verify:f0` completed all 18 command executions in a fresh `/tmp/fons-f0-*` directory, then correctly exited 2 because native Windows acceptance remained blocked. With that run retained through the index, bare coverage, `--require-linux`, and `--require-native` returned 2, 0, and 2 respectively. The earlier retained run remains available at Git `c5a9d43`; no old verdict was relabeled.

- Official Go 1.26.0 linux/amd64 archive size/SHA256 verified against go.dev metadata before extraction; all module sums verified.
- Complete unified Linux execution passed: two-process PostgreSQL 16.14, actual Go/WASI and real PostgreSQL waiting imports, independent Schema checks, Chromium 156.0.8078.4, and Linux SQLite/channel/publication probes.
- Reports include 9 PG cases, 36 Wasm cases, 16 browser cases, and 5 Linux platform cases. The registry declares required acceptance coverage separately from extra regression cases.
- Go tests and `go test -race -count=1 ./...` passed, including real PG integration and a guest built by the Go toolchain. Evidence-gate regressions cover missing cases, blockers, source/report changes and false native promotion; Schema regressions reject empty/missing and falsely valid negative fixtures.
- `npm run test:notes` passed 22 tests. `npm run verify-notes -- --base 02f6259e7c710bbb5211d2f3b9e08e292bc25e76` checked notes/archive history. `git diff --check` passed.
- Windows arm64 probe cross-compiles; native execution, named-pipe behaviour and publication durability remain unverified. The native/global aggregate remains blocked.

The retained current run is identified by `prototypes/f0/evidence/index.json`; its full `run.json` records actual commands, source/specification/lock digests, environment, artifacts and exit codes. Old top-level reports remain historical. The new read-only Linux CI workflow retains the same evidence bundle; its remote execution and required-check configuration are not claimed.

See the bilingual [execution guide](../../../f0-prototypes.md). The original prototype-placement decision remains active and is [updated in place](2026-10-31-f0-risk-prototypes.md).
