"""Native acceptance for the independently selectable F2b and F2c profiles."""
import argparse
from datetime import datetime, timezone
import hashlib
import json
import os
from pathlib import Path
import platform
import shutil
import subprocess
import sys
import tempfile
import time

import jsonschema
from referencing import Registry, Resource

ROOT = Path(__file__).resolve().parents[1]
WEB_PROJECTS = ('web', 'examples/web/editor', 'examples/web/inspector')
RUNTIME = {'react': '19.3.1', 'react_dom': '19.3.1', 'web_sdk': '1.0.0'}
PROFILES = {'default': '', 'web': 'fons_web', 'data': 'fons_data', 'full': 'fons_web,fons_data'}


def check(condition, error):
    if not condition:
        raise ValueError(error)


def utc():
    return datetime.now(timezone.utc).isoformat()


def save(path, data):
    path.write_bytes((json.dumps(data, indent=2, sort_keys=True) + '\n').encode())


def read(path):
    def unique(items):
        check(len(dict(items)) == len(items), f'duplicate JSON fields in {path.name}')
        return dict(items)
    return json.loads(path.read_bytes(), object_pairs_hook=unique)


def sha(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def output(*args):
    return subprocess.check_output(args, cwd=ROOT, text=True, encoding='utf-8').strip()


def source_index():
    paths = output('git', 'ls-files', '-z', '--', 'go.mod', 'go.sum', 'package.json',
                   '.gitattributes', '.github/workflows', 'cmd', 'internal', 'sdk', 'web', 'examples',
                   'scripts', 'tests', 'docs/contracts', 'prototypes/f0/requirements.txt').split('\0')
    return {p:sha(ROOT/p) for p in sorted(paths) if p}


def contracts(out, lock):
    check(lock['schema'] == 'fons.web-compatibility/v1', 'Web compatibility baseline')
    for name, digest in lock['sha256'].items():
        check(sha(ROOT / name) == digest, f'Web v1 contract changed: {name}')
    schema = read(ROOT / 'docs/contracts/web-contribution.schema.json')
    jsonschema.Draft202012Validator.check_schema(schema)
    external = read(ROOT / 'docs/contracts/plugin-manifest.schema.json')
    jsonschema.Draft202012Validator.check_schema(external)
    registry = Registry().with_resource(schema['$id'], Resource.from_contents(schema))
    envelope = jsonschema.Draft202012Validator(external, registry=registry)
    ui = jsonschema.Draft202012Validator(schema)
    manifests = jsonschema.Draft202012Validator(dict(schema, **{'$ref':'#/$defs/uiManifest'}))
    ui.validate(read(ROOT / 'docs/contracts/examples/web-contribution.valid.json'))
    check(not ui.is_valid(read(ROOT / 'docs/contracts/examples/web-contribution.invalid.json')),
          'negative contribution example accepted')
    pins = {}
    imports = {}
    for name in WEB_PROJECTS:
        folder = ROOT / name
        pin = read(folder / 'dist/pin.json')
        bundle = Path(pin['path'])
        check(bundle.resolve() == (folder / 'dist' / pin['release'][7:]).resolve(), 'pin path')
        index = bundle / 'integrity.json'
        check('sha256:'+sha(index) == pin['release'], name)
        files = read(index)['files']
        check(set(f.name for f in bundle.iterdir()) == set(files) | {'integrity.json'}, name)
        for path, info in files.items():
            check(Path(path).name == path and not (bundle / path).is_symlink(), path)
            check(sha(bundle / path) == info['sha256'] and
                  str((bundle / path).stat().st_size) == info['size'], path)
        pins[name] = pin['release']
        graph = read(bundle / 'graph.json')
        if name == 'web':
            runtime = read(bundle / 'runtime.json')
            check(runtime == lock['runtime'], 'shared ESM mapping changed')
            imports = runtime['imports']
            check(runtime['versions'] == RUNTIME and set(imports) == {
                'react','react-dom','react-dom/client','react/jsx-runtime','react/jsx-dev-runtime','@fons/web'
            }, 'runtime tuple')
        else:
            manifest = read(bundle / 'plugin.json')
            envelope.validate(manifest)
            for item in manifest['contributions']:
                ui.validate(item['ui'])
                check(item['ui']['shared_runtime'] == RUNTIME, name)
            emitted = set(graph['chunks']['entry.js']['imports'])
            check({'react', 'react/jsx-runtime', '@fons/web'} <= emitted <= set(imports), emitted)
            check(all('node_modules' not in p for p in graph['inputs']), 'private runtime')
        save(out / (folder.name+'-graph.json'), graph)
    check(pins == lock['artifacts'], 'Web v1 example releases changed')
    return pins, manifests


def require_sdk_tests(log, expected):
    lines = log.read_text(encoding='utf-8').splitlines()
    passed = [line.split(' - ', 1)[1] for line in lines if line.startswith('ok ')]
    check(expected and passed == expected and len(set(passed)) == len(passed), 'SDK tests differ')
    for name, count in [('tests', len(expected)), ('pass', len(expected)),
                        ('skipped', 0), ('cancelled', 0), ('todo', 0), ('fail', 0)]:
        check(f'# {name} {count}' in lines, f'SDK {name} count')
    return passed


def check_browser(result, lock, profile, system):
    data = profile != 'web'
    expected = lock['browser_cases'] + (lock['data_cases'] if data else [])
    check(expected and len(set(expected)) == len(expected) and result['cases'] == expected, profile)
    check(result['data'] == data and result['redis'] == (data and system == 'linux') and
          result['primary'] == ('postgres' if profile == 'postgres' else 'sqlite'), profile)
    check(result['upgrade'] == lock['editor_upgrade'], 'editor upgrade pin')
    budget = lock['notification']
    observed = result['notification']
    times = sorted(observed['samples_ms'])
    check(len(times) == budget['samples'] and all(type(t) is int and t > 0 for t in times), profile)
    check(times[(95*len(times)-1)//100] == observed['p95_ms'] <= budget['p95_ms'] and
          times[-1] == observed['max_ms'] <= budget['max_ms'], f'{profile} notification latency')


REDIS_LOG_TESTS = {'TestRedisApplicationLogger', 'TestRedisDialContext'}


GROUP_TESTS = {
    'TestWebWriterCrash/group-before-commit', 'TestWebWriterCrash/group-after-commit',
    'TestPreparedWriterGroup', 'TestPreparedWriterGroupAbort', 'TestPreparedWriterGroupUnknown',
}

READER_TESTS = {'TestPreparedWriterFixedReaders'}
WEB_WRITER_TESTS = GROUP_TESTS | READER_TESTS | {
    'TestSQLiteOpenFailure/cancelled-init', 'TestSQLiteOpenFailure/exhausted-term',
    'TestWebWriterCrash/before-commit', 'TestWebWriterCrash/after-commit',
    'TestPreparedWriterFull', 'TestPreparedWriterReaderShutdown',
    'TestPreparedWriterQueryFailure', 'TestPreparedWriterReaderLoans',
    'TestPreparedWriterReuse', 'TestPreparedWriterBound', 'TestPreparedWriterFence', 'TestPreparedWriterPool',
    'TestPreparedWriterConnectionLoss', 'TestPreparedWriterShutdown', 'TestWebWriterReplay',
    *('TestPreparedWriterRollback/' + point for point in ('abort', 'cancel', 'panic', 'constraint', 'commit')),
}


def web_writer_args(windows):
    return ['test', '-count=1', '-p', '1', '-json', '-tags', PROFILES['web'],
            *([] if windows else ['-race']), '-run',
            '^(TestSQLiteOpenFailure|TestPreparedWriter.*|TestWebWriterReplay|TestWebWriterCrash)$',
            './internal/storage/sqlite', './internal/workspace']


def check_web_writer(report, windows, directory=None):
    """Check the separate Web-only profile before F3 and on evidence review."""
    commands = [c for c in report['commands'] if c['name'] == 'web-writer']
    unit = [c for c in report['commands'] if c['name'] == 'unit']
    check(len(unit) == len(commands) == 1 and commands[0]['exit_code'] == 0 and
          commands[0]['cwd'] == '.' and commands[0]['argv'] == [unit[0]['argv'][0], *web_writer_args(windows)],
          'Web-only writer profile')
    summary = report.get('web_writer', {})
    passed = summary.get('passed', [])
    # Only archived reports from these exact builds predate shared commits.
    # A native parent supplied to F3 always needs the full current test set.
    needed = WEB_WRITER_TESTS
    if directory is None and report.get('commit') in {
        '636c96041d8f781d810a58c77240f6b0dfac5932', 'e40f2b5e424a1bc9b4a520ab17962fa525d217ad',
        'c75ee01fee382bb3b61f2b8015d1f2b2e44e7e95', '6d5ddb279fd776552bafc847d93b51d80feea149'
    }:
        needed = needed - GROUP_TESTS - READER_TESTS
    elif directory is None and report.get('commit') in {
        '198754a76313228eed5fc933532aef8dc7154463', '386a352fb22c9d4cf43e39b197d38a81a12b569b',
        '63a764f9b12f7c6c95ec0658fba828908f03025d', '68dabfc12f7382daa72334c3b805b9c1ee97c842',
        'fb0f0cd04a5cb40487ca2fe545e236ee9f498100',
    }:
        # These trials had shared commits but no fixed read-only handles.
        needed = needed - READER_TESTS
    check(summary.get('required') == sorted(needed) and summary.get('skipped') == [] and
          summary.get('passed_including_subtests') == len(passed) == len(set(passed)) and
          needed <= set(passed), 'Web-only writer cases')
    if directory is not None:
        log = directory / 'web-writer.log'
        check(sha(log) == commands[0]['sha256'] and require_tests(log, WEB_WRITER_TESTS) == summary,
              'Web-only writer log')


def require_tests(log, required):
    passed = []
    skipped = []
    observations = []
    for line in log.read_text(encoding='utf-8').splitlines():
        event = json.loads(line)
        if 'Test' not in event:
            continue
        if event['Action'] == 'output':
            detail = event['Output'].strip().split('.go:',1)
            if len(detail) == 2:
                message = detail[1].partition(': ')[2]
                if message.startswith(('SQL SELECT ', 'SQL PLAN ', 'task state=', 'A01-03 ', 'P2 confirmed',
                                       'A09-05 ', 'A09-06 ', 'A10-01 ', 'A10-04 ')):
                    observations.append(dict(test=event['Test'], time=event['Time'], result=message))
        if event['Action'] == 'pass':
            passed.append(event['Test'])
        if event['Action'] == 'skip':
            skipped.append(event['Test'])
    check(not skipped, f'Skipped tests {skipped}')
    check(required <= set(passed), f'Missing tests {sorted(required - set(passed))}')
    return {'passed_including_subtests':len(passed),'required':sorted(required),'skipped':skipped,
            'passed':sorted(passed),'observations':observations}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--go', default=os.environ.get('FONS_GO', 'go'))
    parser.add_argument('--out', type=Path, required=True)
    parser.add_argument('--browser', default=os.environ.get('FONS_F2_BROWSER'))
    parser.add_argument('--windows', action='store_true')
    args = parser.parse_args()
    go = shutil.which(args.go)
    npm = shutil.which('npm')
    system = 'windows' if args.windows else 'linux'
    if not (go and npm and args.browser and Path(args.browser).is_file() and os.getenv('FONS_TEST_PG')):
        parser.error('Require Go, npm, a Chromium executable and FONS_TEST_PG for a disposable cluster')
    if not args.windows and not os.getenv('FONS_TEST_REDIS_SERVER'):
        parser.error('Linux requires FONS_TEST_REDIS_SERVER')
    out = args.out.resolve()
    check(not out.is_relative_to(ROOT), 'use a fresh report directory outside the checkout')
    out.mkdir(parents=True,exist_ok=False)
    env = os.environ
    # Go 1.26 testing.T.TempDir also honors the build scratch override.
    # Keep SQLite and the measured workspace on the selected fixture disk.
    env.update(GOTMPDIR=tempfile.gettempdir(), GOMAXPROCS='4',GOTOOLCHAIN='local',FONS_GO=go,FONS_F2_ACCEPT='1',
               FONS_WEB_BUILDS='1',FONS_F2_BROWSER=str(Path(args.browser).resolve()),FONS_F2_REPORT=str(out),
               PATH=str(Path(go).parent)+os.pathsep+env['PATH'])
    budget = read(ROOT / 'tests/f2/budget.json')
    report = dict(schema='fons.f2-report/v1', verdict='failed',started_at=utc(),go=output(go,'version'),
                  system=system,os_release=platform.version(),arch=platform.machine().lower(),
                  node=output('node','--version'),npm=output(npm,'--version'),python=platform.python_version(),
                  logical_cpus=os.cpu_count(),gomaxprocs=4,budget_sha256=sha(ROOT/'tests/f2/budget.json'),
                  commands=[],binaries={},commit=output('git','rev-parse','HEAD'))
    report['machine'] = json.loads(output('node', '-e',
        'const os = require("node:os");console.log(JSON.stringify({cpu:os.cpus()[0].model,'
        'memory_bytes:os.totalmem(),parallelism:os.availableParallelism()}))'))
    report['specifications'] = {p:sha(ROOT/'docs'/p) for p in
        ('acceptance-spec.md','implementation-plan.md','detailed-design/web.md',
         'detailed-design/data-execution.md','architecture-constraints.md')}
    report['fixtures'] = 'Fixed inputs, isolated random identifiers. No generated workload seed.'

    def run(name, *command, cwd=ROOT, timeout=1200):
        log = out/(name+'.log')
        print(f'Running {name}',flush=True)
        started = time.monotonic()
        # A cold Go module cache prints download notices to stderr. Keep
        # those diagnostics distinct from package names and JSON test events.
        errors = out/(name+'.stderr.log')
        with log.open('wb') as stream, errors.open('wb') as stderr:
            result = subprocess.run(command, cwd=cwd, stdout=stream, stderr=stderr, timeout=timeout)
        argv = [str(arg) for arg in command]
        argv[0] = Path(argv[0]).name
        if '-o' in argv:
            pos = argv.index('-o') + 1
            argv[pos] = '<temporary>/' + Path(argv[pos]).name
        report['commands'].append(dict(name=name,argv=argv,cwd=cwd.relative_to(ROOT).as_posix(),
                                       seconds=round(time.monotonic()-started,3),
                                       exit_code=result.returncode,sha256=sha(log),stderr_sha256=sha(errors)))
        if result.returncode:
            print(log.read_text(encoding='utf-8', errors='replace')[-3200:],flush=True)
            print(errors.read_text(encoding='utf-8', errors='replace')[-3200:],flush=True)
            raise RuntimeError(f'{name} failed')
        return log

    try:
        if args.windows:
            check(sys.platform == 'win32' and report['arch']=='amd64','native Windows amd64 required')
            check(sys.getwindowsversion().build == 20348, 'Windows Server 2022 required')
        else:
            check(sys.platform == 'linux' and report['arch']=='x86_64','native Linux amd64 required')
        check(report['go'] == f'go version go1.26.0 {system}/amd64','Go 1.26.0 required')
        check(report['node'].startswith('v24.'),'Node 24 required')
        check(not output('git','status','--porcelain'),'clean committed checkout required')
        sources = source_index()
        save(out/'sources.json',sources)
        report['sources_sha256'] = sha(out/'sources.json')
        for name in WEB_PROJECTS:
            folder = ROOT / name
            run(folder.name+'-install', npm, 'ci', '--ignore-scripts', '--no-audit','--no-fund',cwd=folder)
            run(folder.name+'-build', npm, 'run', 'build',cwd=folder)
        baseline = ROOT / 'tests/f2/web-v1.json'
        lock = read(baseline)
        report['web_v1_sha256'] = sha(baseline)
        report['sdk_tests'] = require_sdk_tests(
            run('sdk', 'node', '--test-reporter=tap', 'sdk.test.mjs', cwd=ROOT/'web'), lock['sdk_cases'])
        report['artifacts'],validator = contracts(out, lock)
        binary_dir = tempfile.TemporaryDirectory(prefix='fons-build-')
        try:
            for name,tags in PROFILES.items():
                path = Path(binary_dir.name) / (name+('.exe' if args.windows else ''))
                flags = ['-tags',tags] if tags else []
                target = './cmd/fons-workspace' if tags else './cmd/fons'
                deps = run(name+'-deps',go,'list','-deps',*flags,target)
                packages = deps.read_text(encoding='utf-8').splitlines()
                run(name+'-binary',go,'build','-trimpath','-buildvcs=false','-ldflags=-s -w',*flags,
                    '-o',str(path),target)
                size = path.stat().st_size
                report['binaries'][name] = dict(bytes=size,sha256=sha(path),dependencies=len(packages),
                                               packages_sha256=sha(deps))
                for dep,expected in {
                    'fons.dev/fons/internal/plugin/react':'fons_web' in tags,
                    'fons.dev/fons/internal/modules/webapi':'fons_web' in tags,
                    'github.com/jackc/pgx/v5':'fons_data' in tags,
                    'github.com/redis/go-redis/v9':'fons_data' in tags,
                    'fons.dev/fons/internal/modules/tasks':'fons_data' in tags,
                    'github.com/tetratelabs/wazero':False
                }.items():
                    check(any(p==dep or p.startswith(dep+'/') for p in packages)==expected,(name,dep))
                if not tags:
                    baseline = budget['default']
                    check(len(packages)==baseline[system+'_amd64_dependencies'], 'default dependency drift')
                    expected = {'linux':'286717e825ed3c61b9a44cab61f72b85f1b7c68a2feb958d2884512a69ad232b',
                                'windows':'8388ecc6de01e20f74b4972635fb662989c4e29f127e9b611ed96b541e1e58c4'}
                    check(sha(deps)==expected[system], 'default package list changed')
                    default_hash = {
                        'linux': 'dc90f4729e632f45e421aeaa328da3bb80480eb7797e3cec66daa2456014000f',
                        'windows': '3fc9af6c4888b55bf0a4b4a2bc66c19ff6f6b316a36dccefb3a22311e7135edc'
                    }
                    check(sha(path) == default_hash[system], 'default binary changed')
                    if not args.windows:
                        check(size==baseline['linux_amd64_stripped_bytes'],'default size drift')
                else:
                    env['FONS_F2_'+name.upper()+'_BIN'] = str(path)
            run('vet',go,'vet','-tags','fons_data,fons_web,fons_wasm','./...')
            unit = ['./internal/control/sources','./internal/modules/events','./internal/modules/execution','./internal/modules/tasks',
                    './internal/modules/webapi','./internal/plugin/artifact','./internal/plugin/react','./internal/storage/postgres','./internal/workspace']
            required = {'TestPrimaryHandover','TestSourceFencing','TestRejectLegacyBeforeOwnership',
                        'TestLostHandoverCommit','TestRebind','TestPendingRegistrationAndTransactionScope',
                        'TestTargetDDL','TestTransactionsAndInventory',
                        'TestDisconnectDuringSwitch','TestIsolatedStartup','TestNestedAdmissionAfterLoss',
                        'TestUncertainControlBlocksTarget','TestForeignQuotaCannotAuthorize','TestOrderingAndRetention',
                        'TestDrainingBoundary','TestCrashRedelivery','TestCrashBeforeSend',
                        'TestInboxEnqueueAndRepair','TestRepairDelivery','TestQueue','TestCrashAndExternalReconciliation',
                        'TestStoredField','TestTaskRetention','TestScheduleLimit','TestCronCalendar','TestDurableSchedule','TestRegisteredBeforeSnapshotAndReplay',
                        'TestLostInitializationExpiresAndCancellation','TestStreamRevocation','TestHTTPBudgetAndIdentity',
                        'TestCursorAndBudget','TestIndependentBuilds','TestRolloutAndIntegrity','TestGraphAndManifest',
                        'TestFlatInterruptedStage','TestWebInterruptedInstall','TestRetentionAndRelease',
                        'TestWorkspaceStores/sqlite','TestWorkspaceStores/postgres','TestOptionalDataDisabled'}
            for engine in ('sqlite', 'postgres'):
                required.add('TestStoredPayloadBoundary/'+engine)
                required.update(f'TestStoredTaskBoundary/{engine}/{variant}'
                                for variant in ('input', 'resource', 'schedule'))
                required.update(f'TestCrashAndExternalReconciliation/{engine}/{policy}'
                                for policy in ('idempotent_retry', 'query_then_decide', 'manual_unknown'))
            if args.windows:
                race = ['-skip','^TestIndependentRedisProfiles$']
            else:
                race = ['-race']
                unit.append('./internal/storage/redis')
                required.update(REDIS_LOG_TESTS)
                required.update({'TestIndependentRedisProfiles/sqlite','TestIndependentRedisProfiles/postgres',
                                 'TestDelayedFillAndRebuild','TestUpdatePresent','TestPausedRedisCommit','TestCacheOpening',
                                 'TestConcurrentProjection/sqlite','TestConcurrentProjection/postgres',
                                 'TestDisplayWarmup/sqlite','TestDisplayWarmup/postgres',
                                 'TestFirstProjection/sqlite','TestFirstProjection/postgres',
                                 'TestInterruptedProjection/sqlite','TestInterruptedProjection/postgres',
                                 'TestCacheConnectionChecks','TestCacheReconnect/restart','TestCacheReconnect/grow',
                                 'TestCacheAccess','TestFactsLostReplyAndRestart',
                                 'TestInspectionBeforeTakeover','TestNoEvictionNoTTL'})
            tagged=['test','-count=1','-p','1','-json','-tags',PROFILES['full']]
            report['unit']=require_tests(run('unit',go,*tagged,*race,*unit),required)
            # The full build does not use the Web-only SQLite writer.
            report['web_writer'] = require_tests(
                run('web-writer', go, *web_writer_args(args.windows)), WEB_WRITER_TESTS)
            checks = report['unit']['observations']
            probes = ['A01-03 term=', 'P2 confirmed', 'A10-04 P9', 'SQL SELECT ', 'task state=']
            if not args.windows:
                probes.extend(('A09-05 pause_ms=2000 committed_us=', 'A09-06 dropped_reply=true'))
            for probe in probes:
                check(any(v['result'].startswith(probe) for v in checks), 'missing evidence '+probe)
            for db in ('sqlite','postgres'):
                trial = [v['result'] for v in checks if v['test']=='TestCrashRedelivery/'+db]
                for point in ('P8 child_exit=86', 'after-commit child_exit=87'):
                    check(any('point='+point in line for line in trial), 'missing crash evidence '+db)
                for policy in ('query_then_decide', 'manual_unknown'):
                    name = f'TestCrashAndExternalReconciliation/{db}/{policy}'
                    check(any(v['test'] == name and v['result'] == f'A10-04 P9 policy={policy} external_effects=1'
                              for v in checks), 'missing external effect evidence '+name)
            next_receipts = [v['result'] for v in checks if v['test'] == 'TestCrashRedelivery/postgres-next']
            for point, status, remaining in [('P8', 86, 1), ('after-commit', 87, 2)]:
                proof = (f'A10-01 point={point} child_exit={status} attempt=2 '
                         f'observed_in_child=2 expected_after_exit={remaining}')
                check(proof in next_receipts, 'missing contiguous event recovery '+point)
            names = ['web','sqlite','postgres']
            required={'TestNativeBrowser/'+name for name in names}|{'TestNativeEnvironment','TestNativeContracts/sqlite','TestNativeContracts/postgres'}
            report['browser_tests']=require_tests(run('browser',go,*tagged,'-run',
                '^TestNative(Browser|Environment|Contracts)$','./tests/f2'),required)
            check(len([r for r in report['browser_tests']['observations']
                       if r['result'].startswith('SQL PLAN ') and 'tasks_due' in r['result']]) == 2,
                  'Missing SQL query plan evidence')
            report['services']=read(out/'services.json')
            report['browser']={}
            for name in names:
                validator.validate(read(out/name/'manifest.json'))
                result=read(out/name/'browser.json')
                check_browser(result, lock, name, system)
                check(result['runtime']==report['artifacts']['web'] and result['passed'],name)
                check(result['editor']==report['artifacts']['examples/web/editor']
                      and result['inspector']==report['artifacts']['examples/web/inspector'],name)
                if not args.windows:
                    check(int(result['chromium'].split('.')[0])==budget['platform']['chromium_major'],'browser version')
                report['browser'][name]=result

            if not args.windows:
                require_tests(run('load',go,*tagged,'-timeout','25m','-run','^TestNativeSmoke$',
                                  './tests/f2',timeout=1600),{'TestNativeSmoke'})
                report['smoke']={}
                for name in ['web','sqlite-local','postgres-local','sqlite-web','postgres-web']:
                    metrics=read(out/f'smoke-{name}.json')
                    check(metrics['budget_sha256']==report['budget_sha256'] and metrics['passed'],name)
                    check(len(metrics['measured'])==budget['smoke']['repetitions']*len(
                        budget['smoke']['concurrency']),name)
                    report['smoke'][name]=metrics
        finally:
            binary_dir.cleanup()
        check(sources==source_index() and not output('git','status','--porcelain'),'inputs changed')
        report['verdict']='passed'
    finally:
        report['finished_at']=utc()
        save(out/'report.json',report)
        print('F2 native '+system+' '+report['verdict']+' ('+str(out)+')', flush=True)


if __name__=='__main__':
    main()
