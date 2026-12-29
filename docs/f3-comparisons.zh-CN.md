# F3 修正失败报告前的 Linux 重复对照

[English](f3-comparisons.md) | 简体中文

本组[诊断报告](evidence/f3/amd64-comparisons-20261227/index.json)对比 [`6ae102d`](https://github.com/molicherry/Fons/commit/6ae102d7a23e260cd934145241be7e20b27db5c1) 和 [`68dabfc`](f3-attached.zh-CN.md)。首组 50 个 Web 进程中，八并发混合请求的两轮 p99 都变高。首组 100 个完整 HTTP 进程中，32 并发 PostgreSQL 主库吞吐下降，挂接 PostgreSQL 吞吐提高。因此两种负载各补跑两组，固定程序、客户端、顺序和检查方法。以下保留全部三组。[原生验收](f3-preview.zh-CN.md)使用独立索引与对应修订。

## 各组波动

每格先列上一版，再列候选版。SQLite + PG 表示 SQLite 控制库挂接 PostgreSQL 业务库。PG 表示两者均用 PostgreSQL。吞吐为总请求数除以各批耗时之和。速率变异系数用等量批次速率的总体标准差除以均值。Web 取合并请求的 p99，完整 HTTP 取各批次 p99 的中位数。延迟单位均为毫秒。

| 组 | 配置 | 并发 | 每秒调用 | 速率变异系数 | p99 |
| --- | --- | ---: | ---: | ---: | ---: |
| 1 | 混合 | 8 | 3,255.11 / 3,217.36 | 18.24% / 22.67% | 11.98 / 13.16 |
| 1 | 混合 | 32 | 3,386.73 / 3,730.70 | 16.31% / 15.72% | 38.37 / 34.75 |
| 2 | 混合 | 8 | 2,983.09 / 3,041.07 | 22.55% / 23.03% | 14.87 / 15.26 |
| 2 | 混合 | 32 | 3,368.96 / 3,205.34 | 18.17% / 22.29% | 39.90 / 49.73 |
| 3 | 混合 | 8 | 3,268.61 / 3,408.72 | 16.41% / 17.38% | 12.23 / 11.64 |
| 3 | 混合 | 32 | 3,450.61 / 3,687.57 | 15.78% / 15.04% | 35.84 / 34.45 |
| 1 | PG | 32 | 359.20 / 332.54 | 19.90% / 25.17% | 113.50 / 115.70 |
| 1 | SQLite + PG | 32 | 326.00 / 405.92 | 30.51% / 25.59% | 108.30 / 89.95 |
| 2 | PG | 32 | 421.54 / 433.39 | 21.25% / 15.51% | 83.08 / 92.42 |
| 2 | SQLite + PG | 32 | 464.62 / 477.34 | 18.05% / 15.48% | 82.44 / 80.78 |
| 3 | PG | 32 | 426.36 / 439.84 | 18.61% / 18.42% | 93.58 / 87.45 |
| 3 | SQLite + PG | 32 | 458.86 / 476.29 | 19.85% / 19.83% | 85.73 / 80.30 |

八并发混合请求 p99 在前两组上升，第三组下降，速率变异系数三组都上升。32 并发混合流量的 72 对进程中，46 对吞吐提高，41 对 p99 降低，但所有请求合并后的 p99 上升。32 并发 PostgreSQL 主库的 72 对进程中，恰好有 36 对吞吐提高，36 对批次 p99 中位数下降。配对吞吐变化中位数为 −0.02%。挂接 PostgreSQL 的配对中位数为 +5.39%。汇总速率受耗时较长的批次影响更大。

## 纯 Web 读取和混合流量

[Web 驱动](../tests/f3/paired_reads.py)运行 150 个独立进程。排除三对校准和预热后，每行每侧 216 批，每批 512 次调用。混合流量读写比为 3∶1。末列依次列出吞吐更高、p99 更低的进程对数。速率 p05 按批次速率计算。

| 负载 | 并发 | 每秒调用 | 速率 p05 | 速率变异系数 | p99 | 最大值 | 改善对数 |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 纯读 | 1 | 1,600.21 / 1,798.32 | 1,011.56 / 1,128.31 | 19.87% / 18.16% | 2.87 / 2.41 | 55.20 / 116.87 | 53 / 42 |
| 纯读 | 8 | 5,210.14 / 5,921.87 | 2,946.25 / 4,250.54 | 22.47% / 18.71% | 6.82 / 5.80 | 70.77 / 36.86 | 46 / 36 |
| 纯读 | 32 | 5,333.71 / 6,358.53 | 2,994.33 / 4,205.43 | 21.92% / 17.60% | 23.40 / 18.54 | 90.07 / 78.72 | 54 / 42 |
| 混合 | 1 | 923.51 / 1,023.37 | 635.73 / 763.66 | 17.81% / 15.93% | 5.55 / 5.02 | 73.98 / 193.49 | 51 / 41 |
| 混合 | 8 | 3,163.31 / 3,215.40 | 1,979.92 / 2,106.21 | 19.29% / 21.24% | 13.03 / 13.36 | 86.42 / 185.67 | 38 / 32 |
| 混合 | 32 | 3,401.74 / 3,524.41 | 2,390.23 / 2,457.98 | 16.79% / 18.14% | 37.81 / 38.71 | 124.61 / 336.39 | 46 / 41 |

## 完整 HTTP 写入

[HTTP 驱动](../tests/f3/compare_data.py)运行 300 个使用全新数据库的进程。每组包含四个校准进程和四种组合的 24 种顺序。排除校准和预热后，每行每侧 216 批，每批 192 次写入。慢批次指 p99 至少 100 毫秒。末列依次列出吞吐提高、批次 p99 中位数下降、速率变异系数下降的进程对数。

| 配置 | 并发 | 每秒调用 | 速率 p05 | 速率变异系数 | p99 中位数 | 最差 p99 | 慢批次 | 改善对数 |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| SQLite + PG | 1 | 201.02 / 198.73 | 132.37 / 116.54 | 22.29% / 24.28% | 13.88 / 14.80 | 107.91 / 163.44 | 1 / 3 | 37 / 29 / 28 |
| SQLite + PG | 8 | 393.39 / 420.10 | 235.49 / 260.40 | 25.77% / 22.89% | 33.26 / 30.89 | 395.83 / 136.10 | 16 / 5 | 41 / 39 / 43 |
| SQLite + PG | 32 | 405.46 / 450.58 | 222.56 / 279.87 | 24.88% / 21.12% | 91.93 / 82.92 | 816.98 / 241.51 | 84 / 61 | 43 / 42 / 45 |
| PG | 1 | 152.96 / 153.22 | 89.50 / 96.18 | 24.42% / 24.62% | 17.52 / 18.75 | 98.07 / 137.23 | 0 / 6 | 34 / 32 / 36 |
| PG | 8 | 376.25 / 374.30 | 222.81 / 221.74 | 23.59% / 24.03% | 34.50 / 35.05 | 275.16 / 477.38 | 8 / 9 | 38 / 35 / 34 |
| PG | 32 | 399.91 / 395.35 | 264.43 / 238.46 | 21.64% / 21.76% | 95.28 / 95.68 | 371.16 / 402.88 | 100 / 93 | 36 / 36 / 34 |

## E02 中断记录

[第一轮复测](evidence/f3/amd64-comparisons-20261227/diagnostics/application-repeats-incomplete.json)保留 135 个完整进程。第 27 轮第一组为应用 3 搭配新 SDK，子进程以状态 1 退出。原始输出丢失，原因仍不明确。[第二次运行](evidence/f3/amd64-comparisons-20261227/diagnostics/application-repeats.json)使用相同程序从校准开始，155 个进程全部通过，样本摘要与首轮无重叠。[26 个诊断进程](evidence/f3/amd64-comparisons-20261227/diagnostics/application-phases.json)也全部通过。带计时的批量写入有 11 次耗时至少 100 毫秒，全部至少一半时间用于等待写入队列，其中七次至少一半时间与前序事务的提交重叠。不能据此推断报错原因。

## 离线复核

在包含这些报告及完整历史的检出中，按 [F3 准备要求](f3-acceptance.zh-CN.md#application-run)配置环境。从仓库根目录运行以下命令。命令只读本地文件，核对诊断索引摘要、独立应用、报告、客户端身份与运行顺序。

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
