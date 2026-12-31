"""Reuse the F3 application checks on the exact full SDK selected by the native client."""

import argparse
import json
from pathlib import Path
import subprocess
import sys

ROOT = Path(__file__).resolve().parents[2]
sys.path[:0] = [str(ROOT / "tests/f3"), str(ROOT / "tests/f4")]
import notebook
import notebook_checks
import preview
import review_notebook as review
from notebook_build import MODULE, require


TIMER = Path(__file__).parent / "testdata/notebook_clock_windows_test.go"


def windows_driver(raw):
    require(raw.count(b"time.Now()") == raw.count(b"time.Since(") == 3, "unexpected load timer sites")
    return raw.replace(b"time.Now()", b"loadNow()").replace(b"time.Since(", b"loadSince(")


def windows_pressure(raw):
    start = b"before := time.Now()"
    end = b"elapsed := time.Since(before)"
    _, marker, body = raw.partition(b"func TestIndependentPressure(")
    require(marker and raw.count(start) == raw.count(end) == 1
            and 0 <= body.find(start) < body.find(end), "unexpected rejection timer sites")
    return raw.replace(start, b"before := loadNow()").replace(end, b"elapsed := pressureSince(before)")


def check_pressure(pressure, hz):
    ticks = pressure.get("rejection_ticks")
    require(type(ticks) is int and 0 < ticks < hz, "invalid rejection interval")
    ns = ticks * 1_000_000_000 // hz
    require(ns > 0 and type(pressure["rejection_us"]) is int and ns // 1000 == pressure["rejection_us"],
            "rejection time mismatch")


def clock(target, hz):
    require(type(hz) is int and 1000 < hz < 1 << 63, "notebook clock frequency")
    raw = review.git("show", preview.SOURCE + ":examples/notebook/load_test.go")
    if target == "windows/amd64":
        pressure = review.git("show", preview.SOURCE + ":examples/notebook/notebook_test.go")
        return dict(source="QueryPerformanceCounter", ticks_per_second=hz, original=review.sha(raw),
                    pressure_original=review.sha(pressure), pressure_measured=review.sha(windows_pressure(pressure)),
                    measured=review.sha(windows_driver(raw)), timer=review.sha(TIMER.read_bytes()))
    require(target == "linux/amd64" and hz == 1_000_000_000, "notebook clock platform")
    return dict(source="time.Since", ticks_per_second=hz, original=review.sha(raw), measured=review.sha(raw))


def measure(project, load, target):
    driver = project.cwd / "load_test.go"
    raw = driver.read_bytes()
    require(raw == review.git("show", preview.SOURCE + ":examples/notebook/load_test.go"), "load test changed")
    if target == "windows/amd64":
        # Both executable hashes are already fixed. Only the disposable
        # test copy needs a finer clock than Go's system interrupt ticks.
        fixture = project.cwd / "notebook_test.go"
        original = fixture.read_bytes()
        require(original == review.git("show", preview.SOURCE + ":examples/notebook/notebook_test.go"),
                "pressure test changed")
        fixture.write_bytes(windows_pressure(original))
        with (project.cwd / TIMER.name).open("xb") as f:
            f.write(TIMER.read_bytes())
        driver.write_bytes(windows_driver(raw))
    tests = notebook.exercises(project, load)
    hz = int((load / "frequency").read_bytes()) if target == "windows/amd64" else 1_000_000_000
    timing = clock(target, hz)
    require(review.sha(driver.read_bytes()) == timing["measured"], "load driver drift")
    if target == "windows/amd64":
        require(review.sha(fixture.read_bytes()) == timing["pressure_measured"]
                and review.sha((project.cwd / TIMER.name).read_bytes()) == timing["timer"], "pressure driver drift")
        tests["pressure"]["rejection_ticks"] = int((load / "rejection-ticks").read_bytes())
        check_pressure(tests["pressure"], hz)
    return tests, timing


