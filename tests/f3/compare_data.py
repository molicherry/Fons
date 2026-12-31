"""Run both F2 HTTP profiles or replay the Web-only client with its historical query extension."""

import argparse
from itertools import permutations
import json
import os
from pathlib import Path
import re
import runpy
import statistics as st
import subprocess
import tempfile

import paired_reads
import paired_wal
from compare_web import ATTACHED, ATTACHED_DIR, RECOVERY, build_pair, build_servers, now, read, run
from compare_workspace import ROOT, check, digest
from review_notebook import hexadecimal
from summarize_writes import spread

BASELINES = {
    "attached": (ATTACHED, ATTACHED_DIR),
    "application": ("386a352fb22c9d4cf43e39b197d38a81a12b569b", "amd64-application-20261226"),
    "recovery": (RECOVERY, "amd64-recovery-20261226"),
}
# Keep the historical F3 evidence set fixed. F4.3 also compares against
# the measured post-merge Host from the independent Linux run.
HTTP_BASELINES = {
    **BASELINES,
    "mainline": ("40d56278ce88915bb97801a34a45cbe6304899e4", "amd64-mainline-20261230"),
}
MAINLINE_CLIENT = "abed6bd1721b56f5011d25f509191935be302fb04b3342f1d853477a3138e1e7"
TAGS = "fons_web,fons_data"
ARMS = [(build, driver + "-web") for driver in ("postgres", "sqlite") for build in ("previous", "candidate")]


def orders():
    # Keep the original calibration and all 24 four-arm orders independent
    # of the number of supported application revisions.
    yield ARMS
    for others in permutations(ARMS[1:]):
        base = [ARMS[0], *others]
        for i in range(len(base)):
            yield base[i:] + base[:i]


ORDER = [(i, *arm) for i, group in enumerate(orders()) for arm in group]


def parent(baseline):
    revision, folder = HTTP_BASELINES[baseline]
    path = ROOT / "docs/evidence/f3" / folder / "linux/f2.json"
    if baseline == "mainline":
        check(digest(path) == "3d6a693555232c92be6eab89e242e90573fa5320bdb4e582445b5610558427c5"
              and read(path)["commit"] == revision, "mainline Linux F2 reference")
    return path


def summary(rows):
    """Exclude only calibration. The smoke driver already separates warm-ups."""
    profiles = {}
    for key in set(profile for _, profile in ARMS):
        groups = profiles[key] = {}
        for n in (1, 8, 32):
            values = groups[str(n)] = {}
            pairs = {}
            for build in ("previous", "candidate"):
                programs = [[s for s in r["result"]["measured"] if s["concurrency"] == n]
                            for r in rows if r["iteration"] and r["profile"] == key and r["build"] == build]
                rates = [[s["ops_per_second"] for s in p] for p in programs]
                tails = [[s["p99_ms"] for s in p] for p in programs]
                flat = [t for ts in tails for t in ts]
                pairs[build] = [(st.harmonic_mean(rs), st.median(ts), st.pstdev(rs) / st.mean(rs))
                                for rs, ts in zip(rates, tails, strict=True)]
                values[build] = dict(processes=len(programs), rates=spread(rates),
                                     calls_per_second=st.harmonic_mean(r for rs in rates for r in rs),
                                     median_batch_p99_ms=st.median(flat), worst_batch_p99_ms=max(flat),
                                     batches_ge100ms=sum(t >= 100 for t in flat),
                                     batches_ge250ms=sum(t >= 250 for t in flat))
            matched = list(zip(pairs["previous"], pairs["candidate"], strict=True))
            values["faster"] = sum(y[0] > x[0] for x, y in matched)
            values["lower_p99"] = sum(y[1] < x[1] for x, y in matched)
            values["lower_cv"] = sum(y[2] < x[2] for x, y in matched)
    return profiles


