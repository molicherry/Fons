# Agent Note: Identify large pauses in local Windows writes

Status: proposed

English | [简体中文](2026-12-26-windows-writes.zh-CN.md)

## Problem

After the GitHub Actions account restriction cleared, the Windows Server 2022 [processor job](../../../../.github/workflows/f2a-processors.yml) on `6d00409` reached A12. [Attempt 2](https://github.com/molicherry/Fons/actions/runs/51950540626/attempts/2) and [attempt 3](https://github.com/molicherry/Fons/actions/runs/51950540626/attempts/3) passed F1 and F2a. In the F3 default program both failed at `c8-r3-warm` with p95 values of 420.26 and 294.98 ms. The limit is 250 ms. All 32 commands succeeded each time. Program and package hashes matched `1478e69`. The two machines had different CPUs. CPU samples alone do not explain the long waits.

## Proposal

On the same runner, after the standard test, compare two local fixed NTFS volumes with the pinned default program. Reuse the [A12 client](../../../../tests/f3/processors.py), seed, oversized input checks and receipt join. Keep FULL and the original budgets. Use eight independent stores in ABBA and BAAB order. Run all three groups at 1, 8 and 32 clients. Keep late groups as failures in the diagnostic and continue collecting when their effects are known. Run separate short sequential write and sync probes outside the Host. Observe connection, write and response intervals through the existing named pipe client. Record counts, sanitized timing and volume roles only. No service credentials, paths, account names, machine identifiers or deployment state.

## Alternatives considered

Another blind retry cannot identify the failure mode. Excluding warmups, pacing requests, loosening thresholds or reducing sync would change the test. Broad changes to the [default Host](../../../f1-headless.md) need evidence of a bottleneck there. Test both volumes first and keep conclusions local to measured storage.

## Acceptance criteria

Require the same executable, different local volumes, prompt transport errors, exactly 2,017 effects per process on live and reopened stores and independent sync measurements. Keep diagnostics separate from native acceptance. Never treat a diagnostic run as a native pass. A selected storage profile needs its own fresh full run including replay, reactivation, idle and workspace checks. Preserve every failure and current platform limitations. No extra default runtime or ARM64 work.

## Risks

A hosted runner can vary over time and opaque storage caching can dominate latency. Independent sync samples show association only. A runner's scratch volume is not persistent deployment storage. Keep both NTFS volumes in ACL and cross-volume checks. Do not modify the machine, disable services, alter database settings or publish sensitive data.
