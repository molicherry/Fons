"""Exercise one exact SDK change through the native installer. No distributable outputs."""

import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import zipfile

ROOT = Path(__file__).resolve().parents[2]
TOOLS = ROOT / "tooling"
sys.path[:0] = [str(TOOLS), str(ROOT / "tests/f3")]

import artifacts
from notebook_build import files, require
import lifecycle
import operations
from exercises import EXE, OS, sha

REVIEW = "fons_install_review"
LINK = "fons.dev/fons/tools/internal/format."
INSTALL = "fons-install" + EXE
CUTS = ["after-copy", "after-migration", "after-publish", "before-publish", "removing"]


def reviewed():
    return artifacts.retained("apps", artifacts.KITS, "windows" if OS == "windows" else "ubuntu")["candidate"]


def collect_notices(folder, fixtures):
    # The hosted run prepares Web dependencies in the checked reference
    # clone. Keep its modules out of the live interpreter.
    folder.mkdir()
    source = """
from pathlib import Path
import sys
sys.path[:0] = ['tests/f3', 'tests/f4']
import preview
if preview.digest(preview.ROOT / 'docs/third-party.json') != sys.argv[2]:
    raise ValueError("notice inventory")
for pin, body in preview.notice_texts().items():
    (Path(sys.argv[1]) / (pin + '.txt')).write_bytes(body)
"""
    subprocess.run([sys.executable, "-I", "-B", "-c", source, folder, sha(artifacts.INVENTORY)],
                   cwd=fixtures, check=True, timeout=180)
    shutil.copyfile(artifacts.INVENTORY, folder / "index.json")
    pins = artifacts.notices(artifacts.read(artifacts.INVENTORY))
    require({p.name: sha(p) for p in folder.iterdir()} == pins, "incomplete exercise notices")


def manifest(folder, notices, project, binary, tools):
    folder.mkdir()
    program = folder / ("app" + EXE)
    shutil.copyfile(binary, program)
    shutil.copytree(notices, folder / "notices")
    entries = [dict(name=p.relative_to(folder).as_posix(), size=p.stat().st_size, sha256=sha(p))
               for p in folder.rglob("*") if p.is_file()]
    # The Go codec independently requires canonical order, the exact caller
    # project, its two lock digests, all notices and the linked module set.
    body = dict(schema="fons.package/v1", tools=tools, project=artifacts.read(project / "fons.json"),
                os=OS, arch="amd64", compiler="go1.26.0", mod_sha256=sha(project / "go.mod"),
                sum_sha256=sha(project / "go.sum"), files=sorted(entries, key=lambda r: r["name"]))
    path = folder / "manifest.json"
    path.write_bytes(json.dumps(body, separators=(",", ":")).encode())
    return sha(path)


def flags(pins, module):
    require(len(pins) == len(set(pins)) == 2 and all(re.fullmatch("[0-9a-f]{64}", p) for p in pins)
            and re.fullmatch(r"v0\.0\.0-[0-9]{14}-[a-f0-9]{12}", module["version"])
            and re.fullmatch(r"h1:[A-Za-z0-9+/]{43}=", module["sum"]), "installer linker inputs")
    values = dict(previousManifest=pins[0], nextManifest=pins[1], nextVersion=module["version"], nextSum=module["sum"])
    return ["-tags=" + REVIEW, "-ldflags=-s -w" + "".join(" -X " + LINK + k + "=" + v for k, v in values.items())]


def build(cwd, env, target, binary, args):
    binary.parent.mkdir(parents=True, exist_ok=True)
    subprocess.run(["go", "build", "-mod=readonly", "-trimpath", "-buildvcs=false", *args, "-o", binary, target],
                   cwd=cwd, env=env, check=True, timeout=300)
    if target == "./cmd/fons-install":
        main = "fons.dev/fons/tools/cmd/fons-install"
        expected = artifacts.dependency_set(artifacts.read(artifacts.INVENTORY), OS, main, None)
        raw = subprocess.check_output(["go", "version", "-m", "-json", binary], env=env, timeout=30)
        artifacts.check_info(artifacts.parse(raw), OS, main, expected, "0")


