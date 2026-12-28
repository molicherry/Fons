# F3 amd64 results for the fourth notebook revision

English | [简体中文](f3-preview.zh-CN.md)

From 2026-12-27 to 2026-12-28, Linux amd64 and Windows Server 2022 amd64 passed the [native checks](f3-acceptance.md) at [`fea5bee`](https://github.com/molicherry/Fons/commit/fea5beefe74e776785cc2a55e5d4ebfd50d0ceec). The [archive](evidence/f3/amd64-preview-20261227/index.json) records the measured commit. Follow the [independent application](#external-app), [native recovery checks](#native) or [Linux extended runs](#extended) for the exact coverage.

For sustained SQLite Web writes at 32 clients, median throughput rose 5.2% and p99 fell 6.6% from `68dabfc`. Variation decreased in fixed batches and time windows. One request still exceeded 100 ms. Read throughput increased, but tail improvements did not repeat across all workloads.

The [32-client HTTP comparison](#http-native) showed a smaller median p99 with attached PostgreSQL. The primary PostgreSQL profile still had occasional slow batches, and the [application bursts](#consumer-load) still showed queueing behind earlier writes. For capacity planning, check the lowest batch rates, p99.9 and the maximum alongside the median. These measurements describe the tested fixtures.

The default CLI matched [`68dabfc`](f3-attached.md) byte for byte, with 151 packages and 8,122,633 bytes on Linux, 168 packages and 7,785,472 bytes on Windows. Changes to the [SQLite read pool](notes/implemented/architecture/2026-12-27-read-pool.md) and [PostgreSQL binding](notes/implemented/simplification/2026-12-27-postgres-binding.md) are confined to optional profiles. The [Go Host](go-preview.md) rejects stale Web activation before applying migrations. A failed required worker closes admission on its own Host. Other Hosts remain usable.

<a id="writes"></a>

## Throughput and tail latency

These Linux comparisons ran one process at a time on fresh stores. The same client, locked assets, Go version, core count and durability settings were used for both sides. Calibration, warm-up and measured batches are separate. Pairs show control / candidate and times are in ms. Rate CV is the population standard deviation divided by the mean. Higher throughput can coexist with larger variation or slower tail requests.

<a id="web-sqlite"></a>

### Web with local SQLite

The [write series](evidence/f3/amd64-preview-20261227/diagnostics/writes.json) used `68dabfc` as the control, with 24 processes per side at 32 clients. Each side matched 443,136 writes including warm-up. The table covers 442,368 measured requests in 2,304 consecutive batches of 192. Calls/s is the median process rate. CV columns show percentages for individual batches and complete time windows, excluding the final partial window of each process.

| Build | Calls/s | Batch CV | 100 ms CV | 1 s CV | p99 | p99.9 | Max | Calls ≥100 ms |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| previous | 2,110.66 | 12.80 | 13.42 | 8.79 | 29.80 | 44.69 | 104.31 | 6 |
| candidate | 2,220.67 | 12.09 | 12.56 | 8.07 | 27.82 | 42.77 | 100.28 | 1 |

The [read and mixed series](evidence/f3/amd64-preview-20261227/diagnostics/web-reads.json) compared the same Web binaries in 24 additional pairs. Each measured cell pools 36,864 requests per side. The final column counts pairs with a higher rate / lower p99. Here and in the HTTP tables, rate uses total requests over batch time and p05 is the fifth percentile of batch rates.

| Mode | Clients | Calls/s | Batch p05 | Rate CV | p99 | Max | Pairs improved |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Mixed | 1 | 1,404.63 / 1,522.24 | 1,247.82 / 1,388.33 | 7.53% / 6.02% | 2.88 / 2.46 | 54.61 / 28.84 | 22 / 15 |
| Mixed | 8 | 4,529.45 / 4,795.11 | 3,858.94 / 4,069.36 | 8.07% / 8.96% | 7.35 / 7.12 | 29.82 / 26.44 | 17 / 12 |
| Mixed | 32 | 4,793.20 / 5,063.83 | 3,977.23 / 4,268.18 | 9.63% / 9.73% | 22.93 / 22.59 | 67.53 / 36.42 | 15 / 15 |
| Read | 1 | 2,396.82 / 2,602.68 | 2,159.26 / 2,282.70 | 6.85% / 8.20% | 0.99 / 0.91 | 38.69 / 17.20 | 21 / 13 |
| Read | 8 | 7,935.51 / 8,360.92 | 6,786.57 / 7,097.64 | 10.80% / 10.57% | 3.73 / 3.57 | 14.98 / 14.29 | 16 / 11 |
| Read | 32 | 7,900.58 / 8,469.24 | 6,463.34 / 6,714.83 | 12.59% / 11.72% | 11.75 / 12.36 | 76.60 / 27.02 | 15 / 6 |

At 32 clients, read throughput increased 7.2% and mixed throughput increased 5.6%. Read p99 rose by 0.61 ms while mixed p99 fell by 0.34 ms. The mixed rate CV rose at eight and 32 clients. The [three earlier series](f3-comparisons.md) used the same Web programs and client. Counting directions within pairs across those series and this one, 32-client read throughput improved in 69 of 96 pairs, but p99 fell in exactly 48. For mixed traffic these counts were 61 and 56. Keep the read optimization for throughput. These samples do not establish a repeatable reduction in read tail latency.

<a id="http-native"></a>

### HTTP with PostgreSQL records

The [full HTTP series](evidence/f3/amd64-preview-20261227/diagnostics/full-http-attached.json) paired the regular `fons_web,fons_data` executables with `68dabfc`, without timing probes. SQLite + PG uses SQLite for control and PostgreSQL for records. PG uses PostgreSQL for both. Each cell uses 24 pairs. Latency columns show median and worst batch p99. The slow count uses batch p99 ≥100 ms. Pairs improved lists higher rate / lower median p99 / lower within-process rate CV.

| Control | Clients | Calls/s | Batch p05 | Rate CV | Median p99 | Worst p99 | Batches ≥100 ms | Pairs improved |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| PG | 1 | 252.64 / 256.79 | 208.34 / 223.56 | 10.66% / 7.60% | 7.97 / 8.64 | 32.62 / 31.84 | 0 / 0 | 10 / 9 / 12 |
| PG | 8 | 618.71 / 605.82 | 509.61 / 524.98 | 9.62% / 7.71% | 18.89 / 19.74 | 40.92 / 33.89 | 0 / 0 | 9 / 8 / 13 |
| PG | 32 | 614.64 / 615.30 | 512.28 / 537.21 | 7.95% / 8.99% | 62.76 / 61.83 | 99.09 / 123.65 | 0 / 1 | 12 / 11 / 14 |
| SQLite + PG | 1 | 330.60 / 322.31 | 290.51 / 264.05 | 9.33% / 10.06% | 7.02 / 7.38 | 18.04 / 73.08 | 0 / 0 | 10 / 10 / 9 |
| SQLite + PG | 8 | 666.29 / 669.01 | 522.57 / 507.12 | 9.28% / 10.41% | 18.33 / 18.07 | 41.47 / 111.47 | 0 / 1 | 12 / 14 / 10 |
| SQLite + PG | 32 | 684.35 / 696.87 | 574.57 / 591.45 | 9.75% / 9.26% | 56.71 / 54.10 | 121.11 / 88.84 | 2 / 0 | 13 / 18 / 16 |

At 32 clients with attached PostgreSQL, rate rose by 1.8%, median batch p99 fell from 56.71 to 54.10 ms, and no batch p99 reached 100 ms on the candidate. With PostgreSQL control the rate changed by 0.1% and worst p99 rose from 99.09 to 123.65 ms. Across the three earlier series and this one, using the same two executables and client, the attached path improved throughput in 56 of 96 pairs and median p99 in 60. For the PostgreSQL primary those counts were 48 and 47. No consistent primary improvement was demonstrated.

Two additional 100-process series used [`386a352`](evidence/f3/amd64-preview-20261227/diagnostics/full-http-application.json) and [`a828c09`](evidence/f3/amd64-preview-20261227/diagnostics/full-http-recovery.json). The table shows 32 clients. Each row compares neighbors from its own series. Results from different periods cannot isolate the effect of an individual change.

| Baseline | Control | Calls/s | Batch p05 | Rate CV | Median p99 | Worst p99 | Batches ≥100 ms | Pairs improved |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| `386a352` | PG | 627.37 / 635.93 | 539.37 / 532.34 | 8.38% / 8.46% | 62.00 / 60.73 | 100.21 / 86.66 | 1 / 0 | 15 / 15 / 12 |
| `386a352` | SQLite + PG | 607.01 / 701.55 | 491.82 / 587.98 | 11.13% / 8.50% | 64.42 / 54.33 | 98.23 / 79.50 | 0 / 0 | 23 / 22 / 16 |
| `a828c09` | PG | 535.15 / 587.56 | 400.41 / 501.26 | 11.03% / 11.73% | 72.20 / 64.08 | 127.97 / 228.38 | 3 / 1 | 21 / 18 / 11 |
| `a828c09` | SQLite + PG | 585.07 / 661.48 | 442.58 / 527.14 | 12.52% / 11.21% | 66.33 / 58.63 | 104.84 / 106.51 | 3 / 2 | 21 / 20 / 9 |

Against `386a352` the attached profile improved throughput and median p99 in 23 and 22 of 24 pairs. Against `a828c09` both controls had higher aggregate rates and lower median p99, but PostgreSQL primary reached a worst batch p99 of 228.38 ms. The rows include every measured batch.

In a separate A12 diagnostic, the [original](evidence/f3/amd64-preview-20261227/diagnostics/http.json) and [reversed](evidence/f3/amd64-preview-20261227/diagnostics/http-inverted.json) runs used probes on both sides and compared with `a828c09`. This table keeps all batches. Timing overhead and a different client schedule limit comparisons with the regular programs.

| Control | Clients | Calls/s | Rate CV | Median p99 | Worst p99 |
| --- | --- | ---: | ---: | ---: | ---: |
| PG | 1 | 217.24 / 244.81 | 7.80% / 15.15% | 8.58 / 7.52 | 17.17 / 23.15 |
| PG | 8 | 597.89 / 657.80 | 6.13% / 10.70% | 19.31 / 17.50 | 85.17 / 68.80 |
| PG | 32 | 588.40 / 656.47 | 8.05% / 6.70% | 67.60 / 57.91 | 92.58 / 95.94 |
| SQLite + PG | 1 | 297.00 / 329.17 | 3.62% / 8.76% | 6.56 / 6.72 | 10.25 / 38.14 |
| SQLite + PG | 8 | 671.03 / 693.58 | 7.96% / 13.10% | 16.76 / 16.57 | 77.54 / 186.67 |
| SQLite + PG | 32 | 654.59 / 651.71 | 9.32% / 17.84% | 58.24 / 55.46 | 137.76 / 227.38 |

The two orders reconciled 342,784 effects with zero request errors. On the attached path at 32 clients the candidate's worst batch p99 was 227.38 ms. That request waited 217.68 ms for a publisher and spent 3.63 ms in its own SQL COMMIT. With PostgreSQL control the corresponding values were 95.94, 89.34 and 0.84 ms. These are the same requests within each profile. Summing maxima from unrelated requests would give a misleading result.

Across both orders the attached path at 32 clients recorded 30 / 238 waits of at least 100 ms for the [two publishing slots](../internal/workspace/events.go). All 238 candidate waits were in the last process of the original order, within 5.36 seconds of one another. The other three candidate processes recorded none. Combining publisher intervals covered at least half the wait in 237 cases, with no single interval that long. Combining recorded COMMIT intervals covered half in eight cases. Intervals below 10 ms were omitted by the probe. These counts overlap and cannot distinguish storage pressure from scheduling delays.

To reproduce the counts, read each process's `clock.stages`, filter by `c32` and interpret the last two fields as start and duration in nanoseconds. For each `publish_wait`, clip the `publisher` intervals to that wait, merge overlapping spans and compare their total length with half the wait. Repeat for `commit`. The elapsed range uses the earliest wait start and the latest end in the process.

<a id="external-app"></a>

## Independent Go application

[The notebook](../examples/notebook/go.mod) imported only `sdk/go` and `sdk/host` from Fons. The [Linux application report](evidence/f3/amd64-preview-20261227/linux/application.json) covers all eight [E checks](acceptance-spec.md#external), including the custom transport and replaceable clients. The [case index](evidence/f3/amd64-preview-20261227/diagnostics/consumer-reuse.json) resolves 43 references to 32 distinct A cases. Each reference points to an existing test or field in the native reports. The application supplies the extra observations below.

| Case | Observation | Report fields |
| --- | --- | --- |
| E01 | Built outside the checkout with no module replacement. Started `catalog` before `notes`, drained both, reopened and upgraded. | `builds`, `tests.race` |
| E02 | 2,304 calls, 432 reads, 1,872 receipts and 5,904 rows reconciled. With 32 calls held, the next was rejected in 4 µs. Admission resumed after release. | `workload`, `tests.pressure` |
| E03 | Owner-defined tables, projections, indexes and retention. Trimming two entries preserved four replays and the second owner's catalog. | `upgrade`, `workload.final` |
| E04 | The JSON line adapter authenticated requests separately. Checked cancellation, expiry, revocation during planning and HTTP 401 after session revocation. | `tests.race`, `presentation` |
| E05 | Two embedded Hosts and two separate processes kept their own data, epochs and credentials. A peer continued to revision 2 while the interrupted side recovered at 1. | `peers`, `tests.race` |
| E06 | The headless client worked alone. The CLI and a React editor in Chromium alternated writes on the Web Host and agreed on four receipts. | `presentation` |
| E07 | The default CLI stayed byte-identical on each platform. Both idle notebook builds used no sockets or disk transfers during sampling. | `default`, `idle`, `builds.42` |
| E08 | Eight SDK and application pairs, the archived binary, three interrupted upgrades and three rollbacks. Editors 1.0.0 and 1.1.0 ran. React 18.3.1 was refused. | `builds`, `upgrade`, `presentation` |

The first digit identifies notebook revisions 1–4. The second selects the first SDK (`4eb3179`) or the current one. Pairs `21`, `31` and `41` refused startup without taking ownership. `12` reopened its own data. `3p` is the exact [deployed revision 3](f3-attached.md#external-app), with its original SDK. A fresh `32` build works for a new slot but cannot replace `3p` at the same revision. The upgrade path was `11 → 22 → 3p → 42`.

A failure during selection left both owners on the prior program. After a schema change only the new program could resume on the interrupted copy. Revision 4 introduced no DDL, so the prior program could still replay at that cut. All three upgrades resumed with four receipts. Each preserved copy at 3, 2 and 1 replayed four operations with its own executable. Eight invalid upgrades failed, including 2 → 4. Rollback assumes the previous copy is intact and offline. It cannot recover later writes.

The [consumer builds](go-preview.md) used a private file proxy and isolated module cache. Neither linked PostgreSQL, Redis, Wasm or the workspace. The table shows peaks across three quiet five-second samples per build. CPU time is the maximum used in one sample. Each had two goroutines at EOF.

| Build | Packages | Bytes | RSS (KiB) | Handles | Threads | CPU (ms) |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| headless | 151 | 7,602,441 | 9,812 | 9 | 7 | 10 |
| web | 225 | 11,571,465 | 12,512 | 9 | 7 | 10 |

<a id="consumer-load"></a>

### Independent load and backpressure

The [E02 series](evidence/f3/amd64-preview-20261227/diagnostics/application-repeats.json) started 155 processes. All five calibrations and 30 balanced rounds of five builds reconciled their effects. The table covers 90 batches of 192 calls per row. `single` runs one writer. `batch` runs eight writers with eight records per operation. `mixed` uses eight clients with three reads per write. `burst` releases 32 callers together in each wave. Rates count calls, including reads. The p99 budget applies to individual batches. Pooled percentiles and worst calls show other parts of the distribution.

| Mode | Pair | Calls/s | Rate CV | p99 (ms) | p99.9 | Max | Calls ≥100 ms |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: |
| single | 11 | 694.06 | 13.34% | 3.87 | 9.15 | 40.26 | 0 |
| single | 12 | 728.87 | 12.42% | 3.50 | 9.35 | 35.92 | 0 |
| single | 22 | 684.41 | 11.05% | 3.85 | 8.76 | 82.96 | 0 |
| single | 32 | 715.58 | 12.72% | 3.68 | 9.64 | 46.92 | 0 |
| single | 42 | 704.14 | 12.97% | 3.73 | 7.74 | 25.95 | 0 |
| batch | 11 | 535.43 | 11.73% | 30.34 | 50.06 | 83.45 | 0 |
| batch | 12 | 541.91 | 12.47% | 30.99 | 44.03 | 55.63 | 0 |
| batch | 22 | 444.70 | 9.95% | 37.67 | 52.34 | 110.10 | 4 |
| batch | 32 | 550.59 | 9.26% | 26.03 | 37.51 | 74.18 | 0 |
| batch | 42 | 541.73 | 11.53% | 27.32 | 55.77 | 81.98 | 0 |
| mixed | 11 | 3,363.70 | 17.27% | 15.23 | 25.79 | 47.09 | 0 |
| mixed | 12 | 3,404.28 | 18.62% | 15.80 | 31.32 | 34.95 | 0 |
| mixed | 22 | 2,959.18 | 17.91% | 17.20 | 36.18 | 175.55 | 8 |
| mixed | 32 | 3,611.56 | 13.45% | 12.79 | 19.60 | 32.50 | 0 |
| mixed | 42 | 3,513.33 | 16.16% | 13.36 | 26.89 | 44.50 | 0 |
| burst | 11 | 955.55 | 13.78% | 43.07 | 58.18 | 66.37 | 0 |
| burst | 12 | 987.65 | 16.03% | 45.34 | 144.77 | 172.16 | 24 |
| burst | 22 | 897.31 | 13.23% | 45.40 | 219.52 | 241.67 | 26 |
| burst | 32 | 996.50 | 13.08% | 41.87 | 55.68 | 66.50 | 0 |
| burst | 42 | 980.84 | 12.72% | 41.35 | 90.75 | 103.05 | 3 |

The [phase comparison](evidence/f3/amd64-preview-20261227/diagnostics/application-phases.json) used two calibration processes and twelve further pairs of `42`. The [diagnostic copy](../tests/f3/notebook_phases.py) added monotonic timestamps around the writer queue and transaction. P99 compares all calls in the regular and timed processes. For writes taking at least 100 ms, each count identifies a phase that occupied at least half the call. Time behind another writer's commit overlaps the queue. Counts cannot be added. The final column shows the slowest timed write and its component times in ms.

| Mode | p99 regular / timed | Writes | ≥100 ms | Queue | Peer commit | Own commit | Callback | Call / queue / peer / own |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| single | 3.74 / 3.94 | 6,912 | 0 | 0 | 0 | 0 | 0 | 75.19 / 0.00 / 0.00 / 74.12 |
| batch | 29.47 / 32.21 | 6,912 | 0 | 0 | 0 | 0 | 0 | 60.80 / 52.72 / 9.06 / 1.48 |
| mixed | 12.71 / 15.60 | 1,728 | 0 | 0 | 0 | 0 | 0 | 30.32 / 24.42 / 14.75 / 5.05 |
| burst | 46.57 / 52.22 | 6,912 | 7 | 7 | 7 | 0 | 0 | 108.29 / 101.36 / 72.74 / 0.76 |

Revision 4 on the new SDK sustained 981 burst calls/s with p99 of 41.35 ms, close to the 996 calls/s and 41.87 ms of revision 3 built with that SDK. Three regular `42` bursts exceeded 100 ms at the request level. In the separate timed build all seven such waits overlapped preceding commits for at least half of the call. The slowest write spent 101.36 of 108.29 ms queued and 0.76 ms in its own COMMIT. The probes changed p99 in each mode. Their timestamps explain individual samples and cannot establish the same cause in the regular run.

<a id="native"></a>

## Native checks and recovery

[Linux](evidence/f3/amd64-preview-20261227/linux/f3.json) and [Windows](evidence/f3/amd64-preview-20261227/windows/f3.json) used Go 1.26.0 with `GOMAXPROCS=4`, SQLite 3.54.1 and PostgreSQL 17.12. Linux also used Redis 8.0.2. Counts include subtests in each suite. Some checks overlap. The [combined Linux race run](evidence/f3/amd64-preview-20261227/diagnostics/linux-combined-race.json) passed 898 tests in 26 packages, with no failed or skipped tests. The two timed workloads ran separately.

| System | F1 | F2a | F2 unit | Web writer | Browser | Web SDK | F3 maintenance | F3 CLI |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| Linux | 315 | 452 | 185 | 29 | 8 | 4 | 297 | 4 |
| Windows | 298 | 439 | 150 | 29 | 8 | 4 | 277 | 3 |

In [Linux processor](evidence/f3/amd64-preview-20261227/linux/processors.json) and [Windows processor](evidence/f3/amd64-preview-20261227/windows/processors.json) short runs, each of three 32-client rounds counted accepted first attempts. Every rejected operation succeeded on a single retry with its original ID. The last two rows per platform show HTTP workspace writes. The table lists the worst of three batch p99 values in ms and peak resident memory in KiB. Use the ranges to assess variation within each run.

| System | Profile | Calls/s range | Median | Worst p99 | Rejected once | RSS peak |
| --- | --- | ---: | ---: | ---: | ---: | ---: |
| Linux | builtin | 449.17–811.77 | 794.45 | 157.02 | 0 | 23,508 |
| Linux | single | 320.91–380.29 | 342.17 | 46.77 | 327 | 92,676 |
| Linux | pipeline | 188.24–208.65 | 199.73 | 105.30 | 342 | 135,040 |
| Linux | SQLite + PG | 445.23–506.73 | 487.17 | 133.05 | — | 41,956 |
| Linux | PG | 544.44–564.40 | 563.58 | 67.43 | — | 33,832 |
| Windows | builtin | 491.20–501.91 | 492.17 | 66.84 | 0 | 26,232 |
| Windows | single | 226.74–228.16 | 227.18 | 89.39 | 232 | 96,740 |
| Windows | pipeline | 131.89–134.59 | 134.42 | 219.96 | 127 | 136,856 |
| Windows | SQLite + PG | 589.96–611.01 | 597.08 | 69.83 | — | 37,888 |
| Windows | PG | 483.96–499.56 | 491.47 | 80.30 | — | 32,828 |

Both queue checks ran three times on each system. Host and source queues each refused 96 excess requests. Waiting clients cancelled 96 and 48 requests respectively. All slots were reclaimed, each queue ended empty and wait p99 was at most 2,741 µs. With SQLite and PostgreSQL, isolated recovery advanced to revision 2, rejected old commands and binaries, and verified rollback to the untouched revision 1 deployment.

The [Linux interruption test](../tests/f2/http_restart_linux_test.go) discarded response bodies and stopped the process after at least 1, 8 and 16 success headers. Committed operations matched the success headers in all nine interruptions. The client still lacked the response bodies. After restart, a request was repeated only if both the authorized receipt check and an independent SQL query found no result. Each store reconciled the original write and 96 additional operations.

| Profile | Headers received | Committed before restart | Retried | Reconciled |
| --- | ---: | ---: | ---: | ---: |
| Web | 1 / 10 / 20 | 1 / 10 / 20 | 65 | 97 |
| SQLite + PG | 1 / 8 / 16 | 1 / 8 / 16 | 71 | 97 |
| PG | 1 / 8 / 16 | 1 / 8 / 16 | 71 | 97 |

<a id="systems"></a>

### Windows Server 2022 amd64

The [processor job](https://github.com/molicherry/Fons/actions/runs/52149559695) and [workspace job](https://github.com/molicherry/Fons/actions/runs/52149559705) passed on the measured commit. The [three downloads](evidence/f3/amd64-preview-20261227/diagnostics/windows-runs.json) matched the GitHub artifact digests. Processor data used a separate fixed NTFS volume on the runner. The [two-volume diagnostic](evidence/f3/amd64-preview-20261227/windows/volumes.json) ran afterwards. The two SCM stops took 150 and 25 ms. Linux SIGTERM took 12 ms. Both systems checked one durable task effect.

Windows ran 10 Host checks and 4 notebook tests in the independent module with Web enabled. Native headless and Web executables matched the [Linux cross-builds](evidence/f3/amd64-preview-20261227/diagnostics/windows-cross.json) byte for byte, including sizes of 7,591,936 and 11,642,368 bytes. Windows used the same SDK export, application sources, imports and module locks as Linux. Linux alone ran the full application upgrade matrix, browser handoff and extended profiles.

<a id="extended"></a>

### Linux extended checks

Three profiles ran for 30 minutes under load, then 30 minutes idle, in sequence. [The processor pipeline](evidence/f3/amd64-preview-20261227/linux/processors-extended.json) checked 121 distinct generations and matched 9,697 operations after restart. [The two workspaces](evidence/f3/amd64-preview-20261227/linux/f3-extended.json) retained 19,217 and 19,217 records respectively, each with one task, event and receipt after cleanup. Each retired 900 tasks and stopped with no sessions, streams or workers.

| Profile | Cycles | Peak KiB | Idle KiB first / last | Idle MiB/min | Idle handles first / last | Idle disk Δ bytes | Peak PG connections | Cleanup ms |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| pipeline | 120 | 136,608 | 131,024 / 89,536 | -0.941 | 16 / 16 | 0 | — | — |
| PG | 900 | 33,860 | 26,428 / 19,976 | -0.228 | 22 / 22 | -49,152 | 9 | 5282 |
| SQLite + PG | 900 | 40,344 | 34,800 / 30,876 | -0.191 | 30 / 30 | 16,384 | 8 | 4209 |

Memory is resident set size. Idle slopes use all samples. The [limits](f3-acceptance.md) apply to these fixtures and durations. They cannot predict resource use over longer deployments.

The SQLite-control and PostgreSQL-control fixtures shut down in 12 and 11 ms respectively. Each stopped with zero sessions, streams and workers. The processor's 16 open handles and 63,595,268 bytes on disk were the same at the start and end of its idle phase.

## Interrupted comparisons

The Linux environment restarted during the following attempts. Each report used for acceptance came from a fresh run of its entire stage, including any calibration. No partial sample was carried over. We retained the private logs and the first successful Web calibration separately. The log digests below identify incomplete attempts. They cannot reconstruct missing timing samples. After reconnecting, the machine still reported an AMD EPYC 9V74 with four logical CPUs available. Compare paired measurements within each period.

| Attempt | Workload | Last marker | Console SHA-256 |
| --- | --- | --- | --- |
| 1 | Sustained Web writes | 7 / 24 ended | `10904d015fdadc3616f2eb77ef6e44f1bde78be89b0dd6f91c968833b08cf58a` |
| 2 | HTTP with probes | 7 / 8 started | `6317654c2957d1c1a0fabc515337e36746cde816cbd3fd12642a625975454537` |
| 3 | HTTP vs `68dabfc` | 18 / 100 started | `858ab5550269d40ca4d26fd54711f02d19eee326092fc7a77385774d6719644b` |
| 4 | HTTP vs `a828c09` | 26 / 100 started | `2367b06428146db49426a550302f9ca0ba5267d470431ce2b484fe9c534844bb` |
| 5 | HTTP vs `386a352` | 56 / 100 started | `febea1e35a80225fb235aa3b1ef863d32b1759624c627d4f21860a12b01b0014` |

## Offline review

Use the checkout containing the [evidence index](evidence/f3/amd64-preview-20261227/index.json), full commit history and the [pinned Python environment](f3-acceptance.md#application-run). Run from the repository root. The first command checks the archived results and the rejection cases. The second rebuilds the A/E mapping from the original native fields. Compare the parsed objects to ignore whitespace and key order.

```bash
set -eu
archive=docs/evidence/f3/amd64-preview-20261227
python3 -B scripts/review-f3.py --test-rejections "$archive"
python3 -B - "$archive" <<'PY'
from pathlib import Path
import json, subprocess, sys

root = Path(sys.argv[1])
original = json.loads((root / 'diagnostics/consumer-reuse.json').read_bytes())
rebuilt = subprocess.check_output([sys.executable, '-B', 'tests/f3/review_notebook.py',
    '--joined', '--report', root / 'linux/application.json', '--native', root / 'linux'])
if json.loads(rebuilt) != original:
    raise ValueError('different A/E mapping')
print(len(original['cases']), 'matched cases')
PY
```

The reviewer verified 43 files, rejected 88 altered application and comparison reports, 66 other altered reports and the wrong evidence scope. The A/E join matched 32 distinct cases.

The [earlier Linux comparisons](f3-comparisons.md) retain an incomplete E02 run, an independent retry and three series of Web and HTTP measurements on a different commit. They have their own index and checks. The [F4 rehearsal](f4-preview.md) stages a local Linux archive from the reviewed commit. ARM64, physical power loss and storage controller faults remain outside this qualification.
