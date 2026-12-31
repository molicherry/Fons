"""Run only the external application gap checks. See review_notebook.py for A case reuse."""

import argparse
from datetime import datetime, timezone
import hashlib
import json
import os
from pathlib import Path
import platform
import re
import shutil
import subprocess
import tempfile

from notebook_build import APP, ROOT, Consumer, digest, git, require
from notebook_client import Book, entry, state
from notebook_checks import browser_trial, idle, isolation, upgrade, workload
from review_notebook import BASELINE, LATEST, cases, pairs, review

TESTS = ("Hosts", "Ingress", "Batch", "Pressure")
NAMES = ["TestIndependent" + s for s in TESTS]
PROFILES = ("headless", "web")


def now():
    return datetime.now(timezone.utc).isoformat()


def default_program(root, baseline=BASELINE):
    """Match the F2a executable, including its ordered list of packages."""
    binary = root / "default"
    env = dict(os.environ, GOTOOLCHAIN="local", GOWORK="off", GOPROXY="off", GOFLAGS="", GOENV="off")
    deps = subprocess.check_output(["go", "list", "-buildvcs=false", "-deps", "./cmd/fons"], cwd=ROOT, env=env)
    subprocess.run(["go", "build", "-trimpath", "-buildvcs=false", "-ldflags=-s -w", "-o", binary, "./cmd/fons"],
                   env=env, cwd=ROOT, check=True, timeout=300)
    result = dict(bytes=binary.stat().st_size, sha256=digest(binary), packages=len(deps.splitlines()),
                  packages_sha256=hashlib.sha256(deps).hexdigest())
    require(result == baseline, "default program changed")
    return result


def build_set(root, head, report, *, cross_build=False):
    binaries, projects = {}, {}
    cache = root / "modules"
    for key, (app, sdk) in pairs(head).items():
        project = projects[key] = Consumer(root / key, app, sdk, cache=cache)
        report["builds"][key] = project.record
        for profile in PROFILES if key == LATEST else ("headless",):
            binaries[key, profile] = project.build(profile)
        if cross_build:
            # The F4 Linux reproduction compares Windows bytes without executing them.
            continue
        headless = binaries[key, "headless"]
        if key in ("21", "31", "41"):
            db = root / ("incompatible-" + key) / "book.db"
            Book(headless, db, create=True, refuse="UNSUPPORTED_VERSION")
            require(not list(db.parent.iterdir()), "incompatible SDK took ownership")
            project.record["startup"] = "UNSUPPORTED_VERSION"
        if key == "12":
            db = root / "compatible" / "book.db"
            with Book(headless, db, create=True) as book:
                require(book.info["sdk"] == "go/preview.2" and book.info["revision"] == 1, "wrong SDK")
                saved = book.write(entry("compat", "previous source"))
            with Book(headless, db) as book:
                require(book.query("compat") == saved["value"], "old source restart")
            require(len(state(db)["receipts"]) == 1, "old application effect")
            project.record["startup"] = "reopened"
        require(project.locks() == project.record["locks"], "modified Go lock")
    return projects[LATEST], binaries


def run_tests(project, *args):
    try:
        return project.go("test", "-mod=readonly", *args)
    except (subprocess.CalledProcessError, subprocess.TimeoutExpired) as exc:
        # Client output can include private paths, tokens and application data.
        out = exc.output or ""
        if isinstance(out, bytes):
            out = out.decode(errors="replace")
        names = set(re.findall(r"^--- FAIL: (Test\w+) ", out, re.M)) & set(NAMES + ["TestIndependentLoad"])
        locations = set(re.findall(r"^\s*((?:notebook|load)_test\.go:[0-9]{1,5}):", out, re.M))
        mode = r"(?:batch|single|mixed|burst)"
        causes = set(re.findall(rf": (budget {mode}-[012]|{mode} incomplete)$", out, re.M))
        if "no space left on device" in out.lower() or "not enough space on the disk" in out.lower():
            causes.add("disk full")
        try:
            free = str(shutil.disk_usage(project.cwd).free)
        except OSError:
            free = "unknown"
        stage = "race" if "-race" in args else "load"
        details = [f"Notebook {stage} failed", f"free_bytes={free}", *sorted(names | locations | causes)[:16]]
        exc.add_note(", ".join(details))
        raise