def check_processes(result):
    """Validate one complete go test invocation. Never log the child output."""
    package = "fons.dev/fons/tools/internal/install"
    parent = "TestProcessRecovery"
    children = {parent + "/" + p for p in CUTS}
    stack, passed = [], set()
    started = complete = False
    waits = {"access": 0, "sharing": 0}
    phase = ""
    site = category = "unknown"
    for line in result.stdout.splitlines():
        try:
            row = json.loads(line)
        except (ValueError, RecursionError):
            raise ValueError("invalid installer test event") from None
        require(isinstance(row, dict) and not complete, "unexpected installer test event")
        action, test = row.get("Action"), row.get("Test")
        require(row.get("Package") == package and (test is None or test == parent or
                isinstance(test, str) and test in children), "unexpected installer test identity")
        if not started:
            require(action == "start" and test is None, "installer test did not start")
            started = True
        elif action == "output":
            # Child stderr, paths and startup responses can contain private data.
            if not stack or stack[-1] != test or not isinstance(row.get("Output"), str):
                continue
            detail = row["Output"]
            match = re.match(r"^\s+manager_test\.go:([1-9][0-9]{0,4}): ", detail)
            if match:
                number = int(match[1])
                src = TOOLS / "internal/install/manager_test.go"
                if number <= len(src.read_bytes().splitlines()):
                    site = "manager_test.go:" + str(number)
                    detail = detail[match.end():].rstrip()
                    if detail in ("publish-root-access", "publish-root-sharing"):
                        waits[detail.removeprefix("publish-root-")] += 1
                        continue
                    for prefix, name in (("create private root:", "create-root"),
                                         ("identify private root:", "identify-root"),
                                         ("prepare first slot: flush slot:", "flush-slot"),
                                         ("prepare first slot: flush slots directory:", "flush-slots"),
                                         ("prepare first slot: publish selection:", "publish-selection"),
                                         ("prepare first slot: selection published,", "sync-selection"),
                                         ("prepare first slot: initial open:", "first-open"),
                                         ("prepare first slot: restart:", "restart"),
                                         ("prepare first slot:", "prepare"),
                                         ("inspect first slot:", "inspect"),
                                         ("close maintenance lock:", "close-lock"),
                                         ("publish installation:", "publish-root"),
                                         ("installation published,", "sync-parent")):
                        if detail.startswith(prefix):
                            phase = " " + name
                            break
            for message, label in (("being used by another process", "sharing"),
                                   ("Access is denied", "access"), ("context deadline exceeded", "deadline"),
                                   ("expected same application and next revision", "revision"),
                                   ("invalid local entry", "entry"), ("busy or unavailable lock", "lock"),
                                   ("unsafe installation owner or DACL", "owner"), ("unsafe lock", "unsafe-lock"),
                                   ("application startup probe failed", "startup"),
                                   ("probe identity mismatch", "identity"), ("TempDir RemoveAll", "cleanup")):
                if message in detail:
                    category = label
                    break
        elif action == "run":
            require((not stack and test == parent or stack == [parent] and test in children)
                    and test not in passed, "duplicate or misplaced installer test")
            stack.append(test)
            phase = ""
            site = category = "unknown"
        elif action in ("fail", "skip"):
            point = test or "package"
            raise ValueError(f"installer {action} {point} {site}{phase} {category}")
        else:
            require(action == "pass", "unexpected installer event")
            if test is None:
                require(not stack and passed == children | {parent}, "incomplete process cuts")
                complete = True
            else:
                require(stack and stack[-1] == test, "unmatched installer result")
                stack.pop()
                passed.add(test)
                phase = ""
                site = category = "unknown"
    require(result.returncode == 0 and complete, "installer test did not complete")
    return waits


