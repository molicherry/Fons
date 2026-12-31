"""Carry the shipped Releasebook data forward on an isolated copy using the live SDK."""

import json
from pathlib import Path
import shutil
import subprocess
import sys

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "tooling"))

import artifacts
import operations
from exercises import OS, EXE, require, service, sha


def build(project, dest, env, module):
    flags = ["go", "build", "-mod=readonly", "-trimpath", "-buildvcs=false", "-ldflags=-s -w"]
    subprocess.run([*flags, "-o", dest, "."], cwd=project, env=env, check=True, timeout=360)
    info = artifacts.parse(subprocess.check_output(["go", "version", "-m", "-json", dest], env=env, timeout=60))
    main = "example.org/fons/releasebook"
    deps = artifacts.dependency_set(artifacts.read(artifacts.INVENTORY), OS, main,
                                    (module["version"], module["sum"]))
    artifacts.check_info(info, OS, main, deps, "0")


def exercise(work, project, env, prior, selection, proxy, *, fixtures, reference):
    work = work / "pilot-handoff"
    work.mkdir()
    previous = work / "pilot-original"
    previous.mkdir()
    for path in operations.PILOT.iterdir():
        if path.suffix == ".go" or path.name in ("go.mod", "go.sum", "fons.json"):
            shutil.copyfile(path, previous / path.name)
    operations.revision(previous, 1)
    env = dict(env, CGO_ENABLED="0")
    pin = json.loads(subprocess.check_output(["go", "mod", "download", "-json", "fons.dev/fons"], cwd=previous,
                      env=dict(env, GOPROXY=proxy.as_uri()), timeout=120))
    require(pin["Version"] == prior["version"] and pin["Sum"] == prior["sum"]
            and sha(Path(pin["Zip"])) == prior["zip_sha256"], "wrong retained SDK")
    old, new = (work / ("releasebook-r" + n + EXE) for n in ("1", "2"))
    build(previous, old, env, prior)
    require(sha(old) == artifacts.PROGRAMS[OS], "revision 1 differs from the shipped kit")
    build(project, new, env, selection)
    second = work / ("rebuilt" + EXE)
    build(project, second, env, selection)
    require(sha(new) == sha(second) != sha(old), "pilot rebuild drift")

    rows = artifacts.read(project / operations.INPUTS)
    require(len(rows) == 12 and rows == artifacts.read(operations.PILOT / operations.INPUTS), "pilot inputs")
    isolated = operations.ledger_credentials()
    original, target, fallback = (work / (name + ".db") for name in ("initial", "upgraded", "rollback"))
    with service([old, "-db", original, "-create"], work, isolated) as pipe:
        receipts = operations.intake(pipe, isolated, rows)
    operations.db_check(original, 1, len(rows), 0)
    original_pin = sha(original)

    def copy_database(destination):
        wal = Path(str(original) + "-wal")
        require(not destination.exists() and (not wal.exists() or wal.stat().st_size == 0)
                and sha(original) == original_pin, "uncheckpointed or modified rollback point")
        shutil.copyfile(original, destination)
        require(sha(destination) == original_pin, "rollback copy drift")

    def refuse(binary, *flags):
        proc = subprocess.run([binary, "-db", target, "-check", *flags], cwd=work, env=isolated,
                              capture_output=True, timeout=60)
        require(proc.returncode == 1 and not proc.stdout and proc.stderr.startswith(b"UNSUPPORTED_VERSION "),
                "unexpected Releasebook selection")

    copy_database(target)
    refuse(new, "-upgrade-from", "sha256:" + "0"*64)
    operations.db_check(target, 1, len(rows), 0)
    with service([new, "-db", target, "-upgrade-from", "sha256:" + sha(old)], work, isolated) as pipe:
        operations.check_ledger(pipe, isolated, rows, receipts, {})
        reviewed = {rows[0]["run_id"]: operations.classify(
            pipe, isolated, rows[0], "flagged", "Isolated SDK migration exercise")}
    refuse(old)
    with service([new, "-db", target], work, isolated) as pipe:
        operations.check_ledger(pipe, isolated, rows, receipts, reviewed)
    operations.db_check(target, 2, len(rows), 1)
    copy_database(fallback)
    with service([old, "-db", fallback], work, isolated) as pipe:
        operations.check_ledger(pipe, isolated, rows, receipts, {})
    operations.db_check(fallback, 1, len(rows), 0)
    require(sha(original) == original_pin, "original Releasebook database changed")
    report = dict(previous=sha(old), current=sha(new), prior_sdk=prior["version"], sdk=selection["version"],
                receipts_before=len(rows), receipts_after=len(rows)+1, rollback_receipts=len(rows),
                retained_original=True, upgraded_index_used=True, mismatched_pin_refused=True,
                downgrade_refused=True, primary_reopened=True, reproducible=True, public_release=False)
    if fixtures is not None:
        import installed_upgrade
        print("Checking the exact package change with the native installer", flush=True)
        report["installed"] = installed_upgrade.exercise(
            work / "installer", reference, fixtures, [previous, project], [old, new], rows, selection)
    return report
