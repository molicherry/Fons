"""Repeat the same E02 fixture in every valid application / SDK pairing on Linux amd64."""

import argparse
import json
import os
from pathlib import Path
import re
import subprocess
import tempfile

from notebook import now
from notebook_build import Consumer, FLAGS, ROOT, digest, git, require
from notebook_checks import inspect_load, summary
from review_notebook import LATEST, hexadecimal, review, sha
from summarize_writes import quantile, spread

PAIRS = ["11", "12", "22", "32", LATEST]


def orders():
    # Thirty orders. Each pair occupies every position six times, precedes
    # each other pair 15 times and immediately precedes it six times.
    for sequence in ((0, 1, 2, 3, 4), (0, 2, 4, 1, 3), (0, 1, 4, 2, 3)):
        for offset in range(len(PAIRS)):
            row = [PAIRS[(i+offset) % len(PAIRS)] for i in sequence]
            yield row
            yield row[::-1]


PLAN = [PAIRS, *orders()]
ARGS = ["-test.run=^TestIndependentLoad$", "-test.count=1", "-test.timeout=90s", "-test.v"]


def prepare(directory, build, programs, key, *, cache=None):
    p = Consumer(directory, build["app"], build["sdk"]["commit"], cache=cache)
    binary = directory / "load.test"
    p.go("test", "-c", *FLAGS, "-o", binary, ".")
    require(p.locks() == build["locks"] and p.record["sdk"] == build["sdk"]
            and p.record["sdk_checksums"] == build["sdk_checksums"], "different consumer")
    programs[key] = dict(input_sha256=digest(p.cwd / "load_test.go"), test_sha256=digest(binary),
                         sdk=build["sdk"], locks=build["locks"])
    return p, binary


def child_failure(error, key, index, started):
    # Never copy raw Go output, arguments, credentials or request IDs to a report.
    data = error.output or b""
    result = dict(pair=key, iteration=index, started=started, ended=now(),
                  timeout=isinstance(error, subprocess.TimeoutExpired),
                  exit_code=getattr(error, "returncode", None), output_sha256=sha(data))
    match = re.search(rb"\bload_test\.go:[0-9]+: (budget|allocate|apply|query) "
                      rb"(single|batch|mixed|burst)-([0-2])(?:-[0-9]{1,3})?(?=\s|$)", data)
    if match:
        result.update(stage=match[1].decode(), mode=match[2].decode(), round=int(match[3]))
    return result


def exercise(report, program, key, index, *, observe=None):
    p, binary = program
    with tempfile.TemporaryDirectory(dir=binary.parent, prefix="data-") as store:
        root = Path(store)
        started = now()
        try:
            log = subprocess.check_output([binary, *ARGS], cwd=p.cwd, timeout=110,
                                          stderr=subprocess.STDOUT, env=dict(p.env, NOTEBOOK_EVIDENCE=store))
        except (subprocess.CalledProcessError, subprocess.TimeoutExpired) as error:
            report["failure"] = child_failure(error, key, index, started)
            raise
        ended = now()
        require(b"--- PASS: TestIndependentLoad " in log and b"SKIP:" not in log and
                p.locks() == p.record["locks"], "incomplete application test")
        row = dict(pair=key, iteration=index, started=started, ended=ended, verified=inspect_load(root),
                   source_sha256=digest(root / "load.json"), samples=json.loads((root / "load.json").read_bytes()))
        groups = summary(row["samples"])
        if observe is not None:
            observe(root, row)
        print(index, key, "worst p99 ms", *(round(max(x["p99_ms"] for x in g["rounds"]), 2)
                                            for g in groups.values()), flush=True)
        return row


