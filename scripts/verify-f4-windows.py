"""Reproduce the private Windows package on Linux, or exercise it on Windows Server 2022."""

import argparse
import json
import os
from pathlib import Path
import platform
import re
import runpy
import subprocess
import sys
import tempfile

ROOT = Path(__file__).resolve().parents[1]
sys.path[:0] = [str(ROOT / "tests/f3"), str(ROOT / "tests/f4")]

import delivery
import notebook
import notebook_checks
import preview
from notebook_build import FLAGS, digest, require
from review_notebook import LATEST

common = runpy.run_path(str(ROOT / "scripts/verify-f4.py"))
TARGET = "windows/amd64"


def setup(cross):
    host = "linux" if cross else "windows"
    require(platform.system().lower() == host and platform.machine().lower() in {"amd64", "x86_64"},
            "use --cross only on Linux amd64 and native mode only on Windows Server 2022 amd64")
    if not cross:
        require(sys.getwindowsversion().build == 20348 and sys.getwindowsversion().product_type == 3,
                "Windows Server 2022 required")
    require(sys.version_info[:2] == (3, 12), "use Python 3.12")
    os.environ.update(GOENV="off", GOWORK="off", GOTOOLCHAIN="local", GOFLAGS="", GOPROXY="off",
                      GOMAXPROCS="4", GOOS=host, GOARCH="amd64", GOAMD64="v1", CGO_ENABLED="1", GOEXPERIMENT="")
    require(preview.go("version") == "go version go1.26.0 " + host + "/amd64", "Go toolchain")
    return host + "/amd64"


def matrix(root, app, win, cross):
    print("Building nine independent application and SDK pairs", flush=True)
    report = {"builds": {}}
    _, paths = notebook.build_set(root / "matrix", preview.SOURCE, report, cross_build=cross)
    records = report["builds"]
    require(records[LATEST] == win["builds"][LATEST] and records.keys() == app["builds"].keys(), "E01 matrix")
    for key, item in records.items():
        source = app["builds"][key]
        for field in ("app", "sdk", "source_lock", "locks", "sdk_checksums"):
            require(item[field] == source[field], "matrix " + key + " " + field)
        if not cross:
            require(item.get("startup") == source.get("startup"), "startup " + key)
    # Reproduce the original Windows build with a local replacement as well
    # as the independent application 3p. Never substitute one for the other.
    old = root / "legacy.exe"
    subprocess.run(["go", "build", *FLAGS, "-ldflags=-s -w", "-o", old, "."],
                   cwd=root / "previous/examples/notebook", check=True, timeout=300)
    require(digest(old) == preview.legacy_windows() != digest(paths["3p", "headless"]), "old Windows program")
    return paths, records, old


def guide(root, folder, meta):
    def commands(path):
        return re.findall(r"```powershell\n(.*?)\n```", path.read_text(encoding="utf-8"), re.S)

    en, zh = ("f4-windows-guide" + ext for ext in (".md", ".zh-CN.md"))
    blocks = commands(ROOT / "docs" / en)
    require(len(blocks) == 2 and blocks == commands(ROOT / "docs" / zh), "guide commands differ")
    require(all(digest(folder / g) == digest(ROOT / "docs" / g) for g in (en, zh)), "guide drift")
    # Run only the trusted source commands. Keep test credentials and all
    # files in a disposable directory. Never print the subprocess transcript.
    script = root / "trial.ps1"
    # Return only a line number on a shell error. Never print a command or its input.
    trap = "trap { Write-Output ('Failed at guide line ' + ($_.InvocationInfo.ScriptLineNumber - 1)); exit 1 }"
    commands = ("\n".join(blocks) + "\n").encode()
    script.write_bytes(trap.encode() + b"\n" + commands)
    temp = root / "user"
    temp.mkdir()
    env = {k: v for k, v in os.environ.items() if not k.startswith(("NOTEBOOK_", "FONS_"))}
    env.update(TEMP=str(temp), TMP=str(temp))
    result = subprocess.run(["pwsh", "-NoProfile", "-NonInteractive", "-File", script],
                            cwd=folder, env=env, capture_output=True, timeout=600)
    output = result.stdout.decode("utf-8-sig", errors="replace").splitlines()
    for line in output:
        if re.fullmatch(r"Failed at guide line [0-9]+", line):
            raise ValueError(line)
    require(result.returncode == 0 and len(output) >= 4, "PowerShell guide failed")
    ready = json.loads(output[0])
    require(ready["ready"] and ready["revision"] == 4 and ready["sdk"] == meta["protocol"] and
            json.loads(output[1]) == {"value": {"record_id": "one", "text": "", "revision": "0"}} and
            "all modules verified" in output and output[-1] == "Both builds and locks match", "guide response")
    work, = temp.glob("fons trial *")
    require(digest(work / "notebook.exe") == meta["builds"]["headless"] and
            digest(work / "web.exe") == meta["builds"]["web"] and
            all(digest(folder / "template" / k) == h for k, h in meta["locks"].items()), "guide builds")
    return delivery.sha(commands)


