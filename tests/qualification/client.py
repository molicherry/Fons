"""Test module identity and an application handoff using only the external caller."""

import json
import os
import shutil
import subprocess

import modules
import notebook
import preview
from notebook_build import Consumer, ROOT, digest, require
from notebook_client import Book, PUT, entry, state
from review_notebook import PREVIOUS


def api_tests(root, project):
    tool = root / ("api.exe" if os.name == "nt" else "api")
    subprocess.run(["go", "build", "-mod=readonly", "-buildvcs=false", "-o", tool, "./tests/f4/api"],
                   cwd=ROOT, check=True, timeout=300)
    subprocess.run([tool, "-dir", project.cwd], cwd=ROOT, env=project.env, check=True, timeout=300)
    for source in (modules.HERE / "testdata").glob("*_test.go"):
        shutil.copyfile(source, project.cwd / source.name)
    tests = {}
    for profile in ("headless", "web"):
        web = profile == "web"
        expected = notebook.NAMES + ["TestProtocolAdmission"] + (["TestWebProtocolAdmission"] if web else [])
        tags = ["-tags=fons_web"] if web else []
        out = project.go("test", "-mod=readonly", "-count=1", "-json", "-timeout=120s",
                         "-run", "^(" + "|".join(expected) + ")$", *tags, ".")
        events = [json.loads(x) for x in out.splitlines()]
        passed = sorted(e["Test"] for e in events if "Test" in e and e["Action"] == "pass")
        require(passed == sorted(expected) and not any(e["Action"] == "skip" for e in events),
                "independent client tests " + profile)
        tests[profile] = passed
    require(project.locks() == project.record["locks"], "API tests changed locks")
    return tests


def restart(root, program, revision):
    db = root / "book.db"
    with Book(program, db, create=True) as b:
        require(b.info["revision"] == revision and b.info["sdk"] == "go/preview.2", "wrong consumer")
        written = b.write(entry("original", "record"))
    with Book(program, db) as b:
        require(b.query("original") == written["value"], "restart lost a write")
    require(len(state(db)["receipts"]) == 1, "unexpected receipt count")


def handoff(root, sparse, repacked, rebuilt, next_app):
    """Never treat an unchanged Go export list as permission to reselect revision 4."""
    old = root / "original" / "book.db"
    data = entry("receipt", "preserved")
    with Book(sparse, old, create=True) as b:
        saved = b.write(data)
    pin = "sha256:" + digest(sparse)
    prior, backup = state(old), digest(old)

    def copy(name):
        path = root / name / "book.db"
        path.parent.mkdir(mode=0o700)
        shutil.copyfile(old, path)
        return path

    for name, wrong in (("full-4", repacked), ("new-4", rebuilt)):
        path = copy(name)
        Book(wrong, path, refuse="UNSUPPORTED_VERSION")
        Book(wrong, path, upgrade=pin, refuse="UNSUPPORTED_VERSION")
        after = state(path)
        require(all(after[k] == prior[k] for k in prior if k != "epoch"), "refusal changed application data")

    slot = copy("trial-5")
    with Book(next_app, slot, upgrade=pin) as book:
        require(book.info["revision"] == 5 and book.info["sdk"] == "go/preview.2", "successor")
        require(book.send("invoke", PUT, data, saved["operation_id"]) == saved, "receipt replay")
        second = book.write(entry("trial", "isolated"))
    Book(sparse, slot, refuse="UNSUPPORTED_VERSION")
    with Book(next_app, slot) as book:
        require(book.query("trial") == second["value"] and book.query("receipt") == saved["value"], "restart")
    after = state(slot)
    require(len(after["records"]) == len(after["receipts"]) == 2 and
            all(after[k] == prior[k] for k in ("contracts", "windows", "catalog")) and
            len(after["releases"]) == 2 and
            all(row[1] == "sha256:" + digest(next_app) for row in after["releases"]), "selection or data drift")
    require(digest(old) == backup, "original slot changed")
    # Reopen a copy of the unmodified rollback point. The isolated trial
    # writes are not post-cutover traffic and must not appear on this copy.
    rollback = copy("rollback")
    with Book(sparse, rollback) as book:
        require(book.query("receipt") == saved["value"], "rollback lost original")
    restored = state(rollback)
    require(all(restored[k] == prior[k] for k in prior if k != "epoch"), "bad rollback")


def qualify(root, policy, proxy, preview_sha):
    old, new = policy["historical"], policy["candidate"]
    sparse = Consumer(root / "s", preview.SOURCE, preview.SOURCE)
    original = sparse.build("headless")
    if preview_sha is not None:
        require(digest(original) == preview_sha, "unexpected sparse executable")
    other = modules.consumer(root / "r", preview.SOURCE, proxy, old, root / "cache-old")
    repacked = other.build("headless")
    sparse_sum = sparse.record["sdk_checksums"][0].split()[-1]
    require(other.record["sdk_checksums"][1] == sparse.record["sdk_checksums"][1] and
            other.locks()["go.mod"] == sparse.locks()["go.mod"], "mod changed during repack")
    modules.reject_mix(root / "deny-full", sparse, proxy, old["sum"])
    modules.reject_mix(root / "deny-sparse", other, root / "s/proxy", sparse_sum)
    restart(root / "historical", repacked, 4)

    cache = root / "cache-new"
    previous = modules.consumer(root / "p", PREVIOUS, proxy, new, cache)
    restart(root / "legacy", previous.build("headless"), 1)
    current = modules.consumer(root / "c", preview.SOURCE, proxy, new, cache)
    rebuilt = current.build("headless")
    web = current.build("web")
    tests = api_tests(root, current)
    restart(root / "rebuilt", rebuilt, 4)
    trial = modules.consumer(root / "n", preview.SOURCE, proxy, new, cache, successor=True)
    successor = trial.build("headless")
    programs = {k: digest(path) for k, path in (("sparse", original), ("full", repacked), ("candidate", rebuilt),
                                              ("successor", successor), ("web", web))}
    require(len(set(programs.values())) == len(programs), "lost program identity")
    handoff(root, original, repacked, rebuilt, successor)
    return dict(sparse_sum=sparse_sum, rejected_checksums=["full-as-sparse", "sparse-as-full"],
                api_sha256=digest(preview.LOCK), locks=current.locks(), programs=programs, tests=tests,
                fresh_restarts=["previous-1", "historical-4", "candidate-4"], refused_replacements=2,
                exercise_only=dict(revision=5, replays=1, receipts=2, rollback_receipts=1))
