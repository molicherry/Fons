"""Build real Go module archives from pinned Git trees, isolated from the preview cache."""

from datetime import datetime, timezone
import os
from pathlib import Path
import shutil
import subprocess
import zipfile

import delivery
import preview
from notebook_build import MODULE, ROOT, Template, digest, files, git, require

HERE = Path(__file__).resolve().parent
POLICY = HERE / "freeze.json"


def check_policy(p):
    b = p["baseline"]
    require(p["schema"] == "fons.go-freeze-review/v1" and p["module"] == MODULE and p["go"] == "go1.26.0"
            and p["historical"]["commit"] == preview.SOURCE and p["candidate"]["commit"] != preview.SOURCE,
            "unreviewed version")
    require(b == dict(protocol="go/preview.2", accepted_by_open=["go/preview.1", "go/preview.2"],
                      accepted_by_open_web=["go/preview.2"], packages=[MODULE + "/sdk/go", MODULE + "/sdk/host"],
                      optional_tag="fons_web", api_sha256=digest(preview.LOCK), counts=[57, 20, 19],
                      change_rule="exact-match-or-new-review", scope="trusted-local-sqlite", public_stability=False),
            "unexpected API scope")
    require(b["public_stability"] is False and [len(v) for v in preview.read(preview.LOCK).values()] == b["counts"],
            "API lock")
    rev = p["candidate"]["commit"]
    require(not git("diff", "--name-only", preview.SOURCE, rev, "--", *preview.BUILD_INPUTS)
            and not git("diff", "--name-only", rev, "--", "docs/evidence/go.mod"),
            "product or module boundary drift")
    for row in (p["historical"], p["candidate"]):
        require(git("rev-parse", row["commit"]).decode().strip() == row["commit"], "full Git commit required")
        subprocess.run(["git", "merge-base", "--is-ancestor", row["commit"], "HEAD"], cwd=ROOT, check=True)


def packer(work):
    # Go already ships its module ZIP implementation. Use a disposable copy,
    # without changing GOROOT or introducing another application build module.
    tool = work / "pack"
    shutil.copytree(Path(preview.go("env", "GOROOT")) / "src/cmd/vendor/golang.org/x/mod", tool)
    (tool / "go.mod").write_text("module golang.org/x/mod\n\ngo 1.26.0\n", newline="\n")
    shutil.copyfile(HERE / "testdata/module.go", tool / "main.go")
    binary = work / ("pack.exe" if os.name == "nt" else "pack-module")
    subprocess.run(["go", "build", "-mod=readonly", "-buildvcs=false", "-o", binary, "."],
                   cwd=tool, check=True, timeout=300)
    return binary


def full(work, tool, pin):
    """Validate all Git paths, the Go content sum and the reproduction ZIP separately."""
    commit, version = pin["commit"], pin["version"]
    t = datetime.fromtimestamp(int(git("show", "-s", "--format=%ct", commit)), timezone.utc)
    require(version == "v0.0.0-" + t.strftime("%Y%m%d%H%M%S") + "-" + commit[:12], "pseudo-version")
    proxy = work / "full"
    dest = proxy / MODULE / "@v"
    dest.mkdir(parents=True, exist_ok=True)
    path = dest / (version + ".zip")
    result = subprocess.check_output([tool, ROOT, commit, MODULE, version, path], text=True, timeout=360).strip()
    names = set(git("ls-tree", "-rz", "--name-only", commit).decode().rstrip("\0").split("\0"))
    nested = tuple(n[:-6] for n in names if n.endswith("/go.mod"))
    expected = {n for n in names if not n.startswith(nested)}
    prefix = MODULE + "@" + version + "/"
    with zipfile.ZipFile(path) as z:
        require({prefix + n for n in expected} == set(z.namelist()) and len(expected) == len(z.namelist()),
                "unexpected exclusions in Go module")
        evidence = sum(f.file_size for f in z.infolist() if f.filename.startswith(prefix + "docs/evidence/"))
        expanded = sum(f.file_size for f in z.infolist())
        mod = z.read(prefix + "go.mod")
    record = dict(commit=commit, version=version, sum=result, zip_sha256=digest(path), files=len(expected),
                  bytes=path.stat().st_size, expanded=expanded, evidence_bytes=evidence)
    require(record == pin and mod == git("show", commit + ":go.mod"), "changed module " + commit[:7])
    (dest / (version + ".mod")).write_bytes(mod)
    (dest / (version + ".info")).write_bytes(delivery.encode(dict(Version=version, Time=t.isoformat())))
    return proxy


def consumer(work, app, proxy, pin, cache, *, successor=False):
    """Resolve an unchanged external caller or its exercise-only next revision."""
    folder = work / "consumer"
    folder.mkdir(parents=True)
    for name, data in files(app, "examples/notebook"):
        out = folder / Path(name).relative_to("examples/notebook")
        out.parent.mkdir(parents=True, exist_ok=True)
        if successor and out.name == "journal.go":
            require(data.count(b"appRevision = 4") == 1, "unexpected revision")
            data = data.replace(b"appRevision = 4", b"appRevision = 5")
        out.write_bytes(data)
    client = Template(work, app, proxy, pin, cache=cache, developer=True)
    require(client.record["sdk_checksums"][0] == MODULE + " " + pin["version"] + " " + pin["sum"],
            "unexpected consumer selection")
    return client


def reject_mix(root, client, wrong, other_sum):
    # A download failure, missing archive or stale warm cache is not a checksum test.
    root.mkdir()
    for file in ("go.mod", "go.sum"):
        shutil.copyfile(client.cwd / file, root / file)
    env = dict(client.env, GOMODCACHE=str(root / "empty"), GOPROXY=wrong.as_uri())
    result = subprocess.run(["go", "mod", "download", MODULE], env=env, cwd=root,
                            capture_output=True, text=True, timeout=180)
    wanted = client.record["sdk_checksums"][0].split()[-1]
    require(result.returncode != 0 and "checksum mismatch" in result.stderr and
            wanted != other_sum and all(x in result.stderr for x in (wanted, other_sum, MODULE)) and
            client.locks() == {name: digest(root / name) for name in ("go.mod", "go.sum")},
            "expected a Go module checksum refusal")
