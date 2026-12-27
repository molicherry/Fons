"""Check Windows amd64 build coverage on Linux without executing the output."""
import argparse
import datetime
import hashlib
import json
import os
from pathlib import Path
import re
import struct
import subprocess
import tempfile

ROOT = Path(__file__).resolve().parents[2]
ENV = dict(GOOS="windows", GOARCH="amd64", CGO_ENABLED="1", GOMAXPROCS="2")
FLAGS = ["-trimpath", "-buildvcs=false", "-ldflags=-s -w"]
TAGS = "fons_web,fons_data,fons_recovery,fons_service,fons_wasm"
WEB_TESTS = ("fons.dev/fons/internal/storage/sqlite", "fons.dev/fons/internal/workspace")
APPLICATIONS = {"headless": "", "web": "fons_web"}
PROFILES = {
    "default": ("fons", ""),
    "processors": ("fons", "fons_wasm"),
    "web": ("fons-workspace", "fons_web"),
    "data": ("fons-workspace", "fons_data"),
    "full": ("fons-workspace", "fons_web,fons_data"),
    "recovery": ("fons-recovery", "fons_web,fons_data,fons_recovery"),
    "service": ("fons-service", "fons_web,fons_data,fons_service"),
}


def check(ok, message):
    if not ok:
        raise ValueError(message)


def reference(folder, commit):
    windows = {}
    for name in ("f3", "f2", "f2a"):
        r = json.loads((folder / (name + ".json")).read_bytes())
        check(r["commit"] == commit and r["verdict"] == "passed" and
              r["go"] == "go version go1.26.0 windows/amd64", "reference " + name)
        for profile, record in r["binaries"].items():
            if profile in windows:
                check(windows[profile]["sha256"] == record["sha256"], "mixed reference")
            windows[profile] = record
    return windows


def validate(r, commit, baseline, windows, packages):
    consumer = "fons.dev/fons/sdk/host" in packages
    version = "v4" if consumer else "v3"
    check(r["schema"] == "fons.cross-build/" + version and r["commit"] == commit and
          r["platform"] == "linux/amd64" and r["target"] == "windows/amd64" and
          r["reference"] == baseline and r["native_tests"] is False and
          r["go"] == "go version go1.26.0 linux/amd64" and r["env"] == ENV and
          r["flags"] == FLAGS and r["tags"] == TAGS and r["vet"] == "passed" and
          r["started_at"] < r["finished_at"], "cross-build scope")
    check(set(r["binaries"]) == set(PROFILES) and packages and
          set(r["test_builds"]) == set(packages), "cross-build coverage")
    web = r["web_writer"]
    check(web["tags"] == PROFILES["web"][1] and web["vet"] == "passed" and
          set(web["tests"]) == set(WEB_TESTS), "Web-only test coverage")
    apps = r.get("notebook", {})
    check(set(apps) == (set(APPLICATIONS) if consumer else set()), "application coverage")
    extra = []
    for name, app in apps.items():
        check(app["tags"] == APPLICATIONS[name] and app["vet"] == "passed", "application flags")
        extra.extend([app["binary"], app["tests"]])
    for item in [*r["binaries"].values(), *r["test_builds"].values(), *web["tests"].values(), *extra]:
        check(item["machine"] == 0x8664 and item["bytes"] > 0 and
              re.fullmatch("[0-9a-f]{64}", item["sha256"]), "Windows amd64 executable")
    for key, (name, tags) in PROFILES.items():
        item, old = r["binaries"][key], windows[key]
        same = item["sha256"] == old["sha256"]
        check(item["main"] == "./cmd/" + name and item["tags"] == tags and
              item["same_binary_as_reference"] is same and (same or key not in ("default", "processors"))
              and (not same or item["bytes"] == old["bytes"]), key + " cross-build")
        check(item["packages"] > 0 and re.fullmatch("[0-9a-f]{64}", item["packages_sha256"]),
              key + " packages")
        if "packages_sha256" in old:
            check(item["packages"] == old.get("packages", old.get("dependencies")) and
                  item["packages_sha256"] == old["packages_sha256"], key + " dependency change")


