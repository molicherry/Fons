"""Exercise the actual distributed CLI and independent projects, never a local replace."""

import json
import os
from pathlib import Path
import shutil
import zipfile

from exercises import (EXE, OS, ROOT, api_round_trip, browser_round_trip, command, credentials,
                       developer, host_binaries, require, run_processor, service, sha)


def negative(kit, folder):
    dev = lambda *args: developer(kit, folder, "new", *args, fail=True)
    for name in ("../leak", "nested/app", "con", "nul", "app.", "A", "x" * 49):
        dev(name)
    dev("--template", "unknown", "invalid")
    dev("--module", "fons.dev/fons/internal", "invalid")
    (folder / "existing").mkdir()
    dev("existing")
    require(not any((folder / "existing").iterdir()) and not (folder / "invalid").exists(), "clobbered directory")
    return 10


def project_checks(kit, app):
    mod = app / "go.mod"
    before = mod.read_bytes()
    mod.write_bytes(before + b"\nreplace fons.dev/fons => ../untrusted\n")
    developer(kit, app, "doctor", fail=True)
    developer(kit, app, "package", fail=True)
    mod.write_bytes(before)
    project = app / "fons.json"
    original = project.read_bytes()
    for raw in (original.replace(b"preview.2", b"preview.99"),
                original.replace(b'{"', b'{"id":"other", "', 1) if original.startswith(b'{"')
                else original.replace(b'{', b'{"id":"other",', 1)):
        project.write_bytes(raw)
        developer(kit, app, "doctor", fail=True)
    project.write_bytes(original)
    developer(kit, app, "build", "--target", "arm64", fail=True)


def package_checks(kit, app, kind, work):
    private = [".env", "operator.json", "fake.db", "dist/dev.log"]
    for item in private:
        path = app / item
        path.parent.mkdir(exist_ok=True)
        path.write_bytes(b"DO-NOT-EXPORT-FIXTURE")
    built = developer(kit, app, "build")
    first = developer(kit, app, "package")
    package = app / first["out"]
    require(sha(package) == first["sha256"] and built["program_sha256"] == first["program_sha256"], "stale binary")
    other = work / (kind + "-again.zip")
    second = developer(kit, app, "package", "--out", other)
    require(sha(package) == sha(other) == second["sha256"], "non-reproducible application")
    developer(kit, app, "package", fail=True)
    require(sha(package) == first["sha256"], "overwrote package")
    with zipfile.ZipFile(package) as z:
        manifest = json.loads(z.read("manifest.json"))
        names = z.namelist()
        require(names == ["manifest.json"] + [f["name"] for f in manifest["files"]], "extra file in ZIP")
        require(not any(b"DO-NOT-EXPORT-FIXTURE" in z.read(n) for n in names), "included local configuration")
        require(any(n.startswith("web/") for n in names) == (kind == "web"), "optional Web payload")
        require(any(n.startswith("plugin/") for n in names) == (kind == "plugin"), "optional Wasm payload")
        entry = "plugin/processor.wasm" if kind == "plugin" else "app" + EXE
        size = z.getinfo(entry).file_size
    return (app / built["out"], built,
            dict(program_bytes=size, sha256=first["sha256"], bytes=first["bytes"],
                 program_sha256=first["program_sha256"], rebuild_identical=True))


def exercise(kit, work, browser):
    require(ROOT not in work.resolve().parents and not (work / ".git").exists(), "external directory required")
    require(developer(kit, work, "doctor")["ok"], "developer kit")
    processor, baseline = host_binaries(work)
    results = dict(default=baseline, name_rejections=negative(kit, work), templates={})
    env = credentials()
    dev = kit / "bin" / ("fons" + EXE)
    for kind in ("minimal", "headless", "web", "plugin"):
        print("Testing", kind, flush=True)
        name = "try-" + kind
        mod = "example.net/demo/" + name
        app = work / name
        project = developer(kit, work, "new", "--template", kind, "--module", mod, name)
        require(project["module"] == mod and b"replace " not in (app / "go.mod").read_bytes(), "module identity")
        developer(kit, work, "new", name, fail=True)
        if kind == "minimal":
            project_checks(kit, app)
        doctor = developer(kit, app, "doctor")
        require(doctor["ok"] and doctor["offline"] and doctor["sdk"] == project["sdk"], "project doctor")
        developer(kit, app, "test")
        code, built, report = package_checks(kit, app, kind, work)
        results["templates"][kind] = report
        if kind == "plugin":
            payload = dict(abi="processor/v1", invocation_id="probe", input=dict(text="  hello "))
            reply = developer(kit, app, "dev", input=json.dumps(payload).encode())
            require(reply["result"]["text"] == "hello", "processor dev")
            report["host_admission"] = run_processor(processor, code / "plugin", built["release"], name, work)
            continue
        require(developer(kit, app, "dev", "--check")["ready"], "probe")
        if kind != "minimal":
            developer(kit, app, "dev", env=dict(env, FONS_EDITOR_TOKEN=env["FONS_READER_TOKEN"]), fail=True)
        with service([dev, "dev"], app, env) as pipe:
            require(pipe.ready["id"] == name and pipe.ready["revision"] == 1, "wrong application")
            report["receipt_and_policy"] = api_round_trip(pipe, env, kind)
            if kind == "web":
                report["browser"] = browser_round_trip(pipe, env, browser, False)
        if kind == "web":
            change = app / "ui/index.tsx"
            tsx = change.read_text(encoding="utf8")
            change.write_text(tsx.replace("填入示例", "载入示例"), encoding="utf8", newline="\n")
            developer(kit, app, "doctor", fail=True)
            command([shutil.which("npm"), "ci", "--offline", "--prefix", "ui", "--ignore-scripts",
                     "--no-fund", "--no-audit"], app)
            developer(kit, app, "doctor")
            with service([dev, "dev"], app, env) as pipe:
                require(browser_round_trip(pipe, env, browser, True) == report["browser"], "edited editor")
            report["edited"] = True
    return results
