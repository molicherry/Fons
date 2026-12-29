"""Native, compiler-free maintenance drills on disposable deployments."""

import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import zipfile

from exercises import EXE, GET, OS, Pipe, browser_round_trip, command, credentials, developer, require, sha
from operations import AUDIT, GET as LEDGER_GET, INPUTS, INTAKE, PILOT, Installation, ledger_credentials, revision


def must_refuse(app, verb, **args):
    before = app.call("status")
    app.call(verb, fail=True, **args)
    require(app.call("status") == before, f"{verb} mutated the selection after refusal")


def crash_checks(work, pair):
    # Require actual pass events. A skipped integration test cannot qualify.
    run = command(["go", "test", "-json", "-count=1", "-run", "^TestProcessRecovery$", "./internal/install"],
                  Path(__file__).resolve().parent, env=dict(os.environ, FONS_TEST_R1=str(pair[0]), FONS_TEST_R2=str(pair[1])))
    events = [json.loads(line) for line in run.splitlines()]
    cases = sorted(i["Test"].split("/")[-1] for i in events if i["Action"] == "pass" and "/" in i.get("Test", ""))
    require(cases == ["after-copy", "after-migration", "after-publish", "before-publish", "removing"], "recovery test coverage")
    return cases


def interrupted_launcher(app, row):
    # The live child's copy of the maintenance handle outlives its launcher.
    with subprocess.Popen([app.bin, "run", *app.args], cwd=app.root.parent, env=app.env,
                          stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.PIPE) as proc:
        try:
            pipe = Pipe(proc)
            proc.kill()
            proc.wait(timeout=10)
            reply = pipe.send("query", LEDGER_GET, dict(run_id=row["run_id"]), app.env["FONS_INTAKE_TOKEN"])
            require(reply["observation"] == row, "application did not survive launcher loss")
            app.call("status", fail=True)
            proc.stdin.close()
            pipe.reader.join(timeout=20)
            require(not pipe.reader.is_alive() and pipe.queue.get(timeout=2) is None, "orphan did not drain")
        finally:
            if not proc.stdin.closed:
                proc.stdin.close()
            if proc.poll() is None:
                proc.kill()
                proc.wait(timeout=10)
    return app.call("status")


def unsafe_packages(kit, work, good):
    root = work / "invalid"
    app = Installation(kit, root)
    app.call("install", package=good, pin="0" * 64, fail=True)
    # Recalculate the outer hash so these reach the internal checks.
    for case in ["member", "escape", "identity", "extra", "target", "link", "locks", "module"]:
        path = work / (case + ".zip")
        with zipfile.ZipFile(good) as source, zipfile.ZipFile(path, "w") as dest:
            for entry in source.infolist():
                body = source.read(entry)
                if entry.filename == "manifest.json" and case in ("identity", "target", "locks", "module"):
                    manifest = json.loads(body)
                    if case == "identity":
                        manifest["project"]["id"] = "substitute"
                    elif case == "locks":
                        manifest["sum_sha256"] = "0" * 64
                    elif case == "module":
                        # Match the new module name and go.mod digest but
                        # leave the actual Go module in the executable unchanged.
                        original = manifest["project"]["module"].encode()
                        other = "example.net/mislabeled"
                        manifest["project"]["module"] = other
                        mod = (PILOT / "go.mod").read_bytes().replace(original, other.encode())
                        manifest["mod_sha256"] = hashlib.sha256(mod).hexdigest()
                    else:
                        manifest["arch"] = "arm64"
                    body = json.dumps(manifest, separators=(",", ":")).encode()
                if entry.filename == "app" + EXE:
                    if case == "member":
                        body = b"X" + body[1:]
                    if case == "escape":
                        entry.filename = "../escape"
                    if case == "link":
                        entry.create_system = 3
                        entry.external_attr = 0o120777 << 16
                dest.writestr(entry, body)
            if case == "extra":
                dest.writestr("user.env", b"outside-inventory")
        app.call("install", package=path, fail=True)
        require(not root.exists() and not (work / "escape").exists(), "invalid package was installed")
    return 9


