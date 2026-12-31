"""Measure synchronous writes on one preselected volume. This does not qualify an application."""

import argparse
import ctypes
import hashlib
import json
import math
import os
from pathlib import Path
import platform
import subprocess
import tempfile
import time

ROOT = Path(__file__).resolve().parents[1]
BUDGET = (ROOT / "tests/f3/budget.json").read_bytes()
LOAD = json.loads(BUDGET)["load"]
LIFE = json.loads(BUDGET)["lifecycle"]
NS = 1_000_000
BLOCK = 8192
SIZE = 16 << 20
WRITES = LIFE["writes_per_cycle"]
SECONDS = LIFE["extended_linux_phase_seconds"]
PERIOD = {"smoke": 0, "cycle": LIFE["cycle_ms"], "pressure": 250}
FILESYSTEMS = {"linux": ("ext4", "xfs", "overlay"), "windows": ("NTFS",)}


def require(ok, message):
    if not ok:
        raise ValueError(message)


def volume(parent):
    system = platform.system().lower()
    require(system in FILESYSTEMS and platform.machine().lower() in ("amd64", "x86_64")
            and ctypes.sizeof(ctypes.c_void_p) == 8 and parent.is_dir(), "use a local amd64 directory")
    if system == "linux":
        fs = subprocess.check_output(["findmnt", "-n", "-o", "FSTYPE", "-T", parent], text=True).strip()
    else:
        k = ctypes.WinDLL("kernel32", use_last_error=True)
        mount = ctypes.create_unicode_buffer(32768)
        kind = ctypes.create_unicode_buffer(32)
        require(k.GetVolumePathNameW(str(parent), mount, len(mount))
                and k.GetDriveTypeW(mount) == 3
                and k.GetVolumeInformationW(mount, None, 0, None, None, None, kind, len(kind)),
                "fixed Windows volume required")
        fs = kind.value
    require(fs in FILESYSTEMS[system], "unsupported filesystem or memory disk")
    return system, fs


def shape(profile, system, fs):
    period = PERIOD[profile]
    return dict(schema="fons.volume-probe/v1", scope="diagnostic-only", system=system, arch="amd64",
                filesystem=fs, sync="fdatasync" if system == "linux" else "fsync",
                budget_sha256=hashlib.sha256(BUDGET).hexdigest(), profile=profile, period_ms=period,
                limit=SECONDS * 1000 // period if period else 64, file_bytes=SIZE,
                writes_per_burst=WRITES, write_bytes=BLOCK)


def summarize(bursts, limit):
    def stats(values):
        x = sorted(values)
        return {k: x[math.ceil(len(x)*p/100)-1]
                for k, p in (("p50", 50), ("p95", 95), ("p99", 99), ("max", 100))}
    totals = [row[1] for row in bursts]
    limits = [100, 250, LOAD["p95_ms"], LOAD["p99_ms"]]
    return dict(write_ns=stats(w for _, _, calls in bursts for w, _ in calls),
                sync_ns=stats(s for _, _, calls in bursts for _, s in calls),
                burst_ns=stats(totals),
                bursts_ge_ms={str(n): sum(t >= n*NS for t in totals) for n in limits},
                missing=limit-len(bursts),
                review_required=(max(totals) >= LOAD["p95_ms"]*NS
                                 or len(bursts) < LIFE["minimum_cycles_fraction"]*limit))


