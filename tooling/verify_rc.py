"""Check native reports and private RC bytes using Python and Git only."""

import argparse
import hashlib
import json
from pathlib import Path
import re
import subprocess
import zipfile

ROOT = Path(__file__).resolve().parents[1]
BASE = ROOT / "docs/evidence/f4"
EVIDENCE = BASE / "amd64-apps-20261229"
POLICY = ROOT / "tests/qualification/production.json"
PILOT = ROOT / "pilots/releasebook/observations.json"
WORKFLOW = ".github/workflows/f4-apps.yml"
NATIVE = {"debian": "linux", "ubuntu": "linux", "windows": "windows"}
JOBS = {"ubuntu": "ubuntu-24.04", "windows": "windows-2022"}
FILES = {name + ".json" for name in NATIVE} | {"trial.json", "metadata-check.json", "windows-cross.json"}
VERSION = "0.1.0-rc.1"


def require(ok, message):
    if not ok:
        raise ValueError(message)


def unique(items):
    result = dict(items)
    require(len(result) == len(items), "duplicate field")
    return result


def parse(data):
    return json.loads(data, object_pairs_hook=unique)


def sha(data):
    return hashlib.sha256(data).hexdigest()


def read(path, limit=65536):
    require(path.is_file() and not path.is_symlink() and path.stat().st_size <= limit, "bad input " + path.name)
    with path.open("rb") as f:
        raw = f.read(limit + 1)
    require(len(raw) <= limit, "oversized input")
    return raw


def pinned(path, pin, size):
    require(0 < size <= 96 << 20, "file budget")
    raw = read(path, size)
    require(len(raw) == size and sha(raw) == pin, "digest mismatch " + path.name)


def source(rev, paths):
    require(re.fullmatch("[0-9a-f]{40}", rev), "expected full Git revision")
    subprocess.run(["git", "merge-base", "--is-ancestor", rev, "HEAD"], cwd=ROOT, check=True)
    diff = subprocess.check_output(["git", "diff", "--name-only", rev, "--", *paths], cwd=ROOT)
    extra = subprocess.check_output(["git", "ls-files", "--others", "--exclude-standard", "--", *paths], cwd=ROOT)
    require(not diff and not extra, "changed application inputs since " + rev[:7])


def check_native(doc, host, rev):
    require(host in NATIVE, "unqualified operating system")
    target = NATIVE[host]
    require(doc["schema"] == "fons.application-acceptance/v1" and doc["result"] == "passed" and
            doc["source"] == rev and doc["machine"]["target"] == target + "/amd64", "native identity")
    m = doc["machine"]
    if host == "windows":
        require((m["os"], m["release"], m["filesystem"], m["product_type"]) ==
                ("windows-server", "2022", "NTFS", 3) and m["kernel"].startswith("10.0.20348"), "Windows profile")
    else:
        require(m["os"] == host and m["release"] == {"debian": "13", "ubuntu": "24.04"}[host], "Linux profile")
    rc = doc["candidate"]
    require(rc["version"] == VERSION and rc["target"] == m["target"] and rc["public_release"] is False
            and rc["channel"] == "private-amd64" and set(rc["products"]) == {"developer", "runtime"}
            and set(rc["programs"]) == {"fons", "fons-install"}
            and set(rc["applications"]) == {f"releasebook-r{i}-{target}-amd64.zip" for i in (1, 2)}, "candidate")
    for kind, entry in rc["products"].items():
        require(entry["file"] == f"fons-{kind}-{VERSION}-{target}-amd64.zip" and
                re.fullmatch("[0-9a-f]{64}", entry["sha256"]), "package identity")
    development = doc["development"]
    baseline = parse(read(BASE / "amd64-review-20261229" / (host + ".json")))["default"]
    require(development["default"] == {key: baseline[key] for key in ("bytes", "sha256")}, "default Host drift")
    templates = development["templates"]
    require(set(templates) == {"minimal", "headless", "web", "plugin"} and development["name_rejections"] == 10
            and all(v["rebuild_identical"] is True for v in templates.values())
            and all(templates[n]["receipt_and_policy"] is True for n in ("minimal", "headless", "web"))
            and templates["web"]["browser"] and templates["web"]["edited"] is True
            and re.fullmatch("sha256:[0-9a-f]{64}", templates["plugin"]["host_admission"]), "template coverage")
    maintenance = doc["maintenance"]
    expected = dict(archive_rejections=9, active_exclusion=True, interrupted_launcher=True, tamper_refused=True,
                    failed_migration_unchanged=True, stale_selection_refused=True, snapshot_corruption_refused=True,
                    versions=[1, 2, 1, 2, 1], reconciled_reimport=True, reinstall_retained=True, empty_path=True,
                    interruptions=["after-copy", "after-migration", "after-publish", "before-publish", "removing"],
                    web=dict(activation=[1, 2, 1, 2], retained=True), installed=dict(minimal=True, headless=True))
    require(maintenance == expected, "maintenance coverage")
    trial = doc["pilot"]
    require((trial["observations"], trial["jobs"], trial["artifacts"], trial["events"], trial["receipts"]) ==
            (12, 13, 10, 13, 13) and trial["source"] == "locked-observations" and trial["migration"] == "1-to-2"
            and trial["release_authority"] is False and trial["inputs_sha256"] == sha(read(PILOT))
            and all(trial[k] is True for k in ("index_used", "preserved_original", "replay_after_restart",
                                               "changed_rollback_tested"))
            and trial["operator"] == dict(imported=12, duplicate_unchanged=True, scope_checked=True,
                                          separate_flags=True), "pilot exercise")
    return rc


