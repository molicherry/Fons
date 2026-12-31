"""Audit the retained amd64 bytes in place without executing programs from a ZIP."""

import hashlib
import io
from pathlib import Path
import runpy
import subprocess
import tempfile
import zipfile

ROOT = Path(__file__).resolve().parents[2]
EVIDENCE = ROOT / "docs/evidence/f4"
INVENTORY = ROOT / "docs/third-party.json"
FREEZE = ROOT / "tests/qualification/freeze.json"
PROXY = ROOT / "tooling/internal/starter/proxy.json"
REVIEW = "ec50cafafd51a27d025527e53d747ea3b8cfaea69753ef6e6c7c393056851750"
KITS = "d8e18d9e7695c367a6b52071ec4c92e2e4ebfda1737f2e0710a599a62d1ddb8a"
PAIR = {target: "fons-fea5bee-" + target + "-amd64.zip" for target in ("linux", "windows")}
# SHA-256 of the installed Releasebook revision 1 in each reviewed runtime kit.
PROGRAMS = {
    "linux": "a4694fc684bee3af6873446b8431e049953f4dd74d2af849a1d459e52b26ff36",
    "windows": "c4b1549f413200b71c2c0f2c06bd0d2c897d98b0bd64c0c58411fe721d4e6179",
}
RC = runpy.run_path(str(ROOT / "tooling/verify_rc.py"))
require, parse = RC["require"], RC["parse"]


def sha(data):
    return hashlib.sha256(data).hexdigest()


def read(path):
    return parse(path.read_bytes())


def retained(stage, pin, name):
    folder = EVIDENCE / ("amd64-" + stage + "-20261229")
    raw = (folder / "index.json").read_bytes()
    require(sha(raw) == pin, "unexpected retained index")
    report = (folder / (name + ".json")).read_bytes()
    field = "sha256" if stage == "preview" else "reports"
    require(sha(report) == parse(raw)[field][name + ".json"], "changed retained report")
    return parse(report)


def notices(inventory):
    texts = {v + ".txt": v for ecosystem in ("go", "npm")
             for c in inventory[ecosystem]["components"].values()
             for v in c.get("files", {}).values()}
    require(texts and all(sha((ROOT / p).read_bytes()) == v for p, v in inventory["locks"].items()),
            "changed dependency locks")
    return dict(texts, **{"index.json": sha(INVENTORY.read_bytes())})


def check_members(archive, prefix, expected):
    names = [p for p in archive.namelist() if p.startswith(prefix)]
    require(sorted(names) == sorted(prefix + n for n in expected), "unexpected member list " + prefix)
    for n, pin in expected.items():
        require(sha(archive.read(prefix + n)) == pin, "changed member " + prefix + n)


def dependency_set(inventory, target, main, sdk):
    components = inventory["go"]["components"]
    if main.startswith("fons.dev/fons/tools/"):
        names = ["golang.org/x/sys"]
    else:
        names = inventory["go"]["profiles"][target + "/default"]["components"]
    expected = {n: (components[n]["version"], components[n]["sum"])
                for n in names if "sum" in components[n]}
    if sdk:
        expected["fons.dev/fons"] = sdk
    return expected


def check_info(info, target, main, expected, cgo):
    require(info["GoVersion"] == "go1.26.0" and info["Path"] == main
            and info["Main"] == {"Path": main.split("/cmd/")[0], "Version": "(devel)"}, "wrong program")
    settings = {v["Key"]: v["Value"] for v in info["Settings"]}
    require(len(settings) == len(info["Settings"]) and settings["GOOS"] == target and settings["GOARCH"] == "amd64"
            and settings["GOAMD64"] == "v1" and settings["CGO_ENABLED"] == cgo and settings["-trimpath"] == "true",
            "wrong build settings")
    deps = info["Deps"]
    require(all(set(d) == {"Path", "Version", "Sum"} for d in deps)
            and len(deps) == len(expected)
            and {d["Path"]: (d["Version"], d["Sum"]) for d in deps} == expected, "unreviewed linked module")


def verify_proxy(proxy, inventory, candidate, required):
    # All three file types are pinned by the offline installer. Resolve
    # case escapes using the module names in the reviewed pilot checksums.
    checks = {}
    for row in (ROOT / "pilots/releasebook/go.sum").read_text("utf-8").splitlines():
        name, version, checksum = row.split()
        if name == "fons.dev/fons":
            entry = candidate
        else:
            entry = inventory["go"]["components"].get(name)
        if entry and version == entry["version"]:
            require(entry["sum"] == checksum, "pilot dependency drift " + name)
            escaped = "".join("!" + c.lower() if c.isupper() else c for c in name)
            checks[escaped + "/@v/" + version] = name
    actual = {p.removesuffix(".zip") for p in proxy if p.endswith(".zip")}
    require({p + ext for p in actual for ext in (".info", ".mod", ".zip")} == set(proxy)
            and actual <= checks.keys() and {checks[p]: p.split("/@v/")[1] for p in actual} == required
            and proxy["fons.dev/fons/@v/" + candidate["version"] + ".zip"]
            == candidate["zip_sha256"], "unreviewed offline modules")
    return sorted(checks[p] for p in actual)


