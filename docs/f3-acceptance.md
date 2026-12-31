# F3 native recovery and resource checks on amd64

English | [简体中文](f3-acceptance.zh-CN.md)

The [amd64 results for `fea5bee`](f3-preview.md) cover Linux E01–E08, three HTTP controls, SQLite reads, recovery and two native Windows jobs. Run the [independent checks](#application-run) on that revision. See [`68dabfc`](f3-attached.md) for the earlier comparison. For the [original SDK measurements](f3-application.md) see `386a352`. [`6d5ddb2`](f3-stability.md#integrated) covers [sustained Web writes](f3-web-writes.md) and [the original application gaps](f3-stability.md#external-evidence). The [earlier Linux results](f3-stability.md#results) cover `86c8014`. Use the matching source and review scripts for each archive.

[The measured results](#results) cover the default Host, processors and workspaces on Linux and Windows Server 2022 amd64. The Linux results include 30 minutes of activity followed by 30 minutes of idle time for the pipeline and each workspace configuration. Earlier deadline misses and instrumented repeats are listed separately below.

Use the [offline operator guide](f3-recovery.md) for actual maintenance. The tests below create disposable databases, services and private directories. Never point them at a deployment. The four-platform release gate, physical power interruption and the choice of a Fons distribution license remain open.

## Reproduce on Linux

Use a clean checkout with the full Git history, Go 1.26.0, Node 24 and Python 3.11 or 3.12. Prepare the [F2 native prerequisites](f2-acceptance.md#native-setup) including `FONS_TEST_PG`, `FONS_TEST_REDIS_SERVER` and `FONS_F2_BROWSER`. Use PostgreSQL 17.12, Redis 8.0.2 and Chromium 154. Reserve the machine for one suite at a time. Do not run the measured workloads with race instrumentation. Keep outputs outside the checkout.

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

Use the [processor workflow](../.github/workflows/f2a-processors.yml) for the native default client, a previous Windows processor build at `f6bcafa`, named pipes, two NTFS volumes and a temporary unprivileged account. The [workspace workflow](../.github/workflows/f2-workspace.yml) starts a private PostgreSQL server, runs Chrome and uses temporary services on the same Windows runner. The controller may read the public manifest. The service owns the private Web files, recovery set and restored state. Only the short phases run on Windows. The workspace workflow first caches the locked Go downloads. It uses the same E01 private file proxy, independent notebook and module sums as Linux. It builds the headless and Web profiles and runs the four existing application checks against the isolated Web build. The reviewer compares the Windows executable digests with the Linux cross-builds. The full E02 load, upgrade sequence and browser handoff for this external application run separately on Linux. Redis process testing and Linux signals run separately on Linux.

For F2a and A12 processor measurements on Windows, `--runner-data` creates fresh Host directories under `RUNNER_TEMP`. The runner requires a fixed local NTFS volume outside the checkout and separate from the system volume. Use the same option for both stages. It has no fallback. Local invocations without it continue to use the usual temporary directory. Keep both volumes for the ACL and cross-volume cases. The [storage comparison](../tests/f2a/volumes.py) runs after native measurement. It never replaces the measured result. See the [qualifications and failed attempts](f3-application.md#systems). See the [current Windows results](f3-preview.md#systems).

The Windows workspace job also passes `--runner-data` to `verify:f3:windows`. Only the SQLite and PostgreSQL lifecycle processes get fresh `TMP` and `TEMP` directories on the separate NTFS runner volume. Before and after the pair, the same runner records 256 independent 4 KiB writes with a sync per write on each volume, in reverse order after the tests. Results contain volume roles and durations. Storage is selected before the probes. Timing never selects a volume or changes the 120-second limit for 12,016 initial events. Earlier workspaces retain their original test conditions. See the [failure and scope](notes/implemented/testing/2026-12-29-windows-workspace-storage.md).

## What the measurements mean

The F2 gate also runs the Web-only SQLite tests with `-tags fons_web` and enables the race detector on Linux. The separate run exercises the exact command path used by the standalone Web executable, including child exits before and after COMMIT. The tests also check an SQLite page limit, shutdown with four active readers and a fifth waiting, and the ability to serve reads and resume writes after an error. The combined Web and data profile still tests its own storage path. F3 checks the command arguments, required cases and skipped tests in the saved F2 report.

The standard Linux run exports the [peer client](../tests/f3/peer.py) and [CLI driver](../tests/f2a/native.py) next to the pinned default program. Two processes use the same application name on different slots. Each keeps serving while the other is disabled, killed, restarted for recovery, reactivated and stopped. Both swap roles on the original stores. Inspect file handles, control sockets, module selection, operation windows and results. [E05](acceptance-spec.md#external) also uses the [notebook](go-preview.md) to exercise the process and embedded Host cases with independent credentials.

The [HTTP interruption exercise](../tests/f2/http_restart_linux_test.go) runs under the race detector with the F2 Web and full binaries. It covers Web with SQLite alone, SQLite control with a PostgreSQL business database, and PostgreSQL as primary. Both data profiles use separate Redis services. For each profile, 3 forced exits interrupt 32 clients after 1, 8 and 16 successful response headers. The client discards bodies and checks for additional commits on restart. Only an authenticated `NOT_FOUND` for the exact operation after ownership reconciliation and an independent SQL check allow a retry. Verify 97 results and receipts per store after the final shutdown, including 1 confirmed write before the interruptions. These fault exercises run outside all timed traffic.

The [workspace verifier](../scripts/verify-f3.py) rebuilds the full Host at `9b9991a` and compares it with the archived [F2 bytes](evidence/f2/amd64-20261223/index.json). Each primary engine must reject old writes and an incompatible binary after an isolated restore. The new branch must advance to revision 2. Starting the original deployment before reopening traffic must still show revision 1. The verifier checks all public manifests against [backup/v1](contracts/backup-v1.schema.json).

The [workspace budget](../tests/f3/budget.json) covers two configurations. The first uses SQLite control and PostgreSQL business data, the second uses PostgreSQL for both. Linux adds separate Redis processes for cache and facts. The initial 10,000 writes use the HTTP path. Each timed round follows 32 warmups with 192 requests. Concurrency 1, 8 and 32 each run three times. The driver and Host share a native Go test process. Resident memory and handles include the driver. Disk includes the workspace, Redis directories and database sizes. Cluster-wide WAL is excluded.

After draining the initial events, every two seconds the test opens a session, writes eight records, disables and reactivates the editor, runs artifact collection and submits a task. Linux also checks a duplicate Redis write and the cache. Only retention uses an advanced test clock. One protected write, event and task must survive cleanup. Equal idle time and an independently verified offline snapshot follow. The [original F2 workload](../tests/f2/budget.json) remains a separate test of a standalone Host.

[Request timing](../internal/workspace/request_clock_test.go) uses Linux monotonic `time.Since` or Windows `QueryPerformanceCounter` for each HTTP write and the full batch. The report records the source and ticks per second. The frequency supplies the conversion scale. Actual accuracy depends on the runtime environment. An invalid or zero-microsecond interval fails the run. Operational deadlines keep their existing clocks.

The `cycle_us` array has one row per two-second cycle, starting with `tick.1`. Each row contains the eight write latencies in ascending microseconds. For a single row, p95 and p99 equal its largest value. [The independent worker check](../internal/workspace/worker_transactions_test.go) counts calls at the database boundary. These counts exclude the driver’s sampling queries and do not measure physical disk operations.

The [processor test](../tests/f3/processors.py) uses an independent one-frame client and the [processor budget](../tests/f3/processors.json). It seeds 10,000 records offline per profile, issues synchronized waves of 1 KiB writes and checks 64 KiB and 1 MiB rejections. At 32 clients, count only successful first attempts toward throughput. Explicit overload is timed separately. Check that rejected operation IDs and records are absent, retry once with the original intent, and compare final effects after restart. Every 15 seconds the three-stage lifecycle disables a provider, verifies a blocked call, activates a new generation and writes 64 records at concurrency 8. The samples cover the Host and its private directory. Review activation, shutdown and idle trends separately.

Each verification pass reads both SQLite tables in one read transaction. It checks all seeds and matches each expected operation to one record and one receipt, including application, command, scope, target and returned value. The same check runs before and after replay and restart. Eight in-memory controls include two records referring to one receipt with another receipt orphaned. Host CPU deltas bracket the initial requests of each group. Reply offsets use the slowest synchronized wave and exclude retries. The counter interval includes worker setup and teardown.

<a id="sustained-web"></a>

### Check sustained Web writes

After the native Linux F2 run, use an empty external directory named by `$out`. Point `$f2` at the directory containing `report.json`. Use a clean checkout with the full history. Leave the generated F2 runtime and plugin files in place. Keep the same Go toolchain, module cache and storage between runs.

```bash
python3 -B tests/f3/compare_web.py --f2 "$f2" --calibration --out "$out/web-series-calibration.json"
python3 -B tests/f3/compare_web.py --f2 "$f2" --out "$out/web-series.json"
python3 -B tests/f3/compare_web.py --f2 "$f2" --out "$out/web-series-2.json"
python3 -B tests/f3/compare_web.py --f2 "$f2" --out "$out/web-series-3.json"
```

This Linux diagnostic rebuilds the previous Web-only Host at `ea8577e` and the candidate. The two executable digests must match the reference and the native run. The client uses the existing Web test driver. One calibration pair runs separately. Run 3 independent sets in sequence. Each set uses 12 measured pairs with a balanced order for which Host goes first. Each fresh Host gets 10,000 pre-existing records, one group of 32 warm-ups and 96 consecutive groups of 192 writes over HTTP with 32 clients. Every input is 1 KiB. All groups use the original F2 limits. The client checks every response and the final snapshot must match all 18,464 new records to their receipts. Process exit and the offline check happen after timing. An interrupted series is incomplete. Preserve it and use a new output path for a retry.

## Isolate ordered delivery costs

With the same disposable Linux PostgreSQL cluster, run the delivery benchmark separately from the timing suites. Each sample seeds a new PostgreSQL outbox and uses an actual SQLite inbox and effect. Count source commits, check all committed effects and compare the two orders. The rates exclude seeding and worker polling. They do not measure Web response latency.

```bash
for variant in separate combined combined separate; do
  go test -tags fons_data -count=1 -run '^$' \
    -bench "^BenchmarkEventDrain$/^${variant}$" -benchtime=2048x \
    -timeout=5m ./internal/modules/events
done
```

<a id="results"></a>

## Measured results on 24 December 2026

The [evidence index](evidence/f3/amd64-20261224/index.json) binds the reports to [`b9aefc4`](https://github.com/molicherry/Fons/commit/b9aefc483c2044b6fbf8737c47b256f02125cbb9). The [Linux](evidence/f3/amd64-20261224/linux) and [Windows](evidence/f3/amd64-20261224/windows) directories contain reports and public manifests. The native Windows runs were [51554740713](https://github.com/molicherry/Fons/actions/runs/51554740713) for processors and [51554740544](https://github.com/molicherry/Fons/actions/runs/51554740544) for workspaces. Each column includes subtests in that suite. The browser column also covers environment and contract tests. Suites overlap.

| amd64 | F1 | F2a | F2 unit | F2 browser | F3 maintenance | F3 CLI |
| --- | --- | --- | --- | --- | --- | --- |
| Linux | 306 | 439 | 117 | 8 | 197 | 4 |
| Windows | 289 | 426 | 110 | 8 | 189 | 3 |

The additional [Linux race run](evidence/f3/amd64-20261224/diagnostics/linux-combined-race.json) passed 740 tests including subtests in 24 packages. It enabled `fons_data,fons_web,fons_wasm,fons_recovery,fons_service` with `go test -race -p 1 -count=1`. The binaries for its live fixtures matched the native reports. Run the two timed tests `TestNativeSmoke` and `TestNativeLifecycle` in the separate non-race suites above. Windows service code still requires Windows.

### Default footprint and compatibility

| amd64 | Default packages | Default B | Web + data B | Recovery B | SCM B |
| --- | --- | --- | --- | --- | --- |
| Linux | 151 | 8,122,633 | 18,649,353 | 17,367,305 | — |
| Windows | 168 | 7,785,472 | 18,952,192 | 17,586,688 | 18,929,664 |

Go 1.26.0 used `-trimpath -buildvcs=false -ldflags="-s -w"`. Both default binaries and package lists match the [F2 baseline](f2-acceptance.md) byte for byte. The recovery command, SCM service, Web UI, additional stores and Wasm engine remain optional. The [notice index](evidence/f3/amd64-20261224/notices-index.json) covers 16 Go profiles and three Web projects. [License verification](third-party.md) reproduced the same 41 notice files. Selection of Fons’s own distribution license remains open.

The [Linux F1 workload](evidence/f3/amd64-20261224/linux/f1-metrics.json) measured a p95 of 25.27 ms and p99 of 29.35 ms at 655.60 writes/s. The same default binary also ran the original Go client workload seven times, each with eight clients, 1 KiB inputs and 200 measured writes. In [`default_go_client.runs`](evidence/f3/amd64-20261224/linux/f2a.json), p95 varied from 8.54 to 54.26 ms and p99 from 11.43 to 303.13 ms. The medians of the seven p95 and p99 values were 21.14 and 25.06 ms. There were no errors and peak RSS stayed at or below 18,988 KiB. All rounds met the original 250 and 1,000 ms limits. The variation on identical code matters for capacity planning.

The [Linux](evidence/f3/amd64-20261224/linux/f2a.json) and [Windows](evidence/f3/amd64-20261224/windows/f2a.json) F2a runs used the same `processor/v1` schema, three plugin release digests and conformance vectors. Both accepted 18 valid documents, rejected 15 invalid ones and verified the previous Host upgrade, replay and rollback.

Each F2a profile started fresh three times with eight clients, ten warm-up requests and 200 measured commands. Tables report the highest p95 and highest p99 in milliseconds, rounded up to two decimal places. The two maxima can come from different rounds. Minimum rates are rounded down.

| amd64 | Built-in | One provider | Three providers |
| --- | --- | --- | --- |
| Linux | 58.46 / 163.35 | 126.30 / 142.00 | 95.38 / 136.36 |
| Windows | 116.64 / 130.15 | 107.52 / 127.80 | 188.59 / 211.37 |

### Sustained processor load

The duration beside the OS is the number of minutes in each active and idle phase. Each concurrency column covers 576 measured requests. At 32 clients, first successes plus retries total 576. The last column counts only first successes per second in the slowest round at that concurrency. Limits at 1 and 8 clients are 250 / 1,000 ms. At 32 clients they are 1,000 / 3,000 ms for successes and for explicit rejections. The minimum success rate is 20/s.

| OS · min | Chain | 1 | 8 | 32 | First / retried at 32 | Min/s at 32 |
| --- | --- | --- | --- | --- | --- | --- |
| Linux 3 | builtin | 14.59 / 26.64 | 29.06 / 38.87 | 112.95 / 126.01 | 576 / 0 | 494.27 |
| Linux 3 | single | 31.09 / 73.56 | 50.58 / 80.29 | 98.10 / 120.91 | 245 / 331 | 189.02 |
| Linux 3 | pipeline | 53.93 / 143.41 | 71.32 / 108.10 | 190.68 / 208.15 | 219 / 357 | 69.50 |
| Windows 3 | builtin | 17.85 / 66.55 | 81.66 / 129.25 | 295.46 / 330.10 | 576 / 0 | 117.22 |
| Windows 3 | single | 20.20 / 62.05 | 125.74 / 161.89 | 476.93 / 525.33 | 574 / 2 | 69.75 |
| Windows 3 | pipeline | 30.10 / 63.06 | 142.76 / 182.17 | 814.66 / 853.78 | 576 / 0 | 40.64 |
| Linux 30 | builtin | 10.71 / 19.01 | 19.53 / 23.96 | 112.69 / 131.89 | 576 / 0 | 523.76 |
| Linux 30 | single | 14.13 / 33.65 | 28.86 / 33.69 | 48.02 / 51.30 | 254 / 322 | 304.69 |
| Linux 30 | pipeline | 29.04 / 62.17 | 61.11 / 67.14 | 70.19 / 83.04 | 223 / 353 | 178.18 |

On both platforms, every measured refusal reported `plugin.resource-limit`. Each left no record or receipt and succeeded on one same-ID retry. At 32 clients the latency columns describe successful requests. In the short test, the three-provider chain accepted 219 of 576 first attempts on Linux and all 576 on Windows. The single-provider chain on Windows refused two. Admission rates depend on the environment.

The next table covers the three-provider pipeline. Every reactivation must create a fresh generation and complete within 12 s. Latency covers 64 writes with eight clients after each reactivation. Activation time, working-set high water and sampled handles are maxima. Intents count the verified operation IDs after restart, including warm-up and the replay probe.

| OS · min | Cycles | Generations | Activation ms | p95 / p99 ms | Peak MiB | Handles | Intents |
| --- | --- | --- | --- | --- | --- | --- | --- |
| Linux 3 | 12 | 13 | 2285.31 | 158.68 / 165.48 | 166.21 | 16 | 2785 |
| Windows 3 | 12 | 13 | 1402.50 | 148.43 / 226.15 | 166.87 | 171 | 2785 |
| Linux 30 | 120 | 121 | 2595.03 | 226.75 / 321.74 | 164.79 | 16 | 9697 |

The [Linux extended run](evidence/f3/amd64-20261224/linux/processors-extended.json) verified 10,000 seed records, 9,697 additional records and 9,697 corresponding receipts. Over 30 idle minutes RSS moved from 132,036 to 93,020 KiB. Disk use remained at 63,587,100 bytes at both endpoints and open handles remained at 16. The validator also checks all intermediate samples and recomputes the slopes.

### Workspace load and recovery

The five [F2 standalone profiles](evidence/f3/amd64-20261224/linux/f2.json) each committed 2,016 writes including warm-up. All stopped with zero remaining workers. Their highest measured p95 and p99 were 601.44 and 751.03 ms. The F3 rows below cover HTTP writes against the two SQL configurations. The drain column measures the initial backlog of 12,016 events, with a limit of 120,000 ms. The record and task counts are verified after shutdown. Event effects equal the record count.

| OS · min | SQL | p95 / p99 ms | Drain ms | Cycles | Records / tasks | Cleanup ms | Stop ms |
| --- | --- | --- | --- | --- | --- | --- | --- |
| Linux 3 | SQLite + PG | 170.47 / 229.18 | 14762 | 90 | 12737 / 91 | 5279 | 90 |
| Linux 3 | PG | 174.40 / 241.24 | 49044 | 90 | 12737 / 91 | 5227 | 11 |
| Windows 3 | SQLite + PG | 169.15 / 225.52 | 89790 | 90 | 12737 / 91 | 12868 | 140 |
| Windows 3 | PG | 226.82 / 291.51 | 63642 | 90 | 12737 / 91 | 4764 | 11 |
| Linux 30 | SQLite + PG | 150.88 / 186.88 | 19089 | 900 | 19217 / 901 | 10366 | 53 |
| Linux 30 | PG | 234.26 / 296.67 | 68359 | 900 | 19217 / 901 | 8414 | 15 |

The previous table covers nine 192-request groups per row. The next one covers only the eight-request cycles after the drain. The pooled percentiles describe all cycle writes. The per-cycle limit applies even if only one request reaches the maximum. The last two columns give the memory high-water mark and peak sampled counts during activity and idle time. PG counts do not include the measurement connection.

| OS · min | SQL | All cycles p95 / p99 ms | Slowest cycle | Max ms | Peak MiB | Handles / goroutines / PG |
| --- | --- | --- | --- | --- | --- | --- |
| Linux 3 | SQLite + PG | 106.52 / 152.68 | 70 | 196.20 | 41.35 | 33 / 9 / 8 |
| Linux 3 | PG | 71.65 / 110.14 | 68 | 156.86 | 33.86 | 25 / 9 / 9 |
| Windows 3 | SQLite + PG | 40.21 / 46.98 | 15 | 58.36 | 39.15 | 195 / 9 / 8 |
| Windows 3 | PG | 50.72 / 53.47 | 4 | 57.28 | 33.49 | 174 / 9 / 9 |
| Linux 30 | SQLite + PG | 105.95 / 181.35 | 422 | 442.07 | 39.38 | 33 / 11 / 8 |
| Linux 30 | PG | 112.57 / 193.99 | 356 | 756.32 | 34.07 | 25 / 9 / 9 |

During the [extended Linux tests](evidence/f3/amd64-20261224/linux/f3-extended.json), each profile produced 181 samples per phase. In the order SQLite + PG, then PG, idle RSS slopes were −0.116 and −0.089 MiB/min. Handle counts stayed at 33 and 25. The largest sampled increase in disk use over the first active sample stayed below 38 MiB for both. Each cleanup retired 19,216 events and 900 tasks, retaining one event, one task and one receipt inside the protected windows. All profiles stopped with zero workers, streams or sessions. The PG profile used the full allowance of nine connections to a database during the run. Pool capacity should be checked again on the intended deployment.

The queue tests filled 16 active and 32 waiting slots per source, then 64 active and 64 waiting slots for the Host. They rejected excess demand, cancelled half the waiters and refilled every released slot. Maximum reclamation was 1,976 µs on Linux and 577 µs on Windows. Across three repetitions per layer no requests remained.

[Linux](evidence/f3/amd64-20261224/linux/f3.json) stopped under SIGTERM in 9 ms with two blocked sessions. The restarted process read revision 1 and replay advanced it to 2 with a single task effect. The [Windows](evidence/f3/amd64-20261224/windows/f3.json) LocalService fixture stopped in 151 ms with a SQLite writer and 29 ms without it. Both had a partially written HTTP request. Private files remained inaccessible to the controller. Recovery rejected the foreground Host, then restored revision 1 from the [service-pinned set](evidence/f3/amd64-20261224/windows/manifest-service.json).

Both platforms rejected incompatible Hosts and stale writes, retained the original at revision 1 and advanced each isolated branch to revision 2. Three backup cuts left no manifest. Six restore cuts left no startable target. An isolated purge removed exactly two example records with three revisions. The source and the ordinary restored copy each kept both records. The unrelated counter remained at 1.

### Linux child file-size control

For this [manual check](evidence/f3/amd64-20261224/diagnostics/linux-file-limit.json), run the measured Web + data Host with a disposable local SQLite workspace. Issue a `record.put` for key `check` with text `" alpha "` and expected revision `0` twice using the same operation ID. Stop the Host. Follow the [isolated procedure](f3-recovery.md). Prefix only the two negative CLI invocations with `prlimit --fsize=65536:65536 --`. For each step use a distinct operation ID and a new destination, except for the explicit reuse check.

1. Limit `backup` and check that no `manifest.json` appears. Perform a fresh unrestricted backup. Use its trusted pin to check that the partial directory fails verification and that the intact set passes.
2. Limit `restore` from the intact set to a new directory. Confirm that `recovery.intent` exists, `workspace.json` is absent, startup fails and an unrestricted restore into that occupied directory is rejected.
3. Reverify the good set and restore to another empty directory. Compare the set’s file hashes before and after. Read the record and original receipt from both the restored and original deployments, one at a time under isolation.

The database was 126,976 bytes and the sealed snapshot 127,004 bytes. Both limited writes returned `INTERNAL`. The invalid set returned `NOT_READY` and reusing the occupied restore directory returned `CONFLICT`. Both valid deployments returned `ALPHA` at revision 1. The bundle and parent limits were unchanged. This exercises a per-file error. Physical media loss, filesystem-wide exhaustion and power interruption are unverified.

## How to audit a run

Use a full clone containing the measured commit and the earlier baselines. From the repository root, install the [pinned Python dependencies](../prototypes/f0/requirements.txt) in an isolated environment. When reviewing from a later release, keep the evidence path absolute and run the command with the measured source checked out separately. The command reads Git objects and archived JSON. No database, browser or backup key is needed.

```bash
python3 -B scripts/review-f3.py --test-rejections docs/evidence/f3/amd64-20261224
```

The recorded run verified 51 indexed files and rejected all 22 altered copies. The [reviewer](../scripts/review-f3.py) checks the file inventory, Git inputs, binary pins, test results and workload limits. It recalculates slopes and checks deliberately changed copies in memory. The index protects against accidental mixing and incomplete copies. Verify its origin separately. Only the public backup manifests are included. They describe disposable test data and cannot be used to restore an installation.

| Question | Reproduction | Report field |
| --- | --- | --- |
| A10-06. Can a lost acknowledgement duplicate effects? | [Delivery and process interruption](../internal/modules/events/handoff_test.go) | `maintenance.observations` |
| A11-01. What survives a failed migration? | [SQLite](../internal/storage/sqlite/migration_cut_test.go), [PostgreSQL](../internal/storage/postgres/migration_cut_test.go), [test-only nontransactional checkpoint](../internal/storage/postgres/migration_step_test.go) | `maintenance.passed` |
| A11-02. Is removal confined to the selected owner in a new copy? | [Purge and dependency checks](../internal/workspace/recovery_purge_test.go) | `maintenance.observations` |
| A11-03/04. Can an incomplete set become ready? | [Process cuts](../internal/workspace/recovery_faults_test.go), [external receipts](../internal/workspace/recovery_external_test.go), [PostgreSQL backend exit](../internal/workspace/recovery_backend_test.go), [old and new Hosts](../tests/f3/upgrade_test.go) | `maintenance`, `upgrade`, `manifest-*.json` |
| A12-02. Can another writer overlap shutdown? | [Drain barrier](../internal/workspace/stop_test.go), [SIGTERM](../tests/f3/signal_linux_test.go), [SCM](../internal/workspace/service_windows_test.go) | `maintenance`, `shutdown` |
| A12-03/04. Are queues and idle growth bounded? | [Pressure](../internal/core/pressure_test.go), [workspace](../internal/workspace/endurance_test.go), [processor](../tests/f3/processors.py) | `pressure`, `lifecycles`, processor `profiles` |

## What changed after failed runs

The [run index](evidence/f3/amd64-20261224/index.json) records Git revisions, job IDs, original report hashes and GitHub artifact digests. The linked [diagnostics](evidence/f3/amd64-20261224/diagnostics) keep failed reports and selected log samples. GitHub can expire logs and ZIP files. Failures count even when a later attempt passes.

- Linux `84cb777` failed [the SQLite local warm-up](evidence/f3/amd64-20261224/diagnostics/linux-84cb777-load.json) at eight clients in round two. The p95 and p99 were 1,938.16 and 2,040.09 ms, with zero errors. The isolated repeat used the same code, budget and binaries and measured 85.61 and 137.47 ms. The first attempt overlapped another suite. The cause of the variation remains unconfirmed.

- Windows [51484393420](https://github.com/molicherry/Fons/actions/runs/51484393420) and [51485872582](https://github.com/molicherry/Fons/actions/runs/51485872582) reported service exits `1066/1` and `1066/29`. Private Web directories require the exact owner. The fixture now prepares and checks state as LocalService and verifies that the controller cannot read private files. The ACL policy is unchanged. [51488017783](https://github.com/molicherry/Fons/actions/runs/51488017783) passed with the revised fixture.

- [51491665491](https://github.com/molicherry/Fons/actions/runs/51491665491) recorded a zero median for short built-in requests using Python 3.12 `monotonic()` on Windows. The validator rejected the result. The processor driver now uses `perf_counter()` and checks its resolution. The positive-duration check still applies.

- [51491665342](https://github.com/molicherry/Fons/actions/runs/51491665342) reached 11,980 of 12,016 effects by the 120-second drain deadline with SQLite and PostgreSQL. The worker error count was zero. After a confirmed target commit the source can now commit the previous ACK and one successor claim together. It sends the next event only after that source commit succeeds. An uncertain result leaves recovery to the ordinary claim and inbox checks.

- The [first Linux run on `fed97d4`](evidence/f3/amd64-20261224/diagnostics/linux-fed97d4-processors.json) failed the unchanged 250 ms p95 limit after the second reactivation. All 64 eight-client writes succeeded. Activation took 2.09 s and the write group measured 307.49 ms at p95 and 317.09 ms at p99. No per-wave CPU samples were captured on that attempt.

The [same-commit repeat](evidence/f3/amd64-20261224/diagnostics/linux-fed97d4-repeat-processors.json) passed all 12 cycles. The second p95 was 73.32 ms and the highest was 163.26 ms. The Linux CPU quota throttle count remained at 6,144 over the observed repeat. The original run had no such counter window. This comparison predates the stricter receipt checks.

The follow-up identified a separate verifier defect. In a control with 10,000 seed rows and 65 real writes, assigning two records to one operation still produced 65 matches. The revised check rejected the altered row and accepted the original mapping after rollback. It replaces a repeated search by application with one scan of each table. Verification takes place outside request timing. The control does not establish a cause for the earlier latency.

- In the [first Linux extended workspace run](evidence/f3/amd64-20261224/diagnostics/linux-c88ae3d-extended.json) on `c88ae3d`, the SQLite control and PostgreSQL business profile completed 620 cycles. At [`tick.621`](evidence/f3/amd64-20261224/diagnostics/linux-c88ae3d-extended-sqlite-extended-partial.json) all eight responses succeeded. The median was 1,125.411 ms and the p95 and p99 were both 1,191.510 ms. With eight samples both percentiles use the maximum. The p95 exceeded the 1,000 ms limit, so the driver stopped before running the PostgreSQL primary profile.

- During the [instrumented repeat](evidence/f3/amd64-20261224/diagnostics/linux-c88ae3d-repeat-extended.json), the first configuration completed 900 cycles and the 30-minute idle and recovery checks. The PostgreSQL primary stopped at [`tick.383`](evidence/f3/amd64-20261224/diagnostics/linux-c88ae3d-repeat-extended-postgres-extended-partial.json). All eight writes succeeded. The median was 1,095.026 ms and the maximum was 1,138.574 ms. The last complete ten-second sample covers 380 cycles.

The [external counters](evidence/f3/amd64-20261224/diagnostics/linux-c88ae3d-repeat-extended-counters.json) cover a separate read-only administrative connection. In the five seconds before the second failure, a single-line aggregate yielded all 25 samples and showed `WalSync`, `WALWrite` and transaction and tuple lock waits. The cgroup had no throttled periods. The VM recorded 106 device flushes totaling 1,142 ms. The original multiline reader lost 16 of 50 PostgreSQL samples and reconnected. State ages do not measure individual waits, the VM counters include other traffic and the observers add load. Neither failure has a confirmed cause.

The [unobserved control](evidence/f3/amd64-20261224/diagnostics/linux-c88ae3d-clean-extended.json) on the same commit, binaries, workload and budgets passed both profiles with 900 cycles per configuration. Each had 19,217 records and event effects and 901 task effects. Cleanup took 6,662 ms and 9,138 ms respectively. The final measurement of the updated code is separate.

[The old control](evidence/f3/amd64-20261224/diagnostics/worker-control.json) on `c88ae3d` used the two tests named in its `source_sha256` field as the only Go overlay. Each file maps its absolute path in a clean checkout of the old revision to its absolute path in the measured revision. On both SQLite and PostgreSQL, 32 idle worker turns entered 96 write and 32 read transactions. An event publication took six repository statements. The current [worker test](../internal/workspace/worker_transactions_test.go) observed zero writes and 64 reads on a single idle source. The [allocation test](../internal/modules/events/allocation_test.go) measured four statements and kept committed sequences contiguous on rollback. These counts show less database work. They cannot predict the next storage pause.

- [Windows 51550155205](https://github.com/molicherry/Fons/actions/runs/51550155205) on `3bd56ed` passed the service, upgrade and first 90-cycle Go test. The [request samples](evidence/f3/amd64-20261224/diagnostics/windows-51550155205-lifecycle-sqlite.json) included one zero among 720 readings. The driver rejected the fourth group. The Windows Go runtime reads system interrupt time for this interval. Short requests can fall within one tick. The revised load driver uses `QueryPerformanceCounter` and records its frequency. The check still rejects zero and backwards intervals.

- On `b9aefc4` the [first Linux processor run](evidence/f3/amd64-20261224/diagnostics/linux-b9aefc4-processors.json) stopped at `pipeline/c1-r3-warm`. All 32 writes succeeded in 1.603149 seconds. The rate of 19.9607/s missed the 20/s minimum. The p95 was 76.96 ms and the p99 was 84.92 ms. The previous two measured groups ran at 42.39 and 24.22 writes/s. Host user and kernel time rose by 1,470 ms and 180 ms during the failing group. These counters alone cannot establish the cause.

The [complete short repeat](evidence/f3/amd64-20261224/linux/processors.json) used the same commit, binaries, releases and budgets. The corresponding group ran at 32.92/s and the next 192 writes ran at 34.17/s. The highest p95 across the 12 reactivation cycles was 158.68 ms. After restart the pipeline had 10,000 unchanged seed records and 2,785 new records matched to 2,785 receipts. In the separate extended run the same warm-up reached 52.53/s, followed by 49.42/s over 192 writes. The initial miss still matters when sizing a deployment.

On Linux, [the ordered delivery benchmark](evidence/f3/amd64-20261224/diagnostics/event-drain.json) observed 2,048 effects in every sample. The separate path used 4,096 source commits at 83.58 and 110.1 events/s. The combined path used 2,080 at 275.9 and 209.1 events/s. The [pool comparison](notes/implemented/architecture/2026-12-24-event-drain.md) separately measured the bounded pgx cache. Both comparisons describe the measured environments only.

## Limits of this result

The supported evidence is limited to the measured amd64 OS, binaries, service versions, input sizes and time windows. Windows used a private PostgreSQL instance. Redis process checks and extended phases ran on Linux only. Queue saturation and explicit denial remain possible under load. Earlier latency failures remain relevant for sizing and deployment tests.

Process interruption and file limits leave the physical failure matrix open. External writers must remain fenced and unresolved effects require independent reconciliation. Native ARM64 remains [deferred](implementation-plan.md) and the four-target release gate remains open. The [release plan](design.md) also requires separate licensing and distribution decisions.

<a id="application-run"></a>

## Independent application and contended writes

Use the same clean Linux amd64 checkout, a local Chromium executable in `FONS_F2_BROWSER`, the F2 artifacts and the output directory from the standard commands. Keep the histories at `4eb3179`, `fb0f0cd`, `68dabfc` and the measured revision, and cache the locked third-party Go modules. The eight combinations cover four independent application versions and two SDK exports. E08 also rebuilds `3p`, the precise headless binary, SDK and locks recorded for application 3 at `68dabfc`. This checks the upgrade and rollback of a previously measured installation. Rebuilding the same source with the current SDK (`32`) changes the digest. SDK 2 uses the measured commit. The [build check](../tests/f3/review_notebook.py) reuses `fb0f0cd` only when the complete exported archive has the same bytes under a common prefix. It verifies the archive and module checksums for all four consumers. Run the commands serially. Use the name of the whole Linux block device backing the disposable databases in place of `vda`. The observer reads counters only. No data is sent to the device by the observer.

```bash
python3 -B tests/f3/test_repeat_notebook.py
npm run verify:f3:application -- --out "$out/application.json"
python3 -B tests/f3/review_notebook.py --report "$out/application.json" --native "$out"
python3 -B tests/f3/compare_web.py --f2 "$out/f2" --attached-baseline --calibration --out "$out/web-calibration.json"
for i in 1 2
do
  python3 -B tests/f3/compare_web.py --f2 "$out/f2" --attached-baseline --out "$out/web-series-$i.json"
done
python3 -B tests/f3/compare_workspace.py --recovery vda --out "$out/http.json"
python3 -B tests/f3/compare_workspace.py --recovery vda --invert --out "$out/http-inverted.json"
python3 -B tests/f3/summarize_writes.py --native "$out" \
  --web "$out/web-calibration.json" "$out"/web-series-*.json \
  --http "$out/http.json" "$out/http-inverted.json" > "$out/writes.json"
python3 -B tests/f3/repeat_notebook.py --application "$out/application.json" --out "$out/application-repeats.json"
python3 -B tests/f3/notebook_phases.py --application "$out/application.json" \
  --repeats "$out/application-repeats.json" --out "$out/application-phases.json"
python3 -B tests/f3/compare_data.py --reads --baseline attached --f2 "$out/f2" --out "$out/web-reads.json"
for baseline in attached recovery application
do
  python3 -B tests/f3/compare_data.py --f2 "$out/f2" --baseline "$baseline" \
    --out "$out/full-http-$baseline.json"
done
python3 -B tests/f3/combined_race.py --native "$out" --out "$out/race"
```

[E01–E08](acceptance-spec.md#external) exercise the [notebook](go-preview.md) in temporary directories outside the repository. The driver exports a local Go module proxy, checks its archive and sums, removes the developer replacement and disables dependency resolution for the consumer build. Only aggregate observations, public identifiers, digests and timings are needed for review. The runner does not export the temporary credentials. Linux process counters are specific to this diagnostic. Windows runs the embedded smoke tests from the exported consumer module.

If a load child fails or times out, keep the entire incomplete report. The [failure marker](notes/implemented/testing/2026-12-27-consumer-failure.md) gives the pair, iteration, timestamps, output digest and exit or timeout. Known messages also identify the stage, workload and round. Record the digest privately before further diagnosis. Preserve the original and use a new destination to repeat the entire order, starting with calibration. Do not splice reports or publish raw process output. See [the interrupted comparison](f3-comparisons.md).

The [E02 repeat](../tests/f3/repeat_notebook.py) runs the existing consumer load test alone. It calibrates each of five compatible application and SDK pairs and then runs 30 balanced orders, each in fresh processes with new stores. Every pair occupies each position six times and immediately precedes every other pair six times. It verifies 5,904 rows per store. Keep calibration outside the summaries and keep the original application report.

The [queue diagnostic](../tests/f3/notebook_phases.py) uses the original test binary for pair 42 and a separate timed build in an isolated module cache. It checks one calibration pair and 12 alternating measured pairs. The [combined Linux pass](../tests/f3/combined_race.py) checks five deployment binaries and reuses the existing Go tests under the race detector. Its raw logs stay in the private directory. Retain only `checked.json` for [the case index](f3-attached.md#external-app). For an assembled archive use the [offline review commands](f3-attached.md#verify-app).

The [full HTTP comparison](../tests/f3/compare_data.py) uses the existing F2 `TestNativeSmoke` driver with `postgres-web` and `sqlite-web`. Each run pins the uninstrumented candidate and one of three controls, `68dabfc` (`attached`), `a828c09` (`recovery`) and `386a352` (`application`). Keep the original budget and wait for all events and tasks. Each comparison uses a calibration group then 24 balanced permutations of the four combinations. Check all three sets with the same test client and keep the original results.

The [Web-only query comparison](../tests/f3/paired_reads.py) reuses the historical client at `ea8577e` and its two test deltas. Keep that revision available. The executable must have the same digest as the earlier driver. Each process first runs the original writes and then reads and 75% read / 25% write groups at 1, 8 and 32 clients. Validate every response and join the final 3,312 receipts to the records. The summary excludes the first pair and 64-request warm-ups. Both subsequent rounds, 24 pairs in total, use all 512-request groups.

The Web-only measurements use `68dabfc` as the baseline. The instrumented HTTP comparison retains `a828c09`. The Web-only series excludes its calibration from the estimates. It records every measured latency and the number of completed responses per 100 ms. Combine complete intervals separately within each process before calculating rate variation. The HTTP diagnostic uses the A12 load with temporary probes on both builds and drains the original events. Keep the results separate from uninstrumented lifecycle measurements.
