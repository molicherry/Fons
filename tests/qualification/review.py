"""Review the frozen source contract and measured combinations. Never promote or publish."""

import argparse
import io
import json
from pathlib import Path
import runpy
import subprocess
import sys
import zipfile

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[1]
sys.path[:0] = [str(ROOT / "tests/f3"), str(ROOT / "tests/f4")]

import delivery
import matrix
import modules
from notebook_build import digest, git, require
import preview

PRIVATE = runpy.run_path(str(ROOT / "scripts/review-f4.py"))
EVIDENCE = ROOT / "docs/evidence/f4/amd64-review-20261229"
WORKFLOW = ".github/workflows/f4-review.yml"
TOOLS = [WORKFLOW, "scripts/review-f4.py",
         *("tests/qualification/" + name for name in ("native.py", "modules.py", "client.py", "testdata"))]
NATIVE = {"debian", "ubuntu", "windows"}
JOBS = {"ubuntu": "ubuntu-24.04", "windows": "windows-2022"}
POLICIES = {"production.json", "support.json", "freeze.json", "libc.py"}
REPORTS = {name + ".json" for name in NATIVE | {"userspaces"}}
BLOCKERS = ["distribution-license", "module-and-origin-ownership", "supported-public-api-and-deprecation",
            "production-keys-and-revocation", "release-artifacts-and-support-scope",
            "four-target-qualification", "physical-recovery-and-key-restore"]
read = PRIVATE["read_bytes"]
canonical = PRIVATE["canonical"]


def inputs(folder, pin):
    require(not folder.is_symlink() and {f.name for f in folder.iterdir()} == REPORTS | {"index.json"},
            "expected four observations and one index")
    raw = read(folder / "index.json")
    require(delivery.sha(raw) == pin, "untrusted qualification index")
    index = canonical(raw)
    reports = {n: read(folder / n) for n in REPORTS}
    locks = {n: read(HERE / n) for n in POLICIES}
    for key, records in (("reports", reports), ("policies", locks)):
        require({n: delivery.sha(data) for n, data in records.items()} == index[key], "changed " + key)
    rules = {n[:-5]: json.loads(data) for n, data in locks.items() if n.endswith(".json")}
    sdk = rules["freeze"]
    require(index["schema"] == "fons.freeze-evidence/v1" and index["source"] == sdk["candidate"]["commit"]
            and index["preview"] == sdk["preview_index_sha256"], "wrong qualification scope")
    tool = index["tooling"]
    require(len(tool) == 40 and all(ch in "0123456789abcdef" for ch in tool)
            and not git("diff", "--name-only", tool, "--", *TOOLS), "native checker drift")
    subprocess.run(["git", "merge-base", "--is-ancestor", tool, "HEAD"], cwd=ROOT, check=True)
    modules.check_policy(sdk)
    return index, {n[:-5]: canonical(b) for n, b in reports.items()}, rules


def provenance(ci, reports, originals=None):
    def positive(n):
        return type(n) is int and n > 0

    require(ci["repository"] == "molicherry/Fons" and ci["branch"] == "feat/f2a-acceptance"
            and ci["workflow"] == WORKFLOW and ci["conclusion"] == "success" and positive(ci["run"])
            and positive(ci["attempt"]) and set(ci["jobs"]) == set(JOBS), "workflow provenance")
    jobs = ci["jobs"]
    for field in ("artifact_id", "artifact_sha256", "job_id"):
        require(len({j[field] for j in jobs.values()}) == len(JOBS), "duplicate job reference")
    for name, runner in JOBS.items():
        job = jobs[name]
        require(job["runner"] == runner and all(positive(job[k]) for k in ("job_id", "artifact_id", "bytes"))
                and job["bytes"] <= 16384 and matrix.digest_ok(job["artifact_sha256"]), "CI identifiers")
        if originals is None:
            continue
        path = originals / (runner + ".zip")
        raw = read(path, 16384)
        require(len(raw) == job["bytes"] and delivery.sha(raw) == job["artifact_sha256"], "CI archive digest")
        with zipfile.ZipFile(io.BytesIO(raw)) as z:
            require(z.namelist() == ["qualification.json"] and z.infolist()[0].file_size <= 65536
                    and z.read("qualification.json") == delivery.encode(reports[name]), "CI content")


def decisions(rules):
    p = rules["production"]
    require(matrix.same(p, dict(schema="fons.production-policy/v1", candidate_channel="private-amd64",
            authorization="review-only", technical_go_freeze="exact-source-contract", public_go_v1="withheld",
            deferred=["linux/arm64", "windows/arm64"], unresolved=BLOCKERS,
            rehearsal=dict(channel="exercise", roles=["builder", "reviewer"], namespace="fons-release-exercise-v1",
                           lifetime_limit_seconds=86400, transition="next-sequence-only"))), "unapproved publication policy")
    return p


