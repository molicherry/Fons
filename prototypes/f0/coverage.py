#!/usr/bin/env python3
"""Conservative F0 coverage: explicit cases, original verdicts and provenance.

This manifest detects accidental substitutions; it is not an attestation or a
signature. A trusted native runner and review remain necessary for F0-E04.
"""
from __future__ import annotations

import argparse
from copy import deepcopy
import hashlib
import json
import pathlib
import subprocess
import sys
from datetime import datetime, timezone

HERE = pathlib.Path(__file__).resolve().parent
REPO = HERE.parents[1]
STATUSES = {"passed", "failed", "blocked", "not-run"}
GENERATED = {"node_modules", "dist", "artifacts", "__pycache__", ".git", ".pnpm-store"}
NORMATIVE_MARKDOWN = {
    "docs/design.md", "docs/design.zh-CN.md",
    "docs/architecture-constraints.md", "docs/architecture-constraints.zh-CN.md",
    "docs/acceptance-spec.md", "docs/acceptance-spec.zh-CN.md",
    "docs/implementation-plan.md", "docs/implementation-plan.zh-CN.md",
}


def stamp():
    return datetime.now(timezone.utc).isoformat().replace("+00:00", "Z")


def sha256_file(path):
    digest = hashlib.sha256()
    with pathlib.Path(path).open("rb") as stream:
        for block in iter(lambda: stream.read(1024 * 1024), b""):
            digest.update(block)
    return digest.hexdigest()


def object_digest(value):
    return hashlib.sha256(json.dumps(value, sort_keys=True, separators=(",", ":"), ensure_ascii=False).encode()).hexdigest()


def source_snapshot(repo, excluded=()):
    """Hash Git-listed working bytes, including new source, excluding outputs.

    Git ignored files, historical evidence and generated build directories are
    omitted. Outcome notes and usage prose are not execution inputs; normative
    specifications/contracts remain inputs, so documenting a run cannot
    invalidate that run merely by recording its results.
    """
    repo = pathlib.Path(repo).resolve()
    excluded = [pathlib.Path(path).resolve() for path in excluded]
    listed = subprocess.run(["git", "ls-files", "-z", "--cached", "--others", "--exclude-standard"], cwd=repo, check=True, stdout=subprocess.PIPE).stdout
    entries = []
    for name in sorted(set(listed.decode().split("\0")) - {""}):
        relative = pathlib.PurePosixPath(name)
        path = repo / name
        if name.endswith(".md") and name not in NORMATIVE_MARKDOWN and not name.startswith(("docs/contracts/", "docs/detailed-design/")):
            continue
        if any(part in GENERATED for part in relative.parts):
            continue
        if name.startswith(("prototypes/f0/evidence/", "prototypes/f0/bin/")) or name.endswith((".wasm", ".pyc")):
            continue
        if any(path.resolve() == item or item in path.resolve().parents for item in excluded):
            continue
        if not path.exists() and not path.is_symlink():
            entries.append({"path": name, "deleted": True})
        elif path.is_symlink():
            entries.append({"path": name, "symlink": path.readlink().as_posix()})
        elif path.is_file():
            entries.append({"path": name, "bytes": path.stat().st_size, "sha256": sha256_file(path)})
    return {"algorithm": "sha256-path-content-v1", "scope": "Code, manifests, locks and normative specifications; excludes generated output, evidence and nonnormative outcome/usage Markdown", "sha256": object_digest(entries), "files": entries}


def artifacts_snapshot(directory):
    directory = pathlib.Path(directory)
    return {path.relative_to(directory).as_posix(): {"bytes": path.stat().st_size, "sha256": sha256_file(path)}
            for path in sorted(directory.rglob("*")) if path.is_file() and path.name not in {"run.json", "coverage.json"}}


def combine(statuses):
    statuses = list(statuses)
    if not statuses:
        return "not-run"
    if "failed" in statuses:
        return "failed"
    if "blocked" in statuses:
        return "blocked"
    if "not-run" in statuses:
        return "not-run"
    return "passed" if all(status == "passed" for status in statuses) else "failed"


def load_document(path):
    try:
        document = json.loads(pathlib.Path(path).read_text(encoding="utf-8"))
        if not isinstance(document, dict):
            raise ValueError("report must be an object")
        return document, None
    except (OSError, ValueError) as error:
        return None, str(error)


