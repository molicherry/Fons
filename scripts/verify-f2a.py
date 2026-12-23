"""Verify the optional processor profile on Linux amd64 with Go 1.26.0."""
import argparse
from datetime import datetime, timezone
import hashlib
import json
import os
from pathlib import Path
import platform
import shutil
from statistics import median
import subprocess
import sys
import tempfile
import time

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT / 'tests' / 'f2a'))
import native
import recovery

SOURCES = ('cmd', 'examples', 'internal', 'tests', 'scripts')
TAG = 'fons_wasm'


def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def source_index():
    paths = [ROOT / p for p in ('go.mod', 'go.sum', 'package.json')]
    for folder in SOURCES:
        paths.extend(p for p in (ROOT / folder).rglob('*') if p.is_file() and
                     (p.suffix in ('.go', '.sql', '.json', '.py', '.mod', '.sum')))
    return {p.relative_to(ROOT).as_posix(): digest(p) for p in sorted(paths)}


def save(path, data):
    path.write_text(json.dumps(data, indent=2) + '\n', encoding='utf-8')


def timestamp():
    return datetime.now(timezone.utc).isoformat()


def default_metrics(log):
    """Keep the original Go client separate from the three Python-client rows."""
    runs = [json.JSONDecoder().raw_decode(raw)[0] for raw in log.read_text().split('F1_METRICS ')[1:]]
    budget = digest(ROOT / 'tests/f1/budgets.json')
    native.check(len(runs) == 7 and all(m['passed'] and m['budgets_sha256'] == budget for m in runs),
                 'missing F1 default runs or changed budget')
    keys = ['p50_ms', 'p95_ms', 'p99_ms', 'throughput_per_second', 'max_rss_kib', 'errors']
    return dict(budgets_sha256=budget, workload=runs[0]['workload'],
                medians={key: median(m[key] for m in runs) for key in keys},
                runs=[{key: m[key] for key in keys} for m in runs])


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--go', default=os.environ.get('FONS_GO', 'go'))
    parser.add_argument('--out', type=Path, help='New or empty evidence directory outside source directories')
    args = parser.parse_args()
    out = args.out.resolve() if args.out else Path(tempfile.mkdtemp(prefix='fons-f2a-')).resolve()
    if any(ROOT / name in (out, *out.parents) for name in SOURCES) or (
            out.exists() and (not out.is_dir() or any(out.iterdir()))):
        parser.error('--out must be new or empty and outside source directories')
    out.mkdir(parents=True, exist_ok=True)
    go = shutil.which(args.go)
    if not go:
        parser.error('Go 1.26.0 required')
    go = str(Path(go).resolve())
    os.environ.update(GOTOOLCHAIN='local', FONS_GO=go, PATH=str(Path(go).parent) + os.pathsep + os.environ['PATH'])
    print('F2a evidence', out, flush=True)
    os.chdir(ROOT)
    report = dict(version=1, scope='Optional local processors, native Linux amd64', started_at=timestamp(),
                  kernel=platform.release(), arch=platform.machine(), python=platform.python_version(),
                  logical_cpus=os.cpu_count(), commands=[], binaries={}, verdict='failed')

    def run(name, *argv):
        log = out / (name + '.log')
        print('Running', name, flush=True)
        start = time.monotonic()
        with log.open('wb') as f:
            result = subprocess.run([go, *argv], stdout=f, stderr=subprocess.STDOUT, timeout=600)
        report['commands'].append(dict(id=name, args=list(argv), exit_code=result.returncode,
                                        seconds=round(time.monotonic() - start, 3), log_sha256=digest(log)))
        if result.returncode:
            print(log.read_text(errors='replace')[-3000:], file=sys.stderr)
            raise RuntimeError(f'{name} failed, see {log}')
        return log

    try:
        report['go'] = run('version', 'version').read_text().strip()
        if (sys.platform != 'linux' or platform.machine() != 'x86_64' or
                report['go'] != 'go version go1.26.0 linux/amd64'):
            report['verdict'] = 'blocked'
            parser.error(__doc__)
        sources = source_index()
        save(out / 'sources.json', sources)
        report['sources_sha256'] = digest(out / 'sources.json')
        report['budget_sha256'] = digest(ROOT / 'tests/f2a/budgets.json')
        run('vet', 'vet', '-tags', TAG, './...')
        log = run('test', 'test', '-race', '-count=1', '-p', '1', '-json', '-tags', TAG, './...')
        with log.open() as f:
            events = [json.loads(line) for line in f]
        native.check(not any(e['Action'] == 'fail' or e['Action'] == 'skip' and 'Test' in e
                             for e in events), 'failed or skipped tests')
        report['tests_passed_including_subtests'] = sum(e['Action'] == 'pass' and 'Test' in e for e in events)
        native.check(any(e['Action'] == 'pass' and e['Package'].endswith('/plugin/wasm') and 'Test' in e
                         for e in events), 'no Wasm tests ran')
        report['default_go_client'] = default_metrics(run(
            'default-f1', 'test', '-v', '-count=7', '-run', '^TestF1PerformanceBudget$', './tests/f1'))
        with tempfile.TemporaryDirectory(prefix='f2a-bins-') as tmp:
            for binary, flags in [('default', []), ('processors', ['-tags', TAG])]:
                deps = run(binary + '-deps', 'list', *flags, '-buildvcs=false', '-deps', './cmd/fons')
                packages = deps.read_text().splitlines()
                for required in ('github.com/tetratelabs/wazero', 'fons.dev/fons/internal/plugin'):
                    linked = any(dep == required or dep.startswith(required + '/') for dep in packages)
                    native.check(linked == bool(flags), (binary, required, linked))
                path = Path(tmp) / binary
                run(binary, 'build', *flags, '-trimpath', '-buildvcs=false', '-ldflags=-s -w',
                    '-o', str(path), './cmd/fons')
                report['commands'][-1]['args'][-2] = '<temporary>/' + binary
                report['binaries'][binary] = dict(bytes=path.stat().st_size, sha256=digest(path),
                                                 packages=len(packages), packages_sha256=digest(deps))
            report['functional'] = native.functional_checks(Path(tmp) / 'processors')
            report['recovery'] = recovery.checks(Path(tmp) / 'default', Path(tmp) / 'processors')
            report['performance'] = native.budget_checks(Path(tmp) / 'default', Path(tmp) / 'processors')
            native.check(all(r['passed'] for r in report['performance']['runs'].values()), 'budget failure')
        native.check(source_index() == sources, 'source files changed during verification')
        report['verdict'] = 'passed'
    finally:
        report['finished_at'] = timestamp()
        save(out / 'run.json', report)
        print('F2a', report['verdict'], out / 'run.json', flush=True)


if __name__ == '__main__':
    main()
