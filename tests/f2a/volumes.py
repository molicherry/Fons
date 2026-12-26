"""Diagnose Windows A12 write stalls on the same runner, outside acceptance timings."""
import argparse
import json
import os
from pathlib import Path
import runpy
import secrets
import shutil
import subprocess
import tempfile
import time

ROOT = Path(__file__).resolve().parents[2]
A12 = runpy.run_path(str(ROOT / 'tests/f3/processors.py'))
native, check, digest = (A12[k] for k in ('native', 'check', 'digest'))
ORDER = ('temp', 'other', 'other', 'temp', 'other', 'temp', 'temp', 'other')


ROLES = dict(temp=dict(filesystem='NTFS', system=True, runner=False), other=A12['RUNNER_VOLUME'])


def volumes():
    roots = dict(temp=Path(tempfile.gettempdir()).resolve(),
                 other=Path(os.environ['FONS_OTHER_VOLUME']).resolve(strict=True))
    check(roots['temp'].drive.lower() != roots['other'].drive.lower(), 'two volumes required')
    labels = {k: native.winclient.volume_role(path) for k, path in roots.items()}
    check(labels == ROLES, 'system and separate runner drive required')
    return roots, labels


def sync_probe(root):
    # Never touch the deployment. Measure an unrelated file before starting the process.
    block = secrets.token_bytes(4096)
    times = []
    with (root / 'sync.bin').open('xb', buffering=0) as stream:
        for _ in range(256):
            start = time.perf_counter_ns()
            check(stream.write(block) == len(block), 'short write')
            os.fsync(stream.fileno())
            times.append(time.perf_counter_ns() - start)
    return times


class Observed(native.Host):
    traces = None

    def rpc(self, method, params, deadline=3, timings=None):
        if self.traces is None or method != 'command.invoke':
            return super().rpc(method, params, deadline, timings)
        row = {}
        reply = super().rpc(method, params, deadline, row)
        self.traces.append(row)
        return reply


def exercise(binary, directory, result):
    result['write_and_sync_ns'] = sync_probe(directory)
    db = directory / 'test'
    db.mkdir()
    host = Observed(db, binary)
    A12['seed'](host)
    expected = {}
    with host.running():
        result['oversized'] = A12['oversized'](host)
        result['seed'] = A12['effects'](host, expected)
        first = host.window() + secrets.token_hex(16)
        A12['save'](host, first, 'replay')
        expected['replay'] = first
        for name, clients, count in A12['workload_plan']():
            host.traces = []
            row = A12['burst'](host, name, clients, count, expected)
            traces, host.traces = host.traces, None
            check(len(traces) == row['requests'] + row['retried'], 'command sample count')
            if A12['WINDOWS']:
                row['pipe_ms'] = {key: A12['percentiles']([s[key] for s in traces])
                                  for key in ('connect', 'write', 'response')}
            result['groups'].append(row)
        result['committed'] = A12['effects'](host, expected)
        A12['save'](host, first, 'replay')
    with host.running():
        result['reopened'] = A12['effects'](host, expected)
    check(result['committed'] == result['reopened'] and len(expected) == 2017, 'effects or replay')
    result['within_limits'] = all(row['passed'] for row in result['groups'])


def validate(report, commit, parent_hash, program):
    """Check the separate probe without turning it into a second pass criterion for latency."""
    check(report['schema'] == 'fons.windows-store-comparison/v1' and report['complete'] and
          report['commit'] == commit and report['budget_sha256'] == digest(A12['SPEC']) and
          report['f2a_sha256'] == parent_hash and report['program'] == program and
          report['volumes'] == ROLES and tuple(report['order']) == ORDER, 'volume comparison inputs')
    plan = A12['workload_plan']()
    expected = 1 + sum(n for _, _, n in plan)
    end = report['started']
    for arm, run in zip(ORDER, report['runs'], strict=True):
        check(run['arm'] == arm and end <= run['started'] < run['ended'] <= report['ended'],
              'volume order or timing')
        end = run['ended']
        samples = run['write_and_sync_ns']
        check(len(samples) == 256 and all(type(n) is int and n > 0 for n in samples), 'sync sample')
        check(run['oversized'] == A12['OVERSIZED'] and run['seed'] == A12['counts'](0) and
              run['committed'] == run['reopened'] == A12['counts'](expected), 'volume effects')
        A12['check_rounds'](run['groups'], plan, diagnostic=True)
        check(run['within_limits'] is all(g['passed'] for g in run['groups']), 'hidden violation')
        for g in run['groups']:
            check(set(g['pipe_ms']) == {'connect', 'write', 'response'} and
                  all(A12['ordered_ms'](t) for t in g['pipe_ms'].values()), 'pipe telemetry')


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--f2a', type=Path, required=True)
    args = parser.parse_args()
    parent = args.f2a.resolve(strict=True)
    out = parent / 'volumes.json'
    check(A12['WINDOWS'] and native.winclient.check_native(), 'Windows amd64 required')
    check(not out.exists() and not out.is_relative_to(ROOT), 'new external report required')
    os.environ.update(GOMAXPROCS='4', GOTOOLCHAIN='local')
    ref = json.loads((parent / 'run.json').read_bytes())
    revision = subprocess.check_output(['git', 'rev-parse', 'HEAD'], cwd=ROOT, text=True).strip()
    check(ref['commit'] == revision and ref['system'] == 'win32' and ref['verdict'] == 'passed'
          and ref['sources_sha256'] == digest(parent / 'sources.json')
          and json.loads((parent / 'sources.json').read_bytes()) == A12['F2A']['source_index'](),
          'native input mismatch')
    roots, labels = volumes()
    report = dict(schema='fons.windows-store-comparison/v1', commit=revision, volumes=labels,
                  f2a_sha256=digest(parent / 'run.json'), budget_sha256=digest(A12['SPEC']),
                  program=ref['binaries']['default'], order=ORDER, started=A12['now'](),
                  runs=[], complete=False)
    try:
        with tempfile.TemporaryDirectory(prefix='probe-') as build:
            binary = Path(build) / 'host.exe'
            subprocess.run([shutil.which('go'), 'build', '-trimpath', '-buildvcs=false',
                            '-ldflags=-s -w', '-o', binary, './cmd/fons'], cwd=ROOT, check=True, timeout=300)
            check(digest(binary) == report['program']['sha256'], 'unexpected executable')
            for n, arm in enumerate(ORDER):
                result = dict(arm=arm, started=A12['now'](), groups=[])
                report['runs'].append(result)
                with tempfile.TemporaryDirectory(dir=roots[arm], prefix='volume-') as work:
                    exercise(binary, Path(work), result)
                result['ended'] = A12['now']()
                print(n + 1, arm, 'late groups', [r['name'] for r in result['groups'] if not r['passed']],
                      flush=True)
        report.update(complete=True, ended=A12['now']())
        validate(report, revision, digest(parent / 'run.json'), ref['binaries']['default'])
    except BaseException:
        report.update(complete=False, ended=A12['now']())
        raise
    finally:
        A12['F2A']['save'](out, report)


if __name__ == '__main__':
    main()
