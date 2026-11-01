# Agent Note: F0 risk prototypes in a disposable prototype tree

Status: implemented

English | [简体中文](2026-10-31-f0-risk-prototypes.zh-CN.md)

## Problem

The repository started as design documentation only. The implementation plan requires four F0 experiments before F1: PostgreSQL ownership/epoch ordering, Go-to-WASI processor round trips, a React shared runtime for independently built plugins, and Windows arm64 native execution. The design forbids reporting any of these as supported without native evidence, and section 12 treats the target source tree as an intent rather than a directory skeleton to pre-create.

The work needed an agreed location, a locked toolchain, an evidence format, and an explicit record of environment deviations, so later readers can tell a real measurement from a claim inferred from compilation.

## Decision

All F0 artifacts live under `prototypes/f0/`, outside the target directories named in design section 12. The Go experiments share one module (`fons.dev/f0proto`) with pinned dependencies; the React experiment uses its own isolated pnpm workspace. Prototypes are disposable and are not an SDK.

Each experiment writes machine-readable evidence to `prototypes/f0/evidence/` with the runtime versions, commands, observed results, and an explicit verdict of `passed`, `failed`, or `blocked`. A blocked entry states the missing environment and is never counted as a pass.

Delivered results:

| Experiment | Verdict | Evidence |
| --- | --- | --- |
| P1 PostgreSQL ownership, instance lock, epoch ordering | passed with listed gaps | `evidence/p1-ownership.json` |
| P2 `processor/v1` envelope and `fons_query_v1` imports | passed with listed gaps | `evidence/p2-processor.json`, `evidence/p2-schema.json` |
| P3 React shared runtime with independently built plugins | passed with listed gaps | `evidence/p3-react.json` |
| P4 Windows arm64 native execution | blocked | `evidence/p4-windows-arm64.json` |

F0 itself is not closed by this note. The three passing experiments cover the scenarios listed under Verification; the gaps listed under Consequences still block an A01/A06/A08 support statement.

A first revision of P2 used a self-invented envelope and a single `count_rows` import. That revision was rejected in review and replaced: P2 now sends the documented nine-field request, accepts only the `ok:true`/`ok:false` response forms, and calls all four `fons_query_v1` imports. Envelopes are validated independently against `docs/contracts/processor-v1.schema.json`.

Toolchain actually observed on the host:

| Item | Observed | Note |
| --- | --- | --- |
| OS / CPU | Debian 12, Linux x86_64, 4 vCPU | No Windows or ARM hardware |
| Go | go1.26.0 linux/amd64 | The module's `go` directive moved the toolchain forward; P1 evidence records go1.25.5, which produced that binary |
| Node | v22.23.4 | Drives Vite and Playwright |
| PostgreSQL | postgres:16.14 | Ephemeral `--rm` container on 127.0.0.1:55432 |
| Chrome for Testing | 151.0.7922.34 | Headless, driven by playwright-core |
| React | 19.3.1 | Served once through the host import map |
| jsonschema | 4.26.0 | Independent envelope validation |

The PostgreSQL instance was created with `docker run --rm` for the experiment. The documented Portainer endpoint (172.18.0.2:9000) returned HTTP 000 and no credential file existed, so the compose lifecycle reserved for Portainer was not used.

## Alternatives considered

Placing prototypes directly in `cmd/fons`, `core`, and `storage/` would make the F1 skeleton appear to exist and would mix throwaway code with contracts that need review; design section 12 does not require pre-created packages, so this was not selected.

Installing `golang-go` from Debian bookworm (1.19) needed no download, but wazero and the current Go module ecosystem assume a modern toolchain, and using 1.19 would validate a toolchain nobody intends to ship.

Deploying PostgreSQL through Portainer was the documented path, but the internal endpoint was unreachable and no credentials were present. Reusing an existing PostgreSQL container on the host was rejected because those instances belong to other services and are outside this task's scope.

Running the Windows arm64 probe through emulation was considered and rejected: the design requires native evidence, and emulated Windows execution would not answer the question the experiment asks.

## Consequences

The F0 questions that needed a real database, a real guest, and a real browser now have measured answers instead of assumptions: takeover ordering after lock loss, serialization conflicts, guest instantiation cost, query-import budgets, and shared-runtime behavior are recorded with numbers.

