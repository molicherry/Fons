"""Stage and reproduce a private Linux amd64 Go preview from reviewed F3 inputs."""

import argparse
import json
import os
from pathlib import Path
import runpy
import shutil
import subprocess
import sys
import tempfile

ROOT = Path(__file__).resolve().parents[1]
sys.path[:0] = [str(ROOT / "tests/f3"), str(ROOT / "tests/f4")]

import delivery
import notebook
import review_notebook
from compare_web import ATTACHED
from compare_workspace import archive
from notebook_build import Consumer, Template, digest, git, require
from notebook_client import Book, entry, state


def api_check(root):
    """Compare actual compiled exports. A matching protocol string is insufficient."""
    prior = root / "previous"
    archive(prior, ATTACHED)
    lock = ROOT / "tests/f4/go-preview.json"
    tool = root / ("api.exe" if os.name == "nt" else "api")
    env = dict(os.environ, GOFLAGS="", GOENV="off", GOWORK="off", GOTOOLCHAIN="local", GOPROXY="off")
    subprocess.run(["go", "build", "-mod=readonly", "-o", tool, "./tests/f4/api"], cwd=ROOT, env=env, check=True)
    for source in (prior, ROOT):
        subprocess.run([tool, "-dir", source], cwd=ROOT, env=env, check=True)
    return lock.read_bytes()


def source_files(root, app, api, notices, *, platform="linux/amd64"):
    head = app["commit"]
    build = app["builds"][review_notebook.LATEST]
    sdk = build["sdk"]
    require(sdk["commit"] == head == build["app"], "expected this revision's own SDK and template")
    project = Consumer(root, head, head)
    cli = project.build("headless")
    require(all(project.record[k] == build[k] for k in project.record if k != "profiles")
            and project.record["profiles"]["headless"] == build["profiles"]["headless"], "different E01 build")
    notebook.default_program(root, app["default"])
    suffix, guide = delivery.TARGETS[platform]
    files = {"bin/fons" + suffix: (root / "default").read_bytes(),
             "bin/notebook" + suffix: cli.read_bytes(), "api.json": api}
    for folder, name in ((project.cwd, "template"), (root / "proxy", "proxy")):
        for p in folder.rglob("*"):
            if p.is_file():
                files[name + "/" + p.relative_to(folder).as_posix()] = p.read_bytes()
    for name in (guide + ".md", guide + ".zh-CN.md"):
        # The Windows guide was introduced by the packaging revision.
        files[name] = (ROOT / "docs" / name).read_bytes() if suffix else git("show", head + ":docs/" + name)
    files["notices/index.json"] = (ROOT / "docs/third-party.json").read_bytes()
    files.update({"notices/" + key + ".txt": body for key, body in notices.items()})
    return files


def metadata(evidence, app, api, notices, *, platform="linux/amd64"):
    build = app["builds"][review_notebook.LATEST]
    digest_api = delivery.sha(api)
    for target in ("linux", "windows"):
        require(json.loads((evidence / target / "f3.json").read_bytes())["go_api_sha256"] == digest_api,
                "unverified API on " + target)
    return dict(schema=delivery.SCHEMA, platform=platform, protocol="go/preview.2", public_release=False,
                go="go1.26.0", commit=app["commit"], api_sha256=digest_api, sdk=build["sdk"], locks=build["locks"],
                inventory_sha256=digest(evidence / "notices-index.json"), notices=sorted(notices),
                builds=dict(default=app["default"]["sha256"],
                            **{k: p["sha256"] for k, p in build["profiles"].items()}),
                evidence=dict(index=digest(evidence / "index.json"), application=digest(evidence / "linux/application.json"),
                              linux=digest(evidence / "linux/f3.json"), windows=digest(evidence / "windows/f3.json")))


def handoff(root, old, packaged, rebuilt):
    original = root / "old-slot" / "book.db"
    batch = "notes.batch"
    items = [entry("older & <first>", "history"), entry("older-2", "上一版")]
    target = {"ids": [v["record_id"] for v in items]}
    with Book(old, original, create=True) as book:
        earlier = book.write({"items": items}, batch)
    # Only hand off a closed, self-contained copy. E08 exercises interrupted
    # activation and rollback separately with these same executable digests.
    require(len(state(original)["receipts"]) == 1, "missing previous receipt")
    prior = digest(original)
    slot = root / "handoff" / "book.db"
    slot.parent.mkdir(mode=0o700)
    shutil.copyfile(original, slot)
    op = earlier["operation_id"]
    with Book(packaged, slot, upgrade="sha256:" + digest(old)) as book:
        require(book.send("invoke", batch, {"items": items}, op) == earlier, "changed batch replay")
        saved = book.write(entry("handoff", "offline"))
    with Book(rebuilt, slot) as book:
        require(book.send("result", batch, target, op) == earlier and
                book.send("query", "notes.list", target) == earlier["value"] and
                book.query("handoff") == saved["value"], "template missed previous or packaged entries")
    final = state(slot)
    require(digest(original) == prior and len(final["receipts"]) == 2 and len(final["records"]) == 3,
            "unexpected handoff effects")


