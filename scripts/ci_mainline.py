"""Re-run the frozen F4 checks on GitHub's proposed or actual mainline commit."""

import json
import os
from pathlib import Path
import re
import runpy
import sys
import tempfile

ROOT = Path(__file__).resolve().parents[1]
sys.path[:0] = [str(ROOT / "tests/qualification"), str(ROOT / "tooling")]

import ci_reference
import ci_source
import native
import verify_rc
from notebook_build import git, require

EVIDENCE = ROOT / "docs/evidence/f4"


def event_identity(env, payload, revision, parents):
    """Do not attribute a PR head, another branch or another run to main."""
    event, ref = env["GITHUB_EVENT_NAME"], env["GITHUB_REF"]
    require(env["GITHUB_REPOSITORY"] == "molicherry/Fons" and env["GITHUB_SHA"] == revision
            and re.fullmatch("[a-f0-9]{40}", revision), "unexpected repository or checkout")
    if event == "pull_request":
        pr = payload["pull_request"]
        require(env["GITHUB_BASE_REF"] == pr["base"]["ref"] == "main"
                and ref == f"refs/pull/{payload['number']}/merge"
                and parents == [pr["base"]["sha"], pr["head"]["sha"]], "wrong pull request merge")
    else:
        require(event == "push" and payload["ref"] == ref and ref in ("refs/heads/main", "refs/heads/feat/f4.3")
                and payload["after"] == revision, "expected main or F4.3 push")
    run, attempt = int(env["GITHUB_RUN_ID"]), int(env["GITHUB_RUN_ATTEMPT"])
    require(run > 0 and attempt > 0, "invalid run")
    return dict(event=event, ref=ref, revision=revision, parents=parents, run=run, attempt=attempt)


def read(path):
    return verify_rc.parse(verify_rc.read(path, 32768))


def check_kits(report, system, event):
    revision = event["revision"]
    candidate = verify_rc.check_native(report, system, revision)
    require(report["ci"] == dict(run=event["run"], attempt=event["attempt"]), "wrong application run")
    recorded = read(verify_rc.EVIDENCE / (system + ".json"))
    require(candidate == recorded["candidate"], "application kit bytes changed")
    return candidate


def check_windows_report(report, event):
    original = read(EVIDENCE / "amd64-preview-20261229/windows.json")
    # The E08 driver verifies each rollback copy in place. Its SQLite
    # identity changes per run, while program and package pins are stable.
    upgrade = report["native"]["upgrade"]
    app, _ = native.preview.inputs()
    review = runpy.run_path(str(ROOT / "scripts/review-f4.py"))
    review["check_upgrade"](app, original["binaries"], upgrade)
    original["native"]["upgrade"] = upgrade
    require(report == dict(original, tooling=event["revision"], run_id=event["run"],
                           attempt=event["attempt"]), "Windows handoff drift")
    return original["sha256"]


def windows_delivery(folder, event):
    report = read(folder / "report.json")
    pin = check_windows_report(report, event)
    sdk = read(EVIDENCE / "amd64-preview-20261229/windows-sdk.json")
    require(read(folder / "sdk.json") == dict(sdk, tooling=event["revision"]), "Windows SDK drift")
    verify_rc.pinned(folder / "candidate.zip", pin, report["bytes"])
    return pin


def check_machine(machine, expected):
    # The same ubuntu-24.04 runner label serves two observed kernel builds.
    # Preserve the actual observation and keep qualification reports immutable.
    if expected["os"] == "ubuntu" and machine["kernel"] == "7.0.0-1018-aws":
        expected = dict(expected, kernel=machine["kernel"])
    require(machine == expected, "unexpected runner profile")


def check_native(result, system):
    expected = read(EVIDENCE / "amd64-review-20261229" / (system + ".json"))
    for key in ("ci", "tooling", "started_at", "finished_at"):
        del expected[key]
    check_machine(result["system"], expected["system"])
    require(re.fullmatch(r"3\.12\.[0-9]+", result["python"])
            and result == dict(expected, python=result["python"], system=result["system"]),
            "native Go client drift")


def main():
    require(sys.version_info[:2] == (3, 12), "use Python 3.12")
    revision = ci_reference.live()
    parents = git("show", "-s", "--format=%P", revision).decode().split()
    event = event_identity(os.environ, json.loads(Path(os.environ["GITHUB_EVENT_PATH"]).read_bytes()),
                           revision, parents)
    out = Path(os.environ["RUNNER_TEMP"]).resolve()
    require(not out.is_relative_to(ROOT), "reports must be outside Git")
    with tempfile.TemporaryDirectory(dir=out) as work:
        root = Path(work).resolve()
        machine = native.host(root)
        system = "windows" if os.name == "nt" else machine["os"]
        print("Observed runner", machine, flush=True)
        require(system in ("windows", "ubuntu"), "expected native GitHub runner")
        reference = dict(revision=ci_reference.REFERENCE, run=event["run"], attempt=event["attempt"])
        kits = check_kits(read(out / "apps.json"), system, reference)
        delivery = windows_delivery(out / "f4-windows", reference) if system == "windows" else None
        retained = read(out / "reference.json")
        require(retained["source"] == reference["revision"] and retained["native"]["system"] == machine,
                "different reference revision or machine")
        check_native(retained["native"], system)
        os.environ.update(GOENV="off", GOWORK="off", GOTOOLCHAIN="local", GOFLAGS="", GOPROXY="off",
                          GOMAXPROCS="4", GOOS=machine["target"].split("/")[0], GOARCH="amd64",
                          GOAMD64="v1", CGO_ENABLED="1", GOEXPERIMENT="")
        os.environ.pop("NOTEBOOK_EVIDENCE", None)
        require(native.preview.go("version") == "go version go1.26.0 " + machine["target"], "Go toolchain")
        fixtures = out / "reference"
        require(ci_reference.clean(fixtures) == ci_reference.REFERENCE, "wrong Web fixture revision")
        current = ci_source.check(root, machine, revision, application=out / "notebook.json", web_root=fixtures)
    require(ci_reference.live() == revision and current["default"] == retained["native"]["default"],
            "checkout or default CLI changed")
    record = dict(schema="fons.mainline/v2", ci=event, reference=retained, current=current,
                  windows_delivery=delivery, products=kits["products"], public_release=False)
    raw = native.delivery.encode(record)
    require(len(raw) <= 32768, "oversized mainline record")
    with (out / "mainline.json").open("xb") as f:
        f.write(raw)
    print("Verified", event["ref"], revision, machine["target"], "and the private candidate bytes")


if __name__ == "__main__":
    main()
