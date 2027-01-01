"""Recompute the Linux amd64 observations from an independently obtained CI report directory."""

import argparse
from functools import cache
import math
from pathlib import Path
import re
import runpy
import shutil
import sys
import tempfile

ROOT = Path(__file__).resolve().parents[2]
sys.path[:0] = [str(ROOT / "scripts"), str(ROOT / "tests/f3")]

import ci_volume
import compare_data
import compare_workspace

require, digest = compare_workspace.check, compare_workspace.digest
MAX_REPORT = 8 << 20
SERVICES = dict(server_version_num="170012", server_encoding="UTF8", full_page_writes="on",
                fsync="on", synchronous_commit="on", wal_sync_method="fdatasync")
PROFILES = ("postgres", "sqlite")
MODES = ("f3", "f3-extended")
MANIFESTS = {f"f3/manifest-{p}-{point}.json" for p in PROFILES for point in ("original", "updated")}
REQUIRED = MANIFESTS | {"before.json", "after.json", "postgres.json", "volume.json", "paired.json",
                       "f2/report.json", "f2/sources.json", "f3/report.json", "f3-extended/report.json"}
REQUIRED |= {f"{mode}/lifecycle-{p}{mode[2:]}.json" for p in PROFILES for mode in MODES}
PROCESSORS = {"before.json", "after.json", "f1/run.json", "f1-metrics.json", "f2a/run.json",
              "f2a/sources.json", "processors.json", "processors-extended.json"}
TIMINGS = {"before.json", "after.json", "postgres.json", "clock.json", "inverted.json"}


def read(path):
    return ci_volume.read(path, limit=MAX_REPORT)


@cache
def native_review():
    # The offline inventory and timing checks only require the standard
    # library. Full F2 and F3 acceptance still needs the schema validator.
    return runpy.run_path(str(ROOT / "scripts/review-f3.py"))


def has_wal(folder):
    # suites() checks this inventory against Git. Older revisions predate
    # WAL observation and must still reproduce their own settings.
    return "tests/f3/paired_wal.py" in read(folder / "f2/sources.json")


def inventory(folder, revision, run, attempt, *, timings=False, processors=False, waves=False):
    require(not (timings and processors) and (not waves or processors), "ambiguous suite")
    expected = PROCESSORS if processors else TIMINGS if timings else REQUIRED
    paths = list(folder.rglob("*"))
    require(not folder.is_symlink() and not any(p.is_symlink() for p in paths)
            and {p.relative_to(folder).as_posix() for p in paths if not p.is_dir()} == expected | {"run.json"}
            and all(p.is_file() and 0 < p.stat().st_size <= MAX_REPORT for p in paths if not p.is_dir()),
            "incomplete or unexpected input files")
    row = read(folder / "run.json")
    if waves:
        require(isinstance(row.get("device"), str) and re.fullmatch(r"[a-zA-Z0-9_-]{1,64}", row["device"]),
                "wave device")
    elif processors:
        require("device" not in row, "unexpected wave device")
    schema = ("fons.linux-processor-waves/1" if waves else
              "fons.linux-processors/1" if processors else
              "fons.linux-timings/1" if timings else "fons.linux-endurance/2")
    require(all(type(n) is int for n in (row["run"], row["attempt"], row["exit"], run, attempt))
            and row["schema"] == schema and row["measured"] == revision
            and re.fullmatch("[0-9a-f]{40}", revision) and row["run"] == run > 0 and row["attempt"] == attempt > 0
            and row["files"] == {p: digest(folder / p) for p in expected}, "report identity or bytes")
    require(row["clean"] is True and row["exit"] == 0 and row["machine"] == "x86_64"
            and row["network"] == "none" and row["python"].startswith("3.12.") and "14.2.0" in row["cc"]
            and "Debian GNU/Linux 13" in row["distribution"], "unexpected platform")
    if not processors:
        settings = dict(SERVICES, track_wal_io_timing="on") if timings or has_wal(folder) else SERVICES
        require(read(folder / "postgres.json") == settings, "unexpected durability settings")
    return row


def disk(folder):
    probe = ci_volume.read(folder / "volume.json")
    require(probe["profile"] == "pressure" and probe["system"] == "linux"
            and probe["filesystem"] in ("ext4", "xfs"), "volume profile")
    check_smoke(folder, probe["filesystem"])
    return ci_volume.validate(probe)


def check_smoke(folder, filesystem):
    require(filesystem in ("ext4", "xfs"), "selected filesystem")
    for name in ("before", "after"):
        row = read(folder / (name + ".json"))["selected"]
        samples = row["append_and_fdatasync_ns"]
        require(row["filesystem"] == filesystem and row["append_bytes"] == 4096
                and len(samples) == 64 and all(type(n) is int and n > 0 for n in samples), "storage observation")


