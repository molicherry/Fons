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

## Fixed acceptance volume

On `587cc96` the standard run failed in pipeline cycle 6 at 266.82 ms p95. The [same runner](https://github.com/molicherry/Fons/actions/runs/51952783514) then completed both diagnostic arms. All 144 groups were within budget. Across 1,024 independent 4 KiB write and sync samples per arm, system and runner volumes had p99 of 26.69 and 0.18 ms. For 12 measured groups of 192 writes at 8 clients per arm, the median rates were 227 and 838 per second and the population coefficients of variation were 12.51% and 3.06%. The worst group p99 including warmups fell from 242.84 to 12.07 ms. Most of the wait was in the response phase. This experiment supports a storage qualification. It cannot attribute every earlier failure to the volume.

Select `RUNNER_TEMP` explicitly before Windows A12 processor measurements. Require an external directory on a fixed NTFS volume distinct from the system drive. Record the role only. No automatic selection, fallback or retry based on timings. Use a fresh directory there for each Host's state. Build the same programs and packages in the original temporary directory. Keep F1, F2a, workspace, ACL and cross-volume testing in place. Continue collecting the two-volume comparison after A12 for the same run. Require the native archive to contain both the declared role and a complete comparison. This qualification applies to that runner data volume only. Local runs retain their existing default unless the option is requested.

## Trace the native submissions

Store both Windows job references with the measured commit, run IDs and the names, sizes and GitHub digests of the three downloaded artifacts. Check each download before extracting the reports. Reconcile the two roles against the index and check the declared pass status on offline review. A run link and a digest are provenance information. They cannot independently authenticate an archive after the upstream artifacts expire.
