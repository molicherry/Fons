"""Run the two full F2 HTTP smoke profiles without phase instrumentation."""

import argparse
import json
import os
from pathlib import Path
import runpy
import statistics as st
import subprocess
import tempfile

from compare_web import RECOVERY, build_pair, now, read, run
from compare_workspace import ROOT, check, digest
from repeat_notebook import PAIRS, PLAN
from review_notebook import hexadecimal
from summarize_writes import spread

BASELINES = {
    "application": ("386a352fb22c9d4cf43e39b197d38a81a12b569b", "amd64-application-20261226"),
    "recovery": (RECOVERY, "amd64-recovery-20261226"),
}
TAGS = "fons_web,fons_data"
ARMS = dict(zip(PAIRS, [(build, driver + "-web") for driver in ("postgres", "sqlite")
                       for build in ("previous", "candidate")], strict=True))
ORDER = [(i, *ARMS[arm]) for i, group in enumerate(PLAN) for arm in group]


def parent(baseline):
    return ROOT / "docs/evidence/f3" / BASELINES[baseline][1] / "linux/f2.json"


def summary(rows):
    """Exclude only calibration. The smoke driver already separates warm-ups."""
    profiles = {}
    for key in set(profile for _, profile in ARMS.values()):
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


def validate(report, baseline, current_path, smoke):
    prior_path = parent(baseline)
    prior, current = read(prior_path), read(current_path)
    check(report["schema"] == "fons.full-http-series/v1" and report["verdict"] == "passed"
          and report["previous"] == BASELINES[baseline][0] and report["candidate"] == current["commit"]
          and report["previous_f2_sha256"] == digest(prior_path) and report["f2_sha256"] == digest(current_path)
          and prior["system"] == current["system"] == "linux" and prior["verdict"] == current["verdict"] == "passed"
          and report["artifacts"] == prior["artifacts"] == current["artifacts"]
          and report["budget_sha256"] == prior["budget_sha256"] == current["budget_sha256"]
          and report["binaries"] == {"previous": prior["binaries"]["full"]["sha256"],
                                      "candidate": current["binaries"]["full"]["sha256"]}
          and hexadecimal(report["client_sha256"]) and report["gomaxprocs"] == 4, "HTTP inputs")
    end = report["started"]
    for expected, r in zip(ORDER, report["runs"], strict=True):
        check((r["iteration"], r["build"], r["profile"]) == expected and r["exit"] == 0
              and end <= r["started"] < r["ended"] <= report["ended"], "HTTP order")
        end = r["ended"]
        name = r["profile"]
        smoke({name: r["result"]}, report["budget_sha256"], {name})
    check(report["summary"] == summary(report["runs"]), "HTTP summary")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--baseline", choices=BASELINES, required=True)
    parser.add_argument("--f2", type=Path, required=True)
    parser.add_argument("--out", type=Path, required=True)
    args = parser.parse_args()
    dest = args.out.resolve()
    check(not dest.exists() and not dest.is_relative_to(ROOT) and dest.parent.is_dir(), "new external file required")
    env = dict(os.environ, GOTOOLCHAIN="local", GOFLAGS="", GOWORK="off", GOMAXPROCS="4",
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
    report = dict(schema="fons.full-http-series/v1", previous=BASELINES[args.baseline][0], candidate=head,
                  previous_f2_sha256=digest(prior), f2_sha256=digest(latest), gomaxprocs=4,
                  artifacts=current["artifacts"], budget_sha256=current["budget_sha256"],
                  binaries={}, runs=[], started=now(), verdict="incomplete")
    smoke = runpy.run_path(str(ROOT / "scripts/review-f3.py"))["smoke"]
    with tempfile.TemporaryDirectory(prefix="full-http-") as tmp:
        root = Path(tmp)
        client = build_pair(root, report, read(prior), current, env, profile="full", tags=TAGS, client_tags=TAGS)
        try:
            for i, build, profile in ORDER:
                folder = root / str(len(report["runs"]))
                folder.mkdir()
                print(i, build, profile, flush=True)
                row = dict(iteration=i, build=build, profile=profile, started=now())
                report["runs"].append(row)
                trial = subprocess.run([client, "-test.run=^TestNativeSmoke$/^"+profile+"$", "-test.count=1",
                                        "-test.timeout=3m", "-test.v"], cwd=ROOT / "tests/f2", timeout=200,
                                       env=dict(env, FONS_F2_REPORT=str(folder), FONS_F2_FULL_BIN=str(root / build)),
                                       stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
                row.update(exit=trial.returncode, ended=now())
                trial.check_returncode()
                check(b"SKIP:" not in trial.stdout and
                      ("--- PASS: TestNativeSmoke/"+profile+" ").encode() in trial.stdout, "missing smoke test")
                row["result"] = read(folder / ("smoke-"+profile+".json"))
                smoke({profile: row["result"]}, report["budget_sha256"], {profile})
            check(run(ROOT, ["git", "rev-parse", "HEAD"], env) == head and
                  not run(ROOT, ["git", "status", "--porcelain"], env), "checkout changed")
            report.update(ended=now(), summary=summary(report["runs"]))
            validate(dict(report, verdict="passed"), args.baseline, latest, smoke)
            report["verdict"] = "passed"
        finally:
            with dest.open("x") as output:
                json.dump(report, output, allow_nan=False, separators=(",", ":"), sort_keys=True)
                output.write("\n")


if __name__ == "__main__":
    main()
