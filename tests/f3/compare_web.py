"""Measure consecutive 32-client Web-only writes on Linux amd64 after F2."""

import argparse
from datetime import datetime, timezone
import json
import os
from pathlib import Path
import platform
import subprocess
import tempfile

from compare_workspace import ROOT, REVIEW, archive, check, digest

PREVIOUS = "ea8577e4134f46c741b38928c6e97106e0577ffb"
RECOVERY = "a828c09b28583a789c6293afdeb77cafe96174e2"
ATTACHED = "68dabfc12f7382daa72334c3b805b9c1ee97c842"
ATTACHED_DIR = "amd64-attached-20261227"
FLAGS = ["-trimpath", "-buildvcs=false"]
CLIENT_TAGS = "fons_web,fons_data,fons_web_series"


def now():
    return datetime.now(timezone.utc).isoformat()


def read(path):
    return json.loads(path.read_bytes())


def run(root, args, env):
    return subprocess.check_output(args, cwd=root, env=env, text=True).strip()


def build_servers(root, report, prior, current, env, *, profile, tags):
    """Rebuild and check both workspace executables against their F2 parents."""
    old = root / "src"
    archive(old, report["previous"])
    for label, source, ref in (("previous", old, prior), ("candidate", ROOT, current)):
        binary = root / label
        run(source, ["go", "build", *FLAGS, "-tags", tags, "-ldflags=-s -w",
                     "-o", binary, "./cmd/fons-workspace"], env)
        report["binaries"][label] = digest(binary)
        check(report["binaries"][label] == ref["binaries"][profile]["sha256"], label + " executable")


def build_pair(root, report, prior, current, env, *, profile, tags, client_tags, baseline_client=False):
    """Build both pinned workspace programs and a single shared load client."""
    build_servers(root, report, prior, current, env, profile=profile, tags=tags)
    client = root / "client"
    # The test executable itself imports the Host. Optionally keep its
    # complete dependency graph on the measured baseline as well.
    source = root / "src" if baseline_client else ROOT
    run(source, ["go", "test", "-c", *FLAGS, "-tags", client_tags, "-o", client, "./tests/f2"], env)
    report["client_sha256"] = digest(client)
    return client


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--out", type=Path, required=True, help="new external JSON file")
    parser.add_argument("--f2", type=Path, required=True, help="native F2 output directory for this checkout")
    parser.add_argument("--calibration", action="store_true", help="test the setup on one pair only")
    baseline = parser.add_mutually_exclusive_group()
    baseline.add_argument("--recovery-baseline", action="store_true", help="use the a828c09 recovery baseline")
    baseline.add_argument("--attached-baseline", action="store_true", help="use the 68dabfc baseline")
    args = parser.parse_args()
    previous, folder = PREVIOUS, "amd64-stability-20261225"
    if args.recovery_baseline:
        previous, folder = RECOVERY, "amd64-recovery-20261226"
    if args.attached_baseline:
        previous, folder = ATTACHED, ATTACHED_DIR
    out = args.out.resolve()
    env = dict(os.environ, GOTOOLCHAIN="local", GOMAXPROCS="4", FONS_WEB_BUILDS="1", FONS_F2_ACCEPT="1")
    check(platform.system() == "Linux" and platform.machine() == "x86_64" and
          not out.exists() and not out.is_relative_to(ROOT), "use Linux amd64 and a new external file")
    check(run(ROOT, ["go", "version"], env) == "go version go1.26.0 linux/amd64", "Go toolchain")
    head = run(ROOT, ["git", "rev-parse", "HEAD"], env)
    check(not run(ROOT, ["git", "status", "--porcelain"], env), "clean checkout required")
    current = read(args.f2 / "report.json")
    budget = ROOT / "tests/f2/budget.json"
    check(current["verdict"] == "passed" and current["system"] == "linux" and current["commit"] == head
          and current["budget_sha256"] == digest(budget), "run F2 first")
    # Some early Web executables were unchanged at PREVIOUS. Verify the
    # two executable hashes before starting either Host.
    prior = read(ROOT / "docs/evidence/f3" / folder / "linux/f2.json")
    check(prior["artifacts"] == current["artifacts"] and
          prior["budget_sha256"] == current["budget_sha256"], "changed Web fixtures")
    for project, release in current["artifacts"].items():
        check(read(ROOT / project / "dist/pin.json")["release"] == release, "rebuild F2 artifacts")
    sources = {p: digest(ROOT / p) for p in REVIEW["WEB_SERIES_INPUTS"]}
    report = dict(schema="fons.web-series/v1", platform="linux/amd64", gomaxprocs=4,
                  previous=previous, candidate=head, calibration=args.calibration,
                  artifacts=current["artifacts"], budget_sha256=digest(budget),
                  inputs=sources, binaries={}, runs=[], verdict="incomplete")
    with tempfile.TemporaryDirectory(prefix="web-series-") as scratch:
        root = Path(scratch)
        client = build_pair(root, report, prior, current, env, profile="web",
                            tags="fons_web", client_tags=CLIENT_TAGS)
        order = REVIEW["WEB_SERIES_ORDER"]
        if args.calibration:
            order = order[:2]
        try:
            for i, label in enumerate(order, 1):
                dest = root / str(i)
                dest.mkdir()
                t = now()
                result = subprocess.run([client, "-test.run=^TestWebSeries$", "-test.timeout=3m", "-test.count=1"],
                                        cwd=ROOT / "tests/f2", timeout=195,
                                        env=dict(env, FONS_F2_REPORT=str(dest), FONS_F2_WEB_BIN=str(root / label)))
                row = dict(build=label, started=t, ended=now(), exit=result.returncode)
                report["runs"].append(row)
                if result.returncode and (dest / "rejected.json").is_file():
                    row["rejected_batches"] = read(dest / "rejected.json")
                result.check_returncode()
                row["result"] = read(dest / "series.json")
                row["sha256"] = digest(dest / "series.json")
                print(i, label, row["ended"], flush=True)
            check(head == run(ROOT, ["git", "rev-parse", "HEAD"], env) and
                  not run(ROOT, ["git", "status", "--porcelain"], env), "checkout changed")
            REVIEW["web_series"](dict(report, verdict="passed"), prior, current, sources,
                                 read(budget)["smoke"], args.calibration, previous, intervals=True)
            report["verdict"] = "passed"
        finally:
            with out.open("x") as f:
                json.dump(report, f, separators=(",", ":"))
                f.write("\n")


if __name__ == "__main__":
    main()