def validate(report, baseline, current_path, smoke, *, reads=False, require_wal=False):
    profile = "web" if reads else "full"
    schema = paired_reads.SCHEMA if reads else "fons.full-http-series/v1"
    prior_path = parent(baseline)
    prior, current = read(prior_path), read(current_path)
    check(report["schema"] == schema and report["verdict"] == "passed"
          and report["previous"] == HTTP_BASELINES[baseline][0] and report["candidate"] == current["commit"]
          and report["previous_f2_sha256"] == digest(prior_path) and report["f2_sha256"] == digest(current_path)
          and prior["system"] == current["system"] == "linux" and prior["verdict"] == current["verdict"] == "passed"
          and report["artifacts"] == prior["artifacts"] == current["artifacts"]
          and report["budget_sha256"] == prior["budget_sha256"] == current["budget_sha256"]
          and report["binaries"] == {"previous": prior["binaries"][profile]["sha256"],
                                      "candidate": current["binaries"][profile]["sha256"]}
          and hexadecimal(report["client_sha256"]) and report["gomaxprocs"] == 4, "HTTP inputs")
    if baseline == "mainline":
        check(not reads and report["client_sha256"] == MAINLINE_CLIENT, "wrong mainline HTTP client")
        check(report["candidate"] != report["previous"] and report["budget_sha256"] == digest(
              ROOT / "tests/f2/budget.json"), "mainline comparison inputs")
        seen = set()
    if reads:
        check(report["client_sha256"] == paired_reads.CLIENT, "wrong Web query driver")
        budget = read(ROOT / "tests/f2/budget.json")["smoke"]
        seen = set()
    end = report["started"]
    for expected, r in zip(paired_reads.ORDER if reads else ORDER, report["runs"], strict=True):
        check((r["iteration"], r["build"], r["profile"]) == expected and r["exit"] == 0
              and end <= r["started"] < r["ended"] <= report["ended"], "HTTP order")
        end = r["ended"]
        name = r["profile"]
        if baseline == "mainline":
            # Each process measures nine independent wall-clock intervals.
            # Exact copies across any two rows indicate replayed evidence.
            elapsed = tuple(batch["elapsed_s"] for batch in r["result"]["measured"])
            check(elapsed not in seen, "reused HTTP process")
            seen.add(elapsed)
        smoke({name: r["result"]}, report["budget_sha256"], {name})
        if reads:
            paired_reads.verify(r, budget)
            check(r["additional_sha256"] not in seen, "reused query process")
            seen.add(r["additional_sha256"])
    summarize = paired_reads.summary if reads else summary
    check(report["summary"] == summarize(report["runs"]), "HTTP summary")
    if require_wal or "wal" in report or any("wal" in row for row in report["runs"]):
        check(baseline == "mainline" and not reads, "unexpected WAL scope")
        paired_wal.verify(report)