def exercise(work, project, parent, web_root):
    # Use the pinned runner fixtures and the same browser lookup as the kit
    # lifecycle. Keep tooling's module search path out of the SDK process.
    browser = subprocess.check_output(
        [sys.executable, "-B", "-c", "import accept; print(accept.executable())"],
        cwd=web_root / "tooling", text=True, timeout=30).strip()
    programs = {name: project.build(name) for name in notebook.PROFILES}
    require(project.record["locks"] == parent["checks"]["locks"], "client lock mismatch")
    check_programs(project.record["profiles"], parent["checks"])
    work.mkdir(mode=0o700)
    load = work / "load"
    load.mkdir(mode=0o700)
    (work / "peers").mkdir(mode=0o700)
    tests, timing = measure(project, load, parent["target"])
    result = dict(schema="fons.full-module-notebook/v1", source=parent["source"], target=parent["target"],
                  build=project.record, clock=timing, tests=tests, workload=notebook_checks.workload(load),
                  samples=json.loads((load / "load.json").read_bytes()),
                  peers=notebook_checks.isolation(work / "peers", programs["headless"]),
                  presentation=notebook_checks.browser_trial(work / "editor", programs["web"], browser,
                                                             source=web_root))
    inspect(result, parent)
    return result


def inspect(result, parent):
    module, download, checks = (parent[k] for k in ("module", "download", "checks"))
    require(parent["schema"] == "fons.current-source/v1" and parent["verdict"] == "passed"
            and parent["public_go_freeze"] is False and parent["public_release"] is False
            and result["schema"] == "fons.full-module-notebook/v1"
            and result["source"] == parent["source"] == module["commit"]
            and result["target"] == parent["target"] in ("linux/amd64", "windows/amd64"),
            "wrong SDK or application scope")
    require(result["clock"] == clock(result["target"], result["clock"]["ticks_per_second"]), "load timer")
    if result["target"] == "windows/amd64":
        check_pressure(result["tests"]["pressure"], result["clock"]["ticks_per_second"])
    build = result["build"]
    version = MODULE + " " + module["version"]
    original = review.git("show", preview.SOURCE + ":examples/notebook/go.sum")
    require(build["app"] == preview.SOURCE and build["source_lock"] == review.sha(original)
            and build["sdk"] == module and build["locks"] == checks["locks"]
            and download["module"] == MODULE and download["version"] == module["version"]
            and download["sum"] == module["sum"] and build["sdk_checksums"] == [
                version + " " + module["sum"], version + "/go.mod " + download["mod_sum"]],
            "application module or locks")
    check_programs(build["profiles"], checks)
    review.inspect_load(result)
    review.inspect_peers(result)


def check_programs(profiles, checks):
    require(set(profiles) == set(notebook.PROFILES)
            and profiles["headless"]["sha256"] == checks["programs"]["candidate"]
            and profiles["web"]["sha256"] == checks["programs"]["web"], "application rebuild drift")
    review.inspect_profiles(profiles)


def encode(result):
    # Keep the Go load record's field order for the F3 source digest.
    raw = (json.dumps(result, separators=(",", ":"), allow_nan=False) + "\n").encode()
    require(len(raw) <= 128 * 1024, "oversized application report")
    return raw


def verify(report, parent):
    require(report.is_file() and not report.is_symlink() and report.stat().st_size <= 128 * 1024,
            "expected a regular application report")
    raw = report.read_bytes()
    require(review.sha(raw) == parent["notebook_sha256"], "wrong application digest")
    result = json.loads(raw)
    require(encode(result) == raw, "unexpected report encoding")
    inspect(result, parent)
    return result


if __name__ == "__main__":
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("--parent", type=Path, required=True)
    p.add_argument("--report", type=Path, required=True)
    a = p.parse_args()
    doc = preview.read(a.parent)
    current = doc.get("current", doc)
    r = verify(a.report, current)
    print("Verified independent application", r["source"], r["target"], len(r["samples"]), "load rounds")