def interruptions(env, args, pair, pins):
    repeat = env.get("FONS_F43_REPEAT_INSTALL", "0")
    require(repeat in ("0", "1"), "installer repetition mode")
    rounds = 16 if repeat == "1" else 1
    require(list(map(sha, pair)) == pins, "installer packages changed before process checks")
    digest = hashlib.sha256()
    command = ["go", "test", "-mod=readonly", "-count=1", "-json", *args,
               "-run", "^TestProcessRecovery$", "./internal/install"]
    inputs = dict(env, FONS_TEST_R1=str(pair[0]), FONS_TEST_R2=str(pair[1]))
    observed = {"access": 0, "sharing": 0}
    for i in range(1, rounds + 1):
        try:
            result = subprocess.run(command, cwd=TOOLS, env=inputs, capture_output=True, timeout=360)
            for name, count in check_processes(result).items():
                observed[name] += count
            require(list(map(sha, pair)) == pins, "installer packages changed")
        except subprocess.TimeoutExpired:
            raise ValueError(f"installer round {i} timed out") from None
        except ValueError as exc:
            raise ValueError(f"installer round {i} of {rounds} {exc}") from None
        digest.update(result.stdout)
    print("Fresh installation move waits", observed["access"], "access", observed["sharing"], "sharing", flush=True)
    print("Verified installer recovery", rounds, "rounds", rounds * len(CUTS), "cuts",
          *pins, digest.hexdigest(), flush=True)
    return CUTS


def wrong_label(path, dest):
    with zipfile.ZipFile(path) as src, zipfile.ZipFile(dest, "x") as out:
        for info in src.infolist():
            body = src.read(info)
            if info.filename == "manifest.json":
                body = body.replace(b'"tools":"exercise-only"', b'"tools":"0.1.0-rc.1"')
            out.writestr(info, body)
    require(sha(path) != sha(dest), "unchanged negative control")


def switch(work, original, regular, review, pair, rows):
    env = operations.ledger_credentials()
    root = work / "deployment"
    before, standard, app = (operations.Installation(kit, root, env) for kit in (original, regular, review))
    first = before.call("install", package=pair[0])
    require(first["package_sha256"] == sha(pair[0]) and first["revision"] == 1, "original selection")
    with before.run() as pipe:
        receipts = operations.intake(pipe, env, rows)
    operations.db_check(before.db(first), 1, len(rows), 0)
    require(before.call("status") == standard.call("status") == app.call("status"), "installed program mismatch")
    snapshot = sha(before.db(first))
    key = first["selection"]
    for installer in (before, standard):
        lifecycle.must_refuse(installer, "upgrade", expect=key, package=pair[1])
    false_label = work / "wrong.zip"
    wrong_label(pair[1], false_label)
    for installer in (before, standard, app):
        lifecycle.must_refuse(installer, "upgrade", expect=key, package=false_label)
    lifecycle.must_refuse(app, "upgrade", expect=key, package=pair[1], pin=sha(pair[0]))
    second = app.call("upgrade", expect=key, package=pair[1])
    require(second["revision"] == 2 and second["package_sha256"] == sha(pair[1])
            and second["rollback"] == first["generation"] and sha(app.db(first)) == snapshot, "upgrade")
    for installer in (before, standard):
        installer.call("status", fail=True)
        installer.call("run", fail=True)
    with app.run() as pipe:
        operations.check_ledger(pipe, env, rows, receipts, {})
        changed = {rows[0]["run_id"]: operations.classify(pipe, env, rows[0], "flagged", "Installer exercise")}
    with app.run() as pipe:
        operations.check_ledger(pipe, env, rows, receipts, changed)
    operations.db_check(app.db(second), 2, len(rows), 1)
    newer = sha(app.db(second))
    status = app.call("status")
    require(status["data_changed"], "changed database has no reconciliation requirement")
    lifecycle.must_refuse(app, "rollback", expect=second["selection"])
    back = app.call("rollback", "--reconciled", status["data_sha256"], "--reference", "exercise-02",
                    expect=second["selection"])
    require(back["revision"] == 1 and back["package_sha256"] == sha(pair[0]), "rollback identity")
    with app.run() as pipe:
        operations.check_ledger(pipe, env, rows, receipts, {})
    operations.db_check(app.db(back), 1, len(rows), 0)
    removed = app.call("uninstall", expect=back["selection"])
    require(not removed["installed"] and not removed["cleanup_pending"]
            and not list((root / "slots").glob("*/code")), "uninstall")
    lifecycle.must_refuse(app, "install", expect=removed["selection"], package=pair[1])
    installed = app.call("install", expect=removed["selection"], package=pair[0])
    require(installed["package_sha256"] == sha(pair[0]) and installed["config_sha256"] == first["config_sha256"],
            "reinstalled another package or configuration")
    with app.run() as pipe:
        operations.check_ledger(pipe, env, rows, receipts, {})
    operations.db_check(app.db(installed), 1, len(rows), 0)
    require(sha(app.db(second)) == newer and sha(app.db(first)) == snapshot, "sealed generation changed")
    return dict(revisions=[1, 2, 1, 1], receipt_counts=[len(rows), len(rows)+1, len(rows), len(rows)],
                old_tool_refused=True, default_refused=True, relabel_refused=True, wrong_digest_refused=True, reconciliation_required=True,
                config_retained=True, code_removed=True, wrong_reinstall_refused=True, both_snapshots_retained=True)


