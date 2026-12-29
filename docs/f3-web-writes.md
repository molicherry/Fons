# F3 Web-only SQLite writes on Linux amd64

English | [简体中文](f3-web-writes.zh-CN.md)

See [`386a352` against `a828c09`](f3-application.md#writes) for grouped SQLite commits, load, fixed-time windows and the remaining variation.

The [Linux amd64 results](f3-stability.md#integrated) include a Web-only Host that reuses SQLite statements. Use the [evidence index](evidence/f3/amd64-recovery-20261226/index.json) for exact source and program digests. The [standard sustained comparison](f3-acceptance.md#sustained-web) is separate from the exploratory runs. For PostgreSQL profiles, the default application and processor Hosts see [other F3 measurements](f3-latency.md).

The Web Host improved sustained throughput in all 36 pairs per revision at `e40f2b5` and `c75ee01`. See the [separate check with the rebuilt client](#web-client). In the [second series](#web-repeat), pooled p99 fell from 57.31 to 51.43 ms and the fraction of batches below 800 writes per second fell from 5.06% to 1.62%. The coefficient of variation of batch rates rose from 11.29% to 12.42%. The slowest batch and short write bursts still warrant investigation.

- [SQL preparation](#web-writer), [mixed traffic](#web-mix), [short bursts](#web-bursts) and [sustained writes](#web-series)
- [Variance by phase](#web-variance), [storage comparison](#web-storage), [thread states](#web-thread), [reader and writer controls](#web-reader), [Go parallelism](#web-runtime) and [admission limits](#web-admission)

The Web-only program uses one SQLite database. It keeps synchronous FULL, ownership checks, request authorization and a limit of 4 concurrent connections. Since `636c960`, [the writer](notes/implemented/architecture/2026-12-25-web-sqlite-writer.md) can reuse up to 8 parameterized statements for commands on its physical connection. A second pool adds one Go connection opener. Reads prefer the other 3 connections. The initial and integrated Web binaries have [identical digests](evidence/f3/amd64-recovery-20261226/diagnostics/636c960-f2.json), checked against [F2](evidence/f3/amd64-recovery-20261226/linux/f2.json). The default build has no dependency on this connector.

<a id="web-sqlite"></a>

## Where a slow Web-only request spends time

The [`ea8577e` smoke test](evidence/f3/amd64-recovery-20261226/diagnostics/ea8577e-f2.json) used the same byte-for-byte Web-only binary as `86c8014`. The three 32-client batches recorded p99 of 46.91, 229.83 and 49.45 ms. A new [interleaved run](evidence/f3/amd64-recovery-20261226/diagnostics/web-writer-recheck.json) compared the unchanged program with a privately timed build after a separate calibration pair. Each arm ran 12 processes and 36 measured batches per concurrency. All 48,384 writes including warm-ups committed. The arrows go from the unchanged binary to the timed one. Pooled p99 combines 6,912 timed requests per cell. Peak batch p99 selects the highest of 36 separate quantiles.

| Clients | Median writes/s | Rate CV % | Peak batch p99 ms | Pooled p99 ms | Requests ≥100 ms |
| --- | --- | --- | --- | --- | --- |
| 1 | 469.53 → 450.67 | 17.31 → 16.14 | 51.48 → 27.59 | 7.22 → 6.96 | 1 → 2 |
| 8 | 878.00 → 856.54 | 19.67 → 21.65 | 326.68 → 131.53 | 25.08 → 44.50 | 20 → 8 |
| 32 | 853.13 → 853.90 | 16.68 → 18.43 | 117.61 → 258.76 | 89.69 → 127.51 | 15 → 118 |

The timed Host recorded entry into the record command, the writer queue, acquisition and release of the SQLite writer, and transaction stages. A private copy of `modernc.org/sqlite` v1.61.0 timed `_sqlite3OsSync` with nonzero flags and actual automatic checkpoints in `_sqlite3WalDefaultHook`. Both sides used `CLOCK_MONOTONIC`. Clock sample brackets spanned at most 160 ns and the estimated offset changed by at most 10 ns. The report records the driver edits, Go overlays, order and hashes. To repeat, use the same client overlay as in the earlier writer trial and apply the recorded driver edits through a separate Go module file. Only the observation build has the Host probes.

The following four timed batches had p99 of at least 100 ms. The first three intervals after p99 describe that request. The last three measure the intersection of its entire client interval with work on the same writer, including other requests. Syncs can be inside checkpoints. These columns overlap. All times are in milliseconds.

| Run, batch | p99 | Before queue | In queue | Own commit | Writer busy | All syncs | Checkpoint |
| --- | --- | --- | --- | --- | --- | --- | --- |
| 2 `c8-r1` | 131.527 | 3.480 | 125.703 | 0.510 | 127.611 | 13.110 | 0.000 |
| 3 `c32-r1` | 113.144 | 50.923 | 55.058 | 6.274 | 110.547 | 71.937 | 0.000 |
| 3 `c32-r2` | 258.761 | 238.632 | 18.759 | 0.540 | 249.230 | 44.180 | 0.000 |
| 10 `c32-r3` | 168.057 | 126.905 | 39.961 | 0.736 | 165.800 | 111.240 | 11.001 |

Of the 118 slow requests at 32 clients, 58 spent at least half their time before joining the writer queue and 52 spent at least half in it. None held the writer for half the interval. For 84, sync calls by the serialized writers overlapped at least half the time. For 32, that was true of transaction callbacks between the ownership check and commit. The 258.761 ms sample overlapped 34 writes. Their callbacks accounted for 135.062 ms and the longest intersection with a single callback was 73.123 ms. At one client a single sync lasted 244.063 ms, yet that batch’s p99 was below 100 ms.

Each arm had four batches with p99 of at least 100 ms. The timed arm had 128 slow requests against 36 on the unchanged program. This clustering limits comparisons. Across all 20,736 measured requests in the timed arm, no automatic checkpoint covered half of a slow request. These wall times include scheduling. They cannot identify the cause of the original unobserved 229.83 ms sample. Retain FULL synchronization and the current checkpoint policy.

<a id="web-writer"></a>

### SQL preparation in the single writer

In a [four-way experiment](evidence/f3/amd64-recovery-20261226/diagnostics/web-sqlite-trials.json), each build ran once in every block. Order rotated to balance position and immediate predecessor. Each process opened a fresh store and wrote 2,016 records including warm-ups. The table covers 48 processes after calibration. Rates are writes per second. CV divides population standard deviation by mean. Each pair compares the medians of three batches within the same block. CPU is the median user plus system time per process.

| Build | Median at 8 | Median at 32 | CV at 32 % | Higher rate in 12 pairs | Median paired change % | Pooled p99 at 32 ms | Host CPU ms |
| --- | --- | --- | --- | --- | --- | --- | --- |
| Original | 971.2 | 885.5 | 18.83 | — | — | 86.58 | 3833 |
| Reserve connection | 971.1 | 893.3 | 12.38 | 7 | 0.76 | 64.08 | 3924 |
| Prepare 6 statements | 1125.0 | 1081.2 | 11.62 | 12 | 19.84 | 48.08 | 3406 |
| Insert receipt first | 929.2 | 955.6 | 11.57 | 9 | 7.23 | 77.17 | 3717 |

Preparing six statements required a private copy of the example SQL in the storage adapter. The [implementation](../internal/storage/sqlite/prepared_writer.go) uses the actual statements from the command. A [version with a reserved loan](evidence/f3/amd64-recovery-20261226/diagnostics/web-reserved.json) improved paired 32-client throughput by 19.24% in the median but crashed on connection eviction. The [shared pool](evidence/f3/amd64-recovery-20261226/diagnostics/web-shared.json) tied statements to each physical connection. Across [two](evidence/f3/amd64-recovery-20261226/diagnostics/web-shared-2.json) [repetitions](evidence/f3/amd64-recovery-20261226/diagnostics/web-shared-3.json) and the initial run it improved throughput in 28 of 36 pairs. Pooled p99 changed from 66.37 to 66.67 ms.

[SQLite counters](evidence/f3/amd64-recovery-20261226/diagnostics/web-preparation.json) showed 128 automatic recompilations for 128 inserts when an intervening transaction toggled `query_only`. Setting the flag to OFF again without changing its value had the same effect. Interleaving reads without touching the flag produced zero. Keep the read guard. Use three other connections first, then allow a fourth reader through the writer queue. In a separate probe with one initial write and 512 more at 1, 8 and 32 clients, each of the record and receipt inserts went from 512, 346 and 62 recompilations to 0, 1 and 1. Recompilation is still possible when the fourth reader borrows the writer.

With the [first split pool](evidence/f3/amd64-recovery-20261226/diagnostics/web-split.json), a fifth reader could wait until its deadline at shutdown. A [regression test](evidence/f3/amd64-recovery-20261226/diagnostics/web-cut-failures.json) now requires a shutdown signal to release this reader while the four active snapshots continue to work. [Two CLI attempts](evidence/f3/amd64-recovery-20261226/diagnostics/web-startup.json) at the maximum owner term also exposed a panic during cleanup on `ea8577e`. Both attempts on the executable matching `636c960` returned a single redacted error with database ownership and workspace configuration intact.

<a id="web-mix"></a>

### Pure Web reads and writes at `636c960`

[Set 1](evidence/f3/amd64-recovery-20261226/diagnostics/web-mixed.json), [set 2](evidence/f3/amd64-recovery-20261226/diagnostics/web-mixed-2.json) and [set 3](evidence/f3/amd64-recovery-20261226/diagnostics/web-mixed-3.json) each alternated binaries matching `ea8577e` and `636c960` for 12 pairs of fresh stores. In each of the 72 processes, the same client issued three measured batches at each concurrency for each operation. Each batch had 192 writes or 512 calls in the additional read and mixed groups. Every fourth mixed request wrote a new row. Including warm-ups, the 891,648 calls matched 3,312 new records to successful receipts per process. The Host binaries match the two F2 reports. Only the client collected extra timings.

Arrows run from `ea8577e` to `636c960`. Each side has 108 measured batches per row. Each final column counts improvements in 36 pairs of process medians, so a few slow batches can affect pooled p99 and leave the sign of most pairs unchanged.

| Work | Clients | Median/s | CV % | Pooled p99 ms | Requests ≥100 ms | Faster pairs | Lower p99 pairs |
| --- | --- | --- | --- | --- | --- | --- | --- |
| Writes | 1 | 511.4 → 521.8 | 13.44 → 15.22 | 5.90 → 6.05 | 0 → 0 | 19 | 14 |
| Writes | 8 | 895.7 → 1063.9 | 16.78 → 22.20 | 29.80 → 31.76 | 6 → 23 | 29 | 22 |
| Writes | 32 | 919.3 → 1026.8 | 11.09 → 14.10 | 63.93 → 68.48 | 34 → 73 | 30 | 25 |
| Reads | 1 | 2097.4 → 2082.5 | 13.76 → 9.74 | 1.43 → 1.41 | 2 → 0 | 18 | 18 |
| Reads | 8 | 6724.6 → 6630.9 | 12.55 → 14.91 | 4.67 → 4.83 | 0 → 0 | 19 | 18 |
| Reads | 32 | 7248.9 → 7273.0 | 12.01 → 12.65 | 13.72 → 13.33 | 0 → 0 | 21 | 19 |
| Mixed | 1 | 1115.8 → 1132.2 | 10.87 → 10.40 | 4.08 → 4.08 | 3 → 0 | 21 | 18 |
| Mixed | 8 | 2918.7 → 3206.0 | 12.53 → 13.75 | 14.18 → 12.85 | 0 → 8 | 27 | 25 |
| Mixed | 32 | 2762.2 → 3087.9 | 13.99 → 12.56 | 48.27 → 42.57 | 66 → 0 | 28 | 28 |

At 32 clients the write subset of the mixed load improved from 65.45 to 52.67 ms p99. The corresponding reads moved from 11.85 to 11.40 ms. With writes alone, the rate increased in 30 of 36 pairs, yet 73 requests took at least 100 ms against 34 previously. Both sides had three batches at or above 100 ms p99. At eight clients the pooled write p99 and the rate CV also increased. The median total Host CPU time across the whole run fell from 10,659 to 10,324 ms and median peak RSS rose from 36.70 to 38.06 MiB. Use the continuous test below to examine the spread over more batches.

## Recheck the Web writer under load

<a id="web-bursts"></a>

### Does the first burst explain the spikes?

The [F2 result](evidence/f3/amd64-recovery-20261226/diagnostics/e40f2b5-f2.json) at `e40f2b5` had p99 values of 263.79, 29.67 and 36.66 ms at 32 clients. In a [separate repeat](evidence/f3/amd64-recovery-20261226/diagnostics/web-first-batch.json) the client measured all response times again. It used the same HTTP workload, first 1, then 8, then 32 clients, with 32 warm-up calls before each batch of 192. We used 32 fresh stores per program and balanced the run order in pairs. Both used a timed client and an independent observer. Only the timed Host recorded writer and SQLite spans. A calibration pair with 204.13 ms p99 at 32 clients on the original Host and 172.24 ms at 8 clients on the timed one is separate.

| Web program | Position | Median writes/s | Rate CV % | Median p99 ms | Max p99 ms | Batches at ≥100 ms p99 | Calls ≥100 ms |
| --- | --- | --- | --- | --- | --- | --- | --- |
| Unmodified | 1 | 1179.51 | 11.77 | 36.00 | 122.99 | 1 | 32 |
| Unmodified | 2 | 1164.26 | 15.13 | 35.13 | 169.58 | 2 | 63 |
| Unmodified | 3 | 1162.07 | 18.11 | 39.27 | 172.38 | 3 | 94 |
| Timed | 1 | 1115.05 | 13.11 | 37.84 | 88.64 | 0 | 0 |
| Timed | 2 | 1173.47 | 12.06 | 33.65 | 84.88 | 0 | 0 |
| Timed | 3 | 1157.68 | 11.77 | 37.25 | 52.33 | 0 | 0 |

All 3 positions produced a p99 of 100 ms or more on the original executable. Its 189 slow requests at 32 clients occurred in only 6 batches. The two largest p99 values, 172.38 and 169.58 ms, both overlapped at most 5.82 ms of a single observer interval. During their respective sample windows, the guest reported 155 and 154 ms of cumulative device write time. Those counters include overlapping work on the same device. They cannot establish how long the application waited.

The timed Host reproduced a p99 above 100 ms once, at 8 clients. For this 100.18 ms request, waiting for the writer took 91.26 ms, including 36.95 ms of earlier callbacks and 13.95 ms of their file syncs. Holding the writer took 6.98 ms. The observer had a 20.88 ms gap overlapping the request. No measured batch in either program showed CPU quota throttling. These repetitions rule out a problem confined to the first batch. The original 263.79 ms observation has no server trace.

<a id="web-series"></a>

### Sustained Web writes at `e40f2b5`

After a [pilot](evidence/f3/amd64-recovery-20261226/diagnostics/web-steady-pilot.json) and [calibration](evidence/f3/amd64-recovery-20261226/diagnostics/e40f2b5-web-series-calibration.json), we compared the unmodified Web executables in [set 1](evidence/f3/amd64-recovery-20261226/diagnostics/e40f2b5-web-series.json), [set 2](evidence/f3/amd64-recovery-20261226/diagnostics/e40f2b5-web-series-2.json) and [set 3](evidence/f3/amd64-recovery-20261226/diagnostics/e40f2b5-web-series-3.json). Each set used 12 pairs in balanced order. A fresh Host received 32 warm-up requests, then 96 batches of 192 writes at 32 clients with the same session, connection pool and store. Each program contributed 3,456 batches and 663,552 measured requests from 36 processes. Including warm-ups, all 1,329,408 writes matched their receipts in the offline join. The [review](evidence/f3/amd64-recovery-20261226/diagnostics/e40f2b5-web-dispersion.json) keeps the earlier and current measurements separate.

Per-process throughput uses the elapsed time for all 96 measured groups, including transitions. Batch rates use individual group durations. CPU is the median total Host user and system time including setup. Peak memory is the highest observation in each arm.

| Program | Median per process /s | Across processes CV % | 5th percentile batch/s | Median batch/s | Batch CV % | Median within-process CV % | Host CPU ms | Peak MiB |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| `ea8577e` | 1047.97 | 5.02 | 846.79 | 1060.97 | 10.21 | 8.69 | 31547.50 | 25.98 |
| `e40f2b5` | 1231.17 | 5.54 | 985.31 | 1258.93 | 10.87 | 9.19 | 28881.50 | 28.59 |

Request times in milliseconds use the nearest rank over all measured requests in each arm. A group with p99 at or above 100 ms has at least two requests at that threshold. Each group still has its own acceptance limits.

| Program | p50 | p95 | p99 | p99.9 | Max | Requests ≥100 ms | Median batch p99 | Peak batch p99 | Batches ≥100 ms p99 |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| `ea8577e` | 28.64 | 39.46 | 52.91 | 94.76 | 293.77 | 524 | 38.05 | 293.48 | 22 |
| `e40f2b5` | 23.99 | 34.01 | 44.56 | 82.02 | 744.60 | 206 | 33.21 | 744.42 | 13 |

Compare adjacent processes in the balanced order. For each pair take the candidate divided by the previous value, then report the median change. Higher rates and lower times or variation count as improvements.

| Measure per process | Pairs improved out of 36 | Median paired change % |
| --- | --- | --- |
| Throughput | 36 | 18.50 |
| p99 | 30 | -14.58 |
| p99.9 | 24 | -15.60 |
| Median batch p99 | 36 | -12.51 |
| Rate CV | 11 | 2.71 |
| 5th percentile batch rate | 34 | 17.00 |

The [earlier 12 pairs](evidence/f3/amd64-recovery-20261226/diagnostics/636c960-web-series.json) and [their calibration](evidence/f3/amd64-recovery-20261226/diagnostics/636c960-web-series-calibration.json) used the same executable digests. Only the last 3 rows enter the 36-pair aggregate. Arrows go from `ea8577e` to the program named at left. CV here uses all batch rates in that set.

| Set | Process median/s | Rate CV % | Batch rate p05/s | Pooled p99 ms | Pooled p99.9 ms | Calls ≥100 ms | Faster pairs of 12 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `636c960` | 946.12 → 1112.07 | 13.50 → 14.28 | 719.09 → 832.13 | 62.60 → 55.01 | 101.91 → 94.44 | 253 → 176 | 11 |
| `e40f2b5` / 1 | 1031.82 → 1230.92 | 11.10 → 11.86 | 820.49 → 954.62 | 56.09 → 48.05 | 103.12 → 91.58 | 259 → 91 | 12 |
| `e40f2b5` / 2 | 1025.75 → 1224.91 | 9.60 → 9.98 | 854.55 → 1010.33 | 52.21 → 43.80 | 88.59 → 76.27 | 95 → 37 | 12 |
| `e40f2b5` / 3 | 1053.69 → 1242.83 | 9.85 → 10.63 | 854.98 → 1001.61 | 50.79 → 42.21 | 89.24 → 70.71 | 170 → 78 | 12 |

For the same 192 writes, duration measures absolute variability. The population variance equals the variance of the process means plus the mean of the individual process variances. We show the square roots in milliseconds. Adjacent differences stay within each process. The 800/s and 300 ms cutoffs are descriptive.

| Build | Mean ms | Batch SD ms | Within process ms | Between processes ms | Median absolute change ms | Batches below 800/s | Batches ≥300 ms |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `ea8577e` | 186.35 | 22.63 | 20.51 | 9.56 | 10.05 | 109 | 13 |
| `e40f2b5` | 157.22 | 23.74 | 21.92 | 9.13 | 9.88 | 21 | 3 |

To check for order effects, split the 36 pairs by which program ran first. Separately omit each block of 4 adjacent pairs and recompute the paired median using the remaining 32. The ranges describe sensitivity to each block and carry no confidence level.

| Change, % | Previous ran first | Candidate ran first | Omitting a block, min | Omitting a block, max |
| --- | --- | --- | --- | --- |
| Rate | 18.50 | 18.72 | 18.33 | 18.70 |
| Batch rate p05 | 17.59 | 16.80 | 15.54 | 19.50 |
| p99 | -19.76 | -12.07 | -15.28 | -13.78 |
| p99.9 | -13.27 | -19.94 | -16.45 | -13.92 |
| Rate CV | 3.12 | 2.68 | 2.29 | 3.49 |

The candidate was faster in all 36 pairs. Median paired throughput rose 18.50%, and the pooled p99 fell 15.79%. Of 3,456 measured groups per program, the number below 800/s fell from 109 to 21 and those taking at least 300 ms fell from 13 to 3. The rate CV increased both overall and in 25 of the 36 pairs. A lower median duration and fewer slow batches can coexist with larger isolated delays.

Process 33, batch 9 in the candidate series took 905.92 ms. Its p99 was 744.42 ms with 46 requests taking at least 100 ms. On the earlier executable, the maximum batch duration was 439.01 ms and the maximum batch p99 was 293.48 ms. We retained the entire batch. The sustained driver checks each elapsed time and outcome but lacks request start timestamps. It cannot distinguish a shared pause from a series of slower operations in that batch.

<a id="web-repeat"></a>

### Rechecking the same executables at `c75ee01`

After a [new calibration](evidence/f3/amd64-recovery-20261226/diagnostics/c75ee01-web-series-calibration.json), [set 1](evidence/f3/amd64-recovery-20261226/diagnostics/c75ee01-web-series.json), [set 2](evidence/f3/amd64-recovery-20261226/diagnostics/c75ee01-web-series-2.json) and [set 3](evidence/f3/amd64-recovery-20261226/diagnostics/c75ee01-web-series-3.json) repeated the same protocol on both production executables. Each set used 12 more pairs. The [comparison](evidence/f3/amd64-recovery-20261226/diagnostics/c75ee01-web-dispersion.json) uses the same client and both digests match the earlier series. The 36 new pairs account for another 663,552 measured requests per version. Including warm-ups each of the 1,329,408 writes matched a receipt. Each arrow compares `ea8577e` with the Web program at `c75ee01`.

| Set | Median/s | Rate CV % | Batch rate p05/s | Pooled p99 ms | Pooled p99.9 ms | Calls ≥100 ms | Faster pairs |
| --- | --- | --- | --- | --- | --- | --- | --- |
| 1 | 943.01 → 1132.52 | 11.12 → 11.93 | 775.79 → 902.27 | 57.69 → 50.94 | 95.83 → 86.81 | 152 → 84 | 12 |
| 2 | 979.72 → 1161.79 | 11.88 → 13.45 | 770.54 → 855.34 | 61.28 → 55.98 | 98.66 → 96.96 | 198 → 199 | 12 |
| 3 | 1053.83 → 1257.93 | 8.56 → 9.88 | 895.38 → 1047.93 | 50.71 → 43.51 | 87.73 → 76.24 | 66 → 71 | 12 |
| All | 1005.15 → 1185.47 | 11.29 → 12.42 | 798.18 → 917.29 | 57.31 → 51.43 | 94.39 → 89.38 | 416 → 354 | 36 |

The next table compares the 2 independent sets of 36 pairs. For each metric it counts favorable pairs and gives the median relative change. Last 3 columns use only the repeat, grouped by which program ran first, then with 4 consecutive pairs omitted in turn. CV changes are relative percentages.

| Metric | First, improved | First % | Repeat, improved | Repeat % | Old first % | New first % | Omit 4, range % |
| --- | --- | --- | --- | --- | --- | --- | --- |
| Throughput | 36 | 18.50 | 36 | 19.22 | 19.02 | 19.89 | 18.36 … 20.63 |
| Batch rate p05 | 34 | 17.01 | 34 | 17.72 | 17.39 | 18.43 | 16.53 … 18.43 |
| p99 | 30 | -14.58 | 30 | -14.35 | -12.98 | -16.27 | -15.48 … -12.98 |
| p99.9 | 24 | -15.60 | 27 | -9.32 | -13.26 | -5.67 | -11.57 … -7.65 |
| Rate CV | 11 | 2.71 | 13 | 3.13 | 4.75 | 3.02 | 2.04 … 4.36 |

Batch duration and worst p99 use milliseconds. The two right columns count batches out of 3,456.

| Build | Mean | SD | Within SD | Between SD | Max | Worst p99 | Below 800/s | ≥300 ms |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| `ea8577e` | 192.71 | 25.58 | 22.19 | 12.72 | 430.55 | 199.12 | 175 | 21 |
| `c75ee01` | 162.89 | 27.10 | 24.21 | 12.18 | 770.36 | 359.98 | 56 | 12 |

The two series agree on sustained throughput and pooled tails. In both, the lower end of the rate distribution improved while the coefficient of variation rose. In the repeat, the standard deviation of batch times also rose after subtracting each process mean and pooling the residuals. The 770.36 ms batch and the earlier 744.42 ms batch p99 remain in their original series. A lower pooled percentile gives no bound on a single burst.

<a id="web-client"></a>

### Web writes after rebuilding the client at `6d5ddb2`

After a [new calibration](evidence/f3/amd64-recovery-20261226/diagnostics/web-series-calibration.json), [set 1](evidence/f3/amd64-recovery-20261226/diagnostics/web-series.json), [set 2](evidence/f3/amd64-recovery-20261226/diagnostics/web-series-2.json) and [set 3](evidence/f3/amd64-recovery-20261226/diagnostics/web-series-3.json) repeated the same protocol on both production executables. Each set used 12 more pairs. The [comparison](evidence/f3/amd64-recovery-20261226/diagnostics/web-dispersion.json) uses the same Web executables, inputs and budgets as the previous series. The client includes optional data code. Its binary digest now starts with `6309ea50ea9bab`, previously `de7900083b732b`. Keep the estimates separate. The 36 new pairs account for another 663,552 measured requests per version. Including warm-ups each of the 1,329,408 writes matched a receipt. Each arrow compares `ea8577e` with the Web program at `6d5ddb2`.

| Set | Median/s | Rate CV % | Batch rate p05/s | Pooled p99 ms | Pooled p99.9 ms | Calls ≥100 ms | Faster pairs |
| --- | --- | --- | --- | --- | --- | --- | --- |
| 1 | 965.93 → 1180.37 | 11.56 → 13.23 | 786.39 → 884.13 | 58.37 → 49.20 | 112.38 → 105.52 | 480 → 257 | 12 |
| 2 | 970.05 → 1122.91 | 11.78 → 12.28 | 761.27 → 891.00 | 59.84 → 52.46 | 119.69 → 102.22 | 469 → 243 | 12 |
| 3 | 887.53 → 1059.23 | 11.87 → 13.10 | 711.56 → 830.24 | 64.33 → 56.65 | 140.04 → 134.64 | 778 → 455 | 12 |
| All | 950.87 → 1122.24 | 12.43 → 13.26 | 752.30 → 870.74 | 61.35 → 53.01 | 125.74 → 110.17 | 1727 → 955 | 36 |

The next table compares the [`c75ee01` series](#web-repeat) with this series, each with 36 pairs. For each metric it counts favorable pairs and gives the median relative change. Last 3 columns use only the repeat, grouped by which program ran first, then with 4 consecutive pairs omitted in turn. CV changes are relative percentages.

| Metric | First, improved | First % | Repeat, improved | Repeat % | Old first % | New first % | Omit 4, range % |
| --- | --- | --- | --- | --- | --- | --- | --- |
| Throughput | 36 | 19.22 | 36 | 18.31 | 19.59 | 16.97 | 17.95 … 18.46 |
| Batch rate p05 | 34 | 17.72 | 32 | 16.75 | 19.38 | 8.88 | 15.03 … 17.94 |
| p99 | 30 | -14.35 | 27 | -13.17 | -17.92 | -8.18 | -13.86 … -11.44 |
| p99.9 | 27 | -9.32 | 21 | -8.97 | -17.42 | -5.60 | -13.26 … -5.60 |
| Rate CV | 13 | 3.13 | 14 | 6.73 | 2.30 | 15.21 | 3.71 … 10.68 |

Batch duration and worst p99 use milliseconds. The two right columns count batches out of 3,456.

| Build | Mean | SD | Within SD | Between SD | Max | Worst p99 | Below 800/s | ≥300 ms |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| `ea8577e` | 203.17 | 31.07 | 28.03 | 13.41 | 533.92 | 370.48 | 299 | 55 |
| `6d5ddb2` | 172.33 | 28.13 | 25.21 | 12.47 | 470.33 | 279.51 | 95 | 24 |

In these 36 pairs the median throughput gain was 18.31%. Pooled p99 fell from 61.35 to 53.01 ms. With 3,456 batches per version, the number below 800 writes/s fell from 299 to 95. The worst batch p99 fell from 370.48 to 279.51 ms. Both earlier comparisons had a higher worst p99 on the new executable. There is no consistent improvement in this extreme.

Batch duration SD fell from 31.07 to 28.13 ms. The mean fell proportionally more, from 203.17 to 172.33 ms for the same 192 writes. Rate CV rose from 12.43% to 13.26%, and it rose within 22 of 36 pairs. All 3 sets in this comparison show a higher batch rate CV despite the faster low end of the throughput distribution.

### How long did the slow periods last?

The [batch analysis](evidence/f3/amd64-recovery-20261226/diagnostics/web-throughput-intervals.json) reuses 216 processes across the 3 series. Each column groups consecutive batches in sets of 1, 4, 16, 32 or 96 within each process, with no overlap. Divide completed writes by the sum of measured batch times, excluding gaps between batches. Compare rate CV as a percentage for the same amount of work. This differs from sampling at fixed time intervals. The last column gives the longest run of adjacent batches below 800 writes/s. Arrows compare `ea8577e` with each row’s Web Host.

| Client revision | 1 batch | 4 batches | 16 batches | 32 batches | 96 batches | Longest streak |
| --- | --- | --- | --- | --- | --- | --- |
| `e40f2b5` | 10.21 → 10.87 | 8.18 → 8.75 | 6.65 → 7.12 | 5.97 → 6.46 | 5.02 → 5.54 | 7 → 1 |
| `c75ee01` | 11.29 → 12.42 | 8.96 → 10.28 | 7.71 → 8.82 | 7.21 → 8.35 | 6.51 → 7.20 | 15 → 10 |
| `6d5ddb2` | 12.43 → 13.26 | 9.95 → 10.91 | 8.12 → 9.18 | 7.58 → 8.71 | 6.53 → 7.15 | 5 → 9 |

At all 5 group sizes in all 3 series, the new program raised the p05 rate and also the rate CV. For `6d5ddb2` at 16 batches, p05 rose from 811.35 to 962.15 writes/s. Variation within processes accounted for 36.46% and 40.07% of total rate variance. The remaining share reflects differences between processes. The driver cannot separate process effects from changes in the machine over time.

In the latest series the count of slow runs lasting at least 4 batches fell from 6 to 1. The remaining 9-batch run took 2.76 s of measured time, longer than the earlier program’s longest slow run of 1.33 s. The minimum rate over groups of 4 fell from 626.58 to 594.07 writes/s. A higher p05 therefore gives no guaranteed floor.

<a id="web-variance"></a>

### Where batch time varies

The [instrumented series](evidence/f3/amd64-recovery-20261226/diagnostics/web-stage-dispersion.json) measures one exclusive writer at a time. For each batch, add the disjoint spans of its 192 writes. A sync inside a checkpoint counts only in the checkpoint row. The residual includes admission, client scheduling and returning results outside these spans. Concurrent request durations overlap and cannot be summed this way.

The repeat has 384 batches per build. After centering each duration within its own process, divide the covariance of the stage and total durations by the variance of the total. Shares add to 100% before rounding. This describes which times vary together. It cannot predict the savings from removing a stage. The slowest 5% comprises 20 batches selected by total time for each build.

| Writer phase | Mean ms before → after | Slowest 5% of batches, mean ms | Share of within-process variance % |
| --- | --- | --- | --- |
| SQL callback | 80.53 → 45.18 | 111.73 → 61.58 | 35.24 → 20.03 |
| SQLite file sync outside checkpoints | 83.95 → 81.41 | 111.95 → 114.98 | 38.12 → 52.45 |
| Checkpoint including its sync | 6.19 → 6.29 | 8.67 → 10.15 | 2.88 → 5.23 |
| Other commit time | 14.39 → 15.53 | 23.58 → 24.40 | 9.38 → 10.56 |
| Connection, begin, fence and release | 17.60 → 15.44 | 24.67 → 21.86 | 8.85 → 6.94 |
| Outside the writer | 13.93 → 16.84 | 19.49 → 20.30 | 5.54 → 4.79 |

Mean batch time went from 216.58 to 180.68 ms. Its within-process standard deviation went from 25.35 to 22.29 ms. In the earlier 192 batches per build the corresponding deviations were 50.21 and 79.06 ms. The incomplete series contributes no matched estimate. The largest remaining term in the repeat comes from sync outside checkpoints. The new program spent 65.23 ms there in its fastest 5% of batches and 114.98 ms in its slowest 5%. Keep SQLite synchronous FULL. This trace alone cannot distinguish a device wait from a delay in scheduling the caller.

<a id="web-storage"></a>

### What changes with storage?

The [storage control](evidence/f3/amd64-recovery-20261226/diagnostics/web-storage-control.json) ran the short sequence in 32 blocks. Each block included both programs on the original disk and a volatile tmpfs, with each combination in each position 8 times. A separate calibration block is excluded. We changed the temporary directory for the store. Both kept WAL and FULL. Only the disk run tests the intended storage setup. These are 96 measured batches of 192 writes per row at 32 clients.

| Program | File system | Median/s | Rate CV % | Batch time SD ms | Median p99 ms | Max p99 ms |
| --- | --- | --- | --- | --- | --- | --- |
| Original | overlayfs | 1238.27 | 10.65 | 17.24 | 34.30 | 57.96 |
| Original | tmpfs | 2034.90 | 9.93 | 9.30 | 23.08 | 39.87 |
| Timed | overlayfs | 1225.88 | 10.74 | 18.88 | 34.54 | 69.68 |
| Timed | tmpfs | 2050.79 | 12.94 | 13.50 | 23.05 | 49.80 |

The uninstrumented Host was faster on tmpfs in all 32 blocks. Median paired throughput rose 64.12%. In the timed program, average elapsed time from first request to last response fell from 159.30 to 96.63 ms. File sync outside checkpoints fell from 68.60 to 0.14 ms. Callbacks went from 41.33 to 44.75 ms. The covariance share of sync went from 52.38% to 0.04% across batches.

The original program’s relative rate variation within a process improved in only 12 of the 32 blocks. Each such estimate uses just 3 batches. None of the 4 combinations reproduced a 100 ms request at 32 clients. This controls for storage cost during routine operation. It leaves open the cause of the earlier spike. Page caching and scheduling can differ too. Volatile storage offers no equivalent durability.

<a id="web-thread"></a>

### Sample the Host during sustained stalls

A [separate run](evidence/f3/amd64-recovery-20261226/diagnostics/web-long-intervals.json) on the original disk compared the same uninstrumented and timed Web binaries in 24 pairs, plus 1 excluded calibration pair. Each process used 32 clients and verified 18,464 writes including warm-up, giving 886,272 matched receipts. The client bracketed each measured interval using the Linux monotonic clock. For duration `L` inside `[a,b]` we kept only `[b−L,a+L]`. The largest slack `b−a−L` among the 16 p99 requests at or above 100 ms was 2,083 ns.

The external process waited 5 ms between sweeps of its test Host. The median of per-process median sample costs was 141 µs for the original program and 145 µs for the timed one. D is a sweep where at least one thread was in uninterruptible sleep. Streak counts consecutive sweeps on the same thread. The gap is the longest overlap with any interval between sweeps. Each row describes one batch and its p99 request. Wait is time in the writer queue. Prior sync is the part of the wait overlapping another write’s sync outside checkpoints. Own is time holding the permit. All times are in ms. Dashes mark unavailable timing.

| Host | Run / batch | p99 | Calls ≥100 ms | D / sweeps | Streak | Gap | Wait | Prior sync | Own |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| Native | 14 / 53 | 834.41 | 39 | 151 / 159 | 28 | 5.84 | — | — | — |
| Native | 4 / 46 | 424.13 | 38 | 76 / 81 | 15 | 6.81 | — | — | — |
| Native | 33 / 33 | 241.44 | 16 | 38 / 44 | 35 | 10.09 | — | — | — |
| Native | 46 / 35 | 129.15 | 21 | 6 / 17 | 1 | 24.22 | — | — | — |
| Native | 14 / 52 | 119.13 | 9 | 17 / 22 | 3 | 5.64 | — | — | — |
| Native | 28 / 34 | 105.43 | 16 | 2 / 14 | 1 | 14.59 | — | — | — |
| Timed | 29 / 22 | 297.33 | 33 | 54 / 57 | 31 | 5.42 | 277.95 | 271.98 | 0.48 |
| Timed | 37 / 61 | 227.50 | 15 | 40 / 43 | 17 | 6.15 | 176.23 | 169.15 | 29.28 |
| Timed | 35 / 91 | 202.39 | 32 | 29 / 37 | 15 | 6.04 | 17.03 | 10.11 | 0.58 |
| Timed | 34 / 1 | 181.26 | 33 | 2 / 22 | 1 | 12.07 | 68.70 | 19.05 | 2.34 |
| Timed | 29 / 92 | 125.56 | 29 | 4 / 13 | 4 | 28.57 | 104.28 | 98.38 | 0.72 |
| Timed | 19 / 6 | 112.90 | 3 | 1 / 18 | 1 | 11.28 | 27.59 | 13.22 | 30.35 |
| Timed | 29 / 1 | 111.30 | 32 | 18 / 21 | 16 | 5.44 | 96.54 | 91.64 | 0.98 |
| Timed | 48 / 27 | 111.08 | 22 | 2 / 12 | 1 | 33.34 | 80.21 | 19.48 | 2.43 |
| Timed | 42 / 13 | 108.76 | 26 | 2 / 15 | 1 | 11.59 | 86.70 | 18.45 | 0.70 |
| Timed | 8 / 63 | 101.95 | 2 | 1 / 19 | 1 | 5.30 | 13.15 | 5.99 | 0.74 |

In the 834.41 ms request we saw D in 151 of 159 sweeps. The virtual device accumulated 5,942 ms across writes, which can overlap and can come from other processes. Repeated D observations on one thread were more common in these intervals. We saw at least 7 consecutive observations in 7 of the 16 high groups and 4 of the other 4,592 groups. This is a descriptive count chosen for diagnosis. It cannot establish continuous blocking or identify a specific disk request. A sampling gap of 15 ms or more overlapped 3 of the high groups. No p99 interval showed cgroup CPU throttling.

Of the 10 high p99 requests on the timed Host, 6 spent at least half of the bracket waiting for the writer. In 4, earlier syncs outside checkpoints covered at least half of the bracket. None spent half holding the permit. In run 35 the request spent 173.56 ms before joining the queue. The observations support more than one source of delay. They leave the earlier 744.42 ms p99 unexplained. For a deployment, retain durable commits and check sustained writes on its actual storage with competing traffic.

<a id="web-reader"></a>

### Can faster read paths stabilize writes?

The [four-way comparison](evidence/f3/amd64-recovery-20261226/diagnostics/web-read-control.json) used the `c75ee01` Web-only executable and three private builds. Readers opened the three preferred read connections read-only, kept `query_only` on and allowed marked command reads to reuse bounded statements. A fourth read could still borrow the guarded writer. Epoch prepared the ownership query in an existing writer slot and ran it for every command. Both combined the changes. No build reused authorization or ownership values. All retained synchronous FULL, a maximum of four connections and one transaction per write.

Two test expectations failed during setup. The Go driver had already discarded the bad connection before a second close. A read borrowing the writer did not execute the epoch query of a write. The report keeps both failures. After correcting the expectations, the four builds passed 23, 24, 23 and 24 race-enabled checks including subtests. The extra check exercised read-only enforcement after disabling the SQL guard, then discarded the connection and verified its replacement.

One calibration per build and workload was kept separate. Each workload then ran eight blocks of four processes. Each build appeared twice per position. Each pair of distinct builds ran consecutively in each order twice within blocks. All 987,136 requests including warmup completed. All 696,832 writes matched receipts. Each observation below excludes warmup from rate and latency. CPU denotes median Host CPU seconds per process. RSS denotes maximum peak MiB.

For sustained writes at 32 clients, rate is the median process rate per second. The three coefficients of variation are for all 768 batch rates, the median within a process and the eight whole-process rates. Times are in ms. The count is requests taking at least 100 ms among 147,456 measured per build.

| Build | Writes/s | Batch CV % | Within % | Between % | p99 | p99.9 | Worst p99 | Count | CPU | RSS |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| Current | 1274.27 | 8.71 | 8.28 | 1.42 | 41.95 | 68.02 | 92.24 | 0 | 28.17 | 28.39 |
| Readers | 1291.79 | 9.79 | 8.50 | 4.29 | 42.52 | 77.86 | 123.98 | 84 | 26.41 | 27.74 |
| Epoch | 1294.32 | 9.93 | 9.69 | 2.78 | 40.17 | 82.94 | 298.81 | 76 | 28.00 | 28.68 |
| Both | 1332.10 | 9.47 | 8.49 | 3.67 | 37.58 | 77.59 | 168.42 | 42 | 25.96 | 28.60 |

For short loads at 32 clients, each cell group gives median batch rate, pooled p99 and highest batch p99 in ms. The mix contains one write per four calls. CPU covers the entire short profile including 1 and 8 clients. The report also breaks down these lower counts.

| Build | Write/s | p99 | Worst | Mix/s | p99 | Worst | Read/s | p99 | Worst | CPU |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| Current | 1172.12 | 51.92 | 95.59 | 3414.96 | 35.00 | 41.95 | 7847.57 | 12.47 | 18.46 | 9.05 |
| Readers | 1144.81 | 60.41 | 160.44 | 3422.81 | 37.25 | 48.17 | 7768.49 | 12.91 | 19.57 | 8.69 |
| Epoch | 1143.07 | 88.01 | 197.23 | 3430.32 | 35.32 | 45.40 | 7799.85 | 11.78 | 18.75 | 9.17 |
| Both | 1269.24 | 40.99 | 68.28 | 3466.67 | 33.54 | 42.97 | 7937.94 | 11.90 | 53.16 | 8.62 |

Each cell compares the candidate to the current build within the same block. It gives the number of improvements and the median relative change. Lower is better for CV and latency.

| Build | Sustained rate | Batch CV | Sustained p99 | Short write p99 | Mixed p99 |
| --- | --- | --- | --- | --- | --- |
| Readers | 5/8 (+0.49%) | 5/8 (-4.65%) | 5/8 (-6.15%) | 2/8 (+8.27%) | 4/8 (-1.93%) |
| Epoch | 5/8 (+0.69%) | 2/8 (+18.25%) | 5/8 (-1.63%) | 2/8 (+23.69%) | 3/8 (+5.44%) |
| Both | 7/8 (+5.42%) | 3/8 (+8.29%) | 7/8 (-5.41%) | 6/8 (-23.72%) | 3/8 (+2.59%) |

The combined build reduced CPU time in all eight sustained runs. Its paired median throughput gain was 5.42%. Only three blocks lowered rate CV and three lowered mixed p99. The [independent repeat](evidence/f3/amd64-recovery-20261226/diagnostics/web-read-pairs.json) used 24 new pairs per workload. It kept the same binaries, clients and inputs, alternating the first build equally in every four pairs. All 1,480,704 requests including warmup completed. All 1,045,248 writes matched receipts. The two stages are separate.

The arrows go from current to combined at 32 clients. CV uses all measured batch rates for that load. Time is in ms. The last column counts requests taking at least 100 ms.

| Load | Median/s | CV % | p99 | p99.9 | Worst p99 | Count |
| --- | --- | --- | --- | --- | --- | --- |
| Sustained | 1265.94 → 1326.97 | 10.08 → 11.43 | 44.05 → 44.05 | 76.73 → 78.83 | 174.50 → 127.43 | 95 → 89 |
| Write | 1239.18 → 1285.36 | 12.53 → 13.52 | 58.12 → 61.42 | 88.18 → 115.84 | 91.74 → 120.85 | 0 → 32 |
| Mixed | 3445.06 → 3549.34 | 10.61 → 10.74 | 34.57 → 34.38 | 47.33 → 53.81 | 124.78 → 57.35 | 26 → 0 |
| Read | 8605.21 → 8311.98 | 12.27 → 11.09 | 10.88 → 10.48 | 17.02 → 15.13 | 18.15 → 16.99 | 0 → 0 |

Each cell shows improved pairs and the median relative change in percent. The last 4 rows each cover 12 pairs, split by order and then by time. Columns use sustained writes except where indicated.

| Group | Rate | Batch CV | p99 | p99.9 | Short write p99 | Mixed p99 | CPU |
| --- | --- | --- | --- | --- | --- | --- | --- |
| All 24 | 21 (+4.75) | 8 (+6.47) | 13 (-2.84) | 12 (+0.25) | 12 (+2.70) | 12 (+0.66) | 23 (-8.18) |
| Current first | 10 (+4.20) | 5 (+10.10) | 7 (-2.84) | 7 (-4.04) | 6 (+1.03) | 6 (+3.19) | 11 (-7.95) |
| Combined first | 11 (+5.16) | 3 (+4.23) | 6 (-0.78) | 5 (+9.14) | 6 (+4.44) | 6 (-1.68) | 12 (-9.20) |
| First 12 | 11 (+5.75) | 5 (+2.50) | 7 (-5.50) | 5 (+1.12) | 6 (+2.70) | 6 (+0.66) | 12 (-8.46) |
| Last 12 | 10 (+3.49) | 3 (+8.63) | 6 (+0.14) | 7 (-0.22) | 6 (-4.54) | 6 (-1.20) | 11 (-7.89) |

The 24 pairs confirmed a median throughput gain of 4.75% and a median CPU reduction of 8.18% under sustained writes. The pooled p99 values were 44.0458 and 44.0479 ms. Only eight pairs improved rate CV. The median within-process CV rose from 8.95% to 9.27%, and variation across whole-process rates rose from 5.25% to 6.75%. The short write p99 also rose. Keep the current writer. Both extra preparation paths remain experiments.

<a id="web-runtime"></a>

### Go parallelism in the Web Host

The [calibration](evidence/f3/amd64-recovery-20261226/diagnostics/web-runtime-calibration.json) and [48-process diagnostic](evidence/f3/amd64-recovery-20261226/diagnostics/web-runtime-screen.json) use the same `6d5ddb2` client, executable and budgets as the [rebuilt client comparison](#web-client) on Linux. In a private launcher, set `GOMAXPROCS` for `serve` only and replace the launcher with the original Web Host. Keep initialization and the client at 4. The cgroup allowed 400 ms of CPU per 100 ms period. Each of 12 blocks placed the 4 settings in balanced order on separate databases. All 886,272 writes, including warm-ups, matched receipts in the diagnostic. Calibration used 4 more processes.

Use the median process rate, pooled batch rate p05 and CV, pooled command latencies, median Host CPU time per process and the highest observed peak RSS.

| GOMAXPROCS | Median/s | p05/s | Rate CV % | p99 ms | p99.9 ms | CPU ms | RSS MiB |
| --- | --- | --- | --- | --- | --- | --- | --- |
| 1 | 623.11 | 487.67 | 13.50 | 276.17 | 356.60 | 22776.50 | 31.37 |
| 2 | 998.52 | 794.03 | 13.16 | 58.77 | 115.63 | 25726.00 | 28.18 |
| 3 | 1085.55 | 835.03 | 14.81 | 59.64 | 110.97 | 29168.50 | 27.97 |
| 4 | 1099.37 | 862.87 | 12.53 | 53.86 | 103.13 | 31002.00 | 28.67 |

Each cell below is the number of favorable pairs out of 12 and the median relative change against 4. This comparison uses rates and percentiles within each process.

| GOMAXPROCS | Rate | Batch rate p05 | Rate CV | p99 | p99.9 | CPU time |
| --- | --- | --- | --- | --- | --- | --- |
| 1 | 0 / -42.69% | 0 / -42.45% | 5 / 2.04% | 0 / 414.81% | 0 / 230.73% | 12 / -28.31% |
| 2 | 0 / -8.76% | 2 / -6.98% | 5 / 4.52% | 3 / 5.44% | 3 / 32.24% | 12 / -18.07% |
| 3 | 8 / 2.28% | 4 / -1.01% | 3 / 9.06% | 3 / 7.88% | 1 / 14.78% | 12 / -9.40% |

At 3, 8 of 12 pairs were faster and every process consumed less CPU time, but the p05 rate fell and p99, p99.9 and rate CV rose by the paired medians. At 1 or 2, throughput was lower in every pair. None of the settings met the [criteria for follow-up](notes/implemented/testing/2026-12-24-tail-attribution.md). No repeat was warranted. This checks one CPU quota and one HTTP write workload. The standard checks still use 4. The framework does not set a new default.

<a id="web-admission"></a>

### Would a smaller command queue help?

[Private builds](evidence/f3/amd64-recovery-20261226/diagnostics/web-admission.json) let at most 2, 4 or 8 record commands enter planning and commit together. The comparison program has no extra gate. The limit covers neither pure reads nor other builds. All use the same Host admission, caller timeout and FULL synchronization. Each of eight blocks rotated the order of all four builds. We measured the original short workload with the read and mixed extensions, then repeated the order with the continuous client. Both series followed a separate four-process calibration of the continuous test.

All columns use 32 clients. Short rates are medians over 24 batches per build. The sustained rate is the median across eight processes, and CV covers 768 batch rates per build. Each sustained quantile pools 147,456 measured requests. The final column counts requests. All the private limits increased pooled p99 for mixed traffic. The short test had lower pooled write p99 with 2 or 4 slots, but no limit improved both short workloads consistently.

| Limit | Short writes/s | Write p99 ms | Mixed/s | Mixed p99 ms | Median sustained/s | Sustained CV % | Sustained p99 ms | Sustained p99.9 ms | Sustained ≥100 ms |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| Original | 974.25 | 56.14 | 3154.06 | 38.37 | 1028.55 | 14.45 | 63.74 | 111.98 | 206 |
| 2 | 1070.47 | 46.05 | 3016.51 | 50.63 | 1052.13 | 15.31 | 65.67 | 122.16 | 376 |
| 4 | 1071.81 | 44.57 | 2949.18 | 52.14 | 1082.17 | 14.57 | 65.21 | 101.52 | 161 |
| 8 | 1014.78 | 66.67 | 3158.84 | 45.96 | 1069.47 | 12.23 | 59.13 | 115.75 | 245 |

The [instrumented trials](evidence/f3/amd64-recovery-20261226/diagnostics/web-clock.json) also used 32 clients. Four initial processes completed. With additional CPU sampling, the sixth process stopped on the old comparison build at batch 15. Its p95 was 1,538.177 ms against the 1,000 ms budget. The external counters and error log remain. There was no complete Host trace because that client exited before a graceful stop. A [forced rejection](evidence/f3/amd64-recovery-20261226/diagnostics/web-cut-failures.json) on the revised diagnostic client retained 416 timings through the second measured group and produced no passing report.

With unchanged limits and all eight processes repeated, 12 of 768 measured groups had p99 of at least 100 ms. The independent sampler, normally scheduled every 5 ms, saw a gap of at least 15 ms in 10 of those 12 groups and in 14 of the other 756. We observed no cgroup CPU throttling in these intervals. Of 272 requests lasting at least 100 ms, 96 spent half their time or more before the writer queue and 119 in the queue. Sync intervals overlapped half of 26 requests. A long sampling interval and a slow writer can coincide without sharing a cause. The evidence does not isolate a single filesystem, CPU or scheduling cause.
