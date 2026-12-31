"""Check consumer evidence, joining it to the unchanged native A case reports."""

import argparse
import base64
from datetime import datetime, timezone
from functools import lru_cache
import hashlib
import io
import json
from pathlib import Path
import re
import zipfile

from notebook_build import APP, MODULE, PUBLIC, ROOT, archive_bytes, digest, git, require
from notebook_checks import idle_facts, summary

PREVIOUS = "4eb31799c42c0c9d3fee3567f5981db8b0cddfc5"
SECOND = "fb0f0cd04a5cb40487ca2fe545e236ee9f498100"
THIRD = "68dabfc12f7382daa72334c3b805b9c1ee97c842"
LATEST = "42"
BASELINE = dict(bytes=8122633, packages=151,
                sha256="dc90f4729e632f45e421aeaa328da3bb80480eb7797e3cec66daa2456014000f",
                packages_sha256="286717e825ed3c61b9a44cab61f72b85f1b7c68a2feb958d2884512a69ad232b")
FIELDS = {"E01": ["builds", "upgrade"], "E02": ["workload", "tests.pressure", "samples"],
          "E03": ["upgrade", "workload.final"], "E04": ["tests.race.TestIndependentIngress", "presentation"],
          "E05": ["peers", "tests.race.TestIndependentHosts"], "E06": ["presentation", "peers"],
          "E07": ["default", "builds." + LATEST + ".profiles", "idle"], "E08": ["builds", "upgrade", "presentation"]}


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


@lru_cache(maxsize=3)
def export_identity(commit, version):
    """Reconstruct the export from Git and compute Go's h1 file-list checksums."""
    def h1(entries):
        rows = "".join(sha(content) + "  " + path + "\n" for path, content in sorted(entries))
        return "h1:" + base64.b64encode(hashlib.sha256(rows.encode()).digest()).decode()

    raw = archive_bytes(commit, version)
    with zipfile.ZipFile(io.BytesIO(raw)) as z:
        full = h1((p, z.read(p)) for p in z.namelist())
    mod = h1([("go.mod", git("show", commit + ":go.mod"))])
    return sha(raw), (MODULE + " " + version + " " + full, MODULE + " " + version + "/go.mod " + mod)


@lru_cache(maxsize=2)
def second_preview(head):
    # The sparse module includes internal sources, even those a particular
    # consumer never links. Reuse the release pin only for an identical
    # export. The common prefix here is never installed in the module cache.
    prefix = "v0.0.0"
    return SECOND if archive_bytes(head, prefix) == archive_bytes(SECOND, prefix) else head


def pairs(head):
    apps = (PREVIOUS, SECOND, THIRD, head)
    sdks = (PREVIOUS, second_preview(head))
    matrix = {f"{i}{j}": (app, sdk) for i, app in enumerate(apps, 1)
              for j, sdk in enumerate(sdks, 1)}
    # Application 3 rebuilt with today's SDK is a different executable.
    # Only the archived SDK can reproduce the deployed pair for E08.
    matrix["3p"] = (THIRD, THIRD)
    return matrix


