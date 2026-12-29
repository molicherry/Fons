"""Compare repeated activation on Linux amd64. No idle time or cadence gate here."""
import argparse
import json
import os
from pathlib import Path
import platform
import secrets
import shutil
import subprocess
import tempfile

import processors as p

ORDER = ('previous', 'candidate', 'candidate', 'previous')
CYCLES = p.LIFE['cycles_per_period'] // 2


def measure(root, binary, packages):
    ids = p.CHAIN['pipeline']
    first = ids[0]
    root.mkdir()
    app = p.native.Host(root, binary)
    p.seed(app)
    results = dict(single=[], cycles=[])
    expected = {}
    with app.running('--processors'):
        for name in ids:
            app.apply(**packages[name])
            p.native.activate(app, packages[name])
        app.apply(action='bind', mode='pipeline', providers=ids, expected_revision='1')
        seen = {p.inspect_plugin(app, ids)}
        for number in range(1, p.LOAD['repetitions'] + 1):
            for label, count in [('warm', 'warmup_requests'), ('load', 'measured_requests')]:
                results['single'].append(p.burst(app, f'{label}-{number}', 1, p.LOAD[count], expected))
        for i in range(CYCLES):
            blocked = app.window() + secrets.token_hex(16), f'disabled-{i}'
            app.apply(action='disable', plugin_id=first, expected_revision=str(2 + 2*i))
            p.inspect_plugin(app, ids, False)
            app.put(*blocked, p.PAYLOAD, error='DEPENDENCY_BLOCKED')
            p.check_rejected(app, [blocked])
            cpu = sum(p.host_cpu(app))
            start = p.CLOCK()
            p.native.activate(app, packages[first], revision=str(3 + 2*i))
            elapsed = (p.CLOCK() - start)*1000
            cpu_ms = sum(p.host_cpu(app)) - cpu
            gen = p.inspect_plugin(app, ids)
            p.check(gen and gen not in seen, 'stale generation')
            seen.add(gen)
            row = p.burst(app, f'cycle-{i+1}', p.LIFE['concurrency'], p.LIFE['requests_per_cycle'], expected)
            row.update(activation_ms=elapsed, activation_cpu_ms=cpu_ms)
            results['cycles'].append(row)
        results.update(generations=len(seen), effects=p.effects(app, expected),
                       peak_kib=p.process_sample(app, start)['peak_kib'])
    with app.running('--processors'):
        p.inspect_plugin(app, ids)
        p.check(p.effects(app, expected) == results['effects'], 'restart changed effects')
    return results


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--previous', required=True, type=Path)
    parser.add_argument('--out', required=True, type=Path)
    args = parser.parse_args()
    prior, out = args.previous.resolve(), args.out.resolve()
    p.check(platform.system() == 'Linux' and platform.machine() == 'x86_64' and
            not out.is_relative_to(p.ROOT) and not out.exists(), 'expected Linux amd64 and a fresh external file')
    os.chdir(p.ROOT)
    os.environ.update(GOMAXPROCS='4', GOTOOLCHAIN='local', FONS_GO=shutil.which('go'))
    reference = json.loads((p.ROOT/'docs/evidence/f3/amd64-20261224/linux/f2a.json').read_bytes())
    p.check(p.digest(prior) == reference['binaries']['processors']['sha256'], 'previous build')
    with tempfile.TemporaryDirectory(prefix='paired-') as directory:
        path = Path(directory)
        binaries = {'previous': prior, 'candidate': path/'current'}
        subprocess.run(['go', 'build', '-tags', 'fons_wasm', '-trimpath', '-buildvcs=false', '-ldflags=-s -w',
                        '-o', binaries['candidate'], './cmd/fons'], check=True)
        packages = {k: p.native.build(path/k, k.split('.')[-1], k) for k in p.CHAIN['pipeline']}
        pins = {k: v['release'] for k, v in packages.items()}
        p.check(pins == reference['performance']['release_pins'], 'guest drift')
        report = dict(order=ORDER, binaries={k: p.digest(b) for k, b in binaries.items()},
                      budget_sha256=p.digest(p.SPEC), release_pins=pins, runs=[])
        for i, name in enumerate(ORDER):
            print('Measuring', i + 1, name, flush=True)
            run = measure(path/str(i), binaries[name], packages)
            report['runs'].append(dict(build=name, **run))
    # Preserve every round, including outliers. The native gate runs separately.
    with out.open('x', encoding='utf-8') as f:
        json.dump(report, f, indent=2)
        f.write('\n')


if __name__ == '__main__':
    main()