def transitions(root, paths, old, packaged, rebuilt):
    # The shared E08 driver creates individual slots under an existing private parent.
    area = root / "e08"
    area.mkdir(mode=0o700)
    result = notebook_checks.upgrade(area, paths["11", "headless"], paths["22", "headless"],
                                     paths["3p", "headless"], paths["32", "headless"], packaged)
    common["handoff"](root, old, packaged, rebuilt)
    return result


def native_checks(root, meta, folder, rebuilt, project, paths, records, old):
    default, packaged = (folder / "bin" / p for p in ("fons.exe", "notebook.exe"))
    help_text = subprocess.check_output([default, "--help"], cwd=folder, timeout=15)
    require(b"Usage: fons" in help_text and b"--processors" not in help_text, "default CLI")
    print("Running template tests, native E08 and the packaged application", flush=True)
    tests = {}
    for profile in ("headless", "web"):
        tags = ["-tags=fons_web"] if profile == "web" else []
        output = project.go("test", "-mod=readonly", "-count=1", "-timeout=120s", "-json", *tags,
                            "-run", "^(" + "|".join(notebook.NAMES) + ")$", ".")
        events = [json.loads(line) for line in output.splitlines()]
        passed = sorted(e["Test"] for e in events if "Test" in e and e["Action"] == "pass")
        require(passed == sorted(notebook.NAMES) and all(e["Action"] != "skip" for e in events)
                and project.locks() == meta["locks"], "template tests " + profile)
        tests[profile] = passed
    require(digest(paths[LATEST, "headless"]) == digest(packaged) == digest(rebuilt), "different release")
    result = transitions(root, paths, old, packaged, rebuilt)
    print("Executing both guides' common PowerShell commands", flush=True)
    return dict(cli="headless", template=tests, upgrade=result,
                startup={k: v["startup"] for k, v in records.items() if "startup" in v},
                guide_sha256=guide(root, folder, meta),
                legacy_handoff=dict(previous=digest(old), upgrade=[3, 4], previous_batch="replayed",
                                    rows=3, receipts=2, reopened=True))


def stage(root, cross):
    host = setup(cross)
    app, win = preview.inputs()
    # api_check builds the checker for the host and materializes 68dabfc.
    api = common["api_check"](root)
    os.environ.update(GOOS="windows")
    notices = preview.notice_texts()
    meta = common["metadata"](preview.EVIDENCE, win, api, notices, platform=TARGET)
    print("Building two independent Windows candidates", flush=True)

    def assemble():
        with tempfile.TemporaryDirectory(dir=root) as attempt:
            return common["source_files"](Path(attempt), win, api, notices, platform=TARGET)

    files = assemble()
    raw = delivery.build(meta, files)
    pin = delivery.sha(raw)
    require(raw == delivery.build(meta, assemble()), "different Windows package bytes")
    common["negative_cases"](meta, files, raw)
    print("Rebuilding both profiles from an empty cache", flush=True)
    folder, rebuilt, project = common["reproduce"](root, raw, pin, win, platform=TARGET)
    paths, records, old = matrix(root, app, win, cross)
    report = dict(schema="fons.windows-go-verification/v1", host=host, manifest=meta, sha256=pin,
                  bytes=len(raw), rebuilds=2, fresh_cache_profiles=["headless", "web"],
                  binaries={k: {m: p["sha256"] for m, p in v["profiles"].items()} for k, v in records.items()},
                  legacy_sha256=digest(old), native=None)
    if not cross:
        report["native"] = native_checks(root, meta, folder, rebuilt, project, paths, records, old)
        report["windows_build"] = sys.getwindowsversion().build
    return raw, report


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--cross", action="store_true", help="Linux reproduction only, no Windows execution")
    parser.add_argument("--out", required=True, type=Path, help="new private directory outside this checkout")
    args = parser.parse_args()
    dest = args.out.resolve()
    require(not dest.is_relative_to(ROOT) and not dest.exists() and dest.parent.is_dir(), "unsafe destination")
    revision = preview.checkout()
    with tempfile.TemporaryDirectory(prefix="f4-") as temp:
        raw, report = stage(Path(temp).resolve(), args.cross)
    require(preview.checkout() == revision, "checkout changed")
    report.update(tooling=revision, verdict="passed")
    if os.environ.get("GITHUB_ACTIONS") == "true":
        require(os.environ["GITHUB_SHA"] == revision, "workflow revision")
        report.update(run_id=int(os.environ["GITHUB_RUN_ID"]), attempt=int(os.environ["GITHUB_RUN_ATTEMPT"]))
    dest.mkdir(mode=0o700)
    (dest / "candidate.zip").write_bytes(raw)
    require(digest(dest / "candidate.zip") == report["sha256"], "archive write")
    (dest / "report.json").write_bytes(delivery.encode(report))
    print("Verified" if not args.cross else "Cross-built only", TARGET, report["sha256"], flush=True)


if __name__ == "__main__":
    main()
