# F2 native acceptance on amd64

English | [简体中文](f2-acceptance.zh-CN.md)

The [processor acceptance](f2a-acceptance.md) defines the frozen Wasm profile and [coordinated local recovery](f2a-recovery.md). The [workspace](f2-workspace.md) runs Web and data profiles independently or together. Each build has its own executable checks. Read the [Web v1 contract](web-v1.md) before changing the runtime, a shared import or a release.

[F3 results](f3-acceptance.md#results) include a fresh run of these checks and an isolated upgrade from `9b9991a`. For the operating steps and the point at which switching back to the original deployment may lose data, read [workspace recovery](f3-recovery.md).

<a id="native-setup"></a>

## Reproduction

Use a clean committed checkout, Go 1.26.0, Node 24 and a Python virtual environment. Install the [validators](../prototypes/f0/requirements.txt). On Linux amd64 provide Chromium 154, Redis 8.0.2 and a disposable PostgreSQL 17.12 UTF-8 cluster on a private socket. The test identity must be able to create and drop its own databases. The verifier launches temporary Redis processes and builds each Web project from its lockfile. Write results to a new directory outside the checkout.

```bash
python3 -m pip install -r prototypes/f0/requirements.txt
export FONS_TEST_PG="postgres:///postgres?host=$PG_SOCKET_DIR&sslmode=disable"
export FONS_TEST_REDIS_SERVER="$(command -v redis-server)"
export FONS_F2_BROWSER="$(command -v chromium)"
npm run verify:f2 -- --go "$(command -v go)" --out "$(mktemp -d)/f2"
```

Set `PG_SOCKET_DIR` to the absolute directory of the running test server first. Never use a live application cluster. The [Windows Server 2022 workflow](../.github/workflows/f2-workspace.yml) verifies the PostgreSQL binary archive, creates a temporary loopback server, and runs `npm run verify:f2:windows` with a native browser. Redis process checks, race detection and the five workload profiles run on Linux. Use the [F2a commands](f2a-acceptance.md) for the default and processor regression runs with the previous Host pinned.

## Evidence to inspect

On Linux the data profile includes `TestRedisApplicationLogger` and `TestRedisDialContext`. A test child installs a counting logger in its own process. An unrelated client must keep its log callbacks after a failed cache open, a successful one and a close. The dial error and logger output must omit the test socket’s name. Canceled and expired dials must preserve their context status. Separate recovery and workspace processes retain the existing checks for a single structured failure and silent SQL fallback.

| Area | What to check in `report.json` |
| --- | --- |
| Default and optional builds | Dependency list hash and stripped binary hash for the default build. Separate Web, data and combined binaries. |
| A08 | Independent graphs and release pins, SDK lifecycle tests, browser cases and both views rendered after external writes. Compare with the [Web v1 lock](../tests/f2/web-v1.json). |
| A01 and A09 | PostgreSQL blocking at P2, change of term and epoch, preserved lineage, single committed effect, source fencing and reconnect. Redis lost reply and restart are checked on Linux. |
| A10 | At P8 the child exits inside the transaction after both inbox and effect writes. Check rollback, then the post-commit exit, redelivery, and a single effect. At P9 check the external effect after worker death and reconciliation. |
| SQL contracts | Both engines execute the attachments, reject invalid updates and select `tasks_due` on the skewed fixture. Check the SQL, plans and observed state transitions. |
| A12 subset | Check every measured round against the [bounded workload](../tests/f2/budget.json). Keep notification latency, save latency and processor latency separate. |

## Native results, 2026-12-23

The [evidence index](evidence/f2/amd64-20261223/index.json) records commit [`9b9991a`](https://github.com/molicherry/Fons/commit/9b9991a15b9d3ab7bd6f6b3341ca66763078694f), SHA-256 digests and the history of Windows attempts. Both systems built the same [277 inputs](evidence/f2/amd64-20261223/sources.json) with Go 1.26.0, SQLite 3.54.1 and PostgreSQL 17.12. Each used its native CLI transport and browser. Compare the [Linux report](evidence/f2/amd64-20261223/linux.json) with the [Windows report](evidence/f2/amd64-20261223/windows.json) and [Windows workspace job](https://github.com/molicherry/Fons/actions/runs/51425582663).

| Target | Workspace Go tests | Native environment, SQL and browser tests | SDK cases | Browser scenarios across three profiles |
| --- | ---: | ---: | ---: | ---: |
| Linux amd64, Chromium 154 | 92 with race detection | 8 | 4 | 11 + 12 + 12 |
| Windows Server 2022 amd64, Chrome 159 | 85 | 8 | 4 | 11 + 12 + 12 |

Go counts include subtests. No selected test was skipped. Browser scenarios run inside those tests. The [shell](evidence/f2/amd64-20261223/web-graph.json), [editor](evidence/f2/amd64-20261223/editor-graph.json) and [inspector](evidence/f2/amd64-20261223/inspector-graph.json) produced identical build graphs and pinned releases across systems. The editor upgrade also matched its pin. The [desktop](evidence/f2/amd64-20261223/desktop.png) and [narrow viewport](evidence/f2/amd64-20261223/mobile.png) captures come from the Linux PostgreSQL run. The narrow viewport uses desktop Chromium.

Each of the three profiles performed one warm-up and 24 measured external HTTP saves per platform. Timing ended once both mounted views showed the committed value. The limits are 2,000 ms at p95 and 5,000 ms for the slowest sample.

| Profile | Linux p95 / maximum in ms | Windows p95 / maximum in ms |
| --- | ---: | ---: |
| Web on SQLite | 34 / 35 | 33 / 34 |
| Web and data, SQLite primary | 35 / 46 | 33 / 63 |
| Web and data, PostgreSQL primary | 62 / 95 | 32 / 34 |

## Linux workload

Start with 10,000 records per profile. Use a 1 KiB input, concurrency 1, 8 and 32, with 32 warm-ups and 192 timed requests per round. Three rounds at each concurrency produced 8,640 measured saves and 1,440 warm-ups across the five profiles. All 10,080 committed. Measured errors and remaining workers were zero. Each data profile also recorded 2,016 event effects and one task effect. The table shows the highest round percentiles, lowest round throughput and process peaks. Each row met the 1,000/3,000 ms p95/p99 limits, 256 MiB Host memory limit, 512 MiB disk growth limit and 5,000 ms stop limit.

| Profile | p95 / p99 in ms | Min saves/s | Peak RSS in MiB | Growth in MiB | Stop in ms |
| --- | ---: | ---: | ---: | ---: | ---: |
| `web` | 156.30 / 313.86 | 224.10 | 26.72 | 10.87 | 19 |
| `sqlite-local` | 814.00 / 1119.46 | 50.35 | 27.64 | 14.64 | 10 |
| `postgres-local` | 221.53 / 349.62 | 88.34 | 22.66 | 10.99 | 8 |
| `sqlite-web` | 254.21 / 343.52 | 102.13 | 31.91 | 14.33 | 9 |
| `postgres-web` | 321.66 / 438.35 | 42.53 | 26.07 | 11.04 | 8 |

RSS is the Host process high-water mark. Disk growth adds the workspace and Redis directories and `pg_database_size` for each participating PostgreSQL database. It excludes cluster-wide WAL and unrelated files. Stop time ends after the original Host exits successfully. All workers run inside the Host. The four data profiles check the delivered sequence, task effect, worker errors, active tasks and Redis canary receipt before stopping.

An [independent Linux repeat](evidence/f2/amd64-20261223/linux-repeat.json) on a fresh checkout committed another 10,080 writes with zero measured errors and no workers left running. Peak p95 and p99 across the five profiles were 499.22 and 612.35 ms. At concurrency 32, `sqlite-local` recorded p95 of 814.00, 426.58 and 221.55 ms in the first run and 499.22, 281.69 and 348.31 ms in the repeat. Both runs passed separately. The repeat added 72 external browser writes with a highest profile p95 of 47 ms.

## Recovery checks and design corrections

- The first Windows package list mixed in ten module download messages. The [failed report](evidence/f2/amd64-20261223/workspace-windows-51410645379.json) counted 178 lines. The original 168 package names match the baseline digest. The verifier now hashes standard error separately.
- The next [Windows failure](evidence/f2/amd64-20261223/workspace-windows-51411668764.json) was SQLSTATE 42601 on the SQL/JSON predicate. We reproduced it on PostgreSQL 14.20. The corrected Host requires UTF-8 and PostgreSQL 16 or later before it takes ownership. The [negative probe](evidence/f2/amd64-20261223/postgres14-linux.json) returned `UNSUPPORTED_VERSION` and left the public schema empty. Both native jobs use PostgreSQL 17.12.
- [Five regressions](evidence/f2/amd64-20261223/boundary.json) reproduced on `24a0bd4` with the new fixtures. PostgreSQL JSONB inserted spaces into a legal 65,536-byte event or task and a 4,096-byte resource object. Template escaping also inflated scheduled work on both engines. The Host now normalizes expanded fields only after reading them from storage. A new request one byte over the limit still fails. Both engines passed the repeat and native runs.
- The PostgreSQL handover test observed blocking through `pg_blocking_pids`. The owner term advanced from 1 to 2 without a lineage change. Only one old effect committed. Both SQL plans selected `tasks_due` with one due task among 4,096 rows. Each engine rejected five invalid writes using the expected driver error codes.
- On each engine the consumer exited with code 86 after both writes but before committing. Neither row was visible on restart. Exit 87 after the commit preserved both. A retry left one inbox receipt and one effect. At P9 a durable file outside the database recorded exactly one external effect with either lookup or manual reconciliation. The latter required explicit evidence.

A [separate Linux CLI exercise](evidence/f2/amd64-20261223/cli-linux.json) used a PostgreSQL primary, a second PostgreSQL business store and independent Redis cache and fact processes. Following the [workspace guide](f2-workspace.md), we submitted the same write twice. SQL showed zero records in the primary and one in the business database. After rebinding to the primary, the original receipt was still readable. The cache fell back to SQL when stopped. After killing Redis with intact AOF, the old fact writer was refused. A restarted Host remained detached until read-only receipt review and explicit takeover. The stored revision stayed at one. The operator then switched back, revoked the task grant and stopped the Host.

The [guide replay](evidence/f2/amd64-20261223/guide-linux.json) tested a stop while the task was queued. The same task completed on restart with one attempt. The updated [guide](f2-workspace.md) now waits for success and event acknowledgement. A fresh run of the five Bash blocks confirmed one task effect, one event effect, zero active tasks and zero worker errors. Both language versions contain the same commands. The [SDK snippet](web-v1.md) also type-checked and built in an independent project.

## Default build and processor regression

The [Linux default](evidence/f2/amd64-20261223/default-linux.json) passed 306 tests including subtests. The [Windows default](evidence/f2/amd64-20261223/default-windows.json) passed 289. The end-to-end processor comparison on both platforms uses the original [F1 budget](../tests/f1/budgets.json) for all three configurations. The [Linux client sample](evidence/f2/amd64-20261223/default-linux-metrics.json) ran with eight clients and measured p95 of 32.69 ms. The two native builds of `cmd/fons` without tags retained their respective dependency lists and exact stripped executable digests from [F2a](f2a-acceptance.md).

| Build | Linux packages / bytes | Windows packages / bytes |
| --- | ---: | ---: |
| `cmd/fons` | 151 / 8,122,633 | 168 / 7,785,472 |
| `cmd/fons` + `fons_wasm` | 191 / 11,120,905 | 207 / 11,238,400 |
| Workspace + `fons_web` | 225 / 11,542,793 | 242 / 11,670,528 |
| Workspace + `fons_data` | 262 / 17,137,929 | 277 / 17,368,576 |
| Workspace + both | 286 / 18,600,201 | 301 / 18,901,504 |

Counts come from `go list -deps`. Sizes use `go build -trimpath -buildvcs=false -ldflags='-s -w'` for the executable alone. Browser assets, processors and service storage are separate. The processor build shares file publication code with the Web build. Its package list and wire contract are stable. Its executable digest changed from the earlier processor baseline.

On Linux the [combined-tag race run](evidence/f2/amd64-20261223/combined-linux.json) passed 514 tests and subtests. It compiled the shared implementation with all three tags and exercised the component packages. The default Go client's seven additional runs in [the processor report](evidence/f2/amd64-20261223/processor-linux.json) had median p95 of 8.41 ms, median p99 of 10.53 ms and a worst p95 of 48.12 ms. These measurements use a different client than the end-to-end table.

The [Linux](evidence/f2/amd64-20261223/processor-linux.json) and [Windows](evidence/f2/amd64-20261223/processor-windows.json) processor runs passed 439 and 426 Go tests including subtests. Each completed 19 business and 14 recovery cases. The [processor input hashes](evidence/f2/amd64-20261223/processor-sources.json), guest bytes, initial memory, 18 accepted protocol documents and 15 required rejections agree. A coordinated snapshot included committed WAL data and the three registered artifacts and excluded the orphan. Rollback under current authority, failed confirmation and old receipt replay passed. The [Windows processor job](https://github.com/molicherry/Fons/actions/runs/51425582616) additionally exercised the named pipe, NTFS and separate local account.

Each configuration used eight clients, 1 KiB of input, 10 warm-ups and 200 measured commands per run. Each Host produced 210 records and 210 receipts. All nine candidate workloads per platform met the 250 ms p95 and 1,000 ms p99 ceilings, 20 saves/s floor and 256 MiB process limit with zero errors. Times below are p95 in milliseconds.

| Target | Built-in, runs 1–3 | Single processor, runs 1–3 | Three processors, runs 1–3 |
| --- | ---: | ---: | ---: |
| Linux | 13.34 / 27.84 / 40.92 | 41.21 / 28.07 / 112.15 | 53.25 / 55.98 / 99.34 |
| Windows | 67.45 / 68.87 / 44.19 | 79.02 / 76.36 / 76.00 | 141.03 / 152.62 / 143.95 |

Earlier-Host controls differ by platform. Linux used `71cac1e` and Windows used `f6bcafa`. The [index](evidence/f2/amd64-20261223/index.json) records both pins. The controller uses the respective earlier executable for legacy migration, rollback, receipt replay and the final diagnostic processor comparison. It also records the two incomplete Linux runs interrupted by execution environment restarts. Neither received a verdict.

## Windows tail latency

The [attempt history](evidence/f2/amd64-20261223/index.json) covers all 15 Windows attempts during F2b/F2c development. Two workspace attempts found verification and server compatibility issues. Three processor attempts crossed the unchanged 250 ms p95 limit. All eight processor attempts used the same stripped processor executable and default executable. No failed row was dropped, retried within its measurement or averaged into a passing one.

| Earlier processor run | Three-stage p95 in ms | Result |
| --- | ---: | --- |
| [51410645389](evidence/f2/amd64-20261223/processor-windows-51410645389-1.json) | 358.76 | Failed |
| [51417161837](evidence/f2/amd64-20261223/processor-windows-51417161837-1.json) | 728.00 | Failed |
| [51418926925 first attempt](evidence/f2/amd64-20261223/processor-windows-51418926925-1.json) | 373.07 | Failed |
| [51418926925 new runner](evidence/f2/amd64-20261223/processor-windows-51418926925-2.json) | 98.59 / 99.54 / 101.13 | Passed all three sets |
| [51422647196](evidence/f2/amd64-20261223/processor-windows-51422647196-1.json) | 153.71 / 151.88 / 154.54 | Passed all three sets |

In the first 51418926925 attempt the last 80 completions took 2,578 ms, compared with 718–767 ms on the repeat. The Host consumed 4.38 CPU seconds and other system work accounted for roughly 2.61 CPU seconds. On the repeat those ranges were 2.89–3.03 and 0.20–0.38. System busy time minus process CPU includes the client. These observations show when the delay occurred and leave its cause open.

After the candidate sets, the verifier runs a separate comparison with the unchanged default executable and a pinned earlier processor Host. At `24a0bd4` this extra default sample reached 576.41 ms p95, with 576.15 ms in the pipe response phase. The earlier single processor reached 1,054.84 ms. At `9b9991a` the earlier three-stage Host reached 258.11 ms. These samples exceeded the same limit. Keep the shared-runner risk open until it can be measured under controlled load. The runs provide local regression evidence only.

## Support boundary

The F2a recovery command covers one SQLite deployment and its Wasm inventory. The workspace uses the built-in transformation and separate storage. Its Web rollback changes the selected release and preserves business data. Run the full multi-store recovery and upgrade matrix, ARM64 native checks, power-failure and endurance tests in F3 before extending these claims. Redis facts here require a maintenance window and intact single-node storage. Windows Redis, automatic failover and hostile browser plugin isolation are outside this profile.

## Check the saved evidence offline

From the repository root, use a checkout with the history of `9b9991a`. The following command compares the 27 evidence files with the index and reads 285 unique inputs directly from the tested Git commit. The later documentation commit updates the status paragraph in DATA-11. Its original text remains covered by the recorded specification digest. This checks file integrity. Reproducing the results requires the native runs above.

```bash
python3 - <<'PY'
import hashlib, json, subprocess
from pathlib import Path

root = Path("docs/evidence/f2/amd64-20261223")
index = json.loads((root / "index.json").read_bytes())
rev = index["tested_commit"]
if rev != "9b9991a15b9d3ab7bd6f6b3341ca66763078694f" or len(index["evidence"]) != 27:
    raise SystemExit("Unexpected index")
inputs = {}
for name, meta in index["evidence"].items():
    data = (root / name).read_bytes()
    if len(data) != meta["bytes"] or hashlib.sha256(data).hexdigest() != meta["sha256"]:
        raise SystemExit(name)
    if name in ("sources.json", "processor-sources.json"):
        hashes = json.loads(data)
    elif name in ("default-linux.json", "default-windows.json"):
        hashes = json.loads(data)["sources"]
    elif name in ("linux.json", "linux-repeat.json", "windows.json"):
        hashes = {"docs/" + k: v for k, v in json.loads(data)["specifications"].items()}
    else:
        continue
    for path, digest in hashes.items():
        if inputs.setdefault(path, digest) != digest:
            raise SystemExit("Conflicting digests for " + path)
if len(inputs) != 285:
    raise SystemExit("Unexpected input count")
for path, digest in inputs.items():
    data = subprocess.check_output(["git", "cat-file", "blob", rev + ":" + path])
    if hashlib.sha256(data).hexdigest() != digest:
        raise SystemExit(path)
print("Verified", len(index["evidence"]), "files and", len(inputs), "inputs")
PY
```
