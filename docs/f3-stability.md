# F3 amd64 latency and recovery checks

English | [简体中文](f3-stability.zh-CN.md)

Start with the [integrated Linux checks](#integrated), [external application evidence](#external-evidence), [Web-only writes](f3-web-writes.md) and [pending Windows work](#new-windows). Earlier [results](#results), [failure checks](#faults), [latency comparisons](f3-latency.md) and [native reports](f3-acceptance.md#results) retain their own revisions.

Use the [operator guide](f3-recovery.md) for a real recovery. The following experiments require isolated test services. They supplement the [native suites](f3-acceptance.md) with controlled comparisons and disposable machine failures. No new package, daemon or maintenance endpoint runs in the default Host. The original workload budgets, processor ABI, Web SDK lock and synchronous commits apply throughout.

## Reproduce the Linux comparisons

Use a clean Linux amd64 checkout with full history and the [native prerequisites](f3-acceptance.md). Complete the F2 build to create the pinned Web artifacts. The comparisons use Go 1.26.0 and Python 3.12. Keep the same disposable PostgreSQL 17.12 and Redis 8.0.2 fixtures. Reserve the machine for one workload at a time. Keep output outside the checkout.

```bash
set -euo pipefail
export GOMAXPROCS=4 GOTOOLCHAIN=local
out="$(mktemp -d)"
mkdir "$out/old"
git archive 3c13bccdaf9a6fa00e0d6ad626894e5a69ee24fa | tar -x -C "$out/old"
(cd "$out/old" && go build -tags fons_wasm -trimpath -buildvcs=false \
  -ldflags="-s -w" -o "$out/prior" ./cmd/fons)
python3 -B tests/f3/compare_processors.py --previous "$out/prior" \
  --out "$out/paired-processors.json"
python3 -B tests/f3/compare_workspace.py --out "$out/paired-http.json"
```

The [processor comparison](../tests/f3/compare_processors.py) verifies the archived binary and guest pins. The earlier and candidate builds each run twice, in opposite orders. Each Host processes three single-client warm-up and measurement pairs and six disable, reactivation and eight-client write cycles. The driver checks every effect, matching receipt, generation and restart. Activation time excludes the subsequent writes. CPU is Host user plus kernel time. No running guest survives a call.

The [HTTP comparison](../tests/f3/compare_workspace.py) exports both source revisions to temporary directories. It inserts [test-only timing](../tests/f3/testdata/phaseprobe.go) through a Go overlay. It keeps the original HTTP client and admission logic, 10,000 seed writes, two rejection sizes and three rounds at each of 1, 8 and 32 clients. Each round includes 32 warm-up and 192 measured requests. Stage timings include warm-up. HTTP percentiles exclude it. The driver checks 12,016 records, receipts, events, deliveries, inbox receipts and confirmed effects per run. These diagnostics end after the first drain and orderly shutdown. Run the separate short and extended suites for acceptance.

A slow sample is a measured interval of at least 10 ms. Operation time includes waiting for another request with the same guard. Publisher wait covers the new two-writer limit before regular execution slots are acquired. Begin includes borrowing a PostgreSQL connection. Sequence, receipt and delivery times measure the statement up to the driver's return of a row handle. Commit includes the server's confirmation. These intervals can overlap across requests. Do not sum them as wall time. Instrumentation and the surrounding system can affect the rates.

In each phase, `tails_ms` maps the p95, p99 and maximum of each batch to the stages of that same request. Warm-ups have their own entries. `http` is the original client interval, `invoke` is the part inside the record command after input validation. The other fields total calls within that command. `admission` covers the ordinary source and Host permits. `verify` measures PostgreSQL ownership checks. `cache` includes any authoritative read and may overlap those fields. The phase histograms also include background database work. An in-memory digest links a synthetic request to its command only until the client returns. The [reviewer](../tests/f3/review_diagnostics.py) checks the timing order, coverage and agreement with every measured batch.

## Reproduce a guest storage failure

Use a dedicated Linux amd64 test account. The [controller](../tests/f3/media.py) needs QEMU with TCG and NBD, SeaBIOS, a Linux amd64 kernel with built-in virtio PCI, ext4, serial console, devtmpfs and initramfs support, its matching `virtio_blk.ko` or `.ko.xz`, static BusyBox and `mke2fs`. Supply the actual paths in the variables below. The example uses Debian's cloud kernel and a trusted Redis 8.0.2 binary. With a dynamically linked server, include its loader and shared libraries under their runtime names. Run `ldd` only on a trusted executable. The Host binary supplies its release identity only. The statically linked guest test runs the recovery implementation. Keep the test executable inside the disposable guest.

```bash
go build -tags fons_web,fons_data -trimpath -buildvcs=false \
  -ldflags="-s -w" -o "$out/host" ./cmd/fons-workspace
python3 -B tests/f3/media_disk_test.py -v
CGO_ENABLED=0 go test -c -tags fons_data,fons_web,fons_recovery,fons_media \
  -trimpath -buildvcs=false -ldflags="-s -w" -o "$out/probe" ./internal/workspace
redis_args=()
while IFS= read -r lib; do
  redis_args+=(--redis-lib "$lib")
done < <(ldd "$FONS_TEST_REDIS_SERVER" | awk '$3 ~ /^\// {print $3} $1 ~ /^\// {print $1}')
python3 -B tests/f3/media.py --redis "$FONS_TEST_REDIS_SERVER" "${redis_args[@]}" \
  --host "$out/host" --probe "$out/probe" \
  --qemu "$qemu" --firmware "$firmware" --bios "$bios" --kernel "$kernel" \
  --module "$module" --busybox "$busybox" --mke2fs "$mke2fs" \
  --out "$out/linux-media.json"
```

There are no shared mounts, physical devices or guest network interfaces. Each case starts from the same verified snapshot. The [private test disk](../tests/f3/media_disk.py) has 64 MiB and is served over a private Unix socket. Only flushed or force-unit-access writes survive VM termination. Every abrupt cut includes an aligned, unflushed direct write to a separate file. The next boot must see the original bytes. An independent controller holds the trusted pin. Never fill a shared filesystem or stop a production system to run this test.

The [device test](../tests/f3/media_disk_test.py) queues a flush behind the control write. In the unarmed comparison it persists the control. With the cut armed, the device acknowledges the aligned 4 KiB control once, then stops serving requests until the VM has exited. No later flush can complete. The next guest checks that all 4 KiB are still zero. Force-unit-access writes cannot trigger a cut. The `fons.media/v2` and `fons.media-postgres/v3` reports record the write and flush counts at the cut. These must match the final device counters.

Use a new `--out` path on every run. A single `--case` is a diagnostic. When a boot or validation fails during the matrix, the controller saves the completed checks and pending step, including available device counters. Preserve that file. Only a complete run of each image qualifies for review.

The [fact tests](../internal/workspace/recovery_fact_media_linux_test.go) add database and Redis cuts after a live acknowledgement, a staged fact commit and final publication. Another case refuses device writes during the restore of a fact. Redis uses private Unix sockets, no eviction, synchronous AOF and no truncated log loading. One restart uses a deliberately shortened copy of the target log. The intact log stays offline during that check. Each service has its own directory. Check operation receipts before changing writers. A successful restore still represents the original backup time.

The [guest](../internal/workspace/recovery_media_linux_test.go) also verifies actual space exhaustion and refused device writes during staging and final publication. Reboot checks include the original record, a verified fresh restore, rejection of occupied targets and reconciliation of complete copies. This is one virtual storage model. It leaves physical power interruption, device firmware, Windows device faults, deployment-specific external reconciliation and the deferred ARM64 targets open.

## Reproduce PostgreSQL crash recovery

Use a non-root Linux amd64 account with a C toolchain for the Go race detector. Set `FONS_TEST_POSTGRES_BIN` to the trusted PostgreSQL 17.12 directory containing `initdb` and `postgres`. Use the pinned Redis 8.0.2 executable and the workspace Host built above. Keep the temporary directory path short enough for a Unix socket.

```bash
export FONS_TEST_POSTGRES_BIN FONS_TEST_REDIS_SERVER
python3 -B tests/f3/restart.py --host "$out/host" --out "$out/linux-cluster.json"
```

The [driver](../tests/f3/restart.py) runs the [isolated test](../internal/workspace/recovery_cluster_linux_test.go) twice. Each run starts a fresh PostgreSQL child. It has no TCP listener and accepts no external service URL or data directory. Each interruption targets that child by process handle. The test waits for a complete exit and checks both the server's immediate shutdown message and automatic WAL recovery on restart. It queries the two SQL databases independently before starting a workspace. A private Redis fact service remains available across PostgreSQL restarts. These process failures leave the kernel and filesystem running.

## Reading the diagnostic trials

The 32-client width trial uses the HTTP probe on `1478e69`. It leaves the seed, rejections and the 1- and 8-client groups unchanged. Only the 32-client group has 12 repetitions. Each process therefore checks 14,032 effects. With SQLite control, the publishing limit follows 2, 3, 3, 2. With PostgreSQL control it follows 3, 2, 2, 3. `reserved` measures time holding the publishing permit. `held` runs from receipt of the sequence query’s row handle through commit. Driver decoding and time waiting for the commit reply can both contribute.

The event delivery trial applies the same 12,016-write HTTP probe to `1478e69` and a temporary build with three changes. A successful full turn can continue immediately, PostgreSQL can confirm delivery and advance the watermark together, and the inbox avoids a redundant query on the next contiguous delivery. SQLite also uses the existing writer reservation. Each trial visits every ready source before considering the next turn. It measures the combined change. This load never exercises the separate check for a duplicate with a conflicting stream or sequence. An independent recovery test covers that case.

## Evidence scope

The default [review](../scripts/review-f3.py) requires matching Linux and Windows native runs from the same candidate. Use `--linux-diagnostics` only with a separate `fons.f3-linux-diagnostics/v1` index marked `incomplete`. It checks the Linux short and extended results and the supporting diagnostics, then reports the outstanding Windows run. It rejects a combined index. The default review rejects a diagnostic index. Cross-compiled files and earlier native results are supplementary.

## Reproduce the extended HTTP comparisons

Start with the same inputs as the HTTP comparison. Run these commands one at a time. The last two need a Linux cgroup v2 CPU controller and a monotonic clock shared with the parent process. For the publication experiment select the kernel name of the whole block device backing the disposable PostgreSQL instance. The controller reads its counters from sysfs.

```bash
python3 -B tests/f3/compare_workspace.py --longer --out "$out/http-repetitions.json"
python3 -B tests/f3/compare_workspace.py --cache concurrent --out "$out/cache-trial.json"
python3 -B tests/f3/compare_workspace.py --cache display --out "$out/cache-demand.json"
python3 -B tests/f3/compare_workspace.py --cache first --out "$out/cache-first.json"
python3 -B tests/f3/compare_workspace.py --publication "$device" --out "$out/publication-trial.json"
```

Each process measures 3 batches at 1 client and 24 each at 8 and 32 clients. Every batch still has 32 warm-up and 192 measured writes. With the 10,000 initial writes, each process verifies 21,424 effects before shutdown. Run order for PostgreSQL control is previous, candidate, candidate, previous. SQLite control reverses the starting side. Both use PostgreSQL for business writes. Keep failed attempts as well as completed comparisons. Each long report keeps the measured rates and percentiles, stage summaries including warm-ups and the exact command at the largest measured p99 of each phase. Check all ranks before reducing the file.

The first command compares complete revisions. The other commands start from one Git tree and replace only the indicated production files in the candidate. The [reviewer](../tests/f3/review_diagnostics.py) pins these files and the [driver](../tests/f3/compare_workspace.py) checks the budget, dependency locks and Web pins. A new run can produce different percentiles. The reviewer checks the stored comparison against its own build and inputs.

The [clock overlay](../tests/f3/testdata/wake.go) records stage intervals of at least 10 ms. For the full command and publisher wait it records intervals of at least 100 ms. The [parent](../tests/f3/wake.py) requests a wake-up every 2 ms. It retains gaps of at least 10 ms, checks CPU throttle counters at intervals of at least 20 ms and aligns Linux monotonic timestamps against the start and end of the Go measurement. The clock bracket and drift must each stay within 1 ms. These intervals include warm-up and drain activity. A gap in one process does not show that every process stopped.

The [publication probe](../tests/f3/testdata/order.go) records the order of a successful receipt insert and a successful stream increment. It measures from scanning the returned sequence to the start of commit and through the driver’s commit reply. The latter includes scheduling and driver work after a possible release by the server. The observer reads device statistics at intervals of at least 10 ms. It retains intervals where accumulated write time rose by at least 20 ms or flush time by at least 10 ms. These cumulative counters can include overlapping operations and unrelated traffic. They cannot identify which application issued a particular write.

A nonzero Go exit produces a separate `fons.interrupted-http/v1` report at the requested path if writable. It includes completed runs and available failed measurements. Use a new path on retry. The review refuses interrupted data as a completed run.

## Reproduce a joint PostgreSQL and Redis interruption

Use the exact host, probe, Redis, kernel and QEMU files from the first guest test. Run as an unprivileged Linux user and point `FONS_TEST_POSTGRES_BIN` at the PostgreSQL 17.12 server directory used for the independent restart test. The [PostgreSQL fixture](../tests/f3/media_pg.py) uses Debian’s PostgreSQL 17 layout, `pg_config` in that directory and system UTC zone data. The server runs as the unprivileged owner of a new checksummed cluster inside the guest. Keep local trust confined to this private test server with network listeners disabled. Supply only trusted binaries and libraries.

```bash
fons_libraries() {
  ldd "$1" | awk '$3 ~ /^\// {print $3} $1 ~ /^\// {print $1}' | LC_ALL=C sort -u
}
pg_args=(--postgres-bin "$FONS_TEST_POSTGRES_BIN")
while IFS= read -r lib; do
  pg_args+=(--postgres-lib "$lib")
done < <(LC_ALL=C comm -23 <(fons_libraries "$FONS_TEST_POSTGRES_BIN/postgres") \
  <(fons_libraries "$FONS_TEST_REDIS_SERVER"))
python3 -B tests/f3/media.py --redis "$FONS_TEST_REDIS_SERVER" "${redis_args[@]}" \
  "${pg_args[@]}" --host "$out/host" --probe "$out/probe" \
  --qemu "$qemu" --firmware "$firmware" --bios "$bios" --kernel "$kernel" \
  --module "$module" --busybox "$busybox" --mke2fs "$mke2fs" \
  --out "$out/linux-postgres-media.json"
```

The [second guest](../internal/workspace/recovery_postgres_media_linux_test.go) uses a fresh 384 MiB ext4 test disk and 768 MiB of guest RAM. A separate WAL control commits before every interruption. Reboot must recover that row, replay WAL and confirm both the application records and their operation receipts. The source, partial target and fresh retry use separate database pairs and fact services. Facts require synchronous AOF. Every retry must restore into fresh stores and pass verification, with the new fact writer detached. The independent manifest pin stays with the controller.

For each database the device rejects writes in 2 separate trials. The `pg-precheck/extra` and `pg-precheck/primary` cases use a new write to the independent control table to force the server to stop before checking the reserved session. That write must be absent on reboot. The `pg-rotated` and `pg-commit/extra` device errors are armed after the respective session check succeeds. The `fons.media-postgres/v3` report binds each failure to its target, phase, public code, reason and retry policy. A stop after the additional commit and an error on the following primary commit have the same durable SQL rows but require different diagnostics.

## Check Windows compilation from Linux

For a pending Windows run use the [compile check](../tests/f3/windows_build.py) with the previous successful Windows `f2a.json`, `f2.json` and `f3.json` in one directory. Run outside any timed test. Use Go 1.26.0 on Linux amd64 and a clean checkout of the measured commit. The script targets Windows amd64 with `CGO_ENABLED=1` and verifies that no package needs a C compiler. It checks the PE headers and deletes the temporary executables. It never runs Windows code. The Server 2022 jobs are still required to verify the service, ACLs, recovery and latency.

```sh
python3 -B tests/f3/windows_build.py --reference "$PREVIOUS_WINDOWS" --out "$OUT/windows-cross.json"
```

## Isolating the PostgreSQL ownership query

Use a clean `7bfc51f` tree and a copy in which only [the PostgreSQL store](../internal/storage/postgres/store.go) comes from the candidate. Keep the lock connection, `pg_locks` predicate and timeout identical. The change prepares that one statement when capacity is positive. Verify it separately with `go test -race -count=10 -tags fons_data -run '^TestKeeperProbePlan$' ./internal/storage/postgres` in the candidate checkout with the native PostgreSQL fixture. If the statement is prepared, its server execution count must equal the number of issued probes. Capacity zero keeps direct execution.

Reuse the longer HTTP publication workload in [compare_workspace.py](../tests/f3/compare_workspace.py) with independent [clock and device observations](../tests/f3/wake.py). Run only the PostgreSQL profile, first in `previous, candidate, candidate, previous` order and then with builds exchanged. Each process must check 21,424 effects. The additional test timing starts just before sampling the counter. Record `keeper_wait` through acquisition of the permit and `keeper_io` around `QueryRow` and `Scan` together when issued. Submit both durations after releasing the permit. Retain them inside `verify` and exclude them from the sum of independent stages. The report identifies the source change and test timings. Only run code reviewed in a trusted checkout. The offline reviewer reads report values as data.

<a id="integrated"></a>

## 2026-12-26 Linux amd64 results at `6d5ddb2`

The Linux native checks passed on the same revision for short and extended runs. [Windows](#new-windows) did not start. The [index](evidence/f3/amd64-recovery-20261226/index.json) therefore remains `incomplete`. [Independent application checks](#external-evidence) cover part of the proposed scope. Keep those separate from the native verdict.

See [interrupted requests](#new-storage), [longer workspace tests](#new-cycles), [pipeline tests](#new-processor), [offline recovery](#new-recovery) and [timing comparisons](f3-latency.md#new-http). The Web-only Host improved sustained throughput in all 36 fresh pairs. [Pooled p99 fell and batch rate CV rose](f3-web-writes.md#web-client). The default program stayed byte-identical and was measured separately.

| Check | Passed with subtests | Scope |
| --- | --- | --- |
| [F1](evidence/f3/amd64-recovery-20261226/linux/f1.json) | 306 | Default headless Host |
| [F2a](evidence/f3/amd64-recovery-20261226/linux/f2a.json) | 443 | Processors, authorization, upgrade and rollback |
| [F2](evidence/f3/amd64-recovery-20261226/linux/f2.json) | 183 / 23 / 8 / 4 | Unit, Web-only writer, browser, SDK |
| [F3](evidence/f3/amd64-recovery-20261226/linux/f3.json) | 295 / 4 / 4 | Maintenance, CLI, interrupted HTTP. Two-Host results under `peer` are separate. |
| [Combined race tests](evidence/f3/amd64-recovery-20261226/diagnostics/linux-combined-race.json) | 881 | 24 packages, zero skips. Native smoke and lifecycle timings run separately. |

The checks overlap. Never sum the rows. The [dependency inventory](evidence/f3/amd64-recovery-20261226/notices-index.json) matched the earlier 16 Go profiles and 3 Web projects. The F2a and F2 budget files, Web SDK lock and three Web releases matched `86c8014`.

To recheck the 123 indexed files from a checkout containing this report, retain the [earlier comparison index](evidence/f3/amd64-stability-20261225/index.json) and Git history. The reviewer checks digests and selected assertions, rejects altered inputs and keeps Linux diagnostics separate from dual-platform acceptance.

```bash
python3 -B scripts/review-f3.py --test-rejections --linux-diagnostics docs/evidence/f3/amd64-recovery-20261226
```

### Dependency and workload checks

The default program is identical to the [earlier Linux binary](evidence/f3/amd64-stability-20261225/linux/f2a.json) at `86c8014`. [F2a](evidence/f3/amd64-recovery-20261226/linux/f2a.json) and [F2](evidence/f3/amd64-recovery-20261226/linux/f2.json) recorded 8,122,633 bytes, 151 packages and the same package list digest. The processor program was also unchanged at 11,129,097 bytes. Against that revision, Web, data, full and recovery binaries grew by 24,576, 28,672, 24,576 and 24,576 bytes respectively, with unchanged package lists. No new engine, background process or listener was added to the default Host.

The [default F1 client](evidence/f3/amd64-recovery-20261226/linux/f1-metrics.json) measured 1,403.23 writes/s, p95 of 9.24 ms and p99 of 12.27 ms with 0 errors. F2 measured each profile in its own process. Each row describes 3 groups of 192 requests at 32 clients. CV uses the population standard deviation of batch rates divided by their mean. The total of 2,016 writes per process also includes warm-ups and the 1- and 8-client groups.

| F2 profile | Median writes/s | Rate CV % | Worst p99 ms |
| --- | --- | --- | --- |
| `web` | 860.93 | 33.24 | 253.24 |
| `sqlite-local` | 465.13 | 17.54 | 202.38 |
| `sqlite-web` | 522.34 | 8.23 | 88.96 |
| `postgres-local` | 574.32 | 10.44 | 165.13 |
| `postgres-web` | 532.10 | 3.74 | 80.37 |

The Web-only profile in the [earlier `e40f2b5` run](evidence/f3/amd64-recovery-20261226/diagnostics/e40f2b5-f2.json) included a p99 of 263.79 ms. Review the [repeated short runs](f3-web-writes.md#web-bursts), [36 sustained pairs](f3-web-writes.md#web-series) and [short mixed reads and writes](f3-web-writes.md#web-mix) separately. At 32 clients, sustained pooled p99 went from 52.91 to 44.56 ms while the rate CV rose from 10.21% to 10.87%. The worst sustained p99 reached 744.42 ms. The same treatment had a higher pooled p99 for short writes alone. [Worker and storage samples](f3-web-writes.md#web-thread) locate some of the remaining waits.

The [36 pairs at `c75ee01`](f3-web-writes.md#web-repeat) used the same Web-only executables. Throughput increased in every pair with a median gain of 19.22%. Pooled p99 fell from 57.31 to 51.43 ms. Batch rate CV rose from 11.29% to 12.42%. The highest batch p99 rose from 199.12 to 359.98 ms. Below 800 writes per second there were 175 batches on the earlier executable and 56 on the current one out of 3,456 each. These figures describe sustained Web writes only.

The [recheck with the `6d5ddb2` client](f3-web-writes.md#web-client) used the same Web-only programs. Rates in writes per second, pooled p99 in ms and batch rate CV in percent were 950.87 → 1122.24, 61.35 → 53.01 and 12.43 → 13.26. Improvements and paired median changes were 36/36 (+18.31%) for throughput, 27/36 (-13.17%) for p99 and 14/36 (+6.73%) for CV.

### Storage stalls and backpressure

The [Linux report](evidence/f3/amd64-recovery-20261226/linux/f3.json) lists two `A09 cache` checks in `maintenance.observations`. When the cache endpoint changed to the isolated fact service on restart or pool growth, the new connection refused both reads and writes before any load. The fact store held 0 keys. [Earlier trials](notes/implemented/architecture/2026-12-24-projection-refresh.md) recorded 1 stray key in each case. After returning to a cache endpoint, display data could be populated again.

With Redis paused for 2 seconds, the [first display lookup](../internal/workspace/cache_linux_test.go) returned authoritative SQL data after 77.55 ms for SQLite control and 79.88 ms for PostgreSQL control. Each of the next 3 lookups took 1.370–2.417 ms. The retry deadline stayed fixed. A newer committed revision was visible from SQL during the pause and cached after recovery. The separate `control_us` observations time the Redis `CLIENT UNPAUSE` command.

Both [`A12 stall` checks](../internal/workspace/stalled_publisher_linux_test.go) held 2 publishing permits while a PostgreSQL commit was blocked. With 32 waiting, the next write was refused. Cancelling 16 allowed 16 replacements. Another excess request was refused. Reads completed in 4.64 and 5.57 ms and saw no uncommitted record. After release, all 34 admitted writes completed. With the seed and retry the checks matched 36 records, receipts and event effects per store. The separate 3 source and 3 Host saturation tests reclaimed cancelled slots in at most 178 µs.

<a id="external-evidence"></a>

### Which results can an external application reuse?

The [E01–E08 proposal](acceptance-spec.md#external) adds a question to each applicable A test. Which observations came from the independently built application? These Linux reports identify a client, a plugin or a Host. The [example module](../examples/headless/module.go) still imports private implementation packages. Until there is a public Go assembly API, E01 is `blocked` and there is no full application verdict. SDK distribution remains in F4.

Use the fields below in the same [F2a](evidence/f3/amd64-recovery-20261226/linux/f2a.json), [F2](evidence/f3/amd64-recovery-20261226/linux/f2.json) and [F3](evidence/f3/amd64-recovery-20261226/linux/f3.json) reports. Link the original observation whenever the tested application, versions, workload and assertion match. Otherwise reuse the driver and add only the missing checks. Declare E04 and E06 support before running them.

| Proposed item | Reusable observation | Evidence still needed from the application |
| --- | --- | --- |
| E01 | F2a `abi` and F2 `artifacts` identify separately built plugins. | Build a separate module with public imports, register it, start, stop and upgrade. |
| E02 | F2 `smoke`, [mixed requests](f3-web-writes.md#web-mix), F3 `pressure` and `lifecycles` cover individual commands, bursts and queue recovery. | Exercise the application’s own batch contract, including its partial failure policy. Concurrent single writes do not establish atomic batches. |
| E03 | F3 `maintenance` includes interrupted SQLite and PostgreSQL migrations and receipt retention. | Check application tables, queries and indexes through migration, expiry and rollback. Check another owner too. |
| E04 | F2 `browser_tests` and F3 `http_restart` exercise the included Web boundary. | Verify every declared adapter’s identity mapping, denial, revocation, deadline and receipt policy. |
| E05 | F3 `peer` checks independent slots during a restart with the same [external client](../tests/f3/peer.py). | Run with the independent application and check its own configuration and resources. Preserve same-slot exclusion. |
| E06 | F2 `browser_tests` exercises React. F3 `peer` exercises a headless CLI. | Compare the same business intent and identity across all supported clients. |
| E07 | F2a and F2 `binaries` identify the default and optional programs. F3 `lifecycles` records idle costs. | Compare selected and omitted features on the application against a declared resource budget. |
| E08 | F2a `recovery`, F2 `web_v1_sha256` and F3 `upgrade` identify specific historical paths. | Pair the application and SDK versions with real stored data and plugins. Verify supported combinations, refusal and rollback. |

In the [external build check](evidence/f3/amd64-recovery-20261226/diagnostics/external-repeat.json) a separate Go module, `example.org/consumer`, read `example.transform.put@1.0.0` and one migration through `examples/headless`. Its source and executable digests matched across `86c8014` and `6d5ddb2`. Under both default and combined tags, that example was the only non-internal library with ordinary Go sources in the root module. Moving `module.go` and `repository.go` to the consumer failed at the direct `internal/core` import. Libraries may use their own private dependencies. Callers need a public interface for contributing a module.

To reproduce, export each commit to `framework` with `git archive` and create a sibling `app` using the recorded `main.go` and `go.mod`. Copy the corresponding `framework/go.sum`. With the locked dependencies cached, set `GOWORK=off`, `GOPROXY=off`, `GOTOOLCHAIN=local` and `GOFLAGS=-buildvcs=false`. In `app` run `go list -mod=mod -deps .`, run the recorded read-only build and execute `./consumer`. Copy the two listed sources from `framework/examples/headless` to `app/own` for the second build. The local replacement selects a known checkout. This check does not cover SDK distribution.

### How Redis affects a caller’s diagnostics

The two-Host check uses separate processes. A [second test](../internal/storage/redis/client_linux_test.go) installs the application’s own logger in a child process. In [12 earlier process checks](evidence/f3/amd64-recovery-20261226/diagnostics/adapter-logging.json) all unrelated client operations returned the intended errors. On `c75ee01`, opening a missing cache also suppressed that client's diagnostic callback in 3 out of 3 attempts. It still fired once when the adapter was omitted. Each unrelated client had 2 slots to avoid background dial attempts.

With [the correction](notes/implemented/architecture/2026-12-24-offline-storage-errors.md), the callback survived a failed open, successful open and close. Canceled and expired dials kept their context status. The [trial builds](evidence/f3/amd64-recovery-20261226/diagnostics/adapter-logging-trial.json) matched all 5 corresponding Linux programs in the current F2 and F3 reports. The standalone data commands own their logging policy and still suppress go-redis warnings for their entire process. Other callers keep control of their own logger. Full isolation of embedded Hosts remains unverified.

<a id="idle-features"></a>

### Removing a dependency and starting with its feature disabled

An [E07](acceptance-spec.md#external) diagnostic reused the [F2a driver](../tests/f2a/native.py) and [F3 client](../tests/f3/peer.py). The default Host contained 151 packages including the main package. The `fons_wasm` build had 191. Both lists matched the F2a digests. The default build excluded wazero and the internal plugin package. Neither build linked the PostgreSQL or Redis clients or the workspace. The two optional profiles used the same 11,129,097-byte executable. Only the last profile used `--processors`. It retained the built-in provider with no plugin installed.

After [calibration](evidence/f3/amd64-recovery-20261226/diagnostics/optional-idle-calibration.json) the [idle experiment](evidence/f3/amd64-recovery-20261226/diagnostics/optional-idle.json) ran all 6 orders of the 3 profiles. Each fresh process accepted 1 write, followed by 31 samples over 30 seconds with no client traffic. We rechecked the identity, value and receipt and stopped the process. The next table uses each process’s median, then gives the median and range over 6 processes per profile. Thread counts span all samples. Private memory uses the clean and dirty private pages in `smaps_rollup`. File size sums the ordinary files in the private application directory.

| Profile | Schema | RSS KiB | RSS range KiB | Private KiB | OS threads | File bytes |
| --- | --- | --- | --- | --- | --- | --- |
| Default | 1 | 11232 | 11144–11388 | 10596 | 8–9 | 180602 |
| Wasm build, option omitted | 1 | 12878 | 12644–13036 | 12242 | 8–9 | 180602 |
| Wasm build, option enabled | 2 | 13446 | 13216–13592 | 12810 | 9 | 275362 |

All 558 samples had 10 descriptors, 1 socket and 5 files. The 18 windows showed no change in file size, process storage read or write bytes, write calls or CPU ticks at 100 Hz. This resolution cannot establish zero CPU use. Both modes that omitted `--processors` kept schema 1 and left the plugin directory absent.

The processor build with the feature off used a median 1,646 KiB more RSS than the default. In a [separate mapping check](evidence/f3/amd64-recovery-20261226/diagnostics/optional-idle-maps.json) we repeated all orders with 3 samples over 2 seconds per process. The executable mapping accounted for 1,516 KiB of the 1,560 KiB difference between the two median totals in that check. The executable column counts non-anonymous resident pages mapped to that file. Anonymous memory includes private copies. Each column uses its own median. Mapped pages can be shared between processes.

| Profile | Total KiB | Executable KiB | Anonymous KiB | Other KiB |
| --- | --- | --- | --- | --- |
| Default | 11248 | 7360 | 3220 | 668 |
| Wasm build, option omitted | 12808 | 8876 | 3264 | 668 |
| Wasm build, option enabled | 13550 | 8876 | 3976 | 668 |

Use the default build to remove the processor dependency. Track the size of a compiled feature separately from the pools or workers it starts. This exercise has no new threshold. It cannot count Go goroutines or certify idle costs for the proposed independent application.

<a id="new-storage"></a>

### Recover an interrupted client and a separate peer

The [standard run](evidence/f3/amd64-recovery-20261226/linux/f3.json) used 2 independent clients. In `http_restart` the client sent 31 complete HTTP requests and kept the last byte of the 32nd request. It killed its own Host at each indicated count of HTTP 200 headers. The client discarded response bodies. The 3 numbers in each cell are all success headers observed, confirmed commits found on restart, and requests retried unchanged. The program was restarted on the original store after each cut.

| Program and main store | After 1 header | After 8 | After 16 | Final writes per store |
| --- | --- | --- | --- | --- |
| Web only, SQLite | 1 / 2 / 30 | 8 / 8 / 24 | 16 / 16 / 16 | 97 |
| SQLite + PG | 1 / 1 / 31 | 8 / 8 / 24 | 16 / 16 / 16 | 97 |
| PG | 1 / 1 / 31 | 8 / 8 / 24 | 16 / 16 / 16 | 97 |

The 9 restarts found 76 commits for 75 observed successes. Only 212 operations were resubmitted. Each store retained 97 records and 97 receipts from 1 initial confirmed write and 3 groups of 32 requests. Each of the 2 data profiles delivered exactly 97 event effects, 1 task effect and kept the Redis fact at revision 1. Prior IDs and the incomplete last request were checked before retries. See [the operator procedure](f3-recovery.md#interrupted-http).

The earlier [8 repetitions](evidence/f3/amd64-recovery-20261226/diagnostics/http-interruptions.json) used the same test source and Web-only executable. The full program in those runs predates the Redis logging change. The 72 forced exits on 24 fresh deployments yielded 600 success headers for 606 committed requests. Of 2,304 operations, 1,698 required a retry. Keep these observations separate from the 9 native restarts. The HTTP effect checks do not simulate a physical power loss.

For `peer`, the [exported client](../tests/f3/peer.py) and the [existing F2a driver](../tests/f2a/native.py) ran from a temporary directory with the pinned default program. The 2 stores used identical application, module, relative database and record names. Each side continued to serve while the other went through disable, forced exit, recovery, reactivation and shutdown. The caller checked both original and new results after swapping roles. It found 8 receipts per slot. All 4 foreign-window calls failed without creating their target. This supports the process isolation case of [E05](acceptance-spec.md#external). Verifying the Go API for independently assembled applications still requires a public entry point.

<a id="new-cycles"></a>

### Workspace load, cleanup and idle periods

The [standard](evidence/f3/amd64-recovery-20261226/linux/f3.json) and [extended runs](evidence/f3/amd64-recovery-20261226/linux/f3-extended.json) first wrote 10,000 records, then ran 3 batches at each concurrency, with 32 warm-up and 192 measured calls per batch. PG uses PostgreSQL for both stores. SQLite + PG uses SQLite for control and PostgreSQL for business writes. Each rate is the median of 3 measured batches. The highest batch p99 spans all 9 batches. Event drain is measured after this traffic, before the active period in column 2.

| Stores | Active min | 1 client/s | 8 clients/s | 32 clients/s | Worst p99 ms | Drain ms |
| --- | --- | --- | --- | --- | --- | --- |
| PG | 3 | 192.57 | 485.13 | 501.48 | 86.46 | 21712 |
| SQLite + PG | 3 | 239.01 | 584.79 | 638.19 | 88.57 | 11136 |
| PG | 30 | 214.23 | 552.62 | 472.85 | 93.75 | 20281 |
| SQLite + PG | 30 | 289.66 | 694.04 | 703.20 | 66.00 | 10116 |

Next, each cycle issued 8 concurrent writes and exercised editor deactivation and reactivation. The p95, p99 and maximum below cover all timed cycle writes per store. Each arrow compares the [`86c8014` run](#cycles) with `6d5ddb2` on separate occasions. These values describe the runs. Only the [alternating comparisons](f3-latency.md#new-http) control for program order.

| Stores | Active min | Calls | p95 ms | p99 ms | Max ms | Calls ≥100 ms | Stop ms |
| --- | --- | --- | --- | --- | --- | --- | --- |
| PG | 3 | 720 | 27.57 | 57.67 → 50.59 | 63.93 | 0 | 6 |
| SQLite + PG | 3 | 720 | 25.95 | 44.34 → 39.82 | 59.99 | 0 | 5 |
| PG | 30 | 7200 | 28.78 | 34.95 → 37.96 | 228.61 | 13 | 7 |
| SQLite + PG | 30 | 7200 | 23.78 | 32.44 → 35.24 | 224.53 | 16 | 46 |

Only 4 of the 1,800 extended cycles included calls of 100 ms or more. These accounted for 29 of 14,400 requests. Each neighboring cycle finished all 8 calls in under 27 ms. The table shows individual call times in milliseconds. These cycles used the native driver, with no per-stage probe. The [publication traces](f3-latency.md#permit-overlap) concern other processes.

| Stores | Cycle | Calls ≥100 ms | Prior max | Min | Max | Next max |
| --- | --- | --- | --- | --- | --- | --- |
| PG | 601 | 5 | 16.783 | 14.608 | 118.742 | 26.671 |
| PG | 823 | 8 | 16.053 | 140.409 | 228.613 | 14.898 |
| SQLite + PG | 61 | 8 | 26.848 | 157.767 | 224.534 | 20.909 |
| SQLite + PG | 772 | 8 | 18.449 | 204.910 | 215.485 | 17.434 |

Cleanup in the extended SQLite + PG and PG profiles took 4,398 and 5,860 ms respectively. Each retired 19,216 events and 900 tasks without dropping the 19,217 business records. During the next 30 minutes the handle counts remained at 30 and 22 respectively.

Each store had 12,737 records and the same number of event effects after 90 cycles. With 900 cycles it had 19,217 of each. Task effects were 91 and 901. Cleanup kept 1 protected receipt and 1 task in every store. At shutdown all 4 runs had 0 sessions, streams and workers.

Each idle period was as long as the preceding active period. Peaks include the test process. The last 3 columns describe idle samples only. Slopes use MiB/min. The windows give no guarantee beyond the time observed.

| Stores | Idle min | Peak RSS MiB | Handles | PG connections | Samples | RSS slope | Disk slope | Goroutines peak / last |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| PG | 3 | 33.45 | 22 | 9 | 19 | -0.3634 | -0.00740 | 9 / 9 |
| SQLite + PG | 3 | 38.74 | 30 | 8 | 19 | 0.0335 | 0.00641 | 9 / 9 |
| PG | 30 | 33.95 | 22 | 9 | 181 | -0.1624 | -0.00075 | 9 / 9 |
| SQLite + PG | 30 | 39.54 | 30 | 8 | 181 | -0.2084 | 0.00003 | 42 / 9 |

<a id="new-processor"></a>

### Processor bursts and pipeline restarts

Each [standard](evidence/f3/amd64-recovery-20261226/linux/processors.json) and [extended](evidence/f3/amd64-recovery-20261226/linux/processors-extended.json) run started with the same fixed load. Minutes identify the subsequent pipeline phase. Rates are median accepted requests per second over 3 measured groups per client count. The p99 column shows the highest batch p99 for accepted calls across 9 groups. At 32 clients, each refusal among 576 measured calls had to leave no effect before a retry with the same ID. Rates exclude retries. Counts include 1 confirmed call, warm-ups, repeated cycles and successful retries. We checked matching records and receipts after restart. The final column takes the slower of 2 stops.

| Min | Profile | 1 client/s | 8 clients/s | 32 clients/s | Worst p99 ms | Refused at 32 | Receipts | Stop ms |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| 3 | Built-in | 502.33 | 833.79 | 876.66 | 83.90 | 0 | 2017 | 13.36 |
| 3 | 1 plugin | 168.22 | 382.97 | 370.11 | 44.43 | 320 | 2017 | 20.72 |
| 3 | 3 plugins | 73.48 | 237.85 | 231.72 | 93.53 | 313 | 2785 | 42.68 |
| 30 | Built-in | 548.04 | 870.89 | 971.26 | 45.05 | 0 | 2017 | 7.67 |
| 30 | 1 plugin | 155.93 | 409.16 | 374.08 | 64.99 | 326 | 2017 | 22.14 |
| 30 | 3 plugins | 61.68 | 222.56 | 225.67 | 98.19 | 345 | 9697 | 45.94 |

In the 3-plugin pipeline every reactivation was followed by 64 accepted writes at 8 clients. Arrows compare median activation time in [`86c8014`](#processor) and `6d5ddb2`. The rate CV and median use the per-cycle rates. A 64-call group has a nearest-rank p99 equal to its maximum. See [other runs of the same binaries](f3-latency.md#processor-new) for variability.

| Cycles | Generations | Median activation ms | Max activation ms | Median/s | Rate CV % | Worst p99 ms | Cycles ≥100 ms |
| --- | --- | --- | --- | --- | --- | --- | --- |
| 12 | 13 | 28.58 → 16.53 | 25.25 | 213.37 | 11.22 | 79.26 | 0 |
| 120 | 121 | 17.35 → 18.95 | 41.92 | 217.04 | 9.24 | 87.12 | 0 |

Peaks cover the active and idle pipeline. Growth rates use only the idle phase, in MiB/min.

| Idle min | Samples | Peak RSS MiB | Handles | RSS slope | Disk slope |
| --- | --- | --- | --- | --- | --- |
| 3 | 19 | 133.29 | 16 | -1.6716 | 0.00000 |
| 30 | 181 | 132.17 | 16 | -1.0429 | 0.00000 |

<a id="new-recovery"></a>

### Offline recovery and rollback

For both primary databases the [native checks](evidence/f3/amd64-recovery-20261226/linux/f3.json) verified the independent backup digest, publication and three Web releases. An isolated deployment advanced to revision 2. Before admitting traffic there, the original deployment reopened at revision 1. The upgraded copy rejected old commands, incompatible binaries and verification as an unused deployment after its first use. Task authorization was required again.

With an incomplete HTTP request and an unfinished control frame, SIGTERM shutdown took 27 ms. After restart, replay advanced revision 1 to 2 and left exactly one task effect. Follow the [recovery guide](f3-recovery.md) when a request or command outcome is unknown.

### Recover a lost publication and reconcile a second restore

In the [CLI drill](evidence/f3/amd64-recovery-20261226/diagnostics/cli-output-loss.json) the old Host, new Host and recovery executable matched the F3 report. The test driver closed the read end of the output pipe and required `SIGPIPE` on 24 publications. The 6 upgrade and rollback paths each used 2 backups and 2 restores. Only a separately held pin and `verify`, or `check-restore` on the original, unused target could establish the result. We checked 12 release manifests. A wrong operation, missing service or used target failed the check.

After the second restore, 2 historical receipts still matched the original intent, the record was at revision 2 and both old windows refused a new write. Each path preserved 2 event effects and 1 local task effect. Redis still required a fact review and explicit takeover. Replaying the same operation returned revision 1. Rolling back before new business traffic left the original record at revision 1.

The separate [external reconciliation test](evidence/f3/amd64-recovery-20261226/diagnostics/p9-joint.json) used a race-enabled test executable built from the same sources with an overlay on the test driver. Both main stores ran twice. We interrupted a fresh target after each of 6 steps, giving 24 cuts. We checked ownership rotation, each SQL commit, fact publication, and both sides of publishing the bootstrap file independently. A nonpublished target could not pass the publication check. A published target failed if facts were unavailable or the proof was altered. No occupied target accepted another restore.

In the 4 second restores, the first reconciliation proof was refused. Independent readback retained 2 settlements for unknown attempts, with no further claim or settlement. The external test process recorded exactly 2 send attempts per path. Both SQL results remained available. Each copy had 2 event effects and 1 task effect, with no unknown item left pending. Only disposable test services were involved.

A [65,536-byte file limit](evidence/f3/amd64-recovery-20261226/diagnostics/linux-file-limit.json) interrupted backup and restore. Both returned `RESOURCE_EXHAUSTED` with `recovery.storage-limit`. The partial bundle lacked a valid manifest and the partial restore failed startup. A retry at the occupied target returned `CONFLICT`. In the [Redis diagnostic check](evidence/f3/amd64-recovery-20261226/diagnostics/redis-output.json), an unavailable fact service produced one `NOT_READY` error with reason `recovery.restored-facts` on each main store. Neither it nor a cache outage exposed the test endpoint. Each display fell back to authoritative SQL with no cache diagnostic on stderr.

### Resolve a lost or delayed commit

Each of 2 [PostgreSQL restart runs](evidence/f3/amd64-recovery-20261226/diagnostics/linux-cluster.json) used 8 interruption points and 9 separate transport faults. In the latter, [the test](../internal/workspace/recovery_cluster_linux_test.go) withheld an outgoing commit, lost the reply, or waited until after the recovery call returned to deliver the commit. All 18 calls returned `COMMIT_UNKNOWN` with `retry=reconcile`. None published a workspace. Each run verified the source and restored to a fresh target.

The table shows committed targets found by independent checks. For delayed delivery we checked the pending state first and checked again after delivery. Both runs gave the same results. Seeing an empty target immediately after a timeout cannot justify reuse.

| Interrupted commit | Request lost | Reply lost | After late delivery |
| --- | --- | --- | --- |
| Extra SQL | None | Extra | Extra |
| Primary SQL | Extra | Both SQL stores | Both SQL stores |
| Redis facts | Both SQL stores | SQL and facts | SQL and facts |

### What survived each simulated power cut

An [attempt at `e40f2b5`](evidence/f3/amd64-recovery-20261226/diagnostics/e40f2b5-control-failure.json) stopped at `pg-stage/extra`. The test disk had no volatile changes. A single repeat passed, with no explanation for the first failure. The old link between the direct control write and the serial signal allowed another flush. The [test disk](../tests/f3/media_disk.py) now acknowledges the control block and immediately stops servicing requests. This preserves earlier flushes and discards later queued requests. The [regression test](../tests/f3/media_disk_test.py) queues the same flush on both devices. We could reproduce the race in isolation. The original log lacked the final command sequence.

In the [64 MiB image](evidence/f3/amd64-recovery-20261226/diagnostics/linux-media.json), 41 boots covered 11 hard cuts, 4 full filesystems and 5 device write refusals. Every reboot checked the source and a fresh restore. The acknowledged Redis update survived on the source at revision 2. A fresh restore returned revision 1. The truncated AOF copy could not start. The [separate CLI file limit](evidence/f3/amd64-recovery-20261226/diagnostics/linux-file-limit.json) exercised failure before publication for both backup and restore.

The [384 MiB PostgreSQL and Redis image](evidence/f3/amd64-recovery-20261226/diagnostics/linux-postgres-media.json) used 23 boots. All 11 cases replayed WAL. At 7 hard cuts, partial commits and staged facts matched the selected boundary. Four write refusals exercised both databases. The two session checks failed with `NOT_READY` and the two commits with `COMMIT_UNKNOWN`. None of the 4 targets was published. All 18 hard cuts across the two images matched the write and flush counts at the control. Each inspection read the original 4 KiB. These results apply to the tested virtual device.

<a id="new-windows"></a>

### Windows remains pending

GitHub Actions reported an account restriction before starting either Windows Server 2022 job at `6d5ddb2`. [Processor run 51900635692](https://github.com/molicherry/Fons/actions/runs/51900635692) and [workspace run 51900635517](https://github.com/molicherry/Fons/actions/runs/51900635517) recorded [zero steps](evidence/f3/amd64-recovery-20261226/diagnostics/windows-unstarted.json). [Both jobs for `636c960`](evidence/f3/amd64-recovery-20261226/diagnostics/636c960-windows-unstarted.json) and [both for `e40f2b5`](evidence/f3/amd64-recovery-20261226/diagnostics/e40f2b5-windows-unstarted.json) also stopped before the first step, as did [`c75ee01`](evidence/f3/amd64-recovery-20261226/diagnostics/c75ee01-windows-unstarted.json). The [earlier native run](#windows) applies only to `1478e69`.

The [Windows amd64 cross-build](evidence/f3/amd64-recovery-20261226/diagnostics/windows-cross.json) used Go 1.26.0 with `CGO_ENABLED=1`. It passed vet, built 7 PE executables and compiled tests for 24 packages plus 2 Web-only suites. The default and processor binaries were identical to the earlier Windows executables. The other 5 changed. No Windows code ran here.

When CI is available, run both jobs on the measured commit and check the exact outputs and dependency locks. Windows service shutdown, ACLs, locks, Web-only execution, recovery and load still require native results. ARM64 remains deferred. Virtual media failures do not cover physical power loss or a production controller.

<a id="results"></a>

## 2026-12-25 results

The [index](evidence/f3/amd64-stability-20261225/index.json) records `86c8014` on Linux amd64. [Windows Server 2022](#windows) did not start for this version. The combined verdict is `incomplete`. ARM64 remains deferred. All timings below use Go 1.26.0 with 4 logical processors available to Go. PostgreSQL 17.12 retained synchronous commits, Redis 8.0.2 used separate cache and fact instances, and SQLite used version 3.54.1.

The default Linux executable and its 151-package dependency list stayed identical. Across 7,200 [lifecycle writes](#cycles) per profile, PostgreSQL p99 fell from 193.99 to 34.95 ms. With SQLite control it fell from 181.35 to 32.44 ms. Across 120 [processor cycles](#processor), median reactivation fell from 1,851.88 to 17.35 ms. The [recovery tests](#recovery) verified 31 fault scenarios across two virtual disk images and separate PostgreSQL restarts.

Across [three standalone builds](f3-latency.md#three), comparing the first and last, all 4 data profiles had higher median throughput and lower rate variation at 32 clients. Batches with p99 of at least 100 ms fell from 144 to 10 out of 144. At 8 clients PostgreSQL Web still spiked and both [extended HTTP comparisons](f3-latency.md#series) saw greater variability. Keep separate the p99 of all lifecycle requests, the worst p99 across short batches and the time a particular request spent in one stage.

Run the following commands from the checkout containing this report. The clone must have the full history. Use Python 3.12. The [reviewer](../scripts/review-f3.py) verifies the file inventory, source inputs, native Linux gates and selected diagnostics. The [standalone checks](f3-latency.md#three) also verify the three-build and preparation measurements. Review confirms internal consistency. Runner identity and the conditions of a fresh deployment still require independent verification.

```bash
set -euo pipefail
evidence="$PWD/docs/evidence/f3/amd64-stability-20261225"
review_dir="$(mktemp -d)"
git clone --quiet --no-hardlinks . "$review_dir/fons"
cd "$review_dir/fons"
git switch --detach 86c8014b23c6a724250dd47fe3d8431b5db99bc4
python3 -B scripts/review-f3.py --test-rejections --linux-diagnostics "$evidence"
```

### Linux amd64 regression checks

[F1](evidence/f3/amd64-stability-20261225/linux/f1.json) passed 306 tests. The [default Host](evidence/f3/amd64-stability-20261225/linux/f1-metrics.json) wrote 1,297.47 records/s with p95 of 11.26 ms, p99 of 14.17 ms and no errors. In 7 more runs of the original Go client the median p99 was 8.154 ms and median rate was 1,658.77/s. The p99 range was 6.775 to 9.943 ms. Peak RSS stayed at or below 18,500 KiB. The earlier spikes are retained in the [SQLite analysis](f3-latency.md#default).

[F2a](evidence/f3/amd64-stability-20261225/linux/f2a.json) passed 443 tests. The default executable still matched the [prior build](evidence/f3/amd64-20261224/linux/f2a.json) in bytes and dependencies, at 8,122,633 bytes and 151 packages. The optional processor build grew by 8,192 bytes to 11,129,097 bytes with the same 191 packages. The `processor/v1` pins, guest, memory image, Web SDK lock and load budgets stayed fixed. Across 3 runs each of the built-in, single and pipeline profiles, all 210 commands per run matched their receipts. The worst batch p99 values were 89.83, 65.96 and 63.91 ms respectively.

[F2](evidence/f3/amd64-stability-20261225/linux/f2.json) passed 167 unit checks, 8 browser checks and 4 SDK tests. [F3](evidence/f3/amd64-stability-20261225/linux/f3.json) passed 284 maintenance and 4 CLI checks. Counts include subtests. With the separately measured `TestNativeSmoke` and `TestNativeLifecycle` excluded, the [combined race run](evidence/f3/amd64-stability-20261225/diagnostics/linux-combined-race.json) passed 845 tests across 24 packages with no skips. The [notice inventory](evidence/f3/amd64-stability-20261225/notices-index.json) matched all 41 original files across 16 Go profiles and 3 Web projects.

On both control stores, the independent backup pin, publication check, isolated revision 2 and rollback to revision 1 all passed. The upgraded copy rejected new writes with expired command windows. The previous binary refused the upgraded copy. Publication checks failed after first use, and task grants needed renewal. With both incomplete HTTP and control requests, SIGTERM took 9 ms. After restart and replay the revision advanced from 1 to 2 with 1 task effect.

We ran 3 backpressure rounds per layer. The source reached 16 active and 32 waiting requests. The Host reached 64 active and 64 waiting. In every round, cancellation freed half the waiting slots, refill succeeded and nothing remained. The longest measured reclamation was 329 µs.

<a id="faults"></a>

### Failure and recovery checks by area

These examples link to 24 tests in the [Linux race results](evidence/f3/amd64-stability-20261225/diagnostics/linux-combined-race.json) for `86c8014`. They locate checks for each [acceptance area](acceptance-spec.md). A row covers the behavior named in its links. The native Windows checks and the rest of the release matrix remain separate.

| Area | First check | Related check |
| --- | --- | --- |
| A01 | [PostgreSQL takeover waits for an admitted writer](../internal/storage/postgres/store_test.go#L162) | [Lost handover reply and the committed term on restart](../internal/storage/postgres/store_test.go#L332) |
| A02 | [Partial startup cleans each registered resource once](../internal/lifecycle/manager_test.go#L141) | [Stop timeout preserves a provider that is still in use](../internal/lifecycle/manager_test.go#L211) |
| A03 | [Crash before the record and receipt commit](../tests/f1/crash_test.go#L84) | [Rollback versus lost confirmation after commit](../internal/core/engine_test.go#L389) |
| A04 | [Revocation covers query, replay and commit](../internal/core/engine_test.go#L329) | [Reactivation rechecks release and authority](../internal/plugin/reactivate_test.go#L14) |
| A05 | [Unknown control outcome blocks admission](../internal/plugin/manager_test.go#L329) | [A changed binding invalidates the old plan](../internal/core/engine_test.go#L292) |
| A06 | [Disable while a guest query is running](../internal/plugin/wasm/image_test.go#L117) | [Check which compiled image can be reused](../internal/plugin/wasm/image_test.go#L26) |
| A07 | [Interrupt processor publication, staging and registration](../internal/plugin/crash_test.go#L65) | [Verify the Web artifact inventory at recovery](../internal/workspace/recovery_web_test.go#L88) |
| A08 | [Release subscriptions after timeout, revocation or a lost read](../internal/modules/webapi/hub_test.go#L115) | [Browser checks across Web and both control stores](../tests/f2/native_test.go#L78) |
| A09 | [Redis facts survive a lost reply and restart](../internal/storage/redis/facts_test.go#L54) | [Reject a stale writer after source handover](../internal/storage/postgres/store_test.go#L266) |
| A10 | [Crash between event delivery and confirmation](../internal/modules/events/handoff_test.go#L141) | [Resolve interrupted tasks under local, lookup and manual policies](../internal/modules/tasks/queue_test.go#L242) |
| A11 | [Interrupt backup and restore on both sides of publication](../internal/workspace/recovery_faults_test.go#L231) | [Match pending external effects against independent receipts](../internal/workspace/recovery_external_test.go#L77) |
| A12 | [Keep the instance lock through shutdown](../internal/workspace/stop_test.go#L103) | [Send SIGTERM with incomplete control and HTTP requests](../tests/f3/signal_linux_test.go#L24) |

### Linux standalone load

The [earlier F2 run](evidence/f3/amd64-20261224/linux/f2.json) and [new F2 run](evidence/f3/amd64-stability-20261225/linux/f2.json) ran at different times. Each profile committed 2,016 writes and shut down with 0 remaining workers. At each concurrency the table compares median throughput and the worst batch p99 across 3 batches. With 32 clients all 5 profiles saw higher median throughput and lower peak p99. With 8 clients both PostgreSQL profiles and Web alone saw a higher peak. See the [alternating runs](f3-latency.md#standalone) for the spread across more processes.

| F2 profile | Writes/s at 8 | p99 ms at 8 | Writes/s at 32 | p99 ms at 32 | New peak RSS MiB |
| --- | --- | --- | --- | --- | --- |
| `postgres-local` | 200.49 → 478.35 | 124.38 → 255.29 | 344.16 → 513.13 | 217.60 → 77.21 | 22.0 |
| `postgres-web` | 221.31 → 464.13 | 124.84 → 161.72 | 206.65 → 488.00 | 424.07 → 135.81 | 26.3 |
| `sqlite-local` | 133.40 → 540.99 | 366.73 → 26.64 | 133.76 → 509.70 | 751.02 → 247.55 | 26.8 |
| `sqlite-web` | 323.33 → 555.30 | 135.46 → 22.50 | 371.97 → 535.35 | 297.76 → 155.49 | 31.8 |
| `web` | 664.22 → 842.06 | 24.68 → 91.46 | 664.85 → 857.75 | 241.51 → 56.79 | 26.6 |

<a id="cycles"></a>

### Native Linux workspace traffic

Both native versions used the same [budgets](../tests/f3/budget.json). Arrows compare [the previous run](evidence/f3/amd64-20261224/linux/f3.json) and [its extended phase](evidence/f3/amd64-20261224/linux/f3-extended.json) on `b9aefc4` with [the new run](evidence/f3/amd64-stability-20261225/linux/f3.json) and [its extended phase](evidence/f3/amd64-stability-20261225/linux/f3-extended.json) on `86c8014`. These measurements were taken at different times. They include all workspace changes and the ambient workload. See the separate alternated trials for comparisons with closer timing.

PG uses PostgreSQL for both stores. SQLite + PG uses SQLite for control and PostgreSQL for writes. The first table covers the fixed load before lifecycle traffic. It shows the final event drain, the highest p95 and p99 of the 9 measured batches and the median rate at each concurrency across 3 batches. Drain starts after the load finishes. It excludes any events delivered during the load.

| SQL | Cycles | Drain s | Worst p95 ms | Worst p99 ms | Writes/s at 8 | Writes/s at 32 |
| --- | --- | --- | --- | --- | --- | --- |
| PG | 90 | 49.04 → 24.76 | 174.40 → 110.33 | 241.23 → 113.07 | 308.89 → 454.02 | 289.67 → 476.86 |
| SQLite + PG | 90 | 14.76 → 12.72 | 170.46 → 126.58 | 229.18 → 129.44 | 346.05 → 596.80 | 354.99 → 591.14 |
| PG | 900 | 68.36 → 20.47 | 234.26 → 65.29 | 296.66 → 75.97 | 209.09 → 558.83 | 232.35 → 539.73 |
| SQLite + PG | 900 | 19.09 → 10.61 | 150.87 → 48.73 | 186.88 → 56.63 | 345.82 → 672.43 | 378.19 → 742.13 |

Next, every 2 seconds a cycle sends 8 HTTP writes alongside session, editor, task and retention work. These nearest-rank percentiles pool all individual requests for one profile. The gate still checks every group of 8 separately. Each active period is followed by an idle period of equal length.

| SQL | Cycles | Writes | p50 ms | p95 ms | p99 ms | Max ms | Over 100 ms |
| --- | --- | --- | --- | --- | --- | --- | --- |
| PG | 90 | 720 | 34.29 → 18.19 | 71.64 → 37.80 | 110.13 → 57.67 | 156.85 → 73.91 | 12 → 0 |
| SQLite + PG | 90 | 720 | 41.96 → 15.37 | 106.52 → 28.33 | 152.67 → 44.34 | 196.19 → 51.53 | 46 → 0 |
| PG | 900 | 7200 | 44.24 → 16.07 | 112.56 → 27.04 | 193.99 → 34.95 | 756.31 → 95.59 | 520 → 0 |
| SQLite + PG | 900 | 7200 | 33.88 → 11.89 | 105.95 → 22.00 | 181.35 → 32.44 | 442.07 → 228.79 | 426 → 8 |

Each long run contains 900 groups of 8. A group exceeds the threshold if at least one write exceeds it. The longest run counts consecutive groups with a write over 100 ms. Request p99.9 selects rank 7,193 of 7,200, so a single group can dominate that statistic. The p99 of group maxima uses rank 891 of 900.

| SQL | Request p99.9 ms | p99 of group maxima ms | Groups over 100 ms | All 8 over 100 ms | Longest run | Groups over 200 ms |
| --- | --- | --- | --- | --- | --- | --- |
| PG | 497.445 → 58.891 | 233.665 → 43.179 | 127 → 0 | 20 → 0 | 5 → 0 | 15 → 0 |
| SQLite + PG | 274.446 → 196.674 | 229.093 → 37.451 | 125 → 1 | 9 → 1 | 7 → 1 | 19 → 1 |

All 8 mixed-profile writes over 100 ms occurred together in cycle 757, ranging from 196.674 to 228.786 ms. No PG cycle exceeded 95.589 ms. The lifecycle reports retain each cycle's 8 request times. The native tests do not record where each operation waited. For separate measurements see [burst timings](f3-latency.md#overlap) and [throughput variation](f3-latency.md#variance).

The resource table reports peaks observed during the active and idle phases. Each 900-cycle run retired 900 tasks and retained all 19,217 business records with 1 event, 1 live receipt and 1 task after cleanup. At shutdown, workers, streams and sessions all reached 0. A fresh backup and independent verification then checked the event floor, effects, releases and retained records.

| SQL | Cycles | Retired events | Cleanup ms | Peak RSS MiB | Max handles | Max goroutines | PG connections per DB | Stop ms |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| PG | 90 | 12,736 | 4424 | 33.1 | 22 | 9 | 9 | 17 |
| SQLite + PG | 90 | 12,736 | 2672 | 39.0 | 30 | 11 | 8 | 15 |
| PG | 900 | 19,216 | 5107 | 33.2 | 22 | 9 | 9 | 9 |
| SQLite + PG | 900 | 19,216 | 4397 | 39.6 | 30 | 44 | 8 | 35 |

Both 30-minute idle periods had 181 samples. The resident memory slopes were −0.178 MiB/min for PG and −0.145 MiB/min for the mixed profile. The respective disk slopes were −0.00058 and +0.00004 MiB/min. Handles stayed at 22 and 30. A mixed-profile sample at 890 seconds had 44 goroutines, with 9 in the samples immediately before and after it. Both profiles finished idle with 9. These windows do not establish indefinite resource bounds.

<a id="processor"></a>

### Native processor workloads

The [short](evidence/f3/amd64-stability-20261225/linux/processors.json) and [extended](evidence/f3/amd64-stability-20261225/linux/processors-extended.json) runs start with the same fixed load. The duration in the first column identifies the subsequent pipeline phase. Each rate is the median accepted per second across 3 measured batches of 192 requests. The worst p99 covers accepted requests across all 9 batches. During bursts of 32 clients, the driver checked that refused operations had no effects before retrying each once with the same ID. Retries are excluded from throughput. Between stops the driver restarted the Host and verified records and receipts.

| Active min | Profile | 1 client/s | 8 clients/s | 32 clients/s | Retried at 32 | Worst p99 ms | Max stop ms |
| --- | --- | --- | --- | --- | --- | --- | --- |
| 3 | `builtin` | 498.79 | 871.61 | 945.60 | 0 | 35.30 | 12.89 |
| 3 | `single` | 139.79 | 337.35 | 334.91 | 330 | 46.03 | 23.72 |
| 3 | `pipeline` | 55.60 | 196.51 | 192.26 | 351 | 87.75 | 41.11 |
| 30 | `builtin` | 687.28 | 991.62 | 1048.49 | 0 | 36.65 | 13.15 |
| 30 | `single` | 163.61 | 378.56 | 412.45 | 312 | 44.71 | 20.58 |
| 30 | `pipeline` | 81.22 | 238.75 | 237.14 | 361 | 63.99 | 39.84 |

All measured refusals in the 32-client groups were `plugin.resource-limit`, with 0 unexpected errors. The single and pipeline profiles accepted each retry. The separate lifecycle bursts below had no refusals.

Every 15 seconds the pipeline disables one provider, checks rejection and reactivates it. Then 8 clients issue 64 writes. All generations after reactivation were distinct. Each active interval was followed by equal idle time. Arrows compare [earlier short](evidence/f3/amd64-20261224/linux/processors.json) and [earlier extended](evidence/f3/amd64-20261224/linux/processors-extended.json) results with this candidate. Rates and p99 cover the writes after each reactivation. The [controlled comparison](f3-latency.md#processor) separately measures the CPU cost of reactivation.

| Cycles | Generations | Receipts | Median activation ms | Max activation ms | Median accepted/s | Rate CV % | Worst burst p99 ms | New peak RSS MiB |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| 12 | 13 | 2,785 | 1678.88 → 28.58 | 2285.30 → 92.19 | 142.56 → 192.89 | 17.66 → 9.06 | 165.48 → 84.45 | 131.7 |
| 120 | 121 | 9,697 | 1851.88 → 17.35 | 2595.03 → 132.58 | 134.46 → 220.43 | 19.48 → 9.45 | 321.74 → 102.27 | 131.8 |

In the 30-minute idle period, all 181 samples had 16 handles and 63,566,548 bytes on disk. Resident memory went from 126.48 to 88.10 MiB. After replay and restart the count remained 19,697 records and 9,697 matching receipts. The optional Host retains at most 1 idle compiled image within the existing 9 slots. Every invocation still starts a fresh guest. Dropping the final active provider or restarting can require compilation again.

<a id="recovery"></a>

### Interrupted maintenance

The [cluster test](evidence/f3/amd64-stability-20261225/diagnostics/linux-cluster.json) restarted PostgreSQL 17.12 at 8 points, twice under the race detector. After the staged loads the two SQL targets were empty. Interruption after the additional commit left only that database populated. After both commits a new connection could verify both receipts. Interrupted verification blocked publication. Loss of the final reply was reconciled against the files and services. The [first driver attempt](evidence/f3/amd64-stability-20261225/diagnostics/cluster-driver-failure.json) started the RDB checker through a resolved symlink. The fixed driver preserves the server name.

The [isolated disk](evidence/f3/amd64-stability-20261225/diagnostics/linux-media.json) completed 41 boots for the initial image and 20 fault scenarios. Each of the 11 abrupt stops lost its unsynchronized control write. 4 full filesystems and 5 device refusals covered snapshots, Web artifacts, publication and Redis. Each reboot checked both the source and a fresh recovery. After a confirmed Redis write the source held revision 2 and the backup restored revision 1. A truncated AOF copy could not start. The [per-file check](evidence/f3/amd64-stability-20261225/diagnostics/linux-file-limit.json) separately limited two CLI processes to 65,536 bytes per file. Neither failed operation published its final marker. Both returned `RESOURCE_EXHAUSTED` with `recovery.storage-limit`.

The [PostgreSQL and Redis image](evidence/f3/amd64-stability-20261225/diagnostics/linux-postgres-media.json) added 23 boots. All 7 abrupt stops lost the unsynchronized control write. During the [earlier attempt](evidence/f3/amd64-stability-20261225/diagnostics/4e21ea0-guest-failure.json) the WAL writer failed while the check still expected `COMMIT_UNKNOWN`. No stage trace or reboot result was available for the rejected case. In the corrected test each of the 2 databases faced independent failures on both sides of its final session check. The two preflight failures returned `NOT_READY` with `recovery.sql-session`. The 2 commit attempts returned `COMMIT_UNKNOWN` with `workspace.commit`. All 4 recorded real I/O errors and remained unpublished.

Both failure modes on the additional database left both SQL targets empty. Both failures on the primary left just the additional database committed. All 11 reboots replayed WAL, checked both databases before application startup and restored to fresh stores. Across both images the 5 populated fact targets matched the original receipt and the new ownership. Only complete publication could reconcile a lost reply. The [first fixture](evidence/f3/amd64-stability-20261225/diagnostics/postgres-seed-failure.json) exited before preparing data because the image omitted PostgreSQL’s module directory. The corrected image includes the empty directory. The additional database reproduced both outcomes in the separate [preflight](evidence/f3/amd64-stability-20261225/diagnostics/postgres-repeat-check.json) and [commit](evidence/f3/amd64-stability-20261225/diagnostics/postgres-repeat-commit.json) checks. These single-case runs are excluded from the boot totals.

Keep the writers isolated until verification finishes. A receipt created by `-pin-out` can survive an interrupted backup before its manifest exists. Always verify the set against the independent pin. For a lost restore reply use `check-restore` before the first start. If only some services committed, preserve those targets for inspection and recover to a new set. Follow the [cutover and rollback steps](f3-recovery.md).

The 64 guest boots model one volatile virtual device with explicit write barriers. They do not establish behavior under physical power loss, replica failover or independent external writes. The ARM64 work remains deferred.

### Lost command output during two successive restores

In a separate [Linux command-line drill](evidence/f3/amd64-stability-20261225/diagnostics/cli-output-loss.json), the reader of the standard output pipe was closed before each backup and restore. The 3 executables matched their native digests. Both SQL configurations included a PostgreSQL business database, 3 Web releases and independent Redis services. Each ran 3 times. All 12 backup commands and 12 restore commands terminated on `SIGPIPE`. The 12 exported pins were distinct. We checked each manifest and verified each backup using its separate pin. Before activating a restored copy, we checked the original operation twice. A different operation, missing services or a used target failed verification.

After the first recovery a single isolated write advanced revision 1 to 2. We backed up that copy and restored to a third set of services. Both stored results could be read and replayed. Writes with previously unused operation IDs from either prior window were rejected. We measured 2 event effects, 1 local task effect and fact revision 1. The old installation was still usable at revision 1. These tests kept client traffic off the isolated copies.

Reproduce on a private Linux amd64 checkout at `86c8014`. Use the [same fixtures and flags](../scripts/verify-f3.py) and [upgrade driver](../tests/f3/upgrade_test.go). Review `edits_without_key_setup`. For the one omitted line use the same child-only key handling as [the original helper](../tests/f3/process_test.go). Compare the test overlay digest before running `TestNativeUpgrade`. Only test programs receive overlays.

### Interruptions while confirming external effects

The [joint drill](evidence/f3/amd64-stability-20261225/diagnostics/p9-joint.json) combines the [external receipt test](../internal/workspace/recovery_external_test.go) with the [process exit points](../internal/workspace/recovery_faults_test.go). The test target persisted a lookup-policy request before dropping the reply. It persisted a manual-policy request before exiting with code 86. We counted calls before either effect. Both SQL profiles ran twice under the race detector with an additional PostgreSQL source, Redis facts, cache and events. Each rejected a missing export and 10 invalid exports. Each tried 6 new, isolated targets with independently supplied receipts. The recovery subprocess exited with code 84 at the indicated point.

| Last step reached | Extra committed | Primary committed | Settlements | Redis fact receipt | Published |
| --- | --- | --- | --- | --- | --- |
| `rotated` | 0 | 0 | 0 | 0 | 0 |
| `commit/extra` | 1 | 0 | 0 | 0 | 0 |
| `commit/primary` | 1 | 1 | 2 | 0 | 0 |
| `facts` | 1 | 1 | 2 | 1 | 0 |
| `before-bootstrap` | 1 | 1 | 2 | 1 | 0 |
| `bootstrap-published` | 1 | 1 | 2 | 1 | 1 |

A 1 means the check succeeded on all 4 instances of that stop point. We opened separate SQL connections before activating any copy and checked the SQLite image and sidecars on a private copy. Before primary commit SQLite retained the original snapshot and owner with 0 confirmations. The PostgreSQL primary had no application tables. After primary commit both confirmations matched the original keys, digests and receipt references. The attempts remained unknown while the tasks were marked successful. The Redis check used the new SQL owner to verify the stored receipt.

None of the 24 targets allowed restoring in place again. Only the 4 published targets passed `check-restore`. They also passed after restarting Redis, and failed with the facts service unavailable or the export changed. A second backup restored onto fresh services with no pending effect. It rejected the old export. Each run ended with exactly 2 calls to the test target, 0 repeat claims, both original confirmations, 2 event effects, 1 local task effect and fact revision 1. Real operators must still check the provider's records and stop all senders.

For a repeat, review the test substitutions in `edits` on the same checkout. Format the edited file with `gofmt` and compare `overlay_sha256`. Build the workspace test with `-race -trimpath -buildvcs=false -tags fons_web,fons_data,fons_recovery` and the temporary Go overlay. Use a matching `FONS_F3_HOST` and disposable test services. Run `TestRecoveryExternal` from `internal/workspace`.

During all 4 interruptions of the facts service, the test process produced a [Redis driver warning](evidence/f3/amd64-stability-20261225/diagnostics/p9-connection-output.json) containing the socket path outside the structured error. We retained only the counts. See the [follow-up on diagnostic output](notes/implemented/architecture/2026-12-24-offline-storage-errors.md).

### Redis connection errors during verification

In the [unmodified commands](evidence/f3/amd64-stability-20261225/diagnostics/redis-output-original.json) on both SQL profiles, a deliberately missing facts service produced two stderr lines. Only the second line contained the expected `NOT_READY` and `recovery.restored-facts`. The optional cache fallback returned the correct SQL record and printed one warning. In each case the driver printed a private socket marker. The reports contain only counts, marker checks and public error fields.

A [private trial](evidence/f3/amd64-stability-20261225/diagnostics/redis-output-trial.json) installed a silent driver logger once before the first client. Both profiles produced one valid JSON error on the facts path and no warning on the cache path. The reports identify the binaries and test overlays by SHA-256. The trial used modified programs. The native results above still refer to `86c8014`.

<a id="redial"></a>

### Reopening the optional cache

In the [Linux tests](evidence/f3/amd64-stability-20261225/diagnostics/cache-reconnect.json), a temporary socket link initially reached a disposable cache. The test switched the link to an empty, isolated Redis facts service. One case stopped the first server and the other pinned a pool connection to force a second connection. The original `86c8014` adapter allowed the lookup, called the loader once and created 1 cache key in the wrong service in each case. A separate client counted the keys. Neither service held user data.

The trial checked the role, memory policy, persistence and absence of a facts dataset on each physical connection. All 4 redirections over 2 runs were blocked before loading. The facts databases remained empty and the cache rebuilt at the correct endpoint. This check assumes stable administration on open connections. Changing a running server’s policy or promoting a replica still requires maintenance.

A second test confirmed `CLIENT PAUSE 2000 ALL` on an already warm cache. After one failed display lookup, the trial waited 1 second before probing the same generation on another display. SQL reads continued and the record advanced to revision 2. The original control made all 4 reads wait. The initial test checked the delay only after receiving the control reply to `CLIENT UNPAUSE` and failed on both builds. Check it during the pause. Keep the wait for the control reply separate. The corrected trial ran in both orders with race detection.

| Display test | First lookup, 4 samples (ms) | Next 12, median (ms) | Next 12, range (ms) | Control reply (ms) |
| --- | --- | --- | --- | --- |
| `86c8014` | 202.916–204.130 | 204.639 | 203.102–274.718 | 625.840–791.866 |
| Connection checks and retry delay | 202.892–204.545 | 1.713 | 1.127–3.543 | 1,522.397–1,616.904 |

Both versions used a 200 ms cache timeout. Each display during the pause returned SQL data with zero advertised staleness. The patched build again served cache hits after recovery. These checks use the local display path. The HTTP and command-write measurements are separate.

To reproduce this experiment on a disposable Linux amd64 host, review the [source differences](evidence/f3/amd64-stability-20261225/diagnostics/cache-reconnect-plan.json) and check the Go files against the recorded overlay hashes. Apply only to a temporary copy of `86c8014`. Follow the order in the report with its test command, `GOMAXPROCS=4` and the same isolated service variables as in F2. The first two runs retain the former timing error. No production Redis address is used.

<a id="lookup"></a>

### Timing display lookups while Redis is paused

The [lookup experiment](evidence/f3/amd64-stability-20261225/diagnostics/cache-lookup.json) uses the preceding [connection trial](evidence/f3/amd64-stability-20261225/diagnostics/cache-reconnect-plan.json) as its control. Both variants check each connection and suppress repeated display probes for 1 second after a failed lookup. They differ only in the time allowed for an established pool lookup. The 25 ms variant puts a child context around `Get`. The original context still covers authorization, SQL fallback and refills. Each run used a fresh process without race instrumentation. The order in ms was 200, 25, 25, 200, 25, 200, 200, 25.

Each row pools 1,024 reads of a warm record over 4 processes. In each process, 256 reads ran in waves at a fixed concurrency. The rate divides the number of reads by the sum of the wave times, from release to last completion. The table gives the median of the 4 rates and their population CV. Client times exclude result validation.

| Store | Clients | Budget (ms) | Hits | p50 (ms) | p99 (ms) | Max (ms) | Median/s | CV (%) |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| SQLite | 1 | 200 | 1024 | 0.104 | 0.399 | 1.175 | 7835.9 | 5.21 |
| SQLite | 1 | 25 | 1024 | 0.112 | 0.538 | 3.230 | 8009.9 | 21.86 |
| SQLite | 8 | 200 | 1024 | 0.222 | 1.461 | 4.326 | 14891.5 | 14.52 |
| SQLite | 8 | 25 | 1024 | 0.250 | 2.672 | 4.191 | 14491.3 | 18.54 |
| SQLite | 32 | 200 | 1024 | 0.834 | 3.028 | 5.860 | 16255.5 | 16.79 |
| SQLite | 32 | 25 | 1024 | 0.746 | 2.796 | 4.667 | 18954.6 | 10.92 |
| PG | 1 | 200 | 1024 | 0.293 | 1.154 | 4.480 | 2875.7 | 10.38 |
| PG | 1 | 25 | 1024 | 0.255 | 1.701 | 3.552 | 3400.7 | 18.45 |
| PG | 8 | 200 | 1024 | 0.619 | 1.580 | 1.854 | 8921.1 | 13.98 |
| PG | 8 | 25 | 1024 | 0.566 | 2.070 | 2.291 | 9929.0 | 13.40 |
| PG | 32 | 200 | 1024 | 1.298 | 6.768 | 7.942 | 14538.5 | 36.67 |
| PG | 32 | 25 | 1024 | 1.127 | 2.635 | 4.079 | 15893.5 | 9.89 |

After Redis acknowledged `CLIENT PAUSE 2000 ALL`, each process ran 1 wave followed by 3 more waves. The first wave contains 4, 32 or 128 reads across the 4 runs. The later waves total 12, 96 or 384. Timing covers the entire display call, including the SQL result. Some requests can reach the pool after the first probe has failed.

| Store | Clients | Budget (ms) | First median (ms) | First max (ms) | Later median (ms) | Later max (ms) | Slowest 4 waves (ms) |
| --- | --- | --- | --- | --- | --- | --- | --- |
| SQLite | 1 | 200 | 201.180 | 201.298 | 0.171 | 0.240 | 201.964 |
| SQLite | 1 | 25 | 26.611 | 28.423 | 0.142 | 0.306 | 28.816 |
| SQLite | 8 | 200 | 202.652 | 204.418 | 0.154 | 1.307 | 209.449 |
| SQLite | 8 | 25 | 26.955 | 29.875 | 0.122 | 0.506 | 31.896 |
| SQLite | 32 | 200 | 202.467 | 208.247 | 0.181 | 2.156 | 216.484 |
| SQLite | 32 | 25 | 27.930 | 29.008 | 0.265 | 2.560 | 36.483 |
| PG | 1 | 200 | 202.093 | 224.704 | 1.044 | 5.909 | 233.080 |
| PG | 1 | 25 | 26.905 | 35.603 | 0.961 | 4.316 | 46.702 |
| PG | 8 | 200 | 212.729 | 223.277 | 1.535 | 4.590 | 232.960 |
| PG | 8 | 25 | 35.190 | 48.885 | 1.462 | 3.562 | 55.573 |
| PG | 32 | 200 | 211.242 | 220.191 | 3.452 | 9.320 | 242.674 |
| PG | 32 | 25 | 34.302 | 42.212 | 3.095 | 6.445 | 58.265 |

All paused waves returned revision 1 from SQL with zero advertised staleness. Each of the 48 cases then advanced the row to revision 2, confirmed a SQL fallback before unpausing and verified the new cached revision after the service recovered. The wait for the control reply to `CLIENT UNPAUSE` is separate. A context budget cannot bound scheduling or the latency of the rest of the call.

### A longer healthy interval

In the [follow-up](evidence/f3/amd64-stability-20261225/diagnostics/cache-lookup-long.json) each process made 4,096 healthy reads per case. Both builds included the cancellation, retry scope and initial permission changes. The initial connection uses `EXISTS`, which the cache already requires. The 2 original budgets, burst order, pause and recovery checks stayed the same. Each row shows the change from 200 to 25 ms, with 16,384 healthy observations per side. The report includes the probe source and the patches relative to the earlier connection experiment.

| Store | Clients | Hits | Healthy p99 (ms) | Median/s | CV (%) | First max (ms) | Later max (ms) |
| --- | --- | --- | --- | --- | --- | --- | --- |
| SQLite | 1 | 16384 → 16384 | 0.601 → 0.531 | 6163.7 → 7191.1 | 14.36 → 20.01 | 207.387 → 26.461 | 1.403 → 0.359 |
| SQLite | 8 | 16384 → 16384 | 2.110 → 1.921 | 17919.3 → 14381.3 | 27.00 → 17.40 | 209.079 → 27.703 | 0.696 → 1.773 |
| SQLite | 32 | 16384 → 16384 | 3.836 → 3.194 | 16509.1 → 18291.4 | 19.94 → 6.05 | 206.153 → 31.514 | 3.177 → 2.905 |
| PG | 1 | 16384 → 16384 | 1.027 → 0.767 | 3265.5 → 3341.7 | 11.23 → 7.61 | 209.153 → 27.132 | 1.064 → 0.795 |
| PG | 8 | 16384 → 16384 | 1.246 → 1.994 | 10928.5 → 9521.6 | 4.31 → 8.52 | 212.895 → 37.899 | 2.860 → 10.676 |
| PG | 32 | 16384 → 16384 | 4.085 → 5.068 | 16902.4 → 15577.9 | 15.36 → 16.90 | 224.541 → 43.462 | 8.150 → 6.839 |

### A single adapter deadline

The longer nested timeout trial saw a lower median rate on both 8-client paths. In the next 2 tests the Redis adapter set its own timeout once. Each compared a 200 ms budget with [25 ms](evidence/f3/amd64-stability-20261225/diagnostics/cache-lookup-interleaved.json) or [75 ms](evidence/f3/amd64-stability-20261225/diagnostics/cache-lookup-75.json). For each store and concurrency level, 4 processes each warmed the pool with 128 reads. Each process ran 32 batches of 512 reads on the same pool, switching the budget between batches in both orders. The first and last processes started with 200 ms. The middle 2 started with the candidate. Only the test probe could switch budgets.

Arrows show 200 ms → candidate. Each side has 32,768 reads in 64 batches. The p99 pools all reads. Rate and CV use the per-batch rates. The paired change is the median relative rate change over 64 adjacent pairs. The last 2 columns count pairs with a higher candidate rate or a lower candidate p99. Each comparison has a separate control.

| Store | Clients | Budget (ms) | Hits | p99 (ms) | Median/s | CV (%) | Paired (%) | Rate wins | p99 wins |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| SQLite | 1 | 25 | 30720 → 30532 | 0.3631 → 0.3840 | 8037.8 → 8025.9 | 12.24 → 16.36 | -1.01 | 31 | 35 |
| SQLite | 8 | 25 | 30208 → 30436 | 0.7337 → 0.7451 | 18722.2 → 18695.3 | 11.90 → 14.44 | -0.88 | 31 | 32 |
| SQLite | 32 | 25 | 32768 → 32768 | 1.7604 → 1.7335 | 22753.9 → 22572.6 | 12.66 → 10.31 | -0.59 | 28 | 31 |
| PG | 1 | 25 | 32768 → 32768 | 0.6960 → 0.6409 | 3506.2 → 3502.1 | 10.48 → 9.53 | -0.17 | 31 | 40 |
| PG | 8 | 25 | 32768 → 32768 | 1.2272 → 1.3368 | 10348.4 → 10454.2 | 10.23 → 9.53 | -1.00 | 28 | 26 |
| PG | 32 | 25 | 32768 → 32768 | 2.7178 → 2.4708 | 16568.2 → 16972.2 | 12.00 → 8.59 | 2.05 | 36 | 35 |
| SQLite | 1 | 75 | 32768 → 32768 | 0.4560 → 0.4435 | 7686.7 → 7759.8 | 17.90 → 18.62 | 1.45 | 35 | 32 |
| SQLite | 8 | 75 | 32768 → 32768 | 0.7519 → 0.7069 | 19359.8 → 19410.1 | 14.67 → 13.08 | -2.93 | 28 | 30 |
| SQLite | 32 | 75 | 32768 → 32768 | 1.9405 → 2.1591 | 21996.4 → 21405.0 | 14.97 → 14.24 | -1.37 | 26 | 25 |
| PG | 1 | 75 | 32768 → 32768 | 0.7829 → 0.7391 | 3409.8 → 3401.8 | 17.48 → 13.63 | -0.34 | 30 | 37 |
| PG | 8 | 75 | 32768 → 32768 | 1.3971 → 1.1858 | 10625.4 → 10865.7 | 12.69 → 10.44 | 2.59 | 38 | 39 |
| PG | 32 | 75 | 32768 → 32768 | 2.5833 → 2.5938 | 17800.5 → 17439.4 | 13.18 → 11.70 | -2.61 | 26 | 32 |

In the 25 ms test, two SQLite-control cases began falling back in 25 ms batches, followed by misses under both budgets. The longest calls in those batches were 61.627 and 58.993 ms. Sharing a retry deadline across batches means the 9,176 SQL reads cannot be attributed independently to each budget. All returned the expected data. With 75 and 200 ms all 393,216 reads hit. Paired rate changes ranged from −2.93% to +2.59%. Rate CV fell in 5 of 6 cases. Both 32-client cases showed a higher p99 and lower median rates at 75 ms. The evidence supports testing the fault response, with no claim of higher healthy throughput.

### Fixed budgets during a Redis pause

In the [follow-up](evidence/f3/amd64-stability-20261225/diagnostics/cache-lookup-fixed.json) each process made 512 healthy reads per case. The two builds use fixed deadlines, with no timer switch. The candidate sets 75 ms directly in the adapter. Repeat the same order, pause and recovery checks. Each row shows the change from 200 to 75 ms, with 2,048 healthy observations per side. The report includes the probe source and the patches relative to the earlier connection experiment.

| Store | Clients | Hits | Healthy p99 (ms) | Median/s | CV (%) | First max (ms) | Later max (ms) |
| --- | --- | --- | --- | --- | --- | --- | --- |
| SQLite | 1 | 2048 → 2048 | 0.588 → 0.431 | 7266.8 → 7941.5 | 14.89 → 18.48 | 216.252 → 76.652 | 1.295 → 0.465 |
| SQLite | 8 | 2048 → 2048 | 1.214 → 1.096 | 14034.6 → 16377.4 | 10.72 → 25.97 | 205.536 → 78.999 | 3.012 → 2.511 |
| SQLite | 32 | 2048 → 2048 | 2.749 → 2.366 | 19061.9 → 20782.9 | 12.32 → 11.52 | 210.367 → 79.464 | 3.667 → 4.160 |
| PG | 1 | 2048 → 2048 | 1.581 → 0.939 | 2846.9 → 3158.9 | 16.80 → 12.68 | 203.126 → 79.215 | 1.279 → 1.168 |
| PG | 8 | 2048 → 2048 | 1.291 → 1.649 | 10517.4 → 9088.0 | 10.93 → 7.76 | 223.074 → 90.036 | 3.343 → 5.989 |
| PG | 32 | 2048 → 2048 | 4.272 → 6.228 | 14269.8 → 14639.2 | 10.40 → 16.26 | 216.481 → 100.104 | 11.477 → 6.553 |

All 24,576 healthy reads hit. Each of the 48 cases reached revision 2 on SQL while Redis was paused and recovered that revision from the cache later. The slowest first-wave display call fell from 223.074 to 100.104 ms and the later maximum from 11.477 to 6.553 ms. At 75 ms the PostgreSQL-control 8-client rate dropped and both concurrent PostgreSQL p99 values rose. The candidate uses 75 ms for this optional lookup to reduce stalls while preserving room for ordinary scheduling variation. The initial connection, post-commit updates and SQL work have separate limits. The observed first-wave maximum exceeds 100 ms.

<a id="windows"></a>

### Windows evidence and limits

Windows Server 2022 completed the [processor](https://github.com/molicherry/Fons/actions/runs/51655326956) and [workspace](https://github.com/molicherry/Fons/actions/runs/51655326920) jobs on `1478e69`. The [historical index](evidence/f3/amd64-stability-20261225/diagnostics/native-1478e69/index.json) binds 12 files to that commit. A separate checkout at that revision verified the results and 3 processor pins. F1 passed 289 tests, F2a passed 430, F2 passed 131 unit and 8 browser checks, and F3 passed 257 maintenance and 3 CLI checks. PostgreSQL drained in 22.954 s. SQLite control with PostgreSQL business data took 109.617 s against a 120 s limit. SCM stop times were 150 and 25 ms.

An account restriction prevented GitHub Actions from starting the [processor](https://github.com/molicherry/Fons/actions/runs/51708860693) and [workspace](https://github.com/molicherry/Fons/actions/runs/51708860629) jobs for `86c8014`. The [job list](evidence/f3/amd64-stability-20261225/diagnostics/windows-unstarted.json) also covers `601323e`, `1573e9a`, `210a388`, `4e21ea0` and `7bfc51f`. No test steps ran. The Windows service, ACLs, shutdown, locking, recovery and timing checks are pending for the candidate.

A [Linux cross-build](evidence/f3/amd64-stability-20261225/diagnostics/windows-cross.json) used Go 1.26.0, `GOOS=windows`, `GOARCH=amd64`, `CGO_ENABLED=1` and the original build flags. It ran `go vet`, produced 7 amd64 PE binaries and compiled tests for 24 packages. The default Host and processor Host matched the previous Windows executables byte for byte. The default measured 7,785,472 bytes and 168 packages. Dependency lists matched all 5 earlier profiles that recorded them. The Web, data, full, recovery and service hashes changed. The [first cross-build](evidence/f3/amd64-stability-20261225/diagnostics/windows-cross-cgo0.json) used `CGO_ENABLED=0` and the default digest differed even though its size matched. No Windows programs ran in any cross-build.

Compared with [`7bfc51f`](evidence/f3/amd64-stability-20261225/diagnostics/7bfc51f-windows-cross.json), the default, processor and Web binaries matched byte for byte. All 7 dependency lists and executable sizes stayed the same. Digests changed for data, full, recovery and service and for 8 of 24 test executables. The current build `86c8014` still needs both native jobs.
