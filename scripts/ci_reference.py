"""Reproduce the retained F4 inputs separately from the current workspace and SDK."""

import argparse
from datetime import datetime, timezone
import os
from pathlib import Path
import runpy
import subprocess
import sys
import tempfile

ROOT = Path(__file__).resolve().parents[1]
REFERENCE = "40d56278ce88915bb97801a34a45cbe6304899e4"

# The live installer can be built for an exact SDK transition. Pin the
# entire tooling tree separately. Every retained package is still rebuilt
# with REFERENCE's own tooling, including its original single-version check.
INSTALLER_TREE = "24b8d26801f401ebe881740c1a504efc7d7a3bf8"

# Changes to any of the retained inputs need a new review, including changes
# to the reviewer. Live workspace code is qualified on its own revision.
RETAINED = (
    "tests/qualification", "tests/f4", "tooling", "pilots/releasebook",
    "docs/contracts", "docs/third-party.json", "docs/evidence/go.mod",
    "docs/evidence/f3/amd64-preview-20261227", "docs/evidence/f3/amd64-attached-20261227",
    "docs/evidence/f4/amd64-preview-20261229", "docs/evidence/f4/amd64-review-20261229",
    "docs/evidence/f4/amd64-apps-20261229", "docs/evidence/f4/amd64-builds-20261229",
    "docs/f4-quick*.md", "docs/f4-windows-guide*.md", "docs/f4-sdk-kit*.md",
    "scripts/review-f4.py", "scripts/review_f4_test.py", "scripts/verify-f4*.py", "scripts/verify-licenses.py",
    ".github/workflows/f4-delivery.yml", ".github/workflows/f4-review.yml",
    ".github/workflows/f4-apps.yml", "sdk", "go.mod", "go.sum", ".gitattributes",
)


def git(cwd, *args):
    return subprocess.check_output(["git", *args], cwd=cwd, text=True).strip()


def clean(root):
    if git(root, "status", "--porcelain") or git(root, "rev-parse", "--is-shallow-repository") != "false":
        raise ValueError("full clean checkout required")
    return git(root, "rev-parse", "HEAD")


def live():
    head = clean(ROOT)
    git(ROOT, "merge-base", "--is-ancestor", REFERENCE, head)
    changes = git(ROOT, "diff", "--name-only", REFERENCE, head, "--", *RETAINED)
    if any(not path.startswith("tooling/") for path in changes.splitlines()):
        raise ValueError("review retained inputs before changing them")
    if git(ROOT, "rev-parse", head + ":tooling") != INSTALLER_TREE:
        raise ValueError("unreviewed tooling tree")
    if os.environ.get("GITHUB_ACTIONS") == "true" and os.environ["GITHUB_SHA"] != head:
        raise ValueError("unexpected workflow revision")
    return head


def checkout(destination):
    if destination.resolve().is_relative_to(ROOT) or os.path.lexists(destination) or not destination.parent.is_dir():
        raise ValueError("new external reference directory required")
    # x/mod's CreateFromVCS requires a .git directory. Linked worktrees
    # have a .git file instead. Borrow immutable local objects for this job.
    git(ROOT, "clone", "--quiet", "--shared", "--no-checkout", "--", str(ROOT), str(destination))
    git(destination, "switch", "--quiet", "--detach", REFERENCE)
    if not (destination / ".git").is_dir() or clean(destination) != REFERENCE:
        raise ValueError("wrong retained checkout")


def location(base, out):
    if (not (base / ".git").is_dir() or clean(base) != REFERENCE or base.is_relative_to(ROOT) or out.is_relative_to(base)
            or out.is_relative_to(ROOT) or not out.is_dir()):
        raise ValueError("invalid reference or report directory")


def job():
    if os.getenv("GITHUB_ACTIONS") == "true":
        return dict(run=int(os.environ["GITHUB_RUN_ID"]), attempt=int(os.environ["GITHUB_RUN_ATTEMPT"]))
    return {}


