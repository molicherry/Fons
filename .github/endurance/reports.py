"""Allowlist reports from an isolated run. Keep service logs and credentials off the artifact."""
import hashlib
import json
import os
import platform
import re
import subprocess
import sys
from pathlib import Path

ROOT = Path("/r/out")
DEST = Path("/r/reports")
TARGET = os.environ["REVISION"]


def command(*args):
    return subprocess.check_output(args, text=True).strip()


def require(ok, name):
    if not ok:
        raise ValueError(name)


def report_failures(lines, root):
    # Go also emits logs from successful subtests and from other packages.
    # Remember only the last source site per test. Never echo the diagnostic.
    sites = {}
    races = set()
    for line in lines:
        if not line.startswith(b"{"):
            continue
        try:
            item = json.loads(line)
        except (ValueError, UnicodeError, RecursionError):
            continue
        if not isinstance(item, dict):
            continue
        test, package = item.get("Test"), item.get("Package", "")
        if not isinstance(test, str) or not re.fullmatch(r"Test[A-Za-z0-9_/-]+", test):
            continue
        if not isinstance(package, str):
            continue
        key = package, test
        action = item.get("Action")
        if action == "fail":
            print("Failed test", test)
            if key in races:
                print("Race detector reported a race")
                races.discard(key)
            if key in sites:
                print("Last test location", *sites.pop(key))
        elif action in ("run", "pass", "skip"):
            sites.pop(key, None)
            races.discard(key)
        elif action == "output" and isinstance(item.get("Output"), str):
            if ("race detected during execution of test" in item["Output"]
                    or "WARNING: DATA RACE" in item["Output"]):
                races.add(key)
            match = re.match(r"^ +([a-z][a-z0-9_]{0,100}_test\.go):([1-9][0-9]{0,5}): (.*)", item["Output"])
            folder = re.fullmatch(r"fons\.dev/fons/([a-z][a-z0-9_/-]*)", package)
            if not match or not folder or len(package) > 255:
                continue
            filename, number, detail = match.groups()
            source = root / folder[1] / filename
            try:
                if not source.is_file() or source.resolve() != root.resolve() / folder[1] / filename:
                    continue
                if int(number) > len(source.read_bytes().splitlines()):
                    continue
            except (OSError, RuntimeError):
                continue
            category = "unclassified"
            if "postgres application slot occupied" in detail:
                category = "occupied"
            elif "offline SQL session unavailable" in detail:
                category = "disconnected"
            elif "context deadline exceeded" in detail:
                category = "deadline"
            elif "context canceled" in detail:
                category = "canceled"
            elif "SQLSTATE 55006" in detail:
                category = "database-in-use"
            sites[key] = (filename, number, category)


def check_interruptions(lines, rounds):
    """Recheck each invocation, including every negative receipt and the replay."""
    require(type(rounds) is int and rounds > 0, "invalid repetitions")
    cancel = "TestInterruptedPublisher/cancel"
    restore = "TestRecoveryExternal/postgres"
    required = {
        cancel.split("/")[0]: {cancel},
        restore.split("/")[0]: {restore} | {restore + "/" + k for k in (
            "backup", "key", "digest", "target", "attempt", "negative", "reference", "duplicate", "partial", "pin")},
    }
    totals = dict.fromkeys(required, 0)
    stack, seen = [], set()
    started = replay = complete = False
    for line in lines:
        row = json.loads(line)
        require(not complete and row["Package"] == "fons.dev/fons/internal/workspace", "unexpected package")
        test, action = row.get("Test"), row["Action"]
        if not started:
            require(test is None and action == "start", "missing package start")
            started = True
        elif action == "output":
            if test == cancel and "A10 interrupted " in row["Output"]:
                require(stack and stack[-1] == cancel and not replay and row["Output"].rstrip().endswith(
                    ": A10 interrupted mode=cancel blocked=2 permits=0 prior=1 confirmed=3"), "publisher evidence")
                replay = True
        elif test is None:
            require(action == "pass" and not stack, "incomplete package")
            complete = True
        elif action == "run":
            if not stack:
                require(test in required, "unexpected test")
                seen.clear()
                replay = False
            else:
                require(test in required[stack[0]] and test.rpartition("/")[0] == stack[-1] and test not in seen,
                        "unexpected subtest")
                seen.add(test)
            stack.append(test)
        else:
            require(action == "pass" and stack and stack[-1] == test, "interruption test did not pass")
            stack.pop()
            if not stack:
                require(seen == required[test] and replay == (cancel in seen), "missing observations")
                totals[test] += 1
    require(complete and all(n == rounds for n in totals.values()), "missing repetitions")


def repeat_interruptions():
    # Separate from the measured commands. Keep all raw output in the disposable container.
    native = json.loads((ROOT / "f3/report.json").read_bytes())
    require(native["commit"] == TARGET and native["verdict"] == "passed", "maintenance identity")
    host = ROOT.parent / "interruptions-host"
    log = ROOT.parent / "interruptions.log"
    rounds = 32
    with (ROOT.parent / "interruptions.stderr").open("xb") as errors:
        subprocess.run(["go", "build", "-trimpath", "-buildvcs=false", "-ldflags=-s -w", "-tags",
                        "fons_web,fons_data", "-o", host, "./cmd/fons-workspace"],
                       stdout=errors, stderr=errors, check=True)
        pin = hashlib.sha256(host.read_bytes()).hexdigest()
        require(pin == native["binaries"]["full"]["sha256"], "repetition Host")
        with log.open("xb") as output:
            result = subprocess.run([
                "go", "test", "-p", "1", "-mod=readonly", "-json", f"-count={rounds}",
                "-tags", "fons_web,fons_data,fons_recovery", "-race",
                "-run", "^(TestRecoveryExternal|TestInterruptedPublisher)$/^(postgres|cancel)$",
                "-timeout=12m", "./internal/workspace",
            ], env=dict(os.environ, FONS_F2_ACCEPT="1", FONS_F3_HOST=str(host)), stdout=output, stderr=errors)
    with log.open("rb") as src:
        print("Interruption observations", pin, hashlib.file_digest(src, "sha256").hexdigest())
        src.seek(0)
        if result.returncode:
            report_failures(src, Path.cwd())
            raise ValueError("repetition failed")
        check_interruptions(src, rounds)
    print("Verified PostgreSQL P9 and publisher cancellation repetitions", rounds)