def check_trial(raw, linux):
    meta, proof = parse(raw["metadata-check.json"]), parse(raw["trial.json"])
    rows = parse(read(PILOT))
    require(meta["schema"] == "fons.releasebook-ci-check/v1" and meta["repo"] == "molicherry/Fons" and
            meta["observations_sha256"] == sha(read(PILOT)) and len(rows) == len({r["run_id"] for r in rows}) == 12
            and sum(len(r["jobs"]) for r in rows) == 13 and sum(len(r["artifacts"]) for r in rows) == 10
            and meta["checks"] == [dict(id=r["run_id"], ok=True) for r in rows], "CI metadata observations")
    trial = proof["trial"]
    require(proof["schema"] == "fons.releasebook-trial/v1" and proof["matched_sha256"] == sha(raw["metadata-check.json"])
            and proof["package_sha256"] == linux["applications"]["releasebook-r2-linux-amd64.zip"]
            and (proof["revision"], proof["pending"], proof["confirmed"], proof["flagged"]) == (2, 0, 12, 0)
            and proof["release_authority"] is False and trial["release_authority"] is False
            and trial["source"] == "live-metadata" and trial["inputs_sha256"] == sha(read(PILOT))
            and (trial["reviewed"], trial["receipts"], trial["events"]) == (12, 24, 24)
            and trial["index_used"] and trial["preserved_original"] and trial["replay_after_restart"], "pilot trial")
    source(proof["source"], ["pilots/releasebook", "tooling/operations.py"])


def check_kit(directory, rc, rev):
    target = rc["target"].split("/")[0]
    require(not directory.is_symlink() and {p.name for p in directory.iterdir()} ==
            {"candidate.json"} | {r["file"] for r in rc["products"].values()}, "unexpected package set")
    record = parse(read(directory / "candidate.json"))
    require(record == dict(schema="fons.private-rc/v1", source=rev, candidate=rc, builder="linux"), "build provenance")
    suffix = ".exe" if target == "windows" else ""
    for kind, entry in rc["products"].items():
        path = directory / entry["file"]
        pinned(path, entry["sha256"], entry["bytes"])
        with zipfile.ZipFile(path) as z:
            require(len(z.filelist) == 1 + entry["entries"] and z.getinfo("manifest.json").file_size < 65536,
                    "member count")
            manifest = z.read("manifest.json")
            require(sha(manifest) == entry["manifest_sha256"], "manifest digest")
            doc = parse(manifest)
            require(doc["schema"] == "fons.application-kit/v1" and doc["kit"] == kind and doc["target"] == rc["target"]
                    and doc["version"] == VERSION and doc["authorization"] == "review-only"
                    and doc["public_release"] is False and doc["policy_sha256"] == sha(read(POLICY)), "manifest scope")
            files = doc["files"]
            require(z.namelist() == ["manifest.json", *sorted(files)], "package inventory")
            for name, info in files.items():
                member = z.getinfo(name)
                require(member.compress_type == zipfile.ZIP_STORED and member.file_size == info["bytes"]
                        and sha(z.read(member)) == info["sha256"], "changed member")
            for cmd, digest in rc["programs"].items():
                path = "bin/" + cmd + suffix
                if cmd == "fons" and kind == "runtime":
                    require(path not in files and not any(n.startswith("share/proxy/") for n in files), "compiler kit leaked")
                else:
                    require(files[path]["sha256"] == digest, "tool identity")
            if kind == "runtime":
                for name, digest in rc["applications"].items():
                    require(files["applications/" + name]["sha256"] == digest, "pilot identity")