def compare(rows):
    programs = {}
    for key in PAIRS:
        measured = [r for r in rows if r["pair"] == key and r["iteration"]]
        require(len(measured) == len(PLAN)-1, "E02 measurements")
        programs[key] = {}
        for mode in ("single", "batch", "mixed", "burst"):
            processes = [[q for q in r["samples"] if q["mode"] == mode] for r in measured]
            rates = [[192e9 / q["elapsed_ns"] for q in proc] for proc in processes]
            latency = [t/1e6 for proc in processes for q in proc for t in q["latencies_ns"]]
            worst = max((q["latencies_ns"][190]/1e6, r["iteration"], q["round"])
                        for r, proc in zip(measured, processes, strict=True) for q in proc)
            programs[key][mode] = dict(rates=spread(rates), ge100ms=sum(t >= 100 for t in latency),
                latency_ms={str(n): quantile(latency, n/100) for n in (50, 95, 99, 99.9, 100)},
                slowest_p99=dict(ms=worst[0], iteration=worst[1], round=worst[2]))
    return programs


def validate(report, app, checksum):
    require(report["schema"] == "fons.notebook-repeats/v3" and report["commit"] == app["commit"]
            and report["verdict"] == "passed" and report["application_sha256"] == checksum
            and report["order"] == PLAN and report["calibration"] == 1 and report["args"] == ARGS
            and set(report["programs"]) == set(PAIRS), "E02 comparison inputs")
    for key, info in report["programs"].items():
        build = app["builds"][key]
        require(info["sdk"] == build["sdk"] and info["locks"] == build["locks"]
                and info["input_sha256"] == digest(ROOT / "examples/notebook/load_test.go")
                and hexadecimal(info["test_sha256"]), "E02 executable")
    check_runs(report, app)
    require(report["comparisons"] == compare(report["runs"]), "E02 statistics")


def check_runs(report, app):
    require("failure" not in report, "failed E02 subprocess")
    expected = {k: v for k, v in app["workload"]["final"].items() if k != "fixture_counts"}
    order = [(n, key) for n, group in enumerate(report["order"]) for key in group]
    end = report["started"]
    seen = set()
    for (n, key), r in zip(order, report["runs"], strict=True):
        source = sha(json.dumps(r["samples"], separators=(",", ":")).encode())
        require((r["iteration"], r["pair"]) == (n, key) and end <= r["started"] < r["ended"] <= report["ended"]
                and r["verified"] == expected and source == r["source_sha256"] and source not in seen, "E02 run")
        summary(r["samples"])
        end = r["ended"]
        seen.add(source)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--application", type=Path, required=True)
    parser.add_argument("--out", type=Path, required=True)
    args = parser.parse_args()
    out = args.out.resolve()
    require(not out.exists() and not out.is_relative_to(ROOT) and out.parent.is_dir(), "new external report")
    app = json.loads(args.application.read_bytes())
    head = git("rev-parse", "HEAD").decode().strip()
    require(not git("status", "--porcelain") and
            subprocess.check_output(["go", "version"], text=True).strip() == app["go"], "clean pinned build")
    review(app, head)
    report = dict(schema="fons.notebook-repeats/v3", commit=head, application_sha256=digest(args.application),
                  started=now(), order=PLAN, calibration=1, args=ARGS, programs={}, runs=[], verdict="incomplete")
    try:
        with tempfile.TemporaryDirectory(prefix="e02-paired-") as tmp:
            cache = Path(tmp) / "modules"
            programs = {k: prepare(Path(tmp)/k, app["builds"][k], report["programs"], k, cache=cache)
                        for k in PAIRS}
            for n, seq in enumerate(PLAN):
                for key in seq:
                    report["runs"].append(exercise(report, programs[key], key, n))
        require(git("rev-parse", "HEAD").decode().strip() == head and not git("status", "--porcelain"),
                "checkout changed during comparison")
        report.update(ended=now(), comparisons=compare(report["runs"]))
        validate(dict(report, verdict="passed"), app, digest(args.application))
        report["verdict"] = "passed"
    finally:
        with out.open("x") as f:
            json.dump(report, f, indent=2, allow_nan=False)
            f.write("\n")


if __name__ == "__main__":
    main()
