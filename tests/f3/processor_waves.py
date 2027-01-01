"""Optional Linux processor diagnostic. No payloads, request IDs or absolute times."""

import math
import os
from pathlib import Path
import re
import time


SCHEMA = 'fons.processor-waves/v1'
COUNTERS = {'user_ticks', 'kernel_ticks', 'cpu_ticks', 'steal_ticks', 'throttled_us', 'write_calls', 'write_bytes',
            'active_ms', 'writes', 'write_ms', 'flushes', 'flush_ms'}


def require(ok):
    if not ok:
        raise ValueError('invalid processor wave observation')


def check_device(name):
    require(isinstance(name, str) and re.fullmatch(r'[a-zA-Z0-9_-]{1,64}', name))


def block_device(directory, name):
    check_device(name)
    dev = directory.stat().st_dev
    node = (Path('/sys/dev/block') / f'{os.major(dev)}:{os.minor(dev)}').resolve(strict=True)
    if (node / 'partition').is_file():
        node = node.parent
    require(node == (Path('/sys/block') / name).resolve(strict=True))
    return node / 'stat'


def counters(pid, device):
    # The process name in /proc/pid/stat can itself contain spaces and parentheses.
    proc = (Path('/proc') / str(pid) / 'stat').read_bytes().rsplit(b') ', 1)[1].split()
    io = dict(row.split() for row in (Path('/proc') / str(pid) / 'io').read_bytes().splitlines())
    with open('/proc/stat', 'rb') as f:
        cpu = f.readline().split()
    group = dict(row.split() for row in Path('/sys/fs/cgroup/cpu.stat').read_bytes().splitlines())
    disk = device.read_bytes().split()
    require(cpu[0] == b'cpu' and len(cpu) >= 9 and len(disk) >= 17)
    return dict(user_ticks=int(proc[11]), kernel_ticks=int(proc[12]),
                write_calls=int(io[b'syscw:']), write_bytes=int(io[b'write_bytes:']),
                # Linux iowait may decrease. Exclude it from cumulative tick counts.
                cpu_ticks=sum(map(int, cpu[1:5]+cpu[6:9])), steal_ticks=int(cpu[8]),
                throttled_us=int(group[b'throttled_usec']), active_ms=int(disk[9]),
                writes=int(disk[4]), write_ms=int(disk[7]), flushes=int(disk[15]),
                flush_ms=int(disk[16]))


class Sampler:
    def __init__(self, directory, name):
        self.device = block_device(directory, name)
        self.metadata = dict(device=name, ticks_per_second=os.sysconf('SC_CLK_TCK'))

    def before(self, pid):
        start = time.perf_counter()
        return start, counters(pid, self.device)

    def after(self, pid, before, release, replies, origin):
        end = counters(pid, self.device)
        stop = time.perf_counter()
        start, initial = before
        # Offsets describe the existing barrier and client clocks. No recalibration.
        calls = sorted([round((reply[0] - release)*1e9), round(reply[1]*1e6)] for reply in replies)
        return dict(start_ns=round((start-origin)*1e9), release_ns=round((release-origin)*1e9),
                    stop_ns=round((stop-origin)*1e9), calls_ns=calls,
                    delta={k: end[k]-initial[k] for k in end})


def natural(n):
    return type(n) is int and 0 <= n < 1 << 63


def validate(meta, device, row):
    """Reconstruct a cycle from its eight wave windows and all 64 call durations."""
    check_device(device)
    require(set(meta) == {'device', 'ticks_per_second'} and meta['device'] == device)
    hz = meta['ticks_per_second']
    require(natural(hz) and hz > 0 and row['clients'] == 8 and row['requests'] == row['accepted'] == 64)
    timing = row['timing']
    waves = timing['waves']
    require(isinstance(waves, list) and len(waves) == 8 and waves[0]['start_ns'] == 0)
    previous = 0
    durations = []
    for wave in waves:
        require(set(wave) == {'start_ns', 'release_ns', 'stop_ns', 'delta', 'calls_ns'})
        start, release, stop = (wave[k] for k in ('start_ns', 'release_ns', 'stop_ns'))
        require(all(map(natural, (start, release, stop))) and previous <= start <= release < stop)
        previous = stop
        delta = wave['delta']
        require(set(delta) == COUNTERS and all(map(natural, delta.values()))
                and delta['steal_ticks'] <= delta['cpu_ticks'])
        calls = wave['calls_ns']
        require(isinstance(calls, list) and len(calls) == 8 and calls == sorted(calls))
        for offset, duration in calls:
            require(natural(offset) and natural(duration) and 0 < duration <= offset
                    and release+offset <= stop+1)
            durations.append(duration)
    # All deltas lie inside the existing cycle CPU measurement. Between-wave
    # gaps may add CPU time to the whole-cycle measurement only.
    for key in ('user', 'kernel'):
        ticks = sum(w['delta'][key+'_ticks'] for w in waves)
        require(ticks * 1000 / hz <= timing[key+'_ms'] + 1e-6)
    durations.sort()
    for p in (50, 95, 99, 100):
        observed = durations[math.ceil(p*len(durations)/100)-1]
        require(abs(row['success_ms'][f'p{p}_ms'] * 1e6 - observed) <= 1)
    last = waves[-1]['release_ns'] + waves[-1]['calls_ns'][-1][0]
    require(abs(row['seconds']*1e9 - (last-waves[0]['release_ns'])) <= 2)
    require(type(timing['slowest_wave']) is int and 1 <= timing['slowest_wave'] <= len(waves))
    worst = waves[timing['slowest_wave']-1]['calls_ns']
    require(worst[-1][0] == max(w['calls_ns'][-1][0] for w in waves))
    for (offset, _), ms in zip(worst, timing['reply_offsets_ms'], strict=True):
        require(abs(ms*1e6 - offset) <= 1)
