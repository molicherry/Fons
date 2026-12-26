"""Build the independent notebook against an offline export of the public Go preview."""

import hashlib
import io
import json
import os
from pathlib import Path
import subprocess
import tarfile
import zipfile
from datetime import datetime, timezone

ROOT = Path(__file__).resolve().parents[2]
MODULE = "fons.dev/fons"
APP = "example.net/notebook"
PUBLIC = {MODULE + "/sdk/go", MODULE + "/sdk/host"}
FLAGS = ["-mod=readonly", "-trimpath", "-buildvcs=false"]


def require(value, message):
    if not value:
        raise ValueError(message)


def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def git(*args):
    return subprocess.check_output(["git", *args], cwd=ROOT)


def files(commit, *paths):
    data = git("archive", commit, "--", *paths)
    with tarfile.open(fileobj=io.BytesIO(data)) as archive:
        for item in archive:
            if item.isfile():
                yield item.name, archive.extractfile(item).read()


def package(root, commit):
    """Make a local file proxy with a distinct, reproducible pseudo-version."""
    proxy = root / "proxy"
    dest = proxy / MODULE / "@v"
    dest.mkdir(parents=True)
    stamp = int(git("show", "-s", "--format=%ct", commit))
    dt = datetime.fromtimestamp(stamp, timezone.utc)
    version = "v0.0.0-" + dt.strftime("%Y%m%d%H%M%S") + "-" + commit[:12]
    (dest / (version + ".info")).write_text(json.dumps(dict(Version=version, Time=dt.isoformat())))
    archive = dest / (version + ".zip")
    with zipfile.ZipFile(archive, "x", zipfile.ZIP_DEFLATED) as z:
        for name, data in files(commit, "go.mod", "go.sum", "internal", "sdk/go", "sdk/host"):
            if name == "go.mod":
                (dest / (version + ".mod")).write_bytes(data)
            z.writestr(zipfile.ZipInfo(MODULE + "@" + version + "/" + name), data)
    return proxy, dict(commit=commit, version=version, zip_sha256=digest(archive))


class Consumer:
    def __init__(self, root, app, sdk):
        self.cwd = root / "consumer"
        self.cwd.mkdir(parents=True)
        for name, data in files(app, "examples/notebook"):
            dest = self.cwd / Path(name).relative_to("examples/notebook")
            dest.parent.mkdir(parents=True, exist_ok=True)
            dest.write_bytes(data)
        proxy, pin = package(root, sdk)
        self.env = dict(os.environ, GOWORK="off", GOTOOLCHAIN="local", GOSUMDB="off",
                        GOFLAGS="", GOENV="off", GONOPROXY="none", GOPRIVATE="",
                        GOPROXY=proxy.as_uri(), GOMAXPROCS="4")
        self.record = dict(app=app, sdk=pin, profiles={})
        self.record["source_lock"] = digest(self.cwd / "go.sum")
        self.go("mod", "edit", "-dropreplace=" + MODULE, "-require=" + MODULE + "@" + pin["version"])
        selected = json.loads(self.go("mod", "download", "-json", MODULE))
        require(selected["Path"] == MODULE and selected["Version"] == pin["version"] and
                digest(Path(selected["Zip"])) == pin["zip_sha256"], "unexpected SDK archive")
        self.env["GOPROXY"] = "off"
        self.go("mod", "verify")
        self.mod = json.loads(self.go("mod", "edit", "-json"))
        require(self.mod["Module"]["Path"] == APP and not self.mod["Replace"], "not independent")
        self.record["locks"] = self.locks()
        match = [s for s in (self.cwd / "go.sum").read_text().splitlines() if s.startswith(MODULE + " ")]
        require(match == [MODULE + " " + pin["version"] + " " + selected["Sum"],
                          MODULE + " " + pin["version"] + "/go.mod " + selected["GoModSum"]], "unresolved SDK")
        self.record["sdk_checksums"] = match

    def go(self, *args):
        return subprocess.check_output(["go", *args], cwd=self.cwd, env=self.env,
                                       text=True, timeout=300).strip()

    def locks(self):
        return {k: digest(self.cwd / k) for k in ("go.mod", "go.sum")}

    def build(self, profile):
        flags = FLAGS + (["-tags=fons_web"] if profile == "web" else [])
        path = self.cwd.parent / profile
        declared = json.loads(self.go("list", *flags, "-json", "."))
        imports = sorted(set().union(*(declared.get(k, []) for k in ("Imports", "TestImports", "XTestImports"))))
        direct = {p for p in imports if "." in p.split("/")[0]}
        require(direct == PUBLIC and declared["ImportPath"] == APP, "unexpected direct import")
        require(not declared.get("CgoFiles") and not declared.get("IgnoredOtherFiles"), "unexpected source")
        sources = sorted(name for k in ("GoFiles", "TestGoFiles", "XTestGoFiles") for name in declared.get(k, []))
        deps = sorted(self.go("list", *flags, "-deps", ".").splitlines())
        require(not any(p.startswith(MODULE + "/examples/") for p in deps), "framework example dependency")
        contracts = self.go("list", *flags, "-deps", "-f", "{{if not .Standard}}{{.ImportPath}}{{end}}",
                            MODULE + "/sdk/go").split()
        require(contracts == [MODULE + "/sdk/go"], "contract dependencies")
        self.go("build", *flags, "-ldflags=-s -w", "-o", path, ".")
        version = self.go("version", "-m", path)
        pin = self.record["sdk"]["version"]
        require("dep\t" + MODULE + "\t" + pin + "\t" + self.record["sdk_checksums"][0].split()[-1] in version and "=>" not in version,
                "executable has wrong SDK")
        require(self.record["locks"] == self.locks(), "build modified lock")
        linked = {}
        for line in version.splitlines():
            if not line.startswith("\tdep\t"):
                continue
            _, _, name, tag, checksum = line.split("\t")
            if name != MODULE:
                linked[name] = {"version": tag, "sum": checksum}
        self.record["profiles"][profile] = dict(sources=sources, imports=imports, linked=linked, bytes=path.stat().st_size,
                sha256=digest(path), dependencies=len(deps),
                deps_sha256=hashlib.sha256(("\n".join(deps) + "\n").encode()).hexdigest())
        return path, deps
