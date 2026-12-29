# F3 amd64 results for the active records database

English | [简体中文](f3-attached.zh-CN.md)

**[`68dabfc`](https://github.com/molicherry/Fons/commit/68dabfc12f7382daa72334c3b805b9c1ee97c842)** passed [E01–E08](#external-app) on Linux amd64 and the [native checks](#native) on Linux and Windows Server 2022 amd64. The default CLI stayed byte-identical on both platforms. Independent applications can use [the Go preview](go-preview.md) with a local SQLite store. Windows covered the embedded smoke cases. Linux ran the complete application matrix and the extended loads.

At 32 clients with SQLite control and attached PostgreSQL records, throughput rose from 534.33 to 594.62 calls/s against `386a352` and median batch p99 fell from 71.10 to 64.34 ms. The [two HTTP comparisons](#http-native) keep slower cases including an 809.63 ms batch p99 at eight clients. [Web-only SQLite](#web-sqlite) gained 90.4% in median throughput against `a828c09` and improved time-window stability. Fixed-size batch rates still varied more. See [the independent workload](#app-load), [Windows storage scope](#systems) and [offline checks](#verify-app).

The [preflight](evidence/f3/amd64-attached-20261227/diagnostics/6a9c11b-preflight.json) on `6a9c11b` passed both standard native runs, the notebook and the race suite. Its combined reviewer would have read a shadowed local variable. It lacks the extended measurements. After correcting the [reviewer](../scripts/review-f3.py) and the Windows path filter, both platforms repeated the standard runs. The four F2 binaries on each system matched the preflight. Only the integrated revision supplies the measurements and the complete case index below.

<a id="writes"></a>

## What changed on the write path

With SQLite control, records can live on an attached PostgreSQL database. The earlier plan checked the control driver and missed that case. A [two-order experiment](f3-application.md#attached) favored using both PostgreSQL optimizations together. The [workspace](../internal/workspace/records.go) now selects the plan, receipt lookup and publisher limit from the active records database on each call. The [replay test](../internal/workspace/operation_replay_test.go) exercises all three bindings, including the previously missed one, on both native systems.

For new commands, [one query](../internal/workspace/window_probe.go) checks for a missing receipt and reads the retry window. Reuse ends at the transaction boundary. A possible replay still reads the immutable receipt. The [built-in replacement](../examples/headless/replacement.go) derives its value from validated input. A unique insert or a revision-guarded update checks the precondition at the write. Commands that derive values from previous state keep their read checks. The two ordered publisher permits, transaction boundaries and durability settings are unchanged.

<a id="http-native"></a>

### HTTP with the full data build

Both profiles store business records in PostgreSQL. The first column identifies the control store. The [comparison](../tests/f3/compare_data.py) reuses F2 `TestNativeSmoke` without phase probes. It checks the exact executable, budget and Web pins of each version. The same client tested both controls. Each comparison starts four calibration processes, then runs every permutation of the four combinations on fresh stores. Each of the 100 processes used 10,000 initial rows, three rounds per concurrency, 32 warmups and 192 measured writes per round. Each comparison reconciled 201,600 writes and their events, including warmups and calibration. The tables use 165,888 timed calls per comparison.

Paired values show baseline / candidate. Each side has 72 equal-size batches per row. The rate is total calls divided by total batch time. Rate p05 is the fifth percentile of batch rates. CV divides population standard deviation by the mean. Within-process CV is the median of 24 individual CVs. The p99 columns show the median and worst **batch** p99 in milliseconds. Slow batches have p99 ≥100 ms, with the count ≥250 ms in parentheses. The last column counts pairs with higher rate / lower median p99 / lower CV out of 24.

**[Against `386a352`](evidence/f3/amd64-attached-20261227/diagnostics/full-http-application.json)**. This isolates the change to attached records. The PostgreSQL primary retains its earlier plan and helps show variation between runs.

| Control | Clients | Calls/s | Rate p05 | Rate CV | Within process | Median p99 | Worst p99 | Slow batches | Pairs improved |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| SQLite | 1 | 238.81 / 284.14 | 196.91 / 239.76 | 10.38% / 10.40% | 6.55% / 7.82% | 9.88 / 7.94 | 52.41 / 60.28 | 0 (0) / 0 (0) | 22 / 19 / 10 |
| SQLite | 8 | 514.95 / 557.61 | 441.00 / 468.19 | 9.23% / 11.67% | 5.46% / 4.05% | 23.28 / 20.29 | 75.35 / 809.63 | 0 (0) / 1 (1) | 20 / 20 / 15 |
| SQLite | 32 | 534.33 / 594.62 | 438.95 / 504.38 | 8.57% / 7.00% | 3.33% / 4.08% | 71.10 / 64.34 | 149.37 / 123.73 | 4 (0) / 4 (0) | 24 / 23 / 9 |
| PostgreSQL | 1 | 222.70 / 219.79 | 192.74 / 185.28 | 8.76% / 8.72% | 5.32% / 6.27% | 9.88 / 9.90 | 40.20 / 44.28 | 0 (0) / 0 (0) | 12 / 11 / 9 |
| PostgreSQL | 8 | 508.78 / 515.05 | 422.06 / 415.21 | 8.53% / 8.30% | 6.11% / 5.62% | 22.69 / 23.01 | 90.87 / 78.60 | 0 (0) / 0 (0) | 16 / 12 / 15 |
| PostgreSQL | 32 | 515.91 / 526.26 | 407.62 / 467.80 | 9.41% / 6.30% | 3.65% / 2.78% | 72.88 / 73.32 | 156.47 / 135.29 | 8 (0) / 2 (0) | 13 / 12 / 13 |

With SQLite control and 32 clients, the attached change improved rate in 24 pairs and median p99 in 23. The median paired rate change was +9.55%. With the same PostgreSQL primary path on both programs, it was +0.37%. On the attached path the pooled rate CV fell from 8.57% to 7.00%, while the median within-process CV rose from 3.33% to 4.08%. At eight clients the 21st measured permutation contained one conspicuous delay. Batch p99 reached 809.63 ms with p50 at 14.18 ms and p95 at 285.78 ms. The next two batch p99s were 55.88 and 22.67 ms. The program committed 2,016 writes, drained the workers and shut down in 11 ms. The outlier remains in all reported figures.

**[Against `a828c09`](evidence/f3/amd64-attached-20261227/diagnostics/full-http-recovery.json)**. This comparison includes the whole set of write changes since the recovery baseline.

| Control | Clients | Calls/s | Rate p05 | Rate CV | Within process | Median p99 | Worst p99 | Slow batches | Pairs improved |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| SQLite | 1 | 238.67 / 284.04 | 180.75 / 231.90 | 13.69% / 10.87% | 7.04% / 6.05% | 9.34 / 8.94 | 60.03 / 39.93 | 0 (0) / 0 (0) | 22 / 14 / 12 |
| SQLite | 8 | 512.62 / 590.63 | 371.73 / 487.47 | 13.25% / 10.58% | 4.73% / 4.67% | 22.31 / 20.13 | 147.80 / 55.81 | 3 (0) / 0 (0) | 21 / 19 / 11 |
| SQLite | 32 | 547.99 / 610.06 | 475.99 / 523.47 | 8.82% / 7.72% | 3.70% / 3.56% | 71.60 / 64.83 | 122.05 / 117.96 | 2 (0) / 1 (0) | 19 / 20 / 10 |
| PostgreSQL | 1 | 186.72 / 221.97 | 151.82 / 192.95 | 11.41% / 9.72% | 6.80% / 5.75% | 14.30 / 11.22 | 107.47 / 92.03 | 1 (0) / 0 (0) | 23 / 17 / 13 |
| PostgreSQL | 8 | 477.12 / 518.14 | 388.41 / 445.84 | 9.22% / 11.68% | 4.35% / 4.67% | 25.18 / 23.32 | 104.98 / 229.22 | 1 (0) / 1 (0) | 22 / 15 / 11 |
| PostgreSQL | 32 | 495.10 / 542.26 | 412.22 / 423.52 | 8.82% / 10.34% | 4.28% / 4.05% | 80.75 / 71.88 | 185.98 / 305.63 | 6 (0) / 2 (1) | 21 / 19 / 16 |

At 32 clients, the median paired rate increases were 11.70% with SQLite control and 10.27% with PostgreSQL control. For the PostgreSQL primary the number of batches with p99 at least 100 ms fell from six to two. One reached 305.63 ms. Its p95 was 280.00 ms. The lower median did not remove long stalls, and PostgreSQL rate CV increased at both eight and 32 clients.

<a id="external-clock"></a>

### Checking the large HTTP outliers

The [sanitized PostgreSQL log timings](evidence/f3/amd64-attached-20261227/diagnostics/http-checkpoints.json) cover 200 client processes in the two original comparisons. Each process interval contained one forced checkpoint. To bound the end of a slow batch, subtract the total recorded duration of subsequent measured batches from the process end. On the same UTC clock, the checkpoints started at least 431.02 ms after the 305.63 ms batch and 1,756.10 ms after the 809.63 ms batch. These teardown checkpoints could not have caused those waits. The logs give no breakdown of other IO or client scheduling during the spikes.

The [first observer](evidence/f3/amd64-attached-20261227/diagnostics/wait-observer.go.txt) used the wrong case for PostgreSQL 17 IO events. It counted `WalSync` and `WalWrite` as other IO. These counts cannot be separated after collection. The [original launcher](evidence/f3/amd64-attached-20261227/diagnostics/study-external.py.txt), [calibration](evidence/f3/amd64-attached-20261227/diagnostics/http-observation-calibration.json), [first order](evidence/f3/amd64-attached-20261227/diagnostics/http-observation-forward.json) and [second order](evidence/f3/amd64-attached-20261227/diagnostics/http-observation-reverse.json) preserve all 204 processes. They met the F2 budgets. In the attached profile at eight clients, one ordinary batch had p99 of 178.93 ms and one observed batch reached 280.30 ms. At 32 clients two consecutive ordinary batches reached 402.86 and 579.49 ms. None of these timing results relies on IO labels.

For the following rerun the observer first verifies IO, lock and lightweight lock names in `pg_catalog.pg_wait_events` and checks that fsync and synchronous commits are enabled with fdatasync on the test server. The tables use only this corrected run. The release and F2 platform results are independent of both experiments.

A separate study kept the candidate Host and F2 client byte-identical. It used the same two HTTP profiles. Each started with 10,000 records. After a [setup check](evidence/f3/amd64-attached-20261227/diagnostics/http-observation-pg17-calibration.json), the [forward](evidence/f3/amd64-attached-20261227/diagnostics/http-observation-pg17-forward.json) and [reversed](evidence/f3/amd64-attached-20261227/diagnostics/http-observation-pg17-reverse.json) series varied the order of the two profiles with and without an independent observer. Each series calibrated four processes and ran 24 groups of four. Each table row excludes calibration and warmups. Both arms retain their original performance budgets and event drain checks.

Both modes record arrival of existing verbose output. The observed arm also samples [Linux wake gaps, quota and disk counters](../tests/f3/wake.py) and uses one read-only PostgreSQL connection to sample test session wait counts at a 10 ms interval. Only aggregate counts leave the observer. The [reader](evidence/f3/amd64-attached-20261227/diagnostics/wait-pg17.go.txt) and [launcher](evidence/f3/amd64-attached-20261227/diagnostics/study-pg17.py.txt) are plain-text records of the temporary programs. The release and offline checks do not run either file.

All 204 processes passed. The 192 measured processes issued 331,776 timed calls in 1,728 batches. Read each pair as ordinary / observed on the same program. Each side has 144 batches per row. The percentage change in rate includes observer cost and run-to-run variation. Latencies are in milliseconds. The last two columns count batches with p99 ≥100 ms and batches whose arrival interval differed from the client duration by more than 5 ms.

| Control | Clients | Calls/s | Rate change | Rate CV | Median p99 | Worst p99 | Slow | Clock gap |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| SQLite | 1 | 270.83 / 276.78 | +2.20% | 13.46% / 10.78% | 8.14 / 8.00 | 50.87 / 40.54 | 0 / 0 | 0 / 0 |
| SQLite | 8 | 558.21 / 553.54 | -0.84% | 11.57% / 11.38% | 21.29 / 21.52 | 51.63 / 82.92 | 0 / 0 | 0 / 0 |
| SQLite | 32 | 560.42 / 557.11 | -0.59% | 12.01% / 10.46% | 67.20 / 67.78 | 165.44 / 122.67 | 16 / 6 | 1 / 0 |
| PostgreSQL | 1 | 210.66 / 208.40 | -1.08% | 12.03% / 10.96% | 11.23 / 10.72 | 71.35 / 46.96 | 0 / 0 | 0 / 0 |
| PostgreSQL | 8 | 485.05 / 491.90 | +1.41% | 13.67% / 11.10% | 24.21 / 23.53 | 281.81 / 82.32 | 3 / 0 | 0 / 1 |
| PostgreSQL | 32 | 516.51 / 494.82 | -4.20% | 11.60% / 12.14% | 73.35 / 75.86 | 197.92 / 171.02 | 13 / 16 | 0 / 0 |

All batches count toward performance. For the next table, 863 of the 864 observed batches met the clock check. Each cell counts batches with at least one matching sample. A PostgreSQL sample must fall completely between receipt of the warmup and the measured line. XID is the transaction ID subset of Lock. WALWrite is the writer lock subset of LWLock or pin. A slow observation means the observer query took at least 10 ms.

| p99 (ms) | Batches | WalSync | WalWrite | Other IO | Lock | XID | LWLock or pin | WALWrite | Slow observation | Wake gap | Disk | CPU quota |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| ≥100 | 22 | 22 | 11 | 10 | 22 | 22 | 22 | 22 | 4 | 8 | 10 | 0 |
| <100 | 841 | 841 | 244 | 278 | 552 | 552 | 800 | 794 | 96 | 90 | 139 | 0 |

Linux counter intervals need only overlap the batch. A wake gap lasts at least 10 ms. Disk activity requires an increase of at least 20 ms in cumulative write time or 10 ms in flush time. CPU quota counts an increase in throttling. These are system or process group measurements. Long batches also have more chances to include a sample. The counts can overlap and do not identify the cause of an individual request.

Every observed batch with p99 ≥100 ms ran at 32 clients. Every aligned batch included `WalSync`, so its presence alone does not distinguish slow batches. At 32 clients alone, the fractions below count PostgreSQL samples with at least one active test session in the named wait. Each denominator counts all samples in that row, including those with no active session.

| Control | p99 (ms) | Batches | Samples | WalSync | Transaction ID | WAL writer lock |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| SQLite | <100 | 138 | 4,665 | 41.52% | 22.19% | 8.94% |
| SQLite | ≥100 | 6 | 283 | 51.94% | 25.80% | 13.43% |
| PostgreSQL | <100 | 128 | 4,728 | 41.52% | 15.65% | 10.34% |
| PostgreSQL | ≥100 | 16 | 851 | 49.82% | 23.74% | 18.92% |

In each profile, slow batches spent a larger fraction of samples waiting for WAL sync and the writer lock. These samples describe the database as a whole. They cannot measure how long one specific request waited. Keep the existing two publication permits and durability settings. The observer also changes timing. Its measured rate difference ranged from −4.20% to +2.20%.

The attached eight-client workload did not repeat the 809.63 ms p99. After correcting the labels, the worst p99 across its 288 timed batches was 82.92 ms. The primary PostgreSQL workload still had an unobserved 281.81 ms batch at eight clients. The new data do not identify the cause of either unobserved delay or provide an upper bound on future latency.

### A12 with phase timers

The [original order](evidence/f3/amd64-attached-20261227/diagnostics/http.json) and [reversed order](evidence/f3/amd64-attached-20261227/diagnostics/http-inverted.json) used temporary probes in both programs. The [summary](evidence/f3/amd64-attached-20261227/diagnostics/writes.json) includes all three concurrency levels. At 32 clients each row has 96 batches over four processes. Latencies are in ms. The last three columns describe the request at the worst batch p99. Its waiting time can include other writers holding publisher permits. These timings cannot be assigned to individual stalls in the uninstrumented test.

| Control | Program | Calls/s | Rate CV | Median p99 | Worst p99 | Publisher wait | COMMIT | Sequence |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| SQLite | `a828c09` | 589.92 | 6.30% | 65.85 | 89.15 | 80.81 | 1.02 | 0.44 |
| SQLite | `68dabfc` | 623.95 | 8.78% | 61.36 | 106.51 | 100.91 | 0.78 | 1.58 |
| PostgreSQL | `a828c09` | 481.82 | 13.21% | 76.65 | 355.02 | 330.11 | 14.65 | 0.14 |
| PostgreSQL | `68dabfc` | 555.81 | 9.22% | 68.67 | 250.80 | 243.30 | 0.57 | 2.73 |

For the PostgreSQL primary the worst batch p99 decreased from 355.02 to 250.80 ms. For attached PostgreSQL the worst batch p99 increased from 89.15 to 106.51 ms. In the latter request, waiting for a publisher took 100.91 ms and its own SQL COMMIT took 0.78 ms. Its waiting time does not measure the COMMIT time of earlier writers.

To count long admission waits on the publishing path, select `clock.stages` for `c32` with stage `publish_wait` and duration ≥100,000,000 ns. Across both orders the PostgreSQL primary went from 403 such waits to 140. On the attached path there was one on each side. Among the 140 primary waits, 112 overlapped a single publisher holding its slot for at least half the wait. For 59, one COMMIT covered at least half. These categories overlap. No recorded quota-throttling interval covered half a wait.

<a id="web-sqlite"></a>

### Web-only SQLite

The [writer](../internal/storage/sqlite/record_writes.go) can share a FULL commit among up to six built-in replacements already waiting on the same SQLite slot. Each has its own savepoint. No timer waits for a group and no extra worker runs. A commit with unknown outcome stops the queue. The [existing crash cases](../internal/workspace/web_writer_test.go) kill a process before and after a shared COMMIT. The standalone Go application and the data build use their own transaction paths.

After a [calibration pair](evidence/f3/amd64-attached-20261227/diagnostics/web-calibration.json), the [first](evidence/f3/amd64-attached-20261227/diagnostics/web-series-1.json) and [second](evidence/f3/amd64-attached-20261227/diagnostics/web-series-2.json) series each used 12 pairs with alternating order. Each program completed 442,368 measured calls across the two series at 32 clients. Rates are process medians and the latency percentiles pool individual calls in ms. The next table compares `a828c09` / candidate for fixed batches and complete time intervals. It keeps the final partial interval of each process out of the CV calculation.

| Program | Median calls/s | p95 | p99 | p99.9 | Max | ≥100 ms | Batches below 800 calls/s |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| `a828c09` | 1,057.81 | 40.69 | 56.38 | 127.16 | 703.08 | 793 | 62 |
| `68dabfc` | 2,014.26 | 23.09 | 31.23 | 81.68 | 225.65 | 272 | 5 |

| Sample | Count | Rate p05 | Pooled CV | Within-process CV |
| --- | ---: | ---: | ---: | ---: |
| 192 calls | 2,304 / 2,304 | 849.55 / 1,613.48 | 11.87% / 12.42% | 10.67% / 11.14% |
| 100 ms | 4,178 / 2,197 | 760.00 / 1,510.00 | 16.56% / 15.12% | 14.63% / 12.13% |
| 500 ms | 827 / 429 | 834.00 / 1,660.00 | 11.14% / 9.71% | 8.64% / 6.94% |
| 1000 ms | 408 / 209 | 894.00 / 1,722.00 | 8.99% / 7.86% | 6.01% / 4.64% |

The candidate was faster and had a lower p99 in all 24 pairs. Median process rate rose by 90.4%. Pooled p99 fell by 44.6% and p99.9 fell from 127.16 to 81.68 ms. Calls lasting at least 100 ms fell from 793 to 272. Both the pooled and within-process CV decreased at all three fixed time scales. In the one-second comparison, 18 of 24 individual processes had lower CV.

At 192 calls per batch, the standard deviation of batch duration fell from 31.83 to 17.41 ms. The slow end of the rate distribution also improved. Relative variation in batch rate increased, with only 11 pairs improving CV. A fixed pause consumes a larger fraction of a shorter batch. The [previous series](f3-application.md#writes) also showed different results for fixed time and fixed work. No response-time bound follows from these tests.

<a id="external-app"></a>

## Independent application on Linux amd64

All [E01–E08](acceptance-spec.md#external) passed, including the two supported conditional cases. The [application report](evidence/f3/amd64-attached-20261227/linux/application.json) records the consumer observations. Its [case index](evidence/f3/amd64-attached-20261227/diagnostics/consumer-reuse.json) resolves 43 references to 32 distinct A cases. It checks native fields and 78 named tests from the [combined race run](evidence/f3/amd64-attached-20261227/diagnostics/linux-combined-race.json). A04-03 covers local credential expiry. The workspace owns A09 multi-source checks and A10 event and task tests. The notebook declares neither background tasks nor distributed writes.

| Case | Additional notebook observation | Report fields |
| --- | --- | --- |
| E01 | A clean external module registered `catalog` and `notes`, started dependencies first, wrote, stopped in reverse order, reopened and upgraded. | `builds`, `tests.race.TestIndependentHosts` |
| E02 | 2,304 calls, 432 reads, 1,872 receipts, 5,904 rows and zero load errors. With 32 calls held the next request was rejected in 7 µs. The next attempt after release succeeded. | `workload`, `samples`, `tests.pressure` |
| E03 | The owner supplied its journal, projections, index, migrations and trim command. The other owner's label and the original receipts survived trimming. | `upgrade`, `workload.final` |
| E04 | The application authenticated JSON lines, enforced permissions and tested cancellation, deadlines, revocation during planning and expiry. A revoked browser credential returned HTTP 401. | `tests.race.TestIndependentIngress`, `presentation.clients` |
| E05 | Two embedded Hosts kept same-name data separate. One process recovered revision 1 while its peer reached 2. Both Web processes refused the other session. | `tests.race.TestIndependentHosts`, `peers`, `presentation` |
| E06 | The headless binary ran alone. In a Web build the CLI and a Chromium React editor alternated writes, verified four revisions and read identical receipts. | `builds.32.profiles`, `presentation` |
| E07 | The default CLI matched its reference. The two idle notebook builds opened no listener and left no plugin files or resident module worker. | `default`, `idle`, `builds.32.profiles` |
| E08 | Six application and SDK pairs, editor versions 1.0.0 and 1.1.0, rejection of React 18.3.1, both offline upgrades, interruptions and rollbacks. | `builds`, `upgrade`, `presentation` |

### Public assembly and offline upgrades

[example.net/notebook](../examples/notebook/go.mod) imports only [sdk/go](../sdk/go/module.go) and [sdk/host](../sdk/host/host.go) from Fons. The [builder](../tests/f3/notebook_build.py) removes the development replacement, isolates the module cache and checks the lock files. The [offline example](go-preview.md) reproduced the headless digest `182ef796570c78f076b7e8b8bde2bb8913c06ee40bb1c029aa42991285fd1b33`. The test used a trusted Go module with one local SQLite slot per Host. SDK distribution and API freeze remain in F4.

In a pair, the first digit selects application 1 (`4eb3179`), 2 (`fb0f0cd`) or 3 (`68dabfc`). The second digit selects SDK 1 (`4eb3179`) or 2 (`68dabfc`). The latter still implements `go/preview.2`. Its exported sources changed since `fb0f0cd`, so it uses `v0.0.0-20261226223836-68dabfc12f73` and zip SHA-256 `d6e9da36679e24b55d4df353d478fb921dba43f658697d90233a0ba3ada2a490`. The [reviewer](../tests/f3/review_notebook.py) reconstructs both exports and verifies both Go checksums and each consumer lock. Pair 12 wrote and reopened. Pairs 21 and 31 rejected the older SDK before creating a store.

The [upgrade driver](../tests/f3/notebook_checks.py) took 11 → 22 → 32 on stopped copies. On each step it interrupted the second module selection after migration. Both selections stayed unchanged, the old program refused the migrated store and the new one resumed. Six bad inputs covered pins, migration checksums, contracts, windows, bindings and a skipped revision. Revision 3 removed the redundant body index. Trimming two entries retained five receipts and all four original results. Each rollback reopened an untouched copy with its matching binary. Later writes require independent reconciliation.

<a id="app-idle"></a>

### Default and idle cost

At Go 1.26.0 the [default CLI](evidence/f3/amd64-attached-20261227/linux/f2a.json) stayed at 8,122,633 bytes, 151 packages and SHA-256 `dc90f4729e632f45e421aeaa328da3bb80480eb7797e3cec66daa2456014000f`. It matches `a828c09` byte for byte. The table measures the separate notebook. Both builds omit PostgreSQL, Redis, the workspace and the Wasm engine. The headless program also omits HTTP and the Web manager. A compiled but inactive Web adapter still costs binary space and resident memory.

| Build | Bytes | Packages | RSS in KiB | Handles | Threads | CPU in ms | Disk bytes | Goroutines at ready |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| headless | 7,602,441 | 151 | 9,796 | 9 | 7 | 0.00 | 0 | 3 / 3 / 3 |
| web | 11,571,465 | 225 | 12,476 | 9 | 7 | 10.00 | 0 | 3 / 3 / 3 |

Each profile had three fresh processes with 11 samples over five seconds each. RSS, handles, threads and CPU use the largest process value. Disk bytes sum the read and write counters. The four SQLite handles, zero sockets and two goroutines at end of input were the same in all six processes. Readiness can include transient SQL helpers.

<a id="app-load"></a>

### Application load and pressure

[TestIndependentLoad](../examples/notebook/load_test.go) runs three rounds of 192 calls per mode with 1,024-byte text and SQLite FULL. A batch commits eight entries atomically. Three in four mixed calls read. Write latencies start after operation ID allocation. The rate includes allocation. Each round required at least 30 calls/s, p99 below 2 s and zero unexpected errors. In [the separate failure case](../examples/notebook/notebook_test.go), a conflict on the second item left neither a partial write nor a receipt. Once the prerequisite existed, the same ID completed and replayed exactly. A different payload conflicted.

| Mode | Clients | Calls/s | Rate CV | p99 in ms | Max in ms |
| --- | ---: | ---: | ---: | ---: | ---: |
| Single | 1 | 571.36 / 688.61 / 667.96 | 7.95% | 4.26 / 3.11 / 4.08 | 4.41 |
| Batch | 8 | 518.45 / 267.82 / 465.36 | 25.85% | 21.16 / 249.85 / 23.54 | 250.19 |
| Mixed | 8 | 3,524.03 / 3,159.98 / 2,376.83 | 15.85% | 10.69 / 12.25 / 19.48 | 19.57 |
| Burst | 32 | 839.14 / 927.26 / 798.42 | 6.29% | 46.30 / 39.18 / 45.75 | 49.28 |

The [repeat](evidence/f3/amd64-attached-20261227/diagnostics/application-repeats.json) reuses the same load test. Its four compatible pairs each ran once for calibration, then once in each of 24 orders. All 100 fresh stores reconciled. Excluding calibration, each row contains 72 rounds and 13,824 calls. Percentiles pool individual calls and CV uses round rates. The last column counts calls of at least 100 ms.

| Pair | Mode | Median calls/s | Rate p05 | Rate CV | Within process | p99 / p99.9 / max in ms | ≥100 ms |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: |
| 11 | Single | 701.07 | 529.17 | 13.62% | 9.17% | 3.75 / 9.82 / 80.65 | 0 |
| 11 | Batch | 544.58 | 404.56 | 9.43% | 3.76% | 30.78 / 102.01 / 150.55 | 18 |
| 11 | Mixed | 3,561.81 | 1,092.93 | 26.50% | 6.61% | 16.23 / 103.07 / 384.57 | 20 |
| 11 | Burst | 975.44 | 766.67 | 11.86% | 6.17% | 50.45 / 148.02 / 154.75 | 37 |
| 12 | Single | 704.68 | 423.02 | 18.28% | 9.70% | 4.08 / 39.20 / 361.33 | 7 |
| 12 | Batch | 536.89 | 366.33 | 13.71% | 7.29% | 41.82 / 152.56 / 222.01 | 36 |
| 12 | Mixed | 3,441.22 | 1,857.58 | 21.08% | 8.22% | 16.62 / 74.22 / 162.29 | 7 |
| 12 | Burst | 1,035.54 | 741.34 | 12.72% | 7.51% | 45.47 / 73.21 / 87.89 | 0 |
| 22 | Single | 656.30 | 411.00 | 17.73% | 9.35% | 5.05 / 17.44 / 95.88 | 0 |
| 22 | Batch | 427.76 | 279.82 | 13.95% | 4.64% | 47.66 / 161.11 / 171.70 | 22 |
| 22 | Mixed | 3,055.18 | 2,042.20 | 15.97% | 8.27% | 17.83 / 28.78 / 49.85 | 0 |
| 22 | Burst | 892.27 | 735.20 | 11.29% | 5.23% | 44.73 / 101.60 / 130.74 | 15 |
| 32 | Single | 709.44 | 471.73 | 17.40% | 9.22% | 5.12 / 23.03 / 60.63 | 0 |
| 32 | Batch | 534.46 | 345.03 | 14.27% | 4.48% | 38.26 / 125.55 / 152.94 | 32 |
| 32 | Mixed | 3,609.70 | 1,650.33 | 20.45% | 6.63% | 15.71 / 87.26 / 125.14 | 6 |
| 32 | Burst | 983.62 | 581.36 | 15.17% | 7.20% | 46.44 / 198.93 / 216.62 | 40 |

In the first consumer run the second batch round reached 249.85 ms p99. It stays in the table. For the same SDK, moving from application 2 to 3 raised the median batch rate from 427.76 to 534.46 calls/s and reduced pooled batch p99 from 47.66 to 38.26 ms. The [earlier index experiment](f3-application.md#app-index) explains the change. Batch rate CV nevertheless rose from 13.95% to 14.27%. Burst p99 rose from 44.73 to 46.44 ms and burst rate CV from 11.29% to 15.17%. Each mode meets its load budget. The improvement depends on the workload.

The [phase experiment](evidence/f3/amd64-attached-20261227/diagnostics/application-phases.json) used the same pair 32 binary and a second build with temporary timers. It calibrated once and alternated the two builds for 12 measured pairs. All 26 stores reconciled. The first p99 column includes reads. Subsequent columns cover timed writes only. Slow means at least 100 ms. A wait or overlap counts when it spans at least half the call. Time overlapping a previous writer's COMMIT is already included in queue time. All durations are in ms.

| Mode | Original / timed p99 | Writes | Queue p99 | COMMIT p99 | Slow | Mostly waiting | Mostly peer COMMIT | Slowest write / its wait |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| Single | 3.44 / 4.38 | 6,912 | 0.001 | 2.396 | 0 | 0 | 0 | 70.90 / 0.00 |
| Batch | 30.72 / 24.87 | 6,912 | 20.848 | 4.072 | 8 | 8 | 0 | 181.41 / 155.57 |
| Mixed | 9.94 / 10.89 | 1,728 | 11.942 | 2.023 | 0 | 0 | 0 | 23.64 / 13.94 |
| Burst | 41.64 / 36.80 | 6,912 | 33.758 | 2.361 | 0 | 0 | 0 | 92.07 / 90.71 |

All eight timed writes above 100 ms occurred in one eight-client batch (`iteration=2`, `round=1`). The slowest took 181.41 ms, including 155.57 ms in the writer queue. Of that interval 50.11 ms overlapped earlier COMMIT calls. No timed write in that group spent half its total duration overlapping those calls. Other stages of earlier transactions also occupied the writer. The probes show where this group waited. They cannot identify the cause of the separate 249.85 ms observation or distinguish all device delays from scheduling.

<a id="native"></a>

## Native checks and recovery

Both [Linux](evidence/f3/amd64-attached-20261227/linux/f3.json) and [Windows](evidence/f3/amd64-attached-20261227/windows/f3.json) used [`68dabfc`](https://github.com/molicherry/Fons/commit/68dabfc12f7382daa72334c3b805b9c1ee97c842), Go 1.26.0, GOMAXPROCS=4, PostgreSQL 17.12 and SQLite 3.54.1. Linux also ran Redis 8.0.2. [Linux F2](evidence/f3/amd64-attached-20261227/linux/f2.json) and [Windows F2](evidence/f3/amd64-attached-20261227/windows/f2.json) used Node 24.19.0 and 24.24.0 respectively. Counts include subtests. Several suites exercise the same behavior. Keep these counts separate.

| System | F1 | F2a | F2 unit | Web writer | Browser | Web SDK | F3 maintenance | F3 CLI |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| Linux | 310 | 447 | 184 | 28 | 8 | 4 | 296 | 4 |
| Windows | 293 | 434 | 149 | 28 | 8 | 4 | 276 | 3 |

The combined Linux race run passed 889 tests across 25 packages with zero failures or skips. [Linux F2a](evidence/f3/amd64-attached-20261227/linux/f2a.json) and [Windows F2a](evidence/f3/amd64-attached-20261227/windows/f2a.json) each ran three budget rounds with eight clients. They matched processor release pins. [The notices index](evidence/f3/amd64-attached-20261227/notices-index.json) matched the dependency inventory. The [Windows cross-build](evidence/f3/amd64-attached-20261227/diagnostics/windows-cross.json) checks compilation separately.

### Short runs at 32 clients

Each row uses three measured rounds. [Linux processors](evidence/f3/amd64-attached-20261227/linux/processors.json) and [Windows processors](evidence/f3/amd64-attached-20261227/windows/processors.json) count accepted first tries per second, successful latency and explicit denials. Each denied operation succeeded on one same-ID retry. The two workspace rows per platform count completed HTTP calls per second, with no errors. Peak RSS includes lifecycle samples where available.

| Platform | Profile | Range per second | Worst p99 in ms | Rejected once | Peak RSS in KiB |
| --- | --- | ---: | ---: | ---: | ---: |
| Linux | Built-in | 905.38 – 991.09 | 37.12 | 0 | 23,352 |
| Linux | One processor | 381.11 – 401.92 | 40.62 | 327 | 93,292 |
| Linux | Pipeline | 208.06 – 224.28 | 71.19 | 360 | 133,360 |
| Linux | SQLite control | 608.37 – 666.86 | 77.62 | — | 41,884 |
| Linux | PostgreSQL control | 428.94 – 443.92 | 150.74 | — | 33,464 |
| Windows | Built-in | 506.02 – 532.63 | 65.06 | 0 | 26,260 |
| Windows | One processor | 234.06 – 237.97 | 87.35 | 225 | 106,468 |
| Windows | Pipeline | 137.71 – 139.96 | 198.87 | 142 | 143,232 |
| Windows | SQLite control | 706.77 – 926.56 | 98.60 | — | 37,800 |
| Windows | PostgreSQL control | 699.88 – 735.51 | 57.70 | — | 33,028 |

Each platform repeated both the Host and source queue checks three times. Each queue rejected 96 excess requests. Half of each waiting set was cancelled and every released slot could be filled. The largest reported p99 wait was 861 µs. Reclamation took at most 518 µs and each queue ended empty.

### Active and idle phases

Every active phase had an equally long idle phase. The [extended processor](evidence/f3/amd64-attached-20261227/linux/processors-extended.json) and [extended workspace](evidence/f3/amd64-attached-20261227/linux/f3-extended.json) runs supply the last three rows. Each pipeline cycle disables and reactivates the pipeline and runs 64 operations. A workspace cycle writes eight records. The final column counts pipeline operations matched after restart or business rows retained after cleanup.

| Platform | Profile | Minutes per phase | Cycles | Final idle RSS in KiB | Peak handles | Matched operations or retained rows |
| --- | --- | ---: | ---: | ---: | ---: | ---: |
| Linux | Pipeline | 3 | 12 | 113,800 | 16 | 2,785 |
| Linux | SQLite control | 3 | 90 | 40,524 | 30 | 12,737 |
| Linux | PostgreSQL control | 3 | 90 | 28,180 | 22 | 12,737 |
| Windows | Pipeline | 3 | 12 | 48,756 | 165 | 2,785 |
| Windows | SQLite control | 3 | 90 | 19,992 | 203 | 12,737 |
| Windows | PostgreSQL control | 3 | 90 | 18,728 | 174 | 12,737 |
| Linux | Pipeline | 30 | 120 | 89,696 | 16 | 9,697 |
| Linux | SQLite control | 30 | 900 | 34,312 | 30 | 19,217 |
| Linux | PostgreSQL control | 30 | 900 | 19,320 | 22 | 19,217 |

The long pipeline used 121 generations. Cleanup left one event, one task and one receipt in each workspace. The longest cleanup took 13,151 ms. Samples showed at most 9 PostgreSQL connections per database. Each workspace stopped within 168 ms with zero remaining workers, sessions or streams.

### HTTP interruption and offline rollback

On Linux the [interruption client](../tests/f2/http_restart_linux_test.go) stops the process at three points in separate 32-request waves and leaves another request incomplete. Headers give a lower bound on committed writes. The test reads receipts and effects before retrying only missing operations. No incomplete request committed. Confirmed operations survived and each recovered record had revision 1.

| Profile | Success header threshold | Headers received | Committed at restart | Retried | Final records |
| --- | ---: | ---: | ---: | ---: | ---: |
| postgres | 1 / 8 / 16 | 1 / 8 / 16 | 1 / 8 / 16 | 71 | 10,097 |
| sqlite | 1 / 8 / 16 | 1 / 8 / 16 | 1 / 8 / 16 | 71 | 10,097 |
| web | 1 / 8 / 16 | 1 / 12 / 20 | 1 / 18 / 26 | 51 | 10,097 |

In the final Web-only wave the client saw 20 successes before interruption. The database already held 26 committed operations. Replaying just the six missing operations completed the wave. This difference is why the recovery procedure checks receipts before resubmitting work.

The [offline recovery suite](f3-recovery.md) exercises database and artifact pins, interrupted publication and migration, ownership loss, uncertain commits and rollback. On both platforms the isolated upgrade reached revision 2. Rollback reopened revision 1. An old program, an old command and an already used copy were all refused. Linux tested Redis failure and fallback, interrupted each peer in turn and stopped under SIGTERM in 6 ms. Windows SCM stopped the LocalService process in 150 and 25 ms and released the lock and listener. Each stop scenario verified one task effect.

<a id="systems"></a>

### Windows Server 2022 amd64

[Processors](https://github.com/molicherry/Fons/actions/runs/52019748054) and [workspace](https://github.com/molicherry/Fons/actions/runs/52019748062) passed on the same revision. The [CI record](evidence/f3/amd64-attached-20261227/diagnostics/windows-runs.json) lists the three verified artifact digests. Windows ran 4 Host assembly tests and 4 embedded notebook tests. Linux supplied the full independent consumer and extended runs. The Windows [default executable](evidence/f3/amd64-attached-20261227/windows/f2a.json) stayed at 7,785,472 bytes and 168 packages, matching `386a352`.

Processor budgets use a separate fixed NTFS runner volume. The [two-volume diagnostic](evidence/f3/amd64-attached-20261227/windows/volumes.json) followed the native tests. 144 of 144 A12 groups and 24 of 24 F2a profiles met their limits. The first measurement is elapsed time for a 4 KiB write and sync, 1,024 samples per volume. Other cells show median calls/s / rate CV / worst p99 in ms. A12 rates use 12 measured groups per cell, with warmups also included for worst p99. F2a uses four eight-client runs per cell. Keep the [previous budget failures](f3-application.md#systems) when assessing other volumes.

| NTFS volume | Sync p99 / max in ms | A12 8 clients | A12 32 clients | F2a one processor | F2a pipeline |
| --- | ---: | ---: | ---: | ---: | ---: |
| System | 9.57 / 50.80 | 142.58 / 2.72% / 154.96 | 138.49 / 2.67% / 304.80 | 138.33 / 1.03% / 131.12 | 129.21 / 0.70% / 145.53 |
| Runner | 0.50 / 2.54 | 564.18 / 1.85% / 19.45 | 502.79 / 1.97% / 69.27 | 319.78 / 0.57% / 29.92 | 177.78 / 0.70% / 111.95 |

<a id="verify-app"></a>

## Recheck the evidence

Check out [the matching documentation revision](https://github.com/molicherry/Fons/tree/08ea974e54933ad9c81f1d7654617f79dd835310) with full history. It contains [this index](evidence/f3/amd64-attached-20261227/index.json) and the matching code. Use Python 3.12 and the [pinned validator](../prototypes/f0/requirements.txt). The following checks run offline, read the saved reports and compare the reconstructed A references with the archived index. No database or browser needs to be running.

```bash
set -euo pipefail
archive=docs/evidence/f3/amd64-attached-20261227
work=$(mktemp -d)
python3 -B scripts/review-f3.py --test-rejections "$archive"
python3 -B tests/f3/review_notebook.py --joined \
  --report "$archive/linux/application.json" --native "$archive/linux" > "$work/reuse.json"
python3 -B - "$archive/diagnostics/consumer-reuse.json" "$work/reuse.json" <<'PY'
import json, sys
from pathlib import Path
saved, checked = (json.loads(Path(p).read_bytes()) for p in sys.argv[1:])
if saved != checked:
    raise SystemExit("consumer reference mismatch")
print(len(checked["cases"]), "A cases")
PY
```

The index has SHA-256 `2af206d4959df62cd8454a6ce8cc689b03ebce2356784bca72c50d1d2ba9103e`. The review checked 53 files plus the index and reconstructed 32 A cases. It rejected two groups of 63 altered reports and a deliberately mismatched scope. The corrected observer also rejected 16 in-memory changes in a separate validation run, including incorrect event labels, missing runs, excessive subset counts, disabled sync settings and lost effects.

The following optional check recomputes the external observation comparisons, using the checked-out F2 validator. It reads the archived source texts only for hashing.

```bash
set -euo pipefail
archive=docs/evidence/f3/amd64-attached-20261227
python3 -B - "$archive" <<'PY'
from datetime import datetime as dt, timedelta
import hashlib, json, runpy, sys
from pathlib import Path
import statistics as st
sys.path.insert(0, "tests/f3")
from compare_data import ARMS, PLAN, summary

d = Path(sys.argv[1]) / "diagnostics"
read = lambda path: json.loads(path.read_bytes())
sha = lambda path: hashlib.sha256(path.read_bytes()).hexdigest()
smoke = runpy.run_path("scripts/review-f3.py")["smoke"]
if not __debug__:
    raise SystemExit("Use Python without -O")
log = read(d / "http-checkpoints.json")
assert set(log["profiles"]) == {"recovery", "application"}
for key, group in log["profiles"].items():
    parent = d / ("full-http-" + key + ".json")
    rows = read(parent)["runs"]
    assert group["parent_sha256"] == sha(parent)
    gaps = []
    for i, (r, cp) in enumerate(zip(rows, group["observations"], strict=True)):
        a, b = dt.fromisoformat(cp["started"]), dt.fromisoformat(cp["completed"])
        end = dt.fromisoformat(r["ended"])
        assert dt.fromisoformat(r["started"]) <= a <= b <= end
        assert abs((b - a).total_seconds() * 1000 - cp["total_ms"]) <= 2
        measured = r["result"]["measured"]
        for j, m in enumerate(measured):
            if r["iteration"] and m["p99_ms"] >= 250:
                bound = end - timedelta(seconds=sum(x["elapsed_s"] for x in measured[j+1:]))
                gaps.append(dict(process=i, measured_batch=j, latest_possible_end=bound.isoformat(),
                                 separation_ms=round((a - bound).total_seconds() * 1000, 3)))
    assert gaps == group["high_p99"]
    print(key, gaps)

path = d / "full-http-application.json"
reference = read(path)
for prefix, version, reader, launcher in (
    ("", "v1", "wait-observer.go.txt", "study-external.py.txt"),
    ("pg17-", "v2", "wait-pg17.go.txt", "study-pg17.py.txt"),
):
    observations, observers = [], set()
    for tag in ("calibration", "forward", "reverse"):
        data = read(d / ("http-observation-" + prefix + tag + ".json"))
        o = data["observer"]
        assert data["schema"] == "fons.f3-external-observation/" + version
        assert data["calibration_only"] == (tag == "calibration") and data["reversed"] == (tag == "reverse")
        assert data["artifacts"] == reference["artifacts"] and data["budget_sha256"] == reference["budget_sha256"]
        assert o["poll_ms"] == 10 and o["client_log_gap_us"] == 5000 and o["read_only"]
        if prefix:
            assert o["pg17"] == dict(server_version_num=170012, fsync="on", synchronous_commit="on",
                                    wal_sync_method="fdatasync", events=["IO.WalSync","IO.WalWrite",
                                    "Lock.transactionid","LWLock.WALWrite"])
        observers.add(o["binary_sha256"])
        fields = ["started_ns","ended_ns","databases","active","wal_sync","wal_write",
                  "other_io","lock","lwlock_or_bufferpin","other_wait"]
        if prefix:
            fields.extend(["lock_transactionid","lwlock_walwrite"])
        assert o["classification"] == fields
        assert o["watch_sha256"] == sha(d / reader)
        assert o["study_sha256"] == sha(d / launcher)
        assert o["wake_sha256"] == sha(Path("tests/f3/wake.py"))
        assert data["parent_sha256"] == sha(path) and data["verdict"] == "passed"
        assert data["client_sha256"] == reference["client_sha256"]
        assert data["binary_sha256"] == reference["binaries"]["candidate"]
        assert data["candidate"] == reference["candidate"] == log["candidate"]
        itinerary = [PLAN[0][::-1], *[x[::-1] for x in PLAN[:0:-1]]] if tag == "reverse" else PLAN
        if tag == "calibration":
            itinerary = itinerary[:1]
        expected = [(i, *ARMS[k]) for i, group in enumerate(itinerary) for k in group]
        runs = []
        for (i, label, profile), r in zip(expected, data["runs"], strict=True):
            arm = "plain" if label == "previous" else "watched"
            assert (r["iteration"], r["arm"], r["profile"], r["exit"]) == (i, arm, profile, 0)
            smoke({profile: r["result"]}, reference["budget_sha256"], {profile})
            assert (arm == "watched") == ("external" in r)
            if arm == "watched":
                assert any(row[3] for row in r["external"]["postgres"])
                for a, b, databases, active, *w in r["external"]["postgres"]:
                    assert 0 <= a < b <= r["clock_ns"] and databases in (0, 1)
                    assert len(w) == (8 if prefix else 6) and min(w) >= 0 and sum(w[:6]) <= active
                    if prefix:
                        assert w[6] <= w[3] and w[7] <= w[4]
            runs.append(dict(r, build=label))
            marks = r["stamps"]
            assert len(marks) == 18 and all(x[3] <= y[3] for x, y in zip(marks, marks[1:]))
            for first, last, m in zip(marks[::2], marks[1::2], r["result"]["measured"], strict=True):
                n, j = m["concurrency"], m["repetition"]
                assert first[:3] == [n, j, 32] and last[:3] == [n, j, 192]
                a, b = first[3], last[3]
                assert 0 <= a <= b <= r["clock_ns"] and abs(last[5] - m["p99_ms"]) <= .005001
                assert abs(last[4] - m["p95_ms"]) <= .005001 and abs(last[6] - m["elapsed_s"]) <= .005001
                if not i:
                    continue
                aligned = abs((b-a)/1e6 - m["elapsed_s"] * 1000) <= 5
                observations.append((profile, n, arm, m, aligned, r.get("external"), a, b))
        if tag != "calibration":
            assert data["comparisons"] == summary(runs)
    assert len(observers) == 1 and len(observations) == 1728
    for key in sorted(set(row[:3] for row in observations)):
        rows = [row for row in observations if row[:3] == key]
        assert len(rows) == 144
        values = [x[3]["p99_ms"] for x in rows]
        rates = [x[3]["ops_per_second"] for x in rows]
        print(version, key, "rate CV% median worst slow unaligned", st.harmonic_mean(rates),
              100 * st.pstdev(rates) / st.mean(rates), st.median(values), max(values),
              sum(x >= 100 for x in values), sum(not row[4] for row in rows))

# Only v2 checked the event names against pg_wait_events.
for slow in (True, False):
    counts = dict(rows=0, sync=0, wal=0, io=0, lock=0, light=0, xid=0, write_lock=0, sql=0, gaps=0, busy=0, throttles=0)
    ratios = {}
    for profile, n, arm, m, aligned, sample, a, b in observations:
        if arm != "watched" or not aligned or (m["p99_ms"] >= 100) != slow:
            continue
        counts["rows"] += 1
        pg = [r for r in sample["postgres"] if a <= r[0] < r[1] <= b]
        for i, k in enumerate(("sync", "wal", "io", "lock", "light"), 4):
            counts[k] += any(r[i] for r in pg)
        if n == 32:
            totals = ratios.setdefault(profile, [0] * 5)
            totals[0] += 1
            totals[1] += len(pg)
            for i, col in enumerate((4, 10, 11), 2):
                totals[i] += sum(r[col] > 0 for r in pg)
        counts["xid"] += any(r[10] for r in pg)
        counts["write_lock"] += any(r[11] for r in pg)
        counts["sql"] += any(r[1] - r[0] >= 10_000_000 for r in pg)
        for k in ("gaps", "busy", "throttles"):
            counts[k] += any(x < b and y > a for x, y, *_ in sample[k])
    print("slow" if slow else "others", counts)
    for profile, (batches, samples, *waits) in sorted(ratios.items()):
        print("c32", profile, batches, samples, *(round(v * 100 / samples, 2) for v in waits))
PY
```

Use the [native commands](f3-acceptance.md) and [independent application checks](f3-acceptance.md#application-run) at the **measured** revision for live tests. Keep the earlier [application archive](f3-application.md#verify-app) on its [own documentation revision](https://github.com/molicherry/Fons/tree/fc034011e0accc5c8257a88ec9813507acc3e22a). Its source inventory and reviewer differ. The raw reports are checksummed against local history. They do not certify physical power loss, every storage device or general SDK compatibility. ARM64 remains deferred.
