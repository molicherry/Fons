"""Verify the two private RC archives with only their extracted programs and new external clients."""

import argparse
from datetime import datetime, timezone
import json
import os
from pathlib import Path
import runpy
import shutil
import sys
import tempfile

import candidate
from exercises import EXE, OS, ROOT, command, developer, require, sha
import lifecycle
import operations
import prepare
import starters
import verify_rc


def executable():
    if OS == "windows":
        names = [Path(os.environ[key]) / name for key in ["ProgramFiles", "ProgramFiles(x86)"]
                 for name in ("Google/Chrome/Application/chrome.exe", "Microsoft/Edge/Application/msedge.exe")]
    else:
        names = [Path(p) for p in (shutil.which("google-chrome"), shutil.which("chromium")) if p]
    for path in names:
        if path.is_file():
            return str(path)
    raise RuntimeError("native Chrome, Chromium or Edge required")


def run(work):
    browser = executable()
    machine = runpy.run_path(str(ROOT / "tests/qualification/native.py"))["host"](work)
    require(machine["target"] == OS + "/amd64", "native amd64 required")
    folder = work / "archives"
    folder.mkdir()
    print("Building private kits for", machine["target"], flush=True)
    rc = candidate.build(work, folder, OS)
    kit = work / "developer kit"
    runtime = work / "runtime kit"
    packages = sorted((runtime / "applications").glob("*.zip"))
    require(len(packages) == 2 and {p.name: sha(p) for p in packages} == rc["applications"], "runtime inventory")
    require(sha(runtime / "bin" / ("fons-install" + EXE)) == rc["programs"]["fons-install"], "installer inventory")
    require(not (runtime / "share/proxy").exists() and not (runtime / "bin" / ("fons" + EXE)).exists(),
            "development tool in runtime")
    sample = kit / "examples/releasebook"
    require(developer(kit, sample, "doctor")["ok"], "shipped pilot sources")
    rebuilt = developer(kit, sample, "package", "--out", work / "rebuilt.zip")
    require(rebuilt["sha256"] == sha(packages[1]), "shipped pilot sources changed")
    tests = starters.exercise(kit, work, browser)
    rows = json.loads((sample / operations.INPUTS).read_bytes())
    print("Testing releasebook intake, review and migration", flush=True)
    pilot = operations.observe(runtime, work, packages, rows)
    pilot["operator"] = operations.operator_checks(runtime, work, packages[1], rows)
    print("Testing installation and recovery", flush=True)
    maintenance = lifecycle.exercise(kit, work, packages)
    maintenance["interruptions"] = lifecycle.crash_checks(work, packages)
    maintenance["web"] = lifecycle.web_upgrade(kit, work, browser)
    maintenance["installed"] = lifecycle.installed_starters(runtime, work)
    return dict(machine=machine, candidate=rc, development=tests, maintenance=maintenance, pilot=pilot)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--out", type=Path, required=True)
    args = parser.parse_args()
    destination = args.out.resolve()
    require(ROOT not in destination.parents and not destination.exists(), "new report outside checkout")
    source = prepare.preview.checkout()
    start = datetime.now(timezone.utc).isoformat()
    with tempfile.TemporaryDirectory(prefix="apps-") as tmp:
        result = run(Path(tmp).resolve())
    require(prepare.preview.checkout() == source, "dirty checkout after acceptance")
    report = dict(schema="fons.application-acceptance/v1", source=source, started_utc=start,
                  finished_utc=datetime.now(timezone.utc).isoformat(), result="passed", **result)
    if os.getenv("GITHUB_ACTIONS") == "true":
        require(os.environ["GITHUB_SHA"] == source, "runner commit")
        report["ci"] = dict(run=int(os.environ["GITHUB_RUN_ID"]), attempt=int(os.environ["GITHUB_RUN_ATTEMPT"]))
    system = "windows" if OS == "windows" else report["machine"]["os"]
    verify_rc.check_native(report, system, source)
    data = candidate.canonical(report)
    require(len(data) < 32768, "unexpected report size")
    with destination.open("xb") as f:
        f.write(data)
    print("Verified private RC", sha(destination))


if __name__ == "__main__":
    main()
