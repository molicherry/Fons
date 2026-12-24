# F2a native acceptance on amd64

English | [简体中文](f2a-acceptance.zh-CN.md)

The [evidence index](evidence/f2a/amd64-20261223/index.json) identifies the tested revision `71cac1e`, [source hashes](evidence/f2a/amd64-20261223/sources.json) and reports. For the two historical reports with normalized line endings, the index also records the original SHA-256 digests. Linux amd64 and Windows Server 2022 amd64 passed the [local processor profile](f2a-processors.md) with Go 1.26.0 and wazero v1.12.0. The [processor/v1 wire profile](processor-v1.md) is frozen for these two targets.

See [the later F3 measurements](f3-acceptance.md#results) for the same ABI under load with 10,000 existing records, repeated activation and explicit limits at 32 clients. This page retains the original compatibility baseline.

## Native checks

| Target | Default F1 | Optional F2a | Execution |
| --- | ---: | ---: | --- |
| Linux amd64 | [306](evidence/f2a/amd64-20261223/default-linux.json) | [439](evidence/f2a/amd64-20261223/linux.json) | Race detector and Unix socket |
| Windows Server 2022 amd64 | [289](evidence/f2a/amd64-20261223/default-windows.json) | [426](evidence/f2a/amd64-20261223/windows.json) | [Native CI](https://github.com/molicherry/Fons/actions/runs/51373045734), named pipe and local NTFS |

Counts include subtests. No test was skipped. Both verifiers also ran 19 CLI and Host scenarios and 14 recovery cases. The [Windows workflow](../.github/workflows/f2a-processors.yml) uses a second volume and an ordinary local account to check denial, occupied handles, alternate streams, reparse points, case, long paths, interruption and publication. Windows tests ran without the race detector. The ZIP checksum and log digests remain in the evidence after the seven-day CI artifact expires.

| Acceptance area | Verified boundary |
| --- | --- |
| A03–A05 | The Host intersects owner policy, caller identity, binding and current grants. Stale plans, revoked grants, lost control acknowledgements and repeated operation IDs are checked against SQLite effects. |
| A06 | The independent WASI command exercises the four query imports. The checker accepts 18 documents and rejects 15 by direction. The compiled guest, ABI profile and initial memory hashes agree on both systems. Tests cover cancellation, quotas, bad envelopes and isolation. |
| A07 | Process exits after staging, durable publication or registration leave no unverified executable selection. No automatic fallback or grant expansion occurs. |
| A11 | A single WAL-aware recovery point contains all three registered artifacts, including a disabled and a retained release, three records and three receipts. The orphan is excluded. Missing or altered artifacts block publication. |
| A12 subset | Native processes record latency, throughput and peak memory on the original F1 workload. No default build links wazero or the processor packages. |

[Recovery instructions](f2a-recovery.md) distinguish a live plugin rollback under current grants from a point-in-time database rollback. A database rollback excludes later writes and revocations. Verify current authority before reopening traffic. [Linux cross-version checks](evidence/f2a/amd64-20261223/legacy-linux.json) used `9b95525`. The Windows run rebuilt and checked the [first qualified Windows Host](evidence/f2a/amd64-20261223/windows-previous.json) at `f6bcafa`. Both tests started the old program and replayed an actual earlier F2a receipt on the upgraded and rolled-back copies.

An additional [Linux publication drill](evidence/f2a/amd64-20261223/publication-linux.json) used 386 records, 386 receipts and three releases. The test withheld the CLI acknowledgement and sent SIGKILL after each of five file or directory publications, one run per point. Neither interrupted backup had a manifest. Restore left only the release tree, the tree and database, or all three components in publication order. The tool rejected reuse of each destination. Source files and the recovery point retained their hashes. A fresh restore allowed receipt replay and a live plugin rollback.

## Direct invocation costs

For [design section 10.2](design.md#102-wasm-invocation-cost), the [same Go rules](../internal/plugin/wasm/testdata/cost/work.go) run in native code and inside a WASI command. A row below spans 64 and 4,096 bytes of text at 1, 4 and 8 workers. Each combination has 10 warmups and 100 timed calls. All 72 combinations per system passed the F1 numeric thresholds separately, with 7,200 timed calls and no wrong outputs per system. Values show the highest p95 in each group, in milliseconds. The maxima can come from different inputs and concurrency levels. Use the individual rows in the reports to compare the same workload.

| Platform | Task | Go ×1 | Wasm ×1 | Go ×3 | Wasm ×3 |
| --- | --- | ---: | ---: | ---: | ---: |
| Linux | Validation | 0.0233 | 32.46 | 0.1097 | 51.84 |
| Linux | Transformation | 0.0383 | 25.91 | 0.3258 | 55.68 |
| Linux | Computation | 0.3231 | 108.25 | 2.65 | 73.44 |
| Windows | Validation | 0.0140 | 21.12 | 0.0390 | 94.49 |
| Windows | Transformation | 0.0603 | 29.46 | 0.0438 | 81.84 |
| Windows | Computation | 0.2100 | 52.69 | 0.6198 | 220.20 |

The [test](../internal/plugin/wasm/cost_test.go) validates alphanumeric input, converts text to uppercase or sums absolute changes at 32 sample lags. For three stages, each stage receives the preceding result. Native Go passes typed values directly. Wasm includes serialization, admission, fresh instantiation, guest execution, decoding and reclamation. Both check the final output. Each runtime and depth uses a fresh process without race instrumentation. These timings exclude RPC and storage. The raw `invocation_costs` entries include cold compile and instantiation per Wasm stage, p50/p95/p99 in nanoseconds, throughput, error counts and peak memory per process.

## End-to-end latency and footprint

The [unchanged F1 budget](../tests/f1/budgets.json) requires p95 ≤ 250 ms, p99 ≤ 1,000 ms, ≥ 20 commands/s, peak ≤ 262,144 KiB and zero errors. For each row, the independent Python client ran three fresh Hosts. Each received 10 warmups and 200 timed commands with 1 KiB text and eight concurrent workers. All 18 Hosts passed individually with 210 rows, 210 receipts and zero errors each. The table gives the median p95 and the least favorable value for each gate across the three runs. The reports include cold activation separately. Linux reports peak RSS and Windows peak working set.

| Platform | Processing | Median p95 | Highest p95 | Highest p99 | Min commands/s | Peak KiB |
| --- | --- | ---: | ---: | ---: | ---: | ---: |
| Linux | Built-in | 25.02 ms | 29.93 ms | 73.58 ms | 519.55 | 18,680 |
| Linux | One guest | 30.83 ms | 37.24 ms | 58.19 ms | 359.60 | 96,092 |
| Linux | Three guests | 66.40 ms | 108.57 ms | 123.37 ms | 152.36 | 130,660 |
| Windows | Built-in | 74.41 ms | 83.66 ms | 95.58 ms | 148.07 | 20,132 |
| Windows | One guest | 85.38 ms | 86.69 ms | 130.08 ms | 124.60 | 107,564 |
| Windows | Three guests | 153.70 ms | 163.43 ms | 203.21 ms | 67.23 | 143,464 |

The original Linux Go client made seven separate default runs. Its medians were 14.11 ms p95, 18.15 ms p99 and 941 commands/s. The [F1 verifier](evidence/f2a/amd64-20261223/default-linux-metrics.json) records an additional independent run. The [default build comparison](evidence/f2a/amd64-20261223/default-build-comparison.json) independently rebuilt `9b95525` and the measured revision. The stripped Linux executable grew by 8 KiB to 8,122,633 bytes. The stripped Windows executable grew by 15 KiB to 7,785,472 bytes. Both dependency digests stayed the same with 151 and 168 packages respectively. The cross-built Windows executable matched the digest from native acceptance.

In a same-runner comparison, the previous tagged Host measured 163.98 ms on Linux and 235.67 ms on Windows for three-stage p95. Current medians were 66.40 ms and 153.70 ms respectively. The earlier Host ran once after all three new sets. These results include every change since the older executable.

The [reserve-only Windows run](evidence/f2a/amd64-20261223/windows-reserve-failed.json) failed with 262.64 ms three-stage p95. The [two-CPU Linux comparison](evidence/f2a/processor-initialization-20261223.json) at `158ee26` measured six fresh Hosts per build. Combining static initializers reduced the median p95 from 228.73 to 169.81 ms. A new guest still owns all its memory. Performance varies with machine load. These are scoped regression results.

## Windows diagnostics

The [first Windows run at 158ee26](evidence/f2a/amd64-20261223/windows-pipe-timeout.json) timed out on a three-stage pipe response. The [same-build repeat](evidence/f2a/amd64-20261223/windows-pipe-repeat.json) passed. The initial report does not isolate a cause. The verifier now retains partial measurements on errors and records the pipe phases under the same three-second deadline. In the three final pipeline runs, the longest connection, write and response phases took 79.30, 0.32 and 203.69 ms respectively. These maxima can belong to different commands. No submitted command was retried.

In [the first instrumented run](evidence/f2a/amd64-20261223/windows-default-tail.json), the default Host exceeded the latency budget. Its p95 was 892.42 ms, including a response-phase p95 of 892.32 ms. The three-guest chain had p95 of 98.24 ms in that same set. [Three complete sets](evidence/f2a/amd64-20261223/windows-three-runs.json) then passed on the same revision. A [later attempt](evidence/f2a/amd64-20261223/windows-response-spike.json) passed all direct workloads, then recorded 398.43 ms single-guest and 1,080.81 ms three-guest p95 on the second set of end-to-end calls. Each Host still produced 210 records and receipts. The evidence locates the delay after the pipe write and leaves the underlying cause open. The passing repeat demonstrates this workload on the recorded runner. Latency spikes on shared Windows machines remain a release risk.

A [repeat of the direct comparison](evidence/f2a/amd64-20261223/windows-peak-failed.json) reached 328,752 KiB on the three-stage Wasm workload, above the 262,144 KiB limit. [Twelve two-CPU trials](evidence/f2a/processor-storage-20261223.json) compared fresh allocations, strong and weak references and early garbage collection. For releases of at least 1 MiB that need the interpreter check, the tagged Host reclaims temporary interpreter memory before compiling the executable module. It reuses up to four fully cleared 4 MiB blocks only after the corresponding calls finish. The process-wide GC settings are unchanged. The extra collection during preparation can affect concurrent work.

In the final three-stage direct comparison, process peaks through cold setup were 124,656 KiB on Linux and 133,228 KiB on Windows. Peaks through all warmups and measurements were 124,756 KiB and 133,528 KiB respectively. Each report includes the cumulative `peak_so_far_kib` after each stage and workload. The same limit applies to the full process.

The earlier Windows timer reported zero microseconds for fresh instantiation. The test now uses the Windows performance counter and requires a positive sample. For the independent guest, compile and fresh instantiation took 1,308,723 and 707 µs on Windows. The corresponding Linux race-instrumented samples were 16,939,671 and 10,330 µs. These timings exclude guest execution and differ in instrumentation.

## Reproduce

Use the [native verification commands](f2a-processors.md#wire-compatibility) on the recorded source revision with `--budget-runs 3`. Pass the [trusted previous binary and digest](f2a-recovery.md) for the cross-version cases. Compare `sources_sha256`, `abi` and release pins before comparing timing. The Linux race detector affects the isolated compilation and instantiation timings. The end-to-end comparison uses stripped binaries on both systems.

ARM64, full O01/O04/O09 qualification, a public guest SDK, external distribution, multi-source recovery and physical power-loss behavior remain open. The default Host keeps schema 1. Opting in requires the build tag and the runtime switch.
