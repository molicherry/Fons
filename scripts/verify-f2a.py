"""Verify optional processors on native Linux or Windows amd64 with Go 1.26.0."""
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
import abi
import native
import recovery

SOURCES = ('cmd', 'examples', 'internal', 'tests', 'scripts')
TAG = 'fons_wasm'


def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def source_index():
    paths = [ROOT / p for p in ('go.mod', 'go.sum', 'package.json', '.gitattributes',
                                  '.github/workflows/f2a-processors.yml', abi.REQUIREMENTS,
                                  abi.PROFILE, abi.SCHEMA, abi.VECTORS)]
    for folder in SOURCES:
        # Workspace UI dependencies and release outputs are generated independently.
        # Exclude only these generated subtrees, keeping untracked sources visible.
        paths.extend(p for p in (ROOT / folder).rglob('*') if p.is_file() and
                     not (p.is_relative_to(ROOT / 'examples/web') and
                          {'node_modules', 'dist'}.intersection(p.relative_to(ROOT / 'examples/web').parts)) and
                     (p.suffix in ('.go', '.sql', '.json', '.py', '.mod', '.sum', '.mjs')))
    return dict(sorted((p.relative_to(ROOT).as_posix(), digest(p)) for p in paths))


def save(path, data):
    path.write_bytes((json.dumps(data, indent=2) + '\n').encode('utf-8'))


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
    parser.add_argument('--windows', action='store_true', help='Require native Windows amd64 and the ACL/volume fixtures')
    parser.add_argument('--runner-data', action='store_true',
                        help='place timed Host data on the separate Windows runner NTFS volume')
    parser.add_argument('--go', default=os.environ.get('FONS_GO', 'go'))
    parser.add_argument('--out', type=Path, help='New or empty evidence directory outside source directories')
    parser.add_argument('--budget-runs', type=int, choices=range(1, 6), default=1,
                        help='Fresh Host sets. Every run must pass independently')
    parser.add_argument('--previous', type=Path, help='Also run a trusted earlier tagged executable')
    parser.add_argument('--previous-pin', help='Expected sha256:<hex> of the earlier executable')
    args = parser.parse_args()
    if args.runner_data and not args.windows:
        parser.error('--runner-data requires --windows')
    if (args.previous is None) != (args.previous_pin is None):
        parser.error('--previous and --previous-pin must be supplied together')
    if args.previous is not None:
        args.previous = args.previous.resolve()
        if not args.previous.is_file() or recovery.pin(args.previous) != args.previous_pin:
            parser.error('Earlier executable missing or pin mismatch')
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
    target = 'windows' if args.windows else 'linux'
    suffix = '.exe' if args.windows else ''
    report = dict(version=5, budget_runs=args.budget_runs, started_at=timestamp(),
                  scope=f'Optional local processors, native {target} amd64',
                  system=sys.platform, commit=os.getenv('GITHUB_SHA'), ci_run=os.getenv('GITHUB_RUN_ID'),
                  kernel=platform.release(), arch=platform.machine(), python=platform.python_version(),
                  logical_cpus=os.cpu_count(), commands=[], binaries={}, verdict='failed')

    def run(name, *argv):
        log = out / (name + '.log')
        print('Running', name, flush=True)
        start = time.monotonic()
        # The Linux race command compiles and tests all packages serially.
        # Keep Go's 10-minute limit per package and bound the whole run separately.
        limit = 1200 if name == 'test' and '-race' in argv else 600
        with log.open('wb') as f:
            result = subprocess.run([go, *argv], stdout=f, stderr=subprocess.STDOUT, timeout=limit)
        report['commands'].append(dict(id=name, args=list(argv), exit_code=result.returncode,
                                        seconds=round(time.monotonic() - start, 3), log_sha256=digest(log)))
        if result.returncode:
            lines = log.read_text(encoding='utf-8', errors='replace').splitlines()
            if name == 'test':
                failures = [json.loads(line) for line in lines if line.startswith('{')]
                failed = {e.get('Test') for e in failures if e.get('Action') == 'fail'}
                print(''.join(e.get('Output', '') for e in failures if e.get('Test') in failed)[-6000:],
                      file=sys.stderr)
            else:
                print('\n'.join(lines)[-3000:], file=sys.stderr)
            raise RuntimeError(f'{name} failed, see {log}')
        return log

    try:
        report['go'] = run('version', 'version').read_text().strip()
        machine = platform.machine().lower()
        supported = sys.platform == 'linux' and machine == 'x86_64'
        if args.windows:
            supported = (sys.platform == 'win32' and machine == 'amd64' and native.winclient.check_native()
                         and all(os.getenv(key) for key in ('FONS_WINDOWS_TEST_USERNAME',
                                                            'FONS_WINDOWS_TEST_PASSWORD', 'FONS_OTHER_VOLUME')))
        if not supported or report['go'] != f'go version go1.26.0 {target}/amd64':
            report['verdict'] = 'blocked'
            parser.error(f'Native {target} amd64, Go 1.26.0 and platform fixtures required')
        report['os_release'] = platform.version()
        data_parent = native.runner_directory() if args.runner_data else None
        if args.runner_data:
            report['budget_data_volume'] = native.RUNNER_VOLUME
        if not report['commit'] and (ROOT / '.git').exists() and shutil.which('git'):
            ref = subprocess.run(['git', 'rev-parse', '--verify', 'HEAD'], capture_output=True, text=True)
            if not ref.returncode:
                report['commit'] = ref.stdout.strip()
        sources = source_index()
        save(out / 'sources.json', sources)
        report['sources_sha256'] = digest(out / 'sources.json')
        report['budget_sha256'] = digest(ROOT / 'tests/f2a/budgets.json')
        report['abi'] = abi.validate_vectors()
        run('vet', 'vet', '-tags', TAG, './...')
        race = [] if args.windows else ['-race']
        log = run('test', 'test', *race, '-count=1', '-p', '1', '-json', '-tags', TAG, './...')
        with log.open(encoding='utf-8') as f:
            events = [json.loads(line) for line in f]
        native.check(not any(e['Action'] == 'fail' or e['Action'] == 'skip' and 'Test' in e
                             for e in events), 'failed or skipped tests')
        report['tests_passed_including_subtests'] = sum(e['Action'] == 'pass' and 'Test' in e for e in events)
        native.check(any(e['Action'] == 'pass' and e['Package'].endswith('/plugin/wasm') and 'Test' in e
                         for e in events), 'no Wasm tests ran')
        abi.verify_runtime(report['abi'], events)
        required = {'TestProcessorV1ContractLock', 'TestProcessorV1IndependentGuest',
                    'TestProcessorV1InvalidRequestNeverAdmitted', 'TestProcessorV1ModuleBoundaries',
                    'TestProcessorV1QueryTransport', 'TestProcessorV1FreshMemory', 'TestProcessorV1Initializers',
                    'TestDisabledImageOwnership', 'TestDisabledImageBudget', 'TestDisableDuringQuery',
                    'TestReactivationRevalidatesReleaseAndAuthority',
                    'TestProcessorV1BackingIsolation', 'TestProcessorV1BackingConcurrency',
                    'TestProcessorBackupIncludesWALAndValidatesEmptySet', 'TestLocalArtifactPublication',
                    'TestGuestProtocolAndExecutionLimits', 'TestGoGuestQueriesAndReclamation', 'TestBoundedScheduler',
                    'TestRollbackRevalidatesCurrentAuthorityAndFencesOldPlans', 'TestReleaseSwitchLostAckRecoversExactLedgerTarget',
                    'TestPluginPublicationCrash/published', 'TestPluginPublicationCrash/staged', 'TestPluginPublicationCrash/registered'}
        if args.windows:
            required.update({'TestWindowsProcessorPrivatePublication', 'TestWindowsProcessorCrossVolumeMove',
                             'TestWindowsProcessorAlternateStreamsAndReparsePoints', 'TestWindowsProcessorFilesDenyOtherAccount',
                             'TestWindowsPipeExplicitACLAndCrossAccountDenial', 'TestF1WindowsNativeAcceptance'})
        else:
            report['default_go_client'] = default_metrics(run(
                'default-f1', 'test', '-v', '-count=7', '-run', '^TestF1PerformanceBudget$', './tests/f1'))
        passed = {e['Test'] for e in events if e['Action'] == 'pass' and 'Test' in e}
        report['required_tests'] = sorted(required)
        native.check(required <= passed, f'Missing required tests: {sorted(required - passed)}')
        report['invocation_costs'] = abi.invocation_costs(run)
        native.check(all(v['passed'] for v in report['invocation_costs'].values()), 'invocation budget failure')
        with tempfile.TemporaryDirectory(prefix='f2a-bins-') as tmp:
            for binary, flags in [('default', []), ('processors', ['-tags', TAG])]:
                deps = run(binary + '-deps', 'list', *flags, '-buildvcs=false', '-deps', './cmd/fons')
                packages = deps.read_text().splitlines()
                for required in ('github.com/tetratelabs/wazero', 'fons.dev/fons/internal/plugin'):
                    linked = any(dep == required or dep.startswith(required + '/') for dep in packages)
                    native.check(linked == bool(flags), (binary, required, linked))
                path = Path(tmp) / (binary + suffix)
                run(binary, 'build', *flags, '-trimpath', '-buildvcs=false', '-ldflags=-s -w',
                    '-o', str(path), './cmd/fons')
                report['commands'][-1]['args'][-2] = '<temporary>/' + binary
                report['binaries'][binary] = dict(bytes=path.stat().st_size, sha256=digest(path),
                                                 packages=len(packages), packages_sha256=digest(deps))
            default, tagged = [Path(tmp) / (name + suffix) for name in ('default', 'processors')]
            print('Running native control, recovery and budget cases', flush=True)
            report['functional'] = native.functional_checks(tagged)
            if args.previous is not None:
                native.check(args.previous_pin == recovery.pin(args.previous) and args.previous_pin != recovery.pin(tagged),
                             'Expected a pinned, distinct previous release')
            report['recovery'] = recovery.checks(default, tagged, args.previous)
            def measure(program, result):
                native.budget_checks(default, program, result, data_parent=data_parent)
                native.check(result.get('data_volume') == report.get('budget_data_volume'), 'budget data volume')

            report['repeat_performance'] = []
            for index in range(args.budget_runs):
                print(f'Current budget run {index + 1}/{args.budget_runs}', flush=True)
                result = {}
                if index == 0:
                    report['performance'] = result
                else:
                    report['repeat_performance'].append(result)
                measure(tagged, result)
                native.check(result['release_pins'] == report['performance']['release_pins'], 'guest changed')
                native.check(all(r['passed'] for r in result['runs'].values()), 'budget failure')
            if args.previous is not None:
                # A paired historical measurement is diagnostic. The new
                # release must pass on its own before running this comparison.
                print('Measuring the earlier Host on the same runner', flush=True)
                report['previous_performance'] = {}
                measure(args.previous, report['previous_performance'])
        native.check(source_index() == sources, 'source files changed during verification')
        report['verdict'] = 'passed'
    finally:
        report['finished_at'] = timestamp()
        save(out / 'run.json', report)
        print('F2a', report['verdict'], out / 'run.json', flush=True)


if __name__ == '__main__':
    main()