def case_index(report):
    raw = report.get("cases")
    if isinstance(raw, dict):
        items = list(raw.items())
    elif isinstance(raw, list):
        items = [(None, item) for item in raw]
    else:
        return {}, ["cases must be an explicit array or object"]
    index, errors = {}, []
    for key, item in items:
        if not isinstance(item, dict):
            errors.append("a case is not an object")
            continue
        identifier = item.get("id", item.get("case_id", key))
        if not isinstance(identifier, str) or not identifier:
            errors.append("a case has no stable id")
            continue
        if key is not None and key != identifier:
            errors.append("case key/id mismatch: " + str(key))
        if identifier in index:
            errors.append("duplicate case: " + identifier)
        status = item.get("status")
        if status not in STATUSES:
            errors.append("invalid case status: " + identifier)
            status = "failed"
        # An explicit failure cannot be overridden by a cosmetic status.
        if item.get("ok") is False and status == "passed":
            errors.append("passed case contains ok=false: " + identifier)
            status = "failed"
        index[identifier] = {**item, "status": status}
    return index, errors


def validate_registry(registry):
    groups = registry.get("experiments", [])
    if registry.get("version") != 1 or not groups:
        raise ValueError("registry version 1 and nonempty experiments are required")
    if {group.get("id") for group in groups} != {"F0-E01", "F0-E02", "F0-E03", "F0-E04-Linux"}:
        raise ValueError("registry must contain all four Linux experiment groups")
    if len(groups) != 4 or registry.get("native", {}).get("id") != "F0-E04":
        raise ValueError("registry contains duplicate experiments or omits native F0-E04")
    for group in groups + [registry["native"]]:
        cases = group.get("cases", [])
        if not cases or len(set(cases)) != len(cases) or not all(isinstance(case, str) and case for case in cases):
            raise ValueError("each experiment requires unique explicit nonempty case IDs")
        if pathlib.PurePath(group["report"]).name != group["report"]:
            raise ValueError("report paths must be simple filenames")
    return registry


def amd64_registry(registry):
    """Keep every Linux case, with a different digest from the cross-build plan."""
    scoped = deepcopy(validate_registry(registry))
    probe, = (g for g in scoped["experiments"] if g["id"] == "F0-E04-Linux")
    probe["commands"].remove("p4-windows-arm64-build")
    probe["platform"] = {"os": "linux", "arch": "amd64"}
    scoped["scope"] = "linux/amd64"
    return scoped


def provenance_status(directory, manifest, repo, registry):
    errors = []
    if manifest is None:
        return "blocked", ["run.json missing or invalid; original execution provenance is unavailable"]
    provenance = manifest.get("provenance", {})
    for name in ("source_before", "source_after"):
        snapshot = provenance.get(name, {})
        if not snapshot.get("files") or snapshot.get("sha256") != object_digest(snapshot.get("files")):
            errors.append(name + " digest is missing or inconsistent")
    before, after = provenance.get("source_before", {}), provenance.get("source_after", {})
    if before.get("sha256") != after.get("sha256"):
        errors.append("source changed during this run")
    if not provenance.get("base_sha") or not provenance.get("head_sha"):
        errors.append("Git base/head identity is missing")
    if not provenance.get("specification") or not provenance.get("locks"):
        errors.append("specification or lock identities are missing")
    for name, metadata in {**provenance.get("specification", {}), **provenance.get("locks", {})}.items():
        path = pathlib.Path(repo) / name
        if not path.is_file() or sha256_file(path) != metadata.get("sha256"):
            errors.append("current specification/lock differs: " + name)
    current = source_snapshot(repo, [directory])
    if current["sha256"] != after.get("sha256"):
        errors.append("current source differs from executed source")
    if manifest.get("registry_sha256") != object_digest(registry):
        errors.append("case registry differs from the executed registry")
    artifacts = manifest.get("artifacts", {})
    if not artifacts:
        errors.append("artifact digests are missing")
    for name, metadata in artifacts.items():
        path = pathlib.Path(directory) / name
        if pathlib.PurePosixPath(name).is_absolute() or ".." in pathlib.PurePosixPath(name).parts:
            errors.append("artifact path escapes the run: " + name)
        elif not path.is_file() or sha256_file(path) != metadata.get("sha256") or path.stat().st_size != metadata.get("bytes"):
            errors.append("artifact changed or missing: " + name)
    return ("failed" if errors else "passed"), errors


