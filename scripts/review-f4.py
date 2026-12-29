"""Check pinned F4 evidence and rehearse private amd64 staging. No network operations or publication."""

import argparse
from copy import deepcopy
import io
import json
import os
from pathlib import Path
import platform
import re
import runpy
import subprocess
import sys
import tempfile
import zipfile

ROOT = Path(__file__).resolve().parents[1]
sys.path[:0] = [str(ROOT / "tests/f3"), str(ROOT / "tests/f4")]

import compatibility as sdk
import delivery
import notebook
from notebook_build import digest, git, require
import preview
import review_notebook as history

EVIDENCE = ROOT / "docs/evidence/f4/amd64-preview-20261229"
REPORTS = {"linux.json", "windows.json", "windows-cross.json", "linux-sdk.json", "windows-sdk.json"}
SOURCES = (*preview.BUILD_INPUTS, "tests/f3", "tests/f4", "scripts/verify-f4.py",
           "scripts/verify-f4-sdk.py", "scripts/verify-f4-windows.py", "scripts/verify-licenses.py",
           ".github/workflows/f4-delivery.yml", "docs/f4-windows-guide.md", "docs/f4-windows-guide.zh-CN.md")
ARCHIVES = {system + "/amd64": "fons-" + preview.SOURCE[:7] + "-" + system + "-amd64.zip"
            for system in ("linux", "windows")}
BLOCKERS = ["distribution-license", "names-and-origins", "public-signing-and-revocation",
            "go-sdk-freeze", "minimum-os-and-service-matrix", "arm64-deferred", "physical-recovery"]
NAMESPACE = "fons-private-preview-v1"
IDENTITY = "fons-preview"


def read_bytes(path, limit=65536):
    require(path.is_file() and not path.is_symlink() and path.stat().st_size <= limit, "unexpected file " + path.name)
    with path.open("rb") as source:
        body = source.read(limit + 1)
    require(len(body) <= limit, "oversized input")
    return body


def canonical(raw):
    data = json.loads(raw)
    require(isinstance(data, dict) and delivery.encode(data) == raw, "non-canonical report")
    return data


def evidence(folder, pin, artifact=None):
    require(not folder.is_symlink() and {f.name for f in folder.iterdir()} == REPORTS | {"index.json"},
            "unexpected F4 report set")
    raw = read_bytes(folder / "index.json")
    require(delivery.sha(raw) == pin, "untrusted F4 index")
    index = canonical(raw)
    require(index["schema"] == "fons.f4-evidence/v1" and index["source"] == preview.SOURCE and
            index["f3"] == preview.INDEX and index["public_release"] is False, "wrong F4 revision or scope")
    bodies = {name: read_bytes(folder / name) for name in REPORTS}
    require({name: delivery.sha(data) for name, data in bodies.items()} == index["sha256"], "changed F4 reports")
    ci = index["ci"]
    require(ci["repository"] == "molicherry/Fons" and ci["branch"] == "feat/f2a-acceptance" and
            ci["workflow"] == ".github/workflows/f4-delivery.yml" and ci["conclusion"] == "success" and
            all(type(ci[k]) is int and ci[k] > 0 for k in ("run_id", "attempt", "job_id", "artifact_id")) and
            history.hexadecimal(ci["artifact_sha256"]) and history.hexadecimal(index["tooling"], 40), "CI reference")
    require(not git("diff", "--name-only", index["tooling"], "--", *SOURCES), "build or verification tool drift")
    if artifact is not None:
        data = read_bytes(artifact, 128 << 10)
        require(delivery.sha(data) == ci["artifact_sha256"], "wrong CI artifact")
        with zipfile.ZipFile(io.BytesIO(data)) as archive:
            require(sorted(archive.namelist()) == ["report.json", "sdk.json"] and
                    all(i.file_size <= 65536 for i in archive.infolist()) and
                    archive.read("report.json") == bodies["windows.json"] and
                    archive.read("sdk.json") == bodies["windows-sdk.json"], "wrong artifact payload")
    return index, {k: canonical(v) for k, v in bodies.items()}


