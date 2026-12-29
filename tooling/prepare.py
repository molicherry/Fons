"""Assemble a private developer kit from the reviewed module, locks and warmed caches."""

import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile

HERE = Path(__file__).resolve().parent
ROOT = HERE.parent
sys.path.insert(0, str(ROOT / "tests/qualification"))
import review  # Load the exact F4 qualification adapters and their paths.
from review import modules, preview, require

FILES = HERE / "internal/starter/files"
ASSETS = HERE / "internal/format/assets.json"
GO = "go1.26.0"


def digest(data):
    return hashlib.sha256(data).hexdigest()


def assets():
    bodies = {"notices/index.json": (ROOT / "docs/third-party.json").read_bytes()}
    for pin, body in preview.notice_texts().items():
        require(digest(body) == pin, "notice pin")
        bodies["notices/" + pin + ".txt"] = body
    web = preview.read(ROOT / "tests/f2/web-v1.json")["artifacts"]
    for name, tree in (("runtime", "web"), ("editor", "examples/web/editor")):
        pin = web[tree].removeprefix("sha256:")
        source = ROOT / tree / "dist" / pin
        manifest = (source / "integrity.json").read_bytes()
        require(digest(manifest) == pin, "Web manifest")
        prefix = "web/" + name + "/"
        bodies[prefix + "integrity.json"] = manifest
        for path, entry in json.loads(manifest)["files"].items():
            require(re.fullmatch(r"[A-Za-z0-9_-]+\.[a-z]+", path), "asset name")
            body = (source / path).read_bytes()
            require(entry == dict(size=str(len(body)), sha256=digest(body)), "Web asset")
            bodies[prefix + path] = body
    return bodies


def frontend():
    # Preserve the published editor lock, relocating only the bundled SDK path.
    data = {}
    editor = ROOT / "examples/web/editor"
    for name in (".npmrc", "build.mjs", "tsconfig.json", "package.json", "package-lock.json",
                 "index.tsx", "editor.css", "plugin.json"):
        body = (editor / name).read_bytes()
        if name in ("package.json", "package-lock.json"):
            require(b"file:../../../sdk/web" in body, "Web SDK path")
            body = body.replace(b"file:../../../sdk/web", b"file:sdk")
        data["ui/" + name] = body
    for name in ("package.json", "index.d.ts", "index.js", "build.mjs"):
        data["ui/sdk/" + name] = (ROOT / "sdk/web" / name).read_bytes()
    return data


def inventory(bodies):
    record = {n: digest(b) for n, b in sorted(bodies.items())}
    return (json.dumps(record, indent=2) + "\n").encode()


def proxy(share, work):
    policy = preview.read(modules.POLICY)
    modules.check_policy(policy)
    sdk = policy["candidate"]
    source = modules.full(work, modules.packer(work), sdk)
    cache = Path(preview.go("env", "GOMODCACHE")) / "cache/download"
    locks = (ASSETS.parent / "go.sum.tmpl").read_text().splitlines()
    require(f"fons.dev/fons {sdk['version']} {sdk['sum']}" in locks, "SDK sum")
    indirect = re.findall(r"(?m)^\s+(\S+) (v\S+) // indirect$", (ASSETS.parent / "go.mod.tmpl").read_text())
    require(len(indirect) == 13, "module inventory")
    for module, version in indirect:
        escaped = re.sub(r"[A-Z]", lambda m: "!" + m[0].lower(), module)
        directory = Path(escaped) / "@v"
        (source / directory).mkdir(parents=True, exist_ok=True)
        for ext in (".zip", ".mod", ".info"):
            rel = directory / (version + ext)
            if ext == ".info":
                info = preview.read(cache / rel)
                require(info["Version"] == version, "module version")
                # Drop cache-specific Origin fields, including mirror URLs.
                (source / rel).write_bytes(modules.delivery.encode(dict(Version=version, Time=info["Time"])))
            else:
                shutil.copyfile(cache / rel, source / rel)
    proxy_lock = {p.relative_to(source).as_posix(): modules.digest(p)
                  for p in sorted(source.rglob("*")) if p.is_file()}
    require(proxy_lock == preview.read(FILES.parent / "proxy.json"), "offline proxy input drift")
    shutil.copytree(source, share / "proxy")


def compile_tools(dest, target):
    dest.mkdir()
    env = dict(os.environ, GOOS=target, GOARCH="amd64", GOAMD64="v1", GOEXPERIMENT="",
               CGO_ENABLED="0", GOENV="off", GOFLAGS="", GOTOOLCHAIN="local", GOPROXY="off", GOWORK="off")
    for command in ("fons", "fons-install"):
        exe = dest / (command + (".exe" if target == "windows" else ""))
        subprocess.run(["go", "build", "-mod=readonly", "-trimpath", "-buildvcs=false", "-ldflags=-s -w",
                        "-o", exe, "./cmd/" + command], check=True, env=env, cwd=HERE, timeout=300)


def prepare(dest, target):
    require(not dest.exists() and ROOT not in dest.parents, "use a new directory outside the repository")
    require(preview.go("env", "GOVERSION") == GO and target in ("linux", "windows"), "toolchain")
    data = assets()
    require(inventory(data) == ASSETS.read_bytes(), "asset inventory drift")
    sources = frontend()
    require(inventory(sources) == (FILES.parent / "frontend.json").read_bytes(), "frontend source drift")
    data.update(sources)
    with tempfile.TemporaryDirectory(dir=dest.parent) as tmp:
        stage = Path(tmp) / "kit"
        for name, body in data.items():
            path = stage / "share" / name
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_bytes(body)
        proxy(stage / "share", Path(tmp))
        compile_tools(stage / "bin", target)
        stage.rename(dest)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--out", type=Path, required=True)
    parser.add_argument("--target", default=preview.go("env", "GOOS"), choices=["linux", "windows"])
    args = parser.parse_args()
    prepare(args.out.resolve(), args.target)
