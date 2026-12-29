"""Explain cross-builder differences without replacing any measured release program."""

import argparse
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile

import native
import delivery
from notebook_build import Consumer, FLAGS, ROOT, digest, require
import preview


def group(records):
    return dict(packages=len(records), sha256=delivery.sha(delivery.encode(records)))


def inspect(cwd, env, dest):
    args = [*FLAGS, "-ldflags=-s -w"]
    root = "./cmd/fons" if cwd == ROOT else "."
    raw = subprocess.check_output(
        ["go", "list", *args, "-deps", "-export", "-json=ImportPath,Export,Imports,CgoFiles", root],
        cwd=cwd, env=env, text=True, timeout=360)
    decoder = json.JSONDecoder()
    start = 0
    graph, objects, cgo = {}, {}, {}
    while start < len(raw):
        entry, start = decoder.raw_decode(raw, start)
        while start < len(raw) and raw[start].isspace():
            start += 1
        name = entry["ImportPath"]
        graph[name] = entry.get("Imports", [])
        if name == "unsafe":
            continue  # No compiled archive for the compiler intrinsic.
        objects[name] = digest(Path(entry["Export"]))
        if entry.get("CgoFiles"):
            cgo[name] = objects[name]

    affected = set(cgo)
    while True:
        additional = {p for p in objects if affected.intersection(graph[p])} - affected
        if not additional:
            break
        affected |= additional
    subprocess.run(["go", "build", *args, "-o", dest, root], cwd=cwd, env=env, check=True, timeout=360)
    return dict(graph=group(graph), direct=cgo, bytes=dest.stat().st_size, program=digest(dest),
                dependents=group({k: v for k, v in objects.items() if k in affected - cgo.keys()}),
                independent=group({k: v for k, v in objects.items() if k not in affected}))


def observe(work):
    system = native.host(work)
    require(system["target"] == "linux/amd64" and system["os"] in {"debian", "ubuntu"}, "native Linux build")
    record = preview.read(ROOT / "docs/evidence/f4/amd64-review-20261229" / (system["os"] + ".json"))
    require(record["system"] == system, "different native environment")
    os.environ.update(GOENV="off", GOWORK="off", GOTOOLCHAIN="local", GOFLAGS="", GOPROXY="off",
                      GOOS="linux", GOARCH="amd64", GOAMD64="v1", GOEXPERIMENT="", GOMAXPROCS="4",
                      CGO_ENABLED="1")
    require(preview.go("version") == record["go"], "Go version")
    cc = preview.go("env", "CC")
    require(cc == "gcc", "unexpected C compiler")
    go = Path(preview.go("env", "GOTOOLDIR"))
    tools = {name: digest(go / name) for name in ("compile", "link", "cgo")}
    tools["go"] = digest(Path(preview.go("env", "GOROOT")) / "bin/go")
    client = Consumer(work / "client", preview.SOURCE, preview.SOURCE)
    binaries = {}
    for name, cwd, env, expected in [
        ("default", ROOT, os.environ, record["default"]["sha256"]),
        ("notebook", client.cwd, client.env, record["checks"]["programs"]["sparse"]),
    ]:
        profiles = {mode: inspect(cwd, dict(env, CGO_ENABLED=flag), work / (name + "-" + mode))
                    for mode, flag in (("original", "1"), ("control", "0"))}
        require(profiles["original"]["program"] == expected and not profiles["control"]["direct"]
                and profiles["original"]["direct"] and client.locks() == client.record["locks"],
                "diagnostic cannot reproduce native input")
        binaries[name] = profiles
    version = subprocess.check_output([cc, "-dumpfullversion", "-dumpversion"], text=True).strip()
    return dict(schema="fons.linux-build-comparison/v1", source=preview.SOURCE, system=system,
                go=record["go"], tools=tools, gcc=version, compiler_sha256=digest(Path(shutil.which(cc))),
                binaries=binaries, control_for_release=False)


def compare(a, b):
    require(a["source"] == b["source"] == preview.SOURCE and a["schema"] == b["schema"] ==
            "fons.linux-build-comparison/v1" and a["tools"] == b["tools"] and a["go"] == b["go"]
            and a["control_for_release"] is b["control_for_release"] is False
            and {a["system"]["os"], b["system"]["os"]} == {"debian", "ubuntu"}, "different inputs")
    for name in ("default", "notebook"):
        x, y = a["binaries"][name], b["binaries"][name]
        require(x["control"] == y["control"] and not x["control"]["direct"], "different control")
        u, v = x["original"], y["original"]
        require(u["program"] != v["program"] and u["graph"] == v["graph"]
                and u["independent"] == v["independent"]
                and u["direct"].keys() == v["direct"].keys() == {"net", "runtime/cgo"}
                and all(u["direct"][key] != v["direct"][key] for key in u["direct"]), "unexpected difference")


def main():
    cli = argparse.ArgumentParser(description=__doc__)
    cli.add_argument("--out", type=Path, required=True)
    cli.add_argument("--against", type=Path, help="trusted observation on the other builder")
    args = cli.parse_args()
    require(not args.out.resolve().is_relative_to(ROOT) and not args.out.exists()
            and not args.out.is_symlink() and args.out.parent.is_dir(), "new external output required")
    revision = preview.checkout()
    with tempfile.TemporaryDirectory(prefix="go-compare-") as directory:
        record = observe(Path(directory).resolve())
    require(preview.checkout() == revision, "checkout changed")
    record.update(tooling=revision)
    if args.against:
        compare(record, preview.read(args.against))
    with args.out.open("xb") as f:
        f.write(delivery.encode(record))
    print("Reproduced the original Linux program pair. The controls are diagnostic only.")


if __name__ == "__main__":
    main()