def validate(doc):
    def number(v):
        return type(v) is int and 0 <= v < 1 << 63
    data = dict(doc)
    rows = data.pop("bursts")
    summary = data.pop("summary")
    elapsed = data.pop("elapsed_ns")
    system, fs, profile = data["system"], data["filesystem"], data["profile"]
    require(system in FILESYSTEMS and fs in FILESYSTEMS[system] and profile in PERIOD, "invalid probe configuration")
    expected = shape(profile, system, fs)
    require(json.dumps(expected, sort_keys=True) == json.dumps(data, sort_keys=True), "probe or budget drift")
    require(number(elapsed) and isinstance(rows, list) and 0 < len(rows) <= data["limit"], "incomplete probe")
    period = PERIOD[profile]*NS
    prev, end = -period, 0
    for start, total, calls in rows:
        require(number(start) and start >= max(prev+period, end) and number(total) and total > 0
                and (not period or start < SECONDS*1000*NS), "invalid burst clock")
        require(len(calls) == WRITES and all(number(w) and number(s) for w, s in calls)
                and sum(w+s for w, s in calls) <= total, "invalid write timings")
        prev, end = start, start+total
    require(end <= elapsed and (elapsed >= SECONDS*1000*NS if period else len(rows) == data["limit"]),
            "probe ended early")
    require(json.dumps(summary, sort_keys=True) == json.dumps(summarize(rows, data["limit"]), sort_keys=True), "summary mismatch")
    return summary


def measure(parent, profile):
    parent = parent.resolve(strict=True)
    doc = shape(profile, *volume(parent))
    sync = getattr(os, doc["sync"])
    period = doc["period_ms"] * NS
    rows = []
    with tempfile.TemporaryDirectory(prefix=".fons-volume-", dir=parent) as scratch:
        with (Path(scratch) / "probe").open("xb", buffering=0) as f:
            for _ in range(SIZE >> 20):
                require(f.write(os.urandom(1 << 20)) == 1 << 20, "short prefill")
            sync(f.fileno())
            begin = time.perf_counter_ns()
            deadline = begin + SECONDS * 1000 * NS
            for n in range(doc["limit"]):
                f.seek(n * WRITES * BLOCK % SIZE)
                payload = [os.urandom(BLOCK) for _ in range(WRITES)]
                calls = []
                start = time.perf_counter_ns()
                if period and start >= deadline:
                    break
                for block in payload:
                    a = time.perf_counter_ns()
                    require(f.write(block) == BLOCK, "short probe write")
                    b = time.perf_counter_ns()
                    sync(f.fileno())
                    calls.append([b-a, time.perf_counter_ns()-b])
                rows.append([start-begin, time.perf_counter_ns()-start, calls])
                # Anchor to the last actual start, never catch up after a stall.
                while (left := min(start+period, deadline)-time.perf_counter_ns()) > 0:
                    time.sleep(left/1e9)
            doc.update(elapsed_ns=time.perf_counter_ns()-begin, bursts=rows, summary=summarize(rows, doc["limit"]))
    validate(doc)
    return doc


def read(path, *, limit=4 << 20):
    def unique(pairs):
        result = dict(pairs)
        require(len(result) == len(pairs), "duplicate report key")
        return result
    require(path.is_file() and path.stat().st_size <= limit, "unexpected report size")
    return json.loads(path.read_bytes(), object_pairs_hook=unique)


def main():
    p = argparse.ArgumentParser(description=__doc__)
    choice = p.add_mutually_exclusive_group(required=True)
    choice.add_argument("--directory", type=Path, help="existing scratch directory on the selected volume")
    choice.add_argument("--verify", type=Path, help="check an existing report without writing")
    p.add_argument("--profile", choices=PERIOD, help="smoke (64 bursts), cycle or pressure (30 min)")
    p.add_argument("--out", type=Path, help="new report file")
    p.add_argument("--fail-on-stall", action="store_true", help="exit 3 for a 1s burst or less than 95% coverage")
    a = p.parse_args()
    if a.directory:
        require(a.out and a.out.parent.is_dir() and not os.path.lexists(a.out), "use a fresh output file")
        doc = measure(a.directory, a.profile or "smoke")
        with a.out.open("x", encoding="utf-8") as f:
            json.dump(doc, f, allow_nan=False, separators=(",", ":"))
            f.write("\n")
    else:
        require(not a.out and not a.profile, "verification accepts no profile or output")
        doc = read(a.verify)
    summary = validate(doc)
    print(json.dumps(dict(profile=doc["profile"], bursts=len(doc["bursts"]), scope=doc["scope"], **summary)))
    if a.fail_on_stall and summary["review_required"]:
        raise SystemExit(3)


if __name__ == "__main__":
    main()