def sdk_reports(reports, app, tooling):
    p = sdk.policy()
    matrix, plugins = sdk.transitions(p, app), sdk.plugins(p)
    candidate = preview.read(preview.LOCK)
    api = dict(contracts=len(candidate[sdk.GO]), assembly=len(candidate[sdk.HOST]),
               web_additions=len(candidate[sdk.WEB]), previous_sha256=p["go"]["previous_api_sha256"],
               prior_sha256=digest(preview.LOCK), candidate_sha256=digest(preview.LOCK))
    for system in ("linux", "windows"):
        pins = {k: (app["builds"][k]["profiles"]["headless"]["sha256"] if system == "linux"
                    else reports["windows.json"]["binaries"][k]["headless"]) for k in ("32", "41")}
        expected = dict(schema="fons.sdk-review/v1", source=preview.SOURCE, tooling=tooling, host=system + "/amd64",
                        policy_sha256=digest(sdk.POLICY), evidence=preview.INDEX, matrix=matrix, plugins=plugins,
                        probes=dict(api=api, headless=pins, fresh_32="reopened", web_41="missing WebOptions and OpenWeb"),
                        verdict="passed", public_go_freeze=False, public_release=False)
        require(reports[system + "-sdk.json"] == expected, "incomplete SDK qualification on " + system)
    return plugins


def guide_pin():
    def commands(ext):
        text = (ROOT / "docs" / ("f4-windows-guide" + ext)).read_text(encoding="utf-8")
        return re.findall(r"```powershell\n(.*?)\n```", text, re.S)
    blocks = commands(".md")
    require(len(blocks) == 2 and blocks == commands(".zh-CN.md"), "guide commands differ")
    return delivery.sha(("\n".join(blocks) + "\n").encode())


def check_upgrade(app, binaries, result):
    # Compare the existing E08 proof with only the platform binaries and
    # the randomized database copy digests substituted.
    expected = deepcopy(app["upgrade"])
    pins = ["sha256:" + binaries[k]["headless"] for k in ("11", "22", "3p", "42")]
    expected["before_pin"], expected["after_pin"] = pins[0], pins[-1]
    for step in expected["upgrades"]:
        step["program"] = pins[step["revision"] - 1]
    snapshots = set()
    for old, actual in zip(expected["rollbacks"], result["rollbacks"], strict=True):
        snap = actual["preserved_copy_sha256"]
        require(history.hexadecimal(snap) and snap not in snapshots, "rollback copy")
        snapshots.add(snap)
        old.update(program=pins[old["revision"] - 1], preserved_copy_sha256=snap)
    require(result == expected, "upgrade, interruption, replay or rollback mismatch")


def check_reports(index, reports, app, win):
    tooling, ci = index["tooling"], index["ci"]
    linux, native, cross = (reports[n] for n in ("linux.json", "windows.json", "windows-cross.json"))
    info = preview.read(ROOT / "docs/third-party.json")
    notices = {h for lang in ("go", "npm") for c in info[lang]["components"].values()
               for h in c.get("files", {}).values()}
    metadata = runpy.run_path(str(ROOT / "scripts/verify-f4.py"))["metadata"]
    for target, report, ref in (("linux/amd64", linux, app), ("windows/amd64", native, win)):
        expected = metadata(preview.EVIDENCE, ref, preview.LOCK.read_bytes(), notices, platform=target)
        require(report["manifest"] == expected and report["verdict"] == "passed" and
                report["rebuilds"] == 2 and report["fresh_cache_profiles"] == ["headless", "web"] and
                0 < report["bytes"] <= delivery.MAX_BYTES and history.hexadecimal(report["sha256"]),
                "unqualified package " + target)
    prior = app["builds"]["3p"]["profiles"]["headless"]["sha256"]
    require(linux["schema"] == "fons.local-go-verification/v1" and
            linux["handoff"] == dict(previous=prior, upgrade=[3, 4], previous_batch="replayed",
                                     receipts=2, rows=3, reopened=True), "Linux handoff")
    require(native["schema"] == "fons.windows-go-verification/v1" and native["host"] == "windows/amd64" and
            native["windows_build"] == 20348 and native["tooling"] == tooling and
            (native["run_id"], native["attempt"]) == (ci["run_id"], ci["attempt"]), "native Windows run")
    comparison = {k: v for k, v in native.items() if k not in {"windows_build", "run_id", "attempt"}}
    require(cross == dict(comparison, native=None, host="linux/amd64"), "independent reproduction mismatch")
    binaries = native["binaries"]
    require(set(binaries) == set(app["builds"]) and
            all(set(row) == set(app["builds"][k]["profiles"]) and all(history.hexadecimal(h) for h in row.values())
                for k, row in binaries.items()) and
            len({h for row in binaries.values() for h in row.values()}) == 10 and
            all(native["manifest"]["builds"][k] == h for k, h in binaries[history.LATEST].items()),
            "Windows executable matrix")
    observed = native["native"]
    require(native["legacy_sha256"] == preview.legacy_windows() != binaries["3p"]["headless"] and
            observed["legacy_handoff"] == dict(linux["handoff"], previous=preview.legacy_windows()) and
            observed["startup"] == {k: b["startup"] for k, b in app["builds"].items() if "startup" in b} and
            observed["cli"] == "headless" and observed["guide_sha256"] == guide_pin() and
            observed["template"] == {k: sorted(notebook.NAMES) for k in ("headless", "web")}, "Windows native checks")
    check_upgrade(app, binaries, observed["upgrade"])
    return sdk_reports(reports, app, tooling)


