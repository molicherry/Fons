"""Check consumer evidence, joining it to the unchanged native A case reports."""

import argparse
from datetime import datetime, timezone
import hashlib
import json
from pathlib import Path
import re

from notebook_build import APP, MODULE, PUBLIC, ROOT, digest, git, require
from notebook_checks import summary

PREVIOUS = "4eb31799c42c0c9d3fee3567f5981db8b0cddfc5"
BASELINE = dict(bytes=8122633, packages=151,
                sha256="dc90f4729e632f45e421aeaa328da3bb80480eb7797e3cec66daa2456014000f",
                packages_sha256="286717e825ed3c61b9a44cab61f72b85f1b7c68a2feb958d2884512a69ad232b")
FIELDS = {"E01": ["builds", "upgrade"], "E02": ["workload", "tests.pressure", "samples"],
          "E03": ["upgrade", "workload.final"], "E04": ["tests.race.TestIndependentIngress", "presentation"],
          "E05": ["peers", "tests.race.TestIndependentHosts"], "E06": ["presentation", "peers"],
          "E07": ["default", "builds.22.profiles", "idle"], "E08": ["builds", "upgrade", "presentation"]}


def cases():
    def mapping(lang):
        result = {}
        for row in (ROOT / ("docs/acceptance-spec" + lang + ".md")).read_text().splitlines():
            if re.match(r"^\| E0[1-8] ", row):
                k = row.split()[1]
                require(k not in result, "duplicate application row")
                result[k] = re.findall(r"A\d\d-\d\d", row.split("|")[2])
        return result
    shared = mapping("")
    require(mapping(".zh-CN") == shared and shared.keys() == FIELDS.keys() and all(shared.values()), "A case mapping")
    return {k: dict(reuse=v, evidence=FIELDS[k]) for k, v in shared.items()}


def sha(data):
    return hashlib.sha256(data).hexdigest()


def hexadecimal(value, n=64):
    return bool(re.fullmatch("[0-9a-f]{" + str(n) + "}", value))


def inspect_builds(builds, head):
    require(set(builds) == {"11", "12", "21", "22"} and builds["12"]["startup"] == "reopened" and
            builds["21"]["startup"] == "UNSUPPORTED_VERSION", "compatibility matrix")
    versions = {"1": PREVIOUS, "2": head}
    approved = json.loads((ROOT / "docs/third-party.json").read_bytes())["go"]["components"]
    for key, pair in builds.items():
        app, sdk = (versions[i] for i in key)
        stamp = int(git("show", "-s", "--format=%ct", sdk))
        version = "v0.0.0-" + datetime.fromtimestamp(stamp, timezone.utc).strftime("%Y%m%d%H%M%S") + "-" + sdk[:12]
        require(pair["app"] == app and pair["sdk"]["commit"] == sdk and pair["sdk"]["version"] == version and
                hexadecimal(pair["sdk"]["zip_sha256"]) and pair["sdk"] == builds["1"+key[1]]["sdk"], "pair pins")
        raw = git("show", app + ":examples/notebook/go.sum")
        sums = pair["sdk_checksums"]
        mod = git("show", app + ":examples/notebook/go.mod").decode()
        locked = mod.removesuffix("\nreplace " + MODULE + " => ../..\n").replace(
            "require " + MODULE + " v0.0.0\n", "require " + MODULE + " " + version + "\n")
        require(pair["source_lock"] == sha(raw) and len(sums) == 2 and sums == builds["1"+key[1]]["sdk_checksums"]
                and all(s.startswith(MODULE + " " + version + suffix + " h1:") for s, suffix in zip(sums, ("", "/go.mod")))
                and pair["locks"] == {"go.mod": sha(locked.encode()),
                                     "go.sum": sha(("\n".join(sums)+"\n").encode() + raw)}, "module locks")
        require(set(pair["profiles"]) == ({"headless", "web"} if key == "22" else {"headless"}), "unexpected build")
        for name, profile in pair["profiles"].items():
            packages = profile["packages"]
            linked = profile["linked"]
            require("modernc.org/sqlite" in linked and all(
                n in approved and linked[n] == {k: approved[n][k] for k in ("version", "sum")} for n in linked),
                "unreviewed dependency")
            require(all(any(pkg == name or pkg.startswith(name + "/") for name in linked) for pkg in packages
                        if "." in pkg.split("/")[0] and not pkg.startswith(MODULE + "/") and pkg != APP),
                    "unaccounted module")
            optional = ("github.com/jackc/", "github.com/redis/", "github.com/tetratelabs/",
                        MODULE + "/examples/", MODULE + "/internal/storage/postgres",
                        MODULE + "/internal/storage/redis", MODULE + "/internal/workspace",
                        MODULE + "/internal/plugin/wasm")
            require(packages == sorted(set(packages)) and len(packages) == profile["dependencies"] and
                    profile["deps_sha256"] == sha(("\n".join(packages) + "\n").encode()) and
                    not any(s.startswith(optional) for s in packages) and PUBLIC <= set(packages) and APP in packages,
                    "optional dependency")
            require({s for s in profile["imports"] if "." in s.split("/")[0]} == PUBLIC
                    and {"journal.go", "main.go", "notebook_test.go", "load_test.go"} <= set(profile["sources"]),
                    "application imports")
            for dep in ("net/http", MODULE + "/internal/modules/webapi", MODULE + "/internal/plugin/react"):
                require((dep in packages) == (name == "web"), "composition " + dep)
            require(hexadecimal(profile["sha256"]) and 0 < profile["bytes"] <= (18 if name == "web" else 12)*2**20,
                    "application size")