def check_tampering(app, current):
    folder = app.root / "slots" / current["generation"]
    # These are disposable fixtures. Never modify a real installation.
    for file in (app.root / "state.json", folder / "code/manifest.json", folder / "code" / ("app" + EXE)):
        saved = file.read_bytes()
        file.write_bytes(saved[:-1] + bytes([saved[-1] ^ 1]))
        app.call("status", fail=True)
        app.call("run", fail=True)
        file.write_bytes(saved)
        require(app.call("status") == current, "restored fixture")
    alias = app.root.parent / "alias"
    os.link(app.db(current), alias)
    try:
        app.call("status", fail=True)
        app.call("run", fail=True)
    finally:
        alias.unlink()
    extra = folder / "code/user.txt"
    extra.write_text("unmanaged", encoding="utf8")
    app.call("uninstall", fail=True, expect=current["selection"])
    require(extra.is_file(), "unmanaged file deleted")
    extra.unlink()
    if OS == "linux":
        alias.symlink_to(app.root, target_is_directory=True)
        try:
            Installation(app.bin.parent.parent, alias).call("status", fail=True)
        finally:
            alias.unlink()
        app.root.chmod(0o755)
        try:
            app.call("status", fail=True)
        finally:
            app.root.chmod(0o700)
    require(app.call("status") == current, "tampering changed active selection")


def broken_upgrade(kit, work):
    app = work / "releasebook"
    src = app / "repository.go"
    b = src.read_bytes()
    try:
        src.write_bytes(b.replace(b"CREATE INDEX ledger_queue ON ledger_runs(state,run_id,workflow,revision)",
                                  b"CREATE INDEX ledger_queue ON ledger_runs(unknown_column)"))
        require(src.read_bytes() != b, "fault injection missed migration")
        bad = work / "broken.zip"
        developer(kit, app, "package", "--out", bad)
        return bad
    finally:
        src.write_bytes(b)


def web_upgrade(kit, work, browser):
    project = work / "try-web"
    first = next((project / "dist").glob("*.zip"))
    revision(project, 2)
    next_file = work / "edited.zip"
    developer(kit, project, "package", "--out", next_file)
    app = Installation(kit, work / "web-install", credentials())
    old = app.call("install", package=first)
    second = app.call("upgrade", expect=old["selection"], package=next_file)
    require(second["web_revision"] == 2, "changed UI not activated")
    back = app.call("rollback", expect=second["selection"])
    require(back["revision"] == back["web_revision"] == 1 and back["package_sha256"] == sha(first), "Web rollback")
    again = app.call("upgrade", expect=back["selection"], package=next_file)
    with app.run() as pipe:
        browser_round_trip(pipe, app.env, browser, True)
    must_refuse(app, "rollback", expect=again["selection"])
    removed = app.call("uninstall", expect=again["selection"])
    active = app.call("install", expect=removed["selection"], package=next_file)
    require(active["web_revision"] == 2, "lost editor selection")
    with app.run() as pipe:
        row = pipe.send("query", GET, dict(record_id="shared"), app.env["FONS_READER_TOKEN"])
        require(row["text"] == "FONS", "lost Web record")
    return dict(activation=[1, 2, 1, 2], retained=True)