def processor_inputs(base, parent, reference, revision):
    """Match the tested programs to the reviewed Linux builds before inspecting the loads."""
    go = "go version go1.26.0 linux/amd64"
    require(base["base_commit"] == revision and base["dirty"] is False and base["verdict"] == "passed"
            and base["environment"]["os"] == "linux" and base["environment"]["architecture"] == "x64"
            and base["environment"]["go"] == go and base["tests"]["passed"] > 0
            and base["tests"]["failed"] == base["tests"]["skipped"] == 0, "F1 result")
    require(parent["commit"] == revision and parent["go"] == go and parent["arch"] == "x86_64"
            and parent["system"] == "linux" and parent["verdict"] == "passed" and parent["budget_runs"] == 3
            and reference["verdict"] == "passed" and parent["binaries"] == reference["binaries"]
            and parent["recovery"]["previous_binary"] == reference["recovery"]["previous_binary"]
            and parent["required_tests"] == reference["required_tests"], "F2a result or program pins")
    for key in ("profile_sha256", "schema_sha256", "vectors_sha256", "guest_sha256", "initial_memory_sha256"):
        require(parent["abi"][key] == reference["abi"][key], "processor ABI")
    # The shared processor reviewer checks measurements. Also bind the cost guest to the reviewed build.
    require(all(parent["invocation_costs"][k]["guest_pin"] == reference["invocation_costs"][k]["guest_pin"]
                for k in ("wasm1", "wasm3")), "processor invocation guest")
    for trial in (parent["performance"], *parent["repeat_performance"], parent["previous_performance"]):
        require(trial["release_pins"] == reference["performance"]["release_pins"]
                and trial["exported_pins_match"] is True, "guest release pins")
    steps = ["go-tests", "go-vet", "linux-amd64-build", "windows-amd64-build", "windows-amd64-tests-build"]
    for report, expected in ((base, steps), (parent, [c["id"] for c in reference["commands"]])):
        require([c["id"] for c in report["commands"]] == expected
                and all(type(c["exit_code"]) is int and c["exit_code"] == 0
                        and re.fullmatch("[0-9a-f]{64}", c["log_sha256"]) for c in report["commands"]),
                "build steps")


def verify_processors(folder, revision, run, attempt, *, waves=False):
    index = inventory(folder, revision, run, attempt, processors=True, waves=waves)
    check_smoke(folder, read(folder / "before.json")["selected"]["filesystem"])
    review = native_review()
    base = read(folder / "f1/run.json")
    parent = read(folder / "f2a/run.json")
    reference = read(ROOT / "docs/evidence/f3/amd64-preview-20261227/linux/f2a.json")
    processor_inputs(base, parent, reference, revision)
    original, _ = review["sources"](revision)
    sources = read(folder / "f2a/sources.json")
    require(base["sources"] and sources == review["LOAD"]["F2A"]["source_index"]()
            and all(original.get(k) == v for table in (sources, base["sources"]) for k, v in table.items())
            and parent["sources_sha256"] == index["files"]["f2a/sources.json"], "processor sources")
    review["processors"](folder, base, parent, False)
    for name, mode in (("processors.json", "short"), ("processors-extended.json", "extended")):
        row = read(folder / name)
        require(row["f2a_sha256"] == index["files"]["f2a/run.json"] and row["mode"] == mode
                and row["release_pins"] == parent["performance"]["release_pins"]
                and all(row[k] == parent[k] for k in ("commit", "go", "binaries", "sources_sha256",
                                                      "system", "verdict")), "processor load identity")
        review["LOAD"]["validate"](row, wave_device=index["device"] if waves else None)
        print("Verified", mode, "processor cycles", len(row["profiles"]["pipeline"]["lifecycle"]["cycles"]))
    require(inventory(folder, revision, run, attempt, processors=True, waves=waves) == index,
            "observations changed")


def phase_ticks(run):
    # Start("seed") establishes the clock origin. JSON is written with
    # sorted keys, so iterating the map would put seed after drain.
    clock = run["clock"]
    margin = 10_000_000  # same tolerance as wake_intervals
    start = 0
    windows, totals = {}, {}
    for phase in ("seed", "c1", "c8", "c32", "drain"):
        end = start + round(run["phases"][phase]["seconds"] * 1e9)
        windows[phase] = start, end
        total = stolen = 0
        for a, b, ticks, lost in clock["cpu_ticks"]:
            if a >= start + margin and b <= end - margin:
                total += ticks
                stolen += lost
        totals[phase] = total, stolen
        start = end
    # Background operations can cross a transition. All foreground writes
    # finish before the driver starts the next group.
    for phase, kind, at, ns in clock["stages"]:
        if kind == "publish_wait" or kind.startswith("record_commit_"):
            left, right = windows[phase]
            require(phase != "drain" and left - margin <= at and at + ns <= right + margin,
                    "publisher outside its phase")
    return totals


