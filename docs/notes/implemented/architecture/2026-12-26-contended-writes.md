# Agent Note: Shorter waits for contended workspace writes

Status: implemented

English | [简体中文](2026-12-26-contended-writes.zh-CN.md)

## Problem

On Linux, [Web commands](../../../f3-web-writes.md#web-client) still wait through earlier commits. The [PostgreSQL repeats](../../../f3-latency.md#permit-overlap) also show contention in ordinary publisher turns and during slow commits. The previous Web improvement increased variation in batch rates. No single cause accounts for every long interval.

## Decision

For ordered PostgreSQL replacements, [F4.3](2026-12-31-ordered-storage.md) now includes ownership in the initial missing-receipt query and permits a bounded shared transaction under pressure. The Web-only SQLite rules here still apply.

In the Web-only SQLite workspace, let up to six already waiting built-in record replacements on the same owner share a FULL commit. Stop at the end of the current queue with no timer or worker. Keep all four read loans available and allow two simultaneous preflight reads from these commands. Give each member an independent callback scope and savepoint, hold operation locks, admission and source permits through commit and acknowledge a change only after confirmation. A lost transaction aborts the group. An unknown outcome stops subsequent record writes and requires reopening to resolve the original operation IDs. Generic owners, application Hosts and data-enabled workspaces retain their separate transactions.

The Web-only path and active PostgreSQL record stores use the unique key and conditional revision update for input-only replacements. On PostgreSQL, check the initial receipt absence and the retry window in one statement per transaction. Only the next matching window lookup can use that result. Preserve the two publisher permits, stream order, snapshot, queue budgets, WAL, ownership fence and the insert-side receipt check. With data support and SQLite control, keep the original plan for local records. [The attached-source comparison](../../../f3-application.md#attached) led to extending both PostgreSQL changes to attached records. There is no persisted contract or default build change.

## Alternatives considered

Earlier [admission and parallelism changes](../../../f3-web-writes.md#web-runtime) did not improve both workloads. Moving acknowledgments ahead of durability would invalidate recovery. A simpler option is to reduce redundant read and validation work while retaining a physical commit for every command.

## Verification

Four Linux amd64 race runs passed for the [pool](../../../../internal/storage/sqlite/prepared_writer_test.go), [shared commit](../../../../internal/storage/sqlite/record_writes_test.go), [process crash](../../../../internal/workspace/web_writer_test.go) and [publication and replay](../../../../internal/workspace/operation_replay_test.go) checks. They include cancelled preflights with idle readers, borrowed read capacity, statement and callback lifetimes, conflicts, rollback, uncertain commits and kills on both sides of commit. Keep the original A limits. Retain failed runs and compare both orders, p99, p99.9, per-process throughput, lower batch rates, rate variation and offline row and receipt joins. Keep ARM64 deferred.

## Consequences

A shared rollback can affect a peer. A stale authorization result or an escaped callback can violate AR03–AR06 and AR11. A throughput increase can hide worse bursts. Reject any candidate that trades safety or unbounded resource growth for latency. Instrumented or virtualized runs cannot guarantee production disk timing.

## Input-only replacement

The built-in workspace normalizer depends only on validated input. Compare an owner plan which leaves absence to the primary key and revision to the conditional update, in both cases requiring exactly one affected row. Keep the initial and in-transaction receipt and window checks, the authorizations, scoped owner writer, result, operation guard and event publication. This trial concerns the workspace replacement alone. The F1 example, processor snapshots and commands with read dependencies must keep their read evidence. Under A03-02 and A03-05 exercise concurrent inserts, updates, stale requests, replay and rollback on both engines. Compare this alone and with grouped SQLite writes.

## Fewer trips during publication

The first diagnostic shows that the owner change alone leaves long publisher waits on the PostgreSQL data source. Try one bounded read of the current window and absence of the exact receipt under the original transaction snapshot. Reuse it only inside the immediately following lookup in that same transaction. When a receipt may exist, resolve the original full receipt. Retain the insert-side receipt check, the window check in the write transaction, and the ordered stream increment and fanout in separate statements. Count the combined receipt probe in the existing temporary instrumentation. Compare with the same 24 batches at both 8 and 32 clients in both control configurations and do not increase the two permits.

Also compare Web-only SQLite WAL checkpoint thresholds and validation costs in private builds. Keep FULL, public strict decoding, existing prepared statement caps and all receipt checks. Discard alternatives without repeatable value.

## Rate windows and reader contention

The first 8 interleaved Web pairs improved median process throughput, the slower 5th percentile of batch rates, p99, p99.9 and the spread in batch durations. Population CV across rates increased from 13.74% to 14.81%. Check if reducing contention among the three readers or changing the group cap can reduce spread without sacrificing the slower batches. Use temporary builds only until verified. Do not insert sleeps, delay admission for a fuller group or reduce durability.

The faster program completes a 192-request batch in less time. In the existing A12 series retain all per-batch timings and also count validated completions on a common monotonic clock in 100 ms buckets. Compare full 100 ms, 500 ms and 1 s windows. Keep and reconcile each final partial bucket, excluding incomplete windows only from fixed-duration statistics. Check both pooled and within-process variation. Calibrate first. Each run must still pass the same A checks and the offline receipt join.

## Interrupted groups

Extend the existing A03 Web writer crash fixture. Keep both single-call cuts. At both cuts add a second operation for a different row in the same physical transaction, using an internal queue-depth observation to place the cut after the first savepoint. Kill the child at its existing pre-commit or post-commit checkpoint. With a fresh Host epoch, require both records and both receipts to agree before and after recovery and retry each original ID. Never expose the diagnostic to clients.

## Read balance

Two preferred readers and the existing writer improved the Web write tail in exploratory comparisons. Before reducing pool capacity, reuse the [mixed client](../../../evidence/f3/amd64-recovery-20261226/diagnostics/web-mixed.json) unchanged. Compare the original Host, a three-reader grouped build, the two-reader variant and a version limiting only record preflight reads. Each handles the standard write groups and the original read and mixed workload at 1, 8 and 32 clients. Verify all 3,312 records and receipts in each post-shutdown join. Keep general read capacity if a smaller pool consistently hurts reads. Retain all exploratory runs and separate calibration or competing work from the final comparison.

## Selection

In the last exploratory comparison, all eight pairs improved Web-only median process throughput and pooled p99. The medians were 1,200 and 2,257 writes/s. Pooled p99 fell from 49.15 to 27.66 ms. Pooled 100 ms rate CV fell from 14.61% to 12.77%, while median within-process 100 ms CV rose from 10.98% to 12.16%. At eight read clients, the earlier comparison measured 7,504/s for the control, 6,791/s with two preferred readers and 7,038/s with the retained strategy. Pool size alone cannot account for all of that difference. Retain general read capacity and check variation in the full comparison.

In the PostgreSQL trials the combined receipt and window probe improved mean rate and spread with PostgreSQL control at high concurrency. With SQLite control, the relative spread rose at both 8 and 32 clients. One earlier control run failed in its first eight-client batch. Preserve it separately and retest both configurations. Longer publication waits can still coincide with storage stalls.

## Recheck both data profiles through the local client

During `fb0f0cd` Linux F2 smoke, 32-client p99 reached 269.42 ms in one PostgreSQL control round and 256.25 ms in one SQLite control round with local transport. All rounds passed. Keep those measurements and compare just the two local subtests of [the existing smoke driver](../../../../tests/f2/smoke_test.go). Use a single client binary and the pinned data executables from `a828c09` and `fb0f0cd`. Start with one calibration then three balanced sets of four orders across the two builds and two configurations. Keep each run's 1, 8 and 32 client groups, event drain, independent Redis instances, tasks, original budget and fresh storage. Compare rates across processes and within each one, batch p99, slow rounds and failures separately. Do not combine these IPC measurements with the instrumented HTTP profiles.

## Paired Linux results at `fb0f0cd`

All 24 Web pairs improved both per-process rate and p99. Across 442,368 measured calls per build, median rate rose from 1,001.58 to 1,880.90/s. Pooled p99 fell from 68.04 to 37.90 ms. Calls taking at least 100 ms fell from 1,702 to 455. Throughput CV over one-second windows fell from 11.91% to 11.21%. For 192-call batches it rose from 14.41% to 15.66%, while duration deviation fell from 37.01 to 22.64 ms. The [full results](../../../f3-application.md#writes) keep both views and the earlier read tradeoff.

In the two HTTP orders with PostgreSQL control, 32-client throughput rose from 440.28 to 496.62/s, median batch p99 fell from 84.38 to 76.57 ms and publisher waits of 100 ms or more fell from 756 to 245. The worst p99 rose from 267.69 to 630.09 ms during concurrent storage stalls. The 52 local checks passed, with higher throughput but worse 32-client rate CV on both data profiles. Neither transport showed a consistent gain in the slower batch rates with eight clients. Keep bounded permits and recovery semantics. No platform-wide latency guarantee follows from these runs.

## Repeat at `386a352`

The notebook and its tests changed between the two candidates. The built-in command, SDK and performance drivers stayed the same. The [second set](../../../f3-application.md#writes) repeated both orders on fresh data. Another 24 Web pairs improved in both rate and p99. Measured median rate rose from 1,033.42 to 1,921.26/s. Pooled p99 fell from 64.68 to 36.60 ms and p99.9 from 111.66 to 90.74 ms. Over one-second windows the median within-process CV fell from 9.19% to 7.17%. Pooled 192-call rate CV still rose from 13.63% to 14.79%. The maximum request time increased from 227.02 to 246.19 ms. Keep the fixed-work and fixed-time observations together.

With 32 HTTP clients and PostgreSQL control, throughput rose from 496.41 to 518.15/s and publisher waits of at least 100 ms fell from 295 to 74. SQLite control went from 571.44 to 539.51/s and 146 to 260 such waits. In a separate eight-client SQLite control batch the p99 request spent 575.51 of 581.81 ms waiting for a publisher permit. The wait overlapped 565.77 ms of write commits. Acknowledging before durable commit or releasing the sequence lock early would invalidate replay and recovery. Keep ordered publication. No uniform improvement across database configurations is demonstrated.

## Check the shipped HTTP programs

In the second timed HTTP comparison, the PostgreSQL control build reached 518.15 calls/s overall at 32 clients. Only one of four adjacent process pairs had a higher measured rate. The slower baseline in that pair can affect the aggregate. SQLite control changed direction between series. Compare the two Web and data profiles of [TestNativeSmoke](../../../../tests/f2/smoke_test.go) on Linux amd64 without phase probes. Match the exact `full` binaries at `a828c09` and `386a352`, a common client, unchanged F2 limits, 10,000 initial records, independent service state and the original event and task drain. Run separately from the extended tests.

Use the [existing balanced order](../../../../tests/f3/repeat_notebook.py) for four combinations of build and control store. Calibrate once per combination and then run all 24 permutations. Compare the harmonic mean rate, population CV of 72 measured batches per load, median within-process CV and batch p99 distribution. In each permutation compare the three-batch aggregate rates and median batch p99 for the same control store. Count slow batches and report any failures separately. These observations do not replace the original F2 and A12 gates.

## Uninstrumented HTTP results

[All 100 processes](../../../f3-application.md#http-native) passed. At 32 clients, PostgreSQL control gained throughput in 20 of 24 pairs and reduced median batch p99 in 18. Throughput increased from 471.54 to 515.66 calls/s. The pooled CV fell from 9.97% to 9.04% and median within-process CV rose from 3.69% to 3.76%. One eight-client round still had a p99 of 530.76 ms. With SQLite control, 12 of 24 pairs ran faster at 32 clients. Overall rate fell from 518.86 to 513.54 calls/s and CV rose from 10.03% to 11.77%. The latter uses the original plan and receipt checks.

## Isolate the two choices for an attached PostgreSQL store

Use the same `sqlite-web` subtest, client and balanced order once more. Keep the SQLite control store, PostgreSQL business store, Redis, event publication, recovery and every admission limit unchanged. In disposable builds only, compare A (shipped `386a352`), B (combine the receipt absence check with the retry bounds), C (replace the whole record using only the final CAS) and D (both). Limit the two changes to PostgreSQL business writes. Pin each executable and modified input. No probes, extra connections or weaker commits. Earlier timed studies evaluated the plan and the combination, without a separate uninstrumented run of B.

Use the same three batches at each concurrency and keep every result. Review each variant against A over the same 24 orders. Give priority at 32 clients to faster paired rates, lower median batch p99, higher fifth-percentile rates and reduced rate variation within and across processes. Check whether eight-client throughput or slow batches deteriorate. Repeat a promising result in the reverse order before choosing a production change. These comparisons cannot replace native acceptance of a changed program.

## Results on the attached store

All 200 [test processes](../../../f3-application.md#attached) across the two orders completed. At 32 clients D improved throughput in 36 of 48 pairs and reduced median batch p99 in 34. Across 144 batches per program throughput rose from 514.87 to 558.11 calls/s. The fifth percentile rose from 354.89 to 392.67. Median batch p99 fell from 75.68 to 66.82 ms. Pooled rate CV fell from 16.27% to 15.99%. Median within-process CV rose from 5.17% to 5.51%. At eight clients throughput rose from 498.47 to 546.75 calls/s, with median batch p99 down from 23.40 to 21.61 ms. Single changes did not sustain the same benefit across the two orders. A later release can apply both changes together to the PostgreSQL source and retain the existing SQLite behavior. `386a352` remains the control for that comparison.

## Choose the actual records database

A request can use SQLite for control and PostgreSQL for records. The caller can also rebind the records source. Use the database identity of the active records domain at admission. Apply the [two optimizations together](../../../f3-application.md#attached) for a PostgreSQL primary or an attached PostgreSQL database. Reuse the condition that controls the two ordered publisher permits. Attachments are always PostgreSQL in this workspace. A SQLite primary used for business writes in a data build keeps its existing owner plan. The Web-only build retains the bounded SQLite queue. No additional connection, goroutine, published capability or default import is needed.

Reusing only the receipt check or only the replacement plan had a worse slow tail or rate in the controlled series. Increasing the publisher limit would allow more writers to contend for the same sequence. Keep commit and recovery semantics unchanged. Extend the same concurrent replay, CAS and window tests to the attached domain. Require the original native, race and independent application checks on the integrated commit. Compare it both with the recovery baseline and with the matched `386a352` program using the unchanged F2 client. Keep the prior results separate.

## Reproduce the full HTTP comparison

Keep the F2 subtests as the only workload and their platform review function as the only budget check. Put the balanced launch order and report comparison in the repository. Share the pinned pair builder with the Web-only comparison. The integrated version runs twice, against `a828c09` and `386a352`. Each comparison uses the same client and its own 24 permutations and calibration. The unchanged PostgreSQL primary is also measured to expose variation unrelated to the attached-store change. Require identical candidate and client digests, ordered process records, no skipped samples and independently recomputed summaries.

## Attached-store preflight

The added `TestConcurrentRecordReplay/sqlite-attached` subcase initially failed after verifying the single row, receipt, event and delivery. It found the old query selection. With selection based on the active binding, four race-detector runs passed on all three paths. Another three rounds of seven workspace tests under the Web and data tags passed 54 tests including subtests. They cover cancellation, blocked publication, receipt replay and source management. Web and data builds passed vet individually and together. Both native platforms now require the added subcase.

Replaying the archived 100-process uninstrumented comparison through the new summary code reproduced all 12 earlier rate and batch p99 summaries. Six altered inputs, ordering records, drain results, batch counts or summaries were rejected. These preflight checks do not qualify the new program.

## Keep the platform verifier callable

In `6a9c11b` the Windows notebook observation called `smoke` shadowed the existing F2 validator of the same name in the outer review. The two isolated validations worked, but the combined review would read the local variable before its assignment. Rename only the local observation. The function now resolves the global F2 checker. The same 100 existing results and 12 summaries matched again, and all six altered comparisons were rejected. Keep the earlier run as preflight. Source inventories include the review program, so use a clean revision with this correction for both native platforms.

## Track the shared verifier in Windows CI

The full HTTP comparison loads the existing platform checker from `scripts/review-f3.py`. Treat changes to this input like changes to the client under `tests/f3`. Include its path in the workspace push filter. The processor workflow already covers `scripts/**`. Keep both push triggers on `feat/f2a-acceptance` and preserve manual dispatch, read-only permissions and job steps. Documentation alone outside the existing contracts path does not require a new native run.

## Check the short HTTP stalls with an independent observer

On `68dabfc` the new records plan improved the 32-client rate in all 24 paired comparisons with `386a352` on the attached store. At eight clients, iteration 21 had an isolated 809.63 ms batch p99. The next batches had p99 values of 55.88 and 22.67 ms. The PostgreSQL test log shows a 7 ms immediate checkpoint at process teardown. The original client kept batch summaries only. Neither the log nor timing probes from another program can attribute that delay.

Keep the original runs and budgets. Use the pinned F2 client and the same full candidate binary again without changing their code. Reuse `TestNativeSmoke`, both profiles and the existing balanced launch order. Compare the same workloads with and without external observation in two orders. For each order run one calibration group and the 24 permutations. Use the opposite order within each group and reverse the measured groups for the second series. Keep all errors, attempts, shutdown results and event counts. No new test scenario or feature enters the product.

Bound each measured batch by arrival of the preceding warmup and the measured result on the client's verbose output. Retain the difference from reported duration. Flag timing discrepancies above 5 ms and keep those batches in performance summaries. Sample the existing Linux wake, CPU quota and disk counters. A separate read-only PostgreSQL connection to the disposable test cluster may count active sessions and wait categories every 10 ms for the one fixture. Export no SQL text from the server, identifiers, access details or raw process output. Count observations within a batch, including slow batches with p99 of at least 100 ms. Publish observer overhead separately. A symptom measured later cannot identify the cause of the original outlier. Keep the two publication permits, FULL sync and the existing recovery guarantees.

## Correct the PostgreSQL 17 observation categories

The first two orders passed all F2 checks, but their IO subcategories were incorrect. In the fixture's `pg_catalog.pg_wait_events`, IO events are `WalSync` and `WalWrite`. The initial exact matches used `WALSync` and `WALWrite`. The latter is an LWLock name. Those IO waits are included in the initial residual IO bucket. Keep all 204 initial processes, reports and original observer inputs. Use them for outcome and rate checks only. The original 809.63 ms result and the release tests did not use this observer.

Repeat the setup and both launch orders on the same binaries. Check the event names in the catalog and verify fsync, synchronous commits and fdatasync before each observed process. Correct the IO categories and count the transaction ID and WAL writer subsets of existing lock categories. Preserve 10 ms sampling, client log boundaries, thresholds and all other checks. Separate passes in the evidence and keep the observer outside the release.

## Combined verification on `68dabfc`

The [Web-only SQLite comparison](../../../f3-attached.md#web-sqlite) against `a828c09` improved both throughput and p99 in 24 of 24 pairs. At 32 clients the median rate rose from 1,057.81 to 2,014.26 calls/s and pooled p99 fell from 56.38 to 31.23 ms. The CV of one-second rates fell from 8.99% to 7.86%. The CV of the 192-call batch rates rose from 11.87% to 12.42%. Keep both views. The Linux restart check reconciled 10,097 rows in each HTTP profile after three interrupted waves.

In the [full HTTP comparison](../../../f3-attached.md#http-native) against `386a352`, the attached PostgreSQL rate at 32 clients rose from 534.33 to 594.62 calls/s. Median batch p99 fell from 71.10 to 64.34 ms and rate CV fell from 8.57% to 7.00%. Median within-process CV rose from 3.33% to 4.08%. At eight clients the worst batch p99 was 809.63 ms. The [teardown checkpoint](../../../f3-attached.md#external-clock) started at least 1,756.10 ms after that batch. Its duration cannot explain the spike.

The [two external studies](../../../f3-attached.md#external-clock) each passed 204 F2 client processes. Keep the first set of IO categories out of the wait analysis. In the corrected run, 863 of 864 observed batches met the clock check. At 32 clients, the fraction of samples with at least one session in WalSync rose from 41.52% to 51.94% between ordinary and slow batches with SQLite control. It rose from 41.52% to 49.82% with PostgreSQL control. WAL writer locks were also more frequent. The worst p99 across the 288 attached batches at eight clients in this run was 82.92 ms. No measurement shows which session delayed the earlier unobserved request.

Keep the existing durability, admission bounds and both publication permits. The [native checks](../../../f3-attached.md#native) passed on Linux amd64 and Windows Server 2022 amd64. The extended Linux processor load completed 120 cycles and each workspace completed 900. Every extended phase ran for 30 minutes followed by 30 minutes idle. All workspace stops left zero workers, sessions and streams. The default binaries and package lists match the earlier baseline on each platform.