The prototypes stay outside the product tree, so F1 can start from a clean skeleton. Their maintenance cost is low and they may be deleted once the corresponding design contracts are revised or confirmed.

Limits that remain, and that keep F0 open:

- P1 runs in one container with default settings and does not model two separate Host processes competing after a lock holder dies. Within one process it now covers statement timeout, deadlock, serialization conflict, and simultaneous takeovers.
- P2 covers cross-instance handles, out-of-bounds pointers, dependency registration, a two-stage pipeline, and a pre-registered p95 budget, but not longer chains, sustained growth over long runs, or four platform targets. The four-import signatures are exercised but not frozen.
- P3 covers an explicit older-client refusal, digest-verified assets, and the import graph of each bundle, but not asset-retention windows for cached pages or compatibility samples across real previous releases.
- P4 stays blocked until a native Windows arm64 host exists; SQLite backup, the named-pipe channel, durable artifact publication, and native stop handling are unverified. No platform support statement may cite F0.
- The Go archive was served through a proxy that changed its contents (a request for go1.27.3 returned go1.25.5), so conclusions tied to compiler behavior must be re-checked if the toolchain changes.
- The React and PostgreSQL results come from one host configuration and one browser build.

Revisit this decision when F1 creates real packages, when a Windows arm64 runner becomes available, or when the toolchain is pinned by the release lock.

## Verification

Commands and observed outcomes are stored next to the evidence:

- P1: 9 steps pass. The old transaction took the ownership row before the instance-lock holder disconnected; a second session then acquired the lock, and its takeover still blocked for 202ms behind that in-flight transaction, committing the new epoch 2ms after it. A stale epoch re-check matched 0 rows, a `lock_timeout=300ms` takeover failed with 55P03, a bounded statement failed with 57014 after 200ms, an opposite-order lock pair produced 40P01, and a concurrent SERIALIZABLE writer failed with 40001. Two simultaneous takeovers produced exactly one winner and one refusal (`observed=[epoch-2 epoch-3]`). The fact committed under the old epoch survived.
- P2: 23 steps pass. The documented round trip returns `value_text=42`; 9007199254740993 returns as `18014398509481986`. The host rejects truncated JSON, a second document, a mismatched invocation, a valid write followed by a trap, a 64 KiB+ valid response, an 8 KiB+ stderr flood, and a duplicate request key. Sleeping and blocking-import guests are cancelled at 200ms and 301ms. The imports return -2 for a short buffer, -4 at the budget, -3 after close, -3 for a handle reused in a second instance, and -1 for an out-of-bounds pointer; the budget guest closes each handle so only the per-call query count can stop it. A response that repeats the `ok` key and a failure response carrying a plan are both rejected. The host registers `example.row_count@1.0.0` as a dependency. A two-stage pipeline returns 42 then 84. The measured p95 of 8.12ms stays under the pre-registered 50ms budget. All 40 saved envelopes pass `jsonschema` validation when expected to be valid, and the deliberately malformed ones fail.
- P3: 18 steps pass. Two independently built plugins mount with `reactIsHostReact`, `themeIsHostContext` and `routeIsHostContext` all true; theme and route changes reach both; hook state stays isolated; both range bounds are rejected (`[18.0.0, 19.0.0)` and `[19.99.0, 20.0.0)`); a plugin whose bytes do not match the published digest is rejected with `integrity mismatch`; a missing plugin yields `load failed`; an older client SDK (0.0.9) gets `UNSUPPORTED_VERSION` while 0.1.0 succeeds; each bundle imports only `react`, `react/jsx-runtime` and `@fons/web`; a tampered shared runtime blocks every plugin; no uncaught page errors.
- P4: the probe passes on linux/amd64 (SQLite with a `VACUUM INTO` backup, guest round trip, four imports, 250ms cancellation, atomic staging-to-release publish) and cross-compiles to a 14.4 MB PE32+ AArch64 binary. `verify.ps1` refuses non-Arm64 OS or process architectures, checks `go env GOOS/GOARCH`, and rejects a probe payload that does not report `windows/arm64`. Native execution is not recorded.

Not covered: production load, other browsers, other Go toolchains, native Windows or ARM hardware, and the specific gaps listed under Consequences.
