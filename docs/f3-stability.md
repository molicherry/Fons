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
