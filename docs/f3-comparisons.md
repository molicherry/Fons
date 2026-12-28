# F3 repeated Linux comparisons before the reporting fix

English | [简体中文](f3-comparisons.zh-CN.md)

These [diagnostic reports](evidence/f3/amd64-comparisons-20261227/index.json) compare [`6ae102d`](https://github.com/molicherry/Fons/commit/6ae102d7a23e260cd934145241be7e20b27db5c1) with [`68dabfc`](f3-attached.md). The first 50 Web processes showed higher eight-client mixed p99 in both rounds. In the first 100 full HTTP processes, PostgreSQL primary throughput at 32 clients dropped while attached PostgreSQL throughput rose. We scheduled two more comparisons of each workload with the same binaries, clients, order and checks. All three series count. The [native release checks](f3-preview.md) have a separate index and source revision.

## Variation across runs

Pairs show previous / candidate. SQLite + PG uses SQLite for control and PostgreSQL for records. PG uses PostgreSQL for both. Rate is total requests over total batch time. Rate CV uses the population standard deviation of equal-sized batch rates divided by the mean. Web p99 pools individual requests. Full HTTP uses the median of batch p99 values. All latencies are in ms.

| Series | Profile | Clients | Calls/s | Rate CV | p99 |
| --- | --- | ---: | ---: | ---: | ---: |
| 1 | Mixed | 8 | 3,255.11 / 3,217.36 | 18.24% / 22.67% | 11.98 / 13.16 |
| 1 | Mixed | 32 | 3,386.73 / 3,730.70 | 16.31% / 15.72% | 38.37 / 34.75 |
| 2 | Mixed | 8 | 2,983.09 / 3,041.07 | 22.55% / 23.03% | 14.87 / 15.26 |
| 2 | Mixed | 32 | 3,368.96 / 3,205.34 | 18.17% / 22.29% | 39.90 / 49.73 |
| 3 | Mixed | 8 | 3,268.61 / 3,408.72 | 16.41% / 17.38% | 12.23 / 11.64 |
| 3 | Mixed | 32 | 3,450.61 / 3,687.57 | 15.78% / 15.04% | 35.84 / 34.45 |
| 1 | PG | 32 | 359.20 / 332.54 | 19.90% / 25.17% | 113.50 / 115.70 |
| 1 | SQLite + PG | 32 | 326.00 / 405.92 | 30.51% / 25.59% | 108.30 / 89.95 |
| 2 | PG | 32 | 421.54 / 433.39 | 21.25% / 15.51% | 83.08 / 92.42 |
| 2 | SQLite + PG | 32 | 464.62 / 477.34 | 18.05% / 15.48% | 82.44 / 80.78 |
| 3 | PG | 32 | 426.36 / 439.84 | 18.61% / 18.42% | 93.58 / 87.45 |
| 3 | SQLite + PG | 32 | 458.86 / 476.29 | 19.85% / 19.83% | 85.73 / 80.30 |

The eight-client mixed p99 rose in the first two series and fell in the third. Rate CV rose in all three. At 32 clients, mixed throughput increased in 46 of 72 process pairs and p99 fell in 41, yet pooled p99 rose. For PostgreSQL primary at 32 clients, exactly 36 of 72 processes improved throughput and 36 improved median p99. The median paired rate change was −0.02%. With attached PostgreSQL, the paired median was +5.39%. A pooled estimate gives more weight to long batches.

## Web-only reads and mixed traffic

The [Web driver](../tests/f3/paired_reads.py) ran 150 distinct processes. After removing the three calibration pairs and the declared warmups, each side has 216 batches of 512 calls per row. Mixed traffic reads three times for every write. The last column counts process pairs with higher rate / lower p99. Rate p05 covers batch rates.

| Traffic | Clients | Calls/s | Rate p05 | Rate CV | p99 | Max | Pairs improved |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| Read | 1 | 1,600.21 / 1,798.32 | 1,011.56 / 1,128.31 | 19.87% / 18.16% | 2.87 / 2.41 | 55.20 / 116.87 | 53 / 42 |
| Read | 8 | 5,210.14 / 5,921.87 | 2,946.25 / 4,250.54 | 22.47% / 18.71% | 6.82 / 5.80 | 70.77 / 36.86 | 46 / 36 |
| Read | 32 | 5,333.71 / 6,358.53 | 2,994.33 / 4,205.43 | 21.92% / 17.60% | 23.40 / 18.54 | 90.07 / 78.72 | 54 / 42 |
| Mixed | 1 | 923.51 / 1,023.37 | 635.73 / 763.66 | 17.81% / 15.93% | 5.55 / 5.02 | 73.98 / 193.49 | 51 / 41 |
| Mixed | 8 | 3,163.31 / 3,215.40 | 1,979.92 / 2,106.21 | 19.29% / 21.24% | 13.03 / 13.36 | 86.42 / 185.67 | 38 / 32 |
| Mixed | 32 | 3,401.74 / 3,524.41 | 2,390.23 / 2,457.98 | 16.79% / 18.14% | 37.81 / 38.71 | 124.61 / 336.39 | 46 / 41 |

## Full HTTP writes

The [HTTP driver](../tests/f3/compare_data.py) ran 300 processes on new stores. Each series included four calibration processes and all 24 orders of the four combinations. Excluding calibration and warmups leaves 216 batches of 192 writes per side per row. Slow counts use batch p99 ≥100 ms. The last column counts pairs with higher rate / lower median p99 / lower rate CV.

| Profile | Clients | Calls/s | Rate p05 | Rate CV | Median p99 | Worst p99 | Slow | Pairs improved |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| SQLite + PG | 1 | 201.02 / 198.73 | 132.37 / 116.54 | 22.29% / 24.28% | 13.88 / 14.80 | 107.91 / 163.44 | 1 / 3 | 37 / 29 / 28 |
| SQLite + PG | 8 | 393.39 / 420.10 | 235.49 / 260.40 | 25.77% / 22.89% | 33.26 / 30.89 | 395.83 / 136.10 | 16 / 5 | 41 / 39 / 43 |
| SQLite + PG | 32 | 405.46 / 450.58 | 222.56 / 279.87 | 24.88% / 21.12% | 91.93 / 82.92 | 816.98 / 241.51 | 84 / 61 | 43 / 42 / 45 |
| PG | 1 | 152.96 / 153.22 | 89.50 / 96.18 | 24.42% / 24.62% | 17.52 / 18.75 | 98.07 / 137.23 | 0 / 6 | 34 / 32 / 36 |
| PG | 8 | 376.25 / 374.30 | 222.81 / 221.74 | 23.59% / 24.03% | 34.50 / 35.05 | 275.16 / 477.38 | 8 / 9 | 38 / 35 / 34 |
| PG | 32 | 399.91 / 395.35 | 264.43 / 238.46 | 21.64% / 21.76% | 95.28 / 95.68 | 371.16 / 402.88 | 100 / 93 | 36 / 36 / 34 |

## Interrupted E02 attempt

The [first repeat](evidence/f3/amd64-comparisons-20261227/diagnostics/application-repeats-incomplete.json) recorded 135 complete processes. The next child, application 3 with the new SDK, exited with code 1 in order 27. The output was lost and the cause remains unknown. The [new run](evidence/f3/amd64-comparisons-20261227/diagnostics/application-repeats.json) started from calibration with identical binaries. All 155 processes passed and their sample digests are disjoint from the first attempt. The [26 diagnostic processes](evidence/f3/amd64-comparisons-20261227/diagnostics/application-phases.json) also passed. In the timed arm, 11 batch writes took at least 100 ms. All spent at least half their time in the writer queue and seven spent at least half overlapping earlier commits. These observations cannot explain the missing child output.

## Recheck offline

Run this from the root of the checkout containing these reports, with full history and the [F3 prerequisites](f3-acceptance.md#application-run). The command checks the diagnostic index digest, the saved consumer, reports, client identities and run order. It reads local files only.

```bash
python3 -B - docs/evidence/f3/amd64-comparisons-20261227 <<'PY'
import hashlib
import json, runpy, sys
from pathlib import Path

sys.path.insert(0, "tests/f3")
import compare_data
import paired_reads

root = Path(sys.argv[1])
smoke = runpy.run_path("scripts/review-f3.py")["smoke"]
from review_notebook import review
import repeat_notebook
import notebook_phases

def raw(name):
    return (root / name).read_bytes()

def checksum(name):
    return hashlib.sha256(raw(name)).hexdigest()

if checksum("index.json") != "0cab780023cea08b1ebb6c75c9046dab62d5324c2361dde0be16d01274801f5a":
    raise ValueError("changed diagnostic index")
index = json.loads(raw("index.json"))
if index["complete"] is not False or index["candidate"] != "6ae102d7a23e260cd934145241be7e20b27db5c1":
    raise ValueError("expected diagnostic inputs")
pins = {p.relative_to(root).as_posix(): checksum(p.relative_to(root))
        for p in root.rglob("*") if p.is_file() and p != root / "index.json"}
if pins != index["sha256"]:
    raise ValueError("changed report")

app = json.loads(raw("linux/application.json"))
review(app, index["candidate"])
runs = json.loads(raw("diagnostics/application-repeats.json"))
repeat_notebook.validate(runs, app, checksum("linux/application.json"))
notebook_phases.validate(json.loads(raw("diagnostics/application-phases.json")), app, runs)
original = "diagnostics/application-repeats-incomplete.json"
failed = json.loads(raw(original))
if (checksum(original) != "f046a4b6f8cc9315606221f30158588cf1d8cd870e44c36b733a1b2dd2a31539"
        or failed["verdict"] != "incomplete" or len(failed["runs"]) != 135
        or failed["programs"] != runs["programs"]
        or failed["runs"][-1]["ended"] >= runs["started"]
        or {r["source_sha256"] for r in failed["runs"]} & {r["source_sha256"] for r in runs["runs"]}):
    raise ValueError("expected separate failed attempt and retry")

for name, reads in (("web-reads", True), ("full-http-attached", False)):
    rows, clients, seen, last = [], set(), set(), ""
    for suffix in ("", "-2", "-3"):
        path = root / "diagnostics" / (name + suffix + ".json")
        report = json.loads(path.read_bytes())
        compare_data.validate(report, "attached", root / "linux/f2.json", smoke, reads=reads)
        if last >= report["started"]:
            raise ValueError("overlapping comparison")
        last = report["ended"]
        clients.add(report["client_sha256"])
        rows.extend(report["runs"])
        for row in report["runs"]:
            seen.add(row["additional_sha256"] if reads else json.dumps(row["result"], sort_keys=True))
    if len(clients) != 1 or len(seen) != len(rows) or len(rows) != (150 if reads else 300):
        raise ValueError("different client or reused process results")
    summarize = paired_reads.summary if reads else compare_data.summary
    print(name, json.dumps(summarize(rows), indent=2, sort_keys=True))
PY
```
