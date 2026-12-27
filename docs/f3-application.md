# F3 independent application and write performance

English | [简体中文](f3-application.zh-CN.md)

For the subsequent [attached-store fix and amd64 verification](f3-attached.md), see `68dabfc`. To reproduce the results on this page, check out [the original documentation commit](https://github.com/molicherry/Fons/tree/fc034011e0accc5c8257a88ec9813507acc3e22a) with the matching review scripts. The measurements below still describe `386a352`.

**Linux amd64 at `386a352`**. The [independent notebook](go-preview.md) exercised all eight [E capabilities](acceptance-spec.md#external), including both conditional ones. The [default CLI](evidence/f3/amd64-application-20261226/linux/f2a.json) still has the same bytes and dependencies as `a828c09`. See [the write comparison](#writes), [the recovery and load checks](#native), [coverage by platform](#systems) and [how to verify the reports](#verify-app).

The largest repeatable gain was in [Web-only SQLite writes](#writes). All 24 pairs in each of two independent series improved both throughput and p99. In the latest one, median throughput rose from 1,033.42 to 1,921.26 calls/s and pooled p99 fell from 64.68 to 36.60 ms. One-second rate variation decreased. Fixed 192-call batch rate variation increased. The [notebook bursts](#app-load) and [mixed storage HTTP comparisons](#http-native) still show intermittent stalls.

The evidence applies to a trusted Go application with one local SQLite slot per Host. It uses a JSON-lines transport and optionally a loopback React editor. A separate workspace exercises multi-source data, workers and recovery. The notebook does not advertise an external processor ABI, Redis, remote identity or a distributed write protocol. The [earlier import failure](f3-stability.md#external-evidence) still describes those earlier builds. Distribution and a stable Go contract remain in F4.

<a id="external-app"></a>

## What the independent application verified

The [report](evidence/f3/amd64-application-20261226/linux/application.json) identifies 32 distinct A cases in `cases.*.reuse`. Keep each existing case's limits and verdict. An A case can appear in several rows. The links in `cases.*.evidence` identify the additional consumer observations. The [reviewer](../tests/f3/review_notebook.py) checks the mapping in both languages, the native report commits, processor parent digest, workspace parent digest, default binary and A08 artifact pins. The [platform reviewer](../scripts/review-f3.py) checks the underlying native tests.

| Case | Consumer observation | Report fields |
| --- | --- | --- |
| E01 | `example.net/notebook` registers `catalog` and `notes`, starts dependencies first, writes, closes in reverse order, reopens and upgrades. | `builds`, `tests.race.TestIndependentHosts`, `upgrade` |
| E02 | 2,304 calls. 432 reads and 1,872 committed commands. No failed load calls. The separate pressure case filled 32 slots, saw one explicit rejection in 6 µs and succeeded after release. | `samples`, `workload`, `tests.pressure` |
| E03 | The owner defined its revision journal, query, index, two schema changes and retention. Two old rows were trimmed. Original receipts remained replayable. The other owner kept its label. | `upgrade`, `workload.final` |
| E04 | CLI authentication, scope denial, timeout, cancellation, revocation during planning and expiry left only the one authorized effect. Browser readers could not replay a write. Revoked grants returned HTTP 401. | `tests.race.TestIndependentIngress`, `presentation.clients` |
| E05 | Two embedded Hosts isolated the same record key. A second process continued to revision 2 while its peer was killed and replayed revision 1 on restart. Two live Web processes rejected each other's sessions. | `tests.race.TestIndependentHosts`, `peers`, `presentation.denied_peer_sessions` |
| E06 | A headless program ran on its own. In the optional Web build the CLI and the real Chromium editor alternated four revisions, read back the same state and matched receipts. | `presentation`, `builds.32.profiles` |
| E07 | Linked packages, binary sizes and six process windows checked separately. No listeners, extra pool, retained application worker or plugin files in either idle profile. | `default`, `builds.32.profiles`, `idle` |
| E08 | Six app and SDK pairs, two compatible editor releases, one incompatible editor, stored data, interrupted selection, resumption and rollback. | `builds`, `upgrade`, `presentation` |

The [case index](evidence/f3/amd64-application-20261226/diagnostics/consumer-reuse.json) links each reused observation to the named, package-qualified tests and native fields in the [reference list](../tests/f3/notebook_reuse.json). A04-03 covers expiry of local credentials. No remote policy service was configured. The cross-source denial in A09-04 applies to the separate workspace. A12-01 covers the two amd64 platforms. No notebook command emits asynchronous events or tasks, so A10 remains with the workspace.

### Build and compatibility

The [build driver](../tests/f3/notebook_build.py) exported Go modules from the source objects using local file proxies. A separate directory contained only the application and its locks. It removed the developer `replace`, disabled the Go workspace, checked the module archive and the lock sums, then switched the Go proxy off for verification and read-only builds. Tests and production imports from Fons were limited to `sdk/go` and `sdk/host`. The [contract package](../sdk/go/module.go) imports only the Go standard library. Trusted repositories own their SQL. This preview does not isolate untrusted Go code.

The test creates a disposable Go module cache, imports only locked third-party dependencies from an existing download cache and resolves Fons exclusively through its local file proxy. The reviewer reconstructs the export from Git and checks the zip digest, Go module checksum and `go.mod` checksum. This keeps the sparse preview out of the caller’s module cache. Use the full Git history and a populated third-party cache for a repeat.

In each pair, the first digit selects the application and the second selects the SDK. Use `1` for `4eb3179`, `2` for `fb0f0cd` and `3` for `386a352`. Only the first two commits supply SDK exports (`go/preview.1` and `go/preview.2`). The reviewer compared the SDK in `386a352` with the second export using its original version prefix. Every byte matched. The earlier four headless builds also matched [their previous records](evidence/f3/amd64-application-20261226/diagnostics/fb0f0cd-application.json) including program digests.

| Pair | Headless bytes | Observation |
| --- | ---: | --- |
| 11 | 7,594,249 | Initialized the original store. Reopened its saved copy. |
| 12 | 7,602,441 | The first application built against SDK 2, wrote an entry and read it after restart. |
| 21 | 7,602,441 | Refused SDK 1 before creating a file in the slot. |
| 22 | 7,602,441 | Upgraded a copy of 11, used the covering index and restored the second snapshot. |
| 31 | 7,602,441 | Refused SDK 1 before creating a file in the slot. |
| 32 | 7,602,441 | Upgraded a copy of 22. Ran the embedded, headless, browser and resource checks. |

The [offline upgrade check](../tests/f3/notebook_checks.py) started with four rows and four receipts, including a 1,024-byte note. It rejected six disposable copies with a wrong program pin, altered migration checksum, changed contract, missing retry window, changed binding or direct jump from 1 to 3. At each valid step an injected error on the second module selection left both release pins and configuration revisions unchanged after the schema migration. The previous program refused that copy. The candidate resumed with the original pin and verified the migration checksum, selection and indexed lookup. Both direct downgrades failed.

Revision 2 added a byte count and the `notebook_latest` index. Revision 3 kept the count and used the primary key to read the newest entry without sorting. The [index comparison](#app-index) explains this choice. Trimming two old rows left byte counts 6 and 7, the second owner's label, all one-hour retry windows and five receipts including the trim command. All four original operations still returned their exact results. Rollback reopened copies of each intact snapshot with its original binary and replayed all four operations. This procedure requires offline cutover. A snapshot cannot restore subsequent writes.

The optional handler reused the [A08 build fixture](../web/editor-fixtures.mjs). Chromium 154.0.8037.57 used editor 1.0.0 and 1.1.0. A React 18.3.1 mismatch, stale expected revision, missing binding and changed binding all left the original editor selected. The application reloaded the pinned releases after restart without the publication directories. CLI and Web share command authorization. The application remains responsible for issuing and revoking credentials.

<a id="app-load"></a>

### Notebook load

The [same test](../examples/notebook/load_test.go) made three rounds of 192 calls per mode, using 1,024-byte text, GOMAXPROCS=4 and SQLite FULL. Timings start after operation ID allocation for writes. Wall time includes allocation. Every round required at least 30 calls/s, p99 below 2 s and zero unexpected errors. Each row shows the three rates and three p99 values in execution order. CV is the population standard deviation divided by the mean. These short trials include startup effects.

| Mode | Clients | Calls/s | Rate CV | p99 in ms |
| --- | ---: | --- | ---: | --- |
| Single write | 1 | 631.85 / 598.93 / 325.13 | 26.51% | 3.37 / 5.26 / 25.63 |
| Atomic eight-row batch | 8 | 487.05 / 471.63 / 475.14 | 1.38% | 20.86 / 22.93 / 22.15 |
| Three reads per write | 8 | 3,303.40 / 3,092.18 / 2,682.02 | 8.53% | 10.33 / 10.83 / 16.25 |
| Six synchronized bursts | 32 | 919.61 / 431.86 / 725.81 | 28.96% | 34.40 / 221.04 / 44.53 |

The [independent check](../tests/f3/notebook_checks.py) matched each result and operation ID against all 5,904 journal rows in read-only snapshots after shutdown. The separate [batch fault](../examples/notebook/notebook_test.go) failed after its first row. No partial mutation or receipt survived. A retry with the same ID committed all rows once. The [original application report](evidence/f3/amd64-application-20261226/diagnostics/application-6d00409.json) retains the 159.22 ms batch p99 on `6d00409`. The [next run](evidence/f3/amd64-application-20261226/diagnostics/application-63a764f.json) recorded 15 calls of at least 100 ms in a burst round, with p99 of 155.52 ms.

At `386a352` the same check also enumerates all expected target groups from the workload. It rejects an unrequested key even when the journal and receipt agree on that key. It checks ordered batch members, application, scope, contract, outcome and retry window before matching the returned data to the stored rows.

### Variation across releases

The [repeat](evidence/f3/amd64-application-20261226/diagnostics/application-repeats.json) calibrated 11, 12, 22 and 32 once each. The next 24 orders used all permutations. Within each block of four, each pair took each position once. All 100 stores passed the same checks at shutdown. Exclude calibration. Each mode per pair has 24 processes, 72 rounds and 13,824 calls. The rate CV uses all 72 rates. The next column is the median of the 24 within-process CVs. The percentiles pool individual calls.

| Pair | Mode | Median calls/s | Rate CV | Within-process CV | p99 / p99.9 / max in ms | ≥100 ms |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| 11 | Single | 722.08 | 17.38% | 8.32% | 4.02 / 16.23 / 103.85 | 1 |
| 11 | Batch | 546.72 | 12.37% | 5.01% | 31.02 / 98.52 / 277.20 | 13 |
| 11 | Mixed | 3,593.61 | 16.10% | 6.62% | 12.54 / 26.24 / 198.24 | 7 |
| 11 | Burst | 985.65 | 15.70% | 7.21% | 44.76 / 95.83 / 114.69 | 9 |
| 12 | Single | 703.85 | 14.84% | 7.42% | 3.75 / 11.40 / 70.72 | 0 |
| 12 | Batch | 531.98 | 12.59% | 5.63% | 34.51 / 111.22 / 143.72 | 19 |
| 12 | Mixed | 3,593.48 | 22.79% | 6.45% | 15.39 / 98.94 / 265.32 | 12 |
| 12 | Burst | 1,017.56 | 15.90% | 5.41% | 50.66 / 108.39 / 129.49 | 21 |
| 22 | Single | 687.80 | 13.42% | 7.60% | 4.34 / 12.76 / 52.48 | 0 |
| 22 | Batch | 429.17 | 11.07% | 6.59% | 39.98 / 112.57 / 152.26 | 20 |
| 22 | Mixed | 3,085.28 | 14.84% | 8.37% | 16.50 / 30.31 / 41.00 | 0 |
| 22 | Burst | 894.93 | 11.29% | 3.67% | 40.70 / 80.56 / 101.37 | 3 |
| 32 | Single | 684.90 | 14.31% | 9.33% | 4.07 / 14.39 / 54.44 | 0 |
| 32 | Batch | 519.48 | 11.59% | 4.26% | 31.44 / 140.02 / 230.47 | 24 |
| 32 | Mixed | 3,615.13 | 14.29% | 5.67% | 12.57 / 29.54 / 50.86 | 0 |
| 32 | Burst | 991.08 | 11.74% | 4.43% | 38.89 / 114.92 / 144.34 | 31 |

In the release comparison, changing only the SDK on the first application (11 → 12) retained the older source and input. Comparing 22 → 32 kept SDK 2 constant. These programs matched the [older series](evidence/f3/amd64-application-20261226/diagnostics/fb0f0cd-application-repeats.json) for all three common executable digests. In 24 paired processes the median batch rate improved 23 times, the mixed rate 20 times and the burst rate 23 times. Median round p99 was lower in 22 pairs for each of those modes. The fifth percentile of batch rates went from 335.48 to 397.93 calls/s. Single-write median rates were close. Keep the raw order when assessing these changes.

The tail above p99 behaved differently. With 32, 31 burst calls reached 100 ms in just three processes. Iteration 14 accounted for 22 of them. With 22, there were three in one process. The worst batch-round p99 rose from 151.46 to 227.66 ms. All four pairings had at least one round with a 100 ms call during iterations 23 and 24 combined. These measurements cannot establish the cause of that cluster. The initial [consumer report](evidence/f3/amd64-application-20261226/linux/application.json) separately retains all nine slow calls and p99 of 221.04 ms in the second burst round.

### Where the notebook waits

The [separate timing run](evidence/f3/amd64-application-20261226/diagnostics/application-phases.json) paired the identical 32 test binary with a [temporary overlay](../tests/f3/notebook_phases.py) built from the same locked files. One calibration pair and 12 measured pairs used 26 fresh stores. Order alternated. Each program issued 27,648 measured calls including reads. Only the overlay recorded phase boundaries. All stores passed reconciliation. Both p99 values in the second column include reads. The remaining columns describe only writes in the timed build.

| Mode | Unmodified / timed p99 in ms | Timed writes | Queue p99 / max in ms | COMMIT p99 / max in ms | ≥100 ms writes | Mostly waiting | Mostly during peer COMMIT |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| Single | 3.56 / 3.95 | 6,912 | 0.001 / 0.123 | 2.603 / 24.395 | 0 | 0 | 0 |
| Batch | 33.85 / 36.98 | 6,912 | 29.890 / 91.515 | 4.487 / 20.347 | 0 | 0 | 0 |
| Mixed | 12.31 / 14.40 | 1,728 | 16.661 / 20.550 | 2.758 / 5.595 | 0 | 0 | 0 |
| Burst | 37.80 / 43.00 | 6,912 | 39.834 / 62.262 | 2.589 / 15.426 | 0 | 0 | 0 |

The queue starts immediately before acquiring the application writer permit. A call counts as mostly waiting if this interval spans at least half of its end-to-end time. Intersections with earlier COMMIT intervals use the same rule. They form a subset of waiting time and must not be added to it. COMMIT spans the SQL driver call and includes scheduling. These probes cannot isolate physical device latency or attribute any individual spike in an unmodified program.

In the [22 timing run](evidence/f3/amd64-application-20261226/diagnostics/fb0f0cd-application-phases.json) and the [32 timing run](evidence/f3/amd64-application-20261226/diagnostics/application-phases.json), take the timed writes of at least 100 ms. Count affected rounds out of 36 and calls where one earlier writer held its permit from reservation through confirmed COMMIT for at least half the slow call. The queue share divides summed waits by summed latencies. Break down each wait by overlap with preceding writers' three intervals, from reservation to epoch check, through the transaction callback and through COMMIT. The remainder includes any handoff gaps. This counts the impact on each waiter, so these totals cannot be read as elapsed wall time.

| Pair | Mode | Slow writes | Rounds | Single peer | Queue share | Wait split in % by begin / callback / COMMIT / other |
| --- | --- | ---: | ---: | ---: | ---: | ---: |
| 22 | Batch | 53 | 7 | 32 | 85.6% | 7.3 / 63.6 / 26.6 / 2.5 |
| 22 | Burst | 7 | 1 | 0 | 92.5% | 4.8 / 68.9 / 24.1 / 2.2 |
| 32 | Batch | 0 | 0 | 0 | — | — |
| 32 | Burst | 0 | 0 | 0 | — | — |

The callback includes control checks, authorization, repository operations, receipt storage and scheduling. A large share here does not identify the slow SQL statement or an application callback alone. Grouping writes in the Web-only path requires a fixed operation without external effects. Public owners keep independent transactions.

### Why calls can stall together

A separate [first](evidence/f3/amd64-application-20261226/diagnostics/application-clock.json) and [inverted](evidence/f3/amd64-application-20261226/diagnostics/application-clock-2.json) comparison of pair 32 matched the original E02 executable digest, input, module cache rules and SQLite FULL setting. Each series alternated 24 pairs of fresh processes after a calibration pair. Every one of the 100 stores reconciled. Excluding calibration gives 144 rounds and 27,648 calls per mode and build. Both arms met the original workload limits. Read the timed samples separately because extra instrumentation and changing host conditions can affect the results.

| Mode | Build | Median calls/s | Rate CV | p99 / p99.9 / max in ms | ≥100 ms | Affected rounds |
| --- | --- | ---: | ---: | ---: | ---: | ---: |
| Single | Unmodified | 667.61 | 21.70% | 6.89 / 24.66 / 113.45 | 2 | 2 |
| Single | Timed | 667.90 | 19.43% | 5.77 / 28.39 / 125.00 | 1 | 1 |
| Batch | Unmodified | 498.14 | 18.08% | 59.45 / 121.20 / 184.87 | 69 | 10 |
| Batch | Timed | 492.99 | 18.39% | 53.22 / 143.29 / 216.91 | 79 | 10 |
| Mixed | Unmodified | 3,266.93 | 21.56% | 17.27 / 51.84 / 239.20 | 14 | 2 |
| Mixed | Timed | 3,330.74 | 21.60% | 19.67 / 50.81 / 72.29 | 0 | 0 |
| Burst | Unmodified | 917.64 | 16.29% | 55.06 / 114.53 / 136.81 | 60 | 7 |
| Burst | Timed | 915.18 | 21.60% | 78.08 / 570.69 / 1,770.30 | 174 | 8 |

The temporary extension of the [same overlay](../tests/f3/notebook_phases.py) splits the callback interval at entry to and return from `e.command.Commit`, then before `e.repo.PutReceipt`. On the private SQLite 1.61.0 driver copy, record intervals of at least 100 µs in `_walCheckpoint`, `_full_fsync`, `_unixWrite` and `_unixRead`. The [Linux observer](../tests/f3/wake.py) samples independently. Across the 48 timed processes the widest clock bracket was 5,047 ns. The largest endpoint drift was 1,858 ns. No CPU quota throttles were recorded.

To check a row, use `runs` with positive `iteration`. For timed builds `timing.rows` stores every round that reached 50 ms. Add the nine durations in `phases` order to the entry time to recover the markers of each write. The next table selects writes of at least 100 ms. Count each wait, preceding COMMIT, overlapping file sync or independent wake gap covering at least half of a call. Overlaps are unions within a category. Categories can overlap one another. The last column divides total queue time by total duration of the selected writes, including all waiters.

| Mode | Slow writes | Rounds | Queue | Peer COMMIT | File sync | Wake gap | Queue share |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| Single | 1 | 1 | 0 | 0 | 1 | 0 | 0.0% |
| Batch | 79 | 10 | 71 | 15 | 4 | 48 | 82.7% |
| Burst | 174 | 8 | 171 | 107 | 103 | 0 | 92.3% |

In the inverted series at iteration 22, the worst call of burst round 2 (zero-based) took 1,770.30 ms. Queue time was 1,760.44 ms. Earlier COMMITs occupied 1,688.79 ms of the wait. The 32 sync intervals intersecting this call totaled 1,680.62 ms, including five of at least 100 ms. The longest sync took 385.40 ms. Busy device samples overlapped 271.45 ms and long wake gaps 28.91 ms. The caller’s own COMMIT took 4.12 ms. No one number measures the physical device delay. The unmodified program peaked at 136.81 ms for bursts in this comparison.

A burst can wait for several durable commits in a row. The independent observer’s wake gaps were more prominent in the slow batch writes. Retain the separate failure and receipt boundaries for custom commands. Use an explicit application batch only when the items should succeed or fail together. The measured throughput is not a latency guarantee on a busy volume.

<a id="app-storage"></a>

### WAL checkpoint experiment

The [storage probe](evidence/f3/amd64-application-20261226/diagnostics/application-storage.json) used the same 22 load with a temporary vendored copy of `modernc.org/sqlite` v1.61.0. It timed `_walCheckpoint`, `_full_fsync` and `_unixWrite` against the writer phases and kept write intervals from 100 µs. SQLite remained at FULL. Compare 256, the default 1,000 and 4,096 pages per automatic checkpoint. Only the two alternatives add `wal_autocheckpoint` to connection setup. After calibrating each build, we ran all six orders twice in reverse sequence with fresh databases. All 39 databases matched. Checkpoint and sync counts below refer to writes of at least 100 ms that spent at least half their time overlapping that operation in their own or earlier COMMIT. These intervals can nest. Scheduling is included.

| Mode | Pages | Median calls/s | Rate CV | p99 in ms | Slow writes | Checkpoint | Sync |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| Single | 256 | 658.14 | 15.66% | 4.80 | 1 | 0 | 0 |
| Single | 1,000 | 640.20 | 16.95% | 5.76 | 0 | 0 | 0 |
| Single | 4,096 | 575.15 | 17.43% | 5.87 | 0 | 0 | 0 |
| Batch | 256 | 367.07 | 16.12% | 98.48 | 69 | 17 | 15 |
| Batch | 1,000 | 401.87 | 15.12% | 57.09 | 27 | 0 | 0 |
| Batch | 4,096 | 387.89 | 12.79% | 58.28 | 22 | 0 | 0 |
| Mixed | 256 | 2,756.93 | 12.81% | 16.48 | 0 | 0 | 0 |
| Mixed | 1,000 | 2,999.78 | 22.66% | 21.14 | 0 | 0 | 0 |
| Mixed | 4,096 | 2,797.75 | 19.32% | 30.24 | 0 | 0 | 0 |
| Burst | 256 | 799.50 | 18.02% | 94.99 | 67 | 0 | 0 |
| Burst | 1,000 | 801.39 | 19.95% | 99.09 | 68 | 0 | 0 |
| Burst | 4,096 | 813.18 | 16.86% | 77.55 | 36 | 0 | 0 |

The lower threshold raised batch p99 and the count of slow batch writes. The higher one reduced burst variation but raised mixed p99 and lowered single-client throughput. At the default, 13 of 27 slow batch writes spent at least half the time in their own or earlier COMMIT. None spent half in sync or checkpoint calls. The default stays unchanged. This test cannot infer device durability or isolate an individual disk command.

<a id="app-index"></a>

### Cost of indexing the note body

Before changing the owner schema we compared three layouts using application 2 with SDK 2. [Series 1](evidence/f3/amd64-application-20261226/diagnostics/application-index.json), [2](evidence/f3/amd64-application-20261226/diagnostics/application-index-2.json), [3](evidence/f3/amd64-application-20261226/diagnostics/application-index-3.json) and [4](evidence/f3/amd64-application-20261226/diagnostics/application-index-4.json) use the original [22 load test](evidence/f3/amd64-application-20261226/diagnostics/fb0f0cd-application-repeats.json) and two temporary copies with only the changes below. Each series calibrated all three programs, ran every ordering once, then reversed the sequence. All 156 stores passed the same read-only reconciliation. Exclude the 12 calibrations. Each layout has 48 processes, 144 rounds and 27,648 calls per mode.

Body keeps `notebook_latest(item,revision DESC,body)`. Two keys appends a migration to drop and recreate that index without `body`. Primary appends just the drop and removes `INDEXED BY notebook_latest` from the lookup. All three query plans use an index. The medians below use fresh, closed databases and SQLite `dbstat`. Linux `ru_oublock` counts filesystem output in the child process including startup and shutdown. It does not measure physical device writes.

| Layout | Database bytes | Extra index pages | Overflow pages in it | Output blocks |
| --- | ---: | ---: | ---: | ---: |
| Body | 44,326,912 | 6,742 | 5,904 | 367,144 |
| Two keys | 16,871,424 | 39 | 0 | 221,184 |
| Primary | 16,711,680 | 0 | 0 | 195,808 |

Rates are medians of equal-work rounds. Within-process CV is the median of the 48 individual CVs. The three latency columns pool all measurements in each row. Slow calls took at least 100 ms.

| Mode | Layout | Calls/s | Rate CV | Within process | p99 / p99.9 / max in ms | Slow |
| --- | --- | ---: | ---: | ---: | ---: | ---: |
| Single | Body | 673.18 | 14.34% | 7.55% | 4.49 / 14.89 / 103.01 | 1 |
| Single | Two keys | 695.71 | 13.89% | 5.81% | 4.02 / 14.34 / 77.86 | 0 |
| Single | Primary | 683.01 | 16.13% | 10.41% | 4.56 / 19.42 / 95.38 | 0 |
| Batch | Body | 423.32 | 12.36% | 8.10% | 51.80 / 127.24 / 205.28 | 73 |
| Batch | Two keys | 493.40 | 11.66% | 7.78% | 40.38 / 108.22 / 163.24 | 36 |
| Batch | Primary | 517.61 | 12.60% | 6.00% | 33.17 / 110.85 / 186.20 | 44 |
| Mixed | Body | 3,050.22 | 16.03% | 9.83% | 17.18 / 34.98 / 62.79 | 0 |
| Mixed | Two keys | 3,385.95 | 19.17% | 6.72% | 15.24 / 50.77 / 122.83 | 5 |
| Mixed | Primary | 3,390.29 | 20.12% | 8.99% | 16.35 / 52.70 / 80.80 | 0 |
| Burst | Body | 892.97 | 10.61% | 5.28% | 44.91 / 68.50 / 85.78 | 0 |
| Burst | Two keys | 961.23 | 14.34% | 6.14% | 47.91 / 130.74 / 200.48 | 71 |
| Burst | Primary | 973.62 | 14.22% | 7.24% | 50.02 / 91.98 / 120.10 | 10 |

The 5,904 body copies each needed an overflow page. Removing the extra index reduced the fresh file by 62.3%. Against the body index, primary-key batches improved median rate in 44 of 48 pairs and median round p99 in 40. But the overall batch CV rose slightly. Burst p99 also rose and ten burst calls reached 100 ms. The narrower duplicate index had fewer slow batch calls, but 71 slow burst calls. Revision 3 uses the primary key. Upgrades free space for reuse. No vacuum, durability change, new driver or background task was added.

<a id="app-idle"></a>

### Default build and idle profiles

The default executable remained 8,122,633 bytes with 151 packages, byte-identical to the recorded baseline on Go 1.26.0 for Linux amd64. Its SHA-256 was `dc90f4729e632f45e421aeaa328da3bb80480eb7797e3cec66daa2456014000f`. The independent program links SQLite. It excludes the workspace example, PostgreSQL, Redis and the Wasm engine. Its headless build also excludes HTTP and the React manager. The two programs with 151 packages have different dependency graphs.

| Notebook build | Packages | Bytes | Peak RSS by process in KiB | CPU in ms |
| --- | ---: | ---: | --- | --- |
| Headless | 151 | 7,602,441 | 9,664 / 9,592 / 9,620 | 0 / 0 / 0 |
| Web compiled, disabled | 225 | 11,571,465 | 12,172 / 12,340 / 12,404 | 20 / 0 / 0 |

Each of the six fresh processes was sampled 11 times in five seconds, alternating the order between pairs. All had 9 descriptors, 4 of them associated with the database and lock. The peaks were at most 7 OS threads and 3 goroutines at readiness. At input EOF before closing each Host, only 2 goroutines remained. All samples contained zero sockets and the processes recorded no physical writes during the window. Compiling Web still added 3,969,024 bytes and the median per-process peak RSS increased by 2,720 KiB. Omit `fons_web` when it is unnecessary. Short windows cannot bound all idle costs.

The [first attempt](evidence/f3/amd64-application-20261226/diagnostics/application-first.json) at `d65f856` stopped at the cross-process equality check, after all individual budgets passed. It did not retain the six individual idle rows. In [80 fresh launches](evidence/f3/amd64-application-20261226/diagnostics/readiness.json) the same programs had identical database handle counts and either 2 or 3 goroutines at readiness. Temporary stack probes in six other processes found short-lived SQLite interrupt and SQL row cancellation workers. They had exited by EOF. The new gate retains the original limits and all raw samples, requires equal database handle counts and checks for exactly 2 persistent goroutines after the quiet period. The [decision](notes/implemented/testing/2026-12-26-external-application.md) records the limitations.

<a id="writes"></a>

## Write latency and throughput variation

Two consecutive Linux amd64 comparisons each used a new control build from `a828c09`. Set I measured `fb0f0cd`. Set II measured `386a352`. The framework, built-in examples and workload drivers did not change between the two candidates. The notebook and its tests changed. Treat these as two separate measurements. See the [earlier runs](f3-web-writes.md#web-client) for the previous design.

### Web-only SQLite

The [Web-only writer](../internal/storage/sqlite/record_writes.go) shares one FULL commit among at most six built-in replacements already waiting for the same database. There is no gathering delay or extra worker. Each member has a savepoint. Source permits, operation locks and authorization remain in effect until the physical outcome. An uncertain commit blocks the queue. Recovery checks both operations and receipts after [killing a process on each side of a shared commit](../internal/workspace/web_writer_test.go). Ordinary reads keep the original four connection slots. At most two replacement preflight reads run concurrently. The [input-only plan](../examples/headless/replacement.go) relies on a unique key or a guarded revision update. Other planners retain their dependency checks.

Each set used one calibration pair and two series with alternating build order. For set I see the [calibration](evidence/f3/amd64-application-20261226/diagnostics/fb0f0cd-web-calibration.json), [first series](evidence/f3/amd64-application-20261226/diagnostics/fb0f0cd-web-series-1.json), [second series](evidence/f3/amd64-application-20261226/diagnostics/fb0f0cd-web-series-2.json) and [summary](evidence/f3/amd64-application-20261226/diagnostics/fb0f0cd-writes.json). For set II see the [calibration](evidence/f3/amd64-application-20261226/diagnostics/web-calibration.json), [first series](evidence/f3/amd64-application-20261226/diagnostics/web-series-1.json), [second series](evidence/f3/amd64-application-20261226/diagnostics/web-series-2.json) and [summary](evidence/f3/amd64-application-20261226/diagnostics/writes.json).

Every table row below covers 24 fresh processes with 32 clients, 32 warmups and 96 measured batches of 192 writes per process. The client, Web artifacts, input sizes and budgets match. The 442,368 measured requests in each row exclude calibration and warmups. Time windows start with the first measured batch. The summaries keep residual counts and durations outside complete windows.

Latencies in this table are milliseconds. The CPU column is the median of each Host process's total user and system time. Each version matched 443,136 results with owner rows and receipts after shutdown, including warmup.

| Set | Build | Median calls/s | p50 | p95 | p99 | p99.9 | Max | ≥100 ms | Median CPU ms |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| I | `a828c09` | 1,001.58 | 28.88 | 44.61 | 68.04 | 154.67 | 320.03 | 1,702 | 33,550 |
| I | `fb0f0cd` | 1,880.90 | 15.09 | 26.00 | 37.90 | 100.92 | 312.21 | 455 | 23,180 |
| II | `a828c09` | 1,033.42 | 28.06 | 42.79 | 64.68 | 111.66 | 227.02 | 840 | 32,917 |
| II | `386a352` | 1,921.26 | 14.64 | 24.90 | 36.60 | 90.74 | 246.19 | 317 | 22,931 |

In the `fb0f0cd` comparisons process throughput improved in 24 of 24 pairs and per-process p99 fell in 24. Median process throughput rose 87.8% and pooled p99 fell 44.3%. There were 20 pairs with lower p99.9. Batches below 800 calls/s numbered 178 on the control and 7 on the candidate out of 2,304 apiece. The standard deviation of batch duration changed from 37.01 to 22.64 ms.

In the `386a352` comparisons process throughput improved in 24 of 24 pairs and per-process p99 fell in 24. Median process throughput rose 85.9% and pooled p99 fell 43.4%. There were 13 pairs with lower p99.9. Batches below 800 calls/s numbered 146 on the control and 4 on the candidate out of 2,304 apiece. The standard deviation of batch duration changed from 31.28 to 20.38 ms.

Each cell below reads baseline / candidate. The fifth percentile of calls per second describes the slow windows. Pooled CV includes variation between processes. Within-process CV measures each uninterrupted run separately and then takes the median. A faster run contributes fewer full windows.

| Set | Window | Samples | Rate p05 | Pooled CV | Median within-process CV |
| --- | --- | ---: | ---: | ---: | ---: |
| I | 192 calls | 2,304 / 2,304 | 738.85 / 1,381.89 | 14.41% / 15.66% | 12.64% / 13.46% |
| I | 100 ms | 4,470 / 2,378 | 630.00 / 1,200.00 | 19.33% / 19.24% | 18.11% / 17.19% |
| I | 500 ms | 885 / 467 | 726.00 / 1,386.00 | 13.89% / 13.44% | 10.99% / 9.74% |
| I | 1000 ms | 436 / 226 | 777.00 / 1,501.00 | 11.91% / 11.21% | 8.94% / 7.23% |
| II | 192 calls | 2,304 / 2,304 | 773.48 / 1,429.37 | 13.63% / 14.79% | 12.28% / 13.44% |
| II | 100 ms | 4,318 / 2,301 | 680.00 / 1,270.00 | 17.84% / 17.77% | 16.53% / 15.92% |
| II | 500 ms | 855 / 452 | 778.00 / 1,430.00 | 12.63% / 12.33% | 10.46% / 9.86% |
| II | 1000 ms | 421 / 218 | 801.00 / 1,556.00 | 11.05% / 10.41% | 9.19% / 7.17% |

At `fb0f0cd` the within-process CVs were smaller in 9, 12, 15, 15 of the 24 pairs for 192-call batches, 100 ms, 500 ms and 1 s windows, respectively.

At `386a352` the within-process CVs were smaller in 7, 13, 14, 16 of the 24 pairs for 192-call batches, 100 ms, 500 ms and 1 s windows, respectively.

Both sets showed faster processing and shorter p99 and p99.9, along with a lower pooled and within-process CV over one-second windows. The pooled 192-call rate CV increased in both. With a shorter batch, a pause of a given length represents a larger share of its duration. The maximum individual latency in set II went up, even though calls lasting at least 100 ms fell from 840 to 317. The measurements do not establish an upper bound.

The [earlier exploratory runs](evidence/f3/amd64-application-20261226/diagnostics/exploration.json) also compared reader capacity, group size, statement handling, checkpoint thresholds and validation. For eight read-only clients the median rate was 7,504/s on the baseline, 6,791/s with two preferred readers and 7,038/s with the retained pool and limited replacement preflight. This smaller sample suggests a read-side cost. The default CLI, arbitrary owners and multi-source workspace do not use these grouped commits.

### PostgreSQL and ordered publication

With PostgreSQL control, a [per-invocation probe](../internal/workspace/window_probe.go) reads the absence of an exact receipt and the retry window in one round trip. The result is valid only on the same transaction for the matching command. A potential replay uses the full receipt. Keep the ownership check, publication order, two publisher permits and insert-time validation. The SQLite control plus PostgreSQL business profile keeps the original owner plan and window lookup. The [exploratory builds](evidence/f3/amd64-application-20261226/diagnostics/exploration.json) showed worse variation when the same change was applied there.

Set I used the [forward](evidence/f3/amd64-application-20261226/diagnostics/fb0f0cd-http.json) and [inverted](evidence/f3/amd64-application-20261226/diagnostics/fb0f0cd-http-inverted.json) orders. Set II repeated the [forward](evidence/f3/amd64-application-20261226/diagnostics/http.json) and [inverted](evidence/f3/amd64-application-20261226/diagnostics/http-inverted.json) orders with the same [phase probes](../tests/f3/compare_workspace.py) on both builds. For each control database and build, four processes each seeded 10,000 rows and measured 3, 24 and 24 batches of 192 calls with 1, 8 and 32 clients after warmup. Each process reconciled 21,424 effects. Rates are harmonic means across equal-work batches. Tail columns report the median and maximum of per-batch p99. These diagnostic timings include instrumentation. Native gates use the original programs.

| Set | Control | Clients | Build | Calls/s | Rate p05 | Pooled CV | Within-process CV | Median / worst p99 in ms |
| --- | --- | ---: | --- | ---: | ---: | ---: | ---: | ---: |
| I | PostgreSQL | 1 | `a828c09` | 175.59 | 147.22 | 9.50% | 5.55% | 11.05 / 50.34 |
| I | PostgreSQL | 1 | `fb0f0cd` | 213.60 | 181.85 | 12.03% | 6.04% | 12.11 / 22.63 |
| I | PostgreSQL | 8 | `a828c09` | 479.64 | 408.30 | 9.07% | 8.25% | 24.43 / 134.57 |
| I | PostgreSQL | 8 | `fb0f0cd` | 516.66 | 347.90 | 15.19% | 10.85% | 23.32 / 80.40 |
| I | PostgreSQL | 32 | `a828c09` | 440.28 | 291.08 | 16.62% | 11.56% | 84.38 / 267.69 |
| I | PostgreSQL | 32 | `fb0f0cd` | 496.62 | 388.24 | 14.63% | 13.22% | 76.57 / 630.09 |
| I | SQLite | 1 | `a828c09` | 215.65 | 157.58 | 13.16% | 9.16% | 12.21 / 25.44 |
| I | SQLite | 1 | `fb0f0cd` | 232.48 | 170.30 | 15.12% | 6.73% | 9.90 / 25.08 |
| I | SQLite | 8 | `a828c09` | 566.80 | 453.76 | 11.88% | 8.91% | 22.58 / 77.38 |
| I | SQLite | 8 | `fb0f0cd` | 573.82 | 447.75 | 14.08% | 11.81% | 21.97 / 56.21 |
| I | SQLite | 32 | `a828c09` | 527.40 | 408.08 | 14.14% | 8.87% | 74.66 / 134.02 |
| I | SQLite | 32 | `fb0f0cd` | 577.01 | 445.54 | 13.65% | 10.92% | 67.05 / 212.46 |
| II | PostgreSQL | 1 | `a828c09` | 183.23 | 132.51 | 13.37% | 5.49% | 10.90 / 22.18 |
| II | PostgreSQL | 1 | `386a352` | 183.12 | 130.00 | 14.35% | 5.22% | 14.66 / 25.54 |
| II | PostgreSQL | 8 | `a828c09` | 499.62 | 365.69 | 15.50% | 10.80% | 24.93 / 127.54 |
| II | PostgreSQL | 8 | `386a352` | 487.93 | 353.84 | 15.37% | 15.04% | 24.26 / 96.71 |
| II | PostgreSQL | 32 | `a828c09` | 496.41 | 404.15 | 12.81% | 7.84% | 76.60 / 239.83 |
| II | PostgreSQL | 32 | `386a352` | 518.15 | 443.32 | 8.59% | 7.64% | 74.38 / 118.30 |
| II | SQLite | 1 | `a828c09` | 243.62 | 210.58 | 12.16% | 6.42% | 7.80 / 18.58 |
| II | SQLite | 1 | `386a352` | 221.69 | 133.11 | 19.77% | 4.72% | 8.25 / 22.56 |
| II | SQLite | 8 | `a828c09` | 578.59 | 461.54 | 13.13% | 8.45% | 20.68 / 48.83 |
| II | SQLite | 8 | `386a352` | 554.37 | 310.00 | 18.93% | 12.83% | 18.95 / 581.81 |
| II | SQLite | 32 | `a828c09` | 571.44 | 406.97 | 14.47% | 9.63% | 65.79 / 161.55 |
| II | SQLite | 32 | `386a352` | 539.51 | 372.26 | 17.75% | 9.34% | 68.58 / 146.70 |

At 32 clients both sets showed higher overall throughput and lower median batch p99 with PostgreSQL control. In set II the rate rose from 496.41 to 518.15 calls/s, rate p05 from 404.15 to 443.32 and median batch p99 fell from 76.60 to 74.38 ms. Pooled rate CV fell from 12.81% to 8.59%. The worst batch p99 fell from 239.83 to 118.30 ms. At eight clients the rate fell and the within-process CV rose. The improvements at 32 clients do not extend across all loads.

Both profiles use PostgreSQL business data. With SQLite control, set II was slower across client counts. At 32 clients, pooled rate CV rose and median batch p99 increased despite a lower worst batch p99. The PostgreSQL control probe and new owner plan are inactive here. Shared changes include eliminating a redundant input validation. Storage stalls can affect both versions. Avoid treating the difference as a pure measure of the control query.

Counts below include publisher permit waits of at least 100 ms in the eight-client and 32-client phases, including warmups. At 32 clients the next two columns count waits that overlapped long write commits or sequence updates for at least half their duration. The same request can be in both columns. A single slow transaction can delay many callers.

| Set | Control | Build | At 8 | At 32 | Commit | Sequence | Longest wait at 32 in ms |
| --- | --- | --- | ---: | ---: | ---: | ---: | ---: |
| I | PostgreSQL | `a828c09` | 6 | 756 | 39 | 23 | 251.52 |
| I | PostgreSQL | `fb0f0cd` | 0 | 245 | 89 | 118 | 616.17 |
| I | SQLite | `a828c09` | 0 | 109 | 0 | 0 | 128.11 |
| I | SQLite | `fb0f0cd` | 0 | 91 | 83 | 78 | 207.88 |
| II | PostgreSQL | `a828c09` | 4 | 295 | 51 | 28 | 216.91 |
| II | PostgreSQL | `386a352` | 0 | 74 | 5 | 5 | 179.37 |
| II | SQLite | `a828c09` | 0 | 146 | 6 | 1 | 155.76 |
| II | SQLite | `386a352` | 6 | 260 | 9 | 3 | 134.52 |

In set I, [forward run 3](evidence/f3/amd64-application-20261226/diagnostics/fb0f0cd-http.json) shows the effect on the PostgreSQL control path. In `c32-r5` the request at p99 took 630.09 ms. Of this, 613.77 ms was the wait for a publisher permit. On the monotonic clock, this wait overlapped 579.55 ms of long publisher holds, 517.49 ms of PostgreSQL write commits and 432.70 ms in sequence updates. A separate observer saw 112.56 ms of overlapping busy block-device sample windows, 81.37 ms in wake gaps and 68.87 ms in windows with CPU throttling. The request's own COMMIT took 1.14 ms.

In set II [inverted run 6](evidence/f3/amd64-application-20261226/diagnostics/http-inverted.json), SQLite control, the worst eight-client batch was `c8-r20`. The 581.81 ms request at p99 spent 575.51 ms waiting for a publisher permit. That interval overlapped 567.01 ms of publisher holds, 565.77 ms of write commits and 564.00 ms of sequence updates. Its own commit took 1.61 ms. All six waits of at least 100 ms in that phase spent at least half their time overlapping earlier commits. The longest wait overlapped 54.54 ms of busy device samples and no recorded long wake gap. This is a recurring queue risk even with only eight clients.

For each category take the union of its recorded intervals inside the wait. The [probe](../tests/f3/testdata/wake.go) retains publisher waits from 100 ms and other storage stages from 10 ms. The [observer](../tests/f3/wake.py) records wake gaps from 10 ms and whole-device samples with at least 20 cumulative ms writing or 10 cumulative ms flushing. Categories overlap and are not additive. The device samples include other work and do not show the latency of a specific SQL write. Releasing a permit before durability or weakening ordered publication would change recovery guarantees.

### How consistent were the HTTP results?

Match consecutive runs within each store and order. Each row has four such process pairs. Count the pairs in which the candidate improved the aggregate rate, median batch p99 or batch rate CV over 24 measured batches. The last three columns compare baseline / candidate and include warm-up. Each side contains 21,504 calls. Hold is the median of four process means for `publisher`. Wait divides total `publish_wait` by total `invoke`. The last count covers permit holds of at least 10 ms.

| Set | Control | Clients | Faster | Lower p99 | Lower CV | Hold ms | Wait share | Long holds |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| I | PostgreSQL | 8 | 3 | 2 | 1 | 3.969 / 3.561 | 55.64% / 62.25% | 148 / 196 |
| I | PostgreSQL | 32 | 4 | 4 | 2 | 3.958 / 3.717 | 86.28% / 88.95% | 470 / 219 |
| I | SQLite | 8 | 2 | 2 | 1 | 3.336 / 3.368 | 62.35% / 62.38% | 112 / 94 |
| I | SQLite | 32 | 4 | 4 | 0 | 3.619 / 3.214 | 87.31% / 87.27% | 263 / 107 |
| II | PostgreSQL | 8 | 2 | 2 | 1 | 3.707 / 4.044 | 55.21% / 62.59% | 241 / 326 |
| II | PostgreSQL | 32 | 1 | 3 | 2 | 3.632 / 3.585 | 86.03% / 88.92% | 203 / 176 |
| II | SQLite | 8 | 2 | 4 | 1 | 3.150 / 3.335 | 62.18% / 62.50% | 104 / 234 |
| II | SQLite | 32 | 2 | 1 | 2 | 3.212 / 3.307 | 87.27% / 87.17% | 168 / 220 |

For PostgreSQL control at 32 clients in set II, the four matched rates in calls/s were 487.28 / 486.20, 433.85 / 518.31, 527.32 / 527.05 and 554.21 / 544.58. The second pair accounts for the aggregate gain. At 32 clients the wait dominates invocation time on both control stores. The fraction can rise even as total time falls. A smaller tail in one run cannot establish a steady rate increase.

<a id="http-native"></a>

### HTTP without phase probes

The [new comparison](evidence/f3/amd64-application-20261226/diagnostics/native-http.json) reused the [F2 smoke driver](../tests/f2/smoke_test.go) and checked both [control](evidence/f3/amd64-recovery-20261226/linux/f2.json) and [candidate](evidence/f3/amd64-application-20261226/linux/f2.json) `full` executable digests, the Web release pins and the same budget. The control build at `a828c09` matches the archived `6d5ddb2` executable. The same test client used `-test.run=^TestNativeSmoke$/^postgres-web$` or `-test.run=^TestNativeSmoke$/^sqlite-web$`. Both profiles write the business data to PostgreSQL. This measures short groups separately from the longer timed tests.

Substitute A, B, C and D for 11, 12, 22 and 32 in [the E02 order](../tests/f3/repeat_notebook.py), respectively. A and B are the baseline and candidate with PostgreSQL control. C and D are the same builds with SQLite control. Calibrate once with ABCD. Each of the 24 permutations then ran in its own four processes with fresh stores. Each process seeded 10,000 records, sent oversize inputs, then ran three groups of 32 warmups and 192 measured writes at each concurrency. All 100 processes passed. In total 201,600 writes and the same number of events completed, including calibration and warmups. The table covers 165,888 measured calls.

Each row compares baseline / candidate, 72 batches each. Rates are calls/s over all batches and their fifth percentile. CV uses the population standard deviation. The next column gives the median of 24 within-process CVs. Latencies are batch p99 values in ms. Slow counts are batches with p99 ≥100 ms and, in parentheses, ≥250 ms. The last column counts how often rate rose / median p99 fell / CV fell among 24 pairs.

| Control | Clients | Rate | Rate p05 | CV | Within | Median p99 | Worst p99 | Slow batches | Pairs improved |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| PostgreSQL | 1 | 170.42 / 205.66 | 127.95 / 151.93 | 13.28% / 12.21% | 7.06% / 6.62% | 15.83 / 12.41 | 155.17 / 69.42 | 3 (0) / 0 (0) | 22 / 17 / 12 |
| PostgreSQL | 8 | 447.87 / 487.23 | 348.93 / 342.35 | 11.24% / 13.04% | 4.62% / 3.68% | 26.60 / 25.30 | 377.33 / 530.76 | 1 (1) / 1 (1) | 20 / 13 / 13 |
| PostgreSQL | 32 | 471.54 / 515.66 | 352.56 / 427.22 | 9.97% / 9.04% | 3.69% / 3.76% | 82.90 / 75.45 | 152.98 / 141.40 | 8 (0) / 3 (0) | 20 / 18 / 9 |
| SQLite | 1 | 236.86 / 228.68 | 196.93 / 193.33 | 9.92% / 10.37% | 5.15% / 6.83% | 9.45 / 11.32 | 49.28 / 62.89 | 0 (0) / 0 (0) | 11 / 9 / 10 |
| SQLite | 8 | 500.57 / 488.06 | 418.31 / 351.10 | 10.89% / 13.16% | 6.56% / 5.30% | 25.22 / 23.95 | 86.32 / 98.51 | 0 (0) / 0 (0) | 13 / 12 / 13 |
| SQLite | 32 | 518.86 / 513.54 | 434.64 / 384.07 | 10.03% / 11.77% | 3.48% / 5.12% | 73.79 / 75.10 | 128.88 / 169.18 | 5 (0) / 9 (0) | 12 / 10 / 9 |

With PostgreSQL control and 32 clients, 20 of 24 pairs improved throughput. The median paired rate change was +8.18%. The six successive groups of four, each balanced for position, had positive median changes from +1.2% to +11.7%. Batch p99 reached 100 ms in eight baseline batches and three candidate batches. Variation within a process improved in only nine pairs. Across all 100 processes, even including calibration, peak RSS stayed below 33 MiB and shutdown never exceeded 16 ms.

At eight clients with PostgreSQL control, both programs had a batch over 250 ms p99. The baseline reached 377.33 ms in permutation 3. The candidate reached 530.76 ms in permutation 9, in a batch with p50 of 15.96 ms and p95 of 48.19 ms. These observations have no probes. The cause of an individual stall cannot be inferred from the instrumented comparison.

With SQLite control, the 32-client paired rate change had a median of −0.71%. Half the pairs improved. The pooled rate CV and within-process CV both increased. The aggregate eight-client rate fell even though 13 of 24 individual pairs improved. A common transport and business store did not give the same rate trend for both control stores.

<a id="attached"></a>

### SQLite control with PostgreSQL business writes

In a separate comparison the [forward](evidence/f3/amd64-application-20261226/diagnostics/attached-forward.json) and [reverse](evidence/f3/amd64-application-20261226/diagnostics/attached-reverse.json) series used only `sqlite-web`. The client digest and the measured `386a352` program matched the uninstrumented comparison. A is this program. B uses the single-query receipt and retry window check for the attached PostgreSQL store. C uses the built-in whole-record replacement with final CAS for that store. D applies both changes. Each report records exact substitutions and digests in `edits`. The two publisher permits, event and task drain, transaction durability and F2 thresholds stayed fixed. Each order ran 100 processes, including four for calibration. All passed. The second series reversed both permutation order and process order within each permutation.

As above, each row represents 72 measured batches. The last column counts paired rate gains / lower median batch p99 / lower rate CV against A in the same permutation. Full results include the single-client rounds.

| Order | Clients | Build | Calls/s | p05 | Rate CV | Within | p99 median / worst ms | ≥100 ms | Pairs improved |
| --- | ---: | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| Forward | 8 | A | 511.18 | 349.39 | 16.79% | 6.57% | 22.58 / 234.16 | 1 | – |
| Forward | 8 | B | 514.15 | 327.11 | 16.99% | 4.81% | 21.75 / 138.78 | 1 | 16 / 15 / 13 |
| Forward | 8 | C | 508.35 | 357.71 | 19.12% | 7.70% | 22.53 / 1,306.60 | 2 | 14 / 14 / 9 |
| Forward | 8 | D | 580.61 | 431.10 | 14.41% | 5.40% | 20.69 / 60.27 | 0 | 18 / 15 / 16 |
| Forward | 32 | A | 535.54 | 386.98 | 14.00% | 4.84% | 72.70 / 167.53 | 9 | – |
| Forward | 32 | B | 483.80 | 371.91 | 19.13% | 3.77% | 74.20 / 885.47 | 9 | 10 / 13 / 13 |
| Forward | 32 | C | 548.66 | 353.72 | 15.42% | 5.19% | 69.41 / 142.60 | 11 | 13 / 13 / 10 |
| Forward | 32 | D | 594.88 | 487.55 | 12.10% | 5.36% | 65.28 / 147.99 | 4 | 18 / 15 / 12 |
| Reverse | 8 | A | 486.38 | 355.87 | 16.32% | 5.81% | 23.98 / 130.48 | 2 | – |
| Reverse | 8 | B | 516.84 | 389.27 | 12.78% | 5.02% | 23.50 / 83.76 | 0 | 14 / 15 / 14 |
| Reverse | 8 | C | 511.87 | 343.58 | 19.22% | 5.75% | 22.16 / 312.25 | 1 | 18 / 19 / 12 |
| Reverse | 8 | D | 516.61 | 333.93 | 18.02% | 4.95% | 22.08 / 157.86 | 1 | 19 / 15 / 9 |
| Reverse | 32 | A | 495.74 | 335.52 | 17.92% | 6.14% | 76.54 / 170.62 | 11 | – |
| Reverse | 32 | B | 517.31 | 377.15 | 15.01% | 4.83% | 73.62 / 432.32 | 8 | 10 / 15 / 11 |
| Reverse | 32 | C | 511.24 | 322.08 | 19.38% | 4.02% | 72.11 / 226.17 | 13 | 14 / 15 / 15 |
| Reverse | 32 | D | 525.62 | 365.01 | 18.27% | 5.73% | 70.37 / 168.87 | 13 | 18 / 19 / 12 |

At 32 clients D increased throughput in 18 of 24 pairs in each series. Pooling all 144 measured batches per build, the rate rose from 514.87 to 558.11 calls/s, p05 from 354.89 to 392.67, and median batch p99 fell from 75.68 to 66.82 ms. Pooled rate CV fell from 16.27% to 15.99%. Median within-process CV rose from 5.17% to 5.51%. The forward series had fewer slow batches but the reverse had more. In total 20 baseline batches and 17 D batches reached 100 ms p99.

At eight clients, the aggregate rose from 498.47 to 546.75 calls/s and median batch p99 fell from 23.40 to 21.61 ms. At one client the rate rose from 229.80 to 269.08 calls/s with pooled CV up from 15.53% to 16.38%. These results favor testing D on the attached store. These are temporary build comparisons. The measured `386a352` binary remains A.

### Local control client

The [F2 smoke report](evidence/f3/amd64-application-20261226/diagnostics/fb0f0cd-linux-f2.json) includes two 32-client local batches whose p99 exceeded 250 ms, one with PostgreSQL control at 269.42 ms and one with SQLite control at 256.25 ms. All five profiles passed. A [separate local comparison](evidence/f3/amd64-application-20261226/diagnostics/local-smoke.json) reused only `TestNativeSmoke/postgres-local` and `TestNativeSmoke/sqlite-local` in the [unchanged driver](../tests/f2/smoke_test.go). One client called both data builds through their local sockets. The builds matched the F2 binary digests. Each process used fresh state and 10,000 seed records. All 2,016 writes including warmups had to finish with complete delivery, one task effect, one fact and no worker errors.

After a calibration group, the four arms ran in three sets of four balanced orders. Every row compares `a828c09` / `fb0f0cd`, 12 independent processes and 36 measured batches per arm. Each batch contains 192 calls. Rates are harmonic means. The last three columns use each batch's p99 in milliseconds. Counts refer to batches. No per-call timing sample is shared with the HTTP tests.

| Control | Clients | Calls/s | Pooled CV % | Within-process CV % | Median p99 | Worst p99 | Rounds ≥100 ms |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| PostgreSQL | 1 | 190.73 / 242.93 | 15.22 / 11.41 | 8.09 / 8.33 | 13.91 / 10.06 | 79.34 / 38.40 | 0 / 0 |
| PostgreSQL | 8 | 457.65 / 507.24 | 17.33 / 15.92 | 4.91 / 9.10 | 26.90 / 24.17 | 101.56 / 79.76 | 1 / 0 |
| PostgreSQL | 32 | 463.77 / 523.98 | 11.22 / 13.30 | 5.81 / 8.06 | 85.73 / 76.67 | 135.00 / 126.54 | 7 / 4 |
| SQLite | 1 | 224.76 / 238.84 | 18.80 / 16.96 | 8.58 / 8.38 | 11.32 / 9.71 | 89.97 / 53.48 | 0 / 0 |
| SQLite | 8 | 495.93 / 522.54 | 16.41 / 16.23 | 7.91 / 7.66 | 24.86 / 21.98 | 80.06 / 111.89 | 0 / 1 |
| SQLite | 32 | 496.39 / 528.55 | 11.70 / 12.84 | 5.52 / 7.19 | 78.29 / 71.17 | 148.45 / 137.23 | 4 / 5 |

All 52 processes passed. None of the 432 measured batches reproduced p99 at or above 250 ms. Both clients and both data paths still show rate variation at 32-way concurrency. Each local comparison improved throughput and median batch p99. With PostgreSQL control the eight-client group saw lower p05 of batch rates, consistent with the direction in the first HTTP comparison. Keep the original F2 outliers.

In the [new F2 smoke test](evidence/f3/amd64-application-20261226/linux/f2.json), 32-client local p99 ranged from 64.08 to 72.17 ms with PostgreSQL control, and from 66.46 to 74.48 ms with SQLite control. The PostgreSQL control HTTP path recorded a p99 of 330.07 ms in one round. These are uninstrumented samples and cannot identify the stage responsible for an individual pause.

<a id="native"></a>

## Native load, interruption and recovery

[Linux F1](evidence/f3/amd64-application-20261226/linux/f1.json) passed 310 tests including subtests. In the [eight-client load](evidence/f3/amd64-application-20261226/linux/f1-metrics.json) 200 calls completed at 1,141.62/s with p99 of 13.62 ms and zero errors. [F2a](evidence/f3/amd64-application-20261226/linux/f2a.json) passed 447 tests. Across seven Go client runs the median throughput was 1,528.09/s and the median p99 was 9.16 ms. F2a passed three rounds for all three configurations on each OS. The Windows data location is specified [below](#systems).

For `63a764f` [two of the first seven builds](evidence/f3/amd64-application-20261226/diagnostics/linux-first-build.json) stopped before Host startup. A later build trace found a Git working directory issue with a detached worktree. The transient state during the two failures is unknown. The [partial report](evidence/f3/amd64-application-20261226/diagnostics/linux-first-f2a.json) retains the other five. A clean full clone passed the rerun. All measurements here use a clean clone of `386a352`.

[Linux F2](evidence/f3/amd64-application-20261226/linux/f2.json) and [Windows F2](evidence/f3/amd64-application-20261226/windows/f2.json) ran 183 and 148 unit cases including subtests, 28 Web writer checks each, 8 browser checks each and 4 Web SDK checks each. The [combined Linux race run](evidence/f3/amd64-application-20261226/diagnostics/linux-combined-race.json) recorded 888 passes in 25 packages, with no skipped or failed tests. The runner matched five binaries to the F2 and F3 reports. The [inventory](evidence/f3/amd64-application-20261226/notices-index.json) was reproduced from 16 Go profiles and three Web projects.

### Short profiles under contention

Each range uses three measured rounds with 32 clients. [Linux processors](evidence/f3/amd64-application-20261226/linux/processors.json) and [Windows processors](evidence/f3/amd64-application-20261226/windows/processors.json) report successful first tries per second, latency of successes and the number of explicit first-attempt denials. [Linux workspace](evidence/f3/amd64-application-20261226/linux/f3.json) and [Windows workspace](evidence/f3/amd64-application-20261226/windows/f3.json) report completed HTTP calls per second with no errors. Both workspace profiles use PostgreSQL for business data. Peak memory covers the process samples, including lifecycle observations when present. The separate queues and workloads have different limits.

| Platform | Profile | Range per second | Worst p99 in ms | Rejected once | Peak RSS in KiB |
| --- | --- | ---: | ---: | ---: | ---: |
| Linux | Built-in | 878.79 – 982.88 | 39.74 | 0 | 23,308 |
| Linux | One processor | 355.87 – 370.97 | 46.74 | 318 | 96,168 |
| Linux | Pipeline | 174.86 – 213.82 | 137.85 | 355 | 134,840 |
| Linux | SQLite control | 601.02 – 634.23 | 73.15 | — | 42,076 |
| Linux | PostgreSQL control | 441.04 – 550.11 | 85.97 | — | 33,340 |
| Windows | Built-in | 446.70 – 480.19 | 74.12 | 0 | 26,512 |
| Windows | One processor | 218.69 – 227.49 | 87.18 | 247 | 99,416 |
| Windows | Pipeline | 134.10 – 136.69 | 199.74 | 127 | 145,040 |
| Windows | SQLite control | 557.09 – 570.27 | 75.62 | — | 39,084 |
| Windows | PostgreSQL control | 493.26 – 510.27 | 86.90 | — | 33,000 |

All 673 Linux and 374 Windows denials in these measured groups succeeded on one retry with the same operation ID. The host and source saturation checks each ran three times per platform. Cancellation allowed refill and left zero queued or active requests at the end. These forced checks are separate from the throughput measurements.

### Resource release and retention

The last three rows come from the [extended processor](evidence/f3/amd64-application-20261226/linux/processors-extended.json) and [extended workspace](evidence/f3/amd64-application-20261226/linux/f3-extended.json) runs. Every active phase had an equally long idle phase. A processor cycle disables and reactivates the pipeline and runs 64 operations. A workspace cycle includes eight writes. The final column counts reconciled pipeline operations after restart or business rows retained after cleanup.

| Platform | Profile | Minutes per phase | Cycles | Final idle RSS in KiB | Peak handles | Matched operations or retained rows |
| --- | --- | ---: | ---: | ---: | ---: | ---: |
| Linux | Pipeline | 3 | 12 | 124,184 | 16 | 2,785 |
| Linux | SQLite control | 3 | 90 | 41,444 | 30 | 12,737 |
| Linux | PostgreSQL control | 3 | 90 | 29,060 | 22 | 12,737 |
| Windows | Pipeline | 3 | 12 | 49,300 | 165 | 2,785 |
| Windows | SQLite control | 3 | 90 | 19,676 | 195 | 12,737 |
| Windows | PostgreSQL control | 3 | 90 | 17,140 | 174 | 12,737 |
| Linux | Pipeline | 30 | 120 | 88,592 | 16 | 9,697 |
| Linux | SQLite control | 30 | 900 | 27,916 | 30 | 19,217 |
| Linux | PostgreSQL control | 30 | 900 | 20,480 | 22 | 19,217 |

The long pipeline saw 121 distinct generations and peaked at 135,932 KiB. Each workspace kept all business records and one event, one receipt and one task after expiry. The slowest cleanup took 16,903 ms. A workspace used at most 9 PostgreSQL connections per database in these samples. All drained in 108 ms or less with zero workers, sessions and streams remaining. These are finite observations.

### Interruption, handoff and rollback

On Linux the [HTTP interruption test](../tests/f2/http_restart_linux_test.go) kills the process during each 32-request wave with one request left incomplete. A successful header is a lower bound on what committed. The test verifies stored effects and receipts before retrying only missing operations. All earlier confirmations survived. No partial request committed. Every recovered record was at revision one. The two data profiles also checked delivery, task and Redis fact counts.

| Profile | Success header threshold | Headers received | Committed at restart | Retried | Final records |
| --- | ---: | ---: | ---: | ---: | ---: |
| postgres | 1 / 8 / 16 | 1 / 8 / 16 | 1 / 8 / 16 | 71 | 10,097 |
| sqlite | 1 / 8 / 16 | 1 / 8 / 16 | 1 / 8 / 16 | 71 | 10,097 |
| web | 1 / 8 / 16 | 1 / 13 / 16 | 1 / 13 / 17 | 65 | 10,097 |

The last Web wave illustrates a lost reply. At the threshold of 16 the client had already observed 16 successes by the time the process stopped. Restart showed 17 committed operations. Only 15 of 32 needed retry. The receipt prevented a second effect even though one successful reply was never observed.

The [offline recovery suite](f3-recovery.md) checked separate release and manifest pins, interrupted publication and migration, storage ownership, unknown outcomes and rollback. On both platforms the isolated upgrade reached revision 2. Rollback reopened revision 1. An old binary, old command or previously used copy could not take over. Linux also checked unavailable Redis facts and cache fallback. The Linux peer test interrupted each side in turn. With open requests SIGTERM stopped the Host in 10 ms. The Windows service controller stopped the LocalService process in 150 and 25 ms and released its lock and listener. Both native stop tests found one task effect.

<a id="systems"></a>

## Platform scope and repeatability

The [Linux](evidence/f3/amd64-application-20261226/linux/f3.json) and [Windows](evidence/f3/amd64-application-20261226/windows/f3.json) standard gates used the same source at [`386a352`](https://github.com/molicherry/Fons/commit/386a352fb22c9d4cf43e39b197d38a81a12b569b), Go 1.26.0, SQLite 3.54.1, PostgreSQL 17.12 and GOMAXPROCS=4. F2 used Node 24.19.0 on Linux and 24.24.0 on Windows. Linux also ran Redis 8.0.2, the six notebook builds, resource probes, load comparisons and extended lifecycles. The [cross-build check](evidence/f3/amd64-application-20261226/diagnostics/windows-cross.json) complements the native runs.

Windows Server 2022 [processor run 51977874073](https://github.com/molicherry/Fons/actions/runs/51977874073) and [workspace run 51977874084](https://github.com/molicherry/Fons/actions/runs/51977874084) succeeded. The [run record](evidence/f3/amd64-application-20261226/diagnostics/windows-runs.json) retains all three GitHub artifact digests. [Windows F1](evidence/f3/amd64-application-20261226/windows/f1.json) passed 293 tests including subtests. [Windows F2a](evidence/f3/amd64-application-20261226/windows/f2a.json) passed 434. The F3 service and foreground cases cover shutdown and offline recovery. Windows ran four assembly smoke checks and the four embedded notebook checks. Its storage budget applies to a separate fixed NTFS volume.

For [Linux](evidence/f3/amd64-application-20261226/linux/f2a.json) and [Windows](evidence/f3/amd64-application-20261226/windows/f2a.json) each F2a budget used eight clients and three fresh sets per profile. Each set had 10 warmups and 200 measured writes. Rates below are medians of the three sets. Tail values and peak RSS take the maximum. Each set matched 210 rows and receipts without errors.

| OS | Profile | Calls/s | p95 in ms | p99 in ms | Peak RSS in KiB |
| --- | --- | ---: | ---: | ---: | ---: |
| Linux | Default | 894.38 | 12.42 | 13.54 | 18,172 |
| Linux | One processor | 475.13 | 25.02 | 29.92 | 100,324 |
| Linux | Pipeline | 263.00 | 52.39 | 75.89 | 130,068 |
| Windows | Default | 628.85 | 16.44 | 20.17 | 20,528 |
| Windows | One processor | 307.49 | 31.14 | 32.98 | 102,560 |
| Windows | Pipeline | 171.94 | 77.67 | 101.30 | 140,948 |

The [prior Windows pair](evidence/f3/amd64-application-20261226/diagnostics/fb0f0cd-windows-runs.json) and [prior Linux application](evidence/f3/amd64-application-20261226/diagnostics/fb0f0cd-application.json) refer to `fb0f0cd`. Older attempts and storage experiments remain in [diagnostics](evidence/f3/amd64-application-20261226/diagnostics). They have separate inputs. ARM64, physical power failures and a general device latency bound remain outside these results.

### Windows storage and reproducibility

At `6d00409` [both first attempts](evidence/f3/amd64-application-20261226/diagnostics/windows-original-attempt-1.json) ended before any steps. The [workspace rerun](evidence/f3/amd64-application-20261226/diagnostics/windows-workspace-6d00409.json) passed. Processor [attempt 2](evidence/f3/amd64-application-20261226/diagnostics/windows-processor-attempt-2.json) and [attempt 3](evidence/f3/amd64-application-20261226/diagnostics/windows-processor-attempt-3.json) using the original temporary directory each exceeded 250 ms p95 on the third 8-client warmup of the default Host, at 420.26 and 294.98 ms. All 32 commands in each group succeeded. The [`587cc96` run](evidence/f3/amd64-application-20261226/diagnostics/windows-587cc96.json) exceeded the same p95 budget during pipeline cycle 6 at 266.82 ms. These runs remain failed. The default and processor executables match [`1478e69`](evidence/f3/amd64-stability-20261225/diagnostics/native-1478e69/windows/f2a.json).

[`63a764f`](evidence/f3/amd64-application-20261226/diagnostics/windows-runs-63a764f.json) passed both native jobs. Its A12 processor fixture used a separate data volume and its F2a eight-client budgets still used the ordinary temporary directory. [`451b109`](evidence/f3/amd64-application-20261226/diagnostics/windows-451b109.json) failed the first F2a set, before A12. Single-provider p95 was 321.08 ms with 200 successful measured calls, 210 rows and 210 receipts including warmups. Pipe connect, write and response p95 were 0.162, 0.017 and 320.23 ms respectively. The [workspace job](evidence/f3/amd64-application-20261226/diagnostics/windows-workspace-451b109.json) passed. The failed job did not measure the underlying volume and cannot establish a particular cause.

In the [first](evidence/f3/amd64-application-20261226/diagnostics/windows-587cc96-volumes.json), [second](evidence/f3/amd64-application-20261226/diagnostics/windows-63a764f-volumes.json), [third](evidence/f3/amd64-application-20261226/diagnostics/fb0f0cd-windows-volumes.json) and [current](evidence/f3/amd64-application-20261226/windows/volumes.json) comparisons the same default executable and A12 client alternated in ABBA and BAAB order between two fixed NTFS volumes on one runner per job. Each volume used four fresh stores and 1,024 separate 4 KiB write and sync samples. The final two columns show **median accepted calls/s, population CV and worst group p99 in ms**. Rates use 12 measured groups of 192 writes. The worst p99 also includes 12 warmups. Each store preserved 10,000 seeds and matched 2,017 operations and receipts before and after reopening.

| Commit | Volume | Sync p50 / p99 in ms | 8 clients | 32 clients |
| --- | --- | ---: | ---: | ---: |
| `587cc96` | System | 2.074 / 26.694 | 226.96 / 12.51% / 242.84 | 191.48 / 14.96% / 371.42 |
| `587cc96` | Runner | 0.100 / 0.184 | 837.75 / 3.06% / 12.07 | 869.24 / 2.15% / 40.95 |
| `63a764f` | System | 2.494 / 6.175 | 202.46 / 3.48% / 85.91 | 195.14 / 8.97% / 429.60 |
| `63a764f` | Runner | 0.180 / 0.308 | 597.50 / 1.42% / 17.96 | 536.56 / 1.69% / 65.36 |
| `fb0f0cd` | System | 2.137 / 6.066 | 231.53 / 3.32% / 83.72 | 221.90 / 4.04% / 193.90 |
| `fb0f0cd` | Runner | 0.208 / 0.458 | 667.55 / 2.74% / 15.32 | 606.71 / 1.92% / 59.86 |
| `386a352` | System | 3.093 / 15.483 | 174.24 / 3.33% / 104.47 | 162.92 / 2.97% / 273.18 |
| `386a352` | Runner | 0.233 / 0.465 | 539.92 / 2.11% / 20.11 | 480.44 / 2.02% / 76.93 |

All 144 A12 groups in each comparison passed, including the system volume. The two most recent comparisons also ran the [same F2a budget function](../tests/f2a/volumes.py) using identical Host and processor pins on each volume. Each profile used eight clients, 10 warmups and 200 measured calls. On `386a352` the four sets per volume were diagnostics. The third row of each profile gives the three [native sets](evidence/f3/amd64-application-20261226/windows/f2a.json) on the separate data volume before the comparison. All 24 F2a diagnostic rows met the limits.

| F2a profile | Volume or run | Sets | Median/s | Rate CV | Worst p95 / p99 in ms | Worst response p95 in ms |
| --- | --- | ---: | ---: | ---: | ---: | ---: |
| Default | System | 4 | 172.19 | 2.46% | 70.69 / 94.71 | 70.40 |
| Default | Runner | 4 | 622.65 | 2.33% | 18.17 / 20.86 | 17.70 |
| Default | Native gate | 3 | 628.85 | 0.59% | 16.44 / 20.17 | 15.79 |
| Single | System | 4 | 159.05 | 1.64% | 63.78 / 105.24 | 63.49 |
| Single | Runner | 4 | 310.85 | 0.43% | 28.87 / 31.18 | 28.54 |
| Single | Native gate | 3 | 307.49 | 0.41% | 31.14 / 32.98 | 30.44 |
| Pipeline | System | 4 | 137.10 | 0.74% | 79.95 / 121.03 | 78.54 |
| Pipeline | Runner | 4 | 169.28 | 1.28% | 86.74 / 124.79 | 50.67 |
| Pipeline | Native gate | 3 | 171.94 | 1.04% | 77.67 / 101.30 | 49.15 |

Single-provider worst p99 fell from 105.24 to 31.18 ms on the runner volume. Pipeline worst p99 rose from 121.03 to 124.79 ms, and rate CV rose from 0.74% to 1.28%. The [previous run](evidence/f3/amd64-application-20261226/diagnostics/fb0f0cd-windows-volumes.json) had a lower rate CV on the runner volume in all three F2a profiles. The volume choice matters, with no uniform bound on tail latency. The Windows workflow preselects `--runner-data` for both phases. It keeps the same limits, pacing, retries, FULL durability, ACL and cross-volume checks. `RUNNER_TEMP` is disposable. Measure the actual persistent volume before setting a deployment target.

<a id="verify-app"></a>

## Recheck this evidence

Use full Git history and check out [`fc03401`](https://github.com/molicherry/Fons/commit/fc034011e0accc5c8257a88ec9813507acc3e22a) for the code and documentation containing this [index](evidence/f3/amd64-application-20261226/index.json). The code and scripts must match the recorded source hashes. The independent check below reads the existing archive and writes a comparison file outside the checkout. It does not launch any services. Python needs the same schema validator as F2.

The index covers 108 files. The reviewer rejected 50 altered application and comparison reports, 62 altered platform reports and a mismatched scope. It checks the extra timing series by digest. The independent calculations below use their detailed rows.

```bash
set -euo pipefail
archive=docs/evidence/f3/amd64-application-20261226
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

To check the 1,770.30 ms observation independently, reconstruct the largest timed burst call in the second clock series. Each retained row contains the entry time followed by nine durations. Intersect the file sync intervals with the call and take their union. The probe includes driver and scheduling time. The result should show 32 syncs, five with at least 100 ms of overlap.

```bash
python3 -B - docs/evidence/f3/amd64-application-20261226/diagnostics/application-clock-2.json <<'PY'
from pathlib import Path
import json, sys

report = json.loads(Path(sys.argv[1]).read_bytes())
worst = report["summary"]["burst"]["ge100ms"]["longest"][0]
run, = (r for r in report["runs"] if r["pair"] == "timed" and r["iteration"] == worst["process"])
idx, = (i for i, s in enumerate(run["samples"]) if s["mode"] == "burst" and s["round"] == worst["round"])
writes = dict(run["timing"]["rows"])[idx]
row = max(writes, key=lambda w: sum(w[1:]))
start, end = row[0], sum(row)
assert end - start == max(run["samples"][idx]["latencies_ns"]) == worst["latency_ns"]
phases = dict(zip(report["phases"], row[1:], strict=True))
sync = report["kinds"].index("sync")
hits = sorted((max(start, a), min(end, b)) for k, a, b in run["timing"]["spans"]
              if k == sync and a < end and start < b)
cursor, covered = start, 0
for a, b in hits:
    covered += max(0, b - max(a, cursor))
    cursor = max(cursor, b)
assert covered == worst["phases"]["sync"] and phases["queue"] == worst["phases"]["queue"]
print("syncs", len(hits), "at least 100 ms", sum(b - a >= 100_000_000 for a, b in hits))
print("elapsed, queue, sync overlap, own commit (ms)")
print(*(round(t / 1e6, 2) for t in (end - start, phases["queue"], covered, phases["commit"])))
PY
```

The platform check covers the file inventory. Recheck [the uninstrumented series](#http-native) and both [attached-store comparisons](#attached) by applying the existing F2 assertions to each process and comparing the parent pins and orders.

```bash
python3 -B - docs/evidence/f3/amd64-application-20261226 <<'PY'
from pathlib import Path
import hashlib, json, runpy, sys

archive = Path(sys.argv[1])
study = json.loads((archive / "diagnostics/native-http.json").read_bytes())
smoke = runpy.run_path("scripts/review-f3.py")["smoke"]
sys.path.insert(0, "tests/f3")
from repeat_notebook import PAIRS, PLAN

names = dict(zip(PAIRS, "ABCD", strict=True))
order = ["".join(names[k] for k in group) for group in PLAN]
a = Path("docs/evidence/f3/amd64-recovery-20261226/linux/f2.json")
b = archive / "linux/f2.json"
for key, path in (("previous", a), ("candidate", b)):
    parent = json.loads(path.read_bytes())
    if key == "candidate":
        assert study["candidate"] == parent["commit"]
    assert study["binaries"][key] == parent["binaries"]["full"]["sha256"]
    assert study["artifacts"] == parent["artifacts"]
    assert study["budget_sha256"] == parent["budget_sha256"]
assert study["earlier_reference_sha256"] == hashlib.sha256(a.read_bytes()).hexdigest()
assert study["native_sha256"] == hashlib.sha256(b.read_bytes()).hexdigest()
assert study["order"] == order and study["verdict"] == "passed"
expected = [(n, k) for n, group in enumerate(order) for k in group]
for (n, k), row in zip(expected, study["runs"], strict=True):
    profile = "postgres-web" if k in "AB" else "sqlite-web"
    build = "previous" if k in "AC" else "candidate"
    assert study["labels"][k] == [build, profile]
    assert (row["iteration"], row["label"], row["exit"]) == (n, k, 0)
    smoke({profile: row["result"]}, study["budget_sha256"], {profile})
print("verified", len(expected), "full-build processes")

for direction in ("forward", "reverse"):
    f = archive / ("diagnostics/attached-" + direction + ".json")
    r = json.loads(f.read_bytes())
    assert r["candidate"] == study["candidate"] and r["verdict"] == "passed"
    assert r["binaries"]["A"] == study["binaries"]["candidate"]
    assert r["client_sha256"] == study["client_sha256"]
    assert r["budget_sha256"] == study["budget_sha256"]
    plan = order if direction == "forward" else ["DCBA", *[g[::-1] for g in order[:0:-1]]]
    assert r["order"] == plan
    for (n, k), row in zip([(n, k) for n, g in enumerate(plan) for k in g], r["runs"], strict=True):
        assert (row["iteration"], row["label"], row["exit"]) == (n, k, 0)
        smoke({"sqlite-web": row["result"]}, r["budget_sha256"], {"sqlite-web"})
    print("verified", len(r["runs"]), direction, "processes")
PY
```

For live runs use the [native prerequisites and commands](f3-acceptance.md#application-run) on a clean checkout of the exact measured revision. The notebook needs a private working area and locally cached Go dependencies. Follow the [offline recovery guide](f3-recovery.md) for an actual workspace. Reports contain timings, public pins, test names and selected counters. They exclude the application databases, service access details and raw race logs. The index checks integrity against local Git history. It provides no signature or physical power-loss test.