def evaluate_group(directory, group, manifest):
    name = group["report"]
    report, error = load_document(pathlib.Path(directory) / name)
    result = {"id": group["id"], "report": name, "status": "not-run", "cases": [], "errors": [], "commands": []}
    if error:
        result["errors"].append(error)
        result["cases"] = [{"id": identifier, "status": "not-run", "reason": "report missing or invalid"} for identifier in group["cases"]]
        if (pathlib.Path(directory) / name).exists():
            result["status"] = "failed"
        return result
    index, errors = case_index(report)
    result["errors"].extend(errors)
    for identifier in group["cases"]:
        item = index.get(identifier)
        result["cases"].append({"id": identifier, "status": item["status"] if item else "not-run", **({"reason": "required case missing"} if item is None else {})})
    statuses = [item["status"] for item in result["cases"]] + [item["status"] for item in index.values()]
    declared = report.get("verdict", report.get("status"))
    if declared not in STATUSES:
        result["errors"].append("original report has no valid verdict")
        statuses.append("failed")
    else:
        statuses.append(declared)
    result["original_verdict"] = declared
    for field, expected in group.get("platform", {}).items():
        if report.get(field) != expected:
            result["errors"].append("platform mismatch: " + field)
    if manifest:
        recorded = manifest.get("artifacts", {})
        for filename in [name] + group.get("support_reports", []):
            if filename not in recorded:
                result["errors"].append("report lacks a recorded artifact digest: " + filename)
        commands = {command.get("id"): command for command in manifest.get("commands", [])}
        for identifier in group.get("commands", []):
            command = commands.get(identifier)
            status = command.get("status", "not-run") if command else "not-run"
            if status == "passed" and command.get("exit_code") != 0:
                status = "failed"
            # Expected environmental blockers remain blockers even with exit=1.
            if identifier == group.get("commands", [None])[-1] and declared == "blocked" and status == "failed":
                status = "blocked"
            if status not in STATUSES:
                status = "failed"
            result["commands"].append({"id": identifier, "status": status})
            statuses.append(status)
    for filename in group.get("support_reports", []):
        support, support_error = load_document(pathlib.Path(directory) / filename)
        if support_error:
            result["errors"].append(filename + ": " + support_error)
        elif support.get("verdict") != "passed" or not isinstance(support.get("checked"), int) or support["checked"] <= 0:
            statuses.append(support.get("verdict") if support.get("verdict") in STATUSES - {"passed"} else "failed")
            result["errors"].append(filename + " did not validate any expected envelopes successfully")
    if errors or result["errors"]:
        statuses.append("failed")
    result["status"] = combine(statuses)
    return result


def evaluate_native(directory, group):
    path = pathlib.Path(directory) / group["report"]
    report, error = load_document(path)
    if error:
        return {"id": "F0-E04", "status": "blocked", "report": group["report"], "reason": "Native Windows arm64 report is unavailable; Linux execution and cross-compilation cannot close F0-E04"}
    result = evaluate_group(directory, group, None)
    native = report.get("native_acceptance", {})
    if native.get("status") not in STATUSES:
        result["errors"].append("native_acceptance status is missing")
        result["status"] = "blocked" if result["status"] != "failed" else "failed"
    elif native["status"] != "passed":
        result["status"] = combine([result["status"], native["status"]])
    if native.get("status") == "passed":
        trust = report.get("native_runner", {})
        if trust.get("os_architecture") != "Arm64" or trust.get("process_architecture") != "Arm64":
            result["errors"].append("native OS/process architecture guard evidence is missing")
            result["status"] = "blocked" if result["status"] != "failed" else "failed"
        if not report.get("minimum_os_candidate") or report.get("minimum_os_candidate") == "not-selected":
            result["errors"].append("native candidate minimum OS is missing")
            result["status"] = "blocked" if result["status"] != "failed" else "failed"
        build = report.get("build", {})
        if not build.get("go.mod_sha256") or not build.get("go.sum_sha256"):
            result["errors"].append("native dependency lock identity is missing")
            result["status"] = "blocked" if result["status"] != "failed" else "failed"
    result["reason"] = native.get("reason", "Native evidence must include native execution and runner architecture guards")
    return result