def reproduce(root, raw, pin, app, *, platform="linux/amd64"):
    """No framework checkout or replacement in the consumer's working directory."""
    extracted = root / "candidate with spaces"
    m = delivery.inspect(raw, pin, extracted, target=platform)
    build = app["builds"][review_notebook.LATEST]
    dest = root / "external"
    shutil.copytree(extracted / "template", dest / "consumer")
    project = Template(dest, m["commit"], extracted / "proxy", m["sdk"])
    require(project.locks() == build["locks"] and project.record["sdk_checksums"] == build["sdk_checksums"],
            "SDK or application checksums changed")
    for profile in ("headless", "web"):
        binary = project.build(profile)
        require(project.record["profiles"][profile] == build["profiles"][profile], "profile drift " + profile)
        if profile == "headless":
            rebuilt = binary
    return extracted, rebuilt, project


def negative_cases(meta, files, raw):
    def reject(body, expected):
        try:
            delivery.inspect(body, expected)
        except ValueError:
            return
        raise AssertionError("invalid package accepted")

    reject(raw, "0" * 64)
    # Also test malformed builds with a fresh outer checksum.
    omitted = "notices/" + meta["notices"][0] + ".txt"
    proxy = delivery.PROXY + meta["sdk"]["version"]
    suffix, _ = delivery.TARGETS[meta["platform"]]
    for changed, payload in (
        (dict(meta, public_release=True), files),
        (dict(meta, platform="windows/arm64"), files),
        (dict(meta, extra=True), files),
        (meta, {**files, "bin/fons" + suffix: b"changed"}),
        (meta, {**files, "bin/notebook" + suffix: b"changed"}),
        (meta, {**files, proxy + ".info": b"{}"}),
        (dict(meta, api_sha256="0"*64), files),
        (dict(meta, sdk=dict(meta["sdk"], commit="0"*40)), files),
        (meta, {**files, "template/../extra": b""}),
        (meta, {**files, "template/go.sum": b""}),
        (meta, {k: v for k, v in files.items() if k != "bin/notebook" + suffix}),
        (dict(meta, evidence={}), files),
        (meta, {**files, omitted: b""}),
        (dict(meta, notices=meta["notices"][1:]), {k: v for k, v in files.items() if k != omitted}),
        (meta, {**files, proxy + ".mod": b""}),
        (meta, {**files, proxy + ".zip": b""}),
    ):
        body = delivery.build(changed, payload)
        reject(body, delivery.sha(body))


def stage(evidence, dest):
    require(not git("status", "--porcelain"), "use a clean checkout")
    require(not dest.is_relative_to(ROOT) and not dest.exists() and dest.parent.is_dir(),
            "choose a new directory outside the checkout")
    # The native reviewer checks Git sources, both systems and the original
    # A reports, including the consumer's exact E01–E08 references.
    runpy.run_path(str(ROOT / "scripts/review-f3.py"))["review"](evidence)
    app = json.loads((evidence / "linux/application.json").read_bytes())
    licenses = runpy.run_path(str(ROOT / "scripts/verify-licenses.py"))
    inventory, notices = licenses["inventory"]()
    licenses["verify"](inventory, licenses["read"](licenses["BASELINE"]))
    with tempfile.TemporaryDirectory(prefix="go-preview-") as work:
        root = Path(work)
        api = api_check(root)
        meta = metadata(evidence, app, api, notices)
        files = source_files(root / "first", app, api, notices)
        raw = delivery.build(meta, files)
        pin = delivery.sha(raw)
        require(raw == delivery.build(meta, source_files(root / "second", app, api, notices)),
                "non-reproducible package")
        negative_cases(meta, files, raw)
        extracted, rebuilt, _ = reproduce(root, raw, pin, app)
        previous = app["builds"]["3p"]
        project = Consumer(root / "retained", previous["app"], previous["sdk"]["commit"])
        old = project.build("headless")
        require(digest(old) == previous["profiles"]["headless"]["sha256"], "wrong earlier executable")
        handoff(root, old, extracted / "bin/notebook", rebuilt)
    require(not git("status", "--porcelain"), "build changed the checkout")
    report = dict(schema="fons.local-go-verification/v1", manifest=meta, sha256=pin, bytes=len(raw),
                  rebuilds=2, fresh_cache_profiles=["headless", "web"], verdict="passed",
                  handoff=dict(previous=app["builds"]["3p"]["profiles"]["headless"]["sha256"],
                               upgrade=[3, 4], previous_batch="replayed", receipts=2, rows=3, reopened=True))
    dest.mkdir(mode=0o700)
    (dest / "candidate.zip").write_bytes(raw)
    require(digest(dest / "candidate.zip") == pin, "package write failed")
    (dest / "report.json").write_bytes(delivery.encode(report))
    print("Private Linux amd64 candidate", pin, flush=True)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--evidence", type=Path, required=True, help="reviewed amd64 F3 evidence directory")
    parser.add_argument("--out", type=Path, required=True, help="new external directory in a trusted parent")
    args = parser.parse_args()
    os.environ.update(GOPROXY="off", GOENV="off", GOWORK="off", GOFLAGS="", GOTOOLCHAIN="local")
    stage(args.evidence.resolve(), args.out.resolve())