def timing_failure(output):
    """Allowlist only rounded client timings from a failed, error-free batch."""
    lines = output.splitlines()
    for i, line in enumerate(lines):
        if i and line.endswith(b": smoke budget exceeded"):
            m = re.fullmatch(rb"\s*smoke_test.go:\d+: (c\d+-r\d+(?:-warm)?) n=(\d+) c=(\d+) "
                             rb"p95=(\d+\.\d+)ms p99=(\d+\.\d+)ms t=(\d+\.\d+)s errors=map\[\]", lines[i-1])
            if m:
                return dict(batch=m[1].decode(), count=int(m[2]), concurrency=int(m[3]),
                            p95_ms=float(m[4]), p99_ms=float(m[5]), elapsed_s=float(m[6]), errors=0)
    return None


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--baseline", choices=HTTP_BASELINES, required=True)
    parser.add_argument("--wal", action="store_true", help="sample isolated PostgreSQL WAL outside each mainline process")
    parser.add_argument("--reads", action="store_true", help="compare Web-only reads and mixed traffic")
    parser.add_argument("--f2", type=Path, required=True)
    parser.add_argument("--out", type=Path, required=True)
    args = parser.parse_args()
    check(not args.reads or args.baseline in BASELINES, "use the F2 HTTP client for the mainline comparison")
    check(not args.wal or args.baseline == "mainline", "WAL comparison needs the mainline client")
    dest = args.out.resolve()
    check(not dest.exists() and not dest.is_relative_to(ROOT) and dest.parent.is_dir(), "new external file required")
    env = dict(os.environ, GOTMPDIR=tempfile.gettempdir(), GOTOOLCHAIN="local", GOFLAGS="", GOWORK="off", GOMAXPROCS="4",
               FONS_F2_ACCEPT="1", FONS_WEB_BUILDS="1")
    head = run(ROOT, ["git", "rev-parse", "HEAD"], env)
    check(not run(ROOT, ["git", "status", "--porcelain"], env) and
          run(ROOT, ["go", "version"], env) == "go version go1.26.0 linux/amd64", "clean Linux build")
    latest = args.f2 / "report.json"
    prior = parent(args.baseline)
    current = read(latest)
    check(current["commit"] == head and current["verdict"] == "passed" and
          current["budget_sha256"] == digest(ROOT / "tests/f2/budget.json"), "run F2 first")
    for name, pin in current["artifacts"].items():
        check(read(ROOT / name / "dist/pin.json")["release"] == pin, "Web pin")
    schema = paired_reads.SCHEMA if args.reads else "fons.full-http-series/v1"
    report = dict(schema=schema, previous=HTTP_BASELINES[args.baseline][0], candidate=head,
                  previous_f2_sha256=digest(prior), f2_sha256=digest(latest), gomaxprocs=4,
                  artifacts=current["artifacts"], budget_sha256=current["budget_sha256"],
                  binaries={}, runs=[], started=now(), verdict="incomplete")
    smoke = runpy.run_path(str(ROOT / "scripts/review-f3.py"))["smoke"]
    with tempfile.TemporaryDirectory(prefix="full-http-") as tmp:
        root = Path(tmp)
        if args.reads:
            build_servers(root, report, read(prior), current, env, profile="web", tags="fons_web")
            client = paired_reads.build_client(root, env)
            report["client_sha256"] = digest(client)
            order, binary, summarize = paired_reads.ORDER, "FONS_F2_WEB_BIN", paired_reads.summary
        else:
            mainline = args.baseline == "mainline"
            client = build_pair(root, report, read(prior), current, env, profile="full", tags=TAGS,
                                client_tags=TAGS, baseline_client=mainline)
            if mainline:
                check(report["client_sha256"] == MAINLINE_CLIENT, "wrong mainline HTTP client")
            order, binary, summarize = ORDER, "FONS_F2_FULL_BIN", summary
        try:
            for i, build, profile in order:
                folder = root / str(len(report["runs"]))
                folder.mkdir()
                print(i, build, profile, flush=True)
                if args.wal:
                    before = paired_wal.snapshot()
                row = dict(iteration=i, build=build, profile=profile, started=now())
                report["runs"].append(row)
                trial = subprocess.run([client, "-test.run=^TestNativeSmoke$/^"+profile+"$", "-test.count=1",
                                        "-test.timeout=3m", "-test.v"], cwd=ROOT / "tests/f2", timeout=200,
                                       env=dict(env, FONS_F2_REPORT=str(folder), **{binary: str(root / build)}),
                                       stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
                row.update(exit=trial.returncode, ended=now())
                if args.wal:
                    row["wal"] = [before, paired_wal.snapshot()]
                if args.baseline == "mainline" and trial.returncode == 1:
                    failure = timing_failure(trial.stdout)
                    if failure and b"SKIP:" not in trial.stdout:
                        # Keep the paired order even when the old executable
                        # misses a budget. No partial series qualifies.
                        row["timing_failure"] = failure
                        continue
                trial.check_returncode()
                check(b"SKIP:" not in trial.stdout and
                      ("--- PASS: TestNativeSmoke/"+profile+" ").encode() in trial.stdout, "missing smoke test")
                result = folder / ("smoke-"+profile+".json")
                row["result"] = read(result)
                if args.reads:
                    extra = folder / "additional.json"
                    row.update(result_sha256=digest(result), additional=read(extra), additional_sha256=digest(extra))
                smoke({profile: row["result"]}, report["budget_sha256"], {profile})
            check(digest(client) == report["client_sha256"] and all(
                  digest(root / name) == pin for name, pin in report["binaries"].items()), "HTTP binaries changed")
            check(run(ROOT, ["git", "rev-parse", "HEAD"], env) == head and
                  not run(ROOT, ["git", "status", "--porcelain"], env), "checkout changed")
            if any(r["exit"] != 0 for r in report["runs"]):
                report.update(ended=now(), verdict="failed")
                raise ValueError("HTTP budget exceeded, retained failed processes")
            report.update(ended=now(), summary=summarize(report["runs"]))
            if args.wal:
                report["wal"] = paired_wal.summary(report)
            validate(dict(report, verdict="passed"), args.baseline, latest, smoke, reads=args.reads, require_wal=args.wal)
            report["verdict"] = "passed"
        finally:
            with dest.open("x") as output:
                json.dump(report, output, allow_nan=False, separators=(",", ":"), sort_keys=True)
                output.write("\n")


if __name__ == "__main__":
    main()
