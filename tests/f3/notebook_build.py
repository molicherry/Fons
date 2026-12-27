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


def archive_bytes(commit, version):
    """Produce the same preview export on every review machine."""
    buf = io.BytesIO()
    with zipfile.ZipFile(buf, "w", zipfile.ZIP_STORED) as z:
        for name, data in files(commit, "go.mod", "go.sum", "internal", "sdk/go", "sdk/host"):
            item = zipfile.ZipInfo(MODULE + "@" + version + "/" + name)
            item.create_system = 3
            z.writestr(item, data)
    return buf.getvalue()


def package(root, commit):
    """Make a local file proxy with a distinct, reproducible pseudo-version."""
    proxy = root / "proxy"
    dest = proxy / MODULE / "@v"
    dest.mkdir(parents=True)
    stamp = int(git("show", "-s", "--format=%ct", commit))
    dt = datetime.fromtimestamp(stamp, timezone.utc)
    version = "v0.0.0-" + dt.strftime("%Y%m%d%H%M%S") + "-" + commit[:12]
    (dest / (version + ".info")).write_text(json.dumps(dict(Version=version, Time=dt.isoformat())))
    (dest / (version + ".mod")).write_bytes(git("show", commit + ":go.mod"))
    archive = dest / (version + ".zip")
    archive.write_bytes(archive_bytes(commit, version))
    return proxy, dict(commit=commit, version=version, zip_sha256=digest(archive))


class Template:
    """Build an existing locked template or prepare a developer copy for F3."""
    def __init__(self, root, app, proxy, pin, *, cache=None, developer=False):
        self.cwd = root / "consumer"
        self.env = dict(os.environ, GOWORK="off", GOTOOLCHAIN="local", GOSUMDB="off",
                        GOFLAGS="", GOENV="off", GONOPROXY="none", GOPRIVATE="",
                        GOPROXY=proxy.as_uri(), GOMAXPROCS="4")
        # The sparse test export has the same pseudo-version as a full source
        # checkout. Never place it in the developer's module cache.
        downloads = Path(self.go("env", "GOMODCACHE")) / "cache/download"
        private = root / "modules" if cache is None else cache
        self.env["GOMODCACHE"] = str(private)
        self.record = dict(app=app, sdk=pin, profiles={})
        self.record["source_lock"] = digest(self.cwd / "go.sum")
        before = self.locks()
        if developer:
            self.go("mod", "edit", "-dropreplace=" + MODULE, "-require=" + MODULE + "@" + pin["version"])
        else:
            self.env["GOCACHE"] = str(root / "build-cache")
            require(not json.loads(self.go("mod", "edit", "-json"))["Replace"], "template contains a replacement")
        selected = json.loads(self.go("mod", "download", "-json", MODULE))
        require(selected["Path"] == MODULE and selected["Version"] == pin["version"] and
                digest(Path(selected["Zip"])) == pin["zip_sha256"], "unexpected SDK archive")
        self.mod = json.loads(self.go("mod", "edit", "-json"))
        require(self.mod["Module"]["Path"] == APP and not self.mod["Replace"] and
                Path(selected["Zip"]).resolve().is_relative_to(private.resolve()), "not independent")
        self.record["locks"] = self.locks()
        require(developer or before == self.record["locks"], "template needs a lock update")
        self.env["GOPROXY"] = downloads.as_uri()
        locked = [m["Path"] + "@" + m["Version"] for m in self.mod["Require"] if m["Path"] != MODULE]
        if locked:
            self.go("mod", "download", *locked)
        self.env["GOPROXY"] = "off"
        self.go("mod", "verify")
        require(self.locks() == self.record["locks"], "dependency import changed application locks")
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
        path = self.cwd.parent / (profile + (".exe" if os.name == "nt" else ""))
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
                sha256=digest(path), packages=deps, dependencies=len(deps),
                deps_sha256=hashlib.sha256(("\n".join(deps) + "\n").encode()).hexdigest())
        return path


class Consumer(Template):
    def __init__(self, root, app, sdk, *, cache=None):
        self.cwd = root / "consumer"
        self.cwd.mkdir(parents=True)
        for name, data in files(app, "examples/notebook"):
            dest = self.cwd / Path(name).relative_to("examples/notebook")
            dest.parent.mkdir(parents=True, exist_ok=True)
            dest.write_bytes(data)
        proxy, pin = package(root, sdk)
        super().__init__(root, app, proxy, pin, cache=cache, developer=True)