def inspect_builds(builds, head):
    versions = pairs(head)
    require(set(builds) == set(versions) and builds["12"]["startup"] == "reopened" and
            all(builds[k]["startup"] == "UNSUPPORTED_VERSION" for k in ("21", "31", "41")), "compatibility matrix")
    for key, pair in builds.items():
        if key == "3p":
            archived = ROOT / "docs/evidence/f3/amd64-attached-20261227/linux/application.json"
            require(digest(archived) == "91009fe9ff3a6cdb181b79028c0be63148a188ea82c2e45940f59ef6f55942eb",
                    "wrong application 3 reference")
            deployed = json.loads(archived.read_bytes())["builds"]["32"]
            del deployed["profiles"]["web"]
            require(pair == deployed, "previously measured application 3 changed")
            continue
        app, sdk = versions[key]
        stamp = int(git("show", "-s", "--format=%ct", sdk))
        version = "v0.0.0-" + datetime.fromtimestamp(stamp, timezone.utc).strftime("%Y%m%d%H%M%S") + "-" + sdk[:12]
        expected_zip, expected_sums = export_identity(sdk, version)
        if key == LATEST:
            require(export_identity(head, version) == (expected_zip, expected_sums), "SDK export drift")
        require(pair["app"] == app and pair["sdk"]["commit"] == sdk and pair["sdk"]["version"] == version and
                pair["sdk"]["zip_sha256"] == expected_zip and pair["sdk"] == builds["1"+key[1]]["sdk"], "pair pins")
        raw = git("show", app + ":examples/notebook/go.sum")
        sums = pair["sdk_checksums"]
        mod = git("show", app + ":examples/notebook/go.mod").decode()
        locked = mod.removesuffix("\nreplace " + MODULE + " => ../..\n").replace(
            "require " + MODULE + " v0.0.0\n", "require " + MODULE + " " + version + "\n")
        require(pair["source_lock"] == sha(raw) and tuple(sums) == expected_sums
                and pair["locks"] == {"go.mod": sha(locked.encode()),
                                     "go.sum": sha(("\n".join(sums)+"\n").encode() + raw)}, "module locks")
        require(set(pair["profiles"]) == ({"headless", "web"} if key == LATEST else {"headless"}), "unexpected build")
        inspect_profiles(pair["profiles"])


def inspect_profiles(profiles):
    approved = json.loads((ROOT / "docs/third-party.json").read_bytes())["go"]["components"]
    for name, profile in profiles.items():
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


def inspect_load(r):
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
                               fixture_counts=dict(access=[1, 1], batch=[4, 2], left=[1, 1], right=[1, 1],
                                                   pressure=[33, 33])), "application load")


def inspect_peers(r):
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


