# Where F3 writes spend time on Linux amd64

English | [简体中文](f3-latency.zh-CN.md)

For the [`386a352` comparisons](f3-application.md#writes) see the PostgreSQL control change and fixed-duration Web rates. For `6d5ddb2` see [the recovery results](f3-stability.md#integrated), [sustained Web writes](f3-web-writes.md), [workload comparisons](#new-http), [processor repetitions](#processor-new) and [default client timing](#client-history).

Start with the [native results and recovery checks](f3-stability.md#results). The comparisons here use the [same locked inputs](f3-stability.md) on a shared machine. Interleaving process order limits long-term drift. A slow request can still overlap other work on the host. The [evidence index](evidence/f3/amd64-stability-20261225/index.json) keeps earlier and failed trials separate. It covers Linux amd64. Windows native results remain pending for `86c8014`. The earlier native run used `b9aefc4`. The HTTP overlay starts from `3c13bcc`, which changed documentation and evidence only. These two revisions have the same application and test sources.

- [HTTP throughput and tail latency](#http), [longer series](#series), [Go profiling](#alloc), [bursts](#overlap), [database waits](#wal) and [durable writes](#sync)
- [Ownership checks](#keeper), [cache](#cache) and [ordered events](#publication)
- [Standalone programs](#standalone), [client timings](#stalls), [three builds](#three), [variation](#variance) and [preparation](#preparation)
- [Processor activation](#processor) and [default SQLite](#default)

<a id="http"></a>

## Linux HTTP writes

The [first comparison](evidence/f3/amd64-stability-20261225/diagnostics/paired-http.json) and [repeat](evidence/f3/amd64-stability-20261225/diagnostics/paired-http-repeat.json) used identical inputs. Arrows go from `3c13bcc` to `86c8014`. PG means PostgreSQL for both stores. SQLite + PG uses SQLite for control and PostgreSQL for business data. Each of the 16 processes checked 12,016 effects. Each table entry compares 12 measured batches per side. CV is the population standard deviation of batch throughput divided by its mean. The worst p99 is the maximum of per-batch p99 values. Rates count successful writes per second.

| SQL | Clients | Minimum/s | Median/s | Rate CV % | Median p99 ms | Worst p99 ms |
| --- | --- | --- | --- | --- | --- | --- |
| PG | 1 | 157.77 → 191.57 | 173.97 → 224.63 | 6.93 → 6.93 | 10.84 → 7.72 | 16.69 → 16.93 |
| PG | 8 | 385.13 → 536.77 | 425.95 → 612.90 | 6.40 → 7.14 | 35.26 → 19.71 | 81.00 → 33.93 |
| PG | 32 | 384.89 → 475.95 | 431.50 → 601.41 | 4.77 → 8.44 | 137.88 → 66.04 | 182.63 → 102.97 |
| SQLite + PG | 1 | 159.91 → 171.46 | 232.08 → 281.15 | 19.02 → 12.54 | 7.87 → 6.79 | 30.15 → 17.86 |
| SQLite + PG | 8 | 403.49 → 581.28 | 466.99 → 633.46 | 11.16 → 7.23 | 53.26 → 18.04 | 79.65 → 24.08 |
| SQLite + PG | 32 | 421.71 → 589.44 | 500.57 → 659.26 | 11.25 → 8.20 | 142.94 → 56.17 | 244.28 → 64.63 |

At 32 clients the lowest rates on `86c8014` were 475.95/s for PG and 589.44/s for the mixed setup, both above the earlier maxima of 454.43/s and 587.31/s in these runs. The worst p99 fell by 44% and 74% respectively. Throughput CV rose on PG at 8 and 32 clients. Single-client peak PG p99 rose by 0.24 ms. The [interim build](evidence/f3/amd64-stability-20261225/diagnostics/first-http.json) had previously reduced the mixed minimum at 32 clients from 398.96 to 301.91/s.

Each phase below shows the highest per-process p99 in milliseconds for the 32-client group, including warm-up. These values can belong to different requests.

| SQL | Guard | Admission | Begin | Sequence | Commit | Publish wait |
| --- | --- | --- | --- | --- | --- | --- |
| PG | 85.63 → <0.01 | 17.37 → 2.66 | 20.18 → 1.97 | 42.91 → 2.82 | 3.03 → 2.87 | — → 87.46 |
| SQLite + PG | 106.16 → <0.01 | 15.94 → 1.96 | 24.18 → 4.19 | 56.80 → 2.68 | 3.33 → 2.63 | — → 54.50 |

The old guard serialized unrelated operation IDs sharing a hash bucket. With 32 clients, each version took 5,376 operation locks across both profiles. Waits of at least 10 ms fell from 746 to 0. On PG the old 182.634 ms p99 sample spent 108.71 ms acquiring that lock. The new 102.973 ms sample waited 76.40 ms for publication and spent 13.78 ms in commit. In the mixed profile, the old sample spent 160.40 of 244.275 ms on the operation lock. The new one spent 50.36 of 64.633 ms waiting for publication. Every change still has to take its place in the ordered stream.

Mean elapsed times include 4 runs per version and profile. Total covers the initial writes, all three concurrency levels, warm-ups and the final drain. Workers also deliver events during writes, so a faster foreground can leave more work for the drain. The [event trial](evidence/f3/amd64-stability-20261225/diagnostics/turn-trial.json) measures scheduling and SQL changes separately from earlier improvements.

| SQL | Seed s | Drain s | Total s |
| --- | --- | --- | --- |
| PG | 26.91 → 17.46 | 32.46 → 18.88 | 66.45 → 41.67 |
| SQLite + PG | 29.48 → 15.18 | 23.33 → 10.42 | 58.62 → 30.23 |

<a id="series"></a>

## Longer HTTP series

The [longer comparison](evidence/f3/amd64-stability-20261225/diagnostics/http-repetitions.json) switched the starting version between the 2 profiles. Each of 8 processes checked all 21,424 effects. Each row compares `3c13bcc` and `86c8014` across 48 measured batches per build. Rate p10 is rank 5 in ascending order. All 192 concurrent batches on the candidate exceeded 400 writes/s.

| SQL | Clients | Minimum/s | p10/s | Median/s | Rate CV % | Worst p99 ms |
| --- | --- | --- | --- | --- | --- | --- |
| PG | 8 | 357.70 → 477.33 | 385.94 → 524.38 | 436.50 → 600.02 | 8.06 → 9.05 | 50.82 → 92.91 |
| PG | 32 | 400.31 → 524.92 | 417.97 → 549.94 | 455.44 → 584.86 | 5.50 → 5.27 | 240.37 → 97.78 |
| SQLite + PG | 8 | 383.85 → 530.33 | 450.60 → 624.66 | 507.49 → 707.47 | 6.52 → 9.67 | 75.67 → 79.63 |
| SQLite + PG | 32 | 428.43 → 606.51 | 473.01 → 650.72 | 522.98 → 711.49 | 7.20 → 5.77 | 206.72 → 75.33 |

At 32 clients both the minimum and median rates rose, CV decreased and the worst p99 remained below 100 ms on the candidate in both profiles. At 8 clients, the minimum and median rates also rose, and the median p99 fell from 35.42 to 19.87 ms on PG and 49.28 to 17.19 ms on the mixed profile. Both 8-client CVs and worst p99 values increased. This limits the conclusions about stability under lighter traffic.

At 8 clients on PG, the 92.905 ms `c8-r10` request waited 54.05 ms for a publication slot, with 6.91 ms in ownership checks and 0.82 ms in commit. In the mixed profile, the 79.629 ms `c8-r7` request waited 73.18 ms for publication. In the two worst 32-client p99 samples, publication accounted for 72.69 of 97.782 ms and 68.13 of 75.329 ms. Waiting outside a transaction frees resources, but a slow synchronous writer can still delay subsequent requests.

<a id="alloc"></a>

### Go allocation and pause measurements

[Two additional processes](evidence/f3/amd64-stability-20261225/diagnostics/go-load-profile.json) on `86c8014` completed 21,424 writes each. We sampled CPU and heap use with Go 1.26.0 and read `runtime.MemStats` at the phase boundaries using a test overlay. Each concurrent phase includes warmup and 24 measured batches. The last column excludes warmup. Allocations include the client, probes and workers. They measure cumulative traffic through the allocator. The live heap and peak RSS are separate measures.

| SQL | Clients | Elapsed s | Allocated MiB | Collections | Total pause ms | Max per GC ms | Peak p99 ms |
| --- | --- | --- | --- | --- | --- | --- | --- |
| PG | 8 | 9.06 | 1594.44 | 120 | 36.88 | 3.25 | 69.95 |
| PG | 32 | 8.98 | 1594.43 | 87 | 32.00 | 4.48 | 83.97 |
| SQLite + PG | 8 | 8.55 | 1598.36 | 123 | 32.00 | 1.25 | 44.68 |
| SQLite + PG | 32 | 8.00 | 1604.71 | 93 | 31.90 | 4.33 | 74.14 |

All collections for these four phases fit in Go’s 256-entry pause history. None were forced. One collection’s pauses cannot explain the entire 8-client tail in either run. The counters do not indicate which requests overlapped a pause. Concurrent GC work, descheduling and contention remain possible contributors.

The complete profiles contained 65.49 s and 63.36 s of sampled CPU time. The first reader stopped because the displayed functions accounted for less than the total. The raw profiles confirmed that samples worth 30 ms and 10 ms lacked a stack. Those intervals remain unassigned. Cumulative allocation samples through `jsonwire.value` accounted for 29.59% and 31.51% of bytes. The PostgreSQL binder accounted for 6.38% and 5.51% of bytes and 2.69% and 2.10% of CPU time. Function totals may overlap. We kept the same JSON checks on every build.

### PostgreSQL binding trial

The [private trial](evidence/f3/amd64-stability-20261225/diagnostics/go-bind-trial.json) replaced full statement tokenization with `strings.FieldsSeq` limited to the first word, and estimated the output size with `Builder.Grow`. It made 800,080 comparisons across 200,020 inputs and 4 transaction states. The returned SQL, errors and read-only and closed-transaction classifications matched in every case. We kept the same counters on both sides and turned off CPU and heap profile recording. The 8 processes verified 171,392 writes. Arrows run from the original to the trial. Each row covers 48 measured batches per version and reports mean allocated MiB per phase, including warmup.

| SQL | Clients | Allocated MiB | Minimum/s | Median/s | Rate CV % | Median p99 ms | Peak p99 ms |
| --- | --- | --- | --- | --- | --- | --- | --- |
| PG | 8 | 1593.24 → 1538.30 | 424.86 → 462.13 | 613.00 → 600.46 | 7.48 → 7.88 | 18.55 → 19.97 | 149.14 → 75.81 |
| PG | 32 | 1594.31 → 1540.48 | 524.90 → 514.44 | 596.67 → 605.92 | 6.31 → 6.57 | 66.92 → 66.51 | 81.42 → 99.12 |
| SQLite + PG | 8 | 1602.66 → 1549.63 | 618.58 → 507.69 | 701.09 → 707.78 | 5.35 → 7.70 | 16.19 → 16.61 | 33.31 → 28.01 |
| SQLite + PG | 32 | 1607.39 → 1554.15 | 576.01 → 443.16 | 675.54 → 674.42 | 8.27 → 11.60 | 58.99 → 58.94 | 87.18 → 154.47 |

Mean allocation fell by 3.31% to 3.45%. The 8-client peak p99 improved for both stores, while the median p99 and rate CV rose for both. At 32 clients the lowest rate fell and the peak p99 rose in both profiles. The CPU quota counters showed no throttling in these 8 processes. The trial did not show a consistent stability improvement, so we kept the existing SQL binder.

Reproduce in a private copy of `86c8014` using the [extended comparison](f3-stability.md) and its 3 build tags. Apply the changes in `counters` to a copy of `tests/f3/testdata/phaseprobe.go` used by the extended overlay. Record `runtime.MemStats` differences between successive starts and at the end. For the profile runs, use `-test.cpuprofile` and `-test.memprofile` on the compiled test program and compare `go tool pprof -raw` totals to the flat sums from `-top -nodecount=0 -nodefraction=0`. Use `cpu` and `alloc_space` with nanosecond and byte units. For binding trials apply the additional `delta` only to the trial's copy of the generated `storage-postgres-transaction.go`. Follow the recorded process sequence. Read the reports as data and review source changes before building.

<a id="overlap"></a>

### Concurrent bursts during the active phase

In the [native run](f3-stability.md#cycles), 8 writes on SQLite + PG exceeded 100 ms in cycle 757. That run had no phase probe. For the [follow-up on SQLite + PG](evidence/f3/amd64-stability-20261225/diagnostics/cycle-sqlite.json) and [the PG run](evidence/f3/amd64-stability-20261225/diagnostics/cycle-postgres.json), a [temporary overlay](evidence/f3/amd64-stability-20261225/diagnostics/cycle-plan.json) recorded all 8 client measurements and their command intervals in each of 900 groups at 2 s intervals. Each diagnostic repeated the 10,000-write seed, 2,016 load writes, drain, 30 minutes of activity, cleanup, final write, shutdown and backup verification. It skipped the separate idle phase. Both checked 19,217 records, 19,217 event effects and 901 task effects.

Nearest ranks over all 7,200 writes per configuration, in ms. A group is counted once at each threshold it reaches.

| SQL | p50 | p95 | p99 | Max | ≥50 ms | Groups | ≥100 ms | Groups |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| PG | 15.919 | 28.119 | 39.979 | 509.190 | 30 | 9 | 7 | 1 |
| SQLite + PG | 12.563 | 23.020 | 32.796 | 526.137 | 22 | 5 | 7 | 1 |

The next table shows the p99 of each interval independently. The final column is the elapsed time outside the command, computed from the client clock and `invoke`. The rows below it describe the actual slowest request in each configuration. Group pauses and faults cover the Go process, including workers and client.

| SQL | Permit | Begin | Receipt | Sequence | Commit | Outside |
| --- | --- | --- | --- | --- | --- | --- |
| PG | 18.489 | 2.685 | 2.043 | 3.774 | 3.162 | 9.977 |
| SQLite + PG | 17.616 | 4.114 | 2.313 | 3.750 | 3.444 | 7.123 |

| SQL | Cycle | HTTP | Permit | Sequence | Commit | Group GC pause | Observer overlap | Major faults |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| PG | 577 | 509.190 | 496.660 | 0.076 | 0.249 | 0.227 | 0.000 | 0 |
| SQLite + PG | 85 | 526.137 | 516.827 | 1.145 | 0.647 | 0.803 | 0.000 | 0 |

The new SQLite + PG cycle 757 ranged from 5.014 to 15.053 ms. The largest group was cycle 85. These are its exact client ranks and selected stage durations, in ms.

| Rank | HTTP | Permit | Sequence | Commit |
| --- | --- | --- | --- | --- |
| 1 | 47.567 | 0.000 | 0.128 | 40.705 |
| 2 | 426.089 | 0.000 | 41.107 | 375.878 |
| 3 | 516.597 | 42.262 | 375.863 | 89.802 |
| 4 | 519.060 | 420.601 | 89.269 | 2.391 |
| 5 | 521.494 | 511.106 | 1.453 | 1.199 |
| 6 | 521.831 | 514.224 | 0.121 | 0.565 |
| 7 | 524.376 | 515.747 | 0.128 | 1.019 |
| 8 | 526.137 | 516.827 | 1.145 | 0.647 |

The second write spent 375.878 ms on commit and the third spent 375.863 ms waiting for the sequence row handle. The third then took 89.802 ms to commit while the fourth spent 89.269 ms on the sequence call. With 2 publishers these calls can overlap. The last request spent 516.827 of 526.137 ms waiting for a permit. Adding these intervals across requests would double count time. These data alone cannot identify an individual database wait.

On PG, cycle 577 also contained all 7 requests at or above 100 ms. Its first 3 observed commit paths took 85.975, 162.641 and 241.081 ms. The following 3 sequence calls took 85.272, 161.593 and 237.934 ms. The slowest client spent just 0.249 ms on its own commit. These diagnostic maxima exceed the native maxima. There was no cgroup CPU throttling or overlap with a long observer gap in either outlier group.

An independent [Linux process](../tests/f3/wake.py) requested 2 ms sleeps, retaining intervals of at least 10 ms. Remove the first 2 ms and shrink both ends by the maximum clock bracket plus absolute drift and 1 ns. For HTTP, shrink both ends of the outer measurements by their duration minus the recorded microseconds. Count an overlap only when the remaining intervals intersect. The clock allowance is empirical. Gaps concern observer wake-ups. They cannot establish when the server was scheduled. Throttling counts groups intersecting a cgroup CPU throttle interval. Major faults are summed over the bursts.

| SQL | Clock allowance ns | Gaps | Overlapping writes | Of those ≥50 ms | Of those ≥100 ms | Throttled groups | Major faults |
| --- | --- | --- | --- | --- | --- | --- | --- |
| PG | 1322 | 85 | 26 | 3 | 0 | 0 | 7 |
| SQLite + PG | 1682 | 65 | 16 | 2 | 0 | 0 | 11 |

<a id="wal"></a>

### PostgreSQL waits during individual commits

The [first attempt](evidence/f3/amd64-stability-20261225/diagnostics/cycle-backend-first-failure.json) with an [additional observer](evidence/f3/amd64-stability-20261225/diagnostics/cycle-backend-first-plan.json) failed at burst 80. The client recorded 640 writes. The final 8 completed without errors in 231.456 to 1,430.270 ms. The p95 limit was 1,000 ms. The failed assertion skipped the end signal and the observer exited with status 2 before saving the database samples. The cause of this outlier remains unknown.

The [revised observer](evidence/f3/amd64-stability-20261225/diagnostics/cycle-backend-plan.json) sends the end signal on early return and saves the samples before propagating a failure. A [deliberate failure](evidence/f3/amd64-stability-20261225/diagnostics/cycle-backend-control.json) after burst 2 preserved all 16 driver timings and 21 samples and returned status 1. The budgets and Host did not change.

The SQLite + PG rerun used a new PostgreSQL 17.12 cluster with WAL I/O timing and `fdatasync`. A read-only observer sampled `pg_stat_activity` during each burst and queried `pg_blocking_pids` on sequence lock waits. Match a [sample](evidence/f3/amd64-stability-20261225/diagnostics/cycle-samples.json) only when the connection and query class agree and the entire sample, expanded by 184,317 ns on both ends, lies inside the corresponding [pgx and command intervals](evidence/f3/amd64-stability-20261225/diagnostics/cycle-backend.json). Each connection has a local number. The observer can miss or perturb short waits.

All 900 bursts completed. Across 7,200 writes, HTTP p99 was 37.194 ms and p99.9 was 79.148 ms. The 9,736 snapshots yielded 900 matched commit observations and 907 matched sequence observations, covering 1,550 distinct calls. A pair requires a matched sequence waiter and its reported blocker in a matched commit in the same snapshot. All matched sequence waits in these pairs were `Lock.transactionid`.

| Wait during the blocking commit | Observations | Distinct pairs | Bursts |
| --- | --- | --- | --- |
| `IO.WalSync` | 383 | 353 | 302 |
| `IO.WalWrite` | 6 | 6 | 6 |
| `LWLock.WALWrite` | 5 | 4 | 4 |
| `IO.WalInitWrite` | 25 | 1 | 1 |
| `IO.WalInitSync` | 5 | 1 | 1 |
| No wait reported | 2 | 2 | 2 |

The 426 observations cover 360 distinct pairs. One pair can appear in multiple rows. In burst 123, the fastest response took 71.241 ms, including 65.115 ms in commit. The next response took 72.960 ms, including 65.851 ms obtaining the sequence. The observer matched 25 WAL initialization write samples and 5 initialization sync samples to the same blocking commit and waiter. These counts establish overlap, without measuring the duration of each database wait.

Burst 40 contained the only request over 100 ms. Of the 100.584 ms, 79.100 ms preceded acquisition of a publication permit. Its own commit took 0.444 ms. Across this burst there were 6.066 ms of cumulative Go collection pauses and 29.310 ms of overlap with delayed wakes of the separate observer. These intervals can overlap. Across the full run 359 pairs in 307 bursts had a WAL wait on the blocking side. This identifies a way in which a slow commit can delay other writers. It does not explain every delay or assign a cause to a previous run.

<a id="sync"></a>

### WAL synchronization and the tail of the distribution

The [comparison](evidence/f3/amd64-stability-20261225/diagnostics/sync-trials.json) starts with the complete `fdatasync` observation above (A1, `sqlite` in the file). The comparison was designed during that run. Two fresh `open_datasync` instances (B1 and B2) preceded a final `fdatasync` instance (A2). All 4 used the same filesystem, [instrumented programs](evidence/f3/amd64-stability-20261225/diagnostics/cycle-backend-plan.json), SQLite control store, PostgreSQL 17.12 business store, Redis service configuration and timing checks. The earlier incomplete burst 80 remains separate. The order was fixed. Separate cache tests ran between A1 and B1. No other test load was scheduled during these runs.

Each burst contained 8 writes. Ranks are the actual HTTP observations in ascending order at the ceiling of each quantile times the number of requests. The last 2 columns count requests and bursts, respectively, at or above 100 ms. The report retains every timing and the detailed service samples for all bursts reaching 50 ms.

| Run | Exit | Writes | p50 (ms) | p95 (ms) | p99 (ms) | p99.9 (ms) | Max (ms) | Requests ≥100 | Bursts ≥100 |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| A1 | 0 | 7200 | 13.933 | 25.918 | 37.194 | 79.148 | 100.584 | 1 | 1 |
| B1 | 0 | 7200 | 14.798 | 30.679 | 51.384 | 413.046 | 572.235 | 31 | 5 |
| B2 | 0 | 7200 | 13.000 | 25.977 | 54.460 | 435.689 | 509.625 | 44 | 6 |
| A2 | 0 | 7200 | 14.526 | 27.962 | 45.763 | 92.734 | 108.289 | 5 | 1 |

The next counts are by burst, not by sample. A WAL observation needs a matching commit interval. A pair requires a matching sequence waiter and a blocking commit in the same sample. The final column also requires a WAL wait at that blocking commit. A match elsewhere in the burst need not be the slowest request.

| Run | Threshold (ms) | Requests | Bursts | With WAL | With a pair | Pair waiting on WAL |
| --- | --- | --- | --- | --- | --- | --- |
| A1 | 50 | 30 | 9 | 8 | 6 | 5 |
| A1 | 100 | 1 | 1 | 1 | 1 | 0 |
| B1 | 50 | 81 | 23 | 23 | 20 | 20 |
| B1 | 100 | 31 | 5 | 5 | 5 | 5 |
| B2 | 50 | 77 | 17 | 16 | 13 | 13 |
| B2 | 100 | 44 | 6 | 6 | 6 | 6 |
| A2 | 50 | 56 | 14 | 13 | 13 | 13 |
| A2 | 100 | 5 | 1 | 1 | 1 | 1 |

Before the periodic bursts each process ran 3 batches of 192 measured requests at each concurrency, after warm-up. CV is the population standard deviation divided by the mean. The p99 column shows the largest value across batches. The small sample per process limits what can be inferred about throughput.

| Run | Clients | Min/s | Median/s | Mean/s | CV (%) | Peak p99 (ms) |
| --- | --- | --- | --- | --- | --- | --- |
| A1 | 8 | 602.545 | 644.889 | 632.441 | 3.358 | 17.114 |
| A1 | 32 | 549.425 | 609.161 | 602.393 | 6.768 | 102.911 |
| B1 | 8 | 520.621 | 546.008 | 543.721 | 3.310 | 21.927 |
| B1 | 32 | 465.133 | 519.735 | 508.744 | 6.305 | 81.701 |
| B2 | 8 | 565.042 | 573.910 | 574.759 | 1.445 | 19.753 |
| B2 | 32 | 510.703 | 581.275 | 562.707 | 6.623 | 116.338 |
| A2 | 8 | 554.805 | 596.668 | 583.668 | 3.502 | 24.889 |
| A2 | 32 | 465.861 | 558.748 | 539.268 | 9.972 | 119.434 |

The PostgreSQL counters cover the entire observed run including the load before the periodic phase. All 4 kept `fsync`, `synchronous_commit` and `full_page_writes` on. With `open_datasync`, writes include synchronization. A zero count of separate syncs can therefore accompany durable writes. These totals cover a whole cluster, including background work.

| Run | WAL writes | Separate syncs | Write (ms) | Sync (ms) | Total (ms) | Timed checkpoints | Requested checkpoints |
| --- | --- | --- | --- | --- | --- | --- | --- |
| A1 | 43595 | 40734 | 876.552 | 18125.941 | 19002.493 | 6 | 1 |
| B1 | 43034 | 0 | 23709.074 | 0.000 | 23709.074 | 6 | 1 |
| B2 | 43138 | 0 | 22619.693 | 0.000 | 22619.693 | 6 | 1 |
| A2 | 43764 | 40747 | 984.901 | 20799.218 | 21784.119 | 6 | 1 |

B1 burst 405 illustrates how a wait can spread. The first response took 413.046 ms. Its commit took 406.134 ms and the second request took 406.814 ms to acquire its sequence. There were 203 matched snapshots of `IO.WalWrite` on the first commit with the second waiting for its transaction. The second request then spent 141.168 ms committing while a third spent 138.946 ms acquiring the sequence. The next pair matched 69 times. Of the final 572.235 ms response, 562.387 ms came before admission to publish, and its own commit took 0.645 ms. A low commit time for one request can coexist with a slow HTTP response.

This lock preserves the order of confirmed events. Leaving room for other work before taking SQL connections limits interference. It does not let later writes skip an earlier commit. The F3 checks keep the same admission widths and durability guarantees. No tuning setting is applied by the Host.

Across A1 and A2, 6 of 14,400 requests reached 100 ms in 2 bursts. B1 and B2 had 75 of 14,400 across 11 bursts. All 11 contained a matched sequence waiter and a blocking commit with a WAL wait. Both B runs had higher p99 and p99.9 and a lower 8-client median rate than either A run. Throughput CV was lower in both B runs at both concurrency levels. The 32-client rates overlap. The maximum and upper quantiles worsened despite the lower dispersion. Keep the original sync method. This comparison is local to this filesystem and workload.

<a id="segments"></a>

### When a burst crosses a WAL file boundary

A1 and B1 both had initialization waits in burst 123. In B1, the sixth commit in response order took 97.343 ms. The seventh response included 99.187 ms to acquire the sequence. B2 also had a slow burst 123, up to 322.383 ms. Its samples included WAL writes and no matched initialization wait. A burst number alone cannot identify a transition.

In the [segment experiment](evidence/f3/amd64-stability-20261225/diagnostics/segment-trials.json) 4 fresh clusters used `fdatasync` with WAL segment recycling enabled on the same Linux overlay filesystem. The [observer](evidence/f3/amd64-stability-20261225/diagnostics/segment-plan.json) added a query before and after each series of activity samples. It recorded the WAL insertion position and counted later segment files in the directory. The client binary and 30 minute workload from A1 were unchanged. Each new segment is 16 MiB. PostgreSQL 17.12 normally writes zeros when it creates a new segment. Only these isolated instances varied `wal_init_zero`.

| Trial | Write zeros | Exit | Writes | p95 (ms) | p99 (ms) | p99.9 (ms) | Max (ms) | Bursts ≥100 ms | Init samples |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| on1 | on | 0 | 7200 | 27.898 | 44.063 | 251.530 | 311.213 | 5 | 40 |
| off1 | off | 0 | 7200 | 31.896 | 66.146 | 404.466 | 986.812 | 9 | 0 |
| off2 | off | 0 | 7200 | 35.885 | 60.977 | 161.747 | 304.762 | 6 | 1 |
| on2 | on | 0 | 7200 | 34.055 | 61.174 | 185.222 | 212.562 | 3 | 30 |

The first observed file in each trial has number 0. A crossing requires different file numbers at the 2 observations. The table also includes any initialization sample matched to a sequence or commit call in the absence of a crossing. The last 2 columns count the matched samples of `WalInitWrite` and `WalInitSync`. A visible file ahead can already be available for reuse. Position and directory observations are separate, and WAL can also advance outside of client requests.

| Trial | Burst | Files | Files ahead | Peak commit (ms) | Peak HTTP (ms) | Init write | Init sync |
| --- | --- | --- | --- | --- | --- | --- | --- |
| on1 | 123 | 0 → 1 | 0 → 0 | 87.919 | 125.657 | 35 | 5 |
| on1 | 285 | 1 → 2 | 6 → 5 | 3.894 | 27.856 | 0 | 0 |
| on1 | 443 | 2 → 3 | 5 → 4 | 1.768 | 27.555 | 0 | 0 |
| on1 | 609 | 3 → 4 | 5 → 4 | 1.208 | 21.789 | 0 | 0 |
| on1 | 763 | 4 → 5 | 5 → 4 | 1.507 | 19.537 | 0 | 0 |
| off1 | 285 | 1 → 2 | 6 → 5 | 2.153 | 23.270 | 0 | 0 |
| off1 | 441 | 2 → 3 | 5 → 4 | 1.439 | 21.087 | 0 | 0 |
| off1 | 611 | 3 → 4 | 5 → 4 | 1.239 | 18.767 | 0 | 0 |
| off1 | 765 | 4 → 5 | 5 → 4 | 1.334 | 18.281 | 0 | 0 |
| off2 | 119 | 0 → 1 | 0 → 0 | 4.084 | 48.024 | 0 | 1 |
| off2 | 283 | 1 → 2 | 6 → 5 | 1.352 | 21.537 | 0 | 0 |
| off2 | 438 | 2 → 3 | 5 → 4 | 1.896 | 19.328 | 0 | 0 |
| off2 | 604 | 3 → 4 | 5 → 4 | 3.633 | 31.528 | 0 | 0 |
| off2 | 752 | 4 → 5 | 5 → 4 | 1.401 | 16.984 | 0 | 0 |
| off2 | 900 | 5 → 6 | 5 → 4 | 1.988 | 15.850 | 0 | 0 |
| on2 | 124 | 0 → 1 | 0 → 0 | 62.492 | 96.044 | 25 | 5 |
| on2 | 286 | 1 → 2 | 6 → 5 | 2.679 | 28.117 | 0 | 0 |
| on2 | 443 | 2 → 3 | 5 → 4 | 4.931 | 66.273 | 0 | 0 |
| on2 | 609 | 3 → 4 | 5 → 4 | 1.831 | 31.592 | 0 | 0 |
| on2 | 761 | 4 → 5 | 5 → 4 | 1.078 | 20.897 | 0 | 0 |

Initial batches, using the same measurements as the WAL sync comparison above

| Trial | Clients | Min/s | Median/s | Mean/s | CV (%) | Peak p99 (ms) |
| --- | --- | --- | --- | --- | --- | --- |
| on1 | 8 | 588.889 | 591.009 | 601.029 | 2.611 | 18.008 |
| on1 | 32 | 448.103 | 552.369 | 540.780 | 13.205 | 114.935 |
| off1 | 8 | 536.337 | 553.131 | 547.934 | 1.499 | 20.641 |
| off1 | 32 | 469.746 | 482.828 | 496.293 | 5.802 | 92.348 |
| off2 | 8 | 392.971 | 453.538 | 443.744 | 8.584 | 30.399 |
| off2 | 32 | 426.366 | 522.185 | 491.562 | 9.384 | 94.082 |
| on2 | 8 | 422.245 | 558.854 | 519.087 | 13.262 | 70.730 |
| on2 | 32 | 463.559 | 519.885 | 533.550 | 11.895 | 134.326 |

Of 21 changes of file number, 20 fell within an observed burst and 1 fell in the gap before burst 122 of `off1`. The first crossing in `on1` contained a commit of 87.919 ms with 40 initialization samples. That commit was last in response order. At burst 124 of `on2` the first commit took 62.492 ms. Its 30 initialization samples all matched the next request waiting for the transaction. That sequence call took 63.115 ms. In `off2` the first crossing had 1 initialization sync sample and no matched initialization write. Later crossings in all 4 trials had a file visible ahead and no matched initialization wait.

Among 28,800 HTTP writes, 109 took at least 100 ms. Only 1 of these requests fell in a burst with an observed crossing. All 23 slow bursts had a commit waiting on WAL. In 22 of those bursts the samples also linked a sequence waiter to a blocking commit waiting on WAL. In burst 465 of `off1` the first commit spent 292.245 ms in the driver and the fifth spent 503.884 ms. During that fifth commit, 214 samples linked `LWLock/WALWrite` to a waiting sequence operation. The latter took 502.124 ms. Several long intervals can occur in the same burst. The samples cannot determine which layer below PostgreSQL caused a given sync delay.

With initialization enabled, 44 of 14,400 writes reached 100 ms. With it disabled, 65 of 14,400 did. The 32-client initial batches had lower rate CV and lower peak p99 when prewriting was disabled. Their median rates overlapped and both 8-client medians were lower. On this filesystem, skipping zero writes can defer space allocation and cannot control ordinary WAL sync time. Keep the PostgreSQL defaults. The Host does not set `wal_init_zero`, change durability or preallocate database files. Use a separate test volume to assess deployment storage. For an isolated spike, inspect the commit and the blocked publisher together before treating their delays as independent costs.

### Rechecking the request and server clocks

To repeat this on an isolated Linux amd64 machine, start with `86c8014` and the [HTTP diagnostic](f3-stability.md). Use its [overlay helper](../tests/f3/compare_workspace.py), the substitutions and the probe in `cycle-plan.json`. Check each file against `overlay_sha256`. For the server variant review the two additional Go files and edits in `cycle-backend-plan.json`. Run `gofmt` on the probe. Use `go test -c -overlay=... -vet=off -buildvcs=false -trimpath -tags fons_web,fons_data,fons_recovery ./internal/workspace`. The observer is a separate `go build -buildvcs=false -trimpath` program. The SQL connection must point to a disposable cluster. Disable TCP, keep the private Unix socket in `$FONS_F3_REPORT/sock` and use the recorded settings.

With the F2 fixtures and service variables, set `FONS_F3_LIFECYCLE=1`, `FONS_F3_EXTENDED=1` and a new `FONS_F3_REPORT`. Launch the test from `internal/workspace` with `-test.run='^TestNativeLifecycle$/^sqlite$' -test.count=1 -test.timeout=42m -test.v` through `wake.observe`. Substitute `postgres` for the second configuration. For the database sample on SQLite + PG put the observer executable first, with the test program and flags as its arguments. Replace backend IDs with connection numbers before sharing. Results are sensitive to sampling and co-tenants. Run the following read-only calculation after [checking the index](f3-stability.md#results).

```bash
python3 -B - "$evidence" <<'PY'
from collections import Counter
import hashlib, json, math, sys
from pathlib import Path
folder = Path(sys.argv[1]) / "diagnostics"
load = lambda name: json.loads((folder / (name + ".json")).read_bytes())
source = load("../index")["candidate"]
for name in ["sqlite", "postgres", "backend"]:
    report = load("cycle-" + name)
    prefix = "cycle-backend" if name == "backend" else "cycle"
    assert report["commit"] == source and report["controller"]["exit"] == 0
    plan = (folder / (prefix + "-plan.json")).read_bytes()
    assert report["plan_sha256"] == hashlib.sha256(plan).hexdigest()
    assert len(report["groups"]) == report["client"]["cycles"] == 900
    times = []
    for group, rows in report["groups"]:
        us = [r[int(name != "backend")] for r in rows]
        assert us == sorted(us) and us[0] > 0 and len(us) == 8
        times.extend(us)
    times.sort()
    print(name, "p99/max us", times[math.ceil(.99*len(times))-1], times[-1])
obs = load("cycle-samples")
assert obs["commit"] == source and obs["plan_sha256"] == report["plan_sha256"]
clock = report["controller"]["clock"]
guard = clock["bracket_ns"] + clock["drift_ns"] + 1
hits = Counter()
pairs = Counter()
for (_, rows), series in zip(report["groups"], obs["groups"], strict=True):
    for a, b, points in series:
        matches = {}
        for key, kind, cat, wait, blockers in points:
            for _, _, seq, end, conn, s, sa, sb, t, ta, tb in rows:
                if key != conn or kind not in ("sequence", "commit"):
                    continue
                l, r = (sa, min(s+seq, sb)) if kind == "sequence" else (ta, min(t+end, tb))
                if l <= a-guard and b+guard <= r:
                    assert key not in matches
                    hits[kind, cat, wait] += 1
                    matches[key] = (kind, cat, wait, blockers)
        for kind, cat, wait, blockers in matches.values():
            for other in blockers:
                if other in matches and matches[other][0] == "commit":
                    pairs[matches[other][1:3], (cat, wait)] += 1
print("matched observations", hits, "commit blockers", pairs)
PY
```

```bash
python3 -B - "$evidence" <<'PY'
import hashlib, json, math, statistics, sys
from pathlib import Path
folder = Path(sys.argv[1]) / 'diagnostics'
summary = json.loads((folder / 'sync-trials.json').read_bytes())
spec = (folder / 'cycle-backend-plan.json').read_bytes()
assert summary['plan_sha256'] == hashlib.sha256(spec).hexdigest()
assert summary['order'] == ['fdatasync','open_datasync','open_datasync','fdatasync']
for expected, run in zip(summary['order'], summary['attempts'], strict=True):
    assert run['config']['wal_sync_method'] == expected
    assert all(run['config'][k] == 'on' for k in ['fsync','synchronous_commit','full_page_writes'])
    groups = run['groups_us']
    us = sorted(x for g in groups for x in g)
    assert len(us) == 8*run['client_groups'] and us[0] > 0
    assert set(run['details']) == {str(i) for i,g in enumerate(groups,1) if max(g) >= 50000}
    print(run['attempt'], expected, 'exit', run['exit'], 'n', len(us),
          'us', [us[math.ceil(p*len(us))-1] for p in (.99,.999,1)],
          'groups >=100 ms', sum(max(g)>=100000 for g in groups))
    for n in (8,32):
        rates = [s['throughput_rps'] for s in run['client']['load'] if s['concurrency']==n]
        assert len(rates)==3
        print(n, min(rates), statistics.median(rates),
              100*statistics.pstdev(rates)/statistics.mean(rates))
PY
```

```bash
python3 -B - "$evidence" <<'PY'
import hashlib, json, math, sys
from pathlib import Path
d = Path(sys.argv[1]) / 'diagnostics'
read = lambda name: json.loads((d / name).read_bytes())
sha = lambda name: hashlib.sha256((d / name).read_bytes()).hexdigest()
data, spec = read('segment-trials.json'), read('segment-plan.json')
assert data['plan_sha256'] == sha('segment-plan.json')
assert spec['original_plan_sha256'] == sha('cycle-backend-plan.json')
old = read('cycle-backend-plan.json')
assert spec['binaries']['test'] == old['binaries']['test']
assert spec['overlay_sha256'] == old['overlay_sha256']
assert data['order'] == ['on','off','off','on']
for setting, row in zip(data['order'], data['attempts'], strict=True):
    c = row['config']
    assert c['wal_init_zero'] == setting and c['wal_segment_size']=='16MB'
    assert c['wal_sync_method']=='fdatasync'
    assert all(c[k]=='on' for k in ('fsync','synchronous_commit','full_page_writes','wal_recycle'))
    us = sorted(v for g in row['groups_us'] for v in g)
    print(row['attempt'], 'exit', row['exit'], len(us), 'p99 us', us[math.ceil(.99*len(us))-1])
    previous = 0
    for num, (edge, group) in enumerate(zip(row['edges'],row['groups_us'],strict=True), 1):
        start, duration, left, right = edge
        assert left[0] < left[1] < right[0] < right[1] and 0 < left[2] <= right[2]
        a,b = [(p[2]-1)//16777216 for p in (left,right)]
        if previous != a:
            print('between bursts', num-1, num, previous, a)
        if a != b:
            assert str(num) in row['details']
            print('burst', num, 'files', a, b, 'ahead', left[3], right[3], 'max us', max(group))
        previous = b
PY
```

### Keeping publication out of the connection pool queue

The [early traces](evidence/f3/amd64-stability-20261225/diagnostics/workspace-probes.json) found unrelated operation IDs serialized in a single hash bucket. The current guard uses the full operation digest, releases it on return and admits at most 128 different operations. A slow command still excludes a duplicate with the same ID. Under contention for the next ordered event, writers can also occupy all database connections while waiting for one row.

After isolating operation IDs, the [2-writer trial](evidence/f3/amd64-stability-20261225/diagnostics/publisher-trial.json) limited the number of simultaneous publishers. With 32 clients the worst process p99 for assigning a stream sequence fell from 80.54 to 4.50 ms on PG and from 53.09 to 4.54 ms with SQLite control. Waiting for a permit reached 52.07 and 54.41 ms respectively. The next [admission trial](evidence/f3/amd64-stability-20261225/diagnostics/admission-trial.json) made writers wait for a permit before taking a regular execution slot. Regular admission p99 fell from 20.50 to 3.43 ms and from 19.86 to 1.67 ms. A different operation can use the free slot. Blocked publishers share the existing 32 queue places. No queue was added.

A [comparison with 3 publishers](evidence/f3/amd64-stability-20261225/diagnostics/width32-trial.json) on `1478e69` used 24 measured batches for each limit and profile. With 3 publishers, PG median throughput rose from 456 to 486/s, but the minimum fell from 384 to 311/s and the worst p99 rose from 108.27 to 159.23 ms. With SQLite control, the worst p99 fell from 117.09 to 101.26 ms, the median rate fell from 583 to 558/s and the minimum fell from 481 to 478/s. Both profiles became more variable. We kept [2 permits](notes/implemented/architecture/2026-12-24-publisher-admission.md).

The [event trial](evidence/f3/amd64-stability-20261225/diagnostics/turn-trial.json) let a full successful turn continue after checking all ready sources. It also combined delivery and watermark updates and streamlined receipt checks. Each of 8 processes confirmed 12,016 effects. PG mean total time fell from 65.62 to 57.99 seconds and the mixed total from 47.08 to 36.01 seconds. PG median single-client throughput fell from 164 to 152/s. With 8 clients, mixed median throughput fell from 537 to 489/s. This experiment measures the [combined changes](notes/implemented/architecture/2026-12-24-event-turns.md).

There was also a first-use cost for PostgreSQL. In the [plan test](notes/implemented/architecture/2026-12-24-postgres-first-plans.md), a missing receipt visited 2,478 blocks at 12,016 rows. Sampling fixed key columns after 128 receipts reduced later visits to 3 blocks. A writer may pay for this once before starting its own fenced business transaction. It skips tables with statistics or heaps over 16 MiB. The transaction for statistics has a 200 ms context and a 20 ms local lock timeout.

<a id="keeper"></a>

## The PostgreSQL lock session

An [intermediate comparison](evidence/f3/amd64-stability-20261225/diagnostics/7bfc51f-paired-http.json) and [repeat](evidence/f3/amd64-stability-20261225/diagnostics/7bfc51f-paired-http-repeat.json) on `7bfc51f` improved the 32-client worst p99 on PostgreSQL from 217.10 to 109.29 ms. Its rate CV increased from 7.70% to 12.55%. In the [longer run](evidence/f3/amd64-stability-20261225/diagnostics/7bfc51f-http-repetitions.json) at 8 clients, rate CV rose from 9.91% to 14.24% and the worst p99 from 71.83 to 156.74 ms. The latter request in `c8-r14` spent 135.006 ms in ownership verification. This includes the queue for the dedicated connection. There was no separate query clock in that run.

In the [isolated probe trial](evidence/f3/amd64-stability-20261225/diagnostics/keeper-trial.json) the two builds each completed 85,696 writes. Each side includes 4 independent processes. Entries count all verification calls, including background work. Only checks issued after a caller entered can satisfy that call. Shared counts are entries less executed queries. Wait time is per entry. Query time is per execution. Total elapsed time includes prefill and the final drain.

| Probe | Entries | Queries | Shared | Mean wait ms | Mean query ms | Mean drain s | Mean total s |
| --- | --- | --- | --- | --- | --- | --- | --- |
| Direct | 791537 | 608210 | 183327 | 0.200 | 0.305 | 46.49 | 94.20 |
| Prepared | 789905 | 654465 | 135440 | 0.120 | 0.207 | 40.25 | 84.53 |

The prepared form executed 46,255 additional queries. Total query time fell from 185.32 to 135.41 seconds. The following comparison covers 12 measured batches per build with a single client and 96 each with 8 or 32 clients. Timings include the test instrumentation.

| Clients | Minimum/s | p10/s | Median/s | Rate CV % | Median p99 ms | Worst p99 ms | p99 ≥ 100 ms |
| --- | --- | --- | --- | --- | --- | --- | --- |
| 1 | 149.49 → 165.92 | 155.66 → 181.52 | 169.81 → 198.74 | 5.09 → 6.52 | 11.40 → 10.48 | 16.62 → 31.79 | 0 → 0 |
| 8 | 377.38 → 429.80 | 446.76 → 488.88 | 506.13 → 534.40 | 7.25 → 6.68 | 22.96 → 22.04 | 72.46 → 52.69 | 0 → 0 |
| 32 | 358.85 → 425.90 | 456.19 → 490.67 | 506.40 → 532.41 | 7.43 → 5.58 | 77.99 → 73.59 | 204.93 → 122.31 | 9 → 3 |

The prepared form improved the minimum and median rates at all 3 concurrency levels. Its 32-client worst p99 of 122.31 ms included 113.70 ms waiting to publish. With a single client the worst p99 and rate variation increased. Of the 31.79 ms sample, transaction start took 10.63 ms and the lock checks took 0.38 ms. The results support reducing repeated planning. They do not establish the cause of the earlier slow probe. The application still reads the current lock on every probe.

<a id="cache"></a>

## Optional Redis cache

An earlier long comparison on `1573e9a` exposed a 362.002 ms PostgreSQL p99. The same request spent 200.378 ms in post-commit cache work. Its [ranked samples](evidence/f3/amd64-stability-20261225/diagnostics/1573e9a-http-repetitions.json) prompted three isolated changes. Each table compares 6 batches per build with a single client and 48 each at 8 and 32 clients. The minimum and lower decile report completed batches. The coefficient of variation uses the population standard deviation divided by the mean. Smaller percentages indicate less dispersion.

**Bound the wait and skip concurrent reloads.** The [first experiment](evidence/f3/amd64-stability-20261225/diagnostics/cache-trial.json) replaces four files in `1573e9a` with those from `13ab02c`. It reduces authoritative cache reloads from 8,192 to 768–769 per process. A separate [Redis pause test](evidence/f3/amd64-stability-20261225/diagnostics/cache-pause.json) acknowledged a 2,000 ms pause on a private instance before timing a hot update. All 4 earlier commands exceeded the local 150 ms limit at 213.59–236.36 ms. All 4 changed commands completed in 34.36–38.17 ms. The 25 ms context bounds optional work after SQL. It cannot guarantee elapsed wall time.

| SQL | Clients | Minimum/s | p10/s | Median/s | Rate CV % | Worst p99 ms |
| --- | --- | --- | --- | --- | --- | --- |
| PG | 1 | 161.89 → 126.51 | 161.89 → 126.51 | 167.15 → 139.66 | 3.38 → 6.08 | 16.36 → 20.40 |
| PG | 8 | 330.68 → 398.26 | 374.01 → 421.04 | 443.98 → 475.46 | 9.57 → 6.49 | 72.64 → 56.72 |
| PG | 32 | 292.13 → 407.58 | 370.93 → 438.08 | 464.99 → 479.21 | 10.95 → 5.46 | 175.22 → 136.40 |
| SQLite + PG | 1 | 242.62 → 178.13 | 242.62 → 178.13 | 256.37 → 198.29 | 2.94 → 11.18 | 11.12 → 32.68 |
| SQLite + PG | 8 | 499.42 → 458.55 | 540.01 → 494.15 | 606.11 → 564.13 | 6.82 → 9.48 | 35.50 → 51.19 |
| SQLite + PG | 32 | 328.34 → 375.20 | 430.23 → 445.22 | 572.85 → 533.25 | 13.55 → 11.47 | 135.54 → 115.32 |

**Limit speculative warming.** At one client, every one of the 672 writes triggered a source reload after the first change. The [second experiment](evidence/f3/amd64-stability-20261225/diagnostics/cache-demand.json) compares `13ab02c` with two files from `e29e945`. Each changed process tried only 1 reload. A display can request a new fill and allow one more speculative attempt. In process 8 with SQLite control, [round 19 at 32 clients](evidence/f3/amd64-stability-20261225/diagnostics/cache-demand-failure.json) stopped the run. All 192 requests succeeded but p95 was 1,186.530 ms against 1,000 ms. That batch processed 129.84 writes/s. The same process was repeated from the same inputs. Round 19 then reached 557.82/s at p95 66.316 ms. The table includes the completed retry. No clock trace exists for the failed batch.

| SQL | Clients | Minimum/s | p10/s | Median/s | Rate CV % | Worst p99 ms |
| --- | --- | --- | --- | --- | --- | --- |
| PG | 1 | 135.10 → 120.96 | 135.10 → 120.96 | 141.09 → 165.27 | 4.58 → 12.69 | 29.02 → 22.67 |
| PG | 8 | 375.95 → 369.17 | 439.47 → 408.57 | 488.21 → 486.75 | 6.75 → 10.07 | 162.13 → 47.33 |
| PG | 32 | 406.51 → 349.26 | 424.62 → 424.14 | 459.32 → 484.28 | 5.10 → 10.56 | 117.69 → 204.76 |
| SQLite + PG | 1 | 192.21 → 222.64 | 192.21 → 222.64 | 207.41 → 241.11 | 6.23 → 3.95 | 16.73 → 11.10 |
| SQLite + PG | 8 | 346.27 → 408.79 | 427.13 → 474.71 | 524.33 → 539.17 | 10.90 → 6.86 | 127.40 → 106.89 |
| SQLite + PG | 32 | 418.84 → 481.19 | 445.89 → 506.68 | 516.44 → 542.47 | 8.27 → 4.90 | 125.49 → 88.65 |

**Skip redundant initial updates.** The [third experiment](evidence/f3/amd64-stability-20261225/diagnostics/cache-first.json) replaces only `internal/workspace/cache.go` in `e29e945` with the version from `ca8c7b4`. All writes in this workload create new records. Each changed process skipped 21,423 ineffective scripts and ran one reserve and refill pair. Updates to revision 2 or higher and all explicit display misses remain covered by separate tests. Both 32-client tails improved. In the mixed profile the 8-client tail worsened and the concurrent rates in both profiles became more variable.

| SQL | Clients | Minimum/s | p10/s | Median/s | Rate CV % | Worst p99 ms |
| --- | --- | --- | --- | --- | --- | --- |
| PG | 1 | 122.58 → 162.35 | 122.58 → 162.35 | 150.23 → 181.76 | 10.70 → 10.14 | 31.72 → 16.75 |
| PG | 8 | 361.19 → 350.29 | 395.29 → 432.09 | 445.42 → 534.50 | 8.45 → 12.55 | 90.70 → 60.19 |
| PG | 32 | 363.27 → 392.11 | 412.22 → 473.56 | 454.23 → 552.31 | 6.78 → 9.22 | 135.36 → 120.21 |
| SQLite + PG | 1 | 227.54 → 243.71 | 227.54 → 243.71 | 243.35 → 255.72 | 6.63 → 3.52 | 13.35 → 10.53 |
| SQLite + PG | 8 | 424.58 → 398.69 | 486.02 → 459.78 | 530.40 → 535.35 | 7.72 → 9.74 | 45.36 → 58.65 |
| SQLite + PG | 32 | 405.19 → 427.29 | 467.83 → 464.08 | 525.69 → 524.57 | 7.14 → 8.04 | 121.64 → 95.67 |

A wake-up gap of 202.48 ms in process 5 overlapped a 263.22 ms command during seeding. In process 1, a 57.51 ms publisher hold at 32 clients overlapped both a 52.63 ms commit and a 52.75 ms sequence query, without a corresponding observer gap. The probe recorded no CPU throttle interval in the 8 workload windows. The [broader counters](evidence/f3/amd64-stability-20261225/diagnostics/bounds_first.json) include compilation and record throttle events outside those windows.

### A cache reservation interrupted after commit

The [combined race run on `210a388`](evidence/f3/amd64-stability-20261225/diagnostics/210a388-race-failure.json) expected 2 Redis scripts but observed 1 after an uncontended SQLite write. In 35 repeats, 2 failed. A separate observed run reached the 25 ms context deadline but passed. There is no per-request trace for the original failures. When an early test revision failed on a cache miss it received the correct SQL revision 2. This distinction matters to a caller. An acknowledged command has a durable receipt, but its next display can require SQL.

The [revised checks](../internal/workspace/cache_startup_linux_test.go) count scripts on completed projections independently of the optional deadline. A real interrupted Redis reservation stays invisible to readers. Both owners must return the current SQL value on a miss, serve the next read from cache and preserve the original receipt even when the initiating operation was older. The [control runs](evidence/f3/amd64-stability-20261225/diagnostics/projection-checks.json) include 100 rounds under the race detector and a test overlay that held post-commit loaders until the real deadline. It forced 68 interruptions. Of these, 44 included full display and replay checks. Both owners rejected added scripts on cold keys and missing warm-ups. The production paths and all timing budgets stayed fixed.

<a id="publication"></a>

## Time spent holding the ordered stream

The [publication trial](evidence/f3/amd64-stability-20261225/diagnostics/publication-trial.json) starts from `ca8c7b4` on both sides. It swaps the workspace record, event and Web-only adapter files in the candidate. Before the change, a successful allocation preceded the receipt insert. In the changed trial the receipt was inserted first, still in the same transaction. The test recorded actual order on all 21,424 writes in each process. It checked oversized requests separately. Each successful update still uses one gap-free stream allocation, one fanout and one command receipt.

These are arithmetic means across both orders. Each time column covers 1,344 commands with a single client and 10,752 each at 8 and 32 clients. They include warm-ups. Queue time is the publisher wait before a slot becomes available. The interval through the commit reply starts after the sequence scan and includes the time to start commit. The columns overlap.

| SQL | Clients | Allocation to commit start, ms | Through reply, ms | Sequence wait, ms | Publisher hold, ms | Queue, ms |
| --- | --- | --- | --- | --- | --- | --- |
| PG | 1 | 0.813 → 0.415 | 1.487 → 0.996 | 0.133 → 0.143 | 2.618 → 2.502 | 0.000 → 0.000 |
| PG | 8 | 1.079 → 0.530 | 1.840 → 1.305 | 0.767 → 0.517 | 4.085 → 3.836 | 7.901 → 7.167 |
| PG | 32 | 1.023 → 0.502 | 1.716 → 1.214 | 0.688 → 0.461 | 3.826 → 3.611 | 48.184 → 45.145 |
| SQLite + PG | 1 | 0.800 → 0.393 | 1.432 → 0.998 | 0.121 → 0.132 | 2.135 → 2.092 | 0.000 → 0.000 |
| SQLite + PG | 8 | 1.001 → 0.463 | 1.690 → 1.131 | 0.917 → 0.494 | 3.567 → 3.050 | 8.826 → 7.306 |
| SQLite + PG | 32 | 1.013 → 0.471 | 1.714 → 1.158 | 0.932 → 0.512 | 3.643 → 3.131 | 46.690 → 39.796 |

HTTP rates and percentiles below use only measured batches. At 32 clients, the lowest observed rates increased and the rate variation fell for both profiles. The longer commit outlier at 8 clients remains visible in the PostgreSQL result.

| SQL | Clients | Minimum/s | p10/s | Median/s | Rate CV % | Worst p99 ms |
| --- | --- | --- | --- | --- | --- | --- |
| PG | 1 | 158.32 → 167.91 | 158.32 → 167.91 | 167.00 → 175.00 | 4.63 → 3.79 | 38.25 → 16.07 |
| PG | 8 | 383.93 → 362.37 | 403.22 → 452.24 | 476.34 → 517.05 | 8.60 → 8.53 | 83.36 → 168.39 |
| PG | 32 | 402.31 → 462.06 | 446.86 → 477.74 | 485.77 → 507.21 | 6.54 → 4.89 | 130.32 → 86.53 |
| SQLite + PG | 1 | 239.48 → 231.65 | 239.48 → 231.65 | 264.56 → 267.52 | 4.87 → 6.79 | 17.72 → 11.57 |
| SQLite + PG | 8 | 408.47 → 527.62 | 469.40 → 582.77 | 543.71 → 637.92 | 8.54 → 6.10 | 72.81 → 37.60 |
| SQLite + PG | 32 | 350.77 → 435.56 | 464.42 → 540.12 | 531.61 → 619.60 | 9.18 → 8.36 | 131.87 → 113.64 |

In process 2, PostgreSQL `c8-r7` had a 168.391 ms p99. The same request waited 160.151 ms for a publishing permit and spent 0.039 ms on cache. During a 156.799 ms permit hold in this phase the observer saw two long commands allocating a sequence, long commit replies, and intervals with 36, 20 and 79 ms of accumulated device write time. No observer gap or CPU throttle coincided with that hold. A different 133.56 ms hold in the seed phase overlapped a wake-up gap. Retain the slow samples when estimating headroom for synchronous storage.

The [publication test](../internal/workspace/record_publication_test.go) exercises full capacity, rollback and retry with the same operation. The [blocked writer test](../internal/workspace/interrupt_publisher_test.go) takes the actual stream row lock in a private PostgreSQL database and checks both waiting sessions. Cancelling both requests and terminating just those two sessions are separate cases. Independent reads still see only the prior operation, all permits return and retrying the original IDs produces one confirmed delivery each.

<a id="standalone"></a>

## Alternating the original binaries

In an earlier round the PostgreSQL local 8-client worst p99 rose from 124.38 to 141.52 ms in two native runs at different times. In a [separate comparison](evidence/f3/amd64-stability-20261225/diagnostics/standalone.json) we alternated the original executables from `b9aefc4` and [`210a388`](evidence/f3/amd64-stability-20261225/diagnostics/210a388-f2.json). The latter also match `7bfc51f` byte for byte. Run the [F2 fixed load](../tests/f2/smoke_test.go) without a Go overlay. Set `FONS_F2_WEB_BIN`, `FONS_F2_DATA_BIN` and `FONS_F2_FULL_BIN` to the corresponding executable set and use a fresh `FONS_F2_REPORT` directory per step. Use the F2 test environment, the recorded `command` and `order` and new test services. The two revisions use identical F2 test files and budget. Each of 40 profile runs verified 2,016 writes, including warm-up. All 80,640 writes succeeded.

Each entry compares 12 measured batches on each side. Rate is successful writes per second. CV is the population standard deviation of that rate divided by its mean, expressed as a percentage. The last columns compare the median and maximum of the batch p99 values. Every data profile uses PostgreSQL business data, Redis cache and Redis facts. The profile prefix identifies the control database. The Web-only profile uses SQLite without the extra services.

| Profile | Clients | Minimum/s | Median/s | Rate CV % | Median p99 ms | Worst p99 ms |
| --- | --- | --- | --- | --- | --- | --- |
| `web` | 8 | 910.40 → 924.09 | 976.67 → 1036.34 | 3.26 → 7.00 | 14.69 → 11.42 | 19.12 → 23.20 |
| `web` | 32 | 757.78 → 759.68 | 926.80 → 908.49 | 9.21 → 8.87 | 65.14 → 45.08 | 105.91 → 92.27 |
| `sqlite-local` | 8 | 240.12 → 497.69 | 292.32 → 595.25 | 6.13 → 12.57 | 87.18 → 22.16 | 127.61 → 66.21 |
| `sqlite-local` | 32 | 249.86 → 528.76 | 275.79 → 602.85 | 6.13 → 8.71 | 257.04 → 64.24 | 422.54 → 73.37 |
| `postgres-local` | 8 | 280.97 → 441.52 | 377.32 → 516.91 | 12.73 → 7.74 | 44.64 → 22.33 | 84.27 → 66.92 |
| `postgres-local` | 32 | 250.64 → 460.40 | 390.98 → 516.28 | 17.99 → 7.58 | 169.76 → 74.15 | 278.33 → 82.37 |
| `sqlite-web` | 8 | 270.44 → 526.50 | 288.08 → 558.39 | 7.57 → 6.73 | 80.88 → 20.65 | 110.21 → 62.77 |
| `sqlite-web` | 32 | 265.21 → 460.90 | 289.41 → 604.53 | 5.99 → 10.13 | 245.02 → 64.65 | 318.74 → 88.93 |
| `postgres-web` | 8 | 218.97 → 412.58 | 291.74 → 483.14 | 14.30 → 5.98 | 63.09 → 24.17 | 128.82 → 51.35 |
| `postgres-web` | 32 | 220.12 → 438.74 | 258.33 → 484.21 | 18.17 → 4.40 | 244.63 → 80.98 | 311.21 → 124.84 |

The early 8-client regression did not repeat across the full set. Both PostgreSQL profiles showed lower relative variation and a lower worst p99 at 8 and 32 clients. With SQLite control the 32-client minimum more than doubled on the local interface and rose by 74% on the Web interface, while relative variation increased. Web-only median throughput slipped by 2.0% at 32 clients. These samples cover the fixed command mix on one machine.

<a id="stalls"></a>

## Two F2 outliers

The [native run on `7bfc51f`](evidence/f3/amd64-stability-20261225/diagnostics/7bfc51f-f2.json) recorded p99 of 192.54 ms at 8 clients on local PostgreSQL and 120.18 ms on Web alone. We separately repeated those 2 profiles with the exact Host binaries of `b9aefc4` and `7bfc51f`. The [client check](evidence/f3/amd64-stability-20261225/diagnostics/standalone-client-check.json) verified 8,064 writes. The [24 alternating runs](evidence/f3/amd64-stability-20261225/diagnostics/standalone-tail.json) then verified 96,768 more. Each cell covers 36 measured batches per side. Rates and percentiles use the same definitions as the preceding table.

| F2 | Clients | Minimum/s | Median/s | Rate CV % | Median p99 ms | Worst p99 ms | Batches with p99 ≥ 100 ms |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `web` | 1 | 356.00 → 334.59 | 507.89 → 512.98 | 11.06 → 12.64 | 4.70 → 5.08 | 21.49 → 27.41 | 0 → 0 |
| `web` | 8 | 656.81 → 665.34 | 945.14 → 941.31 | 10.71 → 9.76 | 14.28 → 13.43 | 48.51 → 68.52 | 0 → 0 |
| `web` | 32 | 580.71 → 450.57 | 910.20 → 897.37 | 12.36 → 15.85 | 66.35 → 47.27 | 133.90 → 164.79 | 6 → 2 |
| `postgres-local` | 1 | 84.58 → 116.99 | 140.54 → 189.99 | 10.87 → 10.78 | 14.04 → 10.25 | 95.81 → 50.40 | 0 → 0 |
| `postgres-local` | 8 | 56.47 → 346.96 | 285.60 → 473.39 | 22.86 → 10.00 | 69.68 → 25.60 | 2813.81 → 72.08 | 4 → 0 |
| `postgres-local` | 32 | 196.79 → 366.49 | 257.55 → 478.43 | 22.38 → 6.45 | 268.85 → 79.02 | 415.50 → 109.81 | 36 → 3 |

The `overlay` values describe the extra timing in the pinned F2 client. For reproduction review the changes, then supply the local instrumented file via Go `-overlay`. Keep the recorded command and order and use the [independent observer](../tests/f3/wake.py) with the same device. The client timestamps request start and end and the call to `rpc` or `request`. The largest monotonic clock bracket was 170 ns. Client timing can affect the workload. For each of the 51 batches where p99 reached 100 ms, at least 99.5% of that request was inside the transport call. The call includes Host work. None of those requests overlapped CPU throttling. Neither observer gaps nor busy device samples alone covered half of any of these requests.

In run 15 the older PostgreSQL executable had 9 requests of at least 1 second in `c8-r1`. Its 2,813.81 ms p99 included 342.35 ms overlapping high cumulative disk times. In run 11 Web alone on `7bfc51f` took 164.79 ms at p99 for `c32-r2`, overlapping 33.96 ms of late wake-ups and 9.22 ms of device samples. The 8-client PostgreSQL spikes did not recur in the new executable during this trial. The Web-only lower tail of throughput remained uneven. These are shared-machine observations with unassigned time.

### Earlier admission on Web alone

The [Web-only experiment](evidence/f3/amd64-stability-20261225/diagnostics/web-writer-trial.json) compared `7bfc51f` with a temporary `fons_web` build using a single `WithWriteLimit` permit on its SQLite domain before normal admission. SQLite itself already allows one writer. Use the Web profile and client observer above with the recorded order. Across 24 processes, 48,384 writes succeeded. At 8 clients the change reduced the worst p99 from 73.45 to 62.17 ms. At 32 clients the rate CV rose from 8.12% to 10.18%, the minimum fell from 674.48 to 637.70/s and the worst p99 rose from 91.71 to 121.75 ms. Competing for the 32 waiting slots earlier could also reject a burst sooner. We kept the existing path.

<a id="new-http"></a>

## Linux comparisons at `6d5ddb2`

Each arrow compares `3c13bcc` with `6d5ddb2` in the same experiment. In the [first standard run](evidence/f3/amd64-recovery-20261226/diagnostics/paired-http.json) and its [repeat](evidence/f3/amd64-recovery-20261226/diagnostics/paired-http-repeat.json), 16 processes each verified 12,016 effects. In the [longer comparison](evidence/f3/amd64-recovery-20261226/diagnostics/http-repetitions.json), 8 more processes each verified 21,424. Both use an instrumented build. PG uses PostgreSQL for both stores. SQLite + PG uses SQLite for control and PostgreSQL for business data. Compare both with the earlier [HTTP timings](#http) and [longer series](#series) on their respective revisions.

Each measured batch contains 192 requests. Rates are successful writes per second. CV is the population standard deviation of batch rates divided by their mean. Each p99 describes one batch. All rows exclude warm-ups.

| Run | SQL | Clients | Batches per build | Min/s | Median/s | Rate CV % | Median p99 ms | Max p99 ms |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| Standard | PG | 1 | 12 | 129.55 → 201.53 | 158.95 → 214.67 | 10.69 → 5.09 | 10.23 → 8.36 | 36.83 → 12.29 |
| Standard | PG | 8 | 12 | 391.52 → 549.40 | 427.41 → 604.30 | 6.36 → 5.37 | 32.87 → 21.94 | 43.00 → 35.86 |
| Standard | PG | 32 | 12 | 348.15 → 493.35 | 420.05 → 594.99 | 7.93 → 7.91 | 140.86 → 63.04 | 181.94 → 84.27 |
| Standard | SQLite + PG | 1 | 12 | 203.83 → 245.67 | 232.35 → 275.40 | 12.25 → 5.85 | 7.34 → 7.55 | 10.29 → 15.06 |
| Standard | SQLite + PG | 8 | 12 | 423.20 → 546.53 | 495.96 → 670.74 | 6.44 → 9.65 | 49.09 → 17.88 | 61.68 → 27.03 |
| Standard | SQLite + PG | 32 | 12 | 458.26 → 530.38 | 525.82 → 646.04 | 6.67 → 9.95 | 132.55 → 62.31 | 167.04 → 75.27 |
| Longer | PG | 1 | 6 | 135.68 → 145.43 | 159.32 → 204.69 | 10.31 → 17.35 | 11.40 → 9.45 | 15.13 → 39.95 |
| Longer | PG | 8 | 48 | 225.83 → 269.66 | 388.52 → 552.44 | 10.32 → 11.14 | 42.17 → 21.13 | 79.64 → 375.03 |
| Longer | PG | 32 | 48 | 321.21 → 397.85 | 420.57 → 546.06 | 8.45 → 9.95 | 146.87 → 72.36 | 216.48 → 138.22 |
| Longer | SQLite + PG | 1 | 6 | 188.55 → 219.12 | 196.59 → 244.66 | 3.58 → 8.46 | 11.23 → 9.48 | 13.23 → 10.21 |
| Longer | SQLite + PG | 8 | 48 | 259.29 → 499.66 | 399.12 → 591.71 | 14.13 → 8.03 | 62.01 → 21.81 | 103.92 → 50.18 |
| Longer | SQLite + PG | 32 | 48 | 357.35 → 527.63 | 434.64 → 590.04 | 6.17 → 6.58 | 165.53 → 68.38 | 250.38 → 83.06 |

At 32 clients, both comparisons raised median and minimum throughput and reduced the median and maximum batch p99 for both profiles. In the longer run the PG rate CV rose from 8.45% to 9.95% and the SQLite + PG CV rose from 6.17% to 6.58%. At 8 clients on PG, median p99 fell from 42.17 to 21.13 ms, yet the maximum climbed from 79.64 to 375.03 ms. A faster median does not establish a lower worst case.

For each concurrent workload these are timings in milliseconds for the request at the highest batch p99 on `6d5ddb2`. Intervals can overlap. Elapsed time includes scheduling. A long SQL call alone cannot distinguish lock, network and storage delays.

| Run | SQL | Clients | HTTP | Invoke | Cache | Admission | Publish wait | Sequence | Commit |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| Standard | PG | 8 | 35.86 | 30.16 | 0.05 | <0.01 | 22.99 | 0.60 | 0.76 |
| Standard | PG | 32 | 84.27 | 68.20 | 0.03 | <0.01 | 62.09 | 0.07 | 0.35 |
| Standard | SQLite + PG | 8 | 27.03 | 25.71 | 0.03 | <0.01 | 13.83 | 0.11 | 6.08 |
| Standard | SQLite + PG | 32 | 75.27 | 51.57 | 0.04 | <0.01 | 47.27 | 0.26 | 0.37 |
| Longer | PG | 8 | 375.03 | 373.73 | 0.12 | <0.01 | 367.69 | 0.24 | 0.53 |
| Longer | PG | 32 | 138.22 | 136.35 | 0.11 | <0.01 | 124.16 | 1.97 | 1.05 |
| Longer | SQLite + PG | 8 | 50.18 | 49.49 | 0.09 | <0.01 | 44.95 | 1.61 | 0.40 |
| Longer | SQLite + PG | 32 | 83.06 | 82.58 | 0.02 | <0.01 | 78.85 | 0.23 | 0.49 |

In the longer PG series, `c8-r14` of process 3 had a p95 of 24.68 ms and a p99 of 375.025 ms. Its neighboring batches had p99 values of 23.49 and 24.24 ms. The request at rank 191 spent 367.69 ms waiting for publication and 0.53 ms on its own commit. The maximum commit and sequence times in that phase were 355.45 and 248.57 ms. The maximum commit includes other work in that phase. These aggregated measurements cannot say which commands overlapped.

<a id="permit-overlap"></a>

### What happened during a publication wait?

After [calibration](evidence/f3/amd64-recovery-20261226/diagnostics/publication-overlap-calibration.json), [6 PG replays](evidence/f3/amd64-recovery-20261226/diagnostics/publication-overlap.json) reused the longer HTTP workload, kept the same 2 permits and checked 21,424 effects each. A private copy of the [timing probe](../tests/f3/testdata/phaseprobe.go) retained the wait, sequence and commit boundaries of each linked command. Use stable HTTP ranks for the [same p99 requests](evidence/f3/amd64-recovery-20261226/diagnostics/publication-ranks.json). Each concurrency level had 144 measured batches of 192 writes. A warm-up can be a peer but is excluded from the 27,648 timed calls per level.

Columns give the percentage of total wait time that overlapped each interval. Compute the union per request before summing. Two peers means 2 other commands between the end of their wait and return from commit. Long intervals lasted at least 10 ms. Sequence and commit can overlap across peers. The union of long intervals counts both together once. Gap denotes a scan interval of at least 10 ms. Device denotes a sampling window with at least 20 cumulative write ms or 10 flush ms on the virtual disk. Across these 6 replays the clock brackets were at most 1,543 ns wide and the drift at most 170 ns. No CPU quota throttle was observed.

| Clients | Selection | Calls | Two peers | Sequence | Commit | Long sequence | Long commit | Long union | Gap | Device |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| 8 | All timed calls | 27648 | 93.34 | 28.44 | 42.63 | 0.46 | 0.52 | 0.63 | 0.10 | 0.13 |
| 8 | Batch p99 | 144 | 94.93 | 38.91 | 54.09 | 6.12 | 7.81 | 8.56 | 0.53 | 1.99 |
| 32 | All timed calls | 27648 | 93.78 | 26.40 | 39.49 | 0.18 | 0.15 | 0.18 | 0.07 | 0.03 |
| 32 | Batch p99 | 144 | 94.16 | 29.02 | 42.05 | 0.92 | 0.77 | 0.95 | 0.18 | 0.14 |

At 8 clients the largest p99 was 64.48 ms in replay 3. Its 56.24 ms wait overlapped 50.93 ms of long sequence allocation and 51.10 ms of long commits. Their union lasted 51.11 ms. This shows how waiting for one transaction can affect several callers. The original 375 ms event did not recur.

At 32 clients the largest p99 was 146.72 ms in replay 4. During its 99.67 ms wait, 30 other commands overlapped the queue interval. No part of the wait overlapped a commit lasting 10 ms or more. The same request spent another 28.98 ms in regular admission. Across all calls at this level, just 0.18% of total waiting overlapped a long sequence or commit. The ordinary flow of earlier work accounts for most of the queue. Device observations can include other processes. Keep [bounded admission and recovery checks](../internal/workspace/stalled_publisher_linux_test.go).

### Repeated processor activation

The [first processor comparison](evidence/f3/amd64-recovery-20261226/diagnostics/paired-processors.json) and [repeat](evidence/f3/amd64-recovery-20261226/diagnostics/pair-second.json) used the [same workload](../tests/f3/compare_processors.py) with 3 plugins. Each of 8 processes verified 10,000 seeded records, 1,056 new records and 1,056 matching receipts. At 1 client each measured batch used 192 requests. At 8 clients each batch used 64 requests after reactivation. The last 2 columns give median elapsed and CPU time for reactivation. Activation is timed separately from the calls.

| Run | Clients | Batches per build | Median/s | Rate CV % | Median p99 ms | Max p99 ms | Activation ms | CPU ms |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| 1 | 1 | 6 | 71.88 → 68.46 | 3.58 → 3.31 | 23.76 → 35.08 | 41.59 → 67.87 | — | — |
| 1 | 8 | 12 | 199.02 → 215.45 | 13.57 → 6.22 | 50.06 → 41.05 | 118.11 → 89.11 | 1323.30 → 17.67 | 1350.00 → 20.00 |
| 2 | 1 | 6 | 67.37 → 69.40 | 1.93 → 2.90 | 47.92 → 37.76 | 82.11 → 91.26 | — | — |
| 2 | 8 | 12 | 213.39 → 222.60 | 5.33 → 5.39 | 43.55 → 39.92 | 65.67 → 63.11 | 1213.52 → 17.72 | 1250.00 → 10.00 |

Reactivation time fell to under 18 ms by the median in both runs. At 1 client the median throughput change differed in direction and the highest p99 increased in both. Cached compilation shortens [eligible reactivations](#processor). Each call still has its own guest.

<a id="processor-new"></a>

## Repeated runs of the same Linux processor

The second F2a pipeline run at `e40f2b5` recorded a p99 of 133.97 ms. The [matched runs](evidence/f3/amd64-recovery-20261226/diagnostics/processor-series.json) cover 10 sets of F2a measurements with identical executable and plugin digests, client code, budgets, Go and Python versions. Of the 30 groups with 3 plugins, 2 had a p99 of at least 100 ms. The other was the second run of `210a388` at 145.50 ms. Shared program bytes let us describe variation over time. They do not identify the cause of a particular delay.

F2a ran 8 clients per chain with 10 warm-ups and 200 timed writes. F3 rows cover only the 3-plugin pipeline. The second column gives the number of clients for F3. Use 192 calls per fixed measurement and 64 per reactivation. Count successful initial responses for the F3 rate and quantiles. Separate explicit rejection and exact retry checks remain in the original reports. Group p99 values cannot be combined into an overall request percentile.

| Workload | Chain or clients | Groups | Median/s | Min/s | Rate CV % | Median p99 ms | Max p99 ms | Groups with p99 ≥100 ms |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| F2a | Built-in | 30 | 812.25 | 476.33 | 17.97 | 15.03 | 89.83 | 0 |
| F2a | 1 plugin | 30 | 447.57 | 326.53 | 10.65 | 28.24 | 65.96 | 0 |
| F2a | 3 plugins | 30 | 246.62 | 211.98 | 10.21 | 55.05 | 145.50 | 2 |
| F3 short | 1 | 27 | 69.13 | 48.60 | 12.27 | 38.54 | 81.12 | 0 |
| F3 short | 8 | 27 | 228.22 | 194.01 | 7.17 | 41.94 | 89.21 | 0 |
| F3 short | 32 | 27 | 220.72 | 181.79 | 9.77 | 70.41 | 106.18 | 2 |
| Short after activation | 8 | 108 | 206.05 | 147.36 | 10.62 | 43.12 | 89.03 | 0 |
| F3 extended | 1 | 6 | 71.39 | 61.01 | 13.06 | 33.83 | 47.48 | 0 |
| F3 extended | 8 | 6 | 223.35 | 209.76 | 5.09 | 42.34 | 53.10 | 0 |
| F3 extended | 32 | 6 | 228.67 | 217.23 | 4.06 | 60.10 | 98.19 | 0 |
| Extended after activation | 8 | 240 | 219.25 | 144.66 | 9.38 | 41.84 | 102.27 | 1 |

### Time a fresh pipeline in isolation

In the [`e40f2b5` Linux replay](evidence/f3/amd64-recovery-20261226/diagnostics/processor-short-repetitions.json), the original F2a client ran its 10 warm-ups and 200 timed writes at 8 clients. Host, budget and 3 plugin releases match the F2a report. Only the test client retained the Host log and recorded monotonic intervals around its existing transport. Run order balanced the Go runtime trace setting `GODEBUG=gctrace=1` with the default. For all 48 processes, 10,080 writes including warm-ups matched the intended keys, records and receipts at shutdown. Gaps count at least 15 ms of overlap with an interval between independent samples taken about 5 ms apart.

| Runtime GC log | Processes | Median/s | Rate CV % | Median p99 ms | Max p99 ms | Transport p99 ms | Groups with a gap | Groups with CPU throttling |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| Off | 24 | 263.69 | 6.29 | 53.11 | 74.13 | 58.78 | 0 | 2 |
| On | 24 | 273.15 | 6.98 | 54.32 | 74.74 | 58.70 | 6 | 2 |

No transport interval in the 9,600 measured calls reached 100 ms. The excluded calibration pair had p99 values of 118.20 and 46.67 ms. The first had 5 transport intervals of 100 ms or longer. The observer’s largest gap in that process was 14.69 ms with no CPU quota throttling. The original slow F2a run and this calibration have no GC trace.

The 24 traced processes completed 181 reported GC cycles between warm-up and the final resource reading. The largest reported stop phase was 9.70 ms. To allow for a cycle crossing either endpoint, also check the full logs through shutdown. Bound runtime initialization between launch and readiness. Allow the full timestamp and duration truncation for Go 1.26.0. The largest upper bound on pause overlap per transport call was 9.844 ms. The longest traced call took 93.83 ms with at most 0.48 ms overlapping these phases. This cannot measure time spent assisting concurrent marking or explain a previous untraced delay. Keep the current heap policy.

<a id="client-history"></a>

## When the default client slowed down

In [16 Linux F2a reports](evidence/f3/amd64-recovery-20261226/diagnostics/go-client-series.json), the Go client recorded 112 batches with no errors in 22,400 timed writes. Each used the [F1 workload](../tests/f1/performance_test.go) at 8 clients, 10 warm-ups, 200 timed calls, 1 KiB per input and a fresh connection per call. We checked the source digests of the test client, the local transport and dependency files, as well as the raw logs, platform, SQLite WAL mode and FULL synchronization. The separately built F2a default programs match byte for byte. F1 builds temporary programs whose digests were not recorded.

The median batch p99 was 9.65 ms. Throughput ranged from 364.18 to 2094.44 per second with a CV of 27.28%. The table lists every batch with p99 at least 40 ms. Of those, 5 reached 100 ms. These are descriptive cutoffs. No [budget](../tests/f1/budgets.json) changed.

| Source | Run of 7 | p95 ms | p99 ms | Writes/s |
| --- | --- | --- | --- | --- |
| `fed97d4` | 6 | 108.97 | 121.30 | 400.37 |
| `b9aefc4` | 1 | 54.26 | 303.13 | 364.18 |
| `b9aefc4` | 6 | 52.73 | 75.63 | 364.25 |
| `1478e69` | 4 | 40.70 | 153.58 | 567.58 |
| `1573e9a` | 6 | 10.90 | 117.42 | 787.82 |
| `7bfc51f` | 4 | 15.64 | 126.03 | 759.98 |
| `ea8577e` | 2 | 9.18 | 58.64 | 1147.00 |
| `6d5ddb2` | 6 | 14.88 | 45.83 | 1072.51 |

At `6d5ddb2`, the median rate was 1709.23/s, median p99 was 9.14 ms and rate CV was 16.00%. The slowest of the 7 batches came sixth. This position occurred in 4 of the 8 rows above. Run order alone does not explain a stall. These reports have no individual request timings.

### Default writer waits and thread observations

After a separate [16-process calibration](evidence/f3/amd64-recovery-20261226/diagnostics/go-client-threads-calibration.json), the [comparison](evidence/f3/amd64-recovery-20261226/diagnostics/go-client-threads.json) reused the [earlier default executable and probe](#default). The test client wrote the Host process ID to a private file before warm-up. The [thread observer](f3-web-writes.md#web-thread) used a 3 ms wait between scans. Each of 128 blocks ran all 4 configurations once in balanced order on a fresh database. All 102,400 timed writes succeeded. Including warm-ups, 107,520 records and the same number of receipts were verified. The largest clock alignment bound was 350 ns.

| Host | Scan | Median/s | Rate CV % | Median p99 ms | Max p99 ms | Batches with p99 ≥40 ms | Calls ≥40 ms |
| --- | --- | --- | --- | --- | --- | --- | --- |
| Default | Off | 1669.82 | 10.90 | 8.87 | 78.46 | 1 | 5 |
| Default | On | 1642.85 | 8.90 | 8.68 | 30.33 | 0 | 0 |
| Timed | Off | 1660.59 | 11.73 | 8.62 | 47.08 | 1 | 9 |
| Timed | On | 1653.90 | 11.41 | 8.74 | 64.71 | 2 | 9 |

The 78.46 ms p99 request spent 78.19 ms receiving the response. That default run had no internal timing. Of 18 calls at or above 40 ms on the timed Host, 12 spent at least half their time waiting for a writer. In none of the 18 did their own commit and other commits overlapping that wait account for half the elapsed time. With runs numbered from 0, the p99 request at position 238 spent 37.61 of its 47.08 ms waiting for a writer. At position 247, the 64.71 ms p99 included 11.33 ms of writer wait and 26.98 ms in the action itself.

Median scan costs across processes were 131 and 132 µs for default and timed Hosts. Only 2 sampled processes had any calls at or above 40 ms. All 9 of those calls overlapped a scan interval by at least 10 ms. No complete scan in those calls showed a thread in uninterruptible sleep. No sampled batch saw a CPU quota throttle. Scans can miss short waits and can affect timing. No batch reproduced the historical 100 ms p99 spikes.

An [exploratory check](evidence/f3/amd64-recovery-20261226/diagnostics/go-client-gaps.json) used the same 256 sampled processes. Of 8,914 complete intervals between scan starts, 7 lasted at least 10 ms across 5 processes. The Linux guest’s aggregate steal counter advanced in all 7. It also advanced in 687 shorter intervals. For comparison, take the nearest duration within 20% by joining adjacent shorter intervals on each side up to the measurement boundary or another long interval. The counter advanced in 4 of 10 such windows. Median durations were 11.73 and 10.87 ms. Windows can overlap. Steal is measured at 100 Hz across virtual CPUs. These counts cannot assign a delay to one request. The default binary and FULL synchronization remain unchanged.

<a id="three"></a>

## Three-build comparison with unmodified processes

The [three-build series](evidence/f3/amd64-stability-20261225/diagnostics/standalone-three.json) uses `b9aefc4` / `7bfc51f` / `86c8014`, in that order within each cell. Each group of 3 processes used a permutation of those builds. All 6 permutations ran once, then the list ran in reverse. A process exercised all 5 profiles. We checked 362,880 writes across 180 profile runs. The table compares 36 batches per build at each load. The last column counts batches where p99 reached 100 ms. The [CPU quota counters](evidence/f3/amd64-stability-20261225/diagnostics/bounds_triY.json) recorded no throttling during these runs.

| Profile | Clients | Min/s | Median/s | CV % | Median p99 ms | Worst p99 ms | p99 ≥ 100 ms |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `web` | 8 | 648.26 / 625.79 / 669.44 | 969.27 / 931.89 / 985.12 | 10.82 / 13.40 / 12.10 | 14.51 / 15.54 / 12.89 | 71.48 / 35.84 / 33.84 | 0 / 0 / 0 |
| `web` | 32 | 640.79 / 506.31 / 583.90 | 976.62 / 907.29 / 972.56 | 11.38 / 13.85 / 12.29 | 64.99 / 47.40 / 43.81 | 138.90 / 147.30 / 119.61 | 2 / 2 / 1 |
| `sqlite-local` | 8 | 219.33 / 351.03 / 368.76 | 290.18 / 545.12 / 579.78 | 10.84 / 10.69 / 11.22 | 82.71 / 21.95 / 20.98 | 114.83 / 55.53 / 58.13 | 4 / 0 / 0 |
| `sqlite-local` | 32 | 186.61 / 357.86 / 487.97 | 273.82 / 571.16 / 570.12 | 12.92 / 11.75 / 9.23 | 256.60 / 66.27 / 66.82 | 449.76 / 170.45 / 106.84 | 36 / 2 / 1 |
| `postgres-local` | 8 | 196.46 / 410.06 / 406.99 | 282.27 / 500.90 / 512.17 | 21.33 / 6.82 / 8.42 | 72.54 / 24.51 / 23.08 | 130.59 / 76.49 / 92.16 | 7 / 0 / 0 |
| `postgres-local` | 32 | 202.38 / 367.92 / 395.03 | 255.16 / 506.58 / 522.25 | 23.70 / 9.91 / 9.75 | 262.71 / 74.85 / 73.47 | 447.54 / 151.78 / 115.53 | 36 / 2 / 1 |
| `sqlite-web` | 8 | 201.52 / 473.92 / 419.14 | 288.75 / 548.22 / 539.28 | 19.59 / 8.30 / 11.00 | 80.87 / 21.61 / 22.88 | 141.98 / 61.20 / 76.64 | 8 / 0 / 0 |
| `sqlite-web` | 32 | 194.44 / 460.99 / 390.70 | 279.95 / 560.21 / 559.91 | 24.09 / 10.21 / 11.40 | 242.90 / 71.55 / 70.39 | 377.17 / 128.76 / 150.87 | 36 / 4 / 5 |
| `postgres-web` | 8 | 210.95 / 387.30 / 336.80 | 355.42 / 479.52 / 486.67 | 17.69 / 9.29 / 9.85 | 43.83 / 23.48 / 24.74 | 96.25 / 54.48 / 204.41 | 0 / 0 / 1 |
| `postgres-web` | 32 | 202.59 / 380.76 / 393.34 | 356.65 / 486.32 / 489.63 | 21.11 / 10.85 / 10.59 | 188.96 / 80.03 / 82.69 | 393.46 / 150.92 / 160.06 | 36 / 3 / 3 |

At 32 clients the 4 data profiles had 144 / 11 / 10 batches with a p99 of at least 100 ms out of 144 per version. Compared with the first build, throughput medians rose, CV declined and the worst p99 fell in all 4 profiles. Not every metric improved relative to the intermediate build. At 8 clients the last build had the highest PostgreSQL Web peak. In process 30, `c8-r2` reached p95 of 21.50 ms and p99 of 204.41 ms. The adjacent p99 values were 34.56 and 21.28 ms. The 2 most recent Web-only programs were byte-identical but their 32-client medians differed by 65.27 writes/s.

For PostgreSQL local writes with 8 clients, split each of the 36 batches per version by its original position. Each row contains 12 samples per version.

| Batch | Min/s | Median/s | CV % | Median p99 ms | Worst p99 ms | p99 ≥ 100 ms |
| --- | --- | --- | --- | --- | --- | --- |
| 1 | 211.34 / 410.06 / 406.99 | 288.51 / 503.94 / 499.58 | 18.40 / 7.38 / 8.27 | 62.33 / 25.43 / 24.02 | 102.25 / 76.49 / 92.16 | 1 / 0 / 0 |
| 2 | 196.46 / 455.20 / 439.01 | 273.33 / 494.15 / 510.60 | 20.62 / 5.56 / 9.54 | 83.29 / 24.78 / 20.73 | 119.59 / 60.77 / 53.66 | 2 / 0 / 0 |
| 3 | 209.89 / 432.22 / 496.33 | 268.36 / 501.71 / 519.78 | 24.04 / 7.16 / 5.95 | 86.91 / 24.22 / 21.96 | 130.59 / 66.40 / 41.73 | 4 / 0 / 0 |

The candidate's first batch had the highest median p99 of the 3 positions. The first-batch spike of 255.29 ms in the native suite did not recur here. These repetitions used the original binaries and do not include per-request traces.

<a id="variance"></a>

### How much did rates vary within a process?

For each build and load, the same 36 measurements come from 12 processes with 3 batches each. Split population variance into the mean of the 12 within-process variances and the variance of the 12 process means. Divide each square root by the overall mean and express as a percentage. Their squares add up to the squared rate CV. Arrows compare `b9aefc4` with `86c8014`. The last 3 columns count improvements out of 12 consecutive triplets in the [same measurement](evidence/f3/amd64-stability-20261225/diagnostics/standalone-three.json). Each compares the mean rate and the highest batch p99 in the first and last versions, regardless of their position in the triplet.

| Profile | Clients | Within % | Between % | Higher mean rate | Lower peak p99 | Both |
| --- | --- | --- | --- | --- | --- | --- |
| `web` | 8 | 7.04 → 4.94 | 8.22 → 11.04 | 7 | 7 | 5 |
| `web` | 32 | 6.45 → 5.71 | 9.37 → 10.88 | 6 | 12 | 6 |
| `sqlite-local` | 8 | 6.53 → 5.43 | 8.65 → 9.82 | 12 | 12 | 12 |
| `sqlite-local` | 32 | 6.03 → 4.65 | 11.42 → 7.97 | 12 | 12 | 12 |
| `postgres-local` | 8 | 6.09 → 5.94 | 20.44 → 5.98 | 12 | 11 | 11 |
| `postgres-local` | 32 | 4.55 → 4.17 | 23.26 → 8.81 | 12 | 12 | 12 |
| `sqlite-web` | 8 | 6.08 → 7.74 | 18.63 → 7.81 | 12 | 11 | 11 |
| `sqlite-web` | 32 | 8.72 → 5.92 | 22.45 → 9.75 | 12 | 12 | 12 |
| `postgres-web` | 8 | 3.99 → 6.64 | 17.24 → 7.28 | 12 | 10 | 10 |
| `postgres-web` | 32 | 3.75 → 3.65 | 20.78 → 9.94 | 12 | 12 | 12 |

At 32 clients, each of the 4 data profiles improved both measures in every triplet. Within-process and between-process variation fell in each profile. On the PostgreSQL local interface, the largest change was between processes, from 23.26% to 8.81%. At 8 clients, all 48 paired means improved but only 44 peak p99 values improved. Within-process variation rose on both data-backed Web interfaces. Web alone showed a different pattern. Matched runs limit long-term drift, but share the same machine and are not independent trials.

Across 12 Host processes per data profile and build, median CPU time including shutdown fell from 9.706 to 6.715 s on SQLite local, from 10.524 to 7.312 s on PostgreSQL local, from 10.638 to 7.838 s on SQLite Web and from 10.806 to 8.518 s on PostgreSQL Web. The [client](../tests/f2/smoke_test.go) sums Host user and system times measured in whole milliseconds. Database server, Redis and client CPU are excluded.

### Recheck the three executables

For each version build `./cmd/fons-workspace` three times with `-trimpath -buildvcs=false -ldflags='-s -w'` and respectively `-tags fons_web`, `-tags fons_data` and `-tags fons_web,fons_data`. Verify the reported SHA-256 digests before running the [original workload](../tests/f2/smoke_test.go). On the clean `86c8014` checkout, build the pinned Web releases once, use the F2 test services and set `GOMAXPROCS=4`, `FONS_WEB_BUILDS=1` and `FONS_F2_ACCEPT=1`. Set the 3 binary paths and fresh output directory as above for each process. Repeat the recorded `command` following `order`. Use a separate directory for new measurements.

After the [index check](f3-stability.md#results), use this additional read-only check for the three builds and the preparation runs below. Run from the measured checkout, with `evidence` pointing at the new index directory. Read the data without executing commands from it.

```bash
python3 -B - "$evidence" <<'PY'
import itertools, json, runpy, sys
from pathlib import Path
base = Path(sys.argv[1])
read = lambda p: json.loads(p.read_bytes())
review = runpy.run_path("scripts/review-f3.py")
digest = review["sha"](Path("tests/f2/budget.json"))
trials = read(base / "diagnostics/standalone-three.json")
builds = {
    "previous": Path("docs/evidence/f3/amd64-20261224/linux/f2.json"),
    "intermediate": base / "diagnostics/7bfc51f-f2.json",
    "candidate": base / "linux/f2.json",
}
seq = list(itertools.permutations(builds))
order = [v for row in seq + seq[::-1] for v in row]
assert trials["complete"] and trials["budget_sha256"] == digest
assert trials["go_test_sha256"] == review["sha"](Path("tests/f2/smoke_test.go"))
assert order == trials["order"] == [r["build"] for r in trials["runs"]]
for name, path in builds.items():
    ref = read(path)
    assert ref["commit"] == trials["commits"][name]
    assert ref["budget_sha256"] == digest and ref["artifacts"] == trials["artifacts"]
    assert ref["commands"][-1]["argv"] == trials["command"]
    assert trials["binaries"][name] == {
        b: ref["binaries"][b]["sha256"] for b in ("data", "full", "web")
    }
for row in trials["runs"]:
    assert row["exit"] == 0 and row["started_at"] < row["finished_at"]
    review["smoke"](row["profiles"], digest)
sequence = read(base / "diagnostics/context-load.json")
assert sequence["complete"] and sequence["commit"] == trials["commits"]["candidate"]
assert sequence["binaries"] == trials["binaries"]["candidate"]
assert all(sequence[k] == trials[k] for k in ("budget_sha256", "artifacts", "command", "go_test_sha256"))
kinds = ["full", "load", "load", "full"] * 2
assert kinds == sequence["order"] == [r["case"] for r in sequence["runs"]]
for row in sequence["runs"]:
    assert row["exit"] == 0 and row["started_at"] < row["finished_at"]
    review["smoke"](row["profiles"], digest)
    for batch in row["batches"]:
        group = row["profiles"][batch["profile"]]["measured"]
        obs, = (r for r in group if (r["concurrency"], r["repetition"]) == (batch["c"], batch["r"]))
        assert obs["p99_ms"] == batch["p99_ms"] and round(obs["elapsed_s"] * 1e6) == batch["elapsed_us"]
        assert len(batch["delta"]) == 7 and min(batch["delta"]) >= 0
    assert len({(b["profile"], b["c"], b["r"]) for b in row["batches"]}) == len(row["batches"]) == 45
print("Checked", len(order) + len(kinds), "F2 runs")
PY
```

<a id="preparation"></a>

## Running the full suite before the fixed load

A [separate series](evidence/f3/amd64-stability-20261225/diagnostics/context-load.json) used only `86c8014`. It compares 4 full F2 runs with 4 executions of just the load, in the order full, load, load, full, full, load, load, full. Each full run built the programs and ran the SDK, unit and browser tests. Each load-only run used binaries with identical hashes. Every run used an unmodified fixed load with fresh services. All 80,640 writes succeeded. The external controller had an [initial setup error](evidence/f3/amd64-stability-20261225/diagnostics/context-setup.json) before starting any tests. Fixing the time import required no change to the product or native suite.

Each cell shows full suite / load only. The first peak is the maximum p99 across 4 first batches. The later peak covers 8 subsequent batches. Medians, variation and counts cover all 12 batches per group.

| Profile | Clients | Median/s | Rate CV % | Median p99 ms | First peak ms | Later peak ms | p99 ≥ 100 ms |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `web` | 8 | 991.74 / 1093.76 | 17.75 / 13.86 | 11.86 / 10.74 | 13.27 / 66.17 | 90.60 / 15.70 | 0 / 0 |
| `web` | 32 | 842.86 / 1059.76 | 22.63 / 3.62 | 48.44 / 38.44 | 336.80 / 40.52 | 76.86 / 39.55 | 1 / 0 |
| `sqlite-local` | 8 | 595.71 / 660.61 | 16.29 / 10.37 | 19.28 / 16.48 | 20.05 / 63.48 | 175.38 / 26.68 | 1 / 0 |
| `sqlite-local` | 32 | 594.76 / 646.58 | 11.80 / 5.71 | 66.84 / 65.30 | 73.14 / 71.49 | 151.88 / 71.97 | 1 / 0 |
| `postgres-local` | 8 | 562.28 / 557.88 | 9.79 / 8.47 | 20.62 / 21.28 | 22.55 / 34.29 | 60.35 / 56.41 | 0 / 0 |
| `postgres-local` | 32 | 580.65 / 564.93 | 12.87 / 7.60 | 67.09 / 69.01 | 162.61 / 77.60 | 185.66 / 125.26 | 2 / 1 |
| `sqlite-web` | 8 | 566.86 / 597.69 | 18.32 / 11.57 | 22.50 / 18.69 | 31.77 / 146.03 | 105.06 / 28.87 | 1 / 1 |
| `sqlite-web` | 32 | 576.55 / 615.35 | 13.01 / 4.66 | 69.06 / 62.75 | 85.38 / 64.11 | 159.30 / 71.21 | 1 / 0 |
| `postgres-web` | 8 | 517.16 / 540.97 | 7.94 / 5.09 | 23.56 / 22.66 | 26.63 / 23.29 | 49.29 / 76.02 | 0 / 0 |
| `postgres-web` | 32 | 506.45 / 562.82 | 10.46 / 5.34 | 75.89 / 70.18 | 87.04 / 74.66 | 114.86 / 83.71 | 1 / 0 |

All 10 throughput CVs were higher in the full-suite runs. The PostgreSQL local first-batch p99 peaked at 22.55 / 34.29 ms with 8 clients. No repeat reached 255.29 ms on this path. There were 9 / 2 batches at or above 100 ms p99 across the 5 profiles and all 3 concurrency levels. A Web-only first batch with 32 clients reached 336.80 ms in the last full run.

An independent process requested a 10 ms wait between samples. Each read used `cpu.stat` and `memory.stat` from the same Linux cgroup and `/sys/block/vda/stat`. The interval between the warm-up result and measured result in `go test -json` differed from the client duration by at most 4.109 ms. Counters included the preceding and following samples, extending the interval by at most 10.927 and 11.246 ms on either side. No sampled batch included CPU throttling. Accumulated write and flush time each passed 20 ms in every interval. The counters include unrelated activity.

For the 8- and 32-client groups, gaps between sample starts of at least 20 ms occurred in 8 of 10 batches with p99 at least 100 ms and 6 of the other 230. None of these 240 batches showed a cgroup major fault. In the 336.80 ms batch the observer itself spent up to 61.401 ms in a read, with a maximum gap of 78.069 ms. A delayed observer can reflect its own reads and scheduling. This small comparison cannot separate the costs of the preceding tools from other system activity or assign a batch interval to an individual request.

<a id="processor"></a>

## Processor activation and burst latency

Both paired trials used the same three Go/WASI releases, the previous Host and the exact candidate processor binary. Each table row summarizes two processes, each checked after restart for 1,056 commands, matching receipts and effects. Activation and CPU columns show medians of 12 reactivations. Single-client rates and p99 cover 6 measured batches. The 8-client figures cover 12 bursts after reactivation. See the [first](evidence/f3/amd64-stability-20261225/diagnostics/paired-processors.json) and [second](evidence/f3/amd64-stability-20261225/diagnostics/pair-second.json) runs.

| Trial | Host | Activation ms / CPU ms | Single median/s | Worst p99 ms | 8 clients median/s | Worst p99 ms | 8 clients CV % |
| --- | --- | --- | --- | --- | --- | --- | --- |
| 1 | Prior | 1441.47 / 1480 | 60.97 | 63.68 | 182.14 | 104.21 | 9.52 |
| 1 | Candidate | 20.48 / 15 | 59.59 | 92.66 | 211.30 | 56.80 | 6.94 |
| 2 | Prior | 1280.75 / 1300 | 63.29 | 129.97 | 207.14 | 125.69 | 10.28 |
| 2 | Candidate | 21.21 / 20 | 58.46 | 48.34 | 184.34 | 100.51 | 12.46 |

Reactivation required far less wall and CPU time in both trials. The tagged Host can retain one idle compiled image after a confirmed disable while a different provider remains active. That image still occupies one of the existing 9 slots. The next activation must validate the release and permissions again. Every call still creates a fresh guest. A restart, retirement of the last active provider or eviction can require recompilation.

Single-client median throughput declined in both trials. The worst single-client p99 increased in the first and fell in the second. Throughput after reactivation moved in opposite directions. A [separate profile](evidence/f3/amd64-stability-20261225/diagnostics/profile-stages.json) of 768 single-client commands measured 7.482 s in 2,304 guest starts out of 10.942 s inside the engine. With 8 clients, 2,048 commands spent 19.563 s in 6,144 starts and 17.526 s waiting for execution. Durations on concurrent calls overlap. Faster activation alone does not address these costs.

<a id="default"></a>

## The default SQLite writer

On `1573e9a` the seven [unmodified client runs](evidence/f3/amd64-stability-20261225/diagnostics/1573e9a-summary.json) included a p99 of 117.42 ms at p95 of 10.90 ms. We ran a separate Linux diagnostic using the same [workload](../tests/f1/performance_test.go) and the exact default executable as the control. The other Host used a temporary Go overlay recording the engine interval, sole writer wait, connection acquisition, begin, ownership check, callback, commit and release. The test client kept each response interval and matched it to the corresponding operation during analysis. The public summaries contain no operation identifiers.

Use a fresh WAL database for each batch, FULL synchronization, 8 clients and 1 KiB writes. Verify the 10 warm-up and 200 measured writes, including all 210 records and receipts. Alternate release, probe, probe, release. Across the [first](evidence/f3/amd64-stability-20261225/diagnostics/sqlite-writers.json) and [second](evidence/f3/amd64-stability-20261225/diagnostics/sqlite-writers-repeat.json) sets each build ran 128 batches. On the release binary median throughput was 1,635/s, median p99 8.73 ms and worst p99 125.46 ms. The probe measured 1,617/s, 9.24 ms and 170.07 ms. In both sets combined, 5 batches per build reached 50 ms at p99.

A 164.07 ms ranked request spent 159.71 ms waiting for the writer, including [overlap](evidence/f3/amd64-stability-20261225/diagnostics/sqlite-overlap.json) with 110.51 ms of other writers’ callback time and 22.32 ms of their commits. A different 170.07 ms request spent 164.66 ms outside the engine. Among 25,600 traced requests, 37 exceeded 50 ms. Their own commits plus the overlapping commits never accounted for half the delay. Commit timings include waiting for the database to return.

An [independent observer](evidence/f3/amd64-stability-20261225/diagnostics/sqlite-observer.json) then aligned client and server intervals against `CLOCK_MONOTONIC`. The parent waited on a descriptor for its own test process at 2 ms intervals. For wake-ups over 10 ms it measured only the excess beyond 2 ms intersecting each request. This additional 128 batches per build did not reproduce the large spikes. The two worst p99 samples, 40.79 and 37.46 ms, did not overlap a late observer wake-up. The observer itself adds work. The original outlier remains unexplained.

On [`7bfc51f`](evidence/f3/amd64-stability-20261225/diagnostics/7bfc51f-f2a.json) run 4 out of 7 default Go runs reached 126.03 ms p99. We [repeated the independent observation](evidence/f3/amd64-stability-20261225/diagnostics/sqlite-observer-repeat.json) with the same pinned executables. Across 128 new batches per build, median and maximum p99 were 8.900 and 35.467 ms on the default program and 8.797 and 56.791 ms on the observed Host. The latter slow sample spent 13.417 ms dialing, 40.933 ms reading and 35.973 ms waiting for the SQLite writer within the request. Its own commit took 0.149 ms. There was no corresponding external wake-up gap. These times overlap. We kept the original SQLite implementation and FULL synchronization.