def manifest(index, reports, plugins, pin):
    packages = {}
    for target, name in ARCHIVES.items():
        r = reports[target.split("/")[0] + ".json"]
        packages[target] = dict(file=name, bytes=r["bytes"], sha256=r["sha256"], builds=r["manifest"]["builds"])
    meta = reports["linux.json"]["manifest"]
    return dict(schema="fons.private-amd64/v1", source=index["source"], tooling=index["tooling"],
                f3=preview.INDEX, evidence=pin, ci=index["ci"], protocol=meta["protocol"], sdk=meta["sdk"],
                locks=meta["locks"], api_sha256=meta["api_sha256"], inventory_sha256=meta["inventory_sha256"],
                packages=packages, plugin_profiles=plugins, public_go_freeze=False, public_release=False,
                blockers=BLOCKERS)


def read_packages(paths, reports):
    result = {}
    common = None
    for target, filename in ARCHIVES.items():
        report = reports[target.split("/")[0] + ".json"]
        raw = read_bytes(paths[target], delivery.MAX_BYTES)
        require(len(raw) == report["bytes"], "length " + target)
        contents = delivery.inspect(raw, report["sha256"], target=target)
        hashes = contents.pop("files")
        require(contents == report["manifest"], "archive differs from the measured release")
        # Keep both SDK proxies, templates, APIs and all notice bytes identical.
        shared = {n: h for n, h in hashes.items() if not n.startswith(("bin/", "f4-"))}
        require(common is None or common == shared, "different platform-independent inputs")
        common = shared
        for name, h in hashes.items():
            if name.startswith("f4-"):
                require(digest(ROOT / "docs" / name) == h, "changed guide")
            if name.startswith("template/") and name.endswith(".go"):
                require(digest(ROOT / "examples/notebook" / Path(name).name) == h, "template source")
        result[filename] = raw
    return result


def rebuild(app, win, reports):
    """Recover the two already qualified ZIPs from trusted source and local third-party downloads."""
    require(sys.platform == "linux" and platform.machine() == "x86_64", "rebuild on Linux amd64")
    os.environ.update(GOENV="off", GOWORK="off", GOTOOLCHAIN="local", GOFLAGS="", GOPROXY="off",
                      GOMAXPROCS="4", GOOS="linux", GOARCH="amd64", GOAMD64="v1", CGO_ENABLED="1", GOEXPERIMENT="")
    require(preview.go("version") == "go version go1.26.0 linux/amd64", "Go toolchain")
    notices = preview.notice_texts()
    source_files = runpy.run_path(str(ROOT / "scripts/verify-f4.py"))["source_files"]
    with tempfile.TemporaryDirectory(prefix="f4-restore-") as work:
        paths = {}
        for target, ref in (("linux/amd64", app), ("windows/amd64", win)):
            system = target.split("/")[0]
            os.environ["GOOS"] = system
            with tempfile.TemporaryDirectory(dir=work) as temp:
                payload = source_files(Path(temp).resolve(), ref, preview.LOCK.read_bytes(), notices, platform=target)
                path = paths[target] = Path(work) / ARCHIVES[target]
                path.write_bytes(delivery.build(reports[system + ".json"]["manifest"], payload))
        return read_packages(paths, reports)


def control_files(release):
    sums = "".join(r["sha256"] + "  " + r["file"] + "\n" for r in release["packages"].values())
    body = delivery.encode(release)
    return {"release.json": body, "SHA256SUMS": sums.encode(), "READY": (delivery.sha(body) + "\n").encode()}


def verify(folder, reports, release):
    controls = control_files(release)
    require(not folder.is_symlink() and {p.name for p in folder.iterdir()} == set(ARCHIVES.values()) | controls.keys(),
            "incomplete or unexpected release files")
    require(all(read_bytes(folder / name) == body for name, body in controls.items()), "release metadata")
    read_packages({t: folder / name for t, name in ARCHIVES.items()}, reports)