def qualify(index, records, rules, release, app, win):
    p = decisions(rules)
    policy, sdk = rules["support"], rules["freeze"]
    require(policy["schema"] == "fons.measured-platforms/v1" and policy["zip_matches"] == ["debian", "windows"]
            and policy["linux_libc_symbols"] == "2.34" and set(policy["native"]) == NATIVE
            and set(policy["workspace"]) == {"linux", "windows"}
            and matrix.same(policy["common"], dict(go="go1.26.0", goamd64="v1", cgo=1, sqlite="3.54.1")),
            "unsupported platform claim")
    require(release["source"] == preview.SOURCE and release["public_release"] is False
            and release["public_go_freeze"] is False and release["api_sha256"] == sdk["baseline"]["api_sha256"]
            and release["sdk"]["version"] == sdk["historical"]["version"] != sdk["candidate"]["version"]
            and sdk["candidate"]["evidence_bytes"] == 0 and sdk["historical"]["evidence_bytes"] > 0
            and sdk["candidate"]["expanded"] < sdk["historical"]["expanded"]
            and release["sdk"]["zip_sha256"] != sdk["historical"]["zip_sha256"],
            "module and original release separation")
    inventory = preview.read(ROOT / "docs/third-party.json")
    require(all(digest(ROOT / name) == pin for name, pin in inventory["locks"].items()), "third-party locks")
    sparse = app["builds"]["42"]["sdk_checksums"][0].split()[-1]
    require(len({sparse, sdk["candidate"]["sum"], sdk["historical"]["sum"]}) == 3, "module sum collision")
    rows = {}
    for name, system in policy["native"].items():
        fact = records[name]
        default = (win if name == "windows" else app)["default"]
        package = release["packages"][system["target"]]
        rows["client-" + name] = matrix.native(name, fact, system, sdk, policy, package["builds"], index,
                                                release["plugin_profiles"], default)
        require(fact["checks"]["sparse_sum"] == sparse and
                fact["checks"]["locks"] == records["debian"]["checks"]["locks"], "different client lock")
        if name in policy["zip_matches"]:
            rows["package-" + name] = dict(profile="private-headless", **system, package_sha256=package["sha256"],
                                           sqlite=policy["common"]["sqlite"])
    rows.update(matrix.userspaces(records["userspaces"], release["packages"]["linux/amd64"],
                                  policy["native"]["debian"]))
    for name, workspace in policy["workspace"].items():
        rows["workspace-" + name] = matrix.workspace(name, workspace, inventory, policy["common"])
    return dict(schema="fons.qualification/v1", sdk=dict(decision=p["technical_go_freeze"],
                public_v1=p["public_go_v1"], candidate=sdk["candidate"], baseline=sdk["baseline"],
                independent_locks=records["debian"]["checks"]["locks"]),
                private_manifest_sha256=delivery.sha(delivery.encode(release)), inventory_sha256=release["inventory_sha256"],
                native_ci=index["ci"]["run"], platforms=rows, deferred=p["deferred"], public_release=False,
                blockers=p["unresolved"], technical_review="passed")


def review(pin, originals=None, folder=None):
    index, reports, rules = inputs(EVIDENCE, pin)
    provenance(index["ci"], reports, originals)
    ix, evidence = PRIVATE["evidence"](PRIVATE["EVIDENCE"], index["preview"])
    app, win = preview.inputs()
    plugins = PRIVATE["check_reports"](ix, evidence, app, win)
    release = PRIVATE["manifest"](ix, evidence, plugins, index["preview"])
    if folder:
        PRIVATE["verify"](folder, evidence, release)
    result = qualify(index, reports, rules, release, app, win)
    result.update(index_sha256=pin, packages_checked=folder is not None, original_ci_archives_checked=originals is not None)
    return result


def new_output(path, *protected):
    resolved = path.resolve()
    require(not path.exists() and not path.is_symlink() and path.parent.is_dir() and
            not resolved.is_relative_to(ROOT) and
            all(base is None or not resolved.is_relative_to(base.resolve()) for base in protected),
            "new file outside the checkout and reviewed directories required")


def read_claim(path):
    def members(items):
        result = dict(items)
        require(len(result) == len(items), "duplicate profile field")
        return result

    return json.loads(read(path), object_pairs_hook=members)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--index-sha256", required=True, help="independently trusted review index SHA-256")
    parser.add_argument("--originals", type=Path, help="directory with both original CI report ZIPs")
    parser.add_argument("--private", type=Path, help="also check both private packages and control files")
    parser.add_argument("--match", type=Path, help="require an exact JSON profile, no partial or inferred matches")
    parser.add_argument("--out", type=Path, help="new private JSON report outside the checkout")
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument("--require-public", action="store_true", help="require approval for a real public release")
    mode.add_argument("--exercise", action="store_true", help="test two temporary signers against --private")
    args = parser.parse_args()
    if args.exercise and not args.private:
        parser.error("the exercise requires --private")
    if args.out:
        new_output(args.out, args.private, args.originals)
    revision = preview.checkout()
    result = review(args.index_sha256, args.originals, args.private)
    if args.match:
        result["matched"] = matrix.match(result["platforms"], read_claim(args.match))
    if args.exercise:
        import drill
        result["exercise"] = drill.exercise(result)
        print("Exercise passed with two disposable keys and", len(result["exercise"]["denied"]), "refusals")
    if args.require_public:
        raise ValueError("publication withheld: " + ", ".join(result["blockers"]))
    require(preview.checkout() == revision, "checkout changed")
    if args.out:
        PRIVATE["write_new"](args.out, delivery.encode(result))
    print("Go source review passed for", result["sdk"]["candidate"]["commit"])
    print("Profiles verified", len(result["platforms"]), result.get("matched", ""))
    print("Private package bytes", "checked" if result["packages_checked"] else "not supplied")
    print("Original CI archives", "checked" if result["original_ci_archives_checked"] else "not supplied")
    print("Public Go v1 and public release withheld")


if __name__ == "__main__":
    try:
        main()
    except (ValueError, KeyError, TypeError, OSError, AttributeError, zipfile.BadZipFile,
            subprocess.SubprocessError) as error:
        raise SystemExit(f"Qualification refused ({error})") from error
