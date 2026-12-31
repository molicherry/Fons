"""Compare Host stage intervals with an independent Linux process clock."""

import json
import re
from pathlib import Path
import subprocess
import time


def counter():
    values = dict(line.split() for line in Path("/sys/fs/cgroup/cpu.stat").read_text().splitlines())
    return int(values["nr_throttled"]), int(values["throttled_usec"])


def disk(device):
    if not re.fullmatch(r"[a-zA-Z0-9_-]{1,64}", device):
        raise ValueError("use a whole Linux block device name")
    values = list(map(int, (Path("/sys/block") / device / "stat").read_text().split()))
    # Counts and cumulative milliseconds for completed writes and flushes.
    return tuple(values[i] for i in (4, 7, 15, 16))


def cpu_ticks():
    # user, nice, system, idle, iowait, irq, softirq, steal. Guest time is
    # included in user/nice. Read only the aggregate line.
    with Path("/proc/stat").open() as source:
        name, *values = source.readline().split()
    if name != "cpu" or len(values) < 8:
        raise ValueError("Linux aggregate CPU ticks required")
    return sum(map(int, values[:8])), int(values[7])


def observe(cmd, source, out, env, device=None, *, cpu=False):
    gaps, throttles = [], []
    # The parent never asks the Host, PostgreSQL or Redis to sample anything.
    # Include the build in observation, then select only the guest clock window.
    count, us = counter()
    blocks = []
    if device:
        prev = disk(device)
    cpu_samples = []

    def sample_cpu(now):
        if not cpu_samples or now - cpu_samples[-1][0] >= 100_000_000:
            cpu_samples.append((now, *cpu_ticks()))

    last = sampled = checked = time.monotonic_ns()
    if cpu:
        sample_cpu(last)
    with subprocess.Popen(cmd, env=env, cwd=source) as proc:
        while proc.poll() is None:
            time.sleep(.002)
            now = time.monotonic_ns()
            if now - last >= 10_000_000:
                gaps.append([last, now])
            if now - sampled >= 20_000_000:
                n, current = counter()
                if n != count or current != us:
                    throttles.append([sampled, time.monotonic_ns(), n - count, current - us])
                count, us, sampled = n, current, now
            if device and now - checked >= 10_000_000:
                current = disk(device)
                delta = [b - a for b, a in zip(current, prev)]
                blocks.append([checked, time.monotonic_ns(), *delta])
                checked, prev = now, current
            if cpu:
                sample_cpu(now)
            last = now
        if cpu:
            sample_cpu(time.monotonic_ns())
        if proc.returncode and not (out / "clock.json").is_file():
            raise subprocess.CalledProcessError(proc.returncode, cmd)

    raw = json.loads((out / "clock.json").read_bytes())
    a, b = raw["start"], raw["end"]
    origin = a[1] - (a[0] + a[2]) // 2
    width = max(a[2]-a[0], b[2]-b[0])
    drift = abs(b[1] - (b[0]+b[2])//2 - origin)

    def window(rows):
        return [[lo - origin, hi - origin, *c] for lo, hi, *c in rows
                if lo < origin + b[2] and origin <= hi]

    result = dict(duration_ns=b[2], bracket_ns=width, drift_ns=drift, stages=raw["rows"],
                  gaps=window(gaps), throttles=window(throttles))
    if cpu:
        result["cpu_ticks"] = window((a, b, end - start, y - x)
                                     for (a, start, x), (b, end, y) in zip(cpu_samples, cpu_samples[1:]))
    if device:
        rows = window(blocks)
        result["disk"] = dict(device=device, samples=len(rows),
                              totals=[sum(r[i] for r in rows) for i in range(2, 6)],
                              busy=[r for r in rows if r[3] >= 20 or r[5] >= 10])
    if proc.returncode:
        (out / "failed-clock.json").write_text(json.dumps(result))
        raise subprocess.CalledProcessError(proc.returncode, cmd)
    return result