def verify_timings(folder, revision, run, attempt):
    index = inventory(folder, revision, run, attempt, timings=True)
    check_smoke(folder, read(folder / "before.json")["selected"]["filesystem"])
    device = index["device"]
    require(re.fullmatch(r"[a-zA-Z0-9_-]{1,64}", device), "expected Linux block device")
    pins = read(ROOT / "docs/evidence/f3/amd64-20261224/linux/f2.json")["artifacts"]
    native = dict(commit=revision, budget_sha256=digest(ROOT / "tests/f3/budget.json"),
                  commit_limit=compare_workspace.commit_limit(revision))
    seen = set()
    for name, inverted in (("clock", False), ("inverted", True)):
        data = read(folder / (name + ".json"))
        compare_workspace.REVIEW["long_http"](data, native, pins, mainline=True, inverted=inverted)
        for row in data["runs"]:
            require(row["clock"]["disk"]["device"] == device, "device mismatch")
            # All sixteen processes have independently measured intervals.
            elapsed = tuple(batch["seconds"] for batch in row["load"])
            require(elapsed not in seen, "reused timing process")
            seen.add(elapsed)
            print(name, row["profile"], row["build"], "phase CPU ticks (total, stolen)", phase_ticks(row))
    require(len(seen) == 16 and inventory(folder, revision, run, attempt, timings=True) == index,
            "incomplete or changed timings")
    print("Verified both diagnostic orders for", revision)


def suites(folder, revision):
    review = native_review()
    original, sources = review["sources"](revision)
    require(read(folder / "f2/sources.json") == sources and "internal/core/write_group.go" in sources
            and "tests/f3/rotated_keys_test.go" in sources, "source inventory")
    reports = {k: read(folder / k / "report.json") for k in ("f2", *MODES)}
    app = reports["f2"]
    require(app["sources_sha256"] == digest(folder / "f2/sources.json")
            and all(original["docs/"+k] == v for k, v in app["specifications"].items())
            and app["services"]["postgres"].split()[0] == "17.12" and "v=8.0.2 " in app["services"]["redis"],
            "workspace fixtures")
    review["workspace"](app, False)
    for r in reports.values():
        require(r["commit"] == revision and r["system"] == "linux" and r["arch"] == "x86_64"
                and r["go"] == "go version go1.26.0 linux/amd64" and r["gomaxprocs"] == 4
                and r["machine"] == app["machine"] and r["verdict"] == "passed" and r["commands"]
                and all(c["exit_code"] == 0 for c in r["commands"]), "native test identity")
    cycles = {}
    # Reuse the original F3 checker with its canonical input names.
    with tempfile.TemporaryDirectory() as tmp:
        target = Path(tmp) / "linux"
        target.mkdir()
        shutil.copyfile(folder / "f2/report.json", target / "f2.json")
        for key in MANIFESTS:
            shutil.copyfile(folder / key, target / Path(key).name)
        for mode in MODES:
            r = reports[mode]
            review["recovery"](target, r, app, False, mode == "f3-extended", sources)
            for key, row in r["lifecycles"].items():
                require(read(folder / mode / ("lifecycle-" + key + ".json")) == row, "lifecycle mismatch")
                calls = sorted(v for group in row["cycle_us"] for v in group)
                cycles[key] = dict(cycles=row["cycles"], p99_us=calls[math.ceil(.99*len(calls))-1], max_us=calls[-1])
    return cycles


def verify(folder, revision, run, attempt):
    index = inventory(folder, revision, run, attempt)
    volume = disk(folder)
    cycles = suites(folder, revision)
    pairs = read(folder / "paired.json")
    wal = has_wal(folder)
    compare_data.validate(pairs, "mainline", folder / "f2/report.json", native_review()["smoke"], require_wal=wal)
    if wal:
        print("Cluster WAL medians", pairs["wal"]["medians"])
    require(inventory(folder, revision, run, attempt) == index, "observations changed")
    print("Verified F2, F3 and all", len(pairs["runs"]), "paired HTTP processes for", revision)
    print("Lifecycle observations", cycles)
    print("Independent disk probe requires review", volume["review_required"])


if __name__ == "__main__":
    cli = argparse.ArgumentParser(description=__doc__)
    cli.add_argument("--reports", required=True, type=Path)
    cli.add_argument("--revision", required=True)
    cli.add_argument("--run", required=True, type=int)
    cli.add_argument("--attempt", required=True, type=int)
    mode = cli.add_mutually_exclusive_group()
    mode.add_argument("--timings", action="store_true", help="verify a separate instrumented diagnostic")
    mode.add_argument("--processors", action="store_true", help="check pinned F1, F2a and both processor runs")
    mode.add_argument("--processor-waves", action="store_true", help="verify instrumented Linux processor waves")
    args = cli.parse_args()
    identity = (args.reports, args.revision, args.run, args.attempt)
    if args.processors or args.processor_waves:
        verify_processors(*identity, waves=args.processor_waves)
    elif args.timings:
        verify_timings(*identity)
    else:
        verify(*identity)
