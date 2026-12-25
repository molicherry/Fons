# F3 amd64 latency and recovery checks

English | [简体中文](f3-stability.zh-CN.md)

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

For each database the device rejects writes in 2 separate trials. The `pg-precheck/extra` and `pg-precheck/primary` cases use a new write to the independent control table to force the server to stop before checking the reserved session. That write must be absent on reboot. The `pg-rotated` and `pg-commit/extra` device errors are armed after the respective session check succeeds. The `fons.media-postgres/v2` report binds each failure to its target, phase, public code, reason and retry policy. A stop after the additional commit and an error on the following primary commit have the same durable SQL rows but require different diagnostics.

## Check Windows compilation from Linux

For a pending Windows run use the [compile check](../tests/f3/windows_build.py) with the previous successful Windows `f2a.json`, `f2.json` and `f3.json` in one directory. Run outside any timed test. Use Go 1.26.0 on Linux amd64 and a clean checkout of the measured commit. The script targets Windows amd64 with `CGO_ENABLED=1` and verifies that no package needs a C compiler. It checks the PE headers and deletes the temporary executables. It never runs Windows code. The Server 2022 jobs are still required to verify the service, ACLs, recovery and latency.

```sh
python3 -B tests/f3/windows_build.py --reference "$PREVIOUS_WINDOWS" --out "$OUT/windows-cross.json"
```

## Isolating the PostgreSQL ownership query

Use a clean `7bfc51f` tree and a copy in which only [the PostgreSQL store](../internal/storage/postgres/store.go) comes from the candidate. Keep the lock connection, `pg_locks` predicate and timeout identical. The change prepares that one statement when capacity is positive. Verify it separately with `go test -race -count=10 -tags fons_data -run '^TestKeeperProbePlan$' ./internal/storage/postgres` in the candidate checkout with the native PostgreSQL fixture. If the statement is prepared, its server execution count must equal the number of issued probes. Capacity zero keeps direct execution.

Reuse the longer HTTP publication workload in [compare_workspace.py](../tests/f3/compare_workspace.py) with independent [clock and device observations](../tests/f3/wake.py). Run only the PostgreSQL profile, first in `previous, candidate, candidate, previous` order and then with builds exchanged. Each process must check 21,424 effects. The additional test timing starts just before sampling the counter. Record `keeper_wait` through acquisition of the permit and `keeper_io` around `QueryRow` and `Scan` together when issued. Submit both durations after releasing the permit. Retain them inside `verify` and exclude them from the sum of independent stages. The report identifies the source change and test timings. Only run code reviewed in a trusted checkout. The offline reviewer reads report values as data.
