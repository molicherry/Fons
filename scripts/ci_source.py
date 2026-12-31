"""Build the live SDK twice and exercise unchanged clients on its exact Git tree."""

import argparse
from datetime import datetime, timezone
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile
import zipfile

import ci_reference
from ci_reference import ROOT

sys.path[:0] = [str(ROOT / "tests/qualification"), str(ROOT / "tests/f43")]
import native
import pilot_upgrade
from native import client, modules, preview, require
from notebook_build import MODULE, digest, files, git


def record(work, tool, head):
    """Derive the version from Git. modules.full will rebuild and verify every member."""
    stamp = datetime.fromtimestamp(int(git("show", "-s", "--format=%ct", head)), timezone.utc)
    version = "v0.0.0-" + stamp.strftime("%Y%m%d%H%M%S") + "-" + head[:12]
    out = work / "current.zip"
    checksum = subprocess.check_output([tool, ROOT, head, MODULE, version, out], text=True, timeout=360).strip()
    require(re.fullmatch(r"h1:[A-Za-z0-9+/]{43}=", checksum), "invalid Go content hash")
    with zipfile.ZipFile(out) as z:
        prefix = MODULE + "@" + version + "/"
        require(z.testzip() is None and all(f.startswith(prefix) for f in z.namelist()), "module identity")
        require(not any(n.startswith(prefix+"docs/evidence/") for n in z.namelist()), "included historical evidence")
        return dict(commit=head, version=version, sum=checksum, zip_sha256=digest(out),
                    files=len(z.filelist), bytes=out.stat().st_size,
                    expanded=sum(f.file_size for f in z.infolist()), evidence_bytes=0)


def locked_download(work, proxy, current, checks):
    # Use a fresh client and module cache with the reviewed checksums already
    # in go.sum. A file proxy cannot vouch for public ownership or sumdb inclusion.
    project = work / "c/consumer"
    dest = work / "clean-download"
    dest.mkdir()
    for name in ("go.mod", "go.sum"):
        shutil.copyfile(project / name, dest / name)
    env = dict(os.environ, GOPROXY=proxy.as_uri(), GOMODCACHE=str(work / "empty-cache"),
               GOSUMDB="sum.golang.org", GOPRIVATE="", GONOSUMDB="", GONOPROXY="", GOVCS="*:off")
    raw = subprocess.check_output(["go", "mod", "download", "-json", MODULE], cwd=dest,
                                  env=env, timeout=120)
    item = json.loads(raw)
    require(item["Path"] == MODULE and item["Version"] == current["version"] and item["Sum"] == current["sum"]
            and digest(Path(item["Zip"])) == current["zip_sha256"] and digest(Path(item["GoMod"])) == digest(ROOT/"go.mod")
            and checks["locks"] == {n: digest(dest / n) for n in ("go.mod", "go.sum")},
            "client selected the wrong module or changed locks")
    return dict(module=item["Path"], version=item["Version"], sum=item["Sum"], mod_sum=item["GoModSum"],
                proxy="file", source="locked-go.sum", public_origin_verified=False)


def pilot(work, head, prior, selection, proxy, fixtures):
    """Re-run the real business application's tests with only its SDK pin updated."""
    base, project = "pilots/releasebook", work / "pilot"
    for name, body in files(head, base):
        path = project / Path(name).relative_to(base)
        path.parent.mkdir(parents=True, exist_ok=True)
        if path.name in ("go.mod", "go.sum"):
            old = (MODULE + " " + prior["version"]).encode()
            new = (MODULE + " " + selection["version"]).encode()
            require(body.count(old) == (1 if path.name == "go.mod" else 2), "unexpected pilot SDK selection")
            if path.name == "go.sum":
                require(body.count(prior["sum"].encode()) == 1
                        and (old + b"/go.mod " + selection["mod_sum"].encode()) in body, "pilot sums")
                body = body.replace(prior["sum"].encode(), selection["sum"].encode())
            body = body.replace(old, new)
        path.write_bytes(body)
    env = dict(os.environ, GOMODCACHE=str(work / "cache-new"), GOPROXY="off", GOVCS="*:off",
               GOSUMDB="sum.golang.org", GONOSUMDB="", GONOPROXY="", GOPRIVATE="")

    def invoke(*args):
        return subprocess.check_output(["go", *args], cwd=project, env=env, timeout=240)

    locks = {n: digest(project / n) for n in ("go.mod", "go.sum")}
    m = json.loads(invoke("list", "-mod=readonly", "-m", "-json", MODULE))
    require(m["Path"] == MODULE and m["Version"] == selection["version"] and m["Sum"] == selection["sum"]
            and "Replace" not in m, "pilot did not select the live module")
    events = [json.loads(line) for line in invoke("test", "-mod=readonly", "-count=1", "-json", ".").splitlines()]
    passed = sorted(e["Test"] for e in events if e["Action"] == "pass" and "Test" in e)
    require(passed == ["TestLedger", "TestRejectAmbiguousInput"] and not any(e["Action"] == "skip" for e in events)
            and locks == {n: digest(project / n) for n in locks}, "pilot test or lock drift")
    upgrade = pilot_upgrade.exercise(work, project, env, prior, selection, proxy,
                                     fixtures=fixtures, reference=ci_reference.REFERENCE)
    require(locks == {n: digest(project / n) for n in locks}, "pilot build changed locks")
    return dict(tests=passed, locks=locks, version=m["Version"], sum=m["Sum"], upgrade=upgrade)


