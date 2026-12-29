"""Qualify independent Go clients on native amd64, using only local third-party downloads."""

import argparse
from datetime import datetime, timezone
import os
from pathlib import Path
import platform
import re
import runpy
import struct
import subprocess
import sys
import tempfile

ROOT = Path(__file__).resolve().parents[2]
sys.path[:0] = [str(ROOT / "tests/f3"), str(ROOT / "tests/f4")]

import client
import delivery
import modules
from notebook_build import digest, FLAGS, require
import preview


def host(work):
    system = platform.system().lower()
    require(system in ("linux", "windows") and platform.machine().lower() in ("amd64", "x86_64")
            and struct.calcsize("P") == 8, "native amd64 required")
    if system == "windows":
        import ctypes
        info = sys.getwindowsversion()
        require(info.product_type == 3 and info.build == 20348 and
                os.environ.get("PROCESSOR_ARCHITECTURE", "").upper() == "AMD64"
                and not os.environ.get("PROCESSOR_ARCHITEW6432"), "Windows Server 2022 amd64 required")
        fs = ctypes.create_unicode_buffer(64)
        require(ctypes.windll.kernel32.GetVolumeInformationW(work.anchor, None, 0, None, None, None, fs, len(fs))
                and fs.value == "NTFS" and ctypes.windll.kernel32.GetDriveTypeW(work.anchor) == 3,
                "fixed local NTFS required")
        return dict(target="windows/amd64", os="windows-server", release="2022", kernel=platform.version(),
                    filesystem=fs.value, product_type=info.product_type)
    distro = platform.freedesktop_os_release()
    fs = subprocess.check_output(["findmnt", "-no", "FSTYPE", "-T", work], text=True).strip()
    require(re.fullmatch("[a-z0-9]+", fs) and re.fullmatch(r"\d+\.\d+", os.confstr("CS_GNU_LIBC_VERSION").split()[1]),
            "unrecognized Linux environment")
    return dict(target="linux/amd64", os=distro["ID"], release=distro["VERSION_ID"], kernel=platform.release(),
                glibc=os.confstr("CS_GNU_LIBC_VERSION").split()[1], filesystem=fs)


def inspect(path, target):
    meta = preview.go("version", "-m", str(path))
    require(all(x in meta for x in ("go1.26.0", "GOARCH=amd64", "GOAMD64=v1", "GOOS=" + target.split("/")[0],
                                   "CGO_ENABLED=1", "-trimpath=true")), "unexpected Go build settings")
    data = path.read_bytes()
    if target == "windows/amd64":
        i = struct.unpack_from("<I", data, 60)[0]
        require(data[:2] == b"MZ" and data[i:i+6] == b"PE\x00\x00\x64\x86"
                and struct.unpack_from("<H", data, i+24)[0] == 0x20b, "PE32+ amd64 required")
        return {"format": "PE32+ x86-64"}
    require(target == "linux/amd64" and data[:6] == b"\x7fELF\x02\x01"
            and struct.unpack_from("<H", data, 18)[0] == 62, "ELF64 amd64 required")
    output = subprocess.check_output(["readelf", "-W", "-l", "-d", "-V", path], text=True,
                                     env=dict(os.environ, LC_ALL="C"))
    loader = re.findall(r"Requesting program interpreter: ([^]]+)", output)
    libs = re.findall(r"\(NEEDED\).*?\[(.*?)\]", output)
    versions = re.findall(r"Name: GLIBC_([0-9.]+)", output)
    require(loader == ["/lib64/ld-linux-x86-64.so.2"] and libs == ["libc.so.6"] and versions, "loader or libraries")
    return dict(format="ELF64 x86-64", interpreter=loader[0], needed=libs,
                glibc=max(versions, key=lambda s: tuple(map(int, s.split(".")))))


