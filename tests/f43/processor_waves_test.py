"""A Linux observer can explain a cycle. Its report cannot satisfy the native gate."""

from copy import deepcopy
import json
import os
from pathlib import Path
import runpy
import sys
import tempfile
from types import SimpleNamespace
import unittest
from unittest.mock import patch

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "tests/f3"))
import processor_waves as waves

driver = runpy.run_path(str(ROOT / "tests/f3/processors.py"))


class WaveTest(unittest.TestCase):
    def sample(self):
        zero = {k: 0 for k in waves.COUNTERS}
        with patch.object(waves, 'block_device', return_value=Path('stat')), \
             patch.object(waves.os, 'sysconf', return_value=100, create=True):
            sampler = waves.Sampler(None, 'test0')
        calls = []
        for i in range(8):
            start = 1 + i / 10
            replies = [(start + .002 + (i + j)/1000, 1 + i + j) for j in range(8)]
            with patch.object(waves, 'counters', return_value=zero | {'writes': 8}), \
                 patch.object(waves.time, 'perf_counter', return_value=start + .020):
                calls.append(sampler.after(1, (start, zero), start + .001, replies, 1))
        elapsed = (calls[-1]['release_ns'] + calls[-1]['calls_ns'][-1][0] - calls[0]['release_ns'])/1e9
        timing = dict(waves=calls, slowest_wave=8, reply_offsets_ms=list(range(8, 16)),
                      user_ms=20, kernel_ms=10)
        return dict(clients=8, accepted=64, requests=64, seconds=elapsed, timing=timing,
                    success_ms=driver['percentiles']([1+i+j for i in range(8) for j in range(8)]))

    def test_recalculate_from_windows(self):
        meta = dict(device='test0', ticks_per_second=100)
        row = self.sample()
        waves.validate(meta, 'test0', row)
        self.assertEqual(row['timing']['waves'][1]['delta']['writes'], 8)
        for device in ('', '../test0', 'test1', 'x'*65):
            with self.assertRaises(ValueError):
                waves.validate(meta, device, row)
        for hz in (-1, True, 0):
            with self.assertRaises(ValueError):
                waves.validate(meta | {'ticks_per_second': hz}, 'test0', row)
        for change in (lambda w: w.pop(), lambda w: w.reverse(),
                       lambda w: w[2].update(start_ns=w[1]['release_ns']),
                       lambda w: w[2].update(stop_ns=w[2]['release_ns']+1),
                       lambda w: w[2]['delta'].pop('writes'),
                       lambda w: w[2]['delta'].update(user_ticks=4),
                       lambda w: w[2]['delta'].update(writes=-1),
                       lambda w: w[2]['delta'].update(flushes=False),
                       lambda w: w[2]['calls_ns'].pop(),
                       lambda w: w[2]['calls_ns'][0].__setitem__(1, 10**9),
                       lambda w: w[7]['calls_ns'][7].__setitem__(1, 1)):
            bad = deepcopy(row)
            change(bad['timing']['waves'])
            with self.assertRaises(ValueError):
                waves.validate(meta, 'test0', bad)
        for change in (lambda q: q.update(seconds=q['seconds']+.001),
                       lambda q: q['timing'].update(slowest_wave=7),
                       lambda q: q['timing']['reply_offsets_ms'].__setitem__(1, 8),
                       lambda q: q['success_ms'].update(p95_ms=1)):
            bad = deepcopy(row)
            change(bad)
            with self.assertRaises(ValueError):
                waves.validate(meta, 'test0', bad)

    @unittest.skipUnless(sys.platform == 'linux', 'Linux block devices')
    def test_selected_partition(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            dev = root.stat().st_dev
            tree = root / 'sys'
            parent = tree / 'block' / 'test0'
            child = parent / 'test0p1'
            child.mkdir(parents=True)
            (child / 'partition').touch()
            (tree / 'block' / 'other').mkdir()
            address = tree / 'dev/block' / f'{os.major(dev)}:{os.minor(dev)}'
            address.parent.mkdir(parents=True)
            address.symlink_to(child)
            with patch.object(waves, 'Path', side_effect=lambda s: root / s.lstrip('/')):
                self.assertEqual(waves.block_device(root, 'test0'), parent / 'stat')
                with self.assertRaises(ValueError):
                    waves.block_device(root, 'other')

    def test_real_barriers(self):
        def invoke(method, params, deadline):
            value = dict(record_id=params['input']['record_id'], revision='1', text=driver['PAYLOAD'].upper())
            return dict(ok=True, result=dict(operation_id=params['operation_id'], outcome='succeeded', value=value))

        app = SimpleNamespace(process=SimpleNamespace(pid=1), rpc=invoke, window=lambda: 'private-id')
        with patch.object(waves, 'block_device', return_value=Path('stat')), \
             patch.object(waves.os, 'sysconf', return_value=100, create=True), \
             patch.object(waves, 'counters', return_value={k: 0 for k in waves.COUNTERS}), \
             patch.dict(driver['burst'].__globals__, host_cpu=lambda _: (0., 0.)):
            sampler = waves.Sampler(None, 'test0')
            trial = driver['burst'](app, 'cycle-1', 8, 64, {}, sampler=sampler)
            plain = driver['burst'](app, 'cycle-1', 8, 64, {})
        self.assertNotIn('waves', plain['timing'])
        self.assertNotIn('private-id', json.dumps(trial))
        driver['check_rounds']([trial], [('cycle-1', 8, 64)], diagnostic=True)
        waves.validate(sampler.metadata, 'test0', trial)

    def test_report_modes(self):
        report = json.loads((ROOT / 'docs/evidence/f3/amd64-preview-20261227/linux/processors.json').read_bytes())
        driver['validate'](report)
        with self.assertRaises(AssertionError):
            driver['validate'](report, wave_device='test0')
        cycles = report['profiles']['pipeline']['lifecycle']['cycles']
        cycles[0]['timing']['waves'] = []
        with self.assertRaisesRegex(AssertionError, 'unexpected wave observer'):
            driver['validate'](report)
        for row in cycles:
            row.update(self.sample())
            row['accepted_per_second'] = 64 / row['seconds']
        report.update(schema=waves.SCHEMA, wave_clock=dict(device='test0', ticks_per_second=100))
        driver['validate'](report, wave_device='test0')
        with self.assertRaises(AssertionError):
            driver['validate'](report)
        with self.assertRaises(ValueError):
            driver['validate'](report, wave_device='test1')
