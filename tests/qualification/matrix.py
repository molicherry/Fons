"""Match exact native builds, userspaces and service profiles without combining their claims."""

from datetime import datetime
import re

import delivery
import libc
import notebook
from notebook_build import ROOT, digest, require
import preview


def same(left, right):
    # Keep booleans distinct from numbers and require exactly the reviewed members.
    return delivery.encode(left) == delivery.encode(right)


def digest_ok(value):
    return isinstance(value, str) and re.fullmatch("[0-9a-f]{64}", value) is not None


def native(name, facts, system, sdk, policy, app, index, plugins, default):
    target = system["target"]
    require(target in ("linux/amd64", "windows/amd64") and same(facts["system"], system)
            and facts["schema"] == "fons.native-freeze/v1" and facts["verdict"] == "passed"
            and facts["public_release"] is False and facts["go"] == "go version go1.26.0 " + target
            and facts["python"].startswith("3.12.") and facts["tooling"] == index["tooling"]
            and facts["policy_sha256"] == index["policies"]["freeze.json"]
            and same(facts["candidate"], sdk["candidate"]) and same(facts["plugins"], plugins),
            "native toolchain or scope " + name)
    start, end = (datetime.fromisoformat(facts[k + "_at"]) for k in ("started", "finished"))
    require(start.tzinfo and end.tzinfo and start < end, "native timing")
    if name != "debian":
        require(same(facts["ci"], {k: index["ci"][k] for k in ("run", "attempt")}), "job provenance")
    else:
        require("ci" not in facts, "local claims CI")
    if target == "windows/amd64":
        fmt = {"format": "PE32+ x86-64"}
        require(name == "windows" and system["kernel"] == "10.0.20348" and system["product_type"] == 3
                and system["filesystem"] == "NTFS", "unqualified Windows server")
    else:
        fmt = dict(format="ELF64 x86-64", interpreter="/lib64/ld-linux-x86-64.so.2",
                   needed=["libc.so.6"], glibc=policy["linux_libc_symbols"])
        require(name in ("ubuntu", "debian") and system["os"] == name, "unqualified Linux host")
    require(same(facts["binary"], fmt), "executable format")
    checks = facts["checks"]
    builds = checks["programs"]
    require(set(builds) == {"sparse", "full", "candidate", "successor", "web"}
            and all(digest_ok(v) for v in builds.values()) and len(set(builds.values())) == 5,
            "program identity")
    cli = facts["default"]
    require(digest_ok(cli["sha256"]) and same(dict(cli, sha256=default["sha256"]), default),
            "default CLI graph or size")
    match = cli == default and builds["sparse"] == app["headless"]
    require(facts["preview_bytes_match"] is match and match == (name in policy["zip_matches"]),
            "source and package scopes differ")
    tests = notebook.NAMES + ["TestProtocolAdmission"]
    require(checks["tests"] == {"headless": sorted(tests), "web": sorted(tests + ["TestWebProtocolAdmission"])}
            and checks["api_sha256"] == sdk["baseline"]["api_sha256"]
            and checks["rejected_checksums"] == ["full-as-sparse", "sparse-as-full"]
            and checks["fresh_restarts"] == ["previous-1", "historical-4", "candidate-4"]
            and checks["refused_replacements"] == 2
            and same(checks["exercise_only"], dict(revision=5, replays=1, receipts=2, rollback_receipts=1))
            and set(checks["locks"]) == {"go.mod", "go.sum"} and all(digest_ok(h) for h in checks["locks"].values()),
            "client checks or preserved copy")
    return dict(profile="go-client", **system, sdk=sdk["candidate"]["version"], sqlite=policy["common"]["sqlite"],
                default_sha256=cli["sha256"], notebook_sha256=builds["candidate"])


def workspace(name, row, inventory, common):
    folder = preview.EVIDENCE / name
    f1, a, p, b, c = (preview.read(folder / (s + ".json")) for s in ("f1", "f2a", "processors", "f2", "f3"))
    target = name + "/amd64"
    require(row["target"] == target and f1["verdict"] == "passed" and f1["base_commit"] == preview.SOURCE
            and f1["dirty"] is False and f1["platform_status"][name + "_amd64"] == "passed"
            and f1["environment"]["kernel"] == row["kernel"]
            and all(r["commit"] == preview.SOURCE and r["go"] == "go version go1.26.0 " + target
                    and r["verdict"] == "passed" for r in (a, p, b, c)), "unmeasured system")
    require(p["f2a_sha256"] == digest(folder / "f2a.json") and c["f2_sha256"] == digest(folder / "f2.json")
            and c["budget_sha256"] == digest(ROOT / "tests/f3/budget.json")
            and set(c["dependency_locks"]) == set(inventory["locks"]) - {"examples/processors/go.mod", "tests/f2/web-v1.json"}
            and all(inventory["locks"][k] == h for k, h in c["dependency_locks"].items())
            and b["binaries"]["default"] == c["binaries"]["default"]
            and set(p["profiles"]) == {"builtin", "single", "pipeline"}
            and a["recovery"]["old_host_rollback"] is True and a["recovery"]["switched_after_restore"] is True,
            "native recovery, baseline or dependency locks")
    services = c["services"]
    require(b["services"] == services and services["sqlite"] == common["sqlite"]
            and services["postgres"].split()[0] == row["postgres"] and set(c["lifecycles"]) == {"sqlite", "postgres"}
            and b["node"] == row["node"] and b["npm"] == row["npm"]
            and set(b["browser"]) == {"web", "sqlite", "postgres"}
            and all(br["chromium"] == row["chromium"] for br in b["browser"].values()), "service versions")
    stop = c["shutdown"]
    if name == "windows":
        require("redis" not in row and "redis" not in services and stop["controller"] == row["stop"] == "SCM"
                and stop["passed"] is True and stop["lock_released"] is True and stop["other_account_denied"] is True
                and same(p["data_volume"], dict(filesystem="NTFS", runner=True, system=False)), "Windows service scope")
    else:
        require(services["redis"].startswith("Redis server v=" + row["redis"] + " ") and
                stop["signal"] == row["stop"] == "SIGTERM" and stop["revision_after_replay"] == "2", "Linux scope")
    return dict(profile="workspace", **row, sqlite=common["sqlite"], source=preview.SOURCE,
                processor="processor/v1", web="1.0.0", gomaxprocs=c["gomaxprocs"])


def userspaces(report, package, linux):
    require(report["schema"] == "fons.libc-probe/v1" and report["verdict"] == "passed"
            and report["package_sha256"] == package["sha256"] == libc.LINUX
            and report["builds"] == {k: package["builds"][k] for k in ("default", "headless")}
            and report["systems"].keys() == libc.IMAGES.keys(), "userspace package")
    result = {}
    for os_name, (version, glibc, image) in libc.IMAGES.items():
        outcome = "loader-refused" if os_name == "debian" else "ran"
        observed = report["systems"][os_name]
        require(same(observed, dict(image="docker.io/library/" + os_name + "@sha256:" + image, glibc=glibc,
                                    version=version, kernel=linux["kernel"], outcome=outcome)), "loader result")
        if outcome == "ran":
            result["userspace-" + os_name] = dict(profile="container-smoke", os=os_name, target="linux/amd64",
                package_sha256=libc.LINUX, **observed)
    return result


def match(rows, claim):
    require(isinstance(claim, dict), "expected a measured profile")
    found = [key for key, row in rows.items() if same(row, claim)]
    require(len(found) == 1, "unqualified or mixed profile")
    return found[0]