def exercise(kit, work, pair):
    app = Installation(kit, work / "maintained instance", ledger_credentials())
    row = json.loads((PILOT / INPUTS).read_bytes())[0]
    rejects = unsafe_packages(kit, work, pair[0])
    plugin = next((work / "try-plugin/dist").glob("*.zip"))
    app.call("install", package=plugin, fail=True)
    first = app.call("install", package=pair[0])
    check_tampering(app, first)
    cfg = app.root / "config.json"
    cfg.write_bytes(b'{"max_line_bytes":32768}\n')
    config = sha(cfg)
    token = app.env["FONS_INTAKE_TOKEN"]
    with app.run() as pipe:
        receipt = pipe.write(row, token, INTAKE)
        app.call("uninstall", expect=first["selection"], fail=True)
        app.call("upgrade", package=pair[1], expect=first["selection"], fail=True)
        app.call("run", fail=True)
    status = interrupted_launcher(app, row)
    key = status["selection"]
    must_refuse(app, "upgrade", package=pair[1], expect="0" * 32)
    must_refuse(app, "upgrade", package=pair[0], expect=key)
    must_refuse(app, "upgrade", package=broken_upgrade(kit, work), expect=key)
    must_refuse(app, "rollback", expect=key)
    before = sha(app.db(first))
    second = app.call("upgrade", package=pair[1], expect=key)
    must_refuse(app, "upgrade", package=pair[0], expect=second["selection"])
    must_refuse(app, "uninstall", expect=key)
    require(sha(app.db(first)) == before, "original database changed during upgrade")
    db = app.db(first)
    original = db.read_bytes()
    db.write_bytes(original + b"changed fixture")
    try:
        must_refuse(app, "rollback", expect=second["selection"])
    finally:
        db.write_bytes(original)
    back = app.call("rollback", expect=second["selection"])
    require(back["generation"] != key and back["package_sha256"] == sha(pair[0]), "rollback did not create a fresh slot")
    with app.run() as pipe:
        require(pipe.send("result", INTAKE, dict(run_id=row["run_id"]), token, receipt["operation_id"]) == receipt,
                "rollback receipt")
    again = app.call("upgrade", package=pair[1], expect=back["selection"])
    another = json.loads((PILOT / INPUTS).read_bytes())[1]
    with app.run() as pipe:
        pipe.write(another, token, INTAKE)
    newer = app.call("status")
    stable = sha(app.db(again))
    must_refuse(app, "rollback", expect=again["selection"])
    app.call("rollback", "--reconciled", newer["data_sha256"], expect=again["selection"], fail=True)
    app.call("rollback", "--reconciled", "0" * 64, "--reference", "invalid", expect=again["selection"], fail=True)
    # The external observation remains available and its re-import is verified below.
    old = app.call("rollback", "--reconciled", newer["data_sha256"], "--reference", "exercise-01",
                   expect=again["selection"])
    require(sha(app.db(again)) == stable, "newer data discarded")
    with app.run() as pipe:
        pipe.write(another, token, INTAKE)
    removed = app.call("uninstall", expect=old["selection"])
    require(not removed["installed"] and not removed["cleanup_pending"] and
            not list((app.root / "slots").glob("*/code")) and sha(cfg) == config, "uninstall ownership")
    app.call("run", fail=True)
    must_refuse(app, "install", expect=removed["selection"], package=pair[1])
    same = app.call("uninstall", expect=removed["selection"])
    require(same == removed, "uninstall replay")
    live = app.call("install", expect=removed["selection"], package=pair[0])
    require(live["config_sha256"] == config and not live.get("rollback"), "reinstallation configuration")
    with app.run() as pipe:
        for observation in (row, another):
            result = pipe.send("query", AUDIT, dict(run_id=observation["run_id"]), token)
            require(len(result["events"]) == 1, "retained audit event")
    return dict(archive_rejections=rejects, active_exclusion=True, interrupted_launcher=True, tamper_refused=True,
                failed_migration_unchanged=True, stale_selection_refused=True, snapshot_corruption_refused=True,
                versions=[1, 2, 1, 2, 1], reconciled_reimport=True, reinstall_retained=True, empty_path=True)


def installed_starters(kit, work):
    """Check durable records using unmodified external sources and no compiler."""
    result = {}
    for name in ("minimal", "headless"):
        app = Installation(kit, work / ("installed-" + name), credentials())
        zip_path = next((work / ("try-" + name) / "dist").glob("*.zip"))
        installed = app.call("install", package=zip_path)
        target = dict(record_id="durable")
        with app.run() as pipe:
            pipe.write(dict(target, text="durable", expected_revision="0"), app.env["FONS_EDITOR_TOKEN"])
        with app.run() as pipe:
            row = pipe.send("query", GET, target, app.env["FONS_READER_TOKEN"])
            require(row == dict(target, revision="1", text="durable"), "starter restart")
        gone = app.call("uninstall", expect=installed["selection"])
        require(not gone["installed"] and not gone["cleanup_pending"] and app.db(gone).is_file(),
                "starter retained state")
        result[name] = True
    return result