def sync_dir(folder):
    fd = os.open(folder, os.O_RDONLY | os.O_DIRECTORY)
    try:
        os.fsync(fd)
    finally:
        os.close(fd)


def write_new(path, body):
    with os.fdopen(os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600), "wb") as f:
        f.write(body)
        f.flush()
        os.fsync(f.fileno())


def stage(folder, packages, reports, release):
    require(sys.platform == "linux" and not folder.resolve().is_relative_to(ROOT) and not folder.is_symlink(),
            "stage in a new directory outside the repository on Linux")
    folder.mkdir(mode=0o700)
    sync_dir(folder.parent)
    controls = control_files(release)
    ready = controls.pop("READY")
    for name, body in {**packages, **controls}.items():
        write_new(folder / name, body)
        require(read_bytes(folder / name, delivery.MAX_BYTES) == body, "unexpected staged bytes")
    sync_dir(folder)
    # Leave any interrupted directory in place. A marker alone never suffices.
    write_new(folder / "READY", ready)
    sync_dir(folder)
    verify(folder, reports, release)


def origin(folder, release, signature, allowed, revoked):
    for path in (signature, allowed, revoked):
        require(path.is_file() and not path.is_symlink() and not path.resolve().is_relative_to(folder.resolve()),
                "supply separate signature, signer and revocation files")
    result = subprocess.run(["ssh-keygen", "-Y", "verify", "-I", IDENTITY, "-n", NAMESPACE,
                             "-s", signature, "-f", allowed, "-r", revoked],
                            input=delivery.encode(release), capture_output=True, timeout=20)
    require(result.returncode == 0, "signature, signing identity or revocation check failed")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--index-sha256", required=True, help="independently trusted F4 index SHA-256")
    parser.add_argument("--artifact", type=Path, help="optional original Windows Actions report ZIP")
    parser.add_argument("--linux", type=Path, help="private Linux candidate ZIP")
    parser.add_argument("--windows", type=Path, help="private Windows candidate ZIP")
    parser.add_argument("--rebuild", action="store_true", help="recover both ZIPs offline on Linux amd64")
    actions = parser.add_mutually_exclusive_group()
    actions.add_argument("--stage", type=Path, help="new private folder, requires both ZIPs or --rebuild")
    actions.add_argument("--verify", type=Path, help="recheck an existing private release directory")
    actions.add_argument("--require-public", action="store_true", help="fail if public gates remain open")
    parser.add_argument("--signature", type=Path)
    parser.add_argument("--allowed-signers", type=Path)
    parser.add_argument("--revoked", type=Path)
    args = parser.parse_args()
    signatures = (args.signature, args.allowed_signers, args.revoked)
    if any(signatures) and not (all(signatures) and args.verify):
        parser.error("origin verification requires --verify, --signature, --allowed-signers and --revoked")
    candidate = bool(args.linux or args.rebuild)
    if bool(args.linux) != bool(args.windows) or (args.linux and args.rebuild):
        parser.error("supply both input ZIPs together or use --rebuild")
    if (args.stage and not candidate) or (candidate and (args.verify or args.require_public)):
        parser.error("use --stage with a candidate pair, --verify or --require-public independently")
    preview.checkout()
    index, reports = evidence(EVIDENCE, args.index_sha256, args.artifact)
    app, win = preview.inputs()
    plugins = check_reports(index, reports, app, win)
    release = manifest(index, reports, plugins, args.index_sha256)
    if candidate:
        packages = (rebuild(app, win, reports) if args.rebuild else
                    read_packages({"linux/amd64": args.linux, "windows/amd64": args.windows}, reports))
        preview.checkout()
        if args.stage:
            stage(args.stage, packages, reports, release)
    if args.verify:
        verify(args.verify, reports, release)
        if all(signatures):
            origin(args.verify, release, *signatures)
    if args.require_public:
        raise ValueError("public release blocked by " + ", ".join(release["blockers"]))
    scope = "private release" if args.verify or args.stage else "candidate pair" if candidate else "reports only"
    print("Verified", scope, "for", preview.SOURCE)
    print("Manifest SHA-256", delivery.sha(delivery.encode(release)))
    print("Origin verified" if all(signatures) else "No signature checked", "(private preview only)")


if __name__ == "__main__":
    try:
        main()
    except (ValueError, KeyError, TypeError, AttributeError, OSError, subprocess.SubprocessError,
            zipfile.BadZipFile) as error:
        raise SystemExit(f"F4 review refused ({error})") from error
