"""Check reviewable Go preview deltas and link the already scoped native plugin qualifications."""

import json
import os
import subprocess

from delivery import sha
from notebook_build import Consumer, FLAGS, MODULE, ROOT, digest, require
from notebook_client import Book, entry, state
import preview
import review_notebook as history

POLICY = ROOT / "tests/f4/sdk-policy.json"
GO = MODULE + "/sdk/go"
HOST = MODULE + "/sdk/host"
WEB = HOST + " (fons_web)"


def policy():
    p = preview.read(POLICY)
    require(p["schema"] == "fons.sdk-preview-policy/v1" and p["source"] == preview.SOURCE and
            p["public_go_freeze"] is False and p["public_release"] is False and
            p["targets"] == ["linux/amd64", "windows/amd64"], "preview scope")
    g = p["go"]
    require(g["module"] == MODULE and g["version"] == "go1.26.0" and ROOT / g["api"] == preview.LOCK and
            g["protocols"] == ["go/preview.1", "go/preview.2"] and g["upgrades"] == ["11", "22", "3p", "42"]
            and g["incompatible_web"] == "41", "Go compatibility policy")
    return p


def api_delta(previous, prior, candidate):
    """Compare every compiled entry, including order. Allow one reviewed constant and Web additions."""
    require(candidate == prior, "changed exports inside go/preview.2")
    old = json.loads(previous)
    new = json.loads(candidate)
    require(set(new) == set(old) == {GO, HOST, WEB} and old[HOST] == new[HOST] and
            old[WEB] == [] and len(new[WEB]) == 19, "changed assembly or optional Web scope")
    marker = "const " + GO + '.SDK untyped string = "go/preview.'
    require(old[GO].count(marker + '1"') == 1, "unexpected historical protocol")
    old[GO][old[GO].index(marker + '1"')] = marker + '2"'
    require(new[GO] == old[GO], "changed common Go contracts")
    return dict(contracts=len(new[GO]), assembly=len(new[HOST]), web_additions=len(new[WEB]),
                previous_sha256=sha(previous), prior_sha256=sha(prior), candidate_sha256=sha(candidate))


def plugins(p):
    """Check the actual content first, then its original native A06/A08 evidence."""
    proc, web = p["processor"], p["web"]
    require(proc["build_tag"] == "fons_wasm" and web["build_tag"] == "fons_web", "optional profile")
    locks = [ROOT / proc["lock"], ROOT / web["lock"]]
    abi, ui = map(preview.read, locks)
    require(proc["version"] == abi["abi"] == "processor/v1" and
            web["version"] == ui["runtime"]["versions"]["web_sdk"] == "1.0.0", "plugin profile")
    for lock in (abi, ui):
        require(all(digest(ROOT / f) == h for f, h in lock["sha256"].items()), "changed plugin input")
    proc_pin, web_pin = map(digest, locks)
    profiles = {}
    for target in p["targets"]:
        folder = preview.EVIDENCE / target.split("/")[0]
        a, b, c = (preview.read(folder / (name + ".json")) for name in ("f2a", "f2", "f3"))
        require(all(d["commit"] == preview.SOURCE and d["verdict"] == "passed" and
                    d["go"] == "go version go1.26.0 " + target for d in (a, b, c)), "wrong native profile")
        observed = a["abi"]
        require(observed["profile_sha256"] == proc_pin and observed["abi"] == abi["abi"] and
                observed["schema_sha256"] == abi["sha256"]["docs/contracts/processor-v1.schema.json"] and
                observed["vectors_sha256"] == abi["sha256"]["docs/contracts/examples/processor-v1.vectors.json"],
                "processor evidence")
        require(b["web_v1_sha256"] == web_pin and b["artifacts"] == ui["artifacts"]
                and b["sdk_tests"] == ui["sdk_cases"], "Web evidence")
        require(c["go_api_sha256"] == digest(preview.LOCK), "Go API evidence")
        profiles[target] = {k: observed[k] for k in ("guest_sha256", "cases", "accepted_documents", "rejected_documents")}
    require(profiles["linux/amd64"] == profiles["windows/amd64"], "guest or vectors differ")
    return dict(processor=dict(profile_sha256=proc_pin, **profiles["linux/amd64"]),
                web=dict(lock_sha256=web_pin, artifacts=ui["artifacts"], sdk_cases=len(ui["sdk_cases"])))