def pe(path):
    raw = path.read_bytes()
    offset, = struct.unpack_from("<I", raw, 60)
    signature, machine = struct.unpack_from("<4sH", raw, offset)
    check(raw[:2] == b"MZ" and signature == b"PE\0\0" and machine == 0x8664, "unexpected PE")
    return dict(sha256=hashlib.sha256(raw).hexdigest(), bytes=len(raw), machine=machine)


def go(*args):
    return subprocess.check_output(["go", *args], cwd=ROOT, env=dict(os.environ, **ENV))


def revision():
    check(not subprocess.check_output(["git", "status", "--porcelain"], cwd=ROOT), "dirty checkout")
    return subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=ROOT, text=True).strip()


def now():
    return datetime.datetime.now(datetime.timezone.utc).isoformat()


def build(root, commit, baseline, windows):
    r = dict(schema="fons.cross-build/v4", commit=commit, reference=baseline, platform="linux/amd64",
             target="windows/amd64", native_tests=False, started_at=now(), go=go("version").decode().strip(),
             env=ENV, flags=FLAGS, tags=TAGS, binaries={}, test_builds={})
    check(not go("list", "-deps", "-f", "{{if .CgoFiles}}{{.ImportPath}}{{end}}",
                 "-tags", TAGS, "./...").strip(), "requires native Windows C toolchain")
    go("vet", "-tags", TAGS, "./...")
    r["vet"] = "passed"
    for profile, (name, tags) in PROFILES.items():
        path, main = root / (profile + ".exe"), "./cmd/" + name
        opts = ["-tags", tags] if tags else []
        go("build", *FLAGS, *opts, "-o", path, main)
        item = pe(path)
        deps = go("list", "-deps", *opts, main)
        item.update(main=main, tags=tags, packages=len(deps.splitlines()),
                    packages_sha256=hashlib.sha256(deps).hexdigest(),
                    same_binary_as_reference=item["sha256"] == windows[profile]["sha256"])
        r["binaries"][profile] = item
        print(profile, item["bytes"], item["sha256"], item["packages"], flush=True)
    packages = go("list", "-tags", TAGS, "-f",
                  "{{if or .TestGoFiles .XTestGoFiles}}{{.ImportPath}}{{end}}", "./...").decode().splitlines()
    web_tags = PROFILES["web"][1]
    go("vet", "-tags", web_tags, *WEB_TESTS)
    r["web_writer"] = dict(tags=web_tags, vet="passed", tests={})
    for tags, names, results in ((TAGS, packages, r["test_builds"]),
                                 (web_tags, WEB_TESTS, r["web_writer"]["tests"])):
        for pkg in names:
            path = root / "suite.test.exe"
            go("test", "-c", "-trimpath", "-buildvcs=false", "-tags", tags, "-o", path, pkg)
            results[pkg] = pe(path)
    # Build the same locked external project as the Windows workflow.
    # The native reviewer joins the two executable digests for each profile.
    from notebook_build import Consumer
    project = Consumer(root / "app", commit, commit)
    project.env.update(ENV)
    r["notebook"] = {}
    for name, tags in APPLICATIONS.items():
        opts = ["-mod=readonly"] + (["-tags", tags] if tags else [])
        project.go("vet", *opts, ".")
        app, suite = project.build(name), root / (name + "-test.exe")
        project.go("test", "-c", "-trimpath", "-buildvcs=false", *opts, "-o", suite, ".")
        r["notebook"][name] = dict(tags=tags, vet="passed", binary=pe(app), tests=pe(suite))
    r["finished_at"] = now()
    validate(r, revision(), baseline, windows, packages)
    print("Compiled", len(packages), "test packages and", len(WEB_TESTS), "Web-only suites without execution")
    return r


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--reference", required=True, type=Path, help="previous native Windows reports")
    parser.add_argument("--out", required=True, type=Path)
    args = parser.parse_args()
    baseline = json.loads((args.reference / "f3.json").read_bytes())["commit"]
    windows = reference(args.reference, baseline)
    with tempfile.TemporaryDirectory() as root:
        r = build(Path(root), revision(), baseline, windows)
    with args.out.open("x", encoding="utf-8") as out:
        json.dump(r, out, indent=1)
        out.write("\n")


if __name__ == "__main__":
    main()
