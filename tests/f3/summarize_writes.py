"""Recheck the paired A12 measurements and summarize both fixed-work and fixed-time variation."""

import argparse
import json
import math
from pathlib import Path
import statistics as st

from compare_workspace import ROOT, digest
from compare_web import ATTACHED, ATTACHED_DIR
from review_diagnostics import RECOVERY, WEB_SERIES_INPUTS, long_http, require, web_series


def read(path):
    return json.loads(path.read_bytes())


def quantile(values, p):
    return sorted(values)[math.ceil(p * len(values)) - 1]


def spread(groups):
    def cv(values):
        return 100 * st.pstdev(values) / st.mean(values)
    rates = [r for group in groups for r in group]
    return dict(samples=len(rates), minimum=min(rates), p05=quantile(rates, .05), median=st.median(rates),
                cv_percent=cv(rates), median_process_cv_percent=st.median(map(cv, groups)))


def intervals(programs, steps):
    """Keep complete intervals only, with one residual count and duration per process."""
    groups, partial = [], []
    for program in programs:
        counts = program["completed_100ms"]
        stop = (len(counts) - 1) // steps * steps
        groups.append([sum(counts[j:j+steps]) * 10 / steps for j in range(0, stop, steps)])
        partial.append(dict(count=sum(counts[stop:]), ns=program["elapsed_ns"] - stop * 100_000_000))
        require(groups[-1] and sum(counts) == program["receipts"]-32 and
                0 <= partial[-1]["ns"] < steps*100_000_000, "incomplete process")
    return dict(**spread(groups), partial=partial)


def web(programs):
    batches = [p["batches"][1:] for p in programs]
    times = [t for rows in batches for b in rows for t in b["latencies_ns"]]
    rates = [[192e9 / b["elapsed_ns"] for b in rows] for rows in batches]
    durations = [b["elapsed_ns"] / 1e6 for rows in batches for b in rows]
    return dict(processes=len(programs), measured=len(times), verified=sum(p["matched"] for p in programs),
                process_median_rps=st.median(96*192e9 / p["elapsed_ns"] for p in programs),
                batch_rps=spread(rates), duration_sd_ms=st.pstdev(durations),
                slow_batches_under_800=sum(1 for group in rates for rate in group if rate < 800),
                latency_ms={str(p): quantile(times, p / 100) / 1e6 for p in [50, 95, 99, 99.9, 100]},
                over_or_equal_100ms=sum(t >= 100_000_000 for t in times),
                median_cpu_ms=st.median(p["host_user_ms"] + p["host_system_ms"] for p in programs),
                window_rps={str(n*100): intervals(programs, n) for n in (1, 5, 10)})


def http(runs):
    result = {}
    for n in (1, 8, 32):
        groups = [[r for r in run["load"] if r["concurrency"] == n] for run in runs]
        rates = [[row["throughput_rps"] for row in group] for group in groups]
        tail = [row["p99_ms"] for group in groups for row in group]
        stages = [run["phases"]["c"+str(n)] for run in runs]
        require(sum(row["errors"] for group in groups for row in group) == 0, "HTTP errors")
        worst = max((s["slowest_p99"] for s in stages), key=lambda t: t["http"])
        require(worst["http"] == max(tail), "inconsistent HTTP tail")
        result[str(n)] = dict(rate_rps=st.harmonic_mean(r for group in rates for r in group),
            batch_rps=spread(rates), median_batch_p99_ms=st.median(tail), worst_batch_p99=worst,
            longest_ms={stage: max(s["timings"][stage]["max_ms"] for s in stages)
                        for stage in ("publisher", "publish_wait", "receipt", "sequence", "commit")})
    return dict(processes=len(runs), effects=sum(run["effects"] for run in runs), groups=result)


def analyze(native, series, repetitions):
    f2, f3 = (read(native / (k + ".json") if (native / (k + ".json")).exists()
                    else native / k / "report.json") for k in ("f2", "f3"))
    require(len(series) >= 2 and len(repetitions) == 2, "calibration and both orders required")
    web_previous = read(series[0])["previous"]
    require(web_previous in (RECOVERY, ATTACHED), "unknown Web comparison")
    folder = ATTACHED_DIR if web_previous == ATTACHED else "amd64-recovery-20261226"
    prior = read(ROOT / "docs/evidence/f3" / folder / "linux/f2.json")
    require(f2["commit"] == f3["commit"] and f2["verdict"] == f3["verdict"] == "passed"
            and f3["system"] == f2["system"] == "linux", "native checks")
    inputs = {p: digest(ROOT / p) for p in WEB_SERIES_INPUTS}
    budget = read(ROOT / "tests/f2/budget.json")["smoke"]
    seen, programs, loads = set(), [], []
    client = None
    for i, path in enumerate(series):
        s = read(path)
        web_series(s, prior, f2, inputs, budget, not i, web_previous, intervals=True)
        if not i:
            client = s["client_sha256"]
        require(s["client_sha256"] == client, "different clients")
        for run in s["runs"]:
            require(run["sha256"] not in seen, "reused process")
            seen.add(run["sha256"])
            if i:
                programs.append(run)
    for i, path in enumerate(repetitions):
        s = read(path)
        long_http(s, f3, f2["artifacts"], recovery=True, inverted=bool(i))
        loads.extend(s["runs"])
    require(len({p["started_at"] for p in loads}) == len(loads), "reused HTTP process")
    builds = ("previous", "candidate")
    return dict(previous=RECOVERY, web_previous=web_previous, candidate=f3["commit"],
                inputs={p.name: digest(p) for p in series+repetitions},
                web={k: web([p["result"] for p in programs if p["build"] == k]) for k in builds},
                workspace={d: {k: http([s for s in loads if s["profile"] == d and s["build"] == k])
                               for k in builds} for d in ("postgres", "sqlite")})


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--native", required=True, type=Path)
    parser.add_argument("--web", required=True, type=Path, nargs="+", help="calibration followed by full series")
    parser.add_argument("--http", required=True, type=Path, nargs=2, help="normal then inverted")
    args = parser.parse_args()
    print(json.dumps(analyze(args.native, args.web, args.http), indent=2, allow_nan=False))


if __name__ == "__main__":
    main()
