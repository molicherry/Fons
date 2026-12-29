"""Bind F4 packaging tools to the measured source, locks and independent application."""

import json
from pathlib import Path
import runpy
import subprocess

from notebook_build import ROOT, digest, git, require
from review_notebook import LATEST, THIRD

SOURCE = "fea5beefe74e776785cc2a55e5d4ebfd50d0ceec"
INDEX = "662dcd39305ef5c835f9dd429e119f18a3c5032b0178a1f80884671e5b3676dc"
EVIDENCE = ROOT / "docs/evidence/f3/amd64-preview-20261227"
ATTACHED = EVIDENCE.parent / "amd64-attached-20261227"
LOCK = ROOT / "tests/f4/go-preview.json"
BUILD_INPUTS = ("cmd", "internal", "sdk", "examples", "web", "go.mod", "go.sum",
                ".gitattributes", "docs/contracts", "docs/third-party.json", "tests/f4/go-preview.json")


def read(path):
    return json.loads(path.read_bytes())


def checkout():
    require(not git("status", "--porcelain"), "clean checkout required")
    require(not git("diff", "--name-only", SOURCE, "--", *BUILD_INPUTS), "product inputs differ from F3")
    return git("rev-parse", "HEAD").decode().strip()


def inventory(folder, expected):
    require(digest(folder / "index.json") == expected, "unreviewed evidence index")
    index = read(folder / "index.json")
    require(index["verdict"] == "passed", "incomplete evidence")
    actual = {p.relative_to(folder).as_posix(): digest(p) for p in folder.rglob("*")
              if p.is_file() and p != folder / "index.json"}
    require(actual == index["sha256"], "changed evidence files")
    return index


def inputs():
    # F3 is already reviewed on its own checkout. Never substitute the later
    # packaging commit as the measured program or derive trust from a ZIP.
    index = inventory(EVIDENCE, INDEX)
    previous = inventory(ATTACHED, index["additional"]["attached_index_sha256"])
    require(index["candidate"] == SOURCE and previous["candidate"] == THIRD, "evidence revision")
    require(digest(LOCK) == index["additional"]["api_sha256"] and
            digest(ROOT / "docs/third-party.json") == index["sha256"]["notices-index.json"], "API or notices")
    app = read(EVIDENCE / "linux/application.json")
    windows = read(EVIDENCE / "windows/f3.json")
    default = read(EVIDENCE / "windows/f2a.json")["binaries"]["default"]
    export = windows["application_export"]
    require(app["commit"] == windows["commit"] == SOURCE and
            all(export[k] == app["builds"][LATEST][k] for k in export if k != "profiles"), "mixed SDK")
    recorded = windows["binaries"]["default"].copy()
    recorded["packages"] = recorded.pop("dependencies")
    require(default == recorded, "Windows CLI mismatch")
    win_app = dict(commit=SOURCE, default=default, builds={LATEST: export})
    return app, win_app


def legacy_windows():
    # 68dabfc's Windows diagnostic built examples/notebook with its developer
    # replacement. Its digest is distinct from the new independent 3p build.
    return read(ATTACHED / "diagnostics/windows-cross.json")["notebook"]["headless"]["binary"]["sha256"]


def go(*args):
    return subprocess.check_output(["go", *args], cwd=ROOT, encoding="utf-8", timeout=300).strip()


def notice_texts():
    """Collect the reviewed bytes on either system, without rerunning a Linux-only license audit."""
    index = read(ROOT / "docs/third-party.json")
    require(all(digest(ROOT / path) == sha for path, sha in index["locks"].items()), "notice lock drift")
    legal = runpy.run_path(str(ROOT / "scripts/verify-licenses.py"))["legal"]
    texts = {}
    components = index["go"]["components"]
    dist = Path(go("env", "GOROOT"))
    sources = {"go": dist, "tzdb": dist / "lib/time"}
    sources.update({k: dist / "src" / k for k in components if k.startswith("vendor/")})
    go("mod", "verify")
    fmt = "{{.Path}}|{{.Dir}}|{{.Version}}|{{.Sum}}|{{if .Replace}}replace{{end}}"
    for line in go("list", "-m", "-mod=readonly", "-f", fmt, *sorted(components.keys() - sources.keys())).splitlines():
        name, folder, version, checksum, replace = line.split("|")
        entry = components[name]
        require(folder and not replace and (version, checksum) == (entry["version"], entry["sum"]), "module " + name)
        sources[name] = Path(folder)
    for name, entry in components.items():
        extra = {"tzdb": ["README"], "modernc.org/mathutil": ["mersenne/LICENSE"]}.get(name, [])
        require(legal(sources[name], texts, extra) == entry["files"], "Go notices " + name)
    # The web lock contains every non-platform npm component in the inventory.
    for name, entry in index["npm"]["components"].items():
        if "files" in entry:
            directory = ROOT / "web/node_modules" / name
            installed = read(directory / "package.json")
            require(installed["name"] == name and installed["version"] == entry["version"] and
                    legal(directory, texts) == entry["files"], "Web notices " + name)
    return texts