def check(work, machine, head, *, application=None, web_root=ROOT):
    require(machine["target"] in ("linux/amd64", "windows/amd64"), "amd64 only")
    system = "windows" if os.name == "nt" else machine["os"]
    original = preview.read(ROOT / "docs/evidence/f4/amd64-review-20261229" / (system + ".json"))
    require(machine["target"] == original["system"]["target"] and
            preview.go("version") == "go version go1.26.0 " + machine["target"], "toolchain or target")
    cli, fmt = native.default(work, machine, original["default"], True)
    policy = preview.read(modules.POLICY)
    modules.check_policy(policy)
    tool = modules.packer(work)
    current = record(work, tool, head)
    require(current["sum"] != policy["candidate"]["sum"], "different trees must not share an identity")
    print("Reproducing the historical and live modules", flush=True)
    modules.full(work, tool, policy["historical"])
    proxy = modules.full(work, tool, current)
    # Release the client build and module caches before the application
    # run. Keep only the verified file proxy and results across stages.
    with tempfile.TemporaryDirectory(dir=work, prefix="s") as folder:
        stage = Path(folder)
        # Reuse the old E01/E08 client, receipt replay, incompatible replacement
        # and rollback checks. This is a new module observation, never an approval.
        checks = client.qualify(stage, dict(historical=policy["historical"], candidate=current), proxy,
                                original["checks"]["programs"]["sparse"])
        old = original["checks"]
        for name in ("api_sha256", "tests", "fresh_restarts", "rejected_checksums", "refused_replacements",
                     "sparse_sum", "exercise_only"):
            require(checks[name] == old[name], "client coverage drift " + name)
        require(checks["programs"]["full"] == old["programs"]["full"], "historical program drift")
        binary = "headless.exe" if os.name == "nt" else "headless"
        require(all(native.inspect(stage / d / binary, machine["target"]) == fmt for d in ("c", "n")), "loader drift")
        download = locked_download(stage, proxy, current, checks)
        print("Upgrading a copy of the shipped Releasebook ledger to the current SDK", flush=True)
        modules.full(work, tool, policy["candidate"])
        business = pilot(stage, head, policy["candidate"], download, proxy, web_root if application else None)
    result = dict(schema="fons.current-source/v1", source=head, target=machine["target"], default=cli, binary=fmt,
                  module=current, download=download, checks=checks, pilot=business, protocol=policy["baseline"]["protocol"],
                  processor_abi_sha256=digest(ROOT / "docs/contracts/processor-v1.abi.json"),
                  web_lock_sha256=digest(ROOT / "tests/f2/web-v1.json"),
                  verdict="passed", public_go_freeze=False, public_release=False)
    if application is not None:
        import native_notebook
        print("Checking application load, isolation and editor handoff on the full SDK", flush=True)
        project = modules.consumer(work / "a", preview.SOURCE, proxy, current, work / "cache-new")
        app = native_notebook.exercise(work / "observations", project, result, web_root)
        with application.open("xb") as f:
            f.write(native_notebook.encode(app))
        result["notebook_sha256"] = digest(application)
        native_notebook.verify(application, result)
    return result


def run(application=None):
    head = ci_reference.live()
    with tempfile.TemporaryDirectory(prefix="source-") as directory:
        root = Path(directory).resolve()
        require(not root.is_relative_to(ROOT), "use external build storage")
        machine = native.host(root)
        os.environ.update(GOENV="off", GOWORK="off", GOTOOLCHAIN="local", GOFLAGS="", GOPROXY="off",
                          GOMAXPROCS="4", GOOS=machine["target"].split("/")[0], GOARCH="amd64",
                          GOAMD64="v1", CGO_ENABLED="1", GOEXPERIMENT="")
        os.environ.pop("NOTEBOOK_EVIDENCE", None)
        result = check(root, machine, head, application=application)
    require(ci_reference.live() == head, "source changed")
    return result


if __name__ == "__main__":
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("--out", type=Path, required=True)
    p.add_argument("--application", type=Path, help="additional notebook report using built Web fixtures")
    args = p.parse_args()
    out = args.out
    paths = [out] + ([args.application] if args.application else [])
    require(len({p.resolve() for p in paths}) == len(paths)
            and all(not os.path.lexists(p) and p.parent.is_dir() and not p.resolve().is_relative_to(ROOT)
                    for p in paths), "new distinct external outputs required")
    data = native.delivery.encode(run(args.application))
    with out.open("xb") as f:
        f.write(data)
    print("Verified the checkout, default CLI, SDK and independent clients", flush=True)