def exercise(work, reference, fixtures, projects, programs, rows, module):
    work.mkdir()
    original, regular, trial = work / "original", work / "regular", work / "trial"
    notices = work / "notices"
    collect_notices(notices, fixtures)
    inputs = [work / "from", work / "to"]
    prior = reviewed()
    pins = [manifest(folder, notices, project, binary, tool) for folder, project, binary, tool in
            zip(inputs, projects, programs, (prior["version"], "exercise-only"), strict=True)]
    args = flags(pins, module)
    # Always rebuild the old installer from the original Git tree, including
    # on a clean workstation where a second checkout may be unavailable.
    for name, body in files(reference, "tooling"):
        path = work / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_bytes(body)
    env = dict(os.environ, GOFLAGS="", GOENV="off", GOAMD64="v1", CGO_ENABLED="0", GOPROXY="off",
               GOEXPERIMENT="", GOWORK="off", GOTOOLCHAIN="local")
    command = "./cmd/fons-install"
    old, default, new = (dest / "bin" / INSTALL for dest in (original, regular, trial))
    build(work / "tooling", env, command, old, ["-ldflags=-s -w"])
    require(sha(old) == prior["programs"]["fons-install"], "retained installer bytes")
    build(TOOLS, env, command, default, ["-ldflags=-s -w"])
    build(TOOLS, env, command, new, args)
    rebuilt = work / ("rebuilt" + EXE)
    build(TOOLS, env, command, rebuilt, args)
    require(sha(new) == sha(rebuilt) and sha(new) not in (sha(old), sha(default)), "review installer drift")
    assembler = work / ("assemble" + EXE)
    build(TOOLS, env, "./internal/format/testdata/assemble", assembler, args)
    pair = []
    for n, folder in enumerate(inputs, 1):
        package = work / f"releasebook-r{n}-{OS}-amd64.zip"
        repeat = work / ("again-" + package.name)
        other = programs[1] if n == 1 else programs[0]
        for path in (package, repeat):
            subprocess.run([assembler, folder, path, other], env=env, check=True, timeout=60)
        require(sha(package) == sha(repeat), "package not reproducible")
        pair.append(package)
    packages = list(map(sha, pair))
    require(packages[0] == prior["applications"][pair[0].name] and
            packages[1] != prior["applications"][pair[1].name], "wrong SDK packages")
    return dict(schema="fons.installed-upgrade/v1", previous_installer=sha(old), default_installer=sha(default),
                review_installer=sha(new), cross_lock_refused=True,
                manifests=pins, packages=packages, programs=list(map(sha, programs)),
                operations=switch(work, original, regular, trial, pair, rows),
                cuts=interruptions(env, args, pair, packages),
                reproducible=True, public_release=False)