def review(report, head):
    r = report
    require(r["verdict"] == "passed" and r["schema"] == "fons.independent/v3" and r["platform"] == "linux/amd64"
            and r["go"] == "go version go1.26.0 linux/amd64" and r["gomaxprocs"] == 4 and r["commit"] == head
            and r["module"] == APP and hexadecimal(head, 40) and head not in (PREVIOUS, SECOND) and r["cases"] == cases()
            and r["started"] < r["ended"] and r["default"] == BASELINE, "independent inputs")
    inspect_builds(r["builds"], head)
    inspect_load(r)
    change = r["upgrade"]
    pins = {i: "sha256:" + r["builds"][key]["profiles"]["headless"]["sha256"]
            for i, key in enumerate(("11", "22", "3p", LATEST), 1)}
    require(len(set(pins.values())) == 4 and change["before_pin"] == pins[1] and change["after_pin"] == pins[4],
            "program pin")
    require(change["rejected"] == {k: "UNSUPPORTED_VERSION" for k in (
                "pin", "schema", "window", "contract", "binding", "jump", "same_revision", "skip_third")}
            and change["migrated_bytes"] == [6, 7] and change["deleted"] == 2 and change["original_receipts"] == 4
            and change["retained_receipts"] == 5 and change["retry_window_ms"] == 3600000
            and change["catalog_unchanged"] is True and change["replay_after_trim"] == 4, "upgrade and retention")
    for rev, row in zip((2, 3, 4), change["upgrades"], strict=True):
        migration = None
        if rev in (2, 3):
            name = "searchable" if rev == 2 else "compact"
            journal = git("show", r["builds"][str(rev)+"2"]["app"] + ":examples/notebook/journal.go").decode()
            script, = re.findall(r"const " + name + r" = `([^`]+)`", journal)
            migration = sha(script.encode())
        lookup = dict(index="primary" if rev >= 3 else "notebook_latest",
                      keys=["item", "revision"] + (["body"] if rev == 2 else []), sorted_in_index=True)
        require(row == dict(revision=rev, program=pins[rev], migration=migration, lookup=lookup,
                            receipts=4, atomic_selection_cut=True, resumed=True, old_binary_refused=True,
                            old_usable_after_cut=rev == 4),
                "upgrade and selection")
    snapshots = set()
    for rev, row in zip((3, 2, 1), change["rollbacks"], strict=True):
        snapshot = row["preserved_copy_sha256"]
        require(row["revision"] == rev and row["program"] == pins[rev] and row["replayed"] == 4
                and hexadecimal(snapshot) and snapshot not in snapshots, "rollback pin")
        snapshots.add(snapshot)
    inspect_peers(r)
    quiet = r["idle"]
    require([s["profile"] for s in quiet] == ["headless", "web", "web", "headless", "headless", "web"]
            and len({s["database_handles"] for s in quiet}) == len({s["goroutines_at_eof"] for s in quiet}) == 1,
            "idle pair order and resources")
    for s in quiet:
        facts = idle_facts(s["samples"], s["hz"])
        require(all(s[k] == v for k, v in facts.items()) and 5 <= s["seconds"] < 6
                and s["goroutines_at_eof"] == 2 and 2 <= s["goroutines_at_ready"] <= 14 and "book.db" in s["files"]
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


def joined(app, folder):
    """Resolve only reviewed references from the checkout. Never run test names from an archive."""
    import combined_race
    path = folder / "diagnostics/linux-combined-race.json"
    race = json.loads(path.read_bytes())
    pins = combined_race.inputs(folder/"linux/f2.json", folder/"linux/f3.json")
    require(all(race[k] == v for k, v in pins.items()), "race binaries or parents")
    require(race["commit"] == app["commit"] and race["race"] is True and race["go"] == app["go"]
            and race["exit_code"] == 0 and not race["failed"] and not race["skipped"]
            and race["excluded"] == combined_race.SEPARATE and race["tags"] == combined_race.TAGS
            and hexadecimal(race["test_log_sha256"]), "combined race run")
    references = json.loads((ROOT / "tests/f3/notebook_reuse.json").read_bytes())
    mapping = app["cases"]
    require(set(references) == {case for item in mapping.values() for case in item["reuse"]}, "A case union")
    reports, links = {}, {}
    for case, source in references.items():
        uses = sorted(k for k, item in mapping.items() if case in item["reuse"])
        facts = dict(consumers=uses, passed_race_tests=[], fields=[])
        require(source["fields"] and (source["tests"] or case == "A04-03" and source["scope"]), case)
        for name in source["tests"]:
            hits = [v for v in race["passed"] if v.endswith("/" + name)]
            require(len(hits) == 1, "missing or ambiguous race test " + name)
            facts["passed_race_tests"].append(hits[0])
        for ref in source["fields"]:
            document, *keys = ref.split(".")
            name = document + ".json"
            if name not in reports:
                r = json.loads((folder / name).read_bytes())
                require(r.get("commit", r.get("base_commit")) == app["commit"] and r["verdict"] == "passed",
                        "different native source")
                reports[name] = r
            row = reports[name]
            for k in keys:
                require(isinstance(row, dict) and k in row, "missing field " + ref)
                row = row[k]
            require(row is not None and row != [] and row != {}, "empty observation " + ref)
            facts["fields"].append(dict(file=name, field=".".join(keys)))
        if "scope" in source:
            facts["scope"] = source["scope"]
        links[case] = facts
    return dict(schema="fons.application-reuse/v1", commit=app["commit"], consumer="linux/application.json",
                consumer_sha256=digest(folder/"linux/application.json"), race="diagnostics/linux-combined-race.json",
                race_sha256=digest(path), cases=links)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--report", type=Path, required=True)
    parser.add_argument("--native", type=Path, required=True)
    parser.add_argument("--joined", action="store_true", help="print A references from a full archive's linux folder")
    args = parser.parse_args()
    r = json.loads(args.report.read_bytes())
    review(r, r["commit"])
    if args.joined:
        require(args.report.resolve() == (args.native / "application.json").resolve() and
                args.native.name == "linux", "use the archive's Linux application report")
        native(r, args.native)
        print(json.dumps(joined(r, args.native.parent), indent=2))
        return
    print(json.dumps(dict(commit=r["commit"], reports=native(r, args.native),
                          consumer=digest(args.report), checked=sorted(r["cases"])), indent=2))


if __name__ == "__main__":
    main()