def transitions(p, app):
    # Use the original E verifier, including exact app, SDK zip, module sums,
    # executable graph, receipt and rollback checks. Keep the A reports intact.
    history.review(app, preview.SOURCE)
    builds = app["builds"]
    expected = {k: v["startup"] for k, v in builds.items() if "startup" in v}
    require(expected == {"12": "reopened", "21": "UNSUPPORTED_VERSION", "31": "UNSUPPORTED_VERSION",
                         "41": "UNSUPPORTED_VERSION"}, "SDK admission")
    expected.update({"11": "original", "22": "upgrade", "32": "fresh-slot",
                     "3p": "preserved-upgrade", "42": "packaged-upgrade"})
    require(p["go"]["transitions"] == expected and set(builds) == expected.keys(), "application matrix")
    pins = [app["upgrade"]["before_pin"]] + [x["program"] for x in app["upgrade"]["upgrades"]]
    require(pins == ["sha256:" + builds[k]["profiles"]["headless"]["sha256"] for k in p["go"]["upgrades"]],
            "unreviewed upgrade path")
    return {k: dict(app=b["app"], sdk=b["sdk"]["version"], result=expected[k]) for k, b in builds.items()}


def compile_checks(root, p, app, target):
    tool = root / ("api.exe" if os.name == "nt" else "api")
    subprocess.run(["go", "build", "-mod=readonly", "-o", tool, "./tests/f4/api"], cwd=ROOT, check=True, timeout=300)
    snapshots = []
    # Load actual compiled package exports via each external project's module
    # resolution. The SDK never comes from a workspace or shared module cache.
    def consumer(key):
        record = app["builds"][key]
        project = Consumer(root / key, record["app"], record["sdk"]["commit"], cache=root / "modules")
        require(all(project.record[k] == record[k] for k in ("app", "sdk", "locks", "source_lock", "sdk_checksums")),
                "unreviewed template or module " + key)
        return project

    for key in ("11", "3p", "42"):
        project = consumer(key)
        snapshots.append(subprocess.check_output([tool, "-dir", project.cwd, "-print"], env=project.env,
                                                  cwd=ROOT, timeout=300))
        require(project.locks() == project.record["locks"], "API check changed template locks")
    delta = api_delta(*snapshots)
    require(delta["previous_sha256"] == p["go"]["previous_api_sha256"] and
            snapshots[-1] == preview.LOCK.read_bytes(), "API pin mismatch")

    # E08 uses pair 32 to reject a same-revision replacement. Verify what
    # that same executable can do with a fresh slot.
    current = consumer("32")
    program = current.build("headless")
    db = root / "fresh" / "book.db"
    with Book(program, db, create=True) as opened:
        require(opened.info["revision"] == 3 and opened.info["sdk"] == "go/preview.2", "rebuilt application 3")
        stored = opened.write(entry("three", "rebuilt"))
    with Book(program, db) as reopened:
        require(reopened.query("three") == stored["value"], "rebuilt application restart")
    require(len(state(db)["receipts"]) == 1, "rebuilt application receipt")

    # Reject the incompatible Web source for the precise missing symbols.
    # A failed download or toolchain error must not count as incompatibility.
    old = consumer(p["go"]["incompatible_web"])
    old_cli = old.build("headless")
    result = subprocess.run(["go", "build", *FLAGS, "-tags=fons_web", "-o", root / "unsupported", "."],
                            cwd=old.cwd, env=old.env, capture_output=True, timeout=300)
    require(result.returncode != 0 and b"undefined: host.WebOptions" in result.stderr and
            b"undefined: host.OpenWeb" in result.stderr and not (root / "unsupported").exists()
            and old.locks() == old.record["locks"], "old SDK Web rejection")
    binaries = {"32": digest(program), "41": digest(old_cli)}
    if target == "linux/amd64":
        require(all(app["builds"][k]["profiles"]["headless"]["sha256"] == h for k, h in binaries.items()),
                "SDK probe used different binaries")
    return dict(api=delta, headless=binaries, fresh_32="reopened", web_41="missing WebOptions and OpenWeb")