def default(work, env, baseline, exact):
    program = work / ("fons.exe" if os.name == "nt" else "fons")
    graph = subprocess.check_output(["go", "list", *FLAGS, "-deps", "./cmd/fons"], cwd=ROOT, timeout=180)
    require(delivery.sha(graph) == baseline["packages_sha256"] and len(graph.splitlines()) == baseline["packages"],
            "default dependency graph changed")
    subprocess.run(["go", "build", *FLAGS, "-ldflags=-s -w", "-o", program, "./cmd/fons"],
                   cwd=ROOT, check=True, timeout=300)
    text = subprocess.check_output([program, "--help"], cwd=work, timeout=20)
    require(b"Usage: fons" in text and b"--processors" not in text, "default CLI")
    current = dict(sha256=digest(program), bytes=program.stat().st_size, packages=len(graph.splitlines()),
                   packages_sha256=delivery.sha(graph))
    require(not exact or current == baseline, "published preview bytes changed")
    return current, inspect(program, env["target"])


def qualify(root, env, p):
    modules.check_policy(p)
    old = runpy.run_path(str(ROOT / "scripts/review-f4.py"))
    index, reports = old["evidence"](old["EVIDENCE"], p["preview_index_sha256"])
    app, win = preview.inputs()
    plugins = old["check_reports"](index, reports, app, win)
    system = env["target"].split("/")[0]
    reference = reports[system + ".json"]["manifest"]["builds"]
    baseline = (win if system == "windows" else app)["default"]
    # A different Linux userspace can produce a different cgo build. It gets a
    # separate source observation and must never be promoted as packaged bytes.
    exact = env["os"] != "ubuntu"
    cli, fmt = default(root, env, baseline, exact)
    tool = modules.packer(root)
    for key in ("historical", "candidate"):
        print("Checking the", key, "Go archive", flush=True)
        proxy = modules.full(root, tool, p[key])
    print("Checking independent applications, checksum refusals and rollback", flush=True)
    checks = client.qualify(root, p, proxy, reference["headless"] if exact else None)
    binary = "headless.exe" if os.name == "nt" else "headless"
    require(all(inspect(root / folder / binary, env["target"]) == fmt for folder in ("s", "c", "n")),
            "executable requirements differ")
    matched = cli == baseline and checks["programs"]["sparse"] == reference["headless"]
    return dict(schema="fons.native-freeze/v1", system=env, default=cli, preview_bytes_match=matched, binary=fmt,
                candidate=p["candidate"], policy_sha256=digest(modules.POLICY), checks=checks, plugins=plugins,
                go=preview.go("version"), python=platform.python_version(), verdict="passed", public_release=False)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--out", type=Path, required=True, help="new report in a private directory outside Git")
    args = parser.parse_args()
    out = args.out
    require(out.parent.is_dir() and not out.exists() and not out.is_symlink()
            and not out.resolve().is_relative_to(ROOT), "unsafe report destination")
    require(sys.version_info[:2] == (3, 12), "use Python 3.12")
    revision = preview.checkout()
    start = datetime.now(timezone.utc).isoformat()
    p = preview.read(modules.POLICY)
    with tempfile.TemporaryDirectory(prefix="fr-") as work:
        work = Path(work).resolve()
        require(not work.is_relative_to(ROOT), "temporary directory inside repository")
        env = host(work)
        os.environ.update(GOENV="off", GOWORK="off", GOTOOLCHAIN="local", GOFLAGS="", GOPROXY="off",
                          GOMAXPROCS="4", GOOS=env["target"].split("/")[0], GOARCH="amd64", GOAMD64="v1",
                          CGO_ENABLED="1", GOEXPERIMENT="")
        os.environ.pop("NOTEBOOK_EVIDENCE", None)
        require(preview.go("version") == "go version go1.26.0 " + env["target"], "Go toolchain")
        result = qualify(work, env, p)
    require(preview.checkout() == revision, "checkout changed")
    result.update(tooling=revision, started_at=start, finished_at=datetime.now(timezone.utc).isoformat())
    if os.environ.get("GITHUB_ACTIONS") == "true":
        require(os.environ["GITHUB_SHA"] == revision and os.environ["GITHUB_REPOSITORY"] == "molicherry/Fons"
                and os.environ["GITHUB_REF"] == "refs/heads/feat/f2a-acceptance", "unexpected workflow source")
        result.update(ci=dict(run=int(os.environ["GITHUB_RUN_ID"]), attempt=int(os.environ["GITHUB_RUN_ATTEMPT"])))
    with out.open("xb") as stream:
        stream.write(delivery.encode(result))
    print("Go client checks passed on", env["target"], "for", p["candidate"]["commit"])


if __name__ == "__main__":
    main()
