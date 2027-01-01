# F4.3 amd64 measurements

English | [简体中文](f4-3-results.zh-CN.md)

**Across six same-volume comparisons at 32 clients, throughput rose by 0.10%–2.32% and median batch p99 fell by 0.07–1.46 ms.** Three comparisons lowered the worst batch p99 and two lowered the coefficient of variation of batch rates. Three hosted Linux runs used the same Host bytes as `db6c021`. Each compared two control databases against mainline. The candidate retains synchronous commits and groups writes under pressure. Earlier fixed groups lost throughput on fast volumes.

**The [development volume failed](#rechecking-the-development-volume).** Both 100-process comparisons exceeded a limit. During the separate file probe, two bursts exceeded one second and a single `fdatasync` took 1,218.16 ms. Qualify storage and the application workload separately on the target volume before deployment.

**Processor endurance varied by environment at the same revision.** All seven development runs of `db6c021` stopped early. Hosted Linux missed the p95 limit on cycle 64, then passed a full 120-cycle rerun. The independent application references that complete run. The failed reports remain separate.

**All seven production conditions remain open.** This public branch only rehearses private distribution. The measured workspace, live SDK, exercise installer and historical kits have separate identities. The [runbook](f4-3.md) covers reproduction, support limits and the remaining approvals.

[Paired results](#complete-comparisons-at-32-clients) · [Waits and commits](#queueing-and-physical-commits) · [Production conditions](#which-production-checks-ran) · [Application upgrades](#application-transition) · [Processor endurance](#processor-endurance-and-stage-timings) · [Deadline recovery](#recovery-after-an-activation-deadline) · [Native review](#native-review-of-the-committed-revision) · [Media recovery](#recovery-after-media-faults) · [Choose a follow-up](f4-3.md#choose-a-follow-up-by-symptom)

## Comparing synchronous writes

Each row compares `40d5627` with one build on the **same** Linux amd64 volume. PG and SQLite identify the control database. Both use PostgreSQL 17.12 for the business records. Use the [original client and procedure](f4-3.md#storage) with synchronous commits. Keep four calibration processes and every permutation of the two programs and two profiles. Discard an entire comparison if any of the 100 processes fails.

For each control database, build and concurrency level, divide 13,824 calls by the total elapsed time of 72 equal batches. Report the median of their p99 values and the population coefficient of variation of their rates. Compare the two builds within each of the 24 permutations. A win means a higher rate across three batches per side. The [aggregate data](evidence/f4/amd64-storage-20261231/storage-results.json) also gives rate p05, worst batch p99, elapsed-time standard deviation and six blocks. In each block of four permutations each program and profile combination runs once at each position. Never pool different runners. These observations cannot predict the service level of another volume.

### Changing the grouping rule

The [initial implementation](https://github.com/molicherry/Fons/commit/40aa870207df31e21ee962816612839ad70fa479) shared every eligible commit across up to four waiting calls. The first three hosted revisions produced the same Linux program. Their independent file-sync p99 values were 70.296, 0.374 and 0.314 ms. On the second and third runners the SQLite-control rate and median batch p99 at 32 clients both regressed in all six balanced blocks. The same build on the development disk helped PG throughput in all six blocks. Fixed groups did not suit both conditions.

| Trial | Control | Clients | Calls/s | Batch p99 (ms) | Rate CV (%) | Higher rate |
| --- | --- | ---: | ---: | ---: | ---: | ---: |
| [40aa870](https://github.com/molicherry/Fons/actions/runs/52920927215) | PG | 32 | 552.3 → 547.8 | 72.29 → 68.22 | 27.0 → 26.6 | 11/24 |
| [40aa870](https://github.com/molicherry/Fons/actions/runs/52920927215) | SQLite | 32 | 571.0 → 549.5 | 74.91 → 69.31 | 28.3 → 26.9 | 6/24 |
| [07302fc](https://github.com/molicherry/Fons/actions/runs/52924575880) | PG | 32 | 576.4 → 561.1 | 68.72 → 73.38 | 2.6 → 3.4 | 4/24 |
| [07302fc](https://github.com/molicherry/Fons/actions/runs/52924575880) | SQLite | 32 | 640.8 → 569.7 | 61.29 → 70.18 | 2.1 → 2.2 | 0/24 |
| [ae1be93](https://github.com/molicherry/Fons/actions/runs/52941345432) | PG | 32 | 933.1 → 918.9 | 42.65 → 44.95 | 7.3 → 10.2 | 13/24 |
| [ae1be93](https://github.com/molicherry/Fons/actions/runs/52941345432) | SQLite | 32 | 992.7 → 949.6 | 40.19 → 42.67 | 6.4 → 7.0 | 3/24 |
| Local 07302fc | PG | 32 | 152.7 → 197.8 | 288.55 → 217.96 | 32.1 → 39.0 | 18/24 |
| Local 07302fc | SQLite | 32 | 183.4 → 189.2 | 248.34 → 252.49 | 33.8 → 34.4 | 15/24 |

### Using recent commit time and queue pressure

[The revised policy](notes/implemented/architecture/2026-12-31-ordered-storage.md) lets two writers prepare independently. It can share a commit at queue saturation or after two slow commits among the last eight. A blocked-stream test drained 34 commands in ten confirmed commits with no more than four members each. No timer waits for new work.

| Trial | Control | Clients | Calls/s | Batch p99 (ms) | Rate CV (%) | Higher rate |
| --- | --- | ---: | ---: | ---: | ---: | ---: |
| [5b98da3](https://github.com/molicherry/Fons/actions/runs/52955712378) | PG | 1 | 428.0 → 458.3 | 3.39 → 2.98 | 12.9 → 7.2 | 20/24 |
| [5b98da3](https://github.com/molicherry/Fons/actions/runs/52955712378) | PG | 8 | 1000.3 → 1022.6 | 10.35 → 10.06 | 5.5 → 5.7 | 20/24 |
| [5b98da3](https://github.com/molicherry/Fons/actions/runs/52955712378) | PG | 32 | 969.7 → 1037.1 | 37.66 → 36.81 | 13.8 → 7.2 | 13/24 |
| [5b98da3](https://github.com/molicherry/Fons/actions/runs/52955712378) | SQLite | 1 | 547.1 → 537.4 | 2.47 → 2.42 | 8.6 → 13.4 | 22/24 |
| [5b98da3](https://github.com/molicherry/Fons/actions/runs/52955712378) | SQLite | 8 | 879.1 → 1079.6 | 9.69 → 9.90 | 18.1 → 5.0 | 13/24 |
| [5b98da3](https://github.com/molicherry/Fons/actions/runs/52955712378) | SQLite | 32 | 873.9 → 1046.9 | 35.61 → 34.43 | 19.7 → 13.6 | 18/24 |
| [657ce4f](https://github.com/molicherry/Fons/actions/runs/52971177148) | PG | 1 | 228.3 → 240.6 | 6.61 → 6.74 | 3.1 → 3.4 | 24/24 |
| [657ce4f](https://github.com/molicherry/Fons/actions/runs/52971177148) | PG | 8 | 558.6 → 564.3 | 18.97 → 19.62 | 4.1 → 2.9 | 15/24 |
| [657ce4f](https://github.com/molicherry/Fons/actions/runs/52971177148) | PG | 32 | 568.9 → 574.1 | 70.52 → 68.57 | 2.5 → 3.1 | 18/24 |
| [657ce4f](https://github.com/molicherry/Fons/actions/runs/52971177148) | SQLite | 1 | 300.7 → 323.2 | 5.17 → 4.76 | 3.2 → 3.9 | 24/24 |
| [657ce4f](https://github.com/molicherry/Fons/actions/runs/52971177148) | SQLite | 8 | 609.9 → 625.5 | 18.14 → 17.68 | 3.8 → 3.7 | 21/24 |
| [657ce4f](https://github.com/molicherry/Fons/actions/runs/52971177148) | SQLite | 32 | 633.9 → 634.3 | 62.43 → 61.87 | 3.1 → 3.3 | 10/24 |

At 32 clients, PG and SQLite had lower median p99 in five of six blocks on `5b98da3`. On `657ce4f` the counts were five and four. The second runner's SQLite rate was nearly flat. Its worst batch p99 went from 75.55 to 86.74 ms. On `5b98da3`, 22 of 24 single-client SQLite pairs had a higher rate, yet the overall rate fell by 1.8%. Slow positions matter.

Of these two runs, only `657ce4f` recorded cluster WAL counters around the entire client process. Median sync counts went from 6,120 to 6,094 with PG control and 4,082 to 4,037 with SQLite. Median sync times summed over a process went from 924 to 918 ms and 623 to 612 ms respectively. They include setup, background activity and teardown. The independent archive review rejected 38 altered inputs, including nine WAL cases.

Each hosted lifecycle had 900 active bursts of eight writes per profile and a separate idle phase. Across 7,200 active requests per profile, the p99 on `5b98da3` was 29.061 ms for PG and 29.291 ms for SQLite. Maxima were 562.263 and 150.383 ms. The same program on `657ce4f` had p99 of 17.256 and 15.971 ms and maxima of 27.336 and 25.078 ms. Each cycle had to meet the original [budget](../tests/f3/budget.json) independently.

### Development volume

The initial 30-minute pressure check for `5b98da3` collected 7,171 of 7,200 possible bursts. One sync took 384.504 ms. Six bursts took at least 250 ms. The slowest burst took 577.499 ms. This cleared the volume check. It could not establish an HTTP bound.

Two complete comparisons of `5b98da3` on this virtual machine failed the one-second p95 gate at 32 clients. No failed batch had a request error. The first trial had three overruns per build. The second had six on `40d5627` and one on `5b98da3`. This includes warm-up. All 13 overruns and both input digests are in the [rejected runs](evidence/f4/amd64-storage-20261231/storage-results.json). None of their successful subsets contributes a rate.

In the last five seconds of the second trial's seven failing processes, the guest reported 40.5–49.9% CPU steal and sampling gaps up to 712 ms. End windows can include cleanup and cover different work on success. Whole-system counters alone cannot distinguish a stalled disk from delayed scheduling of a client, server or observer.

#### Rechecking the development volume

A 30-minute standalone pressure run at `db6c021` recorded 7160 bursts with 40 missing. One sync took up to 1218.159 ms. Burst p99 and maximum duration reached 61.691 and 1283.209 ms. Of these, 10 took at least 250 ms and 2 at least one second. Coverage was 99.44% against a 95% minimum. The original one-second stall and coverage check reported “Review required”.

The two bursts over one second started at 8.33 and 1066.44 seconds. A single `fdatasync` in the first took 1218.16 ms. The longest sync in the second was 477.08 ms, yet its first three syncs took 477.08, 445.12 and 236.53 ms. Both occurred in the standalone file test without concurrent database comparisons or processor load. On this volume, the one-second budget is unreliable with the original durability requirements. Other volumes need independent checks.

The first same-volume comparison of `40d5627` and `db6c021` passed 99 of 100 processes. Only the first mainline calibration with PostgreSQL control exceeded its limit. The 192 requests in `c32-r2` had zero errors and p95 / p99 of 1091.98 / 1232.39 ms. In the last five seconds the guest reported 42.64% CPU steal and a peak increase in cumulative flush time of 138 ms. All 50 candidate processes passed. The comparison still failed and all 24 subsequent permutations are excluded from accepted comparisons.

Attempt 2 completed 100 processes. Mainline and candidate missed limits in 1 and 1 groups respectively with zero errors. Failing batches had p95 values of 1410.52, 2010.15 ms. The whole run is excluded.

For each process, take the last five seconds of guest samples and find the longest run of intervals ending with I/O in flight and no increase in completed flushes. Sum the observed durations. Rank is one plus the number of processes in that trial with longer runs. Process indices start at zero. Only the budget misses are shown. See `development_end_windows` in the [observations](evidence/f4/amd64-storage-20261231/storage-results.json).

| Attempt / process index | Build | Control | p95 ms | Consecutive intervals | Total ms | Duration rank in trial | Largest sample gap ms | CPU steal (%) |
| --- | --- | --- | ---: | ---: | ---: | ---: | ---: | ---: |
| 1 / 0 | `40d5627` | PG | 1091.98 | 0 | 0.00 | 4 / 100 | 178.73 | 42.64 |
| 2 / 81 | `40d5627` | PG | 1410.52 | 5 | 503.07 | 2 / 100 | 113.20 | 28.95 |
| 2 / 95 | `db6c021` | SQLite | 2010.15 | 10 | 1002.54 | 1 / 100 | 106.28 | 20.63 |

Only those two processes in the second run reached 500 ms. The candidate had ten such intervals about 2.00 to 0.99 seconds before exit. Device activity increased by 1,000 ms. Three writes completed and cumulative write time increased by 1,729 ms, possibly including overlapping or earlier work. Five samples in the final five seconds found PostgreSQL children in uninterruptible sleep, all outside those ten intervals.

Samples were scheduled roughly 100 ms apart. The child list was refreshed every 30 seconds and sampled during outstanding I/O, so it can miss new processes. Zero indicates that no interval met the definition. Windows can include cleanup and different workload phases. These observations cannot establish a continuously pending flush or identify a particular commit. The review rejected 14 changed inputs per trial.

## Queueing and physical COMMITs

The [paired diagnostic](https://github.com/molicherry/Fons/actions/runs/53005354746) used `c271ba9` and `40d5627` in both orders. Each of 16 Linux processes confirmed all 21,424 effects. The longest drain took 33.63 s. The independent review checked 342,784 calls and rejected 24 edited reports. [Phase data](evidence/f4/amd64-storage-20261231/publisher-results.json) separate physical commits from individual waiting requests. Instrumentation can affect the workload. Only the original drivers qualify a build.

| Control store | Build | Physical commits at 32 clients | Wait ≥100 ms | Wait ≥250 ms | Worst batch p99 (ms) | Publisher wait at that rank (ms) |
| --- | --- | ---: | ---: | ---: | ---: | ---: |
| PostgreSQL | `40d5627` | 21,504 | 211 | 127 | 762.378 | 648.832 |
| PostgreSQL | `c271ba9` | 20,684 | 100 | 42 | 490.689 | 477.235 |
| SQLite | `40d5627` | 21,504 | 0 | 0 | 81.143 | 76.527 |
| SQLite | `c271ba9` | 20,035 | 0 | 0 | 58.436 | 35.721 |

Each row covers 21,504 writes including warm-up. HTTP ranks exclude warm-up. For PostgreSQL control on the candidate, the union of waits of at least 100 ms totalled 1,051 ms across the four processes. Record COMMITs lasting at least 10 ms overlapped 870 ms and block-device activity overlapped 885 ms. These intervals can coincide. No observed CPU throttling or observer gap of at least 10 ms overlapped those waits. This identifies where to inspect slow storage. It cannot attribute an individual delay to a specific device operation.

The local diagnostic also hit the 120 s drain deadline. On `40d5627` the larger load confirmed 15,231 of 21,424 effects by then. On `9e69441` the original load confirmed 11,220 of 12,016. Both recorded zero worker errors and equal counts of effects and ACKs. The loads differ and both trials are incomplete. On the latter process the 32-client publisher wait p99 reached 451.799 ms while the longest record COMMIT was under 41 ms. Stolen ticks made up 25.4% of the measured system ticks during the drain. The [phase checker](../tests/f43/endurance.py) follows execution order and excludes CPU samples touching the boundary margin.

A later standard PostgreSQL diagnostic for `db6c021` on the same development volume confirmed all 12,016 effects and drained in 81.107 s. At 32 clients, 672 writes used 180 physical commits. Twelve held one write, six held two and 162 held four. The longest publisher wait was 182.057 ms. The worst batch HTTP p99 was 228.151 ms. This candidate-only observation cannot establish a difference between versions.

## Delivery on an established stream

On a PostgreSQL target, `9bae452` locks the contiguous predecessor and attempts the unique receipt in one statement. The owner sees the receipt and the old watermark. Each effect and each source ACK still needs its own confirmed transaction. The fallback checks creation, capacity, retention, gaps and prior identities under lock. The default executable omits this module.

[Drain trials](evidence/f4/amd64-storage-20261231/delivery-results.json) used an attached PostgreSQL source, a PostgreSQL primary in the same cluster and 1 KiB event payloads. The target upsert, both durability barriers and 64 deliveries per turn were common to all variants. At first, 48 independent processes each drained 512 events. Combining just the SQL improved the aggregate rate by 9.0% but lowered its median. Time on the same machine varied enough to warrant closer comparisons.

Two further trials each ran 260 turns. Each turn rotated all four variants in balanced sets of 16 deliveries. All 16,640 effects were checked in each run. Only the first four complete turns were excluded from rates. Here p99 measures the time to finish 16 deliveries.

| Local trial | Separate statements, events/s | Combined statement, events/s | p99 of 16 deliveries (ms) | Faster turns |
| --- | ---: | ---: | ---: | ---: |
| 1 | 60.64 | 62.79 | 529.75 → 515.27 | 137/256 |
| 2 | 56.83 | 58.30 | 645.41 → 613.04 | 142/256 |

Sharing admission for the delivery and its ACK in addition to combining SQL reached 64.12 and 62.11 events/s. Corresponding p99 values were 535.66 and 642.10 ms. Keeping separate admissions gave a lower p99 in both trials and allows waiting management operations to proceed between the two transactions.

The [A10 cuts](../internal/modules/events/events_test.go) now cover a second delivery. Exiting before COMMIT left one receipt and one effect. Losing the reply after COMMIT left two of each, also after replay. A second transaction was excluded while the [owner effect](../internal/modules/events/stream_contention_test.go) ran. A test build deliberately missing the row lock failed that check. After an owner error the original receipt survived and eight concurrent retries committed the new effect once.

## Checking synchronous waits on different volumes

### A synchronous write stall on the development volume

The first short run of `3906e21` failed on active batch 48 with SQLite control and PostgreSQL business data. The slowest request in the first 47 batches took 384.646 ms. All eight writes in batch 48 returned without an error. Their sorted latencies in milliseconds were 594.889, 891.650, 1,694.101, 1,694.373, 1,694.396, 1,694.518, 1,701.120 and 1,704.002. With eight samples the nearest-rank p95 is the maximum. This exceeds the 1,000 ms limit and the run stays failed.

Estimate the start by subtracting the batch duration from the failure log time. Include only whole sampling intervals at least 10 ms inside each boundary. The device was busy for 1,500 ms out of 1,503.4 ms. Three flushes took 504 ms in total. Every one of the 16 samples found a PostgreSQL process in uninterruptible sleep. The VM reported 2.09% CPU steal and no cgroup throttling. The test saves its report before it logs the error. Shifting the window back 100 and 200 ms gives 1,480 and 1,380 ms of device activity respectively. This supports a storage stall. The counters cannot attribute individual I/O operations to a request.

A separate 30-minute pressure check without the application or database collected 7,163 bursts out of a possible 7,200. Bursts 764 and 765 of eight writes took 2,105.796 and 1,722.071 ms. The eight `fdatasync` calls in each burst totaled 2,104.683 and 1,721.086 ms. The unchanged check exited with code 3. **The development volume still requires review.**

### Controlled commit waits

The [replay procedure](f4-3.md) uses a deferred constraint trigger to add one wait to each top-level transaction at COMMIT. The last two schedules use file sync durations from bursts 764 and 765 rounded to microseconds. There is no wait for transactions saved by grouping. Real disk synchronization stays enabled. This experiment estimates the gain from fewer serialized commits. It cannot simulate a device that blocks all I/O for the same wall-clock interval.

The first trial used 224 independent processes. Each schedule and policy had eight bursts, four on each control database, all using PostgreSQL business storage. Four orders placed each variant in each position once. Each burst released eight replacements together, with distinct targets and 1 KiB each. The application checked all 2,016 effects and 3,584 replays. Times are medians of the slowest request per burst in milliseconds. The merged `40d5627` used single transactions. The prior `3906e21` used the initial pressure policy. The two experimental variants allowed four or six commands after one confirmed record COMMIT of at least 100 ms.

| Wait per COMMIT | Merged | Prior | Immediate 4 | Immediate 6 | Over 1 s (prior → 6) |
| --- | ---: | ---: | ---: | ---: | ---: |
| None | 109.1 | 72.7 | 90.8 | 88.0 | 0 → 0 |
| 20 ms | 278.5 | 156.5 | 181.5 | 170.2 | 0 → 0 |
| 180 ms | 1542.3 | 837.7 | 794.6 | 641.2 | 0 → 0 |
| 250 ms | 2155.3 | 1140.2 | 1106.0 | 863.3 | 8 → 1 |
| 400 ms once | 513.6 | 558.1 | 495.1 | 490.6 | 1 → 0 |
| Burst 764 | 2275.6 | 1321.2 | 1387.0 | 1039.1 | 8 → 8 |
| Burst 765 | 1858.1 | 1562.9 | 1624.6 | 996.6 | 8 → 4 |

Even an immediate limit of four can require two further transactions for the six callers behind both publishers. A limit of six reduced the median from four commits to three with sustained waits of 180 and 250 ms. The low-delay medians increased. The previous rules resume as soon as the last valid record sample is below 100 ms.

A second trial compared `3906e21` with `9b16e9e` using the same fixture as the only overlay. Both builds occupied each position equally. The 112 processes checked a further 1,008 effects and 1,792 replays. The [bursts and summaries](evidence/f4/amd64-storage-20261231/pulse-results.json) retain peak request time, total burst duration and physical widths by control database. Rates divide eight by wall time from release to completion. Peak times are the median of eight burst maxima per build.

| Wait per COMMIT | Peak (ms) | Median commits | Median calls/s | Over 1 s | Worst (ms) |
| --- | ---: | ---: | ---: | ---: | ---: |
| None | 45.0 → 51.9 | 4 → 5 | 175.43 → 153.92 | 0 → 0 | 223.4 → 131.4 |
| 20 ms | 145.1 → 141.5 | 5 → 4 | 54.97 → 56.49 | 0 → 0 | 223.3 → 429.3 |
| 180 ms | 954.1 → 600.7 | 4.5 → 3 | 8.38 → 13.32 | 1 → 0 | 1025.9 → 648.9 |
| 250 ms | 1307.4 → 828.1 | 5 → 3 | 6.12 → 9.66 | 8 → 1 | 1477.5 → 1034.4 |
| 400 ms once | 495.5 → 452.6 | 4 → 3 | 16.16 → 17.67 | 0 → 0 | 931.8 → 529.2 |
| Burst 764 | 1271.5 → 1000.1 | 4 → 3 | 6.29 → 8.00 | 8 → 4 | 1388.8 → 1079.9 |
| Burst 765 | 1562.3 → 936.9 | 4 → 3 | 5.12 → 8.54 | 8 → 0 | 1975.1 → 973.2 |

The six-member bound reduced median peak latency for both control databases in both sustained-delay scenarios. With no injected delay the median increased and the maximum fell. With a 20 ms delay the worst case increased. Four bursts still exceeded a second under schedule 764. Fewer sync calls cannot guarantee device response times. Native acceptance on the deployment volume remains necessary.

### Eight concurrent writes after the connection pool changes

Each column shows `40d5627`, `9b16e9e` and `db6c021` in order. All ran the same [fixture](../tests/f43/testdata/postgres/pulse_test.go) after checking the retained binaries from the earlier experiments. Each wait and control combination ran all six orders of the three versions, then repeated in reverse. The 504 independent processes give 12 batches per build in each row. Six preflights are excluded.

Each batch has eight requests. Throughput divides 96 by the sum of 12 batch durations in seconds. CV uses the population standard deviation of batch rates divided by the mean. A batch crosses one second if any request exceeds that limit. The review checked 4,536 effects and acknowledgements, 8,064 replays and rejected 12 types of inconsistent input. See `followup` in the [group and timing data](evidence/f4/amd64-storage-20261231/pulse-results.json).

| Wait | Control | Median peak (ms) | Calls/s | Rate CV (%) | Batches over 1 s |
| --- | --- | ---: | ---: | ---: | ---: |
| None | PG | 90.7 → 97.3 → 103.2 | 70.46 → 88.95 → 64.47 | 43.88 → 55.98 → 46.83 | 0 → 0 → 0 |
| None | SQLite | 101.1 → 94.7 → 130.1 | 76.02 → 79.20 → 57.17 | 23.35 → 44.59 → 59.36 | 0 → 0 → 0 |
| 20 ms | PG | 275.3 → 177.0 → 186.0 | 25.59 → 42.23 → 35.89 | 22.61 → 22.26 → 35.35 | 0 → 0 → 0 |
| 20 ms | SQLite | 273.7 → 181.1 → 175.0 | 28.84 → 44.36 → 41.74 | 14.57 → 20.02 → 20.46 | 0 → 0 → 0 |
| 180 ms | PG | 1624.5 → 707.0 → 657.2 | 4.95 → 11.09 → 11.22 | 5.34 → 11.27 → 15.47 | 12 → 0 → 1 |
| 180 ms | SQLite | 1588.5 → 659.8 → 651.5 | 4.99 → 11.92 → 11.70 | 4.06 → 7.88 → 11.92 | 12 → 0 → 0 |
| 250 ms | PG | 2157.6 → 868.1 → 931.7 | 3.66 → 8.84 → 8.34 | 3.80 → 9.30 → 10.48 | 12 → 2 → 2 |
| 250 ms | SQLite | 2127.9 → 866.5 → 845.2 | 3.75 → 9.23 → 9.41 | 3.04 → 3.91 → 3.92 | 12 → 0 → 0 |
| First 400 ms | PG | 513.0 → 512.4 → 515.4 | 15.11 → 15.73 → 14.70 | 8.48 → 8.23 → 12.16 | 0 → 0 → 0 |
| First 400 ms | SQLite | 504.3 → 511.6 → 520.1 | 15.47 → 15.89 → 14.87 | 6.37 → 5.08 → 10.18 | 0 → 0 → 0 |
| Burst 764 | PG | 2300.4 → 1150.4 → 1074.9 | 3.47 → 6.72 → 7.27 | 2.29 → 10.59 → 6.29 | 12 → 12 → 11 |
| Burst 764 | SQLite | 2264.0 → 1069.2 → 1052.6 | 3.47 → 7.46 → 7.59 | 4.74 → 3.71 → 3.12 | 12 → 12 → 11 |
| Burst 765 | PG | 1967.1 → 1002.1 → 1010.7 | 4.05 → 7.88 → 7.53 | 4.12 → 7.08 → 11.68 | 12 → 6 → 7 |
| Burst 765 | SQLite | 1879.5 → 970.1 → 968.9 | 4.18 → 8.20 → 8.25 | 4.79 → 3.08 → 3.86 | 12 → 4 → 3 |

Compared with mainline, the current version lowered median peak time in 10 of 14 groups, raised throughput in 10 and reduced CV in 2. Batches over one second changed from 96 to 35. Against `9b16e9e`, which also allows six members, the respective counts were 7, 5 and 3. The 12 batches per build and configuration cannot isolate the effect of the first-read limit.

### Does opening the pool early help the first burst?

A [second comparison](evidence/f4/amd64-storage-20261231/initial-burst.json) revisited the case with no injected delay. Each process opened a new PostgreSQL target and saved one record. Each pool then held one connection. The checkout arms borrowed all eight connections concurrently and returned them before the burst. Another arm changed only the current initial read limit from seven to two. The original fixture still recorded physical commits.

Tests used base `40d5627` and current `db6c021`. Each row has 40 processes in four blocks with balanced positions and adjacent orders. The 400 runs checked 3,600 effects, receipts and acknowledgements and 6,400 replays. Ten preflights are separate. Times are individual medians for setup, completing eight calls after barrier release and their sum. The inclusive p95 is the 38th ordered sum. Rates use 320 calls divided by total inclusive time. CV uses each burst’s inclusive rate.

| Control | Arm | Setup ms | Burst ms | Combined ms | Combined p95 ms | Calls/s | CV (%) |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: |
| PostgreSQL | Base | 0.00 | 111.25 | 111.25 | 355.51 | 53.66 | 43.64 |
| PostgreSQL | Base with checkout | 21.41 | 105.00 | 127.43 | 373.86 | 46.78 | 46.04 |
| PostgreSQL | Current | 0.00 | 121.37 | 121.37 | 198.19 | 67.86 | 52.72 |
| PostgreSQL | Current with checkout | 21.67 | 104.27 | 126.62 | 285.99 | 56.40 | 51.02 |
| PostgreSQL | Two initial reads | 0.00 | 110.51 | 110.51 | 395.50 | 64.68 | 58.56 |
| SQLite | Base | 0.00 | 106.17 | 106.17 | 205.62 | 67.73 | 42.16 |
| SQLite | Base with checkout | 23.34 | 93.91 | 118.64 | 313.21 | 57.39 | 41.55 |
| SQLite | Current | 0.00 | 106.53 | 106.53 | 197.96 | 69.76 | 51.46 |
| SQLite | Current with checkout | 21.11 | 91.23 | 122.27 | 208.04 | 64.51 | 44.64 |
| SQLite | Two initial reads | 0.00 | 112.46 | 112.46 | 191.58 | 60.26 | 47.75 |

For PostgreSQL / SQLite controls, checkout beat the current configuration in 20 / 25 bursts, or 14 / 16 after including setup. Inclusive throughput changed by -16.88 / -7.53%. Limiting initial reads to two changed it by -4.68 / -13.62%. Omitting each block in turn gave respective ranges of -8.35% to 1.28%, -20.54% to -3.63%.

Relative to the base, the unprimed current build gained 26.46% / 3.01% in aggregate throughput and had a lower combined p95 in both configurations. Median time and CV were higher in both. This differs from the smaller sample above. Pool wait counters never increased in these bursts. The counters track waiting at capacity and do not include opening connections. Keep on-demand connections and the seven-reader limit so the initial checks alone cannot monopolize all eight slots. No claim about sustained load follows from a first burst.

### Complete comparisons at 32 clients

`9bae452` joined the PostgreSQL inbox watermark lock and receipt insertion. `3906e21` added the optional Redis connection pipeline. `9b16e9e` allowed up to six writes after a long COMMIT. A subsequent fix covered offline readback. Every comparison rebuilt both mainline and candidate on the same runner. The first 5 runs starting at `9b16e9e` used the same HTTP program with SHA-256 `a3a6c062d454d156f84c461cd8e20cc109545d86e038b70989c9eb7f55ca01a7`. The `1fdfb8e`, `b700e73`, `db6c021` program corrected precommit timeout reporting, checked returned connections and limited initial probes to leave room for other transactions. Its SHA-256 is `6819adbea863125139dbba320ab264a18c3f3d004a966f528d4a8aef91ac009b`. The commit policy and budgets are unchanged across these two groups.

| Trial | Control | Clients | Calls/s | Batch p99 (ms) | Rate CV (%) | Higher rate | Worst p99 (ms) | Rate p05 |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| [9bae452](https://github.com/molicherry/Fons/actions/runs/53010165141) | PG | 32 | 593.7 → 600.7 | 67.27 → 65.32 | 2.2 → 2.5 | 16/24 | 75.93 → 82.68 | 568.8 → 571.7 |
| [9bae452](https://github.com/molicherry/Fons/actions/runs/53010165141) | SQLite | 32 | 654.0 → 663.0 | 60.66 → 58.76 | 2.3 → 2.7 | 16/24 | 70.48 → 75.85 | 629.7 → 635.7 |
| [3906e21](https://github.com/molicherry/Fons/actions/runs/53018843308) | PG | 32 | 1020.7 → 1056.8 | 36.65 → 36.11 | 11.2 → 8.0 | 14/24 | 339.49 → 122.86 | 944.5 → 947.2 |
| [3906e21](https://github.com/molicherry/Fons/actions/runs/53018843308) | SQLite | 32 | 1060.9 → 1101.8 | 34.33 → 33.71 | 14.0 → 10.3 | 15/24 | 233.43 → 271.85 | 890.9 → 1020.3 |
| [9b16e9e](https://github.com/molicherry/Fons/actions/runs/53035638795) | PG | 32 | 1003.3 → 1012.6 | 39.84 → 39.23 | 1.7 → 1.8 | 15/24 | 44.22 → 41.57 | 970.6 → 985.7 |
| [9b16e9e](https://github.com/molicherry/Fons/actions/runs/53035638795) | SQLite | 32 | 1058.2 → 1067.0 | 37.38 → 36.51 | 2.2 → 2.4 | 17/24 | 41.81 → 44.49 | 1028.7 → 1038.5 |
| [a856c9c](https://github.com/molicherry/Fons/actions/runs/53050188671) | PG | 32 | 972.0 → 982.3 | 40.75 → 40.55 | 2.8 → 1.7 | 16/24 | 77.09 → 42.99 | 947.6 → 954.4 |
| [a856c9c](https://github.com/molicherry/Fons/actions/runs/53050188671) | SQLite | 32 | 1028.9 → 1038.5 | 38.77 → 37.70 | 2.2 → 2.2 | 14/24 | 43.44 → 43.39 | 990.1 → 1008.0 |
| [bdbdbf5](https://github.com/molicherry/Fons/actions/runs/53055298924) | PG | 32 | 1007.9 → 1016.0 | 39.63 → 38.86 | 2.5 → 1.6 | 16/24 | 42.76 → 41.23 | 966.5 → 990.3 |
| [bdbdbf5](https://github.com/molicherry/Fons/actions/runs/53055298924) | SQLite | 32 | 1058.2 → 1068.3 | 37.38 → 36.48 | 2.4 → 2.1 | 19/24 | 43.18 → 41.64 | 1026.5 → 1041.4 |
| [cc4b657](https://github.com/molicherry/Fons/actions/runs/53059613323) | PG | 32 | 596.0 → 600.9 | 67.07 → 65.46 | 2.4 → 2.6 | 15/24 | 79.41 → 82.29 | 576.6 → 580.8 |
| [cc4b657](https://github.com/molicherry/Fons/actions/runs/53059613323) | SQLite | 32 | 660.2 → 663.9 | 60.05 → 58.60 | 2.4 → 2.2 | 15/24 | 81.09 → 70.28 | 638.8 → 639.6 |
| [e260cc0](https://github.com/molicherry/Fons/actions/runs/53076147237) | PG | 32 | 1041.7 → 1047.1 | 37.66 → 36.58 | 4.4 → 4.4 | 13/24 | 53.48 → 52.54 | 968.4 → 936.5 |
| [e260cc0](https://github.com/molicherry/Fons/actions/runs/53076147237) | SQLite | 32 | 1071.6 → 1135.4 | 35.32 → 34.20 | 9.9 → 4.1 | 20/24 | 352.79 → 54.87 | 978.1 → 1043.3 |
| [1fdfb8e](https://github.com/molicherry/Fons/actions/runs/53090895275) | PG | 32 | 589.7 → 598.9 | 66.49 → 65.36 | 3.5 → 2.1 | 18/24 | 76.83 → 76.20 | 562.0 → 579.8 |
| [1fdfb8e](https://github.com/molicherry/Fons/actions/runs/53090895275) | SQLite | 32 | 655.0 → 655.7 | 59.96 → 59.89 | 3.2 → 3.4 | 12/24 | 76.31 → 84.91 | 624.2 → 610.4 |
| [b700e73](https://github.com/molicherry/Fons/actions/runs/53093375431) | PG | 32 | 728.2 → 745.1 | 50.61 → 49.28 | 12.6 → 12.9 | 14/24 | 218.31 → 356.32 | 632.3 → 582.9 |
| [b700e73](https://github.com/molicherry/Fons/actions/runs/53093375431) | SQLite | 32 | 749.4 → 762.2 | 46.94 → 45.90 | 18.6 → 18.9 | 15/24 | 354.82 → 310.65 | 355.7 → 342.6 |
| [db6c021](https://github.com/molicherry/Fons/actions/runs/53101377832) | PG | 32 | 971.8 → 983.6 | 40.49 → 40.36 | 3.4 → 1.7 | 16/24 | 53.39 → 44.24 | 940.9 → 957.2 |
| [db6c021](https://github.com/molicherry/Fons/actions/runs/53101377832) | SQLite | 32 | 1030.8 → 1039.9 | 38.70 → 37.24 | 1.7 → 2.5 | 18/24 | 41.77 → 51.80 | 1004.4 → 1000.5 |

Among the 16 comparisons with the six-write limit, throughput rose in 16 with changes ranging from 0.10 to 5.95%. The median batch p99 fell in 16 with changes of −1.61 to −0.07 ms. Worst-batch p99 decreased in 11. The rate CV fell in 7 with changes of −5.77 to 0.85 percentage points.

**Three hosted repeats of the current binary.** Each ran both controls at 32 clients. Across the six comparisons against mainline on the same runner, overall throughput increased by 0.10% to 2.32% and median batch p99 fell by 0.07 to 1.46 ms. The fourth lowest rate among 72 batches is p05. It rose in just two comparisons, with changes across all six ranging from −7.82% to +3.17%. Computing CV over each process’s three batch rates and taking the median over 24 processes showed a reduction in four comparisons. Computing CV over all 72 batches showed a reduction in two. Check both the slow batches and variation across processes on the target volume.

Here are results for those two programs with one and eight clients. The [data file](evidence/f4/amd64-storage-20261231/storage-results.json) covers the earlier builds, all loads and the slowest batches.

| Trial | Control | Clients | Calls/s | Batch p99 (ms) | Rate CV (%) | Higher rate | Worst p99 (ms) | Rate p05 |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| [9b16e9e](https://github.com/molicherry/Fons/actions/runs/53035638795) | PG | 1 | 425.1 → 449.6 | 3.12 → 2.94 | 1.5 → 3.4 | 24/24 | 5.59 → 5.27 | 414.0 → 429.4 |
| [9b16e9e](https://github.com/molicherry/Fons/actions/runs/53035638795) | PG | 8 | 970.7 → 972.9 | 10.55 → 10.30 | 2.8 → 4.0 | 13/24 | 14.50 → 16.69 | 926.1 → 912.5 |
| [9b16e9e](https://github.com/molicherry/Fons/actions/runs/53035638795) | SQLite | 1 | 529.1 → 564.6 | 2.68 → 2.53 | 1.5 → 5.1 | 24/24 | 5.05 → 5.49 | 516.5 → 528.6 |
| [9b16e9e](https://github.com/molicherry/Fons/actions/runs/53035638795) | SQLite | 8 | 1011.4 → 1013.8 | 10.53 → 10.46 | 3.5 → 4.9 | 11/24 | 15.51 → 15.64 | 962.7 → 931.6 |
| [a856c9c](https://github.com/molicherry/Fons/actions/runs/53050188671) | PG | 1 | 420.6 → 444.7 | 3.22 → 3.04 | 1.2 → 3.8 | 24/24 | 6.68 → 5.87 | 412.7 → 423.6 |
| [a856c9c](https://github.com/molicherry/Fons/actions/runs/53050188671) | PG | 8 | 947.1 → 953.9 | 10.62 → 10.88 | 3.0 → 3.4 | 16/24 | 22.43 → 17.00 | 897.1 → 892.5 |
| [a856c9c](https://github.com/molicherry/Fons/actions/runs/53050188671) | SQLite | 1 | 522.4 → 556.4 | 2.77 → 2.61 | 1.6 → 4.8 | 24/24 | 5.13 → 6.16 | 511.1 → 521.7 |
| [a856c9c](https://github.com/molicherry/Fons/actions/runs/53050188671) | SQLite | 8 | 987.3 → 998.7 | 10.66 → 11.08 | 3.4 → 3.1 | 17/24 | 14.02 → 14.29 | 923.7 → 952.5 |
| [bdbdbf5](https://github.com/molicherry/Fons/actions/runs/53055298924) | PG | 1 | 427.3 → 450.9 | 3.10 → 3.03 | 1.8 → 3.3 | 24/24 | 5.43 → 5.48 | 417.4 → 430.1 |
| [bdbdbf5](https://github.com/molicherry/Fons/actions/runs/53055298924) | PG | 8 | 972.1 → 978.9 | 10.42 → 10.32 | 3.0 → 3.4 | 16/24 | 14.77 → 15.02 | 913.8 → 917.9 |
| [bdbdbf5](https://github.com/molicherry/Fons/actions/runs/53055298924) | SQLite | 1 | 531.0 → 564.9 | 2.66 → 2.55 | 1.6 → 5.0 | 24/24 | 4.60 → 4.93 | 516.7 → 530.2 |
| [bdbdbf5](https://github.com/molicherry/Fons/actions/runs/53055298924) | SQLite | 8 | 1015.0 → 1026.4 | 10.06 → 10.26 | 3.3 → 4.0 | 19/24 | 16.91 → 15.17 | 946.8 → 972.4 |
| [cc4b657](https://github.com/molicherry/Fons/actions/runs/53059613323) | PG | 1 | 243.0 → 257.6 | 5.49 → 5.28 | 3.4 → 3.5 | 24/24 | 9.14 → 8.81 | 231.8 → 244.0 |
| [cc4b657](https://github.com/molicherry/Fons/actions/runs/53059613323) | PG | 8 | 585.0 → 591.3 | 17.61 → 17.50 | 2.8 → 2.9 | 17/24 | 23.81 → 25.08 | 560.7 → 560.9 |
| [cc4b657](https://github.com/molicherry/Fons/actions/runs/53059613323) | SQLite | 1 | 320.8 → 344.8 | 4.51 → 4.17 | 3.4 → 3.4 | 24/24 | 8.27 → 8.33 | 302.8 → 325.5 |
| [cc4b657](https://github.com/molicherry/Fons/actions/runs/53059613323) | SQLite | 8 | 641.2 → 652.8 | 16.21 → 16.22 | 4.0 → 3.4 | 19/24 | 23.02 → 23.73 | 591.2 → 619.4 |
| [e260cc0](https://github.com/molicherry/Fons/actions/runs/53076147237) | PG | 1 | 464.8 → 479.6 | 2.88 → 2.95 | 5.0 → 2.9 | 21/24 | 8.91 → 9.45 | 432.2 → 451.7 |
| [e260cc0](https://github.com/molicherry/Fons/actions/runs/53076147237) | PG | 8 | 1018.7 → 1035.7 | 10.44 → 10.24 | 4.3 → 5.4 | 16/24 | 18.70 → 37.73 | 943.0 → 944.3 |
| [e260cc0](https://github.com/molicherry/Fons/actions/runs/53076147237) | SQLite | 1 | 581.6 → 595.4 | 2.43 → 2.37 | 4.3 → 6.5 | 18/24 | 6.59 → 6.79 | 540.4 → 499.7 |
| [e260cc0](https://github.com/molicherry/Fons/actions/runs/53076147237) | SQLite | 8 | 1101.0 → 1091.4 | 9.44 → 9.68 | 5.2 → 6.0 | 9/24 | 63.43 → 99.56 | 1006.9 → 1017.3 |
| [1fdfb8e](https://github.com/molicherry/Fons/actions/runs/53090895275) | PG | 1 | 241.1 → 253.7 | 8.44 → 8.30 | 3.7 → 3.8 | 24/24 | 13.86 → 13.94 | 227.0 → 236.5 |
| [1fdfb8e](https://github.com/molicherry/Fons/actions/runs/53090895275) | PG | 8 | 580.3 → 588.8 | 20.27 → 20.18 | 4.1 → 3.2 | 18/24 | 26.86 → 29.16 | 541.5 → 552.6 |
| [1fdfb8e](https://github.com/molicherry/Fons/actions/runs/53090895275) | SQLite | 1 | 309.1 → 337.6 | 7.48 → 6.59 | 7.5 → 3.7 | 24/24 | 253.51 → 14.48 | 293.2 → 317.9 |
| [1fdfb8e](https://github.com/molicherry/Fons/actions/runs/53090895275) | SQLite | 8 | 638.6 → 644.1 | 19.16 → 18.64 | 3.7 → 3.4 | 17/24 | 27.86 → 30.88 | 603.1 → 604.3 |
| [b700e73](https://github.com/molicherry/Fons/actions/runs/53093375431) | PG | 1 | 308.9 → 310.6 | 7.35 → 7.15 | 12.4 → 15.8 | 17/24 | 100.00 → 263.17 | 229.0 → 200.1 |
| [b700e73](https://github.com/molicherry/Fons/actions/runs/53093375431) | PG | 8 | 724.4 → 754.7 | 15.26 → 15.67 | 10.9 → 8.6 | 13/24 | 223.87 → 203.15 | 685.6 → 622.6 |
| [b700e73](https://github.com/molicherry/Fons/actions/runs/53093375431) | SQLite | 1 | 377.7 → 415.4 | 4.89 → 4.78 | 18.2 → 16.3 | 19/24 | 187.17 → 98.61 | 231.2 → 286.1 |
| [b700e73](https://github.com/molicherry/Fons/actions/runs/53093375431) | SQLite | 8 | 761.2 → 808.7 | 14.40 → 14.22 | 16.5 → 11.7 | 14/24 | 278.46 → 197.23 | 420.1 → 668.7 |
| [db6c021](https://github.com/molicherry/Fons/actions/runs/53101377832) | PG | 1 | 417.3 → 439.8 | 3.15 → 3.07 | 0.8 → 3.9 | 24/24 | 5.25 → 6.31 | 410.9 → 420.4 |
| [db6c021](https://github.com/molicherry/Fons/actions/runs/53101377832) | PG | 8 | 942.2 → 950.3 | 10.96 → 10.58 | 3.9 → 3.5 | 18/24 | 15.20 → 16.69 | 895.2 → 894.1 |
| [db6c021](https://github.com/molicherry/Fons/actions/runs/53101377832) | SQLite | 1 | 517.7 → 551.4 | 2.77 → 2.63 | 1.3 → 5.0 | 24/24 | 5.22 → 5.05 | 505.5 → 518.5 |
| [db6c021](https://github.com/molicherry/Fons/actions/runs/53101377832) | SQLite | 8 | 988.2 → 997.9 | 10.49 → 10.71 | 3.2 → 2.9 | 19/24 | 14.58 → 15.50 | 931.8 → 941.0 |

### How much does any one block affect the result?

At 32 clients, leave out each of the six position-balanced blocks in turn and recompute the change on the remaining 60 batches per arm. The first three columns after the database show the full range of those six estimates. A range spanning zero means removing one block can change the direction. This is a sensitivity check. Acceptance still uses all 72 batches.

The last two columns use all 72 batch durations, each covering 192 calls. The first is the square root of the average variance within each three-batch process. The second is the standard deviation of the 24 process means. Their squared values add up to the total variance. These durations do not identify the cause of a pause.

| Program | Pairs | Higher rate | Lower median p99 | Lower worst p99 | Lower CV | Higher rate in all omissions | Lower median p99 in all omissions | Lower CV in all omissions |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| a3a6c062d454 | 10 | 10 | 10 | 8 | 5 | 9 | 10 | 4 |
| 6819adbea863 | 6 | 6 | 6 | 3 | 2 | 4 | 4 | 2 |

| Revision | Control | Rate change (%) | Median p99 change (ms) | Rate CV change (pp) | Within-process SD (ms) | Between-process SD (ms) |
| --- | --- | ---: | ---: | ---: | ---: | ---: |
| `9bae452` | PG | +1.03 to +1.32 | −2.13 to −1.49 | −0.06 to +0.41 | 5.56 → 6.63 | 4.67 → 4.49 |
| `9bae452` | SQLite | +0.89 to +1.80 | −2.40 to −0.80 | +0.03 to +0.63 | 5.54 → 5.83 | 3.99 → 5.47 |
| `3906e21` | PG | −1.16 to +6.37 | −0.83 to −0.33 | −8.28 to +3.83 | 51.26 → 16.29 | 34.53 → 17.59 |
| `3906e21` | SQLite | −0.63 to +7.66 | −0.90 to −0.36 | −7.79 to +1.46 | 43.19 → 31.23 | 46.68 → 22.47 |
| `9b16e9e` | PG | +0.72 to +1.13 | −0.77 to −0.44 | −0.01 to +0.22 | 2.26 → 2.44 | 2.33 → 2.31 |
| `9b16e9e` | SQLite | +0.59 to +1.09 | −1.15 to −0.47 | −0.56 to +0.81 | 3.71 → 3.82 | 2.10 → 2.76 |
| `a856c9c` | PG | +0.52 to +1.37 | −0.47 to −0.12 | −1.32 to −0.21 | 4.24 → 2.14 | 4.38 → 2.55 |
| `a856c9c` | SQLite | +0.70 to +1.20 | −1.23 to −0.89 | −0.22 to +0.22 | 2.67 → 3.22 | 3.14 → 2.73 |
| `bdbdbf5` | PG | +0.36 to +1.05 | −0.91 to −0.48 | −1.34 to −0.26 | 3.77 → 1.80 | 3.25 → 2.50 |
| `bdbdbf5` | SQLite | +0.72 to +1.18 | −1.19 to −0.79 | −0.41 to −0.07 | 3.47 → 3.09 | 2.89 → 2.42 |
| `cc4b657` | PG | +0.41 to +1.17 | −1.69 to −1.37 | −0.50 to +0.39 | 6.31 → 7.51 | 4.55 → 4.53 |
| `cc4b657` | SQLite | +0.21 to +0.84 | −1.62 to −1.16 | −0.36 to +0.11 | 5.66 → 5.41 | 4.75 → 3.56 |
| `e260cc0` | PG | −0.07 to +1.19 | −1.51 to −0.85 | −0.35 to +0.48 | 5.71 → 5.79 | 6.51 → 6.39 |
| `e260cc0` | SQLite | +3.61 to +7.45 | −1.37 to −0.89 | −6.90 to −2.21 | 34.72 → 4.90 | 24.95 → 5.39 |
| `1fdfb8e` | PG | +1.29 to +1.82 | −1.57 to −0.82 | −1.66 to −1.02 | 9.11 → 5.22 | 7.32 → 4.42 |
| `1fdfb8e` | SQLite | −0.35 to +0.40 | −1.09 to +0.64 | −0.20 to +0.82 | 8.42 → 8.32 | 5.70 → 6.00 |
| `b700e73` | PG | +1.78 to +3.11 | −1.74 to −1.18 | −0.10 to +0.91 | 47.20 → 15.86 | 62.80 → 58.45 |
| `b700e73` | SQLite | −3.10 to +6.29 | −2.17 to −0.51 | −2.74 to +3.85 | 66.51 → 76.84 | 64.01 → 70.41 |
| `db6c021` | PG | +0.85 to +1.38 | −0.40 to +0.08 | −2.09 to −0.63 | 5.93 → 2.47 | 4.55 → 2.21 |
| `db6c021` | SQLite | +0.49 to +1.17 | −1.55 to −1.31 | +0.54 to +1.06 | 2.56 → 3.61 | 1.79 → 3.35 |

Across the 16 comparisons with the six-write limit, a higher rate survived every omission in 13 comparisons. A lower median p99 survived in 14 and a lower rate CV in 6.

### Long cycles and WAL on each runner

Activity counts and latency cover 30 minutes of active cycles per profile with eight writes per cycle. Each profile also had a 30-minute idle check. WAL figures come from the HTTP comparisons on the same machine, reported as medians over 24 processes on each side, mainline to candidate. They cover all writes to the isolated cluster, including setup, background work and cleanup.

| Revision | Control | Active cycles | Active p99 (ms) | Max request (ms) | Cycles ≥250 ms | WAL syncs | WAL sync time (ms) |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: |
| `9bae452` | PG | 900 | 16.837 | 26.098 | 0 | 6118.5 → 6112.0 | 888.3 → 878.9 |
| `9bae452` | SQLite | 900 | 14.323 | 20.753 | 0 | 4082.0 → 4057.5 | 608.2 → 604.2 |
| `3906e21` | PG | 900 | 18.408 | 81.236 | 0 | 6118.0 → 6113.0 | 756.4 → 754.7 |
| `3906e21` | SQLite | 900 | 21.734 | 129.470 | 0 | 4080.5 → 4074.5 | 511.3 → 506.9 |
| `9b16e9e` | PG | 900 | 11.093 | 19.766 | 0 | 6116.0 → 6116.5 | 367.7 → 365.6 |
| `9b16e9e` | SQLite | 900 | 9.577 | 11.884 | 0 | 4081.0 → 4081.0 | 249.1 → 252.1 |
| `a856c9c` | PG | 900 | 11.146 | 14.056 | 0 | 6118.0 → 6118.5 | 358.4 → 352.1 |
| `a856c9c` | SQLite | 900 | 9.468 | 11.677 | 0 | 4081.5 → 4079.0 | 244.0 → 245.9 |
| `bdbdbf5` | PG | 900 | 11.079 | 13.503 | 0 | 6118.0 → 6118.0 | 359.2 → 356.0 |
| `bdbdbf5` | SQLite | 900 | 9.401 | 11.890 | 0 | 4079.5 → 4077.0 | 244.3 → 247.0 |
| `cc4b657` | PG | 900 | 16.619 | 24.470 | 0 | 6120.0 → 6107.0 | 812.5 → 810.7 |
| `cc4b657` | SQLite | 900 | 13.843 | 17.787 | 0 | 4083.0 → 4056.0 | 548.5 → 539.1 |
| `e260cc0` | PG | 900 | 14.548 | 77.297 | 0 | 6118.5 → 6114.5 | 739.7 → 750.0 |
| `e260cc0` | SQLite | 900 | 9.422 | 124.420 | 0 | 4081.0 → 4077.0 | 496.9 → 505.3 |
| `1fdfb8e` | PG | 900 | 19.062 | 27.678 | 0 | 6121.5 → 6086.5 | 1087.1 → 1055.0 |
| `1fdfb8e` | SQLite | 900 | 15.746 | 27.101 | 0 | 4083.5 → 4012.0 | 723.2 → 691.6 |
| `b700e73` | PG | 900 | 53.647 | 197.615 | 0 | 6117.0 → 6097.5 | 1014.6 → 1053.0 |
| `b700e73` | SQLite | 900 | 71.338 | 319.820 | 2 | 4081.0 → 4052.5 | 614.3 → 599.4 |
| `db6c021` | PG | 900 | 11.318 | 14.799 | 0 | 6118.0 → 6118.0 | 361.4 → 355.7 |
| `db6c021` | SQLite | 900 | 9.663 | 11.849 | 0 | 4081.0 → 4079.5 | 249.4 → 246.4 |

Each of the 16 hosted profiles with the six-write limit passed 900 active cycles. Their p99 ranged from 9.401 to 71.338 ms and their maxima from 11.677 to 319.820 ms. Each independent archive review also rejected 38 altered inputs.

### Do the slowest batches cluster in a process?

The [underlying rows](evidence/f4/amd64-storage-20261231/wal-results.json) cover the eight completed hosted comparisons above. Each cell runs from mainline to candidate. Each program had 24 processes with three 32-client batches each. We counted batches reaching 250 ms p99 and the number of processes containing them. This is a diagnostic threshold. For each set of 24 processes we calculated Spearman rank correlation between maximum p99 across the three batches and cumulative cluster WAL sync time during the process.

| Revision | Control | Batches / processes at 250 ms p99 | Worst batch p99 (ms) | WAL sync for that process (s) | Rank correlation |
| --- | --- | ---: | ---: | ---: | ---: |
| `9b16e9e` | PG | 0/0 → 0/0 | 44.220 → 41.567 | 0.379 → 0.399 | 0.211 → 0.250 |
| `9b16e9e` | SQLite | 0/0 → 0/0 | 41.815 → 44.492 | 0.264 → 0.253 | 0.156 → 0.057 |
| `a856c9c` | PG | 0/0 → 0/0 | 77.089 → 42.994 | 0.346 → 0.348 | 0.191 → -0.034 |
| `a856c9c` | SQLite | 0/0 → 0/0 | 43.439 → 43.386 | 0.257 → 0.246 | 0.036 → 0.055 |
| `bdbdbf5` | PG | 0/0 → 0/0 | 42.757 → 41.230 | 0.363 → 0.348 | 0.276 → 0.101 |
| `bdbdbf5` | SQLite | 0/0 → 0/0 | 43.181 → 41.644 | 0.245 → 0.240 | 0.120 → 0.165 |
| `cc4b657` | PG | 0/0 → 0/0 | 79.414 → 82.289 | 0.810 → 0.822 | -0.268 → 0.030 |
| `cc4b657` | SQLite | 0/0 → 0/0 | 81.087 → 70.276 | 0.540 → 0.542 | 0.103 → 0.020 |
| `e260cc0` | PG | 0/0 → 0/0 | 53.483 → 52.544 | 0.799 → 0.751 | -0.013 → 0.159 |
| `e260cc0` | SQLite | 1/1 → 0/0 | 352.793 → 54.870 | 0.774 → 0.534 | 0.209 → 0.383 |
| `1fdfb8e` | PG | 0/0 → 0/0 | 76.825 → 76.197 | 1.148 → 1.131 | 0.330 → -0.109 |
| `1fdfb8e` | SQLite | 0/0 → 0/0 | 76.310 → 84.907 | 1.458 → 0.704 | 0.250 → 0.136 |
| `b700e73` | PG | 0/0 → 3/1 | 218.315 → 356.316 | 6.561 → 5.071 | 0.387 → 0.319 |
| `b700e73` | SQLite | 3/3 → 2/2 | 354.816 → 310.655 | 2.207 → 2.121 | 0.668 → 0.747 |
| `db6c021` | PG | 0/0 → 0/0 | 53.393 → 44.237 | 0.359 → 0.351 | 0.027 → 0.020 |
| `db6c021` | SQLite | 0/0 → 0/0 | 41.771 → 51.799 | 0.248 → 0.248 | -0.150 → 0.230 |

At `b700e73` all three candidate PG batches in the second measured process reached 356.316, 348.295, 315.324 ms p99 respectively. The corresponding mainline process accumulated more WAL sync time yet had a lower worst batch p99. Under SQLite all five slow batches occupied the second position in their process, three on mainline and two on the candidate. Correlations ranged from -0.268 to 0.747. The process totals include other concurrency levels, background work, setup and teardown. The independent file sync check covered a different time interval. These figures cannot locate a specific slow request.

### Variation at one client

Split the 72 batches of each candidate by [position in the process](evidence/f4/amd64-storage-20261231/position-results.json). Each rate is the median across 24 processes at that position. The variance share divides the population variance of the three position means by that of all 72 rates. The final column is a [sensitivity check](evidence/f4/amd64-storage-20261231/serial-results.json). The 192 requests in a batch are sequential. Substitute its p99 for its longest call and recalculate its elapsed time and rate. The official measurements retain every observation.

| Revision | Control | Three median rates (calls/s) | Slowest in batch 2 | Fastest in batch 3 | Variance by position (%) | Measured CV (%) | CV using p99 (%) |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: |
| `9b16e9e` | PG | 446.2 / 434.3 / 470.0 | 24/24 | 24/24 | 93.2 | 3.40 | 3.36 |
| `9b16e9e` | SQLite | 564.8 / 532.4 / 600.1 | 24/24 | 24/24 | 92.7 | 5.07 | 5.04 |
| `a856c9c` | PG | 439.8 / 428.7 / 467.5 | 24/24 | 24/24 | 92.1 | 3.78 | 3.72 |
| `a856c9c` | SQLite | 557.9 / 527.8 / 591.4 | 23/24 | 23/24 | 88.2 | 4.80 | 4.73 |
| `bdbdbf5` | PG | 449.5 / 436.0 / 468.4 | 24/24 | 24/24 | 86.1 | 3.33 | 3.30 |
| `bdbdbf5` | SQLite | 564.3 / 535.1 / 601.4 | 23/24 | 23/24 | 86.8 | 5.05 | 5.00 |
| `cc4b657` | PG | 246.1 / 265.7 / 262.2 | 0/24 | 9/24 | 88.3 | 3.50 | 3.37 |
| `cc4b657` | SQLite | 330.3 / 351.1 / 355.2 | 0/24 | 16/24 | 85.4 | 3.43 | 3.21 |
| `e260cc0` | PG | 490.3 / 474.6 / 481.8 | 15/24 | 9/24 | 20.2 | 2.95 | 2.94 |
| `e260cc0` | SQLite | 635.4 / 596.7 / 591.6 | 12/24 | 1/24 | 18.6 | 6.48 | 5.84 |
| `1fdfb8e` | PG | 243.9 / 260.1 / 261.5 | 0/24 | 15/24 | 71.6 | 3.80 | 3.79 |
| `1fdfb8e` | SQLite | 325.5 / 347.6 / 341.7 | 0/24 | 9/24 | 57.9 | 3.73 | 3.67 |
| `b700e73` | PG | 339.3 / 349.2 / 338.1 | 4/24 | 6/24 | 1.6 | 15.80 | 13.52 |
| `b700e73` | SQLite | 452.6 / 455.4 / 485.6 | 14/24 | 17/24 | 8.6 | 16.26 | 12.16 |
| `db6c021` | PG | 433.9 / 424.2 / 464.1 | 23/24 | 24/24 | 92.1 | 3.90 | 3.84 |
| `db6c021` | SQLite | 551.0 / 521.7 / 588.3 | 24/24 | 24/24 | 94.8 | 4.96 | 4.92 |

At `9b16e9e`, all 24 processes of each profile ran slowest in the second batch and fastest in the third. With SQLite control the rate CV changed from 5.07% to 5.04% under the substitution. A repeatable shift between positions accounts for much of the variation on that runner. This exact order held for all processes in 5 of the 16 rows above.

The order changed at `cc4b657`. The separate file sync p99 was 0.288 ms on that runner compared with 0.141 ms on the preceding machine. None of its 48 candidate processes ran slowest in the second batch. Across the 16 comparisons above, position accounted for 1.6% to 94.8% of candidate rate variance. Subtract each position mean and divide the residual standard deviation by the overall mean. This measure fell below mainline in 9 comparisons. Neither a single slow request nor a fixed position explains the pattern across runners.

The existing [A12 results](evidence/f4/amd64-storage-20261231/seeded-results.json) offer another observation at the same revisions. A12 first wrote 10,000 journaled records over HTTP. F2 seeded its records directly in SQL. Taking one standard and one extended result per profile and run, 3 of 32 processes ran slowest in the second batch and fastest in the third. The drivers and initial states differ, so the two samples cannot be pooled or used to identify a cause.

### Does foreground speed follow the first event poll?

Two temporary timing builds each for `40d5627` and `cc4b657` used the pinned F2 HTTP client. One build on each side deferred the first call to the event worker by 125 ms. The recurring interval remained 250 ms. The normal initial check can find an empty stream before the first write, in which case the next check occurs later than the delayed one. The [96 processes](evidence/f4/amd64-storage-20261231/turns-results.json) each used a new database and confirmed 2,016 effects with zero worker errors. Every four-process block ran all builds, with positions and neighboring pairs balanced over each set of four blocks. PostgreSQL synchronous commit, fsync and full-page writes were enabled throughout. tmpfs has no persistent disk and cannot qualify a deployment.

The table compares the timing builds of `cc4b657` in normal → delayed order. Values are medians across processes. Within each process and client count, rate uses 576 measured calls, CV uses the three rates and p99 uses the median of three percentiles. First delivery is the start of the first inbox call relative to the first Host invocation. The window ends at the later of the last inbox call and the last Host invocation. It excludes final ACK and process teardown.

**The first development disk series failed.** After 22 processes verified 44,352 effects, process 23 stopped. The normal timing build of `cc4b657` with PostgreSQL control had no call errors for its 192 requests in the second batch at 32 clients. The p95 reached 1,040.59 ms and the p99 reached 1,042.85 ms. The driver stopped before saving the stage trace. These partial results remain separate from the table below.

All four programs and the client stayed byte-identical for a full repeat on the development disk. We started all 32 processes again from the first block and added independent guest observations. All 64,512 effects were confirmed. During the repeat the largest increment in cumulative flush time between samples was 581 ms. The longest sampling interval was 196.583 ms. These machine-wide counters cannot locate the earlier stall.

| Volume | Control | Processes per arm | First delivery (ms) | 1 client CV (%) | 1 client calls/s | 32 clients calls/s | 32 clients p99 (ms) | Window (s) |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| tmpfs | PG | 8 | 192.3 → 95.9 | 23.5 → 22.6 | 91.1 → 117.8 | 333.4 → 316.9 | 111.0 → 134.0 | 15.64 → 13.46 |
| tmpfs | SQLite | 8 | 215.0 → 92.3 | 21.2 → 26.7 | 156.4 → 139.6 | 382.9 → 319.1 | 131.5 → 148.8 | 9.48 → 10.58 |
| Development | PG | 4 | 171.9 → 167.2 | 15.4 → 20.2 | 100.7 → 70.2 | 265.4 → 182.3 | 188.5 → 282.2 | 18.51 → 27.45 |
| Development | SQLite | 4 | 222.8 → 78.2 | 14.3 → 19.7 | 96.5 → 88.4 | 239.1 → 231.8 | 180.6 → 166.2 | 17.53 → 15.50 |

For the regular timing build of `cc4b657`, classify each one-client invocation by whether the event worker was in a turn at entry. Compare the two sets within each batch with at least 24 calls per state. The table reports medians of the active-minus-idle differences. Calls starting during an event turn had a higher median duration in 62 of 63 comparable batches out of 72. The scope is Host execution. Client time falls outside the interval.

| Volume | Control | Eligible batches | Higher median | Difference p50 (ms) | Difference p95 (ms) | Cache p50 difference (µs) |
| --- | --- | ---: | ---: | ---: | ---: | ---: |
| tmpfs | PG | 24/24 | 24 | 0.899 | 1.378 | -1.287 |
| tmpfs | SQLite | 24/24 | 23 | 0.758 | 2.532 | 0.029 |
| Development | PG | 3/12 | 3 | 0.455 | 1.461 | -3.120 |
| Development | SQLite | 12/12 | 12 | 1.261 | 0.499 | -2.323 |

Keep the current first poll. After the change, median throughput at 32 clients fell in all four candidate comparisons. The median p99 increased in three. With PostgreSQL control on the development disk, only three of twelve one-client batches provided enough observations in both worker states. The timings show that background and foreground work can overlap. They cannot attribute the position pattern on another runner to this overlap. These temporary builds never replace uninstrumented measurements or change the release gate.

### Repeating the same builds across machines

The [individual series](evidence/f4/amd64-storage-20261231/hosted-turns.json) cover four pairs of runs. The first pairs a local `cc4b657` preflight with a hosted `e260cc0` run. The other three use the storage implementation at `1fdfb8e`. The timing programs, original programs, client and budget digests match across machines within each pair. Hosted runs restarted their isolated services on the same runner after the original workload. Each series used 64 separate processes with 2,016 confirmed effects each, totaling 1,032,192 effects.

The table compares the candidate with normal timing → a 125 ms delay before the first poll. Each cell is the median of eight processes. Per process, use total time across three batches for throughput, median batch p99 and the population CV of the three rates. The last column counts batches with a higher median duration during event work over comparable batches at the original timing. Each state needs at least 24 calls.

| Revision | Location | Control | First delivery (ms) | CV at 1 (%) | Requests/s at 32 | p99 at 32 (ms) | Slower during event work |
| --- | --- | --- | ---: | ---: | ---: | ---: | ---: |
| `cc4b657` | tmpfs | PG | 191.9 → 67.8 | 14.2 → 10.8 | 312.3 → 280.4 | 150.1 → 169.8 | 23/24 |
| `cc4b657` | tmpfs | SQLite | 221.5 → 99.6 | 18.6 → 14.7 | 388.7 → 337.5 | 157.6 → 123.1 | 21/24 |
| [e260cc0](https://github.com/molicherry/Fons/actions/runs/53076147237) | hosted | PG | 232.5 → 110.2 | 2.9 → 5.8 | 1051.2 → 1075.6 | 37.1 → 36.6 | 13/13 |
| [e260cc0](https://github.com/molicherry/Fons/actions/runs/53076147237) | hosted | SQLite | 238.4 → 113.9 | 3.9 → 5.8 | 1122.0 → 1154.8 | 34.1 → 33.3 | 8/8 |
| `1fdfb8e` | tmpfs | PG | 166.3 → 91.7 | 15.7 → 16.9 | 332.6 → 294.6 | 129.9 → 150.7 | 23/24 |
| `1fdfb8e` | tmpfs | SQLite | 216.1 → 102.9 | 9.9 → 24.3 | 405.3 → 266.9 | 109.2 → 182.1 | 22/24 |
| [1fdfb8e](https://github.com/molicherry/Fons/actions/runs/53090895275) | hosted | PG | 224.3 → 101.6 | 3.7 → 2.7 | 599.3 → 599.3 | 65.2 → 64.9 | 24/24 |
| [1fdfb8e](https://github.com/molicherry/Fons/actions/runs/53090895275) | hosted | SQLite | 233.2 → 105.1 | 3.2 → 3.0 | 670.8 → 659.2 | 58.1 → 59.3 | 23/23 |
| `b700e73` | tmpfs | PG | 193.9 → 82.5 | 11.8 → 18.2 | 294.7 → 332.0 | 169.8 → 134.1 | 21/24 |
| `b700e73` | tmpfs | SQLite | 214.1 → 103.8 | 14.1 → 20.0 | 307.7 → 271.4 | 156.4 → 150.1 | 23/24 |
| [b700e73](https://github.com/molicherry/Fons/actions/runs/53093375431) | hosted | PG | 227.8 → 107.2 | 3.7 → 4.0 | 811.1 → 823.9 | 47.7 → 48.8 | 15/15 |
| [b700e73](https://github.com/molicherry/Fons/actions/runs/53093375431) | hosted | SQLite | 236.3 → 112.0 | 6.0 → 5.4 | 870.7 → 913.4 | 46.9 → 41.7 | 16/16 |
| `db6c021` | tmpfs | PG | 188.6 → 80.8 | 12.2 → 16.2 | 260.2 → 226.6 | 169.8 → 195.4 | 23/24 |
| `db6c021` | tmpfs | SQLite | 210.2 → 102.6 | 19.1 → 14.1 | 250.1 → 311.0 | 185.3 → 189.1 | 23/24 |
| [db6c021](https://github.com/molicherry/Fons/actions/runs/53101377832) | hosted | PG | 233.5 → 109.8 | 3.7 → 3.0 | 981.8 → 1002.9 | 40.5 → 39.5 | 16/16 |
| [db6c021](https://github.com/molicherry/Fons/actions/runs/53101377832) | hosted | SQLite | 237.4 → 114.5 | 4.6 → 4.8 | 1035.4 → 1047.6 | 38.0 → 37.1 | 16/16 |

Delaying the first poll lowered the single-client rate CV in 7 of 16 comparisons. At 32 clients it raised throughput in 8 and lowered p99 in 9. Among the 8 hosted comparisons, 4 had lower single-client variability and 6 had higher throughput at 32 clients. With normal timing, 323 of 384 batches qualified for comparison and 310 had a higher median duration during event work. The within-batch association alone cannot predict the overall effect of changing the schedule.

### Eight simultaneous timeouts

The [first hosted run of `e260cc0`](https://github.com/molicherry/Fons/actions/runs/53076147237/attempts/1) passed standard F3 and failed in cycle 864 of the extended SQLite-control run. The previous cycle peaked at 14.184 ms. The highest value over the preceding 863 cycles was 173.156 ms. All eight requests failed with times from 3,001.966 to 3,002.211 ms. The last resource sample was from cycle 860. The old report lacked HTTP status and wait locations. It cannot tell us whether the writes committed, a table was blocked or the disk stalled.

[Isolated controls](evidence/f4/amd64-storage-20261231/cycle-results.json) issued eight concurrent requests in one session on a temporary test build and blocked publisher permits, the record table or the receipt table separately. Each process ran one short batch. With a table locked, either a server cancellation or a closed transaction could surface first after the deadline. The original adapter returned ten HTTP 500 responses. After correcting the classification, all 256 requests under the two table locks returned HTTP 504. The actual record count was zero after release. Losing the response to COMMIT or losing ownership still requires reconciliation by original operation ID.

The first replay stopped in process 18 when the worker error count increased. Final delivery was unverified. Later experiments kept both the first and final error observations. In 18 processes per variant, 80 checkouts encountered closed sessions with the original pool. Four bad connections reached waiting workers. Return validation discarded 138 sessions. No bad connection reached a worker, though one worker still timed out.

### Keeping room for ordinary transactions

With return validation enabled on both variants, we made eight requests wait for the receipt table. After 1.6 seconds, an unrelated read on the same store had a 600 ms test deadline. All 18 reads timed out with no cap on initial probes. With seven slots, all 18 succeeded with a median of 3.423 ms and a maximum of 70.970 ms. The worker error counts were nine and zero. Each variant confirmed 144 operations after release and replay. Ordinary transactions share the remaining connection.

On the final build, 96 requests succeeded with no wait or a 60 ms hold. The timing gate still rejected 48 successful requests after a 1.5 s hold on both publisher permits. Holding the permits, record table or receipt table through the deadline produced 144 HTTP 504 responses. The sampled publisher queue had eight, six or zero waiters, respectively. Another 32 table lock trials found no receipts for the 256 original IDs on release. Two submissions per ID produced 256 records and 256 acknowledgements. All publisher permits were returned. The first status read found worker errors in 0 processes. No trial had a further increase through final delivery.

The only variable in this table is the limit on initial reads, from eight to seven. With no injected stalls, 100 processes including four for calibration confirmed 201,600 effects on tmpfs using the fixed client. In each block of four orders, each build and control store combination occupied each position once. The last columns compare total throughput and median batch p99 separately in each block.

| Control | Clients | Calls/s | Rate CV (%) | Median batch p99 (ms) | Worst batch p99 (ms) | Faster blocks | Lower p99 blocks |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| PG | 1 | 105.7 → 117.9 | 30.9 → 34.9 | 32.3 → 33.1 | 263.4 → 106.6 | 5/6 | 4/6 |
| PG | 8 | 317.0 → 325.5 | 33.0 → 32.4 | 50.2 → 40.7 | 209.2 → 254.4 | 4/6 | 4/6 |
| PG | 32 | 335.6 → 351.4 | 26.9 → 29.3 | 126.0 → 121.5 | 326.1 → 349.1 | 3/6 | 4/6 |
| SQLite | 1 | 149.8 → 143.1 | 36.6 → 35.6 | 25.1 → 29.9 | 181.7 → 159.6 | 3/6 | 2/6 |
| SQLite | 8 | 332.5 → 323.7 | 32.6 → 34.8 | 50.0 → 52.8 | 359.0 → 332.3 | 4/6 | 3/6 |
| SQLite | 32 | 328.2 → 367.1 | 34.1 → 32.7 | 136.5 → 106.6 | 332.5 → 359.4 | 5/6 | 5/6 |

With 32 clients, median batch p99 fell for both profiles and worst batch p99 rose for both. Omitting one block at a time gave throughput changes of −1.28% to +7.99% with PG and +7.49% to +17.04% with SQLite. SQLite single-client throughput fell in all six recalculations. We chose seven slots to keep unrelated reads moving under contention. These tmpfs results still require separate workload tests on the intended volume.

## Optional Redis cache

In the local A09-05 run at `9bae452`, the SQL write and receipt confirmed revision 2 while the display still hit revision 1. Three of 20 isolated reruns failed. In 24 more trials with timing enabled, four missed cache updates on replay took 25.142–32.593 ms, exceeding the 25 ms allowance. At `3906e21` each new connection sends five read-only checks in one round trip. The client must validate every reply before accessing a projection.

The [connection comparison](evidence/f4/amd64-storage-20261231/cache-results.json) used a local Linux socket and Redis 8.0.2. Each pair used two new connections, alternating which implementation ran first. Each series kept 1,024 pairs after 16 warm-up pairs. First-command time includes opening the connection, checking the endpoint and running `EXISTS`. Each cell compares separate commands with the pipeline. Times are in milliseconds.

| Run | Five checks p99 | First command p99 | Slowest first command | First commands taking at least 25 ms |
| --- | ---: | ---: | ---: | ---: |
| Normal 1 | 14.99 → 5.02 | 19.63 → 11.54 | 33.44 → 70.33 | 2 → 3 |
| Normal 2 | 12.73 → 5.56 | 16.08 → 10.02 | 36.51 → 51.67 | 4 → 2 |
| Race detector | 15.21 → 5.34 | 20.00 → 15.00 | 57.81 → 143.30 | 6 → 3 |

All three series had lower p99 and higher maxima. A single operation can still exceed the cache budget. Check SQL and the receipt for the write outcome. The pause test now reads the actual field directly, with no SQL fallback or refill. Only unavailability or a deadline permits the test to log the error and try one more direct read. Each read has a 75 ms limit. A miss or an invalid value fails immediately. One subsequent replay must return a byte-identical receipt, leave exactly one SQL update and yield a real cache hit for revision 2.

The revised pause test passed 40 successive runs with the race detector. The slowest write response took 129.159 ms against the original 150 ms limit. The first direct read was unavailable on run 31 and reconnection succeeded. Across three repetitions all 54 Redis adapter and 63 related workspace cases passed, including checks for incorrect eviction, persistence or memory settings, insufficient permissions and an endpoint holding durable facts. The Host gained no retries.

### Reading a cold field

The first Linux F2 run at `cc4b657` failed `TestConcurrentProjection/postgres`. Both display responses carried SQL revision 2, while the second required an actual Redis hit. Only one whole host sample fit within the 250 ms before the failure message. During 101 ms there was no block device activity or CPU throttling, and the guest reported 25.9% steal time. The sample cannot identify which call stalled.

The unmodified test passed 40 repetitions on each database. Each of 64 further repetitions per database timed the two lookups and the conditional refill separately under the race detector. On PostgreSQL, the initial miss, refill including the authoritative reread, and subsequent hit took at most 4.072, 22.780 and 6.479 ms. Redis paused for either lookup and an interrupted SQL reread all reproduced the same failure assertion in **24 of 24** [negative controls](evidence/f4/amd64-storage-20261231/display-results.json). The reported revision alone cannot establish which event happened in the first run. The test still requires an actual hit. No retry or longer deadline was added to the Host. All 202 F2 cases and subcases passed on a complete rerun of the same revision.

## Which production checks ran

The [seven conditions](f4-3.md) stay open. `--require-public` must reject the candidate and report each one. The [source contract](f4-freeze.md) remains a preview. ARM64 is deferred on both systems.

| Condition | Evidence reviewed | Still required |
| --- | --- | --- |
| Distribution rights | Rechecked the dependency inventory, 28 Go and 36 npm selections, 14 programs and ten notice sets with 41 original texts per set. | Maintainer approval for Fons and every distributed component. |
| Module and origin | Built the exact module twice. Verified the download from a file proxy with fresh caches and locked client checksums. Checked the same module identity on both systems. | Confirm control of names and recovery contacts. Exercise the chosen public source and checksum service. |
| Compatibility | Rechecked the Go exports, processor ABI, Web lock, unchanged notebook application and Releasebook migration. | Approve the public contract, version and deprecation policy. Test the exact public inputs. |
| Trust | Bound the six archive hashes and lengths to two generations of test keys. Verified 185,080,534 bytes, two interruption points, one winner among concurrent writers and recovery with both signers offline. Rejected 22 cases including a withdrawal during retrieval. | Independent custodians, trusted time, backups, witnessed checkpoints and revocation in deployment. |
| Release bytes | Matched two historical bundles, four application kits and four original CI archives. Rebuilt a separate installer for one SDK transition and tested it on both amd64 systems. | Select new immutable production inputs and approve the support matrix for those bytes. |
| Target coverage | Reviewed A01–A12 within each platform's scope. Linux E01–E08 reused 32 native cases. Windows also exercised the independent module. | The four-target requirement still includes two deferred ARM64 systems. |
| Media and keys | Restored two key generations, checked wrong, missing and mismatched keys, replay and rollback, and exercised guest media failures. | Operational keys, external writers, physical media loss and on-site reconciliation remain deployment checks. |

### Application transition

The [native installer checks](https://github.com/molicherry/Fons/actions/runs/53101377888) used `db6c021`. The reviewed installer opened the original revision 1 package. Both the original and regular installers refused the new revision 2 input. Only the separate exercise build accepts the two selected manifests with their own dependency locks. Five interruption cases reused the original process tests.

The ledger had 12 receipts at install, 13 after upgrade and restart, 12 after reconciled rollback and 12 after exact reinstallation. The rollback required a digest for the current data and a reconciliation record. Both snapshots survived. Each system also ran 12 workload batches with the public notebook client. The application checked 5,904 rows and 1,872 receipts with zero errors. Independent review checked the parent report, build profiles and Windows counter measurements.

The [first Windows job](https://github.com/molicherry/Fons/actions/runs/53090895264/attempts/1) at `1fdfb8e` exited during the interruption test. Its original driver lost the test location. After adding diagnostics that exclude paths, [round ten](https://github.com/molicherry/Fons/actions/runs/53093375473/attempts/1) at `b700e73` reported access denied on the initial installation, before the child process that interrupts the upgrade had started. A [complete repeat](https://github.com/molicherry/Fons/actions/runs/53093375473/attempts/2) at the same revision passed 16 rounds. Neither failure identified the system call.

The live Windows installer may briefly wait on access or sharing errors only when moving a fresh root without replacement. At most six waits total 630 ms of scheduled backoff. Check directory identity, permissions and destination absence on every attempt. The [native handle tests](../tooling/internal/install/publish_windows_test.go) cover release, persistent contention, stage substitution and a competing destination. The installer never repeats the installation, migration or application probes.

At `db6c021`, local Linux, [hosted Linux](https://github.com/molicherry/Fons/actions/runs/53101377888/job/164434920421) and [Windows](https://github.com/molicherry/Fons/actions/runs/53101377888/job/164434920725) each passed 16 rounds and 80 cuts. Each round verified both package hashes, the parent and all five subtests. The move wait counters stayed at zero on all three systems during the actual installations. The controlled tests establish how the installer handles contention. They cannot identify the cause of the earlier failures.

The [first Windows run](https://github.com/molicherry/Fons/actions/runs/53186359646/attempts/1) at `5a02eea` stopped during historical kit reproduction. The original `40d5627` command for `TestProcessRecovery` returned 1 without reporting a subtest. This job had yet to exercise the current installer. A [repeat with the same inputs](https://github.com/molicherry/Fons/actions/runs/53186359646/job/164705357785) passed. The cause of the first failure remains unknown.

At `aeb513f`, the historical command uses [the same event checker](../tests/f43/installer_events.py) after a failure. Both the historical and current tools passed all five cuts on Linux with the two retained packages. Giving each the first package again as an upgrade identified `after-copy`, `manager_test.go:38` and `revision`. Another 87 event mutations were rejected. The current installer completed another 16 rounds and 80 cuts each on [Linux](https://github.com/molicherry/Fons/actions/runs/53188316453/job/164707596482) and [Windows](https://github.com/molicherry/Fons/actions/runs/53188316453/job/164707596370). On Windows, moving the directory required no waits for access or sharing violations.

## Native review of the committed revision

These checks use `db6c021`. Each column counts tests within one suite, including subtests and reused coverage. The counts cannot be added to estimate distinct features. Windows ran on Server 2022 and Linux on the development VM. The hosted Linux endurance workflow is listed separately. The [F0-E04 prototype](f0-prototypes.md) has a partial Linux amd64 result. The separate [F3 E04](f3-application.md) application check covers external access and authorization.

| System | F1 | F2a | F2 | F3 maintenance | Default bytes | Default packages |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Linux amd64 | 315 | 452 | 209 | 333 | 8,122,633 | 151 |
| Windows amd64 | [298](https://github.com/molicherry/Fons/actions/runs/53101377828) | [439](https://github.com/molicherry/Fons/actions/runs/53101377882) | [167](https://github.com/molicherry/Fons/actions/runs/53101377883) | [313](https://github.com/molicherry/Fons/actions/runs/53101377883) | 7,785,472 | 168 |

Against the same-platform F2 build at `40d5627`, default programs match byte for byte. Package lists match for all four profiles. The web, data and full builds grew by 4,096, 45,056 and 49,152 bytes on Linux and 512, 54,784 and 54,272 bytes on Windows. There are no additional default background tasks, plugin engines or service dependencies.

The [native client jobs](https://github.com/molicherry/Fons/actions/runs/53101377888) and local build produced the same `v0.0.0-20270101063448-db6c021c958f` with module checksum `h1:7ehBUthYNGbmbiRfXpL5viKGQ5fPC6WCwMljxFVy764=`. The proxy check used locked files. The version identifies the tested input only.

The first combined Linux race run stopped after 867 passing checks without a final exit result. It is excluded. A fresh run passed 943 checks in 26 packages with zero failures and zero skips. Separate PostgreSQL cluster tests covered 15 crash and link scenarios twice each, excluding the two parent passes. The guest media suite exercised 11 general power cuts, five I/O errors and four space failures plus seven PostgreSQL power cuts and four PostgreSQL I/O errors. See the [diagnostic results](evidence/f4/amd64-storage-20261231/recovery-results.json).

### Independent application and reused evidence

The [independent project](../examples/notebook) passed E01–E08 on Linux. Its [reference list](../tests/f3/notebook_reuse.json) covers A01–A09, A11 and A12. The 43 references below resolve to 32 distinct existing checks. A10 uses separate native evidence. Linux and Windows each supplied 14 observations covering six event handoffs, two interrupted publishers, two sequence allocations and four group reconciliations. Both platforms also verified recovery of running tasks on PostgreSQL and SQLite. The [reviewer](../tests/f3/review_notebook.py) matches native reports, binary digests and race tests. Reuse adds no extra test credit. Linux processor references use a [complete hosted rerun of the same revision](#processor-endurance-and-stage-timings). The workspace and notebook observations come from the development host.

| Case | Capability | Observation | References |
| --- | --- | --- | ---: |
| E01 | Public assembly | The independent notebook registers `catalog` and `notes` using the public SDK and upgrades after restart. | 4 |
| E02 | Workloads | Across 12 batches, 432 reads, 1,872 receipts and 5,904 rows reconciled. With 32 slots held separately, the next request was denied in 6 microseconds and succeeded after release. | 4 |
| E03 | Data ownership | Application migrations and retention removed two old entries. Four original receipts replayed and the catalog was unchanged. | 6 |
| E04 | Independent ingress | CLI access checks cover revocation, cancellation and expiry. Browsers also rejected sessions from the other instance. | 6 |
| E05 | Isolation | One process replayed revision 1 after interruption while its peer reached revision 2. | 7 |
| E06 | Presentation | The headless app ran alone. The CLI and React editor in Chromium alternated four writes and obtained four receipts. | 6 |
| E07 | Composition | Checked linked packages, six independent idle processes and the exact default Host bytes. | 3 |
| E08 | Upgrades and rollback | At the interruption point both migrations refused the old program. The code-only upgrade still allowed it. All three resumed and retained rollback copies. Eight incompatible inputs were rejected. | 7 |

### Local processor results

The default and optional processor programs match `40d5627` byte for byte. The local VM has a four-CPU quota on five virtual CPUs. The following observations are separate from the HTTP workspace measurements.

* At `5b98da3` the three-stage Wasm chain fell to 13.98 calls/s in one case and reached 265.36 ms p95 in another. The minimum was 20 calls/s and the maximum p95 was 250 ms. All three isolated reruns and a complete repeat passed. The slowest case in that repeat sustained just 20.009 calls/s.
* At `9bae452` the built-in SQLite trial returned all 192 responses at eight clients but reached 1,126.45 ms p95 and 1,509.53 ms p99. The busiest three-second window in the run had 2,820 ms of device activity. Two further runs completed all 54 foreground groups, then failed p95 in the fifth reactivation cycle with three processors. They returned 64 responses each with p95 of 310.36 and 377.76 ms. In the last full sample intervals near the failures the guest reported 43.03% and 41.26% steal. These windows can include cleanup.
* At `3906e21` the three-stage Wasm trial reached 492.84 ms p95 on 4 KiB validation with eight workers. Single-worker computation on 4 KiB inputs ran at 13.07 calls/s. There were no call errors. Two of three isolated repeats passed. The other failed the 4 KiB compute checks. A complete second F2a run passed all 72 invocation cases, then hit the five-second control request deadline while activating a single provider in budget round two. The prior successful round and the partial second round cannot replace a complete run. In the third full attempt one three-stage Wasm computation with eight clients and 4 KiB reached 259.05 ms at p95 with zero errors. The remaining 71 invocation samples met their limits.
* At `1fdfb8e` the third 32-client warm-up on the three-stage chain admitted 12 requests, retried the other 20 after backpressure and reported zero errors. It took 929.92 ms with accepted p95 of 928.30 ms and just 12.90 accepted requests/s. The rate threshold allows at most 600 ms with 12 admissions. In a complete rerun the same batch admitted 16 requests at 132.02/s with 112.14 ms p95. The initial run stopped at the throughput check before restart verification.
* On `db6c021` the initial F2a attempt correctly completed 100 single-worker 4 KiB compute calls through three Wasm stages at 18.002 calls/s and 97.81 ms p95. The other 71 rows passed. Running the identical command in isolation gave 26.227, 25.521, 19.621 calls/s in order. The third result fell below 20 calls/s again.

An ABBA and BAAB comparison alternated inherited CPU placement with four selected virtual CPUs. Both arms retained a four-CPU quota and `GOMAXPROCS=4`. All 16 new Hosts activated in 1.69–3.52 seconds. Each checked 210 records and receipts with 200 timed calls. All 16 application batches passed. Separate invocation checks passed 4/4 times with inherited placement and 3/4 with restricted placement. One three-stage Wasm validation with eight clients and 64 bytes reached 287.45 ms at p95. CPU affinity stays unchanged.

### Independent Linux processor checks

| Revision | F1 / F2a checks passed | Reactivations (short / extended) | Highest extended cycle p95 / p99 (ms) | Rejected edits |
| --- | ---: | ---: | ---: | ---: |
| [98a8dc4](https://github.com/molicherry/Fons/actions/runs/53017138335) | 315 / 452 | 12 / 120 | 60.28 / 75.23 | 24 |
| [b1c53f3](https://github.com/molicherry/Fons/actions/runs/53023891427) | 315 / 452 | 12 / 120 | 43.85 / 47.42 | 39 |

Each runner executed three F2a application performance rounds. Each extended trial completed 120 reactivations and 7,680 calls in half an hour with zero errors and retries, followed by half an hour idle. The reviewer recomputes 72 invocation budgets for Go and Wasm in single and three-stage configurations and checks four sets of cold starts. In the second review a temporary copy received the actual overrun. The verifier rejected both the original failing verdict and a forged success after recomputing the parent references and inventory digests.

### Process timing for three Wasm stages

We ran [16 additional trials](evidence/f4/amd64-storage-20261231/abi-results.json) on `db6c021` in ABBA and BAAB order, repeated twice. A used the unmodified test. B read Linux `RUSAGE_SELF` before and after each timed section. Each trial used a fresh process, the same guest, 18 workloads, 10 warm-ups and 100 measured calls per workload. All return checks and budgets stayed in force.

A passed 8/8 trials and B passed 6/8. Single-worker 4 KiB compute rates ranged over 21.23–29.97 and 20.41–28.24 calls/s respectively. In B, that row took 3.541–4.898 seconds of wall time and 3.646–5.047 CPU seconds across all threads, including runtime work. Block reads, block writes and major page faults had zero increments in all 144 timed rows in B. These readings cannot establish CPU or I/O conditions during the earlier failure.

These are all the missed budgets in the 16 trials. Every row returned zero call errors.

| Trial | Arm | Task | Bytes | Workers | Calls/s | p95 (ms) | p99 (ms) | Missed |
| ---: | --- | --- | ---: | ---: | ---: | ---: | ---: | --- |
| 5 | B | transform | 4096 | 4 | 59.881 | 280.23 | 403.00 | p95 |
| 13 | B | transform | 4096 | 8 | 110.014 | 363.68 | 397.00 | p95 |

### Writer waits and backpressure

Reuse the `1fdfb8e` three-processor program and [A12 foreground sequence](../tests/f3/processors.py). A preflight stopped before load because a different CGO setting changed the executable digest. After restoring the native build settings, the Host and all three guest digests matched. Repeat development volume, tmpfs, tmpfs, development volume four times. Start each Host with the original 18 batches and thresholds. All 288 batches across 16 Hosts passed.

Add four waves of 32 calls in rotating order to each completed copy. Zero denotes no independent transaction. For the other waves, take the SQLite writer lock with `BEGIN IMMEDIATE` at barrier release and roll back the empty transaction after the specified wait. The [wave data](evidence/f4/amd64-storage-20261231/processor-controls.json) include observed waits. Admissions, rates and p95 are medians across waves. The last columns count waves below 20 admissions/s or above one second for accepted p95.

| Placement | Wait (ms) | Waves | Admitted | Admitted/s | Accepted p95 (ms) | Rate misses | p95 misses |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| Development | 0 | 8 | 12.5 | 111.93 | 105.35 | 0 | 0 |
| Development | 200 | 8 | 13 | 50.69 | 247.77 | 0 | 0 |
| Development | 650 | 8 | 12 | 17.23 | 732.28 | 6 | 0 |
| Development | 850 | 8 | 12 | 13.00 | 916.24 | 8 | 0 |
| tmpfs | 0 | 8 | 12 | 119.78 | 101.37 | 0 | 0 |
| tmpfs | 200 | 8 | 12.5 | 50.37 | 240.67 | 0 | 0 |
| tmpfs | 650 | 8 | 12.5 | 17.76 | 694.97 | 7 | 0 |
| tmpfs | 850 | 8 | 12 | 13.52 | 892.86 | 8 | 0 |

Across the 64 extra waves, 1,242 of 2,048 calls retried the original operation ID after backpressure. Each refusal was checked for absent effects before retry. Replay and restart checks matched 34,320 intents with their records and receipts. All 32 waves at zero and 200 ms passed. At 650 and 850 ms, 29 of 32 waves missed the rate alone. With bounded admission, writer waits can hit the rate threshold first. This control cannot identify the original delay.

### Processor endurance and stage timings

The [Linux lifecycle record](evidence/f4/amd64-storage-20261231/processor-lifecycle.json) identifies the first miss in each interrupted `db6c021` run. Reactivation cycles send 64 calls in eight waves of eight. A cycle requires p95 at most 250 ms, p99 at most 1,000 ms and at least 20 accepted calls/s. Each row shows the failing group in a separate process.

| Attempt | First miss | Accepted / requested | p95 ms | p99 ms | Accepted/s | Errors / retries |
| ---: | --- | ---: | ---: | ---: | ---: | ---: |
| 1 | `cycle-81` | 64 / 64 | 254.03 | 268.62 | 67.22 | 0 / 0 |
| 2 | `cycle-19` | 64 / 64 | 329.28 | 336.73 | 51.49 | 0 / 0 |
| 3 | `c1-r2-warm` | 32 / 32 | 103.75 | 107.94 | 19.21 | 0 / 0 |
| 4 | `single activate` | — | — | — | — | — |
| 5 | `c8-r1-warm` | 32 / 32 | 409.09 | 413.90 | 20.42 | 0 / 0 |
| 6 | `cycle-9` | 64 / 64 | 332.68 | 352.17 | 45.78 | 0 / 0 |
| 7 | `cycle-29` | 64 / 64 | 364.52 | 691.56 | 40.84 | 0 / 0 |

Both initial trials passed all 54 foreground groups first. The final ten complete sampling intervals before those reports ended showed 41.18% and 48.53% virtual CPU steal and 232 and 456 ms of device activity respectively. These windows may include teardown and cannot identify the source of a single delay. All 7 development runs stopped early. This machine did not pass the extended check. Attempts with no load values (4) returned `DEADLINE_EXCEEDED` during activation, before issuing requests in that profile. The reports do not include the final activation state.

[Pinned attempt 1](https://github.com/molicherry/Fons/actions/runs/53186359705/attempts/1) on `db6c021` stopped in cycle 64. All 64 calls succeeded without retries. The cycle reached 275.87 / 278.81 ms p95 / p99, exceeding the 250 ms p95 limit. Peak p95 across the first 63 cycles was 218.24 ms. Wave 7 took longest. Activation took 13.52 ms. Wall time rose from a previous median of 303.40 to 615.43 ms, with Host CPU times of 840.00 and 840.00 ms. Separate sync samples before and after the workload cannot identify the cause of this pause. Idle and restart checks were incomplete.

[The pinned Linux job](https://github.com/molicherry/Fons/actions/runs/53186359705/attempts/2) was triggered by `5a02eea` and checked out `db6c021`. The same standard runner completed F1 (315 checks), F2a (452 checks and three budget runs), 12 short cycles and 120 extended cycles. All 7,680 extended calls completed without errors or retries. Maximum cycle p95 / p99 reached 35.24 / 42.03 ms. Both load reports reference the parent F2a report from that run. The native and application reviews used this intact set, the development workspace reports and the original Windows reports for the same commit. Checks rejected 39 changed processor reports, 89 native mutations and eight further mismatches including mixed runs and wrong revisions. The workstation endurance result remains separate.

On `8541a8f`, [attempt 1](https://github.com/molicherry/Fons/actions/runs/53147545694/attempts/1) passed 54 foreground groups and stopped at cycle 57. All 64 calls succeeded without retries. Wave 6 took longest and cycle p95 reached 347.10 ms. Host CPU time was 810.00 ms against an earlier median of 810.00 ms. Elapsed time rose from a median of 264.15 to 1067.96 ms. The 64 sync writes on either side of the workload peaked at 4.49 and 92.21 ms. Neither window covers the failure.

A [separate Linux runner](https://github.com/molicherry/Fons/actions/runs/53147545694/attempts/2) used the documentation revision `8541a8f` with matching Host, three modules and budget digests. It passed 315 F1 and 452 F2a tests, then 12 short and 120 extended cycles. The long run completed 7,680 calls without errors or retries. Peak cycle p95 / p99 were 33.11 / 37.17 ms. Independent checks rejected 39 altered reports.

Eight local short diagnostics stopped at the first missed limit, four per build. Five missed single-client throughput and one missed eight-client p95. In two unmodified trials wave two of cycle seven took longest in that cycle. Its p95 was 333.85 and 274.13 ms respectively. No timed build reached reactivation. Queue and entry accounted for 0.03% and 78.08% of summed invocation time across 3,552 single-client stage calls and 41.92% and 46.17% across 2,016 eight-client stage calls. All stages include scheduling.

Eight more processes ran in ABBA and BAAB order. A used the original program. B measured SQLite and Wasm stages together. Each process ran 18 foreground groups, 12 reactivations, three minutes of idle, replay and restart with 2,785 verified receipts. This series and the subsequent checkpoint study kept sampling after recording each budget miss. All diagnostics are excluded from native acceptance.

| Build | Processes within limits | Foreground misses | Cycle p95 misses | Cycle p95 median / peak ms |
| --- | ---: | ---: | ---: | ---: |
| A | 1 / 4 | 2 / 72 | 11 / 48 | 154.14 / 646.42 |
| B | 1 / 4 | 6 / 72 | 5 / 48 | 137.61 / 528.04 |

The timed programs measured 9,216 Wasm invocations and 3,072 commits. For each cycle’s slowest wave, take the union of intervals per stage and weight by wave duration. Across 48 waves guest entry covered 77.52%, SQLite COMMIT 37.82% and writer admission waits 31.93%. COMMIT time without any concurrent Wasm invocation accounted for 10.82% of total time. These categories can overlap and include scheduling. They cannot be added or treated as physical device time.

Consecutive processes 06 and 07 used the same original program and configuration, each passing the 18 foreground groups. The number of p95 misses in the next 12 cycles rose from 0 to 8. Medians across cycles were 150.37 → 273.23 ms for p95, 2475.00 → 4715.00 ms for Host CPU, 36.78 → 51.14% for system CPU steal and 226.00 → 434.00 ms for device activity. Counter windows expand with cycle duration and can include other activity, so these differences do not isolate a cause.

#### Writes and checkpoints during slow waves

Cycle 7 in process three reached a p95 of 528.04 ms. Wave 2 took 587.83 ms. The second COMMIT in execution order took 411.46 ms. The next 6 writers waited 397.77–440.64 ms. All six waits overlapped that commit, showing how one stall can delay several responses in a wave.

The first checkpoint calibration read absolute and elapsed clock origins separately. Two serialized commits appeared to overlap by 1.71 ms, with the second WAL callback ending 2.57 ms after the reported end of its commit. The `c1-r1` foreground miss and invalid spans are retained. The entire calibration is excluded. After recalibrating with a single monotonic origin, the checks match callbacks and sync intervals inside each commit. The earlier joint trace respects writer serialization in all 3,072 writes. Its cross-component intervals remain estimates.

Eight further processes compared two automatic checkpoint thresholds with WAL and FULL. Both builds used the same temporary Linux amd64 probes for the SQLite default hook frame count and the time inside the checkpoint and sync functions. Each build ran four complete short diagnostics in ABBA and BAAB order. The table counts commits in the 48 reactivation cycles per build and lists foreground and reactivation misses separately.

| Frames | Commits | Checkpoints | Sync calls | COMMIT with checkpoint median / peak ms | Other COMMIT median / peak ms | Foreground misses | Cycle p95 misses |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 1000 | 3072 | 24 | 3144 | 13.47 / 83.81 | 2.35 / 590.70 | 3 / 72 | 5 / 48 |
| 256 | 3072 | 91 | 3343 | 7.81 / 56.39 | 2.15 / 190.98 | 2 / 72 | 4 / 48 |

In wave 2 of cycle 7, 0 / 4 processes at the default threshold and 2 / 4 at the lower threshold triggered checkpoints. At 1,000 frames, 0 commits with checkpoints and 8 other commits took at least 100 ms. At 256 frames these counts were 0 and 3. Sync time includes scheduling waits. Observing the same wave in another process cannot reconstruct the earlier stall.

Process 04-A used the default threshold. In wave 2 of cycle 9 its sixth commit took 590.70 ms, including 589.90 ms in the sync function, without a checkpoint. Two other writes queued during that interval. The fifth and sixth responses arrived at 231.94 and 829.03 ms. Cycle p95 / p99 reached 284.57 / 851.19 ms. Device flush time increased by 604 ms across the cycle. That counter can include other processes and cannot be attributed entirely to this write.

The same clock aligned the one- and eight-client foreground requests in execution order. Each request had three Wasm calls and one commit and each wave finished before the next began. The comparison covered 10,752 commits. Of 48 batches at each client count, 1 and 4 respectively missed a budget. No such alignment was inferred at 32 clients with backpressure and retries.

The table includes all one- and eight-client misses from the aligned calibration and the two comparison arms. A `warm` batch has 32 calls and other batches have 192. Rate and p95 cover the batch. Subsequent columns describe only its slowest wave.

| Foreground batch | Calls/s | p95 ms | Slowest wave ms | Wasm entry ms | COMMIT ms | Sync within COMMIT ms | Checkpoints |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| Calibration `c8-r1` | 65.50 | 360.81 | 625.87 | 91.45 | 517.61 | 513.08 | 0 |
| 02-B `c8-r2-warm` | 46.44 | 279.10 | 283.54 | 234.58 | 28.48 | 22.89 | 0 |
| 05-B `c1-r1-warm` | 17.99 | 77.13 | 185.77 | 94.61 | 1.88 | 1.63 | 0 |
| 07-A `c8-r1-warm` | 35.60 | 347.13 | 379.48 | 329.74 | 129.64 | 121.28 | 0 |
| 07-A `c8-r3-warm` | 34.00 | 263.09 | 267.18 | 238.45 | 59.16 | 43.69 | 0 |
| 07-A `c8-r3` | 32.87 | 325.01 | 371.25 | 294.38 | 89.41 | 85.49 | 0 |

Excluding calibration, 1 of the 5 batches fell below 20 calls per second. The slowest wave in 5 batches ran without a checkpoint. Sync calls occupied most of the slowest wave in calibration and Wasm entry most of the one in 02-B. The union of guest entry spans may overlap other requests’ commits. Sync intervals include scheduling waits and cannot measure disk service time alone.

At 1,000 and 256 frames, respectively, dividing 3,072 calls per arm by total request time in 48 cycles gives 63.75 and 65.63 calls/s. Population CV of cycle rates was 24.10 and 24.23%, with minimum rates of 34.74 and 24.44 calls/s. Pairing adjacent processes with opposite thresholds and omitting each pair in turn puts the throughput change at the lower threshold between -6.89% and 16.28%. Median system CPU steal across cycles was 38.95 and 38.65%. The lower threshold added checkpoints and syncs without consistently reducing variation or removing ordinary commit stalls. Keep the default 1,000 frames, WAL and FULL.

#### Recovery after an activation deadline

After switching to a shared clock source, the first calibration returned `DEADLINE_EXCEEDED` while activating a plugin, before foreground load. The longest of 22 recorded sync calls took 7.39 ms. No observation links that deadline to a specific disk write. The next calibration reconciled all commit, callback and sync intervals and missed the foreground `c8-r1` budget. These two calibrations and the earlier timing discrepancy are separate from the threshold comparison.

A separate interruption drill used the original `db6c021` program and the pinned `example.trim` release. After a read-only connection observed `staged / accepted`, the isolated Host was suspended for at least 5.2 seconds, crossing the original five-second control deadline. In four fresh workspaces two clients waited for the error and two disconnected. Two preflights and an interrupted series are excluded. The initial series verified failure of the original operation, stable replay and the previous binding. After restart, a normal activation with a fresh ID also returned `DEADLINE_EXCEEDED`. The series stopped without recording that new operation's terminal state. The revised drill looks up and replays each fresh activation separately and checks it again after restart.

Every lookup showed `failed / desired-not-applied` with `effective=false`. Replaying the same request under its ID returned that terminal state. The Host refused 12 changed requests across the four original IDs. The previous binding remained usable. After a restart, activating with a fresh ID and binding the plugin succeeded. A further restart confirmed the artifact and grants. Each trial ended with 3 records and 3 receipts. The 5 command replays per trial added neither records nor receipts. All four fresh requests succeeded on the first attempt, taking 2.57, 3.11, 3.41 and 3.65 seconds including CLI startup. All four workspaces verified the new successful operation, replay and selection after restart. The verifier rejected 30 classes of invalid input.

After a real timeout use `operation get --operation-id ID` to look up the existing operation and check the selected release and binding. This resubmission path applies only to a confirmed terminal operation with no effect. The original calibration did not retain that operation’s later state, so the drill cannot settle that case.

To check ordinary activations, 16 fresh processes opened the same `example.trim` with no suspension. Each group ran four activations just after install and four after a disabled restart. The order was ABBA, BAAB, BAAB, ABBA. A was the original program. B used temporary monotonic timing probes. A separate calibration is excluded.

| Program | Successes | After install median ms | After restart median ms | Overall median / maximum ms |
| --- | ---: | ---: | ---: | ---: |
| A | 8 / 8 | 2967.65 | 2773.20 | 2875.00 / 4181.54 |
| B | 8 / 8 | 3127.03 | 2663.51 | 2790.54 / 3750.75 |

Times include CLI startup. Group B medians for input preparation, runtime module compilation, transaction commits and sync within those commits were 318.81, 2419.48, 9.49 and 8.38 ms respectively. Compilation took up to 3264.94 ms and combined sync time up to 28.49 ms. Every case checked terminal state, replay, ID conflict, restart, artifacts and binding. The verifier also refused 30 invalid inputs. Compilation took the most time here. Neither earlier spontaneous timeout reproduced. The five-second control deadline remains unchanged.

Local native attempt 4 timed out on the first activation of `example.final` in the single-provider profile. A separate repeat of the same 16 cases with that module seeded 10,000 records as in A12 and excluded one preflight. All 16 activations succeeded. Every seed row matched after restart with zero receipts. Median / maximum elapsed time was 2942.52 / 3865.31 ms for the original program and 2741.10 / 4118.71 ms for the timed build. Module compilation reached 2306.32 / 3814.80 ms at the median / maximum. Median combined sync time was 6.53 ms. Another 30 altered inputs were rejected. The isolated results leave the original endurance failure in place.

On this error, use the original operation ID to [check the activation outcome](f2a-recovery.md#activation-recovery) before deciding whether to proceed.

#### Wave timing on a separate runner

A [separate run](https://github.com/molicherry/Fons/actions/runs/53153280424/attempts/1) on `4111c09` used the [wave diagnostic](f4-3.md#locate-slow-waves-on-linux) with 12 counters per wave, 1,056 waves and 8,448 pairs of response offsets and call durations. Wave time runs from barrier release to the final response. Each individual latency budget still uses the original call clock.

| Wave diagnostic | Cycles | Waves | Calls | Peak cycle p95 / p99 ms | Wave duration median / peak ms | Cycles led by the first wave |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| short | 12 | 96 | 768 | 26.74 / 28.63 | 25.46 / 28.69 | 3 |
| extended | 120 | 960 | 7680 | 27.74 / 29.61 | 25.18 / 29.82 | 22 |

The longest wave in the extended run was wave 8 in cycle 73. The last client began its call 0.42 ms after the barrier. The sampling interval recorded 80.00 ms of Host CPU time, 3 ms of device activity, 14 writes and 0 flushes. It includes setup and teardown. Device and cgroup activity also covers other processes. These figures cannot be summed or attributed to a specific request. The verifier rejected 61 modified inputs. The ordinary acceptance path also rejected the diagnostic report.

[A separate standard run](https://github.com/molicherry/Fons/actions/runs/53183229964) checked out `a242735` with wave sampling off. The same Host and three modules completed 12 short and 120 extended cycles. The extended run had 7,680 calls with zero errors or retries. Maximum cycle p95 / p99 reached 44.08 / 53.15 ms. Over request time the rate was 189.02 calls/s, with a cycle rate CV of 1.75%. After 30 idle minutes and restart it checked 9,697 receipts. An independent review rejected 39 altered reports.

#### The same processor program at different times

Archive and member digests link the Linux results from the `40d5627` merge to its original private evidence. Both the default and `fons_wasm` binaries and all three release pins match `db6c021`. The driver, processor client and four budgets were unchanged. These figures are recomputed from the completed runs. The earlier table retains the interrupted attempts.

| Linux amd64 | Cycles | Calls/s | Cycle rate CV (%) | Cycle p95 median / peak ms | CPU per call median / peak ms |
| --- | ---: | ---: | ---: | ---: | ---: |
| Development `40d5627` | 12 | 119.87 | 17.02 | 73.52 / 175.97 | 22.42 / 35.00 |
| Development `40d5627` | 120 | 185.18 | 13.20 | 43.57 / 122.42 | 15.63 / 28.59 |
| Development `db6c021` | 12 | 99.86 | 24.76 | 90.00 / 145.85 | 26.88 / 51.41 |
| Hosted `db6c021` | 12 | 246.82 | 1.88 | 32.20 / 33.80 | 12.97 / 13.28 |
| Hosted `db6c021` | 120 | 242.75 | 2.03 | 32.78 / 35.24 | 13.28 / 14.06 |
| Hosted `8541a8f` | 12 | 253.43 | 1.32 | 31.47 / 34.00 | 12.66 / 12.66 |
| Hosted `8541a8f` | 120 | 254.99 | 1.05 | 31.12 / 33.11 | 12.66 / 13.13 |
| Hosted `a242735` | 12 | 187.90 | 1.60 | 42.46 / 44.82 | 16.88 / 17.19 |
| Hosted `a242735` | 120 | 189.02 | 1.75 | 41.91 / 44.08 | 16.88 / 17.66 |

Only the requests following reactivation count here. Throughput divides total calls by the sum of request times across cycles. CPU divides the Host process user and kernel time in a cycle by 64, including other threads. The development runs were days apart and hosted tests used another machine. These measurements motivate validation on the target system and cannot estimate a speedup between revisions.

#### Scheduling away from the disk interrupt

This guest had five logical CPUs with a cgroup allowance of 400 ms of CPU time per 100 ms. The virtual disk request queue used CPU 4 for interrupts. A used CPUs 0–4. B restricted the diagnostic driver and its children to CPUs 0–3. The driver and Host CPU sets were checked around each batch. Each profile started fresh in ABBA, BAAB order with the same volume, unmodified program, three modules and `GOMAXPROCS=4`. A separate B calibration reached 325.67 ms p95 in `c8-r3-warm` and is excluded here.

| CPUs | Load | Batches | Misses | Peak p95 ms | Median accepted/s | Median Host CPU ms/accept | Median guest steal (%) |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: |
| A 0–4 | 1 client | 24 | 1 | 170.84 | 31.53 | 32.58 | 13.27 |
| B 0–3 | 1 client | 24 | 2 | 120.08 | 27.06 | 36.85 | 15.52 |
| A 0–4 | 8 clients | 24 | 0 | 173.60 | 102.07 | 28.65 | 27.74 |
| B 0–3 | 8 clients | 24 | 0 | 208.16 | 90.85 | 29.06 | 26.59 |
| A 0–4 | 32 clients | 24 | 0 | 380.98 | 90.19 | 33.89 | 16.51 |
| B 0–3 | 32 clients | 24 | 0 | 366.80 | 81.34 | 35.55 | 17.20 |
| A 0–4 | Reactivation | 48 | 4 | 330.81 | 81.50 | 35.08 | 33.82 |
| B 0–3 | Reactivation | 48 | 5 | 456.28 | 63.62 | 43.36 | 36.89 |

A and B completed 4 and 4 full profiles, with 11136 and 11136 calls. The queue recorded 40315 and 49786 more interrupts on CPU 4 and none elsewhere.

Foreground batches include warm-up. Each batch has its own accepted-call p95 and acceptance rate. Reactivation also checks activation time. The diagnostic kept observing after each recorded miss. Independent review rejected 42 mutations. The same processor binary ran on CPUs 0–4 and on the restricted set 0–3 in the paired study. At 32 clients, the two groups retried 1631 and 1648 calls under backpressure, all successfully. Every foreground batch at 8 and 32 clients met the limits. At one client, 1 and 2 batches missed a limit. Reactivation misses were 4/48 and 5/48 cycles, with median rates of 81.50 and 63.62 accepted calls per second. Median guest CPU steal was 33.82% and 36.89%. The restriction also reduced the number of available CPUs, so the comparison cannot isolate interrupt effects. Scheduling remains unchanged.

### Complete processor reruns

Each F2a report from the hosted Linux rerun and native Windows check for `db6c021` covers 72 invocation groups of 10 warm-ups and 100 timed calls, with zero errors. The first three metrics show independent extremes across groups. The built-in, single-stage and three-stage application profiles each passed three budget runs. The last four columns show separate three-stage lifecycle checks. Each reactivation completed 64 calls with no errors, denials or retries. The extended check reused its F2a input.

| System | Highest p95 (ms) | Highest p99 (ms) | Fewest calls/s | Reactivations | Calls | Worst cycle p95 (ms) | Worst cycle p99 (ms) |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| Linux hosted short | 67.57 | 68.41 | 42.52 | 12 | 768 | 33.80 | 36.23 |
| Linux hosted extended | — | — | — | 120 | 7,680 | 35.24 | 42.03 |
| Windows short | 94.43 | 113.71 | 42.21 | 12 | 768 | 38.45 | 41.88 |

The processor implementation and invocation limits were unchanged. Earlier failures still matter when evaluating a deployment.

### Lifecycle checks on the development VM

Both profiles of `db6c021` ran on the development volume under A12. The short runs used three minutes each of active and idle time. The extended runs used thirty minutes each. Each cycle had eight concurrent writes and its own one-second p95 gate. Percentiles below cover all active requests in that phase. Initial drain was measured before the active period. Sessions, streams and workers returned to zero at shutdown. CPU steal is a guest-wide observation and cannot locate an individual delay.

The full Host has the same digest at [all three revisions](evidence/f4/amd64-storage-20261231/local-lifecycle.json). Each short run is listed separately in chronological order.

| Revision | Phase | Control | Active cycles | Initial drain (s) | Active p95 (ms) | Active p99 (ms) | Longest request (ms) | Cycles ≥250 ms | Shutdown (ms) | Active steal % |
| --- | --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| `1fdfb8e` | short | PG | 90 | 36.494 | 96.739 | 142.473 | 164.545 | 0 | 14 | 3.76 |
| `1fdfb8e` | short | SQLite | 90 | 37.568 | 105.137 | 153.120 | 177.667 | 0 | 22 | 2.91 |
| `b700e73` | short | PG | 90 | 47.520 | 84.609 | 183.917 | 223.302 | 0 | 3 | 3.56 |
| `b700e73` | short | SQLite | 90 | 44.770 | 102.877 | 128.080 | 193.275 | 0 | 74 | 3.62 |
| `db6c021` | short | PG | 90 | 83.822 | 161.931 | 270.458 | 282.699 | 3 | 13 | 7.60 |
| `db6c021` | short | SQLite | 90 | 37.406 | 150.714 | 268.924 | 346.265 | 2 | 118 | 4.17 |
| `db6c021` | extended | PG | 900 | 87.038 | 143.915 | 259.266 | 580.103 | 16 | 13 | 7.27 |
| `db6c021` | extended | SQLite | 900 | 54.028 | 147.129 | 246.262 | 464.571 | 15 | 67 | 6.08 |

### Recovery after media faults

The first PostgreSQL guest run on `9b16e9e` completed ten cases. In case eleven, storage returned an I/O error during inspection of the primary. The tool reported `NOT_READY`. After a cold start and WAL replay, the retry failed when reserving a fresh target. The report did not identify the session or distinguish the initial reservation from post-commit readback. An isolated repetition and a full eleven-case repetition passed without a source change.

A separate [test](../internal/workspace/recovery_backend_test.go) held the prior committed connection open as the new reader arrived. Both primary and extra targets failed in all four repetitions on the original build. Since [`a856c9c`](https://github.com/molicherry/Fons/commit/a856c9c79cb585725087d7ca30b339c0f0577e2c), only the same job’s first readback can wait up to one second for its known backend to leave. It still requires zero other clients, zero prepared transactions and both advisory locks before table access. Five runs of six cases passed, including a new arrival, an unrelated session, a persistent connection and cancellation. The [observations](evidence/f4/amd64-storage-20261231/recovery-results.json) keep the failure, the controlled comparison and the original retry separate.

### Interruptions on PostgreSQL

The [initial Linux job](https://github.com/molicherry/Fons/actions/runs/53051580910/attempts/1) at `bddb10d` failed `TestRecoveryExternal/postgres`. The [second attempt](https://github.com/molicherry/Fons/actions/runs/53051580910/attempts/2) also failed `TestInterruptedPublisher/cancel`. Both stopped in maintenance before the long cycle or paired measurements. Only the case names and private log digests survived. Neither incident identifies the failed assertion. They cannot be attributed to the readback issue above.

On `bddb10d`, the development VM passed 12 P9 repetitions and 40 paired repetitions on tmpfs, then 24 paired repetitions on the development volume. The revised runner rebuilt the identical Host and passed another 32 pairs. Across these targeted checks, 108 P9 recoveries rejected 1,080 invalid receipt inputs. All 96 cancellation checks confirmed two blocked publishers, both permits returned and three records after replay. These are repeated cases under the race detector. No extra credit is added to the native suite counts.

Five subsequent hosted jobs ([cc4b657](https://github.com/molicherry/Fons/actions/runs/53059613323/job/164301126515), [e260cc0](https://github.com/molicherry/Fons/actions/runs/53076147237/job/164376060426), [1fdfb8e](https://github.com/molicherry/Fons/actions/runs/53090895275/job/164401933476), [b700e73](https://github.com/molicherry/Fons/actions/runs/53093375431/job/164409811400), [db6c021](https://github.com/molicherry/Fons/actions/runs/53101377832/job/164434919883)) each passed 32 paired repetitions. The three most recent revisions used identical Hosts and each added 32 local pairs. The 160 hosted and 96 additional local pairs rejected 2,560 invalid receipt inputs. Each post-cancellation replay ended with exactly three records. The first two jobs referenced the same earlier local run. It is counted once.

### An unavailable additional source on the original workspace

The first `db6c021` PostgreSQL guest run failed after a power cut at `pg-stage/extra`. The guest confirmed WAL replay, original SQL state and absence of publication. After reopening the original workspace, `record.get` returned `DEPENDENCY_BLOCKED` with `source.offline`. The same Host and probe passed an individual rerun and the full 11 cases. PostgreSQL accepted connections after 12,758, 8,042 and 12,778 ms respectively in this case. This startup interval precedes the separate three-second additional source connection budget.

The [diagnostics](evidence/f4/amd64-storage-20261231/recovery-results.json) distinguish the original programs from one timed build. On that run the original attachment took 769.405 ms through observation, including 214.532 ms opening the database, 408.707 ms preparing application state and 40.426 ms on the barrier. After retrying restore into fresh databases, target attachment took 696.379 ms. No stage timing exists for the original failure. Its stage and cause remain unknown.

A separate Linux amd64 race test stored different values under the same record ID on the primary and the additional source. At normal startup we held an exclusive lock in the additional database on `source_ownership` and `fons_idempotency_windows` three times each. All six runs refused the affected reads and writes during the lock and after unlock. An independent primary binding returned the original value. Explicit `source.refresh` changed the generation while preserving binding and storage identity. Replay and a second restart preserved the receipt, revision and value. The [recovery guide](f3-recovery.md#storage) covers ordinary refresh and offline verification of a recovery lineage separately.
