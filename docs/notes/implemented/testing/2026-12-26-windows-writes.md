# Agent Note: Identify large pauses in local Windows writes

Status: implemented

English | [简体中文](2026-12-26-windows-writes.zh-CN.md)

## Problem

After the GitHub Actions account restriction cleared, the Windows Server 2022 [processor job](../../../../.github/workflows/f2a-processors.yml) on `6d00409` reached A12. [Attempt 2](https://github.com/molicherry/Fons/actions/runs/51950540626/attempts/2) and [attempt 3](https://github.com/molicherry/Fons/actions/runs/51950540626/attempts/3) passed F1 and F2a. In the F3 default program both failed at `c8-r3-warm` with p95 values of 420.26 and 294.98 ms. The limit is 250 ms. All 32 commands succeeded each time. Program and package hashes matched `1478e69`. The two machines had different CPUs. CPU samples alone do not explain the long waits.

## Decision

On the same runner, after the standard test, compare two local fixed NTFS volumes with the pinned default program. Reuse the [A12 client](../../../../tests/f3/processors.py), seed, oversized input checks and receipt join. Keep FULL and the original budgets. Use eight independent stores in ABBA and BAAB order. Run all three groups at 1, 8 and 32 clients. Keep late groups as failures in the diagnostic and continue collecting when their effects are known. Run separate short sequential write and sync probes outside the Host. Observe connection, write and response intervals through the existing named pipe client. Record counts, sanitized timing and volume roles only. No service credentials, paths, account names, machine identifiers or deployment state.

Require the same executable, different local volumes, prompt transport errors, exactly 2,017 effects per process on live and reopened stores and independent sync measurements. Keep diagnostics separate from native acceptance. Never treat a diagnostic run as a native pass. A selected storage profile needs its own fresh full run including replay, reactivation, idle and workspace checks. Preserve every failure and current platform limitations. No extra default runtime or ARM64 work.

Select `RUNNER_TEMP` explicitly before Windows F2a and A12 processor measurements. Require an external directory on a fixed NTFS volume distinct from the system drive. Record the role only. No automatic selection, fallback or retry based on timings. Use a fresh directory there for each Host's state. Build the same programs and packages in the original temporary directory. Keep the F1, publication, recovery, workspace, ACL and cross-volume checks in place. Continue collecting the two-volume comparison after A12 for the same run. Require the native archive to contain both the declared role and a complete comparison. This qualification applies to that runner data volume only. Local runs retain their existing default unless the option is requested.

## Alternatives considered

Another blind retry cannot identify the failure mode. Excluding warmups, pacing requests, loosening thresholds or reducing sync would change the test. Broad changes to the [default Host](../../../f1-headless.md) need evidence of a bottleneck there. Test both volumes first and keep conclusions local to measured storage.

## Consequences

A hosted runner can vary over time and opaque storage caching can dominate latency. Independent sync samples show association only. A runner's scratch volume is not persistent deployment storage. Keep both NTFS volumes in ACL and cross-volume checks. Do not modify the machine, disable services, alter database settings or publish sensitive data.

## Verification

On `587cc96` the standard run failed in pipeline cycle 6 at 266.82 ms p95. The [same runner](https://github.com/molicherry/Fons/actions/runs/51952783514) then completed both diagnostic arms. All 144 groups were within budget. Across 1,024 independent 4 KiB write and sync samples per arm, system and runner volumes had p99 of 26.69 and 0.18 ms. For 12 measured groups of 192 writes at 8 clients per arm, the median rates were 227 and 838 per second and the population coefficients of variation were 12.51% and 3.06%. The worst group p99 including warmups fell from 242.84 to 12.07 ms. Most of the wait was in the response phase. This experiment supports a storage qualification. It cannot attribute every earlier failure to the volume.

On `63a764f` the Windows Server 2022 [processor job](https://github.com/molicherry/Fons/actions/runs/51954620206) and [workspace job](https://github.com/molicherry/Fons/actions/runs/51954620186) passed. All three processor profiles finished their 18 initial groups. Across 12 additional pipeline cycles the worst successful p95 was 56.52 ms. Each of the 2,785 pipeline intents matched after restart. The [second comparison](../../../f3-application.md#systems) on a different CPU again favored the runner volume. Eight-client median rates were 202 and 598 per second, with CV of 3.48% and 1.42% respectively. The original program, command budget, admission and durability settings remained unchanged. The [reviewer](../../../../scripts/review-f3.py) rejects a different volume role, a missing sync sample, inaccurate effects and a hidden failure.

## Trace the native submissions

Store both Windows job references with the measured commit, run IDs and the names, sizes and GitHub digests of the three downloaded artifacts. Check each download before extracting the reports. Reconcile the two roles against the index and check the declared pass status on offline review. A run link and a digest are provenance information. They cannot independently authenticate an archive after the upstream artifacts expire.

## Align processor budget storage

At `451b109` the [Windows processor job](https://github.com/molicherry/Fons/actions/runs/51960018921) passed F1 and 434 tests with no skipped cases. Before F3, the first F2a set failed the 250 ms p95 budget in the single-provider profile. Its 200 measured calls had zero errors, p95 of 321.08 ms, p99 of 517.47 ms and 83.85 calls/s. The pipe connection, write and response p95 values were 0.162, 0.017 and 320.23 ms. All 210 records and receipts including warmups were present. Earlier runs of the same Host and guests under the original temporary-directory setting had single-provider p95 values of 42.71 to 219.13 ms. This job did not reach the volume probe. It cannot identify which operation stalled or prove the volume role used on that machine.

F2a still placed its measured Host state in the process temporary directory even when the later F3 phase required a separate volume. Use the same explicit `--runner-data` choice for those Windows F2a budgets, including the historical comparison. Decide before running any workload. Verify the role for the parent, each fresh store set and the F3 run. Refuse a mixed or invalid volume. Leave build products, security and recovery fixtures, workspace tests and Linux settings in place. Never change the OS temp setting, machine, release, workload, flush policy or thresholds.

Extend the separate two-volume experiment with the original [F2a budget function](../../../../tests/f2a/native.py) on each of the eight arms. Pin both binaries and all three provider releases. Reconcile timings, limits, effects and failed rows separately. Three independent qualified F2a sets must all pass before the A12 processor test. Keep the failure, disclose both storage profiles, and never substitute diagnostic observations for native passes. The qualification does not generalize to system volumes or production storage.

## Check the budget reader

The independent verifier recomputed the three current sets and historical comparison from `63a764f` and the failed set from `451b109`. It preserved all verdicts and rejected eight in-memory changes of placement, timing, effects or verdict. Both Linux command lines rejected `--runner-data`. These checks validate the reader only. Only a native Windows run can establish actual volume roles and new measurements.

## Matched native runs

All three [F2a budget sets](../../../evidence/f3/amd64-application-20261226/diagnostics/fb0f0cd-windows-f2a.json) on `fb0f0cd` passed. The single-provider worst p95 was 26.81 ms. In the [A12 run](../../../evidence/f3/amd64-application-20261226/diagnostics/fb0f0cd-windows-processors.json) the 350 explicit rejections in the measured 32-client groups all succeeded on one same-ID retry. All 2,785 pipeline intents matched after restart. The [paired data](../../../evidence/f3/amd64-application-20261226/diagnostics/fb0f0cd-windows-volumes.json) covers 144 A12 groups and 24 F2a rows, all within budget on this runner. With eight clients the A12 median measured rate rose from 232/s on the system drive to 668/s on the runner drive. The single-provider F2a worst p99 fell from 70.03 to 27.85 ms. Pipeline worst p99 rose from 92.91 to 106.30 ms. Rate CV declined in all three F2a configurations. The [results and constraints](../../../f3-application.md#systems) distinguish the diagnostic arms and separate native gates. No deployment setting or default dependency changed.

The latest [processor](https://github.com/molicherry/Fons/actions/runs/51977874073) and [workspace](https://github.com/molicherry/Fons/actions/runs/51977874084) jobs on `386a352` succeeded. The [run inventory](../../../evidence/f3/amd64-application-20261226/diagnostics/windows-runs.json) records the three verified archive digests. On the separate data volume the three native F2a sets had worst p95 values of 16.44, 31.14 and 77.67 ms for the default, single and pipeline profiles. In the [A12 load](../../../evidence/f3/amd64-application-20261226/windows/processors.json), all 127 pipeline rejections in the measured 32-client groups succeeded on one same-ID retry. All 2,785 intents matched at restart.

All 144 A12 groups and 24 F2a profiles passed the [two-volume comparison](../../../evidence/f3/amd64-application-20261226/windows/volumes.json). The pipeline's rate CV increased from 0.74% to 1.28% and its worst p99 from 121.03 to 124.79 ms on the runner volume. At eight clients the A12 median rate rose from 174.24 to 539.92 calls/s and worst group p99 fell from 104.47 to 20.11 ms. Keep both observations and the previous failures. A successful runner check does not qualify an arbitrary system or persistent volume.

## Integrated records plan on Windows

The [processor](https://github.com/molicherry/Fons/actions/runs/52019748054) and [workspace](https://github.com/molicherry/Fons/actions/runs/52019748062) jobs for `68dabfc` passed. Both source inventories and the processor pins matched Linux. F2a passed three budget rounds with a worst single-processor p95 of 28.34 ms. All 142 pipeline rejections in the measured 32-client groups succeeded with the same operation ID on retry.

All 144 A12 groups and 24 F2a profiles met the [two-volume diagnostic](../../../f3-attached.md#systems) thresholds. A 4 KiB write and sync took 9.57 ms at p99 on the system volume and 0.50 ms on the runner volume. At 32 clients the worst A12 group p99 including warmups was 304.80 ms and 69.27 ms respectively. Keep the separate fixed NTFS volume in the qualification and retain previous failures.