def review(pin, private=None, originals=None):
    raw_index = read(EVIDENCE / "index.json")
    require(sha(raw_index) == pin, "untrusted evidence index")
    index = parse(raw_index)
    require(index["schema"] == "fons.application-evidence/v1" and set(index["reports"]) == FILES
            and {f.name for f in EVIDENCE.iterdir()} == FILES | {"index.json"}, "evidence set")
    policy = parse(read(POLICY))
    require(policy["authorization"] == "review-only" and policy["public_go_v1"] == "withheld"
            and len(policy["unresolved"]) == 7 and set(policy["deferred"]) == {"linux/arm64", "windows/arm64"}
            and index["policy_sha256"] == sha(read(POLICY)), "production policy")
    rev = index["source"]
    source(rev, ["tooling", "pilots/releasebook", WORKFLOW, "docs/f4-quick.md", "docs/f4-quick.zh-CN.md",
                 "cmd", "internal", "sdk", "web", "examples", "go.mod", "go.sum", ".gitattributes",
                 "docs/contracts", "docs/third-party.json", "tests/f4", "tests/qualification", "tests/f2a/native.py"])
    raw = {name: read(EVIDENCE / name) for name in FILES}
    require({n: sha(b) for n, b in raw.items()} == index["reports"], "report digest")
    ci = index["ci"]
    require(ci["workflow"] == WORKFLOW and ci["conclusion"] == "success" and ci["repository"] == "molicherry/Fons"
            and ci["branch"] == "feat/f2a-acceptance" and set(ci["jobs"]) == set(JOBS), "CI scope")
    docs = {k: parse(raw[k + ".json"]) for k in NATIVE}
    rc = {k: check_native(docs[k], k, rev) for k in NATIVE}
    require(rc["debian"] == rc["ubuntu"], "Linux reproduction")
    require(parse(raw["windows-cross.json"]) == dict(schema="fons.private-rc/v1", builder="linux", source=rev,
                                                     candidate=rc["windows"]), "Windows reproduction")
    require(docs["debian"]["development"]["templates"]["plugin"] ==
            docs["windows"]["development"]["templates"]["plugin"], "Wasm reproduction")
    for host, runner in JOBS.items():
        job = ci["jobs"][host]
        require(job["runner"] == runner and docs[host]["ci"] == dict(run=ci["run"], attempt=ci["attempt"])
                and job["job_id"] > 0 and job["artifact_id"] > 0, "job provenance")
        if originals:
            path = originals / (host + ".zip")
            pinned(path, job["artifact_sha256"], job["bytes"])
            with zipfile.ZipFile(path) as z:
                require(z.namelist() == ["apps.json"] and z.getinfo("apps.json").file_size <= 32768
                        and z.read("apps.json") == raw[host + ".json"], "Actions report")
    check_trial(raw, rc["debian"])
    if private:
        check_kit(private / "linux", rc["debian"], rev)
        check_kit(private / "windows", rc["windows"], rev)
    return dict(source=rev, packages_checked=private is not None, original_ci_archives_checked=originals is not None,
                confirmed=12, public_release=False, blockers=policy["unresolved"])


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--index-sha256", required=True)
    parser.add_argument("--private", type=Path)
    parser.add_argument("--originals", type=Path)
    parser.add_argument("--require-public", action="store_true")
    args = parser.parse_args()
    try:
        result = review(args.index_sha256, args.private, args.originals)
        if args.require_public:
            raise ValueError("publication withheld: " + ", ".join(result["blockers"]))
        print(json.dumps(result, sort_keys=True))
    except (ValueError, KeyError, IndexError, AttributeError, TypeError, OSError,
            subprocess.SubprocessError, zipfile.BadZipFile) as error:
        raise SystemExit(f"Application review refused ({error})") from error
