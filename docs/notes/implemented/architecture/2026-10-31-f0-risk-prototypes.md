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
| P1 PostgreSQL ownership, instance lock, epoch ordering | passed | `evidence/p1-ownership.json` |
| P2 `processor/v1` over wazero with a real Go wasip1 guest | passed | `evidence/p2-processor.json` |
| P3 React shared runtime with two independently built plugins | passed | `evidence/p3-react.json` |
| P4 Windows arm64 native execution | blocked | `evidence/p4-windows-arm64.json` |

Toolchain actually observed on the host:

| Item | Observed | Note |
| --- | --- | --- |
| OS / CPU | Debian 12, Linux x86_64, 4 vCPU | No Windows or ARM hardware |
| Go | go1.26.0 linux/amd64 | The module's `go` directive moved the toolchain forward; P1/P2 binaries were produced by go1.25.5 and record that version |
| Node | v22.23.4 | Drives Vite and Playwright |
| PostgreSQL | postgres:16.14 | Ephemeral `--rm` container on 127.0.0.1:55432 |
| Chrome for Testing | 151.0.7922.34 | Headless, driven by playwright-core |
| React | 19.3.1 | Served once through the host import map |

The PostgreSQL instance was created with `docker run --rm` for the experiment. The documented Portainer endpoint (172.18.0.2:9000) returned HTTP 000 and no credential file existed, so the compose lifecycle reserved for Portainer was not used.

## Alternatives considered

Placing prototypes directly in `cmd/fons`, `core`, and `storage/` would make the F1 skeleton appear to exist and would mix throwaway code with contracts that need review; design section 12 does not require pre-created packages, so this was not selected.

Installing `golang-go` from Debian bookworm (1.19) needed no download, but wazero and the current Go module ecosystem assume a modern toolchain, and using 1.19 would validate a toolchain nobody intends to ship.

Deploying PostgreSQL through Portainer was the documented path, but the internal endpoint was unreachable and no credentials were present. Reusing an existing PostgreSQL container on the host was rejected because those instances belong to other services and are outside this task's scope.

Running the Windows arm64 probe through emulation was considered and rejected: the design requires native evidence, and emulated Windows execution would not answer the question the experiment asks.

## Consequences

The F0 questions that needed a real database, a real guest, and a real browser now have measured answers instead of assumptions: takeover ordering, guest instantiation cost, and shared-runtime behavior are recorded with numbers.

The prototypes stay outside the product tree, so F1 can start from a clean skeleton. Their maintenance cost is low and they may be deleted once the corresponding design contracts are revised or confirmed.

Limits that remain: P4 is blocked until a native Windows arm64 host exists, so no platform support statement may cite F0. The Go archive was served through a proxy that changed its contents (a request for go1.27.3 returned go1.25.5), so any conclusion tied to compiler behavior must be re-checked if the toolchain changes. The PostgreSQL measurements use a single-host container with default settings, which exercises protocol ordering rather than production tuning. The React result comes from one headless Chrome build on Linux and says nothing about other browsers.

Revisit this decision when F1 creates real packages, when a Windows arm64 runner becomes available, or when the toolchain is pinned by the release lock.

## Verification

Commands and observed outcomes are stored next to the evidence:

- P1: takeover blocked 1.202s behind an in-flight old-epoch transaction; stale epoch row lock re-check saw `epoch-2` and its conditional update matched 0 rows; a takeover with `lock_timeout=300ms` failed with SQLSTATE 55P03; the fact committed under the old epoch survived the handover.
- P2: a 3.2 MB Go wasip1 guest compiled in 1.16s; round trip returned 42; the read-only host import returned 42 as a decimal string; truncated JSON, an oversized response, and a 2s guest cancelled at 200ms were all rejected; 200 concurrent calls across 8 workers finished in 562ms with no failures; wasm p50 was 6.08ms against 0.655ns for the equivalent in-process call.
- P3: two independent plugin bundles reported `reactIsHostReact=true` and `themeIsHostContext=true`; a theme change reached both; hook state stayed isolated; a plugin declaring `react ^18` was rejected against the host's 19.3.1; no uncaught page errors.
- P4: the probe passes on linux/amd64 and cross-compiles to a 14.4 MB PE32+ AArch64 binary, but native execution is not recorded.

Not covered: production load, other browsers, other Go toolchains, and native Windows or ARM hardware.
