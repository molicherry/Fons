"""Verify the scoped SDK preview policy against real compiled clients and the original F3 evidence."""

import argparse
import os
from pathlib import Path
import platform
import subprocess
import sys
import tempfile

ROOT = Path(__file__).resolve().parents[1]
sys.path[:0] = [str(ROOT / "tests/f3"), str(ROOT / "tests/f4")]

import compatibility as sdk
import delivery
from notebook_build import digest, require
import preview


def check():
    system = platform.system().lower()
    require(system in {"linux", "windows"} and platform.machine().lower() in {"amd64", "x86_64"}, "amd64 required")
    if system == "windows":
        require(sys.getwindowsversion().build == 20348 and sys.getwindowsversion().product_type == 3,
                "Windows Server 2022 required")
    target = system + "/amd64"
    os.environ.update(GOOS=system, GOARCH="amd64", GOAMD64="v1", GOEXPERIMENT="", GOENV="off", GOWORK="off",
                      GOTOOLCHAIN="local", GOFLAGS="", CGO_ENABLED="1", GOPROXY="off", GOMAXPROCS="4")
    p = sdk.policy()
    require(preview.go("version") == "go version " + p["go"]["version"] + " " + target, "native compiler required")
    revision = preview.checkout()
    app, _ = preview.inputs()
    matrix = sdk.transitions(p, app)
    plugins = sdk.plugins(p)
    for flags in ([], ["-tags=fons_web"]):
        subprocess.run(["go", "test", "-mod=readonly", "-count=1", *flags, "./tests/f4/api", "./sdk/go", "./sdk/host"],
                       check=True, cwd=ROOT, timeout=300)
    with tempfile.TemporaryDirectory(prefix="sdk-") as work:
        observed = sdk.compile_checks(Path(work).resolve(), p, app, target)
    require(preview.checkout() == revision, "checkout changed")
    return dict(schema="fons.sdk-review/v1", source=preview.SOURCE, tooling=revision, host=target,
                policy_sha256=digest(sdk.POLICY), evidence=preview.INDEX, matrix=matrix,
                plugins=plugins, probes=observed, verdict="passed", public_go_freeze=False, public_release=False)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--out", type=Path, help="optional new JSON file outside this checkout")
    args = parser.parse_args()
    if args.out:
        dest = args.out.resolve()
        require(not dest.is_relative_to(ROOT) and not dest.exists() and dest.parent.is_dir(), "unsafe destination")
    result = check()
    if args.out:
        with dest.open("xb") as out:
            out.write(delivery.encode(result))
    print("SDK preview review passed on", result["host"], "for", result["source"])


if __name__ == "__main__":
    main()
