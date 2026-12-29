# Agent Note: Separate request stalls from processor and commit costs

Status: implemented

English | [简体中文](2026-12-24-tail-attribution.zh-CN.md)

## Problem

The [amd64 results](../../../f3-acceptance.md#results) retain misses on a single client, after reactivation and in eight-way HTTP writes. Process counters and whole-device totals do not show which part of each request stalled.

## Decision

Keep the A12 budgets, release pins, deadlines and durability settings. Profile disposable Linux processes separately from acceptance. Measure execution, queueing and durable commits at their actual boundaries. Use independent workload comparisons in both orders and verify the committed effects. Keep tracing out of the default executable. Compare fresh amd64 builds to the archived default hashes and keep failed runs.

## Alternatives considered

An overall mean can hide individual stalled waves. Tracing every production request would add cost to all deployments. Reusing running Wasm guests could carry mutable state across commands.

## Verification

On Linux amd64, 768 three-stage commands spent 10.942 s inside the engine. The 2,304 guest starts took 7.482 s, and storage commits totaled 0.638 s. At eight clients, 2,048 commands accumulated 47.836 s, including 19.563 s in 6,144 guest starts and 17.526 s waiting for execution. These totals include simultaneous operations. Twelve reactivations per build isolated compilation cost. The HTTP probes matched every request rank to its own command. One previous 167.74 ms request spent 79.70 ms on an unrelated operation guard. Another run showed 38.70 ms of admission wait in a 107.37 ms request after a first attempt at throttling. See the [methods](../../../f3-stability.md) for the paired comparisons and separate native checks. The base Linux executable and all 151 package names matched the archived default.

## Consequences

Sampling changes timing. A controlled difference can identify avoidable work without explaining a past hardware stall. Client latency still includes RPC and scheduler delays.

## A12

The first integrated probe found an outlier at one client. A phase-wide commit maximum and a client maximum need not belong to the same command. In test overlays only, correlate each synthetic client interval with the corresponding invocation, operation guard, publisher permit, PostgreSQL begins, sequence, receipts and commits. Use the operation digest only as a temporary in-process lookup key. Discard it when the client returns. Export numeric stage totals for the same samples selected by the existing percentile ranks. Include warm-ups separately and test rejection of missing and mismatched measurements.

Keep the full second processor comparison and first integrated HTTP comparison. Verify both with the same effect, resource and sample checks, selecting the original binary hashes or interim commit where appropriate. For the extended 32-client trial verify its distinct sample count and 14,032 effects. For the worker trial verify both variants contain identical workloads with 12,016 effects each. Keep trial data separate from the native pass verdict. Alter each type of diagnostic in memory and require rejection.

## Default SQLite writer

In the unchanged default Go client’s seven F2a samples one batch had p95 of 10.90 ms and p99 of 117.42 ms. Prepare an independent, temporary Go overlay to distinguish waiting for the sole SQLite writer, borrowing the connection, running the fenced write and waiting for `COMMIT`. For the same client’s ranked requests match the writer interval against earlier transactions in that process. Compare 32 fresh runs per binary in alternating order at the existing 8 clients with 10 warm-up and 200 measured writes. Keep synchronous FULL and all validation, check 210 results and receipts each time. Retain summaries without operation identifiers. The production build must still match its pin. Diagnostic overhead can move results. Measurements cannot assign a cause to a different run.

Three of the first 32 release runs exceeded 50 ms at p99. No instrumented run in that series did. Repeat the same sequence 3 more times per group without changing either program. Retain both series. In the overlap analysis of each instrumented command, sum only the portion of other writers' times inside this wait. In particular distinguish their connection acquisition, statement work and commit reply. Compare the overall distribution using all 128 batches per build. Keep each client’s existing limits and the separate formal run unchanged.

In 128 runs per variant, 5 p99 values in each group reached 50 ms. Of the 25,600 measured instrumented requests, 37 took at least 50 ms. In none did the combined duration of its own commit and its overlap with other commits account for half its latency. At p99, 164.07 ms included 159.71 ms waiting for a writer. A different 170.07 ms sample had 164.66 ms outside the engine. The cgroup reported no CPU throttling across either set. A separate diagnostic will retain the same 128 fresh runs per variant and measure the client’s dial, frame send, frame receive and decode. Calibrate each process against Linux `CLOCK_MONOTONIC`. An external process waits on its own test child in 2 ms intervals and records wake-up gaps over 10 ms. Compare intersections against the selected request interval and report alignment uncertainty. A late wake-up can indicate contention outside the application. It cannot identify a hardware cause or establish that every process was suspended.

## Longer concurrent samples

The first final HTTP comparison had a higher minimum mixed rate at 32 clients but also a higher coefficient of variation across 6 batches. Run a separate sensitivity check on the same two revisions. Extend only the 8- and 32-client groups from 3 to 24 repetitions. Keep the same ordering, warm-up, deadlines, rejections, probes and durability. Every process must drain and validate 21,424 effects. Retain each measured rate and percentile. Compare the minimum, lower decile, median, population coefficient of variation and slowest p99 over 48 measured batches per build and profile. Rates within a process can be correlated. An outlier above the median can increase variability without lowering the floor. Do not use this check to replace the standard run.

## SQLite timing results

Across the 128 earlier release batches, median and worst p99 were 8.734 and 125.460 ms. The matching measurements in the temporary build were 9.243 and 170.075 ms. The separate observer ran 128 batches per build with a maximum combined clock bracket of 340 ns. Worst p99 was 40.790 ms on the unchanged binary and 37.457 ms on the observed Host. The client waited 40.631 and 37.251 ms to read replies. The latter request included 35.182 ms waiting for the SQLite writer. Neither ranked request overlapped a late wake-up recorded by the parent. The earlier large spikes did not recur in this test. The probe is not a production remedy or an explanation of the original event. Retain FULL synchronization and the pinned executable.

## Longer comparison at `1573e9a`

The first series compared `3c13bcc` with `1573e9a`. Each of 8 processes verified all 21,424 effects. Each row summarizes 48 measured batches per revision. The lower decile is the fifth ordered rate.

| SQL | Clients | Minimum/s | p10/s | Median/s | Rate CV % | Worst p99 ms |
| --- | --- | --- | --- | --- | --- | --- |
| PG | 8 | 280.05 → 204.27 | 302.79 → 348.95 | 399.20 → 459.09 | 13.59 → 15.34 | 95.62 → 362.00 |
| PG | 32 | 285.05 → 338.91 | 316.98 → 389.82 | 374.51 → 500.61 | 11.99 → 11.91 | 275.37 → 147.78 |
| SQLite + PG | 8 | 248.71 → 391.09 | 355.97 → 447.79 | 426.20 → 532.62 | 14.06 → 10.68 | 102.19 → 85.33 |
| SQLite + PG | 32 | 391.76 → 380.36 | 417.92 → 402.20 | 471.13 → 499.81 | 8.37 → 11.39 | 228.56 → 137.52 |

In the third process, eight-client round 3 reached 362.002 ms at p99. The same command spent 200.378 ms in the cache path and 18.039 ms waiting for a publisher. The slowest command in the same batch spent 153.061 ms on cache and 144.979 ms on the permit. The cache interval includes client work, possible SQL reload, scheduling and Redis. It cannot identify which process stalled. The minimum and lower decile at 32 clients with SQLite control also fell despite the better median. Keep these trials visible when assessing the next change.

## Additional evidence checks

Recompute the two standard comparisons and the longer samples, including the intermediate `1573e9a` runs. Check the 24 repetitions, percentile sample, measured rates, activation of the publishing limit, cache reload counts and the four Go inputs in the [cache experiment](../architecture/2026-12-24-projection-refresh.md). The Redis pause control has its own verdict for the expected pre-change failures. Require the corresponding Linux tests and reject edited copies in memory. Keep the native and diagnostic scopes separate.

## Display trial and independent timing

The eighth process in the display trial stopped on `c32-r19` at p95 1,186.530 ms. Preserve its failed report and log, bind the retry to it by digest, and verify the original p95 limit as well as p99 and errors. Rerun only that process from its unchanged input tree. Rates from completed runs alone do not describe all attempts.

For a separate comparison of the first revision optimization, align a Linux observer with the Go process using two bracketed monotonic timestamps. Retain long permit holds and SQL, Redis and other stage intervals. Use a 10 ms floor except for aggregate invocation and queue waits, where the floor is 100 ms. A separate process observes scheduling gaps at a requested 2 ms interval and samples CPU throttling counters at 20 ms or longer. Keep only the workload window, event durations and stage names. Check the clocks, counts and maxima. Record overlaps as observations. A shared machine and a sleeping observer cannot prove the cause of a stall.

## Interrupted comparisons

If a Go workload exits unsuccessfully, preserve its exit code, completed runs and available measurements at the requested output path before disposing of the overlay. Use a separate interrupted schema, omit environment variables, input data and caller identities, and return a failure status. During a clock comparison an over-budget batch with zero request errors can also retain its in-process stage observations. Reject interrupted data as a successful comparison. Test this path using the saved display violation and a controlled exit.

## Recorded stage timings

All 8 first-revision trials and 8 [publication-order runs](../architecture/2026-12-24-late-publication.md) passed the workload checks. Each process checked 21,424 committed effects. In the latter comparison the earlier sequence increment always preceded receipt insertion. After the change all increments followed insertion in their own original transaction. Compare mean durations using the same counts and the [complete intervals](../../../f3-stability.md). At 32 clients the mean until commit start fell by about half in both profiles. The mean until commit reply also fell. In the second process a 156.799 ms hold overlapped long sequence and commit statements and elevated block-device times. A distinct 133.56 ms hold overlapped a late observer wake. Across the publication trials, 4 of 6 holds of at least 100 ms overlapped a late wake and the other 2 overlapped elevated block-device times. No CPU throttle interval appeared inside the measured windows.

In a separate control, an exit with status 1 retained the 7 completed runs, the failed batch and the exit code. Review refused the interrupted result and a second write could not replace it. The stored display trial also binds its unchanged retry to the failed observation.

## Independent workspace executables

The short native Linux runs increased median write rates for all 5 F2 profiles, but the maximum 8-client PostgreSQL local p99 rose from 124.38 to 141.52 ms. Repeat the [fixed load](../../../../tests/f2/smoke_test.go) without overlays. Use the binaries measured on `b9aefc4` and `210a388`, compare their hashes to the native records and verify the same Go test files, Web pins and budget. Use one current test driver. Run previous, candidate, candidate, previous, then reverse which revision starts. Use fresh fixtures for all 40 profile runs and retain any failure. Check accepted writes, event and task effects, refusal probes, shutdown and all original thresholds. Compare the variation of measured rates across 12 batches per revision and profile at each concurrency, separately from medians and worst percentiles.

All 40 runs completed, with 80,640 checked writes. At 8 clients the PostgreSQL local median rate rose from 377.32 to 516.91/s, its rate coefficient of variation fell from 12.73% to 7.74%, and the worst batch p99 fell from 84.27 to 66.92 ms. The earlier 141.52 ms sample did not recur. Both PostgreSQL profiles improved their median rates and variance at 32 clients. With SQLite control and PostgreSQL data, local and Web medians and minimum rates increased but relative variation at 32 clients also increased. The Web-only median rate at 32 clients fell from 926.80 to 908.49/s. Offline review rejected changes to a binary pin, run order, throughput, event count or remaining workers. Keep the comparison separate from native certification.

## F2 / 2026-12-25

On `7bfc51f` the native F2 results at 8 clients include p99 values of 192.54 ms in the PostgreSQL local profile and 120.18 ms in Web alone. Retain the new and historical results. Repeat the two profiles in isolation in 3 groups of 8 alternating runs as above, with a fresh process per profile and the same pinned executables. A temporary Go overlay records only client intervals around each request and its transport call, including request and reply handling. Compare the actual ranked samples with `CLOCK_MONOTONIC`, independent process wake-ups, cgroup CPU throttles and aggregate block device times using the [existing observer](../../../../tests/f3/wake.py). Validate the phase lengths, sample ranks and effects against each original report. This comparison cannot attribute individual writes to a specific program. Keep the original timing gates. Separately repeat the SQLite default observation unchanged after one of the 7 Go batches on this build reached 126.03 ms p99.

The 24 independent client runs on `b9aefc4` and `7bfc51f` verified 96,768 writes. Across the 36 measured 8-client batches per build, the local PostgreSQL rate CV fell from 22.86% to 10.00%. A previous batch reached 2,813.81 ms p99, the new peak was 72.08 ms. Web alone reached 68.52 ms on 8 clients and 164.79 ms on 32. Between the 2 builds, 51 batches across all levels had a p99 of at least 100 ms. In every case at least 99.5% of the request was inside the transport call including server work. Neither late wake-ups nor busy device intervals individually accounted for half of any of these. The cause of the earlier peaks remains open.

Use the [probe comparison](../architecture/2026-12-24-ownership-probe.md) and [Web-only experiment](../architecture/2026-12-24-publisher-admission.md) as separate trials. The earlier application binaries must continue to match the actual intermediate commit that ran them. Bind the new ownership statement to the new candidate, retain the source hashes and verify the bounds of the client and server timing intervals. Recheck the earlier and later HTTP controls against their own commits. Validate negative controls and never execute a command or overlay from an evidence file.

Rechecking the intermediate and experimental reports rejected all 19 individual alterations across 7 files, including a fabricated timing overlap, missing queries and changed observation code. In the [default client](../../../f3-stability.md) repeat, 128 batches with the release Host had median p99 of 8.900 ms and maximum of 35.467 ms. The same 128 batches with the observed Host reached 8.797 and 56.791 ms. In the latter slow sample 35.973 ms went to the writer queue, 0.149 ms to its own commit. No large spike recurred on the release binary.

## F2 client order / 2026-12-25

At 8 clients the first PostgreSQL local batch had the highest p99 of its group on `210a388`, `7bfc51f` and `86c8014`, reaching 141.52, 192.54 and 255.29 ms. The last 2 batches on `86c8014` measured 21.31 and 40.88 ms. The concurrent client comparison did not reproduce these peaks consistently. Check all 5 real F2 profiles again with the original test command and no overlay. Use the exact executables on `b9aefc4`, `7bfc51f` and `86c8014`. The last 2 have identical Web-only binaries. Run each of the 6 possible orders twice with fresh fixtures. Keep the 3 repetitions per concurrency in their original positions. Compare p99 by batch position, minimum and median throughput, relative variation and the highest p99. Do not pool ranks across builds. Check the data, effects, budgets and shutdown under the same constraints.

## F2 preparation sequence / 2026-12-25

In the first 6 alternating runs per build the `86c8014` PostgreSQL local first batch with 8 clients peaked at 27.54 ms. The highest of the first 6 corresponding Web batches was 75.45 ms. Native reports also include compilation, unit tests under the race detector and Chromium before the workload. Repeat the full F2 suite on this candidate, interleaved with separate runs of only its unmodified load command. Check the same executable, Web, budget and workload hashes. Repeat both orders twice. Keep the results of all 8 processes separately from native acceptance and the three-build sample. This tests the preparation sequence as a whole.

An external reader samples cgroup major faults, CPU throttling, disk counters and its own wake-up gaps during the load command. Bound each measured batch with timestamps from the preceding warm-up and the result in the Go test log. Keep the actual client elapsed time and the difference between the two durations. Discard any causal interpretation for a batch with imprecise clocks. A counter change can belong to another task or to a different request in the group. Treat overlapping activity as context. Retain the same gate, fresh fixtures and still-unknown delays.

## Three-build results

The [three-build comparison](../../../f3-latency.md#three) confirmed 362,880 writes in 180 profile runs. We checked original logs and profile files and rejected 12 altered reports. At 32 clients all 4 data profiles had higher median rates, lower rate variation and lower worst batch p99 on `86c8014` than `b9aefc4`. Out of 144 batches per build, p99 reached 100 ms in 144, 11 and 10 batches on `b9aefc4`, `7bfc51f` and `86c8014`. The last 2 Web-only programs have identical bytes, yet 32-client throughput medians were 907.29 and 972.56/s. System variation matters.

At 8 clients on PostgreSQL local writes the candidate's first batch peaked at 92.16 ms and the following positions at 53.66 and 41.73 ms. All 36 p99 values were below 100 ms. With PostgreSQL Web, the second batch in process 30 reached 204.41 ms, between 34.56 and 21.28 ms. No CPU throttling occurred in the three-build series. These uninstrumented processes cannot identify the cause of the delays.

## Preparation results

The [controller](../../../f3-latency.md#preparation) initially stopped before the first workload because an import hid the time module. After correcting the test controller we checked 80,640 writes, 360 batch intervals and the original counter samples. All 11 altered summaries were rejected. PostgreSQL local first-batch p99 with 8 clients peaked at 22.55 ms in 4 full runs and 34.29 ms in 4 load-only runs. The earlier 255.29 ms value was not reproduced. All 10 rate CVs at 8 and 32 clients were higher under the full sequence. Across those concurrency levels 8 of 10 batches at p99 of at least 100 ms included an observer gap of 20 ms or more. Only 6 of the remaining 230 batches included such a gap. Sampled counters showed neither CPU throttling nor major faults in these 240 windows. Gaps include time to read the counters. This does not identify a root cause for the sporadic delays.

## A12 / 8 clients

The [longer HTTP comparison](../../../f3-latency.md#series) found lower median p99 and higher lower-decile rates at 8 clients in both profiles, but throughput CV rose from 8.06% to 9.05% on PostgreSQL and from 6.52% to 9.67% on SQLite control. The worst 8-client p99 samples spent 54.05 and 73.18 ms waiting for publication. An independent reader can show delays in the environment but cannot show whether Go paused inside the process.

Use separate diagnostic processes on `86c8014` with the original extended HTTP client, 21,424 effects, fixed Web pins and strict shutdown. Add phase-boundary Go memory counters only through a temporary overlay. Check stop-the-world times, allocations and CPU and heap profiles for both control stores. Include the client and background workers. Test a smaller change only if the profile shows repeated work on the critical path. Keep the 2 publication slots, current ownership checks, single-command receipts, synchronous commits and default Host unchanged. Do not use profiled timings for native certification.

## A12 / allocation profile

Both [Go processes](../../../f3-latency.md#alloc) completed the 21,424 writes. During 8-client load the longest total pause in one collection was 3.25 ms with PostgreSQL and 1.25 ms with SQLite control. Neither explains a 50 ms delay alone. Concurrent GC, contention and scheduling remain possible. The first summary reader expected every CPU sample to have a stack. We reconciled the raw samples and report the unassigned time separately. The profile includes the driver, probes and workers.

The optional PostgreSQL binder accounts for 6.38% and 5.51% of sampled allocation bytes. It splits the entire statement to inspect the first word, then grows a builder in stages. Compare first-word iteration and a builder capacity estimate in a private copy. Check SQL output and errors against the original for closed, read-only and writable transactions, Unicode spaces, quoted markers and malformed statements. Preserve the dialect, prepared statements and all gates. Keep JSON validation, the default Host and public code unchanged during the trial.

Use the same counters without CPU profiling in both arms. Alternate the two executables in opposite orders for each control store. Compare 48 batches per arm per store at 8 and 32 clients. Seek smaller 8-client p99 tails and rate variation in both stores without a clear loss at 32. Allocation savings alone do not establish a response time improvement.

## A12 / concurrent lifecycle writes

In the [extended SQLite control run](../../../f3-stability.md#cycles), all 8 requests that exceeded 100 ms occurred in cycle 757. Even the first response took 196.674 ms. Previous and following maxima were 17.012 and 15.520 ms. Raw per-cycle ranks alone cannot separate command work from time spent outside the handler or time when multiple processes made no progress.

In a separate diagnostic, repeat the 30-minute active phase in both modes. Use the existing 2-second cadence and fresh sessions. Observe HTTP and command intervals through a private Go overlay, and record process CPU, context switches, major faults and total GC pause changes around each group. Compare with the wake intervals of an independent observer using the Linux monotonic clock. Record the clock alignment error. A delay in the observer may overlap a slow operation and does not establish the cause.

Use the normal seed, load, workers, task, retention, Redis and final backup checks. This diagnostic skips the idle observation that follows cleanup. Validate every recorded group against the original client and retain the new observations separately from native results. Instrumentation can perturb these low-rate samples. Make no changes to the runtime or its budgets.

## SQL trial results

All 800,080 SQL and error comparisons agreed. The [trial](../../../f3-latency.md#alloc) verified 171,392 writes across 8 processes. Allocation fell by 3.31% to 3.45% across 8 and 32 clients, but throughput variation increased in all 4 comparisons. With SQLite control and 32 clients the minimum rate fell from 576.01 to 443.16 per second and the peak p99 rose from 87.18 to 154.47 ms. Leave the existing implementation intact. Checking the phase counters, profile accounting, HTTP samples and transaction effects across the 2 profiles and 8 trial processes rejected 16 altered inputs.

## Within and between processes

The [three-build comparison](../../../f3-latency.md#three) combines 3 measured batches from each of 12 processes per build. To tell changes within runs from shifts across runs, decompose the population variance of throughput into mean within-run variance and variance of the run means. Preserve the original rates, all outliers, and the 12 consecutive triplets of builds. Compare the previous and current builds within each triplet at 8 and 32 clients. This is a descriptive check using the same observations. It adds no pass criterion.

## Matched throughput results

At 32 clients the 4 data profiles had lower within-process and between-process variation. In all 48 comparisons of `86c8014` to `b9aefc4`, the mean throughput rose and the highest batch p99 fell. At 8 clients all 48 means rose and 44 peaks fell. Within-process variability increased on SQLite Web and PostgreSQL Web. The [decomposition](../../../f3-latency.md#variance) retains every run and treats the pure Web profile separately. Process comparisons on a shared host cannot isolate the effect of a single edit.

## Locating the slow cycle inside PostgreSQL

In the SQLite control database run the earlier cycle 757 did not repeat. Seven of eight writes in cycle 85 took at least 100 ms. One COMMIT path took 375.878 ms and another writer took 375.863 ms to obtain a sequence result. Neither timing identifies what the server was waiting for. Earlier aggregate samples of WAL waits also cannot identify these requests.

Repeat this 30-minute active phase against a separate private PostgreSQL 17.12 cluster with WAL I/O timing. Keep fsync, full page writes and synchronous commits on. In a temporary overlay identify the driver connection and monotonic intervals for sequence and commit. Signal group boundaries to a separate, read-only process. During each burst sample active backends, wait events and blockers of sequence updates. Retain only anonymous connection numbers, query classes and timing. Match a sample only if its entire time bracket, expanded for clock error, fits inside the same connection's corresponding call. Keep all ranks. Do not infer the duration of a wait between samples.

Observation can affect timing and missed snapshots are possible. A separate run can demonstrate a mechanism in that run. It cannot assign an earlier outlier to a specific device or server operation. Keep this outside the Host, native verdict and deployed database configuration.

## Recorded bursts on both control stores

The [two probes](../../../f3-latency.md#overlap) each measured 7,200 requests. SQLite + PG reached p99 of 32.796 ms and a maximum of 526.137 ms. PG reached 39.979 and 509.190 ms. On each profile all 7 writes above 100 ms belonged to a single burst with long commits. Each burst also had comparable sequence delays on other writers. Neither overlapped a long observer gap or CPU throttling. The native peak was smaller on both profiles. All 40 modified inputs were rejected during review of controller, service and timing data. Preserve the raw outliers and avoid treating a good p99 as an upper bound.

## Saving a rejected burst

The first observer run stopped at cycle 80 after 8 successful responses. Their p50 was 755.176 ms and p95 and p99 were 1,430.270 ms, above the 1,000 ms p95 budget. The test's fatal exit skipped the end notification. The observer then exited with status 2 before saving any server snapshots. Preserve the failed report and all 640 timings. Do not infer the cause from the teardown checkpoint.

Defer the end notification and save the clocks even on a failed rank check. Persist server observations before propagating failure. Verify the capture path with a deliberately failing test-only control after the second burst. Remeasure with the same workload, service settings and thresholds. Treat a truncated profile only as a failed diagnostic.

## Timing durable WAL writes

The observer control reached a WAL sync during commit. A write and a separate flush can have different costs on different filesystems. Use the ongoing `fdatasync` observation as the first reference, then run `open_datasync` twice and `fdatasync` again. Each attempt uses a fresh private PostgreSQL instance on the same filesystem, the same instrumented binaries and SQLite control store, and a 30 minute active phase. Keep the first interrupted observation separately. Preserve a failed attempt at its actual length, including its last burst, without changing the gate.

Compare the raw p99, p99.9, worst request, groups reaching 100 ms, and the 8 and 32 client rates and dispersion. Link slow requests to matching waits under the existing clock rule. For synchronous writes, include WAL write time in the comparison since it can incorporate the flush. No change to fsync, synchronous commit, page images, the Host or the deployment. Repeated results on one machine cannot justify a portable database default.

## Linked PostgreSQL and command observations

A [complete diagnostic rerun](../../../f3-latency.md#wal) on `86c8014` matched 426 observations to 360 distinct pairs of committing and waiting requests. In burst 123 the same pair spanned WAL segment initialization writes and syncs. The slowest request of the run took 100.584 ms in burst 40 and spent 79.100 ms waiting for admission to publication. That burst also overlapped delayed observer wakes. Preserve all 9,736 snapshots. The checks rejected 32 changed settings and timings. The original failed burst 80 still has no matching snapshots.

## Checking WAL segment boundaries

The first two full runs above both sampled `WalInitWrite` and `WalInitSync` during burst 123. The affected commits took 65.115 and 97.343 ms. That is a repeatable location in the workload. It cannot explain the 406.134 ms commit waiting for `WalWrite` in burst 405 of the second run. Check whether writing zeros when creating a PostgreSQL WAL segment adds to the first delay. The second sync trial and final reference are still running as this follow-up is planned.

Use 4 new, isolated PostgreSQL 17.12 clusters on the same Linux overlay filesystem. Set `wal_init_zero` to on, off, off and on, in that order. Use `fdatasync`, 16 MiB segments, recycling, fsync, full page writes, synchronous commit and the unchanged instrumented client on `86c8014`. Give each run the original 30 minutes of active work. Add the same two read-only samples to all 4 runs, at the start and end of each burst. Retain relative WAL insert positions, the number of future segments visible to the observer, timings and all bursts reaching 50 ms or crossing a segment boundary. Use the same clock uncertainty and failure rules. Keep partial runs separate.

Compare all crossings, distinguish those with no visible segment ahead of the current one, and retain any interval skipped between bursts. Include matched initialization waits, p99 and maximum HTTP latency, groups at or above 100 ms, 8 and 32 client throughput and variability. There may be other activity between samples. Filesystem behavior, provisioning, space exhaustion and storage failover require independent validation. This changes only disposable clusters. Never apply an observed timing difference to a deployment automatically.

## Results with synchronous WAL writes

All 4 runs finished the active phase. The [28,800 writes](../../../f3-latency.md#sync) include 6 requests at or above 100 ms on `fdatasync` and 75 on `open_datasync`. B1 burst 405 connected a 406.134 ms commit to a 406.814 ms sequence call in 203 matching samples. B2 burst 128 included a 431.177 ms commit. The lower CV on the 3 initial batches in each B run accompanied worse upper-tail latency. Keep the deployment unchanged. Verification rejected 37 altered reports.

## WAL segment and ordinary sync results

All 4 isolated trials completed 900 bursts of 8 writes. The [segment measurements](../../../f3-latency.md#segments) captured 20 changes within bursts and 1 between bursts. With zero filling enabled, first segment initialization was visible on 2 commits of 87.919 and 62.492 ms. Of 109 HTTP writes that took at least 100 ms, only 1 occurred in a burst that crossed a segment boundary. The other delays included ordinary WAL waits. In 22 of the 23 slow bursts the observer linked a sequence waiter to a blocking commit waiting on WAL.

Turning off `wal_init_zero` reduced the rate CV of both 32-client samples. It also left 65 of 14,400 HTTP writes at or above 100 ms, compared with 44 of 14,400 at the default. Keep the server defaults. A missing regular-expression import initially stopped the offline collector. After adding the import, it rebuilt the report from unchanged raw observations and rejected 51 modified versions. The driver clock and native budgets were unchanged.

## Separate the Web-only SQLite writer, checkpoint and sync waits

The integrated `ea8577e` Web-only executable matches `86c8014` byte for byte. Its three 32-client batches saw p99 of 46.91, 229.83 and 49.45 ms. The middle batch had much lower throughput, despite a similar median latency. Repeat the original smoke load with fresh stores, retaining all batches. Interleave the measured executable with a private timing build of the same Web-only code. Use the existing client clock and timestamp writer admission, transaction work, commit, SQLite file synchronization and automatic WAL checkpoints. Compare the p99 request to other writes using the same serialized writer. Avoid summing overlapping intervals.

Time a private copy of the pinned SQLite driver. Leave the module cache, tracked dependencies, writer limit, FULL synchronization and checkpoint policy untouched. The timing build uses only generated test records, reports no operation keys and writes timing observations outside the database after measurement. Start with a calibration pair. A repeat can show whether delays coincide with checkpoint work. It cannot attribute the original unobserved pause or predict physical storage behavior.

## Test the cost of repeated SQL inside a Web-only write

In the timed arm 128 of 20,736 measured requests took at least 100 ms. Other calls shared much of their wall time. In the 32-client case 118 such requests clustered in three batches. File synchronization overlapped at least half the time for 84 of these, and the transaction callback after ownership verification did so for 32. No automatic checkpoint covered half a slow request. A file wait does not measure the device alone. The timed build also had more slow calls than the unmodified one.

Compare four private builds on fresh copies of the same Web workload. Start with the original binary. Reserve one of the existing four connections for writes, then test preparation of a bounded set of fixed writer statements on that connection. Separately, with the original pool, test inserting the receipt under its existing unique key and reading it on conflict. The application already reads that key during planning and again in the write transaction. Keep both checks. Do not skip the live ownership, plan, authorization, precondition or receipt checks. Do not change the transaction, durability, replay contract or budgets.

Calibrate first. Rotate execution order with every build appearing in each position and following every other build. Report throughput, dispersion, tail latency, Host CPU time and peak memory. Compare adjacent runs before considering a change. Any deployed optimization must preserve failure and close paths, cover SQLite and PostgreSQL where shared and keep the default build small. These experimental builds do not count toward acceptance.

## Isolate sustained Web-only writes

In the short 32-client rounds, one SQLite stall can delay most of a 192-request group. The mixed-load comparison covers cold starts and changing concurrency. Test sustained performance separately. Use the original Web-only programs, fixed 1 KiB payload, two real plugins, 10,000 records and 32 clients. After one 32-request warm-up, run 96 consecutive groups of 192 new records in the same Host. Keep the same authorization and application checks, 5 s request deadline, and F2 latency, memory, shutdown and growth limits. Require the exact stored record and receipt counts, match every new row to a successful receipt, and retain all request durations. Calibrate on separate directories. Interleave 12 pairs on fresh stores using a balanced order. Retain all failed runs, do not change the native load budgets, and check the report against the two actual F2 executables and client source. Compare median throughput, variation within and across processes, per-group and pooled percentiles, and counts above 100 ms.

## Track pauses over consecutive SQLite writes

In a standalone trial the new client matched 18,464 writes to 18,464 receipts. The 96 timed groups showed several pauses about two seconds apart. Check more consecutive groups with the two unmodified binaries. Separately instrument SQLite file synchronization and slow file I/O, automatic checkpoint activity and the writer stages on the same monotonic clock. Check the length and frequency of slow intervals with and without a caller inside a checkpoint. Compare these to guest block-device counters and CPU throttling where available. Retain only numeric timing evidence from synthetic traffic. Treat the resulting clusters as correlations unless an isolated change reproduces or eliminates them.

## Check contention in the sustained series

In four 32-client instrumented runs, the writer sometimes paused without a comparably long device flush. The longest individual requests could also be delayed before entering the writer queue. Sample Linux guest CPU accounting, including steal time, in addition to the existing disk and cgroup counters. Correlate each group with writer admission, file operations and longer sample intervals. The machine-wide counters cannot identify a single process as the cause of a pause.

Before choosing any new limit, test private builds that let two, four or eight record commands at a time proceed through planning and commit in the Web-only Host. Leave HTTP admission, authorization, the caller deadline, read-only requests, SQL checks and durability intact. Use the same request driver. Compare the split-pool build in a balanced order on equal inputs. Inspect all loads and reject a limit that exchanges a write wait for a queue elsewhere without improving the client observations.

## Preserve a failed sustained group

The sixth process in the first eight-run CPU sample stopped in the previous timed program. Group 15 took 1.732370086 s, with p95 of 1,538.177 ms and p99 of 1,539.391 ms. The p95 limit is 1,000 ms. It failed before graceful shutdown, so only the client log and the independent device and CPU samples survived. Keep these and the preceding five processes. Do not attribute a client tail to a specific sync without the missing Host trace. Repeat independently. In the diagnostic client, save the entire rejected group before failing. Keep it distinct from completed series and preserve the original budgets.

## What changed after the Web experiments

Across 48 runs, each using a new database, the private build that prepared six fixed statements gained throughput in all 12 pairs at 32 clients. The median paired increase was 19.84%. Holding a connection alone gained 0.76%. Inserting the receipt ahead of a conflict lookup cost 6.02% with eight clients. Keep the receipt checks and let the writing connection own the statements, as specified in the [Web SQLite decision](../architecture/2026-12-25-web-sqlite-writer.md). An eviction after a pooled loan and shutdown with a queued reader each exposed a failure before that design was settled.

Switching SQLite `query_only` caused automatic recompilation in 128 of 128 inserts. Repeating a write after a read transaction without this switch caused zero. With the guard always enabled for reads, directing them to three preferred connections cut recompilations per 512 writes from 512, 346 and 62 to 0, 1 and 1 at 1, 8 and 32 clients. These are counters from separate probes on private copies of the pinned driver.

In three sets of 12 pairs, with 32 clients and one write per four requests, pooled p99 fell from 48.27 to 42.57 ms. The number of requests taking at least 100 ms fell from 66 to 0. With writes alone, median throughput rose from 919 to 1,027 writes/s. However, pooled p99 rose from 63.93 to 68.48 ms and throughput variation from 11.09% to 14.10%. The median batch p99 fell in 25 of 36 pairs. A median over short runs can hide stalls affecting several callers together.

The diagnostic client retained 416 request intervals and the corresponding Host observations when we deliberately set the p95 ceiling to zero for the second measured batch. It published no passing report. Repeating the eight instrumented processes on the original limits produced 768 measured batches. The independent sampler had a gap of at least 15 ms in 10 of the 12 batches whose p99 reached 100 ms and in 14 of the other 756. The cgroup showed no CPU throttling. A delayed sample can coincide with a slow request for several reasons. These timings cannot identify a particular cause for the earlier incomplete run.

### Do not add a planning queue

The 32 processes in each experiment ran eight balanced blocks. For the short mixed traffic at 32 clients, pooled p99 rose from 38.37 ms without an extra limit to 50.63, 52.14 and 45.96 ms with 2, 4 and 8 slots. In the separate continuous write trial, eight slots lowered p99 from 63.74 to 59.13 ms and rate CV from 14.45% to 12.23%. Yet p99.9 rose from 111.98 to 115.76 ms and the count of requests taking at least 100 ms rose from 206 to 245 in 147,456 measured writes per build. Four slots reduced this count to 161 but slowed the short mixed work. Keep existing admission. Additional slots or limits would require a workload that justifies the tradeoff.

## Check variation on repeated sustained runs

The first 12 pairs with the production Web build at `636c960` showed both a higher fifth percentile batch rate and a higher coefficient of variation. Keep those runs and the earlier short mixed and write-only trials. Use the same two Web executable digests, client, 32 clients and 96 measured groups. Run one calibration pair and 3 independent sets of 12 balanced pairs on the integrated revision, one process at a time. Preserve every set, including any interrupted trial. Verify the client and executable digests, sample order, non-overlap, batch timings and record and receipt counts for each set.

Compare the distribution across all requests, the paired changes per process and the slowest batches. Report the spread of durations as well as rates. Separate variation within each process from differences across restarts. Use independent instrumented runs to estimate how much of the batch duration tracks SQL execution, durable synchronization, checkpoints and unmeasured time. Do not treat correlated measurements as a causal explanation of an unobserved stall. Preserve synchronous FULL and the existing limits.

## Recheck the slow three-stage run

At `e40f2b5` the second F2a run with 8 clients reached 133.97 ms p99. Preserve that result. Compare every saved F2a run in this Linux campaign with identical executable digests, release pins, client inputs and budgets. Review fixed F3 groups and reactivation cycles separately with the matching programs. This compares batches across different measurement periods, so it cannot attribute a particular pause or establish the effect of a code change.

Use the existing `native.measure` on the pinned processor executable. In new temporary stores test the 3-plugin chain alone, using the same window, 10 warm-up writes, 200 measured writes and 8 clients. Capture anonymous client intervals around the existing transport. Sample progress of an independent timer and the Linux CPU quota counters. In alternating order, run with and without Go GC trace output on the Host. Compare overlap with slow calls and check every operation and record after stopping the Host. Keep calibration, completed trials and any failure separate. Keep scheduler settings, heap settings, instance isolation and storage durability unchanged.

## Repeat the first 32-client group in its original position

The F2 run at `e40f2b5` had Web-only p99 values of 263.79, 29.67 and 36.66 ms at 32 clients. Keep all 3 points. The executable and the 2 Web plugins match the previous run. Separately repeat the original Web smoke sequence of 1, 8 and 32 clients in fresh processes and stores. Retain the warm-up groups. Compare the unmodified Host with the timed copy of the same code, with balanced order in 32 pairs. Reuse the client clock and the Host writer and SQLite spans. Take independent Linux CPU, scheduler gap and device samples. Keep a separate calibration pair. Report all 3 batch positions, not only the worst group.

For a ranked request, count only the overlap of earlier writes with its own wait for admission. Avoid double counting file sync in checkpoint time. Device counters and CPU steal time cover the guest as a whole. Without a trace from that process, even a similar delay in a repeat leaves the first spike unexplained.

### Vary the storage medium in a control

In the unmodified Web Host, 6 of 96 measured batches at 32 clients had p99 of at least 100 ms. Only 1 of the 6 overlapped an observer interval of 15 ms or longer. The highest p99 was 172.38 ms. The same interval on the guest included 155 ms of cumulative device write time. Device counters can include unrelated writes or overlapping I/O. The timed Host had no such batch at 32 clients in the same trial.

Use the same 2 executables, HTTP client, 5 ms observer and smoke sequence. Run a separate calibration block, then 32 balanced blocks with every combination of executable and store once per block. Only the temporary workspace location changes between storage conditions. Check filesystem types before starting. Compare positions, rates, within-process dispersion, slow requests, scheduler gaps and exclusive writer stages. Keep failures and calibration separate. The tmpfs control also changes file and page caching and cannot test crash durability. Keep FULL on both. Only the original disk setup is eligible for acceptance.

### Investigate stalls in sustained writes

All 36 fresh pairs favored the new Web Host for sustained throughput. Across 3,456 batches per version, the new pooled p99 fell from 52.91 to 44.56 ms. Rate variation rose from 10.21% to 10.87%. In the third set a 905.92 ms batch had a 744.42 ms p99. Keep that observation in all aggregates. Its client did not record when the individual calls were in flight.

Repeat the same 96 groups of 192 writes on the original disk with the same 2 new Web binaries as in the storage control. Use a separate calibration pair and 24 pairs in balanced order. Bracket each request with monotonic times on the test client. Include a new snapshot comparison after each process. Sample the test Host threads’ Linux states, scheduling counters and guest storage independently at roughly 5 ms intervals. Match high p99 calls to writer spans where available. Check the cost and gaps of the observer. A thread sampled in uninterruptible sleep does not identify a device, prove continuous blocking or identify a specific call. Reruns cannot attribute the earlier 744.42 ms spike.

### Results and tradeoffs

In the [36-pair check](../../../f3-web-writes.md#web-series) every pair favored the new program for rate. The median change was +18.50%. Pooled p99 and p99.9 fell to 44.56 and 82.02 ms. There were 206 requests of 100 ms or longer instead of 524. Rate CV rose in 25 pairs and the worst batch p99 rose to 744.42 ms. Removing any one block of 4 pairs preserves the direction of the median paired throughput, p99 and rate CV changes.

The [storage control](../../../f3-web-writes.md#web-storage) isolated a large change in the time spent in file syncs. On the timed build it fell from 68.60 ms per group outside checkpoints to 0.14 ms on tmpfs. This did not reliably narrow relative variation. The [separate thread sample](../../../f3-web-writes.md#web-thread) matched the most extreme 834.41 ms request to 151 sweeps with uninterruptible sleep in 159 observations. For the 10 high p99 requests in the timed program, 4 spent at least half their time waiting behind earlier file syncs outside checkpoints. No one explanation fits all the outliers. Retain the original durability settings, limits and admission policy. No observer ships in the Host.

### Isolated pipeline results

Across 48 fresh installations, the [pipeline control](../../../f3-latency.md#processor-new) matched 10,080 records to their intended operations including warm-ups. Of the 9,600 timed requests, no transport interval reached 100 ms. A separate calibration still reached 118.20 ms p99. Its 5 slow calls had no GC trace. In 24 separate processes with GC logs, the upper bound for overlap between a call and stop phases was at most 9.844 ms. These traces cannot explain delays in an earlier process. No heap size or isolation policy changed.

## Web-only reads and ownership checks during bursts

Two independent 36-pair Web runs improved median throughput and pooled request p99 but increased the CV of batch rates. The default program stayed byte-identical. Preserve the 4-connection limit, FULL synchronization, separate transaction and receipt for every operation, per-request authorization and fresh ownership checks. Grouping commits across callers would couple their rollbacks, cancellation and unknown outcomes. Exclude that change. Keep both tested production binaries as controls.

Use private Go overlays against the current Web-only binary to compare two changes, alone and together. First, open the 3 preferred readers read-only with `query_only` fixed on and reuse the bounded statement wrapper for marked command reads. A fourth read still borrows the guarded writer. Second, let a command prepare its existing epoch query in a writer slot and rebind it on every call. No ownership value or authorization result can be cached. Verify the driver's read guard, rollback, connection replacement and recovery before interpreting timings.

After calibration compare the 4 builds in 8 balanced blocks. Reuse the original mix client and sustained Web client with their original inputs and budgets. Count every call, record, receipt and failed run. Check rate, p99, CPU and resident memory. Examine both between-process and within-process variability. Require consistent improvements in sustained rate, batch rate CV and pooled p99 without worsening either pure writes or mixed requests at 32 clients before considering a production change. A promising result warrants fresh repetitions and fault checks. The default build must stay light.

In [eight four-way blocks](../../../f3-web-writes.md#web-reader) the combined build reduced median Host CPU time and increased sustained throughput in seven blocks. Its pooled p99 improved, but p99.9 rose from 68.02 to 77.59 ms and rate CV rose from 8.71% to 9.47%. Only three blocks improved mixed p99. Neither individual change met all the conditions. Keep the setup failures and repeat only the combination against the current binary, separately from selection.

Use the same executables and clients for 24 fresh pairs for each workload. Alternate which build goes first with equal counts within each set of four pairs. Keep all runs including the slowest. Compare the full set, both orders and both halves. Check the original conditions, p99.9 and CPU cost. Do not change the production path on isolated gains.

The [independent 24 pairs](../../../f3-web-writes.md#web-reader) increased sustained throughput in 21 pairs, with a 4.75% median gain. Median paired CPU time fell by 8.18%. Batch rate CV rose from 10.08% to 11.43%. Both builds had pooled p99 near 44.05 ms. Short write p99 rose from 58.12 to 61.42 ms. All 1,045,248 writes matched receipts. The combination did not meet the stability and burst requirements. Keep the existing implementation. The two client runs and the four-build trial have separate digests and results.

## Preserving the Web comparison while the data adapter changes

Keep `636c960`, `e40f2b5` and `c75ee01` in the historical Web comparison. Require their original F2 report digests and identical binaries across those revisions. Check the candidate against the same default and Web-only binaries. Its data programs are expected to change, so test them against their own native reports, database effects, CLI output and recovery behavior.

The sustained client also links the optional data code. Pin the historical client separately. Rebuild and calibrate the current client before running three more sets of 12 pairs. Compare digests within each series. Keep the same Web program, source of the measured requests, workload budget, ordered runs and unique raw samples. Never replace measurements taken with an earlier client or combine the series into a single estimate.

## Investigate occasional slow batches in the default Go client

Keep the 7 runs per F2a report, including the slow sixth one on `6d5ddb2`. Check the actual logs, workload, host environment, F1 client sources and dependency files across all 16 available Linux revisions. The release binary in each F2a report has its own digest. F1 builds a temporary executable for its measurements. Distinguish those builds. Use 40 and 100 ms to describe the historical tail without changing any limits.

Reuse the [default write diagnostic](../../../f3-latency.md#default) and the [Web thread observer](../../../f3-web-writes.md#web-thread). Add the test Host identifier to a private file before warm-up. Keep the original release and timing probe, the 8 clients, 1 KiB input, one connection per call, 10 warm-ups and 200 timed writes. After calibration use 128 groups of 4 fresh processes. Balance the order of release and probe with and without external sampling. Keep all attempts. Count records, receipts and errors. No instrumentation enters the framework.

Wait 3 ms between scans. During each batch and its p99 request, count complete scans of test Host threads in uninterruptible sleep, run queue waits, observer gaps and CPU quota throttling. Keep the intervals for the SQLite writer, transaction and client separate. Scans can miss short waits and influence execution. Counters can include other work. Do not infer a blocking system call from a thread state or attribute an earlier delay from a replay.

In the 512-process comparison, the 9 timed calls at or above 40 ms with scans available came from only 2 batches. Each overlapped a gap between scans by at least 10 ms. Inspect the already collected guest CPU counters for all intervals between consecutive scans fully contained in the timed workload. Use the same 10 ms marker, report every such interval, and compare it with adjacent intervals of similar total duration where possible. This is an exploratory check prompted by the observation. Steal time is guest wide, coarse, and more likely to tick over a longer period. It cannot locate a request on a particular CPU.

## Compare throughput over different amounts of work

All 3 series of 36 pairs improved the Web p05 batch rate and increased overall batch rate CV. Reuse the archived durations from these runs to check whether changes persist over multiple batches. Partition the 96 measured batches in each process into separate groups of 1, 4, 16, 32 and 96 adjacent batches. Divide completed commands by the sum of timed batch durations. Compare the low end, rate CV, and variation within and between processes. Keep the series separate, as the client digest changed. Count runs of adjacent slow batches with the same 800 writes/s marker. These statistics describe fixed amounts of work. The driver did not record per-call start times for fixed-time windows. Keep the original verdict and all samples.

## Limit Go execution in the Web Host only

The [Web writer](../../../f3-web-writes.md#web-variance) has one serialized write path. With a 4-CPU quota and a separate load generator it is unclear whether limiting runnable Go code competes less with the client or just slows the Host down. Use the same `6d5ddb2` Linux amd64 Web-only executable and sustained client as the standard comparison. Keep the client, initialization, workload and budgets unchanged. For this separate diagnostic only, use a private launcher to set `GOMAXPROCS` on `serve` before replacing itself with the actual program. Compare 1, 2, 3 and 4. Use 4 as the reference. Check the executable, environment selection, receipts, release pins and raw trial digests. Do not change the defaults or standard acceptance settings.

Use 1 calibration process per setting and 12 blocks with all 4 positions and all immediate predecessors balanced. Each trial starts a new Host on a fresh database. Keep failures. Within the same block compare throughput, the low end of batch rates, rate CV, p99, p99.9, CPU and peak RSS. To consider a deployment recommendation, require favorable median paired changes in the first 5 measures, lower pooled p99 and p99.9, lower overall rate CV, no resource or correctness failure, and the same direction of change in a separate 24-pair comparison with balanced order. An improvement confined to a single rate does not justify a runtime change.

## Attribute publication waits to earlier transaction intervals

At 8 clients the third process in the [longer PostgreSQL comparison](../../../f3-latency.md#new-http) reached 375.025 ms at p99. That request spent 367.694 ms waiting for the publisher limit and 0.532 ms in its own commit. A commit interval somewhere in that phase reached 355.448 ms. The recorded maxima do not tell whether the two coincided. The [blocked publisher test](../../../../internal/workspace/stalled_publisher_linux_test.go) already checks backpressure and recovery under a deliberate stall. Reuse that result.

Keep the current executable sources, budgets and 2 permits. In a private copy of the existing HTTP timing probe, retain monotonic boundaries for each linked request’s wait, sequence allocation and commit reply. Omit request identities, database details and payloads. Reuse the standard load, queue, rank, shutdown, counter and effect checks. For the PostgreSQL combination run 1 calibration, then 6 longer replays. Check every timed batch and its actual p99 request at 8 and 32 clients. Preserve failed attempts and the original comparison separately.

For each wait, measure the union of intersections with other commands on that ordered stream. Compare sequence and commit time, including a separate count for intervals of 10 ms or more. A peer waiting for the same transaction can overlap its commit. Report those intersections separately without adding them together. Compare with observer gaps, CPU throttling and virtual disk counters. Replays can identify overlap on those runs. They cannot reconstruct the original event or distinguish all causes of slow I/O.

## Linux `6d5ddb2` findings

In the [default client series](../../../f3-latency.md#client-history), 5 of 112 historical batches reached 100 ms at p99. No batch reached it in the separate 512-process comparison. Of 18 calls lasting at least 40 ms on the timed Host, 12 spent at least half the time waiting for a writer. The 9 with thread samples came from only 2 processes. Of 8,914 complete scan intervals, 7 lasted at least 10 ms. The guest steal counter advanced in all 7 and in 4 of 10 adjacent comparison windows. Sampling cannot identify the cause of the earlier spikes.

The [latest Web comparison](../../../f3-web-writes.md#web-client) checked 1,329,408 effects. Rates improved in every pair. In all 3 series, grouping 1, 4, 16, 32 or 96 batches preserved a higher p05 rate and a higher rate CV. The [48-process follow-up](../../../f3-web-writes.md#web-runtime) matched 886,272 writes. Lower Host parallelism used less CPU time in every pair. None of 1, 2 or 3 met the other conditions. No setting advanced to a second comparison or a deployment recommendation.

The [publication traces](../../../f3-latency.md#permit-overlap) match 288 p99 requests to the original HTTP ranks across 6 longer PostgreSQL replays. More than 93% of measured wait time at each concurrency overlapped 2 earlier commands between grant and commit reply. At 8 clients, long sequence and commit intervals covered 51.11 ms of a 56.24 ms wait in the slowest p99. At 32 clients the slowest p99 waited 99.67 ms with no overlap with a commit lasting at least 10 ms. Keep the 2 permits, admission limits and synchronous commit.