def applications(base, out):
    """Keep the F2a native Host separate from the SDK verifier of the same module name."""
    location(base, out)
    os.chdir(base)
    sys.path.insert(0, str(base / "tooling"))
    import accept

    require = accept.require
    require(accept.ROOT == base and accept.prepare.preview.checkout() == REFERENCE, "mixed application inputs")
    ci = job()
    started = datetime.now(timezone.utc).isoformat()
    with tempfile.TemporaryDirectory(prefix="apps-") as tmp:
        try:
            result = accept.run(Path(tmp).resolve())
        except AssertionError as exc:
            # The historical checkout must run as-is. Decode the original
            # failed test only, using its source locations and no live imports.
            events = runpy.run_path(str(ROOT / "tests/f43/installer_events.py"))
            brief = events["retained_failure"](exc, accept.lifecycle, base / "tooling")
            if brief is None:
                raise
            raise AssertionError(brief) from None
    report = dict(schema="fons.application-acceptance/v1", source=REFERENCE, started_utc=started,
                  finished_utc=datetime.now(timezone.utc).isoformat(), result="passed", **result)
    if ci:
        report["ci"] = ci
    system = "windows" if os.name == "nt" else report["machine"]["os"]
    accept.verify_rc.check_native(report, system, REFERENCE)
    require(Path(sys.modules["native"].__file__).resolve() == base / "tests/f2a/native.py"
            and accept.prepare.preview.checkout() == REFERENCE, "wrong processor Host or reference")
    data = accept.candidate.canonical(report)
    require(len(data) < 32768, "oversized application report")
    with (out / "apps.json").open("xb") as f:
        f.write(data)


def stage(base, out):
    """Run the original functions with their original files and exact input guards."""
    location(base, out)
    subprocess.run([sys.executable, "-B", Path(__file__).resolve(), "--applications", base, "--out", out],
                   cwd=ROOT, check=True, timeout=1800)
    os.chdir(base)
    sys.path.insert(0, str(base / "scripts"))
    import ci_mainline as original
    from ci_mainline import native, require

    require(original.ROOT == native.ROOT == base and native.preview.checkout() == REFERENCE
            and Path(native.__file__).resolve() == base / "tests/qualification/native.py", "mixed verifier inputs")
    ci = job()

    def save(name, record):
        with (out / name).open("xb") as f:
            f.write(native.delivery.encode(record))

    if os.name == "nt":
        win = runpy.run_path(str(base / "scripts/verify-f4-windows.py"))
        with tempfile.TemporaryDirectory(prefix="f4-") as temp:
            raw, report = win["stage"](Path(temp).resolve(), False)
        (out / "f4-windows").mkdir()
        with (out / "f4-windows/candidate.zip").open("xb") as f:
            f.write(raw)
        if ci:
            report.update(run_id=ci["run"], attempt=ci["attempt"])
        save("f4-windows/report.json", dict(report, tooling=REFERENCE, verdict="passed"))
        save("f4-windows/sdk.json", runpy.run_path(str(base / "scripts/verify-f4-sdk.py"))["check"]())

    with tempfile.TemporaryDirectory(dir=out) as work:
        root = Path(work).resolve()
        machine = native.host(root)
        os.environ.update(GOENV="off", GOWORK="off", GOTOOLCHAIN="local", GOFLAGS="", GOPROXY="off",
                          GOMAXPROCS="4", GOOS=machine["target"].split("/")[0], GOARCH="amd64",
                          GOAMD64="v1", CGO_ENABLED="1", GOEXPERIMENT="")
        os.environ.pop("NOTEBOOK_EVIDENCE", None)
        result = native.qualify(root, machine, native.preview.read(native.modules.POLICY))
    require(native.preview.checkout() == REFERENCE, "reference changed")
    save("reference.json", dict(source=REFERENCE, native=result))


def main():
    p = argparse.ArgumentParser(description=__doc__)
    mode = p.add_mutually_exclusive_group(required=True)
    mode.add_argument("--checkout", type=Path)
    mode.add_argument("--stage", type=Path)
    mode.add_argument("--applications", type=Path, help=argparse.SUPPRESS)
    mode.add_argument("--test", action="store_true", help="test the retained review at its own revision")
    p.add_argument("--out", type=Path)
    args = p.parse_args()
    head = live()
    print("Workspace", head, "retained review", REFERENCE, flush=True)
    if args.checkout and not args.out:
        checkout(args.checkout.absolute())
    elif args.test and not args.out:
        with tempfile.TemporaryDirectory(prefix="review-") as work:
            base = Path(work).resolve() / "reference"
            checkout(base)
            subprocess.run([sys.executable, "-B", "-m", "unittest", "discover", "-s",
                            "tests/qualification", "-p", "*_test.py"], cwd=base, check=True, timeout=300)
            if clean(base) != REFERENCE:
                raise ValueError("reference changed")
    elif args.applications and args.out:
        applications(args.applications.resolve(), args.out.resolve())
    elif args.stage and args.out:
        stage(args.stage.resolve(), args.out.resolve())
    else:
        p.error("use --test, --checkout DIR or --stage DIR --out DIR")
    if live() != head:
        raise ValueError("checkout changed")


if __name__ == "__main__":
    main()