def exercises(project, root):
    """Exercise the pinned consumer's own tests with its own locks."""
    env = project.env
    env.pop("NOTEBOOK_EVIDENCE", None)
    for tags in ([], ["-tags=fons_web"]):
        project.go("vet", "-mod=readonly", *tags, "./...")
    checked = run_tests(project, "-race", "-count=3", "-timeout=120s", "-v",
                        "-run", "^TestIndependent(" + "|".join(TESTS) + ")$", ".")
    passed = re.findall(r"^--- PASS: (Test\w+) ", checked, re.M)
    require(sorted(passed) == sorted(NAMES * 3), "race or skipped tests")
    env["NOTEBOOK_EVIDENCE"] = str(root)
    output = run_tests(project, "-count=1", "-timeout=120s", "-v", ".")
    live = sorted(re.findall(r"^--- PASS: (Test\w+) ", output, re.M))
    require(live == sorted(NAMES + ["TestIndependentLoad"]) and "SKIP:" not in output, "application tests")
    delay = re.findall(r"held=32 rejected=1 rejection_us=(\d+) resumed=1", output)
    require(len(delay) == 1 and 0 <= int(delay[0]) < 1_000_000, "pressure")
    require(project.locks() == project.record["locks"], "tests modified Go lock")
    return dict(race={name: passed.count(name) for name in NAMES}, measured=live, vet=list(PROFILES),
                pressure=dict(held=32, rejected=1, rejection_us=int(delay[0]), resumed=1))


def measure(root, report, browser):
    def area(name):
        p = root / name
        p.mkdir(mode=0o700)
        return p

    print("Checking four applications with both SDKs and the previous deployed executable", flush=True)
    project, paths = build_set(root, report["commit"], report)
    report["default"] = default_program(root)
    programs = {p: paths[LATEST, p] for p in PROFILES}
    print("Checking separate module tests, load, receipts and retry", flush=True)
    work = area("tests")
    report["tests"] = exercises(project, work)
    report["workload"] = workload(work)
    report["samples"] = json.loads((work / "load.json").read_bytes())
    print("Checking interrupted upgrades, isolation and client handoff", flush=True)
    report["upgrade"] = upgrade(area("upgrade"), paths["11", "headless"], paths["22", "headless"],
                                paths["3p", "headless"], paths["32", "headless"], programs["headless"])
    report["peers"] = isolation(area("peers"), programs["headless"])
    report["presentation"] = browser_trial(root / "react", programs["web"], browser)
    print("Measuring three quiet pairs", flush=True)
    report["idle"] = []
    idle(area("quiet"), programs, report["idle"])


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--out", required=True, type=Path, help="new report outside the repository")
    parser.add_argument("--browser", default=os.environ.get("FONS_F2_BROWSER", "chromium"))
    args = parser.parse_args()
    out = args.out.resolve()
    require(not out.exists() and not out.is_relative_to(ROOT), "new external report required")
    out.parent.mkdir(parents=True, exist_ok=True)
    browser = shutil.which(args.browser)
    require(browser and platform.system() == "Linux" and platform.machine() == "x86_64", "Linux amd64 with Chromium")
    head = git("rev-parse", "HEAD").decode().strip()
    require(not git("status", "--porcelain"), "clean checkout required")
    go = subprocess.check_output(["go", "version"], cwd=ROOT, text=True).strip()
    require(go == "go version go1.26.0 linux/amd64", "Go toolchain")
    report = dict(schema="fons.independent/v3", commit=head, platform="linux/amd64", go=go, gomaxprocs=4,
                  module=APP, builds={}, cases=cases(), started=now(), verdict="incomplete")
    try:
        with tempfile.TemporaryDirectory(prefix="independent-") as scratch:
            measure(Path(scratch).resolve(), report, browser)
        require(git("rev-parse", "HEAD").decode().strip() == head and not git("status", "--porcelain"),
                "checkout changed during check")
        report["ended"] = now()
        review(dict(report, verdict="passed"), head)
        report["verdict"] = "passed"
    finally:
        with out.open("x") as f:
            json.dump(report, f, indent=2, allow_nan=False)
            f.write("\n")
    print("E01-E08 consumer checks passed", flush=True)


if __name__ == "__main__":
    main()
