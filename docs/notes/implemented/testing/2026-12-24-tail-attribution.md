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