def review(report, head):
    r = report
    require(r["verdict"] == "passed" and r["schema"] == "fons.independent/v1" and r["platform"] == "linux/amd64"
            and r["go"] == "go version go1.26.0 linux/amd64" and r["gomaxprocs"] == 4 and r["commit"] == head
            and r["module"] == APP and hexadecimal(head, 40) and head != PREVIOUS and r["cases"] == cases()
            and r["started"] < r["ended"] and r["default"] == BASELINE, "independent inputs")
    inspect_builds(r["builds"], head)
    tests = r["tests"]
    expected = {"TestIndependent"+name: 3 for name in ("Hosts", "Batch", "Pressure", "Ingress")}
    pressure = tests["pressure"]
    require(tests["race"] == expected and tests["measured"] == sorted([*expected, "TestIndependentLoad"])
            and tests["vet"] == ["headless", "web"] and 0 <= pressure["rejection_us"] < 1_000_000
            and (pressure["held"], pressure["rejected"], pressure["resumed"]) == (32, 1, 1), "independent tests")
    w = r["workload"]
    require(w["groups"] == summary(r["samples"]) and
            w["source_sha256"] == sha(json.dumps(r["samples"], separators=(",", ":")).encode()) and
            w["final"] == dict(rows=5904, receipts=1872, reads=432, errors=0, reconciled=True,
                               fixture_counts=dict(access=[1, 1], batch=[3, 2], left=[1, 1], right=[1, 1],
                                                   pressure=[33, 33])), "application load")
    change = r["upgrade"]
    for field, key in (("before_pin", "11"), ("after_pin", "22")):
        require(change[field] == "sha256:" + r["builds"][key]["profiles"]["headless"]["sha256"], "program pin")
    require(change["rejected"] == {k: "UNSUPPORTED_VERSION" for k in ("pin", "schema", "window", "contract", "binding")}
            and change["before_pin"] != change["after_pin"] and hexadecimal(change["preserved_copy_sha256"])
            and change["index"] == "notebook_latest" and change["migrated_bytes"] == [6, 7]
            and change["schema"] == [1, 2, 1] and change["records"] == [4, 4, 2, 4] and change["deleted"] == 2
            and change["original_receipts"] == 4 and change["retained_receipts"] == 5
            and change["retry_window_ms"] == 3600000 and all(change[k] is True for k in (
                "catalog_unchanged", "resumed", "atomic_selection_cut", "rollback", "old_binary_refused",
                "replay_after_trim")), "upgrade and rollback")
    require(r["peers"] == dict(processes=2, separate_windows=True, credentials_rejected=3, independent_epochs=True,
                              confirmed_replay=True, interrupted_revisions=[1], peer_revisions=[1, 2]), "isolation")
    web = r["presentation"]
    a = web["artifacts"]
    require(set(a) == {"runtime", "editor", "next", "invalid"} and len(set(a.values())) == 4
            and all(re.fullmatch(r"sha256:[a-f0-9]{64}", p) for p in a.values()) and web["writes"] == web["receipts"] == 4
            and web["versions"] == ["1.0.0", "1.1.0"] and web["rejected_react"] == "18.3.1"
            and all(web[k] is True for k in ("restart", "unchanged_selection", "binding_conflict"))
            and web["denied_peer_sessions"] == 2 and web["refused_bindings"] == ["missing", "drift"]
            and len(web["clients"]) == 2, "editor transition")
    for i, c in enumerate(web["clients"]):
        require(c["chromium"] and c["binding"] == {"workspace.editor": str(i+1)}
                and (c["cli"], c["react"]) == (2*i+1, 2*i+2) and c["received_by_cli"] is True
                and c["equal_receipt"] is True and c["reader"] == "FORBIDDEN" and c["revoked_status"] == 401,
                "shared API")
    quiet = r["idle"]
    require([s["profile"] for s in quiet] == ["headless", "web", "web", "headless", "headless", "web"]
            and len({s["database_handles"] for s in quiet}) == len({s["goroutines_at_ready"] for s in quiet}) == 1,
            "idle pair order and resources")
    for s in quiet:
        p = s["peaks"]
        require(s["count"] == 11 and 5 <= s["seconds"] < 6 and 0 <= s["cpu_ms"] <= 150
                and s["sockets"] == s["write_bytes"] == 0 and 0 < s["goroutines_at_ready"] <= 14
                and 0 < s["database_handles"] <= p["handles"] <= 24 and 0 < p["threads"] <= 32
                and 0 < p["rss_kib"] <= 40960 and "book.db" in s["files"]
                and set(s["files"]) <= {"book.db", "book.db-wal", "book.db-shm", "book.db.lock"}, "idle profile")


