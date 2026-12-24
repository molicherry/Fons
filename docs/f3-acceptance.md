# F3 native recovery and resource checks on amd64

English | [简体中文](f3-acceptance.zh-CN.md)

Use the [offline operator guide](f3-recovery.md) for actual maintenance. The tests below create disposable databases, services and private directories. Never point them at a deployment. The four-platform release gate, physical power interruption and the choice of a Fons distribution license remain open.

## Reproduce on Linux

Use a clean checkout with the full Git history, Go 1.26.0, Node 24 and Python 3.11 or 3.12. Prepare the [F2 native prerequisites](f2-acceptance.md#reproduction) including `FONS_TEST_PG`, `FONS_TEST_REDIS_SERVER` and `FONS_F2_BROWSER`. Use PostgreSQL 17.12, Redis 8.0.2 and Chromium 154. Reserve the machine for one suite at a time. Do not run the measured workloads with race instrumentation. Keep outputs outside the checkout.

```bash
set -euo pipefail
export GOMAXPROCS=4 GOTOOLCHAIN=local
out="$(mktemp -d)"
mkdir "$out/old"
git archive 71cac1ecdb11ae846a94fd0aa662e20a4c44b551 | tar -x -C "$out/old"
(cd "$out/old" && go build -tags fons_wasm -trimpath -buildvcs=false \
  -ldflags="-s -w" -o "$out/prior" ./cmd/fons)
npm run verify:f1 -- --out "$out/f1"
npm run verify:f2a -- --budget-runs 3 --out "$out/f2a" --previous "$out/prior" \
  --previous-pin sha256:7e8edfa9a77e5dcb77dfef6a00cf6b2105a0f5f9912cae63f9197148c799200b
npm run verify:f3:processors -- --f2a "$out/f2a" --out "$out/processors.json"
npm run verify:f2 -- --out "$out/f2"
npm run verify:f3 -- --f2 "$out/f2" --out "$out/f3"
npm run verify:licenses -- --notices "$out/notices"
```

Run each extended test on the same checkout with the corresponding successful parent and its built Web artifacts still in place. Allow over three hours for the three workload and idle pairs plus setup, cleanup and validation.

```bash
npm run verify:f3:processors -- --extended --f2a "$out/f2a" --out "$out/processors-extended.json"
npm run verify:f3 -- --extended --f2 "$out/f2" --out "$out/f3-extended"
```

## Windows Server 2022

Use the [processor workflow](../.github/workflows/f2a-processors.yml) for the native default client, a previous Windows processor build at `f6bcafa`, named pipes, two NTFS volumes and a temporary unprivileged account. The [workspace workflow](../.github/workflows/f2-workspace.yml) starts a private PostgreSQL server, runs Chrome and uses temporary services on the same Windows runner. The controller may read the public manifest. The service owns the private Web files, recovery set and restored state. Only the short phases run on Windows. Redis process testing and Linux signals run separately on Linux.

## What the measurements mean

The [workspace verifier](../scripts/verify-f3.py) rebuilds the full Host at `9b9991a` and compares it with the archived [F2 bytes](evidence/f2/amd64-20261223/index.json). Each primary engine must reject old writes and an incompatible binary after an isolated restore. The new branch must advance to revision 2. Starting the original deployment before reopening traffic must still show revision 1. The verifier checks all public manifests against [backup/v1](contracts/backup-v1.schema.json).

The [workspace budget](../tests/f3/budget.json) covers two configurations. The first uses SQLite control and PostgreSQL business data, the second uses PostgreSQL for both. Linux adds separate Redis processes for cache and facts. The initial 10,000 writes use the HTTP path. Each timed round follows 32 warmups with 192 requests. Concurrency 1, 8 and 32 each run three times. The driver and Host share a native Go test process. Resident memory and handles include the driver. Disk includes the workspace, Redis directories and database sizes. Cluster-wide WAL is excluded.

After draining the initial events, every two seconds the test opens a session, writes eight records, disables and reactivates the editor, runs artifact collection and submits a task. Linux also checks a duplicate Redis write and the cache. Only retention uses an advanced test clock. One protected write, event and task must survive cleanup. Equal idle time and an independently verified offline snapshot follow. The [original F2 workload](../tests/f2/budget.json) remains a separate test of a standalone Host.

[Request timing](../internal/workspace/request_clock_test.go) uses Linux monotonic `time.Since` or Windows `QueryPerformanceCounter` for each HTTP write and the full batch. The report records the source and ticks per second. The frequency supplies the conversion scale. Actual accuracy depends on the runtime environment. An invalid or zero-microsecond interval fails the run. Operational deadlines keep their existing clocks.

The `cycle_us` array has one row per two-second cycle, starting with `tick.1`. Each row contains the eight write latencies in ascending microseconds. For a single row, p95 and p99 equal its largest value. [The independent worker check](../internal/workspace/worker_transactions_test.go) counts calls at the database boundary. These counts exclude the driver’s sampling queries and do not measure physical disk operations.

The [processor test](../tests/f3/processors.py) uses an independent one-frame client and the [processor budget](../tests/f3/processors.json). It seeds 10,000 records offline per profile, issues synchronized waves of 1 KiB writes and checks 64 KiB and 1 MiB rejections. At 32 clients, count only successful first attempts toward throughput. Explicit overload is timed separately. Check that rejected operation IDs and records are absent, retry once with the original intent, and compare final effects after restart. Every 15 seconds the three-stage lifecycle disables a provider, verifies a blocked call, activates a new generation and writes 64 records at concurrency 8. The samples cover the Host and its private directory. Review activation, shutdown and idle trends separately.

Each verification pass reads both SQLite tables in one read transaction. It checks all seeds and matches each expected operation to one record and one receipt, including application, command, scope, target and returned value. The same check runs before and after replay and restart. Eight in-memory controls include two records referring to one receipt with another receipt orphaned. Host CPU deltas bracket the initial requests of each group. Reply offsets use the slowest synchronized wave and exclude retries. The counter interval includes worker setup and teardown.

## Isolate ordered delivery costs

With the same disposable Linux PostgreSQL cluster, run the delivery benchmark separately from the timing suites. Each sample seeds a new PostgreSQL outbox and uses an actual SQLite inbox and effect. Count source commits, check all committed effects and compare the two orders. The rates exclude seeding and worker polling. They do not measure Web response latency.

```bash
for variant in separate combined combined separate; do
  go test -tags fons_data -count=1 -run '^$' \
    -bench "^BenchmarkEventDrain$/^${variant}$" -benchtime=2048x \
    -timeout=5m ./internal/modules/events
done
```
