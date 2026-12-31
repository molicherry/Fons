"""Cross-check private F4 packages, live notices and offline custody without publishing."""

import argparse
import os
from pathlib import Path
import subprocess
import sys
import tempfile

import artifacts as a
import trust
from artifacts import ROOT, require

sys.path.insert(0, str(ROOT / "scripts"))
import ci_reference

POLICY = ROOT / "tests/qualification/production.json"
SUPPORT = ROOT / "tests/qualification/support.json"


def command(base, script, *args):
    return subprocess.check_output([sys.executable, "-B", script, *args], cwd=base, timeout=900)


def check_scope(review, apps, policy):
    for item in (review, apps):
        require(item["blockers"] == policy["unresolved"] and len(item["blockers"]) == 7
                and item["packages_checked"] is True and item["public_release"] is False,
                "private review required")
    require(review["technical_review"] == "passed" and review["index_sha256"] == a.REVIEW
            and review["sdk"]["public_v1"] == policy["public_go_v1"] == "withheld"
            and review["sdk"]["baseline"] == a.read(a.FREEZE)["baseline"]
            and review["deferred"] == policy["deferred"] == ["linux/arm64", "windows/arm64"]
            and policy["authorization"] == "review-only" and policy["candidate_channel"] == "private-amd64"
            and apps["confirmed"] == 12, "review scope changed")


def rehearse(args, head):
    base = args.reference
    require(base != ROOT and ci_reference.clean(base) == ci_reference.REFERENCE, "wrong reference")
    with tempfile.TemporaryDirectory(prefix="rehearse-") as tmp:
        work = Path(tmp).resolve()
        notices, previous = work / "notices", work / "review.json"
        command(ROOT, "scripts/verify-licenses.py", "--notices", notices)
        command(base, "tests/qualification/review.py", "--private", args.pair, "--exercise",
                "--index-sha256", a.REVIEW, "--out", previous,
                *(["--originals", args.sdk_archives] if args.sdk_archives else []))
        review = a.read(previous)
        kits = a.parse(command(base, "tooling/verify_rc.py", "--private", args.original_kits,
                               "--index-sha256", a.KITS,
                               *(["--originals", args.app_archives] if args.app_archives else [])))
        policy = a.read(POLICY)
        check_scope(review, kits, policy)
        require(review["original_ci_archives_checked"] is bool(args.sdk_archives)
                and kits["original_ci_archives_checked"] is bool(args.app_archives), "archive observation")
        audit = a.audit(args.pair, args.rebuilt_kits, notices, ci_reference.REFERENCE)
        require(review["inventory_sha256"] == audit["inventory_sha256"]
                and review["private_manifest_sha256"] == a.sha((args.pair / "release.json").read_bytes()),
                "different inventory or package manifest")
    # Keep the historical package revision distinct from the current reviewer.
    statement = dict(channel="private-amd64", public_release=False, reviewer=head,
                     reproduction=ci_reference.REFERENCE, original_kits=kits["source"],
                     pair=review["private_manifest_sha256"], policy=a.sha(POLICY.read_bytes()),
                     support=a.sha(SUPPORT.read_bytes()), review=a.REVIEW, kits=a.KITS,
                     inventory=audit["inventory_sha256"], module=review["sdk"]["candidate"]["sum"],
                     artifacts=a.sha(trust.delivery.encode(audit)))
    exercise = trust.exercise(statement)
    require(ci_reference.clean(base) == ci_reference.REFERENCE, "reference changed")
    return dict(schema="fons.private-rehearsal/v1", statement=statement, artifacts=audit,
                sdk_archives=bool(args.sdk_archives), app_archives=bool(args.app_archives),
                rehearsal=exercise, blockers=policy["unresolved"], deferred=policy["deferred"],
                public_go_freeze=False, public_release=False)


def withhold(result):
    raise ValueError("publication withheld: " + ", ".join(result["blockers"]))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    for name in ("reference", "pair", "original-kits", "rebuilt-kits", "sdk-archives", "app-archives"):
        parser.add_argument("--" + name, type=lambda p: Path(p).resolve(strict=True),
                            required=not name.endswith("-archives"))
    mode = parser.add_mutually_exclusive_group(required=True)
    mode.add_argument("--out", type=Path)
    mode.add_argument("--require-public", action="store_true")
    args = parser.parse_args()
    if args.out:
        protected = [ROOT, args.reference, args.pair, args.original_kits, args.rebuilt_kits,
                     args.sdk_archives, args.app_archives]
        require(not os.path.lexists(args.out) and args.out.parent.is_dir()
                and not any(p and args.out.resolve().is_relative_to(p) for p in protected),
                "use a new external report file")
    head = ci_reference.live()
    result = rehearse(args, head)
    require(ci_reference.live() == head, "workspace changed")
    if args.require_public:
        withhold(result)
    with args.out.open("xb") as f:
        f.write(trust.delivery.encode(result))
    print("Verified two original archives, four reproduced kits and two generations of test signers")
    print("All seven public release conditions remain open")


if __name__ == "__main__":
    try:
        main()
    except (KeyError, ValueError, OSError, subprocess.SubprocessError) as e:
        raise SystemExit(f"Rehearsal refused ({e})") from e
