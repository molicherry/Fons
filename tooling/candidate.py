"""Assemble and inspect private application RCs. Never tag, sign or publish."""

import argparse
import hashlib
import json
import os
from pathlib import Path
import shutil
import stat
import tempfile
import zipfile

from exercises import EXE, OS, ROOT, require, sha
import operations
import prepare

RELEASE = "0.1.0-rc.1"
GATE = ROOT / "tests/qualification/production.json"
SAMPLE = ("fons.json", "go.mod", "go.sum", "client.go", "ledger.go", "ledger_test.go", "local.go", "main.go",
          "policy.go", "repository.go", "observations.json", ".gitattributes", ".gitignore")


def canonical(d):
    return (json.dumps(d, sort_keys=True, ensure_ascii=True, indent=2) + "\n").encode()


def checked_files(folder):
    output = {}
    for f in folder.rglob("*"):
        require(not f.is_symlink(), "unexpected link")
        if f.is_file():
            output[f.relative_to(folder).as_posix()] = f
    return output


def mode(name, target):
    return 0o700 if name.startswith("bin/") and target == "linux" else 0o600


def assemble(dest, kind, target, files):
    policy = prepare.preview.read(GATE)
    require(policy["candidate_channel"] == "private-amd64" and policy["authorization"] == "review-only"
            and policy["public_go_v1"] == "withheld" and len(policy["unresolved"]) == 7
            and set(policy["deferred"]) == {"linux/arm64", "windows/arm64"}, "promotion policy changed")
    require(target in {"linux", "windows"} and kind in {"developer", "runtime"}, "unreviewed target")
    entries = {name: dict(bytes=path.stat().st_size, sha256=sha(path), mode=oct(mode(name, target)))
               for name, path in sorted(files.items())}
    manifest = dict(schema="fons.application-kit/v1", version=RELEASE, channel="private-amd64",
                    authorization="review-only", public_release=False, target=target + "/amd64", kit=kind,
                    policy_sha256=sha(GATE), sdk=prepare.preview.read(prepare.modules.POLICY)["candidate"],
                    files=entries)
    with zipfile.ZipFile(dest, "x", compression=zipfile.ZIP_STORED, allowZip64=False) as z:
        for name in ["manifest.json", *sorted(files)]:
            entry = zipfile.ZipInfo(name, date_time=(1980, 1, 1, 0, 0, 0))
            entry.create_system = 3
            entry.external_attr = (stat.S_IFREG | mode(name, target)) << 16
            z.writestr(entry, canonical(manifest) if name == "manifest.json" else files[name].read_bytes())
    return manifest


def inspect(package, expected, manifest, directory):
    require(sha(package) == expected, "archive digest")
    directory.mkdir(mode=0o700)
    with zipfile.ZipFile(package) as z:
        require(z.namelist() == ["manifest.json", *sorted(manifest["files"])] and
                z.read("manifest.json") == canonical(manifest), "archive manifest")
        for entry in z.infolist():
            name = entry.filename
            require("\\" not in name and not name.startswith("/") and ":" not in name
                    and all(p not in ("", ".", "..") for p in name.split("/")), "unsafe release name")
            bits = mode(name, manifest["target"].split("/")[0])
            require(entry.external_attr == (stat.S_IFREG | bits) << 16 and entry.compress_type == zipfile.ZIP_STORED,
                    "archive mode")
            body = z.read(entry)
            if name != "manifest.json":
                require(manifest["files"][name] == dict(bytes=len(body), sha256=hashlib.sha256(body).hexdigest(),
                                                        mode=oct(bits)), "archive member identity")
            out = directory / name
            out.parent.mkdir(exist_ok=True, parents=True)
            with out.open("xb") as f:
                f.write(body)
            out.chmod(bits)


def materials(kit, pair, target):
    all_files = checked_files(kit)
    suffix = ".exe" if target == "windows" else ""
    require(set(all_files) == {"bin/fons" + suffix, "bin/fons-install" + suffix}
            | {"share/" + p for p in prepare.preview.read(prepare.ASSETS)}
            | {"share/" + p for p in prepare.preview.read(prepare.FILES.parent / "frontend.json")}
            | {"share/proxy/" + p for p in prepare.preview.read(prepare.FILES.parent / "proxy.json")}, "kit allowlist")
    common = {name: path for name, path in all_files.items()
              if name.startswith("share/notices/") or name == "bin/fons-install" + suffix}
    for lang in ("", ".zh-CN"):
        path = ROOT / "docs" / ("f4-quick" + lang + ".md")
        common[path.name] = path
    project = {"examples/releasebook/" + name: operations.PILOT / name for name in SAMPLE}
    runtime = {"applications/" + p.name: p for p in pair}
    return {"developer": {**all_files, **project, **common}, "runtime": {**common, **runtime}}


def build(work, output, target):
    require(target == OS or (target == "windows" and OS == "linux"), "unsupported cross-build")
    native = work / "source-kit"
    prepare.prepare(native, OS)
    pair = operations.build_pair(native, work, target)
    kit = native
    if target != OS:
        kit = work / "target-kit"
        kit.mkdir()
        shutil.copytree(native / "share", kit / "share")
        prepare.compile_tools(kit / "bin", target)
    products = {}
    for kind, files in materials(kit, pair, target).items():
        name = f"fons-{kind}-{RELEASE}-{target}-amd64.zip"
        package = output / name
        m = assemble(package, kind, target, files)
        pin = sha(package)
        # Recreate the ZIP from the selected input inventory and inspect every
        # byte of the archive actually handed to the test process.
        again = work / ("second-" + name)
        require(assemble(again, kind, target, files) == m and sha(again) == pin, "candidate rebuild drift")
        inspect(package, pin, m, work / (kind + " kit"))
        products[kind] = dict(file=name, sha256=pin, bytes=package.stat().st_size, entries=len(files),
                              manifest_sha256=hashlib.sha256(canonical(m)).hexdigest())
    suffix = ".exe" if target == "windows" else ""
    programs = {name: sha(kit / "bin" / (name + suffix)) for name in ("fons", "fons-install")}
    return dict(version=RELEASE, target=target + "/amd64", channel="private-amd64", public_release=False,
                products=products, programs=programs, applications={p.name: sha(p) for p in pair})


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--out", type=Path, required=True)
    parser.add_argument("--target", choices=["linux", "windows"], default=OS)
    args = parser.parse_args()
    out = args.out.resolve()
    require(ROOT not in out.parents and not out.exists(), "use a fresh private destination outside Git")
    source = prepare.preview.checkout()
    with tempfile.TemporaryDirectory(dir=out.parent) as stage:
        work = Path(stage)
        folder = work / "archives"
        folder.mkdir()
        builds = build(work, folder, args.target)
        require(prepare.preview.checkout() == source, "changed checkout")
        record = dict(schema="fons.private-rc/v1", source=source, builder=OS, candidate=builds)
        (folder / "candidate.json").write_bytes(canonical(record))
        folder.rename(out)
        print(canonical(record).decode())


if __name__ == "__main__":
    main()