def audit(pair, packages, regenerated, reference):
    """Both archive sets and the independent dependency audit are required."""
    inventory, policy, proxy = read(INVENTORY), read(FREEZE), read(PROXY)
    wanted = notices(inventory)
    require(not regenerated.is_symlink() and all(p.is_file() and not p.is_symlink() for p in regenerated.iterdir())
            and {p.name: sha(p.read_bytes()) for p in regenerated.iterdir()} == wanted, "notice regeneration")
    sdk = policy["candidate"]
    pilot = parse(subprocess.check_output(["go", "mod", "edit", "-json"],
                                          cwd=ROOT / "pilots/releasebook", timeout=30))
    require(not pilot.get("Replace") and not pilot.get("Exclude"), "pilot module override")
    required = {item["Path"]: item["Version"] for item in pilot["Require"]}
    offered = verify_proxy(proxy, inventory, sdk, required)
    require({p.name for p in packages.iterdir()} == {"linux", "windows"}, "unexpected kit target")
    files, sizes, binaries, sets = {}, {}, {}, []
    with tempfile.TemporaryDirectory(prefix="metadata-") as folder:
        binary = Path(folder) / "program"
        for target in ("linux", "windows"):
            host = "debian" if target == "linux" else "windows"
            source = retained("apps", KITS, host)
            candidate = source["candidate"]
            RC["check_kit"](packages / target, candidate, reference)
            preview = retained("preview", policy["preview_index_sha256"], target)
            old = retained("review", REVIEW, host)["checks"]["sparse_sum"]
            suffix = ".exe" if target == "windows" else ""

            def inspect(label, data, main, cgo="0", module=None):
                binary.write_bytes(data)
                info = parse(subprocess.check_output(["go", "version", "-m", "-json", binary], timeout=30))
                expected = dependency_set(inventory, target, main, module)
                check_info(info, target, main, expected, cgo)
                binaries[target + "/" + label] = dict(sha256=sha(data), package=main, modules=sorted(expected))

            name = PAIR[target]
            RC["pinned"](pair / name, preview["sha256"], preview["bytes"])
            files[name], sizes[name] = preview["sha256"], preview["bytes"]
            with zipfile.ZipFile(pair / name) as z:
                check_members(z, "notices/", wanted)
                sets.append(name)
                inspect("default", z.read("bin/fons" + suffix), "fons.dev/fons/cmd/fons", "1")
                inspect("notebook", z.read("bin/notebook" + suffix), "example.net/notebook", "1",
                        (policy["historical"]["version"], old))
            for kind, entry in candidate["products"].items():
                name = entry["file"]
                files[name], sizes[name] = entry["sha256"], entry["bytes"]
                with zipfile.ZipFile(packages / target / name) as z:
                    check_members(z, "share/notices/", wanted)
                    sets.append(name)
                    for tool in (("fons", "fons-install") if kind == "developer" else ("fons-install",)):
                        inspect(kind + "/" + tool, z.read("bin/" + tool + suffix), "fons.dev/fons/tools/cmd/" + tool)
                    if kind == "developer":
                        check_members(z, "share/proxy/", proxy)
                    else:
                        for app in candidate["applications"]:
                            with zipfile.ZipFile(io.BytesIO(z.read("applications/" + app))) as inner:
                                check_members(inner, "notices/", wanted)
                                sets.append(app)
                                program = inner.read("app" + suffix)
                                if app == "releasebook-r1-" + target + "-amd64.zip":
                                    require(sha(program) == PROGRAMS[target], "original pilot pin")
                                inspect(app, program, "example.org/fons/releasebook",
                                        module=(sdk["version"], sdk["sum"]))
    require(len(files) == 6 and len(binaries) == 14 and len(set(sets)) == len(sets) == 10, "incomplete audit")
    return dict(sha256=files, bytes=sizes, programs=binaries, notice_sets=sorted(sets), texts=len(wanted)-1,
                inventory_sha256=wanted["index.json"], proxy_sha256=sha(PROXY.read_bytes()),
                proxy_modules=offered, go_components=len(inventory["go"]["components"]),
                npm_components=len(inventory["npm"]["components"]), distribution_authorized=False)
