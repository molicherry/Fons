"""Check the hosted compiler, cgo and control builds against the F4 observations."""

import os
from pathlib import Path
import shutil
import subprocess
import tempfile

import ci_reference
from ci_mainline import EVIDENCE, ROOT, check_machine, native, read, require
import builds
from notebook_build import Consumer, digest


def compare(work, host="ubuntu"):
    revision = ci_reference.live()
    system = native.host(work)
    print("Observed builder", system, flush=True)
    folder = EVIDENCE / "amd64-builds-20261229"
    require(host in ("ubuntu", "debian"), "builder profile")
    reference = read(folder / (host + ".json"))
    check_machine(system, reference["system"])
    os.environ.update(GOENV="off", GOWORK="off", GOTOOLCHAIN="local", GOFLAGS="", GOPROXY="off",
                      GOOS="linux", GOARCH="amd64", GOAMD64="v1", GOEXPERIMENT="", GOMAXPROCS="4", CGO_ENABLED="1")
    go = native.preview.go
    cc = go("env", "CC")
    require(cc == "gcc" and go("version") == reference["go"], "compiler selection")
    bindir = Path(go("env", "GOTOOLDIR"))
    tools = {name: digest(bindir / name) for name in ("compile", "link", "cgo")}
    tools["go"] = digest(Path(shutil.which("go")))
    version = subprocess.check_output([cc, "-dumpfullversion", "-dumpversion"], text=True).strip()
    require(tools == reference["tools"] and version == reference["gcc"]
            and digest(Path(shutil.which(cc))) == reference["compiler_sha256"], "compiler drift")

    client = Consumer(work / "client", native.preview.SOURCE, native.preview.SOURCE)
    measured = {}
    for name, cwd, env in (("default", ROOT, os.environ), ("notebook", client.cwd, client.env)):
        measured[name] = {mode: builds.inspect(cwd, dict(env, CGO_ENABLED=flag), work / (name + "-" + mode))
                          for mode, flag in (("original", "1"), ("control", "0"))}
    require(client.locks() == client.record["locks"] and measured == reference["binaries"],
            "compiler output or dependencies changed")
    result = dict(reference, tooling=revision, system=system, binaries=measured)
    other = "debian" if host == "ubuntu" else "ubuntu"
    builds.compare(read(folder / (other + ".json")), result)
    require(ci_reference.live() == revision, "checkout changed")
    return result


if __name__ == "__main__":
    with tempfile.TemporaryDirectory() as directory:
        report = compare(Path(directory).resolve())
    output = Path(os.environ["RUNNER_TEMP"]).resolve() / "comparison.json"
    require(not output.is_relative_to(ROOT), "external output required")
    with output.open("xb") as f:
        f.write(native.delivery.encode(report))
