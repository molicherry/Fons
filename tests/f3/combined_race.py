"""Recreate the existing combined Linux race report using the native programs."""

import argparse
import json
import os
from pathlib import Path
import runpy
import subprocess
import tarfile
import tempfile

from notebook_build import ROOT, digest, git, require

F2 = runpy.run_path(str(ROOT/"scripts/verify-f2.py"))
F3 = runpy.run_path(str(ROOT/"scripts/verify-f3.py"))
TAGS = ["fons_data", "fons_web", "fons_wasm", "fons_recovery", "fons_service"]
SEPARATE = ["TestNativeSmoke", "TestNativeLifecycle"]


def inputs(f2, f3):
    parent, native = F2["read"](f2), F2["read"](f3)
    require(parent["verdict"] == native["verdict"] == "passed" and
            parent["system"] == native["system"] == "linux" and native["mode"] == "standard" and
            native["commit"] == parent["commit"] and native["f2_sha256"] == digest(f2) and
            native["binaries"]["full"]["sha256"] == parent["binaries"]["full"]["sha256"] and
            native["previous"] == F2["read"](F3["F3"])["previous"], "race parents")
    programs = {k: v["sha256"] for k, v in {**parent["binaries"], **native["binaries"]}.items() if k != "default"}
    require(set(programs) == {"full", "recovery", "previous", "data", "web"}, "race programs")
    return dict(f2_sha256=digest(f2), f3_sha256=digest(f3), binaries=programs, commit=native["commit"],
                previous=native["previous"], go=parent["go"])


def build(env, work, pins):
    old = work/"source"
    archive = work/"previous.tar"
    with archive.open("wb") as f:
        subprocess.run(["git", "archive", "--format=tar", pins["previous"]], cwd=ROOT, stdout=f, check=True)
    with tarfile.open(archive) as tar:
        tar.extractall(old, filter="data")
    for name, checksum in pins["binaries"].items():
        recovery = name == "recovery"
        source = old if name == "previous" else ROOT
        profile = "full" if name == "previous" else name
        tags = F3["TAGS"] if recovery else F2["PROFILES"][profile]
        target = "./cmd/fons-recovery" if recovery else "./cmd/fons-workspace"
        program = work/name
        subprocess.run(["go", "build", "-trimpath", "-buildvcs=false", "-ldflags=-s -w", "-tags", tags,
                        "-o", program, target], cwd=source, env=env, check=True, timeout=300)
        require(digest(program) == checksum, "race binary mismatch " + name)
        if name in ("full", "web", "data"):
            env["FONS_F2_"+name.upper()+"_BIN"] = str(program)
        if name in ("full", "previous", "recovery"):
            key = dict(full="HOST", previous="PREVIOUS", recovery="TOOL")[name]
            env["FONS_F3_"+key] = str(program)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--native", type=Path, required=True, help="parent of f2 and f3 run directories")
    parser.add_argument("--out", type=Path, required=True, help="new private directory outside the checkout")
    args = parser.parse_args()
    native, out = args.native.resolve(), args.out.resolve()
    pins = inputs(native/"f2/report.json", native/"f3/report.json")
    require(pins["commit"] == F2["output"]("git", "rev-parse", "HEAD") and not git("status", "--porcelain")
            and pins["go"] == F2["output"]("go", "version") == "go version go1.26.0 linux/amd64"
            and not out.is_relative_to(ROOT), "clean Linux build")
    out.mkdir(mode=0o700)
    for d in ("f2", "f3"):
        (out/d).mkdir(mode=0o700)
    env = {k: v for k, v in os.environ.items() if not k.startswith(("FONS_F3_", "FONS_SOURCE_", "FONS_RECOVERY_",
           "FONS_TEST_RECOVERY_", "FONS_TEST_P9_")) and k not in ("FONS_PRIMARY", "FONS_CACHE", "FONS_FACTS")}
    env.update(GOMAXPROCS="4", GOTOOLCHAIN="local", GOWORK="off", GOFLAGS="", FONS_WEB_BUILDS="1",
               FONS_F2_ACCEPT="1", FONS_F2_REPORT=str(out/"f2"), FONS_F3_REPORT=str(out/"f3"))
    log = out/"log.jsonl"
    tags = ",".join(TAGS)
    with tempfile.TemporaryDirectory(prefix="combined-") as tmp:
        build(env, Path(tmp), pins)
        subprocess.run(["go", "vet", "-tags", tags, "./..."], env=env, cwd=ROOT, check=True, timeout=600)
        with log.open("xb") as stream:
            subprocess.run(["go", "test", "-race", "-tags", tags, "-p", "1", "-count=1", "-json", "-timeout=20m",
                            "-skip", "^("+"|".join(SEPARATE)+")$", "./..."], env=env, cwd=ROOT, stdout=stream,
                           check=True, timeout=2400)
    rows = [json.loads(s) for s in log.read_bytes().splitlines()]
    tests = F2["require_tests"](log, set())

    def named(action, test=True):
        return sorted(x["Package"]+("/"+x["Test"] if test else "") for x in rows
                      if x.get("Action") == action and bool(x.get("Test")) == test)

    require(tests["passed_including_subtests"] == len(named("pass")) > 0 and
            all(x["Action"] != "fail" for x in rows) and not git("status", "--porcelain")
            and pins["commit"] == F2["output"]("git", "rev-parse", "HEAD"), "combined race run")
    report = dict(pins, tags=TAGS, race=True, exit_code=0, excluded=SEPARATE, test_log_sha256=digest(log),
                  passed=named("pass"), packages=named("pass", False), failed=named("fail"),
                  skipped=named("skip"), no_tests=named("skip", False))
    F2["save"](out/"checked.json", report)
    print(len(report["passed"]), "passed in", len(report["packages"]), "packages", flush=True)


if __name__ == "__main__":
    main()