def build_coverage(directory, repo=REPO, registry=None):
    directory = pathlib.Path(directory).resolve()
    registry = validate_registry(registry or json.loads((HERE / "acceptance-cases.json").read_text()))
    manifest, manifest_error = load_document(directory / "run.json")
    provenance, errors = provenance_status(directory, manifest, repo, registry)
    experiments = [evaluate_group(directory, group, manifest) for group in registry["experiments"]]
    if registry.get("scope") == "linux/amd64":
        native = {"id": "F0-E04", "status": "blocked", "report": registry["native"]["report"],
                  "reason": "Windows ARM64 is deferred in the linux/amd64 run"}
    else:
        native = evaluate_native(directory, registry["native"])
    # Provenance constrains every conclusion, including apparently passed cases.
    for group in experiments + [native]:
        if group["status"] == "passed" and provenance != "passed":
            group["status"] = provenance
            group["errors"].append("run provenance is not valid")
    linux = combine([provenance] + [group["status"] for group in experiments])
    return {"version": 1, "generated_at": stamp(), "specification": registry["specification"],
            **({"scope": registry["scope"]} if "scope" in registry else {}),
            "provenance": {"status": provenance, "errors": errors, "run_manifest_error": manifest_error},
            "experiments": experiments + [native], "linux_status": linux,
            "native_status": native["status"], "verdict": combine([linux, native["status"]]),
            "limitation": "F0 prototype evidence does not establish production framework acceptance or all four supported platforms."}


def result_exit_code(result, require_linux=False, require_native=False):
    status = result["linux_status"] if require_linux else result["verdict"]
    if require_native:
        status = combine([result["linux_status"], result["native_status"]])
    return 0 if status == "passed" else 2 if status in {"blocked", "not-run"} else 1


def current_evidence_directory(evidence_root=None):
    root = pathlib.Path(evidence_root if evidence_root is not None else HERE / "evidence").resolve()
    index, error = load_document(root / "index.json")
    if error:
        raise ValueError("cannot select current evidence: " + error)
    if index.get("version") != 1:
        raise ValueError("current evidence index must use version 1")
    selector = index.get("current_linux_run")
    if not isinstance(selector, str) or not selector or "\\" in selector:
        raise ValueError("index.current_linux_run must be a nonempty relative directory")
    relative = pathlib.PurePosixPath(selector)
    if relative.is_absolute() or ".." in relative.parts:
        raise ValueError("index.current_linux_run must stay inside the evidence directory")
    directory = (root / selector).resolve()
    if directory == root or not directory.is_relative_to(root):
        raise ValueError("indexed run escapes the evidence directory")
    if not directory.is_dir():
        raise ValueError("indexed current run does not exist or is not a directory")
    return directory


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--dir", type=pathlib.Path, help="run directory; defaults to evidence/index.json current_linux_run")
    parser.add_argument("--out", type=pathlib.Path)
    parser.add_argument("--repo", type=pathlib.Path, default=REPO)
    parser.add_argument("--registry", type=pathlib.Path, default=HERE / "acceptance-cases.json")
    parser.add_argument("--amd64-only", action="store_true", help="review the separate Linux amd64 CI scope")
    parser.add_argument("--require-linux", action="store_true", help="fail unless E01/E02/E03 and Linux platform probes pass")
    parser.add_argument("--require-native", action="store_true", help="also require genuine native Windows arm64 evidence")
    args = parser.parse_args(argv)
    try:
        args.dir = args.dir.resolve() if args.dir is not None else current_evidence_directory()
        registry = json.loads(args.registry.read_text())
        result = build_coverage(args.dir, args.repo, amd64_registry(registry) if args.amd64_only else registry)
    except (OSError, ValueError, subprocess.CalledProcessError) as error:
        print("coverage error:", error, file=sys.stderr)
        return 1
    output = args.out or args.dir / "coverage.json"
    output.parent.mkdir(parents=True, exist_ok=True)
    output.write_text(json.dumps(result, ensure_ascii=False, indent=2) + "\n")
    for group in result["experiments"]:
        print(group["id"] + ": " + group["status"])
    print("linux=" + result["linux_status"] + " global=" + result["verdict"] + " evidence=" + str(output))
    return result_exit_code(result, args.require_linux, args.require_native)


if __name__ == "__main__":
    sys.exit(main())