def collect():
    require(re.fullmatch("[a-f0-9]{40}", TARGET), "revision")
    require(command("git", "rev-parse", "HEAD") == TARGET, "measured identity")
    device = os.environ.get("PHASE_DEVICE")
    processors = os.environ.get("PROCESSORS") == "true"
    waves = os.environ.get("WAVE_DEVICE")
    require(not (device and processors) and (not waves or processors), "ambiguous measurement")
    run = {
        "schema": ("fons.linux-processor-waves/1" if waves else
                   "fons.linux-processors/1" if processors else
                   "fons.linux-timings/1" if device else "fons.linux-endurance/2"),
        "run": int(os.environ["RUN_ID"]),
        "attempt": int(os.environ["ATTEMPT"]),
        "measured": TARGET,
        "kernel": platform.release(),
        "machine": platform.machine(),
        "python": platform.python_version(),
        "cc": command("gcc", "--version").splitlines()[0],
        "glibc": command("getconf", "GNU_LIBC_VERSION"),
        "distribution": platform.freedesktop_os_release()["PRETTY_NAME"],
        "separate_runner_disk": os.environ["SEPARATE_STORAGE"] == "yes",
        "network": "none",
        "exit": int(sys.argv[1]),
        "files": {},
    }
    clean = not command("git", "status", "--porcelain")
    run["clean"] = clean
    cases = {}
    paths = [ROOT / "before.json", ROOT / "after.json"]
    if waves:
        require(re.fullmatch(r"[a-zA-Z0-9_-]{1,64}", waves), "wave device")
        run["device"] = waves
    if processors:
        paths.extend(ROOT / x for x in ("f1/run.json", "f1/metrics.json", "f2a/run.json", "f2a/sources.json",
                                        "processors.json", "processors-extended.json"))
    else:
        paths.append(ROOT / "postgres.json")
    if device:
        require(re.fullmatch(r"[a-zA-Z0-9_-]{1,64}", device), "device")
        run["device"] = device
        paths.extend(ROOT / x for x in ("clock.json", "inverted.json"))
    elif not processors:
        paths.extend(ROOT / x for x in ("f2/sources.json", "volume.json", "paired.json"))
    suites = () if device or processors else ("f2", "f3", "f3-extended")
    for name in suites:
        folder = ROOT / name
        report = folder / "report.json"
        if report.is_file():
            data = json.loads(report.read_bytes())
            require(data["commit"] == TARGET and data["system"] == "linux", name)
            cases[name] = data
            paths.append(report)
            print(name, data["verdict"])
            for step in data["commands"]:
                if step["exit_code"] != 0:
                    print("Failed command", step["name"], step["exit_code"])
                    log = folder / (step["name"] + ".log")
                    if log.is_file():
                        with log.open("rb") as stream:
                            report_failures(stream, Path.cwd())
        if name != "f2":
            paths.extend(sorted(folder.glob("lifecycle-*.json")))
            paths.extend(sorted(folder.glob("manifest-*.json")))
    for path in paths:
        if not path.is_file():
            continue
        raw = path.read_bytes()
        name = path.relative_to(ROOT).as_posix()
        if name == "f1/metrics.json":
            name = "f1-metrics.json"  # Layout used by the F3 processor reviewer.
        require(len(raw) <= 8 * 1024 * 1024 and not path.is_symlink(), name)
        obj = json.loads(raw)
        if path.name.startswith("manifest-"):
            require(len(obj["keys"]) == 1 and obj["keys"][0]["recovery_ref"] == "env:FONS_RECOVERY_KEY", name)
        for token in (b"postgres://", b"postgresql://", b"redis://", b"password=", b"-----BEGIN ",
                      b"FONS_RECOVERY_KEY=", b"github_pat_", b"ghp_", b"Authorization:"):
            require(token not in raw, "private fields")
        target = DEST / name
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_bytes(raw)
        run["files"][name] = hashlib.sha256(raw).hexdigest()
    (DEST / "run.json").write_text(json.dumps(run, indent=2, sort_keys=True) + "\n")
    require(clean, "source edits")
    if not run["exit"] and not (device or processors):
        pair = json.loads((DEST / "paired.json").read_bytes())
        require(pair["verdict"] == "passed" and pair["candidate"] == TARGET
                and pair["f2_sha256"] == run["files"]["f2/report.json"] and len(pair["runs"]) == 100,
                "paired comparison")
        require("volume.json" in run["files"], "missing volume observations")
        require(len(cases) == 3 and all(c["verdict"] == "passed" for c in cases.values()), "incomplete")
        for name, mode in (("f3", "standard"), ("f3-extended", "extended")):
            c = cases[name]
            require(c["f2_sha256"] == run["files"]["f2/report.json"] and
                    c["machine"] == cases["f2"]["machine"] and c["mode"] == mode, name)
            require(len(c["lifecycles"]) == 2 and all(row["passed"] for row in c["lifecycles"].values()), name)


if __name__ == "__main__":
    if sys.argv[1:] == ["--repeat-interruptions"]:
        repeat_interruptions()
    else:
        collect()