def native(r, path):
    """Reference the A observations. Preserve each native runner's own verdict."""
    paths = {}
    for k in ("f1", "f2a", "processors", "f2", "f3"):
        p = path / (k + ".json")
        file = "run.json" if k in ("f1", "f2a") else "report.json"
        paths[k] = p if p.exists() else path / k / file
    data = {k: json.loads(p.read_bytes()) for k, p in paths.items()}
    require(all(d["verdict"] == "passed" and d.get("commit", d.get("base_commit")) == r["commit"]
                for d in data.values()), "native report versions")
    require(data["processors"]["f2a_sha256"] == digest(paths["f2a"]) and data["f3"]["f2_sha256"] == digest(paths["f2"])
            and data["f3"]["mode"] == "standard" and data["f3"]["system"] == "linux"
            and data["processors"]["mode"] == "short" and data["f2"]["system"] == "linux"
            and data["f2a"]["binaries"]["default"] == data["processors"]["binaries"]["default"] == r["default"],
            "native links")
    a = r["presentation"]["artifacts"]
    require(a["editor"] == data["f2"]["artifacts"]["examples/web/editor"] and a["runtime"] == data["f2"]["artifacts"]["web"],
            "A08 artifact mismatch")
    return {k: digest(p) for k, p in paths.items()}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--report", type=Path, required=True)
    parser.add_argument("--native", type=Path, required=True)
    args = parser.parse_args()
    r = json.loads(args.report.read_bytes())
    review(r, r["commit"])
    print(json.dumps(dict(commit=r["commit"], reports=native(r, args.native),
                          consumer=digest(args.report), checked=sorted(r["cases"])), indent=2))


if __name__ == "__main__":
    main()
